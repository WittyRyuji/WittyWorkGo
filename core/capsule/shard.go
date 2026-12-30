/*
    WITTYCODE APPLICATION

	0-based JSONL context shard writer, O(1) offset reader, 4MB tool cap, and receipt-preserving pruner

    File    : core/capsule/shard.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:20
	Note	: Implements 8MB target / 90% roll / 15.9MB hard cap / 16MB read gate and inline tool output storage.
*/

package capsule

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
	"wittycode/core/filesystem"
)

// region Structs -----------------------------------------------------------

// PruneStats summarizes reclaimed bytes and rewritten shards from one PruneToolOutputs pass.
// PruneStats 汇总一次工具正文裁剪回收的字节数、裁剪记录数与重写分片数。
type PruneStats struct {
	PrunedRecords int
	Rewritten     int
	BytesSaved    int64
}

//endregion -----------------------------------------------------------------
// region Tool Output Capping & Summary Helpers -----------------------------

// TruncateToolOutput caps raw at maxBytes (4 MiB default) using UTF-8-safe head/tail preservation.
// TruncateToolOutput 按 UTF-8 安全边界将超长工具输出裁剪至 maxBytes 以内，保留首尾关键证据并附加截断标记。
func TruncateToolOutput(raw string, maxBytes int) (string, bool) {
	if maxBytes <= 0 {
		maxBytes = MaxToolOutputBytes
	}
	if len(raw) <= maxBytes {
		return raw, false
	}

	omitted := len(raw) - maxBytes
	marker := fmt.Sprintf("\n... [truncated %d bytes] ...\n", omitted)
	if len(marker) >= maxBytes {
		return safeTrimUTF8Prefix(raw, maxBytes), true
	}

	avail := maxBytes - len(marker)
	headBudget := (avail * 6) / 10
	tailBudget := avail - headBudget

	head := safeTrimUTF8Prefix(raw, headBudget)
	tail := safeTrimUTF8Suffix(raw, tailBudget)
	out := head + marker + tail
	if len(out) > maxBytes {
		return safeTrimUTF8Prefix(out, maxBytes), true
	}
	return out, true
}

// SummarizeToolOutput extracts a compact single-line evidence excerpt for a ToolReceipt.
// SummarizeToolOutput 从工具输出中提取简洁单行最短证据，作为永不丢失的回执摘要。
func SummarizeToolOutput(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 240
	}
	collapsed := strings.Join(strings.Fields(raw), " ")
	if collapsed == "" {
		return "(empty output)"
	}
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	return string(runes[:maxRunes]) + "…"
}

// safeTrimUTF8Prefix trims s to at most maxBytes without splitting a multi-byte UTF-8 rune.
// safeTrimUTF8Prefix 在不截断多字节 UTF-8 字符的前提下将字符串前缀截断至 maxBytes 以内。
func safeTrimUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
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

// safeTrimUTF8Suffix trims s from the end to at most maxBytes without splitting a multi-byte UTF-8 rune.
// safeTrimUTF8Suffix 在不截断多字节 UTF-8 字符的前提下保留不超过 maxBytes 的末尾子串。
func safeTrimUTF8Suffix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

//endregion -----------------------------------------------------------------
// region Shard Append, Seek Read & Pruning ---------------------------------

// ReadRecordAt performs an O(1) offset seek into context.<ShardNo>.jsonl guarded by MaxReadBytes (16 MiB).
// ReadRecordAt 按 (shard_no, byte_offset, byte_len) 直接定位读取单条分片记录，受 16 MiB 安全闸门保护。
func (c *Capsule) ReadRecordAt(ptr ShardPointer) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Record{}, ErrClosed
	}
	return c.readRecordAtLocked(ptr)
}

// ReadRecordBySeq resolves seq through session_self.db's live pointer table and reads the record safely across shard prunes.
// ReadRecordBySeq 通过不可变逻辑主键 seq 查询 session_self.db 最新偏移后读取记录，完全免疫分片裁剪导致的偏移漂移。
func (c *Capsule) ReadRecordBySeq(seq uint64) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Record{}, ErrClosed
	}
	ptr, err := c.idx.lookupRecordPointer(seq)
	if err != nil {
		return Record{}, err
	}
	return c.readRecordAtLocked(ptr)
}

