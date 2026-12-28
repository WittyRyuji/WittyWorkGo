/*
    WITTYCODE APPLICATION

	ProviderService: BFF aggregator, secret-redaction boundary, BYOK CRUD, and localized error translator over core/provider/*

    File    : desktop/service/provider.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Aggregates api, gpt, grok, and acp without violating core/provider's unidirectional DAG; never exposes plaintext secrets.
*/

package service

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/grok"
)

// region DTOs --------------------------------------------------------------

// ProviderModelConfigDTO describes one model row inside a BYOK API provider card.
// ProviderModelConfigDTO 描述单个 BYOK API 提供商配置下的模型能力条目。
type ProviderModelConfigDTO struct {
	LongContextThreshold int               `json:"longContextThreshold,omitempty"`
	ID                   string            `json:"id"`
	NativeID             string            `json:"nativeId,omitempty"`
	Label                string            `json:"label"`
	ContextWindow        int               `json:"contextWindow"`
	MaxOutput            int               `json:"maxOutput"`
	Efforts              []string          `json:"efforts,omitempty"`
	AvailableEfforts     []string          `json:"availableEfforts,omitempty"`
	DefaultReasoning     string            `json:"defaultReasoning"`
	SupportsImages       bool              `json:"supportsImages"`
	EffortVariants       map[string]string `json:"effortVariants,omitempty"`
}

// ProviderSummaryDTO is the redacted provider card model returned to Settings -> Accounts & Models.
// ProviderSummaryDTO 是返回给账号与模型设置页的脱敏提供商卡片结构（绝不含明文密钥）。
type ProviderSummaryDTO struct {
	ID           string                   `json:"id"`
	Name         string                   `json:"name"`
	Backend      string                   `json:"backend"`
	AuthKind     string                   `json:"authKind"`
	APIProtocol  string                   `json:"apiProtocol,omitempty"`
	BaseURL      string                   `json:"baseUrl,omitempty"`
	KeyMode      string                   `json:"keyMode,omitempty"`
	KeyHint      string                   `json:"keyHint,omitempty"`
	SignedIn     bool                     `json:"signedIn,omitempty"`
	AccountEmail string                   `json:"accountEmail,omitempty"`
	UserCode     string                   `json:"userCode,omitempty"`
	VerifyURL    string                   `json:"verifyUrl,omitempty"`
	Status       string                   `json:"status"`
	ErrorText    string                   `json:"errorText,omitempty"`
	Enabled      bool                     `json:"enabled"`
	Models       []string                 `json:"models"`
	ModelConfigs []ProviderModelConfigDTO `json:"modelConfigs,omitempty"`
}

// ModelInfoDTO mirrors provider.ModelInfo for the frontend model selector and effort picker.
// ModelInfoDTO 将底层 provider.ModelInfo 投影为前端模型菜单与思考档位选择器结构。
type ModelInfoDTO struct {
	LongContextThreshold int      `json:"longContextThreshold,omitempty"`
	ID                   string   `json:"id"`
	NativeID             string   `json:"nativeId"`
	DisplayName          string   `json:"displayName"`
	ProviderID           string   `json:"providerId"`
	ProviderName         string   `json:"providerName"`
	Kind                 string   `json:"kind"`
	ContextWindow        int      `json:"contextWindow"`
	MaxOutput            int      `json:"maxOutput"`
	Images               bool     `json:"images"`
	Efforts              []string `json:"efforts,omitempty"`
	DefaultEffort        string   `json:"defaultEffort,omitempty"`
}

// ModelCatalogDTO returns selectable models across all registered backends plus any non-fatal warnings.
// ModelCatalogDTO 返回所有已注册后端汇聚的可用模型目录及非致命告警摘要。
type ModelCatalogDTO struct {
	Models   []ModelInfoDTO `json:"models"`
	Warnings []string       `json:"warnings,omitempty"`
}

// SaveByokProviderReq carries create/update inputs for a BYOK API provider (plaintextKey is immediately sealed).
// SaveByokProviderReq 承载新增或修改 BYOK API 提供商的输入参数（明文密钥在边界立即交 SecretBox 加密）。
type SaveByokProviderReq struct {
	ID           string                   `json:"id,omitempty"`
	Name         string                   `json:"name"`
	APIProtocol  string                   `json:"apiProtocol"`
	BaseURL      string                   `json:"baseUrl"`
	KeyMode      string                   `json:"keyMode"`
	EnvVar       string                   `json:"envVar,omitempty"`
	PlaintextKey string                   `json:"plaintextKey,omitempty"`
	Models       []ProviderModelConfigDTO `json:"models"`
}

// TestProviderReq carries target parameters for lightweight GET /models connection testing.
// TestProviderReq 承载轻量 GET /models 连通性测试的目标端点与鉴权方式参数（支持按 providerId 复用已保存密钥）。
type TestProviderReq struct {
	ProviderID   string `json:"providerId,omitempty"`
	APIProtocol  string `json:"apiProtocol"`
	BaseURL      string `json:"baseUrl"`
	KeyMode      string `json:"keyMode"`
	EnvVar       string `json:"envVar,omitempty"`
	PlaintextKey string `json:"plaintextKey,omitempty"`
}

