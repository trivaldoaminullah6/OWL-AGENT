package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"owl-agent/internal/backend"
	"owl-agent/internal/backend/mock"
	"owl-agent/internal/config"
	"owl-agent/internal/detect"
	"owl-agent/internal/memory"
	"owl-agent/internal/ninerouter"
)

func newTestModel(b *mock.Mock) Model {
	rem := 0.9
	epoch := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	b.UsageReport = &backend.Usage{
		Source:    "agy usage --json",
		FetchedAt: time.Date(2026, 12, 7, 14, 2, 0, 0, time.UTC),
		Items: []backend.QuotaItem{
			{Group: "Gemini Models", Name: "Weekly", RemainingFraction: &rem, ResetAt: &epoch},
		},
	}

	st := b.State
	st.Models = b.Models
	st.Thinking = b.Thinking
	st.SupportedMode = b.Caps.SupportedModes

	m := NewModel(b, RunConfig{
		Version:        "0.1.0",
		CWD:            "/tmp",
		NoColor:        true,
		Config:         config.Config{Theme: "dark"},
		InitialSession: &st,
	})
	m.saveConfigFn = func(string, config.Config) error { return nil }
	m.nineRouter = ninerouter.NewIsolatedManager(
		func(string) (string, error) { return "/usr/local/bin/9router", nil },
		func(int) bool { return false },
	)
	return m
}

func TestModelStreamingAndResize(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)

	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "# Hello "}})
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "**OWL**"}})
	m.Update(FlushChatMsg{})
	if !strings.Contains(m.View(), "# Hello **OWL**") {
		t.Fatalf("expected raw streaming text in view")
	}

	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 25})
	if m.streaming {
		t.Fatalf("expected streaming=false after TurnEnd")
	}
}

func TestModelPermissionAllowAndCancel(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)

	m.Update(BackendEventMsg{Event: backend.PermissionRequest{
		RequestID: `"p1"`,
		ToolName:  "run_command",
		Title:     "ls",
		Options: []backend.PermissionOption{
			{ID: "allow", Label: "Allow", Kind: "allow_once"},
			{ID: "deny", Label: "Deny", Kind: "reject_once"},
		},
	}})
	m.Update(BackendEventMsg{Event: backend.PermissionRequest{
		RequestID: `"p2"`,
		ToolName:  "write_file",
		Options:   []backend.PermissionOption{{ID: "deny", Label: "Deny", Kind: "reject_once"}},
	}})

	if !m.modal.Active() || m.modal.Kind != modalPermission {
		t.Fatalf("expected modalPermission active")
	}

	// Press down -> select "deny" -> Enter
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected permission reply cmd")
	}
	_ = cmd()
	if len(b.PermDecisions) != 1 || b.PermDecisions[0].RequestID != `"p1"` || b.PermDecisions[0].Decision.OptionID != "deny" {
		t.Fatalf("unexpected PermDecisions: %+v", b.PermDecisions)
	}

	// Second permission remains queued; press Ctrl+C to cancel
	if m.modal.Kind != modalPermission {
		t.Fatalf("expected queued second permission modal")
	}
	_, cmd2 := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd2 == nil {
		t.Fatal("expected cancel cmd")
	}
	_ = cmd2()
	if b.CancelCalls != 1 || m.modal.Active() {
		t.Fatalf("expected CancelCalls=1 and modal closed, got %d active=%v", b.CancelCalls, m.modal.Active())
	}
}

func TestModelSlashCommandsAndDoubleCtrlC(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)

	// Unknown command never sent to agent
	act := m.dispatchSubmit(submitAction{Submitted: true, Text: "/nope"})
	if act != nil || b.LastInput.Text != "" {
		t.Fatalf("unknown command should not trigger backend prompt")
	}

	// /help modal
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/help"})
	if m.modal.Kind != modalHelp {
		t.Fatalf("expected modalHelp")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// /theme direct
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/theme nord"})
	if m.theme.Name != "nord" {
		t.Fatalf("expected theme nord, got %s", m.theme.Name)
	}

	// /usage async load
	cmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "/usage"})
	if cmd == nil {
		t.Fatal("expected /usage cmd")
	}
	m.Update(cmd())
	if !strings.Contains(m.View(), "Gemini Models") || !strings.Contains(m.View(), "14:02") {
		t.Fatalf("expected usage modal content with fetched time in view:\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// /model modal select second item ("gemini-4-carbon")
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/model"})
	if m.modal.Kind != modalModel {
		t.Fatalf("expected modalModel")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, mcmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(mcmd())
	if b.ConfigSetVal != "gemini-4-carbon" {
		t.Fatalf("expected ConfigSetVal=gemini-4-carbon, got %q", b.ConfigSetVal)
	}

	// /resume modal select
	rcmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "/resume"})
	m.Update(rcmd())
	_, loadCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(loadCmd())
	if b.LoadedSessID != "old-1" {
		t.Fatalf("expected LoadedSessID=old-1, got %q", b.LoadedSessID)
	}

	// /clear
	ccmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "/clear"})
	m.Update(ccmd())
	if b.NewSessCalls != 1 || m.sessionID != "sess-1" {
		t.Fatalf("expected NewSession call and sess-1, got %d %q", b.NewSessCalls, m.sessionID)
	}

	// Double Ctrl+C quit + timeout reset
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !m.quitArmed {
		t.Fatalf("expected quitArmed=true on first Ctrl+C")
	}
	m.Update(QuitTimeoutMsg{Seq: m.quitSeq})
	if m.quitArmed {
		t.Fatalf("expected quitArmed=false after QuitTimeoutMsg")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quitCmd == nil {
		t.Fatal("expected tea.Quit on second Ctrl+C")
	}
}

func TestInputSinglePromptNoTripleArrow(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)

	view := m.input.ViewInput()
	if got := strings.Count(view, "❯"); got != 1 {
		t.Fatalf("expected exactly 1 prompt arrow in ViewInput, got %d:\n%s", got, view)
	}
	if strings.Contains(view, "›") {
		t.Fatalf("unexpected stacked › character in ViewInput:\n%s", view)
	}
	if m.input.ta.Height() != 1 {
		t.Fatalf("expected initial textarea height 1, got %d", m.input.ta.Height())
	}

	m.input.HandleKey(tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	view2 := m.input.ViewInput()
	if got := strings.Count(view2, "❯"); got != 1 {
		t.Fatalf("expected exactly 1 prompt arrow after newline, got %d:\n%s", got, view2)
	}
	if m.input.ta.Height() != 2 {
		t.Fatalf("expected textarea height 2 after newline, got %d", m.input.ta.Height())
	}
}

