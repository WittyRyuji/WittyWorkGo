package router

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"wittycode/core"
	"wittycode/core/library"
	"wittycode/core/provider"

	"wittycode/core/tool"
)

// Router coordinates one reducer and one host without holding locks during execution.
// Router 协调单个状态机与宿主，实际执行时不持有调度锁。
type Router struct {
	workers map[string]context.CancelFunc
	pending map[string]library.Completion
	mu      sync.Mutex
	state   AgentState
	cfg     DispatchConfig
}

// NewRouter binds host identity before any model arguments are parsed.
// NewRouter 在解析模型参数之前绑定宿主身份。
func NewRouter(cfg DispatchConfig, a core.AgentRef, l Limits) (*Router, error) {
	if cfg.Session == nil || cfg.Session.ID() != a.SessionID || a.AgentID == "" || a.TurnID == "" || a.Epoch == 0 || cfg.Parse == nil || cfg.Check == nil {
		return nil, ErrTransition
	}
	initial := NewAgent(a, l)
	initial.Step = cfg.CompletedSteps
	return &Router{workers: make(map[string]context.CancelFunc), pending: make(map[string]library.Completion), state: initial, cfg: cfg}, nil
}

// State returns a detached agent snapshot for the driving loop.
// State 为驱动循环返回独立的执行状态副本。
func (d *Router) State() AgentState {
	d.mu.Lock()
	defer d.mu.Unlock()
	state := d.state
	state.Calls = slices.Clone(state.Calls)
	return state
}

// Apply serializes reducer inputs but never calls a consumer with the state locked.
// Apply 串行化状态输入，在释放状态锁后再调用事件消费者。
func (d *Router) Apply(ctx context.Context, e Event) ([]Action, error) {
	d.mu.Lock()
	if (e.Signal == Drained || e.Signal == Advance) && len(d.pending) != 0 {
		d.mu.Unlock()
		return nil, library.ErrRunning
	}
	if e.Signal == Drained && len(d.workers) != 0 {
		d.mu.Unlock()
		return nil, library.ErrRunning
	}
	if e.Sequence == 0 {
		e.Sequence = d.state.Sequence + 1
	}
	next, actions, err := Next(d.state, e)
	d.state = next
	var cancels []context.CancelFunc
	if e.Signal == Stop && len(actions) != 0 {
		for _, cancel := range d.workers {
			cancels = append(cancels, cancel)
		}
	}
	d.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if err != nil {
		return nil, err
	}
	for _, a := range actions {
		if a.Kind != 0 {
			_ = d.cfg.Session.Publish(d.cfg.Emit, a.Kind, Transition{Agent: next.Agent, Sequence: next.Sequence, Step: next.Step, Action: a})
		}

	}
	return actions, err
}

// Transition projects an action with its original agent and reducer position.
// Transition 将动作与执行者身份及状态机位置一起投影。
type Transition struct {
	Agent    core.AgentRef `json:"agent"`
	Sequence uint64        `json:"sequence"`
	Step     int           `json:"step"`
	Action   Action        `json:"action"`
}

// accessList translates between independent layer-one packages.
// accessList 在相互独立的两个第一层包之间转换访问描述。
func accessList(in []tool.Access) ([]library.ResourceAccess, bool) {
	var out []library.ResourceAccess
	writes := false
	for _, a := range in {
		paths := a.Paths
		if a.Scope == tool.ScopeWorktree {
			paths = []string{"."}
		}
		for _, p := range paths {
			out = append(out, library.ResourceAccess{Path: p, Tree: a.Scope != tool.ScopeFile, Write: a.Mode == tool.AccessModify})
		}
		writes = writes || a.Mode == tool.AccessModify
	}
	return out, writes
}

// rejectedReceipt pairs a pre-execution refusal without inventing a process log.
// rejectedReceipt 为未派发的调用生成回执，不伪造运行日志。
type rejectedReceipt struct {
	Tool     string `json:"tool"`
	Index    string `json:"index"`
	Status   string `json:"status"`
	Executed bool   `json:"executed"`
	Reason   string `json:"reason"`
}

