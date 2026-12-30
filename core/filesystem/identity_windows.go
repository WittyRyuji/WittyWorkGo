package filesystem

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

// pathKey conservatively serializes case aliases of a Windows file name.
// pathKey 对 Windows 文件名的大小写别名保守串行化。
func pathKey(path string) string { return strings.ToLower(path) }

// fileIdentity includes the volume and both halves of the Windows file index.
// fileIdentity 组合卷序列号及 Windows 文件索引的高低两部分。
func fileIdentity(path string, _ os.FileInfo) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var info syscall.ByHandleFileInformation
	if err = syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
