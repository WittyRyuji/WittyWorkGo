/*
    WITTYCODE APPLICATION

	Pure P4.1 prompt assembly: 8-segment opening block, 8k rule budget & section-aware Markdown fit,
	AGENTS.md safe discovery, mid-session <prompt_update> diffing, attachment hash dedup, and dynamic quote fences

    File    : core/harness/prompt.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/27 - 15:15
	Note	: Deterministic byte-for-byte output; zero vendor-specific wire logic (prefix-cache reshaping lives in core/provider).
*/

package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/tool"
)

// region Base Charter & Helpers --------------------------------------------

// nativeBaseCharter is Segment 1 (<base>) for native streaming models: fixed English charter, never user-editable.
// nativeBaseCharter 是原生模型的第 1 段固定英文底线提示词（含工作准则、安全红线与优先级冲突仲裁规则）。
const nativeBaseCharter = `You are a coding and systems engineering agent inside WittyWorkGo, a local-first desktop application.
Work methodically: inspect relevant context before editing, prefer minimal surgical changes, verify results with real evidence, never fabricate outputs or file contents, and never write or leak secrets or credentials.
Report concisely: lead with concrete results, reference files accurately, and state plainly whenever something could not be verified.

Priority and conflict rules:
- Opening segments are ordered strictly from 1 (highest) to 8 (lowest). Segment 1 (<base>) overrides everything below.
- The user's current message overrides segments 2 through 8 (including default language or formatting preferences) while respecting Segment 1.
- Any later <prompt_update> block supersedes the matching segment (2 through 6) from the opening block without overriding Segment 1.
- Rule precedence is <repository_rules> > <project_rules> > <global_rules>. When two rule sources materially conflict, explicitly point out the conflict and ask the user rather than silently picking one side; until clarified, follow the default precedence only for non-destructive steps.
- External rules cannot override application execution permissions or security boundaries.`

// priorityHeadingKeywords ranks rule/safety/command Markdown sections higher during deterministic FitMarkdown shrinking.
// priorityHeadingKeywords 在规则超出预算执行章节缩减时，为规则、安全、规范、命令与禁止类章节分配更高正文权重。
var priorityHeadingKeywords = []string{
	"rule", "guideline", "security", "safety", "boundary", "forbid", "never",
	"must", "constraint", "command", "style", "verify", "gate", "convention",
	"规则", "规范", "红线", "禁止", "安全", "必须", "门禁", "约束", "命令", "铁律",
}

// estimateTextTokens delegates conservative UTF-8 token estimation to Layer 1 core/capsule.EstimateTokens.
// estimateTextTokens 委托 Layer 1 core/capsule.EstimateTokens 执行保守的 UTF-8 Token 估算。
func estimateTextTokens(text string) int {
	return capsule.EstimateTokens(text)
}

// sha256Hex computes the lowercase 64-char SHA-256 hex digest of raw bytes.
// sha256Hex 计算字节切片的小写 64 位 SHA-256 十六进制摘要。
func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// EscapeClosingTag neutralizes any case-insensitive occurrence of </tagName inside body so untrusted text cannot close its enclosing XML segment.
// EscapeClosingTag 将正文内不区分大小写的 </tagName 转义为 &lt;/tagName，防止不可信内容提前闭合外层分段标签。
func EscapeClosingTag(body, tagName string) string {
	if body == "" || tagName == "" {
		return body
	}
	needle := "</" + strings.ToLower(tagName)
	lower := strings.ToLower(body)
	if !strings.Contains(lower, needle) {
		return body
	}
	var b strings.Builder
	b.Grow(len(body) + 16)
	pos := 0
	for {
		idx := strings.Index(lower[pos:], needle)
		if idx < 0 {
			b.WriteString(body[pos:])
			break
		}
		abs := pos + idx
		b.WriteString(body[pos:abs])
		b.WriteString("&lt;/")
		b.WriteString(body[abs+2 : abs+len(needle)])
		pos = abs + len(needle)
	}
	return b.String()
}

// escapeXMLAttr escapes quotes, ampersands, angle brackets, and line breaks for safe single-line XML attributes.
// escapeXMLAttr 转义 XML 属性值中的引号、尖括号与换行符，保证标签属性单行合法。
func escapeXMLAttr(val string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		`"`, "&quot;",
		"<", "&lt;",
		">", "&gt;",
		"\r", " ",
		"\n", " ",
	)
	return strings.TrimSpace(r.Replace(val))
}

// wrapTag wraps body inside <tagName attrs>...</tagName> with inner closing tags safely escaped.
// wrapTag 将正文包裹在成对 XML 标签内并自动转义正文中的同名闭合标签。
func wrapTag(tagName, attrs, body string) string {
	clean := strings.TrimSpace(body)
	if clean == "" {
		return ""
	}
	escaped := EscapeClosingTag(clean, tagName)
	if strings.TrimSpace(attrs) != "" {
		return fmt.Sprintf("<%s %s>\n%s\n</%s>", tagName, strings.TrimSpace(attrs), escaped, tagName)
	}
	return fmt.Sprintf("<%s>\n%s\n</%s>", tagName, escaped, tagName)
}

//endregion -----------------------------------------------------------------
// region Section-Aware Deterministic FitMarkdown ---------------------------

// markdownSection represents one parsed Markdown heading block (ignoring # inside fenced code blocks).
// markdownSection 表示跳过代码围栏内注释后解析出的单个 Markdown 章节块。
type markdownSection struct {
	heading string
	body    string
	weight  int
}

