package tui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"owl-agent/internal/backend"
)

type entryKind int

const (
	entryUser entryKind = iota
	entryThought
	entryTool
	entryDiff
	entryPlan
	entryAssistant
	entrySystem
	entryError
)

type chatEntry struct {
	ID                int
	Kind              entryKind
	Text              string
	ToolID            string
	ToolName          string
	ToolTitle         string
	ToolStatus        string
	ToolArgs          string
	ToolOutput        string
	DiffPath          string
	DiffHunk          string
	Streaming         bool
	StartedAt         time.Time
	EndedAt           time.Time
	TurnDuration      time.Duration
	TurnTokens        *backend.TokenUsage
	final             bool
	rendered          string
	renderedW         int
	renderedTheme     string
	renderedShowBadge bool
	renderedGroupLen  int
}

// ChatModel manages the scrollable timeline (welcome banner, prompts, processes, answers).
type ChatModel struct {
	vp             viewport.Model
	entries        []chatEntry
	nextID         int
	width          int
	height         int
	cwd            string
	theme          Theme
	header         HeaderState
	spinFrame      string
	mdCache        *MarkdownCache
	lastContentLen int
	dirty          bool
	refreshCount   int
}

func NewChatModel(theme Theme, width, height int) ChatModel {
	if width < 20 {
		width = 20
	}
	if height < 4 {
		height = 4
	}
	vp := viewport.New(width, height)
	return ChatModel{
		vp:        vp,
		width:     width,
		height:    height,
		theme:     theme,
		spinFrame: "⠋",
		mdCache:   NewMarkdownCache(theme, maxInt(20, width-8)),
	}
}

func (c *ChatModel) SetCWD(cwd string) {
	c.cwd = cwd
}

func (c *ChatModel) SetHeader(h HeaderState) {
	c.header = h
	c.refreshViewport(false)
}

func (c *ChatModel) SetSpinnerFrame(frame string) {
	if frame == "" {
		return
	}
	c.spinFrame = frame
}

func (c *ChatModel) SetSize(width, height int) {
	if width < 14 {
		width = 14
	}
	if height < 1 {
		height = 1
	}
	if c.width == width && c.height == height {
		return
	}
	c.width = width
	c.height = height
	c.vp.Width = width
	c.vp.Height = height
	c.mdCache.Configure(c.theme, maxInt(10, width-8))
	c.refreshViewport(false)
}

func (c *ChatModel) SetTheme(theme Theme) {
	if c.theme.Name == theme.Name && c.theme.NoColor == theme.NoColor && c.theme.IsMono == theme.IsMono && c.theme.IsLight == theme.IsLight {
		return
	}
	c.theme = theme
	c.mdCache.Configure(theme, maxInt(20, c.width-8))
	c.refreshViewport(false)
}

func (c *ChatModel) Clear() {
	c.entries = nil
	c.lastContentLen = 0
	c.dirty = false
	c.mdCache.Clear()
	c.refreshViewport(true)
}

// LastAssistantText returns the raw text of the most recent assistant message.
func (c *ChatModel) LastAssistantText() string {
	for i := len(c.entries) - 1; i >= 0; i-- {
		if c.entries[i].Kind == entryAssistant && strings.TrimSpace(c.entries[i].Text) != "" {
			return strings.TrimSpace(c.entries[i].Text)
		}
	}
	return ""
}

func (c *ChatModel) AddUser(text string) {
	c.appendEntryWithScroll(chatEntry{Kind: entryUser, Text: text, final: true}, true)
}

func (c *ChatModel) AddSystem(text string) {
	c.appendEntry(chatEntry{Kind: entrySystem, Text: text, final: true})
}

func (c *ChatModel) AddError(text string) {
	c.appendEntry(chatEntry{Kind: entryError, Text: text, final: true})
}

// AddSwitchBanner inserts a visual turn separator and system switch notice while preserving chat history.
func (c *ChatModel) AddSwitchBanner(text string) {
	c.appendEntry(chatEntry{Kind: entrySystem, Text: "─── " + text + " ───", final: true})
}