// ConnectionTestDTO reports lightweight GET /models connectivity check results.
// ConnectionTestDTO 返回轻量连通性测试的成功标志、耗时毫秒数与本地化提示文本。
type ConnectionTestDTO struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Message   string `json:"message"`
}

// DiscoverModelsReq carries endpoint parameters for fetching available models from GET /models.
// DiscoverModelsReq 承载从远端 GET /models 拉取可用模型清单的请求参数。
type DiscoverModelsReq struct {
	ProviderID   string `json:"providerId,omitempty"`
	APIProtocol  string `json:"apiProtocol"`
	BaseURL      string `json:"baseUrl"`
	KeyMode      string `json:"keyMode"`
	EnvVar       string `json:"envVar,omitempty"`
	PlaintextKey string `json:"plaintextKey,omitempty"`
}

// SignInChallengeDTO returns browser OAuth authorize URL and optional device user code.
// SignInChallengeDTO 返回交互式浏览器登录授权链接与设备码验证码。
type SignInChallengeDTO struct {
	Backend  string `json:"backend"`
	AuthURL  string `json:"authUrl"`
	UserCode string `json:"userCode,omitempty"`
}

// AuthProgressDTO is emitted on EventAuth whenever an OAuth sign-in or sign-out state changes.
// AuthProgressDTO 在 OAuth 登录状态变化时通过 EventAuth 推送给前端。
type AuthProgressDTO struct {
	Backend   string `json:"backend"`
	State     string `json:"state"`
	Email     string `json:"email,omitempty"`
	UserCode  string `json:"userCode,omitempty"`
	ErrorText string `json:"errorText,omitempty"`
}

// AcpProfileStatusDTO summarizes local detection and configuration state for one ACP CLI profile.
// AcpProfileStatusDTO 汇总单个外部 ACP CLI（Antigravity / Devin / Factory）的探测与配置状态。
type AcpProfileStatusDTO struct {
	ID           string   `json:"id"`
	Found        bool     `json:"found"`
	ResolvedPath string   `json:"resolvedPath"`
	CustomPath   string   `json:"customPath"`
	Mode         string   `json:"mode"`
	Enabled      bool     `json:"enabled"`
	Models       []string `json:"models,omitempty"`
}

// SetAcpConfigReq updates enable toggle and auto/custom path for one ACP CLI profile.
// SetAcpConfigReq 更新单个外部 ACP CLI 的启用开关与自动/自定义路径设置。
type SetAcpConfigReq struct {
	ProfileID  string `json:"profileId"`
	Enabled    bool   `json:"enabled"`
	Mode       string `json:"mode"`
	CustomPath string `json:"customPath"`
}

// SpecSyncDTO reports the result of refreshing public OpenRouter model capability specs.
// SpecSyncDTO 返回刷新公开模型能力规格缓存的数量与更新状态。
type SpecSyncDTO struct {
	Count   int  `json:"count"`
	Updated bool `json:"updated"`
}

// acpPrefsFile stores persisted ACP enable toggles and explicit paths inside auth/acp.json.
// acpPrefsFile 是持久化在 <DataRoot>/auth/acp.json 中的 ACP 启用与路径偏好结构。
type acpPrefsFile struct {
	Profiles map[string]acpProfilePref `json:"profiles"`
}

// acpProfilePref stores persisted preferences for one ACP CLI profile ID.
// acpProfilePref 保存单个 ACP CLI 档案的启用与自定义路径偏好。
type acpProfilePref struct {
	Enabled    bool   `json:"enabled"`
	Mode       string `json:"mode"`
	CustomPath string `json:"customPath,omitempty"`
}

// providerModelCacheFile persists discovered non-sensitive model lists under <DataLocal>/cache/provider_models.json
// so cold-start ListProviders returns in <1ms without blocking on subprocess ACP probes or remote HTTPS calls.
// providerModelCacheFile 将已发现的非敏感模型列表缓存到 <DataLocal>/cache/provider_models.json，使冷启动秒返不卡顿。
type providerModelCacheFile struct {
	UpdatedAt int64                               `json:"updatedAt"`
	Providers map[string][]ProviderModelConfigDTO `json:"providers"`
}

// providerProbeState records the latest live reachability result for one provider ID.
// providerProbeState 记录单个提供商最近一次后台实时连通性探测的结果与错误摘要。
type providerProbeState struct {
	Unreachable bool
	ErrorText   string
	CheckedAt   time.Time
}

// providerModelCacheCooldown rate-limits background OAuth/ACP catalog refreshes across repeated ListProviders calls.
// providerModelCacheCooldown 限制后台模型目录刷新频次，避免频繁重复触发网络或子进程探测。
const (
	providerModelCacheCooldown = 5 * time.Minute
	providerBgProbeMaxRetries  = 3
)

// defaultProviderProbeRetryDelays defines exponential backoff waits for the 3 automatic background provider reconnect retries.
// defaultProviderProbeRetryDelays 定义后台连接失败后自动重试 3 次的退避等待间隔。
var defaultProviderProbeRetryDelays = []time.Duration{
	1500 * time.Millisecond,
	3 * time.Second,
	5 * time.Second,
}

//endregion -----------------------------------------------------------------
// region Provider Service --------------------------------------------------

