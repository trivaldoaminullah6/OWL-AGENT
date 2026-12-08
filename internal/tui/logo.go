package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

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
	ContextUsed      int
	ContextSize      int
	Tokens           *backend.TokenUsage
	SessionTokensIn  int
	SessionTokensOut int
	NineRouterStatus string
	NineRouterPort   int
	AgentCmdCount    int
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

func responsiveCardMetrics(width int) (cardW, padH, innerW int) {
	padH = 2
	cardW = width - 4
	if width < 36 {
		padH = 1
		cardW = width - 4
	}
	if cardW > 96 {
		cardW = 96
	}
	if cardW < 12 {
		cardW = 12
	}
	innerW = cardW - (padH * 2)
	if innerW < 8 {
		innerW = 8
	}
	return cardW, padH, innerW
}

func renderWelcomeBanner(t Theme, width int, h HeaderState) string {
	cardW, padH, innerW := responsiveCardMetrics(width)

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
	_ = modelText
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
	subtitleLine := ansi.Truncate(strings.Join(subtitleParts, " "), innerW, "...")

	rule := t.Divider.Render(strings.Repeat("─", innerW))

	valMax := innerW - 11
	if innerW >= 70 && innerW < 90 {
		valMax = innerW - 26 - 11
	}
	if valMax < 6 {
		valMax = 6
	}

	tokensText := formatBannerTokens(h)
	nineRouterText := ansi.Truncate(formatBannerNineRouter(t, h), valMax, "...")

	sessionBlock := strings.Join([]string{
		t.ProcessLabel.Render("Session"),
		"  Tool     " + truncateStr(toolLabel, valMax),
		"  Tokens   " + truncateStr(tokensText, valMax),
		"  9Router  " + nineRouterText,
	}, "\n")

	var body string
	switch {
	case innerW >= 90:
		owlCol := lipgloss.NewStyle().Width(27).PaddingRight(3).Render(owl)
		titleCol := renderBigWordmark(t) + "\n\n" + subtitleLine
		hero := lipgloss.JoinHorizontal(lipgloss.Center, owlCol, titleCol)
		body = strings.Join([]string{hero, rule, sessionBlock}, "\n")
	case innerW >= 70:
		owlCol := lipgloss.NewStyle().Width(26).PaddingRight(2).Render(owl)
		infoCol := lipgloss.NewStyle().Width(innerW - 26).Render(sessionBlock)
		bottom := lipgloss.JoinHorizontal(lipgloss.Top, owlCol, infoCol)
		body = strings.Join([]string{renderBigWordmark(t), "", subtitleLine, rule, bottom}, "\n")
	case innerW >= 63:
		body = strings.Join([]string{renderBigWordmark(t), "", subtitleLine, rule, owl, "", sessionBlock}, "\n")
	case innerW >= 26:
		body = strings.Join([]string{owl, "", subtitleLine, rule, sessionBlock}, "\n")
	default:
		body = strings.Join([]string{subtitleLine, rule, sessionBlock}, "\n")
	}

	cardStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, padH).
		Width(cardW)
	if !t.NoColor {
		cardStyle = cardStyle.BorderForeground(t.Border)
	}

	return cardStyle.Render(body)
}

func formatBannerTokens(h HeaderState) string {
	hasTok := h.SessionTokensIn > 0 || h.SessionTokensOut > 0 ||
		(h.Tokens != nil && h.Tokens.Input != nil && h.Tokens.Output != nil)
	inTok, outTok := h.SessionTokensIn, h.SessionTokensOut
	if inTok == 0 && outTok == 0 && h.Tokens != nil && h.Tokens.Input != nil && h.Tokens.Output != nil {
		inTok = *h.Tokens.Input
		outTok = *h.Tokens.Output
	}
	var tokPart string
	if hasTok {
		tokPart = fmt.Sprintf("in %s / out %s", formatTokenCount(inTok), formatTokenCount(outTok))
	}
	var ctxPart string
	if h.ContextSize > 0 {
		pct := (h.ContextUsed * 100) / h.ContextSize
		ctxPart = fmt.Sprintf("Ctx %dk/%dk (%d%%)", h.ContextUsed/1000, h.ContextSize/1000, pct)
	}
	switch {
	case tokPart != "" && ctxPart != "":
		return fmt.Sprintf("%s (%d%%)", tokPart, (h.ContextUsed*100)/h.ContextSize)
	case tokPart != "":
		return tokPart
	case ctxPart != "":
		return ctxPart
	default:
		return "-"
	}
}

