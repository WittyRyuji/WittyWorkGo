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
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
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
	CommitID           string
	StepEnd            int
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
			total += provider.EstimateImageTokens(p.Image)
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

// BuildActiveContextMessages projects completed turn messages into an immutable, prefix-cache-friendly
// view for current_context.jsonl: folds completed external ACP internal tool loops into a concise <=1 KiB
// tool manifest while keeping all PartText replies intact, and replaces >4K-token native tool outputs with receipts.
// BuildActiveContextMessages 将已完结回合投影为适合 current_context.jsonl 的轻量不可变工作上下文：折叠已完成 ACP 内部工具循环为 <=1 KiB 清单并完整保留正文，对超 4K token 原生工具输出下沉为最小回执。
func BuildActiveContextMessages(msgs []provider.Message) []provider.Message {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]provider.Message, 0, len(msgs))
	for _, m := range msgs {
		folded, _ := foldMessageForActiveContext(m, InlineToolTokenLimit)
		out = append(out, folded)
	}
	return out
}

// FoldCompletedToolOutputs rewrites current_context.jsonl in place to fold bulky completed ACP tool loops
// and >4K-token tool outputs into compact manifests/receipts while preserving exact message count and all prose.
// FoldCompletedToolOutputs 对既有 current_context.jsonl 中已完结回合的庞大工具轨迹执行原地瘦身（不增删消息行数、完整保留正文），用于自愈历史膨胀会话。
func (c *Capsule) FoldCompletedToolOutputs() (MaskResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return MaskResult{}, ErrClosed
	}
	msgs, err := c.readCurrentContextLocked()
	if err != nil {
		return MaskResult{}, err
	}
	if len(msgs) == 0 {
		return MaskResult{}, nil
	}
	var res MaskResult
	updated := make([]provider.Message, len(msgs))
	for i, m := range msgs {
		beforeTok := EstimateMessageTokens(m)
		folded, changedCount := foldMessageForActiveContext(m, InlineToolTokenLimit)
		updated[i] = folded
		if changedCount > 0 {
			afterTok := EstimateMessageTokens(folded)
			res.MaskedCount += changedCount
			res.SavedTokens += max(beforeTok-afterTok, 0)
		}
	}
	if res.MaskedCount > 0 {
		if err := c.writeCurrentContextLocked(updated); err != nil {
			return MaskResult{}, err
		}
	}
	return res, nil
}

