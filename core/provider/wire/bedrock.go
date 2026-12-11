/*
    WITTYCODE APPLICATION

	AWS Bedrock Converse Stream codec with pure-Go SigV4 signing and binary EventStream decoding

    File    : core/provider/wire/bedrock.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 15:01
	Note	: Zero AWS SDK dependency; verifies prelude and message CRC32 checksums on every binary frame.
*/

package wire

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"wittycode/core/provider"
)

// region Constants & Errors ------------------------------------------------

// AWS SigV4 algorithm and binary EventStream framing constants.
// AWS SigV4 签名算法名与二进制 EventStream 帧校验常量。
const (
	awsSigV4Algorithm     = "AWS4-HMAC-SHA256"
	awsBedrockService     = "bedrock"
	bedrockNoOutput       = "(no output)"
	maxEventStreamFrame   = 32 * 1024 * 1024
	eventStreamPreludeLen = 12
	eventStreamMinLen     = 16
)

// ErrCorruptEventStream indicates an AWS binary EventStream frame failed length or CRC32 checks.
// ErrCorruptEventStream 表示 AWS 二进制 EventStream 帧长度越界或 CRC32 校验失败。
var ErrCorruptEventStream = errors.New("corrupt aws eventstream frame")

// bedrockExceptionStatus maps AWS Bedrock EventStream exception types onto HTTP status codes.
// bedrockExceptionStatus 将 AWS Bedrock 二进制流异常类型映射为对应 HTTP 状态码。
var bedrockExceptionStatus = map[string]int{
	"throttlingException":         429,
	"validationException":         400,
	"modelTimeoutException":       408,
	"modelNotReadyException":      429,
	"serviceUnavailableException": 503,
	"internalServerException":     500,
	"modelStreamErrorException":   500,
	"accessDeniedException":       403,
	"resourceNotFoundException":   404,
}

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// EventStreamFrame holds one verified AWS binary EventStream frame's headers and JSON payload.
// EventStreamFrame 保存一帧已通过 CRC32 校验的 AWS 二进制 EventStream 头部与载荷。
type EventStreamFrame struct {
	MessageType   string
	EventType     string
	ExceptionType string
	Payload       []byte
}

// bedrockRequest models the Converse Stream JSON payload.
// bedrockRequest 对应 Bedrock Converse Stream 接口的请求体结构。
type bedrockRequest struct {
	System          []any                `json:"system,omitempty"`
	Messages        []bedrockMessage     `json:"messages"`
	ToolConfig      *bedrockToolConfig   `json:"toolConfig,omitempty"`
	InferenceConfig *bedrockInferenceCfg `json:"inferenceConfig,omitempty"`
}

// bedrockMessage encodes one alternating user/assistant turn for Bedrock Converse.
// bedrockMessage 编码 Bedrock Converse 的严格交替会话消息。
type bedrockMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

// bedrockToolConfig holds tool declarations for Bedrock Converse.
// bedrockToolConfig 承载 Bedrock Converse 的工具清单配置。
type bedrockToolConfig struct {
	Tools []any `json:"tools"`
}

// bedrockInferenceCfg specifies optional inference parameters such as maxTokens.
// bedrockInferenceCfg 指定 Bedrock 推理层的最大输出 Token 等参数。
type bedrockInferenceCfg struct {
	MaxTokens int `json:"maxTokens,omitempty"`
}

// bedrockBlockStartEvent decodes contentBlockStart payloads.
// bedrockBlockStartEvent 解码 Bedrock 流中的 contentBlockStart 事件。
type bedrockBlockStartEvent struct {
	ContentBlockIndex int `json:"contentBlockIndex"`
	Start             *struct {
		ToolUse *struct {
			ToolUseID string `json:"toolUseId"`
			Name      string `json:"name"`
		} `json:"toolUse"`
	} `json:"start"`
}

// bedrockBlockDeltaEvent decodes contentBlockDelta payloads (text, reasoning, toolUse).
// bedrockBlockDeltaEvent 解码 Bedrock 流中的 contentBlockDelta 增量事件。
type bedrockBlockDeltaEvent struct {
	ContentBlockIndex int `json:"contentBlockIndex"`
	Delta             *struct {
		Text             string `json:"text"`
		ReasoningContent *struct {
			Text            string `json:"text"`
			Signature       string `json:"signature"`
			RedactedContent string `json:"redactedContent"`
		} `json:"reasoningContent"`
		ToolUse *struct {
			Input string `json:"input"`
		} `json:"toolUse"`
	} `json:"delta"`
}

