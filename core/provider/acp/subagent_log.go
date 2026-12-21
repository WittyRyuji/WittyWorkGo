/*
    WITTYCODE APPLICATION

	Fail-closed Antigravity ACP sidecar transcript telemetry collector for real per-subagent model and token accounting

    File    : core/provider/acp/subagent_log.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 23:55
	Note	: Pure stdlib Layer 0 incremental JSONL cursor with strict ~/.gemini symlink allowlist, UNC/dangling-symlink guards, half-line safety, and root-context isolation.
*/

package acp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"wittycode/core/provider"
)

// region Constants & Path Allowlist Patterns -------------------------------

// Sidecar transcript scanning limits and real-time progress throttle interval.
// 侧车日志单行读取上限（512 KiB）与流式子代理进度推送最小节流间隔（350ms）。
const (
	maxTranscriptLineBytes  int64 = 512 * 1024
	subagentPollMinInterval       = 350 * time.Millisecond
)

// antigravityUUIDRe matches canonical lowercase/uppercase hyphenated UUIDv4 session and subagent conversation identifiers.
// antigravityUUIDRe 严格匹配标准 36 位带连字符的 UUID 会话与子代理标识。
var antigravityUUIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// antigravityRelTranscriptRe enforces that sidecar reads stay strictly within .gemini/{antigravity-cli,antigravity}/brain/<uuid>/.system_generated/logs/transcript.jsonl.
// antigravityRelTranscriptRe 强制校验相对 .gemini 的路径格式，防止不可信 logAbsoluteUri 逃逸读取任意本机文件。
var antigravityRelTranscriptRe = regexp.MustCompile(`(?i)^(?:antigravity-cli|antigravity)/brain/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/\.system_generated/logs/transcript\.jsonl$`)

// antigravityHomeDirFn resolves the current user's home directory (injectable in offline unit tests).
// antigravityHomeDirFn 获取当前用户主目录（支持离线单元测试注入隔离目录，绝不触碰真实宿主目录）。
var antigravityHomeDirFn = os.UserHomeDir

//endregion -----------------------------------------------------------------
// region Sidecar Data Types ------------------------------------------------

// acpSubagentSeatSnapshot persists cumulative per-subagent seat telemetry across turns so TeamPane shows full seat totals while Usage.SubModels records per-turn deltas.
// acpSubagentSeatSnapshot 跨回合保存单个子代理席位的累计统计，使 Team 面板展示该子代理累计消耗而 Usage.SubModels 严格只计本轮增量。
type acpSubagentSeatSnapshot struct {
	Model  string `json:"model,omitempty"`
	Steps  int    `json:"steps,omitempty"`
	Input  int    `json:"input,omitempty"`
	Cached int    `json:"cached,omitempty"`
	Output int    `json:"output,omitempty"`
}

// transcriptCursor incrementally tails one Antigravity transcript.jsonl file with half-line safety and step deduplication.
// transcriptCursor 增量扫描单个 Antigravity transcript.jsonl 文件，具备未换行半行保护、512 KiB 排空限流、截断恢复与步骤去重能力。
type transcriptCursor struct {
	path            string
	offset          int64
	verifiedLive    bool
	seenSteps       map[int64]struct{}
	steps           int
	latestModel     string
	totalInput      int
	totalCached     int
	totalOutput     int
	lastContextUsed int
	byModel         map[string]provider.ModelUsage
}

// trackedSubagent maintains per-subagent launch metadata, incremental transcript cursor, and wire token fallback for one ACP turn.
// trackedSubagent 在单轮 ACP 执行期维护单个子代理的母调用 ID、跨轮基线快照、侧车日志游标及协议直推用量。
type trackedSubagent struct {
	convID     string
	callID     string
	name       string
	title      string
	logURI     string
	rawSummary string
	lastStatus string
	base       acpSubagentSeatSnapshot
	cursor     *transcriptCursor
	wireModel  string
	wireUsage  provider.ModelUsage
	hasWire    bool
	lastEmit   time.Time
}

//endregion -----------------------------------------------------------------
// region Fail-Closed Path Allowlist ----------------------------------------

// resolveAntigravityTranscriptPath validates rawURIOrPath against the strict ~/.gemini/{antigravity-cli,antigravity}/brain/<uuid>/.system_generated/logs/transcript.jsonl allowlist.
// resolveAntigravityTranscriptPath 对模型工具输出的 logAbsoluteUri 执行防 UNC、防悬空符号链接、EvalSymlinks 与严格目录白名单校验（Fail-Closed）。
func resolveAntigravityTranscriptPath(rawURIOrPath string) (string, bool) {
	localPath, ok := parseLocalTranscriptURIOrPath(rawURIOrPath)
	if !ok {
		return "", false
	}
	home, err := antigravityHomeDirFn()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", false
	}
	geminiRoot, err := evalSymlinksNearest(filepath.Join(home, ".gemini"))
	if err != nil {
		return "", false
	}
	resolvedTarget, err := evalSymlinksNearest(localPath)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(geminiRoot, resolvedTarget)
	if err != nil || rel == "" || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", false
	}
	if !antigravityRelTranscriptRe.MatchString(filepath.ToSlash(rel)) {
		return "", false
	}
	return resolvedTarget, true
}

