/*
    WITTYCODE APPLICATION

	External Agent Avatar Framework (AAF) companion bridge, status heartbeat, and state emitter

    File    : desktop/aaf/aaf.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:00
	Note	: Dedicated peer package under desktop/aaf so future pack/behavior/IPC extensions never clutter desktop/service.
*/

package aaf

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wittycode/core/locale"
)

// region Constants & Sentinel Errors ---------------------------------------

// ServiceState represents the health state driving the 5.5px top-left titlebar dot.
// ServiceState 表示驱动标题栏左上角 5.5px 服务状态点的三种 AAF 伴侣连接状态。
type ServiceState string

// Canonical AAF service states matching Titlebar.tsx ("online" | "unconfigured" | "error").
// 与前端 Titlebar.tsx 对齐的标准 AAF 服务状态常量。
const (
	StateOnline       ServiceState = "online"
	StateUnconfigured ServiceState = "unconfigured"
	StateError        ServiceState = "error"
)

// Discovery mode identifiers persisted in desktop settings.
// 保存在桌面设置中的 AAF 运行时路径发现模式常量。
const (
	ModeAuto   = "auto"
	ModeCustom = "custom"
)

// Default network and heartbeat timing parameters for loopback AAF communication.
// AAF 本机环回通信与轻量心跳的默认超时及周期常量。
const (
	DefaultProbeTimeout      = 800 * time.Millisecond
	DefaultEmitTimeout       = 800 * time.Millisecond
	DefaultHeartbeatInterval = 10 * time.Second
	DefaultAdapterName       = "wittyworkgo"
)

var (
	// ErrNonLoopback indicates a runtime.json file pointed at a non-loopback address and was rejected for SSRF safety.
	// ErrNonLoopback 表示 runtime.json 指向了非本机环回地址，已因 SSRF 防护拦截。
	ErrNonLoopback = errors.New("aaf runtime address must be loopback")

	// ErrInvalidRuntime indicates runtime.json could not be parsed or lacked required fields.
	// ErrInvalidRuntime 表示 runtime.json 格式非法或缺少必要字段。
	ErrInvalidRuntime = errors.New("invalid aaf runtime descriptor")
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// ActivePack mirrors the activePack object inside AAF's runtime.json descriptor.
// ActivePack 对应本机 AAF runtime.json 中的当前激活形象包元数据。
type ActivePack struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// InstalledPack summarizes one locally discovered AAF avatar pack and its safe static avatar route.
// InstalledPack 描述一个本机扫描到的 AAF 形象包及其受控静态头像访问路由。
type InstalledPack struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	AvatarURL string `json:"avatarUrl"`
}

// RuntimeFile models the on-disk %LOCALAPPDATA%\AAF\runtime.json schema (protocolVersion 1.0).
// RuntimeFile 对应本机 %LOCALAPPDATA%\AAF\runtime.json 文件结构（注意 Token 严禁出 Go 进程）。
type RuntimeFile struct {
	ProtocolVersion string      `json:"protocolVersion"`
	Addr            string      `json:"addr"`
	Token           string      `json:"token"`
	PID             int         `json:"pid"`
	ActivePack      *ActivePack `json:"activePack,omitempty"`
}

// Status is the redacted frontend-safe DTO returned to Wails/React (never exposes Bearer tokens).
// Status 是返回给前端的脱敏 AAF 状态 DTO（绝不暴露 Bearer Token）。
type Status struct {
	ServiceState   ServiceState    `json:"serviceState"`
	Enabled        bool            `json:"enabled"`
	Mode           string          `json:"mode"`
	ResolvedPath   string          `json:"resolvedPath"`
	CustomPath     string          `json:"customPath"`
	Addr           string          `json:"addr,omitempty"`
	PID            int             `json:"pid,omitempty"`
	ActivePack     *ActivePack     `json:"activePack,omitempty"`
	InstalledPacks []InstalledPack `json:"installedPacks,omitempty"`
	ErrorText      string          `json:"errorText,omitempty"`
}

