package backend

import (
	"encoding/json"
	"strings"
)

const maxLCSCells = 250000

// FormatUnifiedDiff renders a line-level unified diff with '+' and '-' prefixes
// and up to 2 lines of surrounding context.
func FormatUnifiedDiff(oldText, newText string) string {
	oldNorm := strings.ReplaceAll(oldText, "\r\n", "\n")
	newNorm := strings.ReplaceAll(newText, "\r\n", "\n")
	if oldNorm == "" && newNorm == "" {
		return ""
	}
	if oldNorm == "" {
		lines := splitDiffLines(newNorm)
		var b strings.Builder
		b.WriteString("@@ new file @@\n")
		for _, l := range lines {
			b.WriteString("+" + l + "\n")
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	if newNorm == "" {
		lines := splitDiffLines(oldNorm)
		var b strings.Builder
		b.WriteString("@@ deleted @@\n")
		for _, l := range lines {
			b.WriteString("-" + l + "\n")
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	if oldNorm == newNorm {
		return ""
	}

	oldLines := splitDiffLines(oldNorm)
	newLines := splitDiffLines(newNorm)
	ops := computeLineDiffOps(oldLines, newLines)

	// Collect indices of changed ops and include +/- 2 context lines around each change.
	keep := make([]bool, len(ops))
	hasChange := false
	for i, op := range ops {
		if op.kind == ' ' {
			continue
		}
		hasChange = true
		start := i - 2
		if start < 0 {
			start = 0
		}
		end := i + 2
		if end >= len(ops) {
			end = len(ops) - 1
		}
		for k := start; k <= end; k++ {
			keep[k] = true
		}
	}
	if !hasChange {
		return ""
	}

	var b strings.Builder
	b.WriteString("@@ edit @@\n")
	prevKept := false
	for i, op := range ops {
		if !keep[i] {
			prevKept = false
			continue
		}
		if !prevKept && i > 0 && b.Len() > len("@@ edit @@\n") {
			b.WriteString("@@ ... @@\n")
		}
		b.WriteByte(op.kind)
		b.WriteString(op.line)
		b.WriteByte('\n')
		prevKept = true
	}
	return strings.TrimSuffix(b.String(), "\n")
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

func splitDiffLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func computeLineDiffOps(oldLines, newLines []string) []diffOp {
	m, n := len(oldLines), len(newLines)
	if m*n > maxLCSCells {
		ops := make([]diffOp, 0, m+n)
		for _, l := range oldLines {
			ops = append(ops, diffOp{kind: '-', line: l})
		}
		for _, l := range newLines {
			ops = append(ops, diffOp{kind: '+', line: l})
		}
		return ops
	}

	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	ops := make([]diffOp, 0, m+n)
	i, j := 0, 0
	for i < m && j < n {
		if oldLines[i] == newLines[j] {
			ops = append(ops, diffOp{kind: ' ', line: oldLines[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, diffOp{kind: '-', line: oldLines[i]})
			i++
		} else {
			ops = append(ops, diffOp{kind: '+', line: newLines[j]})
			j++
		}
	}
	for ; i < m; i++ {
		ops = append(ops, diffOp{kind: '-', line: oldLines[i]})
	}
	for ; j < n; j++ {
		ops = append(ops, diffOp{kind: '+', line: newLines[j]})
	}
	return ops
}

// ExtractDiffsFromToolCall normalizes edit/write tool arguments (or unified diff outputs)
// from both Antigravity (`agy`) and Claude CLI into DiffEvent entries.
func ExtractDiffsFromToolCall(toolName, argsJSON, output string) []DiffEvent {
	norm := strings.ToLower(strings.TrimSpace(toolName))
	var args map[string]any
	if strings.TrimSpace(argsJSON) != "" {
		_ = json.Unmarshal([]byte(argsJSON), &args)
	}

	var diffs []DiffEvent
	if args != nil {
		path := firstStringField(args, "Path", "file_path", "path", "TargetFile", "target_file")
		switch norm {
		case "edit_file", "edit":
			if oldStr, newStr, ok := extractOldNewPair(args); ok {
				if hunk := FormatUnifiedDiff(oldStr, newStr); hunk != "" {
					diffs = append(diffs, DiffEvent{Path: path, Hunk: hunk})
				}
			}
			for _, pair := range extractPairArray(args, "Edits", "edits") {
				if hunk := FormatUnifiedDiff(pair[0], pair[1]); hunk != "" {
					diffs = append(diffs, DiffEvent{Path: path, Hunk: hunk})
				}
			}
		case "multiedit":
			for _, pair := range extractPairArray(args, "edits", "Edits") {
				if hunk := FormatUnifiedDiff(pair[0], pair[1]); hunk != "" {
					diffs = append(diffs, DiffEvent{Path: path, Hunk: hunk})
				}
			}
		case "replace_file_content":
			oldStr := firstStringField(args, "TargetContent")
			newStr := firstStringField(args, "ReplacementContent")
			if oldStr != "" || newStr != "" {
				if hunk := FormatUnifiedDiff(oldStr, newStr); hunk != "" {
					diffs = append(diffs, DiffEvent{Path: path, Hunk: hunk})
				}
			}
		case "multi_replace_file_content":
			for _, pair := range extractPairArray(args, "ReplacementChunks", "replacement_chunks") {
				if hunk := FormatUnifiedDiff(pair[0], pair[1]); hunk != "" {
					diffs = append(diffs, DiffEvent{Path: path, Hunk: hunk})
				}
			}
		case "write_file", "write", "write_to_file":
			content := firstStringField(args, "Content", "content", "CodeContent")
			if content != "" {
				if hunk := FormatUnifiedDiff("", content); hunk != "" {
					diffs = append(diffs, DiffEvent{Path: path, Hunk: hunk})
				}
			}
		}
	}

	if len(diffs) == 0 && looksLikeUnifiedDiff(output) {
		path := ""
		if args != nil {
			path = firstStringField(args, "Path", "file_path", "path", "TargetFile", "target_file")
		}
		diffs = append(diffs, DiffEvent{Path: path, Hunk: strings.TrimSpace(output)})
	}
	return diffs
}

func firstStringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func extractOldNewPair(m map[string]any) (string, string, bool) {
	if _, hasTarget := m["Target"]; hasTarget {
		oldStr, _ := m["Target"].(string)
		newStr, _ := m["Replacement"].(string)
		if oldStr != "" || newStr != "" {
			return oldStr, newStr, true
		}
	}
	if _, hasOld := m["old_string"]; hasOld {
		oldStr, _ := m["old_string"].(string)
		newStr, _ := m["new_string"].(string)
		if oldStr != "" || newStr != "" {
			return oldStr, newStr, true
		}
	}
	if _, hasTarget := m["TargetContent"]; hasTarget {
		oldStr, _ := m["TargetContent"].(string)
		newStr, _ := m["ReplacementContent"].(string)
		if oldStr != "" || newStr != "" {
			return oldStr, newStr, true
		}
	}
	return "", "", false
}

func extractPairArray(m map[string]any, keys ...string) [][2]string {
	var pairs [][2]string
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		arr, ok := raw.([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if oldStr, newStr, ok := extractOldNewPair(obj); ok {
				pairs = append(pairs, [2]string{oldStr, newStr})
			}
		}
	}
	return pairs
}

func looksLikeUnifiedDiff(s string) bool {
	if strings.TrimSpace(s) == "" || !strings.Contains(s, "@@") {
		return false
	}
	var hasPlus, hasMinus bool
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
			hasPlus = true
		}
		if strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---") {
			hasMinus = true
		}
	}
	return hasPlus || hasMinus
}
