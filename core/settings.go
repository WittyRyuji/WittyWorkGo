/*
    WITTYCODE APPLICATION

	Strongly-typed settings.json, workspace.json, and project meta.json persistence

    File    : core/settings.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:10
	Note	: Shared across core/session and Phase 3 Wails desktop; preserves unknown legacy JSON keys on save.
*/

package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// settingsFileMu serializes read-modify-write updates to settings.json within the process so concurrent section saves never clobber sibling keys.
// settingsFileMu 进程内串行化对 settings.json 的读改写操作，防止并发写入不同配置分区时产生丢失更新。
var settingsFileMu sync.Mutex

// region Constants & Structs -----------------------------------------------

const (
	// DefaultLanguage is the startup default language matching core/locale BaseLanguage ("en-US").
	// DefaultLanguage 是默认启动语言（与 core/locale 基准语言 en-US 保持一致）。
	DefaultLanguage = "en-US"

	// DefaultTheme follows the operating system light/dark color scheme.
	// DefaultTheme 默认跟随操作系统明暗配色。
	DefaultTheme = "system"

	// DefaultFontSize is the standard base UI/conversation font size in pixels.
	// DefaultFontSize 是默认基础正文与界面字号（15px）。
	DefaultFontSize = 15

	// MinFontSize is the lower bound of interface font size configuration.
	// MinFontSize 是界面字号允许设置的合法下界。
	MinFontSize = 12

	// MaxFontSize is the upper bound of interface font size configuration.
	// MaxFontSize 是界面字号允许设置的合法上界。
	MaxFontSize = 22

	// DefaultZoom is the canonical 100% interface magnification factor.
	// DefaultZoom 是界面缩放比例的默认值（100%）。
	DefaultZoom = 1.0

	// MinZoom is the minimum permitted interface magnification factor.
	// MinZoom 是界面缩放比例允许设置的最小下界。
	MinZoom = 0.80

	// MaxZoom is the maximum permitted interface magnification factor.
	// MaxZoom 是界面缩放比例允许设置的最大上界。
	MaxZoom = 1.50
)

// InterfaceSettings stores UI language, theme, typography, font size, and zoom preferences.
// InterfaceSettings 保存界面语言、明暗配色、界面/代码字体、字号与缩放比例偏好。
type InterfaceSettings struct {
	Language       string  `json:"language"`
	Theme          string  `json:"theme"`
	FontFamily     string  `json:"fontFamily"`
	MonoFontFamily string  `json:"monoFontFamily"`
	FontSize       int     `json:"fontSize"`
	Zoom           float64 `json:"zoom"`
}