func TestChatProcessUnderPromptOrder(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})

	m.dispatchSubmit(submitAction{Submitted: true, Text: "cek versi go"})
	m.Update(BackendEventMsg{Event: backend.ThoughtDelta{Text: "perlu cek go version"}})
	m.Update(BackendEventMsg{Event: backend.ToolCallEvent{
		ToolCallID: "tc1",
		Name:       "run_command",
		Title:      "go version",
		Status:     "in_progress",
	}})

	runningView := m.chat.View()
	if !strings.Contains(runningView, "❯ cek versi go") || !strings.Contains(runningView, "Run  go version") {
		t.Fatalf("expected user prompt and active Run process in chat:\n%s", runningView)
	}

	m.Update(BackendEventMsg{Event: backend.ToolCallEvent{
		ToolCallID: "tc1",
		Status:     "completed",
		Output:     "go version go1.27.4 linux/amd64",
	}})
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Go sudah terpasang versi 1.27.4."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	doneView := m.chat.View()
	idxPrompt := strings.Index(doneView, "❯ cek versi go")
	idxTool := strings.Index(doneView, "✓ Run  go version")
	idxOut := strings.Index(doneView, "⎿ go version go1.27.4")
	idxAns := strings.Index(doneView, "Go sudah terpasang")
	if idxPrompt < 0 || idxTool < 0 || idxOut < 0 || idxAns < 0 {
		t.Fatalf("missing expected timeline elements:\n%s", doneView)
	}
	if !(idxPrompt < idxTool && idxTool < idxOut && idxOut < idxAns) {
		t.Fatalf("expected order prompt < tool < output < answer, got indices (%d, %d, %d, %d)\n%s",
			idxPrompt, idxTool, idxOut, idxAns, doneView)
	}
}

func TestOwlBannerRendered(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})
	view := m.View()
	if !strings.Contains(view, "OWL-AGENT") || !strings.Contains(view, "▄███▄") || !strings.Contains(view, "▀") {
		t.Fatalf("expected OWL-AGENT, big wordmark, and half-block pixel owl in startup view:\n%s", view)
	}
	if strings.Contains(view, "H A N U M") {
		t.Fatalf("did not expect H A N U M in startup view:\n%s", view)
	}
}

func TestOwlPixelArtDimensions(t *testing.T) {
	for i, row := range owlPixelGrid {
		if len(row) != 24 {
			t.Fatalf("owlPixelGrid[%d] length = %d, want 24", i, len(row))
		}
	}
	themes := []Theme{
		NewTheme("dark", false),
		NewTheme("light", false),
		NewTheme("dark", true),
	}
	for _, th := range themes {
		art := renderOwlPixelArt(th)
		lines := strings.Split(art, "\n")
		if len(lines) != 10 {
			t.Fatalf("theme=%s noColor=%v: expected 10 lines, got %d", th.Name, th.NoColor, len(lines))
		}
		for i, line := range lines {
			if w := lipgloss.Width(line); w != 24 {
				t.Fatalf("theme=%s noColor=%v line %d width = %d, want 24", th.Name, th.NoColor, i, w)
			}
		}
	}
}

func TestMonochromeThemeAndGlamour(t *testing.T) {
	dark := NewTheme("dark", false)
	if !dark.IsMono {
		t.Fatalf("expected dark theme IsMono=true")
	}
	if dark.Accent != lipgloss.Color("#FFFFFF") || dark.Surface != lipgloss.Color("#141414") {
		t.Fatalf("unexpected dark mono colors: accent=%v surface=%v", dark.Accent, dark.Surface)
	}
	for _, c := range []lipgloss.Color{dark.Accent, dark.Secondary, dark.Success, dark.Warning, dark.Danger, dark.Muted, dark.Text, dark.Border, dark.Surface} {
		if c == lipgloss.Color("#38BDF8") || c == lipgloss.Color("#1E293B") {
			t.Fatalf("unexpected blue hex color %v in monochrome dark theme", c)
		}
	}

	mcDark := NewMarkdownCache(dark, 80)
	if mcDark.renderer != nil {
		t.Fatalf("expected nil glamour renderer before first Render (lazy init)")
	}
	outDark := mcDark.Render(1, "# Title\n\nSome **bold** and `code`.")
	if mcDark.renderer == nil {
		t.Fatalf("expected non-nil glamour renderer after first Render for mono-dark theme")
	}
	if !strings.Contains(outDark, "Title") || !strings.Contains(outDark, "bold") {
		t.Fatalf("unexpected mono-dark markdown render output: %q", outDark)
	}

	light := NewTheme("light", false)
	if !light.IsMono || !light.IsLight {
		t.Fatalf("expected light theme IsMono=true and IsLight=true")
	}
	mcLight := NewMarkdownCache(light, 80)
	outLight := mcLight.Render(1, "# Heading\n\nHello **world**.")
	if mcLight.renderer == nil {
		t.Fatalf("expected non-nil glamour renderer after Render for mono-light theme")
	}
	if !strings.Contains(outLight, "Heading") || !strings.Contains(outLight, "world") {
		t.Fatalf("unexpected mono-light markdown render output: %q", outLight)
	}
}

func TestAtFileAutocompleteDoesNotSubmit(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.input.SetFileIndex(&FileIndex{
		Root: "/tmp",
		Entries: []FileEntry{
			{RelPath: "cmd/owl/main.go"},
			{RelPath: "README.md"},
		},
	})

	for _, r := range "@main" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if !m.input.PopupOpen() || m.input.popupMode != popupFile {
		t.Fatalf("expected file popup open for @main, mode=%v", m.input.popupMode)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if b.LastInput.Text != "" {
		t.Fatalf("Enter on @ popup should insert tag, not submit prompt %q", b.LastInput.Text)
	}
	if !strings.Contains(m.input.Value(), "@cmd/owl/main.go ") {
		t.Fatalf("expected completed @file in input, got %q", m.input.Value())
	}
}

func TestPasteImageAndCopyReply(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.readClipImageFn = func(context.Context) (*AttachedImage, error) {
		return &AttachedImage{
			Label:      "clipboard.png",
			MimeType:   "image/png",
			Base64Data: "iVBORw0KGgo=",
			SizeBytes:  2048,
		}, nil
	}
	var copied string
	m.writeClipTextFn = func(_ context.Context, txt string) error {
		copied = txt
		return nil
	}

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if len(m.input.Attachments()) != 1 {
		t.Fatalf("expected 1 attached image after Ctrl+V, got %d", len(m.input.Attachments()))
	}
	if !strings.Contains(m.View(), "clipboard.png") {
		t.Fatalf("expected image attachment chip in view")
	}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected prompt send cmd with attached image")
	}
	if msg := cmd(); msg != nil {
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				if sub != nil {
					_ = sub()
				}
			}
		}
	}
	if len(b.LastInput.Images) != 1 || b.LastInput.Images[0].Base64Data != "iVBORw0KGgo=" {
		t.Fatalf("expected image in backend.Input, got %+v", b.LastInput)
	}

	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Ini gambar PNG valid."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/copy"})
	if copied != "Ini gambar PNG valid." {
		t.Fatalf("expected copied reply, got %q", copied)
	}
}

