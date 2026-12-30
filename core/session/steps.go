// Tool-step boundaries for the session owner and the future harness loop.
// 会话所有者在完整工具步骤边界上调用，供后续工具循环接入。
package session

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// StepRequest supplies the full uncommitted turn, never just the last tool output.
// StepRequest 传入未提交的完整回合，包含最初用户原文。
type StepRequest struct {
	TurnID      string
	Messages    []provider.Message
	Target      SwitchTarget
	Policy      ContextPolicy
	CompactAt   int
	Disabled    bool
	FixedTokens int
	Summarizer  capsule.Summarizer
}

// StepView is the next model input and the first step that has not run yet.
// StepView 指向下一次模型输入和首个尚未执行的步骤。
type StepView struct {
	Messages     []provider.Message
	NextStep     int
	Compacted    bool
	job          string
	turnID       string
	source, turn [32]byte
	projected    [32]byte
	generation   uint64
	count        int
}

// PrepareStep stages a projection without committing or replaying any tool call.
// PrepareStep 生成下一步工作副本，不提交热回合，也不重跑任何工具。
func (s *Session) PrepareStep(ctx context.Context, r StepRequest, emitter core.DataEmitter) (StepView, error) {
	var view StepView
	if r.TurnID == "" || r.FixedTokens < 0 || len(r.Messages) == 0 || r.Messages[0].Role != provider.RoleUser {
		return view, ErrInvalidConfig
	}
	for i, m := range r.Messages {
		if i != 0 && m.Role == provider.RoleUser {
			return view, ErrInvalidConfig
		}
		if m.Role == provider.RoleAssistant {
			view.NextStep++
		}
	}
	view.NextStep++
	if _, err := capsule.StepEnds(r.Messages); err != nil {
		return view, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	if s.state != StateIdle || s.dispatch != nil || s.handedOffSteer != nil || len(s.pendingSteers) > 0 {
		s.mu.Unlock()
		return view, ErrSessionBusy
	}
	done := make(chan struct{})
	s.state = StateCompacting
	s.cancelTurn = cancel
	s.turnDone = done
	if r.Target.ModelID == "" {
		r.Target = s.activeModel
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.state != StateClosed {
			s.state = StateIdle
		}
		s.cancelTurn = nil
		s.turnDone = nil
		s.mu.Unlock()
		close(done)
	}()
	return s.prepareBoundStep(ctx, r, emitter, view)
}

// prepareBoundStep runs inside the existing reservation and never changes cancellation ownership.
// prepareBoundStep 复用当前回合预留，不改变取消权或完成通知。
func (s *Session) prepareBoundStep(ctx context.Context, r StepRequest, emitter core.DataEmitter, view StepView) (StepView, error) {
	if r.Target.ModelID == "" || r.Target.ModelID == "Fusion" {
		return view, ErrNoModelSelected
	}
	if err := ctx.Err(); err != nil {
		return view, err
	}
	header, err := s.cap.Header()
	if err != nil {
		return view, err
	}
	source, err := s.cap.Messages()
	if err != nil {
		return view, err
	}
	view.generation = s.modelGeneration()
	view.turnID = r.TurnID
	view.source = capsule.MessageDigest(source)
	view.count = len(r.Messages)
	view.turn = capsule.MessageDigest(r.Messages)
	b := ResolveWindowBudget(r.Target, r.Policy.UseLongContextThreshold, r.CompactAt)
	combined := slices.Concat(source, r.Messages)
	cp := s.loadCheckpoint()
	if cp.Phase == "staged" && cp.TurnID == r.TurnID && cp.ModelID == r.Target.ModelID && cp.Budget == b && cp.Base == view.source &&
		len(cp.Live) <= len(r.Messages) && len(cp.Candidate) > 0 && capsule.MessageDigest(cp.Live) == capsule.MessageDigest(r.Messages[:len(cp.Live)]) {
		combined = slices.Concat(cp.Candidate, r.Messages[len(cp.Live):])
		view.job = cp.JobID
		view.Compacted = true
	}
	projected := r.Policy.projection(combined, header.PromptState, true)
	view.Messages = projected.Messages
	view.projected = capsule.MessageDigest(view.Messages)
	if projected.EstimatedTokens+r.FixedTokens <= b.Limit {
		return view, nil
	}
	if r.Disabled {
		return StepView{}, ErrTurnOversize
	}
	plan, err := planContext(source, projected.Messages, r.Target, b, r.Policy, r.FixedTokens, true)
	if err != nil {
		return StepView{}, err
	}
	if len(plan.older) == 0 {
		return StepView{}, errors.New("no complete step to summarize")
	}
	plan.live = r.Messages
	plan.turnID = r.TurnID
	bridge := NewStreamBridge(s.sid, s.seq, emitter)
	_ = bridge.EmitEvent(core.KindCapsuleCompactStart, CompactPayload{ModelID: r.Target.ModelID, TokensBefore: projected.EstimatedTokens})
	defer s.pauseOnFailure(bridge)
	next, err := s.summarize(ctx, &plan, r.Summarizer, bridge)
	if err != nil {
		return StepView{}, err
	}
	if len(next) == 0 || capsule.EstimateMessagesTokens(next) >= projected.EstimatedTokens {
		return StepView{}, ErrTurnOversize
	}
	cp = s.loadCheckpoint()
	if cp.JobID != plan.job {
		return StepView{}, errors.New("checkpoint no longer belongs to this turn")
	}
	cp.Phase = "staged"
	cp.Candidate = next
	cp.StepEnd = view.NextStep - 1
	if err = s.checkpoint(cp); err != nil {
		return StepView{}, err
	}
	view.Messages = next
	view.projected = capsule.MessageDigest(next)
	view.Compacted = true
	view.job = cp.JobID
	s.publishCompact(bridge, CompactProgress{Phase: "staged", JobID: cp.JobID, Completed: cp.Completed, EstimatedTotal: max(cp.Completed, cp.EstimatedTotal), Resumable: true})
	return view, nil
}

// CommitStepTurn archives the original once and records the exact projected suffix.
// CommitStepTurn 只在回合闭合后记录原始回合与对应的完整保留段。
func (s *Session) CommitStepTurn(ctx context.Context, v StepView, turn capsule.TurnRecord, emitter core.DataEmitter) error {
	if v.turnID == "" || v.generation != s.modelGeneration() || capsule.MessageDigest(v.Messages) != v.projected || v.Compacted != (v.job != "") || v.count > len(turn.Messages) || capsule.MessageDigest(turn.Messages[:v.count]) != v.turn {
		return ErrInvalidConfig
	}
	if _, err := capsule.StepEnds(turn.Messages); err != nil {
		return err
	}
	s.mu.Lock()
	if s.state != StateIdle || s.dispatch != nil || s.handedOffSteer != nil || len(s.pendingSteers) > 0 {
		s.mu.Unlock()
		return ErrSessionBusy
	}
	s.state = StateCompacting
	s.mu.Unlock()
	defer s.setState(StateIdle)
	leave := s.enterCommitPhase()
	defer leave()
	return s.commitBoundStep(ctx, v, turn, emitter)
}

// commitBoundStep publishes a staged snapshot while the caller owns the turn slot.
// commitBoundStep 在调用方持有回合槽时发布已暂存的上下文。
func (s *Session) commitBoundStep(ctx context.Context, v StepView, turn capsule.TurnRecord, emitter core.DataEmitter) error {
	if v.generation != s.modelGeneration() || v.count > len(turn.Messages) || capsule.MessageDigest(turn.Messages[:v.count]) != v.turn {
		return ErrInvalidConfig
	}
	src, err := s.cap.Messages()
	if err != nil {
		return err
	}
	if capsule.MessageDigest(src) != v.source {
		return errors.New("stale step source")
	}
	hdr, err := s.cap.Header()
	if err != nil {
		return err
	}
	if turn.TurnSeq != 0 && turn.TurnSeq != hdr.LastTurnSeq+1 {
		return ErrInvalidConfig
	}
	turn.TurnSeq = hdr.LastTurnSeq + 1
	turn.ContextMessages = capsule.TurnContext(turn)
	cp := s.loadCheckpoint()
	if v.Compacted {
		if cp.TurnID != v.turnID || cp.JobID != v.job || cp.Phase != "staged" {
			return ErrInvalidConfig
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		cp.Phase = "finalizing"
		cp.TurnSeq = turn.TurnSeq
		cp.Candidate = slices.Concat(v.Messages, turn.ContextMessages[v.count:])
		cp.Base = capsule.MessageDigest(slices.Concat(src, turn.ContextMessages))
		cp.Live = turn.Messages
		if err := s.checkpoint(cp); err != nil {
			return err
		}
	}
	_, _, err = s.cap.AppendTurn(ctx, turn)
	if err != nil {
		return err
	}
	if v.Compacted {
		if err = s.finishStepSnapshot(context.WithoutCancel(ctx), cp, NewStreamBridge(s.sid, s.seq, emitter)); err != nil {
			return err
		}
	}
	_ = s.cleanRuntime(ctx, false)
	return nil
}

// finishStepSnapshot can recover an interrupted publication from a durable turn.
// finishStepSnapshot 仅从已落盘原始回合恢复中断的快照发布。
func (s *Session) finishStepSnapshot(ctx context.Context, cp compactCheckpoint, bridge *StreamBridge) error {
	src, err := s.cap.Messages()
	if err != nil {
		return err
	}
	if capsule.MessageDigest(src) == capsule.MessageDigest(cp.Candidate) {
		s.finishCheckpoint(cp.JobID)
		return nil
	}
	hdr, err := s.cap.Header()
	if err != nil {
		return err
	}
	if hdr.LastTurnSeq != cp.TurnSeq || capsule.MessageDigest(src) != cp.Base {
		return fmt.Errorf("stale turn snapshot %d", cp.TurnSeq)
	}
	p := compactPlan{job: cp.JobID, step: cp.StepEnd, source: src, target: SwitchTarget{ModelID: cp.ModelID, Effort: cp.Effort}, budget: cp.Budget}
	if _, err = s.commitPlan(ctx, p, cp.Candidate, bridge); err != nil {
		return err
	}
	return nil
}

// PendingStep returns a detached copy for explicit recovery without resuming execution.
// PendingStep 提供断点的独立副本，读取不启动工具或网络请求。
func (s *Session) PendingStep() (string, []provider.Message) {
	cp := s.loadCheckpoint()
	return cp.TurnID, cp.Live
}

// restoreCompaction publishes only locally recoverable state and never starts a model.
// restoreCompaction 重开时只恢复本机进度，不自动启动模型。
func (s *Session) restoreCompaction(ctx context.Context) {
	cp := s.loadCheckpoint()
	if cp.JobID == "" {
		return
	}
	if last, ok := s.cap.LastCompaction(); ok && last.CommitID == cp.JobID {
		s.finishCheckpoint(cp.JobID)
		return
	}
	if cp.Phase == "finalizing" && len(cp.Candidate) > 0 {
		if s.finishStepSnapshot(ctx, cp, nil) == nil {
			return
		}
	}
	s.progress = &CompactProgress{JobID: cp.JobID, Phase: "paused", Completed: cp.Completed, EstimatedTotal: max(cp.Completed, cp.EstimatedTotal), Resumable: true}
}
