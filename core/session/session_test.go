/*
    WITTYCODE APPLICATION

	Consolidated white-box and integration unit tests for Layer 2 package core/session

    File    : core/session/session_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:30
	Note	: Verifies Manager, Session Send -> DataWitty SSE, TokenLedger, lazy A->B switch, index.db rebuild, and SyncDriver hooks.
*/

package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"wittycode/core"
	"wittycode/core/provider"
)

// region Test Doubles ------------------------------------------------------

// fakeStreamBackend simulates a streaming provider backend while recording every incoming Request.
// fakeStreamBackend 模拟流式模型后端并记录所有收到的请求，便于断言切换与压缩行为。
type fakeStreamBackend struct {
	mu       sync.Mutex
	requests []provider.Request
	onStream func(ctx context.Context, req provider.Request, emit provider.EmitFunc) error
}

// Models returns a static model list satisfying provider.ModelSource.
// Models 返回静态测试模型列表以满足 provider.ModelSource 接口。
func (f *fakeStreamBackend) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "fake:model"}}, nil
}

// Stream records req and invokes onStream or emits a default text+usage stream.
// Stream 记录请求并执行自定义流或默认文本/用量流。
func (f *fakeStreamBackend) Stream(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	fn := f.onStream
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, req, emit)
	}
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	_ = emit(provider.ModelData{Kind: provider.DataReasonDelta, Text: "thinking step"})
	_ = emit(provider.ModelData{Kind: provider.DataReasonDone, Text: "thinking step", Reasoning: &provider.ReasoningOpaque{
		Origin:    "origin-a.example",
		Signature: "sig-from-a",
	}})
	_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "hello "})
	_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "world"})
	_ = emit(provider.ModelData{Kind: provider.DataTextDone, Text: "hello world"})
	_ = emit(provider.ModelData{Kind: provider.DataUsage, Usage: &provider.Usage{InputTokens: 120, OutputTokens: 30, CachedTokens: 20}})
	return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "stop"}})
}

// count returns the total number of Stream calls received.
// count 返回收到的 Stream 调用次数。
func (f *fakeStreamBackend) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// spySyncDriver records all SyncDriver hook notifications fired by Manager and Session.
// spySyncDriver 记录会话运行时触发的全部 SyncDriver 回调事件，验证 Phase 8 挂载点。
type spySyncDriver struct {
	mu             sync.Mutex
	opens          []core.SessionID
	commits        []core.SessionID
	catalogChanges []core.SessionID
}

// OnSessionOpen records opened session IDs.
// OnSessionOpen 记录打开的会话 ID。
func (s *spySyncDriver) OnSessionOpen(_ context.Context, sid core.SessionID) {
	s.mu.Lock()
	s.opens = append(s.opens, sid)
	s.mu.Unlock()
}

// OnTurnCommitted records committed session IDs.
// OnTurnCommitted 记录完成落盘的会话 ID。
func (s *spySyncDriver) OnTurnCommitted(_ context.Context, sid core.SessionID, _ uint32) {
	s.mu.Lock()
	s.commits = append(s.commits, sid)
	s.mu.Unlock()
}

// OnScrollMiss satisfies SyncDriver.
// OnScrollMiss 满足 SyncDriver 接口。
func (s *spySyncDriver) OnScrollMiss(context.Context, core.SessionID, uint32) error { return nil }

// OnHistoryMiss satisfies SyncDriver.
// OnHistoryMiss 满足 SyncDriver 接口。
func (s *spySyncDriver) OnHistoryMiss(context.Context, core.SessionID, uint32) error { return nil }

// OnCatalogChanged records catalog mutations.
// OnCatalogChanged 记录侧栏目录变更。
func (s *spySyncDriver) OnCatalogChanged(_ context.Context, sid core.SessionID) {
	s.mu.Lock()
	s.catalogChanges = append(s.catalogChanges, sid)
	s.mu.Unlock()
}

//endregion -----------------------------------------------------------------
// region End-to-End Send, SSE, Window, Reopen & TokenLedger Tests ----------

