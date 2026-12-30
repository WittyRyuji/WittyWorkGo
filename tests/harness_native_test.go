// Native wire regression matrix with local HTTP/SSE endpoints and temporary credentials.
// 原生线路回归矩阵，仅使用本地 HTTP/SSE 上游和临时测试凭据。
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wittycode/core"
	"wittycode/core/harness"
	"wittycode/core/provider"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/grok"
	"wittycode/core/session"
	"wittycode/desktop/service"
)

var nativeCtx = context.Background()

type nativeRoute struct{ ID, label, prefix string }

var nativeRoutes = []nativeRoute{
	{"api:p41-resp", "Responses", "/openai/v1/responses"},
	{"api:p41-chat", "Chat", "/chat/v1/chat/completions"},
	{"api:p41-gem", "Gemini", "/gemini/v1beta/"},
	{"gpt:gpt-5.4", "ChatGPT", "/gpt/v1/responses"},
	{"grok:grok-4.7", "Grok", "/grok/v1/responses"},
}

type nativeEnv struct {
	t          *testing.T
	dl         *core.DataLocal
	rt         nativeRoute
	srv        *httptest.Server
	mgr        *session.Manager
	b          *service.Bundle
	box        *provider.SecretBox
	mu         sync.Mutex
	calls      []recordedHTTPReq
	fail       atomic.Bool
	gate, hold chan struct{}
	unhold     func()
}

func newNativeEnv(t *testing.T, rt nativeRoute) *nativeEnv {
	e := &nativeEnv{t: t, rt: rt, gate: make(chan struct{}), hold: make(chan struct{})}
	e.unhold = sync.OnceFunc(func() { close(e.hold) })
	var err error
	e.dl, err = core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = e.dl.EnsureBaseDirs(); err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.calls = append(e.calls, recordedHTTPReq{Path: r.URL.Path, Headers: r.Header.Clone(), Body: d})
		e.mu.Unlock()
		if bytes.Contains(d, []byte("INFLIGHT_NATIVE_GATE")) {
			select {
			case <-e.gate:
			default:
				close(e.gate)
			}
			select {
			case <-e.hold:
			case <-r.Context().Done():
				return
			case <-time.After(7 * time.Second):
				http.Error(w, "gate timeout", 408)
				return
			}
		}
		if e.fail.Swap(false) {
			http.Error(w, "{\"error\":{\"message\":\"injected failure\"}}", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch {
		case strings.HasSuffix(r.URL.Path, "/responses"):
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"ok\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\"}}\n\n")
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			_, _ = io.WriteString(w,
				"data: {\"id\":\"c1\",\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		case strings.Contains(r.URL.Path, ":streamGenerateContent"):
			_, _ = io.WriteString(w,
				"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}\n\n")
		default:
			http.Error(w, "unexpected path", 404)
		}
	}))
	t.Cleanup(func() { e.unhold(); e.stop(); e.srv.Close() })
	e.open()
	return e
}

func (e *nativeEnv) stop() {
	if e.b != nil {
		e.b.Close()
		e.b = nil
	}
	if e.mgr != nil {
		_ = e.mgr.Close()
		e.mgr = nil
	}
	if e.box != nil {
		e.box.Close()
		e.box = nil
	}
}