func (c *ChatModel) AddDiff(path, hunk string) {
	c.appendEntry(chatEntry{Kind: entryDiff, DiffPath: path, DiffHunk: clampDiffHunk(hunk), final: true})
}

func (c *ChatModel) AddPlan(title, plan string) {
	c.appendEntry(chatEntry{Kind: entryPlan, ToolTitle: title, Text: plan, final: true})
}

func (c *ChatModel) AppendThoughtNoRefresh(text string) {
	if n := len(c.entries); n > 0 && c.entries[n-1].Kind == entryThought && c.entries[n-1].Streaming {
		c.entries[n-1].Text += text
		c.entries[n-1].renderedW = 0
		c.dirty = true
		return
	}
	c.nextID++
	c.entries = append(c.entries, chatEntry{
		ID:        c.nextID,
		Kind:      entryThought,
		Text:      text,
		Streaming: true,
		StartedAt: time.Now(),
	})
	c.dirty = true
}

func (c *ChatModel) AppendThought(text string) {
	c.AppendThoughtNoRefresh(text)
	c.Flush()
}

func (c *ChatModel) closeActiveThought() {
	if n := len(c.entries); n > 0 && c.entries[n-1].Kind == entryThought && c.entries[n-1].Streaming {
		c.entries[n-1].Streaming = false
		c.entries[n-1].final = true
		c.entries[n-1].renderedW = 0
		if c.entries[n-1].EndedAt.IsZero() {
			c.entries[n-1].EndedAt = time.Now()
		}
	}
}

func (c *ChatModel) AppendAssistantNoRefresh(text string) {
	c.closeActiveThought()
	if n := len(c.entries); n > 0 && c.entries[n-1].Kind == entryAssistant && c.entries[n-1].Streaming {
		c.entries[n-1].Text += text
		c.entries[n-1].renderedW = 0
		c.dirty = true
		return
	}
	c.nextID++
	c.entries = append(c.entries, chatEntry{
		ID:        c.nextID,
		Kind:      entryAssistant,
		Text:      text,
		Streaming: true,
		StartedAt: time.Now(),
	})
	c.dirty = true
}

func (c *ChatModel) AppendAssistant(text string) {
	c.AppendAssistantNoRefresh(text)
	c.Flush()
}

func (c *ChatModel) Flush() {
	if !c.dirty {
		return
	}
	c.refreshViewport(false)
}

func (c *ChatModel) FinishStreaming(cancelled bool) {
	changed := false
	now := time.Now()
	for i := range c.entries {
		if c.entries[i].Streaming {
			c.entries[i].Streaming = false
			c.entries[i].final = true
			c.entries[i].renderedW = 0
			if c.entries[i].EndedAt.IsZero() {
				c.entries[i].EndedAt = now
			}
			c.mdCache.Invalidate(c.entries[i].ID)
			changed = true
		}
	}
	if c.finishTools(cancelled) {
		changed = true
	}
	if changed || c.dirty {
		c.refreshViewport(false)
	}
}

// FinishTurn closes active streaming/tool entries and attaches turn metadata to the last assistant response.
func (c *ChatModel) FinishTurn(cancelled bool, elapsed time.Duration, usage *backend.TokenUsage) {
	c.FinishStreaming(cancelled)
	for i := len(c.entries) - 1; i >= 0; i-- {
		if c.entries[i].Kind == entryUser {
			break
		}
		if c.entries[i].Kind == entryAssistant {
			if elapsed >= 100*time.Millisecond {
				c.entries[i].TurnDuration = elapsed
			}
			if usage != nil {
				cp := *usage
				c.entries[i].TurnTokens = &cp
			}
			c.entries[i].final = true
			c.entries[i].renderedW = 0
			c.refreshViewport(false)
			return
		}
	}
}

