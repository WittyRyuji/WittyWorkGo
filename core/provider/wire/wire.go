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

	"wittycode/core/provider"
)

// region Constants ---------------------------------------------------------

// Default wire protocol fallback values shared across HTTP codecs.
// 各 HTTP 协议编解码共用的默认回退参数常量。
const (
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

// splitLeadingSystemAndDialogue extracts req.Instructions plus leading pre-dialogue system/developer messages into systemHead,
// while folding any mid-conversation system/developer updates in-place onto the following user message to keep prefix caches intact.
// splitLeadingSystemAndDialogue 仅提取 req.Instructions 及对话开始前的前导系统消息作为头部系统提示，将对话中途的 RoleDeveloper 更新块就地并入尾部用户消息以保住前缀缓存。
func splitLeadingSystemAndDialogue(instructions string, messages []provider.Message) (string, []provider.Message) {
	var sysParts []string
	if s := strings.TrimSpace(instructions); s != "" {
		sysParts = append(sysParts, s)
	}
	dialogue := make([]provider.Message, 0, len(messages))
	dialogueStarted := false
	var pendingUpdates []string

	flushPendingStandalone := func() {
		if len(pendingUpdates) == 0 {
			return
		}
		dialogue = append(dialogue, provider.Message{
			Role: provider.RoleUser,
			Parts: []provider.Part{{
				Kind: provider.PartText,
				Text: strings.Join(pendingUpdates, "\n\n"),
			}},
		})
		pendingUpdates = nil
	}

	for _, m := range messages {
		isSys := m.Role == provider.RoleSystem || m.Role == provider.RoleDeveloper
		if !dialogueStarted && isSys {
			if text := strings.TrimSpace(joinTextParts(m.Parts)); text != "" {
				sysParts = append(sysParts, text)
			}
			continue
		}
		dialogueStarted = true
		if isSys {
			if text := strings.TrimSpace(joinTextParts(m.Parts)); text != "" {
				pendingUpdates = append(pendingUpdates, text)
			}
			continue
		}
		if m.Role == provider.RoleUser && len(pendingUpdates) > 0 {
			prefixText := strings.Join(pendingUpdates, "\n\n")
			pendingUpdates = nil
			mergedParts := make([]provider.Part, 0, len(m.Parts)+1)
			if len(m.Parts) > 0 && m.Parts[0].Kind == provider.PartText {
				mergedParts = append(mergedParts, provider.Part{
					Kind: provider.PartText,
					Text: prefixText + "\n\n" + m.Parts[0].Text,
				})
				mergedParts = append(mergedParts, m.Parts[1:]...)
			} else {
				mergedParts = append(mergedParts, provider.Part{
					Kind: provider.PartText,
					Text: prefixText,
				})
				mergedParts = append(mergedParts, m.Parts...)
			}
			dialogue = append(dialogue, provider.Message{
				Role:  m.Role,
				Parts: mergedParts,
			})
			continue
		}
		flushPendingStandalone()
		dialogue = append(dialogue, m)
	}
	flushPendingStandalone()
	return strings.Join(sysParts, "\n\n"), dialogue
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

// finalizePayload applies the host prohibition after all user overlays.
// finalizePayload 在自定义覆盖项合并后强制执行宿主禁用决定。
func finalizePayload(payload, extra []byte, choice provider.ToolChoice, gemini bool) ([]byte, error) {
	raw, e := mergeExtraArgs(payload, extra)
	if e != nil || choice != provider.ToolChoiceNone {
		return raw, e
	}
	var base map[string]json.RawMessage
	if err := json.Unmarshal(raw, &base); err != nil {
		return nil, err
	}
	if gemini {
		delete(base, "tool_config")
		base["toolConfig"] = json.RawMessage(`{"functionCallingConfig":{"mode":"NONE"}}`)
	} else {
		delete(base, "parallel_tool_calls")
		base["tool_choice"] = json.RawMessage(`"none"`)
	}
	return json.Marshal(base)
}

// transientCode recognizes explicit overload and rate-limit errors, never arbitrary text.
// transientCode 仅接受明确的过载与限流错误码，不按任意报错文本重试。
func transientCode(code string) bool {
	switch strings.ToLower(code) {
	case "429", "500", "502", "503", "504", "rate_limit_exceeded", "server_error", "overloaded_error", "overloaded", "rate_limit_error":
		return true
	}
	return false
}
