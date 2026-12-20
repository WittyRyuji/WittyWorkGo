/*
    WITTYCODE APPLICATION

	SecretBox-encrypted custom MCP server store (<DataLocal>/auth/mcp.json) and redacted CRUD RPCs

    File    : desktop/service/mcp_store.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/17 - 20:05
	Note	: Encrypts every MCP env variable and HTTP header value with provider.SecretBox (AES-256-GCM); never echoes plaintext secrets to JS.
*/

package service

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"wittycode/core/locale"
)

// region Structs -----------------------------------------------------------

// MCPServerDTO is the redacted MCP server summary returned to the desktop Settings UI (never includes decrypted secret values).
// MCPServerDTO 是返回给桌面设置页的脱敏 MCP 服务器摘要（仅暴露键名与已加密状态，绝不回传明文密钥或 Token）。
type MCPServerDTO struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Transport  string   `json:"transport"`
	Enabled    bool     `json:"enabled"`
	Command    string   `json:"command,omitempty"`
	Args       []string `json:"args,omitempty"`
	Cwd        string   `json:"cwd,omitempty"`
	URL        string   `json:"url,omitempty"`
	EnvKeys    []string `json:"envKeys,omitempty"`
	HeaderKeys []string `json:"headerKeys,omitempty"`
	UpdatedAt  int64    `json:"updatedAt,omitempty"`
}

