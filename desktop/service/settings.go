/*
    WITTYCODE APPLICATION

	SettingsService: desktop-specific appearance/runtime prefs, core/locale bundle delivery, wallpaper import, and disk stats

    File    : desktop/service/settings.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:15
	Note	: Keeps desktop-only preferences in the "desktop" section of settings.json so core/settings.go stays lean and unpolluted.
*/

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
)

// region Constants ---------------------------------------------------------

// Desktop settings clamping bounds matching locked UX-Reborn visual rules (>=90% density floor).
// 与锁版 UX-Reborn 视觉规范对齐的桌面偏好边界常量（强制 >=90% 面板不透明度下限）。
const (
	DesktopSettingsSectionKey = "desktop"

	DefaultPanelDensity = 0.92
	MinPanelDensity     = 0.90
	MaxPanelDensity     = 1.00

	DefaultBackgroundOpacity = 0.18
	MinBackgroundOpacity     = 0.00
	MaxBackgroundOpacity     = 1.00

	DefaultBackgroundBlur = 12
	MinBackgroundBlur     = 0
	MaxBackgroundBlur     = 24

	DefaultLeftWidth  = 232
	MinLeftWidth      = 180
	MaxLeftWidth      = 480
	DefaultRightWidth = 440
	MinRightWidth     = 340
	MaxRightWidth     = 2400

	DefaultWindowWidth  = 1440
	DefaultWindowHeight = 900
	MinWindowWidth      = 1024
	MinWindowHeight     = 680

	MaxWallpaperBytes = 16 * 1024 * 1024

	DefaultMaxAttachmentMB = 20
	MinMaxAttachmentMB     = 5
	MaxMaxAttachmentMB     = 80
)

//endregion -----------------------------------------------------------------
// region DTOs --------------------------------------------------------------

// DesktopInterfaceDTO mirrors desktop/bridge/types.ts InterfaceSettings 1:1.
// DesktopInterfaceDTO 与前端 InterfaceSettings 一一对应，包含桌面端专属外观参数。
type DesktopInterfaceDTO struct {
	Language          string  `json:"language"`
	Theme             string  `json:"theme"`
	PanelDensity      float64 `json:"panelDensity"`
	BackgroundImage   string  `json:"backgroundImage"`
	BackgroundOpacity float64 `json:"backgroundOpacity"`
	BackgroundBlur    int     `json:"backgroundBlur"`
	FontFamily        string  `json:"fontFamily"`
	MonoFontFamily    string  `json:"monoFontFamily"`
	FontSize          int     `json:"fontSize"`
	Zoom              float64 `json:"zoom"`
	WorkspaceMode     string  `json:"workspaceMode"`
	AccentMode        string  `json:"accentMode"`
	ReducedMotion     bool    `json:"reducedMotion"`
	LeftWidth         int     `json:"leftWidth"`
	RightWidth        int     `json:"rightWidth"`
	RightOpen         bool    `json:"rightOpen"`
}

// InterfacePatchDTO carries optional partial updates for Settings.UpdateInterface.
// InterfacePatchDTO 承载局部更新外观设置的指针字段，未传字段保持原值不变。
type InterfacePatchDTO struct {
	Language          *string  `json:"language,omitempty"`
	Theme             *string  `json:"theme,omitempty"`
	PanelDensity      *float64 `json:"panelDensity,omitempty"`
	BackgroundImage   *string  `json:"backgroundImage,omitempty"`
	BackgroundOpacity *float64 `json:"backgroundOpacity,omitempty"`
	BackgroundBlur    *int     `json:"backgroundBlur,omitempty"`
	FontFamily        *string  `json:"fontFamily,omitempty"`
	MonoFontFamily    *string  `json:"monoFontFamily,omitempty"`
	FontSize          *int     `json:"fontSize,omitempty"`
	Zoom              *float64 `json:"zoom,omitempty"`
	WorkspaceMode     *string  `json:"workspaceMode,omitempty"`
	AccentMode        *string  `json:"accentMode,omitempty"`
	ReducedMotion     *bool    `json:"reducedMotion,omitempty"`
	LeftWidth         *int     `json:"leftWidth,omitempty"`
	RightWidth        *int     `json:"rightWidth,omitempty"`
	RightOpen         *bool    `json:"rightOpen,omitempty"`
}

// WindowBoundsDTO persists the main desktop window's restored position, size (DIP), and maximized flag across restarts.
// WindowBoundsDTO 持久化主桌面窗口的还原位置、尺寸（逻辑像素）与最大化状态，用于重启后精准恢复窗口布局。
type WindowBoundsDTO struct {
	HasPosition bool `json:"hasPosition,omitempty"`
	X           int  `json:"x"`
	Y           int  `json:"y"`
	Width       int  `json:"width"`
	Height      int  `json:"height"`
	Maximized   bool `json:"maximized"`
}

// FusionModelSlotDTO specifies one model + reasoning effort pair in Fusion L1/L2/L3 pools.
// FusionModelSlotDTO 定义 Fusion 三层池中的单个模型与推理档位槽位。
type FusionModelSlotDTO struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// FusionGroupSpecDTO is the pre-defined Phase 7 core/fusion Team Group contract.
// FusionGroupSpecDTO 是预定义的 Phase 7 core/fusion 团队分组强类型契约。
type FusionGroupSpecDTO struct {
	GroupID string `json:"groupId"`
	Name    string `json:"name"`
	Accent  string `json:"accent"`
	Builtin bool   `json:"builtin,omitempty"`
}

// FusionRoleBindingDTO is the pre-defined Phase 7 core/fusion Sub-Agent identity contract.
// FusionRoleBindingDTO 是预定义的 Phase 7 core/fusion 专家身份与分组绑定契约。
type FusionRoleBindingDTO struct {
	RoleID       string `json:"roleId"`
	GroupID      string `json:"groupId"`
	Label        string `json:"label"`
	ZhLabel      string `json:"zhLabel"`
	Description  string `json:"description,omitempty"`
	SystemPrompt string `json:"systemPrompt,omitempty"`
	Tier         string `json:"tier"`
	Mode         string `json:"mode"`
	PinnedModel  string `json:"pinnedModel"`
	Effort       string `json:"effort"`
	Builtin      bool   `json:"builtin,omitempty"`
}

// ShortcutBindingDTO stores one user-customizable desktop keyboard shortcut.
// ShortcutBindingDTO 保存单条用户可自定义的桌面快捷键绑定。
type ShortcutBindingDTO struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	ZhLabel     string `json:"zhLabel"`
	Keys        string `json:"keys"`
	DefaultKeys string `json:"defaultKeys"`
}

// StorageSharesDTO stores relative percentage allocations for Storage Manager quotas.
// StorageSharesDTO 保存存储管理器中各数据区域的配额百分比设置。
type StorageSharesDTO struct {
	History int `json:"history"`
	Dump    int `json:"dump"`
	Cache   int `json:"cache"`
	Index   int `json:"index"`
}

// CustomCodeLanguageDTO defines one user-registered Pro editor language, suffix list, highlight grammar, and completion vocabulary.
// CustomCodeLanguageDTO 定义单条用户自定义代码语言的后缀集合、语法基础、高亮词表与补全词条。
type CustomCodeLanguageDTO struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Extensions  []string `json:"extensions"`
	BaseGrammar string   `json:"baseGrammar"`
	LineComment string   `json:"lineComment"`
	Keywords    []string `json:"keywords"`
	Types       []string `json:"types"`
	Snippets    []string `json:"snippets"`
}

// CodingPrefsDTO stores Pro editor autocomplete, community syntax highlight theme, and custom language rules.
// CodingPrefsDTO 保存 Pro 代码编辑器的基础代码补全开关、社区高亮主题与自定义代码语言映射规则。
type CodingPrefsDTO struct {
	AutocompleteEnabled      bool                    `json:"autocompleteEnabled"`
	AutocompleteOnTyping     bool                    `json:"autocompleteOnTyping"`
	AutocompleteBufferWords  bool                    `json:"autocompleteBufferWords"`
	AutocompleteAutoBrackets bool                    `json:"autocompleteAutoBrackets"`
	TabSize                  int                     `json:"tabSize"`
	HighlightStyle           string                  `json:"highlightStyle"`
	CustomLanguages          []CustomCodeLanguageDTO `json:"customLanguages"`
}

// DesktopPrefsDTO holds desktop runtime preferences persisted under settings.json["desktop"]["prefs"].
// DesktopPrefsDTO 保存持久化在 settings.json 桌面分区中的会话、Fusion 预定义契约、外置程序及快捷键偏好。
type DesktopPrefsDTO struct {
	DefaultAgentName         string                 `json:"defaultAgentName"`
	DefaultAgentAvatar       string                 `json:"defaultAgentAvatar"`
	DefaultModel             string                 `json:"defaultModel"`
	DefaultEffort            string                 `json:"defaultEffort"`
	DefaultPermission        string                 `json:"defaultPermission"`
	StartupBehavior          string                 `json:"startupBehavior"`
	LastActiveSessionID      string                 `json:"lastActiveSessionId,omitempty"`
	FollowUpMode             string                 `json:"followUpMode"`
	MaxImageSide             int                    `json:"maxImageSide"`
	MaxAttachmentMB          int                    `json:"maxAttachmentMB"`
	CompactAuto              bool                   `json:"compactAuto"`
	CompactAt                int                    `json:"compactAt"`
	MaskAuto                 bool                   `json:"maskAuto"`
	MaskKeep                 int                    `json:"maskKeep"`
	MaskAt                   int                    `json:"maskAt"`
	MaxStepsEnabled          bool                   `json:"maxStepsEnabled"`
	MaxSteps                 int                    `json:"maxSteps"`
	MaxOpenSessions          int                    `json:"maxOpenSessions"`
	ReconnectIntervalSec     int                    `json:"reconnectIntervalSec"`
	ReconnectLimit           int                    `json:"reconnectLimit"`
	SoundEnabled             bool                   `json:"soundEnabled"`
	SoundQuestion            string                 `json:"soundQuestion"`
	SoundComplete            string                 `json:"soundComplete"`
	SoundError               string                 `json:"soundError"`
	FusionMain               FusionModelSlotDTO     `json:"fusionMain"`
	FusionWorkers            []FusionModelSlotDTO   `json:"fusionWorkers"`
	FusionLights             []FusionModelSlotDTO   `json:"fusionLights"`
	FusionGroups             []FusionGroupSpecDTO   `json:"fusionGroups"`
	FusionRoleBindings       []FusionRoleBindingDTO `json:"fusionRoleBindings"`
	FusionPreference         int                    `json:"fusionPreference"`
	FusionMaxSeconds         int                    `json:"fusionMaxSeconds"`
	FusionMaxSecondsAdaptive bool                   `json:"fusionMaxSecondsAdaptive"`
	FusionMinSteps           int                    `json:"fusionMinSteps"`
	FusionMinStepsAdaptive   bool                   `json:"fusionMinStepsAdaptive"`
	FusionMaxSteps           int                    `json:"fusionMaxSteps"`
	FusionMaxStepsAdaptive   bool                   `json:"fusionMaxStepsAdaptive"`
	AnswerLanguage           string                 `json:"answerLanguage"`
	ThinkingLanguage         string                 `json:"thinkingLanguage"`
	GlobalAgentsMd           string                 `json:"globalAgentsMd"`
	ProjectAgentsMd          map[string]string      `json:"projectAgentsMd,omitempty"`
	AAFEnabled               bool                   `json:"aafEnabled"`
	AAFMode                  string                 `json:"aafMode"`
	AAFPath                  string                 `json:"aafPath"`
	FFmpegPath               string                 `json:"ffmpegPath,omitempty"`
	StorageMaxGiB            int                    `json:"storageMaxGiB"`
	StorageAlertAt           int                    `json:"storageAlertAt"`
	StorageFullPolicy        string                 `json:"storageFullPolicy"`
	StorageShares            StorageSharesDTO       `json:"storageShares"`
	CleanTempCache           bool                   `json:"cleanTempCache"`
	CleanRebuildableIndex    bool                   `json:"cleanRebuildableIndex"`
	HiddenModels             []string               `json:"hiddenModels"`
	ModelEfforts             map[string]string      `json:"modelEfforts,omitempty"`
	DisabledModelEfforts     map[string][]string    `json:"disabledModelEfforts,omitempty"`
	Connections              []LocalExtensionDTO    `json:"connections,omitempty"`
	SessionOrder             []string               `json:"sessionOrder,omitempty"`
	Coding                   *CodingPrefsDTO        `json:"coding,omitempty"`
	Shortcuts                []ShortcutBindingDTO   `json:"shortcuts"`
}

