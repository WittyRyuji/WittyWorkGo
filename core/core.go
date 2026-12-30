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
	DomainLibrary WittyDomain = 5
	DomainTool    WittyDomain = 6
	DomainMemory  WittyDomain = 7
	DomainFusion  WittyDomain = 8
	DomainCloud   WittyDomain = 9
	// DomainRouter identifies the Router event domain.
	// DomainRouter 标识 Router 事件域。
	DomainRouter WittyDomain = 30
	// DomainDrive identifies the Drive event domain.
	// DomainDrive 标识 Drive 事件域。
	DomainDrive WittyDomain = 31
	// DomainLattice identifies the Lattice event domain.
	// DomainLattice 标识 Lattice 事件域。
	DomainLattice WittyDomain = 32
	// DomainFileSystem identifies the FileSystem event domain.
	// DomainFileSystem 标识 FileSystem 事件域。
	DomainFileSystem WittyDomain = 33
	DomainPlan       WittyDomain = 64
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

	// KindHarnessStep reports a completed harness step.
	// KindHarnessStep 上报执行步骤完成。
	KindHarnessStep WittyKind = 4001
	// KindHarnessSteered reports injection of a queued instruction.
	// KindHarnessSteered 上报已注入排队引导。
	KindHarnessSteered WittyKind = 4002
	// KindHarnessStopped reports the end of a logical turn.
	// KindHarnessStopped 上报逻辑回合终止。
	KindHarnessStopped WittyKind = 4003
	// KindHarnessRetry reports the start of retry backoff.
	// KindHarnessRetry 上报进入重试等待。
	KindHarnessRetry WittyKind = 4004
	// KindHarnessRetryResumed reports a retry leaving backoff.
	// KindHarnessRetryResumed 上报重试等待结束并恢复请求。
	KindHarnessRetryResumed WittyKind = 4005
	// KindHarnessRetryExhausted reports depletion of the retry budget.
	// KindHarnessRetryExhausted 上报重试次数耗尽。
	KindHarnessRetryExhausted WittyKind = 4006
	// KindHarnessFinalizing reports entry into tool-free wrap-up.
	// KindHarnessFinalizing 上报进入禁用工具的收尾阶段。
	KindHarnessFinalizing WittyKind = 4007
	// KindHarnessCallValidated reports successful argument validation.
	// KindHarnessCallValidated 上报调用参数校验通过。
	KindHarnessCallValidated WittyKind = 4101
	// KindHarnessResourceWaiting reports a call blocked on a resource.
	// KindHarnessResourceWaiting 上报调用正在等待资源。
	KindHarnessResourceWaiting WittyKind = 4102
	// KindHarnessResourceReady reports verified resources before dispatch.
	// KindHarnessResourceReady 上报派发前资源就绪。
	KindHarnessResourceReady WittyKind = 4103
	// KindHarnessDispatched reports delivery to the tool executor.
	// KindHarnessDispatched 上报调用已交付执行器。
	KindHarnessDispatched WittyKind = 4104
	// KindHarnessNotDispatched reports a call that did not start.
	// KindHarnessNotDispatched 上报调用未实际派发。
	KindHarnessNotDispatched WittyKind = 4105
	// KindHarnessResultPaired reports a terminal result matched to its call.
	// KindHarnessResultPaired 上报终态结果与调用完成配对。
	KindHarnessResultPaired WittyKind = 4106
	// KindHarnessQuestion reports a pending user question.
	// KindHarnessQuestion 上报等待用户回答。
	KindHarnessQuestion WittyKind = 4201
	// KindHarnessAnswered reports a matching user answer.
	// KindHarnessAnswered 上报已接收匹配的用户回答。
	KindHarnessAnswered WittyKind = 4202
	// KindHarnessQuestionCancelled reports cancellation of a question.
	// KindHarnessQuestionCancelled 上报提问已取消。
	KindHarnessQuestionCancelled WittyKind = 4203
	// KindHarnessPermissionRequested reports a tool awaiting approval.
	// KindHarnessPermissionRequested 上报工具等待审批。
	KindHarnessPermissionRequested WittyKind = 4204
	// KindHarnessPermissionGranted reports approval of a tool request.
	// KindHarnessPermissionGranted 上报工具审批通过。
	KindHarnessPermissionGranted WittyKind = 4205
	// KindHarnessPermissionDenied reports denial of a tool request.
	// KindHarnessPermissionDenied 上报工具审批拒绝。
	KindHarnessPermissionDenied WittyKind = 4206
	// KindHarnessCompactRequested reports a one-time compaction prompt.
	// KindHarnessCompactRequested 上报等待单次压缩授权。
	KindHarnessCompactRequested WittyKind = 4207
	// KindHarnessCompactGranted reports one-time compaction consent.
	// KindHarnessCompactGranted 上报单次压缩授权通过。
	KindHarnessCompactGranted WittyKind = 4208
	// KindHarnessCompactDenied reports declined compaction consent.
	// KindHarnessCompactDenied 上报用户拒绝本次压缩。
	KindHarnessCompactDenied WittyKind = 4209
	// KindLibraryFree reports a resource becoming unowned.
	// KindLibraryFree 上报资源进入无主状态。
	KindLibraryFree WittyKind = 5001
	// KindLibraryAcquired reports a turn acquiring ownership.
	// KindLibraryAcquired 上报回合取得所有权。
	KindLibraryAcquired WittyKind = 5002
	// KindLibraryReleased reports a turn relinquishing ownership.
	// KindLibraryReleased 上报回合归还所有权。
	KindLibraryReleased WittyKind = 5003
	// KindLibraryExclusiveAcquired reports an exclusive scope grant.
	// KindLibraryExclusiveAcquired 上报取得范围独占。
	KindLibraryExclusiveAcquired WittyKind = 5004
	// KindLibraryScopeReduced reports conversion to confirmed file ownership.
	// KindLibraryScopeReduced 上报独占范围收缩为已确认的文件所有权。
	KindLibraryScopeReduced WittyKind = 5005
	// KindLibraryExclusiveReleased reports release of exclusive scope.
	// KindLibraryExclusiveReleased 上报释放范围独占。
	KindLibraryExclusiveReleased WittyKind = 5006
	// KindLibraryRequested reports arrival of an access request.
	// KindLibraryRequested 上报收到访问请求。
	KindLibraryRequested WittyKind = 5101
	// KindLibraryQueued reports insertion into the waiting queue.
	// KindLibraryQueued 上报请求进入等待队列。
	KindLibraryQueued WittyKind = 5102
	// KindLibraryAwakened reports resumption of a queued request.
	// KindLibraryAwakened 上报排队请求被唤醒。
	KindLibraryAwakened WittyKind = 5103
	// KindLibraryGranted reports a new temporary grant.
	// KindLibraryGranted 上报签发临时借用许可。
	KindLibraryGranted WittyKind = 5104
	// KindLibraryReturned reports completion of a temporary borrow.
	// KindLibraryReturned 上报归还临时借用许可。
	KindLibraryReturned WittyKind = 5105
	// KindLibraryDenied reports refusal of an access request.
	// KindLibraryDenied 上报拒绝资源访问。
	KindLibraryDenied WittyKind = 5106
	// KindLibraryCancelled reports removal of a cancelled request.
	// KindLibraryCancelled 上报取消并移除请求。
	KindLibraryCancelled WittyKind = 5107
	// KindLibraryTimedOut reports expiration of a wait deadline.
	// KindLibraryTimedOut 上报等待请求超时。
	KindLibraryTimedOut WittyKind = 5108
	// KindLibraryRevoked reports revocation of a stale grant.
	// KindLibraryRevoked 上报撤销失效许可。
	KindLibraryRevoked WittyKind = 5109
	// KindLibraryVersionValidated reports a successful version check.
	// KindLibraryVersionValidated 上报版本校验通过。
	KindLibraryVersionValidated WittyKind = 5201
	// KindLibraryVersionInvalidated reports invalidation of an old baseline.
	// KindLibraryVersionInvalidated 上报旧版本基线失效。
	KindLibraryVersionInvalidated WittyKind = 5202
	// KindLibraryCreated reports creation of a file.
	// KindLibraryCreated 上报创建文件。
	KindLibraryCreated WittyKind = 5203
	// KindLibraryModified reports a file content change.
	// KindLibraryModified 上报修改文件内容。
	KindLibraryModified WittyKind = 5204
	// KindLibraryDeleted reports removal of a file.
	// KindLibraryDeleted 上报删除文件。
	KindLibraryDeleted WittyKind = 5205
	// KindLibraryMoved reports a file rename or move.
	// KindLibraryMoved 上报重命名或移动文件。
	KindLibraryMoved WittyKind = 5206
	// KindLibraryModeChanged reports a meaningful file mode change.
	// KindLibraryModeChanged 上报修改文件有效属性。
	KindLibraryModeChanged WittyKind = 5207
	// KindLibraryChangeRecorded reports durable storage of execution evidence.
	// KindLibraryChangeRecorded 上报变更证据已持久化。
	KindLibraryChangeRecorded WittyKind = 5208
	// KindLibraryVersionConflict reports a conflicting file version.
	// KindLibraryVersionConflict 上报文件版本冲突。
	KindLibraryVersionConflict WittyKind = 5301
	// KindLibraryScopeConflict reports a conflicting resource scope.
	// KindLibraryScopeConflict 上报资源范围冲突。
	KindLibraryScopeConflict WittyKind = 5302
	// KindLibraryDeadlock reports rejection of a cyclic wait.
	// KindLibraryDeadlock 上报拒绝导致循环等待的请求。
	KindLibraryDeadlock WittyKind = 5303
	// KindLibraryPendingReview reports an uncertain scope protected from writes.
	// KindLibraryPendingReview 上报存疑范围进入写保护。
	KindLibraryPendingReview WittyKind = 5304
	// KindLibraryReconciled reports establishment of a new verified baseline.
	// KindLibraryReconciled 上报建立新的已核对基线。
	KindLibraryReconciled WittyKind = 5305
	// KindLibraryInterrupted reports an interrupted execution.
	// KindLibraryInterrupted 上报执行活动中断。
	KindLibraryInterrupted WittyKind = 5306
	// KindLibraryRecovering reports the start of recovery.
	// KindLibraryRecovering 上报开始恢复。
	KindLibraryRecovering WittyKind = 5307
	// KindLibraryRecovered reports successful recovery.
	// KindLibraryRecovered 上报恢复完成。
	KindLibraryRecovered WittyKind = 5308
	// KindLibraryRecoveryFailed reports incomplete recovery.
	// KindLibraryRecoveryFailed 上报恢复失败。
	KindLibraryRecoveryFailed WittyKind = 5309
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

