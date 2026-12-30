package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestP44FileIO covers scope checks, queue order and closure.
// TestP44FileIO 覆盖范围校验、队列顺序和关闭。
func TestP44FileIO(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "a")
	s := NewScheduler()
	defer s.Close()
	if e := Replace(p, []byte("first")); e != nil {
		t.Fatal(e)
	}
	for _, n := range []int64{0, 5} {
		r := s.Append(t.Context(), WriteRequest{Root: d, Path: p, Data: []byte("next"), Offset: n, Barrier: true})
		if (n == 0) != errors.Is(r.Err, ErrConflict) {
			t.Fatal(r)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(s.Append(ctx, WriteRequest{}).Err, context.Canceled) {
		t.Fatal("cancel")
	}
	var g sync.WaitGroup
	for range 20 {
		g.Go(func() {
			if r := s.Append(t.Context(), WriteRequest{Root: d, Path: p, Data: []byte{'x'}, Offset: -1}); r.Err != nil {
				t.Error(r.Err)
			}
		})
	}
	g.Wait()
	s.Close()
	if b, e := os.ReadFile(p); e != nil || len(b) != 29 {
		t.Fatal(len(b), e)
	}
	if !errors.Is(s.Append(t.Context(), WriteRequest{Root: d, Path: p}).Err, os.ErrClosed) {
		t.Fatal("closed")
	}
	if _, e := ReadRange(ReadRequest{Root: d, Path: "../outside", Length: 1}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
}
