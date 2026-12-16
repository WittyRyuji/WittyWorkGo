/*
    WITTYCODE APPLICATION

	AAF runtime.json discovery, loopback SSRF guard, and short-timeout HTTP transport

    File    : desktop/aaf/discovery.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:02
	Note	: Reads %LOCALAPPDATA%\AAF\runtime.json on Windows (verified live protocolVersion 1.0 schema).
*/

package aaf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// region Sentinel Errors ---------------------------------------------------

// ErrNotFound indicates the target AAF runtime.json descriptor does not exist on disk.
// ErrNotFound 表示磁盘上尚未找到目标 AAF runtime.json 发现文件。
var ErrNotFound = errors.New("aaf runtime descriptor not found")

//endregion -----------------------------------------------------------------
// region Discovery & Loopback Validation -----------------------------------

// DefaultRuntimePath returns the platform-standard AAF runtime.json path without mutating disk.
// On Windows this resolves to %LOCALAPPDATA%\AAF\runtime.json.
// DefaultRuntimePath 返回当前平台标准的 AAF runtime.json 默认路径（Windows 下为 %LOCALAPPDATA%\AAF\runtime.json）。
func DefaultRuntimePath() string {
	switch runtime.GOOS {
	case "windows":
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			return filepath.Join(local, "AAF", "runtime.json")
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, "AppData", "Local", "AAF", "runtime.json")
		}
		return ""
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, "Library", "Application Support", "AAF", "runtime.json")
		}
		return ""
	default:
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			return filepath.Join(xdg, "AAF", "runtime.json")
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, ".local", "share", "AAF", "runtime.json")
		}
		return ""
	}
}

// ReadRuntimeFile loads and validates an AAF runtime.json descriptor from path.
// ReadRuntimeFile 从磁盘读取并校验 AAF runtime.json 运行时发现文件。
func ReadRuntimeFile(path string) (RuntimeFile, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return RuntimeFile{}, ErrNotFound
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RuntimeFile{}, ErrNotFound
		}
		return RuntimeFile{}, fmt.Errorf("read aaf runtime.json: %w", err)
	}
	var rt RuntimeFile
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &rt); err != nil {
		return RuntimeFile{}, fmt.Errorf("%w: %v", ErrInvalidRuntime, err)
	}
	if strings.TrimSpace(rt.Addr) == "" {
		return RuntimeFile{}, fmt.Errorf("%w: missing addr", ErrInvalidRuntime)
	}
	return rt, nil
}

// ValidateLoopbackAddr verifies that addr is a valid host:port pointing strictly to loopback (127.0.0.1, ::1, or localhost).
// ValidateLoopbackAddr 校验 addr 为合法的 host:port 且严格指向本机环回地址，彻底阻断 SSRF。
func ValidateLoopbackAddr(addr string) (string, error) {
	cleaned := strings.TrimSpace(addr)
	cleaned = strings.TrimPrefix(cleaned, "http://")
	cleaned = strings.TrimPrefix(cleaned, "https://")
	cleaned = strings.TrimSuffix(cleaned, "/")

	host, portStr, err := net.SplitHostPort(cleaned)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNonLoopback, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("%w: invalid port %q", ErrNonLoopback, portStr)
	}

	if strings.EqualFold(host, "localhost") {
		return net.JoinHostPort("127.0.0.1", portStr), nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("%w: %q", ErrNonLoopback, host)
	}
	return net.JoinHostPort(ip.String(), portStr), nil
}

//endregion -----------------------------------------------------------------
// region Loopback HTTP Transport -------------------------------------------

// probeHTTP checks whether the local AAF HTTP server responds on /status (falling back to /health or /).
// probeHTTP 向本机 AAF 环回服务发起轻量探活（优先 /status，认证通过且非 5xx 视为在线）。
func probeHTTP(ctx context.Context, client *http.Client, addr, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/status", nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("aaf authorization failed (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("aaf server error (HTTP %d)", resp.StatusCode)
	}
	return nil
}

// postEventHTTP sends one session state transition JSON payload to the local AAF runtime.
// postEventHTTP 将单条会话状态事件以 JSON POST 推送至本机 AAF 环回接口。
func postEventHTTP(ctx context.Context, client *http.Client, addr, token string, evt SessionStateEvent) error {
	body, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/events", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

//endregion -----------------------------------------------------------------