// DefaultTurnSettings stores default model, reasoning effort, and permission mode for new sessions.
// DefaultTurnSettings 保存新建会话默认使用的模型、推理档位与权限模式。
type DefaultTurnSettings struct {
	ModelID        string `json:"modelId,omitempty"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
}

// Settings represents the typed global application preferences persisted in <DataRoot>/settings.json.
// Settings 表示持久化在 <DataRoot>/settings.json 中的全局应用偏好（不含任何敏感密钥）。
type Settings struct {
	Interface InterfaceSettings   `json:"interface"`
	Proxy     string              `json:"proxy,omitempty"`
	Defaults  DefaultTurnSettings `json:"defaults,omitempty"`
}

// WorkspaceEntry defines one logical workspace mounting zero or more physical ProjectID pointers.
// WorkspaceEntry 定义一个逻辑工作区，可挂载 0 个或多个物理 ProjectID。
type WorkspaceEntry struct {
	ID        WorkspaceID `json:"wid"`
	Name      string      `json:"name"`
	Projects  []ProjectID `json:"projects"`
	CreatedAt int64       `json:"createdAt"`
	UpdatedAt int64       `json:"updatedAt"`
}

// WorkspaceDocument represents <DataRoot>/workspace.json.
// WorkspaceDocument 表示 <DataRoot>/workspace.json 的强类型文档结构。
type WorkspaceDocument struct {
	Workspaces []WorkspaceEntry `json:"workspaces"`
}

// ProjectFingerprint stores multi-signal metadata used in Phase 8 for cross-machine project confirmation.
// ProjectFingerprint 保存用于 Phase 8 跨机项目映射候选确认的多信号指纹特征。
type ProjectFingerprint struct {
	GitRemote     string   `json:"gitRemote,omitempty"`
	GitRootCommit string   `json:"gitRootCommit,omitempty"`
	CloudRelPath  string   `json:"cloudRelPath,omitempty"`
	TopLevelDirs  []string `json:"topLevelDirs,omitempty"`
}

// ProjectMeta represents <DataRoot>/project/<pid>/meta.json.
// ProjectMeta 表示单物理项目的本地路径映射与 Phase 8 不可变 MetaId 元数据文件。
type ProjectMeta struct {
	ID          ProjectID          `json:"pid"`
	Name        string             `json:"name,omitempty"`
	LocalPath   string             `json:"localPath,omitempty"`
	MetaID      string             `json:"metaId,omitempty"`
	Fingerprint ProjectFingerprint `json:"fingerprint,omitempty"`
	UpdatedAt   int64              `json:"updatedAt"`
}

//endregion -----------------------------------------------------------------
// region Settings Constructors, Normalization & IO -------------------------

// DefaultSettings returns canonical default global preferences (en-US, system theme, 15px, 100% zoom).
// DefaultSettings 返回标准默认全局设置（默认语言 en-US、跟随系统明暗、15px 字号与 100% 缩放）。
func DefaultSettings() Settings {
	return Settings{
		Interface: InterfaceSettings{
			Language: DefaultLanguage,
			Theme:    DefaultTheme,
			FontSize: DefaultFontSize,
			Zoom:     DefaultZoom,
		},
	}
}

// SettingsNormalize clamps out-of-range interface values and fills missing defaults safely.
// SettingsNormalize 对设置中的语言、主题、字体名长度、字号与缩放比例进行边界裁剪与默认值兜底。
func SettingsNormalize(s Settings) Settings {
	def := DefaultSettings()

	lang := strings.TrimSpace(s.Interface.Language)
	if lang == "" || strings.EqualFold(lang, "auto") {
		lang = def.Interface.Language
	}
	s.Interface.Language = lang

	switch strings.ToLower(strings.TrimSpace(s.Interface.Theme)) {
	case "light", "dark", "system":
		s.Interface.Theme = strings.ToLower(strings.TrimSpace(s.Interface.Theme))
	default:
		s.Interface.Theme = def.Interface.Theme
	}

	s.Interface.FontFamily = trimLen(strings.TrimSpace(s.Interface.FontFamily), 200)
	s.Interface.MonoFontFamily = trimLen(strings.TrimSpace(s.Interface.MonoFontFamily), 200)

	if s.Interface.FontSize == 0 {
		s.Interface.FontSize = def.Interface.FontSize
	} else if s.Interface.FontSize < MinFontSize {
		s.Interface.FontSize = MinFontSize
	} else if s.Interface.FontSize > MaxFontSize {
		s.Interface.FontSize = MaxFontSize
	}

	if s.Interface.Zoom == 0 {
		s.Interface.Zoom = def.Interface.Zoom
	} else if s.Interface.Zoom < MinZoom {
		s.Interface.Zoom = MinZoom
	} else if s.Interface.Zoom > MaxZoom {
		s.Interface.Zoom = MaxZoom
	}

	s.Proxy = strings.TrimSpace(s.Proxy)
	s.Defaults.ModelID = strings.TrimSpace(s.Defaults.ModelID)
	s.Defaults.Effort = strings.TrimSpace(s.Defaults.Effort)
	s.Defaults.PermissionMode = strings.TrimSpace(s.Defaults.PermissionMode)
	return s
}

// LoadSettings reads settings.json if present (falling back to DefaultSettings when missing).
// LoadSettings 读取 settings.json（文件不存在时返回默认配置，兼容顶层 language 字段）。
func LoadSettings(path string) (Settings, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultSettings(), nil
		}
		return Settings{}, fmt.Errorf("read settings: %w", err)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if strings.TrimSpace(string(raw)) == "" {
		return DefaultSettings(), nil
	}

	var doc struct {
		Language  string              `json:"language"`
		Interface *InterfaceSettings  `json:"interface"`
		Proxy     string              `json:"proxy"`
		Defaults  DefaultTurnSettings `json:"defaults"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Settings{}, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}

	out := DefaultSettings()
	hasIfaceLang := false
	if doc.Interface != nil {
		out.Interface = *doc.Interface
		hasIfaceLang = strings.TrimSpace(doc.Interface.Language) != ""
	}
	if !hasIfaceLang && strings.TrimSpace(doc.Language) != "" {
		out.Interface.Language = doc.Language
	}
	out.Proxy = doc.Proxy
	out.Defaults = doc.Defaults
	return SettingsNormalize(out), nil
}

