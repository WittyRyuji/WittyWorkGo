/*
    WITTYCODE APPLICATION

	Unit and CLI integration tests for main.go

    File    : main_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 12:18
	Note	: Single consolidated package test file for package main; excluded from go build.
*/

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wittycode/temp"
)

// region Fixtures & Helpers ------------------------------------------------

// stubServiceEntryPy simulates desktop/ui/service_entry.py in an isolated temporary legacy tree.
const stubServiceEntryPy = `
import argparse
import json
import sys

def read_exact(src, n):
    buf = bytearray()
    while len(buf) < n:
        chunk = src.read(n - len(buf))
        if not chunk:
            raise EOFError()
        buf.extend(chunk)
    return bytes(buf)

def read_frame(src):
    first = src.read(1)
    if not first:
        return None
    size = int.from_bytes(first + read_exact(src, 3), "big")
    return json.loads(read_exact(src, size).decode("utf-8"))

def write_frame(dst, obj):
    data = json.dumps(obj, separators=(",", ":")).encode("utf-8")
    dst.write(len(data).to_bytes(4, "big"))
    dst.write(data)
    dst.flush()

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--settings", default="")
    parser.add_argument("--project", action="append", default=[])
    parser.add_argument("--debug", action="store_true")
    args = parser.parse_args()

    src = sys.stdin.buffer
    dst = sys.stdout.buffer
    sys.stdout = sys.stderr

    while True:
        frame = read_frame(src)
        if frame is None:
            return 0
        write_frame(dst, {
            "kind": "reply",
            "id": frame["id"],
            "ok": True,
            "payload": {
                "method": frame["method"],
                "settings": args.settings,
                "projects": args.project,
                "debug": args.debug,
            },
        })
`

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

func buildMainBinary(t *testing.T) string {
	t.Helper()

	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	binName := "wittycode-test"
	if os.PathSeparator == '\\' {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)

	cmd := exec.Command(goBin, "build", "-o", binPath, ".")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build main binary: %v\n%s", err, output)
	}
	return binPath
}

//endregion -----------------------------------------------------------------
// region White-Box Unit Tests ----------------------------------------------

// TestParseArgs verifies launcher and Electron compatibility argument parsing.
func TestParseArgs(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		wantService bool
		wantDebug   bool
		wantProjLen int
		wantErr     bool
	}{
		{
			name:        "electron_service_mode",
			args:        []string{"-B", "-m", "desktop.ui.service_entry", "--settings", "/tmp/s.json", "--project", "/tmp/a", "--project", "/tmp/b", "--debug"},
			wantService: true,
			wantDebug:   true,
			wantProjLen: 2,
		},
		{
			name:        "default_launcher_mode",
			args:        []string{"--legacy-root", "/tmp/legacy", "--python", "/tmp/py", "--preview"},
			wantService: false,
			wantDebug:   false,
			wantProjLen: 0,
		},
		{
			name:        "native_desktop_flags",
			args:        []string{"--legacy", "--data-dir", "/tmp/witty-data", "--desktop-api", "127.0.0.1:18473"},
			wantService: false,
			wantDebug:   false,
			wantProjLen: 0,
		},
		{
			name:    "unsupported_module",
			args:    []string{"-m", "http.server"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			opts, err := parseArgs(tc.args, &stderr)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseArgs() err=%v, wantErr=%v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if opts.serviceMode != tc.wantService || opts.config.Debug != tc.wantDebug || len(opts.config.Projects) != tc.wantProjLen {
				t.Fatalf("unexpected opts: %+v", opts)
			}
			if tc.name == "native_desktop_flags" && (!opts.legacyMode || opts.dataDir != "/tmp/witty-data" || opts.desktopAPIURL != "127.0.0.1:18473") {
				t.Fatalf("unexpected desktop flags parsed: %+v", opts)
			}
		})
	}

	// Verify resolveProfileDir derives parent directory from explicit --settings path.
	settingsFile := filepath.Join(t.TempDir(), "custom-profile", "settings.json")
	if got := resolveProfileDir(settingsFile); got != filepath.Dir(settingsFile) {
		t.Fatalf("resolveProfileDir(%q) = %q, want %q", settingsFile, got, filepath.Dir(settingsFile))
	}
	if got := resolveProfileDir(""); got == "" {
		t.Fatalf("resolveProfileDir(\"\") returned empty default directory")
	}
}

//endregion -----------------------------------------------------------------
// region CLI Integration Tests ---------------------------------------------

