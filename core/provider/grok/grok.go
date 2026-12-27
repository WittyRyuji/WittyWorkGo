/*
    WITTYCODE APPLICATION

	Pluggable Grok Build subscription backend using xAI OAuth 2.0 Device Flow

    File    : core/provider/grok/grok.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:52
	Note	: Runs Grok subscription inference through WittyHarness via wire.StreamResponses; strictly separate from BYOK xAI API keys.
*/

package grok

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"wittycode/core/provider"
	"wittycode/core/provider/wire"
)

// region Constants & Globals -----------------------------------------------

// Default xAI Device Flow OAuth endpoints, public client identifier, and proxy headers.
// xAI 设备码 OAuth 默认地址、公开客户端 ID 以及代理兼容版本头常量。
const (
	DefaultAuthOrigin          = "https://auth.x.ai"
	DefaultProxyBaseURL        = "https://cli-chat-proxy.grok.com/v1"
	DefaultClientID            = "b1a00492-073a-47ea-816f-4c329264a828"
	DefaultScope               = "openid profile email offline_access grok-cli:access api:access"
	DeviceGrantType            = "urn:ietf:params:oauth:grant-type:device_code"
	ProxyClientVersion         = "1.0.13"
	ProxyTokenAuthValue        = "xai-grok-cli"
	RefreshSkew                = 60 * time.Second
	maxConsecutivePollFailures = 6
)

// secretPurposeGrokCreds namespaces SecretBox encryption for Grok subscription credentials.
// secretPurposeGrokCreds 是 Grok 订阅凭据在 SecretBox 中的专用密钥用途标签。
const secretPurposeGrokCreds = "wittycode:grok-subscription:v1"

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Config configures one pluggable Grok Build subscription client.
// Config 配置可插拔 Grok Build 订阅客户端的端点、存储路径、HTTP 客户端与加密盒。
type Config struct {
	StoreFile    string
	AuthOrigin   string
	ProxyBaseURL string
	ClientID     string
	HTTP         *provider.HTTPClient
	SecretBox    *provider.SecretBox
	OpenBrowser  func(url string) error
	OnChanged    func()
	PollInterval time.Duration
	Now          func() time.Time
}

// DeviceChallenge carries the user verification code and URI returned by xAI's device endpoint.
// DeviceChallenge 保存 xAI 设备授权接口返回的用户配对码与验证链接。
type DeviceChallenge struct {
	DeviceCode              string
	UserCode                string
	VerificationURI         string
	VerificationURIComplete string
	ExpiresIn               int
	Interval                int
}

// TokenRecord stores the Grok subscription OAuth access/refresh pair and expiry time.
// TokenRecord 保存 Grok 订阅的 Access/Refresh 令牌对与过期时间戳。
type TokenRecord struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresAt    int64  `json:"expires_at"`
}

