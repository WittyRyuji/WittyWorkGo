/*
    WITTYCODE APPLICATION

	OAuth 2.0 Authorization Code + PKCE (S256) flow for Sign in with ChatGPT

    File    : core/provider/gpt/oauth.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:37
	Note	: Ephemeral 127.0.0.1 loopback callback, dynamic_agent_client registration, token exchange, refresh, and revoke.
*/

package gpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"wittycode/core/provider"
)

// region Structs -----------------------------------------------------------

// AuthorizeParams controls query parameters placed on the browser authorization URL.
// AuthorizeParams 控制生成浏览器授权跳转链接所需的各项 OAuth + PKCE 参数。
type AuthorizeParams struct {
	Endpoints     Endpoints
	RedirectURI   string
	State         string
	Nonce         string
	CodeChallenge string
	HostID        string
	AppName       string
	ClientID      string
	IDTokenHint   string
	LoginHint     string
	ForceConsent  bool
}

// JWTClaims captures identity fields extracted from an OpenID Connect ID token payload.
// JWTClaims 提取 OIDC ID Token 载荷中的主体身份与签发信息。
type JWTClaims struct {
	Issuer  string `json:"iss"`
	Subject string `json:"sub"`
	Email   string `json:"email"`
	Nonce   string `json:"nonce"`
}

// oauthTokenResponse models the JSON body returned by /api/accounts/oauth/token.
// oauthTokenResponse 对应 OAuth 换码与刷新令牌接口返回的 JSON 载荷。
type oauthTokenResponse struct {
	IDToken      string  `json:"id_token"`
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	TokenType    string  `json:"token_type"`
	ExpiresIn    float64 `json:"expires_in"`
	Scope        string  `json:"scope"`
}

// signInResult delivers the completed AccountRecord or failure from one browser callback attempt.
// signInResult 传递单次浏览器 OAuth 回调登录的最终结果或错误。
type signInResult struct {
	record AccountRecord
	err    error
}

// signInSession manages one ephemeral loopback HTTP callback server during browser sign-in.
// signInSession 管理单次浏览器登录过程中的一次性本地回调 HTTP 服务生命周期。
type signInSession struct {
	authURL      string
	redirectURI  string
	initClientID string
	state        string
	nonce        string
	verifier     string
	hostID       string
	server       *http.Server
	doneCh       chan signInResult

	once      sync.Once
	cancelCtx context.CancelFunc
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// PKCEVerifier generates a cryptographically random URL-safe PKCE verifier (64 chars).
// PKCEVerifier 生成密码学随机的 64 位 URL 安全 PKCE code_verifier。
func PKCEVerifier() (string, error) {
	return randomURLToken(48)
}

// PKCEChallenge computes the base64url-encoded SHA-256 S256 challenge for verifier.
// PKCEChallenge 计算 verifier 对应的无填充 base64url SHA-256（S256）质询串。
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// BuildAuthorizeURL constructs the Sign in with ChatGPT authorization URL.
// BuildAuthorizeURL 拼装 Sign in with ChatGPT 浏览器授权地址（首次登录自动携带 dynamic_agent_client 与 agent_name_hint）。
func BuildAuthorizeURL(p AuthorizeParams) string {
	clientID := strings.TrimSpace(p.ClientID)
	registering := clientID == ""
	if registering {
		clientID = RegistrationClientID
	}

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", p.RedirectURI)
	q.Set("scope", strings.Join(DefaultScopes, " "))
	q.Set("resource", p.Endpoints.Resource)
	q.Set("state", p.State)
	q.Set("nonce", p.Nonce)
	q.Set("code_challenge", p.CodeChallenge)
	q.Set("code_challenge_method", "S256")
	q.Set("ext_agent_host_id", p.HostID)

	if registering {
		q.Set("agent_name_hint", p.AppName)
	} else {
		if p.IDTokenHint != "" {
			q.Set("id_token_hint", p.IDTokenHint)
		}
		if p.LoginHint != "" {
			q.Set("login_hint", p.LoginHint)
		}
	}
	if p.ForceConsent {
		q.Set("prompt", "consent")
	}

	sep := "?"
	if strings.Contains(p.Endpoints.Authorize, "?") {
		sep = "&"
	}
	return p.Endpoints.Authorize + sep + q.Encode()
}

// ExchangeCode exchanges an authorization code and PKCE verifier for ChatGPT Plan tokens.
// ExchangeCode 用回调拿到的授权码与 PKCE verifier 换取访问令牌与刷新令牌。
func ExchangeCode(
	ctx context.Context,
	httpClient *provider.HTTPClient,
	endpoints Endpoints,
	clientID string,
	code string,
	redirectURI string,
	verifier string,
) (TokenSet, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", clientID)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	if endpoints.Resource != "" {
		form.Set("resource", endpoints.Resource)
	}
	return postTokenForm(ctx, httpClient, endpoints.Token, form)
}