func (c *ChatModel) finishTools(cancelled bool) bool {
	changed := false
	finalStatus := "completed"
	if cancelled {
		finalStatus = "cancelled"
	}
	now := time.Now()
	for i := range c.entries {
		if c.entries[i].Kind != entryTool {
			continue
		}
		st := strings.ToLower(c.entries[i].ToolStatus)
		if st == "" || st == "in_progress" || st == "running" || st == "pending" {
			c.entries[i].ToolStatus = finalStatus
			c.entries[i].final = true
			c.entries[i].renderedW = 0
			if c.entries[i].EndedAt.IsZero() {
				c.entries[i].EndedAt = now
			}
			changed = true
		} else if !c.entries[i].final {
			c.entries[i].final = true
			c.entries[i].renderedW = 0
		}
	}
	return changed
}

func (c *ChatModel) UpsertToolCall(id, name, title, status, args, output string) {
	c.closeActiveThought()
	if title == "" && len(args) > maxToolArgsBytes {
		title = toolDetailSummary(chatEntry{ToolArgs: args})
	}
	args = clampArgs(args)
	output = clampOutput(output)

	for i := len(c.entries) - 1; i >= 0; i-- {
		if c.entries[i].Kind == entryTool && c.entries[i].ToolID == id && id != "" {
			if name != "" {
				c.entries[i].ToolName = name
			}
			if title != "" {
				c.entries[i].ToolTitle = title
			}
			if status != "" {
				c.entries[i].ToolStatus = status
				if isTerminalToolStatus(status) {
					c.entries[i].final = true
					if c.entries[i].EndedAt.IsZero() {
						c.entries[i].EndedAt = time.Now()
					}
				} else {
					c.entries[i].final = false
				}
			}
			if args != "" {
				c.entries[i].ToolArgs = args
			}
			if output != "" {
				c.entries[i].ToolOutput = output
			}
			c.invalidateProcessGroupCache(i)
			c.refreshViewport(false)
			return
		}
	}
	var endedAt time.Time
	isFinal := isTerminalToolStatus(status)
	if isFinal {
		endedAt = time.Now()
	}
	c.appendEntry(chatEntry{
		Kind:       entryTool,
		ToolID:     id,
		ToolName:   name,
		ToolTitle:  title,
		ToolStatus: status,
		ToolArgs:   args,
		ToolOutput: output,
		StartedAt:  time.Now(),
		EndedAt:    endedAt,
		final:      isFinal,
	})
}

func (c *ChatModel) invalidateProcessGroupCache(idx int) {
	if idx < 0 || idx >= len(c.entries) {
		return
	}
	c.entries[idx].renderedW = 0
	for k := idx; k >= 0 && isProcessKind(c.entries[k].Kind); k-- {
		c.entries[k].renderedW = 0
	}
}

func isTerminalToolStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "done", "succeeded", "failed", "error", "cancelled":
		return true
	default:
		return false
	}
}

// CurrentActivity returns a short description of the latest active step for the working bar.
func (c *ChatModel) CurrentActivity() string {
	for i := len(c.entries) - 1; i >= 0; i-- {
		e := c.entries[i]
		if e.Kind == entryUser {
			break
		}
		if e.Kind == entryTool {
			st := strings.ToLower(e.ToolStatus)
			if st == "" || st == "in_progress" || st == "running" || st == "pending" {
				verb := formatToolVerb(e.ToolName)
				detail := toolDetailSummary(e)
				if detail != "" {
					return verb + " " + truncateStr(detail, 48)
				}
				return verb
			}
		}
		if e.Kind == entryThought && e.Streaming {
			return "Thinking..."
		}
		if e.Kind == entryAssistant && e.Streaming {
			return "Generating response..."
		}
	}
	return "Working..."
}

func (c *ChatModel) appendEntry(e chatEntry) {
	c.appendEntryWithScroll(e, false)
}

func (c *ChatModel) appendEntryWithScroll(e chatEntry, forceBottom bool) {
	c.nextID++
	e.ID = c.nextID
	c.entries = append(c.entries, e)
	c.refreshViewport(forceBottom)
}

