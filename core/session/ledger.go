/*
    WITTYCODE APPLICATION

	Cross-model TokenLedger accounting and default session title derivation

    File    : core/session/ledger.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 03:35
	Note	: Pure Go layer 2 session runtime; split cleanly from session.go per docs/go_style_guide.md.
*/

package session

import (
	"sort"
	"strings"

	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region TokenLedger Methods -----------------------------------------------

// RecordCumulative applies a running cumulative usage figure for seriesKey, adding only the positive delta.
// RecordCumulative 为同一运行序列记录累计用量（仅叠加相比上次 seen 的正增量，换序列时全额计入）。
func (l *TokenLedger) RecordCumulative(seriesKey string, u provider.Usage) {
	if l.Seen == nil {
		l.Seen = make(map[string]provider.Usage)
	}
	prev, exists := l.Seen[seriesKey]
	if !exists {
		l.addUsage(u)
		l.Seen[seriesKey] = cloneUsage(u)
		return
	}

	delta := provider.Usage{
		InputTokens:  max(u.InputTokens-prev.InputTokens, 0),
		OutputTokens: max(u.OutputTokens-prev.OutputTokens, 0),
		CachedTokens: max(u.CachedTokens-prev.CachedTokens, 0),
	}
	if u.CacheWriteTokens != nil {
		prevWrite := 0
		if prev.CacheWriteTokens != nil {
			prevWrite = *prev.CacheWriteTokens
		}
		dw := max(*u.CacheWriteTokens-prevWrite, 0)
		delta.CacheWriteTokens = &dw
	}
	l.addUsage(delta)
	l.Seen[seriesKey] = cloneUsage(u)
}

// RecordTurnUsage adds one per-turn (non-cumulative) usage report directly into cumulative totals.
// RecordTurnUsage 直接累加单轮独立统计的 Token 用量到总账本中。
func (l *TokenLedger) RecordTurnUsage(u provider.Usage) {
	l.addUsage(u)
}

// RecordTurnUsageForModel adds one per-turn usage report (including any SubModels breakdown) into both aggregate totals and per-model breakdown.
// RecordTurnUsageForModel 同时将单轮主模型与子代理 SubModels 的 Token 用量累加到会话总计与分模型账本中。
func (l *TokenLedger) RecordTurnUsageForModel(modelID string, u provider.Usage) {
	l.recordSingleModelUsage(modelID, u)
	if len(u.SubModels) == 0 {
		return
	}
	subKeys := make([]string, 0, len(u.SubModels))
	for k := range u.SubModels {
		subKeys = append(subKeys, k)
	}
	sort.Strings(subKeys)
	for _, subModelID := range subKeys {
		su := u.SubModels[subModelID]
		if su.InputTokens > 0 {
			l.SubInput += su.InputTokens
		}
		if su.OutputTokens > 0 {
			l.SubOutput += su.OutputTokens
		}
		if su.CachedTokens > 0 {
			l.SubCached += su.CachedTokens
		}
		if su.CacheWriteTokens != nil {
			l.SubHasCacheWrite = true
			if *su.CacheWriteTokens > 0 {
				l.SubCacheWrite += *su.CacheWriteTokens
			}
		}
		l.recordSingleModelUsage(subModelID, provider.Usage{
			InputTokens:      su.InputTokens,
			CachedTokens:     su.CachedTokens,
			OutputTokens:     su.OutputTokens,
			ReasoningTokens:  su.ReasoningTokens,
			CacheWriteTokens: su.CacheWriteTokens,
		})
	}
}

// recordSingleModelUsage adds one model's non-negative token counters into aggregate totals and l.ByModel[modelID].
// recordSingleModelUsage 将单个具体模型的非负 Token 计数分别计入总账本与 ByModel 分模型账本。
func (l *TokenLedger) recordSingleModelUsage(modelID string, u provider.Usage) {
	l.addUsage(u)
	key := strings.TrimSpace(modelID)
	if key == "" {
		return
	}
	if l.ByModel == nil {
		l.ByModel = make(map[string]ModelTokenTotals)
	}
	cur := l.ByModel[key]
	if u.InputTokens > 0 {
		cur.Input += u.InputTokens
	}
	if u.OutputTokens > 0 {
		cur.Output += u.OutputTokens
	}
	if u.CachedTokens > 0 {
		cur.Cached += u.CachedTokens
	}
	if u.CacheWriteTokens != nil {
		cur.HasCacheWrite = true
		if *u.CacheWriteTokens > 0 {
			cur.CacheWrite += *u.CacheWriteTokens
		}
	}
	l.ByModel[key] = cur
}

// addUsage increments aggregate counters using non-negative values.
// addUsage 以非负方式累加单次用量到总计字段。
func (l *TokenLedger) addUsage(u provider.Usage) {
	if u.InputTokens > 0 {
		l.TotalInput += u.InputTokens
	}
	if u.OutputTokens > 0 {
		l.TotalOutput += u.OutputTokens
	}
	if u.CachedTokens > 0 {
		l.TotalCached += u.CachedTokens
	}
	if u.CacheWriteTokens != nil {
		l.HasCacheWrite = true
		if *u.CacheWriteTokens > 0 {
			l.TotalCacheWrite += *u.CacheWriteTokens
		}
	}
}

// rebuildLedgerFromTurns reconstructs per-model token totals from persisted TurnRecords when upgrading legacy ledgers.
// rebuildLedgerFromTurns 为旧版未记录分模型明细的会话从历史分片回合重建完整的分模型 Token 账本。
func rebuildLedgerFromTurns(turns []capsule.TurnRecord) TokenLedger {
	var rebuilt TokenLedger
	for _, turn := range turns {
		if turn.Usage == nil {
			continue
		}
		rebuilt.RecordTurnUsageForModel(turn.ModelID, *turn.Usage)
	}
	return rebuilt
}

// cloneUsage returns a deep copy of u (including its optional CacheWriteTokens pointer and SubModels map).
// cloneUsage 深拷贝 Usage 结构体、CacheWriteTokens 指针与 SubModels 子模型用量字典。
func cloneUsage(u provider.Usage) provider.Usage {
	out := u
	if u.CacheWriteTokens != nil {
		v := *u.CacheWriteTokens
		out.CacheWriteTokens = &v
	}
	if len(u.SubModels) > 0 {
		out.SubModels = make(map[string]provider.ModelUsage, len(u.SubModels))
		for k, v := range u.SubModels {
			cp := v
			if v.CacheWriteTokens != nil {
				cw := *v.CacheWriteTokens
				cp.CacheWriteTokens = &cw
			}
			out.SubModels[k] = cp
		}
	}
	return out
}

//endregion -----------------------------------------------------------------

// region Title Derivation --------------------------------------------------

// IsPlaceholderTitle reports whether title is empty or an un-named default placeholder that should be auto-titled.
// IsPlaceholderTitle 判断会话标题是否为空或默认占位名（需要由首轮用户消息自动命名）。
func IsPlaceholderTitle(title string) bool {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "", "new session", "new conversation", "untitled session", "untitled", "新对话", "新建会话":
		return true
	default:
		return false
	}
}

