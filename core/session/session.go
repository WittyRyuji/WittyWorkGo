/*
    WITTYCODE APPLICATION

	Layer 2 session runtime contract header: State, errors, core types, and Session accessors

    File    : core/session/session.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 03:35
	Note	: Pure Go layer 2 session runtime; split cleanly from session.go per docs/go_style_guide.md.
*/

package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"wittycode/core/drive"
	"wittycode/core/filesystem"
	"wittycode/core/lattice"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/library"
	"wittycode/core/provider"
)

// region Constants & Sentinel Errors ---------------------------------------

// State represents the runtime execution state of one open Session.
// State 表示单个打开会话的运行时状态机枚举。
type State string

// Canonical Session runtime states.
// 标准会话运行时状态常量。
const (
	StateIdle       State = "idle"
	StateSwitching  State = "switching"
	StateCompacting State = "compacting"
	StateRunning    State = "running"
	StateClosed     State = "closed"

	// TurnStatusCompleted indicates a turn finished streaming cleanly.
	// TurnStatusCompleted 表示回合正常完成并提交。
	TurnStatusCompleted = "completed"
	// TurnStatusCancelled indicates a turn was cancelled mid-flight and persisted with partial output.
	// TurnStatusCancelled 表示回合在流式执行中被用户中断，并已保留用户输入与部分输出。
	TurnStatusCancelled = "cancelled"
	// TurnStatusError indicates a turn failed with an upstream/runtime error and persisted its context.
	// TurnStatusError 表示回合因上游或运行时错误终止，并已持久化用户提问及错误状态。
	TurnStatusError = "error"

	// ErrCodeMessageTooLarge identifies an oversized user message rejected before calling the model.
	// ErrCodeMessageTooLarge 标识在调用模型前因超出单记录上限被拦截的超大用户消息错误码。
	ErrCodeMessageTooLarge = "ERR_MESSAGE_TOO_LARGE"

	// ErrCodeTurnOversize identifies a queued turn whose re-materialized payload exceeded the unconfirmed model window limit.
	// ErrCodeTurnOversize 标识排队回合在执行期重装后超出未确认模型窗口水位而被拦截的错误码。
	ErrCodeTurnOversize = "ERR_TURN_OVERSIZE"

	// NoticeCodeRecordDegraded identifies a non-fatal notice emitted when sinking an oversized turn required degradation.
	// NoticeCodeRecordDegraded 标识下沉超限回合触发降级（省略图片或截断文本）时的系统通知码。
	NoticeCodeRecordDegraded = "NOTICE_RECORD_DEGRADED"
)

var (
	// ErrInvalidConfig indicates missing DataLocal or Switcher when constructing Manager.
	// ErrInvalidConfig 表示初始化 Manager 时缺少 DataLocal 等必要依赖。
	ErrInvalidConfig = errors.New("invalid session manager config")

	// ErrSessionBusy indicates another turn is already executing in this session's single slot.
	// ErrSessionBusy 表示该会话单活执行槽位正忙，拒绝并发写入。
	ErrSessionBusy = errors.New("session is already running a turn")

	// ErrSessionClosed indicates an operation was invoked on a closed Session or Manager.
	// ErrSessionClosed 表示会话或管理器已关闭后仍被调用。
	ErrSessionClosed = errors.New("session closed")

	// ErrSessionNotFound indicates the requested SessionID does not exist on disk or in catalog.
	// ErrSessionNotFound 表示请求的会话 ID 在目录或磁盘中不存在。
	ErrSessionNotFound = errors.New("session not found")

	// ErrEmptyInput indicates Send was called without any text or structured content parts.
	// ErrEmptyInput 表示调用 Send 时未传入任何文本或结构化内容块。
	ErrEmptyInput = errors.New("empty turn input")

	// ErrMessageTooLarge indicates a user message exceeds the maximum encoded size allowed for a single shard record.
	// ErrMessageTooLarge 表示单条用户消息序列化后超过单分片记录允许的最大发送上限。
	ErrMessageTooLarge = errors.New("message exceeds single-record storage size limit")

	// ErrTurnOversize indicates an unconfirmed execution-time payload exceeded the target model's safe context or byte ceiling.
	// ErrTurnOversize 表示未获强制确认的回合在执行期重装后超出了目标模型安全水位或字节上限。
	ErrTurnOversize = errors.New("turn exceeds target model oversize threshold without confirmation")

	// ErrNoModelSelected indicates Send was invoked without an active or pending model ID.
	// ErrNoModelSelected 表示发送消息时尚未选择有效模型 ID。
	ErrNoModelSelected = errors.New("no model selected for session")

	// ErrTurnStartTimeout indicates the model backend did not acknowledge delivery before the Sending handshake deadline.
	// ErrTurnStartTimeout 表示模型后端在发送建连超时上限内未返回启动确认（防止消息无限卡在 Sending 状态）。
	ErrTurnStartTimeout = errors.New("model backend timed out before accepting turn")

	// ErrSteerCancelled indicates a late-arriving steer was already cancelled by an earlier Cancel call.
	// ErrSteerCancelled 表示一条在途中延迟到达的引导消息已被先前的 Cancel 取消，不得再次执行。
	ErrSteerCancelled = errors.New("steer was cancelled before starting")
)

