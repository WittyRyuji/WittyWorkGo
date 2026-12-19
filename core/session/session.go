/*
    WITTYCODE APPLICATION

	Layer 2 session runtime state machine, Manager, single-slot execution, and cross-model TokenLedger

    File    : core/session/session.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:30
	Note	: 100% vendor-neutral runtime consuming core/provider ModelData and core/capsule persistence.
*/

package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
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

	// ErrNoModelSelected indicates Send was invoked without an active or pending model ID.
	// ErrNoModelSelected 表示发送消息时尚未选择有效模型 ID。
	ErrNoModelSelected = errors.New("no model selected for session")
)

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
	TotalInput      int                         `json:"totalInput"`
	TotalOutput     int                         `json:"totalOutput"`
	TotalCached     int                         `json:"totalCached"`
	TotalCacheWrite int                         `json:"totalCacheWrite"`
	HasCacheWrite   bool                        `json:"hasCacheWrite,omitempty"`
	ByModel         map[string]ModelTokenTotals `json:"byModel,omitempty"`
	Seen            map[string]provider.Usage   `json:"seen,omitempty"`
}

// ManagerConfig configures the Session Manager assembling DataLocal, Switcher, and optional SyncDriver.
// ManagerConfig 配置会话管理器所需的本地存储路径解析器、模型切换器与可选云同步驱动。
type ManagerConfig struct {
	Local         *core.DataLocal
	Switcher      *provider.Switcher
	Sync          SyncDriver
	CapsuleConfig func(*capsule.Config)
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

// SendRequest carries one user turn input and optional runtime callbacks for Session.Send.
// SendRequest 承载单次用户发送的输入内容、系统指令、可用工具及可选交互/摘要回调。
type SendRequest struct {
	Text            string
	Parts           []provider.Part
	HasAttachments  bool
	ClientMessageID string
	Instructions    string
	Tools           []provider.ToolDecl
	WorkingDir      string
	ServiceTier     string
	Shape           provider.Shape
	OnInteract      provider.InteractFunc
	Summarizer      capsule.Summarizer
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
	cfg     ManagerConfig
	sync    SyncDriver
	catalog *catalogDB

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

// Session manages one conversation's state machine, single execution slot, lazy model switch, and Capsule.
// Session 管理单条会话的状态机、单活执行槽位、A->B 懒切换、Token 账本及 Capsule 持久化。
type Session struct {
	mgr *Manager
	sid core.SessionID
	cap *capsule.Capsule
	seq *core.DataSequence

	mu                 sync.Mutex
	state              State
	activeModel        SwitchTarget
	pendingModel       *SwitchTarget
	ledger             TokenLedger
	cancelTurn         context.CancelFunc
	turnDone           chan struct{}
	turnPhase          turnCommitPhase
	commitDone         chan struct{}
	inFlightTools      map[string]struct{}
	steerRequested     bool
	steeredThisTurn    bool
	steerCancelFn      func()
	steerTimer         *time.Timer
	pendingSteer       *SendRequest
	pendingSteerTarget *SwitchTarget
	hotCache           *HotCache
	hotCachePersisted  bool
	hotCacheUnloaded   bool
	hotCacheWriteMu    sync.Mutex
}

//endregion -----------------------------------------------------------------
// region TokenLedger Methods -----------------------------------------------

// RecordCumulative applies a running cumulative usage figure for seriesKey, adding only the positive delta.
// RecordCumulative 为同一运行序列记录累计用量（仅叠加相比上次 seen 的正增量，换序列时全额计入）。
func (l *TokenLedger) RecordCumulative(seriesKey string, u provider.Usage) {
	if l.Seen == nil {
		l.Seen = make(map[string]provider.Usage)
	}
	prev, exists := l.Seen[seriesKey]
	if !exists {
		l.addUsage(u)
		l.Seen[seriesKey] = cloneUsage(u)
		return
	}

	delta := provider.Usage{
		InputTokens:  max(u.InputTokens-prev.InputTokens, 0),
		OutputTokens: max(u.OutputTokens-prev.OutputTokens, 0),
		CachedTokens: max(u.CachedTokens-prev.CachedTokens, 0),
	}
	if u.CacheWriteTokens != nil {
		prevWrite := 0
		if prev.CacheWriteTokens != nil {
			prevWrite = *prev.CacheWriteTokens
		}
		dw := max(*u.CacheWriteTokens-prevWrite, 0)
		delta.CacheWriteTokens = &dw
	}
	l.addUsage(delta)
	l.Seen[seriesKey] = cloneUsage(u)
}

// RecordTurnUsage adds one per-turn (non-cumulative) usage report directly into cumulative totals.
// RecordTurnUsage 直接累加单轮独立统计的 Token 用量到总账本中。
func (l *TokenLedger) RecordTurnUsage(u provider.Usage) {
	l.addUsage(u)
}

// RecordTurnUsageForModel adds one per-turn usage report into both aggregate totals and per-model breakdown.
// RecordTurnUsageForModel 同时将单轮 Token 用量累加到会话总计与指定模型 ID 的分模型账本中。
func (l *TokenLedger) RecordTurnUsageForModel(modelID string, u provider.Usage) {
	l.addUsage(u)
	key := strings.TrimSpace(modelID)
	if key == "" {
		return
	}
	if l.ByModel == nil {
		l.ByModel = make(map[string]ModelTokenTotals)
	}
	cur := l.ByModel[key]
	if u.InputTokens > 0 {
		cur.Input += u.InputTokens
	}
	if u.OutputTokens > 0 {
		cur.Output += u.OutputTokens
	}
	if u.CachedTokens > 0 {
		cur.Cached += u.CachedTokens
	}
	if u.CacheWriteTokens != nil {
		cur.HasCacheWrite = true
		if *u.CacheWriteTokens > 0 {
			cur.CacheWrite += *u.CacheWriteTokens
		}
	}
	l.ByModel[key] = cur
}

// addUsage increments aggregate counters using non-negative values.
// addUsage 以非负方式累加单次用量到总计字段。
func (l *TokenLedger) addUsage(u provider.Usage) {
	if u.InputTokens > 0 {
		l.TotalInput += u.InputTokens
	}
	if u.OutputTokens > 0 {
		l.TotalOutput += u.OutputTokens
	}
	if u.CachedTokens > 0 {
		l.TotalCached += u.CachedTokens
	}
	if u.CacheWriteTokens != nil {
		l.HasCacheWrite = true
		if *u.CacheWriteTokens > 0 {
			l.TotalCacheWrite += *u.CacheWriteTokens
		}
	}
}

// rebuildLedgerFromTurns reconstructs per-model token totals from persisted TurnRecords when upgrading legacy ledgers.
// rebuildLedgerFromTurns 为旧版未记录分模型明细的会话从历史分片回合重建完整的分模型 Token 账本。
func rebuildLedgerFromTurns(turns []capsule.TurnRecord) TokenLedger {
	var rebuilt TokenLedger
	for _, turn := range turns {
		if turn.Usage == nil {
			continue
		}
		rebuilt.RecordTurnUsageForModel(turn.ModelID, *turn.Usage)
	}
	return rebuilt
}

// cloneUsage returns a deep copy of u (including its optional CacheWriteTokens pointer).
// cloneUsage 深拷贝 Usage 结构体及其可选指针字段。
func cloneUsage(u provider.Usage) provider.Usage {
	out := u
	if u.CacheWriteTokens != nil {
		v := *u.CacheWriteTokens
		out.CacheWriteTokens = &v
	}
	return out
}

//endregion -----------------------------------------------------------------
// region Manager Constructors & Lifecycle ----------------------------------

// NewManager initializes base directories, opens session/index.db, and wires SyncDriver (defaulting to NopSyncDriver).
// NewManager 初始化基础目录、打开全局侧栏索引库 session/index.db 并装配同步驱动（默认本地空实现）。
func NewManager(cfg ManagerConfig) (*Manager, error) {
	if cfg.Local == nil {
		return nil, fmt.Errorf("%w: DataLocal is nil", ErrInvalidConfig)
	}
	if err := cfg.Local.EnsureBaseDirs(); err != nil {
		return nil, err
	}
	cat, err := openCatalogDB(cfg.Local.SessionIndexDB())
	if err != nil {
		return nil, err
	}
	drv := cfg.Sync
	if drv == nil {
		drv = NopSyncDriver{}
	}
	return &Manager{
		cfg:     cfg,
		sync:    drv,
		catalog: cat,
		open:    make(map[core.SessionID]*Session),
		opening: make(map[core.SessionID]*openCall),
	}, nil
}

// Close cancels active turns, closes every open Session Capsule, and shuts down session/index.db cleanly.
// Close 取消进行中的回合、关闭全部打开的会话 Capsule 并释放 session/index.db 连接。
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	sessions := make([]*Session, 0, len(m.open))
	for _, s := range m.open {
		sessions = append(sessions, s)
	}
	clear(m.open)
	m.mu.Unlock()

	var errs []error
	for _, s := range sessions {
		if err := s.closeInternal(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := m.catalog.close(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Create allocates a new SessionID, initializes its Capsule, registers it in session/index.db, and returns the open Session.
// Create 生成新 SessionID、初始化会话 Capsule、写入全局侧栏目录并返回打开的 Session 实例。
func (m *Manager) Create(ctx context.Context, opts CreateOptions) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.WorkspaceID != "" {
		if err := core.WorkspaceIDValidate(opts.WorkspaceID); err != nil {
			return nil, err
		}
	}
	if opts.ProjectID != "" {
		if err := core.ProjectIDValidate(opts.ProjectID); err != nil {
			return nil, err
		}
	}

	sid, err := core.NewSessionID()
	if err != nil {
		return nil, err
	}

	capCfg := capsule.Config{Local: m.cfg.Local, SessionID: sid}
	if m.cfg.CapsuleConfig != nil {
		m.cfg.CapsuleConfig(&capCfg)
	}
	capInst, err := capsule.New(capCfg)
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	if err := capInst.UpdateHeader(func(h *capsule.SessionHeader) {
		h.Title = strings.TrimSpace(opts.Title)
		h.WorkspaceID = opts.WorkspaceID
		h.ProjectID = opts.ProjectID
		h.MetaID = strings.TrimSpace(opts.MetaID)
		h.ModelID = strings.TrimSpace(opts.ModelID)
		h.Effort = opts.Effort
		h.PermissionMode = strings.TrimSpace(opts.PermissionMode)
		h.CreatedAt = now
		h.UpdatedAt = now
		h.LastOpenedAt = now
	}); err != nil {
		_ = capInst.Close()
		return nil, err
	}

	hdr, err := capInst.Header()
	if err != nil {
		_ = capInst.Close()
		return nil, err
	}
	if err := m.catalog.upsert(catalogEntryFromHeader(hdr)); err != nil {
		_ = capInst.Close()
		return nil, err
	}

	sess := &Session{
		mgr:   m,
		sid:   sid,
		cap:   capInst,
		seq:   core.NewDataSequence(),
		state: StateIdle,
		activeModel: SwitchTarget{
			ModelID:       hdr.ModelID,
			Origin:        strings.TrimSpace(opts.Origin),
			Effort:        hdr.Effort,
			ContextWindow: opts.ContextWindow,
			Caps:          opts.Caps,
		},
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = capInst.Close()
		return nil, ErrSessionClosed
	}
	m.open[sid] = sess
	m.mu.Unlock()

	m.sync.OnCatalogChanged(ctx, sid)
	return sess, nil
}

// Open returns an existing open Session handle or hydrates it from disk (singleflight per SessionID) and triggers SyncDriver.OnSessionOpen.
// Open 返回已缓存的活跃 Session 或通过单飞机制从磁盘打开对应 Capsule，并通知 SyncDriver 触发按需同步。
func (m *Manager) Open(ctx context.Context, sid core.SessionID) (*Session, error) {
	if err := core.SessionIDValidate(sid); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, ErrSessionClosed
		}
		if existing, ok := m.open[sid]; ok {
			m.mu.Unlock()
			return existing, nil
		}
		if inflight, ok := m.opening[sid]; ok {
			m.mu.Unlock()
			select {
			case <-inflight.done:
				if inflight.err != nil {
					return nil, inflight.err
				}
				// Re-check m.open in case the session was closed or deleted right as inflight finished.
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		call := &openCall{done: make(chan struct{})}
		if m.opening == nil {
			m.opening = make(map[core.SessionID]*openCall)
		}
		m.opening[sid] = call
		m.mu.Unlock()

		sess, openErr := m.openFromDisk(ctx, sid)

		m.mu.Lock()
		delete(m.opening, sid)
		if openErr == nil {
			if m.closed {
				m.mu.Unlock()
				_ = sess.cap.Close()
				call.err = ErrSessionClosed
				close(call.done)
				return nil, ErrSessionClosed
			}
			// Re-verify tombstone before publishing to m.open in case Delete ran concurrently.
			if curHdr, hErr := sess.cap.Header(); hErr != nil || curHdr.DeletedAt > 0 {
				m.mu.Unlock()
				_ = sess.cap.Close()
				call.err = fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
				close(call.done)
				return nil, call.err
			}
			m.open[sid] = sess
		}
		call.sess = sess
		call.err = openErr
		m.mu.Unlock()
		close(call.done)

		if openErr != nil {
			return nil, openErr
		}
		m.sync.OnSessionOpen(ctx, sid)
		return sess, nil
	}
}

// openFromDisk hydrates one Session handle and its Capsule from local disk without touching Manager.open.
// openFromDisk 从本地磁盘加载单个会话的 Capsule、Token 账本与有效热回合，不直接修改 Manager.open 映射表。
func (m *Manager) openFromDisk(ctx context.Context, sid core.SessionID) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dbPath, err := m.cfg.Local.SessionSelfDB(sid)
	if err != nil {
		return nil, err
	}
	metaPath, err := m.cfg.Local.SessionMetaFile(sid)
	if err != nil {
		return nil, err
	}
	if !fileExists(metaPath) && !fileExists(dbPath) {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
	}

	capCfg := capsule.Config{Local: m.cfg.Local, SessionID: sid}
	if m.cfg.CapsuleConfig != nil {
		m.cfg.CapsuleConfig(&capCfg)
	}
	capInst, err := capsule.New(capCfg)
	if err != nil {
		return nil, err
	}
	hdr, err := capInst.Header()
	if err != nil {
		_ = capInst.Close()
		return nil, err
	}
	if hdr.DeletedAt > 0 {
		_ = capInst.Close()
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
	}

	var ledger TokenLedger
	if strings.TrimSpace(hdr.UsageLedgerJSON) != "" {
		_ = json.Unmarshal([]byte(hdr.UsageLedgerJSON), &ledger)
	}
	// Backfill per-model token breakdown for legacy sessions created before ByModel persistence.
	if len(ledger.ByModel) == 0 && hdr.LastTurnSeq > 0 {
		if turns, expErr := capInst.ExportTurnsUpTo(0); expErr == nil && len(turns) > 0 {
			rebuilt := rebuildLedgerFromTurns(turns)
			if len(rebuilt.ByModel) > 0 {
				ledger.ByModel = rebuilt.ByModel
				if ledger.TotalInput == 0 && ledger.TotalOutput == 0 && ledger.TotalCached == 0 && ledger.TotalCacheWrite == 0 {
					ledger.TotalInput = rebuilt.TotalInput
					ledger.TotalOutput = rebuilt.TotalOutput
					ledger.TotalCached = rebuilt.TotalCached
					ledger.TotalCacheWrite = rebuilt.TotalCacheWrite
					ledger.HasCacheWrite = rebuilt.HasCacheWrite
				}
				if raw, mErr := json.Marshal(ledger); mErr == nil {
					_ = capInst.UpdateHeader(func(h *capsule.SessionHeader) {
						h.UsageLedgerJSON = string(raw)
					})
				}
			}
		}
	}

	recoveredHot, _ := loadHotCacheFromDisk(m.cfg.Local, sid)
	if recoveredHot != nil && recoveredHot.TurnSeq > 0 && recoveredHot.TurnSeq <= hdr.LastTurnSeq {
		// Turn already committed durably to Capsule before a prior crash removed hot_cache.json; discard stale copy to prevent duplicates.
		recoveredHot = nil
		_ = removeHotCacheFile(m.cfg.Local, sid)
	}

	return &Session{
		mgr:   m,
		sid:   sid,
		cap:   capInst,
		seq:   core.NewDataSequence(),
		state: StateIdle,
		activeModel: SwitchTarget{
			ModelID: hdr.ModelID,
			Effort:  hdr.Effort,
		},
		ledger:            ledger,
		hotCache:          recoveredHot,
		hotCachePersisted: recoveredHot != nil,
	}, nil
}

// List queries session/index.db for sidebar catalog entries matching filter.
// List 从全局侧栏索引库 session/index.db 快速查询符合过滤条件的会话列表。
func (m *Manager) List(ctx context.Context, filter ListFilter) ([]CatalogEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.catalog.list(filter)
}

// Rename updates a session's display title in both session_self.db and session/index.db.
// Rename 同时更新单会话头与全局侧栏目录中的会话标题。
func (m *Manager) Rename(ctx context.Context, sid core.SessionID, title string) error {
	return m.mutateHeader(ctx, sid, func(h *capsule.SessionHeader) {
		h.Title = strings.TrimSpace(title)
	})
}

// SetPinned toggles a session's pinned status in both session_self.db and session/index.db.
// SetPinned 同时更新单会话头与全局侧栏目录中的置顶状态。
func (m *Manager) SetPinned(ctx context.Context, sid core.SessionID, pinned bool) error {
	return m.mutateHeader(ctx, sid, func(h *capsule.SessionHeader) {
		h.Pinned = pinned
	})
}

// SetArchived toggles a session's archived status in both session_self.db and session/index.db.
// SetArchived 同时更新单会话头与全局侧栏目录中的归档状态。
func (m *Manager) SetArchived(ctx context.Context, sid core.SessionID, archived bool) error {
	return m.mutateHeader(ctx, sid, func(h *capsule.SessionHeader) {
		h.Archived = archived
	})
}

// SetProject updates a session's workspace and project binding in both session_self.db and session/index.db.
// SetProject 同时更新单会话头与全局侧栏目录中的工作区与项目归属绑定（允许传空值以解除项目关联）。
func (m *Manager) SetProject(ctx context.Context, sid core.SessionID, wid core.WorkspaceID, pid core.ProjectID) error {
	return m.mutateHeader(ctx, sid, func(h *capsule.SessionHeader) {
		if wid != "" {
			h.WorkspaceID = wid
		}
		h.ProjectID = pid
	})
}

// Fork clones a persisted session into a brand-new independent Session, copying turns 1..uptoTurnSeq (0 copies all turns).
// Fork 将已有会话克隆或从指定轮次分叉为全新的独立持久化会话（uptoTurnSeq 为 0 表示完整 Fork，>0 表示按轮次分叉）。
func (m *Manager) Fork(ctx context.Context, srcSID core.SessionID, uptoTurnSeq uint32, newTitle string) (*Session, error) {
	src, err := m.Open(ctx, srcSID)
	if err != nil {
		return nil, err
	}
	srcHdr, err := src.Header()
	if err != nil {
		return nil, err
	}
	turns, err := src.cap.ExportTurnsUpTo(uptoTurnSeq)
	if err != nil {
		return nil, err
	}

	title := strings.TrimSpace(newTitle)
	if title == "" {
		base := strings.TrimSpace(srcHdr.Title)
		if base == "" {
			base = "Session"
		}
		if uptoTurnSeq > 0 && uptoTurnSeq < srcHdr.LastTurnSeq {
			title = fmt.Sprintf("%s (Branch #%d)", base, uptoTurnSeq)
		} else {
			title = fmt.Sprintf("%s (Fork)", base)
		}
	}

	dst, err := m.Create(ctx, CreateOptions{
		Title:          title,
		WorkspaceID:    srcHdr.WorkspaceID,
		ProjectID:      srcHdr.ProjectID,
		MetaID:         srcHdr.MetaID,
		ModelID:        srcHdr.ModelID,
		Effort:         srcHdr.Effort,
		PermissionMode: srcHdr.PermissionMode,
	})
	if err != nil {
		return nil, err
	}

	var ledger TokenLedger
	for idx, tr := range turns {
		cloned := tr
		cloned.TurnSeq = uint32(idx + 1)
		if _, _, err := dst.cap.AppendTurn(ctx, cloned); err != nil {
			return nil, err
		}
		if cloned.Usage != nil {
			if strings.TrimSpace(cloned.ModelID) != "" {
				ledger.RecordTurnUsageForModel(cloned.ModelID, *cloned.Usage)
			} else {
				ledger.RecordTurnUsage(*cloned.Usage)
			}
		}
	}

	rawLedger, _ := json.Marshal(ledger)
	if err := dst.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		if len(rawLedger) > 0 {
			h.UsageLedgerJSON = string(rawLedger)
		}
	}); err != nil {
		return nil, err
	}
	dst.mu.Lock()
	dst.ledger = ledger
	dst.mu.Unlock()

	if updatedHdr, hErr := dst.cap.Header(); hErr == nil {
		_ = m.catalog.upsert(catalogEntryFromHeader(updatedHdr))
	}
	m.sync.OnCatalogChanged(ctx, dst.sid)
	return dst, nil
}

// Delete soft-deletes a session with a DeletedAt tombstone (PGV Tier 0 sync safe) and closes any open handle.
// Delete 使用软删除时间戳标记会话（兼容 PGV Tier 0 防复活同步）并关闭活跃句柄。
func (m *Manager) Delete(ctx context.Context, sid core.SessionID) error {
	now := time.Now().Unix()
	if err := m.mutateHeader(ctx, sid, func(h *capsule.SessionHeader) {
		h.DeletedAt = now
	}); err != nil {
		return err
	}
	m.mu.Lock()
	sess := m.open[sid]
	delete(m.open, sid)
	m.mu.Unlock()
	if sess != nil {
		_ = sess.closeInternal()
	}
	_ = removeHotCacheFile(m.cfg.Local, sid)
	return nil
}

// RebuildCatalog scans session/*/session_self.db to rebuild session/index.db after corruption or migration.
// RebuildCatalog 扫描 session/*/session_self.db 重建全局侧栏索引库 session/index.db。
func (m *Manager) RebuildCatalog(ctx context.Context) (int, error) {
	return m.catalog.rebuildFromSessions(ctx, m.cfg.Local)
}

// mutateHeader applies fn to a session's header (reusing open Session if cached) and syncs session/index.db.
// mutateHeader 更新目标会话头（优先复用已打开句柄）并立即同步写入 session/index.db。
func (m *Manager) mutateHeader(ctx context.Context, sid core.SessionID, fn func(*capsule.SessionHeader)) error {
	sess, err := m.Open(ctx, sid)
	if err != nil {
		return err
	}
	if err := sess.cap.UpdateHeader(fn); err != nil {
		return err
	}
	hdr, err := sess.cap.Header()
	if err != nil {
		return err
	}
	if err := m.catalog.upsert(catalogEntryFromHeader(hdr)); err != nil {
		return err
	}
	m.sync.OnCatalogChanged(ctx, sid)
	return nil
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

// Cancel aborts any currently executing turn in this session immediately (hard stop, clearing any pending steer).
// Cancel 立即强制中止当前会话正在执行中的模型推理回合，并清空挂起的顺势引导请求。
func (s *Session) Cancel() {
	s.mu.Lock()
	cancel := s.cancelTurn
	s.pendingSteer = nil
	s.pendingSteerTarget = nil
	s.steerRequested = false
	s.steeredThisTurn = false
	if s.steerTimer != nil {
		s.steerTimer.Stop()
		s.steerTimer = nil
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// steerSafePointTimeout caps how long Steer waits for an in-flight tool step to finish before politely yielding.
// steerSafePointTimeout 限制 Steer 等待在途工具收口的最长时间上限，防止工具卡死导致引导无响应。
const steerSafePointTimeout = 12 * time.Second

// triggerSteerSafePointLocked marks the active turn as gracefully steered and invokes steerCancelFn; caller must hold s.mu.
// triggerSteerSafePointLocked 在子步安全边界标记当前回合为顺势让位并触发优雅取消；调用方必须持有 s.mu。
func (s *Session) triggerSteerSafePointLocked() {
	if s.steeredThisTurn {
		return
	}
	s.steeredThisTurn = true
	if s.steerTimer != nil {
		s.steerTimer.Stop()
		s.steerTimer = nil
	}
	fn := s.steerCancelFn
	if fn != nil {
		go fn()
	}
}

// Steer queues a follow-up user instruction to take over cleanly at the next sub-step safe point without emitting an error card.
// Returns queued=false when the session is already idle so the caller can dispatch immediately via Send.
// Steer 在子步安全边界排队接管下一轮用户引导指令：若当前有在途工具则等待其收口（上限 12s）后优雅结束旧回合，空闲时返回 queued=false 供调用方直发。
func (s *Session) Steer(req SendRequest, target *SwitchTarget) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateClosed {
		return false, ErrSessionClosed
	}
	if s.state == StateIdle {
		return false, nil
	}
	reqCopy := req
	s.pendingSteer = &reqCopy
	if target != nil {
		tCopy := *target
		s.pendingSteerTarget = &tCopy
	} else {
		s.pendingSteerTarget = nil
	}
	s.steerRequested = true
	if len(s.inFlightTools) == 0 {
		s.triggerSteerSafePointLocked()
	} else if s.steerTimer == nil {
		s.steerTimer = time.AfterFunc(steerSafePointTimeout, func() {
			s.mu.Lock()
			if s.steerRequested && !s.steeredThisTurn && s.state != StateIdle && s.state != StateClosed {
				s.triggerSteerSafePointLocked()
			}
			s.mu.Unlock()
		})
	}
	return true, nil
}

// TakePendingSteer pops and returns any queued steer request and optional model switch target once the prior turn finishes.
// TakePendingSteer 在上一回合干净收口后原子取出挂起的引导请求与目标模型，供同一调度协程无缝衔接下一轮。
func (s *Session) TakePendingSteer() (SendRequest, *SwitchTarget, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingSteer == nil {
		return SendRequest{}, nil, false
	}
	req := *s.pendingSteer
	target := s.pendingSteerTarget
	s.pendingSteer = nil
	s.pendingSteerTarget = nil
	return req, target, true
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

	// Single-writer fallback: only persist a read-only snapshot if the active goroutine did not commit or persist hotCache.
	var fallbackSnap *HotCache
	s.mu.Lock()
	if s.turnPhase != turnPhaseCommitting && s.hotCache != nil && !s.hotCachePersisted {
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
	return s.cap.Close()
}

// enterCommitPhase marks the session as actively committing to Capsule so closeInternal waits before closing SQLite.
// enterCommitPhase 标记会话进入 Capsule 持久化提交阶段并返回释放函数，阻止 closeInternal 提前关闭底层数据库句柄。
func (s *Session) enterCommitPhase() func() {
	done := make(chan struct{})
	s.mu.Lock()
	s.turnPhase = turnPhaseCommitting
	s.commitDone = done
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if s.commitDone == done {
			s.turnPhase = turnPhaseIdle
			s.commitDone = nil
		}
		s.mu.Unlock()
		close(done)
	}
}

// persistHotCacheAtomic serializes atomic hot_cache.json writes per session to avoid NTFS rename conflicts during close timeouts.
// persistHotCacheAtomic 按会话串行化 hot_cache.json 的原子写入，防止停机超时兜底与原流式协程在 Windows NTFS 上并发重命名冲突。
func (s *Session) persistHotCacheAtomic(hot *HotCache) error {
	s.hotCacheWriteMu.Lock()
	defer s.hotCacheWriteMu.Unlock()
	return writeHotCacheAtomic(s.mgr.cfg.Local, s.sid, hot)
}

// clearHotCacheFile serializes hot_cache.json removal with brief retries for transient Windows sharing locks.
// clearHotCacheFile 与同会话的原子落盘操作串行化删除 hot_cache.json，并对 Windows 短暂文件占用提供短退避重试。
func (s *Session) clearHotCacheFile() error {
	s.hotCacheWriteMu.Lock()
	defer s.hotCacheWriteMu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := removeHotCacheFile(s.mgr.cfg.Local, s.sid); err == nil {
			return nil
		} else {
			lastErr = err
			if attempt < 2 {
				time.Sleep(time.Duration(20*(attempt+1)) * time.Millisecond)
			}
		}
	}
	return lastErr
}

// PendingTurn returns a UI-ready view of the uncommitted failed/cancelled HotCache if present (reloading from disk if unloaded).
// PendingTurn 返回当前未下沉失败/中断热回合的前端渲染投影（若大附件已卸载则按需从 hot_cache.json 回读）。
func (s *Session) PendingTurn() *PendingTurnView {
	s.mu.Lock()
	if s.state == StateRunning || s.hotCache == nil {
		s.mu.Unlock()
		return nil
	}
	unloaded := s.hotCacheUnloaded
	snap := cloneHotCache(s.hotCache)
	s.mu.Unlock()

	if unloaded {
		if diskHot, err := loadHotCacheFromDisk(s.mgr.cfg.Local, s.sid); err == nil && diskHot != nil {
			s.mu.Lock()
			if s.state != StateRunning && s.hotCache != nil {
				s.hotCache = diskHot
				s.hotCachePersisted = true
				s.hotCacheUnloaded = false
				snap = cloneHotCache(diskHot)
			}
			s.mu.Unlock()
		}
	}
	if snap == nil || snap.Status == "" || snap.Status == "running" {
		return nil
	}
	hasAtt := snap.HasAttachments || detectHasAttachments(snap.UserParts, snap.Text)
	canRetryText := strings.TrimSpace(snap.Text) != ""
	if !canRetryText {
		for _, p := range snap.UserParts {
			if p.Kind == provider.PartText && strings.TrimSpace(p.Text) != "" &&
				!strings.HasPrefix(strings.TrimSpace(p.Text), "[Attached file:") &&
				!strings.HasPrefix(strings.TrimSpace(p.Text), "[Video ") &&
				!strings.HasPrefix(strings.TrimSpace(p.Text), "[Animated GIF ") {
				canRetryText = true
				break
			}
		}
	}
	return &PendingTurnView{
		Turn:           hotCacheToWindowTurn(snap),
		HasAttachments: hasAtt,
		CanRetryText:   canRetryText,
	}
}

// ActiveTurn returns a read-only WindowTurn snapshot of the currently running HotCache (user message & attachments) while a turn is actively executing.
// ActiveTurn 返回当前正在流式执行中的热回合只读视图（含用户原始消息与附件），防止前端在途重载会话时吞掉本轮用户消息。
func (s *Session) ActiveTurn() *capsule.WindowTurn {
	s.mu.Lock()
	if s.state != StateRunning || s.hotCache == nil || s.hotCache.Status != "running" {
		s.mu.Unlock()
		return nil
	}
	snap := cloneHotCache(s.hotCache)
	s.mu.Unlock()
	if snap == nil {
		return nil
	}
	wt := hotCacheToWindowTurn(snap)
	return &wt
}

// UnloadHotCacheAttachments drops bulky attachment bytes from RAM once hot_cache.json is safely persisted on disk.
// UnloadHotCacheAttachments 在 hot_cache.json 已安全落盘后释放非活跃会话内存中的大附件字节切片，切回或重试时再按需回读。
func (s *Session) UnloadHotCacheAttachments() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != StateIdle || s.hotCache == nil || !s.hotCachePersisted || s.hotCacheUnloaded {
		return
	}
	stripHeavyAttachmentBytes(s.hotCache)
	s.hotCacheUnloaded = true
}

// UnloadInactiveHotCacheAttachments releases heavy attachment payloads from memory for all open idle sessions except activeSID.
// UnloadInactiveHotCacheAttachments 释放除当前活跃会话外其余所有已打开闲置会话的热回合大附件内存占用。
func (m *Manager) UnloadInactiveHotCacheAttachments(activeSID core.SessionID) {
	m.mu.Lock()
	others := make([]*Session, 0, len(m.open))
	for sid, sess := range m.open {
		if sid != activeSID && sess != nil {
			others = append(others, sess)
		}
	}
	m.mu.Unlock()
	for _, sess := range others {
		sess.UnloadHotCacheAttachments()
	}
}

// Send executes one full new turn: sinks any prior uncommitted failed/cancelled HotCache into Capsule first,
// runs streaming inside the bounded HotCache slot, sinks into Capsule on completion, or persists hot_cache.json on cancel/error.
// Send 执行一轮新对话：先将上一轮未下沉的失败/中断热回合下沉至 Capsule，流式期在有界 HotCache 槽位运行，完成即下沉、异常则落盘 hot_cache.json。
func (s *Session) Send(ctx context.Context, req SendRequest, emitter core.DataEmitter) error {
	return s.executeTurn(ctx, req, emitter, false)
}

// Retry re-executes the current pending failed/cancelled HotCache in place (optionally stripping attachments) without duplicating history.
// Retry 原地重跑当前未下沉的失败/中断热回合（支持去附件纯文本重试），替换同一槽位且绝不在 Capsule 中留下重复记录。
func (s *Session) Retry(ctx context.Context, opts RetryOptions, emitter core.DataEmitter) error {
	hot, err := s.loadFullPendingHotCache()
	if err != nil {
		return err
	}
	if strings.TrimSpace(opts.ModelID) != "" {
		s.SelectModel(SwitchTarget{
			ModelID:        strings.TrimSpace(opts.ModelID),
			SessionModelID: strings.TrimSpace(opts.SessionModelID),
			Effort:         opts.Effort,
		})
	} else if hot.ModelID != "" {
		s.mu.Lock()
		hasPending := s.pendingModel != nil
		curActive := strings.TrimSpace(s.activeModel.ModelID)
		isFusionHeader := strings.EqualFold(curActive, "Fusion")
		hasActive := curActive != "" && !isFusionHeader
		s.mu.Unlock()
		if !hasPending && !hasActive {
			sessionMode := ""
			if isFusionHeader {
				sessionMode = "Fusion"
			}
			s.SelectModel(SwitchTarget{
				ModelID:        hot.ModelID,
				SessionModelID: sessionMode,
				Origin:         hot.Origin,
				Effort:         hot.Effort,
			})
		}
	}

	req := SendRequest{
		Text:           hot.Text,
		Parts:          cloneParts(hot.UserParts),
		HasAttachments: hot.HasAttachments,
		Instructions:   hot.Instructions,
		Tools:          append([]provider.ToolDecl(nil), hot.Tools...),
		WorkingDir:     hot.WorkingDir,
		ServiceTier:    hot.ServiceTier,
		Shape:          hot.Shape,
		OnInteract:     opts.OnInteract,
		Summarizer:     opts.Summarizer,
	}
	if opts.StripAttachments {
		plain := strings.TrimSpace(hot.Text)
		if plain == "" {
			plain = extractPlainUserText(hot.UserParts)
		}
		if plain == "" {
			return ErrEmptyInput
		}
		req.Text = plain
		req.Parts = []provider.Part{{Kind: provider.PartText, Text: plain}}
		req.HasAttachments = false
	}
	return s.executeTurn(ctx, req, emitter, true)
}

// loadFullPendingHotCache returns a deep copy of the session's current pending HotCache, reloading from disk when unloaded.
// loadFullPendingHotCache 获取当前待重试热回合的完整深拷贝（大附件已卸载时从 hot_cache.json 重新加载）。
func (s *Session) loadFullPendingHotCache() (*HotCache, error) {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return nil, ErrSessionClosed
	}
	if s.state != StateIdle {
		s.mu.Unlock()
		return nil, ErrSessionBusy
	}
	cur := cloneHotCache(s.hotCache)
	unloaded := s.hotCacheUnloaded
	s.mu.Unlock()

	if cur == nil || unloaded {
		if diskHot, err := loadHotCacheFromDisk(s.mgr.cfg.Local, s.sid); err == nil && diskHot != nil {
			cur = diskHot
		}
	}
	if cur == nil {
		return nil, ErrNoPendingTurn
	}
	return cur, nil
}

