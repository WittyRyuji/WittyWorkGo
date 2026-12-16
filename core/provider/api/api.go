/*
    WITTYCODE APPLICATION

	BYOK API provider backend supporting OpenAI, Chat, Anthropic, Bedrock, and Gemini

    File    : core/provider/api/api.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:20
	Note	: Implements provider.StreamBackend and delegates wire framing to core/provider/wire.
*/

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"wittycode/core/provider"
	"wittycode/core/provider/wire"
)

// region Constants ---------------------------------------------------------

// RouteKind identifies which wire protocol an API model entry uses.
// RouteKind 标识一条 API 模型配置所使用的底层线协议类型。
type RouteKind string

// Supported BYOK API route kinds matching models.json "provider" values.
// models.json 中 "provider" 字段支持的五种 BYOK 协议路由常量。
const (
	// RouteOpenAI targets OpenAI Responses API (also used for BYOK xAI Grok API keys).
	// RouteOpenAI 对应 OpenAI Responses 协议（BYOK 方式的 xAI Grok API Key 同样走此路由）。
	RouteOpenAI RouteKind = "openai"
	// RouteChat targets generic OpenAI-compatible Chat Completions endpoints.
	// RouteChat 对应通用 OpenAI 兼容 Chat Completions 协议（DeepSeek、Qwen、OpenRouter 等）。
	RouteChat RouteKind = "generic-chat-completion-api"
	// RouteAnthropic targets native Anthropic Messages endpoints.
	// RouteAnthropic 对应原生 Anthropic Messages 协议。
	RouteAnthropic RouteKind = "anthropic"
	// RouteBedrock targets AWS Bedrock Converse Stream with SigV4 or Bearer authentication.
	// RouteBedrock 对应 AWS Bedrock Converse Stream 协议（支持 SigV4 签名与 Bearer 密钥）。
	RouteBedrock RouteKind = "bedrock-converse"
	// RouteGemini targets native Google Gemini Developer REST/SSE endpoints.
	// RouteGemini 对应原生 Google Gemini Developer REST/SSE 协议。
	RouteGemini RouteKind = "gemini"
)

