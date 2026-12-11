/*
    WITTYCODE APPLICATION

	ChatGPT Plan account credential persistence and serialized refresh-token rotation

    File    : core/provider/gpt/account.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:40
	Note	: Protects tokens with provider.SecretBox and serializes concurrent refreshes per client_id.
*/

package gpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"wittycode/core/provider"
)

// region Constants & Globals -----------------------------------------------

// Storage purpose labels and safe filename validation for ChatGPT Plan accounts.
// ChatGPT Plan 账号存储的 SecretBox 用途标签与安全文件名校验正则。
const (
	secretPurposeGPTAccount = "wittycode:gpt-account:"
	refreshRequestTimeout   = 30 * time.Second
)

// plainClientIDPattern matches client IDs safe to use directly as cross-platform file names.
// plainClientIDPattern 匹配可直接用作跨平台文件名的安全 ClientID 字符集。
var plainClientIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// hostFilePayload models host.json storing this machine's stable urn:uuid ext_agent_host_id.
// hostFilePayload 对应 host.json，保存本机永久不变的 ext_agent_host_id。
type hostFilePayload struct {
	ExtAgentHostID string `json:"ext_agent_host_id"`
}

// stateFilePayload models state.json tracking the currently active ChatGPT client_id.
// stateFilePayload 对应 state.json，记录当前激活的 ChatGPT client_id。
type stateFilePayload struct {
	Active string `json:"active"`
}

// sealedAccountEnvelope wraps an AccountRecord encrypted with provider.SecretBox on disk.
// sealedAccountEnvelope 包装使用 SecretBox 加密后的账号磁盘信封。
type sealedAccountEnvelope struct {
	Version    int    `json:"version"`
	ClientID   string `json:"client_id"`
	Ciphertext string `json:"ciphertext"`
}

// AccountStore manages persisted ChatGPT Plan registrations, host IDs, and serialized token refreshes.
// AccountStore 管理本地 ChatGPT Plan 账号档案、本机 HostID 以及并发安全的令牌刷新锁。
type AccountStore struct {
	root       string
	secretBox  *provider.SecretBox
	httpClient *provider.HTTPClient
	endpoints  Endpoints
	nowFn      func() time.Time

	mu           sync.Mutex
	hostIDCache  string
	refreshLocks map[string]*sync.Mutex
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewAccountStore creates an AccountStore rooted at dir (in-memory only if dir is empty).
// NewAccountStore 在 dir 目录下初始化账号存储（当 dir 为空时退化为安全无落盘模式）。
func NewAccountStore(
	dir string,
	secretBox *provider.SecretBox,
	httpClient *provider.HTTPClient,
	endpoints Endpoints,
	nowFn func() time.Time,
) *AccountStore {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &AccountStore{
		root:         strings.TrimSpace(dir),
		secretBox:    secretBox,
		httpClient:   httpClient,
		endpoints:    endpoints,
		nowFn:        nowFn,
		refreshLocks: make(map[string]*sync.Mutex),
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// HostID returns this machine's persistent urn:uuid ext_agent_host_id, creating it on first use.
// HostID 返回本机持久化的 urn:uuid 格式 ext_agent_host_id，首次调用时自动生成并原子落盘。
func (s *AccountStore) HostID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.hostIDCache != "" {
		return s.hostIDCache, nil
	}
	if s.root == "" {
		id, err := newUUIDv4URN()
		if err != nil {
			return "", err
		}
		s.hostIDCache = id
		return id, nil
	}

	path := filepath.Join(s.root, "host.json")
	if raw, err := os.ReadFile(path); err == nil {
		var payload hostFilePayload
		if json.Unmarshal(raw, &payload) == nil && strings.HasPrefix(payload.ExtAgentHostID, "urn:uuid:") {
			s.hostIDCache = payload.ExtAgentHostID
			return s.hostIDCache, nil
		}
	}

	id, err := newUUIDv4URN()
	if err != nil {
		return "", err
	}
	if err := writeJSONAtomic(path, hostFilePayload{ExtAgentHostID: id}); err != nil {
		return "", err
	}
	s.hostIDCache = id
	return id, nil
}

// ActiveID returns the currently selected account client_id, or empty string if none is active.
// ActiveID 读取 state.json 中当前激活的账号 client_id。
func (s *AccountStore) ActiveID() string {
	if s.root == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(s.root, "state.json"))
	if err != nil {
		return ""
	}
	var st stateFilePayload
	if json.Unmarshal(raw, &st) != nil {
		return ""
	}
	return strings.TrimSpace(st.Active)
}

// ActiveRecord loads the active AccountRecord if one exists and is readable.
// ActiveRecord 加载当前激活账号的完整记录。
func (s *AccountStore) ActiveRecord() (AccountRecord, bool) {
	id := s.ActiveID()
	if id == "" {
		return AccountRecord{}, false
	}
	rec, err := s.Load(id)
	if err != nil {
		return AccountRecord{}, false
	}
	return rec, true
}

// SetActive selects clientID as the active ChatGPT Plan account in state.json.
// SetActive 将指定 clientID 设为 state.json 中当前激活的 ChatGPT Plan 账号。
func (s *AccountStore) SetActive(clientID string) error {
	id := strings.TrimSpace(clientID)
	if id == "" {
		return fmt.Errorf("client_id is empty")
	}
	if _, err := s.Load(id); err != nil {
		return err
	}
	if s.root == "" {
		return nil
	}
	return writeJSONAtomic(filepath.Join(s.root, "state.json"), stateFilePayload{Active: id})
}

// ListAccounts returns all readable persisted AccountRecords in deterministic client_id order.
// ListAccounts 扫描 accounts 目录并返回所有可读的本地账号记录（按 client_id 排序）。
func (s *AccountStore) ListAccounts() []AccountRecord {
	if s.root == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(s.root, "accounts"))
	if err != nil {
		return nil
	}
	var out []AccountRecord
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.root, "accounts", entry.Name()))
		if err != nil {
			continue
		}
		rec, err := s.decodeAccountBytes(raw)
		if err != nil || strings.TrimSpace(rec.ClientID) == "" {
			continue
		}
		out = append(out, rec)
	}
	return out
}

