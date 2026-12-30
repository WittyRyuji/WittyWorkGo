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
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
	"wittycode/core/router"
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

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw, Sync: spy})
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
	mgr2, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw, Sync: spy})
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
	var coveredA strings.Builder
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
				if req.Effort != provider.EffortHigh || capsule.EstimateMessagesTokens(req.Messages)+capsule.EstimateTokens(req.Instructions)+25 > 400 {
					return fmt.Errorf("unsafe segment budget or effort")
				}
				for _, m := range req.Messages {
					if m.Role == provider.RoleAssistant {
						for _, part := range m.Parts {
							if part.Kind == provider.PartText {
								coveredA.WriteString(part.Text)
							}
						}
					}
				}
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

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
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
	if len(bCompactEfforts) < 3 || !strings.HasPrefix(coveredA.String(), strings.Repeat("detailed architectural answer from A ", 90)) {
		t.Fatalf("400 token segments did not cover model A history: %d bytes, %v", coveredA.Len(), bCompactEfforts)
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
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: provider.NewSwitcher()})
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

	mgr2, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: provider.NewSwitcher()})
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

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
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

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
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

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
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

// TestPerModelTokenLedgerPersistenceAndLegacyBackfill verifies per-model token totals persist across restarts
// and automatically reconstruct from persisted TurnRecords when opening legacy sessions without ByModel.
// TestPerModelTokenLedgerPersistenceAndLegacyBackfill 验证分模型 Token 账本可跨重启持久化，且打开旧版会话时能从历史分片自动重建分模型明细。
func TestPerModelTokenLedgerPersistenceAndLegacyBackfill(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{})

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sess, err := mgr.Create(ctx, CreateOptions{Title: "Ledger Test", ModelID: "gpt:gpt-a"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := sess.ID()
	if err := sess.Send(ctx, SendRequest{Text: "turn 1 on A"}, nil); err != nil {
		t.Fatalf("Send turn 1: %v", err)
	}
	sess.SelectModel(SwitchTarget{ModelID: "gpt:gpt-b"})
	if err := sess.Send(ctx, SendRequest{Text: "turn 2 on B"}, nil); err != nil {
		t.Fatalf("Send turn 2: %v", err)
	}
	if err := mgr.Close(); err != nil {
		t.Fatalf("Close mgr1: %v", err)
	}

	// 1. Reopen on a fresh Manager and verify both models' usage survived restart intact.
	mgr2, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager 2: %v", err)
	}
	reopened, err := mgr2.Open(ctx, sid)
	if err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	u := reopened.Usage()
	if len(u.ByModel) != 2 || u.ByModel["gpt:gpt-a"].Input <= 0 || u.ByModel["gpt:gpt-b"].Input <= 0 {
		t.Fatalf("expected both gpt:gpt-a and gpt:gpt-b in persisted ByModel, got %+v", u)
	}

	// 2. Simulate legacy UsageLedgerJSON without ByModel and verify Open automatically backfills from shards.
	if err := reopened.cap.UpdateHeader(func(h *capsule.SessionHeader) {
		h.UsageLedgerJSON = `{"totalInput":200,"totalOutput":40,"totalCached":0,"totalCacheWrite":0}`
	}); err != nil {
		t.Fatalf("UpdateHeader legacy: %v", err)
	}
	_ = mgr2.Close()

	mgr3, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager 3: %v", err)
	}
	defer func() { _ = mgr3.Close() }()
	backfilled, err := mgr3.Open(ctx, sid)
	if err != nil {
		t.Fatalf("Open 3: %v", err)
	}
	u3 := backfilled.Usage()
	if len(u3.ByModel) != 2 || u3.ByModel["gpt:gpt-a"].Output <= 0 || u3.ByModel["gpt:gpt-b"].Output <= 0 {
		t.Fatalf("expected legacy backfill to restore both models, got %+v", u3)
	}
}

// blockingCancelBackend emits a partial delta then blocks until ctx cancels so A6/H1 durability is deterministically verified.
// blockingCancelBackend 输出部分流式片段后阻塞等待上下文取消，用于确定性验证中断落盘与关闭同步。
type blockingCancelBackend struct {
	started chan struct{}
}

// Models returns the synthetic gpt-5 model for blockingCancelBackend.
// Models 返回用于取消回归单测的模拟模型信息。
func (b *blockingCancelBackend) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "gpt:gpt-5", Caps: provider.Capabilities{ContextWindow: 128000}}}, nil
}

// Stream emits one partial text delta and waits for ctx cancellation.
// Stream 推送一段增量正文后等待取消并返回 ctx.Err()。
func (b *blockingCancelBackend) Stream(ctx context.Context, _ provider.Request, emit provider.EmitFunc) error {
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "partial-answer-before-stop"})
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

// TestHotCacheRecoveryDualRetryCloseSyncAndCap verifies P1-1 & P3-6 end-to-end:
// cancelled/failed turns persist solely to local hot_cache.json without polluting Capsule or current_context.jsonl,
// concurrent Session.Close waits outside s.mu with single-writer ownership, reopen restores PendingTurn,
// UnloadInactiveHotCacheAttachments reloads on demand, in-place Retry (with/without attachments) avoids duplicate turns,
// new Send sinks prior failed turn first, and runaway output hits MaxHotCacheBytes safely without OOM.
// TestHotCacheRecoveryDualRetryCloseSyncAndCap 完整验证 P1-1/P3-6：中断/失败热回合原子落盘、并发 Close 零竞态、重启恢复、大附件卸载回读、原地双模式重试、新消息先下沉与内存硬顶截断。
func TestHotCacheRecoveryDualRetryCloseSyncAndCap(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}

	// 1. Cancelled turn + concurrent Session.Close persists ONLY to hot_cache.json (never Capsule).
	cancelBe := &blockingCancelBackend{started: make(chan struct{}, 1)}
	okBe := &fakeStreamBackend{}
	sw := provider.NewSwitcher()
	sw.RegisterStream("cancel", cancelBe)
	sw.RegisterStream("gpt", okBe)

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sess, err := mgr.Create(ctx, CreateOptions{Title: "HotCacheTest", ModelID: "cancel:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := sess.ID()

	imgBytes := bytes.Repeat([]byte{0x89, 0x50, 0x4E, 0x47}, 128)
	errCh := make(chan error, 1)
	go func() {
		errCh <- sess.Send(ctx, SendRequest{
			Text:           "analyze this screenshot",
			HasAttachments: true,
			Parts: []provider.Part{
				{Kind: provider.PartText, Text: "analyze this screenshot"},
				{Kind: provider.PartImage, Image: &provider.ImagePart{
					MimeType: "image/png",
					Data:     imgBytes,
					DataURL:  "data:image/png;base64,iVBORw0KGgo=",
				}},
			},
		}, nil)
	}()
	<-cancelBe.started
	if err := sess.Close(); err != nil {
		t.Fatalf("Close during active turn: %v", err)
	}
	if sendErr := <-errCh; !errors.Is(sendErr, context.Canceled) {
		t.Fatalf("Send err = %v, want context.Canceled", sendErr)
	}

	// Verify hot_cache.json exists and Capsule / current_context.jsonl remain completely clean.
	hotPath, err := dl.SessionHotCache(sid)
	if err != nil {
		t.Fatalf("SessionHotCache: %v", err)
	}
	if _, err := os.Stat(hotPath); err != nil {
		t.Fatalf("expected hot_cache.json on cancel, stat err: %v", err)
	}

	reopened, err := mgr.Open(ctx, sid)
	if err != nil {
		t.Fatalf("Reopen after cancel: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	win, err := reopened.Capsule().LoadWindow()
	if err != nil || len(win.Turns) != 0 {
		t.Fatalf("Capsule window must stay clean after cancelled turn, got (%d turns, %v)", len(win.Turns), err)
	}
	ctxMsgs, err := reopened.Capsule().Messages()
	if err != nil || len(ctxMsgs) != 0 {
		t.Fatalf("current_context.jsonl must stay clean after cancelled turn, got (%d msgs, %v)", len(ctxMsgs), err)
	}

	// Reopen must recover PendingTurn with user text, partial assistant output, and attachment flags.
	pv := reopened.PendingTurn()
	if pv == nil || pv.Turn.Status != TurnStatusCancelled || !pv.HasAttachments || !pv.CanRetryText {
		t.Fatalf("PendingTurn after reopen = %+v, want cancelled + hasAttachments + canRetryText", pv)
	}
	if len(pv.Turn.UserBlocks) == 0 || pv.Turn.UserBlocks[0].Text != "analyze this screenshot" {
		t.Fatalf("PendingTurn user prompt lost: %+v", pv.Turn.UserBlocks)
	}
	if len(pv.Turn.AssistantBlocks) == 0 || pv.Turn.AssistantBlocks[0].Text != "partial-answer-before-stop" {
		t.Fatalf("PendingTurn partial assistant output lost: %+v", pv.Turn.AssistantBlocks)
	}

	// Unload heavy attachments from RAM for inactive sessions, then verify transparent reload on demand.
	otherSess, err := mgr.Create(ctx, CreateOptions{Title: "Other", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create other session: %v", err)
	}
	mgr.UnloadInactiveHotCacheAttachments(otherSess.ID())
	reopened.mu.Lock()
	unloadedFlag := reopened.hotCacheUnloaded
	reopened.mu.Unlock()
	if !unloadedFlag {
		t.Fatalf("expected UnloadInactiveHotCacheAttachments to mark inactive session unloaded")
	}
	if pvReloaded := reopened.PendingTurn(); pvReloaded == nil || !pvReloaded.HasAttachments {
		t.Fatalf("PendingTurn reload after unload = %+v", pvReloaded)
	}

	// 2. In-place Retry (StripAttachments=true) sends ONLY plain text, succeeds, deletes hot_cache.json, and commits 1 turn.
	if err := reopened.Retry(ctx, RetryOptions{PendingTurnID: reopened.PendingTurn().PendingTurnID,
		StripAttachments: true,
		ModelID:          "gpt:gpt-5",
	}, nil); err != nil {
		t.Fatalf("Retry(StripAttachments=true): %v", err)
	}
	if _, err := os.Stat(hotPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected hot_cache.json removed after successful retry, got err=%v", err)
	}
	if reopened.PendingTurn() != nil {
		t.Fatalf("expected PendingTurn nil after successful retry")
	}
	if okBe.count() != 1 {
		t.Fatalf("expected 1 backend call on retry, got %d", okBe.count())
	}
	lastReq := okBe.requests[len(okBe.requests)-1]
	lastUserMsg := lastReq.Messages[len(lastReq.Messages)-1]
	for _, p := range lastUserMsg.Parts {
		if p.Kind == provider.PartImage {
			t.Fatalf("Retry(StripAttachments=true) must NOT send image attachments")
		}
	}
	win1, err := reopened.Capsule().LoadWindow()
	if err != nil || len(win1.Turns) != 1 {
		t.Fatalf("expected exactly 1 committed turn after in-place retry, got (%d, %v)", len(win1.Turns), err)
	}

	// 3. Upstream error -> Retry(StripAttachments=false) keeps attachments and avoids duplicate turns.
	failOnce := true
	flakyBe := &fakeStreamBackend{
		onStream: func(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
			if failOnce {
				failOnce = false
				_ = emit(provider.ModelData{Kind: provider.DataStarted})
				return errors.New("upstream 413 payload too large")
			}
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "retry-with-att-ok"})
			_ = emit(provider.ModelData{Kind: provider.DataTextDone, Text: "retry-with-att-ok"})
			return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "stop"}})
		},
	}
	sw.RegisterStream("flaky", flakyBe)
	reopened.SelectModel(SwitchTarget{ModelID: "flaky:m1"})

	sendErr := reopened.Send(ctx, SendRequest{
		Text:           "check this diagram",
		HasAttachments: true,
		Parts: []provider.Part{
			{Kind: provider.PartText, Text: "check this diagram"},
			{Kind: provider.PartImage, Image: &provider.ImagePart{
				MimeType: "image/png",
				Data:     []byte{0x89, 0x50, 0x4E, 0x47},
				DataURL:  "data:image/png;base64,iVBORw==",
			}},
		},
	}, nil)
	if sendErr == nil || !strings.Contains(sendErr.Error(), "413") {
		t.Fatalf("expected 413 error, got %v", sendErr)
	}
	if pvErr := reopened.PendingTurn(); pvErr == nil || pvErr.Turn.Status != TurnStatusError || !pvErr.HasAttachments {
		t.Fatalf("expected error PendingTurn with attachments, got %+v", pvErr)
	}
	if err := reopened.Retry(ctx, RetryOptions{PendingTurnID: reopened.PendingTurn().PendingTurnID, StripAttachments: false}, nil); err != nil {
		t.Fatalf("Retry(StripAttachments=false): %v", err)
	}
	retryReq := flakyBe.requests[len(flakyBe.requests)-1]
	foundImg := false
	for _, p := range retryReq.Messages[len(retryReq.Messages)-1].Parts {
		if p.Kind == provider.PartImage {
			foundImg = true
		}
	}
	if !foundImg {
		t.Fatalf("Retry(StripAttachments=false) must retain original image attachment")
	}
	win2, err := reopened.Capsule().LoadWindow()
	if err != nil || len(win2.Turns) != 2 {
		t.Fatalf("expected 2 total turns after retry-with-attachments, got (%d, %v)", len(win2.Turns), err)
	}

	// 4. Skipping Retry and sending a brand-new message sinks prior failed HotCache into Capsule first.
	alwaysFail := &fakeStreamBackend{
		onStream: func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			return errors.New("temporary outage")
		},
	}
	sw.RegisterStream("fail", alwaysFail)
	reopened.SelectModel(SwitchTarget{ModelID: "fail:m1"})
	if err := reopened.Send(ctx, SendRequest{Text: "failed turn before new msg"}, nil); err == nil {
		t.Fatalf("expected error from alwaysFail backend")
	}
	reopened.SelectModel(SwitchTarget{ModelID: "gpt:gpt-5"})
	if err := reopened.Send(ctx, SendRequest{Text: "fresh follow-up turn"}, nil); err != nil {
		t.Fatalf("new Send after failed HotCache: %v", err)
	}
	win4, err := reopened.Capsule().LoadWindow()
	if err != nil || len(win4.Turns) < 2 {
		t.Fatalf("expected failed turn sunk + new turn committed, got (%d, %v)", len(win4.Turns), err)
	}
	hdrAfter, err := reopened.Header()
	if err != nil || hdrAfter.TurnCount != 4 {
		t.Fatalf("TurnCount = %d (err=%v), want 4 (2 previous + 1 sunk failed + 1 fresh)", hdrAfter.TurnCount, err)
	}

	// 5. Runaway streaming output exceeding MaxHotCacheBytes is capped and terminated cleanly without OOM.
	runawayBe := &fakeStreamBackend{
		onStream: func(sCtx context.Context, _ provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			chunk := strings.Repeat("X", 512*1024)
			for i := 0; i < 40; i++ {
				if err := sCtx.Err(); err != nil {
					return err
				}
				if err := emit(provider.ModelData{Kind: provider.DataTextDelta, Text: chunk}); err != nil {
					return err
				}
			}
			return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "stop"}})
		},
	}
	sw.RegisterStream("runaway", runawayBe)
	capSess, err := mgr.Create(ctx, CreateOptions{Title: "CapTest", ModelID: "runaway:m1"})
	if err != nil {
		t.Fatalf("Create capSess: %v", err)
	}
	capErr := capSess.Send(ctx, SendRequest{Text: "trigger runaway output"}, nil)
	if capErr == nil || !strings.Contains(capErr.Error(), "memory cap") {
		t.Fatalf("expected memory cap error, got %v", capErr)
	}
	capSess.mu.Lock()
	wasTruncated := capSess.hotCache != nil && capSess.hotCache.Truncated
	capSess.mu.Unlock()
	if !wasTruncated {
		t.Fatalf("expected hotCache.Truncated=true when output exceeded MaxHotCacheBytes")
	}
}

