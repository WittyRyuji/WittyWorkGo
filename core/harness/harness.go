/*
    WITTYCODE APPLICATION

	Layer 2 single-model Agent Harness contract header: prompt budgets, assembly inputs, attachment and snippet descriptors

    File    : core/harness/harness.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/27 - 15:10
	Note	: Pure Go stdlib + Layer 0-2 core/* only (never imports core/fusion; core/session never imports core/harness).
*/

package harness

import (
	"context"
	"errors"
	"time"

	"wittycode/core"
	"wittycode/core/library"

	"wittycode/core/capsule"
	"wittycode/core/provider"
	"wittycode/core/session"
	"wittycode/core/tool"
)

// region Constants & Sentinel Errors ---------------------------------------

// Canonical P4.1 token, byte, and depth constants aligned with docs/harness_p41_prompt.md.
// 与 docs/harness_p41_prompt.md 锁定的 P4.1 Token、字节与目录查找深度常量。
const (
	// DefaultContextWindow is assumed conservatively when a model's context window is unknown.
	// DefaultContextWindow 在模型上下文窗口未知时采用的保守默认值（128,000）。
	DefaultContextWindow = 128_000

	// DefaultUpdateReassembleTokens triggers a full opening-block reassembly once mid-session updates exceed 4 Ki tokens.
	// DefaultUpdateReassembleTokens 定义中途更新块累计超过 4k Token 时触发一次完整开场块重组的阈值。
	DefaultUpdateReassembleTokens = 4 * 1024

	// MaxRepoAgentsDepth caps upward directory traversal when searching for .git root.
	// MaxRepoAgentsDepth 限制从项目目录向上查找 .git 仓库根的最大目录层数（12 层）。
	MaxRepoAgentsDepth = 12

	// MaxAgentsFileBytes caps a single AGENTS.md file read from disk (1 MiB).
	// MaxAgentsFileBytes 限制单个仓库 AGENTS.md 文件的最大允许读取字节数（1 MiB）。
	MaxAgentsFileBytes = 1024 * 1024

	// MaxAttachmentTextRunes caps decoded characters sent inline for one text attachment (120,000 runes).
	// MaxAttachmentTextRunes 限制单个文本/代码附件内联发送的最大字符数（12 万字）。
	MaxAttachmentTextRunes = 120_000

	// AttachmentHeadRunes preserves the leading 80,000 runes when truncating an oversized text attachment.
	// AttachmentHeadRunes 在超长文本附件截留时保留开头 8 万字符。
	AttachmentHeadRunes = 80_000

	// AttachmentTailRunes preserves the trailing 40,000 runes (such as crash stack traces in logs) when truncating.
	// AttachmentTailRunes 在超长文本附件截留时保留末尾 4 万字符（保留日志末尾报错堆栈）。
	AttachmentTailRunes = 40_000

	// MaxAttachmentBriefRunes caps the deterministic one-line brief attached to <file ... brief="...">.
	// MaxAttachmentBriefRunes 限制附件标签中极短简介说明的最大字符数（120 字）。
	MaxAttachmentBriefRunes = 120

	// ACPSafePromptBytes is the conservative UTF-8 stdin byte ceiling below Antigravity's ~180 KiB truncation wall.
	// ACPSafePromptBytes 是低于 ACP 外部代理 ~180 KiB 截断墙的保守单条用户输入 UTF-8 字节预警线（160 KiB）。
	ACPSafePromptBytes = 160 * 1024
)

// ErrBinaryAttachment indicates an uploaded raw attachment decoded as non-text binary payload.
// ErrBinaryAttachment 表示上传的原始附件经编码探测为二进制非文本内容，不可作为纯文本内联发送。
var ErrBinaryAttachment = errors.New("attachment is binary and cannot be sent as text")

// ErrAttachmentCacheWrite indicates decoded attachment text could not be durably written to local cache storage.
// ErrAttachmentCacheWrite 表示解码后的附件全文无法写入本地缓存目录，严禁静默伪报可读路径。
var ErrAttachmentCacheWrite = errors.New("failed to write attachment cache")

// ErrAttachmentDigestMismatch indicates a caller-supplied SHA-256 digest does not match the actual attachment content.
// ErrAttachmentDigestMismatch 表示调用方传入的 SHA-256 摘要与实际附件内容不符，禁止复用或写入缓存。
var ErrAttachmentDigestMismatch = errors.New("attachment sha256 digest does not match content")

