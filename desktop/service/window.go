/*
    WITTYCODE APPLICATION

	WindowService: frameless window chrome controls, native file/directory pickers, and allowlisted OS reveals

    File    : desktop/service/window.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:12
	Note	: Strictly allowlists http/https URLs and known DataLocal/project paths to prevent WebView command injection.
*/

package service

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/locale"
)

// region Constants ---------------------------------------------------------

// maxWebProbeBytes caps HTML sniff size when extracting page titles for Browser embed probes.
// maxWebProbeBytes 限制内嵌浏览器探测远程网页标题时最多读取的字节数。
const (
	maxWebProbeBytes = 24 * 1024
	webProbeTimeout  = 4 * time.Second
)

// htmlTitlePattern extracts the first HTML <title>...</title> tag case-insensitively.
// htmlTitlePattern 不区分大小写地提取远程网页中的首个 <title> 标签文本。
var htmlTitlePattern = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

//endregion -----------------------------------------------------------------

// region DTOs --------------------------------------------------------------

// WindowStateDTO reports whether the main frameless desktop window is currently maximized.
// WindowStateDTO 汇报当前无边框主窗口是否处于最大化状态。
type WindowStateDTO struct {
	Maximized bool `json:"maximized"`
}

// FilePickFilter describes one display filter option in an OS-native file picker dialog.
// FilePickFilter 描述原生文件选择对话框中的单个扩展名过滤组。
type FilePickFilter struct {
	DisplayName string `json:"displayName"`
	Pattern     string `json:"pattern"`
}

// FilePickReq carries the dialog title and file filters for Window.PickFile.
// FilePickReq 承载调用 Window.PickFile 时的对话框标题与扩展名过滤规则。
type FilePickReq struct {
	Title   string           `json:"title"`
	Filters []FilePickFilter `json:"filters,omitempty"`
}

// PathPickDTO returns the user-selected absolute path or cancellation flag from a native picker.
// PathPickDTO 返回原生文件或目录选框选中的绝对路径及是否取消标志。
type PathPickDTO struct {
	Path      string `json:"path"`
	Cancelled bool   `json:"cancelled"`
}

// WebProbeDTO reports whether a target URL permits iframe embedding plus its best-effort title and reason.
// WebProbeDTO 汇报目标链接是否允许 iframe 内嵌，并附带网页标题与拦截说明。
type WebProbeDTO struct {
	URL        string `json:"url"`
	Embeddable bool   `json:"embeddable"`
	Title      string `json:"title,omitempty"`
	Reason     string `json:"reason,omitempty"`
	StatusCode int    `json:"statusCode,omitempty"`
}

// EmbeddedBrowserSyncReq describes the desired tab, visibility, URL, and viewport-relative rect for an in-pane native WebView2 browser tab.
// EmbeddedBrowserSyncReq 描述右侧栏指定多标签原生 WebView2 浏览器的标签 ID、可见状态、目标网址及相对主窗口视口的几何区域。
type EmbeddedBrowserSyncReq struct {
	TabID          string  `json:"tabId,omitempty"`
	Visible        bool    `json:"visible"`
	URL            string  `json:"url,omitempty"`
	X              float64 `json:"x"`
	Y              float64 `json:"y"`
	Width          float64 `json:"width"`
	Height         float64 `json:"height"`
	ViewportWidth  float64 `json:"viewportWidth"`
	ViewportHeight float64 `json:"viewportHeight"`
}

// BrowserEventDTO pushes real-time loading state, progress percentage, URL, and title updates for one embedded browser tab.
// BrowserEventDTO 通过 EventBrowser 向前端实时推送单个内置浏览器标签的加载状态、进度百分比、当前地址与网页标题。
type BrowserEventDTO struct {
	TabID    string `json:"tabId"`
	URL      string `json:"url,omitempty"`
	Title    string `json:"title,omitempty"`
	Loading  bool   `json:"loading"`
	Progress int    `json:"progress"`
}

//endregion -----------------------------------------------------------------
// region Window Service ----------------------------------------------------