// ReadToolReceipt resolves a ToolReceipt using its immutable RecordSeq (falling back to legacy CallID/Pointer) and reads its record.
// ReadToolReceipt 优先按不可变逻辑主键 RecordSeq（旧回执自动回退 CallID 或原始 Pointer）读取对应工具输出记录。
func (c *Capsule) ReadToolReceipt(receipt ToolReceipt) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Record{}, ErrClosed
	}
	if receipt.RecordSeq > 0 {
		ptr, err := c.idx.lookupRecordPointer(receipt.RecordSeq)
		if err == nil {
			return c.readRecordAtLocked(ptr)
		}
	}
	return c.readRecordAtLocked(receipt.Pointer)
}

// PruneToolOutputs strips bulky bodies from historical tool_output records older than keepRecentTurns
// while strictly preserving every ToolReceipt field and refreshing session_self.db byte offsets atomically.
// PruneToolOutputs 裁剪早于 keepRecentTurns 的旧工具原始正文，同时严格保留全部最小回执并同步刷新索引指针。
func (c *Capsule) PruneToolOutputs(ctx context.Context, keepRecentTurns uint32) (PruneStats, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return PruneStats{}, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return PruneStats{}, err
	}

	hdr, err := c.idx.loadHeader()
	if err != nil {
		return PruneStats{}, err
	}
	if hdr.LastTurnSeq <= keepRecentTurns {
		return PruneStats{}, nil
	}
	cutoffTurn := hdr.LastTurnSeq - keepRecentTurns

	shards, err := c.listShardNumbersLocked()
	if err != nil {
		return PruneStats{}, err
	}

	var stats PruneStats
	for _, shardNo := range shards {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		pruned, saved, err := c.pruneShardLocked(shardNo, cutoffTurn)
		if err != nil {
			return stats, err
		}
		if pruned > 0 {
			stats.PrunedRecords += pruned
			stats.Rewritten++
			stats.BytesSaved += saved
		}
	}
	return stats, nil
}

// appendShardRecordLocked appends rec to activeShard, enforcing the 15.9 MiB hard cap before write
// and rolling to activeShard+1 after finishing the record once >= 90% (7.2 MiB) is reached.
// appendShardRecordLocked 向当前分片追加记录：写前守卫 15.9 MiB 硬顶，写完若达 90%（7.2 MiB）水位则滚卷至下一分片。
func (c *Capsule) appendShardRecordLocked(activeShard uint32, rec Record) (ShardPointer, uint32, bool, error) {
	if rec.Frame != nil && rec.Frame.Kind == TurnEnd && rec.Turn != nil {
		copy := *rec.Turn
		copy.Messages = nil
		rec.Turn = &copy
	}
	if c.cfg.Root != nil || c.rootID != "" {
		var high int
		if err := c.idx.db.QueryRow("SELECT COALESCE(MAX(shard_no),0) FROM records").Scan(&high); err != nil {
			return ShardPointer{}, activeShard, false, err
		}
		activeShard = max(activeShard, uint32(high))
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return ShardPointer{}, activeShard, false, fmt.Errorf("encode shard record: %w", err)
	}
	line = append(line, '\n')
	lineLen := int64(len(line))

	if lineLen > c.cfg.HardShardCapBytes {
		return ShardPointer{}, activeShard, false, fmt.Errorf("%w: %d bytes > %d", ErrRecordTooLarge, lineLen, c.cfg.HardShardCapBytes)
	}

	shardNo := activeShard
	shardPath, err := c.cfg.Local.SessionContextShard(c.rootID, shardNo)
	if err != nil {
		return ShardPointer{}, activeShard, false, err
	}

	curSize := fileSizeOrZero(shardPath)
	rolled := false
	// Defensive guard: if writing would exceed the 15.9 MiB hard cap on a non-empty shard, roll before writing.
	if curSize >= c.cfg.RollThresholdBytes || curSize > 0 && curSize+lineLen > c.cfg.HardShardCapBytes {
		shardNo++
		rolled = true
		shardPath, err = c.cfg.Local.SessionContextShard(c.rootID, shardNo)
		if err != nil {
			return ShardPointer{}, activeShard, false, err
		}
		curSize = fileSizeOrZero(shardPath)
	}

	out := c.cfg.IO.Append(context.Background(), filesystem.WriteRequest{Root: string(c.rootID), Path: shardPath, Offset: curSize, Data: line, Barrier: rec.Frame == nil || rec.Frame.Kind != StepChunk})
	if out.Err != nil {
		return ShardPointer{}, activeShard, false, out.Err
	}
	ptr := ShardPointer{
		ShardNo:    shardNo,
		ByteOffset: curSize,
		ByteLen:    uint32(lineLen),
	}

	nextShard := shardNo
	// Roll at 90% (7.2 MiB) after finishing the current record intact so the next record starts fresh.
	if curSize+lineLen >= c.cfg.RollThresholdBytes {
		nextShard = shardNo + 1
		rolled = true
	}
	return ptr, nextShard, rolled, nil
}

