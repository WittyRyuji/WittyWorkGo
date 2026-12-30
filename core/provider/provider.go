/*
    WITTYCODE APPLICATION

	Core provider contracts, unified ModelData stream, and Switcher exit

    File    : core/provider/provider.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:40
	Note	: 100% vendor-neutral parent package. Never imports any provider subpackage.
*/

package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// region Constants ---------------------------------------------------------

// DataKind classifies every element in the unified ModelData output stream.
// DataKind 对统一 ModelData 输出流中的每一条事件进行分类。
type DataKind string

// Unified ModelData event kinds emitted by all streaming and ACP backends.
// 所有流式推理与 ACP 后端统一产出的 ModelData 事件类型常量。
const (
	// DataStarted confirms the remote backend accepted the request (retries must stop).
	// DataStarted 表示远端服务已确认接收请求（此后断流禁止盲目重发）。
	DataStarted DataKind = "started"
	// DataTextDelta carries an incremental assistant text fragment.
	// DataTextDelta 携带助手回复的增量文本片段。
	DataTextDelta DataKind = "text_delta"
	// DataTextDone closes a block. A delta sink receives only the boundary.
	// DataTextDone 标志着一段完整助手文本块的结束。
	DataTextDone DataKind = "text_done"
	// DataReasonDelta carries an incremental reasoning summary fragment.
	// DataReasonDelta 携带思考过程的增量摘要片段。
	DataReasonDelta DataKind = "reason_delta"
	// DataReasonDone marks the completion of one reasoning block (with optional provider opaque payload).
	// DataReasonDone 标志着一段思考块结束（可附带原厂回放签名/密文）。
	DataReasonDone DataKind = "reason_done"
	// DataToolCallBegun signals the model started emitting a tool call.
	// DataToolCallBegun 表示模型开始发起一次工具调用。
	DataToolCallBegun DataKind = "tool_begun"
	// DataToolCallDone delivers a completed tool call for WittyHarness to execute.
	// DataToolCallDone 交付参数完整的工具调用，交由 WittyHarness 执行。
	DataToolCallDone DataKind = "tool_done"
	// DataToolProgress reports external tool execution status emitted by an ACP CLI agent.
	// DataToolProgress 上报外部 ACP CLI 代理执行工具时的状态进度。
	DataToolProgress DataKind = "tool_progress"
	// DataUsage delivers token accounting metrics for the current turn/request.
	// DataUsage 交付本次请求或回合的 Token 用量统计。
	DataUsage DataKind = "usage"
	// DataFinished marks the terminal end of one inference stream or ACP turn.
	// DataFinished 标记单次推理流或 ACP 回合的终态结束。
	DataFinished DataKind = "finished"
)

// BackendKind identifies the broad execution family of a model entry.
// BackendKind 标识一个模型条目所属的后端家族类别。
type BackendKind string

// Canonical backend family identifiers registered into Switcher.
// 注册到 Switcher 中的标准后端家族标识常量。
const (
	BackendAPI  BackendKind = "api"
	BackendGPT  BackendKind = "gpt"
	BackendGrok BackendKind = "grok"
	BackendACP  BackendKind = "acp"
)

// Role identifies the speaker of one conversation message.
// Role 标识单条对话消息的发言角色。
type Role string

