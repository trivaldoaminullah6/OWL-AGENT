# OWL-AGENT

Terminal CLI/TUI wrapper in Go (`bubbletea` + `lipgloss` + `glamour`) using unmodified `agy acp` as its backend agent engine.

## Install

```bash
make install
```

Installs `~/.local/bin/owl` without modifying `/home/ripall/.local/bin/agy`.

## Usage

```bash
owl                     # Launch interactive TUI
owl --model gemini-4-carbon-low
owl --session <id>      # Load an existing session
owl --plain "Reply OK"  # Non-TUI single-prompt mode
```

### Flags

- `--agy-path <path>`: Override `agy` binary path (priority: flag > `OWL_AGY_PATH` > `~/.config/owl/config.toml` > `PATH`)
- `--cwd <dir>`: Working directory for ACP session
- `--add-dir <dir>`: Add additional directory to workspace (repeatable)
- `--model <id>`: Initial model ID
- `--agent <name>`: Agent passed to `agy acp`
- `--mode <mode>`: Initial mode (`default`, `accept-edits`, `auto`, `plan`)
- `--sandbox`: Run `agy acp` with `--sandbox`
- `--session <id>`: Load saved session on startup
- `--debug`: Write redacted JSON-RPC + stderr log to `~/.local/state/owl/debug-<timestamp>.log`
- `--no-color`: Disable terminal colors
- `--plain`: Single-prompt non-TUI mode
- `--version`: Print version

### Slash Commands & Shortcuts

- Local TUI: `/clear`, `/resume`, `/model`, `/usage`, `/theme`, `/copy`, `/help`, `/debug`, `/exit` (`/quit`)
- Agent/Skill: Populated dynamically via ACP `available_commands_update` (e.g. `/plan`, `/goal`, `/grill-me`, `/compact`)
- Conflict resolution: raw `/name` selects `local`; popup selection or `/local:<name>` / `/agent:<name>` picks explicit source.
- `@file`: Autocomplete and embed workspace files/folders/images into the prompt
- `Ctrl+V`: Paste clipboard image (Wayland/X11) or text (`Ctrl+X` clears attached images)
- `Ctrl+Y` / `/copy`: Copy last assistant response to clipboard (native terminal highlight + `Ctrl+Shift+C` also works)

## Manual Release Checklist

- Verify `agy --version` and checksum remain unchanged
- Run `make vet && make test-race`
- Test interactive TUI: streaming long markdown, `@file` tagging, `Ctrl+V` image paste, terminal resize, permission allow/reject/cancel, `/usage`, `/model`, `/resume`, `/clear`, double `Ctrl+C` exit
- Confirm zero leftover `agy acp` or child MCP processes after normal exit and `Ctrl+C`