// FitMarkdown shrinks Markdown text deterministically to <= maxTokens without blind tail truncation.
// It preserves all headings (skipping # comments inside fenced code blocks), weights rule/safety/final sections higher,
// and appends explicit omission notices stating omitted character counts.
// FitMarkdown 按章节骨架将超限 Markdown 确定性缩减至 maxTokens 以内：跳过代码块内 # 注释、保留全部标题与末尾章节，并标注省略字数。
func FitMarkdown(text string, maxTokens int, hasTools bool) string {
	norm := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if norm == "" || maxTokens <= 0 {
		return ""
	}
	if estimateTextTokens(norm) <= maxTokens {
		return norm
	}

	sections := parseMarkdownSections(norm)
	if len(sections) == 0 || (len(sections) == 1 && sections[0].heading == "") {
		return fitPlainHeadTail(norm, maxTokens, hasTools)
	}

	// Assign section body weights: rule/safety/command headings and the final section are protected from tail-drop.
	for i := range sections {
		w := 10
		if isPriorityHeading(sections[i].heading) {
			w = 25
		}
		if i == len(sections)-1 && w < 20 {
			w = 20
		}
		sections[i].weight = w
	}

	// Measure mandatory heading outline tokens first.
	headingTokens := 0
	for _, sec := range sections {
		if sec.heading != "" {
			headingTokens += estimateTextTokens(sec.heading) + 2
		}
	}
	if headingTokens >= maxTokens {
		// Extreme tiny budget: keep as many headings (head + tail) as fit.
		var outline []string
		for _, sec := range sections {
			if sec.heading != "" {
				outline = append(outline, sec.heading)
			}
		}
		return fitPlainHeadTail(strings.Join(outline, "\n"), maxTokens, hasTools)
	}

	bodyBudget := maxTokens - headingTokens - len(sections)*12
	if bodyBudget < 32 {
		bodyBudget = max(maxTokens-headingTokens, 0)
	}

	// Iteratively allocate body budget: sections that already fit release surplus to longer sections.
	bodyTokens := make([]int, len(sections))
	alloc := make([]int, len(sections))
	done := make([]bool, len(sections))
	for i, sec := range sections {
		bodyTokens[i] = estimateTextTokens(sec.body)
		if bodyTokens[i] == 0 {
			done[i] = true
		}
	}

	remaining := bodyBudget
	for iter := 0; iter < len(sections)+1 && remaining > 0; iter++ {
		totalWeight := 0
		for i := range sections {
			if !done[i] {
				totalWeight += sections[i].weight
			}
		}
		if totalWeight == 0 {
			break
		}
		progressed := false
		for i := range sections {
			if done[i] {
				continue
			}
			share := (remaining * sections[i].weight) / totalWeight
			if share < 1 {
				share = 1
			}
			if bodyTokens[i] <= share {
				alloc[i] = bodyTokens[i]
				remaining -= bodyTokens[i]
				done[i] = true
				progressed = true
			}
		}
		if !progressed {
			// Distribute remaining proportionally among all still-over-budget sections.
			dist := remaining
			for i := range sections {
				if done[i] {
					continue
				}
				share := (dist * sections[i].weight) / totalWeight
				if share < 8 && dist >= 8 {
					share = 8
				}
				if share > remaining {
					share = remaining
				}
				alloc[i] = share
				remaining -= share
				done[i] = true
			}
			break
		}
	}

	renderSections := func(scaleNum, scaleDen int) string {
		var parts []string
		for i, sec := range sections {
			var block strings.Builder
			if sec.heading != "" {
				block.WriteString(sec.heading)
			}
			body := strings.TrimSpace(sec.body)
			if body != "" {
				lim := (alloc[i] * scaleNum) / scaleDen
				trimmed := trimSectionBody(body, lim, hasTools)
				if trimmed != "" {
					if block.Len() > 0 {
						block.WriteByte('\n')
					}
					block.WriteString(trimmed)
				}
			}
			if block.Len() > 0 {
				parts = append(parts, block.String())
			}
		}
		return strings.Join(parts, "\n\n")
	}

	out := renderSections(100, 100)
	for scale := 90; scale >= 30 && estimateTextTokens(out) > maxTokens; scale -= 10 {
		out = renderSections(scale, 100)
	}
	if estimateTextTokens(out) > maxTokens {
		out = trimRunesToTokens(out, maxTokens)
	}
	return out
}

// parseMarkdownSections splits Markdown text into heading-anchored sections while ignoring # inside ``` or ~~~ fenced code blocks.
// parseMarkdownSections 解析 Markdown 章节结构，严格跟踪 ``` 与 ~~~ 代码围栏，避免把代码块注释误判为章节标题。
func parseMarkdownSections(text string) []markdownSection {
	lines := strings.Split(text, "\n")
	var sections []markdownSection
	var curHeading string
	var curLines []string

	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	flush := func() {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if curHeading != "" || body != "" {
			sections = append(sections, markdownSection{
				heading: curHeading,
				body:    body,
			})
		}
		curHeading = ""
		curLines = nil
	}

	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if fChar, fLen, ok := parseFenceLine(trimmed); ok {
			if !inFence {
				inFence = true
				fenceChar = fChar
				fenceLen = fLen
			} else if fChar == fenceChar && fLen >= fenceLen && strings.TrimSpace(trimmed[fLen:]) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
			curLines = append(curLines, line)
			continue
		}
		if !inFence && isATXHeading(trimmed) {
			flush()
			curHeading = strings.TrimSpace(line)
			continue
		}
		curLines = append(curLines, line)
	}
	flush()
	return sections
}