func (c *ChatModel) IsScrolledUp() bool {
	return !c.vp.AtBottom() && c.vp.TotalLineCount() > c.vp.Height
}

func (c *ChatModel) ScrollPercent() int {
	return int(c.vp.ScrollPercent()*100 + 0.5)
}

func (c *ChatModel) refreshViewport(forceBottom bool) {
	wasBottom := c.vp.AtBottom()
	content := c.renderEntries()
	c.vp.SetContent(content)
	c.dirty = false
	c.refreshCount++
	if forceBottom || wasBottom {
		c.vp.GotoBottom()
	}
}

func isProcessKind(k entryKind) bool {
	return k == entryThought || k == entryTool || k == entryDiff || k == entryPlan
}

func groupIsFinal(group []chatEntry) bool {
	for i := range group {
		if !group[i].final || group[i].Streaming {
			return false
		}
		if group[i].Kind == entryTool && !isTerminalToolStatus(group[i].ToolStatus) {
			return false
		}
	}
	return true
}

func (c *ChatModel) renderEntries() string {
	wrapWidth := maxInt(10, c.width-6)

	var b strings.Builder
	if c.lastContentLen > 0 {
		b.Grow(c.lastContentLen)
	}
	if c.header.NoReadyTool {
		b.WriteString(indentBlock(renderManualInstallBanner(c.theme, c.width, c.header), "  "))
		if len(c.entries) == 0 {
			c.lastContentLen = b.Len()
			return b.String()
		}
	} else {
		b.WriteString(indentBlock(renderWelcomeBanner(c.theme, c.width, c.header), "  "))
		if len(c.entries) == 0 {
			b.WriteString("\n\n")
			hint := ansi.Wordwrap("Ketik prompt di bawah atau '/' untuk daftar command.", maxInt(12, c.width-4), "")
			b.WriteString(indentBlock(c.theme.DimText.Render(hint), "  "))
			c.lastContentLen = b.Len()
			return b.String()
		}
	}

	var prevKind entryKind
	hasPrev := false

	for i := 0; i < len(c.entries); i++ {
		e := c.entries[i]
		if isProcessKind(e.Kind) {
			j := i
			for j < len(c.entries) && isProcessKind(c.entries[j].Kind) {
				j++
			}
			groupLen := j - i
			head := &c.entries[i]
			allFinal := groupIsFinal(c.entries[i:j])

			var rendered string
			if allFinal && head.renderedW == c.width && head.renderedTheme == c.theme.Name && head.renderedGroupLen == groupLen && head.rendered != "" {
				rendered = head.rendered
			} else {
				rendered = c.renderProcessGroup(c.entries[i:j], wrapWidth)
				if allFinal {
					head.rendered = rendered
					head.renderedW = c.width
					head.renderedTheme = c.theme.Name
					head.renderedGroupLen = groupLen
				}
			}

			i = j - 1
			if rendered == "" {
				continue
			}
			if hasPrev && prevKind == entryUser {
				b.WriteByte('\n')
			} else {
				b.WriteString("\n\n")
			}
			b.WriteString(rendered)
			prevKind = entryTool
			hasPrev = true
			continue
		}

		ep := &c.entries[i]
		showBadge := !hasPrev || prevKind != entryAssistant
		var rendered string
		if ep.final && ep.renderedW == c.width && ep.renderedTheme == c.theme.Name && (ep.Kind != entryAssistant || ep.renderedShowBadge == showBadge) && ep.rendered != "" {
			rendered = ep.rendered
		} else {
			rendered = c.renderSingleEntry(*ep, wrapWidth, hasPrev, prevKind)
			if ep.final {
				ep.rendered = rendered
				ep.renderedW = c.width
				ep.renderedTheme = c.theme.Name
				ep.renderedShowBadge = showBadge
			}
		}

		if rendered == "" {
			continue
		}
		if ep.Kind == entryUser && hasPrev {
			divW := maxInt(8, c.width-6)
			b.WriteString("\n\n")
			b.WriteString("  " + c.theme.Divider.Render(strings.Repeat("─", divW)))
		}
		b.WriteString("\n\n")
		b.WriteString(rendered)
		prevKind = ep.Kind
		hasPrev = true
	}
	c.lastContentLen = b.Len()
	return b.String()
}