func TestShiftTabCyclesMode(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)

	entriesBefore := len(m.chat.entries)
	wantCycle := []string{"accept-edits", "plan", "auto", "default"}
	for _, want := range wantCycle {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
		if cmd == nil {
			t.Fatalf("expected cmd on Shift+Tab for target %s", want)
		}
		if m.header.Mode != want {
			t.Fatalf("expected optimistic header.Mode=%q, got %q", want, m.header.Mode)
		}
		msg := cmd()
		if b.ConfigSetID != "mode" || b.ConfigSetVal != want {
			t.Fatalf("expected SetMode(%s), got (%s, %s)", want, b.ConfigSetID, b.ConfigSetVal)
		}
		m.Update(msg)
		if m.header.Mode != want {
			t.Fatalf("expected header.Mode=%q after ConfigAppliedMsg, got %q", want, m.header.Mode)
		}
		if !strings.Contains(m.View(), want) {
			t.Fatalf("expected footer in View() to show active mode %q", want)
		}
	}
	if len(m.chat.entries) != entriesBefore {
		t.Fatalf("mode switch should not add chat entries: got %d, want %d", len(m.chat.entries), entriesBefore)
	}

	// Rapid double Shift+Tab: stale first response must not overwrite second mode.
	_, cmd1 := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab}) // -> accept-edits
	_, cmd2 := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab}) // -> plan
	if m.header.Mode != "plan" {
		t.Fatalf("expected header.Mode=plan after rapid double Shift+Tab, got %q", m.header.Mode)
	}
	m.Update(cmd1()) // stale seq
	if m.header.Mode != "plan" {
		t.Fatalf("stale ConfigAppliedMsg overwrote mode to %q, want plan", m.header.Mode)
	}
	m.Update(cmd2())
	if m.header.Mode != "plan" {
		t.Fatalf("expected header.Mode=plan after second response, got %q", m.header.Mode)
	}

	// Error rollback when matching current configSeq.
	prev := m.header.Mode
	_, errCmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if errCmd == nil {
		t.Fatal("expected cmd for Shift+Tab")
	}
	m.Update(ConfigAppliedMsg{
		Err:      errors.New("rpc failed"),
		Seq:      m.configSeq,
		ConfigID: "mode",
		PrevMode: backend.Mode(prev),
		ModeName: "Auto",
	})
	if m.header.Mode != prev {
		t.Fatalf("expected rollback to %q on error, got %q", prev, m.header.Mode)
	}
}

func TestChatScrollUpAndPreservePosition(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 22})

	for i := 0; i < 15; i++ {
		m.chat.AddUser("ubah file konfigurasi")
		m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Perubahan selesai pada modul."}})
		m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})
	}
	if !m.chat.vp.AtBottom() {
		t.Fatalf("expected viewport at bottom initially")
	}

	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	if !m.chat.IsScrolledUp() {
		t.Fatalf("expected IsScrolledUp()=true after mouse wheel up")
	}
	if !strings.Contains(m.View(), "↑") {
		t.Fatalf("expected scroll indicator ↑ in footer when scrolled up")
	}

	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "chunk baru"}})
	m.chat.SetSpinnerFrame("⠙")
	_, modeCmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if modeCmd != nil {
		m.Update(modeCmd())
	}
	if !m.chat.IsScrolledUp() {
		t.Fatalf("expected scroll position preserved while streaming/mode switching")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlEnd})
	if !m.chat.vp.AtBottom() {
		t.Fatalf("expected viewport at bottom after Ctrl+End")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.chat.IsScrolledUp() {
		t.Fatalf("expected Up arrow with empty input to scroll chat up")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlEnd})
	for _, r := range "cek" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.chat.IsScrolledUp() {
		t.Fatalf("expected Up arrow with single-line input to scroll chat up")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	for _, r := range "baris2" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlEnd})
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.chat.IsScrolledUp() {
		t.Fatalf("expected Up arrow inside multi-line input not to scroll chat")
	}
}

func TestDiffAndPlanProposalRendering(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})

	m.Update(BackendEventMsg{Event: backend.DiffEvent{
		Path: "internal/tui/app.go",
		Hunk: "@@ -1,2 +1,2 @@\n-oldLine()\n+newLine()",
	}})
	if !strings.Contains(m.chat.View(), "Δ Diff") || !strings.Contains(m.chat.View(), "+newLine()") {
		t.Fatalf("expected diff block in chat view:\n%s", m.chat.View())
	}

	m.Update(BackendEventMsg{Event: backend.PlanProposal{
		RequestID: "plan-1",
		Title:     "Refactor Plan",
		Plan:      "1. Extract interface\n2. Run tests",
	}})
	if m.modal.Kind != modalPlan {
		t.Fatalf("expected modalPlan active, got %v", m.modal.Kind)
	}
	if !strings.Contains(m.View(), "Plan Proposal") || !strings.Contains(m.View(), "Extract interface") {
		t.Fatalf("expected plan proposal content in modal view:\n%s", m.View())
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil {
		t.Fatal("expected plan decision cmd")
	}
	_ = cmd()
	if len(b.PermDecisions) != 1 || b.PermDecisions[0].RequestID != "plan-1" || b.PermDecisions[0].Decision.OptionID != "approve" {
		t.Fatalf("unexpected plan approval decision: %+v", b.PermDecisions)
	}

	// Esc on second PlanProposal sends Cancelled=true.
	m.Update(BackendEventMsg{Event: backend.PlanProposal{
		RequestID: "plan-2",
		Title:     "Second Plan",
		Plan:      "Step A",
	}})
	_, cancelCmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cancelCmd == nil {
		t.Fatal("expected cancel cmd on Esc")
	}
	_ = cancelCmd()
	if len(b.PermDecisions) != 2 || !b.PermDecisions[1].Decision.Cancelled {
		t.Fatalf("expected Cancelled=true on Esc, got %+v", b.PermDecisions)
	}
}