// WittyKindToGroup preserves the full functional prefix, including extension domains.
// WittyKindToGroup 保留包含扩展业务域的完整百位功能前缀。
func WittyKindToGroup(k WittyKind) uint16 { return uint16(k) / 100 }

// AgentID names an independent actor within its session.
// AgentID 标识会话内部的独立执行者。
type AgentID string

// TurnID survives step boundaries and resumption of a logical turn.
// TurnID 在步骤边界及同一逻辑回合恢复后保持稳定。
type TurnID string

// AgentRef fences one execution attempt of a logical agent turn.
// AgentRef 通过执行代次隔离同一逻辑回合的新旧执行者。
type AgentRef struct {
	SessionID SessionID `json:"sid"`
	AgentID   AgentID   `json:"agentId"`
	TurnID    TurnID    `json:"turnId"`
	Epoch     uint64    `json:"epoch"`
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
	case DomainLibrary:
		return "library"
	case DomainTool:
		return "tool"
	case DomainMemory:
		return "memory"
	case DomainFusion:
		return "fusion"
	case DomainCloud:
		return "cloud"
	case DomainRouter:
		return "router"
	case DomainDrive:
		return "drive"
	case DomainLattice:
		return "lattice"
	case DomainFileSystem:
		return "filesystem"
	case DomainPlan:
		return "plan"
	default:
		return fmt.Sprintf("domain_%d", d)
	}
}