// defaultTurnStartTimeout caps how long a turn may remain in Sending state awaiting first acknowledgment from a backend.
// defaultTurnStartTimeout 限制单轮消息处于“发送中”等待模型后端首包/启动确认的最长时长，超过后自动失败并提供重试。
const defaultTurnStartTimeout = 90 * time.Second

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// ModelTokenTotals tracks cumulative token usage attributed to one specific model ID inside a session.
// ModelTokenTotals 记录单个模型 ID 在当前会话中的累计 Token 明细（输入、输出、缓存读取与缓存写入）。
type ModelTokenTotals struct {
	Input         int  `json:"input"`
	Output        int  `json:"output"`
	Cached        int  `json:"cached"`
	CacheWrite    int  `json:"cacheWrite"`
	HasCacheWrite bool `json:"hasCacheWrite,omitempty"`
}

// TokenLedger tracks cumulative token usage across restarts and cross-model switches without double-counting.
// TokenLedger 跨重启与跨模型切换累计会话 Token 用量，按模型维度持久化明细并通过序列去重防止重复累加。
type TokenLedger struct {
	Attempt          *UsageAttempt               `json:"attempt,omitempty"`
	Missing          int                         `json:"missing,omitempty"`
	TotalInput       int                         `json:"totalInput"`
	TotalOutput      int                         `json:"totalOutput"`
	TotalCached      int                         `json:"totalCached"`
	TotalCacheWrite  int                         `json:"totalCacheWrite"`
	HasCacheWrite    bool                        `json:"hasCacheWrite,omitempty"`
	SubInput         int                         `json:"subInput,omitempty"`
	SubOutput        int                         `json:"subOutput,omitempty"`
	SubCached        int                         `json:"subCached,omitempty"`
	SubCacheWrite    int                         `json:"subCacheWrite,omitempty"`
	SubHasCacheWrite bool                        `json:"subHasCacheWrite,omitempty"`
	ByModel          map[string]ModelTokenTotals `json:"byModel,omitempty"`
	Seen             map[string]provider.Usage   `json:"seen,omitempty"`
}

// ManagerConfig configures the Session Manager assembling DataLocal, Switcher, and optional SyncDriver.
// ManagerConfig 配置会话管理器所需的本地存储路径解析器、模型切换器与可选云同步驱动。
type ManagerConfig struct {
	Runner        TurnRunner
	Local         *core.DataLocal
	Switcher      *provider.Switcher
	Sync          SyncDriver
	CapsuleConfig func(*capsule.Config)
	StartTimeout  time.Duration
}

// CreateOptions specifies initial metadata and model binding for a newly created session.
// CreateOptions 指定新建会话的初始标题、工作区/项目归属、默认模型及执行权限档位参数。
type CreateOptions struct {
	Title          string
	WorkspaceID    core.WorkspaceID
	ProjectID      core.ProjectID
	MetaID         string
	ModelID        string
	Origin         string
	Effort         provider.Effort
	PermissionMode string
	ContextWindow  int
	Caps           provider.Capabilities
}

// PromptResolveContext supplies resolved target model, window size, visible history, retry metadata, and compaction status to a PromptResolver callback.
// PromptResolveContext 向 PromptResolver 回调提供目标模型、窗口大小、当前可见历史、重试附件增量及压缩状态。
type PromptResolveContext struct {
	TargetModelID         string
	ContextWindow         int
	IsACP                 bool
	Switched              bool
	Compacted             bool
	CompactionUpTo        uint32
	CurrentContextLen     int
	ActiveMessages        []provider.Message
	HasTools              bool
	IsRetry               bool
	HasAttachments        bool
	StripAttachments      bool
	PendingUserParts      []provider.Part
	PendingAttachments    map[string]capsule.SeenAttachment
	PendingAttachmentRefs []PendingAttachmentRef
	PriorPrompt           *capsule.PromptState
}

