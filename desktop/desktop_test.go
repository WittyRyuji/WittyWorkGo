/*
    WITTYCODE APPLICATION

	Consolidated unit tests for desktop shell assembly, AAF persistence, and AssetHandler security

    File    : desktop/desktop_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:45
	Note	: Runs 100% headless under CGO_ENABLED=0 WITTYCODE_OFFLINE=1 without requiring desktop/ui/dist or Wails GUI.
*/

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/desktop/service"
)

// pickerTestWindowStub simulates native OS file picker authorization in desktop package tests.
// pickerTestWindowStub 在 desktop 集成测试中模拟原生系统文件选择框的显式授权。
type pickerTestWindowStub struct {
	pickedFile string
}

// Minimize is a no-op in tests.
// Minimize 在单测中为空操作。
func (s *pickerTestWindowStub) Minimize() {}

// ToggleMaximize returns false in tests.
// ToggleMaximize 在单测中返回 false。
func (s *pickerTestWindowStub) ToggleMaximize() bool { return false }

// Close is a no-op in tests.
// Close 在单测中为空操作。
func (s *pickerTestWindowStub) Close() {}

// StartResize is a no-op in tests.
// StartResize 在单测中为空操作。
func (s *pickerTestWindowStub) StartResize(string) {}

// SetTaskbarBadge is a no-op in tests.
// SetTaskbarBadge 在单测中为空操作。
func (s *pickerTestWindowStub) SetTaskbarBadge(int) {}

// PickDirectory returns cancelled in this stub.
// PickDirectory 在此桩中返回取消。
func (s *pickerTestWindowStub) PickDirectory(string) (string, bool, error) { return "", true, nil }

// PickFile returns the configured test file path.
// PickFile 返回测试预设的选中文件路径。
func (s *pickerTestWindowStub) PickFile(string, []string) (string, bool, error) {
	return s.pickedFile, false, nil
}

// ConfirmAction returns false (Fail-Closed) in this stub unless explicitly overridden.
// ConfirmAction 在此单测桩中默认返回 false（Fail-Closed 拦截）。
func (s *pickerTestWindowStub) ConfirmAction(context.Context, string, string) (bool, error) {
	return false, nil
}

// RevealPath is a no-op in tests.
// RevealPath 在单测中为空操作。
func (s *pickerTestWindowStub) RevealPath(string) error { return nil }

// OpenLocalPath is a no-op in tests.
// OpenLocalPath 在单测中为空操作。
func (s *pickerTestWindowStub) OpenLocalPath(string) error { return nil }

// OpenURL is a no-op in tests.
// OpenURL 在单测中为空操作。
func (s *pickerTestWindowStub) OpenURL(string) error { return nil }

// SyncEmbeddedBrowser is a no-op in tests.
// SyncEmbeddedBrowser 在单测中为空操作。
func (s *pickerTestWindowStub) SyncEmbeddedBrowser(service.EmbeddedBrowserSyncReq) error { return nil }

// EmbeddedBrowserNav is a no-op in tests.
// EmbeddedBrowserNav 在单测中为空操作。
func (s *pickerTestWindowStub) EmbeddedBrowserNav(string, string) error { return nil }

// CloseEmbeddedBrowserTab is a no-op in tests.
// CloseEmbeddedBrowserTab 在单测中为空操作。
func (s *pickerTestWindowStub) CloseEmbeddedBrowserTab(string) error { return nil }

// region Shell Assembly & Lifecycle Tests ----------------------------------

