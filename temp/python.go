/*
    WITTYCODE APPLICATION

	Temporary Strangler-Fig desktop stdio bridge and loopback callback host

    File    : temp/python.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 11:36
	Note	: Speaks Electron's 4-byte length-prefixed JSON protocol, dispatches migrated Go handlers, and proxies the rest to Python.
*/

package temp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"wittycode/core/locale"
)

// region Constants & Errors ------------------------------------------------

const (
	// MaxFrameSize matches MAX_FRAME in desktop/ui/service.py and serviceClient.ts (280 MiB).
	MaxFrameSize = 280 * 1024 * 1024
	// MaxCalls matches MAX_CALLS in desktop/ui/service.py and serviceClient.ts.
	MaxCalls = 128
	// MaxSafeInt matches JavaScript Number.MAX_SAFE_INTEGER (2^53 - 1).
	MaxSafeInt int64 = (1 << 53) - 1
	// DefaultShutdownTimeout is the grace period given to Python after closing stdin.
	DefaultShutdownTimeout = 5 * time.Second
)

var (
	// methodPattern enforces the "namespace.action" RPC naming convention used by desktop/ui/service.py.
	methodPattern = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*\.[a-z][a-zA-Z0-9]*$`)

	// ErrInvalidFrame indicates a malformed or out-of-spec desktop wire frame.
	ErrInvalidFrame = errors.New("invalid desktop frame")
	// ErrBridgeClosed indicates an operation was attempted after bridge teardown.
	ErrBridgeClosed = errors.New("desktop bridge closed")
	// ErrTooManyCalls matches the localized overload message returned by desktop/ui/service.py.
	// ErrTooManyCalls 表示桌面端后台并发请求超限，通过 core/locale 路由到桌面词表渲染。
	ErrTooManyCalls = locale.NewError(locale.SurfaceDesktop, "bridge.too_many_calls")
	// ErrPythonDropped indicates the Python sidecar closed stdout before Electron closed stdin.
	ErrPythonDropped = errors.New("python sidecar disconnected unexpectedly")
)

//endregion -----------------------------------------------------------------
// region Function Types ----------------------------------------------------

// CallHandler serves one migrated desktop RPC method natively in Go instead of forwarding to Python.
type CallHandler func(ctx context.Context, params json.RawMessage) (any, error)

// EventObserver passively observes domain events emitted by the Python sidecar before forwarding.
type EventObserver func(name string, payload json.RawMessage)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// replyFrame encodes a response to an Electron "call" frame.
type replyFrame struct {
	Kind    string `json:"kind"`
	ID      int64  `json:"id"`
	OK      bool   `json:"ok"`
	Payload any    `json:"payload"`
}

// eventFrame encodes an asynchronous domain event pushed to the Electron renderer.
type eventFrame struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Payload any    `json:"payload"`
}

// hostNotifyFrame encodes a one-way native host action sent to Electron.
type hostNotifyFrame struct {
	Kind   string `json:"kind"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

// hostCallFrame encodes a request expecting a correlated hostReply from Electron.
type hostCallFrame struct {
	Kind   string `json:"kind"`
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

// hostReplyFrame encodes a correlated reply forwarded back to the Python sidecar.
type hostReplyFrame struct {
	Kind    string          `json:"kind"`
	ID      int64           `json:"id"`
	OK      bool            `json:"ok"`
	Payload json.RawMessage `json:"payload"`
}

// syncFrameWriter serializes frame writes so concurrent goroutines never interleave bytes.
type syncFrameWriter struct {
	mu     sync.Mutex
	w      io.Writer
	closed bool
}

// hostReplyResult carries Electron's settled hostReply to an in-flight Go AskHost caller.
type hostReplyResult struct {
	ok      bool
	payload json.RawMessage
	errText string
}

// hostWaiter tracks whether a pending Electron hostCall originated from Python or Go.
type hostWaiter struct {
	isPython bool
	pyID     int64
	goCh     chan hostReplyResult
}

// callbackServer owns the ephemeral 127.0.0.1 HTTP server and its serve goroutine lifecycle.
type callbackServer struct {
	listener net.Listener
	server   *http.Server
	baseURL  string
	token    string
	done     chan struct{}
}

// Bridge sits between Electron's binary stdio pipe and the temporary Python sidecar.
// Migrated capabilities register Go handlers via HandleCall and HandleCallback;
// everything else passes transparently to the Python sidecar.
type Bridge struct {
	cfg    Config
	locale *locale.Router

	mu             sync.RWMutex
	callHandlers   map[string]CallHandler
	eventObservers []EventObserver
	callbackMux    *http.ServeMux

	stateMu     sync.Mutex
	electronOut *syncFrameWriter
	pythonIn    *syncFrameWriter
	bridgeURL   string
	bridgeToken string
	nextHostID  int64
	pendingHost map[int64]hostWaiter
	closed      bool
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewBridge creates a Bridge ready for registering migrated Go handlers before Serve is called.
// NewBridge 创建临时桌面桥接实例并挂载多语言路由器，供 Serve 前注册原生 Go RPC 处理器。
func NewBridge(cfg Config) *Bridge {
	router := cfg.Locale
	if router == nil {
		router = locale.MustNewRouter(ResolveLanguage(cfg.SettingsPath))
	}
	b := &Bridge{
		cfg:          cfg,
		locale:       router,
		callHandlers: make(map[string]CallHandler),
		callbackMux:  http.NewServeMux(),
		pendingHost:  make(map[int64]hostWaiter),
	}
	b.callbackMux.HandleFunc("GET /health", handleCallbackHealth)
	return b
}

// Locale returns the active multi-surface localization router owned by this Bridge.
// Locale 返回当前 Bridge 持有的多端本地化路由器实例。
func (b *Bridge) Locale() *locale.Router {
	return b.locale
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// HandleCall registers a Go handler for one desktop RPC method (e.g. "providers.list").
// Registered methods execute in Go instead of being forwarded to the Python sidecar.
func (b *Bridge) HandleCall(method string, fn CallHandler) {
	if !methodPattern.MatchString(method) {
		panic("temp: invalid desktop method name: " + method)
	}
	b.mu.Lock()
	b.callHandlers[method] = fn
	b.mu.Unlock()
}

// ObserveEvent registers a passive listener invoked whenever Python emits a desktop event.
func (b *Bridge) ObserveEvent(fn EventObserver) {
	b.mu.Lock()
	b.eventObservers = append(b.eventObservers, fn)
	b.mu.Unlock()
}

// HandleCallback registers a loopback HTTP callback route for the Python sidecar.
// Every route is automatically guarded by the per-process Bearer token.
func (b *Bridge) HandleCallback(pattern string, h http.Handler) {
	b.callbackMux.Handle(pattern, h)
}

// CallbackURL returns the loopback HTTP base URL once Serve has bound its listener.
func (b *Bridge) CallbackURL() string {
	b.stateMu.Lock()
	defer b.stateMu.Unlock()
	return b.bridgeURL
}

// CallbackToken returns the per-process Bearer token once Serve has initialized it.
func (b *Bridge) CallbackToken() string {
	b.stateMu.Lock()
	defer b.stateMu.Unlock()
	return b.bridgeToken
}

// Emit pushes an asynchronous domain event from Go directly to the Electron renderer.
func (b *Bridge) Emit(name string, payload any) error {
	b.stateMu.Lock()
	out := b.electronOut
	closed := b.closed
	b.stateMu.Unlock()

	if closed || out == nil {
		return ErrBridgeClosed
	}

	frame := eventFrame{
		Kind:    "event",
		Name:    name,
		Payload: payload,
	}
	return out.writeJSON(frame)
}

// NotifyHost sends a one-way native host action from Go to Electron.
func (b *Bridge) NotifyHost(method string, params any) error {
	b.stateMu.Lock()
	out := b.electronOut
	closed := b.closed
	b.stateMu.Unlock()

	if closed || out == nil {
		return ErrBridgeClosed
	}
	if params == nil {
		params = struct{}{}
	}

	frame := hostNotifyFrame{
		Kind:   "hostNotify",
		Method: method,
		Params: params,
	}
	return out.writeJSON(frame)
}

// AskHost issues a native hostCall from Go to Electron using the shared monotonic ID sequence
// so concurrent Go and Python host calls never collide on Electron's hostSequence check.
func (b *Bridge) AskHost(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = struct{}{}
	}
	ch := make(chan hostReplyResult, 1)

	b.stateMu.Lock()
	if b.closed || b.electronOut == nil {
		b.stateMu.Unlock()
		return nil, ErrBridgeClosed
	}
	if len(b.pendingHost) >= MaxCalls {
		b.stateMu.Unlock()
		return nil, ErrTooManyCalls
	}
	b.nextHostID++
	id := b.nextHostID
	b.pendingHost[id] = hostWaiter{isPython: false, goCh: ch}
	out := b.electronOut
	b.stateMu.Unlock()

	frame := hostCallFrame{
		Kind:   "hostCall",
		ID:     id,
		Method: method,
		Params: params,
	}
	if err := out.writeJSON(frame); err != nil {
		b.removeHostWaiter(id)
		return nil, err
	}

	select {
	case res, ok := <-ch:
		if !ok {
			return nil, ErrBridgeClosed
		}
		if !res.ok {
			return nil, errors.New(res.errText)
		}
		return res.payload, nil
	case <-ctx.Done():
		b.removeHostWaiter(id)
		return nil, ctx.Err()
	}
}

// Serve starts the loopback callback server and Python sidecar, then proxies frames
// between Electron and the backend until clean EOF, context cancellation, or fatal error.
func (b *Bridge) Serve(ctx context.Context, electronIn io.Reader, electronOut io.Writer) error {
	cb, err := b.startCallbackServer()
	if err != nil {
		return err
	}
	defer cb.close()

	proc, err := StartPythonProcess(ctx, b.cfg, cb.baseURL, cb.token)
	if err != nil {
		return err
	}
	defer func() {
		_ = proc.Close(DefaultShutdownTimeout)
	}()

	closePython := func() error {
		return proc.Close(DefaultShutdownTimeout)
	}
	return b.serveWithPipes(ctx, electronIn, electronOut, proc.Stdout(), proc.Stdin(), closePython)
}

// serveWithPipes runs the full-duplex frame loops against explicit sidecar streams.
func (b *Bridge) serveWithPipes(
	ctx context.Context,
	electronIn io.Reader,
	electronOut io.Writer,
	pythonOut io.Reader,
	pythonIn io.WriteCloser,
	closePython func() error,
) error {
	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()

	eOut := &syncFrameWriter{w: electronOut}
	pIn := &syncFrameWriter{w: pythonIn}

	b.stateMu.Lock()
	b.electronOut = eOut
	b.pythonIn = pIn
	b.closed = false
	b.stateMu.Unlock()
	defer b.failAllHostWaiters()

	// Python reader goroutine: stops when pythonOut reaches EOF (guaranteed by closePython).
	pyDone := make(chan error, 1)
	go func() {
		pyDone <- b.pumpPythonToElectron(pythonOut, eOut)
	}()

	// Electron reader goroutine: stops when electronIn reaches EOF or invalid frame.
	elDone := make(chan error, 1)
	go func() {
		elDone <- b.pumpElectronToBackend(serveCtx, electronIn, eOut, pIn)
	}()

	shutdownSidecar := func() {
		cancelServe()
		if closePython != nil {
			_ = closePython()
			return
		}
		if pythonIn != nil {
			_ = pythonIn.Close()
		}
	}

	select {
	case elErr := <-elDone:
		shutdownSidecar()
		<-pyDone
		if elErr != nil && !errors.Is(elErr, io.EOF) {
			return elErr
		}
		return nil

	case pyErr := <-pyDone:
		shutdownSidecar()
		if pyErr != nil && !errors.Is(pyErr, io.EOF) {
			return pyErr
		}
		return ErrPythonDropped

	case <-ctx.Done():
		shutdownSidecar()
		<-pyDone
		return ctx.Err()
	}
}

func (b *Bridge) startCallbackServer() (*callbackServer, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, fmt.Errorf("generate bridge token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback bridge: %w", err)
	}
	baseURL := "http://" + ln.Addr().String()

	expectedAuth := []byte("Bearer " + token)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if len(got) != len(expectedAuth) || subtle.ConstantTimeCompare(got, expectedAuth) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		b.callbackMux.ServeHTTP(w, r)
	})

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	b.stateMu.Lock()
	b.bridgeURL = baseURL
	b.bridgeToken = token
	b.stateMu.Unlock()

	cb := &callbackServer{
		listener: ln,
		server:   server,
		baseURL:  baseURL,
		token:    token,
		done:     make(chan struct{}),
	}

	// Callback HTTP goroutine: stops when cb.close() invokes server.Shutdown.
	go func() {
		defer close(cb.done)
		_ = server.Serve(ln)
	}()

	return cb, nil
}

