/*
    WITTYCODE APPLICATION

	Stateless standard ACP JSON-RPC 2.0 protocol translation layer

    File    : core/provider/acp/protocol.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 16:08
	Note	: Translates initialize/session/prompt/session/update to ModelData and forwards permissions upward via InteractFunc.
*/

package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"wittycode/core/provider"
)

// region Structs -----------------------------------------------------------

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

// acpTurnMetrics tracks live streamed character counts and reported ACP context/usage snapshots across one turn.
// acpTurnMetrics 汇总单轮 ACP 对话的流式输出字符统计与代理上报的上下文及用量快照。
type acpTurnMetrics struct {
	textChars     int
	reasonChars   int
	contextUsed   int
	contextWindow int
	hasUsage      bool
	usage         provider.Usage
}

// acpCancelParams encodes the ACP session/cancel notification payload.
// acpCancelParams 编码向外部代理发送的 session/cancel 取消通知。
type acpCancelParams struct {
	SessionID string `json:"sessionId"`
}

// acpSessionUpdateParams decodes streaming session/update notifications from an ACP agent.
// Content uses json.RawMessage because message/thought chunks encode an object while tool_call/tool_call_update encode an array.
// acpSessionUpdateParams 解码外部 ACP 代理推送的 session/update 流式更新通知（Content 使用 json.RawMessage 以同时兼容文本块对象与工具输出数组）。
type acpSessionUpdateParams struct {
	SessionID string `json:"sessionId"`
	Update    *struct {
		SessionUpdate string          `json:"sessionUpdate"`
		Content       json.RawMessage `json:"content,omitempty"`
		Entries       json.RawMessage `json:"entries,omitempty"`
		ToolCallID    string          `json:"toolCallId"`
		Title         string          `json:"title"`
		Kind          string          `json:"kind"`
		Status        string          `json:"status"`
		RawInput      json.RawMessage `json:"rawInput"`
		RawOutput     json.RawMessage `json:"rawOutput"`
		Used          int             `json:"used"`
		Size          int             `json:"size"`
		Usage         *acpUsageFields `json:"usage,omitempty"`
		Meta          json.RawMessage `json:"_meta,omitempty"`
	} `json:"update"`
}

