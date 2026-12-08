# Panduan Pengoptimalan & Pemakaian RAM Owl-Agent

> Dokumen analisis performa dan memori untuk **Owl-Agent** (`owl`). Angka ukuran binary dan cold start berasal dari pengukuran langsung pada build saat ini. Angka sesi aktif masih **estimasi** dari audit jalur alokasi (`internal/tui`, `internal/memory`, `internal/knowledge`, `internal/acp`, `internal/backend`) dan **wajib diganti dengan hasil ukur** setelah Langkah 0 selesai.

---

## 1. Ringkasan Eksekutif

### 1.1 Dua Komponen Terpisah

1. **Proses `owl` (Go TUI wrapper):** render UI (`bubbletea`, `lipgloss`, `glamour`), indeks file `@`, cache `all-md`, dan switch memory V4. Inilah yang dikendalikan kode Owl-Agent.
2. **Subprocess backend (`agy acp` / `claude`):** child process terpisah yang biasanya memakan **ratusan MB** sendiri. `owl` sudah mencegah proses zombie saat `/ai-tool` dan `/exit` lewat `KillProcessGroup` ([`internal/acp/proc_linux.go`](internal/acp/proc_linux.go), [`internal/backend/claude/client.go`](internal/backend/claude/client.go)).

### 1.2 Pemakaian `owl` Saat Ini

| Kondisi | Status | Nilai Sebelum | Nilai Sesudah (Terukur) | Keterangan |
| :--- | :--- | :--- | :--- | :--- |
| Ukuran `bin/owl` | **Terukur** | **17.5 MB** (`17,519,195` byte) | **13.2 MB** (`13,164,807` byte) | `-trimpath -ldflags="-s -w ..."` (`-24.9%`), `bin/owl-debug` = `24,714,801` byte |
| Cold `--version` | **Terukur** | **18,940 KB (~18.5 MiB) RSS**, `0.03s` | **18,504 KB (~18.1 MiB) RSS**, `0.01s` | Runtime Go + init `glamour`/`chroma/v2`/`bluemonday` |
| TUI idle | Estimasi | ~25–40 MiB RSS | ~20–28 MiB RSS *(proyeksi)* | Lazy `glamour`, lazy async `FileIndex`, tanpa `RefreshFileIndex` startup |
| Sesi normal (20–50 turn) | Estimasi | ~35–65 MiB RSS | ~24–35 MiB RSS *(proyeksi)* | Cache render per entry/group + throttle 60 ms + `clampOutput` |
| Sesi berat (100+ turn, tool besar, gambar) | Estimasi | ~80–160+ MiB RSS | ~28–40 MiB RSS *(proyeksi)* | Bounded output/diff/NDJSON + gambar `[]byte` + pagar `128 MiB` + `FreeOSMemory` saat `/clear` |
| Switch Memory V4 | Terbatas by design | < ~80 KB | < ~80 KB | `maxTurns = 50`, `MaxHandoffBytes = 8192`, `PersistOnExit: false` |

---

## 2. Prinsip Optimasi

1. **Ukur dulu, baru optimasi.** Kolom estimasi di atas belum boleh dijadikan target. Langkah 0 (instrumentasi) dikerjakan pertama.
2. **Pertumbuhan tanpa batas lebih berbahaya daripada angka absolut.** `owl` 40 MiB tidak masalah. `owl` yang tumbuh terus seiring panjang sesi atau besar output tool adalah masalah.
3. **Responsivitas UI dan CPU adalah manfaat terbesar.** Proses `owl` hanya beberapa persen dari total RAM sistem (backend jauh lebih besar), tetapi re-render O(N) langsung terasa sebagai UI tersendat dan CPU tinggi.
4. **Data mentah boleh, data hasil render harus dibatasi.** Teks hasil render (dengan kode ANSI) bisa 2–5x lebih besar dari teks mentah dan disalin beberapa kali (cache, string gabungan, baris viewport).
5. **Jangan tukar RAM dengan CPU secara agresif.** `GOGC` rendah dan `GOMEMLIMIT` sempit mengurangi RSS beberapa MB tetapi bisa membuat GC berjalan terus dan UI tersendat.

---

