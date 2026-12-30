/*
    WITTYCODE APPLICATION

	Generic OpenAI-compatible Chat Completions wire codec

    File    : core/provider/wire/chat.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:56
	Note	: Supports DeepSeek, Qwen, OpenRouter, Ollama, reasoning_content, and indexed streaming tool calls.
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

// chatRequest models the JSON body for POST /chat/completions.
// chatRequest 对应 POST /chat/completions 接口的请求体结构。
type chatRequest struct {
	Model           string             `json:"model"`
	Messages        []chatMessage      `json:"messages"`
	Stream          bool               `json:"stream"`
	StreamOptions   *chatStreamOptions `json:"stream_options,omitempty"`
	Tools           []chatToolDecl     `json:"tools,omitempty"`
	ToolChoice      string             `json:"tool_choice,omitempty"`
	MaxTokens       int                `json:"max_tokens,omitempty"`
	ReasoningEffort string             `json:"reasoning_effort,omitempty"`
}

// chatStreamOptions requests final token usage chunks in streaming mode.
// chatStreamOptions 请求兼容端点在流式末尾附带 Token 用量统计。
type chatStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// chatMessage encodes one Chat Completions conversation turn.
// chatMessage 编码 Chat Completions 对话中的单条消息。
type chatMessage struct {
	Role             string         `json:"role"`
	Content          any            `json:"content,omitempty"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
}

// chatContentPart encodes a multimodal text or image_url element.
// chatContentPart 编码多模态消息中的文本或图片地址块。
type chatContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
}

// chatImageURL wraps a data URL for OpenAI Chat Completions vision requests.
// chatImageURL 包装视觉消息中的图片 URL 对象。
type chatImageURL struct {
	URL string `json:"url"`
}

// chatToolDecl declares one callable function tool for Chat Completions.
// chatToolDecl 声明 Chat Completions 格式的函数工具。
type chatToolDecl struct {
	Type     string           `json:"type"`
	Function chatFunctionSpec `json:"function"`
}

// chatFunctionSpec describes a function tool's name, description, and JSON Schema.
// chatFunctionSpec 描述函数工具的名称、用途与 JSON Schema 参数。
type chatFunctionSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

// chatToolCall encodes an assistant tool call in message history.
// chatToolCall 编码历史消息中的助手工具调用记录。
type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatFunctionCall `json:"function"`
}

// chatFunctionCall holds tool name and serialized JSON arguments.
// chatFunctionCall 保存工具名与序列化后的 JSON 参数文本。
type chatFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// chatChunk models one streaming SSE chunk returned by /chat/completions.
// chatChunk 对应 /chat/completions 返回的单帧流式 SSE JSON 块。
type chatChunk struct {
	ID      string `json:"id"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Code    json.RawMessage `json:"code"`
		Type    string          `json:"type"`
		Message string          `json:"message"`
	} `json:"error"`
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// StreamChat encodes req into OpenAI Chat Completions format, streams POST /chat/completions,
// and emits unified provider.ModelData.
// StreamChat 编码并流式请求 POST /chat/completions，将增量内容统一翻译为 ModelData。
func StreamChat(
	ctx context.Context,
	client *provider.HTTPClient,
	opts Options,
	req provider.Request,
	emit provider.EmitFunc,
) error {
	body, err := EncodeChatRequest(opts, req)
	if err != nil {
		return fmt.Errorf("encode chat request: %w", err)
	}

	endpoint := strings.TrimRight(opts.BaseURL, "/") + "/chat/completions"
	headers := cloneSSEHeaders(opts.Headers)
	providerName := opts.ProviderName
	if providerName == "" {
		providerName = "chat"
	}

	resp, err := client.DoStream(ctx, providerName, http.MethodPost, endpoint, headers, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	sseReader := NewSSEReader(resp.Body, client.IdleTimeout())
	defer func() { _ = sseReader.Close() }()

	return DecodeChatSSE(ctx, sseReader, providerName, origin, emit)
}

// EncodeChatRequest translates a neutral Request into a Chat Completions JSON request body.
// EncodeChatRequest 将中立 Request 编码为 Chat Completions JSON 请求体。
func EncodeChatRequest(opts Options, req provider.Request) ([]byte, error) {
	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	sanitized := provider.SanitizeHistory(req.Messages, origin, provider.Capabilities{
		Images: opts.SupportsImages,
	})

	var messages []chatMessage
	sys, dialogue := splitLeadingSystemAndDialogue(req.Instructions, sanitized)
	if sys != "" {
		messages = append(messages, chatMessage{Role: "system", Content: sys})
	}

	for _, msg := range dialogue {
		messages = append(messages, encodeChatMessage(msg, opts.SupportsImages)...)
	}

	payload := chatRequest{
		Model:         opts.NativeModel,
		Messages:      messages,
		Stream:        true,
		StreamOptions: &chatStreamOptions{IncludeUsage: true},
		MaxTokens:     opts.MaxOutput,
	}

	if len(req.Tools) > 0 {
		tools := make([]chatToolDecl, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, chatToolDecl{
				Type: "function",
				Function: chatFunctionSpec{
					Name:        t.Name,
					Description: t.Description,
					Parameters:  nonEmptySchema(t.Parameters),
				},
			})
		}
		payload.Tools = tools
		payload.ToolChoice = "auto"
	}

	if req.Effort == provider.EffortMax {
		payload.ReasoningEffort = string(provider.EffortXHigh)
	} else if req.Effort != provider.EffortDefault && req.Effort != provider.EffortOff {
		payload.ReasoningEffort = string(req.Effort)
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return finalizePayload(encoded, opts.ExtraArgs, req.Shape.ToolChoice, false)
}

// DecodeChatSSE reads Chat Completions SSE chunks and emits normalized ModelData via StreamEmitter.
// DecodeChatSSE 消费 Chat Completions SSE 块并通过 StreamEmitter 发射统一 ModelData。
func DecodeChatSSE(
	ctx context.Context,
	reader *SSEReader,
	providerName string,
	origin string,
	emit provider.EmitFunc,
) error {
	em := provider.NewStreamEmitter(ctx, origin, emit)
	if err := em.MarkStarted(); err != nil {
		return err
	}
	var responseID string
	var stopReason string
	terminal := false
	toolItems := make(map[int]string)

	for {
		frame, err := reader.Next(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if !terminal {
					return provider.NetworkError(providerName, em.Started(), io.ErrUnexpectedEOF)
				}
				if !em.Finished() {
					return em.Finish(provider.FinishInfo{
						ResponseID: responseID,
						StopReason: stopReason,
						Incomplete: provider.NormalizeIncompleteReason(stopReason, ""),
					})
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

		var chunk chatChunk
		if err := json.Unmarshal(frame.Data, &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return &provider.Error{
				Kind:        provider.ErrProvider,
				Retryable:   transientCode(strings.Trim(string(chunk.Error.Code), "\"")) || transientCode(chunk.Error.Type),
				Provider:    providerName,
				Message:     chunk.Error.Message,
				RequestSent: true,
			}
		}
		if chunk.ID != "" {
			responseID = chunk.ID
		}
		if chunk.Usage != nil {
			u := provider.Usage{
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil {
				u.CachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
			}
			if chunk.Usage.CompletionTokensDetails != nil {
				u.ReasoningTokens = chunk.Usage.CompletionTokensDetails.ReasoningTokens
			}
			em.SetUsage(u)
		}

		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				stopReason = choice.FinishReason
				terminal = true
			}
			reasonDelta := choice.Delta.ReasoningContent
			if reasonDelta == "" {
				reasonDelta = choice.Delta.Reasoning
			}
			if reasonDelta != "" {
				if err := em.PushReasoning("chat_rsn", reasonDelta); err != nil {
					return err
				}
			}
			if choice.Delta.Content != "" {
				if err := em.PushText("chat_msg", choice.Delta.Content); err != nil {
					return err
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				itemID, exists := toolItems[tc.Index]
				if !exists {
					itemID = fmt.Sprintf("chat_tc_%d", tc.Index)
					toolItems[tc.Index] = itemID
				}
				if _, err := em.BeginToolCall(itemID, tc.ID, tc.Function.Name); err != nil {
					return err
				}
				if tc.Function.Arguments != "" {
					if err := em.PushToolArgs(itemID, tc.Function.Arguments); err != nil {
						return err
					}
				}
			}
		}
	}
}

// encodeChatMessage translates one neutral Message into one or more Chat Completions message objects.
// encodeChatMessage 将单条中立消息转换为一条或多条 Chat Completions 消息对象。
func encodeChatMessage(msg provider.Message, supportsImages bool) []chatMessage {
	if msg.Role == provider.RoleTool {
		var out []chatMessage
		for _, p := range msg.Parts {
			if p.Kind == provider.PartToolResult && p.ToolResult != nil {
				out = append(out, chatMessage{
					Role:       "tool",
					ToolCallID: p.ToolResult.CallID,
					Content:    p.ToolResult.Output,
				})
			}
		}
		return out
	}

	var out []chatMessage
	var textParts []chatContentPart
	var plainText strings.Builder
	var reasoning strings.Builder
	var toolCalls []chatToolCall
	var pendingToolResults []chatMessage
	hasImage := false

	flushSegment := func() {
		if hasImage || plainText.Len() > 0 || len(toolCalls) > 0 || reasoning.Len() > 0 {
			cm := chatMessage{
				Role:             string(msg.Role),
				ReasoningContent: reasoning.String(),
				ToolCalls:        toolCalls,
			}
			if hasImage {
				cm.Content = textParts
			} else if plainText.Len() > 0 {
				cm.Content = plainText.String()
			}
			out = append(out, cm)
			textParts = nil
			plainText.Reset()
			reasoning.Reset()
			toolCalls = nil
			hasImage = false
		}
		if len(pendingToolResults) > 0 {
			out = append(out, pendingToolResults...)
			pendingToolResults = nil
		}
	}

	for _, p := range msg.Parts {
		switch p.Kind {
		case provider.PartText:
			if len(pendingToolResults) > 0 {
				flushSegment()
			}
			plainText.WriteString(p.Text)
			textParts = append(textParts, chatContentPart{Type: "text", Text: p.Text})
		case provider.PartImage:
			if dataURL := imagePartDataURL(p.Image); supportsImages && dataURL != "" {
				if len(pendingToolResults) > 0 {
					flushSegment()
				}
				hasImage = true
				textParts = append(textParts, chatContentPart{
					Type:     "image_url",
					ImageURL: &chatImageURL{URL: dataURL},
				})
			}
		case provider.PartReasoning:
			if p.Reasoning != nil && p.Reasoning.Text != "" {
				if len(pendingToolResults) > 0 {
					flushSegment()
				}
				reasoning.WriteString(p.Reasoning.Text)
			}
		case provider.PartToolCall:
			if p.ToolCall != nil {
				if len(pendingToolResults) > 0 {
					flushSegment()
				}
				toolCalls = append(toolCalls, chatToolCall{
					ID:   p.ToolCall.ID,
					Type: "function",
					Function: chatFunctionCall{
						Name:      p.ToolCall.Name,
						Arguments: p.ToolCall.Arguments,
					},
				})
			}
		case provider.PartToolResult:
			if p.ToolResult != nil {
				pendingToolResults = append(pendingToolResults, chatMessage{
					Role:       "tool",
					ToolCallID: p.ToolResult.CallID,
					Content:    p.ToolResult.Output,
				})
			}
		}
	}

	flushSegment()
	return out
}

//endregion -----------------------------------------------------------------
