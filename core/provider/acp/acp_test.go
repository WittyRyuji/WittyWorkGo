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

// TestDevinConfigOptionsProbeAndTurn verifies Devin ACP configOptions model discovery, fusion-* filtering,
// per-model thought_level probing, scratch session/delete cleanup, and runtime session/set_config_option dispatch.
// TestDevinConfigOptionsProbeAndTurn 验证 Devin ACP 的 configOptions 模型探测、fusion-* 过滤、按模型探测 thought_level、
// 临时会话删除清理，以及运行期通过 session/set_config_option 切换模型和思考档位。
func TestDevinConfigOptionsProbeAndTurn(t *testing.T) {
	prof := PresetDevin()
	host := New(Config{Profiles: []Profile{prof}})

	// Helper to build a fake Devin ACP server over io.Pipe.
	startFakeDevin := func(t *testing.T) (
		toServerW *io.PipeWriter,
		fromServerR *io.PipeReader,
		done <-chan struct{},
		getState func() (sawElicitation bool, probeCWD string, setConfigs []acpSessionSetConfigOptionParams, setModelCalled bool, deletedSession string),
	) {
		t.Helper()
		c2sR, c2sW := io.Pipe()
		s2cR, s2cW := io.Pipe()
		doneCh := make(chan struct{})

		var sawElicit bool
		var gotCWD string
		var setCalls []acpSessionSetConfigOptionParams
		var sawSetModel bool
		var delSess string

		modelChoices := []map[string]any{
			{
				"value": "claude-opus-4-6",
				"name":  "Claude Opus 4.6 Medium",
				"_meta": map[string]any{"cognition.ai/supportsImages": true},
			},
			{
				"value": "mock-text-only",
				"name":  "Mock Text-Only",
				"_meta": map[string]any{"cognition.ai/supportsImages": false},
			},
			{
				"value": "fast-plain",
				"name":  "Fast Plain",
			},
			{
				"value": "fusion-claude-opus-4-6-swe-1-5",
				"name":  "Fusion Opus + SWE",
			},
		}
		buildConfigOpts := func(modelVal, thoughtVal string) []map[string]any {
			opts := []map[string]any{
				{
					"id":           "model",
					"category":     "model",
					"currentValue": modelVal,
					"options":      modelChoices,
				},
			}
			switch modelVal {
			case "claude-opus-4-6":
				if thoughtVal == "" {
					thoughtVal = "medium"
				}
				opts = append(opts, map[string]any{
					"id":           "thought_level",
					"category":     "thought_level",
					"currentValue": thoughtVal,
					"options": []map[string]any{
						{"value": "none", "name": "None"},
						{"value": "low", "name": "Low"},
						{"value": "medium", "name": "Medium"},
						{"value": "high", "name": "High"},
						{"value": "max", "name": "Max"},
					},
				})
			case "mock-text-only":
				if thoughtVal == "" {
					thoughtVal = "medium"
				}
				opts = append(opts, map[string]any{
					"id":           "thought_level",
					"category":     "thought_level",
					"currentValue": thoughtVal,
					"options": []map[string]any{
						{"value": "low", "name": "Low"},
						{"value": "medium", "name": "Medium"},
						{"value": "high", "name": "High"},
					},
				})
			}
			return opts
		}

		go func() {
			defer close(doneCh)
			defer func() { _ = s2cW.Close() }()
			dec := json.NewDecoder(c2sR)
			enc := json.NewEncoder(s2cW)
			curModel := "claude-opus-4-6"
			curThought := "medium"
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
					var p acpInitializeParams
					if json.Unmarshal(req.Params, &p) == nil && p.ClientCapabilities != nil && p.ClientCapabilities.Elicitation != nil {
						sawElicit = true
					}
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					var p acpSessionNewParams
					_ = json.Unmarshal(req.Params, &p)
					gotCWD = p.CWD
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result": map[string]any{
							"sessionId":     "devin-sess-1",
							"configOptions": buildConfigOpts(curModel, curThought),
						},
					})
				case "session/set_config_option":
					var p acpSessionSetConfigOptionParams
					_ = json.Unmarshal(req.Params, &p)
					setCalls = append(setCalls, p)
					switch p.ConfigID {
					case "model":
						curModel = p.Value
						curThought = "medium"
					case "thought_level":
						curThought = p.Value
					}
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result": map[string]any{
							"configOptions": buildConfigOpts(curModel, curThought),
						},
					})
				case "session/set_model":
					sawSetModel = true
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
				case "session/delete":
					var p acpSessionDeleteParams
					_ = json.Unmarshal(req.Params, &p)
					delSess = p.SessionID
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
				case "session/prompt":
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "devin-sess-1",
							"update": map[string]any{
								"sessionUpdate": "agent_message_chunk",
								"content":       map[string]any{"type": "text", "text": curModel + "@" + curThought},
							},
						},
					})
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
					return
				}
			}
		}()

		return c2sW, s2cR, doneCh, func() (bool, string, []acpSessionSetConfigOptionParams, bool, string) {
			return sawElicit, gotCWD, setCalls, sawSetModel, delSess
		}
	}

	// 1. Verify probeACPModels against Devin configOptions + CLI metadata enrichment.
	c2sW, s2cR, doneCh, getState := startFakeDevin(t)
	cliMeta := map[string]devinCLIMeta{
		"claude-opus-4-6": {ContextWindow: 1000000, MaxOutput: 128000, FamilyLabel: "Claude Opus 4.6"},
		"mock-text-only":  {ContextWindow: 400000, MaxOutput: 65536, FamilyLabel: "Mock Text-Only"},
	}
	probed, err := probeACPModels(context.Background(), host, prof, s2cR, c2sW, func() map[string]devinCLIMeta {
		return cliMeta
	})
	_ = c2sW.Close()
	<-doneCh
	if err != nil {
		t.Fatalf("probeACPModels(devin) error = %v", err)
	}
	sawElicit, probeCWD, _, _, delSess := getState()
	if !sawElicit {
		t.Fatalf("expected initialize clientCapabilities.elicitation.form to be sent")
	}
	if !strings.HasSuffix(filepath.ToSlash(probeCWD), "wittycode-devin-probe") {
		t.Fatalf("expected isolated scratch CWD for devin probe, got %q", probeCWD)
	}
	if delSess != "devin-sess-1" {
		t.Fatalf("expected session/delete on devin-sess-1, got %q", delSess)
	}
	if len(probed) != 3 {
		t.Fatalf("probed devin models = %d (fusion-* must be filtered), got %+v", len(probed), probed)
	}
	byID := make(map[string]provider.ModelInfo, len(probed))
	for _, m := range probed {
		byID[m.NativeID] = m
	}

	opus := byID["claude-opus-4-6"]
	if opus.DisplayName != "Claude Opus 4.6" || opus.Caps.ContextWindow != 1000000 || opus.Caps.MaxOutput != 128000 || !opus.Caps.Images {
		t.Fatalf("unexpected opus model info: %+v", opus)
	}
	if opus.Caps.DefaultEffort != provider.EffortMedium || len(opus.Caps.Efforts) != 5 || opus.Caps.Efforts[0] != provider.EffortOff || opus.Caps.Efforts[4] != provider.EffortMax {
		t.Fatalf("unexpected opus efforts: %+v (default=%q)", opus.Caps.Efforts, opus.Caps.DefaultEffort)
	}

	textOnly := byID["mock-text-only"]
	if textOnly.Caps.Images {
		t.Fatalf("expected mock-text-only supportsImages=false to be preserved")
	}
	if textOnly.Caps.ContextWindow != 400000 || len(textOnly.Caps.Efforts) != 3 || textOnly.Caps.DefaultEffort != provider.EffortMedium {
		t.Fatalf("unexpected mock-text-only model info: %+v", textOnly)
	}

	plain := byID["fast-plain"]
	if len(plain.Caps.Efforts) != 0 || plain.Caps.DefaultEffort != provider.EffortDefault {
		t.Fatalf("expected model without thought_level to keep empty Efforts, got %+v", plain.Caps)
	}

	// Verify cold-start disk cache seeding preserves Devin's explicit Images=false and empty Efforts verbatim.
	seededHost := New(Config{Profiles: []Profile{prof}})
	seeded := seededHost.SeedCachedModels("devin", probed)
	if len(seeded) != 3 || seeded[1].Caps.Images || len(seeded[2].Caps.Efforts) != 0 {
		t.Fatalf("SeedCachedModels(devin) clobbered explicit capabilities: %+v", seeded)
	}

	// 2. Verify runACPTurn negotiates model + clamped thought_level via session/set_config_option (not session/set_model).
	c2sW2, s2cR2, doneCh2, getState2 := startFakeDevin(t)
	var outText string
	err = runACPTurn(
		context.Background(),
		host,
		prof,
		"mock-text-only",
		s2cR2,
		c2sW2,
		provider.Request{
			ModelID:  "acp:devin:mock-text-only",
			Effort:   provider.EffortXHigh, // Must clamp to high for mock-text-only.
			Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}}},
		},
		func(d provider.ModelData) error {
			if d.Kind == provider.DataTextDone {
				outText = d.Text
			}
			return nil
		},
		nil,
	)
	_ = c2sW2.Close()
	<-doneCh2
	if err != nil {
		t.Fatalf("runACPTurn(devin mock-text-only) error = %v", err)
	}
	_, _, setCalls2, sawSetModel2, _ := getState2()
	if sawSetModel2 {
		t.Fatalf("Devin configOptions session must not call session/set_model")
	}
	if len(setCalls2) != 2 || setCalls2[0].ConfigID != "model" || setCalls2[0].Value != "mock-text-only" ||
		setCalls2[1].ConfigID != "thought_level" || setCalls2[1].Value != "high" {
		t.Fatalf("unexpected set_config_option calls: %+v", setCalls2)
	}
	if outText != "mock-text-only@high" {
		t.Fatalf("runACPTurn(devin mock-text-only) text = %q, want mock-text-only@high", outText)
	}

	// 3. Verify EffortOff maps to Devin's wire value "none" even when model is already currentValue.
	c2sW3, s2cR3, doneCh3, getState3 := startFakeDevin(t)
	var outText3 string
	err = runACPTurn(
		context.Background(),
		host,
		prof,
		"claude-opus-4-6",
		s2cR3,
		c2sW3,
		provider.Request{
			ModelID:  "acp:devin:claude-opus-4-6",
			Effort:   provider.EffortOff,
			Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}}},
		},
		func(d provider.ModelData) error {
			if d.Kind == provider.DataTextDone {
				outText3 = d.Text
			}
			return nil
		},
		nil,
	)
	_ = c2sW3.Close()
	<-doneCh3
	if err != nil {
		t.Fatalf("runACPTurn(devin opus off) error = %v", err)
	}
	_, _, setCalls3, _, _ := getState3()
	if len(setCalls3) != 1 || setCalls3[0].ConfigID != "thought_level" || setCalls3[0].Value != "none" {
		t.Fatalf("expected single thought_level=none call, got %+v", setCalls3)
	}
	if outText3 != "claude-opus-4-6@none" {
		t.Fatalf("runACPTurn(devin opus off) text = %q, want claude-opus-4-6@none", outText3)
	}
}