func (e *nativeEnv) open() {
	dl, t, srv := e.dl, e.t, e.srv
	box, err := provider.NewSecretBox(dl.AuthDir())
	if err != nil {
		t.Fatal(err)
	}
	e.box = box
	httpCli := provider.NewHTTPClient(provider.HTTPConfig{IdleTimeout: 10 * time.Second})
	apiCli := api.New(api.Config{ModelsFile: dl.AuthModelsFile(), SidecarFile: dl.AuthProvidersFile(), HTTP: httpCli, SecretBox: box})
	if err := apiCli.SaveModels(api.ModelsDocument{CustomModels: []api.RawModelRecord{
		{
			ID: "p41-resp", Model: "gpt-5.4", Provider: "openai",
			BaseURL: srv.URL + "/openai/v1", APIKey: "sk-test", MaxContextLimit: 128000,
		},
		{
			ID: "p41-chat", Model: "deepseek-reasoner", Provider: "generic-chat-completion-api",
			BaseURL: srv.URL + "/chat/v1", APIKey: "sk-test", MaxContextLimit: 128000,
		},
		{
			ID: "p41-gem", Model: "gemini-3-pro", Provider: "gemini",
			BaseURL: srv.URL + "/gemini/v1beta", APIKey: "sk-test", MaxContextLimit: 128000,
		},
		{
			ID: "p41-small", Model: "gpt-small", Provider: "openai",
			BaseURL: srv.URL + "/small/v1", APIKey: "sk-test", MaxContextLimit: 32000,
		},
	}}); err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(map[string]any{
		"tokens": map[string]any{
			"access_token": "fake-g", "refresh_token": "fake-ref",
			"expires_at": float64(time.Now().Add(2 * time.Hour).Unix()),
		},
		"models": []map[string]any{{
			"ID": "grok:grok-4.7", "NativeID": "grok-4.7", "Kind": "grok", "DisplayName": "Grok 4.7",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dl.AuthGrokFile(), state, 0600); err != nil {
		t.Fatal(err)
	}
	grokCli := grok.New(grok.Config{
		StoreFile:    dl.AuthGrokFile(),
		ProxyBaseURL: srv.URL + "/grok/v1",
		HTTP:         httpCli,
		SecretBox:    box,
	})
	gptCli := gpt.New(gpt.Config{
		StoreDir:  dl.AuthGPTDir(),
		BaseURL:   srv.URL + "/gpt/v1",
		Endpoints: gpt.EndpointsForIssuer(srv.URL, srv.URL+"/gpt/v1"),
		HTTP:      httpCli,
		SecretBox: box,
	})
	if err := gptCli.Store().SaveAndActivate(gpt.AccountRecord{
		Email:        "native@example.com",
		ClientID:     "review_only",
		AccessToken:  "fake-token",
		RefreshToken: "fake-ref",
		TokenType:    "Bearer",
		ExpiresIn:    3600,
		Scopes:       gpt.DefaultScopes,
		SavedAt:      float64(time.Now().Unix()),
	}); err != nil {
		t.Fatal(err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("api", apiCli)
	sw.RegisterStream("grok", grokCli)
	sw.RegisterStream("gpt", gptCli)
	e.mgr, err = session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
	if err != nil {
		t.Fatal(err)
	}
	e.b, err = service.NewBundle(service.Deps{
		Local:     dl,
		Sessions:  e.mgr,
		Switcher:  sw,
		SecretBox: box,
		Events:    noopSink{},
		Window:    autoConfirmWindow{},
	})
	if err != nil {
		t.Fatal(err)
	}
	manualRetryFixture(t, e.b)
}

func (e *nativeEnv) create(win int) string {
	d, err := e.b.Session.Create(nativeCtx, service.CreateSessionReq{Title: "Native", ModelID: e.rt.ID, Effort: "low", ContextWindow: win})
	if err != nil {
		e.t.Fatal(err)
	}
	return d.Catalog.SessionID
}

func (e *nativeEnv) requests() []recordedHTTPReq {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]recordedHTTPReq(nil), e.calls...)
}

func (e *nativeEnv) checkPath(sid string, i int) []byte {
	r := e.requests()[i]
	if !strings.HasPrefix(r.Path, e.rt.prefix) {
		e.t.Fatalf("unexpected request %d %s", i, r.Path)
	}
	if e.rt.label == "Grok" && r.Headers.Get("x-grok-conv-id") != sid {
		e.t.Fatalf("grok header missing, got %q", r.Headers.Get("x-grok-conv-id"))
	}
	return r.Body
}

func (e *nativeEnv) hdr(sid string) *session.Session {
	s, err := e.mgr.Open(nativeCtx, core.SessionID(sid))
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *nativeEnv) state(sid string) []byte {
	h, err := e.hdr(sid).Header()
	if err != nil {
		e.t.Fatal(err)
	}
	b, _ := json.Marshal([]any{h.CompactionUpTo, h.LastTurnSeq, h.PromptState, h.ModelID, h.ContextWindow, h.Effort})
	return b
}

func (e *nativeEnv) hot(sid string) []byte {
	path, err := e.dl.SessionHotCache(core.SessionID(sid))
	if err != nil {
		e.t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		e.t.Fatal(err)
	}
	return raw
}

func (e *nativeEnv) wait(sid string, want uint32, failed bool) service.SessionDetailDTO {
	e.t.Helper()
	for dl := time.Now().Add(7 * time.Second); ; {
		d, err := e.b.Session.Open(nativeCtx, sid)
		if err != nil {
			e.t.Fatal(err)
		}
		if failed && d.Catalog.RunState == "error" && d.PendingTurn != nil {
			return d
		}
		if !failed && d.Catalog.TurnCount >= want && d.Catalog.RunState == "done" {
			return d
		}
		if time.Now().After(dl) || (!failed && d.Catalog.RunState == "error") {
			reason := ""
			if d.PendingTurn != nil {
				reason = d.PendingTurn.Turn.ErrorText
			}
			e.t.Fatalf("run=%s turns=%d wire=%d err=%.180s", d.Catalog.RunState, d.Catalog.TurnCount, len(e.requests()), reason)
		}
		time.Sleep(8 * time.Millisecond)
	}
}

func (e *nativeEnv) send(sid string, seq uint32, txt string, att ...service.AttachmentDTO) {
	e.t.Helper()
	a, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{SessionID: sid, Text: txt, ModelID: e.rt.ID, Effort: "low", Attachments: att})
	if err != nil || !a.Accepted {
		e.t.Fatal(a, err)
	}
	e.wait(sid, seq, false)
}

func (e *nativeEnv) setWindow(sid string, win int) {
	err := e.b.Session.SelectModel(nativeCtx, service.SelectModelReq{SessionID: sid, ModelID: e.rt.ID, ContextWindow: win, Effort: "low"})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *nativeEnv) rule(text string) {
	p, err := e.b.Settings.RuntimePrefs()
	if err != nil {
		e.t.Fatal(err)
	}
	p.GlobalAgentsMd = text
	if _, err = e.b.Settings.UpdateRuntimePrefs(p); err != nil {
		e.t.Fatal(err)
	}
}

func nativeHead(t *testing.T, raw []byte, label string) []byte {
	var dto struct {
		Input             []json.RawMessage
		Messages          []json.RawMessage
		SystemInstruction json.RawMessage
		Instructions      string
	}
	if err := json.Unmarshal(raw, &dto); err != nil {
		t.Fatal(err)
	}
	if dto.Instructions != "" {
		t.Fatal("top-level instructions not empty")
	}
	if label == "Gemini" {
		return dto.SystemInstruction
	}
	if label == "Chat" {
		return dto.Messages[0]
	}
	return dto.Input[0]
}

func TestNativeReview(t *testing.T) {
	for _, rt := range nativeRoutes {
		t.Run(rt.label, func(t *testing.T) {
			t.Run("Prefix", func(t *testing.T) {
				e := newNativeEnv(t, rt)
				e.rule("INITIAL_NATIVE_RULE")
				sid := e.create(128000)
				e.send(sid, 1, "FIRST_MARKER")
				e.rule("UPDATED_NATIVE_RULE")
				e.send(sid, 2, "SECOND_MARKER")
				if len(e.requests()) != 2 {
					t.Fatal("wrong number of calls", len(e.requests()))
				}
				a, b := e.checkPath(sid, 0), e.checkPath(sid, 1)
				h1, h2 := nativeHead(t, a, rt.label), nativeHead(t, b, rt.label)
				if len(h1) == 0 ||
					!bytes.Equal(h1, h2) ||
					!bytes.Contains(h1, []byte("INITIAL_NATIVE_RULE")) ||
					bytes.Count(b, []byte("UPDATED_NATIVE_RULE")) != 1 ||
					!bytes.Contains(b, []byte("FIRST_MARKER")) {
					t.Fatal("prefix/updates differ")
				}
				t.Logf("route %s headerBytes=%d stable=true update=1", e.requests()[0].Path, len(h1))
			})
			t.Run("Limit", func(t *testing.T) {
				e := newNativeEnv(t, rt)
				sid := e.create(32000)
				send := func(n int) service.SendAckDTO {
					a, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{SessionID: sid, ModelID: rt.ID, Effort: "low", Text: strings.Repeat("x", n)})
					if err != nil {
						t.Fatal(err)
					}
					return a
				}
				start := e.state(sid)
				const n = 112000
				m := send(n)
				if !m.NeedsOversizeConfirm || m.LimitTokens != 27200 || m.EstimatedTokens <= 27200 {
					t.Fatal("bad estimate", m)
				}
				l := n - 4*(m.EstimatedTokens-27200)
				over := send(l + 1)
				if over.Accepted || !over.NeedsOversizeConfirm || over.EstimatedTokens != 27201 || len(e.requests()) != 0 || !bytes.Equal(start, e.state(sid)) {
					t.Fatal("L+1 broken", over)
				}
				a := send(l)
				if !a.Accepted || a.NeedsOversizeConfirm {
					t.Fatal("L broken", a)
				}
				e.wait(sid, 1, false)
				if len(e.requests()) != 1 || !bytes.Contains(e.checkPath(sid, 0), []byte(strings.Repeat("x", l))) {
					t.Fatal("limit missing wire")
				}
				t.Logf("%s 27200->1 27201->0 questionBytes=%d", rt.label, l)
			})
			for _, kind := range []string{"Send", "Steer", "Retry"} {
				t.Run(kind, func(t *testing.T) {
					e := newNativeEnv(t, rt)
					win := 32000
					if kind == "Retry" {
						win = 128000
					}
					sid := e.create(win)
					att := service.AttachmentDTO{Name: "a.txt", TextContent: strings.Repeat("a", 12000) + "UNIQUE_DOC_BODY" + strings.Repeat("b", 12000)}
					e.send(sid, 1, "read A", att)
					for i := 2; i <= 4; i++ {
						e.send(sid, uint32(i), fmt.Sprint("next ", i))
					}
					text := strings.Repeat("z", 95000) + "ASK_MARKER"
					q := service.SendTurnReq{
						SessionID:       sid,
						Text:            text,
						ClientMessageID: "probe-" + kind,
						ModelID:         rt.ID,
						Effort:          "low",
						Attachments:     []service.AttachmentDTO{att},
					}
					r := service.RetryTurnReq{SessionID: sid, ModelID: rt.ID, Effort: "low"}
					var hot []byte
					if kind == "Retry" {
						e.fail.Store(true)
						a, err := e.b.Session.Send(nativeCtx, q)
						if err != nil || !a.Accepted {
							t.Fatal("prepare retry", err, a)
						}
						e.wait(sid, 4, true)
						e.setWindow(sid, 32000)
						hot = e.hot(sid)
						r.PendingTurnID = pendingID(t, e.b, sid)
					}
					if kind == "Steer" {
						a, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{
							SessionID:       sid,
							ModelID:         rt.ID,
							Text:            "INFLIGHT_NATIVE_GATE",
							ClientMessageID: "active",
						})
						if err != nil || !a.Accepted {
							t.Fatal(err, a)
						}
						select {
						case <-e.gate:
						case <-time.After(5 * time.Second):
							t.Fatal("gate not hit")
						}
					}
					start := e.state(sid)
					n := len(e.requests())
					exec := func() (service.SendAckDTO, error) {
						if kind == "Retry" {
							return e.b.Session.Retry(nativeCtx, r)
						}
						if kind == "Steer" {
							return e.b.Session.Steer(nativeCtx, q)
						}
						return e.b.Session.Send(nativeCtx, q)
					}
					a, err := exec()
					if err != nil ||
						a.Accepted ||
						!a.NeedsOversizeConfirm ||
						a.LimitTokens != 27200 ||
						a.EstimatedTokens <= 27200 ||
						a.LargestAttachment != "a.txt" {
						t.Fatalf("bad preview %s ack=%+v err=%v", kind, a, err)
					}
					if len(e.requests()) != n || !bytes.Equal(start, e.state(sid)) || (kind == "Retry" && !bytes.Equal(hot, e.hot(sid))) {
						t.Fatal("preview side effect")
					}
					if kind == "Steer" && e.hdr(sid).State() != session.StateRunning {
						t.Fatal("steer yielded before confirmation")
					}
					if kind == "Retry" && a.RetryVersion == "" {
						t.Fatal("no retry version")
					}
					q.ForceSend = true
					r.ForceSend = true
					r.RetryVersion = a.RetryVersion
					ac, er := exec()
					e.unhold()
					if er != nil || !ac.Accepted {
						t.Fatal("forced failed", ac, er)
					}
					target := uint32(5)
					if kind == "Steer" {
						target = 6
					}
					e.wait(sid, target, false)
					h, _ := e.hdr(sid).Header()
					if len(e.requests()) != n+1 || h.CompactionUpTo != 0 {
						t.Fatalf("summary or extra calls n=%d delta=%d compact=%d", n, len(e.requests())-n, h.CompactionUpTo)
					}
					raw := e.checkPath(sid, n)
					if bytes.Count(raw, []byte("UNIQUE_DOC_BODY")) != 1 ||
						bytes.Count(raw, []byte("ASK_MARKER")) != 1 ||
						bytes.Contains(raw, []byte("Summarize the conversation above")) {
						t.Fatal("bad forced body")
					}
					t.Logf("%s %s estimate=%d before=0 after=1 visible=1 compact=%d", rt.label, kind, a.EstimatedTokens, h.CompactionUpTo)
				})
			}
			t.Run("A_B", func(t *testing.T) {
				e := newNativeEnv(t, rt)
				sid := e.create(128000)
				e.fail.Store(true)
				a, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{
					SessionID: sid,
					ModelID:   rt.ID,
					Text:      "A_TEXT",
					Attachments: []service.AttachmentDTO{{Name: "A.txt",
						TextContent: "ATTACHMENT_FROM_A"}},
					ContextChips: []service.ContextChipDTO{{Kind: "ref",
						FilePath: "note.go",
						Snippet:  "A_QUOTE"}},
				})
				if err != nil || !a.Accepted {
					t.Fatal(err, a)
				}
				e.wait(sid, 0, true)
				before := e.hot(sid)
				n := len(e.requests())
				bAck, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{
					SessionID:       sid,
					ModelID:         rt.ID,
					Text:            "B_TEXT" + strings.Repeat("x", 16*1024*1024),
					ClientMessageID: "b",
				})
				if bAck.Accepted || !errors.Is(err, session.ErrMessageTooLarge) || len(e.requests()) != n || !bytes.Equal(before, e.hot(sid)) {
					t.Fatal("B must be rejected; pending must be A", bAck, err)
				}
				req := service.RetryTurnReq{SessionID: sid, ModelID: rt.ID, Effort: "low", PermissionMode: "ask", MaxImageSide: 2048}
				for _, id := range []string{"", "b"} {
					req.PendingTurnID = id
					rejected, err := e.b.Session.Retry(nativeCtx, req)
					if !errors.Is(err, session.ErrNoPendingTurn) || rejected.Accepted || len(e.requests()) != n || !bytes.Equal(before, e.hot(sid)) {
						t.Fatalf("unrelated B retried A: %+v %v", rejected, err)
					}
				}
				req.PendingTurnID = pendingID(t, e.b, sid)
				ack, err := e.b.Session.Retry(nativeCtx, req)
				if err != nil || !ack.Accepted {
					t.Fatal(ack, err)
				}
				e.wait(sid, 1, false)
				body := e.checkPath(sid, n)
				if len(e.requests()) != n+1 || !bytes.Contains(body, []byte("A_TEXT")) || !bytes.Contains(body, []byte("ATTACHMENT_FROM_A")) ||
					!bytes.Contains(body, []byte("A_QUOTE")) || bytes.Contains(body, []byte("B_TEXT")) {
					t.Fatal("A/B retry mismatch")
				}
			})
			t.Run("CompactOK", func(t *testing.T) {
				e := newNativeEnv(t, rt)
				sid := e.create(128000)
				att := service.AttachmentDTO{Name: "notes.txt", TextContent: strings.Repeat("x", 11500) + "REINLINE_UNIQUE" + strings.Repeat("y", 11500)}
				e.send(sid, 1, "original", att)
				e.send(sid, 2, strings.Repeat("j", 95000))
				e.send(sid, 3, "third")
				e.send(sid, 4, "fourth")
				e.send(sid, 5, "fifth")
				e.setWindow(sid, 32000)
				count := len(e.requests())
				e.send(sid, 6, "SHORT_FOLLOW_UP", att)
				h, _ := e.hdr(sid).Header()
				after := e.requests()
				// Each 32K summary has a 12.8K source budget. Keep every byte of the 95K fixture.
				// 32K 模型需多段摘要，只有最后一次是正式请求，95K 测试正文需完整覆盖。
				if len(after) != count+4 || h.CompactionUpTo == 0 {
					t.Fatalf("expected 3 bounded summary segments and one question. delta=%d compact=%d", len(after)-count, h.CompactionUpTo)
				}
				var covered int
				for j, r := range after[count : len(after)-1] {
					if !strings.HasPrefix(r.Path, rt.prefix) || !bytes.Contains(r.Body, []byte("Summarize the conversation above")) || bytes.Contains(r.Body, []byte("SHORT_FOLLOW_UP")) || len(r.Body) > 100000 {
						t.Fatalf("invalid summary %d: %s bytes=%d", j, r.Path, len(r.Body))
					}
					if j > 0 && !bytes.Contains(r.Body, []byte("[compacted_context]")) {
						t.Fatalf("segment %d lost prior answer", j)
					}
					for _, run := range bytes.FieldsFunc(r.Body, func(r rune) bool { return r != 'j' }) {
						if len(run) > 100 {
							covered += len(run)
						}
					}
				}
				if covered != 95000 {
					t.Fatalf("history coverage = %d", covered)
				}
				if h.PromptState == nil || h.PromptState.CompactionUpTo != h.CompactionUpTo {
					t.Fatalf("opening revision drift: prompt=%v stored=%d", h.PromptState != nil, h.CompactionUpTo)
				}
				raw := e.checkPath(sid, len(after)-1)
				if bytes.Count(raw, []byte("REINLINE_UNIQUE")) != 1 || !bytes.Contains(raw, []byte("SHORT_FOLLOW_UP")) {
					t.Fatal("missing or duplicate body after compression")
				}
				t.Logf("%s summary=3 sent=1 body=1 upTo=%d", rt.label, h.CompactionUpTo)
			})
			t.Run("Rules", func(t *testing.T) {
				e := newNativeEnv(t, rt)
				e.rule("small")
				sid := e.create(32000)
				e.fail.Store(true)
				bad, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{SessionID: sid, ModelID: rt.ID, Text: strings.Repeat("x", 102000)})
				if err != nil || !bad.Accepted {
					t.Fatalf("seed failed %v %+v", err, bad)
				}
				e.wait(sid, 0, true)
				e.rule(strings.Repeat("newrule ", 1850))
				before := e.state(sid)
				hot := e.hot(sid)
				count := len(e.requests())
				rq := service.RetryTurnReq{SessionID: sid, ModelID: rt.ID, PendingTurnID: pendingID(t, e.b, sid)}
				a, err := e.b.Session.Retry(nativeCtx, rq)
				if err != nil ||
					a.Accepted ||
					!a.NeedsOversizeConfirm ||
					a.EstimatedTokens <= 27200 ||
					len(e.requests()) != count ||
					!bytes.Equal(before, e.state(sid)) ||
					!bytes.Equal(hot, e.hot(sid)) {
					t.Fatalf("rule not guarded %v %+v", err, a)
				}
				e.rule("RESTORED_SMALL_RULE")
				a2, err := e.b.Session.Retry(nativeCtx, rq)
				if err != nil || !a2.Accepted {
					t.Fatal(err, a2)
				}
				e.wait(sid, 1, false)
				raw := e.checkPath(sid, count)
				if len(e.requests()) != count+1 || !bytes.Contains(raw, []byte("RESTORED_SMALL_RULE")) || bytes.Contains(raw, []byte("newrule ")) {
					t.Fatal("retry did not rebuild the rules")
				}
				t.Logf("%s rules at retry=%d above L; no side effects; reduced->1", rt.label, a.EstimatedTokens)
			})
			t.Run("Index", func(t *testing.T) {
				e := newNativeEnv(t, rt)
				sid := e.create(32000)
				e.send(sid, 1, "start")
				err := e.b.Session.SelectModel(nativeCtx, service.SelectModelReq{SessionID: sid, Effort: "high"})
				if err != nil {
					t.Fatal(err)
				}
				s := e.hdr(sid)
				h, _ := s.Header()
				if h.Effort != provider.EffortHigh || s.EffectiveTargetRaw().Effort != provider.EffortHigh {
					t.Fatal("initial sync failed")
				}
				_, err = s.Capsule().RebuildIndex(nativeCtx)
				if err != nil {
					t.Fatal(err)
				}
				h2, _ := s.Header()
				e.stop()
				e.open()
				s = e.hdr(sid)
				h3, _ := s.Header()
				if h2.Effort != provider.EffortHigh || h3.Effort != provider.EffortHigh {
					t.Errorf("%s before=%s afterRebuild=%s reopened=%s model=%s", rt.label, h.Effort, h2.Effort, h3.Effort, h3.ModelID)
				}
			})
			t.Run("FailedSwitch", func(t *testing.T) {
				e := newNativeEnv(t, rt)
				sid := e.create(128000)
				first, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{
					SessionID: sid,
					ModelID:   "api:p41-small",
					Effort:    "low",
					Text:      "seed from other model",
				})
				if err != nil || !first.Accepted {
					t.Fatal(err, first)
				}
				e.wait(sid, 1, false)
				e.fail.Store(true)
				second, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{SessionID: sid, ModelID: rt.ID, Effort: "high", Text: "new model request"})
				if err != nil || !second.Accepted {
					t.Fatal(err, second)
				}
				d := e.wait(sid, 1, true)
				s := e.hdr(sid)
				h, _ := s.Header()
				act := s.EffectiveTargetRaw()
				e.checkPath(sid, 1)
				entries, err := e.b.Session.ListCatalog(nativeCtx, service.ListCatalogReq{})
				if err != nil || len(entries) != 1 || entries[0].ModelID != rt.ID || entries[0].Effort != "high" {
					t.Fatal("stale list", entries, err)
				}
				if h.ModelID != rt.ID || act.ModelID != rt.ID || d.Catalog.ModelID != rt.ID || d.Catalog.Effort != "high" {
					t.Errorf(
						"%s catalog=%s/%s header=%s/%s effective=%s/%s",
						rt.label, d.Catalog.ModelID, d.Catalog.Effort, h.ModelID, h.Effort, act.ModelID, act.Effort)
				}
			})
			for _, typ := range []string{"NoVersion", "ChangeStrip", "Replay"} {
				t.Run(typ, func(t *testing.T) {
					e := newNativeEnv(t, rt)
					sid := e.create(128000)
					e.fail.Store(true)
					q := service.SendTurnReq{
						SessionID: sid,
						ModelID:   rt.ID,
						Text:      strings.Repeat("测", 20000),
						Attachments: []service.AttachmentDTO{{Name: "notes.txt",
							TextContent: "SHOULD_NOT_RESEND"}},
					}
					first, err := e.b.Session.Send(nativeCtx, q)
					if err != nil || !first.Accepted {
						t.Fatal(err, first)
					}
					e.wait(sid, 0, true)
					e.setWindow(sid, 32000)
					if typ == "Replay" {
						e.stop()
						e.open()
					}
					r := service.RetryTurnReq{SessionID: sid, ModelID: rt.ID, PendingTurnID: pendingID(t, e.b, sid), StripAttachments: typ == "ChangeStrip"}
					a, err := e.b.Session.Retry(nativeCtx, r)
					if err != nil || a.Accepted || !a.NeedsOversizeConfirm || a.RetryVersion == "" {
						t.Fatalf("unexpected preview %+v %v", a, err)
					}
					r.ForceSend = true
					if typ != "NoVersion" {
						r.RetryVersion = a.RetryVersion
					}
					r.StripAttachments = false
					if typ == "Replay" {
						e.fail.Store(true)
						ok, err := e.b.Session.Retry(nativeCtx, r)
						if err != nil || !ok.Accepted {
							t.Fatal(err, ok)
						}
						e.wait(sid, 0, true)
						reuse, err := e.b.Session.Retry(nativeCtx, r)
						if !errors.Is(err, session.ErrNoPendingTurn) || reuse.Accepted {
							t.Fatalf("prior to reboot already failed to invalidate: %+v %v", reuse, err)
						}
						e.stop()
						e.open()
						r.PendingTurnID = pendingID(t, e.b, sid)
					}
					n := len(e.requests())
					actual, err := e.b.Session.Retry(nativeCtx, r)
					if actual.Accepted {
						e.wait(sid, 1, false)
						raw := e.checkPath(sid, n)
						t.Errorf(
							"%s case=%s accepted=%v extra=%d attachment=%v err=%v",
							rt.label, typ, actual.Accepted, len(e.requests())-n, bytes.Contains(raw, []byte("SHOULD_NOT_RESEND")), err)
					} else if len(e.requests()) != n || !errors.Is(err, session.ErrRetryConfirmation) {
						t.Fatal("wrong rejection reason or side effect", err)
					}
				})
			}
			// NATIVE_CASES
		})
	}
}