func (c *ChatModel) renderSingleEntry(e chatEntry, wrapWidth int, hasPrev bool, prevKind entryKind) string {
	switch e.Kind {
	case entryUser:
		return c.renderUserEntry(e.Text, wrapWidth)
	case entryAssistant:
		return c.renderAssistantEntry(e, wrapWidth, !hasPrev || prevKind != entryAssistant)
	case entrySystem:
		wrapped := ansi.Wordwrap(e.Text, maxInt(16, wrapWidth-4), "")
		lines := strings.Split(wrapped, "\n")
		for i, l := range lines {
			if i == 0 {
				lines[i] = c.theme.DimText.Render("    • " + l)
			} else {
				lines[i] = c.theme.DimText.Render("      " + l)
			}
		}
		return strings.Join(lines, "\n")
	case entryError:
		boxW := maxInt(10, c.width-4)
		return indentBlock(c.theme.ErrBox.Width(boxW).Render("✗ Error: "+ansi.Wordwrap(e.Text, maxInt(8, boxW-4), "")), "  ")
	}
	return ""
}

func (c *ChatModel) renderAssistantEntry(e chatEntry, wrapWidth int, showBadge bool) string {
	bodyWrap := maxInt(10, wrapWidth-4)
	var body string
	if e.Streaming {
		raw := strings.TrimLeft(e.Text, "\r\n")
		body = ansi.Wordwrap(raw, bodyWrap, "")
		if body != "" {
			body += c.theme.ProcessRunning.Render("▍")
		}
	} else {
		body = c.mdCache.RenderOnce(e.Text)
	}

	var out []string
	if showBadge {
		out = append(out, "  "+c.theme.AnswerBadge.Render("● Owl"))
	}
	if body != "" {
		for _, l := range strings.Split(body, "\n") {
			if l == "" {
				out = append(out, "")
			} else {
				out = append(out, "    "+l)
			}
		}
	}
	if !e.Streaming {
		if meta := formatTurnFooter(e.TurnDuration, e.TurnTokens); meta != "" {
			out = append(out, "    "+c.theme.DimText.Render("─ "+meta))
		}
	}
	return strings.Join(out, "\n")
}

func formatTurnFooter(dur time.Duration, tok *backend.TokenUsage) string {
	var parts []string
	if dur >= 100*time.Millisecond {
		parts = append(parts, formatShortDuration(dur))
	}
	if tok != nil && tok.Input != nil && tok.Output != nil {
		parts = append(parts, fmt.Sprintf("%s/%s tok", formatTokenCount(*tok.Input), formatTokenCount(*tok.Output)))
	}
	return strings.Join(parts, " · ")
}

