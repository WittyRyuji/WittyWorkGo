/*
    WITTYCODE APPLICATION

	Shared model discovery, builtin capability lookup, and catalog caching

    File    : core/provider/discovery.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:46
	Note	: Shared across api, gpt, grok, and acp backends for consistent model metadata.
*/

package provider

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// region Embedded Specs & Vars ---------------------------------------------

// DefaultRemoteSpecsURL is the unauthenticated public model metadata catalog synced into the local cache.
// DefaultRemoteSpecsURL 是免鉴权的公开模型能力目录地址，用于按 TTL 同步到本地缓存文件。
const (
	DefaultRemoteSpecsURL  = "https://openrouter.ai/api/v1/models"
	DefaultSpecCacheTTL    = 24 * time.Hour
	maxRemoteSpecsBytes    = 8 * 1024 * 1024
	remoteSpecsCacheSchema = 1
)

// builtinSpecsJSON holds the embedded curated capability specs from model_specs.json.
// builtinSpecsJSON 保存编译期嵌入的 model_specs.json 内置模型能力规格表。
//
//go:embed model_specs.json
var builtinSpecsJSON []byte

// Package-level spec caches and date-suffix regex used by LookupBuiltinSpec and SyncRemoteSpecs.
// LookupBuiltinSpec 与 SyncRemoteSpecs 使用的日期后缀正则、离线内置表与本地在线缓存映射。
var (
	// dateSuffixPattern strips trailing YYYY-MM-DD or YYYYMMDD version suffixes from model IDs.
	// dateSuffixPattern 用于剥离模型名称末尾的日期版本后缀（如 -20250514）。
	dateSuffixPattern = regexp.MustCompile(`-\d{4}-?\d{2}-?\d{2}$`)

	// builtinSpecsOnce guards one-time decoding of builtinSpecsJSON into builtinSpecsMap.
	// builtinSpecsOnce 保证 builtinSpecsJSON 仅解码一次到 builtinSpecsMap。
	builtinSpecsOnce sync.Once
	// builtinSpecsMap stores lowercased native model IDs mapped to their BuiltinSpec.
	// builtinSpecsMap 保存小写化原生模型 ID 到 BuiltinSpec 的离线兜底映射。
	builtinSpecsMap map[string]BuiltinSpec

	// remoteSpecsMu protects the in-memory overlay loaded from or synced to the local spec cache file.
	// remoteSpecsMu 保护从本地缓存文件加载或在线同步写入的动态模型规格表。
	remoteSpecsMu sync.RWMutex
	// remoteSpecsMap overlays builtinSpecsMap with fresher specs synced from public online catalogs.
	// remoteSpecsMap 保存从公开在线目录同步并落盘缓存的模型能力规格（优先级高于内置静态表）。
	remoteSpecsMap map[string]BuiltinSpec
	// remoteSpecsUpdatedAt records the Unix timestamp of the currently loaded remote spec cache.
	// remoteSpecsUpdatedAt 记录当前已加载在线模型规格缓存的更新时间（Unix 秒）。
	remoteSpecsUpdatedAt time.Time
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// BuiltinSpec stores curated capability metadata merged when a remote API omits details.
// BuiltinSpec 保存精选的内置模型能力元数据，用于在远端 API 缺失字段时补齐。
type BuiltinSpec struct {
	ContextWindow        int      `json:"contextWindow"`
	LongContextThreshold int      `json:"longContextThreshold"`
	MaxOutput            int      `json:"maxOutput"`
	Images               bool     `json:"images"`
	PromptCache          bool     `json:"promptCache"`
	Efforts              []string `json:"efforts"`
	DefaultEffort        string   `json:"defaultEffort"`
}

// DiscoveredModel represents one model row returned by a remote /models endpoint.
// DiscoveredModel 表示远端 /models 接口发现的一条模型记录。
type DiscoveredModel struct {
	ID                 string
	DisplayName        string
	APIBackend         string
	ContextWindow      int
	MaxOutput          int
	Images             bool
	Tools              bool
	ReasoningSupported *bool
	Efforts            []Effort
	DefaultEffort      Effort
}

// flexInt decodes integer, float, or numeric string JSON values without failing catalog discovery.
// flexInt 兼容解析整型、浮点型或数字字符串 JSON 字段，防止远端目录字段类型差异导致整体解码失败。
type flexInt int

// UnmarshalJSON parses a JSON number or quoted numeric string into flexInt, treating null/invalid values as 0.
// UnmarshalJSON 将 JSON 数字或数字字符串解析为 flexInt，空值或非数字安全归零。
func (f *flexInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = 0
		return nil
	}
	var iv int
	if json.Unmarshal(data, &iv) == nil {
		*f = flexInt(iv)
		return nil
	}
	var fv float64
	if json.Unmarshal(data, &fv) == nil {
		*f = flexInt(int(fv))
		return nil
	}
	var sv string
	if json.Unmarshal(data, &sv) == nil {
		if parsed, err := strconv.Atoi(strings.TrimSpace(sv)); err == nil {
			*f = flexInt(parsed)
			return nil
		}
	}
	*f = 0
	return nil
}

