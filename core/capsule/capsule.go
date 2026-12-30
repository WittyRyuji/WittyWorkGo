/*
    WITTYCODE APPLICATION

	Layer 1 context-engineering package contract and Capsule coordinator

    File    : core/capsule/capsule.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:20
	Note	: Encapsulates per-session sharded JSONL transcripts, SQLite FTS5 pointers, 3-turn UI cache, compaction, and history search.
*/

package capsule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/filesystem"
	"wittycode/core/provider"
)

// region Constants & Sentinel Errors ---------------------------------------

const (
	// TargetShardBytes is the nominal cloud-optimized shard size (8 MiB, ~2 MiB zstd-compressed).
	// TargetShardBytes 是面向云端突发拉取优化的目标分片大小（8 MiB，zstd 压缩后约 2 MiB）。
	TargetShardBytes int64 = 8 * 1024 * 1024

	// RollThresholdBytes rolls to the next shard after completing a record once reaching 90% (7.2 MiB).
	// RollThresholdBytes 为 90% 滚卷触发水位（7.2 MiB），写完当前完整记录后切换下一分片。
	RollThresholdBytes int64 = (TargetShardBytes * 9) / 10

	// HardShardCapBytes is the hard single-shard ceiling (15.9 MiB).
	// HardShardCapBytes 是单个上下文分片文件的硬大小上限（15.9 MiB）。
	HardShardCapBytes int64 = (159 * 1024 * 1024) / 10

	// MaxReadBytes is the reader single-record safety gate (16 MiB).
	// MaxReadBytes 是分片单条记录读取的安全防爆内存闸门（16 MiB）。
	MaxReadBytes uint32 = 16 * 1024 * 1024

	// MaxToolOutputBytes is the hard safety ceiling for one raw tool output body (4 MiB).
	// MaxToolOutputBytes 是单条工具输出的硬截断上限（4 MiB）。
	MaxToolOutputBytes int = 4 * 1024 * 1024

	// InlineToolTokenLimit is the threshold above which tool outputs spill inline into shards with minimal receipts.
	// InlineToolTokenLimit 是工具输出保留回执、正文落盘分片的 Token 阈值（4K tokens）。
	InlineToolTokenLimit int = 4096

	// DefaultWindowTurns is the latest-turn count cached in current_window.jsonl and fetched per scroll page.
	// DefaultWindowTurns 是 current_window.jsonl 缓存及每次上滑懒加载的默认回合数（3 轮）。
	DefaultWindowTurns int = 3
)

// RecordKind identifies the typed payload stored in one context.XXXX.jsonl line.
// RecordKind 标识 context.XXXX.jsonl 单行记录的强类型种类。
type RecordKind string

// Canonical JSONL shard record kinds.
// 标准分片记录类型常量。
const (
	RecordTurn       RecordKind = "turn"
	RecordToolOutput RecordKind = "tool_output"
	RecordCompaction RecordKind = "compaction"
	RecordSwitch     RecordKind = "switch"
)

var (
	// ErrInvalidConfig indicates missing DataLocal or invalid SessionID when opening a Capsule.
	// ErrInvalidConfig 表示打开 Capsule 时缺少 DataLocal 或 SessionID 非法。
	ErrInvalidConfig = errors.New("invalid capsule config")

	// ErrClosed indicates an operation was attempted after Capsule.Close.
	// ErrClosed 表示 Capsule 已关闭后仍尝试操作。
	ErrClosed = errors.New("capsule closed")

	// ErrRecordTooLarge indicates a single JSONL record exceeds HardShardCapBytes.
	// ErrRecordTooLarge 表示单条 JSONL 记录自身即超过 15.9 MiB 分片硬上限。
	ErrRecordTooLarge = errors.New("capsule record exceeds hard shard cap")

	// ErrReadGateExceeded indicates a requested shard pointer exceeds MaxReadBytes (16 MiB).
	// ErrReadGateExceeded 表示待读取记录长度超出 16 MiB 单次读取安全闸门。
	ErrReadGateExceeded = errors.New("capsule read exceeds 16MB gate")

	// ErrShardCorrupt indicates a malformed JSONL record or mismatched shard length.
	// ErrShardCorrupt 表示上下文分片内容损坏或偏移字节长度不匹配。
	ErrShardCorrupt = errors.New("capsule shard record corrupt")

	// ErrSummarizerRequired indicates Compact was invoked with a nil Summarizer.
	// ErrSummarizerRequired 表示调用 Compact 时未提供 Summarizer 实现。
	ErrSummarizerRequired = errors.New("capsule summarizer is nil")
)

//endregion -----------------------------------------------------------------
// region Interfaces & Data Structs -----------------------------------------

