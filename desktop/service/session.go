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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/harness"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/safety"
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
// RetryTurnReq 请求原地重跑指定会话当前未下沉的失败或中断热回合（支持去附件纯文本重试、最新指令/压缩偏好、模型覆盖与权限档位）。
type RetryTurnReq struct {
	SessionID        string `json:"sid"`
	StripAttachments bool   `json:"stripAttachments,omitempty"`
	ModelID          string `json:"modelId,omitempty"`
	SessionModelID   string `json:"sessionModelId,omitempty"`
	Effort           string `json:"effort,omitempty"`
	PermissionMode   string `json:"permissionMode,omitempty"`
	Instructions     string `json:"instructions,omitempty"`
	CompactAuto      *bool  `json:"compactAuto,omitempty"`
	CompactAt        int    `json:"compactAt,omitempty"`
	MaxImageSide     int    `json:"maxImageSide,omitempty"`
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

// ContextChipDTO carries one editor/preview quoted excerpt attached to a user turn.
// ContextChipDTO 承载用户在编辑器或预览面板中引用的代码/文本片段元数据，交由后端以动态反引号围栏格式化。
type ContextChipDTO struct {
	Kind      string `json:"kind"`
	FilePath  string `json:"filePath"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Lang      string `json:"lang"`
	Snippet   string `json:"snippet"`
}

// AttachmentDTO carries one user-attached image, video (with optional browser-extracted frames), or text file to Session.Send.
// AttachmentDTO 承载桌面输入框附加的图片、视频（含可选前端 WebView 已抽取关键帧）或文本文件数据，用于构建多模态 provider.Part。
type AttachmentDTO struct {
	Name          string          `json:"name"`
	MimeType      string          `json:"mimeType,omitempty"`
	SizeLabel     string          `json:"sizeLabel,omitempty"`
	SourcePath    string          `json:"sourcePath,omitempty"`
	RawBase64     string          `json:"rawBase64,omitempty"`
	OrigBytes     int             `json:"origBytes,omitempty"`
	SHA256        string          `json:"sha256,omitempty"`
	DataURL       string          `json:"dataUrl,omitempty"`
	Frames        []VideoFrameDTO `json:"frames,omitempty"`
	TextContent   string          `json:"textContent,omitempty"`
	Partial       bool            `json:"partial,omitempty"`
	PartialReason string          `json:"partialReason,omitempty"`
}

// SendTurnReq initiates one streaming turn on an open session.
// SendTurnReq 发起单轮流式对话的输入文本、附件、引用片段、工作目录、可选覆盖模型、Fusion 会话模式、权限策略及超窗强制发送标志。
type SendTurnReq struct {
	SessionID       string           `json:"sid"`
	Text            string           `json:"text"`
	ClientMessageID string           `json:"clientMessageId,omitempty"`
	Attachments     []AttachmentDTO  `json:"attachments,omitempty"`
	ContextChips    []ContextChipDTO `json:"contextChips,omitempty"`
	MaxImageSide    int              `json:"maxImageSide,omitempty"`
	Instructions    string           `json:"instructions,omitempty"`
	WorkingDir      string           `json:"workingDir,omitempty"`
	ModelID         string           `json:"modelId,omitempty"`
	SessionModelID  string           `json:"sessionModelId,omitempty"`
	Effort          string           `json:"effort,omitempty"`
	PermissionMode  string           `json:"permissionMode,omitempty"`
	CompactAuto     *bool            `json:"compactAuto,omitempty"`
	CompactAt       int              `json:"compactAt,omitempty"`
	ForceSend       bool             `json:"forceSend,omitempty"`
}

// SendAckDTO confirms that a streaming turn has been accepted onto the session's single execution slot,
// or reports a synchronous pre-slot oversize confirmation prompt before mutating session state or compacting history.
// SendAckDTO 确认本次发送已被槽位接收、已取消，或因单条消息超发送水位 L / ACP 字节上限而同步返回待用户确认的统计与非对话提示。
type SendAckDTO struct {
	SessionID            string   `json:"sid"`
	Accepted             bool     `json:"accepted"`
	Cancelled            bool     `json:"cancelled,omitempty"`
	NeedsOversizeConfirm bool     `json:"needsOversizeConfirm,omitempty"`
	OversizeReason       string   `json:"oversizeReason,omitempty"`
	EstimatedTokens      int      `json:"estimatedTokens,omitempty"`
	LimitTokens          int      `json:"limitTokens,omitempty"`
	EstimatedBytes       int      `json:"estimatedBytes,omitempty"`
	LimitBytes           int      `json:"limitBytes,omitempty"`
	LargestAttachment    string   `json:"largestAttachment,omitempty"`
	LargestTokens        int      `json:"largestTokens,omitempty"`
	PromptNotices        []string `json:"promptNotices,omitempty"`
}

// CancelResultDTO returns the ordered list of queued steer ClientMessageIDs that had not started before Cancel.
// CancelResultDTO 返回执行 Cancel 时按排队顺序尚未开跑的引导消息 ID 列表，供前端将其退回输入框。
type CancelResultDTO struct {
	SessionID      string   `json:"sid"`
	UnsentSteerIDs []string `json:"unsentSteerIds"`
}

// CompactSessionReq triggers an explicit /compact operation on an idle session using the target model.
// CompactSessionReq 请求对指定空闲会话执行主动 /compact 上下文瘦身与摘要压缩。
type CompactSessionReq struct {
	SessionID string `json:"sid"`
	ModelID   string `json:"modelId,omitempty"`
	Effort    string `json:"effort,omitempty"`
}

// CompactResultDTO reports token counts before and after an explicit /compact operation.
// CompactResultDTO 返回主动 /compact 执行前后的活跃上下文估算 Token 数与生效状态。
type CompactResultDTO struct {
	SessionID      string `json:"sid"`
	Compacted      bool   `json:"compacted"`
	TokensBefore   int    `json:"tokensBefore"`
	TokensAfter    int    `json:"tokensAfter"`
	ActiveMessages int    `json:"activeMessages"`
}

// InteractionOptionDTO mirrors provider.InteractionOption for frontend Asking/Approval cards.
// InteractionOptionDTO 将底层审批/提问可选项投影为前端卡片结构。
type InteractionOptionDTO struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind,omitempty"`
}

// InteractionEventDTO is emitted on EventInteract when an external ACP agent asks for user confirmation.
// InteractionEventDTO 在外部 ACP 代理发起权限审批或提问时通过 EventInteract 推送给前端。
type InteractionEventDTO struct {
	SessionID          string                 `json:"sid"`
	CallID             string                 `json:"callId"`
	Kind               string                 `json:"kind"`
	Title              string                 `json:"title"`
	Detail             string                 `json:"detail,omitempty"`
	Command            string                 `json:"command,omitempty"`
	Paths              []string               `json:"paths,omitempty"`
	RawInput           string                 `json:"rawInput,omitempty"`
	Options            []InteractionOptionDTO `json:"options,omitempty"`
	PrivateZoneWarning bool                   `json:"privateZoneWarning,omitempty"`
	DisableRemember    bool                   `json:"disableRemember,omitempty"`
	AlwaysOnlyWarning  bool                   `json:"alwaysOnlyWarning,omitempty"`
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
	secretBox      *provider.SecretBox
	coalesceWindow time.Duration

	mu                 sync.Mutex
	permWriteMu        sync.Mutex
	runStates          map[core.SessionID]string
	selectedModels     map[core.SessionID]session.SwitchTarget
	selectedModelSeq   map[core.SessionID]uint64
	sessionPermissions map[core.SessionID]string
	pending            map[string]chan provider.InteractionDecision
	pendingMeta        map[string]pendingInteractionMeta
	sessionAllowRules  map[core.SessionID]map[string]bool
	globalAllowRules   map[string]bool
	globalRulesLoaded  bool
	fullAccessUnlocked bool
	ownsSecretBox      bool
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
		selectedModelSeq:   make(map[core.SessionID]uint64),
		sessionPermissions: make(map[core.SessionID]string),
		pending:            make(map[string]chan provider.InteractionDecision),
		pendingMeta:        make(map[string]pendingInteractionMeta),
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
		if permMode == safety.PolicyFull && !s.IsFullAccessUnlocked() {
			return SessionDetailDTO{}, fullAccessLockedError(s.router)
		}
	}
	opts := session.CreateOptions{
		Title:          title,
		ModelID:        strings.TrimSpace(req.ModelID),
		Effort:         provider.NormalizeEffort(req.Effort),
		PermissionMode: permMode,
		ContextWindow:  req.ContextWindow,
	}
	if opts.ContextWindow <= 0 && opts.ModelID != "" {
		opts.ContextWindow = s.buildSwitchTarget(opts.ModelID, "", "", opts.Effort, 0).ContextWindow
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
// Files inside the shared default project (<DataRoot>/workspace/default) are never deleted when removing a session.
// Delete 软删除指定会话并清理内存运行态；共享默认项目目录（<DataRoot>/workspace/default）中的用户文件绝不随会话删除。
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
	delete(s.selectedModelSeq, sid)
	delete(s.sessionPermissions, sid)
	delete(s.sessionAllowRules, sid)
	s.mu.Unlock()
	return nil
}

// resolveWorkingDir derives the authoritative execution working directory for a session turn without ever falling back to DataRoot.
// Bound sessions require an existing valid project directory; unbound sessions share the built-in default project <DataRoot>/workspace/default.
// resolveWorkingDir 统一解析会话执行工作目录：已绑定项目路径失效时直接报错绝不回落 DataRoot，未绑定项目使用内置默认项目 <DataRoot>/workspace/default。
func (s *Session) resolveWorkingDir(hdr capsule.SessionHeader) (string, error) {
	if pid := strings.TrimSpace(string(hdr.ProjectID)); pid != "" {
		if s.workspace == nil {
			return "", formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_not_found", locale.NewArg("id", pid)))
		}
		p, err := s.workspace.projectPath(pid)
		if err != nil {
			return "", err
		}
		clean := filepath.Clean(strings.TrimSpace(p))
		info, statErr := os.Stat(clean)
		if statErr != nil || !info.IsDir() {
			return "", formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_dir_unavailable", locale.NewArg("path", clean)))
		}
		return clean, nil
	}
	if s.local == nil {
		return "", nil
	}
	defDir := s.local.DefaultWorkspaceDir()
	if err := os.MkdirAll(defDir, 0o700); err != nil {
		return "", fmt.Errorf("create default workspace dir: %w", err)
	}
	if realDir, evalErr := filepath.EvalSymlinks(defDir); evalErr == nil {
		return filepath.Clean(realDir), nil
	}
	return filepath.Clean(defDir), nil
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
		if norm == safety.PolicyFull && !s.IsFullAccessUnlocked() {
			return fullAccessLockedError(s.router)
		}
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
	persistWindow := target.ContextWindow
	if strings.EqualFold(modelID, "Fusion") {
		persistWindow = 0
	}
	if err := sess.SetHeaderModelWithWindow(ctx, modelID, effort, persistWindow); err != nil {
		return err
	}
	if modelID != "" && !strings.EqualFold(modelID, "Fusion") {
		sess.SelectModel(target)
	}
	if modelID != "" {
		s.mu.Lock()
		s.selectedModels[sess.ID()] = target
		s.selectedModelSeq[sess.ID()]++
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

	if perm := strings.TrimSpace(req.PermissionMode); perm != "" && normalizePermissionPolicy(perm) == safety.PolicyFull && !s.IsFullAccessUnlocked() {
		return SendAckDTO{}, fullAccessLockedError(s.router)
	}

	derivedWorkDir, wdErr := s.resolveWorkingDir(hdr)
	if wdErr != nil {
		return SendAckDTO{}, wdErr
	}

	turnCtx := context.WithoutCancel(ctx)
	ffmpegPath := s.loadConfiguredFFmpegPath()
	effTarget, isACP := s.resolveEffectiveSendTarget(sess, hdr, req.ModelID, req.SessionModelID, req.Effort)
	activeMsgs, _ := sess.Capsule().Messages()
	reuseCtx := harness.AttachmentReuseContext{
		ActiveMessages: activeMsgs,
		HasReadTool:    false,
		IsACP:          isACP,
	}
	prepParts, prepErr := buildSendTurnPartsForHarness(turnCtx, s.local, req.Text, req.Attachments, req.ContextChips, req.MaxImageSide, ffmpegPath, s.router, hdr.PromptState, reuseCtx)
	if prepErr != nil {
		return SendAckDTO{}, prepErr
	}
	if sizeCheckParts := userPartsForSizeCheck(req.Text, prepParts.parts); len(sizeCheckParts) > 0 {
		if _, sizeErr := sess.ValidateUserMessageSize(sizeCheckParts); sizeErr != nil {
			return SendAckDTO{}, fmt.Errorf("%w: %s", session.ErrMessageTooLarge, formatLocalizedString(s.router, "desktop.err.message_too_large"))
		}
	}
	resolvePrompt := s.buildHarnessPromptResolver(turnCtx, hdr, derivedWorkDir, req.Instructions, req.Text, req.Attachments, req.ContextChips, req.MaxImageSide, ffmpegPath)

	autoCompactDisabled := req.CompactAuto != nil && !*req.CompactAuto
	willSwitch := sess.WillSwitchModel(req.ModelID)
	ov := s.checkOversizeTurn(turnCtx, hdr, effTarget, isACP, willSwitch, autoCompactDisabled, req.CompactAt, derivedWorkDir, req.Text, req.Attachments, req.ContextChips, req.MaxImageSide, ffmpegPath, prepParts, activeMsgs, resolvePrompt)
	if ov.needsConfirm && !req.ForceSend {
		largestName := ov.largestAttachment
		largestTok := ov.largestTokens
		if largestName == "" {
			largestName = prepParts.largestAttachment
			largestTok = prepParts.largestTokens
		}
		return SendAckDTO{
			SessionID:            string(sid),
			Accepted:             false,
			NeedsOversizeConfirm: true,
			OversizeReason:       ov.reason,
			EstimatedTokens:      ov.estTok,
			LimitTokens:          ov.limitTok,
			EstimatedBytes:       ov.estBytes,
			LimitBytes:           ov.limitBytes,
			LargestAttachment:    largestName,
			LargestTokens:        largestTok,
			PromptNotices:        ov.notices,
		}, nil
	}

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
	var sendTargetPtr *session.SwitchTarget
	if strings.TrimSpace(req.ModelID) != "" {
		sessionMode := strings.TrimSpace(req.SessionModelID)
		target := s.buildSwitchTarget(strings.TrimSpace(req.ModelID), sessionMode, "", provider.NormalizeEffort(req.Effort), 0)
		if target.ContextWindow <= 0 && strings.EqualFold(target.ModelID, effTarget.ModelID) && effTarget.ContextWindow > 0 {
			target.ContextWindow = effTarget.ContextWindow
		}
		sendTargetPtr = &target
	}
	prevRunState := s.runStates[sid]
	s.runStates[sid] = "working"
	s.mu.Unlock()
	if permToPersist != "" {
		_ = sess.SetPermissionMode(ctx, permToPersist)
	}

	if s.companion != nil {
		go s.companion.EmitSessionState(turnCtx, string(sid), "working", hdr.Title, "Streaming response")
	}

	coalescer := newDeltaCoalescer(s.coalesceWindow, func(env core.DataWitty) {
		emitEvent(s.events, EventDataWitty, env)
	})

	go func() {
		autoCompactDisabled := req.CompactAuto != nil && !*req.CompactAuto
		initialReq := session.SendRequest{
			Text:                      req.Text,
			Parts:                     prepParts.parts,
			HasAttachments:            len(req.Attachments) > 0 || len(req.ContextChips) > 0,
			ClientMessageID:           strings.TrimSpace(req.ClientMessageID),
			Target:                    sendTargetPtr,
			LookupModelCaps:           s.lookupModelCapabilities,
			Instructions:              req.Instructions,
			AddedAttachments:          prepParts.addedAttachments,
			AttachmentRefs:            prepParts.attachmentRefs,
			ResolvePrompt:             resolvePrompt,
			WorkingDir:                derivedWorkDir,
			AutoCompactDisabled:       autoCompactDisabled,
			SkipCompaction:            req.ForceSend && ov.needsConfirm,
			RejectOversizeUnconfirmed: !req.ForceSend,
			AutoCompactPercent:        req.CompactAt,
			Shape: provider.Shape{
				ReasoningSummary:           "auto",
				EncryptedReasoning:         true,
				CacheKey:                   true,
				CacheDeveloperInstructions: true,
				ParallelToolCalls:          true,
			},
			OnInteract: func(iCtx context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
				return s.awaitInteraction(iCtx, sid, hdr.Title, derivedWorkDir, ir)
			},
		}
		s.runTurnLoop(turnCtx, sess, sid, hdr.Title, prevRunState, coalescer, func() error {
			return sess.Send(turnCtx, initialReq, coalescer)
		})
	}()

	return SendAckDTO{SessionID: string(sid), Accepted: true, PromptNotices: ov.notices}, nil
}

// runTurnLoop drives one initial Send or Retry turn and then drains any FIFO-queued steers sequentially in the same goroutine.
// Queued steers survive non-fatal turn errors (the next steer sinks the failed turn first), handle ErrSessionBusy by requeuing
// to the front, and exit cleanly with an empty queue on ErrSessionClosed or hard Cancel.
// runTurnLoop 统一驱动 Send 与 Retry 的外层回合循环：在完成、优雅让位或本轮失败后均按先进先出续跑剩余引导，撞上 ErrSessionBusy 时放回队首且保证退出时队列清空。
func (s *Session) runTurnLoop(
	turnCtx context.Context,
	sess *session.Session,
	sid core.SessionID,
	fallbackTitle string,
	prevRunState string,
	coalescer *deltaCoalescer,
	runInitial func() error,
) {
	defer coalescer.Flush()

	captureSelSeq := func() uint64 {
		s.mu.Lock()
		seq := s.selectedModelSeq[sid]
		s.mu.Unlock()
		return seq
	}
	syncCommittedDisplayModel := func(seqBefore uint64) {
		freshHdr, hErr := sess.Header()
		if hErr != nil || strings.TrimSpace(freshHdr.ModelID) == "" {
			return
		}
		s.mu.Lock()
		if s.selectedModelSeq[sid] == seqBefore {
			s.selectedModels[sid] = session.SwitchTarget{
				ModelID:       strings.TrimSpace(freshHdr.ModelID),
				Effort:        freshHdr.Effort,
				ContextWindow: freshHdr.ContextWindow,
			}
		}
		s.mu.Unlock()
	}

	seqBefore := captureSelSeq()
	turnErr := runInitial()
	coalescer.Flush()
	if turnErr == nil {
		syncCommittedDisplayModel(seqBefore)
	}

	runningSteer := false
	var curSteerReq session.SendRequest
	var curSteerTarget *session.SwitchTarget
	busyRetries := 0

	for {
		curTitle := fallbackTitle
		if freshHdr, hErr := sess.Header(); hErr == nil && strings.TrimSpace(freshHdr.Title) != "" {
			curTitle = freshHdr.Title
		}

		if turnErr != nil {
			if errors.Is(turnErr, session.ErrSessionClosed) {
				_ = sess.DiscardPendingSteers()
				if env, envErr := core.NewDataWitty(core.KindSystemError, sid, 0, session.ErrorPayload{Message: turnErr.Error()}); envErr == nil {
					emitEvent(s.events, EventDataWitty, env)
				}
				s.setRunState(context.Background(), sid, "error", curTitle, turnErr.Error())
				return
			}
			if errors.Is(turnErr, session.ErrSessionBusy) {
				if runningSteer {
					if sess.PushFrontPendingSteer(curSteerReq, curSteerTarget) {
						return
					}
					if sess.State() == session.StateIdle && !sess.IsCancelledSteer(curSteerReq.ClientMessageID) && busyRetries < 8 {
						busyRetries++
						curSteerReq.Target = curSteerTarget
						seqBefore = captureSelSeq()
						turnErr = sess.SendPendingSteer(turnCtx, curSteerReq, coalescer)
						coalescer.Flush()
						if turnErr == nil {
							syncCommittedDisplayModel(seqBefore)
						}
						continue
					}
					return
				}
				if sess.State() == session.StateIdle {
					fallback := prevRunState
					if fallback == "" || fallback == "working" {
						fallback = "idle"
					}
					s.setRunState(context.Background(), sid, fallback, curTitle, "")
				}
				return
			}

			errClientMsgID := ""
			if runningSteer {
				errClientMsgID = strings.TrimSpace(curSteerReq.ClientMessageID)
			}
			if errors.Is(turnErr, session.ErrMessageTooLarge) {
				msg := formatLocalizedString(s.router, "desktop.err.message_too_large")
				if env, envErr := core.NewDataWitty(core.KindSystemError, sid, 0, session.ErrorPayload{
					Code:            session.ErrCodeMessageTooLarge,
					Message:         msg,
					ClientMessageID: errClientMsgID,
				}); envErr == nil {
					emitEvent(s.events, EventDataWitty, env)
				}
			} else if errors.Is(turnErr, session.ErrTurnOversize) {
				if env, envErr := core.NewDataWitty(core.KindSystemError, sid, 0, session.ErrorPayload{
					Code:            session.ErrCodeTurnOversize,
					Message:         turnErr.Error(),
					ClientMessageID: errClientMsgID,
				}); envErr == nil {
					emitEvent(s.events, EventDataWitty, env)
				}
			} else if errors.Is(turnErr, session.ErrEmptyInput) || errors.Is(turnErr, session.ErrInvalidConfig) {
				if env, envErr := core.NewDataWitty(core.KindSystemError, sid, 0, session.ErrorPayload{
					Message:         turnErr.Error(),
					ClientMessageID: errClientMsgID,
				}); envErr == nil {
					emitEvent(s.events, EventDataWitty, env)
				}
			}

			if nextReq, nextTarget, ok := sess.TakePendingSteer(); ok {
				nextReq.Target = nextTarget
				runningSteer = true
				curSteerReq = nextReq
				curSteerTarget = nextTarget
				busyRetries = 0
				seqBefore = captureSelSeq()
				turnErr = sess.SendPendingSteer(turnCtx, nextReq, coalescer)
				coalescer.Flush()
				if turnErr == nil {
					syncCommittedDisplayModel(seqBefore)
				}
				continue
			}

			if errors.Is(turnErr, context.Canceled) {
				s.setRunState(context.Background(), sid, "idle", curTitle, "Cancelled")
				return
			}
			s.setRunState(context.Background(), sid, "error", curTitle, turnErr.Error())
			return
		}

		if nextReq, nextTarget, ok := sess.TakePendingSteer(); ok {
			nextReq.Target = nextTarget
			runningSteer = true
			curSteerReq = nextReq
			curSteerTarget = nextTarget
			busyRetries = 0
			seqBefore = captureSelSeq()
			turnErr = sess.SendPendingSteer(turnCtx, nextReq, coalescer)
			coalescer.Flush()
			if turnErr == nil {
				syncCommittedDisplayModel(seqBefore)
			}
			continue
		}

		s.setRunState(context.Background(), sid, "done", curTitle, "Turn completed")
		return
	}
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

	// Reject late-arriving steers that were already cancelled by an earlier Stop/Cancel BEFORE converting idle steers to Send.
	if sess.IsCancelledSteer(req.ClientMessageID) {
		return SendAckDTO{SessionID: string(sid), Accepted: false, Cancelled: true}, nil
	}

	if perm := strings.TrimSpace(req.PermissionMode); perm != "" && normalizePermissionPolicy(perm) == safety.PolicyFull && !s.IsFullAccessUnlocked() {
		return SendAckDTO{}, fullAccessLockedError(s.router)
	}

	derivedWorkDir, wdErr := s.resolveWorkingDir(hdr)
	if wdErr != nil {
		return SendAckDTO{}, wdErr
	}

	turnCtx := context.WithoutCancel(ctx)
	ffmpegPath := s.loadConfiguredFFmpegPath()
	effTarget, isACP := s.resolveEffectiveSendTarget(sess, hdr, req.ModelID, req.SessionModelID, req.Effort)
	activeMsgs, _ := sess.Capsule().Messages()
	reuseCtx := harness.AttachmentReuseContext{
		ActiveMessages: activeMsgs,
		HasReadTool:    false,
		IsACP:          isACP,
	}
	prepParts, prepErr := buildSendTurnPartsForHarness(turnCtx, s.local, req.Text, req.Attachments, req.ContextChips, req.MaxImageSide, ffmpegPath, s.router, hdr.PromptState, reuseCtx)
	if prepErr != nil {
		return SendAckDTO{}, prepErr
	}
	if sizeCheckParts := userPartsForSizeCheck(req.Text, prepParts.parts); len(sizeCheckParts) > 0 {
		if _, sizeErr := sess.ValidateUserMessageSize(sizeCheckParts); sizeErr != nil {
			return SendAckDTO{}, fmt.Errorf("%w: %s", session.ErrMessageTooLarge, formatLocalizedString(s.router, "desktop.err.message_too_large"))
		}
	}
	resolvePrompt := s.buildHarnessPromptResolver(turnCtx, hdr, derivedWorkDir, req.Instructions, req.Text, req.Attachments, req.ContextChips, req.MaxImageSide, ffmpegPath)

	steerAutoCompactDisabled := req.CompactAuto != nil && !*req.CompactAuto
	steerWillSwitch := sess.WillSwitchModel(req.ModelID)
	ov := s.checkOversizeTurn(turnCtx, hdr, effTarget, isACP, steerWillSwitch, steerAutoCompactDisabled, req.CompactAt, derivedWorkDir, req.Text, req.Attachments, req.ContextChips, req.MaxImageSide, ffmpegPath, prepParts, activeMsgs, resolvePrompt)
	if ov.needsConfirm && !req.ForceSend {
		largestName := ov.largestAttachment
		largestTok := ov.largestTokens
		if largestName == "" {
			largestName = prepParts.largestAttachment
			largestTok = prepParts.largestTokens
		}
		return SendAckDTO{
			SessionID:            string(sid),
			Accepted:             false,
			NeedsOversizeConfirm: true,
			OversizeReason:       ov.reason,
			EstimatedTokens:      ov.estTok,
			LimitTokens:          ov.limitTok,
			EstimatedBytes:       ov.estBytes,
			LimitBytes:           ov.limitBytes,
			LargestAttachment:    largestName,
			LargestTokens:        largestTok,
			PromptNotices:        ov.notices,
		}, nil
	}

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

	var targetPtr *session.SwitchTarget
	if strings.TrimSpace(req.ModelID) != "" {
		sessionMode := strings.TrimSpace(req.SessionModelID)
		target := s.buildSwitchTarget(strings.TrimSpace(req.ModelID), sessionMode, "", provider.NormalizeEffort(req.Effort), 0)
		if target.ContextWindow <= 0 && strings.EqualFold(target.ModelID, effTarget.ModelID) && effTarget.ContextWindow > 0 {
			target.ContextWindow = effTarget.ContextWindow
		}
		targetPtr = &target
	}

	// Defer authoritative attachment ID/reuse materialization to serial execution inside ResolvePrompt (D1)
	// so queued steers A, B, A see each preceding turn's committed PromptState in exact FIFO order.
	steerReq := session.SendRequest{
		Text:                      req.Text,
		Parts:                     nil,
		HasAttachments:            len(req.Attachments) > 0 || len(req.ContextChips) > 0,
		ClientMessageID:           strings.TrimSpace(req.ClientMessageID),
		LookupModelCaps:           s.lookupModelCapabilities,
		Instructions:              req.Instructions,
		ResolvePrompt:             resolvePrompt,
		WorkingDir:                derivedWorkDir,
		AutoCompactDisabled:       steerAutoCompactDisabled,
		SkipCompaction:            req.ForceSend && ov.needsConfirm,
		RejectOversizeUnconfirmed: !req.ForceSend,
		AutoCompactPercent:        req.CompactAt,
		Shape: provider.Shape{
			ReasoningSummary:           "auto",
			EncryptedReasoning:         true,
			CacheKey:                   true,
			CacheDeveloperInstructions: true,
			ParallelToolCalls:          true,
		},
		OnInteract: func(iCtx context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
			return s.awaitInteraction(iCtx, sid, hdr.Title, derivedWorkDir, ir)
		},
	}

	queued, steerErr := sess.Steer(steerReq, targetPtr)
	if steerErr != nil {
		if errors.Is(steerErr, session.ErrSteerCancelled) {
			return SendAckDTO{SessionID: string(sid), Accepted: false, Cancelled: true}, nil
		}
		return SendAckDTO{}, steerErr
	}
	if !queued {
		if sess.IsCancelledSteer(req.ClientMessageID) {
			return SendAckDTO{SessionID: string(sid), Accepted: false, Cancelled: true}, nil
		}
		// Reconcile the microsecond handoff window where executeTurn returned StateIdle before the outer goroutine wrote runStates="done".
		s.mu.Lock()
		if s.runStates[sid] == "working" || s.runStates[sid] == "asking" {
			if sess.State() == session.StateIdle {
				s.runStates[sid] = "idle"
			}
		}
		s.mu.Unlock()
		ack, sendErr := s.Send(ctx, req)
		if sendErr != nil && strings.Contains(strings.ToLower(sendErr.Error()), "busy") {
			// Another concurrent Send/Steer won the microsecond idle slot; retry queueing as a Steer instead of dropping.
			if retryQueued, retryErr := sess.Steer(steerReq, targetPtr); retryErr == nil && retryQueued {
				return SendAckDTO{SessionID: string(sid), Accepted: true, PromptNotices: ov.notices}, nil
			} else if errors.Is(retryErr, session.ErrSteerCancelled) {
				return SendAckDTO{SessionID: string(sid), Accepted: false, Cancelled: true}, nil
			}
		}
		return ack, sendErr
	}
	return SendAckDTO{SessionID: string(sid), Accepted: true, PromptNotices: ov.notices}, nil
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

	if perm := strings.TrimSpace(req.PermissionMode); perm != "" && normalizePermissionPolicy(perm) == safety.PolicyFull && !s.IsFullAccessUnlocked() {
		return SendAckDTO{}, fullAccessLockedError(s.router)
	}

	derivedWorkDir, wdErr := s.resolveWorkingDir(hdr)
	if wdErr != nil {
		return SendAckDTO{}, wdErr
	}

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
	var retryTargetPtr *session.SwitchTarget
	if strings.TrimSpace(req.ModelID) != "" {
		sessionMode := strings.TrimSpace(req.SessionModelID)
		target := s.buildSwitchTarget(strings.TrimSpace(req.ModelID), sessionMode, "", provider.NormalizeEffort(req.Effort), 0)
		retryTargetPtr = &target
	}
	prevRunState := s.runStates[sid]
	s.runStates[sid] = "working"
	s.mu.Unlock()
	if permToPersist != "" {
		_ = sess.SetPermissionMode(ctx, permToPersist)
	}

	turnCtx := context.WithoutCancel(ctx)
	if s.companion != nil {
		go s.companion.EmitSessionState(turnCtx, string(sid), "working", hdr.Title, "Retrying response")
	}

	coalescer := newDeltaCoalescer(s.coalesceWindow, func(env core.DataWitty) {
		emitEvent(s.events, EventDataWitty, env)
	})

	go func() {
		autoCompactDisabled := req.CompactAuto != nil && !*req.CompactAuto
		resolvePrompt := s.buildHarnessPromptResolver(turnCtx, hdr, derivedWorkDir, req.Instructions, "", nil, nil, req.MaxImageSide, "")
		retryOpts := session.RetryOptions{
			StripAttachments:    req.StripAttachments,
			Target:              retryTargetPtr,
			LookupModelCaps:     s.lookupModelCapabilities,
			ModelID:             strings.TrimSpace(req.ModelID),
			SessionModelID:      strings.TrimSpace(req.SessionModelID),
			Effort:              provider.NormalizeEffort(req.Effort),
			Instructions:        req.Instructions,
			HasInstructions:     strings.TrimSpace(req.Instructions) != "",
			ResolvePrompt:       resolvePrompt,
			WorkingDir:          derivedWorkDir,
			AutoCompactDisabled: autoCompactDisabled,
			AutoCompactPercent:  req.CompactAt,
			OnInteract: func(iCtx context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
				return s.awaitInteraction(iCtx, sid, hdr.Title, derivedWorkDir, ir)
			},
		}
		s.runTurnLoop(turnCtx, sess, sid, hdr.Title, prevRunState, coalescer, func() error {
			return sess.Retry(turnCtx, retryOpts, coalescer)
		})
	}()

	return SendAckDTO{SessionID: string(sid), Accepted: true}, nil
}

// Compact executes an explicit /compact fold-and-summarize pass on an idle session and resets any bloated remote ACP binding.
// Compact 对空闲会话执行主动 /compact 折叠与摘要压缩，清理膨胀的远端 ACP 绑定并返回压缩前后 Token 估算值。
func (s *Session) Compact(ctx context.Context, req CompactSessionReq) (CompactResultDTO, error) {
	sess, err := s.openValidated(ctx, req.SessionID)
	if err != nil {
		return CompactResultDTO{}, err
	}
	sid := sess.ID()
	hdr, _ := sess.Header()

	s.mu.Lock()
	curState := s.runStates[sid]
	if curState == "working" || curState == "asking" || sess.State() != session.StateIdle {
		s.mu.Unlock()
		return CompactResultDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.session_busy"))
	}
	s.runStates[sid] = "working"
	s.mu.Unlock()

	modelID := strings.TrimSpace(req.ModelID)
	effort := provider.NormalizeEffort(req.Effort)
	if modelID != "" {
		target := s.buildSwitchTarget(modelID, "", "", effort, 0)
		modelID = target.ModelID
		if effort == "" {
			effort = target.Effort
		}
	}

	coalescer := newDeltaCoalescer(s.coalesceWindow, func(env core.DataWitty) {
		emitEvent(s.events, EventDataWitty, env)
	})
	res, cErr := sess.CompactNow(ctx, session.CompactOptions{
		ModelID: modelID,
		Effort:  effort,
	}, coalescer)
	coalescer.Flush()
	if nextReq, nextTarget, ok := sess.TakePendingSteer(); ok {
		turnCtx := context.WithoutCancel(ctx)
		nextReq.Target = nextTarget
		nextCoalescer := newDeltaCoalescer(s.coalesceWindow, func(env core.DataWitty) {
			emitEvent(s.events, EventDataWitty, env)
		})
		s.mu.Lock()
		s.runStates[sid] = "working"
		s.mu.Unlock()
		go s.runTurnLoop(turnCtx, sess, sid, hdr.Title, "idle", nextCoalescer, func() error {
			return sess.SendPendingSteer(turnCtx, nextReq, nextCoalescer)
		})
	} else {
		s.setRunState(context.Background(), sid, "idle", hdr.Title, "Idle")
	}
	if cErr != nil {
		return CompactResultDTO{}, cErr
	}
	activeCount := 0
	if msgs, mErr := sess.Capsule().Messages(); mErr == nil {
		activeCount = len(msgs)
	}
	return CompactResultDTO{
		SessionID:      string(sid),
		Compacted:      res.Compacted,
		TokensBefore:   res.TokensBefore,
		TokensAfter:    res.TokensAfter,
		ActiveMessages: activeCount,
	}, nil
}

// Cancel aborts an in-progress turn on sidStr immediately, cancels any unstarted queued or in-transit steers,
// and returns the ordered list of unsent steer ClientMessageIDs so the UI can return them to the composer draft.
// Cancel 立即中止指定会话正在执行的回合，清空未开跑与在途延迟引导，并按原排队顺序返回未开跑引导的 ClientMessageID 列表。
func (s *Session) Cancel(ctx context.Context, sidStr string, pendingClientIDs []string) (CancelResultDTO, error) {
	sess, err := s.openValidated(ctx, sidStr)
	if err != nil {
		return CancelResultDTO{}, err
	}
	unsent := sess.Cancel(pendingClientIDs...)
	if unsent == nil {
		unsent = []string{}
	}
	return CancelResultDTO{
		SessionID:      string(sess.ID()),
		UnsentSteerIDs: unsent,
	}, nil
}

// loadPromptRuntimePrefs loads normalized desktop runtime preferences from settings.json for backend prompt assembly.
// loadPromptRuntimePrefs 从 settings.json 读取规范化后的桌面运行偏好，供后端统一装配提示词使用。
func (s *Session) loadPromptRuntimePrefs() DesktopPrefsDTO {
	if s.local == nil {
		return DefaultDesktopPrefs()
	}
	var sec desktopSectionDoc
	ok, err := core.LoadSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, &sec)
	if err != nil || !ok {
		return DefaultDesktopPrefs()
	}
	return normalizeDesktopPrefs(sec.Prefs)
}

// resolveProjectRuleText looks up the session's bound project rule by ProjectID, falling back to legacy project-name keys.
// resolveProjectRuleText 优先按 ProjectID 查找当前绑定项目的自定义规则，找不到时兼容旧版按项目名键名存储的规则。
func (s *Session) resolveProjectRuleText(hdr capsule.SessionHeader, prefs DesktopPrefsDTO) string {
	if len(prefs.ProjectAgentsMd) == 0 || hdr.ProjectID == "" || hdr.ProjectID == core.DefaultProjectID {
		return ""
	}
	if v := strings.TrimSpace(prefs.ProjectAgentsMd[string(hdr.ProjectID)]); v != "" {
		return v
	}
	if s.local != nil {
		if metaPath, err := s.local.ProjectMetaFile(hdr.ProjectID); err == nil {
			if meta, mErr := core.LoadProjectMeta(metaPath); mErr == nil {
				if name := strings.TrimSpace(meta.Name); name != "" {
					if v := strings.TrimSpace(prefs.ProjectAgentsMd[name]); v != "" {
						return v
					}
				}
			}
		}
	}
	return ""
}

// userPartsForSizeCheck returns non-empty user message parts (falling back to trimmed text) for synchronous physical-cap validation.
// userPartsForSizeCheck 返回用于单记录 JSON 物理上限校验的非空用户内容块（无附件时回退为去空白文本）。
func userPartsForSizeCheck(text string, parts []provider.Part) []provider.Part {
	if len(parts) > 0 {
		return parts
	}
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		return []provider.Part{{Kind: provider.PartText, Text: trimmed}}
	}
	return nil
}

