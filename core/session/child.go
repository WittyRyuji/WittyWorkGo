package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/library"
)

// childRegistry routes validated local IDs to a flat subtree; it never supplies a permission.
// childRegistry 将已校验标识映射到根下平铺目录，不授予读取权限。
type childRegistry struct {
	mu    sync.RWMutex
	roots map[core.SessionID]core.SessionID
}

// bind rejects an existing root or a duplicate child before publishing its resolver.
// bind 拒绝覆盖已有根目录或同名子会话。
func (c *childRegistry) bind(local *core.DataLocal, root, id core.SessionID) error {
	if root == id {
		return ErrInvalidConfig
	}
	dir, e := local.SessionDir(id)
	if e != nil {
		return e
	}
	if _, e = os.Lstat(dir); !os.IsNotExist(e) {
		return library.ErrScope
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.roots[id]; ok {
		return library.ErrScope
	}
	c.roots[id] = root
	return nil
}

// resolve returns private paths for persistent children.
// resolve 返回持久子会话独立路径。
func (c *childRegistry) resolve(local *core.DataLocal, id core.SessionID) (*core.DataLocal, core.SessionID, error) {
	c.mu.RLock()
	root, ok := c.roots[id]
	c.mu.RUnlock()
	if !ok {
		return local, id, nil
	}
	scoped, e := local.ForChild(root, id)
	return scoped, root, e
}

// CreateChild creates a persistent child with independent model and usage metadata.
// CreateChild 创建独立选型与用量的持久子会话。
func (m *Manager) CreateChild(ctx context.Context, parent core.SessionID, opts CreateOptions) (*Session, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()
	owner, e := m.Open(ctx, parent)
	if e != nil {
		return nil, e
	}
	h, e := owner.Header()
	if e != nil {
		return nil, e
	}
	id, e := core.NewSessionID()
	if e != nil {
		return nil, e
	}
	root := owner.cap.RootID()
	dir, e := m.cfg.Local.AgentDir(root, id)
	if e != nil {
		return nil, e
	}
	if err := os.Mkdir(filepath.Dir(dir), 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	st, err := os.Lstat(filepath.Dir(dir))
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, library.ErrScope
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	if e = m.children.bind(m.cfg.Local, root, id); e != nil {
		return nil, e
	}
	a, e := capsule.New(capsule.Config{SessionID: id, ParentSID: parent, Local: m.cfg.Local, IO: m.io, Root: owner.cap})
	if e != nil {
		return nil, e
	}
	e = a.UpdateHeader(func(ch *capsule.SessionHeader) {
		ch.ModelID = opts.ModelID
		if ch.ModelID == "" {
			ch.ModelID = h.ModelID
		}
		ch.Title = opts.Title
		ch.Effort = opts.Effort
		ch.ContextWindow = opts.ContextWindow
		if ch.ContextWindow == 0 {
			ch.ContextWindow = h.ContextWindow
		}
		ch.PermissionMode = h.PermissionMode
		ch.WorkspaceID = h.WorkspaceID
		ch.ProjectID = h.ProjectID
	})
	if ce := a.Close(); ce != nil && e == nil {
		e = ce
	}
	if e != nil {
		return nil, e
	}
	return m.Open(ctx, id)
}

// ChildWindow checks the root before querying the last three turns without a persistent UI projection.
// ChildWindow 验证根所属关系后仅读取最近三轮，不写入独立界面投影。
func (m *Manager) ChildWindow(ctx context.Context, root, id core.SessionID) (capsule.WindowPage, error) {
	_, bound, e := m.children.resolve(m.cfg.Local, id)
	if e != nil || root == id || bound != root {
		return capsule.WindowPage{}, ErrSessionNotFound
	}
	s, e := m.Open(ctx, id)
	if e != nil {
		return capsule.WindowPage{}, e
	}
	return s.cap.LoadPageBefore(0, 3)
}

// TreeUsage aggregates each persistent SID once without changing any model's active window.
// TreeUsage 每个持久会话仅累计一次，不改变任何模型的上下文占用。
func (s *Session) TreeUsage() (TokenLedger, error) {
	l := s.Usage()
	if s.sid != s.cap.RootID() {
		return l, nil
	}
	ids, e := s.cap.ChildIDs()
	if e != nil {
		return l, e
	}
	for _, id := range ids {
		dir, _ := s.mgr.cfg.Local.AgentDir(s.sid, id)
		h, e := capsule.ReadHeaderFromDir(dir, id)
		if e != nil {
			return l, e
		}
		var u TokenLedger
		if h.UsageLedgerJSON == "" {
			continue
		}
		if e = json.Unmarshal([]byte(h.UsageLedgerJSON), &u); e != nil {
			return l, e
		}
		l.TotalInput += u.TotalInput
		l.TotalOutput += u.TotalOutput
		l.TotalCached += u.TotalCached
		l.TotalCacheWrite += u.TotalCacheWrite
		l.SubInput += u.TotalInput
		l.SubOutput += u.TotalOutput
		l.SubCached += u.TotalCached
		l.SubCacheWrite += u.TotalCacheWrite
		l.HasCacheWrite = l.HasCacheWrite || u.HasCacheWrite
		l.SubHasCacheWrite = l.SubHasCacheWrite || u.HasCacheWrite
		l.Missing += u.Missing
		if l.ByModel == nil {
			l.ByModel = make(map[string]ModelTokenTotals)
		}
		for k, v := range u.ByModel {
			n := l.ByModel[k]
			n.Input += v.Input
			n.Output += v.Output
			n.Cached += v.Cached
			n.CacheWrite += v.CacheWrite
			n.HasCacheWrite = n.HasCacheWrite || v.HasCacheWrite
			l.ByModel[k] = n
		}
	}
	return l, nil
}

// protectChildren refuses to orphan a persistent child during parent deletion.
// protectChildren 禁止在删除父会话时遗留无法访问的持久子会话。
func (m *Manager) protectChildren(parent core.SessionID) error {
	c := m.children
	c.mu.RLock()
	defer c.mu.RUnlock()
	for id, root := range c.roots {
		if id == parent {
			continue
		}
		if root != parent && root != c.roots[parent] {
			continue
		}
		dir, err := m.cfg.Local.AgentDir(root, id)
		if err != nil {
			return err
		}
		h, err := capsule.ReadHeaderFromDir(dir, id)
		if err != nil {
			return err
		}
		if h.DeletedAt == 0 && (root == parent || h.ParentSID == parent) {
			return ErrSessionBusy
		}
	}
	return nil
}
