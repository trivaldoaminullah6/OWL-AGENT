package acp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"owl-agent/internal/backend"
	"owl-agent/internal/debuglog"
)

// StartOptions configures how the backend ACP process is spawned.
type StartOptions struct {
	AgyPath  string
	Agent    string
	Mode     string
	Sandbox  bool
	AddDirs  []string
	Logger   *debuglog.Logger
	ExtraEnv []string
	// OverrideArgs is used by unit tests (e.g. fakeagy) instead of "acp" subcommand.
	OverrideArgs []string
}

type rpcResult struct {
	msg *RPCMessage
	err error
}

// Client manages the lifecycle and JSON-RPC 2.0 conversation with `agy acp`.
type Client struct {
	cmd    *exec.Cmd
	pgid   int
	stdin  io.WriteCloser
	tx     *Transport
	log    *debuglog.Logger
	waitCh <-chan error

	events chan Event

	nextID atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan rpcResult

	permMu      sync.Mutex
	pendingPerm map[string]json.RawMessage

	activeMu        sync.Mutex
	activeSessionID string
	promptActive    bool

	closeOnce sync.Once
	closed    atomic.Bool
}

// NewClient creates a Client instance. Call Start before issuing RPC calls.
func NewClient() *Client {
	return &Client{
		events:      make(chan Event, 256),
		pending:     make(map[string]chan rpcResult),
		pendingPerm: make(map[string]json.RawMessage),
	}
}

// Events returns the read-only channel of typed ACP events.
func (c *Client) Events() <-chan Event {
	return c.events
}