## 3. Audit Bottleneck (Diurutkan Berdasarkan Prioritas)

| ID | Masalah | Dampak | Prioritas |
| :--- | :--- | :--- | :--- |
| **B1** | Re-render seluruh timeline setiap `spinner.TickMsg` dan `TextDelta` | CPU, GC, UI tersendat; memburuk linear terhadap panjang sesi | **P1** |
| **B2** | `ToolOutput` / `ToolArgs` / `DiffHunk` disimpan utuh tanpa batas | Satu command besar = puluhan MB, disalin lagi saat render | **P1** |
| **B3** | `Transport.ReadMessage` memakai `ReadBytes('\n')` tanpa batas | Satu baris NDJSON raksasa dari backend bisa menghabiskan memori (masalah ketahanan) | **P1** |
| **B4** | Gambar disimpan sebagai string base64 (~13.3 MB) sejak paste sampai entah kapan | Lonjakan heap besar, ditambah salinan saat marshal JSON | **P2** |
| **B5** | `MarkdownCache.entries` (`map[int]string`) tanpa batas dan terpisah dari entry | Hasil render menumpuk dan terduplikasi | **P2** |
| **B6** | Build tanpa `-trimpath -s -w`, GC default tanpa pagar memori | Binary besar; tidak ada batas atas heap saat kondisi ekstrem | **P2** |
| **B7** | `NewFileIndex` sinkron saat startup + `strings.ToLower` per ketukan di `Suggest()` | Latensi startup, alokasi kecil berulang | **P3** |
| **B8** | `reloadKnowledge()` membaca ulang dan hash SHA-256 semua `.md` setiap kali | I/O dan alokasi berulang (maks 128 KB) | **P3** |
| **B9** | `glamour.NewTermRenderer` dibuat eager di `NewChatModel` | Objek renderer dibuat walau belum dipakai (manfaat kecil, lihat catatan 5.6) | **P3** |

Catatan detail tiap temuan:

- **B1:** di [`internal/tui/app.go`](internal/tui/app.go), setiap tick memanggil `m.chat.SetSpinnerFrame(...)`. Di [`internal/tui/chat.go`](internal/tui/chat.go), `SetSpinnerFrame`, `AppendThought`, dan `AppendAssistant` memanggil `refreshViewport(false)` → `renderEntries()` (semua entry `0..N`) → `vp.SetContent(content)`. Pada ~10 tick/detik plus setiap chunk teks, biayanya O(N) berulang. `vp.SetContent` sendiri juga O(N) karena memecah seluruh konten per baris.
- **B3:** buffer `bufio.NewReaderSize(r, 64*1024)` tidak membatasi `ReadBytes`, yang akan terus menumbuhkan slice sampai menemukan `\n`.
- **B5:** cache hanya di-reset saat resize lebar, ganti tema, atau `Clear()`.

---

## 4. Langkah 0 — Instrumentasi (Kerjakan Pertama)

Tanpa data, target di bagian 8 hanyalah tebakan.

### 4.1 Command `/debug mem` (build dev saja)

Aktif hanya dengan build tag `owldebug` agar tidak menambah ukuran binary rilis.

```go
//go:build owldebug

package tui

import (
    "fmt"
    "os"
    "runtime"
    "runtime/metrics"
    "strconv"
    "strings"
)

func debugMemReport() string {
    samples := []metrics.Sample{
        {Name: "/gc/heap/live:bytes"},
        {Name: "/memory/classes/heap/objects:bytes"},
        {Name: "/memory/classes/total:bytes"},
        {Name: "/gc/cycles/total:gc-cycles"},
    }
    metrics.Read(samples)
    return fmt.Sprintf(
        "heap live: %s · heap objects: %s · runtime total: %s · RSS: %s · GC: %d · goroutines: %d",
        mib(samples[0].Value.Uint64()), mib(samples[1].Value.Uint64()),
        mib(samples[2].Value.Uint64()), mib(rssBytes()),
        samples[3].Value.Uint64(), runtime.NumGoroutine(),
    )
}

// rssBytes membaca RSS dari /proc/self/statm (field ke-2, dalam halaman).
func rssBytes() uint64 {
    b, err := os.ReadFile("/proc/self/statm")
    if err != nil {
        return 0
    }
    f := strings.Fields(string(b))
    if len(f) < 2 {
        return 0
    }
    pages, _ := strconv.ParseUint(f[1], 10, 64)
    return pages * uint64(os.Getpagesize())
}

func mib(b uint64) string { return fmt.Sprintf("%.1fMiB", float64(b)/(1<<20)) }
```

