package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

func p42Session(t *testing.T) (*Manager, *Session) {
	t.Helper()
	local, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: local})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	s, err := m.Create(context.Background(), CreateOptions{ModelID: "fake:model", ContextWindow: 32000})
	if err != nil {
		t.Fatal(err)
	}
	return m, s
}

func TestP42RuntimeLifecycle(t *testing.T) {
	m, s := p42Session(t)
	ctx := context.Background()
	sid := s.ID()
	var wire bytes.Buffer
	events := core.DataEmitterFunc(func(_ context.Context, evt core.DataWitty) error {
		if wire.Len() < 1<<16 {
			return EncodeSSE(&wire, evt)
		}
		return nil
	})
	tr := capsule.TurnRecord{TurnSeq: 1}
	for _, ordinal := range []int{1, 2} {
		call := &provider.ToolCall{Name: "git", ID: fmt.Sprint("call-", ordinal)}
		log, err := s.BeginToolLog(1, ordinal, *call, events)
		if err != nil {
			t.Fatal(err)
		}
		block := bytes.Repeat([]byte("X"), 1<<20)
		copy(block, []byte("early_NEVER_FORWARD\n"))
		for i := 0; i < 30; i++ {
			if i == 4 {
				copy(block, []byte("MIDDLE_FAILURE_mark\n"))
			}
			if err := log.WriteChunk("stdout", block); err != nil {
				t.Fatal(err)
			}
		}
		if err := log.WriteChunk("stderr", []byte("\nError 尾部\nfinal\n")); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(wire.String(), "early_NEVER_FORWARD") {
			t.Fatal("no real-time stream")
		}
		rc := ordinal - 1
		result, err := log.Finish("ok", &rc, "build failed")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(result.Output, "NEVER_FORWARD") || !strings.Contains(result.Output, `"tool":"git"`) {
			t.Fatal(result)
		}
		if _, err = log.Finish("ok", &rc, ""); err == nil {
			t.Fatal("duplicate completion accepted")
		}
		tr.Messages = append(tr.Messages, provider.Message{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartToolCall, ToolCall: call}}}, provider.Message{Role: provider.RoleTool, Parts: []provider.Part{{Kind: provider.PartToolResult, ToolResult: &result}}})
		page, err := s.Recall(ctx, "T1.3", RecallQuery{Index: fmt.Sprintf("T1.%d", ordinal), Mode: "full"})
		if err != nil || !page.HasMore || !strings.Contains(page.Content, "NEVER_FORWARD") {
			t.Fatal(err)
		}
	}
	if _, _, err := s.cap.AppendTurn(ctx, tr); err != nil {
		t.Fatal(err)
	}
	shard, _ := m.cfg.Local.SessionContextShard(sid, 0)
	raw, _ := os.ReadFile(shard)
	if bytes.Contains(raw, []byte("NEVER_FORWARD")) || len(raw) > 8192 {
		t.Fatal(len(raw))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := m.Open(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Recall(ctx, "T2.1", RecallQuery{Index: "T1.1", Mode: "full"})
	if err != nil || page.LogState != "expired" {
		t.Fatalf("successful log: %s %v", page.LogState, err)
	}
	if _, err := s.cap.RebuildIndex(ctx); err != nil {
		t.Fatal(err)
	}
	zero := 0
	page, err = s.Recall(ctx, "T2.2", RecallQuery{Index: "T1.2", Mode: "keyword", Keyword: "ERROR", Context: &zero})
	if err != nil || !strings.Contains(page.Content, "尾部") || strings.Contains(page.Content, "X") {
		t.Fatal(err, page.Content[:min(50, len(page.Content))])
	}
	if _, e := s.BeginToolLog(1, 1, provider.ToolCall{ID: "replayed", Name: "git"}, nil); e == nil {
		t.Fatal("expired log index reused")
	}
	if err = s.ClearRuntimeLogs(ctx); err != nil {
		t.Fatal(err)
	}
	page, err = s.Recall(ctx, "T2.3", RecallQuery{Index: "T1.2", Mode: "full"})
	if err != nil || page.LogState != "cleared" {
		t.Fatal(page, err)
	}
	if err = m.Delete(ctx, sid); err != nil {
		t.Fatal(err)
	}
	dir, _ := m.cfg.Local.SessionRuntime(sid)
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("runtime still present")
	}
}

func TestP42RecallPages(t *testing.T) {
	_, s := p42Session(t)
	text := "diff --git a/foo b/foo\n--- a/foo\n+++ b/foo\n@@ -1 +1 @@\n-hello\n+Error🚧中\n+Error again\n+done\n" + "diff --git a/not b/not\n@@ -1 +1 @@\n" + strings.Repeat("长行\\\t🚧", 5500) + "\r\nend"
	log, err := s.BeginToolLog(1, 1, provider.ToolCall{ID: "test", Name: "git"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = log.WriteChunk("stdout", []byte(text)); err != nil {
		t.Fatal(err)
	}
	if _, err = log.Finish("timeout", nil, "oops"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	q := RecallQuery{Index: "T1.1", Mode: "full", Slice: 256}
	var content strings.Builder
	for i := 0; i < 500; i++ {
		p, err := s.Recall(ctx, "T2.1", q)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(p)
		if capsule.EstimateTokens(string(data)) > q.Slice {
			t.Fatal("overflow")
		}
		content.WriteString(p.Content)
		if !p.HasMore {
			break
		}
		if q.Cursor == p.NextCursor {
			t.Fatal("stalled")
		}
		q.Cursor = p.NextCursor
	}
	if content.String() != text {
		t.Fatal("page loss", content.Len(), len(text))
	}
	q.Mode = "lines"
	q.StartLine = 6
	q.EndLine = 7
	if _, e := s.Recall(ctx, "T2.2", q); e == nil {
		t.Fatal("cursor reuse")
	}
	q.Cursor = ""
	p, err := s.Recall(ctx, "T2.2", q)
	if err != nil || strings.Count(p.Content, "Error") != 2 {
		t.Fatal(p, err)
	}
	for _, a := range []RecallQuery{{Index: q.Index, Mode: "keyword", Keyword: "Error"}, {Index: q.Index, Mode: "diff", File: "foo"}} {
		p, e := s.Recall(ctx, "T2.3", a)
		if e != nil || strings.Count(p.Content, "Error") != 2 || strings.Contains(p.Content, "长行") {
			t.Fatal(e, p.Content[:min(len(p.Content), 100)])
		}
	}
	if _, e := s.Recall(ctx, "T2.4", RecallQuery{Index: "../T1.1", Mode: "full"}); e == nil {
		t.Fatal("invalid index")
	}
}