// DeriveTitleFromText produces a concise sidebar title from raw user prompt text, stripping context headers and command prefixes.
// DeriveTitleFromText 从用户提示词文本中提取简洁侧栏标题，自动剥离代码引用头与 /goal 命令前缀。
func DeriveTitleFromText(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "New Session"
	}
	// Strip leading "[Ask ...]" / "[Ref ...]" context blocks prepended by desktop Pro editor chips.
	for strings.HasPrefix(text, "[Ask ") || strings.HasPrefix(text, "[Ref ") {
		if idx := strings.Index(text, "\n\n"); idx >= 0 {
			text = strings.TrimSpace(text[idx+2:])
		} else if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = strings.TrimSpace(text[idx+1:])
		} else {
			break
		}
	}
	// Strip leading "/goal " command wrapper while preserving the actual goal statement.
	if len(text) >= 5 && strings.EqualFold(text[:5], "/goal") && (len(text) == 5 || text[5] == ' ' || text[5] == '\t' || text[5] == '\n') {
		text = strings.TrimSpace(text[5:])
	}
	// Take the first non-empty line, strip leading markdown heading/quote markers, and collapse whitespace.
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>*-\t "))
		if trimmed != "" {
			text = trimmed
			break
		}
	}
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed == "" {
		return "New Session"
	}
	runes := []rune(collapsed)
	if len(runes) > 36 {
		return string(runes[:36]) + "…"
	}
	return collapsed
}

// deriveSessionTitle produces a concise default sidebar title from the first user message,
// preferring the user's own question text over prepended <file> attachment blocks or quote headers.
// deriveSessionTitle 从首条用户消息中提取简洁的默认侧栏标题，优先取用户提问正文而非前置附件块。
func deriveSessionTitle(parts []provider.Part) string {
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		if p.Kind != provider.PartText {
			continue
		}
		trimmed := strings.TrimSpace(p.Text)
		if trimmed == "" || isAttachmentPartText(trimmed) {
			continue
		}
		if strings.HasPrefix(trimmed, "[Ref ") || strings.HasPrefix(trimmed, "[Ask ") {
			continue
		}
		return DeriveTitleFromText(trimmed)
	}
	for _, p := range parts {
		if p.Kind == provider.PartText && strings.TrimSpace(p.Text) != "" {
			return DeriveTitleFromText(capsule.CompactUserFileTagForWindow(p.Text))
		}
	}
	return "New Session"
}

//endregion -----------------------------------------------------------------
