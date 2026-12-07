# RPall-Agent — Go CLI/TUI Implementation Plan

Custom terminal CLI/TUI (`rpall`) built in Go on top of `agy` (`agy acp` backend). All agent logic, tools, sandbox, skills, plugins, MCP, and `/` workflows run through `agy`; only the terminal UI, logo, and `/` UX are custom.

## 1. Constraints & Ground Rules

- Do **not** patch or modify `/home/ripall/.local/bin/agy`.
- Keep 100% terminal CLI/TUI (no GUI/Electron/WebView).
- Verify exact JSON payloads of `agy acp`, `agy usage --json`, and `agy models` on the host before writing parsers.

## 2. Prerequisites on Host

Already installed:
- `agy` (`/home/ripall/.local/bin/agy`, Antigravity ACP Server `1.5.25`)
- `git` `2.43.0`

Need to install before Phase 1:
- **Go** (`1.22+` recommended; currently not installed).

Go TUI libraries (add via `go get` in Phase 1):
- `github.com/charmbracelet/bubbletea` — TUI event loop
- `github.com/charmbracelet/bubbles` — textinput/textarea, viewport, spinner, list
- `github.com/charmbracelet/lipgloss` — layout, borders, colors, custom logo styling
- `github.com/charmbracelet/glamour` — streaming markdown rendering

## 3. Architecture & Data Flow

```text
User Terminal
   │
   ▼
RPall-Agent TUI (Go / Bubble Tea)
   ├── Custom ASCII Logo & Header
   ├── Input + "/" Autocomplete Popup
   ├── Stream Renderer (markdown, thoughts, tool calls, diffs)
   └── Modals (/model picker, /usage table, /resume picker, permissions)
   │
   ├──► internal/commands/router.go
   │       ├── Agent/Skill "/" ──► ACP `session/prompt`
   │       ├── "/usage"        ──► `agy usage --json`
   │       ├── "/model"        ──► ACP config (`session/set_config_option`) / `agy models`
   │       └── Local TUI "/"   ──► `/clear`, `/resume`, `/help`, `/theme`, `/exit`
   │
   ▼
internal/acp/client.go (JSON-RPC 2.0 over stdin/stdout)
   │
   ▼
Subprocess: `agy acp`
```

### ACP Handshake & Session Lifecycle
1. Spawn `agy acp` (`stdin`/`stdout` pipes, `stderr` redirected to log file or debug buffer).
2. Send `initialize` (`protocolVersion: 1`, `clientCapabilities`).
3. Send `session/new` (with `cwd`, `mcpServers: []`) or `session/resume` / `session/load`.
4. Listen continuously for server notifications & requests:
   - `session/update`: streaming text deltas, thinking deltas, tool calls, diffs, and `available_commands_update` (dynamic `/` list).
   - Permission / elicitation requests from server -> pause in TUI modal -> send JSON-RPC response back.

### `/` Command Routing Parity
1. **Agent & Skill `/` (`/plan`, `/goal`, `/grill-me`, `/learn`, custom skills, plugins):**
   - Populated dynamically from ACP `available_commands_update`.
   - Sent verbatim in `session/prompt`.
2. **`/usage`:**
   - Intercepted by TUI router.
   - Executes `agy usage --json` asynchronously, parses JSON, displays quota bars/tables in TUI.
3. **`/model`:**
   - Reads available models/thinking levels from ACP `session/new` config options and/or `agy models`.
   - Switches active model via ACP `session/set_config_option` (or starts/resumes session with selected model if needed).
4. **Local TUI `/`:**
   - `/clear` -> `session/new`
   - `/resume` -> `session/list` + picker -> `session/resume` or `session/load`
   - `/help` -> show all built-in + ACP commands
   - `/theme` -> switch `lipgloss` palette
   - `/exit` / `/quit` -> close `stdin` & wait/terminate `agy acp`

## 4. Target Directory Layout

```text
/home/ripall/RPall-Agent/
├── cmd/
│   └── rpall/
│       └── main.go
├── internal/
│   ├── acp/
│   │   ├── client.go       # subprocess `agy acp` + JSON-RPC 2.0 stdio loop
│   │   ├── types.go        # ACP request/response/notification structs
│   │   └── cli_bridge.go   # `agy usage --json` and `agy models` runners
│   ├── commands/
│   │   └── router.go       # `/` command classification & autocomplete merge
│   └── tui/
│       ├── app.go          # Bubble Tea root model
│       ├── logo.go         # custom ASCII logo & header
│       ├── chat.go         # viewport, markdown (`glamour`), tool/diff blocks
│       ├── input.go        # input bar + `/` autocomplete popup
│       ├── modals.go       # permission prompt, `/model`, `/usage`, `/resume`
│       └── styles.go       # lipgloss styles & themes
├── go.mod
├── GEMINI.md
└── PLAN.md
```

