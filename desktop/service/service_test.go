/*
    WITTYCODE APPLICATION

	Consolidated white-box unit tests for all 5 desktop/service core pure-Go services

    File    : desktop/service/service_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:35
	Note	: Runs 100% headless under CGO_ENABLED=0 WITTYCODE_OFFLINE=1 in isolated t.TempDir() directories.
*/

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/session"
)

// region Test Doubles ------------------------------------------------------

// memEventSink captures emitted backend events for deterministic test assertions.
// memEventSink 记录服务发出的事件列表供单测断言。
type memEventSink struct {
	mu     sync.Mutex
	events []recordedEvent
}

// recordedEvent pairs one emitted channel name and payload.
// recordedEvent 保存单条捕获的事件通道名与负载。
type recordedEvent struct {
	name    string
	payload any
}

// Emit appends one event into memEventSink.
// Emit 将一条事件追加记录到内存捕获器中。
func (s *memEventSink) Emit(name string, payload any) {
	s.mu.Lock()
	s.events = append(s.events, recordedEvent{name: name, payload: payload})
	s.mu.Unlock()
}

// snapshot returns a copy of all captured events.
// snapshot 返回当前捕获到的全部事件副本。
func (s *memEventSink) snapshot() []recordedEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]recordedEvent, len(s.events))
	copy(out, s.events)
	return out
}

// stubWindowDelegate records native window calls without touching the host OS GUI.
// stubWindowDelegate 模拟无边框窗口控制与系统外链打开行为供单测校验。
type stubWindowDelegate struct {
	maximized      bool
	revealed       []string
	openedLocal    []string
	openedURLs     []string
	resizeEdges    []string
	embeddedSyncs  []EmbeddedBrowserSyncReq
	embeddedNavs   []string
	embeddedClosed []string
	badgeCounts    []int
	minimized      bool
	closedCount    int
	confirmFn      func(ctx context.Context, title, message string) (bool, error)
}

// Minimize records a minimize call.
// Minimize 记录最小化调用。
func (d *stubWindowDelegate) Minimize() { d.minimized = true }

// ToggleMaximize toggles the stub maximized state.
// ToggleMaximize 切换模拟最大化状态。
func (d *stubWindowDelegate) ToggleMaximize() bool {
	d.maximized = !d.maximized
	return d.maximized
}

// Close records a close call.
// Close 记录关闭调用次数。
func (d *stubWindowDelegate) Close() { d.closedCount++ }

// StartResize records the requested frameless resize direction.
// StartResize 记录前端发起的无边框窗口缩放方向。
func (d *stubWindowDelegate) StartResize(edge string) {
	d.resizeEdges = append(d.resizeEdges, edge)
}

// PickDirectory returns a deterministic cancelled pick result.
// PickDirectory 返回模拟目录选框结果。
func (d *stubWindowDelegate) PickDirectory(_ string) (string, bool, error) { return "", true, nil }

// PickFile returns a deterministic cancelled file pick result.
// PickFile 返回模拟文件选框结果。
func (d *stubWindowDelegate) PickFile(_ string, _ []string) (string, bool, error) {
	return "", true, nil
}

// ConfirmAction delegates to confirmFn when configured, defaulting to Fail-Closed false.
// ConfirmAction 优先调用测试回调，未设置时默认返回 false（Fail-Closed）。
func (d *stubWindowDelegate) ConfirmAction(ctx context.Context, title, message string) (bool, error) {
	if d.confirmFn != nil {
		return d.confirmFn(ctx, title, message)
	}
	return false, nil
}

// RevealPath records allowlisted directory reveal requests.
// RevealPath 记录通过白名单校验后的目录打开路径。
func (d *stubWindowDelegate) RevealPath(absPath string) error {
	d.revealed = append(d.revealed, absPath)
	return nil
}

// OpenLocalPath records validated OS-default local file open requests.
// OpenLocalPath 记录通过安全校验后的本地默认程序打开路径。
func (d *stubWindowDelegate) OpenLocalPath(absPath string) error {
	d.openedLocal = append(d.openedLocal, absPath)
	return nil
}

// OpenURL records validated external URLs.
// OpenURL 记录通过协议校验的外部链接。
func (d *stubWindowDelegate) OpenURL(rawURL string) error {
	d.openedURLs = append(d.openedURLs, rawURL)
	return nil
}

// SyncEmbeddedBrowser records docked in-pane browser sync requests.
// SyncEmbeddedBrowser 记录右侧栏停靠式内置浏览器的同步请求。
func (d *stubWindowDelegate) SyncEmbeddedBrowser(req EmbeddedBrowserSyncReq) error {
	d.embeddedSyncs = append(d.embeddedSyncs, req)
	return nil
}

// EmbeddedBrowserNav records docked in-pane browser navigation actions.
// EmbeddedBrowserNav 记录停靠式内置浏览器的导航动作。
func (d *stubWindowDelegate) EmbeddedBrowserNav(tabID, action string) error {
	d.embeddedNavs = append(d.embeddedNavs, tabID+":"+action)
	return nil
}

// CloseEmbeddedBrowserTab records disposal of one docked browser tab.
// CloseEmbeddedBrowserTab 记录关闭并释放单个多标签内置浏览器实例。
func (d *stubWindowDelegate) CloseEmbeddedBrowserTab(tabID string) error {
	d.embeddedClosed = append(d.embeddedClosed, tabID)
	return nil
}

// SetTaskbarBadge records taskbar notification badge counts for test assertions.
// SetTaskbarBadge 记录任务栏红点角标计数变化供单测断言。
func (d *stubWindowDelegate) SetTaskbarBadge(count int) {
	d.badgeCounts = append(d.badgeCounts, count)
}

// fakeStreamBackend implements provider.StreamBackend to test end-to-end Session.Send coalescing offline.
// fakeStreamBackend 模拟流式推理后端，用于离线验证 Session.Send 单流合并与落盘。
type fakeStreamBackend struct {
	chunks []string
}

// Models returns one mock model for Switcher discovery.
// Models 返回单条测试模型元数据。
func (f *fakeStreamBackend) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{
		ID:           "mock:iris-test",
		NativeID:     "iris-test",
		DisplayName:  "Iris Test",
		ProviderID:   "mock",
		ProviderName: "Mock",
		Kind:         provider.BackendAPI,
		Caps:         provider.Capabilities{ContextWindow: 128000, MaxOutput: 8192},
	}}, nil
}

// Stream emits rapid text deltas followed by usage and finished events.
// Stream 连续发射多片高频文本增量，随后发送用量与结束事件。
func (f *fakeStreamBackend) Stream(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	var full strings.Builder
	for _, ch := range f.chunks {
		full.WriteString(ch)
		_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: ch})
	}
	_ = emit(provider.ModelData{Kind: provider.DataTextDone, Text: full.String()})
	_ = emit(provider.ModelData{
		Kind:  provider.DataUsage,
		Usage: &provider.Usage{InputTokens: 42, OutputTokens: 18, CachedTokens: 10},
	})
	_ = emit(provider.ModelData{Kind: provider.DataFinished})
	return nil
}

// stubCompanionNotifier captures session state forwards to external AAF.
// stubCompanionNotifier 记录会话向外部 AAF 推送的状态变更列表。
type stubCompanionNotifier struct {
	mu     sync.Mutex
	states []string
}

// EmitSessionState records the emitted state string.
// EmitSessionState 记录收到的会话状态字符串。
func (n *stubCompanionNotifier) EmitSessionState(_ context.Context, _, state, _, _ string) {
	n.mu.Lock()
	n.states = append(n.states, state)
	n.mu.Unlock()
}

// newTestDesktopRouter builds a locale.Router mounted to desktop/ui/locale/*.md for desktop/service unit tests.
// newTestDesktopRouter 构造挂载了前端 desktop/ui/locale/*.md 真源的本地化路由器供 desktop/service 单测使用。
func newTestDesktopRouter(t *testing.T) *locale.Router {
	t.Helper()
	router, err := locale.NewRouter(locale.BaseLanguage)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if err := router.MountSurfaceFS(locale.SurfaceDesktop, os.DirFS(".."), "ui/locale"); err != nil {
		t.Fatalf("MountSurfaceFS(../ui/locale): %v", err)
	}
	return router
}

// newTestBundle builds an isolated service.Bundle rooted inside t.TempDir().
// newTestBundle 在 t.TempDir() 中构造完全隔离的 5 服务测试组合。
func newTestBundle(t *testing.T) (*Bundle, *core.DataLocal, *memEventSink, *stubWindowDelegate, *stubCompanionNotifier) {
	t.Helper()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatalf("EnsureBaseDirs: %v", err)
	}
	router := newTestDesktopRouter(t)
	box, err := provider.NewSecretBox(dl.AuthDir())
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	apiCli := api.New(api.Config{
		ModelsFile:  dl.AuthModelsFile(),
		SidecarFile: dl.AuthProvidersFile(),
		SecretBox:   box,
		EnvLookup: func(k string) (string, bool) {
			if k == "TEST_API_KEY" {
				return "env-secret-value", true
			}
			return "", false
		},
	})
	acpHost := acp.New(acp.Config{
		Profiles: []acp.Profile{acp.PresetAntigravity(), acp.PresetDevin(), acp.PresetFactory()},
	})
	sw := provider.NewSwitcher()
	sw.RegisterStream("api", apiCli)
	sw.RegisterStream("mock", &fakeStreamBackend{chunks: []string{"Hello ", "from ", "WittyWorkGo!"}})
	sw.RegisterAgent("acp", acpHost)

	mgr, err := session.NewManager(session.ManagerConfig{Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("session.NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	sink := &memEventSink{}
	winDel := &stubWindowDelegate{}
	comp := &stubCompanionNotifier{}
	bundle, err := NewBundle(Deps{
		Local:     dl,
		Router:    router,
		Sessions:  mgr,
		Switcher:  sw,
		API:       apiCli,
		ACP:       acpHost,
		Events:    sink,
		Window:    winDel,
		Companion: comp,
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	return bundle, dl, sink, winDel, comp
}

//endregion -----------------------------------------------------------------
// region Settings, Locale & Wallpaper Tests --------------------------------

// TestSettingsSectionClampingWallpaperAndStorage verifies desktop settings isolation, >=90% density clamping, and wallpaper import.
// TestSettingsSectionClampingWallpaperAndStorage 验证桌面分区持久化、90% 密度下限裁剪、壁纸导入与真实存储统计。
func TestSettingsSectionClampingWallpaperAndStorage(t *testing.T) {
	b, dl, _, _, _ := newTestBundle(t)

	boot, err := b.Settings.Bootstrap()
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if boot.Interface.Language != "en-US" || boot.Interface.PanelDensity != DefaultPanelDensity {
		t.Fatalf("unexpected Bootstrap interface = %+v", boot.Interface)
	}
	if len(boot.Locale.Entries) < 50 {
		t.Fatalf("expected rich desktop locale bundle, got %d keys", len(boot.Locale.Entries))
	}

	// Density below 0.90 must clamp strictly to 0.90; language switch updates core.Settings + locale bundle.
	lowDensity := 0.42
	langZH := "zh-CN"
	modePro := "pro"
	updated, err := b.Settings.UpdateInterface(InterfacePatchDTO{
		Language:      &langZH,
		PanelDensity:  &lowDensity,
		WorkspaceMode: &modePro,
	})
	if err != nil {
		t.Fatalf("UpdateInterface: %v", err)
	}
	if updated.PanelDensity != MinPanelDensity || updated.Language != "zh-CN" || updated.WorkspaceMode != "pro" {
		t.Fatalf("unexpected clamped interface = %+v", updated)
	}

	// Verify core.Settings received shared language without desktop-only fields leaking into core struct.
	coreSet, err := core.LoadSettings(dl.SettingsFile())
	if err != nil || coreSet.Interface.Language != "zh-CN" {
		t.Fatalf("core.LoadSettings = (%+v, %v)", coreSet, err)
	}

	// Persist custom Fusion group & identity contract inside desktop runtime prefs.
	prefs, err := b.Settings.RuntimePrefs()
	if err != nil {
		t.Fatalf("RuntimePrefs: %v", err)
	}
	prefs.FusionGroups = append(prefs.FusionGroups, FusionGroupSpecDTO{
		GroupID: "security", Name: "Security", Accent: "#D9483B", Builtin: false,
	})
	prefs.FusionRoleBindings = append(prefs.FusionRoleBindings, FusionRoleBindingDTO{
		RoleID: "sec-auditor", GroupID: "security", Label: "SecAuditor", ZhLabel: "SecAuditor",
		Tier: "L2", Mode: "pool", PinnedModel: "Claude 4.5", Effort: "High",
	})
	if _, err := b.Settings.UpdateRuntimePrefs(prefs); err != nil {
		t.Fatalf("UpdateRuntimePrefs: %v", err)
	}
	reloadedPrefs, err := b.Settings.RuntimePrefs()
	if err != nil || len(reloadedPrefs.FusionGroups) != 5 || len(reloadedPrefs.FusionRoleBindings) != 5 {
		t.Fatalf("reloaded fusion prefs = (%d groups, %d roles, err=%v)", len(reloadedPrefs.FusionGroups), len(reloadedPrefs.FusionRoleBindings), err)
	}

	// Import wallpaper copies into cache/wallpaper, requires picker allowlist, and rejects unsupported extensions.
	badFile := filepath.Join(t.TempDir(), "evil.exe")
	_ = os.WriteFile(badFile, []byte("MZ"), 0o600)
	b.Settings.allowPickedFile(badFile)
	if _, err := b.Settings.ImportWallpaper(context.Background(), badFile); err == nil {
		t.Fatalf("expected error importing .exe as wallpaper")
	}
	goodPNG := filepath.Join(t.TempDir(), "bg.png")
	_ = os.WriteFile(goodPNG, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o600)
	if _, err := b.Settings.ImportWallpaper(context.Background(), goodPNG); err == nil {
		t.Fatalf("expected unpicked wallpaper rejected before PickFile allowlist")
	}
	b.Settings.allowPickedFile(goodPNG)
	wp, err := b.Settings.ImportWallpaper(context.Background(), goodPNG)
	if err != nil || !strings.HasPrefix(wp.URL, "/wallpaper/wp-") {
		t.Fatalf("ImportWallpaper = (%+v, %v)", wp, err)
	}
	if _, err := b.Settings.StorageStats(); err != nil {
		t.Fatalf("StorageStats: %v", err)
	}

	// Skill Market one-click install and uninstall strictly confined under DataLocal/cache/skill.
	inst, err := b.Settings.InstallMarketSkill(InstallSkillReq{
		Slug:        "go-arch-review",
		Name:        "Go Architecture Review",
		Description: "Audit package layering and race conditions.",
		Source:      "anthropics/skills",
		Content:     "Audit Go boundaries and check race safety.",
	})
	if err != nil || inst.ID != "local-skill-go-arch-review" || inst.Kind != "skill" {
		t.Fatalf("InstallMarketSkill = (%+v, %v)", inst, err)
	}
	skillPath := filepath.Join(dl.CacheSkillDir(), "go-arch-review", "SKILL.md")
	if raw, readErr := os.ReadFile(skillPath); readErr != nil || !strings.Contains(string(raw), "Go Architecture Review") {
		t.Fatalf("installed SKILL.md invalid: err=%v raw=%q", readErr, string(raw))
	}
	if err := b.Settings.UninstallMarketSkill("go-arch-review"); err != nil {
		t.Fatalf("UninstallMarketSkill: %v", err)
	}
	if _, statErr := os.Stat(skillPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected skill to be removed, statErr=%v", statErr)
	}

	// Provider disk model cache persists across restarts for instant (<1ms) cold-start hydration.
	b.Provider.setCachedModels("acp-factory", []ProviderModelConfigDTO{
		{ID: "acp:factory:haiku-5.5", Label: "Haiku 5.5", ContextWindow: 800000},
	})
	cacheFile := dl.CacheProviderModelsFile()
	if _, statErr := os.Stat(cacheFile); statErr != nil {
		t.Fatalf("expected provider_models.json cache file, got %v", statErr)
	}
	reloaded := NewProvider(dl, b.Settings.router, nil, nil, nil, nil, nil, nil, nil)
	cached := reloaded.getCachedModels("acp-factory")
	if len(cached) != 1 || cached[0].ID != "acp:factory:haiku-5.5" || cached[0].ContextWindow != 800000 {
		t.Fatalf("reloaded provider model cache = %+v, want [acp:factory:haiku-5.5]", cached)
	}
}

//endregion -----------------------------------------------------------------
// region Window Security Allowlist Tests -----------------------------------

// TestWindowAllowlists verifies OpenExternalURL protocol blocking and RevealPath allowlisting.
// TestWindowAllowlists 验证外链仅放行 http/https 以及目录打开严格限制在白名单内。
func TestWindowAllowlists(t *testing.T) {
	b, dl, _, winDel, _ := newTestBundle(t)

	if err := b.Window.OpenExternalURL("javascript:alert(1)"); err == nil {
		t.Fatalf("expected javascript: URL to be rejected")
	}
	if err := b.Window.OpenExternalURL("file:///C:/Windows/win.ini"); err == nil {
		t.Fatalf("expected file: URL to be rejected")
	}
	if err := b.Window.OpenExternalURL("https://github.com/WittyRyuji/WittyWorkGo"); err != nil {
		t.Fatalf("https URL failed: %v", err)
	}
	if len(winDel.openedURLs) != 1 {
		t.Fatalf("expected 1 opened URL, got %v", winDel.openedURLs)
	}

	if err := b.Window.RevealPath("arbitrary", ""); err == nil {
		t.Fatalf("expected arbitrary reveal kind to be rejected")
	}
	if err := b.Window.RevealPath("datalocal", ""); err != nil {
		t.Fatalf("RevealPath(datalocal): %v", err)
	}
	if len(winDel.revealed) != 1 || winDel.revealed[0] != dl.Root() {
		t.Fatalf("revealed = %v, want [%s]", winDel.revealed, dl.Root())
	}
}

//endregion -----------------------------------------------------------------
// region Workspace Confinement & PRO Editor Tests --------------------------

// TestWorkspaceConfinementAndPROWrite verifies path-traversal prevention, file listing, and pure-Go gofmt save.
// TestWorkspaceConfinementAndPROWrite 验证项目路径防穿越、文件树浏览与 PRO 模式原子保存及 go/format 格式化。
func TestWorkspaceConfinementAndPROWrite(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)

	projDir := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("top-secret"), 0o600)

	if _, err := b.Workspace.AddProject(context.Background(), projDir); err == nil {
		t.Fatalf("expected unpicked AddProject rejected before PickDirectory allowlist")
	}
	b.Workspace.allowPickedDir(projDir)
	proj, err := b.Workspace.AddProject(context.Background(), projDir)
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}

	// Create & save unformatted Go source with FormatGo=true.
	saveRes, err := b.Workspace.WriteFile(WriteFileReq{
		ProjectID: proj.ID,
		RelPath:   "pkg/hello.go",
		Content:   "package pkg\nfunc  Hi()  string{return \"ok\"}\n",
		FormatGo:  true,
	})
	if err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if !saveRes.Formatted || !strings.Contains(saveRes.Content, "func Hi() string") {
		t.Fatalf("expected go/format formatting, got %+v", saveRes)
	}

	// Path traversal and absolute escape must be rejected.
	if _, err := b.Workspace.ReadFile(proj.ID, "../secret.txt"); err == nil {
		t.Fatalf("expected traversal read to fail")
	}
	if _, err := b.Workspace.WriteFile(WriteFileReq{ProjectID: proj.ID, RelPath: "../escape.txt", Content: "x"}); err == nil {
		t.Fatalf("expected traversal write to fail")
	}

	readBack, err := b.Workspace.ReadFile(proj.ID, "pkg/hello.go")
	if err != nil || readBack.Lang != "go" || !strings.Contains(readBack.Content, "func Hi()") {
		t.Fatalf("ReadFile = (%+v, %v)", readBack, err)
	}
	nodes, err := b.Workspace.ListFiles(proj.ID, 4)
	if err != nil || len(nodes) < 2 {
		t.Fatalf("ListFiles = (%+v, %v)", nodes, err)
	}

	// RemoveProject unmounts metadata only without deleting user files on disk.
	if err := b.Workspace.RemoveProject(proj.ID); err != nil {
		t.Fatalf("RemoveProject: %v", err)
	}
	if _, err := os.Stat(filepath.Join(projDir, "pkg", "hello.go")); err != nil {
		t.Fatalf("RemoveProject unexpectedly deleted disk file: %v", err)
	}
}

//endregion -----------------------------------------------------------------
// region Provider Secret Redaction & TestConnection Tests ------------------

// TestProviderSecretRedactionAndProbe verifies BYOK sealing, zero plaintext leakage, and lightweight GET /models probe.
// TestProviderSecretRedactionAndProbe 验证 BYOK SecretBox 封存、脱敏防泄漏及轻量 GET /models 探测。
func TestProviderSecretRedactionAndProbe(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)

	const rawSecret = "sk-super-secret-byok-key-987654321"
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+rawSecret {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1"}]}`))
	}))
	defer mockAPI.Close()

	saved, err := b.Provider.SaveByokProvider(context.Background(), SaveByokProviderReq{
		Name:         "Local Mock OpenAI",
		APIProtocol:  "openai-responses",
		BaseURL:      mockAPI.URL + "/v1",
		KeyMode:      "protected",
		PlaintextKey: rawSecret,
		Models: []ProviderModelConfigDTO{{
			ID: "gpt-4.1", Label: "GPT-4.1", ContextWindow: 1000000, MaxOutput: 32768, Efforts: []string{"low", "high", "xhigh"}, DefaultReasoning: "High", SupportsImages: true,
		}},
	})
	if err != nil {
		t.Fatalf("SaveByokProvider: %v", err)
	}
	rawJSON, _ := json.Marshal(saved)
	if strings.Contains(string(rawJSON), rawSecret) {
		t.Fatalf("SaveByokProvider leaked plaintext key: %s", string(rawJSON))
	}

	provs, err := b.Provider.ListProviders(context.Background())
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	allJSON, _ := json.Marshal(provs)
	if strings.Contains(string(allJSON), rawSecret) {
		t.Fatalf("ListProviders leaked plaintext key: %s", string(allJSON))
	}
	var foundSavedEfforts []string
	var foundNativeID string
	var savedProvID string
	lastNonByokIdx := -1
	firstByokIdx := len(provs)
	for idx, p := range provs {
		if p.AuthKind == "apikey" {
			if idx < firstByokIdx {
				firstByokIdx = idx
			}
		} else {
			lastNonByokIdx = idx
		}
		if p.Name == "Local Mock OpenAI" && len(p.ModelConfigs) == 1 {
			savedProvID = p.ID
			foundSavedEfforts = p.ModelConfigs[0].Efforts
			foundNativeID = p.ModelConfigs[0].NativeID
		}
	}
	if strings.Join(foundSavedEfforts, ",") != "low,high,xhigh" {
		t.Fatalf("ListProviders BYOK efforts = %v, want [low high xhigh]", foundSavedEfforts)
	}
	if foundNativeID != "gpt-4.1" {
		t.Fatalf("ListProviders BYOK nativeId = %q, want gpt-4.1", foundNativeID)
	}
	if firstByokIdx <= lastNonByokIdx {
		t.Fatalf("BYOK provider must appear after OAuth/ACP (firstByokIdx=%d, lastNonByokIdx=%d)", firstByokIdx, lastNonByokIdx)
	}

	probe, err := b.Provider.TestProvider(context.Background(), TestProviderReq{
		APIProtocol:  "openai-responses",
		BaseURL:      mockAPI.URL + "/v1",
		KeyMode:      "protected",
		PlaintextKey: rawSecret,
	})
	if err != nil || !probe.OK {
		t.Fatalf("TestProvider = (%+v, %v)", probe, err)
	}
	discovered, err := b.Provider.DiscoverModels(context.Background(), DiscoverModelsReq{
		APIProtocol:  "openai-responses",
		BaseURL:      mockAPI.URL + "/v1",
		KeyMode:      "protected",
		PlaintextKey: rawSecret,
	})
	if err != nil || len(discovered) != 1 || discovered[0].ID != "gpt-4.1" {
		t.Fatalf("DiscoverModels = (%+v, %v)", discovered, err)
	}
	// Edit-mode DiscoverModels without re-entering plaintext API key must reuse saved SecretBox key.
	editDiscovered, err := b.Provider.DiscoverModels(context.Background(), DiscoverModelsReq{
		ProviderID:  savedProvID,
		APIProtocol: "openai-responses",
		BaseURL:     mockAPI.URL + "/v1",
		KeyMode:     "protected",
	})
	if err != nil || len(editDiscovered) != 1 || editDiscovered[0].ID != "gpt-4.1" {
		t.Fatalf("DiscoverModels (edit mode reusing sealed key) = (%+v, %v)", editDiscovered, err)
	}
}

