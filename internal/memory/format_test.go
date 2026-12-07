package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestDigestAssistantTailAndCodeCollapse(t *testing.T) {
	long := strings.Repeat("Penjelasan awal panjang. ", 40) + "\nLangkah berikutnya: jalankan go test ./internal/tui."
	tail := DigestAssistantTail(long)
	if !strings.Contains(tail, "Langkah berikutnya: jalankan go test ./internal/tui.") {
		t.Fatalf("expected tail to keep final next-step sentence, got %q", tail)
	}
	if len([]rune(tail)) > maxResultChar+3 {
		t.Fatalf("tail exceeded limit: %d", len([]rune(tail)))
	}

	code := "Intro\n```go\n" + strings.Repeat("x := 1\n", 12) + "```\nOutro"
	collapsed := CollapseCodeFences(code, 8)
	if !strings.Contains(collapsed, "[code: go, 12 lines]") || strings.Contains(collapsed, "x := 1") {
		t.Fatalf("expected large code fence collapsed, got:\n%s", collapsed)
	}
}

func TestFormatHandoffPayloadHardCapInvariant(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.UseGit = false
	s := NewStore(dir, cfg, nil)
	s.SetGoal("Refactor seluruh modul tanpa melebihi batas token.")
	_ = s.Pin("Jangan ubah API publik.")
	s.SetPlan([]PlanItem{
		{Text: "Step 1", Status: "done"},
		{Text: "Step 2", Status: "in_progress"},
	})

	huge := strings.Repeat("Log output sangat panjang baris demi baris.\n", 1500) // > 50 KB
	for i := 0; i < 500; i++ {
		if i < 300 {
			s.RecordDiff(fmt.Sprintf("pkg/file_%03d.go", i), "+line1\n-line2\n")
		}
		s.RecordCommand("antigravity", fmt.Sprintf("go test ./pkg_%d", i), i%2 == 0, huge)
		s.RecordTurn("antigravity", fmt.Sprintf("Prompt #%d: %s", i, huge), huge, "", false, false)
	}

	s.MarkLeaving(context.Background(), "antigravity", "s-agy")
	s.MarkEntered("claude", "s-claude", false)

	out, mode, _, _ := s.FormatHandoff(context.Background(), "claude")
	if mode != "full" {
		t.Fatalf("expected mode=full, got %q", mode)
	}
	if len(out) == 0 || len(out) > cfg.MaxHandoffBytes {
		t.Fatalf("expected 0 < len(out) <= %d, got %d", cfg.MaxHandoffBytes, len(out))
	}
	if !strings.Contains(out, "[Tujuan Aktif]") || !strings.Contains(out, "[Catatan Pin]") || !strings.Contains(out, "[Rencana]") {
		t.Fatalf("priority sections missing after trimming:\n%s", out)
	}
	if !strings.HasSuffix(out, "</owl_handoff_memory>") {
		t.Fatalf("expected valid closing tag:\n%s", out)
	}
}

func TestFormatHandoffDeltaWatermark(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.UseGit = false
	s := NewStore(dir, cfg, nil)

	ctx := context.Background()
	s.RecordTurn("antigravity", "Turn 1", "Done 1", "", false, false)
	s.RecordTurn("antigravity", "Turn 2", "Done 2", "", false, false)
	s.MarkLeaving(ctx, "antigravity", "agy-1")

	// Switch to claude (new session -> full)
	s.MarkEntered("claude", "claude-1", false)
	fullOut, fullMode, _, _ := s.FormatHandoff(ctx, "claude")
	if fullMode != "full" || !strings.Contains(fullOut, "Turn 1") || !strings.Contains(fullOut, "Turn 2") {
		t.Fatalf("expected full handoff with Turn 1 & 2, got mode=%s\n%s", fullMode, fullOut)
	}
	s.MarkHandoffDelivered("claude")

	// Do turns 3-4 on claude
	s.RecordTurn("claude", "Turn 3", "Done 3", "", false, false)
	s.RecordDiff("new_from_claude.go", "@@ new file @@\n+package p")
	s.RecordTurn("claude", "Turn 4", "Done 4", "", false, false)
	s.MarkLeaving(ctx, "claude", "claude-1")

	// Switch back to antigravity with native resume -> delta only!
	s.MarkEntered("antigravity", "agy-1", true)
	deltaOut, deltaMode, _, _ := s.FormatHandoff(ctx, "antigravity")
	if deltaMode != "delta" {
		t.Fatalf("expected delta mode, got %q", deltaMode)
	}
	if strings.Contains(deltaOut, "Turn 1") || strings.Contains(deltaOut, "Turn 2") {
		t.Fatalf("delta should omit old turns already seen by antigravity:\n%s", deltaOut)
	}
	if !strings.Contains(deltaOut, "Turn 3") || !strings.Contains(deltaOut, "Turn 4") || !strings.Contains(deltaOut, "new_from_claude.go") {
		t.Fatalf("delta should contain turns 3-4 and workspace delta:\n%s", deltaOut)
	}
}
