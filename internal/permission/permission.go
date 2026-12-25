package permission

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/charmbracelet/crush/internal/commandrules"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/fsext"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/google/uuid"
)

// hookApprovalKey is the unexported context key used to mark a tool call as
// pre-approved by a PreToolUse hook. The value is the tool call ID so an
// approval can't be reused across calls that happen to share a context.
type hookApprovalKey struct{}

// WithHookApproval returns a context that marks the given tool call ID as
// pre-approved by a hook. When the permission service sees a matching
// request it short-circuits the normal prompt and grants immediately.
func WithHookApproval(ctx context.Context, toolCallID string) context.Context {
	return context.WithValue(ctx, hookApprovalKey{}, toolCallID)
}

// hookApproved reports whether the context carries a hook approval for the
// given tool call ID.
func hookApproved(ctx context.Context, toolCallID string) bool {
	if toolCallID == "" {
		return false
	}
	v, _ := ctx.Value(hookApprovalKey{}).(string)
	return v == toolCallID
}

type CreatePermissionRequest struct {
	SessionID   string `json:"session_id"`
	ToolCallID  string `json:"tool_call_id"`
	ToolName    string `json:"tool_name"`
	Description string `json:"description"`
	Action      string `json:"action"`
	Params      any    `json:"params"`
	Path        string `json:"path"`
	// Files are the files the call would change, for tools that edit files.
	Files []string `json:"files,omitempty"`

	// Confirm asks the user whatever the mode or allowlist says, unless the
	// project already has Rules that cover the request.
	Confirm bool `json:"confirm,omitempty"`
	// Rules are what to remember if the user allows similar requests.
	Rules []commandrules.Rule `json:"rules,omitempty"`
	// Standalone means Rules cover all of the request, not just a part.
	Standalone bool `json:"standalone,omitempty"`
}

type PermissionNotification struct {
	ToolCallID string `json:"tool_call_id"`
	Granted    bool   `json:"granted"`
	Denied     bool   `json:"denied"`
}

type PermissionRequest struct {
	ID          string `json:"id"`
	SessionID   string `json:"session_id"`
	ToolCallID  string `json:"tool_call_id"`
	ToolName    string `json:"tool_name"`
	Description string `json:"description"`
	Action      string `json:"action"`
	Params      any    `json:"params"`
	Path        string `json:"path"`

	// Confirm marks a request that cannot be granted for a whole session,
	// only for this project through Rules, if there are any.
	Confirm bool                `json:"confirm,omitempty"`
	Rules   []commandrules.Rule `json:"rules,omitempty"`
}

type Service interface {
	pubsub.Subscriber[PermissionRequest]
	// GrantPersistent grants a permission request and remembers the grant
	// for the session, or its rules for the project if it has any. It returns true if this call actually resolved the
	// pending request; false if the request had already been resolved
	// (e.g., by another concurrent caller) or is unknown.
	GrantPersistent(permission PermissionRequest) bool
	// Grant grants a permission request. It returns true if this call
	// actually resolved the pending request; false if the request had
	// already been resolved or is unknown.
	Grant(permission PermissionRequest) bool
	// Deny denies a permission request. It returns true if this call
	// actually resolved the pending request; false if the request had
	// already been resolved or is unknown.
	Deny(permission PermissionRequest) bool
	Request(ctx context.Context, opts CreatePermissionRequest) (bool, error)
	AutoApproveSession(sessionID string)
	DisableAutoApproveSession(sessionID string)
	AcceptEditSession(sessionID string)
	DisableAcceptEditSession(sessionID string)
	CodeModeSession(sessionID string)
	DisableCodeModeSession(sessionID string)
	SetSkipRequests(skip bool)
	SkipRequests() bool
	SubscribeNotifications(ctx context.Context) <-chan pubsub.Event[PermissionNotification]
}

// PermissionKey is a composite key for session permission lookups.
type PermissionKey struct {
	SessionID string
	ToolName  string
	Action    string
	Path      string
}

