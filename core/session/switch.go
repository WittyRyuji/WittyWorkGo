/*
    WITTYCODE APPLICATION

	Lazy same-session A -> B model switching with normal-quality target compaction

    File    : core/session/switch.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:30
	Note	: Switching triggers lazily on Send: fits B -> send directly; exceeds B -> compact using B at normal quality (never EffortOff, never call A).
*/

package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region Constants & Structs -----------------------------------------------

const (
	// defaultContextWindow is used conservatively when neither caller nor builtin spec supplies a window.
	// defaultContextWindow 在外部与内置规格表均未提供窗口上限时使用的保守默认上下文窗口。
	defaultContextWindow = 128_000

	// usableWindowNumerator reserves 15% headroom for system prompt and reply output (85% trigger threshold).
	// usableWindowNumerator 为系统提示与模型输出预留 15% 上下文余量（85% 触发压缩分子）。
	usableWindowNumerator = 85

	// usableWindowDenominator is the percentage denominator paired with usableWindowNumerator.
	// usableWindowDenominator 是与 usableWindowNumerator 配套的百分比分母（100）。
	usableWindowDenominator = 100

	// compactCallTimeout bounds one LLM compaction summarization call so oversized history never hangs Sending forever.
	// compactCallTimeout 限制单次上下文压缩摘要调用的最长等待时长，防止超大历史导致发送前无限卡死。
	compactCallTimeout = 75 * time.Second

	// maxCompactInputChars bounds serialized text fed into the summarizer so the compaction call itself fits inside target B's window.
	// maxCompactInputChars 限制喂给摘要模型的历史字符上限，避免压缩请求自身超窗触发空摘要或 413 拒绝。
	maxCompactInputChars = 140_000
)

// SwitchTarget identifies the destination model, optional persisted session display mode (e.g. "Fusion"), origin, reasoning effort, and capabilities for a session.
// SwitchTarget 描述目标执行模型 ID、可选持久化会话模式（如 "Fusion"）、签名归属 Origin、推理档位、上下文窗口上限与多模态能力。
type SwitchTarget struct {
	ModelID        string
	SessionModelID string
	Origin         string
	Effort         provider.Effort
	ContextWindow  int
	Caps           provider.Capabilities
	CapsResolved   bool
	selectionSeq   *uint64 // snapshot for an explicit request, never persisted
}

// CapsuleMaskedPayload carries strongly-typed tool-output folding/masking metrics on KindCapsuleMasked frames.
// CapsuleMaskedPayload 为 KindCapsuleMasked 事件提供强类型的折叠与掩码统计载荷，避免 map[string]any 透传。
type CapsuleMaskedPayload struct {
	MaskedCount int `json:"maskedCount"`
	SavedTokens int `json:"savedTokens"`
}

// CompactOptions configures an explicit user-triggered /compact operation on an idle session.
// CompactOptions 配置用户主动触发 /compact 压缩时的目标模型、档位与可选摘要器。
type CompactOptions struct {
	ModelID    string
	Effort     provider.Effort
	Summarizer capsule.Summarizer
}

// CompactNow folds completed tool dumps, summarizes older context into [compacted_context],
// and clears stale remote ACP session bindings so the next turn resumes cleanly from the compact snapshot.
// CompactNow 主动折叠已完成工具轨迹、调用目标模型正常档位将较早对话压缩为摘要，并清理旧远端 ACP 会话绑定以便下轮轻装续聊。
func (s *Session) CompactNow(ctx context.Context, opts CompactOptions, emitter core.DataEmitter) (capsule.CompactResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return capsule.CompactResult{}, err
	}

	compactCtx, compactCancel := context.WithCancel(ctx)
	compactDone := make(chan struct{})
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		compactCancel()
		return capsule.CompactResult{}, ErrSessionClosed
	}
	if s.state != StateIdle {
		s.mu.Unlock()
		compactCancel()
		return capsule.CompactResult{}, ErrSessionBusy
	}
	target := s.activeModel
	if s.pendingModel != nil && strings.TrimSpace(s.pendingModel.ModelID) != "" {
		target = *s.pendingModel
	}
	s.state = StateCompacting
	s.cancelTurn = compactCancel
	s.turnDone = compactDone
	s.steerCancelFn = nil
	s.mu.Unlock()

	bridge := NewStreamBridge(s.sid, s.seq, emitter)
	defer func() {
		compactCancel()
		s.mu.Lock()
		if s.state != StateClosed {
			s.state = StateIdle
		}
		s.cancelTurn = nil
		s.turnDone = nil
		s.mu.Unlock()
		close(compactDone)
		_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateIdle})
	}()

	if strings.TrimSpace(opts.ModelID) != "" {
		target.ModelID = strings.TrimSpace(opts.ModelID)
	}
	if opts.Effort != "" {
		target.Effort = provider.NormalizeEffort(string(opts.Effort))
	}
	if strings.TrimSpace(target.ModelID) == "" || strings.EqualFold(strings.TrimSpace(target.ModelID), "Fusion") {
		return capsule.CompactResult{}, fmt.Errorf("%w: concrete modelId required for /compact", ErrInvalidConfig)
	}
	target = enrichSwitchTarget(target)
	compactEffort := resolveNormalCompactEffort(target)

	rawBefore, err := s.cap.Messages()
	if err != nil {
		return capsule.CompactResult{}, err
	}
	tokensBefore := capsule.EstimateMessagesTokens(rawBefore)

	_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateCompacting})
	_ = bridge.EmitEvent(core.KindCapsuleCompactStart, CompactPayload{
		ModelID:      target.ModelID,
		Effort:       compactEffort,
		TokensBefore: tokensBefore,
	})

	// Step 1: Fold completed ACP tool loops & >4K-token tool outputs immediately (zero LLM cost).
	foldedAny := false
	if foldRes, fErr := s.cap.FoldCompletedToolOutputs(); fErr == nil && foldRes.MaskedCount > 0 {
		foldedAny = true
		_ = bridge.EmitEvent(core.KindCapsuleMasked, CapsuleMaskedPayload{
			MaskedCount: foldRes.MaskedCount,
			SavedTokens: foldRes.SavedTokens,
		})
	}
	if maskRes, mErr := s.cap.MaskOldToolResults(capsule.MaskConfig{
		KeepRecentMessages: 2,
		MinMaskTokens:      256,
	}); mErr == nil && maskRes.MaskedCount > 0 {
		foldedAny = true
		_ = bridge.EmitEvent(core.KindCapsuleMasked, CapsuleMaskedPayload{
			MaskedCount: maskRes.MaskedCount,
			SavedTokens: maskRes.SavedTokens,
		})
	}

	afterFoldMsgs, err := s.cap.Messages()
	if err != nil {
		return capsule.CompactResult{}, err
	}

	var compRes capsule.CompactResult
	if len(afterFoldMsgs) > 2 {
		sum := opts.Summarizer
		if sum == nil {
			if s.mgr == nil || s.mgr.cfg.Switcher == nil {
				return capsule.CompactResult{}, fmt.Errorf("%w: switcher required for /compact", ErrInvalidConfig)
			}
			sum = newTargetModelSummarizer(s.mgr.cfg.Switcher, target, compactEffort)
		}
		usableBudget := (target.ContextWindow * usableWindowNumerator) / usableWindowDenominator
		compRes, err = s.cap.Compact(compactCtx, capsule.CompactRequest{
			ModelID:            target.ModelID,
			Effort:             compactEffort,
			KeepRecentMessages: 2,
			TargetTokens:       max(usableBudget/2, 8192),
		}, sum)
		if err != nil {
			return capsule.CompactResult{}, fmt.Errorf("compact for %s: %w", target.ModelID, err)
		}
	}

	finalMsgs, err := s.cap.Messages()
	if err != nil {
		return capsule.CompactResult{}, err
	}
	tokensAfter := capsule.EstimateMessagesTokens(finalMsgs)
	res := capsule.CompactResult{
		Compacted:    compRes.Compacted || foldedAny,
		TokensBefore: tokensBefore,
		TokensAfter:  tokensAfter,
	}

	// Only clear stateful remote ACP bindings when compaction actually rewrote active context.
	if res.Compacted && s.mgr != nil && s.mgr.cfg.Switcher != nil {
		s.mgr.cfg.Switcher.ClearRemoteSession(string(s.sid))
	}
	_ = bridge.EmitEvent(core.KindCapsuleCompactDone, CompactPayload{
		ModelID:      target.ModelID,
		Effort:       compactEffort,
		TokensBefore: res.TokensBefore,
		TokensAfter:  res.TokensAfter,
	})
	return res, nil
}

