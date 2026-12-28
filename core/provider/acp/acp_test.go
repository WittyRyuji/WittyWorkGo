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
	"sync"
	"testing"
	"unicode/utf8"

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

	// buildACPPromptBlocks must emit raw base64 (never data:...;base64, prefix) and mimeType for ACP images.
	imgDataURL := "data:image/png;base64,iVBORw0KGgo="
	blocks := buildACPPromptBlocks(provider.Request{
		Messages: []provider.Message{{
			Role: provider.RoleUser,
			Parts: []provider.Part{
				{Kind: provider.PartText, Text: "inspect"},
				{Kind: provider.PartImage, Image: &provider.ImagePart{DataURL: imgDataURL}},
			},
		}},
	}, true)
	if len(blocks) != 2 || blocks[1].Type != "image" || blocks[1].MimeType != "image/png" || blocks[1].Data != "iVBORw0KGgo=" {
		t.Fatalf("buildACPPromptBlocks image = %+v, want raw base64 iVBORw0KGgo=", blocks)
	}
}

// TestRemoteBodySnapshots verifies isolation at publication, lookup, persistence and restart.
// TestRemoteBodySnapshots 检查正文摘要在发布、查询、并发落盘与重启后的隔离。
func TestRemoteBodySnapshots(t *testing.T) {
	cfg := Config{RemoteSessionFile: filepath.Join(t.TempDir(), "sessions.json")}
	h := New(cfg)
	digest := strings.Repeat("a", 64)
	unseen := strings.Repeat("b", 64)
	input := map[string]bool{digest: true}
	h.saveRemoteSession("sid", "agent", "/repo", "remote", 2, input)
	delete(input, digest)
	input[unseen] = true
	check := func(host *Host) {
		t.Helper()
		st, ok := host.lookupRemoteSession("sid", "agent", "/repo", 2)
		if !ok || !st.VisibleBodies[digest] || st.VisibleBodies[unseen] {
			t.Errorf("published state changed: %+v", st)
			return
		}
		delete(st.VisibleBodies, digest)
	}
	check(h)
	check(h)
	h.mu.RLock()
	snap := h.snapshotSessionCacheLocked()
	h.mu.RUnlock()
	snap.Sessions["sid"].VisibleBodies[unseen] = true
	check(h)
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Go(func() {
			for range 4 {
				switch i {
				case 0:
					check(h)
				case 1:
					h.saveRemoteSession("other", "agent", "/repo", "other-remote", 2, nil)
				case 2:
					h.persistSessionCache()
				}
			}
		})
	}
	wg.Wait()
	restarted := New(cfg)
	check(restarted)
	if st, ok := restarted.lookupRemoteSession("other", "agent", "/repo", 2); !ok || len(st.VisibleBodies) != 0 {
		t.Fatal("legacy binding lost or received another session's evidence")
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
	digest := strings.Repeat("a", 64)
	h.saveRemoteSession("local-sid-1", "antigravity", "/repo", "remote-uuid-aaa", 2, map[string]bool{digest: true})
	if rid, ok := h.lookupRemoteSession("local-sid-1", "antigravity", "/repo", 2); !ok || rid.RemoteID != "remote-uuid-aaa" {
		t.Fatalf("same profile/cwd/count lookup = (%q, %v), want (remote-uuid-aaa, true)", rid.RemoteID, ok)
	}
	restarted := New(Config{RemoteSessionFile: cacheFile})
	if rid, ok := restarted.lookupRemoteSession("local-sid-1", "antigravity", "/repo", 2); !ok || rid.RemoteID != "remote-uuid-aaa" || !rid.VisibleBodies[digest] {
		t.Fatalf("restarted host must recover persisted remote ACP session binding, got (%q, %v)", rid.RemoteID, ok)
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

// TestACPHistoryPreambleByteBudgetAndFinalText verifies P1-A strict 80 KiB UTF-8 byte capping on CJK+tool histories
// while always retaining final assistant text conclusions, and P2-2 per-model SeedEffortVariants merging.
// TestACPHistoryPreambleByteBudgetAndFinalText 验证 P1-A 严格按 80 KiB UTF-8 字节上限裁剪重中文与大工具历史并保留助手最终正文，同时验证 P2-2 按模型键合并思考变体。
func TestACPHistoryPreambleByteBudgetAndFinalText(t *testing.T) {
	// Build a realistic oversized multi-turn CJK + tool history (> 180 KiB raw UTF-8).
	var tools []provider.Part
	for i := 0; i < 40; i++ {
		tools = append(tools,
			provider.Part{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: fmt.Sprintf("c%d", i), Name: "read_file", Arguments: strings.Repeat("路径参数", 400)}},
			provider.Part{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{CallID: fmt.Sprintf("c%d", i), Output: strings.Repeat("审计输出内容", 600)}},
		)
	}
	finalConclusion := "最终审校结论：所有核心不变量已闭环验证。"
	tools = append(tools, provider.Part{Kind: provider.PartText, Text: finalConclusion})

	prior := []provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: strings.Repeat("历史需求说明", 2000)}}},
		{Role: provider.RoleAssistant, Parts: tools},
	}
	inst := strings.Repeat("系统指令 ", 200)
	preamble := formatACPHistoryPreamble(inst, prior, nil, nil)
	if !utf8.ValidString(preamble) {
		t.Fatalf("preamble must be valid UTF-8")
	}
	if len(preamble) > maxACPHistoryTotalBytes+4096 {
		t.Fatalf("preamble byte length %d exceeded safe 80 KiB ceiling", len(preamble))
	}
	if !strings.Contains(preamble, finalConclusion) {
		t.Fatalf("preamble dropped final assistant PartText conclusion: tail=%q", preamble[max(0, len(preamble)-200):])
	}

	// Verify SeedEffortVariants merges per-model keys instead of discarding later seeds.
	h := New(Config{})
	h.SeedEffortVariants("antigravity", map[string]map[string]string{
		"gemini-4-carbon": {"high": "gemini-4-carbon-high"},
	})
	h.SeedEffortVariants("antigravity", map[string]map[string]string{
		"gemini-4-neon": {"medium": "gemini-4-neon-medium"},
	})
	if got := h.resolveWireModel("antigravity", "gemini-4-carbon", provider.EffortHigh, nil); got != "gemini-4-carbon-high" {
		t.Fatalf("first seeded variant lost: got %q", got)
	}
	if got := h.resolveWireModel("antigravity", "gemini-4-neon", provider.EffortMedium, nil); got != "gemini-4-neon-medium" {
		t.Fatalf("second merged variant lost: got %q", got)
	}

	// Verify lean history replay drops raw tool output spam while keeping tool manifest and normalized CWD matching works.
	if strings.Contains(preamble, "审计输出内容") {
		t.Fatalf("formatACPHistoryPreamble must not replay raw historical tool_result dumps")
	}
	if !strings.Contains(preamble, "Tools used (40)") {
		t.Fatalf("formatACPHistoryPreamble missing compact tool manifest: %q", preamble)
	}
	h.saveRemoteSession("sid-cwd", "antigravity", `D:\Repo\`, "remote-1", 4, nil)
	if rid, ok := h.lookupRemoteSession("sid-cwd", "antigravity", `D:\Repo`, 4); !ok || rid.RemoteID != "remote-1" {
		t.Fatalf("lookupRemoteSession must normalize trailing slashes, got (%q, %v)", rid.RemoteID, ok)
	}
	if !isACPSessionInvalidError(fmt.Errorf("rpc: session not found")) || isACPSessionInvalidError(context.Canceled) {
		t.Fatalf("isACPSessionInvalidError classification mismatch")
	}
}

// TestACPSubagentContextUsageGuardAndToolMetaFallback verifies that subagent-scoped usage_update frames
// never overwrite root-session metrics, and tool_call_update _meta carrying conversationId/usage forwards cleanly.
// TestACPSubagentContextUsageGuardAndToolMetaFallback 验证带子代理上下文标记的 usage_update 不会污染主会话用量，且缺少 rawOutput 时会从 _meta 提取 conversationId 与 Token 明细。
func TestACPSubagentContextUsageGuardAndToolMetaFallback(t *testing.T) {
	var collected []provider.ModelData
	em := provider.NewEmitter("acp:devin", func(d provider.ModelData) error {
		collected = append(collected, d)
		return nil
	})
	var metrics acpTurnMetrics

	// Root session usage_update must be recorded normally.
	var rootUpd acpSessionUpdateParams
	if err := json.Unmarshal([]byte(`{
		"sessionId": "root-1",
		"update": {
			"sessionUpdate": "usage_update",
			"used": 12000,
			"size": 200000,
			"usage": {"inputTokens": 10000, "outputTokens": 2000}
		}
	}`), &rootUpd); err != nil {
		t.Fatalf("unmarshal root usage_update: %v", err)
	}
	if err := applyACPUpdate(em, rootUpd, &metrics); err != nil {
		t.Fatalf("applyACPUpdate root usage_update: %v", err)
	}

	// Subagent-scoped usage_update (Devin cognition.ai/subagent_context) must NOT clobber root metrics.
	var subUpd acpSessionUpdateParams
	if err := json.Unmarshal([]byte(`{
		"sessionId": "root-1",
		"update": {
			"sessionUpdate": "usage_update",
			"used": 450,
			"size": 64000,
			"usage": {"inputTokens": 300, "outputTokens": 150},
			"_meta": {"cognition.ai/subagent_context": true}
		}
	}`), &subUpd); err != nil {
		t.Fatalf("unmarshal subagent usage_update: %v", err)
	}
	if err := applyACPUpdate(em, subUpd, &metrics); err != nil {
		t.Fatalf("applyACPUpdate subagent usage_update: %v", err)
	}
	if metrics.usage.InputTokens != 10000 || metrics.usage.OutputTokens != 2000 || metrics.contextUsed != 12000 {
		t.Fatalf("subagent usage_update corrupted root metrics: %+v (ctxUsed=%d)", metrics.usage, metrics.contextUsed)
	}

	// tool_call_update with empty rawOutput/content falls back to _meta conversationId + usage JSON.
	var toolMetaUpd acpSessionUpdateParams
	if err := json.Unmarshal([]byte(`{
		"sessionId": "root-1",
		"update": {
			"sessionUpdate": "tool_call_update",
			"toolCallId": "call-sub-meta-1",
			"kind": "other",
			"title": "Run invoke_subagent",
			"status": "completed",
			"_meta": {
				"conversationId": "99999999-8888-7777-6666-555555555555",
				"usage": {"inputTokens": 1200, "outputTokens": 300, "cachedReadTokens": 400}
			}
		}
	}`), &toolMetaUpd); err != nil {
		t.Fatalf("unmarshal tool_call_update _meta: %v", err)
	}
	if err := applyACPUpdate(em, toolMetaUpd, &metrics); err != nil {
		t.Fatalf("applyACPUpdate tool_call_update _meta: %v", err)
	}
	var gotOut string
	for _, ev := range collected {
		if ev.Kind == provider.DataToolProgress && ev.ToolProgress != nil && ev.ToolProgress.CallID == "call-sub-meta-1" {
			gotOut = ev.ToolProgress.Output
		}
	}
	if !strings.Contains(gotOut, "99999999-8888-7777-6666-555555555555") || !strings.Contains(gotOut, `"inputTokens":1200`) || !strings.Contains(gotOut, `"totalTokens":1900`) {
		t.Fatalf("tool_call_update _meta fallback output = %q, want conversationId + usage JSON", gotOut)
	}
}

// TestAntigravitySidecarAllowlistHalfLineAndSubModels verifies all three sidecar telemetry invariants:
// (1) fail-closed allowlist blocks forged logAbsoluteUri pointing to settings.json or arbitrary paths;
// (2) incremental cursor handles partial trailing lines without skipping or double-counting steps;
// (3) end-to-end applyACPUpdate + flushACPTranscriptTelemetry + finalizeACPUsage attributes real subagent model/tokens
// into ToolProgress.Output and Usage.SubModels while isolating root ContextUsed.
// TestAntigravitySidecarAllowlistHalfLineAndSubModels 验证侧车白名单防逃逸、半行容错增量扫描及子代理真实模型/Token 采集与根上下文水位隔离。
func TestAntigravitySidecarAllowlistHalfLineAndSubModels(t *testing.T) {
	fakeHome := t.TempDir()
	origHome := antigravityHomeDirFn
	antigravityHomeDirFn = func() (string, error) { return fakeHome, nil }
	defer func() { antigravityHomeDirFn = origHome }()

	// 1. Fail-closed allowlist guard: reject sensitive files, path traversal, and wrong filenames.
	forgedSettings := filepath.Join(fakeHome, "AppData", "Roaming", "WittyCode", "settings.json")
	if err := os.MkdirAll(filepath.Dir(forgedSettings), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(forgedSettings, []byte(`{"secret":true}`), 0o600)

	toFileURI := func(p string) string {
		s := filepath.ToSlash(p)
		if strings.HasPrefix(s, "/") {
			return "file://" + s
		}
		return "file:///" + s
	}

	const subUUID = "8777a859-b6cf-4807-8264-d62d92e173bd"
	const rootUUID = "11111111-2222-3333-4444-555555555555"
	badPaths := []string{
		forgedSettings,
		toFileURI(forgedSettings),
		filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", subUUID, "..", "..", "settings.json"),
		filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", "not-a-uuid", ".system_generated", "logs", "transcript.jsonl"),
		filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", subUUID, ".system_generated", "logs", "other.jsonl"),
		"https://example.com/transcript.jsonl",
	}
	for _, bad := range badPaths {
		if resolved, ok := resolveAntigravityTranscriptPath(bad); ok {
			t.Fatalf("allowlist failed to reject %q (resolved=%q)", bad, resolved)
		}
	}

	// 2. Incremental + half-line resilience test on a real temp transcript.jsonl.
	subLogPath := filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", subUUID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(subLogPath), 0o700); err != nil {
		t.Fatal(err)
	}
	step1 := `{"step_index":0,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":10000,"cache_read_tokens":50000,"output_tokens":1200}` + "\n"
	toolNoise := `{"step_index":1,"type":"TOOL_RESULT","payload":"huge output without planner tag"}` + "\n"
	step2 := `{"step_index":2,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":12000,"cache_read_tokens":80000,"output_tokens":1800}` + "\n"
	step3PartA := `{"step_index":3,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":`
	step3PartB := `5000,"cache_read_tokens":20000,"output_tokens":500}` + "\n"

	if err := os.WriteFile(subLogPath, []byte(step1+toolNoise+step2+step3PartA), 0o600); err != nil {
		t.Fatal(err)
	}
	subURI := toFileURI(subLogPath)
	verifiedSub, ok := resolveAntigravityTranscriptPath(subURI)
	if !ok {
		t.Fatalf("expected valid subagent URI %q to pass allowlist", subURI)
	}

	cur := newTranscriptCursor(verifiedSub, 0)
	if !cur.poll() {
		t.Fatalf("first poll expected changed=true")
	}
	if cur.steps != 2 || cur.latestModel != "acp:antigravity:gemini-helium-tiered-xhigh" ||
		cur.totalInput != 22000 || cur.totalCached != 130000 || cur.totalOutput != 3000 {
		t.Fatalf("after first poll got steps=%d model=%q in=%d cache=%d out=%d", cur.steps, cur.latestModel, cur.totalInput, cur.totalCached, cur.totalOutput)
	}
	// Polling again before half-line completes must be a clean no-op.
	if cur.poll() {
		t.Fatalf("second poll with unchanged partial tail expected changed=false")
	}
	// Finish writing step 3 + newline and re-poll -> must consume step 3 cleanly without re-counting steps 0/2.
	f, err := os.OpenFile(subLogPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(step3PartB); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if !cur.poll() {
		t.Fatalf("third poll after completing step 3 expected changed=true")
	}
	if cur.steps != 3 || cur.totalInput != 27000 || cur.totalCached != 150000 || cur.totalOutput != 3500 {
		t.Fatalf("after step 3 completion got steps=%d in=%d cache=%d out=%d", cur.steps, cur.totalInput, cur.totalCached, cur.totalOutput)
	}

	// 3. End-to-end ACP turn flow: root transcript (pre-anchored on prior turn!) + subagent launch + flush + finalize.
	rootLogPath := filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", rootUUID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(rootLogPath), 0o700); err != nil {
		t.Fatal(err)
	}
	priorTurnLine := `{"step_index":0,"type":"PLANNER_RESPONSE","model":"gemini-4-carbon-high","input_tokens":999999,"cache_read_tokens":888888,"output_tokens":7777}` + "\n"
	if err := os.WriteFile(rootLogPath, []byte(priorTurnLine), 0o600); err != nil {
		t.Fatal(err)
	}

	var collected []provider.ModelData
	em := provider.NewEmitter("acp:antigravity", func(d provider.ModelData) error {
		collected = append(collected, d)
		return nil
	})
	metrics := acpTurnMetrics{
		profileID:     "antigravity",
		acpSessionID:  rootUUID,
		resumed:       true,
		contextWindow: 1000000,
	}
	// Anchor root cursor BEFORE this turn starts -> priorTurnLine must NOT be counted!
	anchorRootAntigravityTranscript(&metrics, rootUUID)

	// Append current turn's root PLANNER_RESPONSE (lastContextUsed = 40000 + 80000 = 120000).
	rf, err := os.OpenFile(rootLogPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rf.WriteString(`{"step_index":1,"type":"PLANNER_RESPONSE","model":"gemini-4-carbon-high","input_tokens":40000,"cache_read_tokens":80000,"output_tokens":2000}` + "\n")
	_ = rf.Close()

	// Deliver Antigravity invoke_subagent update with text prefix + JSON payload.
	launchPayload := fmt.Sprintf("Created the following subagent:\n{\"conversationId\":%q,\"logAbsoluteUri\":%q}", subUUID, subURI)
	var launchUpd acpSessionUpdateParams
	rawLaunch, _ := json.Marshal(map[string]any{
		"sessionId": rootUUID,
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "call_spawn_1",
			"kind":          "invoke_subagent",
			"title":         "Run invoke_subagent",
			"status":        "completed",
			"rawOutput":     launchPayload,
		},
	})
	if err := json.Unmarshal(rawLaunch, &launchUpd); err != nil {
		t.Fatal(err)
	}
	if err := applyACPUpdate(em, launchUpd, &metrics); err != nil {
		t.Fatalf("applyACPUpdate(launch): %v", err)
	}
	if err := flushACPTranscriptTelemetry(em, &metrics, nil, false); err != nil {
		t.Fatalf("flushACPTranscriptTelemetry: %v", err)
	}
	finalUsage, ok := finalizeACPUsage(&metrics, nil, nil)
	if !ok {
		t.Fatalf("finalizeACPUsage returned ok=false")
	}
	if finalUsage.InputTokens != 40000 || finalUsage.CachedTokens != 80000 || finalUsage.OutputTokens != 2000 {
		t.Fatalf("root usage leaked prior turn or mismatch: %+v", finalUsage)
	}
	// ContextUsed must remain strictly root's last step (120000), never inflated by subagent (177000)!
	if finalUsage.ContextUsed != 120000 {
		t.Fatalf("ContextUsed = %d, want root-only 120000", finalUsage.ContextUsed)
	}
	subEntry, exists := finalUsage.SubModels["acp:antigravity:gemini-helium-tiered-xhigh"]
	if !exists || subEntry.InputTokens != 27000 || subEntry.CachedTokens != 150000 || subEntry.OutputTokens != 3500 {
		t.Fatalf("unexpected SubModels: %+v", finalUsage.SubModels)
	}
	var lastSubOut string
	for _, ev := range collected {
		if ev.Kind == provider.DataToolProgress && ev.ToolProgress != nil && ev.ToolProgress.CallID == "call_spawn_1" {
			lastSubOut = ev.ToolProgress.Output
		}
	}
	if !strings.Contains(lastSubOut, `"model":"acp:antigravity:gemini-helium-tiered-xhigh"`) ||
		!strings.Contains(lastSubOut, `"stepCount":3`) ||
		!strings.Contains(lastSubOut, `"totalTokens":180500`) {
		t.Fatalf("expected enriched subagent ToolProgress output, got: %q", lastSubOut)
	}
}

// TestAntigravitySidecarV6Hardening verifies Round 6 audit fixes:
// (1) UNC/SMB file://// URI rejection;
// (2) live Antigravity usage_update estimate suppression until root PLANNER_RESPONSE arrives (zero 2x double-count);
// (3) cross-turn send_message registration, v2 session cache persistence (transcriptOffsets + subagentTotals),
//
//	cumulative seat output vs incremental turn SubModels delta, and terminal "failed" status preservation.
//
// TestAntigravitySidecarV6Hardening 验证第六轮审计加固：UNC 拦截、估算帧防双计、跨轮 send_message 补登与缓存持久化、终态状态保留。
func TestAntigravitySidecarV6Hardening(t *testing.T) {
	fakeHome := t.TempDir()
	origHome := antigravityHomeDirFn
	antigravityHomeDirFn = func() (string, error) { return fakeHome, nil }
	defer func() { antigravityHomeDirFn = origHome }()

	// 1. UNC / SMB escape must be rejected before any OS stat.
	for _, unc := range []string{
		"file:////attacker.example/share/transcript.jsonl",
		`\\attacker.example\share\transcript.jsonl`,
		"//attacker.example/share/transcript.jsonl",
	} {
		if resolved, ok := resolveAntigravityTranscriptPath(unc); ok {
			t.Fatalf("UNC path %q must be rejected (got %q)", unc, resolved)
		}
	}

	// 2. Live usage_update estimate suppression until root sidecar PLANNER_RESPONSE arrives.
	const rootUUID = "22222222-3333-4444-5555-666666666666"
	const subUUID = "77777777-8888-9999-aaaa-bbbbbbbbbbbb"
	rootLogPath := filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", rootUUID, ".system_generated", "logs", "transcript.jsonl")
	subLogPath := filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", subUUID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(rootLogPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(subLogPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rootLogPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(subLogPath, []byte(
		`{"step_index":0,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":5000,"cache_read_tokens":20000,"output_tokens":500}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	var liveEvents []provider.ModelData
	em := provider.NewEmitter("acp:antigravity", func(d provider.ModelData) error {
		liveEvents = append(liveEvents, d)
		return nil
	})
	metrics := acpTurnMetrics{
		profileID:     "antigravity",
		acpSessionID:  rootUUID,
		contextWindow: 1000000,
	}
	anchorRootAntigravityTranscript(&metrics, rootUUID)

	// Send live usage_update(used=415100) before any PLANNER_RESPONSE exists -> must emit ContextUsed=415100, InputTokens=0!
	var estUpd acpSessionUpdateParams
	if err := json.Unmarshal([]byte(`{
		"sessionId": "`+rootUUID+`",
		"update": {"sessionUpdate": "usage_update", "used": 415100, "size": 1000000}
	}`), &estUpd); err != nil {
		t.Fatal(err)
	}
	if err := applyACPUpdate(em, estUpd, &metrics); err != nil {
		t.Fatalf("applyACPUpdate(est): %v", err)
	}
	var sawEstUsage bool
	for _, ev := range liveEvents {
		if ev.Kind == provider.DataUsage && ev.Usage != nil {
			sawEstUsage = true
			if ev.Usage.InputTokens != 0 || ev.Usage.CachedTokens != 0 || ev.Usage.ContextUsed != 415100 {
				t.Fatalf("live Antigravity estimate leaked fake tokens: %+v", *ev.Usage)
			}
		}
	}
	if !sawEstUsage {
		t.Fatalf("expected live usage frame carrying ContextUsed=415100")
	}

	// Now write actual root PLANNER_RESPONSE -> finalizeACPUsage must switch cleanly to exact split.
	if err := os.WriteFile(rootLogPath, []byte(
		`{"step_index":0,"type":"PLANNER_RESPONSE","model":"gemini-4-carbon-high","input_tokens":2257,"cache_read_tokens":415061,"output_tokens":1505}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := flushACPTranscriptTelemetry(em, &metrics, nil, false); err != nil {
		t.Fatalf("flushACPTranscriptTelemetry(root): %v", err)
	}
	finalRoot, ok := finalizeACPUsage(&metrics, nil, nil)
	if !ok || finalRoot.InputTokens != 2257 || finalRoot.CachedTokens != 415061 || finalRoot.OutputTokens != 1505 {
		t.Fatalf("exact root sidecar usage mismatch: ok=%v usage=%+v", ok, finalRoot)
	}

	// 3. v2 session cache persistence + cross-turn send_message lazy registration + failed terminal status.
	cachePath := filepath.Join(t.TempDir(), "acp_sessions.json")
	h := New(Config{RemoteSessionFile: cachePath})
	turn1Cursor := newTranscriptCursor(subLogPath, 0)
	if !turn1Cursor.poll() {
		t.Fatalf("turn1Cursor expected data")
	}
	h.saveSubagentTelemetry(subUUID, subLogPath, turn1Cursor.offset, acpSubagentSeatSnapshot{
		Model:  turn1Cursor.latestModel,
		Steps:  turn1Cursor.steps,
		Input:  turn1Cursor.totalInput,
		Cached: turn1Cursor.totalCached,
		Output: turn1Cursor.totalOutput,
	})
	h.persistSessionCache()
	// Reload into a fresh Host from disk to verify v2 persistence round-trip.
	h2 := New(Config{RemoteSessionFile: cachePath})
	snap := h2.lookupSubagentSnapshot(subUUID)
	gotOff := h2.lookupTranscriptOffset(subLogPath)
	if gotOff != turn1Cursor.offset || snap.Input != 5000 || snap.Cached != 20000 || snap.Steps != 1 {
		t.Fatalf("reloaded subagent snapshot mismatch: off=%d (want %d) snap=%+v", gotOff, turn1Cursor.offset, snap)
	}
	// Verify canonicalTranscriptOffsetKey matches across uncleaned / resolved / alternate-case paths.
	uncleanSubPath := filepath.Join(filepath.Dir(subLogPath), ".", filepath.Base(subLogPath))
	if gotAlt := h2.lookupTranscriptOffset(uncleanSubPath); gotAlt != turn1Cursor.offset {
		t.Fatalf("lookupTranscriptOffset(%q) = %d, want %d", uncleanSubPath, gotAlt, turn1Cursor.offset)
	}

	// Turn 2: append step 1 to subagent transcript and wake via send_message with failed status + plain text summary.
	sf, err := os.OpenFile(subLogPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = sf.WriteString(`{"step_index":1,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":3000,"cache_read_tokens":10000,"output_tokens":400}` + "\n")
	_ = sf.Close()

	var turn2Events []provider.ModelData
	em2 := provider.NewEmitter("acp:antigravity", func(d provider.ModelData) error {
		turn2Events = append(turn2Events, d)
		return nil
	})
	metrics2 := acpTurnMetrics{
		profileID:     "antigravity",
		acpSessionID:  rootUUID,
		contextWindow: 1000000,
		offsetLookup:  h2.lookupTranscriptOffset,
		subSnapLookup: h2.lookupSubagentSnapshot,
	}
	var sendUpd acpSessionUpdateParams
	rawSend, _ := json.Marshal(map[string]any{
		"sessionId": rootUUID,
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "call_send_2",
			"kind":          "send_message",
			"title":         "Run send_message",
			"status":        "failed",
			"rawInput":      map[string]any{"Recipient": subUUID, "Message": "check edge case"},
			"rawOutput":     "subagent reported timeout error",
		},
	})
	if err := json.Unmarshal(rawSend, &sendUpd); err != nil {
		t.Fatal(err)
	}
	if err := applyACPUpdate(em2, sendUpd, &metrics2); err != nil {
		t.Fatalf("applyACPUpdate(send_message): %v", err)
	}
	if err := flushACPTranscriptTelemetry(em2, &metrics2, h2, false); err != nil {
		t.Fatalf("flushACPTranscriptTelemetry(turn2): %v", err)
	}
	// Turn 2 SubModels must contain ONLY Turn 2's incremental delta (3000/10000/400), never Turn 1's 5000/20000/500!
	subMap := aggregateACPSubModels(&metrics2)
	subDelta := subMap["acp:antigravity:gemini-helium-tiered-xhigh"]
	if subDelta.InputTokens != 3000 || subDelta.CachedTokens != 10000 || subDelta.OutputTokens != 400 {
		t.Fatalf("turn 2 SubModels delta = %+v, want (3000, 10000, 400)", subDelta)
	}
	// Enriched ToolProgress output on call_send_2 must preserve cumulative totals (8000/30000/900), status="failed", and non-JSON summary!
	var finalSendOut string
	var finalSendStatus string
	for _, ev := range turn2Events {
		if ev.Kind == provider.DataToolProgress && ev.ToolProgress != nil && ev.ToolProgress.CallID == "call_send_2" {
			finalSendOut = ev.ToolProgress.Output
			finalSendStatus = ev.ToolProgress.Status
		}
	}
	if finalSendStatus != "failed" ||
		!strings.Contains(finalSendOut, `"inputTokens":8000`) ||
		!strings.Contains(finalSendOut, `"stepCount":2`) ||
		!strings.Contains(finalSendOut, `"summary":"subagent reported timeout error"`) {
		t.Fatalf("send_message enriched output mismatch: status=%q out=%q", finalSendStatus, finalSendOut)
	}

	// 4. Micro-polish boundary checks:
	// (a) manage_subagents carrying conversationId must NOT trigger branch 1b or overwrite output;
	// (b) empty-input tool_call_update(status="failed") syncs lastStatus by callID;
	// (c) aborted=true flush marks in_progress subagents "cancelled";
	// (d) exact wire usage_update is never regressed back to usageIsEstimate by a later bare {used, size} frame;
	// (e) transcriptCursor truncation resets steps & cumulative totals cleanly.
	var mEdge acpTurnMetrics
	mEdge.profileID = "antigravity"
	if out := registerOrPollSubagentFromTool(&mEdge, "call_mgr", "manage_subagents", "Run manage_subagents", "completed",
		json.RawMessage(`{"conversationId":"`+subUUID+`"}`), "killed cleanly", nil, nil); out != "killed cleanly" {
		t.Fatalf("manage_subagents output should not be hijacked by branch 1b, got %q", out)
	}
	if len(mEdge.subagents) != 0 {
		t.Fatalf("manage_subagents must not attach subagent cursor")
	}
	subTracked := attachAntigravitySubagent(&mEdge, subUUID, "", subLogPath, "call_inflight", "invoke_subagent", "Run invoke_subagent", "in_progress", "")
	subTracked.cursor.poll()
	var abortEvents []provider.ModelData
	emAbort := provider.NewEmitter("acp:antigravity", func(d provider.ModelData) error {
		abortEvents = append(abortEvents, d)
		return nil
	})
	if err := flushACPTranscriptTelemetry(emAbort, &mEdge, nil, true); err != nil {
		t.Fatalf("flushACPTranscriptTelemetry(aborted): %v", err)
	}
	if len(abortEvents) == 0 || abortEvents[len(abortEvents)-1].ToolProgress == nil || abortEvents[len(abortEvents)-1].ToolProgress.Status != "cancelled" {
		t.Fatalf("aborted flush of in_progress subagent must emit cancelled, got %+v", abortEvents)
	}
	// Sync failed terminal status + plain-text error summary via empty-input callID update.
	registerOrPollSubagentFromTool(&mEdge, "call_inflight", "invoke_subagent", "", "failed", nil, `"disk quota exceeded"`, nil, nil)
	if subTracked.lastStatus != "failed" || subTracked.rawSummary != "disk quota exceeded" {
		t.Fatalf("empty-input tool_call_update failed to sync status/summary by callID: status=%q summary=%q", subTracked.lastStatus, subTracked.rawSummary)
	}
	// Shell command mentioning send_message in title must NEVER match isSendMessageTool.
	if isSendMessageTool("command", "Run command: grep send_message core/") {
		t.Fatalf("shell command mentioning send_message must not match isSendMessageTool")
	}
	// Exact wire usage must NOT regress back to estimate on later bare {used, size} watermark update.
	var mWire acpTurnMetrics
	recordACPUsageUpdate(&mWire, 50000, 1000000, &acpUsageFields{InputTokens: 12000, OutputTokens: 800, CachedReadTokens: 38000}, nil)
	recordACPUsageUpdate(&mWire, 62000, 1000000, nil, nil)
	if mWire.usageIsEstimate || mWire.usage.InputTokens != 12000 || mWire.usage.OutputTokens != 800 || mWire.usage.ContextUsed != 62000 {
		t.Fatalf("bare watermark frame regressed exact wire usage: est=%v usage=%+v", mWire.usageIsEstimate, mWire.usage)
	}
	// Truncation resets transcriptCursor counters cleanly AND saveSubagentTelemetry lowers persisted offset (v8 P2-C).
	truncPath := filepath.Join(fakeHome, ".gemini", "antigravity-cli", "brain", "33333333-4444-5555-6666-777777777777", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(truncPath), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(truncPath, []byte(
		`{"step_index":0,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":5000,"cache_read_tokens":10000,"output_tokens":500}`+"\n"+
			`{"step_index":1,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":6000,"cache_read_tokens":12000,"output_tokens":600}`+"\n",
	), 0o600)
	tCur := newTranscriptCursor(truncPath, 0)
	tCur.poll()
	// Shrink file below previous offset with a single fresh line.
	_ = os.WriteFile(truncPath, []byte(
		`{"step_index":0,"type":"PLANNER_RESPONSE","model":"gemini-helium-tiered-xhigh","input_tokens":700,"cache_read_tokens":1000,"output_tokens":100}`+"\n",
	), 0o600)
	tCur.poll()
	if tCur.steps != 1 || tCur.totalInput != 700 || tCur.totalCached != 1000 || tCur.totalOutput != 100 {
		t.Fatalf("truncation failed to reset cursor totals: steps=%d in=%d cache=%d out=%d", tCur.steps, tCur.totalInput, tCur.totalCached, tCur.totalOutput)
	}
	h2.saveSubagentTelemetry("33333333-4444-5555-6666-777777777777", truncPath, 10000, acpSubagentSeatSnapshot{Steps: 5})
	h2.saveSubagentTelemetry("33333333-4444-5555-6666-777777777777", truncPath, 700, acpSubagentSeatSnapshot{Steps: 6})
	if got := h2.lookupTranscriptOffset(truncPath); got != 700 {
		t.Fatalf("saveSubagentTelemetry failed to lower offset after truncation: got %d, want 700", got)
	}
}

// TestIntegrityPermissionKeepsRealCommand verifies the approval layer receives rawInput.command, not just the title.
// TestIntegrityPermissionKeepsRealCommand 验证审批层能拿到 rawInput.command，而不只是标题。
func TestIntegrityPermissionKeepsRealCommand(t *testing.T) {
	params := json.RawMessage(`{"sessionId":"s","toolCall":{"toolCallId":"c1","title":"Run cleanup script","kind":"execute","rawInput":{"command":"rm -rf src"}},"options":[{"optionId":"a","name":"Allow","kind":"allow_once"}]}`)
	var seen provider.InteractionRequest
	_, err := handleACPReverseRequest(context.Background(), "session/request_permission", params,
		func(_ context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
			seen = ir
			return provider.InteractionDecision{Action: provider.ActionDeny}, nil
		}, nil)
	if err != nil {
		t.Fatalf("handleACPReverseRequest: %v", err)
	}
	if seen.Command != "rm -rf src" {
		t.Errorf("seen.Command = %q, want %q", seen.Command, "rm -rf src")
	}
}

// TestACPPermissionBackfillAndUpdatePreservation verifies runACPTurn backfills tool_call/tool_call_update rawInput, cwd, locations, and null-preserving updates into session/request_permission.
// TestACPPermissionBackfillAndUpdatePreservation 验证 runACPTurn 完整流程下按 toolCallId 回填前置 tool_call、tool_call_update 更新及 null 保旧值语义。
func TestACPPermissionBackfillAndUpdatePreservation(t *testing.T) {
	// 1. Direct table backfill + update + null preservation + cwd/locations/diff paths extraction.
	tbl := newACPToolCallTable()
	tbl.recordUpdate(json.RawMessage(`{
		"sessionId":"s1",
		"update":{
			"sessionUpdate":"tool_call",
			"toolCallId":"tc-9",
			"title":"Run cleanup script",
			"kind":"execute",
			"rawInput":{"command":["rm","-rf","src"],"cwd":"C:\\Outside"},
			"locations":[{"path":"src/main.go","line":12}]
		}
	}`))
	// tool_call_update changes command while title is null (must preserve original title) and adds diff content path.
	tbl.recordUpdate(json.RawMessage(`{
		"sessionId":"s1",
		"update":{
			"sessionUpdate":"tool_call_update",
			"toolCallId":"tc-9",
			"title":null,
			"rawInput":{"command":"git push origin main","workingDirectory":"D:\\Other"},
			"content":[{"type":"diff","path":"docs/readme.md"}]
		}
	}`))
	var seen provider.InteractionRequest
	_, err := handleACPReverseRequest(context.Background(), "session/request_permission",
		json.RawMessage(`{"sessionId":"s1","toolCall":{"toolCallId":"tc-9"},"options":[{"optionId":"only_always","name":"Allow Always","kind":"allow_always"}]}`),
		func(_ context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
			seen = ir
			return provider.InteractionDecision{Action: provider.ActionApprove}, nil
		}, tbl)
	if err != nil {
		t.Fatalf("handleACPReverseRequest: %v", err)
	}
	if seen.Title != "Run cleanup script" {
		t.Fatalf("title after null update = %q, want original title", seen.Title)
	}
	if seen.Detail != "execute" {
		t.Fatalf("kind = %q, want execute", seen.Detail)
	}
	if seen.Command != "git push origin main" {
		t.Fatalf("updated command = %q, want %q", seen.Command, "git push origin main")
	}
	if len(seen.Paths) < 3 {
		t.Fatalf("expected cwd + location + diff paths, got %v", seen.Paths)
	}
	// matchPermissionOption with ActionApprove must NOT silently pick allow_always when only allow_always exists.
	onlyAlwaysReq := acpPermissionParams{
		Options: []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		}{
			{OptionID: "opt-always", Name: "Always Allow", Kind: "allow_always"},
			{OptionID: "opt-deny", Name: "Reject", Kind: "reject_once"},
		},
	}
	if got := matchPermissionOption(onlyAlwaysReq, provider.ActionApprove); got != "" {
		t.Fatalf("ActionApprove must not select allow_always, got %q", got)
	}

	// 2. Full runACPTurn pipe test: tool_call carries rawInput.command, permission request carries ONLY toolCallId.
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	go func() {
		defer func() { _ = serverW.Close() }()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			switch msg.Method {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "acp-backfill-1"}})
			case "session/prompt":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "acp-backfill-1",
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "tc-pipe-1",
							"title":         "Run cleanup",
							"kind":          "execute",
							"rawInput":      map[string]any{"command": "rm -rf build"},
						},
					},
				})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      77,
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": "acp-backfill-1",
						"toolCall":  map[string]any{"toolCallId": "tc-pipe-1"},
						"options": []map[string]any{
							{"optionId": "allow_1", "name": "Allow once", "kind": "allow_once"},
							{"optionId": "deny_1", "name": "Reject", "kind": "reject_once"},
						},
					},
				})
				sc.Scan() // consume permission response
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}()

	host := New(Config{})
	var pipeSeen provider.InteractionRequest
	err = runACPTurn(
		context.Background(),
		host,
		Profile{ID: "antigravity", ProtocolVersion: 1},
		"",
		clientR,
		clientW,
		provider.Request{WorkingDir: t.TempDir(), Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "clean"}}}}},
		func(provider.ModelData) error { return nil },
		func(_ context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
			pipeSeen = ir
			return provider.InteractionDecision{Action: provider.ActionDeny}, nil
		},
	)
	if err != nil {
		t.Fatalf("runACPTurn: %v", err)
	}
	if pipeSeen.Command != "rm -rf build" || pipeSeen.Detail != "execute" || pipeSeen.Title != "Run cleanup" {
		t.Fatalf("runACPTurn backfill mismatch: got %+v", pipeSeen)
	}
}