// readRecordAtLocked seeks directly to ptr inside context.<ShardNo>.jsonl and decodes the Record.
// readRecordAtLocked 校验 16 MiB 读取闸门后直接按字节偏移定位解码单条分片记录。
func (c *Capsule) readRecordAtLocked(ptr ShardPointer) (Record, error) {
	r, e := c.rawRecord(ptr)
	if e != nil {
		return Record{}, e
	}
	if r.SessionID != "" && r.SessionID != c.cfg.SessionID {
		return Record{}, ErrShardCorrupt
	}
	if e = c.expand(&r, c.idx.db); e != nil {
		return Record{}, e
	}
	return r, nil
}

// rawRecord reads one frame without following references.
// rawRecord 读取单条记录，不追随其内部引用。
func (c *Capsule) rawRecord(ptr ShardPointer) (Record, error) {
	if ptr.ByteLen == 0 {
		return Record{}, fmt.Errorf("%w: zero byte length", ErrShardCorrupt)
	}
	if ptr.ByteLen > c.cfg.MaxReadBytes {
		return Record{}, fmt.Errorf("%w: %d > %d", ErrReadGateExceeded, ptr.ByteLen, c.cfg.MaxReadBytes)
	}
	if ptr.ByteOffset < 0 {
		return Record{}, fmt.Errorf("%w: negative offset %d", ErrShardCorrupt, ptr.ByteOffset)
	}

	shardPath, err := c.cfg.Local.SessionContextShard(c.rootID, ptr.ShardNo)
	if err != nil {
		return Record{}, err
	}
	f, err := os.Open(shardPath)
	if err != nil {
		return Record{}, fmt.Errorf("open shard %d: %w", ptr.ShardNo, err)
	}
	defer func() { _ = f.Close() }()

	buf := make([]byte, ptr.ByteLen)
	n, err := f.ReadAt(buf, ptr.ByteOffset)
	if err != nil && !errors.Is(err, io.EOF) {
		return Record{}, fmt.Errorf("read shard %d at %d: %w", ptr.ShardNo, ptr.ByteOffset, err)
	}
	if uint32(n) != ptr.ByteLen {
		return Record{}, fmt.Errorf("%w: short read %d != %d", ErrShardCorrupt, n, ptr.ByteLen)
	}

	var rec Record
	if err := json.Unmarshal(buf, &rec); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrShardCorrupt, err)
	}
	return rec, nil
}