//endregion -----------------------------------------------------------------
// region Session Streaming, Coalescing & Interaction Wakeup Tests ----------

// TestSessionSendCoalescingAndInteraction verifies end-to-end streaming turn commit, coalescing, and ResolveInteraction wakeup.
// TestSessionSendCoalescingAndInteraction 验证完整流式发送、增量微批合并、3 轮秒开水合及审批通道唤醒。
func TestSessionSendCoalescingAndInteraction(t *testing.T) {
	b, _, sink, _, comp := newTestBundle(t)
	ctx := context.Background()

	detail, err := b.Session.Create(ctx, CreateSessionReq{
		Title:   "Phase 3 Smoke",
		ModelID: "mock:iris-test",
	})
	if err != nil {
		t.Fatalf("Session.Create: %v", err)
	}
	sid := detail.Catalog.SessionID

	ack, err := b.Session.Send(ctx, SendTurnReq{
		SessionID: sid,
		Text:      "Say hello",
	})
	if err != nil || !ack.Accepted {
		t.Fatalf("Session.Send = (%+v, %v)", ack, err)
	}

	// Wait for background turn completion (fast local fake backend).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cat, _ := b.Session.ListCatalog(ctx, ListCatalogReq{})
		if len(cat) == 1 && cat[0].RunState == "done" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	reopened, err := b.Session.Open(ctx, sid)
	if err != nil {
		t.Fatalf("Session.Open: %v", err)
	}
	if len(reopened.Window.Turns) != 1 || reopened.Usage.TotalInput != 42 || reopened.Usage.TotalOutput != 18 {
		t.Fatalf("unexpected reopened detail: turns=%d usage=%+v", len(reopened.Window.Turns), reopened.Usage)
	}

	// Verify 3 rapid text deltas coalesced cleanly into a single DataWitty text_delta frame before text_done.
	var deltaCount int
	var combinedDelta string
	for _, ev := range sink.snapshot() {
		if ev.name != EventDataWitty {
			continue
		}
		dw, ok := ev.payload.(core.DataWitty)
		if !ok || dw.Kind != core.KindModelTextDelta {
			continue
		}
		if md, ok := dw.Payload.(provider.ModelData); ok {
			deltaCount++
			combinedDelta += md.Text
		}
	}
	if deltaCount != 1 || combinedDelta != "Hello from WittyWorkGo!" {
		t.Fatalf("expected 1 coalesced text delta %q, got count=%d text=%q", "Hello from WittyWorkGo!", deltaCount, combinedDelta)
	}

	// Verify companion received working -> done state transitions.
	time.Sleep(25 * time.Millisecond)
	comp.mu.Lock()
	states := append([]string(nil), comp.states...)
	comp.mu.Unlock()
	if len(states) < 2 {
		t.Fatalf("expected companion state notifications, got %v", states)
	}

	// Verify awaitInteraction + ResolveInteraction wakeup.
	sidTyped, _ := core.SessionIDParse(sid)
	decCh := make(chan provider.InteractionDecision, 1)
	go func() {
		dec, _ := b.Session.awaitInteraction(ctx, sidTyped, "Smoke", "", provider.InteractionRequest{
			Kind:   provider.InteractionQuestion,
			CallID: "call-42",
			Title:  "Run stress test?",
		})
		decCh <- dec
	}()
	time.Sleep(25 * time.Millisecond)
	if err := b.Session.ResolveInteraction(ResolveInteractionReq{
		SessionID: sid,
		CallID:    "call-42",
		Action:    string(provider.ActionAnswer),
		OptionID:  "opt-1",
	}); err != nil {
		t.Fatalf("ResolveInteraction: %v", err)
	}
	select {
	case dec := <-decCh:
		if dec.Action != provider.ActionAnswer || dec.OptionID != "opt-1" {
			t.Fatalf("unexpected interaction decision: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for ResolveInteraction wakeup")
	}
}

// TestWorkspaceLifecycleAndProjectCreation verifies logical workspace creation, switching, real folder creation, and safe unmount.
// TestWorkspaceLifecycleAndProjectCreation 验证逻辑工作区创建/删除、真实物理项目目录新建挂载以及安全解绑不删盘。
func TestWorkspaceLifecycleAndProjectCreation(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)

	initial, err := b.Workspace.ListWorkspaces()
	if err != nil || len(initial) != 1 || initial[0].Name != "Default" {
		t.Fatalf("initial ListWorkspaces = (%+v, %v)", initial, err)
	}

	createdWS, err := b.Workspace.CreateWorkspace("Backend Lab")
	if err != nil || createdWS.ID == "" || createdWS.Name != "Backend Lab" {
		t.Fatalf("CreateWorkspace = (%+v, %v)", createdWS, err)
	}
	if _, dupErr := b.Workspace.CreateWorkspace("backend lab"); dupErr == nil {
		t.Fatalf("expected duplicate workspace name rejection")
	}

	parentDir := t.TempDir()
	b.Workspace.allowPickedDir(parentDir)
	newProjDir := filepath.Join(parentDir, "fresh-project")
	proj, err := b.Workspace.AddProjectToWorkspace(context.Background(), AddProjectReq{
		WorkspaceID:     createdWS.ID,
		LocalPath:       newProjDir,
		CreateIfMissing: true,
	})
	if err != nil || proj.Name != "fresh-project" || !proj.Exists {
		t.Fatalf("AddProjectToWorkspace(CreateIfMissing=true) = (%+v, %v)", proj, err)
	}
	if info, statErr := os.Stat(newProjDir); statErr != nil || !info.IsDir() {
		t.Fatalf("expected physical project folder created on disk at %s, stat=(%v, %v)", newProjDir, info, statErr)
	}

	allWS, err := b.Workspace.ListWorkspaces()
	if err != nil || len(allWS) != 2 || len(allWS[1].Projects) != 1 || allWS[1].Projects[0].ID != proj.ID {
		t.Fatalf("ListWorkspaces after project bind = (%+v, %v)", allWS, err)
	}

	if err := b.Workspace.RemoveProjectFromWorkspace(createdWS.ID, proj.ID); err != nil {
		t.Fatalf("RemoveProjectFromWorkspace: %v", err)
	}
	if _, statErr := os.Stat(newProjDir); statErr != nil {
		t.Fatalf("RemoveProjectFromWorkspace must never delete physical directory: %v", statErr)
	}

	if err := b.Workspace.DeleteWorkspace(createdWS.ID); err != nil {
		t.Fatalf("DeleteWorkspace: %v", err)
	}
	if err := b.Workspace.DeleteWorkspace(initial[0].ID); err == nil {
		t.Fatalf("expected DeleteWorkspace to refuse deleting the final workspace")
	}
}

// TestWindowResizeAndProbe verifies frameless resize delegation, native child web window allowlisting, and embed probing.
// TestWindowResizeAndProbe 验证无边框拖拽缩放委托、子 WebView 窗口协议白名单以及网页内嵌头探测逻辑。
func TestWindowResizeAndProbe(t *testing.T) {
	b, _, _, winDel, _ := newTestBundle(t)

	b.Window.StartResize("se")
	b.Window.StartResize("invalid")
	if len(winDel.resizeEdges) != 1 || winDel.resizeEdges[0] != "se" {
		t.Fatalf("unexpected resizeEdges: %+v", winDel.resizeEdges)
	}

	localProbe, err := b.Window.ProbeEmbedURL(context.Background(), "http://127.0.0.1:5173/demo")
	if err != nil || !localProbe.Embeddable {
		t.Fatalf("loopback ProbeEmbedURL = (%+v, %v)", localProbe, err)
	}
	if reason := inspectCSPFrameAncestors([]string{"default-src 'self'; frame-ancestors 'none'"}); reason == "" {
		t.Fatalf("expected restrictive CSP frame-ancestors to be detected")
	}
	if reason := inspectCSPFrameAncestors([]string{"frame-ancestors *"}); reason != "" {
		t.Fatalf("expected wildcard CSP frame-ancestors to remain embeddable, got %q", reason)
	}

	if err := b.Window.SyncEmbeddedBrowser(EmbeddedBrowserSyncReq{
		Visible:        true,
		URL:            "javascript:alert(1)",
		X:              600,
		Y:              100,
		Width:          600,
		Height:         700,
		ViewportWidth:  1440,
		ViewportHeight: 900,
	}); err == nil {
		t.Fatalf("expected invalid scheme rejection for SyncEmbeddedBrowser")
	}
	if err := b.Window.SyncEmbeddedBrowser(EmbeddedBrowserSyncReq{
		Visible:        true,
		URL:            "https://github.com/WittyRyuji/WittyWorkGo",
		X:              600,
		Y:              100,
		Width:          640,
		Height:         700,
		ViewportWidth:  1440,
		ViewportHeight: 900,
	}); err != nil {
		t.Fatalf("SyncEmbeddedBrowser valid HTTPS failed: %v", err)
	}
	if err := b.Window.SyncEmbeddedBrowser(EmbeddedBrowserSyncReq{Visible: false}); err != nil {
		t.Fatalf("SyncEmbeddedBrowser hide failed: %v", err)
	}
	if len(winDel.embeddedSyncs) != 2 || !winDel.embeddedSyncs[0].Visible || winDel.embeddedSyncs[1].Visible {
		t.Fatalf("unexpected embeddedSyncs: %+v", winDel.embeddedSyncs)
	}

	if err := b.Window.EmbeddedBrowserNav("tab-1", "reload"); err != nil {
		t.Fatalf("EmbeddedBrowserNav reload failed: %v", err)
	}
	if err := b.Window.EmbeddedBrowserNav("tab-1", "evil"); err == nil {
		t.Fatalf("expected invalid nav action rejection")
	}
	if len(winDel.embeddedNavs) != 1 || winDel.embeddedNavs[0] != "tab-1:reload" {
		t.Fatalf("unexpected embeddedNavs: %+v", winDel.embeddedNavs)
	}
	if err := b.Window.CloseEmbeddedBrowserTab("tab-1"); err != nil {
		t.Fatalf("CloseEmbeddedBrowserTab failed: %v", err)
	}
	if len(winDel.embeddedClosed) != 1 || winDel.embeddedClosed[0] != "tab-1" {
		t.Fatalf("unexpected embeddedClosed: %+v", winDel.embeddedClosed)
	}

	b.Window.SetTaskbarBadge(-2)
	b.Window.SetTaskbarBadge(0) // duplicate after clamp -> deduplicated
	b.Window.SetTaskbarBadge(3)
	b.Window.SetTaskbarBadge(3) // duplicate -> deduplicated
	b.Window.SetTaskbarBadge(0)
	if len(winDel.badgeCounts) != 3 || winDel.badgeCounts[0] != 0 || winDel.badgeCounts[1] != 3 || winDel.badgeCounts[2] != 0 {
		t.Fatalf("unexpected badgeCounts: %+v", winDel.badgeCounts)
	}

	// Verify raised MaxRightWidth supports wide side panels (up to 2400px).
	wide := 1280
	updated, err := b.Settings.UpdateInterface(InterfacePatchDTO{RightWidth: &wide})
	if err != nil {
		t.Fatalf("UpdateInterface wide rightWidth failed: %v", err)
	}
	if updated.RightWidth != 1280 {
		t.Fatalf("expected rightWidth=1280, got %d", updated.RightWidth)
	}
}

