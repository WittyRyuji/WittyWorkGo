/*
    WITTYCODE APPLICATION

	Sole DataLocal path resolver for the locked WittyCode UserData directory layout

    File    : core/data_local.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:10
	Note	: Enforces all singular directory names, uniform YYMMDD/YYYYMMDD buckets, and validated ID paths.
*/

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// region Constants & Structs -----------------------------------------------

// Locked top-level filenames and singular directory names under DataRoot.
// DataRoot 下锁定的 2 个顶层文件名与 7 个纯单数一级目录名。
const (
	FileSettingsName  = "settings.json"
	FileWorkspaceName = "workspace.json"

	DirAuthName      = "auth"
	DirCacheName     = "cache"
	DirSessionName   = "session"
	DirProjectName   = "project"
	DirMemoryName    = "memory"
	DirLogName       = "log"
	DirWorkspaceName = "workspace"
	DirAssetName     = "asset"
)

// DataLocal is the sole authoritative path resolver for WittyCode's local UserData tree.
// DataLocal 是 WittyCode 本地 UserData 目录树的唯一权威路径解析器。
type DataLocal struct {
	child, parent SessionID
	root          string
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// DataLocalDefaultDir returns the OS-standard WittyCode DataRoot directory without creating it.
// DataLocalDefaultDir 返回当前操作系统标准的 WittyCode 用户数据根目录（不自动建目录）。
func DataLocalDefaultDir() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	if strings.TrimSpace(cfgDir) == "" {
		return "", fmt.Errorf("%w: user config dir is empty", ErrInvalidPath)
	}
	return filepath.Join(cfgDir, "WittyCode"), nil
}

// NewDataLocal validates and normalizes root into an absolute DataLocal path resolver.
// NewDataLocal 校验并将根目录规范化为绝对路径，返回 DataLocal 实例。
func NewDataLocal(root string) (*DataLocal, error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: root directory is empty", ErrInvalidPath)
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, fmt.Errorf("resolve data local root: %w", err)
	}
	return &DataLocal{root: filepath.Clean(abs)}, nil
}

//endregion -----------------------------------------------------------------
// region Base & Top-Level Paths --------------------------------------------

// Root returns the normalized absolute DataRoot path.
// Root 返回规范化后的绝对 DataRoot 根目录路径。
func (d *DataLocal) Root() string {
	return d.root
}

// EnsureBaseDirs creates DataRoot and all 7 locked top-level singular directories if absent.
// EnsureBaseDirs 确保 DataRoot 及全部 7 个锁定一级单数目录存在。
func (d *DataLocal) EnsureBaseDirs() error {
	dirs := []struct {
		path string
		perm os.FileMode
	}{
		{path: d.root, perm: 0o700},
		{path: d.AuthDir(), perm: 0o700},
		{path: d.CacheDir(), perm: 0o700},
		{path: d.SessionRootDir(), perm: 0o700},
		{path: d.ProjectRootDir(), perm: 0o700},
		{path: d.MemoryRootDir(), perm: 0o700},
		{path: d.LogDir(), perm: 0o700},
		{path: d.WorkspaceRootDir(), perm: 0o700},
	}
	for _, entry := range dirs {
		if err := os.MkdirAll(entry.path, entry.perm); err != nil {
			return fmt.Errorf("ensure dir %s: %w", entry.path, err)
		}
	}
	return nil
}

// SettingsFile returns <DataRoot>/settings.json.
// SettingsFile 返回全局应用偏好文件路径 <DataRoot>/settings.json。
func (d *DataLocal) SettingsFile() string {
	return filepath.Join(d.root, FileSettingsName)
}

// WorkspaceFile returns <DataRoot>/workspace.json.
// WorkspaceFile 返回逻辑工作区定义文件路径 <DataRoot>/workspace.json。
func (d *DataLocal) WorkspaceFile() string {
	return filepath.Join(d.root, FileWorkspaceName)
}

//endregion -----------------------------------------------------------------
// region Auth & Cache Paths (Local-Only, Never Sync) -----------------------

// AuthDir returns <DataRoot>/auth.
// AuthDir 返回本机私密凭据目录 <DataRoot>/auth。
func (d *DataLocal) AuthDir() string {
	return filepath.Join(d.root, DirAuthName)
}

