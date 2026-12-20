/*
    WITTYCODE APPLICATION

	ChatGPT Plan subscription backend using official Sign in with ChatGPT (SIWC) OAuth 2.0 PKCE

    File    : core/provider/gpt/gpt.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:35
	Note	: Implements provider.StreamBackend and provider.AuthBackend; delegates SSE wire framing to core/provider/wire.
*/

package gpt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"wittycode/core/provider"
	"wittycode/core/provider/wire"
)

// region Constants & Globals -----------------------------------------------

// Official OpenAI Sign in with ChatGPT endpoints, scopes, and default identifiers.
// OpenAI 官方 Sign in with ChatGPT 端点地址、权限范围与默认客户端标识常量。
const (
	DefaultIssuer        = "https://auth.openai.com"
	DefaultBaseURL       = "https://api.openai.com/v1"
	DefaultOriginator    = "wittywork"
	DefaultAppName       = "WittyWork"
	PlanScope            = "chatgpt.tokens.use.direct"
	RegistrationClientID = "dynamic_agent_client"
	CallbackHost         = "127.0.0.1"
	CallbackPath         = "/auth/callback"
	DefaultExpiresIn     = 3600.0
	RefreshMargin        = 300 * time.Second
)

// Default OAuth scope list, safe session header regex, and offline fallback models.
// 默认 OAuth 权限列表、合法 session_id 校验正则与离线兜底模型清单。
var (
	// DefaultScopes is requested on every SIWC sign-in and re-authorization flow.
	// DefaultScopes 是每次 ChatGPT Plan 登录与重新授权请求的完整 OAuth Scope 集合。
	DefaultScopes = []string{
		"openid",
		"profile",
		"email",
		"offline_access",
		"resource.invoke",
		PlanScope,
	}

	// validSessionIDPattern validates optional session_id headers sent to OpenAI Responses.
	// validSessionIDPattern 校验附带到 Responses 请求头中的 session_id 格式。
	validSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

	// supportedServiceTiers lists recognized speed tier suffixes appended with "@tier".
	// supportedServiceTiers 列出支持的 "@tier" 推理速度档位后缀。
	supportedServiceTiers = map[string]bool{
		"priority":  true,
		"ultrafast": true,
	}

	// fallbackPlanModels supplies baseline picker entries when the remote catalog cannot be fetched.
	// fallbackPlanModels 在未登录或离线拉取目录失败时提供默认可选模型清单。
	fallbackPlanModels = []provider.ModelInfo{
		{
			ID:           "gpt:gpt-5.4",
			NativeID:     "gpt-5.4",
			DisplayName:  "GPT-5.4",
			ProviderID:   "gpt",
			ProviderName: "ChatGPT Plan",
			Kind:         provider.BackendGPT,
			Caps: provider.Capabilities{
				Images:        true,
				Tools:         true,
				Efforts:       []provider.Effort{provider.EffortLow, provider.EffortMedium, provider.EffortHigh, provider.EffortXHigh},
				DefaultEffort: provider.EffortMedium,
			},
		},
		{
			ID:           "gpt:gpt-5.4-mini",
			NativeID:     "gpt-5.4-mini",
			DisplayName:  "GPT-5.4 Mini",
			ProviderID:   "gpt",
			ProviderName: "ChatGPT Plan",
			Kind:         provider.BackendGPT,
			Caps: provider.Capabilities{
				Images:        true,
				Tools:         true,
				Efforts:       []provider.Effort{provider.EffortLow, provider.EffortMedium, provider.EffortHigh},
				DefaultEffort: provider.EffortLow,
			},
		},
	}
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Endpoints groups the OAuth 2.0 and API resource URLs used by Sign in with ChatGPT.
// Endpoints 汇总 Sign in with ChatGPT 使用的 OAuth 2.0 端点与目标 API 资源地址。
type Endpoints struct {
	Issuer    string
	Authorize string
	Token     string
	Revoke    string
	Resource  string
}

// SignInOptions customizes an interactive Sign in with ChatGPT flow.
// SignInOptions 配置单次 ChatGPT 交互式登录是否添加新账号或强制重新授权套餐权限。
type SignInOptions struct {
	Add          bool
	ForceConsent bool
}

// Config configures one ChatGPT Plan backend client.
// Config 配置 ChatGPT Plan 后端客户端的存储目录、端点、HTTP 客户端与加密盒。
type Config struct {
	StoreDir    string
	BaseURL     string
	Endpoints   Endpoints
	Originator  string
	AppName     string
	HTTP        *provider.HTTPClient
	SecretBox   *provider.SecretBox
	OpenBrowser func(url string) error
	CatalogTTL  time.Duration
	SignInTTL   time.Duration
	Now         func() time.Time
}

// TokenSet represents one OAuth token exchange or refresh payload returned by auth.openai.com.
// TokenSet 表示 OAuth 换码或刷新接口返回的一组访问与刷新令牌。
type TokenSet struct {
	IDToken      string
	AccessToken  string
	RefreshToken string
	TokenType    string
	ExpiresIn    float64
	Scopes       []string
}

// AccountRecord stores one registered ChatGPT Plan account identity and token snapshot.
// AccountRecord 保存单个已注册 ChatGPT Plan 账号的身份信息、动态 ClientID 与令牌快照。
type AccountRecord struct {
	Email          string   `json:"email"`
	Issuer         string   `json:"issuer"`
	Subject        string   `json:"subject"`
	ClientID       string   `json:"client_id"`
	ExtAgentHostID string   `json:"ext_agent_host_id"`
	IDToken        string   `json:"id_token,omitempty"`
	AccessToken    string   `json:"access_token,omitempty"`
	RefreshToken   string   `json:"refresh_token,omitempty"`
	TokenType      string   `json:"token_type"`
	ExpiresIn      float64  `json:"expires_in"`
	Scopes         []string `json:"scopes"`
	SavedAt        float64  `json:"saved_at"`
}

// Client implements provider.StreamBackend and provider.AuthBackend for ChatGPT Plan subscriptions.
// Client 为 ChatGPT Plan 订阅后端实现 provider.StreamBackend 与 provider.AuthBackend。
type Client struct {
	baseURL     string
	endpoints   Endpoints
	originator  string
	appName     string
	httpClient  *provider.HTTPClient
	store       *AccountStore
	cache       *provider.CatalogCache
	openBrowser func(string) error
	signInTTL   time.Duration
	nowFn       func() time.Time

	signInMu      sync.Mutex
	activeSignIn  *signInSession
	lastSignInErr string
}

// planModelsEnvelope decodes both Codex {"models":[...]} and standard {"data":[...]} model lists.
// planModelsEnvelope 同时兼容 Codex 风格 {"models":[...]} 与标准 {"data":[...]} 模型目录格式。
type planModelsEnvelope struct {
	Models []planModelRow `json:"models"`
	Data   []planModelRow `json:"data"`
}

// planModelRow captures known capability fields across OpenAI Plan model catalog schemas.
// planModelRow 兼容解析 OpenAI Plan 模型目录中的常见能力字段。
type planModelRow struct {
	Slug                  string          `json:"slug"`
	ID                    string          `json:"id"`
	Model                 string          `json:"model"`
	DisplayName           string          `json:"display_name"`
	DisplayNameCamel      string          `json:"displayName"`
	Visibility            string          `json:"visibility"`
	Hidden                bool            `json:"hidden"`
	ContextWindow         int             `json:"context_window"`
	ContextWindowC        int             `json:"contextWindow"`
	MaxContextWindow      int             `json:"max_context_window"`
	MaxOutput             int             `json:"max_output_tokens"`
	DefaultEffort         json.RawMessage `json:"default_reasoning_level"`
	DefaultEffortAlt      json.RawMessage `json:"default_reasoning_effort"`
	DefaultEffortCamel    json.RawMessage `json:"defaultReasoningEffort"`
	InputModalities       json.RawMessage `json:"input_modalities"`
	InputModalitiesCamel  json.RawMessage `json:"inputModalities"`
	SupportedLevels       json.RawMessage `json:"supported_reasoning_levels"`
	SupportedEfforts      json.RawMessage `json:"supported_reasoning_efforts"`
	SupportedEffortsCamel json.RawMessage `json:"supportedReasoningEfforts"`
	ReasoningLevels       json.RawMessage `json:"reasoning_levels"`
	ReasoningEfforts      json.RawMessage `json:"reasoning_efforts"`
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// DefaultEndpoints returns OpenAI's official Sign in with ChatGPT endpoints.
// DefaultEndpoints 返回 OpenAI 官方 Sign in with ChatGPT 端点集合。
func DefaultEndpoints() Endpoints {
	return EndpointsForIssuer(DefaultIssuer, DefaultBaseURL)
}

// EndpointsForIssuer builds standard SIWC endpoint paths under a custom issuer origin (e.g. tests).
// EndpointsForIssuer 基于自定义签发方地址拼装标准 SIWC OAuth 端点（常用于本地测试服）。
func EndpointsForIssuer(issuer, resource string) Endpoints {
	base := strings.TrimRight(strings.TrimSpace(issuer), "/")
	if base == "" {
		base = DefaultIssuer
	}
	res := strings.TrimRight(strings.TrimSpace(resource), "/")
	if res == "" {
		res = DefaultBaseURL
	}
	return Endpoints{
		Issuer:    base,
		Authorize: base + "/api/accounts/authorize",
		Token:     base + "/api/accounts/oauth/token",
		Revoke:    base + "/api/accounts/oauth/revoke",
		Resource:  res,
	}
}

// New creates a ChatGPT Plan Client with serialized token refresh and local credential storage.
// New 创建具备并发防重刷新与本地凭据加密存储的 ChatGPT Plan 后端客户端。
func New(cfg Config) *Client {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	endpoints := cfg.Endpoints
	if endpoints.Authorize == "" {
		endpoints = EndpointsForIssuer(DefaultIssuer, baseURL)
	}
	originator := strings.TrimSpace(cfg.Originator)
	if originator == "" {
		originator = DefaultOriginator
	}
	appName := strings.TrimSpace(cfg.AppName)
	if appName == "" {
		appName = DefaultAppName
	}
	httpClient := cfg.HTTP
	if httpClient == nil {
		httpClient = provider.NewHTTPClient(provider.HTTPConfig{})
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	signInTTL := cfg.SignInTTL
	if signInTTL <= 0 {
		signInTTL = 5 * time.Minute
	}

	store := NewAccountStore(cfg.StoreDir, cfg.SecretBox, httpClient, endpoints, nowFn)
	return &Client{
		baseURL:     baseURL,
		endpoints:   endpoints,
		originator:  originator,
		appName:     appName,
		httpClient:  httpClient,
		store:       store,
		cache:       provider.NewCatalogCache(cfg.CatalogTTL),
		openBrowser: cfg.OpenBrowser,
		signInTTL:   signInTTL,
		nowFn:       nowFn,
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// PlanEnabled reports whether the account was granted the chatgpt.tokens.use.direct plan scope.
// PlanEnabled 判断当前授权记录是否已获授 chatgpt.tokens.use.direct 订阅直连权限。
func (r AccountRecord) PlanEnabled() bool {
	for _, s := range r.Scopes {
		if s == PlanScope {
			return true
		}
	}
	return false
}

// SignedIn reports whether the account still retains a usable refresh token.
// SignedIn 判断当前账号是否仍持有可刷新的 Refresh Token。
func (r AccountRecord) SignedIn() bool {
	return strings.TrimSpace(r.RefreshToken) != ""
}

// ExpiresAt returns the access token expiration timestamp in UTC.
// ExpiresAt 返回当前 Access Token 的过期时间戳（UTC）。
func (r AccountRecord) ExpiresAt() time.Time {
	return time.Unix(int64(r.SavedAt+r.ExpiresIn), 0).UTC()
}

// Label formats a compact display label combining email and the tail of client_id.
// Label 组合邮箱与 client_id 尾缀，区分同一邮箱下的多份注册记录。
func (r AccountRecord) Label() string {
	name := firstNonEmpty(r.Email, r.Subject, "ChatGPT")
	if len(r.ClientID) >= 6 {
		return name + " · " + r.ClientID[len(r.ClientID)-6:]
	}
	return name
}

// SigningIn reports whether a browser sign-in flow is currently waiting for callback.
// SigningIn 返回当前是否存在正在等待浏览器回调的登录会话。
func (c *Client) SigningIn() bool {
	c.signInMu.Lock()
	active := c.activeSignIn != nil
	c.signInMu.Unlock()
	return active
}

// SetOpenBrowser updates the browser opener callback used during interactive OAuth login.
// SetOpenBrowser 设置 OAuth 登录时用于调起外部浏览器的回调函数。
func (c *Client) SetOpenBrowser(fn func(string) error) {
	c.signInMu.Lock()
	c.openBrowser = fn
	c.signInMu.Unlock()
}

// UseAccount switches the active ChatGPT Plan registration and invalidates the catalog cache.
// UseAccount 切换当前激活的 ChatGPT Plan 账号并清空模型目录缓存。
func (c *Client) UseAccount(clientID string) error {
	if err := c.store.SetActive(clientID); err != nil {
		return err
	}
	c.cache.Invalidate("")
	return nil
}

// SignOutAccount revokes and deletes the specified clientID (or the active account if empty).
// SignOutAccount 吊销并删除指定 clientID（为空时删除当前激活账号）。
func (c *Client) SignOutAccount(ctx context.Context, clientID string) error {
	_ = c.CancelSignIn()
	target := strings.TrimSpace(clientID)
	if target == "" {
		target = c.store.ActiveID()
	}
	if target == "" {
		return nil
	}
	if rec, err := c.store.Load(target); err == nil && rec.RefreshToken != "" && rec.ClientID != "" {
		_ = RevokeToken(ctx, c.httpClient, c.endpoints, rec.ClientID, rec.RefreshToken)
	}
	c.cache.Invalidate("gpt:" + target)
	return c.store.Delete(target)
}

// Store returns the underlying AccountStore for multi-account management or tests.
// Store 返回底层 AccountStore 以便多账号管理与测试断言。
func (c *Client) Store() *AccountStore {
	return c.store
}

// Models returns the active ChatGPT Plan account's live model catalog, falling back to curated defaults.
// Models 返回当前登录账号可用的 ChatGPT Plan 模型目录；离线或未登录时返回内置兜底列表。
func (c *Client) Models(ctx context.Context) ([]provider.ModelInfo, error) {
	activeID := c.store.ActiveID()
	if activeID == "" {
		return enrichedFallbacks(), nil
	}

	cacheKey := "gpt:" + activeID
	if cached, ok := c.cache.Lookup(cacheKey); ok {
		return cached, nil
	}

	token, err := c.store.AccessToken(ctx, activeID, "")
	if err != nil {
		return enrichedFallbacks(), nil
	}

	headers := http.Header{
		"Authorization": []string{"Bearer " + token},
		"originator":    []string{c.originator},
	}
	endpoint := c.baseURL + "/models"

	var env planModelsEnvelope
	if err := c.httpClient.DoJSON(ctx, "gpt", http.MethodGet, endpoint, headers, nil, &env); err != nil {
		return enrichedFallbacks(), nil
	}

	models := parsePlanModels(env)
	if len(models) == 0 {
		return enrichedFallbacks(), nil
	}
	c.cache.Set(cacheKey, models)
	return models, nil
}

// FetchLiveModels verifies the active OAuth token and queries GET /models directly without falling back to synthetic entries.
// When the cached access token receives HTTP 401, it forces one refresh-token rotation and retries GET /models cleanly.
// FetchLiveModels 绕过离线兜底清单，真实校验 OAuth 令牌并请求远端 GET /models；若遇 401 过期令牌自动强制刷新一次并重试，避免冷启动误报不可用。
func (c *Client) FetchLiveModels(ctx context.Context) ([]provider.ModelInfo, error) {
	activeID := c.store.ActiveID()
	if activeID == "" {
		return nil, &provider.Error{
			Kind:     provider.ErrAuth,
			Provider: "gpt",
			Message:  "not signed in",
		}
	}

	token, err := c.store.AccessToken(ctx, activeID, "")
	if err != nil {
		return nil, err
	}

	endpoint := c.baseURL + "/models"
	var env planModelsEnvelope
	for attempt := 0; attempt < 2; attempt++ {
		headers := http.Header{
			"Authorization": []string{"Bearer " + token},
			"originator":    []string{c.originator},
		}
		// Give the GET /models probe a fresh bounded HTTP window even if AccessToken just spent several seconds rotating the refresh token on cold startup,
		// while still honoring explicit parent cancellation (e.g. SignOut or app shutdown).
		reqCtx := ctx
		var reqCancel context.CancelFunc
		var stopParentCancel func() bool
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < 5*time.Second && ctx.Err() == nil {
			reqCtx, reqCancel = context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
			stopParentCancel = context.AfterFunc(ctx, func() {
				if errors.Is(ctx.Err(), context.Canceled) {
					reqCancel()
				}
			})
		}
		err = c.httpClient.DoJSON(reqCtx, "gpt", http.MethodGet, endpoint, headers, nil, &env)
		if stopParentCancel != nil {
			stopParentCancel()
		}
		if reqCancel != nil {
			reqCancel()
		}
		if err == nil {
			break
		}
		var provErr *provider.Error
		if !errors.As(err, &provErr) || provErr.StatusCode != http.StatusUnauthorized || attempt > 0 {
			return nil, err
		}
		token, err = c.store.AccessToken(ctx, activeID, token)
		if err != nil {
			return nil, err
		}
	}

	models := parsePlanModels(env)
	if len(models) == 0 {
		return nil, &provider.Error{
			Kind:     provider.ErrProvider,
			Provider: "gpt",
			Message:  "remote catalog returned no models",
		}
	}
	c.cache.Set("gpt:"+activeID, models)
	return models, nil
}

// Stream executes one ChatGPT Plan Responses stream with one pre-stream 401 refresh retry.
// Stream 使用 ChatGPT Plan 令牌调用 OpenAI Responses 流接口；仅在首包前遇到 401 时强制刷新并重试一次。
func (c *Client) Stream(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
	if emit == nil {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "gpt", Message: "emit callback is required"}
	}

	nativeModel, speedTier := parsePlanModelID(req.ModelID)
	if nativeModel == "" {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "gpt", Message: "model id is required"}
	}
	if speedTier != "" && req.ServiceTier == "" {
		req.ServiceTier = speedTier
	}

	activeID := c.store.ActiveID()
	if activeID == "" {
		return &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "not signed in to ChatGPT Plan"}
	}

	token, err := c.store.AccessToken(ctx, activeID, "")
	if err != nil {
		return err
	}

	for attempt := 0; attempt < 2; attempt++ {
		headers := http.Header{
			"Authorization": []string{"Bearer " + token},
			"originator":    []string{c.originator},
		}
		if req.Shape.SessionHeader && validSessionIDPattern.MatchString(req.SessionID) {
			headers.Set("session_id", req.SessionID)
		}

		begun := false
		wrappedEmit := func(data provider.ModelData) error {
			begun = true
			return emit(data)
		}

		err = wire.StreamResponses(ctx, c.httpClient, wire.Options{
			ProviderName:   "gpt",
			BaseURL:        c.baseURL,
			NativeModel:    nativeModel,
			Headers:        headers,
			SupportsImages: true,
		}, req, wrappedEmit)
		if err == nil {
			return nil
		}

		var provErr *provider.Error
		if !errors.As(err, &provErr) || provErr.StatusCode != http.StatusUnauthorized || attempt > 0 || begun {
			return err
		}

		token, err = c.store.AccessToken(ctx, activeID, token)
		if err != nil {
			return err
		}
	}
	return err
}

// AccountStatus summarizes the current ChatGPT Plan sign-in state for UI display.
// AccountStatus 返回当前 ChatGPT Plan 账号的登录状态摘要。
func (c *Client) AccountStatus(_ context.Context) (provider.AccountStatus, error) {
	c.signInMu.Lock()
	activeSignIn := c.activeSignIn
	lastErr := c.lastSignInErr
	c.signInMu.Unlock()

	if activeSignIn != nil {
		return provider.AccountStatus{
			State:     "signing_in",
			VerifyURL: activeSignIn.authURL,
		}, nil
	}

	rec, ok := c.store.ActiveRecord()
	if !ok || !rec.SignedIn() {
		return provider.AccountStatus{
			State:     "signed_out",
			ErrorText: lastErr,
		}, nil
	}
	state := "signed_in"
	if !rec.PlanEnabled() {
		state = "plan_not_enabled"
	}
	return provider.AccountStatus{
		State:     state,
		Email:     rec.Email,
		AccountID: rec.ClientID,
	}, nil
}

// StartSignIn starts an ephemeral loopback PKCE OAuth 2.0 sign-in flow and returns the authorize URL.
// StartSignIn 启动一次性本地回调端口与 PKCE 浏览器登录流程，并返回授权跳转链接。
func (c *Client) StartSignIn(ctx context.Context) (provider.SignInChallenge, error) {
	return c.StartSignInWithOptions(ctx, SignInOptions{})
}

// StartSignInWithOptions starts a PKCE sign-in flow supporting multi-account registration or forced consent.
// StartSignInWithOptions 启动支持多账号新增或强制套餐授权的 PKCE 登录流程。
func (c *Client) StartSignInWithOptions(ctx context.Context, opts SignInOptions) (provider.SignInChallenge, error) {
	c.signInMu.Lock()
	if c.activeSignIn != nil {
		existingURL := c.activeSignIn.authURL
		c.signInMu.Unlock()
		return provider.SignInChallenge{AuthURL: existingURL}, nil
	}
	c.lastSignInErr = ""
	opener := c.openBrowser
	c.signInMu.Unlock()

	hostID, err := c.store.HostID()
	if err != nil {
		return provider.SignInChallenge{}, err
	}

	sess, err := startSignInSession(ctx, c, hostID, opts)
	if err != nil {
		return provider.SignInChallenge{}, err
	}

	c.signInMu.Lock()
	c.activeSignIn = sess
	c.signInMu.Unlock()

	if opener != nil {
		if openErr := opener(sess.authURL); openErr != nil {
			_ = c.CancelSignIn()
			return provider.SignInChallenge{}, openErr
		}
	}
	return provider.SignInChallenge{AuthURL: sess.authURL}, nil
}

// WaitSignIn blocks until the active sign-in session finishes or ctx expires (helper for CLI and tests).
// WaitSignIn 阻塞等待正在进行的登录会话完成或超时退出（供 CLI 与测试使用）。
func (c *Client) WaitSignIn(ctx context.Context) (AccountRecord, error) {
	c.signInMu.Lock()
	sess := c.activeSignIn
	c.signInMu.Unlock()
	if sess == nil {
		rec, ok := c.store.ActiveRecord()
		if ok {
			return rec, nil
		}
		return AccountRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "no active sign-in session"}
	}
	select {
	case res := <-sess.doneCh:
		return res.record, res.err
	case <-ctx.Done():
		_ = c.CancelSignIn()
		return AccountRecord{}, ctx.Err()
	}
}

// CancelSignIn aborts any in-progress browser sign-in listener.
// CancelSignIn 取消正在等待回调的浏览器登录会话并关闭临时监听端口。
func (c *Client) CancelSignIn() error {
	c.signInMu.Lock()
	sess := c.activeSignIn
	c.activeSignIn = nil
	c.signInMu.Unlock()
	if sess != nil {
		sess.cancel()
	}
	return nil
}

// SignOut revokes the active refresh token remotely and deletes the local account credential.
// SignOut 向远端吊销当前账号的 Refresh Token 并清除本地凭据与模型目录缓存。
func (c *Client) SignOut(ctx context.Context) error {
	_ = c.CancelSignIn()
	rec, ok := c.store.ActiveRecord()
	if !ok {
		return nil
	}
	if rec.RefreshToken != "" && rec.ClientID != "" {
		_ = RevokeToken(ctx, c.httpClient, c.endpoints, rec.ClientID, rec.RefreshToken)
	}
	c.cache.Invalidate("gpt:" + rec.ClientID)
	return c.store.Delete(rec.ClientID)
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// parsePlanModelID splits optional "gpt:" / "chatgpt:" prefixes and "@priority"/"@ultrafast" tiers.
// parsePlanModelID 拆分模型 ID 中的 "gpt:"/"chatgpt:" 前缀与 "@priority"/"@ultrafast" 速度档位后缀。
func parsePlanModelID(modelID string) (string, string) {
	trimmed := strings.TrimSpace(modelID)
	trimmed = strings.TrimPrefix(trimmed, "gpt:")
	trimmed = strings.TrimPrefix(trimmed, "chatgpt:")
	if idx := strings.LastIndex(trimmed, "@"); idx > 0 {
		candidate := strings.ToLower(trimmed[idx+1:])
		if supportedServiceTiers[candidate] {
			return trimmed[:idx], candidate
		}
	}
	return trimmed, ""
}

// parsePlanModels converts OpenAI Plan catalog responses into enriched provider.ModelInfo slices.
// parsePlanModels 将 OpenAI Plan 模型目录响应规整并补全为标准 provider.ModelInfo 切片。
func parsePlanModels(env planModelsEnvelope) []provider.ModelInfo {
	rows := env.Models
	if len(rows) == 0 {
		rows = env.Data
	}
	seen := make(map[string]struct{}, len(rows))
	out := make([]provider.ModelInfo, 0, len(rows))

	for _, row := range rows {
		if row.Hidden || (row.Visibility != "" && row.Visibility != "list") {
			continue
		}
		native := firstNonEmpty(row.Slug, row.ID, row.Model)
		if native == "" {
			continue
		}
		if _, dup := seen[native]; dup {
			continue
		}
		seen[native] = struct{}{}

		display := firstNonEmpty(row.DisplayName, row.DisplayNameCamel, native)
		window := row.ContextWindow
		if window <= 0 {
			window = row.ContextWindowC
		}
		if window <= 0 {
			window = row.MaxContextWindow
		}
		images := true
		modRaw := row.InputModalities
		if len(strings.TrimSpace(string(modRaw))) == 0 || strings.TrimSpace(string(modRaw)) == "null" {
			modRaw = row.InputModalitiesCamel
		}
		if trimmed := strings.TrimSpace(string(modRaw)); trimmed != "" && trimmed != "null" {
			images = provider.RawModalitiesContain(modRaw, "image")
		}

		efforts := provider.ParseRawEfforts(row.SupportedLevels)
		if len(efforts) == 0 {
			efforts = provider.ParseRawEfforts(row.SupportedEfforts)
		}
		if len(efforts) == 0 {
			efforts = provider.ParseRawEfforts(row.SupportedEffortsCamel)
		}
		if len(efforts) == 0 {
			efforts = provider.ParseRawEfforts(row.ReasoningLevels)
		}
		if len(efforts) == 0 {
			efforts = provider.ParseRawEfforts(row.ReasoningEfforts)
		}
		defEffort := provider.ParseRawSingleEffort(row.DefaultEffort)
		if defEffort == provider.EffortDefault {
			defEffort = provider.ParseRawSingleEffort(row.DefaultEffortAlt)
		}
		if defEffort == provider.EffortDefault {
			defEffort = provider.ParseRawSingleEffort(row.DefaultEffortCamel)
		}

		info := provider.ModelInfo{
			ID:           "gpt:" + native,
			NativeID:     native,
			DisplayName:  display,
			ProviderID:   "gpt",
			ProviderName: "ChatGPT Plan",
			Kind:         provider.BackendGPT,
			Caps: provider.Capabilities{
				ContextWindow: window,
				MaxOutput:     row.MaxOutput,
				Images:        images,
				Tools:         true,
				Efforts:       efforts,
				DefaultEffort: defEffort,
			},
		}
		out = append(out, provider.EnrichModelInfo(info))
	}
	return out
}

// enrichedFallbacks returns builtin-enriched copies of fallbackPlanModels.
// enrichedFallbacks 返回已叠加内置能力规格表的兜底模型副本。
func enrichedFallbacks() []provider.ModelInfo {
	out := make([]provider.ModelInfo, 0, len(fallbackPlanModels))
	for _, m := range fallbackPlanModels {
		out = append(out, provider.EnrichModelInfo(m))
	}
	return out
}

// firstNonEmpty returns the first trimmed non-empty string among candidates.
// firstNonEmpty 返回候选参数中第一个去空白后非空的字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

//endregion -----------------------------------------------------------------
