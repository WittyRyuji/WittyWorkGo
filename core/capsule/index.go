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
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"wittycode/core"
	"wittycode/core/provider"
)

// region Constants & Schema ------------------------------------------------

// maxIndexTextBytes caps searchable FTS5 text per record so session_self.db stays compact.
// maxIndexTextBytes 限制单条写入 FTS5 的可检索文本长度，确保 session_self.db 长期保持轻量。
const maxIndexTextBytes = 16 * 1024

// selfIndexSchema uses 100% PostgreSQL/PGV-aligned column names and portable ANSI types.
// selfIndexSchema 采用与云端 PostgreSQL + pgvector 1:1 兼容的列名与标准数据类型。
const selfIndexSchema = `
CREATE TABLE IF NOT EXISTS session_header (
	sid               TEXT PRIMARY KEY,
	title             TEXT NOT NULL DEFAULT '',
	wid               TEXT NOT NULL DEFAULT '',
	pid               TEXT NOT NULL DEFAULT '',
	meta_id           TEXT NOT NULL DEFAULT '',
	model_id          TEXT NOT NULL DEFAULT '',
	effort            TEXT NOT NULL DEFAULT '',
	turn_count        BIGINT NOT NULL DEFAULT 0,
	pinned            BOOLEAN NOT NULL DEFAULT FALSE,
	archived          BOOLEAN NOT NULL DEFAULT FALSE,
	revision          BIGINT NOT NULL DEFAULT 1,
	active_shard      BIGINT NOT NULL DEFAULT 0,
	last_turn_seq     BIGINT NOT NULL DEFAULT 0,
	compaction_upto   BIGINT NOT NULL DEFAULT 0,
	usage_ledger_json TEXT NOT NULL DEFAULT '{}',
	created_at        BIGINT NOT NULL,
	updated_at        BIGINT NOT NULL,
	deleted_at        BIGINT NOT NULL DEFAULT 0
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

CREATE INDEX IF NOT EXISTS idx_records_turn  ON records (turn_seq DESC, seq DESC);
CREATE INDEX IF NOT EXISTS idx_records_shard ON records (shard_no, byte_offset);

CREATE VIRTUAL TABLE IF NOT EXISTS records_fts USING fts5(
	content,
	tokenize = 'trigram'
);
`

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// selfIndex manages one session's session_self.db SQLite handle.
// selfIndex 封装单会话 session_self.db 的 SQLite 连接与索引读写方法。
type selfIndex struct {
	db  *sql.DB
	sid core.SessionID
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

// openSelfIndex opens session_self.db in WAL mode, initializes the schema, and ensures a header row exists.
// openSelfIndex 以 WAL 模式打开 session_self.db、初始化兼容 PGV 的表结构并确保会话头行存在。
func openSelfIndex(dbPath string, sid core.SessionID) (*selfIndex, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open session_self.db: %w", err)
	}
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA temp_store=MEMORY;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}
	if _, err := db.Exec(selfIndexSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init session_self.db schema: %w", err)
	}

	idx := &selfIndex{db: db, sid: sid}
	now := time.Now().Unix()
	const ensureHeaderSQL = `
		INSERT INTO session_header (sid, created_at, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT (sid) DO NOTHING
	`
	if _, err := db.Exec(ensureHeaderSQL, string(sid), now, now); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ensure session_header: %w", err)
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

