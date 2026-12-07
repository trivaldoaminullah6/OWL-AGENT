package backend

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"owl-agent/internal/debuglog"
)

// ErrUnsupported indicates the active backend does not support a requested feature.
var ErrUnsupported = errors.New("feature unsupported by active backend")

// SessionID identifies a backend conversation session.
type SessionID string

// Mode is OWL-AGENT's normalized execution mode.
type Mode string

const (
	ModeDefault     Mode = "default"
	ModeAcceptEdits Mode = "accept-edits"
	ModePlan        Mode = "plan"
	ModeAuto        Mode = "auto"
)

// DefaultModeOrder is the Shift+Tab mode cycle order (plan placed before auto).
var DefaultModeOrder = []Mode{
	ModeDefault,
	ModeAcceptEdits,
	ModePlan,
	ModeAuto,
}

// ModeLabel returns a human-friendly display name for a normalized Mode.
func ModeLabel(m Mode) string {
	switch m {
	case ModeDefault:
		return "Default"
	case ModeAcceptEdits:
		return "Accept edits"
	case ModePlan:
		return "Plan"
	case ModeAuto:
		return "Auto"
	default:
		if m == "" {
			return "Default"
		}
		return string(m)
	}
}

// Capabilities declares which features an active backend supports so the TUI
// can gate UI controls without assuming parity across CLIs.
type Capabilities struct {
	Plan            bool
	Modes           bool
	Resume          bool
	Cancel          bool
	DynamicCommands bool
	Images          bool
	Models          bool
	ModelSwitch     bool
	ThinkingLevel   bool
	Usage           bool
	TokenCounts     bool
	ContextWindow   bool
	SupportedModes  []Mode
}

// StartOptions configures backend process startup.
type StartOptions struct {
	BinPath      string
	Agent        string
	Mode         Mode
	Sandbox      bool
	AddDirs      []string
	Logger       *debuglog.Logger
	ExtraEnv     []string
	OverrideArgs []string
}

// SessionOptions configures creating or resuming a session.
type SessionOptions struct {
	CWD   string
	Model string
	Mode  Mode
}

// SessionState captures the active session metadata after NewSession/ResumeSession.
type SessionState struct {
	SessionID     SessionID
	Model         string
	ThoughtLevel  string
	Mode          Mode
	Models        []ModelInfo
	Thinking      []string
	SupportedMode []Mode
}

// SessionInfo describes a saved session returned by ListSessions.
type SessionInfo struct {
	ID        SessionID
	ToolID    string
	CWD       string
	Title     string
	UpdatedAt string
}

// ImageAttachment carries an image attached via clipboard paste or @file.
type ImageAttachment struct {
	Label      string
	MimeType   string
	Base64Data string
}

// FileAttachment carries an embedded file/directory resource resolved from @file.
type FileAttachment struct {
	Label    string
	URI      string
	MimeType string
	Text     string
}

// Input is the multimodal prompt payload sent to Backend.Prompt.
type Input struct {
	SystemContext string
	Text          string
	Images        []ImageAttachment
	Files         []FileAttachment
}

// FormatPromptText prepends systemContext (e.g. compiled all-md rules) to userText
// unless systemContext is empty or userText is an agent slash command.
func FormatPromptText(systemContext, userText string) string {
	sys := strings.TrimSpace(systemContext)
	if sys == "" {
		return userText
	}
	trimmedUser := strings.TrimSpace(userText)
	if strings.HasPrefix(trimmedUser, "/") {
		return userText
	}
	if trimmedUser == "" {
		return sys
	}
	return sys + "\n\n<user_prompt>\n" + userText + "\n</user_prompt>"
}

// Decision answers a pending PermissionRequest.
type Decision struct {
	OptionID  string
	Cancelled bool
}

// ModelInfo describes an available model across backends.
type ModelInfo struct {
	ID       string
	Label    string
	Provider string
	Thinking []string
	Current  bool
}

// TokenUsage holds token counts reported by a CLI. Nil fields mean "not reported".
type TokenUsage struct {
	Input       *int
	Output      *int
	Cached      *int
	Total       *int
	ContextUsed *int
	ContextSize *int
}

// QuotaItem represents one quota bucket reported by a backend's usage source.
type QuotaItem struct {
	Group             string
	Name              string
	Used              *float64
	Max               *float64
	RemainingFraction *float64
	ResetAt           *time.Time
	Raw               json.RawMessage
}

// Usage describes account quota information returned by Backend.Usage.
type Usage struct {
	Source    string
	FetchedAt time.Time
	Items     []QuotaItem
}

// Command describes a dynamic slash command exposed by a backend.
type Command struct {
	Name        string
	Description string
	Source      string // e.g. "agy" or "claude"
}

// PermissionOption describes one user-selectable option on a PermissionRequest.
type PermissionOption struct {
	ID    string
	Label string
	Kind  string
}

// Backend is the unified contract implemented by Antigravity, Claude, and Mock backends.
type Backend interface {
	ID() string
	Name() string
	Version() string
	Capabilities() Capabilities

	Start(ctx context.Context, opts StartOptions) error
	Close() error

	NewSession(ctx context.Context, opts SessionOptions) (SessionState, error)
	ResumeSession(ctx context.Context, id SessionID, cwd string) (SessionState, error)
	ListSessions(ctx context.Context) ([]SessionInfo, error)

	Prompt(ctx context.Context, id SessionID, input Input) error
	Cancel(ctx context.Context, id SessionID) error
	Events() <-chan Event

	SetMode(ctx context.Context, id SessionID, mode Mode) error
	SetModel(ctx context.Context, id SessionID, model string) error
	SetThinkingLevel(ctx context.Context, id SessionID, level string) error
	ListModels(ctx context.Context) ([]ModelInfo, error)
	CurrentModel(ctx context.Context, id SessionID) (ModelInfo, error)

	Commands() []Command
	Usage(ctx context.Context) (*Usage, error)
	SessionTokens(id SessionID) (TokenUsage, bool)
	RespondPermission(ctx context.Context, reqID string, d Decision) error
}

// SilentResumer is an optional capability for backends that can attach to an existing
// session without replaying chat history into the event stream (e.g. ACP session/resume).
type SilentResumer interface {
	SilentResumeSession(ctx context.Context, id SessionID, cwd string) (SessionState, error)
}