// probeProxyTrackerKey stores per-request normalized proxy targets allowed in DialContext during ProbeEmbedURL.
// probeProxyTrackerKey 在单次 ProbeEmbedURL 上下文中传递规范化后的合法代理拨号地址，防止本地代理被 SSRF 守卫误拦。
type probeProxyTrackerKey struct{}

// probeProxyTracker records exact host:port proxy targets approved for the current probe request.
// probeProxyTracker 记录当前网页探测请求经 ProxyFunc 确认的精确代理 host:port 地址集合。
type probeProxyTracker struct {
	mu      sync.Mutex
	allowed map[string]bool
}

// allow registers one normalized proxy host:port address as dialable for this probe request.
// allow 登记单条经规范化补齐默认端口的代理地址供 DialContext 精确放行。
func (t *probeProxyTracker) allow(addr string) {
	if t == nil || addr == "" {
		return
	}
	t.mu.Lock()
	if t.allowed == nil {
		t.allowed = make(map[string]bool)
	}
	t.allowed[strings.ToLower(addr)] = true
	t.mu.Unlock()
}

// isAllowed reports whether addr strictly equals a proxy endpoint approved for this probe request.
// isAllowed 判断实际拨号地址是否严格匹配本次请求登记的规范化代理端点。
func (t *probeProxyTracker) isAllowed(addr string) bool {
	if t == nil || addr == "" {
		return false
	}
	t.mu.Lock()
	ok := t.allowed[strings.ToLower(strings.TrimSpace(addr))]
	t.mu.Unlock()
	return ok
}

// Window provides frameless titlebar controls, OS pickers, and safe path/URL opening for the desktop shell.
// Window 为无边框桌面壳提供控窗、原生文件/目录选框及受白名单约束的路径与外链打开能力。
type Window struct {
	local       *core.DataLocal
	router      *locale.Router
	delegate    WindowDelegate
	workspace   *Workspace
	settings    *Settings
	probeClient *http.Client
	proxyFunc   func(*http.Request) (*url.URL, error)

	badgeMu   sync.Mutex
	lastBadge int
}

// NewWindow creates a Window service backed by an optional OS WindowDelegate.
// NewWindow 构造由外层桌面壳委托驱动的 Window 服务实例。
func NewWindow(local *core.DataLocal, router *locale.Router, delegate WindowDelegate, ws *Workspace) *Window {
	w := &Window{
		local:     local,
		router:    router,
		delegate:  delegate,
		workspace: ws,
		lastBadge: -1,
		proxyFunc: http.ProxyFromEnvironment,
	}
	w.probeClient = w.newProbeClient()
	return w
}

// newProbeClient constructs an SSRF-hardened HTTP client that works cleanly with both direct connections and local HTTP/HTTPS proxies (Clash/V2Ray).
// newProbeClient 构造支持本地代理（如 Clash）且带双重 SSRF 纵深防御（目标主机严审 + 精确代理地址放行）的网页探测客户端。
func (w *Window) newProbeClient() *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	resolveProxy := func(req *http.Request) (*url.URL, error) {
		fn := w.proxyFunc
		if fn == nil {
			fn = http.ProxyFromEnvironment
		}
		return fn(req)
	}
	return &http.Client{
		Timeout: webProbeTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL == nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
				return errors.New("disallowed redirect scheme")
			}
			proxyURL, _ := resolveProxy(req)
			return validateProbeTargetHost(req.Context(), req.URL.Hostname(), proxyURL != nil)
		},
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				proxyURL, err := resolveProxy(req)
				if err != nil {
					return nil, err
				}
				if err := validateProbeTargetHost(req.Context(), req.URL.Hostname(), proxyURL != nil); err != nil {
					return nil, err
				}
				if proxyURL != nil {
					if tracker, ok := req.Context().Value(probeProxyTrackerKey{}).(*probeProxyTracker); ok {
						tracker.allow(normalizeProxyAddr(proxyURL))
					}
				}
				return proxyURL, nil
			},
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if tracker, ok := ctx.Value(probeProxyTrackerKey{}).(*probeProxyTracker); ok && tracker.isAllowed(addr) {
					return dialer.DialContext(ctx, network, addr)
				}
				host, port, splitErr := net.SplitHostPort(addr)
				if splitErr != nil {
					return nil, fmt.Errorf("invalid probe dial address %q: %w", addr, splitErr)
				}
				ips, vErr := resolveAndValidateProbeAddrs(ctx, host, false)
				if vErr != nil {
					return nil, vErr
				}
				// Dial the already-validated IP directly to eliminate DNS Rebinding TOCTOU windows.
				var lastErr error
				for _, ip := range ips {
					conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
					if dErr == nil {
						return conn, nil
					}
					lastErr = dErr
				}
				if lastErr != nil {
					return nil, lastErr
				}
				return nil, fmt.Errorf("no dialable public IP for %s", host)
			},
			MaxIdleConns:    8,
			IdleConnTimeout: 30 * time.Second,
		},
	}
}

