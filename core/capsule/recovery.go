package capsule

import (
	"database/sql"
	"errors"
	"wittycode/core/provider"
)

// Recovery describes the latest uncommitted contiguous prefix in a logical SID.
// Recovery 描述所属会话尚未提交的最近连续前缀。
type Recovery struct {
	Complete   bool
	Begin      Frame
	Turn       uint32
	Refs       []uint64
	Messages   []provider.Message
	Incomplete bool
}

// Pending reads completion markers rather than inferring completion from the last numeric turn.
// Pending 根据完成标记恢复，不能仅靠最后回合序号推断。
func (c *Capsule) Pending() (*Recovery, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	var id string
	err := c.idx.db.QueryRow("SELECT f.turn_id FROM frames f JOIN records r ON r.seq=f.seq WHERE f.sid=? AND f.kind='turn_begin' AND NOT EXISTS(SELECT 1 FROM records t WHERE t.sid=f.sid AND t.kind='turn' AND t.turn_seq>=r.turn_seq) ORDER BY f.seq DESC LIMIT 1", c.cfg.SessionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, e := c.idx.db.Query("SELECT kind,step,seq,epoch FROM frames WHERE sid=? AND turn_id=? ORDER BY seq", c.cfg.SessionID, id)
	if e != nil {
		return nil, e
	}
	p := new(Recovery)
	var epoch uint64
	for rows.Next() {
		var kind RecordKind
		var step int
		var seq, ep uint64
		if e := rows.Scan(&kind, &step, &seq, &ep); e != nil {
			rows.Close()
			return nil, e
		}
		epoch = max(epoch, ep)
		if kind == TurnBegin || kind == StepEnd {
			if step != len(p.Refs) {
				rows.Close()
				return nil, ErrShardCorrupt
			}
			p.Refs = append(p.Refs, seq)
			p.Incomplete = false
		} else if kind == StepBegin || kind == StepChunk {
			p.Incomplete = true
		}
	}
	if e := rows.Err(); e != nil {
		rows.Close()
		return nil, e
	}
	rows.Close()
	for i, seq := range p.Refs {
		ptr, e := c.idx.lookupRecordPointer(seq)
		if e != nil {
			return nil, e
		}
		rec, e := c.rawRecord(ptr)
		if e != nil {
			return nil, e
		}
		if rec.Frame == nil || rec.SessionID != c.cfg.SessionID || string(rec.Frame.TurnID) != id {
			return nil, ErrShardCorrupt
		}
		if i == 0 {
			p.Begin = *rec.Frame
			p.Turn = rec.TurnSeq
		}
		p.Complete = rec.Frame.Complete
		messages, e := c.stepMessages(rec, c.idx.db)
		if e != nil {
			return nil, e
		}
		p.Messages = append(p.Messages, messages...)
	}
	p.Begin.Epoch = epoch
	return p, nil
}
