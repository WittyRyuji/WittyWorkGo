/*
    WITTYCODE APPLICATION

	Conservative UTF-8 token estimation, turn-end tool result masking, and injectable context compaction

    File    : core/capsule/compact.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:20
	Note	: Never forces EffortOff; caller injects Summarizer running the active or target model at normal quality.
*/

package capsule

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"wittycode/core/provider"
)

// region Structs -----------------------------------------------------------

// MaskConfig controls turn-end masking of old bulky tool results in current_context.jsonl.
// MaskConfig 控制回合结束时对活跃上下文中陈旧工具输出的轻量掩码策略。
type MaskConfig struct {
	KeepRecentMessages int
	MinMaskTokens      int
}

// MaskResult reports how many stale tool results were masked and approximate tokens reclaimed.
// MaskResult 汇报本次轻量掩码折叠的旧工具结果数量与预估回收的 Token 数。
type MaskResult struct {
	MaskedCount int
	SavedTokens int
}

// CompactRequest configures one context compaction pass over current_context.jsonl.
// CompactRequest 配置一次对 current_context.jsonl 执行的上下文摘要压缩参数。
type CompactRequest struct {
	ModelID            string
	Effort             provider.Effort
	KeepRecentMessages int
	TargetTokens       int
	PreviousBrief      string
}

// CompactResult reports token reduction and shard pointer metadata from one Compact pass.
// CompactResult 汇报一次上下文压缩前后的 Token 变化、生成的摘要及落盘分片指针。
type CompactResult struct {
	Compacted    bool
	Summary      string
	TokensBefore int
	TokensAfter  int
	Pointer      ShardPointer
	ShardRolled  bool
}

//endregion -----------------------------------------------------------------
// region Conservative UTF-8 Token Estimation -------------------------------

// EstimateTokens conservatively estimates LLM tokens from UTF-8 text without external tokenizers.
// EstimateTokens 在零第三方分词器前提下保守估算 UTF-8 文本 Token 数（兼顾英文与高密度中文）。
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	var asciiBytes, nonASCIIRunes int
	for _, r := range text {
		if r < utf8.RuneSelf {
			asciiBytes++
		} else {
			nonASCIIRunes++
		}
	}
	// Conservative heuristic: ~4 ASCII chars/token; CJK/multi-byte ~1.5 tokens/rune so budgets fail safe.
	tokens := (asciiBytes+3)/4 + (nonASCIIRunes*3+1)/2
	if tokens < 1 {
		return 1
	}
	return tokens
}

// EstimateMessageTokens estimates total tokens across all typed parts of one neutral provider.Message.
// EstimateMessageTokens 估算单条中性 provider.Message 全部内容块的总 Token 消耗。
func EstimateMessageTokens(msg provider.Message) int {
	total := 4 // per-message framing overhead
	for _, p := range msg.Parts {
		switch p.Kind {
		case provider.PartText:
			total += EstimateTokens(p.Text)
		case provider.PartReasoning:
			if p.Reasoning != nil {
				total += EstimateTokens(p.Reasoning.Text)
			}
		case provider.PartToolCall:
			if p.ToolCall != nil {
				total += 8 + EstimateTokens(p.ToolCall.Name) + EstimateTokens(p.ToolCall.Arguments)
			}
		case provider.PartToolResult:
			if p.ToolResult != nil {
				total += 8 + EstimateTokens(p.ToolResult.Name) + EstimateTokens(p.ToolResult.Output)
			}
		case provider.PartImage:
			// Conservative baseline allowance for an attached image tile.
			total += 512
		}
	}
	return total
}

// EstimateMessagesTokens sums conservative token estimates across a message slice.
// EstimateMessagesTokens 汇总多条消息切片的保守估算 Token 总量。
func EstimateMessagesTokens(msgs []provider.Message) int {
	total := 0
	for _, m := range msgs {
		total += EstimateMessageTokens(m)
	}
	return total
}

//endregion -----------------------------------------------------------------
// region Tool Result Masking & Context Compaction --------------------------

// MaskOldToolResults folds bulky older PartToolResult outputs in current_context.jsonl into compact stubs.
// MaskOldToolResults 将活跃上下文保护窗口之外的冗长旧工具输出折叠为紧凑摘要占位，释放上下文空间。
func (c *Capsule) MaskOldToolResults(cfg MaskConfig) (MaskResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return MaskResult{}, ErrClosed
	}

	keep := cfg.KeepRecentMessages
	if keep <= 0 {
		keep = 6
	}
	minTokens := cfg.MinMaskTokens
	if minTokens <= 0 {
		minTokens = 256
	}

	msgs, err := c.readCurrentContextLocked()
	if err != nil {
		return MaskResult{}, err
	}
	if len(msgs) <= keep {
		return MaskResult{}, nil
	}

	limit := len(msgs) - keep
	var res MaskResult
	for i := range limit {
		for j := range msgs[i].Parts {
			p := &msgs[i].Parts[j]
			if p.Kind != provider.PartToolResult || p.ToolResult == nil {
				continue
			}
			out := p.ToolResult.Output
			if strings.HasPrefix(out, "[masked]") || strings.HasPrefix(out, "[receipt] ") {
				continue
			}
			beforeTok := EstimateTokens(out)
			if beforeTok < minTokens {
				continue
			}
			stub := fmt.Sprintf("[masked] tool=%s summary=%s", p.ToolResult.Name, SummarizeToolOutput(out, 160))
			afterTok := EstimateTokens(stub)
			p.ToolResult.Output = stub
			res.MaskedCount++
			res.SavedTokens += max(beforeTok-afterTok, 0)
		}
	}

	if res.MaskedCount > 0 {
		if err := c.writeCurrentContextLocked(msgs); err != nil {
			return MaskResult{}, err
		}
	}
	return res, nil
}