// TestNewAppAssemblyAndPhase1Compat verifies full App assembly, AAF wiring, and Phase 1 credential path compatibility.
// TestNewAppAssemblyAndPhase1Compat 验证完整 App 装配、AAF 联动及 Phase 1 根目录老凭据兼容性。
func TestNewAppAssemblyAndPhase1Compat(t *testing.T) {
	root := t.TempDir()
	// Pre-create a Phase 1 models.json at root to verify non-destructive credential lookup.
	legacyModels := filepath.Join(root, "models.json")
	if err := os.WriteFile(legacyModels, []byte(`{"customModels":[]}`), 0o600); err != nil {
		t.Fatalf("write models.json: %v", err)
	}

	missingAAF := filepath.Join(t.TempDir(), "absent-aaf.json")
	app, err := NewApp(Config{
		DataRoot:    root,
		AppVersion:  "0.1.0-test",
		AAFPathFunc: func() string { return missingAAF },
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	boot, err := app.Services.Settings.Bootstrap()
	if err != nil {
		t.Fatalf("Settings.Bootstrap: %v", err)
	}
	if boot.Version != "0.1.0-test" || boot.Interface.Language != "en-US" {
		t.Fatalf("unexpected Bootstrap = %+v", boot)
	}

	st := app.AAF.Probe(context.Background())
	if st.ServiceState != "unconfigured" {
		t.Fatalf("expected unconfigured AAF when absent, got %+v", st)
	}

	// Idempotent Close must succeed cleanly.
	if err := app.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := app.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

//endregion -----------------------------------------------------------------
// region AssetHandler Confinement & SPA Fallback Tests ---------------------

// TestAssetHandlerWallpaperAndTraversal verifies safe /wallpaper/* streaming, nosniff header, and traversal blocking.
// TestAssetHandlerWallpaperAndTraversal 验证壁纸零拷贝返回、nosniff 响应头以及路径穿越防护。
func TestAssetHandlerWallpaperAndTraversal(t *testing.T) {
	root := t.TempDir()
	distFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><html><body>WittyWorkGo</body></html>")},
		"app.js":     {Data: []byte("console.log('ok');")},
	}
	srcPNG := filepath.Join(t.TempDir(), "hero.png")
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00}
	if err := os.WriteFile(srcPNG, pngBytes, 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	winStub := &pickerTestWindowStub{pickedFile: srcPNG}
	app, err := NewApp(Config{
		DataRoot:    root,
		DistFS:      distFS,
		Window:      winStub,
		AAFPathFunc: func() string { return filepath.Join(t.TempDir(), "none.json") },
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	if _, err := app.Services.Settings.ImportWallpaper(context.Background(), srcPNG); err == nil {
		t.Fatalf("expected unpicked ImportWallpaper rejected by picker allowlist")
	}
	if _, err := app.Services.Window.PickFile(service.FilePickReq{Title: "Wallpaper"}); err != nil {
		t.Fatalf("PickFile: %v", err)
	}
	wp, err := app.Services.Settings.ImportWallpaper(context.Background(), srcPNG)
	if err != nil {
		t.Fatalf("ImportWallpaper: %v", err)
	}

	handler := app.AssetHandler()

	// 1. Valid wallpaper serves with nosniff.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, wp.URL, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("valid wallpaper status=%d nosniff=%q", rec.Code, rec.Header().Get("X-Content-Type-Options"))
	}

	// 2. Traversal and non-image paths must be blocked.
	for _, badURL := range []string{
		"/wallpaper/../settings.json",
		"/wallpaper/../../master.key",
		"/wallpaper/sub/evil.png",
		"/wallpaper/notes.txt",
	} {
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, badURL, nil))
		if badRec.Code != http.StatusBadRequest && badRec.Code != http.StatusForbidden {
			t.Fatalf("badURL %q returned %d, want 400 or 403", badURL, badRec.Code)
		}
	}

	// 3. Embedded distFS serves static files and SPA fallback with strict CSP.
	spaRec := httptest.NewRecorder()
	handler.ServeHTTP(spaRec, httptest.NewRequest(http.MethodGet, "/session/demo", nil))
	if spaRec.Code != http.StatusOK || !strings.Contains(spaRec.Body.String(), "WittyWorkGo") {
		t.Fatalf("SPA fallback = (%d, %q)", spaRec.Code, spaRec.Body.String())
	}
	if csp := spaRec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "object-src 'none'") {
		t.Fatalf("expected strict CSP on SPA HTML response, got %q", csp)
	}
}

