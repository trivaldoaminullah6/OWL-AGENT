package backend

// Event is a backend-agnostic update emitted on Backend.Events().
type Event interface {
	isBackendEvent()
}

// ErrorKind categorizes structured backend errors.
type ErrorKind string

const (
	ErrorAuth      ErrorKind = "auth"
	ErrorRateLimit ErrorKind = "rate-limit"
	ErrorCrash     ErrorKind = "crash"
	ErrorProtocol  ErrorKind = "protocol"
	ErrorGeneric   ErrorKind = "error"
)

// TextDelta carries streamed user or assistant message text.
type TextDelta struct {
	SessionID SessionID
	Text      string
	IsUser    bool
}

func (TextDelta) isBackendEvent() {}

// ThoughtDelta carries streamed model reasoning/thinking text.
type ThoughtDelta struct {
	SessionID SessionID
	Text      string
}

func (ThoughtDelta) isBackendEvent() {}

// ToolCallEvent represents tool call creation, progress, or completion.
type ToolCallEvent struct {
	SessionID  SessionID
	ToolCallID string
	Name       string
	Kind       string
	Title      string
	Status     string
	Args       string
	Output     string
}

func (ToolCallEvent) isBackendEvent() {}

// DiffEvent carries a file diff hunk produced during a turn.
type DiffEvent struct {
	SessionID SessionID
	Path      string
	Hunk      string
}

func (DiffEvent) isBackendEvent() {}

// PermissionRequest asks the user to approve or deny a tool action.
type PermissionRequest struct {
	RequestID string
	SessionID SessionID
	ToolName  string
	Kind      string
	Title     string
	Args      string
	Options   []PermissionOption
}

func (PermissionRequest) isBackendEvent() {}

// PlanProposal carries a proposed execution plan waiting for user approval.
type PlanProposal struct {
	RequestID string
	SessionID SessionID
	Title     string
	Plan      string
	Options   []PermissionOption
}

func (PlanProposal) isBackendEvent() {}

// PlanItem represents one structured to-do/plan step reported by a backend.
type PlanItem struct {
	Text   string
	Status string // "pending" | "in_progress" | "done"
}

// PlanEvent updates the current structured plan/to-do state (e.g. Claude TodoWrite).
type PlanEvent struct {
	SessionID SessionID
	Items     []PlanItem
}

func (PlanEvent) isBackendEvent() {}

// ModeChanged synchronizes the active normalized execution mode.
type ModeChanged struct {
	SessionID SessionID
	Mode      Mode
}

func (ModeChanged) isBackendEvent() {}

// ModelChanged synchronizes the active model and optional thinking level.
type ModelChanged struct {
	SessionID    SessionID
	Model        string
	ThoughtLevel string
}

func (ModelChanged) isBackendEvent() {}

// ContextUpdated updates live session context-window usage outside TurnEnd.
type ContextUpdated struct {
	SessionID   SessionID
	ContextUsed int
	ContextSize int
}

func (ContextUpdated) isBackendEvent() {}

// CommandsUpdated replaces the active backend's dynamic slash command list.
type CommandsUpdated struct {
	SessionID SessionID
	Commands  []Command
}

func (CommandsUpdated) isBackendEvent() {}

// SessionInfoUpdated updates session metadata such as title.
type SessionInfoUpdated struct {
	SessionID SessionID
	Title     string
}

func (SessionInfoUpdated) isBackendEvent() {}

// TurnEnd signals completion of a prompt turn.
type TurnEnd struct {
	SessionID  SessionID
	StopReason string
	Usage      *TokenUsage
	Err        error
}

func (TurnEnd) isBackendEvent() {}

// ErrorEvent carries a structured error from the backend process.
type ErrorEvent struct {
	Kind ErrorKind
	Err  error
}

func (ErrorEvent) isBackendEvent() {}
