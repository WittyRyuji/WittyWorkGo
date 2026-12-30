/*
    WITTYCODE APPLICATION

	Global sidebar session catalog index (session/index.db, PostgreSQL + PGV 1:1 compatible)

    File    : core/session/index.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:30
	Note	: Provides <1ms sidebar loading, Tier 0 revision/tombstone tracking, and full rebuild from session/<sid>/session_self.db.
*/

package session

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region Schema & Structs --------------------------------------------------

// catalogSchema mirrors cloud PostgreSQL/PGV `sessions` 1:1 (ANSI types, revision, soft-delete tombstone).
// catalogSchema 与云端 PostgreSQL/PGV `sessions` 表保持 1:1 兼容（标准类型、版本号与软删除墓碑）。
const catalogSchema = `
CREATE TABLE IF NOT EXISTS sessions (
	sid             TEXT PRIMARY KEY,
	title           TEXT NOT NULL DEFAULT '',
	wid             TEXT NOT NULL DEFAULT '',
	pid             TEXT NOT NULL DEFAULT '',
	meta_id         TEXT NOT NULL DEFAULT '',
	model_id        TEXT NOT NULL DEFAULT '',
	effort          TEXT NOT NULL DEFAULT '',
	permission_mode TEXT NOT NULL DEFAULT '',
	turn_count      BIGINT NOT NULL DEFAULT 0,
	pinned          BOOLEAN NOT NULL DEFAULT FALSE,
	archived        BOOLEAN NOT NULL DEFAULT FALSE,
	revision        BIGINT NOT NULL DEFAULT 1,
	created_at      BIGINT NOT NULL,
	updated_at      BIGINT NOT NULL,
	last_opened_at  BIGINT NOT NULL DEFAULT 0,
	deleted_at      BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_sessions_list ON sessions (deleted_at, archived, pinned DESC, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_proj ON sessions (pid, deleted_at, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_meta ON sessions (meta_id, deleted_at, updated_at DESC);
`

// CatalogEntry represents one lightweight sidebar catalog row stored in session/index.db.
// CatalogEntry 表示全局侧栏目录 session/index.db 中的单条轻量会话摘要记录。
type CatalogEntry struct {
	child          bool
	SessionID      core.SessionID   `json:"sid"`
	Title          string           `json:"title"`
	WorkspaceID    core.WorkspaceID `json:"wid,omitempty"`
	ProjectID      core.ProjectID   `json:"pid,omitempty"`
	MetaID         string           `json:"metaId,omitempty"`
	ModelID        string           `json:"modelId,omitempty"`
	Effort         provider.Effort  `json:"effort,omitempty"`
	PermissionMode string           `json:"permissionMode,omitempty"`
	TurnCount      uint32           `json:"turnCount"`
	Pinned         bool             `json:"pinned"`
	Archived       bool             `json:"archived"`
	Revision       int64            `json:"revision"`
	CreatedAt      int64            `json:"createdAt"`
	UpdatedAt      int64            `json:"updatedAt"`
	LastOpenedAt   int64            `json:"lastOpenedAt,omitempty"`
	DeletedAt      int64            `json:"deletedAt,omitempty"`
}

// ListFilter filters sidebar catalog queries by workspace, project, archive visibility, and limit.
// ListFilter 按工作区、项目、归档状态及返回上限过滤侧栏会话目录查询。
type ListFilter struct {
	WorkspaceID     core.WorkspaceID
	ProjectID       core.ProjectID
	IncludeArchived bool
	Limit           int
}

// catalogDB wraps the SQLite handle for <DataRoot>/session/index.db.
// catalogDB 封装全局侧栏索引库 <DataRoot>/session/index.db 的数据库句柄。
type catalogDB struct {
	db *sql.DB
}

//endregion -----------------------------------------------------------------
// region Catalog DB Operations ---------------------------------------------

// catalogSQLiteDSN builds a modernc.org/sqlite file: URI applying WAL, synchronous, and 5s busy_timeout pragmas on every connection.
// catalogSQLiteDSN 构造带连接级 PRAGMA 参数的 SQLite file: DSN，防止高并发下池内新连接丢失 busy_timeout 与 WAL 配置。
func catalogSQLiteDSN(dbPath string) string {
	slashed := filepath.ToSlash(filepath.Clean(dbPath))
	encoded := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(slashed)
	u := url.URL{
		Scheme:   "file",
		Opaque:   encoded,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)",
	}
	return u.String()
}