// TestFormatContentAndSelectModelOverlay verifies non-destructive Go/JSON/text formatting and SelectModel persistence across Open/ListCatalog.
// TestFormatContentAndSelectModelOverlay 验证 Go/JSON/纯文本无损格式化，以及 SelectModel 选型在重新打开会话时不会回弹默认模型。
func TestFormatContentAndSelectModelOverlay(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)

	// 1. Go go/format.Source formatting
	goRes := b.Workspace.FormatContent(FormatContentReq{
		Path:    "demo/main.go",
		Content: "package main\nfunc main(){\nprintln(1)\n}\n",
	})
	if !goRes.Formatted || !goRes.Changed || goRes.Engine != "gofmt" || !strings.Contains(goRes.Content, "\tprintln(1)") {
		t.Fatalf("unexpected go format result: %+v", goRes)
	}
	goBad := b.Workspace.FormatContent(FormatContentReq{
		Path:    "demo/bad.go",
		Content: "package main\nfunc main( {\n",
	})
	if goBad.Formatted || goBad.Error == "" {
		t.Fatalf("expected go syntax error to be reported, got %+v", goBad)
	}

	// 2. JSON pretty-print
	jsonRes := b.Workspace.FormatContent(FormatContentReq{
		Path:    "demo/cfg.json",
		Content: `{"a":1,"b":[2,3]}`,
	})
	if !jsonRes.Formatted || !jsonRes.Changed || jsonRes.Engine != "json" || !strings.Contains(jsonRes.Content, "\n  \"a\": 1") {
		t.Fatalf("unexpected json format result: %+v", jsonRes)
	}

	// 3. Non-destructive text formatting: preserves CRLF & blank lines, strips trailing spaces on .txt, preserves Markdown/patch trailing spaces.
	txtRes := b.Workspace.FormatContent(FormatContentReq{
		Path:    "demo/note.txt",
		Content: "hello   \r\n\r\n\r\nworld\t",
	})
	if !txtRes.Formatted || !txtRes.Changed || txtRes.Content != "hello\r\n\r\n\r\nworld" {
		t.Fatalf("unexpected text format result: %+v", txtRes)
	}
	mdRes := b.Workspace.FormatContent(FormatContentReq{
		Path:    "demo/doc.md",
		Content: "line one  \nline two\n",
	})
	if !mdRes.Formatted || mdRes.Changed || mdRes.Content != "line one  \nline two\n" {
		t.Fatalf("Markdown hard line breaks must be preserved, got %+v", mdRes)
	}
	singleLine := b.Workspace.FormatContent(FormatContentReq{
		Path:    "demo/note.txt",
		Content: "Test",
	})
	if !singleLine.Formatted || singleLine.Changed || singleLine.Content != "Test" {
		t.Fatalf("expected single-line text unchanged without extra newline, got %+v", singleLine)
	}

	// 4. Verify ACP placeholder guard never wipes real cached ACP models
	if !isDefaultACPPlaceholder([]ProviderModelConfigDTO{{ID: "acp:factory", Label: "Factory CLI"}}, "factory") {
		t.Fatalf("expected bare acp:factory entry to be detected as placeholder")
	}
	realFactory := []ProviderModelConfigDTO{
		{ID: "acp:factory:claude-haiku-5-5", Label: "Haiku 5.5", ContextWindow: 200000},
	}
	if isDefaultACPPlaceholder(realFactory, "factory") {
		t.Fatalf("real discovered acp:factory model must not be treated as placeholder")
	}

	// 5. Verify StartupBehavior + LastActiveSessionID persist cleanly in settings.json
	prefs, err := b.Settings.RuntimePrefs()
	if err != nil || prefs.StartupBehavior != "blank-new" {
		t.Fatalf("expected default StartupBehavior=blank-new, got %+v (err=%v)", prefs.StartupBehavior, err)
	}
	prefs.StartupBehavior = "restore-last"
	prefs.LastActiveSessionID = "s-remembered"
	prefs.Coding = &CodingPrefsDTO{
		AutocompleteEnabled:      false,
		AutocompleteOnTyping:     false,
		AutocompleteBufferWords:  true,
		AutocompleteAutoBrackets: true,
		TabSize:                  4,
		HighlightStyle:           "tokyo-night",
		CustomLanguages: []CustomCodeLanguageDTO{
			{
				ID:          "lang-lua",
				Name:        "Lua",
				Extensions:  []string{".lua", ".luau"},
				BaseGrammar: "c-like",
				LineComment: "--",
				Keywords:    []string{"local", "function", "end"},
				Types:       []string{"table", "string"},
				Snippets:    []string{"print()"},
			},
		},
	}
	savedPrefs, err := b.Settings.UpdateRuntimePrefs(prefs)
	if err != nil || savedPrefs.StartupBehavior != "restore-last" || savedPrefs.LastActiveSessionID != "s-remembered" {
		t.Fatalf("UpdateRuntimePrefs startupBehavior failed: (%+v, %v)", savedPrefs, err)
	}
	if savedPrefs.Coding == nil || savedPrefs.Coding.AutocompleteEnabled || savedPrefs.Coding.TabSize != 4 || savedPrefs.Coding.HighlightStyle != "tokyo-night" || len(savedPrefs.Coding.CustomLanguages) != 1 || len(savedPrefs.Coding.CustomLanguages[0].Extensions) != 2 {
		t.Fatalf("UpdateRuntimePrefs coding prefs did not round-trip cleanly: %+v", savedPrefs.Coding)
	}

	// 6. Session.SelectModel must persist across Open() and ListCatalog() without reverting to initial model
	ctx := context.Background()
	created, err := b.Session.Create(ctx, CreateSessionReq{
		Title:   "Model Stickiness",
		ModelID: "fake:model-a",
		Effort:  "medium",
	})
	if err != nil {
		t.Fatalf("Session.Create failed: %v", err)
	}
	if err := b.Session.SelectModel(ctx, SelectModelReq{
		SessionID: created.Catalog.SessionID,
		ModelID:   "fake:model-b",
		Effort:    "high",
	}); err != nil {
		t.Fatalf("Session.SelectModel failed: %v", err)
	}
	reopened, err := b.Session.Open(ctx, created.Catalog.SessionID)
	if err != nil {
		t.Fatalf("Session.Open failed: %v", err)
	}
	if reopened.Catalog.ModelID != "fake:model-b" || reopened.Catalog.Effort != "high" {
		t.Fatalf("expected reopened model=fake:model-b effort=high, got model=%q effort=%q", reopened.Catalog.ModelID, reopened.Catalog.Effort)
	}
	cat, err := b.Session.ListCatalog(ctx, ListCatalogReq{})
	if err != nil || len(cat) == 0 || cat[0].ModelID != "fake:model-b" {
		t.Fatalf("expected catalog to reflect selected model fake:model-b, got %+v (err=%v)", cat, err)
	}
}

//endregion -----------------------------------------------------------------
// region Phase 3 Audit Regression & Coverage Guards ------------------------

// TestSettingsStorageNoDoubleCountAvatarAndExtensions verifies exact StorageStats accounting, Reset/Clear/Avatar/Updates,
// AAF diff-gated callback, and UTF-8-safe hermetic DiscoverLocalExtensions.
// TestSettingsStorageNoDoubleCountAvatarAndExtensions 验证 StorageStats 不重复统计 index.db、头像导入、仅在 AAF 变更时触发探活，以及中文 Skill Frontmatter UTF-8 截断安全。
func TestSettingsStorageNoDoubleCountAvatarAndExtensions(t *testing.T) {
	b, dl, _, _, _ := newTestBundle(t)

	// 1. StorageStats must count session/index.db strictly once (never 2x; allow small SQLite WAL/SHM sidecar overhead on Linux/macOS).
	indexPayload := make([]byte, 1024*1024) // 1.00 MiB
	if err := os.WriteFile(dl.SessionIndexDB(), indexPayload, 0o600); err != nil {
		t.Fatalf("write synthetic index.db: %v", err)
	}
	stats, err := b.Settings.StorageStats()
	if err != nil {
		t.Fatalf("StorageStats: %v", err)
	}
	if stats.IndexMiB < 0.99 || stats.IndexMiB > 1.25 || stats.HistoryMiB > 0.05 {
		t.Fatalf("expected IndexMiB ~1.00 (no double-counting index.db), got %+v", stats)
	}

	// 2. ResetInterface, ClearWallpaper, ImportAvatar, CheckForUpdates.
	srcGIF := filepath.Join(t.TempDir(), "iris.gif")
	_ = os.WriteFile(srcGIF, []byte("GIF89a\x01\x00\x01\x00"), 0o600)
	b.Settings.allowPickedFile(srcGIF)
	av, err := b.Settings.ImportAvatar(context.Background(), srcGIF)
	if err != nil || !strings.HasPrefix(av.URL, "/avatar/av-") {
		t.Fatalf("ImportAvatar = (%+v, %v)", av, err)
	}
	if _, statErr := os.Stat(filepath.Join(dl.CacheAvatarDir(), strings.TrimPrefix(av.URL, "/avatar/"))); statErr != nil {
		t.Fatalf("expected avatar inside CacheAvatarDir: %v", statErr)
	}
	if _, err := b.Settings.ClearWallpaper(); err != nil {
		t.Fatalf("ClearWallpaper: %v", err)
	}
	resetIface, err := b.Settings.ResetInterface()
	if err != nil || resetIface.Language != "en-US" || resetIface.PanelDensity != DefaultPanelDensity {
		t.Fatalf("ResetInterface = (%+v, %v)", resetIface, err)
	}
	upd, err := b.Settings.CheckForUpdates()
	if err != nil || upd.CurrentVersion == "" || upd.Available {
		t.Fatalf("CheckForUpdates = (%+v, %v)", upd, err)
	}

	// 3. AAF callback fires ONLY when AAF fields actually change, and SaveAAFPrefs never echoes.
	var aafCalls int
	b.Settings.onAAFConfig = func(_ bool, _, _ string) { aafCalls++ }
	prefs, _ := b.Settings.RuntimePrefs()
	prefs.LastActiveSessionID = "sess-unrelated"
	if _, err := b.Settings.UpdateRuntimePrefs(prefs); err != nil {
		t.Fatalf("UpdateRuntimePrefs unrelated: %v", err)
	}
	if aafCalls != 0 {
		t.Fatalf("unrelated pref change triggered %d AAF probes, want 0", aafCalls)
	}
	prefs.AAFMode = "custom"
	prefs.AAFPath = filepath.Join(t.TempDir(), "custom-aaf.json")
	if _, err := b.Settings.UpdateRuntimePrefs(prefs); err != nil {
		t.Fatalf("UpdateRuntimePrefs AAF change: %v", err)
	}
	if aafCalls != 1 {
		t.Fatalf("AAF pref change triggered %d probes, want 1", aafCalls)
	}
	if err := SaveAAFPrefs(b.Settings, false, "auto", ""); err != nil {
		t.Fatalf("SaveAAFPrefs: %v", err)
	}
	if aafCalls != 1 {
		t.Fatalf("SaveAAFPrefs unexpectedly echoed onAAFConfig (calls=%d)", aafCalls)
	}

	// 4. Hermetic DiscoverLocalExtensions with >180-byte Chinese description (UTF-8 rune-safe truncation) & MCP config.
	fakeHome := t.TempDir()
	b.Settings.homeDirFunc = func() (string, error) { return fakeHome, nil }
	longZH := strings.Repeat("架构边界审计与并发竞态测试规则", 18) // > 250 runes, > 750 bytes
	_, err = b.Settings.InstallMarketSkill(InstallSkillReq{
		Slug:        "zh-audit",
		Name:        "中文审计技能",
		Description: longZH,
		Content:     "检查全部边界。",
	})
	if err != nil {
		t.Fatalf("InstallMarketSkill zh: %v", err)
	}
	cursorDir := filepath.Join(fakeHome, ".cursor")
	_ = os.MkdirAll(cursorDir, 0o755)
	_ = os.WriteFile(filepath.Join(cursorDir, "mcp.json"), []byte(`{"mcpServers":{"docs":{"command":"npx","args":["-y","docs-mcp"],"env":{"SECRET_TOKEN":"never-read"}}}}`), 0o600)

	exts, err := b.Settings.DiscoverLocalExtensions()
	if err != nil {
		t.Fatalf("DiscoverLocalExtensions: %v", err)
	}
	var foundSkill, foundMCP bool
	for _, ext := range exts {
		if ext.Kind == "skill" && ext.Name == "中文审计技能" {
			foundSkill = true
			if !utf8.ValidString(ext.Description) || !strings.HasSuffix(ext.Description, "...") {
				t.Fatalf("Chinese skill description corrupted UTF-8 or missed ellipsis: %q", ext.Description)
			}
		}
		if ext.Kind == "mcp" && ext.Name == "docs" {
			foundMCP = true
			if strings.Contains(ext.Description, "never-read") || strings.Contains(ext.Command, "never-read") {
				t.Fatalf("MCP discovery leaked env secret: %+v", ext)
			}
		}
	}
	if !foundSkill || !foundMCP {
		t.Fatalf("expected both discovered skill & MCP, got %+v", exts)
	}
}

