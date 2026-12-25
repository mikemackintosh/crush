package prompt

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// maxImportDepth limits recursive @import expansion to prevent cycles.
const maxImportDepth = 4

// importPattern matches @references at the start of a line (after optional whitespace).
// Format: @path/to/file or @./relative/path
var importPattern = regexp.MustCompile(`(?m)^(\s*)@([^\s@]+)\s*$`)

// ExpandImports processes @path/to/file references in content, replacing each
// with the contents of the referenced file. Paths are resolved relative to
// basePath. Recursion is limited to maxImportDepth to prevent cycles.
func ExpandImports(content, basePath string, depth int) string {
	if depth > maxImportDepth {
		return content
	}

	result := importPattern.ReplaceAllStringFunc(content, func(match string) string {
		submatch := importPattern.FindStringSubmatch(match)
		if len(submatch) < 3 {
			return match
		}

		indent := submatch[1]
		refPath := submatch[2]

		// Resolve relative to the base path's directory.
		resolved := refPath
		if !filepath.IsAbs(refPath) {
			resolved = filepath.Join(filepath.Dir(basePath), refPath)
		}

		importedContent, err := os.ReadFile(resolved)
		if err != nil {
			// File not found; leave the reference as-is so the user sees it.
			return match
		}

		// Recursively expand imports in the imported content.
		expanded := ExpandImports(string(importedContent), resolved, depth+1)

		// Indent all lines of the imported content to match the reference indent.
		lines := strings.Split(strings.TrimSpace(expanded), "\n")
		var buf strings.Builder
		for i, line := range lines {
			if i > 0 {
				buf.WriteString("\n")
			}
			if line != "" {
				buf.WriteString(indent + line)
			} else {
				buf.WriteString(line)
			}
		}

		return buf.String()
	})

	return result
}