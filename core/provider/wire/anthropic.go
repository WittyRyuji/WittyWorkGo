/*
    WITTYCODE APPLICATION

	Anthropic Messages wire protocol encoder and SSE stream decoder

    File    : core/provider/wire/anthropic.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:58
	Note	: Supports Prompt Cache breakpoints, Extended Thinking signatures, and redacted thinking replay.
*/

package wire

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"wittycode/core/provider"
)

// region Constants ---------------------------------------------------------

// Effort-to-thinking-token-budget defaults for Anthropic Extended Thinking.
// Anthropic Extended Thinking 各思考强度对应的默认 Token 预算表。
const (
	anthropicBudgetMinimal = 1024
	anthropicBudgetLow     = 4096
	anthropicBudgetMedium  = 10240
	anthropicBudgetHigh    = 20480
	anthropicBudgetXHigh   = 32768
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// anthropicRequest models the JSON body accepted by POST /v1/messages.
// anthropicRequest 对应 POST /v1/messages 接口的顶层请求体结构。
type anthropicRequest struct {
	Model     string              `json:"model"`
	MaxTokens int                 `json:"max_tokens"`
	Stream    bool                `json:"stream"`
	System    []anthropicSysBlock `json:"system,omitempty"`
	Messages  []anthropicMessage  `json:"messages"`
	Tools     []anthropicToolDecl `json:"tools,omitempty"`
	Thinking  *anthropicThinking  `json:"thinking,omitempty"`
}

// anthropicCacheControl marks a prefix block eligible for Anthropic ephemeral caching.
// anthropicCacheControl 标记可供 Anthropic 临时缓存复用的前缀断点。
type anthropicCacheControl struct {
	Type string `json:"type"`
}

// anthropicSysBlock encodes one system instruction block with optional prompt caching.
// anthropicSysBlock 编码带可选缓存断点的系统指令块。
type anthropicSysBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

// anthropicThinking enables Anthropic Extended Thinking with an explicit token budget.
// anthropicThinking 开启 Anthropic 深度思考并指定预算上限。
type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

// anthropicToolDecl declares one tool schema in Anthropic's input_schema format.
// anthropicToolDecl 按 Anthropic input_schema 格式声明工具。
type anthropicToolDecl struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  json.RawMessage        `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

// anthropicMessage encodes one strictly alternating user or assistant turn.
// anthropicMessage 编码严格交替的 user 或 assistant 回合消息。
type anthropicMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

// anthropicTextBlock encodes a text content block.
// anthropicTextBlock 编码纯文本内容块。
type anthropicTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// anthropicImageBlock encodes a base64 inline image content block.
// anthropicImageBlock 编码 base64 内联图片内容块。
type anthropicImageBlock struct {
	Type   string               `json:"type"`
	Source anthropicImageSource `json:"source"`
}

// anthropicImageSource holds base64 image media type and payload.
// anthropicImageSource 保存图片的媒体类型与 base64 数据。
type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// anthropicThinkingBlock replays a signed assistant thinking block back to Anthropic.
// anthropicThinkingBlock 向同源 Anthropic 端点原样回放带签名的思考块。
type anthropicThinkingBlock struct {
	Type      string `json:"type"`
	Thinking  string `json:"thinking"`
	Signature string `json:"signature"`
}

// anthropicRedactedBlock replays a redacted thinking block unchanged.
// anthropicRedactedBlock 原样回放 Anthropic 的脱敏思考块。
type anthropicRedactedBlock struct {
	Type string `json:"type"`
	Data string `json:"data"`
}

// anthropicToolUseBlock encodes an assistant tool_use request in history.
// anthropicToolUseBlock 编码历史消息中的助手 tool_use 块。
type anthropicToolUseBlock struct {
	Type  string         `json:"type"`
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
}

// anthropicToolResultBlock encodes a user-role tool execution output paired by tool_use_id.
// anthropicToolResultBlock 编码 user 角色下按 tool_use_id 配对的工具执行结果块。
type anthropicToolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

// anthropicSSEEvent captures all streaming SSE event fields from Anthropic Messages.
// anthropicSSEEvent 解码 Anthropic Messages SSE 流中的各类事件字段。
type anthropicSSEEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		ID    string `json:"id"`
		Usage *struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
		Data string `json:"data"`
	} `json:"content_block"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// anthropicBlockState remembers per-index block metadata until content_block_stop arrives.
// anthropicBlockState 按索引记录进行中内容块的元数据，直到收到 content_block_stop。
type anthropicBlockState struct {
	kind         string
	itemID       string
	signature    strings.Builder
	redactedData string
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// StreamAnthropic encodes req for Anthropic Messages, streams POST /v1/messages,
// and emits normalized provider.ModelData.
// StreamAnthropic 编码并流式请求 Anthropic Messages 接口，输出统一 ModelData。
func StreamAnthropic(
	ctx context.Context,
	client *provider.HTTPClient,
	opts Options,
	req provider.Request,
	emit provider.EmitFunc,
) error {
	body, err := EncodeAnthropicRequest(opts, req)
	if err != nil {
		return fmt.Errorf("encode anthropic request: %w", err)
	}

	base := strings.TrimRight(opts.BaseURL, "/")
	endpoint := base + "/v1/messages"
	if strings.HasSuffix(base, "/v1") {
		endpoint = base + "/messages"
	}

	headers := cloneSSEHeaders(opts.Headers)
	if headers.Get("anthropic-version") == "" {
		headers.Set("anthropic-version", DefaultAnthropicVersion)
	}
	providerName := opts.ProviderName
	if providerName == "" {
		providerName = "anthropic"
	}

	resp, err := client.DoStream(ctx, providerName, http.MethodPost, endpoint, headers, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	sseReader := provider.NewSSEReader(resp.Body, client.IdleTimeout())
	defer func() { _ = sseReader.Close() }()

	return DecodeAnthropicSSE(ctx, sseReader, providerName, origin, emit)
}

// EncodeAnthropicRequest builds the JSON body for Anthropic Messages API.
// EncodeAnthropicRequest 将中立 Request 编码为 Anthropic Messages JSON 请求体。
func EncodeAnthropicRequest(opts Options, req provider.Request) ([]byte, error) {
	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	sanitized := provider.SanitizeHistory(req.Messages, origin, provider.Capabilities{
		Images: opts.SupportsImages,
	})

	maxTokens := opts.MaxOutput
	if maxTokens <= 0 {
		maxTokens = DefaultMaxOutputTokens
	}

	var thinking *anthropicThinking
	budget := resolveAnthropicBudget(opts.ThinkingBudget, req.Effort)
	if budget > 0 {
		thinking = &anthropicThinking{Type: "enabled", BudgetTokens: budget}
		if maxTokens <= budget {
			maxTokens = budget + 4096
		}
	}

	payload := anthropicRequest{
		Model:     opts.NativeModel,
		MaxTokens: maxTokens,
		Stream:    true,
		Messages:  encodeAnthropicMessages(sanitized, origin, opts.SupportsImages),
		Thinking:  thinking,
	}

	if sys := collectSystemText(req.Instructions, sanitized); sys != "" {
		block := anthropicSysBlock{Type: "text", Text: sys}
		if opts.PromptCache {
			block.CacheControl = &anthropicCacheControl{Type: "ephemeral"}
		}
		payload.System = []anthropicSysBlock{block}
	}

	if len(req.Tools) > 0 {
		tools := make([]anthropicToolDecl, 0, len(req.Tools))
		for i, t := range req.Tools {
			decl := anthropicToolDecl{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: nonEmptySchema(t.Parameters),
			}
			if opts.PromptCache && i == len(req.Tools)-1 {
				decl.CacheControl = &anthropicCacheControl{Type: "ephemeral"}
			}
			tools = append(tools, decl)
		}
		payload.Tools = tools
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return mergeExtraArgs(encoded, opts.ExtraArgs)
}

// DecodeAnthropicSSE consumes an Anthropic Messages SSE stream and emits unified ModelData.
// DecodeAnthropicSSE 解码 Anthropic Messages SSE 流并输出统一 ModelData。
func DecodeAnthropicSSE(
	ctx context.Context,
	reader *provider.SSEReader,
	providerName string,
	origin string,
	emit provider.EmitFunc,
) error {
	em := provider.NewEmitter(origin, emit)
	blocks := make(map[int]*anthropicBlockState)
	var responseID string
	var stopReason string
	var usage provider.Usage
	hasUsage := false

	for {
		frame, err := reader.Next(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if hasUsage {
					em.SetUsage(usage)
				}
				if !em.Finished() {
					return em.Finish(provider.FinishInfo{ResponseID: responseID, StopReason: stopReason})
				}
				return nil
			}
			return provider.NetworkError(providerName, em.Started(), err)
		}

		if len(strings.TrimSpace(string(frame.Data))) == 0 {
			continue
		}

		var ev anthropicSSEEvent
		if err := json.Unmarshal(frame.Data, &ev); err != nil {
			continue
		}
		if ev.Type == "" {
			ev.Type = frame.Event
		}

		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				responseID = ev.Message.ID
				if u := ev.Message.Usage; u != nil {
					hasUsage = true
					written := u.CacheCreationInputTokens
					usage.InputTokens = u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
					usage.CachedTokens = u.CacheReadInputTokens
					usage.OutputTokens = u.OutputTokens
					usage.CacheWriteTokens = &written
				}
			}
			if err := em.MarkStarted(); err != nil {
				return err
			}

		case "content_block_start":
			if ev.ContentBlock == nil {
				continue
			}
			itemID := fmt.Sprintf("anth_%d", ev.Index)
			st := &anthropicBlockState{kind: ev.ContentBlock.Type, itemID: itemID, redactedData: ev.ContentBlock.Data}
			blocks[ev.Index] = st
			if ev.ContentBlock.Type == "tool_use" {
				if _, err := em.BeginToolCall(itemID, ev.ContentBlock.ID, ev.ContentBlock.Name); err != nil {
					return err
				}
			}

		case "content_block_delta":
			st := blocks[ev.Index]
			if st == nil || ev.Delta == nil {
				continue
			}
			switch ev.Delta.Type {
			case "text_delta":
				if err := em.PushText(st.itemID, ev.Delta.Text); err != nil {
					return err
				}
			case "thinking_delta":
				if err := em.PushReasoning(st.itemID, ev.Delta.Thinking); err != nil {
					return err
				}
			case "signature_delta":
				st.signature.WriteString(ev.Delta.Signature)
			case "input_json_delta":
				if err := em.PushToolArgs(st.itemID, ev.Delta.PartialJSON); err != nil {
					return err
				}
			}

		case "content_block_stop":
			st := blocks[ev.Index]
			if st == nil {
				continue
			}
			switch st.kind {
			case "text":
				if err := em.CloseText(st.itemID); err != nil {
					return err
				}
			case "thinking":
				var opaque *provider.ReasoningOpaque
				if sig := st.signature.String(); sig != "" {
					opaque = &provider.ReasoningOpaque{Origin: origin, Signature: sig}
				}
				if err := em.SealReasoning(st.itemID, opaque); err != nil {
					return err
				}
			case "redacted_thinking":
				opaque := &provider.ReasoningOpaque{Origin: origin, RedactedData: st.redactedData}
				if err := em.SealReasoning(st.itemID, opaque); err != nil {
					return err
				}
			case "tool_use":
				if err := em.CompleteToolCall(st.itemID, "", "", "", ""); err != nil {
					return err
				}
			}

		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				stopReason = ev.Delta.StopReason
			}
			if ev.Usage != nil {
				hasUsage = true
				usage.OutputTokens = ev.Usage.OutputTokens
			}

		case "message_stop":
			if hasUsage {
				em.SetUsage(usage)
			}
			if err := em.Finish(provider.FinishInfo{ResponseID: responseID, StopReason: stopReason}); err != nil {
				return err
			}

		case "error":
			msg := "anthropic stream error"
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			}
			return &provider.Error{
				Kind:        provider.ErrProvider,
				Provider:    providerName,
				Message:     msg,
				RequestSent: true,
			}
		}
	}
}