// TestEnrichSwitchTargetPreservesACPImages verifies ACP models default to multimodal image support unless explicitly marked non-vision.
// TestEnrichSwitchTargetPreservesACPImages 验证动态发现的 ACP 模型默认保留图片能力（不再误删历史图片），同时严格尊重显式非视觉标记。
func TestEnrichSwitchTargetPreservesACPImages(t *testing.T) {
	acpTarget := enrichSwitchTarget(SwitchTarget{ModelID: "acp:antigravity:gemini-4-carbon"})
	if !acpTarget.Caps.Images {
		t.Fatalf("expected dynamically discovered ACP model to default Caps.Images=true, got %+v", acpTarget.Caps)
	}
	nonVisionACP := enrichSwitchTarget(SwitchTarget{
		ModelID:      "acp:devin:mock-text-only",
		Caps:         provider.Capabilities{Images: false},
		CapsResolved: true,
	})
	if nonVisionACP.Caps.Images {
		t.Fatalf("expected explicit CapsResolved=true Images=false to be preserved, got %+v", nonVisionACP.Caps)
	}
}

// TestOpenDiscardsStaleCommittedHotCache verifies Manager.Open removes leftover hot_cache.json whose TurnSeq is already committed in Capsule.
// TestOpenDiscardsStaleCommittedHotCache 验证重启打开会话时若残留 hot_cache.json 的 TurnSeq 已在 Capsule 中提交，则自动丢弃并清理以杜绝重复落盘。
func TestOpenDiscardsStaleCommittedHotCache(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{})

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sess, err := mgr.Create(ctx, CreateOptions{Title: "DedupTest", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := sess.ID()
	if err := sess.Send(ctx, SendRequest{Text: "first committed turn"}, nil); err != nil {
		t.Fatalf("Send 1: %v", err)
	}
	if err := mgr.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}

	// Simulate crash right after AppendTurn committed TurnSeq=1 before os.Remove(hot_cache.json) completed.
	if err := writeHotCacheAtomic(dl, sid, &HotCache{
		TurnSeq:   1,
		Status:    TurnStatusError,
		ModelID:   "gpt:gpt-5",
		Text:      "first committed turn",
		ErrorText: "stale crash leftover",
	}); err != nil {
		t.Fatalf("seed stale hot_cache.json: %v", err)
	}

	mgr2, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager 2: %v", err)
	}
	defer func() { _ = mgr2.Close() }()
	reopened, err := mgr2.Open(ctx, sid)
	if err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	if pt := reopened.PendingTurn(); pt != nil {
		t.Fatalf("expected stale committed hot_cache.json to be discarded on Open, got %+v", pt)
	}
	if err := reopened.Send(ctx, SendRequest{Text: "second turn"}, nil); err != nil {
		t.Fatalf("Send 2: %v", err)
	}
	hdr, err := reopened.Header()
	if err != nil || hdr.TurnCount != 2 {
		t.Fatalf("expected exactly 2 committed turns (no duplicate), got hdr=%+v err=%v", hdr, err)
	}
}

// TestActiveTurnReturnsRunningHotCache verifies ActiveTurn exposes the live running user message mid-turn and clears to nil once committed.
// TestActiveTurnReturnsRunningHotCache 验证流式执行期间 ActiveTurn 返回正在进行中的用户输入快照，提交落盘后归零为 nil。
func TestActiveTurnReturnsRunningHotCache(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	startedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{
		onStream: func(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
			close(startedCh)
			<-releaseCh
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "done"})
			_ = emit(provider.ModelData{Kind: provider.DataFinished})
			return nil
		},
	})
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()
	sess, err := mgr.Create(ctx, CreateOptions{Title: "ActiveTurnTest", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- sess.Send(ctx, SendRequest{Text: "mid-turn user prompt"}, nil)
	}()
	<-startedCh
	active := sess.ActiveTurn()
	if active == nil || len(active.UserBlocks) == 0 || active.UserBlocks[0].Text != "mid-turn user prompt" {
		close(releaseCh)
		t.Fatalf("expected ActiveTurn with user prompt mid-turn, got %+v", active)
	}
	close(releaseCh)
	if err := <-sendDone; err != nil {
		t.Fatalf("Send: %v", err)
	}
	if after := sess.ActiveTurn(); after != nil {
		t.Fatalf("expected ActiveTurn nil after commit, got %+v", after)
	}
}

