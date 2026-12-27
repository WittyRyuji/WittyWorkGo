/*
    WITTYCODE APPLICATION

	ACP JSON-RPC session lifecycle (initialize, new/resume/load, prompt) and prompt block assembly

    File    : core/provider/acp/protocol.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 05:25
	Note	: Pure Go layer 0 ACP JSON-RPC 2.0 wire types, session lifecycle, and prompt assembly.
*/

package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"wittycode/core/provider"
)

// region Wire Structs ------------------------------------------------------

// acpClientInfo identifies WittyCode during the ACP initialize handshake.
// acpClientInfo 在 ACP initialize 握手阶段上报客户端名称与版本。
type acpClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// acpClientCapabilities advertises client capabilities during ACP initialize (including form elicitation for Devin).
// acpClientCapabilities 在 ACP initialize 握手时声明客户端能力（包含表单提问支持，确保 Devin 可触发用户追问）。
type acpClientCapabilities struct {
	FS          *acpFSCapabilities          `json:"fs,omitempty"`
	Terminal    bool                        `json:"terminal"`
	Elicitation *acpElicitationCapabilities `json:"elicitation,omitempty"`
}

// acpFSCapabilities declares client filesystem RPC delegation flags during ACP initialize.
// acpFSCapabilities 声明客户端在 ACP 握手阶段是否接管文件系统读写回调。
type acpFSCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

// acpElicitationCapabilities declares supported elicitation interaction modes during ACP initialize.
// acpElicitationCapabilities 声明客户端支持的追问交互模式（如表单输入）。
type acpElicitationCapabilities struct {
	Form map[string]any `json:"form,omitempty"`
}

// acpInitializeParams encodes the standard ACP initialize request payload.
// acpInitializeParams 编码标准 ACP initialize 握手请求参数。
type acpInitializeParams struct {
	ProtocolVersion    int                    `json:"protocolVersion"`
	ClientCapabilities *acpClientCapabilities `json:"clientCapabilities,omitempty"`
	ClientInfo         acpClientInfo          `json:"clientInfo"`
}

// acpInitializeResult decodes capabilities returned by the ACP agent on initialize.
// acpInitializeResult 解码 ACP 代理在握手阶段声明的能力集（含 loadSession 与 sessionCapabilities.resume）。
type acpInitializeResult struct {
	ProtocolVersion   int `json:"protocolVersion"`
	AgentCapabilities *struct {
		LoadSession         bool `json:"loadSession"`
		SessionCapabilities *struct {
			Resume json.RawMessage `json:"resume,omitempty"`
		} `json:"sessionCapabilities,omitempty"`
	} `json:"agentCapabilities"`
}

// acpSessionNewParams encodes parameters for ACP session/new.
// acpSessionNewParams 编码 ACP session/new 请求参数（必须携带 cwd 与 mcpServers 以兼容标准 ACP 代理）。
type acpSessionNewParams struct {
	CWD        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers"`
	Model      string `json:"model,omitempty"`
}

// acpFactoryModelMeta decodes optional Factory-specific reasoning metadata inside _meta.factory.
// acpFactoryModelMeta 解码 Factory ACP 模型节点中可选的 _meta.factory 推理档位元数据。
type acpFactoryModelMeta struct {
	SupportedReasoningEfforts []string `json:"supportedReasoningEfforts"`
	DefaultReasoningEffort    string   `json:"defaultReasoningEffort"`
}

// acpAvailableModelMeta wraps vendor-specific _meta payloads advertised on an ACP model entry.
// acpAvailableModelMeta 包装 ACP 模型条目中附带的厂商扩展 _meta 信息。
type acpAvailableModelMeta struct {
	Factory *acpFactoryModelMeta `json:"factory,omitempty"`
}

// acpAvailableModel decodes one advertised model entry inside ACP session/new models.availableModels.
// acpAvailableModel 解码 ACP session/new 响应中 models.availableModels 的单条可用模型元数据。
type acpAvailableModel struct {
	ModelID     string                 `json:"modelId"`
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	DisplayName string                 `json:"displayName"`
	Meta        *acpAvailableModelMeta `json:"_meta,omitempty"`
}

// acpSessionModelsState decodes optional model catalog state returned by ACP session/new.
// acpSessionModelsState 解码 ACP session/new 可选返回的当前模型与可用模型集合。
type acpSessionModelsState struct {
	CurrentModelID  string              `json:"currentModelId"`
	AvailableModels []acpAvailableModel `json:"availableModels"`
}

// acpConfigOptionChoiceMeta decodes vendor metadata attached to one configOptions select choice (e.g. Cognition supportsImages).
// acpConfigOptionChoiceMeta 解码 configOptions 单个下拉项附带的厂商元数据（如 Devin 的图片支持标记）。
type acpConfigOptionChoiceMeta struct {
	SupportsImages *bool `json:"cognition.ai/supportsImages,omitempty"`
}

// acpConfigOptionChoice decodes one selectable option value inside an ACP configOptions select entry.
// acpConfigOptionChoice 解码 ACP configOptions 单个配置下拉列表中的一条可选项。
type acpConfigOptionChoice struct {
	Value string                     `json:"value"`
	Name  string                     `json:"name"`
	Meta  *acpConfigOptionChoiceMeta `json:"_meta,omitempty"`
}

// acpConfigOption decodes one session-level select option returned by ACP session/new or session/set_config_option (used by Devin ACP).
// acpConfigOption 解码 Devin 等代理在 session/new 或 session/set_config_option 返回的配置项（如 model / thought_level）。
type acpConfigOption struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name,omitempty"`
	CurrentValue string                  `json:"currentValue,omitempty"`
	Options      []acpConfigOptionChoice `json:"options,omitempty"`
}

// acpSessionSetConfigOptionParams encodes ACP session/set_config_option parameters for selecting model or thought_level.
// acpSessionSetConfigOptionParams 编码 ACP session/set_config_option 请求参数（用于切换 Devin 的模型与思考档位）。
type acpSessionSetConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

// acpSessionSetConfigOptionResult decodes the refreshed configOptions returned after session/set_config_option.
// acpSessionSetConfigOptionResult 解码调用 session/set_config_option 后返回的最新配置项列表。
type acpSessionSetConfigOptionResult struct {
	ConfigOptions []acpConfigOption `json:"configOptions,omitempty"`
}

// acpSessionDeleteParams encodes ACP session/delete parameters used to clean up scratch probe sessions.
// acpSessionDeleteParams 编码清理临时探测会话所需的 ACP session/delete 请求参数。
type acpSessionDeleteParams struct {
	SessionID string `json:"sessionId"`
}

// acpSessionNewResult decodes the remote sessionId and optional advertised models or configOptions returned by session/new.
// acpSessionNewResult 解码 session/new 返回的远端会话 ID、可选模型目录及 Devin 风格 configOptions。
type acpSessionNewResult struct {
	SessionID       string                 `json:"sessionId"`
	Models          *acpSessionModelsState `json:"models,omitempty"`
	AvailableModels []acpAvailableModel    `json:"availableModels,omitempty"`
	ConfigOptions   []acpConfigOption      `json:"configOptions,omitempty"`
}

// acpSessionSetModelParams encodes optional ACP session/set_model parameters when a specific model is requested.
// acpSessionSetModelParams 编码 ACP session/set_model 切换指定模型的请求参数。
type acpSessionSetModelParams struct {
	SessionID string `json:"sessionId"`
	ModelID   string `json:"modelId"`
}

// acpSessionLoadParams encodes parameters for ACP session/load when resuming an external session ID.
// acpSessionLoadParams 编码恢复已有外部会话时发往 session/load 的参数。
type acpSessionLoadParams struct {
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd,omitempty"`
	MCPServers []any  `json:"mcpServers"`
}

