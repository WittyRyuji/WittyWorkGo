package harness

import (
	"slices"
	"time"

	"wittycode/core"
	"wittycode/core/library"
)

// NewAgent initializes explicit thresholds without changing disabled user settings.
// NewAgent 补齐默认阈值，保留用户关闭的重试与步数设置。
func NewAgent(a core.AgentRef, l Limits) AgentState {
	if l.Invalid <= 0 {
		l.Invalid = 3
	}
	if l.WarnRepeat <= 0 {
		l.WarnRepeat = 3
	}
	if l.StopRepeat <= 0 {
		l.StopRepeat = 6
	}
	if l.OutputPercent <= 0 {
		l.OutputPercent = 80
	}
	if l.RetryAfterCap <= 0 {
		l.RetryAfterCap = time.Minute
	}
	return AgentState{Agent: a, Phase: Ready, Limits: l}
}

// Next reduces one ordered input. Failed and stale transitions never mutate shared slices.
// Next 消费一个有序输入，失败和迟到的转移均不修改旧状态中的切片。
func Next(s AgentState, e Event) (AgentState, []Action, error) {
	if e.Agent != s.Agent || e.Sequence <= s.Sequence || s.Phase == Completed || s.Phase == Cancelled || s.Phase == Failed {
		return s, nil, nil
	}
	if e.Sequence != s.Sequence+1 {
		return s, nil, ErrTransition
	}
	next := s
	next.Calls = slices.Clone(s.Calls)
	next.Sequence = e.Sequence
	actions := next.reduce(e)
	if len(actions) == 0 {
		return s, nil, ErrTransition
	}
	return next, actions, nil
}

// finish emits exactly one terminal action, including a reason for incomplete turns.
// finish 只生成一次终态动作，保留未完成原因。
func (s *AgentState) finish(phase AgentPhase, reason string) []Action {
	s.Phase = phase
	s.StopReason = reason
	s.Pending = ""
	return []Action{{Effect: ReleaseTurn, Kind: core.KindHarnessStopped, Reason: reason}}
}

// softStop uses at most one tool-free request after an independent budget check.
// softStop 仅在收尾预算通过后尝试一次禁用工具的请求。
func (s *AgentState) softStop(reason string, ok bool) []Action {
	if !ok {
		return s.finish(Completed, reason)
	}
	s.Phase = Finalizing
	s.StopReason = reason
	return []Action{{Effect: FinishOnce, Kind: core.KindHarnessFinalizing, Reason: reason}}
}

// reduce computes effects only. All deadlines and budget checks come from the host.
// reduce 只计算动作，计时和预算结果均由宿主提供。
func (s *AgentState) reduce(e Event) []Action {
	if e.Signal == Stop && s.Phase != Stopping {
		s.Phase = Stopping
		s.Pending = ""
		out := []Action{{Effect: StopWork}}
		for i := range s.Calls {
			c := &s.Calls[i]
			if c.Phase == Terminal {
				continue
			}
			reason := "not_dispatched"
			if c.Executed {
				reason = "unknown"
			}
			c.Phase = Terminal
			out = append(out, Action{Effect: PairResult, Kind: core.KindHarnessResultPaired, Index: c.Index, Reason: reason})
		}
		return out
	}
	switch s.Phase {
	case Ready:
		if e.Signal == Begin {
			s.Phase = Preparing
			return []Action{{Effect: CheckBudget}}
		}
	case Preparing:
		switch e.Signal {
		case BudgetReady:
			if s.Limits.MaxSteps > 0 && s.Step >= s.Limits.MaxSteps {
				return s.softStop("step_limit", e.CanFinalize)
			}
			s.Phase = Requesting
			return []Action{{Effect: SendModel}}
		case NeedCompact:
			s.Phase = Compacting
			return []Action{{Effect: StartCompact}}
		case NeedConsent:
			if e.ID == "" {
				return nil
			}
			s.Pending = e.ID
			s.Phase = AwaitingCompactConsent
			return []Action{{Effect: WaitReply, ID: e.ID, Kind: core.KindHarnessCompactRequested}}
		case InputOversize:
			return append([]Action{{Effect: ReturnInput}}, s.finish(Failed, "oversize")...)
		case NoSafeCut:
			return s.softStop("context_limit", e.CanFinalize)
		}
	case AwaitingCompactConsent:
		if e.ID != s.Pending {
			return nil
		}
		s.Pending = ""
		if e.Signal == ConsentGranted {
			s.Phase = Compacting
			return []Action{{Effect: StartCompact, Kind: core.KindHarnessCompactGranted, ID: e.ID}}
		}
		if e.Signal == ConsentDenied {
			return append([]Action{{Effect: ReturnInput, Kind: core.KindHarnessCompactDenied, ID: e.ID}}, s.finish(Cancelled, "consent_denied")...)
		}
	case Compacting:
		switch e.Signal {
		case CompactDone:
			s.Phase = Preparing
			return []Action{{Effect: CheckBudget}}
		case CompactHalted:
			s.Phase = CompactPaused
			return []Action{{Effect: Observe}}
		case NoSafeCut:
			return s.softStop("context_limit", e.CanFinalize)
		}
	case CompactPaused:
		if e.Signal == Resume {
			s.Phase = Preparing
			return []Action{{Effect: CheckBudget}}
		}
	case Requesting:
		return s.response(e)
	case AwaitingUserAnswer:
		if e.ID != s.Pending {
			return nil
		}
		s.Pending = ""
		if e.Signal == Dismiss {
			return append([]Action{{Effect: Observe, Kind: core.KindHarnessQuestionCancelled, ID: e.ID}}, s.finish(Cancelled, "dismissed")...)
		}
		if e.Signal == Answer {
			s.Phase = Preparing
			return []Action{{Effect: CheckBudget, Kind: core.KindHarnessAnswered, ID: e.ID}}
		}
	case RetryWaiting:
		if e.Signal == RetryDue {
			s.Phase = Requesting
			return []Action{{Effect: SendModel, Kind: core.KindHarnessRetryResumed}}
		}
	case Dispatching:
		return s.dispatch(e)
	case StepBoundary:
		if e.Signal == Advance {
			return s.advance(e)
		}
	case Finalizing:
		if e.Signal == Response || e.Signal == RequestFailed {
			return s.finish(Completed, s.StopReason)
		}
	case Stopping:
		if e.Signal == Drained {
			return s.finish(Cancelled, "cancelled")
		}
	}
	return nil
}

