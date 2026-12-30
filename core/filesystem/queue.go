package filesystem

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// WriteRequest borrows immutable bytes until completion. Offset -1 allows a blind append.
// WriteRequest 在完成前借用不可变字节。偏移为负一时允许直接追加。
type WriteRequest struct {
	Root, Path string
	Data       []byte
	Offset     int64
	Barrier    bool
}

// IOResult describes a completed and verified write, never just admission.
// IOResult 表示完成核验的实际写入，不能以入队代替。
type IOResult struct {
	Offset  int64
	Written int
	Err     error
}

// job keeps an independent completion channel for each caller.
// job 为每个调用者保留独立完成通知。
type job struct {
	WriteRequest
	done chan IOResult
}

// Scheduler bounds intake and preserves root order through a fixed set of writers.
// Scheduler 限制入口数量，同一根始终分配给同一个写入者。
type Scheduler struct {
	mu      sync.RWMutex
	closed  bool
	workers []chan job
	wg      sync.WaitGroup
}

// NewScheduler starts bounded queues owned by the session manager.
// NewScheduler 启动会话管理器负责关闭的有界队列。
func NewScheduler() *Scheduler {
	s := &Scheduler{}
	for i := 0; i < 4; i++ {
		q := make(chan job, 32)
		s.workers = append(s.workers, q)
		s.wg.Go(func() { serve(q) })
	}
	return s
}

// Close rejects further writes before draining all admitted operations.
// Close 截止新写入，再等待所有已接收操作完成。
func (s *Scheduler) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		for _, q := range s.workers {
			close(q)
		}
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// Append honors cancellation before admission. Accepted buffers remain pinned through verification.
// Append 在准入前响应取消，已接收的缓冲区在核验前保持固定。
func (s *Scheduler) Append(ctx context.Context, r WriteRequest) IOResult {
	if err := ctx.Err(); err != nil {
		return IOResult{Err: err}
	}
	if s == nil {
		return appendVerified(r)
	}
	if r.Root == "" || r.Path == "" {
		return IOResult{Err: ErrScope}
	}
	j := job{r, make(chan IOResult, 1)}
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return IOResult{Err: os.ErrClosed}
	}
	key := sha256.Sum256([]byte(r.Root))
	q := s.workers[int(key[0])%len(s.workers)]
	select {
	case q <- j:
		s.mu.RUnlock()
		return <-j.done
	case <-ctx.Done():
		s.mu.RUnlock()
		return IOResult{Err: ctx.Err()}
	}
}

// serve coalesces small adjacent writes without crossing a root or barrier.
// serve 合并相邻小写入，不跨越根和提交屏障。
func serve(q <-chan job) {
	for first := range q {
		batch := []job{first}
		size := len(first.Data)
		if !first.Barrier && size < 1<<20 {
			tm := time.NewTimer(5 * time.Millisecond)
		collect:
			for size < 1<<20 {
				select {
				case j, ok := <-q:
					if !ok {
						break collect
					}
					batch = append(batch, j)
					size += len(j.Data)
					if j.Barrier {
						break collect
					}
				case <-tm.C:
					break collect
				}
			}
			tm.Stop()
		}
		for len(batch) > 0 {
			a := batch[0]
			n := 1
			r := a.WriteRequest
			for n < len(batch) && !r.Barrier && batch[n].Path == r.Path && batch[n].Root == r.Root && batch[n].Offset < 0 && len(r.Data)+len(batch[n].Data) <= 1<<20 {
				if n == 1 {
					r.Data = append(make([]byte, 0, size), r.Data...)
				}
				r.Data = append(r.Data, batch[n].Data...)
				r.Barrier = batch[n].Barrier
				n++
			}
			out := appendVerified(r)
			for _, j := range batch[:n] {
				if out.Err == nil {
					out.Written = len(j.Data)
				}
				j.done <- out
				out.Offset += int64(len(j.Data))
			}
			batch = batch[n:]
		}
	}
}

// appendVerified checks the expected position and verifies the newly appended bytes in small ranges.
// appendVerified 校验追加位置并按小块读回核实，失败时不返回成功凭据。
func appendVerified(r WriteRequest) (out IOResult) {
	f, e := os.OpenFile(r.Path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if e != nil {
		out.Err = e
		return
	}
	defer func() { out.Err = errors.Join(out.Err, f.Close()) }()
	off, e := f.Seek(0, io.SeekEnd)
	out.Offset = off
	if e != nil {
		out.Err = e
		return
	}
	if r.Offset >= 0 && off != r.Offset {
		out.Err = ErrConflict
		return
	}
	out.Written, e = f.Write(r.Data)
	if e == nil && out.Written != len(r.Data) {
		e = io.ErrShortWrite
	}
	if e == nil && r.Barrier {
		e = f.Sync()
	}
	if e == nil {
		want := sha256.Sum256(r.Data)
		h := sha256.New()
		_, e = io.Copy(h, io.NewSectionReader(f, off, int64(len(r.Data))))
		if e == nil && string(h.Sum(nil)) != string(want[:]) {
			e = ErrConflict
		}
	}
	out.Err = e
	return
}

// Replace publishes a complete temporary file in the target directory.
// Replace 在目标目录写完并关闭临时文件后原子替换。
func Replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".writing-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	n, err := f.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
