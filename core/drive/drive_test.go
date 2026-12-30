package drive

import "testing"

// TestP44Scope rejects stale or out-of-scope reuse.
// TestP44Scope 拒绝过期或越权复用。
func TestP44Scope(t *testing.T) {
	m := NewProjectMap()
	d := DependencySet{{Tree: "root", Identity: "1", Path: "p", Digest: "v"}}
	q := ToolFingerprint{Tool: "read", Scope: "a"}
	m.Remember(d, q, []byte("a\nb"))
	if r, ok := m.Lookup(d, q); !ok || len(r.Lines) != 2 {
		t.Fatal(r)
	}
	for _, v := range []ToolFingerprint{{Tool: "read", Scope: "b"}, {Tool: "read", Scope: "a", Offset: 1}, {Tool: "shell", Scope: "a"}} {
		if _, ok := m.Lookup(d, v); ok {
			t.Fatal(v)
		}
	}
	m.Invalidate("root", "p")
	if _, ok := m.Lookup(d, q); ok {
		t.Fatal("stale")
	}
}
