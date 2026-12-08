package knowledge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFromDirsEmptyAndFilters(t *testing.T) {
	dir := t.TempDir()
	// Empty dir -> empty hash & prompt
	b := LoadFromDirs([]string{dir})
	if b.Hash != "" || b.PromptBlock() != "" || len(b.Docs) != 0 {
		t.Fatalf("expected empty bundle for empty dir, got %+v", b)
	}

	// Write README.md, hidden file, non-md file, and valid .md files out of order
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Readme\nignore"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".secret.md"), []byte("# Secret\nignore"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden", "x.md"), []byte("# Hidden"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "02-second.md"), []byte("# Second Rule\nSecond body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01-first.md"), []byte("# First Rule\nFirst body"), 0o644); err != nil {
		t.Fatal(err)
	}

	b = LoadFromDirs([]string{dir})
	if len(b.Docs) != 2 {
		t.Fatalf("expected 2 docs, got %d: %+v", len(b.Docs), b.Docs)
	}
	if b.Docs[0].RelPath != "01-first.md" || b.Docs[1].RelPath != "02-second.md" {
		t.Fatalf("unexpected doc ordering: %+v", b.Docs)
	}
	if b.Docs[0].Title != "First Rule" {
		t.Fatalf("expected extracted title 'First Rule', got %q", b.Docs[0].Title)
	}
	if b.Hash == "" {
		t.Fatal("expected non-empty hash")
	}
	pb := b.PromptBlock()
	if !strings.Contains(pb, "<owl_knowledge_rules>") || !strings.Contains(pb, `name="01-first.md"`) || !strings.Contains(pb, "Second body") {
		t.Fatalf("unexpected prompt block:\n%s", pb)
	}
}