func TestAutoModeFirstPromptConfirmation(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)

	// Move to auto mode: default -> accept-edits -> plan -> auto
	for i := 0; i < 3; i++ {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
		m.Update(cmd())
	}
	if m.header.Mode != "auto" {
		t.Fatalf("expected auto mode, got %q", m.header.Mode)
	}

	// First prompt opens modalAutoConfirm without submitting.
	m.dispatchSubmit(submitAction{Submitted: true, Text: "hapus temp"})
	if m.modal.Kind != modalAutoConfirm {
		t.Fatalf("expected modalAutoConfirm, got %v", m.modal.Kind)
	}
	if b.LastInput.Text != "" {
		t.Fatalf("prompt should not be sent before confirmation")
	}

	// Reject ('n') reverts mode to default and drops prompt.
	_, revCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if revCmd != nil {
		m.Update(revCmd())
	}
	if m.header.Mode != "default" || m.modal.Active() || b.LastInput.Text != "" {
		t.Fatalf("expected revert to default & no prompt sent, mode=%q last=%q", m.header.Mode, b.LastInput.Text)
	}

	// Switch back to auto and confirm ('y').
	for i := 0; i < 3; i++ {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
		m.Update(cmd())
	}
	m.dispatchSubmit(submitAction{Submitted: true, Text: "lanjut auto"})
	_, sendCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if sendCmd == nil {
		t.Fatal("expected prompt send cmd after confirming auto mode")
	}
	if msg := sendCmd(); msg != nil {
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				if sub != nil {
					_ = sub()
				}
			}
		}
	}
	if !m.autoConfirmed || b.LastInput.Text != "lanjut auto" {
		t.Fatalf("expected autoConfirmed=true and prompt sent, got %v %q", m.autoConfirmed, b.LastInput.Text)
	}
}

func TestCapabilityGatingAndNilTokens(t *testing.T) {
	b := mock.New()
	b.ToolID = "claude"
	b.ToolName = "claude-cli"
	b.Caps = backend.Capabilities{
		Cancel: true,
		Modes:  false,
		Models: false,
		Usage:  false,
		Resume: false,
		Images: false,
	}
	b.State.Model = "claude-sonnet-5-5"
	m := newTestModel(b)

	// /usage shows neutral unsupported message (never 0).
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/usage"})
	if !m.modal.UsageUnsupported || !strings.Contains(m.View(), "tidak tersedia") {
		t.Fatalf("expected neutral unsupported usage modal:\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// /model opens read-only view.
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/model"})
	if !m.modal.ModelReadOnly || !strings.Contains(m.View(), "Model aktif") {
		t.Fatalf("expected read-only model modal:\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// Shift+Tab is no-op when Modes=false.
	_, modeCmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if modeCmd != nil {
		t.Fatalf("expected nil cmd on Shift+Tab when Modes=false")
	}

	// Nil TokenUsage must NOT render "in/out 0/0"; non-nil renders reported numbers.
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn", Usage: &backend.TokenUsage{}}})
	if strings.Contains(m.View(), "in/out") {
		t.Fatalf("nil token pointers must not render in/out 0/0:\n%s", m.View())
	}
	in, out := 120, 45
	m.Update(BackendEventMsg{Event: backend.TurnEnd{
		StopReason: "end_turn",
		Usage:      &backend.TokenUsage{Input: &in, Output: &out},
	}})
	if !strings.Contains(m.View(), "in/out 120/45") {
		t.Fatalf("expected reported in/out 120/45 in footer:\n%s", m.View())
	}
}

func TestStartupDetectionAndAIToolSwitch(t *testing.T) {
	mockAgy := mock.New()
	mockAgy.ToolID = "antigravity"
	mockAgy.ToolName = "antigravity-cli"
	mockClaude := mock.New()
	mockClaude.ToolID = "claude"
	mockClaude.ToolName = "claude-cli"

	// 1. Start with 0 ready tools -> manual install screen.
	m := NewModel(nil, RunConfig{
		Version: "0.1.0",
		CWD:     "/tmp",
		NoColor: true,
		Config:  config.Config{Theme: "dark"},
		DetectFn: func(context.Context) []detect.ToolStatus {
			return []detect.ToolStatus{
				{ID: "antigravity", Name: "antigravity-cli", Status: detect.StatusMissing, InstallHint: "pasang agy"},
				{ID: "claude", Name: "claude-cli", Status: detect.StatusMissing, InstallHint: "pasang claude"},
			}
		},
		BackendFactory: func(_ context.Context, id string) (backend.Backend, backend.SessionState, string, error) {
			if id == "claude" {
				return mockClaude, mockClaude.State, "", nil
			}
			return mockAgy, mockAgy.State, "", nil
		},
	})
	m.saveConfigFn = func(string, config.Config) error { return nil }
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})
	if !m.checkingTools || !strings.Contains(m.View(), "checking...") {
		t.Fatalf("expected checking... on startup before detection completes")
	}

	m.Update(ToolsDetectedMsg{
		Initial: true,
		Statuses: []detect.ToolStatus{
			{ID: "antigravity", Name: "antigravity-cli", Status: detect.StatusMissing, InstallHint: "pasang agy"},
			{ID: "claude", Name: "claude-cli", Status: detect.StatusMissing, InstallHint: "pasang claude"},
		},
	})
	if !m.noReadyTool || !strings.Contains(m.View(), "Setup Required") || !strings.Contains(m.View(), "pasang agy") {
		t.Fatalf("expected manual install screen when 0 tools ready:\n%s", m.View())
	}

	// Regular prompt blocked while no ready tool.
	if cmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "halo"}); cmd != nil {
		t.Fatalf("expected regular prompt blocked when noReadyTool=true")
	}

	// 2. Refresh via /ai-tool where both tools become ready, select claude, switch cleanly.
	m.detectFn = func(context.Context) []detect.ToolStatus {
		return []detect.ToolStatus{
			{ID: "antigravity", Name: "antigravity-cli", Status: detect.StatusReady, Version: "1.5.25"},
			{ID: "claude", Name: "claude-cli", Status: detect.StatusReady, Version: "2.1.0"},
		}
	}
	rcmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "/ai-tool"})
	if rcmd == nil {
		t.Fatal("expected /ai-tool refresh cmd")
	}
	m.Update(rcmd())
	if m.modal.Kind != modalAITool || !strings.Contains(m.View(), "claude-cli") {
		t.Fatalf("expected modalAITool with statuses:\n%s", m.View())
	}

	// Select second item ("claude") -> Enter -> switches backend.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, swCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if swCmd == nil {
		t.Fatal("expected backend switch cmd")
	}
	m.Update(swCmd())
	if m.activeToolID != "claude" || m.noReadyTool || !strings.Contains(m.View(), "claude-cli") {
		t.Fatalf("expected activeToolID=claude after switch, got %q noReady=%v", m.activeToolID, m.noReadyTool)
	}

	// Switch blocked during active streaming turn.
	m.streaming = true
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/ai-tool"})
	_, blockedCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if blockedCmd != nil {
		t.Fatalf("expected backend switch blocked while streaming")
	}
}

