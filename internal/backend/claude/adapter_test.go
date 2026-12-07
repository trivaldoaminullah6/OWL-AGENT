package claude

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"owl-agent/internal/backend"
)

func TestParseClaudeFixtures(t *testing.T) {
	a := New()

	initRaw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "claude", "initialize_response.json"))
	if err != nil {
		t.Fatalf("read initialize fixture: %v", err)
	}
	a.handleLine(bytes.TrimSpace(initRaw))
	// Also test applyInitResponse directly from the response body
	models, _ := a.ListModels(context.Background())
	// Send as if handleLine got control_response without pending waiter -> applyInitResponse handles init payload
	if len(models) != 0 {
		t.Fatalf("expected 0 models before applyInitResponse, got %d", len(models))
	}

	turnData, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "claude", "stream_turn.jsonl"))
	if err != nil {
		t.Fatalf("read stream_turn fixture: %v", err)
	}
	for _, line := range bytes.Split(turnData, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			a.handleLine(line)
		}
	}

	permData, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "claude", "permission_and_plan.jsonl"))
	if err != nil {
		t.Fatalf("read permission_and_plan fixture: %v", err)
	}
	for _, line := range bytes.Split(permData, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			a.handleLine(line)
		}
	}

	var gotThink, gotTool, gotDiff, gotResult, gotText, gotTurnEnd, gotCtx, gotPerm, gotPlan bool
	for len(a.events) > 0 {
		ev := <-a.events
		switch e := ev.(type) {
		case backend.ThoughtDelta:
			if strings.Contains(e.Text, "Checking target file") {
				gotThink = true
			}
		case backend.ToolCallEvent:
			if e.Name == "Edit" && e.Status == "in_progress" {
				gotTool = true
			}
			if e.Status == "completed" && strings.Contains(e.Output, "File updated") {
				gotResult = true
			}
		case backend.DiffEvent:
			if e.Path == "main.go" && strings.Contains(e.Hunk, "+fmt.Println(\"new\")") {
				gotDiff = true
			}
		case backend.TextDelta:
			if e.Text == "Updated main.go." {
				gotText = true
			}
		case backend.ContextUpdated:
			if e.ContextSize == 200000 {
				gotCtx = true
			}
		case backend.TurnEnd:
			gotTurnEnd = true
			if e.Usage == nil || e.Usage.Input == nil || *e.Usage.Input != 150 || e.Usage.Output == nil || *e.Usage.Output != 32 {
				t.Fatalf("unexpected TurnEnd usage: %+v", e.Usage)
			}
		case backend.PermissionRequest:
			if e.ToolName == "Bash" && e.RequestID == "perm_req_1" {
				gotPerm = true
			}
		case backend.PlanProposal:
			if e.RequestID == "plan_req_1" && strings.Contains(e.Plan, "Edit main.go") {
				gotPlan = true
			}
		}
	}

	if !gotThink || !gotTool || !gotDiff || !gotResult || !gotText || !gotCtx || !gotTurnEnd || !gotPerm || !gotPlan {
		t.Fatalf("missing parsed events: think=%v tool=%v diff=%v res=%v text=%v ctx=%v end=%v perm=%v plan=%v",
			gotThink, gotTool, gotDiff, gotResult, gotText, gotCtx, gotTurnEnd, gotPerm, gotPlan)
	}
}

