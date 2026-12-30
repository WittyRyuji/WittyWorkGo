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
	"path/filepath"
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

	// 1. A legacy low threshold must not override the single-result 4096 token limit.
	maskRes, err := capInst.MaskOldToolResults(MaskConfig{KeepRecentMessages: 4, MinMaskTokens: 50})
	if err != nil {
		t.Fatalf("MaskOldToolResults: %v", err)
	}
	if maskRes.MaskedCount != 0 || maskRes.SavedTokens != 0 {
		t.Fatalf("under 4096 must remain intact, even with a legacy low threshold: %+v", maskRes)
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
	if _, _, err := cap.AppendSwitch(ctx, SwitchRecord{
		FromModel:           "api:m1",
		ToModel:             "acp:antigravity:gemini-4-carbon",
		ToEffort:            provider.EffortMedium,
		PreserveHeaderModel: true,
	}); err != nil {
		t.Fatal(err)
	}
	if h, err := cap.Header(); err != nil || h.ModelID != "Fusion" || h.Effort != provider.EffortHigh {
		t.Fatal("switch replaced the display selection", h, err)
	}
	if _, _, err := cap.AppendTurn(ctx, TurnRecord{
		ModelID:             "acp:antigravity:gemini-4-carbon",
		PreserveHeaderModel: true,
		Effort:              provider.EffortLow,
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
	if parsed["modelId"] != "Fusion" || parsed["effort"] != "high" ||
		parsed["permissionMode"] != "full" || parsed["title"] != "Split Architecture Check" {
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
	if hdr.ModelID != "Fusion" || hdr.Effort != provider.EffortHigh || hdr.PermissionMode != "full" || !hdr.Pinned || hdr.TurnCount != 1 || hdr.LastTurnSeq != 1 {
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

// TestBuildActiveContextAndFoldCompletedToolOutputs verifies hot/cold separation:
// full ACP tool traces stay intact in cold shards & current_window.jsonl while current_context.jsonl stays lean and heals legacy bloat.
// TestBuildActiveContextAndFoldCompletedToolOutputs 验证冷热分离：冷分片与 UI 渲染窗口保留完整工具详情，current_context.jsonl 保持轻量不可变且可自愈旧膨胀会话。
func TestBuildActiveContextAndFoldCompletedToolOutputs(t *testing.T) {
	capInst, _, _ := newTestCapsule(t, nil)
	ctx := context.Background()

	var hugeParts []provider.Part
	for i := 0; i < 60; i++ {
		hugeParts = append(hugeParts,
			provider.Part{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{
				ID:        fmt.Sprintf("call-%d", i),
				Name:      "read_file",
				Arguments: fmt.Sprintf(`{"path":"core/file_%d.go","_title":"Read core/file_%d.go"}`, i, i),
				Origin:    "acp",
			}},
			provider.Part{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{
				CallID: fmt.Sprintf("call-%d", i),
				Name:   "read_file",
				Output: strings.Repeat("source code line content\n", 400),
			}},
		)
	}
	conclusion := "Final audit verdict: all invariants verified cleanly."
	hugeParts = append(hugeParts, provider.Part{Kind: provider.PartText, Text: conclusion})

	turnMsgs := []provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "Review entire repo"}}},
		{Role: provider.RoleAssistant, Parts: hugeParts},
	}

	// 1. AppendTurn with ContextMessages keeps current_context.jsonl tiny while preserving full steps in window & shard.
	if _, _, err := capInst.AppendTurn(ctx, TurnRecord{
		TurnSeq:         1,
		ModelID:         "acp:antigravity:gemini-4-carbon",
		Messages:        turnMsgs,
		ContextMessages: BuildActiveContextMessages(turnMsgs),
	}); err != nil {
		t.Fatalf("AppendTurn: %v", err)
	}
	active, err := capInst.Messages()
	if err != nil || len(active) != 2 {
		t.Fatalf("Messages = (len=%d, err=%v), want 2", len(active), err)
	}
	if activeTok := EstimateMessagesTokens(active); activeTok > 1000 {
		t.Fatalf("active context tokens = %d, expected < 1000 after folding 60 ACP tool steps", activeTok)
	}
	var gotText strings.Builder
	for _, p := range active[1].Parts {
		if p.Kind == provider.PartText {
			gotText.WriteString(p.Text)
		}
		if p.Kind == provider.PartToolResult {
			t.Fatalf("completed ACP PartToolResult must not remain raw in current_context.jsonl")
		}
	}
	if !strings.Contains(gotText.String(), conclusion) || !strings.Contains(gotText.String(), "Completed 60 tool step(s)") {
		t.Fatalf("folded active message missing manifest or conclusion: %q", gotText.String())
	}
	win, err := capInst.LoadWindow()
	if err != nil || len(win.Turns) != 1 || len(win.Turns[0].AssistantBlocks) < 60 {
		t.Fatalf("current_window.jsonl must retain full tool blocks for UI inspection, got turns=%d blocks=%d err=%v", len(win.Turns), len(win.Turns[0].AssistantBlocks), err)
	}

	// 2. Simulate a legacy bloated current_context.jsonl and verify FoldCompletedToolOutputs heals it in place with same line count.
	if err := capInst.WriteCurrentContext(turnMsgs); err != nil {
		t.Fatalf("WriteCurrentContext bloated: %v", err)
	}
	foldRes, err := capInst.FoldCompletedToolOutputs()
	if err != nil || foldRes.MaskedCount == 0 || foldRes.SavedTokens < 50_000 {
		t.Fatalf("FoldCompletedToolOutputs = (%+v, %v), expected huge token savings", foldRes, err)
	}
	healed, err := capInst.Messages()
	if err != nil || len(healed) != len(turnMsgs) {
		t.Fatalf("healed message count = %d, want exact %d (preserving ACP KnownMsgCount)", len(healed), len(turnMsgs))
	}

	// 3. Verify P1-B2: Compact aligns splitAt to a RoleUser boundary and never strands an orphan RoleTool message.
	nativeSeq := []provider.Message{
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 1"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "reply 1"}}},
		{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "turn 2"}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: "tc-1", Name: "grep", Arguments: `{}`}}}},
		{Role: provider.RoleTool, Parts: []provider.Part{{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{CallID: "tc-1", Name: "grep", Output: "match"}}}},
		{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "reply 2"}}},
	}
	if err := capInst.WriteCurrentContext(nativeSeq); err != nil {
		t.Fatalf("WriteCurrentContext nativeSeq: %v", err)
	}
	// keep=2 would naively cut at index 4 (RoleTool); Compact must rewind to index 2 (RoleUser "turn 2").
	if _, err := capInst.Compact(ctx, CompactRequest{
		ModelID:            "gpt:gpt-5",
		Effort:             provider.EffortHigh,
		KeepRecentMessages: 2,
		TargetTokens:       500,
	}, SummarizerFunc(func(_ context.Context, _ SummarizeRequest) (string, error) {
		return "Summary of turn 1.", nil
	})); err != nil {
		t.Fatalf("Compact RoleUser alignment: %v", err)
	}
	aligned, err := capInst.Messages()
	if err != nil || len(aligned) != 5 {
		t.Fatalf("aligned messages after Compact = (len=%d, err=%v), want 5 ([compacted_context] + turn 2's 4 msgs)", len(aligned), err)
	}
	if aligned[1].Role != provider.RoleUser {
		t.Fatalf("aligned[1].Role = %q, want RoleUser (must never start recent tail with orphan RoleTool)", aligned[1].Role)
	}
}

