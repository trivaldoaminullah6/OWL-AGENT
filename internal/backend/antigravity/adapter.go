package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"owl-agent/internal/acp"
	"owl-agent/internal/backend"
)

// Adapter implements backend.Backend on top of `agy acp` and the `agy` CLI bridge.
type Adapter struct {
	client *acp.Client
	events chan backend.Event

	mu            sync.RWMutex
	binPath       string
	version       string
	models        []backend.ModelInfo
	thinking      []string
	supportedMode []backend.Mode
	commands         []backend.Command
	sessions         map[backend.SessionID]*sessionMeta
	pendingPerms     map[string]json.RawMessage
	emittedDiffTools map[string]bool

	closeOnce sync.Once
	stopBridge chan struct{}
}

type sessionMeta struct {
	model        string
	thoughtLevel string
	mode         backend.Mode
	tokens       backend.TokenUsage
}

// New constructs an Antigravity backend adapter. Call Start before issuing session calls.
func New() *Adapter {
	return &Adapter{
		events:           make(chan backend.Event, 256),
		sessions:         make(map[backend.SessionID]*sessionMeta),
		pendingPerms:     make(map[string]json.RawMessage),
		emittedDiffTools: make(map[string]bool),
		stopBridge:       make(chan struct{}),
		supportedMode: []backend.Mode{
			backend.ModeDefault,
			backend.ModeAcceptEdits,
			backend.ModePlan,
			backend.ModeAuto,
		},
	}
}

func (a *Adapter) ID() string   { return "antigravity" }
func (a *Adapter) Name() string { return "antigravity-cli" }

func (a *Adapter) Version() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.version
}

func (a *Adapter) Capabilities() backend.Capabilities {
	a.mu.RLock()
	modes := append([]backend.Mode(nil), a.supportedMode...)
	a.mu.RUnlock()
	if len(modes) == 0 {
		modes = append([]backend.Mode(nil), backend.DefaultModeOrder...)
	}
	return backend.Capabilities{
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
		SupportedModes:  modes,
	}
}

func (a *Adapter) Events() <-chan backend.Event {
	return a.events
}

// Start spawns `agy acp`, performs `initialize`, and starts bridging ACP events.
func (a *Adapter) Start(ctx context.Context, opts backend.StartOptions) error {
	if opts.BinPath == "" {
		return errors.New("agy binary path is empty")
	}

	client := acp.NewClient()
	err := client.Start(ctx, acp.StartOptions{
		AgyPath:      opts.BinPath,
		Agent:        opts.Agent,
		Mode:         string(opts.Mode),
		Sandbox:      opts.Sandbox,
		AddDirs:      opts.AddDirs,
		Logger:       opts.Logger,
		ExtraEnv:     opts.ExtraEnv,
		OverrideArgs: opts.OverrideArgs,
	})
	if err != nil {
		return err
	}

	initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	initRes, err := client.Initialize(initCtx)
	cancel()
	if err != nil {
		_ = client.Close()
		return fmt.Errorf("initialize agy acp: %w", err)
	}

	a.mu.Lock()
	a.client = client
	a.binPath = opts.BinPath
	a.version = initRes.AgentInfo.Version
	a.mu.Unlock()

	go a.bridgeEvents(client)
	return nil
}

func (a *Adapter) Close() error {
	var err error
	a.closeOnce.Do(func() {
		close(a.stopBridge)
		a.mu.RLock()
		c := a.client
		a.mu.RUnlock()
		if c != nil {
			err = c.Close()
		}
	})
	return err
}

func (a *Adapter) getClient() (*acp.Client, error) {
	a.mu.RLock()
	c := a.client
	a.mu.RUnlock()
	if c == nil {
		return nil, errors.New("antigravity backend not started")
	}
	return c, nil
}

func (a *Adapter) NewSession(ctx context.Context, opts backend.SessionOptions) (backend.SessionState, error) {
	c, err := a.getClient()
	if err != nil {
		return backend.SessionState{}, err
	}
	sr, err := c.NewSession(ctx, opts.CWD)
	if err != nil {
		return backend.SessionState{}, err
	}
	state := a.recordSessionResult(sr)
	if opts.Model != "" {
		if err := a.SetModel(ctx, state.SessionID, opts.Model); err == nil {
			state.Model = opts.Model
		}
	}
	if opts.Mode != "" {
		if err := a.SetMode(ctx, state.SessionID, opts.Mode); err == nil {
			state.Mode = opts.Mode
		}
	}
	return state, nil
}

