//go:build !(windows && desktop)

/*
    WITTYCODE APPLICATION

	Headless stub for non-desktop builds keeping 6-platform CGO_ENABLED=0 CI green without Wails GUI or desktop/ui/dist

    File    : desktop/launch_stub.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 21:02
	Note	: Build with `CGO_ENABLED=0 go build -tags desktop` on Windows to enable the native Wails v3 shell.
*/

package desktop

import (
	"context"
	"errors"
)

// region Headless Stub -----------------------------------------------------

// ErrNativeDesktopDisabled indicates this binary was built without `-tags desktop` on Windows.
// ErrNativeDesktopDisabled 表示当前二进制未开启 Windows `-tags desktop` 原生桌面壳编译标签。
var ErrNativeDesktopDisabled = errors.New("native Wails v3 desktop shell requires building on Windows with -tags desktop")

// NativeSupported reports false when compiled without the Windows desktop build tag.
// NativeSupported 在未编入 Windows 桌面壳标签时返回 false。
func NativeSupported() bool {
	return false
}

// Launch returns ErrNativeDesktopDisabled on headless/non-Windows builds.
// Launch 在无头或非桌面标签构建下返回 ErrNativeDesktopDisabled。
func Launch(_ context.Context, _ LaunchConfig) error {
	return ErrNativeDesktopDisabled
}

//endregion -----------------------------------------------------------------