// Start spawns `agy acp` (or OverrideArgs for tests) and starts reader goroutines.
func (c *Client) Start(_ context.Context, opts StartOptions) error {
	if opts.AgyPath == "" {
		return errors.New("agy path is empty")
	}
	c.log = opts.Logger

	args := opts.OverrideArgs
	if args == nil {
		args = []string{"acp"}
		if opts.Agent != "" {
			args = append(args, "--agent", opts.Agent)
		}
		if opts.Sandbox {
			args = append(args, "--sandbox")
		}
		for _, dir := range opts.AddDirs {
			if dir != "" {
				args = append(args, "--add-dir", dir)
			}
		}
	}

	cmd := exec.Command(opts.AgyPath, args...)
	configureCmd(cmd)
	cmd.Env = append(os.Environ(), "OWL_INSTANCE_ID="+newInstanceID())
	if len(opts.ExtraEnv) > 0 {
		cmd.Env = append(cmd.Env, opts.ExtraEnv...)
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("create stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("create stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("create stderr pipe: %w", err)
	}

	pgid, waitCh, err := startCommandLocked(cmd)
	if err != nil {
		return err
	}

	c.cmd = cmd
	c.pgid = pgid
	c.stdin = stdin
	c.waitCh = waitCh
	c.tx = NewTransport(stdout, stdin, c.log)

	go c.readStderrLoop(stderr)
	go c.readStdoutLoop()
	go c.watchExit()

	return nil
}

func (c *Client) emit(ev Event) {
	if c.closed.Load() {
		return
	}
	select {
	case c.events <- ev:
	default:
		// Drop only if buffer completely saturated during shutdown; otherwise block briefly.
		select {
		case c.events <- ev:
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *Client) readStderrLoop(r io.Reader) {
	br := bufio.NewReaderSize(r, 16*1024)
	for {
		line, err := backend.ReadLimitedLine(br, 1<<20)
		trimmed := strings.TrimRight(string(line), "\r\n")
		if trimmed != "" && c.log != nil {
			c.log.Log("STDERR", trimmed)
		}
		if err != nil {
			if errors.Is(err, backend.ErrLineTooLong) {
				continue
			}
			return
		}
	}
}

func (c *Client) readStdoutLoop() {
	for {
		msg, err := c.tx.ReadMessage()
		if err != nil {
			if !c.closed.Load() {
				if errors.Is(err, io.EOF) {
					c.failAllPending(errors.New("agy acp stdout closed unexpectedly"))
					c.emit(ProcessErrEvent{Err: errors.New("agy acp process exited")})
				} else {
					// Malformed JSON line or transient read error: log and keep reading unless stream ended.
					if c.log != nil {
						c.log.Log("ERR", err.Error())
					}
					c.emit(ProcessErrEvent{Err: err})
					if errors.Is(err, os.ErrClosed) {
						return
					}
					continue
				}
			}
			return
		}
		c.dispatchIncoming(msg)
	}
}

func (c *Client) watchExit() {
	err := <-c.waitCh
	if !c.closed.Load() {
		if err != nil {
			c.failAllPending(fmt.Errorf("agy acp exited: %w", err))
			c.emit(ProcessErrEvent{Err: fmt.Errorf("agy acp exited: %w", err)})
		} else {
			c.failAllPending(errors.New("agy acp exited"))
		}
	}
}

func (c *Client) dispatchIncoming(msg *RPCMessage) {
	switch {
	case msg.IsResponse():
		key := NormalizeID(msg.ID)
		c.pendingMu.Lock()
		ch, ok := c.pending[key]
		if ok {
			delete(c.pending, key)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- rpcResult{msg: msg}
			close(ch)
		}
	case msg.IsServerRequest():
		c.handleServerRequest(msg)
	case msg.IsNotification():
		c.handleNotification(msg)
	}
}

func (c *Client) handleServerRequest(msg *RPCMessage) {
	switch msg.Method {
	case "session/request_permission":
		var p PermissionRequestParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			c.emit(ProcessErrEvent{Err: fmt.Errorf("decode permission request: %w", err)})
			return
		}
		idCopy := append(json.RawMessage(nil), bytes.TrimSpace(msg.ID)...)
		key := NormalizeID(idCopy)
		c.permMu.Lock()
		c.pendingPerm[key] = idCopy
		c.permMu.Unlock()

		c.emit(PermissionEvent{
			RequestID: idCopy,
			SessionID: p.SessionID,
			ToolName:  p.ToolCall.Name,
			Kind:      p.ToolCall.Kind,
			Title:     p.ToolCall.Title,
			Args:      prettyJSON(coalesceRaw(p.ToolCall.Args, p.ToolCall.RawInput)),
			Options:   p.Options,
		})
	default:
		// Unknown server request: reply method-not-found so agent never deadlocks.
		_ = c.tx.WriteJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      msg.ID,
			"error": map[string]any{
				"code":    -32601,
				"message": fmt.Sprintf("method %q not implemented by owl-agent client", msg.Method),
			},
		})
	}
}