// SwitchOutcome reports the resolved target model, sanitized active history, resolved prompt state, and whether switching/compaction ran.
// SwitchOutcome 汇报发送前解析出的目标模型、清洗后的活跃历史、最终提示词、执行期用户内容块与新增附件增量以及是否实际执行了切换或压缩。
type SwitchOutcome struct {
	Target                    SwitchTarget
	Switched                  bool
	FromModel                 string
	Compacted                 bool
	SanitizedMessages         []provider.Message
	ResolvedInstructions      string
	ResolvedFreshInstructions string
	ResolvedDeveloperUpdate   string
	ResolvedUserParts         []provider.Part
	ResolvedFreshUserParts    []provider.Part
	ResolvedAddedAttachments  map[string]capsule.SeenAttachment
	ResolvedAttachmentRefs    []PendingAttachmentRef
	ResolvedPromptState       *capsule.PromptState
}

//endregion -----------------------------------------------------------------
// region Lazy Switch Execution ---------------------------------------------

// SelectModel queues a concrete model or updates the next effort without changing the model.
// SelectModel 登记待选模型，单改档位时保留模型、窗口和展示模式。
func (s *Session) SelectModel(target SwitchTarget) {
	target.ModelID = strings.TrimSpace(target.ModelID)
	target.SessionModelID = strings.TrimSpace(target.SessionModelID)
	target.Origin = strings.TrimSpace(target.Origin)
	if target.ModelID == "" && target.Effort == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingModelSeq++
	s.retryPermit = retryPermit{}
	s.effortOnlySelection = target.ModelID == ""
	switch {
	case s.effortOnlySelection && s.pendingModel != nil:
		// In-flight preparation may still hold the previous snapshot outside the lock.
		// 执行中的请求可能在锁外使用旧快照，更新档位时发布副本。
		next := *s.pendingModel
		next.Effort = target.Effort
		s.pendingModel = &next
	case s.effortOnlySelection:
		s.activeModel.Effort = target.Effort
	case strings.EqualFold(target.ModelID, "Fusion"):
		s.pendingModel = nil
	default:
		s.pendingModel = &target
	}
}

// BindRequestTarget records which dropdown selection an explicit request can supersede.
// BindRequestTarget 记录显式请求可以覆盖的下拉选择版本，排队后产生的新选择不受影响。
func (s *Session) BindRequestTarget(target SwitchTarget) SwitchTarget {
	s.mu.Lock()
	seq := s.pendingModelSeq
	s.mu.Unlock()
	target.selectionSeq = &seq
	return target
}

// SelectAndPersistModel orders a dropdown choice against validated request commits.
// SelectAndPersistModel 让下拉选择和已校验的请求按顺序更新展示模型。
func (s *Session) SelectAndPersistModel(ctx context.Context, target SwitchTarget) error {
	s.modelMu.Lock()
	defer s.modelMu.Unlock()
	if target.ModelID == "" || strings.EqualFold(target.ModelID, "Fusion") {
		target.ContextWindow = 0
	}
	if err := s.SetHeaderModelWithWindow(ctx, target.ModelID, target.Effort, target.ContextWindow); err != nil {
		return err
	}
	s.SelectModel(target)
	return nil
}

// publishCatalogHeader prevents a stale header snapshot from overwriting a concurrent dropdown selection.
// publishCatalogHeader 防止旧会话头快照在并发选型之后覆盖目录。
func (s *Session) publishCatalogHeader() (capsule.SessionHeader, error) {
	s.modelMu.Lock()
	defer s.modelMu.Unlock()
	hdr, err := s.cap.Header()
	if err != nil {
		return hdr, err
	}
	return hdr, s.mgr.catalog.upsert(catalogEntryFromHeader(hdr))
}

// commitRequestTarget never lets a running request overwrite a later display choice.
// commitRequestTarget 仅在用户没有更新选择时提交本轮展示值，执行模型始终用具体型号。
func (s *Session) commitRequestTarget(target SwitchTarget, seq uint64) error {
	s.modelMu.Lock()
	defer s.modelMu.Unlock()
	s.mu.Lock()
	current := s.pendingModelSeq == seq
	s.mu.Unlock()
	changed := false
	if current {
		model := strings.TrimSpace(target.SessionModelID)
		if model == "" {
			model = target.ModelID
		}
		if err := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
			changed = h.ModelID != model || h.Effort != target.Effort
			h.ModelID = model
			h.Effort = target.Effort
			h.ContextWindow = target.ContextWindow
			if strings.EqualFold(model, "Fusion") {
				h.ContextWindow = 0
			}
		}); err != nil {
			return err
		}
	}
	hdr, err := s.cap.Header()
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.pendingModelSeq == seq {
		s.pendingModel = nil
	} else if s.effortOnlySelection && s.pendingModel == nil {
		// Keep the concrete selection as the next target while recording what really ran.
		// 旧请求仍是本轮执行模型，单改档位时已选定的模型用于下一轮。
		selected := s.activeModel
		if selected.ModelID != "" && strings.EqualFold(selected.ModelID, hdr.ModelID) && !strings.EqualFold(hdr.ModelID, "Fusion") {
			s.pendingModel = &selected
		} else {
			target.Effort = selected.Effort
		}
	}
	s.activeModel = target
	s.mu.Unlock()
	// Publish the committed selection before contacting the provider, even if it later fails.
	// 选型一经提交即发布，后续上游报错不应令目录滞后。
	if changed {
		return s.mgr.catalog.upsert(catalogEntryFromHeader(hdr))
	}
	return nil
}