// acpPermissionParams decodes an incoming session/request_permission reverse RPC request.
// acpPermissionParams 解码代理反向发起的 session/request_permission 审批请求。
type acpPermissionParams struct {
	SessionID string `json:"sessionId"`
	ToolCall  *struct {
		ToolCallID string `json:"toolCallId"`
		Title      string `json:"title"`
		Kind       string `json:"kind"`
	} `json:"toolCall"`
	Options []struct {
		OptionID string `json:"optionId"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
	} `json:"options"`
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
// region Functions ---------------------------------------------------------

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
	origin := "acp:" + profile.ID
	em := provider.NewEmitter(origin, emit)

	var emitMu sync.Mutex
	var emitErr error
	var metrics acpTurnMetrics
	var acceptUpdates atomic.Bool
	recordEmitErr := func(err error) {
		if err != nil && emitErr == nil {
			emitErr = err
		}
	}

	onNotify := func(method string, params json.RawMessage) {
		if method != "session/update" || !acceptUpdates.Load() {
			return
		}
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
		return handleACPReverseRequest(rCtx, method, params, onInteract)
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

	// 2. Strictly separate localSessionId from remoteAcpSessionId:
	//    - Only resume a previously returned remote ACP UUID when profile, cwd, and prior message count match (zero 10s failed session/load on local IDs).
	//    - Prefer lightweight session/resume over history-replaying session/load; drop replay updates until session/prompt starts.
	//    - Otherwise open a fresh session/new and inject sanitized same-session history once ahead of the user prompt.
	cwd := strings.TrimSpace(req.WorkingDir)
	if cwd == "" {
		if wd, wdErr := os.Getwd(); wdErr == nil && strings.TrimSpace(wd) != "" {
			cwd = wd
		} else {
			cwd = "."
		}
	}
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
			}
			loadCancel()
		}
	}

	if !resumed {
		initialWireModel := h.resolveWireModel(profile.ID, modelOverride, req.Effort, nil)
		if err := rpc.Call(ctx, "session/new", acpSessionNewParams{
			CWD:        cwd,
			MCPServers: []any{},
			Model:      initialWireModel,
		}, &sessionMeta); err != nil {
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
			if setErr := rpc.Call(ctx, "session/set_config_option", acpSessionSetConfigOptionParams{
				SessionID: sessionID,
				ConfigID:  "model",
				Value:     finalWireModel,
			}, &setRes); setErr == nil && len(setRes.ConfigOptions) > 0 {
				activeOpts = setRes.ConfigOptions
			}
		}
		if sessionID != "" && req.Effort != provider.EffortDefault {
			if wireEffort, ok := matchConfigThoughtLevel(activeOpts, req.Effort); ok &&
				!strings.EqualFold(configOptionCurrentValue(activeOpts, "thought_level"), wireEffort) {
				_ = rpc.Call(ctx, "session/set_config_option", acpSessionSetConfigOptionParams{
					SessionID: sessionID,
					ConfigID:  "thought_level",
					Value:     wireEffort,
				}, nil)
			}
		}
	} else if finalWireModel != "" && sessionID != "" &&
		(sessionMeta.Models == nil || !strings.EqualFold(sessionMeta.Models.CurrentModelID, finalWireModel)) {
		// Best-effort standard ACP session/set_model; ignore if the agent does not expose it.
		_ = rpc.Call(ctx, "session/set_model", acpSessionSetModelParams{
			SessionID: sessionID,
			ModelID:   finalWireModel,
		}, nil)
	}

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

	// 3. Execute session/prompt and await turn completion.
	// When opening a fresh session/new (e.g. cross-model switch into ACP or stateless CLI turn),
	// prepend sanitized prior conversation history so the ACP agent sees the same-session context;
	// skip history injection when session/load actually resumed native agent state to avoid duplication.
	var promptRes acpPromptResult
	promptErr := rpc.Call(ctx, "session/prompt", acpPromptParams{
		SessionID: sessionID,
		Prompt:    buildACPPromptBlocks(req, !resumed),
	}, &promptRes)
	close(cancelDone)

	emitMu.Lock()
	defer emitMu.Unlock()
	if emitErr != nil {
		return emitErr
	}
	if promptErr != nil {
		if provider.IsGracefulSteerCanceled(ctx) {
			if sessionID != "" {
				h.saveRemoteSession(req.SessionID, profile.ID, cwd, sessionID, priorMsgCount+2)
			}
		} else {
			h.clearRemoteSession(req.SessionID)
		}
		return wrapACPError(origin, true, "session/prompt", promptErr)
	}
	if sessionID != "" {
		h.saveRemoteSession(req.SessionID, profile.ID, cwd, sessionID, priorMsgCount+2)
	}

	stopReason := strings.TrimSpace(promptRes.StopReason)
	if stopReason == "" {
		stopReason = "end_turn"
	}
	if finalUsage, ok := finalizeACPUsage(&metrics, promptRes.Usage, promptRes.Meta); ok {
		em.SetUsage(finalUsage)
	}
	return em.Finish(provider.FinishInfo{
		ResponseID: sessionID,
		StopReason: stopReason,
	})
}

// probeACPModels performs ACP initialize + session/new over stdio to collect advertised models without running a prompt.
// probeACPModels 通过标准 ACP initialize + session/new 握手探测外部代理支持的模型清单（兼容 availableModels 与 Devin configOptions）。
func probeACPModels(
	ctx context.Context,
	h *Host,
	profile Profile,
	stdout io.ReadCloser,
	stdin io.WriteCloser,
	getCLIMeta func() map[string]devinCLIMeta,
) ([]provider.ModelInfo, error) {
	rpc := provider.NewRPCClient(stdout, stdin, nil, nil)
	defer func() { _ = rpc.Close() }()

	var initRes acpInitializeResult
	if err := rpc.Call(ctx, "initialize", acpInitializeParams{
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
	}, &initRes); err != nil {
		return nil, err
	}

	probeCWD := "."
	if strings.EqualFold(profile.ID, "devin") {
		// Isolate Devin's scratch model probe in a clean temp directory so it never indexes the active workspace.
		scratchDir := filepath.Join(os.TempDir(), "wittycode-devin-probe")
		if mkErr := os.MkdirAll(scratchDir, 0o755); mkErr == nil {
			probeCWD = scratchDir
		}
	} else if wd, wdErr := os.Getwd(); wdErr == nil && strings.TrimSpace(wd) != "" {
		probeCWD = wd
	}
	var newRes acpSessionNewResult
	if err := rpc.Call(ctx, "session/new", acpSessionNewParams{
		CWD:        probeCWD,
		MCPServers: []any{},
	}, &newRes); err != nil {
		return nil, err
	}
	probeSID := strings.TrimSpace(newRes.SessionID)
	if probeSID != "" {
		defer func() {
			delCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = rpc.Call(delCtx, "session/delete", acpSessionDeleteParams{SessionID: probeSID}, nil)
		}()
	}

	if rawModels := extractRawACPModels(newRes); len(rawModels) > 0 {
		folded, variants := buildFoldedACPModels(profile, rawModels)
		h.setEffortVariants(profile.ID, variants)
		return folded, nil
	}

	if hasConfigOption(newRes.ConfigOptions, "model") {
		var cliMeta map[string]devinCLIMeta
		if getCLIMeta != nil {
			cliMeta = getCLIMeta()
		}
		return probeConfigOptionModels(ctx, rpc, profile, probeSID, newRes.ConfigOptions, cliMeta), nil
	}
	return nil, nil
}

// probeConfigOptionModels extracts Devin-style configOptions models and reads per-model thought_level selections.
// probeConfigOptionModels 从 Devin 风格 configOptions 提取账号可用模型（过滤 fusion-* 组合）并探测各模型真实思考档位。
func probeConfigOptionModels(
	ctx context.Context,
	rpc *provider.RPCClient,
	profile Profile,
	sessionID string,
	initialOpts []acpConfigOption,
	cliMeta map[string]devinCLIMeta,
) []provider.ModelInfo {
	modelOpt := findConfigOption(initialOpts, "model")
	if modelOpt == nil || len(modelOpt.Options) == 0 {
		return nil
	}

	type rawEntry struct {
		id                string
		name              string
		supportsImages    bool
		hasSupportsImages bool
	}
	entries := make([]rawEntry, 0, len(modelOpt.Options))
	seen := make(map[string]struct{}, len(modelOpt.Options))
	for _, ch := range modelOpt.Options {
		val := strings.TrimSpace(ch.Value)
		if val == "" || strings.HasPrefix(strings.ToLower(val), "fusion-") {
			continue
		}
		if _, dup := seen[val]; dup {
			continue
		}
		seen[val] = struct{}{}
		name := strings.TrimSpace(ch.Name)
		if name == "" {
			name = val
		}
		supportsImages := true
		hasSupportsImages := false
		if ch.Meta != nil && ch.Meta.SupportsImages != nil {
			supportsImages = *ch.Meta.SupportsImages
			hasSupportsImages = true
		}
		entries = append(entries, rawEntry{
			id:                val,
			name:              name,
			supportsImages:    supportsImages,
			hasSupportsImages: hasSupportsImages,
		})
	}

	type thoughtSpec struct {
		efforts       []provider.Effort
		defaultEffort provider.Effort
		probed        bool
	}
	levels := make(map[string]thoughtSpec, len(entries))
	// Seed the initially selected model's thought_level directly from session/new without an extra RPC.
	if curModel := strings.TrimSpace(modelOpt.CurrentValue); curModel != "" {
		effs, defEff := extractConfigThoughtLevels(initialOpts)
		levels[curModel] = thoughtSpec{efforts: effs, defaultEffort: defEff, probed: true}
	}

	// Probe each remaining model's genuine thought_level via session/set_config_option while leaving >=3s for cleanup.
	if sessionID != "" {
		for _, entry := range entries {
			if _, ok := levels[entry.id]; ok {
				continue
			}
			if deadline, hasDeadline := ctx.Deadline(); hasDeadline && time.Until(deadline) < 3*time.Second {
				break
			}
			if ctx.Err() != nil {
				break
			}
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var setRes acpSessionSetConfigOptionResult
			err := rpc.Call(callCtx, "session/set_config_option", acpSessionSetConfigOptionParams{
				SessionID: sessionID,
				ConfigID:  "model",
				Value:     entry.id,
			}, &setRes)
			cancel()
			if err != nil {
				continue
			}
			if len(setRes.ConfigOptions) > 0 {
				effs, defEff := extractConfigThoughtLevels(setRes.ConfigOptions)
				levels[entry.id] = thoughtSpec{efforts: effs, defaultEffort: defEff, probed: true}
			}
		}
	}

	out := make([]provider.ModelInfo, 0, len(entries))
	for _, entry := range entries {
		known := lookupDevinCLIMeta(entry.id, cliMeta)
		spec := levels[entry.id]
		display := cleanDevinDisplayName(entry.id, entry.name, spec.efforts, spec.defaultEffort, known.FamilyLabel)
		info := provider.EnrichModelInfo(provider.ModelInfo{
			ID:           fmt.Sprintf("acp:%s:%s", profile.ID, entry.id),
			NativeID:     entry.id,
			DisplayName:  display,
			ProviderID:   "acp:" + profile.ID,
			ProviderName: profile.Name,
			Kind:         provider.BackendACP,
			Caps: provider.Capabilities{
				ContextWindow: known.ContextWindow,
				MaxOutput:     known.MaxOutput,
				Images:        entry.supportsImages,
				Tools:         true,
				Efforts:       spec.efforts,
				DefaultEffort: spec.defaultEffort,
			},
		})
		// Respect Devin's explicit capability flags when reported (do not let builtin specs overwrite them).
		if entry.hasSupportsImages {
			info.Caps.Images = entry.supportsImages
		}
		if spec.probed && len(spec.efforts) == 0 {
			info.Caps.Efforts = nil
			info.Caps.DefaultEffort = provider.EffortDefault
		}
		out = append(out, info)
	}
	return out
}

// findConfigOption returns the first acpConfigOption with matching id, or nil when absent.
// findConfigOption 按 id 查找 configOptions 中的目标配置项。
func findConfigOption(opts []acpConfigOption, id string) *acpConfigOption {
	for i := range opts {
		if opts[i].ID == id {
			return &opts[i]
		}
	}
	return nil
}

// hasConfigOption reports whether opts contains a config option with matching id and at least one choice.
// hasConfigOption 判断 configOptions 中是否包含指定 id 且非空的可选配置项。
func hasConfigOption(opts []acpConfigOption, id string) bool {
	opt := findConfigOption(opts, id)
	return opt != nil && len(opt.Options) > 0
}

// configOptionCurrentValue returns the trimmed currentValue of the named configOption.
// configOptionCurrentValue 返回指定 configOption 当前选中的配置值。
func configOptionCurrentValue(opts []acpConfigOption, id string) string {
	opt := findConfigOption(opts, id)
	if opt == nil {
		return ""
	}
	return strings.TrimSpace(opt.CurrentValue)
}

// extractConfigThoughtLevels decodes normalized supported efforts and default effort from Devin's thought_level configOption.
// extractConfigThoughtLevels 从 Devin 的 thought_level 配置项提取该模型真实支持的思考档位与默认档位。
func extractConfigThoughtLevels(opts []acpConfigOption) ([]provider.Effort, provider.Effort) {
	opt := findConfigOption(opts, "thought_level")
	if opt == nil || len(opt.Options) == 0 {
		return nil, provider.EffortDefault
	}
	rawVals := make([]string, 0, len(opt.Options))
	for _, ch := range opt.Options {
		if v := strings.TrimSpace(ch.Value); v != "" {
			rawVals = append(rawVals, v)
		}
	}
	efforts := provider.ParseEfforts(rawVals)
	def := provider.NormalizeEffort(opt.CurrentValue)
	if len(efforts) > 0 && def != provider.EffortDefault {
		def = provider.ClampEffort(def, efforts)
	}
	return efforts, def
}

// matchConfigThoughtLevel maps a normalized provider.Effort back to the exact wire value advertised in thought_level options.
// matchConfigThoughtLevel 将规范化的 provider.Effort 映射回 Devin thought_level 下拉项对应的精确协议值（如 off -> none）。
func matchConfigThoughtLevel(opts []acpConfigOption, requested provider.Effort) (string, bool) {
	opt := findConfigOption(opts, "thought_level")
	if opt == nil || len(opt.Options) == 0 {
		return "", false
	}
	efforts, _ := extractConfigThoughtLevels(opts)
	target := requested
	if len(efforts) > 0 {
		target = provider.ClampEffort(requested, efforts)
	}
	for _, ch := range opt.Options {
		val := strings.TrimSpace(ch.Value)
		if val != "" && provider.NormalizeEffort(val) == target {
			return val, true
		}
	}
	return "", false
}

// lookupDevinCLIMeta finds exact model_uid metadata or falls back to the longest matching family slug prefix.
// lookupDevinCLIMeta 优先按精确 model_uid 查找 Devin CLI 元数据，未命中时回退到最长匹配的家族 slug 前缀。
func lookupDevinCLIMeta(modelID string, info map[string]devinCLIMeta) devinCLIMeta {
	if len(info) == 0 {
		return devinCLIMeta{}
	}
	if exact, ok := info[modelID]; ok {
		return exact
	}
	bestSlug := ""
	for slug := range info {
		if strings.HasPrefix(modelID, slug+"-") && len(slug) > len(bestSlug) {
			bestSlug = slug
		}
	}
	if bestSlug != "" {
		return info[bestSlug]
	}
	return devinCLIMeta{}
}

// cleanDevinDisplayName removes a trailing repeated default effort word (e.g. "Claude Opus 5.5 Medium" -> "Claude Opus 5.5") when appropriate.
// cleanDevinDisplayName 在 Devin 模型名末尾重复拼接默认思考等级时将其清理为干净的家族显示名。
func cleanDevinDisplayName(modelID, name string, efforts []provider.Effort, def provider.Effort, familyLabel string) string {
	if def == provider.EffortDefault || name == modelID || len(efforts) == 0 {
		return name
	}
	hasDef := false
	for _, ef := range efforts {
		if ef == def {
			hasDef = true
			break
		}
	}
	if !hasDef {
		return name
	}
	trimmed := strings.TrimSpace(name)
	lastSpace := strings.LastIndexAny(trimmed, " \t")
	if lastSpace <= 0 {
		return name
	}
	base := strings.TrimSpace(trimmed[:lastSpace])
	tail := strings.TrimSpace(trimmed[lastSpace+1:])
	if base == "" || provider.NormalizeEffort(tail) != def {
		return name
	}
	if familyLabel != "" && strings.EqualFold(strings.Join(strings.Fields(trimmed), " "), strings.Join(strings.Fields(familyLabel), " ")) {
		return name
	}
	return base
}

// extractRawACPModels returns the raw availableModels list from either nested models.availableModels or top-level availableModels.
// extractRawACPModels 从 session/new 响应的嵌套或顶层字段中提取原始可用模型列表。
func extractRawACPModels(res acpSessionNewResult) []acpAvailableModel {
	if res.Models != nil && len(res.Models.AvailableModels) > 0 {
		return res.Models.AvailableModels
	}
	if len(res.AvailableModels) > 0 {
		return res.AvailableModels
	}
	return nil
}

// buildFoldedACPModels converts raw ACP availableModels into enriched ModelInfo entries and folds per-effort model variants.
// buildFoldedACPModels 将原始 ACP 模型列表转换为标准 ModelInfo，并自动折叠以思考等级拆分的模型变体。
func buildFoldedACPModels(profile Profile, rawModels []acpAvailableModel) ([]provider.ModelInfo, map[string]map[provider.Effort]string) {
	seen := make(map[string]struct{}, len(rawModels))
	unfolded := make([]provider.ModelInfo, 0, len(rawModels))
	for _, rm := range rawModels {
		native := strings.TrimSpace(rm.ModelID)
		if native == "" {
			native = strings.TrimSpace(rm.ID)
		}
		if native == "" {
			continue
		}
		if _, dup := seen[native]; dup {
			continue
		}
		seen[native] = struct{}{}

		display := strings.TrimSpace(rm.Name)
		if display == "" {
			display = strings.TrimSpace(rm.DisplayName)
		}
		if display == "" {
			display = native
		}
		caps := provider.Capabilities{
			Images: true,
			Tools:  true,
		}
		if rm.Meta != nil && rm.Meta.Factory != nil {
			for _, rawEff := range rm.Meta.Factory.SupportedReasoningEfforts {
				ef := provider.NormalizeEffort(rawEff)
				if ef != provider.EffortDefault {
					caps.Efforts = append(caps.Efforts, ef)
				}
			}
			if defEff := provider.NormalizeEffort(rm.Meta.Factory.DefaultReasoningEffort); defEff != provider.EffortDefault {
				caps.DefaultEffort = defEff
			}
		}
		unfolded = append(unfolded, provider.ModelInfo{
			ID:           "acp:" + profile.ID + ":" + native,
			NativeID:     native,
			DisplayName:  display,
			ProviderID:   "acp:" + profile.ID,
			ProviderName: profile.Name,
			Kind:         provider.BackendACP,
			Caps:         caps,
		})
	}
	return FoldModelInfos(profile.ID, unfolded)
}

// FoldModelInfos collapses effort-suffixed ACP model entries (e.g. "Gemini 4 Neon (High)/(XHigh)/(Medium)/(Low)")
// into single canonical models with populated Caps.Efforts, while returning the baseNativeID -> effort -> rawWireID map.
// FoldModelInfos 将按思考等级拆分为多个独立模型 ID 的 ACP 模型条目（如 AGY 的 High/XHigh/Medium/Low）归并为单一逻辑模型，
// 并返回基础模型 ID 与各思考等级对应的底层线缆 modelId 映射表；非思考等级后缀（如 Orchestrator (Neon)）保持原样不误合并。
func FoldModelInfos(profileID string, models []provider.ModelInfo) ([]provider.ModelInfo, map[string]map[provider.Effort]string) {
	if len(models) == 0 {
		return nil, nil
	}
	normProfile := strings.ToLower(strings.TrimSpace(profileID))
	if normProfile == "devin" {
		// Devin models carry explicit configOptions thought_level and image flags; never fold or overwrite them on cache reload.
		out := make([]provider.ModelInfo, len(models))
		copy(out, models)
		return out, nil
	}
	type parsedItem struct {
		orig       provider.ModelInfo
		native     string
		baseNative string
		baseDisp   string
		effort     provider.Effort
		strongPair bool
		key        string
	}
	type groupBucket struct {
		baseNative string
		baseDisp   string
		template   provider.ModelInfo
		efforts    map[provider.Effort]string
		strongAny  bool
		items      []parsedItem
	}

	parsed := make([]parsedItem, 0, len(models))
	groups := make(map[string]*groupBucket)
	order := make([]string, 0, len(models))

	for _, m := range models {
		native := strings.TrimSpace(m.NativeID)
		if native == "" {
			_, native = parseACPModelID(m.ID)
		}
		item := parsedItem{orig: m, native: native}
		// Only consider entries that do not already declare explicit multi-effort capabilities via ACP metadata.
		if len(m.Caps.Efforts) == 0 {
			if baseNat, baseDisp, eff, strong := parseACPEffortVariant(native, m.DisplayName); eff != provider.EffortDefault && baseNat != "" {
				item.baseNative = baseNat
				item.baseDisp = baseDisp
				item.effort = eff
				item.strongPair = strong
				item.key = strings.ToLower(baseNat)
			}
		}
		parsed = append(parsed, item)
		if item.key != "" {
			b, ok := groups[item.key]
			if !ok {
				b = &groupBucket{
					baseNative: item.baseNative,
					baseDisp:   item.baseDisp,
					template:   m,
					efforts:    make(map[provider.Effort]string),
				}
				groups[item.key] = b
				order = append(order, item.key)
			}
			b.items = append(b.items, item)
			if _, exists := b.efforts[item.effort]; !exists {
				b.efforts[item.effort] = item.native
			}
			if item.strongPair {
				b.strongAny = true
			}
			if b.baseDisp == "" && item.baseDisp != "" {
				b.baseDisp = item.baseDisp
			}
		}
	}

	emittedGroup := make(map[string]bool, len(groups))
	variants := make(map[string]map[provider.Effort]string)
	out := make([]provider.ModelInfo, 0, len(models))

	for _, item := range parsed {
		if item.key == "" {
			out = append(out, provider.EnrichModelInfo(item.orig))
			continue
		}
		b := groups[item.key]
		shouldFold := len(b.efforts) >= 2 || b.strongAny
		if !shouldFold {
			out = append(out, provider.EnrichModelInfo(item.orig))
			continue
		}
		if emittedGroup[item.key] {
			continue
		}
		emittedGroup[item.key] = true

		effList := make([]provider.Effort, 0, len(b.efforts))
		for ef := range b.efforts {
			effList = append(effList, ef)
		}
		sortACPEffortsAsc(effList)

		defEff := chooseDefaultACPEffort(effList)
		folded := b.template
		folded.NativeID = b.baseNative
		folded.ID = "acp:" + normProfile + ":" + b.baseNative
		if b.baseDisp != "" {
			folded.DisplayName = b.baseDisp
		}
		folded.Caps.Efforts = effList
		folded.Caps.DefaultEffort = defEff
		out = append(out, provider.EnrichModelInfo(folded))

		cpMap := make(map[provider.Effort]string, len(b.efforts))
		for ef, rawID := range b.efforts {
			cpMap[ef] = rawID
		}
		variants[item.key] = cpMap
	}
	_ = order
	return out, variants
}

// parseACPEffortVariant extracts an optional trailing reasoning effort from nativeID ("...-xhigh") and/or displayName ("... (XHigh)").
// parseACPEffortVariant 从原始 ACP 模型 ID 或展示名末尾识别标准思考等级后缀，非思考等级括号后缀（如 Neon/Carbon/Argon）严格忽略。
func parseACPEffortVariant(nativeID, displayName string) (baseNative, baseDisplay string, eff provider.Effort, strong bool) {
	nat := strings.TrimSpace(nativeID)
	disp := strings.TrimSpace(displayName)

	var idBase string
	idEff := provider.EffortDefault
	if idx := strings.LastIndexAny(nat, "-_:/"); idx > 0 && idx < len(nat)-1 {
		cand := provider.NormalizeEffort(nat[idx+1:])
		if cand != provider.EffortDefault {
			idBase = strings.TrimSpace(nat[:idx])
			idEff = cand
		}
	}

	var dispBase string
	dispEff := provider.EffortDefault
	if strings.HasSuffix(disp, ")") {
		if open := strings.LastIndexByte(disp, '('); open > 0 {
			inner := strings.TrimSpace(disp[open+1 : len(disp)-1])
			cand := provider.NormalizeEffort(inner)
			if cand != provider.EffortDefault {
				dispBase = strings.TrimSpace(disp[:open])
				dispEff = cand
			}
		}
	}

	switch {
	case idEff != provider.EffortDefault && dispEff != provider.EffortDefault:
		if idEff != dispEff {
			return "", "", provider.EffortDefault, false
		}
		return idBase, dispBase, idEff, true
	case idEff != provider.EffortDefault:
		cleanDisp := disp
		if cleanDisp == "" || strings.EqualFold(cleanDisp, nat) {
			cleanDisp = idBase
		}
		return idBase, cleanDisp, idEff, false
	case dispEff != provider.EffortDefault:
		return slugifyACPModelName(dispBase), dispBase, dispEff, false
	default:
		return "", "", provider.EffortDefault, false
	}
}

// slugifyACPModelName builds a deterministic ASCII slug when an ACP agent uses opaque IDs with "(Effort)" display names.
// slugifyACPModelName 在 ACP 代理采用不透明模型 ID 且仅在展示名标注思考等级时生成稳定的基础模型标识。
func slugifyACPModelName(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// sortACPEffortsAsc orders canonical Effort values from lowest intensity (off) to highest (max).
// sortACPEffortsAsc 按思考强度从低到高对标准 Effort 列表排序。
func sortACPEffortsAsc(efforts []provider.Effort) {
	rank := func(e provider.Effort) int {
		switch e {
		case provider.EffortOff:
			return 0
		case provider.EffortMinimal:
			return 1
		case provider.EffortLow:
			return 2
		case provider.EffortMedium:
			return 3
		case provider.EffortHigh:
			return 4
		case provider.EffortXHigh:
			return 5
		case provider.EffortMax:
			return 6
		default:
			return 99
		}
	}
	sort.Slice(efforts, func(i, j int) bool {
		return rank(efforts[i]) < rank(efforts[j])
	})
}

// chooseDefaultACPEffort selects the default reasoning effort for a folded ACP model (preferring medium -> high -> first available).
// chooseDefaultACPEffort 为归并后的 ACP 模型挑选默认思考等级（优先 medium，其次 high，再回落首个可用等级）。
func chooseDefaultACPEffort(sorted []provider.Effort) provider.Effort {
	for _, pref := range []provider.Effort{provider.EffortMedium, provider.EffortHigh, provider.EffortLow} {
		for _, e := range sorted {
			if e == pref {
				return e
			}
		}
	}
	if len(sorted) > 0 {
		return sorted[0]
	}
	return provider.EffortDefault
}

// pickVariantForEffort resolves the exact raw ACP modelId matching requested effort, clamping cleanly to the nearest supported tier.
// pickVariantForEffort 根据目标思考等级从变体映射表中挑选最匹配的底层 ACP modelId，超界时平滑钳位至最接近的可用档位。
func pickVariantForEffort(effMap map[provider.Effort]string, requested provider.Effort) string {
	if requested != provider.EffortDefault {
		if raw, ok := effMap[requested]; ok && raw != "" {
			return raw
		}
	}
	supported := make([]provider.Effort, 0, len(effMap))
	for ef := range effMap {
		supported = append(supported, ef)
	}
	sortACPEffortsAsc(supported)
	if requested != provider.EffortDefault {
		clamped := provider.ClampEffort(requested, supported)
		if raw, ok := effMap[clamped]; ok && raw != "" {
			return raw
		}
	}
	def := chooseDefaultACPEffort(supported)
	if raw, ok := effMap[def]; ok && raw != "" {
		return raw
	}
	for _, ef := range supported {
		if raw := effMap[ef]; raw != "" {
			return raw
		}
	}
	return ""
}

// applyACPUpdate maps one ACP session/update notification into StreamEmitter calls and updates turn telemetry.
// applyACPUpdate 将单条 ACP session/update 通知映射为统一 StreamEmitter 事件，并记录上下文窗口与 Token 计量。
func applyACPUpdate(em *provider.StreamEmitter, upd acpSessionUpdateParams, metrics *acpTurnMetrics) error {
	u := upd.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		cType, cText := decodeACPTextContent(u.Content)
		if cText != "" {
			if isACPThoughtContentType(cType) {
				if metrics != nil {
					metrics.reasonChars += len([]rune(cText))
				}
				return em.PushReasoning("acp_rsn", cText)
			}
			if metrics != nil {
				metrics.textChars += len([]rune(cText))
			}
			return em.PushText("acp_msg", cText)
		}
	case "agent_thought_chunk", "thought_chunk", "reasoning_chunk":
		_, cText := decodeACPTextContent(u.Content)
		if cText != "" {
			if metrics != nil {
				metrics.reasonChars += len([]rune(cText))
			}
			return em.PushReasoning("acp_rsn", cText)
		}
	case "usage_update":
		if metrics != nil {
			recordACPUsageUpdate(metrics, u.Used, u.Size, u.Usage, u.Meta)
			if metrics.hasUsage {
				em.SetUsage(metrics.usage)
			}
		}
	case "plan":
		entriesRaw := strings.TrimSpace(string(u.Entries))
		if entriesRaw != "" && entriesRaw != "null" {
			return em.EmitToolProgress(provider.ToolProgress{
				CallID: "acp:plan",
				Name:   "plan",
				Status: "completed",
				Title:  "Plan",
				Input:  u.Entries,
			})
		}
	case "tool_call", "tool_call_update":
		outText := strings.TrimSpace(string(u.RawOutput))
		if outText == "null" {
			outText = ""
		}
		if outText == "" {
			outText = decodeACPToolContentText(u.Content)
		}
		return em.EmitToolProgress(provider.ToolProgress{
			CallID: u.ToolCallID,
			Name:   u.Kind,
			Status: u.Status,
			Title:  u.Title,
			Input:  u.RawInput,
			Output: outText,
		})
	}
	return nil
}

// decodeACPTextContent extracts (type, text) from a JSON object content block in message or thought chunks.
// decodeACPTextContent 从消息或思考增量块的对象格式 content 字段中提取类型与文本内容。
func decodeACPTextContent(raw json.RawMessage) (string, string) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed[0] != '{' {
		return "", ""
	}
	var obj struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return "", ""
	}
	return obj.Type, obj.Text
}

// decodeACPToolContentText extracts human-readable text or diff summaries from an ACP tool_call/tool_call_update content array.
// decodeACPToolContentText 从 ACP tool_call/tool_call_update 的数组格式 content 中提取可读文本、差异路径或资源摘要。
func decodeACPToolContentText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if trimmed[0] == '{' {
		_, txt := decodeACPTextContent(raw)
		txt = strings.TrimSpace(txt)
		if len(txt) > 16384 {
			return trimUTF8Prefix(txt, 16384) + "\n… (truncated)"
		}
		return txt
	}
	if trimmed[0] != '[' {
		return ""
	}
	var items []struct {
		Type    string  `json:"type"`
		Text    string  `json:"text"`
		Path    string  `json:"path"`
		OldText *string `json:"oldText"`
		Content *struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Name     string `json:"name"`
			URI      string `json:"uri"`
			Resource *struct {
				Text string `json:"text"`
			} `json:"resource"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		switch it.Type {
		case "diff":
			if p := strings.TrimSpace(it.Path); p != "" {
				if it.OldText == nil {
					parts = append(parts, "A "+p)
				} else {
					parts = append(parts, "M "+p)
				}
			}
		case "text":
			if t := strings.TrimSpace(it.Text); t != "" {
				parts = append(parts, t)
			}
		default:
			if it.Content != nil {
				if t := strings.TrimSpace(it.Content.Text); t != "" {
					parts = append(parts, t)
				} else if it.Content.Resource != nil && strings.TrimSpace(it.Content.Resource.Text) != "" {
					parts = append(parts, strings.TrimSpace(it.Content.Resource.Text))
				} else if it.Content.Type == "resource_link" {
					if lbl := strings.TrimSpace(it.Content.Name); lbl != "" {
						parts = append(parts, lbl)
					} else if uri := strings.TrimSpace(it.Content.URI); uri != "" {
						parts = append(parts, uri)
					}
				}
			}
		}
	}
	joined := strings.Join(parts, "\n")
	if len(joined) > 16384 {
		return trimUTF8Prefix(joined, 16384) + "\n… (truncated)"
	}
	return joined
}