// Minimize minimizes the main desktop window.
// Minimize 最小化桌面主窗口。
func (w *Window) Minimize() {
	if w.delegate != nil {
		w.delegate.Minimize()
	}
}

// ToggleMaximize switches between restored and maximized window states and returns the new state.
// ToggleMaximize 切换主窗口的最大化与还原状态并返回切换后的结果。
func (w *Window) ToggleMaximize() WindowStateDTO {
	if w.delegate == nil {
		return WindowStateDTO{}
	}
	return WindowStateDTO{Maximized: w.delegate.ToggleMaximize()}
}

// Close requests a graceful desktop window shutdown.
// Close 请求优雅关闭桌面主窗口。
func (w *Window) Close() {
	if w.delegate != nil {
		w.delegate.Close()
	}
}

// StartResize initiates an interactive OS-native window resize drag from the requested border or corner edge.
// StartResize 按前端传入的边缘或角落方向（如 se/e/s）触发原生无边框窗口拖拽缩放。
func (w *Window) StartResize(edge string) {
	if w.delegate == nil {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(edge))
	switch norm {
	case "e", "w", "n", "s", "ne", "nw", "se", "sw":
		w.delegate.StartResize(norm)
	}
}

// SetTaskbarBadge updates the OS taskbar red notification badge count (0 clears the overlay icon).
// SetTaskbarBadge 更新操作系统任务栏红色数字提醒角标计数（传入 0 清除角标，自动去重相同计数）。
func (w *Window) SetTaskbarBadge(count int) {
	if count < 0 {
		count = 0
	}
	w.badgeMu.Lock()
	if w.lastBadge == count {
		w.badgeMu.Unlock()
		return
	}
	w.lastBadge = count
	w.badgeMu.Unlock()

	if w.delegate != nil {
		w.delegate.SetTaskbarBadge(count)
	}
}

// PickDirectory opens a native OS folder selection dialog and allowlists the chosen directory for project mounting.
// PickDirectory 调起操作系统原生目录选择对话框，并将选中目录登记到项目挂载白名单。
func (w *Window) PickDirectory(title string) (PathPickDTO, error) {
	if w.delegate == nil {
		return PathPickDTO{Cancelled: true}, nil
	}
	picked, cancelled, err := w.delegate.PickDirectory(strings.TrimSpace(title))
	if err != nil {
		return PathPickDTO{}, err
	}
	if !cancelled && strings.TrimSpace(picked) != "" && w.workspace != nil {
		w.workspace.allowPickedDir(picked)
	}
	return PathPickDTO{Path: picked, Cancelled: cancelled}, nil
}

// PickFile opens a native OS file selection dialog with optional extension filters and allowlists the picked file.
// PickFile 调起操作系统原生文件选择对话框，并将选中文件登记到预览、壁纸与头像导入白名单。
func (w *Window) PickFile(req FilePickReq) (PathPickDTO, error) {
	if w.delegate == nil {
		return PathPickDTO{Cancelled: true}, nil
	}
	patterns := make([]string, 0, len(req.Filters))
	for _, f := range req.Filters {
		if p := strings.TrimSpace(f.Pattern); p != "" {
			patterns = append(patterns, p)
		}
	}
	picked, cancelled, err := w.delegate.PickFile(strings.TrimSpace(req.Title), patterns)
	if err != nil {
		return PathPickDTO{}, err
	}
	if !cancelled && strings.TrimSpace(picked) != "" {
		if w.workspace != nil {
			w.workspace.allowPickedPath(picked)
		}
		if w.settings != nil {
			w.settings.allowPickedFile(picked)
		}
	}
	return PathPickDTO{Path: picked, Cancelled: cancelled}, nil
}

