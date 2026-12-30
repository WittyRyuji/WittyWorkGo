package session

import (
	"context"
	"crypto/rand"
	"encoding/json"

	"sync"
	"time"
	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/drive"
	"wittycode/core/lattice"
	"wittycode/core/provider"
)

// FollowUpIntent distinguishes a directed guide from a future input.
// FollowUpIntent 区分定向引导和后续独立任务。
type FollowUpIntent string

// QueueTurn always requests a new logical turn.
// QueueTurn 指定后续独立回合。
const QueueTurn FollowUpIntent = "queue"

// GuideTurn requires a matching active turn.
// GuideTurn 只允许投递给匹配的活跃回合。
const GuideTurn FollowUpIntent = "steer"

// StepStore dispatches step IO through the injected routing package.
// StepStore 通过注入的路由模块派发步骤存储操作。
type StepStore interface {
	Begin(context.Context, capsule.Frame) error
	Delta(context.Context, capsule.Frame, string) (int, error)
	Confirm(context.Context, capsule.Frame, []provider.Message) (uint64, []provider.Message, error)
	Interrupted(capsule.Frame, []provider.Part) error
	Abort()
}

// appendDelta forwards only active model text to the current step.
// appendDelta 仅转交当前步骤真实收到的模型增量。
func (r *TurnRun) appendDelta(ctx context.Context, text string) (int, error) {
	return r.store.Delta(ctx, capsule.Frame{TurnID: r.Actor.TurnID, Epoch: r.Actor.Epoch, Step: uint32(len(r.Refs))}, text)
}

// TurnRunner drives precisely one admitted turn.
// TurnRunner 驱动一个已经获准的逻辑回合。
type TurnRunner interface {
	NewStore(*TurnRun) StepStore
	Run(context.Context, *TurnRun) error
}

// TurnRun provides bounded execution capabilities without importing Harness.
// TurnRun 导出受限执行能力，避免会话反向依赖执行循环。
type TurnRun struct {
	partSizes     []int
	Complete      bool
	OutputPercent int
	store         StepStore
	GuideIDs      []string
	Host          *Session
	Actor         core.AgentRef
	Turn          uint32
	Options       SendRequest
	Target        SwitchTarget
	Request       provider.Request
	External      bool
	Emit          core.DataEmitter
	Observe       provider.EmitFunc
	Take          func() []provider.Part
	Stream        func(context.Context, provider.Request, provider.EmitFunc) error
	History       []provider.Message
	Refs          []uint64
	View          StepView
	NextTool      int
	Prompt        *capsule.PromptState
	Reason        string
	AllowResume   bool
}

// RecoveryPoint identifies an uncommitted turn and the last complete step.
// RecoveryPoint 绑定未结束的回合及最后完整步骤。
type RecoveryPoint struct {
	Complete bool
	ID       string
	Actor    core.AgentRef
	Turn     uint32
	Refs     []uint64
	History  []provider.Message
	NextTool int
	Blocked  bool
}

// Pool exposes the managed memory service to the composition root.
// Pool 向宿主装配入口提供共享内存管理器。
func (m *Manager) Pool() *lattice.Pool { return m.pool }

// Pool returns the single host memory pool.
// Pool 返回宿主的唯一内存池。
func (s *Session) Pool() *lattice.Pool { return s.mgr.pool }

// ProjectMap returns the shared project version catalog.
// ProjectMap 返回共享工程版本地图。
func (s *Session) ProjectMap() *drive.ProjectMap { return s.mgr.project }

// localData selects the session-scoped resolver for child metadata.
// localData 选择隔离子会话元数据的路径解析器。
func (s *Session) localData() *core.DataLocal {
	if s.local != nil {
		return s.local
	}
	return s.mgr.cfg.Local
}

