package backend_test

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"owl-agent/internal/backend"
	"owl-agent/internal/backend/antigravity"
	"owl-agent/internal/backend/claude"
	"owl-agent/internal/backend/mock"
)

func runBackendContractSuite(t *testing.T, newBackend func(t *testing.T) (backend.Backend, backend.StartOptions)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	b, opts := newBackend(t)
	if err := b.Start(ctx, opts); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = b.Close() }()

	if b.ID() == "" || b.Name() == "" {
		t.Fatalf("expected non-empty ID and Name, got %q %q", b.ID(), b.Name())
	}

	st, err := b.NewSession(ctx, backend.SessionOptions{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if st.SessionID == "" {
		t.Fatal("expected non-empty SessionID")
	}

	if err := b.SetMode(ctx, st.SessionID, backend.ModePlan); err != nil {
		t.Fatalf("SetMode(plan): %v", err)
	}
	if err := b.SetModel(ctx, st.SessionID, "gemini-4-carbon"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if err := b.SetThinkingLevel(ctx, st.SessionID, "low"); err != nil {
		t.Fatalf("SetThinkingLevel: %v", err)
	}
	cur, err := b.CurrentModel(ctx, st.SessionID)
	if err != nil || cur.ID != "gemini-4-carbon" {
		t.Fatalf("CurrentModel = %+v, err=%v", cur, err)
	}

	if err := b.Cancel(ctx, st.SessionID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Events channel must close after Close().
	select {
	case _, ok := <-b.Events():
		for ok {
			_, ok = <-b.Events()
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Events() channel to close")
	}
}

func TestContractMockBackend(t *testing.T) {
	runBackendContractSuite(t, func(*testing.T) (backend.Backend, backend.StartOptions) {
		return mock.New(), backend.StartOptions{BinPath: "mock"}
	})
}

func TestContractAntigravityAdapter(t *testing.T) {
	fakeBin := filepath.Join(t.TempDir(), "fakeagy")
	build := exec.Command("go", "build", "-o", fakeBin, "../acp/internal/fakeagy")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fakeagy: %v\n%s", err, out)
	}

	runBackendContractSuite(t, func(*testing.T) (backend.Backend, backend.StartOptions) {
		return antigravity.New(), backend.StartOptions{
			BinPath:      fakeBin,
			OverrideArgs: []string{},
			ExtraEnv:     []string{"OWL_FAKE_SCENARIO=basic"},
		}
	})
}

func TestContractClaudeAdapter(t *testing.T) {
	fakeBin := filepath.Join(t.TempDir(), "fakeclaude")
	build := exec.Command("go", "build", "-o", fakeBin, "./claude/internal/fakeclaude")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fakeclaude: %v\n%s", err, out)
	}

	runBackendContractSuite(t, func(*testing.T) (backend.Backend, backend.StartOptions) {
		return claude.New(), backend.StartOptions{
			BinPath:      fakeBin,
			OverrideArgs: []string{},
		}
	})
}

func TestAntigravityAdapterPromptAndPermissions(t *testing.T) {
	fakeBin := filepath.Join(t.TempDir(), "fakeagy")
	build := exec.Command("go", "build", "-o", fakeBin, "../acp/internal/fakeagy")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fakeagy: %v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Basic prompt + token reporting
	basic := antigravity.New()
	if err := basic.Start(ctx, backend.StartOptions{
		BinPath:      fakeBin,
		OverrideArgs: []string{},
		ExtraEnv:     []string{"OWL_FAKE_SCENARIO=basic"},
	}); err != nil {
		t.Fatalf("Start basic: %v", err)
	}
	stBasic, err := basic.NewSession(ctx, backend.SessionOptions{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("NewSession basic: %v", err)
	}
	doneBasic := make(chan error, 1)
	go func() {
		doneBasic <- basic.Prompt(ctx, stBasic.SessionID, backend.Input{Text: "hi"})
	}()
	for {
		ev := <-basic.Events()
		if end, ok := ev.(backend.TurnEnd); ok {
			if end.Usage == nil || end.Usage.Total == nil || *end.Usage.Total != 42 {
				t.Fatalf("expected TurnEnd Total=42, got %+v", end.Usage)
			}
			break
		}
	}
	if err := <-doneBasic; err != nil {
		t.Fatalf("Prompt basic: %v", err)
	}
	if tok, ok := basic.SessionTokens(stBasic.SessionID); !ok || tok.Total == nil || *tok.Total != 42 {
		t.Fatalf("SessionTokens = %+v, ok=%v", tok, ok)
	}
	_ = basic.Close()

	// 2. Permission request + selected reply
	a := antigravity.New()
	if err := a.Start(ctx, backend.StartOptions{
		BinPath:      fakeBin,
		OverrideArgs: []string{},
		ExtraEnv:     []string{"OWL_FAKE_SCENARIO=permission_allow"},
	}); err != nil {
		t.Fatalf("Start permission_allow: %v", err)
	}
	defer func() { _ = a.Close() }()

	st, err := a.NewSession(ctx, backend.SessionOptions{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	promptErr := make(chan error, 1)
	go func() {
		promptErr <- a.Prompt(ctx, st.SessionID, backend.Input{Text: "cek izin"})
	}()

	var gotDelta, gotDone bool
	for !gotDone {
		select {
		case ev, ok := <-a.Events():
			if !ok {
				t.Fatal("events channel closed unexpectedly")
			}
			switch e := ev.(type) {
			case backend.PermissionRequest:
				if err := a.RespondPermission(ctx, e.RequestID, backend.Decision{OptionID: "allow"}); err != nil {
					t.Fatalf("RespondPermission: %v", err)
				}
			case backend.TextDelta:
				if e.Text == "OPT:allow" {
					gotDelta = true
				}
			case backend.TurnEnd:
				gotDone = true
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for permission prompt flow")
		}
	}

	if err := <-promptErr; err != nil {
		t.Fatalf("Prompt error: %v", err)
	}
	if !gotDelta {
		t.Fatal("expected TextDelta OPT:allow after permission approval")
	}
}

func TestFormatPromptText(t *testing.T) {
	sys := "<owl_knowledge_rules>\nrule\n</owl_knowledge_rules>"
	if got := backend.FormatPromptText("", "halo"); got != "halo" {
		t.Fatalf("empty system context should return userText untouched, got %q", got)
	}
	if got := backend.FormatPromptText(sys, "/plan build"); got != "/plan build" {
		t.Fatalf("slash command should bypass system context, got %q", got)
	}
	got := backend.FormatPromptText(sys, "cek file")
	if !strings.Contains(got, sys) || !strings.Contains(got, "<user_prompt>\ncek file\n</user_prompt>") {
		t.Fatalf("unexpected formatted prompt: %q", got)
	}
}

func TestAntigravityEditToolEmitsDiffEvent(t *testing.T) {
	diffs := backend.ExtractDiffsFromToolCall("edit_file", `{"Path":"main.go","Target":"x := 1","Replacement":"x := 2"}`, "")
	if len(diffs) != 1 || diffs[0].Path != "main.go" || !strings.Contains(diffs[0].Hunk, "-x := 1") || !strings.Contains(diffs[0].Hunk, "+x := 2") {
		t.Fatalf("unexpected antigravity edit_file diff: %+v", diffs)
	}
}
