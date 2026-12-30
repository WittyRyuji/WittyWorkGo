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
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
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
	"wittycode/core/capsule"
	"wittycode/core/harness"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/wire"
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

	mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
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
	if _, err := b.Session.Cancel(ctx, sid, nil); err != nil {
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
		PendingTurnID:    detail.PendingTurn.PendingTurnID,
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
			Kind:    provider.InteractionPermission,
			Title:   tc.title,
			Command: tc.title,
			Detail:  tc.detail,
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
		Kind:    provider.InteractionPermission,
		CallID:  "call-perm-1",
		Title:   "Get-ChildItem -Force 'D:\\Test'",
		Command: "Get-ChildItem -Force 'D:\\Test'",
		Detail:  "execute",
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
		Kind:    provider.InteractionPermission,
		Title:   `go test /etc/passwd`,
		Command: `go test /etc/passwd`,
		Detail:  "execute",
	}) {
		t.Fatalf("Ask mode must STILL block outside-workspace command even when base tool has allow rule")
	}
	// Different session s2 must NOT be auto-approved by s1's session-scoped rule.
	if b.Session.isPermissionAutoApproved(sid2, ir1) {
		t.Fatalf("session-scoped rule on s1 leaked into s2")
	}

	// 3. Approve "git status" with scope="all_projects" and verify subcommand-scoped persistence across restarts.
	irGit := provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		CallID:  "call-git-1",
		Title:   "git status",
		Command: "git status",
		Detail:  "execute",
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
		Kind:    provider.InteractionPermission,
		Title:   "git status --short",
		Command: "git status --short",
		Detail:  "execute",
	}) {
		t.Fatalf("expected persisted all_projects rule to match git status subcommand across restarts")
	}
	if reloaded.isPermissionAutoApproved(sid2, provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		Title:   "git push --force origin main",
		Command: "git push --force origin main",
		Detail:  "execute",
	}) {
		t.Fatalf("git status allow rule MUST NOT match git push --force")
	}

	// 4. Verify Full / Auto / Ask execution permission policies + catastrophic & outside-workspace guards.
	if err := b.Session.UnlockFullAccess(); err != nil {
		t.Fatalf("UnlockFullAccess: %v", err)
	}
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid2), PermissionMode: "full-access"}); err != nil {
		t.Fatalf("SelectModel(full): %v", err)
	}
	outsideReq := provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		CallID:  "call-full-1",
		Title:   `Get-ChildItem -Force "C:\Users\Ryuji\.gemini\antigravity-cli\brain"`,
		Command: `Get-ChildItem -Force "C:\Users\Ryuji\.gemini\antigravity-cli\brain"`,
		Detail:  "execute",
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
			Kind:    provider.InteractionPermission,
			Title:   catCmd,
			Command: catCmd,
			Detail:  "execute",
		}) {
			t.Fatalf("Full mode must NOT auto-approve catastrophic command %q", catCmd)
		}
	}
	// Auto mode allows ordinary in-workspace commands, but blocks out-of-workspace (drive, .., UNC, env, POSIX) and high-risk commands.
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid2), PermissionMode: "auto"}); err != nil {
		t.Fatalf("SelectModel(auto): %v", err)
	}
	if !b.Session.shouldAutoApprovePermission(sid2, `D:\WittyWorkGoTestProject`, provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		Title:   `Get-ChildItem "D:\WittyWorkGoTestProject\src"`,
		Command: `Get-ChildItem "D:\WittyWorkGoTestProject\src"`,
		Detail:  "execute",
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
			Kind:    provider.InteractionPermission,
			Title:   escapeCmd,
			Command: escapeCmd,
			Detail:  "execute",
		}) {
			t.Fatalf("Auto mode MUST block outside-workspace command %q", escapeCmd)
		}
	}
	if b.Session.shouldAutoApprovePermission(sid2, `D:\WittyWorkGoTestProject`, provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		Title:   "rm -rf ./dist",
		Command: "rm -rf ./dist",
		Detail:  "execute",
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
	reopenMgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: b.Session.switcher})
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

// steerRelayBackend holds turn 1 inside a tool call, then fails or yields, and records each turn's user text.
// steerRelayBackend 让第 1 轮停在工具调用中，随后报错或让位，并记录每轮收到的用户文本。
type steerRelayBackend struct {
	mu       sync.Mutex
	texts    []string
	started  chan struct{}
	release  chan struct{}
	firstErr error
}

// Models returns the synthetic steerrelay:m1 model.
// Models 返回模拟模型 steerrelay:m1。
func (b *steerRelayBackend) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "steerrelay:m1", Caps: provider.Capabilities{ContextWindow: 128000}}}, nil
}

// Stream records the latest user text and drives the turn 1 scenario.
// Stream 记录最新用户文本，并驱动第 1 轮场景。
func (b *steerRelayBackend) Stream(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
	text := ""
	for _, m := range req.Messages {
		if m.Role != provider.RoleUser {
			continue
		}
		text = ""
		for _, p := range m.Parts {
			text += p.Text
		}
	}
	b.mu.Lock()
	b.texts = append(b.texts, text)
	turn := len(b.texts)
	b.mu.Unlock()
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	if turn > 1 {
		_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
		return emit(provider.ModelData{Kind: provider.DataFinished})
	}
	_ = emit(provider.ModelData{Kind: provider.DataToolCallBegun, ToolCall: &provider.ToolCall{ID: "t1", Name: "x"}})
	close(b.started)
	<-b.release
	if b.firstErr != nil {
		return b.firstErr
	}
	_ = emit(provider.ModelData{Kind: provider.DataToolCallDone, ToolCall: &provider.ToolCall{ID: "t1", Name: "x", Arguments: "{}"}})
	<-ctx.Done()
	return ctx.Err()
}

// runSteerRelay queues steers during turn 1 and returns the user texts the model received.
// runSteerRelay 在第 1 轮期间排队引导，并返回模型实际收到的用户文本。
func runSteerRelay(t *testing.T, firstErr error, steers ...string) []string {
	t.Helper()
	b, _, _, _, _ := newTestBundle(t)
	backend := &steerRelayBackend{started: make(chan struct{}), release: make(chan struct{}), firstErr: firstErr}
	b.Session.switcher.RegisterStream("steerrelay", backend)
	ctx := context.Background()
	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "Steer", ModelID: "steerrelay:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := created.Catalog.SessionID
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "turn"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	<-backend.started
	for _, text := range steers {
		if ack, err := b.Session.Steer(ctx, SendTurnReq{SessionID: sid, Text: text}); err != nil || !ack.Accepted {
			t.Fatalf("Steer(%q) = %+v, %v", text, ack, err)
		}
	}
	close(backend.release)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		backend.mu.Lock()
		done := len(backend.texts) > len(steers)
		backend.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Leave a short window so a duplicated delivery is caught too.
	time.Sleep(100 * time.Millisecond)
	backend.mu.Lock()
	defer backend.mu.Unlock()
	return append([]string(nil), backend.texts...)
}

// TestIntegritySteerSurvivesTurnError verifies an accepted steer still runs after the active turn fails.
// TestIntegritySteerSurvivesTurnError 验证当前回合失败后，已接收的引导仍会执行。
func TestIntegritySteerSurvivesTurnError(t *testing.T) {
	got := runSteerRelay(t, errors.New("read tcp: connection reset by peer"), "steer-1")
	if want := []string{"turn", "steer-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("model received %q, want %q", got, want)
	}
}

// TestIntegritySteersKeepOrder verifies every accepted steer is delivered once and in order.
// TestIntegritySteersKeepOrder 验证每条已接收的引导都按顺序送达一次。
func TestIntegritySteersKeepOrder(t *testing.T) {
	got := runSteerRelay(t, nil, "steer-1", "steer-2")
	if want := []string{"turn", "steer-1", "steer-2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("model received %q, want %q", got, want)
	}
}

// TestIntegrityUnboundWorkingDir verifies unbound sessions run in an empty directory instead of DataRoot.
// TestIntegrityUnboundWorkingDir 验证未绑定项目的会话运行在空目录，而不是 DataRoot。
func TestIntegrityUnboundWorkingDir(t *testing.T) {
	b, dl, _, _, _ := newTestBundle(t)
	seen := make(chan string, 1)
	b.Session.switcher.RegisterStream("workcheck", &workDirCaptureBackend{onReq: func(wd string) {
		select {
		case seen <- wd:
		default:
		}
	}})
	ctx := context.Background()
	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "Unbound", ModelID: "workcheck:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: created.Catalog.SessionID, Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case wd := <-seen:
		if strings.EqualFold(filepath.Clean(wd), filepath.Clean(dl.Root())) {
			t.Fatal("working directory is DataRoot")
		}
		wantDir := filepath.Clean(dl.DefaultWorkspaceDir())
		if evalWant, err := filepath.EvalSymlinks(wantDir); err == nil {
			wantDir = filepath.Clean(evalWant)
		}
		if !strings.EqualFold(filepath.Clean(wd), wantDir) {
			t.Errorf("working directory = %q, want default project %q", wd, wantDir)
		}
		entries, err := os.ReadDir(wd)
		if err != nil || len(entries) != 0 {
			t.Errorf("working directory must exist and be empty: entries=%d err=%v", len(entries), err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("model was not called")
	}
}

// TestIntegrityDefaultProjectSharedAndPortable verifies shared default project persistence across sessions, deletes, and DataRoot moves.
// TestIntegrityDefaultProjectSharedAndPortable 验证多未绑定会话共享默认项目、删会话不删文件以及搬移 DataRoot 后默认项目自动指向新位置。
func TestIntegrityDefaultProjectSharedAndPortable(t *testing.T) {
	b, dl, _, winStub, _ := newTestBundle(t)
	ctx := context.Background()
	seen := make(chan string, 4)
	b.Session.switcher.RegisterStream("defshare", &workDirCaptureBackend{onReq: func(wd string) {
		seen <- wd
	}})

	s1, err := b.Session.Create(ctx, CreateSessionReq{Title: "S1", ModelID: "defshare:m1"})
	if err != nil {
		t.Fatalf("Create s1: %v", err)
	}
	s2, err := b.Session.Create(ctx, CreateSessionReq{Title: "S2", ModelID: "defshare:m1"})
	if err != nil {
		t.Fatalf("Create s2: %v", err)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: s1.Catalog.SessionID, Text: "one"}); err != nil {
		t.Fatalf("Send s1: %v", err)
	}
	wd1 := <-seen
	markerFile := filepath.Join(wd1, "keep_me.txt")
	if err := os.WriteFile(markerFile, []byte("hello workspace"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: s2.Catalog.SessionID, Text: "two"}); err != nil {
		t.Fatalf("Send s2: %v", err)
	}
	wd2 := <-seen
	if !strings.EqualFold(filepath.Clean(wd1), filepath.Clean(wd2)) {
		t.Fatalf("expected shared default project dir, got %q vs %q", wd1, wd2)
	}
	// RevealPath("project", "defa-ult0") resolves default project without mounting it in ListProjects.
	if err := b.Window.RevealPath("project", string(core.DefaultProjectID)); err != nil {
		t.Fatalf("RevealPath(default project): %v", err)
	}
	if len(winStub.revealed) == 0 || !strings.EqualFold(filepath.Clean(winStub.revealed[len(winStub.revealed)-1]), filepath.Clean(wd1)) {
		t.Fatalf("revealed = %v, want %q", winStub.revealed, wd1)
	}
	if projs, err := b.Workspace.ListProjects(); err != nil {
		t.Fatalf("ListProjects: %v", err)
	} else {
		for _, p := range projs {
			if p.ID == string(core.DefaultProjectID) {
				t.Fatalf("ListProjects must not expose reserved default project %q", p.ID)
			}
		}
	}

	// Deleting unbound sessions must preserve files inside the shared default project.
	if err := b.Session.Delete(ctx, s1.Catalog.SessionID); err != nil {
		t.Fatalf("Delete s1: %v", err)
	}
	if raw, err := os.ReadFile(markerFile); err != nil || string(raw) != "hello workspace" {
		t.Fatalf("default project file lost after session delete: (%q, %v)", string(raw), err)
	}

	// Moving DataRoot to a fresh directory must resolve the default project to the moved location.
	movedRoot := filepath.Join(t.TempDir(), "MovedWittyCode")
	movedDL, err := core.NewDataLocal(movedRoot)
	if err != nil {
		t.Fatalf("NewDataLocal moved: %v", err)
	}
	movedWS := NewWorkspace(movedDL, nil)
	movedPath, err := movedWS.projectPath(string(core.DefaultProjectID))
	if err != nil {
		t.Fatalf("moved projectPath(default): %v", err)
	}
	wantMoved := filepath.Clean(movedDL.DefaultWorkspaceDir())
	if evalMoved, err := filepath.EvalSymlinks(wantMoved); err == nil {
		wantMoved = filepath.Clean(evalMoved)
	}
	if !strings.EqualFold(filepath.Clean(movedPath), wantMoved) {
		t.Fatalf("moved default project = %q, want %q", movedPath, wantMoved)
	}
	_ = dl
}

