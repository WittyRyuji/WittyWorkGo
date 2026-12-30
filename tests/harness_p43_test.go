// P4.3 exercises actual temporary files through a controlled host adapter.
// P4.3 使用受控宿主适配器验证真实临时文件与跨会话生命周期。
package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wittycode/core"
	"wittycode/core/harness"
	"wittycode/core/library"
	"wittycode/core/provider"
	"wittycode/core/router"
	"wittycode/core/session"
	"wittycode/core/tool"
)

// newP43Manager creates one isolated host with no registered production tools.
// newP43Manager 创建未注册正式工具的隔离宿主。
func newP43Manager(t *testing.T, dl *core.DataLocal) *session.Manager {
	t.Helper()
	m, err := session.NewManager(session.ManagerConfig{Runner: harness.NewRunner(), Local: dl, Switcher: provider.NewSwitcher()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// TestP43DispatcherRecords binds one hundred real executions to distinct private records.
// TestP43DispatcherRecords 将一百次实际执行分别绑定到独立本地记录。
func TestP43DispatcherRecords(t *testing.T) {
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newP43Manager(t, dl)
	s, err := m.Create(t.Context(), session.CreateOptions{ModelID: "test:m1"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := m.Create(t.Context(), session.CreateOptions{ModelID: "test:m1"})
	if err != nil || s.Resources() != other.Resources() {
		t.Fatal("host isolation", err)
	}
	root := t.TempDir()
	a := core.AgentRef{SessionID: s.ID(), AgentID: "main", TurnID: "test", Epoch: 1}
	invoked := 0
	checks := 0
	parse := func(call provider.ToolCall) (tool.Invocation, error) {
		return tool.ParseShell("build", nil, func(ctx context.Context, env tool.Env, cmd tool.ShellCommand) (tool.Result, error) {
			invoked++
			data := []byte(call.ID)
			path := filepath.Join(env.WorkDir, "artifact")
			if err := os.WriteFile(path, data, 0600); err != nil {
				return tool.Result{}, err
			}
			info, err := os.Stat(path)
			if err != nil {
				return tool.Result{}, err
			}
			if err = env.WriteChunk("stdout", data); err != nil {
				return tool.Result{}, err
			}
			code := 0
			if invoked == 100 {
				code = 3
			}
			return tool.Result{ExitCode: &code, Evidence: tool.ExecutionEvidence{Quiescent: true, Complete: true, Changes: []tool.ChangeEvidence{tool.Written("artifact", data, uint32(info.Mode()))}}}, nil
		})
	}
	var last uint32
	kinds := map[core.WittyKind]int{}
	emit := core.DataEmitterFunc(func(ctx context.Context, e core.DataWitty) error {
		if e.Seq <= last || e.SessionID != s.ID() || e.Timestamp == 0 || core.DataWittyValidate(e) != nil {
			t.Errorf("invalid envelope %+v", e)
		}
		last = e.Seq
		kinds[e.Kind]++
		return nil
	})
	cfg := router.DispatchConfig{Session: s, Root: root, Parse: parse, Emit: emit, Check: func(context.Context, provider.ToolCall, []tool.Access) error {
		checks++
		if checks == 202 {
			return errors.New("access downgraded")
		}
		return nil
	}}
	d, err := router.NewRouter(cfg, a, router.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	advance := func(k router.Signal, calls ...router.CallState) {
		if _, err := d.Apply(t.Context(), router.Event{Agent: a, Signal: k, Calls: calls, HasContent: true}); err != nil {
			t.Fatalf("%v %v", k, err)
		}
	}
	advance(router.Begin)
	for i := 1; i <= 101; i++ {
		advance(router.BudgetReady)
		call := provider.ToolCall{ID: fmt.Sprintf("call-%d", i), Name: "shell"}
		index := fmt.Sprintf("T1.%d", i)
		advance(router.Response, router.CallState{Index: index, Tool: call.Name, CallID: call.ID, Signature: call.ID})
		result, err := d.Dispatch(t.Context(), router.InvocationRequest{Turn: 1, Ordinal: i, Call: call})
		if err != nil || result.CallID != call.ID || result.IsError != (i >= 100) || !strings.Contains(result.Output, index) {
			t.Fatal(i, result, err)
		}
		if i == 101 && !strings.Contains(result.Output, `"executed":false`) {
			t.Fatal(result)
		}
		state, err := s.Resources().Snapshot(root, "artifact")
		if err != nil || state.Owner != a || state.Writer != 0 {
			t.Fatal(state, err)
		}
		advance(router.Advance)
	}
	if invoked != 100 || kinds[core.KindLibraryScopeReduced] != 100 || kinds[core.KindHarnessDispatched] != 100 || kinds[core.KindHarnessNotDispatched] != 1 {
		t.Fatal(invoked, kinds)
	}
	advance(router.BudgetReady)
	advance(router.Response)
	advance(router.Advance)
	if err := m.Resources().EndTurn(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if state, _ := s.Resources().Snapshot(root, "artifact"); state.Owner.AgentID != "" {
		t.Fatal("orphaned ownership")
	}
	if err = s.ClearRuntimeLogs(t.Context()); err != nil {
		t.Fatal(err)
	}
	dir, _ := dl.SessionRuntime(s.ID())
	if _, err = os.Stat(filepath.Join(dir, "T1.101.log")); !os.IsNotExist(err) {
		t.Fatal("invented process log")
	}
	records, err := os.ReadDir(filepath.Join(dir, "change"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range records {
		data, err := os.ReadFile(filepath.Join(dir, "change", f.Name()))
		var rec library.Record
		if err != nil || json.Unmarshal(data, &rec) != nil || rec.Agent != a || rec.InstanceID+".json" != f.Name() || !rec.Finished || seen[rec.ToolIndex] {
			t.Fatal(f.Name(), err)
		}
		seen[rec.ToolIndex] = true
	}
	if len(seen) != 101 {
		t.Fatal("missing records", len(seen))
	}
}

// TestP43RecoverUnopenedSession protects another session before opening the interrupted one.
// TestP43RecoverUnopenedSession 验证重启时未打开会话的存疑资源仍受保护。
func TestP43RecoverUnopenedSession(t *testing.T) {
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	m := newP43Manager(t, dl)
	s, err := m.Create(t.Context(), session.CreateOptions{ModelID: "test:m1"})
	if err != nil {
		t.Fatal(err)
	}
	a := core.AgentRef{SessionID: s.ID(), AgentID: "main", TurnID: "recovery", Epoch: 1}
	req := library.BorrowRequest{ID: "first", Root: root, ToolIndex: "T1.1", InstanceID: "unfinished", CallID: "c", Agent: a, Resources: []library.ResourceAccess{{Path: "x", Write: true}}}
	grant, err := m.Resources().Acquire(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "x"), []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Resources().Complete(t.Context(), library.Completion{Grant: grant, InstanceID: "unfinished", Quiescent: true, Complete: true}); !errors.Is(err, library.ErrReview) {
		t.Fatal(err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	next := newP43Manager(t, dl)
	other, err := next.Create(t.Context(), session.CreateOptions{ModelID: "test:m2"})
	if err != nil {
		t.Fatal(err)
	}
	req.Agent.SessionID = other.ID()
	if _, err = next.Resources().Acquire(t.Context(), req); !errors.Is(err, library.ErrReview) {
		t.Fatal(err)
	}
	if err = next.Delete(t.Context(), a.SessionID); !errors.Is(err, library.ErrReview) {
		t.Fatal("deletion must preserve barriers", err)
	}
	if err = next.Resources().Reconcile(t.Context(), a.SessionID, "unfinished", true, nil); err != nil {
		t.Fatal(err)
	}
	if state, _ := next.Resources().Snapshot(root, "x"); state.Review || state.Owner.AgentID != "" {
		t.Fatal(state)
	}
}

// controlledEdit is a non-shell test invocation with a pinned original context.
// controlledEdit 用固定原文验证与命令解释无关的受控修改工具。
type controlledEdit struct{}

// Access declares only the file used by this test operation.
// Access 仅声明本次操作实际使用的文件。
func (controlledEdit) Access() []tool.Access {
	return []tool.Access{{Mode: tool.AccessModify, Scope: tool.ScopeFile, Paths: []string{"name"}}}
}

// PatchContext exposes the exact original for a conditional recheck.
// PatchContext 提供精确复核所需的原文。
func (controlledEdit) PatchContext(string) []byte { return []byte("target") }

// Run writes an exact replacement and simulates a child not yet reaped.
// Run 写入精确替换结果并模拟子进程尚未完成回收。
func (controlledEdit) Run(_ context.Context, env tool.Env) (tool.Result, error) {
	name := filepath.Join(env.WorkDir, "name")
	data, err := os.ReadFile(name)
	if err != nil {
		return tool.Result{}, err
	}
	data, err = tool.ExactPatch(data, []byte("target"), []byte("patched"))
	if err != nil {
		return tool.Result{}, err
	}
	if err = os.WriteFile(name, data, 0600); err != nil {
		return tool.Result{}, err
	}
	info, err := os.Stat(name)
	if err != nil {
		return tool.Result{}, err
	}
	return tool.Result{Evidence: tool.ExecutionEvidence{Changes: []tool.ChangeEvidence{tool.Written("name", data, uint32(info.Mode()))}}}, nil
}

// TestP43Settle requires confirmed process termination before releasing a modified file.
// TestP43Settle 在确认残余进程已停止前保持修改保护，并验证无关用户修改不丢失。
func TestP43Settle(t *testing.T) {
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newP43Manager(t, dl)
	s, err := m.Create(t.Context(), session.CreateOptions{ModelID: "test:m1"})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dest := filepath.Join(root, "name")
	if err = os.WriteFile(dest, []byte("target"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := library.Version(root, "name")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(dest, []byte("user target"), 0600); err != nil {
		t.Fatal(err)
	}
	a := core.AgentRef{SessionID: s.ID(), TurnID: "new", AgentID: "main", Epoch: 1}
	cfg := router.DispatchConfig{Root: root, Session: s, Check: func(context.Context, provider.ToolCall, []tool.Access) error { return nil }, Parse: func(provider.ToolCall) (tool.Invocation, error) { return controlledEdit{}, nil }}
	d, err := router.NewRouter(cfg, a, router.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []router.Signal{router.Begin, router.BudgetReady, router.Response} {
		if _, err = d.Apply(t.Context(), router.Event{Agent: a, Signal: k, Calls: []router.CallState{{Index: "T1.1", CallID: "edit-1", Tool: "edit"}}}); err != nil {
			t.Fatal(err)
		}
	}
	req := router.InvocationRequest{Turn: 1, Ordinal: 1, Call: provider.ToolCall{ID: "edit-1", Name: "edit"}, Expected: map[string]library.FileVersion{"name": old}}
	if _, err = d.Dispatch(t.Context(), req); !errors.Is(err, library.ErrRunning) {
		t.Fatal(err)
	}
	if _, err = d.Apply(t.Context(), router.Event{Agent: a, Signal: router.Advance}); !errors.Is(err, library.ErrRunning) {
		t.Fatal("advanced too early")
	}
	if err = d.Settle(t.Context(), "T1.1", tool.ExecutionEvidence{Complete: true, Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Dispatch(t.Context(), req); !errors.Is(err, router.ErrTransition) {
		t.Fatal("duplicate execution", err)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "user patched" {
		t.Fatal(string(data), err)
	}
	if _, err = d.Apply(t.Context(), router.Event{Agent: a, Signal: router.Stop}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Apply(t.Context(), router.Event{Agent: a, Signal: router.Drained}); err != nil {
		t.Fatal(err)
	}
	if e := m.Resources().EndTurn(t.Context(), a); e != nil {
		t.Fatal(e)
	}
	if state, _ := m.Resources().Snapshot(root, "name"); state.Writer != 0 || state.Owner.AgentID != "" || state.Review {
		t.Fatal(state)
	}
}
