// Package router reduces per-turn events and dispatches actions to independent ports.
// Package router 归约每个回合的事件并向平级能力直接派发动作。
package router

import (
	"context"
	"errors"
	"time"
	"wittycode/core"
	"wittycode/core/library"
	"wittycode/core/provider"
	"wittycode/core/tool"
)

// Host supplies only session identity, event delivery and local execution evidence.
// Host 仅提供执行身份、事件投递和本机执行证据。
type Host interface {
	ID() core.SessionID
	Resources() *library.Library
	Publish(core.DataEmitter, core.WittyKind, any) error
	OpenLog(uint32, int, provider.ToolCall, string, core.DataEmitter) (func(string, []byte) error, func(string, *int, string) (provider.ToolResult, error), error)
}

// region Agent routing -----------------------------------------------------

// AgentPhase identifies the agent execution phase.
// AgentPhase 标识执行者运行阶段。
type AgentPhase string

const (
	// Ready waits for the host to start a new logical turn.
	// Ready 等待宿主启动逻辑回合。
	Ready AgentPhase = "ready"
	// Preparing verifies the budget before any model request.
	// Preparing 在请求模型前核对预算。
	Preparing AgentPhase = "preparing"
	// AwaitingCompactConsent binds one prompt to a specific compression attempt.
	// AwaitingCompactConsent 将一次性确认绑定到指定压缩尝试。
	AwaitingCompactConsent AgentPhase = "awaiting_compact_consent"
	// Compacting awaits the session's summary operation.
	// Compacting 等待会话层完成摘要。
	Compacting AgentPhase = "compacting"
	// CompactPaused preserves the checkpoint without automatic dispatch.
	// CompactPaused 保留断点并暂停自动派发。
	CompactPaused AgentPhase = "compact_paused"
	// Requesting receives the current inference response.
	// Requesting 等待当前推理结果。
	Requesting AgentPhase = "requesting"
	// AwaitingUserAnswer suspends only the agent asking a question.
	// AwaitingUserAnswer 只暂停发起提问的执行者。
	AwaitingUserAnswer AgentPhase = "awaiting_user_answer"
	// Dispatching allows independent calls to progress concurrently.
	// Dispatching 允许无依赖的工具调用并行推进。
	Dispatching AgentPhase = "dispatching"
	// StepBoundary requires one result for every issued call.
	// StepBoundary 核实每个调用均已配对。
	StepBoundary AgentPhase = "step_boundary"
	// RetryWaiting accepts a retry timer or cancellation.
	// RetryWaiting 等待重试计时结束或取消。
	RetryWaiting AgentPhase = "retry_waiting"
	// Finalizing permits one final request without tools.
	// Finalizing 仅允许一次禁用工具的收尾请求。
	Finalizing AgentPhase = "finalizing"
	// Stopping waits for safe cleanup after a stop request.
	// Stopping 停止后等待安全回收。
	Stopping AgentPhase = "stopping"
	// Completed terminates normal execution and soft stops.
	// Completed 标识正常结束或软停后的终态。
	Completed AgentPhase = "completed"
	// Failed terminates an unrecoverable attempt.
	// Failed 标识不可恢复的失败终态。
	Failed AgentPhase = "failed"
	// Cancelled prevents resumption of a cancelled attempt.
	// Cancelled 禁止恢复已取消的尝试。
	Cancelled AgentPhase = "cancelled"
)

// CallPhase identifies the individual call phase.
// CallPhase 标识单个调用阶段。
type CallPhase string

const (
	// Validating checks a parsed call before resource admission.
	// Validating 在资源准入前校验类型化调用。
	Validating CallPhase = "validating"
	// AwaitingPermission suspends this call pending approval.
	// AwaitingPermission 暂停本次调用等待审批。
	AwaitingPermission CallPhase = "awaiting_permission"
	// ResourceCheck requests a host-issued resource grant.
	// ResourceCheck 申请由宿主签发的资源许可。
	ResourceCheck CallPhase = "resource_check"
	// AwaitingResource holds no executor while blocked by conflicting access.
	// AwaitingResource 资源冲突时不占用执行器。
	AwaitingResource CallPhase = "awaiting_resource"
	// Executing identifies a call handed to the controlled executor.
	// Executing 调用已交付受控执行器。
	Executing CallPhase = "executing"
	// Reconciling retains the grant through the final change check.
	// Reconciling 保留许可直至核对修改完成。
	Reconciling CallPhase = "reconciling"
	// Terminal prevents duplicate result pairing.
	// Terminal 禁止重复配对回执。
	Terminal CallPhase = "terminal"
)

// Signal identifies the host input to the deterministic reducer.
// Signal 标识宿主传入状态机的信号。
type Signal string

