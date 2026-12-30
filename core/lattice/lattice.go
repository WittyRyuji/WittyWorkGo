// Package lattice owns the host budget for reusable pages and unconfirmed Step bytes.
// Package lattice 统一管理宿主的可复用页与步骤待确认内容。
package lattice

import (
	"context"
	"errors"
	"math"
	"slices"
	"sync"
	"time"
)

// MiB is the binary unit used by settings and allocation accounting.
// MiB 统一设置与分配的二进制容量单位。
const MiB = 1 << 20

// BlockSize seals each quarter of the regular Step allowance.
// BlockSize 每达到常规步骤容量的四分之一便封块。
const BlockSize = 4 * MiB

// StepLimit excludes the emergency reserve from ordinary intake.
// StepLimit 限制常规写入，不含应急空间。
const StepLimit = 16 * MiB

// EmergencyLimit bounds uncancellable callback tails.
// EmergencyLimit 限制无法即时取消的回调尾部。
const EmergencyLimit = 8 * MiB

// ErrCapacity prevents overcommit when every remaining page is pinned.
// ErrCapacity 在剩余页均被固定时阻止超额申请。
var ErrCapacity = errors.New("lattice capacity exhausted")

// MemoryPolicy uses binary megabytes and integer percentages.
// MemoryPolicy 以二进制兆字节和整数百分比描述内存策略。
type MemoryPolicy struct {
	LimitMiB    uint64 `json:"limitMiB"`
	Dynamic     bool   `json:"dynamic"`
	FreePercent int    `json:"freePercent"`
	Pressure    int    `json:"pressure"`
}

// DefaultPolicy returns the conservative fixed budget.
// DefaultPolicy 返回默认固定预算。
func DefaultPolicy() MemoryPolicy { return MemoryPolicy{128, false, 10, 85} }

// MemoryPolicyValidate rejects overflow before scaling.
// MemoryPolicyValidate 在单位换算前拒绝溢出。
func MemoryPolicyValidate(p MemoryPolicy) error {
	if p.LimitMiB < 128 || p.LimitMiB > math.MaxInt64/MiB || p.FreePercent < 1 || p.FreePercent > 100 || p.Pressure < 11 || p.Pressure > 100 {
		return ErrCapacity
	}
	return nil
}

// MemoryStats counts each allocation once including pages waiting for IO.
// MemoryStats 对在途写入等每次分配仅计数一次。
type MemoryStats struct {
	Limit    uint64 `json:"limit"`
	Used     uint64 `json:"used"`
	Clean    uint64 `json:"clean"`
	Dirty    uint64 `json:"dirty"`
	Peak     uint64 `json:"peak"`
	Pressure bool   `json:"pressure"`
}

// page holds immutable bytes until all borrows expire.
// page 在所有借用归还前保持内容不变。
type page struct {
	data                  []byte
	refs                  int
	generation, age, cost uint64
	stale                 bool
}

// Pool is shared by every SID owned by one host.
// Pool 由同一宿主的全部会话共享。
type Pool struct {
	// Acknowledgements can release capacity for a different Turn than the writer.
	// 任意回合的写回确认都可能释放其他回合正等待的容量。
	writing   int
	progress  chan struct{}
	mu        sync.Mutex
	p         MemoryPolicy
	stats     MemoryStats
	pages     map[string]*page
	clock     uint64
	safe      int
	available uint64
}

// NewPool creates an empty host pool without preallocating its limit.
// NewPool 创建空池，不按上限预分配内存。
func NewPool() *Pool {
	return &Pool{p: DefaultPolicy(), stats: MemoryStats{Limit: 128 * MiB}, pages: make(map[string]*page)}
}

// Stats snapshots counters under a short lock.
// Stats 在短锁内读取计数。
func (p *Pool) Stats() MemoryStats { p.mu.Lock(); defer p.mu.Unlock(); return p.stats }

// SetPolicy applies settings without invalidating live leases.
// SetPolicy 热更新设置，不撤销活跃借用。
func (p *Pool) SetPolicy(v MemoryPolicy) error {
	if err := MemoryPolicyValidate(v); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.p = v
	p.adjust(p.available, true)
	return nil
}

// Sample recalculates the safe ceiling after external memory pressure.
// Sample 根据外部压力重新估算安全额度。
func (p *Pool) Sample(avail uint64) { p.mu.Lock(); defer p.mu.Unlock(); p.adjust(avail, false) }

// adjust shrinks immediately and waits three safe samples before regrowth.
// adjust 立即缩减额度，连续三次安全采样后才允许回升。
func (p *Pool) adjust(avail uint64, force bool) {
	p.available = avail
	target := p.p.LimitMiB * MiB
	if avail > 0 {
		free := min(avail, uint64(math.MaxInt64)) + p.stats.Used
		sys := free - min(free, max(uint64(64*MiB), free/10))
		if p.p.Dynamic {
			target = min(target, max(128*MiB, free/100*uint64(p.p.FreePercent)))
		}
		target = min(target, sys)
	}
	if force || target <= p.stats.Limit {
		p.stats.Limit = target
	}
	if p.stats.Used >= p.stats.Limit/100*uint64(p.p.Pressure) {
		p.stats.Pressure = true
		p.trim(p.stats.Limit / 100 * uint64(p.p.Pressure-10))
	}
	if target > 0 && p.stats.Used <= target/100*uint64(p.p.Pressure-10) {
		p.safe++
		if p.safe >= 3 {
			p.stats.Pressure = false
			p.stats.Limit = min(target, p.stats.Limit+max(4*MiB, p.stats.Limit/8))
		}
	} else {
		p.safe = 0
	}
}

