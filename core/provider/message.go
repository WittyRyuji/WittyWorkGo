/*
    WITTYCODE APPLICATION

	Pure cross-provider message history sanitization and data-URL parsing

    File    : core/provider/message.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:40
	Note	: Strips foreign provider replay signatures and unsupported media cleanly during cross-model turns.
*/

package provider

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"strings"
)

// region Constants ---------------------------------------------------------

// omittedImagePlaceholder replaces image parts when routing history to a text-only model.
// omittedImagePlaceholder 在切换到不支持图片的模型时替代原图片块的占位说明。
const omittedImagePlaceholder = "[image omitted: target model does not support image input]"

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// NormalizeOrigin extracts the canonical lowercase host from a provider base URL.
// NormalizeOrigin 从接口地址中提取小写 host 作为原厂思考签名的归属 Origin。
func NormalizeOrigin(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return strings.ToLower(strings.TrimSpace(rawURL))
	}
	return strings.ToLower(parsed.Host)
}

// SanitizeHistory returns a cleaned deep copy of messages suitable for targetOrigin and targetCaps.
// SanitizeHistory 返回适配目标 Origin 与能力的深拷贝消息列表，剥离异源签名与不支持的附件。
func SanitizeHistory(messages []Message, targetOrigin string, targetCaps Capabilities) []Message {
	origin := strings.ToLower(strings.TrimSpace(targetOrigin))
	out := make([]Message, 0, len(messages))

	for _, msg := range messages {
		parts := sanitizeParts(msg.Parts, origin, targetCaps)
		if len(parts) == 0 {
			continue
		}
		out = append(out, Message{
			Role:  msg.Role,
			Parts: parts,
		})
	}
	return out
}

// ParseDataURL decodes a base64 data URL (e.g. "data:image/png;base64,AAAA") into MIME type and bytes.
// ParseDataURL 解析 base64 格式的 data-URL，返回其 MIME 类型与原始字节内容。
func ParseDataURL(raw string) (string, []byte, bool) {
	if !strings.HasPrefix(raw, "data:") {
		return "", nil, false
	}
	head, encoded, found := strings.Cut(raw, ";base64,")
	if !found || encoded == "" {
		return "", nil, false
	}

	mimeType := strings.TrimSpace(strings.TrimPrefix(head, "data:"))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", nil, false
	}
	return mimeType, decoded, true
}

// sanitizeParts cleans each content part in one message and drops empty stripped items.
// sanitizeParts 清洗单条消息内的所有内容块，并剔除被剥空后的冗余项。
func sanitizeParts(parts []Part, targetOrigin string, targetCaps Capabilities) []Part {
	out := make([]Part, 0, len(parts))
	for _, p := range parts {
		sanitized, keep := sanitizePart(p, targetOrigin, targetCaps)
		if keep {
			out = append(out, sanitized)
		}
	}
	return out
}

// sanitizePart applies origin and capability rules to one typed Part.
// sanitizePart 按目标 Origin 与能力规则清洗单个强类型内容块。
func sanitizePart(p Part, targetOrigin string, targetCaps Capabilities) (Part, bool) {
	switch p.Kind {
	case PartText:
		return p, true

	case PartImage:
		if !targetCaps.Images {
			return Part{Kind: PartText, Text: omittedImagePlaceholder}, true
		}
		if p.Image == nil {
			return Part{}, false
		}
		imgCopy := *p.Image
		if len(p.Image.Data) > 0 {
			imgCopy.Data = append([]byte(nil), p.Image.Data...)
		}
		return Part{Kind: PartImage, Image: &imgCopy}, true

	case PartReasoning:
		if p.Reasoning == nil {
			return Part{}, false
		}
		rsn := ReasoningPart{Text: p.Reasoning.Text}
		if p.Reasoning.Opaque != nil && sameOrigin(p.Reasoning.Opaque.Origin, targetOrigin) {
			opaqueCopy := *p.Reasoning.Opaque
			rsn.Opaque = &opaqueCopy
		}
		if rsn.Text == "" && !rsn.Opaque.HasReplayPayload() {
			return Part{}, false
		}
		return Part{Kind: PartReasoning, Reasoning: &rsn}, true

	case PartToolCall:
		if p.ToolCall == nil {
			return Part{}, false
		}
		tc := *p.ToolCall
		if !sameOrigin(tc.Origin, targetOrigin) {
			tc.Signature = ""
			tc.Origin = ""
		}
		return Part{Kind: PartToolCall, ToolCall: &tc}, true

	case PartToolResult:
		if p.ToolResult == nil {
			return Part{}, false
		}
		tr := *p.ToolResult
		return Part{Kind: PartToolResult, ToolResult: &tr}, true

	default:
		return Part{}, false
	}
}

// sameOrigin checks whether two non-empty provider origins match case-insensitively.
// sameOrigin 不区分大小写判断两个非空来源 Origin 是否一致。
func sameOrigin(a, b string) bool {
	na := strings.ToLower(strings.TrimSpace(a))
	nb := strings.ToLower(strings.TrimSpace(b))
	return na != "" && nb != "" && na == nb
}

//endregion -----------------------------------------------------------------

// EstimateImageTokens reserves a conservative tile budget from encoded dimensions.
// EstimateImageTokens 按已缩放图片尺寸估算分块预算，未知尺寸维持原预留量。
func EstimateImageTokens(part *ImagePart) int {
	if part == nil {
		return 512
	}
	var r io.Reader = bytes.NewReader(part.Data)
	if len(part.Data) == 0 {
		_, encoded, ok := strings.Cut(part.DataURL, ";base64,")
		if !ok {
			return 512
		}
		r = base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))
	}
	cfg, _, err := image.DecodeConfig(io.LimitReader(r, 256<<10))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 512
	}
	tiles := ((min(cfg.Width, 65536) + 511) / 512) * ((min(cfg.Height, 65536) + 511) / 512)
	return tiles * 512
}
