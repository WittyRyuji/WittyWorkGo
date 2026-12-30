/*
    WITTYCODE APPLICATION

	Single-stream DataWitty bridge and downstream SSE wire encoder

    File    : core/session/stream.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:40
	Note	: Translates provider.ModelData and session/capsule transitions into one strictly ordered DataWitty stream.
*/

package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region Typed Event Payloads ----------------------------------------------

// StatePayload reports a Session runtime state transition on KindSessionState.
// StatePayload 在 KindSessionState 事件上携带会话状态机跃迁信息。
type StatePayload struct {
	State State `json:"state"`
}

// TurnStartPayload marks the start of one turn on KindSessionTurnStart, carrying optional clientMessageId for exact frontend ack matching.
// TurnStartPayload 在 KindSessionTurnStart 事件上携带回合序号、目标模型、推理档位与前端消息匹配 ID。
type TurnStartPayload struct {
	TurnID           core.TurnID     `json:"turnId,omitempty"`
	Epoch            uint64          `json:"epoch,omitempty"`
	PendingTurnID    string          `json:"pendingTurnId,omitempty"`
	RetryText        string          `json:"retryText,omitempty"`
	TurnSeq          uint32          `json:"turnSeq"`
	ModelID          string          `json:"modelId"`
	Effort           provider.Effort `json:"effort,omitempty"`
	ClientMessageID  string          `json:"clientMessageId,omitempty"`
	Retry            bool            `json:"retry,omitempty"`
	StripAttachments bool            `json:"stripAttachments,omitempty"`
}

// TurnDonePayload marks durable turn commit on KindSessionTurnDone.
// TurnDonePayload 在 KindSessionTurnDone 事件上携带已落盘的回合序号、分片指针、可选截断/过滤原因与本轮用量。
type TurnDonePayload struct {
	TurnSeq          uint32               `json:"turnSeq"`
	Pointer          capsule.ShardPointer `json:"pointer"`
	Usage            *provider.Usage      `json:"usage,omitempty"`
	IncompleteReason string               `json:"incompleteReason,omitempty"`
}

// SwitchPayload reports a committed lazy A->B switch on KindSessionSwitched.
// SwitchPayload 在 KindSessionSwitched 事件上汇报已生效的跨模型切换与是否执行了压缩。
type SwitchPayload struct {
	FromModel string          `json:"fromModel,omitempty"`
	ToModel   string          `json:"toModel"`
	ToEffort  provider.Effort `json:"toEffort,omitempty"`
	Compacted bool            `json:"compacted"`
}

// TitlePayload reports an updated session display title on KindSessionTitled.
// TitlePayload 在 KindSessionTitled 事件上汇报更新后的会话标题。
type TitlePayload struct {
	Title string `json:"title"`
}

// ShardRolledPayload reports a context shard rollover on KindCapsuleShardRolled.
// ShardRolledPayload 在 KindCapsuleShardRolled 事件上汇报滚动开启的新分片号。
type ShardRolledPayload struct {
	NewShardNo uint32 `json:"newShardNo"`
}

// CompactPayload reports compaction progress or completion on KindCapsuleCompactStart/Done.
// CompactPayload 在上下文压缩开始/完成事件上携带模型、档位与压缩前后 Token 数。
type CompactPayload struct {
	ModelID      string          `json:"modelId"`
	Effort       provider.Effort `json:"effort,omitempty"`
	TokensBefore int             `json:"tokensBefore,omitempty"`
	TokensAfter  int             `json:"tokensAfter,omitempty"`
}

// ErrorPayload carries a non-sensitive diagnostic error string and optional stable machine code on KindSystemError.
// ErrorPayload 在 KindSystemError 事件上携带错误摘要文本及可选的稳定机器错误码。
type ErrorPayload struct {
	NeedsReview     bool   `json:"needsReview,omitempty"`
	ContinueID      string `json:"continueId,omitempty"`
	PendingTurnID   string `json:"pendingTurnId,omitempty"`
	Code            string `json:"code,omitempty"`
	Message         string `json:"message"`
	ClientMessageID string `json:"clientMessageId,omitempty"`
	PendingRetry    bool   `json:"pendingRetry,omitempty"`
}

// NoticePayload carries a non-fatal informational notice on KindSystemNotice without altering session runState.
// NoticePayload 在 KindSystemNotice 事件上携带不改变会话运行状态的轻量提示信息。
type NoticePayload struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

//endregion -----------------------------------------------------------------
// region StreamBridge & SSE Wire Encoder -----------------------------------