func TestStartupTimeoutFallbackAndManualSelection(t *testing.T) {
	mockAgy := mock.New()
	mockAgy.ToolID = "antigravity"
	mockAgy.ToolName = "antigravity-cli"
	mockAgy.ToolVersion = "1.5.25"

	var switchedTo string
	m := NewModel(nil, RunConfig{
		Version: "0.1.0",
		CWD:     "/tmp",
		NoColor: true,
		Config:  config.Config{Theme: "dark"},
		DetectFn: func(context.Context) []detect.ToolStatus {
			return []detect.ToolStatus{
				{ID: "antigravity", Name: "antigravity-cli", Status: detect.StatusTimeout, BinPath: "/usr/local/bin/agy", Version: "1.5.25"},
				{ID: "claude", Name: "claude-cli", Status: detect.StatusMissing},
			}
		},
		BackendFactory: func(_ context.Context, id string) (backend.Backend, backend.SessionState, string, error) {
			switchedTo = id
			return mockAgy, mockAgy.State, "", nil
		},
	})
	m.saveConfigFn = func(string, config.Config) error { return nil }
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})

	// 1. Startup auto-falls back to installed StatusTimeout tool when nothing is StatusReady.
	_, swCmd := m.Update(ToolsDetectedMsg{
		Initial: true,
		Statuses: []detect.ToolStatus{
			{ID: "antigravity", Name: "antigravity-cli", Status: detect.StatusTimeout, BinPath: "/usr/local/bin/agy", Version: "1.5.25"},
			{ID: "claude", Name: "claude-cli", Status: detect.StatusMissing},
		},
	})
	if swCmd == nil {
		t.Fatal("expected fallback switch cmd when agy timed out but BinPath is set")
	}
	m.Update(swCmd())
	if switchedTo != "antigravity" || m.activeToolID != "antigravity" || m.noReadyTool {
		t.Fatalf("expected fallback to antigravity, switchedTo=%q active=%q noReady=%v", switchedTo, m.activeToolID, m.noReadyTool)
	}
	if m.toolStatuses[0].Status != detect.StatusReady || m.toolStatuses[0].Message != "ready" {
		t.Fatalf("expected toolStatuses[0] updated to ready after switch, got %+v", m.toolStatuses[0])
	}

	// 2. Manual selection of StatusTimeout tool in /ai-tool modal is allowed when Selectable().
	m.activeToolID = "claude"
	m.modal = ModalState{
		Kind:         modalAITool,
		ActiveToolID: "claude",
		ToolStatuses: []detect.ToolStatus{
			{ID: "antigravity", Name: "antigravity-cli", Status: detect.StatusTimeout, BinPath: "/usr/local/bin/agy"},
			{ID: "claude", Name: "claude-cli", Status: detect.StatusReady, BinPath: "/usr/local/bin/claude"},
		},
	}
	if !strings.Contains(m.View(), "Tekan Enter untuk tetap mencoba") {
		t.Fatalf("expected timeout selection hint in /ai-tool modal:\n%s", m.View())
	}
	_, manualCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if manualCmd == nil {
		t.Fatal("expected manual selection of StatusTimeout tool with BinPath to start switch")
	}
	switchedTo = ""
	m.Update(manualCmd())
	if switchedTo != "antigravity" {
		t.Fatalf("expected manual switch to antigravity, got %q", switchedTo)
	}
}

func TestProcessGroupAndAssistantOutputPolish(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.cwd = "/workspace/proj"
	m.chat.SetCWD("/workspace/proj")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	// Turn 1
	m.dispatchSubmit(submitAction{Submitted: true, Text: "inspect file"})
	m.Update(BackendEventMsg{Event: backend.ThoughtDelta{Text: "**Checking** `main.go`"}})
	m.Update(BackendEventMsg{Event: backend.ToolCallEvent{
		ToolCallID: "t1",
		Name:       "read_file",
		Title:      "/workspace/proj/cmd/owl/main.go",
		Status:     "completed",
		Output:     "\x1b[32mline1\x1b[0m\nline2\nline3\nline4\nline5",
	}})
	m.Update(BackendEventMsg{Event: backend.DiffEvent{
		Path: "/workspace/proj/cmd/owl/main.go",
		Hunk: "@@ edit @@\n-oldCall()\n+newCallA()\n+newCallB()",
	}})
	in, out := 100, 25
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Hasil analisa selesai."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{
		StopReason: "end_turn",
		Usage:      &backend.TokenUsage{Input: &in, Output: &out},
	}})

	// Turn 2 to verify turn separator divider
	m.dispatchSubmit(submitAction{Submitted: true, Text: "cek kedua"})
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Siap."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	view := m.chat.View()
	for _, want := range []string{
		"  ❯ inspect file",
		"    ╭─ Proses · 3 langkah",
		"    │ ",
		"    ╰─",
		"✓ Thought  Checking main.go",
		"✓ Read  cmd/owl/main.go",
		"Δ Diff  cmd/owl/main.go  +2 -1",
		"⎿ line1",
		"… (+2 baris lagi)",
		"  ● Owl",
		"    Hasil analisa selesai.",
		"100/25 tok",
		"────────",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in polished chat view:\n%s", want, view)
		}
	}
	if strings.Contains(view, "\x1b[32m") || strings.Contains(view, "/workspace/proj/cmd") {
		t.Fatalf("expected ANSI codes stripped and cwd prefix shortened in view:\n%s", view)
	}
}

func runBatchCmd(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if msg := cmd(); msg != nil {
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				if sub != nil {
					_ = sub()
				}
			}
		}
	}
}

