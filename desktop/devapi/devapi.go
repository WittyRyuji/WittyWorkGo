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
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
}

//endregion -----------------------------------------------------------------
// region SSE Hub Methods ---------------------------------------------------

// NewSSEEventHub creates an empty SSE broadcast hub.
// NewSSEEventHub 构造空的 SSE 广播中心。
func NewSSEEventHub() *SSEEventHub {
	return &SSEEventHub{clients: make(map[chan []byte]struct{})}
}

// Emit serializes a named event and delivers it non-blockingly to connected SSE clients.
// Emit 将命名事件序列化后非阻塞推送至所有已连接的 SSE 客户端。
func (h *SSEEventHub) Emit(name string, payload any) {
	raw, err := json.Marshal(eventEnvelope{Name: name, Data: payload})
	if err != nil {
		return
	}
	h.mu.Lock()
	for ch := range h.clients {
		select {
		case ch <- raw:
		default:
		}
	}
	h.mu.Unlock()
}

// subscribe registers one SSE client channel and returns an unsubscribe cleanup function.
// subscribe 注册单个 SSE 客户端缓冲通道并返回注销函数。
func (h *SSEEventHub) subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 64)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.clients, ch)
		h.mu.Unlock()
	}
}

//endregion -----------------------------------------------------------------
// region Dev HTTP Server ---------------------------------------------------