// loadHeader reads the single typed session_header row for this session.
// loadHeader 读取当前会话的强类型 session_header 记录。
func (s *selfIndex) loadHeader() (SessionHeader, error) {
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
		sid, wid, pid, effort       string
		turnCount, activeShard      int64
		lastTurnSeq, compactionUpTo int64
		pinned, archived            bool
	)
	err := s.db.QueryRow(q, string(s.sid)).Scan(
		&sid, &hdr.Title, &wid, &pid, &hdr.MetaID, &hdr.ModelID, &effort,
		&turnCount, &pinned, &archived, &hdr.Revision, &activeShard,
		&lastTurnSeq, &compactionUpTo, &hdr.UsageLedgerJSON,
		&hdr.CreatedAt, &hdr.UpdatedAt, &hdr.DeletedAt,
	)
	if err != nil {
		return SessionHeader{}, fmt.Errorf("load session_header: %w", err)
	}
	hdr.SessionID = core.SessionID(sid)
	hdr.WorkspaceID = core.WorkspaceID(wid)
	hdr.ProjectID = core.ProjectID(pid)
	hdr.Effort = provider.Effort(effort)
	hdr.TurnCount = uint32(max(turnCount, 0))
	hdr.Pinned = pinned
	hdr.Archived = archived
	hdr.ActiveShard = uint32(max(activeShard, 0))
	hdr.LastTurnSeq = uint32(max(lastTurnSeq, 0))
	hdr.CompactionUpTo = uint32(max(compactionUpTo, 0))
	return hdr, nil
}

