package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"owl-agent/internal/memory"
)

// GeneralConfig stores top-level TUI and active-tool preferences.
type GeneralConfig struct {
	Tool          string   `toml:"tool"`
	Theme         string   `toml:"theme"`
	RulesDir      string   `toml:"rules_dir,omitempty"`
	AllMDMode     string   `toml:"all_md_mode,omitempty"`
	AllMDSelected []string `toml:"all_md_selected,omitempty"`
}

// ClaudeConfig stores settings for the Claude CLI backend.
type ClaudeConfig struct {
	Bin  string `toml:"bin"`
	Path string `toml:"path"`
}

// AntigravityConfig stores settings for the Antigravity CLI backend.
type AntigravityConfig struct {
	Bin string `toml:"bin"`
}

// MemoryConfig stores V4 cross-tool switch memory settings under [memory].
type MemoryConfig struct {
	Enabled                  *bool `toml:"enabled,omitempty"`
	MaxHandoffBytes          int   `toml:"max_handoff_bytes,omitempty"`
	PreserveChatViewOnSwitch *bool `toml:"preserve_chat_view_on_switch,omitempty"`
	UseGit                   *bool `toml:"use_git,omitempty"`
	ResumeNative             *bool `toml:"resume_native,omitempty"`
	PersistOnExit            bool  `toml:"persist_on_exit,omitempty"`
	PersistTTLDays           int   `toml:"persist_ttl_days,omitempty"`
}

// Config holds user preferences stored in ~/.config/owl/config.toml.
type Config struct {
	General     GeneralConfig     `toml:"general"`
	Claude      ClaudeConfig      `toml:"claude"`
	Antigravity AntigravityConfig `toml:"antigravity"`
	Memory      MemoryConfig      `toml:"memory"`

	// Convenience mirrors synchronized with General.Theme and Antigravity.Bin.
	Theme   string `toml:"-"`
	AgyPath string `toml:"-"`

	loadedTheme   string
	loadedAgyPath string
}

type rawDiskConfig struct {
	General     GeneralConfig     `toml:"general"`
	Claude      ClaudeConfig      `toml:"claude"`
	Antigravity AntigravityConfig `toml:"antigravity"`
	Memory      MemoryConfig      `toml:"memory"`
	// Legacy v1/v2 flat keys
	LegacyAgyPath string `toml:"agy_path"`
	LegacyTheme   string `toml:"theme"`
}

// NormalizeToolID maps CLI tool aliases ("agy" -> "antigravity") to canonical IDs.
func NormalizeToolID(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "agy", "antigravity", "antigravity-cli":
		return "antigravity"
	case "claude", "claude-cli":
		return "claude"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// DefaultPath returns ~/.config/owl/config.toml.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".config", "owl", "config.toml"), nil
}

func defaultConfig() Config {
	cfg := Config{
		General: GeneralConfig{Theme: "dark"},
		Claude:  ClaudeConfig{Path: "stream-json"},
		Theme:   "dark",
	}
	cfg.loadedTheme = "dark"
	return cfg
}

// Load reads config from path, migrating legacy flat keys in memory without overwriting the file.
func Load(path string) (Config, error) {
	cfg := defaultConfig()
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return cfg, err
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}

	var raw rawDiskConfig
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}

	cfg.General = raw.General
	cfg.Claude = raw.Claude
	cfg.Antigravity = raw.Antigravity
	cfg.Memory = raw.Memory

	if cfg.General.Theme == "" && raw.LegacyTheme != "" {
		cfg.General.Theme = raw.LegacyTheme
	}
	if cfg.General.Theme == "" {
		cfg.General.Theme = "dark"
	}
	if cfg.Antigravity.Bin == "" && raw.LegacyAgyPath != "" {
		cfg.Antigravity.Bin = raw.LegacyAgyPath
	}
	if cfg.Claude.Path == "" {
		cfg.Claude.Path = "stream-json"
	}
	cfg.General.Tool = NormalizeToolID(cfg.General.Tool)

	cfg.Theme = cfg.General.Theme
	cfg.AgyPath = cfg.Antigravity.Bin
	cfg.loadedTheme = cfg.Theme
	cfg.loadedAgyPath = cfg.AgyPath
	return cfg, nil
}

// Save writes cfg in v3 TOML format to path. If path contains a legacy flat config,
// a .bak copy is created before rewriting.
func Save(path string, cfg Config) error {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return err
		}
	}
	cfg = syncMirrors(cfg)

	if existing, err := os.ReadFile(path); err == nil && isLegacyFlatTOML(existing) {
		bakPath := path + ".bak"
		if _, berr := os.Stat(bakPath); errors.Is(berr, os.ErrNotExist) {
			if werr := os.WriteFile(bakPath, existing, 0o600); werr != nil {
				return fmt.Errorf("backup legacy config %s: %w", bakPath, werr)
			}
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open config %s: %w", path, err)
	}
	defer f.Close()

	disk := struct {
		General     GeneralConfig     `toml:"general"`
		Claude      ClaudeConfig      `toml:"claude"`
		Antigravity AntigravityConfig `toml:"antigravity"`
		Memory      MemoryConfig      `toml:"memory,omitempty"`
	}{
		General:     cfg.General,
		Claude:      cfg.Claude,
		Antigravity: cfg.Antigravity,
		Memory:      cfg.Memory,
	}
	if err := toml.NewEncoder(f).Encode(disk); err != nil {
		return fmt.Errorf("encode config %s: %w", path, err)
	}
	return nil
}

