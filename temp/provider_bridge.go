/*
    WITTYCODE APPLICATION

	Temporary Strangler-Fig bridge exposing Go core/provider Switcher, OAuth panels, and BYOK store

    File    : temp/provider_bridge.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 17:05
	Note	: Delete with package temp once Wails replaces Electron and Python is retired.
*/

package temp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/grok"
)

// region Globals -----------------------------------------------------------

// envRefExtractPattern extracts variable names from "${VAR}" strings in provider drafts.
// envRefExtractPattern 从设置页传入的 "${VAR}" 字符串中提取环境变量名。
var envRefExtractPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)}`)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// ProviderBundle groups the Go core/provider Switcher and concrete backends mounted onto Bridge.
// ProviderBundle 打包挂载到临时 Bridge 的 Go core/provider Switcher、HTTP 客户端与各具体后端实例。
type ProviderBundle struct {
	Switcher      *provider.Switcher
	API           *api.Client
	GPT           *gpt.Client
	Grok          *grok.Client
	ACP           *acp.Host
	HTTP          *provider.HTTPClient
	Locale        *locale.Router
	ProfileDir    string
	SettingsPath  string
	SpecCachePath string
	SpecSourceURL string
}

// callSignatureEntry stores the provider-native signature and origin emitted for one tool call ID.
// callSignatureEntry 保存某次工具调用 ID 对应的原厂签名（如 Gemini thoughtSignature）与来源域名。
type callSignatureEntry struct {
	signature string
	origin    string
}

// providerHost coordinates native Go RPC handlers and loopback HTTP callbacks for core/provider.
// providerHost 协调 core/provider 的原生 Go 桌面 RPC 处理器与回环 HTTP 回调路由。
type providerHost struct {
	bridge *Bridge
	bundle ProviderBundle
	router *locale.Router
	loc    *locale.Locale

	catalogVersion atomic.Int64
	specSyncing    atomic.Bool

	sigMu    sync.Mutex
	sigCache map[string]callSignatureEntry
	sigOrder []string

	discMu            sync.RWMutex
	discoveredEfforts map[string]modelEffortsView

	prefsMu              sync.Mutex
	gptEnabled           bool
	gptWelcomed          bool
	gptPrefsPath         string
	antigravityEnabled   bool
	antigravityPath      string
	antigravityPrefsPath string
	settingsPath         string
	interfaceCfg         interfaceSettings
}

// interfaceSettings holds user-configurable UI presentation preferences persisted in settings.json.
// interfaceSettings 保存持久化到 settings.json "interface" 节的界面显示偏好（语言、明暗配色、字体、字号与缩放）。
type interfaceSettings struct {
	Language       string  `json:"language"`
	Theme          string  `json:"theme"`
	FontFamily     string  `json:"fontFamily"`
	MonoFontFamily string  `json:"monoFontFamily"`
	FontSize       int     `json:"fontSize"`
	Zoom           float64 `json:"zoom"`
}

// interfaceSettingsPatch carries optional field updates submitted by the Interface Settings UI.
// interfaceSettingsPatch 承载界面设置面板提交的增量更新字段（nil 表示保持原值不变）。
type interfaceSettingsPatch struct {
	Language       *string  `json:"language,omitempty"`
	Theme          *string  `json:"theme,omitempty"`
	FontFamily     *string  `json:"fontFamily,omitempty"`
	MonoFontFamily *string  `json:"monoFontFamily,omitempty"`
	FontSize       *int     `json:"fontSize,omitempty"`
	Zoom           *float64 `json:"zoom,omitempty"`
	Reset          bool     `json:"reset,omitempty"`
}

// interfaceStateView returns active interface settings, supported Desktop languages, and the active catalog.
// interfaceStateView 返回当前界面设置、桌面端可用语言列表与当前语言词表，支撑界面即时热切换。
type interfaceStateView struct {
	Settings      interfaceSettings `json:"settings"`
	Languages     []string          `json:"languages"`
	LanguageNames map[string]string `json:"languageNames"`
	Catalog       map[string]string `json:"catalog"`
}

// chatGPTPrefsFile persists ChatGPT Plan UI toggle preferences inside the profile directory.
// chatGPTPrefsFile 在配置目录持久化 ChatGPT Plan 的菜单显示开关与欢迎提示状态。
type chatGPTPrefsFile struct {
	Enabled  bool `json:"enabled"`
	Welcomed bool `json:"welcomed"`
}

// antigravityPrefsFile persists Antigravity ACP CLI toggle and optional executable path inside the profile directory.
// antigravityPrefsFile 在配置目录持久化 Antigravity ACP 的启用开关与可选自定义 CLI 路径。
type antigravityPrefsFile struct {
	Enabled bool   `json:"enabled"`
	Path    string `json:"path,omitempty"`
}

// antigravityModelView describes one selectable model exposed by the Antigravity ACP profile card.
// antigravityModelView 描述 Antigravity ACP 卡片上展示的单条可选模型摘要。
type antigravityModelView struct {
	ID            string `json:"id"`
	DisplayName   string `json:"displayName"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

// antigravityStateView reports Antigravity CLI detection status, configured path, toggle state, and discovered models.
// antigravityStateView 汇报 Antigravity CLI 的检测状态、实际/自定义路径、启用开关与可用模型列表。
type antigravityStateView struct {
	CLI     string                 `json:"cli"`
	CLIPath string                 `json:"cliPath"`
	Path    string                 `json:"path"`
	Enabled bool                   `json:"enabled"`
	Models  []antigravityModelView `json:"models"`
}

// enrichWindowItem identifies one external model (e.g. Factory Droid) whose context window should be enriched by Go.
// enrichWindowItem 描述单条待补齐上下文窗口的外部模型标识（如 Factory Droid 返回的 id 与 modelId）。
type enrichWindowItem struct {
	ID      string `json:"id"`
	ModelID string `json:"modelId,omitempty"`
}

// enrichWindowsRequest carries a batch of external model identifiers to resolve against Go's model spec catalog.
// enrichWindowsRequest 承载批量待查询上下文窗口上限的外部模型列表请求。
type enrichWindowsRequest struct {
	Models []enrichWindowItem `json:"models"`
}

// enrichWindowsResponse maps each resolved model ID to its context window in tokens.
// enrichWindowsResponse 返回每个已匹配模型 ID 到真实上下文窗口 token 上限的映射。
type enrichWindowsResponse struct {
	Windows map[string]int `json:"windows"`
}

// modelEffortsView describes the supported reasoning effort levels and default level for one API model in ProviderEditor.
// modelEffortsView 描述单个 API 模型在设置页编辑器中真实支持的思考档位列表与默认档位。
type modelEffortsView struct {
	Known   bool     `json:"known"`
	Efforts []string `json:"efforts"`
	Default string   `json:"default,omitempty"`
}

// modelEffortsQuery decodes a batch request from ProviderEditor asking Go which reasoning levels each model supports.
// modelEffortsQuery 解码设置页发来的批量思考档位查询请求（包含协议类型、Base URL 与模型 ID 列表）。
type modelEffortsQuery struct {
	Kind    string   `json:"kind"`
	BaseURL string   `json:"baseUrl"`
	Models  []string `json:"models"`
}

// modelEffortsResponse wraps per-model reasoning capability views returned to ProviderEditor.
// modelEffortsResponse 包装回传给设置页编辑器的逐模型思考档位能力映射。
type modelEffortsResponse struct {
	Models map[string]modelEffortsView `json:"models"`
}

// chatGPTSavedAccountView matches desktop/frontend/types.ts ChatGPTSavedAccount.
// chatGPTSavedAccountView 对应前端 ChatGPTSavedAccount 账号列表项结构。
type chatGPTSavedAccountView struct {
	ClientID    string `json:"clientId"`
	Label       string `json:"label"`
	SignedIn    bool   `json:"signedIn"`
	PlanEnabled bool   `json:"planEnabled"`
	Active      bool   `json:"active"`
}

// chatGPTAccountView matches desktop/frontend/types.ts ChatGPTAccount (always setting available=true).
// chatGPTAccountView 对应前端 ChatGPTAccount 结构（始终显式返回 available=true，防止卡片消失）。
type chatGPTAccountView struct {
	Auth        string                    `json:"auth"`
	Email       string                    `json:"email"`
	PlanEnabled bool                      `json:"planEnabled"`
	ClientID    string                    `json:"clientId,omitempty"`
	Accounts    []chatGPTSavedAccountView `json:"accounts"`
	Enabled     bool                      `json:"enabled"`
	Welcomed    bool                      `json:"welcomed"`
	Available   bool                      `json:"available"`
	SigningIn   bool                      `json:"signingIn,omitempty"`
}

// grokAccountView matches desktop/frontend/protocol.ts GrokAccount.
// grokAccountView 对应前端 GrokAccount 结构。
type grokAccountView struct {
	Auth    string `json:"auth"`
	Code    string `json:"code"`
	CanOpen bool   `json:"canOpen"`
	Error   string `json:"error"`
}

// apiKeySlotView describes one named key slot shown by ProvidersPage without exposing secrets.
// apiKeySlotView 描述展示在前端的命名密钥槽位元数据（绝不暴露明文或密文）。
type apiKeySlotView struct {
	Name string `json:"name"`
}

// apiHeaderView matches {k, v} header pairs exchanged with ProviderEditor.
// apiHeaderView 对应设置页编辑器的 {k, v} 自定义请求头条目。
type apiHeaderView struct {
	K string `json:"k"`
	V string `json:"v"`
}

// apiBedrockView matches the Bedrock sub-object in desktop/frontend/types.ts ApiProvider.
// apiBedrockView 对应前端 ApiProvider 中的 Bedrock 子配置块。
type apiBedrockView struct {
	Method  string `json:"method"`
	Region  string `json:"region"`
	Profile string `json:"profile"`
}

// apiModelView matches desktop/frontend/types.ts ApiModel.
// apiModelView 对应前端 ApiModel 单条模型配置行。
type apiModelView struct {
	ID               string `json:"id"`
	DisplayName      string `json:"displayName"`
	ContextWindow    int    `json:"contextWindow,omitempty"`
	MaxOutput        int    `json:"maxOutput,omitempty"`
	Reasoning        string `json:"reasoning"`
	Images           bool   `json:"images"`
	SelectedKeyIndex int    `json:"selectedKeyIndex,omitempty"`
}

// apiProviderView matches desktop/frontend/types.ts ApiProvider.
// apiProviderView 对应前端设置页展示的 ApiProvider 聚合视图。
type apiProviderView struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Kind          string           `json:"kind"`
	BaseURL       string           `json:"baseUrl"`
	KeyMode       string           `json:"keyMode"`
	KeyHint       string           `json:"keyHint"`
	AvailableKeys []apiKeySlotView `json:"availableKeys,omitempty"`
	Bearer        bool             `json:"bearer,omitempty"`
	Bedrock       *apiBedrockView  `json:"bedrock,omitempty"`
	Models        []apiModelView   `json:"models"`
	Headers       []apiHeaderView  `json:"headers"`
	ExtraArgs     string           `json:"extraArgs"`
	ReasoningArgs string           `json:"reasoningArgs,omitempty"`
}

