//go:build !windows

/*
    WITTYCODE APPLICATION

	Cross-platform no-op subprocess console suppression stub for non-Windows targets

    File    : desktop/service/proc_other.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 23:05
	Note	: Keeps desktop/service 100% cross-platform compilable on macOS and Linux.
*/

package service

import "os/exec"

// hideConsoleWindow is a no-op on non-Windows platforms where background child processes do not allocate console windows.
// hideConsoleWindow 在非 Windows 平台上为空实现（Unix 子进程不会弹出额外终端窗口）。
func hideConsoleWindow(_ *exec.Cmd) {}
