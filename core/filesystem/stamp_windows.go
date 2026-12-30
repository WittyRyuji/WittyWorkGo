package filesystem

import (
	"os"
	"syscall"
	"unsafe"
)

// fileInformation obtains change time through an OS-owned handle.
// fileInformation 通过平台句柄获取文件变更时间。
var fileInformation = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFileInformationByHandleEx")

// changeStamp includes metadata changes independently of last-write time.
// changeStamp 将元数据更改与末次写入时间共同用于版本核验。
func changeStamp(f *os.File, info os.FileInfo) int64 {
	var v [5]int64
	var stamp int64
	raw, e := f.SyscallConn()
	if e != nil {
		return 0
	}
	e = raw.Control(func(fd uintptr) {
		ok, _, _ := fileInformation.Call(fd, 0, uintptr(unsafe.Pointer(&v[0])), unsafe.Sizeof(v))
		if ok != 0 {
			stamp = v[3]
		}
	})
	if e != nil {
		return 0
	}
	return stamp
}
