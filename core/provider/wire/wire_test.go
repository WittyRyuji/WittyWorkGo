/*
    WITTYCODE APPLICATION

	Consolidated unit tests for all five stateless HTTP wire codecs

    File    : core/provider/wire/wire_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:12
	Note	: Covers OpenAI Responses, Chat Completions, Anthropic Messages, AWS Bedrock SigV4/EventStream, and Google Gemini SSE.
*/

package wire

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wittycode/core/provider"
)

// region Test Helpers ------------------------------------------------------

// buildAWSFrame constructs one valid CRC32-signed AWS binary EventStream frame for testing.
// buildAWSFrame 构造一帧带合法 prelude 与整帧 CRC32 校验的 AWS 二进制 EventStream 测试帧。
func buildAWSFrame(messageType, eventOrExcType string, payload []byte) []byte {
	var hdr bytes.Buffer
	writeStrHeader := func(name, value string) {
		hdr.WriteByte(byte(len(name)))
		hdr.WriteString(name)
		hdr.WriteByte(7) // UTF-8 string type
		_ = binary.Write(&hdr, binary.BigEndian, uint16(len(value)))
		hdr.WriteString(value)
	}
	writeStrHeader(":message-type", messageType)
	if messageType == "exception" {
		writeStrHeader(":exception-type", eventOrExcType)
	} else {
		writeStrHeader(":event-type", eventOrExcType)
	}

	hdrBytes := hdr.Bytes()
	totalLen := uint32(12 + len(hdrBytes) + len(payload) + 4)

	var frame bytes.Buffer
	_ = binary.Write(&frame, binary.BigEndian, totalLen)
	_ = binary.Write(&frame, binary.BigEndian, uint32(len(hdrBytes)))
	preludeCRC := crc32.ChecksumIEEE(frame.Bytes())
	_ = binary.Write(&frame, binary.BigEndian, preludeCRC)
	frame.Write(hdrBytes)
	frame.Write(payload)
	msgCRC := crc32.ChecksumIEEE(frame.Bytes())
	_ = binary.Write(&frame, binary.BigEndian, msgCRC)
	return frame.Bytes()
}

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
// region Anthropic Messages Tests ------------------------------------------

