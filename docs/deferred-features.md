# Deferred Features (Items 17-24)

These Claude Code features are planned for future implementation but deprioritized behind Phase 1 and Phase 2 work.

## 17. Remote Control
Continue local session from phone/browser. Requires server infrastructure.

## 18. GitHub Actions / GitLab CI Integration
Automated PR review, issue triage via CI pipelines.

## 19. VS Code / JetBrains / Desktop / Web Surfaces
Multi-surface support with shared settings/MCP/memory. Crush is currently TUI-only.

## 20. Server-side Classifier Review
Anthropic-hosted safety checks replacing client-side classifier requests.

## 21. dontAsk Mode
Deny-all-for-prompts mode for locked-down CI environments.

## 22. Code Mode
Batch tool calls through classifier once before execution, reducing round-trips.

## 23. Symlink Checking
Validates write targets don't resolve outside working directory. Security hardening.

## 24. /doctor prompt-audit
Checks instruction files (AGENTS.md, CLAUDE.md) for outdated/conflicting content.