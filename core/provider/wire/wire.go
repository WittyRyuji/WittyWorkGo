/*
    WITTYCODE APPLICATION

	Stateless wire protocol options and shared payload helpers

    File    : core/provider/wire/wire.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:52
	Note	: Pure stateless HTTP protocol codecs importing only core/provider.
*/

package wire

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"wittycode/core/provider"
)

// region Constants ---------------------------------------------------------

// Default wire protocol fallback values shared across HTTP codecs.
// 各 HTTP 协议编解码共用的默认回退参数常量。
const (
	// DefaultAnthropicVersion is the standard anthropic-version header sent to Messages endpoints.
	// DefaultAnthropicVersion 是调用 Anthropic Messages 接口默认携带的版本头。
	DefaultAnthropicVersion = "2023-06-01"
	// DefaultMaxOutputTokens is used when an API insists on an explicit max output bound.
	// DefaultMaxOutputTokens 用于必须显式传入最大输出上限的协议兜底值。
	DefaultMaxOutputTokens = 16384
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Options configures one stateless HTTP streaming wire invocation.
// Options 配置单次无状态 HTTP 流式协议调用的目标地址、模型名、请求头与可选参数。
type Options struct {
	ProviderName     string
	BaseURL          string
	NativeModel      string
	Headers          http.Header
	Origin           string
	MaxOutput        int
	ThinkingBudget   int
	SupportsImages   bool
	PromptCache      bool
	StripCacheKey    bool
	StripServiceTier bool
	SendNoneEffort   bool
	ExtraArgs        json.RawMessage
}

// BedrockOptions configures one AWS Bedrock Converse Stream invocation (SigV4 or bearer token).
// BedrockOptions 配置单次 AWS Bedrock Converse Stream 调用的区服、签名凭据与模型参数。
type BedrockOptions struct {
	ProviderName   string
	Region         string
	BaseURL        string
	NativeModel    string
	AccessKey      string
	SecretKey      string
	SessionToken   string
	BearerToken    string
	Headers        http.Header
	MaxOutput      int
	ThinkingBudget int
	SupportsImages bool
	PromptCache    bool
	Now            func() time.Time
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// resolveOrigin returns opts.Origin when provided, otherwise extracts the lowercase host from baseURL.
// resolveOrigin 优先返回显式 Origin，否则从 baseURL 中提取小写主机名作为来源标识。
func resolveOrigin(explicit, baseURL string) string {
	if trimmed := strings.ToLower(strings.TrimSpace(explicit)); trimmed != "" {
		return trimmed
	}
	return provider.NormalizeOrigin(baseURL)
}

// cloneSSEHeaders returns a cloned header map ensuring Accept: text/event-stream is present.
// cloneSSEHeaders 复制请求头并补全 Accept: text/event-stream。
func cloneSSEHeaders(src http.Header) http.Header {
	out := make(http.Header, len(src)+1)
	for k, vals := range src {
		copied := make([]string, len(vals))
		copy(copied, vals)
		out[k] = copied
	}
	if out.Get("Accept") == "" {
		out.Set("Accept", "text/event-stream")
	}
	return out
}

// mergeExtraArgs merges user-supplied JSON object fields onto an encoded request payload.
// mergeExtraArgs 将用户配置的额外 JSON 字段合并到编码后的请求体顶层（用户字段优先）。
func mergeExtraArgs(encoded []byte, extra json.RawMessage) ([]byte, error) {
	trimmed := strings.TrimSpace(string(extra))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return encoded, nil
	}

	var base map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &base); err != nil {
		return nil, err
	}
	var overlay map[string]json.RawMessage
	if err := json.Unmarshal(extra, &overlay); err != nil {
		return nil, err
	}
	for k, v := range overlay {
		if strings.TrimSpace(string(v)) == "null" {
			delete(base, k)
			continue
		}
		base[k] = v
	}
	return json.Marshal(base)
}

// collectSystemText merges req.Instructions with any leading system/developer messages.
// collectSystemText 将 req.Instructions 与消息列表中的系统/开发者指令合并为单段文本。
func collectSystemText(instructions string, messages []provider.Message) string {
	var parts []string
	if s := strings.TrimSpace(instructions); s != "" {
		parts = append(parts, s)
	}
	for _, m := range messages {
		if m.Role != provider.RoleSystem && m.Role != provider.RoleDeveloper {
			continue
		}
		if text := joinTextParts(m.Parts); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// joinTextParts concatenates all PartText elements in parts.
// joinTextParts 顺序拼接消息中的所有纯文本内容块。
func joinTextParts(parts []provider.Part) string {
	var sb strings.Builder
	for _, p := range parts {
		if p.Kind == provider.PartText && p.Text != "" {
			sb.WriteString(p.Text)
		}
	}
	return sb.String()
}

// parseJSONObjectOrEmpty unmarshals raw JSON arguments into a JSON object, falling back to an empty object.
// parseJSONObjectOrEmpty 将工具参数 JSON 解析为对象；若非对象或解析失败则返回空对象。
func parseJSONObjectOrEmpty(raw string) map[string]any {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err == nil && obj != nil {
		return obj
	}
	return map[string]any{}
}

// nonEmptySchema ensures tool parameter schemas default to a valid empty JSON Schema object.
// nonEmptySchema 确保工具参数 Schema 为空时回落为合法的空 JSON Schema 对象。
func nonEmptySchema(raw json.RawMessage) json.RawMessage {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return raw
}

// imagePartDataURL returns a ready-to-send data: URL from ImagePart, synthesizing base64 from raw Data when DataURL is empty.
// imagePartDataURL 从 ImagePart 提取可直接传输的 data: URL；当 DataURL 为空但携带原始字节 Data 时自动按 MimeType 编码生成。
func imagePartDataURL(img *provider.ImagePart) string {
	if img == nil {
		return ""
	}
	if u := strings.TrimSpace(img.DataURL); u != "" {
		return u
	}
	if len(img.Data) == 0 {
		return ""
	}
	mime := strings.TrimSpace(img.MimeType)
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
}

//endregion -----------------------------------------------------------------