// TestSessionSendSSEPersistenceAndLedger verifies full streaming, SSE encoding, reopen hydration, and token accounting.
// TestSessionSendSSEPersistenceAndLedger 验证完整回合流式 DataWitty SSE、落盘重开 3 轮窗口与跨模型 Token 账本。
func TestSessionSendSSEPersistenceAndLedger(t *testing.T) {
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("a", &fakeStreamBackend{})
	spy := &spySyncDriver{}

	mgr, err := NewManager(ManagerConfig{Local: dl, Switcher: sw, Sync: spy})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	ctx := context.Background()
	sess, err := mgr.Create(ctx, CreateOptions{
		ModelID: "a:model-1",
		Origin:  "origin-a.example",
		Effort:  provider.EffortHigh,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := sess.ID()

	// Send 4 turns and capture single-stream DataWitty events + SSE wire output.
	var events []core.DataWitty
	var sseBuf bytes.Buffer
	emitter := core.DataEmitterFunc(func(_ context.Context, evt core.DataWitty) error {
		events = append(events, evt)
		return EncodeSSE(&sseBuf, evt)
	})
	for i := 1; i <= 4; i++ {
		if err := sess.Send(ctx, SendRequest{Text: fmt.Sprintf("Question number %d", i)}, emitter); err != nil {
			t.Fatalf("Send %d: %v", i, err)
		}
	}

	if len(events) == 0 || !strings.Contains(sseBuf.String(), "event: model.1002") || !strings.Contains(sseBuf.String(), "event: session.2005") {
		t.Fatalf("unexpected SSE output: %s", sseBuf.String())
	}
	// Verify strictly increasing sequence numbers on single stream.
	for i := 1; i < len(events); i++ {
		if events[i].Seq <= events[i-1].Seq {
			t.Fatalf("non-monotonic seq: %d <= %d", events[i].Seq, events[i-1].Seq)
		}
	}

	// Verify auto-title from turn 1 and cumulative TokenLedger across 4 turns.
	hdr, err := sess.Header()
	if err != nil || hdr.Title != "Question number 1" || hdr.TurnCount != 4 {
		t.Fatalf("header = (%+v, %v)", hdr, err)
	}
	usage := sess.Usage()
	if usage.TotalInput != 480 || usage.TotalOutput != 120 || usage.TotalCached != 80 {
		t.Fatalf("usage = %+v, want input=480 output=120 cached=80", usage)
	}

	// Verify TokenLedger.RecordCumulative deduplicates running totals and counts new series cleanly.
	var ledger TokenLedger
	ledger.RecordCumulative("series-1", provider.Usage{InputTokens: 100, OutputTokens: 20})
	ledger.RecordCumulative("series-1", provider.Usage{InputTokens: 150, OutputTokens: 35})
	ledger.RecordCumulative("series-2", provider.Usage{InputTokens: 40, OutputTokens: 10})
	if ledger.TotalInput != 190 || ledger.TotalOutput != 45 {
		t.Fatalf("RecordCumulative = %+v, want input=190 output=45", ledger)
	}

	// Close Manager, reopen from disk, verify 3-turn instant window + 1-turn backward page + ledger survived restart.
	if err := mgr.Close(); err != nil {
		t.Fatalf("mgr.Close: %v", err)
	}
	mgr2, err := NewManager(ManagerConfig{Local: dl, Switcher: sw, Sync: spy})
	if err != nil {
		t.Fatalf("reopen Manager: %v", err)
	}
	defer func() { _ = mgr2.Close() }()

	reopened, err := mgr2.Open(ctx, sid)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if reopened.Usage().TotalInput != 480 {
		t.Fatalf("reopened usage = %+v, want TotalInput=480", reopened.Usage())
	}
	win, err := reopened.LoadWindow()
	if err != nil || len(win.Turns) != 3 || !win.HasMore || win.OldestTurnSeq != 2 {
		t.Fatalf("reopened LoadWindow = (%+v, %v)", win, err)
	}
	older, err := reopened.LoadPageBefore(ctx, win.OldestTurnSeq, 3)
	if err != nil || len(older.Turns) != 1 || older.Turns[0].TurnSeq != 1 || older.HasMore {
		t.Fatalf("LoadPageBefore = (%+v, %v)", older, err)
	}
	if len(spy.opens) != 1 || len(spy.commits) != 4 {
		t.Fatalf("spy hooks opens=%d commits=%d, want 1 and 4", len(spy.opens), len(spy.commits))
	}
}

//endregion -----------------------------------------------------------------
// region Lazy A -> B Switching Tests ---------------------------------------

// TestLazyModelSwitchDirectAndCompacting verifies zero-cost selection, history sanitization, direct switch, and Model-B normal-quality compaction.
// TestLazyModelSwitchDirectAndCompacting 验证懒切换：选中零开销、异源签名清洗、装得下直发、超限时用目标模型 B 正常质量压缩且绝不调用旧模型 A。
func TestLazyModelSwitchDirectAndCompacting(t *testing.T) {
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}

	deadA := false
	backendA := &fakeStreamBackend{
		onStream: func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
			if deadA {
				return errors.New("model A must never be called after switching to B")
			}
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{Kind: provider.DataReasonDone, Text: "A thoughts", Reasoning: &provider.ReasoningOpaque{
				Origin:    "origin-a.example",
				Signature: "secret-sig-a",
			}})
			_ = emit(provider.ModelData{Kind: provider.DataTextDone, Text: strings.Repeat("detailed architectural answer from A ", 30)})
			return emit(provider.ModelData{Kind: provider.DataFinished})
		},
	}

	var bCompactEfforts []provider.Effort
	backendB := &fakeStreamBackend{
		onStream: func(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
			// Verify foreign signature from origin-a was stripped before hitting origin-b.
			for _, m := range req.Messages {
				for _, p := range m.Parts {
					if p.Kind == provider.PartReasoning && p.Reasoning != nil && p.Reasoning.Opaque != nil && p.Reasoning.Opaque.Signature == "secret-sig-a" {
						return errors.New("foreign signature from origin-a leaked to origin-b")
					}
				}
			}
			if strings.Contains(req.Instructions, "context compactor") {
				bCompactEfforts = append(bCompactEfforts, req.Effort)
				_ = emit(provider.ModelData{Kind: provider.DataStarted})
				_ = emit(provider.ModelData{Kind: provider.DataTextDone, Text: "Compacted summary generated by Model B."})
				return emit(provider.ModelData{Kind: provider.DataFinished})
			}
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{Kind: provider.DataTextDone, Text: "Reply from Model B"})
			return emit(provider.ModelData{Kind: provider.DataFinished})
		},
	}

	sw := provider.NewSwitcher()
	sw.RegisterStream("a", backendA)
	sw.RegisterStream("b", backendB)

	mgr, err := NewManager(ManagerConfig{Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	ctx := context.Background()
	sess, err := mgr.Create(ctx, CreateOptions{
		ModelID:       "a:big-model",
		Origin:        "origin-a.example",
		Effort:        provider.EffortHigh,
		ContextWindow: 200_000,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Build 3 turns on Model A.
	for i := 1; i <= 3; i++ {
		if err := sess.Send(ctx, SendRequest{Text: fmt.Sprintf("Turn %d on model A", i)}, nil); err != nil {
			t.Fatalf("Send A %d: %v", i, err)
		}
	}
	// Mark Model A as dead/quota-exhausted from this point on.
	deadA = true
	aCallsBefore := backendA.count()

	// 1. Select Model B with large window -> zero calls on SelectModel; on Send, fits B directly without compaction.
	sess.SelectModel(SwitchTarget{
		ModelID:       "b:large-model",
		Origin:        "origin-b.example",
		Effort:        provider.EffortHigh,
		ContextWindow: 128_000,
	})
	if backendB.count() != 0 {
		t.Fatalf("SelectModel must be lazy (0 calls), got %d", backendB.count())
	}
	if err := sess.Send(ctx, SendRequest{Text: "Continue on large B"}, nil); err != nil {
		t.Fatalf("Send direct B: %v", err)
	}
	if backendA.count() != aCallsBefore {
		t.Fatalf("dead Model A was called during A->B switch")
	}
	if len(bCompactEfforts) != 0 {
		t.Fatalf("expected 0 compactions when fitting large B, got %d", len(bCompactEfforts))
	}

	// 2. Switch to tiny Model B (ContextWindow=400 tokens) -> exceeds B, triggers compaction using B at normal quality EffortHigh (NEVER EffortOff)!
	sess.SelectModel(SwitchTarget{
		ModelID:       "b:tiny-model",
		Origin:        "origin-b.example",
		Effort:        provider.EffortHigh,
		ContextWindow: 400,
	})
	var switchEvts []core.WittyKind
	capture := core.DataEmitterFunc(func(_ context.Context, evt core.DataWitty) error {
		switchEvts = append(switchEvts, evt.Kind)
		return nil
	})
	if err := sess.Send(ctx, SendRequest{Text: "Continue on tiny B"}, capture); err != nil {
		t.Fatalf("Send compacting B: %v", err)
	}
	if len(bCompactEfforts) != 1 || bCompactEfforts[0] != provider.EffortHigh {
		t.Fatalf("Model B compaction efforts = %v, want [high] (never off)", bCompactEfforts)
	}
	if backendA.count() != aCallsBefore {
		t.Fatalf("dead Model A was called during overflow compaction")
	}

	var sawCompactDone, sawSwitched bool
	for _, k := range switchEvts {
		if k == core.KindCapsuleCompactDone {
			sawCompactDone = true
		}
		if k == core.KindSessionSwitched {
			sawSwitched = true
		}
	}
	if !sawCompactDone || !sawSwitched {
		t.Fatalf("missing expected events: compactDone=%t switched=%t", sawCompactDone, sawSwitched)
	}
}

//endregion -----------------------------------------------------------------
// region Global Sidebar Catalog (session/index.db) & Rebuild Tests ---------

// TestCatalogLifecycleAndRebuild verifies sidebar pinning/archiving/soft-delete and full rebuild from session_self.db.
// TestCatalogLifecycleAndRebuild 验证侧栏置顶、归档、软删除墓碑以及 session/index.db 丢失后从单会话库自动重建。
func TestCatalogLifecycleAndRebuild(t *testing.T) {
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	mgr, err := NewManager(ManagerConfig{Local: dl, Switcher: provider.NewSwitcher()})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	ctx := context.Background()
	pid, _ := core.NewProjectID()
	s1, err := mgr.Create(ctx, CreateOptions{Title: "First", ProjectID: pid, ModelID: "gpt-5.4"})
	if err != nil {
		t.Fatalf("Create s1: %v", err)
	}
	s2, err := mgr.Create(ctx, CreateOptions{Title: "Second", ProjectID: pid, ModelID: "gemini-4-neon"})
	if err != nil {
		t.Fatalf("Create s2: %v", err)
	}
	s3, err := mgr.Create(ctx, CreateOptions{Title: "Deleted", ModelID: "gpt-5.4"})
	if err != nil {
		t.Fatalf("Create s3: %v", err)
	}

	if err := mgr.SetPinned(ctx, s1.ID(), true); err != nil {
		t.Fatalf("SetPinned: %v", err)
	}
	if err := mgr.Rename(ctx, s2.ID(), "Second Renamed"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := mgr.Delete(ctx, s3.ID()); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	list, err := mgr.List(ctx, ListFilter{ProjectID: pid})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].SessionID != s1.ID() || !list[0].Pinned || list[1].Title != "Second Renamed" {
		t.Fatalf("unexpected catalog list: %+v", list)
	}
	if _, err := mgr.Open(ctx, s3.ID()); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("deleted session Open err = %v, want ErrSessionNotFound", err)
	}

	// Delete session/index.db completely and rebuild from session/*/session_self.db.
	if err := mgr.Close(); err != nil {
		t.Fatalf("mgr.Close: %v", err)
	}
	_ = os.Remove(dl.SessionIndexDB())
	_ = os.Remove(dl.SessionIndexDB() + "-wal")
	_ = os.Remove(dl.SessionIndexDB() + "-shm")

	mgr2, err := NewManager(ManagerConfig{Local: dl, Switcher: provider.NewSwitcher()})
	if err != nil {
		t.Fatalf("reopen mgr2: %v", err)
	}
	defer func() { _ = mgr2.Close() }()

	rebuilt, err := mgr2.RebuildCatalog(ctx)
	if err != nil || rebuilt != 3 {
		t.Fatalf("RebuildCatalog = (%d, %v), want (3, nil)", rebuilt, err)
	}
	listAfter, err := mgr2.List(ctx, ListFilter{})
	if err != nil || len(listAfter) != 2 || listAfter[0].SessionID != s1.ID() {
		t.Fatalf("list after rebuild = (%+v, %v), want 2 active with s1 pinned first", listAfter, err)
	}
}

// fakeAgentBackend simulates an ACP AgentBackend verifying RunAgent dispatch and OnInteract delegation.
// fakeAgentBackend 模拟外部 ACP 代理后端，验证 RunAgent 分发与 OnInteract 交互回调透传。
type fakeAgentBackend struct {
	mu       sync.Mutex
	decision provider.InteractionDecision
}

// Models satisfies provider.ModelSource.
// Models 返回静态 ACP 模型列表。
func (f *fakeAgentBackend) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "acp:agy"}}, nil
}