// Supported normalized message speaker roles.
// 统一的对话发言角色常量。
const (
	RoleSystem    Role = "system"
	RoleDeveloper Role = "developer"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// PartKind classifies one typed content block inside a Message.
// PartKind 标识一条 Message 内强类型内容块的种类。
type PartKind string

// Supported normalized content part kinds.
// 统一的消息内容块种类常量。
const (
	PartText       PartKind = "text"
	PartImage      PartKind = "image"
	PartReasoning  PartKind = "reasoning"
	PartToolCall   PartKind = "tool_call"
	PartToolResult PartKind = "tool_result"
)

// Effort represents the normalized reasoning intensity chosen by the user or preset.
// Effort 表示用户或预设选择的统一思考强度档位。
type Effort string

// Canonical reasoning effort levels shared across all providers.
// 所有 Provider 共享的标准思考强度常量。
const (
	EffortDefault Effort = ""
	EffortOff     Effort = "off"
	EffortMinimal Effort = "minimal"
	EffortLow     Effort = "low"
	EffortMedium  Effort = "medium"
	EffortHigh    Effort = "high"
	EffortXHigh   Effort = "xhigh"
	EffortMax     Effort = "max"
)

// InteractionKind classifies an upward callback from an ACP agent to core/session.
// InteractionKind 标识外部 ACP 代理向 core/session 上抛交互请求的类型。
type InteractionKind string

// Supported upward interaction kinds delegated to core/session.
// 委托给 core/session 处理的交互类型常量。
const (
	InteractionPermission InteractionKind = "permission"
	InteractionQuestion   InteractionKind = "question"
)

// InteractionAction represents core/session's resolved decision for an upward interaction callback.
// InteractionAction 表示 core/session 对上抛交互请求作出的最终裁决动作。
type InteractionAction string

// Supported resolution actions returned by core/session.
// core/session 返回的标准裁决动作常量。
const (
	ActionApprove       InteractionAction = "approve"
	ActionApproveAlways InteractionAction = "approve_always"
	ActionDeny          InteractionAction = "deny"
	ActionCancel        InteractionAction = "cancel"
	ActionAnswer        InteractionAction = "answer"
)

//endregion -----------------------------------------------------------------
// region Interfaces & Function Types ---------------------------------------

// EmitFunc receives one normalized ModelData element synchronously on the caller's goroutine.
// Returning a non-nil error immediately aborts streaming and releases transport resources.
// EmitFunc 在调用方协程内同步接收一条统一 ModelData 事件；返回非空错误会立即中止流并释放底层资源。
type EmitFunc func(data ModelData) error

// InteractFunc delegates external agent permission prompts or user questions upward to core/session.
// InteractFunc 将外部代理的权限审批或提问请求向上委托给 core/session 处理。
type InteractFunc func(ctx context.Context, req InteractionRequest) (InteractionDecision, error)

// ModelSource lists currently available models from one provider backend.
// ModelSource 负责列举单个后端当前可用的模型目录。
type ModelSource interface {
	Models(ctx context.Context) ([]ModelInfo, error)
}

// StreamBackend executes pure model inference and translates responses into unified ModelData.
// StreamBackend 执行纯模型推理，并将各家响应翻译为统一的 ModelData 流。
type StreamBackend interface {
	ModelSource
	Stream(ctx context.Context, req Request, emit EmitFunc) error
}

// AgentBackend drives an external ACP CLI agent and translates its RPC updates into unified ModelData.
// AgentBackend 驱动外部 ACP CLI 代理，并将其 RPC 通知翻译为统一的 ModelData 流。
type AgentBackend interface {
	ModelSource
	RunAgent(ctx context.Context, req Request, emit EmitFunc, onInteract InteractFunc) error
}

// ErrAgentTurnOversize indicates an unconfirmed stateful agent turn exceeded its safe byte or token ceiling
// once the actual remote branch (session/resume vs session/new) was resolved.
// ErrAgentTurnOversize 表示未确认的有状态代理回合在确定真实远端分支后超出安全字节或 Token 上限。
var ErrAgentTurnOversize = errors.New("agent turn exceeds safe prompt budget")

// AgentAttachmentPartRef identifies one trusted attachment slot inside the latest user message's Parts
// so stateful agent backends can match exact filename, ID, and full SHA-256 without parsing user prose.
// AgentAttachmentPartRef 标识本轮用户消息中可信附件块的下标、编号、文件名与完整摘要，供有状态代理精确去重补发。
type AgentAttachmentPartRef struct {
	PartIndex int
	ID        int
	Name      string
	SHA256    string
	Partial   bool
}

// AgentTurnOptions supplies optional fresh-session fallback materials and execution-time budget guards
// to StatefulAgentBackend implementations without extending the frozen 9-field Request struct.
// AgentTurnOptions 向可选的 StatefulAgentBackend 传递新建回退材料与执行期预算护栏，保持 9 字段 Request 绝对中立。
type AgentTurnOptions struct {
	FreshInstructions    string
	FreshUserParts       []Part
	AbsorbedHistoryCount int
	AttachmentRefs       []AgentAttachmentPartRef
	HistoryDigests       map[int]string // registered file ID to full digest, never a claim of remote delivery
	MaxTurnBytes         int
	MaxTurnTokens        int
	EnforceBudget        bool
}

// AgentPayloadEstimate reports side-effect-free new-turn payload sizes across reachable remote session branches.
// AgentPayloadEstimate 返回无副作用的可达远端分支（恢复/新建）本轮新增字节与内容块，供预检与执行共用同一组装逻辑。
type AgentPayloadEstimate struct {
	CanResume       bool
	FreshError      error
	ResumeError     error
	ResumeNewBytes  int
	FreshNewBytes   int
	ResumeTurnParts []Part
	FreshTurnParts  []Part
}

// StatefulAgentBackend is optionally implemented by stateful AgentBackends (such as ACP) that support
// fresh-session fallback assembly and side-effect-free payload estimation without changing AgentBackend.RunAgent.
// StatefulAgentBackend 由有状态代理后端可选实现，提供新建回退参数执行与无副作用载荷估算，不改动公开 RunAgent 签名。
type StatefulAgentBackend interface {
	RunAgentWithOptions(ctx context.Context, req Request, opts AgentTurnOptions, emit EmitFunc, onInteract InteractFunc) error
	EstimateAgentPayload(req Request, opts AgentTurnOptions) AgentPayloadEstimate
}

// RemoteSessionResumer is optionally implemented by stateful AgentBackends that retain live server-side sessions.
// RemoteSessionResumer 由维护远端会话状态的 AgentBackend（如 ACP）可选实现，用于告知上层可直接远端续聊或在手动压缩后清理远端绑定。
type RemoteSessionResumer interface {
	HasRemoteSession(sessionID, modelID, workingDir string, priorMsgCount int) bool
	ClearRemoteSession(sessionID string)
}

// AuthBackend exposes the shared subscription sign-in lifecycle for OAuth-based backends (gpt, grok).
// AuthBackend 为基于 OAuth 订阅登录的后端（gpt、grok）提供统一的认证生命周期接口。
type AuthBackend interface {
	AccountStatus(ctx context.Context) (AccountStatus, error)
	StartSignIn(ctx context.Context) (SignInChallenge, error)
	CancelSignIn() error
	SignOut(ctx context.Context) error
}

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// ModelData is the single unified stream element emitted by core/provider to upper layers.
// ModelData 是 core/provider 向所有上层（harness/fusion/session/temp）输出的唯一统一流元素。
type ModelData struct {
	Kind         DataKind
	ItemID       string
	Text         string
	Reasoning    *ReasoningOpaque
	ToolCall     *ToolCall
	ToolProgress *ToolProgress
	Usage        *Usage
	Finish       *FinishInfo
}

// ToolChoice selects the host-authorized tool policy for one model request.
// ToolChoice 指定本次模型请求的宿主工具策略。
type ToolChoice string

// ToolChoiceNone disables tools even when the model would otherwise call one.
// ToolChoiceNone 在收尾请求中明确禁止工具调用。
const ToolChoiceNone ToolChoice = "none"

// Request is the strongly-typed vendor-neutral inference or agent turn envelope.
// Request 是强类型、厂商中立的单次模型推理或代理回合请求信封。
type Request struct {
	ModelID      string
	Instructions string
	Messages     []Message
	Tools        []ToolDecl
	Effort       Effort
	SessionID    string
	ServiceTier  string
	WorkingDir   string
	Shape        Shape
}

// Shape captures optional wire-level request shaping knobs.
// Shape 保存线协议层的可选塑形开关（如扁平工具、加密思考、缓存控制等）。
type Shape struct {
	ToolChoice                 ToolChoice `json:"toolChoice,omitempty"`
	FlatTools                  bool
	EncryptedReasoning         bool
	ReasoningSummary           string
	ParallelToolCalls          bool
	CacheKey                   bool
	CacheDeveloperInstructions bool
	SessionHeader              bool
}

// Message holds one ordered conversation turn message composed of typed parts.
// Message 表示对话中的一条有序消息，由若干强类型内容块组成。
type Message struct {
	Role  Role
	Parts []Part
}

// Part holds one typed block inside a Message without resorting to untyped maps.
// Part 保存消息中的一个强类型内容块，彻底避免内部传递动态字典。
type Part struct {
	Kind       PartKind
	Text       string
	Image      *ImagePart
	Reasoning  *ReasoningPart
	ToolCall   *ToolCall
	ToolResult *ToolResult
}

// ImagePart holds an inline or data-URL image attachment.
// ImagePart 保存内联字节或 data-URL 形式的图片附件。
type ImagePart struct {
	DataURL  string
	MimeType string
	Data     []byte
}

// MarshalJSON omits redundant DataURL when Data is non-empty and DataURL is a matching base64 data URI for the same MimeType.
// MarshalJSON 在 Data 非空且 DataURL 为同 MimeType 且字节内容完全一致的 base64 data URI 时省略冗余 DataURL，防止图片落盘双倍膨胀。
func (p ImagePart) MarshalJSON() ([]byte, error) {
	type rawImagePart ImagePart
	out := rawImagePart(p)
	if len(out.Data) > 0 && out.DataURL != "" {
		mime := strings.TrimSpace(out.MimeType)
		prefix := "data:" + mime + ";base64,"
		if mime != "" && len(out.DataURL) > len(prefix) && strings.EqualFold(out.DataURL[:len(prefix)], prefix) {
			b64 := out.DataURL[len(prefix):]
			if len(b64) == base64.StdEncoding.EncodedLen(len(out.Data)) && base64MatchesBytes(b64, out.Data) {
				out.DataURL = ""
			}
		}
	}
	return json.Marshal(out)
}

// base64MatchesBytes checks without heap allocations whether standard base64 text b64 encodes data byte-for-byte.
// base64MatchesBytes 零分配校验标准 Base64 文本 b64 是否与原始字节切片 data 逐字节一致。
func base64MatchesBytes(b64 string, data []byte) bool {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	n := len(data)
	if len(b64) != base64.StdEncoding.EncodedLen(n) {
		return false
	}
	si, di := 0, 0
	full := (n / 3) * 3
	for si < full {
		v := uint(data[si])<<16 | uint(data[si+1])<<8 | uint(data[si+2])
		if b64[di] != alpha[(v>>18)&0x3f] ||
			b64[di+1] != alpha[(v>>12)&0x3f] ||
			b64[di+2] != alpha[(v>>6)&0x3f] ||
			b64[di+3] != alpha[v&0x3f] {
			return false
		}
		si += 3
		di += 4
	}
	switch n - full {
	case 1:
		v := uint(data[si]) << 16
		return b64[di] == alpha[(v>>18)&0x3f] &&
			b64[di+1] == alpha[(v>>12)&0x3f] &&
			b64[di+2] == '=' && b64[di+3] == '='
	case 2:
		v := uint(data[si])<<16 | uint(data[si+1])<<8
		return b64[di] == alpha[(v>>18)&0x3f] &&
			b64[di+1] == alpha[(v>>12)&0x3f] &&
			b64[di+2] == alpha[(v>>6)&0x3f] &&
			b64[di+3] == '='
	}
	return true
}

// ReasoningPart holds visible reasoning summary text plus optional provider-native replay metadata.
// ReasoningPart 保存可见思考摘要文本以及可选的原厂回放元数据。
type ReasoningPart struct {
	Text   string
	Opaque *ReasoningOpaque
}

// ReasoningOpaque preserves provider-native replay tokens (OpenAI encrypted_content,
// Anthropic thinking signature / redacted data, Gemini thoughtSignature).
// ReasoningOpaque 保留原厂思考回放令牌（OpenAI 加密思考、Anthropic 签名/脱敏块、Gemini 思考签名），
// 仅在目标 Origin 一致时才原样回传。
type ReasoningOpaque struct {
	Origin           string
	EncryptedContent string
	Signature        string
	RedactedData     string
}

// ToolDecl describes one callable tool schema exposed to a streaming model.
// ToolDecl 描述暴露给推理模型的一个可调用工具定义。
type ToolDecl struct {
	Name        string
	Description string
	Parameters  json.RawMessage
	Strict      *bool
}

// ToolCall describes one model-invoked tool call.
// ToolCall 描述模型发起的一次工具调用请求。
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
	Signature string
	Origin    string
}

