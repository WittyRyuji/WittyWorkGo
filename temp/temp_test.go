/*
    WITTYCODE APPLICATION

	Unit and integration tests for package temp (temporary Python Strangler-Fig bridge)

    File    : temp/temp_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 12:18
	Note	: Single consolidated package test file organized by regions; excluded from go build.
*/

package temp

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/grok"
)

// region Fixtures & Helpers ------------------------------------------------

// testPythonSidecarScript mimics desktop/ui/service.py 4-byte framing, emits events,
// issues a hostCall, and probes Go's loopback HTTP callback server.
const testPythonSidecarScript = `
import json
import os
import sys
import urllib.error
import urllib.request

src = sys.stdin.buffer
dst = sys.stdout.buffer
sys.stdout = sys.stderr

def read_exact(n):
    buf = bytearray()
    while len(buf) < n:
        chunk = src.read(n - len(buf))
        if not chunk:
            raise EOFError()
        buf.extend(chunk)
    return bytes(buf)

def read_frame():
    first = src.read(1)
    if not first:
        return None
    size = int.from_bytes(first + read_exact(3), "big")
    return json.loads(read_exact(size).decode("utf-8"))

def write_frame(obj):
    data = json.dumps(obj, separators=(",", ":")).encode("utf-8")
    dst.write(len(data).to_bytes(4, "big"))
    dst.write(data)
    dst.flush()

last_id = 0
while True:
    frame = read_frame()
    if frame is None:
        break
    if frame.get("kind") != "call":
        continue
    cid = frame["id"]
    if cid <= last_id:
        raise RuntimeError(f"non-monotonic id {cid} <= {last_id}")
    last_id = cid
    method = frame["method"]
    params = frame["params"]

    if method == "legacy.echo":
        write_frame({"kind": "event", "name": "legacy.seen", "payload": {"id": cid}})
        write_frame({"kind": "reply", "id": cid, "ok": True, "payload": {"echo": params, "last_id": last_id}})
    elif method == "legacy.askHost":
        write_frame({"kind": "hostCall", "id": 1, "method": "dialog.open", "params": {"from": "python"}})
        reply = read_frame()
        if not reply or reply.get("kind") != "hostReply" or reply.get("id") != 1:
            write_frame({"kind": "reply", "id": cid, "ok": False, "payload": f"bad hostReply: {reply}"})
        else:
            write_frame({"kind": "reply", "id": cid, "ok": True, "payload": {"host": reply["payload"]}})
    elif method == "legacy.probeCallback":
        url = os.environ["WITTYCODE_GO_BRIDGE_URL"]
        token = os.environ["WITTYCODE_GO_BRIDGE_TOKEN"]
        unauth_status = 0
        try:
            urllib.request.urlopen(url + "/health", timeout=5)
        except urllib.error.HTTPError as exc:
            unauth_status = exc.code
        req = urllib.request.Request(url + "/health", headers={"Authorization": "Bearer " + token})
        with urllib.request.urlopen(req, timeout=5) as resp:
            health = json.loads(resp.read().decode("utf-8"))
        req2 = urllib.request.Request(
            url + "/v1/test/ping",
            data=b'{"v":42}',
            headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"},
            method="POST",
        )
        with urllib.request.urlopen(req2, timeout=5) as resp2:
            custom = json.loads(resp2.read().decode("utf-8"))
        write_frame({
            "kind": "reply",
            "id": cid,
            "ok": True,
            "payload": {"unauthStatus": unauth_status, "health": health, "custom": custom},
        })
    else:
        write_frame({"kind": "reply", "id": cid, "ok": False, "payload": "unknown method"})
`

type wireCallFrame struct {
	Kind   string `json:"kind"`
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type wireHostReplyFrame struct {
	Kind    string `json:"kind"`
	ID      int64  `json:"id"`
	OK      bool   `json:"ok"`
	Payload any    `json:"payload"`
}

type wireInboundFrame struct {
	Kind    string          `json:"kind"`
	ID      int64           `json:"id"`
	OK      bool            `json:"ok"`
	Name    string          `json:"name"`
	Method  string          `json:"method"`
	Payload json.RawMessage `json:"payload"`
}

func findTestPython(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"python", "python3"} {
		if path, err := exec.LookPath(name); err == nil {
			if exec.Command(path, "-c", "import sys").Run() == nil {
				return path
			}
		}
	}
	t.Skip("working python interpreter not available in PATH")
	return ""
}

func writeJSONFrame(w io.Writer, mu *sync.Mutex, v any) error {
	data, err := marshalFrame(v)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	return WriteFrame(w, data)
}

//endregion -----------------------------------------------------------------
// region White-Box Unit Tests ----------------------------------------------

// TestReadWriteFrame verifies 4-byte length-prefixed framing and boundary rejection.
func TestReadWriteFrame(t *testing.T) {
	validPayload := []byte(`{"kind":"event","name":"ping","payload":{"n":1}}`)
	var validBuf bytes.Buffer
	if err := WriteFrame(&validBuf, validPayload); err != nil {
		t.Fatalf("WriteFrame failed: %v", err)
	}

	got, err := ReadFrame(&validBuf)
	if err != nil {
		t.Fatalf("ReadFrame failed: %v", err)
	}
	if !bytes.Equal(got, validPayload) {
		t.Fatalf("got %s, want %s", got, validPayload)
	}

	var zeroHeader [4]byte
	var hugeHeader [4]byte
	binary.BigEndian.PutUint32(hugeHeader[:], MaxFrameSize+1)

	cases := []struct {
		name    string
		input   []byte
		wantErr error
	}{
		{name: "clean_eof", input: nil, wantErr: io.EOF},
		{name: "truncated_header", input: []byte{0x00, 0x01}, wantErr: io.ErrUnexpectedEOF},
		{name: "zero_length", input: zeroHeader[:], wantErr: ErrInvalidFrame},
		{name: "oversized_length", input: hugeHeader[:], wantErr: ErrInvalidFrame},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadFrame(bytes.NewReader(tc.input))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ReadFrame() err=%v, want %v", err, tc.wantErr)
			}
		})
	}
}