// ErrAttachmentUnavailable indicates an evicted attachment cannot be read back locally and requires user re-attachment.
// ErrAttachmentUnavailable 表示已被压缩移出可见历史且本地来源不可读的附件无法安全重试，需提示用户重新提供文件。
var ErrAttachmentUnavailable = errors.New("attachment content is no longer in visible context and cannot be read back locally")

//endregion -----------------------------------------------------------------
// region Prompt & Attachment Contracts -------------------------------------

// PromptBudget holds window-tiered token ceilings for the fixed opening block and permanent tool declarations.
// PromptBudget 保存按模型上下文窗口分档后的固定部分（开场块与工具声明）各项 Token 上限。
type PromptBudget struct {
	WindowTier             int
	FixedTotal             int
	BaseTokens             int
	EnvTokens              int
	PersonaTokens          int
	RulesTokens            int
	CatalogTokens          int
	ProjectMapTokens       int
	ToolDeclTokens         int
	TagOverheadTokens      int
	ReservedTokens         int
	UpdateReassembleTokens int
}

// ResolvePromptBudget returns the locked P4.1 fixed-part token budget scaled for contextWindow.
// Core 7k segments (base, env, persona, tool decls, tag overhead) never shrink; only rules, catalog, map, and reserve scale on smaller windows.
// ResolvePromptBudget 按目标上下文窗口返回锁定的 P4.1 固定部分预算：7k 核心段永不缩水，小窗口仅缩减规则、目录、地图与预留项。
func ResolvePromptBudget(contextWindow int) PromptBudget {
	win := contextWindow
	if win <= 0 {
		win = DefaultContextWindow
	}
	base := PromptBudget{
		BaseTokens:             1024,
		EnvTokens:              512,
		PersonaTokens:          1024,
		ToolDeclTokens:         4096,
		TagOverheadTokens:      512,
		UpdateReassembleTokens: DefaultUpdateReassembleTokens,
	}
	switch {
	case win >= 128_000:
		base.WindowTier = 128_000
		base.FixedTotal = 24 * 1024
		base.RulesTokens = 8 * 1024
		base.CatalogTokens = 4 * 1024
		base.ProjectMapTokens = 2 * 1024
		base.ReservedTokens = 3 * 1024
	case win >= 64_000:
		base.WindowTier = 64_000
		base.FixedTotal = 16 * 1024
		base.RulesTokens = 4 * 1024
		base.CatalogTokens = 2 * 1024
		base.ProjectMapTokens = 1 * 1024
		base.ReservedTokens = 2 * 1024
	default:
		base.WindowTier = 32_000
		base.FixedTotal = 12 * 1024
		base.RulesTokens = 2 * 1024
		base.CatalogTokens = 1 * 1024
		base.ProjectMapTokens = 512
		base.ReservedTokens = 1536
	}
	return base
}

// CatalogEntry describes one one-line tool, skill, or MCP entry rendered in Segment 7 (<catalog>).
// CatalogEntry 描述开场块第 7 段（<catalog>）中的单行工具、技能或 MCP 摘要条目。
type CatalogEntry struct {
	Name    string
	Summary string
}

// RepoRuleFile holds one discovered repository AGENTS.md file (or a skipped file notice).
// RepoRuleFile 保存从仓库根目录到项目目录发现的单份 AGENTS.md 内容或跳过原因。
type RepoRuleFile struct {
	Path          string
	RelPath       string
	Content       string
	SkippedReason string
}

// PromptInput carries all vendor-neutral inputs required to build the deterministic 8-segment opening block and mid-session updates.
// PromptInput 承载组装确定性八段开场块与中途更新块所需的全部厂商中立输入。
type PromptInput struct {
	IsACP            bool
	AnswerLanguage   string
	ThinkingLanguage string
	WorkingDir       string
	OS               string
	Shell            string
	LocalDate        string
	Persona          string
	RepoFiles        []RepoRuleFile
	ProjectRules     string
	GlobalRules      string
	HasTools         bool
	Catalog          []CatalogEntry
	ProjectMap       string
	ContextWindow    int
}

