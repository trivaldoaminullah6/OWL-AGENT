# OWL-AGENT V3: Satu TUI, Dua CLI (Claude CLI + Antigravity CLI)

Terminal CLI/TUI (`owl`) berbasis Go yang menjadi "kulit" tunggal di atas dua CLI resmi yang sudah terpasang di laptop: **Claude CLI** (`claude`) dan **Antigravity CLI** (`agy`). Semua logika agent (tool, sandbox, mode plan, skill, MCP, session) tetap dijalankan oleh CLI aslinya. OWL hanya menyediakan UI, logo, UX `/`, dan pemilih tool lewat `/ai-tool`.

Dokumen ini menggantikan bagian "Recent Updates" di `PLAN.md` dan melanjutkan `PLAN-V2.md`. Nama resmi sekarang **OWL-AGENT** (`cmd/owl`); sisa penamaan RPall dianggap legacy.

---

## 1. Tujuan & Prinsip

- Satu TUI, dua backend. Ganti backend lewat `/ai-tool`.
- Tidak menulis ulang agent loop. Tidak ada tool/sandbox buatan sendiri.
- Memakai data asli dari laptop: binary yang terpasang, login yang sudah ada, session milik CLI masing-masing.
- Tidak ada instalasi otomatis. Jika CLI belum ada, OWL hanya memberi instruksi pasang manual.
- 100% terminal (tanpa GUI/Electron/WebView).

## 2. Ground Rules

- Jangan patch atau memodifikasi `/home/ripall/.local/bin/agy` maupun binary `claude`.
- Jangan pernah membaca, menyalin, atau memakai ulang token/kredensial login milik kedua CLI. Auth sepenuhnya urusan CLI masing-masing.
- Jangan menebak format output. Rekam output nyata dulu (Phase 0), baru tulis parser.
- Fitur yang tidak didukung backend aktif disembunyikan atau menampilkan pesan jelas, bukan error mentah.
- Jangan hardcode asumsi flag/format event: kedua CLI bisa berubah antar versi.

## 3. Status Tool & Perilaku Startup

Setiap backend punya tiga status:

| Status | Arti | Perilaku |
|---|---|---|
| `missing` | binary tidak ditemukan di `PATH` | tampil abu-abu, tidak bisa dipilih, tampilkan instruksi pasang manual |
| `unauthenticated` | binary ada, belum login | tampil peringatan, arahkan user menjalankan login di CLI aslinya |
| `ready` | binary ada dan sudah login | bisa dipilih |

Deteksi: `exec.LookPath` → `--version` → pengecekan auth lewat perintah resmi CLI (diverifikasi di Phase 0). Hasil di-cache singkat dan bisa di-refresh dari modal `/ai-tool`.

Cara eksekusi (tidak boleh memblokir startup):

- Deteksi `agy` dan `claude` dijalankan **paralel**, dengan timeout **3-5 detik per CLI** (`context.WithTimeout`).
- TUI langsung tampil dengan status `checking...` untuk tiap tool, lalu diperbarui lewat `tea.Msg` begitu hasil masing-masing masuk.
- Timeout dianggap hasil tersendiri (`unknown/timeout`, bisa di-refresh), bukan `missing`.
- Aturan startup di bawah baru dievaluasi setelah deteksi selesai; sebelum itu input chat belum aktif.

Baseline host saat ini (catatan titik waktu, bukan jaminan): `agy` **1.5.25** (`ready`), `claude` **missing**. Artinya Phase 0b (Claude) menunggu pemasangan dan login manual oleh user.

Aturan startup:

1. Dua-duanya `ready` → pakai tool terakhir dari config (atau `--tool`), default ke yang pertama `ready`.
2. Satu `ready` → langsung pakai itu.
3. Tidak ada yang `ready` → tampilkan **layar instalasi manual** saja (logo + status kedua tool + instruksi). Input chat, `/` agent, dan fitur lain dinonaktifkan. Hanya `/ai-tool` (refresh status), `/help`, dan `/exit` yang aktif.

Contoh modal `/ai-tool`:

```text
 AI Tool
 ─────────────────────────────────────────
 ▸ claude-cli        ✓ ready     v<versi>
   antigravity-cli   ✗ belum terpasang
                     → pasang `agy` secara manual dulu
 ─────────────────────────────────────────
 Enter pilih · r refresh · Esc tutup
```