// TestMainCLIFlags verifies flag handling and exit codes on the compiled binary.
func TestMainCLIFlags(t *testing.T) {
	binPath := buildMainBinary(t)
	emptyDir := t.TempDir()
	zhSettings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(zhSettings, []byte(`{"interface":{"language":"zh-CN"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		args       []string
		wantExit   int
		wantStderr string
	}{
		{
			name:       "help_flag",
			args:       []string{"-h"},
			wantExit:   0,
			wantStderr: "Usage of wittycode",
		},
		{
			name:       "unsupported_python_module_default_en",
			args:       []string{"--settings", filepath.Join(t.TempDir(), "missing.json"), "-m", "http.server"},
			wantExit:   2,
			wantStderr: "Unsupported -m target: http.server",
		},
		{
			name:       "unsupported_python_module_zh",
			args:       []string{"--settings", zhSettings, "-m", "http.server"},
			wantExit:   2,
			wantStderr: "不支持的 -m 目标：http.server",
		},
		{
			name:       "missing_legacy_root",
			args:       []string{"--legacy-root", emptyDir},
			wantExit:   1,
			wantStderr: "service_entry.py",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(binPath, tc.args...)
			var stdout bytes.Buffer
			var stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			err := cmd.Run()
			gotExit := 0
			if err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("unexpected exec error: %v", err)
				}
				gotExit = exitErr.ExitCode()
			}

			if gotExit != tc.wantExit {
				t.Fatalf("exit=%d, want %d (stderr=%s)", gotExit, tc.wantExit, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("expected empty stdout, got %q", stdout.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Fatalf("stderr %q does not contain %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

// TestMainElectronServiceEntryEndToEnd spawns the compiled main binary with Electron's exact
// "-B -m desktop.ui.service_entry ..." flags and verifies full-frame proxying through bootstrapScript.
func TestMainElectronServiceEntryEndToEnd(t *testing.T) {
	pyExe := findTestPython(t)
	binPath := buildMainBinary(t)

	legacyRoot := t.TempDir()
	uiDir := filepath.Join(legacyRoot, "desktop", "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyRoot, "desktop", "__init__.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "__init__.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "service_entry.py"), []byte(stubServiceEntryPy), 0o644); err != nil {
		t.Fatal(err)
	}

	settingsPath := filepath.Join(t.TempDir(), "demo-settings.json")
	cmd := exec.Command(
		binPath,
		"-B",
		"-m", "desktop.ui.service_entry",
		"--settings", settingsPath,
		"--project", "/tmp/proj-a",
		"--project", "/tmp/proj-b",
		"--debug",
	)
	cmd.Env = append(
		os.Environ(),
		temp.EnvLegacyRoot+"="+legacyRoot,
		temp.EnvLegacyPython+"="+pyExe,
		"WITTYCODE_OFFLINE=1",
	)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("cmd.StdinPipe: %v", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("cmd.StdoutPipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("start service binary: %v", err)
	}

	callBytes, err := json.Marshal(struct {
		Kind   string   `json:"kind"`
		ID     int64    `json:"id"`
		Method string   `json:"method"`
		Params struct{} `json:"params"`
	}{
		Kind:   "call",
		ID:     1,
		Method: "app.init",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := temp.WriteFrame(stdinPipe, callBytes); err != nil {
		_ = stdinPipe.Close()
		_ = cmd.Wait()
		t.Fatalf("WriteFrame to service stdin: %v (stderr=%s)", err, stderr.String())
	}

	rawReply, err := temp.ReadFrame(stdoutPipe)
	if err != nil {
		_ = stdinPipe.Close()
		_ = cmd.Wait()
		t.Fatalf("ReadFrame from service stdout: %v (stderr=%s)", err, stderr.String())
	}

	// Keep stdin open until the reply frame arrives so Bridge.Serve does not race EOF shutdown against Python startup.
	_ = stdinPipe.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("service binary exited with error: %v\nstderr:\n%s", err, stderr.String())
	}

	var reply struct {
		Kind    string `json:"kind"`
		ID      int64  `json:"id"`
		OK      bool   `json:"ok"`
		Payload struct {
			Method   string   `json:"method"`
			Settings string   `json:"settings"`
			Projects []string `json:"projects"`
			Debug    bool     `json:"debug"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(rawReply, &reply); err != nil {
		t.Fatalf("unmarshal reply: %v (%s)", err, rawReply)
	}

	if reply.Kind != "reply" || reply.ID != 1 || !reply.OK {
		t.Fatalf("unexpected reply envelope: %+v", reply)
	}
	if reply.Payload.Method != "app.init" || reply.Payload.Settings != settingsPath || !reply.Payload.Debug {
		t.Fatalf("unexpected forwarded args in reply: %+v", reply.Payload)
	}
	if len(reply.Payload.Projects) != 2 || reply.Payload.Projects[0] != "/tmp/proj-a" || reply.Payload.Projects[1] != "/tmp/proj-b" {
		t.Fatalf("unexpected forwarded projects: %v", reply.Payload.Projects)
	}
}

// TestBuildProviderBundle verifies that main registers api, gpt, grok, and acp into Switcher.
// TestBuildProviderBundle 验证主程序装配 ProviderBundle 时正确注册 api、gpt、grok 与 acp 四大后端。
func TestBuildProviderBundle(t *testing.T) {
	bundle, cleanup := buildProviderBundle(t.TempDir(), nil)
	defer cleanup()

	for _, prefix := range []string{"api", "gpt", "chatgpt", "grok"} {
		if _, ok := bundle.Switcher.StreamBackend(prefix); !ok {
			t.Fatalf("missing stream backend registration for %q", prefix)
		}
	}
	if _, ok := bundle.Switcher.AgentBackend("acp"); !ok {
		t.Fatalf("missing agent backend registration for acp")
	}
	if bundle.API == nil || bundle.GPT == nil || bundle.Grok == nil || bundle.ACP == nil {
		t.Fatalf("expected all concrete provider clients in bundle: %+v", bundle)
	}
}

//endregion -----------------------------------------------------------------