// ToolResult pairs a tool call ID with its textual execution output.
// ToolResult 将工具调用 ID 与其文本执行输出配对。
type ToolResult struct {
	CallID  string
	Name    string
	Output  string
	IsError bool
}

// ToolProgress represents status updates of a tool executed inside an external ACP CLI agent.
// ToolProgress 表示外部 ACP CLI 代理内部执行工具时的状态进度更新。
type ToolProgress struct {
	CallID string
	Name   string
	Status string
	Title  string
	Input  json.RawMessage
	Output string
}

// ModelUsage captures raw token counters attributed to one auxiliary/sub-agent model within a turn.
// ModelUsage 记录单轮内归属于某个辅助或子代理具体模型的 Token 计量明细。
type ModelUsage struct {
	InputTokens      int  `json:"inputTokens,omitempty"`
	CachedTokens     int  `json:"cachedTokens,omitempty"`
	OutputTokens     int  `json:"outputTokens,omitempty"`
	ReasoningTokens  int  `json:"reasoningTokens,omitempty"`
	CacheWriteTokens *int `json:"cacheWriteTokens,omitempty"`
}

// Usage captures raw provider token metrics for one inference call.
// Usage 记录单次推理调用的原始 Token 计量与可选实时上下文窗口指标。
type Usage struct {
	InputTokens      int
	CachedTokens     int
	OutputTokens     int
	ReasoningTokens  int
	CacheWriteTokens *int
	ContextUsed      int `json:",omitempty"`
	ContextWindow    int `json:",omitempty"`
	// SubModels attributes additional sub-agent token consumption by concrete model ID without inflating root ContextUsed.
	// SubModels 按具体模型 ID 记录同轮内子代理额外消耗的 Token（不计入根会话 ContextUsed 上下文水位）。
	SubModels map[string]ModelUsage `json:"subModels,omitempty"`
}