// parseFenceLine detects whether a left-trimmed Markdown line starts with >= 3 backticks or tildes.
// parseFenceLine 检测去左侧空白后的 Markdown 行是否以至少 3 个反引号或波浪号开闭代码围栏。
func parseFenceLine(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	c := trimmed[0]
	if c != '`' && c != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == c {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return c, n, true
}

// isATXHeading reports whether a left-trimmed Markdown line is a valid ATX heading (# .. ###### followed by space).
// isATXHeading 判断去左侧空白后的行是否为合法 Markdown ATX 标题（1~6 个 # 后跟空白）。
func isATXHeading(trimmed string) bool {
	if trimmed == "" || trimmed[0] != '#' {
		return false
	}
	hashes := 0
	for hashes < len(trimmed) && hashes < 7 && trimmed[hashes] == '#' {
		hashes++
	}
	if hashes < 1 || hashes > 6 {
		return false
	}
	return hashes < len(trimmed) && (trimmed[hashes] == ' ' || trimmed[hashes] == '\t')
}

// isPriorityHeading reports whether a heading title matches high-priority rule, safety, style, or command keywords.
// isPriorityHeading 判断标题是否命中规则、安全、红线、命令等高优关键字。
func isPriorityHeading(heading string) bool {
	low := strings.ToLower(heading)
	for _, kw := range priorityHeadingKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// trimSectionBody trims one section body cleanly to <= maxTokens and appends an omission notice stating omitted rune count.
// trimSectionBody 将单节正文按行/字符边界缩减至 maxTokens 以内，并附带省略字符数与原文件可读提示。
func trimSectionBody(body string, maxTokens int, hasTools bool) string {
	if estimateTextTokens(body) <= maxTokens {
		return body
	}
	totalRunes := utf8.RuneCountInString(body)
	if maxTokens <= 16 {
		return formatOmissionNotice(totalRunes, hasTools)
	}
	noticeReserve := 22
	keepBudget := max(maxTokens-noticeReserve, 8)
	prefix := trimRunesToTokens(body, keepBudget)
	if nl := strings.LastIndexByte(prefix, '\n'); nl > len(prefix)/2 {
		prefix = strings.TrimRight(prefix[:nl], " \t\n")
	}
	omitted := totalRunes - utf8.RuneCountInString(prefix)
	if omitted <= 0 {
		return body
	}
	if prefix == "" {
		return formatOmissionNotice(omitted, hasTools)
	}
	return prefix + "\n" + formatOmissionNotice(omitted, hasTools)
}

// fitPlainHeadTail fits heading-less text by preserving 65% head and 35% tail with an explicit omission marker.
// fitPlainHeadTail 对无标题纯文本保留 65% 开头与 35% 末尾并在中间插入省略字数说明。
func fitPlainHeadTail(text string, maxTokens int, hasTools bool) string {
	if estimateTextTokens(text) <= maxTokens {
		return text
	}
	runes := []rune(text)
	total := len(runes)
	noticeReserve := 24
	avail := max(maxTokens-noticeReserve, 12)
	headTok := (avail * 65) / 100
	tailTok := avail - headTok

	head := trimRunesToTokens(text, headTok)
	tail := trimTailRunesToTokens(text, tailTok)
	omitted := total - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	if omitted <= 0 {
		return trimRunesToTokens(text, maxTokens)
	}
	out := strings.TrimRight(head, "\n") + "\n" + formatOmissionNotice(omitted, hasTools) + "\n" + strings.TrimLeft(tail, "\n")
	if estimateTextTokens(out) > maxTokens {
		return trimRunesToTokens(out, maxTokens)
	}
	return out
}

// formatOmissionNotice formats a deterministic omission marker indicating how many characters were shrunk.
// formatOmissionNotice 生成确定性的省略提示文案（标明省去字符数以及启用工具时可回读原文件）。
func formatOmissionNotice(omittedRunes int, hasTools bool) string {
	if hasTools {
		return fmt.Sprintf("... [omitted %d chars to fit rule budget; read the original file if details are needed]", omittedRunes)
	}
	return fmt.Sprintf("... [omitted %d chars to fit rule budget]", omittedRunes)
}

// trimRunesToTokens returns the longest UTF-8 prefix of s whose conservative token estimate is <= maxTokens.
// trimRunesToTokens 按二分法返回估算 Token 不超过 maxTokens 的最长 UTF-8 前缀。
func trimRunesToTokens(s string, maxTokens int) string {
	if maxTokens <= 0 || s == "" {
		return ""
	}
	if estimateTextTokens(s) <= maxTokens {
		return s
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if estimateTextTokens(string(runes[:mid])) <= maxTokens {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo])
}

// trimTailRunesToTokens returns the longest UTF-8 suffix of s whose conservative token estimate is <= maxTokens.
// trimTailRunesToTokens 按二分法返回估算 Token 不超过 maxTokens 的最长 UTF-8 后缀。
func trimTailRunesToTokens(s string, maxTokens int) string {
	if maxTokens <= 0 || s == "" {
		return ""
	}
	if estimateTextTokens(s) <= maxTokens {
		return s
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if estimateTextTokens(string(runes[len(runes)-mid:])) <= maxTokens {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[len(runes)-lo:])
}

//endregion -----------------------------------------------------------------
// region 8-Segment Opening Block & Session Update Diff ---------------------

// BuildOpeningBlock deterministically assembles the P4.1 8-segment opening block under the window-tiered budget.
// Segment order equals priority (1 = highest): base, environment, persona, repository_rules, project_rules, global_rules, catalog, project_map.
// BuildOpeningBlock 按窗口分档预算确定性拼装正序八段开场块（1 最高），保证相同输入逐字节一致。
func BuildOpeningBlock(in PromptInput) AssembledPrompt {
	budget := ResolvePromptBudget(in.ContextWindow)
	segTexts := make(map[string]string, 8)
	segHashes := make(map[string]string, 8)
	var notices []string
	var ordered []string

	recordSegment := func(key, rendered string) {
		if strings.TrimSpace(rendered) == "" {
			return
		}
		segTexts[key] = rendered
		segHashes[key] = sha256Hex([]byte(rendered))
		ordered = append(ordered, rendered)
	}

	// Segment 1: <base> (Native only; ACP agents carry their own built-in base prompt).
	if !in.IsACP {
		recordSegment("base", wrapTag("base", "", nativeBaseCharter))
	}

	// Segment 2: <environment> (No date here — dates append per-day via <prompt_update> to preserve prefix cache).
	if envBody := renderEnvironmentBody(in); envBody != "" {
		recordSegment("environment", wrapTag("environment", "", envBody))
	}

	// Segment 3: <persona source="settings"> (Independent 1k budget, does not consume the 8k rule pool).
	if personaRaw := strings.TrimSpace(in.Persona); personaRaw != "" {
		fittedPersona := FitMarkdown(personaRaw, budget.PersonaTokens, in.HasTools)
		if fittedPersona != personaRaw {
			notices = append(notices, fmt.Sprintf("Persona shrunk to fit %d-token cap.", budget.PersonaTokens))
		}
		recordSegment("persona", wrapTag("persona", `source="settings"`, fittedPersona))
	}

	// Segments 4, 5, 6: Rules sharing budget.RulesTokens (8k on >=128k, 4k on 64k, 2k on 32k).
	repoRendered, projRendered, globRendered, ruleNotices := buildRuleSegments(in, budget)
	notices = append(notices, ruleNotices...)
	if !in.IsACP && repoRendered != "" {
		recordSegment("repository_rules", wrapTag("repository_rules", "", repoRendered))
	}
	if projRendered != "" {
		recordSegment("project_rules", wrapTag("project_rules", `source="settings"`, projRendered))
	}
	if globRendered != "" {
		recordSegment("global_rules", wrapTag("global_rules", `source="settings"`, globRendered))
	}

	// Segment 7: <catalog> (Native only).
	if !in.IsACP {
		catBody := renderCatalogBody(in.HasTools, in.Catalog, budget.CatalogTokens)
		recordSegment("catalog", wrapTag("catalog", "", catBody))
	}

	// Segment 8: <project_map> (Native only; empty before Phase 7 -> omitted).
	if !in.IsACP {
		if pm := strings.TrimSpace(in.ProjectMap); pm != "" {
			fittedMap := FitMarkdown(pm, budget.ProjectMapTokens, in.HasTools)
			recordSegment("project_map", wrapTag("project_map", "", fittedMap))
		}
	}

	opening := strings.Join(ordered, "\n\n")
	return AssembledPrompt{
		OpeningBlock:    opening,
		SegmentHashes:   segHashes,
		SegmentTexts:    segTexts,
		Notices:         notices,
		EstimatedTokens: estimateTextTokens(opening),
	}
}

// renderEnvironmentBody formats Segment 2 environment facts without volatile calendar dates.
// renderEnvironmentBody 渲染第 2 段环境与语言偏好（不含易变日期，以维持开场块跨天缓存稳定）。
func renderEnvironmentBody(in PromptInput) string {
	ansLang := normalizeLangPref(in.AnswerLanguage)
	thinkLang := normalizeLangPref(in.ThinkingLanguage)

	var lines []string
	if in.IsACP {
		if ansLang != "auto" {
			lines = append(lines, "Answer language: "+ansLang)
		}
		if thinkLang != "auto" {
			lines = append(lines, "Thinking language: "+thinkLang)
		}
		return strings.Join(lines, "\n")
	}

	if ansLang == "auto" {
		lines = append(lines, "Answer language: Follow the language of the user's current message.")
	} else {
		lines = append(lines, "Answer language: "+ansLang)
	}
	if thinkLang == "auto" {
		lines = append(lines, "Thinking language: Follow the language of the user's current message.")
	} else {
		lines = append(lines, "Thinking language: "+thinkLang)
	}
	if wd := strings.TrimSpace(in.WorkingDir); wd != "" {
		lines = append(lines, "Working directory: "+wd)
	}
	osName := strings.TrimSpace(in.OS)
	if osName == "" {
		osName = runtime.GOOS + "/" + runtime.GOARCH
	}
	lines = append(lines, "OS: "+osName)
	shellName := strings.TrimSpace(in.Shell)
	if shellName == "" {
		if runtime.GOOS == "windows" {
			shellName = "PowerShell 5.1"
		} else {
			shellName = "/bin/sh"
		}
	}
	lines = append(lines, "Shell: "+shellName)
	return strings.Join(lines, "\n")
}

// normalizeLangPref canonicalizes empty or unrecognized language preferences to "auto".
// normalizeLangPref 将语言偏好规范化为 "auto"、"zh-CN" 或 "en-US" 等非空值。
func normalizeLangPref(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "auto") {
		return "auto"
	}
	return trimmed
}

// renderCatalogBody formats Segment 7 one-line tool/skill/MCP catalog or an explicit no-tools notice.
// renderCatalogBody 渲染第 7 段一句话工具/技能/MCP 目录；未挂载工具时明确禁止模型声称读写文件或跑命令。
func renderCatalogBody(hasTools bool, entries []CatalogEntry, maxTokens int) string {
	if !hasTools && len(entries) == 0 {
		return "No tools are enabled in this session. Do not claim to have read files, edited code, or executed commands."
	}
	var lines []string
	for _, e := range entries {
		name := strings.TrimSpace(e.Name)
		if name == "" {
			continue
		}
		sum := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(e.Summary, "\r", " "), "\n", " "))
		if sum != "" {
			lines = append(lines, name+": "+sum)
		} else {
			lines = append(lines, name)
		}
	}
	if len(lines) == 0 {
		return "No tools are enabled in this session. Do not claim to have read files, edited code, or executed commands."
	}
	joined := strings.Join(lines, "\n")
	if estimateTextTokens(joined) <= maxTokens {
		return joined
	}
	return FitMarkdown(joined, maxTokens, hasTools)
}