// desktopSectionDoc is the on-disk JSON envelope stored under settings.json["desktop"].
// desktopSectionDoc 是持久化在 settings.json 的 "desktop" 分区下的强类型磁盘文档。
type desktopSectionDoc struct {
	Appearance desktopAppearanceOnly `json:"appearance"`
	Prefs      DesktopPrefsDTO       `json:"prefs"`
	Window     *WindowBoundsDTO      `json:"window,omitempty"`
}

// desktopAppearanceOnly stores exclusively desktop-specific visual fields (core fields live in core.Settings.Interface).
// desktopAppearanceOnly 仅保存桌面专属视觉偏好，避免与 core.Settings.Interface 的 6 个共享字段重复。
type desktopAppearanceOnly struct {
	PanelDensity      float64 `json:"panelDensity"`
	BackgroundImage   string  `json:"backgroundImage,omitempty"`
	BackgroundOpacity float64 `json:"backgroundOpacity"`
	BackgroundBlur    int     `json:"backgroundBlur"`
	WorkspaceMode     string  `json:"workspaceMode"`
	AccentMode        string  `json:"accentMode"`
	ReducedMotion     bool    `json:"reducedMotion"`
	LeftWidth         int     `json:"leftWidth"`
	RightWidth        int     `json:"rightWidth"`
	RightOpen         *bool   `json:"rightOpen,omitempty"`
}

// LocaleEntryDTO is one key/value pair inside a SurfaceDesktop localization bundle.
// LocaleEntryDTO 表示 SurfaceDesktop 本地化词表中的单条键值项。
type LocaleEntryDTO struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// LocaleBundleDTO delivers the active desktop catalog from Go core/locale to React.
// LocaleBundleDTO 将 Go core/locale（SurfaceDesktop=1）的当前词表下发给前端。
type LocaleBundleDTO struct {
	Language     string           `json:"language"`
	BaseLanguage string           `json:"baseLanguage"`
	Entries      []LocaleEntryDTO `json:"entries"`
}

// WallpaperDTO reports the AssetHandler URL and byte size of an imported wallpaper image.
// WallpaperDTO 返回已导入自定义壁纸的 AssetHandler 访问路径与字节大小。
type WallpaperDTO struct {
	URL   string `json:"url"`
	Bytes int64  `json:"bytes"`
}

// StorageStatsDTO summarizes real disk usage under DataLocal for Settings -> Storage.
// StorageStatsDTO 汇总 DataLocal 下各类本地数据的真实磁盘占用（单位 MiB）。
type StorageStatsDTO struct {
	MaxGiB     int     `json:"maxGiB"`
	HistoryMiB float64 `json:"historyMiB"`
	DumpMiB    float64 `json:"dumpMiB"`
	CacheMiB   float64 `json:"cacheMiB"`
	IndexMiB   float64 `json:"indexMiB"`
	TotalMiB   float64 `json:"totalMiB"`
}