func TestLoadFromDirsOverrideAndHashChange(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir1, "01-rule.md"), []byte("# Rule\nFrom dir1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir1, "02-only1.md"), []byte("# Only1\nOne"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "01-rule.md"), []byte("# Rule\nFrom dir2"), 0o644); err != nil {
		t.Fatal(err)
	}

	b1 := LoadFromDirs([]string{dir1, dir2})
	if len(b1.Docs) != 2 {
		t.Fatalf("expected 2 merged docs, got %d", len(b1.Docs))
	}
	if b1.Docs[0].Content != "# Rule\nFrom dir2" {
		t.Fatalf("expected dir2 to override dir1, got %q", b1.Docs[0].Content)
	}

	// Editing a file changes the hash
	if err := os.WriteFile(filepath.Join(dir2, "01-rule.md"), []byte("# Rule\nFrom dir2 edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	b2 := LoadFromDirs([]string{dir1, dir2})
	if b2.Hash == b1.Hash {
		t.Fatalf("expected hash to change after content edit")
	}

	// Adding a file changes the hash
	if err := os.WriteFile(filepath.Join(dir2, "03-extra.md"), []byte("# Extra\nAdded"), 0o644); err != nil {
		t.Fatal(err)
	}
	b3 := LoadFromDirs([]string{dir1, dir2})
	if b3.Hash == b2.Hash || len(b3.Docs) != 3 {
		t.Fatalf("expected hash to change and 3 docs after file add, got %d", len(b3.Docs))
	}
}

func TestLoadFromDirsTruncationWarning(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("a", MaxFileBytes+512)
	if err := os.WriteFile(filepath.Join(dir, "01-big.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}

	b := LoadFromDirs([]string{dir})
	if len(b.Docs) != 1 || !b.Docs[0].Truncated || len(b.Warnings) == 0 {
		t.Fatalf("expected truncated doc and warning, got docs=%+v warnings=%+v", b.Docs, b.Warnings)
	}
	if b.Docs[0].Bytes > MaxFileBytes {
		t.Fatalf("expected bytes <= %d, got %d", MaxFileBytes, b.Docs[0].Bytes)
	}
}

func TestDiscoverDirsDeduplication(t *testing.T) {
	ws := t.TempDir()
	allMd := filepath.Join(ws, "all-md")
	if err := os.MkdirAll(allMd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	dirs := DiscoverDirs(ws, allMd)
	count := 0
	for _, d := range dirs {
		if strings.HasSuffix(d, "/all-md") && strings.Contains(d, ws) {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected deduplicated workspace all-md once, got %d in %+v", count, dirs)
	}
}

func TestFilterActiveImportAndDelete(t *testing.T) {
	ws := t.TempDir()
	target := filepath.Join(ws, "all-md")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "01-a.md"), []byte("# Rule A\nBody A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "02-b.md"), []byte("# Rule B\nBody B"), 0o644); err != nil {
		t.Fatal(err)
	}

	all := LoadFromDirs([]string{target})
	if len(all.Docs) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(all.Docs))
	}

	off := all.FilterActive(ModeOff, nil)
	if len(off.Docs) != 0 || off.Hash != "" || off.PromptBlock() != "" {
		t.Fatalf("expected empty active bundle for ModeOff, got %+v", off)
	}

	sel := all.FilterActive(ModeSelected, []string{"02-b.md"})
	if len(sel.Docs) != 1 || sel.Docs[0].RelPath != "02-b.md" || sel.Hash == "" || sel.Hash == all.Hash {
		t.Fatalf("unexpected ModeSelected bundle: %+v", sel)
	}

	// Import external .md with surrounding quotes
	extDir := t.TempDir()
	extFile := filepath.Join(extDir, "03-custom.md")
	if err := os.WriteFile(extFile, []byte("# Custom Skill\nFollow this."), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := ImportFile(`"`+extFile+`"`, ws, target)
	if err != nil {
		t.Fatalf("ImportFile failed: %v", err)
	}
	if doc.RelPath != "03-custom.md" || doc.Title != "Custom Skill" {
		t.Fatalf("unexpected imported doc: %+v", doc)
	}
	if _, err := ImportFile(filepath.Join(target, "03-custom.md"), ws, target); err == nil {
		t.Fatal("expected error importing file already inside targetDir")
	}

	// Delete traversal guard
	if err := DeleteFile(Doc{FullPath: extFile, SourceDir: target}); err == nil {
		t.Fatal("expected DeleteFile to block file outside SourceDir")
	}
	if err := DeleteFile(doc); err != nil {
		t.Fatalf("DeleteFile failed: %v", err)
	}
	if _, err := os.Stat(doc.FullPath); !os.IsNotExist(err) {
		t.Fatalf("expected deleted file to be removed")
	}
}

func TestLoadFromDirsSignatureCache(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "01-cache.md")
	if err := os.WriteFile(p, []byte("# Cache Rule\nV1 body"), 0o644); err != nil {
		t.Fatal(err)
	}

	b1 := LoadFromDirs([]string{dir})
	b2 := LoadFromDirs([]string{dir}) // cache hit
	if b1.Hash == "" || b2.Hash != b1.Hash || len(b2.Docs) != 1 {
		t.Fatalf("expected matching cached bundle, got b1=%q b2=%q", b1.Hash, b2.Hash)
	}

	// Mutating returned bundle slice must not corrupt cache
	b2.Docs[0].Title = "mutated"
	b3 := LoadFromDirs([]string{dir})
	if b3.Docs[0].Title != "Cache Rule" {
		t.Fatalf("expected isolated cloned cached bundle, got %q", b3.Docs[0].Title)
	}

	// Changing file content/size invalidates cache
	if err := os.WriteFile(p, []byte("# Cache Rule\nV2 updated body with extra bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	b4 := LoadFromDirs([]string{dir})
	if b4.Hash == b1.Hash || !strings.Contains(b4.Docs[0].Content, "V2 updated") {
		t.Fatalf("expected cache invalidation on edit, got hash=%q content=%q", b4.Hash, b4.Docs[0].Content)
	}
}

func TestEmbeddedDefaultsOverrideAndInit(t *testing.T) {
	origRepoDir := DefaultRepoDir
	DefaultRepoDir = ""
	t.Cleanup(func() { DefaultRepoDir = origRepoDir })

	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyWS := t.TempDir()

	// 1. Without any local all-md directories, embedded defaults still load.
	b := LoadWithOptions(LoadOptions{CWD: emptyWS})
	if len(b.Docs) == 0 {
		t.Fatal("expected embedded default rules to load without disk dirs")
	}
	if b.Docs[0].RelPath != "01-anti-halusinasi.md" || b.Docs[0].SourceDir != EmbeddedSourceDir {
		t.Fatalf("unexpected embedded doc: %+v", b.Docs[0])
	}
	if err := DeleteFile(b.Docs[0]); err == nil {
		t.Fatal("expected DeleteFile to reject embedded doc")
	}

	// 2. NoDefaultRules disables embedded layer.
	bNoDef := LoadWithOptions(LoadOptions{CWD: emptyWS, NoDefaultRules: true})
	if len(bNoDef.Docs) != 0 {
		t.Fatalf("expected 0 docs with NoDefaultRules=true, got %+v", bNoDef.Docs)
	}

	// 3. ~/.config/owl/all-md overrides embedded, and <cwd>/all-md overrides ~/.config/owl/all-md.
	userDir := filepath.Join(home, ".config", "owl", "all-md")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "01-anti-halusinasi.md"), []byte("# User Override\nCustom user body"), 0o644); err != nil {
		t.Fatal(err)
	}
	bUser := LoadWithOptions(LoadOptions{CWD: emptyWS})
	if len(bUser.Docs) != 1 || !strings.Contains(bUser.Docs[0].Content, "Custom user body") {
		t.Fatalf("expected user config dir to override embedded, got %+v", bUser.Docs)
	}

	wsDir := filepath.Join(emptyWS, "all-md")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "01-anti-halusinasi.md"), []byte("# WS Override\nWorkspace body"), 0o644); err != nil {
		t.Fatal(err)
	}
	bWS := LoadWithOptions(LoadOptions{CWD: emptyWS})
	if len(bWS.Docs) != 1 || !strings.Contains(bWS.Docs[0].Content, "Workspace body") {
		t.Fatalf("expected workspace all-md to override user config dir, got %+v", bWS.Docs)
	}

	// 4. InitDefaultRules respects existing files unless force=true.
	initDir := t.TempDir()
	customPath := filepath.Join(initDir, "01-anti-halusinasi.md")
	if err := os.WriteFile(customPath, []byte("# Keep Me"), 0o644); err != nil {
		t.Fatal(err)
	}
	created, skipped, err := InitDefaultRules(initDir, false)
	if err != nil {
		t.Fatalf("InitDefaultRules(force=false) error: %v", err)
	}
	if len(created) != 0 || len(skipped) != 1 {
		t.Fatalf("expected 0 created and 1 skipped, got created=%v skipped=%v", created, skipped)
	}
	raw, _ := os.ReadFile(customPath)
	if string(raw) != "# Keep Me" {
		t.Fatalf("expected existing file preserved without --force, got %q", string(raw))
	}

	created, skipped, err = InitDefaultRules(initDir, true)
	if err != nil {
		t.Fatalf("InitDefaultRules(force=true) error: %v", err)
	}
	if len(created) != 1 || len(skipped) != 0 {
		t.Fatalf("expected 1 created and 0 skipped with force=true, got created=%v skipped=%v", created, skipped)
	}
	raw, _ = os.ReadFile(customPath)
	if !strings.Contains(string(raw), "Panduan Penalaran") {
		t.Fatalf("expected overwritten embedded content with force=true, got %q", string(raw))
	}
}
