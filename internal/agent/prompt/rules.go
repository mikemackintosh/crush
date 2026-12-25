package prompt

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// RuleFile represents a parsed rule file with optional path-scoping frontmatter.
type RuleFile struct {
	Path    string
	Content string   // Body content (frontmatter stripped)
	Paths   []string // Glob patterns; empty means always-load
}

// ParseRuleFile reads a markdown file and extracts YAML frontmatter.
// Frontmatter format:
//
//	---
//	paths:
//	  - "**/*.go"
//	  - "internal/**"
//	---
//	Rule body here...
func ParseRuleFile(filePath string) (*RuleFile, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	var lines []string
	inFrontmatter := false
	frontmatterDone := false
	var paths []string
	inPaths := false
	firstLine := true

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		// Check for frontmatter start only on the very first line.
		if firstLine {
			firstLine = false
			if trimmed == "---" {
				inFrontmatter = true
				continue
			}
			// No frontmatter; this line and all others are body.
			lines = append(lines, line)
			continue
		}

		if !frontmatterDone {
			if trimmed == "---" && inFrontmatter {
				frontmatterDone = true
				inFrontmatter = false
				inPaths = false
				continue
			}
			if inFrontmatter {
				if strings.HasPrefix(trimmed, "paths:") {
					inPaths = true
					continue
				}
				if inPaths && strings.HasPrefix(trimmed, "- ") {
					p := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
					p = strings.Trim(p, "\"'")
					if p != "" {
						paths = append(paths, p)
					}
					continue
				}
				if inPaths && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
					inPaths = false
				}
			}
			continue
		}

		lines = append(lines, line)
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	body := strings.Join(lines, "\n")
	body = strings.TrimSpace(body)

	return &RuleFile{
		Path:    filePath,
		Content: body,
		Paths:   paths,
	}, nil
}

// LoadRules discovers and parses rule files from the given directories.
// Returns both always-loaded rules and path-scoped rules separately.
func LoadRules(dirs []string, workingDir string) (always []ContextFile, scoped []ScopedRule) {
	for _, dir := range dirs {
		fullDir := dir
		if !filepath.IsAbs(dir) {
			fullDir = filepath.Join(workingDir, dir)
		}

		info, err := os.Stat(fullDir)
		if err != nil || !info.IsDir() {
			continue
		}

		filepath.WalkDir(fullDir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(path))
			if ext != ".md" && ext != ".markdown" {
				return nil
			}

			rule, err := ParseRuleFile(path)
			if err != nil || rule.Content == "" {
				return nil
			}

			if len(rule.Paths) == 0 {
				always = append(always, ContextFile{Path: path, Content: rule.Content})
			} else {
				scoped = append(scoped, ScopedRule{
					ContextFile: ContextFile{Path: path, Content: rule.Content},
					Patterns:    rule.Paths,
				})
			}
			return nil
		})
	}
	return always, scoped
}

// ScopedRule pairs a context file with its glob patterns.
type ScopedRule struct {
	ContextFile
	Patterns []string
}

// FilterScopedRules returns only the rules whose patterns match at least one
// of the given file paths. If touchedFiles is empty, no scoped rules match.
func FilterScopedRules(rules []ScopedRule, touchedFiles []string) []ContextFile {
	if len(touchedFiles) == 0 {
		return nil
	}

	var matched []ContextFile
	for _, rule := range rules {
		for _, pattern := range rule.Patterns {
			for _, tf := range touchedFiles {
				ok, err := doublestar.Match(pattern, tf)
				if err == nil && ok {
					matched = append(matched, rule.ContextFile)
					break
				}
			}
			if len(matched) > 0 && matched[len(matched)-1].Path == rule.Path {
				break // Already matched this rule, move to next
			}
		}
	}
	return matched
}
