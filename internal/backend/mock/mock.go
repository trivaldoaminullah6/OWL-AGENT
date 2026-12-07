package mock

import (
	"context"
	"sync"

	"owl-agent/internal/backend"
)

// PermissionDecision records one RespondPermission call on Mock.
type PermissionDecision struct {
	RequestID string
	Decision  backend.Decision
}

// Mock is a configurable in-memory backend.Backend for TUI and contract testing.
type Mock struct {
	mu sync.Mutex

	ToolID      string
	ToolName    string
	ToolVersion string
	Caps        backend.Capabilities

	events     chan backend.Event
	closeOnce  sync.Once
	closed     bool

	Started       bool
	Closed        bool
	NewSessCalls  int
	LoadedSessID  backend.SessionID
	CancelCalls   int
	LastInput     backend.Input
	ConfigSetID   string
	ConfigSetVal  string
	SetModeCalls  []backend.Mode
	PermDecisions []PermissionDecision

	Sessions    []backend.SessionInfo
	Models      []backend.ModelInfo
	Thinking    []string
	UsageReport *backend.Usage
	UsageErr    error
	PromptErr   error
	ResumeErr   error
	SetModeErr  error
	CommandsVal []backend.Command

	State  backend.SessionState
	Tokens map[backend.SessionID]backend.TokenUsage
}

// New constructs a Mock backend pre-populated with realistic Antigravity-like defaults.
func New() *Mock {
	return &Mock{
		ToolID:      "mock",
		ToolName:    "mock-cli",
		ToolVersion: "1.0.0",
		Caps: backend.Capabilities{
			Plan:            true,
			Modes:           true,
			Resume:          true,
			Cancel:          true,
			DynamicCommands: true,
			Images:          true,
			Models:          true,
			ModelSwitch:     true,
			ThinkingLevel:   true,
			Usage:           true,
			TokenCounts:     true,
			ContextWindow:   true,
			SupportedModes:  append([]backend.Mode(nil), backend.DefaultModeOrder...),
		},
		events: make(chan backend.Event, 256),
		Sessions: []backend.SessionInfo{
			{ID: "old-1", ToolID: "mock", CWD: "/tmp", Title: "Previous Work"},
		},
		Models: []backend.ModelInfo{
			{ID: "gemini-4-neon", Label: "Gemini 4 Neon", Provider: "google", Thinking: []string{"low", "medium", "high", "xhigh"}, Current: true},
			{ID: "gemini-4-carbon", Label: "Gemini 4 Carbon", Provider: "google", Thinking: []string{"low", "medium", "high"}},
		},
		Thinking: []string{"low", "medium", "high", "xhigh"},
		State: backend.SessionState{
			SessionID:     "sess-1",
			Model:         "gemini-4-neon",
			ThoughtLevel:  "high",
			Mode:          backend.ModeDefault,
			SupportedMode: append([]backend.Mode(nil), backend.DefaultModeOrder...),
		},
		Tokens: make(map[backend.SessionID]backend.TokenUsage),
	}
}

func (m *Mock) ID() string   { return m.ToolID }
func (m *Mock) Name() string { return m.ToolName }
func (m *Mock) Version() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ToolVersion
}
func (m *Mock) Capabilities() backend.Capabilities {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Caps
}

func (m *Mock) Events() <-chan backend.Event { return m.events }

func (m *Mock) Emit(ev backend.Event) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return
	}
	m.events <- ev
}

func (m *Mock) Start(_ context.Context, _ backend.StartOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Started = true
	return nil
}

func (m *Mock) Close() error {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.Closed = true
		m.closed = true
		m.mu.Unlock()
		close(m.events)
	})
	return nil
}

func (m *Mock) NewSession(_ context.Context, _ backend.SessionOptions) (backend.SessionState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.NewSessCalls++
	st := m.State
	if m.NewSessCalls > 1 {
		st.SessionID = backend.SessionID("sess-new-2")
	}
	st.Models = append([]backend.ModelInfo(nil), m.Models...)
	st.Thinking = append([]string(nil), m.Thinking...)
	st.SupportedMode = append([]backend.Mode(nil), m.Caps.SupportedModes...)
	return st, nil
}

