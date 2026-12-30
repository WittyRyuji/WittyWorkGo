/*
    WITTYCODE APPLICATION

	L2 cross-package E2E wire prefix-cache byte-identity and P4.1 pipeline verification suite
	(Responses, Chat/DeepSeek thinking, Gemini, xAI Grok x-grok-conv-id, and ACP session/resume)

    File    : tests/harness_p41_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/27 - 15:50
	Note	: Offline loopback httptest.Server + TestHelperProcess ACP stdio tests; zero external network calls.
*/

package tests

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/harness"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/grok"
	"wittycode/core/session"
	"wittycode/desktop/service"
)

// TestP41ACPHelperProcess acts as a deterministic local JSON-RPC 2.0 ACP CLI subprocess for E2E verification.
// TestP41ACPHelperProcess 作为确定性本地 JSON-RPC 2.0 ACP 子进程桩，用于端到端验证 session/resume 与更新块单次转发。
func TestP41ACPHelperProcess(t *testing.T) {
	if os.Getenv("WITTY_P41_ACP_HELPER") != "1" {
		return
	}
	logPath := os.Getenv("WITTY_P41_ACP_LOG")
	failPromptOnce := os.Getenv("WITTY_P41_ACP_FAIL_PROMPT_ONCE")
	failResumeOnce := os.Getenv("WITTY_P41_ACP_FAIL_RESUME_ONCE")
	consumeTrigger := func(p string) bool {
		if p == "" {
			return false
		}
		if _, err := os.Stat(p); err == nil {
			_ = os.Remove(p)
			return true
		}
		return false
	}
	appendLog := func(entry map[string]any) {
		if logPath == "" {
			return
		}
		raw, err := json.Marshal(entry)
		if err != nil {
			return
		}
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		_, _ = f.Write(append(raw, '\n'))
		_ = f.Close()
	}
	writeMsg := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			return
		}
		_, _ = os.Stdout.Write(append(raw, '\n'))
	}

	newSeq := 0
	activeSessID := "acp-p41-remote-1"
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(line, &req); err != nil {
			continue
		}
		sessionInfo := func() map[string]any {
			info := map[string]any{"sessionId": activeSessID}
			if _, err := os.Stat(logPath + ".efforts"); err == nil {
				info["configOptions"] = []map[string]any{
					{"id": "model", "currentValue": "fake", "options": []map[string]string{{"value": "fake"}}},
					{"id": "thought_level", "currentValue": "medium", "options": []map[string]string{{"value": "low"}, {"value": "high"}}},
				}
			}
			return info
		}
		switch req.Method {
		case "initialize":
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentCapabilities": map[string]any{
						"loadSession": true,
						"sessionCapabilities": map[string]any{
							"resume": map[string]any{"enabled": true},
						},
					},
				},
			})
		case "session/new":
			newSeq++
			activeSessID = fmt.Sprintf("acp-p41-remote-%d", newSeq)
			appendLog(map[string]any{"method": "session/new", "sessionId": activeSessID})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  sessionInfo(),
			})
		case "session/resume":
			if consumeTrigger(failResumeOnce) {
				appendLog(map[string]any{"method": "session/resume", "failed": true})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32002, "message": "session not found"},
				})
				continue
			}
			appendLog(map[string]any{"method": "session/resume", "sessionId": activeSessID})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  sessionInfo(),
			})
		case "session/set_model", "session/set_config_option":
			appendLog(map[string]any{"method": req.Method, "params": req.Params})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		case "session/prompt":
			var p struct {
				Prompt []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(req.Params, &p)
			var texts []string
			for _, blk := range p.Prompt {
				if blk.Text != "" {
					texts = append(texts, blk.Text)
				}
			}
			if len(texts) > 0 && texts[len(texts)-1] == "P41_HOLD_STEER" {
				_ = os.WriteFile(logPath+".entered", []byte("ready"), 0600)
				for dl := time.Now().Add(5 * time.Second); time.Now().Before(dl); {
					if _, err := os.Stat(logPath + ".release"); err == nil {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if consumeTrigger(failPromptOnce) {
				appendLog(map[string]any{"method": "session/prompt", "failed": true, "texts": texts})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "transient acp prompt failure"},
				})
				continue
			}
			appendLog(map[string]any{"method": "session/prompt", "texts": texts})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": activeSessID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "acp reply"},
					},
				},
			})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		}
	}
	os.Exit(0)
}

type recordedHTTPReq struct {
	Path    string
	Headers http.Header
	Body    []byte
}

type noopSink struct{}

func (noopSink) Emit(string, any) {}

type autoConfirmWindow struct{}

func (autoConfirmWindow) Minimize()                                       {}
func (autoConfirmWindow) ToggleMaximize() bool                            { return false }
func (autoConfirmWindow) Close()                                          {}
func (autoConfirmWindow) StartResize(string)                              {}
func (autoConfirmWindow) PickDirectory(string) (string, bool, error)      { return "", true, nil }
func (autoConfirmWindow) PickFile(string, []string) (string, bool, error) { return "", true, nil }
func (autoConfirmWindow) ConfirmAction(context.Context, string, string) (bool, error) {
	return true, nil
}
func (autoConfirmWindow) RevealPath(string) error                                  { return nil }
func (autoConfirmWindow) OpenLocalPath(string) error                               { return nil }
func (autoConfirmWindow) OpenURL(string) error                                     { return nil }
func (autoConfirmWindow) SyncEmbeddedBrowser(service.EmbeddedBrowserSyncReq) error { return nil }
func (autoConfirmWindow) EmbeddedBrowserNav(string, string) error                  { return nil }
func (autoConfirmWindow) CloseEmbeddedBrowserTab(string) error                     { return nil }
func (autoConfirmWindow) SetTaskbarBadge(int)                                      {}

// TestP41L2CrossProviderPrefixCacheAndAttachmentDedup verifies byte-level prefix stability across
// OpenAI Responses, DeepSeek Chat Completions, Google Gemini, xAI Grok (x-grok-conv-id), and ACP (session/resume).
// TestP41L2CrossProviderPrefixCacheAndAttachmentDedup 端到端验证五条线路在 P4.1 下的前缀缓存字节零漂移、附件哈希复用与 ACP 会话无损恢复。
func TestP41L2CrossProviderPrefixCacheAndAttachmentDedup(t *testing.T) {
	t.Setenv("WITTYCODE_OFFLINE", "1")
	ctx := context.Background()

	var recMu sync.Mutex
	recorded := make(map[string][]recordedHTTPReq)
	record := func(route string, r *http.Request, body []byte) {
		recMu.Lock()
		recorded[route] = append(recorded[route], recordedHTTPReq{
			Path:    r.URL.Path,
			Headers: r.Header.Clone(),
			Body:    append([]byte(nil), body...),
		})
		recMu.Unlock()
	}
	getRecorded := func(route string) []recordedHTTPReq {
		recMu.Lock()
		defer recMu.Unlock()
		cp := make([]recordedHTTPReq, len(recorded[route]))
		copy(cp, recorded[route])
		return cp
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		switch {
		case r.URL.Path == "/openai/v1/responses":
			record("responses", r, body)
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"resp ok\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\"}}\n\n")
		case r.URL.Path == "/grok/v1/responses":
			record("grok", r, body)
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"g1\",\"delta\":\"grok ok\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"gr1\",\"status\":\"completed\"}}\n\n")
		case r.URL.Path == "/chat/v1/chat/completions":
			record("chat", r, body)
			_, _ = io.WriteString(w, "data: {\"id\":\"c1\",\"choices\":[{\"delta\":{\"reasoning_content\":\"step thought\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"id\":\"c1\",\"choices\":[{\"delta\":{\"content\":\"chat ok\"},\"finish_reason\":\"stop\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		case strings.Contains(r.URL.Path, ":streamGenerateContent"):
			record("gemini", r, body)
			_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"gem ok\"}]},\"finishReason\":\"STOP\"}]}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatal(err)
	}
	box, err := provider.NewSecretBox(dl.AuthDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { box.Close() })

	httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 10 * time.Second})
	apiCli := api.New(api.Config{
		ModelsFile:  dl.AuthModelsFile(),
		SidecarFile: dl.AuthProvidersFile(),
		HTTP:        httpCli,
		SecretBox:   box,
	})
	if err := apiCli.SaveModels(api.ModelsDocument{
		CustomModels: []api.RawModelRecord{
			{ID: "p41-resp", Model: "gpt-5.4", Provider: "openai", BaseURL: srv.URL + "/openai/v1", APIKey: "sk-resp", MaxContextLimit: 128_000},
			{ID: "p41-chat", Model: "deepseek-reasoner", Provider: "generic-chat-completion-api", BaseURL: srv.URL + "/chat/v1", APIKey: "sk-chat", MaxContextLimit: 128_000},
			{ID: "p41-gem", Model: "gemini-3-pro", Provider: "gemini", BaseURL: srv.URL + "/gemini/v1beta", APIKey: "sk-gem", MaxContextLimit: 128_000},
		},
	}); err != nil {
		t.Fatalf("SaveModels: %v", err)
	}

	// Seed Grok state file so grok.Client.Stream sends live loopback requests with x-grok-conv-id.
	grokStateJSON, _ := json.Marshal(map[string]any{
		"tokens": map[string]any{
			"access_token":  "grok-tok-1",
			"refresh_token": "grok-ref-1",
			"expires_at":    float64(time.Now().Add(2 * time.Hour).Unix()),
		},
		"models": []map[string]any{{
			"ID":          "grok:grok-4.7",
			"NativeID":    "grok-4.7",
			"DisplayName": "Grok 4.7",
			"Kind":        "grok",
		}},
	})
	if err := os.WriteFile(dl.AuthGrokFile(), grokStateJSON, 0o600); err != nil {
		t.Fatalf("write grok.json: %v", err)
	}
	grokCli := grok.New(grok.Config{
		StoreFile:    dl.AuthGrokFile(),
		ProxyBaseURL: srv.URL + "/grok/v1",
		HTTP:         httpCli,
		SecretBox:    box,
	})

	acpLogPath := filepath.Join(t.TempDir(), "acp_log.jsonl")
	acpHost := acp.New(acp.Config{
		RemoteSessionFile: dl.CacheACPSessionsFile(),
		Profiles: []acp.Profile{{
			ID:              "fake",
			Name:            "FakeACP",
			ExplicitPath:    os.Args[0],
			Args:            []string{"-test.run=^TestP41ACPHelperProcess$"},
			Env:             []string{"WITTY_P41_ACP_HELPER=1", "WITTY_P41_ACP_LOG=" + acpLogPath},
			ProtocolVersion: 1,
		}},
	})

	sw := provider.NewSwitcher()
	sw.RegisterStream("api", apiCli)
	sw.RegisterStream("grok", grokCli)
	sw.RegisterAgent("acp", acpHost)

	mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	bundle, err := service.NewBundle(service.Deps{
		Local:     dl,
		Sessions:  mgr,
		Switcher:  sw,
		SecretBox: box,
		Events:    noopSink{},
		Window:    autoConfirmWindow{},
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	t.Cleanup(func() { bundle.Close() })

	// Create a real bound Git project containing AGENTS.md.
	repoDir := filepath.Join(t.TempDir(), "demo-repo")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# Repo Charter\n- Always verify invariants.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	projDTO, err := bundle.Workspace.AddProject(ctx, repoDir)
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}

	setProjectRule := func(rule string) {
		t.Helper()
		prefs, err := bundle.Settings.RuntimePrefs()
		if err != nil {
			t.Fatalf("RuntimePrefs: %v", err)
		}
		if prefs.ProjectAgentsMd == nil {
			prefs.ProjectAgentsMd = make(map[string]string)
		}
		prefs.ProjectAgentsMd[projDTO.ID] = rule
		prefs.PersonaMd = "Iris P4.1"
		if _, err := bundle.Settings.UpdateRuntimePrefs(prefs); err != nil {
			t.Fatalf("UpdateRuntimePrefs: %v", err)
		}
	}

	waitTurnCount := func(sidStr string, wantTurns uint32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		var lastDet service.SessionDetailDTO
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sidStr)
			if err == nil {
				lastDet = det
				if det.Catalog.TurnCount >= wantTurns && det.Catalog.RunState != "working" {
					return
				}
				if det.Catalog.RunState == "error" && det.PendingTurn != nil {
					t.Fatalf("session %s hit error waiting for turn %d: %q", sidStr, wantTurns, det.PendingTurn.Turn.ErrorText)
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("session %s did not reach %d completed turns in time (state=%q turns=%d pending=%+v)", sidStr, wantTurns, lastDet.Catalog.RunState, lastDet.Catalog.TurnCount, lastDet.PendingTurn)
	}

	// 1. OpenAI Responses: top-level instructions empty, input[0]=developer, GB18030 attachment dedup + prefix byte-identity across rule update.
	setProjectRule("project rule v1")
	respSess, err := bundle.Session.Create(ctx, service.CreateSessionReq{
		Title:     "RespE2E",
		ProjectID: projDTO.ID,
		ModelID:   "api:p41-resp",
	})
	if err != nil {
		t.Fatal(err)
	}
	// GB18030 bytes for "中文报告\npanic: tail_err"
	gbBytes := append([]byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB1, 0xA8, 0xB8, 0xE6}, []byte("\npanic: tail_err")...)
	gbB64 := base64.StdEncoding.EncodeToString(gbBytes)

	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{
		SessionID: respSess.Catalog.SessionID,
		Text:      "turn one",
		Attachments: []service.AttachmentDTO{{
			Name:      "report.log",
			RawBase64: gbB64,
			OrigBytes: len(gbBytes),
		}},
	}); err != nil || !ack.Accepted {
		t.Fatalf("Resp Turn 1: (%+v, %v)", ack, err)
	}
	waitTurnCount(respSess.Catalog.SessionID, 1)

	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{
		SessionID: respSess.Catalog.SessionID,
		Text:      "turn two repeat attachment",
		Attachments: []service.AttachmentDTO{{
			Name:      "report.log",
			RawBase64: gbB64,
			OrigBytes: len(gbBytes),
		}},
	}); err != nil || !ack.Accepted {
		t.Fatalf("Resp Turn 2: (%+v, %v)", ack, err)
	}
	waitTurnCount(respSess.Catalog.SessionID, 2)

	setProjectRule("project rule v2 updated")
	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{
		SessionID: respSess.Catalog.SessionID,
		Text:      "turn three after rule edit",
	}); err != nil || !ack.Accepted {
		t.Fatalf("Resp Turn 3: (%+v, %v)", ack, err)
	}
	waitTurnCount(respSess.Catalog.SessionID, 3)

	respReqs := getRecorded("responses")
	if len(respReqs) != 3 {
		t.Fatalf("responses requests = %d, want 3", len(respReqs))
	}
	type rawRespPayload struct {
		Instructions string            `json:"instructions"`
		Input        []json.RawMessage `json:"input"`
	}
	var rp1, rp2, rp3 rawRespPayload
	for i, dst := range []*rawRespPayload{&rp1, &rp2, &rp3} {
		if err := json.Unmarshal(respReqs[i].Body, dst); err != nil {
			t.Fatalf("unmarshal responses[%d]: %v", i, err)
		}
		if dst.Instructions != "" {
			t.Fatalf("responses[%d] top-level instructions must be empty, got %q", i, dst.Instructions)
		}
	}
	decodeRespItemText := func(raw json.RawMessage) string {
		var it struct {
			Role    string `json:"role"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		_ = json.Unmarshal(raw, &it)
		var out []string
		for _, c := range it.Content {
			out = append(out, c.Text)
		}
		return strings.Join(out, "\n")
	}
	if !strings.Contains(string(rp1.Input[0]), `"role":"developer"`) || !strings.Contains(decodeRespItemText(rp1.Input[0]), "Always verify invariants.") {
		t.Fatalf("responses Turn 1 input[0] missing developer opening block / repo AGENTS.md: %s", string(rp1.Input[0]))
	}
	if !strings.Contains(decodeRespItemText(rp1.Input[len(rp1.Input)-1]), "中文报告") {
		t.Fatalf("responses Turn 1 failed GB18030 decoding: %s", decodeRespItemText(rp1.Input[len(rp1.Input)-1]))
	}
	t2UserText := decodeRespItemText(rp2.Input[len(rp2.Input)-1])
	if !strings.Contains(t2UserText, `reused="true"`) || !strings.Contains(t2UserText, `brief="Log, 2 lines`) || !strings.Contains(t2UserText, `cache`+string(filepath.Separator)+`attachment`) {
		t.Fatalf("responses Turn 2 did not deduplicate same-hash attachment with path+brief: %s", t2UserText)
	}
	// Exact byte-for-byte prefix match: rp3.Input[0..len(rp2.Input)-1] == rp2.Input[0..len(rp2.Input)-1]!
	if len(rp3.Input) <= len(rp2.Input) {
		t.Fatalf("expected Turn 3 input longer than Turn 2: %d vs %d", len(rp3.Input), len(rp2.Input))
	}
	for i := range rp2.Input {
		if !bytes.Equal(rp2.Input[i], rp3.Input[i]) {
			t.Fatalf("Responses prefix diverged at input[%d]:\nTurn2=%s\nTurn3=%s", i, string(rp2.Input[i]), string(rp3.Input[i]))
		}
	}
	t3UpdateText := decodeRespItemText(rp3.Input[len(rp3.Input)-2])
	if !strings.Contains(t3UpdateText, "<prompt_update>") || !strings.Contains(t3UpdateText, "project rule v2 updated") {
		t.Fatalf("Responses Turn 3 missing tail developer <prompt_update>: %s", t3UpdateText)
	}

	// 2. Chat Completions (DeepSeek thinking): messages[0] system byte-identical, reasoning_content preserved, no consecutive user roles.
	setProjectRule("chat rule v1")
	chatSess, err := bundle.Session.Create(ctx, service.CreateSessionReq{
		Title:     "ChatE2E",
		ProjectID: projDTO.ID,
		ModelID:   "api:p41-chat",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, txt := range []string{"chat turn 1", "chat turn 2"} {
		if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: chatSess.Catalog.SessionID, Text: txt}); err != nil || !ack.Accepted {
			t.Fatalf("Chat send %q: (%+v, %v)", txt, ack, err)
		}
		waitTurnCount(chatSess.Catalog.SessionID, uint32(len(getRecorded("chat"))))
	}
	setProjectRule("chat rule v2")
	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: chatSess.Catalog.SessionID, Text: "chat turn 3"}); err != nil || !ack.Accepted {
		t.Fatalf("Chat Turn 3: (%+v, %v)", ack, err)
	}
	waitTurnCount(chatSess.Catalog.SessionID, 3)

	chatReqs := getRecorded("chat")
	if len(chatReqs) != 3 {
		t.Fatalf("chat requests = %d, want 3", len(chatReqs))
	}
	type chatPayload struct {
		Messages []struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"messages"`
	}
	var cp1, cp3 chatPayload
	_ = json.Unmarshal(chatReqs[0].Body, &cp1)
	_ = json.Unmarshal(chatReqs[2].Body, &cp3)
	if cp1.Messages[0].Role != "system" || cp1.Messages[0].Content != cp3.Messages[0].Content {
		t.Fatalf("Chat messages[0] system prefix mutated across mid-session rule edit")
	}
	if cp3.Messages[2].Role != "assistant" || cp3.Messages[2].ReasoningContent != "step thought" {
		t.Fatalf("Chat lost historical assistant reasoning_content: %+v", cp3.Messages[2])
	}
	for i := 1; i < len(cp3.Messages); i++ {
		if cp3.Messages[i].Role == "user" && cp3.Messages[i-1].Role == "user" {
			t.Fatalf("Chat emitted consecutive user messages at %d: %+v", i, cp3.Messages)
		}
	}
	if !strings.Contains(cp3.Messages[len(cp3.Messages)-1].Content, "<prompt_update>") || !strings.Contains(cp3.Messages[len(cp3.Messages)-1].Content, "chat rule v2") {
		t.Fatalf("Chat Turn 3 tail user missing folded <prompt_update>: %+v", cp3.Messages[len(cp3.Messages)-1])
	}

	// 3. Google Gemini: systemInstruction byte-identical across rule edit, update only in tail contents.
	setProjectRule("gem rule v1")
	gemSess, err := bundle.Session.Create(ctx, service.CreateSessionReq{
		Title:     "GemE2E",
		ProjectID: projDTO.ID,
		ModelID:   "api:p41-gem",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: gemSess.Catalog.SessionID, Text: "gem turn 1"}); err != nil || !ack.Accepted {
		t.Fatalf("Gem Turn 1: (%+v, %v)", ack, err)
	}
	waitTurnCount(gemSess.Catalog.SessionID, 1)
	setProjectRule("gem rule v2")
	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: gemSess.Catalog.SessionID, Text: "gem turn 2"}); err != nil || !ack.Accepted {
		t.Fatalf("Gem Turn 2: (%+v, %v)", ack, err)
	}
	waitTurnCount(gemSess.Catalog.SessionID, 2)

	gemReqs := getRecorded("gemini")
	if len(gemReqs) != 2 {
		t.Fatalf("gemini requests = %d, want 2", len(gemReqs))
	}
	type gemPayload struct {
		SystemInstruction json.RawMessage   `json:"systemInstruction"`
		Contents          []json.RawMessage `json:"contents"`
	}
	var gp1, gp2 gemPayload
	_ = json.Unmarshal(gemReqs[0].Body, &gp1)
	_ = json.Unmarshal(gemReqs[1].Body, &gp2)
	if !bytes.Equal(gp1.SystemInstruction, gp2.SystemInstruction) {
		t.Fatalf("Gemini systemInstruction mutated:\nT1=%s\nT2=%s", string(gp1.SystemInstruction), string(gp2.SystemInstruction))
	}
	if !strings.Contains(string(gp2.Contents[len(gp2.Contents)-1]), "gem rule v2") {
		t.Fatalf("Gemini Turn 2 tail contents missing <prompt_update>: %s", string(gp2.Contents[len(gp2.Contents)-1]))
	}

	// 4. xAI Grok: x-grok-conv-id equals SessionID on every turn.
	grokSess, err := bundle.Session.Create(ctx, service.CreateSessionReq{
		Title:     "GrokE2E",
		ProjectID: projDTO.ID,
		ModelID:   "grok:grok-4.7",
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, txt := range []string{"grok 1", "grok 2"} {
		if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: grokSess.Catalog.SessionID, Text: txt}); err != nil || !ack.Accepted {
			t.Fatalf("Grok Turn %d: (%+v, %v)", i+1, ack, err)
		}
		waitTurnCount(grokSess.Catalog.SessionID, uint32(i+1))
	}
	grokReqs := getRecorded("grok")
	if len(grokReqs) != 2 {
		t.Fatalf("grok requests = %d, want 2", len(grokReqs))
	}
	for i, gr := range grokReqs {
		if got := gr.Headers.Get("x-grok-conv-id"); got != grokSess.Catalog.SessionID {
			t.Fatalf("Grok Turn %d x-grok-conv-id = %q, want %q", i+1, got, grokSess.Catalog.SessionID)
		}
	}

	// 5. ACP: Turn 1 session/new, Turn 2 (after rule edit) session/resume + single <prompt_update>, Turn 3 session/resume without resending update.
	setProjectRule("acp rule v1")
	acpSess, err := bundle.Session.Create(ctx, service.CreateSessionReq{
		Title:     "ACPE2E",
		ProjectID: projDTO.ID,
		ModelID:   "acp:fake",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: acpSess.Catalog.SessionID, Text: "acp turn 1"}); err != nil || !ack.Accepted {
		t.Fatalf("ACP Turn 1: (%+v, %v)", ack, err)
	}
	waitTurnCount(acpSess.Catalog.SessionID, 1)

	setProjectRule("acp rule v2")
	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: acpSess.Catalog.SessionID, Text: "acp turn 2"}); err != nil || !ack.Accepted {
		t.Fatalf("ACP Turn 2: (%+v, %v)", ack, err)
	}
	waitTurnCount(acpSess.Catalog.SessionID, 2)

	if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: acpSess.Catalog.SessionID, Text: "acp turn 3"}); err != nil || !ack.Accepted {
		t.Fatalf("ACP Turn 3: (%+v, %v)", ack, err)
	}
	waitTurnCount(acpSess.Catalog.SessionID, 3)

	rawACPLog, err := os.ReadFile(acpLogPath)
	if err != nil {
		t.Fatalf("read acp log: %v", err)
	}
	var newCalls, resumeCalls int
	var prompts [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(rawACPLog)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct {
			Method string   `json:"method"`
			Texts  []string `json:"texts"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		switch row.Method {
		case "session/new":
			newCalls++
		case "session/resume":
			resumeCalls++
		case "session/prompt":
			prompts = append(prompts, row.Texts)
		}
	}
	if newCalls != 1 || resumeCalls != 2 || len(prompts) != 3 {
		t.Fatalf("ACP session lifecycle mismatch: new=%d resume=%d prompts=%d\nlog:\n%s", newCalls, resumeCalls, len(prompts), string(rawACPLog))
	}
	turn2Joined := strings.Join(prompts[1], "\n")
	turn3Joined := strings.Join(prompts[2], "\n")
	if !strings.Contains(turn2Joined, "<prompt_update>") || !strings.Contains(turn2Joined, "acp rule v2") {
		t.Fatalf("ACP Turn 2 missing forwarded <prompt_update>: %q", turn2Joined)
	}
	if strings.Contains(turn3Joined, "<prompt_update>") || strings.Contains(turn3Joined, "acp rule v2") {
		t.Fatalf("ACP Turn 3 must not resend <prompt_update>: %q", turn3Joined)
	}
}

