# all-md — Universal AI Knowledge & Guardrails (`agy` & `claude`)

Folder ini berisi kumpulan file `.md` (skill, aturan, dan pengetahuan) yang otomatis dimuat oleh **OWL-AGENT** dan diterapkan ke semua backend aktif (**Antigravity / `agy`** maupun **Claude CLI / `claude`**, termasuk `--plain` mode).

## Cara Kerja

1. Setiap file `.md` di dalam `all-md/` (kecuali `README.md` dan file/folder tersembunyi berawalan `.`) dibaca secara otomatis dalam urutan alfabetis (`01-...`, `02-...`, dst.).
2. Aturan dikompilasi menjadi blok `<owl_knowledge_rules>` yang disuntikkan ke sesi aktif saat prompt pertama dikirim, dan otomatis disuntikkan ulang jika isi file `.md` berubah, sesi di-reset (`/clear`), atau backend diganti (`/ai-tool`).
3. Prompt user di UI tetap bersih — blok aturan tidak mengotori riwayat chat.

## Lokasi Pencarian Folder `all-md`

OWL-AGENT menggabungkan folder `all-md` dari lokasi berikut (prioritas menaik; path relatif yang sama pada lokasi lebih tinggi akan menimpa versi sebelumnya):

1. Global: `~/.config/owl/all-md/`
2. Build repo: `<repo>/all-md/` (jika di-build via `Makefile`)
3. Lokasi binary: `<exeDir>/../all-md/` atau `<exeDir>/all-md/`
4. Workspace aktif: `<cwd>/all-md/`
5. Override eksplisit: flag `--rules-dir`, env `OWL_RULES_DIR`, atau `rules_dir` di `~/.config/owl/config.toml`

## Menambah, Menghapus, dan Mengaktifkan Skill via `/all-md`

Jalankan `/all-md` (atau alias `/rules` / `/skills`) langsung di TUI untuk membuka pengelola interaktif:

- **`All Aktif` (baris paling atas)** — tekan `Enter` (atau `a`) untuk mengaktifkan semua file `.md`.
- **Pilih salah satu / beberapa skill** — sorot file `.md` lalu tekan `Enter` untuk mengaktifkan file tersebut saja, atau `Space` untuk toggle centang beberapa file.
- **Import (`i`)** — tekan `i` lalu ketik/paste path file `.md` eksternal untuk menyalinnya ke folder `all-md`.
- **Hapus (`d`)** — sorot file `.md` lalu tekan `d` / `Backspace` / `Delete` dan konfirmasi `y` untuk menghapus file.
- **Toggle on/off (`t`) & Reload (`r`)** — nonaktifkan sementara atau muat ulang dari disk.

Subcommand cepat juga tersedia langsung dari prompt:

- `/all-md import <path>` — salin file `.md` ke `all-md/`
- `/all-md delete <nama>` — hapus file `.md` dari `all-md/`
- `/all-md only <nama>` — aktifkan satu file `.md` saja
- `/all-md all` / `/all-md off` / `/all-md reload`