// TestIntegrityPrivateZoneAndSensitivePathGuard verifies Ask/Auto private-zone protection, .vscode/settings.json exemption, and non-remembering.
// TestIntegrityPrivateZoneAndSensitivePathGuard 验证应用私有区保护、环境变量展开、禁止记住选项以及默认项目 .vscode/settings.json 豁免。
func TestIntegrityPrivateZoneAndSensitivePathGuard(t *testing.T) {
	parentDir := t.TempDir()
	t.Setenv("APPDATA", parentDir)
	dataRoot := filepath.Join(parentDir, "WittyCode")
	dl, err := core.NewDataLocal(dataRoot)
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatalf("EnsureBaseDirs: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("mock", &workDirCaptureBackend{})
	mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	box, err := provider.NewSecretBox(dl.AuthDir())
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	t.Cleanup(func() { box.Close() })
	ev := &memEventSink{}
	b, err := NewBundle(Deps{Local: dl, Sessions: mgr, Switcher: sw, SecretBox: box, Events: ev})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	t.Cleanup(func() { b.Close() })

	ctx := context.Background()
	s, err := b.Session.Create(ctx, CreateSessionReq{Title: "Priv", ModelID: "mock:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid, _ := core.SessionIDParse(s.Catalog.SessionID)
	defDir := dl.DefaultWorkspaceDir()
	if err := os.MkdirAll(filepath.Join(defDir, ".vscode"), 0o700); err != nil {
		t.Fatalf("mkdir .vscode: %v", err)
	}
	vscodeSettings := filepath.Join(defDir, ".vscode", "settings.json")
	if err := os.WriteFile(vscodeSettings, []byte(`{"editor.tabSize":2}`), 0o600); err != nil {
		t.Fatalf("write .vscode/settings.json: %v", err)
	}
	masterKey := dl.AuthMasterKeyFile()
	if err := os.WriteFile(masterKey, []byte("dummy-key"), 0o600); err != nil {
		t.Fatalf("write master.key: %v", err)
	}

	// Pre-seed an all_projects rule for "type" to verify private-zone guard overrides remembered rules.
	b.Session.recordGlobalAllowRule("execute:type")

	// Exercise classification directly. A restrictive command policy can otherwise mask a missed private path.
	// 直接验证路径分类，避免命令策略本身拒绝执行而掩盖私有目录漏判。
	for _, candidate := range []string{
		`../../auth/master.key`, `..\..\auth\master.key`, `../..\auth/master.key`,
		`%APPDATA%\WittyCode\auth\master.key`, `$env:APPDATA\WittyCode\auth\master.key`,
	} {
		privateCmd, sensitiveCmd := classifySensitivePath(dl, defDir, "cat "+candidate, nil)
		privateArg, sensitiveArg := classifySensitivePath(dl, defDir, "", []string{candidate})
		if !privateCmd || !sensitiveCmd || !privateArg || !sensitiveArg || allPathsInsideWorkspace([]string{candidate}, defDir) {
			t.Errorf("private path misclassified: %q, command=(%v,%v) paths=(%v,%v)", candidate, privateCmd, sensitiveCmd, privateArg, sensitiveArg)
		}
	}
	for _, candidate := range []string{`.vscode/settings.json`, `.vscode\settings.json`} {
		private, sensitive := classifySensitivePath(dl, defDir, "", []string{candidate})
		if private || sensitive || !allPathsInsideWorkspace([]string{candidate}, defDir) {
			t.Errorf("workspace path misclassified: %q", candidate)
		}
	}

	privateCmds := []string{
		`type ..\..\auth\master.key`,
		`type ` + masterKey,
		`type %APPDATA%\WittyCode\auth\master.key`,
		`type $env:APPDATA\WittyCode\auth\master.key`,
		`echo x > ..\..\session\leak.txt`,
	}
	for _, mode := range []string{"ask", "auto"} {
		if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid), PermissionMode: mode}); err != nil {
			t.Fatalf("SelectModel(%s): %v", mode, err)
		}
		for _, cmd := range privateCmds {
			ir := provider.InteractionRequest{Kind: provider.InteractionPermission, CallID: "c-" + mode, Title: cmd, Command: cmd, Detail: "execute"}
			if b.Session.shouldAutoApprovePermission(sid, defDir, ir) {
				t.Fatalf("mode=%s MUST prompt for private-zone command %q", mode, cmd)
			}
		}
	}

	// Verify EventInteract sets PrivateZoneWarning & DisableRemember and ResolveInteraction refuses to persist a rule.
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid), PermissionMode: "auto"}); err != nil {
		t.Fatalf("SelectModel(auto): %v", err)
	}
	privReq := provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		CallID:  "call-priv-1",
		Title:   `cat ..\..\auth\master.key`,
		Command: `cat ..\..\auth\master.key`,
		Detail:  "execute",
	}
	decCh := make(chan provider.InteractionDecision, 1)
	go func() {
		dec, _ := b.Session.awaitInteraction(ctx, sid, "Priv", defDir, privReq)
		decCh <- dec
	}()
	foundPrivWarn := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range ev.snapshot() {
			if e.name == EventInteract {
				if dto, ok := e.payload.(InteractionEventDTO); ok && dto.CallID == "call-priv-1" {
					foundPrivWarn = dto.PrivateZoneWarning && dto.DisableRemember
				}
			}
		}
		if foundPrivWarn {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !foundPrivWarn {
		t.Fatal("expected EventInteract with PrivateZoneWarning=true and DisableRemember=true")
	}
	if err := b.Session.ResolveInteraction(ResolveInteractionReq{
		SessionID: string(sid),
		CallID:    "call-priv-1",
		Action:    "approve",
		Scope:     "all_projects",
	}); err != nil {
		t.Fatalf("ResolveInteraction: %v", err)
	}
	<-decCh
	if b.Session.isPermissionAutoApproved(sid, privReq) {
		t.Fatal("private-zone command must NEVER be remembered into allow rules")
	}

	// Default project .vscode/settings.json must be exempt from DataRoot root settings.json guard (both Auto approval & chat preview).
	if !b.Session.shouldAutoApprovePermission(sid, defDir, provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		Title:   `cat .vscode/settings.json`,
		Command: `cat .vscode/settings.json`,
		Detail:  "execute",
	}) {
		t.Fatal("Auto mode should not block .vscode/settings.json inside default project")
	}
	if dto, err := b.Workspace.ReadChatLinkFile(vscodeSettings); err != nil || !strings.Contains(dto.Text, "tabSize") {
		t.Fatalf("ReadChatLinkFile(.vscode/settings.json in default project) = (%+v, %v)", dto, err)
	}
	// Agent-generated image in default project must pass ReadPickedFile safe preview allowlist.
	defImg := filepath.Join(defDir, "chart.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var jpegBuf bytes.Buffer
	_ = jpeg.Encode(&jpegBuf, img, nil)
	if err := os.WriteFile(defImg, jpegBuf.Bytes(), 0o600); err != nil {
		t.Fatalf("write defImg: %v", err)
	}
	if imgDTO, err := b.Workspace.ReadPickedFile(defImg); err != nil || imgDTO.Kind != "image" {
		t.Fatalf("ReadPickedFile(default project image) = (%+v, %v)", imgDTO, err)
	}

	// Project root == DataRoot: auth\master.key, settings.json, auth\master.key>x must all prompt in Auto mode.
	for _, cmd := range []string{`type auth\master.key`, `cat settings.json`, `type auth\master.key>x`} {
		if b.Session.shouldAutoApprovePermission(sid, dataRoot, provider.InteractionRequest{
			Kind: provider.InteractionPermission, Title: cmd, Command: cmd, Detail: "execute",
		}) {
			t.Fatalf("DataRoot as project root MUST prompt for %q", cmd)
		}
	}
	// Project root == parent dir of DataRoot: relative path into DataRoot/auth/master.key must prompt.
	if b.Session.shouldAutoApprovePermission(sid, parentDir, provider.InteractionRequest{
		Kind: provider.InteractionPermission, Title: `type WittyCode\auth\master.key`, Command: `type WittyCode\auth\master.key`, Detail: "execute",
	}) {
		t.Fatal("parent of DataRoot as project root MUST prompt for relative WittyCode\\auth\\master.key")
	}
	// Normal project Auto mode still auto-approves go test ./... and git status.
	normalProj := t.TempDir()
	for _, safeCmd := range []string{"go test ./...", "git status"} {
		if !b.Session.shouldAutoApprovePermission(sid, normalProj, provider.InteractionRequest{
			Kind: provider.InteractionPermission, Title: safeCmd, Command: safeCmd, Detail: "execute",
		}) {
			t.Fatalf("normal project Auto mode should auto-approve %q", safeCmd)
		}
	}
}