func (a *Adapter) ResumeSession(ctx context.Context, id backend.SessionID, cwd string) (backend.SessionState, error) {
	c, err := a.getClient()
	if err != nil {
		return backend.SessionState{}, err
	}
	sr, err := c.LoadSession(ctx, string(id), cwd)
	if err != nil {
		return backend.SessionState{}, err
	}
	return a.recordSessionResult(sr), nil
}

// SilentResumeSession attaches to an existing ACP session without replaying chat history.
func (a *Adapter) SilentResumeSession(ctx context.Context, id backend.SessionID, cwd string) (backend.SessionState, error) {
	c, err := a.getClient()
	if err != nil {
		return backend.SessionState{}, err
	}
	sr, err := c.ResumeSession(ctx, string(id), cwd)
	if err != nil {
		return backend.SessionState{}, err
	}
	return a.recordSessionResult(sr), nil
}

func (a *Adapter) ListSessions(ctx context.Context) ([]backend.SessionInfo, error) {
	c, err := a.getClient()
	if err != nil {
		return nil, err
	}
	list, err := c.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]backend.SessionInfo, 0, len(list))
	for _, s := range list {
		out = append(out, backend.SessionInfo{
			ID:        backend.SessionID(s.SessionID),
			ToolID:    a.ID(),
			CWD:       s.CWD,
			Title:     s.Title,
			UpdatedAt: s.UpdatedAt,
		})
	}
	return out, nil
}

func (a *Adapter) Prompt(ctx context.Context, id backend.SessionID, input backend.Input) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	blocks := inputToPromptBlocks(input)
	if len(blocks) == 0 {
		return nil
	}
	_, err = c.PromptBlocks(ctx, string(id), blocks)
	return err
}

func (a *Adapter) Cancel(_ context.Context, id backend.SessionID) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	return c.Cancel(string(id))
}

func (a *Adapter) SetMode(ctx context.Context, id backend.SessionID, mode backend.Mode) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	opts, err := c.SetConfigOption(ctx, string(id), "mode", string(mode))
	if err != nil {
		return err
	}
	a.applyConfigOptions(id, opts)
	return nil
}

func (a *Adapter) SetModel(ctx context.Context, id backend.SessionID, model string) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	opts, err := c.SetConfigOption(ctx, string(id), "model", model)
	if err != nil {
		return err
	}
	a.applyConfigOptions(id, opts)
	return nil
}

func (a *Adapter) SetThinkingLevel(ctx context.Context, id backend.SessionID, level string) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	opts, err := c.SetConfigOption(ctx, string(id), "thought_level", level)
	if err != nil {
		return err
	}
	a.applyConfigOptions(id, opts)
	return nil
}

func (a *Adapter) ListModels(ctx context.Context) ([]backend.ModelInfo, error) {
	a.mu.RLock()
	cached := append([]backend.ModelInfo(nil), a.models...)
	binPath := a.binPath
	a.mu.RUnlock()
	if len(cached) > 0 {
		return cached, nil
	}
	if binPath == "" {
		return nil, errors.New("agy binary path unavailable")
	}
	raw, err := acp.FetchModels(ctx, binPath)
	if err != nil {
		return nil, err
	}
	out := make([]backend.ModelInfo, 0, len(raw))
	for _, m := range raw {
		out = append(out, backend.ModelInfo{
			ID:       m.ModelID,
			Label:    m.Name,
			Provider: inferProvider(m.ModelID),
		})
	}
	return out, nil
}

func (a *Adapter) CurrentModel(_ context.Context, id backend.SessionID) (backend.ModelInfo, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	sm := a.sessions[id]
	if sm == nil || sm.model == "" {
		return backend.ModelInfo{}, nil
	}
	label := sm.model
	for _, m := range a.models {
		if m.ID == sm.model {
			label = m.Label
			break
		}
	}
	return backend.ModelInfo{
		ID:       sm.model,
		Label:    label,
		Provider: inferProvider(sm.model),
		Thinking: append([]string(nil), a.thinking...),
		Current:  true,
	}, nil
}

func (a *Adapter) Commands() []backend.Command {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]backend.Command(nil), a.commands...)
}

func (a *Adapter) Usage(ctx context.Context) (*backend.Usage, error) {
	a.mu.RLock()
	binPath := a.binPath
	a.mu.RUnlock()
	if binPath == "" {
		return nil, errors.New("agy binary path unavailable")
	}
	rep, err := acp.FetchUsage(ctx, binPath)
	if err != nil {
		return nil, err
	}
	u := &backend.Usage{
		Source:    "agy usage --json",
		FetchedAt: time.Now(),
	}
	for _, g := range rep.Command.Data.Groups {
		for _, bk := range g.Buckets {
			rem := bk.RemainingFraction
			item := backend.QuotaItem{
				Group:             g.Name,
				Name:              bk.Name,
				RemainingFraction: &rem,
			}
			if bk.ResetTime != "" && !strings.HasPrefix(bk.ResetTime, "1970-01-01") {
				if ts, perr := time.Parse(time.RFC3339, bk.ResetTime); perr == nil {
					item.ResetAt = &ts
				}
			}
			u.Items = append(u.Items, item)
		}
	}
	return u, nil
}