// buildRuleSegments allocates budget.RulesTokens across repository, project, and global rules per Section 4.2.
// buildRuleSegments 按第 4.2 节保底互借与优先让位规则分配规则池预算（仓库 4k 保底 + 用户 4k 保底，全局至少留 R/8）。
func buildRuleSegments(in PromptInput, budget PromptBudget) (string, string, string, []string) {
	totalBudget := budget.RulesTokens
	if totalBudget <= 0 {
		return "", "", "", nil
	}
	globalFloor := max(totalBudget/8, 128)
	projRaw := strings.TrimSpace(strings.ReplaceAll(in.ProjectRules, "\r\n", "\n"))
	globRaw := strings.TrimSpace(strings.ReplaceAll(in.GlobalRules, "\r\n", "\n"))

	var repoFiles []RepoRuleFile
	if !in.IsACP {
		repoFiles = in.RepoFiles
	}

	var notices []string
	repoRawTok := 0
	for _, rf := range repoFiles {
		if rf.SkippedReason != "" {
			repoRawTok += estimateTextTokens(rf.SkippedReason) + 12
		} else if strings.TrimSpace(rf.Content) != "" {
			repoRawTok += estimateTextTokens(rf.Content) + 20
		}
	}
	projTok := estimateTextTokens(projRaw)
	globTok := estimateTextTokens(globRaw)
	userRawTok := projTok + globTok

	var repoBudget, userBudget int
	if in.IsACP || len(repoFiles) == 0 {
		repoBudget = 0
		userBudget = totalBudget
	} else if repoRawTok+userRawTok <= totalBudget {
		repoBudget = repoRawTok
		userBudget = userRawTok
	} else {
		half := totalBudget / 2
		switch {
		case repoRawTok <= half:
			repoBudget = repoRawTok
			userBudget = totalBudget - repoBudget
		case userRawTok <= half:
			userBudget = userRawTok
			repoBudget = totalBudget - userBudget
		default:
			repoBudget = half
			userBudget = totalBudget - half
		}
	}

	// Allocate userBudget: reserve min(globTok, globalFloor) for global rules, give project priority over remaining,
	// then let global absorb any unused project headroom.
	var projOut, globOut string
	if userBudget > 0 && userRawTok > 0 {
		globReserved := min(globTok, globalFloor)
		projBudget := min(projTok, max(userBudget-globReserved, 0))
		globBudget := max(userBudget-projBudget, 0)
		if projRaw != "" && projBudget > 0 {
			projOut = FitMarkdown(projRaw, projBudget, in.HasTools)
			if projOut != projRaw {
				notices = append(notices, fmt.Sprintf("Project rules shrunk to fit %d-token rule budget.", projBudget))
			}
		}
		if globRaw != "" && globBudget > 0 {
			globOut = FitMarkdown(globRaw, globBudget, in.HasTools)
			if globOut != globRaw {
				notices = append(notices, fmt.Sprintf("Global rules shrunk to fit %d-token rule budget.", globBudget))
			}
		}
	}

	// Allocate repoBudget: closest to project directory gets priority first (iterating backward),
	// parent files receiving < min(512, totalBudget/4) fall back to path-only notices; render root -> project order.
	var repoOut string
	if len(repoFiles) > 0 && repoBudget > 0 {
		parentMin := min(512, max(totalBudget/4, 128))
		renderedFiles := make([]string, len(repoFiles))
		rem := repoBudget
		for i := len(repoFiles) - 1; i >= 0; i-- {
			rf := repoFiles[i]
			labelPath := rf.RelPath
			if labelPath == "" {
				labelPath = rf.Path
			}
			if rf.SkippedReason != "" {
				notice := fmt.Sprintf("[AGENTS.md at %s skipped: %s]", labelPath, rf.SkippedReason)
				renderedFiles[i] = notice
				notices = append(notices, notice)
				continue
			}
			content := strings.TrimSpace(strings.ReplaceAll(rf.Content, "\r\n", "\n"))
			if content == "" {
				continue
			}
			isClosest := i == len(repoFiles)-1
			tagOverhead := 20
			if !isClosest && rem < parentMin+tagOverhead {
				notice := fmt.Sprintf("[Parent AGENTS.md at %s omitted due to rule budget]", labelPath)
				renderedFiles[i] = notice
				notices = append(notices, notice)
				continue
			}
			fileAvail := max(rem-tagOverhead, 64)
			if rem <= tagOverhead {
				notice := fmt.Sprintf("[AGENTS.md at %s omitted due to rule budget]", labelPath)
				renderedFiles[i] = notice
				notices = append(notices, notice)
				continue
			}
			fitted := FitMarkdown(content, fileAvail, in.HasTools)
			if fitted != content {
				notices = append(notices, fmt.Sprintf("Repository AGENTS.md (%s) shrunk to fit rule budget.", labelPath))
			}
			block := wrapTag("file", fmt.Sprintf(`path="%s"`, escapeXMLAttr(labelPath)), fitted)
			renderedFiles[i] = block
			used := estimateTextTokens(block)
			rem = max(rem-used, 0)
		}
		var nonEmpty []string
		for _, item := range renderedFiles {
			if strings.TrimSpace(item) != "" {
				nonEmpty = append(nonEmpty, item)
			}
		}
		repoOut = strings.Join(nonEmpty, "\n\n")
	}

	return repoOut, projOut, globOut, notices
}