// providerDraftKeyEdit matches newApiKeys entries sent by ProviderEditor on save/test/listModels.
// providerDraftKeyEdit 对应设置页提交保存或测试连接时的密钥编辑项。
type providerDraftKeyEdit struct {
	Name        string `json:"name"`
	Key         string `json:"key,omitempty"`
	StoredIndex *int   `json:"storedIndex,omitempty"`
}

// providerDraftPayload matches desktop/frontend/types.ts ProviderDraft.
// providerDraftPayload 对应前端提交的 ProviderDraft 表单草稿。
type providerDraftPayload struct {
	apiProviderView
	NewAPIKeys []providerDraftKeyEdit `json:"newApiKeys,omitempty"`
}

// providerTestResult matches desktop/frontend/protocol.ts TestResult.
// providerTestResult 对应前端「测试连接」按钮期望的 TestResult 结构。
type providerTestResult struct {
	OK     bool     `json:"ok"`
	Text   string   `json:"text"`
	MS     *int64   `json:"ms"`
	Models []string `json:"models"`
}

// remoteModelView matches desktop/frontend/types.ts RemoteModel.
// remoteModelView 对应前端「获取模型列表」期望的 RemoteModel 条目。
type remoteModelView struct {
	ID            string `json:"id"`
	ContextWindow int    `json:"contextWindow,omitempty"`
	ContextSource string `json:"contextSource,omitempty"`
	MaxOutput     int    `json:"maxOutput,omitempty"`
}

// providerStatusResp reports the Go core/provider runtime status over loopback HTTP and stdio RPC.
// providerStatusResp 汇报 Go 版 core/provider 运行状态、已注册后端与模型目录版本号。
type providerStatusResp struct {
	OK             bool     `json:"ok"`
	Runtime        string   `json:"runtime"`
	Backends       []string `json:"backends"`
	CatalogVersion int64    `json:"catalogVersion"`
}

// providerModelsResp wraps Switcher.Models output and account snapshots for JSON HTTP consumers.
// providerModelsResp 包装 Switcher.Models 返回的聚合模型目录、版本号与当前订阅/ACP 账号状态。
type providerModelsResp struct {
	Version     int64                 `json:"version"`
	Models      []provider.ModelInfo  `json:"models"`
	ChatGPT     *chatGPTAccountView   `json:"chatgpt,omitempty"`
	Grok        *grokAccountView      `json:"grok,omitempty"`
	Antigravity *antigravityStateView `json:"antigravity,omitempty"`
	Warning     string                `json:"warning,omitempty"`
}

// streamBridgeRequest accepts either a native Go provider.Request or legacy Python request fields.
// streamBridgeRequest 同时兼容原生 Go provider.Request 与旧版 Python 推理请求字段。
type streamBridgeRequest struct {
	ModelID      string              `json:"modelId"`
	Model        string              `json:"model"`
	Instructions string              `json:"instructions"`
	Messages     []provider.Message  `json:"messages"`
	Input        []json.RawMessage   `json:"input"`
	Tools        []json.RawMessage   `json:"tools"`
	Effort       string              `json:"effort"`
	WCEffort     string              `json:"wc_reasoning_effort"`
	Reasoning    *bridgeReasoningArg `json:"reasoning"`
	SessionID    string              `json:"sessionId"`
	WCSession    string              `json:"wc_session"`
	ServiceTier  string              `json:"serviceTier"`
	ServiceTierS string              `json:"service_tier"`
	WorkingDir   string              `json:"workingDir"`
}

// bridgeReasoningArg decodes optional OpenAI-style reasoning effort sent by legacy Python.
// bridgeReasoningArg 解码旧版 Python 请求中嵌套的 reasoning.effort 参数。
type bridgeReasoningArg struct {
	Effort  string `json:"effort"`
	Summary string `json:"summary"`
}

// streamBridgeFrame encodes one NDJSON line emitted back to Python from provider.ModelData.
// streamBridgeFrame 表示通过 NDJSON 回传给 Python 的单条统一 ModelData 帧。
type streamBridgeFrame struct {
	Kind         string                    `json:"kind"`
	ItemID       string                    `json:"itemId,omitempty"`
	Text         string                    `json:"text,omitempty"`
	Reasoning    *provider.ReasoningOpaque `json:"reasoning,omitempty"`
	ToolCall     *provider.ToolCall        `json:"toolCall,omitempty"`
	ToolProgress *provider.ToolProgress    `json:"toolProgress,omitempty"`
	Usage        *provider.Usage           `json:"usage,omitempty"`
	Finish       *provider.FinishInfo      `json:"finish,omitempty"`
	Error        *bridgeErrorPayload       `json:"error,omitempty"`
}

// bridgeErrorPayload carries normalized provider.Error fields across the loopback HTTP boundary.
// bridgeErrorPayload 将标准化 provider.Error 字段跨本地 HTTP 边界传回调用方。
type bridgeErrorPayload struct {
	Kind        string `json:"kind"`
	Provider    string `json:"provider,omitempty"`
	StatusCode  int    `json:"statusCode,omitempty"`
	Message     string `json:"message"`
	Retryable   bool   `json:"retryable,omitempty"`
	RequestSent bool   `json:"requestSent,omitempty"`
}

// legacyInputItem decodes one item from legacy Python's OpenAI Responses "input" list.
// legacyInputItem 解码旧版 Python Responses 风格 "input" 数组中的单条历史项。
type legacyInputItem struct {
	Type             string          `json:"type"`
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content"`
	CallID           string          `json:"call_id"`
	Name             string          `json:"name"`
	Arguments        string          `json:"arguments"`
	Output           string          `json:"output"`
	EncryptedContent string          `json:"encrypted_content"`
	Signature        string          `json:"signature"`
	Origin           string          `json:"origin"`
	Summary          []struct {
		Text string `json:"text"`
	} `json:"summary"`
}

// legacyContentPart decodes one text/image part inside a legacy Python input message.
// legacyContentPart 解码旧版 Python 消息中的文本或图片内容块。
type legacyContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL string `json:"image_url"`
}

// legacyToolDecl decodes flat or nested function tool declarations from legacy Python.
// legacyToolDecl 解码旧版 Python 传入的扁平或嵌套函数工具定义。
type legacyToolDecl struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      *bool           `json:"strict"`
	Function    *struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
		Strict      *bool           `json:"strict"`
	} `json:"function"`
}

//endregion -----------------------------------------------------------------
// region Constructors & Mounting -------------------------------------------

// MountProviderCallbacks attaches Go's core/provider Switcher streaming and status endpoints onto Bridge.
// MountProviderCallbacks 仅挂载 core/provider Switcher 的基础状态、模型目录与流式推理接口。
func MountProviderCallbacks(bridge *Bridge, switcher *provider.Switcher) {
	MountProviderHost(bridge, ProviderBundle{Switcher: switcher})
}

// MountProviderHost attaches Go's core/provider Switcher and full desktop settings/auth RPCs
// (chatgpt.*, grok.*, providers.*) onto Bridge.
// MountProviderHost 将 Go 版 core/provider Switcher 及设置页全量 RPC（chatgpt.*、grok.*、providers.*）挂载到 Bridge。
func MountProviderHost(bridge *Bridge, bundle ProviderBundle) {
	if bridge == nil || bundle.Switcher == nil {
		return
	}

	router := bundle.Locale
	if router == nil {
		router = bridge.Locale()
	}
	if router == nil {
		router = locale.MustNewRouter(locale.BaseLanguage)
	}

	h := &providerHost{
		bridge:             bridge,
		bundle:             bundle,
		router:             router,
		loc:                locale.MustNewLocale(router, locale.SurfaceDesktop),
		sigCache:           make(map[string]callSignatureEntry),
		discoveredEfforts:  make(map[string]modelEffortsView),
		gptEnabled:         true,
		gptWelcomed:        false,
		antigravityEnabled: true,
		interfaceCfg:       defaultInterfaceSettings(),
	}
	h.catalogVersion.Store(1)
	h.settingsPath = strings.TrimSpace(bundle.SettingsPath)
	if h.settingsPath == "" && strings.TrimSpace(bundle.ProfileDir) != "" {
		h.settingsPath = filepath.Join(bundle.ProfileDir, "settings.json")
	}
	h.loadInterfaceSettings()
	if strings.TrimSpace(bundle.ProfileDir) != "" {
		h.gptPrefsPath = filepath.Join(bundle.ProfileDir, "chatgpt_prefs.json")
		h.loadGPTPrefs()
		h.antigravityPrefsPath = filepath.Join(bundle.ProfileDir, "antigravity_prefs.json")
		h.loadAntigravityPrefs()
		if bundle.ACP != nil && h.antigravityPath != "" {
			bundle.ACP.SetProfilePath("antigravity", h.antigravityPath)
		}
	}

	openExternal := func(rawURL string) error {
		return bridge.NotifyHost("shell.openExternal", map[string]string{"url": rawURL})
	}
	if bundle.GPT != nil {
		bundle.GPT.SetOpenBrowser(openExternal)
	}
	if bundle.Grok != nil {
		bundle.Grok.SetOpenBrowser(openExternal)
		bundle.Grok.SetOnChanged(h.bumpCatalog)
	}

	statusPayload := func() providerStatusResp {
		return providerStatusResp{
			OK:             true,
			Runtime:        "wittycode-go",
			Backends:       registeredBackendNames(bundle.Switcher),
			CatalogVersion: h.catalogVersion.Load(),
		}
	}

	// Native Go stdio RPCs.
	bridge.HandleCall("provider.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return statusPayload(), nil
	})
	if bundle.GPT != nil {
		h.mountChatGPTRPCs()
	}
	if bundle.Grok != nil {
		h.mountGrokRPCs()
	}
	if bundle.API != nil {
		h.mountProviderEditorRPCs()
	}
	if bundle.ACP != nil {
		h.mountAntigravityRPCs()
	}
	h.mountInterfaceRPCs()
	h.mountEnvStatusTunnelRPC()

	// Authenticated loopback HTTP callbacks for Python sidecar sync & inference.
	bridge.HandleCallback("GET /v1/provider/status", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeBridgeJSON(w, http.StatusOK, statusPayload())
	}))
	bridge.HandleCallback("GET /v1/provider/models", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeBridgeJSON(w, http.StatusOK, h.modelsResponse(r.Context(), r.URL.Query().Get("scope")))
	}))
	bridge.HandleCallback("GET /v1/provider/chatgpt", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeBridgeJSON(w, http.StatusOK, h.chatGPTView())
	}))
	bridge.HandleCallback("GET /v1/provider/grok", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeBridgeJSON(w, http.StatusOK, h.grokView(r.Context()))
	}))
	bridge.HandleCallback("GET /v1/provider/antigravity", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
		writeBridgeJSON(w, http.StatusOK, h.antigravityView(r.Context(), refresh))
	}))
	bridge.HandleCallback("GET /v1/provider/providers", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeBridgeJSON(w, http.StatusOK, h.apiProvidersView())
	}))
	bridge.HandleCallback("POST /v1/provider/enrich-windows", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.handleEnrichWindowsHTTP(w, r)
	}))
	bridge.HandleCallback("POST /v1/provider/stream", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.handleProviderStreamHTTP(w, r)
	}))

	// Sync public model thinking-level / capability catalog asynchronously on startup (TTL-cached on disk).
	h.triggerSpecSync(false)
}

