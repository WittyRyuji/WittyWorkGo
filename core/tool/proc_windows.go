//go:build windows

/*
    WITTYCODE APPLICATION

	Windows subprocess console suppression helper for optional Layer 1 media tools (e.g., ffmpeg)

    File    : core/tool/proc_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:30
	Note	: Pure-Go syscall.SysProcAttr flag (CGO_ENABLED=0); applies CREATE_NO_WINDOW and HideWindow.
*/

package tool

import (
	"os/exec"
	"syscall"
)

// createNoWindowFlag is the Win32 CREATE_NO_WINDOW process creation flag (0x08000000).
// createNoWindowFlag 是 Win32 进程创建标志 CREATE_NO_WINDOW（0x08000000），禁止子进程分配控制台窗口。
const createNoWindowFlag = 0x08000000

// HideConsoleWindow configures cmd so Windows never opens or flashes a visible CMD window for background helpers (ffmpeg, git).
// HideConsoleWindow 为后台子进程附加隐藏控制台与 CREATE_NO_WINDOW 标志，杜绝执行 ffmpeg 或 git 时闪烁黑框窗口。
func HideConsoleWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindowFlag
}
