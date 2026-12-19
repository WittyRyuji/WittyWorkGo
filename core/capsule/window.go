/*
    WITTYCODE APPLICATION

	Tier 1 instant-open context snapshot (current_context.jsonl) and 3-turn UI window cache (current_window.jsonl)

    File    : core/capsule/window.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:20
	Note	: Supports 1-read instant session hydration and 3-turn lazy backward pagination via session_self.db pointers.
*/

package capsule

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"wittycode/core/provider"
)

// region Structs -----------------------------------------------------------

// WindowPage carries one chronological slice of rendered turns plus lazy-pagination cursor metadata.
// WindowPage 承载按时间正序排列的一页渲染回合以及向上翻页的游标信息。
type WindowPage struct {
	Turns         []WindowTurn `json:"turns"`
	HasMore       bool         `json:"hasMore"`
	OldestTurnSeq uint32       `json:"oldestTurnSeq"`
}

//endregion -----------------------------------------------------------------
// region Active Context Snapshot (current_context.jsonl) -------------------

// Messages reads the active vendor-neutral LLM message list from current_context.jsonl.
// Messages 从 current_context.jsonl 读取当前活跃/压缩后的厂商中立对话消息列表。
func (c *Capsule) Messages() ([]provider.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	return c.readCurrentContextLocked()
}

// WriteCurrentContext atomically replaces current_context.jsonl with msgs.
// WriteCurrentContext 将新的中性消息切片原子写入 current_context.jsonl。
func (c *Capsule) WriteCurrentContext(msgs []provider.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	return c.writeCurrentContextLocked(msgs)
}

// readCurrentContextLocked reads one provider.Message per JSONL line from current_context.jsonl.
// readCurrentContextLocked 逐行解码 current_context.jsonl 为中性 provider.Message 切片。
func (c *Capsule) readCurrentContextLocked() ([]provider.Message, error) {
	ctxPath, err := c.cfg.Local.SessionCurrentContext(c.cfg.SessionID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(ctxPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read current_context.jsonl: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}

	var msgs []provider.Message
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), int(c.cfg.MaxReadBytes))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg provider.Message
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			return nil, fmt.Errorf("decode current_context.jsonl: %w", err)
		}
		msgs = append(msgs, msg)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan current_context.jsonl: %w", err)
	}
	return msgs, nil
}