// oversizeCheckResult summarizes the synchronous pre-slot oversize evaluation and non-chat prompt notices.
// oversizeCheckResult 汇总占槽前的同步超限预检结果（区分 token 与 ACP 字节超限）及非对话提示。
type oversizeCheckResult struct {
	needsConfirm      bool
	reason            string
	estTok            int
	limitTok          int
	estBytes          int
	limitBytes        int
	largestAttachment string
	largestTokens     int
	notices           []string
}

// lookupModelCapabilities exposes zero-network provider config capability lookup to core/session without importing desktop/service.
// lookupModelCapabilities 向 core/session 提供零网络模型能力查询回调，确保旧会话零窗口头在省略模型时也能命中真实配置窗口。
func (s *Session) lookupModelCapabilities(modelID string) (provider.Capabilities, bool) {
	if s.provider == nil || strings.TrimSpace(modelID) == "" || strings.EqualFold(strings.TrimSpace(modelID), "Fusion") {
		return provider.Capabilities{}, false
	}
	return s.provider.lookupModelCapabilities(modelID)
}

// resolveEffectiveSendTarget resolves the exact SwitchTarget (model + context window) and ACP flag matching prepareModelBeforeSend.
// Precedence: explicit reqModelID > session pendingModel > session activeModel > SessionHeader.ModelID;
// real configured window (same-model header > provider config > builtin spec) is resolved BEFORE 128k fallback (P2-3).
// resolveEffectiveSendTarget 按与执行期 1:1 一致的优先级解析本轮目标与真实上下文窗口，避免旧会话零窗口被兜底值提前覆盖。
func (s *Session) resolveEffectiveSendTarget(
	sess *session.Session,
	hdr capsule.SessionHeader,
	reqModelID string,
	reqSessionModelID string,
	reqEffort string,
) (session.SwitchTarget, bool) {
	base := sess.EffectiveTargetRaw()
	var target session.SwitchTarget
	if strings.TrimSpace(reqModelID) != "" {
		target = s.buildSwitchTarget(strings.TrimSpace(reqModelID), strings.TrimSpace(reqSessionModelID), "", provider.NormalizeEffort(reqEffort), 0)
		if target.ContextWindow <= 0 && strings.EqualFold(target.ModelID, base.ModelID) && base.ContextWindow > 0 {
			target.ContextWindow = base.ContextWindow
		}
	} else {
		target = base
		if strings.TrimSpace(target.ModelID) == "" && strings.TrimSpace(hdr.ModelID) != "" {
			target = s.buildSwitchTarget(strings.TrimSpace(hdr.ModelID), "", "", hdr.Effort, hdr.ContextWindow)
		} else if target.ContextWindow <= 0 && strings.TrimSpace(target.ModelID) != "" {
			sameHeaderWin := 0
			if strings.EqualFold(strings.TrimSpace(hdr.ModelID), strings.TrimSpace(target.ModelID)) && hdr.ContextWindow > 0 {
				sameHeaderWin = hdr.ContextWindow
			}
			enriched := s.buildSwitchTarget(target.ModelID, target.SessionModelID, target.Origin, target.Effort, sameHeaderWin)
			if enriched.ContextWindow > 0 {
				target.ContextWindow = enriched.ContextWindow
			}
			if !target.CapsResolved && enriched.CapsResolved {
				target.Caps = enriched.Caps
				target.CapsResolved = true
			}
		}
	}
	if target.ContextWindow <= 0 {
		if spec, ok := provider.LookupBuiltinSpec(target.ModelID); ok && spec.ContextWindow > 0 {
			target.ContextWindow = spec.ContextWindow
		} else {
			target.ContextWindow = harness.DefaultContextWindow
		}
	}
	isACP := false
	if s.switcher != nil && strings.TrimSpace(target.ModelID) != "" {
		prefix, _ := s.switcher.BackendOf(target.ModelID)
		_, isACP = s.switcher.AgentBackend(prefix)
	}
	return target, isACP
}