// bedrockBlockStopEvent decodes contentBlockStop payloads.
// bedrockBlockStopEvent 解码 Bedrock 流中的 contentBlockStop 事件。
type bedrockBlockStopEvent struct {
	ContentBlockIndex int `json:"contentBlockIndex"`
}

// bedrockMessageStopEvent decodes messageStop payloads.
// bedrockMessageStopEvent 解码 Bedrock 流中的 messageStop 终态事件。
type bedrockMessageStopEvent struct {
	StopReason string `json:"stopReason"`
}

// bedrockMetadataEvent decodes metadata payloads carrying token usage counters.
// bedrockMetadataEvent 解码携带 Token 用量统计的 Bedrock metadata 事件。
type bedrockMetadataEvent struct {
	Usage *struct {
		InputTokens           int `json:"inputTokens"`
		OutputTokens          int `json:"outputTokens"`
		CacheReadInputTokens  int `json:"cacheReadInputTokens"`
		CacheWriteInputTokens int `json:"cacheWriteInputTokens"`
	} `json:"usage"`
}

// bedrockBlockState tracks per-index content block types during a Converse stream.
// bedrockBlockState 在 Converse 流式解析期间按索引追踪活跃块的状态。
type bedrockBlockState struct {
	kind      string
	itemID    string
	signature strings.Builder
	redacted  string
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// StreamBedrock signs and sends a Converse Stream request to AWS Bedrock and emits unified ModelData.
// StreamBedrock 执行 SigV4 签名（或 Bearer Token 鉴权），流式请求 AWS Bedrock 并解码二进制帧为 ModelData。
func StreamBedrock(
	ctx context.Context,
	client *provider.HTTPClient,
	opts BedrockOptions,
	req provider.Request,
	emit provider.EmitFunc,
) error {
	body, err := EncodeBedrockRequest(opts, req)
	if err != nil {
		return fmt.Errorf("encode bedrock request: %w", err)
	}

	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		if strings.TrimSpace(opts.Region) == "" {
			return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "bedrock", Message: "aws region is required"}
		}
		base = fmt.Sprintf("https://bedrock-runtime.%s.amazonaws.com", strings.TrimSpace(opts.Region))
	}
	endpoint := fmt.Sprintf("%s/model/%s/converse-stream", base, url.PathEscape(opts.NativeModel))

	headers := make(http.Header)
	for k, vals := range opts.Headers {
		copied := make([]string, len(vals))
		copy(copied, vals)
		headers[k] = copied
	}
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "application/vnd.amazon.eventstream")

	if opts.BearerToken != "" {
		headers.Set("Authorization", "Bearer "+opts.BearerToken)
	} else {
		now := time.Now().UTC()
		if opts.Now != nil {
			now = opts.Now().UTC()
		}
		signed, err := SignAWSV4(
			http.MethodPost,
			endpoint,
			headers,
			body,
			opts.AccessKey,
			opts.SecretKey,
			opts.SessionToken,
			opts.Region,
			awsBedrockService,
			now,
		)
		if err != nil {
			return err
		}
		headers = signed
	}

	providerName := opts.ProviderName
	if providerName == "" {
		providerName = "bedrock"
	}

	resp, err := client.DoStream(ctx, providerName, http.MethodPost, endpoint, headers, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	origin := provider.NormalizeOrigin(base)
	return DecodeBedrockStream(ctx, resp.Body, providerName, origin, emit)
}

