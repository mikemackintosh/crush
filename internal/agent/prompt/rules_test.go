package prompt

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseRuleFile_WithFrontmatter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "go-rules.md")
	content := `---
paths:
  - "**/*.go"
  - "internal/**"
---
# Go Rules

Use table-driven tests. Run gofumpt before committing.
`
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	rule, err := ParseRuleFile(path)
	require.NoError(t, err)
	require.Equal(t, path, rule.Path)
	require.Equal(t, []string{"**/*.go", "internal/**"}, rule.Paths)
	require.Contains(t, rule.Content, "# Go Rules")
	require.NotContains(t, rule.Content, "---")
}

func TestParseRuleFile_NoFrontmatter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "general.md")
	content := `# General Rules

Always write comments for exported functions.
`
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	rule, err := ParseRuleFile(path)
	require.NoError(t, err)
	require.Empty(t, rule.Paths)
	require.Contains(t, rule.Content, "# General Rules")
}

func TestLoadRules_Mixed(t *testing.T) {
	dir := t.TempDir()

	// Always-loaded rule (no paths:)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "always.md"), []byte("---\n---\nAlways do X.\n"), 0o644))

	// Path-scoped rule
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scoped.md"), []byte("---\npaths:\n  - \"**/*.py\"\n---\nPython rules here.\n"), 0o644))

	always, scoped := LoadRules([]string{dir}, "/nonexistent")
	require.Len(t, always, 1)
	require.Equal(t, "Always do X.", always[0].Content)

	require.Len(t, scoped, 1)
	require.Equal(t, []string{"**/*.py"}, scoped[0].Patterns)
}

func TestFilterScopedRules(t *testing.T) {
	rules := []ScopedRule{
		{
			ContextFile: ContextFile{Path: "go.md", Content: "Go stuff"},
			Patterns:    []string{"**/*.go"},
		},
		{
			ContextFile: ContextFile{Path: "py.md", Content: "Python stuff"},
			Patterns:    []string{"**/*.py"},
		},
	}

	touched := []string{"internal/agent/coordinator.go", "scripts/run.py"}
	matched := FilterScopedRules(rules, touched)
	require.Len(t, matched, 2) // Both match

	// Only Go files touched
	matched = FilterScopedRules(rules, []string{"main.go"})
	require.Len(t, matched, 1)
	require.Equal(t, "go.md", matched[0].Path)

	// No files touched
	matched = FilterScopedRules(rules, nil)
	require.Nil(t, matched)
}