// AuthMasterKeyFile returns <DataRoot>/auth/master.key.
// AuthMasterKeyFile 返回本机绑定主密钥文件路径 <DataRoot>/auth/master.key。
func (d *DataLocal) AuthMasterKeyFile() string {
	return filepath.Join(d.AuthDir(), "master.key")
}

// AuthModelsFile returns <DataRoot>/auth/models.json.
// AuthModelsFile 返回 BYOK 模型定义文件路径 <DataRoot>/auth/models.json。
func (d *DataLocal) AuthModelsFile() string {
	return filepath.Join(d.AuthDir(), "models.json")
}

// AuthProvidersFile returns <DataRoot>/auth/providers.json.
// AuthProvidersFile 返回 BYOK 加密凭据侧车文件路径 <DataRoot>/auth/providers.json。
func (d *DataLocal) AuthProvidersFile() string {
	return filepath.Join(d.AuthDir(), "providers.json")
}

// AuthGPTDir returns <DataRoot>/auth/gpt.
// AuthGPTDir 返回 ChatGPT Plan 多账号目录 <DataRoot>/auth/gpt。
func (d *DataLocal) AuthGPTDir() string {
	return filepath.Join(d.AuthDir(), "gpt")
}

// AuthGrokFile returns <DataRoot>/auth/grok.json.
// AuthGrokFile 返回 Grok 设备码凭据文件路径 <DataRoot>/auth/grok.json。
func (d *DataLocal) AuthGrokFile() string {
	return filepath.Join(d.AuthDir(), "grok.json")
}

// AuthACPFile returns <DataRoot>/auth/acp.json.
// AuthACPFile 返回本地 ACP CLI 路径与开关配置文件 <DataRoot>/auth/acp.json。
func (d *DataLocal) AuthACPFile() string {
	return filepath.Join(d.AuthDir(), "acp.json")
}

// AuthMCPFile returns <DataRoot>/auth/mcp.json (SecretBox-encrypted custom MCP server definitions).
// AuthMCPFile 返回经 SecretBox 加密的自定义 MCP 服务器配置文件 <DataRoot>/auth/mcp.json。
func (d *DataLocal) AuthMCPFile() string {
	return filepath.Join(d.AuthDir(), "mcp.json")
}

// AuthPermissionsFile returns <DataRoot>/auth/permissions.json (SecretBox-encrypted local-only tool/command allow rules; Never Sync).
// AuthPermissionsFile 返回经 SecretBox 加密的本机工具/命令放行规则文件 <DataRoot>/auth/permissions.json（严禁跨设备云同步）。
func (d *DataLocal) AuthPermissionsFile() string {
	return filepath.Join(d.AuthDir(), "permissions.json")
}

// AuthAccountFile returns <DataRoot>/auth/account.json (Phase 8 cloud token).
// AuthAccountFile 返回云端账号令牌文件路径 <DataRoot>/auth/account.json。
func (d *DataLocal) AuthAccountFile() string {
	return filepath.Join(d.AuthDir(), "account.json")
}

// CacheDir returns <DataRoot>/cache.
// CacheDir 返回可抛弃本机缓存目录 <DataRoot>/cache。
func (d *DataLocal) CacheDir() string {
	return filepath.Join(d.root, DirCacheName)
}

// CacheModelSpecFile returns <DataRoot>/cache/model_spec.json.
// CacheModelSpecFile 返回公网模型规格 24h 缓存文件 <DataRoot>/cache/model_spec.json。
func (d *DataLocal) CacheModelSpecFile() string {
	return filepath.Join(d.CacheDir(), "model_spec.json")
}

// CacheSyncCursorDB returns <DataRoot>/cache/sync_cursor.db.
// CacheSyncCursorDB 返回本机云同步游标数据库路径 <DataRoot>/cache/sync_cursor.db。
func (d *DataLocal) CacheSyncCursorDB() string {
	return filepath.Join(d.CacheDir(), "sync_cursor.db")
}

// CacheAttachmentDir returns <DataRoot>/cache/attachment for local-only content-addressed decoded text attachments.
// CacheAttachmentDir 返回本机内容寻址解码文本附件缓存目录 <DataRoot>/cache/attachment（可随临时缓存清理）。
func (d *DataLocal) CacheAttachmentDir() string {
	return filepath.Join(d.CacheDir(), "attachment")
}