func TestTrimWindowPageClampsOversizedToolOutputsPreservesPlanAndShard(t *testing.T) {
	capInst, _, _ := newTestCapsule(t, nil)
	hugeOutput := strings.Repeat("line-of-source-code-0123456789\n", 1500) // ~46 KiB
	planArgs := `{"steps":[{"title":"` + strings.Repeat("a", 8000) + `","status":"done"}]}`

	if _, _, err := capInst.AppendTurn(context.Background(), TurnRecord{
		TurnSeq: 1,
		ModelID: "acp:antigravity:gemini-4-carbon",
		Status:  "completed",
		Messages: []provider.Message{
			{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "inspect repo"}}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{
				{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: "c1", Name: "read_file", Arguments: `{"path":"a.go"}`}},
				{Kind: provider.PartToolResult, ToolResult: &provider.ToolResult{CallID: "c1", Name: "read_file", Output: hugeOutput}},
				{Kind: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: "c2", Name: "update_steps", Arguments: planArgs}},
				{Kind: provider.PartText, Text: "Final concise answer."},
			}},
		},
		CreatedAt: 1700000000,
	}); err != nil {
		t.Fatalf("AppendTurn: %v", err)
	}

	win, err := capInst.LoadWindow()
	if err != nil || len(win.Turns) != 1 {
		t.Fatalf("LoadWindow = (%d, %v), want 1 turn", len(win.Turns), err)
	}
	var gotToolRes, gotPlanArgs, gotFinalText string
	for _, blk := range win.Turns[0].AssistantBlocks {
		switch {
		case blk.Kind == "tool_result" && blk.CallID == "c1":
			gotToolRes = blk.Text
		case blk.Kind == "tool_call" && blk.CallID == "c2":
			gotPlanArgs = blk.Args
		case blk.Kind == "text":
			gotFinalText = blk.Text
		}
	}
	if len(gotToolRes) > MaxWindowToolOutputBytes+160 || !strings.Contains(gotToolRes, "preview truncated") {
		t.Fatalf("tool_result preview not clamped: len=%d", len(gotToolRes))
	}
	if gotPlanArgs != planArgs {
		t.Fatalf("update_steps args truncated prematurely: got len=%d want len=%d", len(gotPlanArgs), len(planArgs))
	}
	if gotFinalText != "Final concise answer." {
		t.Fatalf("assistant final text altered: %q", gotFinalText)
	}

	// Cold shard must remain 100% verbatim.
	exported, err := capInst.ExportTurnsUpTo(0)
	if err != nil || len(exported) != 1 {
		t.Fatalf("ExportTurnsUpTo: (%d, %v)", len(exported), err)
	}
	if exported[0].Messages[1].Parts[1].ToolResult.Output != hugeOutput {
		t.Fatalf("cold shard verbatim tool output was modified")
	}
}

