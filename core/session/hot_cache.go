/*
    WITTYCODE APPLICATION

	Single-slot bounded HotCache in-memory buffer, Windows-safe atomic hot_cache.json recovery, and Capsule sink helpers

    File    : core/session/hot_cache.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/17 - 22:30
	Note	: Keeps active/failed/cancelled turns out of Capsule shards and current_context.jsonl until completed or superseded.
*/

package session

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region Constants & Structs -----------------------------------------------

// Memory ceiling constants for one active HotCache aligned with Capsule shard and tool output caps.
// 单个活跃热回合的内存硬顶常量，与 Capsule 单记录 15.9 MiB 及单工具输出 4 MiB 硬顶保持一致以杜绝坏输出 OOM。
const (
	MaxHotCacheBytes           = 15_900_000
	MaxHotCacheToolOutputBytes = 4 * 1024 * 1024
	minHotOutputBudgetBytes    = 1 * 1024 * 1024
	hotCacheTruncatedMarker    = "\n... [truncated: turn memory cap reached] ..."
)

// ErrNoPendingTurn indicates Retry was invoked on a session that has no failed or cancelled HotCache.
// ErrNoPendingTurn 表示调用 Retry 时当前会话不存在可原地重试的失败或中断热回合。
var ErrNoPendingTurn = errors.New("no pending failed or cancelled turn to retry")

// PendingAttachmentRef stores lightweight ordered metadata for one text/document attachment in HotCache
// so Retry can re-evaluate visibility against current history without duplicating raw file bytes into hot_cache.json.
// PendingAttachmentRef 在 HotCache 中保存单个文本/文档附件的轻量元数据，使 Retry 能按最新可见历史重新决定复用或补发正文且不重复写入原文。
type PendingAttachmentRef struct {
	PartIndex   int    `json:"partIndex"`
	ID          int    `json:"id"`
	Name        string `json:"name"`
	SHA256      string `json:"sha256"`
	CacheSHA256 string `json:"cacheSha256,omitempty"`
	SourcePath  string `json:"sourcePath,omitempty"`
	CachePath   string `json:"cachePath,omitempty"`
	IsCached    bool   `json:"isCached,omitempty"`
	Partial     bool   `json:"partial,omitempty"`
	OrigBytes   int    `json:"origBytes,omitempty"`
	Lines       int    `json:"lines,omitempty"`
	Brief       string `json:"brief,omitempty"`
}

// HotCache represents the sole uncommitted turn slot (in-flight, cancelled, or errored) held outside Capsule.
// HotCache 表示独立于 Capsule 的单活未下沉回合槽位（流式进行中/中断/出错态），支持原地含附件或纯文本重试。
type HotCache struct {
	NeedsReview      bool                              `json:"needsReview,omitempty"`
	Recoverable      bool                              `json:"recoverable,omitempty"`
	pendingID        string                            // Process-local identity, never persisted or derived from the turn number.
	TurnSeq          uint32                            `json:"turnSeq"`
	Status           string                            `json:"status"`
	ErrorText        string                            `json:"errorText,omitempty"`
	IncompleteReason string                            `json:"incompleteReason,omitempty"`
	ModelID          string                            `json:"modelId,omitempty"`
	Origin           string                            `json:"origin,omitempty"`
	Effort           provider.Effort                   `json:"effort,omitempty"`
	Text             string                            `json:"text,omitempty"`
	UserParts        []provider.Part                   `json:"userParts,omitempty"`
	Instructions     string                            `json:"instructions,omitempty"`
	DeveloperUpdate  string                            `json:"developerUpdate,omitempty"`
	PromptState      *capsule.PromptState              `json:"promptState,omitempty"`
	AddedAttachments map[string]capsule.SeenAttachment `json:"addedAttachments,omitempty"`
	AttachmentRefs   []PendingAttachmentRef            `json:"attachmentRefs,omitempty"`
	Tools            []provider.ToolDecl               `json:"tools,omitempty"`
	WorkingDir       string                            `json:"workingDir,omitempty"`
	ServiceTier      string                            `json:"serviceTier,omitempty"`
	Shape            provider.Shape                    `json:"shape,omitempty"`
	Assistant        *provider.Message                 `json:"assistant,omitempty"`
	Usage            *provider.Usage                   `json:"usage,omitempty"`
	HasAttachments   bool                              `json:"hasAttachments,omitempty"`
	Truncated        bool                              `json:"truncated,omitempty"`
	CreatedAt        int64                             `json:"createdAt"`
	UpdatedAt        int64                             `json:"updatedAt"`
}

