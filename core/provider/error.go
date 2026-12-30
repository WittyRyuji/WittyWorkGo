/*
    WITTYCODE APPLICATION

	Unified provider error classification and HTTP status mapping

    File    : core/provider/error.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:42
	Note	: Replaces scattered vendor-specific error classes with one normalized Error struct.
*/

package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// region Constants ---------------------------------------------------------

// ErrorKind categorizes provider failures for retry, handoff, and UI presentation.
// ErrorKind 对 Provider 失败类型进行统一归类，供重试、切换与界面提示使用。
type ErrorKind string

// Canonical provider failure categories.
// 标准 Provider 错误分类常量。
const (
	ErrNetwork        ErrorKind = "network"
	ErrAuth           ErrorKind = "auth"
	ErrRateLimit      ErrorKind = "rate_limit"
	ErrContextLimit   ErrorKind = "context_limit"
	ErrInvalidRequest ErrorKind = "invalid_request"
	ErrStreamAborted  ErrorKind = "stream_aborted"
	ErrNotFound       ErrorKind = "not_found"
	ErrProvider       ErrorKind = "provider"
)

// maxErrorDetailChars bounds extracted upstream error descriptions to prevent log/UI flooding.
// maxErrorDetailChars 限制上游错误摘要的最大字符长度，避免污染日志和界面。
const maxErrorDetailChars = 400

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Error is the normalized error returned by every core/provider backend and wire codec.
// Error 是所有后端和协议编解码统一返回的标准错误结构体。
type Error struct {
	RetryAfter  time.Duration
	Kind        ErrorKind
	Provider    string
	StatusCode  int
	Message     string
	Retryable   bool
	RequestSent bool
	Cause       error
}

// vendorErrorEnvelope captures common JSON error body shapes returned by LLM APIs.
// vendorErrorEnvelope 覆盖主流大模型接口返回的常见 JSON 错误体结构。
type vendorErrorEnvelope struct {
	Error *struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
		Type    string `json:"type"`
	} `json:"error"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Error formats a concise diagnostic string without exposing raw credentials.
// Error 格式化简洁的诊断信息，绝不夹带原始凭据。
func (e *Error) Error() string {
	prefix := e.Provider
	if prefix == "" {
		prefix = "provider"
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("%s (%s, HTTP %d): %s", prefix, e.Kind, e.StatusCode, e.Message)
	}
	if e.Message != "" {
		return fmt.Sprintf("%s (%s): %s", prefix, e.Kind, e.Message)
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s (%s): %v", prefix, e.Kind, e.Cause)
	}
	return fmt.Sprintf("%s (%s)", prefix, e.Kind)
}

// Unwrap exposes the underlying cause for errors.Is and errors.As inspection.
// Unwrap 暴露底层原始错误，以支持标准库的 errors.Is / errors.As 断言。
func (e *Error) Unwrap() error {
	return e.Cause
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// NetworkError wraps a transport-level connection or stream read failure.
// NetworkError 将底层网络连接或流读取故障封装为统一的 ErrNetwork。
func NetworkError(providerName string, requestSent bool, cause error) *Error {
	msg := "network error"
	if cause != nil {
		msg = cause.Error()
	}
	return &Error{
		Kind:        ErrNetwork,
		Provider:    providerName,
		Message:     msg,
		Retryable:   !requestSent,
		RequestSent: requestSent,
		Cause:       cause,
	}
}

// ClassifyHTTPStatus translates an HTTP failure status and response body into a normalized Error.
// ClassifyHTTPStatus 将 HTTP 非 2xx 状态码与响应正文归类为统一的 Error。
func ClassifyHTTPStatus(providerName string, statusCode int, body []byte) *Error {
	detail := extractVendorMessage(body)
	kind := ErrProvider
	retryable := false

	switch {
	case statusCode == 401 || statusCode == 403:
		kind = ErrAuth
	case statusCode == 404:
		kind = ErrNotFound
	case statusCode == 408 || statusCode == 429:
		kind = ErrRateLimit
		retryable = true
	case statusCode == 400 || statusCode == 413 || statusCode == 422:
		if looksLikeContextLimit(detail) || statusCode == 413 {
			kind = ErrContextLimit
		} else {
			kind = ErrInvalidRequest
		}
	case statusCode >= 500:
		kind = ErrProvider
		retryable = true
	}

	if detail == "" {
		detail = fmt.Sprintf("HTTP %d", statusCode)
	}

	return &Error{
		Kind:        kind,
		Provider:    providerName,
		StatusCode:  statusCode,
		Message:     detail,
		Retryable:   retryable,
		RequestSent: true,
	}
}

// IsRetryable reports whether err is a transient provider error eligible for retry.
// IsRetryable 判断错误是否属于可自动重试的瞬态 Provider 故障。
func IsRetryable(err error) bool {
	var pe *Error
	if !errors.As(err, &pe) {
		return false
	}
	return pe.Retryable
}

// IsKind reports whether err unwraps to a provider.Error of the given kind.
// IsKind 判断错误链中是否包含指定 ErrorKind 的 provider.Error。
func IsKind(err error, kind ErrorKind) bool {
	var pe *Error
	if !errors.As(err, &pe) {
		return false
	}
	return pe.Kind == kind
}

// extractVendorMessage extracts a readable error text from JSON or plain response bodies while filtering raw HTML.
// extractVendorMessage 从 JSON 或纯文本响应体中提取可读错误摘要，并过滤原始 HTML 报错页。
func extractVendorMessage(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}

	var env vendorErrorEnvelope
	if json.Unmarshal(body, &env) == nil {
		if env.Error != nil && strings.TrimSpace(env.Error.Message) != "" {
			return truncateText(strings.TrimSpace(env.Error.Message), maxErrorDetailChars)
		}
		if strings.TrimSpace(env.Message) != "" {
			return truncateText(strings.TrimSpace(env.Message), maxErrorDetailChars)
		}
		if strings.TrimSpace(env.Detail) != "" {
			return truncateText(strings.TrimSpace(env.Detail), maxErrorDetailChars)
		}
	}

	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "<!doctype") || strings.HasPrefix(lower, "<html") {
		return "upstream returned an HTML error page"
	}
	return truncateText(trimmed, maxErrorDetailChars)
}

// looksLikeContextLimit detects common upstream phrasing indicating the prompt exceeded context limits.
// looksLikeContextLimit 识别上游报错中表示提示词超出上下文窗口的常见关键字。
func looksLikeContextLimit(msg string) bool {
	lower := strings.ToLower(msg)
	markers := []string{
		"context_length_exceeded",
		"maximum context length",
		"context window",
		"prompt is too long",
		"input is too long",
		"exceeds the maximum number of tokens",
		"token count exceeds",
	}
	for _, marker := range markers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// truncateText caps a string at maxRunes UTF-8 runes and appends an ellipsis when trimmed.
// truncateText 按 UTF-8 字符数截断字符串并在截断末尾追加省略号。
func truncateText(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

//endregion -----------------------------------------------------------------