// Provider is the redacted BFF facade aggregating Switcher, BYOK API, ChatGPT PKCE, Grok Device, and ACP CLIs.
// Provider 是聚合 Switcher、BYOK API、ChatGPT、Grok 与 ACP 四大后端的脱敏边界与本地化错误出口。
type Provider struct {
	local      *core.DataLocal
	router     *locale.Router
	switcher   *provider.Switcher
	api        *api.Client
	gpt        *gpt.Client
	grok       *grok.Client
	acp        *acp.Host
	httpClient *provider.HTTPClient
	events     EventSink
	appCtx     context.Context

	mu               sync.Mutex
	byokMu           sync.Mutex
	acpPrefs         map[string]acpProfilePref
	modelCache       map[string][]ProviderModelConfigDTO
	probeState       map[string]providerProbeState
	probeRetryDelays []time.Duration
	bgRefreshRunning bool
	lastBgRefresh    time.Time
}

// NewProvider constructs a Provider BFF service and hydrates saved ACP profile preferences and local model cache if present.
// NewProvider 构造 Provider BFF 服务并在存在 auth/acp.json 与 cache/provider_models.json 时立即加载本地缓存。
func NewProvider(
	local *core.DataLocal,
	router *locale.Router,
	switcher *provider.Switcher,
	apiCli *api.Client,
	gptCli *gpt.Client,
	grokCli *grok.Client,
	acpHost *acp.Host,
	httpClient *provider.HTTPClient,
	events EventSink,
) *Provider {
	p := &Provider{
		local:            local,
		router:           router,
		switcher:         switcher,
		api:              apiCli,
		gpt:              gptCli,
		grok:             grokCli,
		acp:              acpHost,
		httpClient:       httpClient,
		events:           events,
		appCtx:           context.Background(),
		acpPrefs:         make(map[string]acpProfilePref),
		modelCache:       make(map[string][]ProviderModelConfigDTO),
		probeState:       make(map[string]providerProbeState),
		probeRetryDelays: append([]time.Duration(nil), defaultProviderProbeRetryDelays...),
	}
	p.loadACPPrefs()
	p.loadModelCache()
	return p
}

// ListProviders returns unified, redacted summaries across OAuth subscriptions, BYOK APIs, and ACP CLIs.
// Strictly non-blocking (<1ms): always serves local BYOK + <DataLocal>/cache/provider_models.json immediately,
// then refreshes OAuth/ACP catalogs asynchronously in the background without ever stalling app startup or session open.
// ListProviders 严格非阻塞（<1ms）：直接返回本地 BYOK 与 cache/provider_models.json 缓存，并在后台静默并行拉取最新模型目录。
func (p *Provider) ListProviders(ctx context.Context) ([]ProviderSummaryDTO, error) {
	offline := os.Getenv("WITTYCODE_OFFLINE") == "1"
	needBgRefresh := false

	out := make([]ProviderSummaryDTO, 0, 8)

	if p.gpt != nil {
		st, _ := p.gpt.AccountStatus(ctx)
		signedIn := st.State == "signed_in"
		status := "missing"
		if signedIn {
			status = "connected"
		} else if st.State == "signing_in" {
			status = "signing_in"
		}
		entry := ProviderSummaryDTO{
			ID:           "oauth-chatgpt",
			Name:         "ChatGPT Plan (OAuth)",
			Backend:      "openai",
			AuthKind:     "oauth",
			SignedIn:     signedIn,
			AccountEmail: st.Email,
			Status:       status,
			Enabled:      signedIn,
		}
		if signedIn {
			if cached := p.getCachedModels("oauth-chatgpt"); len(cached) > 0 {
				entry.ModelConfigs = cached
				entry.Models = configModelLabels(cached)
			}
			p.applyProbeState(&entry)
			needBgRefresh = true
		}
		out = append(out, entry)
	}

	if p.grok != nil {
		st, _ := p.grok.AccountStatus(ctx)
		signedIn := st.State == "signed_in"
		status := "missing"
		if signedIn {
			status = "connected"
		} else if st.State == "signing_in" {
			status = "signing_in"
		}
		entry := ProviderSummaryDTO{
			ID:        "oauth-grok",
			Name:      "Grok Build (OAuth)",
			Backend:   "grok",
			AuthKind:  "oauth",
			SignedIn:  signedIn,
			UserCode:  st.UserCode,
			VerifyURL: st.VerifyURL,
			Status:    status,
			Enabled:   signedIn,
		}
		if signedIn {
			if cached := p.getCachedModels("oauth-grok"); len(cached) > 0 {
				entry.ModelConfigs = cached
				entry.Models = configModelLabels(cached)
			}
			p.applyProbeState(&entry)
			needBgRefresh = true
		}
		out = append(out, entry)
	}

	if p.acp != nil {
		for _, id := range []string{"antigravity", "devin", "factory"} {
			st, err := p.AcpStatus(id)
			if err != nil {
				continue
			}
			status := "missing"
			if st.Found {
				status = "connected"
			}
			entry := ProviderSummaryDTO{
				ID:       "acp-" + id,
				Name:     acpDisplayName(id),
				Backend:  "acp",
				AuthKind: "acp",
				KeyHint:  st.ResolvedPath,
				Status:   status,
				Enabled:  st.Enabled && st.Found,
			}
			if st.Found {
				if mem := p.acp.DiscoveredProfileModels(id); len(mem) > 0 {
					cfgs := modelInfosToConfigs(mem)
					entry.ModelConfigs = cfgs
					entry.Models = configModelLabels(cfgs)
				} else if cached := p.getCachedModels("acp-" + id); !isDefaultACPPlaceholder(cached, id) {
					entry.ModelConfigs = cached
					entry.Models = configModelLabels(cached)
				} else if fallback := p.acp.CachedProfileModels(id); len(fallback) > 0 {
					cfgs := modelInfosToConfigs(fallback)
					entry.ModelConfigs = cfgs
					entry.Models = configModelLabels(cfgs)
				}
				p.applyProbeState(&entry)
				needBgRefresh = true
			}
			out = append(out, entry)
		}
	}

	// Keep custom BYOK API providers at the bottom (after OAuth and ACP) in user-defined order.
	if p.api != nil {
		groups, err := p.api.Providers()
		if err != nil {
			return nil, formatBoundaryError(p.router, err)
		}
		for _, g := range groups {
			entry := redactAPIProvider(g)
			p.applyProbeState(&entry)
			out = append(out, entry)
			needBgRefresh = true
		}
	}

	if needBgRefresh && !offline {
		p.triggerBackgroundModelRefresh()
	}

	return out, nil
}

