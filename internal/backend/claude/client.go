package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"owl-agent/internal/backend"
	"owl-agent/internal/debuglog"
)

type ctrlResult struct {
	resp rawControlResponse
	err  error
}

type pendingPermission struct {
	requestID string
	rawInput  json.RawMessage
}

type procHandle struct {
	cmd      *exec.Cmd
	pgid     int
	stdin    io.WriteCloser
	waitCh   <-chan error
	readerDone chan struct{}
}

// Adapter implements backend.Backend over Claude Code's native bidirectional stream-json protocol.
type Adapter struct {
	events chan backend.Event

	mu            sync.RWMutex
	startOpts     backend.StartOptions
	proc          *procHandle
	procCWD       string
	hadPrompt     bool
	version       string
	sessionID     backend.SessionID
	model         string
	thoughtLevel  string
	mode          backend.Mode
	models        []backend.ModelInfo
	thinking      []string
	commands      []backend.Command
	tokens        map[backend.SessionID]backend.TokenUsage
	pendingPerms  map[string]pendingPermission
	writeMu       sync.Mutex
	ctrlMu        sync.Mutex
	ctrlPending   map[string]chan ctrlResult
	turnMu        sync.Mutex
	turnDoneCh    chan error
	sawStreamText bool
	sawStreamThink bool

	nextReqID  atomic.Int64
	closeOnce  sync.Once
	closed     atomic.Bool
	stopEvents chan struct{}
}

// New constructs a Claude CLI backend adapter.
func New() *Adapter {
	return &Adapter{
		events:       make(chan backend.Event, 256),
		mode:         backend.ModeDefault,
		thinking:     []string{"low", "medium", "high", "xhigh"},
		tokens:       make(map[backend.SessionID]backend.TokenUsage),
		pendingPerms: make(map[string]pendingPermission),
		ctrlPending:  make(map[string]chan ctrlResult),
		stopEvents:   make(chan struct{}),
	}
}

func (a *Adapter) ID() string   { return "claude" }
func (a *Adapter) Name() string { return "claude-cli" }

func (a *Adapter) Version() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.version
}

func (a *Adapter) Capabilities() backend.Capabilities {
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
		Usage:           false,
		TokenCounts:     true,
		ContextWindow:   true,
		SupportedModes:  append([]backend.Mode(nil), backend.DefaultModeOrder...),
	}
}

func (a *Adapter) Events() <-chan backend.Event { return a.events }

func (a *Adapter) Start(ctx context.Context, opts backend.StartOptions) error {
	if opts.BinPath == "" {
		return errors.New("claude binary path is empty")
	}
	a.mu.Lock()
	a.startOpts = opts
	if opts.Mode != "" {
		a.mode = opts.Mode
	}
	a.mu.Unlock()

	return a.spawnAndInit(ctx, "", "")
}