const (
	// Begin enters the first budget check.
	// Begin 进入首次预算检查。
	Begin Signal = "begin"
	// BudgetReady confirms that the next request fits.
	// BudgetReady 确认下一次请求未超限。
	BudgetReady Signal = "budget_ready"
	// NeedCompact requests automatic history compression.
	// NeedCompact 请求自动压缩历史。
	NeedCompact Signal = "need_compact"
	// NeedConsent requires one-time history compression approval.
	// NeedConsent 请求本次压缩授权。
	NeedConsent Signal = "need_consent"
	// ConsentGranted resumes only the approved compression.
	// ConsentGranted 仅恢复获批的本次压缩。
	ConsentGranted Signal = "consent_granted"
	// ConsentDenied returns the request to its author.
	// ConsentDenied 将未获授权的请求退回输入框。
	ConsentDenied Signal = "consent_denied"
	// InputOversize rejects input that cannot fit even without history.
	// InputOversize 退回移除历史后仍超限的输入。
	InputOversize Signal = "input_oversize"
	// NoSafeCut prevents repeated attempts at an unsafe split.
	// NoSafeCut 没有安全切点时防止重复尝试。
	NoSafeCut Signal = "no_safe_cut"
	// CompactDone requires a new budget check on the candidate.
	// CompactDone 要求对候选摘要复核预算。
	CompactDone Signal = "compact_done"
	// CompactHalted records a resumable interruption.
	// CompactHalted 标记可恢复的中断。
	CompactHalted Signal = "compact_halted"
	// Resume explicitly continues from the saved checkpoint.
	// Resume 从断点显式恢复。
	Resume Signal = "resume"
	// AskUser binds a question to its interaction identity.
	// AskUser 绑定提问与交互身份。
	AskUser Signal = "ask_user"
	// Answer resolves a specific pending question.
	// Answer 回答对应的待处理问题。
	Answer Signal = "answer"
	// Dismiss closes a question without a fabricated answer.
	// Dismiss 关闭问题且不伪造答案。
	Dismiss Signal = "dismiss"
	// Response ends one model response with ordered calls or text.
	// Response 以有序调用或正文结束本次模型响应。
	Response Signal = "response"
	// RequestFailed supplies retryability and stream progress.
	// RequestFailed 提供错误的可重试性及已接收内容状态。
	RequestFailed Signal = "request_failed"
	// RetryDue reports expiration of the retry delay.
	// RetryDue 表示重试等待结束。
	RetryDue Signal = "retry_due"
	// CallValid confirms argument validation before resource access.
	// CallValid 确认资源申请前的参数校验已通过。
	CallValid Signal = "call_valid"
	// CallInvalid prevents execution of invalid arguments.
	// CallInvalid 禁止执行非法参数。
	CallInvalid Signal = "call_invalid"
	// AskPermission opens an approval for one specific call.
	// AskPermission 为指定调用发起审批。
	AskPermission Signal = "ask_permission"
	// PermissionYes permits the call to seek a resource grant.
	// PermissionYes 允许调用继续申请资源。
	PermissionYes Signal = "permission_yes"
	// PermissionNo pairs a refusal without starting the tool.
	// PermissionNo 未启动工具时配对审批拒绝回执。
	PermissionNo Signal = "permission_no"
	// ResourceBlocked records a queued resource request.
	// ResourceBlocked 记录已排队的资源申请。
	ResourceBlocked Signal = "resource_blocked"
	// Admitted supplies the validated grant required for execution.
	// Admitted 提供执行前已验证的许可。
	Admitted Signal = "admitted"
	// Refused marks a call rejected before execution.
	// Refused 标记执行前被拒绝的调用。
	Refused Signal = "refused"
	// Exited starts post-execution reconciliation.
	// Exited 进程退出后开始核对变更。
	Exited Signal = "exited"
	// Paired closes one invocation after its final receipt.
	// Paired 终态回执配对后关闭本次调用。
	Paired Signal = "paired"
	// Advance evaluates stop conditions at the step boundary.
	// Advance 在步骤边界检查停止条件。
	Advance Signal = "advance"
	// Stop requests cancellation without assuming cleanup has completed.
	// Stop 请求停止并等待实际清理。
	Stop Signal = "stop"
	// Drained confirms that in-flight operations have settled.
	// Drained 确认在途操作全部收口。
	Drained Signal = "drained"
)

// Effect identifies the requested host action.
// Effect 标识请求宿主执行的操作。
type Effect string

