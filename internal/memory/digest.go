package memory

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxTurns        = 50
	maxReads        = 20
	maxCommands     = 10
	maxPinned       = 5
	maxPinChars     = 200
	maxGoalChars    = 500
	maxPromptChar   = 400
	maxResultChar   = 600
	maxCmdChars     = 140
	maxCmdSummary   = 160
	maxPlanItems    = 15
	maxPlanText     = 160
	maxDigestWindow = 8 * 1024
)

// CollapseCodeFences replaces fenced code blocks exceeding maxLines with a compact placeholder.
func CollapseCodeFences(s string, maxLines int) string {
	if maxLines <= 0 {
		maxLines = 8
	}
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var out []string
	i := 0
	for i < len(lines) {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "```") {
			lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			if lang == "" {
				lang = "text"
			}
			j := i + 1
			for j < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[j]), "```") {
				j++
			}
			if j < len(lines) {
				innerCount := j - (i + 1)
				if innerCount > maxLines {
					out = append(out, fmt.Sprintf("[code: %s, %d lines]", lang, innerCount))
					i = j + 1
					continue
				}
				out = append(out, lines[i:j+1]...)
				i = j + 1
				continue
			}
		}
		out = append(out, lines[i])
		i++
	}
	return strings.Join(out, "\n")
}

// DigestUserPrompt redacts, collapses large code blocks, and trims head to maxPromptChar runes.
func DigestUserPrompt(raw string) string {
	s := CollapseCodeFences(Redact(headWindow(raw, maxDigestWindow)), 8)
	s = collapseBlankSpace(s)
	return trimHeadRunes(s, maxPromptChar)
}

// DigestAssistantTail redacts, collapses large code blocks, and takes the tail <= maxResultChar runes,
// aligned near a paragraph/sentence/word boundary because conclusions and next steps live at the end.
func DigestAssistantTail(raw string) string {
	s := CollapseCodeFences(Redact(tailWindow(raw, maxDigestWindow)), 8)
	s = collapseBlankSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxResultChar {
		return s
	}

	tail := string(r[len(r)-maxResultChar:])
	// Advance past partial first word/sentence when possible without losing too much content.
	if idx := strings.Index(tail, "\n"); idx > 0 && idx < len(tail)/3 {
		tail = tail[idx+1:]
	} else if idx := strings.Index(tail, ". "); idx > 0 && idx < len(tail)/3 {
		tail = tail[idx+2:]
	} else if idx := strings.IndexFunc(tail, unicode.IsSpace); idx > 0 && idx < 40 {
		tail = tail[idx+1:]
	}
	tail = strings.TrimSpace(tail)
	if tail == "" {
		tail = strings.TrimSpace(string(r[len(r)-maxResultChar:]))
	}
	return "..." + tail
}

// DigestCommandSummary redacts command output and returns the single most informative line.
func DigestCommandSummary(cmd string, ok bool, out string) string {
	win := tailWindow(out, maxDigestWindow)
	if !ok {
		win = headWindow(out, maxDigestWindow)
	}
	cleaned := RedactCommandOutput(cmd, win)
	if cleaned == "[output disembunyikan: file sensitif]" {
		return cleaned
	}
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(cleaned, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if t != "" {
			lines = append(lines, t)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	picked := lines[len(lines)-1]
	if !ok {
		picked = lines[0]
		for _, l := range lines {
			low := strings.ToLower(l)
			if strings.Contains(low, "error") || strings.Contains(low, "fail") || strings.Contains(low, "panic") {
				picked = l
				break
			}
		}
	}
	return trimHeadRunes(picked, maxCmdSummary)
}

// ExtractPlanFromTodoArgs parses Claude TodoWrite arguments into normalized PlanItem entries.
func ExtractPlanFromTodoArgs(argsJSON string) []PlanItem {
	if strings.TrimSpace(argsJSON) == "" {
		return nil
	}
	var parsed struct {
		Todos []struct {
			Content string `json:"content"`
			Text    string `json:"text"`
			Status  string `json:"status"`
		} `json:"todos"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &parsed); err != nil || len(parsed.Todos) == 0 {
		return nil
	}
	var items []PlanItem
	for _, t := range parsed.Todos {
		txt := t.Content
		if txt == "" {
			txt = t.Text
		}
		txt = trimHeadRunes(strings.TrimSpace(Redact(txt)), maxPlanText)
		if txt == "" {
			continue
		}
		items = append(items, PlanItem{
			Text:   txt,
			Status: normalizePlanStatus(t.Status),
		})
		if len(items) >= maxPlanItems {
			break
		}
	}
	return items
}

// ExtractPlanFromProposal extracts plan steps from a PlanProposal text into PlanItem entries.
func ExtractPlanFromProposal(title, planText string) []PlanItem {
	raw := Redact(planText)
	var items []PlanItem
	for _, l := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		status := "pending"
		switch {
		case strings.HasPrefix(t, "- [x] "), strings.HasPrefix(t, "- [X] "):
			status = "done"
			t = strings.TrimSpace(t[6:])
		case strings.HasPrefix(t, "- [~] "):
			status = "in_progress"
			t = strings.TrimSpace(t[6:])
		case strings.HasPrefix(t, "- [ ] "):
			t = strings.TrimSpace(t[6:])
		case strings.HasPrefix(t, "- "), strings.HasPrefix(t, "* "):
			t = strings.TrimSpace(t[2:])
		default:
			t = trimListPrefix(t)
		}
		t = trimHeadRunes(t, maxPlanText)
		if t == "" {
			continue
		}
		items = append(items, PlanItem{Text: t, Status: status})
		if len(items) >= maxPlanItems {
			break
		}
	}
	if len(items) == 0 && strings.TrimSpace(title) != "" {
		items = append(items, PlanItem{
			Text:   trimHeadRunes(strings.TrimSpace(Redact(title)), maxPlanText),
			Status: "pending",
		})
	}
	return items
}

func trimListPrefix(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(s) && (s[i] == '.' || s[i] == ')') && s[i+1] == ' ' {
		return strings.TrimSpace(s[i+2:])
	}
	return s
}

func normalizePlanStatus(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "completed", "done":
		return "done"
	case "in_progress", "running", "active":
		return "in_progress"
	default:
		return "pending"
	}
}

func collapseBlankSpace(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var out []string
	blankRun := 0
	for _, l := range lines {
		t := strings.TrimRight(l, " \t")
		if t == "" {
			blankRun++
			if blankRun <= 1 {
				out = append(out, "")
			}
			continue
		}
		blankRun = 0
		out = append(out, t)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func headWindow(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func tailWindow(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

func trimHeadRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return strings.TrimSpace(string(r[:max-3])) + "..."
}
