package acp

import "encoding/json"

// Event is emitted by Client over Events() for consumption by CLI or TUI layers.
// The acp package intentionally has zero dependency on bubbletea.
type Event interface {
	isACPEvent()
}

type ChunkEvent struct {
	SessionID string
	Text      string
	IsUser    bool
}

func (ChunkEvent) isACPEvent() {}

type ThoughtChunkEvent struct {
	SessionID string
	Text      string
}

func (ThoughtChunkEvent) isACPEvent() {}

// ToolDiff carries a file diff item reported inside ACP tool_call/tool_call_update content.
type ToolDiff struct {
	Path    string
	OldText string
	NewText string
}

type ToolCallEvent struct {
	SessionID  string
	ToolCallID string
	Name       string
	Kind       string
	Title      string
	Status     string
	Args       string
	Diffs      []ToolDiff
}

func (ToolCallEvent) isACPEvent() {}

type ToolCallUpdateEvent struct {
	SessionID  string
	ToolCallID string
	Name       string
	Kind       string
	Title      string
	Status     string
	Args       string
	Output     string
	Diffs      []ToolDiff
}

func (ToolCallUpdateEvent) isACPEvent() {}

type PermissionEvent struct {
	RequestID json.RawMessage
	SessionID string
	ToolName  string
	Kind      string
	Title     string
	Args      string
	Options   []PermissionOption
}

func (PermissionEvent) isACPEvent() {}

type CommandsUpdatedEvent struct {
	SessionID string
	Commands  []AvailableCommand
}

func (CommandsUpdatedEvent) isACPEvent() {}

type ConfigUpdatedEvent struct {
	SessionID     string
	ConfigOptions []ConfigOption
}

func (ConfigUpdatedEvent) isACPEvent() {}

type UsageUpdateEvent struct {
	SessionID string
	Used      int
	Size      int
}

func (UsageUpdateEvent) isACPEvent() {}

type SessionInfoEvent struct {
	SessionID string
	Title     string
}

func (SessionInfoEvent) isACPEvent() {}

type PromptDoneEvent struct {
	SessionID  string
	StopReason string
	Usage      UsageInfo
	Err        error
}

func (PromptDoneEvent) isACPEvent() {}

type ProcessErrEvent struct {
	Err error
}

func (ProcessErrEvent) isACPEvent() {}