// trimUTF8Prefix returns the longest valid UTF-8 prefix of s whose byte length does not exceed maxBytes.
// trimUTF8Prefix 按 UTF-8 码点边界安全截断字符串，避免在多字节中文字符中间切出乱码。
func trimUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) == 0 {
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

// isACPThoughtContentType reports whether an ACP content block type represents hidden reasoning/thinking text.
// isACPThoughtContentType 判断 ACP 内容块类型是否属于应折叠隐藏的思考/推理文本。
func isACPThoughtContentType(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "thinking", "reasoning", "thought", "redacted_thinking":
		return true
	default:
		return false
	}
}

// recordACPUsageUpdate merges ACP usage_update fields (standard used/size plus optional vendor token breakdowns) into metrics.
// recordACPUsageUpdate 合并 ACP usage_update 上报的上下文占用（used/size）与可选原厂 Token 明细到单轮计量器。
func recordACPUsageUpdate(m *acpTurnMetrics, used, size int, explicit *acpUsageFields, rawMeta json.RawMessage) {
	if used > 0 {
		m.contextUsed = used
	}
	if size > 0 {
		m.contextWindow = size
	}
	parsed := parseACPUsageMeta(explicit, rawMeta)
	if parsed != nil {
		u := *parsed
		if m.contextUsed > 0 {
			u.ContextUsed = m.contextUsed
		}
		if m.contextWindow > 0 {
			u.ContextWindow = m.contextWindow
		}
		m.usage = u
		m.hasUsage = true
		return
	}
	if m.contextUsed > 0 || m.contextWindow > 0 {
		estOut := estimateACPTokens(m.textChars + m.reasonChars)
		if m.contextUsed > 0 && estOut > m.contextUsed {
			estOut = m.contextUsed
		}
		estIn := m.contextUsed - estOut
		if estIn < 0 {
			estIn = 0
		}
		m.usage = provider.Usage{
			InputTokens:   estIn,
			OutputTokens:  estOut,
			ContextUsed:   m.contextUsed,
			ContextWindow: m.contextWindow,
		}
		m.hasUsage = true
	}
}

