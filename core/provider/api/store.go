/*
    WITTYCODE APPLICATION

	BYOK models.json store, SecretBox key resolution, and AWS Bedrock credential lookup

    File    : core/provider/api/store.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:23
	Note	: Compatible with WittyCode's customModels JSON schema and adds native gemini route support.
*/

package api

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"wittycode/core/provider"
)

// region Constants & Globals -----------------------------------------------

// Environment variable patterns and placeholder keys rejected as unusable entries.
// 环境变量展开正则与需跳过的占位符 API Key 常量。
var (
	envExactPattern = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
	envAnyPattern   = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	spaceRunPattern = regexp.MustCompile(`\s+`)

	placeholderKeys = map[string]bool{
		"YOUR_API_KEY":        true,
		"YOUR_OPENAI_API_KEY": true,
	}
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// ModelsDocument represents the top-level JSON structure of models.json.
// ModelsDocument 对应 models.json 文件的顶层 JSON 结构。
type ModelsDocument struct {
	CustomModels []RawModelRecord `json:"customModels"`
}

// RawModelRecord mirrors one item inside models.json's customModels array.
// RawModelRecord 对应 models.json 中 customModels 数组的单条原始模型记录。
type RawModelRecord struct {
	ID                string                     `json:"id,omitempty"`
	Model             string                     `json:"model"`
	DisplayName       string                     `json:"displayName,omitempty"`
	Provider          string                     `json:"provider"`
	BaseURL           string                     `json:"baseUrl,omitempty"`
	APIKey            string                     `json:"apiKey,omitempty"`
	SealedAPIKey      string                     `json:"wittycodeSealedApiKey,omitempty"`
	SealedKeys        []SealedKeySlot            `json:"wittycodeSealedKeys,omitempty"`
	SelectedKeyIndex  int                        `json:"selectedKeyIndex,omitempty"`
	AuthMode          string                     `json:"authMode,omitempty"`
	MaxOutputTokens   int                        `json:"maxOutputTokens,omitempty"`
	MaxContextLimit   int                        `json:"maxContextLimit,omitempty"`
	ReasoningEffort   string                     `json:"reasoningEffort,omitempty"`
	ReasoningEfforts  []string                   `json:"reasoningEfforts,omitempty"`
	NoImageSupport    *bool                      `json:"noImageSupport,omitempty"`
	EnableThinking    bool                       `json:"enableThinking,omitempty"`
	ThinkingMaxTokens int                        `json:"thinkingMaxTokens,omitempty"`
	ExtraHeaders      map[string]string          `json:"extraHeaders,omitempty"`
	ExtraArgs         json.RawMessage            `json:"extraArgs,omitempty"`
	ReasoningArgs     map[string]json.RawMessage `json:"reasoningArgs,omitempty"`
	Bedrock           *RawBedrockRecord          `json:"bedrock,omitempty"`
}

// RawBedrockRecord mirrors the nested "bedrock" object inside a models.json entry.
// RawBedrockRecord 对应 models.json 条目中的嵌套 "bedrock" 配置块。
type RawBedrockRecord struct {
	AuthMethod      string            `json:"authMethod,omitempty"`
	AWSRegion       string            `json:"awsRegion,omitempty"`
	AWSProfile      string            `json:"awsProfile,omitempty"`
	BedrockBaseURL  string            `json:"bedrockBaseUrl,omitempty"`
	RequestMetadata map[string]string `json:"requestMetadata,omitempty"`
}

// SidecarDocument models providers.json which stores user-assigned display names and stable provider IDs.
// SidecarDocument 对应 providers.json 侧车文件结构，保存用户命名的 Provider ID 与展示名。
type SidecarDocument struct {
	Version   int             `json:"version"`
	Providers []SidecarRecord `json:"providers"`
}

// SidecarRecord binds one stable provider ID and display name to a (kind, baseUrl/region) group key.
// SidecarRecord 将稳定的 Provider ID 与展示名绑定到（协议类型 + 地址/区域）分组键。
type SidecarRecord struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	BaseURL string `json:"baseUrl,omitempty"`
	Region  string `json:"region,omitempty"`
}

