/*
    WITTYCODE APPLICATION

	Per-session SQLite pointer & FTS5 trigram index (PostgreSQL + PGV 1:1 schema compatible)

    File    : core/capsule/index.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:20
	Note	: Uses ANSI SQL (no AUTOINCREMENT / no INSERT OR REPLACE / no PG reserved 'offset' keyword) and supports full rebuild from shards.
*/

package capsule

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"wittycode/core"
	"wittycode/core/provider"
)

// region Constants & Schema ------------------------------------------------

// maxIndexTextBytes caps searchable FTS5 text per record so session_self.db stays compact.
// maxIndexTextBytes 限制单条写入 FTS5 的可检索文本长度，确保 session_self.db 长期保持轻量。
const maxIndexTextBytes = 16 * 1024

// selfIndexSchema stores ONLY disposable context indexing state (shard cursors, byte-offset pointers, and FTS5 trigram index).
// Session basic metadata lives exclusively in session/<sid>/session.json as the single source of truth.
// selfIndexSchema 在 session_self.db 中仅存放可抛弃重建的上下文索引数据（分片游标、字节偏移指针与 FTS5 倒排），会话基本信息统一归 session.json 独占管理。
const selfIndexSchema = `
CREATE TABLE IF NOT EXISTS context_state (
	sid             TEXT PRIMARY KEY,
	active_shard    BIGINT NOT NULL DEFAULT 0,
	last_turn_seq   BIGINT NOT NULL DEFAULT 0,
	compaction_upto BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS records (
	seq          INTEGER PRIMARY KEY,
	sid          TEXT NOT NULL,
	turn_seq     BIGINT NOT NULL,
	kind         TEXT NOT NULL,
	role         TEXT NOT NULL DEFAULT '',
	shard_no     BIGINT NOT NULL,
	byte_offset  BIGINT NOT NULL,
	byte_len     BIGINT NOT NULL,
	content_hash TEXT NOT NULL DEFAULT '',
	pruned       BOOLEAN NOT NULL DEFAULT FALSE,
	created_at   BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS tool_calls (
 sid TEXT NOT NULL,
    turn_seq INTEGER NOT NULL,
    tool_index INTEGER NOT NULL,
    call_id TEXT NOT NULL,
    tool_name TEXT NOT NULL,
    record_seq INTEGER NOT NULL,
    status TEXT NOT NULL,
    exit_code INTEGER,
    summary TEXT,
    PRIMARY KEY (sid,turn_seq,tool_index)
);
CREATE TABLE IF NOT EXISTS frames(sid TEXT NOT NULL,turn_id TEXT NOT NULL,step INTEGER NOT NULL,block INTEGER NOT NULL,kind TEXT NOT NULL,seq INTEGER UNIQUE,epoch INTEGER NOT NULL, PRIMARY KEY(sid,turn_id,step,block,kind));
CREATE TABLE IF NOT EXISTS search_overflow(seq INTEGER PRIMARY KEY);
CREATE TABLE IF NOT EXISTS index_versions (name TEXT PRIMARY KEY, version INTEGER NOT NULL);

CREATE INDEX IF NOT EXISTS idx_records_turn  ON records (turn_seq DESC, seq DESC);
CREATE INDEX IF NOT EXISTS idx_records_shard ON records (shard_no, byte_offset);

CREATE VIRTUAL TABLE IF NOT EXISTS records_fts USING fts5(
	content,
	tokenize = 'trigram', content='', contentless_delete=1, detail=none
);
`

// sessionMetaDoc is the clean, human-readable JSON schema persisted atomically to session/<sid>/session.json.
// sessionMetaDoc 是原子落盘到 session/<sid>/session.json 的轻量可读会话基本信息结构（不含内部分片偏移细节）。
type sessionMetaDoc struct {
	RootSID        core.SessionID   `json:"rootSessionId,omitempty"`
	ParentSID      core.SessionID   `json:"parentSessionId,omitempty"`
	SessionID      core.SessionID   `json:"sid"`
	Title          string           `json:"title"`
	WorkspaceID    core.WorkspaceID `json:"wid,omitempty"`
	ProjectID      core.ProjectID   `json:"pid,omitempty"`
	MetaID         string           `json:"metaId,omitempty"`
	ModelID        string           `json:"modelId,omitempty"`
	Effort         provider.Effort  `json:"effort,omitempty"`
	ContextWindow  int              `json:"contextWindow,omitempty"`
	PermissionMode string           `json:"permissionMode,omitempty"`
	TurnCount      uint32           `json:"turnCount"`
	Pinned         bool             `json:"pinned,omitempty"`
	Archived       bool             `json:"archived,omitempty"`
	Revision       int64            `json:"revision"`
	Usage          json.RawMessage  `json:"usage,omitempty"`
	PromptState    *PromptState     `json:"promptState,omitempty"`
	CreatedAt      int64            `json:"createdAt"`
	UpdatedAt      int64            `json:"updatedAt"`
	LastOpenedAt   int64            `json:"lastOpenedAt,omitempty"`
	DeletedAt      int64            `json:"deletedAt,omitempty"`
}