// CacheAttachmentFile validates a SHA-256 hex digest and returns <DataRoot>/cache/attachment/<sha256[:16]>.txt (37-char relative path).
// CacheAttachmentFile 校验 SHA-256 十六进制摘要并返回内容寻址附件缓存路径 <DataRoot>/cache/attachment/<sha256[:16]>.txt（37 字符相对路径）。
func (d *DataLocal) CacheAttachmentFile(sha256Hex string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(trimmed) < 16 {
		return "", fmt.Errorf("%w: attachment hash too short", ErrInvalidPath)
	}
	prefix := trimmed[:16]
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", fmt.Errorf("%w: invalid hex char in attachment hash", ErrInvalidPath)
		}
	}
	return filepath.Join(d.CacheAttachmentDir(), prefix+".txt"), nil
}

// CacheWallpaperDir returns <DataRoot>/cache/wallpaper for local-only imported desktop wallpapers.
// CacheWallpaperDir 返回本机桌面自定义壁纸缓存目录 <DataRoot>/cache/wallpaper（永不同步）。
func (d *DataLocal) CacheWallpaperDir() string {
	return filepath.Join(d.CacheDir(), "wallpaper")
}

// CacheAvatarDir returns <DataRoot>/cache/avatar for local-only imported agent avatars and animated GIFs.
// CacheAvatarDir 返回本机自定义默认代理头像缓存目录 <DataRoot>/cache/avatar（永不同步）。
func (d *DataLocal) CacheAvatarDir() string {
	return filepath.Join(d.CacheDir(), "avatar")
}

// CacheSkillDir returns <DataRoot>/cache/skill for local-only Skill Market bundles strictly within the 6-dir layout.
// CacheSkillDir 返回技能商店本地安装目录 <DataRoot>/cache/skill（严格遵守单数命名与六大顶层目录规范）。
func (d *DataLocal) CacheSkillDir() string {
	return filepath.Join(d.CacheDir(), "skill")
}

// CacheProviderModelsFile returns <DataRoot>/cache/provider_models.json for non-sensitive cold-start model caching.
// CacheProviderModelsFile 返回冷启动非敏感模型目录缓存文件路径 <DataRoot>/cache/provider_models.json。
func (d *DataLocal) CacheProviderModelsFile() string {
	return filepath.Join(d.CacheDir(), "provider_models.json")
}

// CacheACPSessionsFile returns <DataRoot>/cache/acp_sessions.json for local-only ACP remote session UUID persistence across restarts.
// CacheACPSessionsFile 返回跨重启复用远端 ACP 会话 UUID 的本机缓存路径 <DataRoot>/cache/acp_sessions.json（永不同步）。
func (d *DataLocal) CacheACPSessionsFile() string {
	return filepath.Join(d.CacheDir(), "acp_sessions.json")
}

//endregion -----------------------------------------------------------------
// region Session & Project Paths -------------------------------------------

// SessionRootDir returns <DataRoot>/session.
// SessionRootDir 返回会话总目录 <DataRoot>/session。
func (d *DataLocal) SessionRootDir() string {
	return filepath.Join(d.root, DirSessionName)
}

// SessionIndexDB returns <DataRoot>/session/index.db (Tier 0 sidebar catalog).
// SessionIndexDB 返回全局侧栏会话索引库路径 <DataRoot>/session/index.db。
func (d *DataLocal) SessionIndexDB() string {
	return filepath.Join(d.SessionRootDir(), "index.db")
}

// SessionDir returns <DataRoot>/session/<sid> after validating sid.
// SessionDir 校验 sid 后返回单会话独立目录 <DataRoot>/session/<sid>。
func (d *DataLocal) SessionDir(sid SessionID) (string, error) {
	if err := SessionIDValidate(sid); err != nil {
		return "", err
	}
	if d.child == sid && d.parent != "" {
		return filepath.Join(d.SessionRootDir(), string(d.parent), "agent", string(sid)), nil
	}
	return filepath.Join(d.SessionRootDir(), string(sid)), nil
}

// SessionSelfDB returns <DataRoot>/session/<sid>/session_self.db (per-session context pointer & FTS5 index).
// SessionSelfDB 返回单会话上下文分片指针与 FTS5 索引库路径 <DataRoot>/session/<sid>/session_self.db。
func (d *DataLocal) SessionSelfDB(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "session_self.db"), nil
}

// SessionMetaFile returns <DataRoot>/session/<sid>/session.json (human-readable single source of truth for session basic metadata).
// SessionMetaFile 返回单会话基本信息唯一真相源文件路径 <DataRoot>/session/<sid>/session.json。
func (d *DataLocal) SessionMetaFile(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "session.json"), nil
}

