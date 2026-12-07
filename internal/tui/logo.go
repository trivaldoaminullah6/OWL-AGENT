package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"owl-agent/internal/backend"
	"owl-agent/internal/detect"
)

var owlPixelGrid = []string{
	"..OO................OO..",
	".OBBO..............OBBO.",
	".OBLBO............OBLBO.",
	".OBLBBOOOOOOOOOOOOBBLBO.",
	"ODBLBBBBBBBBBBBBBBBBLBDO",
	"ODBBCCCCCCCCCCCCCCCCBBDO",
	"ODBCCEEEEECCCCEEEEECCBDO",
	"ODBCEYYYYYECCEYYYYYECBDO",
	"ODBCEYHKKYEpPEYHKKYECBDO",
	"ODBCEYKKKYEpPEYKKKYECBDO",
	"ODBCEYKKKYEpPEYKKKYECBDO",
	"ODBCEYYYYYEPPEYYYYYECBDO",
	"ODBCCEEEEECPPCEEEEECCBDO",
	"ODBBCCCCCCPPPPCCCCCCBBDO",
	"ODBBBCCCCCCQQCCCCCCBBBDO",
	"ODBBBBCCLCCCCCCLCCBBBBDO",
	".ODBBBBBCLCCCCLCBBBBBDO.",
	"..ODBBBBBBBBBBBBBBBBDO..",
	"...OOOOOOOOOOOOOOOOOO...",
}

var owlPaletteDark = map[byte]string{
	'O': "#525252", // crisp charcoal outline
	'D': "#999999", // outer feather shadow
	'B': "#DFDFDF", // main white owl feathers
	'L': "#F5F5F5", // bright feather highlights
	'C': "#FFFFFF", // pure snowy-white facial disc
	'E': "#333333", // dark eye rim framing eyes against white face
	'Y': "#E5E5E5", // luminous silver-white iris
	'K': "#0A0A0A", // jet-black pupil
	'H': "#FFFFFF", // pure white eye sparkle
	'p': "#C4C4C4", // beak highlight
	'P': "#8C8C8C", // beak body
	'Q': "#525252", // beak tip shadow
}

var owlPaletteLight = map[byte]string{
	'O': "#171717",
	'D': "#525252",
	'B': "#D4D4D4",
	'L': "#EAEAEA",
	'C': "#FFFFFF",
	'E': "#262626",
	'Y': "#E5E5E5",
	'K': "#000000",
	'H': "#FFFFFF",
	'p': "#A3A3A3",
	'P': "#737373",
	'Q': "#404040",
}

func isOwlNoColorLit(ch byte) bool {
	switch ch {
	case '.', 'K', 'E':
		return false
	default:
		return true
	}
}

// renderOwlPixelArt renders the 24x19 pixel-art owl using Unicode half-blocks (24x10 cells).
func renderOwlPixelArt(t Theme) string {
	cols := len(owlPixelGrid[0])
	pal := owlPaletteDark
	if t.IsLight {
		pal = owlPaletteLight
	}

	var rows []string
	for y := 0; y < len(owlPixelGrid); y += 2 {
		topRow := owlPixelGrid[y]
		botRow := strings.Repeat(".", cols)
		if y+1 < len(owlPixelGrid) {
			botRow = owlPixelGrid[y+1]
		}

		var line strings.Builder
		for x := 0; x < cols; x++ {
			topCh := topRow[x]
			botCh := botRow[x]
			if t.NoColor {
				topLit := isOwlNoColorLit(topCh)
				botLit := isOwlNoColorLit(botCh)
				switch {
				case topLit && botLit:
					line.WriteString("█")
				case topLit && !botLit:
					line.WriteString("▀")
				case !topLit && botLit:
					line.WriteString("▄")
				default:
					line.WriteByte(' ')
				}
				continue
			}

			topCol, topOK := pal[topCh]
			botCol, botOK := pal[botCh]
			switch {
			case !topOK && !botOK:
				line.WriteByte(' ')
			case topOK && !botOK:
				line.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(topCol)).Render("▀"))
			case !topOK && botOK:
				line.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(botCol)).Render("▄"))
			case topCol == botCol:
				line.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(topCol)).Render("█"))
			default:
				line.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(topCol)).Background(lipgloss.Color(botCol)).Render("▀"))
			}
		}
		rows = append(rows, line.String())
	}
	return strings.Join(rows, "\n")
}

