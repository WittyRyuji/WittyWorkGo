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
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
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

// Window provides frameless titlebar controls, OS pickers, and safe path/URL opening for the desktop shell.
// Window 为无边框桌面壳提供控窗、原生文件/目录选框及受白名单约束的路径与外链打开能力。
type Window struct {
	local       *core.DataLocal
	router      *locale.Router
	delegate    WindowDelegate
	workspace   *Workspace
	probeClient *http.Client

	badgeMu   sync.Mutex
	lastBadge int
}

// NewWindow creates a Window service backed by an optional OS WindowDelegate.
// NewWindow 构造由外层桌面壳委托驱动的 Window 服务实例。
func NewWindow(local *core.DataLocal, router *locale.Router, delegate WindowDelegate, ws *Workspace) *Window {
	return &Window{
		local:     local,
		router:    router,
		delegate:  delegate,
		workspace: ws,
		lastBadge: -1,
		probeClient: &http.Client{
			Timeout: webProbeTimeout,
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout: 3 * time.Second,
				}).DialContext,
				MaxIdleConns:    8,
				IdleConnTimeout: 30 * time.Second,
			},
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

// PickDirectory opens a native OS folder selection dialog.
// PickDirectory 调起操作系统原生目录选择对话框。
func (w *Window) PickDirectory(title string) (PathPickDTO, error) {
	if w.delegate == nil {
		return PathPickDTO{Cancelled: true}, nil
	}
	picked, cancelled, err := w.delegate.PickDirectory(strings.TrimSpace(title))
	if err != nil {
		return PathPickDTO{}, err
	}
	return PathPickDTO{Path: picked, Cancelled: cancelled}, nil
}

// PickFile opens a native OS file selection dialog with optional extension filters.
// PickFile 调起操作系统原生文件选择对话框并应用可选扩展名过滤。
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
	if !cancelled && strings.TrimSpace(picked) != "" && w.workspace != nil {
		w.workspace.AllowPickedPath(picked)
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
		p, err := w.workspace.ProjectPath(projectID)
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

// SyncEmbeddedBrowser synchronizes visibility, URL, and docked client geometry of the targeted in-pane native WebView2 browser tab.
// SyncEmbeddedBrowser 同步右侧栏指定标签页内嵌原生 WebView2 浏览器的显隐状态、网址与停靠几何区域，支持任意多浏览器标签并存。
func (w *Window) SyncEmbeddedBrowser(req EmbeddedBrowserSyncReq) error {
	req.TabID = normalizeBrowserTabID(req.TabID)
	if req.Visible {
		trimmed := strings.TrimSpace(req.URL)
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
		}
		req.URL = parsed.String()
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

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return WebProbeDTO{URL: cleanURL, Embeddable: false, Reason: err.Error()}, nil
	}
	req.Header.Set("User-Agent", "WittyWorkGo-Browser/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")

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
