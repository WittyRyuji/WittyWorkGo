//go:build windows

/*
    WITTYCODE APPLICATION

	Pure-Go Windows system proxy discovery (env vars + HKCU Internet Settings) and core.Settings.Proxy router

    File    : core/provider/proxy_windows.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 07:35
	Note	: Layer 0 stdlib-only proxy resolver decoupled from frozen package temp.
*/

package provider

import (
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"unsafe"
)

// region Win32 Registry Handles --------------------------------------------

// Win32 advapi32 registry query procedure handle for reading Windows Internet Settings proxy keys.
// 用于读取 Windows 注册表系统代理设置的 advapi32.dll 句柄与 RegQueryValueExW 入口。
var (
	proxyModAdvapi32     = syscall.NewLazyDLL("advapi32.dll")
	proxyRegQueryValueEx = proxyModAdvapi32.NewProc("RegQueryValueExW")
)

//endregion -----------------------------------------------------------------
// region System Proxy Resolution -------------------------------------------

// SystemProxyFunc resolves outbound HTTP/HTTPS proxy URLs from environment variables first,
// then falls back to Windows Internet Settings (ProxyEnable / ProxyServer) while bypassing loopback hosts.
// SystemProxyFunc 优先读取 HTTP_PROXY/HTTPS_PROXY 环境变量，未设置时自动读取 Windows 注册表系统代理，且始终绕过本机回环地址。
func SystemProxyFunc() func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil && isProxyLoopbackHost(req.URL.Hostname()) {
			return nil, nil
		}
		if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
			return u, err
		}
		rawProxy := readWindowsSystemProxy()
		if rawProxy == "" {
			return nil, nil
		}
		scheme := "https"
		if req != nil && req.URL != nil && req.URL.Scheme != "" {
			scheme = req.URL.Scheme
		}
		return parseWindowsProxyServer(rawProxy, scheme)
	}
}

// ProxyFuncFromSetting resolves an HTTP proxy router from core.Settings.Proxy ("", "system", "none"/"direct", or explicit URL).
// ProxyFuncFromSetting 根据 core.Settings.Proxy 配置值（空或 system 走系统代理，none/direct 直连，或显式代理 URL）返回对应的代理函数。
func ProxyFuncFromSetting(raw string) func(*http.Request) (*url.URL, error) {
	clean := strings.TrimSpace(raw)
	low := strings.ToLower(clean)
	switch low {
	case "", "system", "auto":
		return SystemProxyFunc()
	case "none", "direct", "off":
		return func(*http.Request) (*url.URL, error) { return nil, nil }
	}
	if !strings.Contains(clean, "://") {
		clean = "http://" + clean
	}
	parsed, err := url.Parse(clean)
	if err != nil || parsed.Host == "" {
		return SystemProxyFunc()
	}
	return func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil && isProxyLoopbackHost(req.URL.Hostname()) {
			return nil, nil
		}
		return parsed, nil
	}
}

// readWindowsSystemProxy reads ProxyServer from HKCU Internet Settings when ProxyEnable != 0.
// readWindowsSystemProxy 在 Windows 系统代理开关开启时读取注册表中的 ProxyServer 地址。
func readWindowsSystemProxy() string {
	subKey, err := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	if err != nil {
		return ""
	}
	var hKey syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, subKey, 0, syscall.KEY_READ, &hKey); err != nil {
		return ""
	}
	defer func() { _ = syscall.RegCloseKey(hKey) }()

	enabled, ok := regReadProxyDWORD(hKey, "ProxyEnable")
	if !ok || enabled == 0 {
		return ""
	}
	server, ok := regReadProxyString(hKey, "ProxyServer")
	if !ok {
		return ""
	}
	return strings.TrimSpace(server)
}

// regReadProxyDWORD queries a 32-bit REG_DWORD value from an open Windows registry key.
// regReadProxyDWORD 从已打开的 Windows 注册表句柄中读取 32 位 REG_DWORD 键值。
func regReadProxyDWORD(hKey syscall.Handle, name string) (uint32, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var typ uint32
	var val uint32
	var size uint32 = 4
	r1, _, _ := proxyRegQueryValueEx.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&val)),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 || typ != syscall.REG_DWORD {
		return 0, false
	}
	return val, true
}

// regReadProxyString queries a UTF-16 REG_SZ or REG_EXPAND_SZ value from an open registry key.
// regReadProxyString 从已打开的 Windows 注册表句柄中读取 UTF-16 字符串键值。
func regReadProxyString(hKey syscall.Handle, name string) (string, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var typ uint32
	var size uint32
	r1, _, _ := proxyRegQueryValueEx.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 || size == 0 || (typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ) {
		return "", false
	}
	buf := make([]uint16, (size+1)/2)
	r1, _, _ = proxyRegQueryValueEx.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 != 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

// parseWindowsProxyServer parses single "host:port" or multi-scheme "http=h:p;https=h:p" Windows ProxyServer strings.
// parseWindowsProxyServer 解析 Windows 注册表中的单地址或分协议 ProxyServer 字符串。
func parseWindowsProxyServer(raw, scheme string) (*url.URL, error) {
	chosen := strings.TrimSpace(raw)
	if strings.Contains(chosen, "=") {
		want := strings.ToLower(strings.TrimSpace(scheme))
		if want == "" {
			want = "https"
		}
		var fallback string
		chosen = ""
		for _, part := range strings.Split(raw, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok || strings.TrimSpace(v) == "" {
				continue
			}
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == want {
				chosen = strings.TrimSpace(v)
				break
			}
			if fallback == "" && (lk == "http" || lk == "https") {
				fallback = strings.TrimSpace(v)
			}
		}
		if chosen == "" {
			chosen = fallback
		}
	}
	if chosen == "" {
		return nil, nil
	}
	if !strings.Contains(chosen, "://") {
		chosen = "http://" + chosen
	}
	return url.Parse(chosen)
}

// isProxyLoopbackHost reports whether host refers to localhost, 127.0.0.1, or ::1.
// isProxyLoopbackHost 判断目标主机名是否为本机回环地址，确保回环通信绝不走系统代理。
func isProxyLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

//endregion -----------------------------------------------------------------