// TestSteerSubStepSafePointNoErrorCard verifies Steer waits for an in-flight tool call to complete,
// cancels politely with IsGracefulSteerCanceled=true, commits Turn 1 without emitting KindSystemError,
// and exposes the queued follow-up turn via TakePendingSteer.
// TestSteerSubStepSafePointNoErrorCard 验证 Steer 等待在途工具收口后以优雅标记取消旧回合、正常提交历史且绝不发射 KindSystemError 红牌。
func TestSteerSubStepSafePointNoErrorCard(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	toolRunningCh := make(chan struct{})
	finishToolCh := make(chan struct{})
	var sawGracefulCancel bool
	var mu sync.Mutex
	var sawSystemError bool

	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{
		onStream: func(sCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			if strings.Contains(req.Messages[len(req.Messages)-1].Parts[0].Text, "turn-1") {
				_ = emit(provider.ModelData{
					Kind:     provider.DataToolCallBegun,
					ToolCall: &provider.ToolCall{ID: "tc-1", Name: "read_file"},
				})
				close(toolRunningCh)
				<-finishToolCh
				// While tool was running, steer MUST NOT have canceled sCtx yet.
				if sCtx.Err() != nil {
					t.Errorf("steer canceled turn prematurely before in-flight tool completed")
				}
				_ = emit(provider.ModelData{
					Kind:     provider.DataToolCallDone,
					ToolCall: &provider.ToolCall{ID: "tc-1", Name: "read_file", Arguments: `{"path":"a.go"}`},
				})
				<-sCtx.Done()
				sawGracefulCancel = provider.IsGracefulSteerCanceled(sCtx)
				return sCtx.Err()
			}
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "steered-reply"})
			_ = emit(provider.ModelData{Kind: provider.DataFinished})
			return nil
		},
	})
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()
	sess, err := mgr.Create(ctx, CreateOptions{Title: "SteerTest", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	emitter := core.DataEmitterFunc(func(_ context.Context, env core.DataWitty) error {
		mu.Lock()
		if env.Kind == core.KindSystemError {
			sawSystemError = true
		}
		mu.Unlock()
		return nil
	})
	turn1Done := make(chan error, 1)
	go func() {
		turn1Done <- sess.Send(ctx, SendRequest{Text: "turn-1", ClientMessageID: "u-1"}, emitter)
	}()
	<-toolRunningCh

	queued, err := sess.Steer(SendRequest{Text: "turn-2-steer", ClientMessageID: "u-2"}, nil)
	if err != nil || !queued {
		t.Fatalf("Steer = (%v, %v), want (true, nil)", queued, err)
	}
	close(finishToolCh)
	if err := <-turn1Done; err != nil {
		t.Fatalf("turn 1 graceful steer returned error: %v", err)
	}
	if !sawGracefulCancel {
		t.Fatalf("expected provider.IsGracefulSteerCanceled(ctx) == true on safe-point steer")
	}
	if sawSystemError {
		t.Fatalf("graceful steer must NEVER emit KindSystemError")
	}
	if pt := sess.PendingTurn(); pt != nil {
		t.Fatalf("graceful steer must commit Turn 1 cleanly without leaving failed PendingTurn, got %+v", pt)
	}
	nextReq, _, ok := sess.TakePendingSteer()
	if !ok || nextReq.Text != "turn-2-steer" || nextReq.ClientMessageID != "u-2" {
		t.Fatalf("TakePendingSteer = (%+v, %v), want turn-2-steer / u-2", nextReq, ok)
	}
	if err := sess.Send(ctx, nextReq, emitter); err != nil {
		t.Fatalf("turn 2 Send: %v", err)
	}
	hdr, err := sess.Header()
	if err != nil || hdr.TurnCount != 2 {
		t.Fatalf("expected 2 committed turns after steer handoff, got hdr=%+v err=%v", hdr, err)
	}
}

// TestSteerPersistsACPToolProgressSnapshot verifies that steering during a pure-tool ACP turn
// synthesizes PartToolCall + PartToolResult into Capsule (canonical +2 messages) so session reopen preserves steps.
// TestSteerPersistsACPToolProgressSnapshot 验证纯工具 ACP 阶段被 Steer 引导后仍将工具步骤快照落盘进 Capsule（保持标准 +2 消息数），重启/重开不丢步骤胶囊。
func TestSteerPersistsACPToolProgressSnapshot(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	toolStartedCh := make(chan struct{})
	finishToolCh := make(chan struct{})

	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{
		onStream: func(sCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{
				Kind: provider.DataToolProgress,
				ToolProgress: &provider.ToolProgress{
					CallID: "acp-call-1",
					Name:   "read_file",
					Title:  "Read tokens.css",
					Status: "in_progress",
					Input:  []byte(`{"path":"tokens.css"}`),
				},
			})
			close(toolStartedCh)
			<-finishToolCh
			_ = emit(provider.ModelData{
				Kind: provider.DataToolProgress,
				ToolProgress: &provider.ToolProgress{
					CallID: "acp-call-1",
					Name:   "read_file",
					Title:  "Read tokens.css",
					Status: "completed",
					Output: "ok-read-tokens",
				},
			})
			<-sCtx.Done()
			return sCtx.Err()
		},
	})
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()
	sess, err := mgr.Create(ctx, CreateOptions{Title: "ACPSteerPersist", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	turn1Done := make(chan error, 1)
	go func() {
		turn1Done <- sess.Send(ctx, SendRequest{Text: "inspect tokens.css", ClientMessageID: "u-acp-1"}, nil)
	}()
	<-toolStartedCh
	queued, err := sess.Steer(SendRequest{Text: "steer-next", ClientMessageID: "u-acp-2"}, nil)
	if err != nil || !queued {
		t.Fatalf("Steer = (%v, %v), want (true, nil)", queued, err)
	}
	close(finishToolCh)
	if err := <-turn1Done; err != nil {
		t.Fatalf("turn 1 graceful steer returned error: %v", err)
	}

	msgs, err := sess.cap.Messages()
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected canonical 2 messages (user + assistant) for steered pure-tool ACP turn, got %d", len(msgs))
	}
	if len(msgs[1].Parts) == 0 || msgs[1].Parts[0].Kind != provider.PartText || !strings.Contains(msgs[1].Parts[0].Text, "Read tokens.css") {
		t.Fatalf("expected folded compact tool manifest in current_context.jsonl, got parts=%+v", msgs[1].Parts)
	}
	// Verify verbatim synthesized PartToolCall and PartToolResult are preserved in the cold shard (and UI window).
	turns, err := sess.cap.ExportTurnsUpTo(0)
	if err != nil || len(turns) != 1 || len(turns[0].Messages) != 2 {
		t.Fatalf("ExportTurnsUpTo = (len=%d, err=%v)", len(turns), err)
	}
	var sawCall, sawResult bool
	for _, p := range turns[0].Messages[1].Parts {
		if p.Kind == provider.PartToolCall && p.ToolCall != nil && p.ToolCall.ID == "acp-call-1" && p.ToolCall.Name == "read_file" {
			sawCall = true
		}
		if p.Kind == provider.PartToolResult && p.ToolResult != nil && p.ToolResult.CallID == "acp-call-1" && p.ToolResult.Output == "ok-read-tokens" {
			sawResult = true
		}
	}
	if !sawCall || !sawResult {
		t.Fatalf("expected synthesized PartToolCall and PartToolResult in cold shard turn, got parts=%+v", turns[0].Messages[1].Parts)
	}
}