// PendingTurnView projects an uncommitted HotCache into a UI-ready WindowTurn plus retry capability flags.
// PendingTurnView 将未下沉的 HotCache 投影为前端可直接渲染的 WindowTurn 及双模式重试能力标识。
type PendingTurnView struct {
	NeedsReview    bool               `json:"needsReview,omitempty"`
	ContinueID     string             `json:"continueId,omitempty"`
	PendingTurnID  string             `json:"pendingTurnId"`
	Turn           capsule.WindowTurn `json:"turn"`
	HasAttachments bool               `json:"hasAttachments"`
	CanRetryText   bool               `json:"canRetryText"`
}

// RetryOptions configures an in-place Retry of the session's current pending HotCache.
// RetryOptions 配置原地重试当前未下沉失败/中断回合的参数（含去附件纯文本重试、模型覆盖与最新指令/压缩设置）。
type RetryOptions struct {
	RetryLimit          int
	RetryInterval       time.Duration
	MaxSteps            int
	Policy              ContextPolicy
	CompactVersion      string
	PendingTurnID       string
	PermissionMode      string
	ExpectedVersion     string // one-use authorization for this oversize request
	StripAttachments    bool
	Target              *SwitchTarget
	LookupModelCaps     func(modelID string) (provider.Capabilities, bool)
	ModelID             string
	SessionModelID      string
	Effort              provider.Effort
	Instructions        string
	HasInstructions     bool
	DeveloperUpdate     string
	NextPromptState     *capsule.PromptState
	ResolvePrompt       PromptResolver
	WorkingDir          string
	AutoCompactDisabled bool
	SkipCompaction      bool
	AutoCompactPercent  int
	OnInteract          provider.InteractFunc
	Summarizer          capsule.Summarizer
}

//endregion -----------------------------------------------------------------
// region Disk Persistence (Windows-Safe Atomic Write) ----------------------

// writeHotCacheAtomic writes hot to <DataRoot>/session/<sid>/hot_cache.json via CreateTemp -> Sync -> Close -> Rename.
// writeHotCacheAtomic 严格按 CreateTemp -> Sync -> Close -> Rename 顺序原子落盘 hot_cache.json，兼容 Windows NTFS 文件锁语义。
func writeHotCacheAtomic(local *core.DataLocal, sid core.SessionID, hot *HotCache) error {
	if local == nil || hot == nil {
		return nil
	}
	dstPath, err := local.SessionHotCache(sid)
	if err != nil {
		return err
	}
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create hot cache dir: %w", err)
	}
	raw, err := json.Marshal(hot)
	if err != nil {
		return fmt.Errorf("encode hot_cache.json: %w", err)
	}

	tmpFile, err := os.CreateTemp(dir, "hot_cache.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp hot_cache: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp hot_cache: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("sync temp hot_cache: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp hot_cache: %w", err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("rename hot_cache.json: %w", err)
	}
	cleanup = false
	return nil
}

// loadHotCacheFromDisk reads <DataRoot>/session/<sid>/hot_cache.json if present; missing or corrupt files do not block session open.
// loadHotCacheFromDisk 从磁盘读取 hot_cache.json（不存在返回 nil, nil）；若原状态为运行中崩溃残留则归类为 cancelled。
func loadHotCacheFromDisk(local *core.DataLocal, sid core.SessionID) (*HotCache, error) {
	if local == nil {
		return nil, nil
	}
	path, err := local.SessionHotCache(sid)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read hot_cache.json: %w", err)
	}
	var hot HotCache
	if err := json.Unmarshal(raw, &hot); err != nil {
		return nil, fmt.Errorf("decode hot_cache.json: %w", err)
	}
	if hot.Status == "" || hot.Status == "running" {
		hot.Status = TurnStatusCancelled
		if strings.TrimSpace(hot.ErrorText) == "" {
			hot.ErrorText = "turn interrupted before completion"
		}
	}
	return &hot, nil
}