func (m *Mock) ResumeSession(_ context.Context, id backend.SessionID, _ string) (backend.SessionState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ResumeErr != nil {
		return backend.SessionState{}, m.ResumeErr
	}
	m.LoadedSessID = id
	st := m.State
	st.SessionID = id
	st.Models = append([]backend.ModelInfo(nil), m.Models...)
	st.Thinking = append([]string(nil), m.Thinking...)
	st.SupportedMode = append([]backend.Mode(nil), m.Caps.SupportedModes...)
	return st, nil
}

func (m *Mock) SilentResumeSession(ctx context.Context, id backend.SessionID, cwd string) (backend.SessionState, error) {
	return m.ResumeSession(ctx, id, cwd)
}

func (m *Mock) ListSessions(_ context.Context) ([]backend.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.Caps.Resume {
		return nil, backend.ErrUnsupported
	}
	return append([]backend.SessionInfo(nil), m.Sessions...), nil
}

func (m *Mock) Prompt(_ context.Context, id backend.SessionID, input backend.Input) error {
	m.mu.Lock()
	m.LastInput = input
	err := m.PromptErr
	m.mu.Unlock()
	return err
}

func (m *Mock) Cancel(_ context.Context, _ backend.SessionID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CancelCalls++
	return nil
}

func (m *Mock) SetMode(_ context.Context, id backend.SessionID, mode backend.Mode) error {
	m.mu.Lock()
	err := m.SetModeErr
	if err != nil {
		m.mu.Unlock()
		return err
	}
	m.ConfigSetID = "mode"
	m.ConfigSetVal = string(mode)
	m.SetModeCalls = append(m.SetModeCalls, mode)
	m.State.Mode = mode
	m.mu.Unlock()
	m.Emit(backend.ModeChanged{SessionID: id, Mode: mode})
	return nil
}

func (m *Mock) SetModel(_ context.Context, id backend.SessionID, model string) error {
	m.mu.Lock()
	if !m.Caps.ModelSwitch {
		m.mu.Unlock()
		return backend.ErrUnsupported
	}
	m.ConfigSetID = "model"
	m.ConfigSetVal = model
	m.State.Model = model
	for i := range m.Models {
		m.Models[i].Current = m.Models[i].ID == model
	}
	th := m.State.ThoughtLevel
	m.mu.Unlock()
	m.Emit(backend.ModelChanged{SessionID: id, Model: model, ThoughtLevel: th})
	return nil
}

func (m *Mock) SetThinkingLevel(_ context.Context, id backend.SessionID, level string) error {
	m.mu.Lock()
	if !m.Caps.ThinkingLevel {
		m.mu.Unlock()
		return backend.ErrUnsupported
	}
	m.ConfigSetID = "thought_level"
	m.ConfigSetVal = level
	m.State.ThoughtLevel = level
	mod := m.State.Model
	m.mu.Unlock()
	m.Emit(backend.ModelChanged{SessionID: id, Model: mod, ThoughtLevel: level})
	return nil
}

func (m *Mock) ListModels(_ context.Context) ([]backend.ModelInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.Caps.Models {
		return nil, backend.ErrUnsupported
	}
	return append([]backend.ModelInfo(nil), m.Models...), nil
}

func (m *Mock) CurrentModel(_ context.Context, _ backend.SessionID) (backend.ModelInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, md := range m.Models {
		if md.ID == m.State.Model || md.Current {
			md.Current = true
			return md, nil
		}
	}
	return backend.ModelInfo{ID: m.State.Model, Label: m.State.Model, Current: true}, nil
}

func (m *Mock) Commands() []backend.Command {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]backend.Command(nil), m.CommandsVal...)
}

func (m *Mock) Usage(_ context.Context) (*backend.Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.Caps.Usage {
		return nil, backend.ErrUnsupported
	}
	if m.UsageErr != nil {
		return nil, m.UsageErr
	}
	return m.UsageReport, nil
}

func (m *Mock) SessionTokens(id backend.SessionID) (backend.TokenUsage, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.Tokens[id]
	return t, ok
}

func (m *Mock) RespondPermission(_ context.Context, reqID string, d backend.Decision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.PermDecisions = append(m.PermDecisions, PermissionDecision{RequestID: reqID, Decision: d})
	return nil
}