//endregion -----------------------------------------------------------------
// region ChatGPT Plan RPC Handlers -----------------------------------------

// mountChatGPTRPCs registers ChatGPT.* desktop commands directly onto Go's core/provider/gpt.
// mountChatGPTRPCs 将 ChatGPT.* 桌面命令直接绑定到 Go 版 core/provider/gpt（恒定输出 available=true）。
func (h *providerHost) mountChatGPTRPCs() {
	h.bridge.HandleCall("chatgpt.account", func(_ context.Context, _ json.RawMessage) (any, error) {
		return h.chatGPTView(), nil
	})

	h.bridge.HandleCall("chatgpt.login", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Add          bool `json:"add"`
			ForceConsent bool `json:"forceConsent"`
		}
		_ = json.Unmarshal(params, &req)

		if _, err := h.bundle.GPT.StartSignInWithOptions(ctx, gpt.SignInOptions{
			Add:          req.Add,
			ForceConsent: req.ForceConsent,
		}); err != nil {
			h.emitChatGPTAccount(h.chatGPTView())
			return nil, err
		}

		// Immediately broadcast signing-in state with available=true so the card stays visible.
		h.emitChatGPTAccount(h.chatGPTView())

		if _, err := h.bundle.GPT.WaitSignIn(ctx); err != nil {
			h.emitChatGPTAccount(h.chatGPTView())
			return nil, err
		}

		h.bumpCatalog()
		view := h.chatGPTView()
		h.emitChatGPTAccount(view)
		return view, nil
	})

	h.bridge.HandleCall("chatgpt.cancelLogin", func(_ context.Context, _ json.RawMessage) (any, error) {
		_ = h.bundle.GPT.CancelSignIn()
		view := h.chatGPTView()
		h.emitChatGPTAccount(view)
		return view, nil
	})

	h.bridge.HandleCall("chatgpt.logout", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			ClientID string `json:"clientId"`
		}
		_ = json.Unmarshal(params, &req)
		if err := h.bundle.GPT.SignOutAccount(ctx, req.ClientID); err != nil {
			return nil, err
		}
		h.bumpCatalog()
		view := h.chatGPTView()
		h.emitChatGPTAccount(view)
		return view, nil
	})

	h.bridge.HandleCall("chatgpt.use", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			ClientID string `json:"clientId"`
		}
		if err := json.Unmarshal(params, &req); err != nil || strings.TrimSpace(req.ClientID) == "" {
			return nil, h.loc.Error("provider.chatgpt.missing_client_id")
		}
		if err := h.bundle.GPT.UseAccount(req.ClientID); err != nil {
			return nil, err
		}
		h.bumpCatalog()
		view := h.chatGPTView()
		h.emitChatGPTAccount(view)
		return view, nil
	})

	h.bridge.HandleCall("chatgpt.setEnabled", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			On bool `json:"on"`
		}
		_ = json.Unmarshal(params, &req)
		h.prefsMu.Lock()
		h.gptEnabled = req.On
		h.saveGPTPrefsLocked()
		h.prefsMu.Unlock()

		h.bumpCatalog()
		view := h.chatGPTView()
		h.emitChatGPTAccount(view)
		return view, nil
	})

	h.bridge.HandleCall("chatgpt.welcomed", func(_ context.Context, _ json.RawMessage) (any, error) {
		h.prefsMu.Lock()
		h.gptWelcomed = true
		h.saveGPTPrefsLocked()
		h.prefsMu.Unlock()

		view := h.chatGPTView()
		h.emitChatGPTAccount(view)
		return view, nil
	})
}

// bumpCatalog increments the monotonic catalog revision so the Python ModelMenu refreshes live.
// bumpCatalog 递增单调目录版本号，触发 Python 侧 ModelMenu 自动重建模型目录并推送给前端。
func (h *providerHost) bumpCatalog() {
	h.catalogVersion.Add(1)
}

// triggerSpecSync asynchronously refreshes the local model-specs-cache.json from the public catalog when stale.
// Deduplicated via specSyncing; bumps catalogVersion only when fresh specs were downloaded so the menu updates live.
// triggerSpecSync 在本地规格缓存缺失或过期时异步同步公开模型能力目录，下载完成后递增版本号触发界面无感刷新。
func (h *providerHost) triggerSpecSync(force bool) {
	if h == nil || strings.TrimSpace(h.bundle.SpecSourceURL) == "" {
		return
	}
	if !h.specSyncing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer h.specSyncing.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, updated, err := provider.SyncRemoteSpecs(
			ctx,
			h.bundle.HTTP,
			h.bundle.SpecSourceURL,
			h.bundle.SpecCachePath,
			provider.DefaultSpecCacheTTL,
			force,
		)
		if err == nil && updated {
			h.bumpCatalog()
		}
	}()
}

// modelsResponse builds the /v1/provider/models payload scoped to "local" (api+grok, non-blocking),
// "gpt" (ChatGPT Plan with bounded timeout), or full (all backends, deduplicated by model ID).
// modelsResponse 按 scope（"local" 仅本地 api/grok 不阻塞、"gpt" 仅查 ChatGPT Plan、或全量去重）构造模型目录响应。
func (h *providerHost) modelsResponse(ctx context.Context, scope string) providerModelsResp {
	resp := providerModelsResp{
		Version: h.catalogVersion.Load(),
	}
	if h.bundle.GPT != nil {
		v := h.chatGPTView()
		resp.ChatGPT = &v
	}
	if h.bundle.Grok != nil {
		v := h.grokView(ctx)
		resp.Grok = &v
	}
	if h.bundle.ACP != nil {
		v := h.antigravityCachedView()
		resp.Antigravity = &v
	}

	var collected []provider.ModelInfo
	var warnings []string

	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "local":
		if h.bundle.API != nil {
			if rows, err := h.bundle.API.Models(ctx); err == nil {
				collected = append(collected, rows...)
			} else {
				warnings = append(warnings, err.Error())
			}
		}
		if h.bundle.Grok != nil && resp.Grok != nil && resp.Grok.Auth == "signed-in" {
			if rows, err := h.bundle.Grok.Models(ctx); err == nil {
				collected = append(collected, rows...)
			} else {
				warnings = append(warnings, err.Error())
			}
		}
		if h.bundle.ACP != nil && h.isAntigravityEnabled() {
			collected = append(collected, h.bundle.ACP.CachedProfileModels("antigravity")...)
		}
	case "gpt":
		if h.bundle.GPT != nil {
			gptCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if rows, err := h.bundle.GPT.Models(gptCtx); err == nil {
				collected = append(collected, rows...)
			} else {
				warnings = append(warnings, err.Error())
			}
		}
	default:
		fullCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		rows, err := h.bundle.Switcher.Models(fullCtx)
		collected = append(collected, rows...)
		if err != nil {
			warnings = append(warnings, err.Error())
		}
	}

	seen := make(map[string]struct{}, len(collected))
	deduped := make([]provider.ModelInfo, 0, len(collected))
	for _, m := range collected {
		if _, dup := seen[m.ID]; dup {
			continue
		}
		seen[m.ID] = struct{}{}
		deduped = append(deduped, m)
	}
	resp.Models = deduped
	if len(warnings) > 0 {
		resp.Warning = strings.Join(warnings, "; ")
	}
	return resp
}

// emitChatGPTAccount broadcasts a ChatGPT Plan account snapshot using Electron's "accounts" event envelope.
// emitChatGPTAccount 使用 Electron 前端识别的 "accounts" 事件信封广播 ChatGPT Plan 账号状态。
func (h *providerHost) emitChatGPTAccount(view chatGPTAccountView) {
	_ = h.bridge.Emit("accounts", map[string]any{"chatgpt": view})
}

// chatGPTView builds the frontend ChatGPTAccount snapshot with Available guaranteed true.
// chatGPTView 构造前端 ChatGPTAccount 视图并强制保证 available=true，彻底杜绝卡片消失问题。
func (h *providerHost) chatGPTView() chatGPTAccountView {
	h.prefsMu.Lock()
	enabled := h.gptEnabled
	welcomed := h.gptWelcomed
	h.prefsMu.Unlock()

	if h.bundle.GPT == nil {
		return chatGPTAccountView{
			Auth:      "signed-out",
			Accounts:  []chatGPTSavedAccountView{},
			Available: false,
			Welcomed:  true,
		}
	}

	signingIn := h.bundle.GPT.SigningIn()
	activeID := h.bundle.GPT.Store().ActiveID()
	records := h.bundle.GPT.Store().ListAccounts()

	accounts := make([]chatGPTSavedAccountView, 0, len(records))
	var activeRec *gpt.AccountRecord
	for i := range records {
		r := records[i]
		isActive := r.ClientID == activeID
		if isActive {
			copied := r
			activeRec = &copied
		}
		accounts = append(accounts, chatGPTSavedAccountView{
			ClientID:    r.ClientID,
			Label:       r.Label(),
			SignedIn:    r.SignedIn(),
			PlanEnabled: r.PlanEnabled(),
			Active:      isActive,
		})
	}

	view := chatGPTAccountView{
		Auth:      "signed-out",
		Accounts:  accounts,
		Enabled:   enabled,
		Welcomed:  welcomed,
		Available: true,
		SigningIn: signingIn,
	}
	if activeRec != nil && activeRec.SignedIn() {
		view.Auth = "signed-in"
		view.Email = activeRec.Email
		view.PlanEnabled = activeRec.PlanEnabled()
		view.ClientID = activeRec.ClientID
	} else if signingIn {
		view.Auth = "signing-in"
	}
	return view
}

// loadGPTPrefs loads saved ChatGPT UI preferences if present.
// loadGPTPrefs 读取持久化的 ChatGPT 面板显示偏好设置。
func (h *providerHost) loadGPTPrefs() {
	if h.gptPrefsPath == "" {
		return
	}
	raw, err := os.ReadFile(h.gptPrefsPath)
	if err != nil {
		return
	}
	var p chatGPTPrefsFile
	if json.Unmarshal(raw, &p) == nil {
		h.gptEnabled = p.Enabled
		h.gptWelcomed = p.Welcomed
	}
}

// saveGPTPrefsLocked persists ChatGPT UI preferences while prefsMu is held.
// saveGPTPrefsLocked 在持有 prefsMu 时将 ChatGPT 面板偏好原子写入磁盘。
func (h *providerHost) saveGPTPrefsLocked() {
	if h.gptPrefsPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(h.gptPrefsPath), 0o700)
	raw, err := json.MarshalIndent(chatGPTPrefsFile{Enabled: h.gptEnabled, Welcomed: h.gptWelcomed}, "", "  ")
	if err != nil {
		return
	}
	tmp := h.gptPrefsPath + ".tmp"
	if os.WriteFile(tmp, append(raw, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, h.gptPrefsPath)
	}
}

//endregion -----------------------------------------------------------------
// region Grok Device Sign-In RPC Handlers ----------------------------------

