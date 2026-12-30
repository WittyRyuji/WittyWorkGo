/*
    WITTYCODE APPLICATION

	Layer 2 single-model Agent Harness contract header: prompt budgets, assembly inputs, attachment and snippet descriptors

    File    : core/harness/harness.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/27 - 15:10
	Note	: Pure Go stdlib + Layer 0-2 core/* only (never imports core/fusion; core/session never imports core/harness).
*/

package harness

import (
	"errors"

	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region Constants & Sentinel Errors ---------------------------------------

// Canonical P4.1 token, byte, and depth constants aligned with docs/harness_p41_prompt.md.
// 与 docs/harness_p41_prompt.md 锁定的 P4.1 Token、字节与目录查找深度常量。
const (
	// DefaultContextWindow is assumed conservatively when a model's context window is unknown.
	// DefaultContextWindow 在模型上下文窗口未知时采用的保守默认值（128,000）。
	DefaultContextWindow = 128_000

	// DefaultUpdateReassembleTokens triggers a full opening-block reassembly once mid-session updates exceed 4 Ki tokens.
	// DefaultUpdateReassembleTokens 定义中途更新块累计超过 4k Token 时触发一次完整开场块重组的阈值。
	DefaultUpdateReassembleTokens = 4 * 1024

	// MaxRepoAgentsDepth caps upward directory traversal when searching for .git root.
	// MaxRepoAgentsDepth 限制从项目目录向上查找 .git 仓库根的最大目录层数（12 层）。
	MaxRepoAgentsDepth = 12

	// MaxAgentsFileBytes caps a single AGENTS.md file read from disk (1 MiB).
	// MaxAgentsFileBytes 限制单个仓库 AGENTS.md 文件的最大允许读取字节数（1 MiB）。
	MaxAgentsFileBytes = 1024 * 1024

	// MaxAttachmentTextRunes caps decoded characters sent inline for one text attachment (120,000 runes).
	// MaxAttachmentTextRunes 限制单个文本/代码附件内联发送的最大字符数（12 万字）。
	MaxAttachmentTextRunes = 120_000

	// AttachmentHeadRunes preserves the leading 80,000 runes when truncating an oversized text attachment.
	// AttachmentHeadRunes 在超长文本附件截留时保留开头 8 万字符。
	AttachmentHeadRunes = 80_000

	// AttachmentTailRunes preserves the trailing 40,000 runes (such as crash stack traces in logs) when truncating.
	// AttachmentTailRunes 在超长文本附件截留时保留末尾 4 万字符（保留日志末尾报错堆栈）。
	AttachmentTailRunes = 40_000

	// MaxAttachmentBriefRunes caps the deterministic one-line brief attached to <file ... brief="...">.
	// MaxAttachmentBriefRunes 限制附件标签中极短简介说明的最大字符数（120 字）。
	MaxAttachmentBriefRunes = 120

	// ACPSafePromptBytes is the conservative UTF-8 stdin byte ceiling below Antigravity's ~180 KiB truncation wall.
	// ACPSafePromptBytes 是低于 ACP 外部代理 ~180 KiB 截断墙的保守单条用户输入 UTF-8 字节预警线（160 KiB）。
	ACPSafePromptBytes = 160 * 1024
)

// ErrBinaryAttachment indicates an uploaded raw attachment decoded as non-text binary payload.
// ErrBinaryAttachment 表示上传的原始附件经编码探测为二进制非文本内容，不可作为纯文本内联发送。
var ErrBinaryAttachment = errors.New("attachment is binary and cannot be sent as text")

// ErrAttachmentCacheWrite indicates decoded attachment text could not be durably written to local cache storage.
// ErrAttachmentCacheWrite 表示解码后的附件全文无法写入本地缓存目录，严禁静默伪报可读路径。
var ErrAttachmentCacheWrite = errors.New("failed to write attachment cache")

// ErrAttachmentDigestMismatch indicates a caller-supplied SHA-256 digest does not match the actual attachment content.
// ErrAttachmentDigestMismatch 表示调用方传入的 SHA-256 摘要与实际附件内容不符，禁止复用或写入缓存。
var ErrAttachmentDigestMismatch = errors.New("attachment sha256 digest does not match content")

// ErrAttachmentUnavailable indicates an evicted attachment cannot be read back locally and requires user re-attachment.
// ErrAttachmentUnavailable 表示已被压缩移出可见历史且本地来源不可读的附件无法安全重试，需提示用户重新提供文件。
var ErrAttachmentUnavailable = errors.New("attachment content is no longer in visible context and cannot be read back locally")

//endregion -----------------------------------------------------------------
// region Prompt & Attachment Contracts -------------------------------------

// PromptBudget holds window-tiered token ceilings for the fixed opening block and permanent tool declarations.
// PromptBudget 保存按模型上下文窗口分档后的固定部分（开场块与工具声明）各项 Token 上限。
type PromptBudget struct {
	WindowTier             int
	FixedTotal             int
	BaseTokens             int
	EnvTokens              int
	PersonaTokens          int
	RulesTokens            int
	CatalogTokens          int
	ProjectMapTokens       int
	ToolDeclTokens         int
	TagOverheadTokens      int
	ReservedTokens         int
	UpdateReassembleTokens int
}

// ResolvePromptBudget returns the locked P4.1 fixed-part token budget scaled for contextWindow.
// Core 7k segments (base, env, persona, tool decls, tag overhead) never shrink; only rules, catalog, map, and reserve scale on smaller windows.
// ResolvePromptBudget 按目标上下文窗口返回锁定的 P4.1 固定部分预算：7k 核心段永不缩水，小窗口仅缩减规则、目录、地图与预留项。
func ResolvePromptBudget(contextWindow int) PromptBudget {
	win := contextWindow
	if win <= 0 {
		win = DefaultContextWindow
	}
	base := PromptBudget{
		BaseTokens:             1024,
		EnvTokens:              512,
		PersonaTokens:          1024,
		ToolDeclTokens:         4096,
		TagOverheadTokens:      512,
		UpdateReassembleTokens: DefaultUpdateReassembleTokens,
	}
	switch {
	case win >= 128_000:
		base.WindowTier = 128_000
		base.FixedTotal = 24 * 1024
		base.RulesTokens = 8 * 1024
		base.CatalogTokens = 4 * 1024
		base.ProjectMapTokens = 2 * 1024
		base.ReservedTokens = 3 * 1024
	case win >= 64_000:
		base.WindowTier = 64_000
		base.FixedTotal = 16 * 1024
		base.RulesTokens = 4 * 1024
		base.CatalogTokens = 2 * 1024
		base.ProjectMapTokens = 1 * 1024
		base.ReservedTokens = 2 * 1024
	default:
		base.WindowTier = 32_000
		base.FixedTotal = 12 * 1024
		base.RulesTokens = 2 * 1024
		base.CatalogTokens = 1 * 1024
		base.ProjectMapTokens = 512
		base.ReservedTokens = 1536
	}
	return base
}

// CatalogEntry describes one one-line tool, skill, or MCP entry rendered in Segment 7 (<catalog>).
// CatalogEntry 描述开场块第 7 段（<catalog>）中的单行工具、技能或 MCP 摘要条目。
type CatalogEntry struct {
	Name    string
	Summary string
}

// RepoRuleFile holds one discovered repository AGENTS.md file (or a skipped file notice).
// RepoRuleFile 保存从仓库根目录到项目目录发现的单份 AGENTS.md 内容或跳过原因。
type RepoRuleFile struct {
	Path          string
	RelPath       string
	Content       string
	SkippedReason string
}

// PromptInput carries all vendor-neutral inputs required to build the deterministic 8-segment opening block and mid-session updates.
// PromptInput 承载组装确定性八段开场块与中途更新块所需的全部厂商中立输入。
type PromptInput struct {
	IsACP            bool
	AnswerLanguage   string
	ThinkingLanguage string
	WorkingDir       string
	OS               string
	Shell            string
	LocalDate        string
	Persona          string
	RepoFiles        []RepoRuleFile
	ProjectRules     string
	GlobalRules      string
	HasTools         bool
	Catalog          []CatalogEntry
	ProjectMap       string
	ContextWindow    int
}

// AssembledPrompt holds the rendered opening block, per-segment SHA-256 digests, individual rendered segment tags, notices, and token estimate.
// AssembledPrompt 保存拼装完成后的开场块文本、各段 SHA-256 指纹、分段成品、缩减提示与 Token 估算值。
type AssembledPrompt struct {
	OpeningBlock    string
	SegmentHashes   map[string]string
	SegmentTexts    map[string]string
	Notices         []string
	EstimatedTokens int
}

// AttachmentReuseContext describes the current turn's visible history, in-turn sent digests, and file-read capability for safe attachment deduplication.
// AttachmentReuseContext 描述本轮模型实际可见历史、同轮已发摘要集合与 read 工具能力，用于决定同哈希附件发复用标签还是重发正文。
type AttachmentReuseContext struct {
	ActiveMessages []provider.Message
	VisibleDigests map[string]bool
	HasReadTool    bool
	IsACP          bool
}

// SessionPromptResolution holds the full output of ResolveSessionPromptDetailed including non-chat notices and reassembly flag.
// SessionPromptResolution 承载单轮提示词解析的完整结果，含开场块、中途更新块、新状态、非对话缩减提示与是否触发重组标志。
type SessionPromptResolution struct {
	OpeningBlock      string
	FreshOpeningBlock string
	DeveloperUpdate   string
	NextState         *capsule.PromptState
	Notices           []string
	Reassembled       bool
}

// AttachmentInput carries one user-attached text/code/document payload for backend decoding, caching, and tag formatting.
// AttachmentInput 承载单份用户文本/代码/文档附件原始字节或已提取正文，供后端统一解码、落盘与打标。
type AttachmentInput struct {
	Name          string
	SourcePath    string
	RawBytes      []byte
	ExtractedText string
	OrigBytes     int
	SHA256        string
	Partial       bool
	PartialReason string
}

// RetryAttachmentInput carries lightweight metadata recorded on a pending turn so Retry can re-evaluate
// visibility against current history and re-inline verified content from disk when compaction evicted it.
// RetryAttachmentInput 保存待重试回合的轻量附件元数据，供 Retry 按最新可见历史重新判断复用或从已校验缓存补发正文。
type RetryAttachmentInput struct {
	ID          int
	Name        string
	SHA256      string
	CacheSHA256 string
	SourcePath  string
	CachePath   string
	IsCached    bool
	OrigBytes   int
	Lines       int
	Brief       string
}

// PreparedAttachment holds the formatted <file> payload, local readable path, ultra-short brief, truncation stats, and reuse flag.
// PreparedAttachment 保存后端处理后的附件 <file> 标签载荷、本地可读路径、极短简介、截留统计、不可用标志及新增登记项。
type PreparedAttachment struct {
	FileID      int
	Name        string
	LocalPath   string
	SHA256      string
	CacheSHA256 string
	OrigBytes   int
	Lines       int
	SentRunes   int
	Truncated   bool
	Reused      bool
	Unavailable bool
	Brief       string
	WireText    string
	AddedEntry  *capsule.SeenAttachment
}

// QuoteSnippet describes one code/document excerpt referenced from the editor or preview pane.
// QuoteSnippet 描述用户在编辑器或预览窗格中引用的单段代码或文档摘录。
type QuoteSnippet struct {
	Kind      string
	FilePath  string
	StartLine int
	EndLine   int
	Lang      string
	Snippet   string
}

// EstimateToolsTokens conservatively estimates token usage for permanent tool declarations.
// EstimateToolsTokens 保守估算请求中常驻工具声明切片占用的 Token 数量。
func EstimateToolsTokens(tools []provider.ToolDecl) int {
	if len(tools) == 0 {
		return 0
	}
	total := 0
	for _, t := range tools {
		total += estimateTextTokens(t.Name) + estimateTextTokens(t.Description) + estimateTextTokens(string(t.Parameters)) + 16
	}
	return total
}

//endregion -----------------------------------------------------------------
