/*
    WITTYCODE APPLICATION

	SessionService: thin facade over core/session with 24ms DataWitty delta coalescing, lazy A->B switch, and interaction wakeup

    File    : desktop/service/session.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:30
	Note	: Reuses Phase 2 core/session and core/capsule directly; forwards runState changes to optional CompanionNotifier (desktop/aaf).
*/

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/session"
)

// region Constants ---------------------------------------------------------

// DefaultDeltaCoalesceWindow batches rapid consecutive text/reasoning deltas to prevent WebView IPC jitter while maintaining 60fps feel.
// DefaultDeltaCoalesceWindow 将高频连续文本/思考增量按 24ms 窗口微批合并，既保持 60fps 丝滑又大幅压低跨桥开销。
const DefaultDeltaCoalesceWindow = 24 * time.Millisecond

//endregion -----------------------------------------------------------------
// region DTOs --------------------------------------------------------------

// ListCatalogReq filters sidebar session catalog lookups.
// ListCatalogReq 过滤侧栏会话目录列表查询条件。
type ListCatalogReq struct {
	WorkspaceID     string `json:"workspaceId,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	IncludeArchived bool   `json:"includeArchived,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

// SessionCatalogDTO enriches session.CatalogEntry with live runtime state ("idle" | "working" | "asking" | "error" | "done").
// SessionCatalogDTO 在 session/index.db 目录行基础上叠加实时运行态（供 Tab 闪烁与左侧描边使用）。
type SessionCatalogDTO struct {
	SessionID   string `json:"id"`
	Title       string `json:"title"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	ProjectID   string `json:"projectId,omitempty"`
	ModelID     string `json:"modelId,omitempty"`
	Effort      string `json:"effort,omitempty"`
	TurnCount   uint32 `json:"turnCount"`
	Pinned      bool   `json:"pinned"`
	Archived    bool   `json:"archived"`
	RunState    string `json:"runState"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

// CreateSessionReq carries parameters for creating a new persisted session.
// CreateSessionReq 承载新建持久化会话的标题、归属项目及默认模型参数。
type CreateSessionReq struct {
	Title         string `json:"title,omitempty"`
	WorkspaceID   string `json:"workspaceId,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	ModelID       string `json:"modelId"`
	Effort        string `json:"effort,omitempty"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

// SessionDetailDTO returns hydrated 3-turn instant window, cumulative TokenLedger, and live state for one open session.
// SessionDetailDTO 返回单条打开会话的 3 轮秒开窗口、累计 Token 账本与当前运行态。
type SessionDetailDTO struct {
	Catalog SessionCatalogDTO   `json:"catalog"`
	Window  capsule.WindowPage  `json:"window"`
	Usage   session.TokenLedger `json:"usage"`
}

// LoadPageReq requests an older 3-turn page via session_self.db shard byte offsets.
// LoadPageReq 请求向上滚动加载更早 3 轮历史对话的分页参数。
type LoadPageReq struct {
	SessionID     string `json:"sid"`
	BeforeTurnSeq uint32 `json:"beforeTurnSeq"`
	PageSize      int    `json:"pageSize"`
}

// SetSessionProjectReq updates a session's workspace and project association.
// SetSessionProjectReq 承载修改或解除会话项目归属绑定的请求参数。
type SetSessionProjectReq struct {
	SessionID   string `json:"sid"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	ProjectID   string `json:"projectId,omitempty"`
}

// ForkSessionReq creates a full Fork (uptoTurnSeq=0) or turn-anchored Branch (uptoTurnSeq>0) from an existing session.
// ForkSessionReq 承载完整克隆（uptoTurnSeq=0）或按轮次分叉（uptoTurnSeq>0）新会话的参数。
type ForkSessionReq struct {
	SessionID   string `json:"sid"`
	UptoTurnSeq uint32 `json:"uptoTurnSeq,omitempty"`
	Title       string `json:"title,omitempty"`
}

// SelectModelReq queues a lazy A->B model switch target (zero compaction until Send).
// SelectModelReq 注册 A->B 懒切换目标模型（下拉切换时零压缩、零网络开销）。
type SelectModelReq struct {
	SessionID     string `json:"sid"`
	ModelID       string `json:"modelId"`
	Origin        string `json:"origin,omitempty"`
	Effort        string `json:"effort,omitempty"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

// SendTurnReq initiates one streaming turn on an open session.
// SendTurnReq 发起单轮流式对话的输入文本、系统指令、工作目录及可选覆盖模型参数。
type SendTurnReq struct {
	SessionID    string `json:"sid"`
	Text         string `json:"text"`
	Instructions string `json:"instructions,omitempty"`
	WorkingDir   string `json:"workingDir,omitempty"`
	ModelID      string `json:"modelId,omitempty"`
	Effort       string `json:"effort,omitempty"`
}

// SendAckDTO confirms that a streaming turn has been accepted onto the session's single execution slot.
// SendAckDTO 确认本次发送请求已被会话单活执行槽位接收并开始异步推流。
type SendAckDTO struct {
	SessionID string `json:"sid"`
	Accepted  bool   `json:"accepted"`
}

// InteractionOptionDTO mirrors provider.InteractionOption for frontend Asking/Approval cards.
// InteractionOptionDTO 将底层审批/提问可选项投影为前端卡片结构。
type InteractionOptionDTO struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// InteractionEventDTO is emitted on EventInteract when an external ACP agent asks for user confirmation.
// InteractionEventDTO 在外部 ACP 代理发起权限审批或提问时通过 EventInteract 推送给前端。
type InteractionEventDTO struct {
	SessionID string                 `json:"sid"`
	CallID    string                 `json:"callId"`
	Kind      string                 `json:"kind"`
	Title     string                 `json:"title"`
	Detail    string                 `json:"detail,omitempty"`
	Options   []InteractionOptionDTO `json:"options,omitempty"`
}

// ResolveInteractionReq delivers the user's decision back to a blocked provider.InteractFunc call.
// ResolveInteractionReq 将用户在前端作出的审批或自由回答结果回传唤醒阻塞中的 ACP 调用。
type ResolveInteractionReq struct {
	SessionID string            `json:"sid"`
	CallID    string            `json:"callId"`
	Action    string            `json:"action"`
	OptionID  string            `json:"optionId,omitempty"`
	Answers   map[string]string `json:"answers,omitempty"`
}

//endregion -----------------------------------------------------------------
// region Session Service ---------------------------------------------------

// Session exposes core/session lifecycle, 3-turn hydration, streaming Send with delta coalescing, and interaction resolution.
// Session 封装核心会话生命周期、3 轮秒开翻页、带 24ms 增量合并的单流发送以及交互审批唤醒能力。
type Session struct {
	local          *core.DataLocal
	router         *locale.Router
	mgr            *session.Manager
	switcher       *provider.Switcher
	events         EventSink
	companion      CompanionNotifier
	coalesceWindow time.Duration

	mu             sync.Mutex
	runStates      map[core.SessionID]string
	selectedModels map[core.SessionID]session.SwitchTarget
	pending        map[string]chan provider.InteractionDecision
}

// NewSession constructs a Session service backed by core/session.Manager.
// NewSession 构造绑定 core/session.Manager、事件通道与可选伴侣通知器的 Session 服务。
func NewSession(
	local *core.DataLocal,
	router *locale.Router,
	mgr *session.Manager,
	switcher *provider.Switcher,
	events EventSink,
	companion CompanionNotifier,
) *Session {
	return &Session{
		local:          local,
		router:         router,
		mgr:            mgr,
		switcher:       switcher,
		events:         events,
		companion:      companion,
		coalesceWindow: DefaultDeltaCoalesceWindow,
		runStates:      make(map[core.SessionID]string),
		selectedModels: make(map[core.SessionID]session.SwitchTarget),
		pending:        make(map[string]chan provider.InteractionDecision),
	}
}

// ListCatalog queries session/index.db and overlays live in-memory runState for sidebar & Chrome tabs.
// ListCatalog 从 session/index.db 读取侧栏会话列表并叠加实时运行态。
func (s *Session) ListCatalog(ctx context.Context, req ListCatalogReq) ([]SessionCatalogDTO, error) {
	if s.mgr == nil {
		return []SessionCatalogDTO{}, nil
	}
	var wid core.WorkspaceID
	if strings.TrimSpace(req.WorkspaceID) != "" {
		parsed, err := core.WorkspaceIDParse(req.WorkspaceID)
		if err != nil {
			return nil, err
		}
		wid = parsed
	}
	var pid core.ProjectID
	if strings.TrimSpace(req.ProjectID) != "" {
		parsed, err := core.ProjectIDParse(req.ProjectID)
		if err != nil {
			return nil, err
		}
		pid = parsed
	}
	entries, err := s.mgr.List(ctx, session.ListFilter{
		WorkspaceID:     wid,
		ProjectID:       pid,
		IncludeArchived: req.IncludeArchived,
		Limit:           req.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]SessionCatalogDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, s.catalogDTO(e))
	}
	return out, nil
}

// Create allocates a new persisted session, initializes its Capsule, and returns its initial detail snapshot.
// Create 创建并落盘一条新会话，返回初始化后的目录摘要、空窗口与账本。
func (s *Session) Create(ctx context.Context, req CreateSessionReq) (SessionDetailDTO, error) {
	if s.mgr == nil {
		return SessionDetailDTO{}, fmt.Errorf("session manager is not configured")
	}
	title := strings.TrimSpace(req.Title)
	if session.IsPlaceholderTitle(title) {
		title = ""
	}
	opts := session.CreateOptions{
		Title:         title,
		ModelID:       strings.TrimSpace(req.ModelID),
		Effort:        provider.NormalizeEffort(req.Effort),
		ContextWindow: req.ContextWindow,
	}
	if strings.TrimSpace(req.WorkspaceID) != "" {
		wid, err := core.WorkspaceIDParse(req.WorkspaceID)
		if err != nil {
			return SessionDetailDTO{}, err
		}
		opts.WorkspaceID = wid
	}
	if strings.TrimSpace(req.ProjectID) != "" {
		pid, err := core.ProjectIDParse(req.ProjectID)
		if err != nil {
			return SessionDetailDTO{}, err
		}
		opts.ProjectID = pid
	}

	sess, err := s.mgr.Create(ctx, opts)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	return s.hydrateDetail(sess)
}

// Open hydrates one session's latest 3 turns from current_window.jsonl plus its cumulative TokenLedger.
// Open 秒开加载指定会话的最新 3 轮窗口与跨模型累计 Token 账本；若历史会话仍为占位标题且已有对话则自动补全真实标题。
func (s *Session) Open(ctx context.Context, sidStr string) (SessionDetailDTO, error) {
	sess, err := s.openValidated(ctx, sidStr)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	detail, err := s.hydrateDetail(sess)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	if session.IsPlaceholderTitle(detail.Catalog.Title) && len(detail.Window.Turns) > 0 {
		for _, turn := range detail.Window.Turns {
			var parts []string
			for _, b := range turn.UserBlocks {
				if strings.TrimSpace(b.Text) != "" {
					parts = append(parts, b.Text)
				}
			}
			if len(parts) == 0 {
				continue
			}
			derived := session.DeriveTitleFromText(strings.Join(parts, "\n"))
			if !session.IsPlaceholderTitle(derived) {
				if rErr := s.mgr.Rename(ctx, sess.ID(), derived); rErr == nil {
					detail.Catalog.Title = derived
				}
			}
			break
		}
	}
	return detail, nil
}

// LoadPageBefore loads up to PageSize (default 3) older turns before BeforeTurnSeq.
// LoadPageBefore 向上懒加载更早一页（默认 3 轮）历史对话记录。
func (s *Session) LoadPageBefore(ctx context.Context, req LoadPageReq) (capsule.WindowPage, error) {
	sess, err := s.openValidated(ctx, req.SessionID)
	if err != nil {
		return capsule.WindowPage{}, err
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 3
	}
	return sess.LoadPageBefore(ctx, req.BeforeTurnSeq, pageSize)
}

// Rename updates a session's display title across both session_self.db and session/index.db.
// Rename 同步更新单会话头与侧栏目录中的会话标题。
func (s *Session) Rename(ctx context.Context, sidStr, title string) error {
	sid, err := s.parseSID(sidStr)
	if err != nil {
		return err
	}
	return s.mgr.Rename(ctx, sid, title)
}

// SetPinned toggles a session's pinned state in the sidebar catalog.
// SetPinned 切换会话在左侧栏的置顶状态。
func (s *Session) SetPinned(ctx context.Context, sidStr string, pinned bool) error {
	sid, err := s.parseSID(sidStr)
	if err != nil {
		return err
	}
	return s.mgr.SetPinned(ctx, sid, pinned)
}

// SetArchived toggles a session's archived state.
// SetArchived 切换会话的归档状态。
func (s *Session) SetArchived(ctx context.Context, sidStr string, archived bool) error {
	sid, err := s.parseSID(sidStr)
	if err != nil {
		return err
	}
	return s.mgr.SetArchived(ctx, sid, archived)
}

// SetProject binds or unbinds a persisted session's project and workspace ownership.
// SetProject 更新或解除已有会话的工作区与项目归属，并返回更新后的目录摘要。
func (s *Session) SetProject(ctx context.Context, req SetSessionProjectReq) (SessionCatalogDTO, error) {
	sid, err := s.parseSID(req.SessionID)
	if err != nil {
		return SessionCatalogDTO{}, err
	}
	var wid core.WorkspaceID
	if strings.TrimSpace(req.WorkspaceID) != "" {
		parsed, pErr := core.WorkspaceIDParse(strings.TrimSpace(req.WorkspaceID))
		if pErr != nil {
			return SessionCatalogDTO{}, pErr
		}
		wid = parsed
	}
	var pid core.ProjectID
	if strings.TrimSpace(req.ProjectID) != "" {
		parsed, pErr := core.ProjectIDParse(strings.TrimSpace(req.ProjectID))
		if pErr != nil {
			return SessionCatalogDTO{}, pErr
		}
		pid = parsed
	}
	if err := s.mgr.SetProject(ctx, sid, wid, pid); err != nil {
		return SessionCatalogDTO{}, err
	}
	sess, err := s.openValidated(ctx, string(sid))
	if err != nil {
		return SessionCatalogDTO{}, err
	}
	detail, err := s.hydrateDetail(sess)
	if err != nil {
		return SessionCatalogDTO{}, err
	}
	return detail.Catalog, nil
}

// Fork clones or branches an existing session up to req.UptoTurnSeq (0 for full Fork) and returns the hydrated new session.
// Fork 克隆或按指定轮次分叉已有会话，并返回新会话的完整详情 DTO。
func (s *Session) Fork(ctx context.Context, req ForkSessionReq) (SessionDetailDTO, error) {
	sid, err := s.parseSID(req.SessionID)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	cloned, err := s.mgr.Fork(ctx, sid, req.UptoTurnSeq, req.Title)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	return s.hydrateDetail(cloned)
}

// Delete soft-deletes a session with a PGV-compatible tombstone and removes its cached runtime state.
// Delete 软删除指定会话并清理内存中的运行状态缓存。
func (s *Session) Delete(ctx context.Context, sidStr string) error {
	sid, err := s.parseSID(sidStr)
	if err != nil {
		return err
	}
	if err := s.mgr.Delete(ctx, sid); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.runStates, sid)
	delete(s.selectedModels, sid)
	s.mu.Unlock()
	return nil
}

// SelectModel queues a lazy A->B model switch target on the open session without triggering compaction.
// SelectModel 在目标会话上懒注册切换模型（下拉选中时不触发压缩与网络请求），并缓存为 UI 权威选型防止切页或重开回弹。
func (s *Session) SelectModel(ctx context.Context, req SelectModelReq) error {
	sess, err := s.openValidated(ctx, req.SessionID)
	if err != nil {
		return err
	}
	target := session.SwitchTarget{
		ModelID:       strings.TrimSpace(req.ModelID),
		Origin:        strings.TrimSpace(req.Origin),
		Effort:        provider.NormalizeEffort(req.Effort),
		ContextWindow: req.ContextWindow,
	}
	sess.SelectModel(target)
	if target.ModelID != "" {
		s.mu.Lock()
		s.selectedModels[sess.ID()] = target
		s.mu.Unlock()
	}
	return nil
}

// Send launches one asynchronous turn on the session's single slot, coalescing rapid deltas onto EventDataWitty.
// Send 在单活槽位上异步启动一轮推理，按 24ms 窗口微批合并文本增量推送到 EventDataWitty，并镜像状态给伴侣。
func (s *Session) Send(ctx context.Context, req SendTurnReq) (SendAckDTO, error) {
	sess, err := s.openValidated(ctx, req.SessionID)
	if err != nil {
		return SendAckDTO{}, err
	}
	sid := sess.ID()
	hdr, _ := sess.Header()

	// Atomically check-and-reserve the single turn slot under s.mu to prevent TOCTOU double-Send races.
	s.mu.Lock()
	curState := s.runStates[sid]
	if curState == "working" || curState == "asking" || sess.State() != session.StateIdle {
		s.mu.Unlock()
		return SendAckDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.session_busy"))
	}
	if strings.TrimSpace(req.ModelID) != "" {
		target := session.SwitchTarget{
			ModelID: strings.TrimSpace(req.ModelID),
			Effort:  provider.NormalizeEffort(req.Effort),
		}
		sess.SelectModel(target)
		s.selectedModels[sid] = target
	}
	s.runStates[sid] = "working"
	s.mu.Unlock()

	if s.companion != nil {
		go s.companion.EmitSessionState(ctx, string(sid), "working", hdr.Title, "Streaming response")
	}

	coalescer := newDeltaCoalescer(s.coalesceWindow, func(env core.DataWitty) {
		emitEvent(s.events, EventDataWitty, env)
	})

	turnCtx := context.WithoutCancel(ctx)
	go func() {
		defer coalescer.Flush()

		sendReq := session.SendRequest{
			Text:         req.Text,
			Instructions: req.Instructions,
			WorkingDir:   req.WorkingDir,
			Shape: provider.Shape{
				ReasoningSummary:   "auto",
				EncryptedReasoning: true,
				CacheKey:           true,
				ParallelToolCalls:  true,
			},
			OnInteract: func(iCtx context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
				return s.awaitInteraction(iCtx, sid, hdr.Title, ir)
			},
		}

		sendErr := sess.Send(turnCtx, sendReq, coalescer)
		coalescer.Flush()
		curTitle := hdr.Title
		if freshHdr, hErr := sess.Header(); hErr == nil && strings.TrimSpace(freshHdr.Title) != "" {
			curTitle = freshHdr.Title
		}

		if sendErr != nil {
			if errors.Is(sendErr, session.ErrSessionBusy) {
				return
			}
			if errors.Is(sendErr, context.Canceled) {
				s.setRunState(context.Background(), sid, "idle", curTitle, "Cancelled")
				return
			}
			s.setRunState(context.Background(), sid, "error", curTitle, sendErr.Error())
			return
		}
		s.setRunState(context.Background(), sid, "done", curTitle, "Turn completed")
	}()

	return SendAckDTO{SessionID: string(sid), Accepted: true}, nil
}

// Cancel aborts an in-progress turn on sidStr immediately.
// Cancel 立即中止指定会话当前正在执行中的推理回合。
func (s *Session) Cancel(ctx context.Context, sidStr string) error {
	sess, err := s.openValidated(ctx, sidStr)
	if err != nil {
		return err
	}
	sess.Cancel()
	return nil
}

// ResolveInteraction wakes a blocked provider.InteractFunc waiting on callId with the user's choice or answer.
// ResolveInteraction 用前端提交的审批或回答结果唤醒对应 callId 的阻塞交互通道。
func (s *Session) ResolveInteraction(req ResolveInteractionReq) error {
	key := interactionKey(req.SessionID, req.CallID)
	s.mu.Lock()
	ch, ok := s.pending[key]
	if ok {
		delete(s.pending, key)
	}
	s.mu.Unlock()
	if !ok {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.interaction_not_found", locale.NewArg("id", req.CallID)))
	}
	decision := provider.InteractionDecision{
		Action:   provider.InteractionAction(strings.TrimSpace(req.Action)),
		OptionID: strings.TrimSpace(req.OptionID),
		Answers:  req.Answers,
	}
	select {
	case ch <- decision:
	default:
	}
	return nil
}

// awaitInteraction registers a one-shot decision channel, emits EventInteract, and blocks until resolved or cancelled.
// awaitInteraction 注册一次性审批通道、向前端推送 EventInteract 并等待用户确认或上下文取消。
func (s *Session) awaitInteraction(
	ctx context.Context,
	sid core.SessionID,
	title string,
	ir provider.InteractionRequest,
) (provider.InteractionDecision, error) {
	callID := strings.TrimSpace(ir.CallID)
	if callID == "" {
		callID = fmt.Sprintf("ask-%d", time.Now().UnixNano())
	}
	key := interactionKey(string(sid), callID)
	ch := make(chan provider.InteractionDecision, 1)

	s.mu.Lock()
	s.pending[key] = ch
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, key)
		s.mu.Unlock()
	}()

	opts := make([]InteractionOptionDTO, 0, len(ir.Options))
	for _, o := range ir.Options {
		opts = append(opts, InteractionOptionDTO{ID: o.ID, Label: o.Label, Description: o.Description})
	}
	s.setRunState(ctx, sid, "asking", title, ir.Title)
	emitEvent(s.events, EventInteract, InteractionEventDTO{
		SessionID: string(sid),
		CallID:    callID,
		Kind:      string(ir.Kind),
		Title:     ir.Title,
		Detail:    ir.Detail,
		Options:   opts,
	})

	select {
	case dec := <-ch:
		s.setRunState(ctx, sid, "working", title, "Resumed")
		return dec, nil
	case <-ctx.Done():
		return provider.InteractionDecision{Action: provider.ActionCancel}, ctx.Err()
	}
}