func (b *Bridge) pumpElectronToBackend(
	ctx context.Context,
	in io.Reader,
	eOut *syncFrameWriter,
	pIn *syncFrameWriter,
) error {
	callCtx, cancelCalls := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancelCalls()
		wg.Wait()
	}()

	sem := make(chan struct{}, MaxCalls)
	var lastID int64

	for {
		raw, err := ReadFrame(in)
		if err != nil {
			return err
		}

		obj, err := decodeObject(raw)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidFrame, err)
		}

		kind, _ := decodeString(obj["kind"])
		switch kind {
		case "hostReply":
			if err := b.handleHostReply(obj, pIn); err != nil {
				return err
			}

		case "call":
			id, method, params, err := validateCallFrame(obj, lastID)
			if err != nil {
				return err
			}
			lastID = id

			if err := b.dispatchCall(callCtx, id, method, params, raw, sem, &wg, eOut, pIn); err != nil {
				return err
			}

		default:
			return fmt.Errorf("%w: unexpected client frame kind %q", ErrInvalidFrame, kind)
		}
	}
}

func (b *Bridge) dispatchCall(
	ctx context.Context,
	id int64,
	method string,
	params json.RawMessage,
	raw []byte,
	sem chan struct{},
	wg *sync.WaitGroup,
	eOut *syncFrameWriter,
	pIn *syncFrameWriter,
) error {
	b.mu.RLock()
	handler := b.callHandlers[method]
	b.mu.RUnlock()

	if handler == nil {
		return pIn.writeRaw(raw)
	}

	select {
	case sem <- struct{}{}:
		wg.Add(1)
		// Call worker goroutine: cancelled by callCtx and awaited by wg.Wait on exit.
		go func() {
			defer func() {
				<-sem
				wg.Done()
			}()
			b.executeGoCall(ctx, id, handler, params, eOut)
		}()
		return nil
	default:
		overload := replyFrame{
			Kind:    "reply",
			ID:      id,
			OK:      false,
			Payload: b.locale.FormatError(ErrTooManyCalls),
		}
		return eOut.writeJSON(overload)
	}
}