// SessionCurrentContext returns <DataRoot>/session/<sid>/current_context.jsonl.
// SessionCurrentContext 返回活跃/压缩后中性上下文快照路径 current_context.jsonl。
func (d *DataLocal) SessionCurrentContext(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "current_context.jsonl"), nil
}

// SessionCurrentWindow returns <DataRoot>/session/<sid>/current_sse_ui.jsonl.
// SessionCurrentWindow 返回最新 3 轮结构化界面缓存路径 current_sse_ui.jsonl。
func (d *DataLocal) SessionCurrentWindow(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "current_sse_ui.jsonl"), nil
}

// SessionRuntime resolves private, unsynced tool streams owned by this session.
// SessionRuntime 定位会话独占且永不同步的工具运行目录。
func (d *DataLocal) SessionRuntime(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "runtime"), nil
}

// SessionCheckpoint resolves the private rolling summary checkpoint.
// SessionCheckpoint 定位仅本机保留的分段摘要断点。
func (d *DataLocal) SessionCheckpoint(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "compact_checkpoint.json"), nil
}

// SessionHotCache returns <DataRoot>/session/<sid>/hot_cache.json (local-only uncommitted turn recovery snapshot).
// SessionHotCache 返回单会话未下沉热回合恢复快照路径 hot_cache.json（仅限本机，永不同步，下沉 Capsule 后即删）。
func (d *DataLocal) SessionHotCache(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "hot_cache.json"), nil
}

// SessionHotCacheOversize returns <DataRoot>/session/<sid>/hot_cache_oversize.json (preserved legacy oversized turn backup).
// SessionHotCacheOversize 返回因用户原文超限降级时保留原稿的本地备份路径 hot_cache_oversize.json（仅限本机）。
func (d *DataLocal) SessionHotCacheOversize(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "hot_cache_oversize.json"), nil
}

// SessionContextShard returns <DataRoot>/session/<sid>/context.XXXX.jsonl (0-based shard index).
// SessionContextShard 返回从 0 开始编号的上下文分片文件路径 context.XXXX.jsonl。
func (d *DataLocal) SessionContextShard(sid SessionID, shard uint32) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("context.%04d.jsonl", shard)), nil
}

// ProjectRootDir returns <DataRoot>/project.
// ProjectRootDir 返回物理项目元数据总目录 <DataRoot>/project。
func (d *DataLocal) ProjectRootDir() string {
	return filepath.Join(d.root, DirProjectName)
}

// WorkspaceRootDir returns <DataRoot>/workspace (Never-Sync local workspace directory root).
// WorkspaceRootDir 返回本机默认项目工作区总目录 <DataRoot>/workspace（永不同步）。
func (d *DataLocal) WorkspaceRootDir() string {
	return filepath.Join(d.root, DirWorkspaceName)
}

// DefaultWorkspaceDir returns <DataRoot>/workspace/default (shared default project directory for unbound sessions).
// DefaultWorkspaceDir 返回未绑定项目会话共用的默认项目目录 <DataRoot>/workspace/default。
func (d *DataLocal) DefaultWorkspaceDir() string {
	return filepath.Join(d.WorkspaceRootDir(), "default")
}

// ProjectDir returns <DataRoot>/project/<pid> after validating pid.
// ProjectDir 校验 pid 后返回单项目目录 <DataRoot>/project/<pid>。
func (d *DataLocal) ProjectDir(pid ProjectID) (string, error) {
	if err := ProjectIDValidate(pid); err != nil {
		return "", err
	}
	return filepath.Join(d.ProjectRootDir(), string(pid)), nil
}

// ProjectMetaFile returns <DataRoot>/project/<pid>/meta.json.
// ProjectMetaFile 返回单项目本地路径与指纹元数据文件 <DataRoot>/project/<pid>/meta.json。
func (d *DataLocal) ProjectMetaFile(pid ProjectID) (string, error) {
	dir, err := d.ProjectDir(pid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "meta.json"), nil
}

//endregion -----------------------------------------------------------------
// region Memory & Log Paths ------------------------------------------------

// MemoryRootDir returns <DataRoot>/memory.
// MemoryRootDir 返回跨 Provider 共享记忆总目录 <DataRoot>/memory。
func (d *DataLocal) MemoryRootDir() string {
	return filepath.Join(d.root, DirMemoryName)
}