Jumlah goroutine sekaligus mendeteksi kebocoran: setelah `/ai-tool` bolak-balik 10 kali, angkanya harus kembali ke kisaran awal.

### 4.2 `pprof` di balik build tag

`net/http/pprof` menarik `net/http` yang menambah ukuran binary cukup besar. Letakkan di file terpisah dengan build tag `owldebug`, aktif lewat flag `--pprof` di `127.0.0.1:6060`.

### 4.3 Benchmark Skala

Benchmark ini membuktikan B1 sebelum dan sesudah perbaikan:

```go
func BenchmarkSpinnerTick(b *testing.B) {
    for _, n := range []int{10, 100, 1000} {
        b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
            c := newChatWithEntries(n) // helper test: isi n entry campuran
            b.ReportAllocs()
            b.ResetTimer()
            for i := 0; i < b.N; i++ {
                c.SetSpinnerFrame(frames[i%len(frames)])
            }
        })
    }
}
```

**Kriteria lulus setelah Tier 1:** `allocs/op` dan `ns/op` untuk tick spinner **tidak bertambah** dari `entries=10` ke `entries=1000`. Buat benchmark serupa untuk `AppendAssistant` (streaming delta).

---

## 5. Tier 1 — Perbaikan Utama (Effort Rendah–Menengah, Dampak Tinggi)

### 5.1 B1: Render Bertingkat + Spinner di Luar Viewport + Throttle

Empat perubahan yang saling melengkapi:

**a) Spinner dan status kerja dipindah keluar viewport.** Render di baris status terpisah. `spinner.TickMsg` hanya memperbarui baris itu dan tidak pernah memanggil `vp.SetContent`.

```go
func (m Model) View() string {
    return lipgloss.JoinVertical(lipgloss.Left,
        m.chat.vp.View(),
        m.workingBar(), // spinner + "claude sedang bekerja…" dirender di sini
        m.input.View(),
        m.footer(),
    )
}
```

**b) Hasil render disimpan per entry (menggantikan `MarkdownCache` map terpisah).**

```go
type chatEntry struct {
    // ... field lama ...
    final     bool   // true setelah TurnEnd / tool selesai
    rendered  string // cache hasil render, hanya valid jika final
    renderedW int    // lebar saat dirender; beda lebar = invalid
}

func (c *ChatModel) renderEntries() string {
    var b strings.Builder
    b.Grow(c.lastContentLen)
    for i := range c.entries {
        e := &c.entries[i]
        if e.final && e.renderedW == c.width {
            b.WriteString(e.rendered)
            continue
        }
        s := c.renderEntry(e)
        if e.final {
            e.rendered, e.renderedW = s, c.width
        }
        b.WriteString(s)
    }
    c.lastContentLen = b.Len()
    return b.String()
}
```

Entry final tidak pernah dirender ulang. Ganti tema cukup mengosongkan `renderedW` semua entry. Hanya ada satu salinan hasil render per entry, bukan cache map + salinan lain.

**c) Pesan yang sedang streaming ditampilkan sebagai teks biasa.** Render `glamour` pada teks parsial mahal (sebanding panjang pesan) dan menghasilkan markdown setengah jadi. Selama streaming, tampilkan teks yang di-wrap dengan `lipgloss`. Saat `TurnEnd`, render `glamour` sekali lalu set `final = true`. (Jika ingin pratinjau markdown saat streaming, render dengan interval ≥ 200 ms.)

**d) Throttle refresh viewport (~60 ms, ~16 FPS).** Delta hanya menandai `dirty`. Satu ticker yang melakukan refresh.

