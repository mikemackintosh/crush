# Deferred Features (Items 17-24)

These Claude Code features are planned for future implementation but deprioritized behind Phase 1 and Phase 2 work.

## 17. Remote Control
**Status: Not started.** Continue local session from phone/browser. Requires server infrastructure — big lift.

## 18. GitHub Actions / GitLab CI Integration
**Status: Not started.** Automated PR review, issue triage via CI pipelines. Separate repo concern.

## 19. VS Code / JetBrains / Desktop / Web Surfaces
**Status: Not started.** Multi-surface support with shared settings/MCP/memory. Crush is currently TUI-only — major architectural change.

## 20. Server-side Classifier Review
**Status: Not started.** Anthropic-hosted safety checks replacing client-side classifier requests. Provider-dependent, needs API support.

## 21. dontAsk Mode
**Status: Ready to build.** Deny-all-for-prompts mode for locked-down CI environments. Straightforward permission service addition.

## 22. Code Mode
**Status: Done (`2661fdba`).** New "Code Mode" permission tier between Edit Mode and Auto Mode. Auto-approves file edits, reads, searches, renames while still prompting for bash/network. Includes `BatchValidator` in `internal/agent/batch_tool.go` for pre-validating tool calls through hooks + permissions in a single pass. Shift+Tab cycle: code → plan → edits → code-mode → auto → YOLO. Badge, banner, title suffix all wired.

## 23. Symlink Checking
**Status: Done (`696a294a`).** `CheckSymlinkEscape()` in `internal/agent/tools/protected_paths.go` resolves symlinks and verifies targets stay within the working directory. Wired into write, edit, and multiedit tools. Tests cover safe paths, symlink escapes, nonexistent files, bad parent symlinks.

## 24. /doctor prompt-audit
**Status: Ready to build.** Checks instruction files (AGENTS.md, CLAUDE.md) for outdated/conflicting content. Self-contained slash command.