// Record saves a contiguous step before any subsequent request may observe it.
// Record 在允许后继请求读取前确认完整步骤。
func (r *TurnRun) Record(ctx context.Context, msgs []provider.Message) error {
	step := uint32(len(r.Refs))
	if len(msgs) == 0 {
		return ErrInvalidConfig
	}
	if step > 0 {
		if _, err := capsule.StepEnds(msgs); err != nil {
			return err
		}
	}
	f := capsule.Frame{Kind: capsule.StepBegin, TurnID: r.Actor.TurnID, Epoch: r.Actor.Epoch, Step: step, Model: r.Target.ModelID, Effort: r.Target.Effort, ClientID: r.Options.ClientMessageID}
	f.Kind = capsule.StepEnd
	f.Complete = r.Complete
	if step == 0 {
		f.Kind = capsule.TurnBegin
		f.Tools = r.Request.Tools
		f.Instructions = r.Request.Instructions
	}
	f.PartSizes = r.partSizes
	seq, projected, err := r.store.Confirm(ctx, f, msgs)
	if err != nil {
		return err
	}
	r.Refs = append(r.Refs, seq)
	r.partSizes = nil
	r.History = append(r.History, projected...)
	return nil
}

// BeginStep records the execution fence before any remote side effect.
// BeginStep 在触发远端副作用前记录执行代次屏障。
func (r *TurnRun) BeginStep(ctx context.Context) error {
	f := capsule.Frame{Kind: capsule.StepBegin, TurnID: r.Actor.TurnID, Epoch: r.Actor.Epoch, Step: uint32(len(r.Refs)), Block: r.Actor.Epoch}
	return r.store.Begin(ctx, f)
}

// Prepare projects this turn without touching the session reservation.
// Prepare 投影当前回合，不改变会话预留或取消句柄。
func (r *TurnRun) Prepare(ctx context.Context) error {
	if _, e := capsule.StepEnds(r.History); e != nil {
		return e
	}
	req := r.Options
	v, e := r.Host.prepareBoundStep(ctx, StepRequest{TurnID: string(r.Actor.TurnID), Target: r.Target, Messages: r.History, Policy: req.Policy, CompactAt: req.AutoCompactPercent, Disabled: req.AutoCompactDisabled, FixedTokens: capsule.EstimateTokens(r.Request.Instructions) + toolBudget(req.Tools), Summarizer: req.Summarizer}, r.Emit, StepView{NextStep: len(r.Refs)})
	if e != nil {
		return e
	}
	r.View = v
	r.Request.Messages = v.Messages
	return nil
}

// toolBudget counts the serialized declaration once per request.
// toolBudget 每次请求仅计算一次工具声明。
func toolBudget(t []provider.ToolDecl) int {
	if len(t) == 0 {
		return 0
	}
	b, _ := json.Marshal(t)
	return capsule.EstimateTokens(string(b))
}

// Guidance drains accepted inputs in FIFO order at a paired boundary.
// Guidance 在调用已配对的边界按顺序取出引导。
func (r *TurnRun) Guidance(final bool) ([]provider.Message, bool, error) {
	s := r.Host
	s.mu.Lock()
	if s.liveActor != r.Actor {
		s.mu.Unlock()
		return nil, false, ErrInvalidConfig
	}
	entries := s.guidance
	if s.startedClientMsgIDs == nil {
		s.startedClientMsgIDs = make(map[string]struct{})
	}
	for _, g := range entries {
		if g.ClientMessageID != "" {
			s.startedClientMsgIDs[g.ClientMessageID] = struct{}{}
		}
	}
	s.guidance = nil
	yield := !s.accepting && len(s.pendingSteers) > 0
	if final && len(entries) == 0 || yield {
		s.accepting = false
	}
	s.mu.Unlock()
	var result []provider.Message
	for _, g := range entries {
		parts := buildUserParts(g)
		if g.ResolvePrompt != nil {
			out := g.ResolvePrompt(PromptResolveContext{TargetModelID: r.Target.ModelID, ContextWindow: r.Target.ContextWindow, CurrentContextLen: len(r.Request.Messages), ActiveMessages: r.Request.Messages, HasTools: len(r.Request.Tools) > 0, HasAttachments: g.HasAttachments, PriorPrompt: r.Prompt})
			if out.Err != nil {
				return nil, false, out.Err
			}
			if out.UserParts != nil {
				parts = out.UserParts
			}
			if out.NextState != nil {
				r.Prompt = out.NextState
			}
			if out.DeveloperUpdate != "" {
				result = append(result, provider.Message{Role: provider.RoleDeveloper, Parts: []provider.Part{{Kind: provider.PartText, Text: out.DeveloperUpdate}}})
			}
		}
		if len(parts) == 0 {
			return nil, false, ErrEmptyInput
		}
		if _, e := s.ValidateUserMessageSize(parts); e != nil {
			return nil, false, e
		}
		role := provider.RoleUser
		if g.review {
			role = provider.RoleDeveloper
		}
		result = append(result, provider.Message{Role: role, Parts: parts})
		r.GuideIDs = append(r.GuideIDs, g.ClientMessageID)
	}
	return result, yield, nil
}

