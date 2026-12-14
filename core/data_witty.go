/*
    WITTYCODE APPLICATION

	Unified DataWitty event envelope and monotonic DataSequence allocator

    File    : core/data_witty.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:10
	Note	: Compact event header shared by core/capsule, core/session, harness, fusion, and desktop SSE streams.
*/

package core

import (
	"fmt"
	"sync/atomic"
	"time"
)

// region Structs -----------------------------------------------------------

// DataWitty is the unified compact event envelope emitted across all single-stream SSE channels.
// DataWitty 是所有单流 SSE 通道统一使用的紧凑事件信封（Payload 仅允许承载强类型结构体）。
type DataWitty struct {
	Seq       uint32      `json:"seq"`
	Timestamp uint32      `json:"ts"`
	Kind      WittyKind   `json:"kind"`
	Domain    WittyDomain `json:"domain"`
	SessionID SessionID   `json:"sid,omitempty"`
	Payload   any         `json:"payload,omitempty"`
}

// DataSequence issues strictly monotonic uint32 sequence numbers for one DataWitty stream.
// DataSequence 为单条 DataWitty 事件流提供线程安全的严格单调递增序号分配器。
type DataSequence struct {
	counter atomic.Uint32
}

//endregion -----------------------------------------------------------------
// region Constructors & Validators -----------------------------------------

// NewDataWitty constructs and validates a DataWitty envelope deriving Domain automatically from kind.
// NewDataWitty 构造并校验一条 DataWitty 信封，自动根据 kind 推导对应的 Domain 并填充 Unix 秒时间戳。
func NewDataWitty(kind WittyKind, sid SessionID, seq uint32, payload any) (DataWitty, error) {
	evt := DataWitty{
		Seq:       seq,
		Timestamp: unixSecondsNow(),
		Kind:      kind,
		Domain:    WittyKindToDomain(kind),
		SessionID: sid,
		Payload:   payload,
	}
	if err := DataWittyValidate(evt); err != nil {
		return DataWitty{}, err
	}
	return evt, nil
}

// DataWittyValidate checks kind, domain, kind-to-domain alignment, and optional SessionID format.
// DataWittyValidate 校验事件信封的 Kind、Domain、归属一致性以及非空时的 SessionID 格式。
func DataWittyValidate(d DataWitty) error {
	if err := WittyKindValidate(d.Kind); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidEnvelope, err)
	}
	if err := WittyDomainValidate(d.Domain); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidEnvelope, err)
	}
	if WittyKindToDomain(d.Kind) != d.Domain {
		return fmt.Errorf("%w: kind %d does not belong to domain %d", ErrInvalidEnvelope, d.Kind, d.Domain)
	}
	if d.SessionID != "" {
		if err := SessionIDValidate(d.SessionID); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidEnvelope, err)
		}
	}
	return nil
}

// NewDataSequence returns a fresh DataSequence starting at sequence 1 on its first call.
// NewDataSequence 返回一个新的事件序号发号器（首次调用返回 1）。
func NewDataSequence() *DataSequence {
	return &DataSequence{}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// NextSeq atomically advances and returns the next 1-based monotonic sequence number.
// NextSeq 原子递增并返回下一个从 1 开始的单调事件序号。
func (s *DataSequence) NextSeq() uint32 {
	return s.counter.Add(1)
}

// Next allocates the next sequence number and constructs a validated DataWitty envelope.
// Next 分配下一个单调序号并构造校验通过的 DataWitty 事件信封。
func (s *DataSequence) Next(kind WittyKind, sid SessionID, payload any) (DataWitty, error) {
	return NewDataWitty(kind, sid, s.NextSeq(), payload)
}

// unixSecondsNow returns the current Unix timestamp clamped safely into uint32 (valid until year 2106).
// unixSecondsNow 返回当前 Unix 秒级时间戳（安全收口到 uint32，可用至 2106 年）。
func unixSecondsNow() uint32 {
	now := time.Now().Unix()
	if now <= 0 {
		return 0
	}
	return uint32(now)
}

//endregion -----------------------------------------------------------------
