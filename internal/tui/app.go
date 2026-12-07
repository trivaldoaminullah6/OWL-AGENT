package tui

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"owl-agent/internal/backend"
	"owl-agent/internal/commands"
	"owl-agent/internal/config"
	"owl-agent/internal/detect"
	"owl-agent/internal/knowledge"
)

// RunConfig configures the interactive TUI session.
type RunConfig struct {
	Backend          backend.Backend
	InitialSession   *backend.SessionState
	InitialSessionID string
	InitialModel     string
	InitialMode      string
	PreferredTool    string
	RulesDir         string
	Version          string
	CWD              string
	Config           config.Config
	NoColor          bool
	DebugPath        string
	Warning          string

	DetectFn       func(context.Context) []detect.ToolStatus
	BackendFactory func(ctx context.Context, toolID string) (backend.Backend, backend.SessionState, string, error)
}

// Model is the root Bubble Tea model for OWL-AGENT.
type Model struct {
	backend        backend.Backend
	backendGen     int
	detectFn       func(context.Context) []detect.ToolStatus
	backendFactory func(ctx context.Context, toolID string) (backend.Backend, backend.SessionState, string, error)
	onAttach       func(b backend.Backend, gen int)

	reg     *commands.Registry
	router  *commands.Router
	chat    ChatModel
	input   InputModel
	spinner spinner.Model
	modal   ModalState
	header  HeaderState
	theme   Theme
	cfg     config.Config

	sessionID        backend.SessionID
	initialSessionID string
	initialModel     string
	initialMode      string
	preferredTool     string
	rulesDir          string
	allMDMode         string
	allMDSelected     map[string]bool
	allKnowledge      knowledge.Bundle
	knowledge         knowledge.Bundle
	injectedRulesHash map[backend.SessionID]string
	pendingRulesHash  string
	pendingRulesSID   backend.SessionID
	cwd               string

	toolStatuses  []detect.ToolStatus
	activeToolID  string
	checkingTools bool
	noReadyTool   bool

	availableModels []backend.ModelInfo
	thinkingLevels  []string
	supportedModes  []backend.Mode
	configSeq       int

	autoConfirmed     bool
	pendingAutoText   string
	pendingAutoAttach []AttachedImage

	streaming     bool
	turnStartedAt time.Time
	quitArmed     bool
	quitSeq   int
	width     int
	height    int

	saveConfigFn    func(string, config.Config) error
	readClipImageFn func(context.Context) (*AttachedImage, error)
	readClipTextFn  func(context.Context) (string, error)
	writeClipTextFn func(context.Context, string) error
}

// NewModel constructs a Model ready for tea.NewProgram or unit testing.
func NewModel(b backend.Backend, rc RunConfig) Model {
	reg := commands.NewRegistry()
	router := commands.NewRouter(reg)
	theme := NewTheme(rc.Config.Theme, rc.NoColor)
	w, h := 100, 32

	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	if !theme.NoColor {
		sp.Style = theme.ProcessRunning
	}

	checking := b == nil && rc.DetectFn != nil
	var statuses []detect.ToolStatus
	if checking {
		statuses = detect.InitialCheckingStatuses()
	}

	selMap := make(map[string]bool, len(rc.Config.General.AllMDSelected))
	for _, s := range rc.Config.General.AllMDSelected {
		if t := strings.TrimSpace(s); t != "" {
			selMap[t] = true
		}
	}

	m := Model{
		backend:           b,
		backendGen:        1,
		detectFn:          rc.DetectFn,
		backendFactory:    rc.BackendFactory,
		reg:               reg,
		router:            router,
		chat:              NewChatModel(theme, w, 18),
		input:             NewInputModel(theme, reg, w),
		spinner:           sp,
		header: HeaderState{
			Version:       rc.Version,
			CWD:           rc.CWD,
			DebugPath:     rc.DebugPath,
			LocalCmdCount: len(reg.All()),
			CheckingTools: checking,
			ToolStatuses:  statuses,
		},
		theme:             theme,
		cfg:               rc.Config,
		initialSessionID:  rc.InitialSessionID,
		initialModel:      rc.InitialModel,
		initialMode:       rc.InitialMode,
		preferredTool:     config.NormalizeToolID(rc.PreferredTool),
		rulesDir:          rc.RulesDir,
		allMDMode:         knowledge.NormalizeMode(rc.Config.General.AllMDMode),
		allMDSelected:     selMap,
		injectedRulesHash: make(map[backend.SessionID]string),
		cwd:               rc.CWD,
		toolStatuses:     statuses,
		checkingTools:    checking,
		width:            w,
		height:           h,
		saveConfigFn:     config.Save,
		readClipImageFn:  ReadClipboardImage,
		readClipTextFn:   ReadClipboardText,
		writeClipTextFn:  WriteClipboardText,
	}

	if rc.CWD != "" {
		m.chat.SetCWD(rc.CWD)
		m.input.RefreshFileIndex(rc.CWD)
	}
	m.reloadKnowledge()
	if b != nil {
		m.syncBackendHeader(b)
	}
	if rc.InitialSession != nil {
		m.applySessionState(*rc.InitialSession)
	}
	m.chat.SetHeader(m.header)
	if rc.Warning != "" {
		m.chat.AddSystem("Warning: " + rc.Warning)
	}
	m.recalcLayout()
	return m
}

func (m *Model) isAllMDEnabled() bool {
	return knowledge.NormalizeMode(m.allMDMode) != knowledge.ModeOff
}

