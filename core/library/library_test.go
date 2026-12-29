package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wittycode/core"
)

// region Test helpers -------------------------------------------------------

// actor creates a distinct session with the same local agent name.
// actor 在不同会话中使用同一局部执行者名称。
func actor(sid string) core.AgentRef {
	return core.AgentRef{SessionID: core.SessionID(sid), AgentID: "main", TurnID: "turn", Epoch: 1}
}

// request creates a single-resource test request.
// request 创建一个单目标测试请求。
func request(root, id string, a core.AgentRef, path string, write bool) BorrowRequest {
	return BorrowRequest{Root: root, ID: RequestID(id), Agent: a, CallID: id, InstanceID: id, ToolIndex: id, Resources: []ResourceAccess{{Path: path, Tree: path == ".", Write: write}}}
}

// mustGrant bounds unexpected waits in tests.
// mustGrant 限制测试中意外的资源等待。
func mustGrant(t *testing.T, l *Library, r BorrowRequest) BorrowGrant {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	g, err := l.Acquire(ctx, r)
	if err != nil {
		t.Fatal(r.ID, err)
	}
	return g
}

// put writes an actual file and returns its observed state.
// put 修改真实临时文件并返回实际观测。
func put(t *testing.T, root, path, text string) ChangeEvidence {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := Version(root, path)
	if err != nil {
		t.Fatal(err)
	}
	return ChangeEvidence{Path: path, Exists: true, Digest: v.Digest, Mode: v.Mode}
}

