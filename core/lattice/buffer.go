package lattice

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"sync"
)

// DirtyBlock stays pinned and immutable until the matching write receipt arrives.
// DirtyBlock 在对应回执返回前保持固定且不可变。
type DirtyBlock struct {
	Sequence uint64
	Data     []byte
	Digest   [32]byte
}

// WriteReceipt binds a verified record to its exact block.
// WriteReceipt 将已核实记录绑定到原块。
type WriteReceipt struct {
	Sequence, RecordSeq uint64
	Digest              [32]byte
}

// Sink acknowledges only durable blocks.
// Sink 仅确认已可靠写回的块。
type Sink func(context.Context, DirtyBlock) (WriteReceipt, error)

// failedBlock preserves the original page until the interruption snapshot has been read.
// failedBlock 在中断快照读取前保留原始页及其借用。
type failedBlock struct {
	block   DirtyBlock
	release func()
}

// StepBuffer has one producer and at most four outstanding regular blocks.
// StepBuffer 由单个生产者拥有，最多保留四个常规在途块。
type StepBuffer struct {
	pool      *Pool
	ctx       context.Context
	sink      Sink
	seq       uint64
	buf       []byte
	release   func()
	mu        sync.Mutex
	failed    error
	held      []failedBlock
	active    int
	emergency int
	changed   chan struct{}
	closed    bool
	wg        sync.WaitGroup
}

// NewStepBuffer starts with no reserved data pages.
// NewStepBuffer 创建时不预占任何正文页。
func NewStepBuffer(ctx context.Context, p *Pool, start uint64, sink Sink) *StepBuffer {
	return &StepBuffer{ctx: ctx, pool: p, seq: start, sink: sink, changed: make(chan struct{})}
}

// acquire waits for verified completion before recycling any regular capacity.
// acquire 仅在确认写回后允许复用常规额度。
func (s *StepBuffer) acquire(ctx context.Context, n int) error {
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		s.mu.Lock()
		if s.failed != nil {
			e := s.failed
			s.mu.Unlock()
			return e
		}
		var wait <-chan struct{} = s.changed
		if s.active < 4 {
			release, progress := s.pool.reservePage(uint64(n) + 256)
			if release != nil {
				s.active++
				s.mu.Unlock()
				s.release = release
				s.buf = make([]byte, 0, n)
				return nil
			}
			if s.active == 0 {
				if progress == nil {
					s.mu.Unlock()
					return ErrCapacity
				}
				wait = progress
			}
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait:
		}
	}
}

// Write seals regular blocks and never grows into emergency space.
// Write 封存常规块，正常生产不能占用应急区。
func (s *StepBuffer) Write(b []byte) (int, error) { return s.write(s.ctx, b, false) }

// WriteFinal sizes short steps exactly without preallocating a full four MiB.
// WriteFinal 为短步骤按实际尾部申请空间，避免预留四兆字节。
func (s *StepBuffer) WriteFinal(b []byte) (int, error) { return s.write(s.ctx, b, true) }

// WriteFinalContext admits only the closing metadata using the owner's commit context.
// Model cancellation still interrupts every ordinary write and never mutates the context of a running sink.
// WriteFinalContext 仅允许收尾元数据使用提交方的上下文，普通增量继续响应取消。
// 正在写回的协程始终持有原上下文。
func (s *StepBuffer) WriteFinalContext(ctx context.Context, b []byte) (int, error) {
	return s.write(ctx, b, true)
}

