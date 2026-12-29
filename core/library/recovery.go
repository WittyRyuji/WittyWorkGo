package library

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"wittycode/core"
)

// Recover restores barriers before any agent can enter the shared manager.
// Recover 在共享管理器对外提供准入前恢复写入屏障。
func (l *Library) Recover(r Record) error {
	if !r.Finished {
		r.Pending = slices.Clone(r.Scope)
	}
	if len(r.Pending) == 0 {
		return nil
	}
	if !filepath.IsAbs(r.Root) || r.InstanceID == "" {
		return ErrScope
	}
	for _, a := range r.Pending {
		if !filepath.IsLocal(a.Path) {
			return ErrScope
		}
	}
	guard := protection(r)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reviews = append(l.reviews, guard)
	l.signalLocked()
	return nil
}

// Reconcile requires confirmed quiescence and a repeatable fresh baseline.
// Reconcile 仅在确认写入停止且新基线稳定后解除屏障，历史记录不重新认领。
func (l *Library) Reconcile(ctx context.Context, sid core.SessionID, instance string, quiet bool, notify func(Event)) error {
	if !quiet {
		return ErrRunning
	}
	l.mu.Lock()
	i := slices.IndexFunc(l.reviews, func(r review) bool { return r.record.Agent.SessionID == sid && r.record.InstanceID == instance })
	if i < 0 || l.reviews[i].busy {
		l.mu.Unlock()
		return ErrStale
	}
	l.reviews[i].busy = true
	u := l.reviews[i]
	l.mu.Unlock()
	r := u.record
	emit := func(k core.WittyKind) {
		if notify != nil {
			notify(Event{Kind: k, Agent: r.Agent, Resource: u.targets[0].resource()})
		}
	}
	emit(core.KindLibraryRecovering)
	before, err := scan(ctx, u.targets)
	if err == nil {
		var after map[string]FileVersion
		after, err = scan(ctx, u.targets)
		if err == nil && !maps.Equal(before, after) {
			err = ErrConflict
		}
	}
	if err == nil && l.journal != nil {
		r.Finished = true
		r.Pending = nil
		err = l.journal.Save(r, false)
	}
	l.mu.Lock()
	for j, v := range l.reviews {
		if v.record.Agent.SessionID == sid && v.record.InstanceID == instance {
			if err == nil {
				for _, t := range v.targets {
					l.fences = append(l.fences, reviewFence{resource: t, epoch: l.generation + 1})
				}
				l.reviews = slices.Delete(l.reviews, j, j+1)
			} else {
				l.reviews[j].busy = false
			}
			break
		}
	}
	l.signalLocked()
	l.mu.Unlock()
	if err != nil {
		emit(core.KindLibraryRecoveryFailed)
		return err
	}
	emit(core.KindLibraryReconciled)
	emit(core.KindLibraryRecovered)
	return nil
}

// CloseSession fences known turns before their session or private storage disappears.
// CloseSession 关闭已知回合，删除会话时保护尚未完成的核对记录。
func (l *Library) CloseSession(ctx context.Context, sid core.SessionID, deleting bool) error {
	l.mu.Lock()
	if deleting {
		// Deletion cannot wait for an unconfirmed process whose recovery record it would erase.
		// 删除不能无限等待尚未确认退出的进程，也不能清除其恢复依据。
		for _, e := range l.grants {
			if e.req.Agent.SessionID == sid {
				l.mu.Unlock()
				return ErrRunning
			}
		}
		for _, r := range l.reviews {
			if r.record.Agent.SessionID == sid {
				l.mu.Unlock()
				return ErrReview
			}
		}
		l.deleted[sid] = true
	}
	var turns []core.AgentRef
	for k, n := range l.epochs {
		if k.sid == sid {
			turns = append(turns, core.AgentRef{SessionID: k.sid, AgentID: k.agent, TurnID: k.turn, Epoch: n})
		}
	}
	l.mu.Unlock()
	for _, a := range turns {
		if err := l.EndTurn(ctx, a); err != nil {
			return err
		}
	}
	if deleting {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, r := range l.reviews {
			if r.record.Agent.SessionID == sid {
				return ErrReview
			}
		}
	}
	return nil
}

// reviewFence invalidates old expectations for the affected file or subtree.
// reviewFence 使受影响文件或子树的旧基线在恢复后失效。
type reviewFence struct {
	resource target
	epoch    uint64
}

// fence finds the newest review affecting a path or a physical alias.
// fence 查找路径或物理别名最近一次核对代次。
func (l *Library) fence(t target) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.fences) - 1; i >= 0; i-- {
		if overlaps(l.fences[i].resource, t) {
			return l.fences[i].epoch
		}
	}
	return 0
}

// Baseline binds fresh file content to the last completed reconciliation.
// Baseline 将新读取的文件内容绑定到最近完成的核对代次。
func (l *Library) Baseline(root, path string) (FileVersion, error) {
	t, err := resolve(root, ResourceAccess{Path: path})
	if err != nil {
		return FileVersion{}, err
	}
	epoch := l.fence(t)
	v, err := inspect(t)
	v.verified = epoch
	return v, err
}