func formatTokenCount(n int) string {
	if n >= 1_000_000_000 {
		return formatScaledToken(float64(n)/1_000_000_000, "B")
	}
	if n >= 1_000_000 {
		return formatScaledToken(float64(n)/1_000_000, "M")
	}
	if n >= 1_000 {
		return formatScaledToken(float64(n)/1_000, "K")
	}
	return fmt.Sprintf("%d", n)
}

func formatScaledToken(v float64, suffix string) string {
	s := fmt.Sprintf("%.1f", v)
	s = strings.TrimSuffix(s, ".0")
	return s + suffix
}

func formatBannerNineRouter(t Theme, h HeaderState) string {
	port := h.NineRouterPort
	if port <= 0 {
		port = 20128
	}
	switch h.NineRouterStatus {
	case "active":
		return t.ProcessDone.Render(fmt.Sprintf("● Active (:%d)", port))
	case "starting":
		return t.ProcessPending.Render(fmt.Sprintf("◐ Starting (:%d)", port))
	default:
		return t.DimText.Render("○ Inactive")
	}
}

func renderManualInstallBanner(t Theme, width int, h HeaderState) string {
	cardW, padH, innerW := responsiveCardMetrics(width)

	owl := renderOwlPixelArt(t)
	title := ansi.Truncate(t.LogoStyle.Render("OWL-AGENT")+" "+t.DimText.Render("v"+h.Version+" · Setup Required"), innerW, "...")
	rule := t.Divider.Render(strings.Repeat("─", innerW))

	var lines []string
	lines = append(lines, truncateStr("Tidak ada AI CLI yang siap dipakai.", innerW))
	lines = append(lines, t.DimText.Render(truncateStr("Pasang atau login salah satu CLI:", innerW)))
	lines = append(lines, "")
	for _, st := range h.ToolStatuses {
		switch st.Status {
		case detect.StatusUnauthenticated:
			lines = append(lines, truncateStr(fmt.Sprintf("  ! %-14s belum login", st.Name), innerW))
			if st.AuthHint != "" {
				lines = append(lines, "    "+t.DimText.Render(truncateStr("→ "+st.AuthHint, maxInt(6, innerW-4))))
			}
		case detect.StatusTimeout:
			lines = append(lines, truncateStr(fmt.Sprintf("  ⏱ %-14s timeout", st.Name), innerW))
		default:
			lines = append(lines, truncateStr(fmt.Sprintf("  ✗ %-14s belum terpasang", st.Name), innerW))
			if st.InstallHint != "" {
				lines = append(lines, "    "+t.DimText.Render(truncateStr("→ "+st.InstallHint, maxInt(6, innerW-4))))
			}
		}
	}
	lines = append(lines, "")
	lines = append(lines, t.DimText.Render(truncateStr("Command: /ai-tool · /help · /exit", innerW)))
	info := strings.Join(lines, "\n")

	var body string
	if innerW >= 90 {
		owlCol := lipgloss.NewStyle().Width(27).PaddingRight(3).Render(owl)
		titleCol := renderBigWordmark(t) + "\n\n" + title
		hero := lipgloss.JoinHorizontal(lipgloss.Center, owlCol, titleCol)
		body = strings.Join([]string{hero, rule, info}, "\n")
	} else if innerW >= 63 {
		body = strings.Join([]string{renderBigWordmark(t), "", title, rule, info}, "\n")
	} else if innerW >= 26 {
		body = strings.Join([]string{owl, "", title, rule, info}, "\n")
	} else {
		body = strings.Join([]string{title, rule, info}, "\n")
	}

	cardStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, padH).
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
		parts = append(parts, fmt.Sprintf("in/out %s/%s", formatTokenCount(*h.Tokens.Input), formatTokenCount(*h.Tokens.Output)))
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
	if remW <= 3 {
		return ansi.Truncate("  "+badge, maxInt(1, width), "")
	}
	rest := t.FooterBar.Render(truncateStr("| "+strings.Join(parts, " | "), remW))
	return ansi.Truncate("  "+badge+" "+rest, maxInt(1, width), "")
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