// saveHeader upserts the session_header row using ANSI ON CONFLICT syntax.
// saveHeader 采用标准 ANSI ON CONFLICT 语法更新或插入 session_header 行。
func (s *selfIndex) saveHeader(hdr SessionHeader) error {
	if hdr.UsageLedgerJSON == "" {
		hdr.UsageLedgerJSON = "{}"
	}
	const q = `
		INSERT INTO session_header (
			sid, title, wid, pid, meta_id, model_id, effort,
			turn_count, pinned, archived, revision, active_shard,
			last_turn_seq, compaction_upto, usage_ledger_json,
			created_at, updated_at, deleted_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sid) DO UPDATE SET
			title             = excluded.title,
			wid               = excluded.wid,
			pid               = excluded.pid,
			meta_id           = excluded.meta_id,
			model_id          = excluded.model_id,
			effort            = excluded.effort,
			turn_count        = excluded.turn_count,
			pinned            = excluded.pinned,
			archived          = excluded.archived,
			revision          = excluded.revision,
			active_shard      = excluded.active_shard,
			last_turn_seq     = excluded.last_turn_seq,
			compaction_upto   = excluded.compaction_upto,
			usage_ledger_json = excluded.usage_ledger_json,
			updated_at        = excluded.updated_at,
			deleted_at        = excluded.deleted_at
	`
	_, err := s.db.Exec(
		q,
		string(hdr.SessionID), hdr.Title, string(hdr.WorkspaceID), string(hdr.ProjectID),
		hdr.MetaID, hdr.ModelID, string(hdr.Effort),
		int64(hdr.TurnCount), hdr.Pinned, hdr.Archived, hdr.Revision, int64(hdr.ActiveShard),
		int64(hdr.LastTurnSeq), int64(hdr.CompactionUpTo), hdr.UsageLedgerJSON,
		hdr.CreatedAt, hdr.UpdatedAt, hdr.DeletedAt,
	)
	if err != nil {
		return fmt.Errorf("save session_header: %w", err)
	}
	return nil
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
			WHERE kind = ? AND turn_seq < ?
			ORDER BY turn_seq DESC, seq DESC
			LIMIT ?
		`, string(RecordTurn), int64(beforeTurnSeq), limit)
	} else {
		rows, err = s.db.Query(`
			SELECT seq, turn_seq, kind, role, shard_no, byte_offset, byte_len
			FROM records
			WHERE kind = ?
			ORDER BY turn_seq DESC, seq DESC
			LIMIT ?
		`, string(RecordTurn), limit)
	}
	if err != nil {
		return nil, fmt.Errorf("lookup turn pointers: %w", err)
	}
	defer func() { _ = rows.Close() }()

	return scanSearchHits(rows)
}

// searchFTS queries records_fts newest-first using trigram MATCH for >=3-rune terms or LIKE fallback for 1-2 rune terms.
// searchFTS 按最新优先检索 records_fts：3 字符及以上走原生 FTS5 trigram，1-2 字符中文/短词自动回退 LIKE 检索。
func (s *selfIndex) searchFTS(query string, limit int) ([]searchHit, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}

	var (
		rows *sql.Rows
		err  error
	)
	if utf8.RuneCountInString(trimmed) >= 3 {
		// Quote the query literal so punctuation or SQL operators never trigger FTS5 syntax errors.
		escaped := `"` + strings.ReplaceAll(trimmed, `"`, `""`) + `"`
		rows, err = s.db.Query(`
			SELECT r.seq, r.turn_seq, r.kind, r.role, r.shard_no, r.byte_offset, r.byte_len
			FROM records_fts f
			JOIN records r ON r.seq = f.rowid
			WHERE records_fts MATCH ?
			ORDER BY r.turn_seq DESC, r.seq DESC
			LIMIT ?
		`, escaped, limit)
	} else {
		likePattern := "%" + escapeLike(trimmed) + "%"
		rows, err = s.db.Query(`
			SELECT r.seq, r.turn_seq, r.kind, r.role, r.shard_no, r.byte_offset, r.byte_len
			FROM records_fts f
			JOIN records r ON r.seq = f.rowid
			WHERE f.content LIKE ? ESCAPE '\'
			ORDER BY r.turn_seq DESC, r.seq DESC
			LIMIT ?
		`, likePattern, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("search fts: %w", err)
	}
	defer func() { _ = rows.Close() }()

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

	if _, err := tx.Exec(`DELETE FROM records`); err != nil {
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
				rec.SessionID = c.cfg.SessionID
			}
			if err := insertRecordTx(tx, rec, entry.ptr, searchableTextForRecord(rec)); err != nil {
				return 0, err
			}
			total++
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
					}
					if rec.Turn.Effort != "" {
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
	if lastModelID != "" {
		hdr.ModelID = lastModelID
	}
	if lastEffort != "" {
		hdr.Effort = lastEffort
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

// ReadHeaderFromDB reads a SessionHeader directly from an arbitrary session_self.db path (used by session/index.db rebuild).
// ReadHeaderFromDB 直接从任意 session_self.db 文件读取会话头，供 session/index.db 损坏重建时批量扫描使用。
func ReadHeaderFromDB(dbPath string, sid core.SessionID) (SessionHeader, error) {
	idx, err := openSelfIndex(dbPath, sid)
	if err != nil {
		return SessionHeader{}, err
	}
	defer func() { _ = idx.close() }()
	return idx.loadHeader()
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
func searchableTextForRecord(rec Record) string {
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
					appendLimited(&b, p.Text, maxIndexTextBytes)
				case provider.PartReasoning:
					if p.Reasoning != nil {
						appendLimited(&b, p.Reasoning.Text, maxIndexTextBytes)
					}
				case provider.PartToolCall:
					if p.ToolCall != nil {
						appendLimited(&b, p.ToolCall.Name+" "+p.ToolCall.Arguments, maxIndexTextBytes)
					}
				case provider.PartToolResult:
					if p.ToolResult != nil {
						appendLimited(&b, p.ToolResult.Name+" "+p.ToolResult.Output, maxIndexTextBytes)
					}
				}
			}
		}
	case RecordToolOutput:
		if rec.ToolOutput == nil {
			return ""
		}
		appendLimited(&b, rec.ToolOutput.ToolName+" "+rec.ToolOutput.Summary, maxIndexTextBytes)
		appendLimited(&b, rec.ToolOutput.Body, maxIndexTextBytes)
	case RecordCompaction:
		if rec.Compaction == nil {
			return ""
		}
		appendLimited(&b, rec.Compaction.Summary, maxIndexTextBytes)
	case RecordSwitch:
		if rec.Switch == nil {
			return ""
		}
		appendLimited(&b, rec.Switch.FromModel+" -> "+rec.Switch.ToModel, maxIndexTextBytes)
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