// rootAntigravityTranscriptPath probes the user's .gemini brain roots for an existing transcript matching acpSessionID (root or subagent UUID).
// rootAntigravityTranscriptPath 在用户 .gemini 目录下探测与给定 UUID 匹配的 Antigravity transcript.jsonl 路径。
func rootAntigravityTranscriptPath(acpSessionID string) (string, bool) {
	sid := strings.TrimSpace(acpSessionID)
	if !antigravityUUIDRe.MatchString(sid) {
		return "", false
	}
	home, err := antigravityHomeDirFn()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", false
	}
	lowerSID := strings.ToLower(sid)
	for _, rootName := range []string{"antigravity-cli", "antigravity"} {
		cand := filepath.Join(home, ".gemini", rootName, "brain", lowerSID, ".system_generated", "logs", "transcript.jsonl")
		if info, statErr := os.Stat(cand); statErr == nil && !info.IsDir() {
			if verified, ok := resolveAntigravityTranscriptPath(cand); ok {
				return verified, true
			}
		}
	}
	return "", false
}

// parseLocalTranscriptURIOrPath converts a file:// URI or plain local path into a clean local path, strictly rejecting UNC/SMB paths before any OS stat.
// parseLocalTranscriptURIOrPath 将 file:// URI 或本地路径解析为规范本机绝对路径，并在触碰文件系统前拦截所有 UNC/SMB 网络路径（含 file:////host）。
func parseLocalTranscriptURIOrPath(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	var candidate string
	if strings.HasPrefix(strings.ToLower(trimmed), "file://") {
		u, err := url.Parse(trimmed)
		if err != nil || !strings.EqualFold(u.Scheme, "file") {
			return "", false
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", false
		}
		p := u.Path
		// Reject file:////attacker/share where u.Host is empty but u.Path starts with "//".
		if strings.HasPrefix(p, "//") || strings.HasPrefix(p, `\\`) {
			return "", false
		}
		if len(p) >= 3 && p[0] == '/' && isASCIIAlpha(p[1]) && p[2] == ':' {
			p = p[1:]
		}
		candidate = filepath.FromSlash(p)
	} else {
		if strings.Contains(trimmed, "://") || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
			return "", false
		}
		candidate = trimmed
	}
	if strings.TrimSpace(candidate) == "" || strings.HasPrefix(candidate, `\\`) || strings.HasPrefix(candidate, "//") {
		return "", false
	}
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", false
	}
	clean := filepath.Clean(abs)
	if strings.HasPrefix(clean, `\\`) || strings.HasPrefix(clean, "//") {
		return "", false
	}
	if runtime.GOOS == "windows" {
		if len(clean) < 3 || !isASCIIAlpha(clean[0]) || clean[1] != ':' || clean[2] != '\\' {
			return "", false
		}
	}
	return clean, true
}

// evalSymlinksNearest resolves symlinks on target or its nearest existing ancestor, rejecting dangling symlinks outright.
// evalSymlinksNearest 对目标路径或最近的已存在父目录执行 EvalSymlinks 解析，并显式拒绝指向外部目标的悬空符号链接。
func evalSymlinksNearest(target string) (string, error) {
	clean := filepath.Clean(target)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return normalizeResolvedCase(filepath.Clean(resolved)), nil
	}
	// If clean itself is a dangling symlink (Lstat succeeds as ModeSymlink while EvalSymlinks failed), fail closed immediately.
	if fi, lErr := os.Lstat(clean); lErr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", os.ErrPermission
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return normalizeResolvedCase(clean), nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if fi, lErr := os.Lstat(cur); lErr == nil && fi.Mode()&os.ModeSymlink != 0 {
			if _, eErr := filepath.EvalSymlinks(cur); eErr != nil {
				return "", os.ErrPermission
			}
		}
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return normalizeResolvedCase(filepath.Clean(filepath.Join(parts...))), nil
		}
	}
}

// normalizeResolvedCase canonicalizes Windows drive letter casing so filepath.Rel succeeds reliably across EvalSymlinks outputs.
// normalizeResolvedCase 规范化 Windows 盘符大小写，确保 EvalSymlinks 返回的路径可直接用于 filepath.Rel 校验。
func normalizeResolvedCase(p string) string {
	if runtime.GOOS == "windows" && len(p) >= 2 && isASCIIAlpha(p[0]) && p[1] == ':' {
		return strings.ToUpper(p[:1]) + p[1:]
	}
	return p
}

// isASCIIAlpha reports whether b is an ASCII letter A-Z or a-z.
// isASCIIAlpha 判断单个字节是否为 ASCII 英文字母。
func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

//endregion -----------------------------------------------------------------
// region Incremental Transcript Cursor -------------------------------------

// newTranscriptCursor constructs an incremental scanner anchored at initialOffset bytes inside path.
// newTranscriptCursor 创建从指定字节偏移起增量扫描 transcript.jsonl 的游标实例。
func newTranscriptCursor(path string, initialOffset int64) *transcriptCursor {
	if initialOffset < 0 {
		initialOffset = 0
	}
	return &transcriptCursor{
		path:      path,
		offset:    initialOffset,
		seenSteps: make(map[int64]struct{}),
		byModel:   make(map[string]provider.ModelUsage),
	}
}

