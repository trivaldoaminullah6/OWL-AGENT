package acp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildFakeAgy(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fakeagy")
	cmd := exec.Command("go", "build", "-o", bin, "./internal/fakeagy")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build fakeagy: %v\n%s", err, out)
	}
	return bin
}

func TestFixturesDecode(t *testing.T) {
	// initialize.json
	initRaw, err := os.ReadFile("testdata/initialize.json")
	if err != nil {
		t.Fatalf("read initialize.json: %v", err)
	}
	var rpc RPCMessage
	if err := json.Unmarshal(initRaw, &rpc); err != nil {
		t.Fatalf("unmarshal initialize rpc: %v", err)
	}
	if !rpc.IsResponse() {
		t.Fatalf("initialize expected response")
	}
	var initRes InitializeResult
	if err := json.Unmarshal(rpc.Result, &initRes); err != nil {
		t.Fatalf("unmarshal InitializeResult: %v", err)
	}
	if initRes.AgentInfo.Version == "" || !initRes.AgentCapabilities.LoadSession {
		t.Fatalf("unexpected InitializeResult: %+v", initRes)
	}

	// permission_request.json (string id)
	permRaw, err := os.ReadFile("testdata/permission_request.json")
	if err != nil {
		t.Fatalf("read permission_request.json: %v", err)
	}
	var permRPC RPCMessage
	if err := json.Unmarshal(permRaw, &permRPC); err != nil {
		t.Fatalf("unmarshal perm rpc: %v", err)
	}
	if !permRPC.IsServerRequest() || NormalizeID(permRPC.ID) != `"1"` {
		t.Fatalf("unexpected perm server req: isReq=%v id=%s", permRPC.IsServerRequest(), NormalizeID(permRPC.ID))
	}
	var permParams PermissionRequestParams
	if err := json.Unmarshal(permRPC.Params, &permParams); err != nil {
		t.Fatalf("unmarshal PermissionRequestParams: %v", err)
	}
	if len(permParams.Options) != 2 || permParams.ToolCall.Name != "run_command" {
		t.Fatalf("unexpected perm params: %+v", permParams)
	}

	// usage.json & models.txt
	usageRaw, err := os.ReadFile("testdata/usage.json")
	if err != nil {
		t.Fatalf("read usage.json: %v", err)
	}
	rep, err := ParseUsageJSON(usageRaw)
	if err != nil || len(rep.Command.Data.Groups) == 0 {
		t.Fatalf("ParseUsageJSON: %v, rep=%+v", err, rep)
	}

	modelsRaw, err := os.ReadFile("testdata/models.txt")
	if err != nil {
		t.Fatalf("read models.txt: %v", err)
	}
	models := ParseModelsText("⠋ Fetching available models...\r" + string(modelsRaw))
	if len(models) == 0 || models[0].ModelID == "" {
		t.Fatalf("ParseModelsText returned %+v", models)
	}
}