// HasGuidance checks a turn immediately before dispatch without consuming its messages.
// HasGuidance 在派发前检查新引导，但不提前消费消息。
func (r *TurnRun) HasGuidance() bool {
	r.Host.mu.Lock()
	defer r.Host.mu.Unlock()
	return len(r.Host.guidance) > 0 || !r.Host.accepting
}

// UsageAttempt stores the latest absolute snapshot of a single provider request.
// UsageAttempt 保存同一模型请求最近一次绝对计数。
type UsageAttempt struct {
	Actor                      core.AgentRef
	Step, Attempt              int
	ID, Model, Purpose, Source string
	Sequence                   uint64
	Usage                      provider.Usage
	Final                      bool
}

// Meter wraps a single attempt, including summaries and failed requests.
// Meter 逐次记录请求，覆盖摘要与失败尝试。
func (s *Session) Meter(model, purpose string, emit provider.EmitFunc) (provider.EmitFunc, func() error) {
	return s.MeterAttempt(model, purpose, 0, 1, emit)
}

// MeterAttempt assigns one usage identity to a concrete step and transport attempt.
// MeterAttempt 将实际网络尝试与步骤绑定，重试使用新的用量身份。
func (s *Session) MeterAttempt(model, purpose string, step, attempt int, emit provider.EmitFunc) (provider.EmitFunc, func() error) {
	a := UsageAttempt{ID: rand.Text(), Model: model, Purpose: purpose, Source: "unknown", Actor: s.Actor()}
	a.Step = step
	a.Attempt = attempt
	var prior provider.Usage
	persist := func() error {
		s.usageMu.Lock()
		defer s.usageMu.Unlock()
		s.mu.Lock()
		if a.Source == "reported" {
			var prev TokenLedger
			prev.RecordTurnUsageForModel(model, prior)
			l := &s.ledger
			if l.ByModel == nil {
				l.ByModel = make(map[string]ModelTokenTotals)
			}
			l.TotalInput -= prev.TotalInput
			l.TotalOutput -= prev.TotalOutput
			l.TotalCached -= prev.TotalCached
			l.TotalCacheWrite -= prev.TotalCacheWrite
			l.SubInput -= prev.SubInput
			l.SubOutput -= prev.SubOutput
			l.SubCached -= prev.SubCached
			l.SubCacheWrite -= prev.SubCacheWrite
			for key, n := range prev.ByModel {
				v := l.ByModel[key]
				v.Input -= n.Input
				v.Output -= n.Output
				v.Cached -= n.Cached
				v.CacheWrite -= n.CacheWrite
				l.ByModel[key] = v
			}
			l.RecordTurnUsageForModel(model, a.Usage)
			prior = cloneUsage(a.Usage)
		} else if a.Final {
			s.ledger.Missing++
		}
		snap := a
		s.ledger.Attempt = &snap
		b, e := json.Marshal(s.ledger)
		s.mu.Unlock()
		if e != nil {
			return e
		}
		return s.cap.UpdateHeader(func(h *capsule.SessionHeader) { h.UsageLedgerJSON = string(b) })
	}
	return func(d provider.ModelData) error {
		if d.Kind == provider.DataUsage && d.Usage != nil {
			a.Source = "reported"
			a.Sequence++
			a.Usage = cloneUsage(*d.Usage)
			if e := persist(); e != nil {
				return e
			}
		}
		return emit(d)
	}, sync.OnceValue(func() error { a.Final = true; return persist() })
}