// mountGrokRPCs registers grok.* desktop commands directly onto Go's core/provider/grok.
// mountGrokRPCs 将 grok.* 设备码登录命令直接绑定到 Go 版 core/provider/grok。
func (h *providerHost) mountGrokRPCs() {
	h.bridge.HandleCall("grok.account", func(ctx context.Context, _ json.RawMessage) (any, error) {
		return h.grokView(ctx), nil
	})

	h.bridge.HandleCall("grok.login", func(ctx context.Context, _ json.RawMessage) (any, error) {
		if _, err := h.bundle.Grok.StartSignIn(ctx); err != nil {
			return grokAccountView{Auth: "signed-out", Error: err.Error()}, nil
		}
		return h.grokView(ctx), nil
	})

	h.bridge.HandleCall("grok.reopen", func(ctx context.Context, _ json.RawMessage) (any, error) {
		_ = h.bundle.Grok.ReopenBrowser()
		return h.grokView(ctx), nil
	})

	h.bridge.HandleCall("grok.cancelLogin", func(ctx context.Context, _ json.RawMessage) (any, error) {
		_ = h.bundle.Grok.CancelSignIn()
		return h.grokView(ctx), nil
	})

	h.bridge.HandleCall("grok.logout", func(ctx context.Context, _ json.RawMessage) (any, error) {
		if err := h.bundle.Grok.SignOut(ctx); err != nil {
			return nil, err
		}
		return h.grokView(ctx), nil
	})
}

// grokView projects Go grok.Client AccountStatus into the frontend GrokAccount JSON shape.
// grokView 将 Go grok.Client 状态投影为前端 GrokCard 期望的 GrokAccount 结构。
func (h *providerHost) grokView(ctx context.Context) grokAccountView {
	if h.bundle.Grok == nil {
		return grokAccountView{Auth: "signed-out"}
	}
	st, err := h.bundle.Grok.AccountStatus(ctx)
	if err != nil {
		return grokAccountView{Auth: "signed-out", Error: err.Error()}
	}
	auth := "signed-out"
	switch st.State {
	case "signed_in":
		auth = "signed-in"
	case "signing_in":
		auth = "signing-in"
	}
	return grokAccountView{
		Auth:    auth,
		Code:    st.UserCode,
		CanOpen: st.VerifyURL != "",
		Error:   st.ErrorText,
	}
}

//endregion -----------------------------------------------------------------
// region BYOK API Provider Editor RPC Handlers -----------------------------

// mountProviderEditorRPCs registers providers.* desktop commands directly onto Go's core/provider/api.
// mountProviderEditorRPCs 将设置页 providers.* 命令直接切到 Go 版 core/provider/api（含原生 Gemini 与 SecretBox）。
func (h *providerHost) mountProviderEditorRPCs() {
	h.bridge.HandleCall("providers.test", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Draft providerDraftPayload `json:"draft"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return providerTestResult{OK: false, Text: h.loc.Text("provider.config.invalid_format")}, nil
		}
		return h.handleProviderTest(ctx, req.Draft), nil
	})

	h.bridge.HandleCall("providers.listModels", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Draft providerDraftPayload `json:"draft"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, h.loc.Error("provider.config.invalid_format")
		}
		return h.handleProviderListModels(ctx, req.Draft)
	})

	h.bridge.HandleCall("providers.save", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Draft providerDraftPayload `json:"draft"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, h.loc.Error("provider.config.invalid_format")
		}
		return h.handleProviderSave(req.Draft)
	})

	h.bridge.HandleCall("providers.remove", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &req); err != nil || strings.TrimSpace(req.ID) == "" {
			return nil, h.loc.Error("provider.config.missing_id")
		}
		if err := h.bundle.API.RemoveProvider(req.ID); err != nil {
			return nil, err
		}
		h.bumpCatalog()
		return nil, nil
	})
}

// mountEnvStatusTunnelRPC serves normal providers.envStatus lookups and tunnels temporary Electron HTML card calls
// for Antigravity ACP through Electron's existing command allowlist without editing legacy commands.js.
// mountEnvStatusTunnelRPC 处理常规环境变量状态查询，同时复用意图白名单内的 providers.envStatus 隧道承载 Antigravity 前端卡片操作（零改动旧仓库）。
func (h *providerHost) mountEnvStatusTunnelRPC() {
	h.bridge.HandleCall("providers.envStatus", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Names []string `json:"names"`
		}
		_ = json.Unmarshal(params, &req)
		if len(req.Names) > 0 {
			switch req.Names[0] {
			case "__acp__:antigravity:account":
				refresh := len(req.Names) > 1 && req.Names[1] == "refresh"
				return h.antigravityView(ctx, refresh), nil
			case "__acp__:antigravity:configure":
				var cfg struct {
					Enabled *bool   `json:"enabled"`
					Path    *string `json:"path"`
				}
				if len(req.Names) > 1 {
					if err := json.Unmarshal([]byte(req.Names[1]), &cfg); err != nil {
						return nil, h.loc.Error("provider.antigravity.invalid_config")
					}
				}
				return h.configureAntigravity(ctx, cfg.Enabled, cfg.Path), nil
			case "__meta__:model:efforts":
				var q modelEffortsQuery
				if len(req.Names) > 1 {
					if err := json.Unmarshal([]byte(req.Names[1]), &q); err != nil {
						return nil, h.loc.Error("provider.model.invalid_efforts_query")
					}
				}
				return h.resolveEditorModelEfforts(q), nil
			case "__ui__:interface:get":
				return h.interfaceView(), nil
			case "__ui__:interface:set":
				var patch interfaceSettingsPatch
				if len(req.Names) > 1 {
					if err := json.Unmarshal([]byte(req.Names[1]), &patch); err != nil {
						return nil, h.loc.Error("settings.interface.invalid_payload")
					}
				}
				return h.updateInterfaceSettings(patch)
			}
		}
		if h.bundle.API == nil {
			return map[string]string{}, nil
		}
		return h.bundle.API.EnvStatus(req.Names), nil
	})
}

// mountAntigravityRPCs registers native antigravity.account and antigravity.configure desktop RPCs onto Go core/provider/acp.
// mountAntigravityRPCs 注册原生 antigravity.account 与 antigravity.configure 命令，对接 Go core/provider/acp。
func (h *providerHost) mountAntigravityRPCs() {
	h.bridge.HandleCall("antigravity.account", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Refresh bool `json:"refresh"`
		}
		_ = json.Unmarshal(params, &req)
		return h.antigravityView(ctx, req.Refresh), nil
	})

	h.bridge.HandleCall("antigravity.configure", func(ctx context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Enabled *bool   `json:"enabled"`
			Path    *string `json:"path"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, h.loc.Error("provider.antigravity.invalid_config")
		}
		return h.configureAntigravity(ctx, req.Enabled, req.Path), nil
	})
}

// mountInterfaceRPCs registers native interface.get and interface.set desktop RPCs backed by core/locale and settings.json.
// mountInterfaceRPCs 注册原生 interface.get 与 interface.set 桌面命令，联动 core/locale 与 settings.json 持久化。
func (h *providerHost) mountInterfaceRPCs() {
	h.bridge.HandleCall("interface.get", func(_ context.Context, _ json.RawMessage) (any, error) {
		return h.interfaceView(), nil
	})

	h.bridge.HandleCall("interface.set", func(_ context.Context, params json.RawMessage) (any, error) {
		var patch interfaceSettingsPatch
		if err := json.Unmarshal(params, &patch); err != nil {
			return nil, h.loc.Error("settings.interface.invalid_payload")
		}
		return h.updateInterfaceSettings(patch)
	})
}

// defaultInterfaceSettings returns the canonical default interface preferences (en-US, system theme, 15px, 100% zoom).
// defaultInterfaceSettings 返回标准默认界面设置（基准语言 en-US、跟随系统主题、15px 字号与 100% 缩放）。
func defaultInterfaceSettings() interfaceSettings {
	return interfaceSettings{
		Language:       locale.BaseLanguage,
		Theme:          "system",
		FontFamily:     "",
		MonoFontFamily: "",
		FontSize:       15,
		Zoom:           1.0,
	}
}

// normalizeInterfaceSettings clamps numeric ranges and validates language and theme values.
// normalizeInterfaceSettings 校验并规范化语言、明暗主题、字体名长度、字号与缩放比例边界。
func (h *providerHost) normalizeInterfaceSettings(cfg interfaceSettings) interfaceSettings {
	def := defaultInterfaceSettings()
	cfg.Language = h.router.ResolveLanguage(locale.SurfaceDesktop, cfg.Language)
	switch strings.ToLower(strings.TrimSpace(cfg.Theme)) {
	case "light", "dark", "system":
		cfg.Theme = strings.ToLower(strings.TrimSpace(cfg.Theme))
	default:
		cfg.Theme = def.Theme
	}
	cfg.FontFamily = strings.TrimSpace(cfg.FontFamily)
	if len(cfg.FontFamily) > 200 {
		cfg.FontFamily = cfg.FontFamily[:200]
	}
	cfg.MonoFontFamily = strings.TrimSpace(cfg.MonoFontFamily)
	if len(cfg.MonoFontFamily) > 200 {
		cfg.MonoFontFamily = cfg.MonoFontFamily[:200]
	}
	if cfg.FontSize == 0 {
		cfg.FontSize = def.FontSize
	} else if cfg.FontSize < 12 {
		cfg.FontSize = 12
	} else if cfg.FontSize > 22 {
		cfg.FontSize = 22
	}
	if cfg.Zoom == 0 {
		cfg.Zoom = def.Zoom
	} else if cfg.Zoom < 0.80 {
		cfg.Zoom = 0.80
	} else if cfg.Zoom > 1.50 {
		cfg.Zoom = 1.50
	}
	return cfg
}

// loadInterfaceSettings reads interface preferences from settings.json (if present) and aligns the active locale router.
// loadInterfaceSettings 从 settings.json 读取界面偏好并同步到当前多语言路由器。
func (h *providerHost) loadInterfaceSettings() {
	cfg := defaultInterfaceSettings()
	if h.settingsPath != "" {
		if raw, err := os.ReadFile(h.settingsPath); err == nil {
			var doc struct {
				Language  string             `json:"language"`
				Interface *interfaceSettings `json:"interface"`
			}
			if json.Unmarshal(raw, &doc) == nil {
				if doc.Interface != nil {
					cfg = *doc.Interface
				}
				if strings.TrimSpace(cfg.Language) == "" && strings.TrimSpace(doc.Language) != "" {
					cfg.Language = doc.Language
				}
			}
		}
	}
	cfg = h.normalizeInterfaceSettings(cfg)

	h.prefsMu.Lock()
	h.interfaceCfg = cfg
	h.prefsMu.Unlock()
	h.router.SetLanguage(cfg.Language)
}

// interfaceView builds a snapshot of current interface settings, available Desktop languages, and active catalog.
// interfaceView 构造当前界面偏好、桌面端可选语言列表及激活词表的完整视图快照。
func (h *providerHost) interfaceView() interfaceStateView {
	h.prefsMu.Lock()
	cfg := h.interfaceCfg
	h.prefsMu.Unlock()

	langs := h.router.Languages(locale.SurfaceDesktop)
	langNames := make(map[string]string, len(langs))
	for _, code := range langs {
		name := h.router.TextIn(locale.SurfaceDesktop, code, "meta.language_name")
		if name == "meta.language_name" {
			name = code
		}
		langNames[code] = name
	}

	return interfaceStateView{
		Settings:      cfg,
		Languages:     langs,
		LanguageNames: langNames,
		Catalog:       h.router.Catalog(locale.SurfaceDesktop, cfg.Language),
	}
}