// SignAWSV4 computes AWS Signature Version 4 headers using Go standard library cryptography only.
// SignAWSV4 仅使用 Go 标准库计算 AWS Signature Version 4 签名请求头（含路径二次编码）。
func SignAWSV4(
	method string,
	rawURL string,
	headers http.Header,
	body []byte,
	accessKey string,
	secretKey string,
	sessionToken string,
	region string,
	service string,
	now time.Time,
) (http.Header, error) {
	if accessKey == "" || secretKey == "" {
		return nil, &provider.Error{Kind: provider.ErrAuth, Provider: "bedrock", Message: "missing aws credentials"}
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse bedrock url: %w", err)
	}

	utc := now.UTC()
	amzDate := utc.Format("20060102T150405Z")
	dateStamp := utc.Format("20060102")
	payloadHash := sha256Hex(body)

	out := make(http.Header, len(headers)+4)
	for k, vals := range headers {
		copied := make([]string, len(vals))
		copy(copied, vals)
		out[k] = copied
	}
	out.Set("X-Amz-Date", amzDate)
	out.Set("X-Amz-Content-Sha256", payloadHash)
	if sessionToken != "" {
		out.Set("X-Amz-Security-Token", sessionToken)
	}

	// Build sorted canonical headers including Host.
	canonMap := make(map[string]string, len(out)+1)
	canonMap["host"] = parsed.Host
	for k, vals := range out {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "authorization" {
			continue
		}
		canonMap[lk] = strings.TrimSpace(strings.Join(vals, ","))
	}

	names := make([]string, 0, len(canonMap))
	for k := range canonMap {
		names = append(names, k)
	}
	sort.Strings(names)

	var canonHeaders strings.Builder
	for _, name := range names {
		canonHeaders.WriteString(name)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(canonMap[name])
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(names, ";")

	// Non-S3 AWS services require double-encoding of URI path segments in the canonical request.
	canonURI := doubleEncodeAWSPath(parsed.EscapedPath())
	canonQuery := canonicalAWSQuery(parsed.RawQuery)

	canonicalReq := strings.Join([]string{
		method,
		canonURI,
		canonQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		awsSigV4Algorithm,
		amzDate,
		scope,
		sha256Hex([]byte(canonicalReq)),
	}, "\n")

	sigKey := deriveAWSSigningKey(secretKey, dateStamp, region, service)
	signature := hex.EncodeToString(hmacSHA256(sigKey, stringToSign))
	authHeader := fmt.Sprintf(
		"%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		awsSigV4Algorithm, accessKey, scope, signedHeaders, signature,
	)
	out.Set("Authorization", authHeader)
	return out, nil
}

// EncodeBedrockRequest converts a neutral Request into the AWS Bedrock Converse Stream JSON body.
// EncodeBedrockRequest 将中立 Request 编码为 AWS Bedrock Converse Stream JSON 请求体。
func EncodeBedrockRequest(opts BedrockOptions, req provider.Request) ([]byte, error) {
	origin := provider.NormalizeOrigin(opts.BaseURL)
	if origin == "" && opts.Region != "" {
		origin = fmt.Sprintf("bedrock-runtime.%s.amazonaws.com", opts.Region)
	}
	sanitized := provider.SanitizeHistory(req.Messages, origin, provider.Capabilities{
		Images: opts.SupportsImages,
	})

	payload := bedrockRequest{
		Messages: encodeBedrockMessages(sanitized, origin, opts.SupportsImages),
	}

	if sys := collectSystemText(req.Instructions, sanitized); sys != "" {
		payload.System = append(payload.System, map[string]string{"text": sys})
		if opts.PromptCache {
			payload.System = append(payload.System, map[string]any{"cachePoint": map[string]string{"type": "default"}})
		}
	}

	if len(req.Tools) > 0 {
		tools := make([]any, 0, len(req.Tools)+1)
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{
				"toolSpec": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"inputSchema": map[string]json.RawMessage{"json": nonEmptySchema(t.Parameters)},
				},
			})
		}
		if opts.PromptCache {
			tools = append(tools, map[string]any{"cachePoint": map[string]string{"type": "default"}})
		}
		payload.ToolConfig = &bedrockToolConfig{Tools: tools}
	}

	if opts.MaxOutput > 0 {
		payload.InferenceConfig = &bedrockInferenceCfg{MaxTokens: opts.MaxOutput}
	}
	return json.Marshal(payload)
}

