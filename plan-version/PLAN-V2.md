# OWL-AGENT — Blueprint (Go) v2

CLI agent AI buatan sendiri dengan TUI native. Backend tetap `agy` (Antigravity) lewat ACP.

> Status: rencana. Semua detail protokol ACP di dokumen ini adalah **hipotesis** sampai
> diverifikasi di Fase 0. Jika capture asli berbeda, ikuti capture, lalu revisi dokumen ini.

---

## 1. Tujuan dan Non-Tujuan

**Tujuan**
- TUI cepat, ringan, single binary (`owl`).
- Memakai `agy acp` sebagai backend agent (model, tools, skill, plugin tetap dari agy).
- Slash command gabungan: lokal TUI + command dari agent.
- Aman: permission prompt eksplisit, tidak ada proses yatim.

**Non-tujuan (v1)**
- Tidak mengganti atau memodifikasi `agy` (`/home/ripall/.local/bin/agy` tidak disentuh).
- Tidak membuat agent loop/tool executor sendiri; itu tugas agy.
- Tidak ada dukungan Windows di v1 (Linux/macOS dulu).

---

## 2. Stack

| Kebutuhan | Pilihan |
|---|---|
| Bahasa | Go (>= 1.22) |
| TUI framework | bubbletea |
| Komponen | bubbles (textarea, viewport, list, spinner) |
| Styling | lipgloss |
| Markdown | glamour |
| Test | `testing` + `testify` (opsional), fixture JSON |
| Logging | `log/slog` ke file |

---

## 3. Arsitektur

```
Terminal UI (bubbletea)
        |  tea.Msg
        v
 internal/commands/router.go      <- pemisah "/" lokal vs agent
        |
        v
 internal/acp/client.go           <- JSON-RPC 2.0 over stdin/stdout
        |  spawn + pipe
        v
     `agy acp`
```

Prinsip desain:
1. **Satu arah data.** Goroutine pembaca stdout ACP hanya memanggil `p.Send(msg)`. Tidak pernah menyentuh model TUI langsung.
2. **Client ACP tidak tahu TUI.** Package `acp` hanya mengekspos channel/callback bertipe. TUI yang menerjemahkan ke `tea.Msg`.
3. **Toleran terhadap perubahan.** Decode JSON dengan struct longgar (field tak dikenal diabaikan, `json.RawMessage` untuk payload yang belum dipetakan).
4. **Gagal dengan jelas.** Handshake gagal, versi agy tidak cocok, atau proses mati: tampilkan pesan yang bisa ditindaklanjuti, bukan panic.

---

## 4. Routing Slash Command

Urutan resolusi saat input diawali `/`:

1. **Lokal TUI** (dicek dulu, tidak dikirim ke agent): `/clear`, `/resume`, `/theme`, `/help`, `/exit`, `/usage`, `/model`, `/debug`.
2. **Agent/Skill**: command dari notifikasi `available_commands_update` (ACP), misalnya `/plan`, `/goal`, `/grill-me`, `/learn`, skill, plugin. Dikirim sebagai prompt biasa lewat `session/prompt`.
3. **Tidak dikenal**: tampilkan "command tidak dikenal" + saran terdekat. Jangan diam-diam kirim ke agent.

Konflik nama: saat user mengetik `/nama` lalu langsung Enter tanpa memilih item di popup, **command lokal menang**. Jika agent mengirim command dengan nama sama, tampilkan keduanya di autocomplete dengan label sumber (`local` / `agent`) dan eksekusi sesuai item yang dipilih (atau gunakan prefix eksplisit `/local:<nama>` dan `/agent:<nama>`).

| Command | Sumber data | Mekanisme |
|---|---|---|
| `/usage` | ACP jika ada; fallback `agy usage --json` | Parse, tampilkan modal kuota |
| `/model` | ACP config options jika ada; fallback `agy models` | Pilih, lalu `session/set_config_option` |
| `/clear` | Lokal | `session/new`, kosongkan chat view |
| `/resume` | ACP `session/list` | `session/resume` atau `session/load` |
| `/theme` | Lokal | Ganti palette lipgloss, simpan di config |
| `/help` | Lokal | Daftar command gabungan |
| `/exit` | Lokal | Shutdown bersih (lihat bagian 8) |

