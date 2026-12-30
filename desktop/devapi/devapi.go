/*
    WITTYCODE APPLICATION

	Optional development-only loopback HTTP JSON-RPC + SSE bridge (--desktop-api) for Vite HMR integration

    File    : desktop/devapi/devapi.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:45
	Note	: Strictly loopback-only and isolated from desktop/ production shell; active only when --desktop-api is passed.
*/

package devapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"wittycode/desktop"
	"wittycode/desktop/aaf"
	"wittycode/desktop/service"
)

// region Structs -----------------------------------------------------------

// devConfirmedCtxKey marks a dev-api HTTP request whose caller explicitly confirmed an external path action via X-Witty-Confirmed: 1.
// devConfirmedCtxKey 在 dev-api 环回请求上下文中标记前端已由真人弹窗确认（X-Witty-Confirmed: 1），其余情况严格 Fail-Closed。
type devConfirmedCtxKey struct{}

// devWindowDelegate implements service.WindowDelegate for --desktop-api mode with strict Fail-Closed ConfirmAction unless X-Witty-Confirmed is present.
// devWindowDelegate 为 --desktop-api 环回模式实现最小 WindowDelegate，仅当请求显式携带用户确认标记时放行外部路径确认。
type devWindowDelegate struct{}

// Minimize is a no-op in headless dev-api mode.
// Minimize 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) Minimize() {}

// ToggleMaximize returns false in headless dev-api mode.
// ToggleMaximize 在无头 dev-api 模式下返回 false。
func (d *devWindowDelegate) ToggleMaximize() bool { return false }

// Close is a no-op in headless dev-api mode.
// Close 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) Close() {}

// StartResize is a no-op in headless dev-api mode.
// StartResize 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) StartResize(string) {}

// PickDirectory reports cancelled in headless dev-api mode.
// PickDirectory 在无头 dev-api 模式下返回取消。
func (d *devWindowDelegate) PickDirectory(string) (string, bool, error) { return "", true, nil }

// PickFile reports cancelled in headless dev-api mode.
// PickFile 在无头 dev-api 模式下返回取消。
func (d *devWindowDelegate) PickFile(string, []string) (string, bool, error) { return "", true, nil }

// ConfirmAction checks whether the current dev-api request carries explicit user confirmation (Fail-Closed by default).
// ConfirmAction 校验当前 dev-api 请求是否携带显式用户确认标记，默认严格 Fail-Closed 拒绝。
func (d *devWindowDelegate) ConfirmAction(ctx context.Context, _, _ string) (bool, error) {
	if ctx == nil {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if ok, _ := ctx.Value(devConfirmedCtxKey{}).(bool); ok {
		return true, nil
	}
	return false, nil
}

// RevealPath is a no-op in headless dev-api mode.
// RevealPath 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) RevealPath(string) error { return nil }

// OpenLocalPath is a no-op in headless dev-api mode.
// OpenLocalPath 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) OpenLocalPath(string) error { return nil }

// OpenURL is a no-op in headless dev-api mode.
// OpenURL 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) OpenURL(string) error { return nil }

// SyncEmbeddedBrowser is a no-op in headless dev-api mode.
// SyncEmbeddedBrowser 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) SyncEmbeddedBrowser(service.EmbeddedBrowserSyncReq) error { return nil }

// EmbeddedBrowserNav is a no-op in headless dev-api mode.
// EmbeddedBrowserNav 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) EmbeddedBrowserNav(string, string) error { return nil }

// CloseEmbeddedBrowserTab is a no-op in headless dev-api mode.
// CloseEmbeddedBrowserTab 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) CloseEmbeddedBrowserTab(string) error { return nil }

// SetTaskbarBadge is a no-op in headless dev-api mode.
// SetTaskbarBadge 在无头 dev-api 模式下为空操作。
func (d *devWindowDelegate) SetTaskbarBadge(int) {}

// callRequest is the strongly-typed JSON-RPC envelope accepted by POST /api/call.
// callRequest 是开发期环回接口 POST /api/call 接收的强类型调用信封。
type callRequest struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args,omitempty"`
}

