//go:build windows

/*
    WITTYCODE APPLICATION

	Windows ACP CLI binary discovery and zero-orphan Job Object process guard

    File    : core/provider/acp/locate_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 16:10
	Note	: Locates agy, devin, and droid binaries on Windows and binds child processes to a KILL_ON_JOB_CLOSE Job Object.
*/

package acp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

// region Constants & Win32 Procs -------------------------------------------

// Win32 process creation and Job Object constants for hidden, leak-free child processes.
// 用于隐藏子进程窗口及绑定防孤儿 Job Object 的 Win32 常量。
const (
	winCreateNoWindow         = 0x08000000
	winProcessSetQuota        = 0x0100
	winProcessTerminate       = 0x0001
	winJobExtendedLimitClass  = 9
	winJobLimitKillOnJobClose = 0x00002000
)

// Lazy-loaded kernel32 and advapi32 procedures for Job Object and Registry PATH lookup (pure stdlib, zero CGO).
// 按需加载的 kernel32 与 advapi32 Win32 函数指针，用于防孤儿 Job Object 与读取注册表 PATH（纯 Go 零 CGO）。
var (
	acpKernel32              = syscall.NewLazyDLL("kernel32.dll")
	acpProcCreateJobObjectW  = acpKernel32.NewProc("CreateJobObjectW")
	acpProcSetJobInfo        = acpKernel32.NewProc("SetInformationJobObject")
	acpProcAssignToJobObject = acpKernel32.NewProc("AssignProcessToJobObject")
	acpProcExpandEnvW        = acpKernel32.NewProc("ExpandEnvironmentStringsW")
	acpAdvapi32              = syscall.NewLazyDLL("advapi32.dll")
	acpProcRegQueryValueExW  = acpAdvapi32.NewProc("RegQueryValueExW")
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// winBasicLimitInfo matches Windows JOBOBJECT_BASIC_LIMIT_INFORMATION layout.
// winBasicLimitInfo 对应 Windows JOBOBJECT_BASIC_LIMIT_INFORMATION 内存布局。
type winBasicLimitInfo struct {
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

// winIOCounters matches Windows IO_COUNTERS layout.
// winIOCounters 对应 Windows IO_COUNTERS 内存布局。
type winIOCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

// winExtendedLimitInfo matches Windows JOBOBJECT_EXTENDED_LIMIT_INFORMATION layout.
// winExtendedLimitInfo 对应 Windows JOBOBJECT_EXTENDED_LIMIT_INFORMATION 内存布局。
type winExtendedLimitInfo struct {
	BasicLimitInformation winBasicLimitInfo
	IoInfo                winIOCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// childGuard holds the Windows Job Object handle tied to one ACP subprocess tree.
// childGuard 保存绑定到单个 ACP 子进程树的 Windows Job Object 句柄。
type childGuard struct {
	job syscall.Handle
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// FindBinary locates the CLI executable for profile across explicit config, PATH, Registry PATH, and standard Windows install paths.
// FindBinary 按显式配置 -> 进程 PATH -> Windows 注册表 PATH -> 常见桌面端安装路径顺序查找 ACP CLI 可执行文件。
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

	baseNames := windowsExecBaseNames(bin)
	for _, dir := range registeredWindowsPathDirs() {
		for _, name := range baseNames {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}

	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	appData := strings.TrimSpace(os.Getenv("APPDATA"))
	homeDir, _ := os.UserHomeDir()
	if localAppData == "" && homeDir != "" {
		localAppData = filepath.Join(homeDir, "AppData", "Local")
	}
	if appData == "" && homeDir != "" {
		appData = filepath.Join(homeDir, "AppData", "Roaming")
	}

	for _, candidate := range windowsBinaryCandidates(bin, localAppData, appData, homeDir) {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("acp binary %q not found on PATH or standard install locations", bin)
}

// windowsExecBaseNames returns candidate executable filenames (e.g. .exe, .cmd) for a bare CLI name on Windows.
// windowsExecBaseNames 为 Windows 下的无扩展名 CLI 命令生成 .exe/.cmd 等可执行文件名列表。
func windowsExecBaseNames(bin string) []string {
	lower := strings.ToLower(bin)
	if strings.HasSuffix(lower, ".exe") || strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat") {
		return []string{bin}
	}
	return []string{bin + ".exe", bin + ".cmd", bin + ".bat"}
}

// windowsBinaryCandidates enumerates well-known Windows installation paths for agy, devin, and droid CLIs.
// windowsBinaryCandidates 列出 agy、devin、droid 在 Windows 下的常见默认安装候选路径。
func windowsBinaryCandidates(bin, localAppData, appData, homeDir string) []string {
	names := windowsExecBaseNames(bin)
	var list []string
	if homeDir != "" {
		for _, name := range names {
			list = append(list,
				filepath.Join(homeDir, ".local", "bin", name),
				filepath.Join(homeDir, "bin", name),
			)
		}
	}
	if appData != "" {
		for _, name := range names {
			list = append(list, filepath.Join(appData, "npm", name))
		}
	}

	switch strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(bin, ".exe"), ".cmd")) {
	case "devin":
		if localAppData != "" {
			list = append(list, filepath.Join(localAppData, "Programs", "devin", "resources", "app", "extensions", "windsurf", "devin", "bin", "devin.exe"))
		}
	case "droid":
		if localAppData != "" {
			// Real Factory desktop bundles place droid.exe under app-<ver>\resources\bin\droid.exe.
			resMatches, _ := filepath.Glob(filepath.Join(localAppData, "Factory", "app-*", "resources", "bin", "droid.exe"))
			sort.Strings(resMatches)
			for i := len(resMatches) - 1; i >= 0; i-- {
				list = append(list, resMatches[i])
			}
			flatMatches, _ := filepath.Glob(filepath.Join(localAppData, "Factory", "app-*", "droid.exe"))
			sort.Strings(flatMatches)
			for i := len(flatMatches) - 1; i >= 0; i-- {
				list = append(list, flatMatches[i])
			}
			list = append(list, filepath.Join(localAppData, "Programs", "Factory", "droid.exe"))
		}
	case "agy":
		if localAppData != "" {
			list = append(list,
				filepath.Join(localAppData, "agy", "bin", "agy.exe"),
				filepath.Join(localAppData, "agy", "bin", "agy.cmd"),
				filepath.Join(localAppData, "agy", "agy.exe"),
				filepath.Join(localAppData, "antigravity", "bin", "agy.exe"),
				filepath.Join(localAppData, "antigravity", "bin", "agy.cmd"),
				filepath.Join(localAppData, "Antigravity", "bin", "agy.exe"),
				filepath.Join(localAppData, "Antigravity", "bin", "agy.cmd"),
				filepath.Join(localAppData, "Programs", "Antigravity", "bin", "agy.exe"),
				filepath.Join(localAppData, "Programs", "Antigravity", "bin", "agy.cmd"),
				filepath.Join(localAppData, "Programs", "antigravity", "bin", "agy.exe"),
				filepath.Join(localAppData, "Programs", "antigravity", "bin", "agy.cmd"),
			)
		}
		if appData != "" {
			list = append(list,
				filepath.Join(appData, "Antigravity", "bin", "agy.exe"),
				filepath.Join(appData, "Antigravity", "bin", "agy.cmd"),
			)
		}
		if homeDir != "" {
			list = append(list,
				filepath.Join(homeDir, ".antigravity", "bin", "agy.exe"),
				filepath.Join(homeDir, ".antigravity", "bin", "agy.cmd"),
				filepath.Join(homeDir, ".gemini", "antigravity", "bin", "agy.exe"),
				filepath.Join(homeDir, ".gemini", "antigravity", "bin", "agy.cmd"),
			)
		}
		if progFiles := strings.TrimSpace(os.Getenv("ProgramFiles")); progFiles != "" {
			list = append(list,
				filepath.Join(progFiles, "Antigravity", "bin", "agy.exe"),
				filepath.Join(progFiles, "Antigravity", "bin", "agy.cmd"),
			)
		}
	}
	return list
}

// registeredWindowsPathDirs reads user and machine PATH entries from the Windows registry without mutating process env.
// registeredWindowsPathDirs 从 Windows 注册表读取用户级与系统级持久化 PATH 目录，无需重启终端即可发现新装 CLI。
func registeredWindowsPathDirs() []string {
	type regSource struct {
		hive syscall.Handle
		path string
	}
	sources := []regSource{
		{syscall.HKEY_CURRENT_USER, `Environment`},
		{syscall.HKEY_LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
	}
	seen := make(map[string]struct{})
	var dirs []string
	for _, src := range sources {
		raw, ok := acpRegReadString(src.hive, src.path, "Path")
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		expanded := acpExpandWindowsEnv(raw)
		for _, entry := range strings.Split(expanded, ";") {
			dir := strings.TrimSpace(strings.Trim(entry, `"`))
			if dir == "" || !filepath.IsAbs(dir) {
				continue
			}
			key := strings.ToLower(filepath.Clean(dir))
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// acpRegReadString reads a REG_SZ or REG_EXPAND_SZ value from Windows Registry using pure-Go Win32 syscalls.
// acpRegReadString 使用纯 Go Win32 系统调用读取注册表字符串键值。
func acpRegReadString(hive syscall.Handle, subKeyPath, valueName string) (string, bool) {
	subKey, err := syscall.UTF16PtrFromString(subKeyPath)
	if err != nil {
		return "", false
	}
	var hKey syscall.Handle
	if err := syscall.RegOpenKeyEx(hive, subKey, 0, syscall.KEY_READ, &hKey); err != nil {
		return "", false
	}
	defer func() { _ = syscall.RegCloseKey(hKey) }()

	namePtr, err := syscall.UTF16PtrFromString(valueName)
	if err != nil {
		return "", false
	}
	var typ uint32
	var size uint32
	r1, _, _ := acpProcRegQueryValueExW.Call(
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
	r1, _, _ = acpProcRegQueryValueExW.Call(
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

// acpExpandWindowsEnv expands %VAR% placeholders in Windows registry PATH entries.
// acpExpandWindowsEnv 展开 Windows 注册表 PATH 字符串中的 %VAR% 环境变量占位符。
func acpExpandWindowsEnv(raw string) string {
	src, err := syscall.UTF16PtrFromString(raw)
	if err != nil {
		return raw
	}
	needed, _, _ := acpProcExpandEnvW.Call(uintptr(unsafe.Pointer(src)), 0, 0)
	if needed == 0 {
		return raw
	}
	buf := make([]uint16, needed)
	written, _, _ := acpProcExpandEnvW.Call(uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(&buf[0])), needed)
	if written == 0 {
		return raw
	}
	return syscall.UTF16ToString(buf)
}

// buildACPCommand constructs an exec.Cmd handling Windows .cmd/.bat batch shims via cmd.exe /d /c.
// buildACPCommand 构造启动 ACP CLI 的 exec.Cmd，对 Windows 下的 .cmd/.bat 脚本自动通过 cmd.exe /d /c 拉起。
func buildACPCommand(binPath string, args []string) *exec.Cmd {
	lower := strings.ToLower(binPath)
	if strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat") {
		cmdArgs := make([]string, 0, len(args)+3)
		cmdArgs = append(cmdArgs, "/d", "/c", binPath)
		cmdArgs = append(cmdArgs, args...)
		return exec.Command("cmd.exe", cmdArgs...)
	}
	return exec.Command(binPath, args...)
}

// configureSubprocess hides console windows for spawned ACP CLI processes on Windows.
// configureSubprocess 为 Windows 下的 ACP 子进程配置 CREATE_NO_WINDOW 避免弹出黑框。
func configureSubprocess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winCreateNoWindow}
}

// attachChildGuard binds pid to a KILL_ON_JOB_CLOSE Job Object so child trees never leak on crash or cancel.
// attachChildGuard 将 ACP 子进程绑定到 KILL_ON_JOB_CLOSE Job Object，保证异常退出零残留。
func attachChildGuard(pid int) *childGuard {
	jobRaw, _, _ := acpProcCreateJobObjectW.Call(0, 0)
	if jobRaw == 0 {
		return nil
	}
	job := syscall.Handle(jobRaw)

	var info winExtendedLimitInfo
	info.BasicLimitInformation.LimitFlags = winJobLimitKillOnJobClose
	ok, _, _ := acpProcSetJobInfo.Call(
		uintptr(job),
		winJobExtendedLimitClass,
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if ok == 0 {
		_ = syscall.CloseHandle(job)
		return nil
	}

	proc, err := syscall.OpenProcess(winProcessSetQuota|winProcessTerminate, false, uint32(pid))
	if err != nil {
		_ = syscall.CloseHandle(job)
		return nil
	}
	defer func() { _ = syscall.CloseHandle(proc) }()

	assigned, _, _ := acpProcAssignToJobObject.Call(uintptr(job), uintptr(proc))
	if assigned == 0 {
		_ = syscall.CloseHandle(job)
		return nil
	}
	return &childGuard{job: job}
}

// terminateChildGuard closes the Job Object (terminating any remaining child tree) without calling cmd.Wait.
// terminateChildGuard 仅关闭 Job Object 或强杀子进程，不调用 cmd.Wait，避免与独立 Wait 协程发生并发数据竞争。
func terminateChildGuard(cmd *exec.Cmd, guard *childGuard) {
	if guard != nil && guard.job != 0 {
		_ = syscall.CloseHandle(guard.job)
		guard.job = 0
	} else if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// releaseChildGuard closes the Job Object (terminating any remaining child tree) and reaps cmd.
// releaseChildGuard 关闭 Job Object 清理整个子进程树并等待进程退出回收句柄。
func releaseChildGuard(cmd *exec.Cmd, guard *childGuard) {
	terminateChildGuard(cmd, guard)
	if cmd != nil {
		_ = cmd.Wait()
	}
}

//endregion -----------------------------------------------------------------
