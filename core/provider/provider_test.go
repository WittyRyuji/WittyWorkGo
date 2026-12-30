/*
    WITTYCODE APPLICATION

	Consolidated unit tests for package provider

    File    : core/provider/provider_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:46
	Note	: Single package test file organized by regions; zero external network calls.
*/

package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// region Fakes -------------------------------------------------------------

// fakeStreamBackend simulates a StreamBackend in Switcher unit tests.
// fakeStreamBackend 在 Switcher 单元测试中模拟流式推理后端。
type fakeStreamBackend struct {
	models []ModelInfo
	err    error
	onCall func(ctx context.Context, req Request, emit EmitFunc) error
}

// Models returns the stub model list or configured error.
// Models 返回预设测试模型列表或模拟错误。
func (f *fakeStreamBackend) Models(ctx context.Context) ([]ModelInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.models, nil
}

// Stream forwards the test inference call to onCall when provided.
// Stream 将测试推理调用转发至预设的 onCall 回调。
func (f *fakeStreamBackend) Stream(ctx context.Context, req Request, emit EmitFunc) error {
	if f.onCall != nil {
		return f.onCall(ctx, req, emit)
	}
	return nil
}

// fakeAgentBackend simulates an external ACP AgentBackend in Switcher unit tests.
// fakeAgentBackend 在 Switcher 单元测试中模拟外部 ACP 代理后端。
type fakeAgentBackend struct {
	models []ModelInfo
	onRun  func(ctx context.Context, req Request, emit EmitFunc, onInteract InteractFunc) error
}

// Models returns the stub ACP profile list.
// Models 返回预设的模拟 ACP 代理列表。
func (f *fakeAgentBackend) Models(ctx context.Context) ([]ModelInfo, error) {
	return f.models, nil
}

// RunAgent forwards the test agent turn to onRun when provided.
// RunAgent 将测试代理回合转发至预设的 onRun 回调。
func (f *fakeAgentBackend) RunAgent(ctx context.Context, req Request, emit EmitFunc, onInteract InteractFunc) error {
	if f.onRun != nil {
		return f.onRun(ctx, req, emit, onInteract)
	}
	return nil
}

//endregion -----------------------------------------------------------------
// region Switcher & ModelData Tests ----------------------------------------

// TestSwitcherRoutingAndModels verifies Switcher prefix dispatch, fallback defaults, and partial catalog aggregation.
// TestSwitcherRoutingAndModels 验证 Switcher 前缀分发、默认归属、部分错误汇总与 ACP 交互回调。
func TestSwitcherRoutingAndModels(t *testing.T) {
	sw := NewSwitcher()

	sw.RegisterStream("api", &fakeStreamBackend{
		models: []ModelInfo{{ID: "api:gemini:gemini-2.5-pro", NativeID: "gemini-2.5-pro", Kind: BackendAPI}},
		onCall: func(ctx context.Context, req Request, emit EmitFunc) error {
			return emit(ModelData{Kind: DataTextDelta, Text: "from-api"})
		},
	})
	sw.RegisterStream("gpt", &fakeStreamBackend{
		models: []ModelInfo{{ID: "gpt-5.4", NativeID: "gpt-5.4", Kind: BackendGPT}},
		onCall: func(ctx context.Context, req Request, emit EmitFunc) error {
			return emit(ModelData{Kind: DataTextDelta, Text: "from-gpt"})
		},
	})
	sw.RegisterStream("grok", &fakeStreamBackend{
		err: errors.New("offline"),
	})
	sw.RegisterAgent("acp", &fakeAgentBackend{
		models: []ModelInfo{{ID: "acp:agy:default", NativeID: "default", Kind: BackendACP}},
		onRun: func(ctx context.Context, req Request, emit EmitFunc, onInteract InteractFunc) error {
			decision, err := onInteract(ctx, InteractionRequest{Kind: InteractionPermission, Title: "run test"})
			if err != nil {
				return err
			}
			return emit(ModelData{Kind: DataTextDelta, Text: string(decision.Action)})
		},
	})

	// Models aggregates healthy backends while returning joined partial error.
	models, err := sw.Models(context.Background())
	if err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("expected partial offline error, got %v", err)
	}
	if len(models) != 3 {
		t.Fatalf("expected 3 models from healthy backends, got %d", len(models))
	}

	// Prefixed stream call -> api.
	var gotText string
	err = sw.Stream(context.Background(), Request{ModelID: "api:gemini:gemini-2.5-pro"}, func(d ModelData) error {
		gotText = d.Text
		return nil
	})
	if err != nil || gotText != "from-api" {
		t.Fatalf("api route got text=%q err=%v", gotText, err)
	}

	// Unprefixed model ID -> defaults to gpt.
	err = sw.Stream(context.Background(), Request{ModelID: "gpt-5.4"}, func(d ModelData) error {
		gotText = d.Text
		return nil
	})
	if err != nil || gotText != "from-gpt" {
		t.Fatalf("gpt default route got text=%q err=%v", gotText, err)
	}

	// Unregistered prefix -> ErrNotFound.
	err = sw.Stream(context.Background(), Request{ModelID: "unknown:m1"}, func(d ModelData) error { return nil })
	if !IsKind(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// ACP agent route forwards upward interaction callback.
	err = sw.RunAgent(
		context.Background(),
		Request{ModelID: "acp:agy:default"},
		func(d ModelData) error { gotText = d.Text; return nil },
		func(ctx context.Context, req InteractionRequest) (InteractionDecision, error) {
			return InteractionDecision{Action: ActionApprove}, nil
		},
	)
	if err != nil || gotText != string(ActionApprove) {
		t.Fatalf("acp route got text=%q err=%v", gotText, err)
	}
}