func (c *ChatModel) renderProcessGroup(group []chatEntry, wrapWidth int) string {
	innerWrap := maxInt(10, wrapWidth-6)
	var stepBlocks []string
	active := false
	var minStart, maxEnd time.Time

	for _, e := range group {
		if !e.StartedAt.IsZero() && (minStart.IsZero() || e.StartedAt.Before(minStart)) {
			minStart = e.StartedAt
		}
		if !e.EndedAt.IsZero() && e.EndedAt.After(maxEnd) {
			maxEnd = e.EndedAt
		}
		if e.Streaming {
			active = true
		}
		var step string
		switch e.Kind {
		case entryThought:
			step = c.renderThoughtEntry(e, innerWrap)
		case entryTool:
			st := strings.ToLower(e.ToolStatus)
			if st == "" || st == "in_progress" || st == "running" || st == "pending" {
				active = true
			}
			step = c.renderToolEntry(e, innerWrap)
		case entryDiff:
			step = c.renderDiffEntry(e, innerWrap)
		case entryPlan:
			step = c.renderPlanEntry(e, innerWrap)
		}
		if step != "" {
			stepBlocks = append(stepBlocks, step)
		}
	}
	if len(stepBlocks) == 0 {
		return ""
	}

	stepWord := fmt.Sprintf("%d langkah", len(stepBlocks))
	var head string
	if active {
		head = fmt.Sprintf("    %s %s %s",
			c.theme.ProcessBorder.Render("╭─"),
			c.theme.ProcessRunning.Render("◌"),
			c.theme.DimText.Render("Proses · "+stepWord))
	} else {
		label := "Proses · " + stepWord
		if !minStart.IsZero() && !maxEnd.IsZero() && maxEnd.After(minStart) {
			if d := maxEnd.Sub(minStart); d >= 100*time.Millisecond {
				label += " · " + formatShortDuration(d)
			}
		}
		head = fmt.Sprintf("    %s %s", c.theme.ProcessBorder.Render("╭─"), c.theme.DimText.Render(label))
	}

	rail := c.theme.ProcessBorder.Render("    │ ")
	var lines []string
	lines = append(lines, head)
	for _, blk := range stepBlocks {
		for _, sl := range strings.Split(blk, "\n") {
			lines = append(lines, rail+sl)
		}
	}
	lines = append(lines, c.theme.ProcessBorder.Render("    ╰─"))
	return strings.Join(lines, "\n")
}

func (c *ChatModel) renderUserEntry(text string, wrapWidth int) string {
	wrapped := ansi.Wordwrap(strings.TrimSpace(text), maxInt(16, wrapWidth-4), "")
	lines := strings.Split(wrapped, "\n")
	if len(lines) == 0 {
		return ""
	}
	prefix := c.theme.UserPrompt.Render("❯ ")
	var out []string
	for i, l := range lines {
		if i == 0 {
			out = append(out, "  "+prefix+c.theme.UserLabel.Render(l))
		} else {
			out = append(out, "    "+c.theme.UserLabel.Render(l))
		}
	}
	return strings.Join(out, "\n")
}

func (c *ChatModel) renderThoughtEntry(e chatEntry, wrapWidth int) string {
	txt := strings.TrimSpace(e.Text)
	if txt == "" && !e.Streaming {
		return ""
	}
	if e.Streaming {
		icon := c.theme.ProcessRunning.Render("◌")
		header := icon + " " + c.theme.ProcessLabel.Render("Thinking")
		if txt == "" {
			return header
		}
		preview := tailLines(ansi.Wordwrap(txt, maxInt(16, wrapWidth-4), ""), 3)
		var lines []string
		lines = append(lines, header)
		for _, pl := range strings.Split(preview, "\n") {
			lines = append(lines, "  "+c.theme.ProcessDetail.Render("│ "+pl))
		}
		return strings.Join(lines, "\n")
	}
	icon := c.theme.ProcessDone.Render("✓")
	first := cleanInlineMarkdown(firstNonEmptyLine(txt))
	durTag := formatEntryDurTag(e.StartedAt, e.EndedAt)
	if first != "" {
		head := fmt.Sprintf("%s %s  %s", icon, c.theme.ProcessLabel.Render("Thought"), c.theme.ProcessDetail.Render(truncateStr(first, maxInt(16, wrapWidth-18))))
		if durTag != "" {
			head += c.theme.DimText.Render(" · " + durTag)
		}
		return head
	}
	head := fmt.Sprintf("%s %s", icon, c.theme.ProcessLabel.Render("Thought"))
	if durTag != "" {
		head += c.theme.DimText.Render(" · " + durTag)
	}
	return head
}