// finalizeACPUsage reconciles final turn usage with optional promptResult usage/meta and streamed output length.
// finalizeACPUsage 在回合结束前汇总 session/prompt 返回的终态用量与流式输出统计，确保 Context/Token/TPS 均有可靠数据。
func finalizeACPUsage(m *acpTurnMetrics, promptUsage *acpUsageFields, promptMeta json.RawMessage) (provider.Usage, bool) {
	if m == nil {
		return provider.Usage{}, false
	}
	if parsed := parseACPUsageMeta(promptUsage, promptMeta); parsed != nil {
		u := *parsed
		if m.contextUsed > 0 && u.ContextUsed == 0 {
			u.ContextUsed = m.contextUsed
		}
		if m.contextWindow > 0 && u.ContextWindow == 0 {
			u.ContextWindow = m.contextWindow
		}
		return u, true
	}
	if m.hasUsage {
		u := m.usage
		if u.OutputTokens == 0 && (m.textChars+m.reasonChars) > 0 {
			estOut := estimateACPTokens(m.textChars + m.reasonChars)
			if m.contextUsed > 0 && estOut > m.contextUsed {
				estOut = m.contextUsed
			}
			u.OutputTokens = estOut
			if m.contextUsed > 0 {
				u.InputTokens = max(0, m.contextUsed-estOut)
			}
		}
		return u, true
	}
	if m.textChars+m.reasonChars > 0 {
		estOut := estimateACPTokens(m.textChars + m.reasonChars)
		return provider.Usage{
			OutputTokens:  estOut,
			ContextUsed:   m.contextUsed,
			ContextWindow: m.contextWindow,
		}, true
	}
	return provider.Usage{}, false
}