## 5. Build Phases

### Phase 0 — Environment & Schema Discovery
- Check/install Go (`go version`).
- Verify `agy` auth status and capture live JSON shapes from:
  - `agy usage --json`
  - `agy models`
  - `agy acp` (`initialize` + `session/new` + `available_commands_update` + `session/prompt` stream).

### Phase 1 — ACP Core (`internal/acp`)
- `go mod init rpall-agent`
- Implement JSON-RPC 2.0 stdio client (`client.go`, `types.go`) with concurrent reader/writer, request ID correlation, and server-initiated request handling (permissions).
- Implement CLI bridge (`cli_bridge.go`) for `agy usage --json` and `agy models`.
- Unit tests with mock stdio JSON-RPC streams + integration smoke test against `agy acp`.

### Phase 2 — TUI Shell & Custom Logo (`internal/tui`)
- Implement `logo.go` (custom RPall-Agent ASCII banner + session metadata line).
- Implement `app.go`, `input.go`, `chat.go`, `styles.go` with Bubble Tea + `glamour`.
- Wire streaming `session/update` events into chat viewport without flicker.
- Merge ACP `available_commands_update` + local `/` commands into `/` autocomplete popup.

### Phase 3 — `/` Commands, Modals & Session Management
- Wire `/usage` modal/card from `agy usage --json`.
- Wire `/model` picker from ACP session config / `agy models`.
- Wire `/resume` picker (`session/list` -> `session/resume` / `session/load`) and `/clear` (`session/new`).
- Wire permission Allow/Deny modal for tool execution requests.

### Phase 4 — Polish & Install
- CLI flags passthrough (`--cwd`, `--model`, `--resume`, `--sandbox`, etc.).
- Build binary (`go build -o ~/.local/bin/rpall ./cmd/rpall`).
- End-to-end verification: startup logo, normal chat, tool approval, `/plan`, `/model`, `/usage`, `/clear`, `/resume`, `/exit`.

## 6. Recent Updates (OWL-AGENT)

- **Rebrand & Packaging (`OWL-AGENT`):** Implemented under `cmd/owl` (`bin/owl`, installed to `~/.local/bin/owl`) while keeping `/home/ripall/.local/bin/agy` untouched; primary detailed blueprint maintained in `PLAN-V2.md`.
- **Monochrome Black & White Theme (OpenCode-style):** Switched default `"dark"` and `"light"` palettes in `internal/tui/styles.go` to pure achromatic black/white/grayscale (`IsMono: true`, neutral borders, high-contrast B&W selection, no blue). Added custom `monoDarkGlamourStyle` and `monoLightGlamourStyle` in `internal/tui/render.go` via `glamour.WithStylesFromJSONBytes` so markdown headings, links, and code blocks render in grayscale; optional colored themes (`dracula`, `nord`, `catppuccin`) remain available via `/theme`.
- **Snowy-White Pixel-Art Owl & Big Wordmark:** Replaced the small ASCII mascot in `internal/tui/logo.go` with a 24x19 pixel-art owl rendered via Unicode half-blocks (`▀`, `▄`, `█`, 24x10 cells) in white/grayscale (`owlPaletteDark`, `owlPaletteLight`, and `--no-color` fallback), paired with a 5-line block-letter `OWL-AGENT` wordmark (`owlWordmarkLeft` + `owlWordmarkRight`) in a responsive welcome banner.
- **`Shift+Tab` Execution Mode Cycling:** Added `Shift+Tab` keybinding in `internal/tui/app.go` and `internal/tui/msgs.go` to cycle `default` → `accept-edits` → `auto` → `plan` via ACP `session/set_config_option`, with optimistic header updates, monotonic `configSeq` stale-response protection, error rollback, and shortcut hints in the welcome banner, footer (`internal/tui/logo.go`), and `/help` modal (`internal/tui/modals.go`).
- **`@file` Tagging, Clipboard Paste & Reply Copy:** Added workspace `@file`/`@folder` autocomplete (`internal/tui/files.go`, `internal/tui/input.go`), clipboard image/path paste (`Ctrl+V`) & attachment clear (`Ctrl+X`) (`internal/tui/clipboard.go`), last-reply copy (`/copy`, `Ctrl+Y`), inline process timeline rendering (`internal/tui/chat.go`), and native terminal text selection.
- **Test Coverage:** Added/updated TUI unit tests in `internal/tui/app_test.go` (`TestOwlBannerRendered`, `TestOwlPixelArtDimensions`, `TestMonochromeThemeAndGlamour`, `TestShiftTabCyclesMode`, `TestAtFileAutocompleteDoesNotSubmit`, `TestPasteImageAndCopyReply`) and `internal/tui/files_test.go`.
