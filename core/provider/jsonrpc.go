/*
    WITTYCODE APPLICATION

	Ordered newline-delimited JSON-RPC 2.0 client over stdio pipes

    File    : core/provider/jsonrpc.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:49
	Note	: Shared by core/provider/acp and future MCP clients; guarantees clean shutdown with zero orphan goroutines.
*/

package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// region Constants & Errors ------------------------------------------------

// JSON-RPC protocol version and streaming buffer constants.
// JSON-RPC 2.0 协议版本与行读取缓冲上限常量。
const (
	jsonRPCVersion  = "2.0"
	maxRPCLineBytes = 32 * 1024 * 1024
	rpcBufferSize   = 64 * 1024
)

// ErrRPCClosed indicates the JSON-RPC transport has been closed or lost EOF.
// ErrRPCClosed 表示 JSON-RPC 传输通道已关闭或对端意外断开。
var ErrRPCClosed = errors.New("json-rpc transport closed")

//endregion -----------------------------------------------------------------
// region Function Types ----------------------------------------------------

// RPCHandler handles an incoming server-to-client JSON-RPC request and returns a JSON-serializable result.
// RPCHandler 处理服务端反向发起的 JSON-RPC 请求并返回可序列化结果。
type RPCHandler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// RPCNotifyHandler observes an incoming JSON-RPC notification (no id, no reply).
// RPCNotifyHandler 接收对端推送的单向 JSON-RPC 通知（无 id、无需回复）。
type RPCNotifyHandler func(method string, params json.RawMessage)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// RPCError represents a structured JSON-RPC 2.0 error object.
// RPCError 表示标准的 JSON-RPC 2.0 结构化错误对象。
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// rpcRequestMsg encodes an outgoing JSON-RPC call or notification frame.
// rpcRequestMsg 编码发往对端的 JSON-RPC 请求或通知帧。
type rpcRequestMsg struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// rpcResponseMsg encodes a reply sent back for an incoming reverse JSON-RPC request.
// rpcResponseMsg 编码回传给对端反向请求的 JSON-RPC 响应帧。
type rpcResponseMsg struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      json.RawMessage  `json:"id"`
	Result  *json.RawMessage `json:"result,omitempty"`
	Error   *RPCError        `json:"error,omitempty"`
}

// rpcInboundMsg decodes any incoming JSON-RPC request, notification, or response line.
// rpcInboundMsg 解码对端发来的任意 JSON-RPC 请求、通知或响应行。
type rpcInboundMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *RPCError       `json:"error"`
}

// rpcWaiter delivers one settled response or transport error to a waiting Call goroutine.
// rpcWaiter 将已结算的响应结果或传输错误送达正在等待的 Call 调用方。
type rpcWaiter struct {
	result json.RawMessage
	rpcErr *RPCError
	err    error
}