// RefreshProviders forces an immediate live reachability and catalog verification across all configured providers.
// RefreshProviders 强制绕过冷却期立即执行一次全量在线连通性与模型目录校验，并返回更新后的提供商摘要列表。
func (p *Provider) RefreshProviders(ctx context.Context) ([]ProviderSummaryDTO, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	p.runLiveProbe(probeCtx, 1)
	return p.ListProviders(ctx)
}

// ListModels aggregates selectable models across Switcher backends enriched with capability specs.
// ListModels 汇总 Switcher 下全部可用模型及其上下文窗口与推理档位元数据。
func (p *Provider) ListModels(ctx context.Context, refresh bool) (ModelCatalogDTO, error) {
	if p.switcher == nil {
		return ModelCatalogDTO{Models: []ModelInfoDTO{}}, nil
	}
	if refresh && p.acp != nil && strings.TrimSpace(os.Getenv("WITTYCODE_OFFLINE")) != "1" {
		for _, id := range []string{"antigravity", "devin", "factory"} {
			p.mu.Lock()
			pref, hasPref := p.acpPrefs[id]
			p.mu.Unlock()
			if hasPref && !pref.Enabled {
				continue
			}
			_, _ = p.acp.ProbeModels(ctx, id, true)
		}
	}
	rawModels, partialErr := p.switcher.Models(ctx)
	items := make([]ModelInfoDTO, 0, len(rawModels))
	for _, m := range rawModels {
		efforts := make([]string, 0, len(m.Caps.Efforts))
		for _, ef := range m.Caps.Efforts {
			efforts = append(efforts, string(ef))
		}
		items = append(items, ModelInfoDTO{
			ID:            m.ID,
			NativeID:      m.NativeID,
			DisplayName:   m.DisplayName,
			ProviderID:    m.ProviderID,
			ProviderName:  m.ProviderName,
			Kind:          string(m.Kind),
			ContextWindow: m.Caps.ContextWindow, LongContextThreshold: m.Caps.LongContextThreshold,
			MaxOutput:     m.Caps.MaxOutput,
			Images:        m.Caps.Images,
			Efforts:       efforts,
			DefaultEffort: string(m.Caps.DefaultEffort),
		})
	}
	out := ModelCatalogDTO{Models: items}
	if partialErr != nil {
		out.Warnings = []string{partialErr.Error()}
	}
	return out, nil
}

