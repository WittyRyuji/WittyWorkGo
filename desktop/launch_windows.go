//go:build windows && desktop

/*
    WITTYCODE APPLICATION

	Windows CGO_ENABLED=0 native Wails v3.1.0 WebView2 frameless window bootstrap and service wiring

    File    : desktop/launch_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 21:00
	Note	: Sole file in the entire repository permitted to import github.com/wailsapp/wails/v3 and embed desktop/ui/dist.
*/

package desktop

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"net/http"
	"os/exec"
	"path/filepath"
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

// region Win32 Native Resize & Docked Child Bindings -----------------------

// Win32 non-client hit-test and child-window docking constants used via pure-Go syscall (CGO_ENABLED=0).
// 用于原生无边框窗口拖拽缩放以及右侧栏嵌入式 WebView2 子窗口停靠的 Win32 常量集合。
const (
	wmNCLButtonDown = 0x00A1
	htLeft          = 10
	htRight         = 11
	htTop           = 12
	htTopLeft       = 13
	htTopRight      = 14
	htBottom        = 15
	htBottomLeft    = 16
	htBottomRight   = 17

	gwlStyle   int = -16
	gwlExStyle int = -20

	wsOverlappedWindow = 0x00CF0000
	wsPopup            = 0x80000000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsClipSiblings     = 0x04000000
	wsClipChildren     = 0x02000000

	wsExDlgModalFrame = 0x00000001
	wsExWindowEdge    = 0x00000100
	wsExClientEdge    = 0x00000200
	wsExAppWindow     = 0x00040000
	wsExLayered       = 0x00080000

	hwndTop         = uintptr(0)
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	gwChild    = 5
	gwHwndNext = 2

	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1
)

// win32Rect mirrors Win32 RECT for GetClientRect physical pixel calculations.
// win32Rect 对应 Win32 RECT 结构，用于获取主窗口客户区物理像素尺寸。
type win32Rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// user32DLL and its procedures invoke Win32 APIs purely via syscall (CGO_ENABLED=0).
// user32DLL 及其入口通过纯 Go syscall 延迟加载，实现零 CGO 的缩放拖拽与子窗口停靠。
var (
	user32DLL             = syscall.NewLazyDLL("user32.dll")
	procReleaseCapture    = user32DLL.NewProc("ReleaseCapture")
	procPostMessageW      = user32DLL.NewProc("PostMessageW")
	procSendMessageW      = user32DLL.NewProc("SendMessageW")
	procGetClientRect     = user32DLL.NewProc("GetClientRect")
	procSetParent         = user32DLL.NewProc("SetParent")
	procSetWindowPos      = user32DLL.NewProc("SetWindowPos")
	procGetWindow         = user32DLL.NewProc("GetWindow")
	procGetWindowLongPtrW = user32DLL.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW = user32DLL.NewProc("SetWindowLongPtrW")
	procGetWindowLongW    = user32DLL.NewProc("GetWindowLongW")
	procSetWindowLongW    = user32DLL.NewProc("SetWindowLongW")
	procIsWindow          = user32DLL.NewProc("IsWindow")
	procIsWindowVisible   = user32DLL.NewProc("IsWindowVisible")
)

// getWindowLongPtr reads a window style or extended style word across 64-bit and 32-bit Windows.
// getWindowLongPtr 读取窗口样式位（自动兼容 64 位与 32 位 user32 导出符号）。
func getWindowLongPtr(hwnd uintptr, index int) uintptr {
	if procGetWindowLongPtrW.Find() == nil {
		v, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(index))
		return v
	}
	v, _, _ := procGetWindowLongW.Call(hwnd, uintptr(index))
	return v
}

// setWindowLongPtr writes a window style or extended style word across 64-bit and 32-bit Windows.
// setWindowLongPtr 设置窗口样式位（自动兼容 64 位与 32 位 user32 导出符号）。
func setWindowLongPtr(hwnd uintptr, index int, value uintptr) uintptr {
	if procSetWindowLongPtrW.Find() == nil {
		v, _, _ := procSetWindowLongPtrW.Call(hwnd, uintptr(index), value)
		return v
	}
	v, _, _ := procSetWindowLongW.Call(hwnd, uintptr(index), value)
	return v
}