// bedrockAccess holds resolved runtime credentials (either Bearer token or SigV4 key triple) for AWS Bedrock.
// bedrockAccess 保存运行时解析出的 AWS Bedrock 鉴权信息（Bearer 密钥或 SigV4 密钥三元组）。
type bedrockAccess struct {
	AccessKey    string
	SecretKey    string
	SessionToken string
	BearerToken  string
}

// groupKey uniquely groups customModels entries into one logical API provider.
// groupKey 用于将扁平的 customModels 条目按协议和端点归组为逻辑 Provider。
type groupKey struct {
	kind     RouteKind
	endpoint string
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// LoadDocument reads models.json into a ModelsDocument (empty when file does not exist).
// LoadDocument 从磁盘读取 models.json 的原始结构（文件不存在时返回空文档）。
func (c *Client) LoadDocument() (ModelsDocument, error) {
	if strings.TrimSpace(c.modelsFile) == "" {
		return ModelsDocument{}, nil
	}
	raw, err := os.ReadFile(c.modelsFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ModelsDocument{}, nil
		}
		return ModelsDocument{}, fmt.Errorf("read models.json: %w", err)
	}
	trimmed := strings.TrimPrefix(string(raw), "\ufeff")
	if strings.TrimSpace(trimmed) == "" {
		return ModelsDocument{}, nil
	}
	var doc ModelsDocument
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return ModelsDocument{}, fmt.Errorf("decode models.json: %w", err)
	}
	return doc, nil
}

// SaveSidecar atomically persists providers.json sidecar records and invalidates the cache.
// SaveSidecar 原子写入 providers.json 侧车名称索引文件并刷新缓存。
func (c *Client) SaveSidecar(records []SidecarRecord) error {
	if strings.TrimSpace(c.sidecarFile) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.sidecarFile), 0o700); err != nil {
		return fmt.Errorf("create sidecar dir: %w", err)
	}
	doc := SidecarDocument{Version: 1, Providers: records}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode providers.json: %w", err)
	}
	encoded = append(encoded, '\n')

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := writeAPIFileAtomic(c.sidecarFile, encoded); err != nil {
		return fmt.Errorf("replace providers.json: %w", err)
	}
	c.loadedOnce = false
	return nil
}

// writeAPIFileAtomic writes payload to a unique fsynced temp sibling file and atomically renames it over target with brief retry backoff.
// writeAPIFileAtomic 使用唯一临时文件 + Sync 原子替换目标配置文件（带退避重试且绝不先删原文件），防止并发覆写损坏。
func writeAPIFileAtomic(target string, payload []byte) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if renameErr = os.Rename(tmpPath, target); renameErr == nil {
			cleanup = false
			return nil
		}
		if attempt < 2 {
			time.Sleep(time.Duration(attempt+1) * 15 * time.Millisecond)
		}
	}
	return renameErr
}

// LoadSidecarList returns all valid SidecarRecord entries from providers.json.
// LoadSidecarList 读取 providers.json 中全部有效的 Provider 侧车记录。
func (c *Client) LoadSidecarList() []SidecarRecord {
	if strings.TrimSpace(c.sidecarFile) == "" {
		return nil
	}
	raw, err := os.ReadFile(c.sidecarFile)
	if err != nil {
		return nil
	}
	var doc SidecarDocument
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &doc); err != nil {
		return nil
	}
	return doc.Providers
}

