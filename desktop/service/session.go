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
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	SessionID      string `json:"id"`
	Title          string `json:"title"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	TurnCount      uint32 `json:"turnCount"`
	Pinned         bool   `json:"pinned"`
	Archived       bool   `json:"archived"`
	RunState       string `json:"runState"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
	LastOpenedAt   int64  `json:"lastOpenedAt,omitempty"`
}

// CreateSessionReq carries parameters for creating a new persisted session.
// CreateSessionReq 承载新建持久化会话的标题、归属项目、默认模型及执行权限策略参数。
type CreateSessionReq struct {
	Title          string `json:"title,omitempty"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
	ModelID        string `json:"modelId"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	ContextWindow  int    `json:"contextWindow,omitempty"`
}

// SessionDetailDTO returns hydrated 3-turn instant window, optional active or uncommitted HotCache, cumulative TokenLedger, and live state for one open session.
// SessionDetailDTO 返回单条打开会话的 3 轮秒开窗口、可选进行中或未下沉热回合快照、累计 Token 账本与当前运行态。
type SessionDetailDTO struct {
	Catalog     SessionCatalogDTO        `json:"catalog"`
	Window      capsule.WindowPage       `json:"window"`
	Usage       session.TokenLedger      `json:"usage"`
	ActiveTurn  *capsule.WindowTurn      `json:"activeTurn,omitempty"`
	PendingTurn *session.PendingTurnView `json:"pendingTurn,omitempty"`
}

