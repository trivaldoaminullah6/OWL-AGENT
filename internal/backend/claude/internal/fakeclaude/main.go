package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type inMsg struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
	Response  json.RawMessage `json:"response"`
	Message   json.RawMessage `json:"message"`
}

func emit(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func main() {
	br := bufio.NewReaderSize(os.Stdin, 64*1024)
	scenario := os.Getenv("OWL_FAKE_CLAUDE_SCENARIO")
	var currentModel = "claude-sonnet-5"
	var permReplyCh = make(chan inMsg, 4)

	lines := make(chan string)
	go func() {
		for {
			l, err := br.ReadString('\n')
			if strings.TrimSpace(l) != "" {
				lines <- strings.TrimSpace(l)
			}
			if err != nil {
				close(lines)
				return
			}
		}
	}()

	for l := range lines {
		var msg inMsg
		if json.Unmarshal([]byte(l), &msg) != nil {
			continue
		}
		switch msg.Type {
		case "control_response":
			permReplyCh <- msg

		case "control_request":
			var req struct {
				Subtype           string `json:"subtype"`
				Mode              string `json:"mode"`
				Model             string `json:"model"`
				MaxThinkingTokens int    `json:"max_thinking_tokens"`
			}
			_ = json.Unmarshal(msg.Request, &req)
			switch req.Subtype {
			case "initialize":
				emit(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": msg.RequestID,
						"response": map[string]any{
							"claude_code_version":     "2.1.327",
							"current_permission_mode": "default",
							"commands": []map[string]any{
								{"name": "plan", "description": "Plan carefully"},
								{"name": "compact", "description": "Compact context"},
							},
							"models": []map[string]any{
								{"value": "default", "resolvedModel": currentModel, "displayName": "Default", "supportedEffortLevels": []string{"low", "medium", "high", "xhigh"}},
								{"value": "sonnet", "resolvedModel": "claude-sonnet-5", "displayName": "Sonnet 5", "supportedEffortLevels": []string{"low", "medium", "high"}},
							},
						},
					},
				})
			case "set_permission_mode":
				emit(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": msg.RequestID,
						"response":   map[string]any{"mode": req.Mode},
					},
				})
			case "set_model":
				currentModel = req.Model
				emit(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": msg.RequestID,
						"response":   map[string]any{"model": req.Model},
					},
				})
			case "set_max_thinking_tokens":
				emit(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": msg.RequestID,
						"response":   map[string]any{"max_thinking_tokens": req.MaxThinkingTokens},
					},
				})
			case "interrupt":
				emit(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": msg.RequestID,
						"response":   map[string]any{"still_queued": []any{}},
					},
				})
			}

		case "user":
			emit(map[string]any{
				"type":           "system",
				"subtype":        "init",
				"session_id":     "claude-fake-sess-1",
				"model":          currentModel,
				"permissionMode": "default",
			})
			if scenario == "permission_and_plan" {
				go func() {
					emit(map[string]any{
						"type":       "control_request",
						"request_id": "perm_1",
						"request": map[string]any{
							"subtype":   "can_use_tool",
							"tool_name": "Bash",
							"input":     map[string]any{"command": "echo hi"},
						},
					})
					<-permReplyCh
					emit(map[string]any{
						"type":       "control_request",
						"request_id": "plan_1",
						"request": map[string]any{
							"subtype":   "can_use_tool",
							"tool_name": "ExitPlanMode",
							"input":     map[string]any{"plan": "1. Edit file\n2. Test"},
						},
					})
					<-permReplyCh
					emit(map[string]any{
						"type": "assistant",
						"message": map[string]any{
							"role": "assistant",
							"content": []map[string]any{
								{
									"type": "tool_use",
									"id":   "t_edit",
									"name": "Edit",
									"input": map[string]any{
										"file_path":  "app.go",
										"old_string": "a()",
										"new_string": "b()",
									},
								},
							},
						},
					})
					emit(map[string]any{
						"type": "stream_event",
						"event": map[string]any{
							"type":  "content_block_delta",
							"delta": map[string]any{"type": "text_delta", "text": "ALL_APPROVED"},
						},
					})
					emit(map[string]any{
						"type":        "result",
						"subtype":     "success",
						"is_error":    false,
						"stop_reason": "end_turn",
						"session_id":  "claude-fake-sess-1",
						"usage":       map[string]any{"input_tokens": 50, "output_tokens": 12},
					})
				}()
				continue
			}

			emit(map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":  "content_block_delta",
					"delta": map[string]any{"type": "thinking_delta", "thinking": "thinking..."},
				},
			})
			emit(map[string]any{
				"type": "stream_event",
				"event": map[string]any{
					"type":  "content_block_delta",
					"delta": map[string]any{"type": "text_delta", "text": "HELLO_CLAUDE"},
				},
			})
			emit(map[string]any{
				"type":        "result",
				"subtype":     "success",
				"is_error":    false,
				"stop_reason": "end_turn",
				"session_id":  "claude-fake-sess-1",
				"usage":       map[string]any{"input_tokens": 25, "output_tokens": 8},
			})
		}
	}
}