// RemoveProvider deletes all models belonging to providerID from models.json and providers.json.
// RemoveProvider 从 models.json 与 providers.json 中移除指定 providerID 下的全部模型记录。
func (c *Client) RemoveProvider(providerID string) error {
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		return nil
	}
	_, groups, err := c.snapshot()
	if err != nil {
		return err
	}
	var target *ProviderEntry
	for i := range groups {
		if groups[i].ID == pid {
			target = &groups[i]
			break
		}
	}
	doc, err := c.LoadDocument()
	if err != nil {
		return err
	}
	if target != nil {
		targetKey := groupKey{kind: target.Kind, endpoint: normalizeBaseURL(target.BaseURL)}
		if target.Kind == RouteBedrock {
			targetKey.endpoint = target.Region
		}
		kept := make([]RawModelRecord, 0, len(doc.CustomModels))
		for _, rec := range doc.CustomModels {
			kind := RouteKind(strings.TrimSpace(rec.Provider))
			base := strings.TrimSpace(rec.BaseURL)
			if kind == RouteGemini && base == "" {
				base = "https://generativelanguage.googleapis.com/v1beta"
			}
			if recordGroupKey(kind, base, rec.Bedrock) == targetKey {
				continue
			}
			kept = append(kept, rec)
		}
		doc.CustomModels = kept
		if err := c.SaveModels(doc); err != nil {
			return err
		}
	}

	sidecars := c.LoadSidecarList()
	keptSC := make([]SidecarRecord, 0, len(sidecars))
	for _, sc := range sidecars {
		if strings.TrimSpace(sc.ID) != pid {
			keptSC = append(keptSC, sc)
		}
	}
	return c.SaveSidecar(keptSC)
}

// SaveModels atomically persists a ModelsDocument into modelsFile and invalidates the cache.
// SaveModels 以原子替换方式将模型清单写入 models.json 并刷新内存缓存。
func (c *Client) SaveModels(doc ModelsDocument) error {
	if strings.TrimSpace(c.modelsFile) == "" {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "api", Message: "models file path is empty"}
	}
	if err := os.MkdirAll(filepath.Dir(c.modelsFile), 0o700); err != nil {
		return fmt.Errorf("create models dir: %w", err)
	}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode models.json: %w", err)
	}
	encoded = append(encoded, '\n')

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := writeAPIFileAtomic(c.modelsFile, encoded); err != nil {
		return fmt.Errorf("replace models.json: %w", err)
	}
	c.loadedOnce = false
	return nil
}

// snapshot returns cached model entries and groups, reloading whenever file timestamps change.
// snapshot 返回内存缓存的模型与分组快照；若磁盘文件修改时间变化则自动重新加载。
func (c *Client) snapshot() ([]ModelEntry, []ProviderEntry, error) {
	if strings.TrimSpace(c.modelsFile) == "" {
		return nil, nil, nil
	}

	mTime := fileModTime(c.modelsFile)
	sTime := fileModTime(c.sidecarFile)

	c.mu.RLock()
	if c.loadedOnce && mTime.Equal(c.modelsMTime) && sTime.Equal(c.sidecarMTime) {
		entries := c.cachedEntries
		groups := c.cachedGroups
		c.mu.RUnlock()
		return entries, groups, nil
	}
	c.mu.RUnlock()

	entries, groups, err := c.loadFromDisk()
	if err != nil {
		return nil, nil, err
	}

	c.mu.Lock()
	c.cachedEntries = entries
	c.cachedGroups = groups
	c.modelsMTime = mTime
	c.sidecarMTime = sTime
	c.loadedOnce = true
	c.mu.Unlock()
	return entries, groups, nil
}