// MemoryIndexDB returns <DataRoot>/memory/index.db.
// MemoryIndexDB 返回 L0 记忆核心摘要与 FTS5 索引库路径 <DataRoot>/memory/index.db。
func (d *DataLocal) MemoryIndexDB() string {
	return filepath.Join(d.MemoryRootDir(), "index.db")
}

// MemoryJournalFile returns <DataRoot>/memory/journal.jsonl.
// MemoryJournalFile 返回记忆追加变更与同步日志路径 <DataRoot>/memory/journal.jsonl。
func (d *DataLocal) MemoryJournalFile() string {
	return filepath.Join(d.MemoryRootDir(), "journal.jsonl")
}

// MemoryDayDir returns <DataRoot>/memory/<YYMMDD> after validating day.
// MemoryDayDir 校验 YYMMDD 后返回单日自包含记忆分桶目录。
func (d *DataLocal) MemoryDayDir(day string) (string, error) {
	if err := DayValidate(day); err != nil {
		return "", err
	}
	return filepath.Join(d.MemoryRootDir(), day), nil
}

// MemoryNoteFile returns <DataRoot>/memory/<YYMMDD>/mem.<mid>.md.
// MemoryNoteFile 校验日期与 mid 后返回 L1 完整记忆 Markdown 文件路径。
func (d *DataLocal) MemoryNoteFile(day string, mid MemoryID) (string, error) {
	dir, err := d.MemoryDayDir(day)
	if err != nil {
		return "", err
	}
	if err := MemoryIDValidate(mid); err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("mem.%s.md", mid)), nil
}

// MemoryAssetDir returns <DataRoot>/memory/<YYMMDD>/asset.
// MemoryAssetDir 校验日期后返回该日记忆自包含媒体附件目录。
func (d *DataLocal) MemoryAssetDir(day string) (string, error) {
	dir, err := d.MemoryDayDir(day)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, DirAssetName), nil
}

// LogDir returns <DataRoot>/log.
// LogDir 返回本地分级滚动诊断日志目录 <DataRoot>/log。
func (d *DataLocal) LogDir() string {
	return filepath.Join(d.root, DirLogName)
}

// LogErrorFile returns <DataRoot>/log/error.<YYYYMMDD>.<shard>.log.
// LogErrorFile 校验日志日期后返回 0-based 错误级别滚动日志分片路径。
func (d *DataLocal) LogErrorFile(day string, shard uint32) (string, error) {
	if err := LogDayValidate(day); err != nil {
		return "", err
	}
	return filepath.Join(d.LogDir(), fmt.Sprintf("error.%s.%04d.log", day, shard)), nil
}

// LogInfoFile returns <DataRoot>/log/info.<YYYYMMDD>.<shard>.log.
// LogInfoFile 校验日志日期后返回 0-based 信息级别滚动日志分片路径。
func (d *DataLocal) LogInfoFile(day string, shard uint32) (string, error) {
	if err := LogDayValidate(day); err != nil {
		return "", err
	}
	return filepath.Join(d.LogDir(), fmt.Sprintf("info.%s.%04d.log", day, shard)), nil
}

//endregion -----------------------------------------------------------------

// AgentDir resolves a validated persistent child without creating any directory.
// AgentDir 在根会话下解析持久子会话目录，不创建文件。
func (d *DataLocal) AgentDir(root, sid SessionID) (string, error) {
	dir, err := d.SessionDir(root)
	if err != nil {
		return "", err
	}
	if err = SessionIDValidate(sid); err != nil {
		return "", err
	}
	if root == sid {
		return dir, nil
	}
	return filepath.Join(dir, "agent", string(sid)), nil
}

// LegacyWindow returns the old name only for the one-time projection migration.
// LegacyWindow 仅为一次性迁移提供旧投影路径。
func (d *DataLocal) LegacyWindow(sid SessionID) (string, error) {
	dir, err := d.SessionDir(sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "current_window.jsonl"), nil
}

// ForChild scopes metadata and runtime resolvers without changing the shared root.
// ForChild 隔离持久子会话的元数据和运行目录，不改变共享根目录。
func (d *DataLocal) ForChild(root, sid SessionID) (*DataLocal, error) {
	if _, err := d.AgentDir(root, sid); err != nil {
		return nil, err
	}
	v := *d
	v.parent = root
	v.child = sid
	return &v, nil
}