// RefreshToken exchanges a rotating refresh token for a fresh access and refresh token pair.
// RefreshToken 使用轮换式 Refresh Token 换取全新的 Access/Refresh 令牌对。
func RefreshToken(
	ctx context.Context,
	httpClient *provider.HTTPClient,
	endpoints Endpoints,
	clientID string,
	refreshToken string,
) (TokenSet, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("refresh_token", refreshToken)
	if endpoints.Resource != "" {
		form.Set("resource", endpoints.Resource)
	}
	return postTokenForm(ctx, httpClient, endpoints.Token, form)
}

// RevokeToken notifies the authorization server to revoke a refresh token during sign-out.
// RevokeToken 在退出登录时通知授权服务器吊销 Refresh Token。
func RevokeToken(
	ctx context.Context,
	httpClient *provider.HTTPClient,
	endpoints Endpoints,
	clientID string,
	refreshToken string,
) error {
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("token", refreshToken)
	form.Set("token_type_hint", "refresh_token")

	return httpClient.DoForm(ctx, "gpt", endpoints.Revoke, nil, form, nil)
}

// ParseJWTClaims decodes the middle base64url payload segment of an OIDC ID token without logging it.
// ParseJWTClaims 解码 OIDC ID Token 的载荷段以提取 email、sub、iss 与 nonce 字段。
func ParseJWTClaims(idToken string) (JWTClaims, error) {
	parts := strings.Split(strings.TrimSpace(idToken), ".")
	if len(parts) < 2 {
		return JWTClaims{}, fmt.Errorf("malformed jwt")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return JWTClaims{}, fmt.Errorf("decode jwt payload: %w", err)
	}
	var claims JWTClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return JWTClaims{}, fmt.Errorf("unmarshal jwt claims: %w", err)
	}
	return claims, nil
}

// startSignInSession binds an ephemeral 127.0.0.1 loopback server and serves one OAuth callback.
// startSignInSession 启动一次性 127.0.0.1 临时监听服务，等待浏览器回跳并完成换码落盘。
func startSignInSession(parentCtx context.Context, c *Client, hostID string, opts SignInOptions) (*signInSession, error) {
	state, err := randomURLToken(32)
	if err != nil {
		return nil, err
	}
	nonce, err := randomURLToken(32)
	if err != nil {
		return nil, err
	}
	verifier, err := PKCEVerifier()
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", CallbackHost+":0")
	if err != nil {
		return nil, &provider.Error{Kind: provider.ErrNetwork, Provider: "gpt", Message: "cannot bind local callback port", Cause: err}
	}
	addr := ln.Addr().(*net.TCPAddr)
	redirectURI := fmt.Sprintf("http://%s:%d%s", CallbackHost, addr.Port, CallbackPath)

	authParams := AuthorizeParams{
		Endpoints:     c.endpoints,
		RedirectURI:   redirectURI,
		State:         state,
		Nonce:         nonce,
		CodeChallenge: PKCEChallenge(verifier),
		HostID:        hostID,
		AppName:       c.appName,
		ForceConsent:  opts.ForceConsent,
	}
	if !opts.Add {
		if existing, ok := c.store.ActiveRecord(); ok && existing.ClientID != "" {
			authParams.ClientID = existing.ClientID
			authParams.IDTokenHint = existing.IDToken
			authParams.LoginHint = existing.Email
		}
	}
	authURL := BuildAuthorizeURL(authParams)

	sessCtx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), c.signInTTL)
	sess := &signInSession{
		authURL:      authURL,
		redirectURI:  redirectURI,
		initClientID: authParams.ClientID,
		state:        state,
		nonce:        nonce,
		verifier:     verifier,
		hostID:       hostID,
		doneCh:       make(chan signInResult, 1),
		cancelCtx:    cancel,
	}

	mux := http.NewServeMux()
	mux.HandleFunc(CallbackPath, func(w http.ResponseWriter, r *http.Request) {
		sess.handleCallback(sessCtx, c, w, r)
	})
	sess.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = sess.server.Serve(ln)
	}()

	go func() {
		<-sessCtx.Done()
		sess.finish(c, AccountRecord{}, &provider.Error{
			Kind:     provider.ErrAuth,
			Provider: "gpt",
			Message:  "ChatGPT sign-in timed out or was cancelled",
		})
	}()

	return sess, nil
}