// loadFromDisk reads models.json and optional providers.json and builds executable entries and groups.
// loadFromDisk 读取 models.json 与可选的 providers.json，并构建可执行模型列表及分组视图。
func (c *Client) loadFromDisk() ([]ModelEntry, []ProviderEntry, error) {
	raw, err := os.ReadFile(c.modelsFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("read models.json: %w", err)
	}
	trimmed := strings.TrimPrefix(string(raw), "\ufeff")
	if strings.TrimSpace(trimmed) == "" {
		return nil, nil, nil
	}

	var doc ModelsDocument
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil, nil, fmt.Errorf("decode models.json: %w", err)
	}

	sidecarByKey := c.loadSidecar()
	seenNames := make(map[string]int)
	groupMap := make(map[groupKey]*ProviderEntry)
	var groupOrder []groupKey
	var entries []ModelEntry

	for _, rec := range doc.CustomModels {
		if !isUsableRecord(rec) {
			continue
		}

		kind := RouteKind(strings.TrimSpace(rec.Provider))
		baseURL := strings.TrimSpace(rec.BaseURL)
		if kind == RouteGemini && baseURL == "" {
			baseURL = "https://generativelanguage.googleapis.com/v1beta"
		}

		gk := recordGroupKey(kind, baseURL, rec.Bedrock)
		grp, exists := groupMap[gk]
		if !exists {
			sc, hasSidecar := sidecarByKey[gk]
			pid := autoProviderID(gk)
			pname := autoProviderName(gk, baseURL)
			if hasSidecar {
				if strings.TrimSpace(sc.ID) != "" {
					pid = strings.TrimSpace(sc.ID)
				}
				if strings.TrimSpace(sc.Name) != "" {
					pname = strings.TrimSpace(sc.Name)
				}
			}
			grp = &ProviderEntry{
				ID:      pid,
				Name:    pname,
				Kind:    gk.kind,
				BaseURL: baseURL,
			}
			if gk.kind == RouteBedrock {
				grp.Region = gk.endpoint
				grp.BaseURL = ""
			}
			groupMap[gk] = grp
			groupOrder = append(groupOrder, gk)
		}

		display := strings.TrimSpace(rec.DisplayName)
		if display == "" {
			display = strings.TrimSpace(rec.Model)
		}
		customID := strings.TrimSpace(rec.ID)
		if customID == "" {
			slug := sanitizeCustomName(display)
			ordinal := seenNames[slug]
			seenNames[slug] = ordinal + 1
			customID = fmt.Sprintf("custom:%s-%d", slug, ordinal)
		}

		supportsImages := kind != RouteChat
		if rec.NoImageSupport != nil {
			supportsImages = !*rec.NoImageSupport
		}

		var bedrockCfg *BedrockConfig
		if rec.Bedrock != nil {
			bedrockCfg = &BedrockConfig{
				AuthMethod:      strings.TrimSpace(rec.Bedrock.AuthMethod),
				AWSRegion:       strings.TrimSpace(rec.Bedrock.AWSRegion),
				AWSProfile:      strings.TrimSpace(rec.Bedrock.AWSProfile),
				BedrockBaseURL:  strings.TrimSpace(rec.Bedrock.BedrockBaseURL),
				RequestMetadata: rec.Bedrock.RequestMetadata,
			}
		}

		entry := ModelEntry{
			ID:                fmt.Sprintf("api:%s:%s", grp.ID, customID),
			CustomID:          customID,
			NativeModel:       strings.TrimSpace(rec.Model),
			DisplayName:       display,
			ProviderID:        grp.ID,
			ProviderName:      grp.Name,
			Kind:              kind,
			BaseURL:           baseURL,
			APIKeyRaw:         strings.TrimSpace(rec.APIKey),
			SealedKey:         strings.TrimSpace(rec.SealedAPIKey),
			SealedKeys:        rec.SealedKeys,
			SelectedKeyIndex:  rec.SelectedKeyIndex,
			BearerAuth:        strings.EqualFold(strings.TrimSpace(rec.AuthMode), "bearer"),
			MaxContextLimit:   rec.MaxContextLimit,
			MaxOutputTokens:   rec.MaxOutputTokens,
			Efforts:           provider.ParseEfforts(rec.ReasoningEfforts),
			DefaultEffort:     provider.NormalizeEffort(rec.ReasoningEffort),
			SupportsImages:    supportsImages,
			EnableThinking:    rec.EnableThinking,
			ThinkingMaxTokens: rec.ThinkingMaxTokens,
			ExtraHeaders:      rec.ExtraHeaders,
			ExtraArgs:         rec.ExtraArgs,
			ReasoningArgs:     rec.ReasoningArgs,
			Bedrock:           bedrockCfg,
		}
		entries = append(entries, entry)
		grp.Models = append(grp.Models, entry)
	}

	groups := make([]ProviderEntry, 0, len(groupOrder))
	for _, gk := range groupOrder {
		groups = append(groups, *groupMap[gk])
	}
	return entries, groups, nil
}