func (b *Bridge) executeGoCall(
	ctx context.Context,
	id int64,
	handler CallHandler,
	params json.RawMessage,
	eOut *syncFrameWriter,
) {
	result, err := handler(ctx, params)
	if err != nil {
		reply := replyFrame{
			Kind:    "reply",
			ID:      id,
			OK:      false,
			Payload: b.locale.FormatError(err),
		}
		_ = eOut.writeJSON(reply)
		return
	}

	reply := replyFrame{
		Kind:    "reply",
		ID:      id,
		OK:      true,
		Payload: result,
	}
	_ = eOut.writeJSON(reply)
}

func (b *Bridge) pumpPythonToElectron(pyOut io.Reader, eOut *syncFrameWriter) error {
	for {
		raw, err := ReadFrame(pyOut)
		if err != nil {
			return err
		}

		obj, err := decodeObject(raw)
		if err != nil {
			return fmt.Errorf("%w: python frame: %w", ErrInvalidFrame, err)
		}

		kind, _ := decodeString(obj["kind"])
		switch kind {
		case "reply", "hostNotify":
			if err := eOut.writeRaw(raw); err != nil {
				return err
			}

		case "event":
			b.notifyObservers(obj)
			if err := eOut.writeRaw(raw); err != nil {
				return err
			}

		case "hostCall":
			if err := b.forwardPythonHostCall(obj, eOut); err != nil {
				return err
			}

		default:
			return fmt.Errorf("%w: unexpected python frame kind %q", ErrInvalidFrame, kind)
		}
	}
}

