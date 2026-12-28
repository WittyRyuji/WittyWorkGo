/*
    WITTYCODE APPLICATION

	Consolidated unit tests for the BYOK core/provider/api backend

    File    : core/provider/api/api_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/21 - 21:05
	Note	: Exercises supported wire routes (OpenAI Responses, Chat Completions, Gemini), SecretBox sealing, env expansion, discovery, and Apache 2.0-NC direct Anthropic/Bedrock rejection.
*/

package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wittycode/core/provider"
)

// region Test Helpers ------------------------------------------------------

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
// region Supported-Route Streaming & Store Tests ---------------------------

// TestSupportedRoutesAndNoClaudeDirectRejection verifies OpenAI, Chat, and Gemini routes plus rejection of retired Anthropic/Bedrock endpoints.
// TestSupportedRoutesAndNoClaudeDirectRejection 端到端验证三种受支持协议路由、SecretBox 密钥加解密、环境变量展开，并验证直连 Anthropic/Bedrock 被拒绝。
func TestSupportedRoutesAndNoClaudeDirectRejection(t *testing.T) {
	seenAuth := make(map[string]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/openai/responses":
			seenAuth["openai"] = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"from-openai\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\"}}\n\n")

		case "/chat/chat/completions":
			seenAuth["chat"] = r.Header.Get("Authorization") + "|" + r.Header.Get("X-Trace")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"choices\":[{\"delta\":{\"content\":\"from-chat\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")

		case "/gem/v1beta/models/gemini-2.5-pro:streamGenerateContent":
			seenAuth["gemini"] = r.Header.Get("x-goog-api-key")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"responseId\":\"g1\",\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"from-gemini\"}]},\"finishReason\":\"STOP\"}]}\n\n")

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

	envMap := map[string]string{
		"OPENAI_KEY": "sk-openai-env",
		"TRACE_TAG":  "trace-77",
	}

	client := New(Config{
		ModelsFile: filepath.Join(dir, "models.json"),
		HTTP:       provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		SecretBox:  box,
		EnvLookup:  func(k string) (string, bool) { v, ok := envMap[k]; return v, ok },
		Now:        func() time.Time { return time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC) },
	})

	sealedGemKey, err := client.SealKey("AIza-sealed-gem", RouteGemini, srv.URL+"/gem/v1beta")
	if err != nil {
		t.Fatalf("SealKey error = %v", err)
	}

	doc := ModelsDocument{
		CustomModels: []RawModelRecord{
			{Model: "gpt-5.4", DisplayName: "My GPT", Provider: "openai", BaseURL: srv.URL + "/openai", APIKey: "${OPENAI_KEY}"},
			{Model: "deepseek-chat", DisplayName: "My Chat", Provider: "generic-chat-completion-api", BaseURL: srv.URL + "/chat", APIKey: "sk-chat-inline", ExtraHeaders: map[string]string{"X-Trace": "${TRACE_TAG}"}},
			{Model: "gemini-2.5-pro", DisplayName: "My Gemini", Provider: "gemini", BaseURL: srv.URL + "/gem/v1beta", SealedAPIKey: sealedGemKey},
			// Retired Anthropic, Bedrock, and api.anthropic.com direct entries must be filtered out automatically.
			{Model: "claude-sonnet-4-6", DisplayName: "Retired Anthropic", Provider: "anthropic", BaseURL: "https://api.anthropic.com", APIKey: "sk-ant"},
			{Model: "claude-via-chat-direct", DisplayName: "Direct Anthropic Host", Provider: "generic-chat-completion-api", BaseURL: "https://api.anthropic.com/v1", APIKey: "sk-ant"},
			{Model: "anthropic.claude-sonnet-4-6-v1:0", DisplayName: "Retired Bedrock", Provider: "bedrock-converse", Bedrock: &RawBedrockRecord{AuthMethod: "aws-credentials", AWSRegion: "us-east-1"}},
			{Model: "broken", Provider: "openai", BaseURL: srv.URL, APIKey: "YOUR_API_KEY"},
		},
	}
	if err := client.SaveModels(doc); err != nil {
		t.Fatalf("SaveModels error = %v", err)
	}

	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("Models error = %v", err)
	}
	if len(models) != 3 {
		t.Fatalf("len(models) = %d, want 3 (Anthropic, Bedrock, and placeholder records must be skipped)", len(models))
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
	if got := collectText(t, client, byNative["gemini-2.5-pro"].ID); got != "from-gemini" {
		t.Fatalf("gemini text = %q", got)
	}

	if seenAuth["openai"] != "Bearer sk-openai-env" {
		t.Fatalf("openai auth = %q", seenAuth["openai"])
	}
	if seenAuth["chat"] != "Bearer sk-chat-inline|trace-77" {
		t.Fatalf("chat auth/header = %q", seenAuth["chat"])
	}
	if seenAuth["gemini"] != "AIza-sealed-gem" {
		t.Fatalf("gemini auth = %q", seenAuth["gemini"])
	}

	providers, err := client.Providers()
	if err != nil || len(providers) != 3 {
		t.Fatalf("Providers() = %d, err = %v, want 3", len(providers), err)
	}

	// Adversarial assertions: Discover and TestConnection must reject Anthropic/Bedrock routes and api.anthropic.com URLs.
	if _, err := client.Discover(context.Background(), RouteAnthropic, srv.URL, "sk", nil); !provider.IsKind(err, provider.ErrInvalidRequest) {
		t.Fatalf("Discover(RouteAnthropic) = %v, want ErrInvalidRequest", err)
	}
	if _, err := client.Discover(context.Background(), RouteChat, "https://api.anthropic.com/v1", "sk", nil); !provider.IsKind(err, provider.ErrInvalidRequest) {
		t.Fatalf("Discover(api.anthropic.com) = %v, want ErrInvalidRequest", err)
	}
	if _, err := client.TestConnection(context.Background(), RouteBedrock, srv.URL, "sk", nil); !provider.IsKind(err, provider.ErrInvalidRequest) {
		t.Fatalf("TestConnection(RouteBedrock) = %v, want ErrInvalidRequest", err)
	}
	if _, err := client.TestConnection(context.Background(), RouteChat, "https://api.anthropic.com/v1", "sk", nil); !provider.IsKind(err, provider.ErrInvalidRequest) {
		t.Fatalf("TestConnection(api.anthropic.com) = %v, want ErrInvalidRequest", err)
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

	// Verify real per-model reasoning effort matching (including third-party catalog lookup for OpenRouter/ACP models).
	carbonEfforts, carbonClamped := ResolveModelEfforts(RouteGemini, "", "gemini-4-carbon", provider.EffortXHigh, false)
	if len(carbonEfforts) != 3 || carbonClamped != provider.EffortHigh {
		t.Fatalf("gemini-4-carbon efforts = (%v, %q), want [low medium high] clamped to high", carbonEfforts, carbonClamped)
	}
	neonEfforts, neonClamped := ResolveModelEfforts(RouteGemini, "", "gemini-4-neon", provider.EffortMax, false)
	if len(neonEfforts) != 4 || neonClamped != provider.EffortXHigh {
		t.Fatalf("gemini-4-neon efforts = (%v, %q), want [low medium high xhigh] clamped to xhigh", neonEfforts, neonClamped)
	}
	thirdPartyEfforts, thirdPartyClamped := ResolveModelEfforts(RouteChat, "https://openrouter.ai/api/v1", "claude-opus-4-6", provider.EffortMax, false)
	if len(thirdPartyEfforts) != 5 || thirdPartyClamped != provider.EffortMax {
		t.Fatalf("third-party catalog claude-opus-4-6 efforts = (%v, %q), want [off low medium high max] keeping max", thirdPartyEfforts, thirdPartyClamped)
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
	if !isXAIHost("https://api.x.ai/v1") || !isXAIHost("https://proxy.x.ai/v1") || isXAIHost("https://api.openai.com/v1") {
		t.Fatalf("isXAIHost classification mismatch")
	}
}

//endregion -----------------------------------------------------------------