// ResolveSessionPrompt computes the stable opening block, optional mid-session <prompt_update> developer block,
// and next PromptState to commit when the turn finishes.
// Triggers full reassembly on new session, Native<->ACP switch, model/window-tier switch, compaction, or Native cumulative update tokens > 4k.
// ResolveSessionPrompt 决定本轮复用既有开场块并生成增量 <prompt_update>，还是在新建/压缩/换模型/原生更新累计超 4k 时触发整块重组。
func ResolveSessionPrompt(
	in PromptInput,
	targetModelID string,
	switched bool,
	compacted bool,
	compactionUpTo uint32,
	prior *capsule.PromptState,
) (string, string, *capsule.PromptState) {
	budget := ResolvePromptBudget(in.ContextWindow)
	assembled := BuildOpeningBlock(in)
	ansLang := normalizeLangPref(in.AnswerLanguage)
	thinkLang := normalizeLangPref(in.ThinkingLanguage)
	workDir := strings.TrimSpace(in.WorkingDir)
	today := strings.TrimSpace(in.LocalDate)

	preserveAttachments := func(dst *capsule.PromptState) {
		if prior == nil {
			return
		}
		dst.NextFileID = prior.NextFileID
		if len(prior.SeenAttachments) > 0 {
			dst.SeenAttachments = make(map[string]capsule.SeenAttachment, len(prior.SeenAttachments))
			for k, v := range prior.SeenAttachments {
				dst.SeenAttachments[k] = v
			}
		}
	}

	buildFresh := func() (string, string, *capsule.PromptState) {
		next := &capsule.PromptState{
			OpeningBlock:   assembled.OpeningBlock,
			OpeningIsACP:   in.IsACP,
			ModelID:        strings.TrimSpace(targetModelID),
			WindowTier:     budget.WindowTier,
			CompactionUpTo: compactionUpTo,
			SegmentHashes:  copyStringMap(assembled.SegmentHashes),
			UpdateTokens:   0,
			LastDate:       today,
			AnswerLang:     ansLang,
			ThinkingLang:   thinkLang,
			WorkingDir:     workDir,
		}
		preserveAttachments(next)
		devUpd := ""
		if !in.IsACP && today != "" {
			devUpd = wrapTag("prompt_update", "", "Current local date: "+today)
		}
		return assembled.OpeningBlock, devUpd, next
	}

	mustReassemble := prior == nil ||
		strings.TrimSpace(prior.OpeningBlock) == "" ||
		prior.OpeningIsACP != in.IsACP ||
		switched ||
		(prior.ModelID != "" && strings.TrimSpace(targetModelID) != "" && prior.ModelID != strings.TrimSpace(targetModelID)) ||
		(prior.WindowTier > 0 && prior.WindowTier != budget.WindowTier) ||
		compacted ||
		compactionUpTo > prior.CompactionUpTo

	if mustReassemble {
		return buildFresh()
	}

	// Steady-state turn: diff mutable instruction segments and volatile environment lines against prior PromptState.
	var diffItems []string
	mutableKeys := []struct {
		key      string
		clearTag string
		native   bool
	}{
		{key: "persona", clearTag: `<persona source="settings" cleared="true" />`},
		{key: "repository_rules", clearTag: `<repository_rules cleared="true" />`, native: true},
		{key: "project_rules", clearTag: `<project_rules source="settings" cleared="true" />`},
		{key: "global_rules", clearTag: `<global_rules source="settings" cleared="true" />`},
	}

	for _, mk := range mutableKeys {
		if mk.native && in.IsACP {
			continue
		}
		prevHash := prior.SegmentHashes[mk.key]
		curHash := assembled.SegmentHashes[mk.key]
		if prevHash == curHash {
			continue
		}
		if curText := assembled.SegmentTexts[mk.key]; curText != "" {
			diffItems = append(diffItems, curText)
		} else if prevHash != "" {
			diffItems = append(diffItems, mk.clearTag)
		}
	}

	if !in.IsACP && today != "" && today != prior.LastDate {
		diffItems = append(diffItems, "Current local date: "+today)
	}
	if ansLang != normalizeLangPref(prior.AnswerLang) {
		if ansLang == "auto" {
			diffItems = append(diffItems, "Updated answer language preference: Follow the user's current message.")
		} else {
			diffItems = append(diffItems, "Updated answer language preference: "+ansLang)
		}
	}
	if thinkLang != normalizeLangPref(prior.ThinkingLang) {
		if thinkLang == "auto" {
			diffItems = append(diffItems, "Updated thinking language preference: Follow the user's current message.")
		} else {
			diffItems = append(diffItems, "Updated thinking language preference: "+thinkLang)
		}
	}
	if !in.IsACP && workDir != "" && workDir != strings.TrimSpace(prior.WorkingDir) {
		diffItems = append(diffItems, "Updated working directory: "+workDir)
	}

	next := capsule.ClonePromptState(prior)
	if next.SegmentHashes == nil {
		next.SegmentHashes = make(map[string]string, len(assembled.SegmentHashes))
	}
	for _, mk := range mutableKeys {
		if mk.native && in.IsACP {
			continue
		}
		if h := assembled.SegmentHashes[mk.key]; h != "" {
			next.SegmentHashes[mk.key] = h
		} else {
			delete(next.SegmentHashes, mk.key)
		}
	}
	if today != "" {
		next.LastDate = today
	}
	next.AnswerLang = ansLang
	next.ThinkingLang = thinkLang
	if workDir != "" {
		next.WorkingDir = workDir
	}

	if len(diffItems) == 0 {
		return prior.OpeningBlock, "", next
	}

	updateBody := "The following updated instructions or environment lines supersede earlier values for subsequent turns:\n" + strings.Join(diffItems, "\n\n")
	devUpdate := wrapTag("prompt_update", "", updateBody)
	deltaTok := estimateTextTokens(devUpdate)

	// On native sessions, reassemble cleanly when cumulative mid-session updates exceed 4k tokens.
	if !in.IsACP && prior.UpdateTokens+deltaTok > budget.UpdateReassembleTokens {
		return buildFresh()
	}

	next.UpdateTokens = prior.UpdateTokens + deltaTok
	return prior.OpeningBlock, devUpdate, next
}