// TestUsageTokensAndNormalizeEffort verifies disjoint token accounting and effort alias normalization.
// TestUsageTokensAndNormalizeEffort 验证互不重叠的 Token 统计拆解与思考档位别名归一化。
func TestUsageTokensAndNormalizeEffort(t *testing.T) {
	writeTokens := 100
	u := Usage{
		InputTokens:      1000,
		CachedTokens:     300,
		OutputTokens:     250,
		ReasoningTokens:  80,
		CacheWriteTokens: &writeTokens,
	}
	tok := u.Tokens()
	if tok.Input != 600 || tok.Output != 250 || tok.CacheRead != 300 || tok.CacheWrite == nil || *tok.CacheWrite != 100 {
		t.Fatalf("unexpected disjoint tokens: %+v", tok)
	}
	if u.ContextSize() != 1250 {
		t.Fatalf("expected ContextSize=1250, got %d", u.ContextSize())
	}

	cases := []struct {
		raw  string
		want Effort
	}{
		{raw: "none", want: EffortOff},
		{raw: "OFF", want: EffortOff},
		{raw: "minimal", want: EffortMinimal},
		{raw: "Medium", want: EffortMedium},
		{raw: "xhigh", want: EffortXHigh},
		{raw: "max", want: EffortMax},
		{raw: "ultra", want: EffortDefault},
		{raw: "continuous", want: EffortDefault},
		{raw: "persistent", want: EffortDefault},
		{raw: "unknown", want: EffortDefault},
	}
	for _, tc := range cases {
		if got := NormalizeEffort(tc.raw); got != tc.want {
			t.Fatalf("NormalizeEffort(%q)=%q, want %q", tc.raw, got, tc.want)
		}
	}

	// Verify GPT-6.3 Astra builtin spec exposes only official 5-tier fixed reasoning efforts.
	astraSpec, ok := LookupBuiltinSpec("gpt-6.3-astra")
	if !ok {
		t.Fatalf("expected builtin spec for gpt-6.3-astra")
	}
	wantAstra := []string{"low", "medium", "high", "xhigh", "max"}
	if len(astraSpec.Efforts) != len(wantAstra) {
		t.Fatalf("gpt-6.3-astra efforts = %v, want %v", astraSpec.Efforts, wantAstra)
	}
	for i, w := range wantAstra {
		if astraSpec.Efforts[i] != w {
			t.Fatalf("gpt-6.3-astra efforts[%d] = %q, want %q", i, astraSpec.Efforts[i], w)
		}
	}

	// Verify ClampEffort snaps unsupported levels to the closest supported effort.
	carbonLevels := []Effort{EffortLow, EffortMedium, EffortHigh}
	if got := ClampEffort(EffortXHigh, carbonLevels); got != EffortHigh {
		t.Fatalf("ClampEffort(xhigh, carbon) = %q, want high", got)
	}
	if got := ClampEffort(EffortMax, carbonLevels); got != EffortHigh {
		t.Fatalf("ClampEffort(max, carbon) = %q, want high", got)
	}
	if got := ClampEffort(EffortOff, carbonLevels); got != EffortLow {
		t.Fatalf("ClampEffort(off, carbon) = %q, want low", got)
	}
}

//endregion -----------------------------------------------------------------
// region StreamEmitter Tests -----------------------------------------------

// TestStreamEmitterOrderingAndAutoClose verifies StreamEmitter lifecycle ordering and automatic block closing.
// TestStreamEmitterOrderingAndAutoClose 验证 StreamEmitter 事件顺序保障与未闭合块的自动收尾。
func TestStreamEmitterOrderingAndAutoClose(t *testing.T) {
	var events []ModelData
	em := NewEmitter("generativelanguage.googleapis.com", func(d ModelData) error {
		events = append(events, d)
		return nil
	})

	if err := em.PushReasoning("r1", "thinking..."); err != nil {
		t.Fatal(err)
	}
	if err := em.SealReasoning("r1", &ReasoningOpaque{Signature: "sig-xyz"}); err != nil {
		t.Fatal(err)
	}
	if err := em.PushText("t1", "Hello "); err != nil {
		t.Fatal(err)
	}
	if err := em.PushText("t1", "world"); err != nil {
		t.Fatal(err)
	}
	itemID, err := em.BeginToolCall("", "", "read_file")
	if err != nil {
		t.Fatal(err)
	}
	if err := em.PushToolArgs(itemID, `{"path":"main.go"}`); err != nil {
		t.Fatal(err)
	}
	em.SetUsage(Usage{InputTokens: 50, OutputTokens: 20})
	if err := em.Finish(FinishInfo{StopReason: "tool_calls"}); err != nil {
		t.Fatal(err)
	}

	wantKinds := []DataKind{
		DataStarted,
		DataReasonDelta,
		DataReasonDone,
		DataTextDelta,
		DataTextDelta,
		DataToolCallBegun,
		DataTextDone,
		DataToolCallDone,
		DataUsage,
		DataFinished,
	}
	if len(events) != len(wantKinds) {
		t.Fatalf("got %d events, want %d: %+v", len(events), len(wantKinds), events)
	}
	for i, want := range wantKinds {
		if events[i].Kind != want {
			t.Fatalf("event[%d]=%q, want %q", i, events[i].Kind, want)
		}
	}
	if events[2].Reasoning == nil || events[2].Reasoning.Origin != "generativelanguage.googleapis.com" {
		t.Fatalf("expected auto-stamped origin on sealed reasoning: %+v", events[2].Reasoning)
	}
	if events[6].Text != "Hello world" {
		t.Fatalf("expected auto-closed full text 'Hello world', got %q", events[6].Text)
	}
	if events[7].ToolCall == nil || events[7].ToolCall.ID == "" || events[7].ToolCall.Arguments != `{"path":"main.go"}` {
		t.Fatalf("unexpected finalized tool call: %+v", events[7].ToolCall)
	}
}

