//go:build windows

/*
    WITTYCODE APPLICATION

	Windows platform helpers for temporary Python sidecar isolation

    File    : temp/platform_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 11:32
	Note	: Compile-time Windows isolation (Job Object, CREATE_NO_WINDOW, path conventions).
*/

package temp

import (
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// region Constants & Win32 Procs -------------------------------------------

const (
	createNoWindow                   = 0x08000000
	processSetQuota                  = 0x0100
	processTerminate                 = 0x0001
	jobObjectExtendedLimitInfoClass  = 9
	jobObjectLimitKillOnJobCloseFlag = 0x00002000
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW     = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObj = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJob   = kernel32.NewProc("AssignProcessToJobObject")
	procOpenProcess          = kernel32.NewProc("OpenProcess")
	advapi32                 = syscall.NewLazyDLL("advapi32.dll")
	procRegQueryValueExW     = advapi32.NewProc("RegQueryValueExW")
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// processGuard binds a child process tree to a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so closing the handle or exiting Go terminates
// all descendant processes cleanly.
type processGuard struct {
	job syscall.Handle
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Close releases the Job Object handle and terminates any remaining child processes in the job.
func (g *processGuard) Close() error {
	if g == nil || g.job == 0 {
		return nil
	}
	handle := g.job
	g.job = 0
	return syscall.CloseHandle(handle)
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// electronBinaryName returns the Windows Electron executable filename.
func electronBinaryName() string {
	return "electron.exe"
}

// venvPythonPath returns the conventional virtualenv Python path inside a Windows checkout.
func venvPythonPath(legacyRoot string) string {
	return filepath.Join(legacyRoot, ".venv", "Scripts", "python.exe")
}

// normalizePythonPath rewrites GUI-only pythonw.exe to console python.exe because
// the stdio frame bridge requires redirected binary stdin/stdout pipes.
func normalizePythonPath(p string) string {
	if strings.EqualFold(filepath.Base(p), "pythonw.exe") {
		return filepath.Join(filepath.Dir(p), "python.exe")
	}
	return p
}

// envKeyEqual compares environment variable names case-insensitively on Windows.
func envKeyEqual(a, b string) bool {
	return strings.EqualFold(a, b)
}

// configureHiddenProcess prevents Windows from flashing a console window for the sidecar.
func configureHiddenProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

// attachProcessGuard creates a Job Object and assigns the started child PID to it.
// If the child already exited before assignment or the host environment disallows nested Job Objects
// (for example certain Windows CI runners), it degrades cleanly to a nil guard and lets Process.Kill handle teardown.
func attachProcessGuard(pid int) (*processGuard, error) {
	rawJob, _, _ := procCreateJobObjectW.Call(0, 0)
	if rawJob == 0 {
		return nil, nil
	}
	jobHandle := syscall.Handle(rawJob)

	var info jobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobCloseFlag

	ok, _, _ := procSetInformationJobObj.Call(
		uintptr(jobHandle),
		uintptr(jobObjectExtendedLimitInfoClass),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if ok == 0 {
		_ = syscall.CloseHandle(jobHandle)
		return nil, nil
	}

	rawProc, _, _ := procOpenProcess.Call(
		uintptr(processSetQuota|processTerminate),
		0,
		uintptr(pid),
	)
	if rawProc == 0 {
		_ = syscall.CloseHandle(jobHandle)
		return nil, nil
	}
	procHandle := syscall.Handle(rawProc)
	defer func() { _ = syscall.CloseHandle(procHandle) }()

	ok, _, _ = procAssignProcessToJob.Call(uintptr(jobHandle), uintptr(procHandle))
	if ok == 0 {
		_ = syscall.CloseHandle(jobHandle)
		return nil, nil
	}

	return &processGuard{job: jobHandle}, nil
}

// SystemProxyFunc resolves proxy URLs from environment variables first, then falls back
// to Windows Internet Settings registry ProxyServer when ProxyEnable is active.
// SystemProxyFunc 优先读取 HTTP_PROXY/HTTPS_PROXY 环境变量，未设置时自动回退读取 Windows 系统代理配置。
func SystemProxyFunc() func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
			return u, err
		}
		if req != nil && req.URL != nil && isLoopbackHost(req.URL.Hostname()) {
			return nil, nil
		}
		rawProxy := readWindowsSystemProxy()
		if rawProxy == "" {
			return nil, nil
		}
		return parseWindowsProxyServer(rawProxy, req.URL.Scheme)
	}
}

// readWindowsSystemProxy reads ProxyServer from HKCU Internet Settings when ProxyEnable != 0.
// readWindowsSystemProxy 在 Windows 系统代理开关启用时读取注册表中的 ProxyServer 地址。
func readWindowsSystemProxy() string {
	subKey, err := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	if err != nil {
		return ""
	}
	var hKey syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, subKey, 0, syscall.KEY_READ, &hKey); err != nil {
		return ""
	}
	defer func() { _ = syscall.RegCloseKey(hKey) }()

	enabled, ok := regReadDWORD(hKey, "ProxyEnable")
	if !ok || enabled == 0 {
		return ""
	}
	server, ok := regReadString(hKey, "ProxyServer")
	if !ok {
		return ""
	}
	return strings.TrimSpace(server)
}

// regReadDWORD queries a 32-bit REG_DWORD value from an open Windows registry key.
// regReadDWORD 从已打开的 Windows 注册表句柄中读取 32 位 REG_DWORD 键值。
func regReadDWORD(hKey syscall.Handle, name string) (uint32, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var typ uint32
	var val uint32
	var size uint32 = 4
	r1, _, _ := procRegQueryValueExW.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&val)),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 || typ != syscall.REG_DWORD {
		return 0, false
	}
	return val, true
}

// regReadString queries a UTF-16 REG_SZ or REG_EXPAND_SZ string value from an open registry key.
// regReadString 从已打开的 Windows 注册表句柄中读取 UTF-16 字符串键值。
func regReadString(hKey syscall.Handle, name string) (string, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var typ uint32
	var size uint32
	r1, _, _ := procRegQueryValueExW.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 || size == 0 || (typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ) {
		return "", false
	}
	buf := make([]uint16, (size+1)/2)
	r1, _, _ = procRegQueryValueExW.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

// parseWindowsProxyServer parses either "host:port" or "http=h:p;https=h:p" Windows ProxyServer strings.
// parseWindowsProxyServer 解析 Windows 注册表中的单地址或分协议 ProxyServer 字符串。
func parseWindowsProxyServer(raw, scheme string) (*url.URL, error) {
	chosen := strings.TrimSpace(raw)
	if strings.Contains(chosen, "=") {
		want := strings.ToLower(strings.TrimSpace(scheme))
		if want == "" {
			want = "https"
		}
		var fallback string
		chosen = ""
		for _, part := range strings.Split(raw, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok || strings.TrimSpace(v) == "" {
				continue
			}
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == want {
				chosen = strings.TrimSpace(v)
				break
			}
			if fallback == "" && (lk == "http" || lk == "https") {
				fallback = strings.TrimSpace(v)
			}
		}
		if chosen == "" {
			chosen = fallback
		}
	}
	if chosen == "" {
		return nil, nil
	}
	if !strings.Contains(chosen, "://") {
		chosen = "http://" + chosen
	}
	return url.Parse(chosen)
}

// isLoopbackHost reports whether host refers to localhost or 127.0.0.1 / ::1.
// isLoopbackHost 判断目标主机名是否为本机回环地址（回环通信绝不走系统代理）。
func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

//endregion -----------------------------------------------------------------
