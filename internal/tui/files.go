package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"owl-agent/internal/backend"
)

const (
	maxIndexedFiles   = 2500
	maxEmbeddedBytes  = 256 * 1024
)

var skippedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	".cache":       true,
	"bin":          true,
	"dist":         true,
	"target":       true,
}

// FileEntry describes a workspace file or directory for @ tagging.
type FileEntry struct {
	RelPath string
	IsDir   bool
	lowRel  string
	lowBase string
}

// FileIndex indexes workspace files rooted at cwd.
type FileIndex struct {
	Root    string
	Entries []FileEntry
	BuiltAt time.Time
}

// NewFileIndex walks root and collects up to maxIndexedFiles entries.
func NewFileIndex(root string) *FileIndex {
	idx := &FileIndex{Root: root, BuiltAt: time.Now()}
	if root == "" {
		return idx
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if skippedDirs[name] {
				return filepath.SkipDir
			}
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			rel += "/"
		}
		lowRel := strings.ToLower(rel)
		lowBase := strings.ToLower(filepath.Base(strings.TrimSuffix(rel, "/")))
		idx.Entries = append(idx.Entries, FileEntry{
			RelPath: rel,
			IsDir:   d.IsDir(),
			lowRel:  lowRel,
			lowBase: lowBase,
		})
		if len(idx.Entries) >= maxIndexedFiles {
			return fs.SkipAll
		}
		return nil
	})
	sort.Slice(idx.Entries, func(i, j int) bool {
		return idx.Entries[i].RelPath < idx.Entries[j].RelPath
	})
	return idx
}

// Suggest returns ranked file/directory matches for query.
func (idx *FileIndex) Suggest(query string, limit int) []FileEntry {
	if idx == nil || len(idx.Entries) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = 8
	}
	q := strings.ToLower(strings.TrimSpace(query))

	type scored struct {
		entry FileEntry
		score int
	}
	var out []scored
	for _, e := range idx.Entries {
		low := e.lowRel
		if low == "" {
			low = strings.ToLower(e.RelPath)
		}
		base := e.lowBase
		if base == "" {
			base = strings.ToLower(filepath.Base(strings.TrimSuffix(e.RelPath, "/")))
		}
		if q == "" {
			out = append(out, scored{entry: e, score: 3})
			continue
		}
		switch {
		case strings.HasPrefix(low, q):
			out = append(out, scored{entry: e, score: 0})
		case strings.HasPrefix(base, q):
			out = append(out, scored{entry: e, score: 1})
		case strings.Contains(low, q):
			out = append(out, scored{entry: e, score: 2})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score < out[j].score
		}
		if out[i].entry.IsDir != out[j].entry.IsDir {
			return !out[i].entry.IsDir
		}
		return out[i].entry.RelPath < out[j].entry.RelPath
	})

	if len(out) > limit {
		out = out[:limit]
	}
	res := make([]FileEntry, len(out))
	for i := range out {
		res[i] = out[i].entry
	}
	return res
}

// ActiveAtToken checks if val ends with an active @query token (not an email address).
func ActiveAtToken(val string) (startIdx int, query string, ok bool) {
	if val == "" {
		return 0, "", false
	}
	lastAt := strings.LastIndexByte(val, '@')
	if lastAt < 0 {
		return 0, "", false
	}
	if lastAt > 0 {
		prev := rune(val[lastAt-1])
		if !unicode.IsSpace(prev) && prev != '(' && prev != '[' {
			return 0, "", false
		}
	}
	after := val[lastAt+1:]
	if strings.ContainsAny(after, " \t\n\r") {
		return 0, "", false
	}
	return lastAt, after, true
}

// ExtractPromptInput resolves @file/@dir tags in text and appends any attached
// images into a backend.Input payload.
func ExtractPromptInput(cwd, text string, attached []AttachedImage) (backend.Input, []string, error) {
	promptText := strings.TrimSpace(text)
	if promptText == "" && len(attached) > 0 {
		promptText = "Analyze the attached image."
	}

	input := backend.Input{Text: promptText}
	tokens := findAtTokens(text)
	seenPaths := make(map[string]bool)
	var labels []string

	for _, tok := range tokens {
		abs := tok
		if !filepath.IsAbs(abs) && cwd != "" {
			abs = filepath.Join(cwd, tok)
		}
		abs = filepath.Clean(abs)
		info, err := os.Stat(abs)
		if err != nil || seenPaths[abs] {
			continue
		}
		seenPaths[abs] = true

		if info.IsDir() {
			listing, lerr := formatDirListing(abs, 100)
			if lerr != nil {
				continue
			}
			input.Files = append(input.Files, backend.FileAttachment{
				Label:    tok,
				URI:      "file://" + abs,
				MimeType: "text/plain",
				Text:     listing,
			})
			labels = append(labels, tok)
			continue
		}

		if mime := imageMimeByExt(abs); mime != "" {
			if info.Size() <= maxImageBytes {
				if raw, rerr := os.ReadFile(abs); rerr == nil && len(raw) > 0 {
					input.Images = append(input.Images, backend.ImageAttachment{
						Label:      tok,
						MimeType:   mime,
						Base64Data: base64.StdEncoding.EncodeToString(raw),
					})
					labels = append(labels, tok)
				}
			}
			continue
		}

		raw, rerr := os.ReadFile(abs)
		if rerr != nil {
			continue
		}
		if len(raw) > maxEmbeddedBytes {
			raw = raw[:maxEmbeddedBytes]
		}
		if bytes.IndexByte(raw, 0) >= 0 {
			continue
		}
		input.Files = append(input.Files, backend.FileAttachment{
			Label:    tok,
			URI:      "file://" + abs,
			MimeType: "text/plain",
			Text:     string(raw),
		})
		labels = append(labels, tok)
	}

	for _, img := range attached {
		b64 := img.Base64Data
		if len(img.RawData) > 0 {
			b64 = base64.StdEncoding.EncodeToString(img.RawData)
		}
		input.Images = append(input.Images, backend.ImageAttachment{
			Label:      img.Label,
			MimeType:   img.MimeType,
			Base64Data: b64,
		})
		labels = append(labels, img.Label)
	}

	return input, labels, nil
}

func findAtTokens(text string) []string {
	var out []string
	i := 0
	for i < len(text) {
		if text[i] == '@' {
			validStart := i == 0 || unicode.IsSpace(rune(text[i-1])) || text[i-1] == '(' || text[i-1] == '['
			if validStart {
				j := i + 1
				for j < len(text) && !unicode.IsSpace(rune(text[j])) && text[j] != ')' && text[j] != ']' && text[j] != ',' {
					j++
				}
				if j > i+1 {
					out = append(out, text[i+1:j])
				}
				i = j
				continue
			}
		}
		i++
	}
	return out
}

func formatDirListing(dir string, limit int) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Directory %s:\n", dir)
	count := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		b.WriteString("- " + name + "\n")
		count++
		if count >= limit {
			b.WriteString("... (truncated)\n")
			break
		}
	}
	return b.String(), nil
}
