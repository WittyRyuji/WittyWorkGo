//go:build windows

/*
    WITTYCODE APPLICATION

	Windows pure-Go (CGO_ENABLED=0) exclusive OS file lock guarding <DataRoot>/.lock against multi-instance corruption

    File    : desktop/lock_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/17 - 19:45
	Note	: Uses kernel32 LockFileEx/UnlockFileEx with LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY.
*/

package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// region Win32 File Lock Bindings ------------------------------------------

var (
	// kernel32LockDLL provides pure-Go syscall access to LockFileEx, UnlockFileEx, and CreateMutexW.
	// kernel32LockDLL 提供纯 Go 调用 Win32 LockFileEx、UnlockFileEx 与 CreateMutexW 的句柄。
	kernel32LockDLL = syscall.NewLazyDLL("kernel32.dll")
	// procLockFileEx acquires a non-blocking exclusive byte-range lock on an open file handle.
	// procLockFileEx 在已打开文件句柄上执行非阻塞独占字节区间加锁。
	procLockFileEx = kernel32LockDLL.NewProc("LockFileEx")
	// procUnlockFileEx releases a previously acquired byte-range lock.
	// procUnlockFileEx 释放已持有的文件字节区间独占锁。
	procUnlockFileEx = kernel32LockDLL.NewProc("UnlockFileEx")
	// procCreateMutexW creates or opens a named Windows mutex for single-instance GUI detection.
	// procCreateMutexW 创建或打开命名 Windows 互斥量，在抢占 .lock 前识别已有 GUI 实例。
	procCreateMutexW = kernel32LockDLL.NewProc("CreateMutexW")
	// user32FocusDLL resolves Win32 window focus procedures to wake an already-running GUI window.
	// user32FocusDLL 加载用于唤醒并置顶已有 WittyWorkGo 主窗口的 user32 系统调用。
	user32FocusDLL = syscall.NewLazyDLL("user32.dll")
	// procFindWindowW locates a top-level window by class or window title.
	// procFindWindowW 按窗口标题查找已运行的顶层主窗口句柄。
	procFindWindowW = user32FocusDLL.NewProc("FindWindowW")
	// procIsIconic reports whether a Win32 window is currently minimized.
	// procIsIconic 判断已有窗口当前是否处于最小化状态。
	procIsIconic = user32FocusDLL.NewProc("IsIconic")
	// procShowWindow restores or shows an existing Win32 window.
	// procShowWindow 还原或显示已有主窗口。
	procShowWindow = user32FocusDLL.NewProc("ShowWindow")
	// procSetForegroundWindow brings an existing top-level Win32 window to the foreground.
	// procSetForegroundWindow 将已运行的 WittyWorkGo 主窗口置于前台获得焦点。
	procSetForegroundWindow = user32FocusDLL.NewProc("SetForegroundWindow")
)

const (
	// lockfileFailImmediately makes LockFileEx return immediately if another process holds the lock.
	// lockfileFailImmediately 指示 LockFileEx 在锁被其他进程持有时立即失败返回，不阻塞启动。
	lockfileFailImmediately = 0x00000001
	// lockfileExclusiveLock requests an exclusive write lock on the file region.
	// lockfileExclusiveLock 请求对锁定文件区域加独占锁。
	lockfileExclusiveLock = 0x00000002
	// errAlreadyExists is Win32 ERROR_ALREADY_EXISTS returned when a named mutex already exists.
	// errAlreadyExists 是 Win32 ERROR_ALREADY_EXISTS 错误码，标识同名桌面互斥量已被已有实例持有。
	errAlreadyExists = syscall.Errno(183)
	// swRestore restores a minimized Win32 window to its previous size and position.
	// swRestore 对应 Win32 SW_RESTORE，用于还原最小化的主窗口。
	swRestore = 9
	// swShow activates and displays a Win32 window in its current size and position.
	// swShow 对应 Win32 SW_SHOW，用于激活并显示已有主窗口。
	swShow = 5
)

// dataRootLock holds an open OS file handle with an active exclusive lock on <DataRoot>/.lock.
// dataRootLock 持有 <DataRoot>/.lock 上的活跃操作系统独占文件锁。
type dataRootLock struct {
	file *os.File
	path string
}