// RunAgent invokes onInteract and streams one assistant answer.
// RunAgent 触发一次交互审批回调并流式返回助手结果。
func (f *fakeAgentBackend) RunAgent(ctx context.Context, _ provider.Request, emit provider.EmitFunc, onInteract provider.InteractFunc) error {
	if onInteract != nil {
		dec, err := onInteract(ctx, provider.InteractionRequest{
			CallID: "perm-1",
			Kind:   provider.InteractionPermission,
			Title:  "Allow read",
		})
		if err != nil {
			return err
		}
		f.mu.Lock()
		f.decision = dec
		f.mu.Unlock()
	}
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	_ = emit(provider.ModelData{Kind: provider.DataTextDone, Text: "ACP agent completed"})
	return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "stop"}})
}

// TestSingleSlotConcurrencyCancelAndACP verifies ErrSessionBusy, live Cancel(), and AgentBackend routing.
// TestSingleSlotConcurrencyCancelAndACP 验证单会话单活槽位冲突拦截、运行中取消以及 ACP 代理后端路由与交互回调。
func TestSingleSlotConcurrencyCancelAndACP(t *testing.T) {
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}

	started := make(chan struct{})
	blocking := &fakeStreamBackend{
		onStream: func(ctx context.Context, _ provider.Request, _ provider.EmitFunc) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	acpAgent := &fakeAgentBackend{}
	sw := provider.NewSwitcher()
	sw.RegisterStream("slow", blocking)
	sw.RegisterAgent("acp", acpAgent)

	mgr, err := NewManager(ManagerConfig{Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	ctx := context.Background()
	sess, err := mgr.Create(ctx, CreateOptions{ModelID: "slow:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- sess.Send(ctx, SendRequest{Text: "long turn"}, nil)
	}()
	<-started

	// Concurrent Send on the same session must fail cleanly with ErrSessionBusy.
	if err := sess.Send(ctx, SendRequest{Text: "concurrent turn"}, nil); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("concurrent Send err = %v, want ErrSessionBusy", err)
	}

	// Cancel aborts the in-flight turn and returns Session to StateIdle.
	sess.Cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Send err = %v, want context.Canceled", err)
	}
	if sess.State() != StateIdle {
		t.Fatalf("state after cancel = %q, want idle", sess.State())
	}

	// Switch to ACP AgentBackend and verify OnInteract delegation works end-to-end.
	sess.SelectModel(SwitchTarget{ModelID: "acp:agy"})
	if err := sess.Send(ctx, SendRequest{
		Text: "run acp task",
		OnInteract: func(_ context.Context, req provider.InteractionRequest) (provider.InteractionDecision, error) {
			return provider.InteractionDecision{Action: provider.ActionApprove, OptionID: req.CallID}, nil
		},
	}, nil); err != nil {
		t.Fatalf("Send ACP: %v", err)
	}
	acpAgent.mu.Lock()
	dec := acpAgent.decision
	acpAgent.mu.Unlock()
	if dec.Action != provider.ActionApprove || dec.OptionID != "perm-1" {
		t.Fatalf("ACP interact decision = %+v, want approve/perm-1", dec)
	}
}

func TestAutoTitlePlaceholderStrippingAndEvent(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{})

	mgr, err := NewManager(ManagerConfig{Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	// Creating with placeholder "New Session" must still auto-title on first Send and emit KindSessionTitled.
	sess, err := mgr.Create(ctx, CreateOptions{Title: "New Session", ModelID: "gpt:gpt-6.3-astra"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var titled string
	emitter := core.DataEmitterFunc(func(_ context.Context, env core.DataWitty) error {
		if env.Kind == core.KindSessionTitled {
			if tp, ok := env.Payload.(TitlePayload); ok {
				titled = tp.Title
			}
		}
		return nil
	})
	if err := sess.Send(ctx, SendRequest{Text: "[Ref core/session/session.go:L10-20]\n\n/goal 修复侧栏会话自动标题"}, emitter); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if titled != "修复侧栏会话自动标题" {
		t.Fatalf("KindSessionTitled = %q, want %q", titled, "修复侧栏会话自动标题")
	}
	hdr, err := sess.Header()
	if err != nil || hdr.Title != "修复侧栏会话自动标题" {
		t.Fatalf("header = (%+v, %v), want stripped auto-title", hdr, err)
	}
}

func TestSessionSetProjectAndForkBranch(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{})

	mgr, err := NewManager(ManagerConfig{Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	sess, err := mgr.Create(ctx, CreateOptions{Title: "Original", ModelID: "gpt:gpt-6.3-astra"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for i := 1; i <= 3; i++ {
		if err := sess.Send(ctx, SendRequest{Text: fmt.Sprintf("Turn %d prompt", i)}, nil); err != nil {
			t.Fatalf("Send %d: %v", i, err)
		}
	}

	// Reassign project binding and verify both session header and catalog reflect it.
	wid, _ := core.NewWorkspaceID()
	pid, _ := core.NewProjectID()
	if err := mgr.SetProject(ctx, sess.ID(), wid, pid); err != nil {
		t.Fatalf("SetProject: %v", err)
	}
	hdr, err := sess.Header()
	if err != nil || hdr.WorkspaceID != wid || hdr.ProjectID != pid {
		t.Fatalf("header after SetProject = (%+v, %v)", hdr, err)
	}

	// Full Fork copies all 3 turns into a brand-new independent session.
	forked, err := mgr.Fork(ctx, sess.ID(), 0, "")
	if err != nil {
		t.Fatalf("Fork full: %v", err)
	}
	fHdr, _ := forked.Header()
	if forked.ID() == sess.ID() || fHdr.TurnCount != 3 || fHdr.ProjectID != pid || fHdr.Title != "Original (Fork)" {
		t.Fatalf("full fork header = %+v", fHdr)
	}

	// Turn-anchored Branch copies strictly turns 1..2.
	branched, err := mgr.Fork(ctx, sess.ID(), 2, "")
	if err != nil {
		t.Fatalf("Fork branch: %v", err)
	}
	bHdr, _ := branched.Header()
	if bHdr.TurnCount != 2 || bHdr.Title != "Original (Branch #2)" {
		t.Fatalf("branch header = %+v", bHdr)
	}
}

//endregion -----------------------------------------------------------------
