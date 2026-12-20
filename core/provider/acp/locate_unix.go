//go:build !windows

/*
    WITTYCODE APPLICATION

	Unix ACP CLI binary discovery and process-group teardown guard

    File    : core/provider/acp/locate_unix.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 16:12
	Note	: Locates agy, devin, and droid on macOS/Linux and isolates children in their own process group.
*/

package acp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// region Structs -----------------------------------------------------------

// childGuard records the child process group ID for clean group teardown on Unix.
// childGuard 记录 Unix 子进程组 PGID，用于关闭时一次性清理整棵进程树。
type childGuard struct {
	pgid int
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// FindBinary locates the CLI executable for profile across explicit config, PATH, and standard Unix bin folders.
// FindBinary 按显式配置 -> PATH -> 常见 Unix bin 目录顺序查找 ACP CLI 可执行文件。
func FindBinary(profile Profile) (string, error) {
	if explicit := strings.TrimSpace(strings.Trim(profile.ExplicitPath, `"`)); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && !info.IsDir() {
			return explicit, nil
		}
		return "", fmt.Errorf("explicit acp binary %q not found", explicit)
	}

	bin := strings.TrimSpace(profile.Binary)
	if bin == "" {
		return "", fmt.Errorf("acp profile %q has empty binary name", profile.ID)
	}
	if found, err := exec.LookPath(bin); err == nil {
		return found, nil
	}

	homeDir, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join("/usr/local/bin", bin),
		filepath.Join("/opt/homebrew/bin", bin),
	}
	if homeDir != "" {
		candidates = append([]string{
			filepath.Join(homeDir, ".local", "bin", bin),
			filepath.Join(homeDir, "bin", bin),
		}, candidates...)
	}

	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("acp binary %q not found on PATH or standard install locations", bin)
}

// buildACPCommand constructs an exec.Cmd for executing the discovered ACP CLI binary on Unix.
// buildACPCommand 在 Unix 平台构造执行目标 ACP CLI 的 exec.Cmd。
func buildACPCommand(binPath string, args []string) *exec.Cmd {
	return exec.Command(binPath, args...)
}

// configureSubprocess places the ACP child process into its own Unix process group.
// configureSubprocess 将 Unix 下的 ACP 子进程放入独立进程组以便统一回收。
func configureSubprocess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// attachChildGuard captures pid as the process group leader ID on Unix.
// attachChildGuard 记录子进程组长 PID 供结束时清理整组进程。
func attachChildGuard(pid int) *childGuard {
	return &childGuard{pgid: pid}
}

// terminateChildGuard terminates the ACP process group without calling cmd.Wait.
// terminateChildGuard 仅终止整个 ACP 子进程组而不调用 cmd.Wait，避免与后台 Wait 协程发生并发竞争。
func terminateChildGuard(cmd *exec.Cmd, guard *childGuard) {
	if guard != nil && guard.pgid > 0 {
		_ = syscall.Kill(-guard.pgid, syscall.SIGKILL)
		guard.pgid = 0
	} else if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// releaseChildGuard terminates the ACP process group and reaps cmd.
// releaseChildGuard 终止整个 ACP 子进程组并回收进程状态。
func releaseChildGuard(cmd *exec.Cmd, guard *childGuard) {
	terminateChildGuard(cmd, guard)
	if cmd != nil {
		_ = cmd.Wait()
	}
}

//endregion -----------------------------------------------------------------