// TestStreamEmitterOneShotToolCall verifies one-shot tool calls get fallback IDs and preserve signatures.
// TestStreamEmitterOneShotToolCall 验证一次性工具调用自动补全兜底 call_id 并保留签名。
func TestStreamEmitterOneShotToolCall(t *testing.T) {
	var events []ModelData
	em := NewEmitter("generativelanguage.googleapis.com", func(d ModelData) error {
		events = append(events, d)
		return nil
	})

	if err := em.CompleteToolCall("", "", "list_dir", `{"path":"."}`, "gem-sig-1"); err != nil {
		t.Fatal(err)
	}
	if err := em.Finish(FinishInfo{StopReason: "stop"}); err != nil {
		t.Fatal(err)
	}

	var doneCall *ToolCall
	for _, ev := range events {
		if ev.Kind == DataToolCallDone {
			doneCall = ev.ToolCall
		}
	}
	if doneCall == nil || doneCall.ID == "" || doneCall.Signature != "gem-sig-1" || doneCall.Origin != "generativelanguage.googleapis.com" {
		t.Fatalf("unexpected one-shot tool call: %+v", doneCall)
	}
}

//endregion -----------------------------------------------------------------
// region Error & HTTP Tests ------------------------------------------------

// TestClassifyHTTPStatus verifies HTTP status and error body classification rules.
// TestClassifyHTTPStatus 验证 HTTP 状态码与上游报错正文的标准错误分类规则。
func TestClassifyHTTPStatus(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		wantKind  ErrorKind
		retryable bool
		wantSub   string
	}{
		{name: "auth_401", status: 401, body: `{"error":{"message":"bad key"}}`, wantKind: ErrAuth, retryable: false, wantSub: "bad key"},
		{name: "not_found", status: 404, body: `{"message":"model missing"}`, wantKind: ErrNotFound, retryable: false, wantSub: "model missing"},
		{name: "rate_limit", status: 429, body: `{"error":{"message":"too fast"}}`, wantKind: ErrRateLimit, retryable: true, wantSub: "too fast"},
		{name: "context_400", status: 400, body: `{"error":{"message":"maximum context length exceeded"}}`, wantKind: ErrContextLimit, retryable: false, wantSub: "context"},
		{name: "invalid_400", status: 400, body: `{"error":{"message":"missing field"}}`, wantKind: ErrInvalidRequest, retryable: false, wantSub: "missing field"},
		{name: "server_503", status: 503, body: `<html><body>503 Bad Gateway</body></html>`, wantKind: ErrProvider, retryable: true, wantSub: "HTML error page"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ClassifyHTTPStatus("gemini", tc.status, []byte(tc.body))
			if err.Kind != tc.wantKind || err.Retryable != tc.retryable {
				t.Fatalf("got kind=%q retryable=%v, want kind=%q retryable=%v", err.Kind, err.Retryable, tc.wantKind, tc.retryable)
			}
			if !strings.Contains(err.Message, tc.wantSub) {
				t.Fatalf("message %q does not contain %q", err.Message, tc.wantSub)
			}
		})
	}
}

