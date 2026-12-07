package memory

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	gitCmdTimeout    = 2 * time.Second
	maxWorkspaceStat = 20
)

// FileStat describes line change counts for one file in a workspace delta.
type FileStat struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// WorkspaceMark captures a read-only point-in-time snapshot of the workspace.
type WorkspaceMark struct {
	Commit    string              `json:"commit,omitempty"`
	Untracked []string            `json:"untracked,omitempty"`
	EventSnap map[string]FileStat `json:"event_snap,omitempty"`
	EventNew  []string            `json:"event_new,omitempty"`
}

// WorkspaceDelta summarizes changes between a prior WorkspaceMark and the current workspace.
type WorkspaceDelta struct {
	Source      string
	Stat        []FileStat
	NewFiles    []string
	Truncated   int
	Unavailable bool
}

// WorkspaceProbe inspects workspace changes relative to a previously captured mark.
type WorkspaceProbe interface {
	Source() string
	Mark(ctx context.Context) (*WorkspaceMark, error)
	Since(ctx context.Context, m *WorkspaceMark) (WorkspaceDelta, error)
	ValidateMark(ctx context.Context, m *WorkspaceMark) bool
	RecordDiff(relPath string, added, removed int, isNew bool)
	Reset()
}

// NewWorkspaceProbe returns a read-only Git probe when cwd is a Git repo with a valid HEAD,
// or falls back to an event-based ledger probe otherwise.
func NewWorkspaceProbe(cwd string, useGit bool) WorkspaceProbe {
	if useGit && strings.TrimSpace(cwd) != "" && isGitRepoWithHEAD(cwd) {
		return &gitProbe{cwd: cwd}
	}
	return newEventProbe()
}

func isGitRepoWithHEAD(cwd string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), gitCmdTimeout)
	defer cancel()
	out, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(out) != "true" {
		return false
	}
	if _, err := runGit(ctx, cwd, "rev-parse", "--verify", "HEAD"); err != nil {
		return false
	}
	return true
}

