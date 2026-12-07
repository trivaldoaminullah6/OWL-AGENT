package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"owl-agent/internal/backend"
)

type rawEnvelope struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	RequestID string          `json:"request_id,omitempty"`
	Request   json.RawMessage `json:"request,omitempty"`
	Response  json.RawMessage `json:"response,omitempty"`
	Event     json.RawMessage `json:"event,omitempty"`
	Message   json.RawMessage `json:"message,omitempty"`

	// system:init / commands_changed fields
	Model          string          `json:"model,omitempty"`
	PermissionMode string          `json:"permissionMode,omitempty"`
	Version        string          `json:"claude_code_version,omitempty"`
	Commands       []rawCommand    `json:"commands,omitempty"`
	Attempt        int             `json:"attempt,omitempty"`
	MaxRetries     int             `json:"max_retries,omitempty"`
	RetryDelayMs   int             `json:"retry_delay_ms,omitempty"`
	ErrorText      string          `json:"error,omitempty"`

	// result fields
	IsError    bool                        `json:"is_error,omitempty"`
	StopReason string                      `json:"stop_reason,omitempty"`
	Result     string                      `json:"result,omitempty"`
	Errors     []string                    `json:"errors,omitempty"`
	Usage      *rawResultUsage             `json:"usage,omitempty"`
	ModelUsage map[string]rawModelUsageRow `json:"modelUsage,omitempty"`
}

type rawCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type rawModel struct {
	Value                 string   `json:"value"`
	ResolvedModel         string   `json:"resolvedModel"`
	DisplayName           string   `json:"displayName"`
	SupportedEffortLevels []string `json:"supportedEffortLevels"`
}

type rawInitResponse struct {
	ClaudeCodeVersion     string       `json:"claude_code_version"`
	CurrentPermissionMode string       `json:"current_permission_mode"`
	Commands              []rawCommand `json:"commands"`
	Models                []rawModel   `json:"models"`
}

type rawControlResponse struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Response  json.RawMessage `json:"response,omitempty"`
	Error     string          `json:"error,omitempty"`
	ErrorCode string          `json:"error_code,omitempty"`
}

type rawControlRequest struct {
	Subtype        string          `json:"subtype"`
	ToolName       string          `json:"tool_name,omitempty"`
	Input          json.RawMessage `json:"input,omitempty"`
	ToolUseID      string          `json:"tool_use_id,omitempty"`
	DecisionReason string          `json:"decision_reason,omitempty"`
}

type rawStreamEvent struct {
	Type         string          `json:"type"`
	Index        int             `json:"index"`
	Delta        json.RawMessage `json:"delta,omitempty"`
	ContentBlock json.RawMessage `json:"content_block,omitempty"`
}

type rawDelta struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Thinking string `json:"thinking,omitempty"`
}

type rawMessageBody struct {
	Role    string            `json:"role"`
	Content []rawContentBlock `json:"content"`
}

type rawContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type rawResultUsage struct {
	InputTokens          *int `json:"input_tokens,omitempty"`
	OutputTokens         *int `json:"output_tokens,omitempty"`
	CacheReadInputTokens *int `json:"cache_read_input_tokens,omitempty"`
}

type rawModelUsageRow struct {
	InputTokens         *int `json:"inputTokens,omitempty"`
	OutputTokens        *int `json:"outputTokens,omitempty"`
	CacheReadTokens     *int `json:"cacheReadInputTokens,omitempty"`
	ContextWindow       *int `json:"contextWindow,omitempty"`
}

func formatUnifiedEditDiff(oldStr, newStr string) string {
	return backend.FormatUnifiedDiff(oldStr, newStr)
}

func summarizeToolInput(name string, raw json.RawMessage) (title string, args string) {
	if len(raw) == 0 {
		return "", ""
	}
	args = strings.TrimSpace(string(raw))
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", args
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "query", "url", "description"} {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s, args
			}
		}
	}
	return "", args
}

func extractToolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err == nil {
		var parts []string
		for _, bl := range blocks {
			if bl.Text != "" {
				parts = append(parts, bl.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return string(raw)
}

func extractPlanBody(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		for _, k := range []string{"plan", "content", "summary", "text"} {
			if v, ok := m[k]; ok {
				if s, ok := v.(string); ok && s != "" {
					return s
				}
			}
		}
	}
	return strings.TrimSpace(string(raw))
}

func extractResultUsage(env *rawEnvelope, sid backend.SessionID) (*backend.TokenUsage, *backend.ContextUpdated) {
	var tok backend.TokenUsage
	hasTok := false
	if env.Usage != nil {
		if env.Usage.InputTokens != nil {
			v := *env.Usage.InputTokens
			tok.Input = &v
			hasTok = true
		}
		if env.Usage.OutputTokens != nil {
			v := *env.Usage.OutputTokens
			tok.Output = &v
			hasTok = true
		}
		if env.Usage.CacheReadInputTokens != nil {
			v := *env.Usage.CacheReadInputTokens
			tok.Cached = &v
			hasTok = true
		}
		if tok.Input != nil && tok.Output != nil {
			total := *tok.Input + *tok.Output
			tok.Total = &total
		}
	}

	var ctxUpd *backend.ContextUpdated
	for _, row := range env.ModelUsage {
		if row.ContextWindow != nil && *row.ContextWindow > 0 {
			size := *row.ContextWindow
			used := 0
			if row.InputTokens != nil {
				used += *row.InputTokens
			}
			if row.CacheReadTokens != nil {
				used += *row.CacheReadTokens
			}
			tok.ContextUsed = &used
			tok.ContextSize = &size
			hasTok = true
			ctxUpd = &backend.ContextUpdated{
				SessionID:   sid,
				ContextUsed: used,
				ContextSize: size,
			}
			break
		}
	}

	if !hasTok {
		return nil, ctxUpd
	}
	return &tok, ctxUpd
}

func extractResultErr(env *rawEnvelope) error {
	if !env.IsError {
		return nil
	}
	if len(env.Errors) > 0 {
		return errors.New(strings.Join(env.Errors, "; "))
	}
	if strings.TrimSpace(env.Result) != "" {
		return errors.New(strings.TrimSpace(env.Result))
	}
	if env.Subtype != "" {
		return fmt.Errorf("claude turn failed (%s)", env.Subtype)
	}
	return errors.New("claude turn failed")
}
