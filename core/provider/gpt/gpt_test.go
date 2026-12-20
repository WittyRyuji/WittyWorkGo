/*
    WITTYCODE APPLICATION

	Consolidated unit tests for the ChatGPT Plan SIWC OAuth backend

    File    : core/provider/gpt/gpt_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:44
	Note	: Exercises PKCE callback sign-in, concurrent refresh serialization, 401 pre-stream retry, and model discovery.
*/

package gpt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wittycode/core/provider"
)

// region Test Helpers ------------------------------------------------------

// makeFakeIDToken creates an unsigned JWT string carrying the provided claims payload for testing.
// makeFakeIDToken 生成携带指定 OIDC 声明载荷的测试用 JWT 字符串。
func makeFakeIDToken(claims JWTClaims) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	raw, _ := json.Marshal(claims)
	body := base64.RawURLEncoding.EncodeToString(raw)
	return hdr + "." + body + ".sig"
}

//endregion -----------------------------------------------------------------
// region Sign-In, Refresh & Streaming Tests --------------------------------

// TestSIWCSignInModelsAndSignOut verifies full PKCE loopback sign-in, SecretBox sealing, models fetch, and sign-out revoke.
// TestSIWCSignInModelsAndSignOut 验证完整 PKCE 本地回调登录、SecretBox 加密落盘、目录拉取与退出吊销。
func TestSIWCSignInModelsAndSignOut(t *testing.T) {
	var revoked atomic.Bool
	var lastNonce atomic.Value
	var lastVerifier atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/oauth/token":
			_ = r.ParseForm()
			lastVerifier.Store(r.FormValue("code_verifier"))
			nonce, _ := lastNonce.Load().(string)
			idTok := makeFakeIDToken(JWTClaims{
				Issuer:  "http://" + r.Host,
				Subject: "user-123",
				Email:   "tester@example.com",
				Nonce:   nonce,
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id_token":      idTok,
				"access_token":  "acc_initial",
				"refresh_token": "ref_initial",
				"token_type":    "Bearer",
				"expires_in":    3600,
				"scope":         strings.Join(DefaultScopes, " "),
			})

		case "/api/accounts/oauth/revoke":
			revoked.Store(true)
			w.WriteHeader(http.StatusOK)

		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer acc_initial" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"slug": "gpt-5.4", "display_name": "GPT 5.4", "visibility": "list", "default_reasoning_level": "medium", "supported_reasoning_levels": []string{"low", "medium", "high"}},
					{"slug": "hidden-internal", "visibility": "hide"},
				},
			})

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

	client := New(Config{
		StoreDir:  dir,
		BaseURL:   srv.URL + "/v1",
		Endpoints: EndpointsForIssuer(srv.URL, srv.URL+"/v1"),
		HTTP:      provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		SecretBox: box,
	})

	// Before sign-in, Models returns fallback entries.
	fb, err := client.Models(context.Background())
	if err != nil || len(fb) == 0 {
		t.Fatalf("fallback Models() = %d, err = %v", len(fb), err)
	}

	challenge, err := client.StartSignIn(context.Background())
	if err != nil {
		t.Fatalf("StartSignIn error = %v", err)
	}
	parsedAuth, err := url.Parse(challenge.AuthURL)
	if err != nil {
		t.Fatalf("parse AuthURL: %v", err)
	}
	q := parsedAuth.Query()
	if q.Get("client_id") != RegistrationClientID || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected authorize query: %v", q)
	}
	lastNonce.Store(q.Get("nonce"))

	// Simulate browser redirect back to ephemeral 127.0.0.1 callback server.
	cbURL := fmt.Sprintf("%s?code=auth_code_1&state=%s&client_id=oaiapp_test99", q.Get("redirect_uri"), url.QueryEscape(q.Get("state")))
	resp, err := http.Get(cbURL)
	if err != nil {
		t.Fatalf("GET callback error = %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback status = %d, want 200", resp.StatusCode)
	}

	rec, err := client.WaitSignIn(context.Background())
	if err != nil {
		t.Fatalf("WaitSignIn error = %v", err)
	}
	if rec.Email != "tester@example.com" || rec.ClientID != "oaiapp_test99" || !rec.PlanEnabled() {
		t.Fatalf("unexpected AccountRecord: %+v", rec)
	}
	if verifier, _ := lastVerifier.Load().(string); PKCEChallenge(verifier) != q.Get("code_challenge") {
		t.Fatalf("PKCE challenge/verifier mismatch")
	}

	status, err := client.AccountStatus(context.Background())
	if err != nil || status.State != "signed_in" || status.Email != "tester@example.com" {
		t.Fatalf("AccountStatus = %+v, err = %v", status, err)
	}

	// Live /v1/models should return only visibility=list models.
	live, err := client.Models(context.Background())
	if err != nil || len(live) != 1 || live[0].NativeID != "gpt-5.4" {
		t.Fatalf("live Models() = %+v, err = %v", live, err)
	}

	if err := client.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut error = %v", err)
	}
	if !revoked.Load() {
		t.Fatalf("expected revoke endpoint to be called on SignOut")
	}
	after, _ := client.AccountStatus(context.Background())
	if after.State != "signed_out" {
		t.Fatalf("status after SignOut = %+v, want signed_out", after)
	}
}

