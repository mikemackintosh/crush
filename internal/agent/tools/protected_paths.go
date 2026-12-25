package tools

import "github.com/charmbracelet/crush/internal/permission"

// ProtectedPathWarning returns a note for the model about a write to a
// protected path, or "" if path is an ordinary one. The user has approved
// the write by then; see [permission.IsProtected] for what that guards.
func ProtectedPathWarning(path string) string {
	if permission.IsProtected(path) {
		return "⚠ This file configures or runs things outside this edit. Proceed with caution."
	}
	return ""
}
