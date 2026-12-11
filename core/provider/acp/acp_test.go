/*
    WITTYCODE APPLICATION

	Consolidated unit tests for the stateless core/provider/acp translator

    File    : core/provider/acp/acp_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 16:15
	Note	: Spawns a real fake ACP subprocess via Go test self-reexec to verify stdio JSON-RPC, streaming, and permission callbacks.
*/

package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"wittycode/core/provider"
)

// region Fake ACP Subprocess Helper ----------------------------------------

// fakeRPCMsg decodes incoming JSON-RPC messages inside the test fake ACP helper process.
// fakeRPCMsg 在测试用模拟 ACP 子进程中解码来自 Host 的 JSON-RPC 请求。
type fakeRPCMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
}

// TestHelperFakeACPProcess acts as a real stdio ACP CLI agent when GO_WANT_FAKE_ACP=1 is set.
// TestHelperFakeACPProcess 在设置 GO_WANT_FAKE_ACP=1 时充当真实 stdio ACP 子进程响应测试。
func TestHelperFakeACPProcess(t *testing.T) {
	if os.Getenv("GO_WANT_FAKE_ACP") != "1" {
		return
	}

	scanner := bufio.NewScanner(os.Stdin)
	writeLine := func(v any) {
		raw, _ := json.Marshal(v)
		_, _ = fmt.Fprintln(os.Stdout, string(raw))
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg fakeRPCMsg
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}

		switch msg.Method {
		case "initialize":
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": map[string]any{"loadSession": true},
				},
			})

		case "session/new":
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"sessionId": "acp_sess_42",
					"models": map[string]any{
						"currentModelId": "gemini-4-neon",
						"availableModels": []map[string]any{
							{"modelId": "gemini-4-neon", "name": "Gemini 4 Neon"},
							{"modelId": "claude-opus-4-6", "name": "Claude Opus 4.6"},
						},
					},
				},
			})

		case "session/set_model":
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{},
			})

		case "session/prompt":
			// 1. Emit reasoning chunk and initial tool call progress.
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp_sess_42",
					"update": map[string]any{
						"sessionUpdate": "agent_thought_chunk",
						"content":       map[string]any{"type": "text", "text": "checking repo"},
					},
				},
			})
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp_sess_42",
					"update": map[string]any{
						"sessionUpdate": "tool_call",
						"toolCallId":    "tc_bash_1",
						"title":         "Run go test",
						"kind":          "execute",
						"status":        "pending",
					},
				},
			})

			// 2. Send reverse session/request_permission and wait for Host's reply.
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      9001,
				"method":  "session/request_permission",
				"params": map[string]any{
					"sessionId": "acp_sess_42",
					"toolCall": map[string]any{
						"toolCallId": "tc_bash_1",
						"title":      "Run go test",
						"kind":       "execute",
					},
					"options": []map[string]any{
						{"optionId": "opt_allow", "name": "Allow once", "kind": "allow_once"},
						{"optionId": "opt_deny", "name": "Reject", "kind": "reject_once"},
					},
				},
			})

			// Read reverse response from Host.
			outcomeText := "cancelled"
			if scanner.Scan() {
				var reply fakeRPCMsg
				if json.Unmarshal(scanner.Bytes(), &reply) == nil {
					var parsed struct {
						Outcome struct {
							Outcome  string `json:"outcome"`
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					}
					if json.Unmarshal(reply.Result, &parsed) == nil {
						outcomeText = parsed.Outcome.Outcome + ":" + parsed.Outcome.OptionID
					}
				}
			}

			// 3. Emit completed tool progress and assistant message carrying outcome.
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp_sess_42",
					"update": map[string]any{
						"sessionUpdate": "tool_call_update",
						"toolCallId":    "tc_bash_1",
						"title":         "Run go test",
						"kind":          "execute",
						"status":        "completed",
						"rawOutput":     map[string]any{"ok": true},
					},
				},
			})
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp_sess_42",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "perm=" + outcomeText},
					},
				},
			})

			// 4. Finish session/prompt turn.
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		}
	}
	os.Exit(0)
}

//endregion -----------------------------------------------------------------
// region ACP Host & Protocol Tests -----------------------------------------