func (m *Model) selectedSlice() []string {
	if len(m.allMDSelected) == 0 {
		return nil
	}
	out := make([]string, 0, len(m.allMDSelected))
	for k, ok := range m.allMDSelected {
		if ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (m *Model) reloadKnowledge() {
	m.allKnowledge = knowledge.Load(m.cwd, m.rulesDir)
	m.allMDMode = knowledge.NormalizeMode(m.allMDMode)
	m.knowledge = m.allKnowledge.FilterActive(m.allMDMode, m.selectedSlice())
	m.header.RulesCount = len(m.knowledge.Docs)
	m.header.RulesTotal = len(m.allKnowledge.Docs)
	m.header.RulesMode = m.allMDMode
	m.header.RulesEnabled = m.isAllMDEnabled()
	m.header.RulesDirs = append([]string(nil), m.allKnowledge.Dirs...)
	m.chat.SetHeader(m.header)
}

func (m *Model) saveAllMDConfig() {
	m.cfg.General.AllMDMode = m.allMDMode
	m.cfg.General.AllMDSelected = m.selectedSlice()
	if m.saveConfigFn != nil {
		_ = m.saveConfigFn("", m.cfg)
	}
}

func (m *Model) syncAllMDModal() {
	selCopy := make(map[string]bool, len(m.allMDSelected))
	for k, v := range m.allMDSelected {
		if v {
			selCopy[k] = true
		}
	}
	m.modal.AllMDBundle = m.allKnowledge
	m.modal.AllMDMode = m.allMDMode
	m.modal.AllMDSelected = selCopy
	m.modal.AllMDTargetDir = knowledge.TargetDir(m.cwd, m.rulesDir)
	n := 1 + len(m.allKnowledge.Docs)
	if m.modal.SelIdx >= n {
		m.modal.SelIdx = n - 1
	}
	if m.modal.SelIdx < 0 {
		m.modal.SelIdx = 0
	}
}

func (m *Model) syncBackendHeader(b backend.Backend) {
	if b == nil {
		return
	}
	m.activeToolID = b.ID()
	m.header.ToolID = b.ID()
	m.header.ToolName = b.Name()
	m.header.ToolVersion = b.Version()
	m.header.CheckingTools = false
	m.header.NoReadyTool = false
	caps := b.Capabilities()
	if len(caps.SupportedModes) > 0 {
		m.supportedModes = append([]backend.Mode(nil), caps.SupportedModes...)
	}
	if cmds := b.Commands(); len(cmds) > 0 {
		m.reg.SetAgentCommands(cmds)
		m.header.AgentCmdCount = len(cmds)
		m.input.RefreshSuggestions()
	}
}

func (m *Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	cmds = append(cmds, textarea.Blink)

	if m.backend == nil && m.detectFn != nil {
		detectFn := m.detectFn
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return ToolsDetectedMsg{Statuses: detectFn(ctx), Initial: true}
		})
		return tea.Batch(cmds...)
	}

	if m.backend != nil && m.sessionID == "" {
		b := m.backend
		gen := m.backendGen
		sid := m.initialSessionID
		cwd := m.cwd
		model := m.initialModel
		mode := m.initialMode
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if sid != "" {
				st, err := b.ResumeSession(ctx, backend.SessionID(sid), cwd)
				return SessionReadyMsg{Gen: gen, State: st, IsLoad: true, Err: err}
			}
			st, err := b.NewSession(ctx, backend.SessionOptions{
				CWD:   cwd,
				Model: model,
				Mode:  backend.Mode(mode),
			})
			return SessionReadyMsg{Gen: gen, State: st, IsLoad: false, Err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recalcLayout()
		return m, nil

	case tea.MouseMsg:
		if !m.modal.Active() {
			var cmd tea.Cmd
			m.chat.vp, cmd = m.chat.vp.Update(msg)
			return m, cmd
		}
		return m, nil

	case spinner.TickMsg:
		if !m.streaming {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		m.chat.SetSpinnerFrame(m.spinner.View())
		return m, cmd

	case QuitTimeoutMsg:
		if msg.Seq == m.quitSeq {
			m.quitArmed = false
		}
		return m, nil

	case BackendEventMsg:
		if msg.Gen != 0 && msg.Gen != m.backendGen {
			return m, nil
		}
		return m, m.handleBackendEvent(msg.Event)

	case BackendClosedMsg:
		if msg.Gen != 0 && msg.Gen != m.backendGen {
			return m, nil
		}
		m.streaming = false
		m.turnStartedAt = time.Time{}
		m.pendingRulesHash = ""
		m.pendingRulesSID = ""
		m.header.Streaming = false
		m.chat.FinishStreaming(true)
		m.chat.AddError("Koneksi backend CLI terputus.")
		m.recalcLayout()
		return m, nil

	case ToolsDetectedMsg:
		m.checkingTools = false
		m.header.CheckingTools = false
		m.toolStatuses = msg.Statuses
		m.header.ToolStatuses = msg.Statuses
		if m.modal.Kind == modalAITool {
			m.modal.ToolStatuses = msg.Statuses
			m.modal.Loading = false
		}
		if msg.Initial {
			return m, m.handleInitialDetection(msg.Statuses)
		}
		m.chat.SetHeader(m.header)
		return m, nil

	case BackendSwitchedMsg:
		m.modal.Loading = false
		if msg.Err != nil {
			m.chat.AddError("Gagal memulai AI tool " + msg.ToolID + ": " + msg.Err.Error())
			if m.backend == nil {
				m.noReadyTool = true
				m.header.NoReadyTool = true
				m.chat.SetHeader(m.header)
			}
			return m, nil
		}
		m.backendGen++
		m.backend = msg.Backend
		m.noReadyTool = false
		m.streaming = false
		m.turnStartedAt = time.Time{}
		m.pendingRulesHash = ""
		m.pendingRulesSID = ""
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.header.Streaming = false
		m.header.Tokens = nil
		m.header.ContextUsed = 0
		m.header.ContextSize = 0
		m.autoConfirmed = false
		m.pendingAutoText = ""
		m.pendingAutoAttach = nil
		m.chat.Clear()
		m.syncBackendHeader(msg.Backend)
		m.applySessionState(msg.State)
		for i := range m.toolStatuses {
			if m.toolStatuses[i].ID == msg.Backend.ID() {
				m.toolStatuses[i].Status = detect.StatusReady
				m.toolStatuses[i].Message = "ready"
				if v := msg.Backend.Version(); v != "" {
					m.toolStatuses[i].Version = v
				}
			}
		}
		m.header.ToolStatuses = m.toolStatuses
		if m.onAttach != nil {
			m.onAttach(msg.Backend, m.backendGen)
		}
		if msg.Warning != "" {
			m.chat.AddSystem("Warning: " + msg.Warning)
		}
		m.chat.AddSystem(fmt.Sprintf("Tool aktif: %s (sesi: %s)", msg.Backend.Name(), m.sessionID))
		m.cfg.General.Tool = msg.Backend.ID()
		if m.saveConfigFn != nil {
			_ = m.saveConfigFn("", m.cfg)
		}
		m.recalcLayout()
		return m, nil

	case SessionReadyMsg:
		if msg.Gen != 0 && msg.Gen != m.backendGen {
			return m, nil
		}
		m.modal.Loading = false
		m.pendingRulesHash = ""
		m.pendingRulesSID = ""
		if msg.Err != nil {
			m.chat.AddError(msg.Err.Error())
			return m, nil
		}
		if !msg.IsLoad {
			m.chat.Clear()
		}
		m.applySessionState(msg.State)
		if msg.IsLoad {
			m.chat.AddSystem("Sesi dimuat: " + string(m.sessionID))
		} else {
			m.chat.AddSystem("Sesi baru: " + string(m.sessionID))
		}
		return m, nil

	case ConfigAppliedMsg:
		if msg.Seq != 0 && msg.Seq != m.configSeq {
			return m, nil
		}
		if msg.Err != nil {
			if msg.PrevMode != "" {
				m.header.Mode = string(msg.PrevMode)
				m.chat.SetHeader(m.header)
			}
			m.chat.AddError("Gagal ubah konfigurasi: " + msg.Err.Error())
			return m, nil
		}
		if msg.NewMode != "" {
			m.header.Mode = string(msg.NewMode)
			m.chat.SetHeader(m.header)
		}
		if msg.NewModel != "" {
			m.header.Model = msg.NewModel
			m.chat.SetHeader(m.header)
		}
		if msg.ThoughtLevel != "" {
			m.header.ThoughtLevel = msg.ThoughtLevel
			m.chat.SetHeader(m.header)
		}
		if msg.ConfigID == "mode" || msg.ModeName != "" {
			return m, nil
		}
		if msg.ConfigID != "" {
			m.chat.AddSystem(fmt.Sprintf("Konfigurasi diperbarui: %s (%s) │ mode:%s", m.header.Model, m.header.ThoughtLevel, m.header.Mode))
		}
		return m, nil

	case UsageLoadedMsg:
		m.modal.Loading = false
		if msg.Err != nil {
			if msg.Err == backend.ErrUnsupported {
				m.modal.UsageUnsupported = true
			} else {
				m.modal.ErrText = msg.Err.Error()
			}
		} else {
			m.modal.Usage = msg.Report
		}
		return m, nil

	case ModelsLoadedMsg:
		m.modal.Loading = false
		if msg.Err != nil {
			m.modal.ErrText = msg.Err.Error()
			return m, nil
		}
		m.availableModels = msg.Models
		m.modal.ModelItems = m.buildModelModalItems()
		return m, nil

	case SessionsLoadedMsg:
		m.modal.Loading = false
		if msg.Err != nil {
			m.modal.ErrText = msg.Err.Error()
			return m, nil
		}
		m.modal.Sessions = msg.Sessions
		m.modal.SelIdx = 0
		return m, nil

	case ErrMsg:
		if msg.Err != nil {
			m.chat.AddError(msg.Err.Error())
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m *Model) handleInitialDetection(statuses []detect.ToolStatus) tea.Cmd {
	ready := make(map[string]detect.ToolStatus)
	timedOut := make(map[string]detect.ToolStatus)
	var firstReady, firstTimedOut string
	for _, st := range statuses {
		switch {
		case st.Status == detect.StatusReady:
			ready[st.ID] = st
			if firstReady == "" {
				firstReady = st.ID
			}
		case st.Status == detect.StatusTimeout && st.Selectable():
			timedOut[st.ID] = st
			if firstTimedOut == "" {
				firstTimedOut = st.ID
			}
		}
	}

	var chosen string
	switch {
	case m.preferredTool != "" && ready[m.preferredTool].ID != "":
		chosen = m.preferredTool
	case m.preferredTool != "" && timedOut[m.preferredTool].ID != "":
		chosen = m.preferredTool
	case firstReady != "":
		chosen = firstReady
	case firstTimedOut != "":
		chosen = firstTimedOut
	default:
		m.noReadyTool = true
		m.header.NoReadyTool = true
		m.chat.SetHeader(m.header)
		m.recalcLayout()
		return nil
	}

	if m.backendFactory == nil {
		return nil
	}
	return m.switchBackendCmd(chosen)
}

func (m *Model) switchBackendCmd(toolID string) tea.Cmd {
	factory := m.backendFactory
	old := m.backend
	return func() tea.Msg {
		if old != nil {
			_ = old.Close()
		}
		if factory == nil {
			return BackendSwitchedMsg{ToolID: toolID, Err: fmt.Errorf("backend factory unavailable")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		b, st, warn, err := factory(ctx, toolID)
		return BackendSwitchedMsg{Backend: b, State: st, ToolID: toolID, Warning: warn, Err: err}
	}
}

func (m *Model) handleBackendEvent(ev backend.Event) tea.Cmd {
	switch e := ev.(type) {
	case backend.TextDelta:
		if e.IsUser {
			m.chat.AddUser(e.Text)
		} else {
			m.chat.AppendAssistant(e.Text)
		}
	case backend.ThoughtDelta:
		m.chat.AppendThought(e.Text)
	case backend.ToolCallEvent:
		m.chat.UpsertToolCall(e.ToolCallID, e.Name, e.Title, e.Status, e.Args, e.Output)
	case backend.DiffEvent:
		m.chat.AddDiff(e.Path, e.Hunk)
	case backend.PlanProposal:
		m.chat.AddPlan(e.Title, e.Plan)
		m.modal.EnqueuePlan(e)
	case backend.PermissionRequest:
		m.modal.EnqueuePermission(e)
	case backend.CommandsUpdated:
		m.reg.SetAgentCommands(e.Commands)
		m.header.AgentCmdCount = len(e.Commands)
		m.chat.SetHeader(m.header)
		m.input.RefreshSuggestions()
	case backend.ModeChanged:
		m.header.Mode = string(e.Mode)
		m.chat.SetHeader(m.header)
	case backend.ModelChanged:
		if e.Model != "" {
			m.header.Model = e.Model
		}
		if e.ThoughtLevel != "" {
			m.header.ThoughtLevel = e.ThoughtLevel
		}
		m.chat.SetHeader(m.header)
	case backend.ContextUpdated:
		m.header.ContextUsed = e.ContextUsed
		m.header.ContextSize = e.ContextSize
		m.chat.SetHeader(m.header)
	case backend.SessionInfoUpdated:
		if e.Title != "" {
			m.header.Title = e.Title
			m.chat.SetHeader(m.header)
		}
	case backend.TurnEnd:
		m.streaming = false
		m.header.Streaming = false
		if e.Err == nil && e.StopReason != "cancelled" && m.pendingRulesHash != "" && m.pendingRulesSID == m.sessionID {
			m.injectedRulesHash[m.sessionID] = m.pendingRulesHash
		}
		m.pendingRulesHash = ""
		m.pendingRulesSID = ""
		var elapsed time.Duration
		if !m.turnStartedAt.IsZero() {
			elapsed = time.Since(m.turnStartedAt)
			m.turnStartedAt = time.Time{}
		}
		if e.Usage != nil {
			m.header.Tokens = e.Usage
			if e.Usage.ContextUsed != nil {
				m.header.ContextUsed = *e.Usage.ContextUsed
			}
			if e.Usage.ContextSize != nil {
				m.header.ContextSize = *e.Usage.ContextSize
			}
		}
		m.chat.FinishTurn(e.StopReason == "cancelled", elapsed, e.Usage)
		m.chat.SetHeader(m.header)
		if e.Err != nil {
			m.chat.AddError(e.Err.Error())
		} else if e.StopReason == "cancelled" {
			m.chat.AddSystem("Prompt dibatalkan.")
		}
		m.recalcLayout()
	case backend.ErrorEvent:
		if e.Err != nil {
			m.chat.AddError(e.Err.Error())
		}
	}
	return nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.modal.Active() {
		return m.handleModalKey(msg)
	}

	switch msg.String() {
	case "ctrl+c":
		if m.streaming && m.backend != nil {
			m.chat.AddSystem("Mengirim cancel...")
			sid := m.sessionID
			b := m.backend
			return m, func() tea.Msg {
				if err := b.Cancel(context.Background(), sid); err != nil {
					return ErrMsg{Err: err}
				}
				return nil
			}
		}
		if m.quitArmed {
			return m, tea.Quit
		}
		m.quitArmed = true
		m.quitSeq++
		seq := m.quitSeq
		m.chat.AddSystem("Tekan Ctrl+C sekali lagi dalam 2 detik untuk keluar.")
		return m, tea.Tick(2*time.Second, func(time.Time) tea.Msg {
			return QuitTimeoutMsg{Seq: seq}
		})

	case "pgup", "ctrl+u":
		m.chat.vp.HalfPageUp()
		return m, nil
	case "pgdown", "ctrl+d":
		m.chat.vp.HalfPageDown()
		return m, nil
	case "shift+up", "alt+up":
		m.chat.vp.LineUp(3)
		return m, nil
	case "shift+down", "alt+down":
		m.chat.vp.LineDown(3)
		return m, nil
	case "ctrl+home":
		m.chat.vp.GotoTop()
		return m, nil
	case "ctrl+end":
		m.chat.vp.GotoBottom()
		return m, nil
	case "up":
		if !m.input.PopupOpen() && !strings.Contains(m.input.Value(), "\n") {
			m.chat.vp.LineUp(3)
			return m, nil
		}
	case "down":
		if !m.input.PopupOpen() && !strings.Contains(m.input.Value(), "\n") {
			m.chat.vp.LineDown(3)
			return m, nil
		}
	case "ctrl+v":
		m.handlePasteKey()
		m.recalcLayout()
		return m, nil
	case "ctrl+x":
		if n := m.input.ClearAttachments(); n > 0 {
			m.chat.AddSystem(fmt.Sprintf("%d lampiran gambar dihapus.", n))
			m.recalcLayout()
		}
		return m, nil
	case "ctrl+y":
		m.copyLastAssistant()
		return m, nil
	case "shift+tab":
		return m, m.cycleMode()
	}

	m.quitArmed = false
	act, cmd := m.input.HandleKey(msg)
	if act.AttachedImage != nil {
		if m.backend != nil && !m.backend.Capabilities().Images {
			m.input.ClearAttachments()
			m.chat.AddSystem("Lampiran gambar tidak didukung oleh tool aktif.")
		} else {
			m.chat.AddSystem(fmt.Sprintf("Gambar terpasang: %s (%s)", act.AttachedImage.Label, FormatByteSize(act.AttachedImage.SizeBytes)))
		}
		m.recalcLayout()
		return m, cmd
	}
	if !act.Submitted {
		m.recalcLayout()
		return m, cmd
	}
	m.recalcLayout()
	return m, m.dispatchSubmit(act)
}

func (m *Model) handleModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if m.modal.Kind == modalPermission {
		p, ok := m.modal.CurrentPermission()
		if !ok {
			m.modal.ClearPermissions()
			return m, nil
		}
		switch key {
		case "ctrl+c", "esc":
			m.modal.ClearPermissions()
			return m, m.cancelActiveTurnCmd()
		case "up", "k":
			m.modal.Move(-1)
			return m, nil
		case "down", "j":
			m.modal.Move(1)
			return m, nil
		case "enter":
			if m.modal.SelIdx >= 0 && m.modal.SelIdx < len(p.Options) {
				opt := p.Options[m.modal.SelIdx]
				m.modal.PopPermission()
				return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
			}
			return m, nil
		case "y":
			for _, opt := range p.Options {
				if strings.HasPrefix(opt.Kind, "allow") {
					m.modal.PopPermission()
					return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
				}
			}
		case "n":
			for _, opt := range p.Options {
				if strings.HasPrefix(opt.Kind, "reject") {
					m.modal.PopPermission()
					return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
				}
			}
		default:
			if idx, err := strconv.Atoi(key); err == nil && idx >= 1 && idx <= len(p.Options) {
				opt := p.Options[idx-1]
				m.modal.PopPermission()
				return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
			}
		}
		return m, nil
	}

	if m.modal.Kind == modalPlan {
		p, ok := m.modal.CurrentPlan()
		if !ok {
			m.modal.ClearPlans()
			return m, nil
		}
		switch key {
		case "ctrl+c", "esc":
			m.modal.ClearPlans()
			return m, m.replyDecisionCmd(p.RequestID, backend.Decision{Cancelled: true})
		case "up", "k":
			m.modal.Move(-1)
			return m, nil
		case "down", "j":
			m.modal.Move(1)
			return m, nil
		case "enter":
			if m.modal.SelIdx >= 0 && m.modal.SelIdx < len(p.Options) {
				opt := p.Options[m.modal.SelIdx]
				m.modal.PopPlan()
				return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
			}
		case "y":
			for _, opt := range p.Options {
				if strings.HasPrefix(opt.Kind, "allow") || opt.ID == "approve" {
					m.modal.PopPlan()
					return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
				}
			}
		case "n":
			for _, opt := range p.Options {
				if strings.HasPrefix(opt.Kind, "reject") || opt.ID == "reject" {
					m.modal.PopPlan()
					return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
				}
			}
		default:
			if idx, err := strconv.Atoi(key); err == nil && idx >= 1 && idx <= len(p.Options) {
				opt := p.Options[idx-1]
				m.modal.PopPlan()
				return m, m.replyDecisionCmd(p.RequestID, backend.Decision{OptionID: opt.ID})
			}
		}
		return m, nil
	}

	if m.modal.Kind == modalAutoConfirm {
		switch key {
		case "up", "k":
			m.modal.Move(-1)
			return m, nil
		case "down", "j":
			m.modal.Move(1)
			return m, nil
		case "y", "1":
			return m, m.confirmAutoMode(true)
		case "n", "2", "esc", "ctrl+c":
			return m, m.confirmAutoMode(false)
		case "enter":
			return m, m.confirmAutoMode(m.modal.SelIdx == 0)
		}
		return m, nil
	}

	if m.modal.Kind == modalAllMD {
		return m.handleAllMDModalKey(msg)
	}

	switch key {
	case "esc", "ctrl+c":
		m.modal.Close()
		return m, nil
	case "up", "k":
		m.modal.Move(-1)
		return m, nil
	case "down", "j":
		m.modal.Move(1)
		return m, nil
	case "r":
		if m.modal.Kind == modalAITool && m.detectFn != nil {
			m.modal.Loading = true
			detectFn := m.detectFn
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				return ToolsDetectedMsg{Statuses: detectFn(ctx), Initial: false}
			}
		}
		if m.modal.Kind == modalUsage && m.backend != nil && m.backend.Capabilities().Usage {
			m.modal.Loading = true
			m.modal.ErrText = ""
			b := m.backend
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				defer cancel()
				rep, err := b.Usage(ctx)
				return UsageLoadedMsg{Report: rep, Err: err}
			}
		}
	case "enter":
		switch m.modal.Kind {
		case modalUsage, modalHelp:
			m.modal.Close()
			return m, nil
		case modalAITool:
			if m.modal.SelIdx >= 0 && m.modal.SelIdx < len(m.modal.ToolStatuses) {
				st := m.modal.ToolStatuses[m.modal.SelIdx]
				if !st.Selectable() {
					m.chat.AddSystem(fmt.Sprintf("%s belum siap (%s).", st.Name, st.Status))
					return m, nil
				}
				m.modal.Close()
				if st.ID == m.activeToolID && m.backend != nil {
					return m, nil
				}
				if m.streaming || m.modal.HasBlockingRequest() {
					m.chat.AddSystem("Tunggu turn aktif selesai atau tekan Ctrl+C sebelum ganti AI tool.")
					return m, nil
				}
				m.chat.AddSystem("Menyiapkan " + st.Name + "...")
				return m, m.switchBackendCmd(st.ID)
			}
			return m, nil
		case modalTheme:
			if m.modal.SelIdx >= 0 && m.modal.SelIdx < len(m.modal.Themes) {
				name := m.modal.Themes[m.modal.SelIdx]
				m.applyTheme(name)
				m.modal.Close()
			}
			return m, nil
		case modalModel:
			if m.modal.ModelReadOnly {
				m.modal.Close()
				return m, nil
			}
			if m.modal.SelIdx >= 0 && m.modal.SelIdx < len(m.modal.ModelItems) && m.backend != nil {
				item := m.modal.ModelItems[m.modal.SelIdx]
				m.modal.Close()
				b := m.backend
				sid := m.sessionID
				m.configSeq++
				seq := m.configSeq
				return m, func() tea.Msg {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					if item.ConfigID == "thought_level" {
						err := b.SetThinkingLevel(ctx, sid, item.Value)
						return ConfigAppliedMsg{Err: err, Seq: seq, ConfigID: "thought_level", ThoughtLevel: item.Value}
					}
					err := b.SetModel(ctx, sid, item.Value)
					return ConfigAppliedMsg{Err: err, Seq: seq, ConfigID: "model", NewModel: item.Value}
				}
			}
			return m, nil
		case modalResume:
			if m.modal.SelIdx >= 0 && m.modal.SelIdx < len(m.modal.Sessions) && m.backend != nil {
				s := m.modal.Sessions[m.modal.SelIdx]
				m.modal.Close()
				m.chat.Clear()
				cwd := s.CWD
				if cwd == "" {
					cwd = m.cwd
				}
				b := m.backend
				gen := m.backendGen
				return m, func() tea.Msg {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					st, err := b.ResumeSession(ctx, s.ID, cwd)
					return SessionReadyMsg{Gen: gen, State: st, IsLoad: true, Err: err}
				}
			}
			return m, nil
		}
	}
	return m, nil
}

func (m *Model) confirmAutoMode(proceed bool) tea.Cmd {
	text := m.pendingAutoText
	attach := m.pendingAutoAttach
	m.pendingAutoText = ""
	m.pendingAutoAttach = nil
	m.modal.Close()

	if proceed {
		m.autoConfirmed = true
		return m.sendPrompt(text, attach)
	}

	m.header.Mode = string(backend.ModeDefault)
	m.chat.SetHeader(m.header)
	if m.backend != nil && m.sessionID != "" {
		b := m.backend
		sid := m.sessionID
		m.configSeq++
		seq := m.configSeq
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := b.SetMode(ctx, sid, backend.ModeDefault)
			return ConfigAppliedMsg{Err: err, Seq: seq, ConfigID: "mode", NewMode: backend.ModeDefault, ModeName: "Default"}
		}
	}
	return nil
}

func (m *Model) cancelActiveTurnCmd() tea.Cmd {
	if m.backend == nil {
		return nil
	}
	b := m.backend
	sid := m.sessionID
	return func() tea.Msg {
		if err := b.Cancel(context.Background(), sid); err != nil {
			return ErrMsg{Err: err}
		}
		return nil
	}
}

func (m *Model) replyDecisionCmd(reqID string, d backend.Decision) tea.Cmd {
	if m.backend == nil {
		return nil
	}
	b := m.backend
	return func() tea.Msg {
		if err := b.RespondPermission(context.Background(), reqID, d); err != nil {
			return ErrMsg{Err: err}
		}
		return nil
	}
}

func (m *Model) dispatchSubmit(act submitAction) tea.Cmd {
	res := m.router.Resolve(act.Text, act.SelectedSource)
	if m.noReadyTool {
		if res.Kind == commands.KindLocal && (res.Name == "ai-tool" || res.Name == "help" || res.Name == "exit" || res.Name == "theme" || res.Name == "all-md") {
			return m.execLocalCommand(res)
		}
		m.chat.AddSystem("Belum ada AI CLI yang siap. Jalankan /ai-tool untuk cek status atau /help.")
		return nil
	}
	if m.checkingTools {
		if res.Kind == commands.KindLocal {
			return m.execLocalCommand(res)
		}
		m.chat.AddSystem("Sedang memeriksa ketersediaan AI CLI...")
		return nil
	}

	switch res.Kind {
	case commands.KindPrompt:
		return m.sendPrompt(act.Text, act.Attachments)
	case commands.KindAgent:
		return m.sendPrompt(res.RawCommand, act.Attachments)
	case commands.KindUnknown:
		msg := fmt.Sprintf("Command tidak dikenal: /%s", res.Name)
		if len(res.Suggestions) > 0 {
			msg += " — mungkin maksud Anda: " + strings.Join(res.Suggestions, ", ")
		}
		m.chat.AddError(msg)
		return nil
	case commands.KindLocal:
		return m.execLocalCommand(res)
	}
	return nil
}

func (m *Model) sendPrompt(text string, attachments []AttachedImage) tea.Cmd {
	if m.streaming {
		m.chat.AddSystem("Tunggu prompt aktif selesai atau tekan Ctrl+C untuk cancel.")
		return nil
	}
	if m.backend == nil || m.sessionID == "" {
		m.chat.AddError("Belum ada sesi aktif.")
		return nil
	}
	if m.header.Mode == string(backend.ModeAuto) && !m.autoConfirmed {
		m.pendingAutoText = text
		m.pendingAutoAttach = append([]AttachedImage(nil), attachments...)
		m.modal = ModalState{Kind: modalAutoConfirm}
		return nil
	}

	input, labels, err := ExtractPromptInput(m.cwd, text, attachments)
	if err != nil {
		m.chat.AddError(err.Error())
		return nil
	}
	if !m.backend.Capabilities().Images && len(input.Images) > 0 {
		input.Images = nil
		m.chat.AddSystem("Lampiran gambar dilewati (tidak didukung oleh tool aktif).")
	}
	if strings.TrimSpace(input.Text) == "" && len(input.Images) == 0 && len(input.Files) == 0 {
		return nil
	}

	displayText := strings.TrimSpace(text)
	if displayText == "" {
		displayText = "Analyze the attached image."
	}
	if len(labels) > 0 {
		displayText += "\n  [attached: " + strings.Join(labels, ", ") + "]"
	}
	m.chat.AddUser(displayText)

	m.pendingRulesHash = ""
	m.pendingRulesSID = ""
	if m.isAllMDEnabled() {
		m.reloadKnowledge()
		trimmedInput := strings.TrimSpace(input.Text)
		if m.knowledge.Hash != "" && m.injectedRulesHash[m.sessionID] != m.knowledge.Hash && !strings.HasPrefix(trimmedInput, "/") {
			input.SystemContext = m.knowledge.PromptBlock()
			m.pendingRulesHash = m.knowledge.Hash
			m.pendingRulesSID = m.sessionID
		}
	}

	m.streaming = true
	m.turnStartedAt = time.Now()
	m.header.Streaming = true
	m.chat.SetHeader(m.header)
	m.recalcLayout()
	b := m.backend
	sid := m.sessionID
	promptCmd := func() tea.Msg {
		_ = b.Prompt(context.Background(), sid, input)
		return nil // TurnEnd carries result/err via Events()
	}
	return tea.Batch(promptCmd, m.spinner.Tick)
}

func (m *Model) handlePasteKey() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if m.readClipImageFn != nil {
		img, err := m.readClipImageFn(ctx)
		if err != nil {
			m.chat.AddError("Gagal baca gambar clipboard: " + err.Error())
			return
		}
		if img != nil {
			if m.backend != nil && !m.backend.Capabilities().Images {
				m.chat.AddSystem("Lampiran gambar tidak didukung oleh tool aktif.")
				return
			}
			m.input.AddAttachment(*img)
			m.chat.AddSystem(fmt.Sprintf("Gambar ditempel dari clipboard: %s (%s)", img.Label, FormatByteSize(img.SizeBytes)))
			return
		}
	}
	if m.readClipTextFn != nil {
		txt, err := m.readClipTextFn(ctx)
		if err != nil {
			m.chat.AddSystem("Clipboard tidak berisi gambar/teks yang terbaca.")
			return
		}
		if img, ok := TryLoadPastedImagePath(txt); ok {
			if m.backend != nil && !m.backend.Capabilities().Images {
				m.chat.AddSystem("Lampiran gambar tidak didukung oleh tool aktif.")
				return
			}
			m.input.AddAttachment(*img)
			m.chat.AddSystem(fmt.Sprintf("Gambar terpasang dari path: %s (%s)", img.Label, FormatByteSize(img.SizeBytes)))
			return
		}
		if txt != "" {
			m.input.InsertText(txt)
		}
	}
}

func (m *Model) copyLastAssistant() {
	txt := m.chat.LastAssistantText()
	if txt == "" {
		m.chat.AddSystem("Belum ada jawaban assistant untuk disalin.")
		return
	}
	if m.writeClipTextFn == nil {
		m.chat.AddError("Clipboard writer tidak tersedia.")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.writeClipTextFn(ctx, txt); err != nil {
		m.chat.AddError(err.Error())
		return
	}
	m.chat.AddSystem("Jawaban terakhir disalin ke clipboard.")
}

func (m *Model) execLocalCommand(res commands.Resolution) tea.Cmd {
	switch res.Name {
	case "exit":
		return tea.Quit
	case "ai-tool":
		statuses := m.toolStatuses
		if len(statuses) == 0 {
			statuses = detect.InitialCheckingStatuses()
		}
		m.modal = ModalState{
			Kind:         modalAITool,
			ToolStatuses: statuses,
			ActiveToolID: m.activeToolID,
			Loading:      m.detectFn != nil && len(m.toolStatuses) == 0,
		}
		if m.detectFn != nil {
			detectFn := m.detectFn
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				return ToolsDetectedMsg{Statuses: detectFn(ctx), Initial: false}
			}
		}
		return nil
	case "clear":
		if m.backend == nil {
			m.chat.AddError("Belum ada backend aktif.")
			return nil
		}
		if m.streaming {
			_ = m.backend.Cancel(context.Background(), m.sessionID)
			m.streaming = false
			m.header.Streaming = false
		}
		m.input.RefreshFileIndex(m.cwd)
		b := m.backend
		gen := m.backendGen
		cwd := m.cwd
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			st, err := b.NewSession(ctx, backend.SessionOptions{CWD: cwd})
			return SessionReadyMsg{Gen: gen, State: st, IsLoad: false, Err: err}
		}
	case "copy":
		m.copyLastAssistant()
		return nil
	case "all-md":
		m.execAllMDCommand(res.Args)
		return nil
	case "help":
		m.modal = ModalState{
			Kind:      modalHelp,
			HelpItems: m.reg.All(),
		}
		return nil
	case "debug":
		if m.header.DebugPath == "" {
			m.chat.AddSystem("Debug log nonaktif. Jalankan `owl --debug` untuk mengaktifkan.")
		} else {
			m.chat.AddSystem("Debug log aktif: " + m.header.DebugPath)
		}
		return nil
	case "theme":
		if res.Args != "" {
			m.applyTheme(strings.TrimSpace(res.Args))
			return nil
		}
		names := ThemeNames()
		sel := 0
		for i, n := range names {
			if n == m.theme.Name {
				sel = i
				break
			}
		}
		m.modal = ModalState{
			Kind:   modalTheme,
			Themes: names,
			SelIdx: sel,
		}
		return nil
	case "usage":
		if m.backend == nil || !m.backend.Capabilities().Usage {
			m.modal = ModalState{Kind: modalUsage, UsageUnsupported: true}
			return nil
		}
		m.modal = ModalState{Kind: modalUsage, Loading: true}
		b := m.backend
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			rep, err := b.Usage(ctx)
			return UsageLoadedMsg{Report: rep, Err: err}
		}
	case "model":
		if m.backend == nil {
			m.chat.AddError("Belum ada backend aktif.")
			return nil
		}
		caps := m.backend.Capabilities()
		if !caps.Models && !caps.ModelSwitch {
			lbl := m.header.Model
			if cur, err := m.backend.CurrentModel(context.Background(), m.sessionID); err == nil && cur.Label != "" {
				lbl = cur.Label
			}
			m.modal = ModalState{Kind: modalModel, ModelReadOnly: true, ActiveModelLabel: lbl}
			return nil
		}
		items := m.buildModelModalItems()
		if len(items) > 0 {
			m.modal = ModalState{Kind: modalModel, ModelItems: items}
			return nil
		}
		m.modal = ModalState{Kind: modalModel, Loading: true}
		b := m.backend
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			models, err := b.ListModels(ctx)
			return ModelsLoadedMsg{Models: models, Err: err}
		}
	case "resume":
		if m.backend == nil || !m.backend.Capabilities().Resume {
			m.chat.AddSystem("Resume session tidak didukung oleh tool aktif.")
			return nil
		}
		m.modal = ModalState{Kind: modalResume, Loading: true}
		b := m.backend
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			list, err := b.ListSessions(ctx)
			return SessionsLoadedMsg{Sessions: list, Err: err}
		}
	}
	return nil
}

