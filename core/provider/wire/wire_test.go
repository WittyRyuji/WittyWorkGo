/*
    WITTYCODE APPLICATION

	Consolidated unit tests for all three stateless HTTP wire codecs

    File    : core/provider/wire/wire_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/21 - 21:00
	Note	: Covers OpenAI Responses, Chat Completions, and Google Gemini SSE.
*/

package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wittycode/core/provider"
)

// region Test Helpers ------------------------------------------------------

// collectStream runs a streaming callback and returns all emitted ModelData items.
// collectStream 执行流式解码并返回收集到的全部统一 ModelData 切片。
func collectStream(t *testing.T, fn func(emit provider.EmitFunc) error) ([]provider.ModelData, error) {
	t.Helper()
	var items []provider.ModelData
	err := fn(func(d provider.ModelData) error {
		items = append(items, d)
		return nil
	})
	return items, err
}

//endregion -----------------------------------------------------------------
// region OpenAI Responses Tests --------------------------------------------

// TestResponsesEncodeAndStream verifies Responses request shaping, origin-gated replay, and SSE decoding.
// TestResponsesEncodeAndStream 验证 Responses 请求塑形、同源密文回放与完整 SSE 解码。
func TestResponsesEncodeAndStream(t *testing.T) {
	var capturedBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: response.created`,
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			``,
			`data: {"type":"response.reasoning_summary_text.delta","item_id":"rsn_1","delta":"thinking..."}`,
			``,
			`data: {"type":"response.output_item.done","item":{"id":"rsn_1","type":"reasoning","encrypted_content":"enc_abc"}}`,
			``,
			`data: {"type":"response.output_text.delta","item_id":"msg_1","delta":"Hel"}`,
			``,
			`data: {"type":"response.output_text.delta","item_id":"msg_1","delta":"lo"}`,
			``,
			`data: {"type":"response.output_text.done","item_id":"msg_1"}`,
			``,
			`data: {"type":"response.output_item.added","item":{"id":"fc_1","type":"function_call","call_id":"call_42","name":"read_file"}}`,
			``,
			`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"path\":"}`,
			``,
			`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"\"a.go\"}"}`,
			``,
			`data: {"type":"response.output_item.done","item":{"id":"fc_1","type":"function_call","call_id":"call_42","name":"read_file","arguments":"{\"path\":\"a.go\"}"}}`,
			``,
			`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":100,"output_tokens":30,"input_tokens_details":{"cached_tokens":20},"output_tokens_details":{"reasoning_tokens":10}}}}`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	httpClient := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
	req := provider.Request{
		Instructions: "be helpful",
		SessionID:    "sess_9",
		ServiceTier:  "priority",
		Effort:       provider.EffortOff,
		Shape:        provider.DefaultShape(),
		Tools: []provider.ToolDecl{{
			Name:        "read_file",
			Description: "read a file",
			Parameters:  json.RawMessage(`{"type":"object"}`),
		}},
		Messages: []provider.Message{
			{
				Role: provider.RoleAssistant,
				Parts: []provider.Part{
					{
						Kind: provider.PartReasoning,
						Reasoning: &provider.ReasoningPart{
							Text: "old thought",
							Opaque: &provider.ReasoningOpaque{
								Origin:           "api.openai.com",
								EncryptedContent: "enc_same_origin",
							},
						},
					},
					{
						Kind: provider.PartReasoning,
						Reasoning: &provider.ReasoningPart{
							Text: "foreign thought",
							Opaque: &provider.ReasoningOpaque{
								Origin:           "other.vendor.com",
								EncryptedContent: "enc_foreign",
							},
						},
					},
				},
			},
			{
				Role:  provider.RoleUser,
				Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}},
			},
		},
	}

	opts := Options{
		ProviderName:     "openai",
		BaseURL:          srv.URL + "/v1",
		NativeModel:      "gpt-5.4",
		Origin:           "api.openai.com",
		StripCacheKey:    true,
		StripServiceTier: true,
		SendNoneEffort:   true,
		ExtraArgs:        json.RawMessage(`{"temperature":0.2}`),
	}

	events, err := collectStream(t, func(emit provider.EmitFunc) error {
		return StreamResponses(context.Background(), httpClient, opts, req, emit)
	})
	if err != nil {
		t.Fatalf("StreamResponses error = %v", err)
	}

	// Verify request payload shaping.
	bodyStr := string(capturedBody)
	if !strings.Contains(bodyStr, `"enc_same_origin"`) {
		t.Fatalf("expected same-origin encrypted reasoning to replay: %s", bodyStr)
	}
	if strings.Contains(bodyStr, `"enc_foreign"`) {
		t.Fatalf("foreign encrypted reasoning must not replay: %s", bodyStr)
	}
	if strings.Contains(bodyStr, `"service_tier"`) || strings.Contains(bodyStr, `"prompt_cache_key"`) {
		t.Fatalf("stripped fields leaked into payload: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, `"effort":"none"`) || !strings.Contains(bodyStr, `"temperature":0.2`) {
		t.Fatalf("expected effort=none and extraArgs merge: %s", bodyStr)
	}

	// Verify unsupported third-party effort modes (continuous/persistent/ultra) are never emitted onto Responses API payloads.
	for _, bad := range []provider.Effort{"continuous", "persistent", "ultra"} {
		rawBody, encErr := EncodeResponsesRequest(Options{
			ProviderName: "gpt",
			BaseURL:      "https://api.openai.com/v1",
			NativeModel:  "gpt-6.3-astra",
		}, provider.Request{
			Effort:   bad,
			Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "ping"}}}},
		})
		if encErr != nil {
			t.Fatalf("EncodeResponsesRequest(%q) error = %v", bad, encErr)
		}
		if strings.Contains(string(rawBody), string(bad)) {
			t.Fatalf("unsupported effort %q leaked into Responses payload: %s", bad, string(rawBody))
		}
	}
	maxBody, encErr := EncodeResponsesRequest(Options{
		ProviderName: "gpt",
		BaseURL:      "https://api.openai.com/v1",
		NativeModel:  "gpt-6.3-astra",
	}, provider.Request{
		Effort:   provider.EffortMax,
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "ping"}}}},
	})
	if encErr != nil || !strings.Contains(string(maxBody), `"effort":"max"`) {
		t.Fatalf("expected valid max effort preserved, err=%v body=%s", encErr, string(maxBody))
	}

	// Verify emitted normalized ModelData sequence.
	var sawReasonSig, sawText, sawTool, sawUsage, sawFinish bool
	for _, ev := range events {
		switch ev.Kind {
		case provider.DataReasonDone:
			if ev.Reasoning != nil && ev.Reasoning.EncryptedContent == "enc_abc" && ev.Reasoning.Origin == "api.openai.com" {
				sawReasonSig = true
			}
		case provider.DataTextDone:
			if ev.Text == "Hello" {
				sawText = true
			}
		case provider.DataToolCallDone:
			if ev.ToolCall != nil && ev.ToolCall.ID == "call_42" && ev.ToolCall.Name == "read_file" && ev.ToolCall.Arguments == `{"path":"a.go"}` {
				sawTool = true
			}
		case provider.DataUsage:
			if ev.Usage != nil && ev.Usage.InputTokens == 100 && ev.Usage.CachedTokens == 20 && ev.Usage.ReasoningTokens == 10 {
				sawUsage = true
			}
		case provider.DataFinished:
			if ev.Finish != nil && ev.Finish.ResponseID == "resp_1" {
				sawFinish = true
			}
		}
	}
	if !sawReasonSig || !sawText || !sawTool || !sawUsage || !sawFinish {
		t.Fatalf("missing expected events: reason=%v text=%v tool=%v usage=%v finish=%v", sawReasonSig, sawText, sawTool, sawUsage, sawFinish)
	}
}