// openValidated validates sidStr and opens the corresponding Session handle from core/session.Manager.
// openValidated 校验会话 ID 并从 core/session.Manager 打开对应会话句柄。
func (s *Session) openValidated(ctx context.Context, sidStr string) (*session.Session, error) {
	if s.mgr == nil {
		return nil, fmt.Errorf("session manager is not configured")
	}
	sid, err := s.parseSID(sidStr)
	if err != nil {
		return nil, err
	}
	sess, err := s.mgr.Open(ctx, sid)
	if err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			return nil, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.session_not_found", locale.NewArg("id", sidStr)))
		}
		return nil, err
	}
	return sess, nil
}

// parseSID parses and validates a SessionID string, returning a localized error on failure.
// parseSID 校验会话 ID 格式合法性并在非法时返回本地化错误。
func (s *Session) parseSID(sidStr string) (core.SessionID, error) {
	sid, err := core.SessionIDParse(strings.TrimSpace(sidStr))
	if err != nil {
		return "", formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.session_not_found", locale.NewArg("id", sidStr)))
	}
	return sid, nil
}

// hydrateDetail assembles SessionDetailDTO from an open core/session.Session handle.
// hydrateDetail 从已打开的会话句柄构建包含目录摘要、3 轮窗口与 Token 账本的完整详情 DTO。
func (s *Session) hydrateDetail(sess *session.Session) (SessionDetailDTO, error) {
	hdr, err := sess.Header()
	if err != nil {
		return SessionDetailDTO{}, err
	}
	win, err := sess.LoadWindow()
	if err != nil {
		return SessionDetailDTO{}, err
	}
	cat := s.catalogDTO(session.CatalogEntry{
		SessionID:   hdr.SessionID,
		Title:       hdr.Title,
		WorkspaceID: hdr.WorkspaceID,
		ProjectID:   hdr.ProjectID,
		ModelID:     hdr.ModelID,
		Effort:      hdr.Effort,
		TurnCount:   hdr.TurnCount,
		Pinned:      hdr.Pinned,
		Archived:    hdr.Archived,
		CreatedAt:   hdr.CreatedAt,
		UpdatedAt:   hdr.UpdatedAt,
	})
	return SessionDetailDTO{
		Catalog: cat,
		Window:  win,
		Usage:   sess.Usage(),
	}, nil
}

