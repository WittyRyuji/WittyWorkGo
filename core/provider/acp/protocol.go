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
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"wittycode/core/provider"
)

// region Structs -----------------------------------------------------------

// acpClientInfo identifies WittyCode during the ACP initialize handshake.
// acpClientInfo 在 ACP initialize 握手阶段上报客户端名称与版本。
type acpClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// acpInitializeParams encodes the standard ACP initialize request payload.
// acpInitializeParams 编码标准 ACP initialize 握手请求参数。
type acpInitializeParams struct {
	ProtocolVersion int           `json:"protocolVersion"`
	ClientInfo      acpClientInfo `json:"clientInfo"`
}

// acpInitializeResult decodes capabilities returned by the ACP agent on initialize.
// acpInitializeResult 解码 ACP 代理在握手阶段声明的能力集。
type acpInitializeResult struct {
	ProtocolVersion   int `json:"protocolVersion"`
	AgentCapabilities *struct {
		LoadSession bool `json:"loadSession"`
	} `json:"agentCapabilities"`
}

// acpSessionNewParams encodes parameters for ACP session/new.
// acpSessionNewParams 编码 ACP session/new 请求参数。
type acpSessionNewParams struct {
	CWD   string `json:"cwd,omitempty"`
	Model string `json:"model,omitempty"`
}