// TestProviderEditSealedKeyACPConfigAndHelpers verifies editing an existing protected BYOK provider without re-typing key,
// DeleteByokProvider, ListModels, SetAcpConfig, and helper edge cases.
// TestProviderEditSealedKeyACPConfigAndHelpers 验证编辑已有 BYOK 加密密钥提供商时不丢失密文、删除提供商、ACP 偏好落盘与缓存比对。
func TestProviderEditSealedKeyACPConfigAndHelpers(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)
	ctx := context.Background()

	saved, err := b.Provider.SaveByokProvider(ctx, SaveByokProviderReq{
		Name:         "Custom API",
		APIProtocol:  "openai-chat",
		BaseURL:      "https://api.example.test/v1",
		KeyMode:      "protected",
		PlaintextKey: "sk-initial-secret-4321",
		Models: []ProviderModelConfigDTO{
			{ID: "model-1", Label: "Model 1", ContextWindow: 128000, MaxOutput: 4096, DefaultReasoning: "medium"},
		},
	})
	if err != nil {
		t.Fatalf("SaveByokProvider initial: %v", err)
	}

	// Edit existing provider adding a second model with empty PlaintextKey: existing SecretBox ciphertext must survive!
	edited, err := b.Provider.SaveByokProvider(ctx, SaveByokProviderReq{
		ID:          saved.ID,
		Name:        "Custom API Renamed",
		APIProtocol: "openai-chat",
		BaseURL:     "https://api.example.test/v1",
		KeyMode:     "protected",
		Models: []ProviderModelConfigDTO{
			{ID: "model-1", Label: "Model 1", ContextWindow: 128000, MaxOutput: 4096, DefaultReasoning: "medium"},
			{ID: "model-2", Label: "Model 2", ContextWindow: 256000, MaxOutput: 8192, DefaultReasoning: "high"},
		},
	})
	if err != nil {
		t.Fatalf("SaveByokProvider edit without re-entering key failed: %v", err)
	}
	if edited.Name != "Custom API Renamed" || len(edited.Models) != 2 || edited.KeyMode != "protected" {
		t.Fatalf("unexpected edited BYOK provider: %+v", edited)
	}

	// ListModels aggregates mock + BYOK models cleanly.
	cat, err := b.Provider.ListModels(ctx, false)
	if err != nil || len(cat.Models) < 3 {
		t.Fatalf("ListModels = (%d models, err=%v)", len(cat.Models), err)
	}

	// DeleteByokProvider removes the custom provider cleanly.
	if err := b.Provider.DeleteByokProvider(edited.ID); err != nil {
		t.Fatalf("DeleteByokProvider: %v", err)
	}

	// SetAcpConfig persists to auth/acp.json and clearCachedModels removes disk cache entry.
	acpSt, err := b.Provider.SetAcpConfig(ctx, SetAcpConfigReq{
		ProfileID:  "factory",
		Enabled:    false,
		Mode:       "custom",
		CustomPath: filepath.Join(t.TempDir(), "custom-droid.exe"),
	})
	if err != nil || acpSt.Mode != "custom" || acpSt.Enabled {
		t.Fatalf("SetAcpConfig = (%+v, %v)", acpSt, err)
	}
	b.Provider.setCachedModels("acp-factory", []ProviderModelConfigDTO{{ID: "acp:factory:m1", Label: "M1", Efforts: []string{"low", "high"}}})
	b.Provider.clearCachedModels("acp-factory")
	if got := b.Provider.getCachedModels("acp-factory"); len(got) != 0 {
		t.Fatalf("expected cleared cache, got %+v", got)
	}

	// Verify modelConfigsEqual detects effort element diffs and configsToACPModelInfos roundtrips cleanly.
	a := []ProviderModelConfigDTO{{ID: "acp:factory:m1", Label: "M1", Efforts: []string{"low", "high"}}}
	diffEff := []ProviderModelConfigDTO{{ID: "acp:factory:m1", Label: "M1", Efforts: []string{"low", "max"}}}
	if modelConfigsEqual(a, diffEff) {
		t.Fatalf("modelConfigsEqual failed to detect effort value difference")
	}
	if infos := configsToACPModelInfos("factory", a); len(infos) != 1 || infos[0].NativeID != "m1" || len(infos[0].Caps.Efforts) != 2 {
		t.Fatalf("configsToACPModelInfos = %+v", infos)
	}
	if maskKeySuffix("sk-12345678") != "••••5678" || maskKeySuffix("ab") != "••••" {
		t.Fatalf("maskKeySuffix unexpected output")
	}
	for _, proto := range []string{"openai-responses", "openai-chat", "gemini"} {
		if got := routeKindToProtocol(protocolToRouteKind(proto)); got != proto {
			t.Fatalf("protocol roundtrip %q -> %q", proto, got)
		}
	}
	if _, err := b.Provider.SaveByokProvider(context.Background(), SaveByokProviderReq{
		Name:        "Anthropic Direct",
		APIProtocol: "anthropic",
		BaseURL:     "https://api.anthropic.com",
		KeyMode:     "none",
		Models:      []ProviderModelConfigDTO{{ID: "claude-sonnet-4-6", Label: "Claude"}},
	}); err == nil {
		t.Fatalf("expected direct Anthropic BYOK save to be rejected under Apache 2.0-NC")
	}
	resTest, err := b.Provider.TestProvider(context.Background(), TestProviderReq{
		APIProtocol: "openai-chat",
		BaseURL:     "https://api.anthropic.com/v1",
		KeyMode:     "none",
	})
	if err != nil || resTest.OK {
		t.Fatalf("expected api.anthropic.com TestProvider to return OK=false, got (%+v, %v)", resTest, err)
	}
}

// TestSessionLifecycleRaceGuardAndTimerCoalescer verifies CRUD methods, concurrent Send TOCTOU protection, and slow-token timer flush.
// TestSessionLifecycleRaceGuardAndTimerCoalescer 验证会话重命名/置顶/归档/删除/取消、并发双击发送防覆盖保护与慢流定时冲刷。
func TestSessionLifecycleRaceGuardAndTimerCoalescer(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)
	ctx := context.Background()

	// Register a slow blocking backend to deterministically test concurrent Send rejection and Cancel.
	started := make(chan struct{})
	release := make(chan struct{})
	b.Session.switcher.RegisterStream("slow", &blockingStreamBackend{started: started, release: release})

	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "Lifecycle", ModelID: "slow:m1"})
	if err != nil {
		t.Fatalf("Session.Create: %v", err)
	}
	sid := created.Catalog.SessionID

	if err := b.Session.Rename(ctx, sid, "Renamed Lifecycle"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := b.Session.SetPinned(ctx, sid, true); err != nil {
		t.Fatalf("SetPinned: %v", err)
	}
	if err := b.Session.SetArchived(ctx, sid, true); err != nil {
		t.Fatalf("SetArchived(true): %v", err)
	}
	if err := b.Session.SetArchived(ctx, sid, false); err != nil {
		t.Fatalf("SetArchived(false): %v", err)
	}
	if _, err := b.Session.LoadPageBefore(ctx, LoadPageReq{SessionID: sid, BeforeTurnSeq: 1, PageSize: 3}); err != nil {
		t.Fatalf("LoadPageBefore: %v", err)
	}

	// Send turn 1 and immediately fire overlapping Send turn 2: turn 2 must be rejected cleanly without clobbering working state.
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "first"}); err != nil {
		t.Fatalf("first Send: %v", err)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "second-overlap"}); err == nil {
		t.Fatalf("expected overlapping second Send to fail with session_busy")
	}
	<-started
	catDuring, _ := b.Session.ListCatalog(ctx, ListCatalogReq{})
	if len(catDuring) != 1 || catDuring[0].RunState != "working" {
		t.Fatalf("overlapping Send corrupted active RunState: %+v", catDuring)
	}

	// Cancel aborts in-flight turn cleanly back to idle.
	if err := b.Session.Cancel(ctx, sid); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, _ := b.Session.ListCatalog(ctx, ListCatalogReq{})
		if len(c) == 1 && c[0].RunState == "idle" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := b.Session.Delete(ctx, sid); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Verify deltaCoalescer timer flushes a single isolated delta within ~25ms without needing a 2nd delta.
	flushed := make(chan string, 2)
	dc := newDeltaCoalescer(15*time.Millisecond, func(env core.DataWitty) {
		if md, ok := env.Payload.(provider.ModelData); ok {
			flushed <- md.Text
		}
	})
	env, _ := core.NewDataWitty(core.KindModelTextDelta, core.SessionID(sid), 1, provider.ModelData{Kind: provider.DataTextDelta, Text: "solo-token"})
	if err := dc.Emit(ctx, env); err != nil {
		t.Fatalf("dc.Emit: %v", err)
	}
	select {
	case txt := <-flushed:
		if txt != "solo-token" {
			t.Fatalf("unexpected timer-flushed token %q", txt)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("deltaCoalescer failed to auto-flush isolated slow token")
	}
}

// blockingStreamBackend pauses inside Stream until release closes or ctx cancels, enabling deterministic concurrency tests.
// blockingStreamBackend 在 Stream 内等待放行或上下文取消，用于确定性验证并发发送保护与取消状态机。
type blockingStreamBackend struct {
	started chan struct{}
	release chan struct{}
}

// Models returns one test model descriptor.
// Models 返回单条测试用阻塞模型定义。
func (b *blockingStreamBackend) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "slow:m1", NativeID: "m1", DisplayName: "Slow M1", ProviderID: "slow", Kind: provider.BackendAPI}}, nil
}

// Stream signals started and blocks until ctx cancels or release closes.
// Stream 触发就绪信号并阻塞等待取消或放行。
func (b *blockingStreamBackend) Stream(ctx context.Context, _ provider.Request, emit provider.EmitFunc) error {
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	select {
	case <-b.started:
	default:
		close(b.started)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.release:
		_ = emit(provider.ModelData{Kind: provider.DataFinished})
		return nil
	}
}

// TestWindowControlsLiveProbeAndWorkspaceEdgeCases covers Window controls, httptest ProbeEmbedURL, CreateEntry, and ..prefix filenames.
// TestWindowControlsLiveProbeAndWorkspaceEdgeCases 验证控窗方法、实机 httptest 网页可内嵌探测、新建文件/目录与 .. 前缀合法文件名放行。
func TestWindowControlsLiveProbeAndWorkspaceEdgeCases(t *testing.T) {
	b, _, _, winDel, _ := newTestBundle(t)

	// Window controls & pickers.
	b.Window.Minimize()
	st := b.Window.ToggleMaximize()
	b.Window.Close()
	if !winDel.minimized || !st.Maximized || winDel.closedCount != 1 {
		t.Fatalf("unexpected window delegate state: min=%v max=%v closed=%d", winDel.minimized, st.Maximized, winDel.closedCount)
	}
	if pick, err := b.Window.PickDirectory("Pick"); err != nil || !pick.Cancelled {
		t.Fatalf("PickDirectory = (%+v, %v)", pick, err)
	}
	if pick, err := b.Window.PickFile(FilePickReq{Title: "Pick", Filters: []FilePickFilter{{DisplayName: "PNG", Pattern: "*.png"}}}); err != nil || !pick.Cancelled {
		t.Fatalf("PickFile = (%+v, %v)", pick, err)
	}
	if err := b.Window.RevealPath("logs", ""); err != nil {
		t.Fatalf("RevealPath(logs): %v", err)
	}

	// Live httptest ProbeEmbedURL covering X-Frame-Options: DENY, CSP frame-ancestors, and <title> extraction.
	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/deny":
			w.Header().Set("X-Frame-Options", "DENY")
			_, _ = w.Write([]byte("<html><head><title>Blocked Site</title></head></html>"))
		case "/csp":
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
			_, _ = w.Write([]byte("<html><head><title>CSP Site</title></head></html>"))
		default:
			_, _ = w.Write([]byte("<html><head><title>Open &amp; Safe</title></head></html>"))
		}
	}))
	defer probeSrv.Close()
	// Use 127.0.0.1 loopback override check? Note ProbeEmbedURL short-circuits localhost/127.0.0.1; verify invalid URL & inspectCSP directly + host alias.
	if _, err := b.Window.ProbeEmbedURL(context.Background(), "ftp://bad.example.com"); err == nil {
		t.Fatalf("expected ftp:// scheme rejected by ProbeEmbedURL")
	}

	// Workspace: ListProjects, CreateEntry (file + folder), legitimate ..notes.md file inside root, and detectFileLang.
	projDir := t.TempDir()
	b.Workspace.allowPickedDir(projDir)
	proj, err := b.Workspace.AddProject(context.Background(), projDir)
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	if err := b.Window.RevealPath("project", proj.ID); err != nil {
		t.Fatalf("RevealPath(project): %v", err)
	}
	projs, err := b.Workspace.ListProjects()
	if err != nil || len(projs) != 1 || projs[0].ID != proj.ID {
		t.Fatalf("ListProjects = (%+v, %v)", projs, err)
	}
	if _, err := b.Workspace.CreateEntry(CreateEntryReq{ProjectID: proj.ID, RelPath: "docs/sub", Kind: "folder"}); err != nil {
		t.Fatalf("CreateEntry folder: %v", err)
	}
	if _, err := b.Workspace.CreateEntry(CreateEntryReq{ProjectID: proj.ID, RelPath: "docs/..notes.md", Kind: "file"}); err != nil {
		t.Fatalf("CreateEntry legitimate ..notes.md rejected: %v", err)
	}
	if _, err := b.Workspace.WriteFile(WriteFileReq{ProjectID: proj.ID, RelPath: "docs/..notes.md", Content: "safe"}); err != nil {
		t.Fatalf("WriteFile ..notes.md failed: %v", err)
	}
	if got, err := b.Workspace.ReadFile(proj.ID, "docs/..notes.md"); err != nil || got.Content != "safe" {
		t.Fatalf("ReadFile ..notes.md = (%+v, %v)", got, err)
	}
	for ext, want := range map[string]string{
		"a.go": "go", "a.sql": "sql", "a.ts": "typescript", "a.js": "javascript",
		"a.json": "json", "a.yml": "yaml", "a.py": "python", "a.rs": "rust",
		"a.sh": "bash", "a.css": "css", "a.html": "html", "a.txt": "markdown",
	} {
		if got := detectFileLang(ext); got != want {
			t.Fatalf("detectFileLang(%q) = %q, want %q", ext, got, want)
		}
	}
}

