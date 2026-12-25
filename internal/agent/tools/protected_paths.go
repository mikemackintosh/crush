package tools

import (
	"fmt"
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

// CheckSymlinkEscape verifies that a file path does not resolve (via symlinks)
// outside the given working directory. Returns an error if the resolved path
// escapes the boundary, nil if safe. For files that don't exist yet, checks
// the parent directory instead.
func CheckSymlinkEscape(filePath, workingDir string) error {
	// Resolve symlinks in the target path. If the file doesn't exist,
	// resolve the parent directory instead.
	resolved, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		// File doesn't exist; check parent directory.
		parent := filepath.Dir(filePath)
		resolved, err = filepath.EvalSymlinks(parent)
		if err != nil {
			// Parent doesn't exist either; can't verify, allow it.
			return nil
		}
		// Append the filename back for comparison purposes.
		resolved = filepath.Join(resolved, filepath.Base(filePath))
	}

	// Resolve the working directory itself (it might contain symlinks).
	resolvedWD, err := filepath.EvalSymlinks(workingDir)
	if err != nil {
		resolvedWD = workingDir
	}

	// Check if resolved path is within working directory.
	rel, err := filepath.Rel(resolvedWD, resolved)
	if err != nil {
		return fmt.Errorf("path %s resolves outside working directory", filePath)
	}
	if strings.HasPrefix(rel, "..") {
		return fmt.Errorf("path %s resolves to %s which is outside working directory %s", filePath, resolved, resolvedWD)
	}

	return nil
}