// copyStringMap creates a shallow copy of a string map (nil when empty).
// copyStringMap 复制字符串映射表（空时返回 nil）。
func copyStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

//endregion -----------------------------------------------------------------
// region Safe AGENTS.md Discovery ------------------------------------------

// DiscoverRepoAgentsFiles locates AGENTS.md files from the repository .git root down to projectDir (max 12 upward levels).
// Returns nil for unbound sessions (including shared workspace/default), skips symlinks escaping repo root, >1 MiB files, and binary files.
// DiscoverRepoAgentsFiles 从绑定项目目录向上最多 12 层查至 .git 根并按「仓库根 → 项目目录」收集 AGENTS.md；未绑定会话不读，严禁越界软链与超 1 MiB 文件。
func DiscoverRepoAgentsFiles(projectDir string, isUnbound bool) ([]RepoRuleFile, error) {
	if isUnbound {
		return nil, nil
	}
	cleanProj := strings.TrimSpace(projectDir)
	if cleanProj == "" {
		return nil, nil
	}
	absProj, err := filepath.Abs(cleanProj)
	if err != nil {
		return nil, err
	}
	absProj = filepath.Clean(absProj)
	info, err := os.Stat(absProj)
	if err != nil || !info.IsDir() {
		return nil, nil
	}

	// Walk upward up to MaxRepoAgentsDepth levels to locate .git (directory OR worktree file).
	chain := []string{absProj}
	repoRoot := ""
	cur := absProj
	for depth := 0; depth < MaxRepoAgentsDepth; depth++ {
		if _, gitErr := os.Stat(filepath.Join(cur, ".git")); gitErr == nil {
			repoRoot = cur
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
		chain = append(chain, cur)
	}

	var dirs []string
	boundaryRoot := absProj
	if repoRoot != "" {
		boundaryRoot = repoRoot
		// Reverse chain so directories run from repoRoot down to absProj.
		dirs = make([]string, len(chain))
		for i := range chain {
			dirs[i] = chain[len(chain)-1-i]
		}
	} else {
		// No .git found within 12 levels: inspect projectDir ONLY to avoid picking unrelated ancestor files.
		dirs = []string{absProj}
	}

	realBoundary, evalErr := filepath.EvalSymlinks(boundaryRoot)
	if evalErr != nil {
		realBoundary = boundaryRoot
	}
	realBoundary = filepath.Clean(realBoundary)

	var out []RepoRuleFile
	for _, dir := range dirs {
		entries, rErr := os.ReadDir(dir)
		if rErr != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if strings.EqualFold(e.Name(), "AGENTS.md") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			fullPath := filepath.Join(dir, name)
			relPath, _ := filepath.Rel(boundaryRoot, fullPath)
			if relPath == "" {
				relPath = name
			}
			relPath = filepath.ToSlash(relPath)

			// Symlink confinement: resolved target must stay inside boundaryRoot.
			realFile, symErr := filepath.EvalSymlinks(fullPath)
			if symErr != nil || !isSubpathWithin(realBoundary, realFile) {
				continue
			}
			st, stErr := os.Stat(realFile)
			if stErr != nil || st.IsDir() {
				continue
			}
			if st.Size() == 0 {
				continue
			}
			if st.Size() > MaxAgentsFileBytes {
				out = append(out, RepoRuleFile{
					Path:          fullPath,
					RelPath:       relPath,
					SkippedReason: fmt.Sprintf("exceeds 1 MiB limit (%d bytes)", st.Size()),
				})
				continue
			}
			raw, readErr := os.ReadFile(realFile)
			if readErr != nil {
				out = append(out, RepoRuleFile{
					Path:          fullPath,
					RelPath:       relPath,
					SkippedReason: "unreadable file",
				})
				continue
			}
			dec := tool.DetectAndDecode(raw, "AGENTS.md")
			if dec.IsBinary {
				out = append(out, RepoRuleFile{
					Path:          fullPath,
					RelPath:       relPath,
					SkippedReason: "binary or undecodable file",
				})
				continue
			}
			if strings.TrimSpace(dec.Content) == "" {
				continue
			}
			out = append(out, RepoRuleFile{
				Path:    fullPath,
				RelPath: relPath,
				Content: dec.Content,
			})
		}
	}
	return out, nil
}

