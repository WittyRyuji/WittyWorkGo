// P4.4 regression tests keep paid requests behind a separate explicit invocation.
// P4.4 回归测试默认离线，仅通过独立显式入口进行付费实测。
package tests

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/drive"
	"wittycode/core/filesystem"
	"wittycode/core/harness"
	"wittycode/core/provider"
	"wittycode/core/provider/wire"
	"wittycode/core/router"
	"wittycode/core/session"
	"wittycode/core/tool"
)

// p44Backend injects the same streaming entry for synthetic and gated upstream tests.
// p44Backend 为模拟和显式实网验证注入同一个流式接口。
type p44Backend func(context.Context, provider.Request, provider.EmitFunc) error

// Models avoids unrelated discovery and account access.
// Models 避免额外的模型发现与账号访问。
func (p44Backend) Models(context.Context) ([]provider.ModelInfo, error) { return nil, nil }

// Stream delegates one physical request.
// Stream 委托一次实际请求。
func (b p44Backend) Stream(ctx context.Context, r provider.Request, emit provider.EmitFunc) error {
	return b(ctx, r, emit)
}

// p44Probe cannot access anything except the isolated fixture.
// p44Probe 的访问范围仅限临时夹具。
type p44Probe struct{ called *atomic.Int32 }

// Access declares a stable read, never an executable command.
// Access 声明受控只读操作，禁止执行命令。
func (p44Probe) Access() []tool.Access {
	return []tool.Access{{Mode: tool.AccessRead, Scope: tool.ScopeFile, Paths: []string{"fixture"}}}
}

// Run returns a constant result and counts concrete executions.
// Run 返回固定结果并统计实际执行次数。
func (p p44Probe) Run(ctx context.Context, env tool.Env) (tool.Result, error) {
	p.called.Add(1)
	zero := 0
	return tool.Result{ExitCode: &zero, Evidence: tool.ExecutionEvidence{Complete: true, Quiescent: true}}, env.WriteChunk("stdout", []byte("ok"))
}

// p44Fixture assembles a real host and a single test-only declaration.
// p44Fixture 装配真实宿主及唯一测试声明。
func p44Fixture(t *testing.T, backend p44Backend) (*session.Session, session.SendRequest, *atomic.Int32) {
	t.Helper()
	local, e := core.NewDataLocal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	if e = os.WriteFile(filepath.Join(root, "fixture"), []byte("ok"), 0600); e != nil {
		t.Fatal(e)
	}
	count := new(atomic.Int32)
	sw := provider.NewSwitcher()
	sw.RegisterStream("u1", backend)
	runner := harness.Runner{Parse: func(c provider.ToolCall) (tool.Invocation, error) {
		if c.Name != "p44_probe" {
			return nil, errors.New("unknown")
		}
		return p44Probe{count}, nil
	}, Check: func(ctx context.Context, c provider.ToolCall, a []tool.Access) error { return ctx.Err() }}
	m, e := session.NewManager(session.ManagerConfig{Runner: runner, Local: local, Switcher: sw})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = m.Close() })
	s, e := m.Create(t.Context(), session.CreateOptions{ModelID: "u1:test", ContextWindow: 32000})
	if e != nil {
		t.Fatal(e)
	}
	request := session.SendRequest{Text: "Call p44_probe exactly once with no arguments. If tools are disabled or you have the result, reply OK in plain text.", WorkingDir: root, MaxSteps: 1, Tools: []provider.ToolDecl{{Name: "p44_probe", Description: "Return a constant verification result", Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}}}
	return s, request, count
}

// liveMeter reserves a conservative ceiling on disk before every admission.
// liveMeter 在每次实测前持久预留保守上界，进程重启不能重置。
type liveMeter struct {
	Tokens, Reserved uint64
	Records          []liveResult
}

// liveResult contains only model identity, status and accounting.
// liveResult 仅保存模型名、状态和用量字段。
type liveResult struct {
	Model, Mode                          string
	Input, Output, Cached, Calls, Status int
	Unknown                              bool
}

// liveTransport blocks redirects and accidental credential forwarding to another origin.
// liveTransport 拒绝重定向以及跨来源凭据转发。
type liveTransport struct {
	host string
	sent atomic.Bool
}

// RoundTrip permits one authorized HTTPS POST per charged attempt.
// RoundTrip 每个已计费尝试只允许一次授权的加密请求。
func (t *liveTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "POST" || r.URL.Scheme != "https" || r.URL.Host != t.host || !t.sent.CompareAndSwap(false, true) {
		return nil, errors.New("unapproved endpoint")
	}
	return http.DefaultTransport.RoundTrip(r)
}