// TestACPTimelinePreservesToolBeforeTextAndPairsUnfinishedSteer verifies:
// 1. LoadWindow() preserves strict chronological order [tool_call, tool_result, text] (never flips text above tool steps).
// 2. Arguments are always valid JSON objects and names satisfy ^[A-Za-z0-9_-]{1,64}$.
// 3. Unfinished in-progress ACP tools interrupted by Steer still get a paired PartToolResult (zero orphan tool calls).
// TestACPTimelinePreservesToolBeforeTextAndPairsUnfinishedSteer 验证 ACP 回合按真实时间序落盘 [tool_call, tool_result, text]、参数恒为合法 JSON 且未完成工具在 Steer 超时中断后仍有配对结果。
func TestACPTimelinePreservesToolBeforeTextAndPairsUnfinishedSteer(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{
		onStream: func(sCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{
				Kind: provider.DataToolProgress,
				ToolProgress: &provider.ToolProgress{
					CallID: "acp-step-1",
					Name:   "read_file",
					Title:  `File D:\WittyWorkGoTestProject\test.py`,
					Status: "completed",
					Output: "print('ok')",
				},
			})
			_ = emit(provider.ModelData{
				Kind: provider.DataToolProgress,
				ToolProgress: &provider.ToolProgress{
					CallID: "acp-step-2",
					Name:   "weird tool/name with spaces",
					Title:  "Run slow check",
					Status: "in_progress",
				},
			})
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "最终结论"})
			_ = emit(provider.ModelData{Kind: provider.DataFinished})
			return nil
		},
	})
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()
	sess, err := mgr.Create(ctx, CreateOptions{Title: "ACPTimeline", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sess.Send(ctx, SendRequest{Text: "check repo"}, nil); err != nil {
		t.Fatalf("Send: %v", err)
	}

	page, err := sess.LoadWindow()
	if err != nil || len(page.Turns) != 1 {
		t.Fatalf("LoadWindow = (%+v, %v), want 1 turn", page, err)
	}
	blks := page.Turns[0].AssistantBlocks
	if len(blks) != 5 {
		t.Fatalf("expected 5 chronological blocks [tc1, tr1, tc2, tr2, text], got %d: %+v", len(blks), blks)
	}
	if blks[0].Kind != "tool_call" || blks[1].Kind != "tool_result" || blks[2].Kind != "tool_call" || blks[3].Kind != "tool_result" || blks[4].Kind != "text" {
		t.Fatalf("wrong chronological block order: %+v", blks)
	}
	if blks[4].Text != "最终结论" {
		t.Fatalf("expected final text last, got %q", blks[4].Text)
	}
	if !json.Valid([]byte(blks[0].Args)) || !strings.HasPrefix(blks[0].Args, "{") {
		t.Fatalf("expected valid JSON object args for acp-step-1, got %q", blks[0].Args)
	}
	if blks[2].ToolName != "weird_tool_name_with_spaces" {
		t.Fatalf("expected sanitized tool name, got %q", blks[2].ToolName)
	}
	if blks[3].Text != "(interrupted by user steer)" {
		t.Fatalf("expected paired fallback output for unfinished tool, got %q", blks[3].Text)
	}
}

// TestHotCacheMemoryCapTruncationNoPanic verifies P0-2: hitting outputBudget with a short delta smaller than the truncation marker must never panic on slice bounds and must record the marker cleanly.
// TestHotCacheMemoryCapTruncationNoPanic 验证 P0-2：触达单轮内存上限且当前增量短于截断标记长度时绝不越界崩溃，并完整保留截断提示。
func TestHotCacheMemoryCapTruncationNoPanic(t *testing.T) {
	// 1. Direct white-box boundary check: remaining=5, len(delta)=11 -> written=50 > len(delta).
	var buf strings.Builder
	chunk, written, capped := appendBoundedString(&buf, "abcdefghijk", 5)
	if !capped || written != len(chunk) || !strings.HasPrefix(chunk, "abcde") || !strings.Contains(chunk, "turn memory cap reached") {
		t.Fatalf("appendBoundedString unexpected result: chunk=%q written=%d capped=%v", chunk, written, capped)
	}

	// 2. End-to-end turn check: force outputBudget down to minHotOutputBudgetBytes (1 MiB) via large user payload,
	// then stream (1 MiB - 5) bytes followed by an 11-byte delta that previously panicked on d.Text[:written].
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	bigPrefix := strings.Repeat("a", minHotOutputBudgetBytes-5)
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", &fakeStreamBackend{
		onStream: func(sCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: bigPrefix})
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "abcdefghijk"})
			_ = emit(provider.ModelData{Kind: provider.DataFinished})
			return nil
		},
	})
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	sess, err := mgr.Create(ctx, CreateOptions{Title: "CapTest", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	err = sess.Send(ctx, SendRequest{
		Parts: []provider.Part{{Kind: provider.PartText, Text: strings.Repeat("u", MaxHotCacheBytes-64*1024-minHotOutputBudgetBytes)}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "memory cap") {
		t.Fatalf("Send err = %v, want turn memory cap error", err)
	}
	sess.mu.Lock()
	hc := cloneHotCache(sess.hotCache)
	sess.mu.Unlock()
	if hc == nil || !hc.Truncated || hc.Assistant == nil || len(hc.Assistant.Parts) == 0 {
		t.Fatalf("expected truncated HotCache snapshot with assistant text, got %+v", hc)
	}
	if !strings.Contains(hc.Assistant.Parts[0].Text, "turn memory cap reached") {
		t.Fatalf("expected truncation marker in assistant text, got tail=%q", hc.Assistant.Parts[0].Text[max(0, len(hc.Assistant.Parts[0].Text)-80):])
	}
}

// TestDeletedSessionSkipsLateHotCacheWrite verifies P1-8: once a session is deleted, a late persistHotCacheAtomic call cannot resurrect hot_cache.json on disk.
// TestDeletedSessionSkipsLateHotCacheWrite 验证 P1-8：会话被删除后，迟到的热缓存落盘调用绝不会把 hot_cache.json 写回磁盘。
func TestDeletedSessionSkipsLateHotCacheWrite(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	sess, err := mgr.Create(ctx, CreateOptions{Title: "DeleteGuard", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := sess.ID()
	hotPath, err := dl.SessionHotCache(sid)
	if err != nil {
		t.Fatalf("SessionHotCache: %v", err)
	}
	if err := mgr.Delete(ctx, sid); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := sess.persistHotCacheAtomic(&HotCache{TurnSeq: 1, Status: TurnStatusError}); err != nil {
		t.Fatalf("persistHotCacheAtomic after Delete returned unexpected error: %v", err)
	}
	if _, statErr := os.Stat(hotPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected hot_cache.json to remain absent after Delete, statErr=%v", statErr)
	}
}

// TestTurnStartTimeoutFailsSendingPromptly verifies that a hung backend failing to acknowledge DataStarted
// aborts with ErrTurnStartTimeout, while a backend that emits DataStarted promptly is allowed to stream longer.
// TestTurnStartTimeoutFailsSendingPromptly 验证卡死在 Sending 阶段未返回首包确认的后端会在 StartTimeout 后自动超时失败，而已确认启动的长回合不受限制。
func TestTurnStartTimeoutFailsSendingPromptly(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("hung", &fakeStreamBackend{
		onStream: func(sCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
			<-sCtx.Done()
			return sCtx.Err()
		},
	})
	sw.RegisterStream("slowok", &fakeStreamBackend{
		onStream: func(sCtx context.Context, req provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			time.Sleep(140 * time.Millisecond)
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "completed after start"})
			_ = emit(provider.ModelData{Kind: provider.DataFinished})
			return nil
		},
	})
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{},
		Local:        dl,
		Switcher:     sw,
		StartTimeout: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	sessHung, err := mgr.Create(ctx, CreateOptions{Title: "HungSending", ModelID: "hung:m1"})
	if err != nil {
		t.Fatalf("Create hung: %v", err)
	}
	var sawErrEvent bool
	err = sessHung.Send(ctx, SendRequest{Text: "hello hung"}, core.DataEmitterFunc(func(_ context.Context, env core.DataWitty) error {
		if env.Kind == core.KindSystemError {
			sawErrEvent = true
		}
		return nil
	}))
	if !errors.Is(err, ErrTurnStartTimeout) {
		t.Fatalf("hung Send err = %v, want ErrTurnStartTimeout", err)
	}
	if !sawErrEvent {
		t.Fatalf("expected KindSystemError event on Sending start timeout")
	}
	sessHung.mu.Lock()
	hc := cloneHotCache(sessHung.hotCache)
	sessHung.mu.Unlock()
	if hc == nil || hc.Status != TurnStatusError {
		t.Fatalf("expected TurnStatusError HotCache on timeout, got %+v", hc)
	}

	sessSlow, err := mgr.Create(ctx, CreateOptions{Title: "SlowAfterStart", ModelID: "slowok:m1"})
	if err != nil {
		t.Fatalf("Create slow: %v", err)
	}
	if err := sessSlow.Send(ctx, SendRequest{Text: "hello slow"}, nil); err != nil {
		t.Fatalf("expected turn that emitted DataStarted promptly to complete beyond StartTimeout, got %v", err)
	}
}

// fakeResumableAgentBackend implements provider.AgentBackend + provider.RemoteSessionResumer for testing remote ACP resume bypass.
// fakeResumableAgentBackend 实现 AgentBackend 与 RemoteSessionResumer，验证命中远端 ACP 会话时直接续聊且跳过本地重压。
type fakeResumableAgentBackend struct {
	hasRemote bool
	runCalls  int
}

// Models returns a stub ACP model entry for testing.
// Models 返回测试用占位 ACP 模型元数据。
func (f *fakeResumableAgentBackend) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return nil, nil
}

// HasRemoteSession reports the stubbed remote-session presence flag.
// HasRemoteSession 返回测试预设的远端会话存在标记。
func (f *fakeResumableAgentBackend) HasRemoteSession(_, _, _ string, _ int) bool {
	return f.hasRemote
}

// ClearRemoteSession clears the stubbed remote-session flag.
// ClearRemoteSession 清理测试预设的远端会话存在标记。
func (f *fakeResumableAgentBackend) ClearRemoteSession(_ string) {
	f.hasRemote = false
}

// RunAgent records invocations and completes with a short reply.
// RunAgent 记录调用次数并立即返回正常流式回复。
func (f *fakeResumableAgentBackend) RunAgent(_ context.Context, req provider.Request, emit provider.EmitFunc, _ provider.InteractFunc) error {
	f.runCalls++
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "resumed ok"})
	_ = emit(provider.ModelData{Kind: provider.DataFinished})
	return nil
}

// TestRemoteResumableACPSkipsLocalCompaction verifies that an ACP session with a matching live remote session
// skips redundant local compaction even when local history exceeds defaultContextWindow.
// TestRemoteResumableACPSkipsLocalCompaction 验证拥有匹配远端会话的 ACP 对话即使本地上下文估算超窗也直接远端续聊而不触发阻塞压缩。
func TestRemoteResumableACPSkipsLocalCompaction(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	agent := &fakeResumableAgentBackend{hasRemote: true}
	sw := provider.NewSwitcher()
	sw.RegisterAgent("acp", agent)

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	sess, err := mgr.Create(ctx, CreateOptions{Title: "LargeACP", ModelID: "acp:antigravity:gemini-4-carbon"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Seed oversized history (>128K tokens) directly into current_context.jsonl.
	hugeText := strings.Repeat("audit output line ", 40000)
	if err := sess.cap.WriteCurrentContext([]provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "audit repo"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: hugeText}}},
	}); err != nil {
		t.Fatalf("WriteCurrentContext: %v", err)
	}
	var sawCompactStart bool
	err = sess.Send(ctx, SendRequest{Text: "review again", WorkingDir: `D:\WittyWorkGoTestProject`}, core.DataEmitterFunc(func(_ context.Context, env core.DataWitty) error {
		if env.Kind == core.KindCapsuleCompactStart {
			sawCompactStart = true
		}
		return nil
	}))
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if sawCompactStart {
		t.Fatalf("expected remote-resumable ACP session to bypass local compaction")
	}
	if agent.runCalls != 1 {
		t.Fatalf("expected exactly 1 RunAgent call (no compaction subprocess), got %d", agent.runCalls)
	}
}

// TestShouldFallbackCompactSummarySemantics verifies P1-C: deterministic compaction fallback runs ONLY on empty summary,
// compaction timeout, or payload-too-large/invalid-request errors, never swallowing auth, rate-limit, or network failures.
// TestShouldFallbackCompactSummarySemantics 验证 P1-C：仅在摘要为空、压缩超时或超窗 400/413 时启用确定性截断兜底，绝不吞掉 401/429/网络断连错误。
func TestShouldFallbackCompactSummarySemantics(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		compactErr error
		trimmed    string
		want       bool
	}{
		{"empty_summary_ok_err", nil, nil, "", true},
		{"non_empty_summary_ok", nil, nil, "valid summary", false},
		{"compact_timeout", context.DeadlineExceeded, context.DeadlineExceeded, "", true},
		{"context_limit_kind", &provider.Error{Kind: provider.ErrContextLimit, Message: "context window exceeded"}, nil, "", true},
		{"http_413_payload_too_large", &provider.Error{Kind: provider.ErrInvalidRequest, StatusCode: 413, Message: "too large"}, nil, "", true},
		{"http_400_bad_param_must_surface", &provider.Error{Kind: provider.ErrInvalidRequest, StatusCode: 400, Message: "invalid reasoning_effort"}, nil, "", false},
		{"http_401_auth_must_surface", &provider.Error{Kind: provider.ErrAuth, StatusCode: 401, Message: "token expired"}, nil, "", false},
		{"http_429_rate_limit_must_surface", &provider.Error{Kind: provider.ErrRateLimit, StatusCode: 429, Message: "rate limited"}, nil, "", false},
		{"network_error_must_surface", &provider.Error{Kind: provider.ErrNetwork, Message: "connection reset"}, nil, "", false},
		{"generic_502_must_surface", &provider.Error{Kind: provider.ErrProvider, StatusCode: 502, Message: "bad gateway"}, nil, "", false},
	}
	for _, tc := range cases {
		if got := shouldFallbackCompactSummary(tc.err, tc.compactErr, tc.trimmed); got != tc.want {
			t.Fatalf("%s: shouldFallbackCompactSummary = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestCompactNowFoldsToolsAndClearsRemoteSession verifies explicit /compact folds bulky legacy ACP tool dumps,
// compacts context cleanly, emits KindCapsuleCompactDone, and clears any stale remote ACP session binding.
// TestCompactNowFoldsToolsAndClearsRemoteSession 验证主动 /compact 会折叠历史大工具输出、完成摘要压缩、发出完成事件并清理旧远端 ACP 会话绑定。
func TestCompactNowFoldsToolsAndClearsRemoteSession(t *testing.T) {
	ctx := context.Background()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	agent := &fakeResumableAgentBackend{hasRemote: true}
	sw := provider.NewSwitcher()
	sw.RegisterAgent("acp", agent)

	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	sess, err := mgr.Create(ctx, CreateOptions{Title: "ManualCompact", ModelID: "acp:antigravity:gemini-4-carbon"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	bloated := []provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 1"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{
			{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: "c1", Name: "read_file", Arguments: `{"path":"a.go"}`, Origin: "acp"}},
			{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{CallID: "c1", Name: "read_file", Output: strings.Repeat("giant file dump\n", 5000)}},
			{Kind: provider.PartText, Text: "Turn 1 verdict"},
		}},
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 2"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "Turn 2 verdict"}}},
	}
	if err := sess.cap.WriteCurrentContext(bloated); err != nil {
		t.Fatalf("WriteCurrentContext: %v", err)
	}

	var sawDone bool
	res, err := sess.CompactNow(ctx, CompactOptions{
		ModelID: "acp:antigravity:gemini-4-carbon",
		Effort:  provider.EffortHigh,
		Summarizer: capsule.SummarizerFunc(func(_ context.Context, _ capsule.SummarizeRequest) (string, error) {
			return "Compact summary of turn 1.", nil
		}),
	}, core.DataEmitterFunc(func(_ context.Context, env core.DataWitty) error {
		if env.Kind == core.KindCapsuleCompactDone {
			sawDone = true
		}
		return nil
	}))
	if err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if !res.Compacted || res.TokensAfter >= res.TokensBefore || !sawDone {
		t.Fatalf("CompactNow = %+v sawDone=%v", res, sawDone)
	}
	if agent.hasRemote {
		t.Fatalf("CompactNow must clear stale remote ACP session binding")
	}

	// Verify P1-B1: Steer returns ErrSessionBusy and Cancel aborts an in-flight CompactNow cleanly.
	if err := sess.cap.WriteCurrentContext(bloated); err != nil {
		t.Fatalf("WriteCurrentContext 2: %v", err)
	}
	startedCh := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		_, cErr := sess.CompactNow(ctx, CompactOptions{
			ModelID: "acp:antigravity:gemini-4-carbon",
			Effort:  provider.EffortHigh,
			Summarizer: capsule.SummarizerFunc(func(sCtx context.Context, _ capsule.SummarizeRequest) (string, error) {
				close(startedCh)
				<-sCtx.Done()
				return "", sCtx.Err()
			}),
		}, nil)
		errCh <- cErr
	}()
	<-startedCh
	if queued, sErr := sess.Steer(SendRequest{Text: "do not hijack"}, nil); queued || !errors.Is(sErr, ErrSessionBusy) {
		t.Fatalf("Steer during CompactNow = (%v, %v), want (false, ErrSessionBusy)", queued, sErr)
	}
	sess.Cancel()
	if cErr := <-errCh; !errors.Is(cErr, context.Canceled) {
		t.Fatalf("Cancel during CompactNow err = %v, want context.Canceled", cErr)
	}
}

