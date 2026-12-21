//go:build !windows

/*
    WITTYCODE APPLICATION

	POSIX pure-Go (CGO_ENABLED=0) exclusive OS file lock guarding <DataRoot>/.lock against multi-instance corruption

    File    : desktop/lock_unix.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/17 - 19:45
	Note	: Uses syscall.Flock with LOCK_EX | LOCK_NB.
*/

package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// region POSIX File Lock ---------------------------------------------------

// dataRootLock holds an open OS file handle with an active exclusive flock on <DataRoot>/.lock.
// dataRootLock 持有 <DataRoot>/.lock 上的活跃操作系统独占文件锁。
type dataRootLock struct {
	file *os.File
	path string
}

// acquireDataRootLock opens <dataRoot>/.lock and acquires an immediate exclusive OS flock.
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
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w (%s): %v", ErrDataRootLocked, lockPath, err)
	}
	return &dataRootLock{file: f, path: lockPath}, nil
}

// Release unlocks and closes the underlying <DataRoot>/.lock handle cleanly.
// Release 解锁并关闭底层 <DataRoot>/.lock 文件句柄。
func (l *dataRootLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	err := l.file.Close()
	l.file = nil
	return err
}

// guiSingleInstance is a no-op single-instance placeholder on non-Windows hosts.
// guiSingleInstance 是非 Windows 宿主机上的单实例互斥占位句柄。
type guiSingleInstance struct{}

// acquireGUISingleInstance returns a fresh placeholder on non-Windows hosts.
// acquireGUISingleInstance 在非 Windows 宿主机上直接返回占位句柄（实际独占锁由 acquireDataRootLock 保证）。
func acquireGUISingleInstance(string) (*guiSingleInstance, bool, error) {
	return &guiSingleInstance{}, false, nil
}

// Release releases the non-Windows placeholder handle.
// Release 释放非 Windows 单实例占位句柄。
func (g *guiSingleInstance) Release() {}

// focusExistingMainWindow is a no-op on non-Windows hosts.
// focusExistingMainWindow 在非 Windows 宿主机上为空操作。
func focusExistingMainWindow() bool { return false }

//endregion -----------------------------------------------------------------