// EffectiveTargetRaw returns the un-defaulted candidate SwitchTarget (pending model if queued, else active model,
// carrying persisted SessionHeader.ContextWindow only for the same model and NEVER filling the 128k fallback).
// EffectiveTargetRaw 返回不含 128k 兜底的原始候选目标，使服务层能区分旧会话缺省窗口并先查真实模型配置。
func (s *Session) EffectiveTargetRaw() SwitchTarget {
	s.mu.Lock()
	target := s.activeModel
	if s.pendingModel != nil && strings.TrimSpace(s.pendingModel.ModelID) != "" {
		target = *s.pendingModel
	}
	s.mu.Unlock()
	if target.ContextWindow <= 0 && s.cap != nil {
		if hdr, err := s.cap.Header(); err == nil && hdr.ContextWindow > 0 {
			if strings.TrimSpace(target.ModelID) == "" || strings.EqualFold(strings.TrimSpace(hdr.ModelID), strings.TrimSpace(target.ModelID)) {
				target.ContextWindow = hdr.ContextWindow
			}
		}
	}
	return target
}

// EffectiveTarget returns the resolved SwitchTarget (pending model if queued, else active model, enriched with context window)
// matching the exact precedence used by prepareModelBeforeSend so pre-send oversize checks stay 1:1 aligned.
// EffectiveTarget 返回与发送前准备完全一致的目标模型与窗口信息（待切模型优先于活动模型），供桌面预检统一使用。
func (s *Session) EffectiveTarget() SwitchTarget {
	target := s.EffectiveTargetRaw()
	if strings.TrimSpace(target.ModelID) != "" {
		target = enrichSwitchTarget(target)
	}
	return target
}

// WillSwitchModel reports whether dispatching with explicitModelID (or an already queued pending model) will trigger an A->B switch in prepareModelBeforeSend.
// WillSwitchModel 判断按 explicitModelID（或已排队的 pendingModel）发送时是否会触发 A->B 切模型，确保桌面预检与执行阶段判定完全一致。
func (s *Session) WillSwitchModel(explicitModelID string) bool {
	s.mu.Lock()
	activeID := strings.TrimSpace(s.activeModel.ModelID)
	pendingID := ""
	if s.pendingModel != nil {
		pendingID = strings.TrimSpace(s.pendingModel.ModelID)
	}
	s.mu.Unlock()
	if activeID == "" || strings.EqualFold(activeID, "Fusion") {
		return false
	}
	targetID := strings.TrimSpace(explicitModelID)
	if targetID == "" {
		targetID = pendingID
	}
	if targetID == "" {
		return false
	}
	return !strings.EqualFold(targetID, activeID)
}

// SetHeaderModel persists the user-selected session mode/model (such as "Fusion" or a concrete model ID) and effort to session.json and session/index.db without triggering compaction.
// SetHeaderModel 立即将会话选型（如 "Fusion" 或具体模型 ID）与思考档位落盘至 session.json 与 session/index.db，确保重启后不回弹且不触发上下文压缩。
func (s *Session) SetHeaderModel(ctx context.Context, modelID string, effort provider.Effort) error {
	return s.SetHeaderModelWithWindow(ctx, modelID, effort, 0)
}

// SetHeaderModelWithWindow persists model selection, effort, and effective context window atomically to session.json and session/index.db.
// Changing to a different model clears any stale prior window unless a positive contextWindow is provided; changing effort alone preserves the current model's window.
// SetHeaderModelWithWindow 原子持久化会话模型、思考档位与有效上下文窗口；换模型时绝不继承旧模型窗口，仅改 Effort 时保留当前模型窗口。
func (s *Session) SetHeaderModelWithWindow(
	ctx context.Context,
	modelID string,
	effort provider.Effort,
	contextWindow int,
) error {
	cleanModel := strings.TrimSpace(modelID)
	if cleanModel == "" && effort == "" && contextWindow <= 0 {
		return nil
	}
	if err := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		if cleanModel != "" {
			modelChanged := !strings.EqualFold(strings.TrimSpace(h.ModelID), cleanModel)
			h.ModelID = cleanModel
			if strings.EqualFold(cleanModel, "Fusion") {
				h.ContextWindow = 0
			} else if contextWindow > 0 {
				h.ContextWindow = contextWindow
			} else if modelChanged {
				h.ContextWindow = 0
			}
		} else if contextWindow > 0 {
			h.ContextWindow = contextWindow
		}
		if effort != "" {
			h.Effort = effort
		}
	}); err != nil {
		return err
	}
	if updatedHdr, err := s.cap.Header(); err == nil {
		_ = s.mgr.catalog.upsert(catalogEntryFromHeader(updatedHdr))
		s.mgr.sync.OnCatalogChanged(ctx, s.sid)
	}
	return nil
}

// SetPermissionMode persists the session's execution permission mode ("ask" | "auto" | "full") to session.json and session/index.db.
// SetPermissionMode 将单会话执行权限档位（ask / auto / full）持久化到 session.json 与 session/index.db。
func (s *Session) SetPermissionMode(ctx context.Context, perm string) error {
	clean := strings.TrimSpace(perm)
	if clean == "" {
		return nil
	}
	if err := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		h.PermissionMode = clean
	}); err != nil {
		return err
	}
	if updatedHdr, err := s.cap.Header(); err == nil {
		_ = s.mgr.catalog.upsert(catalogEntryFromHeader(updatedHdr))
		s.mgr.sync.OnCatalogChanged(ctx, s.sid)
	}
	return nil
}

// TouchOpened updates lastOpenedAt in session.json without perturbing updatedAt sort order.
// TouchOpened 记录会话最近一次打开时间到 session.json，同时保持 updatedAt 排序不变。
func (s *Session) TouchOpened() error {
	return s.cap.TouchOpened()
}

// estimateToolsTokens conservatively estimates token usage for declared tool schemas included in a request.
// estimateToolsTokens 保守估算请求中常驻工具声明列表的 Token 占用，供压缩水位判断计入固定部分。
func estimateToolsTokens(tools []provider.ToolDecl) int {
	if len(tools) == 0 {
		return 0
	}
	total := 0
	for _, t := range tools {
		total += capsule.EstimateTokens(t.Name) + capsule.EstimateTokens(t.Description) + capsule.EstimateTokens(string(t.Parameters)) + 16
	}
	return total
}

// agentAttachmentRefs passes only trusted slot metadata to the stateful backend.
// agentAttachmentRefs 只向有状态后端传递可信的附件位置与身份。
func agentAttachmentRefs(refs []PendingAttachmentRef) []provider.AgentAttachmentPartRef {
	out := make([]provider.AgentAttachmentPartRef, 0, len(refs))
	for _, r := range refs {
		out = append(out, provider.AgentAttachmentPartRef{
			PartIndex: r.PartIndex,
			ID:        r.ID,
			Name:      r.Name,
			SHA256:    r.SHA256,
			Partial:   r.Partial,
		})
	}
	return out
}