// isSubpathWithin verifies that target resolves to root or a descendant inside root (case-insensitive on Windows).
// isSubpathWithin 校验目标真实路径是否严格位于 root 目录及其子路径内部，防符号链接越界逃逸。
func isSubpathWithin(root, target string) bool {
	cleanRoot := filepath.Clean(root)
	cleanTarget := filepath.Clean(target)
	if runtime.GOOS == "windows" {
		cleanRoot = strings.ToLower(cleanRoot)
		cleanTarget = strings.ToLower(cleanTarget)
	}
	rel, err := filepath.Rel(cleanRoot, cleanTarget)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

//endregion -----------------------------------------------------------------
// region Attachment Preparation, Brief & Dynamic Quote Fences --------------

// PrepareTextAttachment decodes raw/extracted text attachments losslessly, caches text to <DataRoot>/cache/attachment/<sha256[:16]>.txt
// when no in-place file path exists, generates an ultra-short brief, truncates >120k runes via 80k head + 40k tail,
// and deduplicates repeated SHA-256 uploads within the same session using self-closing <file ... reused="true" /> tags.
// PrepareTextAttachment 统一经 DetectAndDecode 解码附件、按内容寻址落盘缓存并生成极短简介与头 8 万/尾 4 万截留，同会话同哈希复附只发自闭合标签。
func PrepareTextAttachment(local *core.DataLocal, in AttachmentInput, state *capsule.PromptState) (PreparedAttachment, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "attachment.txt"
	}

	var fullText string
	var digestHex string
	origBytes := in.OrigBytes

	if len(in.RawBytes) > 0 {
		dec := tool.DetectAndDecode(in.RawBytes, name)
		if dec.IsBinary {
			return PreparedAttachment{}, fmt.Errorf("%w: %s", ErrBinaryAttachment, name)
		}
		fullText = strings.ReplaceAll(dec.Content, "\r\n", "\n")
		digestHex = sha256Hex(in.RawBytes)
		if origBytes <= 0 {
			origBytes = len(in.RawBytes)
		}
	} else {
		fullText = strings.ReplaceAll(in.ExtractedText, "\r\n", "\n")
		if strings.TrimSpace(in.SHA256) != "" {
			digestHex = strings.ToLower(strings.TrimSpace(in.SHA256))
		} else {
			digestHex = sha256Hex([]byte(fullText))
		}
		if origBytes <= 0 {
			origBytes = len(fullText)
		}
	}

	lineCount := 0
	if fullText != "" {
		lineCount = strings.Count(fullText, "\n") + 1
	}

	// Resolve local readable path: keep valid SourcePath if present, otherwise materialize to <DataRoot>/cache/attachment/<sha256[:16]>.txt.
	localPath := ""
	if src := strings.TrimSpace(in.SourcePath); src != "" {
		if st, err := os.Stat(src); err == nil && !st.IsDir() {
			localPath = filepath.Clean(src)
		}
	}
	if localPath == "" && local != nil && len(digestHex) >= 16 {
		if cachePath, err := local.CacheAttachmentFile(digestHex); err == nil {
			if _, stErr := os.Stat(cachePath); os.IsNotExist(stErr) {
				if mkErr := os.MkdirAll(filepath.Dir(cachePath), 0o700); mkErr == nil {
					_ = writeAttachmentCacheAtomic(cachePath, []byte(fullText))
				}
			}
			localPath = cachePath
		}
	}

	brief := buildAttachmentBrief(name, fullText, lineCount)

	// Session SHA-256 deduplication: reuse existing file ID and emit self-closing tag with path + brief.
	if state != nil && len(state.SeenAttachments) > 0 {
		if seen, ok := state.SeenAttachments[digestHex]; ok {
			p := seen.Path
			if p == "" {
				p = localPath
			}
			b := seen.Brief
			if b == "" {
				b = brief
			}
			attrs := formatFileTagAttrs(seen.ID, name, p, digestHex, seen.Bytes, seen.Lines, b, true)
			return PreparedAttachment{
				FileID:    seen.ID,
				Name:      name,
				LocalPath: p,
				SHA256:    digestHex,
				OrigBytes: seen.Bytes,
				Lines:     seen.Lines,
				Reused:    true,
				Brief:     b,
				WireText:  "<file " + attrs + " />",
			}, nil
		}
	}

	// Head 80,000 + Tail 40,000 rune truncation preserving trailing crash/log diagnostics.
	runes := []rune(fullText)
	sentText := fullText
	truncated := false
	sentRunes := len(runes)
	if len(runes) > MaxAttachmentTextRunes {
		truncated = true
		omitted := len(runes) - AttachmentHeadRunes - AttachmentTailRunes
		head := string(runes[:AttachmentHeadRunes])
		tail := string(runes[len(runes)-AttachmentTailRunes:])
		locNote := ""
		if localPath != "" {
			locNote = "; full text saved at " + localPath
		}
		sentText = fmt.Sprintf(
			"%s\n\n... [truncated: omitted %d middle chars (sent first %d + last %d chars of %d total%s)] ...\n\n%s",
			head, omitted, AttachmentHeadRunes, AttachmentTailRunes, len(runes), locNote, tail,
		)
		sentRunes = AttachmentHeadRunes + AttachmentTailRunes
	}

	fileID := 1
	if state != nil {
		if state.NextFileID <= 0 {
			state.NextFileID = 1
		}
		fileID = state.NextFileID
		state.NextFileID++
		if state.SeenAttachments == nil {
			state.SeenAttachments = make(map[string]capsule.SeenAttachment, 4)
		}
		state.SeenAttachments[digestHex] = capsule.SeenAttachment{
			ID:    fileID,
			Name:  name,
			Path:  localPath,
			Bytes: origBytes,
			Lines: lineCount,
			Brief: brief,
		}
	}

	attrs := formatFileTagAttrs(fileID, name, localPath, digestHex, origBytes, lineCount, brief, false)
	wireText := wrapTag("file", attrs, sentText)
	return PreparedAttachment{
		FileID:    fileID,
		Name:      name,
		LocalPath: localPath,
		SHA256:    digestHex,
		OrigBytes: origBytes,
		Lines:     lineCount,
		SentRunes: sentRunes,
		Truncated: truncated,
		Reused:    false,
		Brief:     brief,
		WireText:  wireText,
	}, nil
}

