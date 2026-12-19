/*
    WITTYCODE APPLICATION

	xAI OAuth 2.0 Device Flow polling, credential refresh, model filtering, and SecretBox storage

    File    : core/provider/grok/device.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:54
	Note	: Implements RFC 8628 device polling and atomic SecretBox persistence.
*/

package grok

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wittycode/core/provider"
)

// region Structs -----------------------------------------------------------

// deviceCodeResponse models the JSON payload returned by POST /oauth2/device/code.
// deviceCodeResponse 对应 POST /oauth2/device/code 返回的设备授权挑战结构。
type deviceCodeResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// deviceTokenResponse models the JSON payload returned by POST /oauth2/token.
// deviceTokenResponse 对应 POST /oauth2/token 返回的访问与刷新令牌载荷。
type deviceTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

// persistedGrokState wraps tokens and discovered models serialized to disk.
// persistedGrokState 封装落盘保存的 Grok 令牌与模型目录快照。
type persistedGrokState struct {
	Tokens TokenRecord          `json:"tokens"`
	Models []provider.ModelInfo `json:"models"`
}

// sealedGrokEnvelope wraps SecretBox-encrypted Grok state on disk.
// sealedGrokEnvelope 包装使用 SecretBox 加密后的 Grok 本地凭据文件。
type sealedGrokEnvelope struct {
	Version    int    `json:"version"`
	Ciphertext string `json:"ciphertext"`
}

// oauthErrorBody decodes RFC 6749/8628 string "error" codes returned with HTTP 400.
// oauthErrorBody 解析 RFC 8628 轮询接口返回 HTTP 400 时的字符串 error 码。
type oauthErrorBody struct {
	Error string `json:"error"`
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// requestDeviceCode requests a new user_code and device_code from xAI's device endpoint.
// requestDeviceCode 向 xAI 设备授权端点申请新的设备码与用户验证码。
func (c *Client) requestDeviceCode(ctx context.Context) (DeviceChallenge, error) {
	form := url.Values{}
	form.Set("client_id", c.clientID)
	form.Set("scope", DefaultScope)

	var resp deviceCodeResponse
	if err := c.httpClient.DoForm(ctx, "grok", c.deviceURL, nil, form, &resp); err != nil {
		return DeviceChallenge{}, err
	}
	if strings.TrimSpace(resp.DeviceCode) == "" || strings.TrimSpace(resp.UserCode) == "" {
		return DeviceChallenge{}, &provider.Error{
			Kind:     provider.ErrAuth,
			Provider: "grok",
			Message:  "xAI returned incomplete device authorization challenge",
		}
	}
	return DeviceChallenge{
		DeviceCode:              resp.DeviceCode,
		UserCode:                resp.UserCode,
		VerificationURI:         resp.VerificationURI,
		VerificationURIComplete: resp.VerificationURIComplete,
		ExpiresIn:               resp.ExpiresIn,
		Interval:                resp.Interval,
	}, nil
}

// completeDeviceSignIn polls for device authorization, fetches eligible models, and persists credentials.
// completeDeviceSignIn 在后台轮询设备授权结果、拉取可用模型目录并原子加密落盘。
func (c *Client) completeDeviceSignIn(ctx context.Context, ch DeviceChallenge, doneCh chan error) {
	var finalErr error
	defer func() {
		c.mu.Lock()
		c.cancelLogin = nil
		c.userCode = ""
		c.verifyURL = ""
		if finalErr != nil {
			c.lastError = finalErr.Error()
		}
		c.mu.Unlock()
		doneCh <- finalErr
		close(doneCh)
	}()

	interval := time.Duration(ch.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if c.pollOverride > 0 {
		interval = c.pollOverride
	}

	tokens, err := c.pollDeviceToken(ctx, ch.DeviceCode, interval)
	if err != nil {
		finalErr = err
		return
	}

	models, err := c.fetchModels(ctx, tokens.AccessToken)
	if err != nil {
		finalErr = err
		return
	}
	if len(models) == 0 {
		finalErr = &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "no eligible Grok subscription models returned"}
		return
	}

	if err := c.saveToDisk(tokens, models); err != nil {
		finalErr = err
		return
	}
	c.mu.Lock()
	c.tokens = &tokens
	c.models = models
	c.lastError = ""
	onChanged := c.onChanged
	c.mu.Unlock()
	if onChanged != nil {
		onChanged()
	}
}

// pollDeviceToken polls POST /oauth2/token until approval, slow_down backoff, expiry, or cancellation.
// Transient network/TLS blips are retried instead of aborting sign-in and wiping the user code.
// pollDeviceToken 按 RFC 8628 周期轮询令牌端点，遇到瞬态网络或 TLS 抖动时自动重试而不直接清空设备码。
func (c *Client) pollDeviceToken(ctx context.Context, deviceCode string, interval time.Duration) (TokenRecord, error) {
	consecutiveNetErrs := 0
	for {
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return TokenRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "Grok device sign-in timed out or was cancelled", Cause: ctx.Err()}
		case <-timer.C:
		}

		form := url.Values{}
		form.Set("grant_type", DeviceGrantType)
		form.Set("client_id", c.clientID)
		form.Set("device_code", deviceCode)

		var resp deviceTokenResponse
		err := c.httpClient.DoForm(ctx, "grok", c.tokenURL, nil, form, &resp)
		if err == nil {
			if strings.TrimSpace(resp.AccessToken) == "" {
				return TokenRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "xAI token response missing access_token"}
			}
			exp := resp.ExpiresIn
			if exp <= 0 {
				exp = 3600
			}
			return TokenRecord{
				AccessToken:  resp.AccessToken,
				RefreshToken: resp.RefreshToken,
				ExpiresAt:    c.nowFn().UTC().Unix() + int64(exp),
			}, nil
		}

		switch parseOAuthErrorCode(err) {
		case "authorization_pending":
			consecutiveNetErrs = 0
			continue
		case "slow_down":
			consecutiveNetErrs = 0
			if c.pollOverride > 0 {
				interval += c.pollOverride
			} else {
				interval += 5 * time.Second
			}
			continue
		case "expired_token":
			return TokenRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "Grok device authorization expired"}
		case "access_denied":
			return TokenRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "Grok device authorization denied by user"}
		default:
			if provider.IsKind(err, provider.ErrNetwork) || provider.IsRetryable(err) {
				consecutiveNetErrs++
				if consecutiveNetErrs < maxConsecutivePollFailures {
					continue
				}
			}
			return TokenRecord{}, err
		}
	}
}

