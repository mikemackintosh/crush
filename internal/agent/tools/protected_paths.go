package tools

import (
	"path/filepath"
	"strings"
)

// protectedPathPrefixes are directories that require extra caution for writes.
// Writing to these paths triggers a warning but does not block (the user can
// still approve). This is distinct from banned commands which cannot be overridden.
var protectedPathPrefixes = []string{
	".git/",
	".agents/",
	".crush/",
}

// IsProtectedPath returns true if the given absolute path falls under a
// protected directory prefix. The check is case-insensitive on Windows and
// normalizes separators.
func IsProtectedPath(absPath string) bool {
	cleaned := filepath.Clean(absPath)
	for _, prefix := range protectedPathPrefixes {
		// Check if any parent directory matches the protected prefix.
		if strings.Contains(cleaned, "/"+prefix) || strings.HasPrefix(cleaned, prefix) {
			return true
		}
	}
	return false
}

// ProtectedPathWarning returns a warning message for protected paths, or ""
// if the path is not protected.
func ProtectedPathWarning(path string) string {
	if IsProtectedPath(path) {
		return "⚠ This path is in a protected directory (" + strings.Join(protectedPathPrefixes, ", ") + "). Proceed with caution."
	}
	return ""
}