// decodeAccountBytes decodes either a SecretBox-sealed envelope or plain JSON AccountRecord.
// decodeAccountBytes 解码 SecretBox 加密信封或明文 JSON 格式的账号记录字节。
func (s *AccountStore) decodeAccountBytes(raw []byte) (AccountRecord, error) {
	var env sealedAccountEnvelope
	if json.Unmarshal(raw, &env) == nil && env.Ciphertext != "" {
		if s.secretBox == nil {
			return AccountRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "secret box required to decrypt ChatGPT account"}
		}
		plain, err := s.secretBox.UnsealString(env.Ciphertext, secretPurposeGPTAccount+env.ClientID)
		if err != nil {
			return AccountRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "unable to decrypt ChatGPT account", Cause: err}
		}
		var rec AccountRecord
		if err := json.Unmarshal([]byte(plain), &rec); err != nil {
			return AccountRecord{}, err
		}
		return rec, nil
	}

	var rec AccountRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return AccountRecord{}, err
	}
	return rec, nil
}

// SaveAndActivate atomically writes rec and marks its client_id as active.
// SaveAndActivate 原子保存账号记录并将其设为当前激活账号。
func (s *AccountStore) SaveAndActivate(rec AccountRecord) error {
	if err := s.Save(rec); err != nil {
		return err
	}
	if s.root == "" {
		return nil
	}
	return writeJSONAtomic(filepath.Join(s.root, "state.json"), stateFilePayload{Active: rec.ClientID})
}

// Save persists one AccountRecord, encrypting it with SecretBox whenever configured.
// Save 原子持久化单个账号档案；配置了 SecretBox 时自动加密落盘。
func (s *AccountStore) Save(rec AccountRecord) error {
	if s.root == "" {
		return nil
	}
	if strings.TrimSpace(rec.ClientID) == "" {
		return fmt.Errorf("account client_id is empty")
	}
	path := s.accountPath(rec.ClientID)
	if s.secretBox != nil {
		plain, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		cipher, err := s.secretBox.SealString(string(plain), secretPurposeGPTAccount+rec.ClientID)
		if err != nil {
			return fmt.Errorf("seal gpt account: %w", err)
		}
		return writeJSONAtomic(path, sealedAccountEnvelope{
			Version:    1,
			ClientID:   rec.ClientID,
			Ciphertext: cipher,
		})
	}
	return writeJSONAtomic(path, rec)
}

// Load reads and decrypts the persisted AccountRecord for clientID.
// Load 读取并解密指定 clientID 对应的账号记录。
func (s *AccountStore) Load(clientID string) (AccountRecord, error) {
	if s.root == "" || strings.TrimSpace(clientID) == "" {
		return AccountRecord{}, os.ErrNotExist
	}
	raw, err := os.ReadFile(s.accountPath(clientID))
	if err != nil {
		return AccountRecord{}, err
	}
	return s.decodeAccountBytes(raw)
}

