// Context projection, budgeted rolling summaries and resumable local progress.
// 会话历史投影、按预算分段的累计摘要及本地续算。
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
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// ContextPolicy is copied with a submission, including a queued steer.
// ContextPolicy 随本次提交固定，排队引导同样保留其值。
type ContextPolicy struct {
	UseLongContextThreshold bool
	MaskDisabled            bool
	KeepTurns               *int
	Retries                 *int
	Interval                time.Duration
}

// WindowBudget keeps physical model capabilities independent of the effective window.
// WindowBudget 将物理能力与请求采用的有效窗口分开。
type WindowBudget struct {
	Raw, Threshold, Window, Limit, Target, Summary, Chunk int
}

// ResolveWindowBudget applies a positive per-model threshold without enlarging the window.
// ResolveWindowBudget 仅使用目标模型有效正阈值收窄窗口。
func ResolveWindowBudget(t SwitchTarget, threshold bool, percent int) WindowBudget {
	t = enrichSwitchTarget(t)
	w := t.ContextWindow
	if threshold && t.Caps.LongContextThreshold > 0 {
		w = min(w, t.Caps.LongContextThreshold)
	}
	if percent < 50 || percent > 95 {
		percent = 85
	}
	return WindowBudget{Raw: t.ContextWindow, Threshold: t.Caps.LongContextThreshold, Window: w, Limit: w * percent / 100, Target: max(w/10, min(w*4/10, 32000)), Summary: min(4000, w/16), Chunk: min(150000, max(12000, w*4/10))}
}

// projection uses the same optional turn protection at preview and dispatch.
// projection 在预检与实际发送使用相同的原文保护范围。
func (p ContextPolicy) projection(src []provider.Message, state *capsule.PromptState, active bool) capsule.Projection {
	opts := capsule.ProjectionOptions{Disabled: p.MaskDisabled, Keep: 1, ActiveTurn: active}
	if p.KeepTurns != nil {
		opts.Keep = *p.KeepTurns
	}
	if state != nil {
		opts.Seen = state.SeenAttachments
	}
	return capsule.Project(src, opts)
}

// compactCheckpoint contains no authentication or send permission.
// compactCheckpoint 只记录已完成的摘要进度，不含任何发送授权。
type compactCheckpoint struct {
	Digest          [32]byte
	TurnID          string
	Base            [32]byte
	Candidate       []provider.Message `json:",omitempty"`
	TurnSeq         uint32
	StepEnd         int
	Version         int
	SID             core.SessionID
	JobID, ModelID  string
	Effort          provider.Effort
	Budget          WindowBudget
	Prefix          [32]byte
	Next, Completed int
	EstimatedTotal  int
	Summary         string
	Phase           string
	Live            []provider.Message `json:",omitempty"`
}

// CompactProgress is a non-sensitive snapshot for reconnecting clients.
// CompactProgress 是重连后仍可使用的不带正文的进度快照。
type CompactProgress struct {
	JobID          string `json:"jobId"`
	Phase          string `json:"phase"`
	Completed      int    `json:"completed"`
	EstimatedTotal int    `json:"estimatedTotal"`
	Attempt        int    `json:"attempt,omitempty"`
	Resumable      bool   `json:"resumable"`
	Reason         string `json:"reason,omitempty"`
}

// CompressionProgress returns a copy without exposing the mutable job state.
// CompressionProgress 返回当前压缩状态的只读副本。
func (s *Session) CompressionProgress() *CompactProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.progress == nil {
		return nil
	}
	cp := *s.progress
	return &cp
}

// publishCompact updates the progress visible in the session detail and stream.
// publishCompact 同时更新会话详情和实时事件中的进度。
func (s *Session) publishCompact(bridge *StreamBridge, p CompactProgress) {
	s.mu.Lock()
	if s.deleted || s.state == StateClosed {
		s.mu.Unlock()
		return
	}
	if p.Phase == "done" {
		s.progress = nil
	} else {
		s.progress = &p
	}
	s.mu.Unlock()
	if p.Phase != "done" {
		_ = bridge.EmitEvent(core.KindCapsuleCompactProgress, p)
	}
}