var owlWordmarkLeft = []string{
	" ▄███▄  ██   ██ ██   ",
	"██   ██ ██   ██ ██   ",
	"██   ██ ██ █ ██ ██   ",
	"██   ██ ███ ███ ██   ",
	" ▀███▀  ██   ██ █████",
}

var owlWordmarkRight = []string{
	"       ▄███▄   ▄████▄ █████ ███  ██ ██████",
	"      ██   ██ ██      ██    ████ ██   ██  ",
	" ███  ███████ ██  ███ ████  ██ ████   ██  ",
	"      ██   ██ ██   ██ ██    ██  ███   ██  ",
	"      ██   ██  ▀████▀ █████ ██   ██   ██  ",
}

func renderBigWordmark(t Theme) string {
	lines := make([]string, len(owlWordmarkLeft))
	for i := range owlWordmarkLeft {
		lines[i] = t.LogoStyle.Render(owlWordmarkLeft[i]) + t.LogoMuted.Render(owlWordmarkRight[i])
	}
	return strings.Join(lines, "\n")
}

// HeaderState holds session metadata shown in the welcome dashboard and bottom footer.
type HeaderState struct {
	Version       string
	ToolID        string
	ToolName      string
	ToolVersion   string
	SessionID     string
	Model         string
	ThoughtLevel  string
	Mode          string
	Title         string
	CWD           string
	ContextUsed   int
	ContextSize   int
	Tokens        *backend.TokenUsage
	AgentCmdCount int
	LocalCmdCount int
	RulesCount    int
	RulesTotal    int
	RulesMode     string
	RulesEnabled  bool
	RulesDirs     []string
	HandoffBadge  string
	Streaming     bool
	DebugPath     string
	CheckingTools bool
	NoReadyTool   bool
	ToolStatuses  []detect.ToolStatus
}