// foldMessageForActiveContext compacts one message's bulky tool parts without mutating the caller's slice.
// foldMessageForActiveContext 在不修改原切片的前提下压缩单条消息内的庞大工具载荷（保留全部正文与图片）。
func foldMessageForActiveContext(msg provider.Message, maxInlineToolTokens int) (provider.Message, int) {
	if len(msg.Parts) == 0 {
		return msg, 0
	}
	hasACPOrigin := false
	toolCalls := 0
	toolResults := 0
	for _, p := range msg.Parts {
		switch p.Kind {
		case provider.PartToolCall:
			toolCalls++
			if p.ToolCall != nil && strings.EqualFold(strings.TrimSpace(p.ToolCall.Origin), "acp") {
				hasACPOrigin = true
			}
		case provider.PartToolResult:
			toolResults++
		}
	}

	// Completed external ACP turns store paired ToolCall + ToolResult inside the same assistant message.
	// Cold shards & current_window.jsonl already preserve every step; current_context.jsonl needs only
	// a concise <=1 KiB manifest plus the full PartText conclusions so context stays small & prefix-cacheable.
	if hasACPOrigin && toolResults > 0 {
		var proseAndMedia []provider.Part
		var toolNames []string
		toolCounts := make(map[string]int)
		var targets []string
		seenTarget := make(map[string]bool)
		foldedParts := 0

		for _, p := range msg.Parts {
			switch p.Kind {
			case provider.PartToolCall:
				foldedParts++
				if p.ToolCall != nil {
					name := strings.TrimSpace(p.ToolCall.Name)
					if name == "" {
						name = "tool"
					}
					if toolCounts[name] == 0 {
						toolNames = append(toolNames, name)
					}
					toolCounts[name]++
					if len(targets) < 10 {
						if target := extractCompactToolTarget(p.ToolCall.Arguments); target != "" && !seenTarget[target] {
							seenTarget[target] = true
							targets = append(targets, target)
						}
					}
				}
			case provider.PartToolResult:
				foldedParts++
			case provider.PartReasoning:
				// Preserve opaque replay tokens if present; drop bulky non-replayable ACP thought traces from hot context.
				if p.Reasoning != nil && p.Reasoning.Opaque != nil && p.Reasoning.Opaque.HasReplayPayload() {
					proseAndMedia = append(proseAndMedia, p)
				} else {
					foldedParts++
				}
			default:
				proseAndMedia = append(proseAndMedia, p)
			}
		}

		manifest := formatCompactToolManifest(toolCalls, toolNames, toolCounts, targets, 1024)
		nextParts := make([]provider.Part, 0, len(proseAndMedia)+1)
		if manifest != "" {
			nextParts = append(nextParts, provider.Part{Kind: provider.PartText, Text: manifest})
		}
		nextParts = append(nextParts, proseAndMedia...)
		if len(nextParts) == 0 {
			nextParts = []provider.Part{{Kind: provider.PartText, Text: ""}}
		}
		return provider.Message{Role: msg.Role, Parts: nextParts}, foldedParts
	}

	// Native messages: keep normal tool turns intact, spilling only >maxInlineToolTokens tool outputs into compact receipts.
	if maxInlineToolTokens <= 0 {
		maxInlineToolTokens = InlineToolTokenLimit
	}
	changed := 0
	nextParts := make([]provider.Part, len(msg.Parts))
	for i, p := range msg.Parts {
		if p.Kind == provider.PartToolResult && p.ToolResult != nil {
			out := p.ToolResult.Output
			if !strings.HasPrefix(out, "[masked]") && !strings.HasPrefix(out, "[receipt] ") && EstimateTokens(out) > maxInlineToolTokens {
				cp := *p.ToolResult
				cp.Output = fmt.Sprintf("[receipt] tool=%s summary=%s", cp.Name, SummarizeToolOutput(out, 240))
				p.ToolResult = &cp
				changed++
			}
		}
		nextParts[i] = p
	}
	if changed == 0 {
		return msg, 0
	}
	return provider.Message{Role: msg.Role, Parts: nextParts}, changed
}

// extractCompactToolTarget extracts a short human-readable path, title, or command snippet from JSON tool arguments.
// extractCompactToolTarget 从工具调用 JSON 参数中提取简短可读的文件路径、标题或命令标签，供折叠清单展示。
func extractCompactToolTarget(rawArgs string) string {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal([]byte(trimmed), &obj) != nil || len(obj) == 0 {
		return ""
	}
	for _, key := range []string{"_title", "path", "Path", "file_path", "target_file", "CommandLine", "command", "query"} {
		if v, ok := obj[key]; ok {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
				if s != "" {
					if len(s) > 72 {
						s = safeTrimUTF8Prefix(s, 72) + "…"
					}
					return s
				}
			}
		}
	}
	return ""
}

// formatCompactToolManifest formats a bounded <=maxBytes one-line manifest of completed tool calls.
// formatCompactToolManifest 生成不超过 maxBytes 字节的单行已完成工具清单摘要。
func formatCompactToolManifest(totalCalls int, toolNames []string, counts map[string]int, targets []string, maxBytes int) string {
	if totalCalls <= 0 {
		return ""
	}
	sort.Slice(toolNames, func(i, j int) bool {
		if counts[toolNames[i]] != counts[toolNames[j]] {
			return counts[toolNames[i]] > counts[toolNames[j]]
		}
		return toolNames[i] < toolNames[j]
	})
	var stats []string
	for i, name := range toolNames {
		if i >= 6 {
			stats = append(stats, fmt.Sprintf("+%d more tools", len(toolNames)-6))
			break
		}
		stats = append(stats, fmt.Sprintf("%s x%d", name, counts[name]))
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("[Completed %d tool step(s): %s", totalCalls, strings.Join(stats, ", ")))
	if len(targets) > 0 {
		b.WriteString(" | targets: ")
		b.WriteString(strings.Join(targets, "; "))
	}
	b.WriteString(" — verbatim outputs archived in cold shard]")
	s := b.String()
	if maxBytes > 32 && len(s) > maxBytes {
		s = safeTrimUTF8Prefix(s, maxBytes-24) + "... (archived)]"
	}
	return s
}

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
	minTokens := max(InlineToolTokenLimit+1, cfg.MinMaskTokens)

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