func runGit(ctx context.Context, cwd string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, gitCmdTimeout)
	defer cancel()
	full := append([]string{"--no-optional-locks", "-c", "core.quotepath=off"}, args...)
	cmd := exec.CommandContext(cctx, "git", full...)
	cmd.Dir = cwd
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if cctx.Err() != nil {
			return "", cctx.Err()
		}
		return "", errors.New(strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

type gitProbe struct {
	cwd string
}

func (g *gitProbe) Source() string { return "git" }

func (g *gitProbe) Mark(ctx context.Context) (*WorkspaceMark, error) {
	commitOut, err := runGit(ctx, g.cwd, "stash", "create")
	if err != nil {
		commitOut = ""
	}
	commit := strings.TrimSpace(commitOut)
	if commit == "" {
		headOut, herr := runGit(ctx, g.cwd, "rev-parse", "HEAD")
		if herr != nil {
			return nil, herr
		}
		commit = strings.TrimSpace(headOut)
	}
	untrackedOut, uerr := runGit(ctx, g.cwd, "ls-files", "--others", "--exclude-standard")
	var untracked []string
	if uerr == nil {
		untracked = splitNonEmptyLines(untrackedOut)
	}
	return &WorkspaceMark{
		Commit:    commit,
		Untracked: untracked,
	}, nil
}

func (g *gitProbe) ValidateMark(ctx context.Context, m *WorkspaceMark) bool {
	if m == nil || strings.TrimSpace(m.Commit) == "" {
		return false
	}
	_, err := runGit(ctx, g.cwd, "cat-file", "-e", m.Commit+"^{commit}")
	return err == nil
}

func (g *gitProbe) Since(ctx context.Context, m *WorkspaceMark) (WorkspaceDelta, error) {
	delta := WorkspaceDelta{Source: "git"}
	if m == nil || strings.TrimSpace(m.Commit) == "" {
		delta.Unavailable = true
		return delta, errors.New("workspace mark empty")
	}

	commit := m.Commit
	if !g.ValidateMark(ctx, m) {
		headOut, err := runGit(ctx, g.cwd, "rev-parse", "HEAD")
		if err != nil {
			delta.Unavailable = true
			return delta, err
		}
		commit = strings.TrimSpace(headOut)
	}

	statOut, err := runGit(ctx, g.cwd, "diff", "--numstat", commit)
	if err != nil {
		delta.Unavailable = true
		return delta, err
	}
	stats := parseNumstat(statOut)

	nowOut, uerr := runGit(ctx, g.cwd, "ls-files", "--others", "--exclude-standard")
	var newFiles []string
	if uerr == nil {
		now := splitNonEmptyLines(nowOut)
		prev := make(map[string]bool, len(m.Untracked))
		for _, u := range m.Untracked {
			prev[u] = true
		}
		for _, f := range now {
			if !prev[f] {
				newFiles = append(newFiles, f)
			}
		}
	}

	sortAndCapStats(&delta, stats, newFiles)
	return delta, nil
}

func (g *gitProbe) RecordDiff(string, int, int, bool) {}
func (g *gitProbe) Reset()                             {}

func parseNumstat(raw string) []FileStat {
	var out []FileStat
	for _, line := range splitNonEmptyLines(raw) {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		add, _ := strconv.Atoi(parts[0])
		rem, _ := strconv.Atoi(parts[1])
		p := strings.TrimSpace(parts[2])
		if p == "" {
			continue
		}
		out = append(out, FileStat{Path: p, Added: add, Removed: rem})
	}
	return out
}

func splitNonEmptyLines(raw string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func sortAndCapStats(delta *WorkspaceDelta, stats []FileStat, newFiles []string) {
	sort.Slice(stats, func(i, j int) bool {
		ci := stats[i].Added + stats[i].Removed
		cj := stats[j].Added + stats[j].Removed
		if ci != cj {
			return ci > cj
		}
		return stats[i].Path < stats[j].Path
	})
	sort.Strings(newFiles)

	total := len(stats) + len(newFiles)
	if len(stats) > maxWorkspaceStat {
		delta.Truncated += len(stats) - maxWorkspaceStat
		stats = stats[:maxWorkspaceStat]
	}
	remSlots := maxWorkspaceStat - len(stats)
	if remSlots < 0 {
		remSlots = 0
	}
	if len(newFiles) > remSlots {
		delta.Truncated += len(newFiles) - remSlots
		newFiles = newFiles[:remSlots]
	}
	if total > maxWorkspaceStat && delta.Truncated == 0 {
		delta.Truncated = total - maxWorkspaceStat
	}
	delta.Stat = stats
	delta.NewFiles = newFiles
}

type eventProbe struct {
	mu     sync.Mutex
	stats  map[string]FileStat
	newSet map[string]bool
}

func newEventProbe() *eventProbe {
	return &eventProbe{
		stats:  make(map[string]FileStat),
		newSet: make(map[string]bool),
	}
}

func (e *eventProbe) Source() string { return "event" }

func (e *eventProbe) Mark(_ context.Context) (*WorkspaceMark, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	snap := make(map[string]FileStat, len(e.stats))
	for k, v := range e.stats {
		snap[k] = v
	}
	newList := make([]string, 0, len(e.newSet))
	for k := range e.newSet {
		newList = append(newList, k)
	}
	sort.Strings(newList)
	return &WorkspaceMark{
		EventSnap: snap,
		EventNew:  newList,
	}, nil
}

func (e *eventProbe) ValidateMark(_ context.Context, m *WorkspaceMark) bool {
	return m != nil
}

func (e *eventProbe) Since(_ context.Context, m *WorkspaceMark) (WorkspaceDelta, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delta := WorkspaceDelta{Source: "event"}

	var prevStats map[string]FileStat
	prevNew := make(map[string]bool)
	if m != nil {
		prevStats = m.EventSnap
		for _, p := range m.EventNew {
			prevNew[p] = true
		}
	}

	var stats []FileStat
	var newFiles []string
	for p, cur := range e.stats {
		prev := prevStats[p]
		da := cur.Added - prev.Added
		dr := cur.Removed - prev.Removed
		if da > 0 || dr > 0 {
			stats = append(stats, FileStat{Path: p, Added: maxIntZero(da), Removed: maxIntZero(dr)})
		}
	}
	for p := range e.newSet {
		if !prevNew[p] {
			newFiles = append(newFiles, p)
		}
	}
	sortAndCapStats(&delta, stats, newFiles)
	return delta, nil
}

func (e *eventProbe) RecordDiff(relPath string, added, removed int, isNew bool) {
	if relPath == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	cur := e.stats[relPath]
	cur.Path = relPath
	cur.Added += added
	cur.Removed += removed
	e.stats[relPath] = cur
	if isNew {
		e.newSet[relPath] = true
	}
}

func (e *eventProbe) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stats = make(map[string]FileStat)
	e.newSet = make(map[string]bool)
}

func maxIntZero(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