// EstimateAgentTurn measures the largest reachable payload for both synchronous preflight and queued execution.
// EstimateAgentTurn 统一计算同步预检与出队执行时可达的最大本轮载荷。
func EstimateAgentTurn(
	sw *provider.Switcher,
	sid string,
	target SwitchTarget,
	workDir string,
	history []provider.Message,
	prompt PromptResolution,
) (int, int, error) {
	messages := make([]provider.Message, 0, len(history)+2)
	messages = append(messages, history...)
	if strings.TrimSpace(prompt.DeveloperUpdate) != "" {
		messages = append(messages, provider.Message{
			Role:  provider.RoleDeveloper,
			Parts: []provider.Part{{Kind: provider.PartText, Text: prompt.DeveloperUpdate}},
		})
	}
	user := provider.Message{Role: provider.RoleUser, Parts: prompt.UserParts}
	messages = append(messages, user)
	if sw != nil {
		req := provider.Request{
			SessionID:    sid,
			ModelID:      target.ModelID,
			Effort:       target.Effort,
			WorkingDir:   workDir,
			Instructions: prompt.Instructions,
			Messages:     messages,
		}
		opts := provider.AgentTurnOptions{
			FreshInstructions:    prompt.FreshInstructions,
			FreshUserParts:       prompt.FreshUserParts,
			AbsorbedHistoryCount: len(history),
			AttachmentRefs:       agentAttachmentRefs(prompt.AttachmentRefs),
		}
		if est, ok := sw.EstimateAgentPayload(req, opts); ok {
			return measureAgentBranches(est)
		}
	}
	bytes := len(prompt.DeveloperUpdate)
	for _, p := range user.Parts {
		if p.Kind == provider.PartText {
			bytes += len(p.Text)
		}
	}
	return capsule.EstimateMessageTokens(user), bytes, nil
}

// measureAgentBranches excludes failed candidates without hiding a failure of every reachable branch.
// measureAgentBranches 仅计量可投递分支；所有可达分支均失败时保留具体原因。
func measureAgentBranches(est provider.AgentPayloadEstimate) (int, int, error) {
	tokens := 0
	newBytes := 0
	if est.FreshError == nil {
		tokens = capsule.EstimateMessageTokens(provider.Message{
			Role:  provider.RoleUser,
			Parts: est.FreshTurnParts,
		})
		newBytes = est.FreshNewBytes
	}
	if est.CanResume && est.ResumeError == nil {
		resumeTokens := capsule.EstimateMessageTokens(provider.Message{
			Role:  provider.RoleUser,
			Parts: est.ResumeTurnParts,
		})
		return max(tokens, resumeTokens), max(newBytes, est.ResumeNewBytes), nil
	}
	if est.FreshError != nil {
		return 0, 0, errors.Join(est.FreshError, est.ResumeError)
	}
	return tokens, newBytes, nil
}

// RetryPreview describes the actual pending input before admission, without committing a turn.
// RetryPreview 表示占槽前按实际待重试内容计算的预算，不提交回合状态。
type RetryPreview struct {
	Notices           []string
	binding           [32]byte
	Version           string
	Reason            string
	Tokens            int
	LimitTokens       int
	Bytes             int
	LimitBytes        int
	LargestAttachment string
	LargestTokens     int
}

// record stores the confirmation details only for the candidate that crossed a limit.
// record 仅保存触发确认的候选载荷及其最大附件。
func (p *RetryPreview) record(
	reason string,
	tokens, limitTokens, newBytes, limitBytes int,
	refs []PendingAttachmentRef,
	parts []provider.Part,
) {
	if p == nil {
		return
	}
	p.Reason = reason
	p.Tokens = tokens
	p.LimitTokens = limitTokens
	p.Bytes = newBytes
	p.LimitBytes = limitBytes
	for _, ref := range refs {
		if ref.PartIndex < 0 || ref.PartIndex >= len(parts) {
			continue
		}
		if size := capsule.EstimateTokens(parts[ref.PartIndex].Text); size > p.LargestTokens {
			p.LargestAttachment = ref.Name
			p.LargestTokens = size
		}
	}
}

