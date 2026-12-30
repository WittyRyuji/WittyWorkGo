/*
    WITTYCODE APPLICATION

	Session Send/Retry turn execution, chronological timeline persistence, HotCache sinking, and ACP tool normalization

    File    : core/session/turn.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 03:35
	Note	: Pure Go layer 2 session runtime; split cleanly from session.go per docs/go_style_guide.md.
*/

package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region Turn Execution & HotCache -----------------------------------------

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

// persistHotCacheAtomic serializes atomic hot_cache.json writes per session and aborts if the session was soft-deleted.
// persistHotCacheAtomic 按会话串行化 hot_cache.json 的原子写入，并在会话已软删除时放弃写回，避免超时残留复活已删快照。
func (s *Session) persistHotCacheAtomic(hot *HotCache) error {
	s.hotCacheWriteMu.Lock()
	defer s.hotCacheWriteMu.Unlock()
	s.mu.Lock()
	deleted := s.deleted
	s.mu.Unlock()
	if deleted {
		return nil
	}
	return writeHotCacheAtomic(s.localData(), s.sid, hot)
}

// clearHotCacheFile serializes hot_cache.json removal with brief retries for transient Windows sharing locks.
// clearHotCacheFile 与同会话的原子落盘操作串行化删除 hot_cache.json，并对 Windows 短暂文件占用提供短退避重试。
func (s *Session) clearHotCacheFile() error {
	s.hotCacheWriteMu.Lock()
	defer s.hotCacheWriteMu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := removeHotCacheFile(s.localData(), s.sid); err == nil {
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
	if s.hotCache.pendingID == "" {
		s.hotCache.pendingID = rand.Text()
	}
	id := s.hotCache.pendingID
	needsReview := s.recovery != nil && s.recovery.Blocked
	continueID := ""
	if s.recovery != nil && !s.recovery.Blocked {
		continueID = s.recovery.ID
	}
	unloaded := s.hotCacheUnloaded
	snap := cloneHotCache(s.hotCache)
	s.mu.Unlock()

	if unloaded {
		if diskHot, err := loadHotCacheFromDisk(s.localData(), s.sid); err == nil && diskHot != nil {
			s.mu.Lock()
			if s.state != StateRunning && s.hotCache != nil && s.hotCache.pendingID == id {
				diskHot.pendingID = id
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
	canRetryText := plainRetryText(snap) != ""
	return &PendingTurnView{ContinueID: continueID, NeedsReview: needsReview,
		PendingTurnID:  id,
		Turn:           hotCacheToWindowTurn(snap),
		HasAttachments: hasAtt,
		CanRetryText:   canRetryText,
	}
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

// Send executes one full new turn: sinks any prior uncommitted failed/cancelled HotCache into Capsule first,
// runs streaming inside the bounded HotCache slot, sinks into Capsule on completion, or persists hot_cache.json on cancel/error.
// Send 执行一轮新对话：先将上一轮未下沉的失败/中断热回合下沉至 Capsule，流式期在有界 HotCache 槽位运行，完成即下沉、异常则落盘 hot_cache.json。
func (s *Session) Send(ctx context.Context, req SendRequest, emitter core.DataEmitter) error {
	return s.executeTurn(ctx, req, emitter, false, req.handoff != 0, false)
}

// Retry re-executes the current pending failed/cancelled HotCache in place (optionally stripping attachments) without duplicating history.
// Retry 原地重跑当前未下沉的失败/中断热回合（支持去附件纯文本重试），替换同一槽位且绝不在 Capsule 中留下重复记录。
func (s *Session) Retry(ctx context.Context, opts RetryOptions, emitter core.DataEmitter) error {
	req, err := s.retryRequest(opts)
	if err != nil {
		return err
	}
	if opts.SkipCompaction || opts.ExpectedVersion != "" {
		preview, err := s.previewRetry(ctx, req, opts.StripAttachments)
		if err != nil {
			return err
		}
		req.retry.binding = preview.binding
	}
	return s.executeTurn(ctx, req, emitter, true, false, opts.StripAttachments)
}

// ErrRetryConfirmation rejects a missing, expired or changed oversize approval.
// ErrRetryConfirmation 表示缺少超限授权，或用户确认的回合、内容与当前请求不符。
var ErrRetryConfirmation = errors.New("retry confirmation is missing or stale, preview this turn again")

// retryPermit binds one server-issued confirmation to a fully resolved request.
// retryPermit 将单次确认绑定到已解析的实际请求，不写入磁盘。
type retryPermit struct {
	version string
	binding [sha256.Size]byte
}

// retryAttempt identifies the pending message and the snapshot examined before admission.
// retryAttempt 保留失败回合和占槽前预检的快照标识。
type retryAttempt struct {
	retryPermit
	id         string
	permission string
	epoch      uint64
}

// PreviewRetry validates the actual pending input without occupying the execution slot.
// PreviewRetry 预检实际待重试输入，不占用执行槽。
func (s *Session) PreviewRetry(ctx context.Context, opts RetryOptions) (RetryPreview, error) {
	req, err := s.retryRequest(opts)
	if err != nil {
		return RetryPreview{}, err
	}
	return s.previewRetry(ctx, req, opts.StripAttachments)
}

// PreviewSend follows the same projection as execution before Send or Steer can claim a slot.
// PreviewSend 在发送和引导占槽前按执行期相同的模型、历史和附件规则预判。
func (s *Session) PreviewSend(ctx context.Context, req SendRequest) (RetryPreview, error) {
	return s.previewTurn(ctx, req, false, false)
}

// previewTurn stops before switching, masking, contacting a provider or committing any state.
// previewTurn 在切换、遮蔽、上游请求和状态提交前结束。
func (s *Session) previewTurn(ctx context.Context, req SendRequest, retry, strip bool) (RetryPreview, error) {
	hdr, err := s.cap.Header()
	if err != nil {
		return RetryPreview{}, err
	}
	parts := buildUserParts(req)
	if _, err := s.validateUserMessageSize(parts); err != nil {
		return RetryPreview{}, err
	}
	req.SkipCompaction = false
	req.RejectOversizeUnconfirmed = true
	var preview RetryPreview
	out, err := s.prepareModelBeforeSend(ctx, req, nil, hdr, parts, retry, strip, &preview)
	if err != nil && !(errors.Is(err, ErrTurnOversize) && preview.Reason != "") {
		return RetryPreview{}, err
	}
	if retry && err == nil && out.Target.ModelID == "" {
		return RetryPreview{}, ErrNoModelSelected
	}
	return preview, nil
}

// previewRetry issues an approval only for a regular oversize preview. A forced request cannot mint its own approval.
// previewRetry 仅为普通超限预检签发确认，强制请求不能给自己签发确认。
func (s *Session) previewRetry(ctx context.Context, req SendRequest, strip bool) (RetryPreview, error) {
	forced := req.SkipCompaction
	preview, err := s.previewTurn(ctx, req, true, strip)
	if err != nil {
		return RetryPreview{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.matchesRetryLocked(req.retry) {
		return RetryPreview{}, ErrNoPendingTurn
	}
	if forced || req.retry.version != "" {
		if !forced || preview.Reason == "" || req.retry.version == "" ||
			req.retry.version != s.retryPermit.version || preview.binding != s.retryPermit.binding {
			return RetryPreview{}, ErrRetryConfirmation
		}
		preview.Version = req.retry.version
		return preview, nil
	}
	s.retryPermit = retryPermit{}
	if preview.Reason != "" {
		preview.Version = rand.Text()
		s.retryPermit = retryPermit{version: preview.Version, binding: preview.binding}
	}
	return preview, nil
}

// retryBinding compares resolved model, history, rules and verified inputs without storing the prompt.
// retryBinding 比较实际模型、可见历史、规则和验真后的输入，不保留额外正文。
func retryBinding(
	req SendRequest, target SwitchTarget, strip bool,
	history []provider.Message, prompt PromptResolution,
) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	h := sha256.New()
	err := json.NewEncoder(h).Encode([]any{
		req.retry.id, req.retry.permission, strip, target, req.WorkingDir,
		req.AutoCompactDisabled, req.AutoCompactPercent, req.Policy, req.ServiceTier, req.Tools,
		history, prompt.Instructions, prompt.DeveloperUpdate, prompt.FreshInstructions,
		prompt.UserParts, prompt.FreshUserParts, prompt.AttachmentRefs,
	})
	copy(sum[:], h.Sum(nil))
	return sum, err
}

// matchesRetryLocked requires the same live record, even if an earlier attempt reused the turn number.
// matchesRetryLocked 在锁内核对当前失败记录，拒绝复用同一轮次编号的旧请求。
func (s *Session) matchesRetryLocked(a retryAttempt) bool {
	return a.id != "" && s.hotCache != nil && s.hotCache.pendingID == a.id && a.epoch == s.retryEpoch
}

// retryRequest builds a detached input, bound to this particular pending attempt.
// retryRequest 为当前待重试回合构造独立输入，拒绝使用已失效的确认。
func (s *Session) retryRequest(opts RetryOptions) (SendRequest, error) {
	s.mu.Lock()
	blocked := s.recovery != nil
	s.mu.Unlock()
	if blocked {
		return SendRequest{}, ErrNoPendingTurn
	}
	hot, epoch, err := s.loadFullPendingHotCache(opts.PendingTurnID)
	if err != nil {
		return SendRequest{}, err
	}
	var retryTarget *SwitchTarget
	if opts.Target != nil && strings.TrimSpace(opts.Target.ModelID) != "" {
		cp := *opts.Target
		retryTarget = &cp
	} else if strings.TrimSpace(opts.ModelID) != "" {
		retryTarget = &SwitchTarget{
			ModelID:        strings.TrimSpace(opts.ModelID),
			SessionModelID: strings.TrimSpace(opts.SessionModelID),
			Effort:         opts.Effort,
		}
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
			retryTarget = &SwitchTarget{
				ModelID:        hot.ModelID,
				SessionModelID: sessionMode,
				Origin:         hot.Origin,
				Effort:         hot.Effort,
			}
		}
	}

	instructions := hot.Instructions
	if opts.HasInstructions {
		instructions = opts.Instructions
	}
	devUpdate := hot.DeveloperUpdate
	if opts.DeveloperUpdate != "" {
		devUpdate = opts.DeveloperUpdate
	}
	nextPromptState := capsule.ClonePromptState(hot.PromptState)
	if opts.NextPromptState != nil {
		nextPromptState = capsule.ClonePromptState(opts.NextPromptState)
	}
	workDir := hot.WorkingDir
	if strings.TrimSpace(opts.WorkingDir) != "" {
		workDir = strings.TrimSpace(opts.WorkingDir)
	}
	pendingAtts := cloneSeenAttachments(hot.AddedAttachments)
	if len(pendingAtts) == 0 && !opts.StripAttachments && hot.PromptState != nil && len(hot.PromptState.SeenAttachments) > 0 {
		// Backward-compatible fallback for pre-AddedAttachments hot_cache.json snapshots.
		hdrCur, _ := s.cap.Header()
		for k, v := range hot.PromptState.SeenAttachments {
			if hdrCur.PromptState == nil || hdrCur.PromptState.SeenAttachments == nil {
				if pendingAtts == nil {
					pendingAtts = make(map[string]capsule.SeenAttachment)
				}
				pendingAtts[k] = v
			} else if _, exists := hdrCur.PromptState.SeenAttachments[k]; !exists {
				if pendingAtts == nil {
					pendingAtts = make(map[string]capsule.SeenAttachment)
				}
				pendingAtts[k] = v
			}
		}
	}
	req := SendRequest{
		RetryLimit: opts.RetryLimit, RetryInterval: opts.RetryInterval, MaxSteps: opts.MaxSteps, Policy: opts.Policy, CompactVersion: opts.CompactVersion, Operation: "retry",
		Text:                      hot.Text,
		Parts:                     cloneParts(hot.UserParts),
		HasAttachments:            hot.HasAttachments,
		Target:                    retryTarget,
		LookupModelCaps:           opts.LookupModelCaps,
		Instructions:              instructions,
		DeveloperUpdate:           devUpdate,
		NextPromptState:           nextPromptState,
		AddedAttachments:          pendingAtts,
		AttachmentRefs:            append([]PendingAttachmentRef(nil), hot.AttachmentRefs...),
		ResolvePrompt:             opts.ResolvePrompt,
		Tools:                     append([]provider.ToolDecl(nil), hot.Tools...),
		WorkingDir:                workDir,
		ServiceTier:               hot.ServiceTier,
		Shape:                     hot.Shape,
		AutoCompactDisabled:       opts.AutoCompactDisabled,
		SkipCompaction:            opts.SkipCompaction,
		RejectOversizeUnconfirmed: !opts.SkipCompaction,
		retry: retryAttempt{
			id:          opts.PendingTurnID,
			epoch:       epoch,
			permission:  opts.PermissionMode,
			retryPermit: retryPermit{version: opts.ExpectedVersion},
		},
		AutoCompactPercent: opts.AutoCompactPercent,
		OnInteract:         opts.OnInteract,
		Summarizer:         opts.Summarizer,
	}
	if opts.StripAttachments {
		plain := plainRetryText(hot)
		if plain == "" {
			return SendRequest{}, ErrEmptyInput
		}
		req.Text = plain
		req.Parts = []provider.Part{{Kind: provider.PartText, Text: plain}}
		req.HasAttachments = false
		req.AddedAttachments = nil
		req.AttachmentRefs = nil
	}
	return req, nil
}

// loadFullPendingHotCache returns a deep copy of the session's current pending HotCache, reloading from disk when unloaded.
// loadFullPendingHotCache 获取当前待重试热回合的完整深拷贝（大附件已卸载时从 hot_cache.json 重新加载）。
func (s *Session) loadFullPendingHotCache(id string) (*HotCache, uint64, error) {
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return nil, 0, ErrSessionClosed
	}
	if s.state != StateIdle {
		s.mu.Unlock()
		return nil, 0, ErrSessionBusy
	}
	if id == "" || s.hotCache == nil || s.hotCache.pendingID != id {
		s.mu.Unlock()
		return nil, 0, ErrNoPendingTurn
	}
	epoch := s.retryEpoch
	cur := cloneHotCache(s.hotCache)
	unloaded := s.hotCacheUnloaded
	s.mu.Unlock()

	if unloaded {
		diskHot, err := loadHotCacheFromDisk(s.localData(), s.sid)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, 0, err
		}
		cur = diskHot
	}
	if cur == nil || cur.Status == "running" {
		return nil, 0, ErrNoPendingTurn
	}
	return cur, epoch, nil
}

// plainRetryText never treats an attachment or a reference-only prompt as authored text.
// plainRetryText 在附件消息缺少独立原文时不把引用或附件标签当作用户正文。
func plainRetryText(hot *HotCache) string {
	if text := strings.TrimSpace(hot.Text); text != "" || hot.HasAttachments {
		return text
	}
	return extractPlainUserText(hot.UserParts)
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
		if t == "" || isAttachmentPartText(t) {
			continue
		}
		lines = append(lines, t)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// maxUserMessageBytes computes the maximum JSON-encoded user message size allowed for a single shard record.
// maxUserMessageBytes 计算单条用户消息在扣除分片信封与最低输出预算后允许的最大 JSON 序列化字节上限。
func (s *Session) maxUserMessageBytes() int64 {
	capBytes := capsule.HardShardCapBytes
	if s != nil && s.cap != nil {
		capBytes = s.cap.HardShardCapBytes()
	}
	limit := capBytes - 64*1024 - int64(minHotOutputBudgetBytes)
	if limit < 64*1024 {
		limit = 64 * 1024
	}
	return limit
}

// ValidateUserMessageSize checks that encoding userParts as a RoleUser message fits within maxUserMessageBytes.
// ValidateUserMessageSize 暴露给上层预检单条用户消息 JSON 编码长度不超过单记录物理上限，确保 Send/Steer 在让位和切模型前统一拦截。
func (s *Session) ValidateUserMessageSize(userParts []provider.Part) (int, error) {
	return s.validateUserMessageSize(userParts)
}

// validateUserMessageSize checks that encoding userParts as a RoleUser message fits within maxUserMessageBytes.
// validateUserMessageSize 预检用户消息 JSON 编码长度不超过单记录上限，超限时在占用槽位或调用模型前直接返回 ErrMessageTooLarge。
func (s *Session) validateUserMessageSize(userParts []provider.Part) (int, error) {
	encoded, err := json.Marshal(provider.Message{
		Role:  provider.RoleUser,
		Parts: userParts,
	})
	if err != nil {
		return 0, fmt.Errorf("encode user message: %w", err)
	}
	limit := s.maxUserMessageBytes()
	if int64(len(encoded)) > limit {
		return len(encoded), fmt.Errorf("%w: %d bytes > %d", ErrMessageTooLarge, len(encoded), limit)
	}
	return len(encoded), nil
}

// appendTurnWithDegrade commits rec into Capsule and degrades oversized records step-by-step on ErrRecordTooLarge so sessions never deadlock.
// appendTurnWithDegrade 将回合记录写入 Capsule；遇到 ErrRecordTooLarge 时按「省略图片→截短工具→截短助手→备份并截短超限旧用户原文」逐级降级重试并通知用户。
func (s *Session) appendTurnWithDegrade(ctx context.Context, rec capsule.TurnRecord, bridge *StreamBridge, preserveHotCacheOnUserTrim bool) (capsule.ShardPointer, bool, error) {
	ptr, rolled, err := s.cap.AppendTurn(ctx, rec)
	if err == nil || !errors.Is(err, capsule.ErrRecordTooLarge) {
		return ptr, rolled, err
	}

	var notes []string
	recomputeAndTry := func() (capsule.ShardPointer, bool, error) {
		rec.ContextMessages = capsule.BuildActiveContextMessages(rec.Messages)
		return s.cap.AppendTurn(ctx, rec)
	}

	// Stage 1: replace inline images with informative placeholders preserving MIME type and byte footprint.
	omittedImages := 0
	for mi := range rec.Messages {
		for pi := range rec.Messages[mi].Parts {
			p := rec.Messages[mi].Parts[pi]
			if p.Kind == provider.PartImage && p.Image != nil {
				mime := strings.TrimSpace(p.Image.MimeType)
				if mime == "" {
					mime = "image/unknown"
				}
				sizeBytes := len(p.Image.Data)
				if sizeBytes == 0 {
					sizeBytes = len(p.Image.DataURL)
				}
				rec.Messages[mi].Parts[pi] = provider.Part{
					Kind: provider.PartText,
					Text: fmt.Sprintf("[Image omitted: %s, %d bytes, record size limit]", mime, sizeBytes),
				}
				omittedImages++
			}
		}
	}
	if omittedImages > 0 {
		notes = append(notes, fmt.Sprintf("%d image(s) omitted", omittedImages))
		if ptr, rolled, err = recomputeAndTry(); err == nil || !errors.Is(err, capsule.ErrRecordTooLarge) {
			emitDegradeNotice(bridge, notes)
			return ptr, rolled, err
		}
	}

	// Stage 2: truncate oversized tool arguments and tool outputs.
	const degradedToolFieldBytes = 4 * 1024
	trimmedTools := 0
	for mi := range rec.Messages {
		for pi := range rec.Messages[mi].Parts {
			p := &rec.Messages[mi].Parts[pi]
			if p.Kind == provider.PartToolCall && p.ToolCall != nil && jsonEncodedLen(p.ToolCall.Arguments) > degradedToolFieldBytes {
				cp := *p.ToolCall
				cp.Arguments = truncateStringByJSONLen(cp.Arguments, degradedToolFieldBytes) + " ...[truncated]"
				p.ToolCall = &cp
				trimmedTools++
			}
			if p.Kind == provider.PartToolResult && p.ToolResult != nil && jsonEncodedLen(p.ToolResult.Output) > degradedToolFieldBytes {
				cp := *p.ToolResult
				cp.Output = truncateStringByJSONLen(cp.Output, degradedToolFieldBytes) + " ...[truncated]"
				p.ToolResult = &cp
				trimmedTools++
			}
		}
	}
	if trimmedTools > 0 {
		notes = append(notes, fmt.Sprintf("%d tool payload(s) truncated", trimmedTools))
		if ptr, rolled, err = recomputeAndTry(); err == nil || !errors.Is(err, capsule.ErrRecordTooLarge) {
			emitDegradeNotice(bridge, notes)
			return ptr, rolled, err
		}
	}

	// Stage 3: truncate assistant text and reasoning on valid UTF-8 boundaries to fit within the hard shard cap.
	hardCap := int(s.cap.HardShardCapBytes())
	userOnlyBytes := 0
	for _, m := range rec.Messages {
		if m.Role == provider.RoleUser {
			if raw, mErr := json.Marshal(m); mErr == nil {
				userOnlyBytes += len(raw)
			}
		}
	}
	asstBudget := hardCap - userOnlyBytes - 128*1024
	if asstBudget < 4096 {
		asstBudget = 4096
	}
	trimmedAsst := false
	usedAsst := 0
	for mi := range rec.Messages {
		if rec.Messages[mi].Role == provider.RoleUser {
			continue
		}
		for pi := range rec.Messages[mi].Parts {
			p := &rec.Messages[mi].Parts[pi]
			if p.Kind == provider.PartText && p.Text != "" {
				rem := asstBudget - usedAsst
				if rem <= 0 {
					p.Text = hotCacheTruncatedMarker
					trimmedAsst = true
					continue
				}
				enc := jsonEncodedLen(p.Text)
				if enc > rem {
					p.Text = truncateStringByJSONLen(p.Text, rem) + hotCacheTruncatedMarker
					usedAsst = asstBudget
					trimmedAsst = true
				} else {
					usedAsst += enc
				}
			} else if p.Kind == provider.PartReasoning && p.Reasoning != nil && p.Reasoning.Text != "" {
				rem := asstBudget - usedAsst
				if rem <= 0 {
					cp := *p.Reasoning
					cp.Text = ""
					p.Reasoning = &cp
					trimmedAsst = true
					continue
				}
				enc := jsonEncodedLen(p.Reasoning.Text)
				if enc > rem {
					cp := *p.Reasoning
					cp.Text = truncateStringByJSONLen(cp.Text, rem) + hotCacheTruncatedMarker
					p.Reasoning = &cp
					usedAsst = asstBudget
					trimmedAsst = true
				} else {
					usedAsst += enc
				}
			}
		}
	}
	if trimmedAsst {
		notes = append(notes, "assistant output truncated")
		if ptr, rolled, err = recomputeAndTry(); err == nil || !errors.Is(err, capsule.ErrRecordTooLarge) {
			emitDegradeNotice(bridge, notes)
			return ptr, rolled, err
		}
	}

	// Stage 4: user text itself exceeds hard cap (legacy oversized hot_cache.json). Preserve original file as hot_cache_oversize.json before trimming.
	if preserveHotCacheOnUserTrim && s.mgr != nil && s.localData() != nil {
		if srcPath, pErr := s.localData().SessionHotCache(s.sid); pErr == nil {
			if dstPath, dErr := s.localData().SessionHotCacheOversize(s.sid); dErr == nil {
				s.hotCacheWriteMu.Lock()
				if _, statErr := os.Stat(srcPath); statErr == nil {
					_ = os.Remove(dstPath)
					_ = os.Rename(srcPath, dstPath)
				}
				s.hotCacheWriteMu.Unlock()
			}
		}
	}
	userBudget := hardCap - 256*1024
	if userBudget < 64*1024 {
		userBudget = 64 * 1024
	}
	usedUser := 0
	for mi := range rec.Messages {
		if rec.Messages[mi].Role != provider.RoleUser {
			continue
		}
		for pi := range rec.Messages[mi].Parts {
			p := &rec.Messages[mi].Parts[pi]
			if p.Kind == provider.PartText && p.Text != "" {
				rem := userBudget - usedUser
				if rem <= 0 {
					p.Text = hotCacheTruncatedMarker
					continue
				}
				enc := jsonEncodedLen(p.Text)
				if enc > rem {
					p.Text = truncateStringByJSONLen(p.Text, rem) + hotCacheTruncatedMarker
					usedUser = userBudget
				} else {
					usedUser += enc
				}
			}
		}
	}
	notes = append(notes, "oversized user text truncated (original preserved in hot_cache_oversize.json)")
	ptr, rolled, err = recomputeAndTry()
	if err == nil {
		emitDegradeNotice(bridge, notes)
	}
	return ptr, rolled, err
}

// emitDegradeNotice emits a non-fatal KindSystemNotice informing the user which parts were degraded to keep the session unblocked.
// emitDegradeNotice 发射非阻塞 KindSystemNotice 提示用户因单记录超限被省略或截断的具体内容。
func emitDegradeNotice(bridge *StreamBridge, notes []string) {
	if bridge == nil || len(notes) == 0 {
		return
	}
	_ = bridge.EmitEvent(core.KindSystemNotice, NoticePayload{
		Code:    NoticeCodeRecordDegraded,
		Message: "Previous turn exceeded record size limit and was saved with adjustments: " + strings.Join(notes, "; "),
	})
}

// sinkPendingHotCache commits a previous uncommitted failed/cancelled HotCache into Capsule and deletes hot_cache.json.
// sinkPendingHotCache 在用户发起新消息前将上一轮未下沉的失败/中断热回合正式下沉至 Capsule 并删除 hot_cache.json。
func (s *Session) sinkPendingHotCache(ctx context.Context, bridge *StreamBridge) error {
	s.mu.Lock()
	pending := cloneHotCache(s.hotCache)
	unloaded := s.hotCacheUnloaded
	point := s.recovery
	s.mu.Unlock()
	if point != nil && point.Blocked {
		return ErrSessionBusy
	}
	if pending == nil || unloaded {
		if diskHot, err := loadHotCacheFromDisk(s.localData(), s.sid); err == nil && diskHot != nil {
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
	if point != nil && len(point.Refs) > 0 {
		rec.Messages = point.History
		rec.Commit = &capsule.Frame{Version: 2, Kind: capsule.TurnEnd, TurnID: point.Actor.TurnID, Epoch: point.Actor.Epoch, References: point.Refs}
	}
	rec.PreserveHeaderModel = true
	rec.ContextMessages = capsule.BuildActiveContextMessages(rec.Messages)
	commitCtx := context.WithoutCancel(ctx)
	var ptr capsule.ShardPointer
	var rolled bool
	if point != nil {
		ptr, rolled, err = s.cap.AppendTurn(commitCtx, rec)
		if err == nil {
			err = s.Resources().EndTurn(commitCtx, point.Actor)
		}
		if err == nil {
			s.mu.Lock()
			s.recovery = nil
			s.mu.Unlock()
		}
	} else {
		ptr, rolled, err = s.appendTurnWithDegrade(commitCtx, rec, bridge, true)
	}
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
		if pending.PromptState != nil {
			h.PromptState = capsule.ClonePromptState(pending.PromptState)
		}
		if len(pending.AddedAttachments) > 0 {
			if h.PromptState == nil {
				h.PromptState = &capsule.PromptState{}
			}
			if h.PromptState.SeenAttachments == nil {
				h.PromptState.SeenAttachments = make(map[string]capsule.SeenAttachment, len(pending.AddedAttachments))
			}
			for k, v := range pending.AddedAttachments {
				h.PromptState.SeenAttachments[k] = v
				if v.ID >= h.PromptState.NextFileID {
					h.PromptState.NextFileID = v.ID + 1
				}
			}
		}
		if IsPlaceholderTitle(h.Title) && len(rec.Messages) > 0 {
			for _, m := range rec.Messages {
				if m.Role != provider.RoleUser {
					continue
				}
				if derived := deriveSessionTitle(m.Parts); !IsPlaceholderTitle(derived) {
					h.Title = derived
				}
				break
			}
		}
	})
	if updatedHdr, hErr := s.publishCatalogHeader(); hErr == nil {
		if s.cap.SyncReady() {
			s.mgr.sync.OnTurnCommitted(commitCtx, s.sid, updatedHdr.ActiveShard)
		}
		s.mgr.sync.OnCatalogChanged(commitCtx, s.sid)
	}
	return s.clearHotCacheFile()
}

// executeTurn runs one single-slot streaming turn (fresh Send, in-place Retry, or FIFO Steer) with bounded HotCache buffering.
// executeTurn 在单活槽位内执行一轮流式推理（新发送、原地重试或排队引导）：流式期受有界内存保护，成功下沉 Capsule，异常原子写盘 hot_cache.json。
func (s *Session) executeTurn(
	ctx context.Context,
	req SendRequest,
	emitter core.DataEmitter,
	isRetry, isSteerTurn, stripAttachments bool,
) error {
	userParts := buildUserParts(req)
	if len(userParts) == 0 && !(req.HasAttachments && req.ResolvePrompt != nil) {
		return ErrEmptyInput
	}
	if s.mgr.cfg.Switcher == nil || s.mgr.cfg.Runner == nil {
		return fmt.Errorf("%w: provider or runner missing", ErrInvalidConfig)
	}
	userEncodedBytes := 0
	if len(userParts) > 0 {
		var sizeErr error
		userEncodedBytes, sizeErr = s.validateUserMessageSize(userParts)
		if sizeErr != nil {
			return sizeErr
		}
	}

	rawTurnCtx, cancel := context.WithCancel(ctx)
	turnCtx, markGracefulSteer := provider.WithGracefulSteerCancel(rawTurnCtx)
	clientMsgID := strings.TrimSpace(req.ClientMessageID)
	s.mu.Lock()
	if isSteerTurn && (s.handedOffSteer == nil || req.handoff != s.handedOffSteer.req.handoff || req.ClientMessageID != s.handedOffSteer.req.ClientMessageID) {
		s.mu.Unlock()
		cancel()
		return context.Canceled
	}
	if isSteerTurn && (s.handedOffAborted || s.isCancelledSteerLocked(clientMsgID)) {
		s.handedOffSteer = nil
		s.handedOffAborted = false
		s.mu.Unlock()
		cancel()
		return context.Canceled
	}
	if !isSteerTurn && s.isCancelledSteerLocked(clientMsgID) {
		s.mu.Unlock()
		cancel()
		return ErrSteerCancelled
	}
	if s.state == StateClosed {
		s.mu.Unlock()
		cancel()
		return ErrSessionClosed
	}
	if err := s.startLocked(ctx, false, isSteerTurn); err != nil {
		s.mu.Unlock()
		cancel()
		return err
	}
	if isRetry && (s.recovery != nil || !s.matchesRetryLocked(req.retry)) {
		s.mu.Unlock()
		cancel()
		return ErrNoPendingTurn
	}
	if isRetry && req.SkipCompaction && (req.retry.version == "" || req.retry.retryPermit != s.retryPermit) {
		s.mu.Unlock()
		cancel()
		return ErrRetryConfirmation
	}
	s.retryPermit = retryPermit{}
	if req.CompactVersion == "" {
		s.compactPermit = retryPermit{}
	}
	s.retryEpoch++
	turnDone := make(chan struct{})
	actor := core.AgentRef{SessionID: s.sid, AgentID: core.AgentID(s.sid), TurnID: core.TurnID(rand.Text()), Epoch: 1}
	if req.resume != nil {
		actor = req.resume.Actor
	}
	s.liveActor = actor
	s.accepting = true
	s.state = StateRunning
	s.turnPhase = turnPhaseStreaming
	s.cancelTurn = cancel
	s.turnDone = turnDone
	s.inFlightTools = make(map[string]struct{})
	s.steerRequested = false
	s.steeredThisTurn = false
	s.runningSteerTurn = isSteerTurn || req.Operation == "steer"
	if isSteerTurn {
		s.handedOffSteer = nil
		s.handedOffAborted = false
	}
	s.activeClientMsgID = clientMsgID
	if clientMsgID != "" {
		if s.startedClientMsgIDs == nil {
			s.startedClientMsgIDs = make(map[string]struct{})
		}
		s.startedClientMsgIDs[clientMsgID] = struct{}{}
	}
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
		s.runningSteerTurn = false
		s.activeClientMsgID = ""
		s.liveActor = core.AgentRef{}
		s.accepting = false
		s.inFlightTools = nil
		if s.steerTimer != nil {
			s.steerTimer.Stop()
			s.steerTimer = nil
		}
		hasNextSteer := len(s.pendingSteers) > 0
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
	if req.resume != nil {
		old := actor
		old.Epoch--
		if e := s.Resources().ResumeTurn(old, actor); e != nil {
			return e
		}
	}
	if !isRetry && req.resume == nil {
		if sinkErr := s.sinkPendingHotCache(turnCtx, bridge); sinkErr != nil {
			_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: sinkErr.Error()})
			return sinkErr
		}
	}

	// 1. Resolve lazy A->B model switch (sanitize history + resolve prompt/attachments + normal-quality compaction with B if exceeding B's window).
	hdrBefore, err := s.cap.Header()
	if err != nil {
		return err
	}
	swOutcome, err := s.prepareModelBeforeSend(
		turnCtx, req, bridge, hdrBefore, userParts, isRetry, stripAttachments, nil,
	)
	if err != nil {
		if !errors.Is(err, ErrMessageTooLarge) && !errors.Is(err, ErrTurnOversize) &&
			!errors.Is(err, ErrEmptyInput) && !errors.Is(err, ErrInvalidConfig) && !errors.Is(err, ErrRetryConfirmation) {
			_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{
				Message:         err.Error(),
				ClientMessageID: clientMsgID,
				PendingRetry:    isRetry,
				PendingTurnID:   req.retry.id,
			})
		}
		return err
	}
	if swOutcome.Target.ModelID == "" {
		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: ErrNoModelSelected.Error(), ClientMessageID: clientMsgID})
		return ErrNoModelSelected
	}
	if len(swOutcome.ResolvedUserParts) > 0 {
		userParts = swOutcome.ResolvedUserParts
	}
	if len(userParts) == 0 {
		return ErrEmptyInput
	}
	var sizeErr error
	userEncodedBytes, sizeErr = s.validateUserMessageSize(userParts)
	if sizeErr != nil {
		return sizeErr
	}
	// Restore StateRunning cleanly if prepareModelBeforeSend transitioned through StateSwitching or StateCompacting.
	s.setState(StateRunning)

	effectiveInstructions := swOutcome.ResolvedInstructions
	effectiveDevUpdate := swOutcome.ResolvedDeveloperUpdate
	effectiveNextPrompt := swOutcome.ResolvedPromptState
	effectiveAddedAtts := swOutcome.ResolvedAddedAttachments
	effectiveAttRefs := swOutcome.ResolvedAttachmentRefs
	if req.ResolvePrompt == nil {
		effectiveInstructions = req.Instructions
		effectiveDevUpdate = req.DeveloperUpdate
		effectiveNextPrompt = capsule.ClonePromptState(req.NextPromptState)
		effectiveAddedAtts = cloneSeenAttachments(req.AddedAttachments)
		effectiveAttRefs = append([]PendingAttachmentRef(nil), req.AttachmentRefs...)
	} else if len(effectiveAttRefs) == 0 && !stripAttachments && len(req.AttachmentRefs) > 0 {
		effectiveAttRefs = append([]PendingAttachmentRef(nil), req.AttachmentRefs...)
	}
	// Older HotCaches kept partial document IDs only in the pending prompt counter.
	// 旧热回合仅在待提交的提示词计数器中保留部分提取文档的编号。
	if isRetry && !stripAttachments && req.HasAttachments && effectiveNextPrompt != nil && req.NextPromptState != nil {
		effectiveNextPrompt.NextFileID = max(effectiveNextPrompt.NextFileID, req.NextPromptState.NextFileID)
	}

	hdr, err := s.cap.Header()
	if err != nil {
		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{Message: err.Error()})
		return err
	}
	turnSeq := hdr.LastTurnSeq + 1
	nowUnix := time.Now().Unix()

	plainText := strings.TrimSpace(req.Text)
	if plainText == "" && !req.HasAttachments {
		plainText = extractPlainUserText(userParts)
	}
	hasAtt := req.HasAttachments || detectHasAttachments(userParts, plainText)

	// Seed the active in-memory HotCache before streaming starts (zero disk writes during streaming).
	activeHot := &HotCache{
		TurnSeq:          turnSeq,
		Status:           "running",
		ModelID:          swOutcome.Target.ModelID,
		Origin:           swOutcome.Target.Origin,
		Effort:           swOutcome.Target.Effort,
		Text:             plainText,
		UserParts:        cloneParts(userParts),
		Instructions:     effectiveInstructions,
		DeveloperUpdate:  effectiveDevUpdate,
		PromptState:      capsule.ClonePromptState(effectiveNextPrompt),
		AddedAttachments: cloneSeenAttachments(effectiveAddedAtts),
		AttachmentRefs:   append([]PendingAttachmentRef(nil), effectiveAttRefs...),
		Tools:            append([]provider.ToolDecl(nil), req.Tools...),
		WorkingDir:       req.WorkingDir,
		ServiceTier:      req.ServiceTier,
		Shape:            req.Shape,
		HasAttachments:   hasAtt,
		CreatedAt:        nowUnix,
		UpdatedAt:        nowUnix,
	}
	s.mu.Lock()
	previousHot := s.hotCache
	previousPersisted := s.hotCachePersisted
	previousUnloaded := s.hotCacheUnloaded
	s.hotCache = activeHot
	s.hotCachePersisted = false
	s.hotCacheUnloaded = false
	s.mu.Unlock()

	_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateRunning})
	retryText := ""
	if stripAttachments {
		retryText = plainText
	}
	_ = bridge.EmitEvent(core.KindSessionTurnStart, TurnStartPayload{TurnID: actor.TurnID, Epoch: actor.Epoch,
		PendingTurnID:    req.retry.id,
		RetryText:        retryText,
		TurnSeq:          turnSeq,
		ModelID:          swOutcome.Target.ModelID,
		Effort:           swOutcome.Target.Effort,
		ClientMessageID:  strings.TrimSpace(req.ClientMessageID),
		Retry:            isRetry,
		StripAttachments: stripAttachments,
	})

	// Auto-title immediately on Turn 1 (or when still holding a placeholder title) so UI tabs/sidebar update without waiting for streaming to finish.
	if IsPlaceholderTitle(hdr.Title) {
		if immediateTitle := deriveSessionTitle(userParts); !IsPlaceholderTitle(immediateTitle) {
			if uErr := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
				if IsPlaceholderTitle(h.Title) {
					h.Title = immediateTitle
				}
			}); uErr == nil {
				if curHdr, hErr := s.publishCatalogHeader(); hErr == nil {
					_ = bridge.EmitEvent(core.KindSessionTitled, TitlePayload{Title: curHdr.Title})
				}
			}
		}
	}

	// 2. Build vendor-neutral provider.Request from sanitized active context (filtering absorbed app <prompt_update>s on native reassembly)
	// + optional developer update + new user message.
	prefixCheck, _ := s.mgr.cfg.Switcher.BackendOf(swOutcome.Target.ModelID)
	_, isAgentTarget := s.mgr.cfg.Switcher.AgentBackend(prefixCheck)
	outboundHistory := swOutcome.SanitizedMessages
	if !isAgentTarget && effectiveNextPrompt != nil && effectiveNextPrompt.OpeningAbsorbedContextLen > 0 {
		outboundHistory = filterAbsorbedPromptUpdates(swOutcome.SanitizedMessages, effectiveNextPrompt.OpeningAbsorbedContextLen)
	}
	userMsg := provider.Message{Role: provider.RoleUser, Parts: userParts}
	outboundMsgs := make([]provider.Message, 0, len(outboundHistory)+2)
	outboundMsgs = append(outboundMsgs, outboundHistory...)
	if strings.TrimSpace(effectiveDevUpdate) != "" {
		outboundMsgs = append(outboundMsgs, provider.Message{
			Role:  provider.RoleDeveloper,
			Parts: []provider.Part{{Kind: provider.PartText, Text: effectiveDevUpdate}},
		})
	}
	outboundMsgs = append(outboundMsgs, userMsg)

	provReq := provider.Request{
		ModelID:      swOutcome.Target.ModelID,
		Instructions: effectiveInstructions,
		Messages:     outboundMsgs,
		Tools:        req.Tools,
		Effort:       swOutcome.Target.Effort,
		SessionID:    string(s.sid),
		ServiceTier:  req.ServiceTier,
		WorkingDir:   req.WorkingDir,
		Shape:        req.Shape,
	}

	var agentOpts *provider.AgentTurnOptions
	if isAgentTarget && req.ResolvePrompt != nil {
		pct := usableWindowNumerator
		if req.AutoCompactPercent >= 50 && req.AutoCompactPercent <= 95 {
			pct = req.AutoCompactPercent
		}
		maxTok := ResolveWindowBudget(swOutcome.Target, req.Policy.UseLongContextThreshold, pct).Limit
		agentOpts = &provider.AgentTurnOptions{
			FreshInstructions:    swOutcome.ResolvedFreshInstructions,
			FreshUserParts:       cloneParts(swOutcome.ResolvedFreshUserParts),
			AbsorbedHistoryCount: len(outboundHistory),
			AttachmentRefs:       agentAttachmentRefs(effectiveAttRefs),
			MaxTurnBytes:         160 * 1024,
			MaxTurnTokens:        maxTok,
			EnforceBudget:        req.RejectOversizeUnconfirmed && !req.SkipCompaction,
		}
		if effectiveNextPrompt != nil && len(effectiveNextPrompt.SeenAttachments) > 0 {
			agentOpts.HistoryDigests = make(map[int]string, len(effectiveNextPrompt.SeenAttachments))
			for digest, entry := range effectiveNextPrompt.SeenAttachments {
				agentOpts.HistoryDigests[entry.ID] = digest
			}
		}
	}

	// 3. Stream from Switcher with strict JSON-encoded byte budget to prevent OOM and ErrRecordTooLarge deadlocks.
	hardCap := int(s.cap.HardShardCapBytes())
	maxRemaining := hardCap - userEncodedBytes - 64*1024
	outputBudget := MaxHotCacheBytes - userEncodedBytes - 64*1024
	if outputBudget < minHotOutputBudgetBytes {
		outputBudget = minHotOutputBudgetBytes
	}
	if maxRemaining > 0 && outputBudget > maxRemaining {
		outputBudget = maxRemaining
	}
	const maxACPToolPersistBytes = 12 * 1024
	type turnSegKind uint8
	const (
		segReason turnSegKind = iota
		segText
		segToolCall
		segACPProgress
	)
	type turnSegment struct {
		kind     turnSegKind
		size     int
		opaque   *provider.ReasoningOpaque
		toolCall *provider.ToolCall
		callID   string
	}

	// A segment keeps the byte count and item identity only. The raw stream belongs to the Step.
	// 时间线只保留字节长度和条目标识，正文唯一写入当前步骤。
	type streamItem struct {
		kind turnSegKind
		id   string
	}
	var (
		items            = make(map[streamItem]*turnSegment)
		toolCalls        []*provider.ToolCall
		acpProgressMap   = make(map[string]*provider.ToolProgress)
		timeline         []*turnSegment
		turnUsage        *provider.Usage
		incompleteReason string
		accumBytes       int
		hitMemoryCap     bool
		turnStarted      atomic.Bool
		startTimedOut    atomic.Bool
	)
	startTimeout := s.mgr.cfg.StartTimeout
	if startTimeout <= 0 {
		startTimeout = defaultTurnStartTimeout
	}
	var startTimer *time.Timer
	disarmStartTimer := func() {
		if turnStarted.CompareAndSwap(false, true) && startTimer != nil {
			startTimer.Stop()
		}
	}

	var run *TurnRun
	var intakeErr error
	// appendStream records chronological spans only after the storage port accepts the bytes.
	// appendStream 在存储端口接收字节后登记有序区间，不保留增量字符串。
	appendStream := func(key streamItem, delta string) error {
		chunk, written, capped := boundedJSONChunk(delta, outputBudget-accumBytes)
		if chunk != "" {
			n, err := run.appendDelta(turnCtx, chunk)
			if n > 0 {
				seg := items[key]
				if seg == nil || len(timeline) == 0 || timeline[len(timeline)-1] != seg {
					seg = &turnSegment{kind: key.kind}
					items[key] = seg
					timeline = append(timeline, seg)
				}
				seg.size += n
			}
			if err != nil {
				intakeErr = err
				return err
			}
			accumBytes += written
		}
		if capped {
			hitMemoryCap = true
			cancel()
			return context.Canceled
		}
		return nil
	}
	emitCB := func(d provider.ModelData) error {
		disarmStartTimer()
		if hitMemoryCap {
			return context.Canceled
		}
		if intakeErr != nil {
			return intakeErr
		}
		switch d.Kind {
		case provider.DataTextDelta, provider.DataReasonDelta, provider.DataTextDone, provider.DataReasonDone:
			key := streamItem{kind: segText, id: d.ItemID}
			deltaKind := provider.DataTextDelta
			if d.Kind == provider.DataReasonDelta || d.Kind == provider.DataReasonDone {
				key.kind = segReason
				deltaKind = provider.DataReasonDelta
			}
			if d.Kind == deltaKind {
				if err := appendStream(key, d.Text); err != nil {
					return err
				}
			} else {
				// A Done-only adapter still delivers its complete block exactly once as a UI delta.
				// 兼容只发送结束帧的适配器，为界面补发一次正文增量。
				if items[key] == nil && d.Text != "" {
					if err := appendStream(key, d.Text); err != nil {
						return err
					}
					if err := bridge.EmitModelData(provider.ModelData{Kind: deltaKind, ItemID: d.ItemID, Text: d.Text}); err != nil {
						return err
					}
				}
				d.Text = ""
				if d.Kind == provider.DataReasonDone && d.Reasoning != nil {
					seg := items[key]
					if seg == nil {
						seg = &turnSegment{kind: segReason}
						timeline = append(timeline, seg)
						items[key] = seg
					}
					cp := *d.Reasoning
					seg.opaque = &cp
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
					prevSize := jsonEncodedLen(entry.Name) + jsonEncodedLen(entry.Title) + jsonEncodedLen(string(entry.Input)) + jsonEncodedLen(entry.Output)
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
							if jsonEncodedLen(rawIn) > avail {
								rawIn = truncateStringByJSONLen(rawIn, avail)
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
							if jsonEncodedLen(rawOut) > avail {
								rawOut = truncateStringByJSONLen(rawOut, avail)
							}
							entry.Output = rawOut
						}
					}
					nextSize := jsonEncodedLen(entry.Name) + jsonEncodedLen(entry.Title) + jsonEncodedLen(string(entry.Input)) + jsonEncodedLen(entry.Output)
					if nextSize > prevSize {
						accumBytes += nextSize - prevSize
					}
				}
				if cid != "acp:plan" {
					s.mu.Lock()
					if s.inFlightTools != nil {
						switch st {
						case "completed", "done", "failed", "error", "cancelled", "canceled", "ok", "success", "succeeded", "rejected", "denied", "aborted":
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
				callBytes := jsonEncodedLen(cp.Name) + jsonEncodedLen(cp.Arguments)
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
		case provider.DataFinished:
			if d.Finish != nil {
				if norm := provider.NormalizeIncompleteReason(d.Finish.StopReason, d.Finish.Incomplete); norm != "" {
					incompleteReason = norm
				}
			}
		}
		return bridge.EmitModelData(d)
	}

	startTimer = time.AfterFunc(startTimeout, func() {
		if turnStarted.CompareAndSwap(false, true) {
			startTimedOut.Store(true)
			cancel()
		}
	})
	defer startTimer.Stop()

	prefix, _ := s.mgr.cfg.Switcher.BackendOf(provReq.ModelID)
	_, isAgent := s.mgr.cfg.Switcher.AgentBackend(prefix)
	var captured []provider.Part
	takeOutput := func() []provider.Part {
		var assistantParts []provider.Part
		var sizes []int
		for _, seg := range timeline {
			first := len(assistantParts)
			switch seg.kind {
			case segReason:
				if seg.size > 0 || seg.opaque != nil {
					assistantParts = append(assistantParts, provider.Part{
						Kind: provider.PartReasoning,
						Reasoning: &provider.ReasoningPart{

							Opaque: seg.opaque,
						},
					})
				}
			case segText:
				if seg.size > 0 {
					assistantParts = append(assistantParts, provider.Part{
						Kind: provider.PartText,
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
			for len(sizes) < len(assistantParts) {
				n := 0
				if len(sizes) == first {
					n = seg.size
				}
				sizes = append(sizes, n)
			}
		}
		if len(assistantParts) > 0 {
			run.partSizes = sizes
			captured = assistantParts
		}
		run.OutputPercent = 100 * accumBytes / max(outputBudget, 1)
		timeline = nil
		clear(items)
		accumBytes = 0
		return assistantParts
	}
	initial := outboundMsgs[len(outboundHistory):]
	run = &TurnRun{Host: s, Actor: actor, Turn: turnSeq, Request: provReq, Options: req, Target: swOutcome.Target, External: isAgent, Emit: emitter, Observe: emitCB, Take: takeOutput, Prompt: effectiveNextPrompt}
	run.store = s.mgr.cfg.Runner.NewStore(run)
	if run.store == nil {
		return ErrInvalidConfig
	}
	defer run.store.Abort()
	run.Stream = func(runCtx context.Context, request provider.Request, emit provider.EmitFunc) error {
		runCtx = provider.WithDeltaSink(runCtx)
		if !isAgent {
			return s.mgr.cfg.Switcher.Stream(runCtx, request, emit)
		}
		if agentOpts != nil {
			return s.mgr.cfg.Switcher.RunAgentWithOptions(runCtx, request, *agentOpts, emit, run.Interact)
		}
		return s.mgr.cfg.Switcher.RunAgent(runCtx, request, emit, run.Interact)
	}
	var streamErr error
	if p := req.resume; p != nil {
		run.History = p.History
		run.Refs = p.Refs
		run.NextTool = p.NextTool
	} else {
		streamErr = run.Record(turnCtx, initial)
	}
	if streamErr == nil && (req.resume == nil || !req.resume.Complete) {
		streamErr = s.mgr.cfg.Runner.Run(turnCtx, run)
	}
	if run.Prompt != nil {
		effectiveNextPrompt = run.Prompt
	}
	if run.Reason != "" && run.Reason != "done" && run.Reason != "yield" {
		incompleteReason = run.Reason
	}
	if isAgent {
		if errors.Is(streamErr, provider.ErrAgentTurnOversize) {
			startTimer.Stop()
			s.mu.Lock()
			if !s.deleted && s.hotCache == activeHot {
				s.hotCache = previousHot
				s.hotCachePersisted = previousPersisted
				s.hotCacheUnloaded = previousUnloaded
			}
			s.mu.Unlock()
			return fmt.Errorf("%w: %v", ErrTurnOversize, streamErr)
		}
	}

	startTimer.Stop()
	if intakeErr != nil {
		streamErr = intakeErr
	}
	if hitMemoryCap {
		streamErr = fmt.Errorf("turn output exceeded %d-byte memory cap and was truncated", MaxHotCacheBytes)
	} else if startTimedOut.Load() {
		secs := int(startTimeout.Round(time.Second) / time.Second)
		if secs < 1 {
			secs = 1
		}
		streamErr = fmt.Errorf("%w (%ds)", ErrTurnStartTimeout, secs)
	}

	// 4. Assemble assistant message in strict chronological order (preserving [steps -> narration -> steps -> final text] on session reopen).
	assistantParts := takeOutput()
	if len(assistantParts) == 0 && len(run.partSizes) > 0 {
		assistantParts = captured
	}

	s.mu.Lock()
	gracefulSteered := s.steeredThisTurn
	s.mu.Unlock()
	if streamErr != nil && !(gracefulSteered && !hitMemoryCap && !startTimedOut.Load() && errors.Is(streamErr, context.Canceled)) {
		if len(run.partSizes) > 0 {
			if err := run.store.Interrupted(capsule.Frame{TurnID: actor.TurnID, Epoch: actor.Epoch, Step: uint32(len(run.Refs)), PartSizes: run.partSizes}, assistantParts); err != nil {
				streamErr = errors.Join(streamErr, err)
			}
		}
		turnStatus := TurnStatusError
		if !hitMemoryCap && !startTimedOut.Load() && (errors.Is(streamErr, context.Canceled) || errors.Is(streamErr, context.DeadlineExceeded)) {
			turnStatus = TurnStatusCancelled
		}
		finalHot := cloneHotCache(activeHot)
		finalHot.Status = turnStatus
		code, safeReason := FailureDetail(streamErr)
		finalHot.ErrorText = safeReason
		continueID := ""
		if len(run.Refs) > 1 || run.NextTool > 0 || !run.AllowResume && len(assistantParts) > 0 {
			point := &RecoveryPoint{ID: rand.Text(), Actor: actor, Turn: turnSeq, Refs: run.Refs, History: run.History, NextTool: run.NextTool}
			point.Blocked = run.NextTool > countCalls(run.History) || isAgent && len(assistantParts) > 0
			finalHot.NeedsReview = point.Blocked
			finalHot.Recoverable = !point.Blocked
			if !point.Blocked {
				continueID = point.ID
			}
			s.mu.Lock()
			s.recovery = point
			s.mu.Unlock()
		}
		if turnStatus == TurnStatusCancelled {
			_ = s.Resources().EndTurn(turnCtx, actor)
		}
		finalHot.Truncated = hitMemoryCap
		finalHot.UpdatedAt = time.Now().Unix()
		if len(assistantParts) > 0 {
			finalHot.Assistant = &provider.Message{
				Role:  provider.RoleAssistant,
				Parts: assistantParts,
			}
		}

		// Single-writer ownership: skip hot_cache write if closeInternal already closed and persisted or deleted this session.
		s.mu.Lock()
		// If closeInternal wrote a user-only fallback snapshot before this turn finished streaming its assistant reply,
		// upgrade hot_cache.json with the full completed assistant response unless the session was deleted.
		shouldPersist := !s.deleted && (!s.hotCachePersisted || len(assistantParts) > 0)
		if shouldPersist {
			finalHot.pendingID = rand.Text()
			s.hotCache = finalHot
			s.hotCachePersisted = true
			s.hotCacheUnloaded = false
		}
		s.mu.Unlock()
		if shouldPersist {
			_ = s.persistHotCacheAtomic(finalHot)
		}

		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{
			Code: code, Message: safeReason, ContinueID: continueID, NeedsReview: finalHot.NeedsReview,
			ClientMessageID: clientMsgID,
			PendingTurnID:   finalHot.pendingID,
		})
		return streamErr
	}

	if gracefulSteered {
		if len(assistantParts) == 0 {
			assistantParts = captured
		}
		paired := map[string]bool{}
		for _, part := range assistantParts {
			if part.ToolResult != nil {
				paired[part.ToolResult.CallID] = true
			}
		}
		for _, part := range assistantParts {
			if c := part.ToolCall; c != nil && !paired[c.ID] {
				assistantParts = append(assistantParts, provider.Part{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{CallID: c.ID, Name: c.Name, IsError: true, Output: "(interrupted by user steer)"}})
			}
		}
	}
	if len(run.Refs) == 1 && len(assistantParts) > 0 {
		for len(run.partSizes) < len(assistantParts) {
			run.partSizes = append(run.partSizes, 0)
		}
		if err := run.Record(context.WithoutCancel(ctx), []provider.Message{{Role: provider.RoleAssistant, Parts: assistantParts}}); err != nil {
			return err
		}
	}
	turnMsgs := run.History

	leaveCommit := s.enterCommitPhase()
	defer leaveCommit()

	commitCtx := context.WithoutCancel(ctx)
	var toolStates map[string]string
	if len(toolCalls) == 0 && len(acpProgressMap) != 0 {
		toolStates = map[string]string{}
		for id, p := range acpProgressMap {
			status := "unknown"
			switch strings.ToLower(strings.TrimSpace(p.Status)) {
			case "completed", "done", "ok", "success", "succeeded":
				status = "ok"
			case "failed", "error", "denied", "rejected":
				status = "failed"
			case "cancelled", "canceled", "aborted":
				status = "cancelled"
			case "timeout":
				status = "timeout"
			}
			toolStates[id] = status
		}
	}
	turnRec := capsule.TurnRecord{
		Commit:           &capsule.Frame{Version: 2, Kind: capsule.TurnEnd, TurnID: actor.TurnID, Epoch: actor.Epoch, References: run.Refs},
		ToolStates:       toolStates,
		TurnSeq:          turnSeq,
		ModelID:          swOutcome.Target.ModelID,
		Effort:           swOutcome.Target.Effort,
		Status:           TurnStatusCompleted,
		IncompleteReason: incompleteReason,
		Messages:         turnMsgs,
		ContextMessages:  capsule.BuildActiveContextMessages(turnMsgs),
		// Only an explicit selection or a validated target change owns the display fields.
		// 仅允许显式选择或已通过校验的目标切换写入展示字段。
		PreserveHeaderModel: true,
		Usage:               turnUsage,
		CreatedAt:           nowUnix,
	}
	var ptr capsule.ShardPointer
	var rolled bool
	var commitErr error
	if run.View.Compacted {
		commitErr = s.commitBoundStep(commitCtx, run.View, turnRec, emitter)
	} else {
		ptr, rolled, commitErr = s.cap.AppendTurn(commitCtx, turnRec)
	}
	if commitErr != nil {
		if ended, err := s.cap.HasTurnEnd(actor.TurnID); err == nil && ended {
			_ = s.Resources().EndTurn(commitCtx, actor)
			s.mu.Lock()
			s.hotCache = nil
			s.recovery = nil
			s.mu.Unlock()
			_ = s.clearHotCacheFile()
			return commitErr
		}
		point := &RecoveryPoint{ID: rand.Text(), Actor: actor, Turn: turnSeq, Refs: run.Refs, History: run.History, NextTool: run.NextTool, Complete: true}
		s.mu.Lock()
		s.recovery = point
		s.mu.Unlock()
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
		s.mu.Lock()
		// If closeInternal wrote a user-only fallback snapshot before this turn finished streaming its assistant reply,
		// upgrade hot_cache.json with the full completed assistant response unless the session was deleted.
		shouldPersist := !s.deleted && (!s.hotCachePersisted || len(assistantParts) > 0)
		if shouldPersist {
			finalHot.pendingID = rand.Text()
			s.hotCache = finalHot
			s.hotCachePersisted = true
			s.hotCacheUnloaded = false
		}
		s.mu.Unlock()
		if shouldPersist {
			_ = s.persistHotCacheAtomic(finalHot)
		}
		_ = bridge.EmitEvent(core.KindSystemError, ErrorPayload{
			Message: commitErr.Error(), ContinueID: point.ID,
			ClientMessageID: clientMsgID,
			PendingTurnID:   finalHot.pendingID,
		})
		return commitErr
	}
	if rolled {
		_ = bridge.EmitEvent(core.KindCapsuleShardRolled, ShardRolledPayload{NewShardNo: ptr.ShardNo + 1})
	}
	// ContextMessages are already written compact and immutable at AppendTurn time (preserving byte-identical
	// HTTP Prompt Cache prefixes without mutating prior turns on every turn).

	// Update cumulative TokenLedger, clear HotCache, and remove hot_cache.json after durable Capsule sink.
	var ledgerJSON string
	s.mu.Lock()
	s.recovery = nil
	if raw, mErr := json.Marshal(s.ledger); mErr == nil {
		ledgerJSON = string(raw)
	}
	s.hotCache = nil
	s.hotCachePersisted = false
	s.hotCacheUnloaded = false
	s.mu.Unlock()
	_ = s.clearHotCacheFile()
	_ = s.cleanRuntime(commitCtx, false)

	autoTitle := ""
	if uErr := s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		if ledgerJSON != "" {
			h.UsageLedgerJSON = ledgerJSON
		}
		if effectiveNextPrompt != nil {
			h.PromptState = capsule.ClonePromptState(effectiveNextPrompt)
		}
		if IsPlaceholderTitle(h.Title) {
			autoTitle = deriveSessionTitle(userParts)
			h.Title = autoTitle
		}
	}); uErr != nil {
		return uErr
	}

	updatedHdr, hErr := s.publishCatalogHeader()
	if hErr != nil {
		return hErr
	}
	if autoTitle != "" {
		_ = bridge.EmitEvent(core.KindSessionTitled, TitlePayload{Title: autoTitle})
	}
	if e := s.Resources().EndTurn(commitCtx, actor); e != nil {
		return e
	}
	if s.cap.SyncReady() {
		s.mgr.sync.OnTurnCommitted(commitCtx, s.sid, updatedHdr.ActiveShard)
	}
	s.mgr.sync.OnCatalogChanged(commitCtx, s.sid)

	_ = bridge.EmitEvent(core.KindSessionTurnDone, TurnDonePayload{
		TurnSeq:          turnSeq,
		Pointer:          ptr,
		Usage:            turnUsage,
		IncompleteReason: incompleteReason,
	})
	return nil
}

// isAppPromptUpdateMessage reports whether msg is a harness-emitted RoleDeveloper <prompt_update> message (never matching RoleUser prose).
// isAppPromptUpdateMessage 判断消息是否为应用自身发出的 RoleDeveloper <prompt_update> 更新块（绝不误伤用户正文与其他开发者消息）。
func isAppPromptUpdateMessage(msg provider.Message) bool {
	if msg.Role != provider.RoleDeveloper {
		return false
	}
	var sb strings.Builder
	for _, p := range msg.Parts {
		if p.Kind == provider.PartText {
			sb.WriteString(p.Text)
		}
	}
	trimmed := strings.TrimSpace(sb.String())
	return strings.HasPrefix(trimmed, "<prompt_update>") || strings.HasPrefix(trimmed, "<prompt_update ")
}

// filterAbsorbedPromptUpdates drops RoleDeveloper <prompt_update> messages strictly before absorbedLen so a freshly reassembled
// opening block is never overridden by stale pre-reassembly updates while keeping current_context.jsonl and cold shards untouched.
// filterAbsorbedPromptUpdates 仅过滤早于开场块重组吸收边界 absorbedLen 的旧应用更新块，既避免旧规则覆盖新开场块又不破坏落盘原文。
func filterAbsorbedPromptUpdates(msgs []provider.Message, absorbedLen int) []provider.Message {
	if absorbedLen <= 0 || len(msgs) == 0 {
		return msgs
	}
	limit := absorbedLen
	if limit > len(msgs) {
		limit = len(msgs)
	}
	filtered := make([]provider.Message, 0, len(msgs))
	for i, m := range msgs {
		if i < limit && isAppPromptUpdateMessage(m) {
			continue
		}
		filtered = append(filtered, m)
	}
	return filtered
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

//endregion -----------------------------------------------------------------