// pruneShardLocked rewrites one shard atomically stripping raw bodies from eligible tool outputs and refreshes DB pointers.
// pruneShardLocked 对单个分片执行裁剪重写（保留最小回执），并在单事务内刷新 session_self.db 的字节偏移指针。
func (c *Capsule) pruneShardLocked(shardNo uint32, cutoffTurn uint32) (int, int64, error) {
	shardPath, err := c.cfg.Local.SessionContextShard(c.rootID, shardNo)
	if err != nil {
		return 0, 0, err
	}
	origSize := fileSizeOrZero(shardPath)
	if origSize == 0 {
		return 0, 0, nil
	}

	records, err := c.scanShardFileLocked(shardNo)
	if err != nil {
		return 0, 0, err
	}

	prunedCount := 0
	for i := range records {
		r := &records[i].rec
		if r.SessionID == c.cfg.SessionID && r.Kind == RecordToolOutput && r.ToolOutput != nil && r.TurnSeq <= cutoffTurn && !r.ToolOutput.Pruned && r.ToolOutput.Body != "" {
			r.ToolOutput.Body = ""
			r.ToolOutput.Pruned = true
			prunedCount++
		}
	}
	if prunedCount == 0 {
		return 0, 0, nil
	}

	tmpPath := shardPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, 0, fmt.Errorf("create prune temp shard %d: %w", shardNo, err)
	}

	updated := make([]shardPointerUpdate, 0, len(records))
	var offset int64
	for _, entry := range records {
		line, mErr := json.Marshal(entry.rec)
		if mErr != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return 0, 0, fmt.Errorf("encode pruned record %d: %w", entry.rec.Seq, mErr)
		}
		line = append(line, '\n')
		if _, wErr := f.Write(line); wErr != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return 0, 0, fmt.Errorf("write pruned shard %d: %w", shardNo, wErr)
		}
		pruned := entry.rec.Kind == RecordToolOutput && entry.rec.ToolOutput != nil && entry.rec.ToolOutput.Pruned
		updated = append(updated, shardPointerUpdate{
			seq:        entry.rec.Seq,
			byteOffset: offset,
			byteLen:    uint32(len(line)),
			pruned:     pruned,
		})
		offset += int64(len(line))
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return 0, 0, fmt.Errorf("sync pruned shard %d: %w", shardNo, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, 0, fmt.Errorf("close pruned shard %d: %w", shardNo, err)
	}
	if err := os.Rename(tmpPath, shardPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, 0, fmt.Errorf("replace pruned shard %d: %w", shardNo, err)
	}

	if err := c.idx.updateShardPointers(shardNo, updated); err != nil {
		return 0, 0, err
	}
	saved := max(origSize-offset, 0)
	return prunedCount, saved, nil
}

// needsShardPointerRebuildLocked detects crash-induced drift between shard file sizes on disk and max indexed byte offsets in session_self.db.
// needsShardPointerRebuildLocked 检测裁剪重写或写入中途崩溃导致的分片实际字节数与 session_self.db 偏移指针不一致，以便启动时自动修复。
func (c *Capsule) needsShardPointerRebuildLocked() bool {
	indexedEnds, err := c.idx.shardEndOffsets()
	if err != nil {
		return false
	}
	shards, err := c.listShardNumbersLocked()
	if err != nil {
		return false
	}
	for _, shardNo := range shards {
		shardPath, pErr := c.cfg.Local.SessionContextShard(c.rootID, shardNo)
		if pErr != nil {
			continue
		}
		diskSize := fileSizeOrZero(shardPath)
		idxEnd := indexedEnds[shardNo]
		if diskSize < idxEnd {
			return true
		}
		if diskSize > idxEnd && c.tailHasValidRecordLocked(shardNo, idxEnd) {
			return true
		}
	}
	for shardNo, idxEnd := range indexedEnds {
		if idxEnd <= 0 {
			continue
		}
		shardPath, pErr := c.cfg.Local.SessionContextShard(c.rootID, shardNo)
		if pErr != nil {
			continue
		}
		diskSize := fileSizeOrZero(shardPath)
		if diskSize < idxEnd {
			return true
		}
		if diskSize > idxEnd && c.tailHasValidRecordLocked(shardNo, idxEnd) {
			return true
		}
	}
	return false
}

// tailHasValidRecordLocked checks whether bytes [startOffset, EOF) of a shard contain at least one parseable JSONL Record.
// Skipping trailing blank/corrupt lines prevents infinite RebuildIndex loops after scanShardFileLocked tolerates corrupt lines.
// tailHasValidRecordLocked 检查分片偏移 startOffset 之后是否存在至少一条可解析记录，避免跳过损坏残行后每次重启触发无限全量重建索引。
func (c *Capsule) tailHasValidRecordLocked(shardNo uint32, startOffset int64) bool {
	shardPath, err := c.cfg.Local.SessionContextShard(c.rootID, shardNo)
	if err != nil {
		return false
	}
	f, err := os.Open(shardPath)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if startOffset > 0 {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return false
		}
	}
	reader := bufio.NewReaderSize(f, 32*1024)
	for {
		line, readErr := readBoundedLine(reader, int64(c.cfg.MaxReadBytes))
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var rec Record
				if json.Unmarshal([]byte(trimmed), &rec) == nil {
					return true
				}
			}
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, ErrReadGateExceeded) || readErr != nil {
			return false
		}
	}
}