func (a *Adapter) SessionTokens(id backend.SessionID) (backend.TokenUsage, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	sm := a.sessions[id]
	if sm == nil {
		return backend.TokenUsage{}, false
	}
	t := sm.tokens
	if t.Input == nil && t.Output == nil && t.Total == nil && t.ContextUsed == nil && t.ContextSize == nil {
		return backend.TokenUsage{}, false
	}
	return t, true
}

func (a *Adapter) RespondPermission(_ context.Context, reqID string, d backend.Decision) error {
	c, err := a.getClient()
	if err != nil {
		return err
	}
	a.mu.Lock()
	rawID, ok := a.pendingPerms[reqID]
	if ok {
		delete(a.pendingPerms, reqID)
	}
	a.mu.Unlock()
	if !ok {
		rawID = json.RawMessage(reqID)
	}
	if d.Cancelled {
		return c.RespondPermissionCancelled(rawID)
	}
	return c.RespondPermissionSelected(rawID, d.OptionID)
}

func (a *Adapter) recordSessionResult(sr *acp.SessionNewResult) backend.SessionState {
	sid := backend.SessionID(sr.SessionID)
	state := backend.SessionState{
		SessionID: sid,
		Model:     sr.Models.CurrentModelID,
		Mode:      backend.Mode(sr.Modes.CurrentModeID),
	}
	if state.Mode == "" {
		state.Mode = backend.ModeDefault
	}

	var thinking []string
	var models []backend.ModelInfo
	var modes []backend.Mode

	// Prefer configOptions for canonical model/thinking/mode lists when present.
	for _, opt := range sr.ConfigOptions {
		switch opt.ID {
		case "model":
			if opt.CurrentValue != "" {
				state.Model = opt.CurrentValue
			}
			for _, c := range opt.Options {
				models = append(models, backend.ModelInfo{
					ID:       c.Value,
					Label:    c.Name,
					Provider: inferProvider(c.Value),
					Current:  c.Value == state.Model,
				})
			}
		case "thought_level":
			if opt.CurrentValue != "" {
				state.ThoughtLevel = opt.CurrentValue
			}
			for _, c := range opt.Options {
				thinking = append(thinking, c.Value)
			}
		case "mode":
			if opt.CurrentValue != "" {
				state.Mode = backend.Mode(opt.CurrentValue)
			}
			for _, c := range opt.Options {
				modes = append(modes, backend.Mode(c.Value))
			}
		}
	}

	if len(models) == 0 && len(sr.Models.AvailableModels) > 0 {
		for _, m := range sr.Models.AvailableModels {
			models = append(models, backend.ModelInfo{
				ID:       m.ModelID,
				Label:    m.Name,
				Provider: inferProvider(m.ModelID),
				Current:  m.ModelID == state.Model,
			})
		}
	}
	if len(thinking) > 0 {
		for i := range models {
			models[i].Thinking = append([]string(nil), thinking...)
		}
	}
	if len(modes) == 0 && len(sr.Modes.AvailableModes) > 0 {
		for _, m := range sr.Modes.AvailableModes {
			modes = append(modes, backend.Mode(m.ID))
		}
	}

	state.Models = models
	state.Thinking = thinking
	state.SupportedMode = modes

	a.mu.Lock()
	if len(models) > 0 {
		a.models = models
	}
	if len(thinking) > 0 {
		a.thinking = thinking
	}
	if len(modes) > 0 {
		a.supportedMode = modes
	}
	a.sessions[sid] = &sessionMeta{
		model:        state.Model,
		thoughtLevel: state.ThoughtLevel,
		mode:         state.Mode,
	}
	a.mu.Unlock()
	return state
}

