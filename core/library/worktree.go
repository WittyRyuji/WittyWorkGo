package library

import (
	"path/filepath"
	"slices"

	"wittycode/core"
)

// protection uses stored canonical names even if a directory is temporarily missing.
// protection 在目录暂时不可用时仍以落盘的规范名称保护原范围。
func protection(r Record) review {
	u := review{record: r}
	for _, a := range r.Pending {
		a.Write = true
		t := target{ResourceAccess: a, key: pathKey(filepath.Join(r.Root, a.Path)), root: r.Root}
		if now, err := resolve(r.Root, a); err == nil {
			t.identity = now.identity
		}
		u.targets = append(u.targets, t)
	}
	return u
}

// publish replaces an exclusive scope with file claims and review barriers atomically.
// publish 原子转换范围独占、文件归属及核对屏障，禁止在两者间出现可写空窗。
func (l *Library) publish(e *entry, r Record, owners []claim) {
	pending := protection(r)
	l.mu.Lock()
	for _, owner := range owners {
		l.owners = slices.DeleteFunc(l.owners, func(c claim) bool {
			return c.agent == owner.agent && c.target.key == owner.target.key
		})
		l.owners = append(l.owners, owner)
	}
	if len(pending.targets) > 0 {
		l.reviews = append(l.reviews, pending)
	}
	released := l.finishGrantLocked(e.grant)
	l.mu.Unlock()

	for _, m := range r.Changes {
		t := target{root: r.Root, ResourceAccess: ResourceAccess{Path: m.Resource.Path}}
		if m.NetChanged {
			e.event(core.KindLibraryVersionInvalidated, t)
		}
		e.event(m.Kind, t)
	}
	if l.journal != nil && r.Finished {
		e.event(core.KindLibraryChangeRecorded, e.targets[0])
	}
	for _, t := range pending.targets {
		e.event(core.KindLibraryPendingReview, t)
	}
	for _, t := range e.targets {
		if t.Tree && t.Write {
			if len(owners) > 0 {
				e.event(core.KindLibraryScopeReduced, t)
			}
			e.event(core.KindLibraryExclusiveReleased, t)
		}
	}
	e.event(core.KindLibraryReturned, e.targets[0])
	notifyReleased(e.req.Agent, released)
}