// ensureSiblingClipping enables WS_CLIPCHILDREN on the host and WS_CLIPSIBLINGS on its immediate children so docked WebView2 never flickers.
// ensureSiblingClipping 为宿主窗口开启 WS_CLIPCHILDREN 并为直接子窗口开启 WS_CLIPSIBLINGS，防止主 WebView2 覆盖内嵌子浏览器导致闪烁。
func ensureSiblingClipping(hostHWND uintptr) {
	if hostHWND == 0 {
		return
	}
	hostStyle := getWindowLongPtr(hostHWND, gwlStyle)
	if hostStyle&wsClipChildren == 0 {
		setWindowLongPtr(hostHWND, gwlStyle, hostStyle|wsClipChildren)
	}
	child, _, _ := procGetWindow.Call(hostHWND, gwChild)
	for child != 0 {
		st := getWindowLongPtr(child, gwlStyle)
		if st&wsClipSiblings == 0 {
			setWindowLongPtr(child, gwlStyle, st|wsClipSiblings)
		}
		child, _, _ = procGetWindow.Call(child, gwHwndNext)
	}
}

// resizeEdgeHitTest maps normalized frontend edge names onto Win32 HT* hit-test codes.
// resizeEdgeHitTest 将前端传入的边缘与角落标识映射为 Win32 HT* 缩放方向常量。
var resizeEdgeHitTest = map[string]uintptr{
	"w":  htLeft,
	"e":  htRight,
	"n":  htTop,
	"nw": htTopLeft,
	"ne": htTopRight,
	"s":  htBottom,
	"sw": htBottomLeft,
	"se": htBottomRight,
}

//endregion -----------------------------------------------------------------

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
// region Taskbar Badge PNG Renderer ----------------------------------------

// badgeGlyphs defines a crisp 5x7 bitmap font for rendering anti-aliased taskbar overlay numbers (0-9 and +) without external font dependencies.
// badgeGlyphs 定义零依赖的 5x7 清晰位图字形表，用于 2 倍超采样绘制任务栏红点通知数字（0-9 与 +）。
var badgeGlyphs = map[rune][7]uint8{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x0E, 0x11, 0x01, 0x06, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x0E, 0x10, 0x1E, 0x11, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'+': {0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00},
}

// renderTaskbarBadgePNG renders a 2x-supersampled (64x64 -> 32x32) crisp red circular notification badge PNG with bold white digits.
// renderTaskbarBadgePNG 以 64x64 超采样下采样至 32x32 绘制带细白描边的红底白字圆形任务栏角标 PNG。
func renderTaskbarBadgePNG(count int) ([]byte, error) {
	label := strconv.Itoa(count)
	if count > 99 {
		label = "99+"
	}

	const ss = 64
	const outSize = 32
	hi := image.NewNRGBA(image.Rect(0, 0, ss, ss))

	cx, cy := float64(ss-1)/2.0, float64(ss-1)/2.0
	const outerR = 30.8
	const innerR = 27.6

	for y := 0; y < ss; y++ {
		for x := 0; x < ss; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			if dist > outerR+1.0 {
				continue
			}

			// Subtle vertical shading on vibrant crimson circle (#EF4444 -> #D91E36).
			t := float64(y) / float64(ss-1)
			redR := uint8(239.0 - 22.0*t)
			redG := uint8(56.0 - 26.0*t)
			redB := uint8(66.0 - 12.0*t)

			if dist <= innerR-0.6 {
				hi.SetNRGBA(x, y, color.NRGBA{R: redR, G: redG, B: redB, A: 255})
			} else if dist <= innerR+0.6 {
				// Smooth blend between crimson fill and crisp white halo rim.
				mix := (dist - (innerR - 0.6)) / 1.2
				hi.SetNRGBA(x, y, color.NRGBA{
					R: uint8(float64(redR)*(1-mix) + 255.0*mix),
					G: uint8(float64(redG)*(1-mix) + 255.0*mix),
					B: uint8(float64(redB)*(1-mix) + 255.0*mix),
					A: 255,
				})
			} else if dist <= outerR-0.6 {
				hi.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 238})
			} else {
				alpha := math.Max(0, math.Min(1, (outerR+0.8-dist)/1.4))
				hi.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: uint8(alpha * 238.0)})
			}
		}
	}

	// Select glyph scale cleanly for 1-digit, 2-digit, and 99+ badges.
	runes := []rune(label)
	scale := 5
	gap := 3
	if len(runes) == 2 {
		scale = 4
		gap = 3
	} else if len(runes) >= 3 {
		scale = 3
		gap = 2
	}
	glyphW := 5 * scale
	glyphH := 7 * scale
	totalW := len(runes)*glyphW + (len(runes)-1)*gap
	startX := (ss - totalW) / 2
	startY := (ss - glyphH) / 2

	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	for idx, ch := range runes {
		bits, ok := badgeGlyphs[ch]
		if !ok {
			continue
		}
		gx0 := startX + idx*(glyphW+gap)
		for row := 0; row < 7; row++ {
			mask := bits[row]
			for col := 0; col < 5; col++ {
				if (mask & (1 << (4 - col))) == 0 {
					continue
				}
				px0 := gx0 + col*scale
				py0 := startY + row*scale
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						hi.SetNRGBA(px0+dx, py0+dy, white)
					}
				}
			}
		}
	}

	// 2x2 box-filter downsample from 64x64 -> 32x32 for smooth anti-aliased edges.
	out := image.NewNRGBA(image.Rect(0, 0, outSize, outSize))
	for y := 0; y < outSize; y++ {
		for x := 0; x < outSize; x++ {
			var rSum, gSum, bSum, aSum uint32
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					c := hi.NRGBAAt(x*2+sx, y*2+sy)
					a := uint32(c.A)
					rSum += uint32(c.R) * a
					gSum += uint32(c.G) * a
					bSum += uint32(c.B) * a
					aSum += a
				}
			}
			if aSum == 0 {
				continue
			}
			out.SetNRGBA(x, y, color.NRGBA{
				R: uint8(rSum / aSum),
				G: uint8(gSum / aSum),
				B: uint8(bSum / aSum),
				A: uint8(aSum / 4),
			})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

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
	w.DispatchWailsEvent(&application.CustomEvent{
		Name: name,
		Data: payload,
	})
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

	embedMu        sync.Mutex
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