// Tokens represents disjoint UI-facing counters: plain input, output, cache write, and cache read.
// Tokens 表示面向 UI 展示的互不重叠统计项：普通输入、输出、缓存写入与缓存命中。
type Tokens struct {
	Input      int
	Output     int
	CacheWrite *int
	CacheRead  int
}

// FinishInfo describes why a stream or agent turn terminated.
// FinishInfo 描述单次流或代理回合终止的原因与响应标识。
type FinishInfo struct {
	ResponseID string
	StopReason string
	Incomplete string
}

// NormalizeIncompleteReason canonicalizes provider-specific stop/incomplete reasons into "", "max_output", "content_filter", "refusal", or "other".
// Normal completion signals ("", "stop", "end_turn", "tool_calls", "tool_use", "function_call", "completed") return "".
// NormalizeIncompleteReason 将各厂商的结束/截断原因归一为 ""、"max_output"、"content_filter"、"refusal" 或 "other"；正常完成返回空串。
func NormalizeIncompleteReason(stopReason, incomplete string) string {
	classify := func(raw string, explicitIncomplete bool) string {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "" {
			return ""
		}
		switch s {
		case "stop", "end_turn", "tool_calls", "tool_use", "function_call", "completed", "done":
			return ""
		case "max_output", "max_output_tokens", "length", "max_tokens", "max_tokens_reached":
			return "max_output"
		case "content_filter", "safety", "blocklist", "prohibited_content", "spii", "recitation", "image_safety", "other_safety", "malformed_function_call":
			return "content_filter"
		case "refusal":
			return "refusal"
		case "other":
			return "other"
		default:
			if strings.Contains(s, "max_output") || strings.Contains(s, "max_token") || s == "length" {
				return "max_output"
			}
			if strings.Contains(s, "safety") || strings.Contains(s, "filter") || strings.Contains(s, "block") || strings.Contains(s, "prohibited") {
				return "content_filter"
			}
			if strings.Contains(s, "refus") {
				return "refusal"
			}
			if explicitIncomplete {
				return "other"
			}
			return ""
		}
	}
	if r := classify(incomplete, true); r != "" {
		return r
	}
	return classify(stopReason, false)
}

