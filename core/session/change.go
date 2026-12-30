package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"wittycode/core"
	"wittycode/core/library"
	"wittycode/core/provider"
)

// Resources returns the shared host scheduler for all sessions in a manager.
// Resources 返回管理器内各会话共用的宿主调度器。
func (m *Manager) Resources() *library.Library { return m.resources }

// InstanceID links the private modification record to this exact execution.
// InstanceID 将独立修改记录绑定到本次真实执行。
func (l *ToolLog) InstanceID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.meta.Instance
}

// changeJournal stores manifests independently of expirable tool output.
// changeJournal 将修改清单独立于可过期工具日志保存。
type changeJournal struct {
	local    *core.DataLocal
	children *childRegistry
}

// dir rejects redirects at every session-owned directory boundary.
// dir 拒绝在各级会话私有目录中通过链接跳转。
func (j changeJournal) dir(sid core.SessionID, create bool) (string, error) {
	local, _, err := j.children.resolve(j.local, sid)
	if err != nil {
		return "", err
	}
	dir, err := local.SessionDir(sid)
	if err != nil {
		return "", err
	}
	for _, part := range []string{"", "runtime", "change"} {
		dir = filepath.Join(dir, part)
		if create && part != "" {
			if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
		}
		fi, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return "", library.ErrScope
		}
	}
	return dir, nil
}

// Save atomically replaces a manifest and disallows execution identity reuse.
// Save 原子替换执行清单，禁止复用不同调用的身份。
func (j changeJournal) Save(r library.Record, initial bool) error {
	id := r.InstanceID
	if !filepath.IsLocal(id) || filepath.Base(id) != id || strings.ContainsAny(id, ".:/\\") {
		return library.ErrScope
	}
	dir, err := j.dir(r.Agent.SessionID, true)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, id+".json")
	fi, err := os.Lstat(path)
	if initial {
		if err == nil {
			return os.ErrExist
		}
		if !os.IsNotExist(err) {
			return err
		}
	} else {
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return library.ErrScope
		}
	}
	return privateJSON(path, r)
}

// openResources restores uncertain writes even from sessions not opened by the UI.
// openResources 同时恢复界面尚未打开的其他会话遗留的存疑写入。
func openResources(local *core.DataLocal, children *childRegistry) (*library.Library, error) {
	j := changeJournal{local: local, children: children}
	l := library.New(j)
	list, err := os.ReadDir(local.SessionRootDir())
	if err != nil {
		return nil, err
	}
	var ids []core.SessionID
	for _, item := range list {
		if !item.IsDir() {
			continue
		}
		sid, err := core.SessionIDParse(item.Name())
		if err != nil {
			continue
		}
		ids = append(ids, sid)
		dir, _ := local.SessionDir(sid)
		childDir := filepath.Join(dir, "agent")
		if st, err := os.Lstat(childDir); err == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
			return nil, library.ErrScope
		}
		childrenList, e := os.ReadDir(childDir)
		if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		for _, child := range childrenList {
			id, e := core.SessionIDParse(child.Name())
			if e != nil {
				continue
			}
			if !child.IsDir() || child.Type()&os.ModeSymlink != 0 || id == sid {
				return nil, library.ErrScope
			}
			if e = children.bind(local, sid, id); e != nil {
				return nil, e
			}
			ids = append(ids, id)
		}
	}
	for _, sid := range ids {
		dir, err := j.dir(sid, false)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, file := range entries {
			if !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			if !file.Type().IsRegular() {
				return nil, library.ErrScope
			}
			buf, err := os.ReadFile(filepath.Join(dir, file.Name()))
			if err != nil {
				return nil, err
			}
			var r library.Record
			if err = json.Unmarshal(buf, &r); err != nil {
				return nil, err
			}
			if r.Agent.SessionID != sid || r.InstanceID+".json" != file.Name() {
				return nil, errors.New("mismatched resource manifest")
			}
			if err = l.Recover(r); err != nil {
				return nil, err
			}
		}
	}
	return l, nil
}

// Resources returns this session's shared resource manager.
// Resources 返回会话所用的共享资源库。
func (s *Session) Resources() *library.Library { return s.mgr.resources }

// EventBridge preserves the session sequence across resource and model events.
// EventBridge 使资源事件与模型事件共用会话序号。
func (s *Session) EventBridge(emit core.DataEmitter) *StreamBridge {
	return NewStreamBridge(s.sid, s.seq, emit)
}

// Publish forwards a routed transition through the session sequence.
// Publish 使用所属会话的序号投递路由结果。
func (s *Session) Publish(emit core.DataEmitter, k core.WittyKind, v any) error {
	return s.EventBridge(emit).EmitEvent(k, v)
}

// OpenLog exposes only the write and completion capabilities of one execution.
// OpenLog 仅导出一次执行的日志写入与完成能力。
func (s *Session) OpenLog(t uint32, index int, call provider.ToolCall, id string, emit core.DataEmitter) (func(string, []byte) error, func(string, *int, string) (provider.ToolResult, error), error) {
	log, e := s.StartToolLog(t, index, call, id, emit)
	if e != nil {
		return nil, nil, e
	}
	return log.WriteChunk, log.Finish, nil
}