// SummarizeRequest describes the older context slice handed to a model-backed Summarizer.
// SummarizeRequest 描述交给模型摘要器执行压缩的历史消息切片与目标预算。
type SummarizeRequest struct {
	SessionID     core.SessionID
	ModelID       string
	Effort        provider.Effort
	PreviousBrief string
	Messages      []provider.Message
	TargetTokens  int
}

// Summarizer synthesizes a concise continuation summary from evicted older turns.
// Summarizer 将待折叠的历史消息压缩为保留关键决策与约束的续写摘要。
type Summarizer interface {
	Summarize(ctx context.Context, req SummarizeRequest) (string, error)
}

// SummarizerFunc adapts a plain function into a Summarizer.
// SummarizerFunc 将普通函数适配为 Summarizer 接口。
type SummarizerFunc func(ctx context.Context, req SummarizeRequest) (string, error)

// Summarize invokes the wrapped function.
// Summarize 调用被包装的摘要函数。
func (f SummarizerFunc) Summarize(ctx context.Context, req SummarizeRequest) (string, error) {
	if f == nil {
		return "", ErrSummarizerRequired
	}
	return f(ctx, req)
}

// Config configures one per-session Capsule instance; zero thresholds default to locked production limits.
// Config 配置单个会话的 Capsule 实例；阈值留零时自动采用锁定的生产指标。
type Config struct {
	// RootWriter fences physical appends across reopen while other SID views are alive.
	// RootWriter 在其他子视图存活时跨根会话重开维持同一追加锁。
	RootWriter           *sync.Mutex
	IO                   *filesystem.Scheduler
	Root                 *Capsule
	ParentSID            core.SessionID
	Local                *core.DataLocal
	SessionID            core.SessionID
	TargetShardBytes     int64
	RollThresholdBytes   int64
	HardShardCapBytes    int64
	MaxReadBytes         uint32
	MaxToolOutputBytes   int
	InlineToolTokenLimit int
	WindowTurns          int
}

// ShardPointer locates one immutable JSONL record inside context.<ShardNo>.jsonl.
// ShardPointer 通过 (shard_no, byte_offset, byte_len) 精确定位单条分片记录。
type ShardPointer struct {
	ShardNo    uint32 `json:"shardNo"`
	ByteOffset int64  `json:"byteOffset"`
	ByteLen    uint32 `json:"byteLen"`
}

// ToolReceipt is the minimal receipt kept in current_context.jsonl and preserved after storage pruning.
// RecordSeq is the immutable logical key used to resolve live shard offsets via session_self.db even after PruneToolOutputs rewrites a shard.
// ToolReceipt 是保留在活跃上下文及存储裁剪后永不丢失的最小工具回执，通过不可变逻辑主键 RecordSeq 免疫裁剪后的物理偏移漂移。
type ToolReceipt struct {
	RecordSeq  uint64       `json:"recordSeq,omitempty"`
	CallID     string       `json:"callId"`
	ToolName   string       `json:"toolName"`
	StatusCode int          `json:"statusCode"`
	OK         bool         `json:"ok"`
	Truncated  bool         `json:"truncated,omitempty"`
	Summary    string       `json:"summary"`
	Pointer    ShardPointer `json:"pointer"`
}

// TurnRecord stores one complete user-to-assistant conversational turn verbatim in a shard.
// Optional ContextMessages (not persisted to shards) lets callers store a compact, immutable view in current_context.jsonl
// while keeping full verbatim tool traces in cold shards and current_window.jsonl.
// TurnRecord 在分片中完整逐字记录一轮用户到助手的对话内容与用量；可选 ContextMessages（不落盘至分片）用于向 current_context.jsonl 写入轻量不可变活跃上下文。
type TurnRecord struct {
	Commit              *Frame             `json:"-"`
	ToolStates          map[string]string  `json:"toolStates,omitempty"`
	TurnSeq             uint32             `json:"turnSeq"`
	ModelID             string             `json:"modelId,omitempty"`
	Effort              provider.Effort    `json:"effort,omitempty"`
	Status              string             `json:"status,omitempty"`
	ErrorText           string             `json:"errorText,omitempty"`
	IncompleteReason    string             `json:"incompleteReason,omitempty"`
	Messages            []provider.Message `json:"messages"`
	ContextMessages     []provider.Message `json:"-"`
	PreserveHeaderModel bool               `json:"-"`
	Usage               *provider.Usage    `json:"usage,omitempty"`
	CreatedAt           int64              `json:"createdAt"`
}