func TestAllMdKnowledgeInjectionAndRulesModal(t *testing.T) {
	ws := t.TempDir()
	allMdDir := filepath.Join(ws, "all-md")
	if err := os.MkdirAll(allMdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rulePath := filepath.Join(allMdDir, "01-anti-halusinasi.md")
	if err := os.WriteFile(rulePath, []byte("# Anti Halusinasi\nJangan mengarang."), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())

	b := mock.New()
	st := b.State
	st.Models = b.Models
	st.Thinking = b.Thinking
	st.SupportedMode = b.Caps.SupportedModes

	m := NewModel(b, RunConfig{
		Version:        "0.1.0",
		CWD:            ws,
		NoColor:        true,
		Config:         config.Config{Theme: "dark"},
		InitialSession: &st,
	})
	m.saveConfigFn = func(string, config.Config) error { return nil }
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})

	if len(m.knowledge.Docs) != 1 || m.header.RulesCount != 1 {
		t.Fatalf("expected 1 loaded all-md doc, got docs=%d header=%d", len(m.knowledge.Docs), m.header.RulesCount)
	}

	// 1. First prompt injects <owl_knowledge_rules>, user viewport remains clean.
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "cek kode"}))
	if !strings.Contains(b.LastInput.SystemContext, "<owl_knowledge_rules>") || !strings.Contains(b.LastInput.SystemContext, "Jangan mengarang.") {
		t.Fatalf("expected SystemContext injected on first prompt, got %q", b.LastInput.SystemContext)
	}
	if strings.Contains(m.chat.View(), "<owl_knowledge_rules>") {
		t.Fatalf("user chat viewport must not display raw <owl_knowledge_rules>")
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 2. Second prompt in same session with unchanged all-md skips re-injection.
	b.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "cek lagi"}))
	if b.LastInput.SystemContext != "" {
		t.Fatalf("expected empty SystemContext on unchanged second prompt, got %q", b.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 3. Editing all-md file triggers automatic re-injection on next prompt.
	if err := os.WriteFile(rulePath, []byte("# Anti Halusinasi\nJangan mengarang sama sekali."), 0o644); err != nil {
		t.Fatal(err)
	}
	b.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "cek ketiga"}))
	if !strings.Contains(b.LastInput.SystemContext, "Jangan mengarang sama sekali.") {
		t.Fatalf("expected updated rule re-injected after file edit, got %q", b.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 4. Agent slash command skips SystemContext injection.
	m.reg.SetAgentCommands([]backend.Command{{Name: "plan", Description: "Plan", Source: "agy"}})
	b.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "/plan buat fitur"}))
	if b.LastInput.SystemContext != "" {
		t.Fatalf("expected agent slash command to skip SystemContext, got %q", b.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 5. /clear creates a new session and re-injects rules.
	ccmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "/clear"})
	b.NewSessCalls = 0
	b.State.SessionID = "sess-2"
	m.Update(ccmd())
	b.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "sesi baru"}))
	if !strings.Contains(b.LastInput.SystemContext, "<owl_knowledge_rules>") {
		t.Fatalf("expected SystemContext re-injected after /clear, got %q", b.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 6. Switching backend (agy -> claude) clears injected hash and injects into new backend.
	b2 := mock.New()
	b2.ToolID = "claude"
	b2.ToolName = "claude-cli"
	b2.State.SessionID = "claude-1"
	m.Update(BackendSwitchedMsg{Backend: b2, State: b2.State, ToolID: "claude"})
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "halo claude"}))
	if !strings.Contains(b2.LastInput.SystemContext, "<owl_knowledge_rules>") {
		t.Fatalf("expected SystemContext injected on switched claude backend, got %q", b2.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 7. /all-md modal: import, select single file, switch back to All Aktif, delete, and toggle off.
	extDir := t.TempDir()
	extRule := filepath.Join(extDir, "02-custom.md")
	if err := os.WriteFile(extRule, []byte("# Custom Rule\nAturan baru."), 0o644); err != nil {
		t.Fatal(err)
	}

	m.dispatchSubmit(submitAction{Submitted: true, Text: "/all-md"})
	if m.modal.Kind != modalAllMD {
		t.Fatalf("expected modalAllMD, got %v", m.modal.Kind)
	}
	modalView := m.View()
	if !strings.Contains(modalView, "All Aktif") || !strings.Contains(modalView, "01-anti-halusinasi.md") {
		t.Fatalf("expected All Aktif & loaded rule in /all-md modal:\n%s", modalView)
	}

	// Import 02-custom.md interactively via 'i'
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	for _, r := range extRule {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.allKnowledge.Docs) != 2 || !strings.Contains(m.View(), "02-custom.md") {
		t.Fatalf("expected 02-custom.md imported into all-md, docs=%d view:\n%s", len(m.allKnowledge.Docs), m.View())
	}

	// Select only 02-custom.md via Enter on that row
	// Currently SelIdx points to 02-custom.md (row 2). Press Enter to activate only 02-custom.md.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.allMDMode != "selected" || len(m.knowledge.Docs) != 1 || m.knowledge.Docs[0].RelPath != "02-custom.md" {
		t.Fatalf("expected only 02-custom.md active after Enter, mode=%q docs=%+v", m.allMDMode, m.knowledge.Docs)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	b2.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "cek pilih satu"}))
	if !strings.Contains(b2.LastInput.SystemContext, "Aturan baru.") || strings.Contains(b2.LastInput.SystemContext, "Jangan mengarang") {
		t.Fatalf("expected only selected 02-custom.md in SystemContext, got %q", b2.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// Re-open via /rules alias, switch back to All Aktif (row 0), then delete 02-custom.md via 'd' + 'y'
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/rules"})
	if m.modal.Kind != modalAllMD {
		t.Fatalf("expected /rules alias to open modalAllMD")
	}
	m.modal.SelIdx = 0
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.allMDMode != "all" || len(m.knowledge.Docs) != 2 {
		t.Fatalf("expected All Aktif with 2 docs, mode=%q len=%d", m.allMDMode, len(m.knowledge.Docs))
	}

	m.modal.SelIdx = 2 // 02-custom.md
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if len(m.allKnowledge.Docs) != 1 {
		t.Fatalf("expected 02-custom.md deleted, got %d docs", len(m.allKnowledge.Docs))
	}

	// Toggle off via 't'
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if m.isAllMDEnabled() || !strings.Contains(m.View(), "Nonaktif") {
		t.Fatalf("expected all-md toggled off after 't':\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal.Active() {
		t.Fatalf("expected modal closed after Esc")
	}

	b2.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "saat nonaktif"}))
	if b2.LastInput.SystemContext != "" {
		t.Fatalf("expected no SystemContext when rules disabled, got %q", b2.LastInput.SystemContext)
	}

	// 8. CLI subcommands /all-md import & /all-md delete
	extRule2 := filepath.Join(extDir, "03-subcmd.md")
	if err := os.WriteFile(extRule2, []byte("# Subcmd\nImported via command."), 0o644); err != nil {
		t.Fatal(err)
	}
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/all-md import " + extRule2})
	if len(m.allKnowledge.Docs) != 2 {
		t.Fatalf("expected 2 docs after /all-md import subcommand, got %d", len(m.allKnowledge.Docs))
	}
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/all-md delete 03-subcmd.md"})
	if len(m.allKnowledge.Docs) != 1 {
		t.Fatalf("expected 1 doc after /all-md delete subcommand, got %d", len(m.allKnowledge.Docs))
	}
}