type permissionService struct {
	*pubsub.Broker[PermissionRequest]

	notificationBroker    *pubsub.Broker[PermissionNotification]
	workingDir            string
	sessionPermissions    *csync.Map[PermissionKey, bool]
	pendingRequests       *csync.Map[string, chan bool]
	autoApproveSessions   map[string]bool
	autoApproveSessionsMu sync.RWMutex
	acceptEditSessions    map[string]bool
	acceptEditSessionsMu  sync.RWMutex
	codeModeSessions      map[string]bool
	codeModeSessionsMu    sync.RWMutex
	skip                  atomic.Bool
	allowedTools          []string

	// used to make sure we only process one request at a time
	requestMu       sync.Mutex
	activeRequest   *PermissionRequest
	activeRequestMu sync.Mutex
}

// resolve atomically removes the pending request entry for the given
// permission and, if it was still pending, publishes exactly one
// PermissionNotification and forwards the outcome to the waiter on
// respCh. It returns true if this call resolved the request, false if
// it had already been resolved (e.g., by another concurrent caller) or
// the request ID is unknown.
//
// If onResolve is non-nil it runs after the pending entry has been
// taken but before the notification is published or the waiter is
// unblocked. This lets GrantPersistent record the session permission
// only when it actually wins the race, so a losing GrantPersistent
// that lost to a Deny does not leak an auto-approve entry.
//
// All three public resolution methods (Grant, GrantPersistent, Deny)
// route through this helper so multi-subscriber UIs can race safely:
// the first caller wins, the rest become no-ops.
func (s *permissionService) resolve(permission PermissionRequest, granted, denied bool, onResolve func()) bool {
	respCh, ok := s.pendingRequests.Take(permission.ID)
	if !ok {
		return false
	}

	if onResolve != nil {
		onResolve()
	}

	s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
		ToolCallID: permission.ToolCallID,
		Granted:    granted,
		Denied:     denied,
	})

	// respCh is buffered (cap 1) and only ever has at most one sender
	// per request because Take removes the entry under the map lock,
	// so this send never blocks.
	respCh <- granted

	s.activeRequestMu.Lock()
	if s.activeRequest != nil && s.activeRequest.ID == permission.ID {
		s.activeRequest = nil
	}
	s.activeRequestMu.Unlock()
	return true
}

func (s *permissionService) GrantPersistent(permission PermissionRequest) bool {
	// Record the persistent grant only if this call wins the
	// pending-request race. Otherwise a losing GrantPersistent that
	// lost to a Deny would still leave an auto-approve entry behind,
	// silently flipping later denied calls to allowed.
	return s.resolve(permission, true, false, func() {
		// Go by the request as it was made, not as the caller returned it.
		s.activeRequestMu.Lock()
		active := s.activeRequest
		s.activeRequestMu.Unlock()
		if active != nil && active.ID == permission.ID && active.Confirm {
			if len(active.Rules) > 0 {
				if err := commandrules.Add(s.workingDir, active.Rules); err != nil {
					slog.Error("Failed to save command rules", "error", err)
				}
			}
			return
		}
		s.sessionPermissions.Set(PermissionKey{
			SessionID: permission.SessionID,
			ToolName:  permission.ToolName,
			Action:    permission.Action,
			Path:      permission.Path,
		}, true)
	})
}

func (s *permissionService) Grant(permission PermissionRequest) bool {
	return s.resolve(permission, true, false, nil)
}

func (s *permissionService) Deny(permission PermissionRequest) bool {
	return s.resolve(permission, false, true, nil)
}