// TestValidateCallFrame white-box tests private wire frame validation rules.
func TestValidateCallFrame(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		lastID  int64
		wantErr bool
	}{
		{name: "valid", raw: `{"kind":"call","id":1,"method":"app.init","params":{}}`, lastID: 0, wantErr: false},
		{name: "gap_ok", raw: `{"kind":"call","id":5,"method":"a1.b2","params":{"k":1}}`, lastID: 2, wantErr: false},
		{name: "non_monotonic", raw: `{"kind":"call","id":2,"method":"app.init","params":{}}`, lastID: 2, wantErr: true},
		{name: "float_id", raw: `{"kind":"call","id":1.5,"method":"app.init","params":{}}`, lastID: 0, wantErr: true},
		{name: "bad_method", raw: `{"kind":"call","id":1,"method":"Bad.Method","params":{}}`, lastID: 0, wantErr: true},
		{name: "params_array", raw: `{"kind":"call","id":1,"method":"app.init","params":[]}`, lastID: 0, wantErr: true},
		{name: "extra_key", raw: `{"kind":"call","id":1,"method":"app.init","params":{},"x":1}`, lastID: 0, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj, err := decodeObject([]byte(tc.raw))
			if err != nil {
				t.Fatalf("decodeObject failed: %v", err)
			}
			_, _, _, err = validateCallFrame(obj, tc.lastID)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateCallFrame() err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

// TestResolveLegacyRootAndPythonExe verifies discovery precedence using isolated temp dirs.
func TestResolveLegacyRootAndPythonExe(t *testing.T) {
	root := t.TempDir()
	markerDir := filepath.Join(root, "desktop", "ui")
	if err := os.MkdirAll(markerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(markerDir, "service_entry.py"), []byte("# stub\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gotRoot, err := ResolveLegacyRoot(root)
	if err != nil {
		t.Fatalf("ResolveLegacyRoot override: %v", err)
	}
	if gotRoot != root {
		t.Fatalf("got %q, want %q", gotRoot, root)
	}

	t.Setenv(EnvLegacyRoot, root)
	gotEnvRoot, err := ResolveLegacyRoot("")
	if err != nil {
		t.Fatalf("ResolveLegacyRoot env: %v", err)
	}
	if gotEnvRoot != root {
		t.Fatalf("got %q, want %q", gotEnvRoot, root)
	}

	if _, err := ResolveLegacyRoot(t.TempDir()); err == nil {
		t.Fatal("expected error when desktop/ui/service_entry.py is missing")
	}

	venvPy := venvPythonPath(root)
	if err := os.MkdirAll(filepath.Dir(venvPy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(venvPy, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvLegacyPython, "")
	gotPy, err := ResolvePythonExe("", root)
	if err != nil {
		t.Fatalf("ResolvePythonExe venv: %v", err)
	}
	if gotPy != venvPy {
		t.Fatalf("got %q, want %q", gotPy, venvPy)
	}
}

// TestMergeEnv verifies case-aware override deduplication in environment slices.
func TestMergeEnv(t *testing.T) {
	base := []string{"FOO=old", "BAR=keep"}
	merged := mergeEnv(base, map[string]string{"FOO": "new", "BAZ": "added"})

	got := make(map[string]string, len(merged))
	for _, entry := range merged {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			got[k] = v
		}
	}
	if got["FOO"] != "new" || got["BAR"] != "keep" || got["BAZ"] != "added" {
		t.Fatalf("unexpected merged env: %v", got)
	}
}

//endregion -----------------------------------------------------------------
// region Subprocess Integration Tests --------------------------------------

// TestBridgeRealPythonEndToEnd exercises full-duplex proxying, Go interception,
// multiplexed Go/Python hostCall IDs, authenticated loopback callbacks, and clean EOF shutdown.
func TestBridgeRealPythonEndToEnd(t *testing.T) {
	pyExe := findTestPython(t)

	var stderrBuf bytes.Buffer
	bridge := NewBridge(Config{
		PythonExe:          pyExe,
		CustomPythonScript: testPythonSidecarScript,
		Stderr:             &stderrBuf,
	})

	bridge.HandleCall("go.ping", func(ctx context.Context, params json.RawMessage) (any, error) {
		if err := bridge.Emit("go.event", map[string]bool{"ok": true}); err != nil {
			return nil, err
		}
		return struct {
			Source string          `json:"source"`
			Raw    json.RawMessage `json:"raw"`
		}{
			Source: "go",
			Raw:    params,
		}, nil
	})

	bridge.HandleCall("go.askHost", func(ctx context.Context, params json.RawMessage) (any, error) {
		res, err := bridge.AskHost(ctx, "dialog.save", map[string]string{"from": "go"})
		if err != nil {
			return nil, err
		}
		return struct {
			Host json.RawMessage `json:"host"`
		}{Host: res}, nil
	})

	bridge.HandleCallback("POST /v1/test/ping", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"from":"go-callback","body":` + string(body) + `}`))
	}))

	var obsMu sync.Mutex
	var observed []string
	bridge.ObserveEvent(func(name string, payload json.RawMessage) {
		obsMu.Lock()
		observed = append(observed, name)
		obsMu.Unlock()
	})

	elToGoR, elToGoW := io.Pipe()
	goToElR, goToElW := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- bridge.Serve(ctx, elToGoR, goToElW)
		_ = goToElW.Close()
	}()

	var writeMu sync.Mutex
	var eventsMu sync.Mutex
	events := make(map[string]int)
	replies := make(chan wireInboundFrame, 16)
	var hostIDs []int64
	readDone := make(chan error, 1)

	go func() {
		var lastHostID int64
		for {
			raw, err := ReadFrame(goToElR)
			if err != nil {
				if errors.Is(err, io.EOF) {
					readDone <- nil
					return
				}
				readDone <- err
				return
			}

			var msg wireInboundFrame
			if err := json.Unmarshal(raw, &msg); err != nil {
				readDone <- err
				return
			}

			switch msg.Kind {
			case "event":
				eventsMu.Lock()
				events[msg.Name]++
				eventsMu.Unlock()
			case "reply":
				replies <- msg
			case "hostCall":
				if msg.ID <= lastHostID {
					readDone <- errors.New("hostCall IDs were not strictly increasing")
					return
				}
				lastHostID = msg.ID
				hostIDs = append(hostIDs, msg.ID)
				reply := wireHostReplyFrame{
					Kind: "hostReply",
					ID:   msg.ID,
					OK:   true,
					Payload: map[string]any{
						"answeredMethod": msg.Method,
						"electronHostId": msg.ID,
					},
				}
				_ = writeJSONFrame(elToGoW, &writeMu, reply)
			}
		}
	}()

	awaitReply := func(wantID int64) wireInboundFrame {
		t.Helper()
		for {
			select {
			case r := <-replies:
				if r.ID == wantID {
					return r
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for reply id=%d (stderr=%s)", wantID, stderrBuf.String())
			}
		}
	}

	// 1. Forwarded call to Python (id=1).
	if err := writeJSONFrame(elToGoW, &writeMu, wireCallFrame{Kind: "call", ID: 1, Method: "legacy.echo", Params: map[string]string{"msg": "hi"}}); err != nil {
		t.Fatal(err)
	}
	r1 := awaitReply(1)
	if !r1.OK || !strings.Contains(string(r1.Payload), `"hi"`) {
		t.Fatalf("unexpected r1: ok=%v payload=%s", r1.OK, r1.Payload)
	}

	// 2. Intercepted call handled natively in Go (id=2).
	if err := writeJSONFrame(elToGoW, &writeMu, wireCallFrame{Kind: "call", ID: 2, Method: "go.ping", Params: map[string]int{"n": 7}}); err != nil {
		t.Fatal(err)
	}
	r2 := awaitReply(2)
	if !r2.OK || !strings.Contains(string(r2.Payload), `"source":"go"`) {
		t.Fatalf("unexpected r2: ok=%v payload=%s", r2.OK, r2.Payload)
	}

	// 3. Forwarded call to Python after ID gap (id=3 > 1).
	if err := writeJSONFrame(elToGoW, &writeMu, wireCallFrame{Kind: "call", ID: 3, Method: "legacy.echo", Params: map[string]bool{"afterGap": true}}); err != nil {
		t.Fatal(err)
	}
	r3 := awaitReply(3)
	if !r3.OK || !strings.Contains(string(r3.Payload), `"last_id":3`) {
		t.Fatalf("unexpected r3: ok=%v payload=%s", r3.OK, r3.Payload)
	}

	// 4. Multiplexed hostCall from Python and Go -> monotonic Electron host IDs.
	if err := writeJSONFrame(elToGoW, &writeMu, wireCallFrame{Kind: "call", ID: 4, Method: "legacy.askHost", Params: struct{}{}}); err != nil {
		t.Fatal(err)
	}
	r4 := awaitReply(4)
	if !r4.OK || !strings.Contains(string(r4.Payload), `"answeredMethod":"dialog.open"`) {
		t.Fatalf("unexpected r4: ok=%v payload=%s", r4.OK, r4.Payload)
	}

	if err := writeJSONFrame(elToGoW, &writeMu, wireCallFrame{Kind: "call", ID: 5, Method: "go.askHost", Params: struct{}{}}); err != nil {
		t.Fatal(err)
	}
	r5 := awaitReply(5)
	if !r5.OK || !strings.Contains(string(r5.Payload), `"answeredMethod":"dialog.save"`) {
		t.Fatalf("unexpected r5: ok=%v payload=%s", r5.OK, r5.Payload)
	}

	// 5. Loopback callback auth + custom Go callback route invoked from Python.
	if err := writeJSONFrame(elToGoW, &writeMu, wireCallFrame{Kind: "call", ID: 6, Method: "legacy.probeCallback", Params: struct{}{}}); err != nil {
		t.Fatal(err)
	}
	r6 := awaitReply(6)
	if !r6.OK {
		t.Fatalf("callback probe failed: %s", r6.Payload)
	}

	var probe struct {
		UnauthStatus int `json:"unauthStatus"`
		Health       struct {
			OK      bool   `json:"ok"`
			Runtime string `json:"runtime"`
		} `json:"health"`
		Custom struct {
			From string `json:"from"`
			Body struct {
				V int `json:"v"`
			} `json:"body"`
		} `json:"custom"`
	}
	if err := json.Unmarshal(r6.Payload, &probe); err != nil {
		t.Fatalf("unmarshal probe: %v (%s)", err, r6.Payload)
	}
	if probe.UnauthStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", probe.UnauthStatus)
	}
	if !probe.Health.OK || probe.Health.Runtime != "wittycode-go" {
		t.Fatalf("unexpected health response: %+v", probe.Health)
	}
	if probe.Custom.From != "go-callback" || probe.Custom.Body.V != 42 {
		t.Fatalf("unexpected custom callback response: %+v", probe.Custom)
	}

	// 6. Clean EOF from Electron shuts down Go bridge and Python sidecar cleanly.
	_ = elToGoW.Close()

	if err := <-serveDone; err != nil {
		t.Fatalf("Bridge.Serve error on clean EOF: %v (stderr=%s)", err, stderrBuf.String())
	}
	if err := <-readDone; err != nil {
		t.Fatalf("mock electron reader error: %v", err)
	}

	if len(hostIDs) != 2 || hostIDs[0] != 1 || hostIDs[1] != 2 {
		t.Fatalf("expected monotonic hostCall IDs [1 2], got %v", hostIDs)
	}

	eventsMu.Lock()
	defer eventsMu.Unlock()
	if events["legacy.seen"] != 2 || events["go.event"] != 1 {
		t.Fatalf("unexpected event counts: %v", events)
	}

	obsMu.Lock()
	defer obsMu.Unlock()
	if len(observed) != 2 {
		t.Fatalf("expected 2 observed python events, got %v", observed)
	}
}

// TestBridgePythonUnexpectedExit verifies Serve returns promptly when Python exits unexpectedly.
func TestBridgePythonUnexpectedExit(t *testing.T) {
	pyExe := findTestPython(t)

	bridge := NewBridge(Config{
		PythonExe:          pyExe,
		CustomPythonScript: "import sys; sys.exit(0)",
		Stderr:             io.Discard,
	})

	elToGoR, elToGoW := io.Pipe()
	defer func() { _ = elToGoW.Close() }()
	var outBuf bytes.Buffer

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	err := bridge.Serve(ctx, elToGoR, &outBuf)
	if !errors.Is(err, ErrPythonDropped) {
		t.Fatalf("Serve() err=%v, want ErrPythonDropped", err)
	}
}

// stubProviderBackend is a minimal provider.StreamBackend used by MountProviderCallbacks tests.
// stubProviderBackend 是用于测试 MountProviderCallbacks 桥接流式响应的最小模拟后端。
type stubProviderBackend struct{}

// Models returns one static stub model for testing GET /v1/provider/models.
// Models 返回一条静态测试模型供 GET /v1/provider/models 断言使用。
func (stubProviderBackend) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "api:stub-1", NativeID: "stub-1", DisplayName: "Stub 1", Kind: provider.BackendAPI}}, nil
}

// Stream emits a complete ModelData sequence for testing POST /v1/provider/stream NDJSON output.
// Stream 发射完整的 ModelData 序列以验证 POST /v1/provider/stream 的 NDJSON 转发。
func (stubProviderBackend) Stream(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
	em := provider.NewEmitter("stub.local", emit)
	if err := em.PushText("m1", "echo:"+req.Messages[0].Parts[0].Text); err != nil {
		return err
	}
	em.SetUsage(provider.Usage{InputTokens: 10, OutputTokens: 5})
	return em.Finish(provider.FinishInfo{ResponseID: "resp_stub", StopReason: "stop"})
}

// TestMountProviderCallbacks verifies /v1/provider/status, /v1/provider/models, and /v1/provider/stream NDJSON.
// TestMountProviderCallbacks 验证核心 Provider 回调接口（状态、模型目录与旧版 Python 输入格式流式 NDJSON）。
func TestMountProviderCallbacks(t *testing.T) {
	bridge := NewBridge(Config{})
	sw := provider.NewSwitcher()
	sw.RegisterStream("api", stubProviderBackend{})
	MountProviderCallbacks(bridge, sw)

	cb, err := bridge.startCallbackServer()
	if err != nil {
		t.Fatalf("startCallbackServer error = %v", err)
	}
	defer cb.close()

	doReq := func(method, path, body string) *http.Response {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, cb.baseURL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+cb.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. GET /v1/provider/status
	resStatus := doReq(http.MethodGet, "/v1/provider/status", "")
	defer func() { _ = resStatus.Body.Close() }()
	if resStatus.StatusCode != http.StatusOK {
		t.Fatalf("status HTTP %d", resStatus.StatusCode)
	}

	// 2. GET /v1/provider/models
	resModels := doReq(http.MethodGet, "/v1/provider/models", "")
	defer func() { _ = resModels.Body.Close() }()
	var modelsBody providerModelsResp
	if err := json.NewDecoder(resModels.Body).Decode(&modelsBody); err != nil || len(modelsBody.Models) != 1 {
		t.Fatalf("models = %+v, err = %v", modelsBody, err)
	}

	// 3. POST /v1/provider/stream using legacy Python Responses input shape
	legacyPayload := `{"model":"api:stub-1","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello-bridge"}]}]}`
	resStream := doReq(http.MethodPost, "/v1/provider/stream", legacyPayload)
	defer func() { _ = resStream.Body.Close() }()
	rawBytes, _ := io.ReadAll(resStream.Body)
	lines := strings.Split(strings.TrimSpace(string(rawBytes)), "\n")
	if resStream.StatusCode != http.StatusOK || len(lines) < 4 {
		t.Fatalf("stream HTTP %d, body=%s", resStream.StatusCode, string(rawBytes))
	}
	if !strings.Contains(string(rawBytes), `"text":"echo:hello-bridge"`) || !strings.Contains(string(rawBytes), `"kind":"finished"`) {
		t.Fatalf("missing expected NDJSON frames in %s", string(rawBytes))
	}
}

// TestMountProviderHostRPCs verifies Go chatgpt.*, grok.*, and providers.* desktop RPCs.
// TestMountProviderHostRPCs 验证 Go 接管的 chatgpt.*（取消登录不丢失 available）、grok.* 与 providers.*（含 SecretBox 与原生 Gemini 自动识别）。
func TestMountProviderHostRPCs(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":               "dev_1",
				"user_code":                 "TEST-9999",
				"verification_uri":          "https://accounts.x.ai/oauth2/device",
				"verification_uri_complete": "https://accounts.x.ai/oauth2/device?user_code=TEST-9999",
				"expires_in":                300,
				"interval":                  1,
			})
		case "/oauth2/token":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer sk-secret-test" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
				{"id": "gpt-5.4"},
				{"id": "custom-with-server-win", "context_window": 1048576, "max_output_tokens": 32768},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	dir := t.TempDir()
	box, err := provider.NewSecretBox(dir)
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	defer box.Close()

	hc := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 5 * time.Second})
	apiClient := api.New(api.Config{
		ModelsFile:  filepath.Join(dir, "models.json"),
		SidecarFile: filepath.Join(dir, "providers.json"),
		HTTP:        hc,
		SecretBox:   box,
	})
	gptClient := gpt.New(gpt.Config{
		StoreDir:  filepath.Join(dir, "chatgpt"),
		Endpoints: gpt.EndpointsForIssuer(upstream.URL, upstream.URL+"/v1"),
		HTTP:      hc,
		SecretBox: box,
	})
	grokClient := grok.New(grok.Config{
		StoreFile:    filepath.Join(dir, "grok.json"),
		AuthOrigin:   upstream.URL,
		ProxyBaseURL: upstream.URL + "/v1",
		HTTP:         hc,
		SecretBox:    box,
		PollInterval: 20 * time.Millisecond,
	})
	sw := provider.NewSwitcher()
	sw.RegisterStream("api", apiClient)
	sw.RegisterStream("gpt", gptClient)
	sw.RegisterStream("grok", grokClient)

	bridge := NewBridge(Config{})
	MountProviderHost(bridge, ProviderBundle{
		Switcher:   sw,
		API:        apiClient,
		GPT:        gptClient,
		Grok:       grokClient,
		ProfileDir: dir,
	})

	// 1. chatgpt.account and chatgpt.cancelLogin MUST always return available=true.
	call := func(method string, params string) any {
		t.Helper()
		bridge.mu.RLock()
		fn := bridge.callHandlers[method]
		bridge.mu.RUnlock()
		if fn == nil {
			t.Fatalf("missing handler for %s", method)
		}
		res, err := fn(context.Background(), json.RawMessage(params))
		if err != nil {
			t.Fatalf("call %s failed: %v", method, err)
		}
		return res
	}

	gptAcc := call("chatgpt.account", `{}`).(chatGPTAccountView)
	if !gptAcc.Available || gptAcc.Auth != "signed-out" {
		t.Fatalf("chatgpt.account = %+v, want available=true", gptAcc)
	}
	gptCancelled := call("chatgpt.cancelLogin", `{}`).(chatGPTAccountView)
	if !gptCancelled.Available {
		t.Fatalf("chatgpt.cancelLogin dropped available=true: %+v", gptCancelled)
	}

	// 2. grok.login returns user code synchronously and cleans up on cancelLogin.
	grokView := call("grok.login", `{}`).(grokAccountView)
	if grokView.Auth != "signing-in" || grokView.Code != "TEST-9999" || !grokView.CanOpen {
		t.Fatalf("grok.login = %+v, want signing-in + TEST-9999", grokView)
	}
	grokCancelled := call("grok.cancelLogin", `{}`).(grokAccountView)
	if grokCancelled.Auth != "signed-out" {
		t.Fatalf("grok.cancelLogin = %+v, want signed-out", grokCancelled)
	}

	// 3. providers.test (pure connectivity) & providers.listModels (pure discovery) & providers.save (SecretBox).
	testRes := call("providers.test", fmt.Sprintf(`{"draft":{"id":"p1","name":"Test","kind":"openai","baseUrl":"%s/v1","keyMode":"protected","keyHint":"","models":[],"headers":[],"extraArgs":"","newApiKeys":[{"name":"Main","key":"sk-secret-test"}]}}`, upstream.URL)).(providerTestResult)
	if !testRes.OK || testRes.MS == nil {
		t.Fatalf("providers.test = %+v", testRes)
	}
	listed := call("providers.listModels", fmt.Sprintf(`{"draft":{"id":"p1","name":"Test","kind":"openai","baseUrl":"%s/v1","keyMode":"protected","keyHint":"","models":[],"headers":[],"extraArgs":"","newApiKeys":[{"name":"Main","key":"sk-secret-test"}]}}`, upstream.URL)).([]remoteModelView)
	if len(listed) != 2 {
		t.Fatalf("providers.listModels = %+v, want 2 models", listed)
	}
	byListedID := make(map[string]remoteModelView, len(listed))
	for _, rm := range listed {
		byListedID[rm.ID] = rm
	}
	if byListedID["custom-with-server-win"].ContextWindow != 1048576 || byListedID["custom-with-server-win"].ContextSource != "server" {
		t.Fatalf("server context window must report ContextSource=server: %+v", byListedID["custom-with-server-win"])
	}
	if byListedID["gpt-5.4"].ContextSource != "catalog" {
		t.Fatalf("builtin-enriched model must report ContextSource=catalog: %+v", byListedID["gpt-5.4"])
	}

	// Verify providers.save clamps unsupported reasoning levels (e.g. gemini-4-carbon has no xhigh -> saves as high).
	savedCarbon := call("providers.save", fmt.Sprintf(`{"draft":{"id":"p-gem","name":"Gem","kind":"gemini","baseUrl":"%s/v1","keyMode":"protected","keyHint":"","models":[{"id":"gemini-4-carbon","displayName":"Gemini 4 Carbon","contextWindow":1048576,"reasoning":"xhigh","images":true}],"headers":[],"extraArgs":"","newApiKeys":[{"name":"Main","key":"sk-secret-test"}]}}`, upstream.URL)).(apiProviderView)
	if len(savedCarbon.Models) != 1 || savedCarbon.Models[0].Reasoning != "high" {
		t.Fatalf("saved gemini-4-carbon reasoning = %+v, want clamped high", savedCarbon.Models)
	}

	saved := call("providers.save", fmt.Sprintf(`{"draft":{"id":"p1","name":"Test","kind":"openai","baseUrl":"%s/v1","keyMode":"protected","keyHint":"","models":[{"id":"gpt-5.4","displayName":"GPT 5.4","reasoning":"medium","images":true}],"headers":[],"extraArgs":"","newApiKeys":[{"name":"Main","key":"sk-secret-test"}]}}`, upstream.URL)).(apiProviderView)
	if saved.KeyMode != "protected" || len(saved.AvailableKeys) != 1 || saved.AvailableKeys[0].Name != "Main" {
		t.Fatalf("providers.save = %+v", saved)
	}

	// Re-test using storedIndex=0 (proving SecretBox unseal works!).
	retest := call("providers.test", fmt.Sprintf(`{"draft":{"id":"p1","name":"Test","kind":"openai","baseUrl":"%s/v1","keyMode":"protected","keyHint":"","models":[],"headers":[],"extraArgs":"","newApiKeys":[{"name":"Main","storedIndex":0}]}}`, upstream.URL)).(providerTestResult)
	if !retest.OK {
		t.Fatalf("providers.test with SecretBox storedIndex failed: %+v", retest)
	}

	// 4. Verify catalogVersion bumps on state mutations and ChatGPT emits "accounts" envelope.
	statusBefore := call("provider.status", `{}`).(providerStatusResp)
	_ = call("chatgpt.setEnabled", `{"on":false}`)
	statusAfter := call("provider.status", `{}`).(providerStatusResp)
	if statusAfter.CatalogVersion <= statusBefore.CatalogVersion {
		t.Fatalf("catalogVersion did not bump on chatgpt.setEnabled: before=%d after=%d", statusBefore.CatalogVersion, statusAfter.CatalogVersion)
	}

	// 5. Verify model prefix normalization for legacy frontend IDs (chatgpt:* and api:grok-subscription:*).
	reqGPT := toProviderRequest(streamBridgeRequest{Model: "chatgpt:gpt-5.4"})
	if reqGPT.ModelID != "gpt:gpt-5.4" {
		t.Fatalf("toProviderRequest(chatgpt:gpt-5.4) = %q, want gpt:gpt-5.4", reqGPT.ModelID)
	}
	reqGrok := toProviderRequest(streamBridgeRequest{Model: "api:grok-subscription:grok-4.7"})
	if reqGrok.ModelID != "grok:grok-4.7" {
		t.Fatalf("toProviderRequest(api:grok-subscription:grok-4.7) = %q, want grok:grok-4.7", reqGrok.ModelID)
	}
	reqAGDefault := toProviderRequest(streamBridgeRequest{Model: "api:antigravity:antigravity"})
	if reqAGDefault.ModelID != "acp:antigravity" {
		t.Fatalf("toProviderRequest(api:antigravity:antigravity) = %q, want acp:antigravity", reqAGDefault.ModelID)
	}
	reqAGModel := toProviderRequest(streamBridgeRequest{Model: "api:antigravity:gemini-4-neon"})
	if reqAGModel.ModelID != "acp:antigravity:gemini-4-neon" {
		t.Fatalf("toProviderRequest(api:antigravity:gemini-4-neon) = %q, want acp:antigravity:gemini-4-neon", reqAGModel.ModelID)
	}
}

// TestAntigravityBridgeAndFactoryWindowEnrichment verifies Antigravity ACP detection/config RPCs,
// Electron allowlist tunneling via providers.envStatus, POST /v1/provider/enrich-windows, and HTML card injection.
// TestAntigravityBridgeAndFactoryWindowEnrichment 验证 Antigravity ACP 检测与配置 RPC、Electron 白名单隧道、Factory 窗口批量补齐与 HTML 卡片注入。
func TestAntigravityBridgeAndFactoryWindowEnrichment(t *testing.T) {
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "agy-fake.exe")
	if err := os.WriteFile(fakeBin, []byte("stub"), 0o600); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}

	acpHost := acp.New(acp.Config{
		Profiles: []acp.Profile{
			{
				ID:           "antigravity",
				Name:         "Antigravity ACP",
				Binary:       "nonexistent-agy-binary-for-test",
				ExplicitPath: "",
			},
		},
	})
	switcher := provider.NewSwitcher()
	switcher.RegisterAgent("acp", acpHost)

	bridge := NewBridge(Config{Stderr: io.Discard})
	MountProviderHost(bridge, ProviderBundle{
		Switcher:   switcher,
		ACP:        acpHost,
		ProfileDir: dir,
	})

	call := func(method string, params string) any {
		t.Helper()
		bridge.mu.RLock()
		fn := bridge.callHandlers[method]
		bridge.mu.RUnlock()
		if fn == nil {
			t.Fatalf("missing handler for %s", method)
		}
		res, err := fn(context.Background(), json.RawMessage(params))
		if err != nil {
			t.Fatalf("call %s failed: %v", method, err)
		}
		return res
	}

	// 1. Initial Antigravity detection reports missing CLI.
	st0 := call("antigravity.account", `{}`).(antigravityStateView)
	if st0.CLI != "missing" || !st0.Enabled {
		t.Fatalf("initial antigravity.account = %+v, want cli=missing enabled=true", st0)
	}

	// 2. Configure explicit path via providers.envStatus Electron allowlist tunnel -> found + persisted.
	cfgJSON, _ := json.Marshal(map[string]any{"path": fakeBin, "enabled": true})
	tunnelParams, _ := json.Marshal(map[string]any{"names": []string{"__acp__:antigravity:configure", string(cfgJSON)}})
	st1 := call("providers.envStatus", string(tunnelParams)).(antigravityStateView)
	if st1.CLI != "found" || st1.CLIPath != fakeBin || len(st1.Models) == 0 {
		t.Fatalf("tunnel configure = %+v, want cli=found with fakeBin and default model", st1)
	}
	if _, err := os.Stat(filepath.Join(dir, "antigravity_prefs.json")); err != nil {
		t.Fatalf("expected antigravity_prefs.json persisted: %v", err)
	}

	// 3. Toggle disabled via antigravity.configure -> models omitted from local catalog.
	st2 := call("antigravity.configure", `{"enabled":false}`).(antigravityStateView)
	if st2.Enabled {
		t.Fatalf("expected enabled=false after configure: %+v", st2)
	}

	// 4. POST /v1/provider/enrich-windows fills Factory models and skips "auto".
	reqBody := `{"models":[{"id":"auto","modelId":"auto"},{"id":"gemini-4-neon","modelId":"gemini-4-neon"},{"id":"claude-opus-4-6-fast","modelId":"claude-opus-4-6-fast"},{"id":"gpt-5.4","modelId":"gpt-5.4"}]}`
	rr := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/provider/enrich-windows", strings.NewReader(reqBody))
	bridge.callbackMux.ServeHTTP(rr, httpReq)
	if rr.Code != http.StatusOK {
		t.Fatalf("enrich-windows HTTP %d: %s", rr.Code, rr.Body.String())
	}
	var enriched enrichWindowsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &enriched); err != nil {
		t.Fatalf("decode enrich-windows response: %v", err)
	}
	if enriched.Windows["auto"] != 0 {
		t.Fatalf("auto must not receive static window: %+v", enriched.Windows)
	}
	if enriched.Windows["gemini-4-neon"] != 1048576 || enriched.Windows["gpt-5.4"] != 1050000 || enriched.Windows["claude-opus-4-6-fast"] != 200000 {
		t.Fatalf("unexpected enriched windows: %+v", enriched.Windows)
	}

	// 5. preparePatchedPageFile injects localized Antigravity card script cleanly (zh-CN default and en-US switch).
	origHTML := filepath.Join(dir, "index.html")
	origContent := "<!doctype html><html><body><div id=\"root\"></div></body></html>"
	if err := os.WriteFile(origHTML, []byte(origContent), 0o600); err != nil {
		t.Fatalf("write orig html: %v", err)
	}
	patchedPath, cleanup, err := preparePatchedPageFile(origHTML, locale.MustNewRouter("zh-CN"))
	if err != nil {
		t.Fatalf("preparePatchedPageFile(zh-CN): %v", err)
	}
	patchedRaw, err := os.ReadFile(patchedPath)
	if err != nil {
		t.Fatalf("read patched html: %v", err)
	}
	if !strings.Contains(string(patchedRaw), `id="wittycode-go-interface-settings"`) ||
		!strings.Contains(string(patchedRaw), `id="wittycode-go-antigravity-card"`) ||
		!strings.Contains(string(patchedRaw), "Antigravity CLI（ACP）") ||
		!strings.Contains(string(patchedRaw), `id="wittycode-go-editor-efforts"`) {
		t.Fatalf("patched zh-CN html missing interface settings, antigravity card, or editor efforts filter script")
	}

	patchedENPath, cleanupEN, err := preparePatchedPageFile(origHTML, locale.MustNewRouter("en-US"))
	if err != nil {
		t.Fatalf("preparePatchedPageFile(en-US): %v", err)
	}
	defer cleanupEN()
	patchedENRaw, err := os.ReadFile(patchedENPath)
	if err != nil {
		t.Fatalf("read patched en-US html: %v", err)
	}
	if !strings.Contains(string(patchedENRaw), `id="wittycode-go-interface-settings"`) ||
		!strings.Contains(string(patchedENRaw), "Antigravity CLI (ACP)") ||
		strings.Contains(string(patchedENRaw), "Antigravity CLI（ACP）") {
		t.Fatalf("patched en-US html did not render English Antigravity/Interface catalog")
	}

	// Verify Interface Settings tunnel persists settings.json and hot-switches Go locale router live.
	settingsFile := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settingsFile, []byte(`{"legacyKey":"keep-me"}`), 0o600); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}
	ifaceBridge := NewBridge(Config{SettingsPath: settingsFile})
	MountProviderHost(ifaceBridge, ProviderBundle{
		Switcher:     provider.NewSwitcher(),
		ProfileDir:   dir,
		SettingsPath: settingsFile,
	})
	getParams, _ := json.Marshal(map[string]any{"names": []string{"__ui__:interface:get"}})
	rawView, err := ifaceBridge.callHandlers["providers.envStatus"](context.Background(), getParams)
	if err != nil {
		t.Fatalf("__ui__:interface:get err: %v", err)
	}
	view0 := rawView.(interfaceStateView)
	if view0.Settings.Language != locale.BaseLanguage || view0.Settings.FontSize != 15 || view0.Settings.Zoom != 1.0 {
		t.Fatalf("default interface view = %+v, want en-US/15/1.0", view0.Settings)
	}
	if view0.Catalog["settings.interface.title"] != "Interface" {
		t.Fatalf("default catalog title = %q, want Interface", view0.Catalog["settings.interface.title"])
	}

	patchJSON := `{"language":"zh-CN","theme":"dark","fontFamily":"Georgia, serif","fontSize":18,"zoom":1.25}`
	setParams, _ := json.Marshal(map[string]any{"names": []string{"__ui__:interface:set", patchJSON}})
	rawView1, err := ifaceBridge.callHandlers["providers.envStatus"](context.Background(), setParams)
	if err != nil {
		t.Fatalf("__ui__:interface:set err: %v", err)
	}
	view1 := rawView1.(interfaceStateView)
	if view1.Settings.Language != "zh-CN" || view1.Settings.Theme != "dark" || view1.Settings.FontSize != 18 || view1.Settings.Zoom != 1.25 {
		t.Fatalf("updated interface view = %+v", view1.Settings)
	}
	if view1.Catalog["settings.interface.title"] != "界面" {
		t.Fatalf("switched catalog title = %q, want 界面", view1.Catalog["settings.interface.title"])
	}
	if ifaceBridge.Locale().Language() != "zh-CN" {
		t.Fatalf("bridge active language = %q, want zh-CN", ifaceBridge.Locale().Language())
	}
	savedRaw, err := os.ReadFile(settingsFile)
	if err != nil {
		t.Fatalf("read persisted settings.json: %v", err)
	}
	if !strings.Contains(string(savedRaw), `"legacyKey": "keep-me"`) || !strings.Contains(string(savedRaw), `"zoom": 1.25`) {
		t.Fatalf("persisted settings.json missing legacyKey or zoom: %s", string(savedRaw))
	}

	// Reset restores default en-US and hot-switches back immediately.
	resetParams, _ := json.Marshal(map[string]any{"names": []string{"__ui__:interface:set", `{"reset":true}`}})
	rawView2, err := ifaceBridge.callHandlers["providers.envStatus"](context.Background(), resetParams)
	if err != nil {
		t.Fatalf("__ui__:interface:set reset err: %v", err)
	}
	view2 := rawView2.(interfaceStateView)
	if view2.Settings.Language != locale.BaseLanguage || view2.Settings.Theme != "system" || view2.Settings.FontSize != 15 || view2.Settings.Zoom != 1.0 {
		t.Fatalf("reset interface view = %+v", view2.Settings)
	}
	if ifaceBridge.Locale().Language() != locale.BaseLanguage {
		t.Fatalf("bridge language after reset = %q, want %q", ifaceBridge.Locale().Language(), locale.BaseLanguage)
	}

	// Verify localized RPC errors render in both zh-CN and en-US via Router.FormatError.
	badCfgParams, _ := json.Marshal(map[string]any{"names": []string{"__acp__:antigravity:configure", "{bad-json"}})
	_, cfgErr := bridge.callHandlers["providers.envStatus"](context.Background(), badCfgParams)
	if cfgErr == nil {
		t.Fatal("expected error for malformed antigravity configure payload")
	}
	if got := bridge.Locale().FormatErrorIn("zh-CN", cfgErr); got != "Antigravity 配置参数格式无效。" {
		t.Fatalf("zh-CN formatted error = %q", got)
	}
	if got := bridge.Locale().FormatErrorIn("en-US", cfgErr); got != "Invalid Antigravity configuration parameters." {
		t.Fatalf("en-US formatted error = %q", got)
	}

	// 6. __meta__:model:efforts tunnel returns exact per-model supported reasoning levels for ProviderEditor.
	effQuery, _ := json.Marshal(modelEffortsQuery{
		Kind:    "generic-chat-completion-api",
		BaseURL: "https://generativelanguage.googleapis.com/v1beta/",
		Models:  []string{"gemini-4-carbon", "gemini-4-neon", "gemini-2.5-flash-image", "claude-opus-4-6"},
	})
	effParams, _ := json.Marshal(map[string]any{"names": []string{"__meta__:model:efforts", string(effQuery)}})
	effRes := call("providers.envStatus", string(effParams)).(modelEffortsResponse)
	carbonEff := effRes.Models["gemini-4-carbon"]
	if !carbonEff.Known || strings.Join(carbonEff.Efforts, ",") != "low,medium,high" {
		t.Fatalf("gemini-4-carbon efforts = %+v, want low,medium,high (no xhigh/max)", carbonEff)
	}
	neonEff := effRes.Models["gemini-4-neon"]
	if !neonEff.Known || strings.Join(neonEff.Efforts, ",") != "low,medium,high,xhigh" {
		t.Fatalf("gemini-4-neon efforts = %+v, want low,medium,high,xhigh (no max)", neonEff)
	}
	imgEff := effRes.Models["gemini-2.5-flash-image"]
	if !imgEff.Known || len(imgEff.Efforts) != 0 {
		t.Fatalf("gemini-2.5-flash-image efforts = %+v, want known empty", imgEff)
	}
	claudeEff := effRes.Models["claude-opus-4-6"]
	if !claudeEff.Known || strings.Join(claudeEff.Efforts, ",") != "off,low,medium,high,max" {
		t.Fatalf("claude-opus-4-6 efforts = %+v, want off,low,medium,high,max", claudeEff)
	}
	origAfter, _ := os.ReadFile(origHTML)
	if string(origAfter) != origContent {
		t.Fatalf("preparePatchedPageFile unexpectedly mutated original index.html")
	}
	cleanup()
	if _, err := os.Stat(patchedPath); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove temporary patched html %s", patchedPath)
	}
}

//endregion -----------------------------------------------------------------
