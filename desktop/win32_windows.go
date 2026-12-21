//go:build windows && desktop

/*
    WITTYCODE APPLICATION

	Pure-Go Win32 syscall bindings, sibling clipping helper, 2x-supersampled taskbar badge PNG renderer, and fatal MessageBoxW fallback

    File    : desktop/win32_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Pure stdlib + syscall (CGO_ENABLED=0); strictly zero Wails v3 imports so Wails stays isolated in desktop/launch_windows.go.
*/

package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"syscall"
	"unsafe"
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