func (a *Adapter) spawnAndInit(ctx context.Context, cwd, resumeID string) error {
	a.mu.RLock()
	opts := a.startOpts
	a.mu.RUnlock()

	var args []string
	if opts.OverrideArgs != nil {
		args = append(args, opts.OverrideArgs...)
	} else {
		args = []string{
			"--print",
			"--input-format", "stream-json",
			"--output-format", "stream-json",
			"--verbose",
			"--include-partial-messages",
			"--permission-prompts", "host",
		}
		if opts.Agent != "" {
			args = append(args, "--agent", opts.Agent)
		}
		for _, d := range opts.AddDirs {
			if d != "" {
				args = append(args, "--add-dir", d)
			}
		}
		if opts.Mode != "" {
			args = append(args, "--permission-mode", toClaudeMode(opts.Mode))
		}
		if resumeID != "" {
			args = append(args, "--resume", resumeID)
		} else {
			a.mu.RLock()
			sid := string(a.sessionID)
			a.mu.RUnlock()
			if sid != "" {
				args = append(args, "--session-id", sid)
			}
		}
	}

	cmd := exec.Command(opts.BinPath, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	backend.ConfigureCmd(cmd)
	cmd.Env = append(os.Environ(), opts.ExtraEnv...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("create claude stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("create claude stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("create claude stderr pipe: %w", err)
	}

	pgid, waitCh, err := backend.StartCommandLocked(cmd)
	if err != nil {
		return err
	}

	ph := &procHandle{
		cmd:        cmd,
		pgid:       pgid,
		stdin:      stdin,
		waitCh:     waitCh,
		readerDone: make(chan struct{}),
	}

	a.mu.Lock()
	a.proc = ph
	a.procCWD = cwd
	a.hadPrompt = false
	a.mu.Unlock()

	go a.readStderrLoop(stderr, opts.Logger)
	go a.readStdoutLoop(ph, stdout, opts.Logger)

	initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := a.sendControl(initCtx, map[string]any{"subtype": "initialize"})
	if err != nil {
		a.stopProcess()
		return fmt.Errorf("initialize claude: %w", err)
	}
	a.applyInitResponse(resp.Response)
	return nil
}

func (a *Adapter) stopProcess() {
	a.cancelPendingControl(errors.New("claude process stopped"))
	a.signalTurnDone(errors.New("claude process stopped"))
	a.cancelAllPendingPerms()

	a.mu.Lock()
	ph := a.proc
	a.proc = nil
	a.mu.Unlock()

	if ph == nil {
		return
	}
	_ = ph.stdin.Close()

	select {
	case <-ph.waitCh:
	case <-time.After(1500 * time.Millisecond):
	}
	backend.KillProcessGroup(ph.pgid)
	<-ph.readerDone
}

func (a *Adapter) Close() error {
	a.closeOnce.Do(func() {
		a.closed.Store(true)
		close(a.stopEvents)
		a.stopProcess()
		close(a.events)
	})
	return nil
}

func (a *Adapter) NewSession(ctx context.Context, opts backend.SessionOptions) (backend.SessionState, error) {
	a.mu.RLock()
	needRestart := a.proc == nil || a.hadPrompt || (opts.CWD != "" && opts.CWD != a.procCWD)
	a.mu.RUnlock()

	if needRestart {
		a.stopProcess()
		a.mu.Lock()
		a.sessionID = backend.SessionID(newUUID())
		a.mu.Unlock()
		if err := a.spawnAndInit(ctx, opts.CWD, ""); err != nil {
			return backend.SessionState{}, err
		}
	}

	a.mu.Lock()
	if a.sessionID == "" {
		a.sessionID = backend.SessionID(newUUID())
	}
	sid := a.sessionID
	a.mu.Unlock()

	if opts.Model != "" {
		_ = a.SetModel(ctx, sid, opts.Model)
	}
	if opts.Mode != "" {
		_ = a.SetMode(ctx, sid, opts.Mode)
	}
	return a.snapshotState(), nil
}

func (a *Adapter) ResumeSession(ctx context.Context, id backend.SessionID, cwd string) (backend.SessionState, error) {
	a.stopProcess()
	if err := a.spawnAndInit(ctx, cwd, string(id)); err != nil {
		return backend.SessionState{}, err
	}
	a.mu.Lock()
	a.sessionID = id
	a.mu.Unlock()
	return a.snapshotState(), nil
}

// SilentResumeSession resumes a Claude session via --resume without replaying history.
func (a *Adapter) SilentResumeSession(ctx context.Context, id backend.SessionID, cwd string) (backend.SessionState, error) {
	return a.ResumeSession(ctx, id, cwd)
}

func (a *Adapter) ListSessions(_ context.Context) ([]backend.SessionInfo, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	baseDir := filepath.Join(home, ".claude", "projects")
	a.mu.RLock()
	cwd := a.procCWD
	a.mu.RUnlock()

	var dirs []string
	if cwd != "" {
		encoded := strings.ReplaceAll(filepath.Clean(cwd), string(filepath.Separator), "-")
		dirs = append(dirs, filepath.Join(baseDir, encoded))
	}
	entries, err := os.ReadDir(baseDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				p := filepath.Join(baseDir, e.Name())
				if len(dirs) == 0 || p != dirs[0] {
					dirs = append(dirs, p)
				}
			}
		}
	}

	seen := make(map[string]bool)
	var out []backend.SessionInfo
	for _, d := range dirs {
		files, rerr := os.ReadDir(d)
		if rerr != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			sid := strings.TrimSuffix(f.Name(), ".jsonl")
			if sid == "" || seen[sid] {
				continue
			}
			seen[sid] = true
			info, ierr := f.Info()
			updated := ""
			if ierr == nil {
				updated = info.ModTime().Format(time.RFC3339)
			}
			out = append(out, backend.SessionInfo{
				ID:        backend.SessionID(sid),
				ToolID:    a.ID(),
				CWD:       cwd,
				Title:     sid,
				UpdatedAt: updated,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

func (a *Adapter) Prompt(ctx context.Context, id backend.SessionID, input backend.Input) error {
	if a.closed.Load() {
		return errors.New("claude adapter closed")
	}

	var content any
	if len(input.Files) == 0 && len(input.Images) == 0 {
		content = backend.FormatPromptText(input.SystemContext, input.Text)
	} else {
		var blocks []map[string]any
		text := strings.TrimSpace(input.Text)
		if text == "" && len(input.Images) > 0 {
			text = "Analyze the attached image."
		}
		text = backend.FormatPromptText(input.SystemContext, text)
		if text != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		for _, f := range input.Files {
			blocks = append(blocks, map[string]any{
				"type": "text",
				"text": fmt.Sprintf("<file label=%q uri=%q>\n%s\n</file>", f.Label, f.URI, f.Text),
			})
		}
		for _, img := range input.Images {
			blocks = append(blocks, map[string]any{
				"type": "image",
				"source": map[string]any{
					"type":       "base64",
					"media_type": img.MimeType,
					"data":       img.Base64Data,
				},
			})
		}
		content = blocks
	}

	doneCh := make(chan error, 1)
	a.turnMu.Lock()
	a.turnDoneCh = doneCh
	a.sawStreamText = false
	a.sawStreamThink = false
	a.turnMu.Unlock()

	a.mu.Lock()
	a.hadPrompt = true
	a.mu.Unlock()

	payload := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	}
	if err := a.writeJSON(payload); err != nil {
		a.signalTurnDone(err)
		return err
	}

	select {
	case err := <-doneCh:
		return err
	case <-ctx.Done():
		_ = a.Cancel(context.Background(), id)
		return ctx.Err()
	}
}

func (a *Adapter) Cancel(ctx context.Context, _ backend.SessionID) error {
	a.cancelAllPendingPerms()
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := a.sendControl(cctx, map[string]any{"subtype": "interrupt"})
	return err
}

func (a *Adapter) SetMode(ctx context.Context, id backend.SessionID, mode backend.Mode) error {
	_, err := a.sendControl(ctx, map[string]any{
		"subtype": "set_permission_mode",
		"mode":    toClaudeMode(mode),
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.mode = mode
	a.mu.Unlock()
	a.emit(backend.ModeChanged{SessionID: id, Mode: mode})
	return nil
}

func (a *Adapter) SetModel(ctx context.Context, id backend.SessionID, model string) error {
	resp, err := a.sendControl(ctx, map[string]any{
		"subtype": "set_model",
		"model":   model,
	})
	if err != nil {
		return err
	}
	resolved := model
	var parsed struct {
		Model string `json:"model"`
	}
	if len(resp.Response) > 0 && json.Unmarshal(resp.Response, &parsed) == nil && parsed.Model != "" {
		resolved = parsed.Model
	}
	a.mu.Lock()
	a.model = resolved
	for i := range a.models {
		a.models[i].Current = a.models[i].ID == model || a.models[i].ID == resolved
	}
	th := a.thoughtLevel
	a.mu.Unlock()
	a.emit(backend.ModelChanged{SessionID: id, Model: resolved, ThoughtLevel: th})
	return nil
}

func (a *Adapter) SetThinkingLevel(ctx context.Context, id backend.SessionID, level string) error {
	tokens := thinkingTokensForLevel(level)
	_, err := a.sendControl(ctx, map[string]any{
		"subtype":             "set_max_thinking_tokens",
		"max_thinking_tokens": tokens,
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.thoughtLevel = level
	mod := a.model
	a.mu.Unlock()
	a.emit(backend.ModelChanged{SessionID: id, Model: mod, ThoughtLevel: level})
	return nil
}

func (a *Adapter) ListModels(_ context.Context) ([]backend.ModelInfo, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]backend.ModelInfo(nil), a.models...), nil
}

func (a *Adapter) CurrentModel(_ context.Context, _ backend.SessionID) (backend.ModelInfo, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, m := range a.models {
		if m.ID == a.model || m.Current {
			cp := m
			cp.Current = true
			return cp, nil
		}
	}
	return backend.ModelInfo{
		ID:       a.model,
		Label:    a.model,
		Thinking: append([]string(nil), a.thinking...),
		Current:  true,
	}, nil
}

func (a *Adapter) Commands() []backend.Command {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]backend.Command(nil), a.commands...)
}

func (a *Adapter) Usage(_ context.Context) (*backend.Usage, error) {
	return nil, backend.ErrUnsupported
}

func (a *Adapter) SessionTokens(id backend.SessionID) (backend.TokenUsage, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	t, ok := a.tokens[id]
	if !ok && a.sessionID != "" {
		t, ok = a.tokens[a.sessionID]
	}
	if !ok {
		return backend.TokenUsage{}, false
	}
	if t.Input == nil && t.Output == nil && t.Total == nil && t.ContextUsed == nil && t.ContextSize == nil {
		return backend.TokenUsage{}, false
	}
	return t, true
}

func (a *Adapter) RespondPermission(_ context.Context, reqID string, d backend.Decision) error {
	a.mu.Lock()
	p, ok := a.pendingPerms[reqID]
	if ok {
		delete(a.pendingPerms, reqID)
	}
	a.mu.Unlock()

	allow := !d.Cancelled && (d.OptionID == "allow" || d.OptionID == "approve" || strings.HasPrefix(d.OptionID, "allow"))
	var resultBody map[string]any
	if allow {
		var updated any = map[string]any{}
		if len(p.rawInput) > 0 {
			var parsed any
			if json.Unmarshal(p.rawInput, &parsed) == nil {
				updated = parsed
			}
		}
		resultBody = map[string]any{
			"behavior":     "allow",
			"updatedInput": updated,
		}
	} else {
		msg := "Denied by user"
		if d.Cancelled {
			msg = "Cancelled by user"
		}
		resultBody = map[string]any{
			"behavior":  "deny",
			"message":   msg,
			"interrupt": d.Cancelled,
		}
	}

	return a.writeJSON(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": reqID,
			"response":   resultBody,
		},
	})
}

func (a *Adapter) sendControl(ctx context.Context, reqBody map[string]any) (rawControlResponse, error) {
	reqID := fmt.Sprintf("ctrl_%d", a.nextReqID.Add(1))
	ch := make(chan ctrlResult, 1)

	a.ctrlMu.Lock()
	a.ctrlPending[reqID] = ch
	a.ctrlMu.Unlock()

	err := a.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request":    reqBody,
	})
	if err != nil {
		a.ctrlMu.Lock()
		delete(a.ctrlPending, reqID)
		a.ctrlMu.Unlock()
		return rawControlResponse{}, err
	}

	select {
	case res := <-ch:
		return res.resp, res.err
	case <-ctx.Done():
		a.ctrlMu.Lock()
		delete(a.ctrlPending, reqID)
		a.ctrlMu.Unlock()
		return rawControlResponse{}, ctx.Err()
	}
}

