/*
    WITTYCODE APPLICATION

	Consolidated unit tests for the BYOK core/provider/api backend

    File    : core/provider/api/api_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:26
	Note	: Exercises all five wire routes, SecretBox sealing, env var expansion, AWS credentials, and discovery.
*/

package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wittycode/core/provider"
)

// region Test Helpers ------------------------------------------------------

// makeBedrockFrame builds one valid CRC32-signed AWS binary EventStream frame for API tests.
// makeBedrockFrame 构造一帧合法 CRC32 校验的 AWS Bedrock 二进制流测试帧。
func makeBedrockFrame(eventType string, payload []byte) []byte {
	var hdr bytes.Buffer
	writeHdr := func(k, v string) {
		hdr.WriteByte(byte(len(k)))
		hdr.WriteString(k)
		hdr.WriteByte(7)
		_ = binary.Write(&hdr, binary.BigEndian, uint16(len(v)))
		hdr.WriteString(v)
	}
	writeHdr(":message-type", "event")
	writeHdr(":event-type", eventType)

	hb := hdr.Bytes()
	totalLen := uint32(12 + len(hb) + len(payload) + 4)

	var out bytes.Buffer
	_ = binary.Write(&out, binary.BigEndian, totalLen)
	_ = binary.Write(&out, binary.BigEndian, uint32(len(hb)))
	_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(out.Bytes()))
	out.Write(hb)
	out.Write(payload)
	_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(out.Bytes()))
	return out.Bytes()
}

