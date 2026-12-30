/*
    WITTYCODE APPLICATION

	Session FIFO Steer queue, race-safe Cancel with unsent ID reporting, and active in-flight turn snapshots

    File    : core/session/steer.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/23 - 11:20
	Note	: Pure Go layer 2 session runtime; split cleanly from session.go per docs/go_style_guide.md.
*/

package session

import (
	"context"
	"errors"
	"strings"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
)

// region Steer & Cancellation ----------------------------------------------

// isCancelledSteerLocked reports whether clientMsgID was already cancelled by Cancel; caller must hold s.mu.
// isCancelledSteerLocked 检查指定前端消息 ID 是否已被 Cancel 标记为取消；调用方必须持有 s.mu。
func (s *Session) isCancelledSteerLocked(clientMsgID string) bool {
	id := strings.TrimSpace(clientMsgID)
	if id == "" || len(s.cancelledSteerIDs) == 0 {
		return false
	}
	_, ok := s.cancelledSteerIDs[id]
	return ok
}

// IsCancelledSteer reports whether clientMsgID was recorded as cancelled by an earlier Cancel call.
// IsCancelledSteer 判断延迟到达的引导消息 ID 是否已被先前的 Cancel 取消（防止误转为普通 Send）。
func (s *Session) IsCancelledSteer(clientMsgID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isCancelledSteerLocked(clientMsgID)
}

// Cancel aborts any currently executing turn in this session immediately, drains all unstarted steers
// (including any handed-off steer not yet started and any pendingClientIDs still in transit), and returns
// the ordered list of unsent ClientMessageIDs.
// Cancel 立即中止当前执行中的回合，清空全部未开跑的引导队列（含已取出尚未启动与在途延迟到达的 ID），并按排队顺序返回未开跑的 ClientMessageID 列表。
func (s *Session) Cancel(pendingClientIDs ...string) []string {
	s.mu.Lock()
	cancel := s.cancelTurn
	if s.cancelledSteerIDs == nil {
		s.cancelledSteerIDs = make(map[string]struct{})
	}
	seen := make(map[string]struct{})
	var unsent []string
	recordUnsent := func(rawID string) {
		id := strings.TrimSpace(rawID)
		if id == "" {
			return
		}
		if _, dup := seen[id]; dup || s.isCancelledSteerLocked(id) {
			return
		}
		seen[id] = struct{}{}
		s.cancelledSteerIDs[id] = struct{}{}
		unsent = append(unsent, id)
	}
	if d := s.dispatch; d != nil {
		d.stopped = true
		recordUnsent(d.steerID)
	}
	// 1. Capture any steer popped by TakePendingSteer that has not yet entered executeTurn.
	if s.handedOffSteer != nil {
		recordUnsent(s.handedOffSteer.req.ClientMessageID)
		s.handedOffSteer = nil
		s.handedOffAborted = true
	}
	// 2. Capture all queued steers in FIFO order.
	for _, item := range s.guidance {
		recordUnsent(item.ClientMessageID)
	}
	s.guidance = nil
	s.accepting = false
	for _, item := range s.pendingSteers {
		recordUnsent(item.req.ClientMessageID)
	}
	s.pendingSteers = nil
	// 3. Record any frontend-known steeringPending IDs still in transit (unless already started).
	for _, rawID := range pendingClientIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if id == s.activeClientMsgID {
			continue
		}
		if _, started := s.startedClientMsgIDs[id]; started {
			continue
		}
		recordUnsent(id)
	}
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
	return unsent
}

// DiscardPendingSteers clears any queued or handed-off steers (used when shutting down or closing a session) and returns their IDs.
// DiscardPendingSteers 在会话关闭等不可恢复路径上清空残留排队引导，确保外层循环退出时队列严格为空。
func (s *Session) DiscardPendingSteers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	if s.handedOffSteer != nil {
		if id := strings.TrimSpace(s.handedOffSteer.req.ClientMessageID); id != "" {
			ids = append(ids, id)
		}
		s.handedOffSteer = nil
		s.handedOffAborted = true
	}
	for _, item := range s.guidance {
		ids = append(ids, item.ClientMessageID)
	}
	s.guidance = nil
	s.accepting = false
	for _, item := range s.pendingSteers {
		if id := strings.TrimSpace(item.req.ClientMessageID); id != "" {
			ids = append(ids, id)
		}
	}
	s.pendingSteers = nil
	return ids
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

