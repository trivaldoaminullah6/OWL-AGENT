```text
 ▄██▄              ▄██▄
 █████▄▄▄▄▄▄▄▄▄▄▄▄█████
████████████████████████    ▄███▄  ██   ██ ██          ▄███▄   ▄████▄ █████ ███  ██ ██████
████▀▄▄▄▄▄▀██▀▄▄▄▄▄▀████   ██   ██ ██   ██ ██         ██   ██ ██      ██    ████ ██   ██
████ █▀  █ ██ █▀  █ ████   ██   ██ ██ █ ██ ██    ███  ███████ ██  ███ ████  ██ ████   ██
████ █▄▄▄█ ██ █▄▄▄█ ████   ██   ██ ███ ███ ██         ██   ██ ██   ██ ██    ██  ███   ██
█████▄▄▄▄▄████▄▄▄▄▄█████    ▀███▀  ██   ██ █████      ██   ██  ▀████▀ █████ ██   ██   ██
████████████████████████
 ▀████████████████████▀    OWL-AGENT v0.1.0 · Terminal TUI for Antigravity (agy) & Claude CLI
   ▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
```

# OWL-AGENT

Owl-Agent adalah antarmuka terminal (TUI/CLI) berbasis Go (`bubbletea`, `lipgloss`, `glamour`) untuk menjalankan **Antigravity CLI (`agy`)** dan **Claude Code CLI (`claude`)** dalam satu jendela terminal.

Mendukung perpindahan backend langsung di tengah sesi (`/ai-tool`) dengan memori konteks lintas-tool (`/memory`), manajemen aturan dan skill `.md` universal (`/all-md`), tagging `@file`, serta lampiran gambar dari clipboard.

---

## Dukungan Sistem Operasi

| Platform | Status | Keterangan |
| :--- | :--- | :--- |
| **Linux (`x86_64` / `arm64`)** | Didukung penuh | Target utama. Mendukung isolasi process group, `PR_SET_PDEATHSIG`, dan `PR_SET_CHILD_SUBREAPER` untuk mencegah proses zombie, serta clipboard gambar/teks lewat Wayland (`wl-clipboard`) atau X11 (`xclip`). |
| **Windows via WSL2** | Didukung | Jalankan di dalam distribusi Linux WSL2 (misalnya Ubuntu atau Debian) seperti pada Linux. |
| **Windows (Native PowerShell / CMD)** | Belum didukung | Manajemen subprocess di `internal/backend/proc_other.go` dan `internal/detect/detect.go` masih memakai syscall POSIX (`Setpgid`, `Getpgid`, `Kill`), sehingga build native Windows gagal. Gunakan WSL2. |
| **macOS (Darwin)** | Eksperimental | Lolos kompilasi (`GOOS=darwin`); TUI dan cleanup process group berjalan. Catatan: paste gambar `Ctrl+V` dan `/copy` saat ini hanya mendeteksi `wl-paste`, `wl-copy`, dan `xclip`, sehingga salin teks di macOS memakai seleksi terminal bawaan (`Cmd+C`). |

---

## Prasyarat

### 1. AI CLI Backend (Wajib Minimal Satu)

Owl-Agent tidak menyertakan maupun memodifikasi binary atau file kredensial backend. Pasang dan lakukan login pada minimal satu CLI berikut secara manual sebelum menggunakan `owl`:

- **Antigravity CLI (`agy`)**: minimal versi `1.5.25`, tersedia di `PATH`, dan sudah login. Jalankan `agy` untuk autentikasi akun, lalu verifikasi dengan `agy --version` dan `agy usage --json`.
- **Claude Code CLI (`claude`)**: tersedia di `PATH`, dan sudah login. Jalankan `claude auth login` (atau `claude`), lalu verifikasi dengan `claude --version` dan `claude auth status`.

Keduanya dapat dipasang sekaligus agar Anda bisa berpindah backend kapan saja lewat `/ai-tool`.

### 2. Komponen Opsional (Direkomendasikan)

- **Git**: digunakan secara read-only (`git diff --stat`, `git status`) oleh Cross-Tool Switch Memory (`/memory`) untuk menyusun ringkasan perubahan kode saat pindah backend.
- **Tool Clipboard Linux**:
  - Wayland: `wl-clipboard` (`wl-paste`, `wl-copy`)
  - X11: `xclip`
  Dibutuhkan untuk fitur `Ctrl+V` (paste gambar/teks dari clipboard) dan `/copy` (`Ctrl+Y`).

---

## Instalasi (1 Perintah, Tanpa `git clone`)

> **Catatan rilis:** Perintah di bawah mengunduh binary rilis dari GitHub Releases (`v*`) dengan verifikasi SHA256 otomatis. Pastikan tag rilis (mis. `v0.1.0`) sudah tersedia di GitHub Releases.

```bash
curl -fsSL https://raw.githubusercontent.com/trivaldoaminullah6/OWL-AGENT/main/install.sh | sh
```

Opsi installer:

