/*
    WITTYCODE APPLICATION

	ACP session/update stream decoding, token metric estimation, and reverse permission/elicitation bridging

    File    : core/provider/acp/stream_decode.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 05:25
	Note	: Pure Go layer 0 ACP streaming notification decoder and reverse RPC bridge; split cleanly from protocol.go.
*/

package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"wittycode/core/provider"
)

// region Stream Update Decoding & Reverse RPC ------------------------------

// applyACPUpdate maps one ACP session/update notification into StreamEmitter calls and updates turn telemetry.
// applyACPUpdate 将单条 ACP session/update 通知映射为统一 StreamEmitter 事件，并记录上下文窗口与 Token 计量。
func applyACPUpdate(em *provider.StreamEmitter, upd acpSessionUpdateParams, metrics *acpTurnMetrics) error {
	u := upd.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		cType, cText := decodeACPTextContent(u.Content)
		if cText != "" {
			if isACPThoughtContentType(cType) {
				if metrics != nil {
					metrics.reasonChars += len([]rune(cText))
				}
				return em.PushReasoning("acp_rsn", cText)
			}
			if metrics != nil {
				metrics.textChars += len([]rune(cText))
			}
			return em.PushText("acp_msg", cText)
		}
	case "agent_thought_chunk", "thought_chunk", "reasoning_chunk":
		_, cText := decodeACPTextContent(u.Content)
		if cText != "" {
			if metrics != nil {
				metrics.reasonChars += len([]rune(cText))
			}
			return em.PushReasoning("acp_rsn", cText)
		}
	case "usage_update":
		if metrics != nil {
			if isACPSubagentContextMeta(u.Meta) {
				recordACPSubagentUsageUpdate(metrics, u.Usage, u.Meta)
				if liveSnap, ok := buildLiveACPUsageSnapshot(metrics); ok {
					return emitThrottledACPUsage(em, metrics, liveSnap)
				}
			} else {
				recordACPUsageUpdate(metrics, u.Used, u.Size, u.Usage, u.Meta)
				if metrics.hasUsage {
					if metrics.profileID == "antigravity" {
						ensureRootTranscriptLazy(metrics)
						if metrics.rootTranscript != nil {
							metrics.rootTranscript.poll()
						}
					}
					if liveSnap, ok := buildLiveACPUsageSnapshot(metrics); ok {
						return emitThrottledACPUsage(em, metrics, liveSnap)
					}
					em.SetUsage(metrics.usage)
				}
			}
		}
	case "plan":
		entriesRaw := strings.TrimSpace(string(u.Entries))
		if entriesRaw != "" && entriesRaw != "null" {
			return em.EmitToolProgress(provider.ToolProgress{
				CallID: "acp:plan",
				Name:   "plan",
				Status: "completed",
				Title:  "Plan",
				Input:  u.Entries,
			})
		}
	case "tool_call", "tool_call_update":
		outText := strings.TrimSpace(string(u.RawOutput))
		if outText == "null" {
			outText = ""
		}
		if outText == "" {
			outText = decodeACPToolContentText(u.Content)
		}
		if outText == "" {
			outText = decodeACPToolMetaOutput(u.Meta, u.Usage)
		}
		enrichedOut := registerOrPollSubagentFromTool(metrics, u.ToolCallID, u.Kind, u.Title, u.Status, u.RawInput, outText, u.Meta, u.Usage)
		if err := em.EmitToolProgress(provider.ToolProgress{
			CallID: u.ToolCallID,
			Name:   u.Kind,
			Status: u.Status,
			Title:  u.Title,
			Input:  u.RawInput,
			Output: enrichedOut,
		}); err != nil {
			return err
		}
		return pollActiveSubagentOnChildTool(em, metrics, u.ToolCallID)
	}
	return nil
}

// decodeACPTextContent extracts (type, text) from a JSON object content block in message or thought chunks.
// decodeACPTextContent 从消息或思考增量块的对象格式 content 字段中提取类型与文本内容。
func decodeACPTextContent(raw json.RawMessage) (string, string) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed[0] != '{' {
		return "", ""
	}
	var obj struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return "", ""
	}
	return obj.Type, obj.Text
}