// acquireDataRootLock opens <dataRoot>/.lock and acquires an immediate exclusive OS lock.
// acquireDataRootLock 打开 <dataRoot>/.lock 并尝试立即获取操作系统级独占锁，阻止双实例并发损坏本地库。
func acquireDataRootLock(dataRoot string) (*dataRootLock, error) {
	if err := os.MkdirAll(dataRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create data root for lock: %w", err)
	}
	lockPath := filepath.Join(dataRoot, ".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open data lock: %w", err)
	}

	var ov syscall.Overlapped
	r1, _, callErr := procLockFileEx.Call(
		f.Fd(),
		uintptr(lockfileExclusiveLock|lockfileFailImmediately),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ov)),
	)
	if r1 == 0 {
		_ = f.Close()
		return nil, fmt.Errorf("%w (%s): %v", ErrDataRootLocked, lockPath, callErr)
	}
	return &dataRootLock{file: f, path: lockPath}, nil
}

// Release unlocks and closes the underlying <DataRoot>/.lock handle cleanly.
// Release 解锁并关闭底层 <DataRoot>/.lock 文件句柄。
func (l *dataRootLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	var ov syscall.Overlapped
	_, _, _ = procUnlockFileEx.Call(
		l.file.Fd(),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ov)),
	)
	err := l.file.Close()
	l.file = nil
	return err
}

// guiSingleInstance holds a Windows named mutex handle preventing duplicate GUI launches on the same DataRoot.
// guiSingleInstance 持有按 DataRoot 隔离的 Windows 命名互斥量句柄，用于在抢占 .lock 之前检测并聚焦已有 GUI 实例。
type guiSingleInstance struct {
	handle syscall.Handle
	name   string
}

// normalizeDataRootKey resolves dataRoot to a canonical lowercased absolute path so relative and absolute --data-dir spellings share one mutex.
// normalizeDataRootKey 将 dataRoot 规范化为小写绝对路径，避免相对路径与绝对路径算出不同单实例互斥量。
func normalizeDataRootKey(dataRoot string) string {
	trimmed := strings.TrimSpace(dataRoot)
	if trimmed == "" {
		return ""
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		trimmed = abs
	}
	return strings.ToLower(filepath.Clean(trimmed))
}

// guiInstanceID derives a deterministic per-DataRoot Wails SingleInstance UniqueID so separate --data-dir instances coexist cleanly.
// guiInstanceID 根据规范化 DataRoot 派生确定性的单实例标识，使相同目录双开静默聚焦、不同 --data-dir 实例可正常共存。
func guiInstanceID(dataRoot string) string {
	norm := normalizeDataRootKey(dataRoot)
	if norm == "" {
		return "com.wittyloong.wittyworkgo.desktop"
	}
	sum := sha256.Sum256([]byte(norm))
	return "com.wittyloong.wittyworkgo.desktop." + hex.EncodeToString(sum[:8])
}

// guiMutexName derives a deterministic per-DataRoot Local Windows mutex name so separate --data-dir instances do not collide.
// guiMutexName 根据规范化 DataRoot 派生确定性的 Local 命名互斥量名，既防止同目录双开又支持独立 --data-dir 实例共存。
func guiMutexName(dataRoot string) string {
	norm := normalizeDataRootKey(dataRoot)
	sum := sha256.Sum256([]byte(norm))
	return "Local\\com.wittyloong.wittyworkgo.gui." + hex.EncodeToString(sum[:8])
}

// acquireGUISingleInstance attempts to claim the named GUI mutex for dataRoot before NewApp acquires <DataRoot>/.lock.
// Returns (nil, true, nil) when another GUI instance is already active for this dataRoot.
// acquireGUISingleInstance 在 NewApp 抢占 <DataRoot>/.lock 之前先检测命名 GUI 互斥量；若已有实例运行则返回 alreadyRunning=true。
func acquireGUISingleInstance(dataRoot string) (*guiSingleInstance, bool, error) {
	name := guiMutexName(dataRoot)
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, false, err
	}
	r1, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(namePtr)))
	if r1 == 0 {
		return nil, false, fmt.Errorf("CreateMutexW(%s): %w", name, lastErr)
	}
	handle := syscall.Handle(r1)
	if lastErr == errAlreadyExists {
		_ = syscall.CloseHandle(handle)
		return nil, true, nil
	}
	return &guiSingleInstance{handle: handle, name: name}, false, nil
}

// Release closes the Windows named mutex handle on graceful desktop shutdown.
// Release 在桌面应用正常退出时关闭命名互斥量句柄。
func (g *guiSingleInstance) Release() {
	if g == nil || g.handle == 0 {
		return
	}
	_ = syscall.CloseHandle(g.handle)
	g.handle = 0
}

// focusExistingMainWindow restores and focuses an already-running WittyWorkGo desktop window by its title.
// focusExistingMainWindow 查找已运行的 WittyWorkGo 主窗口并执行还原显示与前台聚焦。
func focusExistingMainWindow() bool {
	titlePtr, err := syscall.UTF16PtrFromString("WittyWorkGo")
	if err != nil {
		return false
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return false
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	return true
}

//endregion -----------------------------------------------------------------
