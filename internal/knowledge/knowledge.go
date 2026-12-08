package knowledge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// DefaultRepoDir can be set at build time via -ldflags to point to Owl-Agent's all-md directory.
var DefaultRepoDir string

const (
	// MaxFileBytes caps a single .md knowledge file to protect prompt context size.
	MaxFileBytes = 32 * 1024
	// MaxTotalBytes caps total compiled knowledge bytes across all loaded .md files.
	MaxTotalBytes = 128 * 1024

	ModeAll      = "all"
	ModeSelected = "selected"
	ModeOff      = "off"
)

// Doc represents a single loaded markdown rule or skill document.
type Doc struct {
	Name      string
	RelPath   string
	FullPath  string
	SourceDir string
	Title     string
	Content   string
	Bytes     int
	Truncated bool
}

// Bundle holds all discovered and compiled markdown documents from all-md directories.
type Bundle struct {
	Dirs       []string
	Docs       []Doc
	Hash       string
	Warnings   []string
	TotalBytes int
}

// DiscoverDirs returns existing, deduplicated all-md directories in ascending precedence:
// global (~/.config/owl/all-md) < build-time repo dir < executable-adjacent < workspace (<cwd>/all-md) < explicitDir.
func DiscoverDirs(cwd, explicitDir string) []string {
	var candidates []string

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".config", "owl", "all-md"))
	}
	if strings.TrimSpace(DefaultRepoDir) != "" {
		candidates = append(candidates, strings.TrimSpace(DefaultRepoDir))
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "..", "all-md"),
			filepath.Join(exeDir, "all-md"),
		)
	}
	if strings.TrimSpace(cwd) != "" {
		candidates = append(candidates, filepath.Join(cwd, "all-md"))
	}
	if strings.TrimSpace(explicitDir) != "" {
		candidates = append(candidates, strings.TrimSpace(explicitDir))
	}

	seen := make(map[string]bool)
	var out []string
	for _, dir := range candidates {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		canon := canonicalDir(dir)
		if seen[canon] {
			continue
		}
		seen[canon] = true
		out = append(out, canon)
	}
	return out
}

func canonicalDir(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Clean(resolved)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(dir)
}

// LoadOptions configures how all-md knowledge rules are discovered and loaded.
type LoadOptions struct {
	CWD            string
	ExplicitDir    string
	NoDefaultRules bool
}

// Load discovers all-md directories for cwd/explicitDir and loads markdown rules
// on top of the embedded default rules layer.
func Load(cwd, explicitDir string) Bundle {
	return LoadWithOptions(LoadOptions{CWD: cwd, ExplicitDir: explicitDir})
}

// LoadWithOptions loads markdown rules according to opts.
func LoadWithOptions(opts LoadOptions) Bundle {
	return loadDirsInternal(DiscoverDirs(opts.CWD, opts.ExplicitDir), !opts.NoDefaultRules)
}

type fileSig struct {
	Path  string
	Size  int64
	MTime int64
}

var (
	loadCacheMu           sync.Mutex
	cachedDirs            []string
	cachedIncludeEmbedded bool
	cachedSigs            []fileSig
	cachedBundle          Bundle
	hasCachedBundle       bool
)

