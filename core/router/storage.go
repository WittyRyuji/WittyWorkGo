package router

import (
	"context"
	"encoding/json"

	"sync"
	"wittycode/core/capsule"
	"wittycode/core/lattice"
	"wittycode/core/provider"
)

// Storage dispatches between peer memory and history ports for one turn.
// Storage 为单个回合在平级内存和历史端口间传递写回确认。
type Storage struct {
	turn    uint32
	history *capsule.Capsule
	pool    *lattice.Pool
	live    *stepWriter
}

// NewStorage binds a single logical turn and keeps all mutable buffers private.
// NewStorage 绑定单个逻辑回合，隔离所有可变缓冲。
func NewStorage(turn uint32, history *capsule.Capsule, pool *lattice.Pool) *Storage {
	return &Storage{turn: turn, history: history, pool: pool}
}

// Begin fences execution before issuing a model request.
// Begin 在模型请求前记录执行边界。
func (r *Storage) Begin(ctx context.Context, f capsule.Frame) error {
	_, err := r.history.AppendFrame(ctx, r.turn, f)
	return err
}

// Abort drops unsealed bytes when execution cannot reach the next boundary.
// Abort 在执行不能到达下个边界时释放未封存字节。
func (r *Storage) Abort() {
	if r.live != nil {
		r.live.buffer.Abort()
		r.live = nil
	}
}

// Confirm stores metadata after the streamed prefix and reuses Capsule's checked projection.
// Confirm 在流式前缀后追加元数据，复用 Capsule 已校验的消息投影。
func (r *Storage) Confirm(ctx context.Context, f capsule.Frame, msgs []provider.Message) (uint64, []provider.Message, error) {
	w := r.writer(ctx, f)
	if w.streamed > 0 {
		if len(msgs) == 0 || len(msgs[0].Parts) != len(f.PartSizes) {
			return 0, nil, capsule.ErrShardCorrupt
		}
		remaining := w.streamed
		for _, n := range f.PartSizes {
			if n < 0 || n > remaining {
				return 0, nil, capsule.ErrShardCorrupt
			}
			remaining -= n
		}
		if remaining != 0 {
			return 0, nil, capsule.ErrShardCorrupt
		}
	}
	raw, err := json.Marshal(msgs)
	if err != nil {
		return 0, nil, err
	}
	if _, err = w.buffer.WriteFinalContext(ctx, raw); err != nil {
		return 0, nil, err
	}
	if err = w.buffer.Flush(); err != nil {
		return 0, nil, err
	}
	for i := 1; i <= len(w.refs); i++ {
		seq := w.refs[uint64(i)]
		if seq == 0 {
			return 0, nil, capsule.ErrShardCorrupt
		}
		f.References = append(f.References, seq)
	}
	var seq uint64
	if w.streamed > 0 {
		seq, msgs, err = r.history.ConfirmStep(ctx, r.turn, f)
	} else {
		seq, err = r.history.AppendFrame(ctx, r.turn, f)
	}
	if err != nil {
		return 0, nil, err
	}
	r.Abort()
	return seq, msgs, nil
}

// Interrupted restores a partial response only on the failure path, before the last pages are released.
// Interrupted 仅在失败路径且尾页释放之前还原部分回答。
func (r *Storage) Interrupted(f capsule.Frame, parts []provider.Part) error {
	w := r.live
	if w == nil || w.streamed == 0 {
		return nil
	}
	live := make(map[uint64][]byte)
	w.buffer.Unconfirmed(func(seq uint64, raw []byte) { live[seq] = raw })
	for i := 1; i <= len(w.refs)+len(live); i++ {
		f.References = append(f.References, w.refs[uint64(i)])
	}
	return r.history.InterruptedParts(r.turn, f, live, parts)
}

// stepWriter accumulates only live context and immutable record positions.
// stepWriter 仅累计当前步骤的上下文增量与不可变记录位置。
type stepWriter struct {
	buffer   *lattice.StepBuffer
	refs     map[uint64]uint64
	streamed int
}

// writer binds the write callback to a copy of the original turn and step identity.
// writer 将写入回调绑定至不可变的回合与步骤身份。
func (r *Storage) writer(ctx context.Context, f capsule.Frame) *stepWriter {
	if r.live != nil {
		return r.live
	}
	f = capsule.Frame{TurnID: f.TurnID, Epoch: f.Epoch, Step: f.Step}
	var mu sync.Mutex
	refs := map[uint64]uint64{}
	sink := func(ctx context.Context, b lattice.DirtyBlock) (lattice.WriteReceipt, error) {
		block := f
		block.Block = b.Sequence
		var out lattice.WriteReceipt
		if err := block.EncodeBlock(b.Data); err != nil {
			return out, err
		}
		// A sealed page already belongs to the local writeback path, including during a graceful yield.
		// 已封存页由本地写回路径负责，推理让位时仍须完成确认。
		seq, err := r.history.AppendFrame(context.WithoutCancel(ctx), r.turn, block)
		if err != nil {
			return out, err
		}
		mu.Lock()
		refs[b.Sequence] = seq
		mu.Unlock()
		return lattice.WriteReceipt{Sequence: b.Sequence, RecordSeq: seq, Digest: b.Digest}, nil
	}
	buffer := lattice.NewStepBuffer(ctx, r.pool, 0, sink)

	r.live = &stepWriter{buffer: buffer, refs: refs}
	return r.live
}

// Delta writes only accepted model text and reasoning, without Usage or execution logs.
// Delta 只写入已接收的文本与思考，不混入用量和执行日志。
func (r *Storage) Delta(ctx context.Context, f capsule.Frame, data string) (int, error) {
	w := r.writer(ctx, f)
	n, e := w.buffer.Write([]byte(data))
	w.streamed += n
	return n, e
}
