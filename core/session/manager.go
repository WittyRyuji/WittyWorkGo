/*
    WITTYCODE APPLICATION

	Session Manager lifecycle, catalog CRUD, fork, soft-delete, and inactive HotCache unloading

    File    : core/session/manager.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 03:35
	Note	: Pure Go layer 2 session runtime; split cleanly from session.go per docs/go_style_guide.md.
*/

package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"wittycode/core/drive"
	"wittycode/core/filesystem"
	"wittycode/core/lattice"

	"wittycode/core"
	"wittycode/core/capsule"
)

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
	children := &childRegistry{roots: make(map[core.SessionID]core.SessionID)}
	resources, err := openResources(cfg.Local, children)
	if err != nil {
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
	watch, cancel := context.WithCancel(context.Background())
	m := &Manager{children: children, pool: lattice.NewPool(), project: drive.NewProjectMap(), io: filesystem.NewScheduler(), cancelWatch: cancel,
		resources: resources,
		cfg:       cfg,
		sync:      drv,
		catalog:   cat,
		open:      make(map[core.SessionID]*Session),
		opening:   make(map[core.SessionID]*openCall),
	}
	m.watchers.Go(func() { m.pool.Watch(watch) })
	return m, nil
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

	// Close all open sessions concurrently so exit latency never multiplies serially across open sessions.
	var (
		wg    sync.WaitGroup
		errMu sync.Mutex
		errs  []error
	)
	for _, s := range sessions {
		sess := s
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := sess.closeInternal(); err != nil {
				errMu.Lock()
				errs = append(errs, err)
				errMu.Unlock()
			}
		}()
	}
	wg.Wait()
	m.cancelWatch()
	m.watchers.Wait()
	m.io.Close()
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

	capCfg := capsule.Config{Local: m.cfg.Local, SessionID: sid, IO: m.io, RootWriter: m.rootWriter(sid)}
	if m.cfg.CapsuleConfig != nil {
		m.cfg.CapsuleConfig(&capCfg)
	}
	capInst, err := capsule.New(capCfg)
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	if err := capInst.UpdateHeader(func(h *capsule.SessionHeader) {
		h.RootSID = sid
		h.Title = strings.TrimSpace(opts.Title)
		h.WorkspaceID = opts.WorkspaceID
		h.ProjectID = opts.ProjectID
		h.MetaID = strings.TrimSpace(opts.MetaID)
		h.ModelID = strings.TrimSpace(opts.ModelID)
		h.Effort = opts.Effort
		h.ContextWindow = opts.ContextWindow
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
		mgr: m, local: m.cfg.Local,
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
		if sess.cap.RootID() == sid {
			m.sync.OnSessionOpen(ctx, sid)
		}
		return sess, nil
	}
}