func (m *Model) applyTheme(name string) {
	m.theme = NewTheme(name, m.theme.NoColor)
	m.cfg.Theme = m.theme.Name
	m.cfg.General.Theme = m.theme.Name
	if !m.theme.NoColor {
		m.spinner.Style = m.theme.ProcessRunning
	} else {
		m.spinner.Style = lipgloss.NewStyle()
	}
	m.chat.SetTheme(m.theme)
	m.input.SetTheme(m.theme)
	if m.saveConfigFn != nil {
		if err := m.saveConfigFn("", m.cfg); err != nil {
			m.chat.AddError("Gagal simpan config theme: " + err.Error())
			return
		}
	}
	m.chat.AddSystem("Theme diubah ke: " + m.theme.Name)
}

func (m *Model) applySessionState(st backend.SessionState) {
	m.sessionID = st.SessionID
	m.header.SessionID = string(st.SessionID)
	m.header.Title = ""
	m.header.ContextUsed = 0
	m.header.Tokens = nil
	m.autoConfirmed = false
	if st.Model != "" {
		m.header.Model = st.Model
	}
	if st.ThoughtLevel != "" {
		m.header.ThoughtLevel = st.ThoughtLevel
	}
	if st.Mode != "" {
		m.header.Mode = string(st.Mode)
	}
	if len(st.Models) > 0 {
		m.availableModels = st.Models
	}
	if len(st.Thinking) > 0 {
		m.thinkingLevels = st.Thinking
	}
	if len(st.SupportedMode) > 0 {
		m.supportedModes = st.SupportedMode
	}
	m.chat.SetHeader(m.header)
}