func (c *ChatModel) renderToolEntry(e chatEntry, wrapWidth int) string {
	verb := formatToolVerb(e.ToolName)
	st := strings.ToLower(e.ToolStatus)
	var icon string
	switch st {
	case "", "in_progress", "running":
		icon = c.theme.ProcessRunning.Render("◌")
	case "pending":
		icon = c.theme.ProcessPending.Render("◌")
	case "completed", "done", "succeeded":
		icon = c.theme.ProcessDone.Render("✓")
	case "failed", "error", "cancelled":
		icon = c.theme.ProcessFail.Render("✗")
	default:
		icon = c.theme.ProcessDetail.Render("•")
	}

	detail := c.shortenDetailPaths(toolDetailSummary(e))
	durTag := formatEntryDurTag(e.StartedAt, e.EndedAt)
	head := fmt.Sprintf("%s %s", icon, c.theme.ProcessLabel.Render(verb))
	if detail != "" {
		head += "  " + c.theme.ProcessDetail.Render(truncateStr(detail, maxInt(16, wrapWidth-len(verb)-12)))
	}
	if durTag != "" {
		head += c.theme.DimText.Render(" · " + durTag)
	}

	out := strings.TrimSpace(ansi.Strip(e.ToolOutput))
	if out == "" {
		return head
	}
	outLines, hidden := previewOutputLinesWithCount(out, maxInt(16, wrapWidth-6), 3)
	if len(outLines) == 0 {
		return head
	}
	var lines []string
	lines = append(lines, head)
	for i, ol := range outLines {
		if i == 0 {
			lines = append(lines, "  "+c.theme.ProcessDetail.Render("⎿ "+ol))
		} else {
			lines = append(lines, "    "+c.theme.ProcessDetail.Render(ol))
		}
	}
	if hidden > 0 {
		lines = append(lines, "    "+c.theme.DimText.Render(fmt.Sprintf("… (+%d baris lagi)", hidden)))
	}
	return strings.Join(lines, "\n")
}

func (c *ChatModel) renderDiffEntry(e chatEntry, wrapWidth int) string {
	path := c.shortenDetailPaths(e.DiffPath)
	if path == "" {
		path = "file"
	}

	raw := strings.TrimSpace(e.DiffHunk)
	var addCount, delCount int
	var rawLines []string
	if raw != "" {
		rawLines = strings.Split(raw, "\n")
		for _, rl := range rawLines {
			switch {
			case strings.HasPrefix(rl, "+") && !strings.HasPrefix(rl, "+++"):
				addCount++
			case strings.HasPrefix(rl, "-") && !strings.HasPrefix(rl, "---"):
				delCount++
			}
		}
	}

	head := fmt.Sprintf("%s %s  %s",
		c.theme.ProcessLabel.Render("Δ"),
		c.theme.ProcessLabel.Render("Diff"),
		c.theme.ProcessDetail.Render(truncateStr(path, maxInt(16, wrapWidth-22))))
	if addCount > 0 || delCount > 0 {
		head += "  " + c.theme.DiffAdd.Render(fmt.Sprintf("+%d", addCount)) + " " + c.theme.DiffDel.Render(fmt.Sprintf("-%d", delCount))
	}

	if raw == "" {
		return head
	}
	maxLines := 24
	hidden := 0
	if len(rawLines) > maxLines {
		hidden = len(rawLines) - maxLines
		rawLines = rawLines[:maxLines]
	}
	var out []string
	out = append(out, head)
	for _, dl := range rawLines {
		line := truncateStr(dl, maxInt(16, wrapWidth-4))
		switch {
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			out = append(out, "  "+c.theme.DiffAdd.Render(line))
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			out = append(out, "  "+c.theme.DiffDel.Render(line))
		case strings.HasPrefix(line, "@@"):
			out = append(out, "  "+c.theme.DiffHunk.Render(line))
		default:
			out = append(out, "  "+c.theme.ProcessDetail.Render(line))
		}
	}
	if hidden > 0 {
		out = append(out, "  "+c.theme.DimText.Render(fmt.Sprintf("… (+%d baris lagi)", hidden)))
	}
	return strings.Join(out, "\n")
}