func (a *Adapter) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	a.mu.RLock()
	ph := a.proc
	log := a.startOpts.Logger
	a.mu.RUnlock()
	if ph == nil {
		return errors.New("claude process is not running")
	}

	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if log != nil {
		log.Log("OUT", string(b))
	}
	_, err = ph.stdin.Write(append(b, '\n'))
	return err
}

func (a *Adapter) readStderrLoop(r io.Reader, log *debuglog.Logger) {
	br := bufio.NewReaderSize(r, 16*1024)
	for {
		line, err := backend.ReadLimitedLine(br, 1<<20)
		if trimmed := strings.TrimSpace(string(line)); trimmed != "" && log != nil {
			log.Log("STDERR", trimmed)
		}
		if err != nil {
			if errors.Is(err, backend.ErrLineTooLong) {
				continue
			}
			return
		}
	}
}

func (a *Adapter) readStdoutLoop(ph *procHandle, r io.Reader, log *debuglog.Logger) {
	defer close(ph.readerDone)
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		raw, err := backend.ReadLimitedLine(br, backend.MaxLineBytes)
		if errors.Is(err, backend.ErrLineTooLong) {
			if log != nil {
				log.Log("WARN", err.Error())
			}
			a.emit(backend.ErrorEvent{Kind: backend.ErrorProtocol, Err: err})
			continue
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 {
			if log != nil {
				log.Log("IN", string(trimmed))
			}
			a.handleLine(trimmed)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !a.closed.Load() {
				a.emit(backend.ErrorEvent{Kind: backend.ErrorCrash, Err: err})
			}
			a.cancelPendingControl(errors.New("claude stdout closed"))
			a.signalTurnDone(errors.New("claude stdout closed"))
			return
		}
	}
}