// TestAAFPersistenceAvatarAssetsAndLaunchStub verifies AAF config persistence across restarts,
// /avatar/* serving, and the headless Launch stub contract.
// TestAAFPersistenceAvatarAssetsAndLaunchStub 验证 AAF 配置跨重启持久化、/avatar/* 资源隔离及无头构建启动契约。
func TestAAFPersistenceAvatarAssetsAndLaunchStub(t *testing.T) {
	root := t.TempDir()
	missingAAF := filepath.Join(t.TempDir(), "absent-aaf.json")
	customAAF := filepath.Join(t.TempDir(), "custom-aaf.json")

	// 1. Direct AAF SetConfig & SetEnabled persist to settings.json and reload cleanly on restart.
	app1, err := NewApp(Config{
		DataRoot:    root,
		AppVersion:  "0.1.0-persist",
		AAFPathFunc: func() string { return missingAAF },
	})
	if err != nil {
		t.Fatalf("NewApp #1: %v", err)
	}
	app1.AAF.SetConfig(context.Background(), "custom", customAAF)
	app1.AAF.SetEnabled(context.Background(), false)
	_ = app1.Close()

	srcGIF := filepath.Join(t.TempDir(), "iris.gif")
	_ = os.WriteFile(srcGIF, []byte("GIF89a\x01\x00\x01\x00"), 0o600)
	winStub2 := &pickerTestWindowStub{pickedFile: srcGIF}
	app2, err := NewApp(Config{
		DataRoot:    root,
		AppVersion:  "0.1.0-persist",
		Window:      winStub2,
		AAFPathFunc: func() string { return missingAAF },
	})
	if err != nil {
		t.Fatalf("NewApp #2: %v", err)
	}
	defer func() { _ = app2.Close() }()
	reloadedAAF := app2.AAF.Status()
	if reloadedAAF.Enabled || reloadedAAF.Mode != "custom" || reloadedAAF.CustomPath != customAAF {
		t.Fatalf("AAF config failed to persist across restart: got %+v", reloadedAAF)
	}

	// 2. /avatar/* serves imported avatar with nosniff and rejects non-GET methods.
	if _, err := app2.Services.Window.PickFile(service.FilePickReq{Title: "Avatar"}); err != nil {
		t.Fatalf("PickFile avatar: %v", err)
	}
	av, err := app2.Services.Settings.ImportAvatar(context.Background(), srcGIF)
	if err != nil {
		t.Fatalf("ImportAvatar: %v", err)
	}
	h := app2.AssetHandler()
	avRec := httptest.NewRecorder()
	h.ServeHTTP(avRec, httptest.NewRequest(http.MethodGet, av.URL, nil))
	if avRec.Code != http.StatusOK || avRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("avatar serve = (%d, nosniff=%q)", avRec.Code, avRec.Header().Get("X-Content-Type-Options"))
	}
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, av.URL, nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to AssetHandler = %d, want 405", postRec.Code)
	}

	// 3. Verify headless stub build contract when compiled without -tags desktop.
	if !NativeSupported() {
		if err := Launch(context.Background(), LaunchConfig{}); err == nil {
			t.Fatalf("expected headless Launch to return ErrNativeDesktopDisabled")
		}
	}
}

