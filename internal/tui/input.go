package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"owl-agent/internal/commands"
)

const fileIndexTTL = 30 * time.Second

type popupKind int

const (
	popupNone popupKind = iota
	popupSlash
	popupFile
)

// InputModel manages the prompt textarea, "/" and "@" autocomplete popups,
// and attached clipboard/file images.
type InputModel struct {
	ta              textarea.Model
	reg             *commands.Registry
	fileIndex       *FileIndex
	fileIndexing    bool
	suggestions     []commands.Entry
	fileSuggestions []FileEntry
	popupMode       popupKind
	atStart         int
	selIdx          int
	pickedSrc       commands.Source
	pickedName      string
	attachments     []AttachedImage
	width           int
	maxPopupRows    int
	theme           Theme
}

func NewInputModel(theme Theme, reg *commands.Registry, width int) InputModel {
	ta := textarea.New()
	ta.Placeholder = "Ketik prompt, @file untuk tag file, Ctrl+V paste gambar, '/' command..."
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetPromptFunc(2, func(lineIdx int) string {
		if lineIdx == 0 {
			return "❯ "
		}
		return "  "
	})
	ta.SetHeight(1)
	if width < 20 {
		width = 20
	}
	ta.SetWidth(maxInt(16, width-6))
	applyTextareaTheme(&ta, theme)
	ta.Focus()

	return InputModel{
		ta:    ta,
		reg:   reg,
		width: width,
		theme: theme,
	}
}

func applyTextareaTheme(ta *textarea.Model, theme Theme) {
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.BlurredStyle.CursorLine = lipgloss.NewStyle()
	if theme.NoColor {
		ta.FocusedStyle.Prompt = lipgloss.NewStyle().Bold(true)
		ta.BlurredStyle.Prompt = lipgloss.NewStyle()
		return
	}
	ta.FocusedStyle.Prompt = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true)
	ta.BlurredStyle.Prompt = lipgloss.NewStyle().Foreground(theme.Muted)
}

func (m *InputModel) SetFileIndex(idx *FileIndex) {
	m.fileIndex = idx
	m.fileIndexing = false
}

func (m *InputModel) SetFileIndexing(v bool) {
	m.fileIndexing = v
}

func (m *InputModel) InvalidateFileIndex() {
	m.fileIndex = nil
	m.fileIndexing = false
}

func (m *InputModel) NeedsFileIndex(cwd string) bool {
	if cwd == "" || m.fileIndexing {
		return false
	}
	if _, _, ok := ActiveAtToken(m.ta.Value()); !ok {
		return false
	}
	if m.fileIndex == nil || m.fileIndex.Root != cwd {
		return true
	}
	if !m.fileIndex.BuiltAt.IsZero() && time.Since(m.fileIndex.BuiltAt) > fileIndexTTL {
		return true
	}
	return false
}

func (m *InputModel) RefreshFileIndex(cwd string) {
	m.fileIndex = NewFileIndex(cwd)
	m.fileIndexing = false
}

func (m *InputModel) AddAttachment(img AttachedImage) {
	m.attachments = append(m.attachments, img)
}

func (m *InputModel) ClearAttachments() int {
	n := len(m.attachments)
	m.attachments = nil
	return n
}

func (m *InputModel) Attachments() []AttachedImage {
	return m.attachments
}

func (m *InputModel) InsertText(s string) {
	m.ta.InsertString(s)
	m.syncHeight()
	m.RefreshSuggestions()
}

func (m *InputModel) syncHeight() {
	lines := strings.Count(m.ta.Value(), "\n") + 1
	if lines < 1 {
		lines = 1
	}
	if lines > 5 {
		lines = 5
	}
	if m.ta.Height() != lines {
		m.ta.SetHeight(lines)
	}
}

func (m *InputModel) SetWidth(width int) {
	if width < 14 {
		width = 14
	}
	m.width = width
	m.ta.SetWidth(maxInt(6, width-6))
}

func (m *InputModel) SetMaxPopupRows(n int) {
	if n < 2 {
		n = 2
	}
	if n > 7 {
		n = 7
	}
	m.maxPopupRows = n
}

func (m *InputModel) SetTheme(theme Theme) {
	m.theme = theme
	applyTextareaTheme(&m.ta, theme)
}

func (m *InputModel) Value() string {
	return m.ta.Value()
}

