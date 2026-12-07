package memory

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestGitProbeReadOnlyAndShellEdits(t *testing.T) {
	dir := t.TempDir()
	runTestGit(t, dir, "init")
	runTestGit(t, dir, "config", "user.email", "test@example.com")
	runTestGit(t, dir, "config", "user.name", "Test")

	mainGo := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainGo, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "main.go")
	runTestGit(t, dir, "commit", "-m", "init")

	probe := NewWorkspaceProbe(dir, true)
	if probe.Source() != "git" {
		t.Fatalf("expected git probe, got %q", probe.Source())
	}

	ctx := context.Background()
	mark1, err := probe.Mark(ctx)
	if err != nil {
		t.Fatalf("Mark: %v", err)
	}

	// Simulate shell edit (like sed -i) and new untracked file without DiffEvent
	if err := os.WriteFile(mainGo, []byte("package main\nfunc main() { println(1) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	newFile := filepath.Join(dir, "helper.go")
	if err := os.WriteFile(newFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	delta, err := probe.Since(ctx, mark1)
	if err != nil {
		t.Fatalf("Since: %v", err)
	}
	if len(delta.Stat) != 1 || delta.Stat[0].Path != "main.go" || delta.Stat[0].Added != 1 || delta.Stat[0].Removed != 1 {
		t.Fatalf("unexpected git delta stat: %+v", delta)
	}
	if len(delta.NewFiles) != 1 || delta.NewFiles[0] != "helper.go" {
		t.Fatalf("unexpected git new files: %+v", delta.NewFiles)
	}

	// Verify git stash list and index remain untouched (read-only guarantee)
	if stashes := strings.TrimSpace(runTestGit(t, dir, "stash", "list")); stashes != "" {
		t.Fatalf("expected empty git stash list, got %q", stashes)
	}
	staged := strings.TrimSpace(runTestGit(t, dir, "diff", "--cached", "--name-only"))
	if staged != "" {
		t.Fatalf("expected index untouched, got staged=%q", staged)
	}
}

func TestNonGitAndUnbornFallbackUsesEventProbe(t *testing.T) {
	nonGit := t.TempDir()
	p1 := NewWorkspaceProbe(nonGit, true)
	if p1.Source() != "event" {
		t.Fatalf("expected event probe for non-git dir, got %q", p1.Source())
	}

	unbornGit := t.TempDir()
	runTestGit(t, unbornGit, "init")
	p2 := NewWorkspaceProbe(unbornGit, true)
	if p2.Source() != "event" {
		t.Fatalf("expected event probe for repo without commits, got %q", p2.Source())
	}

	ctx := context.Background()
	m1, _ := p1.Mark(ctx)
	p1.RecordDiff("a.go", 5, 2, false)
	p1.RecordDiff("b.go", 10, 0, true)
	delta, err := p1.Since(ctx, m1)
	if err != nil || len(delta.Stat) != 2 || len(delta.NewFiles) != 1 || delta.NewFiles[0] != "b.go" {
		t.Fatalf("unexpected eventProbe delta: %+v err=%v", delta, err)
	}
}
