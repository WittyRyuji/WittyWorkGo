package capsule

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"wittycode/core"
)

// upgradeIndex atomically replaces only disposable tables, preserving source shards on failure.
// upgradeIndex 在事务内仅替换派生表，失败时保留原始分片。
func (c *Capsule) upgradeIndex(ctx context.Context) error {
	var migrated int
	if err := c.idx.db.QueryRow("SELECT count(*) FROM index_versions WHERE name='storage' AND version=2").Scan(&migrated); err != nil {
		return err
	}
	if migrated == 0 {
		var sqlText string
		if err := c.idx.db.QueryRow("SELECT sql FROM sqlite_master WHERE name='records_fts'").Scan(&sqlText); err != nil {
			return err
		}
		shards, e := c.listShardNumbersLocked()
		if e != nil {
			return e
		}
		if len(shards) > 0 || !strings.Contains(sqlText, "contentless_delete") {
			_, err := c.RebuildIndex(ctx)
			return err
		}
		if _, err := c.idx.db.Exec("INSERT OR REPLACE INTO index_versions VALUES('storage',2)"); err != nil {
			return err
		}
	}
	return c.upgradeCalls()
}

// openChild binds private projections and uses the shared root index under the root lock.
// openChild 在根锁内绑定私有投影，物理记录共用根索引。
func (c *Capsule) openChild() error {
	h, err := c.idx.loadHeader()
	if err != nil {
		return err
	}
	if h.RootSID != "" && h.RootSID != c.rootID || h.DeletedAt != 0 {
		return ErrInvalidConfig
	}
	h.RootSID = c.rootID
	if h.ParentSID == "" {
		h.ParentSID = c.cfg.ParentSID
		if h.ParentSID == "" {
			h.ParentSID = c.rootID
		}
	}
	if core.SessionIDValidate(h.ParentSID) != nil || h.ParentSID == c.cfg.SessionID {
		return ErrInvalidConfig
	}
	if c.cfg.ParentSID != "" && h.ParentSID != c.cfg.ParentSID {
		return ErrInvalidConfig
	}
	if err = c.idx.db.QueryRow("SELECT coalesce(max(turn_seq),0),count(*) FROM records WHERE sid=? AND kind='turn'", c.cfg.SessionID).Scan(&h.LastTurnSeq, &h.TurnCount); err != nil {
		return err
	}
	if err = c.idx.db.QueryRow("SELECT coalesce(max(shard_no),0) FROM records").Scan(&h.ActiveShard); err != nil {
		return err
	}
	if p, ok, e := c.idx.latestCompactionPointer(); e != nil {
		return e
	} else if ok {
		r, e := c.readRecordAtLocked(p)
		if e != nil {
			return e
		}
		if r.Compaction != nil {
			h.CompactionUpTo = r.Compaction.UpToTurnSeq
		}
	}
	if err = c.idx.saveHeader(h); err != nil {
		return err
	}
	c.catchUpCachesLocked(true)
	return nil
}

// RootID identifies the physical shard owner independently of the active SID.
// RootID 返回物理分片所有者，独立于逻辑会话。
func (c *Capsule) RootID() core.SessionID { return c.rootID }

// ChildIDs lists only validated direct or nested child metadata, never user paths.
// ChildIDs 仅列出经过身份校验的持久子会话。
func (c *Capsule) ChildIDs() ([]core.SessionID, error) {
	entries, e := os.ReadDir(filepath.Join(c.dir, "agent"))
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var ids []core.SessionID
	for _, d := range entries {
		if !d.IsDir() {
			continue
		}
		id := core.SessionID(d.Name())
		dir, e := c.cfg.Local.AgentDir(c.rootID, id)
		if e != nil {
			continue
		}
		h, e := ReadHeaderFromDir(dir, id)
		if e == nil && h.RootSID == c.rootID && h.DeletedAt == 0 {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// HasTurnEnd checks the logical completion marker before attempting recovery.
// HasTurnEnd 在恢复前查询唯一逻辑完成标志。
func (c *Capsule) HasTurnEnd(id core.TurnID) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var seq uint64
	e := c.idx.db.QueryRow("SELECT seq FROM frames WHERE sid=? AND turn_id=? AND kind='turn_end'", c.cfg.SessionID, id).Scan(&seq)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	return e == nil, e
}

// SyncReady denies a raw shard notification when private content needs filtering first.
// SyncReady 在分片含其他会话或未确认内容时禁止直接同步原始分片。
func (c *Capsule) SyncReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.cfg.SessionID != c.rootID {
		return false
	}
	var blocked int
	err := c.idx.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM records WHERE sid<>?) OR EXISTS(
 SELECT 1 FROM frames a WHERE a.kind<>'turn_end' AND NOT EXISTS(
 SELECT 1 FROM frames b WHERE b.sid=a.sid AND b.turn_id=a.turn_id AND b.kind='turn_end'))`, c.rootID).Scan(&blocked)
	return err == nil && blocked == 0
}