func (a *Adapter) handleLine(line []byte) {
	var env rawEnvelope
	if err := json.Unmarshal(line, &env); err != nil {
		return
	}

	switch env.Type {
	case "control_response":
		var resp rawControlResponse
		if json.Unmarshal(env.Response, &resp) != nil {
			return
		}
		a.ctrlMu.Lock()
		ch, ok := a.ctrlPending[resp.RequestID]
		if ok {
			delete(a.ctrlPending, resp.RequestID)
		}
		a.ctrlMu.Unlock()
		if ok {
			var cerr error
			if resp.Subtype == "error" {
				cerr = errors.New(resp.Error)
			}
			ch <- ctrlResult{resp: resp, err: cerr}
		}

	case "control_request":
		var req rawControlRequest
		if json.Unmarshal(env.Request, &req) != nil || req.Subtype != "can_use_tool" {
			return
		}
		a.mu.Lock()
		a.pendingPerms[env.RequestID] = pendingPermission{requestID: env.RequestID, rawInput: req.Input}
		sid := a.sessionID
		a.mu.Unlock()

		if req.ToolName == "ExitPlanMode" {
			a.emit(backend.PlanProposal{
				RequestID: env.RequestID,
				SessionID: sid,
				Title:     "Claude Plan Proposal",
				Plan:      extractPlanBody(req.Input),
				Options: []backend.PermissionOption{
					{ID: "approve", Label: "Approve & execute plan", Kind: "allow_once"},
					{ID: "reject", Label: "Reject plan", Kind: "reject_once"},
				},
			})
			return
		}
		title, args := summarizeToolInput(req.ToolName, req.Input)
		a.emit(backend.PermissionRequest{
			RequestID: env.RequestID,
			SessionID: sid,
			ToolName:  req.ToolName,
			Kind:      "execute",
			Title:     title,
			Args:      args,
			Options: []backend.PermissionOption{
				{ID: "allow", Label: "Allow", Kind: "allow_once"},
				{ID: "deny", Label: "Deny", Kind: "reject_once"},
			},
		})

	case "system":
		a.handleSystemEvent(&env)

	case "stream_event":
		a.handleStreamEvent(&env)

	case "assistant":
		a.handleAssistantMessage(&env)

	case "user":
		a.handleUserMessage(&env)

	case "result":
		a.handleResult(&env)
	}
}