// updateInterfaceSettings applies patch, switches the live locale router immediately, and persists settings.json atomically.
// updateInterfaceSettings 合并界面设置增量补丁、热切换 Go 侧多语言路由器并原子写回 settings.json。
func (h *providerHost) updateInterfaceSettings(patch interfaceSettingsPatch) (interfaceStateView, error) {
	h.prefsMu.Lock()
	next := h.interfaceCfg
	if patch.Reset {
		next = defaultInterfaceSettings()
	} else {
		if patch.Language != nil {
			next.Language = *patch.Language
		}
		if patch.Theme != nil {
			next.Theme = *patch.Theme
		}
		if patch.FontFamily != nil {
			next.FontFamily = *patch.FontFamily
		}
		if patch.MonoFontFamily != nil {
			next.MonoFontFamily = *patch.MonoFontFamily
		}
		if patch.FontSize != nil {
			next.FontSize = *patch.FontSize
		}
		if patch.Zoom != nil {
			next.Zoom = *patch.Zoom
		}
	}
	next = h.normalizeInterfaceSettings(next)
	settingsPath := h.settingsPath
	if settingsPath != "" {
		if err := saveInterfaceSettingsFile(settingsPath, next); err != nil {
			h.prefsMu.Unlock()
			return interfaceStateView{}, h.loc.WrapError(err, "settings.interface.save_failed", locale.NewArg("detail", err.Error()))
		}
	}
	h.interfaceCfg = next
	h.prefsMu.Unlock()

	h.router.SetLanguage(next.Language)
	return h.interfaceView(), nil
}

// saveInterfaceSettingsFile merges interface settings into settings.json without discarding unrelated legacy fields.
// saveInterfaceSettingsFile 将界面设置合并写回 settings.json（保留原有其他设置字段）并通过临时文件原子替换。
func saveInterfaceSettingsFile(path string, cfg interfaceSettings) error {
	doc := make(map[string]json.RawMessage)
	if raw, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(raw)) != "" {
		_ = json.Unmarshal(raw, &doc)
	}
	ifaceBytes, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode interface settings: %w", err)
	}
	langBytes, err := json.Marshal(cfg.Language)
	if err != nil {
		return fmt.Errorf("encode interface language: %w", err)
	}
	doc["interface"] = ifaceBytes
	doc["language"] = langBytes

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create settings dir: %w", err)
	}
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings.json: %w", err)
	}
	payload = append(payload, '\n')

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return fmt.Errorf("write settings temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace settings.json: %w", err)
	}
	return nil
}

// isAntigravityEnabled returns whether the Antigravity ACP models toggle is enabled.
// isAntigravityEnabled 返回用户是否开启了在模型菜单中显示 Antigravity 模型。
func (h *providerHost) isAntigravityEnabled() bool {
	h.prefsMu.Lock()
	enabled := h.antigravityEnabled
	h.prefsMu.Unlock()
	return enabled
}

// configureAntigravity updates Antigravity enabled flag and/or explicit binary path, persists prefs, and refreshes catalog.
// configureAntigravity 更新 Antigravity 启用开关或自定义路径、持久化配置并递增目录版本号通知界面刷新。
func (h *providerHost) configureAntigravity(ctx context.Context, enabled *bool, path *string) antigravityStateView {
	h.prefsMu.Lock()
	if enabled != nil {
		h.antigravityEnabled = *enabled
	}
	if path != nil {
		h.antigravityPath = strings.TrimSpace(*path)
	}
	explicitPath := h.antigravityPath
	h.saveAntigravityPrefsLocked()
	h.prefsMu.Unlock()

	if h.bundle.ACP != nil && path != nil {
		h.bundle.ACP.SetProfilePath("antigravity", explicitPath)
	}

	view := h.antigravityView(ctx, path != nil || (enabled != nil && *enabled))
	h.bumpCatalog()
	_ = h.bridge.Emit("accounts", map[string]any{"antigravity": view})
	return view
}

// antigravityCachedView builds a non-blocking Antigravity ACP status snapshot using cached models.
// antigravityCachedView 非阻塞地构造 Antigravity ACP 状态快照（不额外拉起子进程探测）。
func (h *providerHost) antigravityCachedView() antigravityStateView {
	h.prefsMu.Lock()
	enabled := h.antigravityEnabled
	configuredPath := h.antigravityPath
	h.prefsMu.Unlock()

	view := antigravityStateView{
		CLI:     "missing",
		Path:    configuredPath,
		Enabled: enabled,
		Models:  []antigravityModelView{},
	}
	if h.bundle.ACP == nil {
		return view
	}
	found, binPath, explicitPath, _ := h.bundle.ACP.ProfileStatus("antigravity")
	if explicitPath != "" {
		view.Path = explicitPath
	}
	if !found {
		return view
	}
	view.CLI = "found"
	view.CLIPath = binPath
	for _, m := range h.bundle.ACP.CachedProfileModels("antigravity") {
		view.Models = append(view.Models, antigravityModelView{
			ID:            m.ID,
			DisplayName:   m.DisplayName,
			ContextWindow: m.Caps.ContextWindow,
		})
	}
	return view
}

// antigravityView detects the Antigravity CLI binary and optionally probes its ACP model catalog.
// antigravityView 检测本机 Antigravity CLI（agy）并在 refresh 时执行 ACP 模型探测。
func (h *providerHost) antigravityView(ctx context.Context, refresh bool) antigravityStateView {
	h.prefsMu.Lock()
	enabled := h.antigravityEnabled
	configuredPath := h.antigravityPath
	h.prefsMu.Unlock()

	view := antigravityStateView{
		CLI:     "missing",
		Path:    configuredPath,
		Enabled: enabled,
		Models:  []antigravityModelView{},
	}
	if h.bundle.ACP == nil {
		return view
	}
	found, binPath, explicitPath, _ := h.bundle.ACP.ProfileStatus("antigravity")
	if explicitPath != "" {
		view.Path = explicitPath
	}
	if !found {
		if refresh {
			h.bumpCatalog()
		}
		return view
	}
	view.CLI = "found"
	view.CLIPath = binPath

	var models []provider.ModelInfo
	if refresh {
		models, _ = h.bundle.ACP.ProbeModels(ctx, "antigravity", true)
		h.bumpCatalog()
	} else {
		models = h.bundle.ACP.CachedProfileModels("antigravity")
	}
	for _, m := range models {
		view.Models = append(view.Models, antigravityModelView{
			ID:            m.ID,
			DisplayName:   m.DisplayName,
			ContextWindow: m.Caps.ContextWindow,
		})
	}
	return view
}

// loadAntigravityPrefs loads saved Antigravity ACP preferences if present in the profile directory.
// loadAntigravityPrefs 读取配置目录中持久化的 Antigravity ACP 开关与自定义路径。
func (h *providerHost) loadAntigravityPrefs() {
	if h.antigravityPrefsPath == "" {
		return
	}
	raw, err := os.ReadFile(h.antigravityPrefsPath)
	if err != nil {
		return
	}
	var p antigravityPrefsFile
	if json.Unmarshal(raw, &p) == nil {
		h.antigravityEnabled = p.Enabled
		h.antigravityPath = strings.TrimSpace(p.Path)
	}
}

// saveAntigravityPrefsLocked persists Antigravity ACP preferences atomically while prefsMu is held.
// saveAntigravityPrefsLocked 在持有 prefsMu 时原子落盘 Antigravity ACP 偏好配置。
func (h *providerHost) saveAntigravityPrefsLocked() {
	if h.antigravityPrefsPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(h.antigravityPrefsPath), 0o700)
	raw, err := json.MarshalIndent(antigravityPrefsFile{
		Enabled: h.antigravityEnabled,
		Path:    h.antigravityPath,
	}, "", "  ")
	if err != nil {
		return
	}
	tmp := h.antigravityPrefsPath + ".tmp"
	if os.WriteFile(tmp, append(raw, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, h.antigravityPrefsPath)
	}
}

// handleEnrichWindowsHTTP resolves context window limits for external CLI models (such as Factory Droid)
// against Go's live-synced model-specs-cache.json and builtin model_specs.json catalog.
// handleEnrichWindowsHTTP 为外部 CLI 模型（如未返回 contextWindow 的 Factory Droid）批量查询 Go 规格缓存补齐上下文窗口上限。
func (h *providerHost) handleEnrichWindowsHTTP(w http.ResponseWriter, r *http.Request) {
	var req enrichWindowsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024*1024)).Decode(&req); err != nil {
		writeBridgeJSON(w, http.StatusBadRequest, bridgeErrorPayload{
			Kind:    string(provider.ErrInvalidRequest),
			Message: fmt.Sprintf("decode enrich-windows request: %v", err),
		})
		return
	}
	windows := make(map[string]int, len(req.Models))
	for _, item := range req.Models {
		id := strings.TrimSpace(item.ID)
		modelID := strings.TrimSpace(item.ModelID)
		key := id
		if key == "" {
			key = modelID
		}
		if key == "" || strings.EqualFold(id, "auto") || strings.EqualFold(modelID, "auto") {
			continue
		}
		var win int
		if modelID != "" {
			if spec, ok := provider.LookupBuiltinSpec(modelID); ok && spec.ContextWindow > 0 {
				win = spec.ContextWindow
			}
		}
		if win == 0 && id != "" && id != modelID {
			if spec, ok := provider.LookupBuiltinSpec(id); ok && spec.ContextWindow > 0 {
				win = spec.ContextWindow
			}
		}
		if win > 0 {
			windows[key] = win
		}
	}
	writeBridgeJSON(w, http.StatusOK, enrichWindowsResponse{Windows: windows})
}

// handleProviderTest checks connectivity and auth latency via Go core/provider/api without extra probes.
// handleProviderTest 仅通过 Go core/provider/api 测试目标接口连通性与延迟，不附带额外探针或模型目录拉取。
func (h *providerHost) handleProviderTest(ctx context.Context, draft providerDraftPayload) providerTestResult {
	kind := api.RouteKind(strings.TrimSpace(draft.Kind))
	if kind == api.RouteBedrock {
		return providerTestResult{OK: false, Text: h.loc.Text("provider.test.bedrock_save_first")}
	}
	apiKey, err := h.resolveDraftKey(draft)
	if err != nil {
		return providerTestResult{OK: false, Text: h.loc.FormatError(err)}
	}
	headers := draftHeadersWithAuth(draft, apiKey)
	elapsed, err := h.bundle.API.TestConnection(ctx, kind, draft.BaseURL, apiKey, headers)
	if err != nil {
		return providerTestResult{OK: false, Text: h.loc.FormatError(err)}
	}
	ms := elapsed.Milliseconds()
	return providerTestResult{
		OK:   true,
		Text: h.loc.Text("provider.test.connected", locale.NewIntArg("ms", ms)),
		MS:   &ms,
	}
}

