/*
    WITTYCODE APPLICATION

	Session Steer safe-point handoff, Cancel, and active in-flight turn snapshots

    File    : core/session/steer.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 03:35
	Note	: Pure Go layer 2 session runtime; split cleanly from session.go per docs/go_style_guide.md.
*/

package session

import (
	"time"

	"wittycode/core/capsule"
)

// region Steer & Cancellation ----------------------------------------------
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
	if s.state == StateCompacting || s.steerCancelFn == nil {
		return false, ErrSessionBusy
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