func (b *Bridge) notifyObservers(obj map[string]json.RawMessage) {
	name, ok := decodeString(obj["name"])
	if !ok {
		return
	}

	b.mu.RLock()
	observers := append([]EventObserver(nil), b.eventObservers...)
	b.mu.RUnlock()

	for _, observer := range observers {
		observer(name, obj["payload"])
	}
}

func (b *Bridge) forwardPythonHostCall(obj map[string]json.RawMessage, eOut *syncFrameWriter) error {
	pyID, err := decodeSafeInt(obj["id"])
	if err != nil || pyID <= 0 {
		return fmt.Errorf("%w: invalid python hostCall id", ErrInvalidFrame)
	}
	method, ok := decodeString(obj["method"])
	if !ok || method == "" {
		return fmt.Errorf("%w: invalid python hostCall method", ErrInvalidFrame)
	}

	params := obj["params"]
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}

	b.stateMu.Lock()
	if b.closed {
		b.stateMu.Unlock()
		return ErrBridgeClosed
	}
	b.nextHostID++
	electronID := b.nextHostID
	b.pendingHost[electronID] = hostWaiter{isPython: true, pyID: pyID}
	b.stateMu.Unlock()

	frame := hostCallFrame{
		Kind:   "hostCall",
		ID:     electronID,
		Method: method,
		Params: params,
	}
	if err := eOut.writeJSON(frame); err != nil {
		b.removeHostWaiter(electronID)
		return err
	}
	return nil
}