// acpSessionResumeParams encodes parameters for lightweight ACP session/resume (no history replay notifications).
// acpSessionResumeParams 编码轻量恢复外部会话的 ACP session/resume 请求参数（不触发全量历史回放流）。
type acpSessionResumeParams struct {
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers"`
}

// acpContentBlock encodes one typed user prompt block sent via session/prompt.
// acpContentBlock 编码通过 session/prompt 发给代理的单条输入内容块。
type acpContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

// acpPromptParams encodes the ACP session/prompt turn invocation.
// acpPromptParams 编码 ACP session/prompt 单回合驱动请求。
type acpPromptParams struct {
	SessionID string            `json:"sessionId"`
	Prompt    []acpContentBlock `json:"prompt"`
}

// acpUsageFields decodes optional token usage metrics attached to ACP usage_update or prompt results.
// acpUsageFields 解码 ACP usage_update 通知或 session/prompt 终态响应中可选携带的 Token 明细字段。
type acpUsageFields struct {
	InputTokens      int  `json:"inputTokens"`
	OutputTokens     int  `json:"outputTokens"`
	CachedReadTokens int  `json:"cachedReadTokens"`
	CacheWriteTokens *int `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  int  `json:"reasoningTokens"`
	TotalTokens      int  `json:"totalTokens"`
}

// acpPromptResult decodes the terminal stopReason and optional usage returned when session/prompt finishes.
// acpPromptResult 解码 session/prompt 结束时返回的终态原因及可选用量信息。
type acpPromptResult struct {
	StopReason string          `json:"stopReason"`
	Usage      *acpUsageFields `json:"usage,omitempty"`
	Meta       json.RawMessage `json:"_meta,omitempty"`
}

// acpTurnMetrics tracks live streamed character counts, reported ACP context/usage snapshots, and sidecar subagent telemetry across one turn.
// acpTurnMetrics 汇总单轮 ACP 对话的流式输出字符统计、代理上报的上下文及用量快照，以及 Antigravity/Devin 子代理侧车计量状态。
type acpTurnMetrics struct {
	profileID         string
	acpSessionID      string
	resumed           bool
	textChars         int
	reasonChars       int
	contextUsed       int
	contextWindow     int
	hasUsage          bool
	usageIsEstimate   bool
	usage             provider.Usage
	rootTranscript    *transcriptCursor
	subagents         map[string]*trackedSubagent
	devinSubModels    map[string]provider.ModelUsage
	lastLiveUsageEmit time.Time
	offsetLookup      func(string) int64
	subSnapLookup     func(string) acpSubagentSeatSnapshot
}

// acpCancelParams encodes the ACP session/cancel notification payload.
// acpCancelParams 编码向外部代理发送的 session/cancel 取消通知。
type acpCancelParams struct {
	SessionID string `json:"sessionId"`
}

// acpToolLocation represents one file location entry carried by ACP tool_call/tool_call_update or permission requests.
// acpToolLocation 表示 ACP 工具调用更新或权限请求中的单个目标文件位置条目。
type acpToolLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// acpSessionUpdateParams decodes streaming session/update notifications from an ACP agent.
// Content uses json.RawMessage because message/thought chunks encode an object while tool_call/tool_call_update encode an array.
// acpSessionUpdateParams 解码外部 ACP 代理推送的 session/update 流式更新通知（Content 使用 json.RawMessage 以同时兼容文本块对象与工具输出数组）。
type acpSessionUpdateParams struct {
	SessionID string `json:"sessionId"`
	Update    *struct {
		SessionUpdate string            `json:"sessionUpdate"`
		Content       json.RawMessage   `json:"content,omitempty"`
		Entries       json.RawMessage   `json:"entries,omitempty"`
		Locations     []acpToolLocation `json:"locations,omitempty"`
		ToolCallID    string            `json:"toolCallId"`
		Name          string            `json:"name,omitempty"`
		Title         string            `json:"title"`
		Kind          string            `json:"kind"`
		Status        string            `json:"status"`
		RawInput      json.RawMessage   `json:"rawInput"`
		RawOutput     json.RawMessage   `json:"rawOutput"`
		Used          int               `json:"used"`
		Size          int               `json:"size"`
		Usage         *acpUsageFields   `json:"usage,omitempty"`
		Meta          json.RawMessage   `json:"_meta,omitempty"`
	} `json:"update"`
}

// acpPermissionToolCall decodes the optional toolCall fields inside session/request_permission.
// Pointer/RawMessage fields distinguish omitted or null values (preserve prior state) from explicit overrides.
// acpPermissionToolCall 解码 session/request_permission 中的可选 toolCall 字段，区分缺省/null（保留旧值）与显式覆盖。
type acpPermissionToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Name       *string         `json:"name,omitempty"`
	Title      *string         `json:"title,omitempty"`
	Kind       *string         `json:"kind,omitempty"`
	RawInput   json.RawMessage `json:"rawInput,omitempty"`
	Locations  json.RawMessage `json:"locations,omitempty"`
	Content    json.RawMessage `json:"content,omitempty"`
}

// acpPermissionParams decodes an incoming session/request_permission reverse RPC request.
// acpPermissionParams 解码代理反向发起的 session/request_permission 审批请求。
type acpPermissionParams struct {
	SessionID string                 `json:"sessionId"`
	ToolCall  *acpPermissionToolCall `json:"toolCall"`
	Options   []struct {
		OptionID string `json:"optionId"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
	} `json:"options"`
}

// acpToolCallState stores the merged latest known metadata for one toolCallId within a turn.
// acpToolCallState 保存单个回合内按 toolCallId 累积合并后的最新工具调用元数据（供权限审批按 ID 回填真实命令与路径）。
type acpToolCallState struct {
	ToolCallID string
	Name       string
	Title      string
	Kind       string
	RawInput   json.RawMessage
	Locations  []acpToolLocation
	Content    json.RawMessage
}

// acpToolCallTable is a mutex-protected per-turn index of tool calls updated from session/update notifications.
// acpToolCallTable 是带锁的单回合工具调用表，供 session/request_permission 按 toolCallId 回填前置 tool_call/tool_call_update 字段。
type acpToolCallTable struct {
	mu    sync.Mutex
	calls map[string]*acpToolCallState
}

// newACPToolCallTable creates an empty per-turn tool call state index.
// newACPToolCallTable 构造空的单回合工具调用状态表。
func newACPToolCallTable() *acpToolCallTable {
	return &acpToolCallTable{calls: make(map[string]*acpToolCallState)}
}

// isNonNullJSON reports whether raw contains a JSON value other than empty bytes or literal null.
// isNonNullJSON 判断原始 JSON 片段是否为非空且非 null 的有效值。
func isNonNullJSON(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null"
}