// Continue resumes only a verified prefix and rotates the one-use handle.
// Continue 仅从可信前缀接续，并轮换一次性恢复标识。
func (s *Session) Continue(ctx context.Context, id string, emit core.DataEmitter) error {
	s.mu.Lock()
	p, h := s.recovery, s.hotCache
	if s.state != StateIdle || p == nil || p.Blocked || id == "" || p.ID != id || h == nil || s.activeModel.ModelID != h.ModelID || s.activeModel.Effort != h.Effort {
		s.mu.Unlock()
		return ErrNoPendingTurn
	}
	copy := *p
	copy.Actor.Epoch++
	p.ID = rand.Text()
	req := SendRequest{resume: &copy, Text: h.Text, Parts: cloneParts(h.UserParts), Instructions: h.Instructions, WorkingDir: h.WorkingDir, Tools: h.Tools, NextPromptState: h.PromptState, Shape: h.Shape, ServiceTier: h.ServiceTier, ClientMessageID: rand.Text(), RetryInterval: 5 * time.Second}
	s.mu.Unlock()
	return s.executeTurn(ctx, req, emit, false, false, false)
}

// Actor snapshots the live execution identity under the admission lock.
// Actor 在准入锁内读取当前执行身份。
func (s *Session) Actor() core.AgentRef { s.mu.Lock(); defer s.mu.Unlock(); return s.liveActor }

// Interact rejects responses from another epoch and keeps model questions separate from permissions.
// Interact 拒绝其他代次的答复，隔离模型提问与执行权限。
func (r *TurnRun) Interact(ctx context.Context, req provider.InteractionRequest) (provider.InteractionDecision, error) {
	if r.Host.Actor() != r.Actor || r.Options.OnInteract == nil {
		return provider.InteractionDecision{Action: provider.ActionCancel}, context.Canceled
	}
	waiting, ok, no := core.KindHarnessQuestion, core.KindHarnessAnswered, core.KindHarnessQuestionCancelled
	if req.Kind == provider.InteractionPermission {
		waiting, ok, no = core.KindHarnessPermissionRequested, core.KindHarnessPermissionGranted, core.KindHarnessPermissionDenied
	}
	payload := interactionState{Agent: r.Actor, Step: len(r.Refs), ID: req.CallID}
	_ = r.Host.Publish(r.Emit, waiting, payload)
	d, e := r.Options.OnInteract(ctx, req)
	if r.Host.Actor() != r.Actor || ctx.Err() != nil {
		return provider.InteractionDecision{Action: provider.ActionCancel}, context.Canceled
	}
	accepted := req.Kind == provider.InteractionQuestion && d.Action == provider.ActionAnswer || req.Kind == provider.InteractionPermission && (d.Action == provider.ActionApprove || d.Action == provider.ActionApproveAlways)
	if e != nil || !accepted {
		ok = no
	}
	_ = r.Host.Publish(r.Emit, ok, payload)
	return d, e
}

// interactionState carries only the identity needed to update the active status.
// interactionState 仅携带刷新活跃状态所需的身份信息。
type interactionState struct {
	Agent core.AgentRef `json:"agent"`
	Step  int           `json:"step"`
	ID    string        `json:"id"`
}