// buildHarnessPromptResolver builds a session.PromptResolver closure shared by Send, Steer, and Retry using core/harness.
// At execution time, non-retry turns materialize attachments sequentially against the latest committed PromptState & visible history (D1/C2),
// while Retry refreshes prompt rules and preserves the pending turn's added attachment registrations unless StripAttachments is set (D2).
// buildHarnessPromptResolver 构造供 Send、Steer、Retry 共用的提示词与附件执行期解析回调，确保排队 Steer 严格按序分配 ID 且 Retry 不丢失附件登记。
func (s *Session) buildHarnessPromptResolver(
	turnCtx context.Context,
	hdr capsule.SessionHeader,
	derivedWorkDir string,
	explicitInstructions string,
	rawText string,
	rawAttachments []AttachmentDTO,
	rawChips []ContextChipDTO,
	maxImageSide int,
	ffmpegPath string,
) session.PromptResolver {
	// Snapshot slices so queued steers cannot alias caller slices.
	attsCopy := append([]AttachmentDTO(nil), rawAttachments...)
	chipsCopy := append([]ContextChipDTO(nil), rawChips...)
	isUnbound := hdr.ProjectID == "" || hdr.ProjectID == core.DefaultProjectID

	return func(rc session.PromptResolveContext) session.PromptResolution {
		prefs := s.loadPromptRuntimePrefs()
		repoFiles, _ := harness.DiscoverRepoAgentsFiles(derivedWorkDir, isUnbound)
		projRules := s.resolveProjectRuleText(hdr, prefs)
		if extra := strings.TrimSpace(explicitInstructions); extra != "" {
			if projRules != "" {
				projRules = projRules + "\n\n" + extra
			} else {
				projRules = extra
			}
		}
		today := time.Now().Format("2006-01-02")

		in := harness.PromptInput{
			IsACP:            rc.IsACP,
			AnswerLanguage:   prefs.AnswerLanguage,
			ThinkingLanguage: prefs.ThinkingLanguage,
			WorkingDir:       derivedWorkDir,
			LocalDate:        today,
			Persona:          prefs.PersonaMd,
			RepoFiles:        repoFiles,
			ProjectRules:     projRules,
			GlobalRules:      prefs.GlobalAgentsMd,
			HasTools:         rc.HasTools,
			ContextWindow:    rc.ContextWindow,
		}
		resolved := harness.ResolveSessionPromptDetailed(
			in,
			rc.TargetModelID,
			rc.Switched,
			rc.Compacted,
			rc.CompactionUpTo,
			rc.CurrentContextLen,
			rc.PriorPrompt,
		)

		out := session.PromptResolution{
			Instructions:      resolved.OpeningBlock,
			FreshInstructions: resolved.FreshOpeningBlock,
			DeveloperUpdate:   resolved.DeveloperUpdate,
			NextState:         resolved.NextState,
		}

		if rc.IsRetry {
			if !rc.StripAttachments && len(rc.PendingAttachments) > 0 && out.NextState != nil {
				if out.NextState.SeenAttachments == nil {
					out.NextState.SeenAttachments = make(map[string]capsule.SeenAttachment, len(rc.PendingAttachments))
				}
				added := make(map[string]capsule.SeenAttachment, len(rc.PendingAttachments))
				for k, v := range rc.PendingAttachments {
					out.NextState.SeenAttachments[k] = v
					added[k] = v
					if v.ID >= out.NextState.NextFileID {
						out.NextState.NextFileID = v.ID + 1
					}
				}
				out.AddedAttachments = added
			}
			// R4/P2-1/P1-4/P2-2: Re-evaluate trusted pending attachment parts against current visible history & tool capabilities on Retry
			// (skipping preview calls where PendingUserParts is empty).
			if !rc.StripAttachments && len(rc.PendingUserParts) > 0 {
				rebuilt, rebuiltRefs, rErr := s.rebuildRetryUserParts(rc.PendingUserParts, rc.PendingAttachmentRefs, rc.HasAttachments, out.NextState, rc.ActiveMessages, rc.HasTools, rc.IsACP)
				if rErr != nil {
					out.Err = rErr
					return out
				}
				out.UserParts = rebuilt
				out.AttachmentRefs = rebuiltRefs
				// P2-2: Advance NextFileID over all retained attachment IDs (including partial docs without inserting them into SeenAttachments).
				if out.NextState != nil {
					for _, rr := range rebuiltRefs {
						if rr.ID >= out.NextState.NextFileID {
							out.NextState.NextFileID = rr.ID + 1
						}
					}
				}
				if rc.IsACP && hasAnyReusedFilePart(rebuilt) {
					if freshRebuilt, _, fErr := s.rebuildRetryUserParts(rc.PendingUserParts, rc.PendingAttachmentRefs, rc.HasAttachments, out.NextState, nil, false, true); fErr == nil && len(freshRebuilt) > 0 {
						out.FreshUserParts = freshRebuilt
					}
				}
			}
			return out
		}

		if len(attsCopy) > 0 || len(chipsCopy) > 0 {
			reuseCtx := harness.AttachmentReuseContext{
				ActiveMessages: rc.ActiveMessages,
				HasReadTool:    rc.HasTools,
				IsACP:          rc.IsACP,
			}
			prep, err := buildSendTurnPartsForHarness(turnCtx, s.local, rawText, attsCopy, chipsCopy, maxImageSide, ffmpegPath, s.router, out.NextState, reuseCtx)
			if err != nil {
				out.Err = err
				return out
			}
			out.UserParts = prep.parts
			out.AddedAttachments = prep.addedAttachments
			out.AttachmentRefs = prep.attachmentRefs
			if out.NextState != nil && prep.attachmentState != nil {
				out.NextState.NextFileID = prep.attachmentState.NextFileID
				out.NextState.SeenAttachments = prep.attachmentState.SeenAttachments
			}
			// R2: When targeting ACP and any attachment was emitted as a reused tag, also prepare inline fallback parts
			// so if remote session/resume fails and 64 KiB preamble drops the earlier body, ACP can inline the body cleanly.
			if rc.IsACP && hasAnyReusedFilePart(prep.parts) {
				freshReuseCtx := harness.AttachmentReuseContext{
					ActiveMessages: nil,
					HasReadTool:    false,
					IsACP:          true,
				}
				if freshPrep, fErr := buildSendTurnPartsForHarness(turnCtx, s.local, rawText, attsCopy, chipsCopy, maxImageSide, ffmpegPath, s.router, out.NextState, freshReuseCtx); fErr == nil && len(freshPrep.parts) > 0 {
					out.FreshUserParts = freshPrep.parts
				}
			}
		}
		return out
	}
}

