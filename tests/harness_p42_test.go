// P4.2 wire tests for the five native routes and one-use switch confirmation.
// P4.2 验证五条原生线路的真实请求及换模单次确认。
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"wittycode/core"
	"wittycode/core/provider/acp"

	"wittycode/core/capsule"
	"wittycode/core/harness"
	"wittycode/core/provider"
	"wittycode/core/session"
	"wittycode/desktop/service"
)

func TestP42NativeReceipts(t *testing.T) {
	for _, rt := range nativeRoutes {
		t.Run(rt.label, func(t *testing.T) {
			e := newNativeEnv(t, rt)
			sid := e.create(128000)
			s := e.hdr(sid)
			call := provider.ToolCall{Name: "shell", ID: "call_37", Arguments: `{"command":"git diff"}`}
			log, err := s.BeginToolLog(1, 1, call, nil)
			if err != nil {
				t.Fatal(err)
			}
			body := strings.Repeat("PRIVATE_ONLY_123\n", 1000)
			if err := log.WriteChunk("stdout", []byte(body)); err != nil {
				t.Fatal(err)
			}
			rc := 1
			r, err := log.Finish("failed", &rc, "missing input")
			if err != nil {
				t.Fatal(err)
			}
			record := capsule.TurnRecord{TurnSeq: 1, ModelID: rt.ID, Messages: []provider.Message{
				{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "review"}}},
				{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartToolCall, ToolCall: &call}}},
				{Role: provider.RoleTool, Parts: []provider.Part{{Kind: provider.PartToolResult, ToolResult: &r}}},
				{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "inspection complete"}}},
			}}
			if _, _, err = s.Capsule().AppendTurn(nativeCtx, record); err != nil {
				t.Fatal(err)
			}
			e.send(sid, 2, "continue")
			e.send(sid, 3, "continue again")
			for i := 0; i < 2; i++ {
				data := e.checkPath(sid, i)
				if bytes.Contains(data, []byte("PRIVATE_ONLY")) || bytes.Count(data, []byte("T1.1")) != 1 || !bytes.Contains(data, []byte("missing input")) {
					t.Fatalf("invalid receipt %s", data[:min(len(data), 410)])
				}
			}
			pg, err := s.Recall(nativeCtx, "T4.1", session.RecallQuery{Index: "T1.1", Mode: "lines", StartLine: 17, EndLine: 17})
			if err != nil || strings.Count(pg.Content, "PRIVATE_ONLY_123") != 1 {
				t.Fatal(pg, err)
			}
			page, _ := json.Marshal(pg)
			if !bytes.Contains(page, []byte(`"sourceIndex":"T1.1"`)) {
				t.Fatal(string(page))
			}
		})
	}
}

func TestP42DesktopConfirmation(t *testing.T) {
	for _, kind := range []string{"send", "steer", "retry"} {
		t.Run(kind, func(t *testing.T) {
			e := newNativeEnv(t, nativeRoutes[0])
			sid := e.create(128000)
			e.send(sid, 1, strings.Repeat("a", 120000))
			e.send(sid, 2, "hello")
			e.send(sid, 3, "again")
			off := false
			options := service.SendTurnReq{SessionID: sid, Text: "continue", ModelID: "api:p41-small", CompactAuto: &off, ClientMessageID: "test-42"}
			var pending string
			if kind == "retry" {
				e.fail.Store(true)
				if a, err := e.b.Session.Send(nativeCtx, service.SendTurnReq{SessionID: sid, Text: "continue", ModelID: e.rt.ID}); err != nil || !a.Accepted {
					t.Fatal(a, err)
				}
				pending = e.wait(sid, 3, true).PendingTurn.PendingTurnID
			}
			run := func(key string) (service.SendAckDTO, error) {
				req := options
				req.CompactVersion = key
				switch kind {
				case "steer":
					return e.b.Session.Steer(nativeCtx, req)
				case "retry":
					return e.b.Session.Retry(nativeCtx, service.RetryTurnReq{SessionID: sid, PendingTurnID: pending, ModelID: req.ModelID, CompactAuto: &off, CompactVersion: key})
				default:
					return e.b.Session.Send(nativeCtx, req)
				}
			}
			before := len(e.requests())
			ack, err := run("")
			if err != nil || ack.Accepted || !ack.NeedsCompactConfirm || ack.CompactVersion == "" || ack.NeedsOversizeConfirm || len(e.requests()) != before {
				t.Fatalf("%+v %v", ack, err)
			}
			if _, err = run(ack.CompactVersion + "invalid"); !errors.Is(err, session.ErrCompactConfirmation) {
				t.Fatal(err)
			}
			ok, err := run(ack.CompactVersion)
			if err != nil || !ok.Accepted {
				t.Fatal(ok, err)
			}
			e.wait(sid, 4, false)
			reqs := e.requests()[before:]
			formal := 0
			for _, r := range reqs {
				if !bytes.Contains(r.Body, []byte("Summarize the conversation above")) {
					formal++
				}
			}
			if formal != 1 || len(reqs) < 3 {
				t.Fatal(fmt.Sprintf("formal=%d all=%d", formal, len(reqs)))
			}
			if _, err := run(ack.CompactVersion); err == nil {
				t.Fatal("replayed permission")
			}
		})
	}
}

