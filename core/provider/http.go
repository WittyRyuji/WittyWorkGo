/*
    WITTYCODE APPLICATION

	Unified streaming HTTP client with timeout separation and header redaction

    File    : core/provider/http.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:43
	Note	: Never sets a global http.Client.Timeout that would kill long-running SSE streams.
*/

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// region Constants & Vars --------------------------------------------------

// Default network timeout, body limit, and user-agent constants for HTTPClient.
// HTTPClient 默认的连接、首包、空闲超时、错误体上限及 User-Agent 常量。
const (
	defaultConnectTimeout  = 20 * time.Second
	defaultHeaderTimeout   = 60 * time.Second
	defaultIdleTimeout     = 120 * time.Second
	defaultJSONTimeout     = 30 * time.Second
	defaultMaxErrorBodyLen = 64 * 1024
	defaultUserAgent       = "WittyCode/0.1"
)

// redactedHeaderNames lists lowercase HTTP header keys masked by SanitizeHeaders.
// redactedHeaderNames 列出 SanitizeHeaders 日志脱敏时必须屏蔽的小写请求头名称。
var redactedHeaderNames = map[string]struct{}{
	"authorization":        {},
	"x-api-key":            {},
	"x-goog-api-key":       {},
	"api-key":              {},
	"cookie":               {},
	"set-cookie":           {},
	"x-amz-security-token": {},
	"proxy-authorization":  {},
}

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// HTTPConfig tunes connection, header, and streaming idle timeouts for HTTPClient.
// HTTPConfig 配置 HTTPClient 的建连、响应头、流空闲超时、代理回调及可注入的测试 Transport。
type HTTPConfig struct {
	ConnectTimeout time.Duration
	HeaderTimeout  time.Duration
	IdleTimeout    time.Duration
	UserAgent      string
	Proxy          func(*http.Request) (*url.URL, error)
	Transport      http.RoundTripper
}

// HTTPClient performs JSON and streaming HTTP requests across all provider backends.
// HTTPClient 为所有 Provider 后端提供统一的 JSON 请求与长连接流式传输能力。
type HTTPClient struct {
	client      *http.Client
	idleTimeout time.Duration
	userAgent   string
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewHTTPClient creates an HTTPClient suitable for long-lived SSE and EventStream connections.
// NewHTTPClient 创建适用于长连接 SSE 与二进制 EventStream 的 HTTPClient。
func NewHTTPClient(cfg HTTPConfig) *HTTPClient {
	connectTimeout := cfg.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = defaultConnectTimeout
	}
	headerTimeout := cfg.HeaderTimeout
	if headerTimeout <= 0 {
		headerTimeout = defaultHeaderTimeout
	}
	idleTimeout := cfg.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = defaultIdleTimeout
	}
	userAgent := strings.TrimSpace(cfg.UserAgent)
	if userAgent == "" {
		userAgent = defaultUserAgent
	}

	transport := cfg.Transport
	if transport == nil {
		proxyFn := cfg.Proxy
		if proxyFn == nil {
			proxyFn = http.ProxyFromEnvironment
		}
		dialer := &net.Dialer{
			Timeout:   connectTimeout,
			KeepAlive: 30 * time.Second,
		}
		transport = &http.Transport{
			Proxy:                 proxyFn,
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          32,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   connectTimeout,
			ResponseHeaderTimeout: headerTimeout,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}

	return &HTTPClient{
		client:      &http.Client{Transport: transport},
		idleTimeout: idleTimeout,
		userAgent:   userAgent,
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// IdleTimeout returns the configured per-frame read idle timeout for streaming decoders.
// IdleTimeout 返回供流式解码器使用的单帧读空闲超时时间。
func (c *HTTPClient) IdleTimeout() time.Duration {
	return c.idleTimeout
}

// DoJSON executes a bounded JSON request and decodes a 2xx response into dst (when non-nil).
// DoJSON 发送有超时的 JSON HTTP 请求，并在 2xx 成功时将响应体解码到 dst。
func (c *HTTPClient) DoJSON(
	ctx context.Context,
	providerName string,
	method string,
	rawURL string,
	headers http.Header,
	reqBody any,
	dst any,
) error {
	var bodyReader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal %s request: %w", providerName, err)
		}
		bodyReader = bytes.NewReader(encoded)
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, defaultJSONTimeout)
		defer cancel()
	}

	req, err := c.newRequest(reqCtx, method, rawURL, headers, bodyReader, reqBody != nil)
	if err != nil {
		return err
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return NetworkError(providerName, false, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, defaultMaxErrorBodyLen))
		return ClassifyHTTPStatus(providerName, resp.StatusCode, errBody)
	}

	if dst == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return &Error{
			Kind:        ErrProvider,
			Provider:    providerName,
			StatusCode:  resp.StatusCode,
			Message:     fmt.Sprintf("decode json response: %v", err),
			RequestSent: true,
			Cause:       err,
		}
	}
	return nil
}