// loadCheckpoint verifies the structural constraints before any job can reuse the file.
// loadCheckpoint 在复用前校验断点的会话归属和结构。
func (s *Session) loadCheckpoint() compactCheckpoint {
	path, _ := s.mgr.cfg.Local.SessionCheckpoint(s.sid)
	var cp compactCheckpoint
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &cp) != nil || cp.SID != s.sid || cp.Digest != checkpointDigest(cp) || cp.Version != 1 || cp.JobID == "" || cp.Completed <= 0 || cp.Next <= 0 || cp.Summary == "" {
		return compactCheckpoint{}
	}
	return cp
}

// checkpoint persists only completed work, under the same lock as deletion.
// checkpoint 在删除互斥区内原子保存已完成的段。
func (s *Session) checkpoint(cp compactCheckpoint) error {
	path, err := s.mgr.cfg.Local.SessionCheckpoint(s.sid)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleted || s.state == StateClosed {
		return ErrSessionClosed
	}
	cp.Digest = checkpointDigest(cp)
	return privateJSON(path, cp)
}

// finishCheckpoint retires only the committed instance, never a newer operation.
// finishCheckpoint 仅清理本次成功提交对应的断点。
func (s *Session) finishCheckpoint(job string) {
	path, _ := s.mgr.cfg.Local.SessionCheckpoint(s.sid)
	s.mu.Lock()
	defer s.mu.Unlock()
	if cp := s.loadCheckpoint(); cp.JobID == job {
		_ = os.Remove(path)
	}
	s.progress = nil
}

// compactPlan separates the source of truth from the sanitized view being summarized.
// compactPlan 分离原始快照与本次计划实际计量的模型副本。
type compactPlan struct {
	generation          *uint64
	turnID              string
	source, older, tail []provider.Message
	budget              WindowBudget
	target              SwitchTarget
	policy              ContextPolicy
	fixed               int
	job                 string
	live                []provider.Message
	step                int
}

// planContext selects only legal boundaries, preserving a live user's exact instruction.
// planContext 选择工具配对完整的边界，保留运行中回合的用户原话。
func planContext(src, view []provider.Message, target SwitchTarget, b WindowBudget, policy ContextPolicy, fixed int, active bool) (compactPlan, error) {
	plan := compactPlan{source: src, target: target, budget: b, policy: policy, fixed: fixed}
	room := max(b.Window/25, b.Target-b.Summary-fixed-min(500, b.Window/100))
	old, tail, err := capsule.SplitHistory(view, room, active)
	if err != nil {
		return plan, err
	}
	if fixed+capsule.EstimateMessagesTokens(tail)+b.Summary+12 > b.Limit && !active {
		old, tail = view, nil
	}
	if len(old) == 1 && capsule.SummaryText(old[0]) != "" {
		old = nil
	}
	plan.older = old
	plan.tail = tail
	return plan, nil
}

// summaryTask holds a tool-paired input segment for a single model request.
// summaryTask 保存可独立交给摘要器的连续输入组。
type summaryTask struct {
	parts       []provider.Message
	cost, bytes int
}

