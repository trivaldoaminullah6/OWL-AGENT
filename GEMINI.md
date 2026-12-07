# OWL-AGENT Project Instructions

Read `/home/ripall/OWL-AGENT/PLAN-V2.md` (primary blueprint, superseding `PLAN.md`) before starting any implementation work.

## Project Goal

Build **OWL-AGENT**, a lightweight Go CLI/TUI wrapper (`bubbletea` + `lipgloss` + `glamour`) that uses `agy acp` as its backend agent engine while providing a custom terminal UI, custom Owl ASCII logo, `@file` tagging, clipboard image paste, and full `/` command parity (including `/usage`, `/model`, `/clear`, `/resume`, `/copy`, and agent/skill `/` commands).

## Rules

- Keep `/home/ripall/.local/bin/agy` untouched.
- Never hardcode guessed ACP or CLI JSON schemas: during Phase 0, inspect live outputs from `agy acp` (`initialize`, `session/new`, `session/update`), `agy usage --json`, and `agy models` first.
- Keep it 100% terminal CLI/TUI; no GUI/WebView dependencies.
- Keep code modular under `cmd/owl` and `internal/{acp,commands,config,debuglog,tui}` as outlined in `PLAN-V2.md`.
- Always check if `go` is installed first; if missing, guide or install Go before initializing `go.mod`.