// TestPresetsAndStatelessACPRoundTrip verifies built-in presets, streaming ModelData translation, and upward permission callbacks.
// TestPresetsAndStatelessACPRoundTrip 验证内置预设、ACP 流式事件翻译以及反向权限审批向 core/session 委托的完整往返。
func TestPresetsAndStatelessACPRoundTrip(t *testing.T) {
	// Verify default presets include Antigravity, Devin, and Factory (strictly standard ACP).
	presets := DefaultProfiles()
	if len(presets) != 3 || presets[0].ID != "antigravity" || presets[0].Binary != "agy" ||
		presets[1].ID != "devin" || presets[2].ID != "factory" {
		t.Fatalf("unexpected DefaultProfiles: %+v", presets)
	}

	fakeProfile := Profile{
		ID:           "fakeacp",
		Name:         "Fake ACP Agent",
		ExplicitPath: os.Args[0],
		Args:         []string{"-test.run=^TestHelperFakeACPProcess$"},
		Env:          []string{"GO_WANT_FAKE_ACP=1"},
	}

	host := New(Config{Profiles: []Profile{fakeProfile}})

	models, err := host.Models(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "acp:fakeacp" {
		t.Fatalf("Models() = %+v, err = %v", models, err)
	}

	// 1. Run turn with explicit approval callback.
	var sawInteract bool
	var gotReason, gotText string
	var progressStatuses []string
	err = host.RunAgent(
		context.Background(),
		provider.Request{
			ModelID:  "acp:fakeacp",
			Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "run tests"}}}},
		},
		func(d provider.ModelData) error {
			switch d.Kind {
			case provider.DataReasonDone:
				gotReason = d.Text
			case provider.DataTextDone:
				gotText = d.Text
			case provider.DataToolProgress:
				if d.ToolProgress != nil {
					progressStatuses = append(progressStatuses, d.ToolProgress.Status)
				}
			}
			return nil
		},
		func(_ context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
			sawInteract = ir.Kind == provider.InteractionPermission && ir.CallID == "tc_bash_1" && len(ir.Options) == 2
			return provider.InteractionDecision{Action: provider.ActionApprove}, nil
		},
	)
	if err != nil {
		t.Fatalf("RunAgent (approve) error = %v", err)
	}
	if !sawInteract {
		t.Fatalf("expected onInteract callback to receive permission request")
	}
	if gotReason != "checking repo" || gotText != "perm=selected:opt_allow" {
		t.Fatalf("unexpected decoded ACP turn: reason=%q text=%q", gotReason, gotText)
	}
	if len(progressStatuses) != 2 || progressStatuses[0] != "pending" || progressStatuses[1] != "completed" {
		t.Fatalf("unexpected tool progress statuses: %v", progressStatuses)
	}

	// 2. Verify nil onInteract safely cancels permission requests instead of auto-approving.
	var deniedText string
	err = host.RunAgent(
		context.Background(),
		provider.Request{
			ModelID:  "acp:fakeacp",
			Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "run tests"}}}},
		},
		func(d provider.ModelData) error {
			if d.Kind == provider.DataTextDone {
				deniedText = d.Text
			}
			return nil
		},
		nil,
	)
	if err != nil {
		t.Fatalf("RunAgent (nil onInteract) error = %v", err)
	}
	if deniedText != "perm=cancelled:" {
		t.Fatalf("nil onInteract text = %q, want perm=cancelled:", deniedText)
	}

	// 3. Unknown profile returns ErrNotFound.
	err = host.RunAgent(context.Background(), provider.Request{ModelID: "acp:missing"}, func(provider.ModelData) error { return nil }, nil)
	if !provider.IsKind(err, provider.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown profile, got %v", err)
	}

	// 4. ProfileStatus, SetProfilePath, and ProbeModels discover advertised session/new models.
	found, binPath, explicitPath, err := host.ProfileStatus("fakeacp")
	if err != nil || !found || binPath == "" || explicitPath != os.Args[0] {
		t.Fatalf("ProfileStatus(fakeacp) = (%v, %q, %q, %v)", found, binPath, explicitPath, err)
	}

	probed, err := host.ProbeModels(context.Background(), "fakeacp", true)
	if err != nil || len(probed) != 2 {
		t.Fatalf("ProbeModels(fakeacp) = (%+v, %v), want 2 models", probed, err)
	}
	if probed[0].ID != "acp:fakeacp:gemini-4-neon" || probed[0].Caps.ContextWindow != 1048576 {
		t.Fatalf("unexpected probed[0]: %+v", probed[0])
	}
	if cached := host.CachedProfileModels("fakeacp"); len(cached) != 2 {
		t.Fatalf("CachedProfileModels = %d, want 2", len(cached))
	}
	if !host.SetProfilePath("fakeacp", "/definitely/missing/agy") {
		t.Fatalf("SetProfilePath returned false")
	}
	if found2, _, _, _ := host.ProfileStatus("fakeacp"); found2 {
		t.Fatalf("expected ProfileStatus=false after setting missing explicit path")
	}
}

//endregion -----------------------------------------------------------------
