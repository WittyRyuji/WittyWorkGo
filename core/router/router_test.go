package router

import (
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
	"wittycode/core"
)

// region P4.3 pure reducer --------------------------------------------------

// TestP43RouterReplay exercises ten thousand deterministic traces without host IO.
// TestP43RouterReplay 以一万条确定性事件序列验证纯状态机重放。
func TestP43RouterReplay(t *testing.T) {
	a := core.AgentRef{SessionID: "sid", AgentID: "agent", TurnID: "t", Epoch: 1}
	rng := rand.New(rand.NewPCG(1234, 5678))
	for trace := 0; trace < 10000; trace++ {
		s := NewAgent(a, Limits{Retries: 1})
		step := func(e Event) []Action {
			e.Agent = a
			e.Sequence = s.Sequence + 1
			original := s
			original.Calls = append([]CallState(nil), s.Calls...)
			first, actions, err := Next(s, e)
			again, copy, err2 := Next(original, e)
			if err != nil || err2 != nil || len(actions) == 0 || !reflect.DeepEqual(s, original) || !reflect.DeepEqual(first, again) || !reflect.DeepEqual(copy, actions) {
				t.Fatalf("trace %d: %v %v %v", trace, s.Phase, e.Signal, err)
			}
			if repeat, act, err := Next(first, e); !reflect.DeepEqual(repeat, first) || len(act) != 0 || err != nil {
				t.Fatal("duplicate event")
			}
			s = first
			return actions
		}
		step(Event{Signal: Begin})
		if rng.IntN(2) == 0 {
			step(Event{Signal: NeedConsent, ID: "cmp"})
			step(Event{Signal: ConsentGranted, ID: "cmp"})
			if rng.IntN(2) == 0 {
				step(Event{Signal: CompactHalted})
				step(Event{Signal: Resume})
			} else {
				step(Event{Signal: CompactDone})
			}
		}
		step(Event{Signal: BudgetReady})
		if rng.IntN(2) == 0 {
			act := step(Event{Signal: RequestFailed, Retryable: true, RetryAfter: time.Hour})
			if act[0].Delay != time.Minute {
				t.Fatal(act)
			}
			step(Event{Signal: RetryDue})
		}
		step(Event{Signal: Response, Calls: []CallState{{CallID: "a", Index: "T1.1", Tool: "read", Signature: "x"}, {CallID: "b", Index: "T1.2", Tool: "edit", Signature: "y"}}})
		for _, i := range rng.Perm(2) {
			c := s.Calls[i]
			call := func(k Signal) { step(Event{Signal: k, ID: c.CallID, Index: c.Index, GrantID: 1}) }
			if rng.IntN(2) == 0 {
				call(AskPermission)
				if rng.IntN(2) == 0 {
					call(PermissionNo)
					continue
				}
				call(PermissionYes)
			} else {
				call(CallValid)
			}
			if rng.IntN(2) == 0 {
				call(ResourceBlocked)
			}
			call(Admitted)
			call(Exited)
			call(Paired)
		}
		if s.Phase != StepBoundary || s.Calls[0].CallID != "a" || s.Calls[1].CallID != "b" {
			t.Fatal("orphan result")
		}
		step(Event{Signal: Advance})
		step(Event{Signal: BudgetReady})
		step(Event{Signal: Response, HasContent: true})
		step(Event{Signal: Advance})
		if s.Phase != Completed {
			t.Fatal(s)
		}
		if _, actions, err := Next(s, Event{Agent: a, Sequence: s.Sequence + 1, Signal: Begin}); err != nil || len(actions) != 0 {
			t.Fatal("terminal advanced")
		}
	}
}

// TestP43WaitIsolation prevents stale interaction replies from resuming the wrong wait.
// TestP43WaitIsolation 禁止过期或交叉的交互回复唤醒错误请求。
func TestP43WaitIsolation(t *testing.T) {
	a := core.AgentRef{TurnID: "current", Epoch: 2}
	for _, tc := range []struct {
		start  AgentPhase
		signal Signal
		want   AgentPhase
		valid  bool
	}{
		{start: AwaitingUserAnswer, signal: PermissionYes}, {start: AwaitingCompactConsent, signal: Answer},
		{start: AwaitingUserAnswer, signal: Answer, want: Preparing, valid: true},
		{start: AwaitingCompactConsent, signal: ConsentDenied, want: Cancelled, valid: true},
		{start: RetryWaiting, signal: Stop, want: Stopping, valid: true},
		{start: Stopping, signal: Drained, want: Cancelled, valid: true},
		{start: Requesting, signal: RequestFailed, want: Failed, valid: true},
	} {
		s := NewAgent(a, Limits{Retries: 1})
		s.Pending = "q"
		s.Phase = tc.start
		e := Event{Signal: tc.signal, ID: "q", Agent: a, Sequence: 1, HasContent: true, Retryable: true}
		next, _, err := Next(s, e)
		if (err == nil) != tc.valid || tc.valid && next.Phase != tc.want {
			t.Fatal(tc, next, err)
		}
		e.Agent.Epoch = 1
		if _, actions, _ := Next(s, e); len(actions) > 0 {
			t.Fatal("stale epoch")
		}
	}
	for _, reason := range []string{"repeat_calls", "invalid_calls", "output_limit", "step_limit", "incomplete"} {
		s := NewAgent(a, Limits{})
		s.Phase = StepBoundary
		e := Event{Agent: a, Signal: Advance, Sequence: 1}
		switch reason {
		case "repeat_calls":
			s.Repeated = 5
			s.LastCall = "edit\x00same"
			s.Calls = []CallState{{Tool: "edit", Signature: "same", Phase: Terminal}}
		case "invalid_calls":
			s.Invalid = 2
			s.Calls = []CallState{{Phase: Terminal, Invalid: true}}
		case "step_limit":
			s.Phase = Preparing
			s.Step = 1
			s.Limits.MaxSteps = 1
			e.Signal = BudgetReady
		case "output_limit":
			e.OutputPercent = 80
			e.CanFinalize = true
		case "incomplete":
			s.Phase = Requesting
			s.Empty = 1
			e.Signal = Response
		}
		next, _, err := Next(s, e)
		if next.Phase == Finalizing {
			next, _, err = Next(next, Event{Agent: a, Sequence: 2, Signal: RequestFailed})
		}
		if err != nil || next.Phase != Completed || next.StopReason != reason {
			t.Fatal(reason, next, err)
		}
	}
}

//endregion