// parseACPUsageMeta extracts explicit token breakdown counters from structured usage or vendor _meta payloads.
// parseACPUsageMeta 从结构化 usage 字段或厂商扩展 _meta 字典中提取精确的输入/输出/缓存 Token 计数。
func parseACPUsageMeta(explicit *acpUsageFields, rawMeta json.RawMessage) *provider.Usage {
	if explicit != nil && (explicit.InputTokens > 0 || explicit.OutputTokens > 0 || explicit.CachedReadTokens > 0 || explicit.TotalTokens > 0) {
		inTok := explicit.InputTokens
		outTok := explicit.OutputTokens
		if inTok == 0 && explicit.TotalTokens > outTok {
			inTok = explicit.TotalTokens - outTok
		}
		return &provider.Usage{
			InputTokens:      inTok,
			OutputTokens:     outTok,
			CachedTokens:     explicit.CachedReadTokens,
			ReasoningTokens:  explicit.ReasoningTokens,
			CacheWriteTokens: explicit.CacheWriteTokens,
		}
	}
	if len(strings.TrimSpace(string(rawMeta))) == 0 || strings.TrimSpace(string(rawMeta)) == "null" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(rawMeta, &m) != nil || len(m) == 0 {
		return nil
	}
	readInt := func(keys ...string) (int, bool) {
		for _, k := range keys {
			if raw, ok := m[k]; ok {
				switch v := raw.(type) {
				case float64:
					if v >= 0 {
						return int(v), true
					}
				}
			}
		}
		return 0, false
	}
	inTok, hasIn := readInt("inputTokens", "input_tokens", "cognition.ai/inputTokens", "factory/inputTokens")
	outTok, hasOut := readInt("outputTokens", "output_tokens", "cognition.ai/outputTokens", "factory/outputTokens")
	cachedTok, hasCached := readInt("cachedReadTokens", "cached_read_tokens", "cachedTokens", "cognition.ai/cachedReadTokens")
	reasonTok, _ := readInt("reasoningTokens", "reasoning_tokens", "thoughtTokens")
	cwTok, hasCW := readInt("cacheWriteTokens", "cache_write_tokens", "cachedWriteTokens")
	if !hasIn && !hasOut && !hasCached {
		return nil
	}
	u := &provider.Usage{
		InputTokens:     inTok,
		OutputTokens:    outTok,
		CachedTokens:    cachedTok,
		ReasoningTokens: reasonTok,
	}
	if hasCW {
		v := cwTok
		u.CacheWriteTokens = &v
	}
	return u
}