// TestCatchUpCachesAfterCompactAndMidFileCorruptShard verifies P1-7 and P1-8:
// rebuilding current_context.jsonl after Compact preserves RoleUser [compacted_context] plus kept recent messages,
// and scanShardFileLocked / RebuildIndex tolerate isolated mid-file corrupt lines preserved by repairShardTailLocked.
// TestCatchUpCachesAfterCompactAndMidFileCorruptShard 验证压缩后重建上下文完整保留 RoleUser 摘要与近期保留消息，且分片扫描与索引重建容忍单个中间坏行。
func TestCatchUpCachesAfterCompactAndMidFileCorruptShard(t *testing.T) {
	capInst, local, sid := newTestCapsule(t, nil)
	ctx := context.Background()

	for i := 1; i <= 3; i++ {
		_, _, err := capInst.AppendTurn(ctx, TurnRecord{
			ModelID: "gpt:gpt-5",
			Messages: []provider.Message{
				{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: fmt.Sprintf("user turn %d", i)}}},
				{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: fmt.Sprintf("assistant reply %d", i)}}},
			},
		})
		if err != nil {
			t.Fatalf("AppendTurn %d: %v", i, err)
		}
	}

	if _, err := capInst.Compact(ctx, CompactRequest{
		ModelID:            "gpt:gpt-5",
		Effort:             provider.EffortHigh,
		KeepRecentMessages: 2,
		TargetTokens:       500,
	}, SummarizerFunc(func(context.Context, SummarizeRequest) (string, error) {
		return "Key facts from turns 1-2.", nil
	})); err != nil {
		t.Fatalf("Compact: %v", err)
	}

	// Simulate crash/loss of current_context.jsonl and verify reopen faithfully rebuilds RoleUser summary + kept turn 3.
	ctxPath, err := local.SessionCurrentContext(sid)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(ctxPath); err != nil {
		t.Fatal(err)
	}
	if err := capInst.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(Config{Local: local, SessionID: sid})
	if err != nil {
		t.Fatalf("reopen after ctx delete: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	rebuilt, err := reopened.Messages()
	if err != nil {
		t.Fatalf("Messages after catchUp: %v", err)
	}
	if len(rebuilt) != 3 {
		t.Fatalf("rebuilt context len = %d, want 3 ([compacted_context] + kept user/assistant turn 3)", len(rebuilt))
	}
	if rebuilt[0].Role != provider.RoleUser || !strings.Contains(rebuilt[0].Parts[0].Text, "[compacted_context]") {
		t.Fatalf("rebuilt[0] = (role=%q, text=%q), want RoleUser [compacted_context]", rebuilt[0].Role, rebuilt[0].Parts[0].Text)
	}
	if rebuilt[1].Parts[0].Text != "user turn 3" || rebuilt[2].Parts[0].Text != "assistant reply 3" {
		t.Fatalf("kept recent turn lost on catchUp: %+v", rebuilt[1:])
	}

	// Inject an isolated mid-file corrupt line into shard 0 and verify RebuildIndex still recovers all valid records.
	shardPath, err := local.SessionContextShard(sid, 0)
	if err != nil {
		t.Fatal(err)
	}
	rawShard, err := os.ReadFile(shardPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(rawShard), "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected >= 2 lines in shard 0, got %d", len(lines))
	}
	corrupted := lines[0] + "\n{broken_mid_line_json\n" + strings.Join(lines[1:], "\n") + "\n"
	if err := os.WriteFile(shardPath, []byte(corrupted), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.RebuildIndex(ctx); err != nil {
		t.Fatalf("RebuildIndex must recover intact records around mid-file corrupt line, got: %v", err)
	}
	exported, err := reopened.ExportTurnsUpTo(0)
	if err != nil || len(exported) != 3 {
		t.Fatalf("ExportTurnsUpTo after mid-file corrupt recovery = (%d, %v), want 3 turns", len(exported), err)
	}
}

// TestSQLiteHashPathAndMidFileOversizedLine verifies Round 4 P1 regressions:
// (1) SQLite URI DSNs percent-encode '#', '?', and '%' so DataRoot paths with those characters preserve WAL and DB filenames;
// (2) repairShardTailLocked skips mid-file lines exceeding MaxReadBytes without truncating intact subsequent turns.
// TestSQLiteHashPathAndMidFileOversizedLine 验证含 #/?/% 的路径下 SQLite WAL 正常生效，且分片中段超长行不会被误截断导致后续历史丢失。
func TestSQLiteHashPathAndMidFileOversizedLine(t *testing.T) {
	ctx := context.Background()
	// Verify URI encoding directly for all three SQLite URI metacharacters ('#', '?', '%').
	gotDSN := sqliteConnDSN("/tmp/proj#1?v=2%20data/session_self.db")
	if !strings.Contains(gotDSN, "proj%231%3Fv=2%2520data/session_self.db?") {
		t.Fatalf("sqliteConnDSN failed to escape #/?/%%: %q", gotDSN)
	}
	// Use Windows/POSIX-valid '#' and '%' characters for the live SQLite WAL open check.
	specialRoot := filepath.Join(t.TempDir(), "proj#1%20data")
	dl, err := core.NewDataLocal(specialRoot)
	if err != nil {
		t.Fatalf("NewDataLocal(specialRoot): %v", err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatalf("EnsureBaseDirs: %v", err)
	}
	sid, err := core.NewSessionID()
	if err != nil {
		t.Fatalf("NewSessionID: %v", err)
	}
	capInst, err := New(Config{
		Local:        dl,
		SessionID:    sid,
		MaxReadBytes: 1024,
	})
	if err != nil {
		t.Fatalf("New Capsule in #/?/%% path: %v", err)
	}
	defer func() { _ = capInst.Close() }()

	dbPath, err := dl.SessionSelfDB(sid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected session_self.db at exact special path %s: %v", dbPath, err)
	}
	var journalMode string
	if err := capInst.idx.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal (URI query params were dropped!)", journalMode)
	}

	// Append turn 1, then inject a mid-file oversized line (> 512 bytes) followed by intact turn 2.
	if _, _, err := capInst.AppendTurn(ctx, makeTurn(1, "gpt:gpt-5", "turn one", "reply one")); err != nil {
		t.Fatalf("AppendTurn 1: %v", err)
	}
	if _, _, err := capInst.AppendTurn(ctx, makeTurn(2, "gpt:gpt-5", "turn two", "reply two")); err != nil {
		t.Fatalf("AppendTurn 2: %v", err)
	}
	shardPath, err := dl.SessionContextShard(sid, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(shardPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected 2 lines in shard 0, got %d", len(lines))
	}
	oversizedMid := `{"oversized":"` + strings.Repeat("x", 2048) + `"}`
	rebuiltShard := lines[0] + "\n" + oversizedMid + "\n" + lines[1] + "\n"
	if err := os.WriteFile(shardPath, []byte(rebuiltShard), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := capInst.repairShardTailLocked(0); err != nil {
		t.Fatalf("repairShardTailLocked: %v", err)
	}
	afterRaw, err := os.ReadFile(shardPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterRaw), "reply two") {
		t.Fatalf("repairShardTailLocked truncated intact turn 2 after mid-file oversized line!")
	}
	if _, err := capInst.RebuildIndex(ctx); err != nil {
		t.Fatalf("RebuildIndex after mid-file oversized line: %v", err)
	}
	turns, err := capInst.ExportTurnsUpTo(0)
	if err != nil || len(turns) != 2 {
		t.Fatalf("ExportTurnsUpTo = (%d, %v), want 2 intact turns", len(turns), err)
	}

	// ReadHeaderFromDir on an empty/corrupt session dir must fail without materializing an empty session_self.db.
	emptyDir := filepath.Join(t.TempDir(), "empty-sess")
	if err := os.MkdirAll(emptyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadHeaderFromDir(emptyDir, sid); err == nil {
		t.Fatalf("expected error from ReadHeaderFromDir on empty directory")
	}
	if _, err := os.Stat(filepath.Join(emptyDir, "session_self.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadHeaderFromDir unexpectedly created empty session_self.db: stat err=%v", err)
	}

	// Adversarial v8 P2-B: ReadHeaderFromDir on a cleanly closed legacy WAL session_self.db (without session.json)
	// must read the legacy title cleanly WITHOUT creating orphan -wal or -shm sidecar files.
	legacyDir := filepath.Join(t.TempDir(), "legacy-wal-sess")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyDBPath := filepath.Join(legacyDir, "session_self.db")
	legacyDB, err := sql.Open("sqlite", sqliteConnDSN(legacyDBPath))
	if err != nil {
		t.Fatalf("open legacy WAL db: %v", err)
	}
	if _, err := legacyDB.Exec(`
		CREATE TABLE session_header (
			sid TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			wid TEXT NOT NULL DEFAULT '',
			pid TEXT NOT NULL DEFAULT '',
			meta_id TEXT NOT NULL DEFAULT '',
			model_id TEXT NOT NULL DEFAULT '',
			effort TEXT NOT NULL DEFAULT '',
			permission_mode TEXT NOT NULL DEFAULT '',
			active_shard BIGINT NOT NULL DEFAULT 0,
			last_turn_seq BIGINT NOT NULL DEFAULT 0,
			compaction_upto BIGINT NOT NULL DEFAULT 0,
			turn_count BIGINT NOT NULL DEFAULT 0,
			pinned BOOLEAN NOT NULL DEFAULT FALSE,
			archived BOOLEAN NOT NULL DEFAULT FALSE,
			revision BIGINT NOT NULL DEFAULT 1,
			usage_ledger_json TEXT NOT NULL DEFAULT '',
			created_at BIGINT NOT NULL DEFAULT 0,
			updated_at BIGINT NOT NULL DEFAULT 0,
			last_opened_at BIGINT NOT NULL DEFAULT 0,
			deleted_at BIGINT NOT NULL DEFAULT 0
		);
		INSERT INTO session_header (sid, title, model_id, turn_count) VALUES (?, 'Legacy WAL Title', 'gpt:gpt-5', 2);
	`, string(sid)); err != nil {
		_ = legacyDB.Close()
		t.Fatalf("seed legacy WAL session_header: %v", err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("close legacy WAL db: %v", err)
	}
	// Clean close leaves no -wal/-shm; verify ReadHeaderFromDir reads title and leaves ZERO -wal/-shm sidecars.
	_ = os.Remove(legacyDBPath + "-wal")
	_ = os.Remove(legacyDBPath + "-shm")
	gotLegacy, err := ReadHeaderFromDir(legacyDir, sid)
	if err != nil || gotLegacy.Title != "Legacy WAL Title" {
		t.Fatalf("ReadHeaderFromDir(legacy WAL) = (%+v, %v), want Title='Legacy WAL Title'", gotLegacy, err)
	}
	for _, sidecar := range []string{legacyDBPath + "-wal", legacyDBPath + "-shm"} {
		if _, statErr := os.Stat(sidecar); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("ReadHeaderFromDir left orphan WAL sidecar %s (statErr=%v)", sidecar, statErr)
		}
	}
}

// TestPromptStateAndWindowDeveloperHide verifies PromptState round-trip persistence in session.json,
// hiding RoleDeveloper/RoleSystem update blocks from current_window.jsonl, and compacting <file> UI previews while shards remain verbatim.
// TestPromptStateAndWindowDeveloperHide 验证 session.json 中 PromptState 完整持久化、窗口投影隐藏 RoleDeveloper 更新块，以及 <file> 正文紧凑投影且冷分片保真。
func TestPromptStateAndWindowDeveloperHide(t *testing.T) {
	capInst, local, sid := newTestCapsule(t, nil)
	ctx := context.Background()

	wantState := &PromptState{
		Initialized:               true,
		OpeningBlock:              "<base>core</base>",
		OpeningAbsorbedContextLen: 4,
		ModelID:                   "gpt:gpt-5.4",
		WindowTier:                128_000,
		CompactionUpTo:            1,
		SegmentHashes:             map[string]string{"base": "h1", "global_rules": "h2"},
		UpdateTokens:              120,
		LastDate:                  "2026-12-27",
		AnswerLang:                "zh-CN",
		ThinkingLang:              "auto",
		WorkingDir:                `D:\repo`,
		NextFileID:                2,
		SeenAttachments: map[string]SeenAttachment{
			"abcdef0123456789": {
				ID:       1,
				Name:     "server.log",
				Path:     `C:\cache\attachment\abcdef0123456789.txt`,
				IsCached: true,
				Bytes:    307200,
				Lines:    4182,
				Brief:    "Log file, 4182 lines · panic at turn.go:412",
			},
		},
	}
	if err := capInst.UpdateHeader(func(h *SessionHeader) {
		h.ContextWindow = 32_000
		h.PromptState = ClonePromptState(wantState)
	}); err != nil {
		t.Fatalf("UpdateHeader PromptState: %v", err)
	}

	largeBody := strings.Repeat("log line\n", 2000)
	filePart := `<file id="1" name="server.log" path="C:\cache\attachment\abcdef0123456789.txt" sha256="abcdef0123456789" bytes="307200" lines="4182" brief="Log file">` + "\n" + largeBody + "\n</file>"
	if _, _, err := capInst.AppendTurn(ctx, TurnRecord{
		ModelID: "gpt:gpt-5.4",
		Messages: []provider.Message{
			{Role: provider.RoleDeveloper, Parts: []provider.Part{{Kind: provider.PartText, Text: "<prompt_update>rule changed</prompt_update>"}}},
			{Role: provider.RoleUser, Parts: []provider.Part{
				{Kind: provider.PartText, Text: filePart},
				{Kind: provider.PartText, Text: "diagnose crash"},
			}},
			{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "found root cause"}}},
		},
	}); err != nil {
		t.Fatalf("AppendTurn with developer update: %v", err)
	}

	if err := capInst.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(Config{Local: local, SessionID: sid})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	hdr, err := reopened.Header()
	if err != nil || hdr.PromptState == nil {
		t.Fatalf("reopened Header PromptState = (%+v, %v)", hdr.PromptState, err)
	}
	if hdr.ContextWindow != 32_000 ||
		!hdr.PromptState.Initialized ||
		hdr.PromptState.OpeningAbsorbedContextLen != 4 ||
		hdr.PromptState.OpeningBlock != wantState.OpeningBlock ||
		hdr.PromptState.NextFileID != 2 ||
		!hdr.PromptState.SeenAttachments["abcdef0123456789"].IsCached ||
		hdr.PromptState.SeenAttachments["abcdef0123456789"].Brief != wantState.SeenAttachments["abcdef0123456789"].Brief {
		t.Fatalf("PromptState mismatch after reopen: hdr.ContextWindow=%d state=%+v", hdr.ContextWindow, hdr.PromptState)
	}

	win, err := reopened.LoadWindow()
	if err != nil || len(win.Turns) != 1 {
		t.Fatalf("LoadWindow = (%+v, %v)", win, err)
	}
	for _, b := range win.Turns[0].AssistantBlocks {
		if strings.Contains(b.Text, "prompt_update") {
			t.Fatalf("RoleDeveloper update leaked into AssistantBlocks: %+v", b)
		}
	}
	if len(win.Turns[0].UserBlocks) != 2 || win.Turns[0].UserBlocks[0].Text != "[Attached file: server.log · 307200 bytes]" || win.Turns[0].UserBlocks[1].Text != "diagnose crash" {
		t.Fatalf("unexpected compacted UserBlocks: %+v", win.Turns[0].UserBlocks)
	}

	// Verify active context retains verbatim RoleDeveloper + full <file> payload for model inference.
	activeMsgs, err := reopened.Messages()
	if err != nil || len(activeMsgs) != 3 {
		t.Fatalf("active context len = (%d, %v), want 3", len(activeMsgs), err)
	}
	if activeMsgs[0].Role != provider.RoleDeveloper || !strings.Contains(activeMsgs[0].Parts[0].Text, "prompt_update") {
		t.Fatalf("activeMsgs[0] = %+v, want verbatim RoleDeveloper", activeMsgs[0])
	}
	if !strings.Contains(activeMsgs[1].Parts[0].Text, largeBody) {
		t.Fatalf("activeMsgs[1] lost verbatim <file> body")
	}
}

//endregion -----------------------------------------------------------------

// TestP44ContentlessMigration checks actual FTS behavior after a legacy database upgrade.
// TestP44ContentlessMigration 在真实旧索引升级后检查全文候选和短词回读。
func TestP44ContentlessMigration(t *testing.T) {
	c, dl, id := newTestCapsule(t, nil)
	text := "中文检索 unique term"
	_, _, err := c.AppendTurn(t.Context(), TurnRecord{Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: text}}}}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := c.cfg
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	dbPath, _ := dl.SessionSelfDB(id)
	db, err := sql.Open("sqlite", sqliteConnDSN(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP TABLE records_fts;CREATE VIRTUAL TABLE records_fts USING fts5(content,tokenize='trigram');INSERT INTO records_fts(rowid,content)VALUES(1,'old text');DELETE FROM index_versions"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	old, _ := dl.LegacyWindow(id)
	cur, _ := dl.SessionCurrentWindow(id)
	if err = os.Rename(cur, old); err != nil {
		t.Fatal(err)
	}
	c, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var terms, body int
	if err = c.idx.db.QueryRow("SELECT count(*),count(content) FROM records_fts").Scan(&terms, &body); err != nil || terms != 1 || body != 0 {
		t.Fatal(terms, body, err)
	}
	if _, err = os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old projection retained", err)
	}
	for _, query := range []string{"中", "检索", "中文检索", "unique term", "not in record"} {
		h, e := c.SearchHistory(t.Context(), HistoryQuery{Query: query})
		if e != nil || (len(h.Excerpts) == 1) != (query != "not in record") {
			t.Fatal(query, h, e)
		}
	}
}