// TestHTTPClientAndSanitizeHeaders verifies DoJSON decoding, retry classification, and header redaction.
// TestHTTPClientAndSanitizeHeaders 验证 HTTPClient 的 JSON 解码、限流归类与敏感请求头脱敏。
func TestHTTPClientAndSanitizeHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"value":"hello"}`))
		case "/fail":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
		}
	}))
	defer srv.Close()

	client := NewHTTPClient(HTTPConfig{IdleTimeout: 5 * time.Second})
	var dst struct {
		Value string `json:"value"`
	}
	if err := client.DoJSON(context.Background(), "test", http.MethodGet, srv.URL+"/ok", nil, nil, &dst); err != nil {
		t.Fatalf("DoJSON ok failed: %v", err)
	}
	if dst.Value != "hello" {
		t.Fatalf("unexpected decoded value: %q", dst.Value)
	}

	err := client.DoJSON(context.Background(), "test", http.MethodGet, srv.URL+"/fail", nil, nil, &dst)
	if !IsKind(err, ErrRateLimit) || !IsRetryable(err) {
		t.Fatalf("expected retryable ErrRateLimit, got %v", err)
	}

	rawHeaders := http.Header{
		"Authorization":  {"Bearer secret"},
		"X-Goog-Api-Key": {"secret-gem"},
		"Accept":         {"text/event-stream"},
	}
	clean := SanitizeHeaders(rawHeaders)
	if clean.Get("Authorization") != "[REDACTED]" || clean.Get("X-Goog-Api-Key") != "[REDACTED]" {
		t.Fatalf("secret headers were not redacted: %v", clean)
	}
	if clean.Get("Accept") != "text/event-stream" {
		t.Fatalf("non-secret header altered: %v", clean)
	}
}

//endregion -----------------------------------------------------------------
// region Discovery Tests ---------------------------------------------------

// TestLookupBuiltinSpecAndEnrich verifies embedded model_specs.json lookup, enrichment, and CatalogCache.
// TestLookupBuiltinSpecAndEnrich 验证内嵌模型规格查找、能力补全以及目录缓存过期控制。
func TestLookupBuiltinSpecAndEnrich(t *testing.T) {
	cases := []struct {
		id         string
		wantWindow int
	}{
		{id: "models/gemini-2.5-pro", wantWindow: 1048576},
		{id: "claude-sonnet-4-20250514", wantWindow: 200000},
		{id: "grok-4.7-latest", wantWindow: 500000},
		{id: "openai/gpt-5.4", wantWindow: 1050000},
	}

	for _, tc := range cases {
		spec, ok := LookupBuiltinSpec(tc.id)
		if !ok || spec.ContextWindow != tc.wantWindow {
			t.Fatalf("LookupBuiltinSpec(%q) = (%+v, %v), want window %d", tc.id, spec, ok, tc.wantWindow)
		}
	}

	enriched := EnrichModelInfo(ModelInfo{NativeID: "gemini-2.5-pro"})
	if enriched.Caps.ContextWindow != 1048576 || !enriched.Caps.Images || enriched.Caps.DefaultEffort != EffortMedium {
		t.Fatalf("unexpected enriched ModelInfo: %+v", enriched)
	}

	cache := NewCatalogCache(time.Minute)
	cache.Set("api", []ModelInfo{enriched})
	got, ok := cache.Lookup("api")
	if !ok || len(got) != 1 || got[0].NativeID != "gemini-2.5-pro" {
		t.Fatalf("unexpected cache hit: %+v ok=%v", got, ok)
	}
	cache.Invalidate("api")
	if _, ok := cache.Lookup("api"); ok {
		t.Fatal("expected cache miss after Invalidate")
	}
}

// TestDiscoverOpenAIAndGeminiModels verifies remote /models discovery for OpenAI and Gemini formats.
// TestDiscoverOpenAIAndGeminiModels 验证 OpenAI 兼容与原生 Gemini 两种格式的远端模型发现。
func TestDiscoverOpenAIAndGeminiModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/openai") {
			_, _ = w.Write([]byte(`{"data":[
				{"id":"gpt-5.4","context_window":1050000,"input_modalities":["text","image"],"reasoning_efforts":["low","high"],"default_reasoning_effort":"high"},
				{"id":"grok-4.7","api_backend":"responses","context_window":500000.0,"input_modalities":[{"type":"text"},{"type":"image"}],"reasoning_efforts":[{"effort":"low"},{"reasoning_effort":"medium"},{"level":"high"}],"default_reasoning_effort":{"effort":"medium"}},
				{"id":"grok-no-reason","supports_reasoning_effort":false,"reasoning_efforts":[{"effort":"high"}]}
			]}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[
			{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro","inputTokenLimit":1048576,"outputTokenLimit":65536,"supportedGenerationMethods":["generateContent"]},
			{"name":"models/text-embedding-004","displayName":"Embed","supportedGenerationMethods":["embedContent"]}
		]}`))
	}))
	defer srv.Close()

	hc := NewHTTPClient(HTTPConfig{})

	oai, err := DiscoverOpenAIModels(context.Background(), hc, "openai", srv.URL+"/openai", nil)
	if err != nil || len(oai) != 3 {
		t.Fatalf("unexpected OpenAI discovery: %+v err=%v", oai, err)
	}
	// Sorted alphabetically: gpt-5.4, grok-4.7, grok-no-reason
	if !oai[0].Images || oai[0].ContextWindow != 1050000 || len(oai[0].Efforts) != 2 {
		t.Fatalf("unexpected gpt-5.4 discovery: %+v", oai[0])
	}
	if oai[1].ID != "grok-4.7" || !oai[1].Images || oai[1].ContextWindow != 500000 || oai[1].APIBackend != "responses" ||
		len(oai[1].Efforts) != 3 || oai[1].DefaultEffort != EffortMedium {
		t.Fatalf("unexpected object-shaped grok-4.7 discovery: %+v", oai[1])
	}
	if oai[2].ID != "grok-no-reason" || len(oai[2].Efforts) != 0 || oai[2].ReasoningSupported == nil || *oai[2].ReasoningSupported {
		t.Fatalf("unexpected supports_reasoning_effort=false discovery: %+v", oai[2])
	}

	gem, err := DiscoverGeminiModels(context.Background(), hc, "gemini", srv.URL+"/gemini", nil)
	if err != nil || len(gem) != 1 || gem[0].ID != "gemini-2.5-pro" || gem[0].ContextWindow != 1048576 {
		t.Fatalf("unexpected Gemini discovery: %+v err=%v", gem, err)
	}
}

// TestSyncRemoteSpecsAndDiskCache verifies online spec syncing (nested OpenRouter reasoning.supported_efforts),
// TTL skipping, disk reload, and dot/hyphen alias lookup without touching external networks.
// TestSyncRemoteSpecsAndDiskCache 验证在线公开目录同步、本地磁盘缓存读写、TTL 跳过以及版本别名查找。
func TestSyncRemoteSpecsAndDiskCache(t *testing.T) {
	ClearRemoteSpecCache()
	t.Cleanup(ClearRemoteSpecCache)

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[
			{
				"id": "google/gemini-5-nova",
				"context_length": 2000000,
				"top_provider": {"max_completion_tokens": 65536},
				"architecture": {"input_modalities": ["text", "image"]},
				"reasoning": {"mandatory": true, "supported_efforts": ["high", "medium", "low"], "default_effort": "medium"}
			},
			{
				"id": "google/gemini-5-nova:batch",
				"context_length": 128000,
				"reasoning": {"supported_efforts": ["low"]}
			},
			{
				"id": "anthropic/claude-sonnet-4.9",
				"context_length": 1000000,
				"reasoning": {"supported_efforts": ["max", "high", "medium", "low", "none"], "default_effort": "high"}
			}
		]}`))
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "model-specs-cache.json")
	hc := NewHTTPClient(HTTPConfig{})

	// 1. First sync downloads from server, skips :batch variant, sorts efforts ascending, and persists cache file.
	count, updated, err := SyncRemoteSpecs(context.Background(), hc, srv.URL, cachePath, time.Hour, false)
	if err != nil || !updated || count != 2 || hits != 1 {
		t.Fatalf("first SyncRemoteSpecs = (count=%d, updated=%v, err=%v, hits=%d)", count, updated, err, hits)
	}

	nova, ok := LookupBuiltinSpec("gemini-5-nova")
	if !ok || nova.ContextWindow != 2000000 || nova.MaxOutput != 65536 || !nova.Images ||
		strings.Join(nova.Efforts, ",") != "low,medium,high" || nova.DefaultEffort != "medium" {
		t.Fatalf("unexpected synced gemini-5-nova spec: %+v ok=%v", nova, ok)
	}

	// Verify hyphenated Anthropic alias ("claude-sonnet-4-9") resolves dotted OpenRouter entry ("claude-sonnet-4.9").
	claude, ok := LookupBuiltinSpec("claude-sonnet-4-9")
	if !ok || strings.Join(claude.Efforts, ",") != "off,low,medium,high,max" || claude.DefaultEffort != "high" {
		t.Fatalf("unexpected synced claude-sonnet-4-9 alias spec: %+v ok=%v", claude, ok)
	}

	// 2. Second sync within TTL must skip network completely (hits stays 1).
	count2, updated2, err := SyncRemoteSpecs(context.Background(), hc, srv.URL, cachePath, time.Hour, false)
	if err != nil || updated2 || count2 != 2 || hits != 1 {
		t.Fatalf("TTL SyncRemoteSpecs = (count=%d, updated=%v, err=%v, hits=%d)", count2, updated2, err, hits)
	}

	// 3. Clearing memory and reloading purely from disk restores specs with zero network calls.
	ClearRemoteSpecCache()
	if _, ok := LookupBuiltinSpec("gemini-5-nova"); ok {
		t.Fatal("expected cache miss after ClearRemoteSpecCache")
	}
	ts, loaded, err := LoadSpecCache(cachePath)
	if err != nil || loaded != 2 || ts.IsZero() {
		t.Fatalf("LoadSpecCache = (ts=%v, loaded=%d, err=%v)", ts, loaded, err)
	}
	if got, ok := LookupBuiltinSpec("gemini-5-nova"); !ok || got.ContextWindow != 2000000 {
		t.Fatalf("LookupBuiltinSpec after disk reload = (%+v, %v)", got, ok)
	}
}