// RPCClient multiplexes JSON-RPC 2.0 calls, notifications, and reverse requests over stdio.
// RPCClient 在 stdio 管道上复用双向 JSON-RPC 2.0 请求、通知与反向调用。
type RPCClient struct {
	reader   *bufio.Reader
	writer   io.Writer
	closer   io.Closer
	onReq    RPCHandler
	onNotify RPCNotifyHandler

	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan rpcWaiter
	closed  bool
	readErr error

	stopOnce sync.Once
	stopCh   chan struct{}
	reqWG    sync.WaitGroup
	readDone chan struct{}
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewRPCClient starts an ordered JSON-RPC 2.0 client over r and w.
// NewRPCClient 在读写流上启动有序 JSON-RPC 2.0 客户端，退出时必须调用 Close 回收协程。
func NewRPCClient(r io.Reader, w io.Writer, onRequest RPCHandler, onNotify RPCNotifyHandler) *RPCClient {
	closer, _ := r.(io.Closer)

	c := &RPCClient{
		reader:   bufio.NewReaderSize(r, rpcBufferSize),
		writer:   w,
		closer:   closer,
		onReq:    onRequest,
		onNotify: onNotify,
		pending:  make(map[int64]chan rpcWaiter),
		stopCh:   make(chan struct{}),
		readDone: make(chan struct{}),
	}

	// Reader goroutine: exits on r EOF/close and is awaited by Close().
	go c.readLoop()
	return c
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Error formats an RPCError as a standard Go error string.
// Error 将 JSON-RPC 错误码与消息格式化为标准 Go 错误文本。
func (e *RPCError) Error() string {
	return fmt.Sprintf("json-rpc error %d: %s", e.Code, e.Message)
}

// Call sends a JSON-RPC request and blocks until a matching reply arrives, ctx cancels, or the peer disconnects.
// Call 发送一次 JSON-RPC 请求并等待匹配响应、上下文取消或对端断开。
func (c *RPCClient) Call(ctx context.Context, method string, params any, dst any) error {
	ch := make(chan rpcWaiter, 1)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrRPCClosed
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = ch
	c.mu.Unlock()

	msg := rpcRequestMsg{
		JSONRPC: jsonRPCVersion,
		ID:      id,
		Method:  method,
		Params:  params,
	}
	if err := c.writeLine(msg); err != nil {
		c.removePending(id)
		return err
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if res.rpcErr != nil {
			return res.rpcErr
		}
		if dst == nil || len(res.result) == 0 {
			return nil
		}
		if err := json.Unmarshal(res.result, dst); err != nil {
			return fmt.Errorf("decode rpc result for %s: %w", method, err)
		}
		return nil

	case <-ctx.Done():
		c.removePending(id)
		return ctx.Err()
	}
}

// Notify sends a one-way JSON-RPC notification without expecting a reply.
// Notify 发送单向 JSON-RPC 通知，不等待对端回复。
func (c *RPCClient) Notify(method string, params any) error {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return ErrRPCClosed
	}

	msg := rpcRequestMsg{
		JSONRPC: jsonRPCVersion,
		Method:  method,
		Params:  params,
	}
	return c.writeLine(msg)
}

// Done is closed once the reader loop terminates (peer EOF or Close).
// Done 在读取循环结束（对端断开或调用 Close）时被关闭。
func (c *RPCClient) Done() <-chan struct{} {
	return c.readDone
}

// Close cancels in-flight incoming handlers, closes the reader if possible, and waits for cleanup.
// Close 取消所有在途反向请求处理器、关闭底层读流并同步等待所有协程退出。
func (c *RPCClient) Close() error {
	c.failAllPending(ErrRPCClosed)
	c.stopOnce.Do(func() { close(c.stopCh) })

	var closeErr error
	if c.closer != nil {
		closeErr = c.closer.Close()
	}
	<-c.readDone
	c.reqWG.Wait()
	return closeErr
}

// readLoop continuously reads newline-delimited JSON-RPC frames and dispatches them by message kind.
// readLoop 持续读取按行分隔的 JSON-RPC 帧并按请求、通知、响应分类分发。
func (c *RPCClient) readLoop() {
	defer close(c.readDone)

	for {
		line, err := c.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				c.failAllPending(ErrRPCClosed)
				return
			}
			c.failAllPending(err)
			return
		}
		if len(line) == 0 {
			continue
		}

		var msg rpcInboundMsg
		if err := json.Unmarshal(line, &msg); err != nil {
			c.failAllPending(fmt.Errorf("decode json-rpc frame: %w", err))
			return
		}

		hasID := len(bytes.TrimSpace(msg.ID)) > 0 && !bytes.Equal(bytes.TrimSpace(msg.ID), []byte("null"))
		switch {
		case msg.Method != "" && hasID:
			c.dispatchIncomingRequest(msg.ID, msg.Method, msg.Params)
		case msg.Method != "":
			if c.onNotify != nil {
				c.onNotify(msg.Method, msg.Params)
			}
		case hasID:
			c.settlePending(msg.ID, msg.Result, msg.Error)
		}
	}
}