// TestP44LiveU1 sends only the synthetic tool declaration and its constant result.
// TestP44LiveU1 只发送合成工具声明和固定测试结果。
func TestP44LiveU1(t *testing.T) {
	if os.Getenv("WITTYCODE_OFFLINE") == "1" || os.Getenv("WITTY_P44_LIVE") != "u1" {
		t.Skip("offline")
	}
	dir := filepath.Join(os.TempDir(), "witty-p44-acceptance")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	lock := filepath.Join(dir, "in-use")
	if e := os.Mkdir(lock, 0700); e != nil {
		t.Fatal("live suite already locked")
	}
	defer os.Remove(lock)
	path := filepath.Join(dir, "usage.json")
	var budget liveMeter
	if b, e := os.ReadFile(path); e == nil {
		if json.Unmarshal(b, &budget) != nil {
			t.Fatal("invalid budget")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	save := func() error {
		b, e := json.Marshal(budget)
		if e != nil {
			return e
		}
		return filesystem.Replace(path, b)
	}
	const ceiling = 100000000
	const reservation = 2500000
	for _, name := range []string{"openai", "deepseek", "gemini"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			opts := wire.Options{ProviderName: name, MaxOutput: 1024, Headers: make(http.Header)}
			var host string
			stream := wire.StreamResponses
			switch name {
			case "openai":
				key := p44Key(t, "openai")
				if key == "" {
					t.Fatal("missing OAI credential")
				}
				host = "api.openai.com"
				opts.BaseURL = "https://" + host + "/v1"
				opts.NativeModel = "gpt-4.1-mini"
				opts.Headers.Set("Authorization", "Bearer "+key)
			case "deepseek":
				key := os.Getenv("DEEPSEEK_API_KEY")
				if key == "" {
					t.Fatal("missing DS credential")
				}
				host = "api.deepseek.com"
				opts.BaseURL = "https://" + host
				opts.NativeModel = "deepseek-flash"
				opts.Headers.Set("Authorization", "Bearer "+key)
				stream = wire.StreamChat
			case "gemini":
				key := p44Key(t, "gemini")
				host = "generativelanguage.googleapis.com"
				opts.BaseURL = wire.DefaultGeminiBaseURL
				// The configured credential was verified with the Developer API catalog.
				// 已通过开发者接口的模型目录核实该凭据的实际路由。
				opts.NativeModel = "gemini-3.1-flash-lite"
				opts.Headers.Set("x-goog-api-key", key)
				stream = wire.StreamGemini
			}
			sent := 0
			send := func(ctx context.Context, r provider.Request, emit provider.EmitFunc) error {
				if sent >= 3 || budget.Tokens > ceiling-reservation || budget.Reserved > ceiling-reservation-budget.Tokens {
					return errors.New("budget exhausted")
				}
				raw, e := json.Marshal(r)
				if e != nil || len(raw) > 16384 {
					return errors.New("unexpected input size")
				}
				row := liveResult{Model: opts.NativeModel, Mode: "auto", Unknown: true}
				if r.Shape.ToolChoice == provider.ToolChoiceNone {
					row.Mode = "none"
				}
				budget.Reserved += reservation
				if e = save(); e != nil {
					return e
				}
				sent++
				cli := provider.NewHTTPClient(provider.HTTPConfig{Transport: &liveTransport{host: host}})
				e = stream(ctx, cli, opts, r, func(d provider.ModelData) error {
					if d.Kind == provider.DataToolCallDone {
						row.Calls++
					}
					if d.Usage != nil {
						row.Input = d.Usage.InputTokens
						row.Output = d.Usage.OutputTokens
						row.Cached = d.Usage.CachedTokens
						row.Unknown = row.Input <= 0 || row.Output < 0
					}
					return emit(d)
				})
				var pe *provider.Error
				if e == nil {
					row.Status = 200
				} else if errors.As(e, &pe) {
					row.Status = pe.StatusCode
				}
				if !row.Unknown && row.Input <= reservation && row.Output <= reservation-row.Input {
					budget.Reserved -= reservation
					budget.Tokens += uint64(row.Input + row.Output)
				} else {
					row.Unknown = true
				}
				budget.Records = append(budget.Records, row)
				if err := save(); err != nil {
					return err
				}
				t.Logf("model=%s mode=%s HTTP=%d calls=%d input=%d output=%d cached=%d unknown=%t", row.Model, row.Mode, row.Status, row.Calls, row.Input, row.Output, row.Cached, row.Unknown)
				if e != nil || row.Unknown {
					return fmt.Errorf("upstream not verified, status %d", row.Status)
				}
				if row.Mode == "none" && row.Calls != 0 || row.Mode == "auto" && row.Calls != 1 {
					return errors.New("unexpected tool count")
				}
				return nil
			}
			s, r, n := p44Fixture(t, send)
			probe := provider.Request{Tools: r.Tools, Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: r.Text}}}}, Shape: provider.Shape{ToolChoice: provider.ToolChoiceNone}}
			if e := send(ctx, probe, func(provider.ModelData) error { return nil }); e != nil {
				t.Fatal(e)
			}
			if e := s.Send(ctx, r, nil); e != nil {
				t.Fatalf("loop failed: %T", e)
			}
			if sent != 3 || n.Load() != 1 {
				t.Fatal("missing real soft stop", sent, n.Load())
			}
		})
	}
	t.Logf("confirmed=%d reserved=%d", budget.Tokens, budget.Reserved)
}

// p44Key reads exactly one labelled value, never the whole document as a credential.
// p44Key 仅读取一个匹配标签，拒绝把整份配置当成凭据。
func p44Key(t *testing.T, name string) string {
	t.Helper()
	b, e := os.ReadFile(`D:\key.txt`)
	if e != nil {
		t.Fatal("missing test credentials")
	}
	key := ""
	for _, line := range strings.Split(string(b), "\n") {
		label, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		field := strings.NewReplacer("_", "", " ", "", "-", "").Replace(strings.ToLower(label))
		field = strings.TrimSuffix(strings.TrimSuffix(field, "key"), "api")
		if !ok || field != name && !(field == "oai" && name == "openai") {
			continue
		}
		value := strings.Trim(strings.TrimSpace(v), "\\\"'")
		if key != "" || len(value) < 20 || strings.ContainsAny(value, " \r\n\t") {
			t.Fatal("invalid test credential entry")
		}
		key = value
	}
	if key == "" {
		t.Fatal("required test credential not found")
	}
	return key
}

// p44Text generates a complete native response with a duplicate cumulative snapshot.
// p44Text 生成附带重复累计用量快照的完整原生响应。
func p44Text(emit provider.EmitFunc, text string) error {
	for _, d := range []provider.ModelData{{Kind: provider.DataStarted}, {Kind: provider.DataTextDelta, Text: text}, {Kind: provider.DataUsage, Usage: &provider.Usage{InputTokens: 32, OutputTokens: 5, CachedTokens: 20}}, {Kind: provider.DataUsage, Usage: &provider.Usage{InputTokens: 32, OutputTokens: 5, CachedTokens: 20}}, {Kind: provider.DataFinished}} {
		if e := emit(d); e != nil {
			return e
		}
	}
	return nil
}

// p44Call emits a complete synthetic call using a deterministic upstream identity.
// p44Call 使用确定性上游身份发送一次完整合成调用。
func p44Call(emit provider.EmitFunc, i int) error {
	return emit(provider.ModelData{Kind: provider.DataToolCallDone, ToolCall: &provider.ToolCall{ID: fmt.Sprintf("fixture-%d", i), Name: "p44_probe", Arguments: fmt.Sprintf(`{"n":%d}`, i)}})
}

// TestP44SteerAndRetry separates directed guidance, FIFO handoff, and failure retries.
// TestP44SteerAndRetry 区分定向引导、独立任务交接和请求失败重试。
func TestP44SteerAndRetry(t *testing.T) {
	var n int
	var current *session.Session
	s, r, _ := p44Fixture(t, func(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
		n++
		switch n {
		case 1:
			return &provider.Error{Kind: provider.ErrRateLimit, Retryable: true}
		case 2:
			if current.State() != session.StateRunning {
				t.Fatal("lost slot")
			}
			actor := current.Actor()
			for i, id := range []string{"old", string(actor.TurnID), string(actor.TurnID)} {
				_, ok, e := current.Admit(ctx, &session.SendRequest{Intent: session.GuideTurn, TargetTurn: core.TurnID(id), Text: fmt.Sprintf("guide%d", i), ClientMessageID: fmt.Sprint(i)}, false)
				if ok != (i != 0) || (e != nil) != (i == 0) {
					t.Fatal(i, ok, e)
				}
			}
		case 3:
			b, _ := json.Marshal(req.Messages)
			u := string(b)
			if !strings.Contains(u, "guide1") || strings.Index(u, "guide1") >= strings.Index(u, "guide2") {
				t.Fatal(u)
			}
		}
		return p44Text(emit, "response")
	})
	current = s
	r.RetryLimit = 1
	r.RetryInterval = time.Millisecond
	r.MaxSteps = 5
	if e := s.Send(t.Context(), r, nil); e != nil {
		t.Fatal(e)
	}
	h, _ := s.Header()
	if n != 3 || h.TurnCount != 1 || s.Usage().TotalInput != 64 || s.Usage().TotalOutput != 10 || s.Usage().Missing != 1 {
		t.Fatal(n, h.TurnCount, s.Usage())
	}
	if e := s.Send(t.Context(), r, nil); e != nil {
		t.Fatal(e)
	}
	h, _ = s.Header()
	if n != 4 || h.TurnCount != 2 {
		t.Fatal(n, h.TurnCount)
	}
}