// extractPlainUserText extracts non-attachment user text from parts as fallback when HotCache.Text was empty.
// extractPlainUserText 当 HotCache.Text 为空时从内容块中提取非附件纯用户提问文本。
func extractPlainUserText(parts []provider.Part) string {
	var lines []string
	for _, p := range parts {
		if p.Kind != provider.PartText {
			continue
		}
		t := strings.TrimSpace(p.Text)
		if t == "" || strings.HasPrefix(t, "[Attached file:") || strings.HasPrefix(t, "[Video ") || strings.HasPrefix(t, "[Animated GIF ") {
			continue
		}
		lines = append(lines, t)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// sinkPendingHotCache commits a previous uncommitted failed/cancelled HotCache into Capsule and deletes hot_cache.json.
// sinkPendingHotCache 在用户发起新消息前将上一轮未下沉的失败/中断热回合正式下沉至 Capsule 并删除 hot_cache.json。
func (s *Session) sinkPendingHotCache(ctx context.Context, bridge *StreamBridge) error {
	s.mu.Lock()
	pending := cloneHotCache(s.hotCache)
	unloaded := s.hotCacheUnloaded
	s.mu.Unlock()

	if pending == nil || unloaded {
		if diskHot, err := loadHotCacheFromDisk(s.mgr.cfg.Local, s.sid); err == nil && diskHot != nil {
			pending = diskHot
		}
	}
	if pending == nil {
		return nil
	}

	hdr, err := s.cap.Header()
	if err != nil {
		return err
	}
	if pending.TurnSeq > 0 && pending.TurnSeq <= hdr.LastTurnSeq {
		// Already committed in Capsule during an earlier crash window; discard duplicate hot_cache.json cleanly.
		s.mu.Lock()
		s.hotCache = nil
		s.hotCachePersisted = false
		s.hotCacheUnloaded = false
		s.mu.Unlock()
		return s.clearHotCacheFile()
	}

	leaveCommit := s.enterCommitPhase()
	defer leaveCommit()

	turnSeq := hdr.LastTurnSeq + 1
	rec := hotCacheToTurnRecord(pending, turnSeq)
	commitCtx := context.WithoutCancel(ctx)
	ptr, rolled, err := s.cap.AppendTurn(commitCtx, rec)
	if err != nil {
		return err
	}
	if rolled && bridge != nil {
		_ = bridge.EmitEvent(core.KindCapsuleShardRolled, ShardRolledPayload{NewShardNo: ptr.ShardNo + 1})
	}

	var ledgerJSON string
	s.mu.Lock()
	if rec.Usage != nil {
		s.ledger.RecordTurnUsageForModel(rec.ModelID, *rec.Usage)
	}
	if raw, mErr := json.Marshal(s.ledger); mErr == nil {
		ledgerJSON = string(raw)
	}
	s.hotCache = nil
	s.hotCachePersisted = false
	s.hotCacheUnloaded = false
	s.mu.Unlock()

	_ = s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		if ledgerJSON != "" {
			h.UsageLedgerJSON = ledgerJSON
		}
		if IsPlaceholderTitle(h.Title) && len(rec.Messages) > 0 {
			if derived := deriveSessionTitle(rec.Messages[0].Parts); !IsPlaceholderTitle(derived) {
				h.Title = derived
			}
		}
	})
	if updatedHdr, hErr := s.cap.Header(); hErr == nil {
		_ = s.mgr.catalog.upsert(catalogEntryFromHeader(updatedHdr))
		s.mgr.sync.OnTurnCommitted(commitCtx, s.sid, updatedHdr.ActiveShard)
		s.mgr.sync.OnCatalogChanged(commitCtx, s.sid)
	}
	return s.clearHotCacheFile()
}