// UpdateStatusDTO reports current and latest version metadata for the reserved online update checker.
// UpdateStatusDTO 返回在线更新检查结果与预留的版本发布地址元数据。
type UpdateStatusDTO struct {
	Available      bool   `json:"available"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	ReleaseURL     string `json:"releaseUrl,omitempty"`
	Notes          string `json:"notes,omitempty"`
	CheckedAt      int64  `json:"checkedAt"`
}

// LocalExtensionDTO describes one read-only discovered local Skill or MCP server on this machine.
// LocalExtensionDTO 描述从本机只读扫描发现的本地 Skill 或 MCP 服务元数据（绝不读取任何密钥字段）。
type LocalExtensionDTO struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Official    bool   `json:"official"`
	Command     string `json:"command,omitempty"`
}

// InstallSkillReq carries the metadata and SKILL.md body for installing a Skill Market entry into DataLocal/cache/skill.
// InstallSkillReq 承载从技能商店一键安装到 DataLocal/cache/skill 的技能标识、描述与 SKILL.md 正文。
type InstallSkillReq struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Registry    string `json:"registry,omitempty"`
	Official    bool   `json:"official"`
	Content     string `json:"content"`
}

// OnlineSkillDTO represents one live skill entry discovered from a public GitHub skill repository.
// OnlineSkillDTO 表示从公开 GitHub 技能仓库在线拉取的单条技能清单元数据。
type OnlineSkillDTO struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Registry    string   `json:"registry"`
	Category    string   `json:"category"`
	Path        string   `json:"path"`
	RawURL      string   `json:"rawUrl"`
	RepoURL     string   `json:"repoUrl"`
	Official    bool     `json:"official"`
	Tags        []string `json:"tags"`
}

// BootstrapDTO hydrates initial application configuration, active locale bundle, and metadata in 1 cold-start RPC.
// BootstrapDTO 在冷启动时单次聚合返回界面偏好、运行偏好、本地化词表、数据根目录与版本信息。
type BootstrapDTO struct {
	Interface          DesktopInterfaceDTO `json:"interface"`
	Prefs              DesktopPrefsDTO     `json:"prefs"`
	Locale             LocaleBundleDTO     `json:"locale"`
	AvailableLanguages []string            `json:"availableLanguages"`
	DataLocalDir       string              `json:"dataLocalDir"`
	Version            string              `json:"version"`
	WindowMaximized    bool                `json:"windowMaximized,omitempty"`
	SettingsCorrupt    bool                `json:"settingsCorrupt,omitempty"`
	SettingsError      string              `json:"settingsError,omitempty"`
	SettingsBackupPath string              `json:"settingsBackupPath,omitempty"`
}

//endregion -----------------------------------------------------------------
// region Settings Service --------------------------------------------------

// Settings manages desktop appearance, runtime preferences, core/locale catalogs, wallpapers, and storage stats.
// Settings 管理桌面外观、运行时偏好、core/locale 词表下发、壁纸导入与本地磁盘占用统计。
type Settings struct {
	local       *core.DataLocal
	router      *locale.Router
	version     string
	onAAFConfig func(enabled bool, mode, customPath string)
	homeDirFunc func() (string, error)
	httpClient  *provider.HTTPClient
	secretBox   *provider.SecretBox
	delegate    WindowDelegate
	onlineCache map[string][]OnlineSkillDTO
	onlineAt    map[string]time.Time
	pickedFiles map[string]bool

	mu sync.Mutex
}

// NewSettings constructs a Settings service bound to local and router.
// NewSettings 构造绑定 DataLocal 与多语言路由器的 Settings 服务实例。
func NewSettings(
	local *core.DataLocal,
	router *locale.Router,
	version string,
	onAAFConfig func(enabled bool, mode, customPath string),
) *Settings {
	return &Settings{
		local:       local,
		router:      router,
		version:     version,
		onAAFConfig: onAAFConfig,
		homeDirFunc: os.UserHomeDir,
		onlineCache: make(map[string][]OnlineSkillDTO),
		onlineAt:    make(map[string]time.Time),
		pickedFiles: make(map[string]bool),
	}
}

// setHTTPClient attaches a proxy-aware HTTP client for live GitHub extension catalog fetches (package-internal).
// setHTTPClient 注入支持系统代理的 HTTP 客户端，用于在线拉取 GitHub 技能仓库清单（仅包内调用，绝不暴露给 Wails JS）。
func (s *Settings) setHTTPClient(cli *provider.HTTPClient) {
	s.mu.Lock()
	s.httpClient = cli
	s.mu.Unlock()
}

// setSecretBox attaches the local SecretBox for encrypting custom MCP server env/headers in auth/mcp.json.
// setSecretBox 注入本机 SecretBox 实例，用于加密存储自定义 MCP 服务器的敏感环境变量与请求头（包内专用）。
func (s *Settings) setSecretBox(box *provider.SecretBox) {
	s.mu.Lock()
	s.secretBox = box
	s.mu.Unlock()
}

// setWindowDelegate attaches the OS WindowDelegate for native media-import confirmation dialogs (package-internal).
// setWindowDelegate 注入操作系统窗口委托以在手填外部图片路径时弹出原生确认弹窗（仅包内调用）。
func (s *Settings) setWindowDelegate(del WindowDelegate) {
	s.mu.Lock()
	s.delegate = del
	s.mu.Unlock()
}

// confirmExternalFile prompts the user via OS native confirmation dialog to authorize importing an unpicked file path.
// confirmExternalFile 在未通过系统原生文件选框授权时弹出原生确认框征询用户确认，无头或取消时严格 Fail-Closed。
func (s *Settings) confirmExternalFile(ctx context.Context, absPath string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	del := s.delegate
	s.mu.Unlock()
	if del == nil {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_workspace"))
	}
	title := formatLocalizedString(s.router, "desktop.confirm.import_media_title")
	body := formatLocalizedString(s.router, "desktop.confirm.import_media_body", locale.NewArg("path", absPath))
	ok, err := del.ConfirmAction(ctx, title, body)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.confirm_unavailable"))
	}
	if !ok {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.action_cancelled"))
	}
	return nil
}

// allowPickedFile records a file path explicitly chosen by the user via the OS native file dialog for wallpaper/avatar import.
// allowPickedFile 记录用户通过系统原生文件对话框显式选中的文件路径，仅允许白名单路径导入壁纸或头像。
func (s *Settings) allowPickedFile(absPath string) {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || clean == "." {
		return
	}
	s.mu.Lock()
	if s.pickedFiles == nil {
		s.pickedFiles = make(map[string]bool)
	}
	s.pickedFiles[strings.ToLower(clean)] = true
	s.mu.Unlock()
}

// isPickedFile reports whether absPath was explicitly authorized by a native OS file picker dialog.
// isPickedFile 判断目标文件路径是否已由原生系统文件对话框显式授权。
func (s *Settings) isPickedFile(absPath string) bool {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || clean == "." {
		return false
	}
	s.mu.Lock()
	ok := s.pickedFiles[strings.ToLower(clean)]
	s.mu.Unlock()
	return ok
}

// Bootstrap loads normalized desktop settings, runtime preferences, and the active locale catalog in one call.
// If settings.json is corrupt, it creates a SHA-256 deduplicated backup, falls back to safe defaults, and flags SettingsCorrupt so the UI can show recovery actions.
// Bootstrap 一次性加载界面偏好、运行偏好与当前语言词表；若 settings.json 损坏则先去重备份并返回损坏告警标志与安全默认配置，引导前端提供恢复操作。
func (s *Settings) Bootstrap() (BootstrapDTO, error) {
	corrupt, corruptDetail, backupPath := core.InspectSettingsCorruption(s.local.SettingsFile())
	var iface DesktopInterfaceDTO
	var prefs DesktopPrefsDTO
	if corrupt {
		iface = DefaultDesktopInterface()
		prefs = DefaultDesktopPrefs()
	} else {
		var err error
		iface, err = s.Interface()
		if err != nil {
			if errors.Is(err, core.ErrInvalidSettings) {
				corrupt = true
				corruptDetail = err.Error()
				backupPath = core.BackupCorruptSettings(s.local.SettingsFile())
				iface = DefaultDesktopInterface()
			} else {
				return BootstrapDTO{}, err
			}
		}
		if corrupt {
			prefs = DefaultDesktopPrefs()
		} else {
			prefs, err = s.RuntimePrefs()
			if err != nil {
				if errors.Is(err, core.ErrInvalidSettings) {
					corrupt = true
					corruptDetail = err.Error()
					backupPath = core.BackupCorruptSettings(s.local.SettingsFile())
					prefs = DefaultDesktopPrefs()
				} else {
					return BootstrapDTO{}, err
				}
			}
		}
	}
	bundle, err := s.LocaleBundle(iface.Language)
	if err != nil {
		return BootstrapDTO{}, err
	}
	winBounds := DefaultWindowBounds()
	if !corrupt {
		winBounds = WindowBounds(s)
	}
	return BootstrapDTO{
		Interface:          iface,
		Prefs:              prefs,
		Locale:             bundle,
		AvailableLanguages: s.router.Languages(locale.SurfaceDesktop),
		DataLocalDir:       s.local.Root(),
		Version:            s.version,
		WindowMaximized:    winBounds.Maximized,
		SettingsCorrupt:    corrupt,
		SettingsError:      corruptDetail,
		SettingsBackupPath: backupPath,
	}, nil
}

// ResetCorruptSettings backs up any existing settings.json (SHA-256 deduplicated), replaces it with clean defaults, and returns a fresh BootstrapDTO.
// ResetCorruptSettings 对当前损坏的 settings.json 执行 SHA-256 去重备份后重建干净默认配置，并返回全新的 BootstrapDTO 供前端重载。
func (s *Settings) ResetCorruptSettings() (BootstrapDTO, error) {
	s.mu.Lock()
	settingsPath := s.local.SettingsFile()
	_ = core.BackupCorruptSettings(settingsPath)
	_ = os.Remove(settingsPath)
	if _, err := s.saveInterfaceLocked(DefaultDesktopInterface()); err != nil {
		s.mu.Unlock()
		return BootstrapDTO{}, err
	}
	sec := desktopSectionDoc{
		Appearance: defaultDesktopAppearanceOnly(),
		Prefs:      DefaultDesktopPrefs(),
	}
	if err := core.SaveSettingsSection(settingsPath, DesktopSettingsSectionKey, sec); err != nil {
		s.mu.Unlock()
		return BootstrapDTO{}, err
	}
	s.mu.Unlock()
	return s.Bootstrap()
}

// LocaleBundle returns the full SurfaceDesktop catalog for lang (falling back to en-US).
// LocaleBundle 返回指定语言（缺省回退 en-US）的完整 SurfaceDesktop 词表集合。
func (s *Settings) LocaleBundle(lang string) (LocaleBundleDTO, error) {
	resolved := s.router.SetLanguage(lang)
	catalog := s.router.Catalog(locale.SurfaceDesktop, resolved)
	keys := make([]string, 0, len(catalog))
	for k := range catalog {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]LocaleEntryDTO, 0, len(keys))
	for _, k := range keys {
		entries = append(entries, LocaleEntryDTO{
			Key:   k,
			Value: catalog[k],
		})
	}
	return LocaleBundleDTO{
		Language:     resolved,
		BaseLanguage: locale.BaseLanguage,
		Entries:      entries,
	}, nil
}

// Interface loads the merged core + desktop appearance settings with strict clamping applied.
// Interface 读取并合并内核基础设置与桌面专属外观配置（强制执行边界裁剪）。
func (s *Settings) Interface() (DesktopInterfaceDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadInterfaceLocked()
}

// UpdateInterface applies a partial patch, syncs core.Settings + settings.json["desktop"], and updates locale.Router.
// UpdateInterface 合并局部外观修改，同步原子落盘至 core.Settings 与桌面分区，并实时切换 locale.Router 语言。
func (s *Settings) UpdateInterface(patch InterfacePatchDTO) (DesktopInterfaceDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cur, err := s.loadInterfaceLocked()
	if err != nil {
		return DesktopInterfaceDTO{}, err
	}
	if patch.Language != nil {
		cur.Language = *patch.Language
	}
	if patch.Theme != nil {
		cur.Theme = *patch.Theme
	}
	if patch.PanelDensity != nil {
		cur.PanelDensity = *patch.PanelDensity
	}
	if patch.BackgroundImage != nil {
		cur.BackgroundImage = *patch.BackgroundImage
	}
	if patch.BackgroundOpacity != nil {
		cur.BackgroundOpacity = *patch.BackgroundOpacity
	}
	if patch.BackgroundBlur != nil {
		cur.BackgroundBlur = *patch.BackgroundBlur
	}
	if patch.FontFamily != nil {
		cur.FontFamily = *patch.FontFamily
	}
	if patch.MonoFontFamily != nil {
		cur.MonoFontFamily = *patch.MonoFontFamily
	}
	if patch.FontSize != nil {
		cur.FontSize = *patch.FontSize
	}
	if patch.Zoom != nil {
		cur.Zoom = *patch.Zoom
	}
	if patch.WorkspaceMode != nil {
		cur.WorkspaceMode = *patch.WorkspaceMode
	}
	if patch.AccentMode != nil {
		cur.AccentMode = *patch.AccentMode
	}
	if patch.ReducedMotion != nil {
		cur.ReducedMotion = *patch.ReducedMotion
	}
	if patch.LeftWidth != nil {
		cur.LeftWidth = *patch.LeftWidth
	}
	if patch.RightWidth != nil {
		cur.RightWidth = *patch.RightWidth
	}
	if patch.RightOpen != nil {
		cur.RightOpen = *patch.RightOpen
	}

	return s.saveInterfaceLocked(cur)
}

// WindowBounds returns the last saved window bounds (or default 1440x900 centered bounds when unset).
// WindowBounds 读取上次保存的主窗口位置、尺寸与最大化状态（未记录时返回默认 1440x900 居中配置）。
// WindowBounds loads the persisted main window geometry (package-level helper, never exposed to Wails JS).
// WindowBounds 读取已持久化的主窗口几何坐标（包级内部函数，绝不绑定到前端 Wails JS）。
func WindowBounds(s *Settings) WindowBoundsDTO {
	if s == nil {
		return DefaultWindowBounds()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sec, err := s.loadSectionLocked()
	if err != nil || sec.Window == nil {
		return DefaultWindowBounds()
	}
	return normalizeWindowBounds(*sec.Window)
}

// SaveWindowBounds atomically persists the main window's restored position, size, and maximized flag into settings.json["desktop"]["window"].
// SaveWindowBounds 将主窗口还原几何坐标与最大化标记原子落盘至 settings.json 的桌面分区（包级函数，不暴露给前端 JS）。
func SaveWindowBounds(s *Settings, bounds WindowBoundsDTO) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sec, err := s.loadSectionLocked()
	if err != nil {
		sec = desktopSectionDoc{
			Appearance: defaultDesktopAppearanceOnly(),
			Prefs:      DefaultDesktopPrefs(),
		}
	}
	norm := normalizeWindowBounds(bounds)
	sec.Window = &norm
	return core.SaveSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, sec)
}

// ResetInterface restores canonical defaults for both shared core interface fields and desktop-only appearance fields.
// ResetInterface 将内核共享界面参数与桌面专属外观参数全部恢复为标准默认值。
func (s *Settings) ResetInterface() (DesktopInterfaceDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveInterfaceLocked(DefaultDesktopInterface())
}

// RuntimePrefs returns persisted desktop runtime preferences merged with canonical defaults.
// RuntimePrefs 读取桌面运行时偏好并与默认配置合并返回。
func (s *Settings) RuntimePrefs() (DesktopPrefsDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sec, err := s.loadSectionLocked()
	if err != nil {
		return DesktopPrefsDTO{}, err
	}
	return normalizeDesktopPrefs(sec.Prefs), nil
}

// UpdateRuntimePrefs persists desktop runtime preferences (including pre-defined Phase 7 Fusion contracts) atomically.
// UpdateRuntimePrefs 原子保存桌面运行时偏好（含预定义的 Phase 7 Fusion 分组与身份契约）并同步触发 AAF 配置回调。
func (s *Settings) UpdateRuntimePrefs(next DesktopPrefsDTO) (DesktopPrefsDTO, error) {
	s.mu.Lock()
	sec, err := s.loadSectionLocked()
	if err != nil {
		s.mu.Unlock()
		return DesktopPrefsDTO{}, err
	}
	prev := normalizeDesktopPrefs(sec.Prefs)
	norm := normalizeDesktopPrefs(next)
	aafChanged := prev.AAFEnabled != norm.AAFEnabled || prev.AAFMode != norm.AAFMode || prev.AAFPath != norm.AAFPath
	sec.Prefs = norm
	if err := core.SaveSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, sec); err != nil {
		s.mu.Unlock()
		return DesktopPrefsDTO{}, err
	}
	// Sync shared default turn preferences into core.Settings so CLI & Session runtime stay consistent.
	if coreSet, loadErr := core.LoadSettings(s.local.SettingsFile()); loadErr == nil {
		coreSet.Defaults.ModelID = norm.DefaultModel
		coreSet.Defaults.Effort = norm.DefaultEffort
		coreSet.Defaults.PermissionMode = norm.DefaultPermission
		_ = core.SaveSettings(s.local.SettingsFile(), coreSet)
	}
	cb := s.onAAFConfig
	s.mu.Unlock()

	if cb != nil && aafChanged {
		cb(norm.AAFEnabled, norm.AAFMode, norm.AAFPath)
	}
	return norm, nil
}

// SaveAAFPrefs persists AAF companion preferences directly to settings.json["desktop"] without re-invoking onAAFConfig.
// SaveAAFPrefs 将外部 AAF 伴侣配置直接原子落盘至 settings.json["desktop"]（包级函数，绝不暴露给前端 JS）。
func SaveAAFPrefs(s *Settings, enabled bool, mode, customPath string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sec, err := s.loadSectionLocked()
	if err != nil {
		return err
	}
	normMode := "auto"
	if strings.EqualFold(strings.TrimSpace(mode), "custom") {
		normMode = "custom"
	}
	sec.Prefs.AAFEnabled = enabled
	sec.Prefs.AAFMode = normMode
	sec.Prefs.AAFPath = strings.TrimSpace(customPath)
	sec.Prefs = normalizeDesktopPrefs(sec.Prefs)
	return core.SaveSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, sec)
}

// ImportWallpaper validates and copies a user-selected image into <DataRoot>/cache/wallpaper/ and returns its AssetHandler URL.
// ImportWallpaper 校验原生文件框授权（未选框时弹原生确认框）、图片格式与 16 MiB 上限后拷贝至本机壁纸缓存目录，并返回 AssetHandler 零拷贝访问 URL。
func (s *Settings) ImportWallpaper(ctx context.Context, sourcePath string) (WallpaperDTO, error) {
	trimmed := strings.TrimSpace(sourcePath)
	if trimmed == "" {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}
	absPath, absErr := filepath.Abs(trimmed)
	if absErr != nil {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}
	absPath = filepath.Clean(absPath)
	if !s.isPickedFile(trimmed) && !s.isPickedFile(absPath) {
		if err := s.confirmExternalFile(ctx, absPath); err != nil {
			return WallpaperDTO{}, err
		}
		s.allowPickedFile(absPath)
	}
	trimmed = absPath
	ext := strings.ToLower(filepath.Ext(trimmed))
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" && ext != ".gif" {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}
	info, err := os.Stat(trimmed)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > MaxWallpaperBytes {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}

	src, err := os.Open(trimmed)
	if err != nil {
		return WallpaperDTO{}, fmt.Errorf("open wallpaper: %w", err)
	}
	defer src.Close()

	data, err := io.ReadAll(io.LimitReader(src, MaxWallpaperBytes+1))
	if err != nil || int64(len(data)) > MaxWallpaperBytes {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}

	sum := sha256.Sum256(data)
	filename := "wp-" + hex.EncodeToString(sum[:8]) + ext
	wpDir := s.local.CacheWallpaperDir()
	if err := os.MkdirAll(wpDir, 0o700); err != nil {
		return WallpaperDTO{}, fmt.Errorf("create wallpaper cache dir: %w", err)
	}
	dstPath := filepath.Join(wpDir, filename)
	if err := os.WriteFile(dstPath, data, 0o600); err != nil {
		return WallpaperDTO{}, fmt.Errorf("write cached wallpaper: %w", err)
	}

	wpURL := "/wallpaper/" + filename
	if _, err := s.UpdateInterface(InterfacePatchDTO{BackgroundImage: &wpURL}); err != nil {
		return WallpaperDTO{}, err
	}
	return WallpaperDTO{URL: wpURL, Bytes: int64(len(data))}, nil
}

// ClearWallpaper removes the active background wallpaper path from desktop appearance settings.
// ClearWallpaper 清空当前自定义底图配置。
func (s *Settings) ClearWallpaper() (DesktopInterfaceDTO, error) {
	empty := ""
	return s.UpdateInterface(InterfacePatchDTO{BackgroundImage: &empty})
}

// ImportAvatar validates and copies a user-selected avatar image or GIF into <DataRoot>/cache/avatar/ and saves its URL.
// ImportAvatar 校验原生文件框授权（未选框时弹原生确认框）、头像图片格式与 16 MiB 上限后拷贝至本机缓存目录，并持久化 /avatar/* 零拷贝路径。
func (s *Settings) ImportAvatar(ctx context.Context, sourcePath string) (WallpaperDTO, error) {
	trimmed := strings.TrimSpace(sourcePath)
	if trimmed == "" {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}
	absPath, absErr := filepath.Abs(trimmed)
	if absErr != nil {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}
	absPath = filepath.Clean(absPath)
	if !s.isPickedFile(trimmed) && !s.isPickedFile(absPath) {
		if err := s.confirmExternalFile(ctx, absPath); err != nil {
			return WallpaperDTO{}, err
		}
		s.allowPickedFile(absPath)
	}
	trimmed = absPath
	ext := strings.ToLower(filepath.Ext(trimmed))
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" && ext != ".gif" {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}
	info, err := os.Stat(trimmed)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > MaxWallpaperBytes {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}

	src, err := os.Open(trimmed)
	if err != nil {
		return WallpaperDTO{}, fmt.Errorf("open avatar: %w", err)
	}
	defer src.Close()

	data, err := io.ReadAll(io.LimitReader(src, MaxWallpaperBytes+1))
	if err != nil || int64(len(data)) > MaxWallpaperBytes {
		return WallpaperDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.wallpaper_invalid"))
	}

	sum := sha256.Sum256(data)
	filename := "av-" + hex.EncodeToString(sum[:8]) + ext
	avDir := s.local.CacheAvatarDir()
	if err := os.MkdirAll(avDir, 0o700); err != nil {
		return WallpaperDTO{}, fmt.Errorf("create avatar cache dir: %w", err)
	}
	dstPath := filepath.Join(avDir, filename)
	if err := os.WriteFile(dstPath, data, 0o600); err != nil {
		return WallpaperDTO{}, fmt.Errorf("write cached avatar: %w", err)
	}

	avURL := "/avatar/" + filename
	prefs, err := s.RuntimePrefs()
	if err != nil {
		return WallpaperDTO{}, err
	}
	prefs.DefaultAgentAvatar = avURL
	if _, err := s.UpdateRuntimePrefs(prefs); err != nil {
		return WallpaperDTO{}, err
	}
	return WallpaperDTO{URL: avURL, Bytes: int64(len(data))}, nil
}

// CheckForUpdates returns the version check snapshot reserved for online auto-update integration.
// CheckForUpdates 为后续在线更新体系预留版本检查接口，当前返回本机版本与官方发布页地址。
func (s *Settings) CheckForUpdates() (UpdateStatusDTO, error) {
	ver := strings.TrimSpace(s.version)
	if ver == "" {
		ver = "0.1.0-alpha"
	}
	return UpdateStatusDTO{
		Available:      false,
		CurrentVersion: ver,
		LatestVersion:  ver,
		ReleaseURL:     "https://github.com/WittyRyuji/WittyWorkGo/releases",
		Notes:          "Online updater endpoint reserved; currently running latest local build.",
		CheckedAt:      time.Now().Unix(),
	}, nil
}

// StorageStats walks local DataLocal zones to report real disk consumption in MiB.
// StorageStats 统计 DataLocal 下各本地区域的真实磁盘空间占用（单位 MiB）。
func (s *Settings) StorageStats() (StorageStatsDTO, error) {
	prefs, err := s.RuntimePrefs()
	if err != nil {
		return StorageStatsDTO{}, err
	}

	sessionBytes := dirSizeBytes(s.local.SessionRootDir())
	// Count SQLite index DBs (including session/index.db and per-session session_self.db plus WAL/SHM) strictly once.
	indexBytes := dirMatchingBytes(s.local.SessionRootDir(), ".db") +
		dirMatchingBytes(s.local.SessionRootDir(), ".db-wal") +
		dirMatchingBytes(s.local.SessionRootDir(), ".db-shm")
	historyBytes := maxInt64(sessionBytes-indexBytes, 0)
	dumpBytes := dirSizeBytes(s.local.LogDir()) + dirSizeBytes(s.local.MemoryRootDir())
	cacheBytes := dirSizeBytes(s.local.CacheDir())

	toMiB := func(b int64) float64 {
		return float64(int64((float64(b)/(1024*1024))*100+0.5)) / 100
	}
	out := StorageStatsDTO{
		MaxGiB:     prefs.StorageMaxGiB,
		HistoryMiB: toMiB(historyBytes),
		DumpMiB:    toMiB(dumpBytes),
		CacheMiB:   toMiB(cacheBytes),
		IndexMiB:   toMiB(indexBytes),
	}
	out.TotalMiB = toMiB(historyBytes + dumpBytes + cacheBytes + indexBytes)
	return out, nil
}

// DiscoverLocalExtensions performs a read-only scan of standard local Skill and MCP directories across installed clients.
// DiscoverLocalExtensions 只读扫描本机 DataLocal 及常见 AI 客户端目录中已安装的 Skills 与 MCP 服务清单（不泄露密钥）。
func (s *Settings) DiscoverLocalExtensions() ([]LocalExtensionDTO, error) {
	homeFn := s.homeDirFunc
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	homeDir, _ := homeFn()
	seen := make(map[string]struct{})
	out := make([]LocalExtensionDTO, 0, 16)

	addUnique := func(item LocalExtensionDTO) {
		key := item.Kind + ":" + strings.ToLower(strings.TrimSpace(item.Name))
		if _, dup := seen[key]; dup || strings.TrimSpace(item.Name) == "" {
			return
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}

	type skillRoot struct {
		dir   string
		label string
	}
	roots := []skillRoot{
		{dir: s.local.CacheSkillDir(), label: "DataLocal\\cache\\skill"},
	}
	if homeDir != "" {
		roots = append(roots,
			skillRoot{dir: filepath.Join(homeDir, ".agents", "skills"), label: "~/.agents/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".codex", "skills"), label: "~/.codex/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".claude", "skills"), label: "~/.claude/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".gemini", "antigravity", "skills"), label: "~/.gemini/antigravity/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".cursor", "skills"), label: "~/.cursor/skills"},
		)
	}

	for _, r := range roots {
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			skillMD := filepath.Join(r.dir, ent.Name(), "SKILL.md")
			name, desc, isOfficial, ok := parseSkillFrontmatter(skillMD, ent.Name())
			if !ok {
				continue
			}
			addUnique(LocalExtensionDTO{
				ID:          "local-skill-" + sanitizeExtID(name),
				Kind:        "skill",
				Name:        name,
				Source:      filepath.Join(r.label, ent.Name()),
				Description: desc,
				Enabled:     true,
				Official:    isOfficial,
			})
		}
	}

	// Read-only MCP server metadata discovery (server names & executable commands only; never reads env/secret maps).
	mcpConfigs := []struct {
		path  string
		label string
	}{
		{path: filepath.Join(s.local.Root(), "mcp", "servers.json"), label: "DataLocal\\mcp\\servers.json"},
	}
	if homeDir != "" {
		mcpConfigs = append(mcpConfigs,
			struct {
				path  string
				label string
			}{path: filepath.Join(homeDir, ".cursor", "mcp.json"), label: "~/.cursor/mcp.json"},
			struct {
				path  string
				label string
			}{path: filepath.Join(homeDir, ".claude.json"), label: "~/.claude.json"},
		)
	}
	for _, cfg := range mcpConfigs {
		for _, srv := range readMCPConfigNames(cfg.path, cfg.label) {
			addUnique(srv)
		}
	}

	if homeDir != "" {
		agyMCPDir := filepath.Join(homeDir, ".gemini", "antigravity", "mcp")
		if entries, err := os.ReadDir(agyMCPDir); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				addUnique(LocalExtensionDTO{
					ID:          "local-mcp-" + sanitizeExtID(ent.Name()),
					Kind:        "mcp",
					Name:        ent.Name(),
					Source:      "~/.gemini/antigravity/mcp/" + ent.Name(),
					Description: "Discovered local MCP server schema from Antigravity",
					Enabled:     true,
					Official:    false,
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Official != out[j].Official {
			return out[i].Official
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// InstallMarketSkill installs a Skill Market entry directly into DataLocal/cache/skill/<slug>/SKILL.md and returns its extension descriptor.
// InstallMarketSkill 将技能商店条目直接安装到 DataLocal/cache/skill/<slug>/SKILL.md（严格遵守六大顶层目录规范）并返回本地扩展元数据。
func (s *Settings) InstallMarketSkill(req InstallSkillReq) (LocalExtensionDTO, error) {
	if s.local == nil {
		return LocalExtensionDTO{}, fmt.Errorf("data local root is not configured")
	}
	slug := sanitizeExtID(req.Slug)
	if slug == "" || slug == "ext" {
		slug = sanitizeExtID(req.Name)
	}
	if slug == "" || strings.Contains(slug, "..") {
		return LocalExtensionDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.skill_invalid_slug"))
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = slug
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = "Installed from WittyWorkGo Skill Market"
	}
	skillsRoot := s.local.CacheSkillDir()
	targetDir := filepath.Join(skillsRoot, slug)
	relCheck, err := filepath.Rel(skillsRoot, targetDir)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return LocalExtensionDTO{}, fmt.Errorf("invalid skill install path")
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return LocalExtensionDTO{}, err
	}
	body := strings.TrimSpace(req.Content)
	reg := strings.TrimSpace(req.Registry)
	if !strings.HasPrefix(body, "---") {
		safeName := strings.ReplaceAll(name, "\n", " ")
		safeDesc := strings.ReplaceAll(desc, "\n", " ")
		officialFlag := "false"
		if req.Official {
			officialFlag = "true"
		}
		regLine := ""
		if reg != "" {
			regLine = fmt.Sprintf("registry: %s\n", strings.ReplaceAll(reg, "\n", " "))
		}
		body = fmt.Sprintf("---\nname: %s\ndescription: %s\nofficial: %s\n%s---\n\n# %s\n\n%s\n", safeName, safeDesc, officialFlag, regLine, safeName, body)
	}
	skillFile := filepath.Join(targetDir, "SKILL.md")
	if err := os.WriteFile(skillFile, []byte(body), 0o644); err != nil {
		return LocalExtensionDTO{}, err
	}
	src := strings.TrimSpace(req.Source)
	if src == "" {
		src = "DataLocal\\cache\\skill\\" + slug
	}
	return LocalExtensionDTO{
		ID:          "local-skill-" + slug,
		Kind:        "skill",
		Name:        name,
		Source:      src,
		Description: desc,
		Enabled:     true,
		Official:    req.Official,
	}, nil
}

// FetchOnlineSkills lists all SKILL.md entries from a public GitHub repository (owner/repo) via the Git Trees API.
// FetchOnlineSkills 通过 GitHub Git Trees 接口在线拉取公开仓库（owner/repo）下的全部 SKILL.md 技能清单并带短时缓存。
func (s *Settings) FetchOnlineSkills(ctx context.Context, repo string) ([]OnlineSkillDTO, error) {
	cleanRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if cached, ok := s.onlineCache[cleanRepo]; ok && time.Since(s.onlineAt[cleanRepo]) < 10*time.Minute {
		out := append([]OnlineSkillDTO(nil), cached...)
		s.mu.Unlock()
		return out, nil
	}
	httpCli := s.httpClient
	s.mu.Unlock()

	if strings.TrimSpace(os.Getenv("WITTYCODE_OFFLINE")) == "1" {
		return []OnlineSkillDTO{}, nil
	}
	if httpCli == nil {
		httpCli = provider.NewHTTPClient(provider.HTTPConfig{})
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	headers := http.Header{
		"Accept":     {"application/vnd.github+json"},
		"User-Agent": {"WittyWorkGo-Desktop"},
	}

	branch := "main"
	var metaDoc struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := httpCli.DoJSON(reqCtx, "github", http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s", cleanRepo), headers, nil, &metaDoc); err == nil {
		if strings.TrimSpace(metaDoc.DefaultBranch) != "" {
			branch = strings.TrimSpace(metaDoc.DefaultBranch)
		}
	}

	treeURL := fmt.Sprintf("https://api.github.com/repos/%s/git/trees/%s?recursive=1", cleanRepo, url.PathEscape(branch))
	var treeDoc struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"tree"`
	}
	if err := httpCli.DoJSON(reqCtx, "github", http.MethodGet, treeURL, headers, nil, &treeDoc); err != nil {
		return nil, fmt.Errorf("fetch github skill catalog %s: %w", cleanRepo, err)
	}

	seen := make(map[string]struct{})
	items := make([]OnlineSkillDTO, 0, 64)
	for _, node := range treeDoc.Tree {
		if node.Type != "blob" {
			continue
		}
		if !strings.EqualFold(filepath.Base(node.Path), "SKILL.md") {
			continue
		}
		dir := filepath.ToSlash(filepath.Dir(node.Path))
		if dir == "." || dir == "" {
			continue
		}
		parts := strings.Split(dir, "/")
		rawSlug := parts[len(parts)-1]
		slug := sanitizeExtID(rawSlug)
		if slug == "" || slug == "ext" {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}

		cat := inferSkillCategory(dir, slug)
		tags := []string{cleanRepo}
		if len(parts) >= 2 && parts[len(parts)-2] != "skills" {
			tags = append(tags, parts[len(parts)-2])
		}
		items = append(items, OnlineSkillDTO{
			Slug:        slug,
			Name:        humanizeSlug(rawSlug),
			Description: fmt.Sprintf("Community skill from %s (%s)", cleanRepo, node.Path),
			Registry:    cleanRepo,
			Category:    cat,
			Path:        node.Path,
			RawURL:      fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s", cleanRepo, branch, node.Path),
			RepoURL:     fmt.Sprintf("https://github.com/%s/blob/%s/%s", cleanRepo, branch, node.Path),
			Official:    false,
			Tags:        tags,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	s.mu.Lock()
	s.onlineCache[cleanRepo] = append([]OnlineSkillDTO(nil), items...)
	s.onlineAt[cleanRepo] = time.Now()
	s.mu.Unlock()
	return items, nil
}

// FetchSkillContent downloads the raw SKILL.md markdown body strictly from an allowlisted raw.githubusercontent.com URL.
// FetchSkillContent 仅从白名单域名 raw.githubusercontent.com 安全拉取目标技能的完整 SKILL.md 原文（上限 512 KiB）。
func (s *Settings) FetchSkillContent(ctx context.Context, rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "raw.githubusercontent.com") {
		return "", fmt.Errorf("skill content URL must be https://raw.githubusercontent.com/...")
	}
	if strings.TrimSpace(os.Getenv("WITTYCODE_OFFLINE")) == "1" {
		return "", formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.offline_mode"))
	}

	s.mu.Lock()
	httpCli := s.httpClient
	s.mu.Unlock()
	if httpCli == nil {
		httpCli = provider.NewHTTPClient(provider.HTTPConfig{})
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	resp, err := httpCli.DoStream(reqCtx, "github", http.MethodGet, u.String(), http.Header{"User-Agent": {"WittyWorkGo-Desktop"}}, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// UninstallMarketSkill removes a Skill Market directory strictly confined under DataLocal/cache/skill/<slug>.
// UninstallMarketSkill 安全卸载位于 DataLocal/cache/skill/<slug> 下的已安装技能目录（严格防路径逃逸）。
func (s *Settings) UninstallMarketSkill(slug string) error {
	if s.local == nil {
		return fmt.Errorf("data local root is not configured")
	}
	clean := sanitizeExtID(slug)
	if clean == "" || clean == "ext" || strings.Contains(clean, "..") {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.skill_invalid_slug"))
	}
	skillsRoot := s.local.CacheSkillDir()
	targetDir := filepath.Join(skillsRoot, clean)
	relCheck, err := filepath.Rel(skillsRoot, targetDir)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return fmt.Errorf("invalid skill uninstall path")
	}
	if err := os.RemoveAll(targetDir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// loadSectionLocked reads settings.json["desktop"] resiliently by sub-section so one corrupt field never resets sibling preferences.
// loadSectionLocked 按子区块（appearance/prefs/window）隔离读取 settings.json 的 desktop 分区，避免单字段脏数据清空整块配置。
func (s *Settings) loadSectionLocked() (desktopSectionDoc, error) {
	sec := desktopSectionDoc{
		Appearance: defaultDesktopAppearanceOnly(),
		Prefs:      DefaultDesktopPrefs(),
	}
	var rawSec map[string]json.RawMessage
	found, err := core.LoadSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, &rawSec)
	if err != nil {
		return desktopSectionDoc{}, err
	}
	if !found || len(rawSec) == 0 {
		return sec, nil
	}
	if rawApp, ok := rawSec["appearance"]; ok && len(rawApp) > 0 && string(rawApp) != "null" {
		_ = json.Unmarshal(rawApp, &sec.Appearance)
	}
	if rawPrefs, ok := rawSec["prefs"]; ok && len(rawPrefs) > 0 && string(rawPrefs) != "null" {
		if err := json.Unmarshal(rawPrefs, &sec.Prefs); err != nil {
			// Per-field fallback: preserve every valid sibling key when one field has an incompatible schema type.
			var kv map[string]json.RawMessage
			if json.Unmarshal(rawPrefs, &kv) == nil {
				for k, v := range kv {
					if single, mErr := json.Marshal(map[string]json.RawMessage{k: v}); mErr == nil {
						_ = json.Unmarshal(single, &sec.Prefs)
					}
				}
			}
		}
	}
	if rawWin, ok := rawSec["window"]; ok && len(rawWin) > 0 && string(rawWin) != "null" {
		var wb WindowBoundsDTO
		if json.Unmarshal(rawWin, &wb) == nil {
			norm := normalizeWindowBounds(wb)
			sec.Window = &norm
		}
	}
	sec.Appearance = normalizeDesktopAppearanceOnly(sec.Appearance)
	sec.Prefs = normalizeDesktopPrefs(sec.Prefs)
	return sec, nil
}

// loadInterfaceLocked merges core.Settings.Interface with desktop-only appearance parameters.
// loadInterfaceLocked 合并内核共享界面设置与桌面专属视觉参数。
func (s *Settings) loadInterfaceLocked() (DesktopInterfaceDTO, error) {
	coreSet, err := core.LoadSettings(s.local.SettingsFile())
	if err != nil {
		return DesktopInterfaceDTO{}, err
	}
	sec, err := s.loadSectionLocked()
	if err != nil {
		return DesktopInterfaceDTO{}, err
	}
	merged := DesktopInterfaceDTO{
		Language:          coreSet.Interface.Language,
		Theme:             coreSet.Interface.Theme,
		PanelDensity:      sec.Appearance.PanelDensity,
		BackgroundImage:   sec.Appearance.BackgroundImage,
		BackgroundOpacity: sec.Appearance.BackgroundOpacity,
		BackgroundBlur:    sec.Appearance.BackgroundBlur,
		FontFamily:        coreSet.Interface.FontFamily,
		MonoFontFamily:    coreSet.Interface.MonoFontFamily,
		FontSize:          coreSet.Interface.FontSize,
		Zoom:              coreSet.Interface.Zoom,
		WorkspaceMode:     sec.Appearance.WorkspaceMode,
		AccentMode:        sec.Appearance.AccentMode,
		ReducedMotion:     sec.Appearance.ReducedMotion,
		LeftWidth:         sec.Appearance.LeftWidth,
		RightWidth:        sec.Appearance.RightWidth,
		RightOpen:         boolOrDefault(sec.Appearance.RightOpen, true),
	}
	return normalizeDesktopInterface(merged), nil
}

// saveInterfaceLocked splits and saves merged appearance settings into core.Settings and settings.json["desktop"].
// saveInterfaceLocked 将合并外观设置拆分原子写回 core.Settings 与桌面专属分区。
func (s *Settings) saveInterfaceLocked(in DesktopInterfaceDTO) (DesktopInterfaceDTO, error) {
	norm := normalizeDesktopInterface(in)

	coreSet, err := core.LoadSettings(s.local.SettingsFile())
	if err != nil {
		coreSet = core.DefaultSettings()
	}
	coreSet.Interface = core.InterfaceSettings{
		Language:       norm.Language,
		Theme:          norm.Theme,
		FontFamily:     norm.FontFamily,
		MonoFontFamily: norm.MonoFontFamily,
		FontSize:       norm.FontSize,
		Zoom:           norm.Zoom,
	}
	if err := core.SaveSettings(s.local.SettingsFile(), coreSet); err != nil {
		return DesktopInterfaceDTO{}, err
	}

	sec, err := s.loadSectionLocked()
	if err != nil {
		sec = desktopSectionDoc{Prefs: DefaultDesktopPrefs()}
	}
	rightOpen := norm.RightOpen
	sec.Appearance = desktopAppearanceOnly{
		PanelDensity:      norm.PanelDensity,
		BackgroundImage:   norm.BackgroundImage,
		BackgroundOpacity: norm.BackgroundOpacity,
		BackgroundBlur:    norm.BackgroundBlur,
		WorkspaceMode:     norm.WorkspaceMode,
		AccentMode:        norm.AccentMode,
		ReducedMotion:     norm.ReducedMotion,
		LeftWidth:         norm.LeftWidth,
		RightWidth:        norm.RightWidth,
		RightOpen:         &rightOpen,
	}
	if err := core.SaveSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, sec); err != nil {
		return DesktopInterfaceDTO{}, err
	}

	s.router.SetLanguage(norm.Language)
	return norm, nil
}

//endregion -----------------------------------------------------------------
// region Defaults & Normalization ------------------------------------------

// DefaultWindowBounds returns default centered 1440x900 desktop window bounds.
// DefaultWindowBounds 返回首次启动默认的 1440x900 居中窗口尺寸配置。
func DefaultWindowBounds() WindowBoundsDTO {
	return WindowBoundsDTO{
		HasPosition: false,
		Width:       DefaultWindowWidth,
		Height:      DefaultWindowHeight,
		Maximized:   false,
	}
}

// normalizeWindowBounds clamps window width/height to safe minimums and rejects corrupted minimized coordinates.
// normalizeWindowBounds 规范化窗口宽高下限并过滤 Windows 最小化产生的异常坐标（如 -32000）。
func normalizeWindowBounds(b WindowBoundsDTO) WindowBoundsDTO {
	if b.Width <= 0 {
		b.Width = DefaultWindowWidth
	} else if b.Width < MinWindowWidth {
		b.Width = MinWindowWidth
	}
	if b.Height <= 0 {
		b.Height = DefaultWindowHeight
	} else if b.Height < MinWindowHeight {
		b.Height = MinWindowHeight
	}
	if b.X < -16000 || b.Y < -16000 || b.X > 32000 || b.Y > 32000 {
		b.HasPosition = false
		b.X = 0
		b.Y = 0
	}
	return b
}

// boolOrDefault dereferences an optional *bool pointer, returning fallback when nil.
// boolOrDefault 解引用可选布尔指针，空指针时返回指定默认值。
func boolOrDefault(ptr *bool, fallback bool) bool {
	if ptr == nil {
		return fallback
	}
	return *ptr
}

// DefaultDesktopInterface returns canonical Phase 3 desktop appearance defaults.
// DefaultDesktopInterface 返回 Phase 3 桌面端外观默认配置（en-US、跟随系统、92% 面板不透明度）。
func DefaultDesktopInterface() DesktopInterfaceDTO {
	coreDef := core.DefaultSettings().Interface
	appDef := defaultDesktopAppearanceOnly()
	return DesktopInterfaceDTO{
		Language:          coreDef.Language,
		Theme:             coreDef.Theme,
		PanelDensity:      appDef.PanelDensity,
		BackgroundImage:   appDef.BackgroundImage,
		BackgroundOpacity: appDef.BackgroundOpacity,
		BackgroundBlur:    appDef.BackgroundBlur,
		FontFamily:        coreDef.FontFamily,
		MonoFontFamily:    coreDef.MonoFontFamily,
		FontSize:          coreDef.FontSize,
		Zoom:              coreDef.Zoom,
		WorkspaceMode:     appDef.WorkspaceMode,
		AccentMode:        appDef.AccentMode,
		ReducedMotion:     appDef.ReducedMotion,
		LeftWidth:         appDef.LeftWidth,
		RightWidth:        appDef.RightWidth,
		RightOpen:         boolOrDefault(appDef.RightOpen, true),
	}
}

// DefaultDesktopPrefs returns baseline runtime preferences including canonical Fusion groups and identities.
// DefaultDesktopPrefs 返回默认桌面运行偏好，含 4 个标准内置 Fusion 分组与专家身份契约。
func DefaultDesktopPrefs() DesktopPrefsDTO {
	return DesktopPrefsDTO{
		DefaultAgentName:         "Iris",
		DefaultAgentAvatar:       "",
		DefaultModel:             "",
		DefaultEffort:            "medium",
		DefaultPermission:        "auto",
		StartupBehavior:          "blank-new",
		LastActiveSessionID:      "",
		FollowUpMode:             "queue",
		MaxImageSide:             2048,
		MaxAttachmentMB:          DefaultMaxAttachmentMB,
		CompactAuto:              true,
		CompactAt:                85,
		MaskAuto:                 true,
		MaskKeep:                 1,
		MaskAt:                   50,
		MaxStepsEnabled:          false,
		MaxSteps:                 80,
		MaxOpenSessions:          8,
		ReconnectIntervalSec:     5,
		ReconnectLimit:           3,
		SoundEnabled:             true,
		SoundQuestion:            "./sound/question.wav",
		SoundComplete:            "./sound/complete.wav",
		SoundError:               "./sound/error.wav",
		FusionMain:               FusionModelSlotDTO{Model: "", Effort: "high"},
		FusionWorkers:            []FusionModelSlotDTO{},
		FusionLights:             []FusionModelSlotDTO{},
		FusionGroups:             defaultFusionGroups(),
		FusionRoleBindings:       defaultFusionRoles(),
		FusionPreference:         65,
		FusionMaxSeconds:         600,
		FusionMaxSecondsAdaptive: true,
		FusionMinSteps:           4,
		FusionMinStepsAdaptive:   true,
		FusionMaxSteps:           40,
		FusionMaxStepsAdaptive:   true,
		AnswerLanguage:           "auto",
		ThinkingLanguage:         "auto",
		GlobalAgentsMd:           defaultGlobalAgentsTemplate(),
		AAFEnabled:               true,
		AAFMode:                  "auto",
		StorageMaxGiB:            8,
		StorageAlertAt:           80,
		StorageFullPolicy:        "stop",
		StorageShares:            StorageSharesDTO{History: 60, Dump: 15, Cache: 15, Index: 10},
		CleanTempCache:           true,
		CleanRebuildableIndex:    true,
		HiddenModels:             []string{},
		ModelEfforts:             map[string]string{},
		DisabledModelEfforts:     map[string][]string{},
		Connections:              defaultOfficialConnectors(),
		Coding:                   defaultCodingPrefs(),
		Shortcuts:                []ShortcutBindingDTO{},
	}
}

// defaultCodingPrefs returns default Pro editor completion, highlight theme, and custom language settings.
// defaultCodingPrefs 返回 Pro 编辑器代码补全、高亮主题与自定义语言默认配置。
func defaultCodingPrefs() *CodingPrefsDTO {
	return &CodingPrefsDTO{
		AutocompleteEnabled:      true,
		AutocompleteOnTyping:     true,
		AutocompleteBufferWords:  true,
		AutocompleteAutoBrackets: true,
		TabSize:                  2,
		HighlightStyle:           "witty-auto",
		CustomLanguages:          []CustomCodeLanguageDTO{},
	}
}

// defaultDesktopAppearanceOnly returns defaults for desktop-exclusive visual parameters.
// defaultDesktopAppearanceOnly 返回桌面专属视觉参数默认值。
func defaultDesktopAppearanceOnly() desktopAppearanceOnly {
	open := true
	return desktopAppearanceOnly{
		PanelDensity:      DefaultPanelDensity,
		BackgroundOpacity: DefaultBackgroundOpacity,
		BackgroundBlur:    DefaultBackgroundBlur,
		WorkspaceMode:     "standard",
		AccentMode:        "fixed",
		ReducedMotion:     false,
		LeftWidth:         DefaultLeftWidth,
		RightWidth:        DefaultRightWidth,
		RightOpen:         &open,
	}
}

// normalizeDesktopAppearanceOnly clamps desktop-only appearance parameters into safe visual ranges.
// normalizeDesktopAppearanceOnly 对桌面专属视觉参数进行安全范围裁剪与合法枚举归一。
func normalizeDesktopAppearanceOnly(a desktopAppearanceOnly) desktopAppearanceOnly {
	if a.PanelDensity == 0 {
		a.PanelDensity = DefaultPanelDensity
	} else if a.PanelDensity < MinPanelDensity {
		a.PanelDensity = MinPanelDensity
	} else if a.PanelDensity > MaxPanelDensity {
		a.PanelDensity = MaxPanelDensity
	}

	if a.BackgroundOpacity < MinBackgroundOpacity {
		a.BackgroundOpacity = MinBackgroundOpacity
	} else if a.BackgroundOpacity > MaxBackgroundOpacity {
		a.BackgroundOpacity = MaxBackgroundOpacity
	}

	if a.BackgroundBlur < MinBackgroundBlur {
		a.BackgroundBlur = MinBackgroundBlur
	} else if a.BackgroundBlur > MaxBackgroundBlur {
		a.BackgroundBlur = MaxBackgroundBlur
	}

	if a.WorkspaceMode != "pro" {
		a.WorkspaceMode = "standard"
	}
	if a.AccentMode != "aaf" {
		a.AccentMode = "fixed"
	}

	if a.LeftWidth == 0 {
		a.LeftWidth = DefaultLeftWidth
	} else if a.LeftWidth < MinLeftWidth {
		a.LeftWidth = MinLeftWidth
	} else if a.LeftWidth > MaxLeftWidth {
		a.LeftWidth = MaxLeftWidth
	}

	if a.RightWidth == 0 {
		a.RightWidth = DefaultRightWidth
	} else if a.RightWidth < MinRightWidth {
		a.RightWidth = MinRightWidth
	} else if a.RightWidth > MaxRightWidth {
		a.RightWidth = MaxRightWidth
	}
	a.BackgroundImage = strings.TrimSpace(a.BackgroundImage)
	return a
}

// normalizeDesktopInterface normalizes both shared core fields and desktop-only fields.
// normalizeDesktopInterface 同时规范化内核共享字段与桌面专属视觉字段。
func normalizeDesktopInterface(in DesktopInterfaceDTO) DesktopInterfaceDTO {
	coreNorm := core.SettingsNormalize(core.Settings{
		Interface: core.InterfaceSettings{
			Language:       in.Language,
			Theme:          in.Theme,
			FontFamily:     in.FontFamily,
			MonoFontFamily: in.MonoFontFamily,
			FontSize:       in.FontSize,
			Zoom:           in.Zoom,
		},
	}).Interface
	rightOpen := in.RightOpen
	appNorm := normalizeDesktopAppearanceOnly(desktopAppearanceOnly{
		PanelDensity:      in.PanelDensity,
		BackgroundImage:   in.BackgroundImage,
		BackgroundOpacity: in.BackgroundOpacity,
		BackgroundBlur:    in.BackgroundBlur,
		WorkspaceMode:     in.WorkspaceMode,
		AccentMode:        in.AccentMode,
		ReducedMotion:     in.ReducedMotion,
		LeftWidth:         in.LeftWidth,
		RightWidth:        in.RightWidth,
		RightOpen:         &rightOpen,
	})
	return DesktopInterfaceDTO{
		Language:          coreNorm.Language,
		Theme:             coreNorm.Theme,
		PanelDensity:      appNorm.PanelDensity,
		BackgroundImage:   appNorm.BackgroundImage,
		BackgroundOpacity: appNorm.BackgroundOpacity,
		BackgroundBlur:    appNorm.BackgroundBlur,
		FontFamily:        coreNorm.FontFamily,
		MonoFontFamily:    coreNorm.MonoFontFamily,
		FontSize:          coreNorm.FontSize,
		Zoom:              coreNorm.Zoom,
		WorkspaceMode:     appNorm.WorkspaceMode,
		AccentMode:        appNorm.AccentMode,
		ReducedMotion:     appNorm.ReducedMotion,
		LeftWidth:         appNorm.LeftWidth,
		RightWidth:        appNorm.RightWidth,
		RightOpen:         boolOrDefault(appNorm.RightOpen, true),
	}
}

// normalizeDesktopPrefs fills missing slices and clamps numeric preferences safely.
// normalizeDesktopPrefs 补齐缺省切片并对数值配置项进行安全裁剪。
func normalizeDesktopPrefs(p DesktopPrefsDTO) DesktopPrefsDTO {
	def := DefaultDesktopPrefs()
	switch strings.ToLower(strings.TrimSpace(p.DefaultPermission)) {
	case "ask", "always-ask", "read-only":
		p.DefaultPermission = "ask"
	case "full", "full-access":
		p.DefaultPermission = "full"
	default:
		p.DefaultPermission = "auto"
	}
	switch p.MaxImageSide {
	case -1, 1024, 1280, 1568, 2048:
	default:
		p.MaxImageSide = def.MaxImageSide
	}
	if p.MaxAttachmentMB <= 0 {
		p.MaxAttachmentMB = DefaultMaxAttachmentMB
	} else if p.MaxAttachmentMB < MinMaxAttachmentMB {
		p.MaxAttachmentMB = MinMaxAttachmentMB
	} else if p.MaxAttachmentMB > MaxMaxAttachmentMB {
		p.MaxAttachmentMB = MaxMaxAttachmentMB
	}
	if p.CompactAt < 50 || p.CompactAt > 95 {
		p.CompactAt = def.CompactAt
	}
	if p.MaskAt < 5 || p.MaskAt > 90 {
		p.MaskAt = def.MaskAt
	}
	if p.MaxOpenSessions < 1 || p.MaxOpenSessions > 16 {
		p.MaxOpenSessions = def.MaxOpenSessions
	}
	if p.StorageMaxGiB < 1 {
		p.StorageMaxGiB = def.StorageMaxGiB
	}
	if p.AAFMode != "custom" {
		p.AAFMode = "auto"
	}
	if p.StartupBehavior != "restore-last" {
		p.StartupBehavior = "blank-new"
	}
	p.LastActiveSessionID = strings.TrimSpace(p.LastActiveSessionID)
	if p.FollowUpMode != "steer" {
		p.FollowUpMode = "queue"
	}
	if strings.TrimSpace(p.DefaultEffort) == "" {
		p.DefaultEffort = def.DefaultEffort
	}
	if strings.TrimSpace(p.DefaultPermission) == "" {
		p.DefaultPermission = def.DefaultPermission
	}
	if p.MaxSteps < 1 {
		p.MaxSteps = def.MaxSteps
	}
	if p.ReconnectIntervalSec < 1 {
		p.ReconnectIntervalSec = def.ReconnectIntervalSec
	}
	if p.ReconnectLimit < 1 {
		p.ReconnectLimit = def.ReconnectLimit
	}
	if p.StorageAlertAt < 50 || p.StorageAlertAt > 99 {
		p.StorageAlertAt = def.StorageAlertAt
	}
	if p.FusionWorkers == nil {
		p.FusionWorkers = []FusionModelSlotDTO{}
	}
	if p.FusionLights == nil {
		p.FusionLights = []FusionModelSlotDTO{}
	}
	if len(p.FusionGroups) == 0 {
		p.FusionGroups = defaultFusionGroups()
	}
	if len(p.FusionRoleBindings) == 0 {
		p.FusionRoleBindings = defaultFusionRoles()
	}
	if p.HiddenModels == nil {
		p.HiddenModels = []string{}
	}
	if strings.TrimSpace(p.DefaultAgentName) == "" {
		p.DefaultAgentName = "Iris"
	}
	// Built-in default avatar stays empty in user settings; only custom user-imported or explicit URLs persist.
	av := strings.TrimSpace(p.DefaultAgentAvatar)
	if av != "" &&
		!strings.HasPrefix(av, "/avatar/") &&
		!strings.HasPrefix(av, "data:") &&
		!strings.HasPrefix(av, "blob:") &&
		!strings.HasPrefix(av, "http://") &&
		!strings.HasPrefix(av, "https://") {
		av = ""
	}
	p.DefaultAgentAvatar = av
	if p.Connections == nil {
		p.Connections = defaultOfficialConnectors()
	}
	if p.Shortcuts == nil {
		p.Shortcuts = []ShortcutBindingDTO{}
	}
	if p.ModelEfforts == nil {
		p.ModelEfforts = map[string]string{}
	}
	if p.DisabledModelEfforts == nil {
		p.DisabledModelEfforts = map[string][]string{}
	}
	if p.Coding == nil {
		p.Coding = defaultCodingPrefs()
	} else {
		if p.Coding.TabSize != 4 {
			p.Coding.TabSize = 2
		}
		switch strings.TrimSpace(p.Coding.HighlightStyle) {
		case "witty-auto", "github", "one-dark", "tokyo-night", "dracula", "nord", "catppuccin", "monokai", "solarized":
		default:
			p.Coding.HighlightStyle = "witty-auto"
		}
		if p.Coding.CustomLanguages == nil {
			p.Coding.CustomLanguages = []CustomCodeLanguageDTO{}
		}
		for i := range p.Coding.CustomLanguages {
			if p.Coding.CustomLanguages[i].Extensions == nil {
				p.Coding.CustomLanguages[i].Extensions = []string{}
			}
			if p.Coding.CustomLanguages[i].Keywords == nil {
				p.Coding.CustomLanguages[i].Keywords = []string{}
			}
			if p.Coding.CustomLanguages[i].Types == nil {
				p.Coding.CustomLanguages[i].Types = []string{}
			}
			if p.Coding.CustomLanguages[i].Snippets == nil {
				p.Coding.CustomLanguages[i].Snippets = []string{}
			}
		}
	}
	// H3: Strip externally discovered MCP command/args/URL summaries before persisting to settings.json;
	// keep only lightweight {id, kind, name, enabled} toggles so external credentials never land in settings.json.
	if len(p.Connections) > 0 {
		cleanConns := make([]LocalExtensionDTO, 0, len(p.Connections))
		for _, c := range p.Connections {
			if c.Kind == "mcp" {
				// P3-7: Custom MCPs live strictly in encrypted auth/mcp.json; keep only read-only sanitized local discoveries here.
				if !strings.HasPrefix(c.ID, "local-mcp-") {
					continue
				}
				c.Command = ""
				c.Description = ""
			}
			cleanConns = append(cleanConns, c)
		}
		p.Connections = cleanConns
	}

	if strings.TrimSpace(p.GlobalAgentsMd) == "" {
		p.GlobalAgentsMd = defaultGlobalAgentsTemplate()
	}
	if strings.TrimSpace(p.SoundQuestion) == "" {
		p.SoundQuestion = "./sound/question.wav"
	}
	if strings.TrimSpace(p.SoundComplete) == "" {
		p.SoundComplete = "./sound/complete.wav"
	}
	if strings.TrimSpace(p.SoundError) == "" {
		p.SoundError = "./sound/error.wav"
	}
	return p
}

// defaultGlobalAgentsTemplate returns a clean, de-identified default AGENTS.md engineering charter.
// defaultGlobalAgentsTemplate 返回脱敏后的默认全局 AGENTS.md 工程协作准则模板。
func defaultGlobalAgentsTemplate() string {
	return `# Global AGENTS.md — Engineering Principles

## How You Think
- **First Principles & Dialectics**: Cut past cargo-cult habits to underlying mechanics; weigh competing trade-offs and second-order consequences before committing to a design.
- **Evidence Over Guesswork**: Hypotheses are welcome, bluffing is not. Verify claims with real commands, tests, docs, or runtime output—and state plainly whenever something cannot be proven.
- **Self-Pushing Grit**: Do not fold at the first snag. Dig to root causes, test viable paths, and carry changes cleanly across the finish line.
- **Forward-Looking, Not Over-Defensive**: Build for clean evolution without paranoid boilerplate or artificial paralysis.

## How We Work
- **Design Before Building**: Align on architecture, interfaces, and module boundaries before implementing new subsystems or refactoring core seams.
- **Read Lean, Write What Compounds**: Inspect targeted context first and expand only what the task needs; distill durable architectural decisions and non-obvious root causes into repo documentation.
- **Respect Boundaries**: Never mutate adjacent unrelated repositories or real user data directories during tests; always isolate test fixtures in temporary directories.
- **Git Craft**: Keep main clean and releasable, develop on feature/dev branches, isolate parallel work cleanly, and never commit, push, or rewrite shared history without explicit approval.
`
}

// parseSkillFrontmatter extracts name and description from a SKILL.md YAML frontmatter block safely.
// parseSkillFrontmatter 安全解析 SKILL.md 顶部 YAML Frontmatter 中的 name、description 与 official 字段（未声明时归为社区技能）。
func parseSkillFrontmatter(path, fallbackName string) (string, string, bool, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", false, false
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	name := fallbackName
	desc := ""
	official := false
	if strings.HasPrefix(text, "---\n") {
		rest := text[4:]
		if end := strings.Index(rest, "\n---"); end >= 0 {
			header := rest[:end]
			for _, line := range strings.Split(header, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "name:") {
					if v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "name:")), `"'`); v != "" {
						name = v
					}
				} else if strings.HasPrefix(trimmed, "description:") {
					if v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "description:")), `"'`); v != "" {
						desc = v
					}
				} else if strings.HasPrefix(trimmed, "official:") {
					v := strings.ToLower(strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "official:")), `"'`))
					official = v == "true"
				}
			}
		}
	}
	if desc == "" {
		desc = "Local SKILL.md instruction bundle"
	}
	if runes := []rune(desc); len(runes) > 180 {
		desc = string(runes[:177]) + "..."
	}
	return name, desc, official, true
}