// ToolOutputRecord stores a >4K-token tool output inline in context.XXXX.jsonl (capped at 4 MB).
// ToolOutputRecord 在分片内联存储超出 4K token 的工具原始正文（硬顶 4 MB），裁剪时仅清空 Body。
type ToolOutputRecord struct {
	TurnSeq    uint32 `json:"turnSeq"`
	CallID     string `json:"callId"`
	ToolName   string `json:"toolName"`
	StatusCode int    `json:"statusCode"`
	OK         bool   `json:"ok"`
	Truncated  bool   `json:"truncated,omitempty"`
	Summary    string `json:"summary"`
	Body       string `json:"body,omitempty"`
	Pruned     bool   `json:"pruned,omitempty"`
	CreatedAt  int64  `json:"createdAt"`
}

// CompactionRecord logs one committed context compaction boundary and synthesized summary.
// CompactionRecord 记录一次已提交的上下文压缩边界、模型档位及生成的摘要正文。
type CompactionRecord struct {
	CommitID     string             `json:"commitId,omitempty"`
	StepEnd      int                `json:"stepEnd,omitempty"`
	UpToTurnSeq  uint32             `json:"upToTurnSeq"`
	ModelID      string             `json:"modelId,omitempty"`
	Effort       provider.Effort    `json:"effort,omitempty"`
	Summary      string             `json:"summary"`
	KeptMessages []provider.Message `json:"keptMessages,omitempty"`
	TokensBefore int                `json:"tokensBefore"`
	TokensAfter  int                `json:"tokensAfter"`
	CreatedAt    int64              `json:"createdAt"`
}

// SwitchRecord logs an effective lazy A->B cross-model switch event inside the session history.
// SwitchRecord 记录会话内实际生效的一次 A->B 跨模型切换事件。
type SwitchRecord struct {
	TurnSeq             uint32          `json:"turnSeq"`
	FromModel           string          `json:"fromModel,omitempty"`
	ToModel             string          `json:"toModel"`
	ToEffort            provider.Effort `json:"toEffort,omitempty"`
	Compacted           bool            `json:"compacted,omitempty"`
	PreserveHeaderModel bool            `json:"-"`
	CreatedAt           int64           `json:"createdAt"`
}

// Record is the strongly-typed envelope written as one line inside context.XXXX.jsonl.
// Record 是写入 context.XXXX.jsonl 每行的强类型记录信封。
type Record struct {
	Frame      *Frame            `json:"frame,omitempty"`
	Seq        uint64            `json:"seq"`
	SessionID  core.SessionID    `json:"sid"`
	TurnSeq    uint32            `json:"turnSeq"`
	Kind       RecordKind        `json:"kind"`
	Role       provider.Role     `json:"role,omitempty"`
	CreatedAt  int64             `json:"createdAt"`
	Turn       *TurnRecord       `json:"turn,omitempty"`
	ToolOutput *ToolOutputRecord `json:"toolOutput,omitempty"`
	Compaction *CompactionRecord `json:"compaction,omitempty"`
	Switch     *SwitchRecord     `json:"switch,omitempty"`
}

// WindowBlock represents one rendered UI block cached inside current_window.jsonl.
// WindowBlock 表示缓存在 current_window.jsonl 中的单个结构化界面渲染块。
type WindowBlock struct {
	Index    string       `json:"index,omitempty"`
	Brief    string       `json:"brief,omitempty"`
	Kind     string       `json:"kind"`
	Text     string       `json:"text,omitempty"`
	MimeType string       `json:"mimeType,omitempty"`
	DataURL  string       `json:"dataUrl,omitempty"`
	CallID   string       `json:"callId,omitempty"`
	ToolName string       `json:"toolName,omitempty"`
	Args     string       `json:"args,omitempty"`
	IsError  bool         `json:"isError,omitempty"`
	Receipt  *ToolReceipt `json:"receipt,omitempty"`
}

// WindowTurn represents one structured turn cached in current_window.jsonl for instant 1-read UI hydration.
// WindowTurn 表示 current_window.jsonl 中缓存的单轮结构化视图（支撑秒开渲染）。
type WindowTurn struct {
	TurnSeq          uint32          `json:"turnSeq"`
	ModelID          string          `json:"modelId,omitempty"`
	Effort           provider.Effort `json:"effort,omitempty"`
	Status           string          `json:"status,omitempty"`
	ErrorText        string          `json:"errorText,omitempty"`
	IncompleteReason string          `json:"incompleteReason,omitempty"`
	UserBlocks       []WindowBlock   `json:"userBlocks,omitempty"`
	AssistantBlocks  []WindowBlock   `json:"assistantBlocks,omitempty"`
	Usage            *provider.Usage `json:"usage,omitempty"`
	CreatedAt        int64           `json:"createdAt"`
}

