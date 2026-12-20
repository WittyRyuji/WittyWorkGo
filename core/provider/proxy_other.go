//go:build !windows

/*
    WITTYCODE APPLICATION

	Pure-Go non-Windows system proxy discovery and core.Settings.Proxy router

    File    : core/provider/proxy_other.go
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
)

// region System Proxy Resolution -------------------------------------------

// SystemProxyFunc resolves outbound HTTP/HTTPS proxy URLs from standard environment variables while bypassing loopback hosts.
// SystemProxyFunc 在非 Windows 平台从标准环境变量解析 HTTP/HTTPS 代理，并始终绕过本机回环地址。
func SystemProxyFunc() func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil && isProxyLoopbackHost(req.URL.Hostname()) {
			return nil, nil
		}
		return http.ProxyFromEnvironment(req)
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

// isProxyLoopbackHost reports whether host refers to localhost, 127.0.0.1, or ::1.
// isProxyLoopbackHost 判断目标主机名是否为本机回环地址，确保回环通信绝不走系统代理。
func isProxyLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

//endregion -----------------------------------------------------------------
