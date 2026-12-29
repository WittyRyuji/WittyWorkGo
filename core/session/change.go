package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"wittycode/core"
	"wittycode/core/library"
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
type changeJournal struct{ local *core.DataLocal }

// dir rejects redirects at every session-owned directory boundary.
// dir 拒绝在各级会话私有目录中通过链接跳转。
func (j changeJournal) dir(sid core.SessionID, create bool) (string, error) {
	dir, err := j.local.SessionDir(sid)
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
func openResources(local *core.DataLocal) (*library.Library, error) {
	j := changeJournal{local: local}
	l := library.New(j)
	list, err := os.ReadDir(local.SessionRootDir())
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		if !item.IsDir() {
			continue
		}
		sid, err := core.SessionIDParse(item.Name())
		if err != nil {
			continue
		}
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