//endregion -----------------------------------------------------------------
// region Chat Completions Tests --------------------------------------------

// TestChatStream verifies reasoning_content, incremental indexed tool calls, and final usage chunks.
// TestChatStream 验证 Chat Completions 的思考文本、按索引拼接工具调用与末尾用量统计。
func TestChatStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`data: {"id":"chat_1","choices":[{"delta":{"reasoning_content":"step 1"}}]}`,
			``,
			`data: {"id":"chat_1","choices":[{"delta":{"content":"Answer"}}]}`,
			``,
			`data: {"id":"chat_1","choices":[{"delta":{"tool_calls":[{"index":0,"id":"tc_1","function":{"name":"run_cmd","arguments":"{\"cmd\":"}}]}}]}`,
			``,
			`data: {"id":"chat_1","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"go test\"}"}}]},"finish_reason":"tool_calls"}]}`,
			``,
			`data: {"id":"chat_1","choices":[],"usage":{"prompt_tokens":50,"completion_tokens":12,"prompt_tokens_details":{"cached_tokens":10}}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	client := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
	events, err := collectStream(t, func(emit provider.EmitFunc) error {
		return StreamChat(context.Background(), client, Options{
			ProviderName: "deepseek",
			BaseURL:      srv.URL + "/v1",
			NativeModel:  "deepseek-reasoner",
		}, provider.Request{
			Instructions: "sys prompt",
			Effort:       provider.EffortHigh,
			Messages:     []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "go"}}}},
		}, emit)
	})
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}

	var gotReason, gotText, gotTool, gotStop string
	for _, ev := range events {
		switch ev.Kind {
		case provider.DataReasonDone:
			gotReason = ev.Text
		case provider.DataTextDone:
			gotText = ev.Text
		case provider.DataToolCallDone:
			gotTool = ev.ToolCall.ID + ":" + ev.ToolCall.Name + ":" + ev.ToolCall.Arguments
		case provider.DataFinished:
			gotStop = ev.Finish.StopReason
		}
	}
	if gotReason != "step 1" || gotText != "Answer" || gotTool != `tc_1:run_cmd:{"cmd":"go test"}` || gotStop != "tool_calls" {
		t.Fatalf("unexpected chat output: reason=%q text=%q tool=%q stop=%q", gotReason, gotText, gotTool, gotStop)
	}
}

//endregion -----------------------------------------------------------------
// region Google Gemini Native REST/SSE Tests -------------------------------

// TestGeminiEncodeAndStream verifies native Gemini REST/SSE streaming, ThoughtSignature round-trip, and fallback call IDs.
// TestGeminiEncodeAndStream 验证原生 Gemini SSE 流式解码、ThoughtSignature 往返透传与工具兜底编号。
func TestGeminiEncodeAndStream(t *testing.T) {
	var capturedPath, capturedQuery string
	var capturedBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedQuery = r.URL.RawQuery
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`data: {"responseId":"gem_resp_1","candidates":[{"content":{"parts":[{"thought":true,"text":"analyzing...","thoughtSignature":"tsig_reason_1"}]}}]}`,
			``,
			`data: {"responseId":"gem_resp_1","candidates":[{"content":{"parts":[{"text":"Checking file."}]}}]}`,
			``,
			`data: {"responseId":"gem_resp_1","candidates":[{"content":{"parts":[{"thoughtSignature":"tsig_fc_1","functionCall":{"name":"read_file","args":{"path":"main.go"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":200,"cachedContentTokenCount":80,"candidatesTokenCount":40,"thoughtsTokenCount":25}}`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	client := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
	req := provider.Request{
		Instructions: "you are witty",
		Effort:       provider.EffortHigh,
		Tools:        []provider.ToolDecl{{Name: "read_file", Description: "read file"}},
		Messages: []provider.Message{
			{
				Role: provider.RoleUser,
				Parts: []provider.Part{
					{Kind: provider.PartText, Text: "inspect image"},
					{Kind: provider.PartImage, Image: &provider.ImagePart{MimeType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}}},
				},
			},
			{
				Role: provider.RoleAssistant,
				Parts: []provider.Part{
					{
						Kind: provider.PartReasoning,
						Reasoning: &provider.ReasoningPart{
							Text:   "prior thought",
							Opaque: &provider.ReasoningOpaque{Origin: "generativelanguage.googleapis.com", Signature: "tsig_prev"},
						},
					},
					{
						Kind: provider.PartToolCall,
						ToolCall: &provider.ToolCall{
							ID:        "call_old",
							Name:      "read_file",
							Arguments: `{"path":"old.go"}`,
							Signature: "tsig_old_call",
							Origin:    "generativelanguage.googleapis.com",
						},
					},
				},
			},
			{
				Role: provider.RoleTool,
				Parts: []provider.Part{{
					Kind:       provider.PartToolResult,
					ToolResult: &provider.ToolResult{CallID: "call_old", Name: "read_file", Output: "package main"},
				}},
			},
		},
	}

	events, err := collectStream(t, func(emit provider.EmitFunc) error {
		return StreamGemini(context.Background(), client, Options{
			ProviderName:   "gemini",
			BaseURL:        srv.URL + "/v1beta",
			NativeModel:    "gemini-2.5-pro",
			Origin:         "generativelanguage.googleapis.com",
			SupportsImages: true,
			MaxOutput:      8192,
		}, req, emit)
	})
	if err != nil {
		t.Fatalf("StreamGemini error = %v", err)
	}

	// Verify Gemini 4 thinkingLevel encoding & per-model ceiling clamping (Carbon max=HIGH, Neon max=XHIGH, never MAX).
	carbonBody, err := EncodeGeminiRequest(Options{NativeModel: "gemini-4-carbon"}, provider.Request{
		Effort:   provider.EffortXHigh,
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}}},
	})
	if err != nil || !strings.Contains(string(carbonBody), `"thinkingLevel":"HIGH"`) || strings.Contains(string(carbonBody), `"thinkingBudget"`) {
		t.Fatalf("gemini-4-carbon thinkingLevel payload = %s, err = %v", string(carbonBody), err)
	}
	neonBody, err := EncodeGeminiRequest(Options{NativeModel: "gemini-4-neon"}, provider.Request{
		Effort:   provider.EffortMax,
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}}},
	})
	if err != nil || !strings.Contains(string(neonBody), `"thinkingLevel":"XHIGH"`) || strings.Contains(string(neonBody), `"MAX"`) {
		t.Fatalf("gemini-4-neon thinkingLevel payload = %s, err = %v", string(neonBody), err)
	}

	if capturedPath != "/v1beta/models/gemini-2.5-pro:streamGenerateContent" || capturedQuery != "alt=sse" {
		t.Fatalf("unexpected gemini endpoint: path=%q query=%q", capturedPath, capturedQuery)
	}

	bodyStr := string(capturedBody)
	for _, want := range []string{`"inlineData"`, `"tsig_prev"`, `"tsig_old_call"`, `"thinkingBudget":24576`, `"includeThoughts":true`} {
		if !strings.Contains(bodyStr, want) {
			t.Fatalf("expected %s in gemini request body: %s", want, bodyStr)
		}
	}

	var gotReasonSig, gotText string
	var gotCall *provider.ToolCall
	var gotUsage *provider.Usage
	for _, ev := range events {
		switch ev.Kind {
		case provider.DataReasonDone:
			if ev.Reasoning != nil {
				gotReasonSig = ev.Reasoning.Signature
			}
		case provider.DataTextDone:
			gotText = ev.Text
		case provider.DataToolCallDone:
			gotCall = ev.ToolCall
		case provider.DataUsage:
			gotUsage = ev.Usage
		}
	}

	if gotReasonSig != "tsig_reason_1" {
		t.Fatalf("gemini reason signature = %q, want tsig_reason_1", gotReasonSig)
	}
	if gotText != "Checking file." {
		t.Fatalf("gemini text = %q", gotText)
	}
	if gotCall == nil || gotCall.ID == "" || gotCall.Name != "read_file" || gotCall.Signature != "tsig_fc_1" || gotCall.Arguments != `{"path":"main.go"}` {
		t.Fatalf("unexpected gemini tool call: %+v", gotCall)
	}
	if gotUsage == nil || gotUsage.InputTokens != 200 || gotUsage.CachedTokens != 80 || gotUsage.OutputTokens != 65 || gotUsage.ReasoningTokens != 25 {
		t.Fatalf("unexpected gemini usage: %+v", gotUsage)
	}

	// Verify EffortOff explicitly sends thinkingBudget=0.
	offBody, err := EncodeGeminiRequest(Options{NativeModel: "gemini-2.5-flash"}, provider.Request{
		Effort:   provider.EffortOff,
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}}},
	})
	if err != nil {
		t.Fatalf("EncodeGeminiRequest off error = %v", err)
	}
	if !strings.Contains(string(offBody), `"thinkingBudget":0`) {
		t.Fatalf("expected thinkingBudget:0 for EffortOff: %s", string(offBody))
	}

	// Verify Vertex AI Express Mode URL normalization.
	if got := NormalizeGeminiBaseURL("https://aiplatform.googleapis.com/v1"); got != DefaultVertexExpressBaseURL {
		t.Fatalf("NormalizeGeminiBaseURL(/v1) = %q, want %q", got, DefaultVertexExpressBaseURL)
	}
	if got := NormalizeGeminiBaseURL("https://aiplatform.googleapis.com"); got != DefaultVertexExpressBaseURL {
		t.Fatalf("NormalizeGeminiBaseURL(root) = %q, want %q", got, DefaultVertexExpressBaseURL)
	}
}

