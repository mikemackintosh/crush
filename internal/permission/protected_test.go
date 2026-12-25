package permission

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// asks reports whether the request reaches the user.
func asks(t *testing.T, s Service, req CreatePermissionRequest) bool {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	granted, err := s.Request(ctx, req)
	if err != nil {
		require.ErrorIs(t, err, context.Canceled)
	}
	return !granted
}

func TestAcceptEdits_OnlyOrdinaryProjectFiles(t *testing.T) {
	t.Parallel()
	project, outside := t.TempDir(), t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(project, ".git"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(project, "linkdir")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "missing"), filepath.Join(project, "dangling")))
	require.NoError(t, os.Symlink(".git", filepath.Join(project, "innocent")))

	s := NewPermissionService(project, false, nil)
	s.AcceptEditSession("s")
	in := func(name string) string { return filepath.Join(project, name) }

	for name, tt := range map[string]struct {
		files []string
		asks  bool
	}{
		"project file":              {[]string{in("main.go")}, false},
		"new file in new directory": {[]string{in("a/b/c.go")}, false},
		"relative path":             {[]string{"main.go"}, false},
		"similar name":              {[]string{in(".github/x.yml")}, false},
		"outside":                   {[]string{filepath.Join(outside, "x")}, true},
		"dot dot":                   {[]string{project + "/../x"}, true},
		"through a linked dir":      {[]string{in("linkdir/x")}, true},
		"through a dangling link":   {[]string{in("dangling")}, true},
		"git hook":                  {[]string{in(".git/hooks/pre-commit")}, true},
		"git hook, other case":      {[]string{in(".GIT/hooks/pre-commit")}, true},
		"git hook through a link":   {[]string{in("innocent/hooks/pre-commit")}, true},
		"crushrc":                   {[]string{in("crushrc")}, true},
		"nested crush.json":         {[]string{in("sub/.crush.json")}, true},
		"rename with one protected": {[]string{in("main.go"), in(".crush/x")}, true},
		"tool that does not say":    {nil, true},
	} {
		req := CreatePermissionRequest{SessionID: "s", ToolName: "edit", Action: "write", Path: project, Files: tt.files}
		require.Equal(t, tt.asks, asks(t, s, req), name)
	}
	require.True(t, asks(t, s, CreatePermissionRequest{SessionID: "s", ToolName: "bash", Path: project, Files: []string{in("main.go")}}))
}

// Allowing edits in a project for the session must not carry over to the
// files in it that run commands.
func TestSessionGrantDoesNotCoverProtectedFiles(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	s := NewPermissionService(project, false, nil)
	req := CreatePermissionRequest{
		SessionID: "s", ToolName: "edit", Action: "write", Path: project,
		Files: []string{filepath.Join(project, "main.go")},
	}
	events := s.Subscribe(t.Context())
	done := make(chan bool, 1)
	go func() {
		ok, _ := s.Request(t.Context(), req)
		done <- ok
	}()
	select {
	case event := <-events:
		s.GrantPersistent(event.Payload)
	case <-time.After(5 * time.Second):
		t.Fatal("no request")
	}
	require.True(t, <-done)

	require.False(t, asks(t, s, req))
	req.Files = []string{filepath.Join(project, ".git", "hooks", "pre-commit")}
	require.True(t, asks(t, s, req))
}