## 4. Arsitektur

```text
User Terminal
   │
   ▼
OWL TUI (Go / Bubble Tea)
   ├── Logo, header, footer (menampilkan tool + model + mode aktif)
   ├── Input + autocomplete "/" dan "@file"
   ├── Stream renderer (markdown, thought, tool call, diff, timeline)
   └── Modals (/ai-tool, /model, /usage, /resume, permission, /help)
   │
   ▼
internal/backend/backend.go     ← interface + Capabilities + Event
   ├── internal/backend/antigravity/   → subprocess `agy acp` (JSON-RPC 2.0, kode existing)
   └── internal/backend/claude/        → subprocess `claude` (jalur dipilih di Phase 0)
   │
   ▼
internal/detect/                ← status missing / unauthenticated / ready
internal/config/                ← ~/.config/owl/config.toml + flags
```

### 4.1 Interface Backend

```go
type Backend interface {
    ID() string                      // "claude" | "antigravity"
    Name() string                    // label untuk UI
    Capabilities() Capabilities

    Start(ctx context.Context, opts StartOptions) error
    Close() error

    NewSession(ctx context.Context, opts SessionOptions) (SessionID, error)
    ResumeSession(ctx context.Context, id SessionID) error
    ListSessions(ctx context.Context) ([]SessionInfo, error)

    Prompt(ctx context.Context, id SessionID, input Input) error // hasil lewat Events()
    Cancel(ctx context.Context, id SessionID) error
    Events() <-chan Event

    SetMode(ctx context.Context, id SessionID, mode Mode) error
    SetModel(ctx context.Context, id SessionID, model string) error // jika Capabilities.ModelSwitch
    SetThinkingLevel(ctx context.Context, id SessionID, level string) error // low|medium|high|xhigh; jika Capabilities.ThinkingLevel
    ListModels(ctx context.Context) ([]ModelInfo, error)            // jika Capabilities.Models
    CurrentModel(ctx context.Context, id SessionID) (ModelInfo, error) // wajib di semua backend

    Commands() []Command             // daftar "/" dari backend (dinamis)
    Usage(ctx context.Context) (*Usage, error) // jika Capabilities.Usage; error ErrUnsupported jika tidak
    SessionTokens(id SessionID) (TokenUsage, bool) // bool=false jika tidak dilaporkan
    RespondPermission(ctx context.Context, reqID string, d Decision) error
}
```

Tipe pendukung:

```go
type Input struct {
    Text   string
    Images []ImageAttachment // Ctrl+V / path yang ditempel (gated Capabilities.Images)
    Files  []FileAttachment  // @file sebagai embedded resource
}

type Decision struct {
    OptionID  string // opsi yang dipilih user (id dari PermissionRequest)
    Cancelled bool   // true jika dibatalkan (Ctrl+C / shutdown); OptionID diabaikan
}
```

- `Decision` wajib membedakan **selected** (`OptionID`) dan **cancelled** (`Cancelled`), supaya Ctrl+C atau shutdown tidak dianggap "deny" biasa.
- ID request dari server (mis. JSON-RPC `id` berupa `json.RawMessage`: angka atau string) dinormalisasi **di dalam adapter**; lapisan TUI hanya melihat `reqID string`.

### 4.2 Capabilities

```go
type Capabilities struct {
    Plan, Modes, Resume, Cancel, DynamicCommands, Images bool
    Models, ModelSwitch bool // daftar model / ganti model
    ThinkingLevel bool       // level thinking (low/medium/high/xhigh)
    Usage, TokenCounts bool  // kuota akun / token per turn
    ContextWindow bool       // indikator ctx N%
    SupportedModes []Mode
}
```

TUI selalu membaca `Capabilities` sebelum menampilkan fitur (Shift+Tab, `/usage`, `/model`, `/resume`, dst).

### 4.2.1 Model & Token/Usage: Wajib vs Opsional

Cek model dan token/kuota harus bisa dilakukan dari TUI. Tingkat kewajibannya berbeda per backend:

| Fitur | Antigravity (`agy`) | Claude (`claude`) |
|---|---|---|
| Lihat model aktif (header/footer) | **Wajib** | **Wajib** (minimal tampilkan nama model yang dilaporkan CLI) |
| Daftar model + ganti model (`/model`) | **Wajib** (`agy models` / `session/set_config_option`) | Opsional (best-effort) |
| Usage/kuota akun (`/usage`) | **Wajib** (`agy usage --json`) | **Tidak wajib** |
| Token per turn / per sesi | **Wajib** jika data tersedia dari ACP | Opsional (tampilkan jika ada di event) |