// handleProviderListModels fetches remote /models metadata and merges builtin capability specs.
// handleProviderListModels 直接请求远端 /models 拉取模型列表并结合内置规格表补齐上下文窗口信息。
func (h *providerHost) handleProviderListModels(ctx context.Context, draft providerDraftPayload) ([]remoteModelView, error) {
	kind := api.RouteKind(strings.TrimSpace(draft.Kind))
	apiKey, err := h.resolveDraftKey(draft)
	if err != nil {
		return nil, err
	}
	headers := draftHeadersWithAuth(draft, apiKey)
	models, err := h.bundle.API.Discover(ctx, kind, draft.BaseURL, apiKey, headers)
	if err != nil {
		return nil, err
	}
	out := make([]remoteModelView, 0, len(models))
	h.discMu.Lock()
	if h.discoveredEfforts == nil {
		h.discoveredEfforts = make(map[string]modelEffortsView)
	}
	for _, m := range models {
		key := strings.ToLower(strings.TrimSpace(m.NativeID))
		if key != "" {
			if len(m.Caps.Efforts) > 0 {
				effs := make([]string, 0, len(m.Caps.Efforts))
				for _, e := range m.Caps.Efforts {
					effs = append(effs, string(e))
				}
				h.discoveredEfforts[key] = modelEffortsView{
					Known:   true,
					Efforts: effs,
					Default: string(m.Caps.DefaultEffort),
				}
			} else if isNonThinkingModelID(key) {
				h.discoveredEfforts[key] = modelEffortsView{Known: true, Efforts: []string{}}
			}
		}
		row := remoteModelView{
			ID:            m.NativeID,
			ContextWindow: m.Caps.ContextWindow,
			MaxOutput:     m.Caps.MaxOutput,
		}
		if m.Caps.ContextWindow > 0 {
			if m.Caps.ContextSource == "catalog" {
				row.ContextSource = "catalog"
			} else {
				row.ContextSource = "server"
			}
		}
		out = append(out, row)
	}
	h.discMu.Unlock()
	return out, nil
}

// resolveEditorModelEfforts computes real supported reasoning effort levels for each model row in ProviderEditor
// using discovered server metadata, online-synced/builtin model specs, and vendor-specific rules.
// resolveEditorModelEfforts 结合远端探测结果、在线/内置规格缓存与厂商规则，为设置页每个模型行返回真实支持的思考档位列表。
func (h *providerHost) resolveEditorModelEfforts(q modelEffortsQuery) modelEffortsResponse {
	kind := api.RouteKind(strings.TrimSpace(q.Kind))
	baseURL := strings.TrimSpace(q.BaseURL)
	out := make(map[string]modelEffortsView, len(q.Models))

	for _, rawID := range q.Models {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		lower := strings.ToLower(id)

		// 1. Live server discovery cache from providers.listModels (highest fidelity).
		h.discMu.RLock()
		disc, hasDisc := h.discoveredEfforts[lower]
		h.discMu.RUnlock()
		if hasDisc && disc.Known {
			out[id] = disc
			continue
		}

		// 2. Non-thinking media/audio/embedding models expose no reasoning levels.
		if isNonThinkingModelID(lower) {
			out[id] = modelEffortsView{Known: true, Efforts: []string{}}
			continue
		}

		// 3. Online-synced model-specs-cache.json or builtin model_specs.json exact/variant match.
		if spec, ok := provider.LookupBuiltinSpec(id); ok && len(spec.Efforts) > 0 {
			effs := make([]string, 0, len(spec.Efforts))
			for _, e := range provider.ParseEfforts(spec.Efforts) {
				effs = append(effs, string(e))
			}
			out[id] = modelEffortsView{
				Known:   true,
				Efforts: effs,
				Default: string(provider.NormalizeEffort(spec.DefaultEffort)),
			}
			continue
		}

		// 4. Known vendor family fallback (Gemini / Anthropic / Bedrock / OpenAI); unknown generic gateways stay unrestricted.
		if isKnownEffortVendor(kind, baseURL, lower) {
			supported, def := api.ResolveModelEfforts(kind, baseURL, id, provider.EffortDefault, true)
			effs := make([]string, 0, len(supported))
			for _, e := range supported {
				effs = append(effs, string(e))
			}
			out[id] = modelEffortsView{
				Known:   true,
				Efforts: effs,
				Default: string(def),
			}
			continue
		}

		out[id] = modelEffortsView{Known: false, Efforts: []string{}}
	}
	return modelEffortsResponse{Models: out}
}

// isNonThinkingModelID reports whether a model ID clearly denotes an image, audio, TTS, embedding, or music generator.
// isNonThinkingModelID 判断模型 ID 是否明确属于生图、语音、TTS、音乐或向量模型（此类模型不支持思考档位）。
func isNonThinkingModelID(lowerID string) bool {
	for _, token := range []string{
		"-image", "-tts", "-transcribe", "lyria-", "imagen-",
		"embedding", "nano-banana", "whisper", "robotics-er",
	} {
		if strings.Contains(lowerID, token) {
			return true
		}
	}
	return false
}

// isKnownEffortVendor reports whether a model or endpoint belongs to a vendor whose reasoning effort set is well-defined.
// isKnownEffortVendor 判断模型或接口是否属于思考档位规范明确的厂商（Gemini、Anthropic、Bedrock、OpenAI）。
func isKnownEffortVendor(kind api.RouteKind, baseURL, lowerID string) bool {
	lowURL := strings.ToLower(baseURL)
	if kind == api.RouteGemini || kind == api.RouteAnthropic || kind == api.RouteBedrock || kind == api.RouteOpenAI {
		return true
	}
	if strings.Contains(lowURL, "generativelanguage.googleapis.com") ||
		strings.Contains(lowURL, "aiplatform.googleapis.com") ||
		strings.Contains(lowURL, "api.anthropic.com") ||
		strings.Contains(lowURL, "api.openai.com") {
		return true
	}
	return strings.HasPrefix(lowerID, "gemini-") ||
		strings.HasPrefix(lowerID, "gemma-4") ||
		strings.HasPrefix(lowerID, "claude-") ||
		strings.HasPrefix(lowerID, "gpt-5") ||
		strings.HasPrefix(lowerID, "gpt-6") ||
		strings.HasPrefix(lowerID, "o1") ||
		strings.HasPrefix(lowerID, "o3") ||
		strings.HasPrefix(lowerID, "o4")
}

// draftHeadersWithAuth merges user-defined draft headers with Anthropic Bearer mode when enabled.
// draftHeadersWithAuth 合并草稿自定义请求头，并在启用 Anthropic Bearer 鉴权时附带 Authorization 头。
func draftHeadersWithAuth(draft providerDraftPayload, apiKey string) map[string]string {
	headers := draftHeadersMap(draft.Headers)
	if api.RouteKind(strings.TrimSpace(draft.Kind)) == api.RouteAnthropic && draft.Bearer && apiKey != "" {
		if headers == nil {
			headers = make(map[string]string, 1)
		}
		if _, hasAuth := headers["Authorization"]; !hasAuth {
			headers["Authorization"] = "Bearer " + apiKey
		}
	}
	return headers
}

// handleProviderSave saves one ProviderDraft into models.json and providers.json using Go SecretBox.
// handleProviderSave 使用 Go SecretBox 加密直填密钥并原子写入 models.json 与 providers.json。
func (h *providerHost) handleProviderSave(draft providerDraftPayload) (apiProviderView, error) {
	kind := api.RouteKind(strings.TrimSpace(draft.Kind))
	baseURL := strings.TrimSpace(draft.BaseURL)
	if kind != api.RouteBedrock && baseURL == "" {
		return apiProviderView{}, h.loc.Error("provider.save.missing_base_url")
	}
	if len(draft.Models) == 0 {
		return apiProviderView{}, h.loc.Error("provider.save.missing_models")
	}

	// Prepare credentials according to keyMode (env, none, protected via SecretBox).
	var rawAPIKey string
	var sealedSlots []api.SealedKeySlot
	switch strings.TrimSpace(draft.KeyMode) {
	case "env":
		rawAPIKey = formatEnvHint(draft.KeyHint)
	case "protected":
		existingSlots := h.existingSealedSlots(draft.ID)
		for _, edit := range draft.NewAPIKeys {
			if strings.TrimSpace(edit.Key) != "" {
				cipher, err := h.bundle.API.SealKey(strings.TrimSpace(edit.Key), kind, baseURL)
				if err != nil {
					return apiProviderView{}, h.loc.WrapError(err, "provider.save.seal_key_failed", locale.NewArg("detail", err.Error()))
				}
				sealedSlots = append(sealedSlots, api.SealedKeySlot{Name: strings.TrimSpace(edit.Name), Ciphertext: cipher})
			} else if edit.StoredIndex != nil && *edit.StoredIndex >= 0 && *edit.StoredIndex < len(existingSlots) {
				slot := existingSlots[*edit.StoredIndex]
				slot.Name = strings.TrimSpace(edit.Name)
				sealedSlots = append(sealedSlots, slot)
			}
		}
		if len(sealedSlots) == 0 && len(existingSlots) > 0 {
			sealedSlots = existingSlots
		}
		if len(sealedSlots) == 0 {
			return apiProviderView{}, h.loc.Error("provider.save.missing_api_key")
		}
	case "inline":
		rawAPIKey = h.existingInlineKey(draft.ID)
	}

	var extraArgs json.RawMessage
	if trimmed := strings.TrimSpace(draft.ExtraArgs); trimmed != "" {
		if !json.Valid([]byte(trimmed)) {
			return apiProviderView{}, h.loc.Error("provider.save.invalid_extra_args")
		}
		extraArgs = json.RawMessage(trimmed)
	}
	var reasoningArgs map[string]json.RawMessage
	if trimmed := strings.TrimSpace(draft.ReasoningArgs); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &reasoningArgs); err != nil {
			return apiProviderView{}, h.loc.Error("provider.save.invalid_reasoning_args")
		}
	}

	headers := draftHeadersMap(draft.Headers)
	var bedrockRec *api.RawBedrockRecord
	if kind == api.RouteBedrock && draft.Bedrock != nil {
		bedrockRec = &api.RawBedrockRecord{
			AuthMethod: draft.Bedrock.Method,
			AWSRegion:  draft.Bedrock.Region,
			AWSProfile: draft.Bedrock.Profile,
		}
	}

	// Remove previous entries belonging to this provider ID before appending updated rows.
	if err := h.bundle.API.RemoveProvider(draft.ID); err != nil {
		return apiProviderView{}, err
	}
	doc, err := h.bundle.API.LoadDocument()
	if err != nil {
		return apiProviderView{}, err
	}

	for _, m := range draft.Models {
		modelID := strings.TrimSpace(m.ID)
		if modelID == "" {
			continue
		}
		noImg := !m.Images
		authMode := ""
		if draft.Bearer && kind == api.RouteAnthropic {
			authMode = "bearer"
		}
		reasoning := strings.TrimSpace(m.Reasoning)
		if eff := provider.NormalizeEffort(reasoning); eff != provider.EffortDefault {
			_, clamped := api.ResolveModelEfforts(kind, baseURL, modelID, eff, false)
			reasoning = string(clamped)
		}
		doc.CustomModels = append(doc.CustomModels, api.RawModelRecord{
			Model:            modelID,
			DisplayName:      strings.TrimSpace(m.DisplayName),
			Provider:         string(kind),
			BaseURL:          baseURL,
			APIKey:           rawAPIKey,
			SealedKeys:       sealedSlots,
			SelectedKeyIndex: m.SelectedKeyIndex,
			AuthMode:         authMode,
			MaxContextLimit:  m.ContextWindow,
			MaxOutputTokens:  m.MaxOutput,
			ReasoningEffort:  reasoning,
			NoImageSupport:   &noImg,
			ExtraHeaders:     headers,
			ExtraArgs:        extraArgs,
			ReasoningArgs:    reasoningArgs,
			Bedrock:          bedrockRec,
		})
	}
	if err := h.bundle.API.SaveModels(doc); err != nil {
		return apiProviderView{}, err
	}

	sidecars := h.bundle.API.LoadSidecarList()
	region := ""
	if bedrockRec != nil {
		region = bedrockRec.AWSRegion
	}
	sidecars = append(sidecars, api.SidecarRecord{
		ID:      draft.ID,
		Name:    strings.TrimSpace(draft.Name),
		Kind:    string(kind),
		BaseURL: baseURL,
		Region:  region,
	})
	if err := h.bundle.API.SaveSidecar(sidecars); err != nil {
		return apiProviderView{}, err
	}
	h.bumpCatalog()
	// Refresh online thinking-level / capability cache in background if any newly saved model is unknown locally.
	for _, m := range draft.Models {
		if _, ok := provider.LookupBuiltinSpec(m.ID); !ok {
			h.triggerSpecSync(false)
			break
		}
	}

	for _, pv := range h.apiProvidersView() {
		if pv.ID == draft.ID {
			return pv, nil
		}
	}
	return draft.apiProviderView, nil
}

