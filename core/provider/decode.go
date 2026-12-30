/*
    WITTYCODE APPLICATION

	Unified ModelData stream reducer and emitter shared by all protocol decoders

    File    : core/provider/decode.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:41
	Note	: Guarantees consistent ModelData ordering, auto-closing, and fallback IDs across all backends.
*/

package provider

import (
	"context"
	"fmt"
	"strings"
)

// region Structs -----------------------------------------------------------

// openTextBlock tracks buffered fragments for one active assistant text item.
// openTextBlock 跟踪一条活跃助手文本块的累积片段与关闭状态。
type openTextBlock struct {
	id   string
	buf  strings.Builder
	done bool
}

// openReasonBlock tracks buffered fragments and opaque metadata for one active reasoning item.
// openReasonBlock 跟踪一条活跃思考块的摘要片段与原厂回放元数据。
type openReasonBlock struct {
	id     string
	buf    strings.Builder
	opaque *ReasoningOpaque
	done   bool
}

// openToolBlock tracks incremental JSON arguments and metadata for one active tool call.
// openToolBlock 跟踪一条活跃工具调用的增量参数、名称与签名状态。
type openToolBlock struct {
	itemID    string
	callID    string
	name      string
	signature string
	args      strings.Builder
	begun     bool
	done      bool
}