> Aturan sumber data: **utamakan ACP**, jadikan CLI bridge (`agy usage`, `agy models`) hanya fallback. Alasannya, subprocess terpisah bisa butuh auth/state berbeda dari sesi ACP yang sedang berjalan.

---

## 5. Struktur Folder

```
OWL-AGENT/
├── GEMINI.md
├── PLAN-V2.md
├── go.mod
├── Makefile                      # build, test, run, fixtures
├── cmd/owl/
│   └── main.go                   # entrypoint + flags
├── internal/
│   ├── acp/
│   │   ├── client.go             # spawn, JSON-RPC loop, request/response by id
│   │   ├── transport.go          # framing baca/tulis (line-delimited atau header, sesuai capture)
│   │   ├── types.go              # struct pesan (longgar)
│   │   ├── events.go             # Chunk, ThoughtChunk, ToolCall, ToolCallUpdate, Permission, CommandsUpdated, ConfigUpdated, Done, Err
│   │   ├── cli_bridge.go         # runner `agy usage --json`, `agy models` (fallback)
│   │   └── testdata/             # fixture hasil capture Fase 0
│   ├── commands/
│   │   ├── router.go             # resolusi lokal vs agent
│   │   ├── registry.go           # daftar command + merge autocomplete
│   │   └── router_test.go
│   ├── config/
│   │   └── config.go             # ~/.config/owl/config.toml (theme, agy path)
│   ├── debuglog/
│   │   └── log.go                # dump traffic JSON-RPC mentah ke file
│   └── tui/
│       ├── app.go                # model utama + Update/View
│       ├── msgs.go               # semua tea.Msg di satu tempat
│       ├── logo.go               # ASCII logo custom
│       ├── chat.go               # viewport pesan + streaming
│       ├── input.go              # textarea + popup autocomplete "/"
│       ├── modals.go             # permission, usage, model picker, resume list
│       ├── render.go             # strategi render markdown (throttle)
│       └── styles.go
└── scripts/
    └── capture.sh                # rekam handshake agy acp untuk fixture
```

---

## 6. Desain Komponen Kritis

### 6.1 ACP Client
- Spawn `agy acp` dengan `exec.CommandContext`, `Setpgid: true` agar seluruh process group bisa dimatikan dan `SIGINT` terminal tidak langsung membunuh `agy acp` sebelum `owl` sempat mengirim `session/cancel`.
- Di Linux, pasang `Pdeathsig: syscall.SIGKILL` pada `SysProcAttr` di goroutine yang mengunci OS thread (`runtime.LockOSThread()`) saat `cmd.Start()`, agar child tetap mati jika `owl` terkena `kill -9`.
- Jika hasil uji Fase 0 menunjukkan anak MCP keluar dari process group (`setsid`), aktifkan `prctl(PR_SET_CHILD_SUBREAPER, 1)` (Linux) dan wariskan env tag unik per sesi (`OWL_INSTANCE_ID=<uuid>`) untuk pelacakan terisolasi; **jangan** pakai `pgrep` global agar tidak membunuh MCP milik sesi `agy` lain.
- Satu goroutine pembaca stdout, satu goroutine pembaca stderr (stderr diarahkan ke debug log, bukan ke layar).
- Penulisan ke stdin dilindungi mutex.
- Request keluar: `map[string]chan response` dengan key `id` yang dinormalisasi dari `json.RawMessage` (karena JSON-RPC `id` dapat berupa angka atau string) dan timeout via context.
- Pesan masuk dibedakan: **response** (punya `id`, tanpa `method`), **notification** (punya `method`, tanpa `id`), **request dari agent** (punya `method` dan `id`, misalnya permintaan izin; wajib dibalas).
- Deteksi proses mati: kirim event `Err` ke TUI, tawarkan restart sesi.