// SeenAttachment records a previously delivered attachment in this session for SHA-256 tag deduplication and post-compaction read-back.
// SeenAttachment 记录当前会话内已发送过的附件元数据，用于同 SHA-256 复用自闭合标签及压缩后保留「极短简介 + 本地路径」。
type SeenAttachment struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path,omitempty"`
	IsCached bool   `json:"isCached,omitempty"`
	Bytes    int    `json:"bytes"`
	Lines    int    `json:"lines,omitempty"`
	Brief    string `json:"brief,omitempty"`
}

// PromptState persists a session's stable opening block snapshot, segment fingerprints, cumulative update tokens, and attachment registry inside session.json.
// PromptState 在 session.json 中持久化单会话稳定的开场块快照、初始化标记、重组吸收边界、各段指纹、累计更新块 Token、上次自然日与已发附件表。
type PromptState struct {
	Initialized               bool                      `json:"initialized,omitempty"`
	OpeningBlock              string                    `json:"openingBlock,omitempty"`
	OpeningIsACP              bool                      `json:"openingIsAcp,omitempty"`
	OpeningAbsorbedContextLen int                       `json:"openingAbsorbedContextLen,omitempty"`
	ModelID                   string                    `json:"modelId,omitempty"`
	WindowTier                int                       `json:"windowTier,omitempty"`
	CompactionUpTo            uint32                    `json:"compactionUpto,omitempty"`
	SegmentHashes             map[string]string         `json:"segmentHashes,omitempty"`
	UpdateTokens              int                       `json:"updateTokens,omitempty"`
	LastDate                  string                    `json:"lastDate,omitempty"`
	AnswerLang                string                    `json:"answerLang,omitempty"`
	ThinkingLang              string                    `json:"thinkingLang,omitempty"`
	WorkingDir                string                    `json:"workingDir,omitempty"`
	NextFileID                int                       `json:"nextFileId,omitempty"`
	SeenAttachments           map[string]SeenAttachment `json:"seenAttachments,omitempty"`
}

// ClonePromptState returns a deep copy of src (or nil when src is nil) so concurrent callers never alias mutable maps.
// ClonePromptState 返回 PromptState 的深拷贝（入参为 nil 时返回 nil），避免并发调用共享内部 map。
func ClonePromptState(src *PromptState) *PromptState {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.SegmentHashes) > 0 {
		cp.SegmentHashes = make(map[string]string, len(src.SegmentHashes))
		for k, v := range src.SegmentHashes {
			cp.SegmentHashes[k] = v
		}
	} else {
		cp.SegmentHashes = nil
	}
	if len(src.SeenAttachments) > 0 {
		cp.SeenAttachments = make(map[string]SeenAttachment, len(src.SeenAttachments))
		for k, v := range src.SeenAttachments {
			cp.SeenAttachments[k] = v
		}
	} else {
		cp.SeenAttachments = nil
	}
	return &cp
}

// SessionHeader combines human-readable session metadata persisted in session.json with context shard cursors stored in session_self.db.
// SessionHeader 汇聚存于 session.json 的会话基本信息（唯一真相源）与存于 session_self.db 的上下文分片游标，并与 session/index.db 对齐。
type SessionHeader struct {
	RootSID, ParentSID core.SessionID
	SessionID          core.SessionID   `json:"sid"`
	Title              string           `json:"title"`
	WorkspaceID        core.WorkspaceID `json:"wid,omitempty"`
	ProjectID          core.ProjectID   `json:"pid,omitempty"`
	MetaID             string           `json:"metaId,omitempty"`
	ModelID            string           `json:"modelId,omitempty"`
	Effort             provider.Effort  `json:"effort,omitempty"`
	ContextWindow      int              `json:"contextWindow,omitempty"`
	PermissionMode     string           `json:"permissionMode,omitempty"`
	TurnCount          uint32           `json:"turnCount"`
	Pinned             bool             `json:"pinned"`
	Archived           bool             `json:"archived"`
	Revision           int64            `json:"revision"`
	ActiveShard        uint32           `json:"activeShard"`
	LastTurnSeq        uint32           `json:"lastTurnSeq"`
	CompactionUpTo     uint32           `json:"compactionUpto"`
	UsageLedgerJSON    string           `json:"usageLedgerJson"`
	PromptState        *PromptState     `json:"promptState,omitempty"`
	CreatedAt          int64            `json:"createdAt"`
	UpdatedAt          int64            `json:"updatedAt"`
	LastOpenedAt       int64            `json:"lastOpenedAt,omitempty"`
	DeletedAt          int64            `json:"deletedAt"`
}