func (a *Adapter) handleSystemEvent(env *rawEnvelope) {
	switch env.Subtype {
	case "init":
		a.mu.Lock()
		if env.SessionID != "" {
			a.sessionID = backend.SessionID(env.SessionID)
		}
		if env.Model != "" {
			a.model = env.Model
		}
		if env.PermissionMode != "" {
			a.mode = fromClaudeMode(env.PermissionMode)
		}
		if env.Version != "" {
			a.version = env.Version
		}
		sid := a.sessionID
		mod := a.model
		th := a.thoughtLevel
		mode := a.mode
		a.mu.Unlock()

		if mod != "" {
			a.emit(backend.ModelChanged{SessionID: sid, Model: mod, ThoughtLevel: th})
		}
		a.emit(backend.ModeChanged{SessionID: sid, Mode: mode})

	case "commands_changed":
		cmds := make([]backend.Command, 0, len(env.Commands))
		for _, c := range env.Commands {
			cmds = append(cmds, backend.Command{
				Name:        c.Name,
				Description: c.Description,
				Source:      "claude",
			})
		}
		a.mu.Lock()
		a.commands = cmds
		sid := a.sessionID
		a.mu.Unlock()
		a.emit(backend.CommandsUpdated{SessionID: sid, Commands: cmds})
	}
}