func syncMirrors(cfg Config) Config {
	if cfg.Theme != "" && cfg.Theme != cfg.loadedTheme {
		cfg.General.Theme = cfg.Theme
	} else if cfg.General.Theme != "" {
		cfg.Theme = cfg.General.Theme
	} else {
		cfg.General.Theme = "dark"
		cfg.Theme = "dark"
	}

	if cfg.AgyPath != "" && cfg.AgyPath != cfg.loadedAgyPath {
		cfg.Antigravity.Bin = cfg.AgyPath
	} else {
		cfg.AgyPath = cfg.Antigravity.Bin
	}

	cfg.General.Tool = NormalizeToolID(cfg.General.Tool)
	if cfg.Claude.Path == "" {
		cfg.Claude.Path = "stream-json"
	}
	return cfg
}

func isLegacyFlatTOML(data []byte) bool {
	var raw rawDiskConfig
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return false
	}
	hasLegacy := raw.LegacyAgyPath != "" || raw.LegacyTheme != ""
	s := string(data)
	hasSections := strings.Contains(s, "[general]") || strings.Contains(s, "[antigravity]") || strings.Contains(s, "[claude]")
	return hasLegacy && !hasSections
}

// ResolveTool resolves preferred backend ID in priority order:
// flagVal > OWL_TOOL > cfg.General.Tool.
func ResolveTool(flagVal string, cfg Config) string {
	for _, v := range []string{flagVal, os.Getenv("OWL_TOOL"), cfg.General.Tool} {
		if norm := NormalizeToolID(v); norm != "" {
			return norm
		}
	}
	return ""
}

// ResolveRulesDir resolves custom all-md directory in priority order:
// flagVal > OWL_RULES_DIR > cfg.General.RulesDir.
func ResolveRulesDir(flagVal string, cfg Config) string {
	for _, v := range []string{flagVal, os.Getenv("OWL_RULES_DIR"), cfg.General.RulesDir} {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// ResolveAgyPath resolves the agy binary in priority order:
// flagVal > OWL_AGY_PATH > cfg.Antigravity.Bin > PATH lookup.
func ResolveAgyPath(flagVal string, cfg Config) (string, error) {
	return resolveBinary("agy", []binCandidate{
		{"--agy-path", flagVal},
		{"OWL_AGY_PATH", os.Getenv("OWL_AGY_PATH")},
		{"config.antigravity.bin", firstNonEmpty(cfg.Antigravity.Bin, cfg.AgyPath)},
	})
}

// ResolveClaudePath resolves the claude binary in priority order:
// flagVal > OWL_CLAUDE_PATH > cfg.Claude.Bin > PATH lookup.
func ResolveClaudePath(flagVal string, cfg Config) (string, error) {
	return resolveBinary("claude", []binCandidate{
		{"--claude-path", flagVal},
		{"OWL_CLAUDE_PATH", os.Getenv("OWL_CLAUDE_PATH")},
		{"config.claude.bin", cfg.Claude.Bin},
	})
}

type binCandidate struct {
	src string
	val string
}

func resolveBinary(defaultName string, candidates []binCandidate) (string, error) {
	for _, c := range candidates {
		if c.val == "" {
			continue
		}
		info, err := os.Stat(c.val)
		if err != nil || info.IsDir() {
			return "", fmt.Errorf("%s binary from %s not usable (%s): %v", defaultName, c.src, c.val, err)
		}
		if info.Mode()&0o111 == 0 {
			return "", fmt.Errorf("%s binary from %s is not executable: %s", defaultName, c.src, c.val)
		}
		return c.val, nil
	}
	p, err := exec.LookPath(defaultName)
	if err != nil {
		return "", fmt.Errorf("%s binary not found in PATH: %w", defaultName, err)
	}
	return p, nil
}

// EffectiveMemoryConfig merges configured [memory] overrides with V4 defaults.
func (c Config) EffectiveMemoryConfig() memory.Config {
	out := memory.DefaultConfig()
	if c.Memory.Enabled != nil {
		out.Enabled = *c.Memory.Enabled
	}
	if c.Memory.MaxHandoffBytes > 0 {
		out.MaxHandoffBytes = c.Memory.MaxHandoffBytes
	}
	if c.Memory.PreserveChatViewOnSwitch != nil {
		out.PreserveChatViewOnSwitch = *c.Memory.PreserveChatViewOnSwitch
	}
	if c.Memory.UseGit != nil {
		out.UseGit = *c.Memory.UseGit
	}
	if c.Memory.ResumeNative != nil {
		out.ResumeNative = *c.Memory.ResumeNative
	}
	out.PersistOnExit = c.Memory.PersistOnExit
	if c.Memory.PersistTTLDays > 0 {
		out.PersistTTLDays = c.Memory.PersistTTLDays
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