// prepareModelBeforeSend resolves pending model switches lazily on Send:
// reads neutral current_context.jsonl, sanitizes for B, resolves session prompt instructions/updates/attachments against live history,
// sends directly if it fits B (or SkipCompaction is set), or compacts using B at normal quality and reassembles prompt.
// prepareModelBeforeSend 在发送前懒执行 A->B 切换：读中性快照并清洗、基于最新可见历史解析开场块/更新块/附件；装得下或强制跳过压缩则直发，否则用 B 正常压缩并重组。
func (s *Session) prepareModelBeforeSend(
	ctx context.Context,
	req SendRequest,
	bridge *StreamBridge,
	header capsule.SessionHeader,
	incomingUserParts []provider.Part,
	isRetry bool,
	stripAttachments bool,
	preview *RetryPreview,
) (SwitchOutcome, error) {
	reqTarget := req.Target
	lookupModelCaps := req.LookupModelCaps
	resolvePrompt := req.ResolvePrompt
	instructions := req.Instructions
	developerUpdate := req.DeveloperUpdate
	tools := req.Tools
	priorPrompt := header.PromptState
	compactionUpTo := header.CompactionUpTo
	workingDir := req.WorkingDir
	autoCompactDisabled := req.AutoCompactDisabled
	skipCompaction := req.SkipCompaction
	rejectOversizeUnconfirmed := req.RejectOversizeUnconfirmed
	autoCompactPercent := req.AutoCompactPercent
	hasAttachments := req.HasAttachments
	pendingAttachments := req.AddedAttachments
	pendingAttachmentRefs := req.AttachmentRefs
	customSum := req.Summarizer
	s.mu.Lock()
	active := s.activeModel
	sharedPending := s.pendingModel
	capturedPendingSeq := s.pendingModelSeq
	s.mu.Unlock()

	target := active
	switching := false
	hasCandidateSwitch := false
	fromModel := active.ModelID
	if reqTarget != nil && strings.TrimSpace(reqTarget.ModelID) != "" {
		target = *reqTarget
		if target.selectionSeq != nil {
			capturedPendingSeq = *target.selectionSeq
			target.selectionSeq = nil
		}
		target.ModelID = strings.TrimSpace(target.ModelID)
		target.SessionModelID = strings.TrimSpace(target.SessionModelID)
		target.Origin = strings.TrimSpace(target.Origin)
		hasCandidateSwitch = true
		if fromModel != "" && !strings.EqualFold(fromModel, "Fusion") && !strings.EqualFold(target.ModelID, fromModel) {
			switching = true
		}
	} else if sharedPending != nil && strings.TrimSpace(sharedPending.ModelID) != "" {
		target = *sharedPending
		hasCandidateSwitch = true
		if fromModel != "" && !strings.EqualFold(fromModel, "Fusion") && !strings.EqualFold(target.ModelID, fromModel) {
			switching = true
		}
	}

	if target.ModelID == "" || strings.EqualFold(target.ModelID, "Fusion") {
		return SwitchOutcome{}, nil
	}
	if target.ContextWindow <= 0 {
		if curHdr, hErr := s.cap.Header(); hErr == nil && curHdr.ContextWindow > 0 && strings.EqualFold(strings.TrimSpace(curHdr.ModelID), strings.TrimSpace(target.ModelID)) {
			target.ContextWindow = curHdr.ContextWindow
		}
	}
	if lookupModelCaps != nil && (target.ContextWindow <= 0 || !target.CapsResolved) {
		if caps, ok := lookupModelCaps(target.ModelID); ok {
			if !target.CapsResolved {
				target.Caps = caps
				target.CapsResolved = true
			}
			if target.ContextWindow <= 0 && caps.ContextWindow > 0 {
				target.ContextWindow = caps.ContextWindow
			}
		}
	}
	target = enrichSwitchTarget(target)

	isACP := false
	if s.mgr != nil && s.mgr.cfg.Switcher != nil {
		prefix, _ := s.mgr.cfg.Switcher.BackendOf(target.ModelID)
		_, isACP = s.mgr.cfg.Switcher.AgentBackend(prefix)
	}

	rawMsgs, err := s.cap.Messages()
	if err != nil {
		return SwitchOutcome{}, err
	}
	sanitized := provider.SanitizeHistory(rawMsgs, target.Origin, target.Caps)

	var nextPromptState *capsule.PromptState
	var resolvedFreshInstructions string
	var resolvedUserParts []provider.Part
	var resolvedFreshUserParts []provider.Part
	var resolvedAddedAttachments map[string]capsule.SeenAttachment
	var resolvedAttachmentRefs []PendingAttachmentRef
	if resolvePrompt != nil {
		resolved := resolvePrompt(PromptResolveContext{
			TargetModelID:         target.ModelID,
			ContextWindow:         target.ContextWindow,
			IsACP:                 isACP,
			Switched:              switching,
			Compacted:             false,
			CompactionUpTo:        compactionUpTo,
			CurrentContextLen:     len(sanitized),
			ActiveMessages:        sanitized,
			HasTools:              len(tools) > 0,
			IsRetry:               isRetry,
			HasAttachments:        hasAttachments,
			StripAttachments:      stripAttachments,
			PendingUserParts:      cloneParts(incomingUserParts),
			PendingAttachments:    cloneSeenAttachments(pendingAttachments),
			PendingAttachmentRefs: append([]PendingAttachmentRef(nil), pendingAttachmentRefs...),
			PriorPrompt:           capsule.ClonePromptState(priorPrompt),
		})
		if resolved.Err != nil {
			return SwitchOutcome{}, resolved.Err
		}
		if preview != nil {
			preview.Notices = resolved.Notices
		}
		instructions = resolved.Instructions
		resolvedFreshInstructions = resolved.FreshInstructions
		developerUpdate = resolved.DeveloperUpdate
		nextPromptState = resolved.NextState
		if len(resolved.UserParts) > 0 {
			resolvedUserParts = cloneParts(resolved.UserParts)
			incomingUserParts = resolvedUserParts
		}
		if len(resolved.FreshUserParts) > 0 {
			resolvedFreshUserParts = cloneParts(resolved.FreshUserParts)
		}
		resolvedAddedAttachments = cloneSeenAttachments(resolved.AddedAttachments)
		resolvedAttachmentRefs = append([]PendingAttachmentRef(nil), resolved.AttachmentRefs...)
	}
	if len(incomingUserParts) > 0 {
		if _, sizeErr := s.validateUserMessageSize(incomingUserParts); sizeErr != nil {
			return SwitchOutcome{}, sizeErr
		}
	}

	compactPct := usableWindowNumerator
	if autoCompactPercent >= 50 && autoCompactPercent <= 95 {
		compactPct = autoCompactPercent
	}
	usableBudget := (target.ContextWindow * compactPct) / usableWindowDenominator
	estimateFixedAndTurn := func(inst, devUpd string, parts []provider.Part) int {
		est := estimateToolsTokens(tools)
		if len(parts) > 0 {
			est += capsule.EstimateMessagesTokens([]provider.Message{{Role: provider.RoleUser, Parts: parts}})
		}
		if strings.TrimSpace(inst) != "" {
			est += capsule.EstimateMessagesTokens([]provider.Message{{
				Role:  provider.RoleSystem,
				Parts: []provider.Part{{Kind: provider.PartText, Text: inst}},
			}})
		}
		if strings.TrimSpace(devUpd) != "" {
			est += capsule.EstimateMessagesTokens([]provider.Message{{
				Role:  provider.RoleDeveloper,
				Parts: []provider.Part{{Kind: provider.PartText, Text: devUpd}},
			}})
		}
		return est
	}
	estimatePromptBudget := func(hist []provider.Message, inst, devUpd string, nextSt *capsule.PromptState) int {
		effHist := hist
		if !isACP && nextSt != nil && nextSt.OpeningAbsorbedContextLen > 0 {
			effHist = filterAbsorbedPromptUpdates(hist, nextSt.OpeningAbsorbedContextLen)
		}
		return capsule.EstimateMessagesTokens(effHist) + estimateFixedAndTurn(inst, devUpd, incomingUserParts)
	}
	estimated := estimatePromptBudget(sanitized, instructions, developerUpdate, nextPromptState)
	compacted := false

	currentAgentPrompt := func() PromptResolution {
		return PromptResolution{
			Instructions:      instructions,
			FreshInstructions: resolvedFreshInstructions,
			DeveloperUpdate:   developerUpdate,
			UserParts:         incomingUserParts,
			FreshUserParts:    resolvedFreshUserParts,
			AttachmentRefs:    resolvedAttachmentRefs,
		}
	}
	if isRetry && (preview != nil || skipCompaction) {
		binding, bErr := retryBinding(req, target, stripAttachments, sanitized, currentAgentPrompt())
		if bErr != nil {
			return SwitchOutcome{}, bErr
		}
		if preview != nil {
			preview.binding = binding
		} else if binding != req.retry.binding {
			return SwitchOutcome{}, ErrRetryConfirmation
		}
	}
	checkAgentBudget := func(sid string, hist []provider.Message, prompt PromptResolution) error {
		turnTok, newBytes, err := EstimateAgentTurn(
			s.mgr.cfg.Switcher, sid, target, workingDir, hist, prompt,
		)
		if err != nil {
			return err
		}
		const acpSafeBytes = 160 * 1024
		if turnTok <= usableBudget && newBytes <= acpSafeBytes {
			return nil
		}
		reason := "bytes"
		if turnTok > usableBudget {
			reason = "tokens"
		}
		preview.record(reason, turnTok, usableBudget, newBytes, acpSafeBytes, prompt.AttachmentRefs, prompt.UserParts)
		preview.record(reason, turnTok, usableBudget, newBytes, acpSafeBytes, prompt.AttachmentRefs, prompt.FreshUserParts)
		return fmt.Errorf("%w: %d tokens (limit %d), %d UTF-8 bytes (limit %d)",
			ErrTurnOversize, turnTok, usableBudget, newBytes, acpSafeBytes)
	}
	if rejectOversizeUnconfirmed && !skipCompaction && usableBudget > 0 {
		if isACP {
			if err := checkAgentBudget(string(s.sid), sanitized, currentAgentPrompt()); err != nil {
				return SwitchOutcome{}, err
			}
		} else {
			fixedTurnTok := estimateFixedAndTurn(instructions, developerUpdate, incomingUserParts)
			if fixedTurnTok > usableBudget {
				preview.record("tokens", fixedTurnTok, usableBudget, 0, 0, resolvedAttachmentRefs, incomingUserParts)
				return SwitchOutcome{}, fmt.Errorf("%w: %d tokens > %d", ErrTurnOversize, fixedTurnTok, usableBudget)
			}
		}
	}

	// Native ACP remote-session resume bypass: when staying on an ACP backend that already holds the exact
	// synced server-side session (same profile, cwd, and message count), skip redundant local compaction so
	// session/resume delivers only the new user prompt immediately instead of compacting megabytes of tool logs.
	canResumeRemote := !switching &&
		s.mgr != nil &&
		s.mgr.cfg.Switcher != nil &&
		s.mgr.cfg.Switcher.HasRemoteSession(string(s.sid), target.ModelID, workingDir, len(sanitized))

	// P1-1: Run pre-compaction oversize protection BEFORE any history-mutating operation (Fold/Mask/Compact/Switch),
	// using the exact shared RoleUser split boundary and propagating any preview resolution error honestly.
	checkPostCompactionBudget := func(hist []provider.Message) error {
		if !rejectOversizeUnconfirmed || skipCompaction || canResumeRemote || resolvePrompt == nil || usableBudget <= 0 {
			return nil
		}
		if !(!autoCompactDisabled || switching) || len(hist) <= 1 {
			return nil
		}
		keepRecent := capsule.ResolveCompactKeepRecent(len(hist), 4)
		splitAt, canSplit := capsule.ComputeCompactSplitIndex(hist, keepRecent)
		if !canSplit {
			return nil
		}
		projectedTail := hist[splitAt:]
		projRes := resolvePrompt(PromptResolveContext{
			TargetModelID:         target.ModelID,
			ContextWindow:         target.ContextWindow,
			IsACP:                 isACP,
			Switched:              switching,
			Compacted:             true,
			CompactionUpTo:        compactionUpTo + 1,
			CurrentContextLen:     len(projectedTail) + 1,
			ActiveMessages:        projectedTail,
			HasTools:              len(tools) > 0,
			IsRetry:               isRetry,
			HasAttachments:        hasAttachments,
			StripAttachments:      stripAttachments,
			PendingUserParts:      cloneParts(incomingUserParts),
			PendingAttachments:    cloneSeenAttachments(pendingAttachments),
			PendingAttachmentRefs: append([]PendingAttachmentRef(nil), pendingAttachmentRefs...),
			PriorPrompt:           capsule.ClonePromptState(priorPrompt),
		})
		if projRes.Err != nil {
			return projRes.Err
		}
		projParts := incomingUserParts
		if len(projRes.UserParts) > 0 {
			projParts = projRes.UserParts
		}
		if _, err := s.validateUserMessageSize(projParts); err != nil {
			return err
		}
		if isACP {
			// Compaction clears the remote binding, so only a new session can receive this tail.
			// 压缩后清除远端绑定，只估算用保留历史新建会话的路径。
			projRes.UserParts = projParts
			return checkAgentBudget("", projectedTail, projRes)
		}
		if postTok := estimateFixedAndTurn(projRes.Instructions, projRes.DeveloperUpdate, projParts); postTok > usableBudget {
			preview.record("tokens", postTok, usableBudget, 0, 0, projRes.AttachmentRefs, projParts)
			return fmt.Errorf("%w: post-compaction %d tokens > %d", ErrTurnOversize, postTok, usableBudget)
		}
		return nil
	}

	if !canResumeRemote && !skipCompaction && usableBudget > 0 && estimated > usableBudget && len(sanitized) > 1 {
		if err := checkPostCompactionBudget(sanitized); err != nil {
			return SwitchOutcome{}, err
		}
	}
	// Preflight ends before switching, masking, compacting or publishing any model state.
	// 预检在切换、遮蔽、压缩及发布模型状态之前结束。
	if preview != nil {
		return SwitchOutcome{Target: target}, nil
	}
	if switching {
		s.setState(StateSwitching)
		_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateSwitching})
	}
	if !canResumeRemote && !skipCompaction && usableBudget > 0 && estimated > usableBudget && len(sanitized) > 1 {
		// Step 1a: Fold completed ACP tool loops and >4K-token tool outputs in milliseconds (heals legacy bloated sessions with zero LLM calls).
		foldedAny := false
		if foldRes, fErr := s.cap.FoldCompletedToolOutputs(); fErr == nil && foldRes.MaskedCount > 0 {
			foldedAny = true
			_ = bridge.EmitEvent(core.KindCapsuleMasked, CapsuleMaskedPayload{
				MaskedCount: foldRes.MaskedCount,
				SavedTokens: foldRes.SavedTokens,
			})
		}
		// Step 1b: Mask remaining older bulky tool results if still over budget.
		if maskRes, mErr := s.cap.MaskOldToolResults(capsule.MaskConfig{
			KeepRecentMessages: 4,
			MinMaskTokens:      256,
		}); mErr == nil && maskRes.MaskedCount > 0 {
			foldedAny = true
			_ = bridge.EmitEvent(core.KindCapsuleMasked, CapsuleMaskedPayload{
				MaskedCount: maskRes.MaskedCount,
				SavedTokens: maskRes.SavedTokens,
			})
		}
		if foldedAny {
			if refreshed, rErr := s.cap.Messages(); rErr == nil {
				sanitized = provider.SanitizeHistory(refreshed, target.Origin, target.Caps)
				estimated = estimatePromptBudget(sanitized, instructions, developerUpdate, nextPromptState)
			}
		}
	}

	if !canResumeRemote && !skipCompaction && (!autoCompactDisabled || switching) && usableBudget > 0 && estimated > usableBudget && len(sanitized) > 1 {
		if err := checkPostCompactionBudget(sanitized); err != nil {
			return SwitchOutcome{}, err
		}
		keepRecent := capsule.ResolveCompactKeepRecent(len(sanitized), 4)

		s.setState(StateCompacting)
		_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateCompacting})

		compactEffort := resolveNormalCompactEffort(target)
		_ = bridge.EmitEvent(core.KindCapsuleCompactStart, CompactPayload{
			ModelID:      target.ModelID,
			Effort:       compactEffort,
			TokensBefore: estimated,
		})

		sum := customSum
		if sum == nil {
			sum = newTargetModelSummarizer(s.mgr.cfg.Switcher, target, compactEffort)
		}

		compRes, cErr := s.cap.Compact(ctx, capsule.CompactRequest{
			ModelID:            target.ModelID,
			Effort:             compactEffort,
			KeepRecentMessages: keepRecent,
			TargetTokens:       usableBudget / 2,
		}, sum)
		if cErr != nil {
			return SwitchOutcome{}, fmt.Errorf("compact for %s: %w", target.ModelID, cErr)
		}
		if compRes.Compacted {
			compacted = true
			if s.mgr != nil && s.mgr.cfg.Switcher != nil {
				s.mgr.cfg.Switcher.ClearRemoteSession(string(s.sid))
			}
			_ = bridge.EmitEvent(core.KindCapsuleCompactDone, CompactPayload{
				ModelID:      target.ModelID,
				Effort:       compactEffort,
				TokensBefore: compRes.TokensBefore,
				TokensAfter:  compRes.TokensAfter,
			})
			refreshed, rErr := s.cap.Messages()
			if rErr != nil {
				return SwitchOutcome{}, rErr
			}
			sanitized = provider.SanitizeHistory(refreshed, target.Origin, target.Caps)
			if resolvePrompt != nil {
				newUpTo := compactionUpTo
				if freshHdr, hErr := s.cap.Header(); hErr == nil {
					newUpTo = freshHdr.CompactionUpTo
				}
				resolvedAfter := resolvePrompt(PromptResolveContext{
					TargetModelID:         target.ModelID,
					ContextWindow:         target.ContextWindow,
					IsACP:                 isACP,
					Switched:              switching,
					Compacted:             true,
					CompactionUpTo:        newUpTo,
					CurrentContextLen:     len(sanitized),
					ActiveMessages:        sanitized,
					HasTools:              len(tools) > 0,
					IsRetry:               isRetry,
					HasAttachments:        hasAttachments,
					StripAttachments:      stripAttachments,
					PendingUserParts:      cloneParts(incomingUserParts),
					PendingAttachments:    cloneSeenAttachments(pendingAttachments),
					PendingAttachmentRefs: append([]PendingAttachmentRef(nil), pendingAttachmentRefs...),
					PriorPrompt:           capsule.ClonePromptState(priorPrompt),
				})
				if resolvedAfter.Err != nil {
					return SwitchOutcome{}, resolvedAfter.Err
				}
				instructions = resolvedAfter.Instructions
				resolvedFreshInstructions = resolvedAfter.FreshInstructions
				developerUpdate = resolvedAfter.DeveloperUpdate
				nextPromptState = resolvedAfter.NextState
				if len(resolvedAfter.UserParts) > 0 {
					resolvedUserParts = cloneParts(resolvedAfter.UserParts)
					incomingUserParts = resolvedUserParts
				}
				resolvedFreshUserParts = cloneParts(resolvedAfter.FreshUserParts)
				resolvedAddedAttachments = cloneSeenAttachments(resolvedAfter.AddedAttachments)
				resolvedAttachmentRefs = append([]PendingAttachmentRef(nil), resolvedAfter.AttachmentRefs...)
			}
		}
	}

	if len(incomingUserParts) > 0 {
		if _, sizeErr := s.validateUserMessageSize(incomingUserParts); sizeErr != nil {
			return SwitchOutcome{}, sizeErr
		}
	}
	if compacted && isACP && rejectOversizeUnconfirmed && !skipCompaction && usableBudget > 0 {
		if err := checkAgentBudget(string(s.sid), sanitized, currentAgentPrompt()); err != nil {
			return SwitchOutcome{}, err
		}
	}
	if rejectOversizeUnconfirmed && !skipCompaction && !isACP && usableBudget > 0 {
		if finalFixedTurnTok := estimateFixedAndTurn(instructions, developerUpdate, incomingUserParts); finalFixedTurnTok > usableBudget {
			return SwitchOutcome{}, fmt.Errorf("%w: final %d tokens > %d", ErrTurnOversize, finalFixedTurnTok, usableBudget)
		}
	}

	// Only a validated request can retire an older selection. Never consume a later dropdown change.
	// 仅在通过校验后消费早于本请求的模型选择，保留排队或执行期间的新选择。
	if hasCandidateSwitch {
		if switching {
			if _, _, err := s.cap.AppendSwitch(ctx, capsule.SwitchRecord{
				FromModel:           fromModel,
				ToModel:             target.ModelID,
				ToEffort:            target.Effort,
				Compacted:           compacted,
				PreserveHeaderModel: true,
			}); err != nil {
				return SwitchOutcome{}, err
			}
			_ = bridge.EmitEvent(core.KindSessionSwitched, SwitchPayload{
				FromModel: fromModel,
				ToModel:   target.ModelID,
				ToEffort:  target.Effort,
				Compacted: compacted,
			})
		}
		if err := s.commitRequestTarget(target, capturedPendingSeq); err != nil {
			return SwitchOutcome{}, err
		}
	}

	return SwitchOutcome{
		Target:                    target,
		Switched:                  switching,
		FromModel:                 fromModel,
		Compacted:                 compacted,
		SanitizedMessages:         sanitized,
		ResolvedInstructions:      instructions,
		ResolvedFreshInstructions: resolvedFreshInstructions,
		ResolvedDeveloperUpdate:   developerUpdate,
		ResolvedUserParts:         resolvedUserParts,
		ResolvedFreshUserParts:    resolvedFreshUserParts,
		ResolvedAddedAttachments:  resolvedAddedAttachments,
		ResolvedAttachmentRefs:    resolvedAttachmentRefs,
		ResolvedPromptState:       nextPromptState,
	}, nil
}