// AssembledPrompt holds the rendered opening block, per-segment SHA-256 digests, individual rendered segment tags, notices, and token estimate.
// AssembledPrompt 保存拼装完成后的开场块文本、各段 SHA-256 指纹、分段成品、缩减提示与 Token 估算值。
type AssembledPrompt struct {
	OpeningBlock    string
	SegmentHashes   map[string]string
	SegmentTexts    map[string]string
	Notices         []string
	EstimatedTokens int
}

// AttachmentReuseContext describes the current turn's visible history, in-turn sent digests, and file-read capability for safe attachment deduplication.
// AttachmentReuseContext 描述本轮模型实际可见历史、同轮已发摘要集合与 read 工具能力，用于决定同哈希附件发复用标签还是重发正文。
type AttachmentReuseContext struct {
	ActiveMessages []provider.Message
	VisibleDigests map[string]bool
	HasReadTool    bool
	IsACP          bool
}

// SessionPromptResolution holds the full output of ResolveSessionPromptDetailed including non-chat notices and reassembly flag.
// SessionPromptResolution 承载单轮提示词解析的完整结果，含开场块、中途更新块、新状态、非对话缩减提示与是否触发重组标志。
type SessionPromptResolution struct {
	OpeningBlock      string
	FreshOpeningBlock string
	DeveloperUpdate   string
	NextState         *capsule.PromptState
	Notices           []string
	Reassembled       bool
}

// AttachmentInput carries one user-attached text/code/document payload for backend decoding, caching, and tag formatting.
// AttachmentInput 承载单份用户文本/代码/文档附件原始字节或已提取正文，供后端统一解码、落盘与打标。
type AttachmentInput struct {
	Name          string
	SourcePath    string
	RawBytes      []byte
	ExtractedText string
	OrigBytes     int
	SHA256        string
	Partial       bool
	PartialReason string
}

// RetryAttachmentInput carries lightweight metadata recorded on a pending turn so Retry can re-evaluate
// visibility against current history and re-inline verified content from disk when compaction evicted it.
// RetryAttachmentInput 保存待重试回合的轻量附件元数据，供 Retry 按最新可见历史重新判断复用或从已校验缓存补发正文。
type RetryAttachmentInput struct {
	ID          int
	Name        string
	SHA256      string
	CacheSHA256 string
	SourcePath  string
	CachePath   string
	IsCached    bool
	OrigBytes   int
	Lines       int
	Brief       string
}

// PreparedAttachment holds the formatted <file> payload, local readable path, ultra-short brief, truncation stats, and reuse flag.
// PreparedAttachment 保存后端处理后的附件 <file> 标签载荷、本地可读路径、极短简介、截留统计、不可用标志及新增登记项。
type PreparedAttachment struct {
	FileID      int
	Name        string
	LocalPath   string
	SHA256      string
	CacheSHA256 string
	OrigBytes   int
	Lines       int
	SentRunes   int
	Truncated   bool
	Reused      bool
	Unavailable bool
	Brief       string
	WireText    string
	AddedEntry  *capsule.SeenAttachment
}

// QuoteSnippet describes one code/document excerpt referenced from the editor or preview pane.
// QuoteSnippet 描述用户在编辑器或预览窗格中引用的单段代码或文档摘录。
type QuoteSnippet struct {
	Kind      string
	FilePath  string
	StartLine int
	EndLine   int
	Lang      string
	Snippet   string
}

// EstimateToolsTokens conservatively estimates token usage for permanent tool declarations.
// EstimateToolsTokens 保守估算请求中常驻工具声明切片占用的 Token 数量。
func EstimateToolsTokens(tools []provider.ToolDecl) int {
	if len(tools) == 0 {
		return 0
	}
	total := 0
	for _, t := range tools {
		total += estimateTextTokens(t.Name) + estimateTextTokens(t.Description) + estimateTextTokens(string(t.Parameters)) + 16
	}
	return total
}

//endregion -----------------------------------------------------------------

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
	Session *session.Session
	Root    string
	Parse   ParseFunc
	Check   CheckFunc
	Emit    core.DataEmitter
}

// InvocationRequest carries a fixed issue ordinal and a version snapshot supplied by the host.
// InvocationRequest 携带固定发起顺序及宿主提供的文件版本快照。
type InvocationRequest struct {
	Turn     uint32
	Ordinal  int
	Call     provider.ToolCall
	Expected map[string]library.FileVersion
}