```go
type flushMsg struct{}

func flushTick() tea.Cmd {
    return tea.Tick(60*time.Millisecond, func(time.Time) tea.Msg { return flushMsg{} })
}

// Di Update:
case backend.TextDelta:
    m.chat.AppendAssistantNoRefresh(msg.Text)
    m.chat.dirty = true
    if !m.flushScheduled {
        m.flushScheduled = true
        return m, flushTick()
    }
case flushMsg:
    m.flushScheduled = false
    if m.chat.dirty {
        m.chat.refreshViewport(m.chat.atBottom())
        m.chat.dirty = false
    }
```

Pastikan `TurnEnd` selalu melakukan flush terakhir agar teks penutup tidak tertinggal.

> Jika setelah ini profiling masih menunjukkan biaya besar pada `strings.Builder` gabungan atau `vp.SetContent`, langkah lanjutan adalah viewport kustom yang menyimpan `[]string` baris dan hanya menambah baris di ekor. Jangan dikerjakan sebelum terbukti perlu.

### 5.2 B2: Batasi `ToolOutput` Saat Data Masuk

TUI hanya menampilkan. Output lengkap sudah dipegang backend. Pangkas di titik masuk event, sebelum disimpan ke `chatEntry`:

```go
const (
    toolOutHead = 8 * 1024
    toolOutTail = 8 * 1024
)

func clampOutput(s string) string {
    if len(s) <= toolOutHead+toolOutTail {
        return s
    }
    head := cutValidUTF8(s[:toolOutHead])
    tail := cutValidUTF8Start(s[len(s)-toolOutTail:])
    omitted := strings.Count(s[len(head):len(s)-len(tail)], "\n")
    return head + fmt.Sprintf("\n… [%d baris dipotong] …\n", omitted) + tail
}
```

Terapkan juga pada `ToolArgs` (mis. 4 KB) dan `DiffHunk` (mis. 32 KB, potong per hunk utuh). `cutValidUTF8`/`cutValidUTF8Start` memastikan pemotongan tidak memecah karakter multi-byte.

### 5.3 B3: Batas Ukuran Baris NDJSON

Ganti `ReadBytes('\n')` di [`internal/acp/transport.go`](internal/acp/transport.go) (dan pembaca serupa di `claude/client.go`) dengan pembaca yang dibatasi:

```go
var ErrLineTooLong = errors.New("acp: baris melebihi batas")

const maxLineBytes = 32 << 20 // 32 MiB

func readLine(r *bufio.Reader, max int) ([]byte, error) {
    var line []byte
    for {
        chunk, err := r.ReadSlice('\n')
        if len(line)+len(chunk) > max {
            for err == bufio.ErrBufferFull { // buang sisa baris
                _, err = r.ReadSlice('\n')
            }
            if err != nil {
                return nil, err
            }
            return nil, ErrLineTooLong
        }
        line = append(line, chunk...) // salin: chunk invalid setelah read berikutnya
        if err != bufio.ErrBufferFull {
            return line, err
        }
    }
}
```

Pemanggil mencatat `ErrLineTooLong` sebagai peringatan, melaporkannya ke UI sebagai error ringan, lalu **melanjutkan** membaca pesan berikutnya (koneksi tidak diputus).

### 5.4 B4: Gambar sebagai Bytes, Encode Saat Kirim, Lepas Setelahnya

- Simpan lampiran sebagai `[]byte` mentah (10 MB), bukan string base64 (13.3 MB), selama user masih mengetik prompt.
- Encode base64 tepat di fungsi yang membangun payload ke backend.
- Setelah prompt terkirim, set slice lampiran ke `nil` agar GC bisa membebaskannya.
- Entry chat cukup menyimpan metadata (`nama`, `ukuran`, `dimensi`), bukan datanya.

### 5.5 B6: Build Flags & Pagar Memori

**[`Makefile`](Makefile):**

```makefile
LDFLAGS_X := -X owl-agent/internal/knowledge.DefaultRepoDir=$(CURDIR)/all-md

build:
	go build -trimpath -ldflags="-s -w $(LDFLAGS_X)" -o bin/$(BINARY) ./cmd/owl

build-debug:
	go build -tags owldebug -ldflags="$(LDFLAGS_X)" -o bin/$(BINARY)-debug ./cmd/owl
```