// Default settings applied when a BYOK model entry omits optional values.
// BYOK 模型条目未显式配置可选字段时使用的默认值常量。
const (
	defaultAnthropicThinking = 8192
	secretPurposeAPIKey      = "wittycode:api-key"
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Config configures a BYOK API backend instance.
// Config 配置 BYOK API 后端实例的文件路径、HTTP 客户端、加密盒与环境查询函数。
type Config struct {
	ModelsFile  string
	SidecarFile string
	HTTP        *provider.HTTPClient
	SecretBox   *provider.SecretBox
	EnvLookup   func(string) (string, bool)
	AWSHome     string
	Now         func() time.Time
}

// BedrockConfig holds the parsed AWS Bedrock section from one models.json entry.
// BedrockConfig 保存 models.json 条目中解析出的 AWS Bedrock 专属配置。
type BedrockConfig struct {
	AuthMethod      string
	AWSRegion       string
	AWSProfile      string
	BedrockBaseURL  string
	RequestMetadata map[string]string
}

// ModelEntry is one resolved, executable BYOK model loaded from models.json.
// ModelEntry 表示从 models.json 加载并解析完毕的单条可执行 BYOK 模型配置。
type ModelEntry struct {
	ID                string
	CustomID          string
	NativeModel       string
	DisplayName       string
	ProviderID        string
	ProviderName      string
	Kind              RouteKind
	BaseURL           string
	APIKeyRaw         string
	SealedKey         string
	SealedKeys        []SealedKeySlot
	SelectedKeyIndex  int
	BearerAuth        bool
	MaxContextLimit   int
	MaxOutputTokens   int
	Efforts           []provider.Effort
	DefaultEffort     provider.Effort
	SupportsImages    bool
	EnableThinking    bool
	ThinkingMaxTokens int
	ExtraHeaders      map[string]string
	ExtraArgs         json.RawMessage
	ReasoningArgs     map[string]json.RawMessage
	Bedrock           *BedrockConfig
}

// SealedKeySlot pairs an optional user label with one SecretBox-sealed API key ciphertext.
// SealedKeySlot 保存单个命名 API Key 槽位的标签及其 SecretBox 密文。
type SealedKeySlot struct {
	Name       string `json:"name"`
	Ciphertext string `json:"ciphertext"`
}

// ProviderEntry groups related BYOK models sharing the same protocol kind and endpoint.
// ProviderEntry 按协议类型与接口地址归组展示一组 BYOK 模型。
type ProviderEntry struct {
	ID      string
	Name    string
	Kind    RouteKind
	BaseURL string
	Region  string
	Models  []ModelEntry
}

// Client implements provider.StreamBackend for all BYOK API providers defined in models.json.
// Client 为 models.json 中配置的全部 BYOK API 后端实现 provider.StreamBackend。
type Client struct {
	modelsFile  string
	sidecarFile string
	httpClient  *provider.HTTPClient
	secretBox   *provider.SecretBox
	envLookup   func(string) (string, bool)
	awsHome     string
	nowFn       func() time.Time

	mu            sync.RWMutex
	modelsMTime   time.Time
	sidecarMTime  time.Time
	cachedEntries []ModelEntry
	cachedGroups  []ProviderEntry
	loadedOnce    bool
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// New constructs a BYOK API Client backed by models.json and core/provider/wire.
// New 创建由 models.json 驱动、底层复用 core/provider/wire 的 BYOK API 后端客户端。
func New(cfg Config) *Client {
	httpClient := cfg.HTTP
	if httpClient == nil {
		httpClient = provider.NewHTTPClient(provider.HTTPConfig{})
	}
	envLookup := cfg.EnvLookup
	if envLookup == nil {
		envLookup = os.LookupEnv
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Client{
		modelsFile:  cfg.ModelsFile,
		sidecarFile: cfg.SidecarFile,
		httpClient:  httpClient,
		secretBox:   cfg.SecretBox,
		envLookup:   envLookup,
		awsHome:     cfg.AWSHome,
		nowFn:       nowFn,
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Models returns all usable BYOK models configured in models.json enriched with built-in capability specs.
// Models 返回 models.json 中所有可用 BYOK 模型，并结合内置规格表补全上下文窗口与输出上限。
func (c *Client) Models(_ context.Context) ([]provider.ModelInfo, error) {
	entries, _, err := c.snapshot()
	if err != nil {
		return nil, err
	}

	out := make([]provider.ModelInfo, 0, len(entries))
	for _, entry := range entries {
		var efforts []provider.Effort
		var defEffort provider.Effort
		if len(entry.Efforts) > 0 {
			efforts = append([]provider.Effort(nil), entry.Efforts...)
			if entry.DefaultEffort != provider.EffortDefault {
				defEffort = provider.ClampEffort(entry.DefaultEffort, efforts)
			} else {
				defEffort = efforts[0]
			}
		} else {
			efforts, defEffort = ResolveModelEfforts(entry.Kind, entry.BaseURL, entry.NativeModel, entry.DefaultEffort, entry.EnableThinking)
		}
		info := provider.EnrichModelInfo(provider.ModelInfo{
			ID:           entry.ID,
			NativeID:     entry.NativeModel,
			DisplayName:  entry.DisplayName,
			ProviderID:   entry.ProviderID,
			ProviderName: entry.ProviderName,
			Kind:         provider.BackendAPI,
			Caps: provider.Capabilities{
				ContextWindow: entry.MaxContextLimit,
				MaxOutput:     entry.MaxOutputTokens,
				Images:        entry.SupportsImages,
				Tools:         true,
				PromptCache:   entry.Kind == RouteAnthropic || entry.Kind == RouteBedrock,
				Efforts:       efforts,
				DefaultEffort: defEffort,
			},
		})
		// Respect explicit reasoning=off/disabled rows instead of letting builtin enrichment re-enable efforts.
		if len(efforts) == 0 {
			info.Caps.Efforts = nil
			info.Caps.DefaultEffort = provider.EffortDefault
		}
		out = append(out, info)
	}
	return out, nil
}

// Providers returns the grouped provider catalog loaded from models.json and providers.json.
// Providers 返回按协议与地址归组后的 Provider 列表供设置页使用。
func (c *Client) Providers() ([]ProviderEntry, error) {
	_, groups, err := c.snapshot()
	if err != nil {
		return nil, err
	}
	copied := make([]ProviderEntry, len(groups))
	copy(copied, groups)
	return copied, nil
}

// Stream resolves the requested BYOK model and executes streaming inference over the matching wire codec.
// Stream 查找目标 BYOK 模型配置、展开凭据与请求头，并分发到对应的 wire 流式协议实现。
func (c *Client) Stream(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
	if emit == nil {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "api", Message: "emit callback is required"}
	}
	entry, err := c.lookupModel(req.ModelID)
	if err != nil {
		return err
	}

	expandedHeaders, err := c.expandHeaders(entry.ExtraHeaders)
	if err != nil {
		return err
	}

	effectiveEffort := req.Effort
	if effectiveEffort == provider.EffortDefault {
		effectiveEffort = entry.DefaultEffort
	}
	if len(entry.Efforts) > 0 {
		if effectiveEffort == provider.EffortDefault {
			effectiveEffort = entry.Efforts[0]
		} else {
			effectiveEffort = provider.ClampEffort(effectiveEffort, entry.Efforts)
		}
	} else if effectiveEffort != provider.EffortDefault {
		_, effectiveEffort = ResolveModelEfforts(entry.Kind, entry.BaseURL, entry.NativeModel, effectiveEffort, entry.EnableThinking)
	}
	req.Effort = effectiveEffort

	mergedExtra, err := mergeReasoningAndExtraArgs(entry.ReasoningArgs, entry.ExtraArgs, effectiveEffort)
	if err != nil {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: string(entry.Kind), Message: err.Error(), Cause: err}
	}

	if entry.Kind == RouteBedrock || entry.Bedrock != nil {
		return c.streamBedrock(ctx, entry, expandedHeaders, req, emit)
	}

	apiKey, err := c.resolveEntryKey(entry)
	if err != nil {
		return err
	}

	headers := make(http.Header)
	for k, v := range expandedHeaders {
		headers.Set(k, v)
	}

	baseURL := entry.BaseURL
	effective := effectiveRoute(entry.Kind, baseURL)
	switch effective {
	case RouteOpenAI:
		if apiKey != "" && headers.Get("Authorization") == "" {
			headers.Set("Authorization", "Bearer "+apiKey)
		}
		return wire.StreamResponses(ctx, c.httpClient, c.wireOptions(entry, baseURL, headers, mergedExtra), req, emit)

	case RouteChat:
		if apiKey != "" && headers.Get("Authorization") == "" {
			headers.Set("Authorization", "Bearer "+apiKey)
		}
		return wire.StreamChat(ctx, c.httpClient, c.wireOptions(entry, baseURL, headers, mergedExtra), req, emit)

	case RouteAnthropic:
		if apiKey != "" {
			if entry.BearerAuth {
				if headers.Get("Authorization") == "" {
					headers.Set("Authorization", "Bearer "+apiKey)
				}
			} else if headers.Get("x-api-key") == "" {
				headers.Set("x-api-key", apiKey)
			}
		}
		return wire.StreamAnthropic(ctx, c.httpClient, c.wireOptions(entry, baseURL, headers, mergedExtra), req, emit)

	case RouteGemini:
		baseURL = wire.NormalizeGeminiBaseURL(baseURL)
		if apiKey != "" && headers.Get("x-goog-api-key") == "" {
			headers.Set("x-goog-api-key", apiKey)
		}
		return wire.StreamGemini(ctx, c.httpClient, c.wireOptions(entry, baseURL, headers, mergedExtra), req, emit)

	default:
		return &provider.Error{
			Kind:     provider.ErrInvalidRequest,
			Provider: "api",
			Message:  fmt.Sprintf("unsupported api route kind %q", entry.Kind),
		}
	}
}

// Discover queries the configured endpoint's GET /models API for available model IDs without extra probes.
// Discover 直接请求目标接口标准的 GET /models 拉取可用模型清单，不做额外探针、不伪造模型列表。
func (c *Client) Discover(
	ctx context.Context,
	kind RouteKind,
	baseURL string,
	apiKey string,
	extraHeaders map[string]string,
) ([]provider.ModelInfo, error) {
	effective := effectiveRoute(kind, baseURL)
	headers, err := c.buildProbeHeaders(effective, apiKey, extraHeaders)
	if err != nil {
		return nil, err
	}

	var discovered []provider.DiscoveredModel
	switch effective {
	case RouteGemini:
		discovered, err = provider.DiscoverGeminiModels(ctx, c.httpClient, "gemini", wire.NormalizeGeminiBaseURL(baseURL), headers)

	case RouteOpenAI, RouteChat, RouteAnthropic:
		discovered, err = provider.DiscoverOpenAIModels(ctx, c.httpClient, string(effective), modelsBaseURL(effective, baseURL), headers)

	default:
		return nil, &provider.Error{
			Kind:     provider.ErrInvalidRequest,
			Provider: string(kind),
			Message:  fmt.Sprintf("model discovery is not supported for route %q", kind),
		}
	}
	if err != nil {
		return nil, err
	}

	out := make([]provider.ModelInfo, 0, len(discovered))
	for _, dm := range discovered {
		ctxSource := ""
		if dm.ContextWindow > 0 {
			ctxSource = "server"
		}
		info := provider.EnrichModelInfo(provider.ModelInfo{
			ID:           "api:" + dm.ID,
			NativeID:     dm.ID,
			DisplayName:  dm.DisplayName,
			ProviderName: string(kind),
			Kind:         provider.BackendAPI,
			Caps: provider.Capabilities{
				ContextWindow: dm.ContextWindow,
				ContextSource: ctxSource,
				MaxOutput:     dm.MaxOutput,
				Images:        dm.Images,
				Tools:         dm.Tools,
				Efforts:       dm.Efforts,
				DefaultEffort: dm.DefaultEffort,
			},
		})
		if dm.ReasoningSupported != nil && !*dm.ReasoningSupported {
			info.Caps.Efforts = nil
			info.Caps.DefaultEffort = provider.EffortDefault
		}
		out = append(out, info)
	}
	return out, nil
}

// EnvStatus checks whether each named environment variable is currently visible to WittyCode.
// EnvStatus 检查指定环境变量名集合当前是否已在进程环境中生效（返回 "set" 或 "unset"）。
func (c *Client) EnvStatus(names []string) map[string]string {
	out := make(map[string]string, len(names))
	for _, name := range names {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		if v, ok := c.envLookup(trimmed); ok && strings.TrimSpace(v) != "" {
			out[trimmed] = "set"
		} else {
			out[trimmed] = "unset"
		}
	}
	return out
}

// TestConnection performs a lightweight GET /models connectivity and auth check on the exact configured URL.
// TestConnection 仅对用户填写的目标地址执行轻量 GET /models 连通与鉴权测试并返回延迟，不做多余探针。
func (c *Client) TestConnection(
	ctx context.Context,
	kind RouteKind,
	baseURL string,
	apiKey string,
	extraHeaders map[string]string,
) (time.Duration, error) {
	effective := effectiveRoute(kind, baseURL)
	if effective == RouteBedrock {
		return 0, &provider.Error{
			Kind:     provider.ErrInvalidRequest,
			Provider: string(kind),
			Message:  "bedrock connection test is not supported here",
		}
	}
	headers, err := c.buildProbeHeaders(effective, apiKey, extraHeaders)
	if err != nil {
		return 0, err
	}

	endpoint := strings.TrimRight(modelsBaseURL(effective, baseURL), "/") + "/models"
	start := time.Now()
	if err := c.httpClient.DoJSON(ctx, string(effective), http.MethodGet, endpoint, headers, nil, nil); err != nil {
		return 0, err
	}
	return time.Since(start), nil
}

// ProbeProvider validates stored credentials and runs a lightweight GET /models reachability check for one saved BYOK provider.
// ProbeProvider 校验已保存 BYOK 提供商的本地凭据（环境变量或 SecretBox）并执行轻量连通性探测（404 视为端点可达）。
func (c *Client) ProbeProvider(ctx context.Context, providerID string) (time.Duration, error) {
	groups, err := c.Providers()
	if err != nil {
		return 0, err
	}
	targetID := strings.TrimSpace(providerID)
	for _, g := range groups {
		if g.ID != targetID {
			continue
		}
		if len(g.Models) == 0 {
			return 0, &provider.Error{
				Kind:     provider.ErrProvider,
				Provider: string(g.Kind),
				Message:  "provider has no configured models",
			}
		}
		first := g.Models[0]
		if effectiveRoute(g.Kind, g.BaseURL) == RouteBedrock {
			_, _, _, bErr := c.resolveBedrockAccess(first.Bedrock)
			return 0, bErr
		}
		key, keyErr := c.resolveEntryKey(first)
		if keyErr != nil {
			return 0, keyErr
		}
		dur, testErr := c.TestConnection(ctx, g.Kind, g.BaseURL, key, first.ExtraHeaders)
		if testErr != nil {
			var pe *provider.Error
			if errors.As(testErr, &pe) && pe.Kind == provider.ErrNotFound {
				// Some custom OpenAI-compatible proxies omit /models while serving /chat/completions; HTTP 404 still proves reachability.
				return dur, nil
			}
			return 0, testErr
		}
		return dur, nil
	}
	return 0, &provider.Error{
		Kind:     provider.ErrNotFound,
		Provider: "api",
		Message:  "provider not found: " + targetID,
	}
}

// LookupEnv resolves an environment variable using the Client's configured lookup function.
// LookupEnv 使用客户端配置的查询函数读取指定环境变量值。
func (c *Client) LookupEnv(name string) (string, bool) {
	return c.envLookup(name)
}

// SealKey encrypts a user-supplied API key bound to protocol kind and normalized base URL.
// SealKey 使用 SecretBox 将用户直填的 API Key 绑定协议类型与 BaseURL 加密封存。
func (c *Client) SealKey(plain string, kind RouteKind, baseURL string) (string, error) {
	if c.secretBox == nil {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "api", Message: "secret box is not configured"}
	}
	return c.secretBox.SealString(plain, secretKeyPurpose(kind, baseURL))
}

// UnsealKey decrypts a SecretBox-sealed API key bound to protocol kind and normalized base URL.
// UnsealKey 解密绑定协议类型与 BaseURL 的 SecretBox API Key 密文。
func (c *Client) UnsealKey(ciphertext string, kind RouteKind, baseURL string) (string, error) {
	return c.unsealKey(ciphertext, secretKeyPurpose(kind, baseURL), kind)
}

// effectiveRoute automatically routes native Google Generative Language and Vertex AI Express URLs
// (without /openai) onto RouteGemini even when configured via legacy OpenAI-only UI dropdowns.
// effectiveRoute 在目标地址为原生 Google Gemini 或 Vertex AI Express（不含 /openai 后缀）时自动切入 RouteGemini 原生协议。
func effectiveRoute(kind RouteKind, baseURL string) RouteKind {
	if kind == RouteGemini {
		return RouteGemini
	}
	norm := normalizeBaseURL(baseURL)
	isGoogleNative := strings.HasPrefix(norm, "https://generativelanguage.googleapis.com/") ||
		strings.Contains(norm, "aiplatform.googleapis.com")
	if isGoogleNative &&
		!strings.HasSuffix(norm, "/openai") &&
		!strings.Contains(norm, "/openai/") {
		return RouteGemini
	}
	return kind
}

// ResolveModelEfforts computes the genuine supported reasoning tiers for a model and clamps requested onto them.
// ResolveModelEfforts 按真实模型规格计算支持的推理档位列表，并将请求的档位吸附到有效范围内（绝不出现模型不支持的档位）。
func ResolveModelEfforts(
	kind RouteKind,
	baseURL string,
	nativeModel string,
	requested provider.Effort,
	enableThinking bool,
) ([]provider.Effort, provider.Effort) {
	if requested == provider.EffortDefault && !enableThinking {
		return nil, provider.EffortDefault
	}

	var supported []provider.Effort
	var specDefault provider.Effort

	if spec, ok := provider.LookupBuiltinSpec(nativeModel); ok && len(spec.Efforts) > 0 {
		supported = provider.ParseEfforts(spec.Efforts)
		specDefault = provider.NormalizeEffort(spec.DefaultEffort)
	} else {
		lower := strings.ToLower(strings.TrimSpace(nativeModel))
		effective := effectiveRoute(kind, baseURL)
		switch {
		case effective == RouteGemini || strings.HasPrefix(lower, "gemini-") || strings.HasPrefix(lower, "gemma-4"):
			// Unlisted Gemini models default conservatively to low/medium/high (never max, never xhigh).
			supported = []provider.Effort{provider.EffortLow, provider.EffortMedium, provider.EffortHigh}
			specDefault = provider.EffortMedium
		case effective == RouteAnthropic || effective == RouteBedrock:
			supported = []provider.Effort{provider.EffortOff, provider.EffortLow, provider.EffortMedium, provider.EffortHigh, provider.EffortMax}
			specDefault = provider.EffortMedium
		case effective == RouteOpenAI:
			supported = []provider.Effort{provider.EffortLow, provider.EffortMedium, provider.EffortHigh, provider.EffortXHigh}
			specDefault = provider.EffortMedium
		default:
			supported = []provider.Effort{provider.EffortOff, provider.EffortMinimal, provider.EffortLow, provider.EffortMedium, provider.EffortHigh, provider.EffortXHigh}
			specDefault = provider.EffortMedium
		}
	}

	if requested == provider.EffortDefault {
		if specDefault != provider.EffortDefault {
			return supported, provider.ClampEffort(specDefault, supported)
		}
		return supported, supported[0]
	}
	return supported, provider.ClampEffort(requested, supported)
}

// buildProbeHeaders expands extraHeaders and attaches the standard auth header for effective route.
// buildProbeHeaders 展开自定义请求头并按协议类型补全对应的鉴权请求头。
func (c *Client) buildProbeHeaders(effective RouteKind, apiKey string, extraHeaders map[string]string) (http.Header, error) {
	expanded, err := c.expandHeaders(extraHeaders)
	if err != nil {
		return nil, err
	}
	headers := make(http.Header)
	for k, v := range expanded {
		headers.Set(k, v)
	}
	switch effective {
	case RouteGemini:
		if apiKey != "" && headers.Get("x-goog-api-key") == "" {
			headers.Set("x-goog-api-key", apiKey)
		}
	case RouteAnthropic:
		if apiKey != "" && headers.Get("x-api-key") == "" && headers.Get("Authorization") == "" {
			headers.Set("x-api-key", apiKey)
		}
		if headers.Get("anthropic-version") == "" {
			headers.Set("anthropic-version", wire.DefaultAnthropicVersion)
		}
	default:
		if apiKey != "" && headers.Get("Authorization") == "" {
			headers.Set("Authorization", "Bearer "+apiKey)
		}
	}
	return headers, nil
}

// modelsBaseURL returns the base URL prefix to which "/models" is appended for effective route.
// modelsBaseURL 返回用于拼接 "/models" 的标准基础地址（如 Anthropic 无 /v1 时补齐 /v1）。
func modelsBaseURL(effective RouteKind, baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	switch effective {
	case RouteGemini:
		return wire.NormalizeGeminiBaseURL(trimmed)
	case RouteAnthropic:
		if trimmed != "" && !strings.HasSuffix(strings.ToLower(trimmed), "/v1") {
			return trimmed + "/v1"
		}
		return trimmed
	default:
		return trimmed
	}
}

// wireOptions constructs wire.Options from one resolved ModelEntry.
// wireOptions 根据已解析的 ModelEntry 构造传给 wire 层的无状态选项结构。
func (c *Client) wireOptions(entry ModelEntry, baseURL string, headers http.Header, extra json.RawMessage) wire.Options {
	thinkingBudget := 0
	if entry.EnableThinking {
		thinkingBudget = entry.ThinkingMaxTokens
		if thinkingBudget <= 0 {
			thinkingBudget = defaultAnthropicThinking
		}
	}
	return wire.Options{
		ProviderName:   string(entry.Kind),
		BaseURL:        baseURL,
		NativeModel:    entry.NativeModel,
		Headers:        headers,
		MaxOutput:      entry.MaxOutputTokens,
		ThinkingBudget: thinkingBudget,
		SupportsImages: entry.SupportsImages,
		PromptCache:    entry.Kind == RouteAnthropic,
		ExtraArgs:      extra,
	}
}

// streamBedrock resolves AWS Bedrock credentials and invokes wire.StreamBedrock.
// streamBedrock 解析 AWS Bedrock 区域与凭据链，随后调用 wire.StreamBedrock 执行流式推理。
func (c *Client) streamBedrock(
	ctx context.Context,
	entry ModelEntry,
	expandedHeaders map[string]string,
	req provider.Request,
	emit provider.EmitFunc,
) error {
	if entry.Bedrock == nil {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "bedrock", Message: "missing bedrock configuration"}
	}

	access, region, baseURL, err := c.resolveBedrockAccess(entry.Bedrock)
	if err != nil {
		return err
	}

	headers := make(http.Header)
	for k, v := range expandedHeaders {
		headers.Set(k, v)
	}
	thinkingBudget := 0
	if entry.EnableThinking {
		thinkingBudget = entry.ThinkingMaxTokens
		if thinkingBudget <= 0 {
			thinkingBudget = defaultAnthropicThinking
		}
	}

	return wire.StreamBedrock(ctx, c.httpClient, wire.BedrockOptions{
		ProviderName:   "bedrock",
		Region:         region,
		BaseURL:        baseURL,
		NativeModel:    entry.NativeModel,
		AccessKey:      access.AccessKey,
		SecretKey:      access.SecretKey,
		SessionToken:   access.SessionToken,
		BearerToken:    access.BearerToken,
		Headers:        headers,
		MaxOutput:      entry.MaxOutputTokens,
		ThinkingBudget: thinkingBudget,
		SupportsImages: entry.SupportsImages,
		PromptCache:    true,
		Now:            c.nowFn,
	}, req, emit)
}

// lookupModel finds the ModelEntry matching a full Switcher model ID or custom/native fallback.
// lookupModel 按完整 Switcher 模型 ID（或兼容 custom/native 简写）查找对应的 ModelEntry。
func (c *Client) lookupModel(modelID string) (ModelEntry, error) {
	entries, _, err := c.snapshot()
	if err != nil {
		return ModelEntry{}, err
	}
	trimmed := strings.TrimSpace(modelID)
	for _, entry := range entries {
		if entry.ID == trimmed {
			return entry, nil
		}
	}

	// Fallback matching for "api:<native>" or legacy "custom:<name>" references.
	_, rest, hasColon := strings.Cut(trimmed, ":")
	for _, entry := range entries {
		if hasColon && (entry.CustomID == rest || entry.NativeModel == rest) {
			return entry, nil
		}
		if entry.CustomID == trimmed || entry.NativeModel == trimmed {
			return entry, nil
		}
	}
	return ModelEntry{}, &provider.Error{
		Kind:     provider.ErrNotFound,
		Provider: "api",
		Message:  fmt.Sprintf("api model %q not found in models.json", modelID),
	}
}

//endregion -----------------------------------------------------------------
