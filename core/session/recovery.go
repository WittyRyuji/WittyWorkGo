package session

import (
	"crypto/rand"
	"wittycode/core"
	"wittycode/core/provider"
)

// restoreRun reconstructs the active input from immutable records and leaves execution idle.
// restoreRun 通过已确认记录恢复输入，打开会话不自动执行。
func (s *Session) restoreRun() error {
	p, e := s.cap.Pending()
	if e != nil || p == nil {
		return e
	}
	if len(p.Messages) == 0 {
		return ErrInvalidConfig
	}
	h := s.hotCache
	if h == nil {
		h = &HotCache{TurnSeq: p.Turn, Status: TurnStatusError, Instructions: p.Begin.Instructions, Tools: p.Begin.Tools, ModelID: p.Begin.Model, Effort: p.Begin.Effort, pendingID: rand.Text(), ErrorText: "interrupted"}
		for _, m := range p.Messages {
			if m.Role == provider.RoleUser {
				h.UserParts = m.Parts
				h.Text = extractPlainUserText(m.Parts)
				break
			}
		}
		s.hotCache = h
	}
	if len(p.Refs) > 1 || h.NeedsReview || h.Recoverable || p.Incomplete && !s.hotCachePersisted {
		point := &RecoveryPoint{ID: rand.Text(), Actor: core.AgentRef{AgentID: core.AgentID(s.sid), SessionID: s.sid, TurnID: p.Begin.TurnID, Epoch: p.Begin.Epoch}, Turn: p.Turn, Refs: p.Refs, History: p.Messages, Complete: p.Complete, Blocked: h.NeedsReview || p.Incomplete && !s.hotCachePersisted}
		for _, m := range p.Messages {
			for _, part := range m.Parts {
				if part.ToolCall != nil {
					point.NextTool++
				}
			}
		}
		s.recovery = point
	}
	return nil
}

// countCalls counts only durable tool arguments in a verified prefix.
// countCalls 仅统计已确认前缀中的完整调用。
func countCalls(history []provider.Message) int {
	n := 0
	for _, m := range history {
		for _, p := range m.Parts {
			if p.ToolCall != nil {
				n++
			}
		}
	}
	return n
}
