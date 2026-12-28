package capsule

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"wittycode/core/provider"
)

func TestP42Projection(t *testing.T) {
	for _, n := range []int{255, 256, 512, 513, 3000, 4095, 4096, 4097} {
		body := strings.Repeat("x", 4*n)
		args := `{"path":"z","body":"` + strings.Repeat("x", 18000) + `"}`
		src := []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "review"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: "id1", Name: "write", Arguments: args}}}},
			{Role: provider.RoleTool, Parts: []provider.Part{{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{Name: "write", CallID: "id1", Output: body}}}},
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "new"}}},
		}
		before := MessageDigest(src)
		for _, disabled := range []bool{false, true} {
			opts := ProjectionOptions{Keep: 1, Disabled: disabled}
			p := Project(src, opts)
			if (p.Messages[2].Parts[0].ToolResult.Output == body) != (n <= 4096) {
				t.Fatal(n)
			}
			got := p.Messages[1].Parts[0].ToolCall.Arguments
			if (got == args) != disabled || !json.Valid([]byte(got)) {
				t.Fatal(n, disabled)
			}
			if before != MessageDigest(src) || MessageDigest(p.Messages) != MessageDigest(Project(p.Messages, opts).Messages) {
				t.Fatal("unstable projection")
			}
		}
	}
}
func TestP42RegisteredAttachment(t *testing.T) {
	digest := strings.Repeat("3", 64)
	tag := fmt.Sprintf(`<file id="8" name="s.txt" path="z" sha256="%s" bytes="3" brief="example">aaa</file>`, digest[:16])
	part := func(s string) provider.Part { return provider.Part{Kind: provider.PartText, Text: s} }
	src := []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{part(tag), part("quote " + tag), part(strings.Replace(tag, "id=\"8\"", "id=\"9\"", 1))}}}
	projected := Project(src, ProjectionOptions{Seen: map[string]SeenAttachment{digest: {ID: 8, Name: "s.txt", Bytes: 3, Path: "z"}}})
	if projected.MaskedCount != 1 || strings.Contains(projected.Messages[0].Parts[0].Text, "aaa") {
		t.Fatal(projected)
	}
	c, _, _ := newTestCapsule(t, nil)
	if _, _, err := c.AppendTurn(context.Background(), TurnRecord{Messages: src}); err != nil {
		t.Fatal(err)
	}
	w, e := c.LoadWindow()
	if e != nil || w.Turns[0].UserBlocks[0].Brief != "example" || w.Turns[0].UserBlocks[0].Index != "8" {
		t.Fatal(w, e)
	}
}
func TestP42ParallelPairs(t *testing.T) {
	call := func(id string) provider.Part {
		return provider.Part{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: id}}
	}
	result := func(id string) provider.Message {
		return provider.Message{Role: provider.RoleTool, Parts: []provider.Part{{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{CallID: id}}}}
	}
	group := []provider.Message{{Role: provider.RoleAssistant, Parts: []provider.Part{call("1"), call("2")}}, result("2"), result("1")}
	if ends, e := StepEnds(group); e != nil || len(ends) != 1 || ends[0] != 3 {
		t.Fatal(ends, e)
	}
	for _, bad := range [][]provider.Message{group[:2], group[1:], append(group, result("2")), {{Role: provider.RoleAssistant, Parts: []provider.Part{call("1"), call("1")}}}} {
		if _, e := StepEnds(bad); e == nil {
			t.Fatal("bad group accepted")
		}
	}
}