// readBoundedLine reads one newline-delimited line from r without buffering more than maxBytes in memory.
// When a single line exceeds maxBytes, it drains the remainder of that line up to '\n' or EOF without buffering
// and returns (nil, ErrReadGateExceeded) with exact skipped byte count via drainLineRemainder.
// readBoundedLine 按最大字节上限安全读取单行 JSONL，超出 maxBytes 立即停止缓冲并返回 ErrReadGateExceeded，防止无换行损坏大文件 OOM。
func readBoundedLine(r *bufio.Reader, maxBytes int64) ([]byte, error) {
	line, _, _, err := readBoundedLineInfo(r, maxBytes)
	return line, err
}

// readBoundedLineInfo reads one line up to maxBytes; on ErrReadGateExceeded it drains to '\n' or EOF and reports
// total line bytes plus whether EOF was reached without a trailing newline (for safe tail-only truncation).
// readBoundedLineInfo 安全读取单行；超限时继续流式排空至换行或 EOF（不占内存），返回总字节数与是否触达文件末尾供尾部修复安全判别。
func readBoundedLineInfo(r *bufio.Reader, maxBytes int64) (line []byte, totalBytes int64, hitEOF bool, err error) {
	if maxBytes <= 0 {
		maxBytes = int64(MaxReadBytes)
	}
	var buf []byte
	for {
		frag, rErr := r.ReadSlice('\n')
		totalBytes += int64(len(frag))
		if int64(len(buf))+int64(len(frag)) > maxBytes {
			// Oversized line: stop buffering immediately and drain the remainder of this line to '\n' or EOF.
			buf = nil
			for errors.Is(rErr, bufio.ErrBufferFull) {
				var more []byte
				more, rErr = r.ReadSlice('\n')
				totalBytes += int64(len(more))
			}
			return nil, totalBytes, errors.Is(rErr, io.EOF), fmt.Errorf("%w: line > %d", ErrReadGateExceeded, maxBytes)
		}
		if len(frag) > 0 {
			buf = append(buf, frag...)
		}
		if errors.Is(rErr, bufio.ErrBufferFull) {
			continue
		}
		return buf, totalBytes, errors.Is(rErr, io.EOF), rErr
	}
}

// scannedShardRecord pairs one decoded Record with its exact ShardPointer discovered while scanning a shard.
// scannedShardRecord 保存扫描分片时还原的单条记录及其字节偏移指针。
type scannedShardRecord struct {
	rec Record
	ptr ShardPointer
}