// ReadEventStreamFrame reads and CRC32-verifies one binary AWS EventStream frame from r.
// ReadEventStreamFrame 从输入流读取一帧 AWS 二进制 EventStream 并校验 prelude 与整帧 CRC32。
func ReadEventStreamFrame(r io.Reader) (EventStreamFrame, error) {
	var prelude [eventStreamPreludeLen]byte
	n, err := io.ReadFull(r, prelude[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return EventStreamFrame{}, io.EOF
		}
		return EventStreamFrame{}, io.ErrUnexpectedEOF
	}

	totalLen := binary.BigEndian.Uint32(prelude[0:4])
	headersLen := binary.BigEndian.Uint32(prelude[4:8])
	wantPreludeCRC := binary.BigEndian.Uint32(prelude[8:12])
	gotPreludeCRC := crc32.ChecksumIEEE(prelude[0:8])
	if gotPreludeCRC != wantPreludeCRC {
		return EventStreamFrame{}, fmt.Errorf("%w: prelude crc mismatch", ErrCorruptEventStream)
	}
	if totalLen < eventStreamMinLen || totalLen > maxEventStreamFrame {
		return EventStreamFrame{}, fmt.Errorf("%w: invalid total length %d", ErrCorruptEventStream, totalLen)
	}
	if int(headersLen)+eventStreamMinLen > int(totalLen) {
		return EventStreamFrame{}, fmt.Errorf("%w: invalid headers length %d", ErrCorruptEventStream, headersLen)
	}

	restLen := int(totalLen) - eventStreamPreludeLen
	rest := make([]byte, restLen)
	if _, err := io.ReadFull(r, rest); err != nil {
		return EventStreamFrame{}, err
	}

	msgCRCIndex := len(rest) - 4
	wantMsgCRC := binary.BigEndian.Uint32(rest[msgCRCIndex:])
	crc := crc32.NewIEEE()
	_, _ = crc.Write(prelude[:])
	_, _ = crc.Write(rest[:msgCRCIndex])
	if crc.Sum32() != wantMsgCRC {
		return EventStreamFrame{}, fmt.Errorf("%w: message crc mismatch", ErrCorruptEventStream)
	}

	hdrBytes := rest[:headersLen]
	payload := bytes.Clone(rest[headersLen:msgCRCIndex])
	hdrMap, err := parseEventStreamHeaders(hdrBytes)
	if err != nil {
		return EventStreamFrame{}, err
	}

	return EventStreamFrame{
		MessageType:   hdrMap[":message-type"],
		EventType:     hdrMap[":event-type"],
		ExceptionType: hdrMap[":exception-type"],
		Payload:       payload,
	}, nil
}

// DecodeBedrockStream consumes a binary AWS Bedrock EventStream and emits normalized ModelData.
// DecodeBedrockStream 消费 AWS Bedrock 二进制流并将所有块事件归约为统一 ModelData。
func DecodeBedrockStream(
	ctx context.Context,
	r io.Reader,
	providerName string,
	origin string,
	emit provider.EmitFunc,
) error {
	em := provider.NewEmitter(origin, emit)
	blocks := make(map[int]*bedrockBlockState)
	var stopReason string

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		frame, err := ReadEventStreamFrame(r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if !em.Finished() {
					return em.Finish(provider.FinishInfo{StopReason: stopReason})
				}
				return nil
			}
			if errors.Is(err, ErrCorruptEventStream) {
				return &provider.Error{
					Kind:        provider.ErrStreamAborted,
					Provider:    providerName,
					Message:     err.Error(),
					RequestSent: true,
					Cause:       err,
				}
			}
			return provider.NetworkError(providerName, em.Started(), err)
		}

		if frame.MessageType == "exception" {
			status := bedrockExceptionStatus[frame.ExceptionType]
			if status == 0 {
				status = 500
			}
			return provider.ClassifyHTTPStatus(providerName, status, frame.Payload)
		}

		switch frame.EventType {
		case "messageStart":
			if err := em.MarkStarted(); err != nil {
				return err
			}

		case "contentBlockStart":
			var ev bedrockBlockStartEvent
			if err := json.Unmarshal(frame.Payload, &ev); err != nil {
				continue
			}
			itemID := fmt.Sprintf("bdrk_%d", ev.ContentBlockIndex)
			if ev.Start != nil && ev.Start.ToolUse != nil {
				blocks[ev.ContentBlockIndex] = &bedrockBlockState{kind: "toolUse", itemID: itemID}
				if _, err := em.BeginToolCall(itemID, ev.Start.ToolUse.ToolUseID, ev.Start.ToolUse.Name); err != nil {
					return err
				}
			}

		case "contentBlockDelta":
			var ev bedrockBlockDeltaEvent
			if err := json.Unmarshal(frame.Payload, &ev); err != nil || ev.Delta == nil {
				continue
			}
			st := blocks[ev.ContentBlockIndex]
			if st == nil {
				st = &bedrockBlockState{itemID: fmt.Sprintf("bdrk_%d", ev.ContentBlockIndex)}
				blocks[ev.ContentBlockIndex] = st
			}
			if ev.Delta.Text != "" {
				st.kind = "text"
				if err := em.PushText(st.itemID, ev.Delta.Text); err != nil {
					return err
				}
			}
			if rc := ev.Delta.ReasoningContent; rc != nil {
				st.kind = "reasoning"
				if rc.Text != "" {
					if err := em.PushReasoning(st.itemID, rc.Text); err != nil {
						return err
					}
				}
				if rc.Signature != "" {
					st.signature.WriteString(rc.Signature)
				}
				if rc.RedactedContent != "" {
					st.redacted = rc.RedactedContent
				}
			}
			if ev.Delta.ToolUse != nil && ev.Delta.ToolUse.Input != "" {
				st.kind = "toolUse"
				if err := em.PushToolArgs(st.itemID, ev.Delta.ToolUse.Input); err != nil {
					return err
				}
			}

		case "contentBlockStop":
			var ev bedrockBlockStopEvent
			if err := json.Unmarshal(frame.Payload, &ev); err != nil {
				continue
			}
			st := blocks[ev.ContentBlockIndex]
			if st == nil {
				continue
			}
			switch st.kind {
			case "text":
				if err := em.CloseText(st.itemID); err != nil {
					return err
				}
			case "reasoning":
				var opaque *provider.ReasoningOpaque
				if st.signature.Len() > 0 || st.redacted != "" {
					opaque = &provider.ReasoningOpaque{
						Origin:       origin,
						Signature:    st.signature.String(),
						RedactedData: st.redacted,
					}
				}
				if err := em.SealReasoning(st.itemID, opaque); err != nil {
					return err
				}
			case "toolUse":
				if err := em.CompleteToolCall(st.itemID, "", "", "", ""); err != nil {
					return err
				}
			}

		case "messageStop":
			var ev bedrockMessageStopEvent
			if json.Unmarshal(frame.Payload, &ev) == nil && ev.StopReason != "" {
				stopReason = ev.StopReason
			}

		case "metadata":
			var ev bedrockMetadataEvent
			if json.Unmarshal(frame.Payload, &ev) == nil && ev.Usage != nil {
				written := ev.Usage.CacheWriteInputTokens
				em.SetUsage(provider.Usage{
					InputTokens:      ev.Usage.InputTokens + ev.Usage.CacheReadInputTokens + ev.Usage.CacheWriteInputTokens,
					CachedTokens:     ev.Usage.CacheReadInputTokens,
					OutputTokens:     ev.Usage.OutputTokens,
					CacheWriteTokens: &written,
				})
			}
		}
	}
}