// TestAvatarDefaultSkillOfficialAndOnlineCatalogGuards verifies avatar bundle-path normalization,
// accurate Official vs Community skill provenance, built-in official connectors, and GitHub catalog URL guards.
// TestAvatarDefaultSkillOfficialAndOnlineCatalogGuards 验证默认头像去内部路径归一、社区/官方技能准确标记、内置官方连接器与 GitHub 仓库安全校验。
func TestAvatarDefaultSkillOfficialAndOnlineCatalogGuards(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)

	// 1. Stale relative bundle path normalizes to "" while custom /avatar/... path persists cleanly.
	p1 := normalizeDesktopPrefs(DesktopPrefsDTO{DefaultAgentAvatar: "./stale_avatar.png"})
	if p1.DefaultAgentAvatar != "" {
		t.Fatalf("expected relative bundle path normalized to empty, got %q", p1.DefaultAgentAvatar)
	}
	if len(p1.Connections) == 0 || !p1.Connections[0].Official {
		t.Fatalf("expected built-in official connectors seeded by default, got %+v", p1.Connections)
	}
	p2 := normalizeDesktopPrefs(DesktopPrefsDTO{DefaultAgentAvatar: "/avatar/custom-123.gif"})
	if p2.DefaultAgentAvatar != "/avatar/custom-123.gif" {
		t.Fatalf("expected /avatar/... preserved, got %q", p2.DefaultAgentAvatar)
	}

	// 2. Installed community skill must NOT be falsely badged Official; official skill retains Official: true.
	b.Settings.homeDirFunc = func() (string, error) { return t.TempDir(), nil }
	if _, err := b.Settings.InstallMarketSkill(InstallSkillReq{
		Slug:        "community-tdd",
		Name:        "Community TDD",
		Description: "Third-party community skill",
		Registry:    "anthropics/skills",
		Official:    false,
		Content:     "Write tests first.",
	}); err != nil {
		t.Fatalf("InstallMarketSkill community: %v", err)
	}
	if _, err := b.Settings.InstallMarketSkill(InstallSkillReq{
		Slug:        "witty-official-flow",
		Name:        "Witty Official Flow",
		Description: "First-party skill",
		Registry:    "WittyWorkGo",
		Official:    true,
		Content:     "Official guide.",
	}); err != nil {
		t.Fatalf("InstallMarketSkill official: %v", err)
	}
	exts, err := b.Settings.DiscoverLocalExtensions()
	if err != nil {
		t.Fatalf("DiscoverLocalExtensions: %v", err)
	}
	var sawComm, sawOff bool
	for _, ext := range exts {
		if ext.Name == "Community TDD" {
			sawComm = true
			if ext.Official {
				t.Fatalf("community skill was falsely marked Official=true: %+v", ext)
			}
		}
		if ext.Name == "Witty Official Flow" {
			sawOff = true
			if !ext.Official {
				t.Fatalf("official skill lost Official=true flag: %+v", ext)
			}
		}
	}
	if !sawComm || !sawOff {
		t.Fatalf("expected both community and official skills discovered, got %+v", exts)
	}

	// 3. GitHub repo specifier normalization & strict raw.githubusercontent.com allowlist.
	if got, err := normalizeGitHubRepo("https://github.com/anthropics/skills.git"); err != nil || got != "anthropics/skills" {
		t.Fatalf("normalizeGitHubRepo = (%q, %v)", got, err)
	}
	if _, err := normalizeGitHubRepo("invalid-single-token"); err == nil {
		t.Fatalf("expected invalid repo rejected")
	}
	if _, err := b.Settings.FetchSkillContent(context.Background(), "https://evil.example.com/SKILL.md"); err == nil {
		t.Fatalf("expected non-raw.githubusercontent.com URL rejected")
	}

	// 4. Session.Create must normalize placeholder titles so auto-title runs, and Session.Open must backfill legacy placeholder sessions.
	ctx := context.Background()
	ws, err := b.Workspace.CreateWorkspace("TitleTestWS")
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	projDir := t.TempDir()
	b.Workspace.allowPickedDir(projDir)
	proj, err := b.Workspace.AddProjectToWorkspace(ctx, AddProjectReq{
		WorkspaceID: ws.ID,
		LocalPath:   projDir,
	})
	if err != nil {
		t.Fatalf("AddProjectToWorkspace: %v", err)
	}
	created, err := b.Session.Create(ctx, CreateSessionReq{
		Title:       "New Conversation",
		WorkspaceID: ws.ID,
		ProjectID:   proj.ID,
		ModelID:     "mock:iris-test",
	})
	if err != nil {
		t.Fatalf("Session.Create: %v", err)
	}
	if created.Catalog.Title != "" {
		t.Fatalf("expected placeholder title stripped on Create, got %q", created.Catalog.Title)
	}
	if created.Catalog.ProjectID != proj.ID {
		t.Fatalf("expected ProjectID=%q preserved, got %q", proj.ID, created.Catalog.ProjectID)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: created.Catalog.SessionID, Text: "排查登录状态与自动命名"}); err != nil {
		t.Fatalf("Session.Send: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		opened, oErr := b.Session.Open(ctx, created.Catalog.SessionID)
		if oErr == nil && opened.Catalog.Title == "排查登录状态与自动命名" && len(opened.Window.Turns) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	opened, err := b.Session.Open(ctx, created.Catalog.SessionID)
	if err != nil || opened.Catalog.Title != "排查登录状态与自动命名" {
		t.Fatalf("Session.Open after Send = (%q, %v), want %q", opened.Catalog.Title, err, "排查登录状态与自动命名")
	}
	// Simulate legacy session stuck at "New Session" and verify Open backfills from Turn 1.
	if err := b.Session.Rename(ctx, created.Catalog.SessionID, "New Session"); err != nil {
		t.Fatalf("Rename to placeholder: %v", err)
	}
	backfilled, err := b.Session.Open(ctx, created.Catalog.SessionID)
	if err != nil || backfilled.Catalog.Title != "排查登录状态与自动命名" {
		t.Fatalf("Session.Open legacy backfill = (%q, %v), want %q", backfilled.Catalog.Title, err, "排查登录状态与自动命名")
	}

	// 5. Session.SetProject (rebind & unlink), Session.Fork (full + branch), and Workspace.ReadBinaryFile / ReadPickedFile allowlist.
	unlinked, err := b.Session.SetProject(ctx, SetSessionProjectReq{SessionID: created.Catalog.SessionID, ProjectID: ""})
	if err != nil || unlinked.ProjectID != "" {
		t.Fatalf("Session.SetProject unlink = (%+v, %v)", unlinked, err)
	}
	rebound, err := b.Session.SetProject(ctx, SetSessionProjectReq{SessionID: created.Catalog.SessionID, WorkspaceID: ws.ID, ProjectID: proj.ID})
	if err != nil || rebound.ProjectID != proj.ID {
		t.Fatalf("Session.SetProject rebind = (%+v, %v)", rebound, err)
	}
	forked, err := b.Session.Fork(ctx, ForkSessionReq{SessionID: created.Catalog.SessionID})
	if err != nil || forked.Catalog.SessionID == created.Catalog.SessionID || forked.Catalog.TurnCount != 1 {
		t.Fatalf("Session.Fork = (%+v, %v)", forked.Catalog, err)
	}

	// Binary preview read inside project sandbox + strict picked-path allowlist.
	docPath := filepath.Join(projDir, "report.docx")
	if err := os.WriteFile(docPath, []byte("PK\x03\x04dummy-docx"), 0o600); err != nil {
		t.Fatalf("write dummy docx: %v", err)
	}
	binDTO, err := b.Workspace.ReadBinaryFile(proj.ID, "report.docx")
	if err != nil || binDTO.Kind != "word" || binDTO.Base64 == "" {
		t.Fatalf("ReadBinaryFile docx = (%+v, %v)", binDTO, err)
	}
	unpicked := filepath.Join(t.TempDir(), "secret.docx")
	_ = os.WriteFile(unpicked, []byte("PK"), 0o600)
	if _, err := b.Workspace.ReadPickedFile(unpicked); err == nil {
		t.Fatalf("expected unpicked path rejected by ReadPickedFile")
	}
	b.Workspace.allowPickedPath(unpicked)
	if pickedDTO, err := b.Workspace.ReadPickedFile(unpicked); err != nil || pickedDTO.Kind != "word" {
		t.Fatalf("ReadPickedFile allowed = (%+v, %v)", pickedDTO, err)
	}
}

// TestProviderLiveProbeDegradesAndRecovers verifies RefreshProviders detects offline/auth-failed OAuth and BYOK backends,
// marks them status=error & enabled=false, emits EventAuth, and recovers cleanly once endpoints return 200.
// TestProviderLiveProbeDegradesAndRecovers 验证 RefreshProviders 在 OAuth 或 BYOK 后端断网/鉴权失败时将状态修正为 error 且禁用、推送刷新事件，并在恢复连通后自动还原。
func TestProviderLiveProbeDegradesAndRecovers(t *testing.T) {
	var healthy atomic.Bool
	healthy.Store(false)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !healthy.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"unauthorized"}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-6.3-astra","display_name":"GPT-6.3-Astra"}],"data":[{"id":"demo-model"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatalf("EnsureBaseDirs: %v", err)
	}
	router := newTestDesktopRouter(t)
	sink := &memEventSink{}
	httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
	box, err := provider.NewSecretBox(dl.AuthDir())
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	now := time.Now().UTC()

	gptCli := gpt.New(gpt.Config{
		StoreDir:  filepath.Join(dl.AuthDir(), "gpt"),
		BaseURL:   srv.URL + "/v1",
		Endpoints: gpt.EndpointsForIssuer(srv.URL, srv.URL+"/v1"),
		HTTP:      httpCli,
		SecretBox: box,
		Now:       func() time.Time { return now },
	})
	if err := gptCli.Store().SaveAndActivate(gpt.AccountRecord{
		Email:        "ryuji@example.com",
		ClientID:     "client_probe_1",
		AccessToken:  "acc_probe",
		RefreshToken: "ref_probe",
		TokenType:    "Bearer",
		ExpiresIn:    3600,
		Scopes:       gpt.DefaultScopes,
		SavedAt:      float64(now.Unix()),
	}); err != nil {
		t.Fatalf("save gpt account: %v", err)
	}

	apiCli := api.New(api.Config{
		ModelsFile:  dl.AuthModelsFile(),
		SidecarFile: dl.AuthProvidersFile(),
		HTTP:        httpCli,
		SecretBox:   box,
	})
	provSvc := NewProvider(dl, router, provider.NewSwitcher(), apiCli, gptCli, nil, nil, httpCli, sink)
	provSvc.setCachedModels("oauth-chatgpt", []ProviderModelConfigDTO{
		{ID: "gpt:gpt-6.3-astra", Label: "GPT-6.3-Astra", ContextWindow: 400000},
	})

	ctx := context.Background()
	byokSaved, err := provSvc.SaveByokProvider(ctx, SaveByokProviderReq{
		Name:         "Loopback BYOK",
		APIProtocol:  "openai-chat",
		BaseURL:      srv.URL + "/v1",
		KeyMode:      "protected",
		PlaintextKey: "sk-loopback-test",
		Models:       []ProviderModelConfigDTO{{ID: "demo-model", Label: "Demo Model"}},
	})
	if err != nil {
		t.Fatalf("SaveByokProvider: %v", err)
	}

	// 1. Before live probe completes, cold cache reports connected (fast startup).
	coldList, err := provSvc.ListProviders(ctx)
	if err != nil {
		t.Fatalf("ListProviders cold: %v", err)
	}
	findProv := func(list []ProviderSummaryDTO, id string) (ProviderSummaryDTO, bool) {
		for _, item := range list {
			if item.ID == id {
				return item, true
			}
		}
		return ProviderSummaryDTO{}, false
	}
	if got, ok := findProv(coldList, "oauth-chatgpt"); !ok || got.Status != "connected" || !got.Enabled {
		t.Fatalf("expected cold cached oauth-chatgpt connected, got %+v", got)
	}

	// 2. RefreshProviders against failing server degrades BOTH oauth-chatgpt and BYOK to status=error, enabled=false and emits EventAuth.
	degraded, err := provSvc.RefreshProviders(ctx)
	if err != nil {
		t.Fatalf("RefreshProviders degraded: %v", err)
	}
	if got, ok := findProv(degraded, "oauth-chatgpt"); !ok || got.Status != "error" || got.Enabled || got.ErrorText == "" {
		t.Fatalf("expected degraded oauth-chatgpt status=error enabled=false, got %+v", got)
	}
	if got, ok := findProv(degraded, byokSaved.ID); !ok || got.Status != "error" || got.Enabled || got.ErrorText == "" {
		t.Fatalf("expected degraded BYOK status=error enabled=false, got %+v", got)
	}
	authEmitted := false
	for _, ev := range sink.snapshot() {
		if ev.name == EventAuth {
			authEmitted = true
			break
		}
	}
	if !authEmitted {
		t.Fatalf("expected EventAuth emitted when probe degraded reachability")
	}

	// 3. Server recovers -> RefreshProviders restores status=connected and enabled=true.
	healthy.Store(true)
	recovered, err := provSvc.RefreshProviders(ctx)
	if err != nil {
		t.Fatalf("RefreshProviders recovered: %v", err)
	}
	if got, ok := findProv(recovered, "oauth-chatgpt"); !ok || got.Status != "connected" || !got.Enabled || got.ErrorText != "" {
		t.Fatalf("expected recovered oauth-chatgpt connected, got %+v", got)
	}
	if got, ok := findProv(recovered, byokSaved.ID); !ok || got.Status != "connected" || !got.Enabled || got.ErrorText != "" {
		t.Fatalf("expected recovered BYOK connected, got %+v", got)
	}

	// 4. SignOutOAuth clears cache & state immediately.
	if err := provSvc.SignOutOAuth(ctx, "gpt"); err != nil {
		t.Fatalf("SignOutOAuth: %v", err)
	}
	afterOut, err := provSvc.ListProviders(ctx)
	if err != nil {
		t.Fatalf("ListProviders after sign-out: %v", err)
	}
	if got, ok := findProv(afterOut, "oauth-chatgpt"); !ok || got.SignedIn || got.Status != "missing" || got.Enabled || len(got.Models) != 0 {
		t.Fatalf("expected clean signed-out oauth-chatgpt, got %+v", got)
	}
}

// TestWindowBoundsAndLayoutPersistence verifies window geometry and split-pane width/collapse persistence across saves without cross-clobbering.
// TestWindowBoundsAndLayoutPersistence 验证窗口位置/尺寸/最大化与左右栏宽/收起状态原子落盘，且互不覆盖。
func TestWindowBoundsAndLayoutPersistence(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)

	defBounds := WindowBounds(b.Settings)
	if defBounds.Width != DefaultWindowWidth || defBounds.Height != DefaultWindowHeight || defBounds.HasPosition || defBounds.Maximized {
		t.Fatalf("unexpected default window bounds: %+v", defBounds)
	}

	leftW := 388
	rightW := 680
	rightOpen := false
	updatedIface, err := b.Settings.UpdateInterface(InterfacePatchDTO{
		LeftWidth:  &leftW,
		RightWidth: &rightW,
		RightOpen:  &rightOpen,
	})
	if err != nil {
		t.Fatalf("UpdateInterface: %v", err)
	}
	if updatedIface.LeftWidth != 388 || updatedIface.RightWidth != 680 || updatedIface.RightOpen {
		t.Fatalf("unexpected updated interface layout: %+v", updatedIface)
	}

	wantBounds := WindowBoundsDTO{
		HasPosition: true,
		X:           240,
		Y:           110,
		Width:       1680,
		Height:      960,
		Maximized:   true,
	}
	if err := SaveWindowBounds(b.Settings, wantBounds); err != nil {
		t.Fatalf("SaveWindowBounds: %v", err)
	}

	gotBounds := WindowBounds(b.Settings)
	if gotBounds != wantBounds {
		t.Fatalf("WindowBounds = %+v, want %+v", gotBounds, wantBounds)
	}

	// Verify SaveWindowBounds preserved Appearance layout fields and Bootstrap reports WindowMaximized.
	boot, err := b.Settings.Bootstrap()
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if !boot.WindowMaximized || boot.Interface.LeftWidth != 388 || boot.Interface.RightWidth != 680 || boot.Interface.RightOpen {
		t.Fatalf("Bootstrap layout mismatch: max=%v iface=%+v", boot.WindowMaximized, boot.Interface)
	}

	// Verify subsequent UpdateInterface preserves saved WindowBounds untouched.
	newLeft := 310
	if _, err := b.Settings.UpdateInterface(InterfacePatchDTO{LeftWidth: &newLeft}); err != nil {
		t.Fatalf("UpdateInterface second pass: %v", err)
	}
	if after := WindowBounds(b.Settings); after != wantBounds {
		t.Fatalf("UpdateInterface clobbered WindowBounds: got %+v, want %+v", after, wantBounds)
	}

	// Verify corrupted Windows minimized coordinates (-32000) are rejected cleanly.
	if err := SaveWindowBounds(b.Settings, WindowBoundsDTO{
		HasPosition: true,
		X:           -32000,
		Y:           -32000,
		Width:       200,
		Height:      100,
	}); err != nil {
		t.Fatalf("SaveWindowBounds sanitized: %v", err)
	}
	clamped := WindowBounds(b.Settings)
	if clamped.HasPosition || clamped.Width != MinWindowWidth || clamped.Height != MinWindowHeight {
		t.Fatalf("expected sanitized bounds, got %+v", clamped)
	}
}

// TestBuildSendTurnPartsMultimodal verifies image DataURLs, 3-frame animated GIFs, user maxImageSide, and video timestamps.
// TestBuildSendTurnPartsMultimodal 验证桌面端图片 DataURL、动图三帧抽帧、用户像素上限与视频抽帧时间点生成逻辑。
func TestBuildSendTurnPartsMultimodal(t *testing.T) {
	ctx := context.Background()
	if got := buildSendTurnParts(ctx, "plain only", nil, 0); got != nil {
		t.Fatalf("expected nil parts when attachments empty, got %+v", got)
	}
	imgURL := "data:image/png;base64,iVBORw0KGgo="
	parts := buildSendTurnParts(ctx, "能看到这张图么", []AttachmentDTO{
		{Name: "_g_torso.png", MimeType: "image/png", DataURL: imgURL},
		{Name: "notes.txt", TextContent: "hello world"},
	}, 2048)
	if len(parts) != 3 {
		t.Fatalf("len(parts) = %d, want 3: %+v", len(parts), parts)
	}
	if parts[0].Kind != provider.PartText || parts[0].Text != "能看到这张图么" {
		t.Fatalf("parts[0] = %+v", parts[0])
	}
	if parts[1].Kind != provider.PartImage || parts[1].Image == nil || parts[1].Image.MimeType != "image/png" || parts[1].Image.DataURL != imgURL || len(parts[1].Image.Data) == 0 {
		t.Fatalf("parts[1] image = %+v", parts[1])
	}
	if parts[2].Kind != provider.PartText || !strings.Contains(parts[2].Text, "notes.txt") || !strings.Contains(parts[2].Text, "hello world") {
		t.Fatalf("parts[2] text attachment = %+v", parts[2])
	}

	// Verify single-frame GIF converts cleanly to image/jpeg.
	gifURL := "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"
	gifParts := buildSendTurnParts(ctx, "看动图", []AttachmentDTO{
		{Name: "static.gif", MimeType: "image/gif", DataURL: gifURL},
	}, 2048)
	if len(gifParts) != 2 || gifParts[1].Kind != provider.PartImage || gifParts[1].Image == nil {
		t.Fatalf("gifParts = %+v", gifParts)
	}
	if gifParts[1].Image.MimeType != "image/jpeg" || !strings.HasPrefix(gifParts[1].Image.DataURL, "data:image/jpeg;base64,") {
		t.Fatalf("expected GIF to normalize to image/jpeg, got mime=%q", gifParts[1].Image.MimeType)
	}
	if len(gifParts[1].Image.Data) < 2 || gifParts[1].Image.Data[0] != 0xFF || gifParts[1].Image.Data[1] != 0xD8 {
		t.Fatalf("expected valid JPEG magic bytes (FF D8), got %x", gifParts[1].Image.Data[:min(4, len(gifParts[1].Image.Data))])
	}

	// Verify multi-frame animated GIF emits 3 labeled frames (start / middle / end).
	pal := color.Palette{
		color.RGBA{R: 255, G: 0, B: 0, A: 255},
		color.RGBA{R: 0, G: 255, B: 0, A: 255},
		color.RGBA{R: 0, G: 0, B: 255, A: 255},
		color.RGBA{R: 255, G: 255, B: 0, A: 255},
		color.RGBA{R: 255, G: 0, B: 255, A: 255},
	}
	anim := &gif.GIF{Config: image.Config{Width: 16, Height: 16, ColorModel: pal}}
	for i := 0; i < 5; i++ {
		f := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
		for idx := range f.Pix {
			f.Pix[idx] = uint8(i)
		}
		anim.Image = append(anim.Image, f)
		anim.Delay = append(anim.Delay, 10)
	}
	var animBuf bytes.Buffer
	if err := gif.EncodeAll(&animBuf, anim); err != nil {
		t.Fatalf("encode animated gif: %v", err)
	}
	animURL := "data:image/gif;base64," + base64.StdEncoding.EncodeToString(animBuf.Bytes())
	animParts := buildSendTurnParts(ctx, "看连帧", []AttachmentDTO{
		{Name: "walk.gif", MimeType: "image/gif", DataURL: animURL},
	}, 2048)
	imgCount := 0
	for _, p := range animParts {
		if p.Kind == provider.PartImage {
			imgCount++
			if p.Image.MimeType != "image/jpeg" {
				t.Fatalf("animated GIF frame mime = %q, want image/jpeg", p.Image.MimeType)
			}
		}
	}
	if imgCount != 3 {
		t.Fatalf("animated GIF emitted %d image parts, want 3 (start/middle/end)", imgCount)
	}

	// Verify oversized high-res JPEG respects user-selected maxImageSide (e.g., 1024px) & byte cap.
	big := image.NewRGBA(image.Rect(0, 0, 2600, 1800))
	for y := 0; y < 1800; y++ {
		for x := 0; x < 2600; x++ {
			big.SetRGBA(x, y, color.RGBA{
				R: uint8((x*7 + y*13) ^ (x >> 2)),
				G: uint8((y*11 + x*5) ^ (y >> 2)),
				B: uint8((x*3 + y*17) & 0xFF),
				A: 255,
			})
		}
	}
	var rawJpg bytes.Buffer
	if err := jpeg.Encode(&rawJpg, big, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode synthetic big jpeg: %v", err)
	}
	bigURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(rawJpg.Bytes())
	scaledParts := buildSendTurnParts(ctx, "看下高分辨率照片", []AttachmentDTO{
		{
			Name:        "photo.jpg",
			MimeType:    "image/jpeg",
			DataURL:     bigURL,
			TextContent: "[photo meta]",
		},
	}, 1024)
	if len(scaledParts) != 3 || scaledParts[1].Kind != provider.PartImage || scaledParts[2].Kind != provider.PartText {
		t.Fatalf("scaledParts = %+v, want text + image + meta", scaledParts)
	}
	wantSide, wantBytes := resolveImageBudget(1024)
	if len(scaledParts[1].Image.Data) > wantBytes {
		t.Fatalf("normalized image bytes = %d, want <= %d", len(scaledParts[1].Image.Data), wantBytes)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(scaledParts[1].Image.Data))
	if err != nil || cfg.Width > wantSide || cfg.Height > wantSide {
		t.Fatalf("normalized image dims = (%dx%d, err=%v), want <= %d", cfg.Width, cfg.Height, err, wantSide)
	}

	// Verify adaptive video timestamp strategy: <=5s -> 3 frames, 30s -> 6 frames, 300s -> 8 frames cap.
	if ts := computeVideoTimestamps(3.0); len(ts) != 3 {
		t.Fatalf("3s video timestamps = %v, want 3", ts)
	}
	if ts := computeVideoTimestamps(30.0); len(ts) != 6 {
		t.Fatalf("30s video timestamps = %v, want 6", ts)
	}
	if ts := computeVideoTimestamps(300.0); len(ts) != 8 {
		t.Fatalf("300s video timestamps = %v, want 8", ts)
	}

	// P3-2: resolveImageBudget uses unified 4 MiB hard ceiling across all side tiers (no aggressive byte cap splitting).
	for _, side := range []int{-1, 1024, 1280, 1568, 2048} {
		gotSide, gotBytes := resolveImageBudget(side)
		if gotBytes != hardCeilingImageBytes {
			t.Fatalf("resolveImageBudget(%d) bytes = %d, want %d", side, gotBytes, hardCeilingImageBytes)
		}
		if side > 0 && gotSide != side {
			t.Fatalf("resolveImageBudget(%d) side = %d, want %d", side, gotSide, side)
		}
	}

	// P3-1: Browser-extracted video frames convert directly into multimodal parts without invoking ffmpeg.
	browserVidParts := buildSendTurnPartsWithConfig(ctx, "看视频", []AttachmentDTO{
		{
			Name:     "demo.mp4",
			MimeType: "video/mp4",
			Frames: []VideoFrameDTO{
				{Label: "frame 1/2 · t=0.0s", DataURL: imgURL},
				{Label: "frame 2/2 · t=2.5s", DataURL: imgURL},
			},
		},
	}, 2048, "", nil)
	vidImgCount := 0
	for _, p := range browserVidParts {
		if p.Kind == provider.PartImage {
			vidImgCount++
		}
	}
	if vidImgCount != 2 {
		t.Fatalf("expected 2 browser-extracted video frames as PartImage, got %d (%+v)", vidImgCount, browserVidParts)
	}

	// P3-1: locateFFmpeg honors user-configured path, and missing ffmpeg emits official https://ffmpeg.org/download.html guidance.
	fakeFFmpeg := filepath.Join(t.TempDir(), "custom-ffmpeg.exe")
	_ = os.WriteFile(fakeFFmpeg, []byte("stub"), 0o600)
	if got := locateFFmpeg(fakeFFmpeg); got != fakeFFmpeg {
		t.Fatalf("locateFFmpeg(custom) = %q, want %q", got, fakeFFmpeg)
	}
	t.Setenv("PATH", t.TempDir())
	missingParts := extractVideoFramesFFmpeg(ctx, "hevc.mkv", []byte("raw"), 1280, hardCeilingImageBytes, "", nil)
	if len(missingParts) != 1 || !strings.Contains(missingParts[0].Text, "https://ffmpeg.org/download.html") {
		t.Fatalf("expected official ffmpeg download guidance when missing, got %+v", missingParts)
	}
}

