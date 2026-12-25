package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/hooks"
	"github.com/charmbracelet/crush/internal/permission"
)

// BatchValidator pre-validates a set of tool calls through hooks and
// permission checks before any of them execute. This is the "Code Mode"
// optimization: instead of N sequential hook+permission rounds for N tool
// calls, all N are validated in a single pass.
type BatchValidator struct {
	hookRunner *hooks.Runner
	perms      permission.Service
}

// ValidationResult holds the outcome of validating one tool call.
type ValidationResult struct {
	Call     fantasy.ToolCall
	Allowed  bool
	Blocked  string // Reason if blocked; empty means allowed
	Halt     bool   // If true, stop the entire turn
	Input    string // Potentially modified input from hooks
}

// NewBatchValidator creates a validator for batch pre-checks.
func NewBatchValidator(runner *hooks.Runner, perms permission.Service) *BatchValidator {
	return &BatchValidator{hookRunner: runner, perms: perms}
}

// ValidateAll runs PreToolUse hooks and permission checks for all calls
// in a single pass. Returns results indexed by position matching the input.
func (bv *BatchValidator) ValidateAll(ctx context.Context, sessionID string, calls []fantasy.ToolCall) []ValidationResult {
	results := make([]ValidationResult, len(calls))

	for i, call := range calls {
		result := ValidationResult{
			Call:    call,
			Allowed: true,
			Input:   call.Input,
		}

		// Run PreToolUse hook if available.
		if bv.hookRunner != nil && bv.hookRunner.Has(hooks.EventPreToolUse) {
			hookResult, err := bv.hookRunner.Run(ctx, hooks.EventPreToolUse, sessionID, call.Name, call.Input)
			if err != nil {
				slog.Warn("Batch hook error, allowing call", "tool", call.Name, "error", err)
			} else {
				if hookResult.Decision == hooks.DecisionDeny || hookResult.Halt {
					result.Allowed = false
					result.Blocked = fmt.Sprintf("blocked by hook: %s", hookResult.Reason)
					result.Halt = hookResult.Halt
				}
				if hookResult.UpdatedInput != "" {
					result.Input = hookResult.UpdatedInput
				}
			}
		}

		// Check permissions (skip if hook already denied).
		if result.Allowed && bv.perms != nil {
			granted, err := bv.perms.Request(ctx, permission.CreatePermissionRequest{
				SessionID:  sessionID,
				ToolCallID: call.ID,
				ToolName:   call.Name,
				Action:     "execute",
			})
			if err != nil {
				slog.Warn("Batch permission error, allowing call", "tool", call.Name, "error", err)
			} else if !granted {
				result.Allowed = false
				result.Blocked = "permission denied"
			}
		}

		results[i] = result
	}

	return results
}

// SummarizeBlocked returns a human-readable summary of blocked calls,
// suitable for sending back to the model as feedback.
func SummarizeBlocked(results []ValidationResult) string {
	var blocked []string
	for _, r := range results {
		if !r.Allowed {
			blocked = append(blocked, fmt.Sprintf("- %s (%s): %s", r.Call.Name, r.Call.ID, r.Blocked))
		}
	}
	if len(blocked) == 0 {
		return ""
	}
	return "Some tool calls were blocked during batch validation:\n" + strings.Join(blocked, "\n")
}

// HasHalt returns true if any result requires halting the turn.
func HasHalt(results []ValidationResult) bool {
	for _, r := range results {
		if r.Halt {
			return true
		}
	}
	return false
}

// IsEditOrReadTool returns true for tools that are safe to batch-approve
// in Code Mode (file edits, reads, searches). Bash, network, and other
// side-effectful tools are excluded.
var codeModeTools = map[string]bool{
	"edit":      true,
	"multiedit": true,
	"write":     true,
	"view":      true,
	"glob":      true,
	"grep":      true,
	"ls":        true,
	"rename":    true,
}

// IsCodeModeTool returns true if the tool is eligible for Code Mode
// batch approval.
func IsCodeModeTool(name string) bool {
	return codeModeTools[name]
}