// removeHotCacheFile deletes <DataRoot>/session/<sid>/hot_cache.json if it exists.
// removeHotCacheFile 删除已下沉或已清理的 hot_cache.json 本地快照文件。
func removeHotCacheFile(local *core.DataLocal, sid core.SessionID) error {
	if local == nil {
		return nil
	}
	path, err := local.SessionHotCache(sid)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

//endregion -----------------------------------------------------------------
// region Cloning, Projection & Bounded Helpers -----------------------------

// cloneHotCache creates a deep read-only copy of hot so disk writes never race against concurrent slice updates.
// cloneHotCache 对 HotCache 执行深拷贝快照，保证关闭兜底落盘与流式协程之间绝不产生切片并发竞态。
func cloneHotCache(src *HotCache) *HotCache {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.UserParts) > 0 {
		cp.UserParts = cloneParts(src.UserParts)
	}
	if len(src.Tools) > 0 {
		cp.Tools = append([]provider.ToolDecl(nil), src.Tools...)
	}
	if src.PromptState != nil {
		cp.PromptState = capsule.ClonePromptState(src.PromptState)
	}
	if len(src.AddedAttachments) > 0 {
		cp.AddedAttachments = cloneSeenAttachments(src.AddedAttachments)
	}
	if len(src.AttachmentRefs) > 0 {
		cp.AttachmentRefs = append([]PendingAttachmentRef(nil), src.AttachmentRefs...)
	}
	if src.Assistant != nil {
		msg := provider.Message{
			Role:  src.Assistant.Role,
			Parts: cloneParts(src.Assistant.Parts),
		}
		cp.Assistant = &msg
	}
	if src.Usage != nil {
		u := cloneUsage(*src.Usage)
		cp.Usage = &u
	}
	return &cp
}

// cloneParts deep-copies a slice of provider.Part including image byte buffers, reasoning, and tool calls.
// cloneParts 深拷贝 provider.Part 切片，完整隔离图片字节切片、思考块与工具调用对象。
func cloneParts(parts []provider.Part) []provider.Part {
	if len(parts) == 0 {
		return nil
	}
	out := make([]provider.Part, len(parts))
	for i, p := range parts {
		cp := p
		if p.Image != nil {
			img := *p.Image
			if len(p.Image.Data) > 0 {
				img.Data = append([]byte(nil), p.Image.Data...)
			}
			cp.Image = &img
		}
		if p.Reasoning != nil {
			r := *p.Reasoning
			if p.Reasoning.Opaque != nil {
				op := *p.Reasoning.Opaque
				r.Opaque = &op
			}
			cp.Reasoning = &r
		}
		if p.ToolCall != nil {
			tc := *p.ToolCall
			cp.ToolCall = &tc
		}
		if p.ToolResult != nil {
			tr := *p.ToolResult
			cp.ToolResult = &tr
		}
		out[i] = cp
	}
	return out
}

// stripHeavyAttachmentBytes removes bulky binary/data-URL bytes from an already-persisted HotCache to free RAM on inactive sessions.
// stripHeavyAttachmentBytes 释放已落盘热回合在非活跃会话内存中的大图片/媒体字节载荷，仅保留轻量元数据，重试或下沉时再按需回读。
func stripHeavyAttachmentBytes(hot *HotCache) {
	if hot == nil || len(hot.UserParts) == 0 {
		return
	}
	for i := range hot.UserParts {
		if hot.UserParts[i].Kind == provider.PartImage && hot.UserParts[i].Image != nil {
			hot.UserParts[i].Image.Data = nil
			hot.UserParts[i].Image.DataURL = ""
		}
	}
}