//endregion -----------------------------------------------------------------
// region Handoff Tests -----------------------------------------------------

// TestSanitizeHistoryAndParseDataURL verifies same-origin opaque preservation and cross-origin handoff scrubbing.
// TestSanitizeHistoryAndParseDataURL 验证同源思考回放保留、跨源清理与图片占位替换。
func TestSanitizeHistoryAndParseDataURL(t *testing.T) {
	imgBytes := []byte("fake-png")
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imgBytes)

	mime, decoded, ok := ParseDataURL(dataURL)
	if !ok || mime != "image/png" || !bytes.Equal(decoded, imgBytes) {
		t.Fatalf("ParseDataURL failed: ok=%v mime=%q data=%q", ok, mime, decoded)
	}

	history := []Message{
		{
			Role: RoleUser,
			Parts: []Part{
				{Kind: PartImage, Image: &ImagePart{DataURL: dataURL, MimeType: "image/png", Data: imgBytes}},
			},
		},
		{
			Role: RoleAssistant,
			Parts: []Part{
				{Kind: PartReasoning, Reasoning: &ReasoningPart{
					Text:   "",
					Opaque: &ReasoningOpaque{Origin: "generativelanguage.googleapis.com", Signature: "gem-sig"},
				}},
				{Kind: PartToolCall, ToolCall: &ToolCall{
					ID:        "c1",
					Name:      "read_file",
					Arguments: `{"path":"a.go"}`,
					Signature: "gem-call-sig",
					Origin:    "generativelanguage.googleapis.com",
				}},
			},
		},
	}

	// Same origin + images supported -> preserves opaque reasoning & call signature.
	same := SanitizeHistory(history, "generativelanguage.googleapis.com", Capabilities{Images: true})
	if len(same[1].Parts) != 2 || same[1].Parts[0].Reasoning.Opaque == nil || same[1].Parts[1].ToolCall.Signature != "gem-call-sig" {
		t.Fatalf("same-origin handoff unexpectedly stripped fields: %+v", same[1].Parts)
	}

	// Cross origin + no images -> drops empty foreign reasoning, strips call signature, replaces image.
	cross := SanitizeHistory(history, "api.openai.com", Capabilities{Images: false})
	if cross[0].Parts[0].Kind != PartText || !strings.Contains(cross[0].Parts[0].Text, "image omitted") {
		t.Fatalf("expected omitted image placeholder: %+v", cross[0].Parts)
	}
	if len(cross[1].Parts) != 1 || cross[1].Parts[0].ToolCall.Signature != "" {
		t.Fatalf("expected foreign reasoning dropped and call signature cleared: %+v", cross[1].Parts)
	}
}

//endregion -----------------------------------------------------------------
// region SecretBox Tests ---------------------------------------------------

// TestSecretBoxRoundTripAndTamper verifies AES-256-GCM sealing, disk reload, and AAD tamper detection.
// TestSecretBoxRoundTripAndTamper 验证 SecretBox 加解密、磁盘重载以及用途/密文篡改拦截。
func TestSecretBoxRoundTripAndTamper(t *testing.T) {
	root := t.TempDir()

	box1, err := NewSecretBox(root)
	if err != nil {
		t.Fatalf("NewSecretBox create: %v", err)
	}
	defer box1.Close()

	sealed, err := box1.SealString("demo-key-value", "api:gemini")
	if err != nil {
		t.Fatalf("SealString: %v", err)
	}

	// Reloading from disk recovers the exact same wrapped master key.
	box2, err := NewSecretBox(root)
	if err != nil {
		t.Fatalf("NewSecretBox reload: %v", err)
	}
	defer box2.Close()

	plain, err := box2.UnsealString(sealed, "api:gemini")
	if err != nil || plain != "demo-key-value" {
		t.Fatalf("UnsealString got %q err=%v", plain, err)
	}

	// Wrong purpose fails GCM authentication.
	if _, err := box2.UnsealString(sealed, "api:openai"); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("expected ErrSecretDecrypt on wrong purpose, got %v", err)
	}

	// Bit flip in ciphertext fails authentication.
	rawBlob, _ := base64.StdEncoding.DecodeString(sealed)
	rawBlob[len(rawBlob)-1] ^= 0xFF
	if _, err := box2.Unseal(rawBlob, "api:gemini"); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("expected ErrSecretDecrypt on tampered blob, got %v", err)
	}

	// Different master key fails authentication.
	var otherKey [32]byte
	otherKey[0] = 0x42
	otherBox := NewSecretBoxWithKey(otherKey)
	if _, err := otherBox.UnsealString(sealed, "api:gemini"); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("expected ErrSecretDecrypt on wrong master key, got %v", err)
	}
}

//endregion -----------------------------------------------------------------
// region JSON-RPC Tests ----------------------------------------------------

