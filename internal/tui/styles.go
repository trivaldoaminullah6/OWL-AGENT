package tui

import (
	"sort"

	"github.com/charmbracelet/lipgloss"
)

// Theme defines the lipgloss color palette and styles for the TUI.
type Theme struct {
	Name           string
	IsLight        bool
	IsMono         bool
	NoColor        bool
	Accent         lipgloss.Color
	Secondary      lipgloss.Color
	Success        lipgloss.Color
	Warning        lipgloss.Color
	Danger         lipgloss.Color
	Muted          lipgloss.Color
	Text           lipgloss.Color
	Border         lipgloss.Color
	Surface        lipgloss.Color
	LogoStyle      lipgloss.Style
	LogoMuted      lipgloss.Style
	HeaderStyle    lipgloss.Style
	StatusBar      lipgloss.Style
	Divider        lipgloss.Style
	UserPrompt     lipgloss.Style
	UserLabel      lipgloss.Style
	AgentLabel     lipgloss.Style
	ProcessRunning lipgloss.Style
	ProcessDone    lipgloss.Style
	ProcessPending lipgloss.Style
	ProcessFail    lipgloss.Style
	ProcessLabel   lipgloss.Style
	ProcessDetail  lipgloss.Style
	ProcessBorder  lipgloss.Style
	AnswerBadge    lipgloss.Style
	DiffAdd        lipgloss.Style
	DiffDel        lipgloss.Style
	DiffHunk       lipgloss.Style
	FooterBar      lipgloss.Style
	WorkingBar     lipgloss.Style
	ThoughtBox     lipgloss.Style
	ToolBox        lipgloss.Style
	ErrBox         lipgloss.Style
	ModalBox       lipgloss.Style
	PopupBox       lipgloss.Style
	PopupSel       lipgloss.Style
	InputBox       lipgloss.Style
	DimText        lipgloss.Style
}

var themePalettes = map[string]struct {
	isLight   bool
	isMono    bool
	accent    string
	secondary string
	success   string
	warning   string
	danger    string
	muted     string
	text      string
	border    string
	surface   string
}{
	"dark": {
		isMono: true,
		accent: "#FFFFFF", secondary: "#A3A3A3", success: "#E5E5E5",
		warning: "#D4D4D4", danger: "#FFFFFF", muted: "#737373",
		text: "#E5E5E5", border: "#3A3A3A", surface: "#141414",
	},
	"light": {
		isLight: true, isMono: true,
		accent: "#000000", secondary: "#525252", success: "#171717",
		warning: "#404040", danger: "#000000", muted: "#737373",
		text: "#171717", border: "#D4D4D4", surface: "#F5F5F5",
	},
	"dracula": {
		accent: "#BD93F9", secondary: "#8BE9FD", success: "#50FA7B",
		warning: "#F1FA8C", danger: "#FF5555", muted: "#6272A4",
		text: "#F8F8F2", border: "#44475A", surface: "#282A36",
	},
	"nord": {
		accent: "#88C0D0", secondary: "#81A1C1", success: "#A3BE8C",
		warning: "#EBCB8B", danger: "#BF616A", muted: "#616E88",
		text: "#ECEFF4", border: "#4C566A", surface: "#2E3440",
	},
	"catppuccin": {
		accent: "#89B4FA", secondary: "#CBA6F7", success: "#A6E3A1",
		warning: "#F9E2AF", danger: "#F38BA8", muted: "#6C7086",
		text: "#CDD6F4", border: "#45475A", surface: "#1E1E2E",
	},
}