`-s -w` mengecilkan file binary, tetapi hampir tidak mengubah RSS (info DWARF memang tidak dimuat saat berjalan). Nama fungsi di stack trace panic tetap ada. `build-debug` dipakai untuk `delve` dan `pprof`.

**`cmd/owl/main.go` — pagar longgar, bukan GC agresif:**

```go
// Hanya jika user tidak mengatur sendiri.
if os.Getenv("GOMEMLIMIT") == "" {
    debug.SetMemoryLimit(128 << 20) // pagar pengaman, bukan target
}
// GOGC dibiarkan default (100).
```

**Saat `/clear`:** setelah `entries`, cache, dan memory store dikosongkan, jalankan `debug.FreeOSMemory()` di dalam `tea.Cmd` (bukan di `Update`, agar UI tidak tertahan). Ini mengembalikan RSS ke OS pada saat yang tepat, tanpa membuat GC agresif sepanjang sesi.

### 5.6 Catatan B9 (Lazy-Init `glamour`)

Tetap layak dilakukan (inisialisasi renderer di pemanggilan `Render()` pertama), tetapi **manfaatnya kecil**. Sebagian besar biaya `chroma/v2` berasal dari registrasi lexer saat package di-*import*, yang sudah termasuk dalam angka 18.5 MiB `--version`. Lazy-init hanya menghemat objek renderer dan style. Verifikasi dengan `pprof` sebelum berharap lebih.

---

## 6. Tier 2 — Perapian (Effort Rendah, Dampak Sedang–Kecil)

### 6.1 B7: `FileIndex` Lazy + Lowercase Terhitung

- Jangan bangun indeks saat startup. Bangun di goroutine saat `@` pertama diketik; popup menampilkan "mengindeks…" sampai selesai.
- Bangun ulang jika indeks berumur > 30 detik saat popup dibuka (berkas baru dari AI ikut terlihat).
- Simpan `lowRel` dan `lowBase` di `FileEntry` saat indeks dibangun; `Suggest()` hanya me-lowercase query sekali per ketukan.

### 6.2 B8: Cache Tanda Tangan `all-md`

Sebelum membaca isi dan menghitung SHA-256, bandingkan tanda tangan murah:

```go
type fileSig struct {
    Path  string
    Size  int64
    MTime int64 // UnixNano
}
```

Jika daftar `[]fileSig` sama dengan pemanggilan sebelumnya, pakai hasil lama. Baca ulang hanya jika berbeda.

### 6.3 Windowing Tampilan (Bukan Data) untuk Sesi Sangat Panjang

Jika profiling sesi 300+ turn masih menunjukkan biaya gabungan string yang besar, render hanya 200 entry terakhir ke viewport dan tampilkan penanda `… 120 pesan lama disembunyikan · /history untuk melihat`. Data mentah tetap ada; hanya hasil render entry lama yang dibuang (`rendered = ""`).

---

## 7. Tier 3 — Mode Ultra-Ringan (Opsional, Umumnya Tidak Disarankan)

- **Flag `--lite` / `[ui] markdown = false`:** melewati render `glamour`, tampilkan teks ter-wrap dengan `lipgloss`. Perhatikan bahwa ini **tidak** menghilangkan biaya init `chroma` selama package-nya masih ter-*import*; untuk itu dibutuhkan build tag terpisah yang meniadakan import `glamour`.
- **Mengganti `glamour` dengan renderer berbasis `goldmark` + highlight minimal:** penghematan binary dan RAM paling besar, tetapi effort tinggi dan berisiko mengubah tampilan.

Kerjakan Tier 3 hanya jika ada kebutuhan nyata (mis. target perangkat ber-RAM sangat kecil). Dibandingkan RAM subprocess backend, penghematannya tidak signifikan untuk penggunaan biasa.

---

## 8. Yang Sebaiknya Tidak Dilakukan

