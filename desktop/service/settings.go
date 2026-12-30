/*
    WITTYCODE APPLICATION

	SettingsService: desktop-specific appearance/runtime prefs, core/locale bundle delivery, wallpaper/avatar import, and resilient section I/O

    File    : desktop/service/settings.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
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
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"wittycode/core/lattice"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/safety"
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
	Lattice                  lattice.MemoryPolicy   `json:"lattice"`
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
	UseLongContextThreshold  bool                   `json:"useLongContextThreshold"`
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
	PersonaMd                string                 `json:"personaMd,omitempty"`
	GlobalAgentsMd           string                 `json:"globalAgentsMd"`
	GlobalAgentsMdCleared    bool                   `json:"globalAgentsMdCleared,omitempty"`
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
	FullAccessUnlocked bool                `json:"fullAccessUnlocked"`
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
	pool                 *lattice.Pool
	local                *core.DataLocal
	router               *locale.Router
	version              string
	onAAFConfig          func(enabled bool, mode, customPath string)
	homeDirFunc          func() (string, error)
	httpClient           *provider.HTTPClient
	secretBox            *provider.SecretBox
	delegate             WindowDelegate
	isFullAccessUnlocked func() bool
	onlineCache          map[string][]OnlineSkillDTO
	onlineAt             map[string]time.Time
	pickedFiles          map[string]bool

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

// checkFullAccessUnlocked reports whether Full permission mode has been unlocked in sealed auth/permissions.json.
// checkFullAccessUnlocked 检查本机加密权限文件 auth/permissions.json 中是否已解锁完全放行（Full）档位。
func (s *Settings) checkFullAccessUnlocked() bool {
	if s.isFullAccessUnlocked != nil {
		return s.isFullAccessUnlocked()
	}
	if s.local == nil || s.secretBox == nil {
		return false
	}
	doc, err := loadSealedPermissionDoc(s.local.AuthPermissionsFile(), s.secretBox)
	return err == nil && doc.FullAccessUnlocked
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
		FullAccessUnlocked: s.checkFullAccessUnlocked(),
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

// WindowBounds loads the persisted main window geometry (or default 1440x900 centered bounds when unset); never bound to Wails JS.
// WindowBounds 读取上次保存的主窗口位置、尺寸与最大化状态（包级内部函数，绝不绑定到前端 Wails JS）。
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
	if next.Lattice != (lattice.MemoryPolicy{}) && lattice.MemoryPolicyValidate(next.Lattice) != nil {
		return DesktopPrefsDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "settings.lattice.invalid"))
	}
	s.mu.Lock()
	sec, err := s.loadSectionLocked()
	if err != nil {
		s.mu.Unlock()
		return DesktopPrefsDTO{}, err
	}
	prev := normalizeDesktopPrefs(sec.Prefs)
	norm := normalizeDesktopPrefs(next)
	if normalizePermissionPolicy(norm.DefaultPermission) == safety.PolicyFull &&
		normalizePermissionPolicy(prev.DefaultPermission) != safety.PolicyFull &&
		!s.checkFullAccessUnlocked() {
		s.mu.Unlock()
		return DesktopPrefsDTO{}, fullAccessLockedError(s.router)
	}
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
	if s.pool != nil {
		_ = s.pool.SetPolicy(norm.Lattice)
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
	if err != nil || int64(len(data)) > MaxWallpaperBytes || !isAllowedRasterImageData(data, ext) {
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

// isAllowedRasterImageData verifies file header magic bytes match an allowlisted raster image format (never SVG/HTML/executables).
// isAllowedRasterImageData 校验导入壁纸与头像的真实文件头魔数，确保仅接受光栅图片（绝不放行改后缀的 SVG/HTML 或脚本）。
func isAllowedRasterImageData(data []byte, ext string) bool {
	if len(data) < 4 {
		return false
	}
	detected := strings.ToLower(http.DetectContentType(data))
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png":
		return detected == "image/png"
	case ".jpg", ".jpeg":
		return detected == "image/jpeg"
	case ".gif":
		return detected == "image/gif"
	case ".webp":
		return detected == "image/webp" || (len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP")
	default:
		return false
	}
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
	if err != nil || int64(len(data)) > MaxWallpaperBytes || !isAllowedRasterImageData(data, ext) {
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

// MemoryStats returns a snapshot without exposing host page identities.
// MemoryStats 返回宿主额度快照，不暴露缓存页身份。
func (s *Settings) MemoryStats() lattice.MemoryStats {
	if s.pool == nil {
		return lattice.MemoryStats{}
	}
	return s.pool.Stats()
}
