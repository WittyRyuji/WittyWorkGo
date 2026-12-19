/*
    WITTYCODE APPLICATION

	Consolidated white-box unit tests for Layer 1 package core/capsule

    File    : core/capsule/capsule_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:20
	Note	: Verifies 8MB/90%/15.9MB/16MB shard rules, 4MB tool cap, receipt-preserving prune, 3-turn window, compact, FTS5 history search, and rebuild.
*/

package capsule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"wittycode/core"
	"wittycode/core/provider"
)

// region Helpers -----------------------------------------------------------

// newTestCapsule opens an isolated Capsule inside t.TempDir() with optional threshold overrides.
// newTestCapsule 在 t.TempDir() 内创建隔离的测试 Capsule，支持覆盖分片与窗口阈值以便快速边界测试。
func newTestCapsule(t *testing.T, override func(*Config)) (*Capsule, *core.DataLocal, core.SessionID) {
	t.Helper()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatalf("EnsureBaseDirs: %v", err)
	}
	sid, err := core.NewSessionID()
	if err != nil {
		t.Fatalf("NewSessionID: %v", err)
	}
	cfg := Config{Local: dl, SessionID: sid}
	if override != nil {
		override(&cfg)
	}
	capInst, err := New(cfg)
	if err != nil {
		t.Fatalf("capsule.New: %v", err)
	}
	t.Cleanup(func() { _ = capInst.Close() })
	return capInst, dl, sid
}

// makeTurn builds a simple user+assistant TurnRecord for tests.
// makeTurn 构造单轮用户与助手对话测试数据。
func makeTurn(seq uint32, userText, assistantText, model string) TurnRecord {
	return TurnRecord{
		TurnSeq: seq,
		ModelID: model,
		Effort:  provider.EffortHigh,
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: userText}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: assistantText}}},
		},
		Usage: &provider.Usage{InputTokens: 100, OutputTokens: 50},
	}
}

//endregion -----------------------------------------------------------------
// region Shard Rolling, Gates, 4MB Tool Cap & Receipt-Preserving Prune -----

// TestShardRollingHardCapAndReadGate verifies 90% post-write roll, 15.9MB pre-write guard, hard cap, and 16MB read gate.
// TestShardRollingHardCapAndReadGate 验证 90% 写后滚卷、硬上限写前防溢、超限拒写及读取闸门拦截。
func TestShardRollingHardCapAndReadGate(t *testing.T) {
	capInst, dl, sid := newTestCapsule(t, func(cfg *Config) {
		cfg.TargetShardBytes = 1400
		cfg.RollThresholdBytes = 1260
		cfg.HardShardCapBytes = 2400
		cfg.MaxReadBytes = 2500
	})

	ctx := context.Background()
	payload500 := strings.Repeat("a", 500)

	// Record 1 (~920 bytes) lands in shard 0 without rolling yet.
	ptr1, rolled1, err := capInst.AppendTurn(ctx, makeTurn(1, payload500, "ok-1", "gpt-5.4"))
	if err != nil {
		t.Fatalf("AppendTurn 1: %v", err)
	}
	if ptr1.ShardNo != 0 || rolled1 {
		t.Fatalf("turn 1 = (shard=%d, rolled=%t), want (0, false)", ptr1.ShardNo, rolled1)
	}

	// Record 2 (~920 bytes) fits under 2400 hard cap on shard 0, pushes total >= 1260 -> finishes intact on shard 0 then rolls to shard 1.
	ptr2, rolled2, err := capInst.AppendTurn(ctx, makeTurn(2, payload500, "ok-2", "gpt-5.4"))
	if err != nil {
		t.Fatalf("AppendTurn 2: %v", err)
	}
	if ptr2.ShardNo != 0 || !rolled2 {
		t.Fatalf("turn 2 = (shard=%d, rolled=%t), want (0, true)", ptr2.ShardNo, rolled2)
	}

	// Record 3 starts on shard 1.
	ptr3, _, err := capInst.AppendTurn(ctx, makeTurn(3, "short", "ok-3", "gpt-5.4"))
	if err != nil {
		t.Fatalf("AppendTurn 3: %v", err)
	}
	if ptr3.ShardNo != 1 {
		t.Fatalf("turn 3 shard = %d, want 1", ptr3.ShardNo)
	}

	// Verify both context.0000.jsonl and context.0001.jsonl exist on disk.
	for _, n := range []uint32{0, 1} {
		p, _ := dl.SessionContextShard(sid, n)
		if _, statErr := os.Stat(p); statErr != nil {
			t.Fatalf("expected shard %d at %s: %v", n, p, statErr)
		}
	}

	// Single record exceeding HardShardCapBytes (2400) is rejected cleanly.
	_, _, err = capInst.AppendTurn(ctx, makeTurn(4, strings.Repeat("x", 3000), "no", "gpt-5.4"))
	if !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("oversized record err = %v, want ErrRecordTooLarge", err)
	}

	// O(1) ReadRecordAt succeeds for valid pointer and rejects pointers above MaxReadBytes gate.
	rec2, err := capInst.ReadRecordAt(ptr2)
	if err != nil || rec2.Turn == nil || rec2.Turn.TurnSeq != 2 {
		t.Fatalf("ReadRecordAt(ptr2) = (%+v, %v)", rec2, err)
	}
	if _, err := capInst.ReadRecordAt(ShardPointer{ShardNo: 0, ByteOffset: 0, ByteLen: 2501}); !errors.Is(err, ErrReadGateExceeded) {
		t.Fatalf("read gate err = %v, want ErrReadGateExceeded", err)
	}
}