// estimatePartsBytes returns an approximate UTF-8/binary byte footprint for parts to enforce HotCache memory caps.
// estimatePartsBytes 估算消息内容块切片的内存字节占用，用于计算热回合输出预算硬顶。
func estimatePartsBytes(parts []provider.Part) int {
	total := 0
	for _, p := range parts {
		total += len(p.Text)
		if p.Image != nil {
			total += len(p.Image.Data) + len(p.Image.DataURL)
		}
		if p.Reasoning != nil {
			total += len(p.Reasoning.Text)
		}
		if p.ToolCall != nil {
			total += len(p.ToolCall.Name) + len(p.ToolCall.Arguments)
		}
		if p.ToolResult != nil {
			total += len(p.ToolResult.Output)
		}
	}
	return total
}

// cloneSeenAttachments deep-copies a SHA-256 keyed SeenAttachment map (nil when empty).
// cloneSeenAttachments 深拷贝按 SHA-256 索引的已发附件映射表（空时返回 nil）。
func cloneSeenAttachments(src map[string]capsule.SeenAttachment) map[string]capsule.SeenAttachment {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]capsule.SeenAttachment, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// isAttachmentPartText reports whether a PartText payload is a formatted file/media attachment block rather than plain user prose.
// isAttachmentPartText 判断纯文本内容块是否为格式化的文件或媒体附件载荷（兼容新版 <file ...> 标签与旧版文本前缀），以便自动命名与纯文本重试准确识别。
func isAttachmentPartText(text string) bool {
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "<file ") ||
		strings.HasPrefix(t, "[Attached file:") ||
		strings.HasPrefix(t, "[Attached video:") ||
		strings.HasPrefix(t, "[Video ") ||
		strings.HasPrefix(t, "[Animated GIF ")
}

// detectHasAttachments reports whether userParts contain any non-text media or formatted attachment payload.
// detectHasAttachments 判断本轮用户输入是否携带图片、视频抽帧或文件附件载荷。
func detectHasAttachments(userParts []provider.Part, plainText string) bool {
	if len(userParts) > 1 {
		return true
	}
	for _, p := range userParts {
		if p.Kind != provider.PartText {
			return true
		}
		if isAttachmentPartText(p.Text) {
			return true
		}
	}
	if len(userParts) == 1 && strings.TrimSpace(plainText) == "" && strings.TrimSpace(userParts[0].Text) != "" {
		return true
	}
	return false
}

// appendBoundedString appends delta to dst without exceeding remaining bytes, trimming on a valid UTF-8 rune boundary.
// Returns the exact appended chunk (including truncation marker when capped), byte count written, and capped flag.
// appendBoundedString 在不超过 remaining 字节预算的前提下按 UTF-8 安全边界追加增量文本，返回实际追加片段、写入字节数与是否触顶。
func appendBoundedString(dst *strings.Builder, delta string, remaining int) (string, int, bool) {
	if delta == "" {
		return "", 0, false
	}
	if remaining <= 0 {
		return "", 0, true
	}
	if len(delta) <= remaining {
		dst.WriteString(delta)
		return delta, len(delta), false
	}
	cut := remaining
	for cut > 0 && !utf8.RuneStart(delta[cut]) {
		cut--
	}
	chunk := delta[:cut] + hotCacheTruncatedMarker
	dst.WriteString(chunk)
	return chunk, len(chunk), true
}

// jsonEncodedLen computes the exact byte length of s inside a Go encoding/json string literal (excluding outer quotes) without allocating.
// Matches len(json.Marshal(s)) - 2 across quotes, backslashes, ASCII controls, HTML escapes (<>&), U+2028/U+2029, and invalid UTF-8 bytes.
// jsonEncodedLen 零分配精确计算字符串 s 经 Go encoding/json 序列化后的字节长度（不含首尾双引号），与 len(json.Marshal(s))-2 逐字节一致。
func jsonEncodedLen(s string) int {
	total := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			total += jsonASCIIEncodedLen(b)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			total += 3 // encoding/json writes UTF-8 U+FFFD (\xef\xbf\xbd)
		} else if r == '\u2028' || r == '\u2029' {
			total += 6 // \u2028 or \u2029
		} else {
			total += size
		}
		i += size
	}
	return total
}

