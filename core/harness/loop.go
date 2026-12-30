package harness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/library"
	"wittycode/core/provider"
	"wittycode/core/router"
	"wittycode/core/session"
	"wittycode/core/tool"
)

// Runner is a stateless factory for one independent Loop per admitted Turn.
// Runner 为每个已获准回合创建独立循环，不跨回合保留状态。
type Runner struct {
	Parse router.ParseFunc
	Check router.CheckFunc
}

// NewRunner creates the native runner with no production tools registered.
// NewRunner 创建原生执行器，默认不注册生产工具。
func NewRunner() Runner { return Runner{} }

// Run drives one logical turn. All callbacks complete before the caller can release ownership.
// Run 只推进一个逻辑回合，调用者必须在所有回调收口后方可归还所有权。
func (h Runner) Run(ctx context.Context, r *session.TurnRun) error {
	parse, check := h.Parse, h.Check
	if parse == nil {
		parse = func(provider.ToolCall) (tool.Invocation, error) { return nil, library.ErrScope }
	}
	if check == nil {
		check = func(context.Context, provider.ToolCall, []tool.Access) error { return library.ErrScope }
	}
	limits := router.Limits{MaxSteps: r.Options.MaxSteps, Retries: r.Options.RetryLimit, Interval: r.Options.RetryInterval}
	if limits.Interval <= 0 {
		limits.Interval = 5 * time.Second
	}
	d, e := router.NewRouter(router.DispatchConfig{BeforeRun: func() bool { return !r.HasGuidance() }, CompletedSteps: max(0, len(r.Refs)-1), Session: r.Host, Emit: r.Emit, Root: r.Request.WorkingDir, Parse: parse, Check: check, Cache: router.CachePorts{Map: r.Host.ProjectMap(), Pages: r.Host.Pool()}}, r.Actor, limits)
	if e != nil {
		return e
	}
	apply := func(v router.Event) ([]router.Action, error) { v.Agent = r.Actor; return d.Apply(ctx, v) }
	if _, e = apply(router.Event{Signal: router.Begin}); e != nil {
		return e
	}
	if len(r.Refs) > 1 {
		if e = r.Prepare(ctx); e != nil {
			return e
		}
	}
	var retry bool
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		state := d.State()
		if state.Phase == router.Completed || state.Phase == router.Cancelled || state.Phase == router.Failed {
			r.Reason = state.StopReason
			return nil
		}
		if state.Phase == router.Preparing {
			if _, e = apply(router.Event{Signal: router.BudgetReady, CanFinalize: true}); e != nil {
				return e
			}
			state = d.State()
		}
		final := state.Phase == router.Finalizing
		if final {
			r.Request.Shape.ToolChoice = provider.ToolChoiceNone
		}
		if !retry {
			if e = r.BeginStep(ctx); e != nil {
				return e
			}
		}
		retry = false
		content := false
		emit := func(v provider.ModelData) error {
			switch v.Kind {
			case provider.DataTextDelta, provider.DataTextDone, provider.DataReasonDelta, provider.DataReasonDone:
				content = content || v.Text != "" || v.Reasoning != nil
			case provider.DataToolCallBegun, provider.DataToolCallDone, provider.DataToolProgress:
				content = true
			}
			return r.Observe(v)
		}
		purpose := "step"
		if final {
			purpose = "final"
		} else if state.Retries > 0 {
			purpose = "retry"
		}
		meter, finish := r.Host.MeterAttempt(r.Request.ModelID, purpose, len(r.Refs), state.Retries+1, emit)
		callErr := d.Stream(ctx, r.Request, meter, r.Stream)
		if err := finish(); err != nil {
			return err
		}
		if callErr != nil {
			var pe *provider.Error
			var delay time.Duration
			if errors.As(callErr, &pe) {
				delay = pe.RetryAfter
			}
			actions, err := apply(router.Event{Signal: router.RequestFailed, HasContent: content, Retryable: !r.External && provider.IsRetryable(callErr), RetryAfter: delay})
			if err != nil {
				return err
			}
			for _, a := range actions {
				if a.Effect == router.WaitDelay {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(a.Delay):
					}
					if _, e = apply(router.Event{Signal: router.RetryDue}); e != nil {
						return e
					}
					retry = true
				}
			}
			if retry {
				continue
			}
			r.AllowResume = !r.External && !content
			return callErr
		}
		parts := r.Take()
		var calls []provider.ToolCall
		var states []router.CallState
		if !r.External {
			for _, p := range parts {
				if p.ToolCall != nil {
					if final {
						return errors.New("unexpected tool during finalization")
					}
					call := *p.ToolCall
					r.NextTool++
					calls = append(calls, call)
					states = append(states, router.CallState{Tool: call.Name, CallID: call.ID, Index: fmt.Sprintf("T%d.%d", r.Turn, r.NextTool), Signature: strings.TrimSpace(call.Arguments)})
				}
			}
		}
		if _, e = apply(router.Event{Signal: router.Response, Calls: states, HasContent: content || r.External || len(parts) > 0}); e != nil {
			return e
		}
		if !final && len(parts) == 0 && !r.External && d.State().Phase == router.Preparing {
			retry = true
			continue
		}
		if len(parts) == 0 {
			parts = []provider.Part{{Kind: provider.PartText}}
		}
		messages := []provider.Message{{Role: provider.RoleAssistant, Parts: parts}}
		if len(calls) > 0 {
			results := make([]provider.Part, len(calls))
			errs := make([]error, len(calls))
			var g sync.WaitGroup
			for i, call := range calls {
				g.Go(func() {
					out, err := d.Dispatch(ctx, router.InvocationRequest{Visible: r.Request.Messages, Turn: r.Turn, Ordinal: r.NextTool - len(calls) + i + 1, Call: call})
					errs[i] = err
					results[i] = provider.Part{Kind: provider.PartToolResult, ToolResult: &out}
				})
			}
			g.Wait()
			if err := errors.Join(errs...); err != nil {
				return err
			}
			messages = append(messages, provider.Message{Role: provider.RoleTool, Parts: results})
		}
		guides, yield, err := r.Guidance(final || len(calls) == 0)
		if err != nil {
			return err
		}
		messages = append(messages, guides...)
		r.Complete = final || yield || len(calls) == 0 && len(guides) == 0
		if e = r.Record(context.WithoutCancel(ctx), messages); e != nil {
			return e
		}
		if final || d.State().Phase == router.Completed {
			r.Reason = d.State().StopReason
			return nil
		}
		id := ""
		if len(r.GuideIDs) > 0 {
			id = r.GuideIDs[0]
			for _, other := range r.GuideIDs[1:] {
				_ = r.Host.Publish(r.Emit, core.KindHarnessSteered, router.Transition{Agent: r.Actor, Step: len(r.Refs) - 1, Action: router.Action{Kind: core.KindHarnessSteered, ID: other}})
			}
			r.GuideIDs = nil
		}
		if _, e = apply(router.Event{Signal: router.Advance, ID: id, HasSteer: len(guides) > 0, SwitchModel: yield, CanFinalize: true, OutputPercent: r.OutputPercent}); e != nil {
			return e
		}
		state = d.State()
		if state.Phase == router.Preparing || state.Phase == router.Finalizing {
			if e = r.Prepare(ctx); e != nil {
				if state.Phase == router.Finalizing {
					r.Reason = state.StopReason
					return nil
				}
				return e
			}
		}
	}
}

// NewStore binds the real storage ports for exactly one admitted turn.
// NewStore 对当前获准回合绑定独立存储端口。
func (Runner) NewStore(r *session.TurnRun) session.StepStore {
	return router.NewStorage(r.Turn, r.Host.Capsule(), r.Host.Pool())
}