// contextState holds shard-level context indexing cursors persisted in session_self.db.
// contextState 保存 session_self.db 中与分片归档直接绑定的上下文游标。
type contextState struct {
	ActiveShard    uint32
	LastTurnSeq    uint32
	CompactionUpTo uint32
}

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// selfIndex manages one session's session_self.db context index handle and session.json metadata file path.
// selfIndex 封装单会话的 session_self.db 上下文索引句柄与 session.json 基本信息路径。
type selfIndex struct {
	db       *sql.DB
	metaPath string
	sid      core.SessionID
}

// searchHit identifies one matched shard pointer returned by FTS5 or short-query search.
// searchHit 表示 FTS5 或短词检索命中的单条分片指针记录。
type searchHit struct {
	seq     uint64
	turnSeq uint32
	kind    RecordKind
	role    provider.Role
	ptr     ShardPointer
}

// shardPointerUpdate carries refreshed byte offset/length/pruned flags after rewriting a shard.
// shardPointerUpdate 承载分片裁剪重写后需要批量更新的字节偏移与裁剪标记。
type shardPointerUpdate struct {
	seq        uint64
	byteOffset int64
	byteLen    uint32
	pruned     bool
}

//endregion -----------------------------------------------------------------
// region Open, Header & Record Persistence ---------------------------------

// sqliteConnDSN builds a modernc.org/sqlite file: URI applying busy_timeout, WAL, synchronous, and temp_store pragmas per connection.
// sqliteConnDSN 构造带 connection-level PRAGMA 参数的 SQLite file: DSN，保证任意连接创建时即具备 WAL 与 5s busy_timeout。
func sqliteConnDSN(dbPath string) string {
	slashed := filepath.ToSlash(filepath.Clean(dbPath))
	encoded := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(slashed)
	u := url.URL{
		Scheme:   "file",
		Opaque:   encoded,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)",
	}
	return u.String()
}

// sqliteReadOnlyDSN builds a strictly read-only SQLite file: URI (mode=ro, query_only=ON), appending immutable=1
// when no -wal sidecar exists so cleanly closed legacy WAL DBs are read without materializing orphan -wal/-shm files.
// sqliteReadOnlyDSN 构造纯只读 SQLite file: DSN；当磁盘无未合并 -wal 时附加 immutable=1，彻底杜绝扫描旧 WAL 库后残留 -wal/-shm 侧文件。
func sqliteReadOnlyDSN(dbPath string) string {
	slashed := filepath.ToSlash(filepath.Clean(dbPath))
	encoded := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(slashed)
	rawQuery := "mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(ON)"
	if _, err := os.Stat(dbPath + "-wal"); errors.Is(err, os.ErrNotExist) {
		rawQuery += "&immutable=1"
	}
	u := url.URL{
		Scheme:   "file",
		Opaque:   encoded,
		RawQuery: rawQuery,
	}
	return u.String()
}

