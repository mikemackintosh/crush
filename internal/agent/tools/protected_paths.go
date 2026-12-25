package tools

import (
	"fmt"

	"github.com/charmbracelet/crush/internal/fsext"
	"github.com/charmbracelet/crush/internal/permission"
)

// IsProtectedPath reports whether path runs or steers later sessions; see
// [permission.IsProtected].
func IsProtectedPath(path string) bool {
	return permission.IsProtected(path)
}

// ProtectedPathWarning returns a note for the model about a write to a
// protected path, or "" if path is an ordinary one. The write has been
// approved by then.
func ProtectedPathWarning(path string) string {
	if IsProtectedPath(path) {
		return "⚠ This file configures or runs things outside this edit. Proceed with caution."
	}
	return ""
}

// CheckSymlinkEscape returns an error if writing to filePath would reach
// outside workingDir, directly or through symbolic links. Neither the file
// nor its parent directories have to exist.
func CheckSymlinkEscape(filePath, workingDir string) error {
	if fsext.IsWithin(filePath, workingDir) {
		return nil
	}
	return fmt.Errorf("path %s resolves to %s which is outside working directory %s", filePath, fsext.ResolvePath(filePath), workingDir)
}