Aturan perilaku:

- **Jangan mengarang angka.** Hanya tampilkan token/kuota yang benar-benar dilaporkan CLI. Tidak ada estimasi sendiri yang ditampilkan sebagai fakta.
- Jika data tidak tersedia, tampilkan pesan netral, mis. `Usage tidak tersedia untuk claude-cli (tidak disediakan CLI)`, bukan error dan bukan angka kosong/0.
- Jika `agy usage --json` gagal (belum login, jaringan, format berubah), tampilkan error terstruktur di modal dan tombol retry. TUI tidak crash.
- Nilai yang ditampilkan diberi label sumber dan waktu ambil (mis. `diambil 14:02`), karena kuota berubah.
- Untuk Claude, jika CLI ternyata melaporkan token per turn di event stream, tampilkan sebagai info tambahan di footer; ini bonus, bukan syarat lulus fase.

Struktur data seragam:

```go
type ModelInfo struct {
    ID, Label string
    Provider  string   // "anthropic" | "google" | dll, hanya jika dilaporkan CLI
    Thinking  []string // level thinking jika ada
    Current   bool
}

type TokenUsage struct {
    Input, Output, Cached, Total *int // nil = tidak dilaporkan
    ContextUsed, ContextSize     *int // untuk indikator "ctx N%" (dari `usage_update` agy acp)
}

type QuotaItem struct {
    Name      string
    Used, Max *float64 // nil = tidak dilaporkan
    ResetAt   *time.Time
    Raw       json.RawMessage // payload asli untuk debug
}

type Usage struct {
    Source    string // "agy usage --json"
    FetchedAt time.Time
    Items     []QuotaItem
}
```

Pointer/`nil` dipakai agar "tidak dilaporkan" dibedakan dari "nol".

### 4.3 Event seragam

TUI hanya mengenal event ini, tidak peduli backend mana yang menghasilkannya:

| Event | Isi |
|---|---|
| `TextDelta` | potongan teks jawaban |
| `ThoughtDelta` | potongan thinking (jika ada) |
| `ToolCallStart/Update/End` | nama tool, argumen ringkas, status, output |
| `Diff` | path + hunk perubahan file |
| `PermissionRequest` | id, tool, deskripsi, opsi |
| `PlanProposal` | rencana yang menunggu approve (mode plan) |
| `ModeChanged` / `ModelChanged` | sinkronisasi header |
| `ContextUpdated` | `ContextUsed`, `ContextSize` untuk update live indikator context window di luar `TurnEnd` |
| `CommandsUpdated` | daftar `/` dinamis berubah |
| `TurnEnd` | alasan selesai + `TokenUsage` jika dilaporkan CLI (field `nil` = tidak dilaporkan) |
| `Error` | error terstruktur (jenis: auth, rate-limit, crash, protokol) |

**Catatan komponen UI baru:** event `Diff` dan `PlanProposal` membutuhkan komponen di `internal/tui/` yang **saat ini belum ada** (`chat.go` dan `modals.go` belum merendernya). Keduanya dikerjakan eksplisit sebagai tugas fase (lihat Phase 1 dan Phase 3), bukan dianggap sudah tersedia:

- Blok diff: path + hunk dengan penanda tambah/hapus, tetap terbaca di tema monokrom.
- Modal/blok rencana: menampilkan rencana, tombol approve/reject, dan keadaan "menunggu".

### 4.4 Normalisasi Mode

Mode internal OWL: `default`, `accept-edits`, `auto`, `plan`. Tiap backend punya tabel mapping sendiri ke istilah aslinya (mis. Claude: `default`, `acceptEdits`, `plan`, bypass-permissions; Agy: lewat `session/set_config_option`). Mode yang tidak punya padanan **dilewati** pada siklus `Shift+Tab` untuk backend itu. Mapping final ditentukan dari hasil Phase 0, bukan asumsi.

Urutan siklus `Shift+Tab`: **`default` → `accept-edits` → `plan` → `auto` → `default`**. `plan` ditaruh sebelum `auto` supaya menuju `plan` tidak tertahan konfirmasi `auto`.

Perilaku `Shift+Tab`:

- **Silent:** hanya memperbarui badge mode di footer. Tidak ada pesan baru di area chat.
- Ganti mode tetap lewat `SetMode` dengan update optimistis, rollback jika gagal, dan perlindungan respons usang (`configSeq`).

Mode `auto`/bypass adalah yang paling berisiko: tampilkan indikator mencolok di footer/header. Konfirmasi **tidak** muncul saat `Shift+Tab` memilih `auto`, melainkan **saat prompt pertama dikirim dalam mode `auto`** pada sesi itu. Jika user menolak, mode kembali ke `default` dan prompt tidak terkirim.

## 5. Adapter Claude: Dua Jalur (Putuskan di Phase 0)

| | Jalur 1: Headless stream-json | Jalur 2: Adapter ACP komunitas |
|---|---|---|
| Cara | `claude -p` dengan input/output `stream-json` | adapter pihak ketiga yang membungkus Claude agar bicara ACP |
| Dependensi | hanya `claude` | `claude` + Node/npx + paket adapter |
| Kode | parser event baru | `client.go` ACP existing bisa dipakai ulang |
| Risiko | format event berubah antar versi | dua lapis dependensi pihak ketiga |

**Default yang diusulkan: Jalur 1**, supaya syarat pemakaian hanya "claude terpasang". Jalur 2 menjadi fallback jika Jalur 1 tidak bisa menyediakan permission interaktif atau resume dengan baik.

**Uji prioritas pertama di Phase 0b untuk Jalur 1** (sebelum hal lain, karena menentukan layak tidaknya jalur ini):

1. **Protokol kontrol dua arah:** apakah permission interaktif dan approve rencana (plan) bisa dijawab dari klien lewat stream-json?
2. **Lifecycle proses:** apakah proses bisa long-lived (satu proses banyak turn) atau harus per-turn dengan `--resume`? Jika per-turn, ukur biaya start, kehilangan state, dan dampaknya ke streaming dan permission.

Jika salah satu tidak stabil atau tidak bisa dibuktikan, **langsung fallback ke Jalur 2** (adapter ACP) tanpa menghabiskan waktu menyempurnakan Jalur 1.

Hal yang wajib dibuktikan di Phase 0 untuk Jalur 1:

- Flag dan format event stream-json (input & output) di versi yang terpasang.
- Cara kerja mode plan dan bagaimana rencana/approve muncul di stream.
- Cara permission request diteruskan ke klien (callback/tool terpisah/prompt di stdin) dan bagaimana membalasnya.
- Cara resume/list session, serta cara memilih model.
- Cara cek status login yang resmi tanpa menyentuh file kredensial.

Jika ada fitur yang ternyata tidak bisa dibuat setara, tandai `false` di `Capabilities` dan dokumentasikan, jangan dipaksakan.

## 6. Router `/` Command

1. **Local TUI:** `/ai-tool`, `/clear`, `/resume`, `/help`, `/theme`, `/copy`, `/debug`, `/exit`, `/quit` (sesuai `internal/commands/registry.go`).
   - `internal/commands` harus **dilepas dari `internal/acp`**: tipe command memakai `backend.Command`, bukan tipe ACP, agar router tidak bergantung pada satu backend.
2. **Backend-dinamis:** daftar dari `Backend.Commands()` (Agy: `available_commands_update`; Claude: sesuai hasil Phase 0), digabung ke autocomplete dengan label sumber, mis. `[claude]` / `[agy]`.
3. **Terintersep per backend:**
   - `/usage` → `Usage()` (modal tabel/bar kuota + waktu ambil + tombol refresh). Di Antigravity wajib berfungsi. Di Claude tetap muncul di `/help` dan autocomplete dengan keterangan "tidak tersedia", lalu menampilkan pesan netral jika dipanggil.
   - `/model` → `ListModels()` + `SetModel()`. Di Antigravity wajib. Di Claude: jika `Capabilities.Models` false, `/model` hanya menampilkan model aktif (read-only).
   - Footer selalu menampilkan model aktif dan, bila tersedia, token sesi (`in/out`), tanpa memblokir render saat data belum ada.
4. Sisanya dikirim verbatim sebagai prompt ke backend aktif.

Jika nama command bentrok (backend punya `/clear` sendiri), command lokal TUI menang dan ditandai di `/help`.

## 7. Ganti Tool (`/ai-tool`)