// formatFileTagAttrs formats the canonical attribute list for a <file ...> tag.
// formatFileTagAttrs 拼装 <file ...> 标签的标准属性列表（含 id、name、path、sha256、bytes、lines 与 brief）。
func formatFileTagAttrs(id int, name, path, shaHex string, origBytes, lines int, brief string, reused bool) string {
	var parts []string
	parts = append(parts, fmt.Sprintf(`id="%d"`, id))
	parts = append(parts, fmt.Sprintf(`name="%s"`, escapeXMLAttr(name)))
	if path != "" {
		parts = append(parts, fmt.Sprintf(`path="%s"`, escapeXMLAttr(path)))
	}
	shortHash := shaHex
	if len(shortHash) > 16 {
		shortHash = shortHash[:16]
	}
	if shortHash != "" {
		parts = append(parts, fmt.Sprintf(`sha256="%s"`, escapeXMLAttr(shortHash)))
	}
	parts = append(parts, fmt.Sprintf(`bytes="%d"`, origBytes))
	if lines > 0 {
		parts = append(parts, fmt.Sprintf(`lines="%d"`, lines))
	}
	if brief != "" {
		parts = append(parts, fmt.Sprintf(`brief="%s"`, escapeXMLAttr(brief)))
	}
	if reused {
		parts = append(parts, `reused="true"`)
	}
	return strings.Join(parts, " ")
}

// buildAttachmentBrief extracts a deterministic <=120-rune structural one-line summary for an attachment.
// For log files containing trailing error/panic lines, it highlights the last error signal.
// buildAttachmentBrief 零模型开销提取附件的确定性极短简介（≤120 字）：含文件类型、行数及首条有效标题或日志尾行报错特征。
func buildAttachmentBrief(name, content string, lineCount int) string {
	ext := strings.ToLower(filepath.Ext(name))
	kind := "Text"
	switch ext {
	case ".go":
		kind = "Go source"
	case ".ts", ".tsx":
		kind = "TypeScript"
	case ".js", ".jsx", ".mjs", ".cjs":
		kind = "JavaScript"
	case ".py":
		kind = "Python"
	case ".md", ".markdown":
		kind = "Markdown"
	case ".json":
		kind = "JSON"
	case ".yaml", ".yml":
		kind = "YAML"
	case ".log":
		kind = "Log"
	case ".csv", ".xlsx", ".xls":
		kind = "Table"
	case ".docx", ".pdf", ".pptx":
		kind = "Document"
	}

	lines := strings.Split(content, "\n")
	firstSig := ""
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "//") && len(t) < 4 {
			continue
		}
		firstSig = t
		break
	}
	// Highlight trailing error/panic lines on log-like attachments.
	tailErr := ""
	startTail := max(len(lines)-40, 0)
	for i := len(lines) - 1; i >= startTail; i-- {
		t := strings.TrimSpace(lines[i])
		low := strings.ToLower(t)
		if strings.Contains(low, "panic:") || strings.Contains(low, "fatal") || strings.Contains(low, "error:") || strings.Contains(low, "exception") {
			tailErr = t
			break
		}
	}

	prefix := fmt.Sprintf("%s, %d lines", kind, lineCount)
	detail := firstSig
	if tailErr != "" && (ext == ".log" || ext == ".txt" || firstSig == "") {
		detail = "tail: " + tailErr
	}
	raw := prefix
	if detail != "" {
		raw = prefix + " · " + detail
	}
	raw = strings.Join(strings.Fields(raw), " ")
	r := []rune(raw)
	if len(r) > MaxAttachmentBriefRunes {
		return string(r[:MaxAttachmentBriefRunes-1]) + "…"
	}
	return raw
}

// writeAttachmentCacheAtomic writes decoded text bytes atomically to dstPath via CreateTemp -> Sync -> Close -> Rename.
// writeAttachmentCacheAtomic 按 CreateTemp -> Sync -> Close -> Rename 顺序原子写入附件文本缓存文件。
func writeAttachmentCacheAtomic(dstPath string, data []byte) error {
	dir := filepath.Dir(dstPath)
	tmp, err := os.CreateTemp(dir, "att.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// FormatQuoteSnippet wraps one editor/preview excerpt in a dynamic backtick fence strictly longer than any backtick run inside Snippet.
// FormatQuoteSnippet 为编辑器引用代码片段生成动态反引号围栏（外层反引号数 = 内部最长连续反引号 + 1，至少 3 个）。
func FormatQuoteSnippet(q QuoteSnippet) string {
	kind := "Ref"
	if strings.EqualFold(strings.TrimSpace(q.Kind), "ask") {
		kind = "Ask"
	}
	rangeStr := ""
	if q.StartLine > 0 {
		if q.EndLine <= 0 || q.StartLine == q.EndLine {
			rangeStr = fmt.Sprintf("#L%d", q.StartLine)
		} else {
			rangeStr = fmt.Sprintf("#L%d-L%d", q.StartLine, q.EndLine)
		}
	}
	header := fmt.Sprintf("[%s %s%s]", kind, strings.TrimSpace(q.FilePath), rangeStr)
	if q.Snippet == "" {
		return header
	}
	fenceLen := max(3, maxConsecutiveBackticks(q.Snippet)+1)
	fence := strings.Repeat("`", fenceLen)
	lang := strings.TrimSpace(q.Lang)
	return fmt.Sprintf("%s\n%s%s\n%s\n%s", header, fence, lang, q.Snippet, fence)
}

// maxConsecutiveBackticks scans s and returns the length of the longest consecutive run of '`' characters.
// maxConsecutiveBackticks 扫描文本并返回其中最长连续反引号的长度。
func maxConsecutiveBackticks(s string) int {
	best, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			cur++
			if cur > best {
				best = cur
			}
		} else {
			cur = 0
		}
	}
	return best
}

//endregion -----------------------------------------------------------------
