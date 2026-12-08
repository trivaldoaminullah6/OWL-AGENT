package knowledge

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const EmbeddedSourceDir = "embedded"

//go:embed defaults/*.md
var embeddedDefaultsFS embed.FS

// DefaultRules returns the read-only embedded filesystem containing built-in all-md rules.
func DefaultRules() fs.FS {
	sub, err := fs.Sub(embeddedDefaultsFS, "defaults")
	if err != nil {
		return embeddedDefaultsFS
	}
	return sub
}

// DefaultRulesDir returns the default user-level directory (~/.config/owl/all-md).
func DefaultRulesDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "owl", "all-md")
	}
	return filepath.Join(".config", "owl", "all-md")
}

// InitDefaultRules writes embedded default .md rules into targetDir for user customization.
// Existing files are skipped unless force is true.
func InitDefaultRules(targetDir string, force bool) (created []string, skipped []string, err error) {
	if strings.TrimSpace(targetDir) == "" {
		targetDir = DefaultRulesDir()
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("gagal buat direktori %s: %w", targetDir, err)
	}

	root := DefaultRules()
	var files []string
	if werr := fs.WalkDir(root, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(d.Name()), ".md") || strings.EqualFold(d.Name(), "README.md") {
			return nil
		}
		files = append(files, p)
		return nil
	}); werr != nil {
		return nil, nil, fmt.Errorf("gagal baca embedded rules: %w", werr)
	}
	sort.Strings(files)

	for _, rel := range files {
		raw, rerr := fs.ReadFile(root, rel)
		if rerr != nil {
			return created, skipped, fmt.Errorf("gagal baca embedded %s: %w", rel, rerr)
		}
		dst := filepath.Join(targetDir, filepath.FromSlash(rel))
		if !force {
			if _, serr := os.Stat(dst); serr == nil {
				skipped = append(skipped, dst)
				continue
			}
		}
		if mkErr := os.MkdirAll(filepath.Dir(dst), 0o755); mkErr != nil {
			return created, skipped, fmt.Errorf("gagal buat folder %s: %w", filepath.Dir(dst), mkErr)
		}
		if werr := os.WriteFile(dst, raw, 0o644); werr != nil {
			return created, skipped, fmt.Errorf("gagal tulis %s: %w", dst, werr)
		}
		created = append(created, dst)
	}
	return created, skipped, nil
}

func loadEmbeddedInto(byRel map[string]Doc, warnings *[]string) {
	root := DefaultRules()
	_ = fs.WalkDir(root, ".", func(rel string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), ".md") || strings.EqualFold(name, "README.md") {
			return nil
		}
		raw, err := fs.ReadFile(root, rel)
		if err != nil {
			*warnings = append(*warnings, fmt.Sprintf("gagal baca embedded %s: %v", rel, err))
			return nil
		}
		truncated := false
		if len(raw) > MaxFileBytes {
			raw = raw[:MaxFileBytes]
			truncated = true
			*warnings = append(*warnings, fmt.Sprintf("%s dipotong ke %d KB (melebihi batas file)", rel, MaxFileBytes/1024))
		}
		content := strings.TrimSpace(string(raw))
		if content == "" {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		byRel[relSlash] = Doc{
			Name:      name,
			RelPath:   relSlash,
			FullPath:  "",
			SourceDir: EmbeddedSourceDir,
			Title:     extractTitle(content, name),
			Content:   content,
			Bytes:     len(content),
			Truncated: truncated,
		}
		return nil
	})
}