func (a *Adapter) applyConfigOptions(id backend.SessionID, opts []acp.ConfigOption) {
	if len(opts) == 0 {
		return
	}
	var modelChanged bool
	var modeChanged bool
	var curModel, curThought string
	var curMode backend.Mode

	a.mu.Lock()
	sm := a.sessions[id]
	if sm == nil {
		sm = &sessionMeta{}
		a.sessions[id] = sm
	}
	for _, opt := range opts {
		switch opt.ID {
		case "model":
			if opt.CurrentValue != "" {
				sm.model = opt.CurrentValue
				curModel = opt.CurrentValue
				modelChanged = true
			}
			if len(opt.Options) > 0 {
				var updated []backend.ModelInfo
				for _, c := range opt.Options {
					updated = append(updated, backend.ModelInfo{
						ID:       c.Value,
						Label:    c.Name,
						Provider: inferProvider(c.Value),
						Thinking: append([]string(nil), a.thinking...),
						Current:  c.Value == sm.model,
					})
				}
				a.models = updated
			} else {
				for i := range a.models {
					a.models[i].Current = a.models[i].ID == sm.model
				}
			}
		case "thought_level":
			if opt.CurrentValue != "" {
				sm.thoughtLevel = opt.CurrentValue
				curThought = opt.CurrentValue
				modelChanged = true
			}
			if len(opt.Options) > 0 {
				var th []string
				for _, c := range opt.Options {
					th = append(th, c.Value)
				}
				a.thinking = th
			}
		case "mode":
			if opt.CurrentValue != "" {
				sm.mode = backend.Mode(opt.CurrentValue)
				curMode = sm.mode
				modeChanged = true
			}
		}
	}
	if curModel == "" {
		curModel = sm.model
	}
	if curThought == "" {
		curThought = sm.thoughtLevel
	}
	a.mu.Unlock()

	if modelChanged {
		a.emit(backend.ModelChanged{SessionID: id, Model: curModel, ThoughtLevel: curThought})
	}
	if modeChanged {
		a.emit(backend.ModeChanged{SessionID: id, Mode: curMode})
	}
}

func (a *Adapter) bridgeEvents(client *acp.Client) {
	defer close(a.events)
	ch := client.Events()
	for {
		select {
		case <-a.stopBridge:
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			a.handleACPEvent(ev)
		}
	}
}

func (a *Adapter) handleACPEvent(ev acp.Event) {
	switch e := ev.(type) {
	case acp.ChunkEvent:
		a.emit(backend.TextDelta{SessionID: backend.SessionID(e.SessionID), Text: e.Text, IsUser: e.IsUser})
	case acp.ThoughtChunkEvent:
		a.emit(backend.ThoughtDelta{SessionID: backend.SessionID(e.SessionID), Text: e.Text})
	case acp.ToolCallEvent:
		sid := backend.SessionID(e.SessionID)
		a.emit(backend.ToolCallEvent{
			SessionID:  sid,
			ToolCallID: e.ToolCallID,
			Name:       e.Name,
			Kind:       e.Kind,
			Title:      e.Title,
			Status:     e.Status,
			Args:       e.Args,
		})
		a.maybeEmitToolDiffs(sid, e.ToolCallID, e.Name, e.Args, "", e.Diffs)
	case acp.ToolCallUpdateEvent:
		sid := backend.SessionID(e.SessionID)
		a.emit(backend.ToolCallEvent{
			SessionID:  sid,
			ToolCallID: e.ToolCallID,
			Name:       e.Name,
			Kind:       e.Kind,
			Title:      e.Title,
			Status:     e.Status,
			Args:       e.Args,
			Output:     e.Output,
		})
		a.maybeEmitToolDiffs(sid, e.ToolCallID, e.Name, e.Args, e.Output, e.Diffs)
	case acp.PermissionEvent:
		key := acp.NormalizeID(e.RequestID)
		a.mu.Lock()
		a.pendingPerms[key] = e.RequestID
		a.mu.Unlock()
		opts := make([]backend.PermissionOption, 0, len(e.Options))
		for _, o := range e.Options {
			opts = append(opts, backend.PermissionOption{
				ID:    o.OptionID,
				Label: o.Name,
				Kind:  o.Kind,
			})
		}
		a.emit(backend.PermissionRequest{
			RequestID: key,
			SessionID: backend.SessionID(e.SessionID),
			ToolName:  e.ToolName,
			Kind:      e.Kind,
			Title:     e.Title,
			Args:      e.Args,
			Options:   opts,
		})
	case acp.CommandsUpdatedEvent:
		cmds := make([]backend.Command, 0, len(e.Commands))
		for _, c := range e.Commands {
			cmds = append(cmds, backend.Command{
				Name:        c.Name,
				Description: c.Description,
				Source:      "agy",
			})
		}
		a.mu.Lock()
		a.commands = cmds
		a.mu.Unlock()
		a.emit(backend.CommandsUpdated{SessionID: backend.SessionID(e.SessionID), Commands: cmds})
	case acp.ConfigUpdatedEvent:
		a.applyConfigOptions(backend.SessionID(e.SessionID), e.ConfigOptions)
	case acp.UsageUpdateEvent:
		sid := backend.SessionID(e.SessionID)
		used, size := e.Used, e.Size
		a.mu.Lock()
		sm := a.sessions[sid]
		if sm == nil {
			sm = &sessionMeta{}
			a.sessions[sid] = sm
		}
		sm.tokens.ContextUsed = &used
		sm.tokens.ContextSize = &size
		a.mu.Unlock()
		a.emit(backend.ContextUpdated{SessionID: sid, ContextUsed: e.Used, ContextSize: e.Size})
	case acp.SessionInfoEvent:
		a.emit(backend.SessionInfoUpdated{SessionID: backend.SessionID(e.SessionID), Title: e.Title})
	case acp.PromptDoneEvent:
		sid := backend.SessionID(e.SessionID)
		var tok *backend.TokenUsage
		if e.Usage.TotalTokens > 0 || e.Usage.InputTokens > 0 || e.Usage.OutputTokens > 0 {
			a.mu.Lock()
			sm := a.sessions[sid]
			if sm == nil {
				sm = &sessionMeta{}
				a.sessions[sid] = sm
			}
			if e.Usage.InputTokens > 0 {
				v := e.Usage.InputTokens
				sm.tokens.Input = &v
			}
			if e.Usage.OutputTokens > 0 {
				v := e.Usage.OutputTokens
				sm.tokens.Output = &v
			}
			if e.Usage.CachedReadTokens > 0 {
				v := e.Usage.CachedReadTokens
				sm.tokens.Cached = &v
			}
			if e.Usage.TotalTokens > 0 {
				v := e.Usage.TotalTokens
				sm.tokens.Total = &v
			}
			copied := sm.tokens
			a.mu.Unlock()
			tok = &copied
		}
		a.emit(backend.TurnEnd{
			SessionID:  sid,
			StopReason: e.StopReason,
			Usage:      tok,
			Err:        e.Err,
		})
	case acp.ProcessErrEvent:
		a.emit(backend.ErrorEvent{Kind: backend.ErrorCrash, Err: e.Err})
	}
}