// collectText streams one request through Client and returns the concatenated DataTextDone output.
// collectText 通过 Client 执行一次流式请求并收集最终聚合文本。
func collectText(t *testing.T, client *Client, modelID string) string {
	t.Helper()
	var text strings.Builder
	err := client.Stream(context.Background(), provider.Request{
		ModelID:  modelID,
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "ping"}}}},
	}, func(d provider.ModelData) error {
		if d.Kind == provider.DataTextDone {
			text.WriteString(d.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Stream(%q) error = %v", modelID, err)
	}
	return text.String()
}

//endregion -----------------------------------------------------------------
// region Five-Route Streaming & Store Tests --------------------------------

// TestAllFiveRoutesAndSecretBox verifies OpenAI, Chat, Anthropic, Bedrock, and Gemini routes end-to-end.
// TestAllFiveRoutesAndSecretBox 端到端验证五种协议路由、SecretBox 密钥加解密、环境变量展开与 AWS 凭据解析。
func TestAllFiveRoutesAndSecretBox(t *testing.T) {
	seenAuth := make(map[string]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/openai/responses":
			seenAuth["openai"] = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"from-openai\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\"}}\n\n")

		case r.URL.Path == "/chat/chat/completions":
			seenAuth["chat"] = r.Header.Get("Authorization") + "|" + r.Header.Get("X-Trace")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"choices\":[{\"delta\":{\"content\":\"from-chat\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")

		case r.URL.Path == "/anth/v1/messages":
			seenAuth["anthropic"] = r.Header.Get("x-api-key")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"a1\"}}\n\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"from-anthropic\"}}\n\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\ndata: {\"type\":\"message_stop\"}\n\n")

		case r.URL.Path == "/gem/v1beta/models/gemini-2.5-pro:streamGenerateContent":
			seenAuth["gemini"] = r.Header.Get("x-goog-api-key")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"responseId\":\"g1\",\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"from-gemini\"}]},\"finishReason\":\"STOP\"}]}\n\n")

		case strings.HasSuffix(r.URL.Path, "/converse-stream"):
			seenAuth["bedrock"] = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
			var buf bytes.Buffer
			buf.Write(makeBedrockFrame("messageStart", []byte(`{"role":"assistant"}`)))
			buf.Write(makeBedrockFrame("contentBlockDelta", []byte(`{"contentBlockIndex":0,"delta":{"text":"from-bedrock"}}`)))
			buf.Write(makeBedrockFrame("contentBlockStop", []byte(`{"contentBlockIndex":0}`)))
			buf.Write(makeBedrockFrame("messageStop", []byte(`{"stopReason":"end_turn"}`)))
			_, _ = w.Write(buf.Bytes())

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	box, err := provider.NewSecretBox(dir)
	if err != nil {
		t.Fatalf("NewSecretBox error = %v", err)
	}

	// Write mock ~/.aws/credentials for Bedrock profile test.
	awsDir := filepath.Join(dir, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatalf("mkdir .aws: %v", err)
	}
	if err := os.WriteFile(filepath.Join(awsDir, "credentials"), []byte("[work]\naws_access_key_id = AKIAWORK\naws_secret_access_key = SECRETWORK\n"), 0o600); err != nil {
		t.Fatalf("write aws credentials: %v", err)
	}

	envMap := map[string]string{
		"OPENAI_KEY": "sk-openai-env",
		"TRACE_TAG":  "trace-77",
		"GEMINI_KEY": "AIza-ultra-test",
	}

	client := New(Config{
		ModelsFile: filepath.Join(dir, "models.json"),
		HTTP:       provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		SecretBox:  box,
		AWSHome:    dir,
		EnvLookup:  func(k string) (string, bool) { v, ok := envMap[k]; return v, ok },
		Now:        func() time.Time { return time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC) },
	})

	sealedAnthKey, err := client.SealKey("sk-ant-sealed", RouteAnthropic, srv.URL+"/anth")
	if err != nil {
		t.Fatalf("SealKey error = %v", err)
	}

	doc := ModelsDocument{
		CustomModels: []RawModelRecord{
			{Model: "gpt-5.4", DisplayName: "My GPT", Provider: "openai", BaseURL: srv.URL + "/openai", APIKey: "${OPENAI_KEY}"},
			{Model: "deepseek-chat", DisplayName: "My Chat", Provider: "generic-chat-completion-api", BaseURL: srv.URL + "/chat", APIKey: "sk-chat-inline", ExtraHeaders: map[string]string{"X-Trace": "${TRACE_TAG}"}},
			{Model: "claude-sonnet-4-6", DisplayName: "My Claude", Provider: "anthropic", BaseURL: srv.URL + "/anth", SealedAPIKey: sealedAnthKey},
			{Model: "gemini-2.5-pro", DisplayName: "My Gemini", Provider: "gemini", BaseURL: srv.URL + "/gem/v1beta", APIKey: "${GEMINI_KEY}"},
			{Model: "anthropic.claude-sonnet-4-6-v1:0", DisplayName: "My Bedrock", Provider: "bedrock-converse", Bedrock: &RawBedrockRecord{AuthMethod: "aws-credentials", AWSRegion: "us-east-1", AWSProfile: "work", BedrockBaseURL: srv.URL}},
			{Model: "broken", Provider: "openai", BaseURL: srv.URL, APIKey: "YOUR_API_KEY"}, // skipped placeholder
		},
	}
	if err := client.SaveModels(doc); err != nil {
		t.Fatalf("SaveModels error = %v", err)
	}

	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("Models error = %v", err)
	}
	if len(models) != 5 {
		t.Fatalf("len(models) = %d, want 5 (placeholder must be skipped)", len(models))
	}

	byNative := make(map[string]provider.ModelInfo)
	for _, m := range models {
		byNative[m.NativeID] = m
	}

	if got := collectText(t, client, byNative["gpt-5.4"].ID); got != "from-openai" {
		t.Fatalf("openai text = %q", got)
	}
	if got := collectText(t, client, byNative["deepseek-chat"].ID); got != "from-chat" {
		t.Fatalf("chat text = %q", got)
	}
	if got := collectText(t, client, byNative["claude-sonnet-4-6"].ID); got != "from-anthropic" {
		t.Fatalf("anthropic text = %q", got)
	}
	if got := collectText(t, client, byNative["gemini-2.5-pro"].ID); got != "from-gemini" {
		t.Fatalf("gemini text = %q", got)
	}
	if got := collectText(t, client, byNative["anthropic.claude-sonnet-4-6-v1:0"].ID); got != "from-bedrock" {
		t.Fatalf("bedrock text = %q", got)
	}

	if seenAuth["openai"] != "Bearer sk-openai-env" {
		t.Fatalf("openai auth = %q", seenAuth["openai"])
	}
	if seenAuth["chat"] != "Bearer sk-chat-inline|trace-77" {
		t.Fatalf("chat auth/header = %q", seenAuth["chat"])
	}
	if seenAuth["anthropic"] != "sk-ant-sealed" {
		t.Fatalf("anthropic auth = %q", seenAuth["anthropic"])
	}
	if seenAuth["gemini"] != "AIza-ultra-test" {
		t.Fatalf("gemini auth = %q", seenAuth["gemini"])
	}
	if !strings.HasPrefix(seenAuth["bedrock"], "AWS4-HMAC-SHA256 Credential=AKIAWORK/20261211/us-east-1/bedrock/aws4_request,") {
		t.Fatalf("bedrock auth = %q", seenAuth["bedrock"])
	}

	providers, err := client.Providers()
	if err != nil || len(providers) != 5 {
		t.Fatalf("Providers() = %d, err = %v", len(providers), err)
	}
}

//endregion -----------------------------------------------------------------
// region Discovery & Error Tests -------------------------------------------