// response handles retryable empty streams and freezes call order before dispatch.
// response 处理可重试的空流并在派发前固定调用顺序。
func (s *AgentState) response(e Event) []Action {
	switch e.Signal {
	case AskUser:
		if e.ID == "" {
			return nil
		}
		s.Phase = AwaitingUserAnswer
		s.Pending = e.ID
		return []Action{{Effect: WaitReply, Kind: core.KindHarnessQuestion, ID: e.ID}}
	case RequestFailed:
		if !e.Retryable || e.HasContent {
			return s.finish(Failed, "request_failed")
		}
		if s.Retries >= s.Limits.Retries {
			return append([]Action{{Effect: Observe, Kind: core.KindHarnessRetryExhausted}}, s.finish(Failed, "retry_exhausted")...)
		}
		s.Retries++
		s.Phase = RetryWaiting
		delay := max(s.Limits.Interval, min(e.RetryAfter, s.Limits.RetryAfterCap))
		return []Action{{Effect: WaitDelay, Kind: core.KindHarnessRetry, Delay: delay}}
	case Response:
		s.Retries = 0
		if !e.HasContent && len(e.Calls) == 0 {
			s.Empty++
			if s.Empty >= 2 {
				return s.finish(Completed, "incomplete")
			}
			s.Phase = Preparing
			return []Action{{Effect: CheckBudget, Reason: "empty"}}
		}
		s.Empty = 0
		s.Step++
		s.Calls = nil
		if len(e.Calls) == 0 {
			s.Phase = StepBoundary
			return []Action{{Effect: CommitStep, Kind: core.KindHarnessStep}}
		}
		s.Phase = Dispatching
		var out []Action
		for _, call := range e.Calls {
			if call.Index == "" || call.CallID == "" || call.Tool == "" {
				return nil
			}
			for _, old := range s.Calls {
				if old.Index == call.Index || old.CallID == call.CallID {
					return nil
				}
			}
			c := CallState{Index: call.Index, CallID: call.CallID, Tool: call.Tool, Signature: call.Signature, RequestID: library.RequestID(call.Index), Phase: Validating}
			s.Calls = append(s.Calls, c)
			out = append(out, Action{Effect: CheckCall, Index: c.Index})
		}
		return out
	}
	return nil
}