const (
	// CheckBudget asks the session to project and measure input.
	// CheckBudget 要求会话层投影并计算输入。
	CheckBudget Effect = "check_budget"
	// SendModel requests inference from the driving loop.
	// SendModel 要求驱动循环发起推理。
	SendModel Effect = "send_model"
	// StartCompact delegates compression to the session.
	// StartCompact 将压缩交给会话层。
	StartCompact Effect = "start_compact"
	// ReturnInput restores an unsent user request.
	// ReturnInput 恢复未发送的用户输入。
	ReturnInput Effect = "return_input"
	// WaitReply waits for the matching interaction identity.
	// WaitReply 等待匹配交互身份的答复。
	WaitReply Effect = "wait_reply"
	// WaitDelay delegates a cancellable timer to the host.
	// WaitDelay 交由宿主等待可取消计时器。
	WaitDelay Effect = "wait_delay"
	// CheckCall requests per-invocation argument validation.
	// CheckCall 请求逐项校验调用参数。
	CheckCall Effect = "check_call"
	// AcquireResources enters resource admission after permissions.
	// AcquireResources 权限通过后进入资源准入。
	AcquireResources Effect = "acquire_resources"
	// RunTool starts a call with a verified grant.
	// RunTool 使用已验证许可启动工具。
	RunTool Effect = "run_tool"
	// ReconcileChanges submits observed writes before pairing the result.
	// ReconcileChanges 配对结果前提交观测到的修改。
	ReconcileChanges Effect = "reconcile_changes"
	// PairResult synthesizes a terminal result for an unpaired invocation.
	// PairResult 为未配对调用生成终态回执。
	PairResult Effect = "pair_result"
	// CommitStep asks the host to checkpoint the completed step.
	// CommitStep 请求宿主保存已完成的步骤。
	CommitStep Effect = "commit_step"
	// FinishOnce requests a single tool-free final response.
	// FinishOnce 请求一次无工具的收尾响应。
	FinishOnce Effect = "finish_once"
	// StopWork cancels outstanding execution and waiters.
	// StopWork 取消在途执行与排队请求。
	StopWork Effect = "stop_work"
	// ReleaseTurn returns all ownership for a settled turn.
	// ReleaseTurn 归还已结束回合的全部归属。
	ReleaseTurn Effect = "release_turn"
	// Observe publishes a transition with no additional work.
	// Observe 仅发布转移结果。
	Observe Effect = "observe"
)

// Limits carries policy inputs. A zero retry or step limit disables that policy.
// Limits 保存外部策略，零重试次数和零步数上限分别关闭相应策略。
type Limits struct {
	MaxSteps, Retries, Invalid, WarnRepeat, StopRepeat, OutputPercent int
	Interval, RetryAfterCap                                           time.Duration
}

// CallState keeps request identity separate from provider and resource identifiers.
// CallState 分离请求、模型调用和资源许可身份。
type CallState struct {
	Index, CallID, Tool, Signature string
	Phase                          CallPhase
	RequestID                      library.RequestID
	GrantID                        library.BorrowID
	Executed, Invalid              bool
}

// AgentState holds all inputs required to replay a turn without host access.
// AgentState 保存脱离宿主重放回合所需的全部状态。
type AgentState struct {
	Agent                                   core.AgentRef
	Phase                                   AgentPhase
	Sequence                                uint64
	Step, Retries, Empty, Invalid, Repeated int
	LastCall, Pending, StopReason           string
	Calls                                   []CallState
	Limits                                  Limits
}

// Event binds each input to one execution epoch and sequence number.
// Event 将每次输入绑定到指定执行代次与顺序号。
type Event struct {
	Agent                                                     core.AgentRef
	Sequence                                                  uint64
	Signal                                                    Signal
	ID, Index                                                 string
	Calls                                                     []CallState
	HasContent, Retryable, HasSteer, SwitchModel, CanFinalize bool
	OutputPercent                                             int
	RetryAfter                                                time.Duration
	GrantID                                                   library.BorrowID
}

// Action carries an effect and an optional numbered transition for the host.
// Action 携带宿主动作及可选的独立事件号。
type Action struct {
	Effect Effect         `json:"effect"`
	Kind   core.WittyKind `json:"kind"`
	Index  string         `json:"index"`
	ID     string         `json:"id"`
	Reason string         `json:"reason"`
	Delay  time.Duration  `json:"delayNs"`
}

// ErrTransition rejects impossible inputs without mutating the source state.
// ErrTransition 拒绝不合法的输入且保持原状态不变。
var ErrTransition = errors.New("invalid agent transition")

//endregion

// ParseFunc converts a provider call into an invocation inside the host.
// ParseFunc 在宿主内部将模型调用解析为类型化操作。
type ParseFunc func(call provider.ToolCall) (tool.Invocation, error)

// CheckFunc evaluates current safety settings without granting file ownership.
// CheckFunc 实时计算安全策略，不授予文件所有权。
type CheckFunc func(ctx context.Context, call provider.ToolCall, access []tool.Access) error

// DispatchConfig injects the session and trusted host adapters for one turn.
// DispatchConfig 为单个回合注入会话及可信宿主适配器。
type DispatchConfig struct {
	BeforeRun      func() bool
	CompletedSteps int
	Cache          CachePorts
	Session        Host
	Root           string
	Parse          ParseFunc
	Check          CheckFunc
	Emit           core.DataEmitter
}

// InvocationRequest carries a fixed issue ordinal and a version snapshot supplied by the host.
// InvocationRequest 携带固定发起顺序及宿主提供的文件版本快照。
type InvocationRequest struct {
	Visible  []provider.Message
	Turn     uint32
	Ordinal  int
	Call     provider.ToolCall
	Expected map[string]library.FileVersion
}
