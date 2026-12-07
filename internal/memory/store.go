package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config controls bounded cross-tool switch memory and optional persistence.
type Config struct {
	Enabled                  bool
	MaxHandoffBytes          int
	PreserveChatViewOnSwitch bool
	PersistOnExit            bool
	PersistTTLDays           int
	UseGit                   bool
	ResumeNative             bool
}

// DefaultConfig returns V4 defaults (RAM-only on exit, 8 KB payload cap, Git-aware).
func DefaultConfig() Config {
	return Config{
		Enabled:                  true,
		MaxHandoffBytes:          8192,
		PreserveChatViewOnSwitch: true,
		PersistOnExit:            false,
		PersistTTLDays:           7,
		UseGit:                   true,
		ResumeNative:             true,
	}
}

// TurnDigest holds a compact summary of one conversation turn.
type TurnDigest struct {
	Index     int       `json:"index"`
	ToolID    string    `json:"tool_id"`
	User      string    `json:"user"`
	Result    string    `json:"result"`
	Cancelled bool      `json:"cancelled,omitempty"`
	Failed    bool      `json:"failed,omitempty"`
	At        time.Time `json:"at"`
}

// PlanItem captures a single task/plan entry.
type PlanItem struct {
	Text   string `json:"text"`
	Status string `json:"status"` // "pending" | "in_progress" | "done"
}

// CommandDigest holds a redacted 1-line command execution summary.
type CommandDigest struct {
	TurnIdx int    `json:"turn_idx"`
	ToolID  string `json:"tool_id"`
	Command string `json:"command"`
	OK      bool   `json:"ok"`
	Summary string `json:"summary,omitempty"`
}

// ToolLag reports how far behind a known backend tool is relative to current progress.
type ToolLag struct {
	ToolID     string
	SessionID  string
	TurnsLag   int
	UpToDate   bool
	HasWSMark  bool
	Resumed    bool
}

// StoreStats provides a read-only snapshot for the /memory inspection modal.
type StoreStats struct {
	Enabled         bool
	WorkspaceSource string
	Goal            string
	Pinned          []string
	Plan            []PlanItem
	RecentTurns     []TurnDigest
	Reads           []string
	Commands        []CommandDigest
	Delta           WorkspaceDelta
	ToolLags        []ToolLag
	NextPayloadSize int
	NextMode        string
	TotalTurns      int
}

// Store maintains bounded cross-tool handoff state in RAM with per-tool watermarks.
type Store struct {
	mu       sync.RWMutex
	cfg      Config
	cwd      string
	ws       WorkspaceProbe
	baseMark *WorkspaceMark

	goal     string
	pinned   []string
	plan     []PlanItem
	turns    []TurnDigest
	reads    []string
	commands []CommandDigest

	seenUpTo map[string]int
	wsMark   map[string]*WorkspaceMark
	sessions map[string]string
	resumed  map[string]bool
	nextIdx  int
}

// NewStore creates a Store for cwd and captures an initial workspace baseline.
func NewStore(cwd string, cfg Config, probe WorkspaceProbe) *Store {
	if cfg.MaxHandoffBytes <= 0 {
		cfg.MaxHandoffBytes = 8192
	}
	if cfg.PersistTTLDays <= 0 {
		cfg.PersistTTLDays = 7
	}
	if probe == nil {
		probe = NewWorkspaceProbe(cwd, cfg.UseGit)
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitCmdTimeout)
	base, _ := probe.Mark(ctx)
	cancel()

	return &Store{
		cfg:      cfg,
		cwd:      cwd,
		ws:       probe,
		baseMark: base,
		seenUpTo: make(map[string]int),
		wsMark:   make(map[string]*WorkspaceMark),
		sessions: make(map[string]string),
		resumed:  make(map[string]bool),
	}
}

func (s *Store) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) Enabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Enabled
}

func (s *Store) SetEnabled(enabled bool) {
	s.mu.Lock()
	s.cfg.Enabled = enabled
	s.mu.Unlock()
}

func (s *Store) Goal() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.goal
}

func (s *Store) SetGoal(text string) {
	cleaned := trimHeadRunes(Redact(text), maxGoalChars)
	s.mu.Lock()
	s.goal = cleaned
	s.mu.Unlock()
}