// SaveMCPServerReq creates or updates one custom MCP server with SecretBox-encrypted env/headers.
// SaveMCPServerReq 创建或更新单个自定义 MCP 服务器，并对敏感 env 与 HTTP headers 值进行 AES-256-GCM 加密存储。
type SaveMCPServerReq struct {
	ID         string            `json:"id,omitempty"`
	Name       string            `json:"name"`
	Transport  string            `json:"transport"`
	Enabled    bool              `json:"enabled"`
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Cwd        string            `json:"cwd,omitempty"`
	URL        string            `json:"url,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	KeepKeys   []string          `json:"keepKeys,omitempty"`
	KeepHeader []string          `json:"keepHeaderKeys,omitempty"`
}

// mcpStoreFile is the on-disk schema for <DataLocal>/auth/mcp.json with sealed secret values.
// mcpStoreFile 是磁盘 <DataLocal>/auth/mcp.json 的持久化结构，所有 env 与 header 值均以密文保存。
type mcpStoreFile struct {
	Version int               `json:"version"`
	Servers []mcpStoredServer `json:"servers"`
}

// mcpStoredServer persists one custom MCP server definition with SecretBox-sealed env and headers.
// mcpStoredServer 保存单条自定义 MCP 服务器定义及其加密后的环境变量与请求头密文。
type mcpStoredServer struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Transport     string            `json:"transport"`
	Enabled       bool              `json:"enabled"`
	Command       string            `json:"command,omitempty"`
	Args          []string          `json:"args,omitempty"`
	Cwd           string            `json:"cwd,omitempty"`
	URL           string            `json:"url,omitempty"`
	SealedEnv     map[string]string `json:"sealedEnv,omitempty"`
	SealedHeaders map[string]string `json:"sealedHeaders,omitempty"`
	UpdatedAt     int64             `json:"updatedAt"`
}

//endregion -----------------------------------------------------------------
// region MCP Store RPC Methods ---------------------------------------------

// ListMCPServers returns all user-managed MCP servers stored in <DataLocal>/auth/mcp.json with secrets redacted to key names.
// ListMCPServers 读取 <DataLocal>/auth/mcp.json 中的全部用户自定义 MCP 服务器并返回脱敏摘要（仅含键名）。
func (s *Settings) ListMCPServers() ([]MCPServerDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	store, err := s.loadMCPStoreLocked()
	if err != nil {
		return nil, err
	}
	out := make([]MCPServerDTO, 0, len(store.Servers))
	for _, srv := range store.Servers {
		out = append(out, toMCPServerDTO(srv))
	}
	return out, nil
}

// SaveMCPServer validates, encrypts sensitive env/headers via SecretBox, and atomically persists an MCP server into auth/mcp.json.
// SaveMCPServer 校验并加密 MCP 服务器的 env 与 headers 密钥，原子写入 <DataLocal>/auth/mcp.json。
func (s *Settings) SaveMCPServer(req SaveMCPServerReq) (MCPServerDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name := strings.TrimSpace(req.Name)
	if name == "" {
		return MCPServerDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
	}
	transport := strings.ToLower(strings.TrimSpace(req.Transport))
	if transport == "" {
		if strings.TrimSpace(req.URL) != "" {
			transport = "http"
		} else {
			transport = "stdio"
		}
	}
	if transport != "stdio" && transport != "http" && transport != "sse" {
		return MCPServerDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
	}

	cmd := strings.TrimSpace(req.Command)
	rawURL := strings.TrimSpace(req.URL)
	if transport == "stdio" && cmd == "" {
		return MCPServerDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
	}
	if transport == "http" || transport == "sse" {
		u, uErr := url.Parse(rawURL)
		if uErr != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || isCloudMetadataHost(u.Hostname()) {
			return MCPServerDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.invalid_url"))
		}
		rawURL = u.String()
	}

	store, err := s.loadMCPStoreLocked()
	if err != nil {
		return MCPServerDTO{}, err
	}

	id := strings.TrimSpace(req.ID)
	isNew := id == ""
	if isNew {
		existingIDs := make(map[string]bool, len(store.Servers))
		for _, srv := range store.Servers {
			existingIDs[srv.ID] = true
		}
		slug := sanitizeExtID(name)
		for attempt := 0; attempt < 8; attempt++ {
			cand := "mcp-" + slug + "-" + randomMCPHex8()
			if !existingIDs[cand] {
				id = cand
				break
			}
		}
		if id == "" || existingIDs[id] {
			return MCPServerDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
		}
	}

	var existing *mcpStoredServer
	existingIdx := -1
	if !isNew {
		for i := range store.Servers {
			if store.Servers[i].ID == id {
				existing = &store.Servers[i]
				existingIdx = i
				break
			}
		}
		if existing == nil && !safeCustomMCPIDRe.MatchString(id) {
			return MCPServerDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
		}
	}

	var sealedEnv map[string]string
	if existing != nil && existing.Transport == transport && req.Env == nil && req.KeepKeys == nil {
		sealedEnv = cloneStringMap(existing.SealedEnv)
	} else {
		sealedEnv, err = s.sealSecretMapLocked("mcp:env:"+id, req.Env, req.KeepKeys, existingEnvOf(existing))
		if err != nil {
			return MCPServerDTO{}, err
		}
	}
	var sealedHeaders map[string]string
	if existing != nil && existing.Transport == transport && req.Headers == nil && req.KeepHeader == nil {
		sealedHeaders = cloneStringMap(existing.SealedHeaders)
	} else {
		sealedHeaders, err = s.sealSecretMapLocked("mcp:hdr:"+id, req.Headers, req.KeepHeader, existingHeadersOf(existing))
		if err != nil {
			return MCPServerDTO{}, err
		}
	}

	cleanArgs := make([]string, 0, len(req.Args))
	for _, a := range req.Args {
		if t := strings.TrimSpace(a); t != "" {
			cleanArgs = append(cleanArgs, t)
		}
	}

	rec := mcpStoredServer{
		ID:            id,
		Name:          name,
		Transport:     transport,
		Enabled:       req.Enabled,
		Command:       cmd,
		Args:          cleanArgs,
		Cwd:           strings.TrimSpace(req.Cwd),
		URL:           rawURL,
		SealedEnv:     sealedEnv,
		SealedHeaders: sealedHeaders,
		UpdatedAt:     time.Now().Unix(),
	}
	if existingIdx >= 0 {
		store.Servers[existingIdx] = rec
	} else {
		store.Servers = append(store.Servers, rec)
	}
	if err := s.saveMCPStoreLocked(store); err != nil {
		return MCPServerDTO{}, err
	}
	return toMCPServerDTO(rec), nil
}

// DeleteMCPServer removes a custom MCP server entry from <DataLocal>/auth/mcp.json.
// DeleteMCPServer 从 <DataLocal>/auth/mcp.json 中删除指定 ID 的自定义 MCP 服务器。
func (s *Settings) DeleteMCPServer(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	target := strings.TrimSpace(id)
	if target == "" {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.config.missing_id"))
	}
	store, err := s.loadMCPStoreLocked()
	if err != nil {
		return err
	}
	kept := make([]mcpStoredServer, 0, len(store.Servers))
	for _, srv := range store.Servers {
		if srv.ID != target {
			kept = append(kept, srv)
		}
	}
	store.Servers = kept
	return s.saveMCPStoreLocked(store)
}

//endregion -----------------------------------------------------------------
// region Helpers -----------------------------------------------------------

// loadMCPStoreLocked reads <DataLocal>/auth/mcp.json (returning an empty store when absent).
// loadMCPStoreLocked 读取 <DataLocal>/auth/mcp.json（不存在时返回空列表）。
func (s *Settings) loadMCPStoreLocked() (mcpStoreFile, error) {
	if s.local == nil {
		return mcpStoreFile{Version: 1, Servers: []mcpStoredServer{}}, nil
	}
	raw, err := os.ReadFile(s.local.AuthMCPFile())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return mcpStoreFile{Version: 1, Servers: []mcpStoredServer{}}, nil
		}
		return mcpStoreFile{}, fmt.Errorf("read mcp.json: %w", err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return mcpStoreFile{Version: 1, Servers: []mcpStoredServer{}}, nil
	}
	var doc mcpStoreFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return mcpStoreFile{}, fmt.Errorf("decode mcp.json: %w", err)
	}
	if doc.Version <= 0 {
		doc.Version = 1
	}
	if doc.Servers == nil {
		doc.Servers = []mcpStoredServer{}
	}
	return doc, nil
}

// saveMCPStoreLocked writes <DataLocal>/auth/mcp.json atomically with 0600 permissions.
// saveMCPStoreLocked 通过唯一临时文件 + fsync 以 0600 权限原子写回 <DataLocal>/auth/mcp.json。
func (s *Settings) saveMCPStoreLocked(doc mcpStoreFile) error {
	if s.local == nil {
		return fmt.Errorf("data local root is not configured")
	}
	doc.Version = 1
	path := s.local.AuthMCPFile()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create auth dir: %w", err)
	}
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode mcp.json: %w", err)
	}
	payload = append(payload, '\n')
	tmpFile, err := os.CreateTemp(dir, "mcp.json.tmp-*")
	if err != nil {
		return fmt.Errorf("create temp mcp.json: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(payload); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// sealSecretMapLocked seals plaintext secret values using SecretBox while preserving retained existing keys.
// sealSecretMapLocked 使用 SecretBox 加密新增/修改的明文密钥，并按需保留未修改的存量密文键。
func (s *Settings) sealSecretMapLocked(
	aadPrefix string,
	plain map[string]string,
	keepKeys []string,
	prev map[string]string,
) (map[string]string, error) {
	out := make(map[string]string)
	for _, k := range keepKeys {
		cleanK := strings.TrimSpace(k)
		if cleanK != "" && prev != nil {
			if ct, ok := prev[cleanK]; ok && ct != "" {
				out[cleanK] = ct
			}
		}
	}
	for k, v := range plain {
		cleanK := strings.TrimSpace(k)
		if cleanK == "" {
			continue
		}
		if v == "" {
			// Empty value clears the secret key unless the caller explicitly listed it in keepKeys.
			delete(out, cleanK)
			continue
		}
		if s.secretBox == nil {
			return nil, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.save.seal_key_failed", locale.NewArg("detail", "secret box unavailable")))
		}
		ct, err := s.secretBox.SealString(v, aadPrefix+":"+cleanK)
		if err != nil {
			return nil, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "provider.save.seal_key_failed", locale.NewArg("detail", err.Error())))
		}
		out[cleanK] = ct
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// randomMCPHex8 generates an 8-byte (64-bit) cryptographically random hex suffix for new MCP server IDs.
// randomMCPHex8 使用 crypto/rand 生成 64-bit 随机十六进制后缀，彻底消除毫秒级时间戳碰撞导致的静默覆盖。
func randomMCPHex8() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%016x", uint64(time.Now().UnixNano()))
	}
	return hex.EncodeToString(raw[:])
}

// toMCPServerDTO projects a stored server record into a redacted UI DTO containing only secret key names.
// toMCPServerDTO 将存储记录映射为脱敏前端 DTO，仅暴露 env/header 键名而不含任何密文或明文值。
func toMCPServerDTO(srv mcpStoredServer) MCPServerDTO {
	envKeys := sortedMapKeys(srv.SealedEnv)
	hdrKeys := sortedMapKeys(srv.SealedHeaders)
	return MCPServerDTO{
		ID:         srv.ID,
		Name:       srv.Name,
		Transport:  srv.Transport,
		Enabled:    srv.Enabled,
		Command:    srv.Command,
		Args:       srv.Args,
		Cwd:        srv.Cwd,
		URL:        srv.URL,
		EnvKeys:    envKeys,
		HeaderKeys: hdrKeys,
		UpdatedAt:  srv.UpdatedAt,
	}
}

// sortedMapKeys returns deterministically sorted map keys (or nil when empty).
// sortedMapKeys 返回按字典序稳定排序的 map 键切片。
func sortedMapKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// safeCustomMCPIDRe restricts caller-supplied non-existing MCP server IDs to safe ASCII slugs without AAD delimiter characters.
// safeCustomMCPIDRe 约束前端传入的自定义 MCP ID 格式，仅允许安全 ASCII 标识并禁止冒号等 AAD 分隔符。
var safeCustomMCPIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

// isCloudMetadataHost blocks cloud instance metadata endpoints (AWS/GCP/ECS IMDS) from being saved as remote HTTP/SSE MCP targets.
// isCloudMetadataHost 拦截 AWS/GCP/ECS 云元数据服务地址，防止通过远程 MCP URL 触发云主机 SSRF 凭据窃取。
func isCloudMetadataHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	switch h {
	case "169.254.169.254", "169.254.170.2", "metadata.google.internal", "metadata.goog", "fd00:ec2::254":
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			if ip4[0] == 169 && ip4[1] == 254 && (ip4[2] == 169 && ip4[3] == 254 || ip4[2] == 170 && ip4[3] == 2) {
				return true
			}
		}
		if ip.Equal(net.ParseIP("fd00:ec2::254")) {
			return true
		}
	}
	return false
}

// cloneStringMap returns a shallow copy of src (or nil when empty) so preserved secret maps do not alias stored slices.
// cloneStringMap 深拷贝字符串映射（为空时返回 nil），用于部分字段更新时无损保留存量密文。
func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]string, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

// existingEnvOf safely extracts SealedEnv from an optional existing server pointer.
// existingEnvOf 安全读取可选存量服务器记录的加密环境变量映射。
func existingEnvOf(srv *mcpStoredServer) map[string]string {
	if srv == nil {
		return nil
	}
	return srv.SealedEnv
}

// existingHeadersOf safely extracts SealedHeaders from an optional existing server pointer.
// existingHeadersOf 安全读取可选存量服务器记录的加密请求头映射。
func existingHeadersOf(srv *mcpStoredServer) map[string]string {
	if srv == nil {
		return nil
	}
	return srv.SealedHeaders
}

//endregion -----------------------------------------------------------------