// RevealPath opens an allowlisted directory ("datalocal", "logs", or a mounted "project") in the OS file explorer.
// RevealPath 在系统文件管理器中打开受白名单保护的目录（仅限 datalocal、logs 或已挂载项目）。
func (w *Window) RevealPath(kind, projectID string) error {
	var target string
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "datalocal":
		target = w.local.Root()
	case "logs":
		target = w.local.LogDir()
	case "project":
		if w.workspace == nil {
			return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_not_found", locale.NewArg("id", projectID)))
		}
		p, err := w.workspace.projectPath(projectID)
		if err != nil {
			return err
		}
		target = p
	default:
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}

	_ = os.MkdirAll(target, 0o700)
	if w.delegate == nil {
		return nil
	}
	return w.delegate.RevealPath(target)
}

// OpenExternalURL validates that rawURL is strictly http:// or https:// before handing it to the OS browser.
// OpenExternalURL 严格校验链接协议为 http:// 或 https:// 后再交由系统默认浏览器打开。
func (w *Window) OpenExternalURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
	}
	if w.delegate == nil {
		return nil
	}
	return w.delegate.OpenURL(parsed.String())
}

// dangerousLocalOpenExts lists executable, macro, installer, and unsandboxed active-document extensions refused by OpenLocalPath.
// dangerousLocalOpenExts 列出 OpenLocalPath 禁止直接唤起的可执行、宏文档、安装包与脱壳活跃脚本后缀，防止点击或右键误执行恶意代码。
var dangerousLocalOpenExts = map[string]bool{
	".exe": true, ".com": true, ".bat": true, ".cmd": true, ".ps1": true,
	".ps2": true, ".psc1": true, ".ps1xml": true, ".psm1": true, ".msh": true,
	".vbs": true, ".vbe": true, ".vb": true, ".vba": true, ".js": true,
	".jse": true, ".wsf": true, ".wsh": true, ".sct": true, ".msi": true,
	".msp": true, ".msix": true, ".appx": true, ".scr": true, ".pif": true,
	".lnk": true, ".url": true, ".hta": true, ".chm": true, ".cpl": true,
	".reg": true, ".inf": true, ".msc": true, ".jar": true, ".dll": true,
	".sh": true, ".command": true, ".app": true, ".py": true, ".pyw": true,
	".iso": true, ".vhd": true, ".vhdx": true, ".appref-ms": true, ".application": true,
	".diagcab": true, ".settingcontent-ms": true, ".search-ms": true, ".library-ms": true,
	".gadget": true, ".scf": true, ".docm": true, ".xlsm": true, ".pptm": true,
	".html": true, ".htm": true, ".svg": true, ".mhtml": true, ".mht": true,
}

// isUNCNetworkPath reports whether raw looks like a Windows UNC / SMB remote share path (preventing outbound NTLM leaks).
// isUNCNetworkPath 检测路径是否属于 Windows UNC / 远程共享路径，防止 os.Stat 或关联程序触发 SMB/NTLM 凭据外泄。
func isUNCNetworkPath(raw string) bool {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, `//`) {
		return true
	}
	low := strings.ToLower(s)
	return strings.HasPrefix(low, `file://`) && !strings.HasPrefix(low, `file:///`) && !strings.HasPrefix(low, `file://localhost/`)
}