func (b *Bridge) handleHostReply(obj map[string]json.RawMessage, pIn *syncFrameWriter) error {
	if len(obj) != 4 {
		return fmt.Errorf("%w: hostReply keys", ErrInvalidFrame)
	}

	rawID, hasID := obj["id"]
	rawOK, hasOK := obj["ok"]
	rawPayload, hasPayload := obj["payload"]
	if !hasID || !hasOK || !hasPayload {
		return fmt.Errorf("%w: hostReply missing fields", ErrInvalidFrame)
	}

	id, err := decodeSafeInt(rawID)
	if err != nil {
		return fmt.Errorf("%w: hostReply id", ErrInvalidFrame)
	}

	var okVal bool
	if err := json.Unmarshal(rawOK, &okVal); err != nil {
		return fmt.Errorf("%w: hostReply ok", ErrInvalidFrame)
	}

	var errText string
	if !okVal {
		var okStr bool
		errText, okStr = decodeString(rawPayload)
		if !okStr {
			return fmt.Errorf("%w: hostReply failure payload must be string", ErrInvalidFrame)
		}
	}

	b.stateMu.Lock()
	waiter, exists := b.pendingHost[id]
	if exists {
		delete(b.pendingHost, id)
	}
	b.stateMu.Unlock()

	if !exists {
		return fmt.Errorf("%w: unknown hostReply id %d", ErrInvalidFrame, id)
	}

	if waiter.isPython {
		frame := hostReplyFrame{
			Kind:    "hostReply",
			ID:      waiter.pyID,
			OK:      okVal,
			Payload: rawPayload,
		}
		return pIn.writeJSON(frame)
	}

	waiter.goCh <- hostReplyResult{
		ok:      okVal,
		payload: append(json.RawMessage(nil), rawPayload...),
		errText: errText,
	}
	return nil
}

