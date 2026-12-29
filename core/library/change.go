package library

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"wittycode/core"
)

// netChange excludes a timestamp or identity change when final bytes and mode match.
// netChange 排除内容与属性相同的写后复原，身份变化仍会使旧许可失效。
func netChange(a, b FileVersion) bool {
	return a.Exists != b.Exists || a.Digest != b.Digest || a.Mode != b.Mode
}

// kindOf classifies an observed operation without guessing renames from equal bytes.
// kindOf 根据操作证据分类，不凭相同内容推断移动。
func kindOf(old, now FileVersion, from string) core.WittyKind {
	switch {
	case from != "":
		return core.KindLibraryMoved
	case !now.Exists:
		return core.KindLibraryDeleted
	case !old.Exists:
		return core.KindLibraryCreated
	case old.Digest == now.Digest && old.Mode != now.Mode:
		return core.KindLibraryModeChanged
	default:
		return core.KindLibraryModified
	}
}

// inScope validates a writer's evidence against its original paths, including deleted leaves.
// inScope 将写入证据限制在原始授权路径内，包括已被删除的文件。
func (e *entry) inScope(path string) bool {
	if !filepath.IsLocal(path) || path == "." {
		return false
	}
	leaf := target{key: pathKey(filepath.Join(e.targets[0].root, path))}
	for _, a := range e.targets {
		if a.Write && overlaps(a, leaf) {
			return true
		}
	}
	return false
}

// compare keeps transient operations in order and attributes only verified final differences.
// compare 按顺序保留过程操作，仅为已核实的净变化建立归属。
func (e *entry) compare(c Completion, after map[string]FileVersion, r *Record) ([]claim, error) {
	latest := maps.Clone(e.before)
	touched := make(map[string]int)
	paths := make(map[string]bool)
	for p := range e.before {
		paths[p] = true
	}
	for p := range after {
		paths[p] = true
	}
	record := func(p, from string, v FileVersion) {
		old := latest[p]
		touched[p] = len(r.Changes)
		r.Changes = append(r.Changes, ChangeRecord{Resource: ResourceID{WorktreeID: r.Root, Path: filepath.ToSlash(p)}, OldPath: from, Before: old, After: v, Kind: kindOf(old, v, from)})
		latest[p] = v
		paths[p] = true
	}
	for _, item := range c.Changes {
		p := filepath.Clean(item.Path)
		if !e.inScope(p) {
			return nil, ErrScope
		}
		if item.OldPath != "" {
			from := filepath.Clean(item.OldPath)
			if !e.inScope(from) {
				return nil, ErrScope
			}
			record(from, "", FileVersion{})
		}
		record(p, item.OldPath, FileVersion{Exists: item.Exists, Mode: item.Mode, Digest: item.Digest})
	}
	var owners []claim
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		old, now := e.before[p], after[p]
		i, observed := touched[p]
		if !observed && old == now {
			continue
		}
		t := target{ResourceAccess: ResourceAccess{Path: p, Write: true}, root: r.Root, key: pathKey(filepath.Join(r.Root, p)), identity: now.Identity}
		changed := netChange(old, now)
		trusted := observed && !netChange(latest[p], now)
		if observed {
			r.Changes[i].Confirmed = trusted
			r.Changes[i].After = now
			r.Changes[i].NetChanged = changed
		} else {
			r.Changes = append(r.Changes, ChangeRecord{Resource: t.resource(), Before: old, After: now, Kind: kindOf(old, now, ""), NetChanged: changed})
		}
		if !trusted {
			r.Pending = append(r.Pending, t.ResourceAccess)
			continue
		}
		if changed {
			owners = append(owners, claim{target: t, agent: e.req.Agent, version: now, notify: e.req.Notify})
		}
	}
	return owners, nil
}

// Complete reconciles an execution once. Even a failed command can leave mutations.
// Complete 只核对一次执行，失败或中断的命令也可能留下实际修改。
func (l *Library) Complete(ctx context.Context, c Completion) (Record, error) {
	l.mu.Lock()
	e := l.grants[c.Grant.ID]
	if e == nil || e.grant != c.Grant || c.InstanceID != e.req.InstanceID || !e.mutates() || e.finishing {
		l.mu.Unlock()
		return Record{}, ErrStale
	}
	if !c.Quiescent {
		l.mu.Unlock()
		e.event(core.KindLibraryInterrupted, e.targets[0])
		return Record{}, ErrRunning
	}
	e.finishing = true
	l.mu.Unlock()
	r := e.record()
	after, err := scan(ctx, e.targets)
	var owners []claim
	if err == nil {
		owners, err = e.compare(c, after, &r)
	}
	if !c.Complete || err != nil {
		r.Pending = slices.Clone(r.Scope)
	}
	r.Finished = true
	if l.journal != nil {
		if diskErr := l.journal.Save(r, false); diskErr != nil {
			err = errors.Join(err, diskErr)
			r.Pending = slices.Clone(r.Scope)
			r.Finished = false
		}
	}
	l.publish(e, r, owners)
	if len(r.Pending) > 0 {
		return r, errors.Join(ErrReview, err)
	}
	return r, err
}