// write admits data only while a regular page is available.
// write 仅在常规页可用时允许继续生产。
func (s *StepBuffer) write(ctx context.Context, b []byte, final bool) (int, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	written := 0
	for len(b) > 0 {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		if s.buf == nil {
			size := min(BlockSize, max(16<<10, len(b)))
			if final {
				size = min(size, len(b))
			}
			if err := s.acquire(ctx, size); err != nil {
				return written, err
			}
		}
		if len(s.buf) == cap(s.buf) && cap(s.buf) < BlockSize {
			next := min(BlockSize, max(2*cap(s.buf), len(s.buf)+len(b)))
			// Charge both allocations during the short relocation interval.
			// 搬迁期间同时计入新旧两份额度，空间不足时提前封块。
			release, e := s.pool.Reserve(uint64(next) + 256)
			if e != nil {
				s.seal()
				continue
			}
			grown := make([]byte, len(s.buf), next)
			copy(grown, s.buf)
			s.buf = grown
			s.release()
			s.release = release
		}
		n := min(len(b), cap(s.buf)-len(s.buf))
		s.buf = append(s.buf, b[:n]...)
		b = b[n:]
		written += n
		if len(s.buf) == BlockSize || s.pool.Stats().Pressure {
			s.seal()
		}
	}
	return written, nil
}

// seal hands off one immutable block. A failed receipt remains charged until disposal.
// seal 移交不可变块，失败时保留额度直到显式清理。
func (s *StepBuffer) seal() {
	if len(s.buf) == 0 {
		return
	}
	s.seq++
	blk := DirtyBlock{s.seq, s.buf, sha256.Sum256(s.buf)}
	release := s.release
	s.buf = nil
	s.release = nil
	s.pool.startWrite()
	s.wg.Go(func() {
		defer s.pool.finishWrite()
		r, err := s.sink(s.ctx, blk)
		if err == nil && (r.Sequence != blk.Sequence || r.RecordSeq == 0 || r.Digest != blk.Digest || sha256.Sum256(blk.Data) != blk.Digest) {
			err = errors.New("invalid block receipt")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			if s.failed == nil {
				s.failed = err
			}
			s.held = append(s.held, failedBlock{blk, release})
		} else {
			release()
			s.active--
		}
		close(s.changed)
		s.changed = make(chan struct{})
	})
}

// Emergency reserves only a non-interruptible callback tail, never a normal fifth block.
// Emergency 仅为不可中断的回调尾部预留额度，禁止作为常规第五块。
func (s *StepBuffer) Emergency(n int) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n <= 0 || n > EmergencyLimit-s.emergency {
		return nil, ErrCapacity
	}
	fn, e := s.pool.Reserve(uint64(n))
	if e != nil {
		return nil, e
	}
	s.emergency += n
	return sync.OnceFunc(func() { s.mu.Lock(); defer s.mu.Unlock(); s.emergency -= n; fn() }), nil
}

// Flush confirms the complete prefix including the short tail.
// Flush 等待包括不足一块的尾部在内的连续前缀。
func (s *StepBuffer) Flush() error {
	s.seal()
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}

// Close drains the writer and relinquishes any failed buffers after recovery was selected.
// Close 排空写入，进入恢复路径后释放失败缓冲区。
func (s *StepBuffer) Close() error {
	s.closed = true
	err := s.Flush()
	for _, f := range s.held {
		f.release()
	}
	s.held = nil
	return err
}

// Abort drops the unsealed tail only after the producer has stopped and waits for in-flight writes.
// Abort 在生产者停止后丢弃未封口尾部，等待在途写入退出。
func (s *StepBuffer) Abort() {
	if s.closed {
		return
	}
	if s.buf != nil {
		s.release()
		s.buf = nil
	}
	_ = s.Close()
}

// Unconfirmed visits the remaining live pages only after the producer has stopped.
// Callers merge these borrowed bytes with already confirmed records before Abort.
// Unconfirmed 在生产者停止并排空在途写后借出剩余页，仅用于中断恢复。
// 调用方在 Abort 之前将这些字节与已确认的记录按序合并。
func (s *StepBuffer) Unconfirmed(visit func(uint64, []byte)) {
	s.wg.Wait()
	for _, p := range s.held {
		visit(p.block.Sequence, p.block.Data)
	}
	if len(s.buf) > 0 {
		visit(s.seq+1, s.buf)
	}
}