func (b *Bridge) removeHostWaiter(id int64) {
	b.stateMu.Lock()
	delete(b.pendingHost, id)
	b.stateMu.Unlock()
}

func (b *Bridge) failAllHostWaiters() {
	b.stateMu.Lock()
	b.closed = true
	waiters := b.pendingHost
	b.pendingHost = make(map[int64]hostWaiter)
	if b.electronOut != nil {
		b.electronOut.close()
	}
	if b.pythonIn != nil {
		b.pythonIn.close()
	}
	b.stateMu.Unlock()

	for _, w := range waiters {
		if !w.isPython && w.goCh != nil {
			close(w.goCh)
		}
	}
}

func (c *callbackServer) close() {
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.server.Shutdown(shutCtx)
	_ = c.listener.Close()
	<-c.done
}

func (w *syncFrameWriter) writeRaw(payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrBridgeClosed
	}
	return WriteFrame(w.w, payload)
}

func (w *syncFrameWriter) writeJSON(v any) error {
	data, err := marshalFrame(v)
	if err != nil {
		return err
	}
	return w.writeRaw(data)
}

func (w *syncFrameWriter) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// ReadFrame reads one 4-byte Big-Endian length-prefixed UTF-8 JSON object frame.
// A clean EOF on the frame boundary returns (nil, io.EOF).
func ReadFrame(r io.Reader) ([]byte, error) {
	var header [4]byte
	n, err := io.ReadFull(r, header[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return nil, io.EOF
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}

	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > MaxFrameSize {
		return nil, fmt.Errorf("%w: size %d out of bounds", ErrInvalidFrame, size)
	}

	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// WriteFrame writes one 4-byte Big-Endian length-prefixed UTF-8 JSON frame to w.
func WriteFrame(w io.Writer, payload []byte) error {
	if len(payload) == 0 || len(payload) > MaxFrameSize {
		return fmt.Errorf("%w: size %d out of bounds", ErrInvalidFrame, len(payload))
	}

	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}

	_, err := w.Write(payload)
	return err
}

func handleCallbackHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true,"runtime":"wittycode-go"}`))
}

func marshalFrame(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func validateCallFrame(obj map[string]json.RawMessage, lastID int64) (int64, string, json.RawMessage, error) {
	if len(obj) != 4 {
		return 0, "", nil, fmt.Errorf("%w: call frame must have exact 4 keys", ErrInvalidFrame)
	}

	rawID, hasID := obj["id"]
	rawMethod, hasMethod := obj["method"]
	rawParams, hasParams := obj["params"]
	if !hasID || !hasMethod || !hasParams {
		return 0, "", nil, fmt.Errorf("%w: call frame missing keys", ErrInvalidFrame)
	}

	id, err := decodeSafeInt(rawID)
	if err != nil || id <= lastID || id > MaxSafeInt {
		return 0, "", nil, fmt.Errorf("%w: non-monotonic or invalid call id", ErrInvalidFrame)
	}

	method, ok := decodeString(rawMethod)
	if !ok || !methodPattern.MatchString(method) {
		return 0, "", nil, fmt.Errorf("%w: invalid method %q", ErrInvalidFrame, method)
	}

	trimmed := bytes.TrimSpace(rawParams)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return 0, "", nil, fmt.Errorf("%w: call params must be a JSON object", ErrInvalidFrame)
	}
	return id, method, trimmed, nil
}

func decodeObject(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("expected JSON object")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func decodeString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func decodeSafeInt(raw json.RawMessage) (int64, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || strings.ContainsAny(s, ".eE\" ") {
		return 0, errors.New("not an integer")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, err
	}
	if n < 0 || n > MaxSafeInt {
		return 0, errors.New("integer out of safe range")
	}
	return n, nil
}

//endregion -----------------------------------------------------------------
