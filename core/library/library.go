// Package library coordinates participating agents in one host.
// library 在同一宿主中协调接入的执行者。
package library

import (
	"errors"
	"sync"
	"wittycode/core"
	"wittycode/core/filesystem"
)

var (
	// ErrConflict indicates an incompatible file revision.
	// ErrConflict 表示文件基线不兼容。
	ErrConflict = filesystem.ErrConflict
	// ErrScope rejects unauthorized or ambiguous paths.
	// ErrScope 拒绝越界或不明确的资源范围。
	ErrScope = filesystem.ErrScope
	// ErrStale rejects retired agents, duplicate requests and stale grants.
	// ErrStale 拒绝已退出的执行者、重复请求和过期许可。
	ErrStale = errors.New("stale resource request")
	// ErrDeadlock refuses a new cycle in the wait graph.
	// ErrDeadlock 拒绝形成循环等待的新请求。
	ErrDeadlock = errors.New("cyclic resource wait")
	// ErrReview protects resources awaiting a reliable new baseline.
	// ErrReview 保护尚未建立可靠新基线的存疑资源。
	ErrReview = errors.New("resource awaiting review")
	// ErrRunning keeps a grant exclusive until all writers are stopped.
	// ErrRunning 在所有写入者停止前保留执行保护。
	ErrRunning = errors.New("writer still running")
)

// ResourceID identifies a file or subtree in a canonical working directory.
// ResourceID 标识规范工作目录下的文件或子树。
type ResourceID struct {
	WorktreeID string `json:"worktreeId"`
	Path       string `json:"path"`
}

// FileVersion binds a content digest to a specific physical object.
// FileVersion 将内容摘要绑定到物理文件身份。
type FileVersion struct {
	verified uint64
	Exists   bool
	Identity string
	Digest   string
	Mode     uint32
	Revision int64
}

// ResourceAccess declares one path and its requested extent.
// ResourceAccess 描述单个路径及其访问范围。
type ResourceAccess struct {
	Path  string
	Write bool
	Tree  bool
}

// RequestID identifies a single request within an execution attempt.
// RequestID 标识执行代次内的一次申请。
type RequestID string

// BorrowID is an opaque single-use grant identity.
// BorrowID 为一次性许可身份。
type BorrowID uint64

// Event carries the identity and affected scope of a single transition.
// Event 携带一次状态转移的身份和范围。
type Event struct {
	Borrower  core.AgentRef  `json:"borrower,omitempty"`
	Kind      core.WittyKind `json:"kind"`
	Agent     core.AgentRef  `json:"agent"`
	RequestID RequestID      `json:"requestId"`
	Resource  ResourceID     `json:"resource"`
}

// BorrowRequest groups all paths of one invocation for atomic admission.
// BorrowRequest 聚合一次调用的全部资源，保证同时准入。
type BorrowRequest struct {
	Waiting func()
	// Recheck authorizes a fresh baseline only for one exact context match.
	// Recheck 仅在完整上下文唯一匹配时允许更新这一次写入基线。
	Recheck                             func(path string, content []byte) bool
	ID                                  RequestID
	Agent                               core.AgentRef
	Root, CallID, ToolIndex, InstanceID string
	Resources                           []ResourceAccess
	Expected                            map[string]FileVersion
	Notify                              func(Event)
}

// BorrowGrant cannot confer rights by value alone. The live table is authoritative.
// BorrowGrant 仅标识许可，实际权限由当前活动记录决定。
type BorrowGrant struct {
	ID         BorrowID
	Agent      core.AgentRef
	RequestID  RequestID
	Generation uint64
}

// ChangeEvidence describes bytes or deletion witnessed by the execution host.
// ChangeEvidence 描述宿主实际观测到的写入或删除。
type ChangeEvidence struct {
	Path, OldPath string
	Exists        bool
	Digest        string
	Mode          uint32
}

// Completion closes one mutation after all of its writers have stopped.
// Completion 在所有写入者停止后结束一次修改。
type Completion struct {
	Grant               BorrowGrant
	InstanceID          string
	Changes             []ChangeEvidence
	Quiescent, Complete bool
}

// ChangeRecord records provenance separately from retained ownership.
// ChangeRecord 分别记录变更来源和净变化。
type ChangeRecord struct {
	Resource      ResourceID
	OldPath       string
	Before, After FileVersion
	Kind          core.WittyKind
	NetChanged    bool
	Confirmed     bool
}

// Record persists execution identity, pending scope and ordered observations.
// Record 持久化调用身份、待查范围与有序变更依据。
type Record struct {
	Agent                               core.AgentRef
	InstanceID, ToolIndex, CallID, Root string
	Scope                               []ResourceAccess
	Finished                            bool
	Changes                             []ChangeRecord
	Pending                             []ResourceAccess
}

// Journal atomically creates or replaces a private execution manifest.
// Journal 原子创建或更新本地执行清单。
type Journal interface {
	Save(record Record, initial bool) error
}

// FileState is an immutable view with an independent waiting list.
// FileState 提供带有独立等待队列的只读资源快照。
type FileState struct {
	Resource   ResourceID
	Owner      core.AgentRef
	Readers    []BorrowID
	Writer     BorrowID
	WaitQueue  []RequestID
	Version    FileVersion
	Generation uint64
	Review     bool
}

// Library owns one scheduler. Only metadata and wait edges are protected by mu.
// Library 管理一个调度器，互斥锁仅保护元数据和等待关系。
type Library struct {
	fences     []reviewFence
	deleted    map[core.SessionID]bool
	mu         sync.Mutex
	journal    Journal
	owners     []claim
	reviews    []review
	queue      []*entry
	grants     map[BorrowID]*entry
	seen       map[requestKey]bool
	epochs     map[turnKey]uint64
	closed     map[core.AgentRef]bool
	generation uint64
	wake       chan struct{}
}

// New creates a manager-scoped library with an explicitly supplied journal.
// New 使用显式传入的变更日志创建管理器级资源库。
func New(j Journal) *Library {
	return &Library{deleted: make(map[core.SessionID]bool), journal: j, grants: make(map[BorrowID]*entry), seen: make(map[requestKey]bool), epochs: make(map[turnKey]uint64), closed: make(map[core.AgentRef]bool), wake: make(chan struct{})}
}