// summaryTasks preserves every input range; only standalone text can be subdivided.
// summaryTasks 保持所有区间连续，只有独立文本允许按字符边界拆分。
func summaryTasks(src []provider.Message, b WindowBudget, agent bool) ([]summaryTask, error) {
	ends, err := capsule.StepEnds(src)
	if err != nil {
		return nil, err
	}
	var tasks []summaryTask
	maxTok := min(b.Chunk/4, b.Window-2*b.Summary-110)
	if maxTok < 8 {
		return nil, errors.New("window too small for a summary")
	}
	maxBytes := int(^uint(0) >> 1)
	if agent {
		maxBytes = 140 * 1024
	}
	add := func(msgs []provider.Message) {
		n := 0
		if agent {
			raw, _ := json.Marshal(msgs)
			n = len(raw)
		}
		tasks = append(tasks, summaryTask{msgs, capsule.EstimateMessagesTokens(msgs), n})
	}
	start := 0
	for _, end := range ends {
		group := src[start:end]
		start = end
		if len(group) == 1 && len(group[0].Parts) > 1 && (capsule.EstimateMessageTokens(group[0]) > maxTok || agent) {
			plain := true
			for _, part := range group[0].Parts {
				if part.Kind == provider.PartToolCall || part.Kind == provider.PartToolResult {
					plain = false
					break
				}
			}
			if plain {
				for _, part := range group[0].Parts {
					parts, e := summaryTasks([]provider.Message{{Role: group[0].Role, Parts: []provider.Part{part}}}, b, agent)
					if e != nil {
						return nil, e
					}
					tasks = append(tasks, parts...)
				}
				continue
			}
		}
		if len(group) != 1 || len(group[0].Parts) != 1 || group[0].Parts[0].Kind != provider.PartText {
			add(group)
			continue
		}
		text := group[0].Parts[0].Text
		if capsule.EstimateTokens(text)+4 <= maxTok && len(text) <= maxBytes {
			add(group)
			continue
		}
		for len(text) > 0 {
			n, ascii, non := 0, 0, 0
			for i, r := range text {
				if r < 128 {
					ascii++
				} else {
					non++
				}
				if (ascii+3)/4+(3*non+1)/2+4 > maxTok || i >= maxBytes/2 {
					n = i
					break
				}
			}
			if n == 0 {
				n = len(text)
			}
			add([]provider.Message{{Role: group[0].Role, Parts: []provider.Part{{Kind: provider.PartText, Text: text[:n]}}}})
			text = text[n:]
		}
	}
	return tasks, nil
}

// summaryInput joins a continuous run of tasks without losing role boundaries.
// summaryInput 拼接连续的消息组，保留角色顺序。
func summaryInput(tasks []summaryTask) []provider.Message {
	var msgs []provider.Message
	for _, t := range tasks {
		msgs = append(msgs, t.parts...)
	}
	return msgs
}