// StreamEmitter normalizes incremental wire protocol fragments into a strictly ordered
// ModelData sequence: Started -> Deltas/Begun -> Done -> Usage -> Finished.
// StreamEmitter 将各协议的零散增量统一归约为严格有序的 ModelData 序列（仅限单协程顺序使用）。
type StreamEmitter struct {
	deltaOnly bool
	origin    string
	emit      EmitFunc

	started  bool
	finished bool
	nextSeq  int

	textOrder   []string
	texts       map[string]*openTextBlock
	reasonOrder []string
	reasons     map[string]*openReasonBlock
	toolOrder   []string
	tools       map[string]*openToolBlock

	usage *Usage
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// deltaSinkKey scopes the streaming contract to the consumer that owns the request.
// deltaSinkKey 仅为拥有本次请求的消费方指定增量流协议。
type deltaSinkKey struct{}

// WithDeltaSink tells protocol decoders that the consumer assembles text and reasoning.
// WithDeltaSink 表明本次请求由消费方组装正文与思考，结束帧只保留边界和签名。
func WithDeltaSink(ctx context.Context) context.Context {
	return context.WithValue(ctx, deltaSinkKey{}, true)
}

// NewStreamEmitter preserves full Done frames unless the caller opted into delta delivery.
// NewStreamEmitter 只对明确接管增量的请求省去结束帧正文，独立调用方保持原契约。
func NewStreamEmitter(ctx context.Context, origin string, emit EmitFunc) *StreamEmitter {
	e := NewEmitter(origin, emit)
	if ctx != nil {
		e.deltaOnly, _ = ctx.Value(deltaSinkKey{}).(bool)
	}
	return e
}

// NewEmitter creates a StreamEmitter stamping origin on provider-specific opaque payloads.
// NewEmitter 创建一个 StreamEmitter，并自动为原厂回放载荷打上 origin 来源标记。
func NewEmitter(origin string, emit EmitFunc) *StreamEmitter {
	return &StreamEmitter{
		origin:  strings.ToLower(strings.TrimSpace(origin)),
		emit:    emit,
		texts:   make(map[string]*openTextBlock),
		reasons: make(map[string]*openReasonBlock),
		tools:   make(map[string]*openToolBlock),
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Started reports whether DataStarted has already been emitted to the consumer.
// Started 返回当前流是否已经向消费方发送过 DataStarted。
func (e *StreamEmitter) Started() bool {
	return e.started
}

// Finished reports whether DataFinished has already been emitted.
// Finished 返回当前流是否已经发送过终态 DataFinished。
func (e *StreamEmitter) Finished() bool {
	return e.finished
}

// MarkStarted emits DataStarted at most once per stream.
// MarkStarted 幂等地发射一次 DataStarted 确认事件。
func (e *StreamEmitter) MarkStarted() error {
	if e.started || e.finished {
		return nil
	}
	e.started = true
	return e.emit(ModelData{Kind: DataStarted})
}

// PushText emits an incremental assistant text fragment and accumulates full block text.
// PushText 发射一段助手文本增量，并在内部累积该文本块的完整内容。
func (e *StreamEmitter) PushText(itemID, delta string) error {
	if e.finished || delta == "" {
		return nil
	}
	if err := e.MarkStarted(); err != nil {
		return err
	}

	id := e.resolveItemID(itemID, "msg")
	blk := e.ensureText(id)
	if !e.deltaOnly {
		blk.buf.WriteString(delta)
	}

	return e.emit(ModelData{
		Kind:   DataTextDelta,
		ItemID: id,
		Text:   delta,
	})
}

// CloseText emits DataTextDone for an open text block (idempotent).
// CloseText 幂等结束文本块，仅传统调用方收到完整正文。
func (e *StreamEmitter) CloseText(itemID string) error {
	if e.finished {
		return nil
	}
	blk, ok := e.texts[itemID]
	if !ok || blk.done {
		return nil
	}
	blk.done = true

	return e.emit(ModelData{
		Kind:   DataTextDone,
		ItemID: blk.id,
		Text:   blk.buf.String(),
	})
}

// PushReasoning emits an incremental reasoning summary fragment.
// PushReasoning 发射一段思考摘要增量并累积其完整文本。
func (e *StreamEmitter) PushReasoning(itemID, delta string) error {
	if e.finished || delta == "" {
		return nil
	}
	if err := e.MarkStarted(); err != nil {
		return err
	}

	id := e.resolveItemID(itemID, "rsn")
	blk := e.ensureReason(id)
	if !e.deltaOnly {
		blk.buf.WriteString(delta)
	}

	return e.emit(ModelData{
		Kind:   DataReasonDelta,
		ItemID: id,
		Text:   delta,
	})
}

// SealReasoning closes a reasoning block and attaches optional provider-native replay metadata.
// SealReasoning 关闭思考块并挂载可选的原厂回放签名/密文（兼容无可见文本的纯密文思考块）。
func (e *StreamEmitter) SealReasoning(itemID string, opaque *ReasoningOpaque) error {
	if e.finished {
		return nil
	}
	if err := e.MarkStarted(); err != nil {
		return err
	}

	id := e.resolveItemID(itemID, "rsn")
	blk := e.ensureReason(id)
	if blk.done {
		return nil
	}
	blk.done = true

	if opaque != nil && opaque.HasReplayPayload() {
		copied := *opaque
		if copied.Origin == "" {
			copied.Origin = e.origin
		}
		blk.opaque = &copied
	}

	return e.emit(ModelData{
		Kind:      DataReasonDone,
		ItemID:    blk.id,
		Text:      blk.buf.String(),
		Reasoning: blk.opaque,
	})
}

// BeginToolCall opens a tracked tool call, generating a deterministic fallback call ID if omitted.
// BeginToolCall 开启一条工具调用追踪；当厂商省略 callID 时自动生成稳定的兜底编号。
func (e *StreamEmitter) BeginToolCall(itemID, callID, name string) (string, error) {
	if e.finished {
		return "", nil
	}
	if err := e.MarkStarted(); err != nil {
		return "", err
	}

	resolvedItem := e.resolveItemID(itemID, "tc")
	blk := e.ensureTool(resolvedItem)
	if callID != "" {
		blk.callID = callID
	}
	if blk.callID == "" {
		blk.callID = e.nextID("call")
	}
	if name != "" {
		blk.name = name
	}

	if blk.begun {
		return blk.itemID, nil
	}
	blk.begun = true

	err := e.emit(ModelData{
		Kind:   DataToolCallBegun,
		ItemID: blk.itemID,
		ToolCall: &ToolCall{
			ID:     blk.callID,
			Name:   blk.name,
			Origin: e.origin,
		},
	})
	return blk.itemID, err
}

// PushToolArgs appends an incremental JSON arguments fragment to an open tool call.
// PushToolArgs 向活跃工具调用追加一段增量 JSON 参数文本。
func (e *StreamEmitter) PushToolArgs(itemID, argsDelta string) error {
	if e.finished || argsDelta == "" {
		return nil
	}
	blk := e.ensureTool(e.resolveItemID(itemID, "tc"))
	blk.args.WriteString(argsDelta)
	return nil
}

// CompleteToolCall finalizes a tool call (supporting both incremental and one-shot wire formats).
// CompleteToolCall 完成一次工具调用并发射 DataToolCallDone（兼容分片流式与一次性完整参数两种协议）。
func (e *StreamEmitter) CompleteToolCall(itemID, callID, name, fullArgs, signature string) error {
	if e.finished {
		return nil
	}

	resolvedItem, err := e.BeginToolCall(itemID, callID, name)
	if err != nil {
		return err
	}

	blk := e.tools[resolvedItem]
	if blk.done {
		return nil
	}
	blk.done = true

	if callID != "" {
		blk.callID = callID
	}
	if name != "" {
		blk.name = name
	}
	if signature != "" {
		blk.signature = signature
	}

	args := blk.args.String()
	if fullArgs != "" {
		args = fullArgs
	}
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}

	return e.emit(ModelData{
		Kind:   DataToolCallDone,
		ItemID: blk.itemID,
		ToolCall: &ToolCall{
			ID:        blk.callID,
			Name:      blk.name,
			Arguments: args,
			Signature: blk.signature,
			Origin:    e.origin,
		},
	})
}

// EmitToolProgress forwards an external ACP CLI tool execution update.
// EmitToolProgress 转发外部 ACP CLI 代理上报的工具执行状态进度。
func (e *StreamEmitter) EmitToolProgress(progress ToolProgress) error {
	if e.finished {
		return nil
	}
	if err := e.MarkStarted(); err != nil {
		return err
	}
	copied := progress
	return e.emit(ModelData{
		Kind:         DataToolProgress,
		ItemID:       copied.CallID,
		ToolProgress: &copied,
	})
}

// cloneUsageDeep returns a deep copy of u including its CacheWriteTokens pointer and SubModels breakdown map.
// cloneUsageDeep 深拷贝 Usage 结构体、CacheWriteTokens 指针以及 SubModels 子模型用量字典，杜绝流式并发写读竞态。
func cloneUsageDeep(u Usage) Usage {
	out := u
	if u.CacheWriteTokens != nil {
		v := *u.CacheWriteTokens
		out.CacheWriteTokens = &v
	}
	if len(u.SubModels) > 0 {
		out.SubModels = make(map[string]ModelUsage, len(u.SubModels))
		for k, v := range u.SubModels {
			cp := v
			if v.CacheWriteTokens != nil {
				cw := *v.CacheWriteTokens
				cp.CacheWriteTokens = &cw
			}
			out.SubModels[k] = cp
		}
	}
	return out
}

// SetUsage records or updates the token usage snapshot emitted before DataFinished.
// SetUsage 记录或更新将在 DataFinished 前发射的 Token 用量快照。
func (e *StreamEmitter) SetUsage(u Usage) {
	copied := cloneUsageDeep(u)
	e.usage = &copied
}

// EmitUsage updates the stored usage snapshot and immediately emits a live DataUsage frame when the stream is still active.
// EmitUsage 更新内部用量快照并在流尚未结束时立即向前端发射一条实时 DataUsage 帧，让长耗时 ACP 子代理回合可实时刷新底部计量条。
func (e *StreamEmitter) EmitUsage(u Usage) error {
	e.SetUsage(u)
	if e.finished {
		return nil
	}
	if err := e.MarkStarted(); err != nil {
		return err
	}
	usageCopy := cloneUsageDeep(*e.usage)
	return e.emit(ModelData{
		Kind:  DataUsage,
		Usage: &usageCopy,
	})
}

// Finish flushes all still-open text, reasoning, and tool blocks, then emits Usage and DataFinished.
// Finish 自动收尾所有未关闭的文本、思考和工具块，再依次发射 DataUsage 与终态 DataFinished。
func (e *StreamEmitter) Finish(info FinishInfo) error {
	if e.finished {
		return nil
	}

	if err := e.flushOpenBlocks(); err != nil {
		return err
	}

	var finishUsage *Usage
	if e.usage != nil {
		usageCopy := cloneUsageDeep(*e.usage)
		if err := e.emit(ModelData{
			Kind:  DataUsage,
			Usage: &usageCopy,
		}); err != nil {
			return err
		}
		finalCopy := cloneUsageDeep(*e.usage)
		finishUsage = &finalCopy
	}

	e.finished = true
	finishCopy := info
	return e.emit(ModelData{
		Kind:   DataFinished,
		Usage:  finishUsage,
		Finish: &finishCopy,
	})
}

// flushOpenBlocks closes remaining open blocks in deterministic insertion order before finishing.
// flushOpenBlocks 在流结束前按插入顺序关闭所有尚未收尾的块。
func (e *StreamEmitter) flushOpenBlocks() error {
	for _, id := range e.reasonOrder {
		blk := e.reasons[id]
		if blk.done {
			continue
		}
		if err := e.SealReasoning(id, blk.opaque); err != nil {
			return err
		}
	}

	for _, id := range e.textOrder {
		if err := e.CloseText(id); err != nil {
			return err
		}
	}

	for _, id := range e.toolOrder {
		blk := e.tools[id]
		if blk.done {
			continue
		}
		if err := e.CompleteToolCall(id, blk.callID, blk.name, "", blk.signature); err != nil {
			return err
		}
	}
	return nil
}

// ensureText returns an existing text block or allocates and registers a new one.
// ensureText 获取已有文本块，或按 id 创建并登记新的文本块。
func (e *StreamEmitter) ensureText(id string) *openTextBlock {
	if blk, ok := e.texts[id]; ok {
		return blk
	}
	blk := &openTextBlock{id: id}
	e.texts[id] = blk
	e.textOrder = append(e.textOrder, id)
	return blk
}

// ensureReason returns an existing reasoning block or allocates and registers a new one.
// ensureReason 获取已有思考块，或按 id 创建并登记新的思考块。
func (e *StreamEmitter) ensureReason(id string) *openReasonBlock {
	if blk, ok := e.reasons[id]; ok {
		return blk
	}
	blk := &openReasonBlock{id: id}
	e.reasons[id] = blk
	e.reasonOrder = append(e.reasonOrder, id)
	return blk
}

// ensureTool returns an existing tool block or allocates and registers a new one.
// ensureTool 获取已有工具调用块，或按 id 创建并登记新的工具调用块。
func (e *StreamEmitter) ensureTool(id string) *openToolBlock {
	if blk, ok := e.tools[id]; ok {
		return blk
	}
	blk := &openToolBlock{itemID: id}
	e.tools[id] = blk
	e.toolOrder = append(e.toolOrder, id)
	return blk
}

// resolveItemID returns trimmed raw when non-empty, otherwise generates a unique sequence ID.
// resolveItemID 在 raw 非空时返回去空白值，否则自动生成唯一顺序编号。
func (e *StreamEmitter) resolveItemID(raw, prefix string) string {
	if trimmed := strings.TrimSpace(raw); trimmed != "" {
		return trimmed
	}
	return e.nextID(prefix)
}

// nextID increments the local sequence counter and builds a prefixed identifier.
// nextID 递增内部序号并拼接带前缀的唯一标识符。
func (e *StreamEmitter) nextID(prefix string) string {
	e.nextSeq++
	return fmt.Sprintf("%s_%d", prefix, e.nextSeq)
}

//endregion -----------------------------------------------------------------