// Close closes the docked embedded browser (if active) and the main window to initiate clean Wails shutdown.
// Close 先释放停靠的内置子浏览器再关闭主窗口，触发 Wails 优雅退出。
func (d *wailsWindowDelegate) Close() {
	d.closeEmbeddedBrowser()
	d.mu.RLock()
	w := d.win
	d.mu.RUnlock()
	if w != nil {
		w.Close()
	}
}

// closeEmbeddedBrowser closes and clears all docked child WebView2 browser tabs so Wails exits cleanly with no lingering child windows.
// closeEmbeddedBrowser 关闭并清理全部停靠在右侧栏中的子 WebView2 浏览器标签，确保应用退出时无残留进程。
func (d *wailsWindowDelegate) closeEmbeddedBrowser() {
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

// hideAllEmbeddedLocked hides every currently visible child WebView2 tab while holding d.embedMu.
// hideAllEmbeddedLocked 在持锁状态下隐藏全部当前可见的内置浏览器子窗口。
func (d *wailsWindowDelegate) hideAllEmbeddedLocked(exceptTabID string) {
	for id, tab := range d.embeddedTabs {
		if id == exceptTabID {
			continue
		}
		if tab.win != nil && tab.visible {
			tab.win.Hide()
			tab.visible = false
		}
	}
	if exceptTabID == "" {
		d.activeEmbedTab = ""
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

// RevealPath opens an already-allowlisted directory in Windows Explorer.
// RevealPath 使用系统资源管理器打开已经白名单校验的目录路径。
func (d *wailsWindowDelegate) RevealPath(absPath string) error {
	clean := filepath.Clean(absPath)
	cmd := exec.Command("explorer.exe", clean)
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
// SyncEmbeddedBrowser 按 tabId 懒创建并管理多标签停靠式子 WebView2 浏览器，切换标签零重载并实时汇报页面导航进度。
func (d *wailsWindowDelegate) SyncEmbeddedBrowser(req service.EmbeddedBrowserSyncReq) error {
	d.embedMu.Lock()
	defer d.embedMu.Unlock()

	if !req.Visible {
		d.hideAllEmbeddedLocked("")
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
		d.hideAllEmbeddedLocked("")
		return nil
	}
	if physX+physW > clientW {
		physW = clientW - physX
	}
	if physY+physH > clientH {
		physH = clientH - physY
	}
	if physW < 16 || physH < 16 {
		d.hideAllEmbeddedLocked("")
		return nil
	}

	targetRect := win32Rect{
		Left:   int32(physX),
		Top:    int32(physY),
		Right:  int32(physX + physW),
		Bottom: int32(physY + physH),
	}

	if d.embeddedTabs == nil {
		d.embeddedTabs = make(map[string]*embeddedBrowserTab)
	}
	// Hide all other browser tabs before showing or creating the active tab.
	d.hideAllEmbeddedLocked(tabID)
	d.activeEmbedTab = tabID

	tab := d.embeddedTabs[tabID]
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
		d.embeddedTabs[tabID] = tab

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

	child := tab.win
	if req.URL != "" && req.URL != tab.url {
		d.emitBrowserEvent(service.BrowserEventDTO{
			TabID:    tabID,
			URL:      req.URL,
			Loading:  true,
			Progress: 20,
		})
		child.SetURL(req.URL)
		tab.url = req.URL
	}

	if targetRect != tab.rect || !tab.visible {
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
		tab.rect = targetRect
	}

	if !tab.visible {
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
		tab.visible = true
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
	application.InvokeAsync(func() {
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
	closed       bool
	saveTimer    *time.Timer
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
		if wantMax && !t.win.IsMaximised() {
			t.win.Maximise()
		}
		t.mu.Lock()
		if !t.win.IsMaximised() && !t.win.IsMinimised() {
			b := t.win.Bounds()
			if b.Width >= service.MinWindowWidth && b.Height >= service.MinWindowHeight {
				t.normalBounds = b
				t.hasPosition = true
			}
		}
		t.maximized = t.win.IsMaximised()
		maxNow := t.maximized
		t.armed = true
		t.mu.Unlock()

		t.emitMaximizedState(maxNow)
	})
}

// onGeometryChanged samples live bounds after move/resize/maximize transitions and schedules a debounced save.
// onGeometryChanged 在窗口移动、缩放或最大化切换后采样最新坐标并触发 350ms 防抖落盘。
func (t *windowGeometryTracker) onGeometryChanged() {
	if t.win == nil {
		return
	}
	t.mu.Lock()
	if !t.armed || t.closed {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()

	minimised := t.win.IsMinimised()
	if minimised {
		return
	}
	maximized := t.win.IsMaximised()
	var sampled application.Rect
	if !maximized {
		sampled = t.win.Bounds()
	}

	t.mu.Lock()
	if t.closed {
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

// flushSynchronously captures final live bounds (if window is still alive) and persists them immediately during close/shutdown.
// flushSynchronously 在窗口关闭前同步采样有效几何状态并落盘；窗口已销毁后（OnShutdown 重入时）不再访问 HWND 避免写入零值。
func (t *windowGeometryTracker) flushSynchronously() {
	t.mu.Lock()
	alreadyClosed := t.closed
	t.mu.Unlock()
	if alreadyClosed {
		return
	}
	if t.win != nil {
		minimised := t.win.IsMinimised()
		if !minimised {
			maximized := t.win.IsMaximised()
			var sampled application.Rect
			if !maximized {
				sampled = t.win.Bounds()
			}
			t.mu.Lock()
			t.maximized = maximized
			if !maximized && sampled.Width >= service.MinWindowWidth && sampled.Height >= service.MinWindowHeight {
				t.normalBounds = sampled
				t.hasPosition = true
			}
			t.mu.Unlock()
		}
	}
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
				if mainWin != nil {
					mainWin.UnMinimise()
					mainWin.Show()
					mainWin.Focus()
				}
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
	mainWin.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		geoTracker.flushSynchronously()
		winDel.closeEmbeddedBrowser()
		winDel.cleanupTaskbarAndIcons()
	})

	go func() {
		desktopApp.AAF.Probe(ctx)
		aaf.StartHeartbeat(desktopApp.AAF, ctx, aaf.DefaultHeartbeatInterval)
	}()

	go func() {
		<-ctx.Done()
		wailsApp.Quit()
	}()

	runErr := wailsApp.Run()
	_ = desktopApp.Close()
	return runErr
}

// showNativeFatalError displays a Win32 MessageBoxW when fatal startup errors occur under -H=windowsgui (no console attached).
// showNativeFatalError 在 -H=windowsgui 无控制台模式下遇到致命启动失败（如锁冲突/配置损坏）时弹出原生 Windows 错误提示框。
func showNativeFatalError(title, message string) {
	u32 := syscall.NewLazyDLL("user32.dll")
	msgBox := u32.NewProc("MessageBoxW")
	tPtr, err1 := syscall.UTF16PtrFromString(title)
	mPtr, err2 := syscall.UTF16PtrFromString(message)
	if err1 != nil || err2 != nil {
		return
	}
	const mbOKError = 0x00000010
	_, _, _ = msgBox.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbOKError)
}

//endregion -----------------------------------------------------------------
