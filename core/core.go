/*
    WITTYCODE APPLICATION

	Layer 0 kernel header: WittyDomain, WittyKind, DataEmitter, and sentinel errors

    File    : core/core.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:10
	Note	: Pure Go stdlib kernel contract shared across all Layer 1-4 packages with zero circular imports.
*/

package core

import (
	"context"
	"errors"
	"fmt"
)

// region Constants & Sentinel Errors ---------------------------------------

// WittyDomain identifies the top-level architectural domain of a DataWitty event (hard cap 0..64).
// WittyDomain 标识 DataWitty 事件所属的顶层业务域（硬上限 0..64）。
type WittyDomain uint8

// WittyKind identifies a concrete event kind allocated inside its owning WittyDomain (1,000 slots/domain).
// WittyKind 标识单个具体事件类型号，按每域 1,000 个槽位顺序分配。
type WittyKind uint16

const (
	// MaxWittyDomain is the maximum valid WittyDomain index (extension/plan domains allocate downward from 64).
	// MaxWittyDomain 是合法 WittyDomain 的最大索引值（扩展/计划域从 64 向下分配）。
	MaxWittyDomain WittyDomain = 64

	// WittyDomainSlotSize is the fixed WittyKind slot width assigned to each domain.
	// WittyDomainSlotSize 是每个业务域固定拥有的 WittyKind 槽位宽度（1,000）。
	WittyDomainSlotSize uint16 = 1000
)

// Canonical WittyDomain registry locked across Phases 1-8.
// 跨越 Phase 1-8 锁定的标准 WittyDomain 业务域注册表。
const (
	DomainSystem  WittyDomain = 0
	DomainModel   WittyDomain = 1
	DomainSession WittyDomain = 2
	DomainCapsule WittyDomain = 3
	DomainHarness WittyDomain = 4
	DomainTool    WittyDomain = 5
	DomainMemory  WittyDomain = 6
	DomainFusion  WittyDomain = 7
	DomainCloud   WittyDomain = 8
	DomainPlan    WittyDomain = 64
)

