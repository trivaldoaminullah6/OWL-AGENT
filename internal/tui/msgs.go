package tui

import (
	"owl-agent/internal/backend"
	"owl-agent/internal/detect"
	"owl-agent/internal/ninerouter"
)

// BackendEventMsg wraps an event emitted by Backend.Events().
type BackendEventMsg struct {
	Gen   int
	Event backend.Event
}

// BackendClosedMsg signals that the active Backend.Events() channel closed.
type BackendClosedMsg struct {
	Gen int
}

// SessionReadyMsg carries the initialized session state (new or loaded).
type SessionReadyMsg struct {
	Gen    int
	State  backend.SessionState
	IsLoad bool
	Err    error
}

// ConfigAppliedMsg reports completion of SetMode/SetModel/SetThinkingLevel.
type ConfigAppliedMsg struct {
	Err          error
	Seq          int
	ConfigID     string
	PrevMode     backend.Mode
	NewMode      backend.Mode
	ModeName     string
	NewModel     string
	ThoughtLevel string
}

// UsageLoadedMsg carries parsed quota data from Backend.Usage.
type UsageLoadedMsg struct {
	Report *backend.Usage
	Err    error
}

// ModelsLoadedMsg carries models from Backend.ListModels.
type ModelsLoadedMsg struct {
	Models []backend.ModelInfo
	Err    error
}

// SessionsLoadedMsg carries sessions from Backend.ListSessions.
type SessionsLoadedMsg struct {
	Sessions []backend.SessionInfo
	Err      error
}

// ToolsDetectedMsg reports completion of parallel CLI detection (startup or refresh).
type ToolsDetectedMsg struct {
	Statuses []detect.ToolStatus
	Initial  bool
}

// BackendSwitchedMsg reports completion of spawning & initializing a backend on startup or /ai-tool.
type BackendSwitchedMsg struct {
	Backend       backend.Backend
	State         backend.SessionState
	ToolID        string
	ResumedNative bool
	Warning       string
	Err           error
}

// MemoryCompactDoneMsg reports completion of manual /memory compact.
type MemoryCompactDoneMsg struct {
	Summary string
	Err     error
}

// QuitTimeoutMsg clears the double Ctrl+C exit arming state after 2 seconds.
type QuitTimeoutMsg struct {
	Seq int
}

// ErrMsg reports an asynchronous operational error to the TUI.
type ErrMsg struct {
	Err error
}

// FlushChatMsg triggers throttled viewport flushing during active streaming.
type FlushChatMsg struct{}

// FileIndexReadyMsg delivers a lazily built workspace @file index.
type FileIndexReadyMsg struct {
	Root  string
	Index *FileIndex
}

// NineRouterStateMsg delivers an updated snapshot of 9Router status and logs.
type NineRouterStateMsg struct {
	Snapshot ninerouter.Snapshot
	Notice   string
	ChatNote string
}

// NineRouterUpdateMsg delivers the latest npm version check result for 9Router.
type NineRouterUpdateMsg struct {
	LatestVersion string
}

// NineRouterPollMsg polls live startup logs while 9Router is starting.
type NineRouterPollMsg struct{}

// NineRouterExecDoneMsg reports completion of an interactive exec (Terminal UI / update).
type NineRouterExecDoneMsg struct {
	Action ninerouter.MenuAction
	Err    error
}