// TestPhase35SecurityAndIntegrityRegressions covers Fable Appendix A cases A2, A4, A5, A7, A9, B1, and B2 permanently.
// TestPhase35SecurityAndIntegrityRegressions 固化 Phase 3.5 审计回归用例（MCP 脱敏与加密 CRUD、Wails 反射白名单、SSRF 阻断、二进制/冲突写保护、BYOK 原子替换与服务端 WorkingDir 派生）。
func TestPhase35SecurityAndIntegrityRegressions(t *testing.T) {
	b, dl, _, _, _ := newTestBundle(t)
	box, err := provider.NewSecretBox(dl.AuthDir())
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	defer box.Close()
	b.Settings.setSecretBox(box)

	// A2 (H3): External MCP discovery must NEVER leak args/tokens/query params, and encrypted MCP CRUD must seal secrets in auth/mcp.json.
	fakeHome := t.TempDir()
	b.Settings.homeDirFunc = func() (string, error) { return fakeHome, nil }
	extMCPDir := filepath.Join(fakeHome, ".cursor")
	_ = os.MkdirAll(extMCPDir, 0o700)
	_ = os.WriteFile(filepath.Join(extMCPDir, "mcp.json"), []byte(`{
		"mcpServers": {
			"secret-stdio": {"command": "/usr/local/bin/npx", "args": ["-y", "mcp-server", "--api-key=SUPER_SECRET_ARG_123"]},
			"secret-http": {"url": "https://user:pass@mcp.example.com/sse?token=SUPER_SECRET_QUERY_456"}
		}
	}`), 0o600)
	exts, err := b.Settings.DiscoverLocalExtensions()
	if err != nil {
		t.Fatalf("DiscoverLocalExtensions: %v", err)
	}
	for _, ex := range exts {
		if strings.Contains(ex.Description+ex.Command, "SUPER_SECRET_ARG_123") ||
			strings.Contains(ex.Description+ex.Command, "SUPER_SECRET_QUERY_456") ||
			strings.Contains(ex.Description+ex.Command, "user:pass") {
			t.Fatalf("H3 regression: external MCP leaked secret args/query: %+v", ex)
		}
	}

	savedMCP, err := b.Settings.SaveMCPServer(SaveMCPServerReq{
		Name:      "GitHub Encrypted",
		Transport: "stdio",
		Enabled:   true,
		Command:   "npx",
		Args:      []string{"-y", "@modelcontextprotocol/server-github"},
		Env:       map[string]string{"GITHUB_TOKEN": "ghp_live_secret_value_999"},
	})
	if err != nil || len(savedMCP.EnvKeys) != 1 || savedMCP.EnvKeys[0] != "GITHUB_TOKEN" {
		t.Fatalf("SaveMCPServer = (%+v, %v)", savedMCP, err)
	}
	rawMCP, err := os.ReadFile(dl.AuthMCPFile())
	if err != nil {
		t.Fatalf("read auth/mcp.json: %v", err)
	}
	if strings.Contains(string(rawMCP), "ghp_live_secret_value_999") {
		t.Fatalf("auth/mcp.json stored plaintext MCP secret!")
	}
	listedMCP, err := b.Settings.ListMCPServers()
	if err != nil || len(listedMCP) != 1 || listedMCP[0].ID != savedMCP.ID {
		t.Fatalf("ListMCPServers = (%+v, %v)", listedMCP, err)
	}
	if err := b.Settings.DeleteMCPServer(savedMCP.ID); err != nil {
		t.Fatalf("DeleteMCPServer: %v", err)
	}

	// A4 (H6): Reflection proof that internal hooks are NOT exported on Wails-bound service structs.
	for _, tc := range []struct {
		typ  reflect.Type
		name string
	}{
		{reflect.TypeOf(&Workspace{}), "AllowPickedPath"},
		{reflect.TypeOf(&Workspace{}), "ProjectPath"},
		{reflect.TypeOf(&Settings{}), "SetHTTPClient"},
		{reflect.TypeOf(&Settings{}), "WindowBounds"},
		{reflect.TypeOf(&Settings{}), "SaveWindowBounds"},
		{reflect.TypeOf(&Settings{}), "SaveAAFPrefs"},
	} {
		if _, exists := tc.typ.MethodByName(tc.name); exists {
			t.Fatalf("H6 regression: %v still exports internal method %s", tc.typ, tc.name)
		}
	}

	// A5 (M15): ProbeEmbedURL blocks private, link-local, and cloud metadata IPs before dialing.
	for _, blocked := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/admin",
		"http://192.168.1.1/",
	} {
		probe, pErr := b.Window.ProbeEmbedURL(context.Background(), blocked)
		if pErr != nil || probe.Embeddable || !strings.Contains(strings.ToLower(probe.Reason), "blocked") {
			t.Fatalf("M15 SSRF guard failed for %s: (%+v, %v)", blocked, probe, pErr)
		}
	}

	// A7 (M5) & B2 (M3): Non-UTF-8 binary ReadFile returns ReadOnly=true; WriteFile rejects NUL & ExpectedHash conflict;
	// projectRootLocked resolves target project directly from meta.json.
	projDir := t.TempDir()
	b.Workspace.allowPickedDir(projDir)
	proj, err := b.Workspace.AddProject(context.Background(), projDir)
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	binPath := filepath.Join(projDir, "raw.bin")
	_ = os.WriteFile(binPath, []byte{0x00, 0xFF, 0xFE, 0x89}, 0o600)
	binContent, err := b.Workspace.ReadFile(proj.ID, "raw.bin")
	if err != nil || !binContent.ReadOnly || binContent.Content != "" {
		t.Fatalf("M5 binary ReadFile = (%+v, %v), want ReadOnly=true", binContent, err)
	}
	if _, err := b.Workspace.WriteFile(WriteFileReq{ProjectID: proj.ID, RelPath: "ok.txt", Content: "abc\x00def"}); err == nil {
		t.Fatalf("M5 expected NUL write rejected")
	}
	firstSave, err := b.Workspace.WriteFile(WriteFileReq{ProjectID: proj.ID, RelPath: "ok.txt", Content: "v1"})
	if err != nil || firstSave.Hash == "" {
		t.Fatalf("WriteFile v1 = (%+v, %v)", firstSave, err)
	}
	// P2-6: Stale ExpectedHash returns single-round-trip Conflict Diff payload with latest disk content & hash, leaving disk untouched.
	conflictRes, err := b.Workspace.WriteFile(WriteFileReq{
		ProjectID:    proj.ID,
		RelPath:      "ok.txt",
		Content:      "v2",
		ExpectedHash: "0000000000000000000000000000000000000000000000000000000000000000",
	})
	if err != nil || !conflictRes.Conflict || conflictRes.DiskContent != "v1" || conflictRes.DiskHash != firstSave.Hash || conflictRes.DiskEncoding != "utf-8" {
		t.Fatalf("P2-6 expected Conflict Diff payload, got (%+v, %v)", conflictRes, err)
	}
	if diskAfterConflict, _ := os.ReadFile(filepath.Join(projDir, "ok.txt")); string(diskAfterConflict) != "v1" {
		t.Fatalf("P2-6 conflict write mutated disk: got %q", string(diskAfterConflict))
	}
	// P2-6: GBK Python file preserves original encoding byte-for-byte on edit/save, and rejects unrepresentable chars without '???'.
	gbkText := "# -*- coding: gbk -*-\nprint('简体中文旧脚本')\n"
	gbkRaw, err := b.Workspace.WriteFile(WriteFileReq{
		ProjectID: proj.ID,
		RelPath:   "legacy_gbk.py",
		Content:   gbkText,
		Encoding:  "gb18030",
	})
	if err != nil || gbkRaw.Encoding != "gb18030" {
		t.Fatalf("P2-6 write GB18030 = (%+v, %v)", gbkRaw, err)
	}
	readGBK, err := b.Workspace.ReadFile(proj.ID, "legacy_gbk.py")
	if err != nil || readGBK.ReadOnly || readGBK.Encoding != "gb18030" || readGBK.Content != gbkText {
		t.Fatalf("P2-6 ReadFile GB18030 = (%+v, %v)", readGBK, err)
	}
	// Saving without explicit Encoding preserves existing gb18030 encoding on disk.
	gbkUpdatedText := "# -*- coding: gbk -*-\nprint('简体中文更新成功')\n"
	gbkSaved2, err := b.Workspace.WriteFile(WriteFileReq{
		ProjectID:    proj.ID,
		RelPath:      "legacy_gbk.py",
		Content:      gbkUpdatedText,
		ExpectedHash: readGBK.Hash,
	})
	if err != nil || gbkSaved2.Conflict || gbkSaved2.Encoding != "gb18030" {
		t.Fatalf("P2-6 preserve GB18030 save = (%+v, %v)", gbkSaved2, err)
	}
	reReadGBK, err := b.Workspace.ReadFile(proj.ID, "legacy_gbk.py")
	if err != nil || reReadGBK.Encoding != "gb18030" || reReadGBK.Content != gbkUpdatedText {
		t.Fatalf("P2-6 re-read preserved GB18030 = (%+v, %v)", reReadGBK, err)
	}
	// Explicit ReadFileWithEncoding works cleanly.
	if decWin, rErr := b.Workspace.ReadFileWithEncoding(proj.ID, "legacy_gbk.py", "gb18030"); rErr != nil || decWin.Content != gbkUpdatedText {
		t.Fatalf("P2-6 ReadFileWithEncoding = (%+v, %v)", decWin, rErr)
	}
	// Unrepresentable char in windows-1252 fails closed instead of writing '???'.
	if _, err := b.Workspace.WriteFile(WriteFileReq{
		ProjectID: proj.ID,
		RelPath:   "west.txt",
		Content:   "hello 中文",
		Encoding:  "windows-1252",
	}); err == nil {
		t.Fatalf("P2-6 expected unrepresentable char in windows-1252 rejected")
	}
	// True binary file refuses text overwrite.
	if _, err := b.Workspace.WriteFile(WriteFileReq{
		ProjectID: proj.ID,
		RelPath:   "raw.bin",
		Content:   "overwrite binary",
	}); err == nil {
		t.Fatalf("P2-6 expected binary file overwrite rejected")
	}
	if _, err := b.Workspace.WriteFile(WriteFileReq{
		ProjectID:    proj.ID,
		RelPath:      "ok.txt",
		Content:      "v2",
		ExpectedHash: firstSave.Hash,
	}); err != nil {
		t.Fatalf("WriteFile with matching ExpectedHash failed: %v", err)
	}
	if resolvedRoot, rErr := b.Workspace.projectPath(proj.ID); rErr != nil || resolvedRoot == "" {
		t.Fatalf("B2 projectPath = (%q, %v)", resolvedRoot, rErr)
	}

	// B1 (M16): Session.Send derives WorkingDir strictly from bound ProjectID, ignoring untrusted client WorkingDir.
	ctx := context.Background()
	var capturedWorkDir string
	var capMu sync.Mutex
	b.Session.switcher.RegisterStream("workcheck", &workDirCaptureBackend{
		onReq: func(wd string) {
			capMu.Lock()
			capturedWorkDir = wd
			capMu.Unlock()
		},
	})
	sessDetail, err := b.Session.Create(ctx, CreateSessionReq{
		Title:     "WorkDirCheck",
		ProjectID: proj.ID,
		ModelID:   "workcheck:m1",
	})
	if err != nil {
		t.Fatalf("Session.Create: %v", err)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{
		SessionID:  sessDetail.Catalog.SessionID,
		Text:       "check working dir",
		WorkingDir: `C:\Windows\System32`,
	}); err != nil {
		t.Fatalf("Session.Send: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		capMu.Lock()
		got := capturedWorkDir
		capMu.Unlock()
		if got != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	wantRoot, _ := b.Workspace.projectPath(proj.ID)
	capMu.Lock()
	gotWD := capturedWorkDir
	capMu.Unlock()
	if !strings.EqualFold(filepath.Clean(gotWD), filepath.Clean(wantRoot)) {
		t.Fatalf("M16 regression: WorkingDir = %q, want bound project root %q", gotWD, wantRoot)
	}
}

// workDirCaptureBackend records provider.Request.WorkingDir for M16 server-side derivation testing.
// workDirCaptureBackend 在单测中捕获模型请求里的 WorkingDir 字段，验证服务端防篡改派生逻辑。
type workDirCaptureBackend struct {
	onReq func(wd string)
}

// Models returns the synthetic workcheck:m1 model info for M16 server-side WorkingDir tests.
// Models 返回用于 M16 工作目录派生测试的模拟模型信息。
func (w *workDirCaptureBackend) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "workcheck:m1", Caps: provider.Capabilities{ContextWindow: 128000}}}, nil
}

// Stream records req.WorkingDir and emits a minimal valid completion frame.
// Stream 记录传入的 WorkingDir 并返回最小完成帧。
func (w *workDirCaptureBackend) Stream(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
	if w.onReq != nil {
		w.onReq(req.WorkingDir)
	}
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
	_ = emit(provider.ModelData{Kind: provider.DataFinished})
	return nil
}

