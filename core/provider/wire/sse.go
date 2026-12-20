/*
    WITTYCODE APPLICATION

	Streaming Server-Sent Events (SSE) frame reader for HTTP wire codecs

    File    : core/provider/wire/sse.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:40
	Note	: Uses bufio.Reader instead of bufio.Scanner so large encrypted reasoning or tool frames never fail the 64 KiB token limit.
*/

package wire

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// region Constants & Errors ------------------------------------------------

// SSE reader line length and initial buffer sizing constants.
// SSE 读取器的单行最大字节上限（16 MiB）与初始缓冲大小常量。
const (
	// MaxSSELineBytes caps a single SSE line to guard against corrupt infinite streams (16 MiB).
	// MaxSSELineBytes 限制单条 SSE 行的最大字节数，防止异常无限流耗尽内存。
	MaxSSELineBytes = 16 * 1024 * 1024
	sseBufferSize   = 32 * 1024
)

// ErrSSEIdleTimeout indicates no bytes arrived before the configured streaming idle deadline.
// ErrSSEIdleTimeout 表示流式读取在设定的空闲超时窗口内未收到任何新字节。
var ErrSSEIdleTimeout = errors.New("sse stream idle timeout")

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// SSEFrame represents one complete Server-Sent Event delimited by a blank line.
// SSEFrame 表示由空行分隔的一帧完整 Server-Sent Event 数据。
type SSEFrame struct {
	Event string
	ID    string
	Data  []byte
}