// encodeBedrockMessages converts sanitized messages into strictly alternating Bedrock Converse turns.
// encodeBedrockMessages 将消息规整为 Bedrock Converse 要求的严格交替 user/assistant 消息列表。
func encodeBedrockMessages(messages []provider.Message, origin string, supportsImages bool) []bedrockMessage {
	var out []bedrockMessage
	appendBlock := func(role string, block any) {
		if len(out) > 0 && out[len(out)-1].Role == role {
			out[len(out)-1].Content = append(out[len(out)-1].Content, block)
			return
		}
		out = append(out, bedrockMessage{Role: role, Content: []any{block}})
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
					appendBlock(role, map[string]string{"text": p.Text})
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
					appendBlock("user", map[string]any{
						"image": map[string]any{
							"format": bedrockImageFormat(mime),
							"source": map[string]string{
								"bytes": base64.StdEncoding.EncodeToString(raw),
							},
						},
					})
				}
			case provider.PartToolCall:
				if p.ToolCall != nil {
					appendBlock("assistant", map[string]any{
						"toolUse": map[string]any{
							"toolUseId": p.ToolCall.ID,
							"name":      p.ToolCall.Name,
							"input":     parseJSONObjectOrEmpty(p.ToolCall.Arguments),
						},
					})
				}
			case provider.PartToolResult:
				if p.ToolResult != nil {
					text := p.ToolResult.Output
					if text == "" {
						text = bedrockNoOutput
					}
					status := "success"
					if p.ToolResult.IsError {
						status = "error"
					}
					appendBlock("user", map[string]any{
						"toolResult": map[string]any{
							"toolUseId": p.ToolResult.CallID,
							"status":    status,
							"content":   []map[string]string{{"text": text}},
						},
					})
				}
			case provider.PartReasoning:
				if p.Reasoning == nil || p.Reasoning.Opaque == nil || !strings.EqualFold(p.Reasoning.Opaque.Origin, origin) {
					continue
				}
				if p.Reasoning.Opaque.RedactedData != "" {
					appendBlock("assistant", map[string]any{
						"reasoningContent": map[string]any{"redactedContent": p.Reasoning.Opaque.RedactedData},
					})
				} else if p.Reasoning.Opaque.Signature != "" {
					appendBlock("assistant", map[string]any{
						"reasoningContent": map[string]any{
							"reasoningText": map[string]string{
								"text":      p.Reasoning.Text,
								"signature": p.Reasoning.Opaque.Signature,
							},
						},
					})
				}
			}
		}
	}
	return out
}