// TestLedgerSubModelsConservationAndRootContextIsolation verifies Law #1 & Law #2:
// committing a turn with Usage.SubModels accounts for L1 + all subagents in TokenLedger totals & ByModel,
// rebuildLedgerFromTurns reproduces 1:1 identical totals, and persisted ContextUsed stays strictly root-only.
// TestLedgerSubModelsConservationAndRootContextIsolation 验证带 SubModels 的回合入账、历史重算 1:1 闭合以及主会话 ContextUsed 不受子代理污染。
func TestLedgerSubModelsConservationAndRootContextIsolation(t *testing.T) {
	const rootModel = "acp:antigravity:gemini-4-carbon"
	const subModel = "acp:antigravity:gemini-helium-tiered-xhigh"

	turnUsage := provider.Usage{
		InputTokens:   100000,
		CachedTokens:  400000,
		OutputTokens:  20000,
		ContextUsed:   120000,
		ContextWindow: 1000000,
		SubModels: map[string]provider.ModelUsage{
			subModel: {
				InputTokens:  50000,
				CachedTokens: 250000,
				OutputTokens: 10000,
			},
		},
	}

	var ledger TokenLedger
	ledger.RecordTurnUsageForModel(rootModel, cloneUsage(turnUsage))

	// Law #1: aggregate totals == L1 + subagent; SubInput/SubCached/SubOutput and ByModel hold exact breakdowns.
	if ledger.TotalInput != 150000 || ledger.TotalCached != 650000 || ledger.TotalOutput != 30000 {
		t.Fatalf("ledger totals = (in=%d, cached=%d, out=%d), want (150000, 650000, 30000)", ledger.TotalInput, ledger.TotalCached, ledger.TotalOutput)
	}
	if ledger.SubInput != 50000 || ledger.SubCached != 250000 || ledger.SubOutput != 10000 {
		t.Fatalf("ledger sub totals = (in=%d, cached=%d, out=%d), want (50000, 250000, 10000)", ledger.SubInput, ledger.SubCached, ledger.SubOutput)
	}
	if got := ledger.ByModel[rootModel]; got.Input != 100000 || got.Cached != 400000 || got.Output != 20000 {
		t.Fatalf("root ByModel = %+v, want (100000, 400000, 20000)", got)
	}
	if got := ledger.ByModel[subModel]; got.Input != 50000 || got.Cached != 250000 || got.Output != 10000 {
		t.Fatalf("sub ByModel = %+v, want (50000, 250000, 10000)", got)
	}

	// Persisted Capsule turn + rebuildLedgerFromTurns must match 1:1 and keep ContextUsed strictly root-only.
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatal(err)
	}
	sid, err := core.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	capInst, err := capsule.New(capsule.Config{Local: dl, SessionID: sid})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = capInst.Close() }()

	uCopy := cloneUsage(turnUsage)
	if _, _, err := capInst.AppendTurn(context.Background(), capsule.TurnRecord{
		TurnSeq: 1,
		ModelID: rootModel,
		Status:  TurnStatusCompleted,
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "audit"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "done"}}},
		},
		Usage: &uCopy,
	}); err != nil {
		t.Fatalf("AppendTurn: %v", err)
	}
	turns, err := capInst.ExportTurnsUpTo(0)
	if err != nil || len(turns) != 1 || turns[0].Usage == nil {
		t.Fatalf("ExportTurnsUpTo = (%+v, %v)", turns, err)
	}
	if turns[0].Usage.ContextUsed != 120000 {
		t.Fatalf("persisted ContextUsed = %d, want root-only 120000", turns[0].Usage.ContextUsed)
	}
	rebuilt := rebuildLedgerFromTurns(turns)
	if rebuilt.TotalInput != ledger.TotalInput || rebuilt.TotalCached != ledger.TotalCached || rebuilt.TotalOutput != ledger.TotalOutput ||
		rebuilt.SubInput != ledger.SubInput || rebuilt.SubCached != ledger.SubCached || rebuilt.SubOutput != ledger.SubOutput ||
		rebuilt.ByModel[rootModel] != ledger.ByModel[rootModel] || rebuilt.ByModel[subModel] != ledger.ByModel[subModel] {
		t.Fatalf("rebuildLedgerFromTurns mismatch:\n got=%+v\nwant=%+v", rebuilt, ledger)
	}
}

// newIntegritySession opens a session backed by fb inside an isolated data root.
// newIntegritySession 在隔离数据目录中创建由 fb 驱动的会话。
func newIntegritySession(t *testing.T, fb *fakeStreamBackend) (*core.DataLocal, *Session) {
	t.Helper()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", fb)
	mgr, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	sess, err := mgr.Create(context.Background(), CreateOptions{Title: "Integrity", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return dl, sess
}

// TestEffortOnlySurvivesOlderRequest keeps an older request's effort local to that request.
// TestEffortOnlySurvivesOlderRequest 验证旧请求按原档位执行，但不能覆盖新选择。
func TestEffortOnlySurvivesOlderRequest(t *testing.T) {
	ctx := context.Background()
	fb := &fakeStreamBackend{}
	_, s := newIntegritySession(t, fb)
	first := s.BindRequestTarget(SwitchTarget{ModelID: "gpt:gpt-5", Effort: provider.EffortLow})
	if err := s.SelectAndPersistModel(ctx, SwitchTarget{Effort: provider.EffortHigh}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, SendRequest{Text: "already queued", Target: &first}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, SendRequest{Text: "next"}, nil); err != nil {
		t.Fatal(err)
	}
	hdr, err := s.Header()
	if err != nil || hdr.Effort != provider.EffortHigh {
		t.Errorf("earlier request overwrote header effort: %q, %v", hdr.Effort, err)
	}
	if len(fb.requests) != 2 || fb.requests[0].Effort != provider.EffortLow ||
		fb.requests[1].Effort != provider.EffortHigh {
		t.Fatal("expected low then high", fb.requests)
	}
}

// TestRetryPreviewLimits compares exact limits with one extra token or UTF-8 byte on the pending input.
// TestRetryPreviewLimits 验证待重试输入在恰好等于上限和多一个 token 或字节时的判定。
func TestRetryPreviewLimits(t *testing.T) {
	fb := &fakeStreamBackend{}
	_, sess := newIntegritySession(t, fb)
	sess.mgr.cfg.Switcher.RegisterAgent("acp", &fakeAgentBackend{})
	ctx := context.Background()
	for _, tc := range []struct {
		model  string
		window int
		length int
		reason string
	}{
		{"gpt:gpt-5", 32000, (27200 - 4) * 4, "tokens"},
		{"acp:fake", 128000, 163840, "bytes"},
	} {
		opts := RetryOptions{Target: &SwitchTarget{ModelID: tc.model, ContextWindow: tc.window}}
		sess.hotCache = &HotCache{Status: "failed", Text: strings.Repeat("x", tc.length)}
		opts.PendingTurnID = sess.PendingTurn().PendingTurnID
		p, err := sess.PreviewRetry(ctx, opts)
		if err != nil || p.Reason != "" {
			t.Fatalf("at %s limit: %+v %v", tc.reason, p, err)
		}
		sess.hotCache.Text += "x"
		p, err = sess.PreviewRetry(ctx, opts)
		if err != nil || p.Reason != tc.reason {
			t.Fatalf("over %s limit: %+v %v", tc.reason, p, err)
		}
		if err := sess.Retry(ctx, opts, nil); !errors.Is(err, ErrTurnOversize) || sess.hotCache == nil {
			t.Fatal("late rejection lost pending turn", err)
		}
	}
	sess.hotCache = &HotCache{Status: "failed", Text: strings.Repeat("x", int(sess.maxUserMessageBytes())+1)}
	if err := sess.Retry(ctx, RetryOptions{
		PendingTurnID:  sess.PendingTurn().PendingTurnID,
		SkipCompaction: true,
	}, nil); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatal("forced retry bypassed physical limit", err)
	}
	if sess.hotCache == nil || fb.count() != 0 {
		t.Fatal("size rejection overwrote the pending turn or sent a request")
	}
}

// TestAgentBranchMeasurements distinguishes failed, unavailable and valid payloads.
// TestAgentBranchMeasurements 区分不可达、组装失败与有效分支，独立取字节与 token 峰值。
func TestAgentBranchMeasurements(t *testing.T) {
	missing := errors.New("missing fresh body")
	resumeFailed := errors.New("missing resumed body")
	est := provider.AgentPayloadEstimate{
		FreshError:      missing,
		ResumeTurnParts: []provider.Part{{Kind: provider.PartText, Text: "中"}},
		ResumeNewBytes:  3,
	}
	if _, _, err := measureAgentBranches(est); !errors.Is(err, missing) {
		t.Fatalf("unreachable resume hid fresh error: %v", err)
	}
	est.CanResume = true
	if tok, n, err := measureAgentBranches(est); err != nil || tok != 6 || n != 3 {
		t.Fatal("valid resume rejected", tok, n, err)
	}
	est.ResumeError = resumeFailed
	if _, _, err := measureAgentBranches(est); !errors.Is(err, missing) || !errors.Is(err, resumeFailed) {
		t.Fatal("lost branch errors", err)
	}
	est.FreshError = nil
	est.FreshTurnParts = []provider.Part{{Kind: provider.PartText, Text: "test"}}
	est.FreshNewBytes = 4
	if tok, n, err := measureAgentBranches(est); err != nil || tok != 5 || n != 4 {
		t.Fatal("invalid resume affected fresh estimate", tok, n, err)
	}
	est.ResumeError = nil
	if tok, n, err := measureAgentBranches(est); err != nil || tok != 6 || n != 4 {
		t.Fatal("expected independent maxima", tok, n, err)
	}
}

// integrityImage builds an n-byte image part carrying both Data and DataURL, as attachment_prep does.
// integrityImage 按 attachment_prep 的方式构造同时带 Data 与 DataURL 的 n 字节图片分片。
func integrityImage(n int) provider.Part {
	raw := make([]byte, n)
	for i := range raw {
		raw[i] = byte(i*7 + i>>8)
	}
	return provider.Part{Kind: provider.PartImage, Image: &provider.ImagePart{
		MimeType: "image/png",
		Data:     raw,
		DataURL:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}}
}

// TestIntegrityLargeImages verifies two 3.3 MB images commit and leave the session usable.
// TestIntegrityLargeImages 验证两张 3.3 MB 图片可以落盘，且会话随后仍可用。
func TestIntegrityLargeImages(t *testing.T) {
	fb := &fakeStreamBackend{}
	_, sess := newIntegritySession(t, fb)
	err := sess.Send(context.Background(), SendRequest{
		Parts:          []provider.Part{{Kind: provider.PartText, Text: "look"}, integrityImage(3_300_000), integrityImage(3_300_000)},
		HasAttachments: true,
	}, nil)
	if err != nil {
		t.Errorf("image turn: %v", err)
	}
	if err := sess.Send(context.Background(), SendRequest{Text: "next"}, nil); err != nil {
		t.Errorf("follow-up turn: %v", err)
	}
	if got := fb.count(); got != 2 {
		t.Errorf("model calls = %d, want 2", got)
	}
}

// TestIntegrityEscapedOutput verifies output that expands during JSON encoding never blocks later turns.
// TestIntegrityEscapedOutput 验证 JSON 编码后膨胀的输出不会阻塞后续回合。
func TestIntegrityEscapedOutput(t *testing.T) {
	fb := &fakeStreamBackend{}
	fb.onStream = func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
		text := "ok"
		if fb.count() == 1 {
			text = strings.Repeat("<", 3*1024*1024)
		}
		_ = emit(provider.ModelData{Kind: provider.DataStarted})
		if err := emit(provider.ModelData{Kind: provider.DataTextDelta, Text: text}); err != nil {
			return err
		}
		return emit(provider.ModelData{Kind: provider.DataFinished})
	}
	_, sess := newIntegritySession(t, fb)
	// The first turn may legitimately end with a truncation error.
	_ = sess.Send(context.Background(), SendRequest{Text: "html"}, nil)
	if err := sess.Send(context.Background(), SendRequest{Text: "next"}, nil); err != nil {
		t.Errorf("follow-up turn: %v", err)
	}
	// The large escaped output now requires multiple bounded summaries.
	// 超长转义正文必须分段，正式问题仍只发一次。
	formal := 0
	for _, req := range fb.requests {
		if strings.Contains(req.Instructions, "context compactor") {
			if capsule.EstimateMessagesTokens(req.Messages) > ResolveWindowBudget(SwitchTarget{ModelID: req.ModelID}, false, 85).Chunk+100 {
				t.Fatal("oversized summary")
			}
		} else {
			formal++
		}
	}
	if formal != 2 || fb.count() <= formal {
		t.Fatalf("calls=%d formal=%d", fb.count(), formal)
	}
}

