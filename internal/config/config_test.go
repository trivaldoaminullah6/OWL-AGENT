package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSaveAndResolveAgyPath(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if cfg.Theme != "dark" || cfg.General.Theme != "dark" {
		t.Fatalf("default theme = (%q, %q), want dark", cfg.Theme, cfg.General.Theme)
	}

	fakeFlag := filepath.Join(dir, "agy-flag")
	fakeEnv := filepath.Join(dir, "agy-env")
	fakeCfg := filepath.Join(dir, "agy-cfg")
	fakeClaude := filepath.Join(dir, "claude-cfg")
	for _, p := range []string{fakeFlag, fakeEnv, fakeCfg, fakeClaude} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfg.AgyPath = fakeCfg
	cfg.Theme = "nord"
	cfg.General.Tool = "agy"
	cfg.General.RulesDir = filepath.Join(dir, "custom-all-md")
	cfg.General.AllMDMode = "selected"
	cfg.General.AllMDSelected = []string{"01-anti-halusinasi.md", "03-kejujuran-dan-ketidakpastian.md"}
	cfg.Claude.Bin = fakeClaude
	if err := Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load saved: %v", err)
	}
	if loaded.AgyPath != fakeCfg || loaded.Antigravity.Bin != fakeCfg || loaded.Theme != "nord" || loaded.General.Tool != "antigravity" || loaded.General.RulesDir != cfg.General.RulesDir {
		t.Fatalf("loaded mismatch: %+v", loaded)
	}
	if loaded.General.AllMDMode != "selected" || len(loaded.General.AllMDSelected) != 2 || loaded.General.AllMDSelected[1] != "03-kejujuran-dan-ketidakpastian.md" {
		t.Fatalf("all-md config mismatch: %+v", loaded.General)
	}

	// Config priority
	t.Setenv("OWL_AGY_PATH", "")
	got, err := ResolveAgyPath("", loaded)
	if err != nil || got != fakeCfg {
		t.Fatalf("ResolveAgyPath config = %q, %v", got, err)
	}

	// Env overrides config
	t.Setenv("OWL_AGY_PATH", fakeEnv)
	got, err = ResolveAgyPath("", loaded)
	if err != nil || got != fakeEnv {
		t.Fatalf("ResolveAgyPath env = %q, %v", got, err)
	}

	// Flag overrides env and config
	got, err = ResolveAgyPath(fakeFlag, loaded)
	if err != nil || got != fakeFlag {
		t.Fatalf("ResolveAgyPath flag = %q, %v", got, err)
	}

	// ResolveClaudePath & ResolveTool
	t.Setenv("OWL_CLAUDE_PATH", "")
	cgot, err := ResolveClaudePath("", loaded)
	if err != nil || cgot != fakeClaude {
		t.Fatalf("ResolveClaudePath = %q, %v", cgot, err)
	}
	t.Setenv("OWL_TOOL", "claude")
	if tool := ResolveTool("", loaded); tool != "claude" {
		t.Fatalf("ResolveTool env = %q, want claude", tool)
	}
	if tool := ResolveTool("agy", loaded); tool != "antigravity" {
		t.Fatalf("ResolveTool flag = %q, want antigravity", tool)
	}

	// ResolveRulesDir
	t.Setenv("OWL_RULES_DIR", "")
	if rd := ResolveRulesDir("", loaded); rd != loaded.General.RulesDir {
		t.Fatalf("ResolveRulesDir config = %q, want %q", rd, loaded.General.RulesDir)
	}
	t.Setenv("OWL_RULES_DIR", "/env/rules")
	if rd := ResolveRulesDir("", loaded); rd != "/env/rules" {
		t.Fatalf("ResolveRulesDir env = %q, want /env/rules", rd)
	}
	if rd := ResolveRulesDir("/flag/rules", loaded); rd != "/flag/rules" {
		t.Fatalf("ResolveRulesDir flag = %q, want /flag/rules", rd)
	}

	// EffectiveMemoryConfig defaults and overrides
	defMem := (Config{}).EffectiveMemoryConfig()
	if !defMem.Enabled || defMem.MaxHandoffBytes != 8192 || !defMem.PreserveChatViewOnSwitch || !defMem.UseGit || !defMem.ResumeNative || defMem.PersistOnExit || defMem.PersistTTLDays != 7 {
		t.Fatalf("unexpected default EffectiveMemoryConfig: %+v", defMem)
	}
	f := false
	loaded.Memory = MemoryConfig{
		Enabled:         &f,
		MaxHandoffBytes: 4096,
		PersistOnExit:   true,
	}
	if err := Save(cfgPath, loaded); err != nil {
		t.Fatalf("Save with Memory: %v", err)
	}
	reloaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load with Memory: %v", err)
	}
	eff := reloaded.EffectiveMemoryConfig()
	if eff.Enabled || eff.MaxHandoffBytes != 4096 || !eff.PersistOnExit || !eff.PreserveChatViewOnSwitch {
		t.Fatalf("unexpected reloaded EffectiveMemoryConfig: %+v", eff)
	}
}

func TestLegacyFlatConfigMigrationAndBackup(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	legacyTOML := "agy_path = \"/usr/local/bin/agy\"\ntheme = \"nord\"\n"
	if err := os.WriteFile(cfgPath, []byte(legacyTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if loaded.Antigravity.Bin != "/usr/local/bin/agy" || loaded.General.Theme != "nord" {
		t.Fatalf("legacy mapping failed: %+v", loaded)
	}
	// Load alone must NOT overwrite or backup the file.
	if _, err := os.Stat(cfgPath + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("Load should not create backup file")
	}

	// Saving writes v3 sections and backs up legacy file.
	loaded.General.Tool = "antigravity"
	if err := Save(cfgPath, loaded); err != nil {
		t.Fatalf("Save v3: %v", err)
	}
	bak, err := os.ReadFile(cfgPath + ".bak")
	if err != nil || string(bak) != legacyTOML {
		t.Fatalf("expected backup of legacy config, got %q err=%v", string(bak), err)
	}
	updated, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), "[general]") || !strings.Contains(string(updated), "[antigravity]") {
		t.Fatalf("expected v3 sections in saved config:\n%s", string(updated))
	}
}