// estimateACPTokens approximates output token count from streamed rune length when an ACP agent only reports aggregate context used/size.
// estimateACPTokens 在 ACP 代理仅上报汇总上下文占用（used/size）时，按流式字符数保守估算输出 Token 数以支撑 TPS 展示。
func estimateACPTokens(runes int) int {
	if runes <= 0 {
		return 0
	}
	est := (runes + 2) / 3
	if est < 1 {
		return 1
	}
	return est
}

// handleACPReverseRequest delegates permission prompts and user questions upward to core/session via onInteract.
// handleACPReverseRequest 将代理反向发起的权限审批与提问直接委托给上层 core/session（缺省安全拒绝）。
func handleACPReverseRequest(
	ctx context.Context,
	method string,
	params json.RawMessage,
	onInteract provider.InteractFunc,
) (any, error) {
	switch method {
	case "session/request_permission":
		var req acpPermissionParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &provider.RPCError{Code: -32602, Message: "invalid permission params"}
		}

		var reply acpPermissionReply
		if onInteract == nil {
			reply.Outcome.Outcome = "cancelled"
			return reply, nil
		}

		ir := provider.InteractionRequest{Kind: provider.InteractionPermission}
		if req.ToolCall != nil {
			ir.CallID = req.ToolCall.ToolCallID
			ir.Title = req.ToolCall.Title
			ir.Detail = req.ToolCall.Kind
		}
		for _, opt := range req.Options {
			ir.Options = append(ir.Options, provider.InteractionOption{
				ID:          opt.OptionID,
				Label:       opt.Name,
				Description: opt.Kind,
			})
		}

		dec, err := onInteract(ctx, ir)
		if err != nil || dec.Action == provider.ActionCancel {
			reply.Outcome.Outcome = "cancelled"
			return reply, nil
		}

		optionID := strings.TrimSpace(dec.OptionID)
		if optionID == "" {
			optionID = matchPermissionOption(req, dec.Action)
		}
		if optionID == "" {
			reply.Outcome.Outcome = "cancelled"
			return reply, nil
		}
		reply.Outcome.Outcome = "selected"
		reply.Outcome.OptionID = optionID
		return reply, nil

	case "elicitation/create":
		var req acpElicitationParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &provider.RPCError{Code: -32602, Message: "invalid elicitation params"}
		}
		if onInteract == nil {
			return acpElicitationReply{Action: "cancel"}, nil
		}
		dec, err := onInteract(ctx, provider.InteractionRequest{
			Kind:   provider.InteractionQuestion,
			Title:  req.Message,
			Detail: req.Message,
		})
		if err != nil || dec.Action == provider.ActionCancel || dec.Action == provider.ActionDeny {
			return acpElicitationReply{Action: "cancel"}, nil
		}
		return acpElicitationReply{Action: "accept", Content: dec.Answers}, nil

	default:
		return nil, &provider.RPCError{Code: -32601, Message: fmt.Sprintf("unsupported client method %q", method)}
	}
}

