/*
    WITTYCODE APPLICATION

	Desktop shell contract header and unified dependency assembler wiring core/*, desktop/service, and desktop/aaf

    File    : desktop/desktop.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:42
	Note	: Zero Wails import here; Wails v3 window bootstrap is isolated strictly in launch_windows.go (//go:build windows && desktop).
*/

package desktop

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/grok"
	"wittycode/core/session"
	"wittycode/desktop/aaf"
	"wittycode/desktop/service"
)

// region Structs -----------------------------------------------------------

// Config configures desktop App assembly for native Wails, dev loopback API, or headless tests.
// Config 配置桌面应用装配器（支持 Wails 原生壳、开发期环回接口与无头单测）。
type Config struct {
	DataRoot    string
	AppVersion  string
	DistFS      fs.FS
	Events      service.EventSink
	Window      service.WindowDelegate
	OpenBrowser func(rawURL string) error
	HTTPConfig  provider.HTTPConfig
	AAFPathFunc func() string
}

// LaunchConfig carries startup options passed from main.go into desktop.Launch or ServeDevAPI.
// LaunchConfig 承载由 main.go 传入桌面启动器或开发期环回接口的运行配置。
type LaunchConfig struct {
	DataRoot   string
	AppVersion string
	Debug      bool
	HTTPConfig provider.HTTPConfig
}

// App owns the assembled pure-Go desktop backend: DataLocal, Switcher, Session Manager, 5 core services, and AAF Bridge.
// App 持有装配完成的纯 Go 桌面后端全套组件（DataLocal、Switcher、Session Manager、5 核心服务与独立 AAF 桥接）。
type App struct {
	Local    *core.DataLocal
	Router   *locale.Router
	Switcher *provider.Switcher
	Sessions *session.Manager
	Services *service.Bundle
	AAF      *aaf.Bridge

	distFS fs.FS
	mu     sync.Mutex
	closed bool
}

//endregion -----------------------------------------------------------------
// region Constructors & Lifecycle ------------------------------------------

// NewApp assembles all Phase 1–3 pure-Go backends, services, and AAF companion bridge with Phase 1 credential compatibility.
// NewApp 装配 Phase 1-3 纯 Go 后端、5 大业务服务与独立 AAF 桥接，并自动兼容 Phase 1 根目录存量凭据。
func NewApp(cfg Config) (*App, error) {
	root := strings.TrimSpace(cfg.DataRoot)
	if root == "" {
		var err error
		root, err = core.DataLocalDefaultDir()
		if err != nil {
			return nil, fmt.Errorf("resolve default data dir: %w", err)
		}
	}
	local, err := core.NewDataLocal(root)
	if err != nil {
		return nil, err
	}
	if err := local.EnsureBaseDirs(); err != nil {
		return nil, err
	}

	coreSet, err := core.LoadSettings(local.SettingsFile())
	if err != nil {
		coreSet = core.DefaultSettings()
	}
	router, err := locale.NewRouter(coreSet.Interface.Language)
	if err != nil {
		return nil, fmt.Errorf("init locale router: %w", err)
	}
	desktopLoc, err := router.Surface(locale.SurfaceDesktop)
	if err != nil {
		return nil, err
	}

	// Preserve existing Phase 1 credentials at <DataRoot>/ when present; new installs use <DataRoot>/auth/.
	secretRoot := resolveCompatDir(local.Root(), "master.key", local.AuthDir())
	box, err := provider.NewSecretBox(secretRoot)
	if err != nil {
		return nil, fmt.Errorf("init secret box: %w", err)
	}

	httpCli := provider.NewHTTPClient(cfg.HTTPConfig)
	modelsFile := resolveCompatFile(filepath.Join(local.Root(), "models.json"), local.AuthModelsFile())
	providersFile := resolveCompatFile(filepath.Join(local.Root(), "providers.json"), local.AuthProvidersFile())
	gptDir := resolveCompatDir(filepath.Join(local.Root(), "chatgpt"), "", local.AuthGPTDir())
	grokFile := resolveCompatFile(filepath.Join(local.Root(), "grok.json"), local.AuthGrokFile())

	apiCli := api.New(api.Config{
		ModelsFile:  modelsFile,
		SidecarFile: providersFile,
		HTTP:        httpCli,
		SecretBox:   box,
	})
	gptCli := gpt.New(gpt.Config{
		StoreDir:    gptDir,
		Originator:  "wittywork",
		AppName:     "WittyWork",
		HTTP:        httpCli,
		SecretBox:   box,
		OpenBrowser: cfg.OpenBrowser,
	})
	grokCli := grok.New(grok.Config{
		StoreFile:   grokFile,
		HTTP:        httpCli,
		SecretBox:   box,
		OpenBrowser: cfg.OpenBrowser,
	})
	acpHost := acp.New(acp.Config{
		Profiles: []acp.Profile{
			acp.PresetAntigravity(),
			acp.PresetDevin(),
			acp.PresetFactory(),
		},
	})

	switcher := provider.NewSwitcher()
	switcher.RegisterStream("api", apiCli)
	switcher.RegisterStream("gpt", gptCli)
	switcher.RegisterStream("grok", grokCli)
	switcher.RegisterAgent("acp", acpHost)

	// Load cached remote model specs if available without blocking startup on network.
	_, _, _ = provider.LoadSpecCache(local.CacheModelSpecFile())

	sessMgr, err := session.NewManager(session.ManagerConfig{
		Local:    local,
		Switcher: switcher,
	})
	if err != nil {
		return nil, fmt.Errorf("init session manager: %w", err)
	}

	// Hydrate initial AAF settings from desktop section of settings.json before constructing aaf.Bridge.
	aafEnabled, aafMode, aafPath := loadInitialAAFPrefs(local)
	aafBridge := aaf.NewBridge(aaf.Config{
		Enabled:         aafEnabled,
		Mode:            aafMode,
		CustomPath:      aafPath,
		DefaultPathFunc: cfg.AAFPathFunc,
		Locale:          desktopLoc,
		OnStatus: func(st aaf.Status) {
			if cfg.Events != nil {
				cfg.Events.Emit(service.EventAAF, st)
			}
		},
	})

	bundle, err := service.NewBundle(service.Deps{
		Local:      local,
		Router:     router,
		Sessions:   sessMgr,
		Switcher:   switcher,
		API:        apiCli,
		GPT:        gptCli,
		Grok:       grokCli,
		ACP:        acpHost,
		HTTPClient: httpCli,
		Events:     cfg.Events,
		Window:     cfg.Window,
		Companion:  aafBridge,
		AppVersion: cfg.AppVersion,
		OnAAFConfig: func(enabled bool, mode, customPath string) {
			aafBridge.Configure(context.Background(), enabled, mode, customPath)
		},
	})
	if err != nil {
		_ = aafBridge.Close()
		_ = sessMgr.Close()
		return nil, err
	}
	aafBridge.SetConfigSavedHook(func(enabled bool, mode, customPath string) {
		_ = bundle.Settings.SaveAAFPrefs(enabled, mode, customPath)
	})

	return &App{
		Local:    local,
		Router:   router,
		Switcher: switcher,
		Sessions: sessMgr,
		Services: bundle,
		AAF:      aafBridge,
		distFS:   cfg.DistFS,
	}, nil
}