// closeWrite submits the complete change evidence of a finished operation.
// closeWrite 提交已停止操作的完整变更证据。
func closeWrite(t *testing.T, l *Library, g BorrowGrant, changes ...ChangeEvidence) Record {
	t.Helper()
	r, err := l.Complete(t.Context(), Completion{Grant: g, InstanceID: string(g.RequestID), Quiescent: true, Complete: true, Changes: changes})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// queuedResult reports a synchronized acquisition outcome.
// queuedResult 传递已同步的准入结果。
type queuedResult struct {
	grant BorrowGrant
	err   error
}

// waitForQueue blocks on a real queue event, never on a scheduling delay.
// waitForQueue 通过实际入队事件同步，不依赖调度延时。
func waitForQueue(t *testing.T, l *Library, r BorrowRequest) <-chan queuedResult {
	t.Helper()
	queued := make(chan struct{}, 1)
	done := make(chan queuedResult, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	t.Cleanup(cancel)
	r.Notify = func(e Event) {
		if e.Kind == core.KindLibraryQueued {
			queued <- struct{}{}
		}
	}
	go func() {
		defer cancel()
		g, err := l.Acquire(ctx, r)
		done <- queuedResult{grant: g, err: err}
	}()
	select {
	case <-queued:
	case res := <-done:
		t.Fatalf("expected queue: %+v", res)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return done
}

// snapshot captures a resource or fails at the caller.
// snapshot 获取资源状态并在调用点报告错误。
func snapshot(t *testing.T, l *Library, root, path string) FileState {
	t.Helper()
	s, err := l.Snapshot(root, path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

//endregion
// region Concurrency --------------------------------------------------------

// TestP43FIFOAndVersions checks owner bypass, reader fairness and stale edits.
// TestP43FIFOAndVersions 验证持有者可继续写入、读写公平和旧版本保护。
func TestP43FIFOAndVersions(t *testing.T) {
	root := t.TempDir()
	l := New(nil)
	a, b, c := actor("a"), actor("b"), actor("c")
	put(t, root, "x", "base")
	readA := mustGrant(t, l, request(root, "readA", a, "x", false))
	readB := mustGrant(t, l, request(root, "readB", b, "x", false))
	if got := snapshot(t, l, root, "x"); got.Owner != (core.AgentRef{}) || len(got.Readers) != 2 {
		t.Fatal(got)
	}
	first := waitForQueue(t, l, request(root, "first", a, "x", true))
	late := waitForQueue(t, l, request(root, "late", c, "x", false))
	if err := l.Release(readA); err != nil {
		t.Fatal(err)
	}
	if err := l.Release(readB); err != nil {
		t.Fatal(err)
	}
	writer := <-first
	if writer.err != nil {
		t.Fatal(writer.err)
	}
	select {
	case <-late:
		t.Fatal("reader overtook writer")
	default:
	}
	closeWrite(t, l, writer.grant, put(t, root, "x", "one"))
	reader := <-late
	if reader.err != nil {
		t.Fatal(reader.err)
	}
	old, err := Version(root, "x")
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Release(reader.grant); err != nil {
		t.Fatal(err)
	}
	r := request(root, "b", b, "x", true)
	r.Expected = map[string]FileVersion{"x": old}
	stale := waitForQueue(t, l, r)
	g := mustGrant(t, l, request(root, "again", a, "x", true))
	closeWrite(t, l, g, put(t, root, "x", "two"))
	if err = l.EndTurn(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if !errors.Is((<-stale).err, ErrConflict) {
		t.Fatal("stale overwritten")
	}
	if err = l.Release(readA); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if _, err = l.Acquire(t.Context(), request(root, "old", a, "x", true)); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
}

// TestP43AtomicGroupsAndCycle exercises cross-turn cycles, cancellation and alias identity.
// TestP43AtomicGroupsAndCycle 覆盖跨回合循环等待、取消与硬链接身份。
func TestP43AtomicGroupsAndCycle(t *testing.T) {
	root := t.TempDir()
	l := New(nil)
	a, b := actor("a"), actor("b")
	g := mustGrant(t, l, request(root, "x", a, "x", true))
	closeWrite(t, l, g, put(t, root, "x", "a"))
	g = mustGrant(t, l, request(root, "y", b, "y", true))
	closeWrite(t, l, g, put(t, root, "y", "b"))
	r := request(root, "mixed", a, "y", true)
	r.Resources = append(r.Resources, ResourceAccess{Path: "z", Write: true})
	pending := waitForQueue(t, l, r)
	if s := snapshot(t, l, root, "z"); s.Writer != 0 || s.Owner.AgentID != "" {
		t.Fatal("partial grant")
	}
	if err := os.Link(filepath.Join(root, "x"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := l.Acquire(ctx, request(root, "cycle", b, "alias", true)); !errors.Is(err, ErrDeadlock) {
		t.Fatal(err)
	}
	if !l.Cancel(a, "mixed") || !errors.Is((<-pending).err, context.Canceled) {
		t.Fatal("cancel failed")
	}
	if _, err := l.Acquire(ctx, r); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	other := t.TempDir()
	otherRead := mustGrant(t, l, request(other, "x", b, "x", false))
	if err := l.Release(otherRead); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Acquire(ctx, request(root, "escape", a, "../escape", true)); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
}

//endregion
// region Scope reconciliation ----------------------------------------------

// TestP43Reduction covers net changes, concurrent external edits, moves and retained ownership.
// TestP43Reduction 覆盖净变化、外部修改、移动和已有归属。
func TestP43Reduction(t *testing.T) {
	root := t.TempDir()
	l := New(nil)
	a, b := actor("a"), actor("b")
	g := mustGrant(t, l, request(root, "first", a, "a", true))
	closeWrite(t, l, g, put(t, root, "a", "owned"))
	put(t, root, "c", "original")
	put(t, root, "f", "moved")
	put(t, root, "e", "deleted")
	g = mustGrant(t, l, request(root, "tree", a, ".", true))
	wait := waitForQueue(t, l, request(root, "claim", b, "b", true))
	changes := []ChangeEvidence{put(t, root, "b", "written"), put(t, root, "c", "changed"), put(t, root, "c", "original"), put(t, root, "temp", "transient")}
	for _, p := range []string{"temp", "e"} {
		if err := os.Remove(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
		changes = append(changes, ChangeEvidence{Path: p})
	}
	if err := os.Rename(filepath.Join(root, "f"), filepath.Join(root, "g")); err != nil {
		t.Fatal(err)
	}
	v, err := Version(root, "g")
	if err != nil {
		t.Fatal(err)
	}
	changes = append(changes, ChangeEvidence{Path: "g", OldPath: "f", Exists: true, Digest: v.Digest, Mode: v.Mode})
	put(t, root, "d", "external")
	c := Completion{Grant: g, InstanceID: "tree", Changes: changes, Complete: true}
	if _, err = l.Complete(t.Context(), c); !errors.Is(err, ErrRunning) {
		t.Fatal(err)
	}
	if snapshot(t, l, root, "z").Writer == 0 {
		t.Fatal("released living tree")
	}
	c.Quiescent = true
	r, err := l.Complete(t.Context(), c)
	if !errors.Is(err, ErrReview) || len(r.Pending) != 1 || len(r.Changes) != 9 {
		t.Fatalf("%v %+v", err, r)
	}
	for _, p := range []string{"a", "b", "e", "f", "g"} {
		if s := snapshot(t, l, root, p); s.Owner != a || s.Review || s.Writer != 0 {
			t.Fatalf("%s: %+v", p, s)
		}
	}
	for _, p := range []string{"c", "temp", "z"} {
		if s := snapshot(t, l, root, p); s.Owner.AgentID != "" || s.Review {
			t.Fatal(s)
		}
	}
	select {
	case <-wait:
		t.Fatal("gap at reduction")
	default:
	}
	if _, err = l.Acquire(t.Context(), request(root, "d", b, "d", true)); !errors.Is(err, ErrReview) {
		t.Fatal(err)
	}
	if err = l.Reconcile(t.Context(), a.SessionID, "tree", true, nil); err != nil {
		t.Fatal(err)
	}
	if snapshot(t, l, root, "d").Review {
		t.Fatal("review stuck")
	}
	if err = l.EndTurn(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	result := <-wait
	// The queued create lost its missing-file baseline while waiting.
	// 原创建请求等待时文件已出现，必须拒绝旧基线并重新准入。
	if !errors.Is(result.err, ErrConflict) {
		t.Fatal("stale create", result.err)
	}
	fresh := mustGrant(t, l, request(root, "fresh", b, "b", true))
	closeWrite(t, l, fresh)
	if _, err = l.Complete(t.Context(), c); !errors.Is(err, ErrStale) {
		t.Fatal("late complete")
	}
}

// failingJournal models a disk failure after successful admission.
// failingJournal 模拟成功准入后的写盘失败。
type failingJournal struct{}

// Save fails only after a writer could have started.
// Save 仅在写入者可能已执行后注入失败。
func (failingJournal) Save(_ Record, initial bool) error {
	if !initial {
		return os.ErrPermission
	}
	return nil
}

// TestP43DiskFailure protects undurable changes even after the owning turn ends.
// TestP43DiskFailure 验证修改记录写入失败后即使回合结束也不能开放存疑范围。
func TestP43DiskFailure(t *testing.T) {
	root := t.TempDir()
	l := New(failingJournal{})
	a := actor("a")
	g := mustGrant(t, l, request(root, "first", a, "x", true))
	c := Completion{Grant: g, InstanceID: "first", Complete: true, Quiescent: true, Changes: []ChangeEvidence{put(t, root, "x", "x")}}
	if _, err := l.Complete(t.Context(), c); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if err := l.EndTurn(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if !snapshot(t, l, root, "x").Review {
		t.Fatal("missing barrier")
	}
}

//endregion

// TestP43PatchRecheck compares the current physical file before refreshing a stale patch.
// TestP43PatchRecheck 验证同文件的无关改动可精确复核，执行前再改动仍会失效。
func TestP43PatchRecheck(t *testing.T) {
	root := t.TempDir()
	l := New(nil)
	put(t, root, "x", "before")
	v, err := Version(root, "x")
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "x", "before after")
	r := request(root, "patch", actor("s"), "x", true)
	r.Expected = map[string]FileVersion{"x": v}
	r.Recheck = func(p string, data []byte) bool { return p == "x" && string(data) == "before after" }
	g := mustGrant(t, l, r)
	put(t, root, "x", "after")
	if err = l.Validate(t.Context(), g); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = l.Complete(t.Context(), Completion{Grant: g, InstanceID: "patch", Complete: true, Quiescent: true}); !errors.Is(err, ErrReview) {
		t.Fatal(err)
	}
}

// TestP43LateWriterAfterClose prevents ownership resurrection after interrupted cleanup.
// TestP43LateWriterAfterClose 禁止清理等待中断后迟到的写入使所有权复活。
func TestP43LateWriterAfterClose(t *testing.T) {
	l := New(nil)
	root := t.TempDir()
	a := actor("a")
	g := mustGrant(t, l, request(root, "old", a, "x", true))
	if err := l.CloseSession(t.Context(), a.SessionID, true); !errors.Is(err, ErrRunning) {
		t.Fatal("delete during write", err)
	}
	closed, cancel := context.WithCancel(t.Context())
	cancel()
	if err := l.EndTurn(closed, a); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if snapshot(t, l, root, "x").Writer == 0 {
		t.Fatal("lost active writer")
	}
	closeWrite(t, l, g, put(t, root, "x", "late"))
	if state := snapshot(t, l, root, "x"); state.Writer != 0 || state.Owner.AgentID != "" {
		t.Fatal("resurrected", state)
	}
}

// TestP43ReviewRevokesOldPatch stops even a still-matching edit from crossing a review.
// TestP43ReviewRevokesOldPatch 禁止核对前生成的旧补丁凭相同上下文越过恢复边界。
func TestP43ReviewRevokesOldPatch(t *testing.T) {
	l := New(nil)
	root := t.TempDir()
	a, b := actor("a"), actor("b")
	put(t, root, "x", "user")
	stale, err := Version(root, "x")
	if err != nil {
		t.Fatal(err)
	}
	g := mustGrant(t, l, request(root, "old", a, "x", true))
	put(t, root, "x", "changed user")
	if _, err = l.Complete(t.Context(), Completion{Grant: g, InstanceID: "old", Complete: true, Quiescent: true}); !errors.Is(err, ErrReview) {
		t.Fatal(err)
	}
	if err = l.Reconcile(t.Context(), a.SessionID, "old", true, nil); err != nil {
		t.Fatal(err)
	}
	r := request(root, "stale", b, "x", true)
	r.Expected = map[string]FileVersion{"x": stale}
	r.Recheck = func(string, []byte) bool { return true }
	if _, err = l.Acquire(t.Context(), r); !errors.Is(err, ErrConflict) {
		t.Fatal("stale edit", err)
	}
	fresh, err := l.Baseline(root, "x")
	if err != nil {
		t.Fatal(err)
	}
	r = request(root, "refreshed", b, "x", true)
	r.Expected = map[string]FileVersion{"x": fresh}
	closeWrite(t, l, mustGrant(t, l, r))
}