// matchPermissionOption selects the closest ACP optionId matching core/session's approve/deny action.
// matchPermissionOption 当上层未显式给出 optionId 时，按批准/拒绝动作匹配最贴近的 ACP 选项 ID（兼容缺省 Kind 的代理实现）。
func matchPermissionOption(req acpPermissionParams, action provider.InteractionAction) string {
	wantPrefixes := []string{"reject"}
	fallbackWords := []string{"reject", "deny", "cancel"}
	switch action {
	case provider.ActionApproveAlways:
		wantPrefixes = []string{"allow_always", "allow"}
		fallbackWords = []string{"always", "allow", "approve", "accept"}
	case provider.ActionApprove:
		wantPrefixes = []string{"allow_once", "allow"}
		fallbackWords = []string{"allow_once", "allow", "approve", "accept"}
	case provider.ActionDeny:
		wantPrefixes = []string{"reject_once", "reject"}
		fallbackWords = []string{"reject_once", "reject", "deny", "cancel"}
	}
	for _, pref := range wantPrefixes {
		for _, opt := range req.Options {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(opt.Kind)), pref) {
				return opt.OptionID
			}
		}
	}
	for _, word := range fallbackWords {
		for _, opt := range req.Options {
			sig := strings.ToLower(strings.TrimSpace(opt.OptionID + " " + opt.Name))
			if strings.Contains(sig, word) {
				return opt.OptionID
			}
		}
	}
	// When the user explicitly approved and the agent supplied non-standard/localized option names,
	// select the first non-rejection option instead of silently converting user approval into cancellation.
	if action == provider.ActionApprove || action == provider.ActionApproveAlways {
		for _, opt := range req.Options {
			sig := strings.ToLower(strings.TrimSpace(opt.Kind + " " + opt.OptionID + " " + opt.Name))
			if strings.Contains(sig, "reject") || strings.Contains(sig, "deny") || strings.Contains(sig, "cancel") || strings.Contains(sig, "refuse") || strings.Contains(sig, "拒绝") || strings.Contains(sig, "取消") {
				continue
			}
			if strings.TrimSpace(opt.OptionID) != "" {
				return opt.OptionID
			}
		}
	}
	return ""
}