### 6.2 Permission Prompt (bagian tersulit)
- Request izin dari agent (`session/request_permission`) adalah JSON-RPC request yang **menunggu balasan `result`** (bukan JSON-RPC `error`). Simpan `id` (`json.RawMessage`) + channel balasan di model TUI.
- Modal memblokir input chat sampai user memilih (allow once / allow always / reject once / reject always, sesuai opsi dari agent).
- Bedakan **penolakan aktif** vs **pembatalan**:
  - User memilih opsi (termasuk opsi `reject_once` / `reject_always`): balas dengan outcome `selected` + `optionId` yang dipilih.
  - Prompt dibatalkan (`Ctrl+C` / `session/cancel`) atau shutdown saat izin pending: kirim `session/cancel` **dan** balas semua request izin yang masih pending dengan outcome `cancelled` (bentuk exact objek `result.outcome` diverifikasi di Fase 0).
- Jangan pernah auto-approve. Opsi "allow always" hanya berlaku sesuai semantik yang diberikan agent.

### 6.3 Streaming dan Rendering
- Saat streaming: tampilkan teks mentah (append cepat, tanpa glamour).
- Saat pesan selesai: render sekali dengan glamour, ganti isi viewport.
- Alternatif jika ingin live markdown: render ulang dengan throttle 50-100 ms dan hanya blok terakhir.
- Cache hasil render per pesan; render ulang hanya saat lebar terminal berubah.
- Auto-scroll hanya jika user berada di dasar viewport (jangan menyeret saat user scroll ke atas).

### 6.4 Cancel
- `Ctrl+C` saat prompt aktif: kirim `session/cancel`, tetap di aplikasi.
- `Ctrl+C` saat idle: minta konfirmasi, tekan lagi dalam 2 detik untuk keluar.
- `Esc` menutup modal/popup.

### 6.5 Resize
- Tangani `tea.WindowSizeMsg`: hitung ulang lebar viewport, textarea, dan cache render glamour.

---

## 7. Konfigurasi dan Flags

Flags TUI: `--agy-path`, `--debug`, `--session <id>`, `--version`, `--no-color`.
Flags passthrough sesi/agy: `--cwd`, `--add-dir`, `--model`, `--agent`, `--mode`, `--sandbox` (diteruskan ke `agy acp` / `session/new` sesuai hasil verifikasi Fase 0).

Config `~/.config/owl/config.toml`:
```toml
agy_path = "/home/ripall/.local/bin/agy"
theme = "dark"
```

Prioritas: flag > env (`OWL_AGY_PATH`) > config > `PATH`.

---

## 8. Siklus Hidup dan Pembersihan

- Shutdown normal (`/exit`, `Ctrl+C` ganda, `SIGINT`, `SIGTERM`, panic recovery):
  1. balas semua request izin yang pending dengan outcome `cancelled`,
  2. kirim `session/cancel` jika ada prompt aktif,
  3. tutup stdin `agy`, tunggu singkat (<= 2 s),
  4. bunuh seluruh process group (`kill(-pgid, SIGKILL)`) jika masih hidup.
- Shutdown paksa (`kill -9` pada `owl`): handler tidak berjalan, sehingga bergantung pada `Pdeathsig` (Linux) + deteksi `stdin` EOF oleh `agy acp` (dan `PR_SET_CHILD_SUBREAPER` + `OWL_INSTANCE_ID` jika ada child MCP yang lepas PGID).
- Uji manual: setelah `owl` keluar (baik normal maupun `kill -9` pada `owl`), cek lewat `pgrep -af "agy acp"` dan `pstree` bahwa proses sesi tersebut bersih tanpa menyentuh sesi `agy` lain.

---

## 9. Observabilitas

- `--debug` menulis ke `~/.local/state/owl/debug-<timestamp>.log`: semua JSON-RPC masuk/keluar (dengan arah dan timestamp), stderr agy, event TUI penting.
- Redaksi: jangan log token/credential jika terlihat di payload.
- Perintah `/debug` menampilkan path log aktif.

---

## 10. Strategi Test

- **Unit**: parser pesan dan klasifikasi response/notification/request memakai fixture dari `testdata/`.
- **Fake agent**: program Go kecil (`internal/acp/internal/fakeagy`) yang memutar ulang skrip percakapan ACP; dipakai untuk test client end-to-end tanpa agy asli (termasuk skenario: izin, cancel, proses mati mendadak, JSON rusak).
- **Router**: tabel test untuk resolusi command (lokal, agent, konflik, tidak dikenal).
- **TUI**: test `Update()` dengan urutan `tea.Msg` (bubbletea mudah dites tanpa terminal); golden file untuk `View()` seperlunya.
- **Manual**: checklist rilis (streaming panjang, resize, izin, cancel, keluar bersih).