func (s *permissionService) Request(ctx context.Context, opts CreatePermissionRequest) (bool, error) {
	confirm := opts.Confirm
	if confirm && commandrules.Allowed(s.workingDir, opts.Rules) {
		if opts.Standalone {
			s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
				ToolCallID: opts.ToolCallID,
				Granted:    true,
			})
			return true, nil
		}
		confirm = false
	}

	if !confirm && s.skip.Load() {
		return true, nil
	}

	// Check if the tool/action combination is in the allowlist
	commandKey := opts.ToolName + ":" + opts.Action
	if !confirm && (slices.Contains(s.allowedTools, commandKey) || slices.Contains(s.allowedTools, opts.ToolName)) {
		return true, nil
	}

	// A PreToolUse hook that returned decision=allow stamps the context
	// with the tool call ID. Treat that as a pre-approval and skip the
	// prompt entirely. We still publish a granted notification so the UI
	// and audit subscribers see the outcome.
	if !confirm && hookApproved(ctx, opts.ToolCallID) {
		s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
			ToolCallID: opts.ToolCallID,
			Granted:    true,
		})
		return true, nil
	}

	s.requestMu.Lock()
	defer s.requestMu.Unlock()

	// tell the UI that a permission was requested
	s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
		ToolCallID: opts.ToolCallID,
	})

	// acceptEdits mode: auto-approve edits to the project's own files, but
	// still prompt for everything else a tool can do.
	s.acceptEditSessionsMu.RLock()
	acceptEdit := s.acceptEditSessions[opts.SessionID]
	s.acceptEditSessionsMu.RUnlock()

	if acceptEdit && editTools[opts.ToolName] && s.ordinaryEdit(opts.Files) {
		s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
			ToolCallID: opts.ToolCallID,
			Granted:    true,
		})
		return true, nil
	}

	// codeMode sessions auto-approve edits and reads within the project.
	s.codeModeSessionsMu.RLock()
	codeMode := s.codeModeSessions[opts.SessionID]
	s.codeModeSessionsMu.RUnlock()

	if codeMode && codeModeTools[opts.ToolName] && s.ordinaryEdit(opts.Files) {
		s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
			ToolCallID: opts.ToolCallID,
			Granted:    true,
		})
		return true, nil
	}

	s.autoApproveSessionsMu.RLock()
	autoApprove := s.autoApproveSessions[opts.SessionID]
	s.autoApproveSessionsMu.RUnlock()

	// The user may have allowed the same thing while this request waited for
	// its turn.
	if confirm && commandrules.Allowed(s.workingDir, opts.Rules) {
		confirm = false
		autoApprove = autoApprove || opts.Standalone || s.skip.Load()
	}

	if autoApprove && !confirm {
		s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
			ToolCallID: opts.ToolCallID,
			Granted:    true,
		})
		return true, nil
	}

	fileInfo, err := os.Stat(opts.Path)
	dir := opts.Path
	if err == nil {
		if fileInfo.IsDir() {
			dir = opts.Path
		} else {
			dir = filepath.Dir(opts.Path)
		}
	}

	if dir == "." {
		dir = s.workingDir
	}
	// Approving edits here for the whole session must not cover protected
	// files that happen to be in the same project, so those are asked about,
	// and remembered, by name.
	if i := slices.IndexFunc(opts.Files, IsProtected); i >= 0 {
		dir = opts.Files[i]
	}
	permission := PermissionRequest{
		ID:          uuid.New().String(),
		Path:        dir,
		SessionID:   opts.SessionID,
		ToolCallID:  opts.ToolCallID,
		ToolName:    opts.ToolName,
		Description: opts.Description,
		Action:      opts.Action,
		Params:      opts.Params,
		Confirm:     confirm,
	}
	if confirm {
		permission.Rules = opts.Rules
	}

	if _, ok := s.sessionPermissions.Get(PermissionKey{
		SessionID: permission.SessionID,
		ToolName:  permission.ToolName,
		Action:    permission.Action,
		Path:      permission.Path,
	}); ok && !confirm {
		s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
			ToolCallID: opts.ToolCallID,
			Granted:    true,
		})
		return true, nil
	}

	s.activeRequestMu.Lock()
	s.activeRequest = &permission
	s.activeRequestMu.Unlock()

	respCh := make(chan bool, 1)
	s.pendingRequests.Set(permission.ID, respCh)
	defer s.pendingRequests.Del(permission.ID)

	// Publish the request
	s.Publish(pubsub.CreatedEvent, permission)

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case granted := <-respCh:
		return granted, nil
	}
}