// accessToken returns a fresh access token, serializing refresh_token exchanges across concurrent callers.
// accessToken 返回有效的访问令牌；临近过期时在刷新锁内串行续期并持久化新令牌。
func (c *Client) accessToken(ctx context.Context) (string, error) {
	return c.accessTokenWithRejected(ctx, "")
}

// accessTokenWithRejected returns a fresh access token, forcing a refresh when rejectedToken matches the cached token.
// accessTokenWithRejected 返回有效的访问令牌；若 rejectedToken 与当前缓存一致（如遇 401）则强制刷新续期。
func (c *Client) accessTokenWithRejected(ctx context.Context, rejectedToken string) (string, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	c.mu.Lock()
	cur := c.tokens
	c.mu.Unlock()
	if cur == nil {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "not signed in to Grok subscription"}
	}
	if cur.ExpiresAt > c.nowFn().UTC().Add(RefreshSkew).Unix() && (rejectedToken == "" || cur.AccessToken != rejectedToken) {
		return cur.AccessToken, nil
	}
	if strings.TrimSpace(cur.RefreshToken) == "" {
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "Grok refresh token missing; sign in again"}
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", c.clientID)
	form.Set("refresh_token", cur.RefreshToken)

	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()

	var resp deviceTokenResponse
	if err := c.httpClient.DoForm(refreshCtx, "grok", c.tokenURL, nil, form, &resp); err != nil {
		if parseOAuthErrorCode(err) == "invalid_grant" {
			_ = c.clearCredentials()
			return "", &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "Grok subscription session expired; sign in again"}
		}
		return "", err
	}

	exp := resp.ExpiresIn
	if exp <= 0 {
		exp = 3600
	}
	nextRefresh := resp.RefreshToken
	if nextRefresh == "" {
		nextRefresh = cur.RefreshToken
	}
	updated := TokenRecord{
		AccessToken:  resp.AccessToken,
		RefreshToken: nextRefresh,
		ExpiresAt:    c.nowFn().UTC().Unix() + int64(exp),
	}

	c.mu.Lock()
	if c.tokens != cur {
		c.mu.Unlock()
		return "", &provider.Error{Kind: provider.ErrAuth, Provider: "grok", Message: "Grok login changed during refresh"}
	}
	models := c.models
	c.tokens = &updated
	c.mu.Unlock()

	_ = c.saveToDisk(updated, models)
	return updated.AccessToken, nil
}

