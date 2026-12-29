// Runtime logs are session-local evidence. Only a stable receipt is model-visible.
// 运行日志是会话本机证据，模型默认只看到固定回执。
package session

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// runtimeRecord binds a never-reused file to one invocation.
// runtimeRecord 绑定执行实例及本地日志，避免相同名称的工具串号。
type runtimeRecord struct {
	capsule.ToolOutcome
	SID              core.SessionID
	CallID, Instance string
	Turn             uint32
	Number           int
	Size             int64
	Complete         bool
}

// ToolLog owns the ordered raw output, stream ranges and terminal receipt.
// ToolLog 管理有序原始字节、流范围和唯一终态。
type ToolLog struct {
	mu            sync.Mutex
	session       *Session
	meta          runtimeRecord
	data, streams *os.File
	bridge        *StreamBridge
	closed        bool
	writeErr      error
	tail          [2][]byte
	serial        uint64
}

// privateJSON replaces a local snapshot without damaging the last good version.
// privateJSON 使用同目录临时文件原子替换本机快照。
func privateJSON(path string, v any) error {
	buf, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(buf); err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// runtimePath rejects redirects outside the private session folder.
// runtimePath 拒绝重定向的运行目录。
func (s *Session) runtimePath(create bool) (string, error) {
	dir, err := s.mgr.cfg.Local.SessionRuntime(s.sid)
	if err != nil {
		return "", err
	}
	if create {
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("invalid runtime directory")
	}
	return dir, nil
}

// BeginToolLog binds the issue ordinal before any concurrent worker can finish.
// BeginToolLog 在并发执行前按发起顺序确定调用编号。
func (s *Session) BeginToolLog(turn uint32, ordinal int, call provider.ToolCall, emitter core.DataEmitter) (*ToolLog, error) {
	return s.StartToolLog(turn, ordinal, call, rand.Text(), emitter)
}

// StartToolLog binds a dispatcher-issued execution identity to the P4.2 log.
// StartToolLog 将调度器签发的执行身份绑定到 P4.2 运行日志。
func (s *Session) StartToolLog(turn uint32, ordinal int, call provider.ToolCall, instance string, emitter core.DataEmitter) (*ToolLog, error) {
	if instance == "" || turn == 0 || ordinal <= 0 || call.Name == "" || call.ID == "" {
		return nil, ErrInvalidConfig
	}
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	s.mu.Lock()
	closed := s.deleted || s.state == StateClosed
	s.mu.Unlock()
	if closed {
		return nil, ErrSessionClosed
	}
	dir, err := s.runtimePath(true)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("T%d.%d", turn, ordinal)
	// A tombstone owns the ordinal even after the underlying log has expired.
	// 成功日志释放后保留的状态记录仍拥有原编号。
	hdr, err := s.cap.Header()
	if err != nil {
		return nil, err
	}
	if hdr.LastTurnSeq >= turn {
		return nil, fmt.Errorf("already committed tool index %s", key)
	}
	if _, e := os.Lstat(filepath.Join(dir, key+".json")); !os.IsNotExist(e) {
		if e != nil {
			return nil, e
		}
		return nil, os.ErrExist
	}
	m := runtimeRecord{SID: s.sid, Turn: turn, Number: ordinal, CallID: call.ID, Instance: instance, ToolOutcome: capsule.ToolOutcome{Index: key, Tool: call.Name, Status: "running"}}
	// Exclusive creation protects aborted invocations even before their turn is committed.
	// 整轮未提交时也不能覆盖上次中断的日志。
	f, err := os.OpenFile(filepath.Join(dir, key+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	stream, err := os.OpenFile(filepath.Join(dir, key+".seq"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, err
	}
	if err = privateJSON(filepath.Join(dir, key+".json"), m); err != nil {
		_ = stream.Close()
		_ = f.Close()
		_ = os.Remove(f.Name())
		_ = os.Remove(stream.Name())
		return nil, err
	}
	log := &ToolLog{session: s, meta: m, data: f, streams: stream, bridge: NewStreamBridge(s.sid, s.seq, emitter)}
	if s.runtimeActive == nil {
		s.runtimeActive = make(map[string]*ToolLog)
	}
	s.runtimeActive[key] = log
	return log, nil
}

// ToolEvent carries incremental output to Wails and SSE only.
// ToolEvent 将增量输出仅送入桌面事件通道。
type ToolEvent struct {
	CallID, Name, Index, Status, Stream, Output string
	Chunk                                       uint64
}

// notify sends bounded previews without feeding them to the model transcript.
// notify 发送有界预览，事件不参与模型历史组装。
func (l *ToolLog) notify(stream, status, part string) {
	l.serial++
	_ = l.bridge.EmitEvent(core.KindModelToolProgress, ToolEvent{CallID: l.meta.CallID, Name: l.meta.Tool, Index: l.meta.Index, Status: status, Stream: stream, Output: part, Chunk: l.serial})
}

// WriteChunk durably separates process bytes from progress events, including split UTF-8.
// WriteChunk 顺序写入两个流并保留分块之间未完成的 UTF-8 字符。
func (l *ToolLog) WriteChunk(stream string, p []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return os.ErrClosed
	}
	kind := 0
	if stream == "stderr" {
		kind = 1
	} else if stream != "stdout" {
		return ErrInvalidConfig
	}
	for len(p) > 0 {
		n := min(len(p), 16<<10)
		chunk := p[:n]
		p = p[n:]
		if l.writeErr == nil {
			wrote, err := l.data.Write(chunk)
			l.meta.Size += int64(wrote)
			if err == nil {
				var edge [9]byte
				binary.LittleEndian.PutUint64(edge[:8], uint64(l.meta.Size))
				edge[8] = byte(kind)
				_, err = l.streams.Write(edge[:])
			}
			l.writeErr = err
		}
		buf := append(l.tail[kind], chunk...)
		cut := len(buf)
		for start := max(0, len(buf)-3); start < len(buf); start++ {
			if utf8.RuneStart(buf[start]) && !utf8.FullRune(buf[start:]) {
				cut = start
				break
			}
		}
		if cut > 0 {
			l.notify(stream, "running", strings.ToValidUTF8(string(buf[:cut]), "�"))
		}
		l.tail[kind] = append([]byte(nil), buf[cut:]...)
	}
	return l.writeErr
}

// Finish closes the log before publishing the one model-visible receipt.
// Finish 先关闭运行日志，保留真实退出码，再发布唯一回执。
func (l *ToolLog) Finish(status string, code *int, reason string) (provider.ToolResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return provider.ToolResult{}, os.ErrClosed
	}
	switch status {
	case "ok":
		if code != nil && *code != 0 {
			status = "failed"
		}
	case "failed", "timeout", "cancelled", "unknown", "interrupted":
	default:
		return provider.ToolResult{}, ErrInvalidConfig
	}
	l.closed = true
	for i, v := range l.tail {
		if len(v) > 0 {
			l.notify([]string{"stdout", "stderr"}[i], "running", "�")
		}
	}
	m := &l.meta
	m.Status = status
	if code != nil {
		n := *code
		m.ExitCode = &n
	}
	if status != "ok" {
		m.Summary = capsule.ToolSummary(reason)
	}
	err := errors.Join(l.writeErr, l.data.Sync(), l.streams.Sync(), l.data.Close(), l.streams.Close())
	m.Complete = err == nil && status != "unknown" && status != "interrupted"
	s := l.session
	s.runtimeMu.Lock()
	delete(s.runtimeActive, m.Index)
	path := filepath.Join(filepath.Dir(l.data.Name()), m.Index+".json")
	err = errors.Join(err, privateJSON(path, *m))
	s.runtimeMu.Unlock()
	raw, _ := json.Marshal(m.ToolOutcome)
	state := map[string]string{"ok": "completed", "cancelled": "cancelled"}[status]
	if state == "" {
		state = "failed"
	}
	l.notify("", state, "")
	return provider.ToolResult{CallID: m.CallID, Name: m.Tool, IsError: status != "ok", Output: string(raw)}, err
}

// runtimeMeta validates ownership before opening either sidecar.
// runtimeMeta 只接受当前会话下规范编号及其匹配的执行记录。
func (s *Session) runtimeMeta(dir, key string) (runtimeRecord, error) {
	var m runtimeRecord
	var t uint32
	var n int
	if _, e := fmt.Sscanf(key, "T%d.%d", &t, &n); e != nil || n < 1 || t == 0 || fmt.Sprintf("T%d.%d", t, n) != key {
		return m, ErrInvalidConfig
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return m, e
	}
	defer root.Close()
	f, e := root.Open(key + ".json")
	if e != nil {
		return m, e
	}
	defer f.Close()
	if e = json.NewDecoder(io.LimitReader(f, 65536)).Decode(&m); e != nil {
		return m, e
	}
	if m.SID != s.sid || m.Index != key || m.Instance == "" || m.Number != n || m.Turn != t {
		return m, ErrInvalidConfig
	}
	if entry, e := s.cap.ToolCall(t, n); e == nil && entry.CallID != m.CallID {
		return m, ErrInvalidConfig
	}
	if _, active := s.runtimeActive[key]; active {
		return m, ErrSessionBusy
	}
	return m, nil
}

// ClearRuntimeLogs removes only completed, unleased files of this session.
// ClearRuntimeLogs 仅手动清理本会话已结束且未读写中的运行文件。
func (s *Session) ClearRuntimeLogs(ctx context.Context) error { return s.cleanRuntime(ctx, true) }

// cleanRuntime preserves abnormal logs and active recovery dependencies on automatic cleanup.
// cleanRuntime 在自动回收时保护异常日志和仍可能用于恢复的记录。
func (s *Session) cleanRuntime(ctx context.Context, manual bool) error {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	dir, err := s.runtimePath(false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !manual {
		checkpoint, _ := s.mgr.cfg.Local.SessionCheckpoint(s.sid)
		hot, _ := s.mgr.cfg.Local.SessionHotCache(s.sid)
		for _, p := range []string{checkpoint, hot} {
			if _, e := os.Stat(p); !os.IsNotExist(e) {
				return nil
			}
		}
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, item := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		key := strings.TrimSuffix(item.Name(), ".json")
		m, e := s.runtimeMeta(dir, key)
		if e != nil {
			continue
		}
		if !manual {
			if m.ExitCode == nil || *m.ExitCode != 0 || m.Status != "ok" || !m.Complete {
				continue
			}
			entry, e := s.cap.ToolCall(m.Turn, m.Number)
			if e != nil || entry.CallID != m.CallID || entry.Status != "ok" {
				continue
			}
		}
		for _, ext := range []string{".log", ".seq"} {
			if err := os.Remove(filepath.Join(dir, key+ext)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		if manual {
			m.Status = "cleared"
		} else {
			m.Status = "expired"
		}
		if err := privateJSON(filepath.Join(dir, item.Name()), m); err != nil {
			return err
		}
	}
	return nil
}

// interruptRuntime closes any running writers without converting an interruption into success.
// interruptRuntime 在关闭会话时标明中断，避免误报正常结束。
func (s *Session) interruptRuntime() {
	s.runtimeMu.RLock()
	var logs []*ToolLog
	for _, log := range s.runtimeActive {
		logs = append(logs, log)
	}
	s.runtimeMu.RUnlock()
	for _, l := range logs {
		_, _ = l.Finish("interrupted", nil, "")
	}
}