// TestDataRootSingleInstanceLockAndUnifiedCredRoot verifies A8/H4+D7: a second concurrent NewApp on the same DataRoot
// fails with ErrDataRootLocked until Close releases .lock, and master.key never splits from legacy models.json.
// TestDataRootSingleInstanceLockAndUnifiedCredRoot 验证 H4/D7 回归：同 DataRoot 双实例并发启动被独占锁拦截，关闭后恢复，且凭据根目录绝不分裂。
func TestDataRootSingleInstanceLockAndUnifiedCredRoot(t *testing.T) {
	root := t.TempDir()
	// Pre-create legacy models.json at root without master.key -> unified decision must place master.key in root too.
	if err := os.WriteFile(filepath.Join(root, "models.json"), []byte(`{"customModels":[]}`), 0o600); err != nil {
		t.Fatalf("seed legacy models.json: %v", err)
	}
	missingAAF := filepath.Join(t.TempDir(), "absent-aaf.json")
	app1, err := NewApp(Config{
		DataRoot:    root,
		AppVersion:  "0.1.0-lock",
		AAFPathFunc: func() string { return missingAAF },
	})
	if err != nil {
		t.Fatalf("NewApp #1: %v", err)
	}

	// Verify master.key was created alongside legacy models.json at root (not split into auth/master.key).
	if _, err := os.Stat(filepath.Join(root, "master.key")); err != nil {
		t.Fatalf("expected unified credential root to place master.key beside legacy models.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "auth", "master.key")); !os.IsNotExist(err) {
		t.Fatalf("credential root split: unexpected auth/master.key created alongside legacy root models.json")
	}

	// Concurrent second instance against the same DataRoot MUST fail immediately with ErrDataRootLocked.
	if app2, err2 := NewApp(Config{
		DataRoot:    root,
		AppVersion:  "0.1.0-lock",
		AAFPathFunc: func() string { return missingAAF },
	}); !errors.Is(err2, ErrDataRootLocked) {
		if app2 != nil {
			_ = app2.Close()
		}
		t.Fatalf("expected ErrDataRootLocked on concurrent NewApp, got err=%v", err2)
	}

	// Closing app1 releases <DataRoot>/.lock so a fresh instance succeeds cleanly.
	if err := app1.Close(); err != nil {
		t.Fatalf("app1.Close: %v", err)
	}
	app3, err := NewApp(Config{
		DataRoot:    root,
		AppVersion:  "0.1.0-lock",
		AAFPathFunc: func() string { return missingAAF },
	})
	if err != nil {
		t.Fatalf("NewApp after lock release: %v", err)
	}
	_ = app3.Close()
}

// TestGUISingleInstanceMutex verifies P1-3: a second Windows GUI mutex acquisition on the same DataRoot
// reports alreadyRunning=true before <DataRoot>/.lock is touched, while distinct --data-dir roots remain isolated.
// TestGUISingleInstanceMutex 验证 P1-3：同 DataRoot 二次获取 GUI 互斥体立即返回已运行，且不同 --data-dir 彼此独立。
func TestGUISingleInstanceMutex(t *testing.T) {
	if !NativeSupported() && os.PathSeparator != '\\' {
		t.Skip("Windows named mutex test only applies on Windows hosts")
	}
	rootA := t.TempDir()
	rootB := t.TempDir()
	m1, dup1, err := acquireGUISingleInstance(rootA)
	if err != nil || dup1 || m1 == nil {
		t.Fatalf("acquire #1 = (%v, %v, %v), want fresh handle", m1, dup1, err)
	}
	defer m1.Release()

	m2, dup2, err := acquireGUISingleInstance(rootA)
	if err != nil || !dup2 || m2 != nil {
		if m2 != nil {
			m2.Release()
		}
		t.Fatalf("acquire duplicate = (%v, %v, %v), want alreadyRunning=true", m2, dup2, err)
	}

	mOther, dupOther, err := acquireGUISingleInstance(rootB)
	if err != nil || dupOther || mOther == nil {
		t.Fatalf("acquire distinct DataRoot = (%v, %v, %v), want independent handle", mOther, dupOther, err)
	}
	mOther.Release()
	m1.Release()
	m3, dup3, err := acquireGUISingleInstance(rootA)
	if err != nil || dup3 || m3 == nil {
		t.Fatalf("acquire after Release = (%v, %v, %v), want fresh handle", m3, dup3, err)
	}
	m3.Release()
}

// TestRollingFileLoggerAndCanonicalAuthGPTDir verifies sanitized <DataRoot>/log/{info,error}.YYYYMMDD.0000.log writes
// and canonical <DataRoot>/auth/gpt/ path resolution under modern auth/ roots.
// TestRollingFileLoggerAndCanonicalAuthGPTDir 验证 <DataRoot>/log/ 分级滚动日志脱敏落盘以及新版 auth/ 下 ChatGPT 凭据严格落入 auth/gpt/。
func TestRollingFileLoggerAndCanonicalAuthGPTDir(t *testing.T) {
	root := t.TempDir()
	local, err := core.NewDataLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := local.EnsureBaseDirs(); err != nil {
		t.Fatal(err)
	}

	logger := newRollingFileLogger(local)
	defer func() { _ = logger.Close() }()
	// Verify bestEffortLogWriter still writes to rollingFileLogger even when mirror (e.g. -H=windowsgui os.Stderr) fails.
	w := newBestEffortLogWriter(logger, failingWriter{})
	_, _ = w.Write([]byte("startup ok Authorization: Bearer secret_token_123456\n"))
	_, _ = w.Write([]byte("lint complete: 0 errors, err: nil token=devsecret123456 github_pat_11AABBCCDDEEFFGGHHIIJJKK\n"))
	_, _ = w.Write([]byte("provider error: sk-1234567890abcdef failed\n"))
	logger.RecordPanic("boom panic", []byte("goroutine 1 [running]:\nmain.go:1"))
	logger.RecordPanic(4049, []byte("goroutine 2 [running]:\nmain.go:2"))

	infoFiles, _ := filepath.Glob(filepath.Join(local.LogDir(), "info.*.log"))
	errFiles, _ := filepath.Glob(filepath.Join(local.LogDir(), "error.*.log"))
	if len(infoFiles) == 0 || len(errFiles) == 0 {
		t.Fatalf("expected both info and error rolling logs under %s, got info=%v err=%v", local.LogDir(), infoFiles, errFiles)
	}
	infoBody, _ := os.ReadFile(infoFiles[0])
	errBody, _ := os.ReadFile(errFiles[0])
	if strings.Contains(string(infoBody), "secret_token_123456") ||
		strings.Contains(string(infoBody), "devsecret123456") ||
		strings.Contains(string(infoBody), "github_pat_11AABBCCDDEEFFGGHHIIJJKK") ||
		strings.Contains(string(errBody), "sk-1234567890abcdef") {
		t.Fatalf("secret leaked into rolling logs: info=%q err=%q", string(infoBody), string(errBody))
	}
	if strings.Contains(string(errBody), "lint complete") {
		t.Fatalf("benign '0 errors / err: nil' line must not duplicate into error log: %q", string(errBody))
	}
	if !strings.Contains(string(errBody), "FATAL PANIC: boom panic") || !strings.Contains(string(errBody), "FATAL PANIC: 4049") {
		t.Fatalf("expected RecordPanic string and non-string output in error log: %q", string(errBody))
	}
	if !strings.Contains(string(infoBody), "[REDACTED]") || !strings.Contains(string(errBody), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] markers in logs: info=%q err=%q", string(infoBody), string(errBody))
	}

	if got := resolveGPTStoreDir(local, local.AuthDir()); got != local.AuthGPTDir() {
		t.Fatalf("resolveGPTStoreDir(auth) = %q, want canonical %q", got, local.AuthGPTDir())
	}
}