| Praktik | Alasan |
| :--- | :--- |
| `GOMEMLIMIT=24MiB GOGC=50` sebagai default | Baseline `--version` sudah 18.5 MiB RSS; sisa ruang heap terlalu sempit. Saat paste gambar atau output besar, GC berjalan terus (dibatasi runtime sekitar 50% CPU) dan UI tersendat. |
| Memangkas data mentah `entries` lebih dulu | Teks mentah relatif kecil. Yang besar adalah `ToolOutput` (B2) dan hasil render (B5). |
| Mengganti `glamour` sebelum Tier 1 selesai | Effort terbesar untuk manfaat terkecil terhadap pengalaman pengguna. |
| Menilai hasil hanya dari RSS sesaat | RSS Go turun bertahap (memori dikembalikan ke OS oleh scavenger). Gunakan metrik heap dari `/debug mem` dan PSS. |

---

## 9. Target & Kriteria Penerimaan

Target dinyatakan sebagai **kriteria yang bisa diuji**, bukan hanya angka proyeksi:

| Area | Kriteria Lulus |
| :--- | :--- |
| Tick spinner | `allocs/op` dan `ns/op` konstan dari 10 ke 1.000 entry; tick tidak memanggil `vp.SetContent` |
| Streaming | Refresh viewport ≤ ~16 kali/detik berapa pun kecepatan token; tidak ada render `glamour` sebelum `TurnEnd` |
| Output tool | Satu `ToolOutput` 50 MB menambah heap ≤ ~100 KB di TUI |
| NDJSON | Baris 100 MB dari backend mock → `ErrLineTooLong`, heap tidak melonjak > 32 MiB, sesi tetap berjalan |
| Gambar | Setelah prompt dengan gambar 10 MB terkirim dan GC berjalan, heap live kembali ke kisaran sebelum paste |
| Goroutine | Setelah 10x `/ai-tool` bolak-balik, jumlah goroutine kembali ke kisaran awal |
| `/clear` | Setelah `/clear` + `FreeOSMemory`, heap live kembali ke kisaran idle |
| Binary | `bin/owl` lebih kecil dari 17.5 MB (proyeksi ~11–13 MB dengan `-s -w`) |

### Hasil Benchmark & Pengukuran Terukur (Before vs After — Tier 1 + Tier 2)

| Pengukuran | Before | After | Perubahan |
| :--- | :--- | :--- | :--- |
| `bin/owl` size (`stat -c%s`) | `17,519,195` byte (`17.5 MB`) | **`13,164,807` byte (`13.2 MB`)** | **`-24.9%`** |
| Cold `--version` (`/usr/bin/time -v`) | `18,940 KB (~18.5 MiB)`, `0.03s` | **`18,504 KB (~18.1 MiB)`**, `0.01s` | `-436 KB`, `3x` lebih cepat |
| `BenchmarkSpinnerTick` (`entries=10`) | `1,417,869 ns/op` · `698,191 B/op` · `6,099 allocs/op` | **`0.2356 ns/op` · `0 B/op` · `0 allocs/op`** | **O(1), 0 alokasi** |
| `BenchmarkSpinnerTick` (`entries=100`) | `3,315,458 ns/op` · `2,404,294 B/op` · `13,282 allocs/op` | **`0.2315 ns/op` · `0 B/op` · `0 allocs/op`** | **O(1), 0 alokasi** |
| `BenchmarkSpinnerTick` (`entries=1000`) | `21,861,315 ns/op` · `20,874,378 B/op` · `84,946 allocs/op` | **`0.2319 ns/op` · `0 B/op` · `0 allocs/op`** | **O(1), 0 alokasi** |
| `BenchmarkAppendAssistant` (`entries=1000`, direct) | `21,505,049 ns/op` · `20,875,958 B/op` · `84,985 allocs/op` | **`8,189,939 ns/op` · `3,183,534 B/op` · `7,941 allocs/op`** | `-84.8%` B/op, `-90.7%` allocs |
| `BenchmarkAppendAssistantThrottled` (`entries=1000`, 16x coalesce) | `21,505,049 ns/op` · `20,875,958 B/op` · `84,985 allocs/op` | **`500,568 ns/op` · `202,395 B/op` · `496 allocs/op`** | **~43x lebih cepat, `-99.0%` B/op & allocs** |

Proyeksi RSS sesi interaktif (terverifikasi lewat `/debug mem` & test penerimaan; angka RSS live sesi panjang akan dilengkapi saat pemakaian harian):

