/*
    WITTYCODE APPLICATION

	OpenAI Responses wire protocol encoder and SSE stream decoder

    File    : core/provider/wire/responses.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:54
	Note	: Shared by api (OpenAI + BYOK xAI), gpt (ChatGPT Plan), and grok (Grok Build OAuth).
*/

package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"wittycode/core/provider"
)

// region Structs -----------------------------------------------------------

// responsesRequest models the top-level JSON body accepted by POST /responses.
// responsesRequest 对应 POST /responses 接口的顶层 JSON 请求体结构。
type responsesRequest struct {
	Model             string                  `json:"model"`
	Instructions      string                  `json:"instructions,omitempty"`
	Input             []any                   `json:"input"`
	Store             bool                    `json:"store"`
	Stream            bool                    `json:"stream"`
	Tools             []responsesToolDecl     `json:"tools,omitempty"`
	ToolChoice        string                  `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool                   `json:"parallel_tool_calls,omitempty"`
	Reasoning         *responsesReasoningOpts `json:"reasoning,omitempty"`
	Include           []string                `json:"include,omitempty"`
	PromptCacheKey    string                  `json:"prompt_cache_key,omitempty"`
	ServiceTier       string                  `json:"service_tier,omitempty"`
	MaxOutputTokens   int                     `json:"max_output_tokens,omitempty"`
}

// responsesToolDecl encodes one flat function tool declaration for Responses API.
// responsesToolDecl 编码 Responses API 的扁平函数工具声明。
type responsesToolDecl struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      *bool           `json:"strict,omitempty"`
}

// responsesReasoningOpts encodes reasoning effort and summary preferences.
// responsesReasoningOpts 编码思考强度与摘要输出选项。
type responsesReasoningOpts struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// responsesMessageItem encodes a user, assistant, or developer message in the input array.
// responsesMessageItem 编码输入数组中的用户、助手或开发者消息项。
type responsesMessageItem struct {
	Type    string                 `json:"type"`
	Role    string                 `json:"role"`
	Content []responsesContentPart `json:"content"`
}

// responsesContentPart encodes a text or image part inside a Responses message item.
// responsesContentPart 编码 Responses 消息项中的文本或图片内容块。
type responsesContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

// responsesReasoningItem replays an encrypted reasoning item to the same origin.
// responsesReasoningItem 向同源端点回放加密思考块。
type responsesReasoningItem struct {
	Type             string                `json:"type"`
	Summary          []responsesSummaryTxt `json:"summary"`
	EncryptedContent string                `json:"encrypted_content"`
}

// responsesSummaryTxt holds one readable reasoning summary entry.
// responsesSummaryTxt 保存单条可读的思考摘要文本项。
type responsesSummaryTxt struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// responsesFunctionCallItem encodes an assistant function_call history item.
// responsesFunctionCallItem 编码助手发起的工具调用历史项。
type responsesFunctionCallItem struct {
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// responsesFunctionOutputItem encodes a tool execution result paired by call_id.
// responsesFunctionOutputItem 编码按 call_id 配对的工具执行结果项。
type responsesFunctionOutputItem struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

// responsesSSEEvent captures fields across all Responses SSE event types.
// responsesSSEEvent 解码 Responses SSE 流中各类事件的通用字段。
type responsesSSEEvent struct {
	Type   string `json:"type"`
	ItemID string `json:"item_id"`
	Delta  string `json:"delta"`
	Text   string `json:"text"`
	Args   string `json:"arguments"`
	Item   *struct {
		ID               string `json:"id"`
		Type             string `json:"type"`
		CallID           string `json:"call_id"`
		Name             string `json:"name"`
		Arguments        string `json:"arguments"`
		EncryptedContent string `json:"encrypted_content"`
		Summary          []struct {
			Text string `json:"text"`
		} `json:"summary"`
	} `json:"item"`
	Response *struct {
		ID                string `json:"id"`
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Usage *struct {
			InputTokens        int `json:"input_tokens"`
			OutputTokens       int `json:"output_tokens"`
			InputTokensDetails *struct {
				CachedTokens     int  `json:"cached_tokens"`
				CacheWriteTokens *int `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
			OutputTokensDetails *struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"response"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// StreamResponses encodes req into OpenAI Responses format, streams POST /responses,
// and emits normalized provider.ModelData via StreamEmitter.
// StreamResponses 将请求编码为 OpenAI Responses 格式、流式请求 POST /responses，并统一输出 ModelData。
func StreamResponses(
	ctx context.Context,
	client *provider.HTTPClient,
	opts Options,
	req provider.Request,
	emit provider.EmitFunc,
) error {
	body, err := EncodeResponsesRequest(opts, req)
	if err != nil {
		return fmt.Errorf("encode responses request: %w", err)
	}

	endpoint := strings.TrimRight(opts.BaseURL, "/") + "/responses"
	headers := cloneSSEHeaders(opts.Headers)
	providerName := opts.ProviderName
	if providerName == "" {
		providerName = "openai"
	}

	resp, err := client.DoStream(ctx, providerName, http.MethodPost, endpoint, headers, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	sseReader := NewSSEReader(resp.Body, client.IdleTimeout())
	defer func() { _ = sseReader.Close() }()

	return DecodeResponsesSSE(ctx, sseReader, providerName, origin, emit)
}

// EncodeResponsesRequest builds the stateless JSON request body for OpenAI Responses endpoints.
// EncodeResponsesRequest 组装无状态的 OpenAI Responses JSON 请求体。
func EncodeResponsesRequest(opts Options, req provider.Request) ([]byte, error) {
	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	sanitized := provider.SanitizeHistory(req.Messages, origin, provider.Capabilities{
		Images: opts.SupportsImages,
	})

	inputs := encodeResponsesInput(sanitized, origin)
	topInstructions := strings.TrimSpace(req.Instructions)
	if req.Shape.CacheDeveloperInstructions && topInstructions != "" {
		devHead := responsesMessageItem{
			Type: "message",
			Role: "developer",
			Content: []responsesContentPart{{
				Type: "input_text",
				Text: topInstructions,
			}},
		}
		inputs = append([]any{devHead}, inputs...)
		topInstructions = ""
	}
	payload := responsesRequest{
		Model:           opts.NativeModel,
		Instructions:    topInstructions,
		Input:           inputs,
		Store:           false,
		Stream:          true,
		MaxOutputTokens: opts.MaxOutput,
	}

	if len(req.Tools) > 0 {
		tools := make([]responsesToolDecl, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, responsesToolDecl{
				Type:        "function",
				Name:        t.Name,
				Description: t.Description,
				Parameters:  nonEmptySchema(t.Parameters),
				Strict:      t.Strict,
			})
		}
		payload.Tools = tools
		payload.ToolChoice = "auto"
		parallel := req.Shape.ParallelToolCalls
		payload.ParallelToolCalls = &parallel
	}

	var reasoning responsesReasoningOpts
	normEffort := provider.NormalizeEffort(string(req.Effort))
	if encoded := encodeResponsesEffort(normEffort, opts.SendNoneEffort); encoded != "" {
		reasoning.Effort = encoded
	}
	if req.Shape.ReasoningSummary != "" && normEffort != provider.EffortOff {
		reasoning.Summary = req.Shape.ReasoningSummary
	}
	if reasoning.Effort != "" || reasoning.Summary != "" {
		payload.Reasoning = &reasoning
	}

	if req.Shape.EncryptedReasoning && normEffort != provider.EffortOff {
		payload.Include = []string{"reasoning.encrypted_content"}
	}
	if !opts.StripCacheKey && req.Shape.CacheKey && req.SessionID != "" {
		payload.PromptCacheKey = req.SessionID
	}
	if !opts.StripServiceTier && req.ServiceTier != "" {
		payload.ServiceTier = req.ServiceTier
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return finalizePayload(encoded, opts.ExtraArgs, req.Shape.ToolChoice, false)
}

// DecodeResponsesSSE consumes an SSE stream from a Responses endpoint and emits unified ModelData.
// DecodeResponsesSSE 消费 Responses SSE 事件流，并通过 StreamEmitter 发射统一 ModelData。
func DecodeResponsesSSE(
	ctx context.Context,
	reader *SSEReader,
	providerName string,
	origin string,
	emit provider.EmitFunc,
) error {
	em := provider.NewStreamEmitter(ctx, origin, emit)
	var responseID string
	terminal := false

	for {
		frame, err := reader.Next(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if !terminal {
					return provider.NetworkError(providerName, em.Started(), io.ErrUnexpectedEOF)
				}
				if !em.Finished() {
					return em.Finish(provider.FinishInfo{ResponseID: responseID, StopReason: "stop"})
				}
				return nil
			}
			return provider.NetworkError(providerName, em.Started(), err)
		}

		dataText := strings.TrimSpace(string(frame.Data))
		if dataText == "" {
			continue
		}
		if dataText == "[DONE]" {
			terminal = true
			continue
		}

		var ev responsesSSEEvent
		if err := json.Unmarshal(frame.Data, &ev); err != nil {
			continue
		}
		if ev.Type == "" {
			ev.Type = frame.Event
		}
		switch ev.Type {
		case "response.completed", "response.incomplete", "response.failed":
			terminal = true
		}

		if err := applyResponsesEvent(&ev, providerName, origin, &responseID, em); err != nil {
			return err
		}
	}
}

// encodeResponsesInput converts sanitized messages into the flat Responses input item list.
// encodeResponsesInput 将清洗后的统一消息序列转换为 Responses 扁平输入项切片。
func encodeResponsesInput(messages []provider.Message, origin string) []any {
	out := make([]any, 0, len(messages))
	for _, msg := range messages {
		if msg.Role == provider.RoleTool {
			for _, p := range msg.Parts {
				if p.Kind == provider.PartToolResult && p.ToolResult != nil {
					out = append(out, responsesFunctionOutputItem{
						Type:   "function_call_output",
						CallID: p.ToolResult.CallID,
						Output: p.ToolResult.Output,
					})
				}
			}
			continue
		}

		role := string(msg.Role)
		if msg.Role == provider.RoleSystem {
			role = "developer"
		}

		var content []responsesContentPart
		flushMsg := func() {
			if len(content) == 0 {
				return
			}
			out = append(out, responsesMessageItem{
				Type:    "message",
				Role:    role,
				Content: content,
			})
			content = nil
		}

		for _, p := range msg.Parts {
			switch p.Kind {
			case provider.PartText:
				if p.Text == "" {
					continue
				}
				partType := "input_text"
				if msg.Role == provider.RoleAssistant {
					partType = "output_text"
				}
				content = append(content, responsesContentPart{Type: partType, Text: p.Text})

			case provider.PartImage:
				dataURL := imagePartDataURL(p.Image)
				if dataURL == "" {
					continue
				}
				content = append(content, responsesContentPart{Type: "input_image", ImageURL: dataURL})

			case provider.PartReasoning:
				if p.Reasoning == nil || p.Reasoning.Opaque == nil || p.Reasoning.Opaque.EncryptedContent == "" {
					continue
				}
				if !strings.EqualFold(p.Reasoning.Opaque.Origin, origin) {
					continue
				}
				flushMsg()
				var summary []responsesSummaryTxt
				if p.Reasoning.Text != "" {
					summary = append(summary, responsesSummaryTxt{Type: "summary_text", Text: p.Reasoning.Text})
				}
				out = append(out, responsesReasoningItem{
					Type:             "reasoning",
					Summary:          summary,
					EncryptedContent: p.Reasoning.Opaque.EncryptedContent,
				})

			case provider.PartToolCall:
				if p.ToolCall == nil {
					continue
				}
				flushMsg()
				out = append(out, responsesFunctionCallItem{
					Type:      "function_call",
					CallID:    p.ToolCall.ID,
					Name:      p.ToolCall.Name,
					Arguments: p.ToolCall.Arguments,
				})

			case provider.PartToolResult:
				if p.ToolResult == nil {
					continue
				}
				flushMsg()
				out = append(out, responsesFunctionOutputItem{
					Type:   "function_call_output",
					CallID: p.ToolResult.CallID,
					Output: p.ToolResult.Output,
				})
			}
		}
		flushMsg()
	}
	return out
}

// applyResponsesEvent processes one decoded Responses SSE event into StreamEmitter calls.
// applyResponsesEvent 将单条已解码的 Responses SSE 事件映射到 StreamEmitter。
func applyResponsesEvent(
	ev *responsesSSEEvent,
	providerName string,
	origin string,
	responseID *string,
	em *provider.StreamEmitter,
) error {
	switch ev.Type {
	case "response.created", "response.in_progress":
		if ev.Response != nil && ev.Response.ID != "" {
			*responseID = ev.Response.ID
		}
		return em.MarkStarted()

	case "response.output_text.delta":
		return em.PushText(ev.ItemID, ev.Delta)

	case "response.output_text.done":
		return em.CloseText(ev.ItemID)

	case "response.reasoning_summary_text.delta":
		return em.PushReasoning(ev.ItemID, ev.Delta)

	case "response.output_item.added":
		if ev.Item != nil && ev.Item.Type == "function_call" {
			_, err := em.BeginToolCall(ev.Item.ID, ev.Item.CallID, ev.Item.Name)
			return err
		}
		return em.MarkStarted()

	case "response.function_call_arguments.delta":
		return em.PushToolArgs(ev.ItemID, ev.Delta)

	case "response.function_call_arguments.done":
		return em.CompleteToolCall(ev.ItemID, "", "", ev.Args, "")

	case "response.output_item.done":
		if ev.Item == nil {
			return nil
		}
		switch ev.Item.Type {
		case "reasoning":
			var opaque *provider.ReasoningOpaque
			if ev.Item.EncryptedContent != "" {
				opaque = &provider.ReasoningOpaque{
					Origin:           origin,
					EncryptedContent: ev.Item.EncryptedContent,
				}
			}
			return em.SealReasoning(ev.Item.ID, opaque)
		case "function_call":
			return em.CompleteToolCall(ev.Item.ID, ev.Item.CallID, ev.Item.Name, ev.Item.Arguments, "")
		}
		return nil

	case "response.completed", "response.incomplete":
		info := provider.FinishInfo{ResponseID: *responseID, StopReason: "stop"}
		if ev.Response != nil {
			if ev.Response.ID != "" {
				info.ResponseID = ev.Response.ID
			}
			if ev.Response.IncompleteDetails != nil {
				info.StopReason = ev.Response.IncompleteDetails.Reason
				info.Incomplete = provider.NormalizeIncompleteReason(ev.Response.IncompleteDetails.Reason, ev.Response.IncompleteDetails.Reason)
			}
			if ev.Response.Usage != nil {
				u := provider.Usage{
					InputTokens:  ev.Response.Usage.InputTokens,
					OutputTokens: ev.Response.Usage.OutputTokens,
				}
				if ev.Response.Usage.InputTokensDetails != nil {
					u.CachedTokens = ev.Response.Usage.InputTokensDetails.CachedTokens
					u.CacheWriteTokens = ev.Response.Usage.InputTokensDetails.CacheWriteTokens
				}
				if ev.Response.Usage.OutputTokensDetails != nil {
					u.ReasoningTokens = ev.Response.Usage.OutputTokensDetails.ReasoningTokens
				}
				em.SetUsage(u)
			}
		}
		if ev.Type == "response.incomplete" && info.Incomplete == "" {
			info.Incomplete = "other"
		}
		return em.Finish(info)

	case "response.failed", "error":
		code := ""
		if ev.Response != nil && ev.Response.Error != nil {
			code = ev.Response.Error.Code
		} else if ev.Error != nil {
			code = ev.Error.Code
		}
		msg := "upstream responses stream failed"
		if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
			msg = ev.Response.Error.Message
		} else if ev.Error != nil && ev.Error.Message != "" {
			msg = ev.Error.Message
		}
		return &provider.Error{
			Kind:        provider.ErrProvider,
			Retryable:   transientCode(code),
			Provider:    providerName,
			Message:     msg,
			RequestSent: true,
		}
	}
	return nil
}

// encodeResponsesEffort strictly allowlists valid OpenAI Responses reasoning.effort enum values, omitting unsupported modes.
// encodeResponsesEffort 严格按白名单输出 OpenAI Responses API 合法的 reasoning.effort 枚举值，过滤不支持的持续/Ultra 等非标准模式以防上游 400。
func encodeResponsesEffort(effort provider.Effort, sendNone bool) string {
	switch effort {
	case provider.EffortOff:
		if sendNone {
			return "none"
		}
		return ""
	case provider.EffortMinimal, provider.EffortLow, provider.EffortMedium, provider.EffortHigh, provider.EffortXHigh, provider.EffortMax:
		return string(effort)
	default:
		return ""
	}
}

//endregion -----------------------------------------------------------------