---

## 11. Fase Eksekusi

### Fase 0 — Persiapan dan Verifikasi (tanpa kode produk)
- [x] Install Go (terpasang `go1.27.4`), cek `go version`.
- [x] `go mod init` + skeleton folder.
- [x] Catat versi: `agy --version` (`1.5.25`).
- [x] Capture asli ke `internal/acp/testdata/`: `initialize`, `session/new`, satu `session/prompt` dengan streaming (termasuk thinking/tool call jika ada), satu `session/request_permission` + balasan `selected` & `cancelled`, `available_commands_update`, `session/cancel`.
- [x] Uji perilaku `agy acp` saat `stdin` ditutup (`mkfifo` + `pstree -p` + `pgrep -af mcp`) pada 3 skenario: (a) idle setelah `session/new`, (b) sedang streaming prompt, (c) saat permission pending.
- [x] Capture `agy usage --json` dan `agy models`.
- [x] Jawab pertanyaan terbuka (bagian 12) berdasarkan capture.
- [x] Perbarui dokumen ini sesuai realita (dan selaraskan `GEMINI.md` agar mengacu ke `PLAN-V2.md`).

**Selesai bila:** semua fixture ada dan pertanyaan terbuka terjawab.

### Fase 1 — ACP Client + Fake Agent
- [x] `transport.go`, `types.go`, `client.go`, `events.go`.
- [x] Fake agent dari fixture.
- [x] Unit + integration test (race detector: `go test -race`).

**Selesai bila:** test hijau, termasuk skenario proses mati dan izin.

### Fase 1.5 — CLI Mini (tanpa TUI)
- [x] `cmd/owl` mode `--plain`: kirim satu prompt, cetak stream, jawab izin lewat y/n di stdin.
- [x] Uji terhadap `agy acp` asli.

**Selesai bila:** percakapan nyata end-to-end berjalan. Ini membuktikan pipa protokol sebelum UI ikut campur.

### Fase 2 — TUI Dasar
- [x] `app.go`, `styles.go`, `logo.go`, `chat.go`, `input.go`, `msgs.go`.
- [x] Streaming teks mentah, lalu render glamour saat selesai.
- [x] Resize, scroll, cancel.

**Selesai bila:** bisa ngobrol penuh di TUI tanpa fitur slash.

### Fase 3 — Permission Modal (dahulukan sebelum command)
- [x] Modal izin + balasan by id + pembersihan saat keluar.
- [x] Test `Update()` untuk semua jalur (allow, reject, cancel, tutup paksa).

**Selesai bila:** tidak ada jalur yang meninggalkan request agent tanpa balasan.

### Fase 4 — Slash Command
- [x] `router.go`, `registry.go`, popup autocomplete gabungan.
- [x] `/clear`, `/help`, `/exit`, `/theme`.
- [x] `/model` (ACP dulu, CLI fallback).
- [x] `/usage` (ACP dulu, CLI fallback) + modal.
- [x] `/resume` (list + load).
- [x] Command agent via `available_commands_update`.

### Fase 5 — Hardening dan Rilis
- [x] `--debug` log, config file, flags lengkap.
- [x] Cek proses yatim (bagian 8), cek versi agy saat start.
- [x] `make build` -> `~/.local/bin/owl` (tanpa menyentuh `agy`).
- [x] README singkat + checklist rilis manual.

---

## 12. Pertanyaan Terbuka (Terverifikasi di Fase 0 — `agy 1.5.25`)