// TestDiscoverAndMissingEnv verifies model discovery for OpenAI/Gemini routes and missing env error handling.
// TestDiscoverAndMissingEnv 验证 OpenAI 与 Gemini 模型发现能力以及缺失环境变量时的错误分类。
func TestDiscoverAndMissingEnv(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5.4"}]}`))
		case "/v1beta/models":
			if r.Header.Get("x-goog-api-key") != "gem-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-4-carbon","displayName":"Gemini 4 Carbon","inputTokenLimit":1048576,"outputTokenLimit":32768,"supportedGenerationMethods":["generateContent"]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	client := New(Config{
		ModelsFile: filepath.Join(dir, "models.json"),
		HTTP:       provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		EnvLookup:  func(string) (string, bool) { return "", false },
	})

	openModels, err := client.Discover(context.Background(), RouteOpenAI, srv.URL+"/v1", "sk-test", nil)
	if err != nil || len(openModels) != 1 || openModels[0].NativeID != "gpt-5.4" || openModels[0].Caps.ContextSource != "catalog" {
		t.Fatalf("Discover openai = %+v, err = %v", openModels, err)
	}

	gemModels, err := client.Discover(context.Background(), RouteGemini, srv.URL+"/v1beta", "gem-secret", nil)
	if err != nil || len(gemModels) != 1 || gemModels[0].NativeID != "gemini-4-carbon" ||
		gemModels[0].Caps.ContextWindow != 1048576 || gemModels[0].Caps.ContextSource != "server" {
		t.Fatalf("Discover gemini = %+v, err = %v", gemModels, err)
	}

	// Verify real per-model reasoning effort matching (Gemini has no Max; Carbon has no XHigh).
	carbonEfforts, carbonClamped := ResolveModelEfforts(RouteGemini, "", "gemini-4-carbon", provider.EffortXHigh, false)
	if len(carbonEfforts) != 3 || carbonClamped != provider.EffortHigh {
		t.Fatalf("gemini-4-carbon efforts = (%v, %q), want [low medium high] clamped to high", carbonEfforts, carbonClamped)
	}
	neonEfforts, neonClamped := ResolveModelEfforts(RouteGemini, "", "gemini-4-neon", provider.EffortMax, false)
	if len(neonEfforts) != 4 || neonClamped != provider.EffortXHigh {
		t.Fatalf("gemini-4-neon efforts = (%v, %q), want [low medium high xhigh] clamped to xhigh", neonEfforts, neonClamped)
	}
	claudeEfforts, claudeClamped := ResolveModelEfforts(RouteAnthropic, "", "claude-opus-4-6", provider.EffortMax, false)
	if len(claudeEfforts) != 5 || claudeClamped != provider.EffortMax {
		t.Fatalf("claude-opus-4-6 efforts = (%v, %q), want [off low medium high max] keeping max", claudeEfforts, claudeClamped)
	}

	if err := client.SaveModels(ModelsDocument{CustomModels: []RawModelRecord{{
		Model: "gpt-5.4", Provider: "openai", BaseURL: srv.URL + "/v1", APIKey: "${UNSET_VAR}",
	}}}); err != nil {
		t.Fatalf("SaveModels error = %v", err)
	}
	err = client.Stream(context.Background(), provider.Request{ModelID: "api:gpt-5.4"}, func(provider.ModelData) error { return nil })
	if !provider.IsKind(err, provider.ErrAuth) {
		t.Fatalf("expected ErrAuth for unset env var, got %v", err)
	}

	// Verify TestConnection only tests connectivity on the exact configured URL without extra probes.
	elapsed, err := client.TestConnection(context.Background(), RouteGemini, srv.URL+"/v1beta", "gem-secret", nil)
	if err != nil || elapsed < 0 {
		t.Fatalf("TestConnection gemini = (%v, %v)", elapsed, err)
	}
	if got := effectiveRoute(RouteChat, "https://generativelanguage.googleapis.com/v1beta/"); got != RouteGemini {
		t.Fatalf("effectiveRoute(generativelanguage) = %q, want RouteGemini", got)
	}
	if got := effectiveRoute(RouteChat, "https://aiplatform.googleapis.com/v1/publishers/google"); got != RouteGemini {
		t.Fatalf("effectiveRoute(aiplatform) = %q, want RouteGemini", got)
	}
	if got := modelsBaseURL(RouteAnthropic, "https://api.anthropic.com"); got != "https://api.anthropic.com/v1" {
		t.Fatalf("modelsBaseURL(anthropic) = %q, want /v1 suffix", got)
	}
}

//endregion -----------------------------------------------------------------
