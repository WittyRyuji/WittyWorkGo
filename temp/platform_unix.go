//go:build darwin || linux

/*
    WITTYCODE APPLICATION

	Unix (macOS / Linux) platform helpers for temporary Python sidecar isolation

    File    : temp/platform_unix.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 11:32
	Note	: Compile-time Unix isolation (process groups and path conventions).
*/

package temp

import (
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"syscall"
)

// region Structs -----------------------------------------------------------

// processGuard tracks the process group ID of a started child so Close can terminate
// the entire descendant group on shutdown.
type processGuard struct {
	pgid int
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Close sends SIGKILL to the child process group if it is still registered.
func (g *processGuard) Close() error {
	if g == nil || g.pgid <= 0 {
		return nil
	}
	pgid := g.pgid
	g.pgid = 0
	return syscall.Kill(-pgid, syscall.SIGKILL)
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// electronBinaryName returns the Unix Electron executable filename.
func electronBinaryName() string {
	return "electron"
}

// venvPythonPath returns the conventional virtualenv Python path inside a Unix checkout.
func venvPythonPath(legacyRoot string) string {
	return filepath.Join(legacyRoot, ".venv", "bin", "python")
}

// normalizePythonPath returns the interpreter path unchanged on Unix.
func normalizePythonPath(p string) string {
	return p
}

// envKeyEqual compares environment variable names case-sensitively on Unix.
func envKeyEqual(a, b string) bool {
	return a == b
}

// configureHiddenProcess places the child into its own process group so Close can signal the tree.
func configureHiddenProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// attachProcessGuard records the child PID as its process group leader.
func attachProcessGuard(pid int) (*processGuard, error) {
	return &processGuard{pgid: pid}, nil
}

// SystemProxyFunc returns standard environment-based HTTP proxy resolution on Unix systems.
// SystemProxyFunc 在 Unix 平台返回基于标准环境变量的代理解析函数。
func SystemProxyFunc() func(*http.Request) (*url.URL, error) {
	return http.ProxyFromEnvironment
}

//endregion -----------------------------------------------------------------