// SaveByokProvider validates input, seals any plaintext API key via SecretBox, persists models.json/providers.json, and returns a redacted summary.
// SaveByokProvider 校验输入并用 SecretBox 加密明文 API Key 后落盘，仅返回脱敏后的提供商摘要。
func (p *Provider) SaveByokProvider(_ context.Context, req SaveByokProviderReq) (ProviderSummaryDTO, error) {
	if p.api == nil {
		return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.backend_not_configured", locale.NewArg("backend", "api")))
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.save.missing_base_url"))
	}
	if len(req.Models) == 0 {
		return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.save.missing_models"))
	}

	kind := protocolToRouteKind(req.APIProtocol)
	if api.IsUnsupportedDirectEndpoint(kind, baseURL) {
		return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.unsupported.no_claude"))
	}
	var apiKeyField string
	var sealedKey string

	switch strings.ToLower(strings.TrimSpace(req.KeyMode)) {
	case "env":
		envName := strings.TrimSpace(req.EnvVar)
		if envName == "" {
			return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.env.missing_name"))
		}
		apiKeyField = "${" + envName + "}"
	case "protected":
		plain := strings.TrimSpace(req.PlaintextKey)
		if plain == "" && strings.TrimSpace(req.ID) != "" {
			// Preserve existing SecretBox ciphertext when editing an existing provider whose kind & baseURL did not change.
			if existingGroups, grpErr := p.api.Providers(); grpErr == nil {
				for _, g := range existingGroups {
					if g.ID == strings.TrimSpace(req.ID) && g.Kind == kind && strings.EqualFold(strings.TrimRight(g.BaseURL, "/"), strings.TrimRight(baseURL, "/")) {
						for _, m := range g.Models {
							if m.SealedKey != "" {
								sealedKey = m.SealedKey
								break
							}
							if len(m.SealedKeys) > 0 && m.SealedKeys[0].Ciphertext != "" {
								sealedKey = m.SealedKeys[0].Ciphertext
								break
							}
						}
						break
					}
				}
			}
		}
		if plain == "" && sealedKey == "" {
			return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.save.missing_api_key"))
		}
		if plain != "" {
			var err error
			sealedKey, err = p.api.SealKey(plain, kind, baseURL)
			if err != nil {
				return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.save.seal_key_failed", locale.NewArg("detail", err.Error())))
			}
		}
	case "none":
		// Local endpoints such as Ollama require no API key.
	default:
		return ProviderSummaryDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
	}

	// M17 & P2-7c: Serialize cross-file models.json + providers.json read-modify-write so concurrent BYOK saves/deletes never clobber each other.
	p.byokMu.Lock()
	defer p.byokMu.Unlock()

	// M17: Build the complete updated models.json and providers.json documents in memory before writing
	// so any validation/load failure never deletes the existing provider first.
	doc, err := p.api.LoadDocument()
	if err != nil {
		return ProviderSummaryDTO{}, err
	}
	sidecars := p.api.LoadSidecarList()
	targetID := strings.TrimSpace(req.ID)
	if targetID != "" {
		// Identify old kind+baseURL so matching model records are replaced cleanly in memory.
		var oldKind, oldBaseURL string
		keptSidecars := make([]api.SidecarRecord, 0, len(sidecars))
		for _, sc := range sidecars {
			if sc.ID == targetID {
				oldKind = sc.Kind
				oldBaseURL = sc.BaseURL
				continue
			}
			keptSidecars = append(keptSidecars, sc)
		}
		sidecars = keptSidecars

		// Also resolve via Providers() if this provider had no explicit sidecar entry yet.
		if oldKind == "" || oldBaseURL == "" {
			if existingGroups, grpErr := p.api.Providers(); grpErr == nil {
				for _, g := range existingGroups {
					if g.ID == targetID {
						oldKind = string(g.Kind)
						oldBaseURL = g.BaseURL
						break
					}
				}
			}
		}
		if oldKind != "" && oldBaseURL != "" {
			oldNormURL := strings.TrimRight(strings.TrimSpace(oldBaseURL), "/")
			keptModels := make([]api.RawModelRecord, 0, len(doc.CustomModels))
			for _, rec := range doc.CustomModels {
				recKind := strings.TrimSpace(rec.Provider)
				recURL := strings.TrimRight(strings.TrimSpace(rec.BaseURL), "/")
				if strings.EqualFold(recKind, oldKind) && strings.EqualFold(recURL, oldNormURL) {
					continue
				}
				keptModels = append(keptModels, rec)
			}
			doc.CustomModels = keptModels
		}
	}

	for _, m := range req.Models {
		modelID := strings.TrimSpace(m.ID)
		if modelID == "" {
			continue
		}
		label := strings.TrimSpace(m.Label)
		if label == "" {
			label = modelID
		}
		noImg := !m.SupportsImages
		parsedEfforts := provider.ParseEfforts(m.Efforts)
		var effStrings []string
		for _, ef := range parsedEfforts {
			effStrings = append(effStrings, string(ef))
		}
		defEffort := provider.NormalizeEffort(m.DefaultReasoning)
		if len(parsedEfforts) > 0 {
			if defEffort == provider.EffortDefault {
				defEffort = parsedEfforts[0]
				for _, ef := range parsedEfforts {
					if ef == provider.EffortMedium {
						defEffort = ef
						break
					}
				}
			} else {
				defEffort = provider.ClampEffort(defEffort, parsedEfforts)
			}
		}
		doc.CustomModels = append(doc.CustomModels, api.RawModelRecord{
			Model:            modelID,
			DisplayName:      label,
			Provider:         string(kind),
			BaseURL:          baseURL,
			APIKey:           apiKeyField,
			SealedAPIKey:     sealedKey,
			MaxContextLimit:  m.ContextWindow,
			MaxOutputTokens:  m.MaxOutput,
			ReasoningEffort:  string(defEffort),
			ReasoningEfforts: effStrings,
			NoImageSupport:   &noImg,
		})
	}
	if err := p.api.SaveModels(doc); err != nil {
		return ProviderSummaryDTO{}, err
	}

	provID := targetID
	if provID == "" {
		provID = fmt.Sprintf("byok-%d", time.Now().UnixNano())
	}
	provName := strings.TrimSpace(req.Name)
	if provName == "" {
		provName = baseURL
	}
	sidecars = append(sidecars, api.SidecarRecord{
		ID:      provID,
		Name:    provName,
		Kind:    string(kind),
		BaseURL: baseURL,
	})
	if err := p.api.SaveSidecar(sidecars); err != nil {
		return ProviderSummaryDTO{}, err
	}
	p.clearProbeState(provID)

	groups, err := p.api.Providers()
	if err != nil {
		return ProviderSummaryDTO{}, err
	}
	for _, g := range groups {
		if g.ID == provID {
			return redactAPIProvider(g), nil
		}
	}
	return ProviderSummaryDTO{
		ID:          provID,
		Name:        provName,
		Backend:     "api",
		AuthKind:    "apikey",
		APIProtocol: req.APIProtocol,
		BaseURL:     baseURL,
		KeyMode:     req.KeyMode,
		KeyHint:     redactedKeyHint(req.KeyMode, req.EnvVar, sealedKey != ""),
		Status:      "connected",
		Enabled:     true,
		Models:      configModelLabels(req.Models),
	}, nil
}