// countPriorACPMessages returns the count of messages preceding the latest user message in msgs.
// countPriorACPMessages 计算最新用户消息之前的历史消息条数，用于校验远端 ACP 会话是否与本地上下文同步。
func countPriorACPMessages(msgs []provider.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == provider.RoleUser {
			return i
		}
	}
	return 0
}

// maxACPHistoryToolSnippetChars caps individual historical tool call/result excerpts in ACP context preambles.
// maxACPHistoryToolSnippetChars 限制 ACP 历史上下文前导摘要中单条工具调用或输出片段的最大字符数。
const maxACPHistoryToolSnippetChars = 4096

// Historical image attachment caps for fresh ACP session hydration so models see recent images (e.g. GIF keyframes) without blowing up payload size.
// 新建 ACP 会话历史注入时的图片保留上限，确保跨模型切换或重建后模型仍可直视近期图片原图（如 GIF 抽帧）且不爆载荷。
const (
	maxACPHistoryImages     = 6
	maxACPHistoryImageBytes = 6 * 1024 * 1024
)

// extractACPPromptBlocks builds the prompt array for a fresh ACP turn (including prior history when present).
// extractACPPromptBlocks 构造 ACP prompt 内容块（默认按新会话语义附带历史上下文与最新用户消息）。
func extractACPPromptBlocks(req provider.Request) []acpContentBlock {
	return buildACPPromptBlocks(req, true)
}

// buildACPPromptBlocks builds the ACP session/prompt content blocks from req.
// When includeHistory is true (fresh session/new), prior turns in req.Messages and req.Instructions are
// serialized once as a clean conversation transcript plus up to 6 recent historical images ahead of the latest user turn; resumed sessions send only the latest turn.
// buildACPPromptBlocks 构造 ACP session/prompt 内容块；新会话（session/new）会自动附带同会话历史文本及近期历史原图块，已恢复会话仅发本轮最新输入以防重复膨胀。
func buildACPPromptBlocks(req provider.Request, includeHistory bool) []acpContentBlock {
	lastUserIdx := -1
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == provider.RoleUser {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return nil
	}

	var blocks []acpContentBlock
	if includeHistory {
		history := req.Messages[:lastUserIdx]
		if preamble := formatACPHistoryPreamble(req.Instructions, history); preamble != "" {
			blocks = append(blocks, acpContentBlock{Type: "text", Text: preamble})
		}
		if histImages := extractRecentACPHistoryImageBlocks(history); len(histImages) > 0 {
			blocks = append(blocks, acpContentBlock{
				Type: "text",
				Text: fmt.Sprintf("[Attached %d recent image(s) from earlier turns in this session for visual reference]", len(histImages)),
			})
			blocks = append(blocks, histImages...)
		}
	}

	for _, p := range req.Messages[lastUserIdx].Parts {
		switch p.Kind {
		case provider.PartText:
			if p.Text != "" {
				blocks = append(blocks, acpContentBlock{Type: "text", Text: p.Text})
			}
		case provider.PartImage:
			if imgBlock, ok := encodeACPImageBlock(p.Image); ok {
				blocks = append(blocks, imgBlock)
			}
		}
	}
	return blocks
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

// formatACPHistoryPreamble renders session instructions and prior same-session messages into a compact neutral transcript for a fresh ACP session.
// formatACPHistoryPreamble 将会话指令与同会话先前历史轮次渲染为紧凑的中性对话转录文本，供新开启的 ACP 会话无缝衔接上下文。
func formatACPHistoryPreamble(instructions string, history []provider.Message) string {
	inst := strings.TrimSpace(instructions)
	var histBuf strings.Builder
	for _, msg := range history {
		body := formatACPHistoryMessage(msg)
		if body == "" {
			continue
		}
		roleLabel := "User"
		switch msg.Role {
		case provider.RoleSystem:
			roleLabel = "System"
		case provider.RoleAssistant:
			roleLabel = "Assistant"
		case provider.RoleTool:
			roleLabel = "Tool"
		}
		histBuf.WriteString("[")
		histBuf.WriteString(roleLabel)
		histBuf.WriteString("]\n")
		histBuf.WriteString(body)
		histBuf.WriteString("\n\n")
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

// formatACPHistoryMessage formats one prior provider.Message into plain text, summarizing historical images and bounding tool payloads.
// formatACPHistoryMessage 将单条历史消息格式化为纯文本摘要（历史图片以占位说明代替以免重传巨量 base64，工具载荷按安全阈值截断）。
func formatACPHistoryMessage(msg provider.Message) string {
	var parts []string
	imgCount := 0
	for _, p := range msg.Parts {
		switch p.Kind {
		case provider.PartText:
			if t := strings.TrimSpace(p.Text); t != "" {
				parts = append(parts, t)
			}
		case provider.PartImage:
			imgCount++
		case provider.PartToolCall:
			if p.ToolCall != nil && strings.TrimSpace(p.ToolCall.Name) != "" {
				args := truncateACPSnippet(strings.TrimSpace(p.ToolCall.Arguments), maxACPHistoryToolSnippetChars)
				if args != "" {
					parts = append(parts, fmt.Sprintf("[Tool call: %s(%s)]", p.ToolCall.Name, args))
				} else {
					parts = append(parts, fmt.Sprintf("[Tool call: %s]", p.ToolCall.Name))
				}
			}
		case provider.PartToolResult:
			if p.ToolResult != nil {
				out := truncateACPSnippet(strings.TrimSpace(p.ToolResult.Output), maxACPHistoryToolSnippetChars)
				if out != "" {
					parts = append(parts, fmt.Sprintf("[Tool result (%s): %s]", p.ToolResult.Name, out))
				}
			}
		}
	}
	if imgCount > 0 {
		parts = append(parts, fmt.Sprintf("[%d image attachment(s) from earlier turn]", imgCount))
	}
	return strings.Join(parts, "\n")
}

// truncateACPSnippet bounds a string to maxRunes runes with an explicit truncation marker.
// truncateACPSnippet 按字符数上限截断文本并追加显式截断标记，避免历史工具日志撑爆上下文。
func truncateACPSnippet(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "... [truncated]"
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