// TestP41RemediationA1ThroughE3 encodes end-to-end adversarial counterexamples for B1, B2, C1, C2, D1, D2, E1, E2, and E3.
// TestP41RemediationA1ThroughE3 端到端固化 P4.1 完整性修复清单中 B1–E3 全部复现反例与回归判据。
func TestP41RemediationA1ThroughE3(t *testing.T) {
	t.Setenv("WITTYCODE_OFFLINE", "1")
	ctx := context.Background()

	type respItem struct {
		Role    string `json:"role"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	type respPayload struct {
		Instructions string     `json:"instructions"`
		Input        []respItem `json:"input"`
	}
	itemText := func(it respItem) string {
		var parts []string
		for _, c := range it.Content {
			parts = append(parts, c.Text)
		}
		return strings.Join(parts, "\n")
	}

	type testHarnessEnv struct {
		dl             *core.DataLocal
		mgr            *session.Manager
		bundle         *service.Bundle
		srv            *httptest.Server
		acpLogPath     string
		failPromptOnce string
		failResumeOnce string
		mu             sync.Mutex
		reqs           map[string][]recordedHTTPReq
		failNextResp   atomic.Bool
		gateMu         sync.Mutex
		gateStarted    chan struct{}
		gateRelease    chan struct{}
	}

	newEnv := func(t *testing.T, existingRoot string) *testHarnessEnv {
		t.Helper()
		env := &testHarnessEnv{
			reqs: make(map[string][]recordedHTTPReq),
		}
		env.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			route := r.URL.Path
			env.mu.Lock()
			env.reqs[route] = append(env.reqs[route], recordedHTTPReq{
				Path:    route,
				Headers: r.Header.Clone(),
				Body:    append([]byte(nil), body...),
			})
			env.mu.Unlock()

			// Optional blocking gate for D1 Steer concurrency tests.
			env.gateMu.Lock()
			started := env.gateStarted
			release := env.gateRelease
			env.gateStarted = nil
			env.gateRelease = nil
			env.gateMu.Unlock()
			if started != nil {
				close(started)
			}
			if release != nil {
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}

			if env.failNextResp.Swap(false) {
				http.Error(w, `{"error":{"message":"injected upstream 500"}}`, http.StatusInternalServerError)
				return
			}

			w.Header().Set("Content-Type", "text/event-stream")
			switch route {
			case "/openai/v1/responses", "/openai32k/v1/responses":
				_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"ok reply\"}\n\n")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\"}}\n\n")
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(env.srv.Close)

		root := existingRoot
		if root == "" {
			root = t.TempDir()
		}
		dl, err := core.NewDataLocal(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := dl.EnsureBaseDirs(); err != nil {
			t.Fatal(err)
		}
		box, err := provider.NewSecretBox(dl.AuthDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { box.Close() })

		httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 10 * time.Second})
		apiCli := api.New(api.Config{
			ModelsFile:  dl.AuthModelsFile(),
			SidecarFile: dl.AuthProvidersFile(),
			HTTP:        httpCli,
			SecretBox:   box,
		})
		if err := apiCli.SaveModels(api.ModelsDocument{
			CustomModels: []api.RawModelRecord{
				{ID: "p41-128k", Model: "gpt-5.4", Provider: "openai", BaseURL: env.srv.URL + "/openai/v1", APIKey: "sk-128", MaxContextLimit: 128_000},
				{ID: "p41-32k", Model: "gpt-mini-32k", Provider: "openai", BaseURL: env.srv.URL + "/openai32k/v1", APIKey: "sk-32", MaxContextLimit: 32_000},
			},
		}); err != nil {
			t.Fatalf("SaveModels: %v", err)
		}

		acpDir := t.TempDir()
		env.acpLogPath = filepath.Join(acpDir, "acp_log.jsonl")
		env.failPromptOnce = filepath.Join(acpDir, "fail_prompt.flag")
		env.failResumeOnce = filepath.Join(acpDir, "fail_resume.flag")
		acpHost := acp.New(acp.Config{
			RemoteSessionFile: dl.CacheACPSessionsFile(),
			Profiles: []acp.Profile{{
				ID:           "fake",
				Name:         "FakeACP",
				ExplicitPath: os.Args[0],
				Args:         []string{"-test.run=^TestP41ACPHelperProcess$"},
				Env: []string{
					"WITTY_P41_ACP_HELPER=1",
					"WITTY_P41_ACP_LOG=" + env.acpLogPath,
					"WITTY_P41_ACP_FAIL_PROMPT_ONCE=" + env.failPromptOnce,
					"WITTY_P41_ACP_FAIL_RESUME_ONCE=" + env.failResumeOnce,
				},
				ProtocolVersion: 1,
			}},
		})

		sw := provider.NewSwitcher()
		sw.RegisterStream("api", apiCli)
		sw.RegisterAgent("acp", acpHost)

		mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mgr.Close() })

		bundle, err := service.NewBundle(service.Deps{
			Local:     dl,
			Sessions:  mgr,
			Switcher:  sw,
			SecretBox: box,
			Events:    noopSink{},
			Window:    autoConfirmWindow{},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bundle.Close() })

		env.dl = dl
		env.mgr = mgr
		env.bundle = bundle
		manualRetryFixture(t, bundle)
		return env
	}

	getReqs := func(env *testHarnessEnv, route string) []recordedHTTPReq {
		env.mu.Lock()
		defer env.mu.Unlock()
		cp := make([]recordedHTTPReq, len(env.reqs[route]))
		copy(cp, env.reqs[route])
		return cp
	}

	waitTurn := func(t *testing.T, bundle *service.Bundle, sid string, want uint32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		var last service.SessionDetailDTO
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil {
				last = det
				if det.Catalog.TurnCount >= want && det.Catalog.RunState != "working" {
					return
				}
				if det.Catalog.RunState == "error" && det.PendingTurn != nil {
					t.Fatalf("session %s hit error waiting for turn %d: %q", sid, want, det.PendingTurn.Turn.ErrorText)
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not reach turn %d (state=%q turns=%d)", sid, want, last.Catalog.RunState, last.Catalog.TurnCount)
	}

	waitError := func(t *testing.T, bundle *service.Bundle, sid string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil && det.Catalog.RunState == "error" && det.PendingTurn != nil {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not enter error state with PendingTurn in time", sid)
	}

	setGlobalRule := func(t *testing.T, bundle *service.Bundle, rule string, cleared bool) {
		t.Helper()
		prefs, err := bundle.Settings.RuntimePrefs()
		if err != nil {
			t.Fatal(err)
		}
		prefs.GlobalAgentsMd = rule
		prefs.GlobalAgentsMdCleared = cleared
		if _, err := bundle.Settings.UpdateRuntimePrefs(prefs); err != nil {
			t.Fatal(err)
		}
	}

	// B1: V1 -> V2 -> V3 (>4k reassembly) -> restart Turn 4 -> clear Turn 5 -> Turn 6.
	t.Run("B1_NativeReassemblySupersedesOldUpdatesAndReopen", func(t *testing.T) {
		env := newEnv(t, "")
		setGlobalRule(t, env.bundle, "GLOBAL_V1_MARKER", false)
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "B1", ModelID: "api:p41-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		// Turn 1: V1
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "b1 turn 1"}); err != nil || !ack.Accepted {
			t.Fatalf("B1 Turn 1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)

		// Turn 2: V2 incremental update
		setGlobalRule(t, env.bundle, "GLOBAL_V2_MARKER", false)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "b1 turn 2"}); err != nil || !ack.Accepted {
			t.Fatalf("B1 Turn 2: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 2)

		// Turn 3: V3 (>4096 tokens -> triggers full reassembly)
		v3Rule := strings.Repeat("GLOBAL_V3_LONG_RULE_LINE_0123456789\n", 600) + "\nFINAL_V3_TAIL_RULE"
		setGlobalRule(t, env.bundle, v3Rule, false)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "b1 turn 3"}); err != nil || !ack.Accepted {
			t.Fatalf("B1 Turn 3: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 3)

		// Verify Turn 2 and Turn 3 wire payloads.
		reqs := getReqs(env, "/openai/v1/responses")
		if len(reqs) != 3 {
			t.Fatalf("B1 expected 3 requests before reopen, got %d", len(reqs))
		}
		var p2, p3 respPayload
		_ = json.Unmarshal(reqs[1].Body, &p2)
		_ = json.Unmarshal(reqs[2].Body, &p3)

		v2CountT2 := 0
		for _, it := range p2.Input[1:] {
			if strings.Contains(itemText(it), "GLOBAL_V2_MARKER") {
				v2CountT2++
			}
		}
		if v2CountT2 != 1 {
			t.Fatalf("B1 Turn 2 expected exactly 1 GLOBAL_V2_MARKER update, got %d", v2CountT2)
		}
		if !strings.Contains(itemText(p3.Input[0]), "FINAL_V3_TAIL_RULE") {
			t.Fatalf("B1 Turn 3 input[0] missing reassembled V3 opening block")
		}
		today := time.Now().Format("2006-12-27"[:0] + "2006-01-02")
		if strings.Contains(itemText(p3.Input[0]), today) {
			t.Fatalf("B1 Turn 3 input[0] must stay date-free for KV prefix stability")
		}
		sawDateT3 := false
		for i := 1; i < len(p3.Input); i++ {
			txt := itemText(p3.Input[i])
			if strings.Contains(txt, "GLOBAL_V2_MARKER") {
				t.Fatalf("B1 Turn 3 leaked superseded V2 update at input[%d]: %q", i, txt)
			}
			if strings.Contains(txt, "Current local date: "+today) {
				sawDateT3 = true
			}
		}
		if !sawDateT3 {
			t.Fatalf("B1 Turn 3 missing active local date %s after reassembly", today)
		}

		// Close & reopen on same DataRoot to prove OpeningAbsorbedContextLen survives restart!
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()
		env2 := newEnv(t, root)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "b1 turn 4 reopened"}); err != nil || !ack.Accepted {
			t.Fatalf("B1 Turn 4: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 4)

		// Turn 5: clear global rule -> cleared="true" once; Turn 6: does not revert to V3 or resend cleared.
		setGlobalRule(t, env2.bundle, "", true)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "b1 turn 5 cleared"}); err != nil || !ack.Accepted {
			t.Fatalf("B1 Turn 5: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 5)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "b1 turn 6 post-clear"}); err != nil || !ack.Accepted {
			t.Fatalf("B1 Turn 6: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 6)

		reqs2 := getReqs(env2, "/openai/v1/responses")
		if len(reqs2) != 3 {
			t.Fatalf("B1 expected 3 post-reopen requests, got %d", len(reqs2))
		}
		var p4, p5, p6 respPayload
		_ = json.Unmarshal(reqs2[0].Body, &p4)
		_ = json.Unmarshal(reqs2[1].Body, &p5)
		_ = json.Unmarshal(reqs2[2].Body, &p6)
		if !strings.Contains(itemText(p4.Input[0]), "FINAL_V3_TAIL_RULE") {
			t.Fatalf("B1 Turn 4 after reopen lost V3 opening block")
		}
		sawDateT4 := false
		for i := 1; i < len(p4.Input); i++ {
			txt := itemText(p4.Input[i])
			if strings.Contains(txt, "GLOBAL_V2_MARKER") {
				t.Fatalf("B1 Turn 4 after reopen resurrected superseded V2 update at input[%d]", i)
			}
			if strings.Contains(txt, "Current local date: "+today) {
				sawDateT4 = true
			}
		}
		if !sawDateT4 {
			t.Fatalf("B1 Turn 4 after reopen lost active local date %s", today)
		}
		t5Tail := itemText(p5.Input[len(p5.Input)-2])
		if !strings.Contains(t5Tail, `cleared="true"`) {
			t.Fatalf("B1 Turn 5 missing cleared global_rules update: %q", t5Tail)
		}
		// Turn 6 tail before user message must NOT be another cleared update.
		if strings.Contains(itemText(p6.Input[len(p6.Input)-2]), `cleared="true"`) {
			t.Fatalf("B1 Turn 6 duplicated cleared update")
		}
		// Verify verbatim current_context.jsonl retained original turns 1..6.
		sObj, err := env2.mgr.Open(ctx, core.SessionID(sid))
		if err != nil {
			t.Fatal(err)
		}
		ctxMsgs, err := sObj.Capsule().Messages()
		if err != nil {
			t.Fatal(err)
		}
		foundT1 := false
		for _, m := range ctxMsgs {
			for _, p := range m.Parts {
				if strings.Contains(p.Text, "b1 turn 1") {
					foundT1 = true
				}
			}
		}
		if !foundT1 {
			t.Fatalf("B1 current_context.jsonl lost original Turn 1 user message")
		}
	})

	// B2: ACP empty opening block -> add Global -> Turn 3 no repeat -> clear -> failed Turn 5 Retry -> resume-failure fallback to session/new.
	t.Run("B2_ACPEmptyOpeningIncrementalClearRetryAndResumeFallback", func(t *testing.T) {
		env := newEnv(t, "")
		prefs, _ := env.bundle.Settings.RuntimePrefs()
		prefs.AnswerLanguage = "auto"
		prefs.ThinkingLanguage = "auto"
		prefs.PersonaMd = ""
		prefs.GlobalAgentsMd = ""
		prefs.GlobalAgentsMdCleared = true
		prefs.ProjectAgentsMd = nil
		_, _ = env.bundle.Settings.UpdateRuntimePrefs(prefs)

		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "B2", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		// Turn 1: empty opening block -> session/new, Initialized=true persisted.
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "acp t1"}); err != nil || !ack.Accepted {
			t.Fatalf("B2 Turn 1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)

		// Turn 2: add global rule -> session/resume + single <prompt_update> before user prompt.
		setGlobalRule(t, env.bundle, "ACP_GLOBAL_RULE_V1", false)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "acp t2"}); err != nil || !ack.Accepted {
			t.Fatalf("B2 Turn 2: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 2)

		// Turn 3: no rule change -> session/resume, no update resent.
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "acp t3"}); err != nil || !ack.Accepted {
			t.Fatalf("B2 Turn 3: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 3)

		// Turn 4: clear global rule -> session/resume + cleared="true" once.
		setGlobalRule(t, env.bundle, "", true)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "acp t4"}); err != nil || !ack.Accepted {
			t.Fatalf("B2 Turn 4: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 4)

		// Turn 5: add rule + inject prompt failure -> Retry must STILL deliver pending update.
		setGlobalRule(t, env.bundle, "ACP_GLOBAL_RULE_RETRY", false)
		_ = os.WriteFile(env.failPromptOnce, []byte("1"), 0o600)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "acp t5"}); err != nil || !ack.Accepted {
			t.Fatalf("B2 Turn 5 initial: (%+v, %v)", ack, err)
		}
		waitError(t, env.bundle, sid)
		if ack, err := env.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID: pendingID(t, env.bundle, sid),
			SessionID:     sid,
		}); err != nil || !ack.Accepted {
			t.Fatalf("B2 Turn 5 retry: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 5)

		// Turn 6: inject session/resume failure -> fallback to session/new with history preamble containing Developer updates!
		_ = os.WriteFile(env.failResumeOnce, []byte("1"), 0o600)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "acp t6 fallback"}); err != nil || !ack.Accepted {
			t.Fatalf("B2 Turn 6: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 6)

		rawLog, err := os.ReadFile(env.acpLogPath)
		if err != nil {
			t.Fatal(err)
		}
		type acpLogRow struct {
			Method string   `json:"method"`
			Failed bool     `json:"failed"`
			Texts  []string `json:"texts"`
		}
		var newCalls, resumeOK, resumeFail int
		var okPrompts [][]string
		for _, line := range strings.Split(strings.TrimSpace(string(rawLog)), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var r acpLogRow
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				continue
			}
			switch r.Method {
			case "session/new":
				newCalls++
			case "session/resume":
				if r.Failed {
					resumeFail++
				} else {
					resumeOK++
				}
			case "session/prompt":
				if !r.Failed {
					okPrompts = append(okPrompts, r.Texts)
				}
			}
		}
		if newCalls != 2 || resumeFail != 1 || resumeOK < 4 || len(okPrompts) != 6 {
			t.Fatalf("B2 ACP lifecycle mismatch: new=%d resumeOK=%d resumeFail=%d okPrompts=%d\nlog:\n%s", newCalls, resumeOK, resumeFail, len(okPrompts), string(rawLog))
		}
		// Turn 2: rule before user prompt, exactly once.
		t2Joined := strings.Join(okPrompts[1], "\n")
		if strings.Count(t2Joined, "ACP_GLOBAL_RULE_V1") != 1 || strings.Index(t2Joined, "ACP_GLOBAL_RULE_V1") > strings.Index(t2Joined, "acp t2") {
			t.Fatalf("B2 Turn 2 update order/count wrong: %q", t2Joined)
		}
		// Turn 3: not repeated.
		t3Joined := strings.Join(okPrompts[2], "\n")
		if strings.Contains(t3Joined, "<prompt_update>") || strings.Contains(t3Joined, "ACP_GLOBAL_RULE_V1") {
			t.Fatalf("B2 Turn 3 repeated update: %q", t3Joined)
		}
		// Turn 4: cleared="true" once.
		t4Joined := strings.Join(okPrompts[3], "\n")
		if strings.Count(t4Joined, `cleared="true"`) != 1 {
			t.Fatalf("B2 Turn 4 missing cleared tag: %q", t4Joined)
		}
		// Turn 5 (retried): delivered pending update.
		t5Joined := strings.Join(okPrompts[4], "\n")
		if !strings.Contains(t5Joined, "ACP_GLOBAL_RULE_RETRY") {
			t.Fatalf("B2 Turn 5 retry dropped pending ACP_GLOBAL_RULE_RETRY: %q", t5Joined)
		}
		// Turn 6 (session/resume failed -> session/new fallback): full preamble includes Developer update from Turn 5!
		t6Joined := strings.Join(okPrompts[5], "\n")
		if !strings.Contains(t6Joined, "ACP_GLOBAL_RULE_RETRY") || !strings.Contains(t6Joined, "acp t6 fallback") {
			t.Fatalf("B2 Turn 6 fallback session/new missing history preamble or prompt: %q", t6Joined)
		}
	})

	// C1: Two 8,388,609-byte logs & two 411,255-byte extracted XLSX texts differing by 1 middle byte/row + unwritable cache error.
	t.Run("C1_Full8MBAnd411KBContentIdentityAndUnwritableCache", func(t *testing.T) {
		env := newEnv(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "C1", ModelID: "api:p41-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		makeBigLog := func(mid byte) []byte {
			const total = 8_388_609
			buf := bytes.Repeat([]byte("A"), total)
			copy(buf[0:], "LOG_HEAD_LINE\n")
			buf[total/2] = mid
			tail := "\nEND_TAIL_MARKER_999"
			copy(buf[total-len(tail):], tail)
			return buf
		}
		log1 := makeBigLog('X')
		log2 := makeBigLog('Y')

		compactOff := false
		for i, raw := range [][]byte{log1, log2} {
			sum := sha256.Sum256(raw)
			if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
				SessionID:   sid,
				Text:        fmt.Sprintf("check log %d", i+1),
				CompactAuto: &compactOff,
				Attachments: []service.AttachmentDTO{{
					Name:      "big.log",
					RawBase64: base64.StdEncoding.EncodeToString(raw),
					OrigBytes: len(raw),
					SHA256:    hex.EncodeToString(sum[:]),
				}},
			}); err != nil || !ack.Accepted {
				t.Fatalf("C1 log %d send: (%+v, %v)", i+1, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(i+1))
		}

		// Two 411,255-byte extracted XLSX texts differing only by 1 middle row.
		makeXlsxText := func(midRow string) string {
			head := strings.Repeat("r,1,2,3\n", 25_000)
			tail := strings.Repeat("z,9,8,7\n", 25_000) + "\nXLSX_TAIL_ROW"
			padLen := 411_255 - len(head) - len(midRow) - len(tail)
			if padLen < 0 {
				padLen = 0
			}
			return head + midRow + strings.Repeat("p", padLen) + tail
		}
		x1 := makeXlsxText("\nROW_MID_ALPHA\n")
		x2 := makeXlsxText("\nROW_MID_BETA!\n")
		for i, txt := range []string{x1, x2} {
			sum := sha256.Sum256([]byte(txt))
			if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
				SessionID:   sid,
				Text:        fmt.Sprintf("check xlsx %d", i+1),
				CompactAuto: &compactOff,
				Attachments: []service.AttachmentDTO{{
					Name:        "sheet.xlsx",
					TextContent: txt,
					OrigBytes:   len(txt),
					SHA256:      hex.EncodeToString(sum[:]),
				}},
			}); err != nil || !ack.Accepted {
				t.Fatalf("C1 xlsx %d send: (%+v, %v)", i+1, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(i+3))
		}

		reqs := getReqs(env, "/openai/v1/responses")
		if len(reqs) != 4 {
			t.Fatalf("C1 expected 4 requests, got %d", len(reqs))
		}
		for i, req := range reqs {
			var p respPayload
			_ = json.Unmarshal(req.Body, &p)
			lastTxt := itemText(p.Input[len(p.Input)-1])
			wantID := fmt.Sprintf(`id="%d"`, i+1)
			if !strings.Contains(lastTxt, wantID) || strings.Contains(lastTxt, `reused="true"`) {
				t.Fatalf("C1 Turn %d expected distinct %s without reuse, got snippet: %.240s", i+1, wantID, lastTxt)
			}
			if i < 2 && !strings.Contains(lastTxt, "END_TAIL_MARKER_999") {
				t.Fatalf("C1 Turn %d model slice lost tail line END_TAIL_MARKER_999", i+1)
			}
			if i >= 2 && !strings.Contains(lastTxt, "XLSX_TAIL_ROW") {
				t.Fatalf("C1 Turn %d model slice lost tail line XLSX_TAIL_ROW", i+1)
			}
		}
		// Verify full cache files preserve exact middle differences!
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdr, _ := sObj.Header()
		if hdr.PromptState == nil || len(hdr.PromptState.SeenAttachments) != 4 || hdr.PromptState.NextFileID != 5 {
			t.Fatalf("C1 expected 4 distinct SeenAttachments (NextFileID=5), got %+v", hdr.PromptState)
		}
		foundMidX, foundMidY, foundAlpha, foundBeta := false, false, false, false
		for _, sa := range hdr.PromptState.SeenAttachments {
			rawCache, err := os.ReadFile(sa.Path)
			if err != nil {
				t.Fatalf("C1 cache file %q unreadable: %v", sa.Path, err)
			}
			if len(rawCache) == 8_388_609 && rawCache[len(rawCache)/2] == 'X' {
				foundMidX = true
			}
			if len(rawCache) == 8_388_609 && rawCache[len(rawCache)/2] == 'Y' {
				foundMidY = true
			}
			if bytes.Contains(rawCache, []byte("ROW_MID_ALPHA")) {
				foundAlpha = true
			}
			if bytes.Contains(rawCache, []byte("ROW_MID_BETA!")) {
				foundBeta = true
			}
		}
		if !foundMidX || !foundMidY || !foundAlpha || !foundBeta {
			t.Fatalf("C1 full cache verification failed: midX=%v midY=%v alpha=%v beta=%v", foundMidX, foundMidY, foundAlpha, foundBeta)
		}

		// Unwritable cache/attachment must propagate error honestly from Session.Send.
		envBad := newEnv(t, "")
		_ = os.RemoveAll(envBad.dl.CacheAttachmentDir())
		_ = os.WriteFile(envBad.dl.CacheAttachmentDir(), []byte("file-blocking-dir"), 0o600)
		badSess, _ := envBad.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "C1Bad", ModelID: "api:p41-128k"})
		if _, err := envBad.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: badSess.Catalog.SessionID,
			Text:      "should fail cache write",
			Attachments: []service.AttachmentDTO{{
				Name:      "note.txt",
				RawBase64: base64.StdEncoding.EncodeToString([]byte("hello")),
				OrigBytes: 5,
			}},
		}); err == nil {
			t.Fatalf("C1 expected Session.Send error when cache/attachment is unwritable")
		}
	})

	// C2: Tool-less native session uploads file -> 4 turns -> Compact -> re-attaches same file -> reuses id="1" AND resends full body!
	t.Run("C2_CompactedAttachmentResendsBodyWhenToolless", func(t *testing.T) {
		env := newEnv(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "C2", ModelID: "api:p41-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID
		docBytes := []byte("header\nCOMPACT_SURVIVE_MIDDLE_TOKEN_99\nfooter")
		att := service.AttachmentDTO{
			Name:      "notes.txt",
			RawBase64: base64.StdEncoding.EncodeToString(docBytes),
			OrigBytes: len(docBytes),
		}

		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "c2 t1", Attachments: []service.AttachmentDTO{att}}); err != nil || !ack.Accepted {
			t.Fatalf("C2 Turn 1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)
		for i := 2; i <= 5; i++ {
			if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: fmt.Sprintf("c2 filler turn %d %s", i, strings.Repeat("x", 120))}); err != nil || !ack.Accepted {
				t.Fatalf("C2 Turn %d: (%+v, %v)", i, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(i))
		}

		compRes, err := env.bundle.Session.Compact(ctx, service.CompactSessionReq{SessionID: sid})
		if err != nil || !compRes.Compacted {
			t.Fatalf("C2 Compact: (%+v, %v)", compRes, err)
		}

		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "c2 reattach after compact", Attachments: []service.AttachmentDTO{att}}); err != nil || !ack.Accepted {
			t.Fatalf("C2 Turn 6: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 6)

		reqs := getReqs(env, "/openai/v1/responses")
		var lastP respPayload
		_ = json.Unmarshal(reqs[len(reqs)-1].Body, &lastP)
		lastUserTxt := itemText(lastP.Input[len(lastP.Input)-1])
		if !strings.Contains(lastUserTxt, `id="1"`) || strings.Contains(lastUserTxt, `reused="true"`) || !strings.Contains(lastUserTxt, "COMPACT_SURVIVE_MIDDLE_TOKEN_99") {
			t.Fatalf("C2 compacted tool-less session must reuse id=1 AND resend inline body, got:\n%s", lastUserTxt)
		}
	})

	// D1: Queued Steers A, B, A while Turn 1 paused -> sequential IDs 1, 2, 1 (reused), NextFileID=3 + Cancel isolation.
	t.Run("D1_QueuedSteersSequentialIDsAndCancelIsolation", func(t *testing.T) {
		env := newEnv(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "D1", ModelID: "api:p41-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		started := make(chan struct{})
		release := make(chan struct{})
		finish := sync.OnceFunc(func() { close(release) })
		defer finish()
		env.gateMu.Lock()
		env.gateStarted = started
		env.gateRelease = release
		env.gateMu.Unlock()

		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d1 turn 1"}); err != nil || !ack.Accepted {
			t.Fatalf("D1 Turn 1: (%+v, %v)", ack, err)
		}
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("D1 Turn 1 never reached upstream")
		}

		attA := service.AttachmentDTO{Name: "a.txt", RawBase64: base64.StdEncoding.EncodeToString([]byte("BODY_ALPHA")), OrigBytes: 10}
		attB := service.AttachmentDTO{Name: "b.txt", RawBase64: base64.StdEncoding.EncodeToString([]byte("BODY_BETA!")), OrigBytes: 10}
		for idx, pair := range []struct {
			id  string
			att service.AttachmentDTO
		}{
			{"steer-a1", attA},
			{"steer-b1", attB},
			{"steer-a2", attA},
		} {
			ack, sErr := env.bundle.Session.Steer(ctx, service.SendTurnReq{
				SessionID:       sid,
				ClientMessageID: pair.id,
				Text:            fmt.Sprintf("steer %d", idx+1),
				Attachments:     []service.AttachmentDTO{pair.att},
			})
			if sErr != nil || !ack.Accepted {
				t.Fatalf("D1 Steer %s: (%+v, %v)", pair.id, ack, sErr)
			}
		}
		finish()
		waitTurn(t, env.bundle, sid, 4)

		reqs := getReqs(env, "/openai/v1/responses")
		if len(reqs) != 4 {
			t.Fatalf("D1 expected 4 requests, got %d", len(reqs))
		}
		var pA1, pB1, pA2 respPayload
		_ = json.Unmarshal(reqs[1].Body, &pA1)
		_ = json.Unmarshal(reqs[2].Body, &pB1)
		_ = json.Unmarshal(reqs[3].Body, &pA2)
		txtA1 := itemText(pA1.Input[len(pA1.Input)-1])
		txtB1 := itemText(pB1.Input[len(pB1.Input)-1])
		txtA2 := itemText(pA2.Input[len(pA2.Input)-1])
		if !strings.Contains(txtA1, `id="1"`) || !strings.Contains(txtA1, "BODY_ALPHA") || strings.Contains(txtA1, `reused="true"`) {
			t.Fatalf("D1 Steer A1 mismatch:\n%s", txtA1)
		}
		if !strings.Contains(txtB1, `id="2"`) || !strings.Contains(txtB1, "BODY_BETA!") || strings.Contains(txtB1, `reused="true"`) {
			t.Fatalf("D1 Steer B1 mismatch:\n%s", txtB1)
		}
		if !strings.Contains(txtA2, `id="1"`) || !strings.Contains(txtA2, `reused="true"`) {
			t.Fatalf("D1 Steer A2 must reuse id=1:\n%s", txtA2)
		}
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdr, _ := sObj.Header()
		if hdr.PromptState == nil || hdr.PromptState.NextFileID != 3 || len(hdr.PromptState.SeenAttachments) != 2 {
			t.Fatalf("D1 PromptState expected NextFileID=3 len=2, got %+v", hdr.PromptState)
		}

		// Cancel isolation: cancelled queued steer with attachment C must NOT consume an ID or pollute SeenAttachments.
		started2 := make(chan struct{})
		release2 := make(chan struct{})
		finish2 := sync.OnceFunc(func() { close(release2) })
		defer finish2()
		env.gateMu.Lock()
		env.gateStarted = started2
		env.gateRelease = release2
		env.gateMu.Unlock()
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d1 turn 5 to cancel"}); err != nil || !ack.Accepted {
			t.Fatalf("D1 Turn 5: (%+v, %v)", ack, err)
		}
		select {
		case <-started2:
		case <-time.After(5 * time.Second):
			t.Fatal("cancel turn never started")
		}
		attC := service.AttachmentDTO{Name: "c.txt", RawBase64: base64.StdEncoding.EncodeToString([]byte("BODY_CANCELLED")), OrigBytes: 14}
		_, _ = env.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID:       sid,
			ClientMessageID: "steer-c-cancel",
			Text:            "cancelled steer",
			Attachments:     []service.AttachmentDTO{attC},
		})
		cancelRes, err := env.bundle.Session.Cancel(ctx, sid, []string{"steer-c-cancel"})
		finish2()
		if err != nil || len(cancelRes.UnsentSteerIDs) != 1 || cancelRes.UnsentSteerIDs[0] != "steer-c-cancel" {
			t.Fatalf("D1 Cancel expected UnsentSteerIDs=[steer-c-cancel], got (%+v, %v)", cancelRes, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for sObj.State() != session.StateIdle {
			if time.Now().After(deadline) {
				t.Fatal("cancel turn did not stop")
			}
			time.Sleep(time.Millisecond)
		}
		hdrAfterCancel, _ := sObj.Header()
		if hdrAfterCancel.PromptState.NextFileID != 3 || len(hdrAfterCancel.PromptState.SeenAttachments) != 2 {
			t.Fatalf("D1 cancelled steer polluted PromptState: %+v", hdrAfterCancel.PromptState)
		}
	})

	// D2: Retry with attachment across restart, StripAttachments=true exclusion, and failed turn followed by fresh Send sink.
	t.Run("D2_RetryPreservesAndStripsAttachmentStateAcrossRestart", func(t *testing.T) {
		env := newEnv(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "D2", ModelID: "api:p41-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID
		att1 := service.AttachmentDTO{Name: "retry.txt", RawBase64: base64.StdEncoding.EncodeToString([]byte("RETRY_DOC_1")), OrigBytes: 11}

		env.failNextResp.Store(true)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d2 t1", Attachments: []service.AttachmentDTO{att1}}); err != nil || !ack.Accepted {
			t.Fatalf("D2 Turn 1: (%+v, %v)", ack, err)
		}
		waitError(t, env.bundle, sid)

		// Restart on same DataRoot before Retry!
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()
		env2 := newEnv(t, root)

		if ack, err := env2.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID:    pendingID(t, env2.bundle, sid),
			SessionID:        sid,
			StripAttachments: false,
		}); err != nil || !ack.Accepted {
			t.Fatalf("D2 Retry after restart: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 1)

		sObj, _ := env2.mgr.Open(ctx, core.SessionID(sid))
		hdr1, _ := sObj.Header()
		if hdr1.PromptState == nil || len(hdr1.PromptState.SeenAttachments) != 1 || hdr1.PromptState.NextFileID != 2 {
			t.Fatalf("D2 Retry lost SeenAttachments: %+v", hdr1.PromptState)
		}
		hotPath, _ := env2.dl.SessionHotCache(core.SessionID(sid))
		if _, err := os.Stat(hotPath); !os.IsNotExist(err) {
			t.Fatalf("D2 hot_cache.json should be cleared after successful Retry")
		}

		// Turn 2 re-attaching att1 must get id="1" reused="true"!
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d2 t2 repeat", Attachments: []service.AttachmentDTO{att1}}); err != nil || !ack.Accepted {
			t.Fatalf("D2 Turn 2: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 2)
		reqs2 := getReqs(env2, "/openai/v1/responses")
		var pT2 respPayload
		_ = json.Unmarshal(reqs2[1].Body, &pT2)
		if !strings.Contains(itemText(pT2.Input[len(pT2.Input)-1]), `reused="true"`) {
			t.Fatalf("D2 Turn 2 did not reuse att1 after Retry:\n%s", itemText(pT2.Input[len(pT2.Input)-1]))
		}

		// StripAttachments=true: fail Turn 3 with att2, retry stripped -> att2 excluded while att1 preserved.
		att2 := service.AttachmentDTO{Name: "strip.txt", RawBase64: base64.StdEncoding.EncodeToString([]byte("STRIP_ME_DOC")), OrigBytes: 12}
		env2.failNextResp.Store(true)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d2 t3 strip", Attachments: []service.AttachmentDTO{att2}}); err != nil || !ack.Accepted {
			t.Fatalf("D2 Turn 3: (%+v, %v)", ack, err)
		}
		waitError(t, env2.bundle, sid)
		if ack, err := env2.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID:    pendingID(t, env2.bundle, sid),
			SessionID:        sid,
			StripAttachments: true,
		}); err != nil || !ack.Accepted {
			t.Fatalf("D2 Retry StripAttachments: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 3)
		hdr3, _ := sObj.Header()
		if len(hdr3.PromptState.SeenAttachments) != 1 {
			t.Fatalf("D2 StripAttachments must not register stripped att2, got %+v", hdr3.PromptState.SeenAttachments)
		}

		// Failed turn followed directly by fresh Send re-attaching att3 -> sinks att3 into SeenAttachments and reuses cleanly.
		att3 := service.AttachmentDTO{Name: "sink.txt", RawBase64: base64.StdEncoding.EncodeToString([]byte("SINK_DOC_3")), OrigBytes: 10}
		env2.failNextResp.Store(true)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d2 t4 fail", Attachments: []service.AttachmentDTO{att3}}); err != nil || !ack.Accepted {
			t.Fatalf("D2 Turn 4: (%+v, %v)", ack, err)
		}
		waitError(t, env2.bundle, sid)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d2 t5 fresh", Attachments: []service.AttachmentDTO{att3}}); err != nil || !ack.Accepted {
			t.Fatalf("D2 Turn 5: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 5)
		hdr5, _ := sObj.Header()
		if len(hdr5.PromptState.SeenAttachments) != 2 {
			t.Fatalf("D2 failed-turn sink expected 2 SeenAttachments, got %+v", hdr5.PromptState.SeenAttachments)
		}
		reqsAll := getReqs(env2, "/openai/v1/responses")
		var pT5 respPayload
		_ = json.Unmarshal(reqsAll[len(reqsAll)-1].Body, &pT5)
		if !strings.Contains(itemText(pT5.Input[len(pT5.Input)-1]), `reused="true"`) {
			t.Fatalf("D2 Turn 5 after sinking Turn 4 expected reuse tag:\n%s", itemText(pT5.Input[len(pT5.Input)-1]))
		}
	})

	// E1: Custom 32k context window persisted on Create -> Send without ModelID prechecks against 27,200 limit with 0 model calls.
	t.Run("E1_Custom32kContextWindowOversizePrecheck", func(t *testing.T) {
		env := newEnv(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "E1", ModelID: "api:p41-32k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID
		cjk20k := strings.Repeat("汉", 20_000)

		ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      cjk20k,
		})
		if err != nil {
			t.Fatalf("E1 Send err: %v", err)
		}
		if ack.Accepted || !ack.NeedsOversizeConfirm || ack.OversizeReason != "tokens" || ack.LimitTokens != 27200 || ack.EstimatedTokens <= 27200 {
			t.Fatalf("E1 expected oversize tokens confirm (limit=27200), got %+v", ack)
		}
		if n := len(getReqs(env, "/openai32k/v1/responses")); n != 0 {
			t.Fatalf("E1 must not invoke model before confirmation, got %d calls", n)
		}

		// Reopen after restart: persisted ContextWindow=32000 must still enforce 27200!
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()
		env2 := newEnv(t, root)
		ack2, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: cjk20k})
		if err != nil || ack2.Accepted || !ack2.NeedsOversizeConfirm || ack2.LimitTokens != 27200 {
			t.Fatalf("E1 after restart expected limit=27200 confirm, got (%+v, %v)", ack2, err)
		}
	})

	// E2: 4 prior turns + model switch + ForceSend=true -> strictly 1 formal model call, 0 compaction calls, CompactionUpTo unchanged.
	t.Run("E2_ForceSendWithModelSwitchSkipsCompaction", func(t *testing.T) {
		env := newEnv(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "E2", ModelID: "api:p41-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID
		for i := 1; i <= 4; i++ {
			if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: fmt.Sprintf("e2 history turn %d", i)}); err != nil || !ack.Accepted {
				t.Fatalf("E2 history turn %d: (%+v, %v)", i, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(i))
		}

		cjk20k := strings.Repeat("汉", 20_000)
		// Without ForceSend: must prompt confirm with 0 calls to 32k model.
		ackConfirm, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			ModelID:   "api:p41-32k",
			Text:      cjk20k,
		})
		if err != nil || ackConfirm.Accepted || !ackConfirm.NeedsOversizeConfirm || ackConfirm.LimitTokens != 27200 {
			t.Fatalf("E2 expected confirm on switch to 32k, got (%+v, %v)", ackConfirm, err)
		}
		if n := len(getReqs(env, "/openai32k/v1/responses")); n != 0 {
			t.Fatalf("E2 pre-confirm must make 0 calls, got %d", n)
		}

		// With ForceSend=true: must execute strictly 1 formal request and 0 summary/compaction requests!
		ackForce, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			ModelID:   "api:p41-32k",
			Text:      cjk20k,
			ForceSend: true,
		})
		if err != nil || !ackForce.Accepted {
			t.Fatalf("E2 ForceSend failed: (%+v, %v)", ackForce, err)
		}
		waitTurn(t, env.bundle, sid, 5)

		if n := len(getReqs(env, "/openai32k/v1/responses")); n != 1 {
			t.Fatalf("E2 ForceSend on model switch must make strictly 1 formal call (0 summary calls), got %d", n)
		}
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdr, _ := sObj.Header()
		if hdr.CompactionUpTo != 0 {
			t.Fatalf("E2 CompactionUpTo must remain 0 after ForceSend, got %d", hdr.CompactionUpTo)
		}
	})

	// E3: ACP exact 163,840-byte boundary, 163,841 & 165,000 byte oversize reason="bytes", Steer check, and ForceSend.
	t.Run("E3_ACPOversizeBytesBoundaryAndForceSend", func(t *testing.T) {
		env := newEnv(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "E3", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		// Exact 163,840 bytes -> accepted without confirmation!
		exactLimit := strings.Repeat("a", harness.ACPSafePromptBytes)
		ackOK, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: exactLimit})
		if err != nil || !ackOK.Accepted || ackOK.NeedsOversizeConfirm {
			t.Fatalf("E3 exact 163,840 bytes should be accepted, got (%+v, %v)", ackOK, err)
		}
		waitTurn(t, env.bundle, sid, 1)

		// Exceed by 1 byte (163,841) and 165,000 bytes -> OversizeReason="bytes" with accurate byte counts!
		for _, nBytes := range []int{harness.ACPSafePromptBytes + 1, 165_000} {
			ackOver, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: strings.Repeat("b", nBytes)})
			if err != nil {
				t.Fatalf("E3 Send %d bytes err: %v", nBytes, err)
			}
			if ackOver.Accepted || !ackOver.NeedsOversizeConfirm || ackOver.OversizeReason != "bytes" || ackOver.EstimatedBytes != nBytes || ackOver.LimitBytes != harness.ACPSafePromptBytes {
				t.Fatalf("E3 %d bytes expected bytes oversize confirm, got %+v", nBytes, ackOver)
			}
		}

		// Steer also reports OversizeReason="bytes" cleanly.
		ackSteer, err := env.bundle.Session.Steer(ctx, service.SendTurnReq{SessionID: sid, Text: strings.Repeat("c", 165_000)})
		if err != nil || ackSteer.Accepted || !ackSteer.NeedsOversizeConfirm || ackSteer.OversizeReason != "bytes" || ackSteer.LimitBytes != harness.ACPSafePromptBytes {
			t.Fatalf("E3 Steer 165,000 bytes expected bytes oversize confirm, got (%+v, %v)", ackSteer, err)
		}

		// ForceSend=true sends cleanly.
		ackForce, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: strings.Repeat("d", 165_000), ForceSend: true})
		if err != nil || !ackForce.Accepted {
			t.Fatalf("E3 ForceSend 165,000 bytes failed: (%+v, %v)", ackForce, err)
		}
		waitTurn(t, env.bundle, sid, 2)
		_ = capsule.PromptState{}
	})
}

type recordingEventSink struct {
	mu     sync.Mutex
	events []core.DataWitty
}

func (s *recordingEventSink) Emit(name string, payload any) {
	if name != service.EventDataWitty {
		return
	}
	if env, ok := payload.(core.DataWitty); ok {
		s.mu.Lock()
		s.events = append(s.events, env)
		s.mu.Unlock()
	}
}

func (s *recordingEventSink) countErrorCode(code string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, ev := range s.events {
		if ev.Kind != core.KindSystemError {
			continue
		}
		raw, _ := json.Marshal(ev.Payload)
		if code == "" || strings.Contains(string(raw), `"code":"`+code+`"`) {
			n++
		}
	}
	return n
}

func (s *recordingEventSink) hasErrorWithClientID(code, clientID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range s.events {
		if ev.Kind != core.KindSystemError {
			continue
		}
		raw, _ := json.Marshal(ev.Payload)
		str := string(raw)
		if strings.Contains(str, `"code":"`+code+`"`) && strings.Contains(str, `"clientMessageId":"`+clientID+`"`) {
			return true
		}
	}
	return false
}

// TestP41SecondReviewR1ThroughS7 encodes all end-to-end P1/P2 counterexamples from docs/p41_fix_recommendations_80a958e.md
// (R3 physical steer cap & single error, R6 window persistence & Fork, R1 compaction re-inlining precheck & queued guard,
// R2 ACP switch & resume-fallback recovery, R4 retry visibility rebuild & missing cache, R5/S2/S4, and S7 ACP developer bytes).
// TestP41SecondReviewR1ThroughS7 端到端固化 80a958e 二次复核文档中的 R1–R6 与 S1–S7 全部反例与回归断言。
func TestP41SecondReviewR1ThroughS7(t *testing.T) {
	t.Setenv("WITTYCODE_OFFLINE", "1")
	ctx := context.Background()

	type respItem struct {
		Role    string `json:"role"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	type respPayload struct {
		Instructions string     `json:"instructions"`
		Input        []respItem `json:"input"`
	}
	itemText := func(it respItem) string {
		var parts []string
		for _, c := range it.Content {
			parts = append(parts, c.Text)
		}
		return strings.Join(parts, "\n")
	}

	type r2Env struct {
		dl             *core.DataLocal
		mgr            *session.Manager
		bundle         *service.Bundle
		srv            *httptest.Server
		sink           *recordingEventSink
		acpLogPath     string
		failPromptOnce string
		failResumeOnce string
		mu             sync.Mutex
		reqs           map[string][]recordedHTTPReq
		failNextResp   atomic.Bool
		gateMu         sync.Mutex
		gateStarted    chan struct{}
		gateRelease    chan struct{}
	}

	newR2Env := func(t *testing.T, existingRoot string) *r2Env {
		t.Helper()
		env := &r2Env{
			reqs: make(map[string][]recordedHTTPReq),
			sink: &recordingEventSink{},
		}
		env.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			route := r.URL.Path
			env.mu.Lock()
			env.reqs[route] = append(env.reqs[route], recordedHTTPReq{
				Path:    route,
				Headers: r.Header.Clone(),
				Body:    append([]byte(nil), body...),
			})
			env.mu.Unlock()

			env.gateMu.Lock()
			started := env.gateStarted
			release := env.gateRelease
			env.gateStarted = nil
			env.gateRelease = nil
			env.gateMu.Unlock()
			if started != nil {
				close(started)
			}
			if release != nil {
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}

			if env.failNextResp.Swap(false) {
				http.Error(w, `{"error":{"message":"injected upstream 500"}}`, http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			switch route {
			case "/m1/v1/responses", "/m2/v1/responses", "/m32k/v1/responses":
				_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"ok reply\"}\n\n")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\"}}\n\n")
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(env.srv.Close)

		root := existingRoot
		if root == "" {
			root = t.TempDir()
		}
		dl, err := core.NewDataLocal(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := dl.EnsureBaseDirs(); err != nil {
			t.Fatal(err)
		}
		box, err := provider.NewSecretBox(dl.AuthDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { box.Close() })

		httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 10 * time.Second})
		apiCli := api.New(api.Config{
			ModelsFile:  dl.AuthModelsFile(),
			SidecarFile: dl.AuthProvidersFile(),
			HTTP:        httpCli,
			SecretBox:   box,
		})
		if err := apiCli.SaveModels(api.ModelsDocument{
			CustomModels: []api.RawModelRecord{
				{ID: "r-m1-128k", Model: "gpt-m1", Provider: "openai", BaseURL: env.srv.URL + "/m1/v1", APIKey: "sk-1", MaxContextLimit: 128_000},
				{ID: "r-m2-128k", Model: "gpt-m2", Provider: "openai", BaseURL: env.srv.URL + "/m2/v1", APIKey: "sk-2", MaxContextLimit: 128_000},
				{ID: "r-m3-32k", Model: "gpt-m3-32k", Provider: "openai", BaseURL: env.srv.URL + "/m32k/v1", APIKey: "sk-3", MaxContextLimit: 32_000},
			},
		}); err != nil {
			t.Fatalf("SaveModels: %v", err)
		}

		acpDir := t.TempDir()
		env.acpLogPath = filepath.Join(acpDir, "acp_log.jsonl")
		env.failPromptOnce = filepath.Join(acpDir, "fail_prompt.flag")
		env.failResumeOnce = filepath.Join(acpDir, "fail_resume.flag")
		acpHost := acp.New(acp.Config{
			RemoteSessionFile: dl.CacheACPSessionsFile(),
			Profiles: []acp.Profile{{
				ID:           "fake",
				Name:         "FakeACP",
				ExplicitPath: os.Args[0],
				Args:         []string{"-test.run=^TestP41ACPHelperProcess$"},
				Env: []string{
					"WITTY_P41_ACP_HELPER=1",
					"WITTY_P41_ACP_LOG=" + env.acpLogPath,
					"WITTY_P41_ACP_FAIL_PROMPT_ONCE=" + env.failPromptOnce,
					"WITTY_P41_ACP_FAIL_RESUME_ONCE=" + env.failResumeOnce,
				},
				ProtocolVersion: 1,
			}},
		})

		sw := provider.NewSwitcher()
		sw.RegisterStream("api", apiCli)
		sw.RegisterAgent("acp", acpHost)

		mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mgr.Close() })

		bundle, err := service.NewBundle(service.Deps{
			Local:     dl,
			Sessions:  mgr,
			Switcher:  sw,
			SecretBox: box,
			Events:    env.sink,
			Window:    autoConfirmWindow{},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bundle.Close() })

		env.dl = dl
		env.mgr = mgr
		env.bundle = bundle
		manualRetryFixture(t, bundle)
		return env
	}

	getReqs := func(env *r2Env, route string) []recordedHTTPReq {
		env.mu.Lock()
		defer env.mu.Unlock()
		cp := make([]recordedHTTPReq, len(env.reqs[route]))
		copy(cp, env.reqs[route])
		return cp
	}

	waitTurn := func(t *testing.T, bundle *service.Bundle, sid string, want uint32) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		var last service.SessionDetailDTO
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil {
				last = det
				if det.Catalog.TurnCount >= want && det.Catalog.RunState != "working" {
					return
				}
				if det.Catalog.RunState == "error" && det.PendingTurn != nil {
					t.Fatalf("session %s hit error waiting for turn %d: %q", sid, want, det.PendingTurn.Turn.ErrorText)
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not reach turn %d (state=%q turns=%d)", sid, want, last.Catalog.RunState, last.Catalog.TurnCount)
	}

	waitError := func(t *testing.T, bundle *service.Bundle, sid string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil && det.Catalog.RunState == "error" && det.PendingTurn != nil {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not enter error state with PendingTurn in time", sid)
	}

	setGlobalRule := func(t *testing.T, bundle *service.Bundle, rule string, cleared bool) {
		t.Helper()
		prefs, err := bundle.Settings.RuntimePrefs()
		if err != nil {
			t.Fatal(err)
		}
		prefs.GlobalAgentsMd = rule
		prefs.GlobalAgentsMdCleared = cleared
		if _, err := bundle.Settings.UpdateRuntimePrefs(prefs); err != nil {
			t.Fatal(err)
		}
	}

	// R3: Oversized 4x3.5MiB PNG Steer must be rejected BEFORE interrupting m1, switching to m2, or polluting queue/PromptState (even with ForceSend=true).
	t.Run("R3_OversizedSteerRejectedBeforeYieldAndSingleError", func(t *testing.T) {
		env := newR2Env(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R3", ModelID: "api:r-m1-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		// Generate one valid high-entropy ~3.6 MiB PNG (<=2048px, <=5 MiB so NormalizeImageWithBudget preserves it verbatim).
		img := image.NewRGBA(image.Rect(0, 0, 1200, 1000))
		var seed uint32 = 0x12345678
		for i := 0; i < len(img.Pix); i += 4 {
			seed = seed*1664525 + 1013904223
			img.Pix[i] = byte(seed >> 24)
			img.Pix[i+1] = byte(seed >> 16)
			img.Pix[i+2] = byte(seed >> 8)
			img.Pix[i+3] = 0xff
		}
		var pngBuf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&pngBuf, img); err != nil {
			t.Fatalf("encode noisy png: %v", err)
		}
		if pngBuf.Len() < 3_000_000 {
			t.Fatalf("expected >=3MB valid PNG for R3, got %d bytes", pngBuf.Len())
		}
		bigDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())
		fourImgs := []service.AttachmentDTO{
			{Name: "p1.png", MimeType: "image/png", DataURL: bigDataURL},
			{Name: "p2.png", MimeType: "image/png", DataURL: bigDataURL},
			{Name: "p3.png", MimeType: "image/png", DataURL: bigDataURL},
			{Name: "p4.png", MimeType: "image/png", DataURL: bigDataURL},
		}

		// Pause m1 Turn 1 in-flight.
		started := make(chan struct{})
		release := make(chan struct{})
		env.gateMu.Lock()
		env.gateStarted = started
		env.gateRelease = release
		env.gateMu.Unlock()

		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "m1 in flight"}); err != nil || !ack.Accepted {
			t.Fatalf("R3 m1 Turn 1: (%+v, %v)", ack, err)
		}
		<-started

		// Try Steer switching to m2 with 4x~3.6MB PNGs (both ForceSend=false and ForceSend=true MUST be rejected synchronously).
		for _, force := range []bool{false, true} {
			ack, sErr := env.bundle.Session.Steer(ctx, service.SendTurnReq{
				SessionID:       sid,
				ClientMessageID: fmt.Sprintf("r3-big-%v", force),
				ModelID:         "api:r-m2-128k",
				Text:            "oversized steer",
				Attachments:     fourImgs,
				ForceSend:       force,
			})
			if !errors.Is(sErr, session.ErrMessageTooLarge) || ack.Accepted {
				t.Fatalf("R3 oversized Steer (force=%v) expected ErrMessageTooLarge, got (%+v, %v)", force, ack, sErr)
			}
		}

		// Release m1: m1 must finish cleanly untouched, session model MUST still be m1 (NOT m2), 0 calls to m2, 0 duplicate error events!
		close(release)
		waitTurn(t, env.bundle, sid, 1)

		if n := len(getReqs(env, "/m2/v1/responses")); n != 0 {
			t.Fatalf("R3 rejected steer must never call m2, got %d calls", n)
		}
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdr, _ := sObj.Header()
		if hdr.ModelID != "api:r-m1-128k" {
			t.Fatalf("R3 session model mutated to %q after rejected steer, want api:r-m1-128k", hdr.ModelID)
		}
		if errCount := env.sink.countErrorCode(session.ErrCodeMessageTooLarge); errCount > 1 {
			t.Fatalf("R3 emitted duplicate ERR_MESSAGE_TOO_LARGE events: %d", errCount)
		}
	})

	// R6: SelectModel(32k) -> restart -> omit ModelID enforces 27,200; Fork from 32k preserves 32k; 32k->128k->restart unlocks 128k.
	t.Run("R6_SelectModelRestartForkAnd32kTo128kWindow", func(t *testing.T) {
		env := newR2Env(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R6", ModelID: "api:r-m1-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID
		cjk20k := strings.Repeat("汉", 20_000)

		// Select 32k model, then restart BEFORE sending first turn.
		if err := env.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:r-m3-32k"}); err != nil {
			t.Fatalf("R6 SelectModel 32k: %v", err)
		}
		// Pre-restart check: confirms at 27,200.
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: cjk20k}); err != nil || ack.Accepted || !ack.NeedsOversizeConfirm || ack.LimitTokens != 27200 {
			t.Fatalf("R6 pre-restart expected 27200 confirm, got (%+v, %v)", ack, err)
		}

		// Restart on same DataRoot!
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()
		env2 := newR2Env(t, root)

		// Post-restart omitting ModelID MUST still enforce 27,200 with 0 upstream calls!
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: cjk20k}); err != nil || ack.Accepted || !ack.NeedsOversizeConfirm || ack.LimitTokens != 27200 {
			t.Fatalf("R6 post-restart omit ModelID expected 27200 confirm, got (%+v, %v)", ack, err)
		}
		if n := len(getReqs(env2, "/m32k/v1/responses")); n != 0 {
			t.Fatalf("R6 post-restart must make 0 calls before confirm, got %d", n)
		}

		// Fork from 32k session: forked child MUST inherit 32k window (both omitting and passing ModelID)!
		forkDTO, err := env2.bundle.Session.Fork(ctx, service.ForkSessionReq{SessionID: sid})
		if err != nil {
			t.Fatalf("R6 Fork: %v", err)
		}
		for _, mid := range []string{"", "api:r-m3-32k"} {
			if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: forkDTO.Catalog.SessionID, ModelID: mid, Text: cjk20k}); err != nil || ack.Accepted || !ack.NeedsOversizeConfirm || ack.LimitTokens != 27200 {
				t.Fatalf("R6 forked child (model=%q) expected 27200 confirm, got (%+v, %v)", mid, ack, err)
			}
		}
		if n := len(getReqs(env2, "/m32k/v1/responses")); n != 0 {
			t.Fatalf("R6 fork precheck must make 0 calls, got %d", n)
		}

		// Switch 32k back to 128k -> restart -> 20,000 CJK chars (~30k tokens <= 108,800) MUST succeed cleanly!
		if err := env2.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:r-m1-128k"}); err != nil {
			t.Fatalf("R6 SelectModel back to 128k: %v", err)
		}
		env2.bundle.Close()
		_ = env2.mgr.Close()
		env3 := newR2Env(t, root)
		if ack, err := env3.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: cjk20k}); err != nil || !ack.Accepted || ack.NeedsOversizeConfirm {
			t.Fatalf("R6 32k->128k after restart should accept 20k CJK chars cleanly, got (%+v, %v)", ack, err)
		}
		waitTurn(t, env3.bundle, sid, 1)
	})

	// R1: 32k session + Turn 1 16,100-CJK attachment + 4 turns + Turn 6 re-attach + 3,000 CJK -> precheck catches post-compaction re-inlining BEFORE compacting!
	t.Run("R1_CompactionReinlineOversizePrecheckAndQueuedSteerGuard", func(t *testing.T) {
		env := newR2Env(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R1", ModelID: "api:r-m3-32k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		bigFileBytes := []byte("R1_UNIQUE_BODY_MARKER\n" + strings.Repeat("汉", 16_100))
		bigAtt := service.AttachmentDTO{
			Name:      "spec_16k.txt",
			RawBase64: base64.StdEncoding.EncodeToString(bigFileBytes),
			OrigBytes: len(bigFileBytes),
		}

		// Turn 1 attaches 16,100-CJK file.
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "load file", Attachments: []service.AttachmentDTO{bigAtt}}); err != nil || !ack.Accepted {
			t.Fatalf("R1 Turn 1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)

		// 4 short turns so Turn 1 falls outside keepRecent=4 if compaction runs!
		for i := 2; i <= 5; i++ {
			if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: fmt.Sprintf("short turn %d", i)}); err != nil || !ack.Accepted {
				t.Fatalf("R1 Turn %d: (%+v, %v)", i, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(i))
		}
		reqsBefore := len(getReqs(env, "/m32k/v1/responses"))

		// Turn 6: re-attach same file + 3,000 CJK chars (without ForceSend) -> MUST ask confirm BEFORE any summary or formal request!
		q3k := strings.Repeat("字", 3_000)
		ackConfirm, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID:   sid,
			Text:        q3k,
			Attachments: []service.AttachmentDTO{bigAtt},
		})
		if err != nil {
			t.Fatalf("R1 Turn 6 precheck err: %v", err)
		}
		if ackConfirm.Accepted || !ackConfirm.NeedsOversizeConfirm || ackConfirm.OversizeReason != "tokens" || ackConfirm.LimitTokens != 27200 || ackConfirm.EstimatedTokens <= 27200 {
			t.Fatalf("R1 Turn 6 expected post-compaction oversize confirm (limit=27200), got %+v", ackConfirm)
		}
		if gotReqs := len(getReqs(env, "/m32k/v1/responses")); gotReqs != reqsBefore {
			t.Fatalf("R1 precheck must make 0 summary & 0 formal calls, got +%d calls", gotReqs-reqsBefore)
		}
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdrBefore, _ := sObj.Header()
		if hdrBefore.CompactionUpTo != 0 {
			t.Fatalf("R1 precheck must not compact history, got CompactionUpTo=%d", hdrBefore.CompactionUpTo)
		}

		// Now confirm ForceSend=true: strictly 1 formal request, 0 summary calls, CompactionUpTo stays 0, and R1_UNIQUE_BODY_MARKER is visible in the outbound request!
		ackForce, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID:   sid,
			Text:        q3k,
			Attachments: []service.AttachmentDTO{bigAtt},
			ForceSend:   true,
		})
		if err != nil || !ackForce.Accepted {
			t.Fatalf("R1 ForceSend failed: (%+v, %v)", ackForce, err)
		}
		waitTurn(t, env.bundle, sid, 6)

		reqsAfter := getReqs(env, "/m32k/v1/responses")
		if len(reqsAfter)-reqsBefore != 1 {
			t.Fatalf("R1 ForceSend expected strictly 1 formal request (0 summary calls), got %d", len(reqsAfter)-reqsBefore)
		}
		hdrAfter, _ := sObj.Header()
		if hdrAfter.CompactionUpTo != 0 {
			t.Fatalf("R1 ForceSend must keep CompactionUpTo=0, got %d", hdrAfter.CompactionUpTo)
		}
		if !bytes.Contains(reqsAfter[len(reqsAfter)-1].Body, []byte("R1_UNIQUE_BODY_MARKER")) {
			t.Fatalf("R1 ForceSend outbound request must still contain visible R1_UNIQUE_BODY_MARKER")
		}

		// Queued Steer expansion guard: enqueue a legal Steer while Turn 4 is running (<= 27,200),
		// then during wait Turn 4 commits + Global rule grows so post-compaction re-inlining exceeds 27,200 -> aborts with ERR_TURN_OVERSIZE!
		envQ := newR2Env(t, "")
		sQDTO, _ := envQ.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R1Q", ModelID: "api:r-m3-32k"})
		sidQ := sQDTO.Catalog.SessionID
		qFileBytes := []byte("R1Q_BODY_MARKER\n" + strings.Repeat("汉", 15_500))
		qAtt := service.AttachmentDTO{
			Name:      "spec_15k.txt",
			RawBase64: base64.StdEncoding.EncodeToString(qFileBytes),
			OrigBytes: len(qFileBytes),
		}
		_, _ = envQ.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidQ, Text: "load", Attachments: []service.AttachmentDTO{qAtt}})
		waitTurn(t, envQ.bundle, sidQ, 1)
		for i := 2; i <= 3; i++ {
			_, _ = envQ.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidQ, Text: fmt.Sprintf("q%d", i)})
			waitTurn(t, envQ.bundle, sidQ, uint32(i))
		}
		qStarted := make(chan struct{})
		qRelease := make(chan struct{})
		envQ.gateMu.Lock()
		envQ.gateStarted = qStarted
		envQ.gateRelease = qRelease
		envQ.gateMu.Unlock()
		compactOffQ := false
		if ack, err := envQ.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidQ, Text: strings.Repeat("词", 4_500), CompactAuto: &compactOffQ}); err != nil || !ack.Accepted {
			t.Fatalf("R1Q Turn 4: (%+v, %v)", ack, err)
		}
		<-qStarted
		qAck, qErr := envQ.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID:       sidQ,
			ClientMessageID: "r1q-steer-expand",
			Text:            strings.Repeat("字", 1_900),
			Attachments:     []service.AttachmentDTO{qAtt},
		})
		if qErr != nil || !qAck.Accepted {
			t.Fatalf("R1Q queued steer should be accepted while Turn 4 is still uncommitted, got (%+v, %v)", qAck, qErr)
		}
		// While queued, global rules expand so post-compaction fixed + re-inlined qAtt + steerText exceeds 27,200.
		setGlobalRule(t, envQ.bundle, strings.Repeat("EXTRA_GLOBAL_RULE_LINE_0123456789\n", 300), false)
		reqsBeforeQRelease := len(getReqs(envQ, "/m32k/v1/responses"))
		close(qRelease)
		deadlineQ := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadlineQ) {
			if envQ.sink.hasErrorWithClientID(session.ErrCodeTurnOversize, "r1q-steer-expand") {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !envQ.sink.hasErrorWithClientID(session.ErrCodeTurnOversize, "r1q-steer-expand") {
			t.Fatalf("R1Q queued steer expanding after Turn 4 commit must emit ERR_TURN_OVERSIZE with clientMessageId=r1q-steer-expand")
		}
		if gotReqs := len(getReqs(envQ, "/m32k/v1/responses")); gotReqs != reqsBeforeQRelease {
			t.Fatalf("R1Q aborted queued steer must make 0 summary and 0 formal calls, got +%d calls", gotReqs-reqsBeforeQRelease)
		}
		sQObj, _ := envQ.mgr.Open(ctx, core.SessionID(sidQ))
		hdrQ, _ := sQObj.Header()
		if hdrQ.CompactionUpTo != 0 {
			t.Fatalf("R1Q aborted queued steer must not compact history, got CompactionUpTo=%d", hdrQ.CompactionUpTo)
		}
	})

	// R2: Repro 1 (Native V1->V2->switch ACP V3 has zero V2 conflict) + Repro 2 (ACP V1+A->V2->70KB->re-attach A with session/resume fail -> session/new has V2 + A body & zero V1, Turn 5 no repeat V2).
	t.Run("R2_ACPFreshSwitchAndResumeFallbackRulesAndAttachments", func(t *testing.T) {
		// Repro 1: Native V1 -> V2 -> switch to ACP with V3.
		env1 := newR2Env(t, "")
		setGlobalRule(t, env1.bundle, "R2_RULE_V1", false)
		s1DTO, err := env1.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R2-1", ModelID: "api:r-m1-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid1 := s1DTO.Catalog.SessionID
		if ack, err := env1.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid1, Text: "native t1"}); err != nil || !ack.Accepted {
			t.Fatalf("R2-1 t1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env1.bundle, sid1, 1)

		setGlobalRule(t, env1.bundle, "R2_RULE_V2_OLD", false)
		if ack, err := env1.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid1, Text: "native t2"}); err != nil || !ack.Accepted {
			t.Fatalf("R2-1 t2: (%+v, %v)", ack, err)
		}
		waitTurn(t, env1.bundle, sid1, 2)

		setGlobalRule(t, env1.bundle, "R2_RULE_V3_FINAL", false)
		if ack, err := env1.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid1, ModelID: "acp:fake", Text: "switch to acp t3"}); err != nil || !ack.Accepted {
			t.Fatalf("R2-1 t3: (%+v, %v)", ack, err)
		}
		waitTurn(t, env1.bundle, sid1, 3)

		rawLog1, err := os.ReadFile(env1.acpLogPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(rawLog1), "R2_RULE_V3_FINAL") {
			t.Fatalf("R2-1 ACP session/prompt missing V3:\n%s", string(rawLog1))
		}
		if strings.Contains(string(rawLog1), "R2_RULE_V2_OLD") {
			t.Fatalf("R2-1 ACP session/prompt leaked superseded V2 update alongside V3:\n%s", string(rawLog1))
		}

		// Repro 2: ACP Turn 1 V1 + File A -> Turn 2 V2 -> Turn 3 70KB ASCII -> Turn 4 re-attach A + fail session/resume -> session/new gets V2 + A body (NO V1!), Turn 5 normal resume does NOT resend V2.
		env2 := newR2Env(t, "")
		setGlobalRule(t, env2.bundle, "R2B_RULE_V1_OLD", false)
		s2DTO, err := env2.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R2-2", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid2 := s2DTO.Catalog.SessionID
		fileABytes := []byte("R2B_FILE_A_CRITICAL_BODY_777\nline 2")
		attA := service.AttachmentDTO{
			Name:      "alpha.txt",
			RawBase64: base64.StdEncoding.EncodeToString(fileABytes),
			OrigBytes: len(fileABytes),
		}

		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid2, Text: "acp t1", Attachments: []service.AttachmentDTO{attA}}); err != nil || !ack.Accepted {
			t.Fatalf("R2-2 t1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid2, 1)

		setGlobalRule(t, env2.bundle, "R2B_RULE_V2_LATEST", false)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid2, Text: "acp t2"}); err != nil || !ack.Accepted {
			t.Fatalf("R2-2 t2: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid2, 2)

		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid2, Text: strings.Repeat("Z", 70_000)}); err != nil || !ack.Accepted {
			t.Fatalf("R2-2 t3 70KB: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid2, 3)

		// Inject session/resume failure on Turn 4 while re-attaching File A!
		_ = os.WriteFile(env2.failResumeOnce, []byte("1"), 0o600)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid2, Text: "acp t4 fallback reattach", Attachments: []service.AttachmentDTO{attA}}); err != nil || !ack.Accepted {
			t.Fatalf("R2-2 t4: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid2, 4)

		// Turn 5 normal resume: must NOT resend V2!
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid2, Text: "acp t5 steady"}); err != nil || !ack.Accepted {
			t.Fatalf("R2-2 t5: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid2, 5)

		rawLog2, err := os.ReadFile(env2.acpLogPath)
		if err != nil {
			t.Fatal(err)
		}
		var okPrompts [][]string
		for _, line := range strings.Split(strings.TrimSpace(string(rawLog2)), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var r struct {
				Method string   `json:"method"`
				Failed bool     `json:"failed"`
				Texts  []string `json:"texts"`
			}
			if json.Unmarshal([]byte(line), &r) == nil && r.Method == "session/prompt" && !r.Failed {
				okPrompts = append(okPrompts, r.Texts)
			}
		}
		if len(okPrompts) != 5 {
			t.Fatalf("R2-2 expected 5 successful prompts, got %d", len(okPrompts))
		}
		t4Text := strings.Join(okPrompts[3], "\n")
		if !strings.Contains(t4Text, "R2B_RULE_V2_LATEST") {
			t.Fatalf("R2-2 Turn 4 fallback missing V2 rule:\n%s", t4Text)
		}
		if strings.Contains(t4Text, "R2B_RULE_V1_OLD") {
			t.Fatalf("R2-2 Turn 4 fallback must NOT send stale V1 rule:\n%s", t4Text)
		}
		if !strings.Contains(t4Text, "R2B_FILE_A_CRITICAL_BODY_777") {
			t.Fatalf("R2-2 Turn 4 fallback lost File A body after 64 KiB preamble truncation:\n%s", t4Text)
		}
		t5Text := strings.Join(okPrompts[4], "\n")
		if strings.Contains(t5Text, "R2B_RULE_V2_LATEST") || strings.Contains(t5Text, "<prompt_update>") {
			t.Fatalf("R2-2 Turn 5 normal resume must NOT repeat V2:\n%s", t5Text)
		}
	})

	// R4: Turn 1 A -> 4 turns -> Turn 6 re-attach A fails -> /compact -> restart -> Retry re-inlines A with id="1"; missing cache fails cleanly!
	t.Run("R4_RetryReevaluatesCompactedAndMissingCacheAttachments", func(t *testing.T) {
		env := newR2Env(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R4", ModelID: "api:r-m1-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID
		docA := []byte("R4_RETRY_COMPACT_BODY_MARKER_888\nsecond line")
		attA := service.AttachmentDTO{
			Name:      "retry_a.txt",
			RawBase64: base64.StdEncoding.EncodeToString(docA),
			OrigBytes: len(docA),
		}

		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "r4 t1", Attachments: []service.AttachmentDTO{attA}}); err != nil || !ack.Accepted {
			t.Fatalf("R4 t1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)
		for i := 2; i <= 5; i++ {
			if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: fmt.Sprintf("r4 filler %d %s", i, strings.Repeat("q", 120))}); err != nil || !ack.Accepted {
				t.Fatalf("R4 t%d: (%+v, %v)", i, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(i))
		}

		// Turn 6 re-attaches A (initially encoded as reused="true" because Turn 1 is still visible) and fails!
		env.failNextResp.Store(true)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "r4 t6 fail", Attachments: []service.AttachmentDTO{attA}}); err != nil || !ack.Accepted {
			t.Fatalf("R4 t6 fail: (%+v, %v)", ack, err)
		}
		waitError(t, env.bundle, sid)

		// Compact evicts Turn 1's body while keeping pending Turn 6 in hot_cache.json!
		if cRes, cErr := env.bundle.Session.Compact(ctx, service.CompactSessionReq{SessionID: sid}); cErr != nil || !cRes.Compacted {
			t.Fatalf("R4 Compact: (%+v, %v)", cRes, cErr)
		}

		// Restart before Retry!
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()
		env2 := newR2Env(t, root)

		if ack, err := env2.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID:    pendingID(t, env2.bundle, sid),
			SessionID:        sid,
			StripAttachments: false,
		}); err != nil || !ack.Accepted {
			t.Fatalf("R4 Retry after compact+restart: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 6)

		reqs2 := getReqs(env2, "/m1/v1/responses")
		var retryP respPayload
		_ = json.Unmarshal(reqs2[len(reqs2)-1].Body, &retryP)
		lastUserTxt := itemText(retryP.Input[len(retryP.Input)-1])
		if !strings.Contains(lastUserTxt, `id="1"`) || strings.Contains(lastUserTxt, `reused="true"`) || !strings.Contains(lastUserTxt, "R4_RETRY_COMPACT_BODY_MARKER_888") {
			t.Fatalf("R4 Retry after compact must keep id=1 AND re-inline A's body, got:\n%s", lastUserTxt)
		}

		// Missing cache test: fail Turn 7 re-attaching A, compact again, wipe cache/attachment dir -> Retry must fail cleanly without calling upstream!
		env2.failNextResp.Store(true)
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "r4 t7 fail", Attachments: []service.AttachmentDTO{attA}}); err != nil || !ack.Accepted {
			t.Fatalf("R4 t7 fail: (%+v, %v)", ack, err)
		}
		waitError(t, env2.bundle, sid)
		for i := 0; i < 4; i++ {
			// Push Turn 6 outside keepRecent before compacting so Turn 7's reused="true" is evicted.
			_ = i
		}
		// Force eviction of all earlier bodies by running a compact on a clean fresh session with cache deleted.
		sMissDTO, _ := env2.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R4Miss", ModelID: "api:r-m1-128k"})
		sidMiss := sMissDTO.Catalog.SessionID
		_, _ = env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidMiss, Text: "m1", Attachments: []service.AttachmentDTO{attA}})
		waitTurn(t, env2.bundle, sidMiss, 1)
		for i := 2; i <= 5; i++ {
			_, _ = env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidMiss, Text: fmt.Sprintf("m filler %d %s", i, strings.Repeat("w", 120))})
			waitTurn(t, env2.bundle, sidMiss, uint32(i))
		}
		env2.failNextResp.Store(true)
		_, _ = env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidMiss, Text: "m6 fail", Attachments: []service.AttachmentDTO{attA}})
		waitError(t, env2.bundle, sidMiss)
		_, _ = env2.bundle.Session.Compact(ctx, service.CompactSessionReq{SessionID: sidMiss})
		_ = os.RemoveAll(env2.dl.CacheAttachmentDir())

		callsBeforeMissRetry := len(getReqs(env2, "/m1/v1/responses"))
		_, _ = env2.bundle.Session.Retry(ctx, service.RetryTurnReq{PendingTurnID: pendingID(t, env2.bundle, sidMiss), SessionID: sidMiss})
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			det, err := env2.bundle.Session.Open(ctx, sidMiss)
			if err == nil && det.Catalog.RunState == "error" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if gotCalls := len(getReqs(env2, "/m1/v1/responses")); gotCalls != callsBeforeMissRetry {
			t.Fatalf("R4 Retry with evicted body and deleted cache must NOT call upstream, got +%d calls", gotCalls-callsBeforeMissRetry)
		}
	})

	// R5 + S2 + S4 E2E: 21-page extracted PDFs retain tail markers & distinct IDs; partial PDF not registered; same-turn dedup sends 1 body; forged SHA256 rejected.
	t.Run("R5_S2_S4_PDFTailPartialSameTurnDedupAndDigestMismatch", func(t *testing.T) {
		env := newR2Env(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "R5S2S4", ModelID: "api:r-m1-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		// S2: Same turn with two filenames and identical ~15k-token body -> id="1" body once + id="1" reused="true" second!
		dupBody := []byte("# Shared Report\n" + strings.Repeat("a", 30_000) + "\nS2_MIDDLE_BODY_MARKER\n" + strings.Repeat("b", 30_000))
		dupB64 := base64.StdEncoding.EncodeToString(dupBody)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      "compare both copies",
			Attachments: []service.AttachmentDTO{
				{Name: "copy_one.txt", RawBase64: dupB64, OrigBytes: len(dupBody)},
				{Name: "copy_two.txt", RawBase64: dupB64, OrigBytes: len(dupBody)},
			},
		}); err != nil || !ack.Accepted {
			t.Fatalf("S2 same-turn dedup send: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)
		reqs := getReqs(env, "/m1/v1/responses")
		var pS2 respPayload
		_ = json.Unmarshal(reqs[0].Body, &pS2)
		s2User := itemText(pS2.Input[len(pS2.Input)-1])
		if strings.Count(s2User, "S2_MIDDLE_BODY_MARKER") != 1 {
			t.Fatalf("S2 same-turn duplicate body sent %d times, want 1", strings.Count(s2User, "S2_MIDDLE_BODY_MARKER"))
		}
		if est := capsule.EstimateTokens(s2User); est >= 20_000 {
			t.Fatalf("S2 same-turn dedup token count = %d (want < 20000 for single body copy)", est)
		}
		if !strings.Contains(s2User, `name="copy_two.txt"`) || !strings.Contains(s2User, `reused="true"`) {
			t.Fatalf("S2 second attachment must keep its own filename with reused=true:\n%.400s", s2User)
		}

		// S4: Forged SHA256 for ExtractedText must fail synchronously with ErrAttachmentDigestMismatch.
		aaaSum := sha256.Sum256([]byte("AAA ONE"))
		if _, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      "forged sha",
			Attachments: []service.AttachmentDTO{{
				Name:        "forged.pdf",
				TextContent: "BBB TWO",
				SHA256:      hex.EncodeToString(aaaSum[:]),
			}},
		}); !errors.Is(err, harness.ErrAttachmentDigestMismatch) {
			t.Fatalf("S4 forged SHA256 err = %v, want ErrAttachmentDigestMismatch", err)
		}

		// R5: Two >120k-char extracted PDFs differing on page 21 get distinct IDs & keep LAST_PAGE_A / LAST_PAGE_B in tail; partial PDF never registers in SeenAttachments.
		page20 := strings.Repeat(strings.Repeat("P", 100)+"\n", 1200)
		pdfTextA := page20 + "LAST_PAGE_A"
		pdfTextB := page20 + "LAST_PAGE_B"
		compactOff := false
		for idx, pair := range []struct {
			name string
			txt  string
			want string
		}{
			{"doc_a.pdf", pdfTextA, "LAST_PAGE_A"},
			{"doc_b.pdf", pdfTextB, "LAST_PAGE_B"},
		} {
			sum := sha256.Sum256([]byte(pair.txt))
			if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
				SessionID:   sid,
				Text:        fmt.Sprintf("check pdf %d", idx+1),
				CompactAuto: &compactOff,
				Attachments: []service.AttachmentDTO{{
					Name:        pair.name,
					TextContent: pair.txt,
					OrigBytes:   len(pair.txt),
					SHA256:      hex.EncodeToString(sum[:]),
				}},
			}); err != nil || !ack.Accepted {
				t.Fatalf("R5 PDF %d: (%+v, %v)", idx+1, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(idx+2))
		}
		reqs = getReqs(env, "/m1/v1/responses")
		for idx, want := range []string{"LAST_PAGE_A", "LAST_PAGE_B"} {
			var p respPayload
			_ = json.Unmarshal(reqs[idx+1].Body, &p)
			uTxt := itemText(p.Input[len(p.Input)-1])
			if !strings.Contains(uTxt, want) || strings.Contains(uTxt, `reused="true"`) {
				t.Fatalf("R5 PDF %d missing %q or falsely reused", idx+1, want)
			}
		}

		// Partial PDF: never registered in SeenAttachments!
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdrBeforePart, _ := sObj.Header()
		seenBefore := len(hdrBeforePart.PromptState.SeenAttachments)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID:   sid,
			Text:        "partial pdf",
			CompactAuto: &compactOff,
			Attachments: []service.AttachmentDTO{{
				Name:          "partial170.pdf",
				TextContent:   "first 160 streams only",
				Partial:       true,
				PartialReason: "PDF parser limit reached (160/170 streams)",
			}},
		}); err != nil || !ack.Accepted {
			t.Fatalf("R5 partial PDF send: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 4)
		hdrAfterPart, _ := sObj.Header()
		if len(hdrAfterPart.PromptState.SeenAttachments) != seenBefore {
			t.Fatalf("R5 partial PDF must not be registered in SeenAttachments: before=%d after=%d", seenBefore, len(hdrAfterPart.PromptState.SeenAttachments))
		}
	})

	// S7: ACP 160 KiB precheck includes current-turn DeveloperUpdate bytes (161,000 B user + 26,000 B rule update -> confirm with 0 calls).
	t.Run("S7_ACPDeveloperUpdateBytesPrecheck", func(t *testing.T) {
		env := newR2Env(t, "")
		setGlobalRule(t, env.bundle, "S7_BASE", false)
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "S7", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		// Turn 1 establishes remote ACP session.
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "s7 turn 1"}); err != nil || !ack.Accepted {
			t.Fatalf("S7 Turn 1: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)

		// Update global rule by ~26,000 ASCII bytes, then send 161,000 ASCII bytes -> combined > 163,840 B MUST trigger OversizeReason="bytes"!
		setGlobalRule(t, env.bundle, strings.Repeat("RULE_UPDATE_LINE_0123456789\n", 950), false)
		ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      strings.Repeat("u", 161_000),
		})
		if err != nil {
			t.Fatalf("S7 Send err: %v", err)
		}
		if ack.Accepted || !ack.NeedsOversizeConfirm || ack.OversizeReason != "bytes" || ack.EstimatedBytes <= harness.ACPSafePromptBytes || ack.LimitBytes != harness.ACPSafePromptBytes {
			t.Fatalf("S7 expected bytes oversize confirm including DeveloperUpdate, got %+v", ack)
		}
		rawLog, _ := os.ReadFile(env.acpLogPath)
		if strings.Count(string(rawLog), `"method":"session/prompt"`) != 1 {
			t.Fatalf("S7 precheck must not invoke ACP Turn 2 before confirmation:\n%s", string(rawLog))
		}
	})
}

