package filesystem

import (
	"os"
	"syscall"
)

// changeStamp reads inode change time independent of user-set modification time.
// changeStamp 读取独立于用户写入时间的索引节点变更时间。
func changeStamp(_ *os.File, info os.FileInfo) int64 {
	if v, ok := info.Sys().(*syscall.Stat_t); ok {
		return v.Ctim.Nano()
	}
	return 0
}
