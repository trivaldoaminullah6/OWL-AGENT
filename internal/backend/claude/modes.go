package claude

import (
	"strings"

	"owl-agent/internal/backend"
)

func toClaudeMode(m backend.Mode) string {
	switch m {
	case backend.ModeAcceptEdits:
		return "acceptEdits"
	case backend.ModePlan:
		return "plan"
	case backend.ModeAuto:
		return "auto"
	default:
		return "default"
	}
}

func fromClaudeMode(raw string) backend.Mode {
	switch strings.TrimSpace(raw) {
	case "acceptEdits":
		return backend.ModeAcceptEdits
	case "plan":
		return backend.ModePlan
	case "auto":
		return backend.ModeAuto
	default:
		return backend.ModeDefault
	}
}

func thinkingTokensForLevel(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "low":
		return 4000
	case "medium":
		return 8000
	case "high":
		return 16000
	case "xhigh", "max":
		return 32000
	default:
		return 16000
	}
}