// checkOversizeTurn synchronously checks whether fixed prompt parts plus this single user turn exceed compact limit L
// (including post-compaction attachment re-inlining per R1, or ACP turn UTF-8 byte ceiling including DeveloperUpdate per S7)
// before occupying the execution slot or compacting history.
// checkOversizeTurn 同步估算单条消息是否超出发送水位 L（含自动压缩触发附件正文回弹预判）或 ACP 160 KiB 本轮新增字节上限（含规则更新块）。
func (s *Session) checkOversizeTurn(
	turnCtx context.Context,
	hdr capsule.SessionHeader,
	target session.SwitchTarget,
	isACP bool,
	switching bool,
	autoCompactDisabled bool,
	compactAt int,
	derivedWD string,
	text string,
	rawAttachments []AttachmentDTO,
	rawChips []ContextChipDTO,
	maxImageSide int,
	ffmpegPath string,
	prepParts preparedTurnUserParts,
	activeMsgs []provider.Message,
	resolvePrompt session.PromptResolver,
) oversizeCheckResult {
	ctxWin := target.ContextWindow
	if ctxWin <= 0 {
		ctxWin = harness.DefaultContextWindow
	}
	pct := 85
	if compactAt >= 50 && compactAt <= 95 {
		pct = compactAt
	}
	limitTok := (ctxWin * pct) / 100
	if limitTok <= 0 {
		return oversizeCheckResult{}
	}

	userParts := userPartsForSizeCheck(text, prepParts.parts)
	if len(userParts) == 0 {
		return oversizeCheckResult{limitTok: limitTok}
	}

	// Collect non-chat assembly notices from the opening block preview.
	var notices []string
	prefs := s.loadPromptRuntimePrefs()
	isUnbound := hdr.ProjectID == "" || hdr.ProjectID == core.DefaultProjectID
	if derivedWD != "" {
		repoFiles, _ := harness.DiscoverRepoAgentsFiles(derivedWD, isUnbound)
		assembled := harness.BuildOpeningBlock(harness.PromptInput{
			IsACP:            isACP,
			AnswerLanguage:   prefs.AnswerLanguage,
			ThinkingLanguage: prefs.ThinkingLanguage,
			WorkingDir:       derivedWD,
			Persona:          prefs.PersonaMd,
			RepoFiles:        repoFiles,
			ProjectRules:     s.resolveProjectRuleText(hdr, prefs),
			GlobalRules:      prefs.GlobalAgentsMd,
			HasTools:         false,
			ContextWindow:    ctxWin,
		})
		notices = assembled.Notices
	}

	sanitized := provider.SanitizeHistory(activeMsgs, target.Origin, target.Caps)
	turnTok := capsule.EstimateMessagesTokens([]provider.Message{{Role: provider.RoleUser, Parts: userParts}})

	if isACP {
		var previewInst, previewFreshInst, previewDevUpd string
		if resolvePrompt != nil {
			res := resolvePrompt(session.PromptResolveContext{
				TargetModelID:     target.ModelID,
				ContextWindow:     ctxWin,
				IsACP:             true,
				Switched:          switching,
				CompactionUpTo:    hdr.CompactionUpTo,
				CurrentContextLen: len(sanitized),
				ActiveMessages:    sanitized,
				IsRetry:           true,
				PriorPrompt:       hdr.PromptState,
			})
			previewInst = res.Instructions
			previewFreshInst = res.FreshInstructions
			previewDevUpd = res.DeveloperUpdate
		}

		// Build fresh inline fallback parts when any attachment was emitted as reused="true" so the
		// shared provider-layer ACP estimator evaluates the exact session/new fallback branch (P1-2/P1-3).
		var freshParts []provider.Part
		effectiveLargestName := prepParts.largestAttachment
		effectiveLargestTok := prepParts.largestTokens
		if hasAnyReusedFilePart(userParts) && (len(rawAttachments) > 0 || len(rawChips) > 0) {
			if reInlined, rErr := buildSendTurnPartsForHarness(turnCtx, s.local, text, rawAttachments, rawChips, maxImageSide, ffmpegPath, s.router, hdr.PromptState, harness.AttachmentReuseContext{
				ActiveMessages: nil,
				HasReadTool:    false,
				IsACP:          true,
			}); rErr == nil && len(reInlined.parts) > 0 {
				freshParts = reInlined.parts
				if reInlined.largestTokens > effectiveLargestTok {
					effectiveLargestName = reInlined.largestAttachment
					effectiveLargestTok = reInlined.largestTokens
				}
			}
		}

		previewMsgs := make([]provider.Message, 0, len(sanitized)+2)
		previewMsgs = append(previewMsgs, sanitized...)
		if strings.TrimSpace(previewDevUpd) != "" {
			previewMsgs = append(previewMsgs, provider.Message{
				Role:  provider.RoleDeveloper,
				Parts: []provider.Part{{Kind: provider.PartText, Text: previewDevUpd}},
			})
		}
		previewMsgs = append(previewMsgs, provider.Message{Role: provider.RoleUser, Parts: userParts})

		attRefs := make([]provider.AgentAttachmentPartRef, 0, len(prepParts.attachmentRefs))
		for _, ar := range prepParts.attachmentRefs {
			attRefs = append(attRefs, provider.AgentAttachmentPartRef{
				PartIndex: ar.PartIndex,
				ID:        ar.ID,
				Name:      ar.Name,
				SHA256:    ar.SHA256,
				Partial:   ar.Partial,
			})
		}
		previewReq := provider.Request{
			ModelID:      target.ModelID,
			Instructions: previewInst,
			Messages:     previewMsgs,
			Effort:       target.Effort,
			SessionID:    string(hdr.SessionID),
			WorkingDir:   derivedWD,
		}
		previewOpts := provider.AgentTurnOptions{
			FreshInstructions:    previewFreshInst,
			FreshUserParts:       freshParts,
			AbsorbedHistoryCount: len(sanitized),
			AttachmentRefs:       attRefs,
		}

		maxTok := turnTok
		maxBytes := 0
		if s.switcher != nil {
			if est, ok := s.switcher.EstimateAgentPayload(previewReq, previewOpts); ok {
				freshTok := capsule.EstimateMessagesTokens([]provider.Message{{Role: provider.RoleUser, Parts: est.FreshTurnParts}})
				maxTok = freshTok
				maxBytes = est.FreshNewBytes
				if est.CanResume {
					resumeTok := capsule.EstimateMessagesTokens([]provider.Message{{Role: provider.RoleUser, Parts: est.ResumeTurnParts}})
					if resumeTok > maxTok {
						maxTok = resumeTok
					}
					if est.ResumeNewBytes > maxBytes {
						maxBytes = est.ResumeNewBytes
					}
				}
			} else {
				maxBytes = len(previewDevUpd)
				for _, p := range userParts {
					if p.Kind == provider.PartText {
						maxBytes += len(p.Text)
					}
				}
			}
		}

		if maxTok > limitTok {
			return oversizeCheckResult{
				needsConfirm:      true,
				reason:            "tokens",
				estTok:            maxTok,
				limitTok:          limitTok,
				estBytes:          maxBytes,
				limitBytes:        harness.ACPSafePromptBytes,
				largestAttachment: effectiveLargestName,
				largestTokens:     effectiveLargestTok,
				notices:           notices,
			}
		}
		if maxBytes > harness.ACPSafePromptBytes {
			return oversizeCheckResult{
				needsConfirm:      true,
				reason:            "bytes",
				estTok:            maxTok,
				limitTok:          limitTok,
				estBytes:          maxBytes,
				limitBytes:        harness.ACPSafePromptBytes,
				largestAttachment: effectiveLargestName,
				largestTokens:     effectiveLargestTok,
				notices:           notices,
			}
		}
		return oversizeCheckResult{
			estTok:            maxTok,
			limitTok:          limitTok,
			estBytes:          maxBytes,
			limitBytes:        harness.ACPSafePromptBytes,
			largestAttachment: effectiveLargestName,
			largestTokens:     effectiveLargestTok,
			notices:           notices,
		}
	}

	calcFixedTok := func(inst, devUpd string) int {
		tok := 0
		if strings.TrimSpace(inst) != "" {
			tok += capsule.EstimateMessagesTokens([]provider.Message{{
				Role:  provider.RoleSystem,
				Parts: []provider.Part{{Kind: provider.PartText, Text: inst}},
			}})
		}
		if strings.TrimSpace(devUpd) != "" {
			tok += capsule.EstimateMessagesTokens([]provider.Message{{
				Role:  provider.RoleDeveloper,
				Parts: []provider.Part{{Kind: provider.PartText, Text: devUpd}},
			}})
		}
		return tok
	}

	fixedTok := 0
	var previewNextState *capsule.PromptState
	if resolvePrompt != nil {
		res := resolvePrompt(session.PromptResolveContext{
			TargetModelID:     target.ModelID,
			ContextWindow:     ctxWin,
			IsACP:             false,
			Switched:          switching,
			CompactionUpTo:    hdr.CompactionUpTo,
			CurrentContextLen: len(sanitized),
			ActiveMessages:    sanitized,
			IsRetry:           true,
			PriorPrompt:       hdr.PromptState,
		})
		fixedTok = calcFixedTok(res.Instructions, res.DeveloperUpdate)
		previewNextState = res.NextState
	}
	totalTok := fixedTok + turnTok
	if totalTok > limitTok {
		return oversizeCheckResult{
			needsConfirm:      true,
			reason:            "tokens",
			estTok:            totalTok,
			limitTok:          limitTok,
			largestAttachment: prepParts.largestAttachment,
			largestTokens:     prepParts.largestTokens,
			notices:           notices,
		}
	}

	// P1-1 & R1: Whenever full context (fixed + history + turn) will trigger auto-compaction,
	// simulate Compacted=true against the exact shared RoleUser split boundary for BOTH pure-text and attachment turns
	// (capturing reassembled opening-block growth AND evicted attachment re-inlining) BEFORE any summary or formal call.
	effHist := sanitized
	if previewNextState != nil && previewNextState.OpeningAbsorbedContextLen > 0 {
		effHist = filterAbsorbedUpdatesForPreview(sanitized, previewNextState.OpeningAbsorbedContextLen)
	}
	fullWithHistoryTok := totalTok + capsule.EstimateMessagesTokens(effHist)
	willCompact := (!autoCompactDisabled || switching) && len(sanitized) > 1 && fullWithHistoryTok > limitTok
	if willCompact {
		keepRecent := capsule.ResolveCompactKeepRecent(len(sanitized), 4)
		if splitAt, canSplit := capsule.ComputeCompactSplitIndex(sanitized, keepRecent); canSplit {
			projectedTail := sanitized[splitAt:]
			postParts := userParts
			postLargestName := prepParts.largestAttachment
			postLargestTok := prepParts.largestTokens
			if len(rawAttachments) > 0 || len(rawChips) > 0 {
				if projPrep, projErr := buildSendTurnPartsForHarness(
					turnCtx, s.local, text, rawAttachments, rawChips, maxImageSide, ffmpegPath, s.router,
					hdr.PromptState,
					harness.AttachmentReuseContext{
						ActiveMessages: projectedTail,
						HasReadTool:    false,
						IsACP:          false,
					},
				); projErr == nil && len(projPrep.parts) > 0 {
					postParts = projPrep.parts
					postLargestName = projPrep.largestAttachment
					postLargestTok = projPrep.largestTokens
				}
			}
			postFixedTok := fixedTok
			if resolvePrompt != nil {
				postRes := resolvePrompt(session.PromptResolveContext{
					TargetModelID:     target.ModelID,
					ContextWindow:     ctxWin,
					IsACP:             false,
					Switched:          switching,
					Compacted:         true,
					CompactionUpTo:    hdr.CompactionUpTo + 1,
					CurrentContextLen: len(projectedTail) + 1,
					ActiveMessages:    projectedTail,
					IsRetry:           true,
					PriorPrompt:       hdr.PromptState,
				})
				postFixedTok = calcFixedTok(postRes.Instructions, postRes.DeveloperUpdate)
			}
			postTurnTok := capsule.EstimateMessagesTokens([]provider.Message{{Role: provider.RoleUser, Parts: postParts}})
			postTotalTok := postFixedTok + postTurnTok
			if postTotalTok > limitTok {
				return oversizeCheckResult{
					needsConfirm:      true,
					reason:            "tokens",
					estTok:            postTotalTok,
					limitTok:          limitTok,
					largestAttachment: postLargestName,
					largestTokens:     postLargestTok,
					notices:           notices,
				}
			}
		}
	}

	return oversizeCheckResult{
		estTok:            totalTok,
		limitTok:          limitTok,
		largestAttachment: prepParts.largestAttachment,
		largestTokens:     prepParts.largestTokens,
		notices:           notices,
	}
}