// TestRPCClientBidirectional verifies bidirectional JSON-RPC 2.0 calls, notifications, and reverse requests.
// TestRPCClientBidirectional 验证 stdio 双向 JSON-RPC 2.0 请求、单向通知与反向回调往返。
func TestRPCClientBidirectional(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	var (
		notifMu sync.Mutex
		notifs  []string
	)
	client := NewRPCClient(
		s2cR,
		c2sW,
		func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method == "session/request_permission" {
				return map[string]string{"outcome": "approved"}, nil
			}
			return nil, &RPCError{Code: -32601, Message: "unknown"}
		},
		func(method string, params json.RawMessage) {
			notifMu.Lock()
			notifs = append(notifs, method)
			notifMu.Unlock()
		},
	)

	// Fake peer server goroutine.
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		defer func() { _ = s2cW.Close() }()

		dec := json.NewDecoder(c2sR)
		enc := json.NewEncoder(s2cW)

		for {
			var msg rpcInboundMsg
			if err := dec.Decode(&msg); err != nil {
				return
			}
			if msg.Method == "initialize" {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]string{"kind": "ready"}})
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 99, "method": "session/request_permission", "params": map[string]string{"cmd": "go test"}})
				// Wait for client's reply to reverse request id=99.
				var revReply rpcInboundMsg
				if err := dec.Decode(&revReply); err != nil {
					return
				}
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"ok": true, "perm": revReply.Result}})
			} else if msg.Method == "boom" {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32001, "message": "failed"}})
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var initRes struct {
		OK   bool `json:"ok"`
		Perm struct {
			Outcome string `json:"outcome"`
		} `json:"perm"`
	}
	if err := client.Call(ctx, "initialize", map[string]string{"client": "wittycode"}, &initRes); err != nil {
		t.Fatalf("Call initialize failed: %v", err)
	}
	if !initRes.OK || initRes.Perm.Outcome != "approved" {
		t.Fatalf("unexpected initialize result: %+v", initRes)
	}

	var rpcErr *RPCError
	err := client.Call(ctx, "boom", nil, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32001 {
		t.Fatalf("expected RPCError -32001, got %v", err)
	}

	_ = c2sW.Close()
	if err := client.Close(); err != nil {
		t.Fatalf("RPCClient.Close: %v", err)
	}
	<-peerDone

	notifMu.Lock()
	defer notifMu.Unlock()
	if len(notifs) != 1 || notifs[0] != "session/update" {
		t.Fatalf("unexpected notifications: %v", notifs)
	}
}

// TestFactorySuffixAndPrefixConsensusSpecLookup verifies -fast/-ultrafast stripping, prefix-consensus matching,
// and exclusion of openrouter/auto meta-routers from LookupBuiltinSpec.
// TestFactorySuffixAndPrefixConsensusSpecLookup 验证 -fast/-ultrafast 后缀剥离、安全前缀一致匹配与过滤 openrouter/auto 路由项。
func TestFactorySuffixAndPrefixConsensusSpecLookup(t *testing.T) {
	ClearRemoteSpecCache()
	t.Cleanup(ClearRemoteSpecCache)

	raw := openAIModelsResp{
		Data: []struct {
			ID                 string                 `json:"id"`
			Model              string                 `json:"model"`
			Slug               string                 `json:"slug"`
			DisplayName        string                 `json:"display_name"`
			DisplayNameCamel   string                 `json:"displayName"`
			Name               string                 `json:"name"`
			APIBackend         string                 `json:"api_backend"`
			APIBackendCamel    string                 `json:"apiBackend"`
			Backend            string                 `json:"backend"`
			ContextWindow      flexInt                `json:"context_window"`
			ContextWindowC     flexInt                `json:"contextWindow"`
			ContextLength      flexInt                `json:"context_length"`
			MaxContextWindow   flexInt                `json:"max_context_window"`
			MaxOutput          flexInt                `json:"max_output_tokens"`
			MaxOutputCamel     flexInt                `json:"maxOutputTokens"`
			MaxCompletion      flexInt                `json:"max_completion_tokens"`
			SupportsImages     *bool                  `json:"supports_images"`
			SupportsTools      *bool                  `json:"supports_tools"`
			SupportsReasoning  *bool                  `json:"supports_reasoning_effort"`
			SupportsReasoningC *bool                  `json:"supportsReasoningEffort"`
			Modalities         json.RawMessage        `json:"input_modalities"`
			ModalitiesCamel    json.RawMessage        `json:"inputModalities"`
			Efforts            json.RawMessage        `json:"reasoning_efforts"`
			EffortsCamel       json.RawMessage        `json:"reasoningEfforts"`
			SupportedLevels    json.RawMessage        `json:"supported_reasoning_levels"`
			SupportedEfforts   json.RawMessage        `json:"supported_reasoning_efforts"`
			DefaultEffort      json.RawMessage        `json:"default_reasoning_effort"`
			DefaultEffortCamel json.RawMessage        `json:"defaultReasoningEffort"`
			DefaultLevel       json.RawMessage        `json:"default_reasoning_level"`
			Reasoning          *openAIReasoningObj    `json:"reasoning"`
			TopProvider        *openAITopProviderObj  `json:"top_provider"`
			Architecture       *openAIArchitectureObj `json:"architecture"`
		}{
			{ID: "openrouter/auto", ContextLength: 2000000},
			{ID: "qwen/qwen3.8-max-0902", ContextLength: 1000000},
			{ID: "qwen/qwen3.8-max-prime", ContextLength: 1000000},
			{ID: "mistralai/mistral-large-4-0", ContextLength: 1048576},
			{ID: "openai/gpt-6.2-sol", ContextLength: 1050000},
			{ID: "vendor/conflict-1-mini", ContextLength: 128000},
			{ID: "vendor/conflict-1-pro", ContextLength: 1000000},
		},
	}

	specs := extractRemoteSpecs(raw)
	if _, hasAuto := specs["auto"]; hasAuto {
		t.Fatalf("openrouter/auto must not be stored under bare key 'auto'")
	}

	remoteSpecsMu.Lock()
	remoteSpecsMap = specs
	remoteSpecsMu.Unlock()

	// 1. -fast and -ultrafast variants match canonical base model window.
	if sp, ok := LookupBuiltinSpec("gpt-6.2-sol-ultrafast"); !ok || sp.ContextWindow != 1050000 {
		t.Fatalf("gpt-6.2-sol-ultrafast = (%+v, %v), want 1050000", sp, ok)
	}
	if sp, ok := LookupBuiltinSpec("claude-opus-4-6-fast"); !ok || sp.ContextWindow != 200000 {
		t.Fatalf("claude-opus-4-6-fast = (%+v, %v), want 200000", sp, ok)
	}

	// 2. Consensus prefix fallback matches agreed catalog slugs.
	if sp, ok := LookupBuiltinSpec("qwen3.8-max"); !ok || sp.ContextWindow != 1000000 {
		t.Fatalf("qwen3.8-max = (%+v, %v), want 1000000", sp, ok)
	}
	if sp, ok := LookupBuiltinSpec("mistral-large-4"); !ok || sp.ContextWindow != 1048576 {
		t.Fatalf("mistral-large-4 = (%+v, %v), want 1048576", sp, ok)
	}

	// 3. Conflicting prefix windows refuse to guess, and bare "auto" never matches.
	if _, ok := LookupBuiltinSpec("conflict-1"); ok {
		t.Fatalf("expected conflict-1 with divergent windows to be rejected")
	}
	if _, ok := LookupBuiltinSpec("auto"); ok {
		t.Fatalf("expected bare 'auto' to return false")
	}
}

