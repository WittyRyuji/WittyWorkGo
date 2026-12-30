package session

import (
	"context"
	"strings"
)

// dispatchKey binds a desktop loop to one reservation without changing the RPC surface.
// dispatchKey 将桌面调度循环绑定至一次预留，不改变 RPC 接口。
type dispatchKey struct{}

// dispatch is accessed only under Session.mu. Its identity fences retired loops.
// dispatch 仅在会话锁内访问，凭实例身份隔离已经退出的调度者。
type dispatch struct {
	compact bool
	started bool
	stopped bool
	steerID string
}

// Admit atomically reserves a runner or appends a steer to the current FIFO.
// Admit 在同一个临界区预留执行者或将引导追加至现有队列。
func (s *Session) Admit(ctx context.Context, steer *SendRequest, compact bool) (context.Context, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateClosed {
		return ctx, false, ErrSessionClosed
	}
	if steer != nil {
		if steer.Intent == GuideTurn {
			queued, e := s.guideLocked(*steer)
			return ctx, queued, e
		}
		if s.isCancelledSteerLocked(steer.ClientMessageID) {
			return ctx, false, ErrSteerCancelled
		}
		if s.dispatch != nil || s.state != StateIdle || s.handedOffSteer != nil || len(s.pendingSteers) > 0 {
			if steer.Intent == QueueTurn {
				s.pendingSteers = append(s.pendingSteers, queuedSteer{req: *steer, target: steer.Target})
				return ctx, true, nil
			}
			queued, err := s.enqueueLocked(*steer, steer.Target)
			return ctx, queued, err
		}
	}
	if s.state != StateIdle || s.dispatch != nil || s.handedOffSteer != nil ||
		(len(s.pendingSteers) > 0 && !(compact && s.pausedLocked())) {
		return ctx, false, ErrSessionBusy
	}
	d := &dispatch{compact: compact}
	if steer != nil {
		d.steerID = strings.TrimSpace(steer.ClientMessageID)
	}
	s.dispatch = d
	s.latestDispatch = d
	return context.WithValue(ctx, dispatchKey{}, d), false, nil
}

// pausedLocked keeps the FIFO intact while a saved compaction awaits explicit recovery.
// pausedLocked 在压缩断点等待显式恢复期间保留引导队列。
func (s *Session) pausedLocked() bool { return s.progress != nil && s.progress.Phase == "paused" }

// startLocked claims a reserved or direct slot. A stale context cannot reenter an idle session.
// startLocked 占用预留或直连槽位，禁止旧上下文重新进入空闲会话。
func (s *Session) startLocked(ctx context.Context, compact, handoff bool) error {
	d, _ := ctx.Value(dispatchKey{}).(*dispatch)
	if d != s.dispatch || s.state != StateIdle {
		return ErrSessionBusy
	}
	if d != nil {
		if d.stopped {
			return context.Canceled
		}
		if !handoff && (d.started || d.compact != compact) {
			return ErrSessionBusy
		}
		d.started = true
		d.compact = false
		d.steerID = ""
	} else if !handoff && (s.handedOffSteer != nil || len(s.pendingSteers) > 0 && !(compact && s.pausedLocked())) {
		return ErrSessionBusy
	}
	return nil
}

// NextDispatch transfers the head or retires the runner atomically with the empty test.
// NextDispatch 将取队首或退出调度与判空合并，防止已接收消息失去执行者。
func (s *Session) NextDispatch(ctx context.Context) (SendRequest, *SwitchTarget, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := ctx.Value(dispatchKey{}).(*dispatch)
	if d != s.dispatch || s.state != StateIdle && s.state != StateClosed || s.handedOffSteer != nil {
		return SendRequest{}, nil, false
	}
	if s.state == StateIdle && !s.pausedLocked() && (d == nil || !d.stopped) {
		if req, target, ok := s.takeLocked(); ok {
			return req, target, true
		}
	}
	s.dispatch = nil
	return SendRequest{}, nil, false
}

// CurrentDispatch checks the identity before projecting a terminal desktop state.
// CurrentDispatch 在投影桌面终态前核实调度代次。
func (s *Session) CurrentDispatch(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := ctx.Value(dispatchKey{}).(*dispatch)
	return d == s.latestDispatch
}

// guideLocked fences a directed input to this turn. An explicit model change yields to a queued successor.
// guideLocked 将引导绑定到当前回合，显式换模时让位给排队的后继任务。
func (s *Session) guideLocked(req SendRequest) (bool, error) {
	if !s.accepting || s.liveActor.TurnID == "" || req.TargetTurn != s.liveActor.TurnID || s.isCancelledSteerLocked(req.ClientMessageID) {
		return false, ErrSteerCancelled
	}
	if req.Target != nil && req.Target.ModelID != "" && s.hotCache != nil && req.Target.ModelID != s.hotCache.ModelID {
		req.Intent = QueueTurn
		s.accepting = false
		s.pendingSteers = append(s.pendingSteers, queuedSteer{req: req, target: req.Target})
		return true, nil
	}
	if req.ClientMessageID != "" {
		if _, started := s.startedClientMsgIDs[req.ClientMessageID]; started {
			return false, ErrSteerCancelled
		}
		for _, item := range s.guidance {
			if item.ClientMessageID == req.ClientMessageID {
				return true, nil
			}
		}
	}
	s.guidance = append(s.guidance, req)
	return true, nil
}