```bash
# Pasang versi tertentu
curl -fsSL https://raw.githubusercontent.com/trivaldoaminullah6/OWL-AGENT/main/install.sh | sh -s -- --version v0.1.0

# Pasang sekaligus tool clipboard Linux (wl-clipboard / xclip via sudo)
curl -fsSL https://raw.githubusercontent.com/trivaldoaminullah6/OWL-AGENT/main/install.sh | sh -s -- --with-deps

# Update ke versi terbaru (cukup jalankan ulang)
curl -fsSL https://raw.githubusercontent.com/trivaldoaminullah6/OWL-AGENT/main/install.sh | sh

# Uninstall binary + blok PATH (~/.config/owl tetap aman; tambah --purge untuk hapus semuanya)
curl -fsSL https://raw.githubusercontent.com/trivaldoaminullah6/OWL-AGENT/main/install.sh | sh -s -- --uninstall
```

Setelah selesai, muat ulang shell (`source ~/.bashrc` atau buka terminal baru), lalu jalankan:

```bash
owl --version
owl
```

### Clipboard (Opsional untuk Linux / WSL2)

```bash
# Ubuntu / Debian (Wayland)
sudo apt install wl-clipboard

# Ubuntu / Debian (X11)
sudo apt install xclip
```

### Kustomisasi Rules (`owl rules`)

Binary `owl` sudah menyertakan aturan default `all-md` secara *embedded* di memori (tanpa perlu folder clone), dengan prioritas layer (kanan menimpa kiri):
`embedded` < `~/.config/owl/all-md` < `DefaultRepoDir` < `<cwd>/all-md` < `--rules-dir`.

```bash
owl rules list               # Lihat daftar rules aktif beserta sumber layernya
owl rules init               # Salin rules bawaan ke ~/.config/owl/all-md untuk dikustomisasi
owl rules init --force       # Timpa file yang sudah ada di ~/.config/owl/all-md
owl --no-default-rules       # Jalankan tanpa layer embedded bawaan
```

### Build dari Source (Developer)

Membutuhkan **Go** `1.27.4` (atau versi kompatibel sesuai `go.mod`) dan `make` (opsional):

```bash
git clone https://github.com/trivaldoaminullah6/OWL-AGENT.git
cd OWL-AGENT
make install
```

Atau tanpa `git clone` jika `go` sudah terpasang:

```bash
curl -fsSL https://raw.githubusercontent.com/trivaldoaminullah6/OWL-AGENT/main/install.sh | sh -s -- --from-source
```

Saat pertama kali dijalankan, Owl-Agent mendeteksi `agy` dan `claude` secara paralel. Jika belum ada CLI yang terpasang atau login, TUI menampilkan layar setup berisi status masing-masing CLI dan langkah loginnya. Setelah login di terminal lain, jalankan `/ai-tool` di dalam `owl` untuk memuat ulang deteksi tanpa perlu keluar.

---

## Cara Penggunaan & Flag CLI

### Contoh Perintah Dasar

```bash
owl                                  # Jalankan TUI interaktif (pilih backend otomatis)
owl --tool claude                    # Mulai langsung dengan Claude Code CLI
owl --tool agy --model <model-id>    # Mulai dengan Antigravity dan model tertentu
owl --cwd /path/ke/proyek            # Tentukan direktori kerja sesi
owl --session <session-id>           # Lanjutkan sesi sebelumnya
owl --plain "Ringkas arsitektur repo" # Mode non-TUI satu prompt (lewat agy)
owl --debug                          # Simpan log JSON-RPC & stderr ter-redaksi
```

### Daftar Flag CLI

| Flag | Deskripsi |
| :--- | :--- |
| `--tool <id>` | Pilih backend AI CLI awal (`claude`, `agy`, atau `antigravity`). |
| `--agy-path <path>` | Override path binary `agy`. |
| `--claude-path <path>` | Override path binary `claude`. |
| `--cwd <dir>` | Direktori kerja untuk sesi aktif. |
| `--add-dir <dir>` | Tambah direktori workspace tambahan (bisa diulang). |
| `--model <id>` | Model awal yang digunakan saat sesi dimulai. |
| `--agent <name>` | Nama agent yang diteruskan ke `agy acp`. |
| `--mode <mode>` | Mode eksekusi awal (`default`, `accept-edits`, `auto`, `plan`). |
| `--rules-dir <dir>` | Direktori kustom berisi file `.md` aturan/skill `all-md`. |
| `--no-default-rules` | Nonaktifkan layer rules `all-md` embedded bawaan. |
| `--session <id>` | Muat atau lanjutkan sesi dengan ID tertentu saat startup (`--resume` sebagai alias). |
| `--no-memory` | Nonaktifkan cross-tool switch memory untuk sesi ini. |
| `--sandbox` | Jalankan `agy acp` dengan flag `--sandbox`. |
| `--debug` | Tulis log debug JSON-RPC + stderr ter-redaksi ke `~/.local/state/owl/debug-<timestamp>.log`. |
| `--no-color` | Nonaktifkan warna terminal. |
| `--plain` | Mode non-TUI untuk menjalankan satu prompt lalu keluar. |
| `--version` | Tampilkan versi `owl-agent` dan keluar. |
| `--pprof` | Jalankan server `net/http/pprof` di `127.0.0.1:6060` (khusus build `make build-debug`). |