// Phase 2 registered WittyKind constants across System (0-999), Model (1000-1999), Session (2000-2999), and Capsule (3000-3999).
// Phase 2 在 System、Model、Session 与 Capsule 四个域内注册的标准事件类型常量。
const (
	// KindSystemError carries a domain-neutral error notification on the event stream.
	// KindSystemError 在事件流上传递系统级错误通知。
	KindSystemError WittyKind = 1
	// KindSystemNotice carries a non-fatal system status notice.
	// KindSystemNotice 传递非致命的系统状态提示。
	KindSystemNotice WittyKind = 2

	// KindModelStarted confirms the upstream model accepted the request.
	// KindModelStarted 确认上游模型已接收请求（断流后不再盲目重发）。
	KindModelStarted WittyKind = 1001
	// KindModelTextDelta delivers an incremental assistant text fragment.
	// KindModelTextDelta 传递助手回复的增量文本片段。
	KindModelTextDelta WittyKind = 1002
	// KindModelTextDone marks completion of one assistant text block.
	// KindModelTextDone 标记一段完整助手文本块结束。
	KindModelTextDone WittyKind = 1003
	// KindModelReasonDelta delivers an incremental reasoning summary fragment.
	// KindModelReasonDelta 传递思考过程的增量摘要片段。
	KindModelReasonDelta WittyKind = 1004
	// KindModelReasonDone marks completion of one reasoning block.
	// KindModelReasonDone 标记一段思考块结束。
	KindModelReasonDone WittyKind = 1005
	// KindModelToolBegun signals the model started emitting a tool call.
	// KindModelToolBegun 表示模型开始发起工具调用。
	KindModelToolBegun WittyKind = 1006
	// KindModelToolDone delivers a completed tool call request.
	// KindModelToolDone 交付参数完整的工具调用请求。
	KindModelToolDone WittyKind = 1007
	// KindModelToolProgress reports external ACP tool execution progress.
	// KindModelToolProgress 上报外部 ACP 工具执行进度。
	KindModelToolProgress WittyKind = 1008
	// KindModelUsage delivers token usage metrics for the current turn.
	// KindModelUsage 交付当前回合的 Token 用量指标。
	KindModelUsage WittyKind = 1009
	// KindModelFinished marks terminal completion of one model inference stream.
	// KindModelFinished 标记单次模型推理流正常结束。
	KindModelFinished WittyKind = 1010

	// KindSessionCreated indicates a new session was created and indexed.
	// KindSessionCreated 表示新会话已创建并写入目录索引。
	KindSessionCreated WittyKind = 2001
	// KindSessionOpened indicates a session was hydrated and attached to runtime.
	// KindSessionOpened 表示会话已完成加载并挂载到运行时。
	KindSessionOpened WittyKind = 2002
	// KindSessionState reports a session runtime state transition.
	// KindSessionState 上报会话运行时状态机跃迁。
	KindSessionState WittyKind = 2003
	// KindSessionTurnStart marks the beginning of a user-initiated turn.
	// KindSessionTurnStart 标记一次用户发起回合的开始。
	KindSessionTurnStart WittyKind = 2004
	// KindSessionTurnDone marks completion and durable commit of a turn.
	// KindSessionTurnDone 标记回合完成并已可靠落盘。
	KindSessionTurnDone WittyKind = 2005
	// KindSessionSwitched indicates a lazy A->B model switch took effect on Send.
	// KindSessionSwitched 表示发送时懒触发的 A->B 跨模型切换已生效。
	KindSessionSwitched WittyKind = 2006
	// KindSessionTitled indicates the session display title changed.
	// KindSessionTitled 表示会话展示标题已更新。
	KindSessionTitled WittyKind = 2007
	// KindSessionWindow delivers a hydrated 3-turn UI window or historical page.
	// KindSessionWindow 交付最新 3 轮界面渲染窗口或历史翻页结果。
	KindSessionWindow WittyKind = 2008

	// KindCapsuleShardRolled indicates context.XXXX.jsonl rolled to the next shard.
	// KindCapsuleShardRolled 表示上下文分片已滚动到下一个 0-based 分片文件。
	KindCapsuleShardRolled WittyKind = 3001
	// KindCapsuleMasked indicates old tool outputs were masked to reclaim context room.
	// KindCapsuleMasked 表示旧工具输出已被轻量掩码以释放上下文空间。
	KindCapsuleMasked WittyKind = 3002
	// KindCapsuleCompactStart indicates context compaction has started.
	// KindCapsuleCompactStart 表示上下文压缩流程开始。
	KindCapsuleCompactStart WittyKind = 3003
	// KindCapsuleCompactDone indicates context compaction committed a new active snapshot.
	// KindCapsuleCompactDone 表示上下文压缩已完成并提交新活跃快照。
	KindCapsuleCompactDone WittyKind = 3004
	// KindCapsuleRecalled indicates on-demand verbatim recall served excerpts from shards.
	// KindCapsuleRecalled 表示按需回溯已从历史分片检索并交付原文摘录。
	KindCapsuleRecalled WittyKind = 3005
	// KindCapsulePruned indicates bulky historical tool bodies were pruned while keeping receipts.
	// KindCapsulePruned 表示历史冗余工具正文已裁剪且最小回执完整保留。
	KindCapsulePruned WittyKind = 3006
	// KindCapsuleCompactProgress reports saved segments, backoff and pauses.
	// KindCapsuleCompactProgress 上报已保存的分段、退避和暂停。
	KindCapsuleCompactProgress WittyKind = 3007
)