// DeleteByokProvider removes a BYOK provider and all its model records from models.json and providers.json.
// DeleteByokProvider 删除指定 BYOK 提供商及其全部模型与加密槽位记录。
func (p *Provider) DeleteByokProvider(providerID string) error {
	if p.api == nil {
		return nil
	}
	if strings.TrimSpace(providerID) == "" {
		return formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.config.missing_id"))
	}
	p.byokMu.Lock()
	defer p.byokMu.Unlock()
	p.clearProbeState(strings.TrimSpace(providerID))
	return p.api.RemoveProvider(providerID)
}

// TestProvider executes a lightweight GET /models connectivity probe with zero hidden inference calls.
// TestProvider 执行轻量 GET /models 连通性测试（绝不发起隐藏推理探测）。
func (p *Provider) TestProvider(ctx context.Context, req TestProviderReq) (ConnectionTestDTO, error) {
	if p.api == nil {
		return ConnectionTestDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.backend_not_configured", locale.NewArg("backend", "api")))
	}
	kind := protocolToRouteKind(req.APIProtocol)
	if api.IsUnsupportedDirectEndpoint(kind, req.BaseURL) {
		return ConnectionTestDTO{
			OK:      false,
			Message: p.router.Text(locale.SurfaceDesktop, "provider.unsupported.no_claude"),
		}, nil
	}
	resolvedKey, err := p.resolveDraftKeyForProvider(req.ProviderID, kind, req.BaseURL, req.KeyMode, req.EnvVar, req.PlaintextKey)
	if err != nil {
		return ConnectionTestDTO{OK: false, Message: err.Error()}, nil
	}
	dur, testErr := p.api.TestConnection(ctx, kind, req.BaseURL, resolvedKey, nil)
	if testErr != nil {
		return ConnectionTestDTO{OK: false, Message: testErr.Error()}, nil
	}
	ms := dur.Milliseconds()
	msg := p.router.Text(locale.SurfaceDesktop, "provider.test.connected", locale.NewIntArg("ms", ms))
	return ConnectionTestDTO{OK: true, LatencyMs: ms, Message: msg}, nil
}

// DiscoverModels queries GET /models on a draft BYOK endpoint and returns enriched model metadata.
// DiscoverModels 请求目标端点的 GET /models 返回可用模型清单与能力元数据。
func (p *Provider) DiscoverModels(ctx context.Context, req DiscoverModelsReq) ([]ProviderModelConfigDTO, error) {
	if p.api == nil {
		return nil, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.backend_not_configured", locale.NewArg("backend", "api")))
	}
	kind := protocolToRouteKind(req.APIProtocol)
	if api.IsUnsupportedDirectEndpoint(kind, req.BaseURL) {
		return nil, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.unsupported.no_claude"))
	}
	resolvedKey, err := p.resolveDraftKeyForProvider(req.ProviderID, kind, req.BaseURL, req.KeyMode, req.EnvVar, req.PlaintextKey)
	if err != nil {
		return nil, err
	}
	found, err := p.api.Discover(ctx, kind, req.BaseURL, resolvedKey, nil)
	if err != nil {
		return nil, err
	}
	out := make([]ProviderModelConfigDTO, 0, len(found))
	for _, m := range found {
		label := m.DisplayName
		if label == "" {
			label = m.NativeID
		}
		efforts := make([]string, 0, len(m.Caps.Efforts))
		for _, ef := range m.Caps.Efforts {
			efforts = append(efforts, string(ef))
		}
		defEff := string(m.Caps.DefaultEffort)
		if defEff == "" && len(efforts) > 0 {
			defEff = efforts[0]
			for _, ef := range efforts {
				if ef == string(provider.EffortMedium) {
					defEff = ef
					break
				}
			}
		}
		out = append(out, ProviderModelConfigDTO{
			ID:            m.NativeID,
			NativeID:      m.NativeID,
			Label:         label,
			ContextWindow: m.Caps.ContextWindow, LongContextThreshold: m.Caps.LongContextThreshold,
			MaxOutput:        m.Caps.MaxOutput,
			Efforts:          efforts,
			AvailableEfforts: efforts,
			DefaultReasoning: defEff,
			SupportsImages:   m.Caps.Images,
		})
	}
	return out, nil
}

