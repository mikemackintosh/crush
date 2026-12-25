package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/plugins"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// parseSlashCommand recognises a one-line prompt of the form "/name [arg]".
// Only a single line qualifies: a multi-line prompt that happens to start with
// a slash is a prompt. name is lowercased; arg is the rest, trimmed.
func parseSlashCommand(content string) (name, arg string, ok bool) {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "/") || strings.ContainsAny(trimmed, "\n\r") {
		return "", "", false
	}
	fields := strings.Fields(trimmed[1:])
	if len(fields) == 0 {
		return "", "", false
	}
	name = strings.ToLower(fields[0])
	for _, r := range name {
		if (r < 'a' || r > 'z') && r != '-' {
			return "", "", false
		}
	}
	return name, strings.TrimSpace(strings.TrimPrefix(trimmed[1:], fields[0])), true
}

// runSlashCommand executes a recognised slash command. handled reports whether
// the input was consumed; an unknown command is left to be sent as a prompt,
// so a user asking the model about "/etc" is not swallowed.
func (m *UI) runSlashCommand(name, arg string) (cmd tea.Cmd, handled bool) {
	switch name {
	case "mcp":
		// /mcp opens the MCP servers dialog; /mcp <name> opens it narrowed to
		// that server, ready for reconnect, enable/disable or sign-in.
		m.openMCPServersDialogFiltered(arg)
		return nil, true
	case "model", "models":
		// /model opens the picker; ctrl+r inside it refetches the catalog.
		return m.openModelsDialog(), true
	case "sessions", "session":
		return m.openSessionsDialog(), true
	case "forks":
		// /forks jumps between a session and its most recent fork.
		return m.switchFork(), true
	case "fork":
		return m.forkCurrentSession(arg), true
	case "compact":
		if arg != "" {
			// The summary has no room for instructions; say so rather
			// than drop them silently.
			return util.ReportWarn("/compact takes no instructions; run it on its own"), true
		}
		return m.compactSession(), true
	case "context":
		return m.openContextDialog(), true
	case "login":
		return m.reauthenticateCurrent(arg), true
	case "rewind", "undo":
		return m.rewindLastCheckpoint(), true
	case "skill":
		return m.openSkillPicker(arg), true
	case "agents":
		return m.openAgentsView(), true
	case "worktree":
		return m.createWorktree(arg), true
	case "plugins":
		return m.listPlugins(), true
	case "hooks":
		return m.listHooks(), true
	case "init":
		return m.triggerInit(), true
	case "schedule", "loop":
		return m.schedulePrompt(arg), true
	}
	return nil, false
}

// schedulePrompt sends a prompt after a delay, enabling simple polling/looping.
// Usage: /schedule <duration> <prompt> e.g. "/schedule 5m check build status"
func (m *UI) schedulePrompt(arg string) tea.Cmd {
	if arg == "" {
		return util.ReportError(errors.New("usage: /schedule <duration> <prompt>\nExample: /schedule 5m check for new issues"))
	}

	parts := strings.SplitN(arg, " ", 2)
	if len(parts) < 2 {
		return util.ReportError(errors.New("usage: /schedule <duration> <prompt>"))
	}

	duration, err := time.ParseDuration(parts[0])
	if err != nil {
		return util.ReportError(fmt.Errorf("invalid duration %q: %w", parts[0], err))
	}

	prompt := parts[1]

	return func() tea.Msg {
		time.Sleep(duration)
		return sendMessageMsg{Content: prompt}
	}
}

// triggerInit switches to the project initialization view, which analyzes
// the codebase and generates/updates the context file (AGENTS.md by default).
func (m *UI) triggerInit() tea.Cmd {
	if m.state == uiInitialize {
		return util.ReportInfo("Already in initialization mode")
	}
	m.state = uiInitialize
	return nil
}

// listHooks displays configured lifecycle hooks.
func (m *UI) listHooks() tea.Cmd {
	return func() tea.Msg {
		cfg := m.com.Config()
		if cfg == nil || len(cfg.Hooks) == 0 {
			return util.NewInfoMsg("No hooks configured.\nAdd hooks to your crush.json under the \"hooks\" key.")
		}
		var lines []string
		for event, configs := range cfg.Hooks {
			for _, h := range configs {
				extras := ""
				if h.Timeout > 0 && h.Timeout != 30 {
					extras += fmt.Sprintf(" timeout=%ds", h.Timeout)
				}
				if h.Async {
					extras += " [async]"
				}
				matcher := h.Matcher
				if matcher == "" {
					matcher = "*"
				}
				lines = append(lines, fmt.Sprintf("- %s: %s → %s%s", event, matcher, h.Command, extras))
			}
		}
		if len(lines) == 0 {
			return util.NewInfoMsg("No hooks configured.")
		}
		return util.NewInfoMsg(strings.Join(lines, "\n"))
	}
}