// TestP44Recovery verifies that a failed second model call cannot re-execute the first tool.
// TestP44Recovery 验证第二次推理失败后不可重新执行已完成的首步工具。
func TestP44Recovery(t *testing.T) {
	var step int
	s, r, called := p44Fixture(t, func(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
		step++
		switch step {
		case 1:
			return p44Call(emit, 1)
		case 2:
			return &provider.Error{Kind: provider.ErrNetwork, Retryable: true}
		}
		return p44Text(emit, "recovered")
	})
	r.MaxSteps = 5
	if e := s.Send(t.Context(), r, nil); e == nil {
		t.Fatal("missing failure")
	}
	p := s.PendingTurn()
	if p == nil || p.ContinueID == "" {
		t.Fatal(p)
	}
	if e := s.Retry(t.Context(), session.RetryOptions{PendingTurnID: p.PendingTurnID}, nil); !errors.Is(e, session.ErrNoPendingTurn) {
		t.Fatal(e)
	}
	if e := s.Continue(t.Context(), p.ContinueID, nil); e != nil {
		t.Fatal(e)
	}
	if e := s.Continue(t.Context(), p.ContinueID, nil); !errors.Is(e, session.ErrNoPendingTurn) {
		t.Fatal(e)
	}
	if called.Load() != 1 || step != 3 {
		t.Fatal(called.Load(), step)
	}
	turns, e := s.Capsule().ExportTurnsUpTo(0)
	if e != nil || len(turns) != 1 || len(turns[0].Messages) != 4 {
		t.Fatal(e, len(turns))
	}
}

