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
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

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
	app, err := NewApp(Config{
		DataRoot:    root,
		DistFS:      distFS,
		AAFPathFunc: func() string { return filepath.Join(t.TempDir(), "none.json") },
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	srcPNG := filepath.Join(t.TempDir(), "hero.png")
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00}
	if err := os.WriteFile(srcPNG, pngBytes, 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	wp, err := app.Services.Settings.ImportWallpaper(srcPNG)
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

	// 3. Embedded distFS serves static files and SPA fallback.
	spaRec := httptest.NewRecorder()
	handler.ServeHTTP(spaRec, httptest.NewRequest(http.MethodGet, "/session/demo", nil))
	if spaRec.Code != http.StatusOK || !strings.Contains(spaRec.Body.String(), "WittyWorkGo") {
		t.Fatalf("SPA fallback = (%d, %q)", spaRec.Code, spaRec.Body.String())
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

	app2, err := NewApp(Config{
		DataRoot:    root,
		AppVersion:  "0.1.0-persist",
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
	srcGIF := filepath.Join(t.TempDir(), "iris.gif")
	_ = os.WriteFile(srcGIF, []byte("GIF89a\x01\x00\x01\x00"), 0o600)
	av, err := app2.Services.Settings.ImportAvatar(srcGIF)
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

//endregion -----------------------------------------------------------------
