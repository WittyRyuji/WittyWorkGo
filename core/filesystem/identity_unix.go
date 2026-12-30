//go:build linux || darwin

package filesystem

import (
	"fmt"
	"os"
	"syscall"
)

// pathKey preserves names on case-sensitive filesystems.
// pathKey 保留大小写敏感文件系统中的路径名称。
func pathKey(path string) string { return path }

// fileIdentity uses device and inode to recognize aliases.
// fileIdentity 通过设备和索引节点识别同一文件的别名。
func fileIdentity(_ string, info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", ErrScope
	}
	return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino), nil
}