// rebuildRetryUserParts re-evaluates trusted attachment parts in pendingParts against current visible history (R4/P2-1/P1-4/P2-2).
// Trusted PendingAttachmentRefs locate exact PartIndex entries (never treating literal user `<file ...>` prose as attachments);
// legacy HotCaches without refs only match strict app-generated tags verified against state.SeenAttachments.
// rebuildRetryUserParts 仅按可信 PendingAttachmentRef.PartIndex 重建附件（绝不把用户正文中的 `<file>` 示例误判为附件，部分文档原样保留并维持编号）。
func (s *Session) rebuildRetryUserParts(
	pendingParts []provider.Part,
	refs []session.PendingAttachmentRef,
	hasAttachments bool,
	state *capsule.PromptState,
	activeMsgs []provider.Message,
	hasTools bool,
	isACP bool,
) ([]provider.Part, []session.PendingAttachmentRef, error) {
	refByIdx := make(map[int]session.PendingAttachmentRef, len(refs))
	for _, r := range refs {
		if r.PartIndex < 0 || r.PartIndex >= len(pendingParts) {
			return nil, nil, fmt.Errorf("retry attachment reference index %d out of range", r.PartIndex)
		}
		refByIdx[r.PartIndex] = r
	}
	inTurnVisible := make(map[string]bool)
	rebuilt := make([]provider.Part, len(pendingParts))
	outRefs := make([]session.PendingAttachmentRef, 0, len(refs))

	for i, p := range pendingParts {
		ref, hasRef := refByIdx[i]
		if !hasRef {
			// P2-1: When trusted refs exist OR the turn had no attachments, NEVER inspect user prose for <file> tags.
			if len(refs) > 0 || !hasAttachments || p.Kind != provider.PartText {
				rebuilt[i] = p
				continue
			}
			// Legacy HotCache fallback: strictly match complete app-generated <file> tags corroborated by state.SeenAttachments.
			legacyRef, okLegacy := matchLegacyAttachmentTag(i, p.Text, state)
			if !okLegacy {
				rebuilt[i] = p
				continue
			}
			ref = legacyRef
		} else {
			if p.Kind != provider.PartText || !strings.HasPrefix(strings.TrimSpace(p.Text), "<file ") {
				return nil, nil, fmt.Errorf("retry attachment metadata conflict at part %d (%s)", i, ref.Name)
			}
		}

		// P2-2: Partial documents keep their original partial slice & notice verbatim without full-cache recovery or SeenAttachments registration.
		if ref.Partial {
			rebuilt[i] = p
			outRefs = append(outRefs, ref)
			continue
		}

		reuseCtx := harness.AttachmentReuseContext{
			ActiveMessages: activeMsgs,
			VisibleDigests: inTurnVisible,
			HasReadTool:    hasTools,
			IsACP:          isACP,
		}
		prep, err := harness.RebuildRetryAttachmentPart(s.local, harness.RetryAttachmentInput{
			ID:          ref.ID,
			Name:        ref.Name,
			SHA256:      ref.SHA256,
			CacheSHA256: ref.CacheSHA256,
			SourcePath:  ref.SourcePath,
			CachePath:   ref.CachePath,
			IsCached:    ref.IsCached,
			OrigBytes:   ref.OrigBytes,
			Lines:       ref.Lines,
			Brief:       ref.Brief,
		}, p.Text, state, reuseCtx)
		if err != nil {
			return nil, nil, err
		}
		if !prep.Reused && !prep.Unavailable && prep.SHA256 != "" {
			inTurnVisible[prep.SHA256] = true
		}
		rebuilt[i] = provider.Part{Kind: provider.PartText, Text: prep.WireText}
		if prep.FileID > 0 {
			nextRef := ref
			nextRef.PartIndex = i
			nextRef.ID = prep.FileID
			if prep.Name != "" {
				nextRef.Name = prep.Name
			}
			if prep.SHA256 != "" {
				nextRef.SHA256 = prep.SHA256
			}
			if prep.CacheSHA256 != "" {
				nextRef.CacheSHA256 = prep.CacheSHA256
			}
			if prep.LocalPath != "" {
				if nextRef.IsCached {
					nextRef.CachePath = prep.LocalPath
				} else if nextRef.SourcePath == "" {
					nextRef.SourcePath = prep.LocalPath
				}
			}
			outRefs = append(outRefs, nextRef)
		}
	}
	return rebuilt, outRefs, nil
}