// TestDesktopLocaleRouterSingleSource verifies NewLocaleRouter mounts desktop/ui/locale/*.md and drops legacy temp-only keys.
// TestDesktopLocaleRouterSingleSource 验证 NewLocaleRouter 直接挂载前端 desktop/ui/locale/*.md 唯一真源且不残留旧版 temp 桩词条。
func TestDesktopLocaleRouterSingleSource(t *testing.T) {
	router, err := NewLocaleRouter("zh-CN")
	if err != nil {
		t.Fatalf("NewLocaleRouter: %v", err)
	}
	if got := router.Text(locale.SurfaceDesktop, "desktop.confirm.allow"); got != "允许" {
		t.Fatalf("desktop.confirm.allow = %q, want 允许", got)
	}
	if got := router.Text(locale.SurfaceDesktop, "chat.no_claude.badge"); got != "No Claude 倡议" {
		t.Fatalf("chat.no_claude.badge = %q, want No Claude 倡议", got)
	}
	// Phase 1 temp-only keys must not pollute the mounted Wails desktop catalog.
	if got := router.Text(locale.SurfaceDesktop, "antigravity.card.title"); got != "antigravity.card.title" {
		t.Fatalf("retired Phase 1 temp key leaked into desktop catalog: %q", got)
	}
}

// failingWriter simulates an invalid Windows GUI stderr handle returning an error on every Write.
// failingWriter 模拟 Windows -H=windowsgui 无控制台模式下每次写入都报错的无效 stderr 句柄。
type failingWriter struct{}

// Write always fails to prove bestEffortLogWriter never short-circuits primary file logging.
// Write 始终返回错误，用于验证 bestEffortLogWriter 绝不因次级输出失败而短路主日志文件写入。
func (failingWriter) Write([]byte) (int, error) {
	return 0, os.ErrInvalid
}

//endregion -----------------------------------------------------------------

// TestStreamWireBoundaries measures the exact Wails name/data wrapper without importing Wails in headless CI.
// TestStreamWireBoundaries 在无头 CI 中按原生 name/data 外壳测量转义后的完整事件。
func TestStreamWireBoundaries(t *testing.T) {
	wrap := func(name string, p any) []byte {
		b, err := json.Marshal(struct {
			Name string `json:"name"`
			Data any    `json:"data"`
		}{name, p})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	measure := func(part dataPart) int { return len(wrap(dataPartEvent, part)) }
	for _, size := range []int{6143, 6144, 6145, 8191, 8192, 8193, 16384, 65536} {
		v := service.DeliveredEvent{DataWitty: core.DataWitty{SessionID: "s", Seq: 9, Kind: core.KindModelTextDelta}, Delivery: service.Delivery{Version: 1, SID: "s", TurnSeq: 1, TurnID: "turn", Epoch: 1, StreamID: "test", Number: 2}}
		text := "中文🦀\\\"<>&\n"
		v.Payload = text
		v.Payload = strings.Repeat("a", size-len(wrap(service.EventDataWitty, v))) + text
		outer := wrap(service.EventDataWitty, v)
		if len(outer) != size {
			t.Fatal(len(outer))
		}
		if size <= inlineBudget {
			continue
		}
		var out bytes.Buffer
		count := 0
		err := splitEvent(v, measure, func(p dataPart) {
			if measure(p) > inlineBudget || p.Index != count || p.Delivery.Number != 2 || len(p.Data) > 3840 || p.Count < 2 {
				t.Fatalf("size %d index %d", size, p.Index)
			}
			count++
			out.Write(p.Data)
		})
		expected, _ := json.Marshal(v)
		if err != nil || !bytes.Equal(out.Bytes(), expected) {
			t.Fatalf("boundary %d: %v", size, err)
		}
	}
	if splitEvent(core.DataWitty{SessionID: "x"}, func(dataPart) int { return 7000 }, func(dataPart) { t.Fatal("oversized header sent") }) == nil {
		t.Fatal("no rejection")
	}
}