// TestSecretBoxLegacyMigrationAndConcurrentInit verifies legacy KEK v1 master.key blobs migrate transparently to KEK v2
// and concurrent NewSecretBox calls on a fresh directory all derive the exact same master key.
// TestSecretBoxLegacyMigrationAndConcurrentInit 验证旧版 KEK v1 主密钥可无感升级至 KEK v2，且并发初始化绝不互相覆盖主密钥。
func TestSecretBoxLegacyMigrationAndConcurrentInit(t *testing.T) {
	// 1. Seed a legacy v1 master.key sealed with deriveLegacyHostWrapKey.
	migDir := t.TempDir()
	absMig, err := filepath.Abs(migDir)
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	kekV1, err := deriveLegacyHostWrapKey(absMig)
	if err != nil {
		t.Fatalf("deriveLegacyHostWrapKey: %v", err)
	}
	var legacyMaster [aes256KeySize]byte
	for i := range legacyMaster {
		legacyMaster[i] = byte(i + 17)
	}
	legacyBlob, err := sealAESGCM(kekV1, legacyMaster[:], masterKeyWrapPurpose)
	if err != nil {
		t.Fatalf("seal v1 master: %v", err)
	}
	keyPath := filepath.Join(absMig, masterKeyFileName)
	if err := os.WriteFile(keyPath, legacyBlob, 0o600); err != nil {
		t.Fatalf("write legacy master.key: %v", err)
	}

	box1, err := NewSecretBox(migDir)
	if err != nil {
		t.Fatalf("NewSecretBox migrating v1: %v", err)
	}
	if !bytes.Equal(box1.masterKey[:], legacyMaster[:]) {
		t.Fatalf("migrated master key mismatch")
	}
	// Verify master.key on disk was re-sealed under KEK v2.
	migratedDisk, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read migrated master.key: %v", err)
	}
	kekV2, err := deriveHostWrapKey(absMig)
	if err != nil {
		t.Fatalf("deriveHostWrapKey: %v", err)
	}
	if raw, err := unsealAESGCM(kekV2, migratedDisk, masterKeyWrapPurposeV2); err != nil || !bytes.Equal(raw, legacyMaster[:]) {
		t.Fatalf("expected master.key re-sealed with KEK v2, got err=%v", err)
	}

	// 2. Concurrent initialization on a fresh directory must converge on a single master key.
	raceDir := t.TempDir()
	const workers = 12
	boxes := make([]*SecretBox, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			boxes[idx], errs[idx] = NewSecretBox(raceDir)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d NewSecretBox error: %v", i, errs[i])
		}
		if !bytes.Equal(boxes[i].masterKey[:], boxes[0].masterKey[:]) {
			t.Fatalf("worker %d observed diverged master key", i)
		}
	}
}

// TestProxyFuncFromSetting verifies core.Settings.Proxy routing (direct, manual URL with loopback bypass, and system fallback).
// TestProxyFuncFromSetting 验证 core.Settings.Proxy 代理路由支持直连、手动代理（自动绕过回环地址）及系统默认回退。
func TestProxyFuncFromSetting(t *testing.T) {
	remoteReq, _ := http.NewRequest(http.MethodGet, "https://api.openai.com/v1/models", nil)
	localReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:18473/api/call", nil)

	directFn := ProxyFuncFromSetting("none")
	if u, err := directFn(remoteReq); err != nil || u != nil {
		t.Fatalf("ProxyFuncFromSetting(none) = (%v, %v), want (nil, nil)", u, err)
	}

	manualFn := ProxyFuncFromSetting("127.0.0.1:7890")
	if u, err := manualFn(remoteReq); err != nil || u == nil || u.String() != "http://127.0.0.1:7890" {
		t.Fatalf("ProxyFuncFromSetting(manual) remote = (%v, %v), want http://127.0.0.1:7890", u, err)
	}
	if u, err := manualFn(localReq); err != nil || u != nil {
		t.Fatalf("ProxyFuncFromSetting(manual) loopback = (%v, %v), want (nil, nil)", u, err)
	}
}