// jsonASCIIEncodedLen returns the encoded byte length of one ASCII byte inside a Go encoding/json string literal.
// jsonASCIIEncodedLen 返回单个 ASCII 字节在 Go encoding/json 字符串字面量中的转义后字节长度。
func jsonASCIIEncodedLen(b byte) int {
	switch b {
	case '"', '\\', '\b', '\f', '\n', '\r', '\t':
		return 2
	case '<', '>', '&':
		return 6
	}
	if b < 0x20 {
		return 6 // \u00XX
	}
	return 1
}

// truncateStringByJSONLen slices s on a valid UTF-8 boundary so jsonEncodedLen(out) <= maxEncodedBytes.
// truncateStringByJSONLen 按 UTF-8 安全边界截断字符串 s，使截取结果的 JSON 编码长度不超过 maxEncodedBytes。
func truncateStringByJSONLen(s string, maxEncodedBytes int) string {
	if maxEncodedBytes <= 0 || s == "" {
		return ""
	}
	used := 0
	for i := 0; i < len(s); {
		b := s[i]
		var stepLen, stepSize int
		if b < utf8.RuneSelf {
			stepLen = jsonASCIIEncodedLen(b)
			stepSize = 1
		} else {
			r, size := utf8.DecodeRuneInString(s[i:])
			stepSize = size
			if r == utf8.RuneError && size == 1 {
				stepLen = 3
			} else if r == '\u2028' || r == '\u2029' {
				stepLen = 6
			} else {
				stepLen = size
			}
		}
		if used+stepLen > maxEncodedBytes {
			return s[:i]
		}
		used += stepLen
		i += stepSize
	}
	return s
}

// boundedJSONChunk checks the serialized budget without storing a second copy of an accepted delta.
// boundedJSONChunk 按序列化字节计算剩余额度，不保留已接收增量的第二份正文。
func boundedJSONChunk(delta string, remaining int) (string, int, bool) {
	if delta == "" {
		return "", 0, false
	}
	if remaining <= 0 {
		return "", 0, true
	}
	n := jsonEncodedLen(delta)
	if n <= remaining {
		return delta, n, false
	}
	chunk := truncateStringByJSONLen(delta, remaining) + hotCacheTruncatedMarker
	return chunk, jsonEncodedLen(chunk), true
}

// hotCacheToTurnRecord converts a HotCache into a durable capsule.TurnRecord ready to sink into Capsule.
// hotCacheToTurnRecord 将未下沉的热回合转换为可正式写入 Capsule 的 TurnRecord。
func hotCacheToTurnRecord(hot *HotCache, turnSeq uint32) capsule.TurnRecord {
	msgs := make([]provider.Message, 0, 3)
	if strings.TrimSpace(hot.DeveloperUpdate) != "" {
		msgs = append(msgs, provider.Message{
			Role:  provider.RoleDeveloper,
			Parts: []provider.Part{{Kind: provider.PartText, Text: hot.DeveloperUpdate}},
		})
	}
	if len(hot.UserParts) > 0 {
		msgs = append(msgs, provider.Message{
			Role:  provider.RoleUser,
			Parts: cloneParts(hot.UserParts),
		})
	} else if strings.TrimSpace(hot.Text) != "" {
		msgs = append(msgs, provider.Message{
			Role:  provider.RoleUser,
			Parts: []provider.Part{{Kind: provider.PartText, Text: strings.TrimSpace(hot.Text)}},
		})
	}
	if hot.Assistant != nil && len(hot.Assistant.Parts) > 0 {
		msgs = append(msgs, provider.Message{
			Role:  provider.RoleAssistant,
			Parts: cloneParts(hot.Assistant.Parts),
		})
	}
	status := hot.Status
	if status == "" || status == "running" {
		status = TurnStatusCancelled
	}
	var usageCopy *provider.Usage
	if hot.Usage != nil {
		u := cloneUsage(*hot.Usage)
		usageCopy = &u
	}
	return capsule.TurnRecord{
		TurnSeq:          turnSeq,
		ModelID:          hot.ModelID,
		Effort:           hot.Effort,
		Status:           status,
		ErrorText:        strings.TrimSpace(hot.ErrorText),
		IncompleteReason: strings.TrimSpace(hot.IncompleteReason),
		Messages:         msgs,
		Usage:            usageCopy,
		CreatedAt:        hot.CreatedAt,
	}
}