func renderWelcomeBanner(t Theme, width int, h HeaderState) string {
	cardW := width - 4
	if cardW > 96 {
		cardW = 96
	}
	if cardW < 36 {
		cardW = 36
	}
	innerW := cardW - 6
	if innerW < 24 {
		innerW = 24
	}

	toolLabel := h.ToolName
	if toolLabel == "" {
		toolLabel = "connecting"
	}
	if h.CheckingTools {
		toolLabel = "checking..."
	}

	modelText := h.Model
	if modelText == "" {
		if h.CheckingTools {
			modelText = "checking tools..."
		} else {
			modelText = "connecting..."
		}
	} else if h.ThoughtLevel != "" {
		modelText += " (" + h.ThoughtLevel + ")"
	}
	modeText := h.Mode
	if modeText == "" {
		modeText = "default"
	}
	ctxText := "0%"
	if h.ContextSize > 0 {
		pct := (h.ContextUsed * 100) / h.ContextSize
		ctxText = fmt.Sprintf("%dk/%dk (%d%%)", h.ContextUsed/1000, h.ContextSize/1000, pct)
	}
	cwdText := shortenHome(h.CWD)
	if cwdText == "" {
		cwdText = "~"
	}

	owl := renderOwlPixelArt(t)

	subtitleParts := []string{
		t.LogoStyle.Render("OWL-AGENT"),
		t.DimText.Render("v" + h.Version),
	}
	if h.ToolName != "" {
		tl := h.ToolName
		if h.ToolVersion != "" {
			tl += " " + h.ToolVersion
		}
		subtitleParts = append(subtitleParts, t.DimText.Render("· "+tl))
	}
	subtitleParts = append(subtitleParts, t.DimText.Render("· "+truncateStr(cwdText, 32)))
	subtitleLine := strings.Join(subtitleParts, " ")

	rule := t.Divider.Render(strings.Repeat("─", innerW))

	localCmds := h.LocalCmdCount
	if localCmds == 0 {
		localCmds = 11
	}
	rulesText := "0 file (all-md)"
	switch {
	case !h.RulesEnabled || h.RulesMode == "off":
		rulesText = fmt.Sprintf("off (0/%d file)", h.RulesTotal)
	case h.RulesMode == "selected":
		rulesText = fmt.Sprintf("%d/%d aktif (pilih)", h.RulesCount, h.RulesTotal)
	case h.RulesTotal > 0:
		rulesText = fmt.Sprintf("%d/%d aktif (all-aktif)", h.RulesCount, h.RulesTotal)
	}
	sessionBlock := strings.Join([]string{
		t.ProcessLabel.Render("Session"),
		fmt.Sprintf("  Tool    %s", truncateStr(toolLabel, 30)),
		fmt.Sprintf("  Model   %s", truncateStr(modelText, 30)),
		fmt.Sprintf("  Mode    %s  ·  Ctx %s", modeText, ctxText),
		fmt.Sprintf("  Skills  %d agent cmds  ·  %d local cmds", h.AgentCmdCount, localCmds),
		fmt.Sprintf("  Rules   %s", truncateStr(rulesText, 30)),
	}, "\n")

	shortcutBlock := strings.Join([]string{
		t.ProcessLabel.Render("Shortcuts"),
		"  Shift+Tab Ganti mode (default/edit/plan/auto)",
		"  @file     Tag file/folder ke prompt",
		"  Ctrl+V    Paste gambar / teks dari clipboard",
		"  Ctrl+Y    Salin jawaban terakhir (/copy)",
		"  /all-md   Kelola skill .md · /ai-tool · /model · /help",
	}, "\n")

	var body string
	switch {
	case innerW >= 90:
		owlCol := lipgloss.NewStyle().Width(27).PaddingRight(3).Render(owl)
		titleCol := renderBigWordmark(t) + "\n\n" + subtitleLine
		hero := lipgloss.JoinHorizontal(lipgloss.Center, owlCol, titleCol)
		leftCol := lipgloss.NewStyle().Width(38).PaddingRight(2).Render(sessionBlock)
		rightCol := lipgloss.NewStyle().Width(innerW - 40).Render(shortcutBlock)
		infoBody := lipgloss.JoinHorizontal(lipgloss.Top, leftCol, rightCol)
		body = strings.Join([]string{hero, rule, infoBody}, "\n")
	case innerW >= 70:
		owlCol := lipgloss.NewStyle().Width(26).PaddingRight(2).Render(owl)
		infoCol := lipgloss.NewStyle().Width(innerW - 26).Render(sessionBlock + "\n\n" + shortcutBlock)
		bottom := lipgloss.JoinHorizontal(lipgloss.Top, owlCol, infoCol)
		body = strings.Join([]string{renderBigWordmark(t), "", subtitleLine, rule, bottom}, "\n")
	case innerW >= 63:
		body = strings.Join([]string{renderBigWordmark(t), "", subtitleLine, rule, owl, "", sessionBlock, "", shortcutBlock}, "\n")
	default:
		body = strings.Join([]string{owl, "", subtitleLine, rule, sessionBlock, "", shortcutBlock}, "\n")
	}

	cardStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, 2).
		Width(cardW)
	if !t.NoColor {
		cardStyle = cardStyle.BorderForeground(t.Border)
	}

	return cardStyle.Render(body)
}

func renderManualInstallBanner(t Theme, width int, h HeaderState) string {
	cardW := width - 4
	if cardW > 96 {
		cardW = 96
	}
	if cardW < 36 {
		cardW = 36
	}
	innerW := cardW - 6
	if innerW < 24 {
		innerW = 24
	}

	owl := renderOwlPixelArt(t)
	title := t.LogoStyle.Render("OWL-AGENT") + " " + t.DimText.Render("v"+h.Version+" · Setup Required")
	rule := t.Divider.Render(strings.Repeat("─", innerW))

	var lines []string
	lines = append(lines, t.ProcessLabel.Render("Tidak ada AI CLI yang siap dipakai."))
	lines = append(lines, t.DimText.Render("Pasang atau login salah satu CLI di bawah ini secara manual:"))
	lines = append(lines, "")
	for _, st := range h.ToolStatuses {
		switch st.Status {
		case detect.StatusUnauthenticated:
			lines = append(lines, fmt.Sprintf("  ! %-16s belum login", st.Name))
			if st.AuthHint != "" {
				lines = append(lines, "    "+t.DimText.Render("→ "+st.AuthHint))
			}
		case detect.StatusTimeout:
			lines = append(lines, fmt.Sprintf("  ⏱ %-16s timeout", st.Name))
		default:
			lines = append(lines, fmt.Sprintf("  ✗ %-16s belum terpasang", st.Name))
			if st.InstallHint != "" {
				lines = append(lines, "    "+t.DimText.Render("→ "+st.InstallHint))
			}
		}
	}
	lines = append(lines, "")
	lines = append(lines, t.DimText.Render("Command aktif: /ai-tool (refresh) · /help · /exit"))
	info := strings.Join(lines, "\n")

	var body string
	if innerW >= 90 {
		owlCol := lipgloss.NewStyle().Width(27).PaddingRight(3).Render(owl)
		titleCol := renderBigWordmark(t) + "\n\n" + title
		hero := lipgloss.JoinHorizontal(lipgloss.Center, owlCol, titleCol)
		body = strings.Join([]string{hero, rule, info}, "\n")
	} else if innerW >= 63 {
		body = strings.Join([]string{renderBigWordmark(t), "", title, rule, info}, "\n")
	} else {
		body = strings.Join([]string{owl, "", title, rule, info}, "\n")
	}

	cardStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, 2).
		Width(cardW)
	if !t.NoColor {
		cardStyle = cardStyle.BorderForeground(t.Border)
	}
	return cardStyle.Render(body)
}