// DoForm submits an application/x-www-form-urlencoded POST request and decodes a 2xx JSON response into dst.
// DoForm 发送 application/x-www-form-urlencoded 表单 POST 请求（用于 OAuth 换码/刷新/吊销），并在 2xx 时解码 JSON 响应。
func (c *HTTPClient) DoForm(
	ctx context.Context,
	providerName string,
	rawURL string,
	headers http.Header,
	form url.Values,
	dst any,
) error {
	reqCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, defaultJSONTimeout)
		defer cancel()
	}

	mergedHeaders := make(http.Header, len(headers)+2)
	for k, vals := range headers {
		copied := make([]string, len(vals))
		copy(copied, vals)
		mergedHeaders[k] = copied
	}
	mergedHeaders.Set("Content-Type", "application/x-www-form-urlencoded")
	if mergedHeaders.Get("Accept") == "" {
		mergedHeaders.Set("Accept", "application/json")
	}

	req, err := c.newRequest(reqCtx, http.MethodPost, rawURL, mergedHeaders, strings.NewReader(form.Encode()), false)
	if err != nil {
		return err
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return NetworkError(providerName, false, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, defaultMaxErrorBodyLen))
		return ClassifyHTTPStatus(providerName, resp.StatusCode, errBody)
	}

	if dst == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return &Error{
			Kind:        ErrProvider,
			Provider:    providerName,
			StatusCode:  resp.StatusCode,
			Message:     fmt.Sprintf("decode form json response: %v", err),
			RequestSent: true,
			Cause:       err,
		}
	}
	return nil
}

// DoStream opens a streaming HTTP response; callers must close resp.Body when finished.
// DoStream 发起流式 HTTP 请求并返回 2xx 响应，调用方须在消费结束后关闭 resp.Body。
func (c *HTTPClient) DoStream(
	ctx context.Context,
	providerName string,
	method string,
	rawURL string,
	headers http.Header,
	reqBody []byte,
) (*http.Response, error) {
	var bodyReader io.Reader
	if len(reqBody) > 0 {
		bodyReader = bytes.NewReader(reqBody)
	}

	req, err := c.newRequest(ctx, method, rawURL, headers, bodyReader, len(reqBody) > 0)
	if err != nil {
		return nil, err
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, NetworkError(providerName, false, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, defaultMaxErrorBodyLen))
		_ = resp.Body.Close()
		e := ClassifyHTTPStatus(providerName, resp.StatusCode, errBody)
		e.RetryAfter = retryDelay(resp.Header.Get("Retry-After"), time.Now())
		return nil, e
	}
	return resp, nil
}

// newRequest assembles an HTTP request with default JSON/User-Agent headers and caller overrides.
// newRequest 组装 HTTP 请求，设置默认的 JSON 与 User-Agent 头并应用调用方覆盖头。
func (c *HTTPClient) newRequest(
	ctx context.Context,
	method string,
	rawURL string,
	headers http.Header,
	body io.Reader,
	hasJSONBody bool,
) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("build http request: %w", err)
	}

	if hasJSONBody {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", c.userAgent)

	for k, vals := range headers {
		req.Header.Del(k)
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	return req, nil
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// SanitizeHeaders returns a cloned header map with secret credential headers masked.
// SanitizeHeaders 返回一份屏蔽了敏感认证请求头的副本，供安全日志输出使用。
func SanitizeHeaders(h http.Header) http.Header {
	out := make(http.Header, len(h))
	for k, vals := range h {
		if _, secret := redactedHeaderNames[strings.ToLower(k)]; secret {
			out.Set(k, "[REDACTED]")
			continue
		}
		copied := make([]string, len(vals))
		copy(copied, vals)
		out[k] = copied
	}
	return out
}

//endregion -----------------------------------------------------------------

// retryDelay accepts delta seconds and HTTP dates without overflowing a duration.
// retryDelay 解析秒数与 HTTP 日期，限制换算范围以避免溢出。
func retryDelay(s string, now time.Time) time.Duration {
	if n, err := strconv.ParseUint(s, 10, 63); err == nil {
		return time.Duration(min(n, 86400)) * time.Second
	}
	if date, e := http.ParseTime(s); e == nil {
		return max(0, date.Sub(now))
	}
	return 0
}