// openCatalogDB opens session/index.db in WAL mode and ensures the PGV-compatible schema exists.
// openCatalogDB 以 WAL 模式打开 session/index.db 并初始化兼容 PGV 的表与索引。
func openCatalogDB(dbPath string) (*catalogDB, error) {
	db, err := sql.Open("sqlite", catalogSQLiteDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open session index.db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if _, err := db.Exec(catalogSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init session index.db schema: %w", err)
	}
	// Idempotent in-place column upgrade for pre-existing session/index.db files.
	for _, alter := range []string{
		`ALTER TABLE sessions ADD COLUMN permission_mode TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sessions ADD COLUMN last_opened_at BIGINT NOT NULL DEFAULT 0`,
	} {
		_, _ = db.Exec(alter)
	}
	return &catalogDB{db: db}, nil
}

// close releases the underlying SQLite connection.
// close 关闭 session/index.db 连接。
func (c *catalogDB) close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return c.db.Close()
}

// upsert inserts or updates one CatalogEntry using portable ANSI ON CONFLICT syntax.
// upsert 采用跨库兼容的标准 ANSI ON CONFLICT 语法写入或更新单条目录项。
func (c *catalogDB) upsert(e CatalogEntry) error {
	if e.child {
		return nil
	}
	const q = `
		INSERT INTO sessions (
			sid, title, wid, pid, meta_id, model_id, effort, permission_mode,
			turn_count, pinned, archived, revision, created_at, updated_at, last_opened_at, deleted_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sid) DO UPDATE SET
			title           = excluded.title,
			wid             = excluded.wid,
			pid             = excluded.pid,
			meta_id         = excluded.meta_id,
			model_id        = excluded.model_id,
			effort          = excluded.effort,
			permission_mode = excluded.permission_mode,
			turn_count      = excluded.turn_count,
			pinned          = excluded.pinned,
			archived        = excluded.archived,
			revision        = excluded.revision,
			updated_at      = excluded.updated_at,
			last_opened_at  = excluded.last_opened_at,
			deleted_at      = excluded.deleted_at
	`
	_, err := c.db.Exec(
		q,
		string(e.SessionID), e.Title, string(e.WorkspaceID), string(e.ProjectID),
		e.MetaID, e.ModelID, string(e.Effort), e.PermissionMode,
		int64(e.TurnCount), e.Pinned, e.Archived, e.Revision, e.CreatedAt, e.UpdatedAt, e.LastOpenedAt, e.DeletedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert session catalog %s: %w", e.SessionID, err)
	}
	return nil
}

// list returns non-deleted sessions matching filter ordered by pinned DESC, updated_at DESC.
// list 按置顶优先与最近更新时间倒序返回未软删除的侧栏会话列表。
func (c *catalogDB) list(filter ListFilter) ([]CatalogEntry, error) {
	var (
		clauses []string
		args    []any
	)
	clauses = append(clauses, "deleted_at = 0")
	if !filter.IncludeArchived {
		clauses = append(clauses, "archived = FALSE")
	}
	if filter.WorkspaceID != "" {
		clauses = append(clauses, "wid = ?")
		args = append(args, string(filter.WorkspaceID))
	}
	if filter.ProjectID != "" {
		clauses = append(clauses, "pid = ?")
		args = append(args, string(filter.ProjectID))
	}

	query := `
		SELECT sid, title, wid, pid, meta_id, model_id, effort, permission_mode,
		       turn_count, pinned, archived, revision, created_at, updated_at, last_opened_at, deleted_at
		FROM sessions
		WHERE ` + strings.Join(clauses, " AND ") + `
		ORDER BY pinned DESC, updated_at DESC, sid ASC`

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}

	rows, err := c.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list session catalog: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []CatalogEntry
	for rows.Next() {
		var (
			e                     CatalogEntry
			sid, wid, pid, effort string
			turnCount             int64
		)
		if err := rows.Scan(
			&sid, &e.Title, &wid, &pid, &e.MetaID, &e.ModelID, &effort, &e.PermissionMode,
			&turnCount, &e.Pinned, &e.Archived, &e.Revision, &e.CreatedAt, &e.UpdatedAt, &e.LastOpenedAt, &e.DeletedAt,
		); err != nil {
			return nil, fmt.Errorf("scan session catalog row: %w", err)
		}
		e.SessionID = core.SessionID(sid)
		e.WorkspaceID = core.WorkspaceID(wid)
		e.ProjectID = core.ProjectID(pid)
		e.Effort = provider.Effort(effort)
		e.TurnCount = uint32(max(turnCount, 0))
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session catalog: %w", err)
	}
	return out, nil
}

