//go:build windows && desktop

/*
    WITTYCODE APPLICATION

	Windows CGO_ENABLED=0 native Wails v3.1.0 WebView2 frameless window bootstrap and service wiring

    File    : desktop/launch_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Sole file in the entire repository permitted to import github.com/wailsapp/wails/v3 and embed desktop/ui/dist.
*/

package desktop

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/w32"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/desktop/aaf"
	"wittycode/desktop/service"
)

// region Embedded Production Assets ----------------------------------------

// embeddedDistFS embeds built Vite frontend artifacts strictly in Windows desktop builds so headless CI never requires desktop/ui/dist.
// embeddedDistFS 仅在 Windows 桌面标签编译时嵌入 Vite 构建产物，确保无头 CI 无需预先编译前端。
//
//go:embed all:ui/dist
var embeddedDistFS embed.FS

// embeddedFaviconICO embeds the multi-resolution Windows .ico asset for runtime WM_SETICON taskbar and Alt+Tab icons.
// embeddedFaviconICO 嵌入全分辨率 Windows 图标文件，用于在运行期为窗口设置大小图标（任务栏与 Alt+Tab）。
//
//go:embed ui/asset/icon/favicon.ico
var embeddedFaviconICO []byte

// embeddedAppIconPNG embeds the PNG brand icon for Wails application metadata.
// embeddedAppIconPNG 嵌入 PNG 应用图标用于 Wails 应用选项与默认弹窗。
//
//go:embed ui/asset/icon/app_icon.png
var embeddedAppIconPNG []byte

//endregion -----------------------------------------------------------------

// region Wails Adapter Bridges ---------------------------------------------

// wailsEventSink forwards desktop/service and desktop/aaf events strictly to the trusted main WebView2 window.
// wailsEventSink 将 Go 后端事件严格单播给受信任的主 WebView2 窗口，绝不向嵌入网页子窗口广播。
type wailsEventSink struct {
	mu      sync.RWMutex
	mainWin *application.WebviewWindow
}

// attach binds the trusted main Wails WebView2 window handle once constructed.
// attach 在主窗口创建后注入唯一允许接收后端事件的目标句柄。
func (s *wailsEventSink) attach(mainWin *application.WebviewWindow) {
	s.mu.Lock()
	s.mainWin = mainWin
	s.mu.Unlock()
}

// Emit dispatches a named event payload strictly to the main WebView2 window (never to untrusted child browser tabs).
// Emit 仅将命名事件负载单播给主 WebView2 窗口，防止第三方嵌入式网页窃听流式内容或审批状态。
func (s *wailsEventSink) Emit(name string, payload any) {
	s.mu.RLock()
	w := s.mainWin
	s.mu.RUnlock()
	if w == nil {
		return
	}
	event := &application.CustomEvent{Name: name, Data: payload}
	if name != service.EventDataWitty || len(event.ToJSON()) <= inlineBudget {
		w.DispatchWailsEvent(event)
		return
	}
	// Check the actual serialized wrapper and dispatch only to the trusted main window.
	// 按真实事件外壳计量，每个分片仅进入可信主窗口。
	measure := func(part dataPart) int {
		return len((&application.CustomEvent{Name: dataPartEvent, Data: part}).ToJSON())
	}
	if err := splitEvent(payload, measure, func(part dataPart) {
		w.DispatchWailsEvent(&application.CustomEvent{Name: dataPartEvent, Data: part})
	}); err != nil {
		w.DispatchWailsEvent(&application.CustomEvent{Name: "witty:stream-reset", Data: "fragment"})
	}
}

// embeddedBrowserTab holds one docked child WebView2 instance and its last known URL and geometry.
// embeddedBrowserTab 保存单个停靠在右侧栏中的子 WebView2 浏览器标签句柄、网址与几何坐标。
type embeddedBrowserTab struct {
	tabID   string
	win     *application.WebviewWindow
	visible bool
	url     string
	rect    win32Rect
}

// wailsWindowDelegate implements service.WindowDelegate using Wails v3 native Win32 dialogs, window handles, and a multi-tab docked child WebView2 pool.
// wailsWindowDelegate 借助 Wails v3 原生窗口、文件对话框与多标签停靠子 WebView2 池实现 service.WindowDelegate。
type wailsWindowDelegate struct {
	mu     sync.RWMutex
	app    *application.App
	win    *application.WebviewWindow
	events service.EventSink
	router *locale.Router

	embedOpMu      sync.Mutex
	embedMu        sync.Mutex
	embedClosing   atomic.Bool
	embeddedTabs   map[string]*embeddedBrowserTab
	activeEmbedTab string

	taskbarMu      sync.Mutex
	taskbar        *w32.ITaskbarList3
	overlayIcon    w32.HICON
	bigIcon        w32.HICON
	smallIcon      w32.HICON
	iconsApplied   bool
	pendingBadge   int
	lastBadgeCount int
	geo            *windowGeometryTracker
}

// attach binds the Wails application, main frameless window handles, event sink, and locale router.
// attach 绑定已创建的 Wails 应用、主无边框窗口句柄、前端事件推送通道及多语言路由器。
func (d *wailsWindowDelegate) attach(a *application.App, w *application.WebviewWindow, events service.EventSink, router *locale.Router) {
	d.mu.Lock()
	d.app = a
	d.win = w
	d.events = events
	d.router = router
	d.mu.Unlock()
}

// attachGeometry binds the windowGeometryTracker so custom titlebar Close can snapshot bounds and hide immediately.
// attachGeometry 绑定主窗口几何追踪器，使自定义标题栏关闭按钮在毫秒级隐藏窗口前先完成坐标采样。
func (d *wailsWindowDelegate) attachGeometry(geo *windowGeometryTracker) {
	d.mu.Lock()
	d.geo = geo
	d.mu.Unlock()
}

// bringToFront restores and focuses the main frameless window safely under lock (used by SingleInstance launch hook).
// bringToFront 在持锁状态下安全读取主窗口句柄并置前聚焦，供单实例二次拉起回调调用以消除数据竞争。
func (d *wailsWindowDelegate) bringToFront() {
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	if w != nil {
		w.UnMinimise()
		w.Show()
		w.Focus()
	}
}

// Minimize minimizes the main frameless WebView2 window.
// Minimize 最小化无边框主窗口。
func (d *wailsWindowDelegate) Minimize() {
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	if w != nil {
		w.Minimise()
	}
}