// writeCurrentContextLocked atomically writes msgs to current_context.jsonl (1 JSON object per line).
// writeCurrentContextLocked 将消息列表按每行一条 JSON 原子写盘到 current_context.jsonl。
func (c *Capsule) writeCurrentContextLocked(msgs []provider.Message) error {
	ctxPath, err := c.cfg.Local.SessionCurrentContext(c.cfg.SessionID)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, msg := range msgs {
		line, err := json.Marshal(msg)
		if err != nil {
			return fmt.Errorf("encode context message: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return writeFileAtomic(ctxPath, buf.Bytes())
}

// catchUpCachesLocked repairs lagging or missing current_window.jsonl and current_context.jsonl from authoritative shards on Open.
// catchUpCachesLocked 在打开胶囊时检测并追平落后于 hdr.LastTurnSeq 或缺失的 current_window.jsonl 与 current_context.jsonl 缓存。
func (c *Capsule) catchUpCachesLocked() {
	hdr, err := c.idx.loadHeader()
	if err != nil || hdr.LastTurnSeq == 0 {
		return
	}

	// 1. Catch up current_window.jsonl if missing or behind hdr.LastTurnSeq.
	winTurns, wErr := c.readWindowTurnsLocked()
	winBehind := wErr != nil || len(winTurns) == 0 || winTurns[len(winTurns)-1].TurnSeq < hdr.LastTurnSeq
	if winBehind {
		if page, pErr := c.loadPageBeforeLocked(0, c.cfg.WindowTurns); pErr == nil && len(page.Turns) > 0 {
			_ = c.writeWindowTurnsLocked(page.Turns)
		}
	}

	// 2. Catch up current_context.jsonl if missing/empty while committed turns exist in shards.
	ctxMsgs, cErr := c.readCurrentContextLocked()
	if cErr == nil && len(ctxMsgs) > 0 {
		return
	}
	shards, sErr := c.listShardNumbersLocked()
	if sErr != nil || len(shards) == 0 {
		return
	}
	var latestSummary string
	var rebuilt []provider.Message
	for _, shardNo := range shards {
		entries, scErr := c.scanShardFileLocked(shardNo)
		if scErr != nil {
			continue
		}
		for _, entry := range entries {
			rec := entry.rec
			switch rec.Kind {
			case RecordCompaction:
				if rec.Compaction != nil && rec.Compaction.UpToTurnSeq <= hdr.CompactionUpTo && strings.TrimSpace(rec.Compaction.Summary) != "" {
					latestSummary = rec.Compaction.Summary
				}
			case RecordTurn:
				if rec.Turn != nil && rec.Turn.TurnSeq > hdr.CompactionUpTo {
					rebuilt = append(rebuilt, rec.Turn.Messages...)
				}
			}
		}
	}
	if latestSummary != "" {
		summaryMsg := provider.Message{
			Role: provider.RoleSystem,
			Parts: []provider.Part{{
				Kind: provider.PartText,
				Text: "[Compacted earlier conversation summary]\n" + latestSummary,
			}},
		}
		rebuilt = append([]provider.Message{summaryMsg}, rebuilt...)
	}
	if len(rebuilt) > 0 {
		_ = c.writeCurrentContextLocked(rebuilt)
	}
}

//endregion -----------------------------------------------------------------
// region 3-Turn Instant Window & Lazy Pagination ---------------------------

// LoadWindow hydrates the latest 3 rendered turns from current_window.jsonl in a single read.
// LoadWindow 单次读取 current_window.jsonl 秒开加载最新 3 轮界面渲染缓存，缺失时自动从分片回补。
func (c *Capsule) LoadWindow() (WindowPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return WindowPage{}, ErrClosed
	}

	turns, err := c.readWindowTurnsLocked()
	if err != nil {
		return WindowPage{}, err
	}
	if len(turns) == 0 {
		// Fall back to loading the latest window from shards if cache file is absent.
		page, pErr := c.loadPageBeforeLocked(0, c.cfg.WindowTurns)
		if pErr != nil {
			return WindowPage{}, pErr
		}
		if len(page.Turns) > 0 {
			_ = c.writeWindowTurnsLocked(page.Turns)
		}
		return page, nil
	}

	oldest := turns[0].TurnSeq
	older, err := c.idx.lookupTurnPointers(oldest, 1)
	if err != nil {
		return WindowPage{}, err
	}
	return WindowPage{
		Turns:         turns,
		HasMore:       len(older) > 0,
		OldestTurnSeq: oldest,
	}, nil
}

// LoadPageBefore seeks up to pageSize (default 3) historical turns strictly older than beforeTurnSeq via session_self.db.
// LoadPageBefore 通过 session_self.db 字节偏移指针向前回溯加载最多 pageSize（默认 3）轮历史对话。
func (c *Capsule) LoadPageBefore(beforeTurnSeq uint32, pageSize int) (WindowPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return WindowPage{}, ErrClosed
	}
	return c.loadPageBeforeLocked(beforeTurnSeq, pageSize)
}

// ExportTurnsUpTo returns full TurnRecords in chronological order up to maxTurnSeq (0 exports all recorded turns).
// ExportTurnsUpTo 按轮次正序导出直至 maxTurnSeq 的完整 TurnRecord 切片（传 0 时导出全部历史轮次，供 Fork 与分叉使用）。
func (c *Capsule) ExportTurnsUpTo(maxTurnSeq uint32) ([]TurnRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	hdr, err := c.idx.loadHeader()
	if err != nil {
		return nil, err
	}
	if hdr.LastTurnSeq == 0 {
		return nil, nil
	}
	cutoff := hdr.LastTurnSeq
	if maxTurnSeq > 0 && maxTurnSeq < cutoff {
		cutoff = maxTurnSeq
	}
	hits, err := c.idx.lookupTurnPointers(cutoff+1, int(cutoff)+64)
	if err != nil {
		return nil, err
	}
	turns := make([]TurnRecord, 0, len(hits))
	for _, h := range hits {
		rec, rErr := c.readRecordAtLocked(h.ptr)
		if rErr != nil {
			return nil, rErr
		}
		if rec.Turn != nil && rec.Turn.TurnSeq <= cutoff {
			turns = append(turns, *rec.Turn)
		}
	}
	slices.Reverse(turns)
	return turns, nil
}

// loadPageBeforeLocked fetches pageSize+1 pointers to determine HasMore accurately, then seeks each turn from its shard.
// loadPageBeforeLocked 多查一条指针精确判断 HasMore，再按字节偏移从分片读取并按时间正序返回。
func (c *Capsule) loadPageBeforeLocked(beforeTurnSeq uint32, pageSize int) (WindowPage, error) {
	if pageSize <= 0 {
		pageSize = c.cfg.WindowTurns
	}
	hits, err := c.idx.lookupTurnPointers(beforeTurnSeq, pageSize+1)
	if err != nil {
		return WindowPage{}, err
	}
	hasMore := len(hits) > pageSize
	if hasMore {
		hits = hits[:pageSize]
	}

	turns := make([]WindowTurn, 0, len(hits))
	for _, h := range hits {
		rec, rErr := c.readRecordAtLocked(h.ptr)
		if rErr != nil {
			return WindowPage{}, rErr
		}
		if rec.Turn != nil {
			turns = append(turns, turnToWindowTurn(*rec.Turn))
		}
	}
	// lookupTurnPointers returns newest-first; reverse so UI renders chronologically top-to-bottom.
	slices.Reverse(turns)

	var oldest uint32
	if len(turns) > 0 {
		oldest = turns[0].TurnSeq
	}
	return WindowPage{
		Turns:         turns,
		HasMore:       hasMore,
		OldestTurnSeq: oldest,
	}, nil
}

// appendWindowTurnLocked appends one turn and trims current_window.jsonl to the latest WindowTurns (default 3).
// appendWindowTurnLocked 追加最新一轮并裁剪保留最新 WindowTurns（默认 3 轮）写回 current_window.jsonl。
func (c *Capsule) appendWindowTurnLocked(wt WindowTurn) error {
	turns, err := c.readWindowTurnsLocked()
	if err != nil {
		turns = nil
	}
	turns = append(turns, wt)
	if len(turns) > c.cfg.WindowTurns {
		turns = turns[len(turns)-c.cfg.WindowTurns:]
	}
	return c.writeWindowTurnsLocked(turns)
}

// readWindowTurnsLocked decodes all cached WindowTurn lines from current_window.jsonl.
// readWindowTurnsLocked 从 current_window.jsonl 解码缓存的结构化回合列表。
func (c *Capsule) readWindowTurnsLocked() ([]WindowTurn, error) {
	winPath, err := c.cfg.Local.SessionCurrentWindow(c.cfg.SessionID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(winPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read current_window.jsonl: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}

	var turns []WindowTurn
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), int(c.cfg.MaxReadBytes))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var wt WindowTurn
		if err := json.Unmarshal([]byte(line), &wt); err != nil {
			return nil, fmt.Errorf("decode current_window.jsonl: %w", err)
		}
		turns = append(turns, wt)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan current_window.jsonl: %w", err)
	}
	return turns, nil
}