// acpAvailableModel decodes one advertised model entry inside ACP session/new models.availableModels.
// acpAvailableModel 解码 ACP session/new 响应中 models.availableModels 的单条可用模型元数据。
type acpAvailableModel struct {
	ModelID     string `json:"modelId"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// acpSessionModelsState decodes optional model catalog state returned by ACP session/new.
// acpSessionModelsState 解码 ACP session/new 可选返回的当前模型与可用模型集合。
type acpSessionModelsState struct {
	CurrentModelID  string              `json:"currentModelId"`
	AvailableModels []acpAvailableModel `json:"availableModels"`
}

// acpSessionNewResult decodes the remote sessionId and optional advertised models returned by session/new.
// acpSessionNewResult 解码 session/new 返回的远端会话 ID 与可选模型目录信息。
type acpSessionNewResult struct {
	SessionID       string                 `json:"sessionId"`
	Models          *acpSessionModelsState `json:"models,omitempty"`
	AvailableModels []acpAvailableModel    `json:"availableModels,omitempty"`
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
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd,omitempty"`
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

// acpPromptResult decodes the terminal stopReason returned when session/prompt finishes.
// acpPromptResult 解码 session/prompt 结束时返回的终态原因。
type acpPromptResult struct {
	StopReason string `json:"stopReason"`
}

// acpCancelParams encodes the ACP session/cancel notification payload.
// acpCancelParams 编码向外部代理发送的 session/cancel 取消通知。
type acpCancelParams struct {
	SessionID string `json:"sessionId"`
}

// acpSessionUpdateParams decodes streaming session/update notifications from an ACP agent.
// acpSessionUpdateParams 解码外部 ACP 代理推送的 session/update 流式更新通知。
type acpSessionUpdateParams struct {
	SessionID string `json:"sessionId"`
	Update    *struct {
		SessionUpdate string `json:"sessionUpdate"`
		Content       *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		ToolCallID string          `json:"toolCallId"`
		Title      string          `json:"title"`
		Kind       string          `json:"kind"`
		Status     string          `json:"status"`
		RawInput   json.RawMessage `json:"rawInput"`
		RawOutput  json.RawMessage `json:"rawOutput"`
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
	recordEmitErr := func(err error) {
		if err != nil && emitErr == nil {
			emitErr = err
		}
	}

	onNotify := func(method string, params json.RawMessage) {
		if method != "session/update" {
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
		recordEmitErr(applyACPUpdate(em, upd))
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
		ClientInfo: acpClientInfo{
			Name:    h.clientName,
			Version: h.clientVersion,
		},
	}, &initRes)
	initCancel()
	if err != nil {
		return wrapACPError(origin, false, "initialize", err)
	}

	// 2. Resume existing external session if supported, otherwise open a fresh ACP session.
	sessionID := strings.TrimSpace(req.SessionID)
	canLoad := initRes.AgentCapabilities != nil && initRes.AgentCapabilities.LoadSession
	if sessionID != "" && canLoad {
		loadErr := rpc.Call(ctx, "session/load", acpSessionLoadParams{
			SessionID: sessionID,
			CWD:       req.WorkingDir,
		}, nil)
		if loadErr != nil {
			sessionID = ""
		}
	}
	if sessionID == "" {
		var newRes acpSessionNewResult
		if err := rpc.Call(ctx, "session/new", acpSessionNewParams{
			CWD:   req.WorkingDir,
			Model: modelOverride,
		}, &newRes); err != nil {
			return wrapACPError(origin, false, "session/new", err)
		}
		sessionID = strings.TrimSpace(newRes.SessionID)
		if modelOverride != "" && sessionID != "" &&
			(newRes.Models == nil || !strings.EqualFold(newRes.Models.CurrentModelID, modelOverride)) {
			// Best-effort standard ACP session/set_model; ignore if the agent does not expose it.
			_ = rpc.Call(ctx, "session/set_model", acpSessionSetModelParams{
				SessionID: sessionID,
				ModelID:   modelOverride,
			}, nil)
		}
	}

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
	var promptRes acpPromptResult
	promptErr := rpc.Call(ctx, "session/prompt", acpPromptParams{
		SessionID: sessionID,
		Prompt:    extractACPPromptBlocks(req),
	}, &promptRes)
	close(cancelDone)

	emitMu.Lock()
	defer emitMu.Unlock()
	if emitErr != nil {
		return emitErr
	}
	if promptErr != nil {
		return wrapACPError(origin, true, "session/prompt", promptErr)
	}

	stopReason := strings.TrimSpace(promptRes.StopReason)
	if stopReason == "" {
		stopReason = "end_turn"
	}
	return em.Finish(provider.FinishInfo{
		ResponseID: sessionID,
		StopReason: stopReason,
	})
}

// probeACPModels performs ACP initialize + session/new over stdio to collect advertised models without running a prompt.
// probeACPModels 通过标准 ACP initialize + session/new 握手探测外部代理支持的模型清单（不发起对话推理）。
func probeACPModels(
	ctx context.Context,
	h *Host,
	profile Profile,
	stdout io.ReadCloser,
	stdin io.WriteCloser,
) ([]provider.ModelInfo, error) {
	rpc := provider.NewRPCClient(stdout, stdin, nil, nil)
	defer func() { _ = rpc.Close() }()

	var initRes acpInitializeResult
	if err := rpc.Call(ctx, "initialize", acpInitializeParams{
		ProtocolVersion: profile.ProtocolVersion,
		ClientInfo: acpClientInfo{
			Name:    h.clientName,
			Version: h.clientVersion,
		},
	}, &initRes); err != nil {
		return nil, err
	}

	var newRes acpSessionNewResult
	if err := rpc.Call(ctx, "session/new", acpSessionNewParams{}, &newRes); err != nil {
		return nil, err
	}

	var rawModels []acpAvailableModel
	if newRes.Models != nil && len(newRes.Models.AvailableModels) > 0 {
		rawModels = newRes.Models.AvailableModels
	} else if len(newRes.AvailableModels) > 0 {
		rawModels = newRes.AvailableModels
	}
	if len(rawModels) == 0 {
		return nil, nil
	}

	seen := make(map[string]struct{}, len(rawModels))
	out := make([]provider.ModelInfo, 0, len(rawModels))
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
		info := provider.ModelInfo{
			ID:           "acp:" + profile.ID + ":" + native,
			NativeID:     native,
			DisplayName:  display,
			ProviderID:   "acp:" + profile.ID,
			ProviderName: profile.Name,
			Kind:         provider.BackendACP,
			Caps: provider.Capabilities{
				Images: true,
				Tools:  true,
			},
		}
		out = append(out, provider.EnrichModelInfo(info))
	}
	return out, nil
}

// applyACPUpdate maps one ACP session/update notification into StreamEmitter calls.
// applyACPUpdate 将单条 ACP session/update 通知映射为统一 StreamEmitter 事件。
func applyACPUpdate(em *provider.StreamEmitter, upd acpSessionUpdateParams) error {
	u := upd.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if u.Content != nil && u.Content.Text != "" {
			return em.PushText("acp_msg", u.Content.Text)
		}
	case "agent_thought_chunk":
		if u.Content != nil && u.Content.Text != "" {
			return em.PushReasoning("acp_rsn", u.Content.Text)
		}
	case "tool_call", "tool_call_update":
		outText := strings.TrimSpace(string(u.RawOutput))
		if outText == "null" {
			outText = ""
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
// matchPermissionOption 当上层未显式给出 optionId 时，按批准/拒绝动作匹配最贴近的 ACP 选项 ID。
func matchPermissionOption(req acpPermissionParams, action provider.InteractionAction) string {
	wantPrefixes := []string{"reject"}
	switch action {
	case provider.ActionApproveAlways:
		wantPrefixes = []string{"allow_always", "allow"}
	case provider.ActionApprove:
		wantPrefixes = []string{"allow_once", "allow"}
	case provider.ActionDeny:
		wantPrefixes = []string{"reject_once", "reject"}
	}
	for _, pref := range wantPrefixes {
		for _, opt := range req.Options {
			if strings.HasPrefix(strings.ToLower(opt.Kind), pref) {
				return opt.OptionID
			}
		}
	}
	return ""
}

// extractACPPromptBlocks builds the prompt array from the latest user message in req.Messages.
// extractACPPromptBlocks 从请求消息末尾提取最新一条用户消息的文本与图片块作为 ACP prompt。
func extractACPPromptBlocks(req provider.Request) []acpContentBlock {
	var blocks []acpContentBlock
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role != provider.RoleUser {
			continue
		}
		for _, p := range req.Messages[i].Parts {
			switch p.Kind {
			case provider.PartText:
				if p.Text != "" {
					blocks = append(blocks, acpContentBlock{Type: "text", Text: p.Text})
				}
			case provider.PartImage:
				if p.Image != nil && p.Image.DataURL != "" {
					blocks = append(blocks, acpContentBlock{
						Type:     "image",
						MimeType: p.Image.MimeType,
						Data:     p.Image.DataURL,
					})
				}
			}
		}
		break
	}
	return blocks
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
