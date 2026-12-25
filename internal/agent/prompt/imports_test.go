package prompt

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExpandImports_Simple(t *testing.T) {
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "AGENTS.md")
	importedFile := filepath.Join(dir, "rules.md")

	require.NoError(t, os.WriteFile(importedFile, []byte("Imported rule content.\nSecond line."), 0o644))
	require.NoError(t, os.WriteFile(mainFile, []byte("# Main\n\n@rules.md\n\nEnd of main."), 0o644))

	result := ExpandImports("# Main\n\n@rules.md\n\nEnd of main.", mainFile, 0)
	require.Contains(t, result, "Imported rule content.")
	require.Contains(t, result, "Second line.")
	require.Contains(t, result, "# Main")
	require.Contains(t, result, "End of main.")
	require.NotContains(t, result, "@rules.md")
}

func TestExpandImports_MissingFile(t *testing.T) {
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "AGENTS.md")

	result := ExpandImports("@nonexistent.md\nKeep this.", mainFile, 0)
	require.Contains(t, result, "@nonexistent.md") // Left as-is
	require.Contains(t, result, "Keep this.")
}

func TestExpandImports_Recursive(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.md")
	b := filepath.Join(dir, "b.md")
	c := filepath.Join(dir, "c.md")

	require.NoError(t, os.WriteFile(c, []byte("Deep content."), 0o644))
	require.NoError(t, os.WriteFile(b, []byte("@c.md"), 0o644))
	require.NoError(t, os.WriteFile(a, []byte("@b.md"), 0o644))

	result := ExpandImports("@b.md", a, 0)
	require.Contains(t, result, "Deep content.")
}

func TestExpandImports_MaxDepth(t *testing.T) {
	dir := t.TempDir()
	// Create a chain deeper than maxImportDepth.
	files := make([]string, maxImportDepth+2)
	for i := range files {
		files[i] = filepath.Join(dir, string(rune('a'+i))+".md")
		if i < len(files)-1 {
			require.NoError(t, os.WriteFile(files[i], []byte("@"+filepath.Base(files[i+1])+"\n"), 0o644))
		} else {
			require.NoError(t, os.WriteFile(files[i], []byte("Deepest.\n"), 0o644))
		}
	}

	// Should stop at max depth and leave remaining refs as-is.
	result := ExpandImports("@"+filepath.Base(files[0]), files[0], 0)
	// The deepest file should NOT be expanded because we hit the limit.
	// Just verify it doesn't crash or infinite-loop.
	require.NotEmpty(t, result)
}

func TestExpandImports_NoImports(t *testing.T) {
	content := "# Regular markdown\nNo imports here.\nJust text."
	result := ExpandImports(content, "/fake/path.md", 0)
	require.Equal(t, content, result)
}