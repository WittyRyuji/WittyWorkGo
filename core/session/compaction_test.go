package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"wittycode/core/capsule"
	"wittycode/core/provider"
)

func p42Text(role provider.Role, s string) provider.Message {
	return provider.Message{Role: role, Parts: []provider.Part{{Kind: provider.PartText, Text: s}}}
}

func TestP42Windows(t *testing.T) {
	for _, tc := range []struct {
		raw, hint int
		flag      bool
		want      int
	}{{1050000, 272000, true, 272000}, {1050000, 272000, false, 1050000}, {32000, 272000, true, 32000}, {128000, 0, true, 128000}, {128000, 98000, true, 98000}} {
		b := ResolveWindowBudget(SwitchTarget{ModelID: "fake:test", ContextWindow: tc.raw, Caps: provider.Capabilities{LongContextThreshold: tc.hint}}, tc.flag, 85)
		if b.Window != tc.want || b.Limit != tc.want*85/100 || b.Raw != tc.raw {
			t.Fatal(b)
		}
	}
	b := ResolveWindowBudget(SwitchTarget{ModelID: "gpt:gpt-5.4"}, true, 85)
	if b.Target != 32000 || b.Limit != 231200 {
		t.Fatal(b)
	}
}

func TestP42LongStep(t *testing.T) {
	m, s := p42Session(t)
	ctx := context.Background()
	user := p42Text(provider.RoleUser, "do NOT repeat")
	raw := []provider.Message{user}
	calls := 0
	for i := 1; i <= 60; i++ {
		id := fmt.Sprintf("step-%d", i)
		raw = append(raw, provider.Message{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{Name: "read", ID: id, Arguments: "{}"}}}}, provider.Message{Role: provider.RoleTool, Parts: []provider.Part{{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{Name: "read", CallID: id, Output: strings.Repeat("x", 7000)}}}})
	}
	req := StepRequest{TurnID: "id1", Messages: raw, Target: SwitchTarget{ModelID: "fake:model", ContextWindow: 32000}, FixedTokens: 5000, Summarizer: capsule.SummarizerFunc(func(_ context.Context, r capsule.SummarizeRequest) (string, error) {
		calls++
		if _, e := capsule.StepEnds(r.Messages); e != nil {
			t.Fatal(e)
		}
		if capsule.EstimateMessagesTokens(r.Messages) > 12800 {
			t.Fatal("segment exceeded budget")
		}
		return fmt.Sprintf("done segment %d", calls), nil
	})}
	view, err := s.PrepareStep(ctx, req, nil)
	if err != nil || view.NextStep != 61 || !view.Compacted || calls < 2 {
		t.Fatal(view.NextStep, calls, err)
	}
	if len(view.Messages) < 4 || view.Messages[1].Parts[0].Text != user.Parts[0].Text || view.Messages[len(view.Messages)-1].Parts[0].ToolResult.CallID != "step-60" {
		t.Fatal("lost original or latest step")
	}
	if h, _ := s.Header(); h.CompactionUpTo != 0 || h.LastTurnSeq != 0 {
		t.Fatal("premature commit")
	}
	n := calls
	if _, e := s.PrepareStep(ctx, req, nil); e != nil || calls != n {
		t.Fatal("replayed steps", e)
	}
	turn := capsule.TurnRecord{Messages: append(raw, p42Text(provider.RoleAssistant, "finished"))}
	modified := view
	modified.Messages = append([]provider.Message(nil), view.Messages...)
	modified.Messages[0] = capsule.SummaryMessage("stale")
	if err := s.CommitStepTurn(ctx, modified, turn, nil); err == nil {
		t.Fatal("modified candidate was published")
	}
	if err = s.CommitStepTurn(ctx, view, turn, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.CommitStepTurn(ctx, view, turn, nil); err == nil {
		t.Fatal("duplicate turn accepted")
	}
	h, _ := s.Header()
	if h.CompactionUpTo != 1 || h.LastTurnSeq != 1 {
		t.Fatal(h)
	}
	msgs, _ := s.cap.Messages()
	before := capsule.MessageDigest(msgs)
	s.Close()
	path, _ := m.cfg.Local.SessionCurrentContext(s.sid)
	os.Remove(path)
	s, err = m.Open(ctx, s.sid)
	if err != nil {
		t.Fatal(err)
	}
	msgs, _ = s.cap.Messages()
	if capsule.MessageDigest(msgs) != before {
		t.Fatal("replay drift")
	}
	if rec, ok := s.cap.LastCompaction(); !ok || rec.StepEnd != 60 {
		t.Fatal("bad coverage")
	}
}