// Capabilities describes static or discovered capabilities of a model.
// Capabilities 描述单个模型的静态或远端发现能力集合。
type Capabilities struct {
	ContextWindow        int
	ContextSource        string
	LongContextThreshold int
	MaxOutput            int
	Images               bool
	Tools                bool
	PromptCache          bool
	Efforts              []Effort
	DefaultEffort        Effort
}

// ModelInfo describes one selectable model exposed to the UI and upper layers.
// ModelInfo 描述对外暴露的一个可选模型完整元数据。
type ModelInfo struct {
	ID           string
	NativeID     string
	DisplayName  string
	ProviderID   string
	ProviderName string
	Kind         BackendKind
	Caps         Capabilities
}

// AccountStatus summarizes the current authentication state of an OAuth-backed provider.
// AccountStatus 汇总 OAuth 订阅型后端当前的登录认证状态。
type AccountStatus struct {
	State     string
	Email     string
	AccountID string
	UserCode  string
	VerifyURL string
	ErrorText string
}

// SignInChallenge is returned when starting an interactive browser or device-code sign-in flow.
// SignInChallenge 在启动交互式浏览器或设备码登录时返回引导链接与验证码。
type SignInChallenge struct {
	AuthURL  string
	UserCode string
}

// InteractionOption describes one selectable choice inside a permission or question prompt.
// InteractionOption 描述权限审批或提问弹窗中的一个可选项。
type InteractionOption struct {
	ID          string
	Label       string
	Description string
	Kind        string
}

// InteractionRequest represents an external CLI agent prompt forwarded up to core/session.
// InteractionRequest 表示由外部 CLI 代理发起并上抛给 core/session 的审批或提问请求。
type InteractionRequest struct {
	Kind     InteractionKind
	CallID   string
	Title    string
	Detail   string
	Command  string
	Paths    []string
	RawInput string
	Options  []InteractionOption
}

// InteractionDecision carries core/session's resolution back to an external CLI agent.
// InteractionDecision 将 core/session 的审批结果或用户回答回传给外部 CLI 代理。
type InteractionDecision struct {
	Action   InteractionAction
	OptionID string
	Answers  map[string]string
}

