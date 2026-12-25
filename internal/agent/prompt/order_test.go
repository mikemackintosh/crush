package prompt

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

// Providers reuse a cached prompt only if it starts with the same text.
func TestContextFilesKeepTheirOrder(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("CRUSH_DISABLE_PROVIDER_AUTO_UPDATE", "1")
	dir := t.TempDir()
	names := []string{"AGENTS.md", "CLAUDE.local.md", "CLAUDE.md", "GEMINI.md"}
	for _, name := range names {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644))
	}
	store, err := config.Init(dir, "", false)
	require.NoError(t, err)

	for range 20 {
		var project []string
		for _, f := range loadContextFiles(append(names, "AGENTS.md"), dir, store) {
			project = append(project, f.Content)
		}
		require.Equal(t, names, project)
	}
}