// TestP44SharedRoot reopens a mixed root with colliding turn numbers after losing its index.
// TestP44SharedRoot 删除可重建索引后重开混合根，验证同轮号不会串会话。
func TestP44SharedRoot(t *testing.T) {
	ctx := t.Context()
	local, _ := core.NewDataLocal(t.TempDir())
	sw := provider.NewSwitcher()
	sw.RegisterStream("p", p44Backend(func(ctx context.Context, r provider.Request, emit provider.EmitFunc) error {
		return p44Text(emit, "回答 "+r.SessionID)
	}))
	cfg := session.ManagerConfig{Local: local, Switcher: sw, Runner: harness.NewRunner()}
	m, e := session.NewManager(cfg)
	if e != nil {
		t.Fatal(e)
	}
	root, e := m.Create(ctx, session.CreateOptions{ModelID: "p:test", ContextWindow: 32000})
	if e != nil {
		t.Fatal(e)
	}
	child, e := m.CreateChild(ctx, root.ID(), session.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []*session.Session{root, child, child, root} {
		if e = s.Send(ctx, session.SendRequest{Text: "private " + string(s.ID())}, nil); e != nil {
			t.Fatal(e)
		}
	}
	if e = m.Delete(ctx, root.ID()); !errors.Is(e, session.ErrSessionBusy) {
		t.Fatal("parent deletion", e)
	}
	if root.Capsule().SyncReady() {
		t.Fatal("cross-SID shard eligible for raw sync")
	}
	original := root.ID()
	if e = root.Close(); e != nil {
		t.Fatal(e)
	}
	root, e = m.Open(ctx, original)
	if e != nil {
		t.Fatal(e)
	}
	u, e := root.TreeUsage()
	if e != nil || u.TotalInput != 128 || u.SubInput != 64 {
		t.Fatal(u, e)
	}
	dir, _ := local.AgentDir(root.ID(), child.ID())
	for _, name := range []string{"current_sse_ui.jsonl", "session_self.db", "context.0000.jsonl"} {
		if _, e := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(e) {
			t.Fatal(name, e)
		}
	}
	if e = m.Close(); e != nil {
		t.Fatal(e)
	}
	db, _ := local.SessionSelfDB(root.ID())
	if e = os.Remove(db); e != nil {
		t.Fatal(e)
	}
	m, e = session.NewManager(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	for _, id := range []core.SessionID{root.ID(), child.ID()} {
		s, e := m.Open(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		history, e := s.Capsule().ExportTurnsUpTo(0)
		if e != nil || len(history) != 2 {
			t.Fatal(id, len(history), e)
		}
		for _, turn := range history {
			if turn.Messages[0].Parts[0].Text != "private "+string(id) {
				t.Fatal("cross-SID")
			}
		}
	}
	win, e := m.ChildWindow(ctx, root.ID(), child.ID())
	if e != nil || len(win.Turns) != 2 {
		t.Fatal(len(win.Turns), e)
	}
	if _, e = m.ChildWindow(ctx, child.ID(), root.ID()); e == nil {
		t.Fatal("unauthorized")
	}
	if e = m.Delete(ctx, child.ID()); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Open(ctx, child.ID()); e == nil {
		t.Fatal("deleted child reopened")
	}
	if s, e := m.Open(ctx, root.ID()); e != nil || s.Usage().TotalInput != 64 {
		t.Fatal(e)
	}
}

// TestP44RetryLimits exercises explicit zero, attempts, output, and cancellation of a retry timer.
// TestP44RetryLimits 验证关闭重试、有限重试、已有内容和取消等待。
func TestP44RetryLimits(t *testing.T) {
	for _, tc := range []struct {
		limit           int
		content, cancel bool
		want            int
	}{{0, false, false, 1}, {2, false, false, 3}, {2, true, false, 1}, {2, false, true, 1}} {
		calls := 0
		s, r, _ := p44Fixture(t, func(ctx context.Context, r provider.Request, f provider.EmitFunc) error {
			calls++
			if tc.content {
				_ = f(provider.ModelData{Kind: provider.DataTextDelta, Text: "partial"})
			}
			return &provider.Error{Kind: provider.ErrNetwork, Retryable: true}
		})
		ctx, cancel := context.WithCancel(t.Context())
		r.RetryLimit = tc.limit
		r.RetryInterval = time.Millisecond
		if tc.cancel {
			r.RetryInterval = time.Hour
		}
		emit := core.DataEmitterFunc(func(_ context.Context, v core.DataWitty) error {
			if tc.cancel && v.Kind == core.KindHarnessRetry {
				cancel()
			}
			return nil
		})
		err := s.Send(ctx, r, emit)
		cancel()
		if err == nil || calls != tc.want {
			t.Fatal(tc, calls, err)
		}
	}
}

// TestP44WireControl verifies late provider overrides cannot re-enable final tools.
// TestP44WireControl 验证最终禁用策略不受用户附加参数覆盖。
func TestP44WireControl(t *testing.T) {
	r := provider.Request{Shape: provider.Shape{ToolChoice: provider.ToolChoiceNone}, Tools: []provider.ToolDecl{{Name: "probe", Parameters: json.RawMessage(`{"type":"object"}`)}}}
	opts := wire.Options{ExtraArgs: json.RawMessage(`{"tool_choice":"auto","toolConfig":{"functionCallingConfig":{"mode":"ANY"}}}`)}
	for i, encode := range []func(wire.Options, provider.Request) ([]byte, error){wire.EncodeChatRequest, wire.EncodeResponsesRequest, wire.EncodeGeminiRequest} {
		b, e := encode(opts, r)
		if e != nil {
			t.Fatal(e)
		}
		var v struct {
			Choice string `json:"tool_choice"`
			Config struct {
				Calls struct {
					Mode string `json:"mode"`
				} `json:"functionCallingConfig"`
			} `json:"toolConfig"`
		}
		if e = json.Unmarshal(b, &v); e != nil || i < 2 && v.Choice != "none" || i == 2 && v.Config.Calls.Mode != "NONE" {
			t.Fatal(i, string(b), e)
		}
	}
}

// TestP44Stress measures isolated local execution without invoking any paid provider.
// TestP44Stress 在隔离目录测量本地执行，不触发任何付费请求。
func TestP44Stress(t *testing.T) {
	if os.Getenv("WITTY_P44_STRESS") != "1" {
		t.Skip("explicit capacity run")
	}
	ctx := t.Context()
	local, _ := core.NewDataLocal(t.TempDir())
	sw := provider.NewSwitcher()
	sw.RegisterStream("p", p44Backend(func(ctx context.Context, r provider.Request, e provider.EmitFunc) error {
		return p44Text(e, "fixture "+r.SessionID)
	}))
	m, err := session.NewManager(session.ManagerConfig{Local: local, Switcher: sw, Runner: harness.NewRunner()})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	root, err := m.Create(ctx, session.CreateOptions{ModelID: "p:local", ContextWindow: 128000})
	if err != nil {
		t.Fatal(err)
	}
	sessions := []*session.Session{root}
	for i := 1; i < 32; i++ {
		s, e := m.CreateChild(ctx, root.ID(), session.CreateOptions{})
		if e != nil {
			t.Fatal(e)
		}
		sessions = append(sessions, s)
	}
	done := make(chan error, len(sessions))
	start := make(chan struct{})
	for _, s := range sessions {
		go func() { <-start; done <- s.Send(ctx, session.SendRequest{Text: "read stable version"}, nil) }()
	}
	close(start)
	for range sessions {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	u, e := root.TreeUsage()
	if e != nil || u.TotalInput != 32*32 {
		t.Fatal(u, e)
	}
	t.Logf("32 active SIDs, input=%d bytes=%+v", u.TotalInput, m.Pool().Stats())
	index := 0
	for _, size := range []int{5, 64, 256} {
		for _, code := range []int{0, 2} {
			index++
			log, e := root.BeginToolLog(2, index, provider.ToolCall{ID: fmt.Sprint(index), Name: "fixture"}, nil)
			if e != nil {
				t.Fatal(e)
			}
			buf := []byte(strings.Repeat("local only text\n", 65536))
			for range size {
				if e := log.WriteChunk("stdout", buf); e != nil {
					t.Fatal(e)
				}
			}
			status := "ok"
			if code != 0 {
				status = "failed"
			}
			receipt, e := log.Finish(status, &code, "exit")
			if e != nil || len(receipt.Output) > 1024 {
				t.Fatal(e)
			}
			dir, _ := local.SessionRuntime(root.ID())
			file, e := os.Stat(filepath.Join(dir, fmt.Sprintf("T2.%d.log", index)))
			if e != nil || file.Size() != int64(size)<<20 {
				t.Fatal(e)
			}
		}
	}
	buckets := map[string]int64{}
	e = filepath.WalkDir(local.Root(), func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		k := "metadata"
		n := d.Name()
		switch {
		case strings.HasSuffix(n, ".log"):
			k = "logs"
		case strings.HasSuffix(n, ".seq"):
			k = "boundaries"
		case strings.Contains(n, ".db"):
			k = "sqlite+wal"
		case strings.HasPrefix(n, "context."):
			k = "history"
		case strings.HasPrefix(n, "current_"):
			k = n
		}
		buckets[k] += i.Size()
		return nil
	})
	if e != nil || buckets["logs"] != 650<<20 || buckets["history"] > 1<<20 {
		t.Fatal(e, buckets)
	}
	t.Logf("physical file lengths %v", buckets)
	var step int
	s, r, n := p44Fixture(t, func(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
		step++
		if step <= 499 {
			return p44Call(emit, step)
		}
		return p44Text(emit, "done")
	})
	r.MaxSteps = 500
	r.Summarizer = capsule.SummarizerFunc(func(context.Context, capsule.SummarizeRequest) (string, error) {
		return "fixture progress summary", nil
	})
	if err := s.Send(ctx, r, nil); err != nil {
		t.Fatal(step, err)
	}
	h, err := s.Header()
	if err != nil || h.TurnCount != 1 || step != 500 || n.Load() != 499 {
		t.Fatal(h.TurnCount, step, n.Load(), err)
	}
	t.Logf("logical steps=%d paired tools=%d peak accounted bytes=%d", step, n.Load(), s.Pool().Stats().Peak)
}

// crashRunner deliberately exits only the isolated helper process at a chosen boundary.
// crashRunner 仅在隔离测试进程内于指定确认边界立即退出。
type crashRunner string

// Run skips deferred cleanup to model an abrupt software exit.
// Run 跳过延迟清理，模拟软件异常退出。
func (stage crashRunner) Run(ctx context.Context, r *session.TurnRun) error {
	if stage == "input" {
		os.Exit(92)
	}
	if e := r.BeginStep(ctx); e != nil {
		return e
	}
	if stage == "begin" {
		os.Exit(92)
	}
	if stage == "chunk" {
		f := capsule.Frame{Kind: capsule.StepChunk, TurnID: r.Actor.TurnID, Step: 1, Epoch: 1, Block: 1}
		if e := f.EncodeBlock([]byte("incomplete")); e != nil {
			return e
		}
		if _, e := r.Host.Capsule().AppendFrame(ctx, r.Turn, f); e != nil {
			return e
		}
		os.Exit(92)
	}
	r.Complete = stage == "answer" || stage == "committed"
	if e := r.Record(ctx, []provider.Message{{Role: provider.RoleAssistant, Parts: []provider.Part{{Kind: provider.PartText, Text: "saved step"}}}}); e != nil {
		return e
	}
	if stage == "committed" {
		_, _, e := r.Host.Capsule().AppendTurn(ctx, capsule.TurnRecord{TurnSeq: r.Turn, ModelID: r.Request.ModelID, Status: "done", Messages: r.History, Commit: &capsule.Frame{Version: 2, Kind: capsule.TurnEnd, TurnID: r.Actor.TurnID, Epoch: 1, References: r.Refs}})
		if e != nil {
			return e
		}
	}
	os.Exit(92)
	return nil
}

// TestP44Crash reopens the last confirmed prefix at five distinct write boundaries.
// TestP44Crash 在五个写入边界检查进程重启后的最后确认前缀。
func TestP44Crash(t *testing.T) {
	if child := os.Getenv("P44_CRASH_DIR"); child != "" {
		local, e := core.NewDataLocal(child)
		if e != nil {
			t.Fatal(e)
		}
		sw := provider.NewSwitcher()
		sw.RegisterStream("p", p44Backend(func(context.Context, provider.Request, provider.EmitFunc) error {
			return errors.New("unexpected inference")
		}))
		m, e := session.NewManager(session.ManagerConfig{Local: local, Runner: crashRunner(os.Getenv("P44_CRASH_STAGE")), Switcher: sw})
		if e != nil {
			t.Fatal(e)
		}
		s, e := m.Create(t.Context(), session.CreateOptions{ModelID: "p:local", ContextWindow: 32000})
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(child, "fixture.sid"), []byte(s.ID()), 0600); e != nil {
			t.Fatal(e)
		}
		t.Fatal(s.Send(t.Context(), session.SendRequest{Text: "original"}, nil))
		return
	}
	for _, stage := range []string{"input", "begin", "chunk", "step", "answer", "committed"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			local, _ := core.NewDataLocal(dir)
			proc := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestP44Crash$")
			proc.Env = append(os.Environ(), "P44_CRASH_DIR="+dir, "P44_CRASH_STAGE="+stage)
			out, e := proc.CombinedOutput()
			if e == nil || proc.ProcessState.ExitCode() != 92 {
				t.Fatal(e, string(out))
			}
			b, e := os.ReadFile(filepath.Join(dir, "fixture.sid"))
			if e != nil {
				t.Fatal(e)
			}
			sid, _ := core.SessionIDParse(string(b))
			calls := 0
			sw := provider.NewSwitcher()
			sw.RegisterStream("p", p44Backend(func(ctx context.Context, r provider.Request, emit provider.EmitFunc) error {
				calls++
				return p44Text(emit, "continued")
			}))
			m, e := session.NewManager(session.ManagerConfig{Local: local, Runner: harness.NewRunner(), Switcher: sw})
			if e != nil {
				t.Fatal(e)
			}
			defer m.Close()
			s, e := m.Open(t.Context(), sid)
			if e != nil {
				t.Fatal(e)
			}
			p := s.PendingTurn()
			switch stage {
			case "committed":
				if p != nil {
					t.Fatal("duplicate pending")
				}
			case "input":
				if p == nil || p.ContinueID != "" {
					t.Fatal(p)
				}
				return
			case "begin", "chunk":
				if p == nil || !p.NeedsReview || p.ContinueID != "" {
					t.Fatal(p)
				}
				return
			default:
				if p == nil || p.ContinueID == "" {
					t.Fatal("missing recovery")
				}
				if e = s.Continue(t.Context(), p.ContinueID, nil); e != nil {
					t.Fatal(e)
				}
			}
			turns, e := s.Capsule().ExportTurnsUpTo(0)
			if e != nil || len(turns) != 1 || turns[0].Messages[1].Parts[0].Text != "saved step" || (calls == 1) != (stage == "step") {
				t.Fatal(calls, e, len(turns))
			}
		})
	}
}

