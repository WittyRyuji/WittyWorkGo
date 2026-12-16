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
	"io"
	"os"
	"path/filepath"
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
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp_sess_42",
					"update": map[string]any{
						"sessionUpdate": "usage_update",
						"used":          23432,
						"size":          800000,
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
	var gotUsage *provider.Usage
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
			case provider.DataUsage:
				if d.Usage != nil {
					cp := *d.Usage
					gotUsage = &cp
				}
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
	if gotUsage == nil || gotUsage.ContextUsed != 23432 || gotUsage.ContextWindow != 800000 || gotUsage.OutputTokens <= 0 || gotUsage.InputTokens+gotUsage.OutputTokens != 23432 {
		t.Fatalf("expected Factory-style usage_update telemetry, got %+v", gotUsage)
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

// TestACPThinkingContentRouting verifies thinking content blocks and thought_chunk updates route to reasoning deltas.
// TestACPThinkingContentRouting 验证 thinking 内容块与 thought_chunk 通知均路由为推理流而非可见正文。
func TestACPThinkingContentRouting(t *testing.T) {
	var reasonBuf, textBuf strings.Builder
	em := provider.NewEmitter("acp:test", func(d provider.ModelData) error {
		switch d.Kind {
		case provider.DataReasonDelta:
			reasonBuf.WriteString(d.Text)
		case provider.DataTextDelta:
			textBuf.WriteString(d.Text)
		}
		return nil
	})
	var m acpTurnMetrics
	rawFrames := []string{
		`{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"thinking","text":"step-1;"}}}`,
		`{"update":{"sessionUpdate":"thought_chunk","content":{"type":"text","text":"step-2;"}}}`,
		`{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"final answer"}}}`,
	}
	for _, raw := range rawFrames {
		var upd acpSessionUpdateParams
		if err := json.Unmarshal([]byte(raw), &upd); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if err := applyACPUpdate(em, upd, &m); err != nil {
			t.Fatalf("applyACPUpdate failed: %v", err)
		}
	}
	if reasonBuf.String() != "step-1;step-2;" {
		t.Fatalf("reasonBuf = %q, want %q", reasonBuf.String(), "step-1;step-2;")
	}
	if textBuf.String() != "final answer" {
		t.Fatalf("textBuf = %q, want %q", textBuf.String(), "final answer")
	}
}

// TestACPSeedCachePathPreservationAndUsageMeta verifies disk-cache seeding, SetProfilePath no-op preservation, ProbeModels error fallback, and usage_meta decoding.
// TestACPSeedCachePathPreservationAndUsageMeta 验证磁盘模型缓存预热、同路径不清空缓存、探测失败保留真实缓存及 _meta 用量解析。
func TestACPSeedCachePathPreservationAndUsageMeta(t *testing.T) {
	dummyBin := filepath.Join(t.TempDir(), "dummy-droid.exe")
	if err := os.WriteFile(dummyBin, []byte("not-a-valid-pe"), 0o755); err != nil {
		t.Fatalf("write dummy bin: %v", err)
	}
	p := PresetFactory()
	p.ExplicitPath = dummyBin
	h := New(Config{Profiles: []Profile{p}})

	// 1. Before seeding, DiscoveredProfileModels returns nil while CachedProfileModels returns bare placeholder.
	if got := h.DiscoveredProfileModels("factory"); len(got) != 0 {
		t.Fatalf("expected nil discovered models before seed, got %+v", got)
	}
	if ph := h.CachedProfileModels("factory"); len(ph) != 1 || ph[0].ID != "acp:factory" {
		t.Fatalf("expected bare placeholder acp:factory, got %+v", ph)
	}

	// 2. SeedCachedModels ignores bare placeholders and accepts real models.
	h.SeedCachedModels("factory", []provider.ModelInfo{{ID: "acp:factory", DisplayName: "Factory CLI"}})
	if got := h.DiscoveredProfileModels("factory"); len(got) != 0 {
		t.Fatalf("placeholder seed must be ignored, got %+v", got)
	}
	seeded := []provider.ModelInfo{
		{ID: "acp:factory:claude-sonnet-4-6", NativeID: "claude-sonnet-4-6", DisplayName: "Claude Sonnet 4.6", ProviderID: "acp:factory", Kind: provider.BackendACP},
		{ID: "acp:factory:gpt-5.4", NativeID: "gpt-5.4", DisplayName: "GPT-5.4", ProviderID: "acp:factory", Kind: provider.BackendACP},
	}
	h.SeedCachedModels("factory", seeded)
	got := h.DiscoveredProfileModels("factory")
	if len(got) != 2 || got[0].ID != "acp:factory:claude-sonnet-4-6" {
		t.Fatalf("DiscoveredProfileModels after seed = %+v", got)
	}

	// 3. SetProfilePath with identical path must preserve seeded models; changed path must invalidate.
	if !h.SetProfilePath("factory", p.ExplicitPath) {
		t.Fatalf("SetProfilePath same path returned false")
	}
	if len(h.DiscoveredProfileModels("factory")) != 2 {
		t.Fatalf("SetProfilePath no-op unexpectedly cleared cached models")
	}

	// 4. ProbeModels failure against nonexistent executable must preserve seeded real models rather than clobbering with placeholder.
	probed, err := h.ProbeModels(context.Background(), "factory", true)
	if err == nil {
		// If binary does not exist, ProbeModels returns err or preserves existing models.
		if len(probed) != 2 {
			t.Fatalf("ProbeModels fallback = %+v, want 2 preserved models", probed)
		}
	}
	if len(h.DiscoveredProfileModels("factory")) != 2 {
		t.Fatalf("failed ProbeModels wiped seeded models")
	}

	// Changing explicit path invalidates cached models cleanly.
	if !h.SetProfilePath("factory", filepath.Join(t.TempDir(), "other-bin")) {
		t.Fatalf("SetProfilePath changed path returned false")
	}
	if len(h.DiscoveredProfileModels("factory")) != 0 {
		t.Fatalf("expected changed SetProfilePath to invalidate cached models")
	}

	// 5. parseACPUsageMeta & finalizeACPUsage cover explicit usage, vendor _meta, and rune-based fallback.
	cw := 120
	explicit := &acpUsageFields{InputTokens: 500, OutputTokens: 80, CachedReadTokens: 200, CacheWriteTokens: &cw, ReasoningTokens: 30}
	if u := parseACPUsageMeta(explicit, nil); u == nil || u.InputTokens != 500 || u.OutputTokens != 80 || u.CachedTokens != 200 || u.CacheWriteTokens == nil || *u.CacheWriteTokens != 120 {
		t.Fatalf("parseACPUsageMeta explicit = %+v", u)
	}
	rawMeta := json.RawMessage(`{"factory/inputTokens":1200,"factory/outputTokens":300,"cachedReadTokens":400,"cacheWriteTokens":50}`)
	if u := parseACPUsageMeta(nil, rawMeta); u == nil || u.InputTokens != 1200 || u.OutputTokens != 300 || u.CachedTokens != 400 || u.CacheWriteTokens == nil || *u.CacheWriteTokens != 50 {
		t.Fatalf("parseACPUsageMeta vendor _meta = %+v", u)
	}
	m := &acpTurnMetrics{textChars: 30, reasonChars: 15, contextUsed: 2000, contextWindow: 200000}
	if u, ok := finalizeACPUsage(m, explicit, nil); !ok || u.ContextUsed != 2000 || u.ContextWindow != 200000 || u.OutputTokens != 80 {
		t.Fatalf("finalizeACPUsage explicit = (%+v, %v)", u, ok)
	}
	m2 := &acpTurnMetrics{textChars: 24, contextUsed: 0, contextWindow: 128000}
	if u, ok := finalizeACPUsage(m2, nil, nil); !ok || u.OutputTokens != estimateACPTokens(24) {
		t.Fatalf("finalizeACPUsage rune fallback = (%+v, %v)", u, ok)
	}
}

// TestAGYEffortVariantFoldingAndWireDispatch verifies Antigravity ACP effort-split models fold cleanly into canonical base models
// while preserving non-effort variants (e.g. Orchestrator Neon/Carbon/Argon) and dispatching exact wire modelIds on session/set_model.
// TestAGYEffortVariantFoldingAndWireDispatch 验证 AGY ACP 思考等级拆分的模型能准确归并为单一模型并带完整思考等级，发送时反解为真实底层 modelId。
func TestAGYEffortVariantFoldingAndWireDispatch(t *testing.T) {
	rawAGY := []acpAvailableModel{
		{ModelID: "gemini-4-neon-high", Name: "Gemini 4 Neon (High)"},
		{ModelID: "gemini-4-neon-xhigh", Name: "Gemini 4 Neon (XHigh)"},
		{ModelID: "gemini-4-neon-medium", Name: "Gemini 4 Neon (Medium)"},
		{ModelID: "gemini-4-neon-low", Name: "Gemini 4 Neon (Low)"},
		{ModelID: "gemini-4-carbon-medium", Name: "Gemini 4 Carbon (Medium)"},
		{ModelID: "gemini-4-carbon-high", Name: "Gemini 4 Carbon (High)"},
		{ModelID: "gemini-4-carbon-low", Name: "Gemini 4 Carbon (Low)"},
		{ModelID: "gemini-4-hydrogen-high", Name: "Gemini 4 Hydrogen (High)"},
		{ModelID: "gemini-4-hydrogen-xhigh", Name: "Gemini 4 Hydrogen (XHigh)"},
		{ModelID: "gemini-4-hydrogen-medium", Name: "Gemini 4 Hydrogen (Medium)"},
		{ModelID: "gemini-4-hydrogen-low", Name: "Gemini 4 Hydrogen (Low)"},
		{ModelID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)"},
		{ModelID: "gemini-pro-orchestrator", Name: "Orchestrator (Carbon)"},
		{ModelID: "gemini-pro-orchestrator-argon", Name: "Orchestrator (Argon)"},
		{ModelID: "claude-opus-5-5-low", Name: "Claude Opus 5.5 (Low)"},
		{ModelID: "claude-opus-5-5-medium", Name: "Claude Opus 5.5 (Medium)"},
		{ModelID: "claude-opus-5-5-high", Name: "Claude Opus 5.5 (High)"},
		{ModelID: "claude-sonnet-5-5-low", Name: "Claude Sonnet 5.5 (Low)"},
		{ModelID: "claude-sonnet-5-5-medium", Name: "Claude Sonnet 5.5 (Medium)"},
		{ModelID: "claude-sonnet-5-5-high", Name: "Claude Sonnet 5.5 (High)"},
	}

	prof := PresetAntigravity()
	folded, variants := buildFoldedACPModels(prof, rawAGY)
	if len(folded) != 8 {
		t.Fatalf("folded AGY count = %d, want 8: %+v", len(folded), folded)
	}

	byID := make(map[string]provider.ModelInfo, len(folded))
	for _, m := range folded {
		byID[m.ID] = m
	}

	neon, ok := byID["acp:antigravity:gemini-4-neon"]
	if !ok || neon.DisplayName != "Gemini 4 Neon" || neon.Caps.DefaultEffort != provider.EffortMedium {
		t.Fatalf("folded neon = (%+v, %v)", neon, ok)
	}
	wantNeonEffs := []provider.Effort{provider.EffortLow, provider.EffortMedium, provider.EffortHigh, provider.EffortXHigh}
	if len(neon.Caps.Efforts) != len(wantNeonEffs) {
		t.Fatalf("neon efforts = %v, want %v", neon.Caps.Efforts, wantNeonEffs)
	}
	for i, w := range wantNeonEffs {
		if neon.Caps.Efforts[i] != w {
			t.Fatalf("neon efforts[%d] = %q, want %q", i, neon.Caps.Efforts[i], w)
		}
	}

	carbon, ok := byID["acp:antigravity:gemini-4-carbon"]
	if !ok || carbon.DisplayName != "Gemini 4 Carbon" || len(carbon.Caps.Efforts) != 3 {
		t.Fatalf("folded carbon = (%+v, %v)", carbon, ok)
	}

	// Non-effort parenthetical variants must stay independent and untouched.
	for _, id := range []string{
		"acp:antigravity:gemini-pro-orchestrator-neon",
		"acp:antigravity:gemini-pro-orchestrator",
		"acp:antigravity:gemini-pro-orchestrator-argon",
	} {
		if _, exists := byID[id]; !exists {
			t.Fatalf("expected non-effort variant %q preserved untouched", id)
		}
	}

	// Wire model resolution: exact match, nearest-effort clamping, legacy suffixed override, and passthrough.
	h := New(Config{Profiles: []Profile{prof}})
	h.setEffortVariants(prof.ID, variants)
	if got := h.resolveWireModel(prof.ID, "gemini-4-neon", provider.EffortXHigh, nil); got != "gemini-4-neon-xhigh" {
		t.Fatalf("resolveWireModel neon xhigh = %q, want gemini-4-neon-xhigh", got)
	}
	if got := h.resolveWireModel(prof.ID, "gemini-4-carbon", provider.EffortXHigh, nil); got != "gemini-4-carbon-high" {
		t.Fatalf("resolveWireModel carbon xhigh clamp = %q, want gemini-4-carbon-high", got)
	}
	if got := h.resolveWireModel(prof.ID, "gemini-pro-orchestrator-neon", provider.EffortHigh, nil); got != "gemini-pro-orchestrator-neon" {
		t.Fatalf("resolveWireModel orchestrator passthrough = %q", got)
	}
	if got := h.resolveWireModel(prof.ID, "gemini-4-neon-high", provider.EffortLow, nil); got != "gemini-4-neon-low" {
		t.Fatalf("resolveWireModel legacy suffixed effort override = %q, want gemini-4-neon-low", got)
	}

	// End-to-end cold-start runACPTurn: even with empty pre-cached variants, session/new live models resolve session/set_model cleanly.
	coldHost := New(Config{Profiles: []Profile{prof}})
	clientToServerR, clientToServerW := io.Pipe()
	serverToClientR, serverToClientW := io.Pipe()

	var setModelReceived string
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer func() { _ = serverToClientW.Close() }()
		dec := json.NewDecoder(clientToServerR)
		enc := json.NewEncoder(serverToClientW)
		for {
			var req struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      any             `json:"id"`
				Method  string          `json:"method"`
				Params  json.RawMessage `json:"params"`
			}
			if err := dec.Decode(&req); err != nil {
				return
			}
			switch req.Method {
			case "initialize":
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"sessionId": "agy-sess-1",
						"models": map[string]any{
							"currentModelId":  "gemini-4-neon-medium",
							"availableModels": rawAGY,
						},
					},
				})
			case "session/set_model":
				var p acpSessionSetModelParams
				_ = json.Unmarshal(req.Params, &p)
				setModelReceived = p.ModelID
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
			case "session/prompt":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "agy-sess-1",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "ok"},
						},
					},
				})
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}()

	err := runACPTurn(
		context.Background(),
		coldHost,
		prof,
		"gemini-4-neon",
		serverToClientR,
		clientToServerW,
		provider.Request{
			ModelID:  "acp:antigravity:gemini-4-neon",
			Effort:   provider.EffortXHigh,
			Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "ping"}}}},
		},
		func(provider.ModelData) error { return nil },
		nil,
	)
	_ = clientToServerW.Close()
	<-serverDone
	if err != nil {
		t.Fatalf("runACPTurn folded AGY: %v", err)
	}
	if setModelReceived != "gemini-4-neon-xhigh" {
		t.Fatalf("session/set_model modelId = %q, want gemini-4-neon-xhigh", setModelReceived)
	}

	// Cold-start SeedCachedModels folds disk-cached legacy unfolded entries immediately.
	seedHost := New(Config{Profiles: []Profile{prof}})
	rawSeed := make([]provider.ModelInfo, 0, len(rawAGY))
	for _, rm := range rawAGY {
		rawSeed = append(rawSeed, provider.ModelInfo{
			ID:          "acp:antigravity:" + rm.ModelID,
			NativeID:    rm.ModelID,
			DisplayName: rm.Name,
			ProviderID:  "acp:antigravity",
			Kind:        provider.BackendACP,
		})
	}
	seeded := seedHost.SeedCachedModels(prof.ID, rawSeed)
	if len(seeded) != 8 {
		t.Fatalf("SeedCachedModels folded count = %d, want 8", len(seeded))
	}
	if got := seedHost.resolveWireModel(prof.ID, "claude-opus-5-5", provider.EffortHigh, nil); got != "claude-opus-5-5-high" {
		t.Fatalf("SeedCachedModels wire resolve claude-opus-5-5 high = %q, want claude-opus-5-5-high", got)
	}
}

//endregion -----------------------------------------------------------------
