package permission

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/crush/internal/fsext"
)

// protectedDirs hold files that git, Crush, an editor or another agent runs
// or obeys without asking. Whoever writes there can run commands later.
var protectedDirs = []string{
	".git", ".husky", ".crush", ".agents", ".claude", ".vscode", ".idea",
}

// protectedFiles configure Crush. The crushrc forms are run as Bash, and the
// JSON forms can define hooks and MCP servers, which are commands too. The
// command rules say which ssh and sudo commands run without asking.
var protectedFiles = []string{"crushrc", ".crushrc", "crush.json", ".crush.json", "command_rules.json"}

// IsProtected reports whether path, or where it leads through symbolic
// links, is something that runs or steers later sessions. Names are compared
// without regard to case, because common file systems do the same.
func IsProtected(path string) bool {
	for _, p := range []string{filepath.Clean(path), fsext.ResolvePath(path)} {
		parts := strings.Split(strings.ToLower(filepath.ToSlash(p)), "/")
		if slices.Contains(protectedFiles, parts[len(parts)-1]) {
			return true
		}
		for _, part := range parts {
			if slices.Contains(protectedDirs, part) {
				return true
			}
		}
	}
	return false
}