// Capsule owns context persistence, sharding, FTS5 indexing, compaction, and cold-shard history search for one session.
// Capsule 管辖单个会话的上下文快照、分片读写、FTS5 索引、压缩与冷分片历史检索。
type Capsule struct {
	mu     *sync.Mutex
	rootID core.SessionID
	cfg    Config
	dir    string
	idx    *selfIndex
	closed bool
}

//endregion -----------------------------------------------------------------
// region Constructors & Lifecycle ------------------------------------------

// New opens or initializes a Capsule under <DataRoot>/session/<sid>.
// New 在 <DataRoot>/session/<sid> 下打开或初始化单个会话的 Capsule。
func New(cfg Config) (*Capsule, error) {
	if cfg.Local == nil {
		return nil, fmt.Errorf("%w: DataLocal is nil", ErrInvalidConfig)
	}
	if err := core.SessionIDValidate(cfg.SessionID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	cfg = normalizeConfig(cfg)
	root := cfg.SessionID
	lock := new(sync.Mutex)
	if cfg.Root == nil && cfg.RootWriter != nil {
		cfg.RootWriter.Lock()
		defer cfg.RootWriter.Unlock()
	}
	if cfg.Root != nil {
		root = cfg.Root.rootID
		if root == cfg.SessionID {
			return nil, ErrInvalidConfig
		}
		lock = cfg.Root.mu
		var e error
		cfg.Local, e = cfg.Local.ForChild(root, cfg.SessionID)
		if e != nil {
			return nil, e
		}
		lock.Lock()
		defer lock.Unlock()
	}

	dir, err := cfg.Local.SessionDir(cfg.SessionID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}

	dbPath, err := cfg.Local.SessionSelfDB(root)
	if err != nil {
		return nil, err
	}
	metaPath, err := cfg.Local.SessionMetaFile(cfg.SessionID)
	if err != nil {
		return nil, err
	}
	_, dbStatErr := os.Stat(dbPath)
	dbWasMissing := os.IsNotExist(dbStatErr)
	_, metaStatErr := os.Stat(metaPath)
	metaExisted := metaStatErr == nil

	idx, err := openSelfIndex(dbPath, metaPath, cfg.SessionID)
	if err != nil {
		return nil, err
	}

	cap := &Capsule{mu: lock, rootID: root,
		cfg: cfg,
		dir: dir,
		idx: idx,
	}
	if cfg.Root != nil {
		cap.dir = cfg.Root.dir
		if err := cap.openChild(); err != nil {
			_ = idx.close()
			return nil, err
		}
		return cap, nil
	}
	hdr, hErr := idx.loadHeader()
	if err := cap.upgradeIndex(context.Background()); err != nil {
		_ = idx.close()
		return nil, err
	}
	needsRebuild := (dbWasMissing && metaExisted) ||
		(hErr == nil && hdr.TurnCount > 0 && hdr.LastTurnSeq == 0)
	if needsRebuild {
		// Reconstruct disposable context index losslessly from shards when session_self.db was removed or empty.
		if _, rErr := cap.RebuildIndex(context.Background()); rErr != nil {
			_ = idx.close()
			return nil, fmt.Errorf("rebuild session index: %w", rErr)
		}
		hdr, hErr = idx.loadHeader()
	}
	if hErr == nil {
		if shards, e := cap.listShardNumbersLocked(); e == nil && len(shards) > 0 {
			_ = cap.repairShardTailLocked(shards[len(shards)-1])
		}
	}
	drift := cap.needsShardPointerRebuildLocked()
	if drift {
		if _, rErr := cap.RebuildIndex(context.Background()); rErr != nil && !errors.Is(rErr, ErrShardCorrupt) {
			_ = idx.close()
			return nil, fmt.Errorf("rebuild shard pointer index: %w", rErr)
		}
	}
	hdr, hErr = idx.loadHeader()
	if hErr != nil {
		_ = idx.close()
		return nil, hErr
	}
	// A crash can leave a committed record ahead of the header.
	// 分片和索引已提交但会话头未更新时，从分片追平水位。
	if ptr, ok, err := idx.latestCompactionPointer(); err == nil && ok {
		if rec, err := cap.readRecordAtLocked(ptr); err == nil && rec.Compaction != nil && rec.Compaction.UpToTurnSeq > hdr.CompactionUpTo {
			hdr.CompactionUpTo = rec.Compaction.UpToTurnSeq
			if err := idx.saveHeader(hdr); err != nil {
				_ = idx.close()
				return nil, err
			}
		}
	}
	// The index transaction may already include TurnEnd while metadata and both projections lag.
	// 索引事务可能已经包含回合完成记录，而元数据与两个投影仍然滞后。
	var committed uint32
	if err = idx.db.QueryRow("SELECT coalesce(max(turn_seq),0) FROM records WHERE sid=? AND kind='turn'", cfg.SessionID).Scan(&committed); err != nil {
		_ = idx.close()
		return nil, err
	}
	force := committed > hdr.LastTurnSeq
	if force {
		if _, err = cap.RebuildIndex(context.Background()); err != nil {
			_ = idx.close()
			return nil, err
		}
		hdr, err = idx.loadHeader()
		if err != nil {
			_ = idx.close()
			return nil, err
		}
	}
	cap.catchUpCachesLocked(force || needsRebuild || drift)
	if cfg.RootWriter != nil {
		cap.mu = cfg.RootWriter
	}
	if path, e := cfg.Local.LegacyWindow(cfg.SessionID); e == nil {
		if _, e = os.Stat(path); e == nil {
			if cache, e := cap.readWindowTurnsLocked(); e == nil && len(cache) > 0 && cache[len(cache)-1].TurnSeq == hdr.LastTurnSeq {
				_ = os.Remove(path)
			}
		}
	}
	return cap, nil
}

// Close flushes and closes the underlying SQLite connection cleanly.
// Close 安全关闭底层 session_self.db 连接并释放句柄。
func (c *Capsule) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	if c.idx != nil {
		return c.idx.close()
	}
	return nil
}