// fetchModels queries GET {proxyBaseURL}/models using provider.DiscoverOpenAIModels and filters eligible coding models.
// fetchModels 复用 provider.DiscoverOpenAIModels 查询订阅代理模型目录，过滤不适用模型并补齐内置能力规格。
func (c *Client) fetchModels(ctx context.Context, accessToken string) ([]provider.ModelInfo, error) {
	headers := http.Header{
		"Authorization": []string{"Bearer " + accessToken},
	}
	discovered, err := provider.DiscoverOpenAIModels(ctx, c.httpClient, "grok", c.proxyBaseURL, headers)
	if err != nil {
		return nil, err
	}

	out := make([]provider.ModelInfo, 0, len(discovered))
	for _, dm := range discovered {
		if !isEligibleGrokModel(dm) {
			continue
		}
		info := provider.EnrichModelInfo(provider.ModelInfo{
			ID:           "grok:" + dm.ID,
			NativeID:     dm.ID,
			DisplayName:  dm.DisplayName,
			ProviderID:   "grok",
			ProviderName: "Grok Subscription",
			Kind:         provider.BackendGrok,
			Caps: provider.Capabilities{
				ContextWindow: dm.ContextWindow,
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
		} else if len(info.Caps.Efforts) > 0 && !containsEffort(info.Caps.Efforts, info.Caps.DefaultEffort) {
			info.Caps.DefaultEffort = info.Caps.Efforts[0]
		}
		out = append(out, info)
	}
	return out, nil
}

// loadFromDisk decrypts and loads persisted Grok tokens and models if storeFile exists.
// loadFromDisk 在本地凭据文件存在时解密并恢复 Grok 令牌与模型目录。
func (c *Client) loadFromDisk() {
	if c.storeFile == "" {
		return
	}
	raw, err := os.ReadFile(c.storeFile)
	if err != nil {
		return
	}

	var state persistedGrokState
	var env sealedGrokEnvelope
	if json.Unmarshal(raw, &env) == nil && env.Ciphertext != "" {
		if c.secretBox == nil {
			c.lastError = "secret box required to decrypt Grok subscription"
			return
		}
		plain, err := c.secretBox.UnsealString(env.Ciphertext, secretPurposeGrokCreds)
		if err != nil {
			c.lastError = "unable to decrypt saved Grok subscription; sign in again"
			return
		}
		if err := json.Unmarshal([]byte(plain), &state); err != nil {
			c.lastError = "corrupt saved Grok subscription"
			return
		}
	} else if err := json.Unmarshal(raw, &state); err != nil {
		return
	}

	if strings.TrimSpace(state.Tokens.AccessToken) != "" {
		tok := state.Tokens
		c.tokens = &tok
		c.models = state.Models
	}
}

// saveToDisk atomically writes tokens and models, sealing them via SecretBox when configured.
// saveToDisk 原子写入 Grok 令牌与模型目录；配置了 SecretBox 时自动加密存储。
func (c *Client) saveToDisk(tokens TokenRecord, models []provider.ModelInfo) error {
	if c.storeFile == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.storeFile), 0o700); err != nil {
		return fmt.Errorf("create grok store dir: %w", err)
	}

	state := persistedGrokState{Tokens: tokens, Models: models}
	var payload []byte
	var err error
	if c.secretBox != nil {
		plain, mErr := json.Marshal(state)
		if mErr != nil {
			return mErr
		}
		cipher, sErr := c.secretBox.SealString(string(plain), secretPurposeGrokCreds)
		if sErr != nil {
			return fmt.Errorf("seal grok credentials: %w", sErr)
		}
		payload, err = json.MarshalIndent(sealedGrokEnvelope{Version: 1, Ciphertext: cipher}, "", "  ")
	} else {
		payload, err = json.MarshalIndent(state, "", "  ")
	}
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	tmp := fmt.Sprintf("%s.%d.tmp", c.storeFile, time.Now().UnixNano())
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, c.storeFile); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// clearCredentials wipes in-memory tokens/models and deletes storeFile from disk.
// clearCredentials 清空内存中的 Grok 令牌与模型目录并删除磁盘凭据文件。
func (c *Client) clearCredentials() error {
	c.mu.Lock()
	c.tokens = nil
	c.models = nil
	c.lastError = ""
	onChanged := c.onChanged
	c.mu.Unlock()

	if c.storeFile != "" {
		err := os.Remove(c.storeFile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if onChanged != nil {
		onChanged()
	}
	return nil
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// isEligibleGrokModel filters out image-generation, non-language, and multi-agent models unsuitable for coding harness turns.
// isEligibleGrokModel 过滤掉生图、非文本对话后端及 multi-agent 等不适合编码代理循环的 Grok 模型。
func isEligibleGrokModel(dm provider.DiscoveredModel) bool {
	if !dm.Tools {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(dm.ID))
	if lower == "" || strings.HasPrefix(lower, "grok-imagine") || strings.Contains(lower, "multi-agent") {
		return false
	}
	if dm.APIBackend != "" {
		switch dm.APIBackend {
		case "responses", "chat", "language":
		default:
			return false
		}
	}
	return true
}

// containsEffort reports whether efforts contains target.
// containsEffort 判断档位切片中是否包含指定的目标思考档位。
func containsEffort(efforts []provider.Effort, target provider.Effort) bool {
	if target == provider.EffortDefault {
		return false
	}
	for _, e := range efforts {
		if e == target {
			return true
		}
	}
	return false
}

// parseOAuthErrorCode extracts the RFC 6749/8628 string "error" code from a provider.Error response.
// parseOAuthErrorCode 从 provider.Error 中提取 RFC 8628 标准 OAuth 错误码（如 authorization_pending）。
func parseOAuthErrorCode(err error) string {
	var pe *provider.Error
	if !errors.As(err, &pe) {
		return ""
	}
	var body oauthErrorBody
	if json.Unmarshal([]byte(pe.Message), &body) == nil && body.Error != "" {
		return strings.TrimSpace(body.Error)
	}
	for _, code := range []string{"authorization_pending", "slow_down", "expired_token", "access_denied", "invalid_grant"} {
		if strings.Contains(pe.Message, code) {
			return code
		}
	}
	return ""
}

//endregion -----------------------------------------------------------------
