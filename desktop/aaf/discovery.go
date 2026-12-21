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
	"sort"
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

// maxRuntimeFileBytes caps runtime.json reads at 64 KiB to prevent OOM or FIFO hangs on hostile custom paths.
// maxRuntimeFileBytes 将 runtime.json 读取上限锁定在 64 KiB，防止恶意自定义路径引发大文件内存耗尽或管道阻塞。
const maxRuntimeFileBytes = 64 * 1024

// ReadRuntimeFile loads and validates an AAF runtime.json descriptor from path (regular files up to 64 KiB only).
// ReadRuntimeFile 仅以常规文件且不超过 64 KiB 的安全边界读取并校验 AAF runtime.json 运行时发现文件。
func ReadRuntimeFile(path string) (RuntimeFile, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return RuntimeFile{}, ErrNotFound
	}
	f, err := os.Open(trimmed)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RuntimeFile{}, ErrNotFound
		}
		return RuntimeFile{}, fmt.Errorf("read aaf runtime.json: %w", err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return RuntimeFile{}, fmt.Errorf("stat aaf runtime.json: %w", err)
	}
	if !info.Mode().IsRegular() {
		return RuntimeFile{}, fmt.Errorf("%w: runtime path is not a regular file", ErrInvalidRuntime)
	}
	if info.Size() > maxRuntimeFileBytes {
		return RuntimeFile{}, fmt.Errorf("%w: runtime file exceeds %d bytes", ErrInvalidRuntime, maxRuntimeFileBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRuntimeFileBytes+1))
	if err != nil {
		return RuntimeFile{}, fmt.Errorf("read aaf runtime.json: %w", err)
	}
	if len(raw) > maxRuntimeFileBytes {
		return RuntimeFile{}, fmt.Errorf("%w: runtime file exceeds %d bytes", ErrInvalidRuntime, maxRuntimeFileBytes)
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
// region Local Pack Discovery & Confined Avatar Resolution -----------------

// DefaultBaseDir returns the platform-standard AAF root directory (e.g. %LOCALAPPDATA%\AAF on Windows).
// DefaultBaseDir 返回平台标准的本机 AAF 根目录（Windows 下为 %LOCALAPPDATA%\AAF）。
func DefaultBaseDir() string {
	rt := DefaultRuntimePath()
	if rt == "" {
		return ""
	}
	return filepath.Dir(rt)
}

// isValidPackID validates a single-segment AAF pack identifier (letters, digits, '.', '_', '-').
// isValidPackID 校验单段 AAF 形象包 ID 合法性，防止路径穿越字符注入。
func isValidPackID(packID string) bool {
	if packID == "" || len(packID) > 64 || strings.HasPrefix(packID, ".") {
		return false
	}
	for i := 0; i < len(packID); i++ {
		c := packID[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// DiscoverLocalPacks performs a read-only scan of <baseDir>/{cache,packs}/<packId>/<version>/avatar.toml
// and returns discovered packs with safe /aaf-pack/<packId>/avatar URLs.
// DiscoverLocalPacks 以只读方式扫描本机 AAF {cache,packs} 下的形象包清单，返回带安全静态头像路由的列表。
func DiscoverLocalPacks(baseDir string) []InstalledPack {
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return nil
	}
	byID := make(map[string]InstalledPack)
	for _, sub := range []string{"cache", "packs"} {
		root := filepath.Join(base, sub)
		packDirs, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, pd := range packDirs {
			if !pd.IsDir() {
				continue
			}
			verDirs, vErr := os.ReadDir(filepath.Join(root, pd.Name()))
			if vErr != nil {
				continue
			}
			sort.Slice(verDirs, func(i, j int) bool { return verDirs[i].Name() > verDirs[j].Name() })
			for _, vd := range verDirs {
				if !vd.IsDir() {
					continue
				}
				packRoot := filepath.Join(root, pd.Name(), vd.Name())
				manifestPath := filepath.Join(packRoot, "avatar.toml")
				id, name, ver, ok := parseAvatarTomlMeta(manifestPath)
				if !ok {
					continue
				}
				if id == "" {
					id = pd.Name()
				}
				if !isValidPackID(id) {
					continue
				}
				if _, exists := byID[id]; exists {
					continue
				}
				if _, hasImg := findPackAvatarImage(packRoot); !hasImg {
					continue
				}
				if name == "" {
					name = id
				}
				if ver == "" {
					ver = vd.Name()
				}
				byID[id] = InstalledPack{
					ID:        id,
					Name:      name,
					Version:   ver,
					AvatarURL: "/aaf-pack/" + id + "/avatar",
				}
				break
			}
		}
	}
	if len(byID) == 0 {
		return nil
	}
	out := make([]InstalledPack, 0, len(byID))
	for _, p := range byID {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ResolveLocalPackAvatar resolves packID strictly inside <baseDir>/{cache,packs} to a verified raster avatar image path.
// ResolveLocalPackAvatar 在防路径穿越和符号链接归位的前提下，将 packID 解析为本机 AAF 形象包的真实光栅头像路径。
func ResolveLocalPackAvatar(baseDir, packID string) (string, bool) {
	base := strings.TrimSpace(baseDir)
	if base == "" || !isValidPackID(packID) {
		return "", false
	}
	for _, sub := range []string{"cache", "packs"} {
		root := filepath.Join(base, sub)
		realRoot := root
		if evalRoot, err := filepath.EvalSymlinks(root); err == nil {
			realRoot = filepath.Clean(evalRoot)
		}
		packDirs, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, pd := range packDirs {
			if !pd.IsDir() {
				continue
			}
			verDirs, vErr := os.ReadDir(filepath.Join(root, pd.Name()))
			if vErr != nil {
				continue
			}
			sort.Slice(verDirs, func(i, j int) bool { return verDirs[i].Name() > verDirs[j].Name() })
			for _, vd := range verDirs {
				if !vd.IsDir() {
					continue
				}
				packRoot := filepath.Join(root, pd.Name(), vd.Name())
				id, _, _, ok := parseAvatarTomlMeta(filepath.Join(packRoot, "avatar.toml"))
				if !ok {
					continue
				}
				if id == "" {
					id = pd.Name()
				}
				if !strings.EqualFold(id, packID) {
					continue
				}
				imgPath, found := findPackAvatarImage(packRoot)
				if !found {
					continue
				}
				realTarget, err := filepath.EvalSymlinks(imgPath)
				if err != nil {
					continue
				}
				realTarget = filepath.Clean(realTarget)
				rel, relErr := filepath.Rel(realRoot, realTarget)
				if relErr != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
					continue
				}
				info, stErr := os.Stat(realTarget)
				if stErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 8*1024*1024 {
					continue
				}
				return realTarget, true
			}
		}
	}
	return "", false
}

// parseAvatarTomlMeta extracts [meta] id, name, and version from an AAF avatar.toml manifest (capped at 64 KiB).
// parseAvatarTomlMeta 从 AAF avatar.toml 清单中安全解析 [meta] 节的 id、name 与 version 字段。
func parseAvatarTomlMeta(path string) (id, name, version string, ok bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxRuntimeFileBytes {
		return "", "", "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", "", false
	}
	inMeta := false
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			sec := strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			inMeta = sec == "meta"
			continue
		}
		if !inMeta {
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(trimmed[:eq]))
		v := strings.TrimSpace(trimmed[eq+1:])
		if hash := strings.IndexByte(v, '#'); hash >= 0 && !strings.HasPrefix(v, "\"") {
			v = strings.TrimSpace(v[:hash])
		}
		if unq, uErr := strconv.Unquote(v); uErr == nil {
			v = unq
		} else {
			v = strings.Trim(v, `"'`)
		}
		switch k {
		case "id":
			id = strings.TrimSpace(v)
		case "name":
			name = strings.TrimSpace(v)
		case "version":
			version = strings.TrimSpace(v)
		}
	}
	return id, name, version, true
}

// findPackAvatarImage chooses the best portrait thumbnail inside an AAF pack directory (preview.png preferred).
// findPackAvatarImage 按优先级查找 AAF 形象包内的最佳预览头像（优先 preview.png，其次 idle 锚点图）。
func findPackAvatarImage(packRoot string) (string, bool) {
	candidates := []string{
		filepath.Join(packRoot, "preview.png"),
		filepath.Join(packRoot, "preview.webp"),
		filepath.Join(packRoot, "preview.jpg"),
		filepath.Join(packRoot, "avatar.png"),
		filepath.Join(packRoot, "assets", "anchors", "idle.png"),
	}
	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return cand, true
		}
	}
	anchorsDir := filepath.Join(packRoot, "assets", "anchors")
	if entries, err := os.ReadDir(anchorsDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			lower := strings.ToLower(ent.Name())
			if strings.Contains(lower, "idle") && (strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".webp") || strings.HasSuffix(lower, ".jpg")) {
				return filepath.Join(anchorsDir, ent.Name()), true
			}
		}
	}
	return "", false
}

//endregion -----------------------------------------------------------------