// TestToolOutputCapAndReceiptPreservingPrune verifies 4MB UTF-8-safe truncation and receipt preservation across pruning.
// TestToolOutputCapAndReceiptPreservingPrune 验证工具输出 UTF-8 安全截断以及裁剪正文后最小回执和指针完整保留。
func TestToolOutputCapAndReceiptPreservingPrune(t *testing.T) {
	capInst, _, _ := newTestCapsule(t, func(cfg *Config) {
		cfg.MaxToolOutputBytes = 4096
	})
	ctx := context.Background()

	// Oversized UTF-8 output (Chinese + ASCII) gets truncated cleanly under 4096 bytes with [truncated] marker.
	huge := "HEAD_EVIDENCE " + strings.Repeat("中文日志输出行\n", 1000) + "TAIL_EVIDENCE"
	receipt1, _, err := capInst.StoreToolOutput(ctx, 1, "call_1", "run_shell", 0, true, huge)
	if err != nil {
		t.Fatalf("StoreToolOutput 1: %v", err)
	}
	if !receipt1.Truncated || !receipt1.OK || receipt1.StatusCode != 0 {
		t.Fatalf("unexpected receipt1: %+v", receipt1)
	}
	recBefore, err := capInst.ReadRecordAt(receipt1.Pointer)
	if err != nil || recBefore.ToolOutput == nil {
		t.Fatalf("ReadRecordAt tool output: %v", err)
	}
	if len(recBefore.ToolOutput.Body) > 4096 || !strings.Contains(recBefore.ToolOutput.Body, "[truncated ") {
		t.Fatalf("truncated body len=%d missing marker", len(recBefore.ToolOutput.Body))
	}

	// Add 3 turns so turn 1 falls outside keepRecentTurns=1, plus a recent tool output on turn 3.
	for i := uint32(1); i <= 3; i++ {
		if _, _, err := capInst.AppendTurn(ctx, makeTurn(i, fmt.Sprintf("q%d", i), fmt.Sprintf("a%d", i), "gemini-4-neon")); err != nil {
			t.Fatalf("AppendTurn %d: %v", i, err)
		}
	}
	receipt3, _, err := capInst.StoreToolOutput(ctx, 3, "call_3", "read_file", 0, true, strings.Repeat("recent ", 200))
	if err != nil {
		t.Fatalf("StoreToolOutput 3: %v", err)
	}

	stats, err := capInst.PruneToolOutputs(ctx, 1)
	if err != nil {
		t.Fatalf("PruneToolOutputs: %v", err)
	}
	if stats.PrunedRecords != 1 || stats.BytesSaved <= 0 {
		t.Fatalf("prune stats = %+v, want 1 pruned record and saved bytes > 0", stats)
	}

	// Refreshed pointer in DB still reads turn 1's tool record with Body stripped but Summary/Status/CallID intact!
	hits, err := capInst.idx.searchFTS("run_shell", 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("searchFTS run_shell after prune: (%+v, %v)", hits, err)
	}
	prunedRec, err := capInst.ReadRecordAt(hits[0].ptr)
	if err != nil || prunedRec.ToolOutput == nil {
		t.Fatalf("ReadRecordAt pruned record: %v", err)
	}
	if !prunedRec.ToolOutput.Pruned || prunedRec.ToolOutput.Body != "" {
		t.Fatalf("expected pruned empty body, got pruned=%t len=%d", prunedRec.ToolOutput.Pruned, len(prunedRec.ToolOutput.Body))
	}
	if prunedRec.ToolOutput.CallID != "call_1" || prunedRec.ToolOutput.Summary != receipt1.Summary || !prunedRec.ToolOutput.OK {
		t.Fatalf("minimal receipt lost after prune: %+v", prunedRec.ToolOutput)
	}

	// Recent turn 3 tool output remained unpruned.
	recentHits, err := capInst.idx.searchFTS("read_file", 5)
	if err != nil || len(recentHits) == 0 {
		t.Fatalf("searchFTS read_file: (%+v, %v)", recentHits, err)
	}
	recentRec, err := capInst.ReadRecordAt(recentHits[0].ptr)
	if err != nil || recentRec.ToolOutput == nil || recentRec.ToolOutput.Pruned || recentRec.ToolOutput.Body == "" {
		t.Fatalf("expected recent tool output preserved (receipt3=%+v), got %+v", receipt3, recentRec.ToolOutput)
	}
}