func TestP42RestartAfter40(t *testing.T) {
	m, s := p42Session(t)
	src := make([]provider.Message, 0, 800)
	for i := 0; i < 384; i++ {
		src = append(src, p42Text(provider.RoleUser, fmt.Sprintf("row[%03d]", i)), p42Text(provider.RoleAssistant, strings.Repeat("x", 8000)))
	}
	if err := s.cap.WriteCurrentContext(src); err != nil {
		t.Fatal(err)
	}
	first := capsule.MessageDigest(src)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var previous string
	var seen []string
	var calls int
	sum := capsule.SummarizerFunc(func(_ context.Context, r capsule.SummarizeRequest) (string, error) {
		calls++
		if calls == 41 {
			cancel()
			return "", context.Canceled
		}
		if r.PreviousBrief != previous {
			t.Fatalf("missing prior summary at %d", calls)
		}
		for _, msg := range r.Messages {
			if msg.Role == provider.RoleUser {
				seen = append(seen, msg.Parts[0].Text)
			}
		}
		previous = fmt.Sprintf("summary through %d", len(seen))
		return previous, nil
	})
	_, err := s.CompactNow(ctx, CompactOptions{Summarizer: sum}, nil)
	if !errors.Is(err, context.Canceled) || calls != 41 {
		t.Fatal(calls, err)
	}
	cp := s.loadCheckpoint()
	if cp.Completed != 40 || cp.Summary != previous {
		t.Fatal(cp)
	}
	current, _ := s.cap.Messages()
	if capsule.MessageDigest(current) != first {
		t.Fatal("partial commit")
	}
	sid := s.sid
	s.Close()
	s, err = m.Open(context.Background(), sid)
	if err != nil || calls != 41 {
		t.Fatal(err, calls)
	}
	res, err := s.CompactNow(context.Background(), CompactOptions{Summarizer: sum}, nil)
	if err != nil || !res.Compacted || res.TokensAfter > 27200 {
		t.Fatal(err, res)
	}
	current, _ = s.cap.Messages()
	for _, msg := range current[1:] {
		if msg.Role == provider.RoleUser {
			seen = append(seen, msg.Parts[0].Text)
		}
	}
	if len(seen) != 384 {
		t.Fatal(len(seen))
	}
	for i, line := range seen {
		if line != fmt.Sprintf("row[%03d]", i) {
			t.Fatal(i, line)
		}
	}
	if s.loadCheckpoint().JobID != "" {
		t.Fatal("checkpoint retained")
	}
}