// setState updates the session runtime state safely unless already closed.
// setState 在未关闭前提下线程安全地更新会话状态。
func (s *Session) setState(next State) {
	s.mu.Lock()
	if s.state != StateClosed {
		s.state = next
	}
	s.mu.Unlock()
}

// enrichSwitchTarget populates missing ContextWindow and Capabilities from builtin provider specs and ACP defaults.
// enrichSwitchTarget 当调用方未显式传入上下文窗口或能力时，从内置规格表（含剥离 acp:/api: 前缀）及 ACP 默认多模态能力自动补齐，防止误剥离历史图片。
func enrichSwitchTarget(t SwitchTarget) SwitchTarget {
	spec, ok := provider.LookupBuiltinSpec(t.ModelID)
	if !ok {
		// Also probe the native model suffix after "acp:<profile>:" or "api:<provider>:".
		if first := strings.IndexByte(t.ModelID, ':'); first >= 0 {
			rest := t.ModelID[first+1:]
			if second := strings.IndexByte(rest, ':'); second >= 0 && second+1 < len(rest) {
				spec, ok = provider.LookupBuiltinSpec(rest[second+1:])
			}
		}
	}
	if ok {
		if t.ContextWindow <= 0 && spec.ContextWindow > 0 {
			t.ContextWindow = spec.ContextWindow
		}
		if t.Caps.ContextWindow <= 0 {
			t.Caps.ContextWindow = spec.ContextWindow
		}
		if len(t.Caps.Efforts) == 0 && len(spec.Efforts) > 0 {
			converted := make([]provider.Effort, 0, len(spec.Efforts))
			for _, raw := range spec.Efforts {
				if eff := provider.NormalizeEffort(raw); eff != "" {
					converted = append(converted, eff)
				}
			}
			t.Caps.Efforts = converted
		}
		if t.Caps.DefaultEffort == "" && spec.DefaultEffort != "" {
			t.Caps.DefaultEffort = provider.NormalizeEffort(spec.DefaultEffort)
		}
		if !t.CapsResolved && !t.Caps.Images {
			t.Caps.Images = spec.Images
		}
	}
	if !t.CapsResolved && !t.Caps.Images && strings.HasPrefix(strings.ToLower(strings.TrimSpace(t.ModelID)), "acp:") {
		// Dynamically discovered ACP models support multimodal image blocks by default unless explicitly marked Images=false by the provider.
		t.Caps.Images = true
	}
	if t.ContextWindow <= 0 {
		if t.Caps.ContextWindow > 0 {
			t.ContextWindow = t.Caps.ContextWindow
		} else {
			t.ContextWindow = defaultContextWindow
		}
	}
	return t
}