// openSelfIndex opens session_self.db (context index), migrates any legacy session_header row into session.json once, and ensures session.json + context_state exist.
// openSelfIndex 以 WAL 模式打开上下文索引库 session_self.db，自动将旧版 session_header 一次性迁移至 session.json 并确保索引游标就绪。
func openSelfIndex(dbPath, metaPath string, sid core.SessionID) (*selfIndex, error) {
	db, err := sql.Open("sqlite", sqliteConnDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open session_self.db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if _, err := db.Exec(selfIndexSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init session_self.db schema: %w", err)
	}

	idx := &selfIndex{db: db, metaPath: metaPath, sid: sid}
	const ensureStateSQL = `
		INSERT INTO context_state (sid, active_shard, last_turn_seq, compaction_upto)
		VALUES (?, 0, 0, 0)
		ON CONFLICT (sid) DO NOTHING
	`
	if _, err := db.Exec(ensureStateSQL, string(sid)); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ensure context_state: %w", err)
	}

	// Ensure session.json exists: migrate legacy session_header row transparently if present, else seed a clean initial session.json.
	if _, statErr := os.Stat(metaPath); os.IsNotExist(statErr) {
		if legacyHdr, ok := loadLegacySessionHeader(db, sid); ok {
			if err := idx.saveContextState(contextState{
				ActiveShard:    legacyHdr.ActiveShard,
				LastTurnSeq:    legacyHdr.LastTurnSeq,
				CompactionUpTo: legacyHdr.CompactionUpTo,
			}); err != nil {
				_ = db.Close()
				return nil, err
			}
			if err := writeSessionMetaAtomic(metaPath, headerToMetaDoc(legacyHdr)); err != nil {
				_ = db.Close()
				return nil, err
			}
			_, _ = db.Exec(`DROP TABLE IF EXISTS session_header`)
		} else {
			now := time.Now().Unix()
			initDoc := sessionMetaDoc{
				SessionID: sid,
				Revision:  1,
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := writeSessionMetaAtomic(metaPath, initDoc); err != nil {
				_ = db.Close()
				return nil, err
			}
		}
	} else if hasLegacySessionHeaderTable(db) {
		// Retire any leftover legacy session_header table once session.json is already authoritative.
		_, _ = db.Exec(`DROP TABLE IF EXISTS session_header`)
	}
	return idx, nil
}

// close shuts down the underlying SQLite connection.
// close 关闭底层 SQLite 数据库连接。
func (s *selfIndex) close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// loadContextState reads shard cursors from session_self.db's context_state table.
// loadContextState 从 session_self.db 的 context_state 表读取上下文分片游标。
func (s *selfIndex) loadContextState() (contextState, error) {
	var activeShard, lastTurnSeq, compactionUpTo int64
	err := s.db.QueryRow(
		`SELECT active_shard, last_turn_seq, compaction_upto FROM context_state WHERE sid = ?`,
		string(s.sid),
	).Scan(&activeShard, &lastTurnSeq, &compactionUpTo)
	if err != nil {
		if err == sql.ErrNoRows {
			return contextState{}, nil
		}
		return contextState{}, fmt.Errorf("load context_state: %w", err)
	}
	return contextState{
		ActiveShard:    uint32(max(activeShard, 0)),
		LastTurnSeq:    uint32(max(lastTurnSeq, 0)),
		CompactionUpTo: uint32(max(compactionUpTo, 0)),
	}, nil
}

// saveContextState upserts shard cursors into session_self.db's context_state table.
// saveContextState 更新 session_self.db 的上下文分片游标。
func (s *selfIndex) saveContextState(st contextState) error {
	const q = `
		INSERT INTO context_state (sid, active_shard, last_turn_seq, compaction_upto)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (sid) DO UPDATE SET
			active_shard    = excluded.active_shard,
			last_turn_seq   = excluded.last_turn_seq,
			compaction_upto = excluded.compaction_upto
	`
	if _, err := s.db.Exec(q, string(s.sid), int64(st.ActiveShard), int64(st.LastTurnSeq), int64(st.CompactionUpTo)); err != nil {
		return fmt.Errorf("save context_state: %w", err)
	}
	return nil
}

// loadHeader composes SessionHeader from session.json (sole metadata truth) plus context_state cursors from session_self.db.
// loadHeader 从 session.json 读取会话基本信息，并拼接 session_self.db 中的分片游标返回完整 SessionHeader。
func (s *selfIndex) loadHeader() (SessionHeader, error) {
	doc, err := readSessionMetaFile(s.metaPath, s.sid)
	if err != nil {
		return SessionHeader{}, err
	}
	st, err := s.loadContextState()
	if err != nil {
		return SessionHeader{}, err
	}
	hdr := metaDocToHeader(doc)
	hdr.ActiveShard = st.ActiveShard
	hdr.LastTurnSeq = st.LastTurnSeq
	hdr.CompactionUpTo = st.CompactionUpTo
	return hdr, nil
}

// saveHeader persists session basic metadata atomically to session.json and updates context cursors in session_self.db.
// saveHeader 将会话基本信息原子落盘到 session.json，并将上下文分片游标更新至 session_self.db。
func (s *selfIndex) saveHeader(hdr SessionHeader) error {
	if hdr.SessionID == "" {
		hdr.SessionID = s.sid
	}
	if err := s.saveContextState(contextState{
		ActiveShard:    hdr.ActiveShard,
		LastTurnSeq:    hdr.LastTurnSeq,
		CompactionUpTo: hdr.CompactionUpTo,
	}); err != nil {
		return err
	}
	return writeSessionMetaAtomic(s.metaPath, headerToMetaDoc(hdr))
}

// hasLegacySessionHeaderTable reports whether a pre-split session_self.db still contains a legacy session_header table.
// hasLegacySessionHeaderTable 检测旧版 session_self.db 是否仍存在待迁移的 session_header 表。
func hasLegacySessionHeaderTable(db *sql.DB) bool {
	var name string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='session_header'`).Scan(&name)
	return err == nil && name == "session_header"
}

// loadLegacySessionHeader reads one pre-split session_header row from an old session_self.db for transparent migration into session.json.
// loadLegacySessionHeader 从旧版 session_self.db 读取 session_header 行以便无感迁移到 session.json。
func loadLegacySessionHeader(db *sql.DB, sid core.SessionID) (SessionHeader, bool) {
	if !hasLegacySessionHeaderTable(db) {
		return SessionHeader{}, false
	}
	const q = `
		SELECT sid, title, wid, pid, meta_id, model_id, effort,
		       turn_count, pinned, archived, revision, active_shard,
		       last_turn_seq, compaction_upto, usage_ledger_json,
		       created_at, updated_at, deleted_at
		FROM session_header
		WHERE sid = ?
	`
	var (
		hdr                         SessionHeader
		sidStr, wid, pid, effort    string
		turnCount, activeShard      int64
		lastTurnSeq, compactionUpTo int64
		pinned, archived            bool
	)
	if err := db.QueryRow(q, string(sid)).Scan(
		&sidStr, &hdr.Title, &wid, &pid, &hdr.MetaID, &hdr.ModelID, &effort,
		&turnCount, &pinned, &archived, &hdr.Revision, &activeShard,
		&lastTurnSeq, &compactionUpTo, &hdr.UsageLedgerJSON,
		&hdr.CreatedAt, &hdr.UpdatedAt, &hdr.DeletedAt,
	); err != nil {
		return SessionHeader{}, false
	}
	hdr.SessionID = core.SessionID(sidStr)
	hdr.WorkspaceID = core.WorkspaceID(wid)
	hdr.ProjectID = core.ProjectID(pid)
	hdr.Effort = provider.Effort(effort)
	hdr.TurnCount = uint32(max(turnCount, 0))
	hdr.Pinned = pinned
	hdr.Archived = archived
	hdr.ActiveShard = uint32(max(activeShard, 0))
	hdr.LastTurnSeq = uint32(max(lastTurnSeq, 0))
	hdr.CompactionUpTo = uint32(max(compactionUpTo, 0))
	return hdr, true
}

// headerToMetaDoc projects SessionHeader basic metadata into the clean session.json wire document.
// headerToMetaDoc 将 SessionHeader 中的会话基本信息映射为 session.json 结构（剥离内部分片游标）。
func headerToMetaDoc(hdr SessionHeader) sessionMetaDoc {
	var usageRaw json.RawMessage
	trimmedUsage := strings.TrimSpace(hdr.UsageLedgerJSON)
	if trimmedUsage != "" && trimmedUsage != "{}" && json.Valid([]byte(trimmedUsage)) {
		usageRaw = json.RawMessage(trimmedUsage)
	}
	return sessionMetaDoc{
		RootSID: hdr.RootSID, ParentSID: hdr.ParentSID,
		SessionID:      hdr.SessionID,
		Title:          hdr.Title,
		WorkspaceID:    hdr.WorkspaceID,
		ProjectID:      hdr.ProjectID,
		MetaID:         hdr.MetaID,
		ModelID:        hdr.ModelID,
		Effort:         hdr.Effort,
		ContextWindow:  hdr.ContextWindow,
		PermissionMode: strings.TrimSpace(hdr.PermissionMode),
		TurnCount:      hdr.TurnCount,
		Pinned:         hdr.Pinned,
		Archived:       hdr.Archived,
		Revision:       hdr.Revision,
		Usage:          usageRaw,
		PromptState:    ClonePromptState(hdr.PromptState),
		CreatedAt:      hdr.CreatedAt,
		UpdatedAt:      hdr.UpdatedAt,
		LastOpenedAt:   hdr.LastOpenedAt,
		DeletedAt:      hdr.DeletedAt,
	}
}

// metaDocToHeader converts a decoded session.json document back into SessionHeader.
// metaDocToHeader 将解码后的 session.json 还原为 SessionHeader。
func metaDocToHeader(doc sessionMetaDoc) SessionHeader {
	usageStr := "{}"
	if len(doc.Usage) > 0 {
		trimmed := strings.TrimSpace(string(doc.Usage))
		if trimmed != "" && trimmed != "null" {
			usageStr = trimmed
		}
	}
	return SessionHeader{
		RootSID: doc.RootSID, ParentSID: doc.ParentSID,
		SessionID:       doc.SessionID,
		Title:           doc.Title,
		WorkspaceID:     doc.WorkspaceID,
		ProjectID:       doc.ProjectID,
		MetaID:          doc.MetaID,
		ModelID:         doc.ModelID,
		Effort:          doc.Effort,
		ContextWindow:   doc.ContextWindow,
		PermissionMode:  strings.TrimSpace(doc.PermissionMode),
		TurnCount:       doc.TurnCount,
		Pinned:          doc.Pinned,
		Archived:        doc.Archived,
		Revision:        doc.Revision,
		UsageLedgerJSON: usageStr,
		PromptState:     ClonePromptState(doc.PromptState),
		CreatedAt:       doc.CreatedAt,
		UpdatedAt:       doc.UpdatedAt,
		LastOpenedAt:    doc.LastOpenedAt,
		DeletedAt:       doc.DeletedAt,
	}
}

// readSessionMetaFile reads and validates session/<sid>/session.json.
// readSessionMetaFile 读取并解析单会话基本信息文件 session.json。
func readSessionMetaFile(metaPath string, sid core.SessionID) (sessionMetaDoc, error) {
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return sessionMetaDoc{}, fmt.Errorf("read session.json: %w", err)
	}
	var doc sessionMetaDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return sessionMetaDoc{}, fmt.Errorf("decode session.json: %w", err)
	}
	if doc.SessionID == "" {
		doc.SessionID = sid
	}
	return doc, nil
}

// writeSessionMetaAtomic atomically writes session.json via CreateTemp -> Sync -> Close -> Rename.
// writeSessionMetaAtomic 按 CreateTemp -> Sync -> Close -> Rename 顺序原子写入 session.json，防止中途掉电或崩溃损坏文件。
func writeSessionMetaAtomic(metaPath string, doc sessionMetaDoc) error {
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode session.json: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(metaPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create session dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "session.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp session.json: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp session.json: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp session.json: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp session.json: %w", err)
	}
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if renameErr = os.Rename(tmpPath, metaPath); renameErr == nil {
			cleanup = false
			return nil
		}
		if attempt < 2 {
			time.Sleep(time.Duration(attempt+1) * 15 * time.Millisecond)
		}
	}
	return fmt.Errorf("rename session.json: %w", renameErr)
}

// nextRecordSeq returns max(seq)+1 so record sequences stay monotonic without SQLite AUTOINCREMENT.
// nextRecordSeq 计算 max(seq)+1 以在禁用 AUTOINCREMENT 的前提下保持会话内序号严格单调递增。
func (s *selfIndex) nextRecordSeq() (uint64, error) {
	var cur sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(seq) FROM records`).Scan(&cur); err != nil {
		return 0, fmt.Errorf("query max record seq: %w", err)
	}
	if !cur.Valid || cur.Int64 < 0 {
		return 1, nil
	}
	return uint64(cur.Int64) + 1, nil
}