func TestP42BoundedRetry(t *testing.T) {
	_, s := p42Session(t)
	ctx := context.Background()
	src := []provider.Message{p42Text(provider.RoleUser, strings.Repeat("first", 12000)), p42Text(provider.RoleAssistant, strings.Repeat("next", 18000)), p42Text(provider.RoleUser, "keep"), p42Text(provider.RoleAssistant, "recent")}
	if e := s.cap.WriteCurrentContext(src); e != nil {
		t.Fatal(e)
	}
	calls := 0
	_, err := s.CompactNow(ctx, CompactOptions{Policy: ContextPolicy{Interval: time.Millisecond}, Summarizer: capsule.SummarizerFunc(func(context.Context, capsule.SummarizeRequest) (string, error) {
		calls++
		if calls > 1 {
			return "", context.DeadlineExceeded
		}
		return "first succeeded", nil
	})}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || calls != 5 || s.loadCheckpoint().Completed != 1 {
		t.Fatal(calls, err)
	}
	var e error
	calls = 0
	_, err = s.CompactNow(ctx, CompactOptions{Summarizer: capsule.SummarizerFunc(func(_ context.Context, r capsule.SummarizeRequest) (string, error) {
		calls++
		if r.PreviousBrief != "first succeeded" {
			e = errors.New("skipped checkpoint")
		}
		return "", &provider.Error{Kind: provider.ErrAuth}
	})}, nil)
	if e != nil || err == nil || calls != 1 {
		t.Fatal(e, err, calls)
	}
	raw, _ := json.Marshal(s.CompressionProgress())
	if strings.Contains(string(raw), "first succeeded") {
		t.Fatal("leaked summary")
	}
}

func TestP42OneUseApproval(t *testing.T) {
	_, s := p42Session(t)
	ctx := context.Background()
	if err := s.cap.WriteCurrentContext([]provider.Message{p42Text(provider.RoleUser, strings.Repeat("q", 200000)), p42Text(provider.RoleAssistant, "ok"), p42Text(provider.RoleUser, "last"), p42Text(provider.RoleAssistant, "reply")}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	req := SendRequest{Target: &SwitchTarget{ModelID: "fake:smaller", ContextWindow: 32000}, AutoCompactDisabled: true, Text: "continue", RejectOversizeUnconfirmed: true, Summarizer: capsule.SummarizerFunc(func(context.Context, capsule.SummarizeRequest) (string, error) { calls++; return "done", nil })}
	prev, e := s.PreviewSend(ctx, req)
	if e != nil || prev.CompactVersion == "" || calls != 0 {
		t.Fatal(prev, e)
	}
	req.CompactVersion = prev.CompactVersion
	changed := req
	changed.Text = "wrong"
	if _, e = s.PreviewSend(ctx, changed); !errors.Is(e, ErrCompactConfirmation) {
		t.Fatal(e)
	}
	h, _ := s.Header()
	bridge := NewStreamBridge(s.ID(), s.seq, nil)
	if _, e = s.prepareModelBeforeSend(ctx, req, bridge, h, buildUserParts(req), false, false, nil); e != nil || calls < 2 {
		t.Fatal(e, calls)
	}
	if _, e = s.PreviewSend(ctx, req); !errors.Is(e, ErrCompactConfirmation) {
		t.Fatal(e)
	}
}

func TestP42ReplanningAndFailures(t *testing.T) {
	for _, tc := range []string{"prefix", "corrupt", "append", "rebuild", "oversize", "stop", "write", "changed", "deleted"} {
		t.Run(tc, func(t *testing.T) {
			m, s := p42Session(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			src := []provider.Message{p42Text(provider.RoleUser, "earliest"), p42Text(provider.RoleAssistant, strings.Repeat("X", 160000)), p42Text(provider.RoleUser, "recent"), p42Text(provider.RoleAssistant, "recent answer")}
			if err := s.cap.WriteCurrentContext(src); err != nil {
				t.Fatal(err)
			}
			path, _ := m.cfg.Local.SessionCheckpoint(s.ID())
			first, prev, calls := 0, "", 0
			sum := capsule.SummarizerFunc(func(_ context.Context, r capsule.SummarizeRequest) (string, error) {
				calls++
				if r.PreviousBrief != prev {
					t.Fatalf("calls=%d prior=%q want %q", calls, r.PreviousBrief, prev)
				}
				if calls == 1 {
					first = capsule.EstimateMessagesTokens(r.Messages)
					switch tc {
					case "oversize":
						return "", &provider.Error{Kind: provider.ErrContextLimit, StatusCode: 413}
					case "stop":
						cancel()
					case "write":
						if err := os.Mkdir(path, 0700); err != nil {
							t.Fatal(err)
						}
					case "deleted":
						s.mu.Lock()
						s.deleted = true
						s.mu.Unlock()
					case "changed":
						if err := s.cap.WriteCurrentContext(append(src, p42Text(provider.RoleUser, "later"))); err != nil {
							t.Fatal(err)
						}
					}
				}
				if calls == 2 {
					if tc == "oversize" && capsule.EstimateMessagesTokens(r.Messages) >= first {
						t.Fatal("failed to shrink")
					}
					if tc == "prefix" || tc == "corrupt" || tc == "append" {
						return "", &provider.Error{Kind: provider.ErrAuth}
					}
				}
				prev = fmt.Sprintf("summary %d", calls)
				return prev, nil
			})
			options := CompactOptions{Summarizer: sum}
			_, err := s.CompactNow(ctx, options, nil)
			switch tc {
			case "prefix", "corrupt", "append":
				if err == nil || s.loadCheckpoint().Completed != 1 {
					t.Fatal(err)
				}
				if tc == "prefix" {
					src[0] = p42Text(provider.RoleUser, "changed first")
					prev = ""
				}
				if tc == "corrupt" {
					if e := os.WriteFile(path, []byte("{bad"), 0600); e != nil {
						t.Fatal(e)
					}
					prev = ""
				}
				if tc == "append" {
					src = append(src, p42Text(provider.RoleUser, "added"), p42Text(provider.RoleAssistant, "tail"))
				}
				if err = s.cap.WriteCurrentContext(src); err != nil {
					t.Fatal(err)
				}
				if _, err = s.CompactNow(ctx, options, nil); err != nil {
					t.Fatal(err)
				}
			case "rebuild":
				if err != nil {
					t.Fatal(err)
				}
				prev = "" // the next call should take the complete first summary
				current, _ := s.cap.Messages()
				prev = capsule.SummaryText(current[0])
				if prev == "" {
					t.Fatal("no previous summary")
				}
				if err = s.cap.WriteCurrentContext(append(current, src...)); err != nil {
					t.Fatal(err)
				}
				if _, err = s.CompactNow(ctx, options, nil); err != nil {
					t.Fatal(err)
				}
			case "oversize":
				if err != nil || calls < 3 {
					t.Fatal(err, calls)
				}
			default:
				if err == nil {
					t.Fatal("should pause")
				}
				if rec, ok := s.cap.LastCompaction(); ok {
					t.Fatal(rec.Summary)
				}
				if tc == "changed" {
					raw, _ := s.cap.Messages()
					if len(raw) != len(src)+1 {
						t.Fatal("lost append")
					}
				}
			}
		})
	}
}

func TestP42PowerLossAfterCommit(t *testing.T) {
	m, s := p42Session(t)
	ctx := context.Background()
	sid := s.ID()
	for i := 1; i <= 4; i++ {
		if _, _, err := s.cap.AppendTurn(ctx, capsule.TurnRecord{Messages: []provider.Message{p42Text(provider.RoleUser, strings.Repeat("abc", 3900)), p42Text(provider.RoleAssistant, "done")}}); err != nil {
			t.Fatal(err)
		}
	}
	old, _ := s.cap.Messages()
	res, err := s.CompactNow(ctx, CompactOptions{Summarizer: capsule.SummarizerFunc(func(context.Context, capsule.SummarizeRequest) (string, error) { return "remember", nil })}, nil)
	if err != nil || !res.Compacted {
		t.Fatal(err)
	}
	current, _ := s.cap.Messages()
	last, _ := s.cap.LastCompaction()
	if err = s.checkpoint(compactCheckpoint{Version: 1, SID: sid, JobID: last.CommitID, Completed: 1, Next: 1, Summary: "remember"}); err != nil {
		t.Fatal(err)
	}
	if err = s.cap.WriteCurrentContext(old); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = m.Open(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	fixed, _ := s.cap.Messages()
	if capsule.MessageDigest(current) != capsule.MessageDigest(fixed) || s.loadCheckpoint().JobID != "" {
		t.Fatal("failed recovery")
	}
	if first, ok := s.cap.LastCompaction(); !ok || first.CommitID != last.CommitID {
		t.Fatal("lost identity")
	}
}

// TestP42ChangedSelection refuses a result produced after the user changed models.
// TestP42ChangedSelection 防止旧模型的迟到摘要覆盖新选择。
func TestP42ChangedSelection(t *testing.T) {
	_, s := p42Session(t)
	src := []provider.Message{p42Text(provider.RoleUser, "before"), p42Text(provider.RoleAssistant, strings.Repeat("X", 60000)), p42Text(provider.RoleUser, "keep"), p42Text(provider.RoleAssistant, "tail")}
	if err := s.cap.WriteCurrentContext(src); err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err := s.CompactNow(context.Background(), CompactOptions{Summarizer: capsule.SummarizerFunc(func(context.Context, capsule.SummarizeRequest) (string, error) {
		calls++
		s.SelectModel(SwitchTarget{ModelID: "fake:changed", ContextWindow: 64000})
		return "obsolete", nil
	})}, nil)
	if err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
	got, _ := s.cap.Messages()
	if capsule.MessageDigest(src) != capsule.MessageDigest(got) {
		t.Fatal("old result committed")
	}
	if s.EffectiveTargetRaw().ModelID != "fake:changed" {
		t.Fatal("overrode user selection")
	}
}
