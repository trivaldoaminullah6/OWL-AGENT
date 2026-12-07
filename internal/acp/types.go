package acp

import (
	"bytes"
	"encoding/json"
)

// RPCMessage represents a generic incoming or outgoing JSON-RPC 2.0 frame.
type RPCMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// NormalizeID produces a canonical map key for JSON-RPC IDs (numeric or string).
func NormalizeID(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return ""
	}
	return string(b)
}

func (m *RPCMessage) HasID() bool {
	return NormalizeID(m.ID) != ""
}

func (m *RPCMessage) IsResponse() bool {
	return m.HasID() && m.Method == ""
}

func (m *RPCMessage) IsNotification() bool {
	return !m.HasID() && m.Method != ""
}

func (m *RPCMessage) IsServerRequest() bool {
	return m.HasID() && m.Method != ""
}

// InitializeResult matches agy acp initialize response.
type InitializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentInfo         AgentInfo         `json:"agentInfo"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
}

type AgentInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type AgentCapabilities struct {
	LoadSession         bool            `json:"loadSession"`
	SessionCapabilities json.RawMessage `json:"sessionCapabilities,omitempty"`
}

// SessionNewResult matches session/new, session/load, and session/resume responses.
type SessionNewResult struct {
	SessionID     string         `json:"sessionId"`
	Models        ModelsState    `json:"models"`
	Modes         ModesState     `json:"modes"`
	ConfigOptions []ConfigOption `json:"configOptions"`
}

type ModelsState struct {
	AvailableModels []ModelInfo `json:"availableModels"`
	CurrentModelID  string      `json:"currentModelId"`
}

type ModelInfo struct {
	ModelID string `json:"modelId"`
	Name    string `json:"name"`
}

type ModesState struct {
	CurrentModeID  string     `json:"currentModeId"`
	AvailableModes []ModeInfo `json:"availableModes"`
}

type ModeInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ConfigOption struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Category     string               `json:"category"`
	Type         string               `json:"type"`
	CurrentValue string               `json:"currentValue"`
	Options      []ConfigOptionChoice `json:"options"`
}

type ConfigOptionChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type SetConfigOptionResult struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

type SessionListResult struct {
	Sessions []SessionSummary `json:"sessions"`
}

type SessionSummary struct {
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	Title     string `json:"title"`
	UpdatedAt string `json:"updatedAt"`
}

// SessionUpdateParams wraps params of a session/update notification.
type SessionUpdateParams struct {
	SessionID string            `json:"sessionId"`
	Update    SessionUpdateBody `json:"update"`
}

type SessionUpdateBody struct {
	SessionUpdate     string             `json:"sessionUpdate"`
	Content           json.RawMessage    `json:"content,omitempty"`
	AvailableCommands []AvailableCommand `json:"availableCommands,omitempty"`
	ConfigOptions     []ConfigOption     `json:"configOptions,omitempty"`
	Used              int                `json:"used,omitempty"`
	Size              int                `json:"size,omitempty"`
	Title             string             `json:"title,omitempty"`

	// Tool call fields
	ToolCallID string          `json:"toolCallId,omitempty"`
	Name       string          `json:"name,omitempty"`
	Args       json.RawMessage `json:"args,omitempty"`
	Status     string          `json:"status,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	RawInput   json.RawMessage `json:"rawInput,omitempty"`
	RawOutput  json.RawMessage `json:"rawOutput,omitempty"`
}

type TextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type AvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// PermissionRequestParams matches params of session/request_permission.
type PermissionRequestParams struct {
	SessionID string             `json:"sessionId"`
	ToolCall  SessionUpdateBody  `json:"toolCall"`
	Options   []PermissionOption `json:"options"`
}

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // allow_once, reject_once, allow_always, reject_always
}

type PromptResult struct {
	StopReason string    `json:"stopReason"`
	Usage      UsageInfo `json:"usage"`
}

type UsageInfo struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	CachedReadTokens int `json:"cachedReadTokens"`
	ThoughtTokens    int `json:"thoughtTokens"`
	TotalTokens      int `json:"totalTokens"`
}

// PromptBlock represents a content item in ACP session/prompt params.prompt.
type PromptBlock struct {
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	MimeType string            `json:"mimeType,omitempty"`
	Data     string            `json:"data,omitempty"`
	Resource *EmbeddedResource `json:"resource,omitempty"`
}

// EmbeddedResource attaches a local file or directory listing to a prompt.
type EmbeddedResource struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
}
