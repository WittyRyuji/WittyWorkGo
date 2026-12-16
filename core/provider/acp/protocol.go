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
	"os"
	"sort"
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
		Used       int             `json:"used"`
		Size       int             `json:"size"`
		Usage      *acpUsageFields `json:"usage,omitempty"`
		Meta       json.RawMessage `json:"_meta,omitempty"`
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
		cwd := strings.TrimSpace(req.WorkingDir)
		if cwd == "" {
			if wd, wdErr := os.Getwd(); wdErr == nil && strings.TrimSpace(wd) != "" {
				cwd = wd
			} else {
				cwd = "."
			}
		}
		var newRes acpSessionNewResult
		initialWireModel := h.resolveWireModel(profile.ID, modelOverride, req.Effort, nil)
		if err := rpc.Call(ctx, "session/new", acpSessionNewParams{
			CWD:        cwd,
			MCPServers: []any{},
			Model:      initialWireModel,
		}, &newRes); err != nil {
			return wrapACPError(origin, false, "session/new", err)
		}
		sessionID = strings.TrimSpace(newRes.SessionID)

		// Index any live availableModels returned by session/new so folded effort variants resolve accurately even on cold start.
		var liveVariants map[string]map[provider.Effort]string
		if rawModels := extractRawACPModels(newRes); len(rawModels) > 0 {
			_, liveVariants = buildFoldedACPModels(profile, rawModels)
			h.setEffortVariants(profile.ID, liveVariants)
		}
		finalWireModel := h.resolveWireModel(profile.ID, modelOverride, req.Effort, liveVariants)
		if finalWireModel != "" && sessionID != "" &&
			(newRes.Models == nil || !strings.EqualFold(newRes.Models.CurrentModelID, finalWireModel)) {
			// Best-effort standard ACP session/set_model; ignore if the agent does not expose it.
			_ = rpc.Call(ctx, "session/set_model", acpSessionSetModelParams{
				SessionID: sessionID,
				ModelID:   finalWireModel,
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
	if finalUsage, ok := finalizeACPUsage(&metrics, promptRes.Usage, promptRes.Meta); ok {
		em.SetUsage(finalUsage)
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

	probeCWD := "."
	if wd, wdErr := os.Getwd(); wdErr == nil && strings.TrimSpace(wd) != "" {
		probeCWD = wd
	}
	var newRes acpSessionNewResult
	if err := rpc.Call(ctx, "session/new", acpSessionNewParams{
		CWD:        probeCWD,
		MCPServers: []any{},
	}, &newRes); err != nil {
		return nil, err
	}

	rawModels := extractRawACPModels(newRes)
	if len(rawModels) == 0 {
		return nil, nil
	}
	folded, variants := buildFoldedACPModels(profile, rawModels)
	h.setEffortVariants(profile.ID, variants)
	return folded, nil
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
		if u.Content != nil && u.Content.Text != "" {
			if isACPThoughtContentType(u.Content.Type) {
				if metrics != nil {
					metrics.reasonChars += len([]rune(u.Content.Text))
				}
				return em.PushReasoning("acp_rsn", u.Content.Text)
			}
			if metrics != nil {
				metrics.textChars += len([]rune(u.Content.Text))
			}
			return em.PushText("acp_msg", u.Content.Text)
		}
	case "agent_thought_chunk", "thought_chunk", "reasoning_chunk":
		if u.Content != nil && u.Content.Text != "" {
			if metrics != nil {
				metrics.reasonChars += len([]rune(u.Content.Text))
			}
			return em.PushReasoning("acp_rsn", u.Content.Text)
		}
	case "usage_update":
		if metrics != nil {
			recordACPUsageUpdate(metrics, u.Used, u.Size, u.Usage, u.Meta)
			if metrics.hasUsage {
				em.SetUsage(metrics.usage)
			}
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