//endregion -----------------------------------------------------------------

// Resource coordination events keep the complete hundreds prefix.
// 资源协调事件保留完整百位前缀。
const (
	// KindRouterDecision records a routing decision.
	// KindRouterDecision 记录路由决定。
	KindRouterDecision WittyKind = 30001
	// KindRouterBlocked reports a blocked dispatch.
	// KindRouterBlocked 报告派发阻塞。
	KindRouterBlocked WittyKind = 30101
	// KindRouterResumed resumes a confirmed turn.
	// KindRouterResumed 从可靠位置恢复回合。
	KindRouterResumed WittyKind = 30201
	// KindDriveObserved publishes a verified revision.
	// KindDriveObserved 发布可信版本。
	KindDriveObserved WittyKind = 31001
	// KindDriveReused reports an authorized result hit.
	// KindDriveReused 报告已授权结果复用。
	KindDriveReused WittyKind = 31101
	// KindDriveInvalidated retires stale dependencies.
	// KindDriveInvalidated 淘汰过期依赖。
	KindDriveInvalidated WittyKind = 31201
	// KindLatticeResident reports a residency change.
	// KindLatticeResident 报告驻留量变化。
	KindLatticeResident WittyKind = 32001
	// KindLatticeFlushed acknowledges a step flush.
	// KindLatticeFlushed 确认步骤写回。
	KindLatticeFlushed WittyKind = 32101
	// KindLatticePressure announces memory pressure changes.
	// KindLatticePressure 通知压力变化。
	KindLatticePressure WittyKind = 32201
	// KindFileSystemObserved reports a file observation.
	// KindFileSystemObserved 报告文件观测。
	KindFileSystemObserved WittyKind = 33001
	// KindFileSystemDraining announces queue draining.
	// KindFileSystemDraining 通知队列排空。
	KindFileSystemDraining WittyKind = 33101
	// KindFileSystemFailed reports an IO failure.
	// KindFileSystemFailed 报告读写故障。
	KindFileSystemFailed WittyKind = 33201
)

// WittyKindParse checks the original wire integer before conversion to uint16.
// WittyKindParse 转为无符号十六位前检查外部事件编号。
func WittyKindParse(v int) (WittyKind, error) {
	if v <= 0 || v > 65535 {
		return 0, ErrInvalidKind
	}
	k := WittyKind(v)
	return k, WittyKindValidate(k)
}