// StreamBridge wraps one single-stream DataEmitter with a monotonic DataSequence for a single session.
// StreamBridge 将单流 DataEmitter 与会话单调序号器绑定，统一翻译 ModelData 与会话事件。
type StreamBridge struct {
	sid  core.SessionID
	seq  *core.DataSequence
	emit core.DataEmitter
}

// NewStreamBridge constructs a StreamBridge for sid; a nil emitter safely acts as a no-op sink.
// NewStreamBridge 构造单会话单流事件发射桥，emitter 为 nil 时安全降级为空消费端。
func NewStreamBridge(sid core.SessionID, seq *core.DataSequence, emit core.DataEmitter) *StreamBridge {
	if seq == nil {
		seq = core.NewDataSequence()
	}
	return &StreamBridge{
		sid:  sid,
		seq:  seq,
		emit: emit,
	}
}

// EmitEvent allocates the next DataSequence number and emits a validated DataWitty envelope.
// EmitEvent 分配下一个单调序号并将校验后的 DataWitty 信封推向单流消费端。
func (b *StreamBridge) EmitEvent(kind core.WittyKind, payload any) error {
	if b == nil || b.emit == nil {
		return nil
	}
	evt, err := b.seq.Next(kind, b.sid, payload)
	if err != nil {
		return err
	}
	return b.emit.Emit(context.Background(), evt)
}

// EmitModelData translates one provider.ModelData element directly into its canonical DomainModel DataWitty event.
// EmitModelData 将单条 provider.ModelData 一一映射为标准 DomainModel 域的 DataWitty 事件并推送。
func (b *StreamBridge) EmitModelData(d provider.ModelData) error {
	kind, ok := modelDataKindToWittyKind(d.Kind)
	if !ok {
		return nil
	}
	return b.EmitEvent(kind, d)
}

// EncodeSSE writes one DataWitty envelope in standard Server-Sent Events (SSE) framing.
// EncodeSSE 将单条 DataWitty 信封格式化为标准 SSE 帧（id / event / data）写入流中。
func EncodeSSE(w io.Writer, evt core.DataWitty) error {
	if err := core.DataWittyValidate(evt); err != nil {
		return err
	}
	raw, err := json.Marshal(evt)
	if err != nil {
		return fmt.Errorf("encode sse data: %w", err)
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: %s.%d\ndata: %s\n\n", evt.Seq, evt.Domain.String(), evt.Kind, raw)
	if err != nil {
		return fmt.Errorf("write sse frame: %w", err)
	}
	return nil
}

// modelDataKindToWittyKind maps provider.DataKind constants to core.KindModel* constants.
// modelDataKindToWittyKind 将 core/provider 的 DataKind 映射为 core 层的 KindModel* 事件号。
func modelDataKindToWittyKind(k provider.DataKind) (core.WittyKind, bool) {
	switch k {
	case provider.DataStarted:
		return core.KindModelStarted, true
	case provider.DataTextDelta:
		return core.KindModelTextDelta, true
	case provider.DataTextDone:
		return core.KindModelTextDone, true
	case provider.DataReasonDelta:
		return core.KindModelReasonDelta, true
	case provider.DataReasonDone:
		return core.KindModelReasonDone, true
	case provider.DataToolCallBegun:
		return core.KindModelToolBegun, true
	case provider.DataToolCallDone:
		return core.KindModelToolDone, true
	case provider.DataToolProgress:
		return core.KindModelToolProgress, true
	case provider.DataUsage:
		return core.KindModelUsage, true
	case provider.DataFinished:
		return core.KindModelFinished, true
	default:
		return 0, false
	}
}

//endregion -----------------------------------------------------------------

// FailureDetail reduces sensitive provider failures to a typed reason before UI and persistence.
// FailureDetail 在显示或持久化前将含敏感信息的上游错误收敛为类型原因。
func FailureDetail(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	code := "ERR_SESSION_RUNTIME"
	var pe *provider.Error
	if errors.As(err, &pe) {
		code = "ERR_" + strings.ToUpper(string(pe.Kind))
		if pe.Kind == provider.ErrAuth {
			return code, "authentication failed"
		}
	}
	if errors.Is(err, context.Canceled) {
		code = "ERR_TURN_CANCELLED"
	}
	detail := err.Error()
	lower := strings.ToLower(detail)
	for _, key := range []string{"authorization", "bearer ", "x-goog-api-key", "api_key", "api-key", "apikey", "access_token", "secret", "sk-", "aiza", "cookie", "?key="} {
		if strings.Contains(lower, key) {
			return code, code
		}
	}
	return code, detail
}
