//go:build linux || darwin

package library

// pathKey preserves names on case-sensitive filesystems.
// pathKey 保留大小写敏感文件系统中的路径名称。
func pathKey(path string) string { return path }