func renderWorkingLine(t Theme, width int, spinFrame, activity string, elapsed time.Duration) string {
	if spinFrame == "" {
		spinFrame = "⠋"
	}
	if activity == "" {
		activity = "Working..."
	}
	durPart := ""
	if elapsed >= time.Second {
		durPart = fmt.Sprintf(" · %ds", int(elapsed.Seconds()))
	}
	msg := fmt.Sprintf("%s Working · %s%s  (Ctrl+C cancel)", spinFrame, activity, durPart)
	return "  " + t.WorkingBar.Render(truncateStr(msg, width-4))
}

func renderFooter(t Theme, width int, h HeaderState, scrolledUp bool, scrollPct int) string {
	mode := h.Mode
	if mode == "" {
		mode = "default"
	}
	var badge string
	if h.NoReadyTool {
		badge = t.ProcessLabel.Render("[setup]")
	} else if mode == "default" {
		badge = t.ProcessLabel.Render("[" + mode + "]")
	} else {
		badge = t.PopupSel.Render(" " + mode + " ")
	}

	var parts []string
	if h.CheckingTools {
		parts = append(parts, "checking...")
	} else if h.ToolName != "" {
		parts = append(parts, h.ToolName)
	}
	if h.Model != "" {
		m := h.Model
		if h.ThoughtLevel != "" {
			m += " (" + h.ThoughtLevel + ")"
		}
		parts = append(parts, m)
	}
	if h.CWD != "" {
		parts = append(parts, truncateStr(shortenHome(h.CWD), 24))
	}
	if h.ContextSize > 0 {
		pct := (h.ContextUsed * 100) / h.ContextSize
		parts = append(parts, fmt.Sprintf("ctx %d%%", pct))
	}
	if h.Tokens != nil && h.Tokens.Input != nil && h.Tokens.Output != nil {
		parts = append(parts, fmt.Sprintf("in/out %d/%d", *h.Tokens.Input, *h.Tokens.Output))
	}
	if h.DebugPath != "" {
		parts = append(parts, "debug:on")
	}
	if h.HandoffBadge != "" {
		parts = append(parts, h.HandoffBadge)
	}
	if !h.RulesEnabled || h.RulesMode == "off" {
		parts = append(parts, "all-md:off")
	} else if h.RulesMode == "selected" && h.RulesTotal > 0 {
		parts = append(parts, fmt.Sprintf("all-md:%d/%d", h.RulesCount, h.RulesTotal))
	} else if h.RulesCount > 0 {
		parts = append(parts, fmt.Sprintf("all-md:%d", h.RulesCount))
	}
	if scrolledUp {
		parts = append(parts, fmt.Sprintf("↑ %d%%", scrollPct))
	}
	if h.NoReadyTool {
		parts = append(parts, "/ai-tool", "/help", "/exit")
	} else {
		parts = append(parts, "Shift+Tab mode", "@file", "/help")
	}

	remW := width - lipgloss.Width(badge) - 4
	if remW <= 0 {
		return "  " + badge
	}
	rest := t.FooterBar.Render(truncateStr("· "+strings.Join(parts, " · "), remW))
	return "  " + badge + " " + rest
}

func shortenHome(p string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" && strings.HasPrefix(p, home) {
		rest := strings.TrimPrefix(p, home)
		if rest == "" {
			return "~"
		}
		return "~" + rest
	}
	return p
}

func truncateStr(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return string(r[:max-3]) + "..."
}