func (m *Model) buildModelModalItems() []modelChoiceItem {
	var items []modelChoiceItem
	for _, md := range m.availableModels {
		label := md.Label
		if label == "" {
			label = md.ID
		}
		items = append(items, modelChoiceItem{
			ConfigID: "model",
			Label:    fmt.Sprintf("[Model] %s", label),
			Value:    md.ID,
			Active:   md.ID == m.header.Model || md.Current,
		})
	}
	if m.backend == nil || m.backend.Capabilities().ThinkingLevel {
		levels := m.thinkingLevels
		if len(levels) == 0 && len(m.availableModels) > 0 {
			levels = m.availableModels[0].Thinking
		}
		for _, lv := range levels {
			items = append(items, modelChoiceItem{
				ConfigID: "thought_level",
				Label:    fmt.Sprintf("[Thinking] %s", lv),
				Value:    lv,
				Active:   lv == m.header.ThoughtLevel,
			})
		}
	}
	return items
}

func (m *Model) availableModeChoices() []backend.Mode {
	if m.backend == nil {
		return nil
	}
	caps := m.backend.Capabilities()
	if !caps.Modes {
		return nil
	}
	supported := make(map[backend.Mode]bool)
	for _, md := range caps.SupportedModes {
		supported[md] = true
	}
	for _, md := range m.supportedModes {
		supported[md] = true
	}
	if len(supported) == 0 {
		return nil
	}
	var ordered []backend.Mode
	for _, md := range backend.DefaultModeOrder {
		if supported[md] {
			ordered = append(ordered, md)
			delete(supported, md)
		}
	}
	for md := range supported {
		ordered = append(ordered, md)
	}
	return ordered
}