// OpenLocalPath opens an existing non-executable local file or directory with the OS default application.
// OpenLocalPath 在拦截 UNC 远程共享、敏感凭据目录/文件及危险后缀后，交由操作系统默认关联程序打开本地文件或目录。
func (w *Window) OpenLocalPath(rawPath string) error {
	clean := strings.TrimSpace(rawPath)
	if clean == "" || isUNCNetworkPath(clean) {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
	}
	if strings.HasPrefix(strings.ToLower(clean), "file://") {
		if u, err := url.Parse(clean); err == nil {
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
			}
			decoded := u.Path
			if len(decoded) >= 3 && decoded[0] == '/' && decoded[2] == ':' {
				decoded = decoded[1:]
			}
			clean = filepath.FromSlash(decoded)
		}
	}
	if isUNCNetworkPath(clean) {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
	}
	clean = filepath.Clean(clean)
	if isUNCNetworkPath(clean) || !filepath.IsAbs(clean) {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return err
	}
	if isUNCNetworkPath(resolved) || isSensitiveLocalPath(w.local, resolved) {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		ext := strings.ToLower(filepath.Ext(resolved))
		if dangerousLocalOpenExts[ext] {
			return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
		}
	}
	if w.delegate == nil {
		return nil
	}
	return w.delegate.OpenLocalPath(resolved)
}

// validateEmbeddedBrowserURL accepts http/https URLs or verified existing local .html/.htm file:// URLs.
// validateEmbeddedBrowserURL 允许内嵌浏览器加载 http/https 网址或经真实存在校验的本地 .html/.htm 文件链接。
func validateEmbeddedBrowserURL(rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	if (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" {
		return parsed.String(), true
	}
	if parsed.Scheme == "file" {
		decoded := parsed.Path
		if len(decoded) >= 3 && decoded[0] == '/' && decoded[2] == ':' {
			decoded = decoded[1:]
		}
		localPath := filepath.Clean(filepath.FromSlash(decoded))
		resolved, rErr := filepath.EvalSymlinks(localPath)
		if rErr != nil {
			return "", false
		}
		ext := strings.ToLower(filepath.Ext(resolved))
		if ext != ".html" && ext != ".htm" {
			return "", false
		}
		info, sErr := os.Stat(resolved)
		if sErr != nil || info.IsDir() {
			return "", false
		}
		fileURL := url.URL{
			Scheme: "file",
			Path:   "/" + strings.TrimLeft(filepath.ToSlash(resolved), "/"),
		}
		return fileURL.String(), true
	}
	return "", false
}

// SyncEmbeddedBrowser synchronizes visibility, URL, and docked client geometry of the targeted in-pane native WebView2 browser tab.
// SyncEmbeddedBrowser 同步右侧栏指定标签页内嵌原生 WebView2 浏览器的显隐状态、网址与停靠几何区域，支持任意多浏览器标签并存。
func (w *Window) SyncEmbeddedBrowser(req EmbeddedBrowserSyncReq) error {
	req.TabID = normalizeBrowserTabID(req.TabID)
	if req.Visible {
		validURL, ok := validateEmbeddedBrowserURL(req.URL)
		if !ok {
			return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
		}
		req.URL = validURL
		if req.ViewportWidth <= 0 || req.ViewportHeight <= 0 || req.Width < 20 || req.Height < 20 {
			req.Visible = false
		}
	}
	if w.delegate == nil {
		return nil
	}
	return w.delegate.SyncEmbeddedBrowser(req)
}

// EmbeddedBrowserNav dispatches an allowlisted navigation action ("back", "forward", or "reload") to the specified docked WebView2 browser tab.
// EmbeddedBrowserNav 向停靠在右侧栏指定标签页的原生 WebView2 浏览器派发受白名单约束的导航动作（后退/前进/刷新）。
func (w *Window) EmbeddedBrowserNav(tabID, action string) error {
	norm := strings.ToLower(strings.TrimSpace(action))
	switch norm {
	case "back", "forward", "reload":
	default:
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
	}
	if w.delegate == nil {
		return nil
	}
	return w.delegate.EmbeddedBrowserNav(normalizeBrowserTabID(tabID), norm)
}

// CloseEmbeddedBrowserTab disposes a closed right-panel browser tab's native child WebView2 instance.
// CloseEmbeddedBrowserTab 关闭并释放右侧栏已关闭浏览器标签对应的原生子 WebView2 实例，避免后台资源残留。
func (w *Window) CloseEmbeddedBrowserTab(tabID string) error {
	if w.delegate == nil {
		return nil
	}
	return w.delegate.CloseEmbeddedBrowserTab(normalizeBrowserTabID(tabID))
}