// coveredPrefix binds the summary to its exact source, including the previous summary.
// coveredPrefix 将已处理范围及前次摘要共同绑定到断点。
func coveredPrefix(prior string, tasks []summaryTask) [32]byte {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(prior)
	for _, t := range tasks {
		_ = enc.Encode(t.parts)
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// nextSegment reserves both the carried summary and the new summary output.
// nextSegment 为累计摘要、固定指令及本次输出同时留足空间。
func nextSegment(tasks []summaryTask, start int, b WindowBudget, carry string) int {
	room := min(b.Chunk, b.Window-b.Summary-capsule.EstimateTokens(carry)-100)
	bytesLeft := 156*1024 - len(carry)
	end := start
	for end < len(tasks) && tasks[end].cost <= room && tasks[end].bytes <= bytesLeft {
		room -= tasks[end].cost
		bytesLeft -= tasks[end].bytes
		end++
	}
	return end
}

// retryableSummary distinguishes temporary failures from permanent model errors.
// retryableSummary 仅重试临时故障和明确可恢复的响应。
func retryableSummary(err error) bool {
	var e *provider.Error
	return errors.Is(err, context.DeadlineExceeded) || provider.IsRetryable(err) || errors.As(err, &e) && (e.Kind == provider.ErrNetwork || e.Kind == provider.ErrRateLimit || e.StatusCode >= 500)
}

// summarize stages all segments before publication, retaining the last successful prefix on failure.
// summarize 提交前逐段暂存累计摘要，失败时仅保留最后成功的前缀。
func (s *Session) summarize(ctx context.Context, p *compactPlan, sum capsule.Summarizer, bridge *StreamBridge) (candidate []provider.Message, err error) {
	generation := s.modelGeneration()
	p.generation = &generation
	old := p.older
	if len(old) == 0 {
		return nil, nil
	}
	prior := ""
	if prior = capsule.SummaryText(old[0]); prior != "" {
		old = old[1:]
	}
	if len(old) == 0 {
		return nil, nil
	}
	agent := false
	if sw := s.mgr.cfg.Switcher; sw != nil {
		prefix, _ := sw.BackendOf(p.target.ModelID)
		_, agent = sw.AgentBackend(prefix)
	}
	tasks, err := summaryTasks(old, p.budget, agent)
	if err != nil {
		return nil, err
	}
	effort := resolveNormalCompactEffort(p.target)
	cp := s.loadCheckpoint()
	if cp.TurnID != p.turnID || cp.ModelID != p.target.ModelID || cp.Effort != effort || cp.Budget != p.budget || cp.Next > len(tasks) || cp.Next <= 0 || cp.Completed > cp.Next || cp.Prefix != coveredPrefix(prior, tasks[:cp.Next]) || capsule.EstimateTokens(cp.Summary) > p.budget.Summary {
		cp = compactCheckpoint{SID: s.sid, Version: 1, ModelID: p.target.ModelID, Effort: effort, Budget: p.budget, JobID: rand.Text(), Summary: prior}
	}
	p.job = cp.JobID
	cp.Live = p.live
	cp.TurnID = p.turnID
	cp.Base = capsule.MessageDigest(p.source)
	cp.Phase = "running"
	progress := CompactProgress{JobID: cp.JobID, Completed: cp.Completed, EstimatedTotal: cp.Completed, Resumable: cp.Completed > 0}
	defer func() {
		if err != nil {
			progress.Phase = "paused"
			progress.Reason = "summary_failed"
			if errors.Is(err, context.Canceled) {
				progress.Reason = "stopped"
			}
			s.publishCompact(bridge, progress)
		}
	}()
	for i := cp.Next; i < len(tasks); {
		end := nextSegment(tasks, i, p.budget, "")
		if end <= i {
			return nil, errors.New("one complete tool group exceeds the summary budget")
		}
		progress.EstimatedTotal++
		i = end
	}
	retries, delay := 3, 5*time.Second
	if p.policy.Retries != nil {
		retries = max(0, min(*p.policy.Retries, 10))
	}
	if p.policy.Interval > 0 {
		delay = p.policy.Interval
	}
	if sum == nil {
		if s.mgr.cfg.Switcher == nil {
			return nil, ErrInvalidConfig
		}
		summaryTarget := p.target
		summaryTarget.ContextWindow = p.budget.Window
		sum = newTargetModelSummarizer(s.mgr.cfg.Switcher, summaryTarget, effort)
	}
	for cp.Next < len(tasks) {
		end := nextSegment(tasks, cp.Next, p.budget, cp.Summary)
		if end <= cp.Next {
			return nil, errors.New("no space for a complete step and previous summary")
		}
		var summary string
		for attempt := 0; ; attempt++ {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			progress.Attempt = attempt + 1
			progress.Phase = "running"
			s.publishCompact(bridge, progress)
			call := capsule.SummarizeRequest{SessionID: s.sid, ModelID: p.target.ModelID, Effort: effort, TargetTokens: p.budget.Summary, PreviousBrief: cp.Summary, Messages: summaryInput(tasks[cp.Next:end])}
			summary, err = sum.Summarize(ctx, call)
			if generation != s.modelGeneration() {
				return nil, errors.New("selection changed during compaction")
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			summary = strings.TrimSpace(summary)
			bad := err == nil && (summary == "" || capsule.EstimateTokens(summary) > p.budget.Summary)
			if err == nil && !bad {
				break
			}
			if bad {
				err = errors.New("empty or oversized summary")
			}
			var pe *provider.Error
			oversize := errors.As(err, &pe) && (pe.Kind == provider.ErrContextLimit || pe.StatusCode == 413)
			if attempt >= retries || (!oversize && !bad && !retryableSummary(err)) {
				return nil, err
			}
			if oversize {
				if end-cp.Next < 2 {
					return nil, err
				}
				end = cp.Next + (end-cp.Next)/2
				progress.EstimatedTotal++
				continue
			}
			progress.Phase = "waiting"
			s.publishCompact(bridge, progress)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		cp.EstimatedTotal = max(progress.EstimatedTotal, cp.Completed+1)
		if end == len(tasks) {
			cp.EstimatedTotal = cp.Completed + 1
		}
		cp.Next = end
		cp.Summary = summary
		cp.Completed++
		cp.Prefix = coveredPrefix(prior, tasks[:end])
		if err = s.checkpoint(cp); err != nil {
			return nil, err
		}
		progress.Completed = cp.Completed
		progress.Resumable = true
		progress.EstimatedTotal = max(progress.Completed, progress.EstimatedTotal)
		if end == len(tasks) {
			progress.EstimatedTotal = progress.Completed
		}
		progress.Phase = "saved"
		s.publishCompact(bridge, progress)
		if err = ctx.Err(); err != nil {
			return nil, err
		}
	}
	var seen map[string]capsule.SeenAttachment
	if h, e := s.cap.Header(); e == nil && h.PromptState != nil {
		seen = h.PromptState.SeenAttachments
	}
	room := p.budget.Limit - p.fixed - capsule.EstimateMessagesTokens(p.tail) - capsule.EstimateTokens(cp.Summary) - 14
	hints := capsule.RecoveryHints(old, seen, room)
	candidate = append([]provider.Message{capsule.SummaryMessage(cp.Summary + hints)}, p.tail...)
	if p.fixed+capsule.EstimateMessagesTokens(candidate) > p.budget.Limit {
		return nil, fmt.Errorf("candidate exceeds %d token limit", p.budget.Limit)
	}
	return candidate, nil
}

// commitPlan is the only publication point for live desktop and headless requests.
// commitPlan 是桌面端及无头请求的唯一正式提交点。
func (s *Session) commitPlan(ctx context.Context, p compactPlan, candidate []provider.Message, bridge *StreamBridge) (capsule.CompactResult, error) {
	before, after := capsule.EstimateMessagesTokens(p.source), capsule.EstimateMessagesTokens(candidate)
	if len(candidate) == 0 || after >= before {
		return capsule.CompactResult{}, fmt.Errorf("compaction produced no savings (%d to %d)", before, after)
	}
	if p.fixed+after > p.budget.Limit {
		return capsule.CompactResult{}, fmt.Errorf("compaction exceeds budget %d", p.budget.Limit)
	}
	req := capsule.CompactRequest{ModelID: p.target.ModelID, Effort: resolveNormalCompactEffort(p.target), CommitID: p.job, StepEnd: p.step}
	s.modelMu.Lock()
	if p.generation != nil && *p.generation != s.modelGeneration() {
		s.modelMu.Unlock()
		return capsule.CompactResult{}, errors.New("selection changed before compaction commit")
	}
	res, err := s.cap.CommitContext(ctx, req, p.source, candidate, before, after)
	s.modelMu.Unlock()
	if err != nil {
		return res, err
	}
	s.finishCheckpoint(p.job)
	if sw := s.mgr.cfg.Switcher; sw != nil {
		sw.ClearRemoteSession(string(s.sid))
	}
	_ = bridge.EmitEvent(core.KindCapsuleCompactDone, CompactPayload{ModelID: req.ModelID, Effort: req.Effort, TokensBefore: before, TokensAfter: after})
	return res, nil
}

// ErrCompactConfirmation requires an independent, single-use permission.
// ErrCompactConfirmation 表示缺少有效的仅本次压缩授权。
var ErrCompactConfirmation = errors.New("compaction confirmation is required or has expired")

// authorizeCompact checks the same immutable input at preview and dispatch.
// authorizeCompact 在预检与执行时核对同一份待发内容，仅执行时消费授权。
func (s *Session) authorizeCompact(req SendRequest, target SwitchTarget, b WindowBudget, hist []provider.Message, prompt PromptResolution, strip, preview bool) (string, error) {
	body, err := json.Marshal([]any{req.Operation, req.ClientMessageID, req.retry.id, req.retry.permission, strip, target.ModelID, target.Effort, b, req.WorkingDir, req.Policy, req.Tools, hist, prompt.Instructions, prompt.DeveloperUpdate, prompt.UserParts, prompt.FreshUserParts, prompt.AttachmentRefs})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if preview && req.CompactVersion == "" {
		s.compactPermit = retryPermit{version: rand.Text(), binding: hash}
		return s.compactPermit.version, nil
	}
	if req.CompactVersion == "" || s.compactPermit.version != req.CompactVersion || s.compactPermit.binding != hash {
		return "", ErrCompactConfirmation
	}
	if !preview {
		s.compactPermit = retryPermit{}
	}
	return "", nil
}

// agentSummaryInput puts all evidence into the new turn, outside the bounded ACP resume preamble.
// agentSummaryInput 将连续证据放入独立摘要请求，避开 ACP 普通历史前言的裁剪。
func agentSummaryInput(messages []provider.Message) ([]provider.Message, error) {
	var parts []provider.Part
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			parts = append(parts, provider.Part{Kind: provider.PartText, Text: b.String()})
			b.Reset()
		}
	}
	for _, m := range messages {
		fmt.Fprintf(&b, "[%s]\n", m.Role)
		for _, p := range m.Parts {
			switch {
			case p.Kind == provider.PartText:
				b.WriteString(p.Text)
			case p.ToolCall != nil:
				fmt.Fprintf(&b, "[call %s %s] %s", p.ToolCall.ID, p.ToolCall.Name, p.ToolCall.Arguments)
			case p.ToolResult != nil:
				fmt.Fprintf(&b, "[result %s %s] %s", p.ToolResult.CallID, p.ToolResult.Name, p.ToolResult.Output)
			case p.Reasoning != nil:
				b.WriteString(p.Reasoning.Text)
			case p.Image != nil:
				flush()
				parts = append(parts, p)
			}
			b.WriteByte('\n')
		}
	}
	if b.Len() > 160*1024 {
		return nil, &provider.Error{Kind: provider.ErrContextLimit, StatusCode: 413, Message: "summary exceeds ACP turn size"}
	}
	flush()
	return []provider.Message{{Role: provider.RoleUser, Parts: parts}}, nil
}

// checkpointDigest detects incomplete or modified local state before resumption.
// checkpointDigest 校验断点内容完整性，损坏时丢弃进度并从原始历史重算。
func checkpointDigest(cp compactCheckpoint) [32]byte {
	cp.Digest = [32]byte{}
	data, _ := json.Marshal(cp)
	return sha256.Sum256(data)
}

// pauseOnFailure ensures all noncommitting operations settle the progress UI.
// pauseOnFailure 确保复核或提交失败也会结束界面中的运行状态。
func (s *Session) pauseOnFailure(bridge *StreamBridge) {
	if p := s.CompressionProgress(); p != nil && p.Phase != "paused" && p.Phase != "staged" {
		p.Phase = "paused"
		p.Reason = "not_committed"
		s.publishCompact(bridge, *p)
	}
}

// modelGeneration snapshots the latest selection without keeping the lock over a model call.
// modelGeneration 获取当前选型版本，摘要请求期间不持锁。
func (s *Session) modelGeneration() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingModelSeq
}