// apiProvidersView converts Go api.Client groups into frontend ApiProvider JSON structs.
// apiProvidersView 将 Go api.Client 中的模型分组转换为前端设置页 ApiProvider 列表。
func (h *providerHost) apiProvidersView() []apiProviderView {
	if h.bundle.API == nil {
		return []apiProviderView{}
	}
	groups, err := h.bundle.API.Providers()
	if err != nil {
		return []apiProviderView{}
	}
	out := make([]apiProviderView, 0, len(groups))
	for _, g := range groups {
		if len(g.Models) == 0 {
			continue
		}
		first := g.Models[0]
		keyMode := "none"
		keyHint := ""
		var availKeys []apiKeySlotView
		if len(first.SealedKeys) > 0 {
			keyMode = "protected"
			for _, sk := range first.SealedKeys {
				availKeys = append(availKeys, apiKeySlotView{Name: sk.Name})
			}
		} else if first.SealedKey != "" {
			keyMode = "protected"
			availKeys = []apiKeySlotView{{Name: ""}}
		} else if first.APIKeyRaw != "" {
			if envRefExtractPattern.MatchString(first.APIKeyRaw) {
				keyMode = "env"
				keyHint = first.APIKeyRaw
			} else {
				keyMode = "inline"
				keyHint = maskKeyHint(first.APIKeyRaw)
			}
		}

		models := make([]apiModelView, 0, len(g.Models))
		for _, m := range g.Models {
			models = append(models, apiModelView{
				ID:               m.NativeModel,
				DisplayName:      m.DisplayName,
				ContextWindow:    m.MaxContextLimit,
				MaxOutput:        m.MaxOutputTokens,
				Reasoning:        string(m.DefaultEffort),
				Images:           m.SupportsImages,
				SelectedKeyIndex: m.SelectedKeyIndex,
			})
		}

		headers := make([]apiHeaderView, 0, len(first.ExtraHeaders))
		for k, v := range first.ExtraHeaders {
			headers = append(headers, apiHeaderView{K: k, V: v})
		}

		viewKind := string(g.Kind)
		if g.Kind == api.RouteGemini {
			// Legacy Electron KIND_INFO only lists 4 protocol kinds; Go auto-routes Gemini/Vertex by URL or key.
			viewKind = string(api.RouteChat)
		}
		pv := apiProviderView{
			ID:            g.ID,
			Name:          g.Name,
			Kind:          viewKind,
			BaseURL:       g.BaseURL,
			KeyMode:       keyMode,
			KeyHint:       keyHint,
			AvailableKeys: availKeys,
			Bearer:        first.BearerAuth,
			Models:        models,
			Headers:       headers,
			ExtraArgs:     strings.TrimSpace(string(first.ExtraArgs)),
		}
		if g.Kind == api.RouteBedrock && first.Bedrock != nil {
			pv.Bedrock = &apiBedrockView{
				Method:  first.Bedrock.AuthMethod,
				Region:  first.Bedrock.AWSRegion,
				Profile: first.Bedrock.AWSProfile,
			}
		}
		out = append(out, pv)
	}
	return out
}

// resolveDraftKey obtains the plaintext key for a draft during test/listModels.
// resolveDraftKey 在「测试连接」或「拉取模型」时按草稿的密钥模式解析明文密钥。
func (h *providerHost) resolveDraftKey(draft providerDraftPayload) (string, error) {
	switch strings.TrimSpace(draft.KeyMode) {
	case "none", "":
		return "", nil
	case "env":
		names := extractEnvNames(draft.KeyHint)
		if len(names) == 0 {
			return "", h.loc.Error("provider.env.missing_name")
		}
		if v, ok := h.bundle.API.LookupEnv(names[0]); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
		return "", h.loc.Error("provider.env.not_set", locale.NewArg("name", names[0]))
	case "protected":
		if len(draft.NewAPIKeys) > 0 {
			first := draft.NewAPIKeys[0]
			if strings.TrimSpace(first.Key) != "" {
				return strings.TrimSpace(first.Key), nil
			}
			if first.StoredIndex != nil {
				slots := h.existingSealedSlots(draft.ID)
				if *first.StoredIndex >= 0 && *first.StoredIndex < len(slots) {
					return h.bundle.API.UnsealKey(slots[*first.StoredIndex].Ciphertext, api.RouteKind(draft.Kind), draft.BaseURL)
				}
			}
		}
		slots := h.existingSealedSlots(draft.ID)
		if len(slots) > 0 {
			return h.bundle.API.UnsealKey(slots[0].Ciphertext, api.RouteKind(draft.Kind), draft.BaseURL)
		}
		return "", h.loc.Error("provider.save.missing_api_key")
	case "inline":
		return h.existingInlineKey(draft.ID), nil
	default:
		return "", nil
	}
}

// existingSealedSlots looks up SecretBox-sealed key slots already saved for providerID.
// existingSealedSlots 查找指定 Provider 已保存的 SecretBox 加密密钥槽位。
func (h *providerHost) existingSealedSlots(providerID string) []api.SealedKeySlot {
	groups, err := h.bundle.API.Providers()
	if err != nil {
		return nil
	}
	for _, g := range groups {
		if g.ID == providerID && len(g.Models) > 0 {
			if len(g.Models[0].SealedKeys) > 0 {
				return g.Models[0].SealedKeys
			}
			if g.Models[0].SealedKey != "" {
				return []api.SealedKeySlot{{Ciphertext: g.Models[0].SealedKey}}
			}
		}
	}
	return nil
}

// existingInlineKey looks up any legacy inline plaintext key saved for providerID.
// existingInlineKey 查找指定 Provider 已保存的旧版行内明文密钥。
func (h *providerHost) existingInlineKey(providerID string) string {
	groups, err := h.bundle.API.Providers()
	if err != nil {
		return ""
	}
	for _, g := range groups {
		if g.ID == providerID && len(g.Models) > 0 {
			return g.Models[0].APIKeyRaw
		}
	}
	return ""
}

//endregion -----------------------------------------------------------------
// region Streaming & Conversion Functions ----------------------------------

// rememberCallSignature caches provider-native tool call signatures (such as Gemini thoughtSignature)
// across turns when legacy Python drops signature fields during history round-trip.
// rememberCallSignature 在内存环形缓存中记录工具调用原厂签名（如 Gemini thoughtSignature），弥补旧版 Python 历史回放丢失签名的问题。
func (h *providerHost) rememberCallSignature(tc *provider.ToolCall) {
	if h == nil || tc == nil || tc.ID == "" || tc.Signature == "" {
		return
	}
	const maxCachedSignatures = 512
	h.sigMu.Lock()
	defer h.sigMu.Unlock()
	if h.sigCache == nil {
		h.sigCache = make(map[string]callSignatureEntry)
	}
	if _, exists := h.sigCache[tc.ID]; !exists {
		h.sigOrder = append(h.sigOrder, tc.ID)
		if len(h.sigOrder) > maxCachedSignatures {
			evict := h.sigOrder[0]
			h.sigOrder = h.sigOrder[1:]
			delete(h.sigCache, evict)
		}
	}
	h.sigCache[tc.ID] = callSignatureEntry{signature: tc.Signature, origin: tc.Origin}
}

// restoreCallSignatures backfills cached signatures onto unsigned ToolCall parts reconstructed from legacy Python input.
// restoreCallSignatures 为旧版 Python 回传的无签名 ToolCall 补回缓存的原厂签名与来源。
func (h *providerHost) restoreCallSignatures(messages []provider.Message) {
	if h == nil {
		return
	}
	h.sigMu.Lock()
	defer h.sigMu.Unlock()
	if len(h.sigCache) == 0 {
		return
	}
	for i := range messages {
		for j := range messages[i].Parts {
			tc := messages[i].Parts[j].ToolCall
			if tc == nil || tc.ID == "" || tc.Signature != "" {
				continue
			}
			if entry, ok := h.sigCache[tc.ID]; ok {
				tc.Signature = entry.signature
				if tc.Origin == "" {
					tc.Origin = entry.origin
				}
			}
		}
	}
}

