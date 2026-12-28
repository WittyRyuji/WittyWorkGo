/*
    WITTYCODE APPLICATION

	Consolidated unit tests for the Grok Build device-code OAuth backend

    File    : core/provider/grok/grok_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:57
	Note	: Verifies RFC 8628 polling (pending/slow_down/success), SecretBox reload, proxy headers, and EffortOff->none mapping.
*/

package grok

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wittycode/core/provider"
)

// region Device Sign-In & Proxy Stream Tests -------------------------------

// TestDeviceFlowSecretReloadAndProxyStream verifies full Grok device OAuth polling, SecretBox reload, and Responses streaming.
// TestDeviceFlowSecretReloadAndProxyStream 验证完整设备码轮询（含 pending 与 slow_down）、SecretBox 重启加载及代理头流式推理。
func TestDeviceFlowSecretReloadAndProxyStream(t *testing.T) {
	var pollCount atomic.Int32
	var gotHeaders http.Header
	var gotBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":               "dev_code_99",
				"user_code":                 "ABCD-EFGH",
				"verification_uri":          "https://auth.x.ai/device",
				"verification_uri_complete": "https://auth.x.ai/device?user_code=ABCD-EFGH",
				"expires_in":                300,
				"interval":                  1,
			})

		case "/oauth2/token":
			_ = r.ParseForm()
			if r.FormValue("grant_type") == "refresh_token" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "grok_access_refreshed",
					"refresh_token": "grok_refresh_2",
					"expires_in":    3600,
				})
				return
			}
			n := pollCount.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			if n == 2 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"slow_down"}`))
				return
			}
			if n == 3 {
				// Simulate a transient upstream 503 hiccup; polling must survive without losing user_code.
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`service busy`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "grok_access_1",
				"refresh_token": "grok_refresh_1",
				"expires_in":    3600,
			})

		case "/v1/models":
			// Reproduces real xAI proxy response where reasoning_efforts contains JSON objects instead of plain strings.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":                       "grok-4.7",
						"api_backend":              "responses",
						"context_window":           500000,
						"supports_tools":           true,
						"supports_images":          true,
						"reasoning_efforts":        []map[string]any{{"effort": "low"}, {"effort": "medium"}, {"effort": "high"}},
						"default_reasoning_effort": "high",
					},
					{"id": "grok-video-gen", "api_backend": "video", "supports_tools": true},
					{"id": "grok-imagine-v2", "supports_tools": true},
					{"id": "grok-multi-agent", "supports_tools": true},
				},
			})

		case "/v1/responses":
			gotHeaders = r.Header.Clone()
			gotBody, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"hello from grok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"gr1\"}}\n\n")

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	storeFile := filepath.Join(dir, "grok.json")
	box, err := provider.NewSecretBox(dir)
	if err != nil {
		t.Fatalf("NewSecretBox error = %v", err)
	}

	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	client := New(Config{
		StoreFile:    storeFile,
		AuthOrigin:   srv.URL,
		ProxyBaseURL: srv.URL + "/v1",
		HTTP:         provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		SecretBox:    box,
		PollInterval: 5 * time.Millisecond,
		Now:          func() time.Time { return now },
	})

	ch, err := client.StartSignIn(context.Background())
	if err != nil {
		t.Fatalf("StartSignIn error = %v", err)
	}
	if ch.UserCode != "ABCD-EFGH" || !strings.Contains(ch.AuthURL, "ABCD-EFGH") {
		t.Fatalf("unexpected device challenge: %+v", ch)
	}

	if err := client.WaitSignIn(context.Background()); err != nil {
		t.Fatalf("WaitSignIn error = %v", err)
	}
	if pollCount.Load() != 4 {
		t.Fatalf("pollCount = %d, want 4 (pending -> slow_down -> transient 503 -> success)", pollCount.Load())
	}

	models, err := client.Models(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "grok:grok-4.7" {
		t.Fatalf("filtered Models() = %+v, err = %v", models, err)
	}

	// Re-instantiate client from disk to confirm SecretBox reload works and expired tokens refresh.
	reloaded := New(Config{
		StoreFile:    storeFile,
		AuthOrigin:   srv.URL,
		ProxyBaseURL: srv.URL + "/v1",
		HTTP:         provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		SecretBox:    box,
		Now:          func() time.Time { return now.Add(2 * time.Hour) },
	})

	var out strings.Builder
	err = reloaded.Stream(context.Background(), provider.Request{
		ModelID:     "grok:grok-4.7",
		SessionID:   "sess_1",
		ServiceTier: "priority",
		Effort:      provider.EffortOff,
		Shape:       provider.Shape{CacheKey: true},
		Messages:    []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}}},
	}, func(d provider.ModelData) error {
		if d.Kind == provider.DataTextDone {
			out.WriteString(d.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reloaded.Stream error = %v", err)
	}
	if out.String() != "hello from grok" {
		t.Fatalf("stream text = %q", out.String())
	}
	if gotHeaders.Get("Authorization") != "Bearer grok_access_refreshed" ||
		gotHeaders.Get("X-XAI-Token-Auth") != ProxyTokenAuthValue ||
		gotHeaders.Get("x-grok-client-version") != ProxyClientVersion ||
		gotHeaders.Get("x-grok-model-override") != "grok-4.7" ||
		gotHeaders.Get("x-grok-conv-id") != "sess_1" {
		t.Fatalf("unexpected proxy headers: %v", gotHeaders)
	}

	bodyStr := string(gotBody)
	if strings.Contains(bodyStr, `"prompt_cache_key"`) || strings.Contains(bodyStr, `"service_tier"`) {
		t.Fatalf("OpenAI-only fields leaked into Grok payload: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, `"effort":"none"`) {
		t.Fatalf("expected EffortOff mapped to effort=none in Grok payload: %s", bodyStr)
	}

	if err := reloaded.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut error = %v", err)
	}
	st, _ := reloaded.AccountStatus(context.Background())
	if st.State != "signed_out" {
		t.Fatalf("status after SignOut = %+v", st)
	}
}

//endregion -----------------------------------------------------------------