// TestIntegrityLegacyOversizedHotCache verifies sessions already stuck on disk recover and keep the user's text.
// TestIntegrityLegacyOversizedHotCache 验证磁盘上已卡死的旧会话可以恢复，并保留用户文字。
func TestIntegrityLegacyOversizedHotCache(t *testing.T) {
	for _, images := range []int{2, 4} {
		fb := &fakeStreamBackend{}
		var sawLegacy bool
		fb.onStream = func(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
			for _, m := range req.Messages {
				for _, p := range m.Parts {
					sawLegacy = sawLegacy || strings.Contains(p.Text, "legacy question")
				}
			}
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
			return emit(provider.ModelData{Kind: provider.DataFinished})
		}
		dl, sess := newIntegritySession(t, fb)
		parts := []map[string]any{{"Kind": "text", "Text": "legacy question"}}
		for range images {
			img := integrityImage(3_300_000).Image
			parts = append(parts, map[string]any{"Kind": "image", "Image": map[string]any{
				"DataURL": img.DataURL, "MimeType": img.MimeType, "Data": img.Data,
			}})
		}
		raw, err := json.Marshal(map[string]any{
			"turnSeq": 1, "status": "error", "errorText": "too large", "modelId": "gpt:gpt-5",
			"text": "legacy question", "userParts": parts, "hasAttachments": true, "createdAt": 1, "updatedAt": 1,
		})
		if err != nil {
			t.Fatalf("marshal legacy hot cache: %v", err)
		}
		path, err := dl.SessionHotCache(sess.ID())
		if err != nil {
			t.Fatalf("SessionHotCache: %v", err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatalf("write legacy hot cache: %v", err)
		}
		if err := sess.Send(context.Background(), SendRequest{Text: "after upgrade"}, nil); err != nil {
			t.Errorf("images=%d: %v", images, err)
		}
		if !sawLegacy {
			t.Errorf("images=%d: legacy user text did not reach the model", images)
		}
	}
}

// TestIntegrityOversizedMessage verifies an unsendable message is rejected before the model call without side effects.
// TestIntegrityOversizedMessage 验证超限消息在调用模型前被拒绝，且没有副作用。
func TestIntegrityOversizedMessage(t *testing.T) {
	fb := &fakeStreamBackend{}
	dl, sess := newIntegritySession(t, fb)
	parts := []provider.Part{{Kind: provider.PartText, Text: "too big"}}
	for range 4 {
		parts = append(parts, integrityImage(4_000_000))
	}
	if err := sess.Send(context.Background(), SendRequest{Parts: parts, HasAttachments: true}, nil); err == nil {
		t.Error("oversized message was accepted")
	}
	if got := fb.count(); got != 0 {
		t.Errorf("model calls = %d, want 0", got)
	}
	path, err := dl.SessionHotCache(sess.ID())
	if err != nil {
		t.Fatalf("SessionHotCache: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("hot_cache.json must not exist, stat err = %v", err)
	}
	if err := sess.Send(context.Background(), SendRequest{Text: "next"}, nil); err != nil {
		t.Errorf("follow-up turn: %v", err)
	}
}

// TestJSONEncodedLenMatchesStdlib verifies jsonEncodedLen matches len(json.Marshal(s))-2 across all ASCII bytes, HTML escapes, U+2028/2029, and invalid UTF-8.
// TestJSONEncodedLenMatchesStdlib 验证 jsonEncodedLen 对全部 ASCII、控制符、HTML 字符、行分隔符及非法 UTF-8 均与 encoding/json 逐字节一致。
func TestJSONEncodedLenMatchesStdlib(t *testing.T) {
	samples := []string{
		"",
		"plain ascii 123",
		`quotes " and \ backslashes`,
		"controls \x00\x01\x07\x08\t\n\x0b\x0c\r\x1f",
		"<script>&amp;</script>",
		"sep \u2028 and \u2029 中文 🚀",
		string([]byte{0xff, 0xfe, 0x80, 'a', 0xc3, 0x28, '<', 0x00, 0xed, 0xa0, 0x80}),
	}
	var allBytes []byte
	for i := 0; i < 256; i++ {
		allBytes = append(allBytes, byte(i))
	}
	samples = append(samples, string(allBytes))

	for i, s := range samples {
		marshaled, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("sample %d json.Marshal: %v", i, err)
		}
		want := len(marshaled) - 2
		if got := jsonEncodedLen(s); got != want {
			t.Fatalf("sample %d: jsonEncodedLen = %d, want %d (marshaled=%q)", i, got, want, string(marshaled))
		}
	}
}

// TestOversizedMessagePreservesPriorFailedTurn verifies rejecting an oversized Send leaves an earlier failed HotCache intact for Retry,
// and sinking a legacy oversized text-only hot_cache.json preserves hot_cache_oversize.json on disk and emits KindSystemNotice.
// TestOversizedMessagePreservesPriorFailedTurn 验证拦截超大消息不会破坏前序待重试失败回合，且超限旧用户文本降级时保留 hot_cache_oversize.json 并发出通知。
func TestOversizedMessagePreservesPriorFailedTurn(t *testing.T) {
	fb := &fakeStreamBackend{}
	failFirst := true
	fb.onStream = func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
		if failFirst {
			failFirst = false
			return errors.New("upstream blip")
		}
		_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "recovered"})
		return emit(provider.ModelData{Kind: provider.DataFinished})
	}
	dl, sess := newIntegritySession(t, fb)

	// 1. Seed a failed pending turn.
	if err := sess.Send(context.Background(), SendRequest{Text: "original failed turn"}, nil); err == nil {
		t.Fatal("expected initial turn failure")
	}

	// 2. Oversized Send must fail pre-check without touching pending failed turn.
	bigParts := []provider.Part{{Kind: provider.PartText, Text: "huge"}}
	for range 4 {
		bigParts = append(bigParts, integrityImage(4_000_000))
	}
	if err := sess.Send(context.Background(), SendRequest{Parts: bigParts, HasAttachments: true}, nil); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("oversized Send err = %v, want ErrMessageTooLarge", err)
	}
	if got := fb.count(); got != 1 {
		t.Fatalf("model calls after rejected oversized Send = %d, want 1", got)
	}

	// 3. Retry must still rerun the original failed turn cleanly.
	if err := sess.Retry(context.Background(), RetryOptions{PendingTurnID: sess.PendingTurn().PendingTurnID}, nil); err != nil {
		t.Fatalf("Retry after rejected oversized Send: %v", err)
	}
	if got := fb.count(); got != 2 {
		t.Fatalf("model calls after Retry = %d, want 2", got)
	}

	// 4. Legacy user text itself exceeding hard shard cap must preserve hot_cache_oversize.json and emit KindSystemNotice.
	hotPath, _ := dl.SessionHotCache(sess.ID())
	oversizePath, _ := dl.SessionHotCacheOversize(sess.ID())
	hugeText := strings.Repeat("<", 3*1024*1024) // 18 MiB JSON-encoded
	rawLegacy, _ := json.Marshal(HotCache{
		TurnSeq:   99,
		Status:    TurnStatusError,
		ModelID:   "gpt:gpt-5",
		Text:      hugeText,
		UserParts: []provider.Part{{Kind: provider.PartText, Text: hugeText}},
		CreatedAt: 1,
		UpdatedAt: 1,
	})
	if err := os.WriteFile(hotPath, rawLegacy, 0o600); err != nil {
		t.Fatalf("write legacy huge text hot_cache: %v", err)
	}
	var sawNotice bool
	if err := sess.Send(context.Background(), SendRequest{Text: "after huge text"}, core.DataEmitterFunc(func(_ context.Context, env core.DataWitty) error {
		if env.Kind == core.KindSystemNotice {
			sawNotice = true
		}
		return nil
	})); err != nil {
		t.Fatalf("Send after legacy huge text: %v", err)
	}
	if !sawNotice {
		t.Fatal("expected KindSystemNotice when oversized legacy hot_cache was degraded")
	}
	if _, err := os.Stat(oversizePath); err != nil {
		t.Fatalf("expected hot_cache_oversize.json preserved, stat err = %v", err)
	}
}