// loadSidecar reads providers.json if present and indexes valid records by groupKey.
// loadSidecar 读取可选的 providers.json 侧车文件并按 groupKey 建立索引。
func (c *Client) loadSidecar() map[groupKey]SidecarRecord {
	out := make(map[groupKey]SidecarRecord)
	if strings.TrimSpace(c.sidecarFile) == "" {
		return out
	}
	raw, err := os.ReadFile(c.sidecarFile)
	if err != nil {
		return out
	}
	var doc SidecarDocument
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &doc); err != nil {
		return out
	}
	for _, rec := range doc.Providers {
		kind := RouteKind(strings.TrimSpace(rec.Kind))
		if !isSupportedRoute(kind) || strings.TrimSpace(rec.ID) == "" {
			continue
		}
		gk := groupKey{kind: kind, endpoint: normalizeBaseURL(rec.BaseURL)}
		if kind == RouteBedrock {
			gk.endpoint = strings.TrimSpace(rec.Region)
		}
		out[gk] = rec
	}
	return out
}

// resolveEntryKey returns the plaintext API key for entry from SecretBox, environment variables, or inline config.
// resolveEntryKey 按优先级（SecretBox 密文 -> ${ENV} 环境变量 -> 行内明文）解析单条模型的 API Key。
func (c *Client) resolveEntryKey(entry ModelEntry) (string, error) {
	purpose := secretKeyPurpose(entry.Kind, entry.BaseURL)

	if len(entry.SealedKeys) > 0 {
		idx := entry.SelectedKeyIndex
		if idx < 0 || idx >= len(entry.SealedKeys) {
			return "", &provider.Error{Kind: provider.ErrAuth, Provider: string(entry.Kind), Message: "selected api key index out of range"}
		}
		return c.unsealKey(entry.SealedKeys[idx].Ciphertext, purpose, entry.Kind)
	}
	if entry.SealedKey != "" {
		return c.unsealKey(entry.SealedKey, purpose, entry.Kind)
	}
	if entry.APIKeyRaw == "" {
		return "", nil
	}

	// Support comma-separated ${VAR_A},${VAR_B} lists selected by SelectedKeyIndex.
	parts := strings.Split(entry.APIKeyRaw, ",")
	allEnv := true
	envNames := make([]string, 0, len(parts))
	for _, p := range parts {
		m := envExactPattern.FindStringSubmatch(strings.TrimSpace(p))
		if len(m) != 2 {
			allEnv = false
			break
		}
		envNames = append(envNames, m[1])
	}
	if allEnv && len(envNames) > 0 {
		idx := entry.SelectedKeyIndex
		if idx < 0 || idx >= len(envNames) {
			idx = 0
		}
		return c.lookupRequiredEnv(envNames[idx], string(entry.Kind))
	}
	return entry.APIKeyRaw, nil
}

// unsealKey decrypts a sealed API key ciphertext using SecretBox.
// unsealKey 使用 SecretBox 解密单条 API Key 密文。
func (c *Client) unsealKey(ciphertext, purpose string, kind RouteKind) (string, error) {
	if c.secretBox == nil {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: string(kind), Message: "secret box is required to decrypt sealed api key"}
	}
	plain, err := c.secretBox.UnsealString(ciphertext, purpose)
	if err != nil {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: string(kind), Message: "unable to decrypt sealed api key", Cause: err}
	}
	return plain, nil
}

// expandHeaders expands ${ENV_VAR} placeholders inside every extraHeader value.
// expandHeaders 展开 extraHeaders 中所有值包含的 ${ENV_VAR} 环境变量引用。
func (c *Client) expandHeaders(src map[string]string) (map[string]string, error) {
	if len(src) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		expanded, err := c.expandEnvText(v, "api")
		if err != nil {
			return nil, err
		}
		out[k] = expanded
	}
	return out, nil
}

// expandEnvText replaces all ${VAR} references in text using the configured envLookup callback.
// expandEnvText 使用配置的环境变量查询函数替换字符串中的全部 ${VAR} 占位符。
func (c *Client) expandEnvText(text, providerName string) (string, error) {
	var firstErr error
	result := envAnyPattern.ReplaceAllStringFunc(text, func(match string) string {
		if firstErr != nil {
			return match
		}
		sub := envAnyPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		val, err := c.lookupRequiredEnv(sub[1], providerName)
		if err != nil {
			firstErr = err
			return match
		}
		return val
	})
	if firstErr != nil {
		return "", firstErr
	}
	return result, nil
}