var (
	// ErrInvalidDomain indicates a WittyDomain value outside 0..64.
	// ErrInvalidDomain 表示 WittyDomain 值超出 0..64 合法范围。
	ErrInvalidDomain = errors.New("invalid witty domain")

	// ErrInvalidKind indicates a WittyKind outside the allocated domain range or zero.
	// ErrInvalidKind 表示 WittyKind 为 0 或超出已分配业务域槽位范围。
	ErrInvalidKind = errors.New("invalid witty kind")

	// ErrInvalidEnvelope indicates a DataWitty envelope failed structural or domain/kind consistency validation.
	// ErrInvalidEnvelope 表示 DataWitty 事件信封未通过结构或域/类型一致性校验。
	ErrInvalidEnvelope = errors.New("invalid witty data envelope")

	// ErrInvalidID indicates a malformed SessionID, ProjectID, WorkspaceID, MemoryID, or UserID.
	// ErrInvalidID 表示强类型标识（会话/项目/工作区/记忆/用户 ID）格式不合法。
	ErrInvalidID = errors.New("invalid witty identifier")

	// ErrInvalidDay indicates a malformed YYMMDD or YYYYMMDD date bucket identifier.
	// ErrInvalidDay 表示 YYMMDD 或 YYYYMMDD 日期分桶字符串格式或日历日期非法。
	ErrInvalidDay = errors.New("invalid date bucket")

	// ErrInvalidPath indicates an empty or unsafe DataLocal root or derived path.
	// ErrInvalidPath 表示 DataLocal 根目录为空或派生路径存在越界风险。
	ErrInvalidPath = errors.New("invalid data local path")

	// ErrInvalidSettings indicates corrupt or invalid settings/workspace/project metadata JSON.
	// ErrInvalidSettings 表示配置文件、工作区文件或项目元数据 JSON 非法。
	ErrInvalidSettings = errors.New("invalid settings document")
)

//endregion -----------------------------------------------------------------
// region Interfaces & Function Adapters ------------------------------------

// DataEmitter is the single-stream sink receiving ordered DataWitty envelopes.
// DataEmitter 是接收有序 DataWitty 事件信封的单流消费接口。
type DataEmitter interface {
	Emit(ctx context.Context, evt DataWitty) error
}

// DataEmitterFunc adapts a plain function to satisfy DataEmitter.
// DataEmitterFunc 将普通函数适配为 DataEmitter 接口实现。
type DataEmitterFunc func(ctx context.Context, evt DataWitty) error

// Emit invokes the wrapped emitter function.
// Emit 调用被包装的事件发射函数。
func (f DataEmitterFunc) Emit(ctx context.Context, evt DataWitty) error {
	if f == nil {
		return nil
	}
	return f(ctx, evt)
}

//endregion -----------------------------------------------------------------
// region Value Helpers (<Type><Action>) ------------------------------------

// WittyDomainValidate verifies that d falls within the locked 0..64 WittyDomain cap.
// WittyDomainValidate 校验业务域 d 是否位于 0..64 锁定硬上限内。
func WittyDomainValidate(d WittyDomain) error {
	if d > MaxWittyDomain {
		return fmt.Errorf("%w: %d", ErrInvalidDomain, d)
	}
	return nil
}

// WittyKindToDomain computes the owning WittyDomain for event kind k (k / 1000).
// WittyKindToDomain 按每域 1,000 槽位规则计算事件类型 k 所属的 WittyDomain。
func WittyKindToDomain(k WittyKind) WittyDomain {
	return WittyDomain(uint16(k) / WittyDomainSlotSize)
}

// WittyKindValidate verifies that k is non-zero and maps to a valid WittyDomain (0..64).
// WittyKindValidate 校验事件类型 k 非零且映射到合法的 0..64 业务域。
func WittyKindValidate(k WittyKind) error {
	if k == 0 {
		return fmt.Errorf("%w: zero kind", ErrInvalidKind)
	}
	domain := WittyKindToDomain(k)
	if err := WittyDomainValidate(domain); err != nil {
		return fmt.Errorf("%w: %d (%v)", ErrInvalidKind, k, err)
	}
	return nil
}

// String returns the canonical lowercase name of a known WittyDomain.
// String 返回已知 WittyDomain 的标准小写名称。
func (d WittyDomain) String() string {
	switch d {
	case DomainSystem:
		return "system"
	case DomainModel:
		return "model"
	case DomainSession:
		return "session"
	case DomainCapsule:
		return "capsule"
	case DomainHarness:
		return "harness"
	case DomainTool:
		return "tool"
	case DomainMemory:
		return "memory"
	case DomainFusion:
		return "fusion"
	case DomainCloud:
		return "cloud"
	case DomainPlan:
		return "plan"
	default:
		return fmt.Sprintf("domain_%d", d)
	}
}

//endregion -----------------------------------------------------------------