func (c *Client) handleNotification(msg *RPCMessage) {
	if msg.Method != "session/update" {
		return
	}
	var p SessionUpdateParams
	if err := json.Unmarshal(msg.Params, &p); err != nil {
		c.emit(ProcessErrEvent{Err: fmt.Errorf("decode session/update: %w", err)})
		return
	}
	u := p.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if txt := extractTextContent(u.Content); txt != "" {
			c.emit(ChunkEvent{SessionID: p.SessionID, Text: txt})
		}
	case "user_message_chunk":
		if txt := extractTextContent(u.Content); txt != "" {
			c.emit(ChunkEvent{SessionID: p.SessionID, Text: txt, IsUser: true})
		}
	case "agent_thought_chunk":
		if txt := extractTextContent(u.Content); txt != "" {
			c.emit(ThoughtChunkEvent{SessionID: p.SessionID, Text: txt})
		}
	case "tool_call":
		c.emit(ToolCallEvent{
			SessionID:  p.SessionID,
			ToolCallID: u.ToolCallID,
			Name:       u.Name,
			Kind:       u.Kind,
			Title:      u.Title,
			Status:     u.Status,
			Args:       compactJSON(coalesceRaw(u.Args, u.RawInput)),
			Diffs:      extractToolDiffs(u.Content),
		})
	case "tool_call_update":
		c.emit(ToolCallUpdateEvent{
			SessionID:  p.SessionID,
			ToolCallID: u.ToolCallID,
			Name:       u.Name,
			Kind:       u.Kind,
			Title:      u.Title,
			Status:     u.Status,
			Args:       compactJSON(coalesceRaw(u.Args, u.RawInput)),
			Output:     extractToolOutput(u.RawOutput, u.Content),
			Diffs:      extractToolDiffs(u.Content),
		})
	case "available_commands_update":
		c.emit(CommandsUpdatedEvent{
			SessionID: p.SessionID,
			Commands:  u.AvailableCommands,
		})
	case "config_option_update":
		c.emit(ConfigUpdatedEvent{
			SessionID:     p.SessionID,
			ConfigOptions: u.ConfigOptions,
		})
	case "usage_update":
		c.emit(UsageUpdateEvent{
			SessionID: p.SessionID,
			Used:      u.Used,
			Size:      u.Size,
		})
	case "session_info_update":
		c.emit(SessionInfoEvent{
			SessionID: p.SessionID,
			Title:     u.Title,
		})
	}
}