// poll reads all newly completed newline-terminated JSONL lines since c.offset, preserving partial trailing lines and re-verifying symlinks on first live open.
// poll 从 c.offset 起读取全部已完成换行的 JSONL 记录，首次实开复核白名单防 TOCTOU 替换，遇截断自动复位，遇末尾半行不前移偏移。
func (c *transcriptCursor) poll() bool {
	if c == nil || c.path == "" {
		return false
	}
	if !c.verifiedLive {
		if info, err := os.Stat(c.path); err != nil || info.IsDir() {
			return false
		}
		if verified, ok := resolveAntigravityTranscriptPath(c.path); !ok {
			return false
		} else {
			c.path = verified
			c.verifiedLive = true
		}
	}
	f, err := os.Open(c.path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	if info, statErr := f.Stat(); statErr == nil && info.Size() < c.offset {
		c.offset = 0
		clear(c.seenSteps)
		c.steps = 0
		c.latestModel = ""
		c.totalInput = 0
		c.totalCached = 0
		c.totalOutput = 0
		c.lastContextUsed = 0
		clear(c.byModel)
	}
	if c.offset > 0 {
		if _, err := f.Seek(c.offset, io.SeekStart); err != nil {
			return false
		}
	}

	reader := bufio.NewReaderSize(f, 64*1024)
	changed := false
	for {
		lineStart := c.offset
		line, totalBytes, complete, oversized, readErr := readTranscriptLine(reader, maxTranscriptLineBytes)
		if !complete {
			break
		}
		c.offset += totalBytes
		if !oversized && bytes.Contains(line, []byte(`"PLANNER_RESPONSE"`)) {
			var rec struct {
				StepIndex       *int   `json:"step_index"`
				Type            string `json:"type"`
				Model           string `json:"model"`
				InputTokens     int    `json:"input_tokens"`
				CacheReadTokens int    `json:"cache_read_tokens"`
				OutputTokens    int    `json:"output_tokens"`
			}
			if json.Unmarshal(line, &rec) == nil && rec.Type == "PLANNER_RESPONSE" {
				dedupKey := -(lineStart + 1)
				if rec.StepIndex != nil {
					dedupKey = int64(*rec.StepIndex)
				}
				if _, exists := c.seenSteps[dedupKey]; !exists {
					c.seenSteps[dedupKey] = struct{}{}
					c.steps++
					inTok := max(0, rec.InputTokens)
					cacheTok := max(0, rec.CacheReadTokens)
					outTok := max(0, rec.OutputTokens)
					c.totalInput += inTok
					c.totalCached += cacheTok
					c.totalOutput += outTok
					if inTok+cacheTok > 0 {
						c.lastContextUsed = inTok + cacheTok
					}
					normModel := normalizeAntigravityModelID(rec.Model)
					if normModel != "" {
						c.latestModel = normModel
						cur := c.byModel[normModel]
						cur.InputTokens += inTok
						cur.CachedTokens += cacheTok
						cur.OutputTokens += outTok
						c.byModel[normModel] = cur
					}
					changed = true
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	return changed
}

// readTranscriptLine reads one bounded line from r; lines exceeding maxBytes are drained without buffering.
// complete is true ONLY when the line ended with '\n' so partially flushed JSONL writes are never prematurely consumed.
// readTranscriptLine 从 r 中按字节上界读取单行；仅当行以 '\n' 完整结束时返回 complete=true，防止消费写入中的半截行。
func readTranscriptLine(r *bufio.Reader, maxBytes int64) (line []byte, totalBytes int64, complete bool, oversized bool, err error) {
	var buf []byte
	for {
		frag, rErr := r.ReadSlice('\n')
		totalBytes += int64(len(frag))
		if int64(len(buf))+int64(len(frag)) > maxBytes {
			buf = nil
			oversized = true
			for errors.Is(rErr, bufio.ErrBufferFull) {
				var more []byte
				more, rErr = r.ReadSlice('\n')
				totalBytes += int64(len(more))
			}
			if rErr == nil {
				return nil, totalBytes, true, true, nil
			}
			return nil, totalBytes, false, true, rErr
		}
		if len(frag) > 0 {
			buf = append(buf, frag...)
		}
		if errors.Is(rErr, bufio.ErrBufferFull) {
			continue
		}
		if rErr == nil {
			return buf, totalBytes, true, false, nil
		}
		return nil, totalBytes, false, false, rErr
	}
}

// normalizeAntigravityModelID prefixes raw Antigravity transcript model names with "acp:antigravity:".
// normalizeAntigravityModelID 将 Antigravity 侧车日志中的原始模型名规整为统一的 "acp:antigravity:<model>" 标识。
func normalizeAntigravityModelID(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(clean), "acp:") {
		return clean
	}
	return "acp:antigravity:" + clean
}

//endregion -----------------------------------------------------------------
// region ACP Turn Telemetry Integration ------------------------------------

// anchorRootAntigravityTranscript anchors the root session transcript cursor at the file's current EOF before session/prompt runs.
// anchorRootAntigravityTranscript 在发送 session/prompt 前将主会话侧车日志游标锚定至当前文件尾，避免把上一轮历史重复计入本轮。
func anchorRootAntigravityTranscript(m *acpTurnMetrics, sessionID string) {
	if m == nil || m.profileID != "antigravity" || strings.TrimSpace(sessionID) == "" {
		return
	}
	if path, ok := rootAntigravityTranscriptPath(sessionID); ok {
		var off int64
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			off = info.Size()
		}
		m.rootTranscript = newTranscriptCursor(path, off)
	}
}

// ensureRootTranscriptLazy attaches the root Antigravity transcript cursor for fresh session/new runs once agy creates the file on disk.
// ensureRootTranscriptLazy 为新建会话（!resumed）在 agy 创建 transcript.jsonl 后延迟挂接游标并从 0 偏移采集本轮全部步骤。
func ensureRootTranscriptLazy(m *acpTurnMetrics) {
	if m == nil || m.profileID != "antigravity" || m.rootTranscript != nil || m.resumed {
		return
	}
	if path, ok := rootAntigravityTranscriptPath(m.acpSessionID); ok {
		m.rootTranscript = newTranscriptCursor(path, 0)
	}
}

// extractSubagentLaunchInfo parses conversationId, logAbsoluteUri, and any non-JSON text summary from an invoke_subagent tool output.
// extractSubagentLaunchInfo 从 invoke_subagent 工具输出中解析子代理 conversationId、logAbsoluteUri 及可选同步文本摘要（兼容裸 JSON、JSON 字符串字面量与前导文本）。
func extractSubagentLaunchInfo(rawOutput string) (convID, logURI, summary string) {
	trimmed := strings.TrimSpace(rawOutput)
	if trimmed == "" {
		return "", "", ""
	}
	if trimmed[0] == '"' {
		var unwrapped string
		if json.Unmarshal([]byte(trimmed), &unwrapped) == nil && strings.TrimSpace(unwrapped) != "" {
			trimmed = strings.TrimSpace(unwrapped)
		}
	}
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start < 0 || end <= start {
		return "", "", ""
	}
	prefixSummary := strings.TrimSpace(trimmed[:start])
	suffixSummary := strings.TrimSpace(trimmed[end+1:])
	if prefixSummary != "" && !strings.HasPrefix(strings.ToLower(prefixSummary), "created the following subagent") {
		summary = prefixSummary
	}
	if suffixSummary != "" {
		if summary != "" {
			summary += "\n" + suffixSummary
		} else {
			summary = suffixSummary
		}
	}
	blob := trimmed[start : end+1]
	var doc struct {
		ConversationID string `json:"conversationId"`
		ConvIDSnake    string `json:"conversation_id"`
		LogURI         string `json:"logAbsoluteUri"`
		LogURISnake    string `json:"log_absolute_uri"`
		Output         string `json:"output"`
		Text           string `json:"text"`
		Result         *struct {
			ConversationID string `json:"conversationId"`
			ConvIDSnake    string `json:"conversation_id"`
			LogURI         string `json:"logAbsoluteUri"`
			LogURISnake    string `json:"log_absolute_uri"`
		} `json:"result"`
	}
	if json.Unmarshal([]byte(blob), &doc) != nil {
		return "", "", ""
	}
	convID = firstNonEmpty(doc.ConversationID, doc.ConvIDSnake)
	logURI = firstNonEmpty(doc.LogURI, doc.LogURISnake)
	if doc.Result != nil {
		if convID == "" {
			convID = firstNonEmpty(doc.Result.ConversationID, doc.Result.ConvIDSnake)
		}
		if logURI == "" {
			logURI = firstNonEmpty(doc.Result.LogURI, doc.Result.LogURISnake)
		}
	}
	if (convID == "" || logURI == "") && (doc.Output != "" || doc.Text != "") {
		inner := firstNonEmpty(doc.Output, doc.Text)
		if inner != rawOutput {
			ic, il, isum := extractSubagentLaunchInfo(inner)
			if convID == "" {
				convID = ic
			}
			if logURI == "" {
				logURI = il
			}
			if summary == "" {
				summary = isum
			}
		}
	}
	return strings.TrimSpace(convID), strings.TrimSpace(logURI), strings.TrimSpace(summary)
}

// extractSubagentRecipientFromInput extracts a target UUID from send_message tool input arguments.
// When allowConvID is false, only explicit Recipient/recipient fields are accepted so non-send tools carrying conversationId never match.
// extractSubagentRecipientFromInput 从 send_message 入参中提取目标子代理 UUID；非显式 send_message 帧仅采纳 Recipient 字段以防误拦截 manage_subagents。
func extractSubagentRecipientFromInput(rawInput json.RawMessage, allowConvID bool) string {
	trimmed := strings.TrimSpace(string(rawInput))
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return ""
	}
	var doc struct {
		Recipient      string `json:"Recipient"`
		RecipientLower string `json:"recipient"`
		ConversationID string `json:"conversationId"`
		ConvIDSnake    string `json:"conversation_id"`
	}
	if json.Unmarshal(rawInput, &doc) != nil {
		return ""
	}
	cand := firstNonEmpty(doc.Recipient, doc.RecipientLower)
	if cand == "" && allowConvID {
		cand = firstNonEmpty(doc.ConversationID, doc.ConvIDSnake)
	}
	if !antigravityUUIDRe.MatchString(cand) {
		return ""
	}
	return cand
}

// unwrapNonJSONSummary normalizes a plain-text or JSON-quoted non-object tool output string for subagent rawSummary retention.
// unwrapNonJSONSummary 解包纯文本或 JSON 字符串字面量形式的工具输出（排除 JSON 对象载荷），用于保留子代理报错或收尾摘要。
func unwrapNonJSONSummary(outText string) string {
	s := strings.TrimSpace(outText)
	if strings.HasPrefix(s, "\"") {
		var unwrapped string
		if json.Unmarshal([]byte(s), &unwrapped) == nil {
			s = strings.TrimSpace(unwrapped)
		}
	}
	if strings.HasPrefix(s, "{") {
		return ""
	}
	return s
}

// extractChildSubagentConvID extracts a UUID prefix from a subagent child tool call ID formatted as "<convId>:<childCall>".
// extractChildSubagentConvID 从形如 "<convId>:call_..." 的子工具调用 ID 中提取归属子代理的 UUID 前缀。
func extractChildSubagentConvID(callID string) string {
	idx := strings.IndexByte(callID, ':')
	if idx <= 0 {
		return ""
	}
	prefix := strings.TrimSpace(callID[:idx])
	if !antigravityUUIDRe.MatchString(prefix) {
		return ""
	}
	return strings.ToLower(prefix)
}

// attachAntigravitySubagent ensures convID has a trackedSubagent backed by a verified transcriptCursor and any prior-turn seat baseline.
// attachAntigravitySubagent 确保指定 convID 在本轮挂接白名单侧车游标与跨轮累计基线快照，供 invoke_subagent、send_message 与子工具共用。
func attachAntigravitySubagent(
	m *acpTurnMetrics,
	convID, logURI, resolvedPath, callID, kind, title, status, summary string,
) *trackedSubagent {
	if m == nil || convID == "" || resolvedPath == "" {
		return nil
	}
	normConvID := strings.ToLower(strings.TrimSpace(convID))
	if m.subagents == nil {
		m.subagents = make(map[string]*trackedSubagent)
	}
	sub, exists := m.subagents[normConvID]
	if !exists {
		var initOff int64
		if m.offsetLookup != nil {
			initOff = m.offsetLookup(resolvedPath)
		}
		var baseSnap acpSubagentSeatSnapshot
		if m.subSnapLookup != nil {
			baseSnap = m.subSnapLookup(normConvID)
		}
		sub = &trackedSubagent{
			convID:     convID,
			callID:     callID,
			name:       kind,
			title:      title,
			logURI:     logURI,
			rawSummary: summary,
			lastStatus: status,
			base:       baseSnap,
			cursor:     newTranscriptCursor(resolvedPath, initOff),
		}
		m.subagents[normConvID] = sub
		return sub
	}
	if callID != "" {
		sub.callID = callID
	}
	if kind != "" {
		sub.name = kind
	}
	if title != "" {
		sub.title = title
	}
	if logURI != "" && sub.logURI == "" {
		sub.logURI = logURI
	}
	if summary != "" {
		sub.rawSummary = summary
	}
	if status != "" {
		sub.lastStatus = status
	}
	return sub
}

// registerOrPollSubagentFromTool registers Antigravity sidecar cursors on invoke_subagent / send_message and captures wire metadata.
// registerOrPollSubagentFromTool 在 invoke_subagent 或跨轮 send_message 时登记白名单侧车游标并吸收协议层子代理用量。
func registerOrPollSubagentFromTool(
	m *acpTurnMetrics,
	callID, kind, title, status string,
	rawInput json.RawMessage,
	outText string,
	rawMeta json.RawMessage,
	explicitUsage *acpUsageFields,
) string {
	enrichedOut := outText
	if m == nil {
		return enrichedOut
	}

	// Sync terminal/progress status and plain-text error summary onto any already-tracked subagent owning callID even when rawInput is empty.
	if callID != "" && len(m.subagents) > 0 {
		for _, sub := range m.subagents {
			if sub != nil && sub.callID == callID {
				if status != "" {
					sub.lastStatus = status
				}
				if plain := unwrapNonJSONSummary(outText); plain != "" {
					sub.rawSummary = plain
				}
				break
			}
		}
	}

	if m.profileID == "antigravity" {
		// 1a. Primary invoke_subagent launch output carrying logAbsoluteUri.
		if outText != "" {
			if convID, logURI, summary := extractSubagentLaunchInfo(outText); convID != "" && logURI != "" {
				if resolvedPath, ok := resolveAntigravityTranscriptPath(logURI); ok {
					sub := attachAntigravitySubagent(m, convID, logURI, resolvedPath, callID, kind, title, status, summary)
					if sub != nil && sub.cursor.poll() {
						sub.lastEmit = time.Now()
						if built := buildEnrichedSubagentOutput(sub); built != "" {
							enrichedOut = built
						}
					}
				}
			}
		}
		// 1b. Cross-turn send_message waking an existing subagent UUID without repeating logAbsoluteUri.
		// Explicit Recipient works even on title-less incremental updates; generic conversationId requires exact send_message tool identity.
		isSend := isSendMessageTool(kind, title)
		if recipient := extractSubagentRecipientFromInput(rawInput, isSend); recipient != "" {
			if resolvedPath, ok := rootAntigravityTranscriptPath(recipient); ok {
				sendSummary := unwrapNonJSONSummary(outText)
				sub := attachAntigravitySubagent(m, recipient, "", resolvedPath, callID, kind, title, status, sendSummary)
				if sub != nil {
					sub.cursor.poll()
					if built := buildEnrichedSubagentOutput(sub); built != "" {
						enrichedOut = built
					}
				}
			}
		}
	}

	// 2. Capture Devin/generic tool_call_update _meta conversationId + usage into subagent ledger.
	if len(bytes.TrimSpace(rawMeta)) > 0 {
		if convID, metaModel, metaUsage := extractMetaSubagentUsage(rawMeta, explicitUsage); metaUsage != nil {
			recordTrackedSubagentWireUsage(m, convID, callID, kind, title, metaModel, *metaUsage)
		}
	}

	return enrichedOut
}

// pollActiveSubagentOnChildTool performs a throttled sidecar poll when a subagent emits a "<convId>:call_..." child tool event,
// lazily attaching cross-turn woken subagents that were not spawned in the current turn.
// pollActiveSubagentOnChildTool 在子代理推送 "<convId>:call_..." 子工具事件时按节流间隔轮询侧车日志（含跨轮懒挂接）并实时推送富化进度与用量。
func pollActiveSubagentOnChildTool(em *provider.StreamEmitter, m *acpTurnMetrics, childCallID string) error {
	if m == nil || m.profileID != "antigravity" {
		return nil
	}
	convID := extractChildSubagentConvID(childCallID)
	if convID == "" {
		return nil
	}
	sub := m.subagents[convID]
	if sub == nil {
		// Cross-turn woken subagent (e.g. via send_message): lazily attach its verified transcript cursor.
		if resolvedPath, ok := rootAntigravityTranscriptPath(convID); ok {
			sub = attachAntigravitySubagent(m, convID, "", resolvedPath, "", "send_message", "Sub-Agent", "in_progress", "")
		}
	}
	if sub == nil || sub.cursor == nil {
		return nil
	}
	now := time.Now()
	if !sub.lastEmit.IsZero() && now.Sub(sub.lastEmit) < subagentPollMinInterval {
		return nil
	}
	ensureRootTranscriptLazy(m)
	rootChanged := m.rootTranscript != nil && m.rootTranscript.poll()
	subChanged := sub.cursor.poll()
	if !subChanged && !rootChanged {
		return nil
	}
	sub.lastEmit = now
	if subChanged && sub.callID != "" {
		if built := buildEnrichedSubagentOutput(sub); built != "" {
			st := sub.lastStatus
			if st == "" {
				st = "in_progress"
			}
			if err := em.EmitToolProgress(provider.ToolProgress{
				CallID: sub.callID,
				Name:   sub.name,
				Status: st,
				Title:  sub.title,
				Output: built,
			}); err != nil {
				return err
			}
		}
	}
	if liveSnap, ok := buildLiveACPUsageSnapshot(m); ok {
		m.lastLiveUsageEmit = now
		return em.EmitUsage(liveSnap)
	}
	return nil
}

// flushACPTranscriptTelemetry executes one final authoritative poll on root and all tracked subagents before turn completion or graceful Steer,
// preserving terminal error/cancel statuses, marking in-flight subagents "cancelled" when aborted, and persisting updated offsets & cumulative baselines.
// flushACPTranscriptTelemetry 在回合收尾或 Steer 提前让位前对主会话及全部已追踪子代理执行终态侧车采集，中断时将在途子代理标为 cancelled 并持久化偏移防重计。
func flushACPTranscriptTelemetry(em *provider.StreamEmitter, m *acpTurnMetrics, h *Host, aborted bool) error {
	if m == nil {
		return nil
	}
	ensureRootTranscriptLazy(m)
	if m.rootTranscript != nil {
		m.rootTranscript.poll()
	}
	if len(m.subagents) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m.subagents))
	for k := range m.subagents {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	persistedAny := false
	for _, k := range keys {
		sub := m.subagents[k]
		if sub == nil {
			continue
		}
		if sub.cursor != nil {
			sub.cursor.poll()
			if h != nil {
				h.saveSubagentTelemetry(sub.convID, sub.cursor.path, sub.cursor.offset, computeCumulativeSeatSnapshot(sub))
				persistedAny = true
			}
		}
		if sub.callID == "" {
			continue
		}
		hasData := (sub.cursor != nil && (sub.cursor.steps > 0 || sub.cursor.totalInput+sub.cursor.totalCached+sub.cursor.totalOutput > 0)) ||
			(sub.base.Steps > 0 || sub.base.Input+sub.base.Cached+sub.base.Output > 0) ||
			(sub.hasWire && sub.wireUsage.InputTokens+sub.wireUsage.CachedTokens+sub.wireUsage.OutputTokens > 0)
		if !hasData {
			continue
		}
		if built := buildEnrichedSubagentOutput(sub); built != "" {
			finalStatus := resolveSubagentTerminalStatus(sub.lastStatus, aborted)
			if err := em.EmitToolProgress(provider.ToolProgress{
				CallID: sub.callID,
				Name:   sub.name,
				Status: finalStatus,
				Title:  sub.title,
				Output: built,
			}); err != nil {
				return err
			}
		}
	}
	if persistedAny && h != nil {
		h.persistSessionCache()
	}
	return nil
}

// isSendMessageTool reports whether a tool kind/title strictly identifies a subagent send_message dispatch (excluding shell commands mentioning send_message).
// isSendMessageTool 严格判断工具类型或标题是否属于 send_message 子代理通信调用（排除含 send_message 字样的普通命令行）。
func isSendMessageTool(kind, title string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	t := strings.ToLower(strings.TrimSpace(title))
	return k == "send_message" || t == "send_message" || strings.HasPrefix(t, "run send_message")
}

// resolveSubagentTerminalStatus preserves genuine error/cancelled terminal statuses, marks in-flight subagents "cancelled" when aborted, and defaults otherwise to "completed".
// resolveSubagentTerminalStatus 保留子代理既有的失败或取消终态，在回合被中断时将在途子代理标记为 cancelled，其余正常收尾为 completed。
func resolveSubagentTerminalStatus(lastStatus string, aborted bool) string {
	norm := strings.ToLower(strings.TrimSpace(lastStatus))
	switch norm {
	case "failed", "error", "cancelled", "canceled", "rejected", "denied", "aborted":
		return norm
	case "", "in_progress", "running", "pending":
		if aborted {
			return "cancelled"
		}
		return "completed"
	default:
		return "completed"
	}
}

// computeCumulativeSeatSnapshot sums a subagent's persisted prior-turn baseline with its current turn cursor counters.
// computeCumulativeSeatSnapshot 将子代理历史基线快照与本轮增量计数相加，产出跨轮累计席位快照。
func computeCumulativeSeatSnapshot(sub *trackedSubagent) acpSubagentSeatSnapshot {
	snap := sub.base
	if sub.cursor != nil {
		if sub.cursor.latestModel != "" {
			snap.Model = sub.cursor.latestModel
		}
		snap.Steps += sub.cursor.steps
		snap.Input += sub.cursor.totalInput
		snap.Cached += sub.cursor.totalCached
		snap.Output += sub.cursor.totalOutput
	}
	return snap
}

// buildEnrichedSubagentOutput serializes a subagent's cumulative real model, stepCount, optional text summary, and token usage JSON for ToolProgress.Output.
// buildEnrichedSubagentOutput 将子代理累计真实模型、推理步数、可选文本摘要及 Token 统计编码为统一 JSON 输出结构。
func buildEnrichedSubagentOutput(sub *trackedSubagent) string {
	if sub == nil {
		return ""
	}
	cum := computeCumulativeSeatSnapshot(sub)
	model := cum.Model
	steps := cum.Steps
	inTok := cum.Input
	cachedTok := cum.Cached
	outTok := cum.Output
	if inTok+cachedTok+outTok == 0 && sub.hasWire {
		model = firstNonEmpty(model, sub.wireModel)
		inTok = sub.wireUsage.InputTokens
		cachedTok = sub.wireUsage.CachedTokens
		outTok = sub.wireUsage.OutputTokens
	}
	totalTok := inTok + cachedTok + outTok
	if totalTok == 0 && steps == 0 && model == "" {
		return ""
	}
	payload := map[string]any{
		"conversationId": sub.convID,
	}
	if sub.logURI != "" {
		payload["logAbsoluteUri"] = sub.logURI
	}
	if model != "" {
		payload["model"] = model
	}
	if steps > 0 {
		payload["stepCount"] = steps
	}
	if sub.rawSummary != "" {
		payload["summary"] = sub.rawSummary
	}
	if totalTok > 0 {
		payload["usage"] = map[string]int{
			"inputTokens":  inTok,
			"cachedTokens": cachedTok,
			"outputTokens": outTok,
			"totalTokens":  totalTok,
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(raw)
}

// emitThrottledACPUsage updates em's stored usage snapshot and emits a live DataUsage frame at most once per subagentPollMinInterval.
// emitThrottledACPUsage 更新发射器内部用量快照，并按节流间隔向前端推送实时 DataUsage 帧以刷新底部计量条。
func emitThrottledACPUsage(em *provider.StreamEmitter, m *acpTurnMetrics, snap provider.Usage) error {
	if m == nil {
		em.SetUsage(snap)
		return nil
	}
	now := time.Now()
	if !m.lastLiveUsageEmit.IsZero() && now.Sub(m.lastLiveUsageEmit) < subagentPollMinInterval {
		em.SetUsage(snap)
		return nil
	}
	m.lastLiveUsageEmit = now
	return em.EmitUsage(snap)
}

// buildLiveACPUsageSnapshot composes a real-time Usage snapshot combining root metrics/transcript with SubModels without polluting root ContextUsed.
// For Antigravity, when only wire used/size estimates exist before the first sidecar PLANNER_RESPONSE arrives, live frames emit ContextUsed/ContextWindow ONLY (zero fake InputTokens) to prevent 2x double-counting when exact sidecar counters arrive.
// buildLiveACPUsageSnapshot 构造实时 Usage 快照；在 Antigravity 侧车尚未刷出首条精确 PLANNER_RESPONSE 前仅上报上下文水位而非伪造 InputTokens，彻底杜绝估算切精确时的 2× 虚增。
func buildLiveACPUsageSnapshot(m *acpTurnMetrics) (provider.Usage, bool) {
	if m == nil {
		return provider.Usage{}, false
	}
	var u provider.Usage
	hasRoot := false
	hasSidecarRoot := m.rootTranscript != nil && (m.rootTranscript.totalInput+m.rootTranscript.totalCached+m.rootTranscript.totalOutput > 0)

	if m.profileID == "antigravity" && m.usageIsEstimate && !hasSidecarRoot {
		if m.contextUsed > 0 || m.contextWindow > 0 {
			u.ContextUsed = m.contextUsed
			u.ContextWindow = m.contextWindow
			hasRoot = true
		}
	} else if m.hasUsage {
		u = m.usage
		hasRoot = true
	}
	u, hasRoot = overlayRootTranscriptUsage(m, u, hasRoot)
	if subModels := aggregateACPSubModels(m); len(subModels) > 0 {
		u.SubModels = subModels
	}
	if !hasRoot && len(u.SubModels) == 0 {
		return provider.Usage{}, false
	}
	return u, true
}

// overlayRootTranscriptUsage enriches root Usage with exact Antigravity root transcript counters while preserving root-only ContextUsed.
// overlayRootTranscriptUsage 用主会话侧车日志中的精确输入/缓存/输出计数补全根 Usage（基于 usageIsEstimate 判断而不误覆冷启动零缓存真帧），且仅以主会话末步水位回填 ContextUsed。
func overlayRootTranscriptUsage(m *acpTurnMetrics, u provider.Usage, hasRoot bool) (provider.Usage, bool) {
	if m == nil || m.rootTranscript == nil {
		return u, hasRoot
	}
	rt := m.rootTranscript
	rtTotal := rt.totalInput + rt.totalCached + rt.totalOutput
	if rtTotal <= 0 {
		return u, hasRoot
	}
	wireTotal := u.InputTokens + u.CachedTokens + u.OutputTokens
	if !hasRoot || m.usageIsEstimate || wireTotal == 0 {
		u.InputTokens = rt.totalInput
		u.CachedTokens = rt.totalCached
		u.OutputTokens = rt.totalOutput
		hasRoot = true
	}
	if u.ContextUsed == 0 && rt.lastContextUsed > 0 {
		u.ContextUsed = rt.lastContextUsed
	}
	if u.ContextWindow == 0 && m.contextWindow > 0 {
		u.ContextWindow = m.contextWindow
	}
	return u, hasRoot
}

// aggregateACPSubModels aggregates THIS turn's incremental subagent model token deltas into Usage.SubModels.
// aggregateACPSubModels 严格汇总本轮所有子代理的分模型增量 Token 至 Usage.SubModels 字典。
func aggregateACPSubModels(m *acpTurnMetrics) map[string]provider.ModelUsage {
	if m == nil {
		return nil
	}
	out := make(map[string]provider.ModelUsage)
	for _, sub := range m.subagents {
		if sub == nil {
			continue
		}
		if sub.cursor != nil && len(sub.cursor.byModel) > 0 {
			for modelID, mu := range sub.cursor.byModel {
				addModelUsage(out, modelID, mu)
			}
			continue
		}
		if sub.cursor != nil && sub.cursor.totalInput+sub.cursor.totalCached+sub.cursor.totalOutput > 0 {
			bucket := normalizeSubagentBucketModel(m.profileID, sub.cursor.latestModel)
			addModelUsage(out, bucket, provider.ModelUsage{
				InputTokens:  sub.cursor.totalInput,
				CachedTokens: sub.cursor.totalCached,
				OutputTokens: sub.cursor.totalOutput,
			})
			continue
		}
		if sub.hasWire && sub.wireUsage.InputTokens+sub.wireUsage.CachedTokens+sub.wireUsage.OutputTokens > 0 {
			bucket := normalizeSubagentBucketModel(m.profileID, sub.wireModel)
			addModelUsage(out, bucket, sub.wireUsage)
		}
	}
	for modelID, mu := range m.devinSubModels {
		addModelUsage(out, modelID, mu)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// firstNonEmpty returns the first non-blank trimmed string from values.
// firstNonEmpty 返回给定候选列表中首个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

//endregion -----------------------------------------------------------------