// SessionID returns the validated SessionID owned by this Capsule.
// SessionID 返回本 Capsule 绑定的会话 ID。
func (c *Capsule) SessionID() core.SessionID {
	return c.cfg.SessionID
}

// HardShardCapBytes returns the configured hard per-record / per-shard byte ceiling of this Capsule.
// HardShardCapBytes 返回当前 Capsule 配置的单条记录/单分片硬字节上限。
func (c *Capsule) HardShardCapBytes() int64 {
	if c == nil || c.cfg.HardShardCapBytes <= 0 {
		return HardShardCapBytes
	}
	return c.cfg.HardShardCapBytes
}

// Header returns the current session_header metadata snapshot from session_self.db.
// Header 从 session_self.db 读取当前强类型会话头快照。
func (c *Capsule) Header() (SessionHeader, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return SessionHeader{}, ErrClosed
	}
	return c.idx.loadHeader()
}

// UpdateHeader applies fn to session_header and persists it atomically (bumping Revision & UpdatedAt).
// UpdateHeader 对会话头执行原地更新并递增同步版本号，原子写回 session_self.db。
func (c *Capsule) UpdateHeader(fn func(*SessionHeader)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	hdr, err := c.idx.loadHeader()
	if err != nil {
		return err
	}
	if fn != nil {
		fn(&hdr)
	}
	hdr.SessionID = c.cfg.SessionID
	hdr.Revision++
	hdr.UpdatedAt = time.Now().Unix()
	return c.idx.saveHeader(hdr)
}

// TouchOpened updates lastOpenedAt in session.json without altering updatedAt or sidebar sort order.
// TouchOpened 更新 session.json 中的上次打开时间（lastOpenedAt），不改写 updatedAt 以免打乱侧栏最近排序。
func (c *Capsule) TouchOpened() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	hdr, err := c.idx.loadHeader()
	if err != nil {
		return err
	}
	hdr.LastOpenedAt = time.Now().Unix()
	return c.idx.saveHeader(hdr)
}