func (m *Model) cycleMode() tea.Cmd {
	if m.backend == nil || m.sessionID == "" {
		return nil
	}
	modes := m.availableModeChoices()
	if len(modes) == 0 {
		return nil
	}
	curIdx := -1
	for i, md := range modes {
		if strings.EqualFold(string(md), m.header.Mode) {
			curIdx = i
			break
		}
	}
	next := modes[(curIdx+1)%len(modes)]
	prevMode := backend.Mode(m.header.Mode)
	m.configSeq++
	seq := m.configSeq
	m.header.Mode = string(next)
	m.chat.SetHeader(m.header)

	b := m.backend
	sid := m.sessionID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := b.SetMode(ctx, sid, next)
		return ConfigAppliedMsg{
			Err:      err,
			Seq:      seq,
			ConfigID: "mode",
			PrevMode: prevMode,
			NewMode:  next,
			ModeName: backend.ModeLabel(next),
		}
	}
}

func (m *Model) recalcLayout() {
	if m.width <= 0 {
		m.width = 80
	}
	if m.height <= 0 {
		m.height = 24
	}
	m.input.SetWidth(m.width)
	workingH := 0
	if m.streaming {
		workingH = 1
	}
	attachH := 0
	if m.input.ViewAttachments() != "" {
		attachH = 1
	}
	popupH := 0
	if m.input.PopupOpen() {
		popupH = lipgloss.Height(m.input.ViewPopup())
	}
	inputH := lipgloss.Height(m.input.ViewInput())
	footerH := 1
	chatH := m.height - workingH - attachH - popupH - inputH - footerH
	if chatH < 4 {
		chatH = 4
	}
	m.chat.SetSize(m.width, chatH)
}

