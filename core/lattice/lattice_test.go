package lattice

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestP44Pressure checks pressure, pinning and delayed budget recovery.
// TestP44Pressure 覆盖压力收缩、固定借用和滞后回升。
func TestP44Pressure(t *testing.T) {
	p := NewPool()
	if p.SetPolicy(MemoryPolicy{^uint64(0), false, 10, 85}) == nil {
		t.Fatal("overflow")
	}
	if !p.Store("k", []byte("hello")) {
		t.Fatal("store")
	}
	h, _ := p.Borrow("k")
	p.Sample(1)
	if !p.Stats().Pressure || p.Stats().Clean == 0 {
		t.Fatal(p.Stats())
	}
	if _, e := h.ReadAt(1, 3); e != nil {
		t.Fatal(e)
	}
	h.Release()
	if _, e := h.ReadAt(0, 1); e == nil {
		t.Fatal("stale handle")
	}
	for range 3 {
		p.Sample(2 << 30)
	}
	if p.Stats().Limit == 0 {
		t.Fatal("no recovery")
	}
	if a, ok := availableMemory(); !ok || a == 0 {
		t.Fatal("system memory unavailable")
	}
}

// TestP44Writeback blocks the fourth receipt while another page becomes reusable.
// TestP44Writeback 让第四块保持在途，验证其他确认页可复用。
func TestP44Writeback(t *testing.T) {
	p := NewPool()
	var mu sync.Mutex
	var seen int
	reached := make(chan uint64, 8)
	gate := make(chan struct{})
	defer func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	}()
	s := NewStepBuffer(t.Context(), p, 0, func(ctx context.Context, b DirtyBlock) (WriteReceipt, error) {
		reached <- b.Sequence
		if b.Sequence == 4 {
			<-gate
		}
		mu.Lock()
		seen += len(b.Data)
		mu.Unlock()
		return WriteReceipt{b.Sequence, b.Sequence, b.Digest}, nil
	})
	for range 5 {
		if _, err := s.Write(make([]byte, BlockSize)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Write([]byte("end")); err != nil {
		t.Fatal(err)
	}
	close(gate)
	if err := s.Close(); err != nil || seen != 5*BlockSize+3 || p.Stats().Used != 0 {
		t.Fatal(err, seen, p.Stats())
	}
}

// TestP44Stall checks the full regular ring, emergency bound and receipt mismatch.
// TestP44Stall 验证常规区全阻塞、应急上限和回执错误。
func TestP44Stall(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := NewPool()
	s := NewStepBuffer(ctx, p, 0, func(ctx context.Context, b DirtyBlock) (WriteReceipt, error) {
		<-ctx.Done()
		return WriteReceipt{}, nil
	})
	if _, e := s.Write(make([]byte, StepLimit)); e != nil {
		t.Fatal(e)
	}
	ch := make(chan error, 1)
	go func() { _, e := s.Write([]byte{1}); ch <- e }()
	select {
	case <-ch:
		t.Fatal("overwrote unconfirmed bytes")
	case <-time.After(20 * time.Millisecond):
	}
	free, e := s.Emergency(EmergencyLimit)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Emergency(1); e == nil {
		t.Fatal("reserve overflow")
	}
	free()
	cancel()
	if e = <-ch; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if s.Close() == nil || p.Stats().Used != 0 {
		t.Fatal("invalid acknowledgement")
	}
}

// TestP44BlockEdges forces each boundary with one byte less, exactly, and one byte more.
// TestP44BlockEdges 覆盖四个写回边界及前后一字节的增量。
func TestP44BlockEdges(t *testing.T) {
	p := NewPool()
	for _, edge := range []int{4 * MiB, 8 * MiB, 12 * MiB, 16 * MiB} {
		for _, delta := range []int{-1, 0, 1} {
			size := edge + delta
			var mu sync.Mutex
			lengths := map[uint64]int{}
			buf := NewStepBuffer(t.Context(), p, 0, func(ctx context.Context, b DirtyBlock) (WriteReceipt, error) {
				mu.Lock()
				lengths[b.Sequence] = len(b.Data)
				mu.Unlock()
				return WriteReceipt{b.Sequence, b.Sequence, b.Digest}, nil
			})
			if _, e := buf.Write(make([]byte, size)); e != nil {
				t.Fatal(e)
			}
			if e := buf.Close(); e != nil {
				t.Fatal(e)
			}
			for i, remain := uint64(1), size; remain > 0; i, remain = i+1, remain-BlockSize {
				if lengths[i] != min(BlockSize, remain) {
					t.Fatal(size, lengths)
				}
			}
			if p.Stats().Used != 0 {
				t.Fatal(p.Stats())
			}
		}
	}
}

// TestCrossStepPressure wakes a blocked producer when a different Step returns the only page.
// TestCrossStepPressure 验证其他步骤的写回能唤醒等待者，同时覆盖等待取消。
func TestCrossStepPressure(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		p := NewPool()
		hold, e := p.Reserve(128*MiB - BlockSize - 256)
		if e != nil {
			t.Fatal(e)
		}
		started := make(chan struct{})
		ready := make(chan struct{})
		slow := NewStepBuffer(t.Context(), p, 0, func(ctx context.Context, b DirtyBlock) (WriteReceipt, error) {
			close(started)
			<-ready
			return WriteReceipt{b.Sequence, 1, b.Digest}, nil
		})
		if _, err := slow.Write(make([]byte, BlockSize)); err != nil {
			t.Fatal(err)
		}
		<-started
		ctx, cancel := context.WithCancel(t.Context())
		next := NewStepBuffer(ctx, p, 0, func(ctx context.Context, b DirtyBlock) (WriteReceipt, error) {
			return WriteReceipt{b.Sequence, 2, b.Digest}, nil
		})
		ch := make(chan error, 1)
		go func() { _, e := next.Write([]byte("waiting")); ch <- e }()
		// Observe the registered waiter, so the result cannot depend on a fixed sleep.
		// 观察已登记的等待者，避免用固定休眠猜测调度进度。
		deadline := time.Now().Add(3 * time.Second)
		for {
			p.mu.Lock()
			registered := p.progress != nil
			p.mu.Unlock()
			if registered {
				break
			}
			if time.Now().After(deadline) {
				cancel()
				close(ready)
				t.Fatal("waiter not registered")
			}
			runtime.Gosched()
		}
		if cancelEarly {
			cancel()
		} else {
			close(ready)
		}
		err := <-ch
		if cancelEarly {
			close(ready)
		}
		if cancelEarly && !errors.Is(err, context.Canceled) || !cancelEarly && err != nil {
			t.Fatal(err)
		}
		if err = slow.Close(); err != nil {
			t.Fatal(err)
		}
		if err = next.Close(); err != nil {
			t.Fatal(err)
		}
		cancel()
		hold()
		if p.Stats().Used != 0 {
			t.Fatal("outstanding allocation", p.Stats())
		}
	}
}