// RetryTurnReq requests an in-place retry of the session's uncommitted failed or cancelled HotCache.
// RetryTurnReq 请求原地重跑指定会话当前未下沉的失败或中断热回合（支持去附件纯文本重试、模型覆盖、Fusion 持久模式与权限档位）。
type RetryTurnReq struct {
	SessionID        string `json:"sid"`
	StripAttachments bool   `json:"stripAttachments,omitempty"`
	ModelID          string `json:"modelId,omitempty"`
	SessionModelID   string `json:"sessionModelId,omitempty"`
	Effort           string `json:"effort,omitempty"`
	PermissionMode   string `json:"permissionMode,omitempty"`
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

// SelectModelReq queues a lazy A->B model switch target (zero compaction until Send) and optionally updates the session permission mode.
// SelectModelReq 注册 A->B 懒切换目标模型或持久会话模式（如 "Fusion"），并可同步更新会话执行权限策略（Ask/Auto/Full）。
type SelectModelReq struct {
	SessionID      string `json:"sid"`
	ModelID        string `json:"modelId"`
	Origin         string `json:"origin,omitempty"`
	Effort         string `json:"effort,omitempty"`
	ContextWindow  int    `json:"contextWindow,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
}

// VideoFrameDTO carries one browser-extracted video keyframe with its timestamp label and JPEG DataURL.
// VideoFrameDTO 承载前端 WebView 原生抽取的单帧视频关键帧（时间戳标签与 JPEG DataURL）。
type VideoFrameDTO struct {
	Label   string `json:"label"`
	DataURL string `json:"dataUrl"`
}

// AttachmentDTO carries one user-attached image, video (with optional browser-extracted frames), or text file to Session.Send.
// AttachmentDTO 承载桌面输入框附加的图片、视频（含可选前端 WebView 已抽取关键帧）或文本文件数据，用于构建多模态 provider.Part。
type AttachmentDTO struct {
	Name        string          `json:"name"`
	MimeType    string          `json:"mimeType,omitempty"`
	SizeLabel   string          `json:"sizeLabel,omitempty"`
	DataURL     string          `json:"dataUrl,omitempty"`
	Frames      []VideoFrameDTO `json:"frames,omitempty"`
	TextContent string          `json:"textContent,omitempty"`
}

// SendTurnReq initiates one streaming turn on an open session.
// SendTurnReq 发起单轮流式对话的输入文本、附件、系统指令、工作目录、可选覆盖模型、Fusion 会话模式及权限策略参数。
type SendTurnReq struct {
	SessionID       string          `json:"sid"`
	Text            string          `json:"text"`
	ClientMessageID string          `json:"clientMessageId,omitempty"`
	Attachments     []AttachmentDTO `json:"attachments,omitempty"`
	MaxImageSide    int             `json:"maxImageSide,omitempty"`
	Instructions    string          `json:"instructions,omitempty"`
	WorkingDir      string          `json:"workingDir,omitempty"`
	ModelID         string          `json:"modelId,omitempty"`
	SessionModelID  string          `json:"sessionModelId,omitempty"`
	Effort          string          `json:"effort,omitempty"`
	PermissionMode  string          `json:"permissionMode,omitempty"`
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
// ResolveInteractionReq 将用户在前端作出的审批或自由回答结果回传唤醒阻塞中的 ACP 调用，并支持当前会话/全部项目作用域放行规则。
type ResolveInteractionReq struct {
	SessionID string            `json:"sid"`
	CallID    string            `json:"callId"`
	Action    string            `json:"action"`
	OptionID  string            `json:"optionId,omitempty"`
	Scope     string            `json:"scope,omitempty"`
	Answers   map[string]string `json:"answers,omitempty"`
}

// persistedPermissionRulesDoc stores user-approved cross-project tool/command allow rules under settings.json["permissions"].
// persistedPermissionRulesDoc 保存在 settings.json["permissions"] 中的跨项目工具/命令放行规则列表。
type persistedPermissionRulesDoc struct {
	AllowedToolRules []string `json:"allowedToolRules,omitempty"`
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
	workspace      *Workspace
	provider       *Provider
	coalesceWindow time.Duration

	mu                 sync.Mutex
	runStates          map[core.SessionID]string
	selectedModels     map[core.SessionID]session.SwitchTarget
	sessionPermissions map[core.SessionID]string
	pending            map[string]chan provider.InteractionDecision
	pendingMeta        map[string]provider.InteractionRequest
	sessionAllowRules  map[core.SessionID]map[string]bool
	globalAllowRules   map[string]bool
	globalRulesLoaded  bool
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
		local:              local,
		router:             router,
		mgr:                mgr,
		switcher:           switcher,
		events:             events,
		companion:          companion,
		coalesceWindow:     DefaultDeltaCoalesceWindow,
		runStates:          make(map[core.SessionID]string),
		selectedModels:     make(map[core.SessionID]session.SwitchTarget),
		sessionPermissions: make(map[core.SessionID]string),
		pending:            make(map[string]chan provider.InteractionDecision),
		pendingMeta:        make(map[string]provider.InteractionRequest),
		sessionAllowRules:  make(map[core.SessionID]map[string]bool),
		globalAllowRules:   make(map[string]bool),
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
		return SessionDetailDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.backend_not_configured", locale.NewArg("backend", "session")))
	}
	title := strings.TrimSpace(req.Title)
	if session.IsPlaceholderTitle(title) {
		title = ""
	}
	permMode := ""
	if strings.TrimSpace(req.PermissionMode) != "" {
		permMode = normalizePermissionPolicy(req.PermissionMode)
	}
	opts := session.CreateOptions{
		Title:          title,
		ModelID:        strings.TrimSpace(req.ModelID),
		Effort:         provider.NormalizeEffort(req.Effort),
		PermissionMode: permMode,
		ContextWindow:  req.ContextWindow,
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
	s.mgr.UnloadInactiveHotCacheAttachments(sess.ID())
	_ = sess.TouchOpened()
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
	delete(s.sessionPermissions, sid)
	delete(s.sessionAllowRules, sid)
	s.mu.Unlock()
	return nil
}

// SelectModel queues a lazy A->B model switch target on the open session, persists header selection (including "Fusion"), and optionally updates the execution permission policy.
// SelectModel 在目标会话上懒注册切换模型、立即持久化会话头选型（含 "Fusion" 防重启回退）并同步执行权限策略（Ask/Auto/Full）。
func (s *Session) SelectModel(ctx context.Context, req SelectModelReq) error {
	sess, err := s.openValidated(ctx, req.SessionID)
	if err != nil {
		return err
	}
	if perm := strings.TrimSpace(req.PermissionMode); perm != "" {
		norm := normalizePermissionPolicy(perm)
		s.mu.Lock()
		if s.sessionPermissions == nil {
			s.sessionPermissions = make(map[core.SessionID]string)
		}
		s.sessionPermissions[sess.ID()] = norm
		s.mu.Unlock()
		_ = sess.SetPermissionMode(ctx, norm)
	}

	modelID := strings.TrimSpace(req.ModelID)
	effort := provider.NormalizeEffort(req.Effort)
	if modelID == "" && effort == "" {
		return nil
	}
	target := s.buildSwitchTarget(modelID, "", strings.TrimSpace(req.Origin), effort, req.ContextWindow)
	if err := sess.SetHeaderModel(ctx, modelID, effort); err != nil {
		return err
	}
	if modelID != "" && !strings.EqualFold(modelID, "Fusion") {
		sess.SelectModel(target)
	}
	if modelID != "" {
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
	var permToPersist string
	if perm := strings.TrimSpace(req.PermissionMode); perm != "" {
		norm := normalizePermissionPolicy(perm)
		if s.sessionPermissions == nil {
			s.sessionPermissions = make(map[core.SessionID]string)
		}
		s.sessionPermissions[sid] = norm
		permToPersist = norm
	}
	if strings.TrimSpace(req.ModelID) != "" {
		sessionMode := strings.TrimSpace(req.SessionModelID)
		target := s.buildSwitchTarget(strings.TrimSpace(req.ModelID), sessionMode, "", provider.NormalizeEffort(req.Effort), 0)
		sess.SelectModel(target)
		displayTarget := target
		if sessionMode != "" {
			displayTarget.ModelID = sessionMode
		}
		s.selectedModels[sid] = displayTarget
	}
	s.runStates[sid] = "working"
	s.mu.Unlock()
	if permToPersist != "" {
		_ = sess.SetPermissionMode(ctx, permToPersist)
	}

	turnCtx := context.WithoutCancel(ctx)
	if s.companion != nil {
		go s.companion.EmitSessionState(turnCtx, string(sid), "working", hdr.Title, "Streaming response")
	}

	// M16: Derive WorkingDir strictly from the session's bound ProjectID on the Go backend (ignore untrusted client WorkingDir).
	derivedWorkDir := ""
	if s.workspace != nil && strings.TrimSpace(string(hdr.ProjectID)) != "" {
		if p, pErr := s.workspace.projectPath(string(hdr.ProjectID)); pErr == nil {
			derivedWorkDir = p
		}
	}

	coalescer := newDeltaCoalescer(s.coalesceWindow, func(env core.DataWitty) {
		emitEvent(s.events, EventDataWitty, env)
	})

	go func() {
		defer coalescer.Flush()

		curSendReq := session.SendRequest{
			Text:            req.Text,
			Parts:           buildSendTurnPartsWithConfig(turnCtx, req.Text, req.Attachments, req.MaxImageSide, s.loadConfiguredFFmpegPath(), s.router),
			HasAttachments:  len(req.Attachments) > 0,
			ClientMessageID: strings.TrimSpace(req.ClientMessageID),
			Instructions:    req.Instructions,
			WorkingDir:      derivedWorkDir,
			Shape: provider.Shape{
				ReasoningSummary:   "auto",
				EncryptedReasoning: true,
				CacheKey:           true,
				ParallelToolCalls:  true,
			},
			OnInteract: func(iCtx context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
				return s.awaitInteraction(iCtx, sid, hdr.Title, derivedWorkDir, ir)
			},
		}

		for {
			sendErr := sess.Send(turnCtx, curSendReq, coalescer)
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

			// Seamlessly continue with any queued sub-step Steer instruction in the same worker goroutine (zero gap / zero busy race).
			if nextReq, nextTarget, ok := sess.TakePendingSteer(); ok {
				if nextTarget != nil {
					sess.SelectModel(*nextTarget)
				}
				curSendReq = nextReq
				continue
			}

			s.setRunState(context.Background(), sid, "done", curTitle, "Turn completed")
			return
		}
	}()

	return SendAckDTO{SessionID: string(sid), Accepted: true}, nil
}

// Steer queues a follow-up user instruction to take over cleanly at the active turn's next sub-step safe point without emitting an error card.
// If the session is already idle when Steer arrives, it transparently dispatches via Send so callers never hit ErrSessionBusy races.
// Steer 在当前回合的下一个子步安全边界处平滑注入用户引导指令（绝不弹红牌、不销毁远端 ACP 缓存）；若当前会话已空闲则自动转为普通 Send。
func (s *Session) Steer(ctx context.Context, req SendTurnReq) (SendAckDTO, error) {
	sess, err := s.openValidated(ctx, req.SessionID)
	if err != nil {
		return SendAckDTO{}, err
	}
	sid := sess.ID()
	hdr, _ := sess.Header()

	s.mu.Lock()
	curState := s.runStates[sid]
	isIdle := curState != "working" && curState != "asking" && sess.State() == session.StateIdle
	var permToPersist string
	if !isIdle {
		if perm := strings.TrimSpace(req.PermissionMode); perm != "" {
			norm := normalizePermissionPolicy(perm)
			if s.sessionPermissions == nil {
				s.sessionPermissions = make(map[core.SessionID]string)
			}
			s.sessionPermissions[sid] = norm
			permToPersist = norm
		}
	}
	// If the running turn is paused on an interactive prompt, unblock it with a clean deny so Steer can take over.
	var unblockedChans []chan provider.InteractionDecision
	if !isIdle {
		prefix := strings.TrimSpace(string(sid)) + "::"
		for key, ch := range s.pending {
			if strings.HasPrefix(key, prefix) {
				unblockedChans = append(unblockedChans, ch)
				delete(s.pending, key)
				delete(s.pendingMeta, key)
			}
		}
	}
	s.mu.Unlock()

	if isIdle {
		return s.Send(ctx, req)
	}
	if permToPersist != "" {
		_ = sess.SetPermissionMode(ctx, permToPersist)
	}
	for _, ch := range unblockedChans {
		select {
		case ch <- provider.InteractionDecision{Action: provider.ActionDeny}:
		default:
		}
	}

	derivedWorkDir := ""
	if s.workspace != nil && strings.TrimSpace(string(hdr.ProjectID)) != "" {
		if p, pErr := s.workspace.projectPath(string(hdr.ProjectID)); pErr == nil {
			derivedWorkDir = p
		}
	}
	var targetPtr *session.SwitchTarget
	if strings.TrimSpace(req.ModelID) != "" {
		sessionMode := strings.TrimSpace(req.SessionModelID)
		target := s.buildSwitchTarget(strings.TrimSpace(req.ModelID), sessionMode, "", provider.NormalizeEffort(req.Effort), 0)
		targetPtr = &target
		displayTarget := target
		if sessionMode != "" {
			displayTarget.ModelID = sessionMode
		}
		s.mu.Lock()
		s.selectedModels[sid] = displayTarget
		s.mu.Unlock()
	}

	turnCtx := context.WithoutCancel(ctx)
	steerReq := session.SendRequest{
		Text:            req.Text,
		Parts:           buildSendTurnPartsWithConfig(turnCtx, req.Text, req.Attachments, req.MaxImageSide, s.loadConfiguredFFmpegPath(), s.router),
		HasAttachments:  len(req.Attachments) > 0,
		ClientMessageID: strings.TrimSpace(req.ClientMessageID),
		Instructions:    req.Instructions,
		WorkingDir:      derivedWorkDir,
		Shape: provider.Shape{
			ReasoningSummary:   "auto",
			EncryptedReasoning: true,
			CacheKey:           true,
			ParallelToolCalls:  true,
		},
		OnInteract: func(iCtx context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
			return s.awaitInteraction(iCtx, sid, hdr.Title, derivedWorkDir, ir)
		},
	}

	queued, steerErr := sess.Steer(steerReq, targetPtr)
	if steerErr != nil {
		return SendAckDTO{}, steerErr
	}
	if !queued {
		return s.Send(ctx, req)
	}
	return SendAckDTO{SessionID: string(sid), Accepted: true}, nil
}

// Retry re-executes the session's pending failed or cancelled HotCache in place on the single execution slot.
// Retry 在会话单活槽位上原地重跑未下沉的失败或中断热回合（支持去附件纯文本重试），绝不在 Capsule 产生重复提问。
func (s *Session) Retry(ctx context.Context, req RetryTurnReq) (SendAckDTO, error) {
	sess, err := s.openValidated(ctx, req.SessionID)
	if err != nil {
		return SendAckDTO{}, err
	}
	sid := sess.ID()
	hdr, _ := sess.Header()

	s.mu.Lock()
	curState := s.runStates[sid]
	if curState == "working" || curState == "asking" || sess.State() != session.StateIdle {
		s.mu.Unlock()
		return SendAckDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.session_busy"))
	}
	var permToPersist string
	if perm := strings.TrimSpace(req.PermissionMode); perm != "" {
		norm := normalizePermissionPolicy(perm)
		if s.sessionPermissions == nil {
			s.sessionPermissions = make(map[core.SessionID]string)
		}
		s.sessionPermissions[sid] = norm
		permToPersist = norm
	}
	if strings.TrimSpace(req.ModelID) != "" {
		sessionMode := strings.TrimSpace(req.SessionModelID)
		target := s.buildSwitchTarget(strings.TrimSpace(req.ModelID), sessionMode, "", provider.NormalizeEffort(req.Effort), 0)
		sess.SelectModel(target)
		displayTarget := target
		if sessionMode != "" {
			displayTarget.ModelID = sessionMode
		}
		s.selectedModels[sid] = displayTarget
	}
	s.runStates[sid] = "working"
	s.mu.Unlock()
	if permToPersist != "" {
		_ = sess.SetPermissionMode(ctx, permToPersist)
	}

	derivedWorkDir := ""
	if s.workspace != nil && strings.TrimSpace(string(hdr.ProjectID)) != "" {
		if p, pErr := s.workspace.projectPath(string(hdr.ProjectID)); pErr == nil {
			derivedWorkDir = p
		}
	}

	turnCtx := context.WithoutCancel(ctx)
	if s.companion != nil {
		go s.companion.EmitSessionState(turnCtx, string(sid), "working", hdr.Title, "Retrying response")
	}

	coalescer := newDeltaCoalescer(s.coalesceWindow, func(env core.DataWitty) {
		emitEvent(s.events, EventDataWitty, env)
	})

	go func() {
		defer coalescer.Flush()

		retryOpts := session.RetryOptions{
			StripAttachments: req.StripAttachments,
			ModelID:          strings.TrimSpace(req.ModelID),
			SessionModelID:   strings.TrimSpace(req.SessionModelID),
			Effort:           provider.NormalizeEffort(req.Effort),
			OnInteract: func(iCtx context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
				return s.awaitInteraction(iCtx, sid, hdr.Title, derivedWorkDir, ir)
			},
		}

		turnErr := sess.Retry(turnCtx, retryOpts, coalescer)
		coalescer.Flush()
		for {
			curTitle := hdr.Title
			if freshHdr, hErr := sess.Header(); hErr == nil && strings.TrimSpace(freshHdr.Title) != "" {
				curTitle = freshHdr.Title
			}
			if turnErr != nil {
				if errors.Is(turnErr, session.ErrSessionBusy) {
					return
				}
				if errors.Is(turnErr, context.Canceled) {
					s.setRunState(context.Background(), sid, "idle", curTitle, "Cancelled")
					return
				}
				s.setRunState(context.Background(), sid, "error", curTitle, turnErr.Error())
				return
			}
			if nextReq, nextTarget, ok := sess.TakePendingSteer(); ok {
				if nextTarget != nil {
					sess.SelectModel(*nextTarget)
				}
				turnErr = sess.Send(turnCtx, nextReq, coalescer)
				coalescer.Flush()
				continue
			}
			s.setRunState(context.Background(), sid, "done", curTitle, "Turn completed")
			return
		}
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
// ResolveInteraction 用前端提交的审批或回答结果唤醒对应 callId 的阻塞交互通道，并按 scope 持久化当前会话或跨项目放行规则。
func (s *Session) ResolveInteraction(req ResolveInteractionReq) error {
	key := interactionKey(req.SessionID, req.CallID)
	s.mu.Lock()
	ch, ok := s.pending[key]
	meta := s.pendingMeta[key]
	if ok {
		delete(s.pending, key)
		delete(s.pendingMeta, key)
	}
	s.mu.Unlock()
	if !ok {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.interaction_not_found", locale.NewArg("id", req.CallID)))
	}

	action := provider.InteractionAction(strings.TrimSpace(req.Action))
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if (action == provider.ActionApprove || action == provider.ActionApproveAlways) && meta.Kind == provider.InteractionPermission {
		if ruleKey := extractPermissionRuleKey(meta); ruleKey != "" {
			switch scope {
			case "session":
				if sid, err := core.SessionIDParse(strings.TrimSpace(req.SessionID)); err == nil {
					s.recordSessionAllowRule(sid, ruleKey)
				}
			case "all_projects":
				s.recordGlobalAllowRule(ruleKey)
			}
		}
	}

	decision := provider.InteractionDecision{
		Action:   action,
		OptionID: strings.TrimSpace(req.OptionID),
		Answers:  req.Answers,
	}
	select {
	case ch <- decision:
	default:
	}
	return nil
}

// awaitInteraction evaluates session permission policy (Full/Auto/Ask) and allow rules before emitting EventInteract and blocking for user confirmation.
// awaitInteraction 先校验极端高危拦截、会话/跨项目放行规则与当前权限策略（Full/Auto/Ask），仅在需要审批时推送 EventInteract 等待用户确认。
func (s *Session) awaitInteraction(
	ctx context.Context,
	sid core.SessionID,
	title string,
	workDir string,
	ir provider.InteractionRequest,
) (provider.InteractionDecision, error) {
	if ir.Kind == provider.InteractionPermission && s.shouldAutoApprovePermission(sid, workDir, ir) {
		return provider.InteractionDecision{Action: provider.ActionApprove}, nil
	}

	callID := strings.TrimSpace(ir.CallID)
	if callID == "" {
		callID = fmt.Sprintf("ask-%d", time.Now().UnixNano())
	}
	key := interactionKey(string(sid), callID)
	ch := make(chan provider.InteractionDecision, 1)

	s.mu.Lock()
	s.pending[key] = ch
	s.pendingMeta[key] = ir
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, key)
		delete(s.pendingMeta, key)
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

// splitShellTokens splits a shell command line into tokens while respecting single and double quotes.
// splitShellTokens 按空白切分命令行并保留单/双引号内的含空格路径（如 'C:\Program Files\...\git.exe'）。
func splitShellTokens(raw string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range raw {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case r == ' ' || r == '\t' || r == '\r' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// shellCompoundMetacharPattern rejects shell pipelines, chaining, redirection, command substitution, and newlines in allowlist keys.
// shellCompoundMetacharPattern 识别包含管道、串联、重定向、子命令替换或换行的复合命令，禁止将其归入自动放行规则键。
var shellCompoundMetacharPattern = regexp.MustCompile(`[;|&><` + "`" + `\r\n]|\$\(`)

// multiSubcommandTools lists multi-purpose CLIs whose allowlist rule keys must bind to a concrete subcommand (e.g., execute:git:status).
// multiSubcommandTools 列出必须在规则键中绑定子命令的多功能 CLI 工具，避免放行 git status 后意外放行 git push --force。
var multiSubcommandTools = map[string]bool{
	"git": true, "npm": true, "pnpm": true, "yarn": true, "go": true,
	"cargo": true, "docker": true, "kubectl": true, "pip": true, "pip3": true,
	"python": true, "python3": true, "node": true, "deno": true, "bun": true,
}

// extractPermissionRuleKey derives a canonical "<kind>:<commandHead>[:<subcommand>]" key from a single simple tool permission request.
// Compound shell commands and raw script interpreters without a safe subcommand return "" so they can never be blanket-allowlisted.
// extractPermissionRuleKey 仅对单一简单命令提取 "<类别>:<主命令>[:<子命令>]" 规则键；复合命令或裸脚本解释器返回空串禁止通配放行。
func extractPermissionRuleKey(ir provider.InteractionRequest) string {
	kind := strings.ToLower(strings.TrimSpace(ir.Detail))
	if kind == "" {
		kind = "tool"
	}
	raw := strings.TrimSpace(ir.Title)
	if raw == "" {
		return ""
	}
	// Strip a single leading PowerShell call operator "& " before rejecting compound operators.
	checkRaw := raw
	if strings.HasPrefix(checkRaw, "& ") || strings.HasPrefix(checkRaw, "&\t") {
		checkRaw = strings.TrimSpace(checkRaw[1:])
	}
	if shellCompoundMetacharPattern.MatchString(checkRaw) {
		return ""
	}
	fields := splitShellTokens(checkRaw)
	if len(fields) == 0 {
		return ""
	}
	normBase := func(tok string) string {
		clean := strings.Trim(strings.TrimSpace(tok), `"'`)
		clean = strings.ReplaceAll(clean, `\`, `/`)
		if slash := strings.LastIndexByte(clean, '/'); slash >= 0 {
			clean = clean[slash+1:]
		}
		return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(clean)), ".exe")
	}
	cmdTokens := fields
	base := normBase(cmdTokens[0])
	if base == "powershell" || base == "pwsh" || base == "cmd" || base == "bash" || base == "sh" {
		extracted := false
		for j := 1; j+1 < len(cmdTokens); j++ {
			flag := strings.ToLower(cmdTokens[j])
			if flag == "-c" || flag == "/c" || flag == "-command" {
				innerRaw := strings.TrimSpace(cmdTokens[j+1])
				if strings.HasPrefix(innerRaw, "& ") || strings.HasPrefix(innerRaw, "&\t") {
					innerRaw = strings.TrimSpace(innerRaw[1:])
				}
				if shellCompoundMetacharPattern.MatchString(innerRaw) {
					return ""
				}
				inner := splitShellTokens(innerRaw)
				if len(inner) > 0 {
					cmdTokens = inner
					base = normBase(cmdTokens[0])
					extracted = true
				}
				break
			}
		}
		if !extracted || base == "powershell" || base == "pwsh" || base == "cmd" || base == "bash" || base == "sh" {
			return ""
		}
	}
	if base == "" {
		return ""
	}
	if multiSubcommandTools[base] {
		sub := ""
		for _, tok := range cmdTokens[1:] {
			cleanTok := strings.TrimSpace(tok)
			if cleanTok == "" {
				continue
			}
			if strings.HasPrefix(cleanTok, "-") {
				// Inline script flags (-c / -e / --eval) execute arbitrary code and must never be allowlisted.
				lowFlag := strings.ToLower(cleanTok)
				if lowFlag == "-c" || lowFlag == "-e" || lowFlag == "--eval" || lowFlag == "-m" {
					return ""
				}
				continue
			}
			sub = strings.ToLower(cleanTok)
			break
		}
		if sub == "" || strings.ContainsAny(sub, `/\:.`) {
			return ""
		}
		return kind + ":" + base + ":" + sub
	}
	return kind + ":" + base
}

// recordSessionAllowRule remembers a command permission rule for the lifetime of sid.
// recordSessionAllowRule 在当前会话生命周期内记录已批准的命令放行规则。
func (s *Session) recordSessionAllowRule(sid core.SessionID, ruleKey string) {
	if ruleKey == "" {
		return
	}
	s.mu.Lock()
	if s.sessionAllowRules == nil {
		s.sessionAllowRules = make(map[core.SessionID]map[string]bool)
	}
	if s.sessionAllowRules[sid] == nil {
		s.sessionAllowRules[sid] = make(map[string]bool)
	}
	s.sessionAllowRules[sid][ruleKey] = true
	s.mu.Unlock()
}

// recordGlobalAllowRule records a cross-project command permission rule in memory and persists it to settings.json["permissions"].
// recordGlobalAllowRule 记录跨所有项目生效的命令放行规则并原子持久化到 settings.json["permissions"] 分区。
func (s *Session) recordGlobalAllowRule(ruleKey string) {
	if ruleKey == "" {
		return
	}
	s.mu.Lock()
	s.loadGlobalAllowRulesLocked()
	if s.globalAllowRules == nil {
		s.globalAllowRules = make(map[string]bool)
	}
	s.globalAllowRules[ruleKey] = true
	rules := make([]string, 0, len(s.globalAllowRules))
	for k := range s.globalAllowRules {
		rules = append(rules, k)
	}
	local := s.local
	s.mu.Unlock()

	sort.Strings(rules)
	if local != nil {
		_ = core.SaveSettingsSection(local.SettingsFile(), "permissions", persistedPermissionRulesDoc{
			AllowedToolRules: rules,
		})
	}
}

// buildSwitchTarget assembles a session.SwitchTarget enriched with cached/configured model capabilities (SupportsImages, ContextWindow, Efforts).
// buildSwitchTarget 构造并自动注入模型缓存/配置中的多模态与上下文窗口能力，避免跨模型切换清洗历史时误删图片。
func (s *Session) buildSwitchTarget(modelID, sessionModelID, origin string, effort provider.Effort, ctxWindow int) session.SwitchTarget {
	target := session.SwitchTarget{
		ModelID:        strings.TrimSpace(modelID),
		SessionModelID: strings.TrimSpace(sessionModelID),
		Origin:         strings.TrimSpace(origin),
		Effort:         effort,
		ContextWindow:  ctxWindow,
	}
	if s.provider != nil && target.ModelID != "" && !strings.EqualFold(target.ModelID, "Fusion") {
		if caps, ok := s.provider.lookupModelCapabilities(target.ModelID); ok {
			target.Caps = caps
			target.CapsResolved = true
			if target.ContextWindow <= 0 && caps.ContextWindow > 0 {
				target.ContextWindow = caps.ContextWindow
			}
		}
	}
	return target
}

// isPermissionAutoApproved reports whether ir matches an existing current-session or cross-project allow rule.
// isPermissionAutoApproved 检查权限请求是否命中当前会话或跨项目持久化放行规则。
func (s *Session) isPermissionAutoApproved(sid core.SessionID, ir provider.InteractionRequest) bool {
	ruleKey := extractPermissionRuleKey(ir)
	if ruleKey == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessionAllowRules[sid][ruleKey] {
		return true
	}
	s.loadGlobalAllowRulesLocked()
	return s.globalAllowRules[ruleKey]
}

// normalizePermissionPolicy canonicalizes desktop permission modes into "ask", "auto", or "full".
// normalizePermissionPolicy 将桌面端权限档位统一规整为 "ask"、"auto" 或 "full"。
func normalizePermissionPolicy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "full", "full-access":
		return "full"
	case "ask", "always-ask", "read-only":
		return "ask"
	default:
		return "auto"
	}
}

// effectivePermissionPolicy returns the active execution permission policy ("ask" | "auto" | "full") for sid.
// effectivePermissionPolicy 返回会话当前生效的执行权限策略（优先会话显式档位，其次 session.json 持久化档位，缺省回落全局默认设置）。
func (s *Session) effectivePermissionPolicy(sid core.SessionID) string {
	s.mu.Lock()
	perm := s.sessionPermissions[sid]
	s.mu.Unlock()
	if perm != "" {
		return perm
	}
	if s.local != nil {
		if dir, err := s.local.SessionDir(sid); err == nil {
			if hdr, hErr := capsule.ReadHeaderFromDir(dir, sid); hErr == nil && strings.TrimSpace(hdr.PermissionMode) != "" {
				return normalizePermissionPolicy(hdr.PermissionMode)
			}
		}
	}
	if def := s.loadConfiguredDefaultPermission(); def != "" {
		return normalizePermissionPolicy(def)
	}
	return "auto"
}

// loadConfiguredDefaultPermission reads prefs.defaultPermission from settings.json.
// loadConfiguredDefaultPermission 从 settings.json 读取全局默认执行权限策略。
func (s *Session) loadConfiguredDefaultPermission() string {
	if s.local == nil {
		return ""
	}
	var sec struct {
		Prefs struct {
			DefaultPermission string `json:"defaultPermission"`
		} `json:"prefs"`
	}
	if ok, err := core.LoadSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, &sec); err == nil && ok {
		return strings.TrimSpace(sec.Prefs.DefaultPermission)
	}
	return ""
}

// shouldAutoApprovePermission decides whether a tool permission request can be auto-approved under the active Ask/Auto/Full policy and allow rules.
// Catastrophic commands always require confirmation; Ask mode honors explicit user-approved session/global allow rules only for safe in-workspace subcommands;
// Auto mode allows ordinary in-workspace commands while still blocking high-risk and outside-workspace commands.
// shouldAutoApprovePermission 综合极端危险拦截、Ask/Auto/Full 策略与用户显式放行规则判断是否免批：
// 极端危险命令始终拦截；Ask 模式对用户显式点击“始终允许”的工作区内安全子命令生效（绝不放行高危或越界操作）；Auto 模式默认放行工作区内常规命令。
func (s *Session) shouldAutoApprovePermission(sid core.SessionID, workDir string, ir provider.InteractionRequest) bool {
	// Even in Full mode, extreme catastrophic commands (e.g., rm -rf /, DROP DATABASE, disk format) MUST pause for explicit confirmation.
	if isCatastrophicCommand(ir) {
		return false
	}
	policy := s.effectivePermissionPolicy(sid)
	switch policy {
	case "ask":
		if isHighRiskAutoCommand(ir) || isOutsideWorkspaceCommand(ir, workDir) {
			return false
		}
		return s.isPermissionAutoApproved(sid, ir)
	case "full":
		return true
	case "auto":
		if isHighRiskAutoCommand(ir) || isOutsideWorkspaceCommand(ir, workDir) {
			return false
		}
		return true
	default:
		return false
	}
}

// catastrophicCommandPatterns matches irreversible system-wiping or database-destroying commands that require confirmation even in Full mode.
// catastrophicCommandPatterns 匹配即便在 Full 模式下也必须二次确认的极端破坏性命令（如删根目录、格式化磁盘、删库等）。
var catastrophicCommandPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f[a-z]*\s+(/($|\s|\*)|~($|\s|/)|[a-z]:[/\\]($|\s|\*))`),
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*f[a-z]*r[a-z]*\s+(/($|\s|\*)|~($|\s|/)|[a-z]:[/\\]($|\s|\*))`),
	regexp.MustCompile(`(?i)\b(rd|rmdir)\s+/s\b.*\b[a-z]:[/\\]\s*($|["'])`),
	regexp.MustCompile(`(?i)\bdel\s+/[fqs\s]*\b[a-z]:[/\\]\s*\*`),
	regexp.MustCompile(`(?i)\bremove-item\b.*-recurse.*\b[a-z]:[/\\]\s*($|["'])`),
	regexp.MustCompile(`(?i)\b(format\s+[a-z]:|diskpart\b|mkfs(\.[a-z0-9]+)?\b|dd\s+.*\bof=/dev/)`),
	regexp.MustCompile(`(?i)\b(drop\s+(database|schema|table)|truncate\s+table)\b`),
	regexp.MustCompile(`(?i)\b(shutdown\s+(/s|/r|-h|-r)|stop-computer|restart-computer|reg\s+delete\s+hklm)\b`),
}

// isCatastrophicCommand reports whether ir attempts an irreversible catastrophic system or database action.
// isCatastrophicCommand 判断权限请求是否触发删根、删库、格式化等极端危险动作。
func isCatastrophicCommand(ir provider.InteractionRequest) bool {
	cmd := strings.TrimSpace(ir.Title)
	if cmd == "" {
		return false
	}
	for _, pat := range catastrophicCommandPatterns {
		if pat.MatchString(cmd) {
			return true
		}
	}
	return false
}

// highRiskAutoPatterns matches destructive or privilege-escalating operations that require confirmation in Auto mode.
// highRiskAutoPatterns 匹配 Auto 模式下需弹窗确认的高危删除、强制覆盖或系统权限变更命令。
var highRiskAutoPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(rm|del|erase|rmdir|rd|remove-item)\b`),
	regexp.MustCompile(`(?i)\bgit\s+(push\s+.*(--force|-f)|reset\s+--hard|clean\s+-[a-z]*f)`),
	regexp.MustCompile(`(?i)\b(sudo|runas|icacls|set-executionpolicy|reg\s+(add|delete)|taskkill\s+/f|stop-process)\b`),
}

// isHighRiskAutoCommand reports whether ir is considered high-risk under Auto mode.
// isHighRiskAutoCommand 判断权限请求在 Auto 模式下是否属于高危操作。
func isHighRiskAutoCommand(ir provider.InteractionRequest) bool {
	if strings.EqualFold(strings.TrimSpace(ir.Detail), "delete") {
		return true
	}
	cmd := strings.TrimSpace(ir.Title)
	for _, pat := range highRiskAutoPatterns {
		if pat.MatchString(cmd) {
			return true
		}
	}
	return false
}

// winDrivePathPattern extracts Windows absolute paths (e.g., C:\Users\...) for Auto-mode workspace boundary checks.
// winDrivePathPattern 提取命令中的 Windows 绝对路径，供 Auto 模式判断操作是否超出当前项目工作目录。
var winDrivePathPattern = regexp.MustCompile(`(?i)[a-z]:[\\/][^"'|\r\n;]+`)

// outsideWorkspaceTraversalPattern catches parent traversal (..), UNC shares, home/env expansions, and POSIX root paths.
// outsideWorkspaceTraversalPattern 捕获目录穿越（..）、UNC 共享路径、环境变量展开及越界 POSIX 绝对路径，防止 Auto 模式静默逃逸项目目录。
var outsideWorkspaceTraversalPattern = regexp.MustCompile(`(?i)(^|[\s"'=/\\])\.\.($|[\s"'/\\])|\\\\[a-z0-9._-]+\\|(^|[\s"'=])~/|(\$env:[a-z0-9_]+|\$home\b|%(appdata|localappdata|userprofile|systemroot|windir|programfiles|temp|tmp)%)`)

// posixAbsPathPattern extracts POSIX absolute paths (e.g., /etc/passwd, /Users/...) for Auto-mode boundary checks.
// posixAbsPathPattern 提取命令中的 POSIX 绝对路径供 Auto 模式工作区边界核验。
var posixAbsPathPattern = regexp.MustCompile(`(^|[\s"'=])(/[a-zA-Z0-9._-]+(?:/[^\s"'|;]*)*)`)

// isOutsideWorkspaceCommand reports whether ir references a path, traversal, UNC share, or env expansion outside workDir.
// isOutsideWorkspaceCommand 判断工具调用命令是否包含指向项目工作区之外的路径、目录穿越、UNC 共享或系统环境变量（Auto 模式下需确认）。
func isOutsideWorkspaceCommand(ir provider.InteractionRequest, workDir string) bool {
	cmd := strings.TrimSpace(ir.Title)
	if cmd == "" {
		return false
	}
	if outsideWorkspaceTraversalPattern.MatchString(cmd) {
		return true
	}
	cleanRoot := filepath.Clean(strings.TrimSpace(workDir))
	if cleanRoot == "" || cleanRoot == "." {
		return false
	}
	rootLower := strings.ToLower(cleanRoot)
	if !strings.HasSuffix(rootLower, string(filepath.Separator)) {
		rootLower += string(filepath.Separator)
	}
	for _, match := range winDrivePathPattern.FindAllString(cmd, -1) {
		cand := strings.TrimSpace(strings.TrimRight(match, " \t,;)'\""))
		if cand == "" {
			continue
		}
		candClean := strings.ToLower(filepath.Clean(cand))
		if candClean == strings.TrimSuffix(rootLower, string(filepath.Separator)) {
			continue
		}
		if !strings.HasPrefix(candClean, rootLower) {
			return true
		}
	}
	rootSlash := strings.ToLower(filepath.ToSlash(cleanRoot))
	if !strings.HasSuffix(rootSlash, "/") {
		rootSlash += "/"
	}
	for _, m := range posixAbsPathPattern.FindAllStringSubmatch(cmd, -1) {
		if len(m) < 3 {
			continue
		}
		cand := strings.TrimSpace(strings.TrimRight(m[2], ",;)'\""))
		if cand == "" || strings.HasPrefix(cand, "/c") || strings.HasPrefix(cand, "/C") {
			// Skip cmd.exe "/c" switch; check actual filesystem paths.
			if len(cand) == 2 {
				continue
			}
		}
		// Ignore single-letter Windows command switches like /s /f /q /y.
		if len(cand) == 2 && cand[0] == '/' && !strings.HasPrefix(cleanRoot, "/") {
			continue
		}
		candLow := strings.ToLower(cand)
		if strings.HasPrefix(cleanRoot, "/") {
			if candLow == strings.TrimSuffix(rootSlash, "/") || strings.HasPrefix(candLow, rootSlash) {
				continue
			}
			return true
		}
		// On Windows workspaces, POSIX system prefixes (/etc, /var, /usr, /root, /home, /tmp, /dev) are always outside.
		for _, sysPrefix := range []string{"/etc", "/var", "/usr", "/root", "/home", "/tmp", "/dev", "/bin", "/sbin", "/proc"} {
			if candLow == sysPrefix || strings.HasPrefix(candLow, sysPrefix+"/") {
				return true
			}
		}
	}
	return false
}

// loadGlobalAllowRulesLocked lazily hydrates cross-project tool permission rules from settings.json["permissions"].
// loadGlobalAllowRulesLocked 惰性从 settings.json["permissions"] 加载跨项目放行规则。
func (s *Session) loadGlobalAllowRulesLocked() {
	if s.globalRulesLoaded {
		return
	}
	s.globalRulesLoaded = true
	if s.local == nil {
		return
	}
	var doc persistedPermissionRulesDoc
	if ok, err := core.LoadSettingsSection(s.local.SettingsFile(), "permissions", &doc); err == nil && ok {
		if s.globalAllowRules == nil {
			s.globalAllowRules = make(map[string]bool, len(doc.AllowedToolRules))
		}
		for _, r := range doc.AllowedToolRules {
			if clean := strings.TrimSpace(r); clean != "" {
				s.globalAllowRules[clean] = true
			}
		}
	}
}

// loadConfiguredFFmpegPath reads the optional user-configured ffmpeg binary path from settings.json (never probes <DataRoot>/bin).
// loadConfiguredFFmpegPath 从 settings.json 读取用户在「设置 → 外部程序」手动填写的可选 ffmpeg 路径（绝不探测 DataRoot/bin）。
func (s *Session) loadConfiguredFFmpegPath() string {
	if s.local == nil {
		return ""
	}
	var sec struct {
		Prefs struct {
			FFmpegPath string `json:"ffmpegPath"`
		} `json:"prefs"`
	}
	if ok, err := core.LoadSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, &sec); err == nil && ok {
		return strings.TrimSpace(sec.Prefs.FFmpegPath)
	}
	return ""
}

// buildSendTurnParts converts user text and desktop composer attachments into multimodal provider.Part slices using default config.
// buildSendTurnParts 将用户文本与桌面端全类型附件统一转换为多模态 provider.Part。
func buildSendTurnParts(ctx context.Context, text string, attachments []AttachmentDTO, maxImageSide int) []provider.Part {
	return buildSendTurnPartsWithConfig(ctx, text, attachments, maxImageSide, "", nil)
}

// buildSendTurnPartsWithConfig converts attachments into provider.Part slices, preferring browser-extracted video frames and optional user ffmpeg fallback.
// buildSendTurnPartsWithConfig 将多模态附件转换为 provider.Part，优先使用前端 WebView 原生抽帧，仅在缺解码器时回落用户本机可选 ffmpeg。
func buildSendTurnPartsWithConfig(ctx context.Context, text string, attachments []AttachmentDTO, maxImageSide int, ffmpegPath string, router *locale.Router) []provider.Part {
	if len(attachments) == 0 {
		return nil
	}
	targetSide, maxBytes := resolveImageBudget(maxImageSide)
	var parts []provider.Part
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		parts = append(parts, provider.Part{Kind: provider.PartText, Text: trimmed})
	}
	for _, att := range attachments {
		if len(att.Frames) > 0 {
			cleanName := strings.TrimSpace(att.Name)
			if cleanName == "" {
				cleanName = "video.mp4"
			}
			validCount := 0
			var frameParts []provider.Part
			for i, fr := range att.Frames {
				if validCount >= maxVideoExtractedFrame {
					break
				}
				rawURL := strings.TrimSpace(fr.DataURL)
				if rawURL == "" {
					continue
				}
				parsedMime, rawBytes, ok := provider.ParseDataURL(rawURL)
				if !ok || len(rawBytes) == 0 {
					continue
				}
				normMime, normBytes, normURL := normalizeModelImageWithBudget(parsedMime, rawBytes, rawURL, targetSide, maxBytes)
				label := strings.TrimSpace(fr.Label)
				if label == "" {
					label = fmt.Sprintf("frame %d", i+1)
				}
				validCount++
				frameParts = append(frameParts,
					provider.Part{Kind: provider.PartText, Text: fmt.Sprintf("[%s %s]", cleanName, label)},
					provider.Part{Kind: provider.PartImage, Image: &provider.ImagePart{DataURL: normURL, MimeType: normMime, Data: normBytes}},
				)
			}
			if validCount > 0 {
				parts = append(parts, provider.Part{
					Kind: provider.PartText,
					Text: fmt.Sprintf("[Attached video: %s · %d keyframes extracted]", cleanName, validCount),
				})
				parts = append(parts, frameParts...)
				continue
			}
		}
		if rawURL := strings.TrimSpace(att.DataURL); rawURL != "" {
			if parsedMime, rawBytes, ok := provider.ParseDataURL(rawURL); ok && len(rawBytes) > 0 {
				mime := strings.TrimSpace(att.MimeType)
				if mime == "" {
					mime = parsedMime
				}
				lowerMime := strings.ToLower(mime)
				if lowerMime == "image/gif" {
					gifParts := extractGIFFrames3(att.Name, rawBytes, targetSide, maxBytes)
					if len(gifParts) > 0 {
						parts = append(parts, gifParts...)
						continue
					}
				}
				if strings.HasPrefix(lowerMime, "image/") {
					normMime, normBytes, normURL := normalizeModelImageWithBudget(lowerMime, rawBytes, rawURL, targetSide, maxBytes)
					parts = append(parts, provider.Part{
						Kind: provider.PartImage,
						Image: &provider.ImagePart{
							DataURL:  normURL,
							MimeType: normMime,
							Data:     normBytes,
						},
					})
					if content := strings.TrimSpace(att.TextContent); content != "" {
						parts = append(parts, provider.Part{Kind: provider.PartText, Text: content})
					}
					continue
				}
				if strings.HasPrefix(lowerMime, "video/") {
					vidParts := extractVideoFramesFFmpeg(ctx, att.Name, rawBytes, targetSide, maxBytes, ffmpegPath, router)
					parts = append(parts, vidParts...)
					continue
				}
			}
		}
		if content := strings.TrimSpace(att.TextContent); content != "" {
			name := strings.TrimSpace(att.Name)
			if name == "" {
				name = "attachment"
			}
			parts = append(parts, provider.Part{
				Kind: provider.PartText,
				Text: fmt.Sprintf("[Attached file: %s]\n%s", name, content),
			})
		}
	}
	return parts
}

// Default and hard ceiling constants for the unified Go media attachment pipeline.
// 统一 Go 媒体附件管线的默认边长与上游安全体积硬上限常量。
const (
	defaultModelImageSide  = 2048
	hardCeilingImageBytes  = 4 * 1024 * 1024
	maxVideoExtractedFrame = 8
)

// resolveImageBudget translates user-selected MaxImageSide (-1 original, 2048 default, 1568, 1280, 1024) strictly into target side with a unified 4 MiB hard ceiling (P3-2).
// resolveImageBudget 严格按用户在「设置 → 对话」选择的像素档位缩放，仅保留单图 4 MiB 绝对硬顶以防上游 413，不再强制压画质或按帧平分字节预算。
func resolveImageBudget(maxImageSide int) (targetSide int, maxBytes int) {
	switch maxImageSide {
	case -1:
		return 0, hardCeilingImageBytes
	case 1024, 1280, 1568:
		return maxImageSide, hardCeilingImageBytes
	default:
		return defaultModelImageSide, hardCeilingImageBytes
	}
}

// encodeRGBAWithinBudget encodes src as JPEG within maxSide and maxBytes using adaptive quality and side fallback.
// encodeRGBAWithinBudget 按目标边长与字节预算对图像进行自适应 JPEG 编码，确保不超上游硬顶。
func encodeRGBAWithinBudget(src image.Image, targetSide, maxBytes int) ([]byte, string, bool) {
	flatten := func(img image.Image) *image.RGBA {
		b := img.Bounds()
		dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
		return dst
	}
	sides := []int{targetSide}
	if targetSide == 0 {
		sides = []int{0, 2048, 1568, 1280, 960}
	} else {
		for _, step := range []int{1568, 1280, 1024, 800, 640} {
			if step < targetSide {
				sides = append(sides, step)
			}
		}
	}
	for i, s := range sides {
		cur := src
		if s > 0 {
			cur = downscaleImageNearestOrBilinear(src, s)
		}
		flat := flatten(cur)
		for j, q := range []int{85, 76, 66, 54, 42} {
			var buf bytes.Buffer
			if encErr := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: q}); encErr != nil {
				continue
			}
			isLast := i == len(sides)-1 && j == 4
			if buf.Len() <= maxBytes || isLast {
				out := buf.Bytes()
				return out, "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out), true
			}
		}
	}
	return nil, "", false
}

// extractGIFFrames3 composites an animated GIF via stdlib image/gif and extracts start, middle, and end frames (up to 3).
// extractGIFFrames3 使用纯 Go 标准库 image/gif.DecodeAll 正确合成逻辑画布，并抽取动图的首帧、中间帧与尾帧（最多 3 帧）。
func extractGIFFrames3(name string, raw []byte, targetSide, maxBytes int) []provider.Part {
	anim, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil || len(anim.Image) == 0 {
		return nil
	}
	total := len(anim.Image)
	var pickIdx []int
	var labels []string
	switch {
	case total == 1:
		pickIdx = []int{0}
		labels = []string{""}
	case total == 2:
		pickIdx = []int{0, 1}
		labels = []string{"start", "end"}
	default:
		mid := total / 2
		pickIdx = []int{0, mid, total - 1}
		labels = []string{"start", "middle", "end"}
	}
	want := make(map[int]string, len(pickIdx))
	for i, idx := range pickIdx {
		want[idx] = labels[i]
	}

	w, h := anim.Config.Width, anim.Config.Height
	if w <= 0 || h <= 0 {
		b := anim.Image[0].Bounds()
		w, h = b.Dx(), b.Dy()
	}
	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)

	perFrameBudget := hardCeilingImageBytes
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "animation.gif"
	}

	var out []provider.Part
	for i, frame := range anim.Image {
		var prev *image.RGBA
		disposal := byte(0)
		if i < len(anim.Disposal) {
			disposal = anim.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			prev = image.NewRGBA(canvas.Bounds())
			copy(prev.Pix, canvas.Pix)
		}
		draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)

		if tag, ok := want[i]; ok {
			snap := image.NewRGBA(canvas.Bounds())
			copy(snap.Pix, canvas.Pix)
			if encoded, dataURL, okEnc := encodeRGBAWithinBudget(snap, targetSide, perFrameBudget); okEnc {
				if tag != "" {
					out = append(out, provider.Part{
						Kind: provider.PartText,
						Text: fmt.Sprintf("[GIF %s frame %d/%d (%s)]", cleanName, i+1, total, tag),
					})
				}
				out = append(out, provider.Part{
					Kind: provider.PartImage,
					Image: &provider.ImagePart{
						DataURL:  dataURL,
						MimeType: "image/jpeg",
						Data:     encoded,
					},
				})
			}
		}

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, frame.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			if prev != nil {
				copy(canvas.Pix, prev.Pix)
			}
		}
	}
	return out
}