// readSettingsMapFailClosed loads the top-level JSON object from path; returns an empty map only on os.ErrNotExist.
// On JSON corruption it saves a timestamped .bad-<ts> backup and returns ErrInvalidSettings instead of overwriting data.
// readSettingsMapFailClosed 严格按 fail-closed 语义读取 settings.json 顶层对象；若损坏则先备份 .bad-<ts> 再报错，绝不静默覆盖。
func readSettingsMapFailClosed(path string) (map[string]json.RawMessage, error) {
	doc := make(map[string]json.RawMessage)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return doc, nil
		}
		return nil, fmt.Errorf("read settings: %w", err)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if strings.TrimSpace(string(raw)) == "" {
		return doc, nil
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		backupCorruptFile(path, raw)
		return nil, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	return doc, nil
}

// backupCorruptFile writes a SHA-256 deduplicated timestamped backup copy of a corrupt settings file before returning an error.
// backupCorruptFile 在检测到配置文件损坏时按内容 SHA-256 去重生成带时间戳的 .bad 备份，防止重复写入刷屏并保留用户现场。
func backupCorruptFile(path string, raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	wantSum := sha256.Sum256(raw)
	dir := filepath.Dir(path)
	prefix := filepath.Base(path) + ".bad-"
	if entries, err := os.ReadDir(dir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasPrefix(ent.Name(), prefix) {
				continue
			}
			cand := filepath.Join(dir, ent.Name())
			if existing, rErr := os.ReadFile(cand); rErr == nil && sha256.Sum256(existing) == wantSum {
				return cand
			}
		}
	}
	bak := fmt.Sprintf("%s.bad-%s-%x", path, time.Now().Format("20060102-150405"), wantSum[:4])
	if err := os.WriteFile(bak, raw, 0o600); err != nil {
		return ""
	}
	return bak
}

// InspectSettingsCorruption checks whether settings.json contains invalid JSON; if corrupt, creates a SHA-256 deduplicated backup and returns diagnostic metadata.
// InspectSettingsCorruption 检测 settings.json 是否损坏；若损坏则按 SHA-256 去重留存备份并返回损坏详情与备份路径，供桌面壳安全降级提示。
func InspectSettingsCorruption(path string) (corrupt bool, detail string, backupPath string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, "", ""
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if strings.TrimSpace(string(raw)) == "" {
		return false, "", ""
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		bak := backupCorruptFile(path, raw)
		return true, err.Error(), bak
	}
	return false, "", ""
}

// BackupCorruptSettings writes a SHA-256 deduplicated backup of path if it currently exists on disk and returns the backup path.
// BackupCorruptSettings 对当前存在的配置文件执行 SHA-256 去重备份并返回备份路径，供重置默认设置前保留现场。
func BackupCorruptSettings(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	return backupCorruptFile(path, raw)
}

// SaveSettings atomically persists normalized settings into path while preserving unrelated legacy JSON keys.
// Fails closed if the existing file cannot be read or contains corrupt JSON (backing it up to .bad-<ts> first).
// SaveSettings 将规范化后的设置原子写回 settings.json，保留无关旧字段；若原文件损坏或不可读则 fail-closed 绝不覆盖。
func SaveSettings(path string, s Settings) error {
	settingsFileMu.Lock()
	defer settingsFileMu.Unlock()
	s = SettingsNormalize(s)
	doc, err := readSettingsMapFailClosed(path)
	if err != nil {
		return err
	}

	if err := setJSONField(doc, "interface", s.Interface); err != nil {
		return err
	}
	if err := setJSONField(doc, "language", s.Interface.Language); err != nil {
		return err
	}
	if s.Proxy != "" {
		if err := setJSONField(doc, "proxy", s.Proxy); err != nil {
			return err
		}
	} else {
		delete(doc, "proxy")
	}
	if s.Defaults != (DefaultTurnSettings{}) {
		if err := setJSONField(doc, "defaults", s.Defaults); err != nil {
			return err
		}
	} else {
		delete(doc, "defaults")
	}

	return writeJSONAtomic(path, doc)
}