// writeWindowTurnsLocked atomically writes turns (latest 3 turns) to current_window.jsonl.
// writeWindowTurnsLocked 将最新 3 轮结构化界面缓存原子写入 current_window.jsonl。
func (c *Capsule) writeWindowTurnsLocked(turns []WindowTurn) error {
	winPath, err := c.cfg.Local.SessionCurrentWindow(c.cfg.SessionID)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, wt := range turns {
		line, err := json.Marshal(wt)
		if err != nil {
			return fmt.Errorf("encode window turn: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return writeFileAtomic(winPath, buf.Bytes())
}

// turnToWindowTurn converts one verbatim TurnRecord into a UI-ready WindowTurn summary structure.
// turnToWindowTurn 将原始回合记录转换为面向桌面前端直接渲染的 WindowTurn 结构。
func turnToWindowTurn(turn TurnRecord) WindowTurn {
	wt := WindowTurn{
		TurnSeq:   turn.TurnSeq,
		ModelID:   turn.ModelID,
		Effort:    turn.Effort,
		Status:    turn.Status,
		ErrorText: turn.ErrorText,
		Usage:     turn.Usage,
		CreatedAt: turn.CreatedAt,
	}
	for _, msg := range turn.Messages {
		for _, p := range msg.Parts {
			block := partToWindowBlock(p)
			if block.Kind == "" {
				continue
			}
			if msg.Role == provider.RoleUser {
				wt.UserBlocks = append(wt.UserBlocks, block)
			} else {
				wt.AssistantBlocks = append(wt.AssistantBlocks, block)
			}
		}
	}
	return wt
}

// partToWindowBlock projects one provider.Part into a compact UI WindowBlock.
// partToWindowBlock 将单条 provider.Part 投影为紧凑的界面渲染块。
func partToWindowBlock(p provider.Part) WindowBlock {
	switch p.Kind {
	case provider.PartText:
		return WindowBlock{Kind: "text", Text: p.Text}
	case provider.PartReasoning:
		if p.Reasoning != nil && strings.TrimSpace(p.Reasoning.Text) != "" {
			return WindowBlock{Kind: "thinking", Text: p.Reasoning.Text}
		}
	case provider.PartToolCall:
		if p.ToolCall != nil {
			return WindowBlock{
				Kind:     "tool_call",
				CallID:   p.ToolCall.ID,
				ToolName: p.ToolCall.Name,
				Args:     p.ToolCall.Arguments,
			}
		}
	case provider.PartToolResult:
		if p.ToolResult != nil {
			blk := WindowBlock{
				Kind:     "tool_result",
				CallID:   p.ToolResult.CallID,
				ToolName: p.ToolResult.Name,
				Text:     p.ToolResult.Output,
				IsError:  p.ToolResult.IsError,
			}
			if strings.HasPrefix(p.ToolResult.Output, "[receipt] ") {
				var r ToolReceipt
				if json.Unmarshal([]byte(strings.TrimPrefix(p.ToolResult.Output, "[receipt] ")), &r) == nil {
					blk.Receipt = &r
					blk.Text = r.Summary
				}
			}
			return blk
		}
	case provider.PartImage:
		blk := WindowBlock{Kind: "image"}
		if p.Image != nil {
			mime := strings.TrimSpace(p.Image.MimeType)
			dataURL := strings.TrimSpace(p.Image.DataURL)
			if dataURL == "" && len(p.Image.Data) > 0 {
				if mime == "" {
					mime = "image/png"
				}
				dataURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(p.Image.Data)
			}
			if mime == "" && dataURL != "" {
				if parsedMime, _, ok := provider.ParseDataURL(dataURL); ok {
					mime = parsedMime
				}
			}
			blk.MimeType = mime
			if len(dataURL) <= MaxToolOutputBytes {
				blk.DataURL = dataURL
			}
		}
		return blk
	}
	return WindowBlock{}
}

//endregion -----------------------------------------------------------------