//endregion -----------------------------------------------------------------
// region 3-Turn Instant Window, Pagination & RebuildIndex ------------------

// TestWindowPaginationAndIndexRebuild verifies 3-turn current_window.jsonl, lazy paging, and full DB recovery.
// TestWindowPaginationAndIndexRebuild 验证 3 轮秒开窗口、向上 3 轮懒加载翻页以及索引库损坏后全量重建。
func TestWindowPaginationAndIndexRebuild(t *testing.T) {
	capInst, dl, sid := newTestCapsule(t, nil)
	ctx := context.Background()

	for i := uint32(1); i <= 7; i++ {
		if _, _, err := capInst.AppendTurn(ctx, makeTurn(i, fmt.Sprintf("user turn %d", i), fmt.Sprintf("reply turn %d", i), "gpt-5.4")); err != nil {
			t.Fatalf("AppendTurn %d: %v", i, err)
		}
	}

	// 1. Instant window returns turns 5, 6, 7 with HasMore=true.
	win, err := capInst.LoadWindow()
	if err != nil {
		t.Fatalf("LoadWindow: %v", err)
	}
	if len(win.Turns) != 3 || win.Turns[0].TurnSeq != 5 || win.Turns[2].TurnSeq != 7 || !win.HasMore || win.OldestTurnSeq != 5 {
		t.Fatalf("LoadWindow = %+v, want turns [5,6,7] HasMore=true", win)
	}

	// 2. First backward page returns turns 2, 3, 4 with HasMore=true.
	page1, err := capInst.LoadPageBefore(win.OldestTurnSeq, 3)
	if err != nil {
		t.Fatalf("LoadPageBefore(5): %v", err)
	}
	if len(page1.Turns) != 3 || page1.Turns[0].TurnSeq != 2 || page1.Turns[2].TurnSeq != 4 || !page1.HasMore {
		t.Fatalf("page1 = %+v, want turns [2,3,4] HasMore=true", page1)
	}

	// 3. Final backward page returns turn 1 with HasMore=false.
	page2, err := capInst.LoadPageBefore(page1.OldestTurnSeq, 3)
	if err != nil {
		t.Fatalf("LoadPageBefore(2): %v", err)
	}
	if len(page2.Turns) != 1 || page2.Turns[0].TurnSeq != 1 || page2.HasMore {
		t.Fatalf("page2 = %+v, want turn [1] HasMore=false", page2)
	}

	// 4. Close, delete session_self.db and current_window.jsonl, reopen, and RebuildIndex cleanly.
	if err := capInst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	dbPath, _ := dl.SessionSelfDB(sid)
	winPath, _ := dl.SessionCurrentWindow(sid)
	_ = os.Remove(dbPath)
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	_ = os.Remove(winPath)

	reopened, err := New(Config{Local: dl, SessionID: sid})
	if err != nil {
		t.Fatalf("reopen capsule: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	rebuilt, err := reopened.RebuildIndex(ctx)
	if err != nil || rebuilt != 7 {
		t.Fatalf("RebuildIndex = (%d, %v), want (7, nil)", rebuilt, err)
	}
	hdr, err := reopened.Header()
	if err != nil || hdr.TurnCount != 7 || hdr.LastTurnSeq != 7 {
		t.Fatalf("rebuilt header = %+v", hdr)
	}
	winAfter, err := reopened.LoadWindow()
	if err != nil || len(winAfter.Turns) != 3 || winAfter.Turns[2].TurnSeq != 7 {
		t.Fatalf("rebuilt LoadWindow = (%+v, %v)", winAfter, err)
	}
}

//endregion -----------------------------------------------------------------
// region Masking, Compaction & Budget-Gated FTS5 History Search ------------

// TestMaskCompactAndFTS5HistorySearch verifies tool masking, normal-quality compaction, and Chinese/English history search with budgets.
// TestMaskCompactAndFTS5HistorySearch 验证旧工具掩码、正常质量压缩提交以及中英文 FTS5 trigram/短词预算受控历史检索。
func TestMaskCompactAndFTS5HistorySearch(t *testing.T) {
	capInst, _, _ := newTestCapsule(t, nil)
	ctx := context.Background()

	// Seed 4 turns including a bulky tool output in turn 1 and Chinese + English unique tokens.
	t1 := TurnRecord{
		TurnSeq: 1,
		ModelID: "gpt-5.4",
		Effort:  provider.EffortHigh,
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "请记住我们的暗号是 紫鸢尾架构，以及密钥轮换策略。"}}},
			{Role: provider.RoleTool, Parts: []provider.Part{{
				Kind: provider.PartToolResult,
				ToolResult: &provider.ToolResult{
					CallID: "c1",
					Name:   "grep",
					Output: strings.Repeat("verbose tool output line for masking test\n", 120),
				},
			}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "已记录紫鸢尾架构与密钥策略。"}}},
		},
	}
	if _, _, err := capInst.AppendTurn(ctx, t1); err != nil {
		t.Fatalf("AppendTurn 1: %v", err)
	}
	for i := uint32(2); i <= 4; i++ {
		if _, _, err := capInst.AppendTurn(ctx, makeTurn(i, fmt.Sprintf("follow up question %d about pgvector schema", i), fmt.Sprintf("answer %d ok", i), "gpt-5.4")); err != nil {
			t.Fatalf("AppendTurn %d: %v", i, err)
		}
	}

	// 1. MaskOldToolResults folds turn 1's bulky tool output while keeping recent turns intact.
	maskRes, err := capInst.MaskOldToolResults(MaskConfig{KeepRecentMessages: 4, MinMaskTokens: 50})
	if err != nil {
		t.Fatalf("MaskOldToolResults: %v", err)
	}
	if maskRes.MaskedCount != 1 || maskRes.SavedTokens <= 0 {
		t.Fatalf("MaskOldToolResults = %+v, want 1 masked", maskRes)
	}

	// 2. Compact calls Summarizer preserving requested normal-quality effort (never forcing EffortOff).
	var gotEffort provider.Effort
	compRes, err := capInst.Compact(ctx, CompactRequest{
		ModelID:            "gemini-4-neon",
		Effort:             provider.EffortHigh,
		KeepRecentMessages: 2,
		TargetTokens:       500,
	}, SummarizerFunc(func(_ context.Context, req SummarizeRequest) (string, error) {
		gotEffort = req.Effort
		return "Summary: user set codename and discussed pgvector schema.", nil
	}))
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if !compRes.Compacted || gotEffort != provider.EffortHigh || compRes.TokensAfter >= compRes.TokensBefore {
		t.Fatalf("Compact = %+v (effort=%q)", compRes, gotEffort)
	}
	activeMsgs, err := capInst.Messages()
	if err != nil || len(activeMsgs) != 3 || !strings.Contains(activeMsgs[0].Parts[0].Text, "[compacted_context]") {
		t.Fatalf("unexpected active messages after compact: len=%d err=%v", len(activeMsgs), err)
	}

	// 3. FTS5 trigram history search finds Chinese (>=3 runes) AND short 2-char Chinese ("暗号") AND deduplicates delivered seqs.
	delivered := make(map[uint64]struct{})
	recZH, err := capInst.SearchHistory(ctx, HistoryQuery{
		Query:         "紫鸢尾架构",
		BudgetTokens:  1000,
		DeliveredSeqs: delivered,
	})
	if err != nil || len(recZH.Excerpts) == 0 || !strings.Contains(recZH.Excerpts[0].Text, "紫鸢尾架构") {
		t.Fatalf("SearchHistory trigram Chinese = (%+v, %v)", recZH, err)
	}

	// Re-querying with the same DeliveredSeqs returns 0 duplicate excerpts.
	recDup, err := capInst.SearchHistory(ctx, HistoryQuery{
		Query:         "紫鸢尾架构",
		BudgetTokens:  1000,
		DeliveredSeqs: delivered,
	})
	if err != nil || len(recDup.Excerpts) != 0 {
		t.Fatalf("SearchHistory duplicate should skip delivered seqs, got %+v", recDup)
	}

	// Short 2-char Chinese fallback works cleanly.
	recShort, err := capInst.SearchHistory(ctx, HistoryQuery{
		Query:        "暗号",
		BudgetTokens: 1000,
	})
	if err != nil || len(recShort.Excerpts) == 0 || !strings.Contains(recShort.Excerpts[0].Text, "暗号") {
		t.Fatalf("SearchHistory 2-char Chinese = (%+v, %v)", recShort, err)
	}

	// Tight budget stops delivery cleanly and marks BudgetExhausted=true.
	recTight, err := capInst.SearchHistory(ctx, HistoryQuery{
		Query:        "pgvector",
		BudgetTokens: 1,
	})
	if err != nil || !recTight.BudgetExhausted || len(recTight.Excerpts) != 0 {
		t.Fatalf("SearchHistory tight budget = (%+v, %v), want BudgetExhausted=true", recTight, err)
	}
}

