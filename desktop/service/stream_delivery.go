// Desktop-only stream numbering and end-to-end integrity checks.
// 桌面传输独立编号及终态完整性核对，不保留正文。
package service

import (
	"crypto/rand"
	"hash/crc32"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/provider"
	"wittycode/core/session"
)

// Delivery identifies one post-coalescing frame within one execution attempt.
// Delivery 标识同一执行代次内合帧后的逻辑事件。
type Delivery struct {
	Version  uint8          `json:"version"`
	SID      core.SessionID `json:"sid"`
	TurnSeq  uint32         `json:"turnSeq"`
	TurnID   core.TurnID    `json:"turnId"`
	Epoch    uint64         `json:"epoch"`
	StreamID string         `json:"streamId"`
	IssuedMS int64          `json:"issuedMs"`
	Number   uint64         `json:"deliveryNo"`
	End      *DeliveryEnd   `json:"end,omitempty"`
}

// DeliveryEnd counts raw UTF-8 bytes before any presentation transformations.
// DeliveryEnd 在展示转换前对两类 UTF-8 字节独立计数。
type DeliveryEnd struct {
	Committed   bool   `json:"committed"`
	TextBytes   uint64 `json:"textBytes"`
	ReasonBytes uint64 `json:"reasonBytes"`
	TextCRC     uint32 `json:"textCRC"`
	ReasonCRC   uint32 `json:"reasonCRC"`
}

// DeliveredEvent extends the wire representation without changing the core envelope.
// DeliveredEvent 仅扩充桌面线上的字段，不改变核心事件。
type DeliveredEvent struct {
	core.DataWitty
	Delivery Delivery `json:"delivery"`
}

// deliveryState only retains the current counters and last terminal identity.
// deliveryState 仅保存活动计数与最近终态身份。
type deliveryState struct {
	current Delivery
	totals  DeliveryEnd
	last    *Delivery
	queue   []DeliveredEvent
	sending bool
}

// DeliverySink adds contiguous transport IDs after coalescing. No sink calls occur under mu.
// DeliverySink 在合帧后添加连续传输编号，持有状态锁时不调用下游。
type DeliverySink struct {
	target EventSink
	mu     sync.Mutex
	flows  map[core.SessionID]*deliveryState
	closed bool
}

// NewDeliverySink binds independent counters to the lifetime of one desktop host.
// NewDeliverySink 为当前桌面宿主绑定独立计数器。
func NewDeliverySink(target EventSink) EventSink {
	if target == nil {
		return nil
	}
	return &DeliverySink{target: target, flows: make(map[core.SessionID]*deliveryState)}
}

// Emit preserves out-of-turn events and forwards each live event exactly once.
// Emit 原样转发回合外事件，每条活动事件只投递一次。
func (s *DeliverySink) Emit(name string, payload any) {
	if env, ok := payload.(core.DataWitty); ok && name == EventDataWitty && env.Seq != 0 && env.SessionID != "" {
		s.mu.Lock()
		if d, ok := s.numberLocked(env); ok {
			f := s.flows[env.SessionID]
			f.queue = append(f.queue, DeliveredEvent{DataWitty: env, Delivery: d})
			if !f.sending {
				f.sending = true
				for len(f.queue) > 0 {
					v := f.queue[0]
					f.queue[0] = DeliveredEvent{}
					f.queue = f.queue[1:]
					s.mu.Unlock()
					s.target.Emit(name, v)
					s.mu.Lock()
				}
				f.queue = nil
				f.sending = false
			}
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
	s.target.Emit(name, payload)
}

// numberLocked serializes only metadata. The source Seq can jump when adjacent deltas merge.
// numberLocked 只串行更新元数据，源序号可因相邻增量合并而跳跃。
func (s *DeliverySink) numberLocked(env core.DataWitty) (Delivery, bool) {
	if s.closed {
		return Delivery{}, false
	}
	sid := env.SessionID
	f := s.flows[sid]
	if env.Kind == core.KindSessionTurnStart {
		p, ok := env.Payload.(session.TurnStartPayload)
		if !ok || p.TurnID == "" || p.Epoch == 0 || p.TurnSeq == 0 {
			return Delivery{}, false
		}
		if f == nil {
			f = new(deliveryState)
			s.flows[sid] = f
		}
		f.current = Delivery{Version: 1, SID: sid, TurnSeq: p.TurnSeq, TurnID: p.TurnID, Epoch: p.Epoch, StreamID: rand.Text()}
		f.totals = DeliveryEnd{}
	}
	if f == nil || f.current.StreamID == "" {
		return Delivery{}, false
	}
	if p, ok := env.Payload.(provider.ModelData); ok {
		switch env.Kind {
		case core.KindModelTextDelta:
			f.totals.TextBytes += uint64(len(p.Text))
			f.totals.TextCRC = crc32.Update(f.totals.TextCRC, crc32.IEEETable, []byte(p.Text))
		case core.KindModelReasonDelta:
			f.totals.ReasonBytes += uint64(len(p.Text))
			f.totals.ReasonCRC = crc32.Update(f.totals.ReasonCRC, crc32.IEEETable, []byte(p.Text))
		}
	}
	done := env.Kind == core.KindSessionTurnDone
	if done {
		p, ok := env.Payload.(session.TurnDonePayload)
		if !ok || p.TurnSeq != f.current.TurnSeq {
			return Delivery{}, false
		}
	}
	f.current.Number++
	d := f.current
	d.IssuedMS = time.Now().UnixMilli()
	if done || env.Kind == core.KindSystemError {
		end := f.totals
		end.Committed = done
		d.End = &end
		f.last = &d
		f.current = Delivery{}
	}
	return d, true
}

// latest returns a detached terminal snapshot, including its checksum counters.
// latest 返回包含校验信息的独立终态快照。
func (s *DeliverySink) latest(sid core.SessionID) *Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.flows[sid]; f != nil && f.last != nil {
		d := *f.last
		end := *d.End
		d.End = &end
		return &d
	}
	return nil
}

// forget clears the counters when a session or the host is removed.
// forget 在会话删除或宿主退出时释放计数。
func (s *DeliverySink) forget(sid core.SessionID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sid == "" {
		s.closed = true
		clear(s.flows)
	} else {
		delete(s.flows, sid)
	}
}