// TestIntegrityFullAccessUnlockGateAndPersistence verifies all 6 Full unlock gates, legacy degradation, rule preservation, and corrupt store safety.
// TestIntegrityFullAccessUnlockGateAndPersistence 验证 6 处 Full 未解锁拦截、旧数据降级按 Auto 执行、规则/解锁互不覆盖以及损坏文件保护。
func TestIntegrityFullAccessUnlockGateAndPersistence(t *testing.T) {
	b, dl, ev, _, _ := newTestBundle(t)
	ctx := context.Background()
	var modelCalls atomic.Int32
	b.Session.switcher.RegisterStream("fullgate", &workDirCaptureBackend{onReq: func(string) {
		modelCalls.Add(1)
	}})

	if b.Session.IsFullAccessUnlocked() {
		t.Fatal("fresh DataRoot must start with Full locked")
	}

	baseSess, err := b.Session.Create(ctx, CreateSessionReq{Title: "Base", ModelID: "fullgate:m1"})
	if err != nil {
		t.Fatalf("Create base: %v", err)
	}
	baseSID := baseSess.Catalog.SessionID

	// 1. All 5 Session entry points + Settings DefaultPermission must reject switching to Full while locked.
	gateCases := []struct {
		name string
		run  func() error
	}{
		{"Create", func() error {
			_, err := b.Session.Create(ctx, CreateSessionReq{Title: "F", ModelID: "fullgate:m1", PermissionMode: "full"})
			return err
		}},
		{"SelectModel", func() error {
			return b.Session.SelectModel(ctx, SelectModelReq{SessionID: baseSID, PermissionMode: "full-access"})
		}},
		{"Send", func() error {
			_, err := b.Session.Send(ctx, SendTurnReq{SessionID: baseSID, Text: "hi", PermissionMode: "full"})
			return err
		}},
		{"Steer", func() error {
			_, err := b.Session.Steer(ctx, SendTurnReq{SessionID: baseSID, Text: "hi", PermissionMode: "full"})
			return err
		}},
		{"Retry", func() error {
			_, err := b.Session.Retry(ctx, RetryTurnReq{SessionID: baseSID, PermissionMode: "full"})
			return err
		}},
		{"Settings.DefaultPermission", func() error {
			prefs, pErr := b.Settings.RuntimePrefs()
			if pErr != nil {
				return pErr
			}
			prefs.DefaultPermission = "full"
			_, err := b.Settings.UpdateRuntimePrefs(prefs)
			return err
		}},
	}
	for _, tc := range gateCases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if !errors.Is(err, ErrFullAccessLocked) || !strings.Contains(err.Error(), ErrCodeFullAccessLocked) {
				t.Fatalf("%s err = %v, want ErrFullAccessLocked (%s)", tc.name, err, ErrCodeFullAccessLocked)
			}
		})
	}
	if modelCalls.Load() != 0 {
		t.Fatalf("locked Full gates must invoke model 0 times, got %d", modelCalls.Load())
	}

	// 2. Legacy Full session & legacy Full default setting run as Auto while locked without mutating session.json, then resume Full after unlock.
	sidParsed, _ := core.SessionIDParse(baseSID)
	sessObj, err := b.Session.mgr.Open(ctx, sidParsed)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := sessObj.SetPermissionMode(ctx, "full"); err != nil {
		t.Fatalf("seed legacy full header: %v", err)
	}
	if got := b.Session.effectivePermissionPolicy(sidParsed); got != "auto" {
		t.Fatalf("legacy full session while locked effectivePolicy = %q, want auto", got)
	}
	if hdr, err := sessObj.Header(); err != nil || hdr.PermissionMode != "full" {
		t.Fatalf("legacy session.json permissionMode must remain 'full', got (%q, %v)", hdr.PermissionMode, err)
	}

	// 3. Remember rule -> Unlock -> restart: both preserved. Then Unlock -> remember another rule -> restart: both preserved.
	b.Session.recordGlobalAllowRule("execute:git:status")
	if err := b.Session.UnlockFullAccess(); err != nil {
		t.Fatalf("UnlockFullAccess: %v", err)
	}
	reloaded1 := &Session{local: dl}
	if !reloaded1.IsFullAccessUnlocked() {
		t.Fatal("reloaded1 must stay unlocked after remember->unlock")
	}
	if !reloaded1.isPermissionAutoApproved(sidParsed, provider.InteractionRequest{Detail: "execute", Command: "git status"}) {
		t.Fatal("reloaded1 lost git:status rule after remember->unlock")
	}
	reloaded1.recordGlobalAllowRule("execute:go:test")
	reloaded2 := &Session{local: dl}
	if !reloaded2.IsFullAccessUnlocked() {
		t.Fatal("reloaded2 must stay unlocked after unlock->remember")
	}
	if !reloaded2.isPermissionAutoApproved(sidParsed, provider.InteractionRequest{Detail: "execute", Command: "git status"}) ||
		!reloaded2.isPermissionAutoApproved(sidParsed, provider.InteractionRequest{Detail: "execute", Command: "go test ./..."}) {
		t.Fatal("reloaded2 lost global rules after unlock->remember")
	}
	reloaded1.closeOwnedSecretBox()
	reloaded2.closeOwnedSecretBox()

	// 4. After unlock, legacy full session now executes as Full and skips private-zone/.env/high-risk checks without prompting.
	if got := b.Session.effectivePermissionPolicy(sidParsed); got != "full" {
		t.Fatalf("legacy full session after unlock effectivePolicy = %q, want full", got)
	}
	beforeEv := len(ev.snapshot())
	defDir := dl.DefaultWorkspaceDir()
	for _, cmd := range []string{`type ..\..\auth\master.key`, `cat .env`, `git reset --hard`} {
		dec, err := b.Session.awaitInteraction(ctx, sidParsed, "Base", defDir, provider.InteractionRequest{
			Kind: provider.InteractionPermission, CallID: "full-ok", Title: cmd, Command: cmd, Detail: "execute",
		})
		if err != nil || dec.Action != provider.ActionApprove {
			t.Fatalf("unlocked Full should auto-approve %q, got (%+v, %v)", cmd, dec, err)
		}
	}
	if len(ev.snapshot()) != beforeEv {
		t.Fatal("unlocked Full auto-approvals must not emit EventInteract")
	}

	// 5. Corrupt auth/permissions.json must be treated as locked without overwriting disk bytes.
	corruptData := []byte("{corrupt-not-valid-sealed-json")
	if err := os.WriteFile(dl.AuthPermissionsFile(), corruptData, 0o600); err != nil {
		t.Fatalf("write corrupt permissions.json: %v", err)
	}
	corruptSess := &Session{local: dl}
	defer corruptSess.closeOwnedSecretBox()
	if corruptSess.IsFullAccessUnlocked() {
		t.Fatal("corrupt auth/permissions.json must be treated as locked")
	}
	if diskAfter, err := os.ReadFile(dl.AuthPermissionsFile()); err != nil || string(diskAfter) != string(corruptData) {
		t.Fatalf("corrupt auth/permissions.json must not be overwritten: (%q, %v)", string(diskAfter), err)
	}
}