func (a *Adapter) handleStreamEvent(env *rawEnvelope) {
	var se rawStreamEvent
	if json.Unmarshal(env.Event, &se) != nil {
		return
	}
	sid := a.activeSID(env.SessionID)
	switch se.Type {
	case "content_block_delta":
		var dl rawDelta
		if json.Unmarshal(se.Delta, &dl) != nil {
			return
		}
		switch dl.Type {
		case "text_delta":
			if dl.Text != "" {
				a.turnMu.Lock()
				a.sawStreamText = true
				a.turnMu.Unlock()
				a.emit(backend.TextDelta{SessionID: sid, Text: dl.Text})
			}
		case "thinking_delta":
			if dl.Thinking != "" {
				a.turnMu.Lock()
				a.sawStreamThink = true
				a.turnMu.Unlock()
				a.emit(backend.ThoughtDelta{SessionID: sid, Text: dl.Thinking})
			}
		}
	case "content_block_start":
		var cb rawContentBlock
		if json.Unmarshal(se.ContentBlock, &cb) == nil && cb.Type == "tool_use" {
			a.emit(backend.ToolCallEvent{
				SessionID:  sid,
				ToolCallID: cb.ID,
				Name:       cb.Name,
				Status:     "in_progress",
			})
		}
	}
}

func (a *Adapter) handleAssistantMessage(env *rawEnvelope) {
	var msg rawMessageBody
	if json.Unmarshal(env.Message, &msg) != nil {
		return
	}
	sid := a.activeSID(env.SessionID)
	a.turnMu.Lock()
	sawText := a.sawStreamText
	sawThink := a.sawStreamThink
	a.turnMu.Unlock()

	for _, bl := range msg.Content {
		switch bl.Type {
		case "thinking":
			if !sawThink && bl.Thinking != "" {
				a.emit(backend.ThoughtDelta{SessionID: sid, Text: bl.Thinking})
			}
		case "text":
			if !sawText && bl.Text != "" {
				a.emit(backend.TextDelta{SessionID: sid, Text: bl.Text})
			}
		case "tool_use":
			title, args := summarizeToolInput(bl.Name, bl.Input)
			a.emit(backend.ToolCallEvent{
				SessionID:  sid,
				ToolCallID: bl.ID,
				Name:       bl.Name,
				Title:      title,
				Status:     "in_progress",
				Args:       args,
			})
			for _, de := range backend.ExtractDiffsFromToolCall(bl.Name, string(bl.Input), "") {
				de.SessionID = sid
				a.emit(de)
			}
			if strings.EqualFold(bl.Name, "TodoWrite") {
				if items := parseClaudeTodoWrite(bl.Input); len(items) > 0 {
					a.emit(backend.PlanEvent{SessionID: sid, Items: items})
				}
			}
		}
	}
}

func (a *Adapter) handleUserMessage(env *rawEnvelope) {
	var msg rawMessageBody
	if json.Unmarshal(env.Message, &msg) != nil {
		return
	}
	sid := a.activeSID(env.SessionID)
	for _, bl := range msg.Content {
		if bl.Type != "tool_result" {
			continue
		}
		status := "completed"
		if bl.IsError {
			status = "failed"
		}
		a.emit(backend.ToolCallEvent{
			SessionID:  sid,
			ToolCallID: bl.ToolUseID,
			Status:     status,
			Output:     extractToolResultText(bl.Content),
		})
	}
}

func (a *Adapter) handleResult(env *rawEnvelope) {
	sid := a.activeSID(env.SessionID)
	tok, ctxUpd := extractResultUsage(env, sid)
	if tok != nil {
		a.mu.Lock()
		a.tokens[sid] = *tok
		a.mu.Unlock()
	}
	if ctxUpd != nil {
		a.emit(*ctxUpd)
	}
	err := extractResultErr(env)
	a.emit(backend.TurnEnd{
		SessionID:  sid,
		StopReason: env.StopReason,
		Usage:      tok,
		Err:        err,
	})
	a.signalTurnDone(err)
}