// parseEventStreamHeaders decodes typed binary headers from an AWS EventStream header block.
// parseEventStreamHeaders 解析 AWS EventStream 的二进制类型化头部字节段。
func parseEventStreamHeaders(data []byte) (map[string]string, error) {
	headers := make(map[string]string)
	pos := 0
	for pos < len(data) {
		nameLen := int(data[pos])
		pos++
		if pos+nameLen+1 > len(data) {
			return nil, fmt.Errorf("%w: truncated header name", ErrCorruptEventStream)
		}
		name := string(data[pos : pos+nameLen])
		pos += nameLen

		valType := data[pos]
		pos++
		switch valType {
		case 0, 1: // bool true/false (0 payload bytes)
		case 2: // int8
			pos++
		case 3: // int16
			pos += 2
		case 4: // int32
			pos += 4
		case 5, 8: // int64 / timestamp
			pos += 8
		case 9: // uuid
			pos += 16
		case 6, 7: // bytes / utf-8 string
			if pos+2 > len(data) {
				return nil, fmt.Errorf("%w: truncated header value len", ErrCorruptEventStream)
			}
			vLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
			pos += 2
			if pos+vLen > len(data) {
				return nil, fmt.Errorf("%w: truncated header value", ErrCorruptEventStream)
			}
			if valType == 7 {
				headers[name] = string(data[pos : pos+vLen])
			}
			pos += vLen
		default:
			return nil, fmt.Errorf("%w: unknown header type %d", ErrCorruptEventStream, valType)
		}
		if pos > len(data) {
			return nil, fmt.Errorf("%w: header overflow", ErrCorruptEventStream)
		}
	}
	return headers, nil
}

// deriveAWSSigningKey computes the SigV4 signing key chain: AWS4+secret -> date -> region -> service -> aws4_request.
// deriveAWSSigningKey 按 AWS SigV4 规范依次派生日期、区服、服务与终端签名密钥。
func deriveAWSSigningKey(secret, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}

// hmacSHA256 computes raw HMAC-SHA256 bytes for key and data.
// hmacSHA256 计算指定密钥与文本的 HMAC-SHA256 摘要字节。
func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// sha256Hex returns the lowercase hexadecimal SHA-256 digest of data.
// sha256Hex 返回输入字节的小写十六进制 SHA-256 摘要。
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// doubleEncodeAWSPath percent-encodes each already-escaped URI path segment once more per AWS non-S3 SigV4 rules.
// doubleEncodeAWSPath 按 AWS 非 S3 服务的 SigV4 规范对 URI 路径段进行二次百分号编码。
func doubleEncodeAWSPath(escapedPath string) string {
	if escapedPath == "" {
		return "/"
	}
	segments := strings.Split(escapedPath, "/")
	for i, seg := range segments {
		segments[i] = awsURIEncode(seg)
	}
	return strings.Join(segments, "/")
}

// canonicalAWSQuery sorts and percent-encodes URL query parameters for SigV4.
// canonicalAWSQuery 对查询参数进行排序与 SigV4 规范编码。
func canonicalAWSQuery(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	parts := strings.Split(rawQuery, "&")
	encoded := make([]string, 0, len(parts))
	for _, p := range parts {
		k, v, _ := strings.Cut(p, "=")
		dk, _ := url.QueryUnescape(k)
		dv, _ := url.QueryUnescape(v)
		encoded = append(encoded, awsURIEncode(dk)+"="+awsURIEncode(dv))
	}
	sort.Strings(encoded)
	return strings.Join(encoded, "&")
}

// bedrockImageFormat maps a MIME type string onto AWS Bedrock's supported image format token.
// bedrockImageFormat 将 MIME 类型映射为 AWS Bedrock Converse 支持的图片格式标识。
func bedrockImageFormat(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/jpeg", "image/jpg":
		return "jpeg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	default:
		return "png"
	}
}

// awsURIEncode encodes s according to RFC 3986 unreserved characters (A-Z, a-z, 0-9, -, _, ., ~).
// awsURIEncode 按 RFC 3986 非保留字符集对字符串执行严格百分号编码。
func awsURIEncode(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		isUnreserved := (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~'
		if isUnreserved {
			sb.WriteByte(c)
			continue
		}
		fmt.Fprintf(&sb, "%%%02X", c)
	}
	return sb.String()
}

//endregion -----------------------------------------------------------------