// AppendTurn durably appends one full conversational turn to the active shard, updates session_self.db,
// appends its messages to current_context.jsonl, and refreshes the 3-turn current_window.jsonl cache.
// AppendTurn 将完整一轮对话可靠落盘到分片，更新指针/FTS5 索引、活跃上下文与最新 3 轮界面缓存。
func (c *Capsule) AppendTurn(ctx context.Context, turn TurnRecord) (ShardPointer, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ShardPointer{}, false, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return ShardPointer{}, false, err
	}

	hdr, err := c.idx.loadHeader()
	if err != nil {
		return ShardPointer{}, false, err
	}
	if turn.CreatedAt == 0 {
		turn.CreatedAt = time.Now().Unix()
	}
	if turn.TurnSeq == 0 {
		turn.TurnSeq = hdr.LastTurnSeq + 1
	}

	nextSeq, err := c.idx.nextRecordSeq()
	if err != nil {
		return ShardPointer{}, false, err
	}
	rec := Record{
		Seq:       nextSeq,
		SessionID: c.cfg.SessionID,
		TurnSeq:   turn.TurnSeq,
		Kind:      RecordTurn,
		Role:      provider.RoleAssistant,
		CreatedAt: turn.CreatedAt,
		Turn:      &turn,
		Frame:     turn.Commit,
	}

	if f := turn.Commit; f != nil {
		if f.Version != 2 || f.Kind != TurnEnd || len(f.References) == 0 || f.TurnID == "" || turn.TurnSeq != hdr.LastTurnSeq+1 {
			return ShardPointer{}, false, ErrInvalidConfig
		}
		var last, closed uint64
		e := c.idx.db.QueryRow("SELECT coalesce(max(epoch),0),count(CASE WHEN kind='turn_end' THEN 1 END) FROM frames WHERE sid=? AND turn_id=?", rec.SessionID, f.TurnID).Scan(&last, &closed)
		if e != nil {
			return ShardPointer{}, false, e
		}
		if closed != 0 || last > f.Epoch {
			return ShardPointer{}, false, ErrInvalidConfig
		}
		for i, id := range f.References {
			edge, e := c.reference(c.idx.db, rec, id)
			if e != nil || edge.Frame.Step != uint32(i) || i == 0 && edge.Kind != TurnBegin || i != 0 && edge.Kind != StepEnd {
				return ShardPointer{}, false, ErrShardCorrupt
			}
		}
	}
	ptr, nextShard, rolled, err := c.appendShardRecordLocked(hdr.ActiveShard, rec)
	if err != nil {
		return ShardPointer{}, false, err
	}

	searchable := searchableTextForRecord(rec)
	if err := c.idx.insertRecord(rec, ptr, searchable); err != nil {
		return ShardPointer{}, false, err
	}

	hdr.ActiveShard = nextShard
	if turn.TurnSeq > hdr.LastTurnSeq {
		hdr.LastTurnSeq = turn.TurnSeq
	}
	hdr.TurnCount++
	if turn.ModelID != "" && !turn.PreserveHeaderModel {
		hdr.ModelID = turn.ModelID
	}
	if turn.Effort != "" && !turn.PreserveHeaderModel {
		hdr.Effort = turn.Effort
	}
	hdr.Revision++
	hdr.UpdatedAt = turn.CreatedAt
	if err := c.idx.saveHeader(hdr); err != nil {
		return ShardPointer{}, false, err
	}

	activeMsgs, err := c.readCurrentContextLocked()
	if err != nil {
		return ShardPointer{}, false, err
	}
	contextMsgs := turn.ContextMessages
	if len(contextMsgs) == 0 {
		contextMsgs = TurnContext(turn)
	}
	activeMsgs = append(activeMsgs, contextMsgs...)
	if err := c.writeCurrentContextLocked(activeMsgs); err != nil {
		return ShardPointer{}, false, err
	}

	if err := c.appendWindowTurnLocked(turnToWindowTurn(turn)); err != nil {
		return ShardPointer{}, false, err
	}
	return ptr, rolled, nil
}

// StoreToolOutput enforces the 4 MB tool-output safety cap, appends the record to the active shard,
// indexes its summary/excerpt, and returns a minimal ToolReceipt for current_context.jsonl.
// StoreToolOutput 执行 4 MB 工具输出硬截断并将正文内联落盘到分片，返回可嵌入活跃上下文的最小回执。
func (c *Capsule) StoreToolOutput(
	ctx context.Context,
	turnSeq uint32,
	callID, toolName string,
	statusCode int,
	ok bool,
	rawBody string,
) (ToolReceipt, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ToolReceipt{}, false, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return ToolReceipt{}, false, err
	}

	hdr, err := c.idx.loadHeader()
	if err != nil {
		return ToolReceipt{}, false, err
	}
	if turnSeq == 0 {
		turnSeq = hdr.LastTurnSeq + 1
	}

	capped, truncated := TruncateToolOutput(rawBody, c.cfg.MaxToolOutputBytes)
	summary := SummarizeToolOutput(capped, 240)
	now := time.Now().Unix()

	nextSeq, err := c.idx.nextRecordSeq()
	if err != nil {
		return ToolReceipt{}, false, err
	}
	outRec := &ToolOutputRecord{
		TurnSeq:    turnSeq,
		CallID:     strings.TrimSpace(callID),
		ToolName:   strings.TrimSpace(toolName),
		StatusCode: statusCode,
		OK:         ok,
		Truncated:  truncated,
		Summary:    summary,
		Body:       capped,
		CreatedAt:  now,
	}
	rec := Record{
		Seq:        nextSeq,
		SessionID:  c.cfg.SessionID,
		TurnSeq:    turnSeq,
		Kind:       RecordToolOutput,
		Role:       provider.RoleTool,
		CreatedAt:  now,
		ToolOutput: outRec,
	}

	ptr, nextShard, rolled, err := c.appendShardRecordLocked(hdr.ActiveShard, rec)
	if err != nil {
		return ToolReceipt{}, false, err
	}

	searchable := searchableTextForRecord(rec)
	if err := c.idx.insertRecord(rec, ptr, searchable); err != nil {
		return ToolReceipt{}, false, err
	}

	if nextShard != hdr.ActiveShard {
		hdr.ActiveShard = nextShard
		hdr.Revision++
		hdr.UpdatedAt = now
		if err := c.idx.saveHeader(hdr); err != nil {
			return ToolReceipt{}, false, err
		}
	}

	receipt := ToolReceipt{
		RecordSeq:  rec.Seq,
		CallID:     outRec.CallID,
		ToolName:   outRec.ToolName,
		StatusCode: statusCode,
		OK:         ok,
		Truncated:  truncated,
		Summary:    summary,
		Pointer:    ptr,
	}
	return receipt, rolled, nil
}