// encodeAnthropicMessages normalizes messages into strictly alternating user/assistant turns.
// encodeAnthropicMessages 将对话历史规整为严格交替的 user / assistant 回合（相邻同角色自动合并）。
func encodeAnthropicMessages(messages []provider.Message, origin string, supportsImages bool) []anthropicMessage {
	var out []anthropicMessage
	appendBlock := func(role string, block any) {
		if len(out) > 0 && out[len(out)-1].Role == role {
			out[len(out)-1].Content = append(out[len(out)-1].Content, block)
			return
		}
		out = append(out, anthropicMessage{Role: role, Content: []any{block}})
	}

	for _, msg := range messages {
		if msg.Role == provider.RoleSystem || msg.Role == provider.RoleDeveloper {
			continue
		}
		role := "user"
		if msg.Role == provider.RoleAssistant {
			role = "assistant"
		}

		for _, p := range msg.Parts {
			switch p.Kind {
			case provider.PartText:
				if p.Text != "" {
					appendBlock(role, anthropicTextBlock{Type: "text", Text: p.Text})
				}
			case provider.PartImage:
				if !supportsImages || p.Image == nil {
					continue
				}
				mime, raw := p.Image.MimeType, p.Image.Data
				if len(raw) == 0 && p.Image.DataURL != "" {
					if m, d, ok := provider.ParseDataURL(p.Image.DataURL); ok {
						mime, raw = m, d
					}
				}
				if len(raw) > 0 {
					appendBlock("user", anthropicImageBlock{
						Type: "image",
						Source: anthropicImageSource{
							Type:      "base64",
							MediaType: mime,
							Data:      base64.StdEncoding.EncodeToString(raw),
						},
					})
				}
			case provider.PartReasoning:
				if p.Reasoning == nil || p.Reasoning.Opaque == nil || !strings.EqualFold(p.Reasoning.Opaque.Origin, origin) {
					continue
				}
				if p.Reasoning.Opaque.RedactedData != "" {
					appendBlock("assistant", anthropicRedactedBlock{Type: "redacted_thinking", Data: p.Reasoning.Opaque.RedactedData})
				} else if p.Reasoning.Opaque.Signature != "" {
					appendBlock("assistant", anthropicThinkingBlock{
						Type:      "thinking",
						Thinking:  p.Reasoning.Text,
						Signature: p.Reasoning.Opaque.Signature,
					})
				}
			case provider.PartToolCall:
				if p.ToolCall != nil {
					appendBlock("assistant", anthropicToolUseBlock{
						Type:  "tool_use",
						ID:    p.ToolCall.ID,
						Name:  p.ToolCall.Name,
						Input: parseJSONObjectOrEmpty(p.ToolCall.Arguments),
					})
				}
			case provider.PartToolResult:
				if p.ToolResult != nil {
					text := p.ToolResult.Output
					if text == "" {
						text = "(no output)"
					}
					appendBlock("user", anthropicToolResultBlock{
						Type:      "tool_result",
						ToolUseID: p.ToolResult.CallID,
						Content:   text,
						IsError:   p.ToolResult.IsError,
					})
				}
			}
		}
	}
	return out
}

// resolveAnthropicBudget computes the thinking token budget from explicit ThinkingBudget or Effort.
// resolveAnthropicBudget 按显式预算或统一思考档位换算 Anthropic Thinking 预算 Token 数。
func resolveAnthropicBudget(explicit int, effort provider.Effort) int {
	if effort == provider.EffortOff {
		return 0
	}
	if explicit > 0 {
		return explicit
	}
	switch effort {
	case provider.EffortMinimal:
		return anthropicBudgetMinimal
	case provider.EffortLow:
		return anthropicBudgetLow
	case provider.EffortMedium:
		return anthropicBudgetMedium
	case provider.EffortHigh:
		return anthropicBudgetHigh
	case provider.EffortXHigh, provider.EffortMax:
		return anthropicBudgetXHigh
	default:
		return 0
	}
}

//endregion -----------------------------------------------------------------
