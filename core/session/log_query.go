// Read-only paged queries for session-local execution evidence.
// 会话运行日志的只读分页查询。
package session

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// RecallQuery is shared by lines, keyword, diff and sequential reads.
// RecallQuery 统一表示行范围、关键词、差异及顺序分页参数。
type RecallQuery struct {
	Index     string `json:"index"`
	Mode      string `json:"mode"`
	Keyword   string `json:"keyword,omitempty"`
	File      string `json:"file,omitempty"`
	Context   *int   `json:"context,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Slice     int    `json:"slice,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
}

// RecallPage retains the original reference while using a new call identity.
// RecallPage 保留目标引用，读回操作拥有自己的调用编号。
type RecallPage struct {
	capsule.ToolOutcome
	SourceIndex string `json:"sourceIndex"`
	LogState    string `json:"logState"`
	Content     string `json:"content"`
	HasMore     bool   `json:"hasMore"`
	NextCursor  string `json:"nextCursor,omitempty"`
}

// validate rejects mutually incompatible filters before reading anything.
// validate 读文件前验证互斥参数和分页范围。
func (q *RecallQuery) validate() error {
	if q.Slice == 0 {
		q.Slice = 4000
	}
	if q.Slice < 1 || q.Slice > capsule.InlineToolTokenLimit || len(q.Cursor) > 110 || len(q.Keyword) > 4096 || len(q.File) > 4096 {
		return ErrInvalidConfig
	}
	if q.Mode != "diff" && q.File != "" || q.Mode != "lines" && (q.StartLine != 0 || q.EndLine != 0) || q.Mode != "keyword" && q.Context != nil {
		return ErrInvalidConfig
	}
	switch q.Mode {
	case "lines":
		if q.StartLine < 1 || q.EndLine < q.StartLine || q.Keyword != "" {
			return ErrInvalidConfig
		}
	case "keyword":
		if q.Keyword == "" || q.Context != nil && (*q.Context < 0 || *q.Context > 64) {
			return ErrInvalidConfig
		}
	case "full":
		if q.Keyword != "" {
			return ErrInvalidConfig
		}
	case "diff":
	default:
		return ErrInvalidConfig
	}
	return nil
}

// Recall returns exactly one bounded page from this session without executing commands.
// Recall 在当前会话内按预算只返回一页，不执行原命令。
func (s *Session) Recall(ctx context.Context, requestIndex string, q RecallQuery) (RecallPage, error) {
	page := RecallPage{ToolOutcome: capsule.ToolOutcome{Tool: "recall", Index: requestIndex, Status: "ok"}, SourceIndex: q.Index, LogState: "available"}
	if err := q.validate(); err != nil {
		return page, err
	}
	if err := ctx.Err(); err != nil {
		return page, err
	}
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	dir, err := s.runtimePath(false)
	var m runtimeRecord
	if err == nil {
		m, err = s.runtimeMeta(dir, q.Index)
	}
	if errors.Is(err, os.ErrNotExist) {
		return s.recallInline(ctx, page, q)
	}
	if err != nil {
		return page, err
	}
	if m.Status == "expired" || m.Status == "cleared" {
		page.LogState = m.Status
		page.Status = "unavailable"
		return page, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return page, err
	}
	defer root.Close()
	data, err := root.Open(q.Index + ".log")
	if err != nil {
		page.LogState = "missing"
		page.Status = "unavailable"
		return page, err
	}
	defer data.Close()
	fi, err := data.Stat()
	if err != nil {
		return page, err
	}
	if !m.Complete || m.Size != fi.Size() {
		page.LogState = "partial"
	}
	var ranges io.Reader
	seq, e := root.Open(q.Index + ".seq")
	if e == nil {
		defer seq.Close()
		ranges = bufio.NewReader(seq)
	}
	return buildRecallPage(ctx, page, q, data, ranges, fmt.Sprint(m.SID, "/", m.Instance, "/", fi.Size(), "/", fi.ModTime().UnixNano()))
}

