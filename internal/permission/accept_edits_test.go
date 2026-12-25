package permission

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Edit mode answers for the tools that change files and for nothing else. The
// names have to be the tools' real ones, or the mode silently keeps asking.
func TestAcceptEditSession(t *testing.T) {
	t.Parallel()
	s := NewPermissionService(t.TempDir(), false, nil)
	s.AcceptEditSession("s1")
	ask := func(session, tool string) bool {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		ok, _ := s.Request(ctx, CreatePermissionRequest{SessionID: session, ToolName: tool, ToolCallID: tool, Path: ".", Files: []string{"main.go"}})
		return ok
	}
	for _, tool := range []string{"edit", "multiedit", "write", "lsp_rename"} {
		require.True(t, ask("s1", tool), tool)
	}
	require.False(t, ask("s1", "bash"))
	require.False(t, ask("s2", "edit"), "another session")
	s.DisableAcceptEditSession("s1")
	require.False(t, ask("s1", "edit"))
}