// executeTurn runs one single-slot streaming turn (either a fresh Send or an in-place Retry) with bounded HotCache buffering.
// executeTurn 在单活槽位内执行一轮流式推理（支持新发送或原地重试）：流式期受有界内存保护，成功下沉 Capsule，异常原子写盘 hot_cache.json。
func (s *Session) executeTurn(ctx context.Context, req SendRequest, emitter core.DataEmitter, isRetry bool) error {
	userParts := buildUserParts(req)
	if len(userParts) == 0 {
		return ErrEmptyInput
	}
	if s.mgr.cfg.Switcher == nil {
		return fmt.Errorf("%w: provider Switcher is nil", ErrInvalidConfig)
	}

	rawTurnCtx, cancel := context.WithCancel(ctx)
	turnCtx, markGracefulSteer := provider.WithGracefulSteerCancel(rawTurnCtx)
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		cancel()
		return ErrSessionClosed
	}
	if s.state != StateIdle {
		s.mu.Unlock()
		cancel()
		return ErrSessionBusy
	}
	turnDone := make(chan struct{})
	s.state = StateRunning
	s.turnPhase = turnPhaseStreaming
	s.cancelTurn = cancel
	s.turnDone = turnDone
	s.inFlightTools = make(map[string]struct{})
	s.steerRequested = false
	s.steeredThisTurn = false
	s.steerCancelFn = func() {
		markGracefulSteer()
		cancel()
	}
	if s.steerTimer != nil {
		s.steerTimer.Stop()
		s.steerTimer = nil
	}
	s.mu.Unlock()

	bridge := NewStreamBridge(s.sid, s.seq, emitter)
	defer func() {
		cancel()
		s.mu.Lock()
		if s.state != StateClosed {
			s.state = StateIdle
		}
		if s.turnPhase == turnPhaseStreaming {
			s.turnPhase = turnPhaseIdle
		}
		s.cancelTurn = nil
		s.steerCancelFn = nil
		s.steerRequested = false
		s.steeredThisTurn = false
		s.inFlightTools = nil
		if s.steerTimer != nil {
			s.steerTimer.Stop()
			s.steerTimer = nil
		}
		hasNextSteer := s.pendingSteer != nil
		if s.turnDone == turnDone {
			s.turnDone = nil
		}
		s.mu.Unlock()
		close(turnDone)
		if !hasNextSteer {
			_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateIdle})
		}
	}()

	// 0. If this is a new message (not an in-place Retry), sink any prior failed/cancelled HotCache into Capsule first.
	if !isRetry {
		if sinkErr := s.sinkPendingHotCache(turnCtx, bridge); sinkErr != nil {
			_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: sinkErr.Error()})
			return sinkErr
		}
	}

	// 1. Resolve lazy A->B model switch (sanitize history + normal-quality compaction with B if exceeding B's window).
	swOutcome, err := s.prepareModelBeforeSend(turnCtx, req.Summarizer, bridge, req.Instructions, userParts)
	if err != nil {
		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: err.Error()})
		return err
	}
	if swOutcome.Target.ModelID == "" {
		return ErrNoModelSelected
	}
	// Restore StateRunning cleanly if prepareModelBeforeSend transitioned through StateSwitching or StateCompacting.
	s.setState(StateRunning)

	hdr, err := s.cap.Header()
	if err != nil {
		return err
	}
	turnSeq := hdr.LastTurnSeq + 1
	nowUnix := time.Now().Unix()

	plainText := strings.TrimSpace(req.Text)
	if plainText == "" {
		plainText = extractPlainUserText(userParts)
	}
	hasAtt := req.HasAttachments || detectHasAttachments(userParts, plainText)

	// Seed the active in-memory HotCache before streaming starts (zero disk writes during streaming).
	activeHot := &HotCache{
		TurnSeq:        turnSeq,
		Status:         "running",
		ModelID:        swOutcome.Target.ModelID,
		Origin:         swOutcome.Target.Origin,
		Effort:         swOutcome.Target.Effort,
		Text:           plainText,
		UserParts:      cloneParts(userParts),
		Instructions:   req.Instructions,
		Tools:          append([]provider.ToolDecl(nil), req.Tools...),
		WorkingDir:     req.WorkingDir,
		ServiceTier:    req.ServiceTier,
		Shape:          req.Shape,
		HasAttachments: hasAtt,
		CreatedAt:      nowUnix,
		UpdatedAt:      nowUnix,
	}
	s.mu.Lock()
	s.hotCache = activeHot
	s.hotCachePersisted = false
	s.hotCacheUnloaded = false
	s.mu.Unlock()

	_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateRunning})
	_ = bridge.EmitEvent(core.KindSessionTurnStart, TurnStartPayload{
		TurnSeq:         turnSeq,
		ModelID:         swOutcome.Target.ModelID,
		Effort:          swOutcome.Target.Effort,
		ClientMessageID: strings.TrimSpace(req.ClientMessageID),
	})

	// Auto-title immediately on Turn 1 (or when still holding a placeholder title) so UI tabs/sidebar update without waiting for streaming to finish.
	if IsPlaceholderTitle(hdr.Title) {
		if immediateTitle := deriveSessionTitle(userParts); !IsPlaceholderTitle(immediateTitle) {
			if uErr := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
				if IsPlaceholderTitle(h.Title) {
					h.Title = immediateTitle
				}
			}); uErr == nil {
				if curHdr, hErr := s.cap.Header(); hErr == nil {
					_ = s.mgr.catalog.upsert(catalogEntryFromHeader(curHdr))
					_ = bridge.EmitEvent(core.KindSessionTitled, TitlePayload{Title: curHdr.Title})
				}
			}
		}
	}

	// 2. Build vendor-neutral provider.Request from sanitized active context + new user message.
	userMsg := provider.Message{Role: provider.RoleUser, Parts: userParts}
	outboundMsgs := make([]provider.Message, 0, len(swOutcome.SanitizedMessages)+1)
	outboundMsgs = append(outboundMsgs, swOutcome.SanitizedMessages...)
	outboundMsgs = append(outboundMsgs, userMsg)

	provReq := provider.Request{
		ModelID:      swOutcome.Target.ModelID,
		Instructions: req.Instructions,
		Messages:     outboundMsgs,
		Tools:        req.Tools,
		Effort:       swOutcome.Target.Effort,
		SessionID:    string(s.sid),
		ServiceTier:  req.ServiceTier,
		WorkingDir:   req.WorkingDir,
		Shape:        req.Shape,
	}

	// 3. Stream from Switcher with strict bounded memory caps to prevent OOM on runaway bad output.
	outputBudget := MaxHotCacheBytes - estimatePartsBytes(userParts) - 64*1024
	if outputBudget < minHotOutputBudgetBytes {
		outputBudget = minHotOutputBudgetBytes
	}
	const maxACPToolPersistBytes = 32 * 1024
	type turnSegKind uint8
	const (
		segReason turnSegKind = iota
		segText
		segToolCall
		segACPProgress
	)
	type turnSegment struct {
		kind     turnSegKind
		text     strings.Builder
		opaque   *provider.ReasoningOpaque
		toolCall *provider.ToolCall
		callID   string
	}

	var (
		textBuf        strings.Builder
		reasonBuf      strings.Builder
		toolCalls      []*provider.ToolCall
		acpProgressMap = make(map[string]*provider.ToolProgress)
		timeline       []*turnSegment
		turnUsage      *provider.Usage
		accumBytes     int
		hitMemoryCap   bool
	)

	appendTimelineText := func(kind turnSegKind, s string) {
		if s == "" {
			return
		}
		if len(timeline) > 0 && timeline[len(timeline)-1].kind == kind {
			timeline[len(timeline)-1].text.WriteString(s)
			return
		}
		seg := &turnSegment{kind: kind}
		seg.text.WriteString(s)
		timeline = append(timeline, seg)
	}

	emitCB := func(d provider.ModelData) error {
		if hitMemoryCap {
			return context.Canceled
		}
		switch d.Kind {
		case provider.DataTextDelta:
			written, capped := appendBoundedString(&textBuf, d.Text, outputBudget-accumBytes)
			accumBytes += written
			if written > 0 {
				appendTimelineText(segText, d.Text[:written])
			}
			if capped {
				hitMemoryCap = true
				cancel()
				return context.Canceled
			}
		case provider.DataTextDone:
			if textBuf.Len() == 0 && d.Text != "" {
				written, capped := appendBoundedString(&textBuf, d.Text, outputBudget-accumBytes)
				accumBytes += written
				if written > 0 {
					appendTimelineText(segText, d.Text[:written])
				}
				if capped {
					hitMemoryCap = true
					cancel()
					return context.Canceled
				}
			}
		case provider.DataReasonDelta:
			written, capped := appendBoundedString(&reasonBuf, d.Text, outputBudget-accumBytes)
			accumBytes += written
			if written > 0 {
				appendTimelineText(segReason, d.Text[:written])
			}
			if capped {
				hitMemoryCap = true
				cancel()
				return context.Canceled
			}
		case provider.DataReasonDone:
			if reasonBuf.Len() == 0 && d.Text != "" {
				written, capped := appendBoundedString(&reasonBuf, d.Text, outputBudget-accumBytes)
				accumBytes += written
				if written > 0 {
					appendTimelineText(segReason, d.Text[:written])
				}
				if capped {
					hitMemoryCap = true
					cancel()
					return context.Canceled
				}
			}
			if d.Reasoning != nil {
				cp := *d.Reasoning
				attached := false
				for i := len(timeline) - 1; i >= 0; i-- {
					if timeline[i].kind == segReason {
						timeline[i].opaque = &cp
						attached = true
						break
					}
				}
				if !attached {
					timeline = append(timeline, &turnSegment{kind: segReason, opaque: &cp})
				}
			}
		case provider.DataToolCallBegun:
			if d.ToolCall != nil && strings.TrimSpace(d.ToolCall.ID) != "" {
				s.mu.Lock()
				if s.inFlightTools != nil {
					s.inFlightTools[strings.TrimSpace(d.ToolCall.ID)] = struct{}{}
				}
				s.mu.Unlock()
			}
		case provider.DataToolProgress:
			if d.ToolProgress != nil && strings.TrimSpace(d.ToolProgress.CallID) != "" {
				cid := strings.TrimSpace(d.ToolProgress.CallID)
				st := strings.ToLower(strings.TrimSpace(d.ToolProgress.Status))
				if cid != "acp:plan" {
					entry, ok := acpProgressMap[cid]
					if !ok {
						entry = &provider.ToolProgress{CallID: cid}
						acpProgressMap[cid] = entry
						timeline = append(timeline, &turnSegment{kind: segACPProgress, callID: cid})
					}
					prevSize := len(entry.Name) + len(entry.Title) + len(entry.Input) + len(entry.Output)
					if name := strings.TrimSpace(d.ToolProgress.Name); name != "" {
						entry.Name = name
					}
					if title := strings.TrimSpace(d.ToolProgress.Title); title != "" {
						if len(title) > 1024 {
							title, _ = capsule.TruncateToolOutput(title, 1024)
						}
						entry.Title = title
					}
					if st != "" {
						entry.Status = st
					}
					if len(d.ToolProgress.Input) > 0 {
						rawIn := string(d.ToolProgress.Input)
						if len(rawIn) > maxACPToolPersistBytes {
							rawIn, _ = capsule.TruncateToolOutput(rawIn, maxACPToolPersistBytes)
						}
						if avail := outputBudget - accumBytes; avail > 0 {
							if len(rawIn) > avail {
								rawIn, _ = capsule.TruncateToolOutput(rawIn, avail)
							}
							entry.Input = append(entry.Input[:0], rawIn...)
						}
					}
					if d.ToolProgress.Output != "" {
						rawOut := d.ToolProgress.Output
						if len(rawOut) > maxACPToolPersistBytes {
							rawOut, _ = capsule.TruncateToolOutput(rawOut, maxACPToolPersistBytes)
						}
						if avail := outputBudget - accumBytes; avail > 0 {
							if len(rawOut) > avail {
								rawOut, _ = capsule.TruncateToolOutput(rawOut, avail)
							}
							entry.Output = rawOut
						}
					}
					nextSize := len(entry.Name) + len(entry.Title) + len(entry.Input) + len(entry.Output)
					if nextSize > prevSize {
						accumBytes += nextSize - prevSize
					}
				}
				s.mu.Lock()
				if s.inFlightTools != nil {
					switch st {
					case "completed", "done", "failed", "error", "cancelled", "canceled":
						delete(s.inFlightTools, cid)
						if len(s.inFlightTools) == 0 && s.steerRequested && !s.steeredThisTurn {
							s.triggerSteerSafePointLocked()
						}
					default:
						s.inFlightTools[cid] = struct{}{}
					}
				}
				s.mu.Unlock()
			}
		case provider.DataToolCallDone:
			if d.ToolCall != nil {
				if cid := strings.TrimSpace(d.ToolCall.ID); cid != "" {
					s.mu.Lock()
					if s.inFlightTools != nil {
						delete(s.inFlightTools, cid)
						if len(s.inFlightTools) == 0 && s.steerRequested && !s.steeredThisTurn {
							s.triggerSteerSafePointLocked()
						}
					}
					s.mu.Unlock()
				}
				cp := *d.ToolCall
				if len(cp.Arguments) > MaxHotCacheToolOutputBytes {
					cp.Arguments, _ = capsule.TruncateToolOutput(cp.Arguments, MaxHotCacheToolOutputBytes)
				}
				callBytes := len(cp.Name) + len(cp.Arguments)
				if accumBytes+callBytes > outputBudget {
					hitMemoryCap = true
					cancel()
					return context.Canceled
				}
				accumBytes += callBytes
				toolCalls = append(toolCalls, &cp)
				timeline = append(timeline, &turnSegment{kind: segToolCall, toolCall: &cp})
			}
		case provider.DataUsage:
			if d.Usage != nil {
				cp := cloneUsage(*d.Usage)
				turnUsage = &cp
			}
		}
		return bridge.EmitModelData(d)
	}

	prefix, _ := s.mgr.cfg.Switcher.BackendOf(provReq.ModelID)
	var streamErr error
	if _, isAgent := s.mgr.cfg.Switcher.AgentBackend(prefix); isAgent {
		streamErr = s.mgr.cfg.Switcher.RunAgent(turnCtx, provReq, emitCB, req.OnInteract)
	} else {
		streamErr = s.mgr.cfg.Switcher.Stream(turnCtx, provReq, emitCB)
	}
	if hitMemoryCap {
		streamErr = fmt.Errorf("turn output exceeded %d-byte memory cap and was truncated", MaxHotCacheBytes)
	}

	// 4. Assemble assistant message in strict chronological order (preserving [steps -> narration -> steps -> final text] on session reopen).
	var assistantParts []provider.Part
	for _, seg := range timeline {
		switch seg.kind {
		case segReason:
			if seg.text.Len() > 0 || seg.opaque != nil {
				assistantParts = append(assistantParts, provider.Part{
					Kind: provider.PartReasoning,
					Reasoning: &provider.ReasoningPart{
						Text:   seg.text.String(),
						Opaque: seg.opaque,
					},
				})
			}
		case segText:
			if seg.text.Len() > 0 {
				assistantParts = append(assistantParts, provider.Part{
					Kind: provider.PartText,
					Text: seg.text.String(),
				})
			}
		case segToolCall:
			if seg.toolCall != nil {
				assistantParts = append(assistantParts, provider.Part{
					Kind:     provider.PartToolCall,
					ToolCall: seg.toolCall,
				})
			}
		case segACPProgress:
			// Synthesize strictly valid, paired ToolCall + ToolResult parts only when native toolCalls are absent.
			if len(toolCalls) > 0 {
				continue
			}
			tp := acpProgressMap[seg.callID]
			if tp == nil {
				continue
			}
			toolName := sanitizeACPToolName(tp.Name)
			argsJSON := normalizeACPToolArgs(tp.Input, tp.Title)
			assistantParts = append(assistantParts, provider.Part{
				Kind: provider.PartToolCall,
				ToolCall: &provider.ToolCall{
					ID:        seg.callID,
					Name:      toolName,
					Arguments: argsJSON,
					Origin:    "acp",
				},
			})
			st := strings.ToLower(strings.TrimSpace(tp.Status))
			isErr := st == "failed" || st == "error"
			isDone := isErr || st == "completed" || st == "done" || st == "cancelled" || st == "canceled"
			outText := tp.Output
			if !isDone && outText == "" {
				outText = "(interrupted by user steer)"
			}
			// Always emit a paired PartToolResult so switching from ACP to OpenAI/Anthropic/Gemini never fails with orphan tool calls.
			assistantParts = append(assistantParts, provider.Part{
				Kind: provider.PartToolResult,
				ToolResult: &provider.ToolResult{
					CallID:  seg.callID,
					Name:    toolName,
					Output:  outText,
					IsError: isErr,
				},
			})
		}
	}

	// 5. Branch on terminal status:
	//    - Graceful sub-step steer handoff -> commit completed progress cleanly into Capsule without error cards or hot_cache.json.
	//    - Failed / Hard-Cancelled / Capped -> persist ONLY to local hot_cache.json (never pollute Capsule or current_context.jsonl).
	//    - Completed -> sink durably into Capsule and delete hot_cache.json.
	s.mu.Lock()
	gracefulSteered := s.steeredThisTurn
	s.mu.Unlock()
	if streamErr != nil && !(gracefulSteered && !hitMemoryCap && errors.Is(streamErr, context.Canceled)) {
		turnStatus := TurnStatusError
		if !hitMemoryCap && (errors.Is(streamErr, context.Canceled) || errors.Is(streamErr, context.DeadlineExceeded)) {
			turnStatus = TurnStatusCancelled
		}
		finalHot := cloneHotCache(activeHot)
		finalHot.Status = turnStatus
		finalHot.ErrorText = streamErr.Error()
		finalHot.Truncated = hitMemoryCap
		finalHot.UpdatedAt = time.Now().Unix()
		if len(assistantParts) > 0 {
			finalHot.Assistant = &provider.Message{
				Role:  provider.RoleAssistant,
				Parts: assistantParts,
			}
		}
		if turnUsage != nil {
			u := cloneUsage(*turnUsage)
			finalHot.Usage = &u
		}

		// Single-writer ownership: serialize hot_cache.json atomic write and mark persisted under s.mu before turnDone closes.
		_ = s.persistHotCacheAtomic(finalHot)
		s.mu.Lock()
		s.hotCache = finalHot
		s.hotCachePersisted = true
		s.hotCacheUnloaded = false
		s.mu.Unlock()

		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: streamErr.Error()})
		return streamErr
	}

	turnMsgs := []provider.Message{userMsg}
	if len(assistantParts) > 0 {
		turnMsgs = append(turnMsgs, provider.Message{
			Role:  provider.RoleAssistant,
			Parts: assistantParts,
		})
	} else if gracefulSteered {
		// Keep canonical user + assistant (+2) count on steered turns so ACP KnownMsgCount stays aligned for session/resume.
		turnMsgs = append(turnMsgs, provider.Message{
			Role:  provider.RoleAssistant,
			Parts: []provider.Part{{Kind: provider.PartText, Text: ""}},
		})
	}

	leaveCommit := s.enterCommitPhase()
	defer leaveCommit()

	commitCtx := context.WithoutCancel(ctx)
	turnRec := capsule.TurnRecord{
		TurnSeq:   turnSeq,
		ModelID:   swOutcome.Target.ModelID,
		Effort:    swOutcome.Target.Effort,
		Status:    TurnStatusCompleted,
		Messages:  turnMsgs,
		Usage:     turnUsage,
		CreatedAt: nowUnix,
	}
	ptr, rolled, commitErr := s.cap.AppendTurn(commitCtx, turnRec)
	if commitErr != nil {
		// Preserve the full completed output in hot_cache.json when Capsule append fails (e.g. disk full or ErrRecordTooLarge).
		finalHot := cloneHotCache(activeHot)
		finalHot.Status = TurnStatusError
		finalHot.ErrorText = commitErr.Error()
		finalHot.UpdatedAt = time.Now().Unix()
		if len(assistantParts) > 0 {
			finalHot.Assistant = &provider.Message{
				Role:  provider.RoleAssistant,
				Parts: assistantParts,
			}
		}
		if turnUsage != nil {
			u := cloneUsage(*turnUsage)
			finalHot.Usage = &u
		}
		_ = s.persistHotCacheAtomic(finalHot)
		s.mu.Lock()
		s.hotCache = finalHot
		s.hotCachePersisted = true
		s.hotCacheUnloaded = false
		s.mu.Unlock()
		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: commitErr.Error()})
		return commitErr
	}
	if rolled {
		_ = bridge.EmitEvent(core.KindCapsuleShardRolled, ShardRolledPayload{NewShardNo: ptr.ShardNo + 1})
	}

	// Update cumulative TokenLedger, clear HotCache, and remove hot_cache.json after durable Capsule sink.
	var ledgerJSON string
	s.mu.Lock()
	if turnUsage != nil {
		s.ledger.RecordTurnUsageForModel(swOutcome.Target.ModelID, *turnUsage)
	}
	if raw, mErr := json.Marshal(s.ledger); mErr == nil {
		ledgerJSON = string(raw)
	}
	s.hotCache = nil
	s.hotCachePersisted = false
	s.hotCacheUnloaded = false
	s.mu.Unlock()
	_ = s.clearHotCacheFile()

	autoTitle := ""
	if uErr := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		if strings.TrimSpace(swOutcome.Target.SessionModelID) != "" {
			h.ModelID = strings.TrimSpace(swOutcome.Target.SessionModelID)
		} else if swOutcome.Target.ModelID != "" {
			h.ModelID = swOutcome.Target.ModelID
		}
		if ledgerJSON != "" {
			h.UsageLedgerJSON = ledgerJSON
		}
		if IsPlaceholderTitle(h.Title) {
			autoTitle = deriveSessionTitle(userParts)
			h.Title = autoTitle
		}
	}); uErr != nil {
		return uErr
	}

	updatedHdr, hErr := s.cap.Header()
	if hErr != nil {
		return hErr
	}
	if cErr := s.mgr.catalog.upsert(catalogEntryFromHeader(updatedHdr)); cErr != nil {
		return cErr
	}
	if autoTitle != "" {
		_ = bridge.EmitEvent(core.KindSessionTitled, TitlePayload{Title: autoTitle})
	}
	s.mgr.sync.OnTurnCommitted(commitCtx, s.sid, updatedHdr.ActiveShard)
	s.mgr.sync.OnCatalogChanged(commitCtx, s.sid)

	_ = bridge.EmitEvent(core.KindSessionTurnDone, TurnDonePayload{
		TurnSeq: turnSeq,
		Pointer: ptr,
		Usage:   turnUsage,
	})
	return nil
}

