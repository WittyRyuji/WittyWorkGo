/*
    WITTYCODE APPLICATION

	Consolidated unit tests for desktop/aaf discovery, SSRF protection, probing, and event forwarding

    File    : desktop/aaf/aaf_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:05
	Note	: 100% isolated in t.TempDir() and local httptest loopback servers; never touches real user AAF installs.
*/

package aaf

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// region Loopback Validation & Discovery Tests -----------------------------

// TestValidateLoopbackAddr verifies strict SSRF blocking for non-loopback hosts.
// TestValidateLoopbackAddr 验证非本机环回地址均会被严格拦截，仅放行 127.0.0.1 / ::1 / localhost。
func TestValidateLoopbackAddr(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantOK  bool
		wantOut string
	}{
		{name: "ipv4_loopback", addr: "127.0.0.1:63473", wantOK: true, wantOut: "127.0.0.1:63473"},
		{name: "localhost", addr: "http://localhost:8080/", wantOK: true, wantOut: "127.0.0.1:8080"},
		{name: "ipv6_loopback", addr: "[::1]:9100", wantOK: true, wantOut: "[::1]:9100"},
		{name: "lan_ip_rejected", addr: "192.168.1.10:63473", wantOK: false},
		{name: "remote_host_rejected", addr: "example.com:443", wantOK: false},
		{name: "missing_port_rejected", addr: "127.0.0.1", wantOK: false},
		{name: "zero_port_rejected", addr: "127.0.0.1:0", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateLoopbackAddr(tc.addr)
			if tc.wantOK {
				if err != nil || got != tc.wantOut {
					t.Fatalf("ValidateLoopbackAddr(%q) = (%q, %v), want (%q, nil)", tc.addr, got, err, tc.wantOut)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateLoopbackAddr(%q) unexpectedly succeeded with %q", tc.addr, got)
			}
		})
	}
}

//endregion -----------------------------------------------------------------
// region Bridge Probe, Event Emission & Heartbeat Tests --------------------

