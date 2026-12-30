package library

import "strings"

// pathKey conservatively serializes case aliases of a Windows file name.
// pathKey 对 Windows 文件名的大小写别名保守串行化。
func pathKey(path string) string { return strings.ToLower(path) }