// buildUserParts normalizes SendRequest.Text and SendRequest.Parts into a non-empty typed Part slice.
// buildUserParts 将发送请求中的纯文本与结构化内容块规整为统一的 provider.Part 切片。
func buildUserParts(req SendRequest) []provider.Part {
	if len(req.Parts) > 0 {
		out := make([]provider.Part, len(req.Parts))
		copy(out, req.Parts)
		return out
	}
	trimmed := strings.TrimSpace(req.Text)
	if trimmed == "" {
		return nil
	}
	return []provider.Part{{Kind: provider.PartText, Text: trimmed}}
}

// IsPlaceholderTitle reports whether title is empty or an un-named default placeholder that should be auto-titled.
// IsPlaceholderTitle 判断会话标题是否为空或默认占位名（需要由首轮用户消息自动命名）。
func IsPlaceholderTitle(title string) bool {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "", "new session", "new conversation", "untitled session", "untitled", "新对话", "新建会话":
		return true
	default:
		return false
	}
}

// DeriveTitleFromText produces a concise sidebar title from raw user prompt text, stripping context headers and command prefixes.
// DeriveTitleFromText 从用户提示词文本中提取简洁侧栏标题，自动剥离代码引用头与 /goal 命令前缀。
func DeriveTitleFromText(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "New Session"
	}
	// Strip leading "[Ask ...]" / "[Ref ...]" context blocks prepended by desktop Pro editor chips.
	for strings.HasPrefix(text, "[Ask ") || strings.HasPrefix(text, "[Ref ") {
		if idx := strings.Index(text, "\n\n"); idx >= 0 {
			text = strings.TrimSpace(text[idx+2:])
		} else if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = strings.TrimSpace(text[idx+1:])
		} else {
			break
		}
	}
	// Strip leading "/goal " command wrapper while preserving the actual goal statement.
	if len(text) >= 5 && strings.EqualFold(text[:5], "/goal") && (len(text) == 5 || text[5] == ' ' || text[5] == '\t' || text[5] == '\n') {
		text = strings.TrimSpace(text[5:])
	}
	// Take the first non-empty line, strip leading markdown heading/quote markers, and collapse whitespace.
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>*-\t "))
		if trimmed != "" {
			text = trimmed
			break
		}
	}
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed == "" {
		return "New Session"
	}
	runes := []rune(collapsed)
	if len(runes) > 36 {
		return string(runes[:36]) + "…"
	}
	return collapsed
}