// handleProviderStreamHTTP decodes a bridge stream request, invokes Switcher.Stream, and flushes NDJSON frames.
// handleProviderStreamHTTP 解析推理请求，调用 Switcher.Stream，并以 NDJSON 实时刷新回传每条 ModelData。
func (h *providerHost) handleProviderStreamHTTP(w http.ResponseWriter, r *http.Request) {
	var raw streamBridgeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024*1024)).Decode(&raw); err != nil {
		writeBridgeJSON(w, http.StatusBadRequest, bridgeErrorPayload{
			Kind:    string(provider.ErrInvalidRequest),
			Message: fmt.Sprintf("decode provider stream request: %v", err),
		})
		return
	}

	req := toProviderRequest(raw)
	h.restoreCallSignatures(req.Messages)
	flusher, _ := w.(http.Flusher)
	headersSent := false

	emit := func(data provider.ModelData) error {
		if data.Kind == provider.DataToolCallDone {
			h.rememberCallSignature(data.ToolCall)
		}
		if !headersSent {
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			headersSent = true
		}
		frame := streamBridgeFrame{
			Kind:         string(data.Kind),
			ItemID:       data.ItemID,
			Text:         data.Text,
			Reasoning:    data.Reasoning,
			ToolCall:     data.ToolCall,
			ToolProgress: data.ToolProgress,
			Usage:        data.Usage,
			Finish:       data.Finish,
		}
		line, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		line = append(line, '\n')
		if _, err := w.Write(line); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	var err error
	if strings.HasPrefix(req.ModelID, "acp:") {
		err = h.bundle.Switcher.RunAgent(r.Context(), req, emit, nil)
	} else {
		err = h.bundle.Switcher.Stream(r.Context(), req, emit)
	}
	if err == nil {
		return
	}

	errPayload := toBridgeError(err)
	if !headersSent {
		status := http.StatusBadGateway
		switch errPayload.Kind {
		case string(provider.ErrNotFound):
			status = http.StatusNotFound
		case string(provider.ErrAuth):
			status = http.StatusUnauthorized
		case string(provider.ErrInvalidRequest), string(provider.ErrContextLimit):
			status = http.StatusBadRequest
		case string(provider.ErrRateLimit):
			status = http.StatusTooManyRequests
		}
		writeBridgeJSON(w, status, errPayload)
		return
	}

	line, mErr := json.Marshal(streamBridgeFrame{Kind: "error", Error: &errPayload})
	if mErr == nil {
		_, _ = w.Write(append(line, '\n'))
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// toProviderRequest converts either Go-native or legacy Python request JSON into provider.Request.
// toProviderRequest 将原生 Go 或旧版 Python 格式的请求信封规整为统一的 provider.Request。
func toProviderRequest(raw streamBridgeRequest) provider.Request {
	modelID := strings.TrimSpace(raw.ModelID)
	if modelID == "" {
		modelID = strings.TrimSpace(raw.Model)
	}
	if strings.HasPrefix(modelID, "chatgpt:") {
		modelID = "gpt:" + strings.TrimPrefix(modelID, "chatgpt:")
	} else if strings.HasPrefix(modelID, "api:grok-subscription:") {
		modelID = "grok:" + strings.TrimPrefix(modelID, "api:grok-subscription:")
	} else if strings.HasPrefix(modelID, "api:antigravity:") {
		tail := strings.TrimSpace(strings.TrimPrefix(modelID, "api:antigravity:"))
		if tail == "" || strings.EqualFold(tail, "antigravity") || strings.EqualFold(tail, "default") {
			modelID = "acp:antigravity"
		} else {
			modelID = "acp:antigravity:" + tail
		}
	}
	sessionID := strings.TrimSpace(raw.SessionID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(raw.WCSession)
	}
	serviceTier := strings.TrimSpace(raw.ServiceTier)
	if serviceTier == "" {
		serviceTier = strings.TrimSpace(raw.ServiceTierS)
	}

	effortRaw := strings.TrimSpace(raw.Effort)
	if effortRaw == "" {
		effortRaw = strings.TrimSpace(raw.WCEffort)
	}
	if effortRaw == "" && raw.Reasoning != nil {
		effortRaw = strings.TrimSpace(raw.Reasoning.Effort)
	}

	messages := raw.Messages
	if len(messages) == 0 && len(raw.Input) > 0 {
		messages = convertLegacyInputs(raw.Input)
	}

	shape := provider.DefaultShape()
	if raw.Reasoning != nil && raw.Reasoning.Summary != "" {
		shape.ReasoningSummary = raw.Reasoning.Summary
	}

	return provider.Request{
		ModelID:      modelID,
		Instructions: raw.Instructions,
		Messages:     messages,
		Tools:        convertLegacyTools(raw.Tools),
		Effort:       provider.NormalizeEffort(effortRaw),
		SessionID:    sessionID,
		ServiceTier:  serviceTier,
		WorkingDir:   raw.WorkingDir,
		Shape:        shape,
	}
}

// convertLegacyInputs translates OpenAI Responses-shaped input arrays from Python into neutral Messages.
// convertLegacyInputs 将旧版 Python 的 Responses 风格 input 数组翻译为中立 provider.Message 切片。
func convertLegacyInputs(rawItems []json.RawMessage) []provider.Message {
	out := make([]provider.Message, 0, len(rawItems))
	callNames := make(map[string]string)
	for _, raw := range rawItems {
		var item legacyInputItem
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		switch item.Type {
		case "function_call":
			if item.CallID != "" && item.Name != "" {
				callNames[item.CallID] = item.Name
			}
			out = append(out, provider.Message{
				Role: provider.RoleAssistant,
				Parts: []provider.Part{{
					Kind: provider.PartToolCall,
					ToolCall: &provider.ToolCall{
						ID:        item.CallID,
						Name:      item.Name,
						Arguments: item.Arguments,
						Signature: item.Signature,
						Origin:    item.Origin,
					},
				}},
			})

		case "function_call_output":
			toolName := strings.TrimSpace(item.Name)
			if toolName == "" && item.CallID != "" {
				toolName = callNames[item.CallID]
			}
			out = append(out, provider.Message{
				Role: provider.RoleTool,
				Parts: []provider.Part{{
					Kind: provider.PartToolResult,
					ToolResult: &provider.ToolResult{
						CallID: item.CallID,
						Name:   toolName,
						Output: item.Output,
					},
				}},
			})

		case "reasoning":
			var sb strings.Builder
			for _, s := range item.Summary {
				sb.WriteString(s.Text)
			}
			var opaque *provider.ReasoningOpaque
			if item.EncryptedContent != "" || item.Signature != "" {
				opaque = &provider.ReasoningOpaque{
					Origin:           item.Origin,
					EncryptedContent: item.EncryptedContent,
					Signature:        item.Signature,
				}
			}
			out = append(out, provider.Message{
				Role: provider.RoleAssistant,
				Parts: []provider.Part{{
					Kind:      provider.PartReasoning,
					Reasoning: &provider.ReasoningPart{Text: sb.String(), Opaque: opaque},
				}},
			})

		default:
			role := provider.Role(strings.ToLower(strings.TrimSpace(item.Role)))
			if role == "" {
				role = provider.RoleUser
			}
			parts := parseLegacyContentParts(item.Content)
			if len(parts) > 0 {
				out = append(out, provider.Message{Role: role, Parts: parts})
			}
		}
	}
	return out
}

// parseLegacyContentParts decodes either a plain JSON string or typed content part array into provider.Part slices.
// parseLegacyContentParts 将字符串或对象数组形式的消息 content 解码为强类型 provider.Part 切片。
func parseLegacyContentParts(raw json.RawMessage) []provider.Part {
	if len(raw) == 0 {
		return nil
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		if plain == "" {
			return nil
		}
		return []provider.Part{{Kind: provider.PartText, Text: plain}}
	}

	var items []legacyContentPart
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	out := make([]provider.Part, 0, len(items))
	for _, it := range items {
		switch it.Type {
		case "input_image", "image_url":
			if it.ImageURL != "" {
				out = append(out, provider.Part{
					Kind:  provider.PartImage,
					Image: &provider.ImagePart{DataURL: it.ImageURL},
				})
			}
		default:
			if it.Text != "" {
				out = append(out, provider.Part{Kind: provider.PartText, Text: it.Text})
			}
		}
	}
	return out
}

// convertLegacyTools converts flat Responses or nested Chat tool declarations into provider.ToolDecl slices.
// convertLegacyTools 将 Responses 扁平或 Chat 嵌套格式的工具声明转为统一 provider.ToolDecl。
func convertLegacyTools(rawTools []json.RawMessage) []provider.ToolDecl {
	if len(rawTools) == 0 {
		return nil
	}
	out := make([]provider.ToolDecl, 0, len(rawTools))
	for _, raw := range rawTools {
		var t legacyToolDecl
		if json.Unmarshal(raw, &t) != nil {
			continue
		}
		if t.Function != nil && t.Function.Name != "" {
			out = append(out, provider.ToolDecl{
				Name:        t.Function.Name,
				Description: t.Function.Description,
				Parameters:  t.Function.Parameters,
				Strict:      t.Function.Strict,
			})
			continue
		}
		if t.Name != "" {
			out = append(out, provider.ToolDecl{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
				Strict:      t.Strict,
			})
		}
	}
	return out
}

// draftHeadersMap converts frontend [{k, v}] header pairs into a string map.
// draftHeadersMap 将前端传入的 [{k, v}] 请求头列表转换为键值对映射。
func draftHeadersMap(items []apiHeaderView) map[string]string {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]string, len(items))
	for _, it := range items {
		k := strings.TrimSpace(it.K)
		if k != "" {
			out[k] = it.V
		}
	}
	return out
}

// extractEnvNames parses variable names from either "VAR1, VAR2" or "${VAR1},${VAR2}" strings.
// extractEnvNames 兼容解析 "VAR1, VAR2" 或 "${VAR1},${VAR2}" 形式的环境变量名列表。
func extractEnvNames(hint string) []string {
	matches := envRefExtractPattern.FindAllStringSubmatch(hint, -1)
	if len(matches) > 0 {
		out := make([]string, 0, len(matches))
		for _, m := range matches {
			out = append(out, m[1])
		}
		return out
	}
	var out []string
	for _, part := range strings.Split(hint, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// formatEnvHint wraps comma-separated variable names into canonical "${VAR}" syntax for models.json.
// formatEnvHint 将逗号分隔的环境变量名统一包装为 models.json 标准的 "${VAR}" 格式。
func formatEnvHint(hint string) string {
	names := extractEnvNames(hint)
	if len(names) == 0 {
		return ""
	}
	wrapped := make([]string, 0, len(names))
	for _, n := range names {
		wrapped = append(wrapped, "${"+n+"}")
	}
	return strings.Join(wrapped, ",")
}

// maskKeyHint masks an inline plaintext key leaving only short prefix/suffix hints.
// maskKeyHint 对旧版行内明文密钥做脱敏展示，仅保留首尾少量字符。
func maskKeyHint(secret string) string {
	if len(secret) < 12 {
		return "••••••••"
	}
	return secret[:3] + "••••••••" + secret[len(secret)-4:]
}

// registeredBackendNames inspects Switcher for the canonical registered backend prefixes.
// registeredBackendNames 检查 Switcher 当前已注册的标准后端前缀清单。
func registeredBackendNames(s *provider.Switcher) []string {
	var out []string
	for _, name := range []string{"api", "gpt", "grok"} {
		if _, ok := s.StreamBackend(name); ok {
			out = append(out, name)
		}
	}
	if _, ok := s.AgentBackend("acp"); ok {
		out = append(out, "acp")
	}
	return out
}

// toBridgeError converts any error into a JSON-serializable bridgeErrorPayload.
// toBridgeError 将任意 Go 错误转换为可跨 HTTP 边界序列化的 bridgeErrorPayload。
func toBridgeError(err error) bridgeErrorPayload {
	var pe *provider.Error
	if errors.As(err, &pe) {
		return bridgeErrorPayload{
			Kind:        string(pe.Kind),
			Provider:    pe.Provider,
			StatusCode:  pe.StatusCode,
			Message:     pe.Message,
			Retryable:   pe.Retryable,
			RequestSent: pe.RequestSent,
		}
	}
	return bridgeErrorPayload{
		Kind:    string(provider.ErrProvider),
		Message: err.Error(),
	}
}

// writeBridgeJSON writes a compact JSON HTTP response with statusCode.
// writeBridgeJSON 以指定状态码输出 JSON HTTP 响应。
func writeBridgeJSON(w http.ResponseWriter, statusCode int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(v)
}

//endregion -----------------------------------------------------------------