// ToggleMaximize toggles window maximize state and returns the resulting maximized flag.
// ToggleMaximize 切换主窗口最大化状态并返回切换后的布尔结果。
func (d *wailsWindowDelegate) ToggleMaximize() bool {
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	if w == nil {
		return false
	}
	w.ToggleMaximise()
	return w.IsMaximised()
}

// Close snapshots final bounds, hides the main window immediately (<1ms), closes docked child browsers, and initiates clean Wails shutdown.
// Close 在毫秒级隐藏主窗口前先采样最终坐标，随后关闭停靠子浏览器并触发 Wails 后台优雅退出，彻底消除点关闭按钮后的视觉卡顿。
func (d *wailsWindowDelegate) Close() {
	d.mu.RLock()
	w := d.win
	geo := d.geo
	d.mu.RUnlock()
	if geo != nil {
		geo.captureLiveBounds()
	}
	if w != nil {
		w.Hide()
	}
	d.closeEmbeddedBrowser()
	if w != nil {
		w.Close()
	}
}

// closeEmbeddedBrowser closes and clears all docked child WebView2 browser tabs so Wails exits cleanly without risking a UI-thread AB-BA deadlock.
// closeEmbeddedBrowser 仅通过 embedClosing 原子标志与 embedMu 短锁摘除全部停靠子 WebView2 标签（绝不在 UI 线程持 embedOpMu，彻底杜绝与 SyncEmbeddedBrowser InvokeSync 的 AB-BA 死锁）。
func (d *wailsWindowDelegate) closeEmbeddedBrowser() {
	d.embedClosing.Store(true)
	d.embedMu.Lock()
	tabs := make([]*embeddedBrowserTab, 0, len(d.embeddedTabs))
	for _, tab := range d.embeddedTabs {
		tabs = append(tabs, tab)
	}
	d.embeddedTabs = nil
	d.activeEmbedTab = ""
	d.embedMu.Unlock()
	for _, tab := range tabs {
		if tab.win != nil {
			tab.win.Close()
		}
	}
}

// emitBrowserEvent emits navigation loading/completion telemetry for one embedded browser tab to the main frontend.
// emitBrowserEvent 向主前端推送单个内置浏览器标签的加载状态与进度事件。
func (d *wailsWindowDelegate) emitBrowserEvent(ev service.BrowserEventDTO) {
	d.mu.RLock()
	sink := d.events
	d.mu.RUnlock()
	if sink != nil {
		sink.Emit(service.EventBrowser, ev)
	}
}

// StartResize posts a non-blocking Win32 WM_NCLBUTTONDOWN hit-test message on the UI thread to start native window resizing.
// StartResize 在主 UI 线程投递非阻塞 Win32 WM_NCLBUTTONDOWN 缩放消息，提供大热区且跟手的无边框窗口缩放体验。
func (d *wailsWindowDelegate) StartResize(edge string) {
	htCode, ok := resizeEdgeHitTest[strings.ToLower(strings.TrimSpace(edge))]
	if !ok {
		return
	}
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	if w == nil {
		return
	}
	application.InvokeSync(func() {
		if w.IsMaximised() {
			return
		}
		hwnd := uintptr(w.NativeWindow())
		if hwnd == 0 {
			return
		}
		_, _, _ = procReleaseCapture.Call()
		_, _, _ = procPostMessageW.Call(hwnd, wmNCLButtonDown, htCode, 0)
	})
}

// PickDirectory opens a native Windows folder selection dialog attached to the main window.
// PickDirectory 调起原生 Windows 目录选择对话框。
func (d *wailsWindowDelegate) PickDirectory(title string) (string, bool, error) {
	d.mu.RLock()
	a := d.app
	w := d.win
	d.mu.RUnlock()
	if a == nil {
		return "", true, nil
	}
	dlg := a.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false)
	if title != "" {
		dlg.SetTitle(title)
	}
	if w != nil {
		dlg.AttachToWindow(w)
	}
	picked, err := dlg.PromptForSingleSelection()
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "cancel") {
			return "", true, nil
		}
		return "", true, err
	}
	if strings.TrimSpace(picked) == "" {
		return "", true, nil
	}
	return picked, false, nil
}

// PickFile opens a native Windows file selection dialog with optional filter patterns.
// PickFile 调起原生 Windows 文件选择对话框并附加可选扩展名过滤条件。
func (d *wailsWindowDelegate) PickFile(title string, patterns []string) (string, bool, error) {
	d.mu.RLock()
	a := d.app
	w := d.win
	d.mu.RUnlock()
	if a == nil {
		return "", true, nil
	}
	dlg := a.Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false)
	if title != "" {
		dlg.SetTitle(title)
	}
	if len(patterns) > 0 {
		dlg.AddFilter("Supported Files", strings.Join(patterns, ";"))
	}
	if w != nil {
		dlg.AttachToWindow(w)
	}
	picked, err := dlg.PromptForSingleSelection()
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "cancel") {
			return "", true, nil
		}
		return "", true, err
	}
	if strings.TrimSpace(picked) == "" {
		return "", true, nil
	}
	return picked, false, nil
}