// insertRecord inserts one shard pointer row and its FTS5 trigram entry inside a single transaction.
// insertRecord 在单事务内写入 records 指针行及其对应的 records_fts 全文倒排项。
func (s *selfIndex) insertRecord(rec Record, ptr ShardPointer, searchable string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin insert record tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := insertRecordTx(tx, rec, ptr, searchable); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit insert record tx: %w", err)
	}
	return nil
}

// insertRecordTx writes one record pointer and optional FTS5 text inside an open transaction.
// insertRecordTx 在既有事务内插入单条记录指针及可选 FTS5 可检索文本。
func insertRecordTx(tx *sql.Tx, rec Record, ptr ShardPointer, searchable string) error {
	pruned := rec.Kind == RecordToolOutput && rec.ToolOutput != nil && rec.ToolOutput.Pruned
	hash := computeContentHash(searchable)

	const recSQL = `
		INSERT INTO records (
			seq, sid, turn_seq, kind, role, shard_no, byte_offset, byte_len, content_hash, pruned, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (seq) DO UPDATE SET
			shard_no     = excluded.shard_no,
			byte_offset  = excluded.byte_offset,
			byte_len     = excluded.byte_len,
			content_hash = excluded.content_hash,
			pruned       = excluded.pruned
	`
	if _, err := tx.Exec(
		recSQL,
		int64(rec.Seq), string(rec.SessionID), int64(rec.TurnSeq), string(rec.Kind), string(rec.Role),
		int64(ptr.ShardNo), ptr.ByteOffset, int64(ptr.ByteLen), hash, pruned, rec.CreatedAt,
	); err != nil {
		return fmt.Errorf("insert record %d: %w", rec.Seq, err)
	}

	if rec.Frame != nil {
		f := rec.Frame
		if _, err := tx.Exec("INSERT INTO frames(sid,turn_id,step,block,kind,seq,epoch) VALUES(?,?,?,?,?,?,?)", rec.SessionID, f.TurnID, f.Step, f.Block, f.Kind, rec.Seq, f.Epoch); err != nil {
			return err
		}
	}
	if err := indexCallsTx(tx, rec); err != nil {
		return err
	}
	if len(searchable) >= maxIndexTextBytes-4 || len(searchable) > 0 && rec.Frame != nil && len(rec.Frame.References) > 1 && len(searchableTextLimit(rec, maxIndexTextBytes+1)) > len(searchable) {
		if _, err := tx.Exec("INSERT OR REPLACE INTO search_overflow(seq) VALUES(?)", rec.Seq); err != nil {
			return err
		}
	}
	if strings.TrimSpace(searchable) != "" {
		if _, err := tx.Exec(`DELETE FROM records_fts WHERE rowid = ?`, int64(rec.Seq)); err != nil {
			return fmt.Errorf("delete fts row %d: %w", rec.Seq, err)
		}
		if _, err := tx.Exec(`INSERT INTO records_fts (rowid, content) VALUES (?, ?)`, int64(rec.Seq), searchable); err != nil {
			return fmt.Errorf("insert fts row %d: %w", rec.Seq, err)
		}
	}
	return nil
}