// Watch samples outside the lock and stops with the host context.
// Watch 在锁外采样并随宿主取消退出。
func (p *Pool) Watch(ctx context.Context) {
	for {
		if a, ok := availableMemory(); ok {
			p.Sample(a)
		}
		delay := 2 * time.Second
		if p.Stats().Pressure {
			delay = 500 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// trim evicts only clean pages with no borrower.
// trim 仅淘汰无人借用的干净页。
func (p *Pool) trim(goal uint64) {
	for p.stats.Used > goal {
		var oldest *page
		var key string
		for k, v := range p.pages {
			if v.refs == 0 && (oldest == nil || v.age < oldest.age) {
				key, oldest = k, v
			}
		}
		if oldest == nil {
			return
		}
		delete(p.pages, key)
		p.stats.Clean -= oldest.cost
		p.stats.Used -= oldest.cost
	}
}

// take accounts for an allocation before it becomes visible.
// take 在实际分配前预扣额度。
func (p *Pool) take(n uint64) bool {
	if n > p.stats.Limit {
		return false
	}
	p.trim(p.stats.Limit - n)
	if p.stats.Used > p.stats.Limit-n {
		return false
	}
	p.stats.Used += n
	p.stats.Peak = max(p.stats.Peak, p.stats.Used)
	return true
}

// Reserve leases scratch or dirty bytes until the returned release function runs.
// Reserve 预留临时或待写字节，返回幂等释放函数。
func (p *Pool) Reserve(n uint64) (func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reserveLocked(n)
}

// reserveLocked accounts each lease once and releases it even if called repeatedly.
// reserveLocked 每份借用只记账一次，允许幂等释放。
func (p *Pool) reserveLocked(n uint64) (func(), error) {
	if !p.take(n) {
		return nil, ErrCapacity
	}
	p.stats.Dirty += n
	return sync.OnceFunc(func() { p.mu.Lock(); defer p.mu.Unlock(); p.stats.Dirty -= n; p.stats.Used -= n }), nil
}

// Store installs immutable versioned content and charges key and metadata bytes.
// Store 存入不可变版本，计入键和页元数据空间。
func (p *Pool) Store(key string, b []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.pages[key]; old != nil {
		return !old.stale && slices.Equal(old.data, b)
	}
	n := uint64(len(key)) + uint64(len(b)) + 128
	if p.stats.Pressure || !p.take(n) {
		return false
	}
	p.clock++
	p.pages[key] = &page{data: slices.Clone(b), generation: p.clock, age: p.clock, cost: n}
	p.stats.Clean += n
	return true
}

// PageHandle pins one version and rejects reads after release.
// PageHandle 固定单个版本，归还后拒绝读取。
type PageHandle struct {
	pool       *Pool
	key        string
	generation uint64
	released   bool
}

// Borrow obtains an immutable lease on a cached version.
// Borrow 获取缓存版本的只读许可。
func (p *Pool) Borrow(key string) (*PageHandle, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.pages[key]
	if v == nil || v.stale {
		return nil, false
	}
	p.clock++
	v.age = p.clock
	v.refs++
	return &PageHandle{pool: p, key: key, generation: v.generation}, true
}

// ReadAt copies only the requested range after validating its generation.
// ReadAt 校验代次后只复制指定范围。
func (h *PageHandle) ReadAt(off, n int) ([]byte, error) {
	p := h.pool
	p.mu.Lock()
	v := p.pages[h.key]
	if h.released || v == nil || v.stale || h.generation != v.generation || off < 0 || n < 0 || off > len(v.data) || n > len(v.data)-off {
		p.mu.Unlock()
		return nil, ErrCapacity
	}
	v.refs++
	p.mu.Unlock()
	b := slices.Clone(v.data[off : off+n])
	p.mu.Lock()
	v.refs--
	p.mu.Unlock()
	return b, nil
}

// Release retires a lease exactly once.
// Release 仅归还一次页面借用。
func (h *PageHandle) Release() {
	p := h.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if !h.released {
		h.released = true
		p.pages[h.key].refs--
	}
}

// startWrite records a pending acknowledgement without charging the pinned page twice.
// startWrite 记录在途写回，已固定的页不重复记账。
func (p *Pool) startWrite() {
	p.mu.Lock()
	p.writing++
	p.mu.Unlock()
}

// finishWrite wakes blocked producers on success and failure so both can recheck admission.
// finishWrite 在成功或失败后唤醒所有等待者重新核对额度。
func (p *Pool) finishWrite() {
	p.mu.Lock()
	p.writing--
	if p.progress != nil {
		close(p.progress)
		p.progress = nil
	}
	p.mu.Unlock()
}

// reservePage observes capacity and the next possible release under one lock.
// reservePage 在同一把锁内检查额度与可能到达的写回确认，防止丢失唤醒。
func (p *Pool) reservePage(n uint64) (release func(), wait <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	release, err := p.reserveLocked(n)
	if err == nil {
		return release, nil
	}
	if p.writing == 0 || n > p.stats.Limit {
		return nil, nil
	}
	if p.progress == nil {
		p.progress = make(chan struct{})
	}
	return nil, p.progress
}