// AssetHandler returns the HTTP handler serving /wallpaper/* from cache/wallpaper and embedded frontend dist assets.
// AssetHandler 返回服务本地自定义壁纸（/wallpaper/*）与内嵌前端静态资源的统一 HTTP 处理器。
func (a *App) AssetHandler() http.Handler {
	return NewAssetHandler(a.Local, a.distFS)
}

// Close shuts down the AAF heartbeat and Session Manager cleanly.
// Close 优雅停止 AAF 后台心跳并关闭 Session Manager 与全部打开的 Capsule 句柄。
func (a *App) Close() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	a.mu.Unlock()

	var errs []error
	if a.AAF != nil {
		if err := a.AAF.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if a.Sessions != nil {
		if err := a.Sessions.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

//endregion -----------------------------------------------------------------
// region Helpers -----------------------------------------------------------

// resolveCompatFile prefers legacyPath when it already exists on disk, otherwise returns modernPath.
// resolveCompatFile 优先兼容 Phase 1 已存在的根目录老凭据文件，新安装则使用锁定 auth/ 路径。
func resolveCompatFile(legacyPath, modernPath string) string {
	if _, err := os.Stat(legacyPath); err == nil {
		return legacyPath
	}
	return modernPath
}

// resolveCompatDir prefers legacyDir when legacyMarker (or legacyDir itself if marker is empty) already exists.
// resolveCompatDir 在 Phase 1 根目录凭据目录/标记文件已存在时优先沿用，避免破坏老登录态。
func resolveCompatDir(legacyDir, legacyMarker, modernDir string) string {
	probe := legacyDir
	if legacyMarker != "" {
		probe = filepath.Join(legacyDir, legacyMarker)
	}
	if _, err := os.Stat(probe); err == nil {
		return legacyDir
	}
	return modernDir
}

// loadInitialAAFPrefs reads persisted AAF preferences from settings.json["desktop"] (defaulting to enabled + auto).
// loadInitialAAFPrefs 从 settings.json 桌面分区读取初始 AAF 启用与路径模式配置（默认开启自动发现）。
func loadInitialAAFPrefs(local *core.DataLocal) (enabled bool, mode, customPath string) {
	var raw struct {
		Prefs struct {
			AAFEnabled *bool  `json:"aafEnabled"`
			AAFMode    string `json:"aafMode"`
			AAFPath    string `json:"aafPath"`
		} `json:"prefs"`
	}
	found, err := core.LoadSettingsSection(local.SettingsFile(), service.DesktopSettingsSectionKey, &raw)
	if err != nil || !found {
		return true, aaf.ModeAuto, ""
	}
	en := true
	if raw.Prefs.AAFEnabled != nil {
		en = *raw.Prefs.AAFEnabled
	}
	m := raw.Prefs.AAFMode
	if m == "" {
		m = aaf.ModeAuto
	}
	return en, m, strings.TrimSpace(raw.Prefs.AAFPath)
}

//endregion -----------------------------------------------------------------