// ResolveCompactKeepRecent returns the effective trailing message count retained by Compact for a history of msgCount messages.
// ResolveCompactKeepRecent 按与执行阶段一致的短历史自适应逻辑计算压缩保留的尾部消息条数。
func ResolveCompactKeepRecent(msgCount, requested int) int {
	keep := requested
	if keep <= 0 {
		keep = 4
	}
	if msgCount <= keep {
		keep = max(msgCount/2, 1)
	}
	return keep
}

// ComputeCompactSplitIndex computes the exact RoleUser-aligned split boundary separating older messages to summarize
// from retained recent messages; returns (0, false) when msgs cannot be meaningfully split.
// ComputeCompactSplitIndex 计算与 Compact 完全一致的 RoleUser 对齐切点下标，供预检与执行阶段共享同一切点语义。
func ComputeCompactSplitIndex(msgs []provider.Message, keepRecent int) (int, bool) {
	keep := keepRecent
	if keep <= 0 {
		keep = 4
	}
	if len(msgs) <= keep {
		return 0, false
	}
	splitAt := len(msgs) - keep
	// Align split boundary to a RoleUser message so Compact never strands an orphan RoleTool message after [compacted_context].
	for splitAt > 0 && msgs[splitAt].Role != provider.RoleUser {
		splitAt--
	}
	if splitAt == 0 {
		for i := 1; i < len(msgs); i++ {
			if msgs[i].Role == provider.RoleUser {
				splitAt = i
				break
			}
		}
	}
	if splitAt <= 0 || splitAt >= len(msgs) {
		return 0, false
	}
	return splitAt, true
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
	c.mu.Unlock()

	splitAt, ok := ComputeCompactSplitIndex(msgs, req.KeepRecentMessages)
	if !ok {
		tokens := EstimateMessagesTokens(msgs)
		return CompactResult{
			Compacted:    false,
			TokensBefore: tokens,
			TokensAfter:  tokens,
		}, nil
	}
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
	// Fold any completed ACP tool loops or oversized tool outputs inside retained recent turns so Compact
	// never leaves megabytes of stale tool dumps sitting in current_context.jsonl.
	for _, rm := range recent {
		foldedRecent, _ := foldMessageForActiveContext(rm, InlineToolTokenLimit)
		compactedMsgs = append(compactedMsgs, foldedRecent)
	}
	tokensAfter := EstimateMessagesTokens(compactedMsgs)

	return c.CommitContext(ctx, req, msgs, compactedMsgs, tokensBefore, tokensAfter)
}

// MessageDigest binds a plan to the exact original message sequence.
// MessageDigest 将候选快照绑定到生成它的原始消息序列。
func MessageDigest(msgs []provider.Message) [32]byte {
	raw, _ := json.Marshal(msgs)
	return sha256.Sum256(raw)
}