// matchLegacyAttachmentTag strictly recognizes complete app-generated <file> tags from legacy HotCache snapshots
// ONLY when corroborated by an existing registered SeenAttachments entry (never adopting untrusted paths from user prose).
// matchLegacyAttachmentTag 严格校验旧版热缓存中的完整应用生成 <file> 标签且必须与已登记 SeenAttachments 一致，杜绝伪标签冒充附件。
func matchLegacyAttachmentTag(partIndex int, tagText string, state *capsule.PromptState) (session.PendingAttachmentRef, bool) {
	if state == nil || len(state.SeenAttachments) == 0 {
		return session.PendingAttachmentRef{}, false
	}
	tr := strings.TrimSpace(tagText)
	if !strings.HasPrefix(tr, "<file ") {
		return session.PendingAttachmentRef{}, false
	}
	isSelfClosing := strings.HasSuffix(tr, "/>")
	isFullTag := strings.HasSuffix(tr, "</file>")
	if !isSelfClosing && !isFullTag {
		return session.PendingAttachmentRef{}, false
	}
	end := strings.IndexByte(tr, '>')
	if end < 0 {
		return session.PendingAttachmentRef{}, false
	}
	// For self-closing tags, the entire string must be just the single opening/closing tag (no trailing prose).
	if isSelfClosing && end != len(tr)-1 {
		return session.PendingAttachmentRef{}, false
	}
	head := tr[:end+1]
	getAttr := func(attr string) string {
		needle := attr + `="`
		idx := strings.Index(head, needle)
		if idx < 0 {
			return ""
		}
		rest := head[idx+len(needle):]
		q := strings.IndexByte(rest, '"')
		if q < 0 {
			return ""
		}
		return rest[:q]
	}
	idVal := 0
	if _, err := fmt.Sscanf(getAttr("id"), "%d", &idVal); err != nil || idVal <= 0 {
		return session.PendingAttachmentRef{}, false
	}
	shaAttr := strings.ToLower(strings.TrimSpace(getAttr("sha256")))
	if len(shaAttr) < 16 {
		return session.PendingAttachmentRef{}, false
	}
	for fullSHA, seen := range state.SeenAttachments {
		if seen.ID == idVal && strings.HasPrefix(strings.ToLower(fullSHA), shaAttr) {
			ref := session.PendingAttachmentRef{
				PartIndex: partIndex,
				ID:        seen.ID,
				Name:      seen.Name,
				SHA256:    fullSHA,
				IsCached:  seen.IsCached,
				OrigBytes: seen.Bytes,
				Lines:     seen.Lines,
				Brief:     seen.Brief,
			}
			if seen.IsCached {
				ref.CachePath = seen.Path
			} else {
				ref.SourcePath = seen.Path
			}
			return ref, true
		}
	}
	return session.PendingAttachmentRef{}, false
}