// TestP41ThirdReviewBatch1_P23_P15 encodes baseline-failing tests for P2-3 (legacy zero ContextWindow parity)
// and P1-5 (rejected/cancelled Steer must never pollute subsequent model selection or pendingModel).
// TestP41ThirdReviewBatch1_P23_P15 固化第 1 批 P2-3（旧会话零窗口显隐一致）与 P1-5（被拒引导不污染后续模型选型）反例及对照测试。
func TestP41ThirdReviewBatch1_P23_P15(t *testing.T) {
	t.Setenv("WITTYCODE_OFFLINE", "1")
	ctx := context.Background()

	type b1Env struct {
		dl          *core.DataLocal
		mgr         *session.Manager
		bundle      *service.Bundle
		srv         *httptest.Server
		sink        *recordingEventSink
		mu          sync.Mutex
		reqs        map[string][]recordedHTTPReq
		gateMu      sync.Mutex
		gateStarted chan struct{}
		gateRelease chan struct{}
	}
	newB1Env := func(t *testing.T, existingRoot string) *b1Env {
		t.Helper()
		env := &b1Env{
			reqs: make(map[string][]recordedHTTPReq),
			sink: &recordingEventSink{},
		}
		env.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			route := r.URL.Path
			env.mu.Lock()
			env.reqs[route] = append(env.reqs[route], recordedHTTPReq{Path: route, Headers: r.Header.Clone(), Body: append([]byte(nil), body...)})
			env.mu.Unlock()

			env.gateMu.Lock()
			started := env.gateStarted
			release := env.gateRelease
			env.gateStarted = nil
			env.gateRelease = nil
			env.gateMu.Unlock()
			if started != nil {
				close(started)
			}
			if release != nil {
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"ok\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\"}}\n\n")
		}))
		t.Cleanup(env.srv.Close)

		root := existingRoot
		if root == "" {
			root = t.TempDir()
		}
		dl, err := core.NewDataLocal(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := dl.EnsureBaseDirs(); err != nil {
			t.Fatal(err)
		}
		box, err := provider.NewSecretBox(dl.AuthDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { box.Close() })

		httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 10 * time.Second})
		apiCli := api.New(api.Config{
			ModelsFile:  dl.AuthModelsFile(),
			SidecarFile: dl.AuthProvidersFile(),
			HTTP:        httpCli,
			SecretBox:   box,
		})
		if err := apiCli.SaveModels(api.ModelsDocument{
			CustomModels: []api.RawModelRecord{
				{ID: "p41-32k", Model: "custom-32k", Provider: "openai", BaseURL: env.srv.URL + "/m32k/v1", APIKey: "sk-32", MaxContextLimit: 32_000},
				{ID: "t3-m1", Model: "custom-m1", Provider: "openai", BaseURL: env.srv.URL + "/m1/v1", APIKey: "sk-1", MaxContextLimit: 128_000},
				{ID: "t3-m2", Model: "custom-m2", Provider: "openai", BaseURL: env.srv.URL + "/m2/v1", APIKey: "sk-2", MaxContextLimit: 128_000},
				{ID: "t3-m3", Model: "custom-m3", Provider: "openai", BaseURL: env.srv.URL + "/m3/v1", APIKey: "sk-3", MaxContextLimit: 128_000},
			},
		}); err != nil {
			t.Fatal(err)
		}
		sw := provider.NewSwitcher()
		sw.RegisterStream("api", apiCli)
		mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mgr.Close() })
		bundle, err := service.NewBundle(service.Deps{
			Local:     dl,
			Sessions:  mgr,
			Switcher:  sw,
			SecretBox: box,
			Events:    env.sink,
			Window:    autoConfirmWindow{},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bundle.Close() })
		env.dl = dl
		env.mgr = mgr
		env.bundle = bundle
		manualRetryFixture(t, bundle)
		return env
	}
	getReqs := func(env *b1Env, route string) []recordedHTTPReq {
		env.mu.Lock()
		defer env.mu.Unlock()
		return append([]recordedHTTPReq(nil), env.reqs[route]...)
	}
	waitTurn := func(t *testing.T, bundle *service.Bundle, sid string, want uint32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil && det.Catalog.TurnCount >= want && det.Catalog.RunState != "working" {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not reach turn %d", sid, want)
	}
	setGlobal := func(t *testing.T, bundle *service.Bundle, rule string) {
		t.Helper()
		prefs, err := bundle.Settings.RuntimePrefs()
		if err != nil {
			t.Fatal(err)
		}
		prefs.GlobalAgentsMd = rule
		prefs.GlobalAgentsMdCleared = rule == ""
		if _, err := bundle.Settings.UpdateRuntimePrefs(prefs); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("CloseoutFusionDuringTurn", func(t *testing.T) {
		for _, prior := range []string{"", "api:t3-m2"} {
			t.Run("prior="+prior, func(t *testing.T) {
				env := newB1Env(t, "")
				dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Fusion", ModelID: "api:t3-m1"})
				if err != nil {
					t.Fatal(err)
				}
				sid := dto.Catalog.SessionID
				started := make(chan struct{})
				release := make(chan struct{})
				env.gateMu.Lock()
				env.gateStarted = started
				env.gateRelease = release
				env.gateMu.Unlock()
				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()
				initial, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "running", ModelID: "api:t3-m1"})
				if err != nil || !initial.Accepted {
					t.Fatal(initial, err)
				}
				select {
				case <-started:
				case <-time.After(5 * time.Second):
					t.Fatal("initial send did not start")
				}
				for _, model := range []string{prior, "Fusion"} {
					if model == "" {
						continue
					}
					if err := env.bundle.Session.SelectModel(ctx, service.SelectModelReq{
						SessionID: sid,
						ModelID:   model,
						Effort:    "high",
					}); err != nil {
						t.Fatal(err)
					}
				}
				unblock()
				waitTurn(t, env.bundle, sid, 1)
				obj, err := env.mgr.Open(ctx, core.SessionID(sid))
				if err != nil {
					t.Fatal(err)
				}
				h, err := obj.Header()
				if err != nil || h.ModelID != "Fusion" || h.ContextWindow != 0 || h.Effort != "high" {
					t.Errorf("after completion: model=%s window=%d effort=%s err=%v", h.ModelID, h.ContextWindow, h.Effort, err)
				}
				if got := obj.EffectiveTargetRaw().ModelID; got != "api:t3-m1" {
					t.Errorf("stale execution model %q", got)
				}
				root := env.dl.Root()
				env.bundle.Close()
				_ = env.mgr.Close()
				reopened := newB1Env(t, root)
				d, err := reopened.bundle.Session.Open(ctx, sid)
				if err != nil || d.Catalog.ModelID != "Fusion" {
					t.Errorf("reopened model=%q err=%v", d.Catalog.ModelID, err)
				}
				rs, err := reopened.mgr.Open(ctx, core.SessionID(sid))
				if err != nil {
					t.Fatal(err)
				}
				rh, err := rs.Header()
				if err != nil || rh.ModelID != "Fusion" || rh.ContextWindow != 0 {
					t.Errorf("disk model=%s window=%d err=%v", rh.ModelID, rh.ContextWindow, err)
				}
				if _, ok := rs.Usage().ByModel["Fusion"]; ok {
					t.Fatal("Fusion billed as an execution target")
				}
				ack, err := reopened.bundle.Session.Send(ctx, service.SendTurnReq{
					SessionID: sid, ModelID: "api:t3-m3", SessionModelID: "Fusion", Text: "next",
				})
				if err != nil || !ack.Accepted {
					t.Fatal(ack, err)
				}
				waitTurn(t, reopened.bundle, sid, 2)
				if len(getReqs(env, "/m1/v1/responses")) != 1 || len(getReqs(reopened, "/m3/v1/responses")) != 1 {
					t.Fatal("concrete models not used")
				}
			})
		}
	})

	t.Run("RegressionExplicitTargetConsumesOlderSelection", func(t *testing.T) {
		env := newB1Env(t, "")
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Model order", ModelID: "api:t3-m1"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		if err := env.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:t3-m2"}); err != nil {
			t.Fatal(err)
		}
		obj, err := env.mgr.Open(ctx, core.SessionID(sid))
		if err != nil {
			t.Fatal(err)
		}
		for i, model := range []string{"api:t3-m2", "api:t3-m3", ""} {
			ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, ModelID: model, Text: "plain question"})
			if err != nil || !ack.Accepted {
				t.Fatalf("turn %d: %+v %v", i+1, ack, err)
			}
			waitTurn(t, env.bundle, sid, uint32(i+1))
			h, _ := obj.Header()
			d, _ := env.bundle.Session.Open(ctx, sid)
			effective := obj.EffectiveTarget().ModelID
			if i > 0 && (h.ModelID != "api:t3-m3" || d.Catalog.ModelID != h.ModelID || effective != h.ModelID) {
				t.Errorf("turn %d: header=%s display=%s effective=%s, want m3", i+1, h.ModelID, d.Catalog.ModelID, effective)
			}
		}
		if n := len(getReqs(env, "/m3/v1/responses")); n != 2 {
			t.Errorf("m3 requests=%d want 2", n)
		}
	})

	t.Run("RegressionQueuedTargetKeepsNewerSelection", func(t *testing.T) {
		env := newB1Env(t, "")
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Queued model", ModelID: "api:t3-m1"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		started, release := make(chan struct{}), make(chan struct{})
		env.gateMu.Lock()
		env.gateStarted, env.gateRelease = started, release
		env.gateMu.Unlock()
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "running"}); err != nil || !ack.Accepted {
			t.Fatalf("initial send: %+v %v", ack, err)
		}
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("initial send did not reach the server")
		}
		ack, err := env.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID: sid, ClientMessageID: "queued-m2", ModelID: "api:t3-m2", Text: "queued",
		})
		if err != nil || !ack.Accepted {
			t.Fatalf("steer: %+v %v", ack, err)
		}
		if err := env.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:t3-m3", ContextWindow: 32000}); err != nil {
			t.Fatal(err)
		}
		unblock()
		waitTurn(t, env.bundle, sid, 2)
		obj, err := env.mgr.Open(ctx, core.SessionID(sid))
		if err != nil {
			t.Fatal(err)
		}
		h, err := obj.Header()
		if err != nil || h.ModelID != "api:t3-m3" || h.ContextWindow != 32000 || obj.EffectiveTarget().ModelID != h.ModelID {
			t.Fatalf("newer model selection lost: header=%s window=%d effective=%s err=%v", h.ModelID, h.ContextWindow, obj.EffectiveTarget().ModelID, err)
		}
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "next"}); err != nil || !ack.Accepted {
			t.Fatalf("implicit send: %+v %v", ack, err)
		}
		waitTurn(t, env.bundle, sid, 3)
		if len(getReqs(env, "/m2/v1/responses")) != 1 || len(getReqs(env, "/m3/v1/responses")) != 1 {
			t.Fatal("queued turn must run on m2 and the following turn on m3")
		}
	})

	t.Run("RegressionSameModelWindowOverride", func(t *testing.T) {
		env := newB1Env(t, "")
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Window", ModelID: "api:t3-m1"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		if err := env.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:t3-m1", ContextWindow: 32000}); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"", "api:t3-m1"} {
			ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, ModelID: id, Text: strings.Repeat("题", 20000)})
			if err != nil || ack.Accepted || !ack.NeedsOversizeConfirm || ack.LimitTokens != 27200 {
				if ack.Accepted {
					waitTurn(t, env.bundle, sid, 1)
				}
				t.Fatalf("model=%q: expected 32000 window, got %+v %v", id, ack, err)
			}
		}
		if len(getReqs(env, "/m1/v1/responses")) != 0 {
			t.Fatal("sent before confirmation")
		}
		ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, ModelID: "api:t3-m1", Text: "short"})
		if err != nil || !ack.Accepted {
			t.Fatal(ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)
		s, _ := env.mgr.Open(ctx, core.SessionID(sid))
		h, _ := s.Header()
		if h.ContextWindow != 32000 || s.EffectiveTarget().ContextWindow != 32000 {
			t.Fatalf("stored=%d effective=%d", h.ContextWindow, s.EffectiveTarget().ContextWindow)
		}
	})

	// P2-3: Legacy session.json with ContextWindow=0 for api:p41-32k -> explicit AND omitted ModelID must both ask at 27,200 with 0 calls and without mutating legacy header.
	t.Run("P2_3_LegacyZeroWindowExplicitAndImplicitParity", func(t *testing.T) {
		env := newB1Env(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P23", ModelID: "api:p41-32k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()

		// Rewrite session.json on disk to simulate a legacy header with contextWindow=0.
		metaPath, err := env.dl.SessionMetaFile(core.SessionID(sid))
		if err != nil {
			t.Fatal(err)
		}
		rawMeta, err := os.ReadFile(metaPath)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(rawMeta, &doc); err != nil {
			t.Fatal(err)
		}
		delete(doc, "contextWindow")
		patched, _ := json.MarshalIndent(doc, "", "  ")
		if err := os.WriteFile(metaPath, patched, 0o600); err != nil {
			t.Fatal(err)
		}

		// Reopen fresh process on the legacy DataRoot.
		env2 := newB1Env(t, root)
		q20k := strings.Repeat("题", 20_000)

		// Implicit (omitting ModelID) MUST ask at LimitTokens=27200 with 0 calls.
		ackImplicit, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: q20k})
		if err != nil {
			t.Fatalf("P2-3 implicit send err: %v", err)
		}
		if ackImplicit.Accepted || !ackImplicit.NeedsOversizeConfirm || ackImplicit.LimitTokens != 27200 {
			t.Fatalf("P2-3 implicit send on legacy zero-window header expected confirm(limit=27200), got %+v", ackImplicit)
		}
		// Explicit ModelID MUST match identically.
		ackExplicit, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, ModelID: "api:p41-32k", Text: q20k})
		if err != nil || ackExplicit.Accepted || !ackExplicit.NeedsOversizeConfirm || ackExplicit.LimitTokens != 27200 {
			t.Fatalf("P2-3 explicit send expected confirm(limit=27200), got (%+v, %v)", ackExplicit, err)
		}
		if n := len(getReqs(env2, "/m32k/v1/responses")); n != 0 {
			t.Fatalf("P2-3 precheck must make 0 upstream calls, got %d", n)
		}
		// Precheck must NOT silently rewrite legacy session.json header.
		afterPrecheckRaw, _ := os.ReadFile(metaPath)
		var afterDoc map[string]any
		_ = json.Unmarshal(afterPrecheckRaw, &afterDoc)
		if cw, exists := afterDoc["contextWindow"]; exists && cw != float64(0) {
			t.Fatalf("P2-3 precheck silently mutated legacy session.json contextWindow=%v", cw)
		}

		// Controls: Fork from legacy session, effort-only change, 32k -> 128k, and 128k -> 32k.
		forkDTO, err := env2.bundle.Session.Fork(ctx, service.ForkSessionReq{SessionID: sid})
		if err != nil {
			t.Fatal(err)
		}
		if ackF, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: forkDTO.Catalog.SessionID, Text: q20k}); err != nil || ackF.Accepted || !ackF.NeedsOversizeConfirm || ackF.LimitTokens != 27200 {
			t.Fatalf("P2-3 forked legacy session expected confirm(limit=27200), got (%+v, %v)", ackF, err)
		}
		if err := env2.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, Effort: "high"}); err != nil {
			t.Fatal(err)
		}
		if ackEff, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: q20k}); err != nil || ackEff.Accepted || !ackEff.NeedsOversizeConfirm || ackEff.LimitTokens != 27200 {
			t.Fatalf("P2-3 effort-only change expected confirm(limit=27200), got (%+v, %v)", ackEff, err)
		}
		// 32k -> 128k -> 32k round-trip.
		if err := env2.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:t3-m1"}); err != nil {
			t.Fatal(err)
		}
		if ack128, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: q20k}); err != nil || !ack128.Accepted {
			t.Fatalf("P2-3 32k->128k should accept 20k CJK, got (%+v, %v)", ack128, err)
		}
		waitTurn(t, env2.bundle, sid, 1)
		if err := env2.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:p41-32k"}); err != nil {
			t.Fatal(err)
		}
		if ackBack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: q20k}); err != nil || ackBack.Accepted || !ackBack.NeedsOversizeConfirm || ackBack.LimitTokens != 27200 {
			t.Fatalf("P2-3 128k->32k expected confirm(limit=27200), got (%+v, %v)", ackBack, err)
		}
	})

	// P1-5: Rejected Steer targeting m2 must NEVER leave pendingModel or selectedModels pointing at m2; next omitted-ModelID Send must still run on m1.
	t.Run("P1_5_RejectedSteerNeverPollutesSubsequentModel", func(t *testing.T) {
		env := newB1Env(t, "")
		sessDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P15", ModelID: "api:t3-m1"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sessDTO.Catalog.SessionID

		started := make(chan struct{})
		release := make(chan struct{})
		env.gateMu.Lock()
		env.gateStarted = started
		env.gateRelease = release
		env.gateMu.Unlock()

		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "m1 running"}); err != nil || !ack.Accepted {
			t.Fatalf("P1-5 m1 start: (%+v, %v)", ack, err)
		}
		<-started

		// Queue Steer targeting m2 with 71,000 "测" (~106,500 tok <= 108,800 -> queued cleanly).
		ackSteer, err := env.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID:       sid,
			ClientMessageID: "p15-steer-m2",
			ModelID:         "api:t3-m2",
			Text:            strings.Repeat("测", 71_000),
		})
		if err != nil || !ackSteer.Accepted {
			t.Fatalf("P1-5 steer enqueue: (%+v, %v)", ackSteer, err)
		}

		// While m1 is running, expand Global rule by NEW_RULE x 3600 so dequeue hits > 108,800 -> ERR_TURN_OVERSIZE!
		setGlobal(t, env.bundle, strings.Repeat("NEW_RULE", 3600))
		close(release)

		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if env.sink.hasErrorWithClientID(session.ErrCodeTurnOversize, "p15-steer-m2") {
				det, dErr := env.bundle.Session.Open(ctx, sid)
				if dErr == nil && det.Catalog.RunState != "working" {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		if errCount := env.sink.countErrorCode(session.ErrCodeTurnOversize); errCount != 1 {
			t.Fatalf("P1-5 expected strictly 1 ERR_TURN_OVERSIZE event, got %d", errCount)
		}
		if n := len(getReqs(env, "/m2/v1/responses")); n != 0 {
			t.Fatalf("P1-5 rejected steer must make 0 calls to m2, got %d", n)
		}
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdr, _ := sObj.Header()
		if hdr.ModelID != "api:t3-m1" {
			t.Fatalf("P1-5 header model polluted: got %q, want api:t3-m1", hdr.ModelID)
		}
		if eff := sObj.EffectiveTarget().ModelID; eff != "api:t3-m1" {
			t.Fatalf("P1-5 EffectiveTarget polluted: got %q, want api:t3-m1", eff)
		}
		det, err := env.bundle.Session.Open(ctx, sid)
		if err != nil || det.Catalog.ModelID != "api:t3-m1" {
			t.Fatalf("P1-5 UI Catalog.ModelID polluted: got %q (err=%v), want api:t3-m1", det.Catalog.ModelID, err)
		}

		// Clear large rule, then send next message WITHOUT ModelID -> MUST route to m1, NOT m2!
		setGlobal(t, env.bundle, "")
		m1Before := len(getReqs(env, "/m1/v1/responses"))
		if ackNext, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "follow up without model"}); err != nil || !ackNext.Accepted {
			t.Fatalf("P1-5 next send: (%+v, %v)", ackNext, err)
		}
		waitTurn(t, env.bundle, sid, 2)
		if len(getReqs(env, "/m2/v1/responses")) != 0 || len(getReqs(env, "/m1/v1/responses")) != m1Before+1 {
			t.Fatalf("P1-5 next omitted-model send routed wrong: m1=%d m2=%d", len(getReqs(env, "/m1/v1/responses")), len(getReqs(env, "/m2/v1/responses")))
		}

		// Control 1: User selects m3 while a rejected m2 steer is queued -> m3 must NOT be overwritten; subsequent omitted-ModelID Send goes to m3!
		started2 := make(chan struct{})
		release2 := make(chan struct{})
		env.gateMu.Lock()
		env.gateStarted = started2
		env.gateRelease = release2
		env.gateMu.Unlock()
		_, _ = env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "m1 running 2"})
		<-started2
		_, _ = env.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID:       sid,
			ClientMessageID: "p15-steer-m2-ctrl",
			ModelID:         "api:t3-m2",
			Text:            strings.Repeat("测", 71_000),
		})
		if err := env.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: "api:t3-m3"}); err != nil {
			t.Fatal(err)
		}
		setGlobal(t, env.bundle, strings.Repeat("NEW_RULE", 3600))
		close(release2)
		deadline2 := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline2) {
			if env.sink.hasErrorWithClientID(session.ErrCodeTurnOversize, "p15-steer-m2-ctrl") {
				det2, dErr := env.bundle.Session.Open(ctx, sid)
				if dErr == nil && det2.Catalog.RunState != "working" {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		setGlobal(t, env.bundle, "")
		if ackM3, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "should use m3"}); err != nil || !ackM3.Accepted {
			t.Fatalf("P1-5 control m3 send: (%+v, %v)", ackM3, err)
		}
		waitTurn(t, env.bundle, sid, 4)
		if len(getReqs(env, "/m3/v1/responses")) != 1 || len(getReqs(env, "/m2/v1/responses")) != 0 {
			t.Fatalf("P1-5 control m3 selection was clobbered: m3=%d m2=%d", len(getReqs(env, "/m3/v1/responses")), len(getReqs(env, "/m2/v1/responses")))
		}

		// Control 2 & 3: Cancel queued steer targeting m2 keeps session on m3; then normal accepted steer targeting m2 switches cleanly to m2.
		started3 := make(chan struct{})
		release3 := make(chan struct{})
		env.gateMu.Lock()
		env.gateStarted = started3
		env.gateRelease = release3
		env.gateMu.Unlock()
		_, _ = env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "m3 running"})
		<-started3
		_, _ = env.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID:       sid,
			ClientMessageID: "p15-cancel-m2",
			ModelID:         "api:t3-m2",
			Text:            "cancelled m2 steer",
		})
		_, _ = env.bundle.Session.Cancel(ctx, sid, []string{"p15-cancel-m2"})
		close(release3)
		time.Sleep(60 * time.Millisecond)
		if eff := sObj.EffectiveTarget().ModelID; eff != "api:t3-m3" {
			t.Fatalf("P1-5 cancelled steer polluted EffectiveTarget: got %q, want api:t3-m3", eff)
		}

		// Normal accepted steer to m2 switches cleanly to m2!
		started4 := make(chan struct{})
		release4 := make(chan struct{})
		env.gateMu.Lock()
		env.gateStarted = started4
		env.gateRelease = release4
		env.gateMu.Unlock()
		_, _ = env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "m3 before valid switch"})
		<-started4
		_, _ = env.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID:       sid,
			ClientMessageID: "p15-ok-m2",
			ModelID:         "api:t3-m2",
			Text:            "valid switch to m2",
		})
		close(release4)
		deadline4 := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline4) {
			if len(getReqs(env, "/m2/v1/responses")) == 1 {
				det4, dErr := env.bundle.Session.Open(ctx, sid)
				if dErr == nil && det4.Catalog.RunState != "working" {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		if len(getReqs(env, "/m2/v1/responses")) != 1 {
			t.Fatalf("P1-5 valid steer switch to m2 did not execute: m2=%d", len(getReqs(env, "/m2/v1/responses")))
		}
		if hdr4, _ := sObj.Header(); hdr4.ModelID != "api:t3-m2" {
			t.Fatalf("P1-5 valid steer switch expected header=api:t3-m2, got %q", hdr4.ModelID)
		}
	})
}