// TestConcurrentRefreshAnd401Retry verifies single-flight token refresh and pre-stream 401 retry behavior.
// TestConcurrentRefreshAnd401Retry 验证并发令牌刷新去重与首包前 401 自动刷新重试（首包后绝不重发）。
func TestConcurrentRefreshAnd401Retry(t *testing.T) {
	var refreshCalls atomic.Int32
	var streamCalls atomic.Int32
	var gotOriginator, gotSessionHeader string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/oauth/token":
			n := refreshCalls.Add(1)
			time.Sleep(30 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  fmt.Sprintf("acc_v%d", n),
				"refresh_token": fmt.Sprintf("ref_v%d", n),
				"token_type":    "Bearer",
				"expires_in":    3600,
				"scope":         strings.Join(DefaultScopes, " "),
			})

		case "/v1/responses":
			attempt := streamCalls.Add(1)
			if r.Header.Get("Authorization") == "Bearer acc_v1" && attempt == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"token expired"}}`))
				return
			}
			gotOriginator = r.Header.Get("originator")
			gotSessionHeader = r.Header.Get("session_id")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"recovered\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\"}}\n\n")
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	client := New(Config{
		StoreDir:   dir,
		BaseURL:    srv.URL + "/v1",
		Endpoints:  EndpointsForIssuer(srv.URL, srv.URL+"/v1"),
		Originator: "wittycode",
		HTTP:       provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		Now:        func() time.Time { return now },
	})

	// Seed an already-expired token so concurrent callers trigger refresh.
	if err := client.Store().SaveAndActivate(AccountRecord{
		ClientID:     "oaiapp_c1",
		Email:        "user@example.com",
		AccessToken:  "acc_expired",
		RefreshToken: "ref_0",
		ExpiresIn:    60,
		Scopes:       DefaultScopes,
		SavedAt:      float64(now.Add(-2 * time.Hour).Unix()),
	}); err != nil {
		t.Fatalf("SaveAndActivate error = %v", err)
	}

	const workers = 5
	var wg sync.WaitGroup
	tokens := make([]string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tok, err := client.Store().AccessToken(context.Background(), "oaiapp_c1", "")
			if err != nil {
				t.Errorf("worker %d AccessToken error = %v", idx, err)
				return
			}
			tokens[idx] = tok
		}(i)
	}
	wg.Wait()

	if refreshCalls.Load() != 1 {
		t.Fatalf("concurrent refreshCalls = %d, want 1", refreshCalls.Load())
	}
	for i, tok := range tokens {
		if tok != "acc_v1" {
			t.Fatalf("worker %d token = %q, want acc_v1", i, tok)
		}
	}

	// Stream with acc_v1 gets HTTP 401 -> forces second refresh (acc_v2) -> succeeds on retry.
	var text strings.Builder
	err := client.Stream(context.Background(), provider.Request{
		ModelID:   "gpt:gpt-5.4@priority",
		SessionID: "sess_abc123",
		Shape:     provider.DefaultShape(),
		Messages:  []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "hi"}}}},
	}, func(d provider.ModelData) error {
		if d.Kind == provider.DataTextDone {
			text.WriteString(d.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Stream error = %v", err)
	}
	if text.String() != "recovered" {
		t.Fatalf("stream text = %q, want recovered", text.String())
	}
	if refreshCalls.Load() != 2 || streamCalls.Load() != 2 {
		t.Fatalf("expected 2 refreshes and 2 stream attempts, got refresh=%d stream=%d", refreshCalls.Load(), streamCalls.Load())
	}
	if gotOriginator != "wittycode" || gotSessionHeader != "sess_abc123" {
		t.Fatalf("unexpected headers: originator=%q session_id=%q", gotOriginator, gotSessionHeader)
	}
}

// TestFetchLiveModelsErrorsOnUnreachableAndAuthFailure verifies FetchLiveModels surfaces live auth/network errors instead of returning synthetic fallbacks.
// TestFetchLiveModelsErrorsOnUnreachableAndAuthFailure 验证 FetchLiveModels 在未登录、鉴权失败或网络不可达时返回真实错误而不静默回退占位模型。
func TestFetchLiveModelsErrorsOnUnreachableAndAuthFailure(t *testing.T) {
	var statusCode atomic.Int32
	statusCode.Store(http.StatusUnauthorized)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			code := int(statusCode.Load())
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			if code == http.StatusOK {
				_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-6.3-astra","display_name":"GPT-6.3-Astra"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"error":{"message":"token revoked"}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	now := time.Unix(1_700_000_000, 0).UTC()
	dir := t.TempDir()
	client := New(Config{
		StoreDir:   dir,
		BaseURL:    srv.URL + "/v1",
		Endpoints:  EndpointsForIssuer(srv.URL, srv.URL+"/v1"),
		HTTP:       provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		CatalogTTL: time.Minute,
		Now:        func() time.Time { return now },
	})

	// 1. Signed out must return an auth error.
	if _, err := client.FetchLiveModels(context.Background()); err == nil {
		t.Fatalf("expected FetchLiveModels error when signed out")
	}

	// 2. Signed in + HTTP 401 must return an error (NOT fallbackPlanModels).
	if err := client.Store().SaveAndActivate(AccountRecord{
		Email:        "tester@example.com",
		ClientID:     "client_live_test",
		AccessToken:  "acc_live",
		RefreshToken: "ref_live",
		TokenType:    "Bearer",
		ExpiresIn:    3600,
		Scopes:       DefaultScopes,
		SavedAt:      float64(now.Unix()),
	}); err != nil {
		t.Fatalf("save account: %v", err)
	}
	if _, err := client.FetchLiveModels(context.Background()); err == nil {
		t.Fatalf("expected FetchLiveModels error on HTTP 401")
	}

	// 3. HTTP 200 returns the real catalog.
	statusCode.Store(http.StatusOK)
	models, err := client.FetchLiveModels(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "gpt:gpt-6.3-astra" {
		t.Fatalf("FetchLiveModels(200) = (%+v, %v)", models, err)
	}

	// 4. Closed/unreachable server must return an error instead of cached/fallback models.
	srv.Close()
	if _, err := client.FetchLiveModels(context.Background()); err == nil {
		t.Fatalf("expected FetchLiveModels error when server is unreachable")
	}
}

// TestFetchLiveModelsRefreshesStaleTokenOn401 verifies FetchLiveModels forces one refresh-token rotation
// and retries GET /models with the originator header when a cached access token returns HTTP 401 on cold start.
// TestFetchLiveModelsRefreshesStaleTokenOn401 验证冷启动遇到 401 失效 Access Token 时，FetchLiveModels 自动触发一次令牌刷新并携带 originator 头重试成功。
func TestFetchLiveModelsRefreshesStaleTokenOn401(t *testing.T) {
	var refreshCalls atomic.Int32
	var modelCalls atomic.Int32
	var sawOriginator atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/accounts/oauth/token":
			refreshCalls.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"access_token":"acc_fresh_2","refresh_token":"ref_fresh_2","expires_in":3600}`))
		case "/v1/models":
			modelCalls.Add(1)
			if r.Header.Get("originator") == "wittywork" {
				sawOriginator.Store(true)
			}
			if r.Header.Get("Authorization") != "Bearer acc_fresh_2" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"stale access token"}}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.4","display_name":"GPT-5.4"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Unix(1_700_000_000, 0).UTC()
	client := New(Config{
		StoreDir:   t.TempDir(),
		BaseURL:    srv.URL + "/v1",
		Endpoints:  EndpointsForIssuer(srv.URL, srv.URL+"/v1"),
		Originator: "wittywork",
		HTTP:       provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
		Now:        func() time.Time { return now },
	})
	if err := client.Store().SaveAndActivate(AccountRecord{
		Email:        "coldstart@example.com",
		ClientID:     "client_cold_1",
		AccessToken:  "acc_stale_1",
		RefreshToken: "ref_stale_1",
		TokenType:    "Bearer",
		ExpiresIn:    3600,
		Scopes:       DefaultScopes,
		SavedAt:      float64(now.Unix()),
	}); err != nil {
		t.Fatalf("SaveAndActivate: %v", err)
	}

	models, err := client.FetchLiveModels(context.Background())
	if err != nil {
		t.Fatalf("FetchLiveModels expected 401 refresh recovery, got err = %v", err)
	}
	if len(models) != 1 || models[0].ID != "gpt:gpt-5.4" {
		t.Fatalf("unexpected models: %+v", models)
	}
	if refreshCalls.Load() != 1 || modelCalls.Load() != 2 || !sawOriginator.Load() {
		t.Fatalf("calls = (refresh=%d, models=%d, originator=%v), want (1, 2, true)", refreshCalls.Load(), modelCalls.Load(), sawOriginator.Load())
	}
}

// TestOAuthCallbackCSRFStateBeforeError verifies that a forged ?error= callback with a mismatched CSRF state returns HTTP 400 without aborting the active sign-in session.
// TestOAuthCallbackCSRFStateBeforeError 验证伪造的 ?error= 回调在 state 不匹配时仅返回 400 且不会中止正在进行的登录会话。
func TestOAuthCallbackCSRFStateBeforeError(t *testing.T) {
	client := New(Config{
		StoreDir: t.TempDir(),
		HTTP:     provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second}),
	})
	sess := &signInSession{
		state:        "expected_csrf_state_token",
		initClientID: "issued_client_abc",
		doneCh:       make(chan signInResult, 1),
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:1455/auth/callback?error=access_denied&state=wrong_state", nil)
	rec := httptest.NewRecorder()
	sess.handleCallback(context.Background(), client, rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "state mismatch") {
		t.Fatalf("forged error callback = (%d, %q), want (400, state mismatch)", rec.Code, rec.Body.String())
	}
	select {
	case outcome := <-sess.doneCh:
		t.Fatalf("forged callback with wrong state unexpectedly finished signInSession: %+v", outcome)
	default:
	}
}

//endregion -----------------------------------------------------------------