// Serve starts a loopback-only JSON-RPC + SSE server exposing the exact 6 desktop Go services for Vite HMR testing.
// Serve 仅在开发期显式传入 --desktop-api 时启动本机环回 JSON-RPC + SSE 服务，供 Vite HMR 直连真实 Go 后端。
func Serve(ctx context.Context, listenAddr string, cfg desktop.LaunchConfig, onReady func(boundAddr string)) error {
	cleanAddr, err := aaf.ValidateLoopbackAddr(listenAddr)
	if err != nil {
		return fmt.Errorf("desktop-api must bind strictly to loopback: %w", err)
	}

	hub := NewSSEEventHub()
	desktopApp, err := desktop.NewApp(desktop.Config{
		DataRoot:   cfg.DataRoot,
		AppVersion: cfg.AppVersion,
		Events:     hub,
		HTTPConfig: cfg.HTTPConfig,
	})
	if err != nil {
		return err
	}
	defer func() { _ = desktopApp.Close() }()

	desktopApp.AAF.Probe(ctx)
	desktopApp.AAF.StartHeartbeat(ctx, aaf.DefaultHeartbeatInterval)

	handler := NewHandler(desktopApp, hub)
	ln, err := net.Listen("tcp", cleanAddr)
	if err != nil {
		return err
	}
	if onReady != nil {
		onReady(ln.Addr().String())
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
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

// NewHandler builds the loopback HTTP mux serving /api/call, /api/events, /api/health, /wallpaper/*, and /avatar/*.
// NewHandler 构造环回开发服务器路由（/api/call、/api/events、/api/health、/wallpaper/* 与 /avatar/*）。
func NewHandler(app *desktop.App, hub *SSEEventHub) http.Handler {
	assetHandler := app.AssetHandler()
	mux := http.NewServeMux()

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
			case msg := <-ch:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("/api/call", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req callRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024*1024)).Decode(&req); err != nil {
			writeDevError(w, http.StatusBadRequest, err)
			return
		}
		res, err := dispatchCall(r.Context(), app, req.Method, req.Args)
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

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if isLoopbackOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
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
		_ = decodeArg(args, 0, &edge)
		app.Services.Window.StartResize(edge)
		return nil, nil
	case "wittycode/desktop/service.Window.SetTaskbarBadge":
		var count int
		_ = decodeArg(args, 0, &count)
		app.Services.Window.SetTaskbarBadge(count)
		return nil, nil
	case "wittycode/desktop/service.Window.PickDirectory":
		var title string
		_ = decodeArg(args, 0, &title)
		return app.Services.Window.PickDirectory(title)
	case "wittycode/desktop/service.Window.PickFile":
		var req service.FilePickReq
		_ = decodeArg(args, 0, &req)
		return app.Services.Window.PickFile(req)
	case "wittycode/desktop/service.Window.RevealPath":
		var kind, pid string
		_ = decodeArg(args, 0, &kind)
		_ = decodeArg(args, 1, &pid)
		return nil, app.Services.Window.RevealPath(kind, pid)
	case "wittycode/desktop/service.Window.OpenExternalURL":
		var u string
		if err := decodeArg(args, 0, &u); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.OpenExternalURL(u)
	case "wittycode/desktop/service.Window.SyncEmbeddedBrowser":
		var req service.EmbeddedBrowserSyncReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.SyncEmbeddedBrowser(req)
	case "wittycode/desktop/service.Window.EmbeddedBrowserNav":
		var tabID, action string
		if len(args) >= 2 {
			_ = decodeArg(args, 0, &tabID)
			if err := decodeArg(args, 1, &action); err != nil {
				return nil, err
			}
		} else if err := decodeArg(args, 0, &action); err != nil {
			return nil, err
		}
		return nil, app.Services.Window.EmbeddedBrowserNav(tabID, action)
	case "wittycode/desktop/service.Window.CloseEmbeddedBrowserTab":
		var tabID string
		_ = decodeArg(args, 0, &tabID)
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
		_ = decodeArg(args, 0, &lang)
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
	case "wittycode/desktop/service.Settings.ImportWallpaper":
		var src string
		if err := decodeArg(args, 0, &src); err != nil {
			return nil, err
		}
		return app.Services.Settings.ImportWallpaper(src)
	case "wittycode/desktop/service.Settings.ClearWallpaper":
		return app.Services.Settings.ClearWallpaper()
	case "wittycode/desktop/service.Settings.ImportAvatar":
		var src string
		if err := decodeArg(args, 0, &src); err != nil {
			return nil, err
		}
		return app.Services.Settings.ImportAvatar(src)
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
		_ = decodeArg(args, 0, &refresh)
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
		_ = decodeArg(args, 0, &req)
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
		_ = decodeArg(args, 1, &title)
		return nil, app.Services.Session.Rename(ctx, sid, title)
	case "wittycode/desktop/service.Session.SetPinned":
		var sid string
		var pinned bool
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		_ = decodeArg(args, 1, &pinned)
		return nil, app.Services.Session.SetPinned(ctx, sid, pinned)
	case "wittycode/desktop/service.Session.SetArchived":
		var sid string
		var archived bool
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		_ = decodeArg(args, 1, &archived)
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
	case "wittycode/desktop/service.Session.Cancel":
		var sid string
		if err := decodeArg(args, 0, &sid); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.Cancel(ctx, sid)
	case "wittycode/desktop/service.Session.ResolveInteraction":
		var req service.ResolveInteractionReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return nil, app.Services.Session.ResolveInteraction(req)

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
		return app.Services.Workspace.AddProject(p)
	case "wittycode/desktop/service.Workspace.AddProjectToWorkspace":
		var req service.AddProjectReq
		if err := decodeArg(args, 0, &req); err != nil {
			return nil, err
		}
		return app.Services.Workspace.AddProjectToWorkspace(req)
	case "wittycode/desktop/service.Workspace.RemoveProject":
		var pid string
		if err := decodeArg(args, 0, &pid); err != nil {
			return nil, err
		}
		return nil, app.Services.Workspace.RemoveProject(pid)
	case "wittycode/desktop/service.Workspace.RemoveProjectFromWorkspace":
		var wid, pid string
		_ = decodeArg(args, 0, &wid)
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
		_ = decodeArg(args, 1, &depth)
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
		_ = decodeArg(args, 0, &mode)
		_ = decodeArg(args, 1, &custom)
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