// normalizeModelImageWithBudget preserves small compliant images verbatim and downscales/compresses oversized ones cleanly.
// normalizeModelImageWithBudget 保持合规小图原样透传，仅在超过目标边长或体积预算时等比缩放压缩。
func normalizeModelImageWithBudget(mime string, raw []byte, origURL string, targetSide, maxBytes int) (string, []byte, string) {
	lowerMime := strings.ToLower(strings.TrimSpace(mime))
	needsReencode := len(raw) > maxBytes
	if !needsReencode && targetSide > 0 {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
			if cfg.Width > targetSide || cfg.Height > targetSide {
				needsReencode = true
			}
		}
	}
	if !needsReencode {
		return lowerMime, raw, origURL
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return lowerMime, raw, origURL
	}
	if encoded, dataURL, ok := encodeRGBAWithinBudget(img, targetSide, maxBytes); ok {
		return "image/jpeg", encoded, dataURL
	}
	return lowerMime, raw, origURL
}

// ffmpegDurationPattern parses "Duration: HH:MM:SS.xx" lines from ffmpeg stderr probe output.
// ffmpegDurationPattern 从 ffmpeg 探测输出中解析视频总时长（小时:分钟:秒）。
var ffmpegDurationPattern = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)

// locateFFmpeg resolves ffmpeg solely from the user-configured Settings path or system PATH (never probes <exeDir>/bin or <DataRoot>/bin).
// locateFFmpeg 仅检查用户在「设置 → 外部程序」手动填写的 ffmpegPath 或系统 PATH，绝不探测安装包 bin 或 DataRoot/bin。
func locateFFmpeg(configuredPath string) string {
	if custom := strings.TrimSpace(configuredPath); custom != "" {
		if info, statErr := os.Stat(custom); statErr == nil && !info.IsDir() {
			return custom
		}
	}
	if found, err := exec.LookPath("ffmpeg"); err == nil {
		return found
	}
	return ""
}