// updateShardPointers atomically refreshes byte offsets and pruned flags for one rewritten shard.
// updateShardPointers 在单事务内批量更新裁剪重写后分片内各记录的字节偏移与裁剪标记。
func (s *selfIndex) updateShardPointers(shardNo uint32, updates []shardPointerUpdate) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin update shard pointers: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`UPDATE records SET byte_offset = ?, byte_len = ?, pruned = ? WHERE seq = ? AND shard_no = ?`)
	if err != nil {
		return fmt.Errorf("prepare pointer update: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, u := range updates {
		if _, err := stmt.Exec(u.byteOffset, int64(u.byteLen), u.pruned, int64(u.seq), int64(shardNo)); err != nil {
			return fmt.Errorf("update pointer seq %d: %w", u.seq, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit pointer updates: %w", err)
	}
	return nil
}

// latestCompactionPointer returns the shard pointer for the most recent compaction record in session_self.db.
// latestCompactionPointer 返回 session_self.db 中最新一条上下文压缩记录的分片偏移指针，供启动崩溃恢复校验使用。
func (s *selfIndex) latestCompactionPointer() (ShardPointer, bool, error) {
	var shardNo, byteOffset, byteLen int64
	err := s.db.QueryRow(
		`SELECT shard_no, byte_offset, byte_len FROM records WHERE sid=? AND kind = ? ORDER BY seq DESC LIMIT 1`,
		s.sid, string(RecordCompaction),
	).Scan(&shardNo, &byteOffset, &byteLen)
	if err == sql.ErrNoRows {
		return ShardPointer{}, false, nil
	}
	if err != nil {
		return ShardPointer{}, false, fmt.Errorf("lookup latest compaction pointer: %w", err)
	}
	return ShardPointer{
		ShardNo:    uint32(max(shardNo, 0)),
		ByteOffset: byteOffset,
		ByteLen:    uint32(max(byteLen, 0)),
	}, true, nil
}

// lookupRecordPointer resolves an immutable record seq to its current physical ShardPointer in O(1) via PRIMARY KEY.
// lookupRecordPointer 通过主键 seq 以 O(1) 复杂度查询分片记录当前的最新物理偏移指针。
func (s *selfIndex) lookupRecordPointer(seq uint64) (ShardPointer, error) {
	var shardNo, byteOffset, byteLen int64
	err := s.db.QueryRow(
		`SELECT shard_no, byte_offset, byte_len FROM records WHERE seq = ? AND sid=?`,
		int64(seq), s.sid,
	).Scan(&shardNo, &byteOffset, &byteLen)
	if err != nil {
		if err == sql.ErrNoRows {
			return ShardPointer{}, fmt.Errorf("%w: record seq %d not found", ErrShardCorrupt, seq)
		}
		return ShardPointer{}, fmt.Errorf("lookup record pointer %d: %w", seq, err)
	}
	return ShardPointer{
		ShardNo:    uint32(max(shardNo, 0)),
		ByteOffset: byteOffset,
		ByteLen:    uint32(max(byteLen, 0)),
	}, nil
}

// shardEndOffsets returns the maximum indexed end byte offset (byte_offset + byte_len) for each shard in session_self.db.
// shardEndOffsets 返回 session_self.db 中各分片记录的最大结束偏移，供打开胶囊时校验与磁盘分片大小是否一致。
func (s *selfIndex) shardEndOffsets() (map[uint32]int64, error) {
	rows, err := s.db.Query(`SELECT shard_no, MAX(byte_offset + byte_len) FROM records GROUP BY shard_no`)
	if err != nil {
		return nil, fmt.Errorf("query shard end offsets: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[uint32]int64)
	for rows.Next() {
		var shardNo, maxEnd int64
		if err := rows.Scan(&shardNo, &maxEnd); err != nil {
			return nil, fmt.Errorf("scan shard end offset: %w", err)
		}
		out[uint32(max(shardNo, 0))] = maxEnd
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate shard end offsets: %w", err)
	}
	return out, nil
}

// lookupTurnPointers returns up to limit turn shard pointers strictly older than beforeTurnSeq (or newest if 0).
// lookupTurnPointers 查询早于 beforeTurnSeq（为 0 时取最新）的最多 limit 条回合分片指针（按时间倒序）。
func (s *selfIndex) lookupTurnPointers(beforeTurnSeq uint32, limit int) ([]searchHit, error) {
	if limit <= 0 {
		limit = DefaultWindowTurns
	}
	var (
		rows *sql.Rows
		err  error
	)
	if beforeTurnSeq > 0 {
		rows, err = s.db.Query(`
			SELECT seq, turn_seq, kind, role, shard_no, byte_offset, byte_len
			FROM records
			WHERE sid=? AND kind = ? AND turn_seq < ?
			ORDER BY turn_seq DESC, seq DESC
			LIMIT ?
		`, s.sid, string(RecordTurn), int64(beforeTurnSeq), limit)
	} else {
		rows, err = s.db.Query(`
			SELECT seq, turn_seq, kind, role, shard_no, byte_offset, byte_len
			FROM records
			WHERE sid=? AND kind = ?
			ORDER BY turn_seq DESC, seq DESC
			LIMIT ?
		`, s.sid, string(RecordTurn), limit)
	}
	if err != nil {
		return nil, fmt.Errorf("lookup turn pointers: %w", err)
	}
	defer func() { _ = rows.Close() }()

	return scanSearchHits(rows)
}

// searchFTS returns SID-scoped candidates. Exact matching uses the authorized source.
// searchFTS 按会话筛选候选位置，精确匹配回读已授权原文。
func (s *selfIndex) searchFTS(query string, limit int, offsets ...int) ([]searchHit, error) {
	offset := 0
	if len(offsets) > 0 {
		offset = offsets[0]
	}
	runes := []rune(strings.TrimSpace(query))
	q := "SELECT r.seq,r.turn_seq,r.kind,r.role,r.shard_no,r.byte_offset,r.byte_len FROM records r "
	args := []any{s.sid}
	if len(runes) >= 3 {
		terms := make([]string, 0, 16)
		for i := 0; i+3 <= len(runes) && len(terms) < 16; i++ {
			terms = append(terms, `"`+strings.ReplaceAll(string(runes[i:i+3]), `"`, `""`)+`"`)
		}
		q += "WHERE r.sid=? AND (r.seq IN (SELECT rowid FROM records_fts WHERE records_fts MATCH ?) OR r.seq IN (SELECT seq FROM search_overflow)) "
		args = append(args, strings.Join(terms, " AND "))
	} else {
		q += "WHERE r.sid=? AND r.kind IN ('turn','tool_output','compaction','switch') "
	}
	rows, err := s.db.Query(q+"ORDER BY r.turn_seq DESC,r.seq DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSearchHits(rows)
}

// RebuildIndex drops and rebuilds all record pointers and FTS5 trigram entries from context.*.jsonl shards.
// RebuildIndex 扫描全部 context.*.jsonl 分片文件，全量重建 session_self.db 指针表与 FTS5 索引并同步会话头。
func (c *Capsule) RebuildIndex(ctx context.Context) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	shards, err := c.listShardNumbersLocked()
	if err != nil {
		return 0, err
	}

	tx, err := c.idx.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin rebuild index tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec("DROP TABLE IF EXISTS tool_calls; DROP TABLE IF EXISTS records_fts; DROP TABLE IF EXISTS frames;" + selfIndexSchema); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM search_overflow; DELETE FROM tool_calls; DELETE FROM records`); err != nil {
		return 0, fmt.Errorf("clear records: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM records_fts`); err != nil {
		return 0, fmt.Errorf("clear records_fts: %w", err)
	}

	var (
		total       int
		turnCount   uint32
		lastTurnSeq uint32
		compactUpTo uint32
		activeShard uint32
		lastModelID string
		lastEffort  provider.Effort
		lastUpdated int64
		fallbackSeq uint64
		latestTurns []WindowTurn
	)

	for _, shardNo := range shards {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		entries, err := c.scanShardFileLocked(shardNo)
		if err != nil {
			return 0, err
		}
		activeShard = shardNo
		for _, entry := range entries {
			rec := entry.rec
			fallbackSeq++
			if rec.Seq == 0 {
				rec.Seq = fallbackSeq
			} else if rec.Seq > fallbackSeq {
				fallbackSeq = rec.Seq
			}
			if rec.SessionID == "" {
				rec.SessionID = c.rootID
			}
			if err := c.expand(&rec, tx); err != nil {
				return 0, err
			}
			if err := insertRecordTx(tx, rec, entry.ptr, searchableTextForRecord(rec)); err != nil {
				return 0, err
			}
			total++
			if rec.SessionID != c.cfg.SessionID || rec.Frame != nil && rec.Frame.Kind != TurnEnd {
				continue
			}
			if rec.CreatedAt > lastUpdated {
				lastUpdated = rec.CreatedAt
			}
			if rec.TurnSeq > lastTurnSeq {
				lastTurnSeq = rec.TurnSeq
			}
			switch rec.Kind {
			case RecordTurn:
				if rec.Turn != nil {
					turnCount++
					if rec.Turn.ModelID != "" {
						lastModelID = rec.Turn.ModelID
						lastEffort = rec.Turn.Effort
					}
					latestTurns = append(latestTurns, turnToWindowTurn(*rec.Turn))
					if len(latestTurns) > c.cfg.WindowTurns {
						latestTurns = latestTurns[len(latestTurns)-c.cfg.WindowTurns:]
					}
				}
			case RecordCompaction:
				if rec.Compaction != nil && rec.Compaction.UpToTurnSeq > compactUpTo {
					compactUpTo = rec.Compaction.UpToTurnSeq
				}
			case RecordSwitch:
				if rec.Switch != nil && rec.Switch.ToModel != "" {
					lastModelID = rec.Switch.ToModel
					lastEffort = rec.Switch.ToEffort
				}
			}
		}
	}

	if _, err := tx.Exec(`INSERT OR REPLACE INTO index_versions VALUES('calls',1),('storage',2)`); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit rebuild index tx: %w", err)
	}

	hdr, err := c.idx.loadHeader()
	if err != nil {
		return 0, err
	}
	hdr.ActiveShard = activeShard
	hdr.TurnCount = turnCount
	hdr.LastTurnSeq = lastTurnSeq
	hdr.CompactionUpTo = compactUpTo
	if lastModelID != "" && strings.TrimSpace(hdr.ModelID) == "" {
		// History only fills missing legacy selections. An existing model owns its effort, including default.
		// 仅用历史补全缺失的旧会话选型，已有模型的档位（含默认值）以会话头为准。
		hdr.ModelID = lastModelID
		if hdr.Effort == "" {
			hdr.Effort = lastEffort
		}
	}
	if lastUpdated > 0 {
		hdr.UpdatedAt = lastUpdated
	}
	hdr.Revision++
	if err := c.idx.saveHeader(hdr); err != nil {
		return 0, err
	}
	if len(latestTurns) > 0 {
		_ = c.writeWindowTurnsLocked(latestTurns)
	}
	return total, nil
}

// ReadHeaderFromDir reads SessionHeader from session/<sid>/session.json (falling back to legacy session_self.db if unmigrated).
// ReadHeaderFromDir 优先直接读取轻量 session.json（零 SQLite 开销）供 session/index.db 重建，旧会话未迁移时自动兼容回读 session_self.db。
func ReadHeaderFromDir(sessionDir string, sid core.SessionID) (SessionHeader, error) {
	metaPath := filepath.Join(sessionDir, "session.json")
	if doc, err := readSessionMetaFile(metaPath, sid); err == nil {
		return metaDocToHeader(doc), nil
	}
	dbPath := filepath.Join(sessionDir, "session_self.db")
	if info, err := os.Stat(dbPath); err != nil || info.IsDir() || info.Size() == 0 {
		return SessionHeader{}, fmt.Errorf("session metadata not found in %s", sessionDir)
	}
	db, err := sql.Open("sqlite", sqliteReadOnlyDSN(dbPath))
	if err != nil {
		return SessionHeader{}, err
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	if legacy, ok := loadLegacySessionHeader(db, sid); ok {
		return legacy, nil
	}
	return SessionHeader{}, fmt.Errorf("session metadata not found in %s", sessionDir)
}

//endregion -----------------------------------------------------------------
// region Internal Index Helpers --------------------------------------------

// scanSearchHits decodes rows into a slice of searchHit pointers.
// scanSearchHits 将 SQL 查询结果集解码为分片指针命中切片。
func scanSearchHits(rows *sql.Rows) ([]searchHit, error) {
	var hits []searchHit
	for rows.Next() {
		var (
			seq, turnSeq, shardNo, byteLen int64
			byteOffset                     int64
			kind, role                     string
		)
		if err := rows.Scan(&seq, &turnSeq, &kind, &role, &shardNo, &byteOffset, &byteLen); err != nil {
			return nil, fmt.Errorf("scan record row: %w", err)
		}
		hits = append(hits, searchHit{
			seq:     uint64(max(seq, 0)),
			turnSeq: uint32(max(turnSeq, 0)),
			kind:    RecordKind(kind),
			role:    provider.Role(role),
			ptr: ShardPointer{
				ShardNo:    uint32(max(shardNo, 0)),
				ByteOffset: byteOffset,
				ByteLen:    uint32(max(byteLen, 0)),
			},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate record rows: %w", err)
	}
	return hits, nil
}

// searchableTextForRecord extracts capped plain searchable text from a Record for FTS5 indexing and content_hash.
// searchableTextForRecord 从记录中提取限长的纯检索文本，用于 FTS5 索引与云端 PGV 向量去重哈希计算。
func searchableTextForRecord(rec Record) string { return searchableTextLimit(rec, maxIndexTextBytes) }

// searchableTextLimit expands long candidates only after applying the SID filter.
// searchableTextLimit 仅在会话过滤后扩展长记录候选，索引仍保留有界摘要。
func searchableTextLimit(rec Record, limit int) string {
	var b strings.Builder
	switch rec.Kind {
	case RecordTurn:
		if rec.Turn == nil {
			return ""
		}
		for _, m := range rec.Turn.Messages {
			for _, p := range m.Parts {
				switch p.Kind {
				case provider.PartText:
					appendLimited(&b, p.Text, limit)
				case provider.PartReasoning:
					if p.Reasoning != nil {
						appendLimited(&b, p.Reasoning.Text, limit)
					}
				case provider.PartToolCall:
					if p.ToolCall != nil {
						appendLimited(&b, p.ToolCall.Name+" "+p.ToolCall.Arguments, limit)
					}
				case provider.PartToolResult:
					if p.ToolResult != nil {
						appendLimited(&b, p.ToolResult.Name+" "+p.ToolResult.Output, limit)
					}
				}
			}
		}
	case RecordToolOutput:
		if rec.ToolOutput == nil {
			return ""
		}
		appendLimited(&b, rec.ToolOutput.ToolName+" "+rec.ToolOutput.Summary, limit)
		appendLimited(&b, rec.ToolOutput.Body, limit)
	case RecordCompaction:
		if rec.Compaction == nil {
			return ""
		}
		appendLimited(&b, rec.Compaction.Summary, limit)
	case RecordSwitch:
		if rec.Switch == nil {
			return ""
		}
		appendLimited(&b, rec.Switch.FromModel+" -> "+rec.Switch.ToModel, limit)
	}
	return strings.TrimSpace(b.String())
}

// appendLimited appends chunk to b separated by a newline without exceeding maxBytes.
// appendLimited 将文本片段按换行追加到缓冲中，严格控制在 maxBytes 字节上限以内。
func appendLimited(b *strings.Builder, chunk string, maxBytes int) {
	trimmed := strings.TrimSpace(chunk)
	if trimmed == "" || b.Len() >= maxBytes {
		return
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	rem := maxBytes - b.Len()
	if rem <= 0 {
		return
	}
	b.WriteString(safeTrimUTF8Prefix(trimmed, rem))
}

// computeContentHash computes a deterministic SHA-256 hex digest for Phase 8 PGV embedding deduplication.
// computeContentHash 计算检索文本的 SHA-256 十六进制摘要，供 Phase 8 云端 PGV 跳过重复向量化。
func computeContentHash(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// escapeLike escapes SQL LIKE wildcards (%, _, \) for short-query fallback searches.
// escapeLike 转义短词回退检索中的 SQL LIKE 通配符。
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

//endregion -----------------------------------------------------------------