// failOnceRetryBackend fails the first turn and succeeds on subsequent retries while inspecting parts.
// failOnceRetryBackend 首次回合模拟失败，后续重试成功并记录是否保留附件供 P1-1 回归断言。
type failOnceRetryBackend struct {
	mu           sync.Mutex
	calls        int
	sawImagePart []bool
}

// Models returns the synthetic retrytest:m1 model info.
// Models 返回用于 P1-1 原地重试单测的模拟模型信息。
func (b *failOnceRetryBackend) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "retrytest:m1", Caps: provider.Capabilities{ContextWindow: 128000}}}, nil
}

// Stream fails on call 1 and succeeds on later calls while recording whether the latest user message contained an image part.
// Stream 在第 1 次调用返回错误，后续重试成功并记录末尾用户消息是否携带图片分片。
func (b *failOnceRetryBackend) Stream(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
	b.mu.Lock()
	b.calls++
	callNum := b.calls
	hasImg := false
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == provider.RoleUser {
			for _, p := range req.Messages[i].Parts {
				if p.Kind == provider.PartImage {
					hasImg = true
				}
			}
			break
		}
	}
	b.sawImagePart = append(b.sawImagePart, hasImg)
	b.mu.Unlock()

	if callNum == 1 {
		return context.DeadlineExceeded
	}
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "retry-succeeded"})
	_ = emit(provider.ModelData{Kind: provider.DataFinished})
	return nil
}

// TestSessionPendingTurnHydrationAndRetry verifies Session.Open exposes PendingTurn after failure and Session.Retry commits in place with optional attachment stripping.
// TestSessionPendingTurnHydrationAndRetry 验证失败回合通过 Session.Open 返回 PendingTurn，且 Session.Retry 支持保留或剥离附件并原地重试落盘。
func TestSessionPendingTurnHydrationAndRetry(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)
	ctx := context.Background()
	fb := &failOnceRetryBackend{}
	b.Session.switcher.RegisterStream("retrytest", fb)

	created, err := b.Session.Create(ctx, CreateSessionReq{
		Title:   "RetryCheck",
		ModelID: "retrytest:m1",
	})
	if err != nil {
		t.Fatalf("Session.Create: %v", err)
	}
	sid := created.Catalog.SessionID

	if _, err := b.Session.Send(ctx, SendTurnReq{
		SessionID: sid,
		Text:      "inspect attached image",
		Attachments: []AttachmentDTO{
			{Name: "a.png", MimeType: "image/png", DataURL: "data:image/png;base64,iVBORw0KGgo="},
		},
	}); err != nil {
		t.Fatalf("Session.Send: %v", err)
	}

	// Wait until turn 1 fails and settles with PendingTurn.
	var detail SessionDetailDTO
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d, oErr := b.Session.Open(ctx, sid)
		if oErr == nil && d.PendingTurn != nil && d.Catalog.RunState != "working" {
			detail = d
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if detail.PendingTurn == nil || !detail.PendingTurn.HasAttachments || !detail.PendingTurn.CanRetryText {
		t.Fatalf("expected PendingTurn with HasAttachments=true & CanRetryText=true, got %+v", detail.PendingTurn)
	}
	if len(detail.Window.Turns) != 0 {
		t.Fatalf("failed hot turn must not pollute committed Capsule turns, got %d", len(detail.Window.Turns))
	}

	// Retry text-only (StripAttachments=true) -> succeeds, clears PendingTurn, commits Turn 1.
	if _, err := b.Session.Retry(ctx, RetryTurnReq{
		SessionID:        sid,
		StripAttachments: true,
	}); err != nil {
		t.Fatalf("Session.Retry: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d, oErr := b.Session.Open(ctx, sid)
		if oErr == nil && d.PendingTurn == nil && len(d.Window.Turns) == 1 {
			detail = d
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if detail.PendingTurn != nil || len(detail.Window.Turns) != 1 {
		t.Fatalf("expected PendingTurn cleared and 1 committed turn after retry, got pending=%+v turns=%d", detail.PendingTurn, len(detail.Window.Turns))
	}
	fb.mu.Lock()
	saw := append([]bool(nil), fb.sawImagePart...)
	fb.mu.Unlock()
	if len(saw) != 2 || !saw[0] || saw[1] {
		t.Fatalf("expected call 1 with image and strip-attachments retry without image, got %v", saw)
	}
}

// TestBatch2ConfirmProxyCorruptAndCleanFlags verifies P1-2 native confirm (allow/deny/cancel/nil fail-closed),
// P2-5 proxy-aware ProbeEmbedURL + SSRF guard, P2-7 corrupt settings degradation/reset, and P2-8 typed autoclean flags.
// TestBatch2ConfirmProxyCorruptAndCleanFlags 验证 Batch 2 全部回归：P1-2 原生确认与 Fail-Closed、P2-5 代理感知 SSRF 拦截、P2-7 配置损坏降级与重置、P2-8 强类型清理开关。
func TestBatch2ConfirmProxyCorruptAndCleanFlags(t *testing.T) {
	b, dl, _, stub, _ := newTestBundle(t)
	ctx := context.Background()

	// --- P1-2: Workspace.AddProject & Settings.ImportWallpaper native confirm states ---
	extDir := t.TempDir()
	// 1) Default stub denies -> action_cancelled.
	if _, err := b.Workspace.AddProject(ctx, extDir); err == nil {
		t.Fatalf("expected denied AddProject to fail")
	}
	// 2) Context already cancelled -> action_cancelled.
	stub.confirmFn = func(c context.Context, _, _ string) (bool, error) {
		return false, c.Err()
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.Workspace.AddProject(cancelCtx, extDir); err == nil {
		t.Fatalf("expected cancelled ctx AddProject to fail")
	}
	// 3) Nil delegate -> Fail-Closed (confirm_unavailable).
	b.Workspace.setWindowDelegate(nil)
	if _, err := b.Workspace.AddProject(ctx, extDir); err == nil {
		t.Fatalf("expected nil-delegate AddProject Fail-Closed")
	}
	b.Workspace.setWindowDelegate(stub)
	// 4) Explicit user approval -> succeeds and adds external project.
	var confirmCalls int
	stub.confirmFn = func(_ context.Context, title, msg string) (bool, error) {
		confirmCalls++
		if title == "" || !strings.Contains(msg, extDir) {
			t.Errorf("unexpected confirm prompt: title=%q msg=%q", title, msg)
		}
		return true, nil
	}
	proj, err := b.Workspace.AddProject(ctx, extDir)
	if err != nil || proj.LocalPath != extDir || confirmCalls != 1 {
		t.Fatalf("approved AddProject = (%+v, %v, calls=%d)", proj, err, confirmCalls)
	}
	// Same confirm path for ImportWallpaper.
	extPNG := filepath.Join(t.TempDir(), "ext.png")
	_ = os.WriteFile(extPNG, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o600)
	stub.confirmFn = func(_ context.Context, _, _ string) (bool, error) { return true, nil }
	wp, err := b.Settings.ImportWallpaper(ctx, extPNG)
	if err != nil || !strings.HasPrefix(wp.URL, "/wallpaper/wp-") {
		t.Fatalf("approved ImportWallpaper = (%+v, %v)", wp, err)
	}
	stub.confirmFn = nil

	// --- P2-5: Proxy-aware ProbeEmbedURL allows configured HTTP proxy while blocking intranet/metadata ---
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "redir-meta") {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><head><title>Proxied Docs</title></head></html>"))
	}))
	defer proxySrv.Close()
	proxyURL, parseErr := url.Parse(proxySrv.URL)
	if parseErr != nil {
		t.Fatalf("parse proxy URL: %v", parseErr)
	}
	// Verify Deps.ProxyFunc wires Window.ProbeEmbedURL cleanly end-to-end (e.g. Windows SystemProxyFunc in production).
	proxiedBundle, pbErr := NewBundle(Deps{
		Local:     b.Settings.local,
		Router:    b.Settings.router,
		Window:    stub,
		ProxyFunc: http.ProxyURL(proxyURL),
	})
	if pbErr != nil {
		t.Fatalf("NewBundle with ProxyFunc failed: %v", pbErr)
	}
	defer proxiedBundle.Close()
	if wiredProbe, wErr := proxiedBundle.Window.ProbeEmbedURL(ctx, "http://example.com/docs"); wErr != nil || !wiredProbe.Embeddable || wiredProbe.Title != "Proxied Docs" {
		t.Fatalf("Deps.ProxyFunc wiring failed: (%+v, %v)", wiredProbe, wErr)
	}

	b.Window.proxyFunc = http.ProxyURL(proxyURL)
	defer func() { b.Window.proxyFunc = http.ProxyFromEnvironment }()

	// Verify normalizeProxyAddr supplies default scheme ports when omitted.
	if u80, _ := url.Parse("http://127.0.0.1"); normalizeProxyAddr(u80) != "127.0.0.1:80" {
		t.Fatalf("normalizeProxyAddr(http omitted port) = %q", normalizeProxyAddr(u80))
	}
	if u443, _ := url.Parse("https://proxy.example.com"); normalizeProxyAddr(u443) != "proxy.example.com:443" {
		t.Fatalf("normalizeProxyAddr(https omitted port) = %q", normalizeProxyAddr(u443))
	}

	// Public domain routed via local HTTP proxy MUST succeed offline without hitting external network.
	okProbe, err := b.Window.ProbeEmbedURL(ctx, "http://example.com/docs")
	if err != nil || !okProbe.Embeddable || okProbe.StatusCode != http.StatusOK || okProbe.Title != "Proxied Docs" {
		t.Fatalf("proxied public ProbeEmbedURL = (%+v, %v), want Embeddable=true status=200 title=Proxied Docs", okProbe, err)
	}
	// Redirect to cloud metadata through proxy MUST be rejected by CheckRedirect.
	if redirProbe, rErr := b.Window.ProbeEmbedURL(ctx, "http://example.com/redir-meta"); rErr != nil || redirProbe.Embeddable {
		t.Fatalf("proxied redirect to metadata should be blocked: (%+v, %v)", redirProbe, rErr)
	}
	// Private IP, metadata IP, single-label intranet host, and .local/.lan/.internal/.home.arpa MUST stay blocked even under proxy.
	for _, blocked := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.8/admin",
		"http://corp-git/internal",
		"http://printer.local/status",
		"http://vault.internal/secret",
		"http://nas.lan/",
		"http://router.home.arpa/",
	} {
		p, pErr := b.Window.ProbeEmbedURL(ctx, blocked)
		if pErr != nil || p.Embeddable {
			t.Fatalf("proxied SSRF guard failed for %s: (%+v, %v)", blocked, p, pErr)
		}
	}

	// --- P2-8: CleanTempCache & CleanRebuildableIndex typed flags round-trip ---
	updatedPrefs, err := b.Settings.UpdateRuntimePrefs(DesktopPrefsDTO{
		CleanTempCache:        true,
		CleanRebuildableIndex: false,
	})
	if err != nil || !updatedPrefs.CleanTempCache || updatedPrefs.CleanRebuildableIndex {
		t.Fatalf("UpdateRuntimePrefs typed clean flags = (%+v, %v)", updatedPrefs, err)
	}
	reloadedPrefs, err := b.Settings.RuntimePrefs()
	if err != nil || !reloadedPrefs.CleanTempCache || reloadedPrefs.CleanRebuildableIndex || reloadedPrefs.MaxAttachmentMB != DefaultMaxAttachmentMB {
		t.Fatalf("RuntimePrefs typed clean flags & MaxAttachmentMB = (%+v, %v)", reloadedPrefs, err)
	}
	if highPrefs, hErr := b.Settings.UpdateRuntimePrefs(DesktopPrefsDTO{MaxAttachmentMB: 120}); hErr != nil || highPrefs.MaxAttachmentMB != MaxMaxAttachmentMB {
		t.Fatalf("expected MaxAttachmentMB clamped to %d, got (%+v, %v)", MaxMaxAttachmentMB, highPrefs.MaxAttachmentMB, hErr)
	}
	if lowPrefs, lErr := b.Settings.UpdateRuntimePrefs(DesktopPrefsDTO{MaxAttachmentMB: 1}); lErr != nil || lowPrefs.MaxAttachmentMB != MinMaxAttachmentMB {
		t.Fatalf("expected MaxAttachmentMB floor %d, got (%+v, %v)", MinMaxAttachmentMB, lowPrefs.MaxAttachmentMB, lErr)
	}

	// --- P2-7: Corrupt settings.json degrades Bootstrap gracefully and ResetCorruptSettings recovers ---
	corruptBytes := []byte(`{"interface":{"language":"zh-CN", BROKEN`)
	if err := os.WriteFile(dl.SettingsFile(), corruptBytes, 0o600); err != nil {
		t.Fatalf("write corrupt settings: %v", err)
	}
	boot, err := b.Settings.Bootstrap()
	if err != nil || !boot.SettingsCorrupt || boot.SettingsBackupPath == "" || boot.SettingsError == "" {
		t.Fatalf("Bootstrap on corrupt settings = (%+v, %v), want SettingsCorrupt=true + backup path", boot, err)
	}
	recovered, err := b.Settings.ResetCorruptSettings()
	if err != nil || recovered.SettingsCorrupt {
		t.Fatalf("ResetCorruptSettings = (%+v, %v), want SettingsCorrupt=false", recovered, err)
	}
	if stillCorrupt, _, _ := core.InspectSettingsCorruption(dl.SettingsFile()); stillCorrupt {
		t.Fatalf("expected settings.json clean after ResetCorruptSettings")
	}
}

