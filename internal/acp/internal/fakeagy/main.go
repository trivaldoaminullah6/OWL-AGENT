package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
)

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
}

func emit(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func main() {
	scenario := os.Getenv("OWL_FAKE_SCENARIO")
	if scenario == "" {
		scenario = "basic"
	}

	br := bufio.NewReaderSize(os.Stdin, 64*1024)
	var permDone bool
	var permReplyCh = make(chan rpcReq, 4)
	var promptMu sync.Mutex
	var activePromptID json.RawMessage
	var activeSessionID = "fake-session-1"

	lines := make(chan string)
	go func() {
		for {
			l, err := br.ReadString('\n')
			if l != "" {
				lines <- strings.TrimSpace(l)
			}
			if err != nil {
				close(lines)
				return
			}
		}
	}()

	for l := range lines {
		if l == "" {
			continue
		}
		var req rpcReq
		if err := json.Unmarshal([]byte(l), &req); err != nil {
			continue
		}

		// Response to server-initiated permission request
		if req.Method == "" && len(req.ID) > 0 {
			permReplyCh <- req
			continue
		}

		switch req.Method {
		case "initialize":
			emit(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]any{"name": "FakeACP", "version": "1.5.25"},
					"agentCapabilities": map[string]any{
						"loadSession": true,
					},
				},
			})

		case "session/new":
			emit(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"sessionId": activeSessionID,
					"models": map[string]any{
						"currentModelId": "gemini-4-neon-high",
						"availableModels": []map[string]any{
							{"modelId": "gemini-4-neon-high", "name": "Gemini 4 Neon (High)"},
							{"modelId": "gemini-4-carbon-low", "name": "Gemini 4 Carbon (Low)"},
						},
					},
					"modes": map[string]any{
						"currentModeId": "default",
						"availableModes": []map[string]any{
							{"id": "default", "name": "Default"},
							{"id": "plan", "name": "Plan"},
						},
					},
					"configOptions": []map[string]any{
						{
							"id":           "model",
							"name":         "Model",
							"category":     "model",
							"type":         "select",
							"currentValue": "gemini-4-neon",
							"options": []map[string]any{
								{"value": "gemini-4-neon", "name": "Gemini 4 Neon"},
								{"value": "gemini-4-carbon", "name": "Gemini 4 Carbon"},
							},
						},
						{
							"id":           "thought_level",
							"name":         "Thinking Level",
							"category":     "thought_level",
							"type":         "select",
							"currentValue": "high",
							"options": []map[string]any{
								{"value": "low", "name": "Low"},
								{"value": "high", "name": "High"},
							},
						},
						{
							"id":           "mode",
							"name":         "Mode",
							"category":     "mode",
							"type":         "select",
							"currentValue": "default",
							"options": []map[string]any{
								{"value": "default", "name": "Default"},
								{"value": "plan", "name": "Plan"},
							},
						},
					},
				},
			})
			emit(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": activeSessionID,
					"update": map[string]any{
						"sessionUpdate": "available_commands_update",
						"availableCommands": []map[string]any{
							{"name": "plan", "description": "Plan carefully"},
							{"name": "goal", "description": "Run until goal done"},
						},
					},
				},
			})

		case "session/list":
			emit(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"sessions": []map[string]any{
						{"sessionId": "old-sess-1", "cwd": "/tmp", "title": "Old Session", "updatedAt": "2026-12-06T12:00:00Z"},
					},
				},
			})

		case "session/set_config_option":
			emit(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"configOptions": []map[string]any{
						{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "gemini-4-carbon"},
					},
				},
			})

		case "session/cancel":
			promptMu.Lock()
			pid := activePromptID
			activePromptID = nil
			promptMu.Unlock()
			if len(pid) > 0 {
				emit(map[string]any{
					"jsonrpc": "2.0",
					"id":      pid,
					"result": map[string]any{
						"stopReason": "cancelled",
						"usage":      map[string]any{"totalTokens": 12},
					},
				})
			}

		case "session/prompt":
			promptMu.Lock()
			activePromptID = req.ID
			promptMu.Unlock()
			switch scenario {
			case "crash":
				os.Exit(42)
			case "malformed_json":
				fmt.Println("{this-is-not-json")
				emit(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": activeSessionID,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "RECOVERED_OK"},
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"stopReason": "end_turn", "usage": map[string]any{"totalTokens": 10}},
				})
			case "permission_allow", "permission_cancel":
				if !permDone {
					permDone = true
					emit(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": activeSessionID,
							"update": map[string]any{
								"sessionUpdate": "tool_call",
								"toolCallId":    "call_1",
								"name":          "run_command",
								"kind":          "execute",
								"status":        "pending",
								"title":         "echo hi",
							},
						},
					})
					emit(map[string]any{
						"jsonrpc": "2.0",
						"id":      "1",
						"method":  "session/request_permission",
						"params": map[string]any{
							"sessionId": activeSessionID,
							"toolCall": map[string]any{
								"toolCallId": "call_1",
								"name":       "run_command",
								"kind":       "execute",
								"title":      "echo hi",
								"args":       map[string]any{"CommandLine": "echo hi"},
							},
							"options": []map[string]any{
								{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
								{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
							},
						},
					})
					// Wait for permission reply or cancel in a goroutine so main loop keeps reading stdin!
					promptIDCopy := append(json.RawMessage(nil), req.ID...)
					go func() {
						reply := <-permReplyCh
						var res struct {
							Outcome struct {
								Outcome  string `json:"outcome"`
								OptionID string `json:"optionId"`
							} `json:"outcome"`
						}
						_ = json.Unmarshal(reply.Result, &res)
						if res.Outcome.Outcome == "cancelled" {
							promptMu.Lock()
							pid := activePromptID
							activePromptID = nil
							promptMu.Unlock()
							if len(pid) > 0 {
								emit(map[string]any{
									"jsonrpc": "2.0",
									"id":      promptIDCopy,
									"result":  map[string]any{"stopReason": "cancelled"},
								})
							}
							return
						}
						emit(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": activeSessionID,
								"update": map[string]any{
									"sessionUpdate": "agent_message_chunk",
									"content":       map[string]any{"type": "text", "text": "OPT:" + res.Outcome.OptionID},
								},
							},
						})
						emit(map[string]any{
							"jsonrpc": "2.0",
							"id":      promptIDCopy,
							"result":  map[string]any{"stopReason": "end_turn"},
						})
						activePromptID = nil
					}()
				}
			default: // basic
				emit(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": activeSessionID,
						"update": map[string]any{
							"sessionUpdate": "agent_thought_chunk",
							"content":       map[string]any{"type": "text", "text": "thinking..."},
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": activeSessionID,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "HELLO_FAKE"},
						},
					},
				})
				emit(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"stopReason": "end_turn",
						"usage":      map[string]any{"totalTokens": 42},
					},
				})
				activePromptID = nil
			}
		}
	}
}