// rebuildFromSessions scans <DataRoot>/session/*/session.json (with legacy session_self.db fallback) and repopulates sessions atomically.
// rebuildFromSessions 扫描所有 session/*/session.json（兼容旧版 session_self.db）并在单事务内重建 session/index.db。
func (c *catalogDB) rebuildFromSessions(ctx context.Context, local *core.DataLocal) (int, error) {
	entries, err := os.ReadDir(local.SessionRootDir())
	if err != nil {
		return 0, fmt.Errorf("read session root dir: %w", err)
	}

	var recovered []CatalogEntry
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if !entry.IsDir() {
			continue
		}
		sid, parseErr := core.SessionIDParse(entry.Name())
		if parseErr != nil {
			continue
		}
		sessDir, pathErr := local.SessionDir(sid)
		if pathErr != nil {
			continue
		}
		hdr, hErr := capsule.ReadHeaderFromDir(sessDir, sid)
		if hErr != nil {
			continue
		}
		recovered = append(recovered, catalogEntryFromHeader(hdr))
	}

	tx, err := c.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin catalog rebuild tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM sessions`); err != nil {
		return 0, fmt.Errorf("clear sessions table: %w", err)
	}
	const q = `
		INSERT INTO sessions (
			sid, title, wid, pid, meta_id, model_id, effort, permission_mode,
			turn_count, pinned, archived, revision, created_at, updated_at, last_opened_at, deleted_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	stmt, err := tx.Prepare(q)
	if err != nil {
		return 0, fmt.Errorf("prepare catalog rebuild insert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, e := range recovered {
		if _, err := stmt.Exec(
			string(e.SessionID), e.Title, string(e.WorkspaceID), string(e.ProjectID),
			e.MetaID, e.ModelID, string(e.Effort), e.PermissionMode,
			int64(e.TurnCount), e.Pinned, e.Archived, e.Revision, e.CreatedAt, e.UpdatedAt, e.LastOpenedAt, e.DeletedAt,
		); err != nil {
			return 0, fmt.Errorf("insert rebuilt session %s: %w", e.SessionID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit catalog rebuild tx: %w", err)
	}
	return len(recovered), nil
}

// catalogEntryFromHeader projects a capsule.SessionHeader directly into a CatalogEntry.
// catalogEntryFromHeader 将单会话头直接投影为侧栏目录条目。
func catalogEntryFromHeader(h capsule.SessionHeader) CatalogEntry {
	return CatalogEntry{child: h.RootSID != "" && h.RootSID != h.SessionID,
		SessionID:      h.SessionID,
		Title:          h.Title,
		WorkspaceID:    h.WorkspaceID,
		ProjectID:      h.ProjectID,
		MetaID:         h.MetaID,
		ModelID:        h.ModelID,
		Effort:         h.Effort,
		PermissionMode: h.PermissionMode,
		TurnCount:      h.TurnCount,
		Pinned:         h.Pinned,
		Archived:       h.Archived,
		Revision:       h.Revision,
		CreatedAt:      h.CreatedAt,
		UpdatedAt:      h.UpdatedAt,
		LastOpenedAt:   h.LastOpenedAt,
		DeletedAt:      h.DeletedAt,
	}
}

// fileExists reports whether path exists and is a regular file.
// fileExists 判断指定路径是否为已存在的常规文件。
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

//endregion -----------------------------------------------------------------