// ConfirmAction displays a native OS Wails QuestionDialog attached to the visible main window with Fail-Closed guards for headless/hidden windows and ctx cancellation.
// ConfirmAction 通过 Wails 原生 QuestionDialog 弹出系统确认框征询用户授权；主窗口无效、不可见或 ctx 取消时严格 Fail-Closed 拒绝，绝不挂死 RPC。
func (d *wailsWindowDelegate) ConfirmAction(ctx context.Context, title, message string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	d.mu.RLock()
	a := d.app
	w := d.win
	router := d.router
	d.mu.RUnlock()
	if a == nil || w == nil {
		return false, fmt.Errorf("native confirmation window unavailable")
	}

	allowLabel, cancelLabel := "Allow", "Cancel"
	if router != nil {
		if s := strings.TrimSpace(router.Text(locale.SurfaceDesktop, "desktop.confirm.allow")); s != "" && s != "desktop.confirm.allow" {
			allowLabel = s
		}
		if s := strings.TrimSpace(router.Text(locale.SurfaceDesktop, "desktop.confirm.cancel")); s != "" && s != "desktop.confirm.cancel" {
			cancelLabel = s
		}
	}

	// Visibility & validity Fail-Closed guard on the UI thread before spawning a modal dialog.
	visible := false
	application.InvokeSync(func() {
		hwnd := uintptr(w.NativeWindow())
		if hwnd == 0 {
			return
		}
		isWin, _, _ := procIsWindow.Call(hwnd)
		if isWin == 0 {
			return
		}
		if w.IsMinimised() {
			w.UnMinimise()
			w.Show()
			w.Focus()
		}
		isVis, _, _ := procIsWindowVisible.Call(hwnd)
		visible = isVis != 0
	})
	if !visible {
		return false, fmt.Errorf("main window is hidden or unavailable for confirmation")
	}

	resultCh := make(chan bool, 1)
	go func() {
		var approved atomic.Bool
		dlg := a.Dialog.Question().
			SetTitle(strings.TrimSpace(title)).
			SetMessage(strings.TrimSpace(message)).
			AttachToWindow(w)
		cancelBtn := dlg.AddButton(cancelLabel).SetAsDefault().SetAsCancel().OnClick(func() {
			approved.Store(false)
		})
		dlg.AddButton(allowLabel).OnClick(func() {
			approved.Store(true)
		})
		dlg.SetDefaultButton(cancelBtn)
		dlg.SetCancelButton(cancelBtn)
		dlg.Show()
		resultCh <- approved.Load()
	}()

	select {
	case ok := <-resultCh:
		return ok, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// RevealPath reveals an allowlisted directory or highlights a file inside Windows Explorer without executing it.
// Uses explicit SysProcAttr.CmdLine quoting for /select,"<path>" so paths with spaces highlight cleanly in explorer.exe.
// RevealPath 使用系统资源管理器打开目录或在文件夹中高亮选中指定文件（含空格路径通过 /select,"..." 精确转义，绝不执行文件）。
func (d *wailsWindowDelegate) RevealPath(absPath string) error {
	clean := filepath.Clean(absPath)
	if strings.Contains(clean, `"`) {
		return fmt.Errorf("invalid path containing quote")
	}
	var cmd *exec.Cmd
	if info, err := os.Stat(clean); err == nil && !info.IsDir() {
		cmd = exec.Command("explorer.exe")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine: `explorer.exe /select,"` + clean + `"`,
		}
	} else {
		cmd = exec.Command("explorer.exe", clean)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

// OpenLocalPath opens a validated non-executable local file or directory using its OS default associated handler.
// OpenLocalPath 使用操作系统默认关联程序打开已经安全扩展名与敏感路径校验的本地文件或目录。
func (d *wailsWindowDelegate) OpenLocalPath(absPath string) error {
	clean := filepath.Clean(absPath)
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", clean)
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

// OpenURL opens a validated http/https URL in the user's default system browser.
// OpenURL 通过系统默认浏览器打开已校验协议的 http/https 链接。
func (d *wailsWindowDelegate) OpenURL(rawURL string) error {
	d.mu.RLock()
	a := d.app
	d.mu.RUnlock()
	if a == nil {
		return nil
	}
	return a.Browser.OpenURL(rawURL)
}

// SyncEmbeddedBrowser lazily creates, reparents, positions, switches, and navigates per-tab frameless WS_CHILD WebView2 browsers docked inside Right Panel.
// Serializes browser operations with embedOpMu while keeping embedMu strictly for short map updates so WebView2 UI callbacks never deadlock.
// SyncEmbeddedBrowser 按 tabId 懒创建并管理多标签停靠式子 WebView2 浏览器；通过 embedOpMu 串行化操作且绝不在持 embedMu 时调用 Wails UI 同步方法以防重入死锁。
func (d *wailsWindowDelegate) SyncEmbeddedBrowser(req service.EmbeddedBrowserSyncReq) error {
	d.embedOpMu.Lock()
	defer d.embedOpMu.Unlock()

	hideOtherTabs := func(exceptTabID string) {
		d.embedMu.Lock()
		var toHide []*application.WebviewWindow
		for id, tab := range d.embeddedTabs {
			if id == exceptTabID || tab == nil || tab.win == nil || !tab.visible {
				continue
			}
			tab.visible = false
			toHide = append(toHide, tab.win)
		}
		if exceptTabID == "" {
			d.activeEmbedTab = ""
		}
		d.embedMu.Unlock()
		for _, w := range toHide {
			w.Hide()
		}
	}

	if !req.Visible {
		hideOtherTabs("")
		return nil
	}

	tabID := strings.TrimSpace(req.TabID)
	if tabID == "" {
		tabID = "default"
	}

	d.mu.RLock()
	a := d.app
	mainWin := d.win
	d.mu.RUnlock()
	if a == nil || mainWin == nil {
		return nil
	}

	var mainClient win32Rect
	var mainHWND uintptr
	application.InvokeSync(func() {
		mainHWND = uintptr(mainWin.NativeWindow())
		if mainHWND != 0 {
			_, _, _ = procGetClientRect.Call(mainHWND, uintptr(unsafe.Pointer(&mainClient)))
		}
	})
	clientW := int(mainClient.Right - mainClient.Left)
	clientH := int(mainClient.Bottom - mainClient.Top)
	if mainHWND == 0 || clientW <= 0 || clientH <= 0 {
		return nil
	}

	scaleX := float64(clientW) / req.ViewportWidth
	scaleY := float64(clientH) / req.ViewportHeight
	physX := int(math.Round(req.X * scaleX))
	physY := int(math.Round(req.Y * scaleY))
	physW := int(math.Round(req.Width * scaleX))
	physH := int(math.Round(req.Height * scaleY))

	if physX < 0 {
		physX = 0
	}
	if physY < 0 {
		physY = 0
	}
	if physX >= clientW || physY >= clientH {
		hideOtherTabs("")
		return nil
	}
	if physX+physW > clientW {
		physW = clientW - physX
	}
	if physY+physH > clientH {
		physH = clientH - physY
	}
	if physW < 16 || physH < 16 {
		hideOtherTabs("")
		return nil
	}

	targetRect := win32Rect{
		Left:   int32(physX),
		Top:    int32(physY),
		Right:  int32(physX + physW),
		Bottom: int32(physY + physH),
	}

	hideOtherTabs(tabID)

	d.embedMu.Lock()
	if d.embedClosing.Load() {
		d.embedMu.Unlock()
		return nil
	}
	if d.embeddedTabs == nil {
		d.embeddedTabs = make(map[string]*embeddedBrowserTab)
	}
	d.activeEmbedTab = tabID
	tab := d.embeddedTabs[tabID]
	d.embedMu.Unlock()

	if tab == nil {
		initW := int(math.Round(req.Width))
		if initW < 240 {
			initW = 240
		}
		initH := int(math.Round(req.Height))
		if initH < 240 {
			initH = 240
		}
		d.emitBrowserEvent(service.BrowserEventDTO{
			TabID:    tabID,
			URL:      req.URL,
			Loading:  true,
			Progress: 20,
		})
		child := a.Window.NewWithOptions(application.WebviewWindowOptions{
			Name:             "embed-" + tabID,
			Title:            "WittyWorkGo Embedded Browser",
			URL:              req.URL,
			Width:            initW,
			Height:           initH,
			Frameless:        true,
			Hidden:           true,
			DisableResize:    true,
			DevToolsEnabled:  false,
			BackgroundColour: application.NewRGB(255, 255, 255),
			Windows: application.WindowsWindow{
				HiddenOnTaskbar:                   true,
				DisableFramelessWindowDecorations: true,
				DisableMenu:                       true,
				EnableSwipeGestures:               true,
				GeneralAutofillEnabled:            false,
				PasswordAutosaveEnabled:           false,
				Permissions: map[application.CoreWebView2PermissionKind]application.CoreWebView2PermissionState{
					application.CoreWebView2PermissionKindUnknownPermission: application.CoreWebView2PermissionStateDeny,
					application.CoreWebView2PermissionKindMicrophone:        application.CoreWebView2PermissionStateDeny,
					application.CoreWebView2PermissionKindCamera:            application.CoreWebView2PermissionStateDeny,
					application.CoreWebView2PermissionKindGeolocation:       application.CoreWebView2PermissionStateDeny,
					application.CoreWebView2PermissionKindNotifications:     application.CoreWebView2PermissionStateDeny,
					application.CoreWebView2PermissionKindOtherSensors:      application.CoreWebView2PermissionStateDeny,
					application.CoreWebView2PermissionKindClipboardRead:     application.CoreWebView2PermissionStateDeny,
				},
			},
		})
		if child == nil {
			return fmt.Errorf("create docked embedded browser view: nil window")
		}

		// Notify main WebView when WebView2 completes page navigation so the AG-style loading bar finishes crisply.
		capturedTabID := tabID
		child.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(_ *application.WindowEvent) {
			d.embedMu.Lock()
			curURL := ""
			if cur := d.embeddedTabs[capturedTabID]; cur != nil {
				curURL = cur.url
			}
			d.embedMu.Unlock()
			d.emitBrowserEvent(service.BrowserEventDTO{
				TabID:    capturedTabID,
				URL:      curURL,
				Loading:  false,
				Progress: 100,
			})
		})

		application.InvokeSync(func() {
			childHWND := uintptr(child.NativeWindow())
			if childHWND == 0 {
				return
			}
			ensureSiblingClipping(mainHWND)

			style := getWindowLongPtr(childHWND, gwlStyle)
			style &^= wsOverlappedWindow | wsPopup | wsVisible
			style |= wsChild | wsClipChildren | wsClipSiblings
			setWindowLongPtr(childHWND, gwlStyle, style)

			exStyle := getWindowLongPtr(childHWND, gwlExStyle)
			exStyle &^= wsExAppWindow | wsExWindowEdge | wsExClientEdge | wsExDlgModalFrame | wsExLayered
			setWindowLongPtr(childHWND, gwlExStyle, exStyle)

			_, _, _ = procSetParent.Call(childHWND, mainHWND)
			_, _, _ = procSetWindowPos.Call(
				childHWND,
				hwndTop,
				uintptr(physX),
				uintptr(physY),
				uintptr(physW),
				uintptr(physH),
				uintptr(swpNoActivate|swpFrameChanged),
			)
		})

		tab = &embeddedBrowserTab{
			tabID:   tabID,
			win:     child,
			visible: true,
			url:     req.URL,
			rect:    targetRect,
		}
		d.embedMu.Lock()
		if d.embedClosing.Load() || d.embeddedTabs == nil {
			d.embedMu.Unlock()
			child.Close()
			return nil
		}
		d.embeddedTabs[tabID] = tab
		d.embedMu.Unlock()

		child.Show()
		application.InvokeSync(func() {
			childHWND := uintptr(child.NativeWindow())
			if childHWND == 0 {
				return
			}
			ensureSiblingClipping(mainHWND)
			_, _, _ = procSetWindowPos.Call(
				childHWND,
				hwndTop,
				uintptr(physX),
				uintptr(physY),
				uintptr(physW),
				uintptr(physH),
				uintptr(swpNoActivate),
			)
		})
		return nil
	}

	d.embedMu.Lock()
	child := tab.win
	prevURL := tab.url
	prevRect := tab.rect
	wasVisible := tab.visible
	d.embedMu.Unlock()

	if req.URL != "" && req.URL != prevURL {
		d.emitBrowserEvent(service.BrowserEventDTO{
			TabID:    tabID,
			URL:      req.URL,
			Loading:  true,
			Progress: 20,
		})
		child.SetURL(req.URL)
		d.embedMu.Lock()
		tab.url = req.URL
		d.embedMu.Unlock()
	}

	if targetRect != prevRect || !wasVisible {
		application.InvokeSync(func() {
			childHWND := uintptr(child.NativeWindow())
			if childHWND == 0 {
				return
			}
			ensureSiblingClipping(mainHWND)
			_, _, _ = procSetWindowPos.Call(
				childHWND,
				hwndTop,
				uintptr(physX),
				uintptr(physY),
				uintptr(physW),
				uintptr(physH),
				uintptr(swpNoActivate),
			)
		})
		d.embedMu.Lock()
		tab.rect = targetRect
		d.embedMu.Unlock()
	}

	if !wasVisible {
		child.Show()
		application.InvokeSync(func() {
			childHWND := uintptr(child.NativeWindow())
			if childHWND == 0 {
				return
			}
			ensureSiblingClipping(mainHWND)
			_, _, _ = procSetWindowPos.Call(
				childHWND,
				hwndTop,
				0,
				0,
				0,
				0,
				uintptr(swpNoMove|swpNoSize|swpNoActivate),
			)
		})
		d.embedMu.Lock()
		tab.visible = true
		d.embedMu.Unlock()
	}

	return nil
}

// EmbeddedBrowserNav dispatches back/forward/reload commands to the targeted docked in-pane WebView2 browser tab.
// EmbeddedBrowserNav 向停靠在右侧栏指定标签页的原生 WebView2 浏览器派发后退、前进或刷新指令。
func (d *wailsWindowDelegate) EmbeddedBrowserNav(tabID, action string) error {
	d.embedMu.Lock()
	tab := d.embeddedTabs[tabID]
	if tab == nil && d.activeEmbedTab != "" {
		tab = d.embeddedTabs[d.activeEmbedTab]
	}
	var child *application.WebviewWindow
	var curURL string
	if tab != nil {
		child = tab.win
		curURL = tab.url
	}
	d.embedMu.Unlock()
	if child == nil {
		return nil
	}
	switch action {
	case "back":
		child.ExecJS("window.history.back();")
	case "forward":
		child.ExecJS("window.history.forward();")
	case "reload":
		d.emitBrowserEvent(service.BrowserEventDTO{
			TabID:    tabID,
			URL:      curURL,
			Loading:  true,
			Progress: 20,
		})
		child.Reload()
	}
	return nil
}

// CloseEmbeddedBrowserTab closes and removes one browser tab's native child WebView2 window.
// CloseEmbeddedBrowserTab 关闭并释放单个多标签内置浏览器的子 WebView2 窗口。
func (d *wailsWindowDelegate) CloseEmbeddedBrowserTab(tabID string) error {
	d.embedMu.Lock()
	tab := d.embeddedTabs[tabID]
	delete(d.embeddedTabs, tabID)
	if d.activeEmbedTab == tabID {
		d.activeEmbedTab = ""
	}
	d.embedMu.Unlock()
	if tab != nil && tab.win != nil {
		tab.win.Close()
	}
	return nil
}

// applyWindowIcons sets native Win32 large and small window icons from embeddedFaviconICO on the UI thread.
// applyWindowIcons 在 UI 线程中将内嵌多分辨率 .ico 绑定到主窗口大小图标（任务栏与 Alt+Tab 清晰渲染）。
func (d *wailsWindowDelegate) applyWindowIcons() {
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	if w == nil || len(embeddedFaviconICO) == 0 {
		return
	}
	application.InvokeAsync(func() {
		hwnd := uintptr(w.NativeWindow())
		if hwnd == 0 {
			return
		}
		d.taskbarMu.Lock()
		if d.iconsApplied {
			d.taskbarMu.Unlock()
			return
		}
		d.iconsApplied = true
		d.taskbarMu.Unlock()

		big, bErr := w32.CreateLargeHIconFromImage(embeddedFaviconICO)
		small, sErr := w32.CreateSmallHIconFromImage(embeddedFaviconICO)
		d.taskbarMu.Lock()
		if bErr == nil && big != 0 {
			d.bigIcon = big
			_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconBig, uintptr(big))
		}
		if sErr == nil && small != 0 {
			d.smallIcon = small
			_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, uintptr(small))
		}
		pending := d.pendingBadge
		d.taskbarMu.Unlock()

		if pending > 0 {
			d.applyBadgeOnUIThread(w, pending)
		}
	})
}

// SetTaskbarBadge renders a native Windows taskbar red notification count overlay (0 clears the badge).
// SetTaskbarBadge 调用 Windows 原生 ITaskbarList3.SetOverlayIcon 更新任务栏红点数字角标（0 为清除）。
func (d *wailsWindowDelegate) SetTaskbarBadge(count int) {
	if count < 0 {
		count = 0
	}
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	if w == nil {
		d.taskbarMu.Lock()
		d.pendingBadge = count
		d.taskbarMu.Unlock()
		return
	}
	application.InvokeAsync(func() {
		d.applyBadgeOnUIThread(w, count)
	})
}

// applyBadgeOnUIThread creates or clears the ITaskbarList3 overlay HICON on the STA UI thread.
// applyBadgeOnUIThread 在 STA 主界面线程上应用或清除 ITaskbarList3 任务栏角标句柄并安全回收旧句柄。
func (d *wailsWindowDelegate) applyBadgeOnUIThread(w *application.WebviewWindow, count int) {
	hwnd := w32.HWND(w.NativeWindow())
	if hwnd == 0 {
		d.taskbarMu.Lock()
		d.pendingBadge = count
		d.taskbarMu.Unlock()
		return
	}

	d.taskbarMu.Lock()
	prevCount := d.lastBadgeCount
	d.pendingBadge = count
	if d.taskbar == nil {
		tb, err := w32.NewTaskbarList3()
		if err != nil {
			d.taskbarMu.Unlock()
			return
		}
		d.taskbar = tb
	}
	tb := d.taskbar
	oldOverlay := d.overlayIcon
	d.taskbarMu.Unlock()

	if count <= 0 {
		_ = tb.SetOverlayIcon(hwnd, 0, nil)
		d.taskbarMu.Lock()
		d.overlayIcon = 0
		d.lastBadgeCount = 0
		d.taskbarMu.Unlock()
		if oldOverlay != 0 {
			w32.DestroyIcon(oldOverlay)
		}
		return
	}

	pngBytes, err := renderTaskbarBadgePNG(count)
	if err != nil {
		return
	}
	nextOverlay, err := w32.CreateSmallHIconFromImage(pngBytes)
	if err != nil || nextOverlay == 0 {
		return
	}
	desc := fmt.Sprintf("%d session(s) need attention", count)
	descPtr, _ := syscall.UTF16PtrFromString(desc)
	if err := tb.SetOverlayIcon(hwnd, nextOverlay, descPtr); err != nil {
		w32.DestroyIcon(nextOverlay)
		return
	}

	d.taskbarMu.Lock()
	d.overlayIcon = nextOverlay
	d.lastBadgeCount = count
	d.taskbarMu.Unlock()
	if oldOverlay != 0 {
		w32.DestroyIcon(oldOverlay)
	}
	if count > prevCount && !w.IsFocused() {
		w.Flash(true)
	}
}

// cleanupTaskbarAndIcons releases the STA ITaskbarList3 COM interface and destroys owned Win32 HICON handles.
// cleanupTaskbarAndIcons 在主窗口关闭时于 UI 线程安全释放 COM 任务栏接口与全部自建图标句柄。
func (d *wailsWindowDelegate) cleanupTaskbarAndIcons() {
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	application.InvokeSync(func() {
		d.taskbarMu.Lock()
		tb := d.taskbar
		ov := d.overlayIcon
		big := d.bigIcon
		small := d.smallIcon
		d.taskbar = nil
		d.overlayIcon = 0
		d.bigIcon = 0
		d.smallIcon = 0
		d.taskbarMu.Unlock()

		if tb != nil {
			if w != nil {
				if hwnd := w32.HWND(w.NativeWindow()); hwnd != 0 {
					_ = tb.SetOverlayIcon(hwnd, 0, nil)
				}
			}
			tb.Release()
		}
		if ov != 0 {
			w32.DestroyIcon(ov)
		}
		if big != 0 {
			w32.DestroyIcon(big)
		}
		if small != 0 {
			w32.DestroyIcon(small)
		}
	})
}

//endregion -----------------------------------------------------------------
// region Window Geometry Persistence ---------------------------------------

// windowGeometryTracker records live window position, size, and maximize state and persists them across restarts.
// windowGeometryTracker 持续追踪主窗口位置、尺寸与最大化状态，并在拖拽防抖后及退出前同步落盘。
type windowGeometryTracker struct {
	mu           sync.Mutex
	app          *application.App
	win          *application.WebviewWindow
	settings     *service.Settings
	events       service.EventSink
	normalBounds application.Rect
	hasPosition  bool
	maximized    bool
	wantMaximize bool
	armed        bool
	captured     bool
	closed       bool
	saveTimer    *time.Timer
	persistDone  chan struct{}
	showOnce     sync.Once
}

// newWindowGeometryTracker initializes a geometry tracker seeded with the previously saved window bounds.
// newWindowGeometryTracker 使用上次持久化的窗口边界初始化主窗口几何追踪器。
func newWindowGeometryTracker(
	app *application.App,
	win *application.WebviewWindow,
	settings *service.Settings,
	events service.EventSink,
	saved service.WindowBoundsDTO,
) *windowGeometryTracker {
	return &windowGeometryTracker{
		app:      app,
		win:      win,
		settings: settings,
		events:   events,
		normalBounds: application.Rect{
			X:      saved.X,
			Y:      saved.Y,
			Width:  saved.Width,
			Height: saved.Height,
		},
		hasPosition:  saved.HasPosition,
		maximized:    saved.Maximized,
		wantMaximize: saved.Maximized,
	}
}

// resolveWindowRectOnScreens validates a saved window rectangle against connected displays and falls back to centered primary work area when off-screen.
// resolveWindowRectOnScreens 校验上次窗口矩形在当前多屏工作区中是否可见，若外接显示器已断开则自动回退到主屏安全区域。
func resolveWindowRectOnScreens(saved service.WindowBoundsDTO, screens []*application.Screen) (application.Rect, bool) {
	w := saved.Width
	if w < service.MinWindowWidth {
		w = service.DefaultWindowWidth
	}
	h := saved.Height
	if h < service.MinWindowHeight {
		h = service.DefaultWindowHeight
	}
	rect := application.Rect{
		X:      saved.X,
		Y:      saved.Y,
		Width:  w,
		Height: h,
	}
	if len(screens) == 0 {
		return rect, saved.HasPosition
	}

	var primary *application.Screen
	for _, sc := range screens {
		if sc != nil && sc.IsPrimary {
			primary = sc
			break
		}
	}
	if primary == nil {
		primary = screens[0]
	}

	if saved.HasPosition {
		var bestScreen *application.Screen
		bestArea := 0
		for _, sc := range screens {
			if sc == nil {
				continue
			}
			wa := sc.WorkArea
			if wa.Width <= 0 || wa.Height <= 0 {
				wa = sc.Bounds
			}
			inter := rect.Intersect(wa)
			if inter.Width >= 200 && inter.Height >= 80 && rect.Y >= wa.Y-8 {
				area := inter.Width * inter.Height
				if area > bestArea {
					bestArea = area
					bestScreen = sc
				}
			}
		}
		if bestScreen != nil {
			wa := bestScreen.WorkArea
			if wa.Width <= 0 || wa.Height <= 0 {
				wa = bestScreen.Bounds
			}
			if wa.Width > 0 && rect.Width > wa.Width {
				rect.Width = wa.Width
			}
			if wa.Height > 0 && rect.Height > wa.Height {
				rect.Height = wa.Height
			}
			if rect.Y < wa.Y {
				rect.Y = wa.Y
			}
			return rect, true
		}
	}

	if primary != nil {
		wa := primary.WorkArea
		if wa.Width <= 0 || wa.Height <= 0 {
			wa = primary.Bounds
		}
		if wa.Width > 0 && rect.Width > wa.Width {
			rect.Width = wa.Width
		}
		if wa.Height > 0 && rect.Height > wa.Height {
			rect.Height = wa.Height
		}
		if wa.Width > 0 && wa.Height > 0 {
			rect.X = wa.X + (wa.Width-rect.Width)/2
			rect.Y = wa.Y + (wa.Height-rect.Height)/2
			return rect, true
		}
	}
	return rect, false
}

// onFirstShow finishes initial geometry restoration (off-screen guard + maximize restore) and arms live persistence.
// onFirstShow 在主窗口首次展示时执行离屏保护与最大化恢复，随后开启实时窗口几何变更追踪。
func (t *windowGeometryTracker) onFirstShow() {
	t.showOnce.Do(func() {
		if t.win == nil || t.app == nil {
			return
		}
		screens := t.app.Screen.GetAll()
		t.mu.Lock()
		saved := service.WindowBoundsDTO{
			HasPosition: t.hasPosition,
			X:           t.normalBounds.X,
			Y:           t.normalBounds.Y,
			Width:       t.normalBounds.Width,
			Height:      t.normalBounds.Height,
			Maximized:   t.wantMaximize,
		}
		wantMax := t.wantMaximize
		t.mu.Unlock()

		if len(screens) > 0 && saved.HasPosition {
			resolved, ok := resolveWindowRectOnScreens(saved, screens)
			if ok && (resolved.X != saved.X || resolved.Y != saved.Y || resolved.Width != saved.Width || resolved.Height != saved.Height) {
				t.win.SetBounds(resolved)
				t.mu.Lock()
				t.normalBounds = resolved
				t.hasPosition = true
				t.mu.Unlock()
			}
		}
		var (
			maxNow    bool
			minNow    bool
			curBounds application.Rect
		)
		application.InvokeSync(func() {
			if wantMax && !t.win.IsMaximised() {
				t.win.Maximise()
			}
			maxNow = t.win.IsMaximised()
			minNow = t.win.IsMinimised()
			if !maxNow && !minNow {
				curBounds = t.win.Bounds()
			}
		})
		t.mu.Lock()
		if !maxNow && !minNow && curBounds.Width >= service.MinWindowWidth && curBounds.Height >= service.MinWindowHeight {
			t.normalBounds = curBounds
			t.hasPosition = true
		}
		t.maximized = maxNow
		t.armed = true
		t.mu.Unlock()

		t.emitMaximizedState(maxNow)
	})
}

// onGeometryChanged samples live bounds in a single UI-thread hop after move/resize/maximize transitions and schedules a debounced save.
// onGeometryChanged 在窗口移动、缩放或最大化切换后通过单次 UI 线程采样最新坐标并触发 350ms 防抖落盘。
func (t *windowGeometryTracker) onGeometryChanged() {
	if t.win == nil {
		return
	}
	t.mu.Lock()
	if !t.armed || t.closed || t.captured {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()

	var (
		minimised bool
		maximized bool
		sampled   application.Rect
	)
	application.InvokeSync(func() {
		minimised = t.win.IsMinimised()
		if minimised {
			return
		}
		maximized = t.win.IsMaximised()
		if !maximized {
			sampled = t.win.Bounds()
		}
	})
	if minimised {
		return
	}

	t.mu.Lock()
	if t.closed || t.captured {
		t.mu.Unlock()
		return
	}
	prevMax := t.maximized
	t.maximized = maximized
	if !maximized && sampled.Width >= service.MinWindowWidth && sampled.Height >= service.MinWindowHeight {
		t.normalBounds = sampled
		t.hasPosition = true
	}
	if t.saveTimer != nil {
		t.saveTimer.Stop()
	}
	t.saveTimer = time.AfterFunc(350*time.Millisecond, func() {
		t.persistSnapshot(false)
	})
	t.mu.Unlock()

	if maximized != prevMax {
		t.emitMaximizedState(maximized)
	}
}

// captureLiveBounds captures final live bounds once in memory (zero disk I/O) before the main window is hidden for shutdown.
// captureLiveBounds 在隐藏主窗口前于内存中一次性采样最终有效坐标（零磁盘 I/O），供关闭钩子与自定义关闭按钮毫秒级调用。
func (t *windowGeometryTracker) captureLiveBounds() {
	t.mu.Lock()
	if t.captured || t.closed {
		t.mu.Unlock()
		return
	}
	t.captured = true
	win := t.win
	t.mu.Unlock()

	if win == nil {
		return
	}
	var (
		minimised bool
		maximized bool
		sampled   application.Rect
	)
	application.InvokeSync(func() {
		minimised = win.IsMinimised()
		if minimised {
			return
		}
		maximized = win.IsMaximised()
		if !maximized {
			sampled = win.Bounds()
		}
	})
	if minimised {
		return
	}
	t.mu.Lock()
	t.maximized = maximized
	if !maximized && sampled.Width >= service.MinWindowWidth && sampled.Height >= service.MinWindowHeight {
		t.normalBounds = sampled
		t.hasPosition = true
	}
	t.mu.Unlock()
}

// flushAsync starts persisting the already-captured bounds snapshot off the UI thread so window hiding never blocks on disk fsync.
// flushAsync 在隐藏窗口后异步落盘已采样的几何快照（并与 OnShutdown 汇合等待），避免关闭时在 UI 线程阻塞等待磁盘写入。
func (t *windowGeometryTracker) flushAsync() {
	t.captureLiveBounds()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	if t.saveTimer != nil {
		t.saveTimer.Stop()
		t.saveTimer = nil
	}
	done := make(chan struct{})
	t.persistDone = done
	snap := service.WindowBoundsDTO{
		HasPosition: t.hasPosition,
		X:           t.normalBounds.X,
		Y:           t.normalBounds.Y,
		Width:       t.normalBounds.Width,
		Height:      t.normalBounds.Height,
		Maximized:   t.maximized,
	}
	settings := t.settings
	t.mu.Unlock()

	go func() {
		defer close(done)
		if settings != nil {
			_ = service.SaveWindowBounds(settings, snap)
		}
	}()
}

// flushSynchronously captures final live bounds (if not yet captured) and ensures disk persistence has completed before process exit.
// flushSynchronously 确保最终窗口坐标在进程退出前完成落盘；若关闭钩子已启动异步落盘则直接等待完成，绝不重复访问已销毁的 HWND。
func (t *windowGeometryTracker) flushSynchronously() {
	t.mu.Lock()
	done := t.persistDone
	alreadyClosed := t.closed
	t.mu.Unlock()
	if alreadyClosed {
		if done != nil {
			<-done
		}
		return
	}
	t.captureLiveBounds()
	t.persistSnapshot(true)
}

// persistSnapshot writes the latest tracked WindowBoundsDTO to disk via Settings.SaveWindowBounds.
// persistSnapshot 将当前追踪到的窗口坐标与最大化状态写入 Settings.SaveWindowBounds。
func (t *windowGeometryTracker) persistSnapshot(closing bool) {
	t.mu.Lock()
	if closing {
		t.closed = true
	}
	if t.saveTimer != nil {
		t.saveTimer.Stop()
		t.saveTimer = nil
	}
	snap := service.WindowBoundsDTO{
		HasPosition: t.hasPosition,
		X:           t.normalBounds.X,
		Y:           t.normalBounds.Y,
		Width:       t.normalBounds.Width,
		Height:      t.normalBounds.Height,
		Maximized:   t.maximized,
	}
	settings := t.settings
	t.mu.Unlock()

	if settings != nil {
		_ = service.SaveWindowBounds(settings, snap)
	}
}

// emitMaximizedState broadcasts the current native maximize state to the frontend over EventWindowState.
// emitMaximizedState 通过 EventWindowState 向前端实时同步主窗口的最大化状态。
func (t *windowGeometryTracker) emitMaximizedState(maximized bool) {
	if t.events != nil {
		t.events.Emit(service.EventWindowState, service.WindowStateDTO{Maximized: maximized})
	}
}

//endregion -----------------------------------------------------------------
// region Native Launch Entry -----------------------------------------------

// NativeSupported reports that this binary includes the native Windows Wails v3 desktop shell.
// NativeSupported 标识当前构建产物已编入 Windows 原生 Wails v3 桌面壳。
func NativeSupported() bool {
	return true
}

// Launch starts the pure-Go CGO_ENABLED=0 Windows Wails v3 frameless desktop window and registers all 6 services.
// Launch 启动纯 Go Windows Wails v3 无边框桌面主窗口，先检测已有单实例并聚焦唤醒，再获取数据锁并注册全部 6 个服务。
func Launch(ctx context.Context, cfg LaunchConfig) error {
	// P1-3: Check single-instance GUI mutex BEFORE NewApp acquires <DataRoot>/.lock so double-clicking .exe wakes the existing window cleanly without ErrDataRootLocked popups.
	rootForMutex := strings.TrimSpace(cfg.DataRoot)
	if rootForMutex == "" {
		if defRoot, err := core.DataLocalDefaultDir(); err == nil {
			rootForMutex = defRoot
		}
	}
	if rootForMutex != "" {
		guiInst, alreadyRunning, mErr := acquireGUISingleInstance(rootForMutex)
		if mErr == nil {
			if alreadyRunning {
				focusExistingMainWindow()
				return nil
			}
			defer guiInst.Release()
		}
	}

	distSub, err := fs.Sub(embeddedDistFS, "ui/dist")
	if err != nil {
		return fmt.Errorf("open embedded desktop/ui/dist: %w", err)
	}

	sink := &wailsEventSink{}
	winDel := &wailsWindowDelegate{}

	desktopApp, err := NewApp(Config{
		DataRoot:    cfg.DataRoot,
		AppVersion:  cfg.AppVersion,
		DistFS:      distSub,
		Events:      sink,
		Window:      winDel,
		OpenBrowser: winDel.OpenURL,
		HTTPConfig:  cfg.HTTPConfig,
	})
	if err != nil {
		showNativeFatalError("WittyWorkGo Startup Error", err.Error())
		return err
	}

	var geoTracker *windowGeometryTracker
	var mainWin *application.WebviewWindow
	var mainWinID atomic.Uint64
	wailsApp := application.New(application.Options{
		Name:        "WittyWorkGo",
		Description: "AI-Native ADE with Agent Avatar Framework",
		Icon:        embeddedAppIconPNG,
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: guiInstanceID(rootForMutex),
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				winDel.bringToFront()
			},
		},
		Services: []application.Service{
			application.NewService(desktopApp.Services.Window),
			application.NewService(desktopApp.Services.Settings),
			application.NewService(desktopApp.Services.Provider),
			application.NewService(desktopApp.Services.Session),
			application.NewService(desktopApp.Services.Workspace),
			application.NewService(desktopApp.AAF),
		},
		Assets: application.AssetOptions{
			Handler: desktopApp.AssetHandler(),
			Middleware: func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					winName := strings.TrimSpace(r.Header.Get("x-wails-window-name"))
					if winName != "" && winName != "main" {
						http.Error(w, "forbidden", http.StatusForbidden)
						return
					}
					if expectedID := mainWinID.Load(); expectedID > 0 {
						if winID := strings.TrimSpace(r.Header.Get("x-wails-window-id")); winID != "" && winID != strconv.FormatUint(expectedID, 10) {
							http.Error(w, "forbidden", http.StatusForbidden)
							return
						}
					}
					next.ServeHTTP(w, r)
				})
			},
		},
		OnShutdown: func() {
			if geoTracker != nil {
				geoTracker.flushSynchronously()
			}
			_ = desktopApp.Close()
		},
	})

	savedBounds := service.WindowBounds(desktopApp.Services.Settings)
	initialRect, useXY := resolveWindowRectOnScreens(savedBounds, wailsApp.Screen.GetAll())
	initPos := application.WindowCentered
	if useXY {
		initPos = application.WindowXY
	}
	savedBounds.HasPosition = useXY
	savedBounds.X = initialRect.X
	savedBounds.Y = initialRect.Y
	savedBounds.Width = initialRect.Width
	savedBounds.Height = initialRect.Height

	mainWin = wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                       "main",
		Title:                      "WittyWorkGo",
		Width:                      initialRect.Width,
		Height:                     initialRect.Height,
		X:                          initialRect.X,
		Y:                          initialRect.Y,
		InitialPosition:            initPos,
		StartState:                 application.WindowStateNormal,
		MinWidth:                   service.MinWindowWidth,
		MinHeight:                  service.MinWindowHeight,
		Frameless:                  true,
		URL:                        "/",
		BackgroundColour:           application.NewRGB(245, 246, 248),
		DevToolsEnabled:            cfg.Debug,
		DefaultContextMenuDisabled: true,
	})
	if mainWin != nil {
		mainWinID.Store(uint64(mainWin.ID()))
	}

	sink.attach(mainWin)
	winDel.attach(wailsApp, mainWin, sink, desktopApp.Router)
	geoTracker = newWindowGeometryTracker(wailsApp, mainWin, desktopApp.Services.Settings, sink, savedBounds)
	winDel.attachGeometry(geoTracker)

	mainWin.OnWindowEvent(events.Common.WindowShow, func(_ *application.WindowEvent) {
		winDel.applyWindowIcons()
		geoTracker.onFirstShow()
	})
	mainWin.OnWindowEvent(events.Common.WindowDidMove, func(_ *application.WindowEvent) {
		geoTracker.onGeometryChanged()
	})
	mainWin.OnWindowEvent(events.Common.WindowDidResize, func(_ *application.WindowEvent) {
		geoTracker.onGeometryChanged()
	})
	mainWin.OnWindowEvent(events.Common.WindowMaximise, func(_ *application.WindowEvent) {
		geoTracker.onGeometryChanged()
	})
	mainWin.OnWindowEvent(events.Common.WindowUnMaximise, func(_ *application.WindowEvent) {
		geoTracker.onGeometryChanged()
	})
	mainWin.OnWindowEvent(events.Common.WindowRestore, func(_ *application.WindowEvent) {
		geoTracker.onGeometryChanged()
	})
	mainWin.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) {
		mainWin.Flash(false)
	})
	var shutdownOnce sync.Once
	shutdownDone := make(chan struct{})
	beginAsyncShutdown := func() {
		shutdownOnce.Do(func() {
			go func() {
				defer close(shutdownDone)
				desktopApp.Services.Close()
				_ = aaf.Close(desktopApp.AAF)
			}()
		})
	}
	// RegisterHook executes strictly BEFORE Wails v3's internal WindowClosing listener destroys WebView2:
	// capture bounds in memory (<1ms), hide the window immediately so closing feels instant, and run disk/cleanup work synchronized with shutdown.
	mainWin.RegisterHook(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		geoTracker.captureLiveBounds()
		if mainWin != nil {
			mainWin.Hide()
		}
		geoTracker.flushAsync()
		winDel.closeEmbeddedBrowser()
		winDel.cleanupTaskbarAndIcons()
		beginAsyncShutdown()
	})

	go func() {
		desktopApp.AAF.Probe(ctx)
		aaf.StartHeartbeat(desktopApp.AAF, ctx, aaf.DefaultHeartbeatInterval)
	}()

	go func() {
		<-ctx.Done()
		wailsApp.Quit()
	}()

	defer func() {
		if r := recover(); r != nil {
			if desktopApp != nil && desktopApp.fileLog != nil {
				desktopApp.fileLog.RecordPanic(r, debug.Stack())
			}
			panic(r)
		}
	}()

	runErr := wailsApp.Run()
	beginAsyncShutdown()
	<-shutdownDone
	_ = desktopApp.Close()
	return runErr
}