// TestP44CrossShard verifies independent codecs and reconstruction after losing the pointer database.
// TestP44CrossShard 验证独立块编码与丢失指针数据库后的跨卷恢复。
func TestP44CrossShard(t *testing.T) {
	local, _ := core.NewDataLocal(t.TempDir())
	sid, _ := core.NewSessionID()
	cfg := capsule.Config{Local: local, SessionID: sid}
	c, e := capsule.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	a := make([]byte, 10<<20)
	if _, e = rand.Read(a); e != nil {
		t.Fatal(e)
	}
	for i := range a {
		a[i] = 'a' + a[i]%26
	}
	copy(a[20:], "overlap")
	copy(a[(4<<20)-4:], "boundary")
	msgs := []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Kind: provider.PartText, Text: string(a)}}}}
	raw, e := json.Marshal(msgs)
	if e != nil {
		t.Fatal(e)
	}
	var refs []uint64
	for i := 0; i < len(raw); i += 4 << 20 {
		f := capsule.Frame{TurnID: "large", Epoch: 1, Block: uint64(len(refs) + 1)}
		if err := f.EncodeBlock(raw[i:min(len(raw), i+(4<<20))]); err != nil {
			t.Fatal(err)
		}
		n, e := c.AppendFrame(t.Context(), 1, f)
		if e != nil {
			t.Fatal(e)
		}
		duplicate, e := c.AppendFrame(t.Context(), 1, f)
		if e != nil || duplicate != n {
			t.Fatal(duplicate, e)
		}
		refs = append(refs, n)
	}
	n, e := c.AppendFrame(t.Context(), 1, capsule.Frame{Kind: capsule.TurnBegin, Epoch: 1, TurnID: "large", References: refs})
	if e != nil {
		t.Fatal(e)
	}
	turn := capsule.TurnRecord{TurnSeq: 1, Messages: msgs, Commit: &capsule.Frame{Version: 2, Kind: capsule.TurnEnd, Epoch: 1, TurnID: "large", References: []uint64{n}}}
	if _, _, e = c.AppendTurn(t.Context(), turn); e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.AppendTurn(t.Context(), turn); e == nil {
		t.Fatal("duplicate published")
	}
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
	path, _ := local.SessionContextShard(sid, 1)
	if _, e = os.Stat(path); e != nil {
		t.Fatal(e)
	}
	db, _ := local.SessionSelfDB(sid)
	if e = os.Remove(db); e != nil {
		t.Fatal(e)
	}
	c, e = capsule.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	hit, e := c.SearchHistory(t.Context(), capsule.HistoryQuery{Query: "boundary"})
	if e != nil || len(hit.Excerpts) != 1 {
		t.Fatal("missing cross-block hit", len(hit.Excerpts), e)
	}
	all, e := c.ExportTurnsUpTo(0)
	if e != nil || len(all) != 1 || all[0].Messages[0].Parts[0].Text != string(a) {
		t.Fatal(len(all), e)
	}
}