// TestGeminiSchemaSanitizationAndToolReplay verifies Fusion tool JSON Schema sanitization
// (stripping additionalProperties, converting non-string enums, collapsing nullable unions)
// and multi-turn tool call replay (name backfill, omitting outgoing id, skip_thought_signature_validator).
// TestGeminiSchemaSanitizationAndToolReplay 验证 Fusion 工具 Schema 规整（去除 additionalProperties、处理数字/混合枚举）与多轮工具回放。
func TestGeminiSchemaSanitizationAndToolReplay(t *testing.T) {
	body, err := EncodeGeminiRequest(Options{
		NativeModel: "gemini-4-carbon",
		Origin:      "generativelanguage.googleapis.com",
	}, provider.Request{
		Tools: []provider.ToolDecl{
			{
				Name: "fusion_work_order",
				Parameters: json.RawMessage(`{
					"type": "object",
					"additionalProperties": false,
					"properties": {
						"typeid": {"type": "integer", "enum": [0, 1], "description": "Order kind"},
						"score": {"type": "integer", "enum": [-1, 0, 1]},
						"is_newrun": {"enum": [0, 1, false, true]},
						"role": {"type": "string", "enum": ["worker", "light"]},
						"note": {"type": ["string", "null"], "format": "uri"},
						"tags": {"type": "array"}
					},
					"required": ["typeid", "missing_field"]
				}`),
			},
			{
				Name:       "empty_tool",
				Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			},
		},
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "run"}}},
			{
				Role: provider.RoleAssistant,
				Parts: []provider.Part{{
					Kind: provider.PartToolCall,
					ToolCall: &provider.ToolCall{
						ID:        "call_fusion_1",
						Name:      "fusion_work_order",
						Arguments: `{"typeid":1}`,
					},
				}},
			},
			{
				Role: provider.RoleTool,
				Parts: []provider.Part{{
					Kind: provider.PartToolResult,
					ToolResult: &provider.ToolResult{
						CallID: "call_fusion_1",
						// Name intentionally empty to verify backfill from prior call_fusion_1.
						Output: "ok",
					},
				}},
			},
		},
	})
	if err != nil {
		t.Fatalf("EncodeGeminiRequest error = %v", err)
	}

	s := string(body)
	for _, forbidden := range []string{`"additionalProperties"`, `"missing_field"`, `"format":"uri"`, `"id":"call_fusion_1"`} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("forbidden token %s leaked into Gemini payload: %s", forbidden, s)
		}
	}
	for _, required := range []string{
		`"enum":["worker","light"]`,
		`"Order kind; allowed values: 0, 1"`,
		`"allowed values: -1, 0, 1"`,
		`"allowed values: 0, 1, false, true"`,
		`"nullable":true`,
		`"thoughtSignature":"skip_thought_signature_validator"`,
		`"functionResponse":{"name":"fusion_work_order"`,
	} {
		if !strings.Contains(s, required) {
			t.Fatalf("expected %s in sanitized Gemini payload: %s", required, s)
		}
	}

	// Verify integer enum fields no longer contain an "enum" key that Gemini rejects with TYPE_STRING errors.
	var decoded struct {
		Tools []struct {
			FunctionDeclarations []struct {
				Name       string `json:"name"`
				Parameters struct {
					Properties map[string]map[string]any `json:"properties"`
				} `json:"parameters"`
			} `json:"functionDeclarations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("unmarshal encoded gemini request: %v", err)
	}
	props := decoded.Tools[0].FunctionDeclarations[0].Parameters.Properties
	for _, nonStr := range []string{"typeid", "score", "is_newrun"} {
		if _, hasEnum := props[nonStr]["enum"]; hasEnum {
			t.Fatalf("property %q still carries non-string enum: %+v", nonStr, props[nonStr])
		}
	}
}

//endregion -----------------------------------------------------------------
// region SSE Frame Reader Tests --------------------------------------------

// TestSSEReaderFramesAndLargeLine verifies multi-line SSE framing and >64 KiB payload support.
// TestSSEReaderFramesAndLargeLine 验证多行 SSE 拼装以及超过 64 KiB 超长数据帧解析。
func TestSSEReaderFramesAndLargeLine(t *testing.T) {
	largePayload := strings.Repeat("x", 128*1024)
	raw := ": keep-alive\r\n" +
		"event: response.output_text.delta\r\n" +
		"id: 1\r\n" +
		"data: {\"a\":1}\r\n" +
		"data: {\"b\":2}\r\n\r\n" +
		"data: " + largePayload + "\n\n" +
		"data: trailing-no-blank"

	reader := NewSSEReader(strings.NewReader(raw), 0)

	f1, err := reader.Next(context.Background())
	if err != nil {
		t.Fatalf("frame 1 failed: %v", err)
	}
	if f1.Event != "response.output_text.delta" || f1.ID != "1" || string(f1.Data) != "{\"a\":1}\n{\"b\":2}" {
		t.Fatalf("unexpected frame 1: %+v", f1)
	}

	f2, err := reader.Next(context.Background())
	if err != nil {
		t.Fatalf("frame 2 (128 KiB) failed: %v", err)
	}
	if len(f2.Data) != len(largePayload) {
		t.Fatalf("expected 128 KiB payload, got %d bytes", len(f2.Data))
	}

	f3, err := reader.Next(context.Background())
	if err != nil || string(f3.Data) != "trailing-no-blank" {
		t.Fatalf("unexpected frame 3: %+v err=%v", f3, err)
	}

	if _, err := reader.Next(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF, got %v", err)
	}
}

// TestSSEReaderIdleTimeout verifies idle watchdog termination on stalled streams.
// TestSSEReaderIdleTimeout 验证流式连接长时间无帧时触发空闲超时保护。
func TestSSEReaderIdleTimeout(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()

	reader := NewSSEReader(pr, 40*time.Millisecond)
	defer func() { _ = reader.Close() }()

	_, err := reader.Next(context.Background())
	if !errors.Is(err, ErrSSEIdleTimeout) {
		t.Fatalf("expected ErrSSEIdleTimeout, got %v", err)
	}
}

// TestCrossProviderACPToolHistoryEncoding verifies that a single RoleAssistant message containing
// [PartToolCall(Origin:"acp"), PartToolResult, PartText("Final answer")] encodes validly across
// chat, responses, anthropic, and gemini wire encoders with valid JSON arguments and causal message order.
// TestCrossProviderACPToolHistoryEncoding 验证单条含 [PartToolCall, PartToolResult, PartText] 的 ACP 历史消息在 chat/responses/anthropic/gemini 四套编码器下均严格合规且因果有序。
func TestCrossProviderACPToolHistoryEncoding(t *testing.T) {
	req := provider.Request{
		ModelID: "test-model",
		Messages: []provider.Message{
			{
				Role:  provider.RoleUser,
				Parts: []provider.Part{{Kind: provider.PartText, Text: "inspect file"}},
			},
			{
				Role: provider.RoleAssistant,
				Parts: []provider.Part{
					{
						Kind: provider.PartToolCall,
						ToolCall: &provider.ToolCall{
							ID:        "acp-call-1",
							Name:      "read_file",
							Arguments: `{"_title":"Read main.go","path":"main.go"}`,
							Origin:    "acp",
						},
					},
					{
						Kind: provider.PartToolResult,
						ToolResult: &provider.ToolResult{
							CallID: "acp-call-1",
							Name:   "read_file",
							Output: "package main",
						},
					},
					{
						Kind: provider.PartText,
						Text: "Final answer",
					},
				},
			},
			{
				Role:  provider.RoleUser,
				Parts: []provider.Part{{Kind: provider.PartText, Text: "next question"}},
			},
		},
	}

	// 1. OpenAI Chat Completions encoder must split into [user, assistant(tool_calls), tool, assistant("Final answer"), user].
	chatBody, err := EncodeChatRequest(Options{NativeModel: "grok-4"}, req)
	if err != nil {
		t.Fatalf("EncodeChatRequest: %v", err)
	}
	var chatParsed struct {
		Messages []struct {
			Role       string `json:"role"`
			Content    any    `json:"content"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(chatBody, &chatParsed); err != nil {
		t.Fatalf("unmarshal chatBody: %v", err)
	}
	if len(chatParsed.Messages) != 5 {
		t.Fatalf("expected 5 chat messages [user, assistant(tc), tool, assistant(final), user], got %d: %s", len(chatParsed.Messages), string(chatBody))
	}
	if chatParsed.Messages[1].Role != "assistant" || len(chatParsed.Messages[1].ToolCalls) != 1 || !json.Valid([]byte(chatParsed.Messages[1].ToolCalls[0].Function.Arguments)) {
		t.Fatalf("unexpected chat assistant tool_call msg: %+v", chatParsed.Messages[1])
	}
	if chatParsed.Messages[2].Role != "tool" || chatParsed.Messages[2].ToolCallID != "acp-call-1" {
		t.Fatalf("unexpected chat tool msg: %+v", chatParsed.Messages[2])
	}
	if chatParsed.Messages[3].Role != "assistant" || chatParsed.Messages[3].Content != "Final answer" {
		t.Fatalf("unexpected chat final assistant msg: %+v", chatParsed.Messages[3])
	}

	// 2. Responses and Gemini encoders must succeed with valid JSON payloads.
	if _, err := EncodeResponsesRequest(Options{NativeModel: "gpt-5"}, req); err != nil {
		t.Fatalf("EncodeResponsesRequest: %v", err)
	}
	if _, err := EncodeGeminiRequest(Options{NativeModel: "gemini-3-pro", Origin: "gemini"}, req); err != nil {
		t.Fatalf("EncodeGeminiRequest: %v", err)
	}
}

// TestOpenAIEncodersSynthesizeDataURLFromRawImageBytes verifies P2-14: both Chat Completions and Responses encoders
// synthesize data:<mime>;base64,... from ImagePart.Data when DataURL is empty instead of dropping the image.
// TestOpenAIEncodersSynthesizeDataURLFromRawImageBytes 验证 OpenAI Chat 与 Responses 编码器在 Image.DataURL 为空时能从原始字节自动生成 base64 DataURL 而不丢图。
func TestOpenAIEncodersSynthesizeDataURLFromRawImageBytes(t *testing.T) {
	req := provider.Request{
		Messages: []provider.Message{{
			Role: provider.RoleUser,
			Parts: []provider.Part{
				{Kind: provider.PartText, Text: "describe"},
				{Kind: provider.PartImage, Image: &provider.ImagePart{MimeType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}}},
			},
		}},
	}
	chatBody, err := EncodeChatRequest(Options{NativeModel: "gpt-5", SupportsImages: true}, req)
	if err != nil || !strings.Contains(string(chatBody), "data:image/png;base64,iVBORw==") {
		t.Fatalf("EncodeChatRequest raw image = (%s, %v), want synthesized base64 data URL", string(chatBody), err)
	}
	respBody, err := EncodeResponsesRequest(Options{NativeModel: "gpt-5", SupportsImages: true}, req)
	if err != nil || !strings.Contains(string(respBody), "data:image/png;base64,iVBORw==") {
		t.Fatalf("EncodeResponsesRequest raw image = (%s, %v), want synthesized base64 data URL", string(respBody), err)
	}
}

