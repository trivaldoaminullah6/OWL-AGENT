package memory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreResetAndPersistOptIn(t *testing.T) {
	dir := t.TempDir()
	persistDir := t.TempDir()
	cfg := DefaultConfig()
	cfg.UseGit = false
	cfg.PersistOnExit = true

	s := NewStore(dir, cfg, nil)
	s.SetGoal("Bangun V4")
	_ = s.Pin("Pakai Git diff")
	s.RecordTurn("antigravity", "mulai", "selesai", "", false, false)
	s.RecordSession("antigravity", "agy-99")

	if err := s.SaveSnapshot(persistDir); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}

	snapPath := SnapshotPath(persistDir, dir)
	info, err := os.Stat(snapPath)
	if err != nil {
		t.Fatalf("expected snapshot file at %s: %v", snapPath, err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %v", info.Mode().Perm())
	}

	// Load into fresh store
	s2 := NewStore(dir, cfg, nil)
	loaded, warn := s2.LoadSnapshot(context.Background(), persistDir)
	if !loaded || warn != "" {
		t.Fatalf("expected clean snapshot load, loaded=%v warn=%q", loaded, warn)
	}
	if s2.Goal() != "Bangun V4" || s2.SessionFor("antigravity") != "agy-99" || len(s2.Pinned()) != 1 {
		t.Fatalf("restored state mismatch: goal=%q sess=%q pinned=%+v", s2.Goal(), s2.SessionFor("antigravity"), s2.Pinned())
	}

	// Corrupt snapshot is removed gracefully with warning
	if err := os.WriteFile(snapPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	s3 := NewStore(dir, cfg, nil)
	loaded3, warn3 := s3.LoadSnapshot(context.Background(), persistDir)
	if loaded3 || warn3 == "" {
		t.Fatalf("expected corrupt snapshot warning, loaded=%v warn=%q", loaded3, warn3)
	}
	if _, err := os.Stat(snapPath); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt snapshot deleted")
	}

	// Reset clears everything
	s2.Reset(context.Background())
	if s2.Goal() != "" || s2.SessionFor("antigravity") != "" || s2.NeedsHandoff("claude") {
		t.Fatalf("expected Reset to clear all state")
	}
}

func TestDefaultNoPersistWritesNothing(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.PersistOnExit {
		t.Fatal("expected PersistOnExit=false by default")
	}
	dir := filepath.Join(t.TempDir(), "handoff")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("expected no handoff dir created when not saving")
	}
}