func (a *Adapter) applyInitResponse(raw json.RawMessage) {
	var init rawInitResponse
	if len(raw) == 0 || json.Unmarshal(raw, &init) != nil {
		return
	}
	cmds := make([]backend.Command, 0, len(init.Commands))
	for _, c := range init.Commands {
		cmds = append(cmds, backend.Command{
			Name:        c.Name,
			Description: c.Description,
			Source:      "claude",
		})
	}
	models := make([]backend.ModelInfo, 0, len(init.Models))
	for _, m := range init.Models {
		label := m.DisplayName
		if m.ResolvedModel != "" && !strings.Contains(label, m.ResolvedModel) {
			label = fmt.Sprintf("%s (%s)", m.DisplayName, m.ResolvedModel)
		}
		models = append(models, backend.ModelInfo{
			ID:       m.Value,
			Label:    label,
			Thinking: append([]string(nil), m.SupportedEffortLevels...),
		})
	}

	a.mu.Lock()
	if init.ClaudeCodeVersion != "" {
		a.version = init.ClaudeCodeVersion
	}
	if init.CurrentPermissionMode != "" {
		a.mode = fromClaudeMode(init.CurrentPermissionMode)
	}
	if len(cmds) > 0 {
		a.commands = cmds
	}
	if len(models) > 0 {
		a.models = models
		if a.model == "" {
			a.model = models[0].ID
			a.models[0].Current = true
		}
	}
	a.mu.Unlock()
}

func (a *Adapter) snapshotState() backend.SessionState {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return backend.SessionState{
		SessionID:     a.sessionID,
		Model:         a.model,
		ThoughtLevel:  a.thoughtLevel,
		Mode:          a.mode,
		Models:        append([]backend.ModelInfo(nil), a.models...),
		Thinking:      append([]string(nil), a.thinking...),
		SupportedMode: append([]backend.Mode(nil), backend.DefaultModeOrder...),
	}
}

func (a *Adapter) activeSID(raw string) backend.SessionID {
	if raw != "" {
		return backend.SessionID(raw)
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.sessionID
}

func (a *Adapter) emit(ev backend.Event) {
	if a.closed.Load() {
		return
	}
	select {
	case <-a.stopEvents:
		return
	case a.events <- ev:
	}
}

func (a *Adapter) cancelPendingControl(err error) {
	a.ctrlMu.Lock()
	for k, ch := range a.ctrlPending {
		delete(a.ctrlPending, k)
		ch <- ctrlResult{err: err}
	}
	a.ctrlMu.Unlock()
}

func (a *Adapter) signalTurnDone(err error) {
	a.turnMu.Lock()
	ch := a.turnDoneCh
	a.turnDoneCh = nil
	a.turnMu.Unlock()
	if ch != nil {
		ch <- err
	}
}

func (a *Adapter) cancelAllPendingPerms() {
	a.mu.Lock()
	ids := make([]string, 0, len(a.pendingPerms))
	for k := range a.pendingPerms {
		ids = append(ids, k)
		delete(a.pendingPerms, k)
	}
	a.mu.Unlock()
	for _, id := range ids {
		_ = a.RespondPermission(context.Background(), id, backend.Decision{Cancelled: true})
	}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func parseClaudeTodoWrite(raw json.RawMessage) []backend.PlanItem {
	if len(raw) == 0 {
		return nil
	}
	var parsed struct {
		Todos []struct {
			Content string `json:"content"`
			Text    string `json:"text"`
			Status  string `json:"status"`
		} `json:"todos"`
	}
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.Todos) == 0 {
		return nil
	}
	items := make([]backend.PlanItem, 0, len(parsed.Todos))
	for _, t := range parsed.Todos {
		txt := strings.TrimSpace(t.Content)
		if txt == "" {
			txt = strings.TrimSpace(t.Text)
		}
		if txt == "" {
			continue
		}
		st := "pending"
		switch strings.ToLower(strings.TrimSpace(t.Status)) {
		case "completed", "done":
			st = "done"
		case "in_progress", "running", "active":
			st = "in_progress"
		}
		items = append(items, backend.PlanItem{Text: txt, Status: st})
	}
	return items
}