func collectFileSigs(dirs []string) []fileSig {
	var sigs []fileSig
	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil || path == dir {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(name), ".md") || strings.EqualFold(name, "README.md") {
				return nil
			}
			fi, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			sigs = append(sigs, fileSig{
				Path:  path,
				Size:  fi.Size(),
				MTime: fi.ModTime().UnixNano(),
			})
			return nil
		})
	}
	return sigs
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalFileSigs(a, b []fileSig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cloneBundle(src Bundle) Bundle {
	out := src
	out.Dirs = append([]string(nil), src.Dirs...)
	out.Docs = append([]Doc(nil), src.Docs...)
	out.Warnings = append([]string(nil), src.Warnings...)
	return out
}

// LoadFromDirs loads, merges, and hashes markdown rules from the given ordered directories.
// Later directories override earlier ones when RelPath matches.
func LoadFromDirs(dirs []string) Bundle {
	return loadDirsInternal(dirs, false)
}

func loadDirsInternal(dirs []string, includeEmbedded bool) Bundle {
	sigs := collectFileSigs(dirs)

	loadCacheMu.Lock()
	if hasCachedBundle && cachedIncludeEmbedded == includeEmbedded && equalStrings(dirs, cachedDirs) && equalFileSigs(sigs, cachedSigs) {
		hit := cloneBundle(cachedBundle)
		loadCacheMu.Unlock()
		return hit
	}
	loadCacheMu.Unlock()

	b := loadFromDirsUncached(dirs, includeEmbedded)

	loadCacheMu.Lock()
	cachedDirs = append([]string(nil), dirs...)
	cachedIncludeEmbedded = includeEmbedded
	cachedSigs = sigs
	cachedBundle = cloneBundle(b)
	hasCachedBundle = true
	loadCacheMu.Unlock()

	return b
}

func loadFromDirsUncached(dirs []string, includeEmbedded bool) Bundle {
	b := Bundle{}
	if includeEmbedded {
		b.Dirs = append(b.Dirs, EmbeddedSourceDir)
	}
	b.Dirs = append(b.Dirs, dirs...)
	byRel := make(map[string]Doc)

	if includeEmbedded {
		loadEmbeddedInto(byRel, &b.Warnings)
	}

	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				b.Warnings = append(b.Warnings, fmt.Sprintf("gagal baca %s: %v", path, werr))
				return nil
			}
			if path == dir {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(name), ".md") {
				return nil
			}
			if strings.EqualFold(name, "README.md") {
				return nil
			}

			rel, rerr := filepath.Rel(dir, path)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)

			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				b.Warnings = append(b.Warnings, fmt.Sprintf("gagal baca %s: %v", rel, rerr))
				return nil
			}
			truncated := false
			if len(raw) > MaxFileBytes {
				raw = raw[:MaxFileBytes]
				truncated = true
				b.Warnings = append(b.Warnings, fmt.Sprintf("%s dipotong ke %d KB (melebihi batas file)", rel, MaxFileBytes/1024))
			}

			content := strings.TrimSpace(string(raw))
			if content == "" {
				return nil
			}
			title := extractTitle(content, name)
			byRel[rel] = Doc{
				Name:      name,
				RelPath:   rel,
				FullPath:  path,
				SourceDir: dir,
				Title:     title,
				Content:   content,
				Bytes:     len(content),
				Truncated: truncated,
			}
			return nil
		})
	}

	if len(byRel) == 0 {
		return b
	}

	keys := make([]string, 0, len(byRel))
	for k := range byRel {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	h := sha256.New()
	for _, k := range keys {
		doc := byRel[k]
		if b.TotalBytes+doc.Bytes > MaxTotalBytes {
			rem := MaxTotalBytes - b.TotalBytes
			if rem <= 0 {
				b.Warnings = append(b.Warnings, fmt.Sprintf("%s dilewati (total batas %d KB tercapai)", doc.RelPath, MaxTotalBytes/1024))
				continue
			}
			doc.Content = strings.TrimSpace(doc.Content[:rem])
			doc.Bytes = len(doc.Content)
			doc.Truncated = true
			b.Warnings = append(b.Warnings, fmt.Sprintf("%s dipotong agar total <= %d KB", doc.RelPath, MaxTotalBytes/1024))
		}
		b.Docs = append(b.Docs, doc)
		b.TotalBytes += doc.Bytes
		_, _ = h.Write([]byte(doc.RelPath))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(doc.Content))
		_, _ = h.Write([]byte{0})
	}

	if len(b.Docs) > 0 {
		b.Hash = hex.EncodeToString(h.Sum(nil))
	}
	return b
}

// NormalizeMode maps empty or unknown mode values to ModeAll.
func NormalizeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ModeSelected:
		return ModeSelected
	case ModeOff:
		return ModeOff
	default:
		return ModeAll
	}
}

// FilterActive returns a Bundle containing only the active documents for mode and selected list,
// recomputing TotalBytes and Hash over the active subset.
func (b Bundle) FilterActive(mode string, selected []string) Bundle {
	norm := NormalizeMode(mode)
	if norm == ModeAll {
		return b
	}
	out := Bundle{
		Dirs:     append([]string(nil), b.Dirs...),
		Warnings: append([]string(nil), b.Warnings...),
	}
	if norm == ModeOff {
		return out
	}

	selSet := make(map[string]bool, len(selected))
	for _, s := range selected {
		if t := strings.TrimSpace(s); t != "" {
			selSet[t] = true
		}
	}
	if len(selSet) == 0 {
		return out
	}

	h := sha256.New()
	for _, d := range b.Docs {
		if !selSet[d.RelPath] && !selSet[d.Name] {
			continue
		}
		out.Docs = append(out.Docs, d)
		out.TotalBytes += d.Bytes
		_, _ = h.Write([]byte(d.RelPath))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(d.Content))
		_, _ = h.Write([]byte{0})
	}
	if len(out.Docs) > 0 {
		out.Hash = hex.EncodeToString(h.Sum(nil))
	}
	return out
}