// resolveNormalCompactEffort picks Model B's normal quality reasoning effort for compaction (never forcing EffortOff).
// resolveNormalCompactEffort 为目标模型 B 选择正常推理质量档位执行压缩（严禁强行降级为 EffortOff）。
func resolveNormalCompactEffort(target SwitchTarget) provider.Effort {
	if target.Effort != "" && target.Effort != provider.EffortOff {
		return target.Effort
	}
	if target.Caps.DefaultEffort != "" && target.Caps.DefaultEffort != provider.EffortOff {
		return target.Caps.DefaultEffort
	}
	if len(target.Caps.Efforts) > 0 {
		for _, candidate := range []provider.Effort{provider.EffortMedium, provider.EffortHigh, provider.EffortLow} {
			for _, supported := range target.Caps.Efforts {
				if supported == candidate {
					return candidate
				}
			}
		}
		for _, supported := range target.Caps.Efforts {
			if supported != provider.EffortOff {
				return supported
			}
		}
	}
	return provider.EffortMedium
}

// newTargetModelSummarizer invokes target Model B via Switcher at normal quality effort (never calling Model A).
// Bounds input payload size & timeout, and falls back deterministically if an external backend returns an empty summary.
// newTargetModelSummarizer 通过 Switcher 调用目标模型 B 的正常质量档位生成续写摘要（置空 SessionID、有界裁剪与 75s 超时，遇空摘要时回退为确定性结构化摘要）。
func newTargetModelSummarizer(
	switcher *provider.Switcher,
	target SwitchTarget,
	effort provider.Effort,
) capsule.Summarizer {
	return capsule.SummarizerFunc(func(ctx context.Context, req capsule.SummarizeRequest) (string, error) {
		sanitized := boundMessagesForCompaction(
			provider.SanitizeHistory(req.Messages, target.Origin, target.Caps),
			maxCompactInputChars,
		)
		promptMsgs := append(sanitized, provider.Message{
			Role: provider.RoleUser,
			Parts: []provider.Part{{
				Kind: provider.PartText,
				Text: "Summarize the conversation above concisely while preserving every key requirement, architectural decision, file path, error detail, and user constraint so work can continue seamlessly.",
			}},
		})

		provReq := provider.Request{
			ModelID:      target.ModelID,
			Instructions: "You are a precise technical context compactor. Output only the structured continuation summary.",
			Messages:     promptMsgs,
			Effort:       effort,
			SessionID:    "",
		}

		compactCtx, compactCancel := context.WithTimeout(ctx, compactCallTimeout)
		defer compactCancel()

		var out strings.Builder
		var finishIncomplete string
		emit := func(d provider.ModelData) error {
			switch d.Kind {
			case provider.DataTextDelta:
				out.WriteString(d.Text)
			case provider.DataTextDone:
				if out.Len() == 0 && d.Text != "" {
					out.WriteString(d.Text)
				}
			case provider.DataFinished:
				if d.Finish != nil {
					if norm := provider.NormalizeIncompleteReason(d.Finish.StopReason, d.Finish.Incomplete); norm != "" {
						finishIncomplete = norm
					}
				}
			}
			return nil
		}

		prefix, _ := switcher.BackendOf(target.ModelID)
		var err error
		if _, isAgent := switcher.AgentBackend(prefix); isAgent {
			err = switcher.RunAgent(compactCtx, provReq, emit, nil)
		} else {
			err = switcher.Stream(compactCtx, provReq, emit)
		}
		if err == nil && finishIncomplete != "" {
			return "", fmt.Errorf("compact summary incomplete (%s): existing context preserved", finishIncomplete)
		}
		if trimmed := strings.TrimSpace(out.String()); err == nil && trimmed != "" {
			return trimmed, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// Only fall back to deterministic truncation on empty summary, compaction timeout, or explicit payload/context-too-large errors.
		// Auth (401), rate-limit (429), and transient network/5xx errors MUST surface cleanly without mutating current_context.jsonl.
		if shouldFallbackCompactSummary(err, compactCtx.Err(), strings.TrimSpace(out.String())) {
			if fallback := buildDeterministicCompactFallback(sanitized); fallback != "" {
				return fallback, nil
			}
		}
		if err != nil {
			return "", err
		}
		return "", nil
	})
}

// shouldFallbackCompactSummary reports whether a compaction failure warrants deterministic local fallback rather than aborting with the upstream error.
// shouldFallbackCompactSummary 判断压缩异常是否属于空摘要、摘要超时或明确超窗（ErrContextLimit / 413），避免在 400 参数错/401/429/瞬时断网时静默覆写原上下文。
func shouldFallbackCompactSummary(err, compactCtxErr error, trimmed string) bool {
	if err == nil && trimmed == "" {
		return true
	}
	if errors.Is(compactCtxErr, context.DeadlineExceeded) {
		return true
	}
	var pErr *provider.Error
	if errors.As(err, &pErr) {
		if pErr.Kind == provider.ErrContextLimit || pErr.StatusCode == 413 {
			return true
		}
	}
	return false
}

// boundMessagesForCompaction strips bulky tool/reasoning payloads and keeps the newest messages within maxChars so compaction requests never overflow the target window.
// boundMessagesForCompaction 在压缩前裁剪冗余工具输出与思考内容并按总字符预算优先保留最新轮次，杜绝压缩请求自身超窗。
func boundMessagesForCompaction(msgs []provider.Message, maxChars int) []provider.Message {
	if len(msgs) == 0 {
		return nil
	}
	trimmed := make([]provider.Message, 0, len(msgs))
	for _, m := range msgs {
		var parts []provider.Part
		for _, p := range m.Parts {
			switch p.Kind {
			case provider.PartText:
				txt := strings.TrimSpace(p.Text)
				if txt == "" {
					continue
				}
				if len(txt) > 8000 {
					txt = capsule.SummarizeToolOutput(txt, 8000)
				}
				parts = append(parts, provider.Part{Kind: provider.PartText, Text: txt})
			case provider.PartToolResult:
				if p.ToolResult != nil {
					summary := capsule.SummarizeToolOutput(strings.TrimSpace(p.ToolResult.Output), 240)
					if summary != "" {
						parts = append(parts, provider.Part{
							Kind: provider.PartText,
							Text: fmt.Sprintf("[tool %s]: %s", p.ToolResult.Name, summary),
						})
					}
				}
			case provider.PartImage:
				parts = append(parts, provider.Part{Kind: provider.PartText, Text: "[image attachment]"})
			}
		}
		if len(parts) > 0 {
			trimmed = append(trimmed, provider.Message{Role: m.Role, Parts: parts})
		}
	}
	if maxChars <= 0 {
		return trimmed
	}
	total := 0
	start := len(trimmed)
	for i := len(trimmed) - 1; i >= 0; i-- {
		sz := 0
		for _, p := range trimmed[i].Parts {
			sz += len(p.Text)
		}
		if total+sz > maxChars && start < len(trimmed) {
			break
		}
		total += sz
		start = i
	}
	return trimmed[start:]
}

// buildDeterministicCompactFallback synthesizes a concise structured continuation brief locally if an upstream summarizer yields an empty response.
// buildDeterministicCompactFallback 在远端模型返回空摘要时从已清洗历史本地生成结构化续写提要，防止大上下文会话永久死锁。
func buildDeterministicCompactFallback(msgs []provider.Message) string {
	if len(msgs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Compacted conversation transcript (deterministic fallback):\n")
	budget := 24_000
	start := max(0, len(msgs)-24)
	for i := start; i < len(msgs); i++ {
		m := msgs[i]
		var snippets []string
		for _, p := range m.Parts {
			if p.Kind == provider.PartText && strings.TrimSpace(p.Text) != "" {
				snippets = append(snippets, capsule.SummarizeToolOutput(strings.TrimSpace(p.Text), 600))
			}
		}
		if len(snippets) == 0 {
			continue
		}
		line := fmt.Sprintf("- [%s] %s\n", m.Role, strings.Join(snippets, " | "))
		if b.Len()+len(line) > budget {
			break
		}
		b.WriteString(line)
	}
	return strings.TrimSpace(b.String())
}

//endregion -----------------------------------------------------------------