// builtinSpecsFile models the top-level JSON structure of model_specs.json.
// builtinSpecsFile 对应 model_specs.json 的顶层 JSON 结构。
type builtinSpecsFile struct {
	Models map[string]BuiltinSpec `json:"models"`
}

// remoteSpecsCacheFile models the on-disk local cache written by SyncRemoteSpecs.
// remoteSpecsCacheFile 对应落盘保存在配置目录的在线模型规格缓存文件结构。
type remoteSpecsCacheFile struct {
	Version   int                    `json:"version"`
	UpdatedAt int64                  `json:"updatedAt"`
	Source    string                 `json:"source,omitempty"`
	Models    map[string]BuiltinSpec `json:"models"`
}

// openAIReasoningObj decodes OpenRouter-style nested "reasoning" capability metadata inside /models rows.
// openAIReasoningObj 解析 OpenRouter 等接口在 /models 条目中返回的嵌套 reasoning 能力对象。
type openAIReasoningObj struct {
	Mandatory        *bool           `json:"mandatory"`
	DefaultEnabled   *bool           `json:"default_enabled"`
	SupportedEfforts json.RawMessage `json:"supported_efforts"`
	DefaultEffort    json.RawMessage `json:"default_effort"`
}

// openAITopProviderObj decodes nested "top_provider" limits returned by OpenRouter /models rows.
// openAITopProviderObj 解析 OpenRouter /models 条目中的嵌套 top_provider 上下文与输出上限。
type openAITopProviderObj struct {
	ContextLength       flexInt `json:"context_length"`
	MaxCompletionTokens flexInt `json:"max_completion_tokens"`
}

// openAIArchitectureObj decodes nested "architecture" modalities returned by OpenRouter /models rows.
// openAIArchitectureObj 解析 OpenRouter /models 条目中的嵌套 architecture 模态元数据。
type openAIArchitectureObj struct {
	InputModalities json.RawMessage `json:"input_modalities"`
}

// openAIModelsResp models the payload returned by OpenAI-compatible GET /models endpoints.
// openAIModelsResp 对应 OpenAI 兼容 GET /models 接口的响应结构，兼容对象与字符串混合的档位/模态字段及 OpenRouter 嵌套结构。
type openAIModelsResp struct {
	Data []struct {
		ID                 string                 `json:"id"`
		Model              string                 `json:"model"`
		Slug               string                 `json:"slug"`
		DisplayName        string                 `json:"display_name"`
		DisplayNameCamel   string                 `json:"displayName"`
		Name               string                 `json:"name"`
		APIBackend         string                 `json:"api_backend"`
		APIBackendCamel    string                 `json:"apiBackend"`
		Backend            string                 `json:"backend"`
		ContextWindow      flexInt                `json:"context_window"`
		ContextWindowC     flexInt                `json:"contextWindow"`
		ContextLength      flexInt                `json:"context_length"`
		MaxContextWindow   flexInt                `json:"max_context_window"`
		MaxOutput          flexInt                `json:"max_output_tokens"`
		MaxOutputCamel     flexInt                `json:"maxOutputTokens"`
		MaxCompletion      flexInt                `json:"max_completion_tokens"`
		SupportsImages     *bool                  `json:"supports_images"`
		SupportsTools      *bool                  `json:"supports_tools"`
		SupportsReasoning  *bool                  `json:"supports_reasoning_effort"`
		SupportsReasoningC *bool                  `json:"supportsReasoningEffort"`
		Modalities         json.RawMessage        `json:"input_modalities"`
		ModalitiesCamel    json.RawMessage        `json:"inputModalities"`
		Efforts            json.RawMessage        `json:"reasoning_efforts"`
		EffortsCamel       json.RawMessage        `json:"reasoningEfforts"`
		SupportedLevels    json.RawMessage        `json:"supported_reasoning_levels"`
		SupportedEfforts   json.RawMessage        `json:"supported_reasoning_efforts"`
		DefaultEffort      json.RawMessage        `json:"default_reasoning_effort"`
		DefaultEffortCamel json.RawMessage        `json:"defaultReasoningEffort"`
		DefaultLevel       json.RawMessage        `json:"default_reasoning_level"`
		Reasoning          *openAIReasoningObj    `json:"reasoning"`
		TopProvider        *openAITopProviderObj  `json:"top_provider"`
		Architecture       *openAIArchitectureObj `json:"architecture"`
	} `json:"data"`
}

// geminiModelsResp models the payload returned by native Gemini GET /models endpoints.
// geminiModelsResp 对应原生 Gemini GET /models 接口的响应结构。
type geminiModelsResp struct {
	Models []struct {
		Name                       string   `json:"name"`
		DisplayName                string   `json:"displayName"`
		InputTokenLimit            int      `json:"inputTokenLimit"`
		OutputTokenLimit           int      `json:"outputTokenLimit"`
		SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		Thinking                   *bool    `json:"thinking"`
	} `json:"models"`
}

// catalogEntry holds one TTL-scoped slice of cached ModelInfo records.
// catalogEntry 保存带过期时间的单组缓存模型列表。
type catalogEntry struct {
	models    []ModelInfo
	expiresAt time.Time
}