// PromptResolution carries the resolved opening block, optional developer update, optional execution-time user parts,
// per-turn added attachment delta, lightweight retry refs, next PromptState to commit, and optional resolution error.
// PromptResolution 承载本轮开场块、可选更新块、执行期装配的用户内容块、本轮新增附件表、重试轻量附件引用、待落盘 PromptState 及可能错误。
type PromptResolution struct {
	Notices           []string
	Instructions      string
	FreshInstructions string
	DeveloperUpdate   string
	UserParts         []provider.Part
	FreshUserParts    []provider.Part
	AddedAttachments  map[string]capsule.SeenAttachment
	AttachmentRefs    []PendingAttachmentRef
	NextState         *capsule.PromptState
	Err               error
}

// PromptResolver computes session prompt instructions and updates once target model and compaction state are known,
// allowing Layer 2 core/harness to supply prompt assembly without core/session importing core/harness.
// PromptResolver 在目标模型与压缩状态落定后计算开场块与中途更新块，保持 core/session 绝不反向导入 core/harness。
type PromptResolver func(ctx PromptResolveContext) PromptResolution

// SendRequest carries one user turn input and optional runtime callbacks for Session.Send.
// SendRequest 承载单次用户发送的输入内容、系统指令、可用工具及可选交互/摘要/提示词解析回调。
type SendRequest struct {
	review                    bool
	Intent                    FollowUpIntent
	TargetTurn                core.TurnID
	RetryLimit                int
	RetryInterval             time.Duration
	MaxSteps                  int
	resume                    *RecoveryPoint
	handoff                   uint64
	Policy                    ContextPolicy
	CompactVersion            string
	Operation                 string
	Text                      string
	Parts                     []provider.Part
	HasAttachments            bool
	ClientMessageID           string
	Target                    *SwitchTarget
	LookupModelCaps           func(modelID string) (provider.Capabilities, bool)
	Instructions              string
	DeveloperUpdate           string
	NextPromptState           *capsule.PromptState
	AddedAttachments          map[string]capsule.SeenAttachment
	AttachmentRefs            []PendingAttachmentRef
	ResolvePrompt             PromptResolver
	Tools                     []provider.ToolDecl
	WorkingDir                string
	ServiceTier               string
	Shape                     provider.Shape
	AutoCompactDisabled       bool
	SkipCompaction            bool
	RejectOversizeUnconfirmed bool
	retry                     retryAttempt
	AutoCompactPercent        int
	OnInteract                provider.InteractFunc
	Summarizer                capsule.Summarizer
}

// openCall coordinates in-flight Manager.Open calls per SessionID so concurrent callers never race SQLite open locks.
// openCall 按 SessionID 协调并发 Manager.Open 调用（单飞去重），防止并发打开同一会话触发 SQLite 锁竞争或重复句柄。
type openCall struct {
	done chan struct{}
	sess *Session
	err  error
}

// Manager owns session/index.db and caches live Session runtime handles.
// Manager 管辖全局侧栏索引库 session/index.db 并管理活跃会话实例生命周期。
type Manager struct {
	rootWriters sync.Map
	treeMu      sync.Mutex
	children    *childRegistry
	io          *filesystem.Scheduler
	pool        *lattice.Pool
	project     *drive.ProjectMap
	cancelWatch context.CancelFunc
	watchers    sync.WaitGroup
	resources   *library.Library
	cfg         ManagerConfig
	sync        SyncDriver
	catalog     *catalogDB

	mu      sync.Mutex
	open    map[core.SessionID]*Session
	opening map[core.SessionID]*openCall
	closed  bool
}

// turnCommitPhase distinguishes streaming vs. durable Capsule commit so closeInternal never races SQLite shutdown.
// turnCommitPhase 区分流式推理阶段与 Capsule 持久提交阶段，确保停机关闭绝不与提交中的 SQLite 写入竞态。
type turnCommitPhase uint8