// Switcher is the single unified exit point of core/provider.
// It dispatches requests across registered backends by model prefix without importing any subpackage.
// Switcher 是 core/provider 对外的唯一统一出口，内部按模型前缀查 map 切换后端，不反向导入任何子包。
type Switcher struct {
	mu      sync.RWMutex
	streams map[string]StreamBackend
	agents  map[string]AgentBackend
}

// namedSource pairs a registered prefix with its ModelSource for deterministic sorting.
// namedSource 将已注册前缀与其模型源配对，以便按固定顺序聚合目录。
type namedSource struct {
	prefix string
	source ModelSource
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// DefaultShape returns the baseline wire-shaping defaults matching WittyCode's own harness.
// DefaultShape 返回与 WittyCode 自有 Harness 对齐的默认线协议塑形参数。
func DefaultShape() Shape {
	return Shape{
		FlatTools:                  true,
		EncryptedReasoning:         true,
		ReasoningSummary:           "auto",
		ParallelToolCalls:          true,
		CacheKey:                   false,
		CacheDeveloperInstructions: true,
		SessionHeader:              true,
	}
}

// NewSwitcher creates an empty Switcher ready for backend registration during application wiring.
// NewSwitcher 创建一个空的 Switcher，供应用装配阶段注册各个后端。
func NewSwitcher() *Switcher {
	return &Switcher{
		streams: make(map[string]StreamBackend),
		agents:  make(map[string]AgentBackend),
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// RegisterStream binds a model-ID prefix (e.g. "api", "gpt", "grok") to a streaming backend.
// RegisterStream 将模型 ID 前缀（如 "api"、"gpt"、"grok"）绑定到一个流式推理后端。
func (s *Switcher) RegisterStream(prefix string, backend StreamBackend) {
	key := normalizePrefix(prefix)
	if key == "" || backend == nil {
		panic("provider: invalid stream backend registration")
	}

	s.mu.Lock()
	s.streams[key] = backend
	s.mu.Unlock()
}

// RegisterAgent binds a model-ID prefix (e.g. "acp") to an external ACP agent backend.
// RegisterAgent 将模型 ID 前缀（如 "acp"）绑定到一个外部 ACP 代理后端。
func (s *Switcher) RegisterAgent(prefix string, backend AgentBackend) {
	key := normalizePrefix(prefix)
	if key == "" || backend == nil {
		panic("provider: invalid agent backend registration")
	}

	s.mu.Lock()
	s.agents[key] = backend
	s.mu.Unlock()
}

// StreamBackend returns the registered streaming backend for prefix, if any.
// StreamBackend 查询指定前缀对应的流式推理后端。
func (s *Switcher) StreamBackend(prefix string) (StreamBackend, bool) {
	s.mu.RLock()
	backend, ok := s.streams[normalizePrefix(prefix)]
	s.mu.RUnlock()
	return backend, ok
}

// AgentBackend returns the registered agent backend for prefix, if any.
// AgentBackend 查询指定前缀对应的外部 ACP 代理后端。
func (s *Switcher) AgentBackend(prefix string) (AgentBackend, bool) {
	s.mu.RLock()
	backend, ok := s.agents[normalizePrefix(prefix)]
	s.mu.RUnlock()
	return backend, ok
}

// BackendOf extracts the backend prefix and remaining model key from a qualified model ID.
// Unprefixed model IDs default to the "gpt" prefix for compatibility with native Plan IDs.
// BackendOf 从完整模型 ID 中拆出后端前缀与剩余键；无冒号前缀时默认归属 "gpt" 以兼容原生 Plan 模型名。
func (s *Switcher) BackendOf(modelID string) (string, string) {
	trimmed := strings.TrimSpace(modelID)
	prefix, rest, hasColon := strings.Cut(trimmed, ":")
	if !hasColon {
		return string(BackendGPT), trimmed
	}
	return normalizePrefix(prefix), rest
}

// Models aggregates selectable models across all registered stream and agent backends.
// Partial failures are returned via errors.Join alongside all models that loaded cleanly.
// Models 汇总所有已注册流式与 ACP 后端的可用模型；个别后端失败时通过 errors.Join 返回，同时保留其余成功项。
func (s *Switcher) Models(ctx context.Context) ([]ModelInfo, error) {
	sources := s.orderedSources()

	var all []ModelInfo
	var errs []error
	for _, src := range sources {
		items, err := src.source.Models(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("models %s: %w", src.prefix, err))
			continue
		}
		all = append(all, items...)
	}
	return all, errors.Join(errs...)
}

// Stream routes one inference request to the matching registered streaming backend.
// Stream 按模型前缀将单次推理请求切换分发给对应的流式后端。
func (s *Switcher) Stream(ctx context.Context, req Request, emit EmitFunc) error {
	if emit == nil {
		return &Error{Kind: ErrInvalidRequest, Message: "emit callback is required"}
	}

	prefix, _ := s.BackendOf(req.ModelID)
	backend, ok := s.StreamBackend(prefix)
	if !ok {
		return &Error{
			Kind:    ErrNotFound,
			Message: fmt.Sprintf("no stream backend registered for prefix %q", prefix),
		}
	}
	return backend.Stream(ctx, req, emit)
}

// RunAgent routes one external agent turn to the matching registered ACP backend.
// RunAgent 按模型前缀将外部代理回合切换分发给对应的 ACP 后端。
func (s *Switcher) RunAgent(ctx context.Context, req Request, emit EmitFunc, onInteract InteractFunc) error {
	if emit == nil {
		return &Error{Kind: ErrInvalidRequest, Message: "emit callback is required"}
	}

	prefix, _ := s.BackendOf(req.ModelID)
	backend, ok := s.AgentBackend(prefix)
	if !ok {
		return &Error{
			Kind:    ErrNotFound,
			Message: fmt.Sprintf("no agent backend registered for prefix %q", prefix),
		}
	}
	return backend.RunAgent(ctx, req, emit, onInteract)
}

// RunAgentWithOptions routes one external agent turn with optional stateful fallback options,
// falling back transparently to AgentBackend.RunAgent when the backend does not implement StatefulAgentBackend.
// RunAgentWithOptions 携带可选有状态回退参数路由代理回合；后端未实现扩展接口时自动退回标准 RunAgent。
func (s *Switcher) RunAgentWithOptions(ctx context.Context, req Request, opts AgentTurnOptions, emit EmitFunc, onInteract InteractFunc) error {
	if emit == nil {
		return &Error{Kind: ErrInvalidRequest, Message: "emit callback is required"}
	}

	prefix, _ := s.BackendOf(req.ModelID)
	backend, ok := s.AgentBackend(prefix)
	if !ok {
		return &Error{
			Kind:    ErrNotFound,
			Message: fmt.Sprintf("no agent backend registered for prefix %q", prefix),
		}
	}
	if sb, ok := backend.(StatefulAgentBackend); ok {
		return sb.RunAgentWithOptions(ctx, req, opts, emit, onInteract)
	}
	return backend.RunAgent(ctx, req, emit, onInteract)
}

// EstimateAgentPayload performs a side-effect-free outbound payload estimate on the registered StatefulAgentBackend for req.ModelID.
// EstimateAgentPayload 在目标 StatefulAgentBackend 上执行无副作用的本轮出站载荷估算（不拉起子进程、不改远端绑定）。
func (s *Switcher) EstimateAgentPayload(req Request, opts AgentTurnOptions) (AgentPayloadEstimate, bool) {
	if strings.TrimSpace(req.ModelID) == "" {
		return AgentPayloadEstimate{}, false
	}
	prefix, _ := s.BackendOf(req.ModelID)
	backend, ok := s.AgentBackend(prefix)
	if !ok {
		return AgentPayloadEstimate{}, false
	}
	sb, ok := backend.(StatefulAgentBackend)
	if !ok {
		return AgentPayloadEstimate{}, false
	}
	return sb.EstimateAgentPayload(req, opts), true
}

// HasRemoteSession reports whether the registered AgentBackend for modelID holds a valid remote session matching sessionID, workingDir, and priorMsgCount.
// HasRemoteSession 查询 modelID 对应的外部代理后端是否持有与本地会话、工作目录及历史条数完全一致的远端会话，便于直接续聊并跳过冗余本地压缩。
func (s *Switcher) HasRemoteSession(sessionID, modelID, workingDir string, priorMsgCount int) bool {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(modelID) == "" {
		return false
	}
	prefix, _ := s.BackendOf(modelID)
	backend, ok := s.AgentBackend(prefix)
	if !ok {
		return false
	}
	resumer, ok := backend.(RemoteSessionResumer)
	if !ok {
		return false
	}
	return resumer.HasRemoteSession(sessionID, modelID, workingDir, priorMsgCount)
}

// ClearRemoteSession clears any cached stateful remote session bindings for sessionID across all registered AgentBackends.
// ClearRemoteSession 清理所有已注册 AgentBackend 中指定本地会话的远端会话绑定（供手动 /compact 后以干净上下文开启新远端会话）。
func (s *Switcher) ClearRemoteSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	s.mu.RLock()
	agents := make([]AgentBackend, 0, len(s.agents))
	for _, b := range s.agents {
		agents = append(agents, b)
	}
	s.mu.RUnlock()
	for _, b := range agents {
		if resumer, ok := b.(RemoteSessionResumer); ok {
			resumer.ClearRemoteSession(sid)
		}
	}
}

// Tokens converts provider totals into disjoint non-negative counters for UI accounting.
// Tokens 将原始用量总计换算为互不重叠的非负分项计数，供 UI 展示。
func (u Usage) Tokens() Tokens {
	written := 0
	if u.CacheWriteTokens != nil && *u.CacheWriteTokens > 0 {
		written = *u.CacheWriteTokens
	}
	plain := u.InputTokens - u.CachedTokens - written
	if plain < 0 {
		plain = 0
	}
	return Tokens{
		Input:      plain,
		Output:     maxInt(u.OutputTokens, 0),
		CacheWrite: u.CacheWriteTokens,
		CacheRead:  maxInt(u.CachedTokens, 0),
	}
}

// ContextSize returns the estimated context size carried into the next request.
// ContextSize 返回预计带入下一轮请求的上下文总 Token 数（优先采用 ACP 代理直接上报的 ContextUsed）。
func (u Usage) ContextSize() int {
	if u.ContextUsed > 0 {
		return u.ContextUsed
	}
	return maxInt(u.InputTokens, 0) + maxInt(u.OutputTokens, 0)
}

// HasReplayPayload reports whether opaque carries any non-empty provider replay token.
// HasReplayPayload 判断原厂回放元数据是否携带任意非空的加密/签名载荷。
func (o *ReasoningOpaque) HasReplayPayload() bool {
	if o == nil {
		return false
	}
	return o.EncryptedContent != "" || o.Signature != "" || o.RedactedData != ""
}

// orderedSources collects all registered model sources sorted alphabetically by prefix.
// orderedSources 收集所有已注册模型源并按前缀字典序排序，确保目录顺序稳定。
func (s *Switcher) orderedSources() []namedSource {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]namedSource, 0, len(s.streams)+len(s.agents))
	for prefix, b := range s.streams {
		out = append(out, namedSource{prefix: prefix, source: b})
	}
	for prefix, b := range s.agents {
		out = append(out, namedSource{prefix: prefix, source: b})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].prefix < out[j].prefix
	})
	return out
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// NormalizeEffort maps vendor aliases (such as "none") onto canonical Effort values.
// NormalizeEffort 将各家厂商的思考强度别名（如 "none"）归一化为标准 Effort 常量。
func NormalizeEffort(raw string) Effort {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "none":
		return EffortOff
	case "minimal":
		return EffortMinimal
	case "low":
		return EffortLow
	case "medium":
		return EffortMedium
	case "high":
		return EffortHigh
	case "xhigh", "x-high", "extra_high", "extra-high":
		return EffortXHigh
	case "max":
		return EffortMax
	default:
		return EffortDefault
	}
}