// recallInline locates a previously delivered payload even after the database is rebuilt.
// recallInline 在重建索引后仍可定位历史中已经交付的内容。
func (s *Session) recallInline(ctx context.Context, page RecallPage, q RecallQuery) (RecallPage, error) {
	var turn uint32
	var n int
	if _, err := fmt.Sscanf(q.Index, "T%d.%d", &turn, &n); err != nil || n < 1 || turn == 0 || fmt.Sprintf("T%d.%d", turn, n) != q.Index {
		return page, ErrInvalidConfig
	}
	e, err := s.cap.ToolCall(turn, n)
	if err == nil {
		rec, rerr := s.cap.ReadRecordBySeq(e.RecordSeq)
		if rerr != nil {
			return page, rerr
		}
		if rec.Turn != nil && rec.TurnSeq == turn && rec.SessionID == s.sid {
			var result *provider.ToolResult
			var count int
			for _, msg := range rec.Turn.Messages {
				for _, p := range msg.Parts {
					if p.ToolCall != nil && p.ToolCall.ID == e.CallID {
						count++
					}
					if p.ToolResult != nil && p.ToolResult.CallID == e.CallID {
						if result != nil {
							return page, ErrInvalidConfig
						}
						result = p.ToolResult
					}
				}
			}
			if count == 1 && result != nil {
				body := result.Output
				var wrapped capsule.ToolOutcome
				if json.Unmarshal([]byte(body), &wrapped) == nil && wrapped.Index == q.Index && wrapped.Tool != "" {
					page.LogState = "missing"
					page.Status = "unavailable"
					return page, nil
				}
				if strings.HasPrefix(body, "[receipt] ") {
					var r capsule.ToolReceipt
					if json.Unmarshal([]byte(strings.TrimPrefix(body, "[receipt] ")), &r) != nil || r.RecordSeq == 0 || r.CallID != e.CallID {
						return page, ErrInvalidConfig
					}
					saved, err := s.cap.ReadRecordBySeq(r.RecordSeq)
					if err != nil || saved.ToolOutput == nil || saved.ToolOutput.CallID != e.CallID || saved.TurnSeq != turn || saved.SessionID != s.sid || saved.ToolOutput.Pruned {
						page.LogState = "missing"
						page.Status = "unavailable"
						return page, nil
					}
					body = saved.ToolOutput.Body
				}
				return buildRecallPage(ctx, page, q, strings.NewReader(body), nil, fmt.Sprintf("%s/%d/%x", s.sid, e.RecordSeq, sha256.Sum256([]byte(body))))
			}
		}
	}
	page.LogState = "missing"
	page.Status = "unavailable"
	return page, nil
}

// buildRecallPage budgets the serialized response including escaped characters and cursor.
// buildRecallPage 按实际序列化结果计量，包含转义、元数据与续读游标。
func buildRecallPage(ctx context.Context, page RecallPage, q RecallQuery, src io.ReadSeeker, ranges io.Reader, version string) (RecallPage, error) {
	cursor := q.Cursor
	q.Cursor = ""
	params, _ := json.Marshal(q)
	token := func(offset int64) string {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d", version, params, offset)))
		return strconv.FormatInt(offset, 10) + "." + fmt.Sprintf("%x", sum[:16])
	}
	var start int64
	if cursor != "" {
		pos, _, _ := strings.Cut(cursor, ".")
		x, err := strconv.ParseInt(pos, 10, 64)
		if err != nil || x <= 0 || token(x) != cursor {
			return page, ErrInvalidConfig
		}
		start = x
	}
	maxBytes := q.Slice*4 + 8
	var raw []byte
	if q.Mode == "full" {
		if _, err := src.Seek(start, io.SeekStart); err != nil {
			return page, err
		}
		raw = make([]byte, maxBytes)
		n, err := io.ReadFull(src, raw)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return page, err
		}
		raw = raw[:n]
	} else {
		var err error
		raw, err = filterLog(ctx, src, ranges, q, start, maxBytes)
		if err != nil {
			return page, err
		}
	}
	if len(raw) == 0 && start != 0 {
		return page, ErrInvalidConfig
	}
	measure := func(n int) bool {
		page.Content = string(raw[:n])
		page.HasMore = n < len(raw)
		page.NextCursor = ""
		if page.HasMore {
			page.NextCursor = token(start + int64(n))
		}
		encoded, _ := json.Marshal(page)
		return capsule.EstimateTokens(string(encoded)) <= q.Slice
	}
	if len(raw) < maxBytes && measure(len(raw)) {
		return page, nil
	}
	lo, hi := 0, len(raw)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if measure(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	for lo > 0 && lo < len(raw) && !utf8.RuneStart(raw[lo]) {
		lo--
	}
	if i := bytes.LastIndexByte(raw[:lo], '\n'); i >= 0 && i+1 >= lo/2 {
		lo = i + 1
	}
	if lo == 0 || !measure(lo) {
		return page, errors.New("recall slice too small for one character and metadata")
	}
	return page, nil
}