// TestRepairShardTailPreservesMidFileHistory verifies P2-4: only a trailing corrupt/incomplete JSONL line is truncated,
// whereas a mid-file corrupt line followed by valid records never truncates subsequent history.
// TestRepairShardTailPreservesMidFileHistory 验证 P2-4 分片尾修复：仅截断末尾残缺坏行，中间坏行绝不误删后方正常历史。
func TestRepairShardTailPreservesMidFileHistory(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name              string
		corruptMidFile    bool
		appendTrailingBad bool
		wantTailPresent   bool
		wantSecondIntact  bool
	}{
		{
			name:              "trailing_incomplete_line_truncated",
			corruptMidFile:    false,
			appendTrailingBad: true,
			wantTailPresent:   false,
			wantSecondIntact:  true,
		},
		{
			name:              "mid_file_corrupt_line_preserves_subsequent_records",
			corruptMidFile:    true,
			appendTrailingBad: false,
			wantTailPresent:   false,
			wantSecondIntact:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dl, err := core.NewDataLocal(t.TempDir())
			if err != nil {
				t.Fatalf("NewDataLocal: %v", err)
			}
			if err := dl.EnsureBaseDirs(); err != nil {
				t.Fatalf("EnsureBaseDirs: %v", err)
			}
			sid, err := core.NewSessionID()
			if err != nil {
				t.Fatalf("NewSessionID: %v", err)
			}
			capInst, err := New(Config{Local: dl, SessionID: sid})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			_, _, err = capInst.AppendTurn(ctx, TurnRecord{
				TurnSeq: 1,
				Status:  "completed",
				Messages: []provider.Message{
					{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "first-turn-alpha"}}},
					{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "first-reply-alpha"}}},
				},
			})
			if err != nil {
				t.Fatalf("AppendTurn 1: %v", err)
			}
			_, _, err = capInst.AppendTurn(ctx, TurnRecord{
				TurnSeq: 2,
				Status:  "completed",
				Messages: []provider.Message{
					{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "second-turn-beta"}}},
					{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "second-reply-beta"}}},
				},
			})
			if err != nil {
				t.Fatalf("AppendTurn 2: %v", err)
			}
			if err := capInst.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			shardPath, err := dl.SessionContextShard(sid, 0)
			if err != nil {
				t.Fatalf("SessionContextShard: %v", err)
			}
			origRaw, err := os.ReadFile(shardPath)
			if err != nil {
				t.Fatalf("read shard: %v", err)
			}

			if tc.corruptMidFile {
				lines := strings.Split(strings.TrimSuffix(string(origRaw), "\n"), "\n")
				if len(lines) < 2 {
					t.Fatalf("expected >=2 lines in shard, got %d", len(lines))
				}
				injected := lines[0] + "\n{\"corrupt_mid_line_broken\n" + strings.Join(lines[1:], "\n") + "\n"
				if err := os.WriteFile(shardPath, []byte(injected), 0o600); err != nil {
					t.Fatalf("inject mid corrupt line: %v", err)
				}
			}
			if tc.appendTrailingBad {
				f, err := os.OpenFile(shardPath, os.O_WRONLY|os.O_APPEND, 0o600)
				if err != nil {
					t.Fatalf("open shard append: %v", err)
				}
				_, _ = f.WriteString(`{"seq":999,"truncated_tail_json`)
				_ = f.Close()
			}

			reopened, err := New(Config{Local: dl, SessionID: sid})
			if err != nil {
				t.Fatalf("Reopen after shard mutation: %v", err)
			}
			defer func() { _ = reopened.Close() }()

			afterRaw, err := os.ReadFile(shardPath)
			if err != nil {
				t.Fatalf("read shard after repair: %v", err)
			}
			afterText := string(afterRaw)
			if tc.appendTrailingBad && strings.Contains(afterText, "truncated_tail_json") != tc.wantTailPresent {
				t.Fatalf("trailing corrupt tail should be truncated, got:\n%s", afterText)
			}
			if tc.wantSecondIntact && !strings.Contains(afterText, "second-reply-beta") {
				t.Fatalf("second valid record was lost during repair! shard content:\n%s", afterText)
			}
			if !strings.Contains(afterText, "first-reply-alpha") {
				t.Fatalf("first valid record was lost during repair!")
			}
		})
	}
}