// lookupRequiredEnv resolves one required environment variable and returns a typed auth error if unset.
// lookupRequiredEnv 查询必须存在的环境变量；未设置时返回明确的 ErrAuth 错误。
func (c *Client) lookupRequiredEnv(name, providerName string) (string, error) {
	if val, ok := c.envLookup(name); ok && strings.TrimSpace(val) != "" {
		return strings.TrimSpace(val), nil
	}
	return "", &provider.Error{
		Kind:     provider.ErrAuth,
		Provider: providerName,
		Message:  fmt.Sprintf("environment variable %s is not set", name),
	}
}

// resolveBedrockAccess resolves region, base URL, and either Bearer token or AWS credentials for Bedrock.
// resolveBedrockAccess 按 AWS 标准优先级解析 Bedrock 区服、覆盖地址与 Bearer/SigV4 凭据。
func (c *Client) resolveBedrockAccess(cfg *BedrockConfig) (bedrockAccess, string, string, error) {
	region, err := c.expandEnvText(cfg.AWSRegion, "bedrock")
	if err != nil {
		return bedrockAccess{}, "", "", err
	}
	profile, err := c.expandEnvText(cfg.AWSProfile, "bedrock")
	if err != nil {
		return bedrockAccess{}, "", "", err
	}
	baseURL, err := c.expandEnvText(cfg.BedrockBaseURL, "bedrock")
	if err != nil {
		return bedrockAccess{}, "", "", err
	}

	if region == "" {
		if v, ok := c.envLookup("AWS_REGION"); ok && v != "" {
			region = v
		} else if v, ok := c.envLookup("AWS_DEFAULT_REGION"); ok && v != "" {
			region = v
		}
	}

	effectiveProfile := profile
	if effectiveProfile == "" {
		if v, ok := c.envLookup("AWS_PROFILE"); ok && v != "" {
			effectiveProfile = v
		} else {
			effectiveProfile = "default"
		}
	}
	profileVals := c.loadAWSProfile(effectiveProfile)
	if region == "" {
		region = profileVals["region"]
	}
	if region == "" && baseURL == "" {
		return bedrockAccess{}, "", "", &provider.Error{
			Kind:     provider.ErrInvalidRequest,
			Provider: "bedrock",
			Message:  "aws region is required (set bedrock.awsRegion, AWS_REGION, or ~/.aws/config)",
		}
	}

	// 1. Explicit environment-api-key or implicit AWS_BEARER_TOKEN_BEDROCK.
	if cfg.AuthMethod == "environment-api-key" {
		tok, err := c.lookupRequiredEnv("AWS_BEARER_TOKEN_BEDROCK", "bedrock")
		if err != nil {
			return bedrockAccess{}, "", "", err
		}
		return bedrockAccess{BearerToken: tok}, region, baseURL, nil
	}
	if cfg.AuthMethod == "" {
		if tok, ok := c.envLookup("AWS_BEARER_TOKEN_BEDROCK"); ok && strings.TrimSpace(tok) != "" {
			return bedrockAccess{BearerToken: strings.TrimSpace(tok)}, region, baseURL, nil
		}
	}

	// 2. Environment variables when no explicit awsProfile is pinned.
	if profile == "" {
		ak, ok1 := c.envLookup("AWS_ACCESS_KEY_ID")
		sk, ok2 := c.envLookup("AWS_SECRET_ACCESS_KEY")
		if ok1 && ok2 && ak != "" && sk != "" {
			st, _ := c.envLookup("AWS_SESSION_TOKEN")
			return bedrockAccess{
				AccessKey:    strings.TrimSpace(ak),
				SecretKey:    strings.TrimSpace(sk),
				SessionToken: strings.TrimSpace(st),
			}, region, baseURL, nil
		}
	}

	// 3. Shared ~/.aws/credentials + ~/.aws/config profile keys.
	if profileVals["aws_access_key_id"] != "" && profileVals["aws_secret_access_key"] != "" {
		return bedrockAccess{
			AccessKey:    profileVals["aws_access_key_id"],
			SecretKey:    profileVals["aws_secret_access_key"],
			SessionToken: profileVals["aws_session_token"],
		}, region, baseURL, nil
	}

	return bedrockAccess{}, "", "", &provider.Error{
		Kind:     provider.ErrAuth,
		Provider: "bedrock",
		Message:  fmt.Sprintf("no AWS credentials found for profile %q", effectiveProfile),
	}
}

