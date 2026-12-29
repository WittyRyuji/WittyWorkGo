package library

import (
	"context"
	"errors"
	"slices"
	"wittycode/core"
)

// intersects tests atomic requests and optionally treats concurrent reads as compatible.
// intersects 检查整组资源交集，可允许并行读取。
func intersects(a, b []target, conflict bool) bool {
	for _, x := range a {
		for _, y := range b {
			if (!conflict || x.Write || y.Write) && overlaps(x, y) {
				return true
			}
		}
	}
	return false
}

// blockersLocked includes queued predecessors. A holder may finish its own file.
// blockersLocked 将排队前驱纳入等待关系，持有者可继续完成已有文件的操作。
func (l *Library) blockersLocked(e *entry) map[core.AgentRef]bool {
	out := make(map[core.AgentRef]bool)
	for _, running := range l.grants {
		if intersects(e.targets, running.targets, true) {
			out[running.req.Agent] = true
		}
	}
	for _, t := range e.targets {
		owned := false
		for _, c := range l.owners {
			if !overlaps(c.target, t) {
				continue
			}
			if c.agent == e.req.Agent {
				if !t.Tree {
					owned = true
				}
			} else if t.Write {
				out[c.agent] = true
			}
		}
		for _, prev := range l.queue {
			if prev == e {
				break
			}
			if owned && prev.req.Agent != e.req.Agent {
				continue
			}
			if intersects([]target{t}, prev.targets, true) {
				out[prev.req.Agent] = true
			}
		}
	}
	return out
}

// cycleLocked refuses the newest edge that closes a cross-agent wait cycle.
// cycleLocked 拒绝刚刚闭合跨执行者等待环的最新请求。
func (l *Library) cycleLocked(e *entry, blocks map[core.AgentRef]bool) bool {
	visited := make(map[core.AgentRef]bool)
	var reaches func(core.AgentRef) bool
	reaches = func(a core.AgentRef) bool {
		if a == e.req.Agent {
			return true
		}
		if visited[a] {
			return false
		}
		visited[a] = true
		for _, w := range l.queue {
			if w.req.Agent != a {
				continue
			}
			for b := range l.blockersLocked(w) {
				if b != a && reaches(b) {
					return true
				}
			}
		}
		return false
	}
	for a := range blocks {
		if a != e.req.Agent && reaches(a) {
			return true
		}
	}
	return false
}

// removeLocked unlinks one waiter without disturbing FIFO order.
// removeLocked 在保持队列顺序的前提下移除指定等待者。
func (l *Library) removeLocked(e *entry) {
	if i := slices.Index(l.queue, e); i >= 0 {
		l.queue = slices.Delete(l.queue, i, i+1)
		l.signalLocked()
	}
}

// Cancel removes an unstarted request, including a blocked queue head.
// Cancel 移除尚未执行的请求，包括被阻塞的队首。
func (l *Library) Cancel(a core.AgentRef, id RequestID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.queue {
		if e.req.Agent == a && e.req.ID == id {
			e.cancelled = true
			l.removeLocked(e)
			return true
		}
	}
	return false
}

// wait reserves all requested paths at a single linearization point.
// wait 在同一个临界点预留所有请求路径。
func (l *Library) wait(ctx context.Context, e *entry) error {
	a := e.req.Agent
	l.mu.Lock()
	id := requestKey{agent: a, id: e.req.ID}
	if l.retiredLocked(a) || l.seen[id] {
		l.mu.Unlock()
		return ErrStale
	}
	if prev := l.epochs[key(a)]; prev != 0 && a.Epoch > prev {
		old := a
		old.Epoch = prev
		if !l.closed[old] {
			l.mu.Unlock()
			return ErrStale
		}
	}
	l.epochs[key(a)] = a.Epoch
	l.seen[id] = true
	l.queue = append(l.queue, e)
	queued := false
	for {
		err := ctx.Err()
		if e.cancelled {
			err = context.Canceled
		}
		if l.retiredLocked(a) {
			err = ErrStale
		}
		for _, r := range l.reviews {
			if intersects(e.targets, r.targets, true) {
				err = ErrReview
				break
			}
		}
		blocked := l.blockersLocked(e)
		if err == nil && !queued && l.cycleLocked(e, blocked) {
			err = ErrDeadlock
		}
		if err != nil || len(blocked) == 0 {
			l.removeLocked(e)
			if err == nil {
				e.grant = BorrowGrant{ID: BorrowID(l.generation), Generation: l.generation, Agent: a, RequestID: e.req.ID}
				l.grants[e.grant.ID] = e
			}
			l.mu.Unlock()
			if queued && err == nil {
				e.event(core.KindLibraryAwakened, e.targets[0])
			}
			return err
		}
		ch := l.wake
		l.mu.Unlock()
		if !queued {
			e.event(core.KindLibraryQueued, e.targets[0])
			if e.req.Waiting != nil {
				e.req.Waiting()
			}
			queued = true
		}
		select {
		case <-ctx.Done():
		case <-ch:
		}
		l.mu.Lock()
	}
}

// failureKind classifies a rejected request for the host observer.
// failureKind 为宿主观察者区分申请失败的原因。
func failureKind(err error) core.WittyKind {
	switch {
	case errors.Is(err, context.Canceled):
		return core.KindLibraryCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return core.KindLibraryTimedOut
	case errors.Is(err, ErrConflict):
		return core.KindLibraryVersionConflict
	case errors.Is(err, ErrDeadlock):
		return core.KindLibraryDeadlock
	case errors.Is(err, ErrScope):
		return core.KindLibraryScopeConflict
	case errors.Is(err, ErrStale):
		return core.KindLibraryRevoked
	default:
		return core.KindLibraryDenied
	}
}