// TestIntegrityPrematureEOFAndIncompleteReasonPersistence verifies cut-stream recovery, max_output persistence across reopen, legacy shard read, and Compact summary truncation guards.
// TestIntegrityPrematureEOFAndIncompleteReasonPersistence 验证断流留热回合可重试、max_output 跨重启持久化、旧分片兼容以及 Compact 拒绝断流/截断摘要。
func TestIntegrityPrematureEOFAndIncompleteReasonPersistence(t *testing.T) {
	ctx := context.Background()

	// 1. Cut stream through full Session.Send -> partial text in hot_cache.json, 0 turns in shard, Retry commits 1 clean turn.
	fb := &fakeStreamBackend{}
	fb.onStream = func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
		_ = emit(provider.ModelData{Kind: provider.DataStarted})
		if fb.count() == 1 {
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "halfway answer"})
			return provider.NetworkError("gpt", true, io.ErrUnexpectedEOF)
		}
		_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "complete answer"})
		return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "stop"}})
	}
	dl, sess := newIntegritySession(t, fb)
	if err := sess.Send(ctx, SendRequest{Text: "hello"}, nil); err == nil {
		t.Fatal("cut stream must return error")
	}
	hotPath, _ := dl.SessionHotCache(sess.ID())
	hotBytes, err := os.ReadFile(hotPath)
	if err != nil || !strings.Contains(string(hotBytes), "halfway answer") {
		t.Fatalf("expected partial text in hot_cache.json, got (%q, %v)", string(hotBytes), err)
	}
	if win, err := sess.LoadWindow(); err != nil || len(win.Turns) != 0 {
		t.Fatalf("failed cut stream must not commit to shard, turns=%d err=%v", len(win.Turns), err)
	}
	if err := sess.Retry(ctx, RetryOptions{PendingTurnID: sess.PendingTurn().PendingTurnID}, nil); err != nil {
		t.Fatalf("Retry after cut stream: %v", err)
	}
	if win, err := sess.LoadWindow(); err != nil || len(win.Turns) != 1 || win.Turns[0].IncompleteReason != "" {
		t.Fatalf("after Retry expected 1 clean turn, got turns=%+v err=%v", win.Turns, err)
	}

	// 2. length / max_output_tokens / MAX_TOKENS commit with IncompleteReason="max_output" and survive session reopen.
	for _, rawReason := range []string{"length", "max_output_tokens", "MAX_TOKENS"} {
		reasonFB := &fakeStreamBackend{}
		rCopy := rawReason
		reasonFB.onStream = func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "truncated reply"})
			return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: rCopy}})
		}
		rDL, rSess := newIntegritySession(t, reasonFB)
		var doneReason string
		if err := rSess.Send(ctx, SendRequest{Text: "long prompt"}, core.DataEmitterFunc(func(_ context.Context, env core.DataWitty) error {
			if env.Kind == core.KindSessionTurnDone {
				if p, ok := env.Payload.(TurnDonePayload); ok {
					doneReason = p.IncompleteReason
				}
			}
			return nil
		})); err != nil {
			t.Fatalf("reason=%s Send: %v", rawReason, err)
		}
		if doneReason != "max_output" {
			t.Fatalf("reason=%s TurnDonePayload.IncompleteReason = %q, want max_output", rawReason, doneReason)
		}
		// Reopen session via fresh Manager and confirm IncompleteReason persisted in current_window.jsonl & shard.
		sw2 := provider.NewSwitcher()
		sw2.RegisterStream("gpt", reasonFB)
		mgr2, err := NewManager(ManagerConfig{Runner: unitRunner{}, Local: rDL, Switcher: sw2})
		if err != nil {
			t.Fatalf("reopen manager: %v", err)
		}
		reopened, err := mgr2.Open(ctx, rSess.ID())
		if err != nil {
			_ = mgr2.Close()
			t.Fatalf("reopen session: %v", err)
		}
		win2, err := reopened.LoadWindow()
		_ = mgr2.Close()
		if err != nil || len(win2.Turns) != 1 || win2.Turns[0].IncompleteReason != "max_output" {
			t.Fatalf("reason=%s reopened window = %+v (err=%v), want IncompleteReason=max_output", rawReason, win2.Turns, err)
		}
	}

	// 3. Legacy shard JSON lacking incompleteReason reads cleanly with empty IncompleteReason.
	var legacyTurn capsule.TurnRecord
	if err := json.Unmarshal([]byte(`{"turnSeq":1,"status":"completed","messages":[{"role":"user","parts":[{"kind":"text","text":"old"}]}],"createdAt":1}`), &legacyTurn); err != nil {
		t.Fatalf("unmarshal legacy turn: %v", err)
	}
	if legacyTurn.IncompleteReason != "" {
		t.Fatalf("legacy turn IncompleteReason = %q, want empty", legacyTurn.IncompleteReason)
	}

	// 4. Compact hitting premature EOF OR max_output must return error and keep current_context.jsonl byte-identical.
	for _, tc := range []struct {
		name     string
		onStream func(context.Context, provider.Request, provider.EmitFunc) error
	}{
		{
			name: "compact cut stream",
			onStream: func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
				_ = emit(provider.ModelData{Kind: provider.DataStarted})
				_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "half summary"})
				return provider.NetworkError("gpt", true, io.ErrUnexpectedEOF)
			},
		},
		{
			name: "compact max_output truncated",
			onStream: func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
				_ = emit(provider.ModelData{Kind: provider.DataStarted})
				_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "truncated summary"})
				return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "length"}})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cFB := &fakeStreamBackend{}
			cDL, cSess := newIntegritySession(t, cFB)
			// Seed 2 normal turns so Compact has context to summarize.
			if err := cSess.Send(ctx, SendRequest{Text: "turn one"}, nil); err != nil {
				t.Fatalf("seed turn 1: %v", err)
			}
			if err := cSess.Send(ctx, SendRequest{Text: "turn two"}, nil); err != nil {
				t.Fatalf("seed turn 2: %v", err)
			}
			ctxPath, _ := cDL.SessionCurrentContext(cSess.ID())
			beforeBytes, err := os.ReadFile(ctxPath)
			if err != nil {
				t.Fatalf("read current_context before compact: %v", err)
			}
			cFB.onStream = tc.onStream
			if _, err := cSess.CompactNow(ctx, CompactOptions{}, nil); err == nil {
				t.Fatalf("%s: Compact must return error when summary is incomplete", tc.name)
			}
			afterBytes, err := os.ReadFile(ctxPath)
			if err != nil {
				t.Fatalf("read current_context after compact: %v", err)
			}
			if string(beforeBytes) != string(afterBytes) {
				t.Fatalf("%s: current_context.jsonl was mutated on failed compact", tc.name)
			}
		})
	}
}

// TestPromptResolverAndAttachmentFirstTitle verifies PromptResolver reassembles on compaction, commits PromptState only on durable turn commit,
// preserves RoleDeveloper updates ahead of user messages, and derives session title from user prose rather than prepended <file> tags.
// TestPromptResolverAndAttachmentFirstTitle 验证 PromptResolver 在压缩后触发重组、仅回合提交时落盘 PromptState、在用户消息前保留 RoleDeveloper 更新块，且自动标题跳过前置 <file> 标签。
func TestPromptResolverAndAttachmentFirstTitle(t *testing.T) {
	ctx := context.Background()
	var captured []provider.Request
	failSecond := true
	fb := &fakeStreamBackend{
		onStream: func(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
			captured = append(captured, req)
			if len(captured) == 2 && failSecond {
				failSecond = false
				return errors.New("transient error")
			}
			_ = emit(provider.ModelData{Kind: provider.DataStarted})
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
			return emit(provider.ModelData{Kind: provider.DataFinished, Finish: &provider.FinishInfo{StopReason: "stop"}})
		},
	}
	_, sess := newIntegritySession(t, fb)
	if err := sess.Capsule().UpdateHeader(func(h *capsule.SessionHeader) { h.Title = "" }); err != nil {
		t.Fatalf("clear title: %v", err)
	}

	makeResolver := func(ruleVer string) PromptResolver {
		return func(rc PromptResolveContext) PromptResolution {
			if rc.PriorPrompt == nil || rc.Compacted || rc.Switched {
				return PromptResolution{
					Instructions: "<base>v1</base><global_rules>" + ruleVer + "</global_rules>",
					NextState: &capsule.PromptState{
						OpeningBlock:   "<base>v1</base><global_rules>" + ruleVer + "</global_rules>",
						ModelID:        rc.TargetModelID,
						CompactionUpTo: rc.CompactionUpTo,
						SegmentHashes:  map[string]string{"global_rules": ruleVer},
					},
				}
			}
			if rc.PriorPrompt.SegmentHashes["global_rules"] != ruleVer {
				next := capsule.ClonePromptState(rc.PriorPrompt)
				next.SegmentHashes["global_rules"] = ruleVer
				return PromptResolution{
					Instructions:    rc.PriorPrompt.OpeningBlock,
					DeveloperUpdate: "<prompt_update><global_rules>" + ruleVer + "</global_rules></prompt_update>",
					NextState:       next,
				}
			}
			return PromptResolution{
				Instructions: rc.PriorPrompt.OpeningBlock,
				NextState:    capsule.ClonePromptState(rc.PriorPrompt),
			}
		}
	}

	// Turn 1 with attachment-first parts: auto-title must pick user's question, not "<file id=...".
	filePart := `<file id="1" name="app.log" path="C:\tmp\app.log" sha256="0123456789abcdef" bytes="128" lines="3" brief="log">hello</file>`
	if err := sess.Send(ctx, SendRequest{
		Text: "explain the crash",
		Parts: []provider.Part{
			{Kind: provider.PartText, Text: filePart},
			{Kind: provider.PartText, Text: "explain the crash"},
		},
		HasAttachments: true,
		ResolvePrompt:  makeResolver("r1"),
	}, nil); err != nil {
		t.Fatalf("Turn 1 Send: %v", err)
	}
	hdr1, err := sess.Header()
	if err != nil || hdr1.Title != "explain the crash" {
		t.Fatalf("Turn 1 Title = (%q, %v), want %q", hdr1.Title, err, "explain the crash")
	}
	if hdr1.PromptState == nil || hdr1.PromptState.SegmentHashes["global_rules"] != "r1" {
		t.Fatalf("Turn 1 PromptState = %+v, want r1", hdr1.PromptState)
	}

	// Turn 2 with edited rule fails -> PromptState in session.json must remain "r1" so Retry still sends <prompt_update>!
	if err := sess.Send(ctx, SendRequest{
		Text:          "second question",
		ResolvePrompt: makeResolver("r2"),
	}, nil); err == nil {
		t.Fatal("expected Turn 2 failure")
	}
	hdrAfterFail, _ := sess.Header()
	if hdrAfterFail.PromptState == nil || hdrAfterFail.PromptState.SegmentHashes["global_rules"] != "r1" {
		t.Fatalf("failed Turn 2 mutated committed PromptState: %+v", hdrAfterFail.PromptState)
	}

	// Retry Turn 2 -> succeeds and sends RoleDeveloper <prompt_update> right before RoleUser.
	if err := sess.Retry(ctx, RetryOptions{PendingTurnID: sess.PendingTurn().PendingTurnID, ResolvePrompt: makeResolver("r2")}, nil); err != nil {
		t.Fatalf("Turn 2 Retry: %v", err)
	}
	if len(captured) != 3 {
		t.Fatalf("captured requests = %d, want 3", len(captured))
	}
	retryReq := captured[2]
	if retryReq.Instructions != "<base>v1</base><global_rules>r1</global_rules>" {
		t.Fatalf("retry opening block mutated: %q", retryReq.Instructions)
	}
	if len(retryReq.Messages) < 2 || retryReq.Messages[len(retryReq.Messages)-2].Role != provider.RoleDeveloper {
		t.Fatalf("expected RoleDeveloper update before RoleUser, got %+v", retryReq.Messages)
	}
	hdr2, _ := sess.Header()
	if hdr2.PromptState == nil || hdr2.PromptState.SegmentHashes["global_rules"] != "r2" {
		t.Fatalf("committed PromptState after Retry = %+v, want r2", hdr2.PromptState)
	}
}

