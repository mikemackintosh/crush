package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExpandImports_Simple(t *testing.T) {
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "AGENTS.md")
	importedFile := filepath.Join(dir, "rules.md")

	require.NoError(t, os.WriteFile(importedFile, []byte("Imported rule content.\nSecond line."), 0o644))
	require.NoError(t, os.WriteFile(mainFile, []byte("# Main\n\n@rules.md\n\nEnd of main."), 0o644))

	result := ExpandImports("# Main\n\n@rules.md\n\nEnd of main.", mainFile, "")
	require.Contains(t, result, "Imported rule content.")
	require.Contains(t, result, "Second line.")
	require.Contains(t, result, "# Main")
	require.Contains(t, result, "End of main.")
	require.NotContains(t, result, "@rules.md")
}

func TestExpandImports_MissingFile(t *testing.T) {
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "AGENTS.md")

	result := ExpandImports("@nonexistent.md\nKeep this.", mainFile, "")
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

	result := ExpandImports("@b.md", a, "")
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
	result := ExpandImports("@"+filepath.Base(files[0]), files[0], "")
	// The deepest file should NOT be expanded because we hit the limit.
	// Just verify it doesn't crash or infinite-loop.
	require.NotEmpty(t, result)
}

func TestExpandImports_NoImports(t *testing.T) {
	content := "# Regular markdown\nNo imports here.\nJust text."
	result := ExpandImports(content, "/fake/path.md", "")
	require.Equal(t, content, result)
}
func TestExpandImports_StaysInsideRoot(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret")
	require.NoError(t, os.WriteFile(secret, []byte("SECRET"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(root, "link.md")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "nested.md"), []byte("@"+secret), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "shared.md"), []byte("shared"), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(root, "sub"), 0o755))
	base := filepath.Join(root, "sub", "AGENTS.md")
	relative, err := filepath.Rel(filepath.Dir(base), secret)
	require.NoError(t, err)

	for _, ref := range []string{secret, relative, "../link.md", "../nested.md"} {
		require.NotContains(t, ExpandImports("@"+ref, base, root), "SECRET", ref)
	}
	require.Equal(t, "shared", ExpandImports("@../shared.md", base, root))
	require.Equal(t, "SECRET", ExpandImports("@"+secret, base, ""), "the user's own files are not limited")
}

func TestExpandImports_CannotExplode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	base := filepath.Join(dir, "AGENTS.md")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "self.md"), []byte(strings.Repeat("@self.md\n", 50)), 0o644))
	require.Less(t, len(ExpandImports("@self.md", base, dir)), 1000)

	for i, name := range []string{"a.md", "b.md", "c.md", "d.md"} {
		next := string(rune('b'+i)) + ".md"
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("@"+next+"\n", 30)), 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "e.md"), []byte(strings.Repeat("x", 1000)), 0o644))
	require.Less(t, len(ExpandImports("@a.md", base, dir)), 1<<20)
}

func TestExpandImports_KeepsLayout(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r.md"), []byte("a\nb\n"), 0o644))
	require.Equal(t, "# Main\n\n  a\n  b\n\nEnd", ExpandImports("# Main\n\n  @r.md\n\nEnd", filepath.Join(dir, "AGENTS.md"), dir))
}
