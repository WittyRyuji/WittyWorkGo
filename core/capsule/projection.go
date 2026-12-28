// Projection and compaction boundaries operate on detached message views.
// 投影和压缩切点在独立的消息副本上计算。
package capsule

import (
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"wittycode/core/provider"
)

// ProjectionOptions separates optional history masking from model budgets.
// ProjectionOptions 将旧消息遮蔽偏好与模型窗口预算分离。
type ProjectionOptions struct {
	Disabled   bool
	Keep       int
	ActiveTurn bool
	Seen       map[string]SeenAttachment
}

// Projection never owns raw runtime output.
// Projection 只包含本次可见的消息和计量结果。
type Projection struct {
	Messages        []provider.Message
	MaskedCount     int
	SavedTokens     int
	EstimatedTokens int
}

// Project protects recent turns and copies slices before changing old arguments or attachments.
// Project 按完整回合保护近端内容，只替换工作副本上的旧参数和已登记附件。
func Project(src []provider.Message, opts ProjectionOptions) Projection {
	var result Projection
	before := EstimateMessagesTokens(src)
	result.Messages = make([]provider.Message, len(src))
	keep, steps := max(0, min(opts.Keep, 5)), 0
	for i := len(src) - 1; i >= 0; i-- {
		m, n := foldMessageForActiveContext(src[i], InlineToolTokenLimit)
		result.MaskedCount += n
		m.Parts = slices.Clone(m.Parts)
		protect := keep > 0
		if opts.ActiveTurn {
			protect = steps < 2 || m.Role == provider.RoleUser
		}
		if !opts.Disabled && !protect {
			for j, p := range m.Parts {
				if p.Kind == provider.PartText && m.Role == provider.RoleUser {
					if tag := projectAttachment(p.Text, opts.Seen); tag != p.Text {
						m.Parts[j].Text = tag
						result.MaskedCount++
					}
				}
				if c := p.ToolCall; p.Kind == provider.PartToolCall && c != nil && (c.Name == "write" || c.Name == "edit") && EstimateTokens(c.Arguments) > InlineToolTokenLimit {
					var args map[string]json.RawMessage
					if json.Unmarshal([]byte(c.Arguments), &args) != nil {
						continue
					}
					var path string
					for _, name := range []string{"path", "file", "file_path"} {
						if json.Unmarshal(args[name], &path) == nil && path != "" {
							break
						}
					}
					if path == "" {
						continue
					}
					cp := *c
					encoded, _ := json.Marshal(struct {
						Path  string `json:"path"`
						Bytes int    `json:"bytes"`
					}{path, len(c.Arguments)})
					cp.Arguments = string(encoded)
					m.Parts[j].ToolCall = &cp
					result.MaskedCount++
				}
			}
		}
		result.Messages[i] = m
		if m.Role == provider.RoleAssistant {
			steps++
		}
		if m.Role == provider.RoleUser {
			if opts.ActiveTurn {
				opts.ActiveTurn = false
			} else {
				keep--
			}
		}
	}
	result.EstimatedTokens = EstimateMessagesTokens(result.Messages)
	result.SavedTokens = max(0, before-result.EstimatedTokens)
	return result
}

// projectAttachment recognizes only a complete registered attachment part.
// projectAttachment 只处理完整且登记过的附件块，不处理嵌入正文的相似标签。
func projectAttachment(text string, seen map[string]SeenAttachment) string {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "<file id=\"") || !strings.HasSuffix(t, "</file>") {
		return text
	}
	at := strings.IndexByte(t, '>')
	if at < 0 || at+1 > len(t)-7 || strings.Contains(t[at+1:len(t)-7], "</file>") {
		return text
	}
	tag := t[:at]
	hash := extractXMLAttr(tag, "sha256")
	if len(hash) != 16 || strings.HasSuffix(tag, "/") {
		return text
	}
	for digest, entry := range seen {
		if entry.ID > 0 && entry.Path != "" && strings.HasPrefix(digest, hash) && extractXMLAttr(tag, "id") == strconv.Itoa(entry.ID) && extractXMLAttr(tag, "bytes") == strconv.Itoa(entry.Bytes) && html.UnescapeString(extractXMLAttr(tag, "path")) == entry.Path && html.UnescapeString(extractXMLAttr(tag, "name")) == entry.Name {
			return tag + " />"
		}
	}
	return text
}

// StepEnds returns exclusive offsets after all parallel calls have exactly one result.
// StepEnds 返回并行调用均已唯一配对的消息边界。
func StepEnds(messages []provider.Message) ([]int, error) {
	var ends []int
	pending := map[string]bool{}
	for i, m := range messages {
		if len(pending) > 0 && (m.Role == provider.RoleUser || m.Role == provider.RoleAssistant) {
			return nil, fmt.Errorf("open tool calls at message %d", i)
		}
		for _, p := range m.Parts {
			switch p.Kind {
			case provider.PartToolCall:
				if p.ToolCall == nil || p.ToolCall.ID == "" || pending[p.ToolCall.ID] {
					return nil, fmt.Errorf("ambiguous call at message %d", i)
				}
				pending[p.ToolCall.ID] = true
			case provider.PartToolResult:
				if p.ToolResult == nil || !pending[p.ToolResult.CallID] {
					return nil, fmt.Errorf("unmatched result at message %d", i)
				}
				delete(pending, p.ToolResult.CallID)
			}
		}
		if len(pending) == 0 {
			ends = append(ends, i+1)
		}
	}
	if len(pending) != 0 {
		return nil, fmt.Errorf("incomplete tool step")
	}
	return ends, nil
}