// gracefulSteerCtxKey indexes the atomic graceful-steer cancellation marker stored in context.Context.
// gracefulSteerCtxKey 用于在 context.Context 中存取子步安全边界顺势引导取消标记。
type gracefulSteerCtxKey struct{}

// WithGracefulSteerCancel derives a context carrying a graceful-steer flag so agent backends (such as ACP)
// preserve warm remote sessions and prompt caches when canceled at a sub-step safe point.
// WithGracefulSteerCancel 派生携带优雅引导标记的上下文，通知 ACP 等代理后端在子步安全点让位时保留远端热会话与 Prompt Cache。
func WithGracefulSteerCancel(ctx context.Context) (context.Context, func()) {
	flag := &atomic.Bool{}
	return context.WithValue(ctx, gracefulSteerCtxKey{}, flag), func() {
		flag.Store(true)
	}
}

// IsGracefulSteerCanceled reports whether ctx was canceled via a graceful sub-step steer handoff.
// IsGracefulSteerCanceled 判断上下文是否因顺势引导（Steer）在子步安全边界处主动让位而取消。
func IsGracefulSteerCanceled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	flag, ok := ctx.Value(gracefulSteerCtxKey{}).(*atomic.Bool)
	return ok && flag != nil && flag.Load()
}

// normalizePrefix lowercases and trims a Switcher registration prefix.
// normalizePrefix 对 Switcher 注册前缀执行去空白和小写化。
func normalizePrefix(prefix string) string {
	return strings.ToLower(strings.TrimSpace(prefix))
}

// maxInt returns the larger of a and b.
// maxInt 返回两个整数中的较大值。
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

//endregion -----------------------------------------------------------------