func TestCrossToolSwitchMemoryFullAndDelta(t *testing.T) {
	ws := t.TempDir()
	allMdDir := filepath.Join(ws, "all-md")
	if err := os.MkdirAll(allMdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allMdDir, "01-rule.md"), []byte("# Rule\nVerifikasi fakta."), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	persistDir := filepath.Join(t.TempDir(), "handoff")

	bAgy := mock.New()
	bAgy.ToolID = "antigravity"
	bAgy.ToolName = "antigravity-cli"
	bAgy.State.SessionID = "agy-1"

	bClaude := mock.New()
	bClaude.ToolID = "claude"
	bClaude.ToolName = "claude-cli"
	bClaude.State.SessionID = "claude-1"

	var resumedIDs []backend.SessionID
	memCfg := memory.Config{
		Enabled:                  true,
		MaxHandoffBytes:          8192,
		PreserveChatViewOnSwitch: true,
		PersistOnExit:            false,
		PersistTTLDays:           7,
		UseGit:                   false,
		ResumeNative:             true,
	}

	m := NewModel(bAgy, RunConfig{
		Version:          "0.1.0",
		CWD:              ws,
		NoColor:          true,
		Config:           config.Config{Theme: "dark"},
		MemoryConfig:     memCfg,
		MemoryPersistDir: persistDir,
		InitialSession:   &bAgy.State,
		SwitchBackendFactory: func(_ context.Context, toolID string, resumeID backend.SessionID, silent bool) (backend.Backend, backend.SessionState, bool, string, error) {
			resumedIDs = append(resumedIDs, resumeID)
			if toolID == "claude" {
				return bClaude, bClaude.State, false, "", nil
			}
			// Returning to antigravity resumes native agy-1 silently
			bAgy2 := mock.New()
			bAgy2.ToolID = "antigravity"
			bAgy2.ToolName = "antigravity-cli"
			bAgy2.State.SessionID = resumeID
			return bAgy2, bAgy2.State, resumeID != "", "", nil
		},
	})
	m.saveConfigFn = func(string, config.Config) error { return nil }
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})

	// 1. Two turns + DiffEvent + PlanEvent on antigravity
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "bangun fitur handoff"}))
	m.Update(BackendEventMsg{Event: backend.PlanEvent{Items: []backend.PlanItem{
		{Text: "Buat memory.Store", Status: "done"},
		{Text: "Tes switch ke claude", Status: "in_progress"},
	}}})
	m.Update(BackendEventMsg{Event: backend.DiffEvent{Path: "internal/memory/store.go", Hunk: "@@ new file @@\n+package memory"}})
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Store siap. Langkah berikutnya: switch ke claude."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "cek detail store"}))
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Semua field sudah lengkap."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 2. Switch to claude (fresh session -> full handoff)
	m.Update(m.switchBackendCmd("claude")())
	if m.activeToolID != "claude" {
		t.Fatalf("expected activeToolID=claude, got %q", m.activeToolID)
	}
	viewAfterSwitch := m.View()
	if !strings.Contains(viewAfterSwitch, "bangun fitur handoff") || !strings.Contains(viewAfterSwitch, "handoff:full") {
		t.Fatalf("expected preserved chat view + handoff:full footer badge:\n%s", viewAfterSwitch)
	}

	// 3. Prompt #1 on claude injects <owl_knowledge_rules> + <owl_handoff_memory mode="full">
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "lanjutkan di claude"}))
	if !strings.Contains(bClaude.LastInput.SystemContext, "<owl_knowledge_rules>") ||
		!strings.Contains(bClaude.LastInput.SystemContext, `<owl_handoff_memory mode="full"`) ||
		!strings.Contains(bClaude.LastInput.SystemContext, "Buat memory.Store") ||
		!strings.Contains(bClaude.LastInput.SystemContext, "internal/memory/store.go") {
		t.Fatalf("expected all-md + full handoff in claude prompt #1 SystemContext:\n%s", bClaude.LastInput.SystemContext)
	}
	if strings.Contains(m.chat.View(), "<owl_handoff_memory") {
		t.Fatalf("user chat view must not display raw XML handoff")
	}

	// Cancelled TurnEnd must keep handoff pending for the next prompt!
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "cancelled"}})
	bClaude.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "coba lagi setelah cancel"}))
	if !strings.Contains(bClaude.LastInput.SystemContext, `<owl_handoff_memory mode="full"`) {
		t.Fatalf("expected handoff retried after cancelled TurnEnd, got:\n%s", bClaude.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Dipahami, lanjut di claude."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 4. Prompt #2 on claude omits <owl_handoff_memory>
	bClaude.LastInput = backend.Input{}
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "turn kedua claude"}))
	if strings.Contains(bClaude.LastInput.SystemContext, "<owl_handoff_memory") {
		t.Fatalf("expected no duplicate handoff on claude prompt #2, got:\n%s", bClaude.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TextDelta{Text: "Progress claude selesai."}})
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 5. Switch back to antigravity with native resume -> mode="delta"
	swMsg := m.switchBackendCmd("antigravity")().(BackendSwitchedMsg)
	m.Update(swMsg)
	if len(resumedIDs) < 2 || resumedIDs[1] != "agy-1" || !swMsg.ResumedNative {
		t.Fatalf("expected native resume of agy-1, resumedIDs=%+v msg=%+v", resumedIDs, swMsg)
	}
	bAgyResumed := swMsg.Backend.(*mock.Mock)
	runBatchCmd(m.dispatchSubmit(submitAction{Submitted: true, Text: "cek progres dari claude"}))
	if !strings.Contains(bAgyResumed.LastInput.SystemContext, `<owl_handoff_memory mode="delta"`) {
		t.Fatalf("expected delta handoff on resumed antigravity:\n%s", bAgyResumed.LastInput.SystemContext)
	}
	if strings.Contains(bAgyResumed.LastInput.SystemContext, "<owl_knowledge_rules>") {
		t.Fatalf("unchanged all-md should not be re-injected on resumed session:\n%s", bAgyResumed.LastInput.SystemContext)
	}
	if strings.Contains(bAgyResumed.LastInput.SystemContext, "cek detail store") || !strings.Contains(bAgyResumed.LastInput.SystemContext, "turn kedua claude") {
		t.Fatalf("expected delta to contain only claude turns, not old agy turn:\n%s", bAgyResumed.LastInput.SystemContext)
	}
	m.Update(BackendEventMsg{Event: backend.TurnEnd{StopReason: "end_turn"}})

	// 6. /memory modal, pin, preview, toggle, /memory goal, /clear
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/memory"})
	if m.modal.Kind != modalMemory || !strings.Contains(m.View(), "Cross-Tool Switch Memory") {
		t.Fatalf("expected modalMemory active:\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	for _, r := range "Pin penting" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	if !strings.Contains(m.View(), "Preview Handoff Payload") {
		t.Fatalf("expected memory preview view:\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if m.memory.Enabled() {
		t.Fatal("expected memory toggled off via 't'")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	m.dispatchSubmit(submitAction{Submitted: true, Text: "/memory goal Tujuan Baru"})
	if m.memory.Goal() != "Tujuan Baru" {
		t.Fatalf("expected /memory goal updated, got %q", m.memory.Goal())
	}

	ccmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "/clear"})
	m.Update(ccmd())
	if m.memory.Goal() != "" || m.memory.NeedsHandoff("claude") {
		t.Fatalf("expected /clear to reset memory")
	}

	if _, err := os.Stat(persistDir); !os.IsNotExist(err) {
		t.Fatalf("expected 0 persist files when PersistOnExit=false")
	}
}