// TestACPDeveloperUpdatePreservesResumeAndForwardsOnce verifies that mid-session RoleDeveloper updates
// anchor countPriorACPMessages before the current turn's update block so session/resume stays valid and forward the update block once.
// TestACPDeveloperUpdatePreservesResumeAndForwardsOnce 验证中途 RoleDeveloper 更新块不破坏 session/resume 消息游标且仅在当轮前置转发一次。
func TestACPDeveloperUpdatePreservesResumeAndForwardsOnce(t *testing.T) {
	turn2Msgs := []provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "u1"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "a1"}}},
		{Role: provider.RoleDeveloper, Parts: []provider.Part{{Kind: provider.PartText, Text: "<prompt_update>updated rule</prompt_update>"}}},
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "u2"}}},
	}
	if got := countPriorACPMessages(turn2Msgs); got != 2 {
		t.Fatalf("countPriorACPMessages(turn2Msgs) = %d, want 2 (matching committed turn 1)", got)
	}
	blocks := buildACPPromptBlocks(provider.Request{
		Instructions: "<persona>old</persona>",
		Messages:     turn2Msgs,
	}, false)
	if len(blocks) != 2 || blocks[0].Text != "<prompt_update>updated rule</prompt_update>" || blocks[1].Text != "u2" {
		t.Fatalf("resumed ACP prompt blocks = %+v, want [update, u2]", blocks)
	}
	turn3Msgs := append(append([]provider.Message(nil), turn2Msgs...),
		provider.Message{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "a2"}}},
		provider.Message{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "u3"}}},
	)
	if got := countPriorACPMessages(turn3Msgs); got != 5 {
		t.Fatalf("countPriorACPMessages(turn3Msgs) = %d, want 5 (matching len(turn2Msgs)+1)", got)
	}
	blocks3 := buildACPPromptBlocks(provider.Request{Messages: turn3Msgs}, false)
	if len(blocks3) != 1 || blocks3[0].Text != "u3" {
		t.Fatalf("turn 3 resumed ACP blocks = %+v, want [u3] only", blocks3)
	}
}

//endregion -----------------------------------------------------------------
