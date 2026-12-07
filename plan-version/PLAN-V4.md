# OWL-AGENT V4: Cross-Tool Switch Memory (Handoff Ringan Tanpa Boros RAM/Disk)

Dokumen ini melanjutkan [PLAN-V3.md](file:///home/ripall/Owl-Agent/plan-version/PLAN-V3.md) (satu TUI untuk `claude` dan `agy` + sistem `/all-md`) dengan fokus pada **Cross-Tool Switch Memory**: saat user mengganti backend lewat `/ai-tool` (mis. `antigravity` → `claude` atau sebaliknya), AI baru tetap mengingat konteks kerja, file yang disentuh, diff yang diterapkan, dan progres terakhir sehingga pekerjaan dapat langsung dilanjutkan tanpa mengulang penjelasan dari nol.

---

## 1. Masalah & Solusi (Kenapa Bukan File `.md` Mentah)

Saat ini di `PLAN-V3.md` bagian 7:
- Session milik masing-masing CLI terpisah, sehingga saat `/ai-tool` dipanggil, backend lama di-`Close()` dan backend baru memulai session kosong.
- Menyimpan seluruh percakapan sebagai transkrip `.md` lokal yang dibaca ulang utuh akan menimbulkan tiga masalah:
  1. **Disk membengkak:** log tool output, file besar, dan kode berulang cepat menumpuk berpuluh-puluh MB.
  2. **RAM terkuras:** memuat seluruh `.md` ke memori untuk diff/kompilasi per turn membuat alokasi tumbuh linear `O(N)` seiring panjang sesi.
  3. **Token context window meledak:** menyuntikkan transkrip mentah berulang ke prompt pertama membuat LLM lambat, boros kuota, dan cepat penuh.

### Perbandingan Pendekatan

| Pendekatan | Pemakaian RAM | Pemakaian Disk | Biaya Token Handoff | Latensi Switch |
|---|---|---|---|---|
| Transkrip `.md` mentah | `O(N)` terus membesar | Tinggi (MB per sesi) | Sangat tinggi / overflow | Tinggi (I/O + parse) |
| Database SQLite / full JSONL | Sedang (`O(N)` jika di-load) | Sedang-tinggi | Tetap butuh kompresi | Sedang |
| **Bounded In-RAM Rolling Handoff Memory (V4)** | **Konstan `O(1)` (≤ ~16 KB)** | **0 byte (default RAM-only)** | **Terkunci ≤ 8 KB (~2.000 token)** | **< 1 ms** |

### Prinsip Inti V4

1. **Hidup di 1 proses `owl` yang sama:** switch `/ai-tool` tidak mematikan proses `owl`, hanya mengganti subprocess backend (`agy` ↔ `claude`). Memori cukup disimpan di RAM dalam struct terikat (*bounded*).
2. **Hard cap konstan `O(1)`:** tidak menyimpan isi file utuh, tidak menyimpan stdout tool panjang, dan tidak menumpuk seluruh chat mentah. Total RAM aktif ≤ 16 KB berapa pun panjang sesi (10 maupun 10.000 turn).
3. **Berlaku khusus saat switch `/ai-tool` (default RAM-only):** saat `/exit`, memori otomatis dilepas oleh OS (0 file sampah di disk). Persistensi lintas `/exit` bersifat **opsional / opt-in** menggunakan snapshot `.json.gz` terkompresi (~2–4 KB), bukan `.md` mentah.
4. **Satu kali injeksi per perpindahan:** blok `<owl_handoff_memory>` hanya disuntikkan ke prompt pertama di backend tujuan, lalu langsung masuk ke konteks percakapan native backend tersebut.

---

## 2. Ground Rules (Melanjutkan V3)

- Tetap tidak memodifikasi `/home/ripall/.local/bin/agy` maupun binary `claude`.
- Tidak pernah membaca/menyalin file session internal atau token kredensial milik `agy` atau `claude`.
- Semua ringkasan command/output melewati **redactor** sebelum disimpan ke memori agar secret/API key/Bearer token tidak ikut terkirim ke backend lain.
- Tetap kompatibel penuh dengan aturan `/all-md` (`<owl_knowledge_rules>`).

---

## 3. Arsitektur & Alur Data

```text
User Prompt + Events dari Backend Aktif (TextDelta, ToolCallEvent, DiffEvent, TurnEnd)
   │
   ▼
internal/memory.Store (In-RAM Bounded Ring Buffer + Fact Ledger, ~16 KB cap)
   │
   │  [Saat user jalankan /ai-tool → pindah dari A ke B]
   ├──► Close() backend A (sesuai V3)
   ├──► Start() + NewSession() backend B di CWD yang sama
   ├──► Tandai handoffPending = true (simpan sumber tool lama, mis. "antigravity-cli")
   │
   ▼
Prompt pertama ke Backend B (bukan slash command agent `/...`):
   │  Compose SystemContext:
   │    1. <owl_knowledge_rules>  (dari all-md aktif, jika ada)
   │    2. <owl_handoff_memory>   (ringkasan terkompresi ≤ 8 KB dari memory.Store)
   │
   ▼
Backend B menerima konteks penuh via Input.SystemContext → lanjutkan progres
   │
   └──► TurnEnd sukses (Err == nil && !cancelled) → handoffPending = false
        (jika gagal/cancel, tetap pending agar dicoba lagi di prompt berikutnya)
```

---

## 4. Struktur Data & Mekanisme Kompresi (`internal/memory`)

### 4.1 Struktur Data Inti

```go
type Config struct {
    Enabled          bool   // default: true
    MaxHandoffBytes  int    // default: 8192 (8 KB)
    MaxRecentTurns   int    // default: 5
    MaxFiles         int    // default: 20
    MaxDiffs         int    // default: 15
    MaxCommands      int    // default: 10
    PersistOnExit    bool   // default: false (opt-in)
    PersistTTLDays   int    // default: 7
    Strategy         string // "deterministic" (default) | "llm-compact" (opsional)
}

type TurnDigest struct {
    Index      int
    ToolID     string    // "antigravity" | "claude"
    UserPrompt string    // dipangkas ≤ 400 char, kode besar diganti placeholder
    Assistant  string    // kesimpulan ≤ 600 char
    Cancelled  bool
    Timestamp  time.Time
}

type FileTouch struct {
    RelPath string // path relatif terhadap CWD
    Action  string // "read" | "edit" | "write"
}

type DiffDigest struct {
    RelPath string
    Added   int
    Removed int
    Summary string // maks 120 char (baris perubahan pertama / fungsi terkait)
}

type CommandDigest struct {
    Command string // maks 140 char (sudah di-redact)
    Status  string // "ok" | "fail"
    Summary string // 1 baris output/error terpenting ≤ 160 char (ANSI stripped & redacted)
}

type Store struct {
    mu             sync.RWMutex
    cfg            Config
    cwd            string
    activeGoal     string          // tujuan utama dari prompt awal / update eksplisit ≤ 500 char
    pinnedNotes    []string        // catatan manual dari /memory pin (maks 5 item @ 200 char)
    recentTurns    []TurnDigest    // ring buffer maks 5 turn
    olderDigest    []string        // 1 baris per turn lama yang tergusur FIFO, cap total ≤ 1536 byte
    filesTouched   []FileTouch     // LRU unik maks 20 path
    diffsApplied   []DiffDigest    // maks 15 entri terbaru
    commandsRun    []CommandDigest // maks 10 entri terbaru
    pendingState   string          // mis. "turn sebelumnya dibatalkan" / "plan menunggu"
    lastToolID     string
    handoffPending bool
    turnCounter    int
}
```

### 4.2 Strategi Kompresi Deterministik (Default: 0 Latency, 0 Extra LLM Call)

1. **Strip ANSI & Redact Secret:** setiap output/command dibersihkan dengan `ansi.Strip` lalu pola sensitif (`Bearer ...`, `sk-...`, `AIza...`, `ghp_...`, `password=...`, `token=...`) diganti `[REDACTED]`.
2. **Ringkas Blok Kode Panjang:** jika prompt atau jawaban assistant berisi code fence > 8 baris, ganti isinya dengan placeholder `[code: <lang>, <N> lines]`, karena kode aktual sudah ada di disk dan bisa dibaca langsung oleh backend tujuan.
3. **Fact Ledger Tanpa Duplikasi:**
   - `FilesTouched`: tidak menyimpan isi file; hanya path relatif + aksi (`read`/`edit`/`write`).
   - `DiffsApplied`: hanya menyimpan `RelPath`, jumlah baris `+N`/`-M`, dan ringkasan 1 baris (bukan seluruh patch mentah).
   - `CommandsRun`: hanya command, status `ok`/`fail`, dan 1 baris terakhir/error penting.
4. **Ring Buffer + FIFO Eviction:**
   - Turn ke-6 masuk → turn ke-1 keluar dari `recentTurns`, diringkas jadi 1 baris pendek (`Turn #1 [agy]: <user 80 char> → <hasil 80 char>`) ke `olderDigest`.
   - Jika `olderDigest` melebihi 1.536 byte, baris paling tua otomatis dibuang (hard cap `O(1)`).
5. **Priority Trimming saat `FormatHandoff()`:**
   - Jika hasil format melebihi `MaxHandoffBytes` (default `8192` byte), pangkas bertahap:
     1. Pangkas `olderDigest` dari yang paling lama.
     2. Pangkas `commandsRun` tertua.
     3. Pangkas `recentTurns` paling awal (pertahankan minimal 2 turn terakhir).
     4. Pertahankan `activeGoal`, `pinnedNotes`, `filesTouched`, `diffsApplied`, dan `pendingState` sebagai prioritas tertinggi.

### 4.3 Format Blok Handoff (`<owl_handoff_memory>`)

```xml
<owl_handoff_memory source_tool="antigravity-cli" turns="7">
Konteks ini berasal dari sesi sebelumnya di tool "antigravity-cli" sebelum user berpindah ke tool ini. Gunakan informasi ini untuk langsung melanjutkan progres tanpa meminta user mengulang konteks dari awal.

[Tujuan Aktif]
Perbaiki rendering diff dan tambah command /all-md

[Catatan Penting (/memory pin)]
- Jangan ubah skema warna monochrome default

[File Tersentuh]
- edit: internal/tui/chat.go
- read: internal/backend/antigravity/adapter.go

[Perubahan Kode]
- internal/tui/chat.go (+42/-11): renderDiffEntry warna hijau/merah + ringkasan +N -M

[Command Terakhir]
- ok: go test ./internal/tui/... (PASS)

[Ringkasan Awal]
- #1 [agy]: cek struktur tui -> identifikasi chat.go & modals.go

[Turn Terakhir]
- #6 [agy] User: tambah fitur import di /all-md
  Hasil: Selesai tambah ImportFile di internal/knowledge/knowledge.go [code: go, 34 lines]
</owl_handoff_memory>
```

### 4.4 Strategi Opsional Masa Depan (`strategy = "llm-compact"`)

- Jika diaktifkan di config, sebelum `old.Close()` saat `/ai-tool` switch, `owl` dapat mengirim satu prompt internal singkat ke backend lama (timeout 8 detik) untuk merangkum keputusan arsitektur/next-step, lalu menyimpannya ke `activeGoal`/`olderDigest`.
- Jika timeout, dibatalkan, atau backend tidak merespons, langsung fallback otomatis ke `deterministic` tanpa menghambat switch tool.

---

## 5. Siklus Hidup Memori: `/ai-tool`, `/clear`, `/exit`

| Aksi User | Perilaku Memori (`internal/memory.Store`) | Perilaku Layar Chat TUI |
|---|---|---|
| **Normal turn (`agy` / `claude`)** | Rekam turn, file, diff, command ke ring buffer | Tetap seperti V3 |
| **`/ai-tool` switch (`agy` ↔ `claude`)** | **Dipertahankan di RAM**, set `handoffPending = true`, simpan `lastToolID`. Saat bolak-balik `agy → claude → agy`, progres gabungan keduanya tetap utuh. | Default `preserve_chat_view_on_switch = true`: tampilkan divider + banner `Tool beralih ke <nama> · memori handoff aktif (<size>)` tanpa menghapus chat di layar (jika `false`, perilaku clear seperti V3). |
| **Prompt ke-1 setelah switch** | `SystemContext` = `<owl_knowledge_rules>` (`all-md`) + `<owl_handoff_memory>`. Reset `injectedRulesHash` agar `all-md` juga aktif di backend baru. | Prompt user tetap tampil bersih tanpa blok XML internal. |
| **TurnEnd sukses pasca-switch** | Set `handoffPending = false`; prompt ke-2 dst di backend sama tidak mengulang `<owl_handoff_memory>` (hemat token). | Footer badge `handoff` hilang setelah terkirim. |
| **TurnEnd gagal / `Ctrl+C` cancel** | Pertahankan `handoffPending = true` supaya dicoba lagi pada prompt berikutnya. | Error/cancel tampil normal. |
| **`/clear`** | `Store.Reset()` — bersihkan semua goal, turns, ledger, dan pending handoff. | Bersihkan viewport + buat session baru. |
| **`/exit` (Default)** | **RAM-only (`persist_on_exit = false`)**: seluruh memori langsung dibebaskan oleh OS, **0 byte tertulis ke disk**. | Keluar bersih seperti V3. |
| **`/exit` (Opt-in `persist_on_exit = true`)** | Simpan 1 snapshot terkompresi `.json.gz` (~2–4 KB) per hash `cwd` di `~/.local/state/owl/handoff/<cwd-hash>.json.gz` (izin file `0600`). Saat startup di `cwd` sama dan umur ≤ `persist_ttl_days`, muat otomatis sebagai `handoffPending = true` (atau tawarkan di banner). Auto-prune jika > 20 file. | Tampilkan pesan sistem singkat saat snapshot dimuat/disimpan. |

---

## 6. Router `/memory` & Integrasi UI

1. **Command lokal baru `/memory`** (di `internal/commands/registry.go`):
   - `/memory` → buka modal inspeksi memori (`modalMemory`):
     - Status (`aktif` / `nonaktif`), ukuran RAM & estimasi token (`~1.2 KB / ~300 tok`), status `handoffPending`.
     - Daftar ringkas `Tujuan Aktif`, `Catatan Pin`, `File Tersentuh`, `Perubahan Kode`, dan `Turn Terakhir`.
     - Shortcut modal: `t` toggle on/off, `c` clear memori, `p` pin catatan cepat, `s` simpan snapshot `.json.gz` (opsional), `Esc` tutup.
   - `/memory clear` → kosongkan memori sesi.
   - `/memory on` / `/memory off` → aktif/nonaktifkan perekaman & handoff.
   - `/memory pin <catatan>` → sematkan instruksi/fakta agar tidak pernah tergusur FIFO.
   - `/memory save` → simpan snapshot `.json.gz` manual (opsional).
2. **Indikator Footer:**
   - Saat `handoffPending == true`, footer menampilkan badge ringan `handoff:<size>` (mis. `handoff:2.4KB`) hingga TurnEnd sukses pertama di backend baru.
3. **Banner Switch Tool:**
   - Saat `/ai-tool` berhasil pindah: `Tool aktif: claude-cli · konteks switch siap (4 turn, 3 file)`.

---

## 7. Konfigurasi (`~/.config/owl/config.toml`) & Flags

Penambahan opsional pada `config.toml` (tanpa merusak config V3):

```toml
[memory]
enabled = true
max_handoff_bytes = 8192
max_recent_turns = 5
preserve_chat_view_on_switch = true
persist_on_exit = false
persist_ttl_days = 7
strategy = "deterministic" # "deterministic" | "llm-compact"
```

Flag CLI baru:
- `--no-memory` — nonaktifkan cross-tool switch memory untuk sesi berjalan.

---

## 8. Struktur Direktori Target (Tambahan di atas V3)

```text
internal/
├── memory/
│   ├── store.go          # Store thread-safe, Config, bounded ring buffer, Fact Ledger
│   ├── digest.go         # Kompresi turn, code-fence placeholder, diff/command summarizer
│   ├── format.go         # FormatHandoff() dengan priority trimming ≤ MaxHandoffBytes
│   ├── redact.go         # ANSI strip + sensor API key/token/password
│   ├── persist.go        # Opsional snapshot .json.gz (0600) + TTL & auto-prune
│   └── store_test.go     # Unit test hard-cap, FIFO, redaction, & benchmark 1.000 turn
├── commands/registry.go  # Tambah local command /memory
├── config/config.go      # Tambah [memory] config section
└── tui/
    ├── app.go            # Rekam event ke memory.Store, preserve view, komposisi SystemContext
    ├── chat.go           # Helper switch divider/banner saat preserve chat view
    ├── modals.go         # modalMemory (/memory)
    └── logo.go           # Indikator handoff di footer
```

---

## 9. Fase Pengerjaan

### Phase 1: Core `internal/memory` (Bounded RAM & Redactor)
- Implementasi `Store`, `TurnDigest`, `FileTouch`, `DiffDigest`, `CommandDigest` dengan batas tetap.
- Implementasi `redact.go` (hapus ANSI & sensor kredensial/token) dan code-fence placeholder.
- Implementasi `FormatHandoff()` dengan priority trimming yang menjamin output tidak pernah melebihi `MaxHandoffBytes`.
- Tulis unit test + benchmark 1.000 turn untuk memastikan RAM terikat `O(1)` dan bebas race condition (`-race`).

### Phase 2: Integrasi `/ai-tool` Switch & `SystemContext` Composition
- Tambahkan `MemoryConfig` ke `internal/config/config.go` dan flag `--no-memory` di `cmd/owl/main.go`.
- Rekam event turn (`AddUser`, `RecordTool`, `RecordDiff`, `FinishTurn`) ke `memory.Store` di `internal/tui/app.go`.
- Saat `BackendSwitchedMsg`: panggil `store.MarkSwitched(oldToolID)` dan opsional pertahankan riwayat chat di layar dengan pemisah switch yang jelas (`preserve_chat_view_on_switch`).
- Saat `sendPrompt`: gabungkan `<owl_knowledge_rules>` (`all-md`) dan `<owl_handoff_memory>` ke `input.SystemContext`; commit `MarkHandoffDelivered()` hanya saat `TurnEnd` sukses.

### Phase 3: Command `/memory` & Modal Inspeksi
- Daftarkan `/memory` di `internal/commands/registry.go` dan `router.go`.
- Tambah `modalMemory` di `internal/tui/modals.go` (lihat ringkasan, toggle `t`, clear `c`, pin `p`).
- Tambah indikator `handoff:<size>` di footer (`logo.go`).

### Phase 4: Opsi `/exit` Persist & `llm-compact` (Opsional)
- Implementasi `persist.go` untuk snapshot `.json.gz` per hash `cwd` ketika `persist_on_exit = true` atau `/memory save`, lengkap dengan TTL 7 hari & max 20 file.
- Opsional: strategi `llm-compact` dengan fallback otomatis ke `deterministic`.

---

## 10. Strategi Test & Target Performa

- **Hard-Cap Test:** masukkan 500 turn dengan output besar (masing-masing 50 KB) → verifikasi `len(FormatHandoff()) <= 8192` byte dan jumlah item `recentTurns <= 5`, `filesTouched <= 20`, `diffsApplied <= 15`, `commandsRun <= 10`.
- **Benchmark Memori:** benchmark 1.000 turn berturut-turut, pastikan `HeapInuse` stabil (tidak tumbuh linear terhadap jumlah turn).
- **Redaction Test:** masukkan `Authorization: Bearer ...`, `sk-...`, `AIza...` di tool output → pastikan tidak muncul di `FormatHandoff()`.
- **Integration TUI (`mock` backend):**
  1. Jalankan 2 turn + 1 `DiffEvent` di `antigravity`.
  2. Switch `/ai-tool` ke `claude` → kirim prompt pertama → verifikasi `SystemContext` berisi `<owl_knowledge_rules>` dan `<owl_handoff_memory>`.
  3. Kirim prompt kedua di `claude` → verifikasi `<owl_handoff_memory>` tidak disuntikkan ulang.
  4. Switch balik ke `antigravity` → verifikasi memori memuat gabungan progres `agy` + `claude`.
  5. Jalankan `/clear` → verifikasi memori kosong total.
  6. Uji `persist_on_exit = false` (default) → 0 file ditulis di disk saat exit.
- **Race Check:** wajib lulus `go test -count=1 -race ./...`.

---

## 11. Risiko & Mitigasi

| Risiko | Mitigasi |
|---|---|
| Pembengkakan token saat switch | Hard cap `MaxHandoffBytes = 8192` (~2.000 token) + priority trimming + blok kode panjang diganti placeholder |
| Secret/token dari output command ikut terbawa ke tool lain | `redact.go` menyensor pola token/key/password sebelum disimpan ke `Store` |
| Konteks lama terbawa setelah user minta sesi baru (`/clear`) | `/clear` memanggil `Store.Reset()` dan menghapus status `handoffPending` |
| Turn pertama setelah switch gagal/dibatalkan (`Ctrl+C`) | `handoffPending` hanya di-clear saat `TurnEnd` sukses tanpa error/cancel |
| Konflik antara `all-md` dan handoff memory di `SystemContext` | Format XML terpisah (`<owl_knowledge_rules>` lalu `<owl_handoff_memory>`), dan `FormatPromptText` tetap menjaga keduanya sebelum `<user_prompt>` |
| File `.json.gz` korup saat `persist_on_exit = true` | Abaikan error decode dengan peringatan ringan, hapus file rusak, lanjutkan dengan memori kosong tanpa crash |

---

## 12. Checklist E2E V4

- [ ] Kerja di `antigravity-cli`: edit file + jalankan command, cek `/memory` terisi ringkas
- [ ] Switch `/ai-tool` ke `claude-cli` → prompt pertama langsung tahu file & progres sebelumnya tanpa mengulang penjelasan
- [ ] Prompt kedua di `claude-cli` tidak mengirim ulang `<owl_handoff_memory>`
- [ ] Switch balik ke `antigravity-cli` → progres di `claude-cli` juga ikut terbawa
- [ ] Aturan `/all-md` tetap ikut aktif bersama `<owl_handoff_memory>` setelah switch
- [ ] Simulasi 200+ turn → ukuran payload tetap `≤ 8 KB` dan RAM tetap ringan
- [ ] `/memory pin`, `/memory off/on`, dan `/memory clear` berfungsi dari TUI
- [ ] `/clear` membersihkan memori handoff sepenuhnya
- [ ] `/exit` dengan config default (`persist_on_exit = false`) tidak meninggalkan file `.md` atau snapshot di disk