func (m *InputModel) Reset() {
	m.ta.Reset()
	m.ta.SetHeight(1)
	m.popupMode = popupNone
	m.suggestions = nil
	m.fileSuggestions = nil
	m.selIdx = 0
	m.pickedSrc = ""
	m.pickedName = ""
	m.attachments = nil
}

func (m *InputModel) PopupOpen() bool {
	return (m.popupMode == popupSlash && len(m.suggestions) > 0) ||
		(m.popupMode == popupFile && (len(m.fileSuggestions) > 0 || m.fileIndexing))
}

func (m *InputModel) ClosePopup() {
	m.popupMode = popupNone
}

func (m *InputModel) RefreshSuggestions() {
	val := m.ta.Value()

	// 1. Check @file token first.
	if start, query, ok := ActiveAtToken(val); ok {
		if m.fileIndex != nil {
			matches := m.fileIndex.Suggest(query, 8)
			if len(matches) > 0 {
				m.popupMode = popupFile
				m.atStart = start
				m.fileSuggestions = matches
				m.suggestions = nil
				if m.selIdx >= len(m.fileSuggestions) {
					m.selIdx = 0
				}
				return
			}
		} else if m.fileIndexing {
			m.popupMode = popupFile
			m.atStart = start
			m.fileSuggestions = nil
			m.suggestions = nil
			m.selIdx = 0
			return
		}
	}

	// 2. Otherwise check leading / command.
	if !strings.HasPrefix(val, "/") || strings.Contains(val, "\n") || strings.Contains(val, " ") {
		m.popupMode = popupNone
		m.suggestions = nil
		m.fileSuggestions = nil
		m.selIdx = 0
		return
	}
	m.suggestions = m.reg.Suggest(val)
	if len(m.suggestions) == 0 {
		m.popupMode = popupNone
		m.selIdx = 0
		return
	}
	m.popupMode = popupSlash
	m.fileSuggestions = nil
	if m.selIdx >= len(m.suggestions) {
		m.selIdx = 0
	}
}

func (m *InputModel) popupCount() int {
	if m.popupMode == popupFile {
		return len(m.fileSuggestions)
	}
	if m.popupMode == popupSlash {
		return len(m.suggestions)
	}
	return 0
}

func (m *InputModel) completeSelectedFile() {
	if m.popupMode != popupFile || len(m.fileSuggestions) == 0 {
		return
	}
	sel := m.fileSuggestions[m.selIdx]
	val := m.ta.Value()
	if m.atStart < 0 || m.atStart > len(val) {
		m.atStart = 0
	}
	nextVal := val[:m.atStart] + "@" + sel.RelPath + " "
	m.ta.SetValue(nextVal)
	m.ta.CursorEnd()
	m.popupMode = popupNone
	m.fileSuggestions = nil
	m.selIdx = 0
	m.syncHeight()
}

type submitAction struct {
	Submitted      bool
	Text           string
	SelectedSource commands.Source
	Attachments    []AttachedImage
	AttachedImage  *AttachedImage
}