// computeVideoTimestamps returns adaptive frame-extraction timestamps (<=5s -> 3 frames, 5-60s -> 5-8 frames, >60s -> 8 frames max).
// computeVideoTimestamps 按视频时长计算自适应抽帧时间点（<=5秒抽3帧，5-60秒抽5-8帧，超60秒硬封顶8帧）。
func computeVideoTimestamps(durationSec float64) []float64 {
	if durationSec <= 0 {
		return []float64{0}
	}
	count := 3
	switch {
	case durationSec <= 5:
		count = 3
	case durationSec <= 20:
		count = 5
	case durationSec <= 45:
		count = 6
	default:
		count = maxVideoExtractedFrame
	}
	if count == 1 {
		return []float64{0}
	}
	maxT := durationSec - 0.1
	if maxT < 0 {
		maxT = 0
	}
	out := make([]float64, count)
	for i := 0; i < count; i++ {
		out[i] = (maxT * float64(i)) / float64(count-1)
	}
	return out
}

// extractVideoFramesFFmpeg invokes optional local ffmpeg (configured path or PATH) to extract adaptive keyframes when WebView native decoding cannot handle the codec.
// extractVideoFramesFFmpeg 在前端 WebView 无法解码特殊视频格式时调用用户本机可选 ffmpeg 抽帧；未安装时返回附带官方下载页链接的清晰提示。
func extractVideoFramesFFmpeg(ctx context.Context, name string, raw []byte, targetSide, maxBytes int, configuredPath string, router *locale.Router) []provider.Part {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "video.mp4"
	}
	ffmpegBin := locateFFmpeg(configuredPath)
	if ffmpegBin == "" {
		notice := formatLocalizedString(router, "desktop.err.ffmpeg_missing")
		if strings.TrimSpace(notice) == "" || notice == "desktop.err.ffmpeg_missing" {
			notice = "Browser could not decode this video and local ffmpeg was not found. Install ffmpeg from https://ffmpeg.org/download.html (or set its path in Settings -> External Programs), or convert the video to H.264 MP4."
		}
		return []provider.Part{{
			Kind: provider.PartText,
			Text: fmt.Sprintf("[Video attachment %s] %s", cleanName, notice),
		}}
	}

	tmpDir, err := os.MkdirTemp("", "wittycode-vid-*")
	if err != nil {
		return []provider.Part{{Kind: provider.PartText, Text: fmt.Sprintf("[Video attachment %s: failed to create temp dir]", cleanName)}}
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	ext := filepath.Ext(cleanName)
	if ext == "" || len(ext) > 8 {
		ext = ".mp4"
	}
	inPath := filepath.Join(tmpDir, "input"+ext)
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return []provider.Part{{Kind: provider.PartText, Text: fmt.Sprintf("[Video attachment %s: failed to stage video bytes]", cleanName)}}
	}

	probeCtx, cancelProbe := context.WithTimeout(ctx, 10*time.Second)
	probeCmd := exec.CommandContext(probeCtx, ffmpegBin, "-hide_banner", "-i", inPath)
	hideConsoleWindow(probeCmd)
	probeOut, _ := probeCmd.CombinedOutput()
	cancelProbe()

	durationSec := 0.0
	if m := ffmpegDurationPattern.FindSubmatch(probeOut); len(m) == 4 {
		hh, _ := strconv.ParseFloat(string(m[1]), 64)
		mm, _ := strconv.ParseFloat(string(m[2]), 64)
		ss, _ := strconv.ParseFloat(string(m[3]), 64)
		durationSec = hh*3600 + mm*60 + ss
	}

	scaleSide := targetSide
	if scaleSide <= 0 || scaleSide > defaultModelImageSide {
		scaleSide = 1280
	}
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':-2", scaleSide)

	var frameFiles []string
	var frameLabels []string

	// For 5-60s clips, try scene-change detection first; fall back to adaptive uniform timestamps if fewer than 3 frames match.
	if durationSec > 5 && durationSec <= 60 {
		sceneCtx, cancelScene := context.WithTimeout(ctx, 20*time.Second)
		scenePattern := filepath.Join(tmpDir, "scene_%02d.jpg")
		sceneCmd := exec.CommandContext(sceneCtx, ffmpegBin, "-hide_banner", "-loglevel", "error", "-y",
			"-i", inPath,
			"-vf", fmt.Sprintf("select='eq(n,0)+gt(scene,0.3)',%s", scaleFilter),
			"-vsync", "vfr",
			"-frames:v", strconv.Itoa(maxVideoExtractedFrame),
			"-q:v", "4",
			scenePattern,
		)
		hideConsoleWindow(sceneCmd)
		_ = sceneCmd.Run()
		cancelScene()
		matches, _ := filepath.Glob(filepath.Join(tmpDir, "scene_*.jpg"))
		sort.Strings(matches)
		if len(matches) >= 3 {
			frameFiles = matches
			for i := range matches {
				frameLabels = append(frameLabels, fmt.Sprintf("scene %d/%d", i+1, len(matches)))
			}
		}
	}

	if len(frameFiles) == 0 {
		stamps := computeVideoTimestamps(durationSec)
		for i, ts := range stamps {
			outPath := filepath.Join(tmpDir, fmt.Sprintf("frame_%02d.jpg", i))
			fCtx, fCancel := context.WithTimeout(ctx, 10*time.Second)
			cmd := exec.CommandContext(fCtx, ffmpegBin, "-hide_banner", "-loglevel", "error", "-y",
				"-ss", fmt.Sprintf("%.2f", ts),
				"-i", inPath,
				"-frames:v", "1",
				"-vf", scaleFilter,
				"-q:v", "4",
				outPath,
			)
			hideConsoleWindow(cmd)
			err := cmd.Run()
			fCancel()
			if err == nil {
				if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
					frameFiles = append(frameFiles, outPath)
					frameLabels = append(frameLabels, fmt.Sprintf("t=%.1fs", ts))
				}
			}
		}
	}

	if len(frameFiles) == 0 {
		return []provider.Part{{
			Kind: provider.PartText,
			Text: fmt.Sprintf("[Video attachment %s: ffmpeg could not decode frames]", cleanName),
		}}
	}

	perFrameBudget := hardCeilingImageBytes
	parts := []provider.Part{{
		Kind: provider.PartText,
		Text: fmt.Sprintf("[Attached video: %s · duration %.1fs · %d keyframes extracted]", cleanName, durationSec, len(frameFiles)),
	}}
	for i, fpath := range frameFiles {
		rawFrame, rErr := os.ReadFile(fpath)
		if rErr != nil || len(rawFrame) == 0 {
			continue
		}
		normMime, normBytes, normURL := normalizeModelImageWithBudget("image/jpeg", rawFrame, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(rawFrame), scaleSide, perFrameBudget)
		parts = append(parts,
			provider.Part{Kind: provider.PartText, Text: fmt.Sprintf("[%s frame %d/%d · %s]", cleanName, i+1, len(frameFiles), frameLabels[i])},
			provider.Part{Kind: provider.PartImage, Image: &provider.ImagePart{DataURL: normURL, MimeType: normMime, Data: normBytes}},
		)
	}
	return parts
}

