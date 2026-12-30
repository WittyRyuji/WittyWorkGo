package library

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"wittycode/core"
	"wittycode/core/filesystem"
)

// mutates distinguishes read grants from grants requiring a terminal manifest.
// mutates 区分只读许可与必须提交终态清单的修改许可。
func (e *entry) mutates() bool {
	for _, t := range e.targets {
		if t.Write {
			return true
		}
	}
	return false
}

// record captures the canonical admitted scope for recovery after a crash.
// record 保留准入时的规范范围，供异常中断后恢复。
func (e *entry) record() Record {
	r := Record{Root: e.targets[0].root, Agent: e.req.Agent, CallID: e.req.CallID, ToolIndex: e.req.ToolIndex, InstanceID: e.req.InstanceID}
	for _, t := range e.targets {
		if t.Write {
			r.Scope = append(r.Scope, t.ResourceAccess)
		}
	}
	return r
}

// Acquire reserves the entire set before taking the baseline and recording intent.
// Acquire 先取得整组资源，再建立基线并记录修改意图。
func (l *Library) Acquire(ctx context.Context, r BorrowRequest) (BorrowGrant, error) {
	var zero BorrowGrant
	if len(r.Resources) == 0 || r.ID == "" || r.Agent.SessionID == "" || r.Agent.AgentID == "" || r.Agent.TurnID == "" || r.Agent.Epoch == 0 {
		return zero, ErrScope
	}
	r.Resources = slices.Clone(r.Resources)
	r.Expected = maps.Clone(r.Expected)
	e := &entry{req: r}
	for _, access := range r.Resources {
		t, err := resolve(r.Root, access)
		if err != nil {
			return zero, err
		}
		e.targets = append(e.targets, t)
	}
	if e.mutates() && (r.InstanceID == "" || r.CallID == "" || r.ToolIndex == "") {
		return zero, ErrScope
	}
	first := e.targets[0]
	e.event(core.KindLibraryRequested, first)
	if err := l.wait(ctx, e); err != nil {
		e.event(failureKind(err), first)
		return zero, err
	}
	if err := l.prepare(ctx, e); err != nil {
		l.mu.Lock()
		released := l.finishGrantLocked(e.grant)
		l.mu.Unlock()
		notifyReleased(r.Agent, released)
		e.event(failureKind(err), first)
		return zero, err
	}
	for _, t := range e.targets {
		if t.Tree && t.Write {
			e.event(core.KindLibraryExclusiveAcquired, t)
		}
		if t.Write && !t.Tree {
			e.event(core.KindLibraryAcquired, t)
		}
	}
	e.event(core.KindLibraryGranted, first)
	l.notifyReaders(e, core.KindLibraryGranted)
	return e.grant, nil
}

// prepare runs filesystem checks outside the scheduler lock while the grant blocks competitors.
// prepare 在锁外检查文件，活动许可继续阻止其他执行者抢占。
func (l *Library) prepare(ctx context.Context, e *entry) error {
	before, err := scan(ctx, e.targets)
	if err != nil {
		return err
	}
	// Do not rebase a replacement, a deletion, or an entire-file overwrite.
	// 仅同一物理文件的精确补丁可复核，替换、删除和整文件覆盖均不可借此更新基线。
	for path, prior := range e.req.Expected {
		if !filepath.IsLocal(path) {
			return ErrScope
		}
		t, err := resolve(e.req.Root, ResourceAccess{Path: path})
		if err != nil {
			return err
		}
		if prior.verified != l.fence(t) {
			return ErrConflict
		}
		prior.verified = 0
		e.req.Expected[path] = prior
		latest, ok := before[filepath.Clean(path)]
		if !ok || latest == prior || e.req.Recheck == nil {
			continue
		}
		if !prior.Exists || prior.Identity != latest.Identity || prior.Mode != latest.Mode {
			return ErrConflict
		}
		data, err := filesystem.PatchSource(e.targets[0].root, path)
		if err != nil || !e.req.Recheck(path, data) {
			return ErrConflict
		}
		e.req.Expected[path] = latest
	}
	if err = l.Validate(ctx, e.grant); err != nil {
		return err
	}
	e.before = before
	if l.journal != nil && e.mutates() {
		return l.journal.Save(e.record(), true)
	}
	return nil
}

// Validate checks aliases and expected revisions again after waiting or approval.
// Validate 在排队或审批之后再次检查路径别名与预期版本。
func (l *Library) Validate(ctx context.Context, g BorrowGrant) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	e := l.grants[g.ID]
	ok := e != nil && e.grant == g && !e.finishing && !l.retiredLocked(g.Agent)
	l.mu.Unlock()
	if !ok {
		return ErrStale
	}
	for i, t := range e.targets {
		now, err := resolve(e.req.Root, e.req.Resources[i])
		if err != nil || now.key != t.key || now.identity != t.identity {
			return ErrConflict
		}
	}
	for path, v := range e.req.Expected {
		latest, err := Version(e.req.Root, filepath.Clean(path))
		if err != nil || latest != v {
			return ErrConflict
		}
	}
	if e.before != nil {
		current, err := scan(ctx, e.targets)
		if err != nil {
			return err
		}
		if !maps.Equal(current, e.before) {
			return ErrConflict
		}
	}
	l.mu.Lock()
	stale := l.grants[g.ID] != e || e.finishing || l.retiredLocked(g.Agent)
	l.mu.Unlock()
	if stale {
		return ErrStale
	}
	e.event(core.KindLibraryVersionValidated, e.targets[0])
	return nil
}

// Release returns only read grants. Writes must always reconcile their effects.
// Release 仅归还读取许可，修改许可必须先核对执行影响。
func (l *Library) Release(g BorrowGrant) error {
	l.mu.Lock()
	e := l.grants[g.ID]
	if e == nil || e.grant != g || e.mutates() {
		l.mu.Unlock()
		return ErrStale
	}
	released := l.finishGrantLocked(g)
	l.mu.Unlock()
	notifyReleased(g.Agent, released)
	e.event(core.KindLibraryReturned, e.targets[0])
	l.notifyReaders(e, core.KindLibraryReturned)
	return nil
}

// notifyReaders copies observers under lock and reports shared reads to the explicit owner afterwards.
// notifyReaders 锁内复制观察者，锁外通知显式所有者发生了共享借用或归还。
func (l *Library) notifyReaders(e *entry, k core.WittyKind) {
	if e.mutates() {
		return
	}
	l.mu.Lock()
	owners := slices.Clone(l.owners)
	l.mu.Unlock()
	for _, owner := range owners {
		if owner.agent == e.req.Agent || owner.notify == nil {
			continue
		}
		for _, resource := range e.targets {
			if overlaps(owner.target, resource) {
				owner.notify(Event{Kind: k, Agent: owner.agent, Borrower: e.req.Agent, RequestID: e.req.ID, Resource: resource.resource()})
				break
			}
		}
	}
}