// Delete removes the persisted account file and clears state.json if it was the active account.
// Delete 删除本地账号文件；若为当前激活账号则同步清空 state.json。
func (s *AccountStore) Delete(clientID string) error {
	if s.root == "" {
		return nil
	}
	err := os.Remove(s.accountPath(clientID))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if s.ActiveID() == clientID {
		_ = writeJSONAtomic(filepath.Join(s.root, "state.json"), stateFilePayload{})
	}
	return nil
}

// AccessToken returns a valid access token for clientID, serializing refresh-token rotation across goroutines.
// When rejectedToken matches the current access token (e.g. after HTTP 401), a fresh refresh is forced.
// AccessToken 获取可用的访问令牌；多线程并发刷新同一账号时串行化并复读磁盘，彻底避免轮换令牌竞争失效。
func (s *AccountStore) AccessToken(ctx context.Context, clientID, rejectedToken string) (string, error) {
	rec, err := s.Load(clientID)
	if err != nil {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "ChatGPT account not found", Cause: err}
	}
	if !rec.PlanEnabled() {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "ChatGPT plan scope not granted"}
	}
	if s.tokenFresh(rec, rejectedToken) {
		return rec.AccessToken, nil
	}

	lock := s.accountLock(clientID)
	lock.Lock()
	defer lock.Unlock()

	// Re-read after acquiring per-account lock in case a sibling goroutine just rotated it.
	rec, err = s.Load(clientID)
	if err != nil {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "ChatGPT account not found", Cause: err}
	}
	if s.tokenFresh(rec, rejectedToken) {
		return rec.AccessToken, nil
	}
	if !rec.SignedIn() {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "ChatGPT refresh token missing; sign in again"}
	}

	// Refresh runs detached from caller cancel so a rotated refresh token is never dropped mid-flight.
	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshRequestTimeout)
	defer cancel()

	tokens, err := RefreshToken(refreshCtx, s.httpClient, s.endpoints, rec.ClientID, rec.RefreshToken)
	if err != nil {
		return "", err
	}

	rec.AccessToken = tokens.AccessToken
	if tokens.RefreshToken != "" {
		rec.RefreshToken = tokens.RefreshToken
	}
	if tokens.IDToken != "" {
		rec.IDToken = tokens.IDToken
	}
	if tokens.TokenType != "" {
		rec.TokenType = tokens.TokenType
	}
	rec.ExpiresIn = tokens.ExpiresIn
	if len(tokens.Scopes) > 0 {
		rec.Scopes = tokens.Scopes
	}
	rec.SavedAt = float64(s.nowFn().UTC().Unix())

	if err := s.Save(rec); err != nil {
		return "", err
	}
	return rec.AccessToken, nil
}

// tokenFresh reports whether rec holds a non-empty access token outside the refresh margin and not matching rejectedToken.
// tokenFresh 判断账号当前 Access Token 是否尚未临近过期且未被上游拒绝。
func (s *AccountStore) tokenFresh(rec AccountRecord, rejectedToken string) bool {
	if strings.TrimSpace(rec.AccessToken) == "" {
		return false
	}
	if rejectedToken != "" && rec.AccessToken == rejectedToken {
		return false
	}
	return rec.ExpiresAt().After(s.nowFn().UTC().Add(RefreshMargin))
}

// accountLock returns the per-clientID mutex serializing refresh rotations.
// accountLock 获取按 clientID 隔离的刷新互斥锁。
func (s *AccountStore) accountLock(clientID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.refreshLocks[clientID]; ok {
		return m
	}
	m := &sync.Mutex{}
	s.refreshLocks[clientID] = m
	return m
}

// accountPath maps clientID to a safe path under <root>/accounts/.
// accountPath 将 clientID 映射为 <root>/accounts/ 下的安全文件路径。
func (s *AccountStore) accountPath(clientID string) string {
	stem := clientID
	if !plainClientIDPattern.MatchString(stem) {
		sum := sha256.Sum256([]byte(clientID))
		stem = "~" + hex.EncodeToString(sum[:])[:40]
	}
	return filepath.Join(s.root, "accounts", stem+".json")
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// newUUIDv4URN generates a random RFC 4122 version-4 UUID prefixed with "urn:uuid:".
// newUUIDv4URN 生成带 "urn:uuid:" 前缀的随机 RFC 4122 v4 UUID。
func newUUIDv4URN() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate host uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("urn:uuid:%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// writeJSONAtomic marshals value with indentation and atomically replaces path with 0600 permissions.
// writeJSONAtomic 将对象格式化为 JSON 并通过临时文件原子替换目标文件（0600 权限）。
func writeJSONAtomic(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	tmp := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

//endregion -----------------------------------------------------------------