func startFakeClient(t *testing.T, fakeBin, scenario string) *Client {
	t.Helper()
	c := NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := c.Start(ctx, StartOptions{
		AgyPath:      fakeBin,
		OverrideArgs: []string{},
		ExtraEnv:     []string{"OWL_FAKE_SCENARIO=" + scenario},
	})
	if err != nil {
		t.Fatalf("Start(%s): %v", scenario, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestClientBasicStreamingAndCommands(t *testing.T) {
	bin := buildFakeAgy(t)
	c := startFakeClient(t, bin, "basic")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	initRes, err := c.Initialize(ctx)
	if err != nil || initRes.AgentInfo.Version != "1.5.25" {
		t.Fatalf("Initialize: %v, %+v", err, initRes)
	}
	sessRes, err := c.NewSession(ctx, "/tmp")
	if err != nil || sessRes.SessionID != "fake-session-1" {
		t.Fatalf("NewSession: %v, %+v", err, sessRes)
	}

	res, err := c.Prompt(ctx, sessRes.SessionID, "hi")
	if err != nil || res.StopReason != "end_turn" {
		t.Fatalf("Prompt: %v, %+v", err, res)
	}

	var gotText, gotThought string
	var gotCmds int
	timeout := time.After(2 * time.Second)
drain:
	for {
		select {
		case ev := <-c.Events():
			switch e := ev.(type) {
			case ChunkEvent:
				gotText += e.Text
			case ThoughtChunkEvent:
				gotThought += e.Text
			case CommandsUpdatedEvent:
				gotCmds = len(e.Commands)
			case PromptDoneEvent:
				break drain
			}
		case <-timeout:
			t.Fatal("timed out waiting for PromptDoneEvent")
		}
	}
	if gotText != "HELLO_FAKE" || gotThought != "thinking..." || gotCmds != 2 {
		t.Fatalf("events mismatch: text=%q thought=%q cmds=%d", gotText, gotThought, gotCmds)
	}
}

func TestClientPermissionSelectedAndRejected(t *testing.T) {
	bin := buildFakeAgy(t)
	for _, option := range []string{"allow", "deny"} {
		t.Run(option, func(t *testing.T) {
			c := startFakeClient(t, bin, "permission_allow")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if _, err := c.Initialize(ctx); err != nil {
				t.Fatal(err)
			}
			sess, err := c.NewSession(ctx, "/tmp")
			if err != nil {
				t.Fatal(err)
			}

			promptErr := make(chan error, 1)
			go func() {
				_, err := c.Prompt(ctx, sess.SessionID, "run tool")
				promptErr <- err
			}()

			var gotText string
			deadline := time.After(3 * time.Second)
		loop:
			for {
				select {
				case ev := <-c.Events():
					switch e := ev.(type) {
					case PermissionEvent:
						if err := c.RespondPermissionSelected(e.RequestID, option); err != nil {
							t.Fatalf("RespondPermissionSelected: %v", err)
						}
					case ChunkEvent:
						gotText += e.Text
					case PromptDoneEvent:
						break loop
					}
				case <-deadline:
					t.Fatal("timed out waiting for permission flow")
				}
			}
			if err := <-promptErr; err != nil {
				t.Fatalf("Prompt err: %v", err)
			}
			if gotText != "OPT:"+option {
				t.Fatalf("gotText=%q, want %q", gotText, "OPT:"+option)
			}
		})
	}
}

func TestClientPermissionCancel(t *testing.T) {
	bin := buildFakeAgy(t)
	c := startFakeClient(t, bin, "permission_cancel")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := c.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	sess, err := c.NewSession(ctx, "/tmp")
	if err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan *PromptResult, 1)
	go func() {
		res, _ := c.Prompt(ctx, sess.SessionID, "run tool")
		doneCh <- res
	}()

	deadline := time.After(3 * time.Second)
loop:
	for {
		select {
		case ev := <-c.Events():
			if _, ok := ev.(PermissionEvent); ok {
				if err := c.Cancel(sess.SessionID); err != nil {
					t.Fatalf("Cancel: %v", err)
				}
			}
			if pd, ok := ev.(PromptDoneEvent); ok {
				if pd.StopReason != "cancelled" {
					t.Fatalf("StopReason = %q, want cancelled", pd.StopReason)
				}
				break loop
			}
		case <-deadline:
			t.Fatal("timed out waiting for cancelled prompt")
		}
	}
	res := <-doneCh
	if res == nil || res.StopReason != "cancelled" {
		t.Fatalf("prompt result = %+v", res)
	}
}

func TestClientMalformedJSONAndCrash(t *testing.T) {
	bin := buildFakeAgy(t)

	// Malformed JSON line followed by valid chunk
	c := startFakeClient(t, bin, "malformed_json")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = c.Initialize(ctx)
	sess, _ := c.NewSession(ctx, "/tmp")
	res, err := c.Prompt(ctx, sess.SessionID, "hi")
	if err != nil || res.StopReason != "end_turn" {
		t.Fatalf("expected recovery after malformed line, got res=%+v err=%v", res, err)
	}

	var gotChunk string
	var gotErr bool
	timeout := time.After(2 * time.Second)
drain:
	for {
		select {
		case ev := <-c.Events():
			switch e := ev.(type) {
			case ProcessErrEvent:
				if strings.Contains(e.Err.Error(), "decode json-rpc") {
					gotErr = true
				}
			case ChunkEvent:
				gotChunk += e.Text
			case PromptDoneEvent:
				break drain
			}
		case <-timeout:
			t.Fatal("timeout")
		}
	}
	if !gotErr || gotChunk != "RECOVERED_OK" {
		t.Fatalf("gotErr=%v gotChunk=%q", gotErr, gotChunk)
	}

	// Abrupt process crash
	crashClient := startFakeClient(t, bin, "crash")
	_, _ = crashClient.Initialize(ctx)
	csess, _ := crashClient.NewSession(ctx, "/tmp")
	_, cerr := crashClient.Prompt(ctx, csess.SessionID, "crash")
	if cerr == nil {
		t.Fatal("expected error when fakeagy crashes")
	}
}