func (m *Model) View() string {
	rows := []string{m.chat.View()}
	if m.streaming {
		var elapsed time.Duration
		if !m.turnStartedAt.IsZero() {
			elapsed = time.Since(m.turnStartedAt)
		}
		rows = append(rows, renderWorkingLine(m.theme, m.width, m.spinner.View(), m.chat.CurrentActivity(), elapsed))
	}
	if attachView := m.input.ViewAttachments(); attachView != "" {
		rows = append(rows, attachView)
	}
	if popupView := m.input.ViewPopup(); popupView != "" {
		rows = append(rows, popupView)
	}
	rows = append(rows, m.input.ViewInput())
	rows = append(rows, renderFooter(m.theme, m.width, m.header, m.chat.IsScrolledUp(), m.chat.ScrollPercent()))

	mainStack := lipgloss.JoinVertical(lipgloss.Left, rows...)
	if m.modal.Active() {
		modalView := m.modal.View(m.theme, m.width)
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modalView)
	}
	return mainStack
}

// Run starts the Bubble Tea program, bridges Backend.Events() via p.Send,
// handles backend switching cleanly, and guarantees Backend.Close() on exit.
func Run(_ context.Context, rc RunConfig) (retErr error) {
	var bridgeMu sync.Mutex
	var stopBridge chan struct{}
	var activeBackend backend.Backend = rc.Backend

	stopCurrentBridge := func() {
		bridgeMu.Lock()
		ch := stopBridge
		stopBridge = nil
		bridgeMu.Unlock()
		if ch != nil {
			close(ch)
		}
	}

	defer func() {
		if r := recover(); r != nil {
			retErr = fmt.Errorf("tui panic: %v", r)
		}
		stopCurrentBridge()
		bridgeMu.Lock()
		b := activeBackend
		bridgeMu.Unlock()
		if b != nil {
			_ = b.Close()
		}
	}()

	model := NewModel(rc.Backend, rc)
	// Omit tea.WithMouseCellMotion() so native terminal mouse drag highlight & copy works freely.
	// Enable xterm Alternate Scroll Mode so mouse wheel in alt-screen emits Up/Down keys for scrolling.
	_, _ = os.Stdout.WriteString("\x1b[?1007h")
	defer func() { _, _ = os.Stdout.WriteString("\x1b[?1007l") }()
	p := tea.NewProgram(&model, tea.WithAltScreen())

	attachBridge := func(b backend.Backend, gen int) {
		stopCurrentBridge()
		bridgeMu.Lock()
		activeBackend = b
		if b == nil {
			bridgeMu.Unlock()
			return
		}
		stopCh := make(chan struct{})
		stopBridge = stopCh
		bridgeMu.Unlock()

		go func() {
			events := b.Events()
			for {
				select {
				case <-stopCh:
					return
				case ev, ok := <-events:
					if !ok {
						p.Send(BackendClosedMsg{Gen: gen})
						return
					}
					p.Send(BackendEventMsg{Gen: gen, Event: ev})
				}
			}
		}()
	}

	model.onAttach = attachBridge
	if rc.Backend != nil {
		attachBridge(rc.Backend, model.backendGen)
	}

	_, err := p.Run()
	return err
}