// loadAWSProfile reads matching sections from ~/.aws/config and ~/.aws/credentials (credentials take precedence).
// loadAWSProfile 从 ~/.aws/config 与 ~/.aws/credentials 读取指定 profile 配置（credentials 优先）。
func (c *Client) loadAWSProfile(profile string) map[string]string {
	home := c.awsHome
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	credPath, ok := c.envLookup("AWS_SHARED_CREDENTIALS_FILE")
	if !ok || credPath == "" {
		credPath = filepath.Join(home, ".aws", "credentials")
	}
	cfgPath, ok := c.envLookup("AWS_CONFIG_FILE")
	if !ok || cfgPath == "" {
		cfgPath = filepath.Join(home, ".aws", "config")
	}

	merged := make(map[string]string)
	cfgSections := parseINIFile(cfgPath)
	if profile == "default" {
		for k, v := range cfgSections["default"] {
			merged[k] = v
		}
	}
	for k, v := range cfgSections["profile "+profile] {
		merged[k] = v
	}

	credSections := parseINIFile(credPath)
	for k, v := range credSections[profile] {
		merged[k] = v
	}
	return merged
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// isSupportedRoute reports whether kind is one of the five supported BYOK protocol routes.
// isSupportedRoute 判断协议名是否属于支持的五种 BYOK 路由之一。
func isSupportedRoute(kind RouteKind) bool {
	switch kind {
	case RouteOpenAI, RouteChat, RouteAnthropic, RouteBedrock, RouteGemini:
		return true
	default:
		return false
	}
}

// isUsableRecord validates whether one customModels record contains enough valid fields to execute.
// isUsableRecord 校验一条 customModels 原始记录是否满足可执行的基本条件（跳过占位符或非法组合）。
func isUsableRecord(rec RawModelRecord) bool {
	if strings.TrimSpace(rec.Model) == "" {
		return false
	}
	kind := RouteKind(strings.TrimSpace(rec.Provider))
	if !isSupportedRoute(kind) {
		return false
	}
	if placeholderKeys[strings.TrimSpace(rec.APIKey)] {
		return false
	}
	if kind == RouteBedrock && rec.Bedrock == nil {
		return false
	}
	if rec.Bedrock != nil && kind == RouteChat {
		return false
	}
	if kind != RouteGemini && strings.TrimSpace(rec.BaseURL) == "" && rec.Bedrock == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(rec.AuthMode), "bearer") && (kind != RouteAnthropic || rec.Bedrock != nil) {
		return false
	}
	return true
}

// recordGroupKey derives the grouping tuple for one models.json entry.
// recordGroupKey 为单条模型记录计算逻辑分组键（普通接口按协议+URL，Bedrock 按协议+区服）。
func recordGroupKey(kind RouteKind, baseURL string, bedrock *RawBedrockRecord) groupKey {
	if bedrock != nil {
		return groupKey{kind: RouteBedrock, endpoint: strings.TrimSpace(bedrock.AWSRegion)}
	}
	return groupKey{kind: kind, endpoint: normalizeBaseURL(baseURL)}
}

// normalizeBaseURL canonicalizes scheme, host, and trailing slashes for stable provider grouping and key binding.
// normalizeBaseURL 对接口地址执行小写化与去尾斜杠规整，确保分组与密钥绑定稳定一致。
func normalizeBaseURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimRight(trimmed, "/")
	}
	path := strings.TrimRight(parsed.Path, "/")
	q := ""
	if parsed.RawQuery != "" {
		q = "?" + parsed.RawQuery
	}
	return fmt.Sprintf("%s://%s%s%s", strings.ToLower(parsed.Scheme), strings.ToLower(parsed.Host), path, q)
}