// TestP41ThirdReviewBatch2_P11 encodes the baseline-failing P1-1 pure-text compaction-reassembly oversize counterexample
// plus controls (exact L vs L+1, compactable short question, auto-compact disabled, and attachment straddling real RoleUser split).
// TestP41ThirdReviewBatch2_P11 固化第 2 批 P1-1 纯文本压缩后开场重建超限反例与真实切点对照测试。
func TestP41ThirdReviewBatch2_P11(t *testing.T) {
	t.Setenv("WITTYCODE_OFFLINE", "1")
	ctx := context.Background()

	var mu sync.Mutex
	var reqs []recordedHTTPReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, recordedHTTPReq{Path: r.URL.Path, Headers: r.Header.Clone(), Body: append([]byte(nil), body...)})
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"ok summary\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\"}}\n\n")
	}))
	defer srv.Close()

	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = dl.EnsureBaseDirs()
	box, _ := provider.NewSecretBox(dl.AuthDir())
	t.Cleanup(func() { box.Close() })
	httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 10 * time.Second})
	apiCli := api.New(api.Config{ModelsFile: dl.AuthModelsFile(), SidecarFile: dl.AuthProvidersFile(), HTTP: httpCli, SecretBox: box})
	_ = apiCli.SaveModels(api.ModelsDocument{
		CustomModels: []api.RawModelRecord{
			{ID: "p11-32k", Model: "custom-32k", Provider: "openai", BaseURL: srv.URL + "/v1", APIKey: "sk-32", MaxContextLimit: 32_000},
		},
	})
	sw := provider.NewSwitcher()
	sw.RegisterStream("api", apiCli)
	mgr, _ := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
	t.Cleanup(func() { _ = mgr.Close() })
	bundle, _ := service.NewBundle(service.Deps{Local: dl, Sessions: mgr, Switcher: sw, SecretBox: box, Events: noopSink{}, Window: autoConfirmWindow{}})
	t.Cleanup(func() { bundle.Close() })

	reqCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(reqs)
	}
	waitTurn := func(sid string, want uint32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil && det.Catalog.TurnCount >= want && det.Catalog.RunState != "working" {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not reach turn %d", sid, want)
	}
	setGlobal := func(rule string) {
		prefs, _ := bundle.Settings.RuntimePrefs()
		prefs.GlobalAgentsMd = rule
		prefs.GlobalAgentsMdCleared = rule == ""
		_, _ = bundle.Settings.UpdateRuntimePrefs(prefs)
	}

	// Exact P1-1 counterexample: 32k window, Turn 1 rule="short" + 12,000 "p", Turn 2 rule="GLOBAL_V2"+13,000 "x" + "hello",
	// Turns 3..5 "next", Turn 6 pure text 16,900 "题" -> must ask BEFORE compacting (0 summary, 0 formal, CompactionUpTo=0).
	t.Run("P1_1_PureTextPostCompactionOpeningOversize", func(t *testing.T) {
		setGlobal("short")
		sDTO, err := bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P11", ModelID: "api:p11-32k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sDTO.Catalog.SessionID

		if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: strings.Repeat("p", 12_000)}); err != nil || !ack.Accepted {
			t.Fatalf("P1-1 T1: (%+v, %v)", ack, err)
		}
		waitTurn(sid, 1)

		setGlobal("GLOBAL_V2\n" + strings.Repeat("x", 13_000))
		if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "hello"}); err != nil || !ack.Accepted {
			t.Fatalf("P1-1 T2: (%+v, %v)", ack, err)
		}
		waitTurn(sid, 2)

		for i := 3; i <= 5; i++ {
			if ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "next"}); err != nil || !ack.Accepted {
				t.Fatalf("P1-1 T%d: (%+v, %v)", i, ack, err)
			}
			waitTurn(sid, uint32(i))
		}

		sObj, _ := mgr.Open(ctx, core.SessionID(sid))
		hdrBefore, _ := sObj.Header()
		callsBefore := reqCount()

		q16900 := strings.Repeat("题", 16_900)
		ack, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: q16900})
		if err != nil {
			t.Fatalf("P1-1 T6 precheck err: %v", err)
		}
		if ack.Accepted || !ack.NeedsOversizeConfirm || ack.OversizeReason != "tokens" || ack.LimitTokens != 27200 || ack.EstimatedTokens <= 27200 {
			t.Fatalf("P1-1 T6 pure-text expected post-compaction oversize confirm (>27200), got %+v", ack)
		}
		if reqCount() != callsBefore {
			t.Fatalf("P1-1 T6 precheck must make 0 summary and 0 formal calls, got +%d", reqCount()-callsBefore)
		}
		hdrAfterCheck, _ := sObj.Header()
		if hdrAfterCheck.CompactionUpTo != hdrBefore.CompactionUpTo {
			t.Fatalf("P1-1 T6 precheck mutated CompactionUpTo: %d -> %d", hdrBefore.CompactionUpTo, hdrAfterCheck.CompactionUpTo)
		}

		// Control: auto-compact disabled -> Turn 6 does NOT trigger compaction, current fixed+turn <= 27,200 -> accepted cleanly without confirm?
		// Test on a cloned fork so we keep the main session pristine for ForceSend!
		forkDTO, err := bundle.Session.Fork(ctx, service.ForkSessionReq{SessionID: sid})
		if err != nil {
			t.Fatal(err)
		}
		// Note: Fork starts with clean PromptState, so test disabled auto-compact by sending with CompactAuto=false on main AFTER testing short compactable turn on fork.
		compactOff := false
		ackOff, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: q16900, CompactAuto: &compactOff})
		if err != nil || !ackOff.Accepted || ackOff.NeedsOversizeConfirm {
			t.Fatalf("P1-1 control CompactAuto=false should accept without post-compaction confirm, got (%+v, %v)", ackOff, err)
		}
		waitTurn(sid, 6)
		if reqCount() != callsBefore+1 {
			t.Fatalf("P1-1 CompactAuto=false expected strictly 1 formal call, got +%d", reqCount()-callsBefore)
		}

		// Control: ForceSend=true on fresh P1-1 session -> strictly 1 formal call, 0 summary calls, CompactionUpTo=0.
		setGlobal("short")
		sForceDTO, _ := bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P11Force", ModelID: "api:p11-32k"})
		sidF := sForceDTO.Catalog.SessionID
		_, _ = bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidF, Text: strings.Repeat("p", 12_000)})
		waitTurn(sidF, 1)
		setGlobal("GLOBAL_V2\n" + strings.Repeat("x", 13_000))
		_, _ = bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidF, Text: "hello"})
		waitTurn(sidF, 2)
		for i := 3; i <= 5; i++ {
			_, _ = bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidF, Text: "next"})
			waitTurn(sidF, uint32(i))
		}
		fCallsBefore := reqCount()
		ackF, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidF, Text: q16900, ForceSend: true})
		if err != nil || !ackF.Accepted {
			t.Fatalf("P1-1 ForceSend: (%+v, %v)", ackF, err)
		}
		waitTurn(sidF, 6)
		if reqCount() != fCallsBefore+1 {
			t.Fatalf("P1-1 ForceSend expected strictly 1 formal call (0 summary), got +%d", reqCount()-fCallsBefore)
		}
		sFObj, _ := mgr.Open(ctx, core.SessionID(sidF))
		if fHdr, _ := sFObj.Header(); fHdr.CompactionUpTo != 0 {
			t.Fatalf("P1-1 ForceSend must keep CompactionUpTo=0, got %d", fHdr.CompactionUpTo)
		}

		// Control: Short question that fits after compaction still sends and compacts cleanly!
		if ackShort, err := bundle.Session.Send(ctx, service.SendTurnReq{SessionID: forkDTO.Catalog.SessionID, Text: "short question"}); err != nil || !ackShort.Accepted {
			t.Fatalf("P1-1 compactable short question should send cleanly, got (%+v, %v)", ackShort, err)
		}
		waitTurn(forkDTO.Catalog.SessionID, 6)
	})
}

