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

// TokenLedger tracks cumulative token usage across restarts and cross-model switches without double-counting.
// TokenLedger 跨重启与跨模型切换累计会话 Token 用量，通过序列去重防止同一运行序列重复累加。
type TokenLedger struct {
	TotalInput      int                       `json:"totalInput"`
	TotalOutput     int                       `json:"totalOutput"`
	TotalCached     int                       `json:"totalCached"`
	TotalCacheWrite int                       `json:"totalCacheWrite"`
	Seen            map[string]provider.Usage `json:"seen,omitempty"`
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
// CreateOptions 指定新建会话的初始标题、工作区/项目归属及默认模型绑定参数。
type CreateOptions struct {
	Title         string
	WorkspaceID   core.WorkspaceID
	ProjectID     core.ProjectID
	MetaID        string
	ModelID       string
	Origin        string
	Effort        provider.Effort
	ContextWindow int
	Caps          provider.Capabilities
}

// SendRequest carries one user turn input and optional runtime callbacks for Session.Send.
// SendRequest 承载单次用户发送的输入内容、系统指令、可用工具及可选交互/摘要回调。
type SendRequest struct {
	Text         string
	Parts        []provider.Part
	Instructions string
	Tools        []provider.ToolDecl
	WorkingDir   string
	ServiceTier  string
	Shape        provider.Shape
	OnInteract   provider.InteractFunc
	Summarizer   capsule.Summarizer
}

// Manager owns session/index.db and caches live Session runtime handles.
// Manager 管辖全局侧栏索引库 session/index.db 并管理活跃会话实例生命周期。
type Manager struct {
	cfg     ManagerConfig
	sync    SyncDriver
	catalog *catalogDB

	mu     sync.Mutex
	open   map[core.SessionID]*Session
	closed bool
}

// Session manages one conversation's state machine, single execution slot, lazy model switch, and Capsule.
// Session 管理单条会话的状态机、单活执行槽位、A->B 懒切换、Token 账本及 Capsule 持久化。
type Session struct {
	mgr *Manager
	sid core.SessionID
	cap *capsule.Capsule
	seq *core.DataSequence

	mu           sync.Mutex
	state        State
	activeModel  SwitchTarget
	pendingModel *SwitchTarget
	ledger       TokenLedger
	cancelTurn   context.CancelFunc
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
	if u.CacheWriteTokens != nil && *u.CacheWriteTokens > 0 {
		l.TotalCacheWrite += *u.CacheWriteTokens
	}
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
		h.CreatedAt = now
		h.UpdatedAt = now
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

// Open returns an existing open Session handle or hydrates it from disk and triggers SyncDriver.OnSessionOpen.
// Open 返回已缓存的活跃 Session 或从磁盘打开对应 Capsule，并通知 SyncDriver 触发按需同步。
func (m *Manager) Open(ctx context.Context, sid core.SessionID) (*Session, error) {
	if err := core.SessionIDValidate(sid); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrSessionClosed
	}
	if existing, ok := m.open[sid]; ok {
		m.mu.Unlock()
		return existing, nil
	}
	m.mu.Unlock()

	dbPath, err := m.cfg.Local.SessionSelfDB(sid)
	if err != nil {
		return nil, err
	}
	if !fileExists(dbPath) {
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

	sess := &Session{
		mgr:   m,
		sid:   sid,
		cap:   capInst,
		seq:   core.NewDataSequence(),
		state: StateIdle,
		activeModel: SwitchTarget{
			ModelID: hdr.ModelID,
			Effort:  hdr.Effort,
		},
		ledger: ledger,
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = capInst.Close()
		return nil, ErrSessionClosed
	}
	if existing, ok := m.open[sid]; ok {
		m.mu.Unlock()
		_ = capInst.Close()
		return existing, nil
	}
	m.open[sid] = sess
	m.mu.Unlock()

	m.sync.OnSessionOpen(ctx, sid)
	return sess, nil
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
		Title:       title,
		WorkspaceID: srcHdr.WorkspaceID,
		ProjectID:   srcHdr.ProjectID,
		MetaID:      srcHdr.MetaID,
		ModelID:     srcHdr.ModelID,
		Effort:      srcHdr.Effort,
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
			ledger.RecordTurnUsage(*cloned.Usage)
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

// Cancel aborts any currently executing turn in this session immediately.
// Cancel 立即中止当前会话正在执行中的模型推理回合。
func (s *Session) Cancel() {
	s.mu.Lock()
	cancel := s.cancelTurn
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Close detaches this Session from Manager and closes its Capsule cleanly.
// Close 将当前会话从 Manager 注销并安全关闭底层 Capsule。
func (s *Session) Close() error {
	s.mgr.mu.Lock()
	delete(s.mgr.open, s.sid)
	s.mgr.mu.Unlock()
	return s.closeInternal()
}

// closeInternal cancels any active turn and closes the underlying Capsule.
// closeInternal 取消进行中回合、标记关闭状态并释放 Capsule 资源。
func (s *Session) closeInternal() error {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancelTurn
	s.state = StateClosed
	s.cancelTurn = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return s.cap.Close()
}

// Send executes one full turn: acquires the single slot, resolves lazy A->B switch & compaction if needed,
// streams provider.ModelData as single-stream DataWitty events, commits turn & ledger durably, and notifies SyncDriver.
// Send 执行完整单轮交互：抢占单活槽位、按需触发 A->B 懒切换与压缩、单流推送 DataWitty、原子落盘并通知同步驱动。
func (s *Session) Send(ctx context.Context, req SendRequest, emitter core.DataEmitter) error {
	userParts := buildUserParts(req)
	if len(userParts) == 0 {
		return ErrEmptyInput
	}
	if s.mgr.cfg.Switcher == nil {
		return fmt.Errorf("%w: provider Switcher is nil", ErrInvalidConfig)
	}

	turnCtx, cancel := context.WithCancel(ctx)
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
	s.state = StateRunning
	s.cancelTurn = cancel
	s.mu.Unlock()

	bridge := NewStreamBridge(s.sid, s.seq, emitter)
	defer func() {
		cancel()
		s.mu.Lock()
		if s.state != StateClosed {
			s.state = StateIdle
		}
		s.cancelTurn = nil
		s.mu.Unlock()
		_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateIdle})
	}()

	// 1. Resolve lazy A->B model switch (sanitize history + normal-quality compaction with B if exceeding B's window).
	swOutcome, err := s.prepareModelBeforeSend(turnCtx, req.Summarizer, bridge)
	if err != nil {
		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: err.Error()})
		return err
	}
	if swOutcome.Target.ModelID == "" {
		return ErrNoModelSelected
	}

	hdr, err := s.cap.Header()
	if err != nil {
		return err
	}
	turnSeq := hdr.LastTurnSeq + 1

	_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateRunning})
	_ = bridge.EmitEvent(core.KindSessionTurnStart, TurnStartPayload{
		TurnSeq: turnSeq,
		ModelID: swOutcome.Target.ModelID,
		Effort:  swOutcome.Target.Effort,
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

	// 3. Stream from Switcher (auto-dispatching StreamBackend vs AgentBackend) and assemble assistant response.
	var (
		textBuf   strings.Builder
		reasonBuf strings.Builder
		opaque    *provider.ReasoningOpaque
		toolCalls []*provider.ToolCall
		turnUsage *provider.Usage
	)

	emitCB := func(d provider.ModelData) error {
		switch d.Kind {
		case provider.DataTextDelta:
			textBuf.WriteString(d.Text)
		case provider.DataTextDone:
			if textBuf.Len() == 0 && d.Text != "" {
				textBuf.WriteString(d.Text)
			}
		case provider.DataReasonDelta:
			reasonBuf.WriteString(d.Text)
		case provider.DataReasonDone:
			if reasonBuf.Len() == 0 && d.Text != "" {
				reasonBuf.WriteString(d.Text)
			}
			if d.Reasoning != nil {
				cp := *d.Reasoning
				opaque = &cp
			}
		case provider.DataToolCallDone:
			if d.ToolCall != nil {
				cp := *d.ToolCall
				toolCalls = append(toolCalls, &cp)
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
	if _, isAgent := s.mgr.cfg.Switcher.AgentBackend(prefix); isAgent {
		err = s.mgr.cfg.Switcher.RunAgent(turnCtx, provReq, emitCB, req.OnInteract)
	} else {
		err = s.mgr.cfg.Switcher.Stream(turnCtx, provReq, emitCB)
	}
	if err != nil {
		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: err.Error()})
		return err
	}

	// 4. Assemble assistant message and commit turn durably into Capsule + TokenLedger + session/index.db.
	var assistantParts []provider.Part
	if reasonBuf.Len() > 0 || opaque != nil {
		assistantParts = append(assistantParts, provider.Part{
			Kind: provider.PartReasoning,
			Reasoning: &provider.ReasoningPart{
				Text:   reasonBuf.String(),
				Opaque: opaque,
			},
		})
	}
	if textBuf.Len() > 0 {
		assistantParts = append(assistantParts, provider.Part{
			Kind: provider.PartText,
			Text: textBuf.String(),
		})
	}
	for _, tc := range toolCalls {
		assistantParts = append(assistantParts, provider.Part{
			Kind:     provider.PartToolCall,
			ToolCall: tc,
		})
	}

	turnMsgs := []provider.Message{userMsg}
	if len(assistantParts) > 0 {
		turnMsgs = append(turnMsgs, provider.Message{
			Role:  provider.RoleAssistant,
			Parts: assistantParts,
		})
	}

	turnRec := capsule.TurnRecord{
		TurnSeq:   turnSeq,
		ModelID:   swOutcome.Target.ModelID,
		Effort:    swOutcome.Target.Effort,
		Messages:  turnMsgs,
		Usage:     turnUsage,
		CreatedAt: time.Now().Unix(),
	}
	ptr, rolled, err := s.cap.AppendTurn(turnCtx, turnRec)
	if err != nil {
		return err
	}
	if rolled {
		_ = bridge.EmitEvent(core.KindCapsuleShardRolled, ShardRolledPayload{NewShardNo: ptr.ShardNo + 1})
	}

	// Update cumulative TokenLedger and auto-title on first turn if title is empty.
	var ledgerJSON string
	s.mu.Lock()
	if turnUsage != nil {
		s.ledger.RecordTurnUsage(*turnUsage)
	}
	if raw, mErr := json.Marshal(s.ledger); mErr == nil {
		ledgerJSON = string(raw)
	}
	s.mu.Unlock()

	autoTitle := ""
	if err := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		if ledgerJSON != "" {
			h.UsageLedgerJSON = ledgerJSON
		}
		if IsPlaceholderTitle(h.Title) {
			autoTitle = deriveSessionTitle(userParts)
			h.Title = autoTitle
		}
	}); err != nil {
		return err
	}

	updatedHdr, err := s.cap.Header()
	if err != nil {
		return err
	}
	if err := s.mgr.catalog.upsert(catalogEntryFromHeader(updatedHdr)); err != nil {
		return err
	}
	if autoTitle != "" {
		_ = bridge.EmitEvent(core.KindSessionTitled, TitlePayload{Title: autoTitle})
	}
	_ = bridge.EmitEvent(core.KindSessionTurnDone, TurnDonePayload{
		TurnSeq: turnSeq,
		Pointer: ptr,
		Usage:   turnUsage,
	})

	s.mgr.sync.OnTurnCommitted(turnCtx, s.sid, updatedHdr.ActiveShard)
	s.mgr.sync.OnCatalogChanged(turnCtx, s.sid)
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