// Client implements provider.StreamBackend and provider.AuthBackend for Grok subscription OAuth.
// Client 为 Grok 订阅设备码后端实现 provider.StreamBackend 与 provider.AuthBackend。
type Client struct {
	storeFile    string
	deviceURL    string
	tokenURL     string
	proxyBaseURL string
	clientID     string
	httpClient   *provider.HTTPClient
	secretBox    *provider.SecretBox
	openBrowser  func(string) error
	onChanged    func()
	pollOverride time.Duration
	nowFn        func() time.Time

	mu          sync.Mutex
	refreshMu   sync.Mutex
	tokens      *TokenRecord
	models      []provider.ModelInfo
	signInCh    chan error
	cancelLogin context.CancelFunc
	userCode    string
	verifyURL   string
	lastError   string
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// New constructs a Grok Build subscription Client and loads persisted credentials if available.
// New 创建 Grok Build 订阅客户端，并在本地存在凭据文件时自动解密加载。
func New(cfg Config) *Client {
	authOrigin := strings.TrimRight(strings.TrimSpace(cfg.AuthOrigin), "/")
	if authOrigin == "" {
		authOrigin = DefaultAuthOrigin
	}
	proxyURL := strings.TrimRight(strings.TrimSpace(cfg.ProxyBaseURL), "/")
	if proxyURL == "" {
		proxyURL = DefaultProxyBaseURL
	}
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		clientID = DefaultClientID
	}
	httpClient := cfg.HTTP
	if httpClient == nil {
		httpClient = provider.NewHTTPClient(provider.HTTPConfig{})
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	c := &Client{
		storeFile:    strings.TrimSpace(cfg.StoreFile),
		deviceURL:    authOrigin + "/oauth2/device/code",
		tokenURL:     authOrigin + "/oauth2/token",
		proxyBaseURL: proxyURL,
		clientID:     clientID,
		httpClient:   httpClient,
		secretBox:    cfg.SecretBox,
		openBrowser:  cfg.OpenBrowser,
		onChanged:    cfg.OnChanged,
		pollOverride: cfg.PollInterval,
		nowFn:        nowFn,
	}
	c.loadFromDisk()
	return c
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Models returns the currently authorized Grok subscription models (empty when signed out).
// Models 返回当前已授权的 Grok 订阅模型列表（未登录时返回空切片）。
func (c *Client) Models(ctx context.Context) ([]provider.ModelInfo, error) {
	c.mu.Lock()
	signedIn := c.tokens != nil
	cached := make([]provider.ModelInfo, len(c.models))
	copy(cached, c.models)
	c.mu.Unlock()

	if !signedIn {
		return nil, nil
	}
	if len(cached) > 0 {
		return cached, nil
	}

	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	var models []provider.ModelInfo
	for attempt := 0; attempt < 2; attempt++ {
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
		models, err = c.fetchModels(reqCtx, token)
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
		token, err = c.accessTokenWithRejected(ctx, token)
		if err != nil {
			return nil, err
		}
	}

	c.mu.Lock()
	c.models = models
	tokCopy := c.tokens
	c.mu.Unlock()
	if tokCopy != nil {
		_ = c.saveToDisk(*tokCopy, models)
	}
	return models, nil
}

// FetchLiveModels verifies the active Grok OAuth token and fetches GET /models directly, bypassing in-memory cache.
// FetchLiveModels 绕过内存缓存真实校验 Grok OAuth 令牌并探测远端模型目录；未登录、刷新失败或网络不可达时返回真实错误。
func (c *Client) FetchLiveModels(ctx context.Context) ([]provider.ModelInfo, error) {
	c.mu.Lock()
	signedIn := c.tokens != nil
	c.mu.Unlock()
	if !signedIn {
		return nil, &provider.Error{
			Kind:     provider.ErrAuth,
			Provider: "grok",
			Message:  "not signed in",
		}
	}

	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	var models []provider.ModelInfo
	for attempt := 0; attempt < 2; attempt++ {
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
		models, err = c.fetchModels(reqCtx, token)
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
		token, err = c.accessTokenWithRejected(ctx, token)
		if err != nil {
			return nil, err
		}
	}
	if len(models) == 0 {
		return nil, &provider.Error{
			Kind:     provider.ErrProvider,
			Provider: "grok",
			Message:  "remote catalog returned no models",
		}
	}

	c.mu.Lock()
	c.models = models
	tokCopy := c.tokens
	c.mu.Unlock()
	if tokCopy != nil {
		_ = c.saveToDisk(*tokCopy, models)
	}
	return models, nil
}

// Stream sends a Grok subscription Responses request through WittyHarness via wire.StreamResponses.
// Stream 附加 Grok 订阅代理头并清理 OpenAI 专有字段，经由 wire.StreamResponses 执行流式推理。
func (c *Client) Stream(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
	if emit == nil {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "grok", Message: "emit callback is required"}
	}
	native := strings.TrimPrefix(strings.TrimSpace(req.ModelID), "grok:")
	if native == "" {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "grok", Message: "grok model id is required"}
	}

	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}

	runOnce := func(accessTok string) (bool, error) {
		emittedAny := false
		wrappedEmit := func(d provider.ModelData) error {
			emittedAny = true
			return emit(d)
		}
		headers := http.Header{
			"Authorization":         []string{"Bearer " + accessTok},
			"X-XAI-Token-Auth":      []string{ProxyTokenAuthValue},
			"x-grok-client-version": []string{ProxyClientVersion},
			"x-grok-model-override": []string{native},
		}
		if sid := strings.TrimSpace(req.SessionID); sid != "" {
			headers.Set("x-grok-conv-id", sid)
		}
		streamErr := wire.StreamResponses(ctx, c.httpClient, wire.Options{
			ProviderName:     "grok",
			BaseURL:          c.proxyBaseURL,
			NativeModel:      native,
			Headers:          headers,
			SupportsImages:   true,
			StripCacheKey:    true,
			StripServiceTier: true,
			SendNoneEffort:   true,
		}, req, wrappedEmit)
		return emittedAny, streamErr
	}

	emittedAny, err := runOnce(token)
	if err == nil {
		return nil
	}
	// If the upstream rejected a stale token with 401 before emitting any frames, force-refresh once and retry cleanly.
	var pErr *provider.Error
	if !emittedAny && errors.As(err, &pErr) && (pErr.StatusCode == http.StatusUnauthorized || pErr.Kind == provider.ErrAuth) {
		if refreshed, rErr := c.accessTokenWithRejected(ctx, token); rErr == nil && refreshed != "" {
			_, retryErr := runOnce(refreshed)
			if retryErr == nil {
				return nil
			}
			err = retryErr
		}
	}
	return annotateProxyError(err)
}

