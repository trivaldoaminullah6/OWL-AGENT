package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxPersistFiles = 20

type persistedSnapshot struct {
	Version   int                       `json:"version"`
	CWD       string                    `json:"cwd"`
	SavedAt   time.Time                 `json:"saved_at"`
	Goal      string                    `json:"goal,omitempty"`
	Pinned    []string                  `json:"pinned,omitempty"`
	Plan      []PlanItem                `json:"plan,omitempty"`
	Turns     []TurnDigest              `json:"turns,omitempty"`
	Reads     []string                  `json:"reads,omitempty"`
	Commands  []CommandDigest           `json:"commands,omitempty"`
	SeenUpTo  map[string]int            `json:"seen_up_to,omitempty"`
	WSMark    map[string]*WorkspaceMark `json:"ws_mark,omitempty"`
	Sessions  map[string]string         `json:"sessions,omitempty"`
	Resumed   map[string]bool           `json:"resumed,omitempty"`
	BaseMark  *WorkspaceMark            `json:"base_mark,omitempty"`
	NextIdx   int                       `json:"next_idx"`
}

// DefaultPersistDir returns ~/.local/state/owl/handoff.
func DefaultPersistDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".local", "state", "owl", "handoff"), nil
}

// SnapshotPath returns <dir>/<sha256(canonCWD)[:16]>.json.
func SnapshotPath(dir, cwd string) string {
	canon := cwd
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		canon = resolved
	} else if abs, err := filepath.Abs(cwd); err == nil {
		canon = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(canon)))
	return filepath.Join(dir, hex.EncodeToString(sum[:])[:16]+".json")
}

// SaveSnapshot atomically writes the redacted memory state as 0600 JSON and prunes stale files.
func (s *Store) SaveSnapshot(dir string) error {
	if dir == "" {
		var err error
		dir, err = DefaultPersistDir()
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create handoff dir: %w", err)
	}

	s.mu.RLock()
	snap := persistedSnapshot{
		Version:  1,
		CWD:      s.cwd,
		SavedAt:  time.Now(),
		Goal:     s.goal,
		Pinned:   append([]string(nil), s.pinned...),
		Plan:     append([]PlanItem(nil), s.plan...),
		Turns:    append([]TurnDigest(nil), s.turns...),
		Reads:    append([]string(nil), s.reads...),
		Commands: append([]CommandDigest(nil), s.commands...),
		SeenUpTo: copyIntMap(s.seenUpTo),
		WSMark:   copyMarkMap(s.wsMark),
		Sessions: copyStrMap(s.sessions),
		Resumed:  copyBoolMap(s.resumed),
		BaseMark: s.baseMark,
		NextIdx:  s.nextIdx,
	}
	ttl := s.cfg.PersistTTLDays
	s.mu.RUnlock()

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}

	target := SnapshotPath(dir, s.cwd)
	tmp, err := os.CreateTemp(dir, "handoff-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	PruneSnapshots(dir, ttl, maxPersistFiles)
	return nil
}

// LoadSnapshot restores a previously persisted snapshot for s.cwd if valid and within TTL.
// Corrupt or expired files are removed with a light warning instead of failing.
func (s *Store) LoadSnapshot(ctx context.Context, dir string) (loaded bool, warning string) {
	if dir == "" {
		var err error
		dir, err = DefaultPersistDir()
		if err != nil {
			return false, ""
		}
	}
	target := SnapshotPath(dir, s.cwd)
	data, err := os.ReadFile(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, ""
		}
		return false, fmt.Sprintf("gagal baca snapshot memori: %v", err)
	}

	var snap persistedSnapshot
	if err := json.Unmarshal(data, &snap); err != nil || snap.Version != 1 {
		_ = os.Remove(target)
		return false, "snapshot memori rusak dan telah dihapus; mulai dengan memori kosong"
	}

	ttlDays := s.cfg.PersistTTLDays
	if ttlDays <= 0 {
		ttlDays = 7
	}
	if !snap.SavedAt.IsZero() && time.Since(snap.SavedAt) > time.Duration(ttlDays)*24*time.Hour {
		_ = os.Remove(target)
		return false, ""
	}

	if snap.BaseMark != nil && !s.ws.ValidateMark(ctx, snap.BaseMark) {
		fresh, merr := s.ws.Mark(ctx)
		if merr == nil {
			snap.BaseMark = fresh
		}
	}
	for k, mk := range snap.WSMark {
		if mk != nil && !s.ws.ValidateMark(ctx, mk) {
			delete(snap.WSMark, k)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if snap.BaseMark != nil {
		s.baseMark = snap.BaseMark
	}
	s.goal = snap.Goal
	s.pinned = snap.Pinned
	s.plan = snap.Plan
	s.turns = snap.Turns
	s.reads = snap.Reads
	s.commands = snap.Commands
	if snap.SeenUpTo != nil {
		s.seenUpTo = snap.SeenUpTo
	}
	if snap.WSMark != nil {
		s.wsMark = snap.WSMark
	}
	if snap.Sessions != nil {
		s.sessions = snap.Sessions
	}
	if snap.Resumed != nil {
		s.resumed = snap.Resumed
	}
	s.nextIdx = snap.NextIdx
	return true, ""
}

// PruneSnapshots removes expired snapshots and enforces maxFiles most recent files.
func PruneSnapshots(dir string, ttlDays, maxFiles int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type fileEntry struct {
		path string
		mod  time.Time
	}
	var valid []fileEntry
	cutoff := time.Now().Add(-time.Duration(ttlDays) * 24 * time.Hour)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if ttlDays > 0 && info.ModTime().Before(cutoff) {
			_ = os.Remove(p)
			continue
		}
		valid = append(valid, fileEntry{path: p, mod: info.ModTime()})
	}
	if maxFiles > 0 && len(valid) > maxFiles {
		sort.Slice(valid, func(i, j int) bool {
			return valid[i].mod.After(valid[j].mod)
		})
		for _, old := range valid[maxFiles:] {
			_ = os.Remove(old.path)
		}
	}
}

func copyIntMap(src map[string]int) map[string]int {
	out := make(map[string]int, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func copyStrMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func copyBoolMap(src map[string]bool) map[string]bool {
	out := make(map[string]bool, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func copyMarkMap(src map[string]*WorkspaceMark) map[string]*WorkspaceMark {
	out := make(map[string]*WorkspaceMark, len(src))
	for k, v := range src {
		if v != nil {
			cp := *v
			out[k] = &cp
		}
	}
	return out
}