// normalizeBrowserTabID enforces a non-empty deterministic key for multi-tab embedded WebView2 routing.
// normalizeBrowserTabID 规范化多标签内置浏览器的键值，空值自动回落为 default。
func normalizeBrowserTabID(tabID string) string {
	clean := strings.TrimSpace(tabID)
	if clean == "" {
		return "default"
	}
	return clean
}

// ProbeEmbedURL inspects response headers (X-Frame-Options and CSP frame-ancestors) to predict whether rawURL can render in an iframe.
// ProbeEmbedURL 探测目标 URL 的 X-Frame-Options 与 CSP frame-ancestors 响应头及页面标题，避免内嵌 iframe 显示拒绝连接错误页。
func (w *Window) ProbeEmbedURL(ctx context.Context, rawURL string) (WebProbeDTO, error) {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return WebProbeDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
	}

	cleanURL := parsed.String()
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return WebProbeDTO{
			URL:        cleanURL,
			Embeddable: true,
			Title:      parsed.Host,
		}, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, webProbeTimeout)
	defer cancel()
	tracker := &probeProxyTracker{}
	probeCtx = context.WithValue(probeCtx, probeProxyTrackerKey{}, tracker)

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return WebProbeDTO{URL: cleanURL, Embeddable: false, Reason: err.Error()}, nil
	}
	req.Header.Set("User-Agent", "WittyWorkGo-Browser/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")

	proxyFn := w.proxyFunc
	if proxyFn == nil {
		proxyFn = http.ProxyFromEnvironment
	}
	proxyURL, proxyErr := proxyFn(req)
	if proxyErr != nil {
		return WebProbeDTO{
			URL:        cleanURL,
			Embeddable: false,
			Title:      parsed.Host,
			Reason:     proxyErr.Error(),
		}, nil
	}
	// M15 + P2-5 SSRF guard: reject private/metadata IPs, single-label intranet hostnames, and reserved local suffixes before dialing or proxying.
	if err := validateProbeTargetHost(probeCtx, host, proxyURL != nil); err != nil {
		return WebProbeDTO{
			URL:        cleanURL,
			Embeddable: false,
			Title:      parsed.Host,
			Reason:     err.Error(),
		}, nil
	}
	if proxyURL != nil {
		tracker.allow(normalizeProxyAddr(proxyURL))
	}

	client := w.probeClient
	if client == nil {
		client = &http.Client{Timeout: webProbeTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return WebProbeDTO{
			URL:        cleanURL,
			Embeddable: false,
			Title:      parsed.Host,
			Reason:     err.Error(),
		}, nil
	}
	defer func() { _ = resp.Body.Close() }()

	out := WebProbeDTO{
		URL:        cleanURL,
		Embeddable: true,
		StatusCode: resp.StatusCode,
	}

	if xfo := strings.TrimSpace(resp.Header.Get("X-Frame-Options")); xfo != "" {
		upper := strings.ToUpper(xfo)
		if strings.Contains(upper, "DENY") || strings.Contains(upper, "SAMEORIGIN") {
			out.Embeddable = false
			out.Reason = "Blocked by X-Frame-Options: " + xfo
		}
	}
	if out.Embeddable {
		if reason := inspectCSPFrameAncestors(resp.Header.Values("Content-Security-Policy")); reason != "" {
			out.Embeddable = false
			out.Reason = reason
		}
	}

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxWebProbeBytes))
	if m := htmlTitlePattern.FindSubmatch(bodyBytes); len(m) > 1 {
		title := strings.Join(strings.Fields(html.UnescapeString(string(m[1]))), " ")
		if title != "" {
			out.Title = title
		}
	}
	if out.Title == "" {
		out.Title = parsed.Host
	}
	return out, nil
}