// TestNativeEffortCache compares actual outbound prefixes, routing identifiers and effective effort.
// TestNativeEffortCache 比较真实出站的历史前缀、缓存路由标识和有效思考档位。
func TestNativeEffortCache(t *testing.T) {
	for _, rt := range nativeRoutes {
		for _, explicit := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/explicit=%t", rt.label, explicit), func(t *testing.T) {
				e := newNativeEnv(t, rt)
				sid := e.create(128000)
				att := service.AttachmentDTO{Name: "p.txt", TextContent: strings.Repeat("x", 280) + "CHECK_ONLY_ONCE"}
				var prevHead []byte
				var prefix []json.RawMessage
				var prevUpdate int
				var hashes map[string]string
				for i, effort := range []string{"low", "high", "low"} {
					id := ""
					if explicit {
						id = rt.ID
					}
					if i > 0 {
						if err := e.b.Session.SelectModel(nativeCtx, service.SelectModelReq{SessionID: sid, ModelID: id, Effort: effort}); err != nil {
							t.Fatal(err)
						}
					}
					request := service.SendTurnReq{SessionID: sid, Text: fmt.Sprintf("Q%d", i), Attachments: []service.AttachmentDTO{att}}
					if explicit {
						request.ModelID = rt.ID
						request.Effort = effort
					}
					a, err := e.b.Session.Send(nativeCtx, request)
					if err != nil || !a.Accepted {
						t.Fatal(a, err)
					}
					e.wait(sid, uint32(i+1), false)
					h, _ := e.hdr(sid).Header()
					ps := h.PromptState
					if h.ModelID != rt.ID ||
						string(h.Effort) != effort ||
						h.CompactionUpTo != 0 ||
						ps == nil ||
						len(ps.SeenAttachments) != 1 ||
						len(e.requests()) != i+1 {
						t.Fatalf("unstable session %s/%s on turn %d", h.ModelID, h.Effort, i)
					}
					raw := e.checkPath(sid, i)
					head := nativeHead(t, raw, rt.label)
					var p struct {
						Input, Messages, Contents []json.RawMessage
						PromptCacheKey            string `json:"prompt_cache_key"`
						ReasoningEffort           string `json:"reasoning_effort"`
						Reasoning                 struct{ Effort string }
						GenerationConfig          struct {
							ThinkingConfig struct{ ThinkingLevel string }
						}
					}
					if err := json.Unmarshal(raw, &p); err != nil {
						t.Fatal(err)
					}
					wire, parts := p.Reasoning.Effort, p.Input
					switch rt.label {
					case "Gemini":
						wire = strings.ToLower(p.GenerationConfig.ThinkingConfig.ThinkingLevel)
						parts = p.Contents
					case "Chat":
						wire = p.ReasoningEffort
						parts = p.Messages
					case "Grok":
						if p.PromptCacheKey != "" {
							t.Fatal("Grok must rely on the conversation header")
						}
					default:
						if p.PromptCacheKey != sid {
							t.Fatal("cache key changed", p.PromptCacheKey)
						}
					}
					if wire != effort {
						t.Fatalf("wire=%q, want %q", wire, effort)
					}
					if i > 0 && (!bytes.Equal(head, prevHead) || len(parts) < len(prefix) || !reflect.DeepEqual(prefix, parts[:len(prefix)]) ||
						prevUpdate != ps.UpdateTokens || !reflect.DeepEqual(hashes, ps.SegmentHashes)) {
						t.Fatalf("changed history or instructions on effort change %s", effort)
					}
					if bytes.Count(raw, []byte("CHECK_ONLY_ONCE")) != 1 {
						t.Fatal("body disappeared or was resent")
					}
					prefix = parts
					prevHead = head
					prevUpdate = ps.UpdateTokens
					hashes = ps.SegmentHashes
				}
				e.stop()
				e.open()
				if got := e.hdr(sid).EffectiveTargetRaw(); got.ModelID != rt.ID || got.Effort != provider.EffortLow {
					t.Fatal(got)
				}
			})
		}
	}
}

// manualRetryFixture disables automatic retries to expose one-shot failures to manual Retry assertions.
// manualRetryFixture 显式设置自动重试次数为零，确保单次失败可验证手动重试。
func manualRetryFixture(t *testing.T, b *service.Bundle) {
	t.Helper()
	prefs, err := b.Settings.RuntimePrefs()
	if err != nil {
		t.Fatal(err)
	}
	prefs.ReconnectLimit = 0
	saved, err := b.Settings.UpdateRuntimePrefs(prefs)
	if err != nil || saved.ReconnectLimit != 0 {
		t.Fatal("cannot disable automatic retry", err)
	}
}
