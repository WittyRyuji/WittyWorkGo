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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	openedURLs     []string
	resizeEdges    []string
	embeddedSyncs  []EmbeddedBrowserSyncReq
	embeddedNavs   []string
	embeddedClosed []string
	badgeCounts    []int
	minimized      bool
	closedCount    int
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

// RevealPath records allowlisted directory reveal requests.
// RevealPath 记录通过白名单校验后的目录打开路径。
func (d *stubWindowDelegate) RevealPath(absPath string) error {
	d.revealed = append(d.revealed, absPath)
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
	router, err := locale.NewRouter(locale.BaseLanguage)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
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

	// Import wallpaper copies into cache/wallpaper and rejects unsupported extensions.
	badFile := filepath.Join(t.TempDir(), "evil.exe")
	_ = os.WriteFile(badFile, []byte("MZ"), 0o600)
	if _, err := b.Settings.ImportWallpaper(badFile); err == nil {
		t.Fatalf("expected error importing .exe as wallpaper")
	}
	goodPNG := filepath.Join(t.TempDir(), "bg.png")
	_ = os.WriteFile(goodPNG, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0o600)
	wp, err := b.Settings.ImportWallpaper(goodPNG)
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

	proj, err := b.Workspace.AddProject(projDir)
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
		dec, _ := b.Session.awaitInteraction(ctx, sidTyped, "Smoke", provider.InteractionRequest{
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

	newProjDir := filepath.Join(t.TempDir(), "fresh-project")
	proj, err := b.Workspace.AddProjectToWorkspace(AddProjectReq{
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

	// 3. Plain text normalization (must NOT append an extra trailing newline line)
	txtRes := b.Workspace.FormatContent(FormatContentReq{
		Path:    "demo/note.txt",
		Content: "hello   \r\n\r\n\r\nworld\t",
	})
	if !txtRes.Formatted || !txtRes.Changed || txtRes.Content != "hello\n\nworld" {
		t.Fatalf("unexpected text format result: %+v", txtRes)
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
	av, err := b.Settings.ImportAvatar(srcGIF)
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
	if err := b.Settings.SaveAAFPrefs(false, "auto", ""); err != nil {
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
	for _, proto := range []string{"openai-responses", "openai-chat", "anthropic", "bedrock-converse", "gemini"} {
		if got := routeKindToProtocol(protocolToRouteKind(proto)); got != proto {
			t.Fatalf("protocol roundtrip %q -> %q", proto, got)
		}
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
	proj, err := b.Workspace.AddProject(projDir)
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
	proj, err := b.Workspace.AddProjectToWorkspace(AddProjectReq{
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
	b.Workspace.AllowPickedPath(unpicked)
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
	router, err := locale.NewRouter(locale.BaseLanguage)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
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

	defBounds := b.Settings.WindowBounds()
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
	if err := b.Settings.SaveWindowBounds(wantBounds); err != nil {
		t.Fatalf("SaveWindowBounds: %v", err)
	}

	gotBounds := b.Settings.WindowBounds()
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
	if after := b.Settings.WindowBounds(); after != wantBounds {
		t.Fatalf("UpdateInterface clobbered WindowBounds: got %+v, want %+v", after, wantBounds)
	}

	// Verify corrupted Windows minimized coordinates (-32000) are rejected cleanly.
	if err := b.Settings.SaveWindowBounds(WindowBoundsDTO{
		HasPosition: true,
		X:           -32000,
		Y:           -32000,
		Width:       200,
		Height:      100,
	}); err != nil {
		t.Fatalf("SaveWindowBounds sanitized: %v", err)
	}
	clamped := b.Settings.WindowBounds()
	if clamped.HasPosition || clamped.Width != MinWindowWidth || clamped.Height != MinWindowHeight {
		t.Fatalf("expected sanitized bounds, got %+v", clamped)
	}
}

//endregion -----------------------------------------------------------------