// TestP41ThirdReviewBatch3_P21_P14_P22 encodes baseline-failing tests for P2-1 (literal <file> user text on Retry),
// P1-4 (strict UTF-8 cache SHA-256 verification before re-inlining), and P2-2 (partial doc NextFileID continuity across Retry).
// TestP41ThirdReviewBatch3_P21_P14_P22 固化第 3 批 P2-1（用户示例标签透传）、P1-4（缓存字节验真防篡改）与 P2-2（部分文档重试编号连续）测试。
func TestP41ThirdReviewBatch3_P21_P14_P22(t *testing.T) {
	t.Setenv("WITTYCODE_OFFLINE", "1")
	ctx := context.Background()

	type respItem struct {
		Role    string `json:"role"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	type respPayload struct {
		Input []respItem `json:"input"`
	}
	itemText := func(it respItem) string {
		var parts []string
		for _, c := range it.Content {
			parts = append(parts, c.Text)
		}
		return strings.Join(parts, "\n")
	}

	type b3Env struct {
		dl           *core.DataLocal
		mgr          *session.Manager
		bundle       *service.Bundle
		srv          *httptest.Server
		mu           sync.Mutex
		reqs         []recordedHTTPReq
		failNextResp atomic.Bool
	}
	newB3Env := func(t *testing.T, existingRoot string) *b3Env {
		t.Helper()
		env := &b3Env{}
		env.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			env.mu.Lock()
			env.reqs = append(env.reqs, recordedHTTPReq{Path: r.URL.Path, Headers: r.Header.Clone(), Body: append([]byte(nil), body...)})
			env.mu.Unlock()
			if env.failNextResp.Swap(false) {
				http.Error(w, `{"error":{"message":"injected 500"}}`, http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"ok\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\"}}\n\n")
		}))
		t.Cleanup(env.srv.Close)

		root := existingRoot
		if root == "" {
			root = t.TempDir()
		}
		dl, _ := core.NewDataLocal(root)
		_ = dl.EnsureBaseDirs()
		box, _ := provider.NewSecretBox(dl.AuthDir())
		t.Cleanup(func() { box.Close() })
		httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 10 * time.Second})
		apiCli := api.New(api.Config{ModelsFile: dl.AuthModelsFile(), SidecarFile: dl.AuthProvidersFile(), HTTP: httpCli, SecretBox: box})
		_ = apiCli.SaveModels(api.ModelsDocument{
			CustomModels: []api.RawModelRecord{
				{ID: "b3-128k", Model: "gpt-b3", Provider: "openai", BaseURL: env.srv.URL + "/v1", APIKey: "sk-b3", MaxContextLimit: 128_000},
				{ID: "b3-32k", Model: "gpt-small", Provider: "openai", BaseURL: env.srv.URL + "/small/v1", APIKey: "sk-b3", MaxContextLimit: 32_000},
			},
		})
		sw := provider.NewSwitcher()
		sw.RegisterStream("api", apiCli)
		mgr, _ := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
		t.Cleanup(func() { _ = mgr.Close() })
		bundle, _ := service.NewBundle(service.Deps{Local: dl, Sessions: mgr, Switcher: sw, SecretBox: box, Events: noopSink{}, Window: autoConfirmWindow{}})
		t.Cleanup(func() { bundle.Close() })
		env.dl = dl
		env.mgr = mgr
		env.bundle = bundle
		manualRetryFixture(t, bundle)
		return env
	}
	getReqs := func(env *b3Env) []recordedHTTPReq {
		env.mu.Lock()
		defer env.mu.Unlock()
		return append([]recordedHTTPReq(nil), env.reqs...)
	}
	waitTurn := func(t *testing.T, bundle *service.Bundle, sid string, want uint32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		var last service.SessionDetailDTO
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil {
				last = det
				if det.Catalog.TurnCount >= want && det.Catalog.RunState != "working" {
					return
				}
				if det.Catalog.RunState == "error" && det.PendingTurn != nil {
					t.Fatalf("session %s hit error waiting for turn %d: %q", sid, want, det.PendingTurn.Turn.ErrorText)
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not reach turn %d (state=%q turns=%d)", sid, want, last.Catalog.RunState, last.Catalog.TurnCount)
	}
	waitError := func(t *testing.T, bundle *service.Bundle, sid string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil && det.Catalog.RunState == "error" && det.PendingTurn != nil {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not enter error state", sid)
	}

	t.Run("CloseoutRetryWindow", func(t *testing.T) {
		env := newB3Env(t, "")
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Budget", ModelID: "api:b3-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		env.failNextResp.Store(true)
		ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid, Text: strings.Repeat("测", 20000),
			Attachments: []service.AttachmentDTO{{Name: "keep.txt", TextContent: "KEEP_BODY_140"}},
		})
		if err != nil || !ack.Accepted {
			t.Fatal(ack, err)
		}
		waitError(t, env.bundle, sid)
		path, err := env.dl.SessionHotCache(core.SessionID(sid))
		if err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rq := service.RetryTurnReq{PendingTurnID: pendingID(t, env.bundle, sid), SessionID: sid, ModelID: "api:b3-32k", StripAttachments: true}
		ack, err = env.bundle.Session.Retry(ctx, rq)
		if err != nil || ack.Accepted || !ack.NeedsOversizeConfirm || ack.LimitTokens != 27200 || ack.EstimatedTokens <= 27200 {
			t.Fatalf("expected synchronous retry confirmation, got %+v %v", ack, err)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) || len(getReqs(env)) != 1 {
			t.Fatal("preview changed original turn or sent a request")
		}
		d, err := env.bundle.Session.Open(ctx, sid)
		if err != nil || d.PendingTurn == nil || !d.PendingTurn.HasAttachments || d.Catalog.ModelID != "api:b3-128k" || d.Catalog.RunState != "error" {
			t.Fatalf("lost pending turn: %+v %v", d.Catalog, err)
		}
		if ack.RetryVersion == "" {
			t.Fatal("missing retry version")
		}
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()
		env = newB3Env(t, root)
		d, err = env.bundle.Session.Open(ctx, sid)
		if err != nil || d.PendingTurn == nil || !d.PendingTurn.HasAttachments {
			t.Fatal("cancelled text-only retry lost attachments after restart", err)
		}
		rq.PendingTurnID = pendingID(t, env.bundle, sid)
		rq.StripAttachments = false
		ack, err = env.bundle.Session.Retry(ctx, rq)
		if err != nil || !ack.NeedsOversizeConfirm || ack.LargestAttachment != "keep.txt" {
			t.Fatal("retry with attachments must ask again", ack, err)
		}
		env.failNextResp.Store(true)
		rq.RetryVersion = ack.RetryVersion
		rq.ForceSend = true
		if ack, err := env.bundle.Session.Retry(ctx, rq); err != nil || !ack.Accepted {
			t.Fatal(ack, err)
		}
		waitError(t, env.bundle, sid)
		calls := getReqs(env)
		if len(calls) != 1 || !bytes.Contains(calls[0].Body, []byte("KEEP_BODY_140")) {
			t.Fatal("expected one attempt with the original attachment")
		}
		if ack, err := env.bundle.Session.Retry(ctx, rq); !errors.Is(err, session.ErrNoPendingTurn) || ack.Accepted {
			t.Fatalf("stale confirmation accepted: %+v %v", ack, err)
		}
		rq.PendingTurnID = pendingID(t, env.bundle, sid)
		rq.RetryVersion = ""
		rq.ForceSend = false
		rq.StripAttachments = true
		ack, err = env.bundle.Session.Retry(ctx, rq)
		if err != nil || !ack.NeedsOversizeConfirm || ack.LargestAttachment != "" || len(getReqs(env)) != 1 {
			t.Fatal("force flag leaked or strip ignored", ack, err)
		}
		rq.ForceSend = true
		rq.RetryVersion = ack.RetryVersion
		if ack, err := env.bundle.Session.Retry(ctx, rq); err != nil || !ack.Accepted {
			t.Fatal(ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)
		calls = getReqs(env)
		if len(calls) != 2 || bytes.Contains(calls[1].Body, []byte("KEEP_BODY_140")) {
			t.Fatal("text-only retry included attachment or sent more than once")
		}
		d, err = env.bundle.Session.Open(ctx, sid)
		if err != nil || d.PendingTurn != nil || d.Catalog.TurnCount != 1 {
			t.Fatal("retry duplicated history", d.Catalog, err)
		}
	})

	t.Run("CloseoutRetryReinline", func(t *testing.T) {
		env := newB3Env(t, "")
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Reinline", ModelID: "api:b3-128k"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		body := strings.Repeat("测", 20000)
		for i := 1; i <= 6; i++ {
			req := service.SendTurnReq{SessionID: sid, Text: fmt.Sprintf("message %d", i)}
			if i == 1 || i == 6 {
				req.Attachments = []service.AttachmentDTO{{Name: "body.txt", TextContent: body}}
			}
			env.failNextResp.Store(i == 6)
			if ack, err := env.bundle.Session.Send(ctx, req); err != nil || !ack.Accepted {
				t.Fatal(i, ack, err)
			}
			if i < 6 {
				waitTurn(t, env.bundle, sid, uint32(i))
			}
		}
		waitError(t, env.bundle, sid)
		s, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdr, _ := s.Header()
		rq := service.RetryTurnReq{PendingTurnID: pendingID(t, env.bundle, sid), SessionID: sid, ModelID: "api:b3-32k"}
		ack, err := env.bundle.Session.Retry(ctx, rq)
		after, _ := s.Header()
		if err != nil || !ack.NeedsOversizeConfirm || ack.LargestAttachment != "body.txt" ||
			ack.LargestTokens <= 27200 || len(getReqs(env)) != 6 || hdr.CompactionUpTo != after.CompactionUpTo {
			t.Fatal("projected eviction must ask before summarizing", ack, err)
		}
		rq.ForceSend = true
		rq.RetryVersion = ack.RetryVersion
		if ack, err := env.bundle.Session.Retry(ctx, rq); err != nil || !ack.Accepted {
			t.Fatal(ack, err)
		}
		waitTurn(t, env.bundle, sid, 6)
		calls := getReqs(env)
		if len(calls) != 7 || bytes.Count(calls[6].Body, []byte(body)) != 1 {
			t.Fatal("confirmed retry must skip summary and preserve a single visible body")
		}
	})

	t.Run("RegressionLegacyPartialRetry", func(t *testing.T) {
		for _, strip := range []bool{false, true} {
			env := newB3Env(t, "")
			dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Legacy partial", ModelID: "api:b3-128k"})
			if err != nil {
				t.Fatal(err)
			}
			sid := dto.Catalog.SessionID
			env.failNextResp.Store(true)
			ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
				SessionID: sid, Text: "read partial", Attachments: []service.AttachmentDTO{
					{Name: "notes.pdf", TextContent: "PARTIAL_PDF_A", Partial: true, PartialReason: "truncated"},
				},
			})
			if err != nil || !ack.Accepted {
				t.Fatal(ack, err)
			}
			waitError(t, env.bundle, sid)
			path, err := env.dl.SessionHotCache(core.SessionID(sid))
			if err != nil {
				t.Fatal(err)
			}
			root := env.dl.Root()
			env.bundle.Close()
			_ = env.mgr.Close()
			// 015ec9f serialized NextFileID, but omitted refs for partial documents.
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var hot session.HotCache
			if err := json.Unmarshal(raw, &hot); err != nil {
				t.Fatal(err)
			}
			if hot.PromptState == nil || hot.PromptState.NextFileID != 2 {
				t.Fatal("missing pending counter")
			}
			hot.AttachmentRefs = nil
			raw, err = json.Marshal(hot)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			env2 := newB3Env(t, root)
			ack, err = env2.bundle.Session.Retry(ctx, service.RetryTurnReq{
				PendingTurnID:    pendingID(t, env2.bundle, sid),
				SessionID:        sid,
				StripAttachments: strip,
			})
			if err != nil || !ack.Accepted {
				t.Fatal(ack, err)
			}
			waitTurn(t, env2.bundle, sid, 1)
			ack, err = env2.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "read new", Attachments: []service.AttachmentDTO{{Name: "new.txt", TextContent: "FULL_B"}}})
			if err != nil || !ack.Accepted {
				t.Fatal(ack, err)
			}
			waitTurn(t, env2.bundle, sid, 2)
			s, _ := env2.mgr.Open(ctx, core.SessionID(sid))
			h, _ := s.Header()
			want := 2
			if strip {
				want = 1
			}
			if h.PromptState == nil || len(h.PromptState.SeenAttachments) != 1 || h.PromptState.NextFileID != want+1 {
				t.Fatalf("strip=%v: expected only new.txt registered and NextFileID=%d", strip, want+1)
			}
			for _, att := range h.PromptState.SeenAttachments {
				if att.ID != want || att.Name != "new.txt" {
					t.Fatalf("strip=%v: %+v", strip, att)
				}
			}
		}
	})

	// P2-1: Plain user text starting with `<file name="demo.txt" /> ...` must retry verbatim without being treated as an attachment.
	t.Run("P2_1_RetryLiteralFileTagUserTextNotAttachment", func(t *testing.T) {
		env := newB3Env(t, "")
		sDTO, _ := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P21", ModelID: "api:b3-128k"})
		sid := sDTO.Catalog.SessionID

		literalQ := `<file name="demo.txt" /> 这个标签有什么用？`
		env.failNextResp.Store(true)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: literalQ}); err != nil || !ack.Accepted {
			t.Fatalf("P2-1 T1: (%+v, %v)", ack, err)
		}
		waitError(t, env.bundle, sid)

		if ack, err := env.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID: pendingID(t, env.bundle, sid),
			SessionID:     sid,
		}); err != nil || !ack.Accepted {
			t.Fatalf("P2-1 Retry: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)

		reqs := getReqs(env)
		var p respPayload
		_ = json.Unmarshal(reqs[len(reqs)-1].Body, &p)
		gotUser := itemText(p.Input[len(p.Input)-1])
		if gotUser != literalQ {
			t.Fatalf("P2-1 retried user text mutated: got %q, want %q", gotUser, literalQ)
		}
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		if hdr, _ := sObj.Header(); hdr.PromptState != nil && len(hdr.PromptState.SeenAttachments) != 0 {
			t.Fatalf("P2-1 literal user text must not register attachments: %+v", hdr.PromptState.SeenAttachments)
		}

		// Control: standalone fake tag `<file name="demo.txt" />` + real attachment alongside literal example tag!
		realBody := []byte("REAL_ATTACHMENT_BODY_P21")
		env.failNextResp.Store(true)
		_, _ = env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      `<file name="fake.txt" />`,
			Attachments: []service.AttachmentDTO{{
				Name:      "real.txt",
				RawBase64: base64.StdEncoding.EncodeToString(realBody),
				OrigBytes: len(realBody),
			}},
		})
		waitError(t, env.bundle, sid)
		_, _ = env.bundle.Session.Retry(ctx, service.RetryTurnReq{PendingTurnID: pendingID(t, env.bundle, sid), SessionID: sid})
		waitTurn(t, env.bundle, sid, 2)
		reqs2 := getReqs(env)
		var p2 respPayload
		_ = json.Unmarshal(reqs2[len(reqs2)-1].Body, &p2)
		u2 := itemText(p2.Input[len(p2.Input)-1])
		if !strings.Contains(u2, "REAL_ATTACHMENT_BODY_P21") || !strings.Contains(u2, `<file name="fake.txt" />`) {
			t.Fatalf("P2-1 mixed real attachment + literal tag mismatch:\n%s", u2)
		}
	})

	// P1-4: Tampered cache bytes (replaced with NEWER_WRONG_CACHE_BYTES) MUST be rejected on Retry before sending; restoring valid cache allows Retry; UTF-16/GB18030/CRLF verified via CacheSHA256!
	t.Run("P1_4_RetryRejectsTamperedCacheBytesAndVerifiesGB18030CRLF", func(t *testing.T) {
		env := newB3Env(t, "")
		sDTO, _ := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P14", ModelID: "api:b3-128k"})
		sid := sDTO.Catalog.SessionID

		// GB18030 + CRLF + indentation + trailing newline: raw SHA != UTF-8 cache SHA!
		gbCRLF := append([]byte("    "), append([]byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB1, 0xA8, 0xB8, 0xE6}, []byte("\r\n    ORIGINAL_TRUSTED_LINE\r\n")...)...)
		attA := service.AttachmentDTO{
			Name:      "report.txt",
			RawBase64: base64.StdEncoding.EncodeToString(gbCRLF),
			OrigBytes: len(gbCRLF),
		}

		_, _ = env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "p14 t1", Attachments: []service.AttachmentDTO{attA}})
		waitTurn(t, env.bundle, sid, 1)
		for i := 2; i <= 5; i++ {
			_, _ = env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: fmt.Sprintf("p14 filler %d %s", i, strings.Repeat("k", 100))})
			waitTurn(t, env.bundle, sid, uint32(i))
		}

		// Turn 6 re-attaches A and fails.
		env.failNextResp.Store(true)
		_, _ = env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "p14 t6 fail", Attachments: []service.AttachmentDTO{attA}})
		waitError(t, env.bundle, sid)

		// Manual compact evicts Turn 1.
		if cRes, cErr := env.bundle.Session.Compact(ctx, service.CompactSessionReq{SessionID: sid}); cErr != nil || !cRes.Compacted {
			t.Fatalf("P1-4 Compact: (%+v, %v)", cRes, cErr)
		}

		// Locate cache file and tamper its bytes with NEWER_WRONG_CACHE_BYTES!
		sObj, _ := env.mgr.Open(ctx, core.SessionID(sid))
		hdr, _ := sObj.Header()
		var cachePath string
		for _, sa := range hdr.PromptState.SeenAttachments {
			cachePath = sa.Path
		}
		goodCacheBytes, err := os.ReadFile(cachePath)
		if err != nil {
			t.Fatalf("P1-4 read cache file %q: %v", cachePath, err)
		}
		if err := os.WriteFile(cachePath, []byte("NEWER_WRONG_CACHE_BYTES"), 0o600); err != nil {
			t.Fatal(err)
		}

		callsBeforeTamperRetry := len(getReqs(env))
		if ack, err := env.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID: pendingID(t, env.bundle, sid),
			SessionID:     sid,
			ForceSend:     true,
		}); err == nil || ack.Accepted {
			t.Fatal("force must not bypass tamper checks", ack)
		}
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			det, dErr := env.bundle.Session.Open(ctx, sid)
			if dErr == nil && det.Catalog.RunState == "error" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if len(getReqs(env)) != callsBeforeTamperRetry {
			t.Fatalf("P1-4 Retry with tampered cache MUST NOT send request! Sent +%d calls", len(getReqs(env))-callsBeforeTamperRetry)
		}

		// Restore valid cache bytes -> Retry MUST now succeed with id="1", preserved indentation, trailing newline, and decoded Chinese!
		if err := os.WriteFile(cachePath, goodCacheBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if ack, err := env.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID: pendingID(t, env.bundle, sid),
			SessionID:     sid,
		}); err != nil || !ack.Accepted {
			t.Fatalf("P1-4 Retry after cache restore: (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 6)
		reqs := getReqs(env)
		var pGood respPayload
		_ = json.Unmarshal(reqs[len(reqs)-1].Body, &pGood)
		uGood := itemText(pGood.Input[len(pGood.Input)-1])
		if !strings.Contains(uGood, `id="1"`) || !strings.Contains(uGood, "    中文报告\n    ORIGINAL_TRUSTED_LINE\n\n</file>") {
			t.Fatalf("P1-4 restored Retry missing verified GB18030 body/indent/newline:\n%q", uGood)
		}
		if strings.Contains(uGood, "NEWER_WRONG_CACHE_BYTES") {
			t.Fatalf("P1-4 leaked tampered cache bytes")
		}
	})

	// P2-2: Partial extracted doc failing on Turn 1 -> Retry succeeds -> NextFileID must advance to 2 so next b.txt gets id="2", while partial doc stays out of SeenAttachments.
	t.Run("P2_2_PartialDocumentRetryAdvancesNextFileID", func(t *testing.T) {
		env := newB3Env(t, "")
		sDTO, _ := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P22", ModelID: "api:b3-128k"})
		sid := sDTO.Catalog.SessionID

		env.failNextResp.Store(true)
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      "read partial pdf",
			Attachments: []service.AttachmentDTO{{
				Name:          "notes.pdf",
				TextContent:   "first 160 streams content",
				Partial:       true,
				PartialReason: "PDF parser limit reached (160/170 streams)",
			}},
		}); err != nil || !ack.Accepted {
			t.Fatalf("P2-2 T1: (%+v, %v)", ack, err)
		}
		waitError(t, env.bundle, sid)

		// Restart before Retry!
		root := env.dl.Root()
		env.bundle.Close()
		_ = env.mgr.Close()
		env2 := newB3Env(t, root)

		if ack, err := env2.bundle.Session.Retry(ctx, service.RetryTurnReq{
			PendingTurnID: pendingID(t, env2.bundle, sid),
			SessionID:     sid,
		}); err != nil || !ack.Accepted {
			t.Fatalf("P2-2 Retry: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 1)

		sObj, _ := env2.mgr.Open(ctx, core.SessionID(sid))
		hdr1, _ := sObj.Header()
		if hdr1.PromptState == nil || hdr1.PromptState.NextFileID != 2 || len(hdr1.PromptState.SeenAttachments) != 0 {
			t.Fatalf("P2-2 after partial Retry expected NextFileID=2 len(Seen)=0, got %+v", hdr1.PromptState)
		}

		// Next full text attachment b.txt MUST get id="2" (not id="1")!
		bBytes := []byte("FULL_DOC_B_BODY")
		if ack, err := env2.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      "now read b.txt",
			Attachments: []service.AttachmentDTO{{
				Name:      "b.txt",
				RawBase64: base64.StdEncoding.EncodeToString(bBytes),
				OrigBytes: len(bBytes),
			}},
		}); err != nil || !ack.Accepted {
			t.Fatalf("P2-2 T2 b.txt: (%+v, %v)", ack, err)
		}
		waitTurn(t, env2.bundle, sid, 2)
		reqs2 := getReqs(env2)
		var pB respPayload
		_ = json.Unmarshal(reqs2[len(reqs2)-1].Body, &pB)
		uB := itemText(pB.Input[len(pB.Input)-1])
		if !strings.Contains(uB, `id="2"`) || strings.Contains(uB, `id="1"`) {
			t.Fatalf("P2-2 b.txt after partial Retry expected id=2, got:\n%s", uB)
		}
	})
}

// TestP41ThirdReviewBatch4_Interface_P12_P13 encodes baseline-failing tests for the provider.Request 9-field neutral contract,
// P1-2 (ACP same-turn two filenames sharing one body), and P1-3 (ACP dual-path conservative precheck for resume-fallback & same-profile switch).
// TestP41ThirdReviewBatch4_Interface_P12_P13 固化第 4 批中立接口 9 字段契约、P1-2 同轮双文件名去重与 P1-3 ACP 双路径保守预检反例测试。
func TestP41ThirdReviewBatch4_Interface_P12_P13(t *testing.T) {
	t.Setenv("WITTYCODE_OFFLINE", "1")
	ctx := context.Background()

	// Interface contract: provider.Request must have the exact 9 baseline fields in order (no FreshFallback field).
	t.Run("Interface_ProviderRequestExactNineFields", func(t *testing.T) {
		rt := reflect.TypeOf(provider.Request{})
		wantFields := []string{
			"ModelID", "Instructions", "Messages", "Tools", "Effort",
			"SessionID", "ServiceTier", "WorkingDir", "Shape",
		}
		if rt.NumField() != len(wantFields) {
			var got []string
			for i := 0; i < rt.NumField(); i++ {
				got = append(got, rt.Field(i).Name)
			}
			t.Fatalf("provider.Request field count = %d (%v), want exact %d (%v)", rt.NumField(), got, len(wantFields), wantFields)
		}
		for i, want := range wantFields {
			if got := rt.Field(i).Name; got != want {
				t.Fatalf("provider.Request field[%d] = %q, want %q", i, got, want)
			}
		}
	})

	type b4Env struct {
		dl             *core.DataLocal
		mgr            *session.Manager
		bundle         *service.Bundle
		acpLogPath     string
		failResumeOnce string
		failPromptOnce string
		sw             *provider.Switcher
	}
	newB4Env := func(t *testing.T) *b4Env {
		t.Helper()
		dl, _ := core.NewDataLocal(t.TempDir())
		_ = dl.EnsureBaseDirs()
		box, _ := provider.NewSecretBox(dl.AuthDir())
		t.Cleanup(func() { box.Close() })
		acpDir := t.TempDir()
		logPath := filepath.Join(acpDir, "acp_log.jsonl")
		failResume := filepath.Join(acpDir, "fail_resume.flag")
		acpHost := acp.New(acp.Config{
			RemoteSessionFile: dl.CacheACPSessionsFile(),
			Profiles: []acp.Profile{{
				ID:           "fake",
				Name:         "FakeACP",
				ExplicitPath: os.Args[0],
				Args:         []string{"-test.run=^TestP41ACPHelperProcess$"},
				Env: []string{
					"WITTY_P41_ACP_HELPER=1",
					"WITTY_P41_ACP_LOG=" + logPath,
					"WITTY_P41_ACP_FAIL_RESUME_ONCE=" + failResume,
					"WITTY_P41_ACP_FAIL_PROMPT_ONCE=" + failResume + ".prompt",
				},
				ProtocolVersion: 1,
			}},
		})
		sw := provider.NewSwitcher()
		sw.RegisterAgent("acp", acpHost)
		mgr, _ := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
		t.Cleanup(func() { _ = mgr.Close() })
		bundle, _ := service.NewBundle(service.Deps{Local: dl, Sessions: mgr, Switcher: sw, SecretBox: box, Events: noopSink{}, Window: autoConfirmWindow{}})
		t.Cleanup(func() { bundle.Close() })
		return &b4Env{sw: sw, failPromptOnce: failResume + ".prompt", dl: dl, mgr: mgr, bundle: bundle, acpLogPath: logPath, failResumeOnce: failResume}
	}
	waitTurn := func(t *testing.T, bundle *service.Bundle, sid string, want uint32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			det, err := bundle.Session.Open(ctx, sid)
			if err == nil && det.Catalog.TurnCount >= want && det.Catalog.RunState != "working" {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("session %s did not reach turn %d", sid, want)
	}
	readACPPrompts := func(t *testing.T, logPath string) [][]string {
		t.Helper()
		raw, err := os.ReadFile(logPath)
		if err != nil {
			return nil
		}
		var out [][]string
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var row struct {
				Method string   `json:"method"`
				Failed bool     `json:"failed"`
				Texts  []string `json:"texts"`
			}
			if json.Unmarshal([]byte(line), &row) == nil && row.Method == "session/prompt" && !row.Failed {
				out = append(out, row.Texts)
			}
		}
		return out
	}
	setGlobal := func(t *testing.T, bundle *service.Bundle, rule string) {
		t.Helper()
		prefs, _ := bundle.Settings.RuntimePrefs()
		prefs.GlobalAgentsMd = rule
		prefs.GlobalAgentsMdCleared = rule == ""
		_, _ = bundle.Settings.UpdateRuntimePrefs(prefs)
	}

	sendACP := func(t *testing.T, env *b4Env, sid string, turn uint32, text string, atts ...service.AttachmentDTO) {
		t.Helper()
		ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid, Text: text, Attachments: atts, ClientMessageID: fmt.Sprintf("regression-%d", turn),
		})
		if err != nil || !ack.Accepted {
			t.Fatal(ack, err)
		}
		waitTurn(t, env.bundle, sid, turn)
	}
	setupHistory := func(t *testing.T, env *b4Env) (string, service.AttachmentDTO) {
		t.Helper()
		setGlobal(t, env.bundle, "")
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Visibility", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		att := service.AttachmentDTO{Name: "a.txt", TextContent: strings.Repeat("A", 12000) + "BODY_A_MIDDLE_CHECK" + strings.Repeat("B", 12000)}
		sendACP(t, env, sid, 1, "read A", att)
		sendACP(t, env, sid, 2, strings.Repeat("x", 70000))
		return sid, att
	}
	t.Run("ACPEffortCache", func(t *testing.T) {
		env := newB4Env(t)
		if err := os.WriteFile(env.acpLogPath+".efforts", []byte("yes"), 0600); err != nil {
			t.Fatal(err)
		}
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{ModelID: "acp:fake", Title: "Efforts", Effort: "low"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		att := service.AttachmentDTO{Name: "rule.txt", TextContent: strings.Repeat("x", 280) + "BODY_ONLY_ONCE"}
		for i, effort := range []string{"low", "high", "low"} {
			if i > 0 {
				req := service.SelectModelReq{SessionID: sid, Effort: effort}
				if i == 2 {
					req.ModelID = "acp:fake"
				}
				if err := env.bundle.Session.SelectModel(ctx, req); err != nil {
					t.Fatal(err)
				}
			}
			sendACP(t, env, sid, uint32(i+1), "read", att)
		}
		raw, err := os.ReadFile(env.acpLogPath)
		if err != nil {
			t.Fatal(err)
		}
		var levels []string
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var rec struct {
				Method string
				Params struct {
					ConfigID string
					Value    string
				}
			}
			if err := json.Unmarshal(line, &rec); err != nil {
				t.Fatal(err)
			}
			if rec.Params.ConfigID == "thought_level" {
				levels = append(levels, rec.Params.Value)
			}
		}
		if strings.Join(levels, ",") != "low,high,low" || bytes.Count(raw, []byte("session/new")) != 1 ||
			bytes.Count(raw, []byte("session/resume")) != 2 || bytes.Count(raw, []byte("BODY_ONLY_ONCE")) != 1 ||
			bytes.Contains(raw, []byte("prompt_update")) {
			t.Fatalf("unstable ACP effort or resume: %v %.620s", levels, raw)
		}
	})
	t.Run("ACPCompactionProjection", func(t *testing.T) {
		for _, kind := range []string{"new", "switch", "steer", "retry", "large", "disabled"} {
			t.Run(kind, func(t *testing.T) {
				env := newB4Env(t)
				setGlobal(t, env.bundle, "")
				dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Projection", ModelID: "acp:fake"})
				if err != nil {
					t.Fatal(err)
				}
				sid := dto.Catalog.SessionID
				att := service.AttachmentDTO{Name: "a.txt", TextContent: strings.Repeat("x", 24000) + "RETAIN_FILE_A"}
				sendACP(t, env, sid, 1, "read A", att)
				sendACP(t, env, sid, 2, "next")
				model := "acp:fake"
				if kind == "switch" || kind == "steer" {
					model = "acp:fake:second"
				}
				win, nt := 32000, 95000
				if kind == "large" {
					win = 48000
					nt = 150000
				}
				req := service.SendTurnReq{SessionID: sid, ModelID: model, Text: strings.Repeat("z", nt), Attachments: []service.AttachmentDTO{att}}
				if kind == "steer" {
					a, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "P41_HOLD_STEER"})
					if err != nil || !a.Accepted {
						t.Fatal(err, a)
					}
					defer os.WriteFile(env.acpLogPath+".release", []byte("go"), 0600)
					for dl := time.Now().Add(5 * time.Second); ; {
						if _, err := os.Stat(env.acpLogPath + ".entered"); err == nil {
							break
						}
						if time.Now().After(dl) {
							t.Fatal("steer gate timed out")
						}
						time.Sleep(10 * time.Millisecond)
					}
					req.ClientMessageID = "over-steer"
				}
				if kind == "retry" {
					if err := os.WriteFile(env.failPromptOnce, []byte("1"), 0600); err != nil {
						t.Fatal(err)
					}
					a, err := env.bundle.Session.Send(ctx, req)
					if err != nil || !a.Accepted {
						t.Fatal(err, a)
					}
					for dl := time.Now().Add(5 * time.Second); ; {
						d, _ := env.bundle.Session.Open(ctx, sid)
						if d.Catalog.RunState == "error" && d.PendingTurn != nil {
							break
						}
						if time.Now().After(dl) {
							t.Fatal("failed turn never appeared")
						}
						time.Sleep(15 * time.Millisecond)
					}
				}
				if model == "acp:fake" {
					env.sw.ClearRemoteSession(sid)
				}
				if err := env.bundle.Session.SelectModel(ctx, service.SelectModelReq{SessionID: sid, ModelID: model, ContextWindow: win}); err != nil {
					t.Fatal(err)
				}
				obj, err := env.mgr.Open(ctx, core.SessionID(sid))
				if err != nil {
					t.Fatal(err)
				}
				before, _ := obj.Header()
				events, _ := os.ReadFile(env.acpLogPath)
				var ack service.SendAckDTO
				switch kind {
				case "steer":
					ack, err = env.bundle.Session.Steer(ctx, req)
				case "retry":
					ack, err = env.bundle.Session.Retry(ctx, service.RetryTurnReq{
						SessionID:     sid,
						PendingTurnID: pendingID(t, env.bundle, sid),
						ModelID:       model,
					})
				case "disabled":
					disabled := false
					req.CompactAuto = &disabled
					ack, err = env.bundle.Session.Send(ctx, req)
					if err != nil || !ack.Accepted {
						t.Fatal(err, ack)
					}
					waitTurn(t, env.bundle, sid, 3)
					h, _ := obj.Header()
					if h.CompactionUpTo != 0 || len(readACPPrompts(t, env.acpLogPath)) != 3 {
						t.Fatal("spurious compaction")
					}
					return
				default:
					ack, err = env.bundle.Session.Send(ctx, req)
				}
				if err != nil || ack.Accepted || !ack.NeedsOversizeConfirm || ack.EstimatedTokens <= ack.LimitTokens || ack.LargestAttachment != "a.txt" {
					t.Fatalf("must ask before automatic compaction: %+v %v", ack, err)
				}
				after, _ := obj.Header()
				more, _ := os.ReadFile(env.acpLogPath)
				if !bytes.Equal(events, more) || before.CompactionUpTo != after.CompactionUpTo || !reflect.DeepEqual(before.PromptState, after.PromptState) {
					t.Fatal("preflight mutated history or contacted ACP")
				}
				if kind == "steer" {
					if obj.State() != session.StateRunning {
						t.Fatal("unconfirmed steer interrupted original")
					}
					_ = os.WriteFile(env.acpLogPath+".release", []byte("go"), 0600)
					waitTurn(t, env.bundle, sid, 3)
				}
				if kind == "new" {
					req.ForceSend = true
					if a, err := env.bundle.Session.Send(ctx, req); err != nil || !a.Accepted {
						t.Fatal(err, a)
					}
					waitTurn(t, env.bundle, sid, 3)
					prompts := readACPPrompts(t, env.acpLogPath)
					h, _ := obj.Header()
					if len(prompts) != 3 || h.CompactionUpTo != 0 || strings.Count(strings.Join(prompts[2], ""), "RETAIN_FILE_A") != 1 {
						t.Fatal("forced send changed history or duplicated body")
					}
				}
			})
		}
	})
	t.Run("RegressionResumeAfterNewNeedsBody", func(t *testing.T) {
		env := newB4Env(t)
		sid, att := setupHistory(t, env)
		if err := os.WriteFile(env.failResumeOnce, []byte("1"), 0600); err != nil {
			t.Fatal(err)
		}
		sendACP(t, env, sid, 3, "next question")
		sendACP(t, env, sid, 4, "look at A again", att)
		sendACP(t, env, sid, 5, "and again", att)
		prompts := readACPPrompts(t, env.acpLogPath)
		if len(prompts) != 5 {
			t.Fatalf("got %d prompts", len(prompts))
		}
		for i, want := range []int{1, 0, 0, 1, 0} {
			body := strings.Join(prompts[i], "")
			if got := strings.Count(body, "BODY_A_MIDDLE_CHECK"); got != want {
				t.Errorf("T%d has %d bodies, want %d", i+1, got, want)
			}
		}
		if !strings.Contains(strings.Join(prompts[4], ""), `reused="true"`) {
			t.Fatal("resumed session did not retain delivered attachment")
		}
	})
	t.Run("RegressionResumeKeepsPreambleBody", func(t *testing.T) {
		env := newB4Env(t)
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Retain", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		att := service.AttachmentDTO{Name: "keep.txt", TextContent: strings.Repeat("A", 200) + "KEPT_FROM_HISTORY"}
		sendACP(t, env, sid, 1, "load", att)
		if err := os.WriteFile(env.failResumeOnce, []byte("1"), 0600); err != nil {
			t.Fatal(err)
		}
		sendACP(t, env, sid, 2, "another question")
		sendACP(t, env, sid, 3, "reuse", att)
		prompts := readACPPrompts(t, env.acpLogPath)
		if len(prompts) != 3 || !strings.Contains(strings.Join(prompts[1], ""), "KEPT_FROM_HISTORY") ||
			strings.Contains(strings.Join(prompts[2], ""), "KEPT_FROM_HISTORY") || !strings.Contains(strings.Join(prompts[2], ""), `reused="true"`) {
			t.Fatal("body retained in new preamble must be reused on subsequent resume")
		}
	})
	t.Run("RegressionFreshOnlyBudget", func(t *testing.T) {
		env := newB4Env(t)
		setGlobal(t, env.bundle, "")
		dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Fresh", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid := dto.Catalog.SessionID
		sendACP(t, env, sid, 1, "one")
		env.sw.ClearRemoteSession(sid)
		rule := strings.Repeat("R", 26000)
		setGlobal(t, env.bundle, rule)
		sendACP(t, env, sid, 2, strings.Repeat("a", 161000))
		prompts := readACPPrompts(t, env.acpLogPath)
		if len(prompts) != 2 || strings.Count(strings.Join(prompts[1], ""), rule) != 1 || strings.Contains(strings.Join(prompts[1], ""), "<prompt_update>") {
			t.Fatal("expected one rule copy in fresh preamble only")
		}
	})
	t.Run("CloseoutRetryACPBytes", func(t *testing.T) {
		for _, resume := range []bool{false, true} {
			t.Run(fmt.Sprintf("resume=%t", resume), func(t *testing.T) {
				env := newB4Env(t)
				setGlobal(t, env.bundle, "")
				dto, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "Retry", ModelID: "acp:fake"})
				if err != nil {
					t.Fatal(err)
				}
				sid := dto.Catalog.SessionID
				sendACP(t, env, sid, 1, "first")
				if err := os.WriteFile(env.failPromptOnce, []byte("1"), 0600); err != nil {
					t.Fatal(err)
				}
				ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: strings.Repeat("a", 150000)})
				if err != nil || !ack.Accepted {
					t.Fatal(ack, err)
				}
				for until := time.Now().Add(5 * time.Second); ; {
					d, e := env.bundle.Session.Open(ctx, sid)
					if e == nil && d.Catalog.RunState == "error" && d.PendingTurn != nil {
						break
					}
					if time.Now().After(until) {
						t.Fatal("missing failed turn")
					}
					time.Sleep(15 * time.Millisecond)
				}
				rule := strings.Repeat("R", 26000)
				setGlobal(t, env.bundle, rule)
				before, err := os.ReadFile(env.acpLogPath)
				if err != nil {
					t.Fatal(err)
				}
				rq := service.RetryTurnReq{PendingTurnID: pendingID(t, env.bundle, sid), SessionID: sid}
				ack, err = env.bundle.Session.Retry(ctx, rq)
				if err != nil || ack.Accepted || !ack.NeedsOversizeConfirm || ack.OversizeReason != "bytes" || ack.EstimatedBytes <= 163840 || ack.LimitBytes != 163840 {
					t.Fatalf("expected ACP byte confirmation: %+v %v", ack, err)
				}
				after, err := os.ReadFile(env.acpLogPath)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatal("preflight contacted ACP")
				}
				if resume {
					rq.ForceSend = true
					rq.RetryVersion = ack.RetryVersion
				} else {
					env.sw.ClearRemoteSession(sid)
				}
				ack, err = env.bundle.Session.Retry(ctx, rq)
				if err != nil || !ack.Accepted {
					t.Fatal(ack, err)
				}
				waitTurn(t, env.bundle, sid, 2)
				prompts := readACPPrompts(t, env.acpLogPath)
				if len(prompts) != 2 || strings.Count(strings.Join(prompts[1], ""), rule) != 1 {
					t.Fatal("retry missing or duplicating rules")
				}
			})
		}
	})

	t.Run("RegressionRetryFreshNeedsVerifiedBody", func(t *testing.T) {
		env := newB4Env(t)
		sid, att := setupHistory(t, env)
		if err := os.WriteFile(env.failPromptOnce, []byte("1"), 0600); err != nil {
			t.Fatal(err)
		}
		ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "try A", Attachments: []service.AttachmentDTO{att}})
		if err != nil || !ack.Accepted {
			t.Fatal(ack, err)
		}
		waitError := func() {
			t.Helper()
			for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
				d, e := env.bundle.Session.Open(ctx, sid)
				if e == nil && d.Catalog.RunState == "error" {
					return
				}
				if e == nil && d.Catalog.TurnCount > 2 {
					t.Fatal("committed request despite missing body")
				}
				time.Sleep(15 * time.Millisecond)
			}
			t.Fatal("expected retryable error")
		}
		waitError()
		ss, _ := env.mgr.Open(ctx, core.SessionID(sid))
		h, _ := ss.Header()
		var path string
		for _, entry := range h.PromptState.SeenAttachments {
			if entry.IsCached {
				path = entry.Path
			}
		}
		if path == "" || !strings.HasPrefix(path, env.dl.CacheAttachmentDir()) {
			t.Fatal("missing temporary cache")
		}
		good, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("MODIFIED_EXAMPLE"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(env.failResumeOnce, []byte("1"), 0600); err != nil {
			t.Fatal(err)
		}
		retry := func() {
			t.Helper()
			ack, err := env.bundle.Session.Retry(ctx, service.RetryTurnReq{PendingTurnID: pendingID(t, env.bundle, sid), SessionID: sid})
			if err != nil || !ack.Accepted {
				t.Fatal(ack, err)
			}
		}
		retry()
		waitError()
		if ss.PendingTurn() == nil || len(readACPPrompts(t, env.acpLogPath)) != 2 {
			t.Fatal("missing pending turn or sent dangling reference")
		}
		if err := os.WriteFile(path, good, 0600); err != nil {
			t.Fatal(err)
		}
		retry()
		waitTurn(t, env.bundle, sid, 3)
		prompts := readACPPrompts(t, env.acpLogPath)
		if len(prompts) != 3 || strings.Count(strings.Join(prompts[2], ""), "BODY_A_MIDDLE_CHECK") != 1 {
			t.Fatal("repair did not restore verified body")
		}
	})

	// P1-2: ACP Turn 1 attaches notes.txt + file2.txt with identical 91,000-byte body -> strictly 1 body copy, both filenames preserved, id="1", second reused="true", accepted without false oversize!
	t.Run("P1_2_ACPSameTurnTwoFilenamesSingleBody", func(t *testing.T) {
		env := newB4Env(t)
		setGlobal(t, env.bundle, "")
		sDTO, err := env.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P12", ModelID: "acp:fake"})
		if err != nil {
			t.Fatal(err)
		}
		sid := sDTO.Catalog.SessionID

		body91k := []byte("# P12 Header\n" + strings.Repeat("x", 45_000) + "\nP12_UNIQUE_MID_BODY\n" + strings.Repeat("y", 46_000) + "\nP12_TAIL")
		b64 := base64.StdEncoding.EncodeToString(body91k)
		ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sid,
			Text:      "compare notes and file2",
			Attachments: []service.AttachmentDTO{
				{Name: "notes.txt", RawBase64: b64, OrigBytes: len(body91k)},
				{Name: "file2.txt", RawBase64: b64, OrigBytes: len(body91k)},
			},
		})
		if err != nil || !ack.Accepted || ack.NeedsOversizeConfirm {
			t.Fatalf("P1-2 deduplicated 91k+reuse must send cleanly without oversize confirm, got (%+v, %v)", ack, err)
		}
		waitTurn(t, env.bundle, sid, 1)

		prompts := readACPPrompts(t, env.acpLogPath)
		if len(prompts) != 1 {
			t.Fatalf("P1-2 expected 1 prompt, got %d", len(prompts))
		}
		joined := strings.Join(prompts[0], "\n")
		if c := strings.Count(joined, "P12_UNIQUE_MID_BODY"); c != 1 {
			t.Fatalf("P1-2 body appeared %d times in ACP prompt, want strictly 1 (total bytes=%d)", c, len(joined))
		}
		if !strings.Contains(joined, `name="notes.txt"`) || !strings.Contains(joined, `name="file2.txt"`) {
			t.Fatalf("P1-2 missing one of the two filenames in ACP prompt")
		}
		idxNotes := strings.Index(joined, `name="notes.txt"`)
		idxFile2 := strings.Index(joined, `name="file2.txt"`)
		if idxNotes < 0 || idxFile2 <= idxNotes {
			t.Fatalf("P1-2 filename ordering corrupted: notes=%d file2=%d", idxNotes, idxFile2)
		}
		if !strings.Contains(joined[idxFile2:], `reused="true"`) {
			t.Fatalf("P1-2 file2.txt must be emitted with reused=true")
		}
		if len(joined) > 120_000 {
			t.Fatalf("P1-2 total prompt bytes = %d (body was duplicated!)", len(joined))
		}
	})

	// P1-3: ACP conservative precheck catches BOTH resume-failure fallback expansion AND same-profile switch with DeveloperUpdate!
	t.Run("P1_3_ACPPrecheckDualPathResumeFallbackAndSameProfileSwitch", func(t *testing.T) {
		// Branch A: Turn 1 File A (100,000 X + marker) -> Turn 2 70,000 z -> Turn 3 75,000 q + re-attach A -> precheck catches 175KB fallback BEFORE sending!
		envA := newB4Env(t)
		setGlobal(t, envA.bundle, "")
		sA, _ := envA.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P13A", ModelID: "acp:fake"})
		sidA := sA.Catalog.SessionID

		fileA := []byte("# File A\n" + strings.Repeat("X", 100_000) + "\nP13A_FILE_A_END")
		attA := service.AttachmentDTO{Name: "a.txt", RawBase64: base64.StdEncoding.EncodeToString(fileA), OrigBytes: len(fileA)}
		if ack, err := envA.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidA, Text: "load A", Attachments: []service.AttachmentDTO{attA}}); err != nil || !ack.Accepted {
			t.Fatalf("P1-3A T1: (%+v, %v)", ack, err)
		}
		waitTurn(t, envA.bundle, sidA, 1)

		if ack, err := envA.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidA, Text: strings.Repeat("z", 70_000)}); err != nil || !ack.Accepted {
			t.Fatalf("P1-3A T2: (%+v, %v)", ack, err)
		}
		waitTurn(t, envA.bundle, sidA, 2)

		promptsBeforeT3 := len(readACPPrompts(t, envA.acpLogPath))
		ackA3, err := envA.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID:   sidA,
			Text:        strings.Repeat("q", 75_000),
			Attachments: []service.AttachmentDTO{attA},
		})
		if err != nil {
			t.Fatalf("P1-3A T3 precheck err: %v", err)
		}
		if ackA3.Accepted || !ackA3.NeedsOversizeConfirm || ackA3.OversizeReason != "bytes" || ackA3.LimitBytes != harness.ACPSafePromptBytes || ackA3.EstimatedBytes <= harness.ACPSafePromptBytes {
			t.Fatalf("P1-3A T3 expected bytes oversize confirm (>163840) for resume-fallback path, got %+v", ackA3)
		}
		if len(readACPPrompts(t, envA.acpLogPath)) != promptsBeforeT3 {
			t.Fatalf("P1-3A T3 precheck must emit 0 session/prompt calls")
		}
		// Confirm ForceSend=true + inject resume failure -> falls back to session/new with File A body once!
		_ = os.WriteFile(envA.failResumeOnce, []byte("1"), 0o600)
		if ackForce, err := envA.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID:   sidA,
			Text:        strings.Repeat("q", 75_000),
			Attachments: []service.AttachmentDTO{attA},
			ForceSend:   true,
		}); err != nil || !ackForce.Accepted {
			t.Fatalf("P1-3A T3 ForceSend: (%+v, %v)", ackForce, err)
		}
		waitTurn(t, envA.bundle, sidA, 3)
		promptsA := readACPPrompts(t, envA.acpLogPath)
		t3A := strings.Join(promptsA[len(promptsA)-1], "\n")
		if strings.Count(t3A, "P13A_FILE_A_END") != 1 {
			t.Fatalf("P1-3A ForceSend fallback expected File A body once, got %d", strings.Count(t3A, "P13A_FILE_A_END"))
		}

		// Branch B: Same-profile switch acp:fake -> acp:fake:second where session/resume SUCCEEDS with 26,000-byte DeveloperUpdate + 161,000 a!
		envB := newB4Env(t)
		setGlobal(t, envB.bundle, "")
		sB, _ := envB.bundle.Session.Create(ctx, service.CreateSessionReq{Title: "P13B", ModelID: "acp:fake"})
		sidB := sB.Catalog.SessionID
		if ack, err := envB.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidB, Text: "b turn 1"}); err != nil || !ack.Accepted {
			t.Fatalf("P1-3B T1: (%+v, %v)", ack, err)
		}
		waitTurn(t, envB.bundle, sidB, 1)

		setGlobal(t, envB.bundle, strings.Repeat("R", 26_000))
		promptsBeforeB2 := len(readACPPrompts(t, envB.acpLogPath))
		ackB2, err := envB.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sidB,
			ModelID:   "acp:fake:second",
			Text:      strings.Repeat("a", 161_000),
		})
		if err != nil {
			t.Fatalf("P1-3B T2 precheck err: %v", err)
		}
		if ackB2.Accepted || !ackB2.NeedsOversizeConfirm || ackB2.OversizeReason != "bytes" || ackB2.LimitBytes != harness.ACPSafePromptBytes || ackB2.EstimatedBytes <= harness.ACPSafePromptBytes {
			t.Fatalf("P1-3B same-profile switch expected bytes oversize confirm (>163840), got %+v", ackB2)
		}
		if len(readACPPrompts(t, envB.acpLogPath)) != promptsBeforeB2 {
			t.Fatalf("P1-3B precheck must emit 0 session/prompt calls")
		}
		// ForceSend=true succeeds via session/resume delivering the rule update once; Turn 3 does not repeat it.
		if ackB2F, err := envB.bundle.Session.Send(ctx, service.SendTurnReq{
			SessionID: sidB,
			ModelID:   "acp:fake:second",
			Text:      strings.Repeat("a", 161_000),
			ForceSend: true,
		}); err != nil || !ackB2F.Accepted {
			t.Fatalf("P1-3B ForceSend: (%+v, %v)", ackB2F, err)
		}
		waitTurn(t, envB.bundle, sidB, 2)
		if ackB3, err := envB.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sidB, Text: "b turn 3"}); err != nil || !ackB3.Accepted {
			t.Fatalf("P1-3B T3: (%+v, %v)", ackB3, err)
		}
		waitTurn(t, envB.bundle, sidB, 3)
		promptsB := readACPPrompts(t, envB.acpLogPath)
		if !strings.Contains(strings.Join(promptsB[1], "\n"), "<prompt_update>") || strings.Contains(strings.Join(promptsB[2], "\n"), "<prompt_update>") {
			t.Fatalf("P1-3B expected <prompt_update> on T2 only, not T3")
		}
	})
}

func pendingID(t *testing.T, b *service.Bundle, sid string) string {
	t.Helper()
	d, err := b.Session.Open(context.Background(), sid)
	if err != nil || d.PendingTurn == nil || d.PendingTurn.PendingTurnID == "" {
		t.Fatalf("expected a pending turn in %s, err=%v", sid, err)
	}
	return d.PendingTurn.PendingTurnID
}