// handleCallback validates state, exchanges the authorization code, and saves the new AccountRecord.
// handleCallback 校验回调 state、换取访问令牌、校验 ID Token 并持久化账号记录。
func (s *signInSession) handleCallback(ctx context.Context, c *Client, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// Validate CSRF state FIRST so untrusted local probes cannot abort an active sign-in via forged ?error= callbacks.
	gotState := q.Get("state")
	if subtle.ConstantTimeCompare([]byte(gotState), []byte(s.state)) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, "state mismatch")
		return
	}

	if errCode := strings.TrimSpace(q.Get("error")); errCode != "" {
		desc := strings.TrimSpace(q.Get("error_description"))
		msg := errCode
		if desc != "" {
			msg += ": " + desc
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, "<html><body><h3>Sign-in was declined.</h3><p>You may close this tab.</p></body></html>")
		s.finish(c, AccountRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: msg})
		return
	}

	code := strings.TrimSpace(q.Get("code"))
	issuedClientID := strings.TrimSpace(q.Get("client_id"))
	if issuedClientID == "" {
		issuedClientID = strings.TrimSpace(s.initClientID)
	}
	if issuedClientID == "" {
		if existing, ok := c.store.ActiveRecord(); ok {
			issuedClientID = existing.ClientID
		}
	}
	if code == "" || issuedClientID == "" || issuedClientID == RegistrationClientID {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, "missing code or issued client_id")
		s.finish(c, AccountRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "callback missing authorization code or issued client_id"})
		return
	}

	tokens, err := ExchangeCode(ctx, c.httpClient, c.endpoints, issuedClientID, code, s.redirectURI, s.verifier)
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprint(w, "<html><body><h3>Token exchange failed.</h3><p>Return to WittyCode and try again.</p></body></html>")
		s.finish(c, AccountRecord{}, err)
		return
	}

	var claims JWTClaims
	if tokens.IDToken != "" {
		parsed, parseErr := ParseJWTClaims(tokens.IDToken)
		if parseErr != nil {
			s.finish(c, AccountRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "invalid id_token", Cause: parseErr})
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if parsed.Nonce != "" && subtle.ConstantTimeCompare([]byte(parsed.Nonce), []byte(s.nonce)) != 1 {
			s.finish(c, AccountRecord{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "id_token nonce mismatch"})
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		claims = parsed
	}

	scopes := tokens.Scopes
	if len(scopes) == 0 {
		scopes = parseScopeString(q.Get("scope"))
	}

	rec := AccountRecord{
		Email:          claims.Email,
		Issuer:         firstNonEmpty(claims.Issuer, c.endpoints.Issuer),
		Subject:        claims.Subject,
		ClientID:       issuedClientID,
		ExtAgentHostID: s.hostID,
		IDToken:        tokens.IDToken,
		AccessToken:    tokens.AccessToken,
		RefreshToken:   tokens.RefreshToken,
		TokenType:      firstNonEmpty(tokens.TokenType, "Bearer"),
		ExpiresIn:      tokens.ExpiresIn,
		Scopes:         scopes,
		SavedAt:        float64(c.nowFn().UTC().Unix()),
	}

	if err := c.store.SaveAndActivate(rec); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		s.finish(c, AccountRecord{}, err)
		return
	}

	c.cache.Invalidate("")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, "<html><body><h3>Signed in to WittyCode.</h3><p>You can close this browser tab now.</p></body></html>")
	s.finish(c, rec, nil)
}

// finish completes the sign-in session once, cleans up the loopback listener, and notifies waiters.
// finish 幂等地结束登录会话、关闭临时本地监听并通知等待协程。
func (s *signInSession) finish(c *Client, rec AccountRecord, err error) {
	s.once.Do(func() {
		s.cancelCtx()
		c.signInMu.Lock()
		if c.activeSignIn == s {
			c.activeSignIn = nil
		}
		if err != nil {
			c.lastSignInErr = err.Error()
		}
		c.signInMu.Unlock()

		s.doneCh <- signInResult{record: rec, err: err}
		close(s.doneCh)

		go func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.server.Shutdown(shutCtx)
		}()
	})
}

// cancel immediately aborts an in-progress sign-in session.
// cancel 立即中止进行中的浏览器登录会话。
func (s *signInSession) cancel() {
	s.cancelCtx()
}

// postTokenForm sends an application/x-www-form-urlencoded request to the OAuth token endpoint.
// postTokenForm 向 OAuth Token 端点发送表单请求并解析返回令牌集。
func postTokenForm(ctx context.Context, httpClient *provider.HTTPClient, endpoint string, form url.Values) (TokenSet, error) {
	var resp oauthTokenResponse
	if err := httpClient.DoForm(ctx, "gpt", endpoint, nil, form, &resp); err != nil {
		return TokenSet{}, err
	}
	if strings.TrimSpace(resp.AccessToken) == "" {
		return TokenSet{}, &provider.Error{Kind: provider.ErrAuth, Provider: "gpt", Message: "token response missing access_token"}
	}
	exp := resp.ExpiresIn
	if exp <= 0 {
		exp = DefaultExpiresIn
	}
	return TokenSet{
		IDToken:      resp.IDToken,
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		TokenType:    firstNonEmpty(resp.TokenType, "Bearer"),
		ExpiresIn:    exp,
		Scopes:       parseScopeString(resp.Scope),
	}, nil
}

// randomURLToken generates n random bytes encoded as unpadded base64url text.
// randomURLToken 生成指定随机字节数的无填充 base64url 随机令牌串。
func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// parseScopeString splits a space-delimited OAuth scope string into deduplicated tokens.
// parseScopeString 将空格分隔的 OAuth scope 字符串拆分为去重切片。
func parseScopeString(raw string) []string {
	fields := strings.Fields(raw)
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if _, dup := seen[f]; dup {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

//endregion -----------------------------------------------------------------
