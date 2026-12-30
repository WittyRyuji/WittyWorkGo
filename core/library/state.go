package library

import (
	"context"
	"slices"
	"wittycode/core"
)

// turnKey separates logical identity from the execution fence.
// turnKey 将逻辑任务身份和执行代次分离。
type turnKey struct {
	sid   core.SessionID
	agent core.AgentID
	turn  core.TurnID
}

// key identifies the logical turn across resumptions.
// key 标识多次恢复尝试对应的同一逻辑回合。
func key(a core.AgentRef) turnKey { return turnKey{sid: a.SessionID, agent: a.AgentID, turn: a.TurnID} }

// requestKey prevents duplicate admission within an attempt.
// requestKey 防止同一执行代次重复准入。
type requestKey struct {
	agent core.AgentRef
	id    RequestID
}

// entry stays live during off-lock inspection and journal writes.
// entry 在锁外核对文件与写入记录期间保持独占资格。
type entry struct {
	req       BorrowRequest
	targets   []target
	grant     BorrowGrant
	before    map[string]FileVersion
	finishing bool
	cancelled bool
}

// claim outlives individual calls until the owning turn ends.
// claim 在单次调用后持续有效，直至持有回合结束。
type claim struct {
	target  target
	agent   core.AgentRef
	version FileVersion
	notify  func(Event)
}

// review keeps a durable uncertain scope separate from mutable ownership.
// review 将持久化存疑范围与可变所有权分开。
type review struct {
	targets []target
	record  Record
	busy    bool
}

// event invokes the observer only outside the scheduler lock.
// event 仅在调度锁外调用观察者。
func (e *entry) event(k core.WittyKind, t target) {
	if e.req.Notify != nil {
		e.req.Notify(Event{Kind: k, Agent: e.req.Agent, RequestID: e.req.ID, Resource: t.resource()})
	}
}

// signalLocked wakes waiters to recompute conflicts from the new generation.
// signalLocked 唤醒等待者，使其按最新一代状态重新计算冲突。
func (l *Library) signalLocked() {
	l.generation++
	close(l.wake)
	l.wake = make(chan struct{})
}

// retiredLocked tests a grant against closed turns and higher execution epochs.
// retiredLocked 检查回合是否已结束或已被新的执行代次取代。
func (l *Library) retiredLocked(a core.AgentRef) bool {
	return l.deleted[a.SessionID] || l.closed[a] || a.Epoch < l.epochs[key(a)]
}

// Snapshot returns independent data for a single file, including ancestor grants.
// Snapshot 返回单文件独立状态副本，包含祖先范围的许可。
func (l *Library) Snapshot(root, path string) (FileState, error) {
	t, err := resolve(root, ResourceAccess{Path: path})
	if err != nil {
		return FileState{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	state := FileState{Resource: t.resource(), Generation: l.generation}
	for _, c := range l.owners {
		if overlaps(c.target, t) {
			state.Owner = c.agent
			state.Version = c.version
		}
	}
	for _, r := range l.reviews {
		if intersects(r.targets, []target{t}, false) {
			state.Review = true
		}
	}
	for id, e := range l.grants {
		for _, a := range e.targets {
			if !overlaps(t, a) {
				continue
			}
			if a.Write {
				state.Writer = id
				state.Owner = e.req.Agent
			} else {
				state.Readers = append(state.Readers, id)
			}
		}
	}
	slices.Sort(state.Readers)
	for _, e := range l.queue {
		if intersects(e.targets, []target{t}, false) {
			state.WaitQueue = append(state.WaitQueue, e.req.ID)
		}
	}
	return state, nil
}

// EndTurn fences new access, waits for in-flight work, then returns all claims.
// EndTurn 先阻止新准入，再等待在途操作停止，最后归还所有权。
func (l *Library) EndTurn(ctx context.Context, a core.AgentRef) error {
	l.mu.Lock()
	l.closed[a] = true
	l.signalLocked()
	for {
		active := false
		for _, e := range l.grants {
			if e.req.Agent == a {
				active = true
				break
			}
		}
		if !active {
			break
		}
		ch := l.wake
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
		l.mu.Lock()
	}
	released := l.detachLocked(a)
	l.signalLocked()
	l.mu.Unlock()
	notifyReleased(a, released)
	return nil
}

// detachLocked removes claims and duplicate-request state only after the last operation.
// detachLocked 仅在最后一个在途操作停止后移除归属和请求去重记录。
func (l *Library) detachLocked(a core.AgentRef) []claim {
	var released []claim
	l.owners = slices.DeleteFunc(l.owners, func(c claim) bool {
		if c.agent != a {
			return false
		}
		released = append(released, c)
		return true
	})
	for k := range l.seen {
		if k.agent == a {
			delete(l.seen, k)
		}
	}
	return released
}

// finishGrantLocked also completes teardown when the original waiter already timed out.
// finishGrantLocked 在原回收调用者超时后仍由最后一个许可完成归还，避免旧归属复活。
func (l *Library) finishGrantLocked(g BorrowGrant) []claim {
	delete(l.grants, g.ID)
	l.signalLocked()
	if !l.closed[g.Agent] {
		return nil
	}
	for _, active := range l.grants {
		if active.req.Agent == g.Agent {
			return nil
		}
	}
	return l.detachLocked(g.Agent)
}

// notifyReleased runs observers without holding the scheduler lock.
// notifyReleased 在调度锁外发送归还通知。
func notifyReleased(a core.AgentRef, released []claim) {
	for _, c := range released {
		if c.notify == nil {
			continue
		}
		c.notify(Event{Agent: a, Kind: core.KindLibraryReleased, Resource: c.target.resource()})
		c.notify(Event{Agent: a, Kind: core.KindLibraryFree, Resource: c.target.resource()})
	}
}

// ResumeTurn fences stale callbacks while retaining previously confirmed ownership.
// ResumeTurn 撤销旧回调资格并移交已确认所有权，不开放中间抢占窗口。
func (l *Library) ResumeTurn(old, next core.AgentRef) error {
	if key(old) != key(next) || old.Epoch == 0 || old.Epoch+1 != next.Epoch {
		return ErrStale
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.deleted[old.SessionID] || l.epochs[key(old)] > old.Epoch {
		return ErrStale
	}
	for _, g := range l.grants {
		if g.req.Agent == old {
			return ErrRunning
		}
	}
	for _, q := range l.queue {
		if q.req.Agent == old {
			return ErrRunning
		}
	}
	for i, c := range l.owners {
		if c.agent == old {
			l.owners[i].agent = next
		}
	}
	l.closed[old] = true
	l.epochs[key(next)] = next.Epoch
	l.signalLocked()
	return nil
}