// NewStore binds the real storage ports for exactly one admitted turn.
// NewStore 对当前获准回合绑定独立存储端口。
func (crashRunner) NewStore(r *session.TurnRun) session.StepStore {
	return router.NewStorage(r.Turn, r.Host.Capsule(), r.Host.Pool())
}

// cachedRead opts a local read into the exact-range cache without running any shell.
// cachedRead 在不运行命令的前提下允许复用精确范围。
type cachedRead struct{ p44Probe }

// ReadRange declares a known encoding, tool version, environment and scope.
// ReadRange 固定编码、工具版本、环境与权限范围。
func (cachedRead) ReadRange() (string, drive.ToolFingerprint) {
	return "fixture", drive.ToolFingerprint{Tool: "read", Version: "test1", Length: 64, Encoding: "utf-8", Scope: "shared fixture"}
}

// TestP44LocalReuse distinguishes hot local content from what a model has actually seen.
// TestP44LocalReuse 验证本地命中和模型已见正文是两个独立判断。
func TestP44LocalReuse(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	local, _ := core.NewDataLocal(t.TempDir())
	file := filepath.Join(root, "fixture")
	if e := os.WriteFile(file, []byte("version1"), 0600); e != nil {
		t.Fatal(e)
	}
	sw := provider.NewSwitcher()
	visible := map[string]int{}
	hits := 0
	sw.RegisterStream("p", p44Backend(func(ctx context.Context, r provider.Request, emit provider.EmitFunc) error {
		if r.Shape.ToolChoice == provider.ToolChoiceNone {
			var receipt struct{ Index, Content, SourceIndex string }
			last := r.Messages[len(r.Messages)-1]
			if len(last.Parts) == 0 || last.Parts[0].ToolResult == nil {
				t.Fatal("missing receipt")
			}
			if e := json.Unmarshal([]byte(last.Parts[0].ToolResult.Output), &receipt); e != nil {
				t.Fatal(e)
			}
			visible[r.SessionID]++
			switch visible[r.SessionID] {
			case 1:
				if receipt.Content != "version1" || receipt.SourceIndex != "" {
					t.Fatal("cold model", receipt)
				}
			case 2:
				if receipt.SourceIndex != "T1.1" || receipt.Content != "" || receipt.Index != "T2.1" {
					t.Fatal("visible result", receipt)
				}
			case 3:
				if receipt.Content != "version2" || receipt.SourceIndex != "" {
					t.Fatal("stale hit", receipt)
				}
			}
			return p44Text(emit, "received")
		}
		return emit(provider.ModelData{Kind: provider.DataToolCallDone, ToolCall: &provider.ToolCall{ID: rand.Text(), Name: "read", Arguments: "{}"}})
	}))
	runner := harness.Runner{Parse: func(c provider.ToolCall) (tool.Invocation, error) {
		return cachedRead{p44Probe{new(atomic.Int32)}}, nil
	}, Check: func(ctx context.Context, c provider.ToolCall, a []tool.Access) error { return ctx.Err() }}
	manager, e := session.NewManager(session.ManagerConfig{Runner: runner, Local: local, Switcher: sw})
	if e != nil {
		t.Fatal(e)
	}
	defer manager.Close()
	emit := core.DataEmitterFunc(func(_ context.Context, v core.DataWitty) error {
		if v.Kind == core.KindDriveReused {
			hits++
		}
		return nil
	})
	a, e := manager.Create(ctx, session.CreateOptions{ModelID: "p:local", ContextWindow: 128000})
	if e != nil {
		t.Fatal(e)
	}
	b, e := manager.Create(ctx, session.CreateOptions{ModelID: "p:local", ContextWindow: 128000})
	if e != nil {
		t.Fatal(e)
	}
	for i, s := range []*session.Session{a, b, b, b} {
		if i == 3 {
			if e := os.WriteFile(file, []byte("version2"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		if e := s.Send(ctx, session.SendRequest{Text: "read", MaxSteps: 1, WorkingDir: root, Tools: []provider.ToolDecl{{Name: "read"}}}, emit); e != nil {
			t.Fatal(e)
		}
	}
	if hits != 2 {
		t.Fatal("expected two local hits", hits)
	}
}

// TestP44IndependentReview releases temporary state and transfers a single final result.
// TestP44IndependentReview 验证隔离临时状态回收且只接收一次最终结果。
func TestP44IndependentReview(t *testing.T) {
	var s *session.Session
	var before uint64
	n := 0
	host, request, _ := p44Fixture(t, func(ctx context.Context, r provider.Request, emit provider.EmitFunc) error {
		n++
		if n == 1 {
			run := &session.TurnRun{Host: s, Actor: s.Actor()}
			before = s.Pool().Stats().Used
			buf, e := run.NewReviewBuffer([]byte("PRIVATE_REVIEW_BODY"))
			if e != nil {
				t.Fatal(e)
			}
			if e = buf.Submit(ctx, s, "FINAL_REPORT"); e != nil {
				t.Fatal(e)
			}
			if e = buf.Submit(ctx, s, "duplicate"); e == nil {
				t.Fatal("duplicate review")
			}
			buf.Close()
			if s.Pool().Stats().Used != before {
				t.Fatal("lease leak")
			}
		} else {
			b, _ := json.Marshal(r.Messages)
			if strings.Contains(string(b), "PRIVATE_REVIEW_BODY") || !strings.Contains(string(b), "FINAL_REPORT") {
				t.Fatal("review isolation")
			}
		}
		return p44Text(emit, "ok")
	})
	s = host
	request.MaxSteps = 3
	if e := s.Send(t.Context(), request, nil); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	ids, e := s.Capsule().ChildIDs()
	if e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
}

// TestP44StreamingPressure holds real SSE decoders at a shared boundary before Done.
// TestP44StreamingPressure 让真实 SSE 解码器在结束帧前同时停留，测量活跃正文驻留。
func TestP44StreamingPressure(t *testing.T) {
	if os.Getenv("WITTY_P44_STREAM_PRESSURE") != "1" {
		t.Skip("explicit offline streaming pressure run")
	}
	for _, tc := range []struct{ sessions, frames int }{{8, 1312}, {32, 1056}} {
		t.Run(fmt.Sprintf("sid%d", tc.sessions), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			const width = 8192
			const reasonFrames = 256
			input := []string{strings.Repeat("r", width), strings.Repeat("b", width)}
			lines := [2]string{
				fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"%s\"}}]}\n\n", input[0]),
				fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":\"%s\"}}]}\n\n", input[1]),
			}
			expected := sha256.New()
			for i := 0; i < tc.frames; i++ {
				if i < reasonFrames {
					io.WriteString(expected, input[0])
				} else {
					io.WriteString(expected, input[1])
				}
			}
			digest := fmt.Sprintf("%x", expected.Sum(nil))
			atEnd := make(chan struct{}, tc.sessions)
			resume := make(chan struct{})
			sw := provider.NewSwitcher()
			sw.RegisterStream("p", p44Backend(func(ctx context.Context, r provider.Request, emit provider.EmitFunc) error {
				frames := make([]io.Reader, 0, tc.frames+1)
				for i := 0; i < tc.frames; i++ {
					idx := 1
					if i < reasonFrames {
						idx = 0
					}
					frames = append(frames, strings.NewReader(lines[idx]))
				}
				frames = append(frames, strings.NewReader("data: [DONE]\n\n"))
				reader := wire.NewSSEReader(io.MultiReader(frames...), 0)
				defer reader.Close()
				count := 0
				return wire.DecodeChatSSE(ctx, reader, "local", "fixture", func(d provider.ModelData) error {
					if e := emit(d); e != nil {
						return e
					}
					if d.Kind == provider.DataReasonDelta || d.Kind == provider.DataTextDelta {
						count++
						if count == tc.frames {
							atEnd <- struct{}{}
							select {
							case <-resume:
							case <-ctx.Done():
								return ctx.Err()
							}
						}
					}
					return nil
				})
			}))
			local, e := core.NewDataLocal(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			m, e := session.NewManager(session.ManagerConfig{Local: local, Switcher: sw, Runner: harness.NewRunner()})
			if e != nil {
				t.Fatal(e)
			}
			defer m.Close()
			root, e := m.Create(ctx, session.CreateOptions{ModelID: "p:local", ContextWindow: 1048576})
			if e != nil {
				t.Fatal(e)
			}
			sessions := []*session.Session{root}
			for len(sessions) < tc.sessions {
				child, e := m.CreateChild(ctx, root.ID(), session.CreateOptions{})
				if e != nil {
					t.Fatal(e)
				}
				sessions = append(sessions, child)
			}
			snapshot := func() runtime.MemStats {
				// This isolated measurement normalizes test garbage only. No production GC policy changes.
				// 仅在独立测量中清理测试垃圾，不改变产品的运行时策略。
				runtime.GC()
				var stats runtime.MemStats
				runtime.ReadMemStats(&stats)
				return stats
			}
			before := snapshot()
			start := make(chan struct{})
			failed := make(chan error, tc.sessions)
			var wg sync.WaitGroup
			var echoed atomic.Uint64
			for _, s := range sessions {
				wg.Go(func() {
					<-start
					sum := sha256.New()
					var endCount, deltaCount int
					err := s.Send(ctx, session.SendRequest{Text: "stream", ClientMessageID: string(s.ID())}, core.DataEmitterFunc(func(_ context.Context, v core.DataWitty) error {
						data, ok := v.Payload.(provider.ModelData)
						if !ok {
							return nil
						}
						switch data.Kind {
						case provider.DataTextDelta, provider.DataReasonDelta:
							io.WriteString(sum, data.Text)
							deltaCount++
						case provider.DataTextDone, provider.DataReasonDone:
							endCount++
							echoed.Add(uint64(len(data.Text)))
						}
						return nil
					}))
					if err == nil && (deltaCount != tc.frames || endCount != 2 || fmt.Sprintf("%x", sum.Sum(nil)) != digest) {
						err = fmt.Errorf("invalid UI stream: %d deltas %d ends", deltaCount, endCount)
					}
					if err != nil {
						failed <- err
						cancel()
					}
				})
			}
			close(start)
			for range sessions {
				select {
				case <-atEnd:
				case <-ctx.Done():
					wg.Wait()
					select {
					case e := <-failed:
						t.Fatal(e)
					default:
						t.Fatal(ctx.Err())
					}
				}
			}
			active := snapshot()
			tracked := m.Pool().Stats()
			close(resume)
			wg.Wait()
			close(failed)
			for e := range failed {
				t.Fatal(e)
			}
			after := snapshot()
			t.Logf("sessions=%d payload=%d activeHeapDelta=%d retainedAfter=%d peakLattice=%d activeLattice=%d repeatedDone=%d", tc.sessions, tc.sessions*tc.frames*width, int64(active.HeapAlloc)-int64(before.HeapAlloc), int64(after.HeapAlloc)-int64(before.HeapAlloc), tracked.Peak, tracked.Used, echoed.Load())
			if echoed.Load() != 0 {
				t.Fatalf("Done frames echoed %d body bytes", echoed.Load())
			}
			if st := m.Pool().Stats(); st.Used != 0 || st.Peak > 128<<20 {
				t.Fatal(st)
			}
			for _, s := range sessions {
				turns, e := s.Capsule().ExportTurnsUpTo(0)
				if e != nil || len(turns) != 1 || len(turns[0].Messages) != 2 {
					t.Fatalf("history: %v", e)
				}
				parts := turns[0].Messages[1].Parts
				if len(parts) != 2 || parts[0].Reasoning == nil || len(parts[0].Reasoning.Text) != width*reasonFrames {
					t.Fatal("segment order or size")
				}
				check := sha256.New()
				io.WriteString(check, parts[0].Reasoning.Text)
				io.WriteString(check, parts[1].Text)
				if fmt.Sprintf("%x", check.Sum(nil)) != digest {
					t.Fatal("body changed after acknowledgement")
				}
			}
		})
	}
}

// p44AgentStream sends host-visible ACP frames through the same stream assertions as native APIs.
// p44AgentStream 让 ACP 宿主可见帧与原生 API 接受同一套流式断言。
type p44AgentStream struct{ p44Backend }

// RunAgent emits scripted ACP updates without delegating any work or starting a CLI.
// RunAgent 产生预设 ACP 事件，不委派任务或启动外部进程。
func (a p44AgentStream) RunAgent(ctx context.Context, r provider.Request, emit provider.EmitFunc, _ provider.InteractFunc) error {
	return a.Stream(ctx, r, emit)
}

// TestP44StreamProjection checks Done-only blocks, ordering, delayed signatures and exact UI bytes.
// TestP44StreamProjection 核对仅有结束帧的块、交错顺序、延迟签名和界面实际收到的字节。
func TestP44StreamProjection(t *testing.T) {
	for _, agent := range []bool{false, true} {
		t.Run(fmt.Sprintf("agent=%t", agent), func(t *testing.T) {
			sw := provider.NewSwitcher()
			fake := p44Backend(func(ctx context.Context, _ provider.Request, emit provider.EmitFunc) error {
				for _, frame := range []provider.ModelData{
					{Kind: provider.DataReasonDelta, ItemID: "a", Text: "思考甲"},
					{Kind: provider.DataTextDelta, ItemID: "one", Text: "文"},
					{Kind: provider.DataTextDelta, ItemID: "one", Text: "本"},
					{Kind: provider.DataTextDone, ItemID: "one", Text: "文本"},
					{Kind: provider.DataReasonDelta, ItemID: "b", Text: "思考乙"},
					{Kind: provider.DataReasonDone, ItemID: "a", Reasoning: &provider.ReasoningOpaque{Signature: "sig-a"}, Text: "思考甲"},
					{Kind: provider.DataReasonDone, ItemID: "b", Reasoning: &provider.ReasoningOpaque{Signature: "sig-b"}, Text: "思考乙"},
					{Kind: provider.DataTextDone, ItemID: "two", Text: "补充"},
					{Kind: provider.DataReasonDone, ItemID: "c", Text: "尾声"},
					{Kind: provider.DataFinished},
				} {
					if err := emit(frame); err != nil {
						return err
					}
				}
				return nil
			})
			prefix := "native"
			if agent {
				prefix = "acp"
				sw.RegisterAgent(prefix, p44AgentStream{fake})
			} else {
				sw.RegisterStream(prefix, fake)
			}
			local, _ := core.NewDataLocal(t.TempDir())
			m, e := session.NewManager(session.ManagerConfig{Local: local, Switcher: sw, Runner: harness.NewRunner()})
			if e != nil {
				t.Fatal(e)
			}
			defer m.Close()
			s, e := m.Create(t.Context(), session.CreateOptions{ModelID: prefix + ":test", ContextWindow: 32000})
			if e != nil {
				t.Fatal(e)
			}
			var ui strings.Builder
			done := 0
			e = s.Send(t.Context(), session.SendRequest{Text: "interleave"}, core.DataEmitterFunc(func(_ context.Context, event core.DataWitty) error {
				d, ok := event.Payload.(provider.ModelData)
				if !ok {
					return nil
				}
				switch d.Kind {
				case provider.DataTextDelta, provider.DataReasonDelta:
					ui.WriteString(d.Text)
				case provider.DataTextDone, provider.DataReasonDone:
					done++
					if d.Text != "" {
						return errors.New("duplicate text in Done")
					}
				}
				return nil
			}))
			if e != nil || ui.String() != "思考甲文本思考乙补充尾声" || done != 5 {
				t.Fatal(e, ui.String(), done)
			}
			for _, reload := range []bool{false, true} {
				if reload {
					sid := s.ID()
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					s, e = m.Open(t.Context(), sid)
					if e != nil {
						t.Fatal(e)
					}
				}
				history, e := s.Capsule().ExportTurnsUpTo(0)
				if e != nil || len(history) != 1 {
					t.Fatal(e, len(history))
				}
				parts := history[0].Messages[1].Parts
				if len(parts) != 5 || parts[0].Reasoning.Text != "思考甲" || parts[1].Text != "文本" || parts[2].Reasoning.Text != "思考乙" || parts[3].Text != "补充" || parts[4].Reasoning.Text != "尾声" {
					t.Fatal("projection mismatch", reload)
				}
				if parts[0].Reasoning.Opaque.Signature != "sig-a" || parts[2].Reasoning.Opaque.Signature != "sig-b" {
					t.Fatal("opaque signature associated with wrong item")
				}
			}
		})
	}
}

// TestP44InterruptedStream protects the verified prefix and the unsealed tail without a second model call.
// TestP44InterruptedStream 覆盖已确认前缀和未封尾部，禁止失败时二次推理。
func TestP44InterruptedStream(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop=%t", stop), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// The first character of the suffix straddles the 4 MiB block boundary.
			// 后缀的首个中文字符跨越四兆字节分块边界。
			before := strings.Repeat("x", (4<<20)-1)
			tail := "跨块尾部"
			n := 0
			s, r, _ := p44Fixture(t, func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
				n++
				for _, part := range []string{before, tail} {
					if e := emit(provider.ModelData{Kind: provider.DataTextDelta, Text: part}); e != nil {
						return e
					}
				}
				if stop {
					cancel()
					return context.Canceled
				}
				return &provider.Error{Kind: provider.ErrNetwork, Retryable: true}
			})
			r.RetryLimit = 3
			r.RetryInterval = time.Millisecond
			if e := s.Send(ctx, r, nil); e == nil {
				t.Fatal("expected interruption")
			}
			p := s.PendingTurn()
			if n != 1 || p == nil || len(p.Turn.AssistantBlocks) != 1 || p.Turn.AssistantBlocks[0].Text != before+tail {
				t.Fatal("lost or duplicate interrupted content", n)
			}
			if s.Pool().Stats().Used != 0 {
				t.Fatal(s.Pool().Stats())
			}
			turns, e := s.Capsule().ExportTurnsUpTo(0)
			if e != nil || len(turns) != 0 {
				t.Fatal("partial turn committed")
			}
		})
	}
}