// AppendSwitch records a committed lazy A->B cross-model switch event into the active shard and header.
// AppendSwitch 将已生效的懒切换 A->B 事件追加到分片并同步更新会话头中的目标模型与档位。
func (c *Capsule) AppendSwitch(ctx context.Context, sw SwitchRecord) (ShardPointer, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ShardPointer{}, false, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return ShardPointer{}, false, err
	}

	hdr, err := c.idx.loadHeader()
	if err != nil {
		return ShardPointer{}, false, err
	}
	if sw.CreatedAt == 0 {
		sw.CreatedAt = time.Now().Unix()
	}
	if sw.TurnSeq == 0 {
		sw.TurnSeq = hdr.LastTurnSeq + 1
	}

	nextSeq, err := c.idx.nextRecordSeq()
	if err != nil {
		return ShardPointer{}, false, err
	}
	rec := Record{
		Seq:       nextSeq,
		SessionID: c.cfg.SessionID,
		TurnSeq:   sw.TurnSeq,
		Kind:      RecordSwitch,
		CreatedAt: sw.CreatedAt,
		Switch:    &sw,
	}

	ptr, nextShard, rolled, err := c.appendShardRecordLocked(hdr.ActiveShard, rec)
	if err != nil {
		return ShardPointer{}, false, err
	}
	if err := c.idx.insertRecord(rec, ptr, searchableTextForRecord(rec)); err != nil {
		return ShardPointer{}, false, err
	}

	hdr.ActiveShard = nextShard
	if sw.ToModel != "" && !sw.PreserveHeaderModel {
		hdr.ModelID = sw.ToModel
	}
	if !sw.PreserveHeaderModel {
		hdr.Effort = sw.ToEffort
	}
	hdr.Revision++
	hdr.UpdatedAt = sw.CreatedAt
	if err := c.idx.saveHeader(hdr); err != nil {
		return ShardPointer{}, false, err
	}
	return ptr, rolled, nil
}

// FormatReceiptText formats a ToolReceipt into a concise string suitable for provider.ToolResult.Output.
// FormatReceiptText 将 ToolReceipt 格式化为紧凑回执文本，供活跃上下文中的工具结果消息引用。
func FormatReceiptText(r ToolReceipt) string {
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Sprintf("[tool:%s status=%d ok=%t] %s", r.ToolName, r.StatusCode, r.OK, r.Summary)
	}
	return "[receipt] " + string(raw)
}

// normalizeConfig fills zero-valued numeric thresholds with locked production defaults.
// normalizeConfig 为零值配置项填充锁定的生产默认阈值。
func normalizeConfig(cfg Config) Config {
	if cfg.TargetShardBytes <= 0 {
		cfg.TargetShardBytes = TargetShardBytes
	}
	if cfg.RollThresholdBytes <= 0 {
		cfg.RollThresholdBytes = (cfg.TargetShardBytes * 9) / 10
	}
	if cfg.HardShardCapBytes <= 0 {
		cfg.HardShardCapBytes = HardShardCapBytes
	}
	if cfg.RollThresholdBytes > cfg.HardShardCapBytes {
		cfg.RollThresholdBytes = cfg.HardShardCapBytes
	}
	if cfg.MaxReadBytes == 0 {
		cfg.MaxReadBytes = MaxReadBytes
	}
	if cfg.MaxToolOutputBytes <= 0 {
		cfg.MaxToolOutputBytes = MaxToolOutputBytes
	}
	if cfg.InlineToolTokenLimit <= 0 {
		cfg.InlineToolTokenLimit = InlineToolTokenLimit
	}
	if cfg.WindowTurns <= 0 {
		cfg.WindowTurns = DefaultWindowTurns
	}
	return cfg
}

//endregion -----------------------------------------------------------------
