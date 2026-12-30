/*
    WITTYCODE APPLICATION

	Desktop service package contract header: shared event constants, small delegate interfaces, and Bundle wiring

    File    : desktop/service/service.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:10
	Note	: 100% pure Go stdlib + core/* (zero Wails/GUI import); strictly unidirectional DAG: desktop -> desktop/service -> core/*.
*/

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/grok"
	"wittycode/core/session"
)

// region Constants & Sentinel Errors ---------------------------------------

// Canonical Wails / SSE event channel names emitted from Go services to the frontend WebView.
// 从 Go 服务推送到前端 WebView 的标准事件通道名常量。
const (
	EventDataWitty   = "witty:data"
	EventInteract    = "witty:interact"
	EventAAF         = "witty:aaf"
	EventAuth        = "witty:auth"
	EventBrowser     = "witty:browser"
	EventWindowState = "witty:window-state"
)

// DefaultAppVersion is reported by Settings.Bootstrap when Config omits an explicit build tag.
// DefaultAppVersion 是未显式注入构建版本号时 Settings.Bootstrap 返回的默认应用版本。
const DefaultAppVersion = "0.1.0-phase3.5"

var (
	// ErrInvalidDeps indicates missing required core dependencies (such as DataLocal) when constructing Bundle.
	// ErrInvalidDeps 表示初始化 Bundle 时缺少 DataLocal 等必要核心依赖。
	ErrInvalidDeps = errors.New("invalid desktop service dependencies")
)

//endregion -----------------------------------------------------------------
// region Interfaces --------------------------------------------------------

// EventSink delivers typed backend events to the active frontend transport (Wails Events.Emit or dev SSE).
// EventSink 抽象后端向前端推送事件的单向出口（生产接 Wails Events.Emit，开发期接环回 SSE）。
type EventSink interface {
	Emit(name string, payload any)
}

// WindowDelegate bridges OS-native window actions and file dialogs provided by the outer desktop shell.
// WindowDelegate 抽象外层桌面壳提供的无边框窗口控制、原生文件选框、系统外链跳转与右侧栏原生内嵌浏览器能力。
type WindowDelegate interface {
	Minimize()
	ToggleMaximize() bool
	Close()
	StartResize(edge string)
	PickDirectory(title string) (string, bool, error)
	PickFile(title string, patterns []string) (string, bool, error)
	ConfirmAction(ctx context.Context, title, message string) (bool, error)
	RevealPath(absPath string) error
	OpenLocalPath(absPath string) error
	OpenURL(rawURL string) error
	SyncEmbeddedBrowser(req EmbeddedBrowserSyncReq) error
	EmbeddedBrowserNav(tabID, action string) error
	CloseEmbeddedBrowserTab(tabID string) error
	SetTaskbarBadge(count int)
}

// CompanionNotifier forwards session state transitions to an optional external AAF companion without importing desktop/aaf.
// CompanionNotifier 是对接外部 AAF 伴侣的单方法小接口，使 desktop/service 与 desktop/aaf 彻底解耦。
type CompanionNotifier interface {
	EmitSessionState(ctx context.Context, sid, state, title, detail string)
}

//endregion -----------------------------------------------------------------
// region Structs & Constructors --------------------------------------------

// Deps supplies all explicit core dependencies injected into desktop/service.
// Deps 集中传入 desktop/service 所需的全部显式核心依赖（禁止任何隐式全局状态）。
type Deps struct {
	Local       *core.DataLocal
	Router      *locale.Router
	Sessions    *session.Manager
	Switcher    *provider.Switcher
	API         *api.Client
	GPT         *gpt.Client
	Grok        *grok.Client
	ACP         *acp.Host
	SecretBox   *provider.SecretBox
	HTTPClient  *provider.HTTPClient
	ProxyFunc   func(*http.Request) (*url.URL, error)
	Events      EventSink
	Window      WindowDelegate
	Companion   CompanionNotifier
	AppVersion  string
	OnAAFConfig func(enabled bool, mode, customPath string)
}

// Bundle groups the 5 core desktop RPC services for clean registration into Wails v3 or headless tests.
// Bundle 聚合桌面端 5 个核心业务服务，便于一次性注册到 Wails v3 或在单测中统一装配。
type Bundle struct {
	Window    *Window
	Settings  *Settings
	Provider  *Provider
	Session   *Session
	Workspace *Workspace

	cancel context.CancelFunc
}

// Close cancels all app-scoped background goroutines owned by desktop services (e.g. OAuth polls and live probes).
// Close 取消桌面服务层持有的应用级后台协程（如 OAuth 登录轮询与模型目录后台探活）。
func (b *Bundle) Close() {
	if b == nil {
		return
	}
	if b.cancel != nil {
		b.cancel()
	}
	if b.Session != nil {
		if stream, ok := b.Session.events.(*DeliverySink); ok {
			stream.forget("")
		}
		b.Session.closeOwnedSecretBox()
	}
}