// TestDevinCLIMetadataAndVersionHelpers verifies Devin CLI JSON parsing, slug fallback, display-name cleanup, and version gating.
// TestDevinCLIMetadataAndVersionHelpers 验证 Devin CLI 模型 JSON 解析、家族 slug 回退、显示名清洗与版本号比较逻辑。
func TestDevinCLIMetadataAndVersionHelpers(t *testing.T) {
	rawJSON := []byte(`{
		"families": [
			{
				"slug": "claude-opus-4-6",
				"family_label": "Claude Opus 4.6",
				"variants": [
					{"model_uid": "claude-opus-4-6-1m", "label": "Claude Opus 4.6 1M", "max_context_tokens": 1000000, "max_output_tokens": 128000, "cost_tier": "premium"},
					{"model_uid": "claude-opus-4-6", "label": "Claude Opus 4.6", "max_context_tokens": 200000, "max_output_tokens": 64000, "cost_tier": "high"}
				]
			},
			{
				"slug": "claude-opus",
				"family_label": "Claude Opus",
				"variants": [
					{"model_uid": "claude-opus-legacy", "label": "Claude Opus Legacy", "max_context_tokens": 128000, "max_output_tokens": 16384}
				]
			}
		]
	}`)

	meta := parseDevinModelsJSON(rawJSON)
	if got := lookupDevinCLIMeta("claude-opus-4-6-1m", meta); got.ContextWindow != 1000000 || got.MaxOutput != 128000 || got.FamilyLabel != "Claude Opus 4.6" {
		t.Fatalf("exact lookup claude-opus-4-6-1m = %+v", got)
	}
	// Unknown variant sharing family prefix falls back to the longest matching slug ("claude-opus-4-6", not "claude-opus").
	if got := lookupDevinCLIMeta("claude-opus-4-6-fast", meta); got.ContextWindow != 200000 || got.MaxOutput != 64000 || got.FamilyLabel != "Claude Opus 4.6" {
		t.Fatalf("longest slug fallback = %+v", got)
	}

	// cleanDevinDisplayName strips redundant trailing default effort but preserves genuine family labels.
	effs := []provider.Effort{provider.EffortLow, provider.EffortMedium, provider.EffortHigh}
	if got := cleanDevinDisplayName("claude-opus-4-6", "Claude Opus 4.6 Medium", effs, provider.EffortMedium, "Claude Opus 4.6"); got != "Claude Opus 4.6" {
		t.Fatalf("cleanDevinDisplayName strip = %q, want Claude Opus 4.6", got)
	}
	if got := cleanDevinDisplayName("special-high", "Special High", effs, provider.EffortHigh, "Special High"); got != "Special High" {
		t.Fatalf("cleanDevinDisplayName family preserve = %q, want Special High", got)
	}

	// devinVersionAtLeast parses calendar-style devin CLI version strings accurately.
	cases := []struct {
		raw  string
		want bool
	}{
		{"devin 3000.17.21", true},
		{"3000.13.4", true},
		{"devin 3000.13.3", false},
		{"devin 2999.99.99", false},
		{"unknown", false},
	}
	for _, tc := range cases {
		if got := devinVersionAtLeast(tc.raw, 3000, 13, 4); got != tc.want {
			t.Fatalf("devinVersionAtLeast(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	// extractACPPromptBlocks must emit raw base64 (never data:...;base64, prefix) and mimeType for ACP images.
	imgDataURL := "data:image/png;base64,iVBORw0KGgo="
	blocks := extractACPPromptBlocks(provider.Request{
		Messages: []provider.Message{{
			Role: provider.RoleUser,
			Parts: []provider.Part{
				{Kind: provider.PartText, Text: "inspect"},
				{Kind: provider.PartImage, Image: &provider.ImagePart{DataURL: imgDataURL}},
			},
		}},
	})
	if len(blocks) != 2 || blocks[1].Type != "image" || blocks[1].MimeType != "image/png" || blocks[1].Data != "iVBORw0KGgo=" {
		t.Fatalf("extractACPPromptBlocks image = %+v, want raw base64 iVBORw0KGgo=", blocks)
	}
}

// TestACPPromptHistoryAndRemoteSessionMapping verifies cross-model history injection on fresh session/new,
// zero duplication when resumed, and strict localSessionId -> remoteAcpSessionId isolation across switches.
// TestACPPromptHistoryAndRemoteSessionMapping 验证新会话跨模型历史注入、恢复会话防重复注入及本地/远端会话 ID 严格隔离映射。
func TestACPPromptHistoryAndRemoteSessionMapping(t *testing.T) {
	multiTurnReq := provider.Request{
		Instructions: "Be concise.",
		Messages: []provider.Message{
			{
				Role: provider.RoleUser,
				Parts: []provider.Part{
					{Kind: provider.PartText, Text: "Describe this GIF"},
					{Kind: provider.PartImage, Image: &provider.ImagePart{MimeType: "image/png", Data: []byte{1, 2, 3}}},
				},
			},
			{
				Role: provider.RoleAssistant,
				Parts: []provider.Part{
					{Kind: provider.PartText, Text: "It shows Taiga waving."},
				},
			},
			{
				Role: provider.RoleUser,
				Parts: []provider.Part{
					{Kind: provider.PartText, Text: "Can you see our previous chat?"},
				},
			},
		},
	}

	freshBlocks := buildACPPromptBlocks(multiTurnReq, true)
	if len(freshBlocks) != 4 {
		t.Fatalf("fresh session prompt blocks = %d, want 4 (history preamble + historical image header + historical image + current user)", len(freshBlocks))
	}
	if !strings.Contains(freshBlocks[0].Text, "Be concise.") ||
		!strings.Contains(freshBlocks[0].Text, "Describe this GIF") ||
		!strings.Contains(freshBlocks[0].Text, "1 image attachment(s)") ||
		!strings.Contains(freshBlocks[0].Text, "It shows Taiga waving.") {
		t.Fatalf("fresh history preamble missing prior context: %q", freshBlocks[0].Text)
	}
	if freshBlocks[2].Type != "image" || freshBlocks[2].MimeType != "image/png" || freshBlocks[2].Data == "" {
		t.Fatalf("fresh session must preserve recent historical image as real ACP image block, got %+v", freshBlocks[2])
	}
	if freshBlocks[3].Text != "Can you see our previous chat?" {
		t.Fatalf("fresh current prompt = %q", freshBlocks[3].Text)
	}

	resumedBlocks := buildACPPromptBlocks(multiTurnReq, false)
	if len(resumedBlocks) != 1 || resumedBlocks[0].Text != "Can you see our previous chat?" {
		t.Fatalf("resumed session must send only latest user turn without duplicate history, got %+v", resumedBlocks)
	}

	// Verify Host remote session binding matches only same profile + cwd + priorMsgCount and survives restart via RemoteSessionFile.
	cacheFile := filepath.Join(t.TempDir(), "acp_sessions.json")
	h := New(Config{RemoteSessionFile: cacheFile})
	if _, ok := h.lookupRemoteSession("local-sid-1", "antigravity", "/repo", 0); ok {
		t.Fatalf("empty host must not return a remote session")
	}
	h.saveRemoteSession("local-sid-1", "antigravity", "/repo", "remote-uuid-aaa", 2)
	if rid, ok := h.lookupRemoteSession("local-sid-1", "antigravity", "/repo", 2); !ok || rid != "remote-uuid-aaa" {
		t.Fatalf("same profile/cwd/count lookup = (%q, %v), want (remote-uuid-aaa, true)", rid, ok)
	}
	restarted := New(Config{RemoteSessionFile: cacheFile})
	if rid, ok := restarted.lookupRemoteSession("local-sid-1", "antigravity", "/repo", 2); !ok || rid != "remote-uuid-aaa" {
		t.Fatalf("restarted host must recover persisted remote ACP session binding, got (%q, %v)", rid, ok)
	}
	// Switching to another ACP profile or having an intervening non-ACP turn (priorMsgCount=4) MUST invalidate reuse.
	if _, ok := h.lookupRemoteSession("local-sid-1", "devin", "/repo", 2); ok {
		t.Fatalf("different ACP profile must not reuse antigravity remote session")
	}
	if _, ok := h.lookupRemoteSession("local-sid-1", "antigravity", "/repo", 4); ok {
		t.Fatalf("intervening turn (priorMsgCount mismatch) must invalidate stale remote session")
	}
	h.clearRemoteSession("local-sid-1")
	if _, ok := h.lookupRemoteSession("local-sid-1", "antigravity", "/repo", 2); ok {
		t.Fatalf("cleared session must not be returned")
	}

	// Verify matchPermissionOption resolves Allow/Deny cleanly even when an ACP server omits option.Kind.
	noKindReq := acpPermissionParams{
		Options: []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		}{
			{OptionID: "opt-allow", Name: "Allow"},
			{OptionID: "opt-deny", Name: "Deny"},
		},
	}
	if got := matchPermissionOption(noKindReq, provider.ActionApprove); got != "opt-allow" {
		t.Fatalf("matchPermissionOption(Approve, noKind) = %q, want opt-allow", got)
	}
	if got := matchPermissionOption(noKindReq, provider.ActionDeny); got != "opt-deny" {
		t.Fatalf("matchPermissionOption(Deny, noKind) = %q, want opt-deny", got)
	}
}

// TestACPUpdateDecodesToolContentArrayAndPlanEntries verifies tool_call_update with array-shaped content
// never fails JSON unmarshal (preventing stuck Running steps) and native ACP plan updates forward cleanly.
// TestACPUpdateDecodesToolContentArrayAndPlanEntries 验证含数组格式 content 的 tool_call_update 正常解码并回传输出，且原生 ACP plan 更新能正确转发给前端计划面板。
func TestACPUpdateDecodesToolContentArrayAndPlanEntries(t *testing.T) {
	var collected []provider.ModelData
	em := provider.NewEmitter("acp:antigravity", func(d provider.ModelData) error {
		collected = append(collected, d)
		return nil
	})
	var metrics acpTurnMetrics

	toolDoneJSON := []byte(`{
		"sessionId": "s-1",
		"update": {
			"sessionUpdate": "tool_call_update",
			"toolCallId": "call-read-1",
			"kind": "read",
			"title": "File AGENTS.md",
			"status": "completed",
			"content": [
				{"type": "content", "content": {"type": "text", "text": "# AGENTS.md\nHello"}}
			]
		}
	}`)
	var upd1 acpSessionUpdateParams
	if err := json.Unmarshal(toolDoneJSON, &upd1); err != nil {
		t.Fatalf("unmarshal tool_call_update with array content failed: %v", err)
	}
	if err := applyACPUpdate(em, upd1, &metrics); err != nil {
		t.Fatalf("applyACPUpdate(tool_call_update) failed: %v", err)
	}

	planJSON := []byte(`{
		"sessionId": "s-1",
		"update": {
			"sessionUpdate": "plan",
			"entries": [
				{"content": "Audit storage", "priority": "high", "status": "completed"},
				{"content": "Fix ACP protocol", "priority": "high", "status": "in_progress"}
			]
		}
	}`)
	var upd2 acpSessionUpdateParams
	if err := json.Unmarshal(planJSON, &upd2); err != nil {
		t.Fatalf("unmarshal plan update failed: %v", err)
	}
	if err := applyACPUpdate(em, upd2, &metrics); err != nil {
		t.Fatalf("applyACPUpdate(plan) failed: %v", err)
	}

	var gotTool, gotPlan *provider.ToolProgress
	for _, ev := range collected {
		if ev.Kind != provider.DataToolProgress || ev.ToolProgress == nil {
			continue
		}
		if ev.ToolProgress.CallID == "call-read-1" {
			gotTool = ev.ToolProgress
		}
		if ev.ToolProgress.CallID == "acp:plan" {
			gotPlan = ev.ToolProgress
		}
	}
	if gotTool == nil || gotTool.Status != "completed" || !strings.Contains(gotTool.Output, "# AGENTS.md") {
		t.Fatalf("tool_call_update progress = %+v, want completed with decoded content output", gotTool)
	}
	if gotPlan == nil || gotPlan.Name != "plan" || !strings.Contains(string(gotPlan.Input), "Fix ACP protocol") {
		t.Fatalf("plan progress = %+v, want acp:plan with entries input", gotPlan)
	}
}

// TestDecodeACPToolContentTextUTF8SafeTruncation verifies 16 KiB truncation aligns to UTF-8 rune boundaries without corrupting CJK runes.
// TestDecodeACPToolContentTextUTF8SafeTruncation 验证 16 KiB 截断严格对齐 UTF-8 字符边界，不会腰斩中文字符产生乱码。
func TestDecodeACPToolContentTextUTF8SafeTruncation(t *testing.T) {
	// 6000 CJK runes = 18000 bytes (> 16384 bytes; 16384 % 3 == 1, right inside a 3-byte rune).
	longCJK := strings.Repeat("汉", 6000)
	cases := []json.RawMessage{
		func() json.RawMessage {
			b, _ := json.Marshal(map[string]any{"type": "text", "text": longCJK})
			return b
		}(),
		func() json.RawMessage {
			b, _ := json.Marshal([]map[string]any{{"type": "text", "text": longCJK}})
			return b
		}(),
	}
	for i, raw := range cases {
		got := decodeACPToolContentText(raw)
		if !strings.HasSuffix(got, "\n… (truncated)") {
			t.Fatalf("case %d: expected truncated suffix, got len=%d", i, len(got))
		}
		prefix := strings.TrimSuffix(got, "\n… (truncated)")
		if len(prefix) > 16384 {
			t.Fatalf("case %d: prefix exceeded 16384 bytes: %d", i, len(prefix))
		}
		if len(prefix)%3 != 0 {
			t.Fatalf("case %d: prefix cut mid-CJK rune: len=%d", i, len(prefix))
		}
		for _, r := range prefix {
			if r != '汉' {
				t.Fatalf("case %d: corrupted UTF-8 rune found: %U", i, r)
			}
		}
	}
}

//endregion -----------------------------------------------------------------