// hotCacheToWindowTurn projects a HotCache into a capsule.WindowTurn for instant UI restoration.
// hotCacheToWindowTurn 将未下沉的热回合投影为 WindowTurn 渲染结构，供打开/重启会话秒级恢复失败卡片。
func hotCacheToWindowTurn(hot *HotCache) capsule.WindowTurn {
	wt := capsule.WindowTurn{
		TurnSeq:          hot.TurnSeq,
		ModelID:          hot.ModelID,
		Effort:           hot.Effort,
		Status:           hot.Status,
		ErrorText:        strings.TrimSpace(hot.ErrorText),
		IncompleteReason: strings.TrimSpace(hot.IncompleteReason),
		CreatedAt:        hot.CreatedAt,
	}
	if hot.Usage != nil {
		u := cloneUsage(*hot.Usage)
		wt.Usage = &u
	}
	if len(hot.UserParts) > 0 {
		wt.UserBlocks = partsToUserWindowBlocks(hot.UserParts)
	} else if strings.TrimSpace(hot.Text) != "" {
		wt.UserBlocks = []capsule.WindowBlock{{Kind: "text", Text: strings.TrimSpace(hot.Text)}}
	}
	if hot.Assistant != nil && len(hot.Assistant.Parts) > 0 {
		wt.AssistantBlocks = partsToWindowBlocks(hot.Assistant.Parts)
	}
	return wt
}

// partsToUserWindowBlocks converts user provider.Part items into UI WindowBlocks while compacting bulky <file> attachment payloads.
// partsToUserWindowBlocks 将用户输入块映射为前端 WindowBlock，并将超长 <file> 附件文本压缩为紧凑标签。
func partsToUserWindowBlocks(parts []provider.Part) []capsule.WindowBlock {
	blocks := partsToWindowBlocks(parts)
	for i := range blocks {
		if blocks[i].Kind == "text" {
			capsule.DecorateFileBlock(&blocks[i])
		}
	}
	return blocks
}

// partsToWindowBlocks converts vendor-neutral provider.Part items into structured capsule.WindowBlock entries.
// partsToWindowBlocks 将中性 provider.Part 切片映射为前端结构化渲染块 WindowBlock。
func partsToWindowBlocks(parts []provider.Part) []capsule.WindowBlock {
	out := make([]capsule.WindowBlock, 0, len(parts))
	for _, p := range parts {
		switch p.Kind {
		case provider.PartText:
			if p.Text != "" {
				out = append(out, capsule.WindowBlock{Kind: "text", Text: p.Text})
			}
		case provider.PartImage:
			if p.Image != nil {
				dataURL := strings.TrimSpace(p.Image.DataURL)
				mime := strings.TrimSpace(p.Image.MimeType)
				if dataURL == "" && len(p.Image.Data) > 0 {
					if mime == "" {
						mime = "image/png"
					}
					dataURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(p.Image.Data)
				}
				if dataURL != "" {
					out = append(out, capsule.WindowBlock{
						Kind:     "image",
						MimeType: mime,
						DataURL:  dataURL,
					})
				}
			}
		case provider.PartReasoning:
			if p.Reasoning != nil && p.Reasoning.Text != "" {
				out = append(out, capsule.WindowBlock{Kind: "reasoning", Text: p.Reasoning.Text})
			}
		case provider.PartToolCall:
			if p.ToolCall != nil {
				out = append(out, capsule.WindowBlock{
					Kind:     "tool_call",
					CallID:   p.ToolCall.ID,
					ToolName: p.ToolCall.Name,
					Args:     p.ToolCall.Arguments,
				})
			}
		}
	}
	return out
}

//endregion -----------------------------------------------------------------