func (c *ChatModel) renderPlanEntry(e chatEntry, wrapWidth int) string {
	title := e.ToolTitle
	if title == "" {
		title = "Execution Plan"
	}
	head := fmt.Sprintf("%s %s  %s",
		c.theme.ProcessPending.Render("▸"),
		c.theme.ProcessLabel.Render("Plan"),
		c.theme.ProcessDetail.Render(truncateStr(title, maxInt(16, wrapWidth-12))))

	body := strings.TrimSpace(e.Text)
	if body == "" {
		return head
	}
	lines := []string{head}
	for _, l := range previewOutputLines(body, maxInt(16, wrapWidth-6), 6) {
		lines = append(lines, "  "+c.theme.ProcessDetail.Render("│ "+l))
	}
	return strings.Join(lines, "\n")
}

func (c *ChatModel) View() string {
	return lipgloss.NewStyle().Width(c.width).Height(c.height).Render(c.vp.View())
}

func formatToolVerb(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "run_command", "bash", "shell", "execute":
		return "Run"
	case "read_file", "read", "view_file", "view_file_outline", "view_code_item":
		return "Read"
	case "write_file", "write", "write_to_file":
		return "Write"
	case "edit_file", "edit", "replace_file_content", "multi_replace_file_content":
		return "Edit"
	case "search_web", "web_search":
		return "Search"
	case "web_fetch", "fetch_url":
		return "Fetch"
	case "list_dir", "ls":
		return "List"
	case "find_by_name", "glob":
		return "Find"
	case "grep_search", "grep":
		return "Grep"
	case "task", "agent", "invoke_subagent":
		return "Agent"
	case "":
		return "Tool"
	default:
		return strings.ReplaceAll(name, "_", " ")
	}
}

func toolDetailSummary(e chatEntry) string {
	if e.ToolTitle != "" {
		return e.ToolTitle
	}
	if e.ToolArgs == "" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(e.ToolArgs), &m); err == nil {
		for _, k := range []string{
			"toolSummary", "CommandLine", "command",
			"file_path", "FilePath", "TargetFile", "Path", "path", "DirectoryPath",
			"query", "Query", "Pattern", "pattern", "url", "description",
		} {
			if v, ok := m[k]; ok {
				if s, ok := v.(string); ok && s != "" {
					return s
				}
			}
		}
	}
	return e.ToolArgs
}

func (c *ChatModel) shortenDetailPaths(s string) string {
	if s == "" {
		return ""
	}
	if c.cwd != "" {
		cleanCWD := filepath.Clean(c.cwd)
		if cleanCWD != "/" && strings.Contains(s, cleanCWD) {
			s = strings.ReplaceAll(s, cleanCWD+"/", "")
			s = strings.ReplaceAll(s, cleanCWD, ".")
		}
	}
	return s
}

func cleanInlineMarkdown(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "# ")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

func formatEntryDurTag(start, end time.Time) string {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return ""
	}
	d := end.Sub(start)
	if d < 100*time.Millisecond {
		return ""
	}
	return formatShortDuration(d)
}

func formatShortDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	sec := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm%ds", m, sec)
}

func previewOutputLines(s string, maxWidth, maxLines int) []string {
	lines, _ := previewOutputLinesWithCount(s, maxWidth, maxLines)
	return lines
}

func previewOutputLinesWithCount(s string, maxWidth, maxLines int) ([]string, int) {
	var clean []string
	total := 0
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		total++
		if len(clean) < maxLines {
			clean = append(clean, truncateStr(l, maxWidth))
		}
	}
	hidden := total - len(clean)
	if hidden < 0 {
		hidden = 0
	}
	return clean, hidden
}

func indentBlock(s, prefix string) string {
	if s == "" || prefix == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "\n")
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func firstNonEmptyLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			return l
		}
	}
	return ""
}

func tailLines(s string, maxLines int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}

func truncateThought(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n...(truncated)"
}