// listPlugins discovers and displays installed plugins.
func (m *UI) listPlugins() tea.Cmd {
	return func() tea.Msg {
		dirs := plugins.PluginDirs()
		found, err := plugins.Discover(dirs)
		if err != nil {
			return util.ReportError(err)()
		}
		if len(found) == 0 {
			return util.NewInfoMsg("No plugins installed.\nInstall plugins to ~/.config/crush/plugins/<name>/plugin.json")
		}
		lines := make([]string, 0, len(found))
		for _, p := range found {
			version := p.Version
			if version == "" {
				version = "unversioned"
			}
			desc := p.Description
			if desc == "" {
				desc = "no description"
			}
			lines = append(lines, fmt.Sprintf("- %s v%s: %s", p.Name, version, desc))
		}
		return util.NewInfoMsg(strings.Join(lines, "\n"))
	}
}

// createWorktree creates a new git worktree for isolated parallel work.
// Usage: /worktree <branch-name> or /worktree (auto-generates branch name).
func (m *UI) createWorktree(branchName string) tea.Cmd {
	if !m.hasSession() {
		return util.ReportError(errors.New("no active session; send a message first"))
	}
	if branchName == "" {
		branchName = fmt.Sprintf("crush/session-%d", time.Now().UnixNano()%100000)
	}

	wDir := m.com.Workspace.WorkingDir()
	worktreePath := filepath.Join(filepath.Dir(wDir), ".worktrees", branchName)

	return func() tea.Msg {
		ctx := context.Background()

		// Create the worktree directory parent.
		if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
			return util.ReportError(fmt.Errorf("create worktree dir: %w", err))()
		}

		// Run git worktree add.
		cmd := exec.CommandContext(ctx, "git", "worktree", "add", "-b", branchName, worktreePath)
		cmd.Dir = wDir
		output, err := cmd.CombinedOutput()
		if err != nil {
			return util.ReportError(fmt.Errorf("git worktree add failed: %s: %w", strings.TrimSpace(string(output)), err))()
		}

		return util.NewInfoMsg(fmt.Sprintf("Created worktree at %s (branch: %s)\nUse 'cd %s' or open a new terminal there to work in isolation.", worktreePath, branchName, worktreePath))
	}
}

// openAgentsView shows child/sub-agent sessions for the current session.
func (m *UI) openAgentsView() tea.Cmd {
	if !m.hasSession() {
		return util.ReportError(errors.New("no active session"))
	}
	parentID := m.session.ID
	return func() tea.Msg {
		sessions, err := m.com.Workspace.ListSessions(context.Background())
		if err != nil {
			return util.ReportError(err)()
		}
		var children []session.Session
		for _, s := range sessions {
			if s.ParentSessionID == parentID {
				children = append(children, s)
			}
		}
		if len(children) == 0 {
			return util.NewInfoMsg("No sub-agent sessions found for this conversation")
		}
		lines := make([]string, 0, len(children))
		for _, c := range children {
			status := "completed"
			if c.MessageCount > 0 && c.UpdatedAt > c.CreatedAt {
				status = "active"
			}
			lines = append(lines, fmt.Sprintf("- %s (%s, %d messages)", c.Title, status, c.MessageCount))
		}
		return util.NewInfoMsg(strings.Join(lines, "\n"))
	}
}

// openSkillPicker opens the skill attachment dialog, optionally pre-filtered
// by name. If arg matches a skill name exactly, invokes it directly.
func (m *UI) openSkillPicker(arg string) tea.Cmd {
	if arg != "" {
		// Try direct invocation by name from builtin skills.
		for _, s := range cachedBuiltinSkills() {
			if strings.EqualFold(s.Name, arg) {
				return m.attachSkill(s.SkillFilePath, s.Name)
			}
		}
		// Try matching against discovered skill states by path.
		for _, state := range m.skillStates {
			if strings.EqualFold(state.Name, arg) && state.Path != "" {
				return m.attachSkill(state.Path, state.Name)
			}
		}
		return util.ReportError(fmt.Errorf("skill %q not found", arg))
	}
	// No argument: send a message asking the model to list available skills.
	return m.sendMessage("List all available skills with their names and descriptions.")
}