// catalogDTO maps session.CatalogEntry into SessionCatalogDTO with overlaid live runState.
// catalogDTO 将底层目录行转换为叠加实时运行态的前端 SessionCatalogDTO。
func (s *Session) catalogDTO(e session.CatalogEntry) SessionCatalogDTO {
	s.mu.Lock()
	rs := s.runStates[e.SessionID]
	sel, hasSel := s.selectedModels[e.SessionID]
	s.mu.Unlock()
	if rs == "" {
		rs = "idle"
	}
	modelID := e.ModelID
	effort := string(e.Effort)
	if hasSel && sel.ModelID != "" {
		modelID = sel.ModelID
		if sel.Effort != "" {
			effort = string(sel.Effort)
		}
	}
	return SessionCatalogDTO{
		SessionID:   string(e.SessionID),
		Title:       e.Title,
		WorkspaceID: string(e.WorkspaceID),
		ProjectID:   string(e.ProjectID),
		ModelID:     modelID,
		Effort:      effort,
		TurnCount:   e.TurnCount,
		Pinned:      e.Pinned,
		Archived:    e.Archived,
		RunState:    rs,
		CreatedAt:   e.CreatedAt,
		UpdatedAt:   e.UpdatedAt,
	}
}

// setRunState records a session's UI runState and mirrors it non-blockingly to CompanionNotifier.
// setRunState 更新会话运行态并异步通知外部伴侣接口（不阻塞主推理流）。
func (s *Session) setRunState(ctx context.Context, sid core.SessionID, state, title, detail string) {
	s.mu.Lock()
	s.runStates[sid] = state
	s.mu.Unlock()

	if s.companion != nil {
		go s.companion.EmitSessionState(ctx, string(sid), state, title, detail)
	}
}