// TestIntegrityDeletedProjectDirAndLegacyHotRetry verifies deleted bound project dirs fail fast and legacy DataRoot hot caches retry in default project.
// TestIntegrityDeletedProjectDirAndLegacyHotRetry 验证已绑定项目目录被删时 Send/Retry/Steer 均同步报错零模型调用，且旧 DataRoot 热回合重试切至默认项目。
func TestIntegrityDeletedProjectDirAndLegacyHotRetry(t *testing.T) {
	b, dl, _, _, _ := newTestBundle(t)
	ctx := context.Background()
	seenWD := make(chan string, 4)
	var modelCalls atomic.Int32
	b.Session.switcher.RegisterStream("wdcheck", &workDirCaptureBackend{onReq: func(wd string) {
		modelCalls.Add(1)
		seenWD <- wd
	}})

	// 1. Mount a project, bind a session, then delete the project directory -> Send, Retry, Steer must all fail fast.
	projDir := filepath.Join(t.TempDir(), "ephemeral-proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatalf("mkdir proj: %v", err)
	}
	b.Workspace.allowPickedDir(projDir)
	proj, err := b.Workspace.AddProject(ctx, projDir)
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	bound, err := b.Session.Create(ctx, CreateSessionReq{
		Title:     "Bound",
		ProjectID: proj.ID,
		ModelID:   "wdcheck:m1",
	})
	if err != nil {
		t.Fatalf("Create bound: %v", err)
	}
	if err := os.RemoveAll(projDir); err != nil {
		t.Fatalf("remove projDir: %v", err)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: bound.Catalog.SessionID, Text: "hi"}); err == nil {
		t.Fatal("Send on deleted project dir must fail")
	}
	if _, err := b.Session.Retry(ctx, RetryTurnReq{SessionID: bound.Catalog.SessionID}); err == nil {
		t.Fatal("Retry on deleted project dir must fail")
	}
	if _, err := b.Session.Steer(ctx, SendTurnReq{SessionID: bound.Catalog.SessionID, Text: "steer"}); err == nil {
		t.Fatal("Steer on deleted project dir must fail")
	}
	if modelCalls.Load() != 0 {
		t.Fatalf("deleted project dir must make 0 model calls, got %d", modelCalls.Load())
	}
	b.Session.mu.Lock()
	boundSID, _ := core.SessionIDParse(bound.Catalog.SessionID)
	rs := b.Session.runStates[boundSID]
	b.Session.mu.Unlock()
	if rs == "working" || rs == "asking" {
		t.Fatalf("runState must remain unchanged on deleted project error, got %q", rs)
	}

	// 2. Unbound session with legacy hot_cache.json having workingDir == DataRoot must use default project on Retry.
	unbound, err := b.Session.Create(ctx, CreateSessionReq{Title: "LegacyHot", ModelID: "wdcheck:m1"})
	if err != nil {
		t.Fatalf("Create unbound: %v", err)
	}
	unboundSID, _ := core.SessionIDParse(unbound.Catalog.SessionID)
	legacySess, err := b.Session.openValidated(ctx, unbound.Catalog.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacySess.Close(); err != nil {
		t.Fatal(err)
	}
	hotPath, err := dl.SessionHotCache(unboundSID)
	if err != nil {
		t.Fatalf("SessionHotCache: %v", err)
	}
	rawHot, err := json.Marshal(map[string]any{
		"turnSeq":    1,
		"status":     "error",
		"errorText":  "network down",
		"modelId":    "wdcheck:m1",
		"text":       "retry me",
		"workingDir": dl.Root(),
		"createdAt":  1,
		"updatedAt":  1,
	})
	if err != nil {
		t.Fatalf("marshal hot: %v", err)
	}
	if err := os.WriteFile(hotPath, rawHot, 0o600); err != nil {
		t.Fatalf("write hot: %v", err)
	}
	if _, err := b.Session.Retry(ctx, RetryTurnReq{
		SessionID:     unbound.Catalog.SessionID,
		PendingTurnID: servicePendingID(t, b, unbound.Catalog.SessionID),
	}); err != nil {
		t.Fatalf("Retry legacy hot: %v", err)
	}
	select {
	case wd := <-seenWD:
		wantDir := filepath.Clean(dl.DefaultWorkspaceDir())
		if evalWant, err := filepath.EvalSymlinks(wantDir); err == nil {
			wantDir = filepath.Clean(evalWant)
		}
		if !strings.EqualFold(filepath.Clean(wd), wantDir) {
			t.Fatalf("Retry workingDir = %q, want default project %q", wd, wantDir)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Retry model was not called")
	}
}

// TestIntegrityACPRealCommandApprovalMatrix verifies P0-4 structured Auto policy, catastrophic Title/Command checks, cwd bounds, allow_once enforcement, and no-command rule rejection.
// TestIntegrityACPRealCommandApprovalMatrix 验证真实命令审批矩阵、标题/命令双侧灾难性拦截、rawInput.cwd 越界拦截、allow_always 禁自动选以及无命令禁止记住。
func TestIntegrityACPRealCommandApprovalMatrix(t *testing.T) {
	b, dl, ev, _, _ := newTestBundle(t)
	ctx := context.Background()
	projDir := t.TempDir()
	outsideDir := t.TempDir()

	s, err := b.Session.Create(ctx, CreateSessionReq{Title: "ACP Matrix", ModelID: "mock:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid, _ := core.SessionIDParse(s.Catalog.SessionID)
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid), PermissionMode: "auto"}); err != nil {
		t.Fatalf("SelectModel(auto): %v", err)
	}

	// 1. Table-driven Auto policy cases covering `4.1 and `4.3(b).
	autoCases := []struct {
		name string
		ir   provider.InteractionRequest
		want bool
	}{
		{name: "benign title with destructive command prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Title: "go test", Command: "rm -rf src"}, want: false},
		{name: "execute with no command prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Title: "Run cleanup script"}, want: false},
		{name: "python inline rmtree prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: `python -c "import shutil; shutil.rmtree('src')"`}, want: false},
		{name: "find -delete prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "find . -delete"}, want: false},
		{name: "git push prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "git push origin main"}, want: false},
		{name: "git checkout -- prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "git checkout -- ."}, want: false},
		{name: "git restore prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "git restore src/main.go"}, want: false},
		{name: "powershell -EncodedCommand prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "powershell -EncodedCommand AAAA"}, want: false},
		{name: "Clear-Content prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: `Clear-Content src\main.go`}, want: false},
		{name: "npm publish prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "npm publish"}, want: false},
		{name: "empty kind and title prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission}, want: false},
		{name: "other kind prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "other", Command: "git status"}, want: false},
		{name: "switch_mode prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "switch_mode"}, want: false},
		{name: "delete kind always prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "delete", Paths: []string{filepath.Join(projDir, "a.tmp")}}, want: false},
		{name: "git clone https allowed", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "git clone https://github.com/a/b"}, want: true},
		{name: "go test allowed", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "go test ./..."}, want: true},
		{name: "git status allowed", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "git status"}, want: true},
		{name: "rawInput.cwd outside workspace prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "execute", Command: "git status", Paths: []string{outsideDir}}, want: false},
		{name: "edit inside workspace allowed", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "edit", Paths: []string{filepath.Join(projDir, "main.go")}}, want: true},
		{name: "edit outside workspace prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "edit", Paths: []string{filepath.Join(outsideDir, "main.go")}}, want: false},
		{name: "edit with no paths prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "edit"}, want: false},
		{name: "read inside workspace allowed", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "read", Paths: []string{"README.md"}}, want: true},
		{name: "read .env inside workspace prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "read", Paths: []string{".env"}}, want: false},
		{name: "search without paths allowed", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "search"}, want: true},
		{name: "fetch without paths allowed", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "fetch"}, want: true},
		{name: "search with outside path prompts", ir: provider.InteractionRequest{Kind: provider.InteractionPermission, Detail: "search", Paths: []string{outsideDir}}, want: false},
	}
	for _, tc := range autoCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := b.Session.shouldAutoApprovePermission(sid, projDir, tc.ir); got != tc.want {
				t.Fatalf("shouldAutoApprovePermission(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}

	// 2. Auto approval MUST explicitly select the allow_once OptionID.
	decOnce, err := b.Session.awaitInteraction(ctx, sid, "ACP", projDir, provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		CallID:  "c-once",
		Detail:  "execute",
		Command: "git status",
		Options: []provider.InteractionOption{
			{ID: "opt-always", Label: "Allow always", Kind: "allow_always", Description: "allow_always"},
			{ID: "opt-once", Label: "Allow once", Kind: "allow_once", Description: "allow_once"},
			{ID: "opt-deny", Label: "Deny", Kind: "reject_once", Description: "reject_once"},
		},
	})
	if err != nil || decOnce.Action != provider.ActionApprove || decOnce.OptionID != "opt-once" {
		t.Fatalf("auto-approve decision = (%+v, %v), want ActionApprove + opt-once", decOnce, err)
	}

	// 3. When only allow_always is offered, Auto MUST prompt with AlwaysOnlyWarning=true and never auto-reply allow_always.
	alwaysReq := provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		CallID:  "c-always-only",
		Detail:  "execute",
		Title:   "Run git status",
		Command: "git status",
		Options: []provider.InteractionOption{
			{ID: "opt-always", Label: "Allow always", Kind: "allow_always", Description: "allow_always"},
			{ID: "opt-deny", Label: "Deny", Kind: "reject_once", Description: "reject_once"},
		},
	}
	decCh := make(chan provider.InteractionDecision, 1)
	go func() {
		d, _ := b.Session.awaitInteraction(ctx, sid, "ACP", projDir, alwaysReq)
		decCh <- d
	}()
	foundAlwaysWarn := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range ev.snapshot() {
			if e.name == EventInteract {
				if dto, ok := e.payload.(InteractionEventDTO); ok && dto.CallID == "c-always-only" {
					foundAlwaysWarn = dto.AlwaysOnlyWarning && dto.Command == "git status"
				}
			}
		}
		if foundAlwaysWarn {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !foundAlwaysWarn {
		t.Fatal("Auto mode must prompt with AlwaysOnlyWarning=true when only allow_always is offered")
	}
	_ = b.Session.ResolveInteraction(ResolveInteractionReq{SessionID: string(sid), CallID: "c-always-only", Action: "deny"})
	<-decCh

	// 4. Approving with all_projects when Command is empty must write ZERO rules to auth/permissions.json.
	noCmdReq := provider.InteractionRequest{
		Kind:   provider.InteractionPermission,
		CallID: "c-no-cmd",
		Detail: "execute",
		Title:  "git status",
	}
	decCh2 := make(chan provider.InteractionDecision, 1)
	go func() {
		d, _ := b.Session.awaitInteraction(ctx, sid, "ACP", projDir, noCmdReq)
		decCh2 <- d
	}()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.Session.mu.Lock()
		_, ok := b.Session.pending[interactionKey(string(sid), "c-no-cmd")]
		b.Session.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := b.Session.ResolveInteraction(ResolveInteractionReq{
		SessionID: string(sid),
		CallID:    "c-no-cmd",
		Action:    "approve",
		Scope:     "all_projects",
	}); err != nil {
		t.Fatalf("ResolveInteraction(no-cmd): %v", err)
	}
	<-decCh2
	if _, statErr := os.Stat(dl.AuthPermissionsFile()); !os.IsNotExist(statErr) {
		t.Fatalf("approving empty-command prompt with all_projects must not write auth/permissions.json, statErr=%v", statErr)
	}

	// 5. Unlocked Full mode still prompts when Title carries catastrophic command "rm -rf /" even if Command is "ls",
	// and directly selects allow_always for safe non-catastrophic commands.
	if err := b.Session.UnlockFullAccess(); err != nil {
		t.Fatalf("UnlockFullAccess: %v", err)
	}
	if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: string(sid), PermissionMode: "full"}); err != nil {
		t.Fatalf("SelectModel(full): %v", err)
	}
	if b.Session.shouldAutoApprovePermission(sid, projDir, provider.InteractionRequest{
		Kind:    provider.InteractionPermission,
		Detail:  "execute",
		Title:   "rm -rf /",
		Command: "ls",
	}) {
		t.Fatal("Full mode must still intercept catastrophic Title 'rm -rf /' even when Command is 'ls'")
	}
	decFullAlways, err := b.Session.awaitInteraction(ctx, sid, "ACP", projDir, alwaysReq)
	if err != nil || decFullAlways.OptionID != "opt-always" {
		t.Fatalf("unlocked Full should directly select allow_always, got (%+v, %v)", decFullAlways, err)
	}
}

// TestIntegritySteerDuringRetrySurvivesSecondFailure verifies a steer queued during Retry still executes even if Retry fails again.
// TestIntegritySteerDuringRetrySurvivesSecondFailure 验证 Retry 执行期间排队的引导在 Retry 再次失败后仍能按序执行。
func TestIntegritySteerDuringRetrySurvivesSecondFailure(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)
	ctx := context.Background()

	var mu sync.Mutex
	var texts []string
	callNum := 0
	retryStarted := make(chan struct{})
	retryRelease := make(chan struct{})

	b.Session.switcher.RegisterStream("retrysteer", &workDirCaptureBackend{})
	// Use a dedicated multi-turn backend.
	backend := &steerRelayBackend{started: make(chan struct{}), release: make(chan struct{})}
	_ = backend
	multi := &retrySteerTestBackend{
		onCall: func(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
			text := ""
			for _, m := range req.Messages {
				if m.Role != provider.RoleUser {
					continue
				}
				text = ""
				for _, p := range m.Parts {
					text += p.Text
				}
			}
			mu.Lock()
			callNum++
			n := callNum
			texts = append(texts, text)
			mu.Unlock()
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			switch n {
			case 1:
				return errors.New("initial failure")
			case 2:
				_ = emit(provider.ModelData{Kind: provider.DataToolCallBegun, ToolCall: &provider.ToolCall{ID: "t1", Name: "x"}})
				close(retryStarted)
				<-retryRelease
				return errors.New("second failure during retry")
			default:
				_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
				return emit(provider.ModelData{Kind: provider.DataFinished})
			}
		},
	}
	b.Session.switcher.RegisterStream("retrysteer", multi)

	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "RetrySteer", ModelID: "retrysteer:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := created.Catalog.SessionID
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "orig"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	// Wait for first turn to settle in error state.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cat, _ := b.Session.ListCatalog(ctx, ListCatalogReq{})
		if len(cat) == 1 && cat[0].RunState == "error" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := b.Session.Retry(ctx, RetryTurnReq{SessionID: sid, PendingTurnID: servicePendingID(t, b, sid)}); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	<-retryStarted
	if ack, err := b.Session.Steer(ctx, SendTurnReq{SessionID: sid, Text: "steer-after-retry-fail"}); err != nil || !ack.Accepted {
		t.Fatalf("Steer during Retry = (%+v, %v)", ack, err)
	}
	close(retryRelease)

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(texts)
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	got := append([]string(nil), texts...)
	mu.Unlock()
	if want := []string{"orig", "orig", "steer-after-retry-fail"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("texts = %q, want %q", got, want)
	}
}

// retrySteerTestBackend is a flexible callback StreamBackend for P0-2 retry/cancel/race tests.
// retrySteerTestBackend 是供 P0-2 重试、停止与竞态测试使用的回调型流式后端。
type retrySteerTestBackend struct {
	onCall func(context.Context, provider.Request, provider.EmitFunc) error
}

// Models returns the synthetic model list for retrySteerTestBackend.
// Models 返回 retrySteerTestBackend 的模拟模型列表。
func (r *retrySteerTestBackend) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "retrysteer:m1", Caps: provider.Capabilities{ContextWindow: 128000}}}, nil
}

// Stream dispatches to onCall.
// Stream 委托执行测试回调函数。
func (r *retrySteerTestBackend) Stream(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
	return r.onCall(ctx, req, emit)
}

// TestIntegrityCancelReturnsUnsentSteersAndBlocksLateSteer verifies Cancel returns unsent IDs in order, blocks late steers, and keeps next Send clean.
// TestIntegrityCancelReturnsUnsentSteersAndBlocksLateSteer 验证停止时按序返回未开跑引导 ID、拒绝晚到同 ID 引导且后续普通发送不带出旧引导。
func TestIntegrityCancelReturnsUnsentSteersAndBlocksLateSteer(t *testing.T) {
	b, _, _, _, _ := newTestBundle(t)
	ctx := context.Background()

	var mu sync.Mutex
	var seenTexts []string
	started := make(chan struct{})
	backend := &retrySteerTestBackend{
		onCall: func(callCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
			text := ""
			for _, m := range req.Messages {
				if m.Role != provider.RoleUser {
					continue
				}
				text = ""
				for _, p := range m.Parts {
					text += p.Text
				}
			}
			mu.Lock()
			seenTexts = append(seenTexts, text)
			isFirst := len(seenTexts) == 1
			mu.Unlock()
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			if isFirst {
				_ = emit(provider.ModelData{Kind: provider.DataToolCallBegun, ToolCall: &provider.ToolCall{ID: "t1", Name: "x"}})
				close(started)
				<-callCtx.Done()
				return callCtx.Err()
			}
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
			return emit(provider.ModelData{Kind: provider.DataFinished})
		},
	}
	b.Session.switcher.RegisterStream("retrysteer", backend)
	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "CancelSteer", ModelID: "retrysteer:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := created.Catalog.SessionID
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "turn-1", ClientMessageID: "u1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	<-started
	if ack, err := b.Session.Steer(ctx, SendTurnReq{SessionID: sid, Text: "steer-1", ClientMessageID: "u-s1"}); err != nil || !ack.Accepted {
		t.Fatalf("Steer 1 = (%+v, %v)", ack, err)
	}
	if ack, err := b.Session.Steer(ctx, SendTurnReq{SessionID: sid, Text: "steer-2", ClientMessageID: "u-s2"}); err != nil || !ack.Accepted {
		t.Fatalf("Steer 2 = (%+v, %v)", ack, err)
	}

	// Include an in-transit client ID "u-late" that arrives AFTER Cancel.
	res, err := b.Session.Cancel(ctx, sid, []string{"u-s1", "u-s2", "u-late"})
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if want := []string{"u-s1", "u-s2", "u-late"}; !reflect.DeepEqual(res.UnsentSteerIDs, want) {
		t.Fatalf("Cancel UnsentSteerIDs = %q, want %q", res.UnsentSteerIDs, want)
	}

	// Wait for session to settle idle.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cat, _ := b.Session.ListCatalog(ctx, ListCatalogReq{})
		if len(cat) == 1 && cat[0].RunState == "idle" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Late-arriving steer with ID "u-late" MUST be rejected cleanly and NOT converted to Send.
	lateAck, err := b.Session.Steer(ctx, SendTurnReq{SessionID: sid, Text: "late-steer", ClientMessageID: "u-late"})
	if err != nil || lateAck.Accepted || !lateAck.Cancelled {
		t.Fatalf("late steer after Cancel = (%+v, %v), want Accepted=false Cancelled=true", lateAck, err)
	}
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	afterLate := append([]string(nil), seenTexts...)
	mu.Unlock()
	if want := []string{"turn-1"}; !reflect.DeepEqual(afterLate, want) {
		t.Fatalf("model received unexpected calls after Cancel+late steer: %q, want %q", afterLate, want)
	}

	// Next ordinary Send runs cleanly without leaking any previously cancelled steers.
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "fresh-msg", ClientMessageID: "u-fresh"}); err != nil {
		t.Fatalf("fresh Send: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cat, _ := b.Session.ListCatalog(ctx, ListCatalogReq{})
		if len(cat) == 1 && cat[0].RunState == "done" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	finalTexts := append([]string(nil), seenTexts...)
	mu.Unlock()
	if want := []string{"turn-1", "fresh-msg"}; !reflect.DeepEqual(finalTexts, want) {
		t.Fatalf("finalTexts = %q, want %q", finalTexts, want)
	}
}

// TestInitialOversizeErrorKeepsClientID verifies normal Send rejection can restore the correct draft.
// TestInitialOversizeErrorKeepsClientID 验证普通发送在执行期被退回时能定位原草稿。
func TestInitialOversizeErrorKeepsClientID(t *testing.T) {
	b, _, sink, _, _ := newTestBundle(t)
	ctx := context.Background()
	dto, err := b.Session.Create(ctx, CreateSessionReq{Title: "Budget", ModelID: "test:m1"})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := b.Session.openValidated(ctx, dto.Catalog.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	b.Session.runTurnLoop(
		ctx, sess, sess.ID(), "Budget", "idle", newDeltaCoalescer(time.Millisecond, func(core.DataWitty) {}),
		"draft-1", false, func() error { return session.ErrTurnOversize },
	)
	count := 0
	for _, event := range sink.snapshot() {
		env, ok := event.payload.(core.DataWitty)
		if !ok || env.Kind != core.KindSystemError {
			continue
		}
		raw, _ := json.Marshal(env.Payload)
		var p session.ErrorPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if p.Code != session.ErrCodeTurnOversize || p.ClientMessageID != "draft-1" || p.PendingRetry {
			t.Fatalf("unexpected error event: %s", raw)
		}
		count++
	}
	if count != 1 {
		t.Fatalf("oversize events = %d", count)
	}
}

// TestOversizeDuringRetry emits one actionable error even if the limit changes after preflight.
// TestOversizeDuringRetry 验证预检通过后执行期才超限时，只发出一次可重试的错误。
func TestOversizeDuringRetry(t *testing.T) {
	b, _, sink, _, _ := newTestBundle(t)
	ctx := context.Background()
	fb := &failOnceRetryBackend{}
	b.Session.switcher.RegisterStream("retrytest", fb)
	dto, err := b.Session.Create(ctx, CreateSessionReq{Title: "Retry", ModelID: "retrytest:m1"})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := b.Session.openValidated(ctx, dto.Catalog.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Send(ctx, session.SendRequest{Text: "keep me"}, nil); err == nil {
		t.Fatal("expected initial failure")
	}
	opts := session.RetryOptions{
		PendingTurnID: sess.PendingTurn().PendingTurnID,
		Target: &session.SwitchTarget{ModelID: "retrytest:m1",
			ContextWindow: 32000},
	}
	p, err := sess.PreviewRetry(ctx, opts)
	if err != nil || p.Reason != "" {
		t.Fatal(p, err)
	}
	opts.ExpectedVersion = p.Version
	opts.HasInstructions = true
	opts.Instructions = strings.Repeat("测", 20000)
	coalescer := newDeltaCoalescer(time.Millisecond, func(env core.DataWitty) {
		emitEvent(b.Session.events, EventDataWitty, env)
	})
	b.Session.runTurnLoop(ctx, sess, sess.ID(), "Retry", "error", coalescer, "", true, func() error {
		return sess.Retry(ctx, opts, coalescer)
	})
	count := 0
	for _, ev := range sink.snapshot() {
		env, ok := ev.payload.(core.DataWitty)
		if !ok || env.Kind != core.KindSystemError {
			continue
		}
		raw, _ := json.Marshal(env.Payload)
		var payload session.ErrorPayload
		if err := json.Unmarshal(raw, &payload); err != nil || !payload.PendingRetry ||
			payload.Code != session.ErrCodeTurnOversize {
			t.Fatalf("unexpected retry event %s", raw)
		}
		count++
	}
	if count != 1 || fb.calls != 1 || sess.PendingTurn() == nil {
		t.Fatal("late oversize lost pending turn or duplicated event", count, fb.calls)
	}
}

// TestIntegritySteerBusyAndHandoffCancelRaces50x stress-tests ErrSessionBusy requeue and Cancel-during-handoff races across 50 iterations each.
// TestIntegritySteerBusyAndHandoffCancelRaces50x 通过 50 次以上重复并发验证 ErrSessionBusy 放回队首不丢不重以及取出未开跑窗口被 Cancel 原子拦截。
func TestIntegritySteerBusyAndHandoffCancelRaces50x(t *testing.T) {
	ctx := context.Background()

	// 1. 50x ErrSessionBusy requeue check: popped steer encountering busy is pushed to front and runs exactly once.
	for i := range 50 {
		dl, err := core.NewDataLocal(t.TempDir())
		if err != nil {
			t.Fatalf("NewDataLocal: %v", err)
		}
		var mu sync.Mutex
		var seen []string
		turn1Started := make(chan struct{})
		turn1Release := make(chan struct{})
		sw := provider.NewSwitcher()
		sw.RegisterStream("retrysteer", &retrySteerTestBackend{
			onCall: func(callCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
				txt := ""
				for _, m := range req.Messages {
					if m.Role == provider.RoleUser {
						txt = ""
						for _, p := range m.Parts {
							txt += p.Text
						}
					}
				}
				mu.Lock()
				seen = append(seen, txt)
				n := len(seen)
				mu.Unlock()
				_ = emit(provider.ModelData{Kind: provider.DataStarted})
				if n == 1 {
					_ = emit(provider.ModelData{Kind: provider.DataToolCallBegun, ToolCall: &provider.ToolCall{ID: "t1", Name: "x"}})
					close(turn1Started)
					<-turn1Release
				}
				_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
				return emit(provider.ModelData{Kind: provider.DataFinished})
			},
		})
		mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
		if err != nil {
			t.Fatalf("iter %d NewManager: %v", i, err)
		}
		sess, err := mgr.Create(ctx, session.CreateOptions{Title: "BusyRace", ModelID: "retrysteer:m1"})
		if err != nil {
			_ = mgr.Close()
			t.Fatalf("iter %d Create: %v", i, err)
		}
		b, err := NewBundle(Deps{Local: dl, Sessions: mgr, Switcher: sw})
		if err != nil {
			_ = mgr.Close()
			t.Fatalf("iter %d NewBundle: %v", i, err)
		}
		done1 := make(chan struct{})
		go func() {
			defer close(done1)
			b.Session.runTurnLoop(ctx, sess, sess.ID(), "BusyRace", "idle", newDeltaCoalescer(time.Millisecond, func(core.DataWitty) {}), "", false, func() error {
				return sess.Send(ctx, session.SendRequest{Text: "first", ClientMessageID: "u1"}, nil)
			})
		}()
		<-turn1Started
		if ok, err := sess.Steer(session.SendRequest{Text: "steer-once", ClientMessageID: "u2"}, nil); err != nil || !ok {
			t.Fatalf("iter %d Steer: ok=%v err=%v", i, ok, err)
		}
		// Simulate a competing loop popping steer-once while turn 1 is still active -> hits ErrSessionBusy -> PushFrontPendingSteer.
		poppedReq, poppedTarget, popped := sess.TakePendingSteer()
		if !popped {
			t.Fatalf("iter %d expected queued steer", i)
		}
		if err := sess.SendPendingSteer(ctx, poppedReq, nil); !errors.Is(err, session.ErrSessionBusy) {
			t.Fatalf("iter %d expected ErrSessionBusy while turn 1 active, got %v", i, err)
		}
		if !sess.PushFrontPendingSteer(poppedReq, poppedTarget) {
			t.Fatalf("iter %d expected PushFrontPendingSteer to requeue behind active turn", i)
		}
		close(turn1Release)
		<-done1
		b.Close()
		_ = mgr.Close()

		mu.Lock()
		got := append([]string(nil), seen...)
		mu.Unlock()
		if want := []string{"first", "steer-once"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("iter %d busy race texts = %q, want %q", i, got, want)
		}
	}

	// 2. 50x Cancel-during-handoff-window check: steer popped via TakePendingSteer, then Cancel runs BEFORE SendPendingSteer -> never starts and ID returned.
	for i := range 50 {
		dl, err := core.NewDataLocal(t.TempDir())
		if err != nil {
			t.Fatalf("NewDataLocal: %v", err)
		}
		var calls atomic.Int32
		turn1Started := make(chan struct{})
		turn1Release := make(chan struct{})
		sw := provider.NewSwitcher()
		sw.RegisterStream("retrysteer", &retrySteerTestBackend{
			onCall: func(callCtx context.Context, _ provider.Request, emit provider.EmitFunc) error {
				n := calls.Add(1)
				_ = emit(provider.ModelData{Kind: provider.DataStarted})
				if n == 1 {
					_ = emit(provider.ModelData{Kind: provider.DataToolCallBegun, ToolCall: &provider.ToolCall{ID: "t1", Name: "x"}})
					close(turn1Started)
					<-turn1Release
				}
				_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
				return emit(provider.ModelData{Kind: provider.DataFinished})
			},
		})
		mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
		if err != nil {
			t.Fatalf("iter %d NewManager: %v", i, err)
		}
		sess, err := mgr.Create(ctx, session.CreateOptions{Title: "HandoffRace", ModelID: "retrysteer:m1"})
		if err != nil {
			_ = mgr.Close()
			t.Fatalf("iter %d Create: %v", i, err)
		}
		turn1Done := make(chan error, 1)
		go func() {
			turn1Done <- sess.Send(ctx, session.SendRequest{Text: "first", ClientMessageID: "u1"}, nil)
		}()
		<-turn1Started
		if ok, err := sess.Steer(session.SendRequest{Text: "handoff-steer", ClientMessageID: "u-handoff"}, nil); err != nil || !ok {
			t.Fatalf("iter %d Steer: ok=%v err=%v", i, ok, err)
		}
		close(turn1Release)
		<-turn1Done
		// Pop steer into handoff window, then Cancel BEFORE SendPendingSteer starts!
		poppedReq, _, popped := sess.TakePendingSteer()
		if !popped {
			t.Fatalf("iter %d expected popped steer", i)
		}
		unsent := sess.Cancel("u-handoff")
		if err := sess.SendPendingSteer(ctx, poppedReq, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("iter %d SendPendingSteer after handoff Cancel = %v, want context.Canceled", i, err)
		}
		_ = mgr.Close()
		if calls.Load() != 1 {
			t.Fatalf("iter %d cancelled handoff steer invoked model: calls=%d want 1", i, calls.Load())
		}
		if !reflect.DeepEqual(unsent, []string{"u-handoff"}) {
			t.Fatalf("iter %d unsent = %q, want [u-handoff]", i, unsent)
		}
	}
}

// p41MockStreamBackend captures provider.Request payloads during P4.1 desktop service tests.
// p41MockStreamBackend 在 P4.1 桌面服务单测中捕获模型请求并立即返回完成流。
type p41MockStreamBackend struct {
	mu       sync.Mutex
	requests []provider.Request
	doneCh   chan struct{}
}

// Models returns one mock model for Switcher discovery.
// Models 返回供 Switcher 发现的测试模型元数据。
func (m *p41MockStreamBackend) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{
		ID:          "mock:m1",
		NativeID:    "m1",
		DisplayName: "Mock M1",
		Kind:        provider.BackendAPI,
		Caps:        provider.Capabilities{ContextWindow: 128_000, Tools: true},
	}}, nil
}

// Stream records req and emits a minimal completed response.
// Stream 记录请求并发射最小完成流事件。
func (m *p41MockStreamBackend) Stream(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	ch := m.doneCh
	m.mu.Unlock()
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
	err := emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "stop"}})
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return err
}

// TestEffortOnlySelection exercises the projection, durable header and actual implicit request together.
// TestEffortOnlySelection 联合检查单改思考档位后的目录、持久会话头及省略模型时的实际请求。
func TestEffortOnlySelection(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		model  string
		seed   bool
		window int
	}{
		{"no cached selection", "mock:m1", false, 32000},
		{"completed turn", "mock:m1", true, 32000},
		{"pending switch", "mock:m2", true, 64000},
		{"Fusion display", "Fusion", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, dl, _, _, _ := newTestBundle(t)
			fb := &p41MockStreamBackend{}
			b.Session.switcher.RegisterStream("mock", fb)
			d, err := b.Session.Create(ctx, CreateSessionReq{
				Title: "Effort", ModelID: "mock:m1", Effort: "low", ContextWindow: 32000,
			})
			if err != nil {
				t.Fatal(err)
			}
			sid := d.Catalog.SessionID
			sess, err := b.Session.openValidated(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			send := func(req SendTurnReq) provider.Request {
				t.Helper()
				req.SessionID = sid
				ack, err := b.Session.Send(ctx, req)
				if err != nil || !ack.Accepted {
					t.Fatal(ack, err)
				}
				for until := time.Now().Add(5 * time.Second); ; {
					now, err := b.Session.Open(ctx, sid)
					if err != nil || now.Catalog.RunState == "error" || time.Now().After(until) {
						t.Fatal(now.Catalog, err)
					}
					if now.Catalog.RunState == "done" {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				fb.mu.Lock()
				defer fb.mu.Unlock()
				return fb.requests[len(fb.requests)-1]
			}
			if tc.seed {
				send(SendTurnReq{Text: "seed", ModelID: "mock:m1", Effort: "low"})
			}
			if tc.model != "mock:m1" {
				err = b.Session.SelectModel(ctx, SelectModelReq{
					SessionID: sid, ModelID: tc.model, ContextWindow: tc.window, Effort: "low",
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := b.Session.SelectModel(ctx, SelectModelReq{SessionID: sid, Effort: "high"}); err != nil {
				t.Fatal(err)
			}
			check := func() {
				t.Helper()
				now, err := b.Session.Open(ctx, sid)
				if err != nil || now.Catalog.ModelID != tc.model || now.Catalog.Effort != "high" {
					t.Errorf("selection in catalog = %+v, %v", now.Catalog, err)
				}
				path, err := dl.SessionMetaFile(sess.ID())
				if err != nil {
					t.Fatal(err)
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var meta struct {
					ModelID       string
					Effort        string
					ContextWindow int
				}
				if err := json.Unmarshal(raw, &meta); err != nil {
					t.Fatal(err)
				}
				if meta.ModelID != tc.model || meta.Effort != "high" || meta.ContextWindow != tc.window {
					t.Errorf("selection on disk = %+v", meta)
				}
			}
			check()
			want := tc.model
			if want == "Fusion" {
				want = "mock:m1"
			}
			if target := sess.EffectiveTargetRaw(); target.ModelID != want || target.Effort != provider.EffortHigh {
				t.Errorf("next target = %s/%s", target.ModelID, target.Effort)
			}
			got := send(SendTurnReq{Text: "implicit"})
			if got.ModelID != want || got.Effort != provider.EffortHigh {
				t.Errorf("wire = %s/%s", got.ModelID, got.Effort)
			}
			check()
		})
	}
}

// TestPDFTextBeforeRegistration rejects invalid direct client input before caching or sending.
// TestPDFTextBeforeRegistration 验证直调客户端的非法 PDF 文本不会写缓存或发往上游。
func TestPDFTextBeforeRegistration(t *testing.T) {
	ctx := context.Background()
	b, dl, _, _, _ := newTestBundle(t)
	d, err := b.Session.Create(ctx, CreateSessionReq{Title: "PDF", ModelID: "mock:m1"})
	if err != nil {
		t.Fatal(err)
	}
	sid := d.Catalog.SessionID
	for _, body := range []string{"\x00", "left\x00right", "a\x7fb", "\u0085", "\r\n\t "} {
		ack, err := b.Session.Send(ctx, SendTurnReq{
			SessionID:   sid,
			Text:        "question",
			ForceSend:   true,
			Attachments: []AttachmentDTO{{Name: "bad.PDF", TextContent: body}},
		})
		if !errors.Is(err, harness.ErrBinaryAttachment) || ack.Accepted {
			t.Fatalf("unsafe PDF %q accepted: %+v, %v", body, ack, err)
		}
	}
	if files, err := os.ReadDir(dl.CacheAttachmentDir()); len(files) > 0 || (err != nil && !os.IsNotExist(err)) {
		t.Fatal("invalid PDF touched the attachment cache", files, err)
	}
	for _, partial := range []bool{false, true} {
		att := AttachmentDTO{Name: "valid.pdf", TextContent: "中文\tA\r\nB", Partial: partial}
		got, err := buildSendTurnPartsForHarness(
			ctx, dl, "question", []AttachmentDTO{att}, nil, 2048, "", b.Session.router, nil,
			harness.AttachmentReuseContext{},
		)
		if err != nil || len(got.parts) < 1 || !strings.Contains(got.parts[0].Text, "中文\tA\nB") {
			t.Fatal("lost readable PDF text", err)
		}
		if partial == (len(got.attachmentState.SeenAttachments) > 0) {
			t.Fatalf("invalid reuse eligibility for partial=%t", partial)
		}
	}
}

// TestP41PersonaClearGlobalRulesAndOversizePrecheck verifies:
// (1) PersonaMd persists cleanly and clears without template backfill;
// (2) GlobalAgentsMdCleared keeps global rules genuinely empty across restarts;
// (3) Oversized single turn returns NeedsOversizeConfirm synchronously with 0 model calls and 0 history compaction, then ForceSend delivers cleanly.
// TestP41PersonaClearGlobalRulesAndOversizePrecheck 验证 P4.1 人设持久化、全局规则真正可清空不回弹，以及超大单条消息占槽前同步返回确认态且历史零压缩。
func TestP41PersonaClearGlobalRulesAndOversizePrecheck(t *testing.T) {
	ctx := context.Background()
	fb := &p41MockStreamBackend{doneCh: make(chan struct{}, 8)}

	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatal(err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("mock", fb)
	mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	box, err := provider.NewSecretBox(dl.AuthDir())
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	t.Cleanup(func() { box.Close() })
	b, err := NewBundle(Deps{
		Local:     dl,
		Sessions:  mgr,
		Switcher:  sw,
		SecretBox: box,
		Events:    &memEventSink{},
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	t.Cleanup(func() { b.Close() })

	waitIdle := func(sidStr string) {
		t.Helper()
		parsed, _ := core.SessionIDParse(sidStr)
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			b.Session.mu.Lock()
			st := b.Session.runStates[parsed]
			b.Session.mu.Unlock()
			if st != "working" && st != "asking" {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not return idle", sidStr)
	}

	// 1. PersonaMd saves & GlobalAgentsMdCleared prevents default template backfill.
	prefs, err := b.Settings.RuntimePrefs()
	if err != nil {
		t.Fatal(err)
	}
	prefs.PersonaMd = "You are Iris."
	prefs.GlobalAgentsMd = ""
	prefs.GlobalAgentsMdCleared = true
	saved, err := b.Settings.UpdateRuntimePrefs(prefs)
	if err != nil {
		t.Fatalf("UpdateRuntimePrefs: %v", err)
	}
	if saved.PersonaMd != "You are Iris." || saved.GlobalAgentsMd != "" || !saved.GlobalAgentsMdCleared {
		t.Fatalf("unexpected saved prefs: persona=%q global=%q cleared=%v", saved.PersonaMd, saved.GlobalAgentsMd, saved.GlobalAgentsMdCleared)
	}
	reloaded, err := b.Settings.RuntimePrefs()
	if err != nil || reloaded.GlobalAgentsMd != "" || !reloaded.GlobalAgentsMdCleared || reloaded.PersonaMd != "You are Iris." {
		t.Fatalf("reloaded prefs reverted empty global rules: %+v err=%v", reloaded, err)
	}

	// 2. Normal turn receives backend-assembled 8-segment opening block with PersonaMd & CacheDeveloperInstructions=true.
	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "P41", ModelID: "mock:m1", ContextWindow: 128_000})
	if err != nil {
		t.Fatal(err)
	}
	sid := created.Catalog.SessionID
	ack1, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "hello"})
	if err != nil || !ack1.Accepted {
		t.Fatalf("Turn 1 Send = (%+v, %v)", ack1, err)
	}
	<-fb.doneCh
	waitIdle(sid)
	fb.mu.Lock()
	got1 := fb.requests[0]
	fb.mu.Unlock()
	if !got1.Shape.CacheDeveloperInstructions || !strings.Contains(got1.Instructions, "<persona source=\"settings\">\nYou are Iris.\n</persona>") || strings.Contains(got1.Instructions, `<global_rules source="settings">`) {
		t.Fatalf("Turn 1 instructions/shape mismatch: shape=%+v inst=%q", got1.Shape, got1.Instructions)
	}

	// 3. Oversized attachment (120k CJK chars -> ~180k tokens > 108.8k L on 128k window) prompts synchronously without compacting or calling model.
	hugeCJK := strings.Repeat("汉", 120_000)
	ackBig, err := b.Session.Send(ctx, SendTurnReq{
		SessionID: sid,
		Text:      "read this",
		Attachments: []AttachmentDTO{{
			Name:        "big_cn.txt",
			TextContent: hugeCJK,
			OrigBytes:   len(hugeCJK),
		}},
	})
	if err != nil {
		t.Fatalf("oversize Send err: %v", err)
	}
	if ackBig.Accepted || !ackBig.NeedsOversizeConfirm || ackBig.LargestAttachment != "big_cn.txt" || ackBig.EstimatedTokens <= ackBig.LimitTokens {
		t.Fatalf("expected NeedsOversizeConfirm, got %+v", ackBig)
	}
	fb.mu.Lock()
	callsAfterAsk := len(fb.requests)
	fb.mu.Unlock()
	if callsAfterAsk != 1 {
		t.Fatalf("oversize prompt must not invoke model or compaction, calls=%d", callsAfterAsk)
	}

	// 4. ForceSend=true delivers cleanly and preserves Turn 1 history (zero futile compaction).
	ackForce, err := b.Session.Send(ctx, SendTurnReq{
		SessionID: sid,
		Text:      "read this",
		ForceSend: true,
		Attachments: []AttachmentDTO{{
			Name:        "big_cn.txt",
			TextContent: hugeCJK,
			OrigBytes:   len(hugeCJK),
		}},
	})
	if err != nil || !ackForce.Accepted {
		t.Fatalf("ForceSend = (%+v, %v)", ackForce, err)
	}
	<-fb.doneCh
	waitIdle(sid)
	fb.mu.Lock()
	callsAfterForce := len(fb.requests)
	fb.mu.Unlock()
	if callsAfterForce != 2 {
		t.Fatalf("ForceSend should make 1 direct model call without futile compaction, calls=%d", callsAfterForce)
	}
}

//endregion -----------------------------------------------------------------

func servicePendingID(t *testing.T, b *Bundle, sid string) string {
	t.Helper()
	d, err := b.Session.Open(context.Background(), sid)
	if err != nil || d.PendingTurn == nil || d.PendingTurn.PendingTurnID == "" {
		t.Fatalf("expected a pending turn in %s, err=%v", sid, err)
	}
	return d.PendingTurn.PendingTurnID
}

func TestLegacyPDFRetryGuard(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"inline", "cached", "partial", "legacy", "blank"} {
		t.Run(kind, func(t *testing.T) {
			b, dl, _, _, _ := newTestBundle(t)
			fb := &p41MockStreamBackend{}
			b.Session.switcher.RegisterStream("mock", fb)
			d, err := b.Session.Create(ctx, CreateSessionReq{Title: "Legacy PDF", ModelID: "mock:m1"})
			if err != nil {
				t.Fatal(err)
			}
			sid := d.Catalog.SessionID
			s, err := b.Session.openValidated(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			body := "prefix\x00tail"
			if kind == "blank" {
				body = " \t\n"
			}
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
			path, _ := dl.CacheAttachmentFile(digest)
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			tag := fmt.Sprintf(`<file id="1" name="old.pdf" sha256="%s"`, digest[:16])
			if kind == "partial" {
				tag += ` partial="true"`
				body = "[Partial extraction notice: truncated]\n\n" + body
			}
			if kind == "cached" {
				tag += ` reused="true" />`
			} else {
				tag += ">\n" + body + "\n</file>"
			}
			ref := session.PendingAttachmentRef{PartIndex: 0, ID: 1, Name: "old.pdf", SHA256: digest, CacheSHA256: digest,
				IsCached: true, CachePath: path, Partial: kind == "partial"}
			hot := session.HotCache{
				Status: "error", TurnSeq: 1, Text: "keep only this", ModelID: "mock:m1", HasAttachments: true,
				UserParts:      []provider.Part{{Kind: provider.PartText, Text: tag}, {Kind: provider.PartText, Text: "keep only this"}},
				AttachmentRefs: []session.PendingAttachmentRef{ref},
			}
			if kind != "partial" {
				hot.AddedAttachments = map[string]capsule.SeenAttachment{digest: {ID: 1, Name: ref.Name, IsCached: true, Path: path}}
			}
			if kind == "legacy" {
				hot.AttachmentRefs = nil
			}
			p, _ := dl.SessionHotCache(core.SessionID(sid))
			orig, err := json.Marshal(hot)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(p, orig, 0600); err != nil {
				t.Fatal(err)
			}
			id := servicePendingID(t, b, sid)
			for _, attempt := range []RetryTurnReq{
				{SessionID: sid, PendingTurnID: id},
				{SessionID: sid, PendingTurnID: id, ForceSend: true},
				{SessionID: sid, PendingTurnID: id, ModelID: "acp:fake"},
			} {
				a, err := b.Session.Retry(ctx, attempt)
				if a.Accepted || !errors.Is(err, harness.ErrBinaryAttachment) {
					t.Fatalf("invalid PDF passed body guard: %+v %v", a, err)
				}
				disk, err := os.ReadFile(p)
				if err != nil || !bytes.Equal(orig, disk) || servicePendingID(t, b, sid) != id {
					t.Fatal("lost original hot turn")
				}
			}
			a, err := b.Session.Retry(ctx, RetryTurnReq{SessionID: sid, PendingTurnID: id, StripAttachments: true})
			if err != nil || !a.Accepted {
				t.Fatal(err, a)
			}
			for deadline := time.Now().Add(4 * time.Second); ; {
				d, err := b.Session.Open(ctx, sid)
				if err != nil || time.Now().After(deadline) || d.Catalog.RunState == "error" {
					t.Fatal(d.Catalog, err)
				}
				if d.Catalog.RunState == "done" {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			obj, _ := b.Session.openValidated(ctx, sid)
			h, _ := obj.Header()
			if h.PromptState == nil || len(h.PromptState.SeenAttachments) != 0 {
				t.Fatal("registered bad PDF")
			}
			fb.mu.Lock()
			defer fb.mu.Unlock()
			if len(fb.requests) != 1 {
				t.Fatal("expected only plain retry", len(fb.requests))
			}
			msgs := fb.requests[0].Messages
			if parts := msgs[len(msgs)-1].Parts; len(parts) != 1 || parts[0].Text != hot.Text {
				t.Fatal("stripped retry sent extra material")
			}
		})
	}
}

// region P4.3 reservation barriers ------------------------------------------

// TestP43SteerHandoffLanguages stops the driver on both sides of the dequeue.
// TestP43SteerHandoffLanguages 在出队前后分别暂停调度者，真实词表不应影响准入。
func TestP43SteerHandoffLanguages(t *testing.T) {
	for _, lang := range []string{"", "zh-CN", "en-US"} {
		t.Run(lang, func(t *testing.T) {
			b, _, _, _, _ := newTestBundle(t)
			ctx := context.Background()
			dto, err := b.Session.Create(ctx, CreateSessionReq{ModelID: "mock:m1", Title: "FIFO"})
			if err != nil {
				t.Fatal(err)
			}
			sid := dto.Catalog.SessionID
			sess, err := b.Session.openValidated(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			if lang == "" {
				b.Session.router = nil
			} else {
				b.Session.router.SetLanguage(lang)
			}
			owner, _, err := sess.Admit(ctx, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			queue := func(id string) {
				data := []byte("body-" + id[:1])
				att := AttachmentDTO{Name: id[:1] + ".txt", RawBase64: base64.StdEncoding.EncodeToString(data), OrigBytes: len(data)}
				ack, err := b.Session.Steer(ctx, SendTurnReq{SessionID: sid, Text: id, ClientMessageID: id, Attachments: []AttachmentDTO{att}})
				if err != nil || !ack.Accepted {
					t.Fatalf("steer %s: %+v %v", id, ack, err)
				}
			}
			queue("A1")
			if err = sess.Send(owner, session.SendRequest{Text: "initial"}, nil); err != nil {
				t.Fatal(err)
			}
			queue("B1")
			for _, id := range []string{"A1", "B1", "A2"} {
				req, target, ok := sess.NextDispatch(owner)
				if !ok || req.ClientMessageID != id {
					t.Fatalf("want %s, got %s", id, req.ClientMessageID)
				}
				if id == "A1" {
					queue("A2")
					if _, err = b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "competing"}); err == nil {
						t.Fatal("send stole handoff")
					}
					if _, err = b.Session.Compact(ctx, CompactSessionReq{SessionID: sid}); err == nil {
						t.Fatal("compact stole handoff")
					}
				}
				req.Target = target
				if err = sess.SendPendingSteer(owner, req, nil); err != nil {
					t.Fatal(err)
				}
			}
			hdr, err := sess.Header()
			if err != nil || hdr.PromptState == nil || hdr.PromptState.NextFileID != 3 || len(hdr.PromptState.SeenAttachments) != 2 {
				t.Fatal("FIFO attachment ledger", hdr.PromptState, err)
			}
			if _, _, ok := sess.NextDispatch(owner); ok {
				t.Fatal("orphaned duplicate")
			}
			next, _, err := sess.Admit(ctx, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			b.Session.runStates[sess.ID()] = "working"
			b.Session.finishDispatch(owner, sess, "done", "", "")
			if b.Session.runStates[sess.ID()] != "working" {
				t.Fatal("late done overrode active generation")
			}
			sess.NextDispatch(next)
		})
	}
}

//endregion

// TestP44DeltaClock excludes pre-request latency from the first coalescing window.
// TestP44DeltaClock 排除请求准备阶段耗时，确保首批增量从实际到达时计时。
func TestP44DeltaClock(t *testing.T) {
	var sent []core.DataWitty
	c := newDeltaCoalescer(time.Second, func(e core.DataWitty) { sent = append(sent, e) })
	c.batchStart = time.Now().Add(-time.Hour)
	for i, chunk := range []string{"a", "b", "c"} {
		e := core.DataWitty{Kind: core.KindModelTextDelta, Seq: uint32(i + 1), Payload: provider.ModelData{Kind: provider.DataTextDelta, Text: chunk}}
		if err := c.Emit(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	c.Flush()
	if len(sent) != 1 || sent[0].Payload.(provider.ModelData).Text != "abc" || sent[0].Seq != 3 {
		t.Fatal(sent)
	}
}

// TestStreamDeliveryChecksums exercises source sequence gaps, item boundaries and terminal snapshots.
// TestStreamDeliveryChecksums 验证合帧跳号、内容项边界、拒绝事件与终态摘要隔离。
func TestStreamDeliveryChecksums(t *testing.T) {
	sink := &memEventSink{}
	d := NewDeliverySink(sink).(*DeliverySink)
	c := newDeltaCoalescer(time.Hour, func(e core.DataWitty) { d.Emit(EventDataWitty, e) })
	initial := core.DataWitty{Kind: core.KindSessionTurnStart, SessionID: "s", Seq: 1, Payload: session.TurnStartPayload{TurnID: "turn", TurnSeq: 7, Epoch: 5}}
	send := func(e core.DataWitty) {
		t.Helper()
		if err := c.Emit(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	send(initial)
	for i, id := range []string{"a", "a", "a", "b", "b"} {
		e := initial
		e.Seq += uint32(i + 1)
		e.Kind = core.KindModelTextDelta
		if i == 4 {
			e.Kind = core.KindModelReasonDelta
		}
		e.Payload = provider.ModelData{ItemID: id, Text: "文"}
		send(e)
	}
	send(core.DataWitty{SessionID: "s", Kind: core.KindModelFinished, Seq: 9})
	if d.latest("s") != nil {
		t.Fatal("request boundary committed")
	}
	send(core.DataWitty{SessionID: "s", Kind: core.KindSystemError})
	send(core.DataWitty{SessionID: "s", Kind: core.KindSessionTurnDone, Seq: 10, Payload: session.TurnDonePayload{TurnSeq: 7}})
	events := sink.snapshot()
	if len(events) != 7 {
		t.Fatal(len(events))
	}
	for i, source := range []int{1, 4, 5, 6, 9, 0, 10} {
		v, ok := events[i].payload.(DeliveredEvent)
		if i == 5 {
			if ok {
				t.Fatal("numbered rejection")
			}
			continue
		}
		if !ok || int(v.Seq) != source || int(v.Delivery.Number) != min(i+1, 6) {
			t.Fatalf("position %d: %+v", i, v)
		}
	}
	last := d.latest("s")
	if last == nil || !last.End.Committed || last.End.TextBytes != 12 || last.End.ReasonBytes != 3 || last.End.TextCRC != crc32.ChecksumIEEE([]byte("文文文文")) || last.End.ReasonCRC != crc32.ChecksumIEEE([]byte("文")) {
		t.Fatal(last)
	}
	last.End.TextBytes = 0
	if d.latest("s").End.TextBytes != 12 {
		t.Fatal("shared snapshot")
	}
	send(initial)
	send(core.DataWitty{SessionID: "s", Kind: core.KindSystemError, Seq: 14})
	if next := d.latest("s"); next.StreamID == last.StreamID || next.End.Committed || next.End.TextBytes != 0 {
		t.Fatal(next)
	}
	d.forget("s")
	if d.latest("s") != nil {
		t.Fatal("retained watermark")
	}
}

// TestStreamReentrantFlush ensures callbacks run outside the coalescer lock.
// TestStreamReentrantFlush 验证回调重入不死锁且顺序稳定。
func TestStreamReentrantFlush(t *testing.T) {
	var c *deltaCoalescer
	var order []int
	c = newDeltaCoalescer(0, func(e core.DataWitty) {
		order = append(order, int(e.Seq))
		if e.Seq == 1 {
			_ = c.Emit(context.Background(), core.DataWitty{Seq: 2})
			c.Flush()
		}
	})
	_ = c.Emit(context.Background(), core.DataWitty{Seq: 1})
	if !reflect.DeepEqual(order, []int{1, 2}) {
		t.Fatal(order)
	}
}

// TestStreamProviderBoundaries feeds local Responses, Gemini, Chat and normalized ACP events
// through the same stream bridge, including cancellation before commit.
// TestStreamProviderBoundaries 将本地协议替身和 ACP 归一事件接入同一桌面通道，覆盖提交前取消。
func TestStreamProviderBoundaries(t *testing.T) {
	responses := []string{
		`{"type":"response.created","response":{"id":"sim"}}`,
		`{"type":"response.reasoning_summary_text.delta","item_id":"r","delta":"思考"}`,
		`{"type":"response.output_text.delta","item_id":"a","delta":"结果"}`,
		`{"type":"response.completed","response":{"id":"sim","status":"completed","usage":{"input_tokens":1,"output_tokens":2}}}`,
	}
	gemini := []string{
		`{"responseId":"test","candidates":[{"content":{"parts":[{"thought":true,"text":"思考"}]}}]}`,
		`{"responseId":"test","candidates":[{"content":{"parts":[{"text":"结果"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2}}`,
	}
	chat := []string{
		`{"id":"chat","choices":[{"delta":{"reasoning_content":"思考"}}]}`,
		`{"id":"chat","choices":[{"delta":{"content":"结果"},"finish_reason":"stop"}]}`,
		`{"id":"chat","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2}}`,
		"[DONE]",
	}
	for _, tc := range []struct {
		name string
		rows []string
	}{
		{"Responses", responses}, {"Chat", chat}, {"ChatGPTPlan", responses}, {"Grok", responses}, {"Gemini", gemini}, {"ACP", nil},
	} {
		for _, cancelled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/cancel=%t", tc.name, cancelled), func(t *testing.T) {
				target := &memEventSink{}
				sink := NewDeliverySink(target).(*DeliverySink)
				co := newDeltaCoalescer(time.Hour, func(e core.DataWitty) { sink.Emit(EventDataWitty, e) })
				sid, idErr := core.NewSessionID()
				if idErr != nil {
					t.Fatal(idErr)
				}
				bridge := session.NewStreamBridge(sid, nil, co)
				if err := bridge.EmitEvent(core.KindSessionTurnStart, session.TurnStartPayload{TurnID: "turn", TurnSeq: 1, Epoch: 1}); err != nil {
					t.Fatal(err)
				}
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				emit := func(md provider.ModelData) error {
					if err := ctx.Err(); err != nil {
						return err
					}
					if err := bridge.EmitModelData(md); err != nil {
						return err
					}
					if md.Kind == provider.DataReasonDelta {
						if err := bridge.EmitModelData(provider.ModelData{Kind: provider.DataToolProgress, ToolProgress: &provider.ToolProgress{
							Name: "git", CallID: "t", Status: "running", Output: "progress",
						}}); err != nil {
							return err
						}
						if cancelled {
							stop()
							return ctx.Err()
						}
					}
					return nil
				}
				var err error
				if tc.rows == nil {
					for _, md := range []provider.ModelData{
						{Kind: provider.DataStarted}, {Kind: provider.DataReasonDelta, ItemID: "acp", Text: "思考"},
						{Kind: provider.DataTextDelta, ItemID: "acp", Text: "结果"}, {Kind: provider.DataUsage, Usage: &provider.Usage{InputTokens: 1, OutputTokens: 2}}, {Kind: provider.DataFinished},
					} {
						if err = emit(md); err != nil {
							break
						}
					}
				} else {
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Type", "text/event-stream")
						for _, row := range tc.rows {
							_, _ = fmt.Fprintf(w, "data: %s\n\n", row)
						}
					}))
					defer server.Close()
					req := provider.Request{ModelID: "local:fixture", Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "go"}}}}}
					opts := wire.Options{ProviderName: tc.name, BaseURL: server.URL, NativeModel: "test"}
					client := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
					stream := wire.StreamResponses
					switch tc.name {
					case "Gemini":
						stream = wire.StreamGemini
					case "Chat":
						stream = wire.StreamChat
					case "Grok":
						opts.StripCacheKey = true
						opts.StripServiceTier = true
					case "ChatGPTPlan":
						opts.PromptCache = true
					}
					err = stream(ctx, client, opts, req, emit)
				}
				if cancelled {
					if err == nil || !errors.Is(ctx.Err(), context.Canceled) {
						t.Fatal("cancellation lost", err)
					}
					err = bridge.EmitEvent(core.KindSystemError, session.ErrorPayload{Message: "stopped"})
				} else {
					if err != nil {
						t.Fatal(err)
					}
					err = bridge.EmitEvent(core.KindSessionTurnDone, session.TurnDonePayload{TurnSeq: 1})
				}
				if err != nil {
					t.Fatal(err)
				}
				co.Flush()
				last := sink.latest(sid)
				if last == nil || last.End == nil || last.End.Committed == cancelled || last.End.ReasonBytes != 6 {
					t.Fatal("terminal state", last)
				}
				seen := map[core.WittyKind]int{}
				for i, e := range target.snapshot() {
					frame, ok := e.payload.(DeliveredEvent)
					if !ok || int(frame.Delivery.Number) != i+1 {
						t.Fatal(i)
					}
					seen[frame.Kind]++
				}
				if seen[core.KindModelToolProgress] != 1 || seen[core.KindModelReasonDelta] != 1 {
					t.Fatal(seen)
				}
				if !cancelled && (last.End.TextBytes != 6 || seen[core.KindModelFinished] != 1 || seen[core.KindModelUsage] != 1) {
					t.Fatal(seen, last.End)
				}
				if cancelled && (last.End.TextBytes != 0 || seen[core.KindSessionTurnDone] > 0) {
					t.Fatal(seen)
				}
			})
		}
	}
}
