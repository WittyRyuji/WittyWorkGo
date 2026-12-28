package capsule

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"wittycode/core/provider"
)

func TestP42CallIndex(t *testing.T) {
	c, dl, sid := newTestCapsule(t, nil)
	turn := makeTurn(1, "check", "", "test")
	calls := provider.Message{Role: provider.RoleAssistant}
	results := provider.Message{Role: provider.RoleTool}
	for i := 1; i <= 100; i++ {
		id := fmt.Sprintf("call-%d", i)
		calls.Parts = append(calls.Parts, provider.Part{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{Name: "shell", ID: id}})
		r := ToolOutcome{Tool: "git", Index: fmt.Sprintf("T1.%d", i), Status: "ok"}
		if i == 37 {
			r.Status = "failed"
			r.Summary = strings.Repeat("故障🚧", 90)
		}
		raw, _ := json.Marshal(r)
		results.Parts = append([]provider.Part{{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{Name: "shell", CallID: id, Output: string(raw), IsError: i == 37}}}, results.Parts...)
	}
	turn.Messages = append(turn.Messages[:1], calls, results)
	if _, _, err := c.AppendTurn(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	check := func(c *Capsule) {
		for i := 1; i <= 100; i++ {
			r, err := c.ToolCall(1, i)
			if err != nil || r.CallID != fmt.Sprintf("call-%d", i) || r.RecordSeq == 0 || r.Tool != "git" || i != 37 && r.Summary != "" || i == 37 && len([]rune(r.Summary)) != 100 {
				t.Fatal(i, r, err)
			}
		}
		w, err := c.LoadWindow()
		if err != nil || w.Turns[0].AssistantBlocks[100].Index != "T1.100" {
			t.Fatal(err)
		}
	}
	check(c)
	c.Close()
	path, _ := dl.SessionSelfDB(sid)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	opened, err := New(Config{Local: dl, SessionID: sid})
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	check(opened)
}
