package tui

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClampOutputLargeAndUTF8(t *testing.T) {
	// 50 MB synthetic output with multi-byte UTF-8 runes around boundaries.
	chunk := strings.Repeat("baris log panjang αβγδ — selesai\n", 1024)
	huge := strings.Repeat(chunk, 1400) // ~50 MB
	if len(huge) < 40<<20 {
		t.Fatalf("expected >=40MB input, got %d", len(huge))
	}

	got := clampOutput(huge)
	if len(got) > toolOutHead+toolOutTail+128 {
		t.Fatalf("expected clamped output <= ~16KB, got %d bytes", len(got))
	}
	if !strings.Contains(got, "baris dipotong") {
		t.Fatalf("expected truncation marker in clamped output")
	}
	if !utf8.ValidString(got) {
		t.Fatalf("clamped output broke UTF-8 boundaries")
	}

	short := "output pendek\n"
	if clampOutput(short) != short {
		t.Fatalf("expected short output unchanged")
	}
}

func TestClampArgsAndDiffHunk(t *testing.T) {
	args := strings.Repeat("a", maxToolArgsBytes+2048)
	clampedArgs := clampArgs(args)
	if len(clampedArgs) > maxToolArgsBytes+32 || !strings.Contains(clampedArgs, "[dipotong]") {
		t.Fatalf("unexpected clamped args len=%d", len(clampedArgs))
	}

	hunk1 := "@@ -1,3 +1,3 @@\n" + strings.Repeat("+added line here\n", 1000)
	hunk2 := "@@ -500,3 +500,3 @@\n" + strings.Repeat("+more added line\n", 1200)
	hugeDiff := hunk1 + hunk2
	clampedDiff := clampDiffHunk(hugeDiff)
	if len(clampedDiff) > maxDiffHunkBytes+128 {
		t.Fatalf("expected clamped diff <= ~32KB, got %d", len(clampedDiff))
	}
	if !strings.Contains(clampedDiff, "baris diff dipotong") {
		t.Fatalf("expected diff truncation marker")
	}
	if !utf8.ValidString(clampedDiff) {
		t.Fatalf("clamped diff broke UTF-8")
	}
}

func TestChatModelClampsOnIngest(t *testing.T) {
	c := NewChatModel(NewTheme("dark", true), 100, 30)
	hugeArgs := `{"command":"echo hi","padding":"` + strings.Repeat("x", maxToolArgsBytes*2) + `"}`
	hugeOut := strings.Repeat("hasil baris ke-1\n", 5000)
	c.UpsertToolCall("tc-big", "run_command", "", "completed", hugeArgs, hugeOut)

	if len(c.entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(c.entries))
	}
	if len(c.entries[0].ToolArgs) > maxToolArgsBytes+32 {
		t.Fatalf("expected ToolArgs clamped, got %d bytes", len(c.entries[0].ToolArgs))
	}
	if len(c.entries[0].ToolOutput) > toolOutHead+toolOutTail+128 {
		t.Fatalf("expected ToolOutput clamped, got %d bytes", len(c.entries[0].ToolOutput))
	}
	if c.entries[0].ToolTitle != "echo hi" {
		t.Fatalf("expected ToolTitle preserved from pre-clamped args, got %q", c.entries[0].ToolTitle)
	}
}