func (s *permissionService) AutoApproveSession(sessionID string) {
	s.autoApproveSessionsMu.Lock()
	s.autoApproveSessions[sessionID] = true
	s.autoApproveSessionsMu.Unlock()
}

func (s *permissionService) DisableAutoApproveSession(sessionID string) {
	s.autoApproveSessionsMu.Lock()
	delete(s.autoApproveSessions, sessionID)
	s.autoApproveSessionsMu.Unlock()
}

func (s *permissionService) AcceptEditSession(sessionID string) {
	s.acceptEditSessionsMu.Lock()
	s.acceptEditSessions[sessionID] = true
	s.acceptEditSessionsMu.Unlock()
}

func (s *permissionService) DisableAcceptEditSession(sessionID string) {
	s.acceptEditSessionsMu.Lock()
	delete(s.acceptEditSessions, sessionID)
	s.acceptEditSessionsMu.Unlock()
}

func (s *permissionService) CodeModeSession(sessionID string) {
	s.codeModeSessionsMu.Lock()
	s.codeModeSessions[sessionID] = true
	s.codeModeSessionsMu.Unlock()
}

func (s *permissionService) DisableCodeModeSession(sessionID string) {
	s.codeModeSessionsMu.Lock()
	delete(s.codeModeSessions, sessionID)
	s.codeModeSessionsMu.Unlock()
}

// codeModeTools names the tools eligible for Code Mode auto-approval:
// file edits, reads, searches, and renames. Bash, network, and other
// side-effectful tools are excluded.
var codeModeTools = map[string]bool{
	"edit":       true,
	"multiedit":  true,
	"write":      true,
	"lsp_rename": true,
	"view":       true,
	"glob":       true,
	"grep":       true,
	"ls":         true,
}

// editTools names the tools that modify files or perform common
// filesystem operations. Used by acceptEdits mode to auto-approve edits
// while still prompting for bash, network, and other side-effectful tools.
var editTools = map[string]bool{
	"edit":       true,
	"multiedit":  true,
	"write":      true,
	"lsp_rename": true,
}

// ordinaryEdit reports whether files are all inside the project and none of
// them is protected. It is false when a tool does not say what it changes.
func (s *permissionService) ordinaryEdit(files []string) bool {
	for _, file := range files {
		if !filepath.IsAbs(file) {
			file = filepath.Join(s.workingDir, file)
		}
		if !fsext.IsWithin(file, s.workingDir) || IsProtected(file) {
			return false
		}
	}
	return len(files) > 0
}

func (s *permissionService) SubscribeNotifications(ctx context.Context) <-chan pubsub.Event[PermissionNotification] {
	return s.notificationBroker.Subscribe(ctx)
}

func (s *permissionService) SetSkipRequests(skip bool) {
	s.skip.Store(skip)
}

func (s *permissionService) SkipRequests() bool {
	return s.skip.Load()
}

func NewPermissionService(workingDir string, skip bool, allowedTools []string) Service {
	svc := &permissionService{
		Broker:              pubsub.NewBroker[PermissionRequest](),
		notificationBroker:  pubsub.NewBroker[PermissionNotification](),
		workingDir:          workingDir,
		sessionPermissions:  csync.NewMap[PermissionKey, bool](),
		autoApproveSessions: make(map[string]bool),
		acceptEditSessions:  make(map[string]bool),
		codeModeSessions:    make(map[string]bool),
		allowedTools:        allowedTools,
		pendingRequests:     csync.NewMap[string, chan bool](),
	}
	svc.skip.Store(skip)
	return svc
}