// TestP44HeaderGap simulates a commit followed by a crash before publishing metadata and context.
// TestP44HeaderGap 模拟提交后尚未发布元数据和上下文时的进程退出。
func TestP44HeaderGap(t *testing.T) {
	c, dl, sid := newTestCapsule(t, nil)
	save := func(body string) {
		if _, _, e := c.AppendTurn(t.Context(), TurnRecord{Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: body}}}}}); e != nil {
			t.Fatal(e)
		}
	}
	save("one")
	h, e := c.Header()
	if e != nil {
		t.Fatal(e)
	}
	history, e := c.Messages()
	if e != nil {
		t.Fatal(e)
	}
	save("two")
	if e = c.idx.saveHeader(h); e != nil {
		t.Fatal(e)
	}
	if e = c.WriteCurrentContext(history); e != nil {
		t.Fatal(e)
	}
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
	c, e = New(Config{Local: dl, SessionID: sid})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	h, e = c.Header()
	if e != nil || h.TurnCount != 2 || h.LastTurnSeq != 2 {
		t.Fatal(h.TurnCount, h.LastTurnSeq, e)
	}
	history, e = c.Messages()
	if e != nil || len(history) != 2 || history[1].Parts[0].Text != "two" {
		t.Fatal(len(history), e)
	}
}