// SessionStateEvent is the strongly-typed payload emitted to AAF when a session changes state.
// SessionStateEvent 是在会话状态跃迁时推送给外部 AAF 运行时的强类型事件负载。
type SessionStateEvent struct {
	Adapter   string `json:"adapter"`
	SessionID string `json:"sessionId"`
	State     string `json:"state"`
	Title     string `json:"title,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// Config configures a Bridge instance with optional injectable hooks for deterministic unit tests.
// Config 配置 AAF Bridge 实例（支持注入发现路径、HTTP 客户端与状态回调以便隔离单测）。
type Config struct {
	Enabled         bool
	Mode            string
	CustomPath      string
	DefaultPathFunc func() string
	HTTPClient      *http.Client
	Locale          *locale.Locale
	OnStatus        func(Status)
	OnConfigSaved   func(enabled bool, mode, customPath string)
}

// Bridge manages auto-discovery, loopback health probing, heartbeat, and session state forwarding to AAF.
// Bridge 负责外部 AAF 伴侣的自动发现、环回探活、轻量心跳与多会话状态上报，可直接作为 Wails Service 注册。
type Bridge struct {
	defaultPathFn func() string
	httpClient    *http.Client
	loc           *locale.Locale
	onStatus      func(Status)
	onConfigSaved func(enabled bool, mode, customPath string)

	mu            sync.Mutex
	gen           uint64
	enabled       bool
	mode          string
	customPath    string
	lastStatus    Status
	activeAddr    string
	activeToken   string
	stopHeartbeat context.CancelFunc
	closed        bool
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewBridge constructs an AAF Bridge with safe defaults and a short-timeout loopback HTTP client.
// NewBridge 构造具备默认短超时环回客户端与防 SSRF 保护的 AAF Bridge 实例。
func NewBridge(cfg Config) *Bridge {
	mode := normalizeMode(cfg.Mode)
	defaultPathFn := cfg.DefaultPathFunc
	if defaultPathFn == nil {
		defaultPathFn = DefaultRuntimePath
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: DefaultProbeTimeout,
			Transport: &http.Transport{
				Proxy: nil,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	b := &Bridge{
		defaultPathFn: defaultPathFn,
		httpClient:    httpClient,
		loc:           cfg.Locale,
		onStatus:      cfg.OnStatus,
		onConfigSaved: cfg.OnConfigSaved,
		enabled:       cfg.Enabled,
		mode:          mode,
		customPath:    strings.TrimSpace(cfg.CustomPath),
	}
	b.lastStatus = Status{
		ServiceState: StateUnconfigured,
		Enabled:      b.enabled,
		Mode:         b.mode,
		CustomPath:   b.customPath,
	}
	return b
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Status returns the most recently probed AAF status without performing network I/O.
// Status 返回最近一次探活缓存的 AAF 状态快照（不触发网络 I/O）。
func (b *Bridge) Status() Status {
	b.mu.Lock()
	st := cloneStatus(b.lastStatus)
	b.mu.Unlock()
	return st
}

// Probe discovers runtime.json, enforces loopback-only addressing, checks endpoint reachability, and notifies listeners.
// Probe 读取 runtime.json、校验本机环回地址并执行轻量探活，同时更新缓存与通知前端状态点。
func (b *Bridge) Probe(ctx context.Context) Status {
	b.mu.Lock()
	probeGen := b.gen
	enabled := b.enabled
	mode := b.mode
	customPath := b.customPath
	b.mu.Unlock()

	resolvedPath := b.resolveDescriptorPath(mode, customPath)
	baseDir := ""
	if resolvedPath != "" {
		baseDir = filepath.Dir(resolvedPath)
	} else {
		baseDir = DefaultBaseDir()
	}
	st := Status{
		ServiceState:   StateUnconfigured,
		Enabled:        enabled,
		Mode:           mode,
		ResolvedPath:   resolvedPath,
		CustomPath:     customPath,
		InstalledPacks: DiscoverLocalPacks(baseDir),
	}

	if !enabled {
		return b.commitStatus(probeGen, st, "", "")
	}
	if resolvedPath == "" {
		return b.commitStatus(probeGen, st, "", "")
	}

	rt, err := ReadRuntimeFile(resolvedPath)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			if mode == ModeCustom {
				st.ServiceState = StateError
				st.ErrorText = b.formatUnreachable(err.Error())
			}
			return b.commitStatus(probeGen, st, "", "")
		}
		st.ServiceState = StateError
		st.ErrorText = b.formatUnreachable(err.Error())
		return b.commitStatus(probeGen, st, "", "")
	}

	cleanAddr, err := ValidateLoopbackAddr(rt.Addr)
	if err != nil {
		st.ServiceState = StateError
		st.ErrorText = b.formatNonLoopback(rt.Addr)
		return b.commitStatus(probeGen, st, "", "")
	}

	probeCtx, cancel := context.WithTimeout(ctx, DefaultProbeTimeout)
	defer cancel()
	if err := probeHTTP(probeCtx, b.httpClient, cleanAddr, rt.Token); err != nil {
		st.ServiceState = StateError
		st.Addr = cleanAddr
		st.PID = rt.PID
		st.ErrorText = b.formatUnreachable(err.Error())
		return b.commitStatus(probeGen, st, "", "")
	}

	st.ServiceState = StateOnline
	st.Addr = cleanAddr
	st.PID = rt.PID
	st.ActivePack = cloneActivePack(rt.ActivePack)
	return b.commitStatus(probeGen, st, cleanAddr, rt.Token)
}

// SetEnabled toggles desktop companion linkage and immediately re-probes or enters standby.
// SetEnabled 切换外部 AAF 桌面伴侣联动开关，并立即重探或进入未启用待机态。
func (b *Bridge) SetEnabled(ctx context.Context, enabled bool) Status {
	b.mu.Lock()
	b.gen++
	b.enabled = enabled
	mode := b.mode
	customPath := b.customPath
	onSave := b.onConfigSaved
	b.mu.Unlock()

	if onSave != nil {
		onSave(enabled, mode, customPath)
	}
	return b.Probe(ctx)
}

// SetConfig updates AAF discovery mode ("auto" or "custom") and optional custom path, then re-probes immediately.
// SetConfig 更新 AAF 路径发现模式（auto / custom）与自定义路径并立刻重新探活。
func (b *Bridge) SetConfig(ctx context.Context, mode, customPath string) Status {
	normMode := normalizeMode(mode)
	cleanCustom := strings.TrimSpace(customPath)

	b.mu.Lock()
	b.gen++
	b.mode = normMode
	b.customPath = cleanCustom
	enabled := b.enabled
	onSave := b.onConfigSaved
	b.mu.Unlock()

	if onSave != nil {
		onSave(enabled, normMode, cleanCustom)
	}
	return b.Probe(ctx)
}

// Configure atomically applies enabled, mode, and customPath from persisted settings with a single Probe and no save echo.
// Configure 从持久化设置同步应用全部 AAF 配置，仅触发单次探活且不反向回调落盘钩子。
func Configure(b *Bridge, ctx context.Context, enabled bool, mode, customPath string) Status {
	if b == nil {
		return Status{}
	}
	normMode := normalizeMode(mode)
	cleanCustom := strings.TrimSpace(customPath)

	b.mu.Lock()
	b.gen++
	b.enabled = enabled
	b.mode = normMode
	b.customPath = cleanCustom
	b.mu.Unlock()

	return b.Probe(ctx)
}

// SetConfigSavedHook attaches or replaces the persistence callback invoked after direct SetEnabled/SetConfig calls.
// SetConfigSavedHook 绑定或替换直接调用 SetEnabled/SetConfig 后触发的配置持久化回调。
func SetConfigSavedHook(b *Bridge, fn func(enabled bool, mode, customPath string)) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.onConfigSaved = fn
	b.mu.Unlock()
}

// SessionNotifier adapts a Bridge into a non-Wails session state notifier so EmitSessionState is never bound to WebView JS.
// SessionNotifier 将 Bridge 适配为纯 Go 会话状态上报器，避免 EmitSessionState 暴露给前端 WebView JS。
type SessionNotifier struct {
	bridge *Bridge
}

// NewSessionNotifier creates a SessionNotifier forwarding session transitions to b.
// NewSessionNotifier 构造指向指定 Bridge 的内部会话状态上报器。
func NewSessionNotifier(b *Bridge) *SessionNotifier {
	return &SessionNotifier{bridge: b}
}

// EmitSessionState forwards a session state transition to AAF using a short-timeout loopback POST.
// Errors are intentionally non-fatal so companion connectivity never stalls conversation streaming.
// EmitSessionState 以短超时环回 POST 将会话状态跃迁上报给 AAF（非致命上报，绝不阻塞主对话流）。
func (n *SessionNotifier) EmitSessionState(ctx context.Context, sid, state, title, detail string) {
	if n == nil || n.bridge == nil {
		return
	}
	EmitSessionState(n.bridge, ctx, sid, state, title, detail)
}

// EmitSessionState forwards a session state transition to AAF using a short-timeout loopback POST.
// EmitSessionState 以短超时环回 POST 将会话状态跃迁上报给 AAF（非致命上报，绝不阻塞主对话流）。
func EmitSessionState(b *Bridge, ctx context.Context, sid, state, title, detail string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	enabled := b.enabled
	addr := b.activeAddr
	token := b.activeToken
	online := b.lastStatus.ServiceState == StateOnline
	b.mu.Unlock()

	if !enabled || !online || addr == "" {
		return
	}

	evt := SessionStateEvent{
		Adapter:   DefaultAdapterName,
		SessionID: strings.TrimSpace(sid),
		State:     strings.TrimSpace(state),
		Title:     strings.TrimSpace(title),
		Detail:    strings.TrimSpace(detail),
	}
	emitCtx, cancel := context.WithTimeout(ctx, DefaultEmitTimeout)
	defer cancel()
	_ = postEventHTTP(emitCtx, b.httpClient, addr, token, evt)
}

// StartHeartbeat begins periodic background AAF health probes until ctx cancels or Close is called.
// StartHeartbeat 启动后台周期性 AAF 轻量探活（仅在启用时探测），直到上下文取消或调用 Close。
func StartHeartbeat(b *Bridge, ctx context.Context, interval time.Duration) {
	if b == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultHeartbeatInterval
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	if b.stopHeartbeat != nil {
		b.stopHeartbeat()
	}
	hbCtx, cancel := context.WithCancel(ctx)
	b.stopHeartbeat = cancel
	b.mu.Unlock()

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				b.mu.Lock()
				enabled := b.enabled
				b.mu.Unlock()
				if enabled {
					b.Probe(hbCtx)
				}
			}
		}
	}()
}

// Close halts background heartbeat probes cleanly and clears in-memory credentials.
// Close 优雅停止后台心跳协程并清空内存中的环回令牌缓存。
func Close(b *Bridge) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	b.gen++
	b.closed = true
	stop := b.stopHeartbeat
	b.stopHeartbeat = nil
	b.activeToken = ""
	b.activeAddr = ""
	b.mu.Unlock()

	if stop != nil {
		stop()
	}
	return nil
}

// commitStatus stores the latest redacted status when expectedGen still matches the active configuration generation and notifies observers.
// commitStatus 仅在配置代数 expectedGen 未过期时写入最新脱敏状态与内存凭据，防止并发旧探活结果回写覆盖新配置。
func (b *Bridge) commitStatus(expectedGen uint64, st Status, addr, token string) Status {
	b.mu.Lock()
	if b.closed || b.gen != expectedGen {
		cur := cloneStatus(b.lastStatus)
		b.mu.Unlock()
		return cur
	}
	b.lastStatus = cloneStatus(st)
	b.activeAddr = addr
	b.activeToken = token
	cb := b.onStatus
	b.mu.Unlock()

	if cb != nil {
		cb(cloneStatus(st))
	}
	return cloneStatus(st)
}

// resolveDescriptorPath determines which runtime.json path should be read for the active mode.
// resolveDescriptorPath 根据当前模式（自动/自定义）解析应读取的 runtime.json 路径。
func (b *Bridge) resolveDescriptorPath(mode, customPath string) string {
	if mode == ModeCustom {
		return strings.TrimSpace(customPath)
	}
	return strings.TrimSpace(b.defaultPathFn())
}

// formatNonLoopback renders a localized error message when runtime.json specifies a non-loopback host.
// formatNonLoopback 渲染非环回地址被拦截时的本地化错误文案。
func (b *Bridge) formatNonLoopback(addr string) string {
	if b.loc != nil {
		return b.loc.Text("desktop.err.aaf_non_loopback", locale.NewArg("addr", addr))
	}
	return ErrNonLoopback.Error() + ": " + addr
}

// formatUnreachable renders a localized error message when AAF cannot be reached.
// formatUnreachable 渲染 AAF 伴侣不可达或解析失败时的本地化错误文案。
func (b *Bridge) formatUnreachable(detail string) string {
	if b.loc != nil {
		return b.loc.Text("desktop.err.aaf_unreachable", locale.NewArg("detail", detail))
	}
	return detail
}

//endregion -----------------------------------------------------------------
// region Helpers -----------------------------------------------------------

// normalizeMode coerces mode into ModeAuto or ModeCustom.
// normalizeMode 将发现模式规范化为 auto 或 custom。
func normalizeMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), ModeCustom) {
		return ModeCustom
	}
	return ModeAuto
}

// cloneActivePack returns a shallow copy of an optional ActivePack pointer.
// cloneActivePack 拷贝可选的 ActivePack 指针以避免跨 goroutine 共享可变引用。
func cloneActivePack(p *ActivePack) *ActivePack {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

// cloneStatus returns a defensive copy of Status.
// cloneStatus 返回 Status 的深拷贝副本。
func cloneStatus(st Status) Status {
	st.ActivePack = cloneActivePack(st.ActivePack)
	if len(st.InstalledPacks) > 0 {
		cp := make([]InstalledPack, len(st.InstalledPacks))
		copy(cp, st.InstalledPacks)
		st.InstalledPacks = cp
	}
	return st
}

//endregion -----------------------------------------------------------------