- Session adalah milik masing-masing CLI, jadi **riwayat tidak otomatis ikut pindah**.
- Saat switch: tampilkan peringatan, tutup backend lama dengan rapi (`Close()`), start backend baru, buat session baru di `cwd` yang sama.
- Switch diblokir saat ada turn berjalan atau permission menunggu (minta user cancel dulu).
- `/resume` hanya menampilkan session milik tool aktif, dengan label tool.
- Opsional (fase lanjut): "bawa ringkasan percakapan" ke tool baru. Ringkasan dibuat dari transcript lokal OWL dan dikirim sebagai prompt pertama, dengan persetujuan user.

## 8. Config & Flags

`~/.config/owl/config.toml`:

```toml
[general]
tool = "claude"          # "claude" | "antigravity"
theme = "dark"

[claude]
bin = ""                 # kosong = cari di PATH
path = "stream-json"     # "stream-json" | "acp-adapter"

[antigravity]
bin = ""                 # kosong = cari di PATH
```

Flags baru: `--tool claude|agy`, `--cwd`, `--model`, `--resume`, `--mode`, `--no-color`, `--debug`.

Flag dan env **existing dipertahankan** agar tidak ada yang rusak: `--agy-path`, `--add-dir`, `--agent`, `--sandbox`, `--plain`, `--version`, `OWL_AGY_PATH`. Ditambah env baru `OWL_CLAUDE_PATH` dan `OWL_TOOL`. Urutan prioritas: flag > env > config > default. Config tidak boleh menyimpan API key atau token apa pun.

**Migrasi backward-compatible di `config.Load()`:** config flat lama (mis. `agy_path`, `theme` di level atas) otomatis terbaca dan dipetakan ke `[antigravity].bin` dan `[general].theme`. File lama tidak ditimpa tanpa persetujuan; jika ditulis ulang, buat cadangan lebih dulu.

## 9. Struktur Direktori Target

```text
cmd/owl/main.go
internal/
├── backend/
│   ├── backend.go          # interface, Capabilities, Event, Mode, types
│   ├── antigravity/        # adapter `agy acp` (refactor dari internal/acp)
│   │   ├── client.go
│   │   ├── types.go
│   │   └── cli_bridge.go   # `agy usage --json`, `agy models`
│   ├── claude/             # adapter Claude CLI
│   │   ├── client.go
│   │   ├── events.go       # parser event -> backend.Event
│   │   └── modes.go
│   ├── proc_linux.go       # helper process-group (Linux)
│   ├── proc_other.go       # fallback non-Linux (tanpa Pdeathsig/subreaper)
│   └── mock/               # backend palsu untuk test TUI
├── detect/                 # status tool
├── config/                 # toml + flags
├── commands/router.go
└── tui/                    # app, logo, chat, input, modals, styles, files, clipboard
testdata/
├── claude/                 # rekaman event nyata (fixture)
└── antigravity/
```

## 10. Fase Pengerjaan

Urutan: **Phase 0a → Phase 1 → Phase 2** bisa jalan lebih dulu karena hanya butuh `agy` (sudah `ready`). **Phase 0b** (Claude) menunggu user memasang dan login `claude` secara manual, lalu menjadi syarat masuk Phase 3.

### Phase 0a: Discovery & Rekaman Antigravity (`agy`)
- Catat versi `agy` yang terpasang (baseline: 1.5.25).
- Rekam output nyata ke `testdata/antigravity/`: chat sederhana, tool call, permission, mode plan (+ approve/reject), error auth, cancel, resume.
- Cek ulang perilaku `agy acp` (sudah ada di V1/V2) terhadap versi sekarang, termasuk `thought_level` dan `usage_update` (context window).
- Rekam payload nyata `agy usage --json` dan `agy models` (sukses, belum login, gagal jaringan).
- Cek apakah `agy acp` melaporkan token per turn di `session/update` atau hasil `session/prompt`.
- Tulis tabel mapping mode dan tabel kemampuan untuk `agy`.

**Selesai jika:** fixture `agy` tersimpan dan tabel capability `agy` terisi.