// decodeACPToolContentText extracts human-readable text or diff summaries from an ACP tool_call/tool_call_update content array.
// decodeACPToolContentText 从 ACP tool_call/tool_call_update 的数组格式 content 中提取可读文本、差异路径或资源摘要。
func decodeACPToolContentText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if trimmed[0] == '{' {
		_, txt := decodeACPTextContent(raw)
		txt = strings.TrimSpace(txt)
		if len(txt) > 16384 {
			return trimUTF8Prefix(txt, 16384) + "\n… (truncated)"
		}
		return txt
	}
	if trimmed[0] != '[' {
		return ""
	}
	var items []struct {
		Type    string  `json:"type"`
		Text    string  `json:"text"`
		Path    string  `json:"path"`
		OldText *string `json:"oldText"`
		Content *struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Name     string `json:"name"`
			URI      string `json:"uri"`
			Resource *struct {
				Text string `json:"text"`
			} `json:"resource"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		switch it.Type {
		case "diff":
			if p := strings.TrimSpace(it.Path); p != "" {
				if it.OldText == nil {
					parts = append(parts, "A "+p)
				} else {
					parts = append(parts, "M "+p)
				}
			}
		case "text":
			if t := strings.TrimSpace(it.Text); t != "" {
				parts = append(parts, t)
			}
		default:
			if it.Content != nil {
				if t := strings.TrimSpace(it.Content.Text); t != "" {
					parts = append(parts, t)
				} else if it.Content.Resource != nil && strings.TrimSpace(it.Content.Resource.Text) != "" {
					parts = append(parts, strings.TrimSpace(it.Content.Resource.Text))
				} else if it.Content.Type == "resource_link" {
					if lbl := strings.TrimSpace(it.Content.Name); lbl != "" {
						parts = append(parts, lbl)
					} else if uri := strings.TrimSpace(it.Content.URI); uri != "" {
						parts = append(parts, uri)
					}
				}
			}
		}
	}
	joined := strings.Join(parts, "\n")
	if len(joined) > 16384 {
		return trimUTF8Prefix(joined, 16384) + "\n… (truncated)"
	}
	return joined
}

// trimUTF8Prefix returns the longest valid UTF-8 prefix of s whose byte length does not exceed maxBytes.
// trimUTF8Prefix 按 UTF-8 码点边界安全截断字符串，避免在多字节中文字符中间切出乱码。
func trimUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) == 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// isACPThoughtContentType reports whether an ACP content block type represents hidden reasoning/thinking text.
// isACPThoughtContentType 判断 ACP 内容块类型是否属于应折叠隐藏的思考/推理文本。
func isACPThoughtContentType(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "thinking", "reasoning", "thought", "redacted_thinking":
		return true
	default:
		return false
	}
}

// isACPSubagentContextMeta reports whether an ACP notification _meta carries a subagent-scoped context marker (e.g. Devin cognition.ai/subagent_context).
// isACPSubagentContextMeta 判断 ACP 通知的 _meta 是否带有子代理作用域标记（如 Devin 的 cognition.ai/subagent_context），避免子代理用量覆盖或重复计入主会话。
func isACPSubagentContextMeta(rawMeta json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(rawMeta))
	if len(trimmed) == 0 || trimmed == "null" || trimmed[0] != '{' {
		return false
	}
	var m map[string]any
	if json.Unmarshal(rawMeta, &m) != nil || len(m) == 0 {
		return false
	}
	for _, key := range []string{"cognition.ai/subagent_context", "subagent_context", "subagentContext"} {
		val, ok := m[key]
		if !ok || val == nil {
			continue
		}
		switch v := val.(type) {
		case bool:
			if v {
				return true
			}
		case string:
			if strings.TrimSpace(v) != "" {
				return true
			}
		case map[string]any:
			if len(v) > 0 {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// decodeACPToolMetaOutput extracts optional sub-agent conversationId or token usage carried in tool_call/_meta when rawOutput is empty.
// decodeACPToolMetaOutput 在 tool_call/tool_call_update 缺少 rawOutput 时，从 _meta 或结构化 usage 字段提取子代理 conversationId 与 Token 明细，供上层 Team 面板消费。
func decodeACPToolMetaOutput(rawMeta json.RawMessage, explicitUsage *acpUsageFields) string {
	var convID string
	var nestedUsageRaw json.RawMessage
	trimmed := strings.TrimSpace(string(rawMeta))
	if len(trimmed) > 0 && trimmed != "null" && trimmed[0] == '{' {
		var m map[string]json.RawMessage
		if json.Unmarshal(rawMeta, &m) == nil {
			for _, key := range []string{"conversationId", "conversation_id", "subagentConversationId", "subagent_conversation_id"} {
				if raw, ok := m[key]; ok {
					var s string
					if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
						convID = strings.TrimSpace(s)
						break
					}
				}
			}
			for _, key := range []string{"usage", "tokenUsage"} {
				if raw, ok := m[key]; ok && len(strings.TrimSpace(string(raw))) > 0 {
					nestedUsageRaw = raw
					break
				}
			}
		}
	}
	usage := parseACPUsageMeta(explicitUsage, rawMeta)
	if usage == nil && len(nestedUsageRaw) > 0 {
		usage = parseACPUsageMeta(nil, nestedUsageRaw)
	}
	if convID == "" && usage == nil {
		return ""
	}
	payload := make(map[string]any, 2)
	if convID != "" {
		payload["conversationId"] = convID
	}
	if usage != nil {
		total := usage.InputTokens + usage.OutputTokens + usage.CachedTokens
		if usage.CacheWriteTokens != nil {
			total += *usage.CacheWriteTokens
		}
		payload["usage"] = map[string]int{
			"inputTokens":  usage.InputTokens,
			"outputTokens": usage.OutputTokens,
			"cachedTokens": usage.CachedTokens,
			"totalTokens":  total,
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// recordACPUsageUpdate merges ACP usage_update fields (standard used/size plus optional vendor token breakdowns) into metrics.
// recordACPUsageUpdate 合并 ACP usage_update 上报的上下文占用（used/size）与可选原厂 Token 明细到单轮计量器。
func recordACPUsageUpdate(m *acpTurnMetrics, used, size int, explicit *acpUsageFields, rawMeta json.RawMessage) {
	if used > 0 {
		m.contextUsed = used
	}
	if size > 0 {
		m.contextWindow = size
	}
	parsed := parseACPUsageMeta(explicit, rawMeta)
	if parsed != nil {
		u := *parsed
		if m.contextUsed > 0 {
			u.ContextUsed = m.contextUsed
		}
		if m.contextWindow > 0 {
			u.ContextWindow = m.contextWindow
		}
		m.usage = u
		m.usageIsEstimate = false
		m.hasUsage = true
		return
	}
	if m.contextUsed > 0 || m.contextWindow > 0 {
		// Once an exact wire usage breakdown has arrived in this turn, a subsequent watermark-only {used, size} frame
		// updates context occupancy only and MUST NOT regress usageIsEstimate back to true or overwrite exact counters.
		if m.hasUsage && !m.usageIsEstimate {
			if m.contextUsed > 0 {
				m.usage.ContextUsed = m.contextUsed
			}
			if m.contextWindow > 0 {
				m.usage.ContextWindow = m.contextWindow
			}
			return
		}
		estOut := estimateACPTokens(m.textChars + m.reasonChars)
		if m.contextUsed > 0 && estOut > m.contextUsed {
			estOut = m.contextUsed
		}
		estIn := m.contextUsed - estOut
		if estIn < 0 {
			estIn = 0
		}
		m.usage = provider.Usage{
			InputTokens:   estIn,
			OutputTokens:  estOut,
			ContextUsed:   m.contextUsed,
			ContextWindow: m.contextWindow,
		}
		m.usageIsEstimate = true
		m.hasUsage = true
	}
}

// recordACPSubagentUsageUpdate records a subagent-scoped ACP usage_update (e.g. Devin cognition.ai/subagent_context)
// into subagent ledgers without mutating root metrics.usage or metrics.contextUsed.
// recordACPSubagentUsageUpdate 记录带子代理上下文标记的 ACP usage_update（如 Devin）至子代理账本，严格保持主会话 usage 与 contextUsed 不受污染。
func recordACPSubagentUsageUpdate(m *acpTurnMetrics, explicit *acpUsageFields, rawMeta json.RawMessage) {
	if m == nil {
		return
	}
	convID, modelID, parsed := extractMetaSubagentUsage(rawMeta, explicit)
	if parsed == nil {
		return
	}
	if convID != "" {
		recordTrackedSubagentWireUsage(m, convID, "", "", "", modelID, *parsed)
		return
	}
	bucket := normalizeSubagentBucketModel(m.profileID, modelID)
	if m.devinSubModels == nil {
		m.devinSubModels = make(map[string]provider.ModelUsage)
	}
	// Without a conversationId, treat repeated subagent usage_update frames as monotonic snapshots per model bucket to prevent double-counting.
	mergeMonotonicModelUsage(m.devinSubModels, bucket, usageToModelUsage(*parsed))
}

// extractMetaSubagentUsage extracts optional (conversationId, model, Usage) from ACP _meta and/or explicit usage fields.
// extractMetaSubagentUsage 从 ACP 扩展 _meta 与结构化 usage 字段中解析子代理会话 ID、模型名及 Token 明细。
func extractMetaSubagentUsage(rawMeta json.RawMessage, explicit *acpUsageFields) (convID, modelID string, parsed *provider.Usage) {
	var nestedUsageRaw json.RawMessage
	trimmed := strings.TrimSpace(string(rawMeta))
	if len(trimmed) > 0 && trimmed != "null" && trimmed[0] == '{' {
		var m map[string]json.RawMessage
		if json.Unmarshal(rawMeta, &m) == nil {
			for _, key := range []string{"conversationId", "conversation_id", "subagentConversationId", "subagent_conversation_id"} {
				if raw, ok := m[key]; ok {
					var s string
					if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
						convID = strings.TrimSpace(s)
						break
					}
				}
			}
			for _, key := range []string{"model", "modelId", "model_id"} {
				if raw, ok := m[key]; ok {
					var s string
					if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
						modelID = strings.TrimSpace(s)
						break
					}
				}
			}
			for _, key := range []string{"usage", "tokenUsage"} {
				if raw, ok := m[key]; ok && len(bytes.TrimSpace(raw)) > 0 {
					nestedUsageRaw = raw
					break
				}
			}
		}
	}
	parsed = parseACPUsageMeta(explicit, rawMeta)
	if parsed == nil && len(nestedUsageRaw) > 0 {
		parsed = parseACPUsageMeta(nil, nestedUsageRaw)
	}
	return convID, modelID, parsed
}

// recordTrackedSubagentWireUsage merges wire-reported subagent token usage (e.g. Devin) into m.subagents[convID].
// recordTrackedSubagentWireUsage 将协议直推的子代理 Token 用量合并至对应 conversationId 的追踪槽位中。
func recordTrackedSubagentWireUsage(
	m *acpTurnMetrics,
	convID, callID, kind, title, modelID string,
	u provider.Usage,
) {
	if m == nil {
		return
	}
	key := strings.ToLower(strings.TrimSpace(convID))
	if key == "" {
		bucket := normalizeSubagentBucketModel(m.profileID, modelID)
		if m.devinSubModels == nil {
			m.devinSubModels = make(map[string]provider.ModelUsage)
		}
		mergeMonotonicModelUsage(m.devinSubModels, bucket, usageToModelUsage(u))
		return
	}
	if m.subagents == nil {
		m.subagents = make(map[string]*trackedSubagent)
	}
	sub, exists := m.subagents[key]
	if !exists {
		sub = &trackedSubagent{
			convID: convID,
			callID: callID,
			name:   kind,
			title:  title,
		}
		m.subagents[key] = sub
	} else {
		if callID != "" && sub.callID == "" {
			sub.callID = callID
		}
		if kind != "" && sub.name == "" {
			sub.name = kind
		}
		if title != "" && sub.title == "" {
			sub.title = title
		}
	}
	if norm := normalizeSubagentBucketModel(m.profileID, modelID); norm != "" && modelID != "" {
		sub.wireModel = norm
	}
	mu := usageToModelUsage(u)
	sub.wireUsage.InputTokens = max(sub.wireUsage.InputTokens, mu.InputTokens)
	sub.wireUsage.CachedTokens = max(sub.wireUsage.CachedTokens, mu.CachedTokens)
	sub.wireUsage.OutputTokens = max(sub.wireUsage.OutputTokens, mu.OutputTokens)
	sub.wireUsage.ReasoningTokens = max(sub.wireUsage.ReasoningTokens, mu.ReasoningTokens)
	if mu.CacheWriteTokens != nil {
		cw := *mu.CacheWriteTokens
		if sub.wireUsage.CacheWriteTokens == nil || cw > *sub.wireUsage.CacheWriteTokens {
			sub.wireUsage.CacheWriteTokens = &cw
		}
	}
	sub.hasWire = true
}

// normalizeSubagentBucketModel formats a subagent model key for SubModels using profileID as namespace fallback.
// normalizeSubagentBucketModel 规范化子代理分模型键名（若上游未上报具体模型则回落至 "acp:<profile>:subagent"）。
func normalizeSubagentBucketModel(profileID, rawModel string) string {
	clean := strings.TrimSpace(rawModel)
	prof := strings.ToLower(strings.TrimSpace(profileID))
	if prof == "" {
		prof = "devin"
	}
	if clean == "" {
		return "acp:" + prof + ":subagent"
	}
	if strings.HasPrefix(strings.ToLower(clean), "acp:") {
		return clean
	}
	return "acp:" + prof + ":" + clean
}

// usageToModelUsage converts a provider.Usage into a provider.ModelUsage copying any CacheWriteTokens pointer.
// usageToModelUsage 将 provider.Usage 转换为 provider.ModelUsage 并拷贝可选的缓存写入计数指针。
func usageToModelUsage(u provider.Usage) provider.ModelUsage {
	out := provider.ModelUsage{
		InputTokens:     max(0, u.InputTokens),
		CachedTokens:    max(0, u.CachedTokens),
		OutputTokens:    max(0, u.OutputTokens),
		ReasoningTokens: max(0, u.ReasoningTokens),
	}
	if u.CacheWriteTokens != nil {
		v := max(0, *u.CacheWriteTokens)
		out.CacheWriteTokens = &v
	}
	return out
}

// addModelUsage accumulates delta into dst[modelID] safely copying CacheWriteTokens pointers.
// addModelUsage 将增量 ModelUsage 安全累加至 dst[modelID]。
func addModelUsage(dst map[string]provider.ModelUsage, modelID string, delta provider.ModelUsage) {
	if strings.TrimSpace(modelID) == "" {
		return
	}
	cur := dst[modelID]
	cur.InputTokens += max(0, delta.InputTokens)
	cur.CachedTokens += max(0, delta.CachedTokens)
	cur.OutputTokens += max(0, delta.OutputTokens)
	cur.ReasoningTokens += max(0, delta.ReasoningTokens)
	if delta.CacheWriteTokens != nil {
		v := max(0, *delta.CacheWriteTokens)
		if cur.CacheWriteTokens == nil {
			cur.CacheWriteTokens = &v
		} else {
			sum := *cur.CacheWriteTokens + v
			cur.CacheWriteTokens = &sum
		}
	}
	dst[modelID] = cur
}

// mergeMonotonicModelUsage stores the monotonic maximum of snap into dst[modelID] so repeated cumulative wire updates never double-count.
// mergeMonotonicModelUsage 对未带 conversationId 的协议直推子代理用量按模型桶取单调最大值，防止重复帧双计。
func mergeMonotonicModelUsage(dst map[string]provider.ModelUsage, modelID string, snap provider.ModelUsage) {
	if strings.TrimSpace(modelID) == "" {
		return
	}
	cur := dst[modelID]
	cur.InputTokens = max(cur.InputTokens, max(0, snap.InputTokens))
	cur.CachedTokens = max(cur.CachedTokens, max(0, snap.CachedTokens))
	cur.OutputTokens = max(cur.OutputTokens, max(0, snap.OutputTokens))
	cur.ReasoningTokens = max(cur.ReasoningTokens, max(0, snap.ReasoningTokens))
	if snap.CacheWriteTokens != nil {
		v := max(0, *snap.CacheWriteTokens)
		if cur.CacheWriteTokens == nil || v > *cur.CacheWriteTokens {
			cur.CacheWriteTokens = &v
		}
	}
	dst[modelID] = cur
}

// finalizeACPUsage reconciles final turn usage with optional promptResult usage/meta, streamed output length,
// and exact sidecar root/subagent telemetry while strictly isolating root ContextUsed from subagent context windows.
// finalizeACPUsage 在回合结束前汇总终态用量、侧车精准主会话与子代理 SubModels 分模型账本，确保根会话 ContextUsed 绝不被子代理污染。
func finalizeACPUsage(m *acpTurnMetrics, promptUsage *acpUsageFields, promptMeta json.RawMessage) (provider.Usage, bool) {
	if m == nil {
		return provider.Usage{}, false
	}
	var (
		u  provider.Usage
		ok bool
	)
	if parsed := parseACPUsageMeta(promptUsage, promptMeta); parsed != nil {
		u = *parsed
		if m.contextUsed > 0 && u.ContextUsed == 0 {
			u.ContextUsed = m.contextUsed
		}
		if m.contextWindow > 0 && u.ContextWindow == 0 {
			u.ContextWindow = m.contextWindow
		}
		ok = true
	} else if m.hasUsage {
		u = m.usage
		if u.OutputTokens == 0 && (m.textChars+m.reasonChars) > 0 {
			estOut := estimateACPTokens(m.textChars + m.reasonChars)
			if m.contextUsed > 0 && estOut > m.contextUsed {
				estOut = m.contextUsed
			}
			u.OutputTokens = estOut
			if m.contextUsed > 0 {
				u.InputTokens = max(0, m.contextUsed-estOut)
			}
		}
		ok = true
	} else if m.textChars+m.reasonChars > 0 {
		estOut := estimateACPTokens(m.textChars + m.reasonChars)
		u = provider.Usage{
			OutputTokens:  estOut,
			ContextUsed:   m.contextUsed,
			ContextWindow: m.contextWindow,
		}
		ok = true
	}

	u, ok = overlayRootTranscriptUsage(m, u, ok)
	if subModels := aggregateACPSubModels(m); len(subModels) > 0 {
		u.SubModels = subModels
		ok = true
	}
	return u, ok
}

// parseACPUsageMeta extracts explicit token breakdown counters from structured usage or vendor _meta payloads.
// parseACPUsageMeta 从结构化 usage 字段或厂商扩展 _meta 字典中提取精确的输入/输出/缓存 Token 计数。
func parseACPUsageMeta(explicit *acpUsageFields, rawMeta json.RawMessage) *provider.Usage {
	if explicit != nil && (explicit.InputTokens > 0 || explicit.OutputTokens > 0 || explicit.CachedReadTokens > 0 || explicit.TotalTokens > 0) {
		inTok := explicit.InputTokens
		outTok := explicit.OutputTokens
		if inTok == 0 && explicit.TotalTokens > outTok {
			inTok = explicit.TotalTokens - outTok
		}
		return &provider.Usage{
			InputTokens:      inTok,
			OutputTokens:     outTok,
			CachedTokens:     explicit.CachedReadTokens,
			ReasoningTokens:  explicit.ReasoningTokens,
			CacheWriteTokens: explicit.CacheWriteTokens,
		}
	}
	if len(strings.TrimSpace(string(rawMeta))) == 0 || strings.TrimSpace(string(rawMeta)) == "null" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(rawMeta, &m) != nil || len(m) == 0 {
		return nil
	}
	readInt := func(keys ...string) (int, bool) {
		for _, k := range keys {
			if raw, ok := m[k]; ok {
				switch v := raw.(type) {
				case float64:
					if v >= 0 {
						return int(v), true
					}
				}
			}
		}
		return 0, false
	}
	inTok, hasIn := readInt("inputTokens", "input_tokens", "cognition.ai/inputTokens", "factory/inputTokens")
	outTok, hasOut := readInt("outputTokens", "output_tokens", "cognition.ai/outputTokens", "factory/outputTokens")
	cachedTok, hasCached := readInt("cachedReadTokens", "cached_read_tokens", "cachedTokens", "cognition.ai/cachedReadTokens")
	reasonTok, _ := readInt("reasoningTokens", "reasoning_tokens", "thoughtTokens")
	cwTok, hasCW := readInt("cacheWriteTokens", "cache_write_tokens", "cachedWriteTokens")
	if !hasIn && !hasOut && !hasCached {
		return nil
	}
	u := &provider.Usage{
		InputTokens:     inTok,
		OutputTokens:    outTok,
		CachedTokens:    cachedTok,
		ReasoningTokens: reasonTok,
	}
	if hasCW {
		v := cwTok
		u.CacheWriteTokens = &v
	}
	return u
}

// estimateACPTokens approximates output token count from streamed rune length when an ACP agent only reports aggregate context used/size.
// estimateACPTokens 在 ACP 代理仅上报汇总上下文占用（used/size）时，按流式字符数保守估算输出 Token 数以支撑 TPS 展示。
func estimateACPTokens(runes int) int {
	if runes <= 0 {
		return 0
	}
	est := (runes + 2) / 3
	if est < 1 {
		return 1
	}
	return est
}

// extractACPCommand extracts the real shell command string from rawInput (command/cmd/CommandLine/commandLine, string or string[], plus optional args).
// extractACPCommand 从 rawInput 中提取真实待执行命令（兼容 command/cmd/CommandLine/commandLine 字符串或数组及附加 args 字段）。
func extractACPCommand(rawInput json.RawMessage) string {
	if !isNonNullJSON(rawInput) {
		return ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(rawInput, &obj) != nil || len(obj) == 0 {
		return ""
	}
	formatArgList := func(raw json.RawMessage) string {
		if !isNonNullJSON(raw) {
			return ""
		}
		var single string
		if json.Unmarshal(raw, &single) == nil {
			return strings.TrimSpace(single)
		}
		var arr []string
		if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
			parts := make([]string, 0, len(arr))
			for _, item := range arr {
				s := strings.TrimSpace(item)
				if s == "" {
					continue
				}
				if strings.ContainsAny(s, " \t") && !strings.HasPrefix(s, `"`) && !strings.HasPrefix(s, `'`) {
					s = `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
				}
				parts = append(parts, s)
			}
			return strings.Join(parts, " ")
		}
		return ""
	}
	extractFromMap := func(m map[string]json.RawMessage) string {
		for _, key := range []string{"command", "cmd", "CommandLine", "commandLine"} {
			if raw, ok := m[key]; ok {
				cmd := formatArgList(raw)
				if cmd == "" {
					continue
				}
				if argsRaw, hasArgs := m["args"]; hasArgs {
					if extra := formatArgList(argsRaw); extra != "" {
						cmd += " " + extra
					}
				}
				return cmd
			}
		}
		return ""
	}
	if cmd := extractFromMap(obj); cmd != "" {
		return cmd
	}
	for _, nestedKey := range []string{"input", "arguments", "params"} {
		if nestedRaw, ok := obj[nestedKey]; ok && isNonNullJSON(nestedRaw) {
			var nested map[string]json.RawMessage
			if json.Unmarshal(nestedRaw, &nested) == nil {
				if cmd := extractFromMap(nested); cmd != "" {
					return cmd
				}
			}
		}
	}
	return ""
}

// extractACPPaths collects target file paths and working directories (cwd/workingDirectory) from rawInput, locations, and diff content.
// extractACPPaths 从 rawInput（含 cwd/workingDirectory）、locations 数组与 diff 内容块中提取去重后的目标路径列表。
func extractACPPaths(rawInput json.RawMessage, locations []acpToolLocation, content json.RawMessage) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(p string) {
		clean := strings.TrimSpace(p)
		if clean == "" {
			return
		}
		key := strings.ToLower(clean)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, clean)
	}
	collectRawValue := func(raw json.RawMessage) {
		if !isNonNullJSON(raw) {
			return
		}
		var single string
		if json.Unmarshal(raw, &single) == nil {
			add(single)
			return
		}
		var arr []string
		if json.Unmarshal(raw, &arr) == nil {
			for _, s := range arr {
				add(s)
			}
		}
	}
	collectFromMap := func(m map[string]json.RawMessage) {
		pathKeys := []string{
			"path", "Path", "file_path", "filePath", "target_file", "targetFile",
			"source_path", "sourcePath", "dest_path", "destPath", "destination",
			"cwd", "workingDirectory", "working_directory", "workdir", "directory", "dir",
			"paths", "files",
		}
		for _, k := range pathKeys {
			if raw, ok := m[k]; ok {
				collectRawValue(raw)
			}
		}
	}
	if isNonNullJSON(rawInput) {
		var obj map[string]json.RawMessage
		if json.Unmarshal(rawInput, &obj) == nil {
			collectFromMap(obj)
			for _, nestedKey := range []string{"input", "arguments", "params"} {
				if nestedRaw, ok := obj[nestedKey]; ok && isNonNullJSON(nestedRaw) {
					var nested map[string]json.RawMessage
					if json.Unmarshal(nestedRaw, &nested) == nil {
						collectFromMap(nested)
					}
				}
			}
		}
	}
	for _, loc := range locations {
		add(loc.Path)
	}
	if isNonNullJSON(content) {
		var arr []struct {
			Type string `json:"type"`
			Path string `json:"path"`
		}
		if json.Unmarshal(content, &arr) == nil {
			for _, item := range arr {
				add(item.Path)
			}
		} else {
			var single struct {
				Type string `json:"type"`
				Path string `json:"path"`
			}
			if json.Unmarshal(content, &single) == nil {
				add(single.Path)
			}
		}
	}
	return out
}

// handleACPReverseRequest delegates permission prompts and user questions upward to core/session via onInteract,
// backfilling toolCall metadata from toolCalls when session/request_permission carries only toolCallId or partial fields.
// handleACPReverseRequest 将代理反向发起的权限审批与提问委托给上层 core/session，并按 toolCallId 从工具调用表回填真实命令、路径与原始入参。
func handleACPReverseRequest(
	ctx context.Context,
	method string,
	params json.RawMessage,
	onInteract provider.InteractFunc,
	toolCalls *acpToolCallTable,
) (any, error) {
	switch method {
	case "session/request_permission":
		var req acpPermissionParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &provider.RPCError{Code: -32602, Message: "invalid permission params"}
		}

		var reply acpPermissionReply
		if onInteract == nil {
			reply.Outcome.Outcome = "cancelled"
			return reply, nil
		}

		ir := provider.InteractionRequest{Kind: provider.InteractionPermission}
		if req.ToolCall != nil {
			merged := toolCalls.mergePermission(req.ToolCall)
			ir.CallID = merged.ToolCallID
			ir.Title = merged.Title
			if strings.TrimSpace(ir.Title) == "" {
				ir.Title = merged.Name
			}
			ir.Detail = merged.Kind
			ir.Command = extractACPCommand(merged.RawInput)
			ir.Paths = extractACPPaths(merged.RawInput, merged.Locations, merged.Content)
			if isNonNullJSON(merged.RawInput) {
				ir.RawInput = strings.TrimSpace(string(merged.RawInput))
			}
		}
		for _, opt := range req.Options {
			ir.Options = append(ir.Options, provider.InteractionOption{
				ID:          opt.OptionID,
				Label:       opt.Name,
				Description: opt.Kind,
				Kind:        opt.Kind,
			})
		}

		dec, err := onInteract(ctx, ir)
		if err != nil || dec.Action == provider.ActionCancel {
			reply.Outcome.Outcome = "cancelled"
			return reply, nil
		}

		optionID := strings.TrimSpace(dec.OptionID)
		if optionID == "" {
			optionID = matchPermissionOption(req, dec.Action)
		}
		if optionID == "" {
			reply.Outcome.Outcome = "cancelled"
			return reply, nil
		}
		reply.Outcome.Outcome = "selected"
		reply.Outcome.OptionID = optionID
		return reply, nil

	case "elicitation/create":
		var req acpElicitationParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &provider.RPCError{Code: -32602, Message: "invalid elicitation params"}
		}
		if onInteract == nil {
			return acpElicitationReply{Action: "cancel"}, nil
		}
		dec, err := onInteract(ctx, provider.InteractionRequest{
			Kind:   provider.InteractionQuestion,
			Title:  req.Message,
			Detail: req.Message,
		})
		if err != nil || dec.Action == provider.ActionCancel || dec.Action == provider.ActionDeny {
			return acpElicitationReply{Action: "cancel"}, nil
		}
		return acpElicitationReply{Action: "accept", Content: dec.Answers}, nil

	default:
		return nil, &provider.RPCError{Code: -32601, Message: fmt.Sprintf("unsupported client method %q", method)}
	}
}

// matchPermissionOption selects the closest ACP optionId matching core/session's approve/deny action.
// ActionApprove never silently falls back onto allow_always options; it selects allow_once or a neutral allow option without "always".
// matchPermissionOption 在上层未显式给出 optionId 时按动作匹配 ACP 选项 ID，且普通允许（ActionApprove）绝不静默误选 allow_always。
func matchPermissionOption(req acpPermissionParams, action provider.InteractionAction) string {
	isRejectOpt := func(kind, id, name string) bool {
		k := strings.ToLower(strings.TrimSpace(kind))
		if strings.HasPrefix(k, "reject") {
			return true
		}
		sig := strings.ToLower(strings.TrimSpace(k + " " + id + " " + name))
		return strings.Contains(sig, "reject") || strings.Contains(sig, "deny") ||
			strings.Contains(sig, "cancel") || strings.Contains(sig, "refuse") ||
			strings.Contains(sig, "拒绝") || strings.Contains(sig, "取消")
	}
	isAlwaysOpt := func(kind, id, name string) bool {
		k := strings.ToLower(strings.TrimSpace(kind))
		if k == "allow_always" {
			return true
		}
		if k != "" {
			return false
		}
		sig := strings.ToLower(strings.TrimSpace(id + " " + name))
		return strings.Contains(sig, "always")
	}

	switch action {
	case provider.ActionApproveAlways:
		for _, opt := range req.Options {
			if strings.ToLower(strings.TrimSpace(opt.Kind)) == "allow_always" {
				return opt.OptionID
			}
		}
		for _, opt := range req.Options {
			if !isRejectOpt(opt.Kind, opt.OptionID, opt.Name) && isAlwaysOpt(opt.Kind, opt.OptionID, opt.Name) {
				return opt.OptionID
			}
		}
		for _, opt := range req.Options {
			if !isRejectOpt(opt.Kind, opt.OptionID, opt.Name) && strings.TrimSpace(opt.OptionID) != "" {
				return opt.OptionID
			}
		}
	case provider.ActionApprove:
		// 1. Explicit allow_once kind.
		for _, opt := range req.Options {
			if strings.ToLower(strings.TrimSpace(opt.Kind)) == "allow_once" {
				return opt.OptionID
			}
		}
		// 2. When kind is omitted, prefer explicit "once" allow options and skip "always".
		for _, opt := range req.Options {
			if isRejectOpt(opt.Kind, opt.OptionID, opt.Name) || isAlwaysOpt(opt.Kind, opt.OptionID, opt.Name) {
				continue
			}
			sig := strings.ToLower(strings.TrimSpace(opt.OptionID + " " + opt.Name))
			if strings.Contains(sig, "once") {
				return opt.OptionID
			}
		}
		// 3. Neutral allow options without kind or "always" marker.
		for _, opt := range req.Options {
			if isRejectOpt(opt.Kind, opt.OptionID, opt.Name) || isAlwaysOpt(opt.Kind, opt.OptionID, opt.Name) {
				continue
			}
			sig := strings.ToLower(strings.TrimSpace(opt.OptionID + " " + opt.Name))
			if strings.Contains(sig, "allow") || strings.Contains(sig, "approve") || strings.Contains(sig, "accept") {
				return opt.OptionID
			}
		}
		// 4. First non-reject, non-always option (handles localized option names).
		for _, opt := range req.Options {
			if isRejectOpt(opt.Kind, opt.OptionID, opt.Name) || isAlwaysOpt(opt.Kind, opt.OptionID, opt.Name) {
				continue
			}
			if strings.TrimSpace(opt.OptionID) != "" {
				return opt.OptionID
			}
		}
	case provider.ActionDeny:
		for _, pref := range []string{"reject_once", "reject"} {
			for _, opt := range req.Options {
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(opt.Kind)), pref) {
					return opt.OptionID
				}
			}
		}
		for _, word := range []string{"reject_once", "reject", "deny", "cancel"} {
			for _, opt := range req.Options {
				sig := strings.ToLower(strings.TrimSpace(opt.OptionID + " " + opt.Name))
				if strings.Contains(sig, word) {
					return opt.OptionID
				}
			}
		}
	}
	return ""
}

//endregion -----------------------------------------------------------------