// TargetDir returns the preferred directory for importing new .md knowledge files.
func TargetDir(cwd, explicitDir string) string {
	if t := strings.TrimSpace(explicitDir); t != "" {
		return canonicalDir(t)
	}
	if strings.TrimSpace(cwd) != "" {
		wsDir := filepath.Join(cwd, "all-md")
		if info, err := os.Stat(wsDir); err == nil && info.IsDir() {
			return canonicalDir(wsDir)
		}
	}
	if t := strings.TrimSpace(DefaultRepoDir); t != "" {
		if info, err := os.Stat(t); err == nil && info.IsDir() {
			return canonicalDir(t)
		}
	}
	if dirs := DiscoverDirs(cwd, explicitDir); len(dirs) > 0 {
		return dirs[len(dirs)-1]
	}
	if strings.TrimSpace(cwd) != "" {
		return canonicalDir(filepath.Join(cwd, "all-md"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "owl", "all-md")
	}
	return "all-md"
}

// ImportFile validates and copies an external .md file into targetDir.
func ImportFile(srcPath, cwd, targetDir string) (Doc, error) {
	cleaned := strings.TrimSpace(srcPath)
	cleaned = strings.Trim(cleaned, `"'`)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return Doc{}, errors.New("path file kosong")
	}
	if strings.HasPrefix(cleaned, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cleaned = filepath.Join(home, cleaned[2:])
		}
	} else if cleaned == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cleaned = home
		}
	}
	if !filepath.IsAbs(cleaned) && strings.TrimSpace(cwd) != "" {
		cleaned = filepath.Join(cwd, cleaned)
	}
	cleaned = filepath.Clean(cleaned)

	info, err := os.Stat(cleaned)
	if err != nil {
		return Doc{}, fmt.Errorf("file tidak ditemukan: %w", err)
	}
	if info.IsDir() {
		return Doc{}, errors.New("path adalah direktori, harus berupa file .md")
	}
	base := filepath.Base(cleaned)
	if !strings.EqualFold(filepath.Ext(base), ".md") {
		return Doc{}, errors.New("file harus berekstensi .md")
	}
	if strings.EqualFold(base, "README.md") {
		return Doc{}, errors.New("README.md dilewati oleh loader; gunakan nama file lain")
	}

	raw, err := os.ReadFile(cleaned)
	if err != nil {
		return Doc{}, fmt.Errorf("gagal baca file: %w", err)
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return Doc{}, errors.New("file biner tidak didukung")
	}
	if len(raw) > MaxFileBytes {
		return Doc{}, fmt.Errorf("ukuran file melebihi batas %d KB", MaxFileBytes/1024)
	}
	content := strings.TrimSpace(string(raw))
	if content == "" {
		return Doc{}, errors.New("isi file .md kosong")
	}

	if strings.TrimSpace(targetDir) == "" {
		targetDir = TargetDir(cwd, "")
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return Doc{}, fmt.Errorf("gagal buat folder target: %w", err)
	}

	canonSrc := canonicalDir(cleaned)
	dst := filepath.Join(targetDir, base)
	canonDst := canonicalDir(dst)
	if canonSrc == canonDst {
		return Doc{}, errors.New("file sudah berada di folder all-md")
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		return Doc{}, fmt.Errorf("gagal salin file ke all-md: %w", err)
	}

	return Doc{
		Name:      base,
		RelPath:   base,
		FullPath:  dst,
		SourceDir: targetDir,
		Title:     extractTitle(content, base),
		Content:   content,
		Bytes:     len(content),
	}, nil
}

// DeleteFile deletes a markdown knowledge file after verifying it resides inside doc.SourceDir.
func DeleteFile(doc Doc) error {
	if doc.SourceDir == EmbeddedSourceDir {
		return errors.New("aturan bawaan (embedded) tidak dapat dihapus; timpa lewat ~/.config/owl/all-md/")
	}
	if strings.TrimSpace(doc.FullPath) == "" || strings.TrimSpace(doc.SourceDir) == "" {
		return errors.New("metadata file tidak lengkap")
	}
	if !strings.EqualFold(filepath.Ext(doc.FullPath), ".md") {
		return errors.New("hanya file .md yang dapat dihapus")
	}
	canonDir := canonicalDir(doc.SourceDir)
	canonFile := canonicalDir(doc.FullPath)
	rel, err := filepath.Rel(canonDir, canonFile)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("path file berada di luar direktori all-md")
	}
	if err := os.Remove(canonFile); err != nil {
		return fmt.Errorf("gagal hapus file: %w", err)
	}
	return nil
}

// PromptBlock compiles all loaded documents into an XML-tagged guardrail/skill block.
// Returns "" if no documents are loaded.
func (b Bundle) PromptBlock() string {
	if len(b.Docs) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("<owl_knowledge_rules>\n")
	sb.WriteString("Ikuti semua aturan & skill berikut secara ketat selama seluruh sesi ini (berlaku untuk semua tindakan, jawaban, dan penggunaan tool). Jangan pernah melanggar aturan anti-halusinasi, kejujuran, atau konfirmasi sebelum eksekusi.\n")
	for _, d := range b.Docs {
		sb.WriteString("\n<skill name=\"")
		sb.WriteString(escapeAttr(d.RelPath))
		sb.WriteString("\" title=\"")
		sb.WriteString(escapeAttr(d.Title))
		sb.WriteString("\">\n")
		sb.WriteString(d.Content)
		sb.WriteString("\n</skill>\n")
	}
	sb.WriteString("</owl_knowledge_rules>")
	return sb.String()
}

func escapeAttr(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func extractTitle(content, filename string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			t := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if t != "" {
				return t
			}
		}
	}
	base := strings.TrimSuffix(filename, filepath.Ext(filename))
	return base
}