func (s *Store) Pinned() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.pinned...)
}

func (s *Store) Pin(note string) error {
	cleaned := trimHeadRunes(Redact(note), maxPinChars)
	if cleaned == "" {
		return errors.New("catatan pin kosong")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.pinned {
		if existing == cleaned {
			return nil
		}
	}
	if len(s.pinned) >= maxPinned {
		s.pinned = append(s.pinned[1:], cleaned)
	} else {
		s.pinned = append(s.pinned, cleaned)
	}
	return nil
}

func (s *Store) Unpin(idx1Based int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx1Based < 1 || idx1Based > len(s.pinned) {
		return fmt.Errorf("indeks pin tidak valid (1-%d)", len(s.pinned))
	}
	idx := idx1Based - 1
	s.pinned = append(s.pinned[:idx], s.pinned[idx+1:]...)
	return nil
}

func (s *Store) Plan() []PlanItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]PlanItem(nil), s.plan...)
}

func (s *Store) SetPlan(items []PlanItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfg.Enabled {
		return
	}
	if len(items) > maxPlanItems {
		items = items[:maxPlanItems]
	}
	s.plan = append([]PlanItem(nil), items...)
}

func (s *Store) RecordRead(rawPath string) {
	rel := s.normalizeRelPath(rawPath)
	if rel == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfg.Enabled {
		return
	}
	filtered := s.reads[:0]
	for _, existing := range s.reads {
		if existing != rel {
			filtered = append(filtered, existing)
		}
	}
	filtered = append(filtered, rel)
	if len(filtered) > maxReads {
		filtered = filtered[len(filtered)-maxReads:]
	}
	s.reads = append([]string(nil), filtered...)
}

func (s *Store) RecordCommand(toolID, cmd string, ok bool, output string) {
	cleanedCmd := trimHeadRunes(Redact(cmd), maxCmdChars)
	if cleanedCmd == "" {
		return
	}
	summary := DigestCommandSummary(cmd, ok, output)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfg.Enabled {
		return
	}
	entry := CommandDigest{
		TurnIdx: s.nextIdx + 1,
		ToolID:  toolID,
		Command: cleanedCmd,
		OK:      ok,
		Summary: summary,
	}
	s.commands = append(s.commands, entry)
	if len(s.commands) > maxCommands {
		s.commands = s.commands[len(s.commands)-maxCommands:]
	}
}

// RecordToolCall extracts reads, commands, and TodoWrite plans from a tool call event.
func (s *Store) RecordToolCall(toolID, name, title, args, status, output string) {
	if !s.Enabled() {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(name))
	switch norm {
	case "read_file", "read", "view_file", "view_file_outline", "view_code_item":
		if p := extractPathFromTool(title, args); p != "" {
			s.RecordRead(p)
		}
	case "todowrite":
		if items := ExtractPlanFromTodoArgs(args); len(items) > 0 {
			s.SetPlan(items)
		}
	case "run_command", "bash", "shell", "execute":
		st := strings.ToLower(strings.TrimSpace(status))
		if st == "completed" || st == "done" || st == "succeeded" || st == "failed" || st == "error" || st == "cancelled" {
			cmd := extractCommandFromTool(title, args)
			if cmd != "" {
				ok := st == "completed" || st == "done" || st == "succeeded"
				s.RecordCommand(toolID, cmd, ok, output)
			}
		}
	}
}

// RecordDiff counts added/removed lines and feeds the fallback eventProbe.
func (s *Store) RecordDiff(rawPath, hunk string) {
	if !s.Enabled() {
		return
	}
	rel := s.normalizeRelPath(rawPath)
	if rel == "" {
		return
	}
	var add, rem int
	for _, l := range strings.Split(strings.ReplaceAll(hunk, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
			add++
		case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---"):
			rem++
		}
	}
	isNew := strings.Contains(hunk, "@@ new file @@")
	s.ws.RecordDiff(rel, add, rem, isNew)
}

func (s *Store) RecordSession(toolID, sessionID string) {
	if toolID == "" || sessionID == "" {
		return
	}
	s.mu.Lock()
	s.sessions[toolID] = sessionID
	s.mu.Unlock()
}

func (s *Store) SessionFor(toolID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessions[toolID]
}