// dispatchIncomingRequest invokes the registered RPCHandler in a tracked goroutine and writes back the JSON-RPC reply.
// dispatchIncomingRequest 在受追踪协程中执行反向请求处理器，并将结果或错误写回对端。
func (c *RPCClient) dispatchIncomingRequest(rawID json.RawMessage, method string, params json.RawMessage) {
	idCopy := append(json.RawMessage(nil), rawID...)
	paramsCopy := append(json.RawMessage(nil), params...)

	c.reqWG.Add(1)
	go func() {
		defer c.reqWG.Done()

		if c.onReq == nil {
			_ = c.writeLine(rpcResponseMsg{
				JSONRPC: jsonRPCVersion,
				ID:      idCopy,
				Error:   &RPCError{Code: -32601, Message: "method not found: " + method},
			})
			return
		}

		reqCtx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			select {
			case <-c.stopCh:
				cancel()
			case <-done:
			}
		}()
		defer func() {
			close(done)
			cancel()
		}()

		result, err := c.onReq(reqCtx, method, paramsCopy)
		if err != nil {
			var rpcErr *RPCError
			if !errors.As(err, &rpcErr) {
				rpcErr = &RPCError{Code: -32000, Message: err.Error()}
			}
			_ = c.writeLine(rpcResponseMsg{
				JSONRPC: jsonRPCVersion,
				ID:      idCopy,
				Error:   rpcErr,
			})
			return
		}

		rawResult := json.RawMessage("null")
		if result != nil {
			if encoded, mErr := json.Marshal(result); mErr == nil {
				rawResult = encoded
			}
		}
		_ = c.writeLine(rpcResponseMsg{
			JSONRPC: jsonRPCVersion,
			ID:      idCopy,
			Result:  &rawResult,
		})
	}()
}

// settlePending delivers an inbound response to the matching pending Call channel.
// settlePending 将收到的响应帧投递给对应 ID 的等待通道。
func (c *RPCClient) settlePending(rawID json.RawMessage, result json.RawMessage, rpcErr *RPCError) {
	var id int64
	if err := json.Unmarshal(rawID, &id); err != nil {
		return
	}

	c.mu.Lock()
	ch, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
	}
	c.mu.Unlock()

	if ok {
		ch <- rpcWaiter{
			result: append(json.RawMessage(nil), result...),
			rpcErr: rpcErr,
		}
	}
}

// removePending unregisters a cancelled outgoing request ID.
// removePending 注销已取消的外发请求 ID。
func (c *RPCClient) removePending(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// failAllPending terminates every pending Call waiter with err when the transport closes.
// failAllPending 在传输关闭时唤醒并报错结束所有在途 Call 等待者。
func (c *RPCClient) failAllPending(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.readErr = err
	waiters := c.pending
	c.pending = make(map[int64]chan rpcWaiter)
	c.mu.Unlock()

	for _, ch := range waiters {
		ch <- rpcWaiter{err: err}
	}
}

// writeLine serializes v as a single UTF-8 JSON line under writeMu.
// writeLine 在写锁保护下将单帧 JSON-RPC 序列化为单行并写入输出流。
func (c *RPCClient) writeLine(v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode json-rpc frame: %w", err)
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err := c.writer.Write(buf.Bytes())
	return err
}

// readLine reads one full newline-delimited JSON line up to maxRPCLineBytes.
// readLine 读取完整的一行 JSON-RPC 字节（上限 maxRPCLineBytes）。
func (c *RPCClient) readLine() ([]byte, error) {
	var line []byte
	for {
		frag, err := c.reader.ReadSlice('\n')
		if len(line)+len(frag) > maxRPCLineBytes {
			return nil, fmt.Errorf("json-rpc line exceeds %d bytes", maxRPCLineBytes)
		}
		line = append(line, frag...)

		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(line) > 0 {
				return bytes.TrimSpace(line), nil
			}
			return nil, err
		}
		return bytes.TrimSpace(line), nil
	}
}

//endregion -----------------------------------------------------------------
