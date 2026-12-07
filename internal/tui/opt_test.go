package tui

import (
	"context"
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"owl-agent/internal/backend"
	"owl-agent/internal/backend/mock"
	"owl-agent/internal/config"
)

func TestSpinnerTickDoesNotRefreshViewport(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})
	m.dispatchSubmit(submitAction{Submitted: true, Text: "cek spinner"})
	m.Update(BackendEventMsg{Event: backend.ToolCallEvent{
		ToolCallID: "tc1",
		Name:       "run_command",
		Title:      "go test",
		Status:     "in_progress",
	}})

	before := m.chat.refreshCount
	for i := 0; i < 30; i++ {
		m.Update(spinner.TickMsg{})
	}
	if m.chat.refreshCount != before {
		t.Fatalf("expected 0 viewport refreshes across 30 spinner ticks, got %d", m.chat.refreshCount-before)
	}
}

func TestStreamingThrottlesAndDefersGlamourUntilTurnEnd(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})

	beforeRefresh := m.chat.refreshCount
	for i := 0; i < 20; i++ {
		_, cmd := m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "# chunk "}})
		if i == 0 && cmd == nil {
			t.Fatalf("expected flush tick cmd on first delta")
		}
	}
	if m.chat.refreshCount != beforeRefresh {
		t.Fatalf("expected streaming TextDelta to defer viewport refresh until FlushChatMsg, got %d refreshes", m.chat.refreshCount-beforeRefresh)
	}
	if m.chat.mdCache.renderer != nil {
		t.Fatalf("expected glamour renderer to remain uninitialized during raw streaming")
	}

	m.Update(FlushChatMsg{})
	if m.chat.refreshCount != beforeRefresh+1 {
		t.Fatalf("expected exactly 1 viewport refresh on FlushChatMsg, got %d", m.chat.refreshCount-beforeRefresh)
	}
	if m.chat.mdCache.renderer != nil {
		t.Fatalf("expected glamour renderer still uninitialized before TurnEnd")
	}

	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})
	if m.chat.mdCache.renderer == nil {
		t.Fatalf("expected glamour renderer initialized on TurnEnd")
	}
}

func TestImageAttachmentRawUntilSendAndClearedAfter(t *testing.T) {
	rawPNG := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	img, err := encodeImageBytes("clip.png", "image/png", rawPNG)
	if err != nil {
		t.Fatalf("encodeImageBytes: %v", err)
	}
	if img.Base64Data != "" || len(img.RawData) != len(rawPNG) {
		t.Fatalf("expected raw []byte storage without eager base64, got b64=%q raw=%d", img.Base64Data, len(img.RawData))
	}

	attachments := []AttachedImage{*img}
	input, _, err := ExtractPromptInput("/tmp", "lihat gambar", attachments)
	if err != nil {
		t.Fatalf("ExtractPromptInput: %v", err)
	}
	wantB64 := base64.StdEncoding.EncodeToString(rawPNG)
	if len(input.Images) != 1 || input.Images[0].Base64Data != wantB64 {
		t.Fatalf("expected lazy base64 encoding on ExtractPromptInput, got %+v", input.Images)
	}

	// Simulate sendPrompt clearing attachments immediately after ExtractPromptInput
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	m.sendPrompt("analisa gambar", attachments)
	if attachments[0].RawData != nil || attachments[0].Base64Data != "" {
		t.Fatalf("expected attachments buffer cleared after sendPrompt")
	}
}

func TestLazyFileIndexOnAtToken(t *testing.T) {
	ws := t.TempDir()
	b := mock.New()
	m := NewModel(b, RunConfig{
		Version:        "0.1.0",
		CWD:            ws,
		NoColor:        true,
		Config:         config.Config{Theme: "dark"},
		InitialSession: &b.State,
	})
	m.saveConfigFn = func(string, config.Config) error { return nil }

	if m.input.fileIndex != nil {
		t.Fatalf("expected nil FileIndex on startup (lazy init)")
	}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'@'}})
	if cmd == nil || !m.input.fileIndexing {
		t.Fatalf("expected async FileIndex command when '@' typed")
	}
	if !strings.Contains(m.input.ViewPopup(), "mengindeks") {
		t.Fatalf("expected 'mengindeks…' indicator while FileIndex builds, got %q", m.input.ViewPopup())
	}

	msg := extractFileIndexReadyMsg(cmd())
	if msg == nil {
		t.Fatalf("expected FileIndexReadyMsg from cmd")
	}
	m.Update(*msg)
	if m.input.fileIndex == nil || m.input.fileIndexing {
		t.Fatalf("expected populated FileIndex and fileIndexing=false after FileIndexReadyMsg")
	}
}

func extractFileIndexReadyMsg(msg tea.Msg) *FileIndexReadyMsg {
	switch x := msg.(type) {
	case FileIndexReadyMsg:
		return &x
	case tea.BatchMsg:
		for _, fn := range x {
			if fn == nil {
				continue
			}
			if got := extractFileIndexReadyMsg(fn()); got != nil {
				return got
			}
		}
	}
	return nil
}

func TestSwitchBackendDoesNotLeakGoroutines(t *testing.T) {
	bA := mock.New()
	bA.ToolID = "antigravity"
	bA.State.SessionID = "s-a"
	bB := mock.New()
	bB.ToolID = "claude"
	bB.State.SessionID = "s-b"

	m := NewModel(bA, RunConfig{
		Version:        "0.1.0",
		CWD:            t.TempDir(),
		NoColor:        true,
		Config:         config.Config{Theme: "dark"},
		InitialSession: &bA.State,
		SwitchBackendFactory: func(_ context.Context, toolID string, _ backend.SessionID, _ bool) (backend.Backend, backend.SessionState, bool, string, error) {
			if toolID == "claude" {
				return bB, bB.State, false, "", nil
			}
			return bA, bA.State, false, "", nil
		},
	})
	m.saveConfigFn = func(string, config.Config) error { return nil }
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})

	runtime.GC()
	base := runtime.NumGoroutine()

	for i := 0; i < 10; i++ {
		target := "claude"
		if i%2 == 1 {
			target = "antigravity"
		}
		m.Update(m.switchBackendCmd(target)())
	}
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > base+3 {
		t.Fatalf("goroutine count grew after 10x /ai-tool switch: before=%d after=%d", base, after)
	}
}