// HandleKey processes input keys and returns a submitAction when Enter submits.
func (m *InputModel) HandleKey(msg tea.KeyMsg) (submitAction, tea.Cmd) {
	// Detect pasted local image file path (bracketed paste).
	if msg.Paste && len(msg.Runes) > 0 {
		if img, ok := TryLoadPastedImagePath(string(msg.Runes)); ok {
			m.AddAttachment(*img)
			return submitAction{AttachedImage: img}, nil
		}
	}

	switch msg.String() {
	case "esc":
		if m.PopupOpen() {
			m.popupMode = popupNone
			return submitAction{}, nil
		}
	case "up":
		if n := m.popupCount(); n > 0 && m.PopupOpen() {
			m.selIdx = (m.selIdx - 1 + n) % n
			return submitAction{}, nil
		}
	case "down":
		if n := m.popupCount(); n > 0 && m.PopupOpen() {
			m.selIdx = (m.selIdx + 1) % n
			return submitAction{}, nil
		}
	case "tab":
		if m.popupMode == popupFile && len(m.fileSuggestions) > 0 {
			m.completeSelectedFile()
			return submitAction{}, nil
		}
		if m.popupMode == popupSlash && len(m.suggestions) > 0 {
			sel := m.suggestions[m.selIdx]
			m.pickedSrc = sel.Source
			m.pickedName = sel.Name
			m.ta.SetValue("/" + sel.Name + " ")
			m.ta.CursorEnd()
			m.popupMode = popupNone
			m.syncHeight()
			return submitAction{}, nil
		}
	case "alt+enter", "ctrl+j":
		m.ta.InsertString("\n")
		m.syncHeight()
		m.RefreshSuggestions()
		return submitAction{}, nil
	case "enter":
		if m.popupMode == popupFile && len(m.fileSuggestions) > 0 {
			m.completeSelectedFile()
			return submitAction{}, nil
		}
		if m.popupMode == popupSlash && len(m.suggestions) > 0 {
			sel := m.suggestions[m.selIdx]
			val := "/" + sel.Name
			src := sel.Source
			m.Reset()
			return submitAction{Submitted: true, Text: val, SelectedSource: src}, nil
		}
		val := strings.TrimSpace(m.ta.Value())
		if val == "" && len(m.attachments) == 0 {
			return submitAction{}, nil
		}
		var src commands.Source
		if m.pickedName != "" && strings.HasPrefix(strings.ToLower(val), "/"+m.pickedName) {
			src = m.pickedSrc
		}
		attCopy := append([]AttachedImage(nil), m.attachments...)
		m.Reset()
		return submitAction{Submitted: true, Text: val, SelectedSource: src, Attachments: attCopy}, nil
	}

	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	m.syncHeight()
	m.RefreshSuggestions()
	return submitAction{}, cmd
}

func (m *InputModel) ViewPopup() string {
	if !m.PopupOpen() {
		return ""
	}
	boxW := maxInt(10, m.width-4)
	rowW := maxInt(8, m.width-6)
	if m.popupMode == popupFile && len(m.fileSuggestions) == 0 && m.fileIndexing {
		return indentBlock(m.theme.PopupBox.Width(boxW).Render(m.theme.DimText.Render(truncateStr("mengindeks…", rowW))), "  ")
	}
	n := m.popupCount()
	maxShow := m.maxPopupRows
	if maxShow <= 0 {
		maxShow = 7
	}
	if n < maxShow {
		maxShow = n
	}
	start := 0
	if m.selIdx >= maxShow {
		start = m.selIdx - maxShow + 1
	}
	end := start + maxShow
	if end > n {
		end = n
	}

	var rows []string
	if m.popupMode == popupFile {
		for i := start; i < end; i++ {
			fe := m.fileSuggestions[i]
			tag := "[file]"
			if fe.IsDir {
				tag = "[dir] "
			}
			line := truncateStr(fmt.Sprintf("%s @%s", tag, fe.RelPath), rowW)
			if i == m.selIdx {
				rows = append(rows, m.theme.PopupSel.Width(rowW).Render(line))
			} else {
				rows = append(rows, line)
			}
		}
	} else {
		for i := start; i < end; i++ {
			e := m.suggestions[i]
			var raw string
			if rowW < 34 {
				raw = fmt.Sprintf("/%s %s", e.Name, e.Description)
			} else {
				raw = fmt.Sprintf("/%-14s [%s] %s", e.Name, e.SourceBadge(), e.Description)
			}
			line := truncateStr(raw, rowW)
			if i == m.selIdx {
				rows = append(rows, m.theme.PopupSel.Width(rowW).Render(line))
			} else {
				rows = append(rows, line)
			}
		}
	}
	return indentBlock(m.theme.PopupBox.Width(boxW).Render(strings.Join(rows, "\n")), "  ")
}

func (m *InputModel) ViewAttachments() string {
	if len(m.attachments) == 0 {
		return ""
	}
	var chips []string
	for _, img := range m.attachments {
		chips = append(chips, fmt.Sprintf("[img: %s (%s)]", img.Label, FormatByteSize(img.SizeBytes)))
	}
	line := strings.Join(chips, " ") + "  (Ctrl+X hapus)"
	return "  " + m.theme.DimText.Render(truncateStr(line, maxInt(10, m.width-4)))
}

func (m *InputModel) ViewInput() string {
	divW := maxInt(6, m.width-4)
	rule := "  " + m.theme.Divider.Render(strings.Repeat("─", divW))
	return rule + "\n" + indentBlock(m.ta.View(), "  ") + "\n" + rule
}