// TestSessionJSONSplitAndLosslessIndexRebuild verifies session.json stores clean session metadata,
// session_self.db stores only disposable context indexing tables (no session_header),
// deleting session_self.db rebuilds losslessly, and legacy session_header rows migrate transparently once.
// TestSessionJSONSplitAndLosslessIndexRebuild 验证 session.json 独占会话基本信息、session_self.db 仅作可抛弃上下文索引、删库无损重建以及旧版平滑迁移。
func TestSessionJSONSplitAndLosslessIndexRebuild(t *testing.T) {
	ctx := context.Background()
	cap, dl, sid := newTestCapsule(t, nil)

	if err := cap.UpdateHeader(func(h *SessionHeader) {
		h.Title = "Split Architecture Check"
		h.ModelID = "Fusion"
		h.Effort = provider.EffortHigh
		h.PermissionMode = "full"
		h.Pinned = true
		h.UsageLedgerJSON = `{"totalInput":1200,"totalOutput":300,"byModel":{"acp:antigravity:gemini-4-carbon":{"input":1200,"output":300}}}`
	}); err != nil {
		t.Fatalf("UpdateHeader: %v", err)
	}
	if err := cap.TouchOpened(); err != nil {
		t.Fatalf("TouchOpened: %v", err)
	}
	if _, _, err := cap.AppendTurn(ctx, TurnRecord{
		ModelID: "acp:antigravity:gemini-4-carbon",
		Effort:  provider.EffortHigh,
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "needle-rebuild-query"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "answer-preserved"}}},
		},
	}); err != nil {
		t.Fatalf("AppendTurn: %v", err)
	}
	if err := cap.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 1. Verify session.json is clean human-readable JSON without shard plumbing fields.
	metaPath, err := dl.SessionMetaFile(sid)
	if err != nil {
		t.Fatalf("SessionMetaFile: %v", err)
	}
	rawMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("read session.json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawMeta, &parsed); err != nil {
		t.Fatalf("unmarshal session.json: %v", err)
	}
	if parsed["modelId"] != "Fusion" || parsed["permissionMode"] != "full" || parsed["title"] != "Split Architecture Check" {
		t.Fatalf("unexpected session.json basic fields: %v", parsed)
	}
	if _, leaked := parsed["activeShard"]; leaked {
		t.Fatalf("session.json must not contain internal shard cursor activeShard")
	}
	if _, ok := parsed["usage"].(map[string]any); !ok {
		t.Fatalf("expected structured nested usage object in session.json, got %T", parsed["usage"])
	}

	// 2. Verify session_self.db has NO legacy session_header table.
	dbPath, _ := dl.SessionSelfDB(sid)
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if hasLegacySessionHeaderTable(rawDB) {
		_ = rawDB.Close()
		t.Fatalf("new session_self.db must not contain legacy session_header table")
	}
	_ = rawDB.Close()

	// 3. Delete session_self.db completely and reopen: Capsule MUST auto-rebuild records & FTS5 while keeping session.json 100% intact.
	_ = os.Remove(dbPath)
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	reopened, err := New(Config{Local: dl, SessionID: sid})
	if err != nil {
		t.Fatalf("reopen after deleting session_self.db: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	hdr, err := reopened.Header()
	if err != nil {
		t.Fatalf("Header after db delete: %v", err)
	}
	if hdr.ModelID != "Fusion" || hdr.PermissionMode != "full" || !hdr.Pinned || hdr.TurnCount != 1 || hdr.LastTurnSeq != 1 {
		t.Fatalf("rebuilt header lost metadata or cursors: %+v", hdr)
	}
	res, err := reopened.SearchHistory(ctx, HistoryQuery{Query: "needle-rebuild-query", MaxHits: 3})
	if err != nil || len(res.Excerpts) == 0 {
		t.Fatalf("FTS5 search after session_self.db deletion failed: (%+v, %v)", res, err)
	}

	// 4. Verify transparent one-shot migration of a legacy session_self.db (with session_header and no session.json).
	legSID, _ := core.NewSessionID()
	legDir, _ := dl.SessionDir(legSID)
	if err := os.MkdirAll(legDir, 0o700); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	legDBPath, _ := dl.SessionSelfDB(legSID)
	legDB, err := sql.Open("sqlite", legDBPath)
	if err != nil {
		t.Fatalf("create legacy db: %v", err)
	}
	_, err = legDB.Exec(`
		CREATE TABLE session_header (
			sid TEXT PRIMARY KEY, title TEXT, wid TEXT, pid TEXT, meta_id TEXT, model_id TEXT, effort TEXT,
			turn_count BIGINT, pinned BOOLEAN, archived BOOLEAN, revision BIGINT, active_shard BIGINT,
			last_turn_seq BIGINT, compaction_upto BIGINT, usage_ledger_json TEXT, created_at BIGINT, updated_at BIGINT, deleted_at BIGINT
		);
		INSERT INTO session_header VALUES (?, 'Legacy Title', '', '', '', 'Fusion', 'high', 3, 1, 0, 5, 1, 3, 0, '{"totalInput":500}', 100, 200, 0);
	`, string(legSID))
	_ = legDB.Close()
	if err != nil {
		t.Fatalf("seed legacy session_header: %v", err)
	}
	migrated, err := New(Config{Local: dl, SessionID: legSID})
	if err != nil {
		t.Fatalf("open legacy session for migration: %v", err)
	}
	defer func() { _ = migrated.Close() }()
	mHdr, err := migrated.Header()
	if err != nil || mHdr.Title != "Legacy Title" || mHdr.ModelID != "Fusion" || mHdr.TurnCount != 3 || mHdr.ActiveShard != 1 || !mHdr.Pinned {
		t.Fatalf("migrated legacy header = (%+v, %v)", mHdr, err)
	}
	legMetaPath, _ := dl.SessionMetaFile(legSID)
	if _, statErr := os.Stat(legMetaPath); statErr != nil {
		t.Fatalf("expected session.json generated during legacy migration: %v", statErr)
	}
}

// TestReadToolReceiptSurvivesPruneOffsetShift verifies ToolReceipt.RecordSeq resolves live shard offsets even after PruneToolOutputs shrinks earlier records in the same shard.
// TestReadToolReceiptSurvivesPruneOffsetShift 验证分片裁剪导致物理偏移前移后，通过不可变逻辑主键 RecordSeq 仍能精确读取后续工具输出记录。
func TestReadToolReceiptSurvivesPruneOffsetShift(t *testing.T) {
	ctx := context.Background()
	cap, _, _ := newTestCapsule(t, nil)

	// Turn 1: bulky tool output that will be pruned.
	bulky := strings.Repeat("OLD-BODY-LINE\n", 400)
	receipt1, _, err := cap.StoreToolOutput(ctx, 1, "call-old", "shell", 0, true, bulky)
	if err != nil || receipt1.RecordSeq == 0 {
		t.Fatalf("StoreToolOutput 1 = (%+v, %v)", receipt1, err)
	}
	if _, _, err := cap.AppendTurn(ctx, TurnRecord{
		TurnSeq: 1,
		ModelID: "gpt:gpt-5",
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 1"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "ok 1"}}},
		},
	}); err != nil {
		t.Fatalf("AppendTurn 1: %v", err)
	}

	// Turn 2 & Turn 3: later tool output in the SAME shard whose physical byte offset will shift downward once Turn 1 is pruned.
	recentBody := "RECENT-TOOL-OUTPUT-PRESERVED-EXACTLY"
	receipt2, _, err := cap.StoreToolOutput(ctx, 3, "call-new", "read_file", 0, true, recentBody)
	if err != nil || receipt2.RecordSeq == 0 {
		t.Fatalf("StoreToolOutput 2 = (%+v, %v)", receipt2, err)
	}
	if _, _, err := cap.AppendTurn(ctx, TurnRecord{
		TurnSeq: 3,
		ModelID: "gpt:gpt-5",
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 3"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "ok 3"}}},
		},
	}); err != nil {
		t.Fatalf("AppendTurn 3: %v", err)
	}

	stats, err := cap.PruneToolOutputs(ctx, 1)
	if err != nil || stats.PrunedRecords != 1 || stats.BytesSaved <= 0 {
		t.Fatalf("PruneToolOutputs = (%+v, %v)", stats, err)
	}
	// Stale physical receipt2.Pointer now points past/off the shifted record, while ReadToolReceipt uses RecordSeq -> fresh DB offset.
	rec2, err := cap.ReadToolReceipt(receipt2)
	if err != nil {
		t.Fatalf("ReadToolReceipt(receipt2) after prune failed: %v", err)
	}
	if rec2.ToolOutput == nil || rec2.ToolOutput.Body != recentBody {
		t.Fatalf("ReadToolReceipt(receipt2) body = %+v, want %q", rec2.ToolOutput, recentBody)
	}
	rec1, err := cap.ReadToolReceipt(receipt1)
	if err != nil || rec1.ToolOutput == nil || !rec1.ToolOutput.Pruned || rec1.ToolOutput.Summary == "" {
		t.Fatalf("ReadToolReceipt(receipt1) after prune = (%+v, %v)", rec1.ToolOutput, err)
	}
}