// TestGeminiMultiThoughtSignatureAndSSECommentHeartbeat verifies Round 4 P1 fixes:
// (1) multi-segment Gemini thoughtSignature blocks receive distinct monotonic block IDs so the 2nd+ signature is never dropped;
// (2) SSE comment keep-alive lines reset the idle watchdog instead of triggering premature ErrSSEIdleTimeout.
// TestGeminiMultiThoughtSignatureAndSSECommentHeartbeat 验证 Gemini 多段思考签名均完整保留，且 SSE 注释心跳可正常重置空闲超时看门狗。
func TestGeminiMultiThoughtSignatureAndSSECommentHeartbeat(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"thought":true,"text":"step 1","thoughtSignature":"sig_one"}]}}]}`,
		``,
		`data: {"candidates":[{"content":{"parts":[{"text":"bridge text"}]}}]}`,
		``,
		`data: {"candidates":[{"content":{"parts":[{"thought":true,"text":"step 2","thoughtSignature":"sig_two"}]}}]}`,
		``,
		`data: {"candidates":[{"content":{"parts":[{"text":"final"}]},"finishReason":"STOP"}]}`,
		``,
	}, "\n")
	var sigs []string
	err := DecodeGeminiSSE(context.Background(), NewSSEReader(strings.NewReader(sse), 0), "gemini", "gemini", func(d provider.ModelData) error {
		if d.Kind == provider.DataReasonDone && d.Reasoning != nil && d.Reasoning.Signature != "" {
			sigs = append(sigs, d.Reasoning.Signature)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("DecodeGeminiSSE: %v", err)
	}
	if len(sigs) != 2 || sigs[0] != "sig_one" || sigs[1] != "sig_two" {
		t.Fatalf("thought signatures = %v, want [sig_one sig_two]", sigs)
	}

	// Verify ': keep-alive' heartbeats extend idle watchdog beyond single-window timeout.
	pr, pw := io.Pipe()
	go func() {
		defer func() { _ = pw.Close() }()
		for i := 0; i < 3; i++ {
			time.Sleep(25 * time.Millisecond)
			_, _ = pw.Write([]byte(": keep-alive\n"))
		}
		time.Sleep(25 * time.Millisecond)
		_, _ = pw.Write([]byte("data: ok\n\n"))
	}()
	reader := NewSSEReader(pr, 65*time.Millisecond)
	defer func() { _ = reader.Close() }()
	frame, err := reader.Next(context.Background())
	if err != nil || string(frame.Data) != "ok" {
		t.Fatalf("SSEReader with comment heartbeats = (%q, %v), want (\"ok\", nil)", string(frame.Data), err)
	}
}

// TestIntegrityStreamTermination verifies only streams with an explicit terminal signal finish successfully.
// TestIntegrityStreamTermination 验证只有带明确结束标志的流才算成功完成。
func TestIntegrityStreamTermination(t *testing.T) {
	type decoder func(context.Context, *SSEReader, string, string, provider.EmitFunc) error
	cases := []struct {
		name    string
		decode  decoder
		body    string
		wantErr bool
	}{
		{"responses cut", DecodeResponsesSSE, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m\",\"delta\":\"half\"}\n\n", true},
		{"responses empty", DecodeResponsesSSE, "", true},
		{"responses completed", DecodeResponsesSSE, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\"}}\n\n", false},
		{"chat cut", DecodeChatSSE, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n", true},
		{"chat done only", DecodeChatSSE, "data: {\"choices\":[{\"delta\":{\"content\":\"full\"}}]}\n\ndata: [DONE]\n\n", false},
		{"chat finish only", DecodeChatSSE, "data: {\"choices\":[{\"delta\":{\"content\":\"full\"},\"finish_reason\":\"stop\"}]}\n\n", false},
		{"gemini cut", DecodeGeminiSSE, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"half\"}]}}]}\n\n", true},
		{"gemini stop", DecodeGeminiSSE, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"full\"}]},\"finishReason\":\"STOP\"}]}\n\n", false},
		{"gemini blocked", DecodeGeminiSSE, "data: {\"promptFeedback\":{\"blockReason\":\"SAFETY\"}}\n\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader := NewSSEReader(strings.NewReader(tc.body), 0)
			err := tc.decode(context.Background(), reader, "p", "o", func(provider.ModelData) error { return nil })
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

// TestWireIncompleteReasonNormalizationAndGeminiSeal verifies normalized incomplete reasons and sealing partial Gemini thoughts on EOF.
// TestWireIncompleteReasonNormalizationAndGeminiSeal 验证三协议截断/过滤原因归一化，以及 Gemini 断流前先封存未闭合思考块避免丢内容。
func TestWireIncompleteReasonNormalizationAndGeminiSeal(t *testing.T) {
	type decoder func(context.Context, *SSEReader, string, string, provider.EmitFunc) error
	cases := []struct {
		name           string
		decode         decoder
		body           string
		wantIncomplete string
	}{
		{
			name:           "responses max_output_tokens",
			decode:         DecodeResponsesSSE,
			body:           "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m\",\"delta\":\"cut\"}\n\ndata: {\"type\":\"response.incomplete\",\"response\":{\"id\":\"r1\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"}}}\n\n",
			wantIncomplete: "max_output",
		},
		{
			name:           "chat length",
			decode:         DecodeChatSSE,
			body:           "data: {\"choices\":[{\"delta\":{\"content\":\"cut\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n",
			wantIncomplete: "max_output",
		},
		{
			name:           "gemini MAX_TOKENS",
			decode:         DecodeGeminiSSE,
			body:           "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"cut\"}]},\"finishReason\":\"MAX_TOKENS\"}]}\n\n",
			wantIncomplete: "max_output",
		},
		{
			name:           "gemini promptFeedback SAFETY",
			decode:         DecodeGeminiSSE,
			body:           "data: {\"promptFeedback\":{\"blockReason\":\"SAFETY\"}}\n\n",
			wantIncomplete: "content_filter",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotFinish *provider.FinishInfo
			reader := NewSSEReader(strings.NewReader(tc.body), 0)
			err := tc.decode(context.Background(), reader, "p", "o", func(d provider.ModelData) error {
				if d.Kind == provider.DataFinished {
					gotFinish = d.Finish
				}
				return nil
			})
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if gotFinish == nil || gotFinish.Incomplete != tc.wantIncomplete {
				t.Fatalf("Finish = %+v, want Incomplete=%q", gotFinish, tc.wantIncomplete)
			}
		})
	}

	// Gemini cut stream with open reasoning block must seal partial thought before returning ErrUnexpectedEOF.
	var sawReasonDone bool
	gemCut := "data: {\"candidates\":[{\"content\":{\"parts\":[{\"thought\":true,\"text\":\"partial thought\"}]}}]}\n\n"
	err := DecodeGeminiSSE(context.Background(), NewSSEReader(strings.NewReader(gemCut), 0), "gemini", "o", func(d provider.ModelData) error {
		if d.Kind == provider.DataReasonDone {
			sawReasonDone = true
		}
		return nil
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("gemini cut err = %v, want io.ErrUnexpectedEOF", err)
	}
	if !sawReasonDone {
		t.Fatal("gemini cut stream must seal open reasoning block before returning EOF error")
	}
}

// TestPrefixCacheReshapingAcrossThreeWireCodecs verifies P4.1 prefix-cache compatibility in wire encoders:
// (1) Responses places Instructions into input[0] role=developer and omits top-level instructions when CacheDeveloperInstructions=true;
// (2) Chat keeps messages[0] system frozen on req.Instructions and folds mid-conversation RoleDeveloper updates into the tail user turn;
// (3) Gemini keeps systemInstruction frozen on req.Instructions and folds mid-conversation RoleDeveloper updates into tail contents.
// TestPrefixCacheReshapingAcrossThreeWireCodecs 验证三协议线层的前缀缓存保真编码：Responses 消费 CacheDeveloperInstructions，Chat/Gemini 头部系统提示冻结且中途更新块转入尾部用户块。
func TestPrefixCacheReshapingAcrossThreeWireCodecs(t *testing.T) {
	baseMsgs := []provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 1"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "reply 1"}}},
	}
	updateMsgs := append(append([]provider.Message(nil), baseMsgs...),
		provider.Message{Role: provider.RoleDeveloper, Parts: []provider.Part{{Kind: provider.PartText, Text: "<prompt_update>new rule</prompt_update>"}}},
		provider.Message{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 2"}}},
	)

	// 1. Responses: CacheDeveloperInstructions=true moves Instructions to input[0] developer and clears top-level instructions.
	rawResp, err := EncodeResponsesRequest(Options{NativeModel: "gpt-5.4"}, provider.Request{
		Instructions: "<base>stable opening</base>",
		Messages:     updateMsgs,
		Shape:        provider.Shape{CacheDeveloperInstructions: true},
	})
	if err != nil {
		t.Fatalf("EncodeResponsesRequest: %v", err)
	}
	var respObj struct {
		Instructions string `json:"instructions"`
		Input        []struct {
			Role    string `json:"role"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(rawResp, &respObj); err != nil {
		t.Fatalf("decode responses payload: %v", err)
	}
	if respObj.Instructions != "" {
		t.Fatalf("top-level instructions = %q, want empty when CacheDeveloperInstructions=true", respObj.Instructions)
	}
	if len(respObj.Input) != 5 || respObj.Input[0].Role != "developer" || respObj.Input[0].Content[0].Text != "<base>stable opening</base>" {
		t.Fatalf("responses input[0] mismatch: %+v", respObj.Input)
	}
	if respObj.Input[3].Role != "developer" || respObj.Input[3].Content[0].Text != "<prompt_update>new rule</prompt_update>" {
		t.Fatalf("responses tail developer update mismatch: %+v", respObj.Input[3])
	}

	// 2. Chat: messages[0] system stays byte-identical before and after mid-conversation RoleDeveloper update.
	rawChat1, err := EncodeChatRequest(Options{NativeModel: "deepseek-reasoner"}, provider.Request{
		Instructions: "<base>stable opening</base>",
		Messages:     baseMsgs,
	})
	if err != nil {
		t.Fatalf("EncodeChatRequest turn 1: %v", err)
	}
	rawChat2, err := EncodeChatRequest(Options{NativeModel: "deepseek-reasoner"}, provider.Request{
		Instructions: "<base>stable opening</base>",
		Messages:     updateMsgs,
	})
	if err != nil {
		t.Fatalf("EncodeChatRequest turn 2: %v", err)
	}
	var chat1, chat2 struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rawChat1, &chat1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawChat2, &chat2); err != nil {
		t.Fatal(err)
	}
	if chat1.Messages[0].Content != "<base>stable opening</base>" || chat2.Messages[0].Content != chat1.Messages[0].Content {
		t.Fatalf("chat system prefix mutated: %q vs %q", chat1.Messages[0].Content, chat2.Messages[0].Content)
	}
	if len(chat2.Messages) != 4 || chat2.Messages[3].Role != "user" || !strings.Contains(chat2.Messages[3].Content, "<prompt_update>new rule</prompt_update>") || !strings.Contains(chat2.Messages[3].Content, "turn 2") {
		t.Fatalf("chat tail user fold mismatch: %+v", chat2.Messages)
	}

	// 3. Gemini: systemInstruction stays byte-identical and update folds into tail contents.
	rawGem1, err := EncodeGeminiRequest(Options{NativeModel: "gemini-3-pro"}, provider.Request{
		Instructions: "<base>stable opening</base>",
		Messages:     baseMsgs,
	})
	if err != nil {
		t.Fatalf("EncodeGeminiRequest turn 1: %v", err)
	}
	rawGem2, err := EncodeGeminiRequest(Options{NativeModel: "gemini-3-pro"}, provider.Request{
		Instructions: "<base>stable opening</base>",
		Messages:     updateMsgs,
	})
	if err != nil {
		t.Fatalf("EncodeGeminiRequest turn 2: %v", err)
	}
	var gem1, gem2 struct {
		SystemInstruction struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"systemInstruction"`
		Contents []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(rawGem1, &gem1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawGem2, &gem2); err != nil {
		t.Fatal(err)
	}
	if gem1.SystemInstruction.Parts[0].Text != "<base>stable opening</base>" ||
		gem2.SystemInstruction.Parts[0].Text != gem1.SystemInstruction.Parts[0].Text {
		t.Fatalf("gemini systemInstruction mutated: %+v vs %+v", gem1.SystemInstruction, gem2.SystemInstruction)
	}
	lastContent := gem2.Contents[len(gem2.Contents)-1]
	if lastContent.Role != "user" || !strings.Contains(lastContent.Parts[0].Text, "<prompt_update>new rule</prompt_update>") {
		t.Fatalf("gemini tail contents mismatch: %+v", lastContent)
	}
}

//endregion -----------------------------------------------------------------
