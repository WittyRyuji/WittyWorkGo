/*
    WITTYCODE APPLICATION

	Budget-gated on-demand verbatim recall from sharded transcripts via FTS5 trigram and offset seek

    File    : core/capsule/recall.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:20
	Note	: Searches newest-first, deduplicates delivered record IDs, enforces conservative UTF-8 token budgets, and attaches provenance.
*/

package capsule

import (
	"context"
	"strings"
)

// region Constants & Structs -----------------------------------------------

const (
	// DefaultRecallBudgetTokens caps total excerpt tokens delivered per recall call when unspecified.
	// DefaultRecallBudgetTokens 是未指定预算时单次按需回溯的默认最大 Token 额度。
	DefaultRecallBudgetTokens = 2000

	// DefaultRecallMaxHits bounds the maximum candidate hits sought from shards per recall query.
	// DefaultRecallMaxHits 限制单次按需回溯从分片检索的候选命中上限。
	DefaultRecallMaxHits = 8

	// DefaultExcerptPadRunes keeps surrounding context runes on both sides of a matched term.
	// DefaultExcerptPadRunes 在命中关键字前后各保留 160 个字符上下文。
	DefaultExcerptPadRunes = 160

	// DefaultExcerptMaxRunes bounds one returned recall excerpt length.
	// DefaultExcerptMaxRunes 限制单条回溯摘录的最大字符数（2400 字符）。
	DefaultExcerptMaxRunes = 2400
)

// RecallRequest specifies a verbatim recall query, conservative token budget, and already-delivered record set.
// RecallRequest 指定按需原文回溯查询词、保守 Token 预算以及已交付过的记录去重集合。
type RecallRequest struct {
	Query         string
	BudgetTokens  int
	MaxHits       int
	DeliveredSeqs map[uint64]struct{}
}

// RecallExcerpt holds one provenance-tagged verbatim excerpt fetched directly from a shard.
// RecallExcerpt 保存从分片按字节偏移精确定位提取的单条带溯源原文摘录。
type RecallExcerpt struct {
	Seq             uint64       `json:"seq"`
	TurnSeq         uint32       `json:"turnSeq"`
	Kind            RecordKind   `json:"kind"`
	Pointer         ShardPointer `json:"pointer"`
	Text            string       `json:"text"`
	EstimatedTokens int          `json:"estimatedTokens"`
}

// RecallResult summarizes all excerpts delivered within budget and tracks exhausted/skipped status.
// RecallResult 汇总在预算内交付的回溯摘录列表、已消耗 Token 与是否触及预算上限。
type RecallResult struct {
	Excerpts        []RecallExcerpt `json:"excerpts"`
	ConsumedTokens  int             `json:"consumedTokens"`
	BudgetExhausted bool            `json:"budgetExhausted"`
}

//endregion -----------------------------------------------------------------
// region On-Demand Recall Implementation -----------------------------------

// Recall searches session_self.db FTS5 trigram newest-first, seeks matching records from context.XXXX.jsonl,
// skips already-delivered sequences, and returns provenance-tagged excerpts strictly within BudgetTokens.
// Recall 按最新优先检索 session_self.db 并从分片精确 seek 原文，去重已交付记录并严格在预算内返回带溯源摘录。
func (c *Capsule) Recall(ctx context.Context, req RecallRequest) (RecallResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return RecallResult{}, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return RecallResult{}, err
	}

	query := strings.TrimSpace(req.Query)
	if query == "" {
		return RecallResult{}, nil
	}

	budget := req.BudgetTokens
	if budget <= 0 {
		budget = DefaultRecallBudgetTokens
	}
	maxHits := req.MaxHits
	if maxHits <= 0 {
		maxHits = DefaultRecallMaxHits
	}

	// Fetch slightly more candidates than maxHits to allow skipping already-delivered sequences.
	hits, err := c.idx.searchFTS(query, maxHits*2)
	if err != nil {
		return RecallResult{}, err
	}

	var res RecallResult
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
		res.Excerpts = append(res.Excerpts, RecallExcerpt{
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