func TestNineRouterModalInactiveAndActive(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})

	// Open /9router in inactive state (simulated snapshot)
	for _, r := range "/9" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m.input.popupMode != popupSlash || len(m.input.suggestions) == 0 || m.input.suggestions[0].Name != "9router" {
		t.Fatalf("expected /9 autocomplete to suggest 9router, got mode=%v suggestions=%+v", m.input.popupMode, m.input.suggestions)
	}
	m.input.Reset()

	m.dispatchSubmit(submitAction{Submitted: true, Text: "/9router"})
	if m.modal.Kind != modalNineRouter {
		t.Fatalf("expected modalNineRouter, got %v", m.modal.Kind)
	}
	m.modal.NineRouter = ninerouter.Snapshot{
		Installed: true,
		Status:    ninerouter.StatusInactive,
		Port:      20128,
		Version:   "0.5.119",
		ServerURL: "http://localhost:20128",
	}
	viewInactive := m.View()
	if !strings.Contains(viewInactive, "Activate 9Router") || !strings.Contains(viewInactive, "────") {
		t.Fatalf("expected Activate button and divider line in inactive view:\n%s", viewInactive)
	}

	// Transition to active state with update available
	m.Update(NineRouterStateMsg{
		Snapshot: ninerouter.Snapshot{
			Installed:     true,
			Status:        ninerouter.StatusActive,
			Port:          20128,
			Version:       "0.5.119",
			LatestVersion: "0.5.128",
			ServerURL:     "http://localhost:20128",
			DashboardURL:  "http://localhost:20128/dashboard",
			Logs:          []string{"🚀 9router v0.5.119", "Server: http://localhost:20128"},
		},
		Notice: "9Router activated.",
	})
	viewActive := m.View()
	for _, want := range []string{
		"Active",
		"Deactivate 9Router",
		"────",
		"Choose Interface (v0.5.119)",
		"http://localhost:20128",
		"Update to v0.5.128 (current: v0.5.119)",
		"Web UI (Open in Browser)",
		"Terminal UI (Interactive CLI)",
		"Hide to Tray (Background)",
		"Exit",
	} {
		if !strings.Contains(viewActive, want) {
			t.Fatalf("expected %q in active /9router view:\n%s", want, viewActive)
		}
	}
	if strings.Contains(viewActive, "Terminal output:") {
		t.Fatalf("did not expect Terminal output section in active /9router view:\n%s", viewActive)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	banner := m.View()
	if !strings.Contains(banner, "● Active (:20128)") {
		t.Fatalf("expected 9Router active status in welcome banner:\n%s", banner)
	}

	// Move down into Choose Interface menu -> Hide to Tray closes modal with system message
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/9router"})
	m.modal.NineRouter = ninerouter.Snapshot{
		Installed:     true,
		Status:        ninerouter.StatusActive,
		Port:          20128,
		Version:       "0.5.119",
		LatestVersion: "0.5.128",
		ServerURL:     "http://localhost:20128",
		DashboardURL:  "http://localhost:20128/dashboard",
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // Update
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // Web UI
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // Terminal UI
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // Hide to Tray
	if m.modal.SelIdx != 4 {
		t.Fatalf("expected SelIdx=4 on Hide to Tray, got %d", m.modal.SelIdx)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal.Active() {
		t.Fatal("expected Hide to Tray to close modal")
	}
}

func TestWelcomeBannerShowsToolTokensNineRouter(t *testing.T) {
	b := mock.New()
	b.ToolID = "antigravity"
	b.ToolName = "antigravity"
	m := newTestModel(b)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})

	in1, out1 := 1500, 300
	ctxUsed, ctxSize := 17000, 1000000
	m.Update(BackendEventMsg{Event: backend.TurnEnd{
		StopReason: "end_turn",
		Usage:      &backend.TokenUsage{Input: &in1, Output: &out1, ContextUsed: &ctxUsed, ContextSize: &ctxSize},
	}})
	view := m.View()
	for _, want := range []string{"Tool", "antigravity", "Tokens", "in 1.5K / out 300 (1%)", "9Router", "○ Inactive", "| antigravity |", "in/out 1.5K/300"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in welcome banner:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Shortcuts") {
		t.Fatalf("did not expect Shortcuts section in welcome banner:\n%s", view)
	}

	b2 := mock.New()
	b2.ToolID = "claude"
	b2.ToolName = "claude-cli"
	m.Update(BackendSwitchedMsg{Backend: b2, State: b2.State, ToolID: "claude"})
	switchedView := m.View()
	if !strings.Contains(switchedView, "claude-cli") {
		t.Fatalf("expected switched tool claude-cli in welcome banner:\n%s", switchedView)
	}
}

func TestExitStopsActiveNineRouter(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	calls := 0
	m.nineRouter = ninerouter.NewIsolatedManager(
		func(string) (string, error) { return "/usr/local/bin/9router", nil },
		func(int) bool {
			calls++
			return calls <= 2
		},
	)
	if snap := m.nineRouter.Probe(); snap.Status != ninerouter.StatusActive {
		t.Fatalf("expected active before /exit, got %v", snap.Status)
	}

	cmd := m.dispatchSubmit(submitAction{Submitted: true, Text: "/exit"})
	if cmd == nil {
		t.Fatal("expected quit cmd from /exit")
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg, got %T", msg)
	}
	if snap := m.nineRouter.Snapshot(); snap.Status != ninerouter.StatusInactive {
		t.Fatalf("expected 9router inactive after /exit, got %v", snap.Status)
	}
}

func TestResponsiveSmallAndLargeTerminal(t *testing.T) {
	sizes := []struct {
		w int
		h int
	}{
		{32, 12},
		{52, 18},
		{76, 24},
		{120, 36},
	}

	for _, sz := range sizes {
		b := mock.New()
		m := newTestModel(b)
		m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})

		assertFitsBounds := func(label, view string) {
			t.Helper()
			lines := strings.Split(view, "\n")
			if len(lines) > sz.h {
				t.Fatalf("%s at %dx%d overflowed height: got %d lines\n%s", label, sz.w, sz.h, len(lines), view)
			}
			for i, line := range lines {
				if lw := lipgloss.Width(line); lw > sz.w {
					t.Fatalf("%s at %dx%d line %d overflowed width: %d > %d (%q)", label, sz.w, sz.h, i, lw, sz.w, line)
				}
			}
		}

		// 1. Main view + banner
		assertFitsBounds("banner", m.View())

		// 2. Slash popup open
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
		assertFitsBounds("slash-popup", m.View())
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		m.input.Reset()

		// 3. /help modal
		m.dispatchSubmit(submitAction{Submitted: true, Text: "/help"})
		assertFitsBounds("modal-help", m.View())
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})

		// 4. /9router active modal
		m.dispatchSubmit(submitAction{Submitted: true, Text: "/9router"})
		m.modal.NineRouter = ninerouter.Snapshot{
			Installed:     true,
			Status:        ninerouter.StatusActive,
			Port:          20128,
			Version:       "0.5.119",
			LatestVersion: "0.5.128",
			ServerURL:     "http://localhost:20128",
			DashboardURL:  "http://localhost:20128/dashboard",
		}
		assertFitsBounds("modal-9router", m.View())
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	}
}