// eventEnvelope wraps one named backend event streamed over GET /api/events SSE.
// eventEnvelope 封装通过 GET /api/events SSE 推送给开发期浏览器的命名事件负载。
type eventEnvelope struct {
	Name string `json:"name"`
	Data any    `json:"data"`
}

// SSEEventHub broadcasts backend events to zero or more connected dev SSE clients safely.
// SSEEventHub 并发安全地将后端事件广播给开发期连接的 SSE 浏览器客户端。
type SSEEventHub struct {
	mu      sync.Mutex
	clients map[chan []byte]struct{}
	closed  bool
}

//endregion -----------------------------------------------------------------
// region SSE Hub Methods ---------------------------------------------------

// NewSSEEventHub creates an empty SSE broadcast hub.
// NewSSEEventHub 构造空的 SSE 广播中心。
func NewSSEEventHub() *SSEEventHub {
	return &SSEEventHub{clients: make(map[chan []byte]struct{})}
}

// Close closes every active SSE subscriber channel so graceful HTTP server shutdown finishes immediately.
// Close 关闭全部活跃 SSE 订阅通道并阻止后续注册，确保 HTTP 服务器停机时立即释放长连接而非超时阻塞。
func (h *SSEEventHub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	for ch := range h.clients {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}

// Emit serializes a named event and delivers it non-blockingly to connected SSE clients.
// Emit 将命名事件序列化后非阻塞推送至所有已连接的 SSE 客户端。
func (h *SSEEventHub) Emit(name string, payload any) {
	raw, err := json.Marshal(eventEnvelope{Name: name, Data: payload})
	if err != nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	for ch := range h.clients {
		select {
		case ch <- raw:
		default:
			// EventSource reconnects and rechecks its watermark instead of silently skipping this event.
			// 队列满时只断开慢订阅者，让其重连核对游标，避免静默缺帧。
			delete(h.clients, ch)
			close(ch)
		}
	}
	h.mu.Unlock()
}

// subscribe registers one SSE client channel and returns an unsubscribe cleanup function.
// subscribe 注册单个 SSE 客户端缓冲通道并返回注销函数；若中心已关闭则返回已关闭通道。
func (h *SSEEventHub) subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 64)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.clients[ch]; ok {
			delete(h.clients, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

//endregion -----------------------------------------------------------------
// region Dev HTTP Server ---------------------------------------------------

// GenerateToken creates a cryptographically random 32-byte hex Bearer token for one dev-api launch.
// GenerateToken 为单次开发期环回接口启动生成 32 字节密码学随机十六进制 Bearer 令牌。
func GenerateToken() string {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(raw[:])
}

// Serve starts a loopback-only JSON-RPC + SSE server exposing the exact 6 desktop Go services for Vite HMR testing.
// Serve 仅在开发期显式传入 --desktop-api 时启动本机环回 JSON-RPC + SSE 服务，供 Vite HMR 直连真实 Go 后端。
func Serve(ctx context.Context, listenAddr string, cfg desktop.LaunchConfig, onReady func(boundAddr string)) error {
	return ServeWithReady(ctx, listenAddr, cfg, func(boundAddr, _ string) {
		if onReady != nil {
			onReady(boundAddr)
		}
	})
}

// ServeWithReady starts a token-protected loopback dev-api server and reports both bound address and per-launch Bearer token.
// ServeWithReady 启动带单次随机令牌鉴权的环回开发服务，并在就绪时回调绑定地址与 Bearer 令牌。
func ServeWithReady(ctx context.Context, listenAddr string, cfg desktop.LaunchConfig, onReady func(boundAddr, token string)) error {
	cleanAddr, err := aaf.ValidateLoopbackAddr(listenAddr)
	if err != nil {
		return fmt.Errorf("desktop-api must bind strictly to loopback: %w", err)
	}

	hub := NewSSEEventHub()
	desktopApp, err := desktop.NewApp(desktop.Config{
		DataRoot:   cfg.DataRoot,
		AppVersion: cfg.AppVersion,
		Events:     hub,
		Window:     &devWindowDelegate{},
		HTTPConfig: cfg.HTTPConfig,
	})
	if err != nil {
		return err
	}
	defer func() { _ = desktopApp.Close() }()

	desktopApp.AAF.Probe(ctx)
	aaf.StartHeartbeat(desktopApp.AAF, ctx, aaf.DefaultHeartbeatInterval)

	token := GenerateToken()
	handler := NewHandlerWithToken(desktopApp, hub, token)
	ln, err := net.Listen("tcp", cleanAddr)
	if err != nil {
		return err
	}
	if onReady != nil {
		onReady(ln.Addr().String(), token)
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		hub.Close()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// NewHandler builds a hardened loopback HTTP handler (strict Host, Origin, JSON Content-Type checks) without a static token.
// NewHandler 构造具备严格 Host、Origin 与 JSON Content-Type 校验的环回开发服务器处理器（无令牌模式仅供隔离单测使用）。
func NewHandler(app *desktop.App, hub *SSEEventHub) http.Handler {
	return NewHandlerWithToken(app, hub, "")
}

// NewHandlerWithToken builds the loopback HTTP mux enforcing Host, Origin, Content-Type, and Bearer token authentication.
// NewHandlerWithToken 构造环回开发服务器路由，强制执行 Host、Origin、JSON Content-Type 与 Bearer 令牌四重防线。
func NewHandlerWithToken(app *desktop.App, hub *SSEEventHub, token string) http.Handler {
	assetHandler := app.AssetHandler()
	mux := http.NewServeMux()
	expectedToken := strings.TrimSpace(token)

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"transport":"dev-api"}`))
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch, unsub := hub.subscribe()
		defer unsub()

		_, _ = w.Write([]byte(": connected\n\n"))
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				if _, err := fmt.Fprintf(w, "data: %s\n\n", msg); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("/api/call", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		mediaType, _, ctErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if ctErr != nil || !strings.EqualFold(mediaType, "application/json") {
			writeDevError(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
			return
		}
		maxBodyBytes := int64(24 * 1024 * 1024)
		if app != nil && app.Services != nil && app.Services.Settings != nil {
			if prefs, pErr := app.Services.Settings.RuntimePrefs(); pErr == nil && prefs.MaxAttachmentMB > 0 {
				// Allow ~1.5x raw attachment cap + 4 MiB JSON envelope overhead (base64 expands binary by ~33%).
				dynLimit := int64(prefs.MaxAttachmentMB)*1536*1024 + 4*1024*1024
				if dynLimit > maxBodyBytes {
					maxBodyBytes = dynLimit
				}
			}
		}
		var req callRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
			writeDevError(w, http.StatusBadRequest, err)
			return
		}
		callCtx := r.Context()
		if strings.TrimSpace(r.Header.Get("X-Witty-Confirmed")) == "1" {
			callCtx = context.WithValue(callCtx, devConfirmedCtxKey{}, true)
		}
		res, err := dispatchCall(callCtx, app, req.Method, req.Args)
		if err != nil {
			writeDevError(w, http.StatusUnprocessableEntity, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if res == nil {
			_, _ = w.Write([]byte("null"))
			return
		}
		_ = json.NewEncoder(w).Encode(res)
	})

	mux.Handle("/wallpaper/", assetHandler)
	mux.Handle("/avatar/", assetHandler)
	mux.Handle("/aaf-pack/", assetHandler)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. Block DNS rebinding by requiring a strict loopback Host header.
		if !isLoopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// 2. Reject any present non-loopback Origin with 403 Forbidden (defeats cross-origin browser CSRF).
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			if !isLoopbackOrigin(origin) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Witty-Confirmed")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// 3. Enforce per-launch Bearer token on all non-health routes when configured.
		if expectedToken != "" && r.URL.Path != "/api/health" {
			if !matchesBearerToken(r, expectedToken) {
				writeDevError(w, http.StatusUnauthorized, errors.New("unauthorized dev-api token"))
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// dispatchCall routes strongly-typed Wails FQN method names directly to the 6 live Go services.
// dispatchCall 按标准 Wails FQN 方法名将请求路由到 6 个真实 Go 业务服务。
func dispatchCall(ctx context.Context, app *desktop.App, method string, args []json.RawMessage) (any, error) {
	switch strings.TrimSpace(method) {
	// Window
	case "wittycode/desktop/service.Window.Minimize":
		app.Services.Window.Minimize()
		return nil, nil
	case "wittycode/desktop/service.Window.ToggleMaximize":
		return app.Services.Window.ToggleMaximize(), nil
	case "wittycode/desktop/service.Window.Close":
		app.Services.Window.Close()
		return nil, nil
	case "wittycode/desktop/service.Window.StartResize":
		var edge string
		if err := decodeArg(args, 0, &edge); err != nil {
			return nil, err
		}
		app.Services.Window.StartResize(edge)
		return nil, nil
	case "wittycode/desktop/service.Window.SetTaskbarBadge":
		var count int
		if err := decodeArg(args, 0, &count); err != nil {
			return nil, err
		}
		app.Services.Window.SetTaskbarBadge(count)
		return nil, nil
	case "wittycode/desktop/service.Window.PickDirectory":
		var title string
		if err := decodeOptionalArg(args, 0, &title); err != nil {
			return nil, err
		}
		return app.Services.Window.PickDirectory(title)
	case "wittycode/desktop/service.Window.PickFile":
		var req service.FilePickReq
		if err := decodeOptionalArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Window.PickFile(req)
	case "wittycode/desktop/service.Window.RevealPath":
		var kind, pid string
		if err := decodeArg(args, 0, &kind); err != nil {
			return nil, err
		}
		if err := decodeOptionalArg(args, 1, &pid); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.RevealPath(kind, pid)
	case "wittycode/desktop/service.Window.OpenExternalURL":
		var u string
		if err := decodeArg(args, 0, &u); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.OpenExternalURL(u)
	case "wittycode/desktop/service.Window.OpenLocalPath":
		var p string
		if err := decodeArg(args, 0, &p); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.OpenLocalPath(p)
	case "wittycode/desktop/service.Window.SyncEmbeddedBrowser":
		var req service.EmbeddedBrowserSyncReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.SyncEmbeddedBrowser(req)
	case "wittycode/desktop/service.Window.EmbeddedBrowserNav":
		var tabID, action string
		if len(args) >= 2 {
			if err := decodeArg(args, 0, &tabID); err != nil {
				return nil, err
			}
			if err := decodeArg(args, 1, &action); err != nil {
				return nil, err
			}
		} else if err := decodeArg(args, 0, &action); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.EmbeddedBrowserNav(tabID, action)
	case "wittycode/desktop/service.Window.CloseEmbeddedBrowserTab":
		var tabID string
		if err := decodeOptionalArg(args, 0, &tabID); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.CloseEmbeddedBrowserTab(tabID)
	case "wittycode/desktop/service.Window.ProbeEmbedURL":
		var u string
		if err := decodeArg(args, 0, &u); err != nil {
			return nil, err
		}
		return app.Services.Window.ProbeEmbedURL(ctx, u)

	// Settings
	case "wittycode/desktop/service.Settings.Bootstrap":
		return app.Services.Settings.Bootstrap()
	case "wittycode/desktop/service.Settings.LocaleBundle":
		var lang string
		if err := decodeOptionalArg(args, 0, &lang); err != nil {
			return nil, err
		}
		return app.Services.Settings.LocaleBundle(lang)
	case "wittycode/desktop/service.Settings.Interface":
		return app.Services.Settings.Interface()
	case "wittycode/desktop/service.Settings.UpdateInterface":
		var patch service.InterfacePatchDTO
		if err := decodeArg(args, 0, &patch); err != nil {
			return nil, err
		}
		return app.Services.Settings.UpdateInterface(patch)
	case "wittycode/desktop/service.Settings.ResetInterface":
		return app.Services.Settings.ResetInterface()
	case "wittycode/desktop/service.Settings.RuntimePrefs":
		return app.Services.Settings.RuntimePrefs()
	case "wittycode/desktop/service.Settings.UpdateRuntimePrefs":
		var prefs service.DesktopPrefsDTO
		if err := decodeArg(args, 0, &prefs); err != nil {
			return nil, err
		}
		return app.Services.Settings.UpdateRuntimePrefs(prefs)
	case "wittycode/desktop/service.Settings.ResetCorruptSettings":
		return app.Services.Settings.ResetCorruptSettings()
	case "wittycode/desktop/service.Settings.ImportWallpaper":
		var src string
		if err := decodeArg(args, 0, &src); err != nil {
			return nil, err
		}
		return app.Services.Settings.ImportWallpaper(ctx, src)
	case "wittycode/desktop/service.Settings.ClearWallpaper":
		return app.Services.Settings.ClearWallpaper()
	case "wittycode/desktop/service.Settings.ImportAvatar":
		var src string
		if err := decodeArg(args, 0, &src); err != nil {
			return nil, err
		}
		return app.Services.Settings.ImportAvatar(ctx, src)
	case "wittycode/desktop/service.Settings.ListMCPServers":
		return app.Services.Settings.ListMCPServers()
	case "wittycode/desktop/service.Settings.SaveMCPServer":
		var req service.SaveMCPServerReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Settings.SaveMCPServer(req)
	case "wittycode/desktop/service.Settings.DeleteMCPServer":
		var id string
		if err := decodeArg(args, 0, &id); err != nil {
			return nil, err
		}
		return nil, app.Services.Settings.DeleteMCPServer(id)
	case "wittycode/desktop/service.Settings.CheckForUpdates":
		return app.Services.Settings.CheckForUpdates()
	case "wittycode/desktop/service.Settings.StorageStats":
		return app.Services.Settings.StorageStats()
	case "wittycode/desktop/service.Settings.DiscoverLocalExtensions":
		return app.Services.Settings.DiscoverLocalExtensions()
	case "wittycode/desktop/service.Settings.InstallMarketSkill":
		var req service.InstallSkillReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Settings.InstallMarketSkill(req)
	case "wittycode/desktop/service.Settings.UninstallMarketSkill":
		var slug string
		if err := decodeArg(args, 0, &slug); err != nil {
			return nil, err
		}
		return nil, app.Services.Settings.UninstallMarketSkill(slug)
	case "wittycode/desktop/service.Settings.FetchOnlineSkills":
		var repo string
		if err := decodeArg(args, 0, &repo); err != nil {
			return nil, err
		}
		return app.Services.Settings.FetchOnlineSkills(ctx, repo)
	case "wittycode/desktop/service.Settings.FetchSkillContent":
		var rawURL string
		if err := decodeArg(args, 0, &rawURL); err != nil {
			return nil, err
		}
		return app.Services.Settings.FetchSkillContent(ctx, rawURL)

	// Provider
	case "wittycode/desktop/service.Provider.ListProviders":
		return app.Services.Provider.ListProviders(ctx)
	case "wittycode/desktop/service.Provider.RefreshProviders":
		return app.Services.Provider.RefreshProviders(ctx)
	case "wittycode/desktop/service.Provider.ListModels":
		var refresh bool
		if err := decodeOptionalArg(args, 0, &refresh); err != nil {
			return nil, err
		}
		return app.Services.Provider.ListModels(ctx, refresh)
	case "wittycode/desktop/service.Provider.SaveByokProvider":
		var req service.SaveByokProviderReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Provider.SaveByokProvider(ctx, req)
	case "wittycode/desktop/service.Provider.DeleteByokProvider":
		var pid string
		if err := decodeArg(args, 0, &pid); err != nil {
			return nil, err
		}
		return nil, app.Services.Provider.DeleteByokProvider(pid)
	case "wittycode/desktop/service.Provider.TestProvider":
		var req service.TestProviderReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Provider.TestProvider(ctx, req)
	case "wittycode/desktop/service.Provider.DiscoverModels":
		var req service.DiscoverModelsReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Provider.DiscoverModels(ctx, req)
	case "wittycode/desktop/service.Provider.StartOAuthSignIn":
		var backend string
		if err := decodeArg(args, 0, &backend); err != nil {
			return nil, err
		}
		return app.Services.Provider.StartOAuthSignIn(ctx, backend)
	case "wittycode/desktop/service.Provider.SignOutOAuth":
		var backend string
		if err := decodeArg(args, 0, &backend); err != nil {
			return nil, err
		}
		return nil, app.Services.Provider.SignOutOAuth(ctx, backend)
	case "wittycode/desktop/service.Provider.AcpStatus":
		var id string
		if err := decodeArg(args, 0, &id); err != nil {
			return nil, err
		}
		return app.Services.Provider.AcpStatus(id)
	case "wittycode/desktop/service.Provider.SetAcpConfig":
		var req service.SetAcpConfigReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Provider.SetAcpConfig(ctx, req)
	case "wittycode/desktop/service.Provider.RefreshModelSpecs":
		return app.Services.Provider.RefreshModelSpecs(ctx)

	// Session
	case "wittycode/desktop/service.Session.ListCatalog":
		var req service.ListCatalogReq
		if err := decodeOptionalArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.ListCatalog(ctx, req)
	case "wittycode/desktop/service.Session.Create":
		var req service.CreateSessionReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.Create(ctx, req)
	case "wittycode/desktop/service.Session.Open":
		var sid string
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		return app.Services.Session.Open(ctx, sid)
	case "wittycode/desktop/service.Session.LoadPageBefore":
		var req service.LoadPageReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.LoadPageBefore(ctx, req)
	case "wittycode/desktop/service.Session.Rename":
		var sid, title string
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 1, &title); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.Rename(ctx, sid, title)
	case "wittycode/desktop/service.Session.SetPinned":
		var sid string
		var pinned bool
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 1, &pinned); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.SetPinned(ctx, sid, pinned)
	case "wittycode/desktop/service.Session.SetArchived":
		var sid string
		var archived bool
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 1, &archived); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.SetArchived(ctx, sid, archived)
	case "wittycode/desktop/service.Session.Delete":
		var sid string
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.Delete(ctx, sid)
	case "wittycode/desktop/service.Session.SetProject":
		var req service.SetSessionProjectReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.SetProject(ctx, req)
	case "wittycode/desktop/service.Session.Fork":
		var req service.ForkSessionReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.Fork(ctx, req)
	case "wittycode/desktop/service.Session.SelectModel":
		var req service.SelectModelReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.SelectModel(ctx, req)
	case "wittycode/desktop/service.Session.Send":
		var req service.SendTurnReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.Send(ctx, req)
	case "wittycode/desktop/service.Session.Steer":
		var req service.SendTurnReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.Steer(ctx, req)
	case "wittycode/desktop/service.Settings.MemoryStats":
		return app.Services.Settings.MemoryStats(), nil
	case "wittycode/desktop/service.Session.Continue":
		var req service.ContinueReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.Continue(ctx, req)
	case "wittycode/desktop/service.Session.ChildWindow":
		var req service.ChildWindowReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.ChildWindow(ctx, req)
	case "wittycode/desktop/service.Session.Retry":
		var req service.RetryTurnReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.Retry(ctx, req)
	case "wittycode/desktop/service.Session.Compact":
		var req service.CompactSessionReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Session.Compact(ctx, req)
	case "wittycode/desktop/service.Session.Cancel":
		var sid string
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		var pendingIDs []string
		if err := decodeOptionalArg(args, 1, &pendingIDs); err != nil {
			return nil, err
		}
		return app.Services.Session.Cancel(ctx, sid, pendingIDs)
	case "wittycode/desktop/service.Session.ResolveInteraction":
		var req service.ResolveInteractionReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.ResolveInteraction(req)
	case "wittycode/desktop/service.Session.IsFullAccessUnlocked":
		return app.Services.Session.IsFullAccessUnlocked(), nil
	case "wittycode/desktop/service.Session.UnlockFullAccess":
		return nil, app.Services.Session.UnlockFullAccess()

	// Workspace
	case "wittycode/desktop/service.Workspace.ListWorkspaces":
		return app.Services.Workspace.ListWorkspaces()
	case "wittycode/desktop/service.Workspace.CreateWorkspace":
		var name string
		if err := decodeArg(args, 0, &name); err != nil {
			return nil, err
		}
		return app.Services.Workspace.CreateWorkspace(name)
	case "wittycode/desktop/service.Workspace.DeleteWorkspace":
		var wid string
		if err := decodeArg(args, 0, &wid); err != nil {
			return nil, err
		}
		return nil, app.Services.Workspace.DeleteWorkspace(wid)
	case "wittycode/desktop/service.Workspace.ListProjects":
		return app.Services.Workspace.ListProjects()
	case "wittycode/desktop/service.Workspace.AddProject":
		var p string
		if err := decodeArg(args, 0, &p); err != nil {
			return nil, err
		}
		return app.Services.Workspace.AddProject(ctx, p)
	case "wittycode/desktop/service.Workspace.AddProjectToWorkspace":
		var req service.AddProjectReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Workspace.AddProjectToWorkspace(ctx, req)
	case "wittycode/desktop/service.Workspace.RemoveProject":
		var pid string
		if err := decodeArg(args, 0, &pid); err != nil {
			return nil, err
		}
		return nil, app.Services.Workspace.RemoveProject(pid)
	case "wittycode/desktop/service.Workspace.RemoveProjectFromWorkspace":
		var wid, pid string
		if err := decodeOptionalArg(args, 0, &wid); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 1, &pid); err != nil {
			return nil, err
		}
		return nil, app.Services.Workspace.RemoveProjectFromWorkspace(wid, pid)
	case "wittycode/desktop/service.Workspace.ListFiles":
		var pid string
		var depth int
		if err := decodeArg(args, 0, &pid); err != nil {
			return nil, err
		}
		if err := decodeOptionalArg(args, 1, &depth); err != nil {
			return nil, err
		}
		return app.Services.Workspace.ListFiles(pid, depth)
	case "wittycode/desktop/service.Workspace.ReadFile":
		var pid, rel string
		if err := decodeArg(args, 0, &pid); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 1, &rel); err != nil {
			return nil, err
		}
		return app.Services.Workspace.ReadFile(pid, rel)
	case "wittycode/desktop/service.Workspace.ReadFileWithEncoding":
		var pid, rel, enc string
		if err := decodeArg(args, 0, &pid); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 1, &rel); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 2, &enc); err != nil {
			return nil, err
		}
		return app.Services.Workspace.ReadFileWithEncoding(pid, rel, enc)
	case "wittycode/desktop/service.Workspace.ReadBinaryFile":
		var pid, rel string
		if err := decodeArg(args, 0, &pid); err != nil {
			return nil, err
		}
		if err := decodeArg(args, 1, &rel); err != nil {
			return nil, err
		}
		return app.Services.Workspace.ReadBinaryFile(pid, rel)
	case "wittycode/desktop/service.Workspace.ReadPickedFile":
		var absPath string
		if err := decodeArg(args, 0, &absPath); err != nil {
			return nil, err
		}
		return app.Services.Workspace.ReadPickedFile(absPath)
	case "wittycode/desktop/service.Workspace.ReadChatLinkFile":
		var absPath string
		if err := decodeArg(args, 0, &absPath); err != nil {
			return nil, err
		}
		return app.Services.Workspace.ReadChatLinkFile(absPath)
	case "wittycode/desktop/service.Workspace.WriteFile":
		var req service.WriteFileReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Workspace.WriteFile(req)
	case "wittycode/desktop/service.Workspace.FormatContent":
		var req service.FormatContentReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Workspace.FormatContent(req), nil
	case "wittycode/desktop/service.Workspace.CreateEntry":
		var req service.CreateEntryReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Workspace.CreateEntry(req)

	// AAF
	case "wittycode/desktop/aaf.Bridge.Probe":
		return app.AAF.Probe(ctx), nil
	case "wittycode/desktop/aaf.Bridge.Status":
		return app.AAF.Status(), nil
	case "wittycode/desktop/aaf.Bridge.SetEnabled":
		var en bool
		if err := decodeArg(args, 0, &en); err != nil {
			return nil, err
		}
		return app.AAF.SetEnabled(ctx, en), nil
	case "wittycode/desktop/aaf.Bridge.SetConfig":
		var mode, custom string
		if err := decodeArg(args, 0, &mode); err != nil {
			return nil, err
		}
		if err := decodeOptionalArg(args, 1, &custom); err != nil {
			return nil, err
		}
		return app.AAF.SetConfig(ctx, mode, custom), nil

	default:
		return nil, fmt.Errorf("unknown desktop rpc method %q", method)
	}
}

// decodeArg unmarshals positional JSON argument idx into dst.
// decodeArg 将位置索引为 idx 的 JSON 参数反序列化到目标强类型指针 dst。
func decodeArg(args []json.RawMessage, idx int, dst any) error {
	if idx < 0 || idx >= len(args) || len(args[idx]) == 0 {
		return fmt.Errorf("missing argument at index %d", idx)
	}
	return json.Unmarshal(args[idx], dst)
}

// decodeOptionalArg unmarshals an optional positional JSON argument when present, rejecting malformed JSON instead of silently swallowing errors.
// decodeOptionalArg 在可选位置参数存在时反序列化并校验其 JSON 合法性（缺失放行、格式错误则报错）。
func decodeOptionalArg(args []json.RawMessage, idx int, dst any) error {
	if idx < 0 || idx >= len(args) || len(args[idx]) == 0 || string(bytes.TrimSpace(args[idx])) == "null" {
		return nil
	}
	return json.Unmarshal(args[idx], dst)
}

// writeDevError sends a structured JSON error payload matching Wails CallError shape.
// writeDevError 返回与 Wails CallError 格式一致的 JSON 错误响应。
func writeDevError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Message string `json:"message"`
		Kind    string `json:"kind"`
	}{
		Message: err.Error(),
		Kind:    "RuntimeError",
	})
}

// isLoopbackHost verifies the HTTP Host header names strictly a loopback host (127.0.0.1 / localhost / ::1).
// isLoopbackHost 校验 HTTP Host 请求头必须严格指向本机环回主机，阻断 DNS 重绑定攻击。
func isLoopbackHost(rawHost string) bool {
	trimmed := strings.TrimSpace(rawHost)
	if trimmed == "" {
		return false
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	} else {
		host = strings.Trim(trimmed, "[]")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// matchesBearerToken validates either Authorization: Bearer <token> or query ?token=<token> in constant time.
// matchesBearerToken 以常量时间比对 Authorization Bearer 头或 SSE/媒体查询参数中的令牌。
func matchesBearerToken(r *http.Request, expected string) bool {
	if expected == "" {
		return true
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		got := strings.TrimSpace(auth[7:])
		if len(got) == len(expected) && subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1 {
			return true
		}
	}
	if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" {
		if len(q) == len(expected) && subtle.ConstantTimeCompare([]byte(q), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

// isLoopbackOrigin permits CORS strictly for parsed local HTTP browser dev origins (127.0.0.1 / localhost / ::1).
// isLoopbackOrigin 通过完整 URL 解析严格校验本机环回 Origin，防止前缀欺骗（如 http://localhost:80.evil.com）。
func isLoopbackOrigin(origin string) bool {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

//endregion -----------------------------------------------------------------