### Phase 0b: Discovery & Rekaman Claude (setelah install & login manual)
- Catat versi `claude`.
- **Uji prioritas:** protokol kontrol dua arah (permission + approve plan) dan lifecycle proses (long-lived vs per-turn `--resume`). Jika tidak stabil, putuskan fallback Jalur 2.
- Rekam output nyata ke `testdata/claude/`: chat sederhana, tool call, permission, mode plan (+ approve/reject), error auth, cancel, resume.
- Putuskan Jalur 1 vs Jalur 2 berdasarkan bukti.
- Cek apakah CLI melaporkan nama model aktif dan token per turn, serta apakah ada cara resmi melihat kuota. Hasilnya hanya menentukan `Capabilities`, bukan syarat lulus.
- Tulis tabel mapping mode dan tabel kemampuan untuk `claude`.

**Selesai jika:** fixture `claude` tersimpan, keputusan jalur tertulis, tabel capability terisi.

### Phase 1: Refactor ke Interface Backend (tanpa ubah perilaku)
- Buat `internal/backend` (interface, Capabilities, Event).
- Pindahkan kode `internal/acp` menjadi adapter `antigravity`.
- Ubah TUI agar hanya bicara ke `Backend` dan `Event`.
- Pastikan `thought_level` (`SetThinkingLevel`) dan indikator context window (`ContextUpdated`) tidak hilang saat refactor.
- Lepaskan `internal/commands` dari `internal/acp` (pakai `backend.Command`).
- Ekstrak helper process-group ke `internal/backend/proc_*.go` dan pakai di adapter `antigravity`.
- Implementasi **komponen UI `Diff`** (blok diff di `chat.go`) dan **`PlanProposal`** (blok/modal rencana di `chat.go`/`modals.go`), diuji lewat `mock` backend.
- Tambah `mock` backend dan jalankan test TUI yang ada di atasnya.

**Selesai jika:** semua test lama hijau, OWL berjalan persis seperti sebelumnya dengan `agy`, dan Diff + PlanProposal ter-render di test dengan `mock`.

### Phase 2: Deteksi & Layar Pilih Tool
- `internal/detect` (paralel, timeout 3-5 detik, status `checking...` lewat `tea.Msg`) + `internal/config` (v3 + migrasi config flat lama) + flag `--tool`, env `OWL_TOOL`, `OWL_CLAUDE_PATH`.
- Modal `/ai-tool` dengan status per tool, refresh, dan instruksi pasang manual.
- Layar instalasi manual saat tidak ada tool `ready`.
- Header/footer menampilkan tool aktif.

**Selesai jika:** semua kombinasi (dua ready, satu ready, nol ready, belum login) tertangani dan teruji dengan binary palsu di `PATH`.

### Phase 3: Adapter Claude
Prasyarat: Phase 0b selesai dan Phase 1 (termasuk UI `Diff` dan `PlanProposal`) sudah ada. Adapter memakai helper process-group yang sama.

Bertahap, tiap langkah punya test fixture sendiri:
1. Start/close proses, chat streaming, error handling.
2. Tool call + diff ditampilkan di timeline.
3. Permission modal (allow/deny).
4. Mode (`Shift+Tab`) termasuk `plan` dan alur approve rencana.
5. Model aktif tampil di header (wajib); model picker, cancel, session list/resume.
5b. Token per turn dan kuota: hanya jika CLI melaporkannya. Jika tidak, `Capabilities.Usage/TokenCounts = false` dan UI menampilkan pesan netral (tidak menghalangi fase ini selesai).
6. Command `/` dinamis (jika tersedia).

**Selesai jika:** skenario E2E manual yang sama dengan checklist Agy lulus di Claude.

### Phase 4: Switch Aman & Polish
- Alur ganti tool saat sesi berjalan (peringatan, close/start bersih, blokir saat turn aktif).
- Capability gating di seluruh UI (`/usage`, `/model`, `/resume`, `Shift+Tab`).
- Versi minimum + peringatan "versi belum pernah diuji".
- Build & install: `go build -o ~/.local/bin/owl ./cmd/owl`.

### Phase 5: Opsional / Lanjutan
- Bawa ringkasan percakapan antar tool.
- Dukungan backend ketiga lewat interface yang sama.
- Transcript lokal OWL untuk ekspor/pencarian.

## 11. Strategi Test

- **Unit:** parser tiap adapter terhadap fixture di `testdata/`.
- **Kontrak:** satu suite test umum yang dijalankan terhadap setiap implementasi `Backend` (mock, antigravity, claude) untuk memastikan urutan event dan perilaku Cancel/Close konsisten.
- **TUI:** test model Bubble Tea dengan `mock` backend (tanpa jaringan, tanpa CLI asli).
- **Deteksi:** binary palsu di `PATH` sementara untuk skenario missing/unauthenticated/ready.
- **Smoke test opsional** (dilewati otomatis jika CLI tidak ada) terhadap `agy` dan `claude` asli.