// Canonical turn commit lifecycle phases guarding SQLite shutdown against active Capsule writes.
// 标识回合在流式与提交落盘之间的阶段常量，防止停机关闭与 Capsule 写盘竞态。
const (
	turnPhaseIdle turnCommitPhase = iota
	turnPhaseStreaming
	turnPhaseCommitting
)

// queuedSteer pairs one FIFO-queued follow-up steer request with its optional model switch target.
// queuedSteer 将单条按先进先出排队的引导请求与其可选目标模型绑定在一起。
type queuedSteer struct {
	req    SendRequest
	target *SwitchTarget
}

// Session manages one conversation's state machine, single execution slot, lazy model switch, and Capsule.
// Session 管理单条会话的状态机、单活执行槽位、A->B 懒切换、Token 账本及 Capsule 持久化。
type Session struct {
	usageMu   sync.Mutex
	liveActor core.AgentRef
	guidance  []SendRequest
	accepting bool
	recovery  *RecoveryPoint
	local     *core.DataLocal
	mgr       *Manager
	sid       core.SessionID
	cap       *capsule.Capsule
	seq       *core.DataSequence

	mu                  sync.Mutex
	state               State
	modelMu             sync.Mutex // serialize persisted dropdown choices and request model commits
	activeModel         SwitchTarget
	pendingModel        *SwitchTarget
	pendingModelSeq     uint64
	effortOnlySelection bool // latest selection changed effort without naming a new model
	ledger              TokenLedger
	cancelTurn          context.CancelFunc
	turnDone            chan struct{}
	turnPhase           turnCommitPhase
	commitDone          chan struct{}
	inFlightTools       map[string]struct{}
	steerRequested      bool
	steeredThisTurn     bool
	runningSteerTurn    bool
	steerCancelFn       func()
	steerTimer          *time.Timer
	pendingSteers       []queuedSteer
	dispatch            *dispatch
	latestDispatch      *dispatch
	handoffSeq          uint64
	handedOffSteer      *queuedSteer
	handedOffAborted    bool
	activeClientMsgID   string
	startedClientMsgIDs map[string]struct{}
	cancelledSteerIDs   map[string]struct{}
	hotCache            *HotCache
	hotCachePersisted   bool
	retryPermit         retryPermit
	retryEpoch          uint64 // invalidate outstanding retry confirmations on every admitted turn
	hotCacheUnloaded    bool
	deleted             bool
	hotCacheWriteMu     sync.Mutex
	progress            *CompactProgress
	compactPermit       retryPermit
	runtimeMu           sync.RWMutex
	runtimeActive       map[string]*ToolLog
}

//endregion -----------------------------------------------------------------

// region Session Runtime Methods -------------------------------------------

// ID returns the validated SessionID of this session.
// ID 返回当前会话的强类型 SessionID。
func (s *Session) ID() core.SessionID {
	return s.sid
}

// State returns the current runtime state (Idle, Switching, Compacting, Running, Closed).
// State 返回会话当前运行时状态。
func (s *Session) State() State {
	s.mu.Lock()
	st := s.state
	s.mu.Unlock()
	return st
}

// Capsule returns the underlying Capsule for direct history search, pruning, or inspection.
// Capsule 返回当前会话绑定的底层 Capsule 实例。
func (s *Session) Capsule() *capsule.Capsule {
	return s.cap
}

// Header returns the latest SessionHeader snapshot from session_self.db.
// Header 返回 session_self.db 中最新的强类型会话头快照。
func (s *Session) Header() (capsule.SessionHeader, error) {
	return s.cap.Header()
}

// Usage returns a snapshot copy of the session's cumulative cross-model TokenLedger.
// Usage 返回当前会话跨模型累计 Token 账本的只读快照拷贝。
func (s *Session) Usage() TokenLedger {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.ledger
	if len(s.ledger.ByModel) > 0 {
		out.ByModel = make(map[string]ModelTokenTotals, len(s.ledger.ByModel))
		for k, v := range s.ledger.ByModel {
			out.ByModel[k] = v
		}
	}
	if len(s.ledger.Seen) > 0 {
		out.Seen = make(map[string]provider.Usage, len(s.ledger.Seen))
		for k, v := range s.ledger.Seen {
			out.Seen[k] = cloneUsage(v)
		}
	}
	return out
}

// LoadWindow hydrates the latest 3 rendered turns from current_window.jsonl in 1 read.
// LoadWindow 单次读取 current_window.jsonl 秒开加载最新 3 轮界面渲染窗口。
func (s *Session) LoadWindow() (capsule.WindowPage, error) {
	return s.cap.LoadWindow()
}

