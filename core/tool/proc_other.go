//go:build !windows

/*
    WITTYCODE APPLICATION

	Cross-platform no-op subprocess console suppression stub for non-Windows Layer 1 media tools

    File    : core/tool/proc_other.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:30
	Note	: Keeps core/tool 100% cross-platform compilable on macOS and Linux.
*/

package tool

import "os/exec"

// HideConsoleWindow is a no-op on non-Windows platforms where child processes do not open separate console windows.
// HideConsoleWindow 在非 Windows 平台上为空实现（Unix 子进程不会弹出额外终端窗口）。
func HideConsoleWindow(_ *exec.Cmd) {}