// interactionKey builds the lookup key for pending interaction resolution channels.
// interactionKey 拼接会话 ID 与调用 ID 作为挂起交互通道的唯一键。
func interactionKey(sid, callID string) string {
	return strings.TrimSpace(sid) + "::" + strings.TrimSpace(callID)
}

//endregion -----------------------------------------------------------------
// region Delta Coalescer ---------------------------------------------------

// deltaCoalescer batches rapid consecutive ModelTextDelta / ModelReasonDelta DataWitty frames over a short time window
// while flushing immediately before any non-delta event to preserve strict DataSequence ordering.
// deltaCoalescer 在短时间窗口内合并连续的文本/思考增量帧，遇到任何非增量事件立即冲刷以严格保序。
type deltaCoalescer struct {
	window time.Duration
	send   func(core.DataWitty)

	mu        sync.Mutex
	hasBuf    bool
	bufEnv    core.DataWitty
	bufData   provider.ModelData
	lastFlush time.Time
	timer     *time.Timer
}

// newDeltaCoalescer constructs a coalescer with the given flush window.
// newDeltaCoalescer 构造指定合并时间窗的增量微批合并器。
func newDeltaCoalescer(window time.Duration, send func(core.DataWitty)) *deltaCoalescer {
	return &deltaCoalescer{
		window:    window,
		send:      send,
		lastFlush: time.Now(),
	}
}