// TestRPCClientReverseHandlerNullAndFalsyResults verifies JSON-RPC 2.0 compliance when reverse handlers return nil, false, or 0.
// TestRPCClientReverseHandlerNullAndFalsyResults 验证反向 JSON-RPC 处理器返回 nil/false/0 时仍严格输出 "result" 字段而非省略。
func TestRPCClientReverseHandlerNullAndFalsyResults(t *testing.T) {
	peerR, clientW := io.Pipe()
	clientR, peerW := io.Pipe()
	defer func() {
		_ = peerR.Close()
		_ = peerW.Close()
	}()

	cli := NewRPCClient(clientR, clientW, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		switch method {
		case "ret_nil":
			return nil, nil
		case "ret_false":
			return false, nil
		case "ret_zero":
			return 0, nil
		default:
			return nil, &RPCError{Code: -32601, Message: "not found"}
		}
	}, nil)
	defer func() { _ = cli.Close() }()

	dec := json.NewDecoder(peerR)
	cases := []struct {
		id     int
		method string
		want   string
	}{
		{1, "ret_nil", "null"},
		{2, "ret_false", "false"},
		{3, "ret_zero", "0"},
	}
	for _, tc := range cases {
		req := `{"jsonrpc":"2.0","id":` + string(rune('0'+tc.id)) + `,"method":"` + tc.method + `","params":{}}` + "\n"
		if _, err := peerW.Write([]byte(req)); err != nil {
			t.Fatalf("write %s: %v", tc.method, err)
		}
		var resp map[string]json.RawMessage
		if err := dec.Decode(&resp); err != nil {
			t.Fatalf("decode %s response: %v", tc.method, err)
		}
		rawRes, ok := resp["result"]
		if !ok || strings.TrimSpace(string(rawRes)) != tc.want {
			t.Fatalf("method %s response = %v, want explicit \"result\": %s", tc.method, resp, tc.want)
		}
	}
}

// TestImagePartMarshalJSONDedupAndIntegrity verifies redundant DataURL omission while preserving mismatched or DataURL-only images losslessly.
// TestImagePartMarshalJSONDedupAndIntegrity 验证同内容图片落盘去重省去冗余 DataURL，同时在 DataURL 与 Data 不一致或仅含 DataURL 时零丢字段。
func TestImagePartMarshalJSONDedupAndIntegrity(t *testing.T) {
	rawA := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4, 5}
	rawB := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 9, 8, 7, 6, 5}
	urlA := "data:image/png;base64,iVBORw0KGgoBAgMEBQ=="
	urlB := "data:image/png;base64,iVBORw0KGgoJCAcGBQ=="

	// 1. Exact duplicate Data + DataURL omits DataURL in JSON output.
	same := ImagePart{MimeType: "image/png", Data: rawA, DataURL: urlA}
	encSame, err := json.Marshal(same)
	if err != nil {
		t.Fatalf("marshal same: %v", err)
	}
	if strings.Contains(string(encSame), urlA) {
		t.Fatalf("expected redundant DataURL omitted, got %s", string(encSame))
	}
	var decSame ImagePart
	if err := json.Unmarshal(encSame, &decSame); err != nil {
		t.Fatalf("unmarshal same: %v", err)
	}
	if decSame.MimeType != "image/png" || string(decSame.Data) != string(rawA) {
		t.Fatalf("round-trip same mismatch: %+v", decSame)
	}

	// 2. Same-length mismatched Data vs DataURL MUST retain both fields losslessly.
	mismatch := ImagePart{MimeType: "image/png", Data: rawA, DataURL: urlB}
	encMis, err := json.Marshal(mismatch)
	if err != nil {
		t.Fatalf("marshal mismatch: %v", err)
	}
	var decMis ImagePart
	if err := json.Unmarshal(encMis, &decMis); err != nil {
		t.Fatalf("unmarshal mismatch: %v", err)
	}
	if decMis.DataURL != urlB || string(decMis.Data) != string(rawA) {
		t.Fatalf("mismatched ImagePart lost field: got %+v", decMis)
	}

	// 3. DataURL-only ImagePart MUST retain DataURL losslessly.
	urlOnly := ImagePart{MimeType: "image/png", DataURL: urlA}
	encOnly, err := json.Marshal(urlOnly)
	if err != nil {
		t.Fatalf("marshal urlOnly: %v", err)
	}
	var decOnly ImagePart
	if err := json.Unmarshal(encOnly, &decOnly); err != nil {
		t.Fatalf("unmarshal urlOnly: %v", err)
	}
	if decOnly.DataURL != urlA || decOnly.MimeType != "image/png" {
		t.Fatalf("url-only ImagePart lost field: got %+v", decOnly)
	}
	_ = rawB
}

//endregion -----------------------------------------------------------------

// TestStepDeltaContract ensures that only an opted-in sink can suppress accumulated Done text.
// TestStepDeltaContract 验证只有明确接管增量的调用方才会省去结束帧全文。
func TestStepDeltaContract(t *testing.T) {
	for _, deltas := range []bool{false, true} {
		ctx := t.Context()
		if deltas {
			ctx = WithDeltaSink(ctx)
		}
		var seen []ModelData
		em := NewStreamEmitter(ctx, "test", func(d ModelData) error { seen = append(seen, d); return nil })
		if err := em.PushReasoning("r", "分析"); err != nil {
			t.Fatal(err)
		}
		if err := em.PushText("t", "正文"); err != nil {
			t.Fatal(err)
		}
		if deltas && (em.texts["t"].buf.Len() != 0 || em.reasons["r"].buf.Len() != 0) {
			t.Fatal("duplicate decoder buffer")
		}
		if err := em.SealReasoning("r", &ReasoningOpaque{Signature: "signature"}); err != nil {
			t.Fatal(err)
		}
		if err := em.Finish(FinishInfo{StopReason: "stop"}); err != nil {
			t.Fatal(err)
		}
		ends := 0
		for _, d := range seen {
			if d.Kind != DataTextDone && d.Kind != DataReasonDone {
				continue
			}
			ends++
			want := "正文"
			if d.Kind == DataReasonDone {
				want = "分析"
				if d.Reasoning == nil || d.Reasoning.Signature != "signature" {
					t.Fatal("lost signature")
				}
			}
			if deltas {
				want = ""
			}
			if d.Text != want {
				t.Fatal(deltas, d.Kind, d.Text)
			}
		}
		if ends != 2 {
			t.Fatal(ends)
		}
	}
}
