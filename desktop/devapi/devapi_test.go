/*
    WITTYCODE APPLICATION

	Unit tests for the development-only loopback HTTP JSON-RPC + SSE bridge (package devapi)

    File    : desktop/devapi/devapi_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:45
	Note	: Verifies loopback-only CORS validation, all 6 service RPC routes, SSE streaming, and graceful shutdown.
*/

package devapi

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wittycode/desktop"
)

// region Dev Loopback API & CORS Tests -------------------------------------

// TestRPCAndLoopbackCORS verifies POST /api/call dispatch across services and strict loopback-only CORS.
// TestRPCAndLoopbackCORS 验证开发期环回 JSON-RPC 分发与严格仅放行本机来源的 CORS 限制。
func TestRPCAndLoopbackCORS(t *testing.T) {
	app, err := desktop.NewApp(desktop.Config{
		DataRoot:    t.TempDir(),
		AppVersion:  "0.1.0-devtest",
		AAFPathFunc: func() string { return filepath.Join(t.TempDir(), "absent.json") },
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	hub := NewSSEEventHub()
	tok := "test-dev-token-123"
	handler := NewHandlerWithToken(app, hub, tok)

	// 1. Bootstrap RPC with loopback Host + Origin + JSON Content-Type + Bearer token returns real version.
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18473/api/call", strings.NewReader(`{"method":"wittycode/desktop/service.Settings.Bootstrap","args":[]}`))
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"0.1.0-devtest"`) {
		t.Fatalf("Bootstrap RPC = (%d, %s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "http://127.0.0.1:5173" {
		t.Fatalf("expected loopback CORS header, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}

	// 2. Non-loopback Origin must be rejected with 403 Forbidden (defeats cross-origin CSRF).
	evilReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18473/api/call", strings.NewReader(`{"method":"wittycode/desktop/aaf.Bridge.Probe","args":[]}`))
	evilReq.Header.Set("Origin", "https://evil.example.com")
	evilReq.Header.Set("Content-Type", "application/json")
	evilReq.Header.Set("Authorization", "Bearer "+tok)
	evilRec := httptest.NewRecorder()
	handler.ServeHTTP(evilRec, evilReq)
	if evilRec.Code != http.StatusForbidden || evilRec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("non-loopback origin must return 403 without CORS, got (%d, %q)", evilRec.Code, evilRec.Header().Get("Access-Control-Allow-Origin"))
	}

	// 2b. Non-loopback Host (DNS rebinding) must return 403 Forbidden.
	rebindReq := httptest.NewRequest(http.MethodPost, "http://evil.attacker.test:18473/api/call", strings.NewReader(`{"method":"wittycode/desktop/service.Settings.Bootstrap","args":[]}`))
	rebindReq.Header.Set("Content-Type", "application/json")
	rebindReq.Header.Set("Authorization", "Bearer "+tok)
	rebindRec := httptest.NewRecorder()
	handler.ServeHTTP(rebindRec, rebindReq)
	if rebindRec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback Host must return 403, got %d", rebindRec.Code)
	}

	// 2c. Non-JSON Content-Type (form/text CSRF) must return 415 Unsupported Media Type.
	ctReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18473/api/call", strings.NewReader(`{"method":"wittycode/desktop/service.Settings.Bootstrap","args":[]}`))
	ctReq.Header.Set("Content-Type", "text/plain")
	ctReq.Header.Set("Authorization", "Bearer "+tok)
	ctRec := httptest.NewRecorder()
	handler.ServeHTTP(ctRec, ctReq)
	if ctRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain Content-Type must return 415, got %d", ctRec.Code)
	}

	// 2d. Missing Bearer token must return 401 Unauthorized.
	noAuthReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18473/api/call", strings.NewReader(`{"method":"wittycode/desktop/service.Settings.Bootstrap","args":[]}`))
	noAuthReq.Header.Set("Content-Type", "application/json")
	noAuthRec := httptest.NewRecorder()
	handler.ServeHTTP(noAuthRec, noAuthReq)
	if noAuthRec.Code != http.StatusUnauthorized {
		t.Fatalf("missing Bearer token must return 401, got %d", noAuthRec.Code)
	}

	// 3. Unknown RPC method returns structured RuntimeError.
	unkReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18473/api/call", strings.NewReader(`{"method":"wittycode/desktop/service.Nope","args":[]}`))
	unkReq.Header.Set("Content-Type", "application/json")
	unkReq.Header.Set("Authorization", "Bearer "+tok)
	unkRec := httptest.NewRecorder()
	handler.ServeHTTP(unkRec, unkReq)
	if unkRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown method status = %d, want 422", unkRec.Code)
	}

	// 4. Security regression: crafted prefix-spoofed origins MUST NOT pass isLoopbackOrigin.
	for _, spoof := range []string{
		"http://localhost:80.evil.com",
		"http://127.0.0.1:80.attacker.test",
		"http://user@127.0.0.1:5173",
		"http://127.0.0.1:5173/path",
		"https://127.0.0.1:5173",
	} {
		if isLoopbackOrigin(spoof) {
			t.Fatalf("CORS bypass: isLoopbackOrigin(%q) returned true", spoof)
		}
	}
	for _, valid := range []string{"http://127.0.0.1:5173", "http://localhost:3000", "http://[::1]:5173", "http://localhost"} {
		if !isLoopbackOrigin(valid) {
			t.Fatalf("expected valid loopback origin %q to pass", valid)
		}
	}
}

// TestRoutesSSEAndServeLifecycle verifies all 6 service RPC routes, SSE event delivery, and live Serve lifecycle.
// TestRoutesSSEAndServeLifecycle 验证全部 6 个业务服务的开发期 RPC 路由、SSE 事件中心推送及 Serve 环回启停。
func TestRoutesSSEAndServeLifecycle(t *testing.T) {
	app, err := desktop.NewApp(desktop.Config{
		DataRoot:    t.TempDir(),
		AppVersion:  "0.1.0-routes",
		AAFPathFunc: func() string { return filepath.Join(t.TempDir(), "absent-aaf.json") },
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	hub := NewSSEEventHub()
	apiHandler := NewHandler(app, hub)

	healthRec := httptest.NewRecorder()
	apiHandler.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18473/api/health", nil))
	if healthRec.Code != http.StatusOK || !strings.Contains(healthRec.Body.String(), `"ok":true`) {
		t.Fatalf("/api/health = (%d, %s)", healthRec.Code, healthRec.Body.String())
	}

	optReq := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:18473/api/call", nil)
	optReq.Header.Set("Origin", "http://localhost:5173")
	optRec := httptest.NewRecorder()
	apiHandler.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS = %d, want 204", optRec.Code)
	}

	rpcCalls := []string{
		`{"method":"wittycode/desktop/service.Window.Minimize","args":[]}`,
		`{"method":"wittycode/desktop/service.Window.ToggleMaximize","args":[]}`,
		`{"method":"wittycode/desktop/service.Window.StartResize","args":["se"]}`,
		`{"method":"wittycode/desktop/service.Window.PickDirectory","args":["Select"]}`,
		`{"method":"wittycode/desktop/service.Window.PickFile","args":[{"title":"Pick"}]}`,
		`{"method":"wittycode/desktop/service.Window.SyncEmbeddedBrowser","args":[{"visible":false}]}`,
		`{"method":"wittycode/desktop/service.Window.EmbeddedBrowserNav","args":["reload"]}`,
		`{"method":"wittycode/desktop/service.Window.ProbeEmbedURL","args":["http://127.0.0.1:5173"]}`,
		`{"method":"wittycode/desktop/service.Settings.LocaleBundle","args":["zh-CN"]}`,
		`{"method":"wittycode/desktop/service.Settings.Interface","args":[]}`,
		`{"method":"wittycode/desktop/service.Settings.RuntimePrefs","args":[]}`,
		`{"method":"wittycode/desktop/service.Settings.CheckForUpdates","args":[]}`,
		`{"method":"wittycode/desktop/service.Settings.StorageStats","args":[]}`,
		`{"method":"wittycode/desktop/service.Provider.ListProviders","args":[]}`,
		`{"method":"wittycode/desktop/service.Provider.ListModels","args":[false]}`,
		`{"method":"wittycode/desktop/service.Provider.AcpStatus","args":["factory"]}`,
		`{"method":"wittycode/desktop/service.Session.ListCatalog","args":[{}]}`,
		`{"method":"wittycode/desktop/service.Workspace.ListWorkspaces","args":[]}`,
		`{"method":"wittycode/desktop/service.Workspace.ListProjects","args":[]}`,
		`{"method":"wittycode/desktop/service.Workspace.FormatContent","args":[{"path":"a.json","content":"{\"k\":1}"}]}`,
		`{"method":"wittycode/desktop/aaf.Bridge.Status","args":[]}`,
		`{"method":"wittycode/desktop/aaf.Bridge.SetEnabled","args":[false]}`,
	}
	for _, body := range rpcCalls {
		rec := httptest.NewRecorder()
		callReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18473/api/call", strings.NewReader(body))
		callReq.Header.Set("Content-Type", "application/json")
		apiHandler.ServeHTTP(rec, callReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("RPC %s failed: status=%d body=%s", body, rec.Code, rec.Body.String())
		}
	}

	// Non-loopback bind must be rejected strictly.
	if err := Serve(context.Background(), "0.0.0.0:18473", desktop.LaunchConfig{DataRoot: t.TempDir()}, nil); err == nil {
		t.Fatalf("Serve must reject non-loopback 0.0.0.0")
	}

	// Pick an ephemeral free loopback port because ValidateLoopbackAddr enforces port 1..65535.
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate loopback test port: %v", err)
	}
	freeAddr := probeLn.Addr().String()
	_ = probeLn.Close()

	type readyInfo struct {
		addr  string
		token string
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	readyCh := make(chan readyInfo, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- ServeWithReady(srvCtx, freeAddr, desktop.LaunchConfig{DataRoot: t.TempDir(), AppVersion: "0.1.0-sse"}, func(addr, token string) {
			readyCh <- readyInfo{addr: addr, token: token}
		})
	}()

	// Exercise SSEEventHub.Emit directly on a live subscriber channel.
	subCh, unsub := hub.subscribe()
	hub.Emit("witty:aaf", map[string]string{"serviceState": "online"})
	select {
	case raw := <-subCh:
		if !strings.Contains(string(raw), `"witty:aaf"`) {
			t.Fatalf("unexpected hub event payload: %s", string(raw))
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("SSEEventHub.Emit did not deliver to subscriber")
	}
	unsub()

	select {
	case info := <-readyCh:
		sseCtx, sseCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer sseCancel()
		// Unauthorized SSE must fail with 401.
		unauthReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, "http://"+info.addr+"/api/events", nil)
		unauthResp, err := http.DefaultClient.Do(unauthReq)
		if err != nil {
			t.Fatalf("GET /api/events unauthorized: %v", err)
		}
		_ = unauthResp.Body.Close()
		if unauthResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 without token on /api/events, got %d", unauthResp.StatusCode)
		}
		// Authorized SSE via ?token= succeeds.
		sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, "http://"+info.addr+"/api/events?token="+info.token, nil)
		resp, err := http.DefaultClient.Do(sseReq)
		if err != nil {
			t.Fatalf("GET /api/events: %v", err)
		}
		reader := bufio.NewReader(resp.Body)
		line, err := reader.ReadString('\n')
		_ = resp.Body.Close()
		if err != nil || !strings.Contains(line, ": connected") {
			t.Fatalf("expected SSE connected banner, got (%q, %v)", line, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Serve did not report ready")
	}

	srvCancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Serve graceful shutdown error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Serve did not shut down cleanly")
	}
}

//endregion -----------------------------------------------------------------

// TestSSESlowClientDisconnect isolates overflow, reconnect, and repeated teardown.
// TestSSESlowClientDisconnect 验证慢订阅者溢出不影响正常连接、重连和重复清理。
func TestSSESlowClientDisconnect(t *testing.T) {
	h := NewSSEEventHub()
	slow, cancel := h.subscribe()
	fast, stop := h.subscribe()
	defer stop()
	for i := 0; i < 72; i++ {
		h.Emit("stream", i)
		select {
		case frame, ok := <-fast:
			if !ok || len(frame) == 0 {
				t.Fatal(i)
			}
		default:
			t.Fatal("healthy subscriber blocked")
		}
	}
	for i := 0; i < 64; i++ {
		if _, ok := <-slow; !ok {
			t.Fatal(i)
		}
	}
	select {
	case _, ok := <-slow:
		if ok {
			t.Fatal("overflow remained live")
		}
	default:
		t.Fatal("slow subscriber was silently abandoned")
	}
	cancel()
	cancel()
	next, cleanup := h.subscribe()
	h.Emit("new", 1)
	if len(<-next) == 0 {
		t.Fatal("reconnect")
	}
	h.Close()
	h.Close()
	cleanup()
	if _, ok := <-next; ok {
		t.Fatal("not closed")
	}
}