// SSEReader reads SSE frames incrementally while respecting context cancellation and idle timeouts.
// SSEReader 增量读取 SSE 帧，同时感知上下文取消与单帧空闲超时。
type SSEReader struct {
	reader      *bufio.Reader
	closer      io.Closer
	idleTimeout time.Duration
	eof         bool

	mu       sync.Mutex
	timedOut bool
	closed   bool
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewSSEReader wraps r as a streaming SSE frame reader.
// NewSSEReader 将输入流封装为 SSE 帧读取器（当 r 实现 io.Closer 时支持空闲超时自动中断）。
func NewSSEReader(r io.Reader, idleTimeout time.Duration) *SSEReader {
	closer, _ := r.(io.Closer)
	return &SSEReader{
		reader:      bufio.NewReaderSize(r, sseBufferSize),
		closer:      closer,
		idleTimeout: idleTimeout,
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Close marks the reader closed and closes the underlying stream if it implements io.Closer.
// Close 标记读取器已关闭，并在底层流支持 io.Closer 时将其关闭。
func (r *SSEReader) Close() error {
	r.mu.Lock()
	r.closed = true
	closer := r.closer
	r.mu.Unlock()

	if closer != nil {
		return closer.Close()
	}
	return nil
}

// Next returns the next non-empty SSEFrame, or io.EOF once the stream ends cleanly.
// Next 读取并返回下一帧非空 SSE 数据；流正常结束时返回 io.EOF。
func (r *SSEReader) Next(ctx context.Context) (SSEFrame, error) {
	if r.eof {
		return SSEFrame{}, io.EOF
	}
	if err := ctx.Err(); err != nil {
		return SSEFrame{}, err
	}

	stopWatch, resetWatch := r.armWatchdog(ctx)
	defer stopWatch()

	var eventName string
	var eventID string
	var dataBuf bytes.Buffer
	hasData := false

	for {
		line, err := r.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				r.eof = true
				if hasData {
					return SSEFrame{Event: eventName, ID: eventID, Data: bytes.Clone(dataBuf.Bytes())}, nil
				}
				return SSEFrame{}, io.EOF
			}
			return SSEFrame{}, r.classifyReadErr(ctx, err)
		}
		// Any received line (including ": keep-alive" comment heartbeats) proves stream liveness and resets idle timeout.
		resetWatch()

		if len(line) == 0 {
			if hasData {
				return SSEFrame{Event: eventName, ID: eventID, Data: bytes.Clone(dataBuf.Bytes())}, nil
			}
			eventName = ""
			eventID = ""
			continue
		}

		if line[0] == ':' {
			continue
		}

		field, value := splitSSEField(line)
		switch field {
		case "event":
			eventName = value
		case "id":
			eventID = value
		case "data":
			if dataBuf.Len()+len(value)+1 > MaxSSELineBytes*4 {
				return SSEFrame{}, fmt.Errorf("sse frame exceeds %d bytes", MaxSSELineBytes*4)
			}
			if hasData {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(value)
			hasData = true
		}
	}
}

// readLine reads one full CRLF/LF terminated line up to MaxSSELineBytes without bufio.Scanner limits.
// readLine 读取一整行 SSE 文本（上限 MaxSSELineBytes），突破 bufio.Scanner 的 64 KiB 限制。
func (r *SSEReader) readLine() ([]byte, error) {
	var line []byte
	for {
		frag, err := r.reader.ReadSlice('\n')
		if len(line)+len(frag) > MaxSSELineBytes {
			return nil, fmt.Errorf("sse line exceeds %d bytes", MaxSSELineBytes)
		}
		line = append(line, frag...)

		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(line) > 0 {
				return trimCRLF(line), nil
			}
			return nil, err
		}
		return trimCRLF(line), nil
	}
}

// armWatchdog closes the underlying io.Closer if ctx cancels or idleTimeout fires during Next.
// Returns stop and reset callbacks so incoming comment heartbeats extend idleTimeout cleanly.
// armWatchdog 在 Next 阻塞读取期间监控取消与空闲超时，返回停止与心跳续期回调。
func (r *SSEReader) armWatchdog(ctx context.Context) (func(), func()) {
	if r.closer == nil || (r.idleTimeout <= 0 && ctx.Done() == nil) {
		return func() {}, func() {}
	}

	done := make(chan struct{})
	exited := make(chan struct{})
	resetCh := make(chan struct{}, 1)

	var timer *time.Timer
	var timerCh <-chan time.Time
	if r.idleTimeout > 0 {
		timer = time.NewTimer(r.idleTimeout)
		timerCh = timer.C
	}

	// Watchdog goroutine: always stops and closes exited when stop() is called via defer.
	go func() {
		defer close(exited)
		for {
			select {
			case <-done:
				return
			case <-resetCh:
				if timer != nil {
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(r.idleTimeout)
				}
			case <-ctx.Done():
				_ = r.Close()
				return
			case <-timerCh:
				r.mu.Lock()
				r.timedOut = true
				r.mu.Unlock()
				_ = r.Close()
				return
			}
		}
	}()

	stop := func() {
		close(done)
		if timer != nil {
			timer.Stop()
		}
		<-exited
	}
	reset := func() {
		if r.idleTimeout <= 0 {
			return
		}
		select {
		case resetCh <- struct{}{}:
		default:
		}
	}
	return stop, reset
}

// classifyReadErr maps a low-level pipe/socket read error to idle timeout or context cancellation when applicable.
// classifyReadErr 将底层读错误优先归类为空闲超时或上下文取消错误。
func (r *SSEReader) classifyReadErr(ctx context.Context, err error) error {
	r.mu.Lock()
	timedOut := r.timedOut
	r.mu.Unlock()

	if timedOut {
		return ErrSSEIdleTimeout
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// trimCRLF strips trailing LF and optional CR characters from an SSE line.
// trimCRLF 去除 SSE 行尾的 LF 及可选 CR 换行符。
func trimCRLF(b []byte) []byte {
	b = bytes.TrimSuffix(b, []byte("\n"))
	b = bytes.TrimSuffix(b, []byte("\r"))
	return b
}

// splitSSEField parses one "field: value" SSE line according to the WHATWG spec.
// splitSSEField 按 WHATWG 规范将单行 SSE 拆分为字段名与值（剥离冒号后的单个前导空格）。
func splitSSEField(line []byte) (string, string) {
	colon := bytes.IndexByte(line, ':')
	if colon < 0 {
		return string(line), ""
	}
	field := string(line[:colon])
	val := string(line[colon+1:])
	val = strings.TrimPrefix(val, " ")
	return field, val
}

//endregion -----------------------------------------------------------------
