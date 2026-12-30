package lattice

import (
	"syscall"
	"unsafe"
)

// memoryStatus mirrors the documented MEMORYSTATUSEX ABI for the duration of a system call.
// memoryStatus 只在平台调用期间映射内存状态结构。
type memoryStatus struct {
	Length, Load                                                          uint32
	Total, Available, TotalPage, FreePage, Virtual, FreeVirtual, Reserved uint64
}

// memoryQuery resolves the system DLL once per process.
// memoryQuery 仅绑定一次系统内存查询。
var memoryQuery = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

// availableMemory returns the current number of free physical bytes.
// availableMemory 读取当前可用物理内存。
func availableMemory() (uint64, bool) {
	var m memoryStatus
	m.Length = uint32(unsafe.Sizeof(m))
	ok, _, _ := memoryQuery.Call(uintptr(unsafe.Pointer(&m)))
	return m.Available, ok != 0
}
