/*
    WITTYCODE APPLICATION

	Hot-context offloading (token estimation, tool masking, compaction) and cold-shard history search

    File    : core/capsule/history.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:40
	Note	: Unifies both directions of session history lifecycle — offloading active turns to shards and budget-gated verbatim search back from shards.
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

// region Constants & Structs -----------------------------------------------

const (
	// DefaultHistoryBudgetTokens caps total excerpt tokens delivered per cold-shard search when unspecified.
	// DefaultHistoryBudgetTokens 是未指定预算时单次历史原文检索的默认最大 Token 额度。
	DefaultHistoryBudgetTokens = 2000

	// DefaultHistoryMaxHits bounds the maximum candidate hits sought from shards per history query.
	// DefaultHistoryMaxHits 限制单次历史原文检索从分片提取的候选命中上限。
	DefaultHistoryMaxHits = 8

	// DefaultExcerptPadRunes keeps surrounding context runes on both sides of a matched term.
	// DefaultExcerptPadRunes 在命中关键字前后各保留 160 个字符上下文。
	DefaultExcerptPadRunes = 160

	// DefaultExcerptMaxRunes bounds one returned history excerpt length.
	// DefaultExcerptMaxRunes 限制单条历史摘录的最大字符数（2400 字符）。
	DefaultExcerptMaxRunes = 2400
)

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

// HistoryQuery specifies a cold-shard verbatim search query, conservative token budget, and delivered record set.
// HistoryQuery 指定冷分片原文检索查询词、保守 Token 预算以及已交付记录去重集合。
type HistoryQuery struct {
	Query         string
	BudgetTokens  int
	MaxHits       int
	DeliveredSeqs map[uint64]struct{}
}

// HistoryExcerpt holds one provenance-tagged verbatim excerpt fetched directly from a shard.
// HistoryExcerpt 保存从分片按字节偏移精确定位提取的单条带溯源原文摘录。
type HistoryExcerpt struct {
	Seq             uint64       `json:"seq"`
	TurnSeq         uint32       `json:"turnSeq"`
	Kind            RecordKind   `json:"kind"`
	Pointer         ShardPointer `json:"pointer"`
	Text            string       `json:"text"`
	EstimatedTokens int          `json:"estimatedTokens"`
}

// HistoryResult summarizes all excerpts delivered within budget and tracks exhausted status.
// HistoryResult 汇总在预算内交付的历史原文摘录列表、已消耗 Token 与是否触及预算上限。
type HistoryResult struct {
	Excerpts        []HistoryExcerpt `json:"excerpts"`
	ConsumedTokens  int              `json:"consumedTokens"`
	BudgetExhausted bool             `json:"budgetExhausted"`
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
// region Cold-Shard History Search -----------------------------------------

// SearchHistory searches session_self.db FTS5 trigram newest-first, seeks matching records from context.XXXX.jsonl,
// skips already-delivered sequences, and returns provenance-tagged excerpts strictly within BudgetTokens.
// SearchHistory 按最新优先检索 session_self.db 并从冷分片精确 seek 原文，去重已交付记录并在预算内返回带溯源摘录。
func (c *Capsule) SearchHistory(ctx context.Context, req HistoryQuery) (HistoryResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return HistoryResult{}, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return HistoryResult{}, err
	}

	query := strings.TrimSpace(req.Query)
	if query == "" {
		return HistoryResult{}, nil
	}

	budget := req.BudgetTokens
	if budget <= 0 {
		budget = DefaultHistoryBudgetTokens
	}
	maxHits := req.MaxHits
	if maxHits <= 0 {
		maxHits = DefaultHistoryMaxHits
	}

	// Fetch slightly more candidates than maxHits to allow skipping already-delivered sequences.
	hits, err := c.idx.searchFTS(query, maxHits*2)
	if err != nil {
		return HistoryResult{}, err
	}

	var res HistoryResult
	for _, h := range hits {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if len(res.Excerpts) >= maxHits {
			break
		}
		if _, already := req.DeliveredSeqs[h.seq]; already {
			continue
		}

		rec, rErr := c.readRecordAtLocked(h.ptr)
		if rErr != nil {
			return res, rErr
		}
		fullText := searchableTextForRecord(rec)
		if fullText == "" {
			continue
		}

		excerpt := extractExcerpt(fullText, query, DefaultExcerptPadRunes, DefaultExcerptMaxRunes)
		cost := EstimateTokens(excerpt)
		if res.ConsumedTokens+cost > budget {
			res.BudgetExhausted = true
			break
		}

		res.ConsumedTokens += cost
		res.Excerpts = append(res.Excerpts, HistoryExcerpt{
			Seq:             h.seq,
			TurnSeq:         h.turnSeq,
			Kind:            h.kind,
			Pointer:         h.ptr,
			Text:            excerpt,
			EstimatedTokens: cost,
		})
		if req.DeliveredSeqs != nil {
			req.DeliveredSeqs[h.seq] = struct{}{}
		}
	}
	return res, nil
}

// extractExcerpt centers a rune window around the first case-insensitive match of query inside text.
// extractExcerpt 围绕首个命中关键词截取前后填充窗口，并限制在 maxRunes 以内。
func extractExcerpt(text, query string, padRunes, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}

	lowerText := strings.ToLower(text)
	lowerQuery := strings.ToLower(query)
	bytePos := strings.Index(lowerText, lowerQuery)
	if bytePos < 0 {
		return string(runes[:maxRunes]) + "…"
	}

	matchStart := len([]rune(lowerText[:bytePos]))
	matchLen := len([]rune(lowerQuery))
	start := max(matchStart-padRunes, 0)
	end := min(matchStart+matchLen+padRunes, len(runes))
	if end-start > maxRunes {
		end = start + maxRunes
	}

	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return b.String()
}

//endregion -----------------------------------------------------------------