// dispatch correlates permission replies and resource events with one specific call.
// dispatch 将权限回复及资源事件严格关联到对应的工具调用。
func (s *AgentState) dispatch(e Event) []Action {
	for i := range s.Calls {
		c := &s.Calls[i]
		if c.Index != e.Index || c.CallID != e.ID || c.Phase == Terminal {
			continue
		}
		a := Action{Index: c.Index, ID: c.CallID}
		switch {
		case c.Phase == Validating && e.Signal == CallValid:
			c.Phase = ResourceCheck
			a.Effect = AcquireResources
			a.Kind = core.KindHarnessCallValidated
		case c.Phase == Validating && e.Signal == AskPermission:
			c.Phase = AwaitingPermission
			a.Effect = WaitReply
			a.Kind = core.KindHarnessPermissionRequested
		case c.Phase == AwaitingPermission && e.Signal == PermissionYes:
			c.Phase = ResourceCheck
			a.Effect = AcquireResources
			a.Kind = core.KindHarnessPermissionGranted
		case c.Phase == ResourceCheck && e.Signal == ResourceBlocked:
			c.Phase = AwaitingResource
			a.Effect = Observe
			a.Kind = core.KindHarnessResourceWaiting
		case (c.Phase == ResourceCheck || c.Phase == AwaitingResource) && e.Signal == Admitted:
			if e.GrantID == 0 {
				return nil
			}
			c.Phase = Executing
			c.GrantID = e.GrantID
			c.Executed = true
			return []Action{{Effect: Observe, Kind: core.KindHarnessResourceReady, Index: c.Index, ID: c.CallID}, {Effect: RunTool, Kind: core.KindHarnessDispatched, Index: c.Index, ID: c.CallID}}
		case c.Phase == Executing && e.Signal == Exited && e.GrantID == c.GrantID:
			c.Phase = Reconciling
			a.Effect = ReconcileChanges
		case c.Phase == Reconciling && e.Signal == Paired && e.GrantID == c.GrantID:
			c.Phase = Terminal
			a.Effect = Observe
			a.Kind = core.KindHarnessResultPaired
		case c.Phase == Validating && e.Signal == CallInvalid,
			c.Phase == AwaitingPermission && e.Signal == PermissionNo,
			(c.Phase == ResourceCheck || c.Phase == AwaitingResource) && e.Signal == Refused:
			c.Phase = Terminal
			a.Effect = PairResult
			a.Kind = core.KindHarnessNotDispatched
			a.Reason = string(e.Signal)
		default:
			return nil
		}
		out := []Action{a}
		if e.Signal == PermissionNo {
			out = append([]Action{{Effect: Observe, Kind: core.KindHarnessPermissionDenied, Index: c.Index, ID: c.CallID}}, out...)
		}
		if e.Signal == CallInvalid {
			c.Invalid = true
		}
		if c.Phase == Terminal && !c.Executed {
			out = append(out, Action{Effect: Observe, Kind: core.KindHarnessResultPaired, Index: c.Index})
		}
		for _, v := range s.Calls {
			if v.Phase != Terminal {
				return out
			}
		}
		s.Phase = StepBoundary
		return append(out, Action{Effect: CommitStep, Kind: core.KindHarnessStep})
	}
	return nil
}

// advance counts repeated calls in declaration order regardless of result arrival order.
// advance 按原始调用顺序统计重复请求，不受回执到达顺序影响。
func (s *AgentState) advance(e Event) []Action {
	if e.SwitchModel {
		return s.finish(Completed, "yield")
	}
	var out []Action
	for _, c := range s.Calls {
		if c.Invalid {
			s.Invalid++
			s.Repeated = 0
			if s.Invalid >= s.Limits.Invalid {
				return s.softStop("invalid_calls", e.CanFinalize)
			}
			continue
		}
		s.Invalid = 0
		sig := c.Tool + "\x00" + c.Signature
		if s.LastCall == sig {
			s.Repeated++
		} else {
			s.Repeated = 1
			s.LastCall = sig
		}
		if s.Repeated >= s.Limits.StopRepeat {
			return s.softStop("repeat_calls", e.CanFinalize)
		}
		if s.Repeated == s.Limits.WarnRepeat {
			out = append(out, Action{Effect: Observe, Reason: "repeat_calls"})
		}
	}
	if e.OutputPercent >= s.Limits.OutputPercent {
		return s.softStop("output_limit", e.CanFinalize)
	}
	if !e.HasSteer && len(s.Calls) == 0 {
		return s.finish(Completed, "done")
	}
	if e.HasSteer {
		out = append(out, Action{Effect: Observe, Kind: core.KindHarnessSteered, ID: e.ID})
	}
	s.Phase = Preparing
	return append(out, Action{Effect: CheckBudget})
}
