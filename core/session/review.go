package session

import (
	"context"
	"crypto/rand"
	"slices"
	"sync"
	"wittycode/core"
	"wittycode/core/lattice"
	"wittycode/core/provider"
)

// ReviewBuffer isolates one read-only, ephemeral task. It owns neither shards nor a session directory.
// ReviewBuffer 隔离临时只读任务，不持有分片和独立会话目录。
type ReviewBuffer struct {
	mu      sync.Mutex
	parent  core.AgentRef
	sid     core.SessionID
	input   []byte
	release func()
	done    bool
}

// NewReviewBuffer copies only explicitly supplied input under the shared host budget.
// NewReviewBuffer 仅复制显式提供的输入，计入宿主共享额度。
func (r *TurnRun) NewReviewBuffer(input []byte) (*ReviewBuffer, error) {
	if r.Host == nil || len(input) > lattice.StepLimit || r.Actor != r.Host.Actor() {
		return nil, ErrInvalidConfig
	}
	sid, e := core.NewSessionID()
	if e != nil {
		return nil, e
	}
	release, e := r.Host.Pool().Reserve(uint64(len(input)) + 256)
	if e != nil {
		return nil, e
	}
	return &ReviewBuffer{parent: r.Actor, sid: sid, input: slices.Clone(input), release: release}, nil
}

// Close discards temporary input exactly once after a stop or successful handoff.
// Close 在停止或交接后恰好释放一次私有输入。
func (b *ReviewBuffer) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.done {
		b.done = true
		clear(b.input)
		b.input = nil
		b.release()
	}
}

// Submit queues only the final report for the parent turn's next safe boundary.
// Submit 仅将最终报告交给父回合的下一个安全边界，禁止复用审查上下文。
func (b *ReviewBuffer) Submit(ctx context.Context, s *Session, result string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done || s.Actor() != b.parent || result == "" || len(result) > lattice.StepLimit {
		return ErrInvalidConfig
	}
	if _, e := s.ValidateUserMessageSize([]provider.Part{{Kind: provider.PartText, Text: result}}); e != nil {
		return e
	}
	_, ok, e := s.Admit(ctx, &SendRequest{Text: result, ClientMessageID: rand.Text(), Intent: GuideTurn, TargetTurn: b.parent.TurnID, review: true}, false)
	if e != nil {
		return e
	}
	if !ok {
		return ErrInvalidConfig
	}
	b.done = true
	clear(b.input)
	b.input = nil
	b.release()
	return nil
}
