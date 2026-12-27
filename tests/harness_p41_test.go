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
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
				"result":  map[string]any{"sessionId": activeSessID},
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
				"result":  map[string]any{"sessionId": activeSessID},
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

	mgr, err := session.NewManager(session.ManagerConfig{Local: dl, Switcher: sw})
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
				<-release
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

		mgr, err := session.NewManager(session.ManagerConfig{Local: dl, Switcher: sw})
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
		if ack, err := env.bundle.Session.Retry(ctx, service.RetryTurnReq{SessionID: sid}); err != nil || !ack.Accepted {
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
		close(release)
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
		env.gateMu.Lock()
		env.gateStarted = started2
		env.gateRelease = release2
		env.gateMu.Unlock()
		if ack, err := env.bundle.Session.Send(ctx, service.SendTurnReq{SessionID: sid, Text: "d1 turn 5 to cancel"}); err != nil || !ack.Accepted {
			t.Fatalf("D1 Turn 5: (%+v, %v)", ack, err)
		}
		<-started2
		attC := service.AttachmentDTO{Name: "c.txt", RawBase64: base64.StdEncoding.EncodeToString([]byte("BODY_CANCELLED")), OrigBytes: 14}
		_, _ = env.bundle.Session.Steer(ctx, service.SendTurnReq{
			SessionID:       sid,
			ClientMessageID: "steer-c-cancel",
			Text:            "cancelled steer",
			Attachments:     []service.AttachmentDTO{attC},
		})
		cancelRes, err := env.bundle.Session.Cancel(ctx, sid, []string{"steer-c-cancel"})
		close(release2)
		if err != nil || len(cancelRes.UnsentSteerIDs) != 1 || cancelRes.UnsentSteerIDs[0] != "steer-c-cancel" {
			t.Fatalf("D1 Cancel expected UnsentSteerIDs=[steer-c-cancel], got (%+v, %v)", cancelRes, err)
		}
		time.Sleep(80 * time.Millisecond)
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

		if ack, err := env2.bundle.Session.Retry(ctx, service.RetryTurnReq{SessionID: sid, StripAttachments: false}); err != nil || !ack.Accepted {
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
		if ack, err := env2.bundle.Session.Retry(ctx, service.RetryTurnReq{SessionID: sid, StripAttachments: true}); err != nil || !ack.Accepted {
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