// rewindLastCheckpoint restores all files to their state at the most recent
// checkpoint (the snapshot taken before the last agent turn).
func (m *UI) rewindLastCheckpoint() tea.Cmd {
	if !m.hasSession() {
		return util.ReportError(errors.New("no active session; send a message first"))
	}
	// The run would go on editing the files being put back.
	if m.isAgentBusy() {
		return util.ReportWarn("Stop the run before rewinding")
	}
	sessionID := m.session.ID
	return func() tea.Msg {
		restored, err := m.com.Workspace.RewindLastCheckpoint(context.Background(), sessionID)
		if err != nil {
			return util.ReportError(err)()
		}
		if restored == 0 {
			return util.NewInfoMsg("Nothing to rewind: files already match the last checkpoint")
		}
		return util.NewInfoMsg(fmt.Sprintf("Rewound %d file(s) to previous checkpoint", restored))
	}
}

// forkCurrentSession copies this conversation into a new session and
// switches to it, leaving the original where it is. Shared by the typed
// /fork and the palette's Fork Session.
func (m *UI) forkCurrentSession(title string) tea.Cmd {
	if !m.hasSession() {
		return util.ReportError(errors.New("nothing to fork yet; send a message first"))
	}
	sourceID := m.session.ID
	return func() tea.Msg {
		forked, err := m.com.Workspace.ForkSession(context.Background(), sourceID, title, "")
		if err != nil {
			return util.ReportError(err)()
		}
		return sessionForkedMsg{session: forked}
	}
}

// reauthenticateCurrent reopens sign-in for the current model's provider,
// or for the named one, without waiting for a 401 to force it.
func (m *UI) reauthenticateCurrent(providerID string) tea.Cmd {
	if providerID == "" {
		providerID = m.currentProviderID()
	}
	if providerID == "" {
		return util.ReportError(errors.New("no provider selected; pick a model first or use /login <provider>"))
	}
	if _, ok := m.com.Config().Providers.Get(providerID); !ok {
		return util.ReportError(fmt.Errorf("unknown provider %q", providerID))
	}
	return m.handleReAuthenticate(providerID)
}

// switchFork jumps from a fork back to its source, or from a source to its
// most recent fork. It is the quick toggle for comparing two branches of
// the same conversation without going through the sessions list.
func (m *UI) switchFork() tea.Cmd {
	if !m.hasSession() {
		return util.ReportInfo("no session to switch from")
	}
	current := *m.session
	return func() tea.Msg {
		sessions, err := m.com.Workspace.ListSessions(context.Background())
		if err != nil {
			return util.ReportError(err)()
		}
		target, ok := forkSwitchTarget(current, sessions)
		if !ok {
			return util.NewInfoMsg("This session has no fork yet; /fork makes one")
		}
		return sessionSwitchMsg{sessionID: target.ID, title: target.Title}
	}
}

// forkSwitchTarget picks where ctrl+shift+s goes: the source when current
// is a fork, otherwise the newest fork of current. Sessions are expected
// newest first, as ListSessions returns them.
func forkSwitchTarget(current session.Session, sessions []session.Session) (session.Session, bool) {
	if current.ForkedFrom != "" {
		for _, s := range sessions {
			if s.ID == current.ForkedFrom {
				return s, true
			}
		}
	}
	for _, s := range sessions {
		if s.ForkedFrom == current.ID {
			return s, true
		}
	}
	return session.Session{}, false
}

// sessionSwitchMsg asks the UI to load another session.
type sessionSwitchMsg struct{ sessionID, title string }

// sessionForkedMsg carries the new session after /fork.
type sessionForkedMsg struct{ session session.Session }

// describeModelCounts summarises the catalog for the refetch notice, so the
// user can see whether a gateway's models actually arrived.
func describeModelCounts(cfg *config.Config) string {
	if cfg == nil {
		return "no config"
	}
	providers, models := 0, 0
	for _, pc := range cfg.Providers.Seq2() {
		if pc.Disable {
			continue
		}
		providers++
		models += len(pc.Models)
	}
	return fmt.Sprintf("%d models across %d providers", models, providers)
}

// currentProviderID is the provider behind the coder agent's model.
func (m *UI) currentProviderID() string {
	cfg := m.com.Config()
	if cfg == nil {
		return ""
	}
	agentCfg, ok := cfg.Agents[config.AgentCoder]
	if !ok {
		return ""
	}
	return cfg.Models[agentCfg.Model].Provider
}