// Compact summarizes older messages via the injected Summarizer, commits a compaction record to the active shard,
// and atomically updates current_context.jsonl with the compacted snapshot.
// Compact 通过外部注入的 Summarizer 压缩较早历史消息、将压缩边界写入分片并原子刷新 current_context.jsonl。
func (c *Capsule) Compact(ctx context.Context, req CompactRequest, sum Summarizer) (CompactResult, error) {
	if sum == nil {
		return CompactResult{}, ErrSummarizerRequired
	}
	if err := ctx.Err(); err != nil {
		return CompactResult{}, err
	}

	// Snapshot active context under lock, release lock while Summarizer performs network I/O.
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return CompactResult{}, ErrClosed
	}
	msgs, err := c.readCurrentContextLocked()
	if err != nil {
		c.mu.Unlock()
		return CompactResult{}, err
	}
	hdr, err := c.idx.loadHeader()
	if err != nil {
		c.mu.Unlock()
		return CompactResult{}, err
	}
	c.mu.Unlock()

	keep := req.KeepRecentMessages
	if keep <= 0 {
		keep = 4
	}
	if len(msgs) <= keep {
		tokens := EstimateMessagesTokens(msgs)
		return CompactResult{
			Compacted:    false,
			TokensBefore: tokens,
			TokensAfter:  tokens,
		}, nil
	}

	splitAt := len(msgs) - keep
	older := msgs[:splitAt]
	recent := msgs[splitAt:]
	tokensBefore := EstimateMessagesTokens(msgs)

	summary, err := sum.Summarize(ctx, SummarizeRequest{
		SessionID:     c.cfg.SessionID,
		ModelID:       req.ModelID,
		Effort:        req.Effort,
		PreviousBrief: req.PreviousBrief,
		Messages:      older,
		TargetTokens:  req.TargetTokens,
	})
	if err != nil {
		return CompactResult{}, fmt.Errorf("summarize context: %w", err)
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return CompactResult{}, fmt.Errorf("summarize context: empty summary")
	}

	compactedMsgs := make([]provider.Message, 0, 1+len(recent))
	compactedMsgs = append(compactedMsgs, provider.Message{
		Role: provider.RoleUser,
		Parts: []provider.Part{{
			Kind: provider.PartText,
			Text: "[compacted_context]\n" + summary,
		}},
	})
	compactedMsgs = append(compactedMsgs, recent...)
	tokensAfter := EstimateMessagesTokens(compactedMsgs)

	// Re-acquire lock and reload latest header so concurrent metadata updates are never clobbered.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return CompactResult{}, ErrClosed
	}
	hdr, err = c.idx.loadHeader()
	if err != nil {
		return CompactResult{}, err
	}

	now := time.Now().Unix()
	nextSeq, err := c.idx.nextRecordSeq()
	if err != nil {
		return CompactResult{}, err
	}
	compRec := &CompactionRecord{
		UpToTurnSeq:  hdr.LastTurnSeq,
		ModelID:      req.ModelID,
		Effort:       req.Effort,
		Summary:      summary,
		TokensBefore: tokensBefore,
		TokensAfter:  tokensAfter,
		CreatedAt:    now,
	}
	rec := Record{
		Seq:        nextSeq,
		SessionID:  c.cfg.SessionID,
		TurnSeq:    hdr.LastTurnSeq,
		Kind:       RecordCompaction,
		Role:       provider.RoleSystem,
		CreatedAt:  now,
		Compaction: compRec,
	}

	ptr, nextShard, rolled, err := c.appendShardRecordLocked(hdr.ActiveShard, rec)
	if err != nil {
		return CompactResult{}, err
	}
	if err := c.idx.insertRecord(rec, ptr, searchableTextForRecord(rec)); err != nil {
		return CompactResult{}, err
	}

	hdr.ActiveShard = nextShard
	hdr.CompactionUpTo = hdr.LastTurnSeq
	hdr.Revision++
	hdr.UpdatedAt = now
	if err := c.idx.saveHeader(hdr); err != nil {
		return CompactResult{}, err
	}
	if err := c.writeCurrentContextLocked(compactedMsgs); err != nil {
		return CompactResult{}, err
	}

	return CompactResult{
		Compacted:    true,
		Summary:      summary,
		TokensBefore: tokensBefore,
		TokensAfter:  tokensAfter,
		Pointer:      ptr,
		ShardRolled:  rolled,
	}, nil
}

//endregion -----------------------------------------------------------------