// Emit ingests one validated DataWitty envelope from core/session.Session.Send.
// Emit 接收来自核心会话流的单条 DataWitty 信封，按需合并连续增量或立即透传。
func (c *deltaCoalescer) Emit(ctx context.Context, env core.DataWitty) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	isDelta := env.Kind == core.KindModelTextDelta || env.Kind == core.KindModelReasonDelta
	md, ok := env.Payload.(provider.ModelData)
	if !isDelta || !ok {
		c.flushLocked()
		c.send(env)
		return nil
	}

	if c.hasBuf && c.bufEnv.Kind == env.Kind && c.bufEnv.SessionID == env.SessionID {
		c.bufData.Text += md.Text
		c.bufEnv.Seq = env.Seq
		c.bufEnv.Timestamp = env.Timestamp
		c.bufEnv.Payload = c.bufData
		if time.Since(c.lastFlush) >= c.window {
			c.flushLocked()
		}
		return nil
	}

	c.flushLocked()
	c.hasBuf = true
	c.bufEnv = env
	c.bufData = md
	if c.window <= 0 {
		c.flushLocked()
	} else {
		c.timer = time.AfterFunc(c.window, c.Flush)
	}
	return nil
}

// Flush delivers any buffered coalesced delta immediately.
// Flush 立即将当前缓存中的合并增量推送给下游消费端。
func (c *deltaCoalescer) Flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.flushLocked()
}

// flushLocked sends the buffered delta while holding c.mu.
// flushLocked 在持锁状态下冲刷合并缓冲并重置计时起点。
func (c *deltaCoalescer) flushLocked() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if !c.hasBuf {
		return
	}
	c.hasBuf = false
	c.lastFlush = time.Now()
	c.send(c.bufEnv)
}

//endregion -----------------------------------------------------------------
