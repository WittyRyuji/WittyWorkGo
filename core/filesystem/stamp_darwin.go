package filesystem

import (
	"os"
	"syscall"
)

// changeStamp reads inode change time on Darwin.
// changeStamp 读取 Darwin 的索引节点变更时间。
func changeStamp(_ *os.File, info os.FileInfo) int64 {
	if v, ok := info.Sys().(*syscall.Stat_t); ok {
		return v.Ctimespec.Nano()
	}
	return 0
}