// openFromDisk hydrates one Session handle and its Capsule from local disk without touching Manager.open.
// openFromDisk 从本地磁盘加载单个会话的 Capsule、Token 账本与有效热回合，不直接修改 Manager.open 映射表。
func (m *Manager) openFromDisk(ctx context.Context, sid core.SessionID) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	local, root, err := m.children.resolve(m.cfg.Local, sid)
	if err != nil {
		return nil, err
	}
	dbPath, err := local.SessionSelfDB(sid)
	if err != nil {
		return nil, err
	}
	metaPath, err := local.SessionMetaFile(sid)
	if err != nil {
		return nil, err
	}
	if !fileExists(metaPath) && !fileExists(dbPath) {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
	}

	capCfg := capsule.Config{Local: local, SessionID: sid, IO: m.io, RootWriter: m.rootWriter(sid)}
	if root != sid {
		owner, e := m.Open(ctx, root)
		if e != nil {
			return nil, e
		}
		capCfg.Root = owner.cap
	}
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
				if ledger.SubInput == 0 && ledger.SubOutput == 0 && ledger.SubCached == 0 && ledger.SubCacheWrite == 0 {
					ledger.SubInput = rebuilt.SubInput
					ledger.SubOutput = rebuilt.SubOutput
					ledger.SubCached = rebuilt.SubCached
					ledger.SubCacheWrite = rebuilt.SubCacheWrite
					ledger.SubHasCacheWrite = rebuilt.SubHasCacheWrite
				}
				if raw, mErr := json.Marshal(ledger); mErr == nil {
					_ = capInst.UpdateHeader(func(h *capsule.SessionHeader) {
						h.UsageLedgerJSON = string(raw)
					})
				}
			}
		}
	}

	recoveredHot, _ := loadHotCacheFromDisk(local, sid)
	if recoveredHot != nil && recoveredHot.TurnSeq > 0 && recoveredHot.TurnSeq <= hdr.LastTurnSeq {
		// Turn already committed durably to Capsule before a prior crash removed hot_cache.json; discard stale copy to prevent duplicates.
		recoveredHot = nil
		_ = removeHotCacheFile(local, sid)
	}

	opened := &Session{
		mgr: m, local: local,
		sid:   sid,
		cap:   capInst,
		seq:   core.NewDataSequence(),
		state: StateIdle,
		activeModel: SwitchTarget{
			ModelID:       hdr.ModelID,
			Effort:        hdr.Effort,
			ContextWindow: hdr.ContextWindow,
		},
		ledger:            ledger,
		hotCache:          recoveredHot,
		hotCachePersisted: recoveredHot != nil,
	}
	if err = opened.restoreRun(); err != nil {
		_ = capInst.Close()
		return nil, err
	}
	opened.restoreCompaction(ctx)
	_ = opened.cleanRuntime(ctx, false)
	return opened, nil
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

	forkCtxWindow := srcHdr.ContextWindow
	if forkCtxWindow <= 0 && !strings.EqualFold(strings.TrimSpace(srcHdr.ModelID), "Fusion") {
		if eff := src.EffectiveTargetRaw(); eff.ContextWindow > 0 && strings.EqualFold(strings.TrimSpace(eff.ModelID), strings.TrimSpace(srcHdr.ModelID)) {
			forkCtxWindow = eff.ContextWindow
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
		ContextWindow:  forkCtxWindow,
	})
	if err != nil {
		return nil, err
	}

	cleanupDst := func() {
		if dErr := m.Delete(context.WithoutCancel(ctx), dst.sid); dErr != nil {
			m.mu.Lock()
			delete(m.open, dst.sid)
			m.mu.Unlock()
			dst.mu.Lock()
			dst.deleted = true
			dst.mu.Unlock()
			_ = dst.closeInternal()
			_ = removeHotCacheFile(m.cfg.Local, dst.sid)
		}
	}

	var ledger TokenLedger
	for idx, tr := range turns {
		cloned := tr
		cloned.TurnSeq = uint32(idx + 1)
		cloned.ContextMessages = capsule.TurnContext(cloned)
		if _, _, err := dst.cap.AppendTurn(ctx, cloned); err != nil {
			cleanupDst()
			return nil, err
		}
		if cloned.Usage != nil {
			ledger.RecordTurnUsageForModel(cloned.ModelID, *cloned.Usage)
		}
	}

	rawLedger, _ := json.Marshal(ledger)
	if err := dst.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		if len(rawLedger) > 0 {
			h.UsageLedgerJSON = string(rawLedger)
		}
	}); err != nil {
		cleanupDst()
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
	m.treeMu.Lock()
	defer m.treeMu.Unlock()
	if err := m.protectChildren(sid); err != nil {
		return err
	}
	local, _, e := m.children.resolve(m.cfg.Local, sid)
	if e != nil {
		return e
	}
	if err := m.resources.CloseSession(ctx, sid, true); err != nil {
		return err
	}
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
		sess.mu.Lock()
		sess.deleted = true
		sess.mu.Unlock()
		_ = sess.closeInternal()
		_ = sess.clearHotCacheFile()
	} else {
		_ = removeHotCacheFile(local, sid)
	}
	dir, e := local.SessionRuntime(sid)
	if e != nil {
		return e
	}
	if e = os.RemoveAll(dir); e != nil {
		return e
	}
	path, e := local.SessionCheckpoint(sid)
	if e != nil {
		return e
	}
	if e = os.Remove(path); e != nil && !os.IsNotExist(e) {
		return e
	}
	return nil
}

// RebuildCatalog scans session/*/session.json (falling back to legacy session_self.db) to rebuild session/index.db after corruption or migration.
// RebuildCatalog 扫描 session/*/session.json（兼容旧版 session_self.db）重建全局侧栏索引库 session/index.db。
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

// region HotCache Memory Housekeeping --------------------------------------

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

//endregion -----------------------------------------------------------------

// rootWriter keeps a single physical writer per root even when its UI view is closed.
// rootWriter 在主界面关闭后依然维持同一物理写入锁。
func (m *Manager) rootWriter(sid core.SessionID) *sync.Mutex {
	v, _ := m.rootWriters.LoadOrStore(sid, new(sync.Mutex))
	return v.(*sync.Mutex)
}
