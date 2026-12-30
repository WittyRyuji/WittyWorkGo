/*
    WITTYCODE APPLICATION

	Google Gemini native REST/SSE wire protocol encoder and stream decoder

    File    : core/provider/wire/gemini.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:04
	Note	: Pure stdlib net/http + SSE targeting v1beta/models/{model}:streamGenerateContent?alt=sse with ThoughtSignature replay.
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
	"net/url"
	"sort"
	"strings"

	"wittycode/core/provider"
)

// region Constants ---------------------------------------------------------

// Default Gemini Developer API and Vertex AI Express Mode base URLs and thinking token budgets.
// 原生 Gemini Developer API、Vertex AI Express Mode 默认地址与思考预算常量。
const (
	// DefaultGeminiBaseURL is the standard Google Gemini Developer API v1beta root.
	// DefaultGeminiBaseURL 是 Google Gemini Developer API（AIza 密钥）的标准 v1beta 根地址。
	DefaultGeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"
	// DefaultVertexExpressBaseURL is the global Vertex AI Express Mode root for AQ. API keys.
	// DefaultVertexExpressBaseURL 是面向 AQ. 密钥的 Vertex AI Express Mode 全局端点根地址。
	DefaultVertexExpressBaseURL = "https://aiplatform.googleapis.com/v1/publishers/google"
	// geminiSkipThoughtSignature is Google's documented fallback sentinel for unsigned cross-model tool calls on Gemini 3/4.
	// geminiSkipThoughtSignature 是 Gemini 3/4 接收无签名跨模型历史工具调用时的官方兜底签名占位值。
	geminiSkipThoughtSignature = "skip_thought_signature_validator"

	geminiBudgetMinimal = 1024
	geminiBudgetLow     = 4096
	geminiBudgetMedium  = 8192
	geminiBudgetHigh    = 24576
	geminiBudgetXHigh   = 32768
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// geminiRequest models the JSON body accepted by :streamGenerateContent?alt=sse.
// geminiRequest 对应 Gemini 原生 :streamGenerateContent 接口的顶层 JSON 请求体。
type geminiRequest struct {
	SystemInstruction *geminiContent   `json:"systemInstruction,omitempty"`
	Contents          []geminiContent  `json:"contents"`
	Tools             []geminiToolSet  `json:"tools,omitempty"`
	GenerationConfig  *geminiGenConfig `json:"generationConfig,omitempty"`
}

// geminiContent represents one role ("user" or "model") turn containing typed parts.
// geminiContent 表示 Gemini 对话中的一条 user 或 model 角色消息及其内容块列表。
type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

// geminiPart encodes a text, thought, inlineData, functionCall, or functionResponse part.
// geminiPart 编码 Gemini 消息中的文本、思考块、多模态内联数据、函数调用或函数结果块。
type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	ThoughtSignature string                  `json:"thoughtSignature,omitempty"`
	InlineData       *geminiInlineData       `json:"inlineData,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

// geminiInlineData encodes base64-encoded multimodal bytes (e.g. PNG/JPEG/PDF).
// geminiInlineData 编码 base64 格式的多模态内联附件（如图片或 PDF）。
type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

// geminiFunctionCall represents a model-invoked tool call in Gemini wire format.
// geminiFunctionCall 表示 Gemini 线协议中的模型工具调用对象。
type geminiFunctionCall struct {
	ID   string         `json:"id,omitempty"`
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

// geminiFunctionResponse pairs a tool output back to a preceding Gemini functionCall.
// geminiFunctionResponse 将本地工具执行输出按名称与 ID 回传给 Gemini。
type geminiFunctionResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

// geminiToolSet wraps Gemini functionDeclarations under one tools array item.
// geminiToolSet 包装 Gemini 工具数组中的 functionDeclarations 声明集合。
type geminiToolSet struct {
	FunctionDeclarations []geminiFuncDecl `json:"functionDeclarations"`
}

// geminiFuncDecl declares one callable tool for Gemini native function calling.
// geminiFuncDecl 声明暴露给 Gemini 原生函数调用的单个工具定义。
type geminiFuncDecl struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// geminiGenConfig controls output token limits and native Gemini thinkingConfig.
// geminiGenConfig 控制 Gemini 最大输出 Token 数与原生 thinkingConfig 参数。
type geminiGenConfig struct {
	MaxOutputTokens int                   `json:"maxOutputTokens,omitempty"`
	ThinkingConfig  *geminiThinkingConfig `json:"thinkingConfig,omitempty"`
}

// geminiThinkingConfig toggles streamed thought summaries and thinking budget or level.
// geminiThinkingConfig 配置是否返回思考摘要，以及思考预算（Gemini 2.5）或思考档位（Gemini 3/4）。
type geminiThinkingConfig struct {
	IncludeThoughts bool   `json:"includeThoughts"`
	ThinkingBudget  *int   `json:"thinkingBudget,omitempty"`
	ThinkingLevel   string `json:"thinkingLevel,omitempty"`
}

// geminiStreamChunk models one SSE GenerateContentResponse JSON chunk from Gemini.
// geminiStreamChunk 解码 Gemini 流式 SSE 返回的单帧 GenerateContentResponse。
type geminiStreamChunk struct {
	ResponseID     string `json:"responseId"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Candidates []struct {
		FinishReason string `json:"finishReason"`
		Content      *struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount        int `json:"promptTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
		CandidatesTokenCount    int `json:"candidatesTokenCount"`
		ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// StreamGemini encodes req for the native Gemini Developer API, streams :streamGenerateContent?alt=sse,
// and emits normalized provider.ModelData with ThoughtSignature preservation.
// StreamGemini 编码并流式调用原生 Gemini SSE 接口，完整保留 ThoughtSignature 并统一输出 ModelData。
func StreamGemini(
	ctx context.Context,
	client *provider.HTTPClient,
	opts Options,
	req provider.Request,
	emit provider.EmitFunc,
) error {
	body, err := EncodeGeminiRequest(opts, req)
	if err != nil {
		return fmt.Errorf("encode gemini request: %w", err)
	}

	endpoint := buildGeminiStreamURL(opts.BaseURL, opts.NativeModel)
	headers := cloneSSEHeaders(opts.Headers)
	providerName := opts.ProviderName
	if providerName == "" {
		providerName = "gemini"
	}

	resp, err := client.DoStream(ctx, providerName, http.MethodPost, endpoint, headers, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	if origin == "" {
		origin = provider.NormalizeOrigin(DefaultGeminiBaseURL)
	}
	sseReader := NewSSEReader(resp.Body, client.IdleTimeout())
	defer func() { _ = sseReader.Close() }()

	return DecodeGeminiSSE(ctx, sseReader, providerName, origin, emit)
}

// EncodeGeminiRequest translates a neutral Request into native Gemini generateContent JSON.
// EncodeGeminiRequest 将中立 Request 翻译为原生 Gemini generateContent 请求体。
func EncodeGeminiRequest(opts Options, req provider.Request) ([]byte, error) {
	origin := resolveOrigin(opts.Origin, opts.BaseURL)
	if origin == "" {
		origin = provider.NormalizeOrigin(DefaultGeminiBaseURL)
	}
	sanitized := provider.SanitizeHistory(req.Messages, origin, provider.Capabilities{
		Images: opts.SupportsImages,
	})

	sys, dialogue := splitLeadingSystemAndDialogue(req.Instructions, sanitized)
	payload := geminiRequest{
		Contents: encodeGeminiContents(dialogue, origin, opts.NativeModel, opts.SupportsImages),
	}

	if sys != "" {
		payload.SystemInstruction = &geminiContent{
			Parts: []geminiPart{{Text: sys}},
		}
	}

	if len(req.Tools) > 0 {
		decls := make([]geminiFuncDecl, 0, len(req.Tools))
		for _, t := range req.Tools {
			decls = append(decls, geminiFuncDecl{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  sanitizeGeminiSchema(t.Parameters),
			})
		}
		payload.Tools = []geminiToolSet{{FunctionDeclarations: decls}}
	}

	genCfg := &geminiGenConfig{MaxOutputTokens: opts.MaxOutput}
	if tc := mapGeminiThinking(opts.NativeModel, opts.ThinkingBudget, req.Effort); tc != nil {
		genCfg.ThinkingConfig = tc
	}
	if genCfg.MaxOutputTokens > 0 || genCfg.ThinkingConfig != nil {
		payload.GenerationConfig = genCfg
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return finalizePayload(encoded, opts.ExtraArgs, req.Shape.ToolChoice, true)
}

// DecodeGeminiSSE consumes a native Gemini alt=sse stream and emits unified ModelData.
// DecodeGeminiSSE 消费原生 Gemini alt=sse 事件流，提取思考签名、工具调用与用量并统一发射 ModelData。
func DecodeGeminiSSE(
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
	var incompleteReason string
	var pendingReasonSig string
	terminal := false
	reasonOpen := false
	reasonSeq := 0
	activeReasonID := ""

	for {
		frame, err := reader.Next(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if reasonOpen {
					if sealErr := sealGeminiReason(em, activeReasonID, origin, pendingReasonSig); sealErr != nil {
						return sealErr
					}
				}
				if !terminal {
					return provider.NetworkError(providerName, em.Started(), io.ErrUnexpectedEOF)
				}
				if !em.Finished() {
					return em.Finish(provider.FinishInfo{
						ResponseID: responseID,
						StopReason: stopReason,
						Incomplete: incompleteReason,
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

		var chunk geminiStreamChunk
		if err := json.Unmarshal(frame.Data, &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return &provider.Error{
				Kind:        provider.ErrProvider,
				Provider:    providerName,
				StatusCode:  chunk.Error.Code,
				Retryable:   chunk.Error.Code == 429 || chunk.Error.Code >= 500,
				Message:     chunk.Error.Message,
				RequestSent: true,
			}
		}
		if chunk.ResponseID != "" {
			responseID = chunk.ResponseID
		}
		if chunk.UsageMetadata != nil {
			em.SetUsage(parseGeminiUsage(
				chunk.UsageMetadata.PromptTokenCount,
				chunk.UsageMetadata.CachedContentTokenCount,
				chunk.UsageMetadata.CandidatesTokenCount,
				chunk.UsageMetadata.ThoughtsTokenCount,
			))
		}

		if chunk.PromptFeedback != nil && strings.TrimSpace(chunk.PromptFeedback.BlockReason) != "" {
			stopReason = strings.TrimSpace(chunk.PromptFeedback.BlockReason)
			incompleteReason = provider.NormalizeIncompleteReason(stopReason, "content_filter")
			terminal = true
		}

		for _, cand := range chunk.Candidates {
			if cand.FinishReason != "" {
				stopReason = cand.FinishReason
				incompleteReason = provider.NormalizeIncompleteReason(cand.FinishReason, "")
				terminal = true
			}
			if cand.Content == nil {
				continue
			}
			for _, part := range cand.Content.Parts {
				if part.Thought {
					if !reasonOpen {
						activeReasonID = fmt.Sprintf("gem_rsn_%d", reasonSeq)
						reasonSeq++
						reasonOpen = true
					}
					if part.ThoughtSignature != "" {
						pendingReasonSig = part.ThoughtSignature
					}
					if part.Text != "" {
						if err := em.PushReasoning(activeReasonID, part.Text); err != nil {
							return err
						}
					}
					continue
				}

				if reasonOpen {
					if part.ThoughtSignature != "" && pendingReasonSig == "" {
						pendingReasonSig = part.ThoughtSignature
					}
					if err := sealGeminiReason(em, activeReasonID, origin, pendingReasonSig); err != nil {
						return err
					}
					reasonOpen = false
					activeReasonID = ""
					pendingReasonSig = ""
				} else if part.ThoughtSignature != "" && part.FunctionCall == nil {
					// Capture thoughtSignature attached to non-thought text blocks with a unique block ID.
					sigID := fmt.Sprintf("gem_rsn_%d", reasonSeq)
					reasonSeq++
					if err := sealGeminiReason(em, sigID, origin, part.ThoughtSignature); err != nil {
						return err
					}
				}

				if part.Text != "" {
					if err := em.PushText("gem_msg", part.Text); err != nil {
						return err
					}
				}

				if part.FunctionCall != nil {
					argsBytes, err := json.Marshal(part.FunctionCall.Args)
					if err != nil || string(argsBytes) == "null" {
						argsBytes = []byte("{}")
					}
					if err := em.CompleteToolCall("", part.FunctionCall.ID, part.FunctionCall.Name, string(argsBytes), part.ThoughtSignature); err != nil {
						return err
					}
				}
			}
		}
	}
}

// NormalizeGeminiBaseURL canonicalizes Gemini Developer API and Vertex AI Express Mode base URLs.
// NormalizeGeminiBaseURL 规整 Gemini Developer API 与 Vertex AI Express Mode 基础地址（自动补全 /publishers/google）。
func NormalizeGeminiBaseURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return DefaultGeminiBaseURL
	}
	lower := strings.ToLower(base)
	if strings.Contains(lower, "aiplatform.googleapis.com") &&
		!strings.Contains(lower, "/publishers/") &&
		!strings.Contains(lower, "/projects/") {
		switch {
		case strings.HasSuffix(lower, "/v1") || strings.HasSuffix(lower, "/v1beta1"):
			return base + "/publishers/google"
		default:
			return base + "/v1/publishers/google"
		}
	}
	return base
}

// buildGeminiStreamURL resolves the full :streamGenerateContent?alt=sse endpoint URL for nativeModel.
// buildGeminiStreamURL 拼装原生 Gemini / Vertex AI Express :streamGenerateContent?alt=sse 的完整请求地址。
func buildGeminiStreamURL(baseURL, nativeModel string) string {
	base := NormalizeGeminiBaseURL(baseURL)
	model := strings.TrimPrefix(strings.TrimSpace(nativeModel), "models/")
	return fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", base, url.PathEscape(model))
}

// encodeGeminiContents converts sanitized messages into Gemini user/model contents preserving ThoughtSignatures.
// It backfills missing FunctionResponse names from prior calls and omits FunctionCall/Response id for v1/v1beta compatibility.
// encodeGeminiContents 将对话历史转换为 Gemini contents 数组，回放同源 ThoughtSignature、补全缺失的工具名并保持 v1/v1beta 兼容。
func encodeGeminiContents(messages []provider.Message, origin, nativeModel string, supportsImages bool) []geminiContent {
	out := make([]geminiContent, 0, len(messages))
	callNames := make(map[string]string)
	needsThoughtSig := usesGeminiThinkingLevel(nativeModel)

	appendPart := func(role string, part geminiPart) {
		if len(out) > 0 && out[len(out)-1].Role == role {
			out[len(out)-1].Parts = append(out[len(out)-1].Parts, part)
			return
		}
		out = append(out, geminiContent{Role: role, Parts: []geminiPart{part}})
	}

	for _, msg := range messages {
		if msg.Role == provider.RoleSystem || msg.Role == provider.RoleDeveloper {
			continue
		}
		role := "user"
		if msg.Role == provider.RoleAssistant {
			role = "model"
		}

		for _, p := range msg.Parts {
			switch p.Kind {
			case provider.PartText:
				if p.Text != "" {
					appendPart(role, geminiPart{Text: p.Text})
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
					if strings.TrimSpace(mime) == "" {
						mime = "image/png"
					}
					appendPart("user", geminiPart{
						InlineData: &geminiInlineData{
							MimeType: mime,
							Data:     base64.StdEncoding.EncodeToString(raw),
						},
					})
				}
			case provider.PartReasoning:
				if p.Reasoning == nil || p.Reasoning.Opaque == nil || !strings.EqualFold(p.Reasoning.Opaque.Origin, origin) {
					continue
				}
				if p.Reasoning.Opaque.Signature != "" {
					appendPart("model", geminiPart{
						Thought:          true,
						Text:             p.Reasoning.Text,
						ThoughtSignature: p.Reasoning.Opaque.Signature,
					})
				}
			case provider.PartToolCall:
				if p.ToolCall == nil {
					continue
				}
				if p.ToolCall.ID != "" && p.ToolCall.Name != "" {
					callNames[p.ToolCall.ID] = p.ToolCall.Name
				}
				sig := ""
				if strings.EqualFold(p.ToolCall.Origin, origin) {
					sig = p.ToolCall.Signature
				}
				if sig == "" && needsThoughtSig {
					sig = geminiSkipThoughtSignature
				}
				appendPart("model", geminiPart{
					ThoughtSignature: sig,
					FunctionCall: &geminiFunctionCall{
						Name: p.ToolCall.Name,
						Args: parseJSONObjectOrEmpty(p.ToolCall.Arguments),
					},
				})
			case provider.PartToolResult:
				if p.ToolResult == nil {
					continue
				}
				name := strings.TrimSpace(p.ToolResult.Name)
				if name == "" && p.ToolResult.CallID != "" {
					name = callNames[p.ToolResult.CallID]
				}
				if name == "" {
					name = "tool"
				}
				respObj := map[string]any{"output": p.ToolResult.Output}
				if p.ToolResult.IsError {
					respObj = map[string]any{"error": p.ToolResult.Output}
				}
				appendPart("user", geminiPart{
					FunctionResponse: &geminiFunctionResponse{
						Name:     name,
						Response: respObj,
					},
				})
			}
		}
	}
	return out
}

// sanitizeGeminiSchema recursively translates standard JSON Schema into Gemini's strict OpenAPI-subset protobuf Schema.
// Strips unsupported fields (such as additionalProperties), converts non-string enums to typed bounds + description notes,
// collapses nullable unions, and drops empty object properties or unknown formats.
// sanitizeGeminiSchema 递归将标准 JSON Schema 规整为 Gemini 严格支持的 OpenAPI 子集 Schema（移除 additionalProperties、处理非字符串 enum 等）。
func sanitizeGeminiSchema(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(`{"type":"object"}`)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return json.RawMessage(`{"type":"object"}`)
	}
	cleaned := cleanGeminiSchemaNode(root)
	if cleaned == nil {
		return json.RawMessage(`{"type":"object"}`)
	}
	if _, hasType := cleaned["type"]; !hasType {
		if _, hasAnyOf := cleaned["anyOf"]; !hasAnyOf {
			cleaned["type"] = "object"
		}
	}
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return json.RawMessage(`{"type":"object"}`)
	}
	return encoded
}

// cleanGeminiSchemaNode sanitizes one JSON Schema object node for Gemini's Schema protobuf.
// cleanGeminiSchemaNode 清洗单个 JSON Schema 节点以符合 Gemini Schema protobuf 字段约束。
func cleanGeminiSchemaNode(node map[string]any) map[string]any {
	if node == nil {
		return nil
	}

	// Merge allOf sub-schemas when present into a single flattened schema object.
	if rawAll, ok := node["allOf"].([]any); ok && len(rawAll) > 0 {
		merged := make(map[string]any, len(node))
		for k, v := range node {
			if k != "allOf" {
				merged[k] = v
			}
		}
		mergedProps, _ := merged["properties"].(map[string]any)
		var mergedReq []any
		if r, ok := merged["required"].([]any); ok {
			mergedReq = append(mergedReq, r...)
		}
		for _, sub := range rawAll {
			subMap, ok := sub.(map[string]any)
			if !ok {
				continue
			}
			for k, v := range subMap {
				switch k {
				case "properties":
					if sp, ok := v.(map[string]any); ok {
						if mergedProps == nil {
							mergedProps = make(map[string]any, len(sp))
						}
						for pk, pv := range sp {
							mergedProps[pk] = pv
						}
					}
				case "required":
					if sr, ok := v.([]any); ok {
						mergedReq = append(mergedReq, sr...)
					}
				default:
					if _, exists := merged[k]; !exists {
						merged[k] = v
					}
				}
			}
		}
		if mergedProps != nil {
			merged["properties"] = mergedProps
		}
		if len(mergedReq) > 0 {
			merged["required"] = mergedReq
		}
		node = merged
	}

	// Collapse nullable anyOf / oneOf unions (e.g. [{"type":"string"},{"type":"null"}]) cleanly.
	for _, unionKey := range []string{"anyOf", "oneOf"} {
		if list, ok := node[unionKey].([]any); ok && len(list) > 0 {
			var nonNull []map[string]any
			hasNull := false
			for _, item := range list {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if t, _ := m["type"].(string); strings.EqualFold(t, "null") {
					hasNull = true
					continue
				}
				nonNull = append(nonNull, m)
			}
			if len(nonNull) == 1 && hasNull {
				// Merge sibling constraints (description, enum, properties, items, bounds) from outer node before cleaning.
				combined := make(map[string]any, len(nonNull[0])+len(node))
				for k, v := range node {
					if k == unionKey {
						continue
					}
					combined[k] = v
				}
				for k, v := range nonNull[0] {
					combined[k] = v
				}
				collapsed := cleanGeminiSchemaNode(combined)
				if collapsed != nil {
					collapsed["nullable"] = true
					return collapsed
				}
			}
		}
	}

	out := make(map[string]any)
	var descParts []string
	if desc, ok := node["description"].(string); ok && strings.TrimSpace(desc) != "" {
		descParts = append(descParts, strings.TrimSpace(desc))
	}

	// Normalize "type" (handling both plain string and JSON Schema ["string", "null"] arrays).
	nodeType := ""
	switch tv := node["type"].(type) {
	case string:
		nodeType = strings.ToLower(strings.TrimSpace(tv))
	case []any:
		for _, elem := range tv {
			s, ok := elem.(string)
			if !ok {
				continue
			}
			lower := strings.ToLower(strings.TrimSpace(s))
			if lower == "null" {
				out["nullable"] = true
			} else if nodeType == "" {
				nodeType = lower
			}
		}
	}
	if nb, ok := node["nullable"].(bool); ok && nb {
		out["nullable"] = true
	}

	// Handle "const" by turning string constants into 1-element string enums or typed description notes.
	if constVal, hasConst := node["const"]; hasConst && constVal != nil {
		if s, ok := constVal.(string); ok {
			nodeType = "string"
			out["enum"] = []string{s}
		} else {
			if nodeType == "" {
				nodeType = inferJSONScalarType(constVal)
			}
			descParts = append(descParts, fmt.Sprintf("allowed value: %v", constVal))
		}
	}

	// Handle "enum": Gemini protobuf Schema.enum strictly requires repeated string (TYPE_STRING).
	if rawEnum, ok := node["enum"].([]any); ok && len(rawEnum) > 0 {
		allStrings := true
		strValues := make([]string, 0, len(rawEnum))
		formatted := make([]string, 0, len(rawEnum))
		allNumbers := true
		hasBool := false
		var minNum, maxNum float64
		numCount := 0

		for _, ev := range rawEnum {
			switch v := ev.(type) {
			case string:
				strValues = append(strValues, v)
				formatted = append(formatted, v)
				allNumbers = false
			case float64:
				allStrings = false
				if v == float64(int64(v)) {
					formatted = append(formatted, fmt.Sprintf("%d", int64(v)))
				} else {
					formatted = append(formatted, fmt.Sprintf("%g", v))
				}
				if numCount == 0 || v < minNum {
					minNum = v
				}
				if numCount == 0 || v > maxNum {
					maxNum = v
				}
				numCount++
			case bool:
				allStrings = false
				allNumbers = false
				hasBool = true
				formatted = append(formatted, fmt.Sprintf("%t", v))
			default:
				allStrings = false
				allNumbers = false
				formatted = append(formatted, fmt.Sprintf("%v", v))
			}
		}

		if allStrings {
			if nodeType == "" || nodeType == "string" {
				nodeType = "string"
				out["enum"] = strValues
			} else {
				descParts = append(descParts, "allowed values: "+strings.Join(formatted, ", "))
			}
		} else {
			// Non-string enum (e.g. integer [-1, 0, 1] or mixed [0, 1, false, true]): omit "enum" so Gemini accepts it.
			descParts = append(descParts, "allowed values: "+strings.Join(formatted, ", "))
			if nodeType == "" {
				switch {
				case allNumbers:
					nodeType = "integer"
				case hasBool:
					nodeType = "boolean"
				default:
					nodeType = "string"
				}
			}
			if allNumbers && numCount > 0 {
				if _, exists := node["minimum"]; !exists {
					out["minimum"] = minNum
				}
				if _, exists := node["maximum"]; !exists {
					out["maximum"] = maxNum
				}
			}
		}
	}

	// Copy allowed scalar constraint fields.
	for _, key := range []string{"minimum", "maximum", "minLength", "maxLength", "minItems", "maxItems", "pattern"} {
		if v, exists := node[key]; exists && v != nil {
			out[key] = v
		}
	}
	if f, ok := node["format"].(string); ok && isGeminiAllowedFormat(f) {
		out["format"] = f
	}

	// Recursively sanitize "properties" and filter "required" to existing property keys.
	var validProps map[string]any
	if rawProps, ok := node["properties"].(map[string]any); ok && len(rawProps) > 0 {
		validProps = make(map[string]any, len(rawProps))
		keys := make([]string, 0, len(rawProps))
		for k := range rawProps {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if subMap, ok := rawProps[k].(map[string]any); ok {
				if cleaned := cleanGeminiSchemaNode(subMap); cleaned != nil {
					validProps[k] = cleaned
				}
			}
		}
		if len(validProps) > 0 {
			out["properties"] = validProps
			if nodeType == "" {
				nodeType = "object"
			}
		}
	}

	if rawReq, ok := node["required"].([]any); ok && len(rawReq) > 0 && len(validProps) > 0 {
		req := make([]string, 0, len(rawReq))
		seenReq := make(map[string]struct{}, len(rawReq))
		for _, item := range rawReq {
			s, ok := item.(string)
			if !ok || s == "" {
				continue
			}
			if _, exists := validProps[s]; !exists {
				continue
			}
			if _, dup := seenReq[s]; dup {
				continue
			}
			seenReq[s] = struct{}{}
			req = append(req, s)
		}
		if len(req) > 0 {
			out["required"] = req
		}
	}

	// Recursively sanitize "items" for arrays (Gemini requires items on array schemas).
	if rawItems, ok := node["items"].(map[string]any); ok {
		if cleaned := cleanGeminiSchemaNode(rawItems); cleaned != nil {
			out["items"] = cleaned
		}
		if nodeType == "" {
			nodeType = "array"
		}
	} else if nodeType == "array" {
		out["items"] = map[string]any{"type": "string"}
	}

	// Preserve multi-branch anyOf/oneOf as Gemini "anyOf" when not collapsed above.
	for _, unionKey := range []string{"anyOf", "oneOf"} {
		if list, ok := node[unionKey].([]any); ok && len(list) > 0 {
			var cleanedBranches []any
			for _, item := range list {
				if m, ok := item.(map[string]any); ok {
					if t, _ := m["type"].(string); strings.EqualFold(t, "null") {
						out["nullable"] = true
						continue
					}
					if c := cleanGeminiSchemaNode(m); c != nil {
						cleanedBranches = append(cleanedBranches, c)
					}
				}
			}
			if len(cleanedBranches) > 0 {
				out["anyOf"] = cleanedBranches
			}
			break
		}
	}

	if len(descParts) > 0 {
		out["description"] = strings.Join(descParts, "; ")
	}
	if nodeType != "" && nodeType != "null" {
		out["type"] = nodeType
	} else if _, hasAnyOf := out["anyOf"]; !hasAnyOf {
		out["type"] = "string"
	}
	return out
}

// isGeminiAllowedFormat reports whether fmtName is supported by Gemini's protobuf Schema.format field.
// isGeminiAllowedFormat 判断字符串格式名是否在 Gemini Schema.format 允许的白名单内。
func isGeminiAllowedFormat(fmtName string) bool {
	switch strings.ToLower(strings.TrimSpace(fmtName)) {
	case "float", "double", "int32", "int64", "enum", "date-time":
		return true
	default:
		return false
	}
}

// inferJSONScalarType maps a Go decoded JSON scalar to its JSON Schema primitive type name.
// inferJSONScalarType 将已解码的 Go JSON 标量值推断为对应的 JSON Schema 基础类型名。
func inferJSONScalarType(v any) string {
	switch n := v.(type) {
	case bool:
		return "boolean"
	case float64:
		if n == float64(int64(n)) {
			return "integer"
		}
		return "number"
	default:
		return "string"
	}
}

// mapGeminiThinking maps explicit ThinkingBudget or unified Effort onto Gemini's thinkingConfig.
// Gemini 3/4 models emit thinkingLevel clamped to each model's real supported tiers; Gemini 2.5 uses thinkingBudget.
// mapGeminiThinking 将显式预算或统一思考档位映射为 Gemini thinkingConfig：Gemini 3/4 使用真实档位 thinkingLevel，Gemini 2.5 使用 thinkingBudget。
func mapGeminiThinking(nativeModel string, explicit int, effort provider.Effort) *geminiThinkingConfig {
	if explicit > 0 {
		budget := explicit
		return &geminiThinkingConfig{IncludeThoughts: true, ThinkingBudget: &budget}
	}
	if effort == provider.EffortDefault {
		return nil
	}

	// Clamp to the model's genuine supported Gemini efforts (e.g., gemini-4-carbon maxes at high, never max/xhigh).
	clamped := clampGeminiEffort(nativeModel, effort)
	if clamped == provider.EffortDefault {
		return nil
	}

	if usesGeminiThinkingLevel(nativeModel) {
		if clamped == provider.EffortOff {
			zero := 0
			return &geminiThinkingConfig{IncludeThoughts: false, ThinkingBudget: &zero}
		}
		return &geminiThinkingConfig{
			IncludeThoughts: true,
			ThinkingLevel:   strings.ToUpper(string(clamped)),
		}
	}

	if clamped == provider.EffortOff {
		zero := 0
		return &geminiThinkingConfig{IncludeThoughts: false, ThinkingBudget: &zero}
	}
	budget := 0
	switch clamped {
	case provider.EffortMinimal:
		budget = geminiBudgetMinimal
	case provider.EffortLow:
		budget = geminiBudgetLow
	case provider.EffortMedium:
		budget = geminiBudgetMedium
	case provider.EffortHigh:
		budget = geminiBudgetHigh
	case provider.EffortXHigh:
		budget = geminiBudgetXHigh
	}
	if budget <= 0 {
		return nil
	}
	return &geminiThinkingConfig{IncludeThoughts: true, ThinkingBudget: &budget}
}

// usesGeminiThinkingLevel reports whether nativeModel belongs to Gemini 3+, Gemini 4+, or Gemma 4 using thinkingLevel.
// usesGeminiThinkingLevel 判断模型是否属于使用 thinkingLevel 枚举参数的 Gemini 3/4 或 Gemma 4 系列。
func usesGeminiThinkingLevel(nativeModel string) bool {
	lower := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(nativeModel), "models/"))
	return strings.HasPrefix(lower, "gemini-3") ||
		strings.HasPrefix(lower, "gemini-4") ||
		strings.HasPrefix(lower, "gemma-4")
}

// clampGeminiEffort restricts effort to the model's documented Gemini thinking levels (never emitting unsupported max/xhigh).
// clampGeminiEffort 将思考档位约束到该 Gemini 模型实际支持的档位集合（绝不发送不支持的 max 或超限的 xhigh）。
func clampGeminiEffort(nativeModel string, effort provider.Effort) provider.Effort {
	if spec, ok := provider.LookupBuiltinSpec(nativeModel); ok && len(spec.Efforts) > 0 {
		return provider.ClampEffort(effort, provider.ParseEfforts(spec.Efforts))
	}
	// Default safe Gemini range for unlisted Gemini models: off/minimal/low/medium/high (no xhigh/max).
	return provider.ClampEffort(effort, []provider.Effort{
		provider.EffortOff,
		provider.EffortMinimal,
		provider.EffortLow,
		provider.EffortMedium,
		provider.EffortHigh,
	})
}

// parseGeminiUsage translates Gemini usageMetadata fields into unified provider.Usage.
// parseGeminiUsage 将 Gemini 原生 usageMetadata 字段折算为统一 provider.Usage。
func parseGeminiUsage(promptTokens, cachedTokens, candidateTokens, thoughtTokens int) provider.Usage {
	return provider.Usage{
		InputTokens:     promptTokens,
		CachedTokens:    cachedTokens,
		OutputTokens:    candidateTokens + thoughtTokens,
		ReasoningTokens: thoughtTokens,
	}
}

// sealGeminiReason seals the open Gemini reasoning block with its captured ThoughtSignature if present.
// sealGeminiReason 关闭活跃的 Gemini 思考块并挂载捕获到的 ThoughtSignature（按独立块 ID 封存，防止多段签名被吞）。
func sealGeminiReason(em *provider.StreamEmitter, blockID, origin, signature string) error {
	var opaque *provider.ReasoningOpaque
	if signature != "" {
		opaque = &provider.ReasoningOpaque{Origin: origin, Signature: signature}
	}
	return em.SealReasoning(blockID, opaque)
}

//endregion -----------------------------------------------------------------
