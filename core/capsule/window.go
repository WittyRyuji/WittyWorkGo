/*
    WITTYCODE APPLICATION

	Tier 1 instant-open context snapshot (current_context.jsonl) and 3-turn UI window cache (current_sse_ui.jsonl)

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
	"unicode/utf8"

	"wittycode/core/provider"
)

// region Constants & Structs -----------------------------------------------

// UI preview byte ceilings for current_sse_ui.jsonl tool blocks; verbatim outputs always remain untouched in context.XXXX.jsonl shards.
// current_sse_ui.jsonl 中工具渲染块的预览字节上限（冷分片 context.XXXX.jsonl 始终保留完整原文，确保秒开不传数 MB 工具原文）。
const (
	MaxWindowToolOutputBytes = 2 * 1024
	MaxWindowToolArgsBytes   = 6 * 1024
	MaxWindowPlanArgsBytes   = 16 * 1024
)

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

// catchUpCachesLocked repairs lagging or missing current_sse_ui.jsonl and current_context.jsonl from authoritative shards on Open.
// Uses fast O(1) presence probes for current_context.jsonl and self-compacts legacy multi-MB current_sse_ui.jsonl caches once on open.
// catchUpCachesLocked 在打开胶囊时检测并追平落后于 hdr.LastTurnSeq 或缺失的缓存；采用 O(1) 快速探测避免冷启动全量解码数 MB 上下文，并对历史臃肿窗口缓存执行一次性原地瘦身。
func (c *Capsule) catchUpCachesLocked(force bool) {
	hdr, err := c.idx.loadHeader()
	if err != nil || hdr.LastTurnSeq == 0 {
		return
	}

	// 1. Catch up current_sse_ui.jsonl if missing or behind hdr.LastTurnSeq; self-compact legacy oversized window caches once.
	winPath, winPathErr := c.cfg.Local.SessionCurrentWindow(c.cfg.SessionID)
	winBehind := true
	if winPathErr == nil {
		if info, statErr := os.Stat(winPath); statErr == nil && info.Size() > 0 {
			if winTurns, wErr := c.readWindowTurnsLocked(); wErr == nil && len(winTurns) > 0 && winTurns[len(winTurns)-1].TurnSeq >= hdr.LastTurnSeq {
				winBehind = false
				if info.Size() > 512*1024 {
					compacted, changed := trimWindowTurns(winTurns)
					if changed {
						_ = c.writeWindowTurnsLocked(compacted)
					}
				}
			}
		}
	}
	if winBehind {
		if page, pErr := c.loadPageBeforeLocked(0, c.cfg.WindowTurns); pErr == nil && len(page.Turns) > 0 {
			_ = c.writeWindowTurnsLocked(page.Turns)
		}
	}

	// 2. Fast O(1) presence + compaction-alignment check when window is already caught up; if window was behind,
	// current_context.jsonl is missing/empty, or a crash landed between saveHeader(CompactionUpTo) and rewriting
	// current_context.jsonl, rebuild active context faithfully from authoritative shards.
	if !winBehind && !force {
		if ctxPath, cErr := c.cfg.Local.SessionCurrentContext(c.cfg.SessionID); cErr == nil && fileHasJSONLContent(ctxPath) {
			if !c.activeContextBehindCompactionLocked(hdr, ctxPath) {
				return
			}
		}
	}
	shards, sErr := c.listShardNumbersLocked()
	if sErr != nil || len(shards) == 0 {
		return
	}
	var latestCompaction *CompactionRecord
	var rebuilt []provider.Message
	for _, shardNo := range shards {
		entries, scErr := c.scanShardFileLocked(shardNo)
		if scErr != nil {
			continue
		}
		for _, entry := range entries {
			rec := entry.rec
			if rec.SessionID != "" && rec.SessionID != c.cfg.SessionID {
				continue
			}
			if c.expand(&rec, c.idx.db) != nil {
				return
			}
			switch rec.Kind {
			case RecordCompaction:
				if rec.Compaction != nil && rec.Compaction.UpToTurnSeq <= hdr.CompactionUpTo && strings.TrimSpace(rec.Compaction.Summary) != "" {
					cp := *rec.Compaction
					latestCompaction = &cp
				}
			case RecordTurn:
				if rec.Turn != nil && rec.Turn.TurnSeq > hdr.CompactionUpTo {
					rebuilt = append(rebuilt, TurnContext(*rec.Turn)...)
				}
			}
		}
	}
	if latestCompaction != nil {
		prefix := make([]provider.Message, 0, 1+len(latestCompaction.KeptMessages))
		prefix = append(prefix, provider.Message{
			Role: provider.RoleUser,
			Parts: []provider.Part{{
				Kind: provider.PartText,
				Text: "[compacted_context]\n" + strings.TrimSpace(latestCompaction.Summary),
			}},
		})
		prefix = append(prefix, latestCompaction.KeptMessages...)
		rebuilt = append(prefix, rebuilt...)
	}
	if len(rebuilt) > 0 {
		_ = c.writeCurrentContextLocked(rebuilt)
	}
}

// activeContextBehindCompactionLocked verifies in O(1) that line 1 of current_context.jsonl reflects the latest
// persisted CompactionRecord when hdr.CompactionUpTo > 0, catching crashes between saveHeader and cache rewrite.
// activeContextBehindCompactionLocked 在存在压缩水位时以 O(1) 校验 current_context.jsonl 首行是否与最新压缩摘要一致，补齐崩溃恢复窗口。
func (c *Capsule) activeContextBehindCompactionLocked(hdr SessionHeader, ctxPath string) bool {
	if hdr.CompactionUpTo == 0 {
		return false
	}
	ptr, ok, err := c.idx.latestCompactionPointer()
	if err != nil || !ok {
		return false
	}
	rec, err := c.readRecordAtLocked(ptr)
	if err != nil || rec.Compaction == nil {
		return false
	}
	expectedText := "[compacted_context]\n" + strings.TrimSpace(rec.Compaction.Summary)
	f, err := os.Open(ctxPath)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()
	line, readErr := readBoundedLine(bufio.NewReaderSize(f, 16*1024), int64(c.cfg.MaxReadBytes))
	if readErr != nil && len(line) == 0 {
		return true
	}
	var first provider.Message
	if json.Unmarshal(bytes.TrimSpace(line), &first) != nil {
		return true
	}
	if first.Role != provider.RoleUser || len(first.Parts) == 0 || first.Parts[0].Kind != provider.PartText {
		return true
	}
	if strings.TrimSpace(first.Parts[0].Text) != expectedText {
		return true
	}
	if rec.Compaction.CommitID != "" {
		got, err := c.readCurrentContextLocked()
		keep := rec.Compaction.KeptMessages
		if err != nil || len(got) < 1+len(keep) {
			return true
		}
		if len(keep) > 0 && MessageDigest(keep) != MessageDigest(got[1:1+len(keep)]) {
			return true
		}
	}
	return false
}

//endregion -----------------------------------------------------------------
// region 3-Turn Instant Window & Lazy Pagination ---------------------------

// LoadWindow hydrates the latest 3 rendered turns from current_sse_ui.jsonl in a single read.
// LoadWindow 单次读取 current_sse_ui.jsonl 秒开加载最新 3 轮界面渲染缓存，缺失时自动从分片回补。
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
	return TrimWindowPage(WindowPage{
		Turns:         turns,
		HasMore:       len(older) > 0,
		OldestTurnSeq: oldest,
	}), nil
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
	return TrimWindowPage(WindowPage{
		Turns:         turns,
		HasMore:       hasMore,
		OldestTurnSeq: oldest,
	}), nil
}

// appendWindowTurnLocked appends one turn and trims current_sse_ui.jsonl to the latest WindowTurns (default 3).
// appendWindowTurnLocked 追加最新一轮并裁剪保留最新 WindowTurns（默认 3 轮）写回 current_sse_ui.jsonl。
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

// readWindowTurnsLocked decodes all cached WindowTurn lines from current_sse_ui.jsonl.
// readWindowTurnsLocked 从 current_sse_ui.jsonl 解码缓存的结构化回合列表。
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
		return nil, fmt.Errorf("read current_sse_ui.jsonl: %w", err)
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
			return nil, fmt.Errorf("decode current_sse_ui.jsonl: %w", err)
		}
		turns = append(turns, wt)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan current_sse_ui.jsonl: %w", err)
	}
	return turns, nil
}

// writeWindowTurnsLocked atomically writes turns (latest 3 turns) to current_sse_ui.jsonl.
// writeWindowTurnsLocked 将最新 3 轮结构化界面缓存原子写入 current_sse_ui.jsonl。
func (c *Capsule) writeWindowTurnsLocked(turns []WindowTurn) error {
	if c.cfg.Root != nil {
		return nil
	}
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
		TurnSeq:          turn.TurnSeq,
		ModelID:          turn.ModelID,
		Effort:           turn.Effort,
		Status:           turn.Status,
		ErrorText:        turn.ErrorText,
		IncompleteReason: turn.IncompleteReason,
		Usage:            turn.Usage,
		CreatedAt:        turn.CreatedAt,
	}
	for _, msg := range turn.Messages {
		if msg.Role == provider.RoleSystem || msg.Role == provider.RoleDeveloper {
			continue
		}
		for _, p := range msg.Parts {
			block := partToWindowBlock(p)
			if block.Kind == "" {
				continue
			}
			if msg.Role == provider.RoleUser {
				if block.Kind == "text" {
					DecorateFileBlock(&block)
				}
				wt.UserBlocks = append(wt.UserBlocks, block)
			} else {
				wt.AssistantBlocks = append(wt.AssistantBlocks, block)
			}
		}
	}
	applyWindowIndex(&wt, &turn)
	return wt
}

// CompactUserFileTagForWindow projects bulky <file ...>...</file> attachment parts into concise UI labels for current_sse_ui.jsonl
// while keeping cold shards and current_context.jsonl 100% verbatim for model inference.
// CompactUserFileTagForWindow 将用户消息中体积庞大的 <file ...>...</file> 附件块投影为紧凑的界面展示标签，冷分片与活跃上下文仍保留完整原文。
func CompactUserFileTagForWindow(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "<file ") {
		return text
	}
	endTag := strings.IndexByte(trimmed, '>')
	if endTag <= 0 {
		return text
	}
	openTag := trimmed[:endTag+1]
	name := extractXMLAttr(openTag, "name")
	if name == "" {
		name = "attachment"
	}
	bytesAttr := extractXMLAttr(openTag, "bytes")
	reused := extractXMLAttr(openTag, "reused") == "true"
	if strings.HasSuffix(openTag, "/>") && len(trimmed) == endTag+1 {
		if reused {
			return fmt.Sprintf("[Attached file: %s (reused)]", name)
		}
		if bytesAttr != "" {
			return fmt.Sprintf("[Attached file: %s · %s bytes]", name, bytesAttr)
		}
		return fmt.Sprintf("[Attached file: %s]", name)
	}
	if strings.HasSuffix(trimmed, "</file>") {
		if bytesAttr != "" {
			return fmt.Sprintf("[Attached file: %s · %s bytes]", name, bytesAttr)
		}
		return fmt.Sprintf("[Attached file: %s]", name)
	}
	return text
}

// extractXMLAttr extracts the unescaped value of attrName="..." from one XML opening tag header.
// extractXMLAttr 从单个 XML 开始标签头中提取指定属性 attrName="..." 的值。
func extractXMLAttr(tagHeader, attrName string) string {
	needle := attrName + `="`
	idx := strings.Index(tagHeader, needle)
	if idx < 0 {
		return ""
	}
	rest := tagHeader[idx+len(needle):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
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
				Args:     trimWindowToolArgs(p.ToolCall.Name, p.ToolCall.Arguments),
			}
		}
	case provider.PartToolResult:
		if p.ToolResult != nil {
			blk := WindowBlock{
				Kind:     "tool_result",
				CallID:   p.ToolResult.CallID,
				ToolName: p.ToolResult.Name,
				Text:     trimWindowPreview(p.ToolResult.Output, MaxWindowToolOutputBytes),
				IsError:  p.ToolResult.IsError,
			}
			if strings.HasPrefix(p.ToolResult.Output, "[receipt] ") {
				var r ToolReceipt
				if json.Unmarshal([]byte(strings.TrimPrefix(p.ToolResult.Output, "[receipt] ")), &r) == nil {
					blk.Receipt = &r
					blk.Text = trimWindowPreview(r.Summary, MaxWindowToolOutputBytes)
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

// TrimWindowPage clamps oversized tool_call args and tool_result text inside a WindowPage (including legacy multi-MB current_sse_ui.jsonl snapshots)
// while keeping user text, assistant text, thinking traces, images, and plan tool payloads intact.
// TrimWindowPage 裁剪 WindowPage 中超长的工具参数与工具输出预览（兼容历史数 MB 旧缓存），绝不改动正文、思考、图片或完整冷分片。
func TrimWindowPage(page WindowPage) WindowPage {
	if len(page.Turns) == 0 {
		return page
	}
	page.Turns, _ = trimWindowTurns(page.Turns)
	return page
}

// trimWindowTurns trims oversized tool preview blocks in turns and reports whether any block was shortened.
// trimWindowTurns 裁剪回合切片中的超长工具预览块，并返回是否实际发生缩短（用于避免重复重写已瘦身缓存）。
func trimWindowTurns(turns []WindowTurn) ([]WindowTurn, bool) {
	if len(turns) == 0 {
		return turns, false
	}
	changed := false
	trimmed := make([]WindowTurn, len(turns))
	for i, wt := range turns {
		cp := wt
		if len(wt.AssistantBlocks) > 0 {
			blocks := make([]WindowBlock, len(wt.AssistantBlocks))
			for j, blk := range wt.AssistantBlocks {
				switch strings.ToLower(blk.Kind) {
				case "tool_call":
					nextArgs := trimWindowToolArgs(blk.ToolName, blk.Args)
					if nextArgs != blk.Args {
						blk.Args = nextArgs
						changed = true
					}
				case "tool_result":
					nextText := trimWindowPreview(blk.Text, MaxWindowToolOutputBytes)
					if nextText != blk.Text {
						blk.Text = nextText
						changed = true
					}
				}
				blocks[j] = blk
			}
			cp.AssistantBlocks = blocks
		}
		trimmed[i] = cp
	}
	return trimmed, changed
}

// trimWindowToolArgs caps bulky tool_call argument strings while granting plan/steps tools a larger 16 KiB allowance so JSON step lists stay intact.
// trimWindowToolArgs 限制普通工具调用参数的渲染预览长度，并为计划/步骤类工具保留 16 KiB 上限以免破坏计划 JSON 解析。
func trimWindowToolArgs(toolName, raw string) string {
	limit := MaxWindowToolArgsBytes
	low := strings.ToLower(strings.TrimSpace(toolName))
	if strings.Contains(low, "plan") || strings.Contains(low, "step") || strings.Contains(low, "todo") {
		limit = MaxWindowPlanArgsBytes
	}
	return trimWindowPreview(raw, limit)
}

// fileHasJSONLContent checks in O(1) (<=512 bytes) whether path exists and starts with a JSON object line.
// fileHasJSONLContent 在 O(1) 时间内（至多读 512 字节）判断 JSONL 缓存文件是否非空且有效，避免打开会话时解码数 MB 全文。
func fileHasJSONLContent(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var buf [512]byte
	n, _ := f.Read(buf[:])
	trimmed := bytes.TrimSpace(buf[:n])
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// trimWindowPreview truncates raw to at most limit UTF-8 bytes without splitting multi-byte runes and appends a compact omission marker.
// trimWindowPreview 按 UTF-8 安全边界将超长工具预览截断至 limit 字节并附带省略字节提示。
func trimWindowPreview(raw string, limit int) string {
	if limit <= 0 || len(raw) <= limit {
		return raw
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(raw[cut]) {
		cut--
	}
	omitted := len(raw) - cut
	return fmt.Sprintf("%s\n... [preview truncated: %d bytes omitted; full output archived in shard]", raw[:cut], omitted)
}

//endregion -----------------------------------------------------------------

// DecorateFileBlock retains attachment identity before creating a short UI label.
// DecorateFileBlock 在生成展示标签之前保留附件编号和简介。
func DecorateFileBlock(block *WindowBlock) {
	if tag := strings.TrimSpace(block.Text); strings.HasPrefix(tag, "<file ") {
		if end := strings.IndexByte(tag, '>'); end > 0 {
			block.Index = extractXMLAttr(tag[:end+1], "id")
			block.Brief = extractXMLAttr(tag[:end+1], "brief")
		}
	}
	block.Text = CompactUserFileTagForWindow(block.Text)
}