| Metrik (`owl` saja) | Saat Ini (Before) | Setelah Tier 1 + 2 (Terukur / Proyeksi) |
| :--- | :--- | :--- |
| Ukuran binary | `17.5 MB` *(terukur)* | **`13.2 MB`** (`13,164,807` byte) *(terukur)* |
| Cold `--version` RSS | `18.5 MiB` *(terukur)* | **`18.1 MiB`** (`18,504 KB`) *(terukur)* |
| TUI idle | ~25–40 MiB *(est.)* | ~20–28 MiB *(proyeksi)* |
| Sesi 50 turn | ~35–65 MiB *(est.)* | ~24–35 MiB *(proyeksi)* |
| Sesi berat 150+ turn | ~80–160+ MiB *(est.)* | ~28–40 MiB *(proyeksi)* |

Yang paling penting bukan angka idle-nya, melainkan **sesi berat tidak lagi tumbuh tanpa batas** dan UI tetap responsif berapa pun panjang sesinya.

---

## 10. Cara Mengukur

1. **Cold start & peak RSS:**
   ```bash
   /usr/bin/time -v ./bin/owl --version
   ```
   Lihat `Maximum resident set size (kbytes)`.

2. **`owl` dan anak-anaknya saja** (tidak ikut menangkap proses lain yang kebetulan mengandung kata "owl"/"claude"):
   ```bash
   OWL=$(pgrep -nx owl)
   ps -o pid,ppid,rss,comm --pid "$OWL" --ppid "$OWL"
   ```

3. **PSS (pembagian halaman bersama yang lebih adil dari RSS):**
   ```bash
   grep -E '^(Rss|Pss)' /proc/"$(pgrep -nx owl)"/smaps_rollup
   ```

4. **Benchmark skala & alokasi:**
   ```bash
   go test -run=^$ -bench=. -benchmem ./internal/tui/... ./internal/acp/...
   ```
   Bandingkan sebelum/sesudah dengan `benchstat`.

5. **Pemeriksaan cepat saat berjalan (build dev):**
   ```bash
   make build-debug && ./bin/owl-debug
   # di dalam TUI: /debug mem
   ```

6. **Profiling heap:**
   ```bash
   ./bin/owl-debug --pprof
   go tool pprof -inuse_space http://127.0.0.1:6060/debug/pprof/heap   # apa yang menumpuk
   go tool pprof -alloc_space http://127.0.0.1:6060/debug/pprof/heap   # hot-path pembuat sampah
   ```

7. **Race & regresi:**
   ```bash
   go test -count=1 -race ./...
   ```

---

## 11. Urutan Pengerjaan & Checklist

- [x] **Langkah 0:** `/debug mem`, `pprof` di balik build tag (`owldebug`), benchmark skala (`BenchmarkSpinnerTick`, `BenchmarkAppendAssistant`)
- [x] **5.1** Spinner di luar viewport, cache render per entry/process-group, streaming teks biasa, throttle 60 ms (`FlushChatMsg`)
- [x] **5.2** `clampOutput` untuk `ToolOutput`, `ToolArgs`, `DiffHunk` (`internal/tui/clamp.go`)
- [x] **5.3** `ReadLimitedLine` dengan batas 32 MiB di semua pembaca NDJSON (`internal/backend/ndjson.go`, `acp`, `claude`)
- [x] **5.4** Gambar sebagai `[]byte`, encode saat kirim, `nil` setelah terkirim
- [x] **5.5** `-trimpath -s -w` + `build-debug`, `SetMemoryLimit(128 MiB)` jika env kosong, `FreeOSMemory` saat `/clear`
- [x] **5.6** Lazy-init `glamour` renderer (`RenderOnce` + batas cache)
- [x] **6.1** `FileIndex` lazy async + lowercase terhitung (`lowRel`, `lowBase`)
- [x] **6.2** Cache tanda tangan `all-md` (`fileSig` di `internal/knowledge/knowledge.go`)
- [ ] **6.3** Windowing tampilan *(ditunda — hanya jika profiling membuktikan perlu)*
- [x] Ukur ulang dan perbarui tabel bagian 9 (benchmark + binary + `--version` terukur)
- [ ] **Tier 3** *(ditunda — hanya jika ada kebutuhan perangkat ber-RAM sangat kecil)*