// Steer appends a follow-up user instruction to the session's FIFO steer queue to run cleanly after the active turn.
// Returns queued=false when the session is already idle so the caller can dispatch immediately via Send.
// Subsequent steers never interrupt an already-running steer turn; they execute strictly in FIFO order.
// Steer 将用户引导按先进先出追加入队列：普通回合在子步安全点让位，已在执行的引导回合不被后续引导打断；空闲时返回 queued=false 供调用方直发。
func (s *Session) Steer(req SendRequest, target *SwitchTarget) (bool, error) {
	if userParts := buildUserParts(req); len(userParts) > 0 {
		if _, err := s.validateUserMessageSize(userParts); err != nil {
			return false, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.Intent == GuideTurn {
		if target != nil {
			req.Target = target
		}
		return s.guideLocked(req)
	}
	if req.Intent == QueueTurn && s.state == StateRunning {
		if s.isCancelledSteerLocked(req.ClientMessageID) {
			return false, ErrSteerCancelled
		}
		s.pendingSteers = append(s.pendingSteers, queuedSteer{req: req, target: target})
		return true, nil
	}
	return s.enqueueLocked(req, target)
}

// enqueueLocked treats cleanup and handoff as part of the same running FIFO.
// enqueueLocked 将回合清理及交接窗口视为同一个活跃调度队列。
func (s *Session) enqueueLocked(req SendRequest, target *SwitchTarget) (bool, error) {
	if s.isCancelledSteerLocked(req.ClientMessageID) {
		return false, ErrSteerCancelled
	}
	if s.state == StateClosed {
		return false, ErrSessionClosed
	}
	if d := s.dispatch; d != nil && (d.compact || d.stopped) {
		return false, ErrSessionBusy
	}
	if s.state == StateIdle && s.dispatch == nil && s.handedOffSteer == nil && len(s.pendingSteers) == 0 {
		return false, nil
	}
	if s.pausedLocked() && s.state == StateIdle {
		return false, ErrSessionBusy
	}
	if s.state == StateCompacting || (s.state != StateIdle && s.steerCancelFn == nil) {
		return false, ErrSessionBusy
	}
	var targetCopy *SwitchTarget
	if target != nil {
		tCopy := *target
		targetCopy = &tCopy
	}
	s.pendingSteers = append(s.pendingSteers, queuedSteer{req: req, target: targetCopy})
	// Do not interrupt an already-running steer turn with a later steer: let each steer complete in order.
	if s.state == StateIdle || s.runningSteerTurn {
		return true, nil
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

// TakePendingSteer pops and returns the oldest FIFO-queued steer request and optional model switch target.
// Records the popped item as handed-off until SendPendingSteer starts or Cancel aborts it, eliminating stop-window leaks.
// TakePendingSteer 按先进先出弹出队首引导请求与目标模型，并在其正式开跑前登记在途交接状态以封堵停止竞态窗口。
func (s *Session) TakePendingSteer() (SendRequest, *SwitchTarget, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dispatch != nil || s.pausedLocked() {
		return SendRequest{}, nil, false
	}
	return s.takeLocked()
}

// takeLocked issues a single-use handoff tied to this exact FIFO item.
// takeLocked 为这一条队首消息签发一次性交接序号。
func (s *Session) takeLocked() (SendRequest, *SwitchTarget, bool) {
	if len(s.pendingSteers) == 0 || s.handedOffSteer != nil {
		return SendRequest{}, nil, false
	}
	head := s.pendingSteers[0]
	s.pendingSteers = s.pendingSteers[1:]
	if len(s.pendingSteers) == 0 {
		s.pendingSteers = nil
	}
	s.handoffSeq++
	head.req.handoff = s.handoffSeq
	cp := head
	s.handedOffSteer = &cp
	s.handedOffAborted = false
	return head.req, head.target, true
}

// PushFrontPendingSteer returns a popped steer to the front of the FIFO queue without triggering a safe-point interrupt
// when a concurrent ErrSessionBusy occurred. Returns true if requeued behind an active turn, or false if the session is
// already idle/closed/cancelled (caller should retry immediately if idle, or stop if cancelled/closed).
// PushFrontPendingSteer 在撞上 ErrSessionBusy 时将已取出的引导无副作用地放回队首由在途回合接管，若此时会话已空闲或已取消则返回 false。
func (s *Session) PushFrontPendingSteer(req SendRequest, target *SwitchTarget) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handedOffSteer == nil || req.handoff != s.handedOffSteer.req.handoff {
		return false
	}
	if s.handedOffAborted || s.isCancelledSteerLocked(req.ClientMessageID) || s.state == StateClosed {
		s.handedOffSteer = nil
		return false
	}
	s.handedOffSteer = nil
	if s.state == StateIdle {
		return false
	}
	var targetCopy *SwitchTarget
	if target != nil {
		tCopy := *target
		targetCopy = &tCopy
	}
	s.pendingSteers = append([]queuedSteer{{req: req, target: targetCopy}}, s.pendingSteers...)
	return true
}

// SendPendingSteer executes a steer popped via TakePendingSteer, atomically aborting if Cancel ran during the handoff window.
// SendPendingSteer 执行经 TakePendingSteer 取出的引导回合；若在取出至开跑窗口内发生 Cancel 则原子放弃且绝不调用模型。
func (s *Session) SendPendingSteer(ctx context.Context, req SendRequest, emitter core.DataEmitter) error {
	if ctx == nil {
		ctx = context.Background()
	}
	err := s.executeTurn(ctx, req, emitter, false, true, false)
	if err != nil && !errors.Is(err, ErrSessionBusy) {
		// Rejecting a preflight must not keep the remaining FIFO stranded.
		// 交接请求在预检失败后必须让出资格，避免其余消息失去执行者。
		s.mu.Lock()
		if s.handedOffSteer != nil && req.handoff == s.handedOffSteer.req.handoff {
			s.handedOffSteer = nil
		}
		s.mu.Unlock()
	}
	return err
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

//endregion -----------------------------------------------------------------
