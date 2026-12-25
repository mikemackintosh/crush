package tools

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

// The settings existed, and were documented, without anything reading them.
func TestSandboxSettingsReachCommands(t *testing.T) {
	t.Setenv("FAKE_API_KEY", "leak")
	project, outside := t.TempDir(), t.TempDir()
	sandbox := &config.ToolSandbox{StripEnv: true}
	ctx := sandboxContext(t.Context(), sandbox, project)
	out, _, err := shell.NewShell(&shell.Options{WorkingDir: project}).Exec(ctx, "echo [$FAKE_API_KEY]")
	require.NoError(t, err)
	require.Equal(t, "[]\n", out)

	sandbox.AllowedPaths = []string{"."}
	ctx = sandboxContext(t.Context(), sandbox, project)
	target := filepath.Join(outside, "x")
	_, _, err = shell.NewShell(&shell.Options{WorkingDir: project}).Exec(ctx, "touch "+target)
	require.Error(t, err)
	require.NoFileExists(t, target)
	if runtime.GOOS == "darwin" {
		_, _, err = shell.NewShell(&shell.Options{WorkingDir: project}).Exec(ctx, "touch ok && git init -q r && cd r && touch f && git add f")
		require.NoError(t, err)
	}
}