func TestClaudeAdapterFakeLifecycleAndPermissions(t *testing.T) {
	fakeBin := filepath.Join(t.TempDir(), "fakeclaude")
	build := exec.Command("go", "build", "-o", fakeBin, "./internal/fakeclaude")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fakeclaude: %v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	a := New()
	if err := a.Start(ctx, backend.StartOptions{
		BinPath:      fakeBin,
		OverrideArgs: []string{},
		ExtraEnv:     []string{"OWL_FAKE_CLAUDE_SCENARIO=permission_and_plan"},
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = a.Close() }()

	if a.Version() != "2.1.327" {
		t.Fatalf("Version = %q, want 2.1.327", a.Version())
	}
	if _, err := a.Usage(ctx); err != backend.ErrUnsupported {
		t.Fatalf("expected ErrUnsupported from Usage(), got %v", err)
	}

	st, err := a.NewSession(ctx, backend.SessionOptions{CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	for _, mode := range backend.DefaultModeOrder {
		if err := a.SetMode(ctx, st.SessionID, mode); err != nil {
			t.Fatalf("SetMode(%s): %v", mode, err)
		}
	}
	if err := a.SetThinkingLevel(ctx, st.SessionID, "xhigh"); err != nil {
		t.Fatalf("SetThinkingLevel: %v", err)
	}

	promptErr := make(chan error, 1)
	go func() {
		promptErr <- a.Prompt(ctx, st.SessionID, backend.Input{Text: "edit app.go"})
	}()

	var gotDiff, gotApproved, gotEnd bool
	for !gotEnd {
		select {
		case ev, ok := <-a.Events():
			if !ok {
				t.Fatal("events channel closed unexpectedly")
			}
			switch e := ev.(type) {
			case backend.PermissionRequest:
				if err := a.RespondPermission(ctx, e.RequestID, backend.Decision{OptionID: "allow"}); err != nil {
					t.Fatalf("RespondPermission(allow): %v", err)
				}
			case backend.PlanProposal:
				if err := a.RespondPermission(ctx, e.RequestID, backend.Decision{OptionID: "approve"}); err != nil {
					t.Fatalf("RespondPermission(approve): %v", err)
				}
			case backend.DiffEvent:
				if e.Path == "app.go" && strings.Contains(e.Hunk, "+b()") {
					gotDiff = true
				}
			case backend.TextDelta:
				if e.Text == "ALL_APPROVED" {
					gotApproved = true
				}
			case backend.TurnEnd:
				gotEnd = true
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for permission_and_plan flow")
		}
	}

	if err := <-promptErr; err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if !gotDiff || !gotApproved {
		t.Fatalf("gotDiff=%v gotApproved=%v", gotDiff, gotApproved)
	}
	if tok, ok := a.SessionTokens(st.SessionID); !ok || tok.Input == nil || *tok.Input != 50 {
		t.Fatalf("SessionTokens = %+v, ok=%v", tok, ok)
	}
}

func TestClaudeWriteAndMultiEditEmitDiffEvents(t *testing.T) {
	a := New()
	a.handleLine([]byte(`{"type":"assistant","session_id":"s1","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"new.go","content":"package p\nvar X = 1\n"}},{"type":"tool_use","id":"t2","name":"MultiEdit","input":{"file_path":"old.go","edits":[{"old_string":"a = 1","new_string":"a = 2"}]}}]}}`))

	var diffs []backend.DiffEvent
	for len(a.events) > 0 {
		ev := <-a.events
		if de, ok := ev.(backend.DiffEvent); ok {
			diffs = append(diffs, de)
		}
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 DiffEvents, got %d: %+v", len(diffs), diffs)
	}
	if diffs[0].Path != "new.go" || !strings.Contains(diffs[0].Hunk, "+package p") {
		t.Fatalf("unexpected Write diff: %+v", diffs[0])
	}
	if diffs[1].Path != "old.go" || !strings.Contains(diffs[1].Hunk, "-a = 1") || !strings.Contains(diffs[1].Hunk, "+a = 2") {
		t.Fatalf("unexpected MultiEdit diff: %+v", diffs[1])
	}
}

func TestClaudeTodoWriteEmitsPlanEvent(t *testing.T) {
	a := New()
	a.handleLine([]byte(`{"type":"assistant","session_id":"s1","message":{"role":"assistant","content":[{"type":"tool_use","id":"tw1","name":"TodoWrite","input":{"todos":[{"content":"Step A","status":"completed"},{"content":"Step B","status":"in_progress"}]}}]}}`))

	var gotPlan *backend.PlanEvent
	for len(a.events) > 0 {
		if pe, ok := (<-a.events).(backend.PlanEvent); ok {
			gotPlan = &pe
		}
	}
	if gotPlan == nil || len(gotPlan.Items) != 2 || gotPlan.Items[0].Status != "done" || gotPlan.Items[1].Status != "in_progress" {
		t.Fatalf("unexpected PlanEvent from TodoWrite: %+v", gotPlan)
	}
}