// NewBundle validates core dependencies and constructs all 5 pure-Go desktop services.
// NewBundle 校验核心依赖并装配全部 5 个纯 Go 桌面服务。
func NewBundle(deps Deps) (*Bundle, error) {
	if deps.Local == nil {
		return nil, fmt.Errorf("%w: DataLocal is nil", ErrInvalidDeps)
	}
	if err := deps.Local.EnsureBaseDirs(); err != nil {
		return nil, err
	}
	router := deps.Router
	if router == nil {
		var err error
		router, err = locale.NewRouter(locale.BaseLanguage)
		if err != nil {
			return nil, fmt.Errorf("init embedded locale router: %w", err)
		}
	}
	version := strings.TrimSpace(deps.AppVersion)
	if version == "" {
		version = DefaultAppVersion
	}

	appCtx, appCancel := context.WithCancel(context.Background())

	wsSvc := NewWorkspace(deps.Local, router)
	wsSvc.setWindowDelegate(deps.Window)
	settingsSvc := NewSettings(deps.Local, router, version, deps.OnAAFConfig)
	if deps.Sessions != nil {
		settingsSvc.pool = deps.Sessions.Pool()
		if prefs, e := settingsSvc.RuntimePrefs(); e == nil {
			_ = settingsSvc.pool.SetPolicy(prefs.Lattice)
		}
	}
	settingsSvc.setHTTPClient(deps.HTTPClient)
	settingsSvc.setSecretBox(deps.SecretBox)
	settingsSvc.setWindowDelegate(deps.Window)
	winSvc := NewWindow(deps.Local, router, deps.Window, wsSvc)
	winSvc.settings = settingsSvc
	if deps.ProxyFunc != nil {
		winSvc.proxyFunc = deps.ProxyFunc
	}
	apiCli := deps.API
	gptCli := deps.GPT
	grokCli := deps.Grok
	acpHost := deps.ACP
	if deps.Switcher != nil {
		if apiCli == nil {
			if sb, ok := deps.Switcher.StreamBackend("api"); ok {
				if c, ok := sb.(*api.Client); ok {
					apiCli = c
				}
			}
		}
		if gptCli == nil {
			if sb, ok := deps.Switcher.StreamBackend("gpt"); ok {
				if c, ok := sb.(*gpt.Client); ok {
					gptCli = c
				}
			}
		}
		if grokCli == nil {
			if sb, ok := deps.Switcher.StreamBackend("grok"); ok {
				if c, ok := sb.(*grok.Client); ok {
					grokCli = c
				}
			}
		}
		if acpHost == nil {
			if ab, ok := deps.Switcher.AgentBackend("acp"); ok {
				if h, ok := ab.(*acp.Host); ok {
					acpHost = h
				}
			}
		}
	}
	provSvc := NewProvider(deps.Local, router, deps.Switcher, apiCli, gptCli, grokCli, acpHost, deps.HTTPClient, deps.Events)
	provSvc.setAppContext(appCtx)
	sessSvc := NewSession(deps.Local, router, deps.Sessions, deps.Switcher, deps.Events, deps.Companion)
	sessSvc.workspace = wsSvc
	sessSvc.provider = provSvc
	sessSvc.secretBox = deps.SecretBox
	settingsSvc.isFullAccessUnlocked = sessSvc.IsFullAccessUnlocked

	return &Bundle{
		Window:    winSvc,
		Settings:  settingsSvc,
		Provider:  provSvc,
		Session:   sessSvc,
		Workspace: wsSvc,
		cancel:    appCancel,
	}, nil
}

//endregion -----------------------------------------------------------------
// region Helpers -----------------------------------------------------------

// emitEvent safely forwards an event when sink is configured (no-op in headless tests without a sink).
// emitEvent 安全推送事件到 EventSink（无监听端时静默跳过）。
func emitEvent(sink EventSink, name string, payload any) {
	if sink == nil {
		return
	}
	sink.Emit(name, payload)
}

// formatBoundaryError translates a *locale.Error using router (or returns err.Error() directly).
// formatBoundaryError 在服务边界使用当前桌面语言渲染结构化本地化错误。
func formatBoundaryError(router *locale.Router, err error) error {
	if err == nil || router == nil {
		return err
	}
	var locErr *locale.Error
	if errors.As(err, &locErr) {
		return errors.New(router.FormatError(locErr))
	}
	return err
}

// formatLocalizedString renders a SurfaceDesktop catalog entry with optional placeholders, falling back to key when router is nil.
// formatLocalizedString 使用当前界面语言渲染 SurfaceDesktop 词表条目及占位符，路由器缺失时回退为键名。
func formatLocalizedString(router *locale.Router, key string, args ...locale.Arg) string {
	if router == nil {
		return key
	}
	return router.Text(locale.SurfaceDesktop, key, args...)
}

//endregion -----------------------------------------------------------------