// LoadPageBefore loads up to pageSize (default 3) older turns, invoking SyncDriver.OnScrollMiss if a shard is absent.
// LoadPageBefore 向前回溯加载最多 pageSize（默认 3）轮历史对话，本地缺分片时自动触发 SyncDriver.OnScrollMiss。
func (s *Session) LoadPageBefore(ctx context.Context, beforeTurnSeq uint32, pageSize int) (capsule.WindowPage, error) {
	page, err := s.cap.LoadPageBefore(beforeTurnSeq, pageSize)
	if err == nil {
		return page, nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return capsule.WindowPage{}, err
	}
	// Notify cloud SyncDriver if a historical shard needs priority QoS download in Phase 8.
	hdr, hErr := s.cap.Header()
	if hErr == nil {
		if syncErr := s.mgr.sync.OnScrollMiss(ctx, s.sid, hdr.ActiveShard); syncErr == nil {
			if retryPage, rErr := s.cap.LoadPageBefore(beforeTurnSeq, pageSize); rErr == nil {
				return retryPage, nil
			}
		}
	}
	return capsule.WindowPage{}, err
}

// SearchHistory executes budget-gated cold-shard verbatim search from historical shards.
// SearchHistory 执行带预算门禁的历史分片原文检索，缺分片时自动回调 SyncDriver.OnHistoryMiss。
func (s *Session) SearchHistory(ctx context.Context, req capsule.HistoryQuery) (capsule.HistoryResult, error) {
	res, err := s.cap.SearchHistory(ctx, req)
	if err == nil {
		return res, nil
	}
	hdr, hErr := s.cap.Header()
	if hErr == nil {
		if syncErr := s.mgr.sync.OnHistoryMiss(ctx, s.sid, hdr.ActiveShard); syncErr == nil {
			return s.cap.SearchHistory(ctx, req)
		}
	}
	return capsule.HistoryResult{}, err
}

// Close detaches this Session from Manager and closes its Capsule cleanly.
// Close 将当前会话从 Manager 注销并安全关闭底层 Capsule。
func (s *Session) Close() error {
	s.mgr.mu.Lock()
	delete(s.mgr.open, s.sid)
	s.mgr.mu.Unlock()
	return s.closeInternal()
}

// closeInternal cancels any active turn, waits for streaming or active Capsule commits to finish cleanly, and closes the Capsule.
// closeInternal 取消进行中回合、在锁外等待流式协程与已进入提交态的 Capsule 写盘完成后再关闭底层连接，彻底杜绝停机并发损坏与热回合丢失。
func (s *Session) closeInternal() error {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancelTurn
	done := s.turnDone
	s.state = StateClosed
	s.cancelTurn = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}

	// If executeTurn/sinkPendingHotCache is actively committing to Capsule, wait for that commit to finish before closing SQLite.
	s.mu.Lock()
	commitCh := s.commitDone
	committing := s.turnPhase == turnPhaseCommitting
	s.mu.Unlock()
	if committing && commitCh != nil {
		select {
		case <-commitCh:
		case <-time.After(15 * time.Second):
		}
	}

	// Single-writer fallback: only persist a read-only snapshot if the active goroutine did not commit or persist hotCache and the session was not soft-deleted.
	var fallbackSnap *HotCache
	s.mu.Lock()
	if !s.deleted && s.turnPhase != turnPhaseCommitting && s.hotCache != nil && !s.hotCachePersisted {
		fallbackSnap = cloneHotCache(s.hotCache)
		if fallbackSnap.Status == "" || fallbackSnap.Status == "running" {
			fallbackSnap.Status = TurnStatusCancelled
			if strings.TrimSpace(fallbackSnap.ErrorText) == "" {
				fallbackSnap.ErrorText = "session closed during active turn"
			}
		}
		fallbackSnap.UpdatedAt = time.Now().Unix()
		s.hotCachePersisted = true
	}
	s.mu.Unlock()
	if fallbackSnap != nil {
		_ = s.persistHotCacheAtomic(fallbackSnap)
	}
	s.interruptRuntime()
	if s.mgr.resources != nil {
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		return errors.Join(s.mgr.resources.CloseSession(ctx, s.sid, false), s.cap.Close())
	}
	return s.cap.Close()
}

//endregion -----------------------------------------------------------------