// CatalogCache caches discovered model slices per backend key with an explicit TTL.
// CatalogCache 按后端键缓存已发现的模型列表，避免频繁重复请求远端目录。
type CatalogCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	entries map[string]catalogEntry
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewCatalogCache creates a TTL cache for model discovery results.
// NewCatalogCache 创建一个带有效期的模型目录缓存（ttl<=0 时默认 5 分钟）。
func NewCatalogCache(ttl time.Duration) *CatalogCache {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &CatalogCache{
		ttl:     ttl,
		entries: make(map[string]catalogEntry),
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Lookup returns a defensive copy of cached models for key when still fresh.
// Lookup 在缓存未过期时返回对应后端模型列表的安全拷贝。
func (c *CatalogCache) Lookup(key string) ([]ModelInfo, bool) {
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()

	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	out := make([]ModelInfo, len(entry.models))
	copy(out, entry.models)
	return out, true
}

// Set stores a defensive copy of models under key until the cache TTL elapses.
// Set 将模型列表的安全拷贝写入缓存并刷新过期时间。
func (c *CatalogCache) Set(key string, models []ModelInfo) {
	copied := make([]ModelInfo, len(models))
	copy(copied, models)

	c.mu.Lock()
	c.entries[key] = catalogEntry{
		models:    copied,
		expiresAt: time.Now().Add(c.ttl),
	}
	c.mu.Unlock()
}

// Invalidate drops cached entries for key (or all entries if key is empty).
// Invalidate 清除指定键的缓存条目；若 key 为空则清空全部缓存。
func (c *CatalogCache) Invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if key == "" {
		clear(c.entries)
		return
	}
	delete(c.entries, key)
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// LookupBuiltinSpec resolves capability metadata for nativeID, checking the online-synced local cache first
// and falling back to embedded model_specs.json. Tolerates vendor prefixes, date/speed suffixes, and dot/hyphen variants.
// LookupBuiltinSpec 优先查询在线同步的本地规格缓存，未命中再回退内置 model_specs.json；自动兼容厂商前缀、日期/速度后缀与点/短横线变体。
func LookupBuiltinSpec(nativeID string) (BuiltinSpec, bool) {
	candidates := specLookupKeys(nativeID)
	if len(candidates) == 0 {
		return BuiltinSpec{}, false
	}

	remoteSpecsMu.RLock()
	if len(remoteSpecsMap) > 0 {
		for _, k := range candidates {
			if spec, ok := remoteSpecsMap[k]; ok {
				remoteSpecsMu.RUnlock()
				return spec, true
			}
		}
	}
	remoteSpecsMu.RUnlock()

	specs := loadBuiltinSpecs()
	for _, k := range candidates {
		if spec, ok := specs[k]; ok {
			return spec, true
		}
	}

	// Conservative prefix fallback for version-tagged catalog slugs (e.g. "qwen3.8-max" -> "qwen3.8-max-0902").
	if spec, ok := lookupRemotePrefixSpec(candidates); ok {
		return spec, true
	}
	return BuiltinSpec{}, false
}

// LoadSpecCache loads a previously synced model-specs-cache.json from disk into memory without touching the network.
// LoadSpecCache 从本地磁盘加载已缓存的在线模型规格文件到内存（纯本地 I/O，不发起网络请求）。
func LoadSpecCache(cachePath string) (time.Time, int, error) {
	if strings.TrimSpace(cachePath) == "" {
		return time.Time{}, 0, nil
	}
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		if os.IsNotExist(err) {
			return time.Time{}, 0, nil
		}
		return time.Time{}, 0, err
	}
	var file remoteSpecsCacheFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return time.Time{}, 0, err
	}
	if len(file.Models) == 0 {
		return time.Time{}, 0, nil
	}

	normalized := make(map[string]BuiltinSpec, len(file.Models))
	for k, v := range file.Models {
		nk := strings.ToLower(strings.TrimSpace(k))
		if nk != "" {
			normalized[nk] = v
		}
	}
	updatedAt := time.Unix(file.UpdatedAt, 0).UTC()

	remoteSpecsMu.Lock()
	remoteSpecsMap = normalized
	remoteSpecsUpdatedAt = updatedAt
	remoteSpecsMu.Unlock()
	return updatedAt, len(normalized), nil
}

// ClearRemoteSpecCache clears the in-memory synced spec overlay (primarily for isolated tests).
// ClearRemoteSpecCache 清空内存中的在线规格缓存覆盖层（供隔离单元测试使用）。
func ClearRemoteSpecCache() {
	remoteSpecsMu.Lock()
	remoteSpecsMap = nil
	remoteSpecsUpdatedAt = time.Time{}
	remoteSpecsMu.Unlock()
}