// SplitHistory keeps recent whole turns, then a suffix of a single oversized turn.
// SplitHistory 优先保留最近整轮，仅在单轮过长时从完整步骤前切开并保留原始要求。
func SplitHistory(src []provider.Message, budget int, active bool) (old, tail []provider.Message, err error) {
	ends, err := StepEnds(src)
	if err != nil {
		return nil, nil, err
	}
	if len(src) == 0 {
		return nil, nil, nil
	}
	start := 0
	if SummaryText(src[0]) != "" {
		start = 1
	}
	if len(src) <= start+1 && !active {
		return nil, src, nil
	}
	cost := make([]int, len(src)+1)
	for i := len(src) - 1; i >= 0; i-- {
		cost[i] = cost[i+1] + EstimateMessageTokens(src[i])
	}
	lastUser := -1
	cut := -1
	for i := start; i < len(src); i++ {
		if src[i].Role == provider.RoleUser {
			lastUser = i
			if i > start && cut < 0 && cost[i] <= budget {
				cut = i
			}
		}
	}
	if cut > 0 {
		return src[:cut], src[cut:], nil
	}
	if lastUser < 0 {
		return nil, src, nil
	}
	// Only split inside the newest turn when entire turns will not fit.
	// 最近整轮放不下时只在完整步骤之间切分。
	user := src[lastUser]
	allowed := budget - EstimateMessageTokens(user)
	candidate := -1
	for _, i := range ends {
		if i <= lastUser+1 || i >= len(src) || src[i].Role != provider.RoleAssistant {
			continue
		}
		candidate = i
		if cost[i] <= allowed {
			break
		}
	}
	if candidate >= 0 {
		old = slices.Concat(src[:lastUser], src[lastUser+1:candidate])
		tail = append([]provider.Message{user}, src[candidate:]...)
		return old, tail, nil
	}
	if lastUser > start {
		return src[:lastUser], src[lastUser:], nil
	}
	if !active && len(src) > start {
		return src, nil, nil
	}
	return nil, src, nil
}

// SummaryText returns the prior cumulative summary, if present.
// SummaryText 识别已提交的累计摘要。
func SummaryText(m provider.Message) string {
	if m.Role == provider.RoleUser && len(m.Parts) == 1 && strings.HasPrefix(m.Parts[0].Text, "[compacted_context]\n") {
		return strings.TrimPrefix(m.Parts[0].Text, "[compacted_context]\n")
	}
	return ""
}

// SummaryMessage builds the canonical continuation prefix.
// SummaryMessage 生成稳定的续写摘要消息。
func SummaryMessage(summary string) provider.Message {
	return provider.Message{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: "[compacted_context]\n" + summary}}}
}

// RecoveryHints collects bounded source references without opening log files.
// RecoveryHints 为摘要重建最近证据的有界引用，不展开运行日志正文。
func RecoveryHints(messages []provider.Message, seen map[string]SeenAttachment, budget int) string {
	var picked []string
	unique := map[string]bool{}
	remaining := min(500, budget)
	add := func(v string) {
		if v == "" || unique[v] {
			return
		}
		cost := EstimateTokens(v) + 1
		if cost > remaining {
			return
		}
		remaining -= cost
		unique[v] = true
		picked = append(picked, v)
	}
	for i := len(messages) - 1; i >= 0 && remaining > 0; i-- {
		m := messages[i]
		for _, p := range m.Parts {
			if p.ToolResult != nil {
				var out ToolOutcome
				if json.Unmarshal([]byte(p.ToolResult.Output), &out) == nil && out.Index != "" && out.Tool != "" {
					var t, n int
					if _, err := fmt.Sscanf(out.Index, "T%d.%d", &t, &n); err == nil && out.Index == fmt.Sprintf("T%d.%d", t, n) {
						add(out.Index + " " + out.Tool)
					}
				}
			}
			if m.Role == provider.RoleUser && p.Kind == provider.PartText {
				tag := projectAttachment(p.Text, seen)
				if tag != p.Text {
					add(tag)
				}
			}
			if c := p.ToolCall; c != nil && (c.Name == "read" || c.Name == "write" || c.Name == "edit") {
				var args struct {
					Path string `json:"path"`
				}
				if json.Unmarshal([]byte(c.Arguments), &args) == nil && args.Path != "" {
					add(fmt.Sprintf("%s %q", c.Name, args.Path))
				}
			}
		}
	}
	if len(picked) == 0 {
		return ""
	}
	slices.Reverse(picked)
	text := "\n[references]\n" + strings.Join(picked, "\n")
	if EstimateTokens(text) > min(500, budget) {
		return ""
	}
	return text
}
