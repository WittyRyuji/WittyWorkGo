// Package capsule maintains the rebuildable per-call index.
// capsule 为每个会话维护可从回合分片重建的工具索引。
package capsule

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"wittycode/core/provider"
)

// ToolOutcome is the stable, model-visible execution receipt.
// ToolOutcome 是首次发给模型即固定的终态回执。
type ToolOutcome struct {
	Tool     string `json:"tool"`
	Index    string `json:"index"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

// ToolEntry maps an invocation to its immutable parent record.
// ToolEntry 将一次调用映射到承载它的不可变记录。
type ToolEntry struct {
	ToolOutcome
	CallID    string
	RecordSeq uint64
}

// ToolSummary limits local diagnostic text including its ellipsis.
// ToolSummary 在本地生成包含省略号在内不超过一百字的失败说明。
func ToolSummary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 100 {
		return string([]rune(s)[:99]) + "…"
	}
	return s
}

// callEntries numbers calls by issue order and matches results by identity.
// callEntries 按发起顺序编号，以调用身份配对返回，无法消歧时保留未知状态。
func callEntries(turn *TurnRecord) []ToolEntry {
	var entries []ToolEntry
	positions := map[string]int{}
	results := map[string]*provider.ToolResult{}
	for _, msg := range turn.Messages {
		for _, p := range msg.Parts {
			if c := p.ToolCall; c != nil && p.Kind == provider.PartToolCall {
				i := len(entries) + 1
				entries = append(entries, ToolEntry{ToolOutcome: ToolOutcome{Index: fmt.Sprintf("T%d.%d", turn.TurnSeq, i), Tool: c.Name, Status: "unknown"}, CallID: c.ID})
				if _, dup := positions[c.ID]; dup || c.ID == "" {
					positions[c.ID] = -1
				} else {
					positions[c.ID] = i
				}
			}
			if r := p.ToolResult; r != nil && p.Kind == provider.PartToolResult {
				if _, dup := results[r.CallID]; dup {
					results[r.CallID] = nil
				} else {
					results[r.CallID] = r
				}
			}
		}
	}
	for id, i := range positions {
		if i < 1 || results[id] == nil {
			continue
		}
		e, r := &entries[i-1], results[id]
		var receipt ToolOutcome
		if json.Unmarshal([]byte(r.Output), &receipt) == nil && receipt.Index == e.Index && receipt.Tool != "" && receipt.Status != "" {
			e.ToolOutcome = receipt
		} else if strings.HasPrefix(r.Output, "[receipt] ") {
			var legacy ToolReceipt
			if json.Unmarshal([]byte(strings.TrimPrefix(r.Output, "[receipt] ")), &legacy) == nil && legacy.CallID == id {
				e.ExitCode = &legacy.StatusCode
				e.Status = "failed"
				if legacy.OK {
					e.Status = "ok"
				}
				e.Summary = legacy.Summary
			}
		} else if r.IsError {
			e.Status = "failed"
			e.Summary = r.Output
		}
		if state := turn.ToolStates[id]; state != "" {
			e.Status = state
		}
		if e.Status == "ok" {
			e.Summary = ""
		} else {
			e.Summary = ToolSummary(e.Summary)
		}
	}
	return entries
}

// indexCallsTx writes exactly one row per invocation with the owning turn.
// indexCallsTx 将调用及所属回合在同一事务内写入，一次调用一行。
func indexCallsTx(tx *sql.Tx, rec Record) error {
	if rec.Kind != RecordTurn || rec.Turn == nil {
		return nil
	}
	for i, e := range callEntries(rec.Turn) {
		_, err := tx.Exec(`INSERT INTO tool_calls (sid,turn_seq,tool_index,call_id,tool_name,record_seq,status,exit_code,summary)
    VALUES(?,?,?,?,?,?,?,?,NULLIF(?,''))`, rec.SessionID, rec.TurnSeq, i+1, e.CallID, e.Tool, rec.Seq, e.Status, e.ExitCode, e.Summary)
		if err != nil {
			return fmt.Errorf("index %s: %w", e.Index, err)
		}
	}
	return nil
}

// ToolCall retrieves metadata without loading another call's output.
// ToolCall 按同会话内的轮次和序号定位回执元数据。
func (c *Capsule) ToolCall(turn uint32, index int) (ToolEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var e ToolEntry
	if c.closed {
		return e, ErrClosed
	}
	e.Index = fmt.Sprintf("T%d.%d", turn, index)
	err := c.idx.db.QueryRow(`SELECT call_id,tool_name,record_seq,status,exit_code,coalesce(summary,'') FROM tool_calls WHERE sid=? AND turn_seq=? AND tool_index=?`, c.cfg.SessionID, turn, index).Scan(&e.CallID, &e.Tool, &e.RecordSeq, &e.Status, &e.ExitCode, &e.Summary)
	return e, err
}

// applyWindowIndex attaches compact references independently of preview clipping.
// applyWindowIndex 独立于预览裁剪填入可追溯的展示信息。
func applyWindowIndex(w *WindowTurn, t *TurnRecord) {
	calls := callEntries(t)
	byID := map[string]*ToolEntry{}
	for i := range calls {
		e := &calls[i]
		if _, ok := byID[e.CallID]; ok {
			byID[e.CallID] = nil
		} else {
			byID[e.CallID] = e
		}
	}
	n := 0
	for i := range w.AssistantBlocks {
		b := &w.AssistantBlocks[i]
		e := byID[b.CallID]
		if b.Kind == "tool_call" && n < len(calls) {
			e = &calls[n]
			n++
		}
		if e == nil || b.CallID == "" {
			continue
		}
		b.Index = e.Index
		b.Brief = e.Status
		if e.Summary != "" {
			b.Brief = e.Summary
		}
		if b.Kind == "tool_result" {
			var r ToolOutcome
			if json.Unmarshal([]byte(b.Text), &r) == nil && r.Index == e.Index && r.Status != "" {
				b.Text = b.Brief
				b.ToolName = e.Tool
			}
		}
	}
}

// upgradeCalls backfills only the disposable tool index, preserving legacy headers.
// upgradeCalls 只补充可重建的工具索引，保留旧库的原始会话头。
func (c *Capsule) upgradeCalls() error {
	var done int
	if err := c.idx.db.QueryRow(`SELECT COUNT(*) FROM index_versions WHERE name='calls' AND version=1`).Scan(&done); err != nil || done != 0 {
		return err
	}
	hits, err := c.idx.lookupTurnPointers(0, 1<<31-1)
	if err != nil {
		return err
	}
	tx, err := c.idx.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM tool_calls"); err != nil {
		return err
	}
	for _, h := range hits {
		rec, e := c.rawRecord(h.ptr)
		if e == nil {
			e = c.expand(&rec, tx)
		}
		if e != nil {
			continue
		}
		if err = indexCallsTx(tx, rec); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT OR REPLACE INTO index_versions VALUES('calls',1)`); err != nil {
		return err
	}
	return tx.Commit()
}

// TurnContext uses stable invocation references for legacy oversized native results.
// TurnContext 为历史原生大结果建立可读回的轮内引用，已发布的回执不改写。
func TurnContext(turn TurnRecord) []provider.Message {
	out := BuildActiveContextMessages(turn.Messages)
	entries := callEntries(&turn)
	if len(entries) == 0 {
		return out
	}
	matches := map[string]*ToolEntry{}
	for i := range entries {
		e := &entries[i]
		if _, ok := matches[e.CallID]; ok {
			matches[e.CallID] = nil
		} else {
			matches[e.CallID] = e
		}
	}
	for i, m := range out {
		for j, p := range m.Parts {
			if p.ToolResult == nil || !strings.HasPrefix(p.ToolResult.Output, "[receipt] tool=") {
				continue
			}
			e := matches[p.ToolResult.CallID]
			if e == nil {
				continue
			}
			data, err := json.Marshal(e.ToolOutcome)
			if err != nil {
				continue
			}
			cp := *p.ToolResult
			cp.Output = string(data)
			out[i].Parts[j].ToolResult = &cp
		}
	}
	return out
}