1. **Framing ACP:** Line-delimited JSON (NDJSON, dipisahkan `\n`). Payload `session/load` dan `available_commands_update` dapat melebihi 64KB, jadi reader wajib memakai `bufio.Reader.ReadBytes('\n')`, bukan `bufio.Scanner` default.
2. **`initialize` capabilities:** Ya. Mengumumkan `loadSession: true` dan `sessionCapabilities: {resume, close, load, list, additionalDirectories, fork}`; `session/new` mengembalikan `models`, `modes`, `configOptions` (`model`, `thought_level`, `mode`), dan `_meta.antigravity.tier`. `session/load` me-replay riwayat via `session/update` (`user_message_chunk`, `agent_thought_chunk`, `tool_call`, `agent_message_chunk`); `session/resume` langsung attach tanpa replay.
3. **Quota/usage & daftar model:** Daftar model/thinking/mode tersedia langsung lewat ACP (`session/new` `models` + `configOptions` + `session/set_config_option`), fallback `agy models`. Quota akun (5-hour & weekly limit) hanya tersedia lewat `agy usage --json`; ACP `usage_update` hanya melaporkan token context window sesi (`used` / `size`).
4. **`agy usage --json` auth:** Bekerja langsung menggunakan auth lokal `agy` (`~/.gemini/antigravity-cli`), independen dari proses `agy acp` aktif (dengan fallback error jelas jika auth belum ada).
5. **Bentuk request izin (`session/request_permission`):** Server request dengan `id` bertipe **string** (mis. `"1"`), `params: {sessionId, toolCall: {sessionUpdate, toolCallId, name, args, status, kind, title, rawInput}, options: [{optionId, name, kind}]}` (`kind`: `allow_once`, `reject_once`, `allow_always`, `reject_always`).
6. **Perilaku `session/cancel`:** Notification tanpa `id`; membatalkan tool call aktif (`tool_call_update` `status: "failed"`) dan me-resolve `session/prompt` dengan `result: {"stopReason": "cancelled", "usage": {...}}`.
7. **Versi minimum `agy`:** Teruji pada `Antigravity ACP Server 1.5.25`. Cek versi saat start; beri peringatan non-fatal jika versi lebih lama dari `1.5.25`.
8. **`available_commands_update`:** Datang **berulang** (setelah `session/new`, `session/set_config_option`, `session/load`, dll.). Client harus mengganti daftar command agent setiap kali notifikasi datang.
9. **Perilaku `stdin` EOF & MCP child:** `agy acp` langsung exit `0` saat `stdin` ditutup, **tetapi grandchild MCP (`figcraft`) tetap hidup dalam PGID yang sama**. Karena itu `Close()` wajib selalu mengirim `kill(-pgid)` setelah `agy` exit.
10. **Format balasan `session/request_permission`:** Memakai JSON-RPC `result` (bukan `error`). Pilihan user (allow/reject): `{"outcome":{"outcome":"selected","optionId":"..."}}`. Pembatalan (`Ctrl+C` / shutdown): kirim `session/cancel` dan balas semua pending `id` dengan `{"outcome":{"outcome":"cancelled"}}`.

---

## 13. Risiko dan Mitigasi

| Risiko | Dampak | Mitigasi |
|---|---|---|
| Skema ACP/agy berubah | TUI rusak setelah update agy | Struct longgar, cek versi saat start, fixture + fake agent untuk deteksi dini |
| Subprocess CLI beda state | `/usage` salah/gagal | Utamakan ACP, fallback dengan pesan error jelas |
| Request izin menggantung | Agent macet | Selalu balas semua id sebelum shutdown, test jalur ini |
| Proses yatim | Memori/CPU bocor | `Setpgid` + `kill(-pgid)` saat exit, `Pdeathsig` + `stdin` EOF untuk `kill -9`, `PR_SET_CHILD_SUBREAPER`/`OWL_INSTANCE_ID` jika MCP lepas PGID (tanpa `pgrep` global) |
| Lag render markdown | UI patah-patah | Teks mentah saat stream, render akhir sekali, cache |
| Data race | Crash acak | Semua update UI lewat `p.Send`, jalankan `-race` di CI lokal |
| Ketentuan layanan | Akses bisa dibatasi | Periksa ToS agy untuk klien pihak ketiga, terutama jika akan dibagikan |

---

## 14. Definition of Done v1

- Percakapan streaming stabil, termasuk jawaban panjang dan resize.
- Izin tool selalu eksplisit dan tidak pernah menggantung.
- `/clear`, `/resume`, `/model`, `/usage`, `/help`, `/theme`, `/exit` + command agent berfungsi.
- `owl` keluar bersih; tidak ada proses `agy acp` tersisa.
- `go test -race ./...` hijau.
- Binary terpasang di `~/.local/bin/owl`, `agy` asli tidak berubah.