## 12. Risiko & Mitigasi

| Risiko | Mitigasi |
|---|---|
| Format output CLI berubah antar versi | fixture + test kontrak, cek versi, peringatan versi tak teruji |
| Fitur tidak setara antar backend | `Capabilities` + gating UI, dokumentasi perbedaan |
| Permission/auto-mode menyebabkan aksi berbahaya | indikator mencolok, konfirmasi pertama kali, default `default` mode |
| Proses anak (termasuk child MCP) menggantung saat crash/switch | helper bersama `internal/backend/proc_*.go` dipakai kedua adapter: `Setpgid` + `Pdeathsig` + `PR_SET_CHILD_SUBREAPER` + `kill(-pgid)`; `Close()` dengan timeout lalu kill grup; tes untuk leak proses. Catatan: ini khusus Linux (`proc_linux.go`), non-Linux memakai fallback `proc_other.go`. `Pdeathsig` terikat ke thread OS yang membuat proses, jadi spawn dilakukan dari goroutine dengan `runtime.LockOSThread()` agar anak tidak mati saat thread selesai |
| Salah mengira user sudah login | status `unauthenticated` terpisah, pesan error auth jelas |
| Angka token/kuota salah atau menyesatkan | hanya tampilkan data yang dilaporkan CLI, `nil` bukan `0`, label sumber + waktu ambil |
| Kebocoran kredensial | tidak pernah membaca file token; log debug menyaring header/token |
| Dokumen/rencana bercampur nama RPall/OWL | `PLAN-V3.md` jadi sumber kebenaran, `PLAN.md`/`PLAN-V2.md` diberi catatan "superseded" |

## 13. Checklist E2E (dijalankan untuk tiap backend)

- [ ] Startup: logo, tool aktif, versi, model, mode
- [ ] Chat biasa dengan streaming tanpa flicker
- [ ] Tool call + diff tampil di timeline
- [ ] Permission allow dan deny
- [ ] Mode plan: rencana muncul, approve/reject berfungsi
- [ ] `Shift+Tab` hanya memutar mode yang didukung, urutan `default → accept-edits → plan → auto`, silent (hanya badge footer)
- [ ] Konfirmasi `auto` muncul saat prompt pertama dikirim dalam mode `auto`, bukan saat `Shift+Tab`
- [ ] Blok `Diff` dan `PlanProposal` ter-render dengan benar
- [ ] Startup tidak terblokir deteksi: status `checking...` lalu update
- [ ] Antigravity: `SetThinkingLevel` dan indikator ctx N% berfungsi
- [ ] Model aktif tampil di header/footer (**wajib di kedua backend**)
- [ ] Antigravity: `/model` (daftar + ganti) dan `/usage` (kuota, waktu ambil, refresh) **wajib berfungsi**; error `agy usage --json` ditangani tanpa crash
- [ ] Antigravity: token per turn/sesi tampil jika dilaporkan ACP
- [ ] Claude: `/model` dan `/usage` **tidak wajib**; jika tidak didukung, pesan netral "tidak tersedia", tidak ada angka palsu
- [ ] Field token/kuota yang `nil` tidak pernah ditampilkan sebagai `0`
- [ ] `/clear`, `/resume`, `/copy`, `/theme`, `/help`
- [ ] Cancel di tengah turn
- [ ] `/ai-tool`: pindah ke tool lain, lalu kembali
- [ ] Tool tidak terpasang / belum login: pesan jelas, tidak crash
- [ ] `/exit`: tidak ada proses anak yang tertinggal

## 14. Pertanyaan Terbuka (jawab di Phase 0)

1. Jalur Claude mana yang dipakai (stream-json atau adapter ACP)?
2. Bagaimana cara resmi mengecek login `claude` tanpa menyentuh kredensial?
3. Apakah ada padanan `/usage`, daftar model, dan token per turn untuk Claude? (Tidak wajib; hasilnya hanya mengisi `Capabilities`.)
4. Apakah daftar command `/` Claude bisa diambil secara dinamis?
5. Versi minimum yang didukung untuk masing-masing CLI?