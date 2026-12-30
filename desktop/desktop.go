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
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"wittycode/core"
	"wittycode/core/harness"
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

// ErrDataRootLocked indicates another WittyWorkGo instance currently holds the exclusive <DataRoot>/.lock file.
// ErrDataRootLocked 表示已有另一 WittyWorkGo 实例独占持有 <DataRoot>/.lock 文件，防止双实例损坏本地数据。
var ErrDataRootLocked = errors.New("data directory is already in use by another WittyWorkGo instance")

// App owns the assembled pure-Go desktop backend: DataLocal, Switcher, Session Manager, 5 core services, and AAF Bridge.
// App 持有装配完成的纯 Go 桌面后端全套组件（DataLocal、Switcher、Session Manager、5 核心服务与独立 AAF 桥接）。
type App struct {
	Local    *core.DataLocal
	Router   *locale.Router
	Switcher *provider.Switcher
	Sessions *session.Manager
	Services *service.Bundle
	AAF      *aaf.Bridge

	distFS    fs.FS
	dataLock  *dataRootLock
	secretBox *provider.SecretBox
	fileLog   *rollingFileLogger
	mu        sync.Mutex
	closed    bool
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
	dataLock, err := acquireDataRootLock(local.Root())
	if err != nil {
		return nil, err
	}
	releaseLockOnErr := true
	defer func() {
		if releaseLockOnErr && dataLock != nil {
			_ = dataLock.Release()
		}
	}()

	coreSet, err := core.LoadSettings(local.SettingsFile())
	if err != nil {
		coreSet = core.DefaultSettings()
	}
	router, err := NewLocaleRouter(coreSet.Interface.Language)
	if err != nil {
		return nil, fmt.Errorf("init locale router: %w", err)
	}
	desktopLoc, err := router.Surface(locale.SurfaceDesktop)
	if err != nil {
		return nil, err
	}

	// Wire sanitized 2 MiB rolling diagnostic logger under <DataRoot>/log/{info,error}.YYYYMMDD.0000.log so -H=windowsgui builds keep full black-box diagnostics.
	appLog := newRollingFileLogger(local)
	appLog.AttachCrashOutput()
	log.SetOutput(newBestEffortLogWriter(appLog, os.Stderr))
	var box *provider.SecretBox
	defer func() {
		if releaseLockOnErr {
			if box != nil {
				box.Close()
			}
			_ = appLog.Close()
			log.SetOutput(os.Stderr)
		}
	}()

	// Single unified credential root decision (D7): never split master.key and models.json across root vs auth/.
	credRoot := resolveCredentialRoot(local)
	box, err = provider.NewSecretBox(credRoot)
	if err != nil {
		return nil, fmt.Errorf("init secret box: %w", err)
	}

	httpCfg := cfg.HTTPConfig
	if strings.TrimSpace(coreSet.Proxy) != "" {
		httpCfg.Proxy = provider.ProxyFuncFromSetting(coreSet.Proxy)
	} else if httpCfg.Proxy == nil {
		httpCfg.Proxy = provider.SystemProxyFunc()
	}
	httpCli := provider.NewHTTPClient(httpCfg)
	modelsFile := filepath.Join(credRoot, "models.json")
	providersFile := filepath.Join(credRoot, "providers.json")
	gptDir := resolveGPTStoreDir(local, credRoot)
	grokFile := filepath.Join(credRoot, "grok.json")
	if credRoot == local.AuthDir() {
		grokFile = local.AuthGrokFile()
	}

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
		RemoteSessionFile: local.CacheACPSessionsFile(),
	})

	switcher := provider.NewSwitcher()
	switcher.RegisterStream("api", apiCli)
	switcher.RegisterStream("gpt", gptCli)
	switcher.RegisterStream("grok", grokCli)
	switcher.RegisterAgent("acp", acpHost)

	// Load cached remote model specs if available without blocking startup on network.
	_, _, _ = provider.LoadSpecCache(local.CacheModelSpecFile())

	sessMgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(),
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
		SecretBox:  box,
		HTTPClient: httpCli,
		ProxyFunc:  httpCfg.Proxy,
		Events:     service.NewDeliverySink(cfg.Events),
		Window:     cfg.Window,
		Companion:  aaf.NewSessionNotifier(aafBridge),
		AppVersion: cfg.AppVersion,
		OnAAFConfig: func(enabled bool, mode, customPath string) {
			aaf.Configure(aafBridge, context.Background(), enabled, mode, customPath)
		},
	})
	if err != nil {
		_ = aaf.Close(aafBridge)
		_ = sessMgr.Close()
		return nil, err
	}
	aaf.SetConfigSavedHook(aafBridge, func(enabled bool, mode, customPath string) {
		_ = service.SaveAAFPrefs(bundle.Settings, enabled, mode, customPath)
	})

	releaseLockOnErr = false
	return &App{
		Local:     local,
		Router:    router,
		Switcher:  switcher,
		Sessions:  sessMgr,
		Services:  bundle,
		AAF:       aafBridge,
		distFS:    cfg.DistFS,
		dataLock:  dataLock,
		secretBox: box,
		fileLog:   appLog,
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
	if a.Services != nil {
		a.Services.Close()
	}
	if a.AAF != nil {
		if err := aaf.Close(a.AAF); err != nil {
			errs = append(errs, err)
		}
	}
	if a.Sessions != nil {
		if err := a.Sessions.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if a.secretBox != nil {
		a.secretBox.Close()
		a.secretBox = nil
	}
	if a.fileLog != nil {
		log.SetOutput(os.Stderr)
		_ = a.fileLog.Close()
		a.fileLog = nil
	}
	if a.dataLock != nil {
		if err := a.dataLock.Release(); err != nil {
			errs = append(errs, err)
		}
		a.dataLock = nil
	}
	return errors.Join(errs...)
}

// resolveGPTStoreDir resolves ChatGPT OAuth storage strictly to DataLocal.AuthGPTDir() (<DataRoot>/auth/gpt/) when using modern auth/,
// preserving read-compatible migration if a legacy <DataRoot>/auth/chatgpt directory already contains credentials.
// resolveGPTStoreDir 在新版 auth/ 目录下默认使用锁定的 DataLocal.AuthGPTDir()（<DataRoot>/auth/gpt/），并平滑兼容已存在的旧版 chatgpt/ 目录。
func resolveGPTStoreDir(local *core.DataLocal, credRoot string) string {
	if credRoot != local.AuthDir() {
		return filepath.Join(credRoot, "chatgpt")
	}
	canonical := local.AuthGPTDir()
	if _, err := os.Stat(canonical); err == nil {
		return canonical
	}
	legacy := filepath.Join(credRoot, "chatgpt")
	if info, err := os.Stat(legacy); err == nil && info.IsDir() {
		if err := os.Rename(legacy, canonical); err == nil {
			return canonical
		}
		return legacy
	}
	return canonical
}

// resolveCredentialRoot makes a single unified decision between legacy Phase 1 <DataRoot> and modern <DataRoot>/auth/
// so master.key, models.json, providers.json, chatgpt/, and grok.json never split across two directories.
// resolveCredentialRoot 统一决策凭据根目录（历史 Phase 1 根目录或锁定 auth/），杜绝密钥与凭据文件跨目录分裂。
func resolveCredentialRoot(local *core.DataLocal) string {
	authDir := local.AuthDir()
	if _, err := os.Stat(filepath.Join(authDir, "master.key")); err == nil {
		return authDir
	}
	root := local.Root()
	for _, legacyName := range []string{"master.key", "models.json", "providers.json", "grok.json", "chatgpt"} {
		if _, err := os.Stat(filepath.Join(root, legacyName)); err == nil {
			return root
		}
	}
	return authDir
}

//endregion -----------------------------------------------------------------
// region Helpers -----------------------------------------------------------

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