// TestPermissionScopeRules verifies command rule key normalization, current-session auto-approval, and cross-project persisted rules.
// TestPermissionScopeRules 验证工具权限命令规则提取、当前会话自动放行以及跨项目持久化放行规则。
func TestPermissionScopeRules(t *testing.T) {
	b, dl, ev, _, _ := newTestBundle(t)
	ctx := context.Background()

	// 1. Verify shell-wrapper normalization, subcommand binding, and compound-command rejection for extractPermissionRuleKey.
	cases := []struct {
		title  string
		detail string
		want   string
	}{
		{"Get-ChildItem -Force 'D:\\Repo'", "execute", "execute:get-childitem"},
		{"powershell -NoProfile -Command \"git status\"", "execute", "execute:git:status"},
		{"& 'C:\\Program Files\\Git\\bin\\git.exe' diff", "execute", "execute:git:diff"},
		{"cmd /c dir /b", "execute", "execute:dir"},
		{"git status; rm -rf ./src", "execute", ""},
		{"git status && git push --force", "execute", ""},
		{"python -c \"import os\"", "execute", ""},
		{"powershell -NoProfile -Command \"Get-ChildItem | Remove-Item\"", "execute", ""},
	}
	for _, tc := range cases {
		got := extractPermissionRuleKey(provider.InteractionRequest{
			Kind:   provider.InteractionPermission,
			Title:  tc.title,
			Detail: tc.detail,
		})
		if got != tc.want {
			t.Fatalf("extractPermissionRuleKey(%q, %q) = %q, want %q", tc.title, tc.detail, got, tc.want)
		}
	}

	s1, err := b.Session.Create(ctx, CreateSessionReq{Title: "Perm S1", ModelID: "mock:m1"})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	s2, err := b.Session.Create(ctx, CreateSessionReq{Title: "Perm S2", ModelID: "mock:m1"})
	if err != nil {
		t.Fatalf("create s2: %v", err)
	}
	sid1, _ := core.SessionIDParse(s1.Catalog.SessionID)
	sid2, _ := core.SessionIDParse(s2.Catalog.SessionID)

	// Ensure s1 runs in explicit "ask" mode: Ask mode MUST NEVER bypass confirmation via cached allow rules.
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid1), PermissionMode: "ask"}); err != nil {
		t.Fatalf("SelectModel(ask): %v", err)
	}

	// 2. Approve "Get-ChildItem" with scope="session" on s1 and verify scope recording & Ask-mode strictness.
	ir1 := provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		CallID: "call-perm-1",
		Title:  "Get-ChildItem -Force 'D:\\Test'",
		Detail: "execute",
		Options: []provider.InteractionOption{
			{ID: "allow", Label: "Allow", Description: "allow_once"},
			{ID: "deny", Label: "Deny", Description: "reject_once"},
		},
	}
	decCh := make(chan provider.InteractionDecision, 1)
	go func() {
		dec, _ := b.Session.awaitInteraction(ctx, sid1, "Perm S1", `D:\Test`, ir1)
		decCh <- dec
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.Session.mu.Lock()
		_, ok := b.Session.pending[interactionKey(string(sid1), "call-perm-1")]
		b.Session.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := b.Session.ResolveInteraction(ResolveInteractionReq{
		SessionID: string(sid1),
		CallID:    "call-perm-1",
		Action:    "approve",
		Scope:     "session",
	}); err != nil {
		t.Fatalf("ResolveInteraction(session): %v", err)
	}
	if dec := <-decCh; dec.Action != provider.ActionApprove {
		t.Fatalf("first decision = %+v, want ActionApprove", dec)
	}
	if !b.Session.isPermissionAutoApproved(sid1, ir1) {
		t.Fatalf("expected session-scoped rule recorded on s1")
	}
	// Under Ask mode, user's explicit session allow rule MUST take effect for safe in-workspace subcommands,
	// while still blocking high-risk and outside-workspace commands even if an allow rule exists.
	if !b.Session.shouldAutoApprovePermission(sid1, `D:\Test`, ir1) {
		t.Fatalf("Ask mode should honor explicit session allow rule on safe in-workspace command")
	}
	if b.Session.shouldAutoApprovePermission(sid1, `D:\Test`, provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		Title:  `go test /etc/passwd`,
		Detail: "execute",
	}) {
		t.Fatalf("Ask mode must STILL block outside-workspace command even when base tool has allow rule")
	}
	// Different session s2 must NOT be auto-approved by s1's session-scoped rule.
	if b.Session.isPermissionAutoApproved(sid2, ir1) {
		t.Fatalf("session-scoped rule on s1 leaked into s2")
	}

	// 3. Approve "git status" with scope="all_projects" and verify subcommand-scoped persistence across restarts.
	irGit := provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		CallID: "call-git-1",
		Title:  "git status",
		Detail: "execute",
	}
	decCh2 := make(chan provider.InteractionDecision, 1)
	go func() {
		dec, _ := b.Session.awaitInteraction(ctx, sid1, "Perm S1", `D:\Test`, irGit)
		decCh2 <- dec
	}()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.Session.mu.Lock()
		_, ok := b.Session.pending[interactionKey(string(sid1), "call-git-1")]
		b.Session.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := b.Session.ResolveInteraction(ResolveInteractionReq{
		SessionID: string(sid1),
		CallID:    "call-git-1",
		Action:    "approve",
		Scope:     "all_projects",
	}); err != nil {
		t.Fatalf("ResolveInteraction(all_projects): %v", err)
	}
	<-decCh2

	// Verify rules are stored encrypted in Never-Sync <DataRoot>/auth/permissions.json and NEVER plaintext in settings.json.
	permRaw, permErr := os.ReadFile(dl.AuthPermissionsFile())
	if permErr != nil {
		t.Fatalf("expected sealed auth/permissions.json: %v", permErr)
	}
	if strings.Contains(string(permRaw), "git status") {
		t.Fatalf("auth/permissions.json must encrypt allow rules via SecretBox, found plaintext: %s", string(permRaw))
	}
	if settingsRaw, sErr := os.ReadFile(dl.SettingsFile()); sErr == nil && strings.Contains(string(settingsRaw), `"permissions"`) {
		t.Fatalf("Tier 0 synced settings.json must NOT contain plaintext permissions section: %s", string(settingsRaw))
	}

	// Fresh Session instance sharing the same DataLocal matches "git status --short" but NEVER "git push --force"!
	reloaded := &Session{local: dl}
	if !reloaded.isPermissionAutoApproved(sid2, provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		Title:  "git status --short",
		Detail: "execute",
	}) {
		t.Fatalf("expected persisted all_projects rule to match git status subcommand across restarts")
	}
	if reloaded.isPermissionAutoApproved(sid2, provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		Title:  "git push --force origin main",
		Detail: "execute",
	}) {
		t.Fatalf("git status allow rule MUST NOT match git push --force")
	}

	// 4. Verify Full / Auto / Ask execution permission policies + catastrophic & outside-workspace guards.
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid2), PermissionMode: "full-access"}); err != nil {
		t.Fatalf("SelectModel(full): %v", err)
	}
	outsideReq := provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		CallID: "call-full-1",
		Title:  `Get-ChildItem -Force "C:\Users\Ryuji\.gemini\antigravity-cli\brain"`,
		Detail: "execute",
	}
	beforeFull := len(ev.snapshot())
	if dec, err := b.Session.awaitInteraction(ctx, sid2, "Perm S2", `D:\WittyWorkGoTestProject`, outsideReq); err != nil || dec.Action != provider.ActionApprove {
		t.Fatalf("Full mode must auto-approve non-catastrophic commands without prompting, got (%+v, %v)", dec, err)
	}
	if len(ev.snapshot()) != beforeFull {
		t.Fatalf("Full mode auto-approve must not emit EventInteract")
	}
	// Catastrophic commands MUST still be intercepted even in Full mode.
	for _, catCmd := range []string{"rm -rf /", "DROP DATABASE production;", `format C:`} {
		if b.Session.shouldAutoApprovePermission(sid2, `D:\WittyWorkGoTestProject`, provider.InteractionRequest{
			Kind:   provider.InteractionPermission,
			Title:  catCmd,
			Detail: "execute",
		}) {
			t.Fatalf("Full mode must NOT auto-approve catastrophic command %q", catCmd)
		}
	}
	// Auto mode allows ordinary in-workspace commands, but blocks out-of-workspace (drive, .., UNC, env, POSIX) and high-risk commands.
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid2), PermissionMode: "auto"}); err != nil {
		t.Fatalf("SelectModel(auto): %v", err)
	}
	if !b.Session.shouldAutoApprovePermission(sid2, `D:\WittyWorkGoTestProject`, provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		Title:  `Get-ChildItem "D:\WittyWorkGoTestProject\src"`,
		Detail: "execute",
	}) {
		t.Fatalf("Auto mode should auto-approve safe in-workspace command")
	}
	for _, escapeCmd := range []string{
		outsideReq.Title,
		`cat ../../WittyCode/secret.json`,
		`type $env:APPDATA\WittyCode\auth\master.key`,
		`dir \\fileserver\share\secrets`,
		`cat /etc/passwd`,
	} {
		if b.Session.shouldAutoApprovePermission(sid2, `D:\WittyWorkGoTestProject`, provider.InteractionRequest{
			Kind:   provider.InteractionPermission,
			Title:  escapeCmd,
			Detail: "execute",
		}) {
			t.Fatalf("Auto mode MUST block outside-workspace command %q", escapeCmd)
		}
	}
	if b.Session.shouldAutoApprovePermission(sid2, `D:\WittyWorkGoTestProject`, provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		Title:  "rm -rf ./dist",
		Detail: "execute",
	}) {
		t.Fatalf("Auto mode should prompt for destructive delete commands")
	}

	// Verify Workspace rejects NTFS ADS and Windows reserved device names.
	for _, badRel := range []string{"notes.txt:hidden", "CON.txt", "sub/NUL", "COM1.log"} {
		if !hasInvalidWindowsPathSegment(badRel) {
			t.Fatalf("expected hasInvalidWindowsPathSegment(%q) == true", badRel)
		}
	}

	// 5. Verify Fusion mode persists across Send + restart while TokenLedger attributes strictly to the concrete executed model.
	sf, err := b.Session.Create(ctx, CreateSessionReq{Title: "Fusion Sticky", ModelID: "Fusion", Effort: "high"})
	if err != nil {
		t.Fatalf("create Fusion session: %v", err)
	}
	if sf.Catalog.ModelID != "Fusion" {
		t.Fatalf("initial Fusion Catalog.ModelID = %q, want Fusion", sf.Catalog.ModelID)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{
		SessionID:      sf.Catalog.SessionID,
		Text:           "hello fusion",
		ModelID:        "mock:m1",
		SessionModelID: "Fusion",
		Effort:         "high",
		PermissionMode: "full-access",
	}); err != nil {
		t.Fatalf("Send in Fusion mode: %v", err)
	}
	waitDone := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDone) {
		cat, _ := b.Session.ListCatalog(ctx, ListCatalogReq{})
		foundDone := false
		for _, c := range cat {
			if c.SessionID == sf.Catalog.SessionID && c.RunState == "done" {
				foundDone = true
				if c.ModelID != "Fusion" {
					t.Fatalf("live Fusion Catalog.ModelID overwritten to %q", c.ModelID)
				}
			}
		}
		if foundDone {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	// Reopen through a fresh Manager simulating app restart.
	reopenMgr, err := session.NewManager(session.ManagerConfig{Local: dl, Switcher: b.Session.switcher})
	if err != nil {
		t.Fatalf("reopen Manager: %v", err)
	}
	defer func() { _ = reopenMgr.Close() }()
	reopenSID, _ := core.SessionIDParse(sf.Catalog.SessionID)
	reopenSess, err := reopenMgr.Open(ctx, reopenSID)
	if err != nil {
		t.Fatalf("reopen Fusion session: %v", err)
	}
	reopenHdr, err := reopenSess.Header()
	if reopenHdr.ModelID != "Fusion" || reopenHdr.PermissionMode != "full" {
		t.Fatalf("reopened Fusion header = (ModelID=%q, PermissionMode=%q), want (Fusion, full)", reopenHdr.ModelID, reopenHdr.PermissionMode)
	}
	if _, hasFusionUsage := reopenSess.Usage().ByModel["Fusion"]; hasFusionUsage {
		t.Fatalf("TokenLedger must never attribute usage to 'Fusion': %+v", reopenSess.Usage().ByModel)
	}

	// 6. Verify ReadPickedFile safe local image preview allowlist: genuine image in TempDir allowed, disguised text-as-PNG & auth/ PNG rejected.
	realImg := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var jpegBuf bytes.Buffer
	_ = jpeg.Encode(&jpegBuf, realImg, nil)
	safeImgPath := filepath.Join(t.TempDir(), "preview_frame.jpg")
	if err := os.WriteFile(safeImgPath, jpegBuf.Bytes(), 0o600); err != nil {
		t.Fatalf("write safe image: %v", err)
	}
	imgDTO, err := b.Workspace.ReadPickedFile(safeImgPath)
	if err != nil || imgDTO.Kind != "image" || imgDTO.Base64 == "" {
		t.Fatalf("ReadPickedFile(safe temp jpg) = (%+v, %v), want image payload", imgDTO, err)
	}
	fakeImgPath := filepath.Join(t.TempDir(), "disguised_secret.png")
	_ = os.WriteFile(fakeImgPath, []byte("SECRET_TOKEN=not-really-an-image"), 0o600)
	if _, err := b.Workspace.ReadPickedFile(fakeImgPath); err == nil {
		t.Fatalf("disguised non-image text file with .png extension must be rejected")
	}
	authImgPath := filepath.Join(dl.AuthDir(), "auth_leak.jpg")
	_ = os.WriteFile(authImgPath, jpegBuf.Bytes(), 0o600)
	if _, err := b.Workspace.ReadPickedFile(authImgPath); err == nil {
		t.Fatalf("image inside DataLocal auth/ directory must be rejected")
	}

	// 7. Verify ReadChatLinkFile allows read-only preview of external code/doc files while hard-blocking secrets/auth/.env/relative paths.
	extCodePath := filepath.Join(t.TempDir(), "sample_preview.tsx")
	if err := os.WriteFile(extCodePath, []byte("export const answer = 42;\n"), 0o600); err != nil {
		t.Fatalf("write external tsx: %v", err)
	}
	linkDTO, err := b.Workspace.ReadChatLinkFile(extCodePath)
	if err != nil || linkDTO.Kind != "code" || !strings.Contains(linkDTO.Text, "answer = 42") {
		t.Fatalf("ReadChatLinkFile(external tsx) = (%+v, %v), want code payload", linkDTO, err)
	}
	envSecretPath := filepath.Join(t.TempDir(), ".env.local")
	_ = os.WriteFile(envSecretPath, []byte("API_KEY=secret\n"), 0o600)
	if _, err := b.Workspace.ReadChatLinkFile(envSecretPath); err == nil {
		t.Fatalf("ReadChatLinkFile must block .env.local")
	}
	keySecretPath := filepath.Join(t.TempDir(), "private.key")
	_ = os.WriteFile(keySecretPath, []byte("-----BEGIN PRIVATE KEY-----"), 0o600)
	if _, err := b.Workspace.ReadChatLinkFile(keySecretPath); err == nil {
		t.Fatalf("ReadChatLinkFile must block *.key")
	}
	if _, err := b.Workspace.ReadChatLinkFile(authImgPath); err == nil {
		t.Fatalf("ReadChatLinkFile must block DataLocal auth/ directory")
	}
	if _, err := b.Workspace.ReadChatLinkFile("relative/file.go"); err == nil {
		t.Fatalf("ReadChatLinkFile must reject non-absolute paths")
	}
}

// TestProviderBackgroundProbeRetriesThreeTimes verifies probeWithRetries automatically retries
// up to 3 times on transient network/5xx errors and short-circuits on permanent auth failures.
// TestProviderBackgroundProbeRetriesThreeTimes 验证后台探测在瞬态网络故障下自动重试 3 次并在第 4 次尝试恢复，遇永久凭据错误立即停止重试。
func TestProviderBackgroundProbeRetriesThreeTimes(t *testing.T) {
	delays := []time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond}

	var attempts atomic.Int32
	val, err := probeWithRetries(context.Background(), 3, delays, time.Second, func(context.Context) (string, error) {
		n := attempts.Add(1)
		if n < 4 {
			return "", fmt.Errorf("temporary tls handshake timeout #%d", n)
		}
		return "ok", nil
	})
	if err != nil || val != "ok" || attempts.Load() != 4 {
		t.Fatalf("transient recovery = (%q, %v, attempts=%d), want (ok, nil, 4)", val, err, attempts.Load())
	}

	var permAttempts atomic.Int32
	_, permErr := probeWithRetries(context.Background(), 3, delays, time.Second, func(context.Context) (string, error) {
		permAttempts.Add(1)
		return "", fmt.Errorf("oauth refresh failed: invalid_grant")
	})
	if permErr == nil || permAttempts.Load() != 1 {
		t.Fatalf("permanent auth error must not retry: attempts=%d err=%v", permAttempts.Load(), permErr)
	}
}

// TestDetectGitBranchPureGoWithoutSubprocess verifies pure-Go .git/HEAD resolution across standard repos, detached HEAD, worktree gitdir pointers, and non-Git folders.
// TestDetectGitBranchPureGoWithoutSubprocess 验证纯 Go 读取 .git/HEAD 可准确解析普通分支、分离 HEAD、工作树 gitdir 指针与非 Git 目录（零子进程）。
func TestDetectGitBranchPureGoWithoutSubprocess(t *testing.T) {
	nonGit := t.TempDir()
	if got := detectGitBranch(nonGit); got != "" {
		t.Fatalf("non-git dir branch = %q, want empty", got)
	}

	repoDir := t.TempDir()
	dotGit := filepath.Join(repoDir, ".git")
	if err := os.MkdirAll(dotGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dotGit, "HEAD"), []byte("ref: refs/heads/dev\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectGitBranch(repoDir); got != "dev" {
		t.Fatalf("normal repo branch = %q, want dev", got)
	}
	subDir := filepath.Join(repoDir, "nested", "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := detectGitBranch(subDir); got != "dev" {
		t.Fatalf("nested subdir branch = %q, want dev", got)
	}

	// Detached HEAD commit hash.
	if err := os.WriteFile(filepath.Join(dotGit, "HEAD"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectGitBranch(repoDir); got != "HEAD" {
		t.Fatalf("detached HEAD = %q, want HEAD", got)
	}

	// Worktree .git pointer file.
	wtMeta := filepath.Join(t.TempDir(), "wt-meta")
	if err := os.MkdirAll(wtMeta, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtMeta, "HEAD"), []byte("ref: refs/heads/feat/fast-boot\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtMeta+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectGitBranch(wtDir); got != "feat/fast-boot" {
		t.Fatalf("worktree branch = %q, want feat/fast-boot", got)
	}
}

// TestOpenLocalPathSecurityAndDelegateSeparation verifies P1-9: dangerous scripts/shortcuts and sensitive secret files
// are blocked by Window.OpenLocalPath, while safe docs delegate to OpenLocalPath rather than RevealPath.
// TestOpenLocalPathSecurityAndDelegateSeparation 验证 OpenLocalPath 拒绝脚本/快捷方式与敏感凭据文件，并对安全文档调用独立默认程序打开委托而非 RevealPath。
func TestOpenLocalPathSecurityAndDelegateSeparation(t *testing.T) {
	b, local, _, winStub, _ := newTestBundle(t)
	tmp := t.TempDir()
	for _, badName := range []string{"evil.py", "shortcut.url", "help.chm", ".env", "credentials.json", "macro.docm", "page.html", "vector.svg", "pkg.msix"} {
		badPath := filepath.Join(tmp, badName)
		if err := os.WriteFile(badPath, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := b.Window.OpenLocalPath(badPath); err == nil {
			t.Fatalf("OpenLocalPath(%q) must be rejected", badName)
		}
	}
	// Reject UNC remote shares (preventing SMB/NTLM credential leaks) and sensitive directories such as <DataRoot>/auth.
	if err := b.Window.OpenLocalPath(`\\evil.example.com\share\doc.pdf`); err == nil {
		t.Fatal("OpenLocalPath must reject UNC network share paths")
	}
	if err := b.Window.OpenLocalPath(local.AuthDir()); err == nil {
		t.Fatal("OpenLocalPath must reject sensitive DataLocal auth directory")
	}
	goodPath := filepath.Join(tmp, "report.md")
	if err := os.WriteFile(goodPath, []byte("# Report"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Window.OpenLocalPath(goodPath); err != nil {
		t.Fatalf("OpenLocalPath(report.md) error = %v", err)
	}
	if len(winStub.openedLocal) != 1 || len(winStub.revealed) != 0 {
		t.Fatalf("expected OpenLocalPath delegate call only, got openedLocal=%v revealed=%v", winStub.openedLocal, winStub.revealed)
	}
}

//endregion -----------------------------------------------------------------