func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	idNum := c.nextID.Add(1)
	rawID := json.RawMessage(strconv.FormatInt(idNum, 10))
	key := NormalizeID(rawID)

	ch := make(chan rpcResult, 1)
	c.pendingMu.Lock()
	c.pending[key] = ch
	c.pendingMu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"method":  method,
		"params":  params,
	}
	if err := c.tx.WriteJSON(req); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return fmt.Errorf("%s write: %w", method, err)
	}

	select {
	case res, ok := <-ch:
		if !ok {
			return fmt.Errorf("%s aborted: connection closed", method)
		}
		if res.err != nil {
			return fmt.Errorf("%s failed: %w", method, res.err)
		}
		if res.msg.Error != nil {
			return fmt.Errorf("%s rpc error (%d): %s", method, res.msg.Error.Code, res.msg.Error.Message)
		}
		if out != nil && len(res.msg.Result) > 0 {
			if err := json.Unmarshal(res.msg.Result, out); err != nil {
				return fmt.Errorf("%s decode result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

func (c *Client) failAllPending(err error) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for k, ch := range c.pending {
		delete(c.pending, k)
		ch <- rpcResult{err: err}
		close(ch)
	}
}

// Initialize performs the ACP protocol handshake.
func (c *Client) Initialize(ctx context.Context) (*InitializeResult, error) {
	var res InitializeResult
	params := map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    "owl-agent",
			"version": "0.1.0",
		},
	}
	if err := c.call(ctx, "initialize", params, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// NewSession starts a new ACP session rooted at cwd.
func (c *Client) NewSession(ctx context.Context, cwd string) (*SessionNewResult, error) {
	var res SessionNewResult
	params := map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	if err := c.call(ctx, "session/new", params, &res); err != nil {
		return nil, err
	}
	c.setActiveSession(res.SessionID, false)
	return &res, nil
}

// LoadSession loads an existing session and replays its history via session/update.
func (c *Client) LoadSession(ctx context.Context, sessionID, cwd string) (*SessionNewResult, error) {
	var res SessionNewResult
	params := map[string]any{
		"sessionId":  sessionID,
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	if err := c.call(ctx, "session/load", params, &res); err != nil {
		return nil, err
	}
	c.setActiveSession(res.SessionID, false)
	return &res, nil
}

// ResumeSession attaches to an existing session without replaying history.
func (c *Client) ResumeSession(ctx context.Context, sessionID, cwd string) (*SessionNewResult, error) {
	var res SessionNewResult
	params := map[string]any{
		"sessionId":  sessionID,
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	if err := c.call(ctx, "session/resume", params, &res); err != nil {
		return nil, err
	}
	c.setActiveSession(res.SessionID, false)
	return &res, nil
}

// ListSessions fetches saved conversations from the backend.
func (c *Client) ListSessions(ctx context.Context) ([]SessionSummary, error) {
	var res SessionListResult
	if err := c.call(ctx, "session/list", map[string]any{}, &res); err != nil {
		return nil, err
	}
	return res.Sessions, nil
}

// SetConfigOption updates model, thought_level, or mode for sessionID.
func (c *Client) SetConfigOption(ctx context.Context, sessionID, configID, value string) ([]ConfigOption, error) {
	var res SetConfigOptionResult
	params := map[string]any{
		"sessionId": sessionID,
		"configId":  configID,
		"value":     value,
	}
	if err := c.call(ctx, "session/set_config_option", params, &res); err != nil {
		return nil, err
	}
	return res.ConfigOptions, nil
}

// Prompt sends a single text prompt turn and emits streaming updates.
func (c *Client) Prompt(ctx context.Context, sessionID, text string) (*PromptResult, error) {
	return c.PromptBlocks(ctx, sessionID, []PromptBlock{{Type: "text", Text: text}})
}

// PromptBlocks sends a multi-block prompt (text, images, embedded resources) and
// waits for the turn response, emitting streaming notifications and PromptDoneEvent.
func (c *Client) PromptBlocks(ctx context.Context, sessionID string, blocks []PromptBlock) (*PromptResult, error) {
	c.setActiveSession(sessionID, true)
	defer c.setActiveSession(sessionID, false)

	var res PromptResult
	params := map[string]any{
		"sessionId": sessionID,
		"prompt":    blocks,
	}
	err := c.call(ctx, "session/prompt", params, &res)
	c.emit(PromptDoneEvent{
		SessionID:  sessionID,
		StopReason: res.StopReason,
		Usage:      res.Usage,
		Err:        err,
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// Cancel sends session/cancel and replies cancelled to all pending permissions.
func (c *Client) Cancel(sessionID string) error {
	c.cancelAllPendingPermissions()
	if sessionID == "" {
		c.activeMu.Lock()
		sessionID = c.activeSessionID
		c.activeMu.Unlock()
	}
	if sessionID == "" {
		return nil
	}
	return c.tx.WriteJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/cancel",
		"params": map[string]any{
			"sessionId": sessionID,
		},
	})
}

// RespondPermissionSelected replies to session/request_permission with a chosen optionId.
func (c *Client) RespondPermissionSelected(rawID json.RawMessage, optionID string) error {
	c.deletePendingPerm(rawID)
	return c.tx.WriteJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"result": map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": optionID,
			},
		},
	})
}

// RespondPermissionCancelled replies to session/request_permission with cancelled outcome.
func (c *Client) RespondPermissionCancelled(rawID json.RawMessage) error {
	c.deletePendingPerm(rawID)
	return c.tx.WriteJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"result": map[string]any{
			"outcome": map[string]any{
				"outcome": "cancelled",
			},
		},
	})
}

func (c *Client) deletePendingPerm(rawID json.RawMessage) {
	key := NormalizeID(rawID)
	c.permMu.Lock()
	delete(c.pendingPerm, key)
	c.permMu.Unlock()
}

func (c *Client) cancelAllPendingPermissions() {
	c.permMu.Lock()
	items := make([]json.RawMessage, 0, len(c.pendingPerm))
	for k, v := range c.pendingPerm {
		items = append(items, v)
		delete(c.pendingPerm, k)
	}
	c.permMu.Unlock()

	for _, id := range items {
		_ = c.tx.WriteJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]any{
				"outcome": map[string]any{
					"outcome": "cancelled",
				},
			},
		})
	}
}

func (c *Client) setActiveSession(sid string, active bool) {
	c.activeMu.Lock()
	if sid != "" {
		c.activeSessionID = sid
	}
	c.promptActive = active
	c.activeMu.Unlock()
}