// RefreshModelSpecs refreshes the cached public model capability catalog at <DataRoot>/cache/model_spec.json.
// RefreshModelSpecs 刷新公网模型能力规格缓存文件 <DataRoot>/cache/model_spec.json（离线模式下直接读取本地缓存跳过联网）。
func (p *Provider) RefreshModelSpecs(ctx context.Context) (SpecSyncDTO, error) {
	if strings.TrimSpace(os.Getenv("WITTYCODE_OFFLINE")) == "1" {
		_, count, _ := provider.LoadSpecCache(p.local.CacheModelSpecFile())
		return SpecSyncDTO{Count: count, Updated: false}, nil
	}
	httpCli := p.httpClient
	if httpCli == nil {
		httpCli = provider.NewHTTPClient(provider.HTTPConfig{})
	}
	count, updated, err := provider.SyncRemoteSpecs(ctx, httpCli, "", p.local.CacheModelSpecFile(), provider.DefaultSpecCacheTTL, true)
	if err != nil {
		return SpecSyncDTO{}, err
	}
	return SpecSyncDTO{Count: count, Updated: updated}, nil
}

// resolveDraftKey expands env or inline key during pre-save TestProvider/DiscoverModels calls without leaking values.
// resolveDraftKey 在保存前测试或拉取模型时解析环境变量或直填临时密钥。
func (p *Provider) resolveDraftKey(keyMode, envVar, plaintextKey string) (string, error) {
	return p.resolveDraftKeyForProvider("", "", "", keyMode, envVar, plaintextKey)
}

// resolveDraftKeyForProvider resolves draft credentials, allowing edit-mode protected providers to reuse their sealed key when plaintextKey is omitted.
// resolveDraftKeyForProvider 解析草稿凭据，支持编辑已有 BYOK 提供商且未重填明文密钥时安全复用已加密存储的密钥。
func (p *Provider) resolveDraftKeyForProvider(providerID string, kind api.RouteKind, baseURL, keyMode, envVar, plaintextKey string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(keyMode)) {
	case "none":
		return "", nil
	case "env":
		name := strings.TrimSpace(envVar)
		if name == "" {
			return "", formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.env.missing_name"))
		}
		val, ok := p.api.LookupEnv(name)
		if !ok || strings.TrimSpace(val) == "" {
			return "", formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.env.not_set", locale.NewArg("name", name)))
		}
		return strings.TrimSpace(val), nil
	case "protected":
		plain := strings.TrimSpace(plaintextKey)
		if plain != "" {
			return plain, nil
		}
		if pid := strings.TrimSpace(providerID); pid != "" && p.api != nil {
			if existingGroups, grpErr := p.api.Providers(); grpErr == nil {
				for _, g := range existingGroups {
					if g.ID == pid && g.Kind == kind && strings.EqualFold(strings.TrimRight(g.BaseURL, "/"), strings.TrimRight(strings.TrimSpace(baseURL), "/")) {
						for _, m := range g.Models {
							cipher := m.SealedKey
							if cipher == "" && len(m.SealedKeys) > 0 {
								cipher = m.SealedKeys[0].Ciphertext
							}
							if cipher != "" {
								unsealed, uErr := p.api.UnsealKey(cipher, g.Kind, g.BaseURL)
								if uErr == nil && strings.TrimSpace(unsealed) != "" {
									return strings.TrimSpace(unsealed), nil
								}
							}
						}
						break
					}
				}
			}
		}
		return "", formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.save.missing_api_key"))
	default:
		return "", formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
	}
}

//endregion -----------------------------------------------------------------
// region Helpers -----------------------------------------------------------

// redactAPIProvider converts one internal api.ProviderEntry into a secret-free frontend summary DTO.
// redactAPIProvider 将内部 api.ProviderEntry 投影为彻底脱敏的前端 ProviderSummaryDTO。
func redactAPIProvider(g api.ProviderEntry) ProviderSummaryDTO {
	models := make([]string, 0, len(g.Models))
	configs := make([]ProviderModelConfigDTO, 0, len(g.Models))
	keyMode := "none"
	keyHint := ""

	for i, m := range g.Models {
		label := m.DisplayName
		if label == "" {
			label = m.NativeModel
		}
		models = append(models, label)
		var efforts []string
		var availEfforts []string
		if spec, ok := provider.LookupBuiltinSpec(m.NativeModel); ok && len(spec.Efforts) > 0 {
			availEfforts = append(availEfforts, spec.Efforts...)
		}
		if len(m.Efforts) > 0 {
			for _, ef := range m.Efforts {
				efforts = append(efforts, string(ef))
			}
			if len(availEfforts) == 0 {
				availEfforts = append(availEfforts, efforts...)
			}
		} else if len(availEfforts) > 0 && (m.DefaultEffort != provider.EffortDefault || m.EnableThinking) {
			efforts = append(efforts, availEfforts...)
		}
		modelID := strings.TrimSpace(m.ID)
		if modelID == "" {
			modelID = m.NativeModel
		}
		spec, _ := provider.LookupBuiltinSpec(m.NativeModel)
		configs = append(configs, ProviderModelConfigDTO{
			LongContextThreshold: spec.LongContextThreshold,
			ID:                   modelID,
			NativeID:             m.NativeModel,
			Label:                label,
			ContextWindow:        m.MaxContextLimit,
			MaxOutput:            m.MaxOutputTokens,
			Efforts:              efforts,
			AvailableEfforts:     availEfforts,
			DefaultReasoning:     string(m.DefaultEffort),
			SupportsImages:       m.SupportsImages,
		})
		if i == 0 {
			switch {
			case m.SealedKey != "" || len(m.SealedKeys) > 0:
				keyMode = "protected"
				keyHint = "Encrypted · ••••••••"
			case strings.HasPrefix(m.APIKeyRaw, "${") && strings.HasSuffix(m.APIKeyRaw, "}"):
				keyMode = "env"
				keyHint = strings.TrimSuffix(strings.TrimPrefix(m.APIKeyRaw, "${"), "}")
			case m.APIKeyRaw != "":
				keyMode = "protected"
				keyHint = maskKeySuffix(m.APIKeyRaw)
			}
		}
	}

	return ProviderSummaryDTO{
		ID:           g.ID,
		Name:         g.Name,
		Backend:      "api",
		AuthKind:     "apikey",
		APIProtocol:  routeKindToProtocol(g.Kind),
		BaseURL:      g.BaseURL,
		KeyMode:      keyMode,
		KeyHint:      keyHint,
		Status:       "connected",
		Enabled:      true,
		Models:       models,
		ModelConfigs: configs,
	}
}