// TestEmptySelfDBTriggersAutoRebuild verifies a zero-byte or freshly empty session_self.db triggers RebuildIndex when session.json reports TurnCount > 0 so TurnSeq never resets to 1.
// TestEmptySelfDBTriggersAutoRebuild 验证 session_self.db 为空文件但 session.json 已有历史回合时，自动触发索引重建防止 TurnSeq 归零撞号。
func TestEmptySelfDBTriggersAutoRebuild(t *testing.T) {
	ctx := context.Background()
	cap, dl, sid := newTestCapsule(t, nil)
	if _, _, err := cap.AppendTurn(ctx, TurnRecord{
		ModelID: "gpt:gpt-5",
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn one"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "reply one"}}},
		},
	}); err != nil {
		t.Fatalf("AppendTurn 1: %v", err)
	}
	if err := cap.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dbPath, _ := dl.SessionSelfDB(sid)
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatalf("truncate session_self.db: %v", err)
	}

	reopened, err := New(Config{Local: dl, SessionID: sid})
	if err != nil {
		t.Fatalf("New after 0-byte db: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	hdr, err := reopened.Header()
	if err != nil || hdr.LastTurnSeq != 1 || hdr.TurnCount != 1 {
		t.Fatalf("expected rebuilt LastTurnSeq=1 TurnCount=1, got hdr=%+v err=%v", hdr, err)
	}
	if _, _, err := reopened.AppendTurn(ctx, TurnRecord{
		ModelID: "gpt:gpt-5",
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn two"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "reply two"}}},
		},
	}); err != nil {
		t.Fatalf("AppendTurn 2: %v", err)
	}
	hdr2, err := reopened.Header()
	if err != nil || hdr2.LastTurnSeq != 2 || hdr2.TurnCount != 2 {
		t.Fatalf("expected next LastTurnSeq=2 TurnCount=2 (no collision at 1), got hdr=%+v err=%v", hdr2, err)
	}
}

//endregion -----------------------------------------------------------------