// recordUpdate merges non-null tool_call / tool_call_update fields from a session/update notification into the table.
// recordUpdate 将 session/update 通知中的 tool_call 或 tool_call_update 非空字段合并进工具调用表，缺省或 null 字段保持旧值。
func (t *acpToolCallTable) recordUpdate(params json.RawMessage) {
	if t == nil {
		return
	}
	var env struct {
		Update *struct {
			SessionUpdate string          `json:"sessionUpdate"`
			ToolCallID    string          `json:"toolCallId"`
			Name          *string         `json:"name,omitempty"`
			Title         *string         `json:"title,omitempty"`
			Kind          *string         `json:"kind,omitempty"`
			RawInput      json.RawMessage `json:"rawInput,omitempty"`
			Locations     json.RawMessage `json:"locations,omitempty"`
			Content       json.RawMessage `json:"content,omitempty"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &env) != nil || env.Update == nil {
		return
	}
	u := env.Update
	if u.SessionUpdate != "tool_call" && u.SessionUpdate != "tool_call_update" {
		return
	}
	id := strings.TrimSpace(u.ToolCallID)
	if id == "" {
		return
	}
	t.mergeLocked(id, u.Name, u.Title, u.Kind, u.RawInput, u.Locations, u.Content)
}

// mergePermission overlays non-null fields from an incoming permission toolCall onto any recorded state and returns a snapshot copy.
// mergePermission 用权限请求中显式给出的非 null 字段覆盖工具调用表中的既有状态，并返回合并后的完整快照副本。
func (t *acpToolCallTable) mergePermission(tc *acpPermissionToolCall) acpToolCallState {
	if tc == nil {
		return acpToolCallState{}
	}
	id := strings.TrimSpace(tc.ToolCallID)
	if t == nil {
		tmp := newACPToolCallTable()
		return tmp.mergeLocked(id, tc.Name, tc.Title, tc.Kind, tc.RawInput, tc.Locations, tc.Content)
	}
	return t.mergeLocked(id, tc.Name, tc.Title, tc.Kind, tc.RawInput, tc.Locations, tc.Content)
}

// mergeLocked applies non-null field overrides onto id (or returns an ephemeral merged state when id is empty).
// mergeLocked 在持锁状态下将非 null 字段合并到指定 toolCallId，并返回深拷贝快照。
func (t *acpToolCallTable) mergeLocked(
	id string,
	name, title, kind *string,
	rawInput, rawLocations, content json.RawMessage,
) acpToolCallState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.calls == nil {
		t.calls = make(map[string]*acpToolCallState)
	}
	var st *acpToolCallState
	if id != "" {
		st = t.calls[id]
		if st == nil {
			st = &acpToolCallState{ToolCallID: id}
			t.calls[id] = st
		}
	} else {
		st = &acpToolCallState{}
	}
	if name != nil {
		st.Name = *name
	}
	if title != nil {
		st.Title = *title
	}
	if kind != nil {
		st.Kind = *kind
	}
	if isNonNullJSON(rawInput) {
		st.RawInput = append(json.RawMessage(nil), rawInput...)
	}
	if isNonNullJSON(rawLocations) {
		var locs []acpToolLocation
		if json.Unmarshal(rawLocations, &locs) == nil {
			st.Locations = locs
		}
	}
	if isNonNullJSON(content) {
		st.Content = append(json.RawMessage(nil), content...)
	}
	cp := *st
	if len(st.RawInput) > 0 {
		cp.RawInput = append(json.RawMessage(nil), st.RawInput...)
	}
	if len(st.Locations) > 0 {
		cp.Locations = append([]acpToolLocation(nil), st.Locations...)
	}
	if len(st.Content) > 0 {
		cp.Content = append(json.RawMessage(nil), st.Content...)
	}
	return cp
}

// acpPermissionReply encodes the standard ACP outcome sent back for session/request_permission.
// acpPermissionReply 编码返回给代理的权限审批结果结构。
type acpPermissionReply struct {
	Outcome struct {
		Outcome  string `json:"outcome"`
		OptionID string `json:"optionId,omitempty"`
	} `json:"outcome"`
}

// acpElicitationParams decodes an incoming elicitation/create user question reverse RPC request.
// acpElicitationParams 解码代理反向发起的 elicitation/create 用户提问请求。
type acpElicitationParams struct {
	Message string `json:"message"`
}

// acpElicitationReply encodes the user's answer or cancellation for elicitation/create.
// acpElicitationReply 编码回传给代理的用户提问响应结果。
type acpElicitationReply struct {
	Action  string            `json:"action"`
	Content map[string]string `json:"content,omitempty"`
}

//endregion -----------------------------------------------------------------
// region Session Lifecycle & Prompt Flow -----------------------------------

// runACPTurn executes one full stateless ACP handshake + session/prompt turn over stdout/stdin pipes.
// runACPTurn 在标准输入输出管道上完成 ACP 握手、会话就绪、流式翻译、反向审批委托及干净关闭。
func runACPTurn(
	ctx context.Context,
	h *Host,
	profile Profile,
	modelOverride string,
	stdout io.ReadCloser,
	stdin io.WriteCloser,
	req provider.Request,
	emit provider.EmitFunc,
	onInteract provider.InteractFunc,
) error {
	return runACPTurnWithOptions(ctx, h, profile, modelOverride, stdout, stdin, req, nil, emit, onInteract)
}

// runACPTurnWithOptions executes one full ACP turn with optional fresh-session fallback materials and pre-prompt budget guards.
// runACPTurnWithOptions 在标准管道上执行 ACP 回合，并在真实远端分支确定后应用可选新建回退材料与发送前预算复核。
func runACPTurnWithOptions(
	ctx context.Context,
	h *Host,
	profile Profile,
	modelOverride string,
	stdout io.ReadCloser,
	stdin io.WriteCloser,
	req provider.Request,
	opts *provider.AgentTurnOptions,
	emit provider.EmitFunc,
	onInteract provider.InteractFunc,
) error {
	origin := "acp:" + profile.ID
	em := provider.NewEmitter(origin, emit)

	var emitMu sync.Mutex
	var emitErr error
	var metrics acpTurnMetrics
	var acceptUpdates atomic.Bool
	toolCalls := newACPToolCallTable()
	recordEmitErr := func(err error) {
		if err != nil && emitErr == nil {
			emitErr = err
		}
	}

	onNotify := func(method string, params json.RawMessage) {
		if method != "session/update" || !acceptUpdates.Load() {
			return
		}
		// Always record tool_call / tool_call_update state BEFORE any emitErr early return so permission backfill never drops real commands.
		toolCalls.recordUpdate(params)
		var upd acpSessionUpdateParams
		if json.Unmarshal(params, &upd) != nil || upd.Update == nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		if emitErr != nil {
			return
		}
		recordEmitErr(applyACPUpdate(em, upd, &metrics))
	}

	onReverseReq := func(rCtx context.Context, method string, params json.RawMessage) (any, error) {
		return handleACPReverseRequest(rCtx, method, params, onInteract, toolCalls)
	}

	rpc := provider.NewRPCClient(stdout, stdin, onReverseReq, onNotify)
	defer func() { _ = rpc.Close() }()

	// 1. Standard ACP initialize handshake.
	initCtx, initCancel := context.WithTimeout(ctx, h.initTimeout)
	var initRes acpInitializeResult
	err := rpc.Call(initCtx, "initialize", acpInitializeParams{
		ProtocolVersion: profile.ProtocolVersion,
		ClientCapabilities: &acpClientCapabilities{
			FS:          &acpFSCapabilities{ReadTextFile: false, WriteTextFile: false},
			Terminal:    false,
			Elicitation: &acpElicitationCapabilities{Form: map[string]any{}},
		},
		ClientInfo: acpClientInfo{
			Name:    h.clientName,
			Version: h.clientVersion,
		},
	}, &initRes)
	initCancel()
	if err != nil {
		return wrapACPError(origin, false, "initialize", err)
	}
	// ACP subprocess is alive and initialized: disarm the outer cold-start timer so slow session/resume fallback + setup never false-triggers timeout.
	if err := em.MarkStarted(); err != nil {
		return err
	}

	// 2. Strictly separate localSessionId from remoteAcpSessionId:
	//    - Only resume a previously returned remote ACP UUID when profile, cwd, and prior message count match (zero 10s failed session/load on local IDs).
	//    - Prefer lightweight session/resume over history-replaying session/load; drop replay updates until session/prompt starts.
	//    - Otherwise open a fresh session/new and inject sanitized same-session history once ahead of the user prompt.
	cwd := normalizeACPCWD(req.WorkingDir)
	priorMsgCount := countPriorACPMessages(req.Messages)

	var sessionID string
	var sessionMeta acpSessionNewResult
	resumed := false

	canResume := initRes.AgentCapabilities != nil &&
		initRes.AgentCapabilities.SessionCapabilities != nil &&
		len(initRes.AgentCapabilities.SessionCapabilities.Resume) > 0 &&
		strings.TrimSpace(string(initRes.AgentCapabilities.SessionCapabilities.Resume)) != "null"
	canLoad := initRes.AgentCapabilities != nil && initRes.AgentCapabilities.LoadSession

	if cachedRemoteID, ok := h.lookupRemoteSession(req.SessionID, profile.ID, cwd, priorMsgCount); ok {
		if canResume {
			resCtx, resCancel := context.WithTimeout(ctx, h.initTimeout)
			if rErr := rpc.Call(resCtx, "session/resume", acpSessionResumeParams{
				SessionID:  cachedRemoteID,
				CWD:        cwd,
				MCPServers: []any{},
			}, &sessionMeta); rErr == nil {
				sessionID = cachedRemoteID
				resumed = true
			} else {
				log.Printf("acp: %s session/resume failed for sid=%s remote=%s (%v); falling back to session/new", profile.ID, req.SessionID, cachedRemoteID, rErr)
			}
			resCancel()
		} else if canLoad {
			loadCtx, loadCancel := context.WithTimeout(ctx, h.initTimeout)
			if lErr := rpc.Call(loadCtx, "session/load", acpSessionLoadParams{
				SessionID:  cachedRemoteID,
				CWD:        cwd,
				MCPServers: []any{},
			}, &sessionMeta); lErr == nil {
				sessionID = cachedRemoteID
				resumed = true
			} else {
				log.Printf("acp: %s session/load failed for sid=%s remote=%s (%v); falling back to session/new", profile.ID, req.SessionID, cachedRemoteID, lErr)
			}
			loadCancel()
		}
	}

	setupTimeout := h.initTimeout
	if setupTimeout < 45*time.Second {
		setupTimeout = 45 * time.Second
	}

	if !resumed {
		initialWireModel := h.resolveWireModel(profile.ID, modelOverride, req.Effort, nil)
		newCtx, newCancel := context.WithTimeout(ctx, setupTimeout)
		err := rpc.Call(newCtx, "session/new", acpSessionNewParams{
			CWD:        cwd,
			MCPServers: []any{},
			Model:      initialWireModel,
		}, &sessionMeta)
		newCancel()
		if err != nil {
			return wrapACPError(origin, false, "session/new", err)
		}
		sessionID = strings.TrimSpace(sessionMeta.SessionID)
	}

	// Negotiate target model and reasoning effort on both newly created and resumed sessions.
	var liveVariants map[string]map[provider.Effort]string
	if rawModels := extractRawACPModels(sessionMeta); len(rawModels) > 0 {
		_, liveVariants = buildFoldedACPModels(profile, rawModels)
		h.setEffortVariants(profile.ID, liveVariants)
	}
	finalWireModel := h.resolveWireModel(profile.ID, modelOverride, req.Effort, liveVariants)
	if hasConfigOption(sessionMeta.ConfigOptions, "model") {
		// Devin-style ACP negotiates model and thought_level through session/set_config_option.
		activeOpts := sessionMeta.ConfigOptions
		if finalWireModel != "" && sessionID != "" &&
			!strings.EqualFold(configOptionCurrentValue(activeOpts, "model"), finalWireModel) {
			var setRes acpSessionSetConfigOptionResult
			optCtx, optCancel := context.WithTimeout(ctx, setupTimeout)
			setErr := rpc.Call(optCtx, "session/set_config_option", acpSessionSetConfigOptionParams{
				SessionID: sessionID,
				ConfigID:  "model",
				Value:     finalWireModel,
			}, &setRes)
			optCancel()
			if setErr == nil && len(setRes.ConfigOptions) > 0 {
				activeOpts = setRes.ConfigOptions
			}
		}
		if sessionID != "" && req.Effort != provider.EffortDefault {
			if wireEffort, ok := matchConfigThoughtLevel(activeOpts, req.Effort); ok &&
				!strings.EqualFold(configOptionCurrentValue(activeOpts, "thought_level"), wireEffort) {
				effCtx, effCancel := context.WithTimeout(ctx, setupTimeout)
				_ = rpc.Call(effCtx, "session/set_config_option", acpSessionSetConfigOptionParams{
					SessionID: sessionID,
					ConfigID:  "thought_level",
					Value:     wireEffort,
				}, nil)
				effCancel()
			}
		}
	} else if finalWireModel != "" && sessionID != "" &&
		(sessionMeta.Models == nil || !strings.EqualFold(sessionMeta.Models.CurrentModelID, finalWireModel)) {
		// Best-effort standard ACP session/set_model; ignore if the agent does not expose it.
		modCtx, modCancel := context.WithTimeout(ctx, setupTimeout)
		_ = rpc.Call(modCtx, "session/set_model", acpSessionSetModelParams{
			SessionID: sessionID,
			ModelID:   finalWireModel,
		}, nil)
		modCancel()
	}

	// Anchor Antigravity sidecar root transcript at pre-prompt EOF so resumed sessions count strictly this turn's new steps.
	emitMu.Lock()
	metrics.profileID = strings.ToLower(strings.TrimSpace(profile.ID))
	metrics.acpSessionID = sessionID
	metrics.resumed = resumed
	metrics.offsetLookup = h.lookupTranscriptOffset
	metrics.subSnapLookup = h.lookupSubagentSnapshot
	anchorRootAntigravityTranscript(&metrics, sessionID)
	emitMu.Unlock()

	acceptUpdates.Store(true)

	emitMu.Lock()
	startErr := em.MarkStarted()
	recordEmitErr(startErr)
	emitMu.Unlock()
	if startErr != nil {
		return startErr
	}

	// Forward cancellation politely to the ACP agent if caller ctx cancels mid-prompt.
	cancelDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if sessionID != "" {
				_ = rpc.Notify("session/cancel", acpCancelParams{SessionID: sessionID})
			}
		case <-cancelDone:
		}
	}()

	// 3. Assemble final prompt blocks for the ACTUAL remote branch (!resumed) and enforce pre-prompt budget guard (P1-3).
	_, turnBlocks, allBlocks := assembleACPPromptBlocks(req, opts, !resumed)
	if opts != nil && opts.EnforceBudget {
		actualBytes := countACPBlocksUTF8Bytes(turnBlocks)
		actualTok := estimateACPBlocksTokens(turnBlocks)
		if (opts.MaxTurnBytes > 0 && actualBytes > opts.MaxTurnBytes) ||
			(opts.MaxTurnTokens > 0 && actualTok > opts.MaxTurnTokens) {
			close(cancelDone)
			return fmt.Errorf("%w: actual branch bytes=%d (limit %d) tokens=%d (limit %d)",
				provider.ErrAgentTurnOversize, actualBytes, opts.MaxTurnBytes, actualTok, opts.MaxTurnTokens)
		}
	}

	var promptRes acpPromptResult
	promptErr := rpc.Call(ctx, "session/prompt", acpPromptParams{
		SessionID: sessionID,
		Prompt:    allBlocks,
	}, &promptRes)
	close(cancelDone)

	emitMu.Lock()
	defer emitMu.Unlock()
	if emitErr != nil {
		return emitErr
	}
	if promptErr != nil {
		isSteerCancel := provider.IsGracefulSteerCanceled(ctx) && errors.Is(promptErr, context.Canceled)
		keepRemote := isSteerCancel || (resumed && !isACPSessionInvalidError(promptErr))
		if keepRemote {
			// Flush sidecar telemetry and advance offsets BEFORE returning so Steer commits and hot_cache.json never lose tail subagent tokens or double-bill next turn.
			_ = flushACPTranscriptTelemetry(em, &metrics, h, true)
			if finalUsage, ok := finalizeACPUsage(&metrics, promptRes.Usage, promptRes.Meta); ok {
				_ = em.EmitUsage(finalUsage)
			}
		}
		if isSteerCancel {
			if sessionID != "" {
				h.saveRemoteSession(req.SessionID, profile.ID, cwd, sessionID, len(req.Messages)+1)
			}
		} else if !resumed || isACPSessionInvalidError(promptErr) {
			// Only drop the remote session binding when a fresh session/new never completed or the remote session itself is invalid.
			// User Stop / transient timeouts on an established resumed session preserve the binding for clean Retry/resume.
			h.clearRemoteSession(req.SessionID)
		}
		return wrapACPError(origin, true, "session/prompt", promptErr)
	}
	if sessionID != "" {
		h.saveRemoteSession(req.SessionID, profile.ID, cwd, sessionID, len(req.Messages)+1)
	}

	stopReason := strings.TrimSpace(promptRes.StopReason)
	if stopReason == "" {
		stopReason = "end_turn"
	}
	if err := flushACPTranscriptTelemetry(em, &metrics, h, false); err != nil {
		return err
	}
	if finalUsage, ok := finalizeACPUsage(&metrics, promptRes.Usage, promptRes.Meta); ok {
		em.SetUsage(finalUsage)
	}
	return em.Finish(provider.FinishInfo{
		ResponseID: sessionID,
		StopReason: stopReason,
	})
}

// region Prompt Block & History Assembly -----------------------------------

// resolveACPTurnStart locates the latest RoleUser message and steps backward over any immediately preceding RoleDeveloper/RoleSystem update blocks belonging to the current turn.
// resolveACPTurnStart 定位最新一条用户消息并向前回溯紧邻的前导 RoleDeveloper/RoleSystem 更新块，保证中途改规则不误判历史条数漂移。
func resolveACPTurnStart(msgs []provider.Message) (int, int) {
	lastUserIdx := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == provider.RoleUser {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return -1, -1
	}
	turnStartIdx := lastUserIdx
	for turnStartIdx > 0 && (msgs[turnStartIdx-1].Role == provider.RoleDeveloper || msgs[turnStartIdx-1].Role == provider.RoleSystem) {
		turnStartIdx--
	}
	return turnStartIdx, lastUserIdx
}

// countPriorACPMessages returns the count of messages committed before the current turn (excluding current-turn leading developer update blocks).
// countPriorACPMessages 计算本轮之前的已提交历史消息条数（跳过本轮紧邻的 RoleDeveloper 更新块），用于校验远端 ACP 会话是否可无损 session/resume。
func countPriorACPMessages(msgs []provider.Message) int {
	turnStartIdx, _ := resolveACPTurnStart(msgs)
	if turnStartIdx < 0 {
		return 0
	}
	return turnStartIdx
}

// ACP history preamble UTF-8 byte ceilings protecting stdin JSON-RPC framing from AGY's ~180 KiB truncation wall.
// Completed historical turns emit only a <=1 KiB tool manifest + full PartText conclusions so step-0 replay stays lean.
// ACP 新建会话注入历史上下文时的 UTF-8 字节硬顶与单条工具清单上限（<=1 KiB），彻底剔除历史工具大段原文，确保首包轻量且绝不截断用户新指令。
const (
	maxACPHistoryToolManifestBytes = 1024
	maxACPHistoryTotalBytes        = 64 * 1024
)

// Historical image attachment caps for fresh ACP session hydration so models see recent images (e.g. GIF keyframes) without blowing up payload size.
// 新建 ACP 会话历史注入时的图片保留上限，确保跨模型切换或重建后模型仍可直视近期图片原图（如 GIF 抽帧）且不爆载荷。
const (
	maxACPHistoryImages     = 6
	maxACPHistoryImageBytes = 6 * 1024 * 1024
)

// buildACPPromptBlocks builds the ACP session/prompt content blocks from req.
// When includeHistory is true (fresh session/new), prior turns in req.Messages and req.Instructions are
// serialized once as a clean conversation transcript plus up to 6 recent historical images ahead of the latest user turn; resumed sessions send only the latest turn.
// buildACPPromptBlocks 构造 ACP session/prompt 内容块；新会话（session/new）会自动附带同会话历史文本及近期历史原图块，已恢复会话仅发本轮最新输入以防重复膨胀。
// buildACPPromptBlocks builds the ACP session/prompt content blocks from req without extra StatefulAgentBackend options.
// buildACPPromptBlocks 构造标准 ACP session/prompt 内容块，委托共享 assembleACPPromptBlocks 保持单口径。
func buildACPPromptBlocks(req provider.Request, includeHistory bool) []acpContentBlock {
	_, _, all := assembleACPPromptBlocks(req, nil, includeHistory)
	return all
}

// assembleACPPromptBlocks is the single source of truth shared by EstimateAgentPayload and runACPTurn (P1-2/P1-3).
// Returns (preambleText, newTurnBlocks, allPromptBlocks), matching trusted AttachmentRefs by PartIndex and full 64-char SHA-256
// so the same file body is emitted at most once per fresh session while preserving each attachment's filename and ID.
// assembleACPPromptBlocks 是预检与真实 ACP 发送共用的唯一组装函数：按可信下标与完整 64 位摘要追踪可见正文，确保同内容正文只发一次且保留各自文件名。
func assembleACPPromptBlocks(req provider.Request, opts *provider.AgentTurnOptions, includeHistory bool) (string, []acpContentBlock, []acpContentBlock) {
	turnStartIdx, lastUserIdx := resolveACPTurnStart(req.Messages)
	if lastUserIdx < 0 {
		return "", nil, nil
	}

	var allBlocks []acpContentBlock
	var turnBlocks []acpContentBlock
	preamble := ""
	skipTurnAppUpdates := false
	if includeHistory {
		history := req.Messages[:turnStartIdx]
		inst := req.Instructions
		if opts != nil {
			inst = opts.FreshInstructions
			history = filterACPAbsorbedPromptUpdates(history, opts.AbsorbedHistoryCount)
			skipTurnAppUpdates = true
		}
		if p := formatACPHistoryPreamble(inst, history); p != "" {
			preamble = p
			allBlocks = append(allBlocks, acpContentBlock{Type: "text", Text: p})
		}
		if histImages := extractRecentACPHistoryImageBlocks(history); len(histImages) > 0 {
			allBlocks = append(allBlocks, acpContentBlock{
				Type: "text",
				Text: fmt.Sprintf("[Attached %d recent image(s) from earlier turns in this session for visual reference]", len(histImages)),
			})
			allBlocks = append(allBlocks, histImages...)
		}
	}

	for i := turnStartIdx; i < lastUserIdx; i++ {
		if skipTurnAppUpdates && isACPAppPromptUpdateMessage(req.Messages[i]) {
			continue
		}
		for _, p := range req.Messages[i].Parts {
			if p.Kind == provider.PartText && strings.TrimSpace(p.Text) != "" {
				blk := acpContentBlock{Type: "text", Text: p.Text}
				turnBlocks = append(turnBlocks, blk)
				allBlocks = append(allBlocks, blk)
			}
		}
	}

	userParts := req.Messages[lastUserIdx].Parts
	var freshParts []provider.Part
	refByIdx := make(map[int]provider.AgentAttachmentPartRef)
	if opts != nil {
		if includeHistory && len(opts.FreshUserParts) > 0 {
			freshParts = opts.FreshUserParts
		}
		for _, r := range opts.AttachmentRefs {
			refByIdx[r.PartIndex] = r
		}
	}

	// Track full 64-char SHA-256 digests whose complete non-reused body is ALREADY present in preamble or earlier in this turn (P1-2).
	visibleFullBodySHA := make(map[string]bool)
	if includeHistory && preamble != "" {
		for _, r := range refByIdx {
			if r.Partial || len(r.SHA256) < 16 {
				continue
			}
			if acpPreambleContainsCompleteFileBody(preamble, fmt.Sprintf("%d", r.ID), r.SHA256[:16]) {
				visibleFullBodySHA[r.SHA256] = true
			}
		}
	}

	for pi, p := range userParts {
		ref, hasTrustedRef := refByIdx[pi]
		if hasTrustedRef && !ref.Partial && ref.SHA256 != "" && p.Kind == provider.PartText {
			_, _, isReused := parseReusedFileTag(p.Text)
			if !isReused && isCompleteInlineFileTag(p.Text) {
				// Inline body already present in this turn -> mark full SHA visible so later reused copies stay reused!
				visibleFullBodySHA[ref.SHA256] = true
			} else if isReused && includeHistory && len(freshParts) > 0 && !visibleFullBodySHA[ref.SHA256] {
				if repl, ok := matchFreshUserPartExact(freshParts, pi, ref); ok {
					p = repl
					visibleFullBodySHA[ref.SHA256] = true
				}
			}
		} else if !hasTrustedRef && len(refByIdx) == 0 && includeHistory && len(freshParts) > 0 && p.Kind == provider.PartText {
			// Fallback when caller supplied FreshUserParts without explicit AttachmentRefs.
			if fileID, shaPrefix, isReused := parseReusedFileTag(p.Text); isReused {
				dedupKey := fileID + "|" + shaPrefix
				if !visibleFullBodySHA[dedupKey] && !acpPreambleContainsCompleteFileBody(preamble, fileID, shaPrefix) {
					if repl, ok := matchFreshUserPart(freshParts, pi, fileID, shaPrefix); ok {
						p = repl
						visibleFullBodySHA[dedupKey] = true
					}
				}
			} else if isCompleteInlineFileTag(p.Text) {
				id := extractTagAttr(p.Text, "id")
				sha := extractTagAttr(p.Text, "sha256")
				if id != "" || sha != "" {
					visibleFullBodySHA[id+"|"+sha] = true
				}
			}
		}

		switch p.Kind {
		case provider.PartText:
			if p.Text != "" {
				blk := acpContentBlock{Type: "text", Text: p.Text}
				turnBlocks = append(turnBlocks, blk)
				allBlocks = append(allBlocks, blk)
			}
		case provider.PartImage:
			if imgBlock, ok := encodeACPImageBlock(p.Image); ok {
				turnBlocks = append(turnBlocks, imgBlock)
				allBlocks = append(allBlocks, imgBlock)
			}
		}
	}
	return preamble, turnBlocks, allBlocks
}

// countACPBlocksUTF8Bytes sums UTF-8 byte length of all text blocks in blocks.
// countACPBlocksUTF8Bytes 统计一组 ACP 内容块中全部文本块的 UTF-8 字节总数。
func countACPBlocksUTF8Bytes(blocks []acpContentBlock) int {
	total := 0
	for _, b := range blocks {
		if b.Type == "text" {
			total += len(b.Text)
		}
	}
	return total
}

// acpBlocksToProviderParts converts ACP content blocks back into neutral provider.Parts for uniform token estimation.
// acpBlocksToProviderParts 将 ACP 内容块转为中立 provider.Part，供上层统一使用 capsule.EstimateMessagesTokens 计量。
func acpBlocksToProviderParts(blocks []acpContentBlock) []provider.Part {
	if len(blocks) == 0 {
		return nil
	}
	parts := make([]provider.Part, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, provider.Part{Kind: provider.PartText, Text: b.Text})
			}
		case "image":
			parts = append(parts, provider.Part{
				Kind:  provider.PartImage,
				Image: &provider.ImagePart{MimeType: b.MimeType},
			})
		}
	}
	return parts
}

// estimateACPBlocksTokens mirrors capsule.EstimateTokens conservatively for execution-time Layer 1 budget guards without importing core/capsule.
// estimateACPBlocksTokens 在 Layer 1 无反向依赖的前提下镜像保守 Token 估算，供发送前预算复核使用。
func estimateACPBlocksTokens(blocks []acpContentBlock) int {
	if len(blocks) == 0 {
		return 0
	}
	total := 4
	for _, b := range blocks {
		if b.Type == "image" {
			total += 512
			continue
		}
		if b.Type != "text" || b.Text == "" {
			continue
		}
		ascii, cjk, other := 0, 0, 0
		for _, r := range b.Text {
			switch {
			case r < 128:
				ascii++
			case (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3040 && r <= 0x30FF) || (r >= 0xAC00 && r <= 0xD7AF):
				cjk++
			default:
				other++
			}
		}
		est := (ascii+3)/4 + (cjk*3+1)/2 + (other+1)/2
		if est < 1 {
			est = 1
		}
		total += est
	}
	return total
}

// isCompleteInlineFileTag reports whether text is a complete non-reused <file ...>...</file> block.
// isCompleteInlineFileTag 判断文本块是否为完整的非复用内联附件正文块。
func isCompleteInlineFileTag(text string) bool {
	tr := strings.TrimSpace(text)
	if !strings.HasPrefix(tr, "<file ") || !strings.HasSuffix(tr, "</file>") {
		return false
	}
	end := strings.IndexByte(tr, '>')
	if end < 0 {
		return false
	}
	openTag := tr[:end+1]
	return !strings.HasSuffix(openTag, "/>") && !strings.Contains(openTag, `reused="true"`)
}

// acpPreambleContainsCompleteFileBody reports whether preamble retains a complete untruncated non-reused <file>...</file> body for fileID and shaPrefix.
// acpPreambleContainsCompleteFileBody 检查 64 KiB 历史前言中是否完整保留指定附件的非复用正文（同时要求 ID 与摘要匹配且闭合标签完整）。
func acpPreambleContainsCompleteFileBody(preamble, fileID, shaPrefix string) bool {
	if preamble == "" || fileID == "" || shaPrefix == "" {
		return false
	}
	search := preamble
	for {
		idx := strings.Index(search, "<file ")
		if idx < 0 {
			return false
		}
		rest := search[idx:]
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			return false
		}
		openTag := rest[:end+1]
		afterOpen := rest[end+1:]
		search = afterOpen
		if strings.HasSuffix(openTag, "/>") || strings.Contains(openTag, `reused="true"`) {
			continue
		}
		if strings.Contains(openTag, `id="`+fileID+`"`) && strings.Contains(openTag, `sha256="`+shaPrefix+`"`) {
			closeIdx := strings.Index(afterOpen, "</file>")
			if closeIdx < 0 {
				return false
			}
			// Guard against preamble truncation markers slicing inside the file body.
			bodySlice := afterOpen[:closeIdx]
			if strings.Contains(bodySlice, "... [earlier history truncated") {
				return false
			}
			return true
		}
	}
}

// matchFreshUserPartExact locates the inline-expanded fallback part for trusted ref at partIndex without ever substituting another attachment's filename (P1-2).
// matchFreshUserPartExact 按可信下标与完整摘要定位补发正文块，绝不把另一份不同文件名的附件张冠李戴覆盖当前位置。
func matchFreshUserPartExact(freshParts []provider.Part, partIndex int, ref provider.AgentAttachmentPartRef) (provider.Part, bool) {
	if partIndex >= 0 && partIndex < len(freshParts) && freshParts[partIndex].Kind == provider.PartText {
		txt := freshParts[partIndex].Text
		if isCompleteInlineFileTag(txt) &&
			strings.Contains(txt, fmt.Sprintf(`id="%d"`, ref.ID)) &&
			(len(ref.SHA256) < 16 || strings.Contains(txt, `sha256="`+ref.SHA256[:16]+`"`)) {
			return freshParts[partIndex], true
		}
	}
	return provider.Part{}, false
}

// isACPAppPromptUpdateMessage reports whether msg is a harness-emitted RoleDeveloper <prompt_update> message.
// isACPAppPromptUpdateMessage 判断消息是否为应用层发出的 RoleDeveloper <prompt_update> 更新块（绝不误伤用户正文或无关开发者消息）。
func isACPAppPromptUpdateMessage(msg provider.Message) bool {
	if msg.Role != provider.RoleDeveloper {
		return false
	}
	for _, p := range msg.Parts {
		if p.Kind == provider.PartText {
			tr := strings.TrimSpace(p.Text)
			if strings.HasPrefix(tr, "<prompt_update>") && strings.HasSuffix(tr, "</prompt_update>") {
				return true
			}
		}
	}
	return false
}

// filterACPAbsorbedPromptUpdates drops superseded app <prompt_update> messages before absorbedLen when opening a fresh session/new.
// filterACPAbsorbedPromptUpdates 在 ACP 新建会话（session/new）使用最新完整开场块时，过滤已被吸收的旧应用更新块，避免新旧规则冲突。
func filterACPAbsorbedPromptUpdates(history []provider.Message, absorbedLen int) []provider.Message {
	if absorbedLen <= 0 || len(history) == 0 {
		return history
	}
	out := make([]provider.Message, 0, len(history))
	for i, m := range history {
		if i < absorbedLen && isACPAppPromptUpdateMessage(m) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// parseReusedFileTag checks whether text is a self-closing <file id="..." ... reused="true" /> tag and extracts id and sha256 attribute values.
// parseReusedFileTag 识别自闭合附件复用标签并提取其中的 id 与 sha256 属性。
func parseReusedFileTag(text string) (string, string, bool) {
	tr := strings.TrimSpace(text)
	if !strings.HasPrefix(tr, "<file ") || !strings.HasSuffix(tr, "/>") || !strings.Contains(tr, `reused="true"`) {
		return "", "", false
	}
	return extractTagAttr(tr, "id"), extractTagAttr(tr, "sha256"), true
}

// extractTagAttr reads the value of attr="..." from an XML-like opening tag string.
// extractTagAttr 从类 XML 开标签文本中提取指定双引号属性值。
func extractTagAttr(tag, attr string) string {
	needle := attr + `="`
	idx := strings.Index(tag, needle)
	if idx < 0 {
		return ""
	}
	rest := tag[idx+len(needle):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// matchFreshUserPart finds the inline-expanded fallback part corresponding to a reused <file> tag at partIndex.
// matchFreshUserPart 按附件 ID/SHA 或原始槽位从 FreshFallback.UserParts 中定位需补发的内联附件正文块。
func matchFreshUserPart(freshParts []provider.Part, partIndex int, fileID, shaPrefix string) (provider.Part, bool) {
	if partIndex >= 0 && partIndex < len(freshParts) && freshParts[partIndex].Kind == provider.PartText {
		txt := freshParts[partIndex].Text
		if strings.HasPrefix(strings.TrimSpace(txt), "<file ") && !strings.Contains(txt, `reused="true"`) {
			if (fileID == "" || strings.Contains(txt, `id="`+fileID+`"`)) &&
				(shaPrefix == "" || strings.Contains(txt, `sha256="`+shaPrefix+`"`)) {
				return freshParts[partIndex], true
			}
		}
	}
	for _, fp := range freshParts {
		if fp.Kind != provider.PartText {
			continue
		}
		txt := fp.Text
		if !strings.HasPrefix(strings.TrimSpace(txt), "<file ") || strings.Contains(txt, `reused="true"`) {
			continue
		}
		if (fileID != "" && strings.Contains(txt, `id="`+fileID+`"`)) ||
			(shaPrefix != "" && strings.Contains(txt, `sha256="`+shaPrefix+`"`)) {
			return fp, true
		}
	}
	return provider.Part{}, false
}

// encodeACPImageBlock converts one provider.ImagePart into an ACP base64 image content block.
// encodeACPImageBlock 将单张 provider.ImagePart 编码为标准 ACP image 内容块。
func encodeACPImageBlock(img *provider.ImagePart) (acpContentBlock, bool) {
	if img == nil {
		return acpContentBlock{}, false
	}
	mime := strings.TrimSpace(img.MimeType)
	raw := img.Data
	if len(raw) == 0 && strings.TrimSpace(img.DataURL) != "" {
		if parsedMime, decoded, ok := provider.ParseDataURL(img.DataURL); ok {
			if mime == "" {
				mime = parsedMime
			}
			raw = decoded
		}
	}
	if len(raw) == 0 {
		return acpContentBlock{}, false
	}
	if mime == "" {
		mime = "image/png"
	}
	return acpContentBlock{
		Type:     "image",
		MimeType: mime,
		Data:     base64.StdEncoding.EncodeToString(raw),
	}, true
}

// extractRecentACPHistoryImageBlocks collects up to maxACPHistoryImages most recent historical images within maxACPHistoryImageBytes in chronological order.
// extractRecentACPHistoryImageBlocks 按时间顺序提取历史消息中最近的图片块（受张数与总字节预算双重约束），供新建 ACP 会话保留视觉上下文。
func extractRecentACPHistoryImageBlocks(history []provider.Message) []acpContentBlock {
	type picked struct {
		block acpContentBlock
		size  int
	}
	var rev []picked
	totalBytes := 0
	for i := len(history) - 1; i >= 0 && len(rev) < maxACPHistoryImages; i-- {
		parts := history[i].Parts
		for j := len(parts) - 1; j >= 0 && len(rev) < maxACPHistoryImages; j-- {
			if parts[j].Kind != provider.PartImage || parts[j].Image == nil {
				continue
			}
			blk, ok := encodeACPImageBlock(parts[j].Image)
			if !ok {
				continue
			}
			rawLen := (len(blk.Data) * 3) / 4
			if totalBytes+rawLen > maxACPHistoryImageBytes {
				continue
			}
			totalBytes += rawLen
			rev = append(rev, picked{block: blk, size: rawLen})
		}
	}
	if len(rev) == 0 {
		return nil
	}
	out := make([]acpContentBlock, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i].block
	}
	return out
}

// formatACPHistoryPreamble renders session instructions and prior same-session messages into a UTF-8 byte-bounded neutral transcript for a fresh ACP session.
// Deducts instructions length from maxACPHistoryTotalBytes and keeps newest messages (and tail prose on single-message overflow) so current user prompts are never truncated.
// formatACPHistoryPreamble 按 UTF-8 字节上限（扣除指令长度）渲染历史转录文本，优先保留最新轮次及单轮尾部正文结论，杜绝突破 ACP 180 KB 截断线。
func formatACPHistoryPreamble(instructions string, history []provider.Message) string {
	inst := strings.TrimSpace(instructions)
	histBudget := maxACPHistoryTotalBytes - len(inst) - 256
	if histBudget < 8*1024 {
		histBudget = 8 * 1024
	}
	type renderedMsg struct {
		text  string
		bytes int
	}
	rendered := make([]renderedMsg, 0, len(history))
	for _, msg := range history {
		body := formatACPHistoryMessage(msg)
		if body == "" {
			continue
		}
		roleLabel := "User"
		switch msg.Role {
		case provider.RoleSystem:
			roleLabel = "System"
		case provider.RoleDeveloper:
			roleLabel = "Developer"
		case provider.RoleAssistant:
			roleLabel = "Assistant"
		case provider.RoleTool:
			roleLabel = "Tool"
		}
		entry := "[" + roleLabel + "]\n" + body + "\n\n"
		rendered = append(rendered, renderedMsg{text: entry, bytes: len(entry)})
	}
	// Walk backwards so recent turns always fit inside the UTF-8 byte budget; older turns are omitted cleanly with a marker.
	usedBytes := 0
	startIdx := len(rendered)
	for i := len(rendered) - 1; i >= 0; i-- {
		if usedBytes+rendered[i].bytes > histBudget && startIdx < len(rendered) {
			break
		}
		usedBytes += rendered[i].bytes
		startIdx = i
	}
	var histBuf strings.Builder
	if startIdx > 0 {
		histBuf.WriteString(fmt.Sprintf("[... %d earlier message(s) omitted to stay within ACP context transfer budget ...]\n\n", startIdx))
	}
	for i := startIdx; i < len(rendered); i++ {
		if i == startIdx && rendered[i].bytes > histBudget {
			// Preserve the TAIL of a single oversized message so the assistant's final PartText conclusion survives instead of early tool dumps.
			histBuf.WriteString("[... earlier portion truncated ...]\n")
			histBuf.WriteString(trimACPTailUTF8Bytes(rendered[i].text, histBudget))
			histBuf.WriteString("\n\n")
			continue
		}
		histBuf.WriteString(rendered[i].text)
	}
	histText := strings.TrimSpace(histBuf.String())
	if inst == "" && histText == "" {
		return ""
	}
	var out strings.Builder
	if inst != "" {
		out.WriteString("[Session Instructions]\n")
		out.WriteString(inst)
		out.WriteString("\n\n")
	}
	if histText != "" {
		out.WriteString("[Prior conversation context in this same session — continue seamlessly from here]\n")
		out.WriteString(histText)
		out.WriteString("\n[End of prior conversation context — respond directly to the user's current message below]")
	}
	return strings.TrimSpace(out.String())
}

// formatACPHistoryMessage formats one prior provider.Message into lean plain text:
// preserves 100% of PartText prose replies while collapsing completed tool calls/results into a concise <=1 KiB manifest.
// formatACPHistoryMessage 将单条历史消息格式化为精简纯文本：完整保留全部正文回复，将已完成工具轨迹折叠为不超过 1 KiB 的工具清单，绝不回放旧工具大段原文。
func formatACPHistoryMessage(msg provider.Message) string {
	var prose []string
	var toolNames []string
	toolCounts := make(map[string]int)
	var targets []string
	seenTarget := make(map[string]bool)
	totalToolCalls := 0
	imgCount := 0

	for _, p := range msg.Parts {
		switch p.Kind {
		case provider.PartText:
			if t := strings.TrimSpace(p.Text); t != "" {
				prose = append(prose, t)
			}
		case provider.PartImage:
			imgCount++
		case provider.PartToolCall:
			if p.ToolCall != nil {
				name := strings.TrimSpace(p.ToolCall.Name)
				if name == "" {
					name = "tool"
				}
				totalToolCalls++
				if toolCounts[name] == 0 {
					toolNames = append(toolNames, name)
				}
				toolCounts[name]++
				if len(targets) < 8 {
					if target := extractACPHistoryToolTarget(p.ToolCall.Arguments); target != "" && !seenTarget[target] {
						seenTarget[target] = true
						targets = append(targets, target)
					}
				}
			}
		case provider.PartToolResult:
			if totalToolCalls == 0 && p.ToolResult != nil {
				name := strings.TrimSpace(p.ToolResult.Name)
				if name == "" {
					name = "tool"
				}
				if toolCounts[name] == 0 {
					toolNames = append(toolNames, name)
				}
				toolCounts[name]++
			}
		}
	}

	parts := make([]string, 0, len(prose)+2)
	if len(toolNames) > 0 {
		sort.Slice(toolNames, func(i, j int) bool {
			if toolCounts[toolNames[i]] != toolCounts[toolNames[j]] {
				return toolCounts[toolNames[i]] > toolCounts[toolNames[j]]
			}
			return toolNames[i] < toolNames[j]
		})
		countTotal := totalToolCalls
		if countTotal == 0 {
			for _, c := range toolCounts {
				countTotal += c
			}
		}
		var stats []string
		for i, name := range toolNames {
			if i >= 6 {
				stats = append(stats, fmt.Sprintf("+%d more", len(toolNames)-6))
				break
			}
			stats = append(stats, fmt.Sprintf("%s x%d", name, toolCounts[name]))
		}
		var mb strings.Builder
		mb.WriteString(fmt.Sprintf("[Tools used (%d): %s", countTotal, strings.Join(stats, ", ")))
		if len(targets) > 0 {
			mb.WriteString(" — ")
			mb.WriteString(strings.Join(targets, "; "))
		}
		mb.WriteString("]")
		manifest := mb.String()
		if len(manifest) > maxACPHistoryToolManifestBytes {
			manifest = trimACPPrefixUTF8Bytes(manifest, maxACPHistoryToolManifestBytes-6) + "...]"
		}
		parts = append(parts, manifest)
	}
	parts = append(parts, prose...)
	if imgCount > 0 {
		parts = append(parts, fmt.Sprintf("[%d image attachment(s) from earlier turn]", imgCount))
	}
	return strings.Join(parts, "\n")
}

// extractACPHistoryToolTarget extracts a compact target label (title, path, or command) from JSON tool args for history manifests.
// extractACPHistoryToolTarget 从历史工具 JSON 参数中提取简短可读的文件路径、标题或命令标签。
func extractACPHistoryToolTarget(rawArgs string) string {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal([]byte(trimmed), &obj) != nil {
		return ""
	}
	for _, key := range []string{"_title", "path", "Path", "file_path", "target_file", "CommandLine", "command", "query"} {
		if v, ok := obj[key]; ok {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
				if s != "" {
					if len(s) > 64 {
						s = trimACPPrefixUTF8Bytes(s, 64) + "…"
					}
					return s
				}
			}
		}
	}
	return ""
}

// isACPSessionInvalidError reports whether an ACP RPC error indicates the remote session UUID no longer exists or is unusable.
// isACPSessionInvalidError 判断 ACP RPC 错误是否明确指向远端会话失效或不存在（区别于用户手动 Stop 或瞬态超时）。
func isACPSessionInvalidError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "session not found") ||
		strings.Contains(msg, "unknown session") ||
		strings.Contains(msg, "invalid session") ||
		strings.Contains(msg, "session expired") ||
		strings.Contains(msg, "session closed")
}

// trimACPPrefixUTF8Bytes returns the UTF-8 valid leading slice of s within maxBytes bytes.
// trimACPPrefixUTF8Bytes 按 UTF-8 字节上限安全截取字符串前缀，绝不腰斩多字节字符。
func trimACPPrefixUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// trimACPTailUTF8Bytes returns the UTF-8 valid trailing slice of s within maxBytes bytes.
// trimACPTailUTF8Bytes 按 UTF-8 字节上限安全截取字符串尾部，避免截断多字节中文字符。
func trimACPTailUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// wrapACPError converts an ACP JSON-RPC or transport failure into a normalized provider.Error.
// wrapACPError 将 ACP RPC 或管道异常包装为统一的 provider.Error。
func wrapACPError(origin string, requestSent bool, stage string, err error) error {
	return &provider.Error{
		Kind:        provider.ErrProvider,
		Provider:    origin,
		Message:     fmt.Sprintf("acp %s failed: %v", stage, err),
		RequestSent: requestSent,
		Cause:       err,
	}
}

//endregion -----------------------------------------------------------------