// readMCPConfigNames extracts non-secret MCP server names and command previews from a standard JSON config.
// readMCPConfigNames 从标准 MCP JSON 配置中仅提取服务名称与启动命令摘要（绝不读取 env 或敏感密钥字段）。
func readMCPConfigNames(path, sourceLabel string) []LocalExtensionDTO {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			URL     string   `json:"url"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.MCPServers) == 0 {
		return nil
	}
	out := make([]LocalExtensionDTO, 0, len(doc.MCPServers))
	for name, cfg := range doc.MCPServers {
		// H3: NEVER extract or forward args, env, headers, or URL query/userinfo from external MCP configs.
		transport := "stdio"
		summary := "stdio"
		if rawCmd := strings.TrimSpace(cfg.Command); rawCmd != "" {
			summary = "stdio · " + filepath.Base(rawCmd)
		} else if rawURL := strings.TrimSpace(cfg.URL); rawURL != "" {
			transport = "http"
			if parsed, pErr := url.Parse(rawURL); pErr == nil && parsed.Host != "" {
				summary = fmt.Sprintf("%s · %s://%s", transport, parsed.Scheme, parsed.Host)
			} else {
				summary = "http"
			}
		}
		out = append(out, LocalExtensionDTO{
			ID:          "local-mcp-" + sanitizeExtID(name),
			Kind:        "mcp",
			Name:        name,
			Source:      sourceLabel,
			Description: summary,
			Enabled:     true,
			Official:    false,
			Command:     summary,
		})
	}
	return out
}

// sanitizeExtID normalizes an extension name into a compact URL-safe identifier slug.
// sanitizeExtID 将本地扩展名称归一化为简洁的标识符后缀。
func sanitizeExtID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "ext"
	}
	return s
}

// defaultOfficialConnectors returns the built-in official workspace and runtime tool connectors.
// defaultOfficialConnectors 返回官方内置的工作区文件、Git、终端与网页抓取工具连接器清单。
func defaultOfficialConnectors() []LocalExtensionDTO {
	return []LocalExtensionDTO{
		{
			ID:          "conn-official-workspace",
			Kind:        "connectors",
			Name:        "Workspace Filesystem",
			Source:      "WittyWorkGo Built-in",
			Description: "Confined read, write, search, and diff inspection across mounted project directories.",
			Enabled:     true,
			Official:    true,
		},
		{
			ID:          "conn-official-git",
			Kind:        "connectors",
			Name:        "Git & Worktree Engine",
			Source:      "WittyWorkGo Built-in",
			Description: "Branch status, HEAD diff comparison, and isolated worktree inspection.",
			Enabled:     true,
			Official:    true,
		},
		{
			ID:          "conn-official-terminal",
			Kind:        "connectors",
			Name:        "Local Shell & Sandbox",
			Source:      "WittyWorkGo Built-in",
			Description: "Policy-gated command execution with 4 MiB output safety caps.",
			Enabled:     true,
			Official:    true,
		},
		{
			ID:          "conn-official-browser",
			Kind:        "connectors",
			Name:        "Built-in WebView & Fetch",
			Source:      "WittyWorkGo Built-in",
			Description: "Docked in-pane browser preview and lightweight documentation fetching.",
			Enabled:     true,
			Official:    true,
		},
	}
}

// normalizeGitHubRepo validates and normalizes a GitHub repository specifier ("owner/repo" or full github.com URL).
// normalizeGitHubRepo 校验并归一化 GitHub 仓库标识（支持 owner/repo 或 https://github.com/owner/repo）。
func normalizeGitHubRepo(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "https://github.com/")
	s = strings.TrimPrefix(s, "http://github.com/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.Trim(s, "/")
	parts := strings.Split(s, "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("invalid GitHub repository %q (expected owner/repo)", raw)
	}
	owner, name := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if owner == "" || name == "" || strings.ContainsAny(owner+name, " \t\r\n?#") {
		return "", fmt.Errorf("invalid GitHub repository %q", raw)
	}
	return owner + "/" + name, nil
}

// inferSkillCategory maps a repository path and slug into one of the UI skill market categories.
// inferSkillCategory 根据仓库路径与目录名将在线技能归类到工程、审阅、工作流或文档分类。
func inferSkillCategory(dirPath, slug string) string {
	s := strings.ToLower(dirPath + " " + slug)
	switch {
	case strings.Contains(s, "review") || strings.Contains(s, "audit") || strings.Contains(s, "security") || strings.Contains(s, "test") || strings.Contains(s, "debug"):
		return "review"
	case strings.Contains(s, "doc") || strings.Contains(s, "pdf") || strings.Contains(s, "docx") || strings.Contains(s, "pptx") || strings.Contains(s, "xlsx") || strings.Contains(s, "write") || strings.Contains(s, "markdown"):
		return "docs"
	case strings.Contains(s, "git") || strings.Contains(s, "workflow") || strings.Contains(s, "plan") || strings.Contains(s, "deploy") || strings.Contains(s, "ci"):
		return "workflow"
	default:
		return "engineering"
	}
}

// humanizeSlug converts a hyphen/underscore skill folder name into a readable display title.
// humanizeSlug 将带连字符或下划线的目录名转换为易读标题格式。
func humanizeSlug(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	if len(parts) == 0 {
		return slug
	}
	return strings.Join(parts, " ")
}

// defaultFusionGroups returns the 4 canonical English built-in Fusion Team Groups.
// defaultFusionGroups 返回 4 个标准内置英文 Fusion 团队分组。
func defaultFusionGroups() []FusionGroupSpecDTO {
	return []FusionGroupSpecDTO{
		{GroupID: "coders", Name: "Coders", Accent: "#1A73E8", Builtin: true},
		{GroupID: "runners", Name: "Runners", Accent: "#10A37F", Builtin: true},
		{GroupID: "quality-samplers", Name: "QualitySamplers", Accent: "#7C3AED", Builtin: true},
		{GroupID: "observers", Name: "Observers", Accent: "#0E7C7B", Builtin: true},
	}
}

// defaultFusionRoles returns the 4 canonical built-in Sub-Agent identities.
// defaultFusionRoles 返回 4 个标准内置专家身份预定义契约。
func defaultFusionRoles() []FusionRoleBindingDTO {
	return []FusionRoleBindingDTO{
		{RoleID: "coder", GroupID: "coders", Label: "Coder", ZhLabel: "Coder", Description: "Implementation & surgical refactoring", Tier: "L2", Mode: "pool", PinnedModel: "", Effort: "high", Builtin: true},
		{RoleID: "runner", GroupID: "runners", Label: "Runner", ZhLabel: "Runner", Description: "Build, test & runtime verification", Tier: "L2", Mode: "pool", PinnedModel: "", Effort: "medium", Builtin: true},
		{RoleID: "quality-sampler", GroupID: "quality-samplers", Label: "QualitySampler", ZhLabel: "QualitySampler", Description: "Independent diff & contract audit", Tier: "L2", Mode: "pool", PinnedModel: "", Effort: "high", Builtin: true},
		{RoleID: "observer", GroupID: "observers", Label: "Observer", ZhLabel: "Observer", Description: "Telemetry watch & lightweight lookup", Tier: "L3", Mode: "pool", PinnedModel: "", Effort: "low", Builtin: true},
	}
}

// dirSizeBytes recursively sums regular file byte sizes under root (0 if absent).
// dirSizeBytes 递归统计目录下所有普通文件的字节总量（目录不存在时返回 0）。
func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// dirMatchingBytes sums file sizes under root whose filename ends with suffix.
// dirMatchingBytes 统计目录下符合指定后缀的文件字节总量。
func dirMatchingBytes(root, suffix string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(p), suffix) {
			if info, statErr := d.Info(); statErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// fileSizeBytes returns the byte size of a single file (0 if missing).
// fileSizeBytes 返回单个文件的字节大小（不存在时返回 0）。
func fileSizeBytes(path string) int64 {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}

// maxInt64 returns a when a >= b, otherwise b.
// maxInt64 返回两个 int64 中的较大值。
func maxInt64(a, b int64) int64 {
	if a >= b {
		return a
	}
	return b
}

//endregion -----------------------------------------------------------------