// RecordTurn records a completed/cancelled/failed turn and advances toolID's watermark on success.
func (s *Store) RecordTurn(toolID, userPrompt, assistantFinalText, fallbackSummary string, cancelled, failed bool) {
	if strings.TrimSpace(userPrompt) == "" && strings.TrimSpace(assistantFinalText) == "" {
		return
	}
	uDigest := DigestUserPrompt(userPrompt)
	rDigest := DigestAssistantTail(assistantFinalText)
	if rDigest == "" && strings.TrimSpace(fallbackSummary) != "" {
		rDigest = trimHeadRunes(Redact(fallbackSummary), maxResultChar)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfg.Enabled {
		return
	}

	s.nextIdx++
	td := TurnDigest{
		Index:     s.nextIdx,
		ToolID:    toolID,
		User:      uDigest,
		Result:    rDigest,
		Cancelled: cancelled,
		Failed:    failed,
		At:        time.Now(),
	}
	if s.goal == "" && uDigest != "" {
		s.goal = trimHeadRunes(uDigest, maxGoalChars)
	}
	s.turns = append(s.turns, td)
	if len(s.turns) > maxTurns {
		s.turns = s.turns[len(s.turns)-maxTurns:]
	}
	if !cancelled && !failed && toolID != "" {
		s.seenUpTo[toolID] = td.Index
		delete(s.wsMark, toolID)
	}
}

// MarkLeaving records the outgoing tool's session ID and captures a workspace mark before switching.
func (s *Store) MarkLeaving(ctx context.Context, toolID, sessionID string) {
	if toolID == "" {
		return
	}
	mark, err := s.ws.Mark(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if sessionID != "" {
		s.sessions[toolID] = sessionID
	}
	if err == nil && mark != nil {
		s.wsMark[toolID] = mark
	} else if _, ok := s.wsMark[toolID]; !ok && s.baseMark != nil {
		s.wsMark[toolID] = s.baseMark
	}
}

// MarkEntered records the newly active tool's session ID and whether native resume succeeded.
func (s *Store) MarkEntered(toolID, sessionID string, resumedNative bool) {
	if toolID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sessionID != "" {
		s.sessions[toolID] = sessionID
	}
	s.resumed[toolID] = resumedNative
	if !resumedNative {
		s.seenUpTo[toolID] = 0
		delete(s.wsMark, toolID)
	}
}

// MarkHandoffDelivered advances toolID's watermark after the first post-switch turn succeeds.
func (s *Store) MarkHandoffDelivered(toolID string) {
	if toolID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nextIdx > s.seenUpTo[toolID] {
		s.seenUpTo[toolID] = s.nextIdx
	}
	delete(s.wsMark, toolID)
}

// NeedsHandoff reports whether toolID is behind the shared session progress.
// Pure O(1) in-memory check (never runs subprocesses).
func (s *Store) NeedsHandoff(toolID string) bool {
	if toolID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.cfg.Enabled {
		return false
	}
	if s.nextIdx == 0 && s.goal == "" && len(s.pinned) == 0 && len(s.plan) == 0 && s.wsMark[toolID] == nil {
		return false
	}
	return s.seenUpTo[toolID] < s.nextIdx || s.wsMark[toolID] != nil
}

// HandoffMode returns "delta" if toolID resumed natively with a prior watermark, else "full".
func (s *Store) HandoffMode(toolID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.resumed[toolID] && s.seenUpTo[toolID] > 0 {
		return "delta"
	}
	return "full"
}

// PendingBadge returns a short footer indicator while handoff is pending for toolID (no Git calls).
func (s *Store) PendingBadge(toolID string) string {
	if !s.NeedsHandoff(toolID) {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.resumed[toolID] && s.seenUpTo[toolID] > 0 {
		lag := s.nextIdx - s.seenUpTo[toolID]
		if lag < 0 {
			lag = 0
		}
		return fmt.Sprintf("handoff:Δ%d", lag)
	}
	return fmt.Sprintf("handoff:full %dT", len(s.turns))
}

// Reset clears all memory state, watermarks, and native session IDs (for /clear).
func (s *Store) Reset(ctx context.Context) {
	s.ws.Reset()
	mark, _ := s.ws.Mark(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.baseMark = mark
	s.goal = ""
	s.pinned = nil
	s.plan = nil
	s.turns = nil
	s.reads = nil
	s.commands = nil
	s.seenUpTo = make(map[string]int)
	s.wsMark = make(map[string]*WorkspaceMark)
	s.sessions = make(map[string]string)
	s.resumed = make(map[string]bool)
	s.nextIdx = 0
}

// ClearMemoryOnly clears captured memory while preserving native session IDs (for /memory clear).
func (s *Store) ClearMemoryOnly(ctx context.Context) {
	s.ws.Reset()
	mark, _ := s.ws.Mark(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.baseMark = mark
	s.goal = ""
	s.pinned = nil
	s.plan = nil
	s.turns = nil
	s.reads = nil
	s.commands = nil
	s.seenUpTo = make(map[string]int)
	s.wsMark = make(map[string]*WorkspaceMark)
	s.nextIdx = 0
}

// Stats returns a structured inspection snapshot for the /memory modal.
func (s *Store) Stats(ctx context.Context, activeTool string) StoreStats {
	s.mu.RLock()
	base := s.baseMark
	mark := s.wsMark[activeTool]
	if mark == nil {
		mark = base
	}
	stats := StoreStats{
		Enabled:         s.cfg.Enabled,
		WorkspaceSource: s.ws.Source(),
		Goal:            s.goal,
		Pinned:          append([]string(nil), s.pinned...),
		Plan:            append([]PlanItem(nil), s.plan...),
		RecentTurns:     append([]TurnDigest(nil), s.turns...),
		Reads:           append([]string(nil), s.reads...),
		Commands:        append([]CommandDigest(nil), s.commands...),
		TotalTurns:      s.nextIdx,
	}

	known := make(map[string]bool)
	for t := range s.sessions {
		known[t] = true
	}
	for t := range s.seenUpTo {
		known[t] = true
	}
	if activeTool != "" {
		known[activeTool] = true
	}
	for t := range known {
		lag := s.nextIdx - s.seenUpTo[t]
		if lag < 0 {
			lag = 0
		}
		stats.ToolLags = append(stats.ToolLags, ToolLag{
			ToolID:    t,
			SessionID: s.sessions[t],
			TurnsLag:  lag,
			UpToDate:  s.seenUpTo[t] >= s.nextIdx && s.wsMark[t] == nil,
			HasWSMark: s.wsMark[t] != nil,
			Resumed:   s.resumed[t],
		})
	}
	s.mu.RUnlock()

	if mark != nil {
		d, _ := s.ws.Since(ctx, mark)
		stats.Delta = d
	}
	if activeTool != "" && s.NeedsHandoff(activeTool) {
		payload, mode, _, _ := s.FormatHandoff(ctx, activeTool)
		stats.NextPayloadSize = len(payload)
		stats.NextMode = mode
	}
	return stats
}

func (s *Store) normalizeRelPath(raw string) string {
	cleaned := strings.TrimSpace(strings.Trim(raw, `"'`))
	if cleaned == "" {
		return ""
	}
	if s.cwd != "" && filepath.IsAbs(cleaned) {
		if rel, err := filepath.Rel(s.cwd, cleaned); err == nil && !strings.HasPrefix(rel, "..") {
			cleaned = rel
		}
	}
	return filepath.ToSlash(filepath.Clean(cleaned))
}

func extractPathFromTool(title, argsJSON string) string {
	if strings.TrimSpace(argsJSON) != "" {
		var m map[string]any
		if json.Unmarshal([]byte(argsJSON), &m) == nil {
			for _, k := range []string{"file_path", "FilePath", "TargetFile", "Path", "path"} {
				if s, ok := m[k].(string); ok && s != "" {
					return s
				}
			}
		}
	}
	if strings.Contains(title, "/") || strings.Contains(title, ".") {
		return strings.TrimSpace(title)
	}
	return ""
}

func extractCommandFromTool(title, argsJSON string) string {
	if strings.TrimSpace(argsJSON) != "" {
		var m map[string]any
		if json.Unmarshal([]byte(argsJSON), &m) == nil {
			for _, k := range []string{"CommandLine", "command"} {
				if s, ok := m[k].(string); ok && s != "" {
					return s
				}
			}
		}
	}
	return strings.TrimSpace(title)
}