// filterLog projects a stable line stream and merges adjacent matching ranges.
// filterLog 按原始顺序筛选行并合并相邻的命中区域。
func filterLog(ctx context.Context, src io.Reader, ranges io.Reader, q RecallQuery, skip int64, limit int) ([]byte, error) {
	var buf bytes.Buffer
	write := func(text string) {
		if skip >= int64(len(text)) {
			skip -= int64(len(text))
			return
		}
		if buf.Len() >= limit {
			return
		}
		text = text[skip:]
		skip = 0
		buf.WriteString(text[:min(len(text), limit-buf.Len())])
	}
	before := 2
	if q.Context != nil {
		before = *q.Context
	}
	keyword := strings.ToLower(q.Keyword)
	var pending []string
	var offset, end int64
	var stream string
	var until int
	var header string
	var hunk strings.Builder
	eligible, matched := false, false
	flush := func() {
		if matched && eligible {
			write(header)
			write(hunk.String())
			header = ""
		}
		hunk.Reset()
		matched = false
	}
	reader := bufio.NewReader(src)
	for n := 1; buf.Len() < limit; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		if len(line) == 0 {
			break
		}
		for ranges != nil && offset >= end {
			var span [9]byte
			if _, e := io.ReadFull(ranges, span[:]); e != nil {
				ranges = nil
				stream = ""
				break
			}
			end = int64(binary.LittleEndian.Uint64(span[:8]))
			stream = "stdout"
			if span[8] == 1 {
				stream = "stderr"
			}
		}
		offset += int64(len(line))
		hit := keyword == "" || strings.Contains(strings.ToLower(line), keyword)
		switch q.Mode {
		case "lines":
			if n > q.EndLine {
				return buf.Bytes(), nil
			}
			if n >= q.StartLine {
				write(fmt.Sprintf("%d %s %s", n, stream, line))
			}
		case "keyword":
			row := fmt.Sprintf("%d %s %s", n, stream, line)
			if hit {
				for _, p := range pending {
					write(p)
				}
				pending = nil
				until = n + before
			}
			if n <= until {
				write(row)
			} else if before > 0 {
				pending = append(pending, row)
				if len(pending) > before {
					pending = pending[1:]
				}
			}
		case "diff":
			if strings.HasPrefix(line, "diff --git ") {
				flush()
				header = line
				eligible = q.File == "" || strings.HasSuffix(strings.TrimRight(line, "\r\n"), " b/"+q.File)
				continue
			}
			if strings.HasPrefix(line, "@@ ") {
				flush()
			}
			if eligible {
				if strings.HasPrefix(line, "+++ b/") && q.File != "" {
					eligible = strings.TrimRight(line[6:], "\r\n") == q.File
				}
				hunk.WriteString(line)
				matched = matched || hit
			}
		}
	}
	if q.Mode == "diff" {
		flush()
	}
	return buf.Bytes(), nil
}