// TestBridgeProbeEmitAndRedaction verifies online probe, token redaction, state emission, and disable flow.
// TestBridgeProbeEmitAndRedaction 验证在线探活、Token 脱敏、会话事件上报以及关闭伴侣后状态切回未配置。
func TestBridgeProbeEmitAndRedaction(t *testing.T) {
	const secretToken = "aaf-test-secret-token-999"

	var (
		mu          sync.Mutex
		gotAuth     string
		gotEvents   []SessionStateEvent
		statusCalls int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+secretToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/status":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/events":
			var evt SessionStateEvent
			if err := json.NewDecoder(r.Body).Decode(&evt); err == nil {
				mu.Lock()
				gotEvents = append(gotEvents, evt)
				mu.Unlock()
			}
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	rtPath := filepath.Join(t.TempDir(), "runtime.json")
	rtPayload := RuntimeFile{
		ProtocolVersion: "1.0",
		Addr:            strings.TrimPrefix(srv.URL, "http://"),
		Token:           secretToken,
		PID:             12345,
		ActivePack:      &ActivePack{ID: "iris", Name: "Iris", Version: "1.0.0"},
	}
	raw, _ := json.Marshal(rtPayload)
	if err := os.WriteFile(rtPath, raw, 0o600); err != nil {
		t.Fatalf("write runtime.json: %v", err)
	}

	b := NewBridge(Config{
		Enabled:         true,
		Mode:            ModeAuto,
		DefaultPathFunc: func() string { return rtPath },
		OnStatus: func(_ Status) {
			mu.Lock()
			statusCalls++
			mu.Unlock()
		},
	})
	defer func() { _ = Close(b) }()

	st := b.Probe(context.Background())
	if st.ServiceState != StateOnline {
		t.Fatalf("Probe ServiceState = %q, want %q (err=%q)", st.ServiceState, StateOnline, st.ErrorText)
	}
	if st.ActivePack == nil || st.ActivePack.ID != "iris" || st.PID != 12345 {
		t.Fatalf("unexpected Probe status = %+v", st)
	}
	encoded, _ := json.Marshal(st)
	if strings.Contains(string(encoded), secretToken) {
		t.Fatalf("Status JSON leaked secret Bearer token: %s", string(encoded))
	}

	EmitSessionState(b, context.Background(), "aaaa-bbbb-cccc", "working", "Phase 3", "Streaming")
	mu.Lock()
	evCount := len(gotEvents)
	authHdr := gotAuth
	mu.Unlock()
	if authHdr != "Bearer "+secretToken || evCount != 1 {
		t.Fatalf("expected 1 authorized event, got auth=%q count=%d", authHdr, evCount)
	}

	// Disabling companion enters unconfigured standby and suppresses further emissions.
	offSt := b.SetEnabled(context.Background(), false)
	if offSt.ServiceState != StateUnconfigured || offSt.Enabled {
		t.Fatalf("SetEnabled(false) = %+v, want unconfigured", offSt)
	}
	EmitSessionState(b, context.Background(), "aaaa-bbbb-cccc", "done", "Phase 3", "Done")
	mu.Lock()
	evCountAfterOff := len(gotEvents)
	mu.Unlock()
	if evCountAfterOff != 1 {
		t.Fatalf("expected no event after SetEnabled(false), got count=%d", evCountAfterOff)
	}
}

// TestBridgeErrorAndMissingStates verifies unconfigured vs error semantics for missing, custom, and non-loopback descriptors.
// TestBridgeErrorAndMissingStates 验证自动模式缺文件、自定义路径无效及非环回地址的状态机区分。
func TestBridgeErrorAndMissingStates(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "absent.json")
	b := NewBridge(Config{
		Enabled:         true,
		Mode:            ModeAuto,
		DefaultPathFunc: func() string { return missingPath },
	})
	defer func() { _ = Close(b) }()

	if st := b.Probe(context.Background()); st.ServiceState != StateUnconfigured {
		t.Fatalf("auto missing runtime.json = %q, want unconfigured", st.ServiceState)
	}

	if st := b.SetConfig(context.Background(), ModeCustom, missingPath); st.ServiceState != StateError {
		t.Fatalf("custom missing path = %q, want error", st.ServiceState)
	}

	ssrfPath := filepath.Join(t.TempDir(), "ssrf.json")
	_ = os.WriteFile(ssrfPath, []byte(`{"protocolVersion":"1.0","addr":"10.0.0.8:63473","token":"x"}`), 0o600)
	if st := b.SetConfig(context.Background(), ModeCustom, ssrfPath); st.ServiceState != StateError {
		t.Fatalf("non-loopback runtime.json = %q, want error", st.ServiceState)
	}

	// Heartbeat starts and stops cleanly without leaking goroutines.
	ctx, cancel := context.WithCancel(context.Background())
	StartHeartbeat(b, ctx, 15*time.Millisecond)
	time.Sleep(35 * time.Millisecond)
	cancel()
	if err := Close(b); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestBridgeConfigureAndConfigSavedHook verifies atomic Configure (no save echo) and SetConfigSavedHook persistence callback.
// TestBridgeConfigureAndConfigSavedHook 验证 Configure 单次原子更新不反向回调，以及直接调用 SetConfig/SetEnabled 时正确触发持久化钩子。
func TestBridgeConfigureAndConfigSavedHook(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "absent.json")
	b := NewBridge(Config{
		Enabled:         false,
		Mode:            ModeAuto,
		DefaultPathFunc: func() string { return missingPath },
	})
	defer func() { _ = Close(b) }()

	if st := b.Status(); st.Enabled || st.ServiceState != StateUnconfigured {
		t.Fatalf("initial Status = %+v", st)
	}

	var saveCalls int
	var savedEnabled bool
	var savedMode, savedPath string
	SetConfigSavedHook(b, func(enabled bool, mode, customPath string) {
		saveCalls++
		savedEnabled = enabled
		savedMode = mode
		savedPath = customPath
	})

	// Configure must NOT echo back to onConfigSaved.
	cfgSt := Configure(b, context.Background(), true, ModeCustom, missingPath)
	if !cfgSt.Enabled || cfgSt.Mode != ModeCustom || cfgSt.ServiceState != StateError || saveCalls != 0 {
		t.Fatalf("Configure = (%+v, saveCalls=%d)", cfgSt, saveCalls)
	}

	// Direct SetConfig and SetEnabled MUST invoke onConfigSaved cleanly.
	b.SetConfig(context.Background(), ModeAuto, "")
	if saveCalls != 1 || savedMode != ModeAuto || savedPath != "" || !savedEnabled {
		t.Fatalf("after SetConfig: calls=%d enabled=%v mode=%q path=%q", saveCalls, savedEnabled, savedMode, savedPath)
	}
	b.SetEnabled(context.Background(), false)
	if saveCalls != 2 || savedEnabled {
		t.Fatalf("after SetEnabled(false): calls=%d enabled=%v", saveCalls, savedEnabled)
	}
	if defPath := DefaultRuntimePath(); defPath == "" {
		t.Fatalf("expected non-empty DefaultRuntimePath on active OS")
	}
}

// TestDiscoverLocalPacksAndConfinedAvatar verifies read-only scanning of AAF cache/packs avatar.toml
// and strict traversal-resistant avatar path resolution.
// TestDiscoverLocalPacksAndConfinedAvatar 验证本机 AAF 形象包只读扫描及防路径穿越头像解析。
func TestDiscoverLocalPacksAndConfinedAvatar(t *testing.T) {
	base := t.TempDir()
	packDir := filepath.Join(base, "cache", "gpt-chan", "1.0.0")
	if err := os.MkdirAll(packDir, 0o700); err != nil {
		t.Fatalf("mkdir pack: %v", err)
	}
	manifest := "schema_version = \"1.0\"\n\n[meta]\n  id = \"gpt-chan\"\n  name = \"GPT娘\"\n  version = \"1.0.0\"\n"
	if err := os.WriteFile(filepath.Join(packDir, "avatar.toml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write avatar.toml: %v", err)
	}
	previewPath := filepath.Join(packDir, "preview.png")
	if err := os.WriteFile(previewPath, []byte("\x89PNG\r\n\x1a\nfake"), 0o600); err != nil {
		t.Fatalf("write preview.png: %v", err)
	}

	packs := DiscoverLocalPacks(base)
	if len(packs) != 1 || packs[0].ID != "gpt-chan" || packs[0].AvatarURL != "/aaf-pack/gpt-chan/avatar" {
		t.Fatalf("DiscoverLocalPacks = %+v, want 1 gpt-chan pack", packs)
	}
	resolved, ok := ResolveLocalPackAvatar(base, "gpt-chan")
	if !ok || resolved == "" {
		t.Fatalf("ResolveLocalPackAvatar(gpt-chan) = (%q, %v), want ok", resolved, ok)
	}
	if _, bad := ResolveLocalPackAvatar(base, "../etc"); bad {
		t.Fatalf("traversal packID must be rejected")
	}
}

//endregion -----------------------------------------------------------------