func (a *Adapter) emit(ev backend.Event) {
	select {
	case <-a.stopBridge:
		return
	case a.events <- ev:
	}
}

func (a *Adapter) maybeEmitToolDiffs(sid backend.SessionID, toolCallID, name, args, output string, nativeDiffs []acp.ToolDiff) {
	if toolCallID != "" {
		a.mu.RLock()
		already := a.emittedDiffTools[toolCallID]
		a.mu.RUnlock()
		if already {
			return
		}
	}

	var diffs []backend.DiffEvent
	for _, nd := range nativeDiffs {
		if hunk := backend.FormatUnifiedDiff(nd.OldText, nd.NewText); hunk != "" {
			diffs = append(diffs, backend.DiffEvent{
				SessionID: sid,
				Path:      nd.Path,
				Hunk:      hunk,
			})
		}
	}
	if len(diffs) == 0 {
		for _, de := range backend.ExtractDiffsFromToolCall(name, args, output) {
			de.SessionID = sid
			diffs = append(diffs, de)
		}
	}
	if len(diffs) == 0 {
		return
	}
	if toolCallID != "" {
		a.mu.Lock()
		a.emittedDiffTools[toolCallID] = true
		a.mu.Unlock()
	}
	for _, de := range diffs {
		a.emit(de)
	}
}

func inputToPromptBlocks(input backend.Input) []acp.PromptBlock {
	var blocks []acp.PromptBlock
	text := strings.TrimSpace(input.Text)
	if text == "" && len(input.Images) > 0 {
		text = "Analyze the attached image."
	}
	text = backend.FormatPromptText(input.SystemContext, text)
	if text != "" {
		blocks = append(blocks, acp.PromptBlock{Type: "text", Text: text})
	}
	for _, f := range input.Files {
		blocks = append(blocks, acp.PromptBlock{
			Type: "resource",
			Resource: &acp.EmbeddedResource{
				URI:      f.URI,
				MimeType: f.MimeType,
				Text:     f.Text,
			},
		})
	}
	for _, img := range input.Images {
		blocks = append(blocks, acp.PromptBlock{
			Type:     "image",
			MimeType: img.MimeType,
			Data:     img.Base64Data,
		})
	}
	return blocks
}

func inferProvider(modelID string) string {
	low := strings.ToLower(modelID)
	switch {
	case strings.Contains(low, "claude"):
		return "anthropic"
	case strings.Contains(low, "gemini"), strings.Contains(low, "orchestrator"):
		return "google"
	default:
		return ""
	}
}
