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
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wittycode/core"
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
			appendLog(map[string]any{"method": "session/new"})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": "acp-p41-remote-1"},
			})
		case "session/resume":
			appendLog(map[string]any{"method": "session/resume"})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": "acp-p41-remote-1"},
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
			appendLog(map[string]any{"method": "session/prompt", "texts": texts})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "acp-p41-remote-1",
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