// TestAnthropicEncodeAndStream verifies prompt cache breakpoints, thinking signature replay, and SSE decoding.
// TestAnthropicEncodeAndStream 验证 Anthropic 缓存断点、思考签名回放以及完整 SSE 流解析。
func TestAnthropicEncodeAndStream(t *testing.T) {
	var reqBody []byte
	var gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotVersion = r.Header.Get("anthropic-version")
		reqBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"id":"msg_a1","usage":{"input_tokens":10,"cache_creation_input_tokens":40,"cache_read_input_tokens":50,"output_tokens":1}}}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_xyz"}}`,
			``,
			`event: content_block_stop`,
			`data: {"type":"content_block_stop","index":0}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Done"}}`,
			``,
			`event: content_block_stop`,
			`data: {"type":"content_block_stop","index":1}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":25}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	client := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
	events, err := collectStream(t, func(emit provider.EmitFunc) error {
		return StreamAnthropic(context.Background(), client, Options{
			ProviderName: "anthropic",
			BaseURL:      srv.URL,
			NativeModel:  "claude-sonnet-4-6",
			Origin:       "api.anthropic.com",
			PromptCache:  true,
		}, provider.Request{
			Instructions: "system rule",
			Effort:       provider.EffortMedium,
			Tools:        []provider.ToolDecl{{Name: "glob", Description: "find"}},
			Messages: []provider.Message{
				{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}},
				{Role: provider.RoleAssistant, Parts: []provider.Part{{
					Kind: provider.PartReasoning,
					Reasoning: &provider.ReasoningPart{
						Text:   "prior",
						Opaque: &provider.ReasoningOpaque{Origin: "api.anthropic.com", Signature: "sig_old"},
					},
				}}},
				{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "next"}}},
			},
		}, emit)
	})
	if err != nil {
		t.Fatalf("StreamAnthropic error = %v", err)
	}
	if gotVersion != DefaultAnthropicVersion {
		t.Fatalf("anthropic-version = %q, want %q", gotVersion, DefaultAnthropicVersion)
	}
	bodyStr := string(reqBody)
	if !strings.Contains(bodyStr, `"cache_control":{"type":"ephemeral"}`) || !strings.Contains(bodyStr, `"signature":"sig_old"`) {
		t.Fatalf("expected prompt cache and thinking signature replay in %s", bodyStr)
	}

	var gotSig string
	var gotUsage *provider.Usage
	for _, ev := range events {
		if ev.Kind == provider.DataReasonDone && ev.Reasoning != nil {
			gotSig = ev.Reasoning.Signature
		}
		if ev.Kind == provider.DataUsage {
			gotUsage = ev.Usage
		}
	}
	if gotSig != "sig_xyz" {
		t.Fatalf("signature = %q, want sig_xyz", gotSig)
	}
	if gotUsage == nil || gotUsage.InputTokens != 100 || gotUsage.CachedTokens != 50 || gotUsage.OutputTokens != 25 || gotUsage.CacheWriteTokens == nil || *gotUsage.CacheWriteTokens != 40 {
		t.Fatalf("unexpected anthropic usage: %+v", gotUsage)
	}
}

//endregion -----------------------------------------------------------------
// region AWS Bedrock SigV4 & Binary EventStream Tests ----------------------

// TestBedrockSigV4AndEventStream verifies pure-Go SigV4 signing, binary EventStream decoding, and CRC/exception checks.
// TestBedrockSigV4AndEventStream 验证纯 Go SigV4 签名、二进制 EventStream 帧解码以及 CRC 篡改与异常分类。
func TestBedrockSigV4AndEventStream(t *testing.T) {
	fixedTime := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	var gotAuth, gotAmzDate, gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAmzDate = r.Header.Get("X-Amz-Date")
		gotToken = r.Header.Get("X-Amz-Security-Token")
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")

		var stream bytes.Buffer
		stream.Write(buildAWSFrame("event", "messageStart", []byte(`{"role":"assistant"}`)))
		stream.Write(buildAWSFrame("event", "contentBlockDelta", []byte(`{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":"hmm","signature":"bsig"}}}`)))
		stream.Write(buildAWSFrame("event", "contentBlockStop", []byte(`{"contentBlockIndex":0}`)))
		stream.Write(buildAWSFrame("event", "contentBlockDelta", []byte(`{"contentBlockIndex":1,"delta":{"text":"Hi Bedrock"}}`)))
		stream.Write(buildAWSFrame("event", "contentBlockStop", []byte(`{"contentBlockIndex":1}`)))
		stream.Write(buildAWSFrame("event", "contentBlockStart", []byte(`{"contentBlockIndex":2,"start":{"toolUse":{"toolUseId":"tu_1","name":"ls"}}}`)))
		stream.Write(buildAWSFrame("event", "contentBlockDelta", []byte(`{"contentBlockIndex":2,"delta":{"toolUse":{"input":"{\"dir\":\".\"}"}}}`)))
		stream.Write(buildAWSFrame("event", "contentBlockStop", []byte(`{"contentBlockIndex":2}`)))
		stream.Write(buildAWSFrame("event", "messageStop", []byte(`{"stopReason":"tool_use"}`)))
		stream.Write(buildAWSFrame("event", "metadata", []byte(`{"usage":{"inputTokens":30,"outputTokens":15,"cacheReadInputTokens":10,"cacheWriteInputTokens":5}}`)))
		_, _ = w.Write(stream.Bytes())
	}))
	defer srv.Close()

	client := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
	events, err := collectStream(t, func(emit provider.EmitFunc) error {
		return StreamBedrock(context.Background(), client, BedrockOptions{
			Region:       "us-east-1",
			BaseURL:      srv.URL,
			NativeModel:  "anthropic.claude-sonnet-4-6-v1:0",
			AccessKey:    "AKIAIOSFODNN7EXAMPLE",
			SecretKey:    "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
			SessionToken: "sess_tok",
			PromptCache:  true,
			Now:          func() time.Time { return fixedTime },
		}, provider.Request{
			Instructions: "be crisp",
			Messages:     []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "ping"}}}},
		}, emit)
	})
	if err != nil {
		t.Fatalf("StreamBedrock error = %v", err)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20261211/us-east-1/bedrock/aws4_request,") {
		t.Fatalf("unexpected SigV4 Authorization header: %q", gotAuth)
	}
	if gotAmzDate != "20261211T150000Z" || gotToken != "sess_tok" {
		t.Fatalf("unexpected amz headers: date=%q token=%q", gotAmzDate, gotToken)
	}

	var gotText, gotSig, gotTool string
	for _, ev := range events {
		switch ev.Kind {
		case provider.DataReasonDone:
			if ev.Reasoning != nil {
				gotSig = ev.Reasoning.Signature
			}
		case provider.DataTextDone:
			gotText = ev.Text
		case provider.DataToolCallDone:
			gotTool = ev.ToolCall.ID + ":" + ev.ToolCall.Name + ":" + ev.ToolCall.Arguments
		}
	}
	if gotText != "Hi Bedrock" || gotSig != "bsig" || gotTool != `tu_1:ls:{"dir":"."}` {
		t.Fatalf("unexpected bedrock decoded data: text=%q sig=%q tool=%q", gotText, gotSig, gotTool)
	}

	// Verify CRC32 tamper detection.
	corrupt := buildAWSFrame("event", "messageStart", []byte(`{}`))
	corrupt[len(corrupt)-1] ^= 0xFF
	if _, err := ReadEventStreamFrame(bytes.NewReader(corrupt)); !errors.Is(err, ErrCorruptEventStream) {
		t.Fatalf("expected ErrCorruptEventStream on tampered frame, got %v", err)
	}

	// Verify AWS throttlingException maps to ErrRateLimit.
	excFrame := buildAWSFrame("exception", "throttlingException", []byte(`{"message":"slow down"}`))
	err = DecodeBedrockStream(context.Background(), bytes.NewReader(excFrame), "bedrock", "bedrock.aws", func(provider.ModelData) error { return nil })
	if !provider.IsKind(err, provider.ErrRateLimit) {
		t.Fatalf("expected ErrRateLimit for throttlingException, got %v", err)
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

	// 2. Responses, Anthropic, and Gemini encoders must all succeed with valid JSON payloads.
	if _, err := EncodeResponsesRequest(Options{NativeModel: "gpt-5"}, req); err != nil {
		t.Fatalf("EncodeResponsesRequest: %v", err)
	}
	if _, err := EncodeAnthropicRequest(Options{NativeModel: "claude-4-sonnet", MaxOutput: 1024}, req); err != nil {
		t.Fatalf("EncodeAnthropicRequest: %v", err)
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

//endregion -----------------------------------------------------------------