// maskKeySuffix exposes at most the last 4 characters of a legacy inline key, hiding everything else.
// maskKeySuffix 最多保留旧版明文 Key 的末 4 位作为提示，其余全部掩码隐藏。
func maskKeySuffix(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) <= 4 {
		return "••••"
	}
	return "••••" + trimmed[len(trimmed)-4:]
}

// redactedKeyHint builds a non-sensitive display hint for a newly saved BYOK key mode.
// redactedKeyHint 生成不泄露密文与明文的密钥托管提示文案。
func redactedKeyHint(keyMode, envVar string, hasSealed bool) string {
	switch strings.ToLower(strings.TrimSpace(keyMode)) {
	case "env":
		return strings.TrimSpace(envVar)
	case "protected":
		if hasSealed {
			return "Encrypted · ••••••••"
		}
	}
	return ""
}

// protocolToRouteKind maps frontend protocol dropdown IDs to core/provider/api RouteKind constants.
// protocolToRouteKind 将前端协议下拉枚举映射为底层 core/provider/api 的 RouteKind 常量。
func protocolToRouteKind(proto string) api.RouteKind {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "openai-responses", "openai":
		return api.RouteOpenAI
	case "openai-chat", "generic-chat-completion-api":
		return api.RouteChat
	case "anthropic":
		return api.RouteAnthropic
	case "bedrock", "bedrock-converse":
		return api.RouteBedrock
	case "gemini":
		return api.RouteGemini
	default:
		return api.RouteOpenAI
	}
}

// routeKindToProtocol maps api.RouteKind back to frontend protocol dropdown IDs.
// routeKindToProtocol 将底层 RouteKind 反向映射为前端协议标识。
func routeKindToProtocol(kind api.RouteKind) string {
	switch kind {
	case api.RouteOpenAI:
		return "openai-responses"
	case api.RouteChat:
		return "openai-chat"
	case api.RouteAnthropic:
		return "anthropic"
	case api.RouteBedrock:
		return "bedrock-converse"
	case api.RouteGemini:
		return "gemini"
	default:
		return "openai-responses"
	}
}

// modelDisplayNames extracts human-readable display names from a slice of provider.ModelInfo entries.
// modelDisplayNames 从 provider.ModelInfo 切片中提取展示名列表。
func modelDisplayNames(models []provider.ModelInfo) []string {
	out := make([]string, 0, len(models))
	for _, m := range models {
		name := strings.TrimSpace(m.DisplayName)
		if name == "" {
			name = m.NativeID
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// modelInfosToConfigs projects full provider.ModelInfo capabilities (ID, context window, efforts, default effort) into ProviderModelConfigDTO rows.
// modelInfosToConfigs 将 provider.ModelInfo 的完整能力元数据（真实 ID、上下文窗口、支持思考档位与默认档位）投影为前端模型配置行。
func modelInfosToConfigs(models []provider.ModelInfo) []ProviderModelConfigDTO {
	if len(models) == 0 {
		return nil
	}
	out := make([]ProviderModelConfigDTO, 0, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			id = strings.TrimSpace(m.NativeID)
		}
		label := strings.TrimSpace(m.DisplayName)
		if label == "" {
			label = strings.TrimSpace(m.NativeID)
		}
		if label == "" {
			label = id
		}
		efforts := make([]string, 0, len(m.Caps.Efforts))
		for _, ef := range m.Caps.Efforts {
			if s := strings.TrimSpace(string(ef)); s != "" {
				efforts = append(efforts, s)
			}
		}
		out = append(out, ProviderModelConfigDTO{
			ID:            id,
			Label:         label,
			ContextWindow: m.Caps.ContextWindow, LongContextThreshold: m.Caps.LongContextThreshold,
			MaxOutput:        m.Caps.MaxOutput,
			Efforts:          efforts,
			DefaultReasoning: string(m.Caps.DefaultEffort),
			SupportsImages:   m.Caps.Images,
		})
	}
	return out
}