// sanitizeACPToolName normalizes an ACP tool identifier to match ^[A-Za-z0-9_-]{1,64}$ across OpenAI, Anthropic, and Gemini APIs.
// sanitizeACPToolName 将 ACP 工具名称清洗为满足 OpenAI / Anthropic / Gemini 严格校验的 ^[A-Za-z0-9_-]{1,64}$ 合法标识符。
func sanitizeACPToolName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "acp_tool"
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed) && b.Len() < 64; i++ {
		c := trimmed[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	cleaned := strings.Trim(b.String(), "_")
	if cleaned == "" {
		return "acp_tool"
	}
	if len(cleaned) > 64 {
		return cleaned[:64]
	}
	return cleaned
}

// normalizeACPToolArgs guarantees a valid JSON object string for persisted ACP ToolCall.Arguments, preserving human-readable _title.
// normalizeACPToolArgs 保证落盘的 ACP ToolCall.Arguments 恒为合法 JSON 对象字符串，并保留可读 _title 供重开会话还原步骤标题。
func normalizeACPToolArgs(rawInput json.RawMessage, title string) string {
	trimmedTitle := strings.TrimSpace(title)
	trimmedIn := strings.TrimSpace(string(rawInput))
	if trimmedIn != "" && strings.HasPrefix(trimmedIn, "{") && json.Valid([]byte(trimmedIn)) {
		if trimmedTitle == "" {
			return trimmedIn
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmedIn), &obj); err == nil && obj != nil {
			if _, exists := obj["_title"]; !exists {
				obj["_title"] = trimmedTitle
			}
			if encoded, mErr := json.Marshal(obj); mErr == nil {
				return string(encoded)
			}
		}
		return trimmedIn
	}
	if trimmedIn == "" && trimmedTitle == "" {
		return "{}"
	}
	obj := make(map[string]any, 2)
	if trimmedTitle != "" {
		obj["_title"] = trimmedTitle
	}
	if trimmedIn != "" {
		obj["input"] = trimmedIn
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

// deriveSessionTitle produces a concise default sidebar title from the first user message.
// deriveSessionTitle 从首条用户消息中提取简洁的默认侧栏标题。
func deriveSessionTitle(parts []provider.Part) string {
	for _, p := range parts {
		if p.Kind == provider.PartText && strings.TrimSpace(p.Text) != "" {
			return DeriveTitleFromText(p.Text)
		}
	}
	return "New Session"
}

//endregion -----------------------------------------------------------------