// normalizeProxyAddr returns host:port for proxyURL, filling standard default ports (http->80, https->443, socks5->1080) when omitted.
// normalizeProxyAddr 规范化代理 URL 的 host:port 字符串，在省略端口时按协议补全默认端口以便 DialContext 精确比对。
func normalizeProxyAddr(proxyURL *url.URL) string {
	if proxyURL == nil {
		return ""
	}
	host := proxyURL.Hostname()
	port := proxyURL.Port()
	if port == "" {
		switch strings.ToLower(proxyURL.Scheme) {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

// reservedLocalProbeSuffixes lists intranet, local, and wildcard loopback DNS suffixes rejected even when routing through an HTTP proxy (P1-5 / P2-5).
// reservedLocalProbeSuffixes 列出走本地代理时仍强制拦截的内网、保留与泛解析环回域名后缀，阻断代理型与 DNS 重绑定 SSRF。
var reservedLocalProbeSuffixes = []string{
	".localhost",
	".local",
	".lan",
	".internal",
	".home.arpa",
	".nip.io",
	".sslip.io",
	".xip.io",
	".localtest.me",
	".lvh.me",
	".vcap.me",
}

// isNonCanonicalNumericHost rejects legacy decimal/hex/octal IPv4 literals (e.g. 2130706433, 0x7f000001, 0177.0.0.1) that proxies or OS resolvers may parse as loopback/private IPs.
// isNonCanonicalNumericHost 拦截十进制整数、十六进制或八进制前导零等非常规 IPv4 变形主机名，防止绕过字面量检查触发代理 SSRF。
func isNonCanonicalNumericHost(clean string) bool {
	if clean == "" {
		return true
	}
	allDigits := true
	for i := 0; i < len(clean); i++ {
		if clean[i] < '0' || clean[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return true
	}
	if strings.HasPrefix(clean, "0x") {
		return true
	}
	parts := strings.Split(clean, ".")
	if len(parts) >= 2 && len(parts) <= 4 {
		numericLabels := true
		hasNonCanonical := false
		for _, p := range parts {
			if p == "" {
				numericLabels = false
				break
			}
			if strings.HasPrefix(p, "0x") {
				hasNonCanonical = true
				continue
			}
			if len(p) > 1 && p[0] == '0' {
				hasNonCanonical = true
			}
			for i := 0; i < len(p); i++ {
				if p[i] < '0' || p[i] > '9' {
					numericLabels = false
					break
				}
			}
			if !numericLabels {
				break
			}
		}
		if numericLabels && (hasNonCanonical || len(parts) < 4) {
			return true
		}
	}
	return false
}

// validateProbeTargetHost enforces M15/P1-5 SSRF rules across both direct connections and local HTTP/HTTPS proxies.
// validateProbeTargetHost 同时覆盖直连与本地代理场景：拦截私网/环回/云元数据 IP、非常规数字主机名、内网及泛解析环回后缀，直连时并核验 DNS 解析全公网。
func validateProbeTargetHost(ctx context.Context, host string, viaProxy bool) error {
	_, err := resolveAndValidateProbeAddrs(ctx, host, viaProxy)
	return err
}

// resolveAndValidateProbeAddrs validates host and returns the vetted public IP list for direct dialing (eliminating DNS Rebinding TOCTOU).
// resolveAndValidateProbeAddrs 校验目标主机并在直连模式下返回已审定的公网 IP 列表供 DialContext 直拨，彻底消除 DNS 重绑定 TOCTOU 窗口。
func resolveAndValidateProbeAddrs(ctx context.Context, host string, viaProxy bool) ([]netip.Addr, error) {
	clean := strings.TrimSuffix(strings.Trim(strings.TrimSpace(strings.ToLower(host)), "[]"), ".")
	if clean == "" || clean == "localhost" {
		return nil, fmt.Errorf("blocked private or local probe target: %s", host)
	}
	if addr, err := netip.ParseAddr(clean); err == nil {
		if isBlockedProbeAddr(addr) {
			return nil, fmt.Errorf("blocked private or local probe IP: %s", addr)
		}
		return []netip.Addr{addr.Unmap()}, nil
	}
	if isNonCanonicalNumericHost(clean) {
		return nil, fmt.Errorf("blocked non-canonical numeric probe host: %s", host)
	}
	// Reject single-label intranet hostnames (e.g. "intranet", "jenkins", "corp-git") and reserved local/rebinding suffixes.
	if !strings.Contains(clean, ".") {
		return nil, fmt.Errorf("blocked single-label intranet probe host: %s", host)
	}
	for _, suf := range reservedLocalProbeSuffixes {
		if strings.HasSuffix(clean, suf) {
			return nil, fmt.Errorf("blocked reserved local probe domain: %s", host)
		}
	}
	if viaProxy {
		return nil, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", clean)
	if err != nil {
		return nil, fmt.Errorf("resolve probe host %s: %w", clean, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no IP addresses resolved for %s", clean)
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, addr := range ips {
		if isBlockedProbeAddr(addr) {
			return nil, fmt.Errorf("blocked private or local probe IP: %s", addr)
		}
		out = append(out, addr.Unmap())
	}
	return out, nil
}

// isBlockedProbeAddr reports whether addr belongs to loopback, private, link-local, CGNAT, multicast, reserved, or embedded-private IPv6 transition space.
// isBlockedProbeAddr 判断 IP 是否属于环回、私网、链路本地（含 169.254.169.254）、CGNAT、保留段或内嵌私网 IPv4 的 NAT64/6to4/IPv4-compatible IPv6 地址。
func isBlockedProbeAddr(addr netip.Addr) bool {
	a := addr.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return true
	}
	if a.Is4() {
		b := a.As4()
		// Block 0.0.0.0/8, CGNAT 100.64.0.0/10, 192.0.0.0/24, 192.0.2.0/24, 198.18.0.0/15, 198.51.100.0/24, 203.0.113.0/24, and reserved 240.0.0.0/4.
		if b[0] == 0 ||
			(b[0] == 100 && b[1] >= 64 && b[1] <= 127) ||
			(b[0] == 192 && b[1] == 0 && (b[2] == 0 || b[2] == 2)) ||
			(b[0] == 198 && (b[1] == 18 || b[1] == 19)) ||
			(b[0] == 198 && b[1] == 51 && b[2] == 100) ||
			(b[0] == 203 && b[1] == 0 && b[2] == 113) ||
			b[0] >= 240 {
			return true
		}
		return false
	}
	if a.Is6() {
		b := a.As16()
		// Block IPv4-compatible ::/96 (deprecated, e.g. ::127.0.0.1 or ::169.254.169.254).
		allZeroPrefix := true
		for i := 0; i < 12; i++ {
			if b[i] != 0 {
				allZeroPrefix = false
				break
			}
		}
		if allZeroPrefix {
			return true
		}
		// Block NAT64 well-known 64:ff9b::/96 when embedded IPv4 is blocked, and block local-use NAT64 64:ff9b:1::/48 unconditionally.
		if b[0] == 0x00 && b[1] == 0x64 && b[2] == 0xff && b[3] == 0x9b {
			if b[4] == 0x00 && b[5] == 0x01 {
				return true
			}
			embedded := netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
			if isBlockedProbeAddr(embedded) {
				return true
			}
		}
		// Block 6to4 2002::/16 when embedded IPv4 (bytes 2..5) is blocked.
		if b[0] == 0x20 && b[1] == 0x02 {
			embedded := netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]})
			if isBlockedProbeAddr(embedded) {
				return true
			}
		}
		// Block Teredo 2001:0000::/32 and documentation 2001:db8::/32.
		if b[0] == 0x20 && b[1] == 0x01 && ((b[2] == 0x00 && b[3] == 0x00) || (b[2] == 0x0d && b[3] == 0xb8)) {
			return true
		}
	}
	return false
}

// inspectCSPFrameAncestors checks Content-Security-Policy headers for restrictive frame-ancestors directives.
// inspectCSPFrameAncestors 检查 CSP 响应头中的 frame-ancestors 指令是否禁止外部页面内嵌。
func inspectCSPFrameAncestors(headers []string) string {
	for _, raw := range headers {
		for _, directive := range strings.Split(raw, ";") {
			fields := strings.Fields(strings.TrimSpace(directive))
			if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
				continue
			}
			allowedAll := false
			for _, tok := range fields[1:] {
				if tok == "*" {
					allowedAll = true
					break
				}
			}
			if !allowedAll {
				return "Blocked by Content-Security-Policy frame-ancestors"
			}
		}
	}
	return ""
}

//endregion -----------------------------------------------------------------