// TestP44StreamHandoff protects the bytes accepted before a legacy safe-point cancellation.
// TestP44StreamHandoff 验证旧版安全点引导取消推理后仍能交接已接收的正文。
func TestP44StreamHandoff(t *testing.T) {
	for _, size := range []int{37, 4 << 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			ready := make(chan struct{})
			body := strings.Repeat("s", size)
			s, r, _ := p44Fixture(t, func(ctx context.Context, _ provider.Request, emit provider.EmitFunc) error {
				if err := emit(provider.ModelData{Kind: provider.DataTextDelta, Text: body}); err != nil {
					return err
				}
				close(ready)
				<-ctx.Done()
				return ctx.Err()
			})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.Send(ctx, r, nil) }()
			select {
			case <-ready:
			case e := <-done:
				t.Fatal(e)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if ok, e := s.Steer(session.SendRequest{Text: "follow up", ClientMessageID: "follow"}, nil); !ok || e != nil {
				t.Fatal(e)
			}
			if e := <-done; e != nil {
				t.Fatal(e)
			}
			turns, e := s.Capsule().ExportTurnsUpTo(0)
			if e != nil || len(turns) != 1 || len(turns[0].Messages) != 2 || turns[0].Messages[1].Parts[0].Text != body {
				t.Fatal("lost accepted prefix", e)
			}
			if next, _, ok := s.TakePendingSteer(); !ok || next.ClientMessageID != "follow" {
				t.Fatal("lost handoff")
			}
		})
	}
}