//endregion -----------------------------------------------------------------

func TestRetryRequiresExplicitPendingID(t *testing.T) {
	ctx := context.Background()
	fb := &fakeStreamBackend{}
	_, s := newIntegritySession(t, fb)
	s.hotCache = &HotCache{Status: "failed", Text: "A", TurnSeq: 1}
	if err := s.Retry(ctx, RetryOptions{}, nil); !errors.Is(err, ErrNoPendingTurn) || fb.count() != 0 {
		t.Fatalf("unbound retry must not send A, err=%v requests=%d", err, fb.count())
	}
}

func TestBoundModelThenEffortOnlySelection(t *testing.T) {
	ctx := context.Background()
	fb := &fakeStreamBackend{}
	_, s := newIntegritySession(t, fb)
	queued := s.BindRequestTarget(SwitchTarget{ModelID: "gpt:other", Effort: provider.EffortLow, ContextWindow: 64000})
	if err := s.SelectAndPersistModel(ctx, SwitchTarget{Effort: provider.EffortHigh}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, SendRequest{Text: "queued", Target: &queued}, nil); err != nil {
		t.Fatal(err)
	}
	if r := fb.requests[0]; r.ModelID != "gpt:other" || r.Effort != provider.EffortLow {
		t.Fatal("bound request changed", r)
	}
	for _, step := range []string{"before", "after"} {
		if step == "after" {
			mgr, sid := s.mgr, s.ID()
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reloaded, err := mgr.Open(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			s = reloaded
		}
		h, _ := s.Header()
		next := s.EffectiveTargetRaw()
		if h.ModelID != "gpt:gpt-5" || next.ModelID != h.ModelID || next.Effort != provider.EffortHigh || h.Effort != next.Effort {
			t.Fatalf("%s reopen: header %s/%s next %s/%s", step, h.ModelID, h.Effort, next.ModelID, next.Effort)
		}
		if err := s.Send(ctx, SendRequest{Text: "implicit"}, nil); err != nil {
			t.Fatal(err)
		}
		if r := fb.requests[len(fb.requests)-1]; r.ModelID != h.ModelID || r.Effort != h.Effort {
			t.Fatal("implicit request", r)
		}
	}
}

func TestRetryPermitIdentityAndRace(t *testing.T) {
	ctx := context.Background()
	fb := &fakeStreamBackend{}
	_, s := newIntegritySession(t, fb)
	_, other := newIntegritySession(t, fb)
	s.hotCache = &HotCache{Status: "error", TurnSeq: 1, Text: strings.Repeat("x", 115000)}
	other.hotCache = cloneHotCache(s.hotCache)
	id := s.PendingTurn().PendingTurnID
	opts := RetryOptions{PendingTurnID: id, Target: &SwitchTarget{ModelID: "gpt:gpt-5", ContextWindow: 32000, Effort: provider.EffortLow}}
	if _, err := other.PreviewRetry(ctx, opts); !errors.Is(err, ErrNoPendingTurn) {
		t.Fatalf("cross-session ID: %v", err)
	}
	if err := other.Retry(ctx, opts, nil); !errors.Is(err, ErrNoPendingTurn) {
		t.Fatalf("cross-session retry: %v", err)
	}
	ask, err := s.PreviewRetry(ctx, opts)
	if err != nil || ask.Version == "" || ask.Reason != "tokens" {
		t.Fatal(ask, err)
	}
	opts.SkipCompaction = true
	opts.ExpectedVersion = ask.Version
	for _, change := range []string{"effort", "model", "window", "instructions", "permission", "version", "compactAt", "strip"} {
		changed := opts
		target := *opts.Target
		changed.Target = &target
		switch change {
		case "effort":
			target.Effort = provider.EffortHigh
		case "model":
			target.ModelID = "gpt:different"
		case "window":
			target.ContextWindow = 128000
		case "instructions":
			changed.HasInstructions = true
			changed.Instructions = "revised"
		case "permission":
			changed.PermissionMode = "ask"
		case "version":
			changed.ExpectedVersion = ""
		case "compactAt":
			changed.AutoCompactPercent = 75
		case "strip":
			changed.StripAttachments = true
		}
		if err := s.Retry(ctx, changed, nil); !errors.Is(err, ErrRetryConfirmation) || fb.count() != 0 {
			t.Fatalf("%s changed but err=%v requests=%d", change, err, fb.count())
		}
	}
	if err := s.SelectAndPersistModel(ctx, SwitchTarget{Effort: provider.EffortHigh}); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(ctx, opts, nil); !errors.Is(err, ErrRetryConfirmation) {
		t.Fatalf("old approval after selection: %v", err)
	}
	opts.Target.Effort = provider.EffortHigh
	opts.SkipCompaction = false
	opts.ExpectedVersion = ""
	ask, err = s.PreviewRetry(ctx, opts)
	if err != nil || ask.Version == "" {
		t.Fatal(ask, err)
	}
	opts.SkipCompaction = true
	opts.ExpectedVersion = ask.Version
	// Start two competing retries against the same one-use approval.
	// 两个重试携带同一个确认版本，竞争唯一的执行槽。
	start := make(chan struct{})
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { <-start; results <- s.Retry(ctx, opts, nil) }()
	}
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || fb.count() != 1 || s.PendingTurn() != nil {
		t.Fatalf("duplicate confirmation: %v %v, streams=%d", a, b, fb.count())
	}
}

func TestRetryRejectsReferenceOnlyPlainText(t *testing.T) {
	ctx := context.Background()
	fb := &fakeStreamBackend{}
	_, s := newIntegritySession(t, fb)
	s.hotCache = &HotCache{Status: "error", HasAttachments: true, UserParts: []provider.Part{
		{Kind: provider.PartText, Text: "[Ref a.go] referenced text"},
	}}
	pending := s.PendingTurn()
	if pending.CanRetryText {
		t.Fatal("reference-only input must have no plain retry action")
	}
	opts := RetryOptions{PendingTurnID: pending.PendingTurnID, StripAttachments: true}
	if err := s.Retry(ctx, opts, nil); !errors.Is(err, ErrEmptyInput) || fb.count() != 0 {
		t.Fatal(err)
	}
}

// region P4.3 dispatch ------------------------------------------------------

// TestP43CancelReservationAndHandoff fences popped requests after cancel and resumption.
// TestP43CancelReservationAndHandoff 隔离取消后迟到的出队请求与新的执行代次。
func TestP43CancelReservationAndHandoff(t *testing.T) {
	_, s := newIntegritySession(t, &fakeStreamBackend{})
	ctx := context.Background()
	run, _, err := s.Admit(ctx, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	first := SendRequest{Text: "a", ClientMessageID: "a"}
	if _, q, err := s.Admit(ctx, &first, false); err != nil || !q {
		t.Fatal(q, err)
	}
	if err = s.Send(run, SendRequest{Text: "start"}, nil); err != nil {
		t.Fatal(err)
	}
	pending, _, ok := s.NextDispatch(run)
	if !ok {
		t.Fatal("missing handoff")
	}
	if ids := s.Cancel("a"); len(ids) != 1 || ids[0] != "a" {
		t.Fatal(ids)
	}
	if ids := s.Cancel("a"); len(ids) != 0 {
		t.Fatal("double return", ids)
	}
	s.NextDispatch(run)
	newRun, _, err := s.Admit(ctx, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SendPendingSteer(run, pending, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = s.Send(newRun, SendRequest{Text: "new"}, nil); err != nil {
		t.Fatal(err)
	}
	s.NextDispatch(newRun)
	s.mu.Lock()
	s.progress = &CompactProgress{Phase: "paused"}
	s.pendingSteers = append(s.pendingSteers, queuedSteer{req: SendRequest{Text: "held"}})
	s.mu.Unlock()
	if _, _, ok = s.NextDispatch(ctx); ok {
		t.Fatal("paused FIFO drained")
	}
	if _, _, err = s.Admit(ctx, nil, false); !errors.Is(err, ErrSessionBusy) {
		t.Fatal(err)
	}
	resume, _, err := s.Admit(ctx, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	s.NextDispatch(resume)
	s.DiscardPendingSteers()
}

//endregion

// unitRunner isolates the one-step session adapter from its higher layer in white-box tests.
// unitRunner 在白盒测试中隔离上层循环，仅运行会话适配器的一步。
type unitRunner struct{}

// Run uses the real provider and persistence hooks supplied to a single test step.
// Run 在单步测试中使用真实的模型与持久化回调。
func (unitRunner) Run(ctx context.Context, r *TurnRun) error {
	meter, finish := r.Host.Meter(r.Request.ModelID, "step", r.Observe)
	e := r.Stream(ctx, r.Request, meter)
	if err := finish(); err != nil {
		return err
	}
	if e != nil {
		r.AllowResume = true
		return e
	}
	parts := r.Take()
	if len(parts) == 0 {
		parts = []provider.Part{{Kind: provider.PartText}}
	}
	return r.Record(ctx, []provider.Message{{Role: provider.RoleAssistant, Parts: parts}})
}

// NewStore binds the real storage ports for exactly one admitted turn.
// NewStore 对当前获准回合绑定独立存储端口。
func (unitRunner) NewStore(r *TurnRun) StepStore {
	return router.NewStorage(r.Turn, r.Host.Capsule(), r.Host.Pool())
}