// AccountStatus summarizes the current Grok device-code login state.
// AccountStatus 返回 Grok 订阅当前的登录与配对码状态摘要。
func (c *Client) AccountStatus(_ context.Context) (provider.AccountStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cancelLogin != nil {
		return provider.AccountStatus{
			State:     "signing_in",
			UserCode:  c.userCode,
			VerifyURL: c.verifyURL,
		}, nil
	}
	if c.tokens != nil {
		return provider.AccountStatus{
			State:     "signed_in",
			AccountID: "grok-subscription",
		}, nil
	}
	return provider.AccountStatus{
		State:     "signed_out",
		ErrorText: c.lastError,
	}, nil
}

// StartSignIn initiates RFC 8628 device authorization and polls in the background for completion.
// StartSignIn 发起 RFC 8628 设备码登录请求，返回验证码与链接并在后台轮询授权结果。
func (c *Client) StartSignIn(ctx context.Context) (provider.SignInChallenge, error) {
	c.mu.Lock()
	if c.cancelLogin != nil {
		ch := provider.SignInChallenge{AuthURL: c.verifyURL, UserCode: c.userCode}
		c.mu.Unlock()
		return ch, nil
	}
	c.lastError = ""
	c.mu.Unlock()

	reqCtx, reqCancel := context.WithTimeout(ctx, 12*time.Second)
	challenge, err := c.requestDeviceCode(reqCtx)
	reqCancel()
	if err != nil {
		return provider.SignInChallenge{}, err
	}

	verifyURL := challenge.VerificationURIComplete
	if verifyURL == "" {
		verifyURL = challenge.VerificationURI
	}

	expiresIn := challenge.ExpiresIn
	if expiresIn <= 0 || expiresIn > 1800 {
		expiresIn = 900
	}
	pollCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(expiresIn)*time.Second)
	doneCh := make(chan error, 1)

	c.mu.Lock()
	c.cancelLogin = cancel
	c.signInCh = doneCh
	c.userCode = challenge.UserCode
	c.verifyURL = verifyURL
	opener := c.openBrowser
	c.mu.Unlock()

	if opener != nil && verifyURL != "" {
		go func(u string) {
			_ = opener(u)
		}(verifyURL)
	}

	go c.completeDeviceSignIn(pollCtx, challenge, doneCh)
	return provider.SignInChallenge{
		AuthURL:  verifyURL,
		UserCode: challenge.UserCode,
	}, nil
}

// WaitSignIn blocks until the background device-code polling flow finishes or ctx cancels.
// WaitSignIn 阻塞等待后台设备码轮询完成或上下文取消（供 CLI 与测试使用）。
func (c *Client) WaitSignIn(ctx context.Context) error {
	c.mu.Lock()
	ch := c.signInCh
	c.mu.Unlock()
	if ch == nil {
		return nil
	}
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		_ = c.CancelSignIn()
		return ctx.Err()
	}
}

// SetOpenBrowser updates the browser opener callback used during interactive device sign-in.
// SetOpenBrowser 设置设备码登录时用于调起外部浏览器的回调函数。
func (c *Client) SetOpenBrowser(fn func(string) error) {
	c.mu.Lock()
	c.openBrowser = fn
	c.mu.Unlock()
}

// SetOnChanged registers a callback notified whenever Grok sign-in state or model catalog changes.
// SetOnChanged 注册 Grok 登录态或模型目录发生变化时的通知回调。
func (c *Client) SetOnChanged(fn func()) {
	c.mu.Lock()
	c.onChanged = fn
	c.mu.Unlock()
}

// ReopenBrowser opens the active device verification URL again in the user's browser.
// ReopenBrowser 在用户浏览器中重新打开当前等待授权的 Grok 验证链接。
func (c *Client) ReopenBrowser() error {
	c.mu.Lock()
	url := c.verifyURL
	opener := c.openBrowser
	c.mu.Unlock()
	if url == "" || opener == nil {
		return nil
	}
	return opener(url)
}

// CancelSignIn aborts any active background device-code polling flow.
// CancelSignIn 取消正在后台轮询的设备码登录流程。
func (c *Client) CancelSignIn() error {
	c.mu.Lock()
	cancel := c.cancelLogin
	c.cancelLogin = nil
	c.userCode = ""
	c.verifyURL = ""
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// SignOut cancels any active login and removes persisted Grok subscription credentials.
// SignOut 取消登录并删除本地保存的 Grok 订阅凭据与模型目录。
func (c *Client) SignOut(_ context.Context) error {
	_ = c.CancelSignIn()
	return c.clearCredentials()
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// annotateProxyError attaches clearer diagnostics for Grok subscription proxy HTTP status codes.
// annotateProxyError 为 Grok 订阅代理常见的 401/403/426/429 状态码补充更清晰的诊断说明。
func annotateProxyError(err error) error {
	var pe *provider.Error
	if !errors.As(err, &pe) {
		return err
	}
	switch pe.StatusCode {
	case http.StatusUpgradeRequired:
		copied := *pe
		copied.Message = "xAI proxy requires a newer grok client version (HTTP 426)"
		return &copied
	default:
		return err
	}
}

//endregion -----------------------------------------------------------------