// SyncRemoteSpecs fetches public model metadata (context window, max output, real supported thinking levels)
// from sourceURL when the local cache at cachePath is missing or older than ttl, updates memory, and writes atomically.
// SyncRemoteSpecs 在本地缓存缺失或超过 ttl 时，从免鉴权公开目录拉取模型窗口与真实思考档位，更新内存并原子落盘缓存。
func SyncRemoteSpecs(
	ctx context.Context,
	client *HTTPClient,
	sourceURL string,
	cachePath string,
	ttl time.Duration,
	force bool,
) (int, bool, error) {
	if ttl <= 0 {
		ttl = DefaultSpecCacheTTL
	}
	if strings.TrimSpace(sourceURL) == "" {
		sourceURL = DefaultRemoteSpecsURL
	}

	// Ensure any existing disk cache is loaded first so TTL checks avoid redundant downloads.
	remoteSpecsMu.RLock()
	loadedAt := remoteSpecsUpdatedAt
	loadedCount := len(remoteSpecsMap)
	remoteSpecsMu.RUnlock()

	if loadedCount == 0 && strings.TrimSpace(cachePath) != "" {
		if ts, count, err := LoadSpecCache(cachePath); err == nil && count > 0 {
			loadedAt = ts
			loadedCount = count
		}
	}
	if !force && loadedCount > 0 && !loadedAt.IsZero() && time.Since(loadedAt) < ttl {
		return loadedCount, false, nil
	}

	if client == nil {
		client = NewHTTPClient(HTTPConfig{IdleTimeout: 15 * time.Second})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", client.userAgent)

	resp, err := client.client.Do(req)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, false, fmt.Errorf("sync remote specs HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteSpecsBytes+1))
	if err != nil {
		return 0, false, err
	}
	if len(body) > maxRemoteSpecsBytes {
		return 0, false, fmt.Errorf("remote specs payload exceeds %d bytes", maxRemoteSpecsBytes)
	}

	var raw openAIModelsResp
	if err := json.Unmarshal(body, &raw); err != nil {
		return 0, false, fmt.Errorf("decode remote specs: %w", err)
	}

	specs := extractRemoteSpecs(raw)
	if len(specs) == 0 {
		return 0, false, fmt.Errorf("remote specs catalog returned 0 models")
	}

	now := time.Now().UTC()
	remoteSpecsMu.Lock()
	remoteSpecsMap = specs
	remoteSpecsUpdatedAt = now
	remoteSpecsMu.Unlock()

	if strings.TrimSpace(cachePath) != "" {
		_ = writeRemoteSpecCache(cachePath, remoteSpecsCacheFile{
			Version:   remoteSpecsCacheSchema,
			UpdatedAt: now.Unix(),
			Source:    sourceURL,
			Models:    specs,
		})
	}
	return len(specs), true, nil
}

// EnrichModelInfo merges missing capability fields from builtin model specs without overriding explicit values.
// EnrichModelInfo 用内置规格表补全缺失的能力字段，但绝不覆盖调用方已显式给出的配置。
func EnrichModelInfo(info ModelInfo) ModelInfo {
	spec, ok := LookupBuiltinSpec(info.NativeID)
	if !ok {
		return info
	}

	if info.Caps.ContextWindow == 0 && spec.ContextWindow > 0 {
		info.Caps.ContextWindow = spec.ContextWindow
		if info.Caps.ContextSource == "" {
			info.Caps.ContextSource = "catalog"
		}
	}
	if info.Caps.LongContextThreshold == 0 && spec.LongContextThreshold > 0 {
		info.Caps.LongContextThreshold = spec.LongContextThreshold
	}
	if info.Caps.MaxOutput == 0 && spec.MaxOutput > 0 {
		info.Caps.MaxOutput = spec.MaxOutput
	}
	if !info.Caps.Images && spec.Images {
		info.Caps.Images = true
	}
	if !info.Caps.PromptCache && spec.PromptCache {
		info.Caps.PromptCache = true
	}
	if len(info.Caps.Efforts) == 0 && len(spec.Efforts) > 0 {
		info.Caps.Efforts = parseEfforts(spec.Efforts)
	}
	if info.Caps.DefaultEffort == EffortDefault && spec.DefaultEffort != "" {
		info.Caps.DefaultEffort = NormalizeEffort(spec.DefaultEffort)
	}
	return info
}

// DiscoverOpenAIModels queries an OpenAI-compatible GET {baseURL}/models endpoint.
// DiscoverOpenAIModels 请求 OpenAI 兼容的 GET /models 接口并归整为去重排序后的模型清单。
func DiscoverOpenAIModels(
	ctx context.Context,
	client *HTTPClient,
	providerName string,
	baseURL string,
	headers http.Header,
) ([]DiscoveredModel, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/models"

	var resp openAIModelsResp
	if err := client.DoJSON(ctx, providerName, http.MethodGet, endpoint, headers, nil, &resp); err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(resp.Data))
	out := make([]DiscoveredModel, 0, len(resp.Data))
	for _, row := range resp.Data {
		id := firstNonEmptyText(row.ID, row.Model, row.Slug)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}

		display := firstNonEmptyText(row.DisplayName, row.DisplayNameCamel, row.Name, id)
		topCtx := 0
		topOut := 0
		if row.TopProvider != nil {
			topCtx = int(row.TopProvider.ContextLength)
			topOut = int(row.TopProvider.MaxCompletionTokens)
		}
		window := firstPositiveInt(int(row.ContextWindow), int(row.ContextWindowC), int(row.ContextLength), int(row.MaxContextWindow), topCtx)
		maxOutput := firstPositiveInt(int(row.MaxOutput), int(row.MaxOutputCamel), int(row.MaxCompletion), topOut)

		images := false
		if row.SupportsImages != nil {
			images = *row.SupportsImages
		} else {
			var archMods json.RawMessage
			if row.Architecture != nil {
				archMods = row.Architecture.InputModalities
			}
			images = RawModalitiesContain(row.Modalities, "image") ||
				RawModalitiesContain(row.ModalitiesCamel, "image") ||
				RawModalitiesContain(archMods, "image")
		}

		tools := true
		if row.SupportsTools != nil {
			tools = *row.SupportsTools
		}

		reasoningSupported := row.SupportsReasoning
		if reasoningSupported == nil {
			reasoningSupported = row.SupportsReasoningC
		}

		var nestedEfforts, nestedDefault json.RawMessage
		if row.Reasoning != nil {
			nestedEfforts = row.Reasoning.SupportedEfforts
			nestedDefault = row.Reasoning.DefaultEffort
		}

		var efforts []Effort
		if reasoningSupported == nil || *reasoningSupported {
			efforts = sortEffortsAsc(firstParsedEfforts(row.Efforts, row.EffortsCamel, row.SupportedLevels, row.SupportedEfforts, nestedEfforts))
		}

		defEffort := EffortDefault
		if reasoningSupported == nil || *reasoningSupported {
			defEffort = firstParsedSingleEffort(row.DefaultEffort, row.DefaultEffortCamel, row.DefaultLevel, nestedDefault)
		}

		out = append(out, DiscoveredModel{
			ID:                 id,
			DisplayName:        display,
			APIBackend:         strings.ToLower(firstNonEmptyText(row.APIBackend, row.APIBackendCamel, row.Backend)),
			ContextWindow:      window,
			MaxOutput:          maxOutput,
			Images:             images,
			Tools:              tools,
			ReasoningSupported: reasoningSupported,
			Efforts:            efforts,
			DefaultEffort:      defEffort,
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// DiscoverGeminiModels queries the native Gemini Developer API GET {baseURL}/models endpoint.
// DiscoverGeminiModels 请求原生 Gemini GET /models 接口并筛选支持内容生成的模型清单。
func DiscoverGeminiModels(
	ctx context.Context,
	client *HTTPClient,
	providerName string,
	baseURL string,
	headers http.Header,
) ([]DiscoveredModel, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/models"

	var resp geminiModelsResp
	if err := client.DoJSON(ctx, providerName, http.MethodGet, endpoint, headers, nil, &resp); err != nil {
		return nil, err
	}

	out := make([]DiscoveredModel, 0, len(resp.Models))
	for _, row := range resp.Models {
		if !containsFold(row.SupportedGenerationMethods, "generateContent") &&
			!containsFold(row.SupportedGenerationMethods, "streamGenerateContent") {
			continue
		}
		id := strings.TrimPrefix(strings.TrimSpace(row.Name), "models/")
		if id == "" {
			continue
		}
		display := strings.TrimSpace(row.DisplayName)
		if display == "" {
			display = id
		}

		out = append(out, DiscoveredModel{
			ID:                 id,
			DisplayName:        display,
			ContextWindow:      row.InputTokenLimit,
			MaxOutput:          row.OutputTokenLimit,
			Images:             true,
			Tools:              true,
			ReasoningSupported: row.Thinking,
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// loadBuiltinSpecs lazily parses the embedded model_specs.json table once.
// loadBuiltinSpecs 惰性解析一次内嵌的 model_specs.json 规格表。
func loadBuiltinSpecs() map[string]BuiltinSpec {
	builtinSpecsOnce.Do(func() {
		var file builtinSpecsFile
		if err := json.Unmarshal(builtinSpecsJSON, &file); err != nil || file.Models == nil {
			builtinSpecsMap = make(map[string]BuiltinSpec)
			return
		}
		normalized := make(map[string]BuiltinSpec, len(file.Models))
		for k, v := range file.Models {
			normalized[strings.ToLower(strings.TrimSpace(k))] = v
		}
		builtinSpecsMap = normalized
	})
	return builtinSpecsMap
}

// normalizeSpecKey strips vendor namespace prefixes (e.g. "models/" or "openai/") and lowercases the model ID.
// normalizeSpecKey 去除厂商命名空间前缀并将模型 ID 转为小写。
func normalizeSpecKey(nativeID string) string {
	key := strings.ToLower(strings.TrimSpace(nativeID))
	key = strings.TrimPrefix(key, "models/")
	if idx := strings.LastIndex(key, "/"); idx >= 0 {
		key = key[idx+1:]
	}
	return key
}

// specLookupKeys expands nativeID into ordered lookup candidates covering date/speed suffixes, -latest, and dot/hyphen forms.
// specLookupKeys 为模型 ID 生成按优先级排列的查找键集合（兼容日期后缀、-fast/-ultrafast、-latest 及小数点/短横线写法）。
func specLookupKeys(nativeID string) []string {
	key := normalizeSpecKey(nativeID)
	if key == "" {
		return nil
	}
	seen := make(map[string]struct{}, 8)
	var out []string
	add := func(k string) {
		if k == "" {
			return
		}
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}

	addVariants := func(k string) {
		add(k)
		// Bridge Anthropic hyphenated version IDs ("claude-sonnet-4-6") with OpenRouter dotted IDs ("claude-sonnet-4.6").
		if dotted := hyphenVersionToDot(k); dotted != k {
			add(dotted)
		}
		if dashed := strings.ReplaceAll(k, ".", "-"); dashed != k {
			add(dashed)
		}
	}

	addWithTrims := func(base string) {
		addVariants(base)
		if trimmed := dateSuffixPattern.ReplaceAllString(base, ""); trimmed != base {
			addVariants(trimmed)
			if noLatest := strings.TrimSuffix(trimmed, "-latest"); noLatest != trimmed {
				addVariants(noLatest)
			}
		} else if noLatest := strings.TrimSuffix(base, "-latest"); noLatest != base {
			addVariants(noLatest)
		}
	}

	addWithTrims(key)
	for _, suffix := range []string{"-ultrafast", "-fast"} {
		if stripped := strings.TrimSuffix(key, suffix); stripped != key && stripped != "" {
			addWithTrims(stripped)
		}
	}
	return out
}

// lookupRemotePrefixSpec matches catalog keys sharing a multi-segment prefix ("<key>-...") only when
// every matching remote spec with a context window agrees on the exact same window size.
// lookupRemotePrefixSpec 对未精确命中的多段模型 ID 按 "<key>-" 前缀兜底匹配，仅在全部命中的上下文窗口完全一致时采用（杜绝错配）。
func lookupRemotePrefixSpec(candidates []string) (BuiltinSpec, bool) {
	remoteSpecsMu.RLock()
	defer remoteSpecsMu.RUnlock()
	if len(remoteSpecsMap) == 0 {
		return BuiltinSpec{}, false
	}
	for _, cand := range candidates {
		if !strings.Contains(cand, "-") {
			continue
		}
		prefix := cand + "-"
		var bestKey string
		var bestSpec BuiltinSpec
		agreedWindow := 0
		conflict := false
		for k, sp := range remoteSpecsMap {
			if !strings.HasPrefix(k, prefix) || sp.ContextWindow <= 0 {
				continue
			}
			if agreedWindow == 0 {
				agreedWindow = sp.ContextWindow
			} else if agreedWindow != sp.ContextWindow {
				conflict = true
				break
			}
			if bestKey == "" || len(k) < len(bestKey) || (len(k) == len(bestKey) && k < bestKey) {
				bestKey = k
				bestSpec = sp
			}
		}
		if !conflict && bestKey != "" {
			return bestSpec, true
		}
	}
	return BuiltinSpec{}, false
}

// hyphenVersionToDot converts trailing "-<digit>-<digit>" segments (e.g. "claude-opus-4-6") to "-<digit>.<digit>".
// hyphenVersionToDot 将末尾的 "-数字-数字" 版本段（如 claude-opus-4-6）转换为 "-数字.数字" 以匹配公开目录命名。
func hyphenVersionToDot(id string) string {
	parts := strings.Split(id, "-")
	if len(parts) < 3 {
		return id
	}
	a, b := parts[len(parts)-2], parts[len(parts)-1]
	if len(a) == 1 && len(b) == 1 && a[0] >= '0' && a[0] <= '9' && b[0] >= '0' && b[0] <= '9' {
		parts[len(parts)-2] = a + "." + b
		return strings.Join(parts[:len(parts)-1], "-")
	}
	return id
}

// extractRemoteSpecs converts an OpenRouter/OpenAI public models payload into a normalized BuiltinSpec lookup map.
// Variant entries with ":batch" / ":free" / ":exacto" / ":extended" suffixes are skipped in favor of canonical IDs.
// extractRemoteSpecs 将公开模型目录响应归整为按标准化模型 ID 索引的 BuiltinSpec 映射（跳过 :batch/:free 等衍生后缀）。
func extractRemoteSpecs(resp openAIModelsResp) map[string]BuiltinSpec {
	out := make(map[string]BuiltinSpec, len(resp.Data))
	for _, row := range resp.Data {
		rawID := firstNonEmptyText(row.ID, row.Model, row.Slug)
		if rawID == "" || strings.Contains(rawID, ":") || strings.HasPrefix(strings.ToLower(rawID), "openrouter/") {
			continue
		}
		key := normalizeSpecKey(rawID)
		if key == "" {
			continue
		}
		topCtx := 0
		topOut := 0
		if row.TopProvider != nil {
			topCtx = int(row.TopProvider.ContextLength)
			topOut = int(row.TopProvider.MaxCompletionTokens)
		}
		window := firstPositiveInt(int(row.ContextWindow), int(row.ContextWindowC), int(row.ContextLength), int(row.MaxContextWindow), topCtx)
		maxOut := firstPositiveInt(int(row.MaxOutput), int(row.MaxOutputCamel), int(row.MaxCompletion), topOut)

		var archMods json.RawMessage
		if row.Architecture != nil {
			archMods = row.Architecture.InputModalities
		}
		images := false
		if row.SupportsImages != nil {
			images = *row.SupportsImages
		} else {
			images = RawModalitiesContain(row.Modalities, "image") ||
				RawModalitiesContain(row.ModalitiesCamel, "image") ||
				RawModalitiesContain(archMods, "image")
		}

		var nestedEfforts, nestedDefault json.RawMessage
		if row.Reasoning != nil {
			nestedEfforts = row.Reasoning.SupportedEfforts
			nestedDefault = row.Reasoning.DefaultEffort
		}
		efforts := sortEffortsAsc(firstParsedEfforts(row.Efforts, row.EffortsCamel, row.SupportedLevels, row.SupportedEfforts, nestedEfforts))
		defEffort := firstParsedSingleEffort(row.DefaultEffort, row.DefaultEffortCamel, row.DefaultLevel, nestedDefault)
		if len(efforts) > 0 && defEffort != EffortDefault {
			defEffort = ClampEffort(defEffort, efforts)
		}

		effortStrings := make([]string, 0, len(efforts))
		for _, e := range efforts {
			effortStrings = append(effortStrings, string(e))
		}

		spec := BuiltinSpec{
			ContextWindow: window,
			MaxOutput:     maxOut,
			Images:        images,
			Efforts:       effortStrings,
			DefaultEffort: string(defEffort),
		}

		// Preserve existing curated fields (e.g., longContextThreshold, promptCache) when present in builtin table.
		if builtin, ok := loadBuiltinSpecs()[key]; ok {
			if spec.ContextWindow == 0 {
				spec.ContextWindow = builtin.ContextWindow
			}
			if spec.LongContextThreshold == 0 {
				spec.LongContextThreshold = builtin.LongContextThreshold
			}
			if spec.MaxOutput == 0 {
				spec.MaxOutput = builtin.MaxOutput
			}
			if !spec.PromptCache {
				spec.PromptCache = builtin.PromptCache
			}
			if len(spec.Efforts) == 0 && len(builtin.Efforts) > 0 {
				spec.Efforts = builtin.Efforts
				if spec.DefaultEffort == "" {
					spec.DefaultEffort = builtin.DefaultEffort
				}
			}
		}

		// Prefer entries with richer effort metadata if two vendor prefixes share the same bare model key.
		if existing, exists := out[key]; exists && len(existing.Efforts) > len(spec.Efforts) {
			continue
		}
		out[key] = spec
	}
	return out
}

// sortEffortsAsc orders canonical Effort slices from lowest intensity (off) to highest (max).
// sortEffortsAsc 按思考强度从低到高（off -> max）对标准 Effort 切片排序。
func sortEffortsAsc(efforts []Effort) []Effort {
	if len(efforts) <= 1 {
		return efforts
	}
	out := make([]Effort, len(efforts))
	copy(out, efforts)
	sort.Slice(out, func(i, j int) bool {
		return effortRank(out[i]) < effortRank(out[j])
	})
	return out
}

// writeRemoteSpecCache atomically persists the synced remote model spec catalog to disk.
// writeRemoteSpecCache 将在线同步的模型规格表通过临时文件原子写入本地缓存路径。
func writeRemoteSpecCache(cachePath string, file remoteSpecsCacheFile) error {
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(file)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", cachePath, time.Now().UnixNano())
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, cachePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// parseEfforts converts raw effort string slices into deduplicated canonical Effort values.
// parseEfforts 将原始思考档位字符串切片转换为去重后的标准 Effort 切片。
func parseEfforts(raw []string) []Effort {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[Effort]struct{}, len(raw))
	out := make([]Effort, 0, len(raw))
	for _, s := range raw {
		e := NormalizeEffort(s)
		if e == EffortDefault {
			continue
		}
		if _, dup := seen[e]; dup {
			continue
		}
		seen[e] = struct{}{}
		out = append(out, e)
	}
	return out
}

// ParseRawEfforts decodes reasoning effort lists from string arrays, object arrays, or object maps.
// ParseRawEfforts 兼容解析字符串数组、对象数组（如 xAI/OpenAI 档位对象）或键值映射格式的思考档位列表。
func ParseRawEfforts(raw json.RawMessage) []Effort {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}

	var items []json.RawMessage
	if json.Unmarshal(raw, &items) == nil {
		seen := make(map[Effort]struct{}, len(items))
		out := make([]Effort, 0, len(items))
		for _, item := range items {
			e := ParseRawSingleEffort(item)
			if e == EffortDefault {
				continue
			}
			if _, dup := seen[e]; dup {
				continue
			}
			seen[e] = struct{}{}
			out = append(out, e)
		}
		return out
	}

	var objMap map[string]json.RawMessage
	if json.Unmarshal(raw, &objMap) == nil && len(objMap) > 0 {
		keys := make([]string, 0, len(objMap))
		for k := range objMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return parseEfforts(keys)
	}
	return nil
}

// ParseRawSingleEffort extracts one canonical Effort from either a JSON string or an effort descriptor object.
// ParseRawSingleEffort 从单个 JSON 字符串或档位描述对象中提取标准 Effort 枚举值。
func ParseRawSingleEffort(raw json.RawMessage) Effort {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return EffortDefault
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return NormalizeEffort(str)
	}
	var obj struct {
		Effort          string `json:"effort"`
		ReasoningEffort string `json:"reasoning_effort"`
		ReasoningCamel  string `json:"reasoningEffort"`
		Level           string `json:"level"`
		ID              string `json:"id"`
		Name            string `json:"name"`
		Value           string `json:"value"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return NormalizeEffort(firstNonEmptyText(
			obj.Effort,
			obj.ReasoningEffort,
			obj.ReasoningCamel,
			obj.Level,
			obj.ID,
			obj.Name,
			obj.Value,
		))
	}
	return EffortDefault
}

// RawModalitiesContain reports whether a JSON array of modality strings or objects contains want.
// RawModalitiesContain 兼容字符串数组与对象数组，判断输入模态列表是否包含目标模态（如 "image"）。
func RawModalitiesContain(raw json.RawMessage, want string) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, item := range items {
		var str string
		if json.Unmarshal(item, &str) == nil {
			if strings.EqualFold(strings.TrimSpace(str), want) {
				return true
			}
			continue
		}
		var obj struct {
			Type     string `json:"type"`
			Modality string `json:"modality"`
			ID       string `json:"id"`
			Name     string `json:"name"`
			Value    string `json:"value"`
		}
		if json.Unmarshal(item, &obj) == nil {
			for _, candidate := range []string{obj.Type, obj.Modality, obj.ID, obj.Name, obj.Value} {
				if strings.EqualFold(strings.TrimSpace(candidate), want) {
					return true
				}
			}
		}
	}
	return false
}

// firstParsedEfforts returns the first non-empty Effort slice decoded across candidate JSON fields.
// firstParsedEfforts 依次尝试解析多个候选 JSON 字段并返回首个非空的 Effort 列表。
func firstParsedEfforts(candidates ...json.RawMessage) []Effort {
	for _, raw := range candidates {
		if efforts := ParseRawEfforts(raw); len(efforts) > 0 {
			return efforts
		}
	}
	return nil
}

// firstParsedSingleEffort returns the first valid Effort decoded across candidate JSON fields.
// firstParsedSingleEffort 依次尝试解析多个候选 JSON 字段并返回首个有效的默认 Effort。
func firstParsedSingleEffort(candidates ...json.RawMessage) Effort {
	for _, raw := range candidates {
		if effort := ParseRawSingleEffort(raw); effort != EffortDefault {
			return effort
		}
	}
	return EffortDefault
}

// firstNonEmptyText returns the first trimmed non-empty string among values.
// firstNonEmptyText 返回候选字符串中第一个去空白后非空的值。
func firstNonEmptyText(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// firstPositiveInt returns the first positive integer among values, or 0 if none.
// firstPositiveInt 返回候选整数中第一个大于 0 的值；若全部非正则返回 0。
func firstPositiveInt(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// ClampEffort snaps target onto the closest supported Effort in canonical intensity order.
// ClampEffort 按强度顺序将目标思考档位吸附到该模型真实支持的最近档位（绝不返回模型不支持的档位）。
func ClampEffort(target Effort, supported []Effort) Effort {
	if target == EffortDefault || len(supported) == 0 {
		return EffortDefault
	}
	for _, s := range supported {
		if s == target {
			return target
		}
	}
	targetRank := effortRank(target)
	best := supported[0]
	bestDist := absInt(effortRank(best) - targetRank)
	for _, s := range supported[1:] {
		r := effortRank(s)
		d := absInt(r - targetRank)
		if d < bestDist || (d == bestDist && r < effortRank(best)) {
			best = s
			bestDist = d
		}
	}
	return best
}

// ParseEfforts converts raw effort string slices into deduplicated canonical Effort values.
// ParseEfforts 将原始思考档位字符串切片转换为去重后的标准 Effort 切片。
func ParseEfforts(raw []string) []Effort {
	return parseEfforts(raw)
}

// effortRank assigns a monotonic intensity order across canonical Effort constants.
// effortRank 为标准思考强度常量分配单调递增序号，用于就近吸附。
func effortRank(e Effort) int {
	switch e {
	case EffortOff:
		return 0
	case EffortMinimal:
		return 1
	case EffortLow:
		return 2
	case EffortMedium:
		return 3
	case EffortHigh:
		return 4
	case EffortXHigh:
		return 5
	case EffortMax:
		return 6
	default:
		return -1
	}
}

// absInt returns the non-negative magnitude of n.
// absInt 返回整数 n 的绝对值。
func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// containsFold reports whether items contains want using case-insensitive comparison.
// containsFold 不区分大小写地判断字符串切片中是否包含目标值。
func containsFold(items []string, want string) bool {
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), want) {
			return true
		}
	}
	return false
}

//endregion -----------------------------------------------------------------