func TestP42EffectiveWindow(t *testing.T) {
	e := newNativeEnv(t, nativeRoutes[3])
	sid := e.create(1050000)
	prefs, err := e.b.Settings.RuntimePrefs()
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{false, true, false} {
		prefs.UseLongContextThreshold = on
		if _, err = e.b.Settings.UpdateRuntimePrefs(prefs); err != nil {
			t.Fatal(err)
		}
		d, err := e.b.Session.Open(context.Background(), sid)
		want := 1050000
		if on {
			want = 272000
		}
		if err != nil || d.EffectiveWindow != want || d.PhysicalWindow != 1050000 {
			t.Fatal(on, d.EffectiveWindow, d.PhysicalWindow, err)
		}
	}
	if len(e.requests()) != 0 {
		t.Fatal("settings sent a provider request")
	}
}

// TestP42ACPRolling uses a local JSON-RPC stub and verifies every summary segment.
// TestP42ACPRolling 用本地 JSON-RPC 桩逐段核对 ACP 历史和正式提问。
func TestP42ACPRolling(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = dl.EnsureBaseDirs(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "acp-log.jsonl")
	host := acp.New(acp.Config{RemoteSessionFile: dl.CacheACPSessionsFile(), Profiles: []acp.Profile{{
		ID: "fake", Name: "MockACP", ExplicitPath: os.Args[0], Args: []string{"-test.run=^TestP41ACPHelperProcess$"},
		Env: []string{"WITTY_P41_ACP_HELPER=1", "WITTY_P41_ACP_LOG=" + path}, ProtocolVersion: 1,
	}}})
	sw := provider.NewSwitcher()
	sw.RegisterAgent("acp", host)
	mgr, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: sw})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Create(ctx, session.CreateOptions{ModelID: "acp:fake", ContextWindow: 32000})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 7; i++ {
		txt := fmt.Sprintf("history-label-%02d", i) + strings.Repeat("y", 24000)
		if _, _, err = s.Capsule().AppendTurn(ctx, capsule.TurnRecord{Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: txt}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "answer"}}},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Send(ctx, session.SendRequest{Text: "P42-FIRST", RejectOversizeUnconfirmed: true}, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.Send(ctx, session.SendRequest{Text: "P42-RESUME", RejectOversizeUnconfirmed: true}, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n := bytes.Count(data, []byte("Summarize the conversation above"))
	if n < 2 || bytes.Count(data, []byte("P42-FIRST")) != 1 || bytes.Count(data, []byte("P42-RESUME")) != 1 || bytes.Count(data, []byte("session/resume")) != 1 {
		t.Fatalf("invalid summary/resume count summaries=%d,size=%d", n, len(data))
	}
	for i := 1; i <= 7; i++ {
		marker := fmt.Sprintf("history-label-%02d", i)
		if bytes.Count(data, []byte(marker)) != 1 {
			t.Fatal("missing or duplicate", marker)
		}
	}
	if bytes.Count(data, []byte("[compacted_context]")) < n {
		t.Fatal("omitted previous summary")
	}
}