func (m *Model) execAllMDCommand(rawArgs string) {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" {
		m.reloadKnowledge()
		m.modal = ModalState{
			Kind:         modalAllMD,
			AllMDSubMode: allMDSubList,
		}
		m.syncAllMDModal()
		return
	}

	parts := strings.SplitN(trimmed, " ", 2)
	sub := strings.ToLower(strings.TrimSpace(parts[0]))
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}

	switch sub {
	case "reload":
		m.reloadKnowledge()
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.chat.AddSystem(fmt.Sprintf("all-md dimuat ulang (%d/%d aktif, %s).", len(m.knowledge.Docs), len(m.allKnowledge.Docs), FormatByteSize(m.knowledge.TotalBytes)))
	case "all", "on":
		m.allMDMode = knowledge.ModeAll
		m.saveAllMDConfig()
		m.reloadKnowledge()
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.chat.AddSystem(fmt.Sprintf("all-md: All Aktif (%d file).", len(m.knowledge.Docs)))
	case "off":
		m.allMDMode = knowledge.ModeOff
		m.saveAllMDConfig()
		m.reloadKnowledge()
		m.chat.AddSystem("all-md dinonaktifkan untuk sesi ini.")
	case "import":
		if arg == "" {
			m.chat.AddError("Gunakan: /all-md import <path-file.md>")
			return
		}
		doc, err := m.importAllMDPath(arg)
		if err != nil {
			m.chat.AddError("Gagal import: " + err.Error())
			return
		}
		m.chat.AddSystem(fmt.Sprintf("Berhasil import %s ke %s (%d/%d aktif).", doc.RelPath, shortenHome(doc.SourceDir), len(m.knowledge.Docs), len(m.allKnowledge.Docs)))
	case "delete", "rm":
		if arg == "" {
			m.chat.AddError("Gunakan: /all-md delete <nama-file.md>")
			return
		}
		doc, ok := m.findAllMDDoc(arg)
		if !ok {
			m.chat.AddError("File tidak ditemukan di all-md: " + arg)
			return
		}
		if err := m.deleteAllMDDoc(doc); err != nil {
			m.chat.AddError("Gagal hapus: " + err.Error())
			return
		}
		m.chat.AddSystem(fmt.Sprintf("Dihapus dari all-md: %s", doc.RelPath))
	case "only":
		if arg == "" {
			m.chat.AddError("Gunakan: /all-md only <nama-file.md>")
			return
		}
		doc, ok := m.findAllMDDoc(arg)
		if !ok {
			m.chat.AddError("File tidak ditemukan di all-md: " + arg)
			return
		}
		m.allMDMode = knowledge.ModeSelected
		m.allMDSelected = map[string]bool{doc.RelPath: true}
		m.saveAllMDConfig()
		m.reloadKnowledge()
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.chat.AddSystem(fmt.Sprintf("all-md aktif hanya untuk: %s", doc.RelPath))
	default:
		m.chat.AddError("Subcommand /all-md tidak dikenal. Gunakan: /all-md, import <path>, delete <nama>, only <nama>, all, off, reload.")
	}
}

func (m *Model) findAllMDDoc(query string) (knowledge.Doc, bool) {
	q := strings.TrimSpace(strings.Trim(query, `"'`))
	for _, d := range m.allKnowledge.Docs {
		if strings.EqualFold(d.RelPath, q) || strings.EqualFold(d.Name, q) {
			return d, true
		}
	}
	return knowledge.Doc{}, false
}

func (m *Model) importAllMDPath(rawPath string) (knowledge.Doc, error) {
	targetDir := knowledge.TargetDir(m.cwd, m.rulesDir)
	doc, err := knowledge.ImportFile(rawPath, m.cwd, targetDir)
	if err != nil {
		return knowledge.Doc{}, err
	}
	if m.allMDMode == knowledge.ModeSelected {
		if m.allMDSelected == nil {
			m.allMDSelected = make(map[string]bool)
		}
		m.allMDSelected[doc.RelPath] = true
		m.saveAllMDConfig()
	}
	m.reloadKnowledge()
	m.injectedRulesHash = make(map[backend.SessionID]string)
	return doc, nil
}