// repairShardTailLocked checks the active shard for an interrupted trailing partial/corrupt JSONL line and truncates ONLY that trailing line.
// repairShardTailLocked 在打开胶囊时检测活跃分片最末一行是否存在崩溃残留的半截坏行，严格仅截断末尾残缺行，绝不误删中间坏行之后的正常历史。
func (c *Capsule) repairShardTailLocked(shardNo uint32) error {
	shardPath, err := c.cfg.Local.SessionContextShard(c.rootID, shardNo)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(shardPath, os.O_RDWR, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	reader := bufio.NewReaderSize(f, 64*1024)
	var offset int64
	for {
		line, lineBytes, hitEOF, readErr := readBoundedLineInfo(reader, int64(c.cfg.MaxReadBytes))
		if errors.Is(readErr, ErrReadGateExceeded) {
			lineEnd := offset + lineBytes
			isLastLine := hitEOF || lineEnd >= info.Size()
			if isLastLine && offset < info.Size() {
				// Truncate ONLY if the oversized corrupt line is actually the trailing line at EOF.
				if tErr := f.Truncate(offset); tErr != nil {
					return tErr
				}
				return f.Sync()
			}
			// Mid-file oversized line: preserve intact subsequent records and keep scanning.
			log.Printf("capsule: preserving shard %d after oversized mid-file line (%d bytes) at offset %d", shardNo, lineBytes, offset)
			offset = lineEnd
			continue
		}
		if len(line) > 0 {
			lineEnd := offset + int64(len(line))
			isLastLine := errors.Is(readErr, io.EOF) || lineEnd >= info.Size()
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var rec Record
				valid := strings.HasSuffix(string(line), "\n") && json.Unmarshal([]byte(trimmed), &rec) == nil
				if !valid {
					if isLastLine {
						// Truncate ONLY the corrupt/incomplete trailing line at offset; never delete records after a mid-file corrupt line.
						if tErr := f.Truncate(offset); tErr != nil {
							return tErr
						}
						return f.Sync()
					}
					log.Printf("capsule: preserving shard %d after mid-file corrupt line at offset %d", shardNo, offset)
				}
			}
			offset = lineEnd
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	return nil
}

// scanShardFileLocked reads every JSONL line from context.<shardNo>.jsonl with accurate byte offsets.
// scanShardFileLocked 顺序扫描单个分片文件并精确计算每条记录的字节偏移与长度。
func (c *Capsule) scanShardFileLocked(shardNo uint32) ([]scannedShardRecord, error) {
	shardPath, err := c.cfg.Local.SessionContextShard(c.rootID, shardNo)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(shardPath)
	if err != nil {
		return nil, fmt.Errorf("open shard %d: %w", shardNo, err)
	}
	defer func() { _ = f.Close() }()

	reader := bufio.NewReaderSize(f, 64*1024)
	var out []scannedShardRecord
	var offset int64
	var corruptLines int
	var firstCorruptErr error

	for {
		line, lineBytes, hitEOF, readErr := readBoundedLineInfo(reader, int64(c.cfg.MaxReadBytes))
		if errors.Is(readErr, ErrReadGateExceeded) {
			corruptLines++
			if firstCorruptErr == nil {
				firstCorruptErr = readErr
			}
			log.Printf("capsule: skipping oversized JSONL line in shard %d (%d bytes) at offset %d", shardNo, lineBytes, offset)
			offset += lineBytes
			if hitEOF {
				break
			}
			continue
		}
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var rec Record
				if err := json.Unmarshal([]byte(trimmed), &rec); err != nil {
					corruptLines++
					if firstCorruptErr == nil {
						firstCorruptErr = fmt.Errorf("%w: shard %d offset %d: %v", ErrShardCorrupt, shardNo, offset, err)
					}
					// Skip isolated mid-file corrupt lines preserved by repairShardTailLocked so RebuildIndex/PruneToolOutputs recover intact history.
					log.Printf("capsule: skipping corrupt JSONL line in shard %d at offset %d: %v", shardNo, offset, err)
				} else {
					out = append(out, scannedShardRecord{
						rec: rec,
						ptr: ShardPointer{
							ShardNo:    shardNo,
							ByteOffset: offset,
							ByteLen:    uint32(len(line)),
						},
					})
				}
			}
			offset += int64(len(line))
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("scan shard %d: %w", shardNo, readErr)
		}
	}
	if len(out) == 0 && corruptLines > 0 && firstCorruptErr != nil {
		return nil, firstCorruptErr
	}
	return out, nil
}

// listShardNumbersLocked returns all 0-based context.XXXX.jsonl shard numbers present in the session dir in sorted order.
// listShardNumbersLocked 列出当前会话目录下所有已存在的 0-based 分片编号并升序排列。
func (c *Capsule) listShardNumbersLocked() ([]uint32, error) {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read session dir: %w", err)
	}
	var nums []uint32
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "context.") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		mid := strings.TrimSuffix(strings.TrimPrefix(name, "context."), ".jsonl")
		n, parseErr := strconv.ParseUint(mid, 10, 32)
		if parseErr != nil {
			continue
		}
		nums = append(nums, uint32(n))
	}
	slices.Sort(nums)
	return nums, nil
}

// fileSizeOrZero returns the current byte size of path, or 0 if it does not yet exist.
// fileSizeOrZero 返回文件当前字节大小，文件尚不存在时返回 0。
func fileSizeOrZero(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// writeFileAtomic writes payload to a sibling .tmp file and atomically renames it over target.
// writeFileAtomic 通过同目录临时文件原子写入并替换目标文件。
func writeFileAtomic(target string, payload []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return fmt.Errorf("ensure parent dir: %w", err)
	}
	return filesystem.Replace(target, payload)
}

//endregion -----------------------------------------------------------------