// hasAnyReusedFilePart reports whether any text part in parts is a self-closing reused <file ... reused="true" /> tag.
// hasAnyReusedFilePart 检查用户内容块中是否包含自闭合附件复用标签，供 ACP 构造 session/new 降级补发副本。
func hasAnyReusedFilePart(parts []provider.Part) bool {
	for _, p := range parts {
		if p.Kind == provider.PartText && strings.Contains(p.Text, `reused="true"`) && strings.HasPrefix(strings.TrimSpace(p.Text), "<file ") {
			return true
		}
	}
	return false
}

// filterAbsorbedUpdatesForPreview mirrors session.filterAbsorbedPromptUpdates for accurate pre-send history token estimation.
// filterAbsorbedUpdatesForPreview 在桌面预检中镜像跳过早于吸收边界的应用更新块，使历史 Token 估算与执行阶段保持一致。
func filterAbsorbedUpdatesForPreview(msgs []provider.Message, absorbedLen int) []provider.Message {
	if absorbedLen <= 0 || len(msgs) == 0 {
		return msgs
	}
	out := make([]provider.Message, 0, len(msgs))
	for i, m := range msgs {
		if i < absorbedLen && m.Role == provider.RoleDeveloper {
			isAppUpd := false
			for _, p := range m.Parts {
				if p.Kind == provider.PartText {
					tr := strings.TrimSpace(p.Text)
					if strings.HasPrefix(tr, "<prompt_update>") && strings.HasSuffix(tr, "</prompt_update>") {
						isAppUpd = true
						break
					}
				}
			}
			if isAppUpd {
				continue
			}
		}
		out = append(out, m)
	}
	return out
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