// LoadSettingsSection decodes a single top-level JSON section key from settings.json into dst.
// Returns (false, nil) when the file or section key does not exist.
// LoadSettingsSection 从 settings.json 中读取单个顶层扩展分区 key 并反序列化到 dst（文件或键不存在时返回 false, nil）。
func LoadSettingsSection(path, key string, dst any) (bool, error) {
	secKey := strings.TrimSpace(key)
	if secKey == "" {
		return false, fmt.Errorf("%w: empty settings section key", ErrInvalidSettings)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("read settings section %q: %w", secKey, err)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if strings.TrimSpace(string(raw)) == "" {
		return false, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	sectionRaw, ok := doc[secKey]
	if !ok || len(sectionRaw) == 0 || string(sectionRaw) == "null" {
		return false, nil
	}
	if err := json.Unmarshal(sectionRaw, dst); err != nil {
		return false, fmt.Errorf("%w: decode section %q: %v", ErrInvalidSettings, secKey, err)
	}
	return true, nil
}

// SaveSettingsSection atomically updates a single top-level JSON section key in settings.json while preserving all sibling keys.
// Fails closed if the existing file is unreadable or corrupt (preserving a .bad-<ts> backup).
// SaveSettingsSection 原子更新 settings.json 中的单个顶层扩展分区 key，若原文件损坏或不可读则 fail-closed 绝不覆盖。
func SaveSettingsSection(path, key string, value any) error {
	settingsFileMu.Lock()
	defer settingsFileMu.Unlock()
	secKey := strings.TrimSpace(key)
	if secKey == "" {
		return fmt.Errorf("%w: empty settings section key", ErrInvalidSettings)
	}
	doc, err := readSettingsMapFailClosed(path)
	if err != nil {
		return err
	}
	if value == nil {
		delete(doc, secKey)
	} else if err := setJSONField(doc, secKey, value); err != nil {
		return err
	}
	return writeJSONAtomic(path, doc)
}

//endregion -----------------------------------------------------------------
// region Workspace & Project Metadata IO -----------------------------------

// LoadWorkspaces reads workspace.json (returning an empty list when the file does not exist).
// LoadWorkspaces 读取 workspace.json（文件不存在时返回空列表）。
func LoadWorkspaces(path string) (WorkspaceDocument, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WorkspaceDocument{Workspaces: []WorkspaceEntry{}}, nil
		}
		return WorkspaceDocument{}, fmt.Errorf("read workspaces: %w", err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return WorkspaceDocument{Workspaces: []WorkspaceEntry{}}, nil
	}
	var doc WorkspaceDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return WorkspaceDocument{}, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	if doc.Workspaces == nil {
		doc.Workspaces = []WorkspaceEntry{}
	}
	return doc, nil
}

// SaveWorkspaces validates all WorkspaceID and ProjectID references and atomically writes workspace.json.
// SaveWorkspaces 校验所有工作区与项目 ID 合法性后原子写入 workspace.json。
func SaveWorkspaces(path string, doc WorkspaceDocument) error {
	for i := range doc.Workspaces {
		ws := &doc.Workspaces[i]
		if err := WorkspaceIDValidate(ws.ID); err != nil {
			return err
		}
		if ws.Projects == nil {
			ws.Projects = []ProjectID{}
		}
		for _, pid := range ws.Projects {
			if err := ProjectIDValidate(pid); err != nil {
				return err
			}
		}
	}
	if doc.Workspaces == nil {
		doc.Workspaces = []WorkspaceEntry{}
	}
	return writeJSONAtomic(path, doc)
}

// LoadProjectMeta reads <DataRoot>/project/<pid>/meta.json.
// LoadProjectMeta 读取指定物理项目的 meta.json 元数据文件。
func LoadProjectMeta(path string) (ProjectMeta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ProjectMeta{}, fmt.Errorf("read project meta: %w", err)
	}
	var meta ProjectMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return ProjectMeta{}, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	if err := ProjectIDValidate(meta.ID); err != nil {
		return ProjectMeta{}, err
	}
	return meta, nil
}

// SaveProjectMeta validates ProjectID and atomically writes project/<pid>/meta.json.
// SaveProjectMeta 校验 ProjectID 后原子写入 project/<pid>/meta.json。
func SaveProjectMeta(path string, meta ProjectMeta) error {
	if err := ProjectIDValidate(meta.ID); err != nil {
		return err
	}
	return writeJSONAtomic(path, meta)
}

// setJSONField marshals value into doc[key].
// setJSONField 将 value 编码为 JSON 并写入映射字段 doc[key]。
func setJSONField(doc map[string]json.RawMessage, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}
	doc[key] = raw
	return nil
}

// writeJSONAtomic serializes v as indented JSON and replaces path atomically via a unique fsynced temp sibling file.
// writeJSONAtomic 将对象序列化为缩进 JSON，并通过唯一临时文件 + fsync 原子替换目标文件，防止并发写冲突与断电损坏。
func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create parent dir: %w", err)
	}
	payload, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	payload = append(payload, '\n')

	tmpFile, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp json: %w", err)
	}
	tmp := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
	}
	if _, err := tmpFile.Write(payload); err != nil {
		cleanup()
		return fmt.Errorf("write temp json: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp json: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close temp json: %w", err)
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace %s: %w", filepath.Base(path), err)
	}
	return nil
}

// trimLen caps s at maxLen bytes on a valid UTF-8 rune boundary so multi-byte font names are never corrupted.
// trimLen 按 UTF-8 码点边界将字符串截断在 maxLen 字节以内，防止中文等宽/正文字体名被切碎乱码。
func trimLen(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

//endregion -----------------------------------------------------------------