---

## Konfigurasi & Environment Variables

File konfigurasi disimpan di `~/.config/owl/config.toml`.

Urutan prioritas resolusi opsi:
1. CLI flag (`--tool`, `--agy-path`, `--claude-path`, `--rules-dir`)
2. Environment variable
3. `~/.config/owl/config.toml`
4. Pencarian otomatis di `PATH`

### Environment Variables

| Variabel | Fungsi |
| :--- | :--- |
| `OWL_TOOL` | Backend default (`antigravity` / `agy` atau `claude`). |
| `OWL_AGY_PATH` | Override path binary `agy`. |
| `OWL_CLAUDE_PATH` | Override path binary `claude`. |
| `OWL_RULES_DIR` | Override direktori aturan `all-md`. |
| `GOMEMLIMIT` | Batas soft heap Go runtime (default otomatis `128MiB` jika tidak diset). |

### Contoh `~/.config/owl/config.toml`

Pilihan tema bawaan: `dark`, `light`, `dracula`, `nord`, `catppuccin`.

```toml
[general]
tool = "antigravity"
theme = "dark"
rules_dir = ""
all_md_mode = "all"

[antigravity]
bin = ""

[claude]
bin = ""
path = "stream-json"

[memory]
enabled = true
max_handoff_bytes = 8192
preserve_chat_view_on_switch = true
use_git = true
resume_native = true
persist_on_exit = false
persist_ttl_days = 7
```

---

## Slash Commands & Pintasan Keyboard

### Local Slash Commands

| Command | Fungsi |
| :--- | :--- |
| `/ai-tool` | Pilih, ganti, atau refresh status backend AI CLI (`antigravity` / `claude`). |
| `/memory` | Kelola memori switch `/ai-tool` (`preview`, `pin`, `goal`, `clear`, `compact`). |
| `/9router` | Aktifkan/nonaktifkan gateway 9Router lokal dan akses menu interfacenya. |
| `/all-md` | Kelola skill & aturan `.md` lintas backend: import, hapus, aktifkan semua, atau pilih per file (alias: `/rules`, `/skills`). |
| `/model` | Ganti model, tingkat thinking, atau mode eksekusi. |
| `/usage` | Tampilkan batas kuota akun aktif. |
| `/resume` | Daftar dan muat ulang sesi sebelumnya. |
| `/clear` | Mulai sesi baru dan bersihkan tampilan chat. |
| `/theme` | Ganti tema warna TUI. |
| `/copy` | Salin jawaban assistant terakhir ke clipboard. |
| `/help` | Tampilkan daftar slash command lokal dan agent. |
| `/debug` | Tampilkan path log debug aktif (`/debug mem` menampilkan statistik heap/RSS pada build `owldebug`). |
| `/exit` | Keluar dari Owl-Agent dengan bersih (alias: `/quit`). |

Selain command lokal di atas, daftar **Agent/Skill Commands** (seperti `/plan`, `/goal`, `/compact`) dimuat secara dinamis dari backend aktif. Jika terjadi nama yang sama antara command lokal dan agent, gunakan `/local:<nama>` atau `/agent:<nama>`, atau pilih langsung dari popup autocomplete.

### Pintasan Keyboard

| Pintasan | Aksi |
| :--- | :--- |
| `Shift+Tab` | Ganti mode eksekusi (`default`, `accept-edits`, `auto`, `plan`). |
| `@file` | Autocomplete dan sematkan file, folder, atau gambar workspace ke prompt. |
| `Ctrl+V` | Paste gambar (Wayland/X11) atau teks dari clipboard ke prompt. |
| `Ctrl+X` | Hapus lampiran gambar pada input saat ini. |
| `Ctrl+Y` | Salin respons assistant terakhir ke clipboard. |
| `Ctrl+C` | Tekan 1x untuk membatalkan respons yang sedang berjalan; tekan 2x untuk keluar. |

### Dokumentasi Terkait

- Panduan sistem aturan & skill universal: [all-md/README.md](all-md/README.md)
- Desain Cross-Tool Switch Memory V4: [plan-version/PLAN-V4.md](plan-version/PLAN-V4.md)
- Analisis performa, benchmark, dan penggunaan RAM: [pengoptimalan.md](pengoptimalan.md)

---

## Pengembangan & Pengujian

```bash
make build                               # Build binary rilis ke ./bin/owl (-trimpath -s -w)
make build-debug                         # Build binary debug dengan tag owldebug (/debug mem & --pprof)
make vet                                 # Jalankan go vet ./...
make test                                # Jalankan seluruh unit test
make test-race                           # Jalankan test dengan race detector
go test -tags owldebug ./...             # Uji build debug tag owldebug
go test -bench=. -benchmem ./internal/tui # Benchmark rendering chat TUI
```