// CommitContext rejects stale candidates before writing any authoritative record.
// CommitContext 在写入权威记录之前拒绝过期或已取消的候选结果。
func (c *Capsule) CommitContext(ctx context.Context, req CompactRequest, source, compactedMsgs []provider.Message, tokensBefore, tokensAfter int) (CompactResult, error) {
	if len(compactedMsgs) == 0 || SummaryText(compactedMsgs[0]) == "" {
		return CompactResult{}, ErrInvalidConfig
	}
	summary := SummaryText(compactedMsgs[0])
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return CompactResult{}, ErrClosed
	}
	hdr, err := c.idx.loadHeader()
	if err != nil {
		return CompactResult{}, err
	}
	if hdr.DeletedAt != 0 {
		return CompactResult{}, ErrClosed
	}
	snapLastTurnSeq := hdr.LastTurnSeq
	current, err := c.readCurrentContextLocked()
	if err != nil {
		return CompactResult{}, err
	}
	if req.CommitID != "" {
		if last, ok, e := c.idx.latestCompactionPointer(); e != nil {
			return CompactResult{}, e
		} else if ok {
			prev, e := c.readRecordAtLocked(last)
			if e != nil {
				return CompactResult{}, e
			}
			if prev.Compaction != nil && prev.Compaction.CommitID == req.CommitID {
				saved := append([]provider.Message{SummaryMessage(prev.Compaction.Summary)}, prev.Compaction.KeptMessages...)
				if prev.Compaction.UpToTurnSeq != hdr.LastTurnSeq || MessageDigest(saved) != MessageDigest(compactedMsgs) {
					return CompactResult{}, fmt.Errorf("stale or conflicting compaction replay")
				}
				if MessageDigest(current) != MessageDigest(saved) {
					if MessageDigest(current) != MessageDigest(source) {
						return CompactResult{}, fmt.Errorf("context changed before replay")
					}
					if e = c.writeCurrentContextLocked(compactedMsgs); e != nil {
						return CompactResult{}, e
					}
				}
				return CompactResult{Compacted: true, TokensBefore: tokensBefore, TokensAfter: tokensAfter, Summary: summary, Pointer: last}, nil
			}
		}
	}
	if MessageDigest(current) != MessageDigest(source) {
		return CompactResult{}, fmt.Errorf("context changed during compaction")
	}
	if err := ctx.Err(); err != nil {
		return CompactResult{}, err
	}
	now := time.Now().Unix()
	nextSeq, err := c.idx.nextRecordSeq()
	if err != nil {
		return CompactResult{}, err
	}
	var keptRecent []provider.Message
	if len(compactedMsgs) > 1 {
		keptRecent = append([]provider.Message(nil), compactedMsgs[1:]...)
	}
	compRec := &CompactionRecord{
		CommitID:     req.CommitID,
		StepEnd:      req.StepEnd,
		UpToTurnSeq:  snapLastTurnSeq,
		ModelID:      req.ModelID,
		Effort:       req.Effort,
		Summary:      summary,
		KeptMessages: keptRecent,
		TokensBefore: tokensBefore,
		TokensAfter:  tokensAfter,
		CreatedAt:    now,
	}
	rec := Record{
		Seq:        nextSeq,
		SessionID:  c.cfg.SessionID,
		TurnSeq:    snapLastTurnSeq,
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
	if snapLastTurnSeq > hdr.CompactionUpTo {
		hdr.CompactionUpTo = snapLastTurnSeq
	}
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
	var hits []searchHit
	for offset := 0; len(hits) < maxHits; offset += 64 {
		if err := ctx.Err(); err != nil {
			return HistoryResult{}, err
		}
		page, err := c.idx.searchFTS(query, 64, offset)
		if err != nil {
			return HistoryResult{}, err
		}
		for _, h := range page {
			if _, ok := req.DeliveredSeqs[h.seq]; ok {
				continue
			}
			rec, e := c.readRecordAtLocked(h.ptr)
			if e != nil {
				return HistoryResult{}, e
			}
			if strings.Contains(strings.ToLower(searchableTextLimit(rec, int(^uint(0)>>1))), strings.ToLower(query)) {
				hits = append(hits, h)
			}
			if len(hits) == maxHits {
				break
			}
		}
		if len(page) < 64 {
			break
		}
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
		fullText := searchableTextLimit(rec, int(^uint(0)>>1))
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

// LastCompaction reads only the most recent committed summary record.
// LastCompaction 按索引读取已提交的最新压缩记录。
func (c *Capsule) LastCompaction() (CompactionRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		if ptr, ok, err := c.idx.latestCompactionPointer(); err == nil && ok {
			if rec, e := c.readRecordAtLocked(ptr); e == nil && rec.Compaction != nil {
				return *rec.Compaction, true
			}
		}
	}
	return CompactionRecord{}, false
}