// Close executes the ordered shutdown sequence and unconditionally reaps the process group.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)

		// 1. Reply cancelled to any pending permission requests.
		c.cancelAllPendingPermissions()

		// 2. Send session/cancel if a prompt turn is currently active.
		c.activeMu.Lock()
		sid := c.activeSessionID
		active := c.promptActive
		c.activeMu.Unlock()
		if active && sid != "" && c.tx != nil {
			_ = c.tx.WriteJSON(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/cancel",
				"params":  map[string]any{"sessionId": sid},
			})
		}

		// 3. Close stdin and wait briefly for agy acp to exit.
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		if c.waitCh != nil {
			select {
			case <-c.waitCh:
			case <-time.After(2 * time.Second):
			}
		}

		// 4. Unconditionally kill the entire process group so grandchild MCP processes
		// (e.g., figcraft) cannot outlive agy acp.
		killProcessGroup(c.pgid)

		c.failAllPending(errors.New("client closed"))
	})
	return nil
}

func newInstanceID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func coalesceRaw(a, b json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(a)) > 0 {
		return a
	}
	return b
}

func compactJSON(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return ""
	}
	var dst bytes.Buffer
	if err := json.Compact(&dst, b); err == nil {
		return dst.String()
	}
	return string(b)
}

func prettyJSON(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return ""
	}
	var dst bytes.Buffer
	if err := json.Indent(&dst, b, "", "  "); err == nil {
		return dst.String()
	}
	return string(b)
}

func extractTextContent(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return ""
	}
	var tc TextContent
	if err := json.Unmarshal(b, &tc); err == nil && tc.Text != "" {
		return tc.Text
	}
	return ""
}

func extractToolOutput(rawOutput, content json.RawMessage) string {
	b := bytes.TrimSpace(rawOutput)
	if len(b) > 0 && !bytes.Equal(b, []byte("null")) {
		var s string
		if err := json.Unmarshal(b, &s); err == nil {
			return s
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err == nil {
			var parts []string
			if stdout, ok := m["stdout"].(string); ok && strings.TrimSpace(stdout) != "" {
				parts = append(parts, strings.TrimSpace(stdout))
			}
			if stderr, ok := m["stderr"].(string); ok && strings.TrimSpace(stderr) != "" {
				parts = append(parts, strings.TrimSpace(stderr))
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n")
			}
			for _, k := range []string{"output", "content", "text", "message"} {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					return v
				}
			}
		}
		return compactJSON(b)
	}
	cb := bytes.TrimSpace(content)
	if len(cb) == 0 {
		return ""
	}
	var items []struct {
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(cb, &items); err == nil {
		var parts []string
		for _, it := range items {
			if it.Content.Text != "" {
				parts = append(parts, it.Content.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func extractToolDiffs(content json.RawMessage) []ToolDiff {
	cb := bytes.TrimSpace(content)
	if len(cb) == 0 || bytes.Equal(cb, []byte("null")) {
		return nil
	}
	var items []struct {
		Type       string `json:"type"`
		Path       string `json:"path"`
		OldText    string `json:"oldText"`
		OldTextAlt string `json:"old_text"`
		NewText    string `json:"newText"`
		NewTextAlt string `json:"new_text"`
	}
	if err := json.Unmarshal(cb, &items); err != nil {
		return nil
	}
	var diffs []ToolDiff
	for _, it := range items {
		if it.Type != "diff" {
			continue
		}
		oldT := it.OldText
		if oldT == "" {
			oldT = it.OldTextAlt
		}
		newT := it.NewText
		if newT == "" {
			newT = it.NewTextAlt
		}
		if it.Path == "" && oldT == "" && newT == "" {
			continue
		}
		diffs = append(diffs, ToolDiff{
			Path:    it.Path,
			OldText: oldT,
			NewText: newT,
		})
	}
	return diffs
}