// refused produces one structured tool result for an unstarted call.
// refused 为尚未启动的调用生成一条结构化失败结果。
func refused(c provider.ToolCall, index string, cause error) provider.ToolResult {
	receipt := rejectedReceipt{Tool: c.Name, Index: index, Status: "denied", Reason: "permission_denied"}
	switch {
	case errors.Is(cause, library.ErrConflict):
		receipt.Status = "conflict"
		receipt.Reason = "file_version_changed"
	case errors.Is(cause, library.ErrDeadlock):
		receipt.Status = "conflict"
		receipt.Reason = "deadlock_conflict"
	case errors.Is(cause, library.ErrReview):
		receipt.Status = "conflict"
		receipt.Reason = "pending_review"
	case errors.Is(cause, context.Canceled):
		receipt.Status = "cancelled"
		receipt.Reason = "cancelled"
	case errors.Is(cause, library.ErrScope):
		receipt.Reason = "invalid_access"
	case errors.Is(cause, library.ErrStale):
		receipt.Reason = "grant_revoked"
	}
	raw, _ := json.Marshal(receipt)
	return provider.ToolResult{CallID: c.ID, Name: c.Name, IsError: true, Output: string(raw)}
}

// Dispatch runs an issued call through both gates and reconciles even on cancellation.
// Dispatch 对已发起调用强制执行双重准入，即使取消也必须核对变更。
func (d *Router) Dispatch(ctx context.Context, r InvocationRequest) (provider.ToolResult, error) {
	state := d.State()
	call := r.Call
	index := fmt.Sprintf("T%d.%d", r.Turn, r.Ordinal)
	signal := func(kind Signal, g library.BorrowID) error {
		actions, err := d.Apply(ctx, Event{Agent: state.Agent, Signal: kind, ID: call.ID, Index: index, GrantID: g})
		if err == nil && len(actions) == 0 {
			return ErrTransition
		}
		return err
	}
	if state.Phase != Dispatching || !slices.ContainsFunc(state.Calls, func(c CallState) bool {
		return c.Index == index && c.CallID == call.ID && c.Tool == call.Name && c.Phase == Validating
	}) {
		return provider.ToolResult{}, ErrTransition
	}
	d.mu.Lock()
	if d.workers[index] != nil || d.state.Phase != Dispatching {
		d.mu.Unlock()
		return provider.ToolResult{}, ErrTransition
	}
	ctx, stop := context.WithCancel(ctx)
	d.workers[index] = stop
	d.mu.Unlock()
	defer func() {
		stop()
		d.mu.Lock()
		delete(d.workers, index)
		d.mu.Unlock()
	}()
	inv, err := d.cfg.Parse(call)
	if err != nil || inv == nil || tool.AccessValidate(inv.Access()) != nil {
		return refused(call, index, library.ErrScope), signal(CallInvalid, 0)
	}
	if err = signal(CallValid, 0); err != nil {
		return provider.ToolResult{}, err
	}
	reject := func(cause error) (provider.ToolResult, error) {
		return refused(call, index, cause), signal(Refused, 0)
	}
	access := inv.Access()
	if err = d.cfg.Check(ctx, call, access); err != nil {
		return reject(err)
	}
	resources, writes := accessList(access)
	instance := rand.Text()
	manager := d.cfg.Session.Resources()
	req := library.BorrowRequest{ID: library.RequestID(index), Agent: state.Agent, CallID: call.ID, ToolIndex: index, InstanceID: instance, Root: d.cfg.Root, Resources: resources, Expected: r.Expected}
	if patch, ok := inv.(interface{ PatchContext(path string) []byte }); ok {
		req.Recheck = func(path string, data []byte) bool {
			_, err := tool.ExactPatch(data, patch.PatchContext(path), nil)
			return err == nil
		}
	}
	req.Notify = func(ev library.Event) {
		_ = d.cfg.Session.Publish(d.cfg.Emit, ev.Kind, ev)
	}
	req.Waiting = func() { _ = signal(ResourceBlocked, 0) }
	grant, err := manager.Acquire(ctx, req)
	if err != nil {
		return reject(err)
	}
	complete := func(ev tool.ExecutionEvidence) error {
		if !writes {
			return manager.Release(grant)
		}
		c := library.Completion{Grant: grant, InstanceID: instance, Complete: ev.Complete, Quiescent: ev.Quiescent}
		for _, m := range ev.Changes {
			c.Changes = append(c.Changes, library.ChangeEvidence(m))
		}
		_, err := manager.Complete(context.WithoutCancel(ctx), c)
		if errors.Is(err, library.ErrRunning) {
			d.mu.Lock()
			d.pending[index] = c
			d.mu.Unlock()
		}
		return err
	}
	abandon := func() error { return complete(tool.ExecutionEvidence{Quiescent: true, Complete: true}) }
	if d.cfg.BeforeRun != nil && !d.cfg.BeforeRun() {
		err = context.Canceled
	} else if err = d.cfg.Check(ctx, call, access); err == nil {
		err = manager.Validate(ctx, grant)
	}
	if check, ok := inv.(interface{ CheckBinding() error }); ok && err == nil {
		err = check.CheckBinding()
	}
	if err != nil {
		result, rejectErr := reject(err)
		return result, errors.Join(rejectErr, abandon())
	}
	if err = signal(Admitted, grant.ID); err != nil {
		return provider.ToolResult{}, errors.Join(err, abandon())
	}
	write, finish, err := d.cfg.Session.OpenLog(r.Turn, r.Ordinal, call, instance, d.cfg.Emit)
	if err != nil {
		_ = signal(Exited, grant.ID)
		_ = signal(Paired, grant.ID)
		return refused(call, index, err), errors.Join(err, abandon())
	}
	var result tool.Result
	var read readResult
	runErr := ctx.Err()
	if reader, ok := inv.(ReadPort); ok && runErr == nil && !writes && call.Name == "read" {
		result, runErr = d.read(ctx, reader, grant, access, write, r.Visible, &read)
	} else if runErr == nil {
		result, runErr = inv.Run(ctx, tool.Env{WorkDir: d.cfg.Root, WriteChunk: write})
	} else {
		result.Evidence = tool.ExecutionEvidence{Quiescent: true, Complete: true}
	}
	if writes && d.cfg.Cache.Map != nil {
		for _, a := range resources {
			path := a.Path
			if a.Tree {
				path = ""
			}
			d.cfg.Cache.Map.Invalidate(d.cfg.Root, path)
		}
	}
	transitionErr := signal(Exited, grant.ID)
	reconcileErr := complete(result.Evidence)
	status := "ok"
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		status = "timeout"
	case ctx.Err() != nil:
		status = "cancelled"
	case errors.Is(reconcileErr, library.ErrRunning):
		status = "interrupted"
	case reconcileErr != nil || runErr != nil:
		status = "failed"
	}
	receipt, logErr := finish(status, result.ExitCode, result.Summary)
	enrichRead(&receipt, read)
	if transitionErr == nil {
		transitionErr = signal(Paired, grant.ID)
	}
	return receipt, errors.Join(reconcileErr, logErr, transitionErr)
}

// Settle confirms the stop of outstanding writers without executing the tool again.
// Settle 在确认残余写入者停止后提交最终证据，不再次执行工具。
func (d *Router) Settle(ctx context.Context, index string, evidence tool.ExecutionEvidence) error {
	d.mu.Lock()
	c, ok := d.pending[index]
	d.mu.Unlock()
	if !ok {
		return library.ErrStale
	}
	if !evidence.Quiescent {
		return library.ErrRunning
	}
	c.Quiescent = true
	c.Complete = evidence.Complete
	for _, m := range evidence.Changes {
		c.Changes = append(c.Changes, library.ChangeEvidence(m))
	}
	_, err := d.cfg.Session.Resources().Complete(ctx, c)
	if err == nil || errors.Is(err, library.ErrReview) {
		d.mu.Lock()
		delete(d.pending, index)
		d.mu.Unlock()
	}
	return err
}