// ThemeNames returns sorted available theme names.
func ThemeNames() []string {
	names := make([]string, 0, len(themePalettes))
	for k := range themePalettes {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// NewTheme builds a Theme for name (falling back to "dark").
func NewTheme(name string, noColor bool) Theme {
	p, ok := themePalettes[name]
	if !ok {
		name = "dark"
		p = themePalettes["dark"]
	}
	if noColor {
		return Theme{
			Name:           name,
			IsLight:        p.isLight,
			IsMono:         true,
			NoColor:        true,
			LogoStyle:      lipgloss.NewStyle().Bold(true),
			LogoMuted:      lipgloss.NewStyle(),
			HeaderStyle:    lipgloss.NewStyle().Bold(true),
			StatusBar:      lipgloss.NewStyle(),
			Divider:        lipgloss.NewStyle(),
			UserPrompt:     lipgloss.NewStyle().Bold(true),
			UserLabel:      lipgloss.NewStyle().Bold(true),
			AgentLabel:     lipgloss.NewStyle().Bold(true),
			ProcessRunning: lipgloss.NewStyle().Bold(true),
			ProcessDone:    lipgloss.NewStyle().Bold(true),
			ProcessPending: lipgloss.NewStyle().Bold(true),
			ProcessFail:    lipgloss.NewStyle().Bold(true),
			ProcessLabel:   lipgloss.NewStyle().Bold(true),
			ProcessDetail:  lipgloss.NewStyle(),
			ProcessBorder:  lipgloss.NewStyle(),
			AnswerBadge:    lipgloss.NewStyle().Bold(true),
			DiffAdd:        lipgloss.NewStyle().Bold(true),
			DiffDel:        lipgloss.NewStyle(),
			DiffHunk:       lipgloss.NewStyle(),
			FooterBar:      lipgloss.NewStyle(),
			WorkingBar:     lipgloss.NewStyle().Bold(true),
			ThoughtBox:     lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1),
			ToolBox:        lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1),
			ErrBox:         lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1).Bold(true),
			ModalBox:       lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).Padding(1, 2),
			PopupBox:       lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1),
			PopupSel:       lipgloss.NewStyle().Reverse(true).Bold(true),
			InputBox:       lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1),
			DimText:        lipgloss.NewStyle(),
		}
	}

	t := Theme{
		Name:      name,
		IsLight:   p.isLight,
		IsMono:    p.isMono,
		Accent:    lipgloss.Color(p.accent),
		Secondary: lipgloss.Color(p.secondary),
		Success:   lipgloss.Color(p.success),
		Warning:   lipgloss.Color(p.warning),
		Danger:    lipgloss.Color(p.danger),
		Muted:     lipgloss.Color(p.muted),
		Text:      lipgloss.Color(p.text),
		Border:    lipgloss.Color(p.border),
		Surface:   lipgloss.Color(p.surface),
	}
	t.LogoStyle = lipgloss.NewStyle().Foreground(t.Accent).Bold(true)
	t.LogoMuted = lipgloss.NewStyle().Foreground(t.Secondary).Bold(true)
	t.HeaderStyle = lipgloss.NewStyle().Foreground(t.Text)
	t.StatusBar = lipgloss.NewStyle().Foreground(t.Muted)
	t.Divider = lipgloss.NewStyle().Foreground(t.Border)
	t.UserPrompt = lipgloss.NewStyle().Foreground(t.Accent).Bold(true)
	t.UserLabel = lipgloss.NewStyle().Foreground(t.Text).Bold(true)
	t.AgentLabel = lipgloss.NewStyle().Foreground(t.Accent).Bold(true)
	t.ProcessRunning = lipgloss.NewStyle().Foreground(t.Accent).Bold(true)
	t.ProcessDone = lipgloss.NewStyle().Foreground(t.Success).Bold(true)
	t.ProcessPending = lipgloss.NewStyle().Foreground(t.Warning).Bold(true)
	t.ProcessFail = lipgloss.NewStyle().Foreground(t.Danger).Bold(true)
	t.ProcessLabel = lipgloss.NewStyle().Foreground(t.Text).Bold(true)
	t.ProcessDetail = lipgloss.NewStyle().Foreground(t.Muted)
	t.ProcessBorder = lipgloss.NewStyle().Foreground(t.Border)
	t.AnswerBadge = lipgloss.NewStyle().Foreground(t.Accent).Bold(true)
	if t.IsMono {
		if t.IsLight {
			t.DiffAdd = lipgloss.NewStyle().Foreground(lipgloss.Color("#15803D"))
			t.DiffDel = lipgloss.NewStyle().Foreground(lipgloss.Color("#B91C1C"))
		} else {
			t.DiffAdd = lipgloss.NewStyle().Foreground(lipgloss.Color("#4ADE80"))
			t.DiffDel = lipgloss.NewStyle().Foreground(lipgloss.Color("#F87171"))
		}
	} else {
		t.DiffAdd = lipgloss.NewStyle().Foreground(t.Success)
		t.DiffDel = lipgloss.NewStyle().Foreground(t.Danger)
	}
	t.DiffHunk = lipgloss.NewStyle().Foreground(t.Secondary)
	t.FooterBar = lipgloss.NewStyle().Foreground(t.Muted)
	t.WorkingBar = lipgloss.NewStyle().Foreground(t.Accent)
	t.ThoughtBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.Border).Foreground(t.Muted).Padding(0, 1)
	t.ToolBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.Border).Foreground(t.Text).Padding(0, 1)
	t.ErrBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.Danger).Foreground(t.Danger).Bold(true).Padding(0, 1)
	t.ModalBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.Border).Background(t.Surface).Foreground(t.Text).Padding(1, 2)
	t.PopupBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.Border).Background(t.Surface).Foreground(t.Text).Padding(0, 1)
	t.PopupSel = lipgloss.NewStyle().Foreground(t.Surface).Background(t.Accent).Bold(true)
	t.InputBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.Border).Padding(0, 1)
	t.DimText = lipgloss.NewStyle().Foreground(t.Muted)
	return t
}
