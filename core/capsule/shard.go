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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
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
	shardPath, err := c.cfg.Local.SessionContextShard(c.cfg.SessionID, shardNo)
	if err != nil {
		return ShardPointer{}, activeShard, false, err
	}

	curSize := fileSizeOrZero(shardPath)
	rolled := false
	// Defensive guard: if writing would exceed the 15.9 MiB hard cap on a non-empty shard, roll before writing.
	if curSize > 0 && curSize+lineLen > c.cfg.HardShardCapBytes {
		shardNo++
		rolled = true
		shardPath, err = c.cfg.Local.SessionContextShard(c.cfg.SessionID, shardNo)
		if err != nil {
			return ShardPointer{}, activeShard, false, err
		}
		curSize = fileSizeOrZero(shardPath)
	}

	f, err := os.OpenFile(shardPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return ShardPointer{}, activeShard, false, fmt.Errorf("open shard %d: %w", shardNo, err)
	}
	defer func() { _ = f.Close() }()

	if _, err := f.Write(line); err != nil {
		return ShardPointer{}, activeShard, false, fmt.Errorf("write shard %d: %w", shardNo, err)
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
	if ptr.ByteLen == 0 {
		return Record{}, fmt.Errorf("%w: zero byte length", ErrShardCorrupt)
	}
	if ptr.ByteLen > c.cfg.MaxReadBytes {
		return Record{}, fmt.Errorf("%w: %d > %d", ErrReadGateExceeded, ptr.ByteLen, c.cfg.MaxReadBytes)
	}
	if ptr.ByteOffset < 0 {
		return Record{}, fmt.Errorf("%w: negative offset %d", ErrShardCorrupt, ptr.ByteOffset)
	}

	shardPath, err := c.cfg.Local.SessionContextShard(c.cfg.SessionID, ptr.ShardNo)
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
	shardPath, err := c.cfg.Local.SessionContextShard(c.cfg.SessionID, shardNo)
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
		if r.Kind == RecordToolOutput && r.ToolOutput != nil && r.TurnSeq <= cutoffTurn && !r.ToolOutput.Pruned && r.ToolOutput.Body != "" {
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

// scannedShardRecord pairs one decoded Record with its exact ShardPointer discovered while scanning a shard.
// scannedShardRecord 保存扫描分片时还原的单条记录及其字节偏移指针。
type scannedShardRecord struct {
	rec Record
	ptr ShardPointer
}

// scanShardFileLocked reads every JSONL line from context.<shardNo>.jsonl with accurate byte offsets.
// scanShardFileLocked 顺序扫描单个分片文件并精确计算每条记录的字节偏移与长度。
func (c *Capsule) scanShardFileLocked(shardNo uint32) ([]scannedShardRecord, error) {
	shardPath, err := c.cfg.Local.SessionContextShard(c.cfg.SessionID, shardNo)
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

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			if uint32(len(line)) > c.cfg.MaxReadBytes {
				return nil, fmt.Errorf("%w: line %d > %d", ErrReadGateExceeded, len(line), c.cfg.MaxReadBytes)
			}
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var rec Record
				if err := json.Unmarshal([]byte(trimmed), &rec); err != nil {
					return nil, fmt.Errorf("%w: shard %d offset %d: %v", ErrShardCorrupt, shardNo, offset, err)
				}
				out = append(out, scannedShardRecord{
					rec: rec,
					ptr: ShardPointer{
						ShardNo:    shardNo,
						ByteOffset: offset,
						ByteLen:    uint32(len(line)),
					},
				})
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
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace %s: %w", filepath.Base(target), err)
	}
	return nil
}

//endregion -----------------------------------------------------------------