// downscaleImageNearestOrBilinear proportionally shrinks src so neither width nor height exceeds maxSide using pure-Go bilinear sampling.
// downscaleImageNearestOrBilinear 使用纯 Go 双线性采样按比例缩放超大图片，确保宽高均不超过 maxSide。
func downscaleImageNearestOrBilinear(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || (sw <= maxSide && sh <= maxSide) {
		return src
	}
	var dw, dh int
	if sw >= sh {
		dw = maxSide
		dh = max(1, (sh*maxSide)/sw)
	} else {
		dh = maxSide
		dw = max(1, (sw*maxSide)/sh)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + (y*sh)/dh
		for x := 0; x < dw; x++ {
			sx := b.Min.X + (x*sw)/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// openValidated validates sidStr and opens the corresponding Session handle from core/session.Manager.
// openValidated 校验会话 ID 并从 core/session.Manager 打开对应会话句柄。
func (s *Session) openValidated(ctx context.Context, sidStr string) (*session.Session, error) {
	if s.mgr == nil {
		return nil, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.backend_not_configured", locale.NewArg("backend", "session")))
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
		SessionID:      hdr.SessionID,
		Title:          hdr.Title,
		WorkspaceID:    hdr.WorkspaceID,
		ProjectID:      hdr.ProjectID,
		ModelID:        hdr.ModelID,
		Effort:         hdr.Effort,
		PermissionMode: hdr.PermissionMode,
		TurnCount:      hdr.TurnCount,
		Pinned:         hdr.Pinned,
		Archived:       hdr.Archived,
		CreatedAt:      hdr.CreatedAt,
		UpdatedAt:      hdr.UpdatedAt,
		LastOpenedAt:   hdr.LastOpenedAt,
	})
	return SessionDetailDTO{
		Catalog:     cat,
		Window:      win,
		Usage:       sess.Usage(),
		ActiveTurn:  sess.ActiveTurn(),
		PendingTurn: sess.PendingTurn(),
	}, nil
}

// catalogDTO maps session.CatalogEntry into SessionCatalogDTO with overlaid live runState.
// catalogDTO 将底层目录行转换为叠加实时运行态的前端 SessionCatalogDTO。
func (s *Session) catalogDTO(e session.CatalogEntry) SessionCatalogDTO {
	s.mu.Lock()
	rs := s.runStates[e.SessionID]
	sel, hasSel := s.selectedModels[e.SessionID]
	livePerm := s.sessionPermissions[e.SessionID]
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
	permMode := strings.TrimSpace(e.PermissionMode)
	if livePerm != "" {
		permMode = livePerm
	}
	return SessionCatalogDTO{
		SessionID:      string(e.SessionID),
		Title:          e.Title,
		WorkspaceID:    string(e.WorkspaceID),
		ProjectID:      string(e.ProjectID),
		ModelID:        modelID,
		Effort:         effort,
		PermissionMode: permMode,
		TurnCount:      e.TurnCount,
		Pinned:         e.Pinned,
		Archived:       e.Archived,
		RunState:       rs,
		CreatedAt:      e.CreatedAt,
		UpdatedAt:      e.UpdatedAt,
		LastOpenedAt:   e.LastOpenedAt,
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