func (m *Model) deleteAllMDDoc(doc knowledge.Doc) error {
	if err := knowledge.DeleteFile(doc); err != nil {
		return err
	}
	delete(m.allMDSelected, doc.RelPath)
	delete(m.allMDSelected, doc.Name)
	m.saveAllMDConfig()
	m.reloadKnowledge()
	m.injectedRulesHash = make(map[backend.SessionID]string)
	return nil
}

func (m *Model) handleAllMDModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch m.modal.AllMDSubMode {
	case allMDSubImport:
		switch key {
		case "esc", "ctrl+c":
			m.modal.AllMDSubMode = allMDSubList
			m.modal.AllMDNotice = ""
			return m, nil
		case "enter":
			doc, err := m.importAllMDPath(m.modal.AllMDImportInput)
			if err != nil {
				m.modal.AllMDNotice = "Gagal import: " + err.Error()
				return m, nil
			}
			m.modal.AllMDSubMode = allMDSubList
			m.modal.AllMDImportInput = ""
			m.syncAllMDModal()
			for i, d := range m.modal.AllMDBundle.Docs {
				if d.RelPath == doc.RelPath {
					m.modal.SelIdx = i + 1
					break
				}
			}
			m.modal.AllMDNotice = "Berhasil import: " + doc.RelPath
			return m, nil
		case "backspace":
			r := []rune(m.modal.AllMDImportInput)
			if len(r) > 0 {
				m.modal.AllMDImportInput = string(r[:len(r)-1])
			}
			return m, nil
		case "ctrl+v":
			if m.readClipTextFn != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				txt, err := m.readClipTextFn(ctx)
				cancel()
				if err == nil && txt != "" {
					clean := strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(txt))
					m.modal.AllMDImportInput += clean
				}
			}
			return m, nil
		default:
			if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
				clean := strings.NewReplacer("\r", "", "\n", "").Replace(string(msg.Runes))
				m.modal.AllMDImportInput += clean
			}
			return m, nil
		}

	case allMDSubConfirmDelete:
		switch key {
		case "y", "enter":
			if m.modal.AllMDDeleteIdx >= 0 && m.modal.AllMDDeleteIdx < len(m.modal.AllMDBundle.Docs) {
				doc := m.modal.AllMDBundle.Docs[m.modal.AllMDDeleteIdx]
				if err := m.deleteAllMDDoc(doc); err != nil {
					m.modal.AllMDNotice = "Gagal hapus: " + err.Error()
				} else {
					m.modal.AllMDNotice = "Dihapus: " + doc.RelPath
				}
			}
			m.modal.AllMDSubMode = allMDSubList
			m.syncAllMDModal()
			return m, nil
		case "n", "esc", "ctrl+c":
			m.modal.AllMDSubMode = allMDSubList
			m.modal.AllMDNotice = ""
			return m, nil
		}
		return m, nil
	}

	switch key {
	case "esc", "ctrl+c":
		m.modal.Close()
		return m, nil
	case "up", "k":
		m.modal.Move(-1)
		return m, nil
	case "down", "j":
		m.modal.Move(1)
		return m, nil
	case "enter":
		if m.modal.SelIdx == 0 {
			m.allMDMode = knowledge.ModeAll
			m.saveAllMDConfig()
			m.reloadKnowledge()
			m.injectedRulesHash = make(map[backend.SessionID]string)
			m.syncAllMDModal()
			m.modal.AllMDNotice = fmt.Sprintf("Mode: All Aktif (%d file)", len(m.knowledge.Docs))
			return m, nil
		}
		docIdx := m.modal.SelIdx - 1
		if docIdx >= 0 && docIdx < len(m.modal.AllMDBundle.Docs) {
			doc := m.modal.AllMDBundle.Docs[docIdx]
			if m.allMDMode != knowledge.ModeSelected {
				m.allMDMode = knowledge.ModeSelected
				m.allMDSelected = map[string]bool{doc.RelPath: true}
			} else {
				if m.allMDSelected == nil {
					m.allMDSelected = make(map[string]bool)
				}
				if m.allMDSelected[doc.RelPath] {
					delete(m.allMDSelected, doc.RelPath)
				} else {
					m.allMDSelected[doc.RelPath] = true
				}
			}
			m.saveAllMDConfig()
			m.reloadKnowledge()
			m.injectedRulesHash = make(map[backend.SessionID]string)
			m.syncAllMDModal()
			m.modal.AllMDNotice = fmt.Sprintf("Mode: Pilih Manual (%d/%d aktif)", len(m.knowledge.Docs), len(m.allKnowledge.Docs))
		}
		return m, nil
	case " ":
		if m.modal.SelIdx == 0 {
			m.allMDMode = knowledge.ModeAll
		} else {
			docIdx := m.modal.SelIdx - 1
			if docIdx >= 0 && docIdx < len(m.modal.AllMDBundle.Docs) {
				doc := m.modal.AllMDBundle.Docs[docIdx]
				if m.allMDMode == knowledge.ModeAll {
					m.allMDSelected = make(map[string]bool, len(m.allKnowledge.Docs))
					for _, d := range m.allKnowledge.Docs {
						m.allMDSelected[d.RelPath] = true
					}
					delete(m.allMDSelected, doc.RelPath)
					m.allMDMode = knowledge.ModeSelected
				} else {
					m.allMDMode = knowledge.ModeSelected
					if m.allMDSelected == nil {
						m.allMDSelected = make(map[string]bool)
					}
					if m.allMDSelected[doc.RelPath] {
						delete(m.allMDSelected, doc.RelPath)
					} else {
						m.allMDSelected[doc.RelPath] = true
					}
				}
			}
		}
		m.saveAllMDConfig()
		m.reloadKnowledge()
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.syncAllMDModal()
		m.modal.AllMDNotice = fmt.Sprintf("%d/%d skill aktif", len(m.knowledge.Docs), len(m.allKnowledge.Docs))
		return m, nil
	case "i":
		m.modal.AllMDSubMode = allMDSubImport
		m.modal.AllMDImportInput = ""
		m.modal.AllMDNotice = ""
		return m, nil
	case "d", "delete", "backspace":
		docIdx := m.modal.SelIdx - 1
		if docIdx >= 0 && docIdx < len(m.modal.AllMDBundle.Docs) {
			m.modal.AllMDSubMode = allMDSubConfirmDelete
			m.modal.AllMDDeleteIdx = docIdx
			m.modal.AllMDNotice = ""
		}
		return m, nil
	case "a":
		m.allMDMode = knowledge.ModeAll
		m.saveAllMDConfig()
		m.reloadKnowledge()
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.syncAllMDModal()
		m.modal.AllMDNotice = fmt.Sprintf("Mode: All Aktif (%d file)", len(m.knowledge.Docs))
		return m, nil
	case "t":
		if m.isAllMDEnabled() {
			m.allMDMode = knowledge.ModeOff
		} else if len(m.allMDSelected) > 0 {
			m.allMDMode = knowledge.ModeSelected
		} else {
			m.allMDMode = knowledge.ModeAll
		}
		m.saveAllMDConfig()
		m.reloadKnowledge()
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.syncAllMDModal()
		return m, nil
	case "r":
		m.reloadKnowledge()
		m.injectedRulesHash = make(map[backend.SessionID]string)
		m.syncAllMDModal()
		m.modal.AllMDNotice = fmt.Sprintf("Dimuat ulang (%d/%d aktif)", len(m.knowledge.Docs), len(m.allKnowledge.Docs))
		return m, nil
	}
	return m, nil
}