// secretKeyPurpose binds a SecretBox-sealed API key to its protocol route and normalized endpoint URL.
// secretKeyPurpose 生成绑定协议与端点地址的 SecretBox 密钥用途标签，防止密文被挪用到其他域名。
func secretKeyPurpose(kind RouteKind, baseURL string) string {
	return fmt.Sprintf("%s:%s:%s", secretPurposeAPIKey, kind, normalizeBaseURL(baseURL))
}

// autoProviderID deterministically hashes a groupKey into a stable "auto-<10 hex>" identifier.
// autoProviderID 将分组键确定性哈希为稳定的 "auto-<10位十六进制>" 标识符。
func autoProviderID(gk groupKey) string {
	sum := sha1.Sum([]byte(string(gk.kind) + "\x00" + gk.endpoint))
	return "auto-" + hex.EncodeToString(sum[:])[:10]
}

// autoProviderName synthesizes a friendly fallback display name when no providers.json record exists.
// autoProviderName 在缺少 providers.json 记录时，依据主机名或 Bedrock 区服生成友好的默认名称。
func autoProviderName(gk groupKey, baseURL string) string {
	if gk.kind == RouteBedrock {
		if gk.endpoint != "" {
			return "AWS Bedrock · " + gk.endpoint
		}
		return "AWS Bedrock"
	}
	if host := provider.NormalizeOrigin(baseURL); host != "" {
		return host
	}
	return "API Provider"
}

// sanitizeCustomName converts displayName into a whitespace-free slug matching legacy WittyCode custom IDs.
// sanitizeCustomName 将展示名中的连续空白替换为连字符，保持与旧版 custom 模型 ID 规则一致。
func sanitizeCustomName(displayName string) string {
	return spaceRunPattern.ReplaceAllString(strings.TrimSpace(displayName), "-")
}

// mergeReasoningAndExtraArgs overlays effort-specific reasoningArgs followed by model extraArgs.
// mergeReasoningAndExtraArgs 先叠加当前思考档位对应的 reasoningArgs，再叠加通用 extraArgs（后者优先）。
func mergeReasoningAndExtraArgs(
	reasoningArgs map[string]json.RawMessage,
	extraArgs json.RawMessage,
	effort provider.Effort,
) (json.RawMessage, error) {
	var rFrag json.RawMessage
	if len(reasoningArgs) > 0 && effort != provider.EffortDefault {
		rFrag = reasoningArgs[string(effort)]
	}
	hasR := len(strings.TrimSpace(string(rFrag))) > 0 && strings.TrimSpace(string(rFrag)) != "null"
	hasE := len(strings.TrimSpace(string(extraArgs))) > 0 && strings.TrimSpace(string(extraArgs)) != "null"
	if !hasR && !hasE {
		return nil, nil
	}
	if !hasR {
		return extraArgs, nil
	}
	if !hasE {
		return rFrag, nil
	}

	merged := make(map[string]json.RawMessage)
	if err := json.Unmarshal(rFrag, &merged); err != nil {
		return nil, fmt.Errorf("decode reasoningArgs: %w", err)
	}
	var overlay map[string]json.RawMessage
	if err := json.Unmarshal(extraArgs, &overlay); err != nil {
		return nil, fmt.Errorf("decode extraArgs: %w", err)
	}
	for k, v := range overlay {
		merged[k] = v
	}
	return json.Marshal(merged)
}

// parseINIFile reads a minimal AWS INI config/credentials file into section -> key -> value maps.
// parseINIFile 轻量解析 AWS INI 格式的 credentials/config 文件为分节键值表。
func parseINIFile(path string) map[string]map[string]string {
	sections := make(map[string]map[string]string)
	f, err := os.Open(path)
	if err != nil {
		return sections
	}
	defer func() { _ = f.Close() }()

	current := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = strings.TrimSpace(line[1 : len(line)-1])
			if _, ok := sections[current]; !ok {
				sections[current] = make(map[string]string)
			}
			continue
		}
		if current == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		sections[current][strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return sections
}

// fileModTime returns path's modification timestamp, or the zero time if the file cannot be stat'd.
// fileModTime 获取文件的修改时间戳；若文件不存在或不可访问则返回零值时间。
func fileModTime(path string) time.Time {
	if strings.TrimSpace(path) == "" {
		return time.Time{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

//endregion -----------------------------------------------------------------
