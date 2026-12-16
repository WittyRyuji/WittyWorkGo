import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertCircle,
  AlertTriangle,
  ArrowDown,
  AtSign,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  CornerDownLeft,
  CornerUpRight,
  FileCode2,
  Folder,
  GitFork,
  HelpCircle,
  ListChecks,
  ListOrdered,
  ListPlus,
  Paperclip,
  Plus,
  Quote,
  RotateCw,
  Shield,
  Sparkles,
  Square,
  Target,
  TextSelect,
  Upload,
  X,
} from "lucide-react";
import type {
  AgentSeat,
  ChatMessage,
  ComposerContextChip,
  LanguageCode,
  PermissionMode,
  ProjectFolderItem,
  ProviderSummary,
  SessionRecord,
} from "../bridge/types";
import { t } from "../bridge/locale";
import {
  evaluateFusionReadiness,
  findOwningProvider,
  formatContextWindowShort,
  formatEffortLabel,
  getEffortsForModel,
  getModelAvailability,
  getModelDisplayLabel,
  modelMatchesKey,
  normalizeEffortKey,
  normalizeModelLabelForCollision,
  parseGoalCommand,
  shortProviderTag,
  type FusionConfigSlice,
} from "../bridge/mappers";
import { DiffCard } from "./CodeBlock";
import { TelemetryBar } from "./TelemetryBar";
import { TurnNav, readingIndex, type TurnNavItem } from "./TurnNav";

interface ChatStreamProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  session: SessionRecord;
  agents: AgentSeat[];
  projects?: ProjectFolderItem[];
  providers?: ProviderSummary[];
  hiddenModels?: string[];
  disabledModelEfforts?: Record<string, string[]>;
  fusionConfig?: FusionConfigSlice;
  compactAt?: number;
  compactAuto?: boolean;
  compact?: boolean;
  liveBackend?: boolean;
  composerSeed?: string;
  onClearComposerSeed?: () => void;
  pendingContextChips?: ComposerContextChip[];
  onRemoveContextChip?: (id: string) => void;
  onClearContextChips?: () => void;
  focusComposerTick?: number;
  followUpMode?: "queue" | "steer";
  onClearActiveGoal?: () => void;
  onAttachContextChip?: (chip: ComposerContextChip) => void;
  onStopTurn?: () => void;
  onQueueMessage?: (
    text: string,
    attachments?: Array<{ name: string; sizeLabel: string }>,
    contextChips?: ComposerContextChip[],
  ) => void;
  onSteerMessage?: (
    text: string,
    attachments?: Array<{ name: string; sizeLabel: string }>,
    contextChips?: ComposerContextChip[],
  ) => void;
  onRemoveQueuedMessage?: (queueId: string) => void;
  onSendQueuedNow?: (queueId: string) => void;
  onSendMessage: (
    text: string,
    attachments?: Array<{ name: string; sizeLabel: string }>,
    contextChips?: ComposerContextChip[],
  ) => void;
  onApproveDiff: (diffId: string) => void;
  onOpenFileReview: (path: string) => void;
  onOpenTeamPanel: () => void;
  onOpenPlanPanel?: () => void;
  onOpenProviderSettings?: () => void;
  onOpenFusionSettings?: () => void;
  onRefreshProviders?: () => Promise<void>;
  onChangeModel: (model: string) => void;
  onChangeEffort: (effort: string) => void;
  onChangePermission?: (mode: PermissionMode) => void;
  onChangeProject?: (projectId: string, projectName: string) => void;
  onBranchFromTurn?: (turnSeq: number) => void;
  onResolveSpecialCard?: (
    msgId: string,
    resolution: "approved" | "denied" | "revised" | "retried",
    optionId?: string,
    customAnswer?: string,
  ) => void;
}

const SLASH_COMMANDS = [
  { name: "plan", desc: "Toggle Plan Mode & open structured execution plan", zhDesc: "切换 Plan 模式并打开右侧分步计划面板" },
  { name: "compact", desc: "Summarize earlier turns into compact capsule context", zhDesc: "立即压缩早期对话上下文（完整分片保留在本地）" },
  { name: "goal", args: "<target>", desc: "Run autonomous loop until verified target completion", zhDesc: "设定持续推进目标，直到全套测试验证通过" },
  { name: "summarize-diff", desc: "Skill · Audit diff with boundary checks & risk flags", zhDesc: "技能 · 结构化审查代码 Diff 与边界风险" },
  { name: "numbered-reply", desc: "Skill · Format clarifying choices as quick 1/2/3 reply", zhDesc: "技能 · 以编号格式快速回复多选提问" },
];

const MODEL_CATALOG: Array<{ id: string; provider: string }> = [
  { id: "Gemini 4", provider: "Gemini Developer / Vertex" },
  { id: "Claude 4.5", provider: "Anthropic / BYOK" },
  { id: "GPT-5", provider: "ChatGPT Plan (OAuth)" },
  { id: "Gemini 4 Flash", provider: "Gemini Developer · Fast" },
  { id: "DeepSeek R1", provider: "OpenAI-Compatible BYOK" },
];
const PERMISSION_OPTIONS: Array<{
  id: PermissionMode;
  label: string;
  zhLabel: string;
  desc: string;
  zhDesc: string;
}> = [
  {
    id: "always-ask",
    label: "Ask",
    zhLabel: "Ask",
    desc: "Approve writes & shell actions",
    zhDesc: "执行写入与终端命令前弹窗确认",
  },
  {
    id: "auto",
    label: "Auto",
    zhLabel: "Auto",
    desc: "Auto-approve safe workspace edits",
    zhDesc: "工作区内文件修改自动放行",
  },
  {
    id: "full-access",
    label: "Full",
    zhLabel: "Full",
    desc: "Unrestricted command & tool runs",
    zhDesc: "不提示直接执行所有工具链调用",
  },
];

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function renderInlineMarkdown(text: string) {
  const parts = text.split(/(`[^`]+`|\*\*[^*]+\*\*)/g);
  return parts.map((part, idx) => {
    if (part.startsWith("`") && part.endsWith("`")) {
      return (
        <code
          key={idx}
          className="font-code mx-0.5 rounded-[5px] border px-1.5 py-0.5 text-[0.88em]"
          style={{
            background: "var(--bg-card-soft)",
            borderColor: "var(--border)",
            color: "var(--text-primary)",
          }}
        >
          {part.slice(1, -1)}
        </code>
      );
    }
    if (part.startsWith("**") && part.endsWith("**")) {
      return (
        <strong key={idx} className="font-semibold" style={{ color: "var(--text-primary)" }}>
          {part.slice(2, -2)}
        </strong>
      );
    }
    return <span key={idx}>{part}</span>;
  });
}

function renderMarkdownBlocks(raw: string, streaming = false) {
  if (!raw) {
    return streaming ? <span className="stream-cursor" /> : null;
  }
  const lines = raw.replace(/\r\n/g, "\n").split("\n");
  const blocks: ReactNode[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];
    if (!line.trim()) {
      i++;
      continue;
    }

    // Fenced code block ```lang
    if (line.trimStart().startsWith("```")) {
      const langLabel = line.trimStart().slice(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trimStart().startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      blocks.push(
        <div
          key={`code-${blocks.length}`}
          className="my-2 overflow-x-auto rounded-[8px] border"
          style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
        >
          {langLabel && (
            <div
              className="font-code border-b px-3 py-1 text-[10.5px] font-medium select-none"
              style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
            >
              {langLabel}
            </div>
          )}
          <pre
            className="font-code m-0 px-3 py-2 text-[12px] leading-relaxed select-text"
            style={{ color: "var(--text-primary)" }}
          >
            <code>{codeLines.join("\n")}</code>
          </pre>
        </div>,
      );
      continue;
    }

    // GFM Markdown table
    if (
      line.includes("|") &&
      i + 1 < lines.length &&
      /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[i + 1])
    ) {
      const splitRow = (row: string) =>
        row
          .trim()
          .replace(/^\|/, "")
          .replace(/\|$/, "")
          .split("|")
          .map((cell) => cell.trim());
      const headers = splitRow(line);
      i += 2;
      const bodyRows: string[][] = [];
      while (i < lines.length && lines[i].includes("|") && lines[i].trim() !== "") {
        bodyRows.push(splitRow(lines[i]));
        i++;
      }
      blocks.push(
        <div
          key={`tbl-${blocks.length}`}
          className="my-2 overflow-x-auto rounded-[8px] border"
          style={{ borderColor: "var(--border)" }}
        >
          <table className="w-full border-collapse text-[12.5px]">
            <thead>
              <tr style={{ background: "var(--bg-card-soft)" }}>
                {headers.map((h, hIdx) => (
                  <th
                    key={hIdx}
                    className="border-b px-2.5 py-1.5 text-left font-semibold"
                    style={{ borderColor: "var(--border)", color: "var(--text-primary)" }}
                  >
                    {renderInlineMarkdown(h)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {bodyRows.map((row, rIdx) => (
                <tr
                  key={rIdx}
                  className="border-b last:border-b-0"
                  style={{ borderColor: "var(--border)" }}
                >
                  {row.map((cell, cIdx) => (
                    <td key={cIdx} className="px-2.5 py-1.5" style={{ color: "var(--text-body)" }}>
                      {renderInlineMarkdown(cell)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }

    // Heading (#, ##, ###)
    const headingMatch = /^(#{1,3})\s+(.+)$/.exec(line.trim());
    if (headingMatch) {
      const lvl = headingMatch[1].length;
      const sizeCls =
        lvl === 1 ? "text-[15.5px] font-semibold mt-2.5 mb-1" : lvl === 2 ? "text-[14.5px] font-semibold mt-2 mb-1" : "text-[13.8px] font-semibold mt-1.5 mb-0.5";
      blocks.push(
        <div key={`h-${blocks.length}`} className={sizeCls} style={{ color: "var(--text-primary)" }}>
          {renderInlineMarkdown(headingMatch[2])}
        </div>,
      );
      i++;
      continue;
    }

    // Unordered bullet list
    if (/^\s*[-*•]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*•]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*•]\s+/, ""));
        i++;
      }
      blocks.push(
        <ul key={`ul-${blocks.length}`} className="my-1.5 list-disc space-y-1 pl-5">
          {items.map((it, idx) => (
            <li key={idx}>{renderInlineMarkdown(it)}</li>
          ))}
        </ul>,
      );
      continue;
    }

    // Ordered numbered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ""));
        i++;
      }
      blocks.push(
        <ol key={`ol-${blocks.length}`} className="my-1.5 list-decimal space-y-1 pl-5">
          {items.map((it, idx) => (
            <li key={idx}>{renderInlineMarkdown(it)}</li>
          ))}
        </ol>,
      );
      continue;
    }

    // Blockquote
    if (line.trimStart().startsWith(">")) {
      const qLines: string[] = [];
      while (i < lines.length && lines[i].trimStart().startsWith(">")) {
        qLines.push(lines[i].trimStart().replace(/^>\s?/, ""));
        i++;
      }
      blocks.push(
        <blockquote
          key={`bq-${blocks.length}`}
          className="my-1.5 rounded-r-[6px] border-l-[3px] px-3 py-1"
          style={{
            borderColor: "var(--accent)",
            background: "var(--accent-tint)",
            color: "var(--text-body)",
          }}
        >
          {renderInlineMarkdown(qLines.join(" "))}
        </blockquote>,
      );
      continue;
    }

    // Regular paragraph (consume consecutive plain lines)
    const paraLines: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== "" &&
      !lines[i].trimStart().startsWith("```") &&
      !/^#{1,3}\s+/.test(lines[i].trim()) &&
      !/^\s*[-*•]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i]) &&
      !lines[i].trimStart().startsWith(">") &&
      !(
        lines[i].includes("|") &&
        i + 1 < lines.length &&
        /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[i + 1])
      )
    ) {
      paraLines.push(lines[i]);
      i++;
    }
    if (paraLines.length > 0) {
      blocks.push(
        <p key={`p-${blocks.length}`} className="my-1 first:mt-0 last:mb-0 whitespace-pre-wrap">
          {renderInlineMarkdown(paraLines.join("\n"))}
        </p>,
      );
    }
  }

  return (
    <div className="space-y-1">
      {blocks}
      {streaming && <span className="stream-cursor" />}
    </div>
  );
}

function formatThoughtDuration(ms: number, lang: LanguageCode): string {
  const sec = Math.max(0.1, ms / 1000);
  if (sec < 60) {
    const label = sec >= 10 ? `${Math.round(sec)}s` : `${sec.toFixed(1)}s`;
    return lang === "zh-CN" ? `已思考 ${label}` : `Worked for ${label}`;
  }
  const mins = Math.floor(sec / 60);
  const rem = Math.round(sec % 60);
  return lang === "zh-CN"
    ? `已思考 ${mins}分${rem}秒`
    : `Worked for ${mins}m ${rem}s`;
}

function ThoughtPill({
  lang,
  summary,
  trace,
  startedAt,
  durationMs,
  active = false,
}: {
  lang: LanguageCode;
  summary?: string;
  trace?: string[];
  startedAt?: number;
  durationMs?: number;
  active?: boolean;
}) {
  // Always collapsed by default across Claude, GPT, Gemini, Grok, and ACP — click to expand like AG's "Worked for X.Xs"
  const [open, setOpen] = useState(false);
  const [liveNow, setLiveNow] = useState(() => Date.now());
  const mountTimeRef = useRef<number>(startedAt ?? Date.now());

  useEffect(() => {
    if (startedAt) {
      mountTimeRef.current = startedAt;
    }
  }, [startedAt]);

  useEffect(() => {
    if (!active) return;
    setLiveNow(Date.now());
    const id = window.setInterval(() => setLiveNow(Date.now()), 200);
    return () => window.clearInterval(id);
  }, [active]);

  const hasTrace = Boolean(trace && trace.length > 0);
  const resolvedLabel = (() => {
    if (active) {
      const elapsedSec = Math.max(0.1, (liveNow - mountTimeRef.current) / 1000);
      const secText = elapsedSec >= 10 ? `${Math.round(elapsedSec)}s` : `${elapsedSec.toFixed(1)}s`;
      return lang === "zh-CN" ? `思考中… ${secText}` : `Working… ${secText}`;
    }
    if (typeof durationMs === "number" && durationMs > 0) {
      return formatThoughtDuration(durationMs, lang);
    }
    if (summary && summary.trim() && summary !== "Reasoning..." && summary !== "Reasoning trace") {
      return summary;
    }
    return lang === "zh-CN" ? "查看思考过程" : "Thought process";
  })();

  return (
    <div
      className="space-y-1.5"
      data-thought-pill="true"
      data-thought-active={active ? "true" : "false"}
      data-thought-open={open ? "true" : "false"}
    >
      <button
        type="button"
        onClick={() => hasTrace && setOpen((v) => !v)}
        className={`calm-ctl inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11.5px] select-none ${
          active ? "thought-pill-running" : ""
        } ${hasTrace ? "cursor-pointer" : "cursor-default"}`}
        style={{
          background: active ? "var(--accent-tint)" : "var(--bg-card-soft)",
          borderColor: active ? "transparent" : "var(--border)",
          color: active ? "var(--accent-ink)" : "var(--text-secondary)",
        }}
      >
        <Sparkles
          className={`h-3 w-3 shrink-0 ${active ? "animate-pulse" : ""}`}
          style={{ color: active ? "var(--accent)" : "var(--text-faint)" }}
        />
        {active && (
          <span className="inline-flex h-2.5 items-end gap-[2px]" aria-hidden="true">
            <span className="wave-bar h-2.5" style={{ animationDelay: "0ms" }} />
            <span className="wave-bar h-2.5" style={{ animationDelay: "180ms" }} />
            <span className="wave-bar h-2.5" style={{ animationDelay: "360ms" }} />
          </span>
        )}
        <span className={`font-code font-medium ${active ? "satin-ink" : ""}`}>{resolvedLabel}</span>
        {hasTrace &&
          (open ? (
            <ChevronDown className="h-3.5 w-3.5 opacity-75" />
          ) : (
            <ChevronRight className="h-3.5 w-3.5 opacity-75" />
          ))}
      </button>

      <AnimatePresence initial={false}>
        {open && trace && trace.length > 0 && (
          <motion.div
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            transition={{ duration: 0.22, ease: [0.22, 1, 0.36, 1] }}
            className="overflow-hidden"
          >
            <div
              className="font-code max-h-[300px] space-y-1.5 overflow-y-auto rounded-lg border px-3 py-2 text-[11.5px] leading-relaxed whitespace-pre-wrap select-text"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border)",
                color: "var(--text-secondary)",
              }}
            >
              {trace.map((step, idx) => (
                <div key={idx} className="flex gap-2">
                  {trace.length > 1 && <span style={{ color: "var(--accent)" }}>{idx + 1}.</span>}
                  <span className="min-w-0 flex-1 break-words">{step}</span>
                </div>
              ))}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

export function ChatStream({
  lang,
  resolvedTheme,
  session,
  agents,
  projects = [],
  providers = [],
  hiddenModels = [],
  disabledModelEfforts,
  fusionConfig,
  compactAt = 85,
  compactAuto = true,
  compact = false,
  liveBackend = false,
  composerSeed,
  onClearComposerSeed,
  pendingContextChips = [],
  onRemoveContextChip,
  onClearContextChips,
  focusComposerTick = 0,
  followUpMode = "queue",
  onClearActiveGoal,
  onAttachContextChip,
  onStopTurn,
  onQueueMessage,
  onSteerMessage,
  onRemoveQueuedMessage,
  onSendQueuedNow,
  onSendMessage,
  onApproveDiff,
  onOpenFileReview,
  onOpenTeamPanel,
  onOpenPlanPanel,
  onOpenProviderSettings,
  onOpenFusionSettings,
  onRefreshProviders,
  onChangeModel,
  onChangeEffort,
  onChangePermission,
  onChangeProject,
  onBranchFromTurn,
  onResolveSpecialCard,
}: ChatStreamProps) {
  const [draft, setDraft] = useState("");
  const [askingDrafts, setAskingDrafts] = useState<
    Record<string, { optionId?: string; customText: string }>
  >({});
  const [attachments, setAttachments] = useState<Array<{ name: string; sizeLabel: string }>>([]);
  const [openMenu, setOpenMenu] = useState<"model" | "effort" | "permission" | "project" | "team" | null>(null);
  const [menuAnchor, setMenuAnchor] = useState<{ left: number; bottom: number } | null>(null);
  const [stripFade, setStripFade] = useState<{ left: boolean; right: boolean }>({
    left: false,
    right: false,
  });
  const leftStripRef = useRef<HTMLDivElement>(null);
  const portalMenuRef = useRef<HTMLDivElement>(null);
  const [slashIndex, setSlashIndex] = useState(0);
  const [selectedChip, setSelectedChip] = useState<string>("core/capsule/shard.go");
  const [sweepingChip, setSweepingChip] = useState<string>("");
  const [isDragOver, setIsDragOver] = useState(false);
  const [retryingProviders, setRetryingProviders] = useState(false);
  const [blockedPulseTick, setBlockedPulseTick] = useState(0);
  const [chatCtxMenu, setChatCtxMenu] = useState<{
    x: number;
    y: number;
    selectedText: string;
    messageText: string;
    authorLabel: string;
    timestamp: string;
  } | null>(null);
  const dragDepthRef = useRef(0);
  const chatCtxMenuRef = useRef<HTMLDivElement>(null);
  const scrollContainerRef = useRef<HTMLDivElement>(null);
  const messagesBodyRef = useRef<HTMLDivElement>(null);
  const pinnedToBottomRef = useRef(true);
  const jumpTargetRef = useRef<number | null>(null);
  const measuredRef = useRef({ content: 0, viewport: 0 });
  const activeRafRef = useRef(0);
  const [showScrollDown, setShowScrollDown] = useState(false);
  const [activeTurnId, setActiveTurnId] = useState<string | null>(null);
  const endRef = useRef<HTMLDivElement>(null);
  const uploadRef = useRef<HTMLInputElement>(null);
  const composerRef = useRef<HTMLDivElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const slashMatch = /^\/([A-Za-z0-9-]*)$/.exec(draft);
  const slashQuery = slashMatch ? slashMatch[1].toLowerCase() : null;
  const filteredSlash = SLASH_COMMANDS.filter(
    (c) => slashQuery === null || c.name.startsWith(slashQuery),
  );
  const showSlashPopup = slashQuery !== null && filteredSlash.length > 0;

  const runSlashCommand = (cmdName: string) => {
    setOpenMenu(null);
    if (cmdName === "plan") {
      onOpenPlanPanel?.();
      setDraft("");
      return;
    }
    if (cmdName === "goal") {
      setDraft("/goal ");
      return;
    }
    setDraft(`/${cmdName} `);
  };

  const closeComposerMenu = () => {
    setOpenMenu(null);
    setMenuAnchor(null);
  };

  const toggleComposerMenu = (
    kind: "model" | "effort" | "permission" | "project" | "team",
    triggerEl: HTMLElement | null,
    menuW: number,
  ) => {
    if (openMenu === kind) {
      closeComposerMenu();
      return;
    }
    if (triggerEl) {
      const rect = triggerEl.getBoundingClientRect();
      const left = Math.max(8, Math.min(rect.left, window.innerWidth - menuW - 8));
      const bottom = Math.max(8, window.innerHeight - rect.top + 6);
      setMenuAnchor({ left, bottom });
    }
    setOpenMenu(kind);
  };

  const updateStripFade = () => {
    const el = leftStripRef.current;
    if (!el) return;
    const left = el.scrollLeft > 2;
    const right = el.scrollWidth - el.clientWidth - el.scrollLeft > 2;
    setStripFade((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
  };

  useEffect(() => {
    if (!openMenu) return;
    const onDocDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (
        composerRef.current?.contains(target) ||
        portalMenuRef.current?.contains(target)
      ) {
        return;
      }
      closeComposerMenu();
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") closeComposerMenu();
    };
    const onResize = () => closeComposerMenu();
    document.addEventListener("mousedown", onDocDown);
    document.addEventListener("keydown", onEsc);
    window.addEventListener("resize", onResize);
    return () => {
      document.removeEventListener("mousedown", onDocDown);
      document.removeEventListener("keydown", onEsc);
      window.removeEventListener("resize", onResize);
    };
  }, [openMenu]);

  useEffect(() => {
    if (composerSeed) {
      setDraft((prev) => (prev ? `${prev}\n${composerSeed}` : composerSeed));
      onClearComposerSeed?.();
    }
  }, [composerSeed, onClearComposerSeed]);

  useEffect(() => {
    if (focusComposerTick > 0) {
      requestAnimationFrame(() => textareaRef.current?.focus());
    }
  }, [focusComposerTick]);

  useEffect(() => {
    if (!chatCtxMenu) return;
    const onDown = (e: MouseEvent) => {
      if (chatCtxMenuRef.current && !chatCtxMenuRef.current.contains(e.target as Node)) {
        setChatCtxMenu(null);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setChatCtxMenu(null);
    };
    const onBlur = () => setChatCtxMenu(null);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    window.addEventListener("blur", onBlur);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("blur", onBlur);
    };
  }, [chatCtxMenu]);

  const lastMessage = session.messages[session.messages.length - 1];
  const lastMsgContentLen = lastMessage?.content?.length ?? 0;
  const lastMsgThoughtLen = (lastMessage?.thoughtTrace ?? []).reduce((sum, s) => sum + s.length, 0);

  // Group flat messages into per-turn navigation entries (one tick per user turn, matching legacy WittyCode).
  const turnItems = useMemo<TurnNavItem[]>(() => {
    const items: TurnNavItem[] = [];
    for (const msg of session.messages) {
      if (msg.role === "user") {
        const goalParsed = msg.goalMode
          ? { isGoal: true, goalText: msg.content }
          : parseGoalCommand(msg.content);
        let raw = (goalParsed.isGoal ? goalParsed.goalText || msg.content : msg.content).trim();
        if (!raw && msg.attachments?.length) {
          raw = msg.attachments.map((a) => a.name).join("、");
        }
        if (!raw && msg.contextChips?.length) {
          raw = msg.contextChips.map((c) => c.fileName).join("、");
        }
        raw = raw.replace(/\s+/g, " ").trim();
        const turnIndex = items.length + 1;
        if (!raw) {
          raw = lang === "zh-CN" ? `第 ${turnIndex} 轮` : `Turn #${turnIndex}`;
        }
        const chars = Array.from(raw);
        const label = chars.length > 108 ? `${chars.slice(0, 108).join("")}…` : raw;
        const status: TurnNavItem["status"] =
          msg.deliveryState === "failed"
            ? "failed"
            : msg.deliveryState === "sending"
              ? "running"
              : "done";
        items.push({
          id: msg.id,
          index: turnIndex,
          label,
          status,
          timestamp: msg.timestamp,
        });
      } else if (items.length > 0) {
        const cur = items[items.length - 1]!;
        if (msg.streaming) {
          cur.status = "running";
        } else if (
          msg.failed ||
          msg.deliveryState === "failed" ||
          msg.specialCard?.kind === "error"
        ) {
          cur.status = "failed";
        } else if (cur.status !== "failed") {
          cur.status = "done";
        }
      } else {
        const turnIndex = 1;
        const raw = msg.content.replace(/\s+/g, " ").trim() || msg.authorName || `Turn #1`;
        const chars = Array.from(raw);
        items.push({
          id: msg.id,
          index: turnIndex,
          label: chars.length > 108 ? `${chars.slice(0, 108).join("")}…` : raw,
          status: msg.streaming
            ? "running"
            : msg.failed || msg.deliveryState === "failed"
              ? "failed"
              : "done",
          timestamp: msg.timestamp,
        });
      }
    }
    if (items.length > 0 && session.runState === "working") {
      const tail = items[items.length - 1]!;
      if (tail.status !== "failed") {
        tail.status = "running";
      }
    }
    return items;
  }, [session.messages, session.runState, lang]);

  const turnAnchorSet = useMemo(() => new Set(turnItems.map((t) => t.id)), [turnItems]);
  const turnItemsRef = useRef<TurnNavItem[]>(turnItems);
  turnItemsRef.current = turnItems;

  const syncActiveTurn = () => {
    const el = scrollContainerRef.current;
    const body = messagesBodyRef.current;
    const items = turnItemsRef.current;
    if (!el || !body || items.length === 0) {
      setActiveTurnId((prev) => (prev === null ? prev : null));
      return;
    }
    const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (pinnedToBottomRef.current || distFromBottom <= 48) {
      const lastId = items[items.length - 1]?.id ?? null;
      setActiveTurnId((prev) => (prev === lastId ? prev : lastId));
      return;
    }
    const anchors = body.querySelectorAll<HTMLElement>("[data-turn-anchor]");
    if (!anchors.length) return;
    const readingLine = el.getBoundingClientRect().top + 56;
    const idx = readingIndex(
      anchors.length,
      (i) => anchors[i]!.getBoundingClientRect().top,
      readingLine,
      false,
    );
    const id = anchors[idx]?.dataset.turnAnchor ?? items[0]?.id ?? null;
    setActiveTurnId((prev) => (prev === id ? prev : id));
  };

  const scheduleSyncActiveTurn = () => {
    if (activeRafRef.current) return;
    activeRafRef.current = requestAnimationFrame(() => {
      activeRafRef.current = 0;
      syncActiveTurn();
    });
  };

  const scrollToBottom = (behavior: ScrollBehavior = "auto") => {
    const el = scrollContainerRef.current;
    if (!el) return;
    const maxTop = Math.max(0, el.scrollHeight - el.clientHeight);
    if (behavior === "smooth") {
      jumpTargetRef.current = Math.abs(el.scrollTop - maxTop) >= 4 ? maxTop : null;
      el.scrollTo({ top: maxTop, behavior: "smooth" });
    } else {
      jumpTargetRef.current = null;
      el.scrollTop = el.scrollHeight;
    }
    measuredRef.current = { content: el.scrollHeight, viewport: el.clientHeight };
    scheduleSyncActiveTurn();
  };

  const applyScrollLayout = () => {
    const el = scrollContainerRef.current;
    if (!el) return;
    const contentH = el.scrollHeight;
    const viewH = el.clientHeight;
    if (pinnedToBottomRef.current) {
      if (
        measuredRef.current.content !== contentH ||
        measuredRef.current.viewport !== viewH ||
        contentH - el.scrollTop - viewH > 2
      ) {
        jumpTargetRef.current = null;
        el.scrollTop = contentH;
      }
      setShowScrollDown((prev) => (prev ? false : prev));
    } else {
      const dist = contentH - el.scrollTop - viewH;
      const shouldShow = dist > 48 && contentH > viewH + 48;
      setShowScrollDown((prev) => (prev === shouldShow ? prev : shouldShow));
    }
    measuredRef.current = { content: contentH, viewport: viewH };
    scheduleSyncActiveTurn();
  };

  const jumpToTurn = (id: string, instant = false) => {
    const el = scrollContainerRef.current;
    const body = messagesBodyRef.current;
    if (!el || !body) return;
    const target = body.querySelector<HTMLElement>(
      `[data-turn-anchor="${CSS.escape(id)}"]`,
    );
    if (!target) return;
    const maxTop = Math.max(0, el.scrollHeight - el.clientHeight);
    const desiredTop = Math.max(
      0,
      Math.min(
        maxTop,
        el.scrollTop +
          target.getBoundingClientRect().top -
          el.getBoundingClientRect().top -
          18,
      ),
    );
    const useSmooth =
      !instant &&
      !(
        typeof window !== "undefined" &&
        window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
      );
    jumpTargetRef.current =
      useSmooth && Math.abs(el.scrollTop - desiredTop) >= 4 ? desiredTop : null;
    const nearBottom = el.scrollHeight - desiredTop - el.clientHeight <= 48;
    pinnedToBottomRef.current = nearBottom;
    setActiveTurnId(id);
    setShowScrollDown(!nearBottom && el.scrollHeight > el.clientHeight + 48);
    el.scrollTo({ top: desiredTop, behavior: useSmooth ? "smooth" : "auto" });
  };

  // Snap to latest message whenever switching or opening a session.
  useEffect(() => {
    pinnedToBottomRef.current = true;
    jumpTargetRef.current = null;
    setShowScrollDown(false);
    const id = requestAnimationFrame(() => scrollToBottom("auto"));
    return () => {
      cancelAnimationFrame(id);
      if (activeRafRef.current) {
        cancelAnimationFrame(activeRafRef.current);
        activeRafRef.current = 0;
      }
    };
  }, [session.id]);

  // Follow streaming assistant text, reasoning deltas, new user/assistant messages, and working-state transitions
  // whenever the user is pinned near the bottom (never hijacks scroll if user intentionally scrolled up to read history).
  useEffect(() => {
    const id = requestAnimationFrame(() => applyScrollLayout());
    return () => cancelAnimationFrame(id);
  }, [
    session.messages.length,
    lastMessage?.id,
    lastMsgContentLen,
    lastMsgThoughtLen,
    lastMessage?.streaming,
    session.runState,
  ]);

  // Keep pinned to bottom when inner content height or viewport size grows/shrinks asynchronously
  // (e.g. Shiki code highlight, tables, images, expanded cards, window resize).
  useEffect(() => {
    const body = messagesBodyRef.current;
    const viewport = scrollContainerRef.current;
    if (!body || !viewport || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      applyScrollLayout();
    });
    ro.observe(body);
    ro.observe(viewport);
    return () => ro.disconnect();
  }, [session.id, session.messages.length > 0]);

  const formatChipRange = (chip: ComposerContextChip) => {
    if (chip.startLine <= 0) return "";
    return chip.startLine === chip.endLine ? `L${chip.startLine}` : `L${chip.startLine}–L${chip.endLine}`;
  };

  const isTurnBusy =
    session.runState === "working" ||
    Boolean(lastMessage && lastMessage.role === "user" && lastMessage.deliveryState === "sending") ||
    Boolean(lastMessage && lastMessage.role === "assistant" && lastMessage.streaming);
  const hasDraft = Boolean(draft.trim() || attachments.length > 0 || pendingContextChips.length > 0);
  const queuedList = session.queuedMessages ?? [];
  const hasGoalCap = Boolean(session.activeGoal?.text);
  const hasQueueCap = queuedList.length > 0;

  useEffect(() => {
    const el = leftStripRef.current;
    if (!el) return;
    updateStripFade();
    const raf = requestAnimationFrame(updateStripFade);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(() => updateStripFade());
      ro.observe(el);
    }
    window.addEventListener("resize", updateStripFade);
    return () => {
      cancelAnimationFrame(raf);
      ro?.disconnect();
      window.removeEventListener("resize", updateStripFade);
    };
  }, [session.id, session.model, session.effort, session.messages.length, session.project, isTurnBusy, hasDraft]);

  // Evaluate live availability for both single-model and Fusion orchestration modes.
  const isFusionSelected = session.model === "Fusion";
  const hasUnreachableProviders = providers.some((p) => p.enabled && p.status === "error");
  const singleModelAvail = useMemo(
    () =>
      liveBackend && !isFusionSelected
        ? getModelAvailability(providers, session.model, hiddenModels, lang)
        : { available: true, kind: "ok" as const },
    [liveBackend, isFusionSelected, providers, session.model, hiddenModels, lang],
  );
  const fusionReadiness = useMemo(
    () =>
      liveBackend
        ? evaluateFusionReadiness(providers, fusionConfig, lang)
        : {
            ready: true,
            hasFailover: false,
            effectiveMainModel: fusionConfig?.fusionMain?.model || "Gemini 4",
            effectiveMainEffort: fusionConfig?.fusionMain?.effort || "high",
            failoverNotes: [] as string[],
            tiers: [],
          },
    [liveBackend, providers, fusionConfig, lang],
  );

  // Red `!` only appears when an ENABLED/configured model is broken/unreachable/signed-out (never for manually disabled or hidden models).
  const isSingleModelBroken =
    Boolean(session.model) &&
    !singleModelAvail.available &&
    singleModelAvail.kind !== "disabled" &&
    singleModelAvail.kind !== "hidden";
  const selectedModelUnavailable = liveBackend
    ? isFusionSelected
      ? !fusionReadiness.ready
      : isSingleModelBroken
    : false;
  const sendBlocked = liveBackend
    ? isFusionSelected
      ? !fusionReadiness.ready
      : !singleModelAvail.available
    : false;

  const composerStatusCap: {
    tone: "error" | "warn";
    title: string;
    message: string;
    showFusionLink: boolean;
  } | null = (() => {
    if (!liveBackend) return null;
    if (isFusionSelected) {
      if (!fusionReadiness.ready && fusionReadiness.blockReason) {
        return {
          tone: "error",
          title: lang === "zh-CN" ? "Fusion 不可用" : "Fusion Blocked",
          message: fusionReadiness.blockReason,
          showFusionLink: true,
        };
      }
      if (fusionReadiness.hasFailover && fusionReadiness.failoverNotes.length > 0) {
        return {
          tone: "warn",
          title: lang === "zh-CN" ? "Fusion 同级容灾" : "Fusion Failover",
          message: fusionReadiness.failoverNotes.join(lang === "zh-CN" ? "；" : "; "),
          showFusionLink: true,
        };
      }
      return null;
    }
    if (!singleModelAvail.available && singleModelAvail.reason) {
      if (!session.model && !hasUnreachableProviders && !hasDraft && blockedPulseTick === 0) {
        // Fresh empty workspace before user tries to type/send: let the clean empty-state CTA speak without double clutter.
        return null;
      }
      const isManuallyOff =
        singleModelAvail.kind === "disabled" || singleModelAvail.kind === "hidden";
      return {
        tone: isManuallyOff ? "warn" : "error",
        title: isManuallyOff
          ? singleModelAvail.kind === "disabled"
            ? lang === "zh-CN"
              ? "通道已停用"
              : "Provider Disabled"
            : lang === "zh-CN"
              ? "模型已隐藏"
              : "Model Hidden"
          : session.model
            ? lang === "zh-CN"
              ? "模型不可用"
              : "Model Unavailable"
            : lang === "zh-CN"
              ? "通道不可用"
              : "Unavailable",
        message: singleModelAvail.reason,
        showFusionLink: false,
      };
    }
    return null;
  })();

  const hasStatusCap = Boolean(composerStatusCap);
  const hasTopCap = hasStatusCap || hasGoalCap || hasQueueCap;

  const buildPayloadText = () => {
    const clean = draft.trim();
    const fallbackText =
      pendingContextChips.length > 0
        ? lang === "zh-CN"
          ? "请查看并分析选中的上下文。"
          : "Please review and explain the referenced context."
        : `Review attached file(s): ${attachments.map((a) => a.name).join(", ")}`;
    return clean || fallbackText;
  };

  const clearComposerInputs = () => {
    setDraft("");
    setAttachments([]);
    onClearContextChips?.();
    setOpenMenu(null);
  };

  const submit = () => {
    if (sendBlocked) {
      setBlockedPulseTick((n) => n + 1);
      return;
    }
    if (!hasDraft) return;
    pinnedToBottomRef.current = true;
    setShowScrollDown(false);
    onSendMessage(buildPayloadText(), attachments, pendingContextChips);
    clearComposerInputs();
    requestAnimationFrame(() => scrollToBottom("smooth"));
  };

  const submitFollowUp = (mode: "queue" | "steer") => {
    if (sendBlocked) {
      setBlockedPulseTick((n) => n + 1);
      return;
    }
    if (!hasDraft) return;
    pinnedToBottomRef.current = true;
    setShowScrollDown(false);
    const payload = buildPayloadText();
    if (mode === "steer") {
      if (onSteerMessage) {
        onSteerMessage(payload, attachments, pendingContextChips);
      } else {
        onStopTurn?.();
        onSendMessage(payload, attachments, pendingContextChips);
      }
    } else if (onQueueMessage) {
      onQueueMessage(payload, attachments, pendingContextChips);
    } else {
      onSendMessage(payload, attachments, pendingContextChips);
    }
    clearComposerInputs();
  };

  const openChatContextMenu = (
    e: React.MouseEvent,
    messageText: string,
    authorLabel: string,
    timestamp: string,
  ) => {
    e.preventDefault();
    e.stopPropagation();
    const sel = window.getSelection()?.toString().trim() ?? "";
    const menuW = 228;
    const menuH = 196;
    setChatCtxMenu({
      x: Math.max(8, Math.min(e.clientX, window.innerWidth - menuW)),
      y: Math.max(8, Math.min(e.clientY, window.innerHeight - menuH)),
      selectedText: sel,
      messageText: messageText.trim(),
      authorLabel,
      timestamp,
    });
  };

  const attachChatContextChip = (kind: "ask" | "quote") => {
    if (!chatCtxMenu) return;
    const snippet = (chatCtxMenu.selectedText || chatCtxMenu.messageText).trim();
    if (!snippet) {
      setChatCtxMenu(null);
      return;
    }
    const label = chatCtxMenu.timestamp
      ? `${chatCtxMenu.authorLabel} · ${chatCtxMenu.timestamp}`
      : chatCtxMenu.authorLabel;
    if (onAttachContextChip) {
      onAttachContextChip({
        id: `ctx-chat-${kind}-${Date.now()}`,
        kind,
        filePath: `chat/${chatCtxMenu.authorLabel}`,
        fileName: label,
        lang: "markdown",
        startLine: 0,
        endLine: 0,
        snippet,
      });
    } else {
      const prefix = kind === "ask" ? "Ask about:\n" : "> ";
      setDraft((prev) => (prev ? `${prev}\n${prefix}${snippet}` : `${prefix}${snippet}`));
    }
    setChatCtxMenu(null);
    requestAnimationFrame(() => textareaRef.current?.focus());
  };

  const handleAttachFiles = (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0) return;
    const next = Array.from(fileList).map((f) => ({
      name: f.name,
      sizeLabel: formatBytes(f.size),
    }));
    setAttachments((prev) => [...prev, ...next]);
  };

  const backendGroups: Array<{
    backendName: string;
    badge?: string;
    unavailable?: boolean;
    unavailableLabel?: string;
    unavailableReason?: string;
    models: Array<{ id: string; label: string; meta?: string }>;
  }> =
    liveBackend || providers.length > 0
      ? (() => {
          const groups: Array<{
            backendName: string;
            badge?: string;
            unavailable?: boolean;
            unavailableLabel?: string;
            unavailableReason?: string;
            models: Array<{ id: string; label: string; meta?: string }>;
          }> = [];
          for (const p of providers) {
            // Manually disabled providers must NEVER appear in the dropdown or display red `!`.
            if (!p.enabled) continue;
            const isHealthy = p.status === "connected";
            const isEnabledBroken =
              p.status === "error" ||
              (Boolean(session.model) &&
                session.model !== "Fusion" &&
                singleModelAvail.providerId === p.id &&
                singleModelAvail.kind !== "disabled" &&
                singleModelAvail.kind !== "hidden");
            if (!isHealthy && !isEnabledBroken) continue;
            let items = p.models
              .map((mc) => ({
                id: mc.id,
                label: mc.label || mc.id,
                meta: formatContextWindowShort(mc.contextWindow) || mc.note,
              }))
              .filter(
                (m) =>
                  modelMatchesKey(m, session.model) ||
                  (!hiddenModels.includes(m.id) &&
                    !hiddenModels.some((h) => !h.includes(":") && h === m.label)),
              );
            if (
              items.length === 0 &&
              Boolean(session.model) &&
              session.model !== "Fusion" &&
              singleModelAvail.providerId === p.id
            ) {
              items = [
                {
                  id: session.model,
                  label: getModelDisplayLabel(providers, session.model) || session.model,
                  meta: undefined,
                },
              ];
            }
            if (items.length === 0) continue;
            const unavailableLabel =
              p.status === "error"
                ? lang === "zh-CN"
                  ? "不可达"
                  : "Unreachable"
                : p.status === "missing"
                  ? lang === "zh-CN"
                    ? "未登录"
                    : "Signed Out"
                  : !p.enabled
                    ? lang === "zh-CN"
                      ? "已停用"
                      : "Disabled"
                    : undefined;
            groups.push({
              backendName: p.name,
              badge: p.kind.toUpperCase(),
              unavailable: !isHealthy,
              unavailableLabel,
              unavailableReason: p.errorText || p.detail,
              models: items,
            });
          }
          // Sort healthy groups above unavailable groups so healthy replacements stay fast to pick.
          groups.sort((a, b) => Number(Boolean(a.unavailable)) - Number(Boolean(b.unavailable)));
          return groups;
        })()
      : [
          {
            backendName: "Backends",
            models: MODEL_CATALOG.filter(
              (m) => m.id === session.model || !hiddenModels.includes(m.id),
            ).map((m) => ({ id: m.id, label: m.id, meta: m.provider })),
          },
        ];

  const hasHealthyBackendGroups = backendGroups.some((g) => !g.unavailable);
  const activeModelEfforts = session.model
    ? getEffortsForModel(providers, session.model, disabledModelEfforts)
    : [];
  const activeModelDisplay =
    getModelDisplayLabel(providers, session.model) ||
    (!hasHealthyBackendGroups
      ? lang === "zh-CN"
        ? "无可用模型"
        : "No Available Model"
      : lang === "zh-CN"
        ? "选择模型"
        : "Select Model");
  const activeModelOwner =
    session.model && session.model !== "Fusion"
      ? findOwningProvider(providers, session.model)
      : undefined;
  const activeModelCollisionTag = (() => {
    if (!activeModelOwner || !session.model || session.model === "Fusion") return "";
    const norm = normalizeModelLabelForCollision(activeModelDisplay);
    if (!norm) return "";
    let matchingBackends = 0;
    for (const grp of backendGroups) {
      if (grp.models.some((m) => normalizeModelLabelForCollision(m.label) === norm)) {
        matchingBackends++;
      }
    }
    return matchingBackends > 1 ? shortProviderTag(activeModelOwner) : "";
  })();
  const rawEffortKey = normalizeEffortKey(session.effort);
  const activeEffortKey =
    rawEffortKey && activeModelEfforts.includes(rawEffortKey)
      ? rawEffortKey
      : activeModelEfforts[0] || "";

  const activePermission =
    PERMISSION_OPTIONS.find((p) => p.id === (session.permissionMode ?? "auto")) ?? PERMISSION_OPTIONS[1];

  const mainAgent = agents.find((a) => a.group === "main") ?? agents[0];
  const mainAgentName = mainAgent?.name || "Iris";
  const mainAgentAvatar = mainAgent?.pack.avatarUrl || "./image/iris_closeup.png";

  const padX = compact ? "px-4" : "px-8";

  const handleDragEnter = (e: React.DragEvent<HTMLDivElement>) => {
    const hasFiles = Array.from(e.dataTransfer?.types ?? []).includes("Files");
    if (!hasFiles) return;
    e.preventDefault();
    e.stopPropagation();
    dragDepthRef.current += 1;
    setIsDragOver(true);
  };

  const handleDragOver = (e: React.DragEvent<HTMLDivElement>) => {
    const hasFiles = Array.from(e.dataTransfer?.types ?? []).includes("Files");
    if (!hasFiles) return;
    e.preventDefault();
    e.stopPropagation();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
    if (!isDragOver) setIsDragOver(true);
  };

  const handleDragLeave = (e: React.DragEvent<HTMLDivElement>) => {
    if (!isDragOver) return;
    e.preventDefault();
    e.stopPropagation();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setIsDragOver(false);
    }
  };

  const handleDropFiles = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    dragDepthRef.current = 0;
    setIsDragOver(false);
    if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
      handleAttachFiles(e.dataTransfer.files);
      requestAnimationFrame(() => textareaRef.current?.focus());
    }
  };

  return (
    <div
      data-chat-dropzone="true"
      onDragEnter={handleDragEnter}
      onDragOver={handleDragOver}
      onDragLeave={handleDragLeave}
      onDrop={handleDropFiles}
      className="relative flex h-full min-h-0 min-w-0 flex-1 flex-col"
      style={{
        background: "var(--bg-chat-stage)",
        backdropFilter: "var(--chat-backdrop)",
      }}
    >
      {/* Drag-and-Drop Attachment Overlay (#1) */}
      <AnimatePresence>
        {isDragOver && (
          <motion.div
            data-chat-drop-overlay="true"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.14 }}
            className="pointer-events-none absolute inset-3 z-50 flex flex-col items-center justify-center gap-2 rounded-[14px] border-2 border-dashed select-none"
            style={{
              background:
                resolvedTheme === "dark"
                  ? "rgba(24, 26, 31, 0.84)"
                  : "rgba(239, 246, 255, 0.86)",
              borderColor: "var(--accent)",
              backdropFilter: "blur(12px)",
            }}
          >
            <div
              className="flex h-11 w-11 items-center justify-center rounded-full border"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-active)",
                color: "var(--accent)",
              }}
            >
              <Upload className="h-5 w-5" />
            </div>
            <div className="text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
              {lang === "zh-CN" ? "释放即可添加附件到当前对话" : "Drop files to attach to conversation"}
            </div>
            <div className="text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
              {lang === "zh-CN" ? "支持同时拖入多个代码、文档或图片文件" : "Supports multiple code, document, or image files"}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
      {/* Conversation stage: left-edge TurnNav rail + scrollable messages + centered Jump-to-Bottom button */}
      <div className="relative flex min-h-0 flex-1 flex-col">
        {turnItems.length > 0 && (
          <TurnNav
            items={turnItems}
            activeId={activeTurnId}
            lang={lang}
            compact={compact}
            onSelect={jumpToTurn}
          />
        )}
        <div
          ref={scrollContainerRef}
          onWheel={(e) => {
            jumpTargetRef.current = null;
            if (e.deltaY < 0) {
              const el = e.currentTarget;
              if (el.scrollHeight > el.clientHeight + 48) {
                pinnedToBottomRef.current = false;
              }
            }
          }}
          onPointerDown={() => {
            jumpTargetRef.current = null;
          }}
          onScroll={(e) => {
            const el = e.currentTarget;
            if (
              measuredRef.current.content !== el.scrollHeight ||
              measuredRef.current.viewport !== el.clientHeight
            ) {
              applyScrollLayout();
              return;
            }
            if (
              jumpTargetRef.current !== null &&
              Math.abs(el.scrollTop - jumpTargetRef.current) <= 4
            ) {
              jumpTargetRef.current = null;
            }
            if (jumpTargetRef.current === null) {
              const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
              const nearBottom = distFromBottom <= 48;
              pinnedToBottomRef.current = nearBottom;
              const shouldShow = !nearBottom && el.scrollHeight > el.clientHeight + 48;
              setShowScrollDown((prev) => (prev === shouldShow ? prev : shouldShow));
              scheduleSyncActiveTurn();
            }
          }}
          className={`flex min-h-0 flex-1 flex-col overflow-y-auto ${
            turnItems.length > 0
              ? compact
                ? "pl-7 pr-4"
                : "pl-10 pr-8"
              : padX
          }`}
        >
        {session.messages.length === 0 ? (
          <div className="flex flex-1 flex-col items-center justify-center py-6 text-center select-none">
            <div className="text-[16px] font-semibold tracking-tight" style={{ color: "var(--text-primary)" }}>
              {lang === "zh-CN" ? "新对话" : "New Conversation"}
            </div>
            <p className="mt-1.5 max-w-[340px] text-[12.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
              {session.model
                ? lang === "zh-CN"
                  ? "输入任意内容即可开始。"
                  : "Type anything to go."
                : hasUnreachableProviders
                  ? lang === "zh-CN"
                    ? "当前已配置的模型通道不可达，请检查网络或前往「设置 → 账号与模型」重试。"
                    : "Configured model providers are currently unreachable. Check your network or retry in Settings → Accounts & Models."
                  : lang === "zh-CN"
                    ? "前往「设置 → 账号与模型」配置模型即可开始对话。"
                    : "Configure a model in Settings → Accounts & Models to start chatting."}
            </p>
            {!session.model && onOpenProviderSettings && (
              <button
                type="button"
                onClick={onOpenProviderSettings}
                className="calm-ctl mt-3.5 cursor-pointer rounded-[8px] border px-3.5 py-1.5 text-[12px] font-semibold"
                style={{
                  background: "var(--accent-tint)",
                  borderColor: "var(--border-active)",
                  color: "var(--accent-ink)",
                }}
              >
                {lang === "zh-CN" ? "前往配置账号与模型" : "Configure Accounts & Models"}
              </button>
            )}
          </div>
        ) : (
          <div ref={messagesBodyRef} className="space-y-5 pt-5 pb-3">
        {session.messages.map((msg: ChatMessage, msgIdx: number) =>
          msg.role === "user" ? (() => {
            const goalParsed = msg.goalMode
              ? { isGoal: true, goalText: msg.content }
              : parseGoalCommand(msg.content);
            return (
            <div key={msg.id} data-turn-anchor={msg.id} className="space-y-4">
              {msgIdx > 0 && (
                <div
                  data-turn-divider="true"
                  aria-hidden="true"
                  className="mx-auto h-px w-1/2 select-none"
                  style={{
                    background:
                      resolvedTheme === "dark"
                        ? "linear-gradient(90deg, transparent 0%, rgba(255, 255, 255, 0.068) 16%, rgba(255, 255, 255, 0.068) 84%, transparent 100%)"
                        : "linear-gradient(90deg, transparent 0%, rgba(15, 23, 42, 0.068) 16%, rgba(15, 23, 42, 0.068) 84%, transparent 100%)",
                  }}
                />
              )}
              <motion.div
                initial={{ opacity: 0, y: 6, filter: "blur(3px)" }}
                animate={{ opacity: 1, y: 0, filter: "blur(0px)" }}
                transition={{ duration: 0.24, ease: [0.22, 1, 0.36, 1] }}
                className="flex flex-col items-end gap-1.5"
              >
                {msg.contextChips && msg.contextChips.length > 0 && (
                  <div className="flex max-w-[82%] flex-wrap justify-end gap-1.5 select-none">
                    {msg.contextChips.map((chip) => (
                      <span
                        key={chip.id}
                        title={`${chip.filePath}#${formatChipRange(chip)}${chip.snippet ? `\n\n${chip.snippet}` : ""}`}
                        className="font-code inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px]"
                        style={{
                          background: chip.kind === "ask" ? "var(--accent-tint)" : "var(--bg-card)",
                          borderColor: chip.kind === "ask" ? "var(--border-active)" : "var(--border-strong)",
                          color: chip.kind === "ask" ? "var(--accent-ink)" : "var(--text-secondary)",
                        }}
                      >
                        {chip.kind === "ask" ? (
                          <Sparkles className="h-3 w-3 shrink-0" style={{ color: "var(--accent)" }} />
                        ) : (
                          <FileCode2 className="h-3 w-3 shrink-0" style={{ color: "var(--accent)" }} />
                        )}
                        <span className="max-w-[160px] truncate">{chip.fileName}</span>
                        {formatChipRange(chip) && (
                          <span className="opacity-75">#{formatChipRange(chip)}</span>
                        )}
                      </span>
                    ))}
                  </div>
                )}
                {msg.attachments && msg.attachments.length > 0 && (
                  <div className="flex flex-wrap justify-end gap-1.5">
                    {msg.attachments.map((att, idx) => (
                      <span
                        key={idx}
                        className="font-code inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px]"
                        style={{
                          background: "var(--bg-card)",
                          borderColor: "var(--border)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        <Paperclip className="h-3 w-3" />
                        {att.name} ({att.sizeLabel})
                      </span>
                    ))}
                  </div>
                )}
                <div
                  data-chat-msg-bubble="user"
                  onContextMenu={(e) =>
                    openChatContextMenu(
                      e,
                      goalParsed.isGoal ? goalParsed.goalText || msg.content : msg.content,
                      msg.authorName || "User",
                      msg.timestamp,
                    )
                  }
                  className="max-w-[78%] rounded-[12px] rounded-br-[4px] border px-3.5 py-2.5 text-[13.5px] leading-[21px] select-text"
                  style={{
                    background: "var(--bg-user-pill)",
                    borderColor: goalParsed.isGoal
                      ? msg.goalState === "completed"
                        ? "rgba(16, 185, 129, 0.34)"
                        : msg.goalState === "failed"
                          ? "rgba(209, 59, 75, 0.36)"
                          : "var(--border-active)"
                      : "var(--border)",
                    color: "var(--text-primary)",
                  }}
                >
                  {goalParsed.isGoal ? (() => {
                    const gState = msg.goalState ?? "active";
                    const isCompleted = gState === "completed";
                    const isFailed = gState === "failed";
                    return (
                      <div className="flex items-start gap-2">
                        <span className="inline-flex h-[21px] shrink-0 items-center">
                          <span
                            data-goal-badge="true"
                            data-goal-state={gState}
                            className="inline-flex h-[19px] items-center gap-1 rounded-[5px] border px-1.5 text-[11px] leading-none font-semibold select-none"
                            style={{
                              background: isCompleted
                                ? "var(--status-ok-bg)"
                                : isFailed
                                  ? "var(--status-err-bg)"
                                  : "var(--accent-tint)",
                              borderColor: isCompleted
                                ? "rgba(16, 185, 129, 0.36)"
                                : isFailed
                                  ? "rgba(209, 59, 75, 0.36)"
                                  : "var(--border-active)",
                              color: isCompleted
                                ? "var(--status-ok)"
                                : isFailed
                                  ? "var(--status-err)"
                                  : "var(--accent-ink)",
                            }}
                          >
                            <Target
                              className="h-3 w-3 shrink-0"
                              style={{
                                color: isCompleted
                                  ? "var(--status-ok)"
                                  : isFailed
                                    ? "var(--status-err)"
                                    : "var(--accent)",
                              }}
                            />
                            <span>Goal</span>
                          </span>
                        </span>
                        <span className="min-w-0 leading-[21px] break-words whitespace-pre-wrap">
                          {goalParsed.goalText || msg.content}
                        </span>
                      </div>
                    );
                  })() : (
                    msg.content
                  )}
                </div>
                <div
                  data-msg-delivered-time="user"
                  className="font-code flex items-center justify-end gap-1 pr-0.5 text-[10.5px] select-none"
                  style={{
                    color:
                      msg.deliveryState === "failed"
                        ? "var(--status-err)"
                        : "var(--text-faint)",
                  }}
                >
                  {msg.deliveryState === "sending" ? (
                    <span>{lang === "zh-CN" ? "发送中…" : "Sending…"}</span>
                  ) : msg.deliveryState === "failed" ? (
                    <span>
                      {lang === "zh-CN" ? "未送达" : "Failed"} · {msg.timestamp}
                    </span>
                  ) : (
                    <>
                      <Check className="h-2.5 w-2.5 opacity-75" />
                      <span>{msg.timestamp}</span>
                    </>
                  )}
                </div>
              </motion.div>
            </div>
            );
          })() : (
            <motion.div
              key={msg.id}
              data-turn-anchor={turnAnchorSet.has(msg.id) ? msg.id : undefined}
              initial={{ opacity: 0, y: 6, filter: "blur(4px)" }}
              animate={{ opacity: 1, y: 0, filter: "blur(0px)" }}
              transition={{ duration: 0.28, ease: [0.22, 1, 0.36, 1] }}
              className="flex items-start gap-3"
            >
              <img
                src={
                  msg.authorName === "Iris" || msg.authorName === mainAgentName
                    ? mainAgentAvatar
                    : msg.avatarUrl || mainAgentAvatar
                }
                alt={msg.authorName === "Iris" ? mainAgentName : msg.authorName}
                className="mt-0.5 h-[30px] w-[30px] shrink-0 rounded-full border object-cover object-[50%_15%]"
                style={{ borderColor: "var(--border-strong)" }}
              />

              <div className="min-w-0 flex-1 space-y-2.5">
                <div className="flex flex-wrap items-center gap-2 text-[12px] select-none">
                  <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                    {msg.authorName === "Iris" ? mainAgentName : msg.authorName}
                  </span>
                  <span
                    data-msg-delivered-time="assistant"
                    className="font-code text-[11px]"
                    style={{
                      color:
                        msg.deliveryState === "failed" || msg.failed
                          ? "var(--status-err)"
                          : "var(--text-faint)",
                    }}
                  >
                    {msg.streaming
                      ? lang === "zh-CN"
                        ? "接收中…"
                        : "Streaming…"
                      : msg.timestamp}
                  </span>
                  {!msg.streaming && onBranchFromTurn && session.id !== "draft-session" && (() => {
                    const turnMatch = /-t(\d+)-a$/.exec(msg.id);
                    const turnSeq = turnMatch
                      ? Number(turnMatch[1])
                      : session.messages.slice(0, msgIdx + 1).filter((m) => m.role === "assistant").length;
                    if (!turnSeq) return null;
                    return (
                      <button
                        type="button"
                        title={lang === "zh-CN" ? `从第 ${turnSeq} 轮分叉新会话` : `Branch from turn #${turnSeq}`}
                        onClick={() => onBranchFromTurn(turnSeq)}
                        className="calm-ctl ml-1 inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10.5px] opacity-55 transition-opacity hover:opacity-100"
                        style={{ color: "var(--text-faint)" }}
                      >
                        <GitFork className="h-3 w-3" />
                        <span>{lang === "zh-CN" ? "分叉" : "Branch"}</span>
                      </button>
                    );
                  })()}
                </div>

                {!msg.failed &&
                  msg.specialCard?.kind !== "error" &&
                  (Boolean(msg.thoughtTrace?.length) ||
                    Boolean(msg.thoughtSummary) ||
                    typeof msg.thoughtDurationMs === "number" ||
                    (msg.streaming && !msg.content)) && (
                    <ThoughtPill
                      lang={lang}
                      summary={msg.thoughtSummary}
                      trace={msg.thoughtTrace}
                      startedAt={msg.thoughtStartedAt}
                      durationMs={msg.thoughtDurationMs}
                      active={Boolean(msg.streaming && !msg.content)}
                    />
                  )}

                {(msg.content || !msg.streaming) && (
                  <div
                    data-chat-msg-bubble="assistant"
                    onContextMenu={(e) =>
                      openChatContextMenu(
                        e,
                        msg.content,
                        msg.authorName === "Iris" ? mainAgentName : msg.authorName,
                        msg.timestamp,
                      )
                    }
                    className="text-[13.6px] leading-[1.64] select-text"
                    style={{ color: "var(--text-body)" }}
                  >
                    {renderMarkdownBlocks(msg.content, Boolean(msg.streaming))}
                  </div>
                )}

                {msg.diff && !compact && (
                  <DiffCard
                    lang={lang}
                    resolvedTheme={resolvedTheme}
                    diff={msg.diff}
                    onApproveToggle={onApproveDiff}
                    onOpenReview={onOpenFileReview}
                  />
                )}

                {/* Special Transcript Cards: Tool Permission / Asking / Plan Approval / Error (#37) */}
                {msg.specialCard && (() => {
                  const sc = msg.specialCard;
                  const isPerm = sc.kind === "permission";
                  const permKindKey = (sc.body || "").trim().toLowerCase();
                  const permKindLabel = (() => {
                    const zh = lang === "zh-CN";
                    switch (permKindKey) {
                      case "execute":
                      case "exec":
                      case "bash":
                      case "shell":
                        return zh ? "命令执行" : "Execute";
                      case "edit":
                      case "write":
                        return zh ? "文件修改" : "Edit";
                      case "read":
                        return zh ? "文件读取" : "Read";
                      case "fetch":
                      case "network":
                        return zh ? "网络请求" : "Fetch";
                      case "delete":
                        return zh ? "删除操作" : "Delete";
                      case "search":
                        return zh ? "检索" : "Search";
                      default:
                        return sc.body?.trim() ? sc.body.trim().toUpperCase() : zh ? "工具调用" : "Tool";
                    }
                  })();
                  const formatPermOptionLabel = (rawLabel: string, hint?: string) => {
                    if (lang !== "zh-CN") return rawLabel;
                    const lower = `${hint || ""} ${rawLabel}`.toLowerCase();
                    if (/^allow_once\b|allow once/.test(lower)) return "允许本次";
                    if (/^allow_always\b|allow always|always allow/.test(lower)) return "始终允许";
                    if (/^reject_once\b|reject once|deny once/.test(lower)) return "拒绝本次";
                    if (/^reject_always\b|reject always|always reject|always deny/.test(lower)) return "始终拒绝";
                    if (/^reject\b|^deny\b/.test(lower)) return "拒绝";
                    if (/^allow\b|^approve\b/.test(lower)) return "允许";
                    return rawLabel;
                  };
                  return (
                  <div
                    data-special-card-kind={sc.kind}
                    className="rounded-[10px] border p-3.5"
                    style={{
                      background:
                        sc.kind === "error"
                          ? "var(--status-err-bg)"
                          : sc.kind === "approval"
                            ? "var(--accent-tint)"
                            : isPerm
                              ? resolvedTheme === "dark"
                                ? "rgba(217, 119, 6, 0.08)"
                                : "rgba(217, 119, 6, 0.05)"
                              : "var(--bg-card)",
                      borderColor:
                        sc.kind === "error"
                          ? "rgba(209, 59, 75, 0.36)"
                          : sc.kind === "approval"
                            ? "var(--border-active)"
                            : isPerm
                              ? "rgba(217, 119, 6, 0.36)"
                              : "var(--border-strong)",
                      boxShadow:
                        sc.kind === "error"
                          ? "inset 3px 0 0 var(--status-err), var(--shadow-card)"
                          : sc.kind === "approval"
                            ? "inset 3px 0 0 var(--accent), var(--shadow-card)"
                            : "inset 3px 0 0 #D97706, var(--shadow-card)",
                    }}
                  >
                    <div className="mb-1.5 flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        {sc.kind === "error" ? (
                          <AlertTriangle className="h-4 w-4 shrink-0" style={{ color: "var(--status-err)" }} />
                        ) : sc.kind === "approval" ? (
                          <ListChecks className="h-4 w-4 shrink-0" style={{ color: "var(--accent)" }} />
                        ) : isPerm ? (
                          <Shield className="h-4 w-4 shrink-0" style={{ color: "#D97706" }} />
                        ) : (
                          <HelpCircle className="h-4 w-4 shrink-0" style={{ color: "#D97706" }} />
                        )}
                        <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          {isPerm
                            ? lang === "zh-CN"
                              ? "工具执行权限请求"
                              : "Tool Execution Permission"
                            : sc.title}
                        </span>
                      </div>
                      {isPerm ? (
                        <span
                          className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                          style={{
                            background: "rgba(217, 119, 6, 0.14)",
                            color: resolvedTheme === "dark" ? "#fbbf24" : "#b45309",
                          }}
                        >
                          {permKindLabel}
                        </span>
                      ) : (
                        sc.code && (
                          <span
                            className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                            style={{ background: "rgba(209, 59, 75, 0.12)", color: "var(--status-err)" }}
                          >
                            {sc.code}
                          </span>
                        )
                      )}
                    </div>

                    {isPerm ? (
                      <pre
                        className="font-code mb-2.5 max-h-40 overflow-auto rounded-[7px] border px-3 py-2 text-[12px] leading-relaxed whitespace-pre-wrap break-all select-text"
                        style={{
                          background: "var(--bg-card)",
                          borderColor: "var(--border)",
                          color: "var(--text-primary)",
                        }}
                      >
                        {sc.title}
                      </pre>
                    ) : (
                      <div
                        className="mb-2.5 text-[12.5px] leading-relaxed whitespace-pre-line"
                        style={{ color: "var(--text-body)" }}
                      >
                        {sc.body}
                      </div>
                    )}

                    {isPerm && (() => {
                      const resolved = sc.resolved;
                      const pickedOpt = sc.options?.find((o) => o.id === sc.selectedOptionId);
                      const pickedText = pickedOpt
                        ? formatPermOptionLabel(pickedOpt.label, pickedOpt.hint)
                        : sc.selectedOptionId === "__allow_always__"
                          ? lang === "zh-CN"
                            ? "始终允许"
                            : "Allow Always"
                          : sc.selectedOptionId === "__allow_once__"
                            ? lang === "zh-CN"
                              ? "允许本次"
                              : "Allow Once"
                            : sc.selectedOptionId === "__deny__"
                              ? lang === "zh-CN"
                                ? "拒绝"
                                : "Deny"
                              : "";
                      if (resolved === "approved") {
                        return (
                          <div
                            className="inline-flex items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[11.5px] font-medium"
                            style={{
                              background: "var(--status-ok-bg)",
                              borderColor: "rgba(16, 163, 127, 0.32)",
                              color: "var(--status-ok)",
                            }}
                          >
                            <Check className="h-3.5 w-3.5 shrink-0" />
                            <span>
                              {lang === "zh-CN" ? "已允许执行" : "Allowed"}
                              {pickedText ? ` · ${pickedText}` : ""}
                            </span>
                          </div>
                        );
                      }
                      if (resolved === "denied") {
                        return (
                          <div
                            className="inline-flex items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[11.5px] font-medium"
                            style={{
                              background: "var(--status-err-bg)",
                              borderColor: "rgba(209, 59, 75, 0.3)",
                              color: "var(--status-err)",
                            }}
                          >
                            <X className="h-3.5 w-3.5 shrink-0" />
                            <span>
                              {lang === "zh-CN" ? "已拒绝本次执行" : "Denied"}
                              {pickedText ? ` · ${pickedText}` : ""}
                            </span>
                          </div>
                        );
                      }
                      const rawOpts = sc.options && sc.options.length > 0 ? sc.options : null;
                      if (rawOpts) {
                        return (
                          <div className="flex flex-wrap items-center gap-2 pt-0.5">
                            {rawOpts.map((opt, idx) => {
                              const sig = `${opt.hint || ""} ${opt.id} ${opt.label}`.toLowerCase();
                              const isDeny = /reject|deny|cancel/.test(sig);
                              const isAlways = !isDeny && /always/.test(sig);
                              const isPrimary = !isDeny && !isAlways && (idx === 0 || /allow_once|once/.test(sig));
                              return (
                                <button
                                  key={opt.id}
                                  type="button"
                                  onClick={() =>
                                    onResolveSpecialCard?.(
                                      msg.id,
                                      isDeny ? "denied" : "approved",
                                      opt.id,
                                    )
                                  }
                                  className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-semibold"
                                  style={
                                    isDeny
                                      ? {
                                          background: "var(--bg-card)",
                                          borderColor: "rgba(209, 59, 75, 0.36)",
                                          color: "var(--status-err)",
                                        }
                                      : isPrimary
                                        ? {
                                            background: "var(--accent)",
                                            borderColor: "var(--accent)",
                                            color: "#FFFFFF",
                                          }
                                        : {
                                            background: "var(--bg-card)",
                                            borderColor: "var(--border-active)",
                                            color: "var(--accent-ink)",
                                          }
                                  }
                                >
                                  {formatPermOptionLabel(opt.label, opt.hint)}
                                </button>
                              );
                            })}
                          </div>
                        );
                      }
                      return (
                        <div className="flex flex-wrap items-center gap-2 pt-0.5">
                          <button
                            type="button"
                            onClick={() => onResolveSpecialCard?.(msg.id, "approved", "__allow_once__")}
                            className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-semibold"
                            style={{
                              background: "var(--accent)",
                              borderColor: "var(--accent)",
                              color: "#FFFFFF",
                            }}
                          >
                            {lang === "zh-CN" ? "允许本次" : "Allow Once"}
                          </button>
                          <button
                            type="button"
                            onClick={() => onResolveSpecialCard?.(msg.id, "approved", "__allow_always__")}
                            className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-active)",
                              color: "var(--accent-ink)",
                            }}
                          >
                            {lang === "zh-CN" ? "始终允许" : "Allow Always"}
                          </button>
                          <button
                            type="button"
                            onClick={() => onResolveSpecialCard?.(msg.id, "denied", "__deny__")}
                            className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "rgba(209, 59, 75, 0.36)",
                              color: "var(--status-err)",
                            }}
                          >
                            {lang === "zh-CN" ? "拒绝" : "Deny"}
                          </button>
                        </div>
                      );
                    })()}

                    {sc.kind === "asking" && (() => {
                      const draftState = askingDrafts[msg.id] ?? {
                        optionId: sc.selectedOptionId,
                        customText: "",
                      };
                      const resolved = sc.resolved === "approved";
                      const canConfirm = Boolean(draftState.optionId || draftState.customText.trim());
                      return (
                        <div className="space-y-2">
                          {sc.options && (
                            <div className="space-y-1.5">
                              {sc.options.map((opt) => {
                                const picked = (draftState.optionId ?? sc.selectedOptionId) === opt.id;
                                return (
                                  <button
                                    key={opt.id}
                                    type="button"
                                    disabled={resolved}
                                    onClick={() =>
                                      setAskingDrafts((prev) => ({
                                        ...prev,
                                        [msg.id]: { ...draftState, optionId: opt.id },
                                      }))
                                    }
                                    className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-3 py-1.5 text-left text-[12px] disabled:cursor-default"
                                    style={{
                                      background: picked ? "var(--accent-tint)" : "var(--bg-card-soft)",
                                      borderColor: picked ? "var(--border-active)" : "var(--border)",
                                      boxShadow: picked ? "inset 3px 0 0 var(--accent)" : "none",
                                      color: "var(--text-primary)",
                                    }}
                                  >
                                    <span className="flex items-center gap-2 font-medium">
                                      <span
                                        className="flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full border"
                                        style={{
                                          borderColor: picked ? "var(--accent)" : "var(--border-strong)",
                                          background: picked ? "var(--accent)" : "transparent",
                                        }}
                                      >
                                        {picked && <span className="h-1.5 w-1.5 rounded-full bg-white" />}
                                      </span>
                                      <span>{opt.label}</span>
                                    </span>
                                    {opt.hint && (
                                      <span className="font-code text-[11px]" style={{ color: "var(--text-secondary)" }}>
                                        {opt.hint}
                                      </span>
                                    )}
                                  </button>
                                );
                              })}
                            </div>
                          )}

                          {/* Free-form custom answer input + explicit Confirm action (#2) */}
                          {!resolved ? (
                            <div className="flex flex-wrap items-center gap-2 pt-1">
                              <input
                                type="text"
                                value={draftState.customText}
                                onChange={(e) =>
                                  setAskingDrafts((prev) => ({
                                    ...prev,
                                    [msg.id]: { ...draftState, customText: e.target.value },
                                  }))
                                }
                                onKeyDown={(e) => {
                                  if (e.key === "Enter" && canConfirm) {
                                    onResolveSpecialCard?.(
                                      msg.id,
                                      "approved",
                                      draftState.optionId,
                                      draftState.customText.trim() || undefined,
                                    );
                                  }
                                }}
                                placeholder={
                                  lang === "zh-CN"
                                    ? "或自行输入补充回答 / 指令..."
                                    : "Or type your custom answer / instruction..."
                                }
                                className="min-w-[180px] flex-1 rounded-[7px] border px-2.5 py-1.5 text-[12px] outline-none"
                                style={{
                                  background: "var(--bg-card-soft)",
                                  borderColor: "var(--border-strong)",
                                  color: "var(--text-primary)",
                                }}
                              />
                              <button
                                type="button"
                                disabled={!canConfirm}
                                onClick={() =>
                                  onResolveSpecialCard?.(
                                    msg.id,
                                    "approved",
                                    draftState.optionId,
                                    draftState.customText.trim() || undefined,
                                  )
                                }
                                className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-[7px] px-3.5 py-1.5 text-[12px] font-semibold disabled:cursor-not-allowed disabled:opacity-45"
                                style={{
                                  background: "var(--accent)",
                                  color: "var(--accent-text)",
                                }}
                              >
                                <Check className="h-3.5 w-3.5" />
                                <span>{lang === "zh-CN" ? "确认并继续" : "Confirm"}</span>
                              </button>
                            </div>
                          ) : (
                            <div
                              className="flex items-center justify-between rounded-[7px] border px-3 py-1.5 text-[11.5px]"
                              style={{
                                background: "var(--status-ok-bg)",
                                borderColor: "rgba(16, 163, 127, 0.32)",
                                color: "var(--status-ok)",
                              }}
                            >
                              <span className="font-medium">
                                {lang === "zh-CN" ? "已确认回复，继续执行 ✓" : "Confirmed & resumed ✓"}
                                {draftState.customText ? ` · ${draftState.customText}` : ""}
                              </span>
                            </div>
                          )}
                        </div>
                      );
                    })()}

                    {sc.kind === "approval" && (
                      <div className="flex flex-wrap items-center gap-2 pt-0.5">
                        <button
                          type="button"
                          onClick={() => onResolveSpecialCard?.(msg.id, "approved")}
                          className="cursor-pointer rounded-[7px] px-3 py-1.5 text-[12px] font-semibold"
                          style={{
                            background: sc.resolved === "approved" ? "var(--status-ok)" : "var(--accent)",
                            color: "#FFFFFF",
                          }}
                        >
                          {sc.resolved === "approved"
                            ? lang === "zh-CN"
                              ? "已批准执行 ✓"
                              : "Executing Plan ✓"
                            : lang === "zh-CN"
                              ? "执行方案"
                              : "Approve & Execute"}
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            onResolveSpecialCard?.(msg.id, "revised");
                            onOpenPlanPanel?.();
                          }}
                          className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        >
                          {lang === "zh-CN" ? "查看 / 修改计划" : "Inspect Plan"}
                        </button>
                      </div>
                    )}

                    {sc.kind === "error" && (
                      <div className="flex items-center gap-2 pt-0.5">
                        <button
                          type="button"
                          onClick={() => onResolveSpecialCard?.(msg.id, "retried")}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "rgba(209, 59, 75, 0.36)",
                            color: "var(--status-err)",
                          }}
                        >
                          <RotateCw className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "重试本轮请求" : "Retry Turn"}</span>
                        </button>
                      </div>
                    )}
                  </div>
                  );
                })()}

                {msg.chips && msg.chips.length > 0 && (
                  <div className="flex flex-wrap items-center gap-2 pt-0.5">
                    {msg.chips.map((ch, idx) => {
                      if (ch.kind === "pass") {
                        return (
                          <span
                            key={idx}
                            className="font-code inline-flex items-center rounded-[7px] px-2.5 py-1 text-[12px] font-medium"
                            style={{
                              background: "var(--status-ok-bg)",
                              color: "var(--status-ok)",
                            }}
                          >
                            {ch.label}
                          </span>
                        );
                      }
                      const isSelected = Boolean(ch.path && selectedChip === ch.path);
                      return (
                        <button
                          key={idx}
                          type="button"
                          data-sweeping={sweepingChip === ch.label ? "true" : "false"}
                          onClick={() => {
                            if (ch.path) {
                              setSelectedChip(ch.path);
                              onOpenFileReview(ch.path);
                            }
                            setSweepingChip("");
                            requestAnimationFrame(() => setSweepingChip(ch.label));
                          }}
                          className="calm-ctl select-sweep font-code inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[12px]"
                          style={{
                            background: isSelected ? "var(--accent-tint)" : "var(--bg-card)",
                            borderColor: isSelected ? "var(--border-active)" : "var(--border)",
                            color: isSelected ? "var(--text-primary)" : "var(--text-secondary)",
                            boxShadow: "var(--shadow-card)",
                            fontWeight: isSelected ? 500 : 400,
                          }}
                        >
                          <span>{ch.label}</span>
                          {typeof ch.added === "number" && (
                            <span style={{ color: "var(--status-ok)" }}>+{ch.added}</span>
                          )}
                          {typeof ch.removed === "number" && ch.removed > 0 && (
                            <span style={{ color: "var(--status-err)" }}>-{ch.removed}</span>
                          )}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            </motion.div>
          ),
        )}
        {session.runState === "working" &&
          (() => {
            const lastMsg = session.messages[session.messages.length - 1];
            const awaitingBackendAck =
              lastMsg && lastMsg.role === "user" && lastMsg.deliveryState === "sending";
            const alreadyStreamingAssistant =
              lastMsg && lastMsg.role === "assistant" && lastMsg.streaming;
            if (awaitingBackendAck || alreadyStreamingAssistant) return null;
            return (
              <motion.div
                key="live-thinking-indicator"
                initial={{ opacity: 0, y: 6 }}
                animate={{ opacity: 1, y: 0 }}
                transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
                className="flex items-start gap-3.5"
              >
                <div
                  className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center overflow-hidden rounded-full border"
                  style={{ borderColor: "var(--border-active)", background: "var(--accent-tint)" }}
                >
                  <img
                    src={mainAgentAvatar}
                    alt={mainAgentName}
                    className="h-full w-full object-cover object-top"
                  />
                </div>
                <div className="min-w-0 flex-1 space-y-2">
                  <div className="flex flex-wrap items-center gap-2 text-[12px] select-none">
                    <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                      {mainAgentName}
                    </span>
                  </div>
                  <ThoughtPill lang={lang} active />
                </div>
              </motion.div>
            );
          })()}
            <div ref={endRef} />
          </div>
        )}
        </div>

        {/* Floating Quick Jump-to-Bottom button anchored centered directly above Composer / Goal cap */}
        <div className="pointer-events-none absolute inset-x-0 bottom-2.5 z-20 flex justify-center">
          <AnimatePresence>
            {showScrollDown && !showSlashPopup && session.messages.length > 0 && (
              <motion.button
                type="button"
                data-jump-to-bottom-btn="true"
                title={lang === "zh-CN" ? "跳到最下方" : "Jump to bottom"}
                aria-label={lang === "zh-CN" ? "跳到最下方" : "Jump to bottom"}
                initial={{ opacity: 0, y: 8, scale: 0.92 }}
                animate={{ opacity: 1, y: 0, scale: 1 }}
                exit={{ opacity: 0, y: 8, scale: 0.92 }}
                transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
                onClick={() => {
                  pinnedToBottomRef.current = true;
                  setShowScrollDown(false);
                  scrollToBottom("smooth");
                }}
                className="jump-bottom-ctl pointer-events-auto relative flex h-8 w-8 cursor-pointer items-center justify-center rounded-full border select-none"
              >
                <ArrowDown className="h-4 w-4" />
                {isTurnBusy && (
                  <span
                    aria-hidden="true"
                    className="pointer-events-none absolute -top-0.5 -right-0.5 h-2 w-2 rounded-full"
                    style={{
                      background: "var(--accent)",
                      boxShadow: "0 0 0 2px var(--bg-card)",
                    }}
                  />
                )}
              </motion.button>
            )}
          </AnimatePresence>
        </div>
      </div>

      {/* Full-Parity Precision Bottom Composer (+ Attach left of real Model/Effort dropdowns, / Slash Menu, select-none chrome) */}
      <div ref={composerRef} className={`relative shrink-0 pt-2 pb-4 ${padX}`}>

        {/* / Slash Command Menu (#36) */}
        <AnimatePresence>
          {showSlashPopup && (
            <motion.div
              initial={{ opacity: 0, y: 6, scale: 0.98 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, y: 6, scale: 0.98 }}
              transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
              className="mb-2 w-full rounded-[10px] border p-1.5 select-none"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
                backdropFilter: "blur(16px)",
              }}
            >
              <div
                className="mb-1 flex items-center justify-between px-2 py-0.5 text-[10.5px] font-semibold uppercase tracking-[0.04em]"
                style={{ color: "var(--text-faint)" }}
              >
                <span>{lang === "zh-CN" ? "/ 斜杠命令与技能" : "/ Slash Commands & Skills"}</span>
                <span className="font-code">↑↓ Tab / Enter</span>
              </div>
              {filteredSlash.map((cmd, i) => {
                const active = i === slashIndex % filteredSlash.length;
                return (
                  <button
                    key={cmd.name}
                    type="button"
                    onMouseEnter={() => setSlashIndex(i)}
                    onClick={() => runSlashCommand(cmd.name)}
                    className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-3 rounded-[7px] px-2.5 py-1.5 text-left"
                    style={{
                      background: active ? "var(--accent-tint)" : "transparent",
                    }}
                  >
                    <span className="font-code text-[12px] font-semibold" style={{ color: active ? "var(--accent-ink)" : "var(--text-primary)" }}>
                      /{cmd.name}
                      {cmd.args ? ` ${cmd.args}` : ""}
                    </span>
                    <span className="truncate text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN" ? cmd.zhDesc : cmd.desc}
                    </span>
                  </button>
                );
              })}
            </motion.div>
          )}
        </AnimatePresence>

        {/* Model Unavailability / Fusion Failover Status Cap — docked in the exact Goal cap slot above Composer */}
        <AnimatePresence initial={false}>
          {hasStatusCap && composerStatusCap && (
            <motion.div
              key={`${composerStatusCap.tone}-${blockedPulseTick}`}
              data-model-status-cap="true"
              data-status-tone={composerStatusCap.tone}
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: 4 }}
              transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
              className="flex items-center justify-between gap-2.5 rounded-t-[11px] border border-b-0 px-3.5 py-1.5 text-[12px] select-none"
              style={{
                background:
                  composerStatusCap.tone === "error"
                    ? resolvedTheme === "dark"
                      ? "rgba(224, 108, 117, 0.14)"
                      : "rgba(209, 59, 75, 0.075)"
                    : resolvedTheme === "dark"
                      ? "rgba(245, 158, 11, 0.14)"
                      : "rgba(245, 158, 11, 0.085)",
                borderColor:
                  composerStatusCap.tone === "error"
                    ? "rgba(209, 59, 75, 0.32)"
                    : "rgba(217, 119, 6, 0.34)",
                backdropFilter: "blur(14px)",
              }}
            >
              <div className="flex min-w-0 items-center gap-2">
                <span
                  className="inline-flex shrink-0 items-center gap-1 font-semibold"
                  style={{
                    color:
                      composerStatusCap.tone === "error"
                        ? "var(--status-err)"
                        : resolvedTheme === "dark"
                          ? "#fbbf24"
                          : "#b45309",
                  }}
                >
                  <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                  <span>{composerStatusCap.title}:</span>
                </span>
                <span
                  className="truncate font-medium"
                  title={composerStatusCap.message}
                  style={{ color: "var(--text-primary)" }}
                >
                  {composerStatusCap.message}
                </span>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                {onRefreshProviders && (
                  <button
                    type="button"
                    disabled={retryingProviders}
                    onClick={async () => {
                      setRetryingProviders(true);
                      try {
                        await onRefreshProviders();
                      } finally {
                        setRetryingProviders(false);
                      }
                    }}
                    className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium disabled:cursor-wait disabled:opacity-60"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  >
                    <RotateCw className={`h-3 w-3${retryingProviders ? " animate-spin" : ""}`} />
                    <span>{lang === "zh-CN" ? "重试" : "Retry"}</span>
                  </button>
                )}
                {(composerStatusCap.showFusionLink ? onOpenFusionSettings ?? onOpenProviderSettings : onOpenProviderSettings) && (
                  <button
                    type="button"
                    onClick={() =>
                      composerStatusCap.showFusionLink && onOpenFusionSettings
                        ? onOpenFusionSettings()
                        : onOpenProviderSettings?.()
                    }
                    className="calm-ctl inline-flex cursor-pointer items-center rounded border px-2 py-0.5 text-[11px] font-medium"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      color: "var(--accent-ink)",
                    }}
                  >
                    {composerStatusCap.showFusionLink
                      ? lang === "zh-CN"
                        ? "Fusion 设置"
                        : "Fusion Settings"
                      : lang === "zh-CN"
                        ? "账号与模型"
                        : "Settings"}
                  </button>
                )}
              </div>
            </motion.div>
          )}
        </AnimatePresence>

        {/* Active Goal & Multi-Queue Stacked Header Caps seamlessly docked above Composer (#6) */}
        <AnimatePresence initial={false}>
          {hasGoalCap && (
            <motion.div
              data-active-goal-bar="true"
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: 4 }}
              transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
              className={`flex items-center justify-between gap-2.5 border border-b-0 px-3.5 py-1.5 text-[12px] select-none ${
                hasStatusCap ? "rounded-none" : "rounded-t-[11px]"
              }`}
              style={{
                background:
                  resolvedTheme === "dark"
                    ? "rgba(108, 142, 232, 0.14)"
                    : "rgba(26, 115, 232, 0.065)",
                borderColor: "var(--border-strong)",
                backdropFilter: "blur(14px)",
              }}
            >
              <div className="flex min-w-0 items-center gap-2">
                <span
                  className="inline-flex shrink-0 items-center gap-1 font-semibold"
                  style={{ color: "var(--accent-ink)" }}
                >
                  <Target className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  <span>Goal:</span>
                </span>
                <span
                  data-active-goal-text="true"
                  className="truncate font-medium"
                  title={session.activeGoal?.text}
                  style={{ color: "var(--text-primary)" }}
                >
                  {session.activeGoal?.text}
                </span>
              </div>
              {onClearActiveGoal && (
                <button
                  type="button"
                  data-clear-goal-btn="true"
                  title={lang === "zh-CN" ? "结束当前 Goal 模式" : "Clear active Goal"}
                  aria-label={lang === "zh-CN" ? "结束当前 Goal 模式" : "Clear active Goal"}
                  onClick={onClearActiveGoal}
                  className="calm-ctl flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded opacity-70 transition-opacity hover:opacity-100"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-3 w-3" />
                </button>
              )}
            </motion.div>
          )}
        </AnimatePresence>

        <AnimatePresence initial={false}>
          {hasQueueCap && (
            <motion.div
              data-queue-stack="true"
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: 4 }}
              transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
              className={`border border-b-0 text-[12px] select-none ${
                hasStatusCap || hasGoalCap ? "rounded-none" : "rounded-t-[11px]"
              }`}
              style={{
                background:
                  resolvedTheme === "dark"
                    ? "rgba(32, 34, 41, 0.88)"
                    : "rgba(248, 250, 252, 0.90)",
                borderColor: "var(--border-strong)",
                backdropFilter: "blur(14px)",
              }}
            >
              <div
                className="flex items-center justify-between border-b px-3.5 py-1 text-[11px]"
                style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
              >
                <span className="inline-flex items-center gap-1.5 font-semibold" style={{ color: "var(--accent-ink)" }}>
                  <ListOrdered className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  <span>
                    {lang === "zh-CN"
                      ? `排队消息 · ${queuedList.length}`
                      : `Queued · ${queuedList.length}`}
                  </span>
                </span>
                <span className="text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "当前回合完成后自动按序发送" : "Auto-dispatches in order after current turn"}
                </span>
              </div>
              <div className="max-h-[126px] divide-y overflow-y-auto" style={{ borderColor: "var(--border)" }}>
                {queuedList.map((qm, qIdx) => (
                  <div
                    key={qm.id}
                    data-queued-item="true"
                    className="flex items-center justify-between gap-2 px-3.5 py-1.5"
                    style={{ borderColor: "var(--border)" }}
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <span
                        className="font-code inline-flex h-[18px] min-w-[20px] shrink-0 items-center justify-center rounded px-1 text-[10px] font-semibold"
                        style={{
                          background: "var(--accent-tint)",
                          color: "var(--accent-ink)",
                        }}
                      >
                        #{qIdx + 1}
                      </span>
                      <span
                        className="truncate text-[12px]"
                        title={qm.text}
                        style={{ color: "var(--text-primary)" }}
                      >
                        {qm.text}
                      </span>
                      {(qm.attachments?.length ?? 0) > 0 && (
                        <span
                          className="font-code shrink-0 rounded px-1 py-0.5 text-[10px]"
                          style={{ background: "var(--bg-card)", color: "var(--text-faint)" }}
                        >
                          +{qm.attachments?.length}
                        </span>
                      )}
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      {onSendQueuedNow && (
                        <button
                          type="button"
                          data-queue-steer-now={qm.id}
                          title={lang === "zh-CN" ? "立即引导发送" : "Steer & send now"}
                          onClick={() => onSendQueuedNow(qm.id)}
                          className="calm-ctl flex h-5 w-5 cursor-pointer items-center justify-center rounded opacity-75 transition-opacity hover:opacity-100"
                          style={{ color: "var(--accent-ink)" }}
                        >
                          <CornerUpRight className="h-3 w-3" />
                        </button>
                      )}
                      {onRemoveQueuedMessage && (
                        <button
                          type="button"
                          data-queue-remove={qm.id}
                          title={lang === "zh-CN" ? "移出队列" : "Remove from queue"}
                          onClick={() => onRemoveQueuedMessage(qm.id)}
                          className="calm-ctl flex h-5 w-5 cursor-pointer items-center justify-center rounded opacity-70 transition-opacity hover:opacity-100"
                          style={{ color: "var(--text-secondary)" }}
                        >
                          <X className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            </motion.div>
          )}
        </AnimatePresence>

        <div
          className={`flex flex-col gap-2 border px-3.5 pt-2.5 pb-2 ${
            hasTopCap ? "rounded-b-[11px] rounded-t-none" : "rounded-[11px]"
          }`}
          style={{
            background: "var(--bg-card)",
            borderColor: "var(--border-strong)",
            boxShadow: "var(--shadow-float)",
          }}
        >
          {/* Pending Ask / Quote Context Tag Pills & Uploaded Attachments */}
          {(pendingContextChips.length > 0 || attachments.length > 0) && (
            <div className="flex flex-wrap items-center gap-1.5 select-none">
              {pendingContextChips.map((chip) => (
                <span
                  key={chip.id}
                  data-context-chip="true"
                  data-chip-kind={chip.kind}
                  title={`${chip.filePath}#${formatChipRange(chip)}${chip.snippet ? `\n\n${chip.snippet.slice(0, 260)}` : ""}`}
                  className="font-code inline-flex items-center gap-1.5 rounded-[7px] border px-2 py-0.5 text-[11px] transition-colors"
                  style={{
                    background: chip.kind === "ask" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                    borderColor: chip.kind === "ask" ? "var(--border-active)" : "var(--border-strong)",
                    color: chip.kind === "ask" ? "var(--accent-ink)" : "var(--text-primary)",
                  }}
                >
                  {chip.kind === "ask" ? (
                    <Sparkles className="h-3 w-3 shrink-0" style={{ color: "var(--accent)" }} />
                  ) : (
                    <FileCode2 className="h-3 w-3 shrink-0" style={{ color: "var(--accent)" }} />
                  )}
                  <span className="max-w-[168px] truncate font-medium">{chip.fileName}</span>
                  {formatChipRange(chip) && (
                    <span style={{ color: "var(--text-faint)" }}>#{formatChipRange(chip)}</span>
                  )}
                  <button
                    type="button"
                    aria-label={lang === "zh-CN" ? "移除引用标签" : "Remove context tag"}
                    onClick={() => onRemoveContextChip?.(chip.id)}
                    className="ml-0.5 flex h-4 w-4 cursor-pointer items-center justify-center rounded opacity-70 transition-opacity hover:opacity-100"
                    style={{ color: "var(--text-secondary)" }}
                  >
                    <X className="h-3 w-3" />
                  </button>
                </span>
              ))}
              {attachments.map((att, idx) => (
                <span
                  key={`${att.name}-${idx}`}
                  className="font-code inline-flex items-center gap-1.5 rounded-[7px] border px-2 py-0.5 text-[11px]"
                  style={{
                    background: "var(--accent-tint)",
                    borderColor: "var(--border-active)",
                    color: "var(--text-primary)",
                  }}
                >
                  <Paperclip className="h-3 w-3" style={{ color: "var(--accent)" }} />
                  <span className="max-w-[140px] truncate">{att.name}</span>
                  <span style={{ color: "var(--text-faint)" }}>{att.sizeLabel}</span>
                  <button
                    type="button"
                    onClick={() => setAttachments((prev) => prev.filter((_, i) => i !== idx))}
                    className="cursor-pointer opacity-70 hover:opacity-100"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </span>
              ))}
            </div>
          )}

          <textarea
            ref={textareaRef}
            rows={compact ? 2 : 1}
            spellCheck={false}
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              setSlashIndex(0);
            }}
            onKeyDown={(e) => {
              if (showSlashPopup) {
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setSlashIndex((i) => (i + 1) % filteredSlash.length);
                  return;
                }
                if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setSlashIndex((i) => (i - 1 + filteredSlash.length) % filteredSlash.length);
                  return;
                }
                if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
                  e.preventDefault();
                  const picked = filteredSlash[slashIndex % filteredSlash.length];
                  if (picked) runSlashCommand(picked.name);
                  return;
                }
              }
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                if (isTurnBusy) {
                  // When Stop is active and input is empty -> Enter is intentionally unbound (#4)
                  if (!hasDraft) return;
                  // When Stop is active and user typed follow-up text -> execute Settings default followUpMode (#5)
                  submitFollowUp(followUpMode);
                  return;
                }
                submit();
              }
            }}
            placeholder={`${
              lang === "zh-CN"
                ? `向 ${mainAgentName} 提问，或 @ 指定团队成员...`
                : `Ask ${mainAgentName} or @mention a teammate...`
            } (${lang === "zh-CN" ? "键入 / 查看命令" : "Type / for commands"})`}
            className="w-full resize-none bg-transparent text-[13.5px] leading-relaxed outline-none"
            style={{ color: "var(--text-primary)" }}
          />

          {/* Row 1: Single-row flex-nowrap toolbar — left controls strip fades cleanly when narrow; Send/Stop stays flush right */}
          {(() => {
            const stripMask =
              stripFade.left && stripFade.right
                ? "linear-gradient(to right, transparent 0px, black 16px, black calc(100% - 28px), transparent 100%)"
                : stripFade.right
                  ? "linear-gradient(to right, black 0%, black calc(100% - 28px), transparent 100%)"
                  : stripFade.left
                    ? "linear-gradient(to right, transparent 0px, black 16px, black 100%)"
                    : undefined;
            const showProjectPicker = Boolean(onChangeProject && session.messages.length === 0);
            return (
          <div className="flex flex-nowrap items-center justify-between gap-2 select-none">
            <div
              ref={leftStripRef}
              data-composer-left-strip="true"
              onScroll={updateStripFade}
              onWheel={(e) => {
                const el = leftStripRef.current;
                if (!el || el.scrollWidth <= el.clientWidth) return;
                if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
                  el.scrollLeft += e.deltaY;
                  updateStripFade();
                }
              }}
              className="composer-strip-scroll flex min-w-0 flex-1 flex-nowrap items-center gap-1.5 overflow-x-auto overflow-y-hidden"
              style={
                stripMask
                  ? { maskImage: stripMask, WebkitMaskImage: stripMask }
                  : undefined
              }
            >
              {/* + Attach button immediately to the LEFT of the Model dropdown */}
              <button
                type="button"
                title={lang === "zh-CN" ? "添加附件" : "Attach file"}
                aria-label={lang === "zh-CN" ? "添加附件" : "Attach file"}
                onClick={() => uploadRef.current?.click()}
                className="calm-ctl flex h-[28px] w-[28px] shrink-0 cursor-pointer items-center justify-center rounded-md border"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border)",
                  color: "var(--text-body)",
                }}
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
              <input
                ref={uploadRef}
                type="file"
                multiple
                className="hidden"
                onChange={(e) => {
                  handleAttachFiles(e.target.files);
                  e.target.value = "";
                }}
              />

              {/* Real interactive Model Dropdown Trigger */}
              <button
                type="button"
                data-composer-model-btn="true"
                aria-expanded={openMenu === "model"}
                title={
                  selectedModelUnavailable
                    ? composerStatusCap?.message || singleModelAvail.reason
                    : isFusionSelected && fusionReadiness.hasFailover
                      ? fusionReadiness.failoverNotes.join("；")
                      : undefined
                }
                onClick={(e) => toggleComposerMenu("model", e.currentTarget, 238)}
                className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-md border px-2 py-1 text-[11.5px] font-medium whitespace-nowrap select-none"
                style={{
                  background: openMenu === "model"
                    ? "var(--accent-tint)"
                    : selectedModelUnavailable
                      ? "var(--status-err-bg)"
                      : "var(--bg-card-soft)",
                  borderColor: openMenu === "model"
                    ? "var(--border-active)"
                    : selectedModelUnavailable
                      ? "rgba(209, 59, 75, 0.42)"
                      : "var(--border)",
                  color: openMenu === "model"
                    ? "var(--accent-ink)"
                    : selectedModelUnavailable
                      ? "var(--status-err)"
                      : "var(--text-body)",
                }}
              >
                <span style={{ color: selectedModelUnavailable ? "var(--status-err)" : "var(--accent)" }}>✦</span>
                <span>{activeModelDisplay}</span>
                {activeModelCollisionTag && (
                  <span
                    data-composer-model-backend="true"
                    className="text-[10.5px] font-normal"
                    style={{ color: selectedModelUnavailable ? "var(--status-err)" : "var(--text-faint)" }}
                  >
                    · {activeModelCollisionTag}
                  </span>
                )}
                {selectedModelUnavailable && (
                  <AlertCircle
                    data-model-unavailable-icon="true"
                    className="h-3.5 w-3.5 shrink-0"
                    style={{ color: "var(--status-err)" }}
                  />
                )}
                {!selectedModelUnavailable && isFusionSelected && fusionReadiness.hasFailover && (
                  <span
                    aria-hidden="true"
                    className="h-1.5 w-1.5 shrink-0 rounded-full"
                    style={{ background: "#f59e0b" }}
                  />
                )}
                <ChevronDown className="h-3 w-3 shrink-0 opacity-70" />
              </button>

              {/* Real interactive Effort Dropdown Trigger (dynamic per active model, hidden when Fusion is selected) */}
              {session.model && session.model !== "Fusion" && activeModelEfforts.length > 0 && (
                <button
                  type="button"
                  aria-expanded={openMenu === "effort"}
                  onClick={(e) => toggleComposerMenu("effort", e.currentTarget, 164)}
                  className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11.5px] font-medium whitespace-nowrap select-none"
                  style={{
                    background: openMenu === "effort" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                    borderColor: openMenu === "effort" ? "var(--border-active)" : "var(--border)",
                    color: openMenu === "effort" ? "var(--accent-ink)" : "var(--text-body)",
                  }}
                >
                  <span>{formatEffortLabel(activeEffortKey, lang)}</span>
                  <ChevronDown className="h-3 w-3 shrink-0 opacity-70" />
                </button>
              )}

              {/* Permission Mode Selector Trigger (Mapped to Ask / Auto / Full) */}
              <button
                type="button"
                data-composer-permission-btn="true"
                aria-expanded={openMenu === "permission"}
                onClick={(e) => toggleComposerMenu("permission", e.currentTarget, 212)}
                className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11.5px] font-medium whitespace-nowrap select-none"
                style={{
                  background: openMenu === "permission" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                  borderColor: openMenu === "permission" ? "var(--border-active)" : "var(--border)",
                  color:
                    activePermission.id === "full-access"
                      ? "#D97706"
                      : openMenu === "permission"
                        ? "var(--accent-ink)"
                        : "var(--text-body)",
                }}
              >
                <Shield className="h-3 w-3 shrink-0 opacity-80" />
                <span>{lang === "zh-CN" ? activePermission.zhLabel : activePermission.label}</span>
                <ChevronDown className="h-3 w-3 shrink-0 opacity-70" />
              </button>

              {/* Project Association Selector — ONLY shown on brand-new blank conversations (#1) */}
              {showProjectPicker && (
                <button
                  type="button"
                  data-composer-project-btn="true"
                  aria-expanded={openMenu === "project"}
                  onClick={(e) => toggleComposerMenu("project", e.currentTarget, 224)}
                  className="calm-ctl inline-flex max-w-[160px] shrink-0 cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11.5px] font-medium whitespace-nowrap select-none"
                  style={{
                    background: openMenu === "project" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                    borderColor: openMenu === "project" ? "var(--border-active)" : "var(--border)",
                    color: openMenu === "project"
                      ? "var(--accent-ink)"
                      : session.project
                        ? "var(--text-body)"
                        : "var(--text-faint)",
                  }}
                >
                  <Folder className="h-3 w-3 shrink-0 opacity-80" />
                  <span className="truncate">
                    {session.project || (lang === "zh-CN" ? "未关联项目" : "No Project")}
                  </span>
                  <ChevronDown className="h-3 w-3 shrink-0 opacity-70" />
                </button>
              )}

              {/* @Team Dropdown Trigger — ALWAYS uses @ icon (#2) */}
              <button
                type="button"
                data-composer-team-btn="true"
                aria-expanded={openMenu === "team"}
                onClick={(e) => toggleComposerMenu("team", e.currentTarget, 240)}
                className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11.5px] font-medium whitespace-nowrap select-none"
                style={{
                  background: openMenu === "team" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                  borderColor: openMenu === "team" ? "var(--border-active)" : "var(--border)",
                  color: openMenu === "team" ? "var(--accent-ink)" : "var(--text-body)",
                }}
              >
                <AtSign className="h-3 w-3 shrink-0" />
                <span>Team</span>
              </button>
            </div>

            <div className="flex shrink-0 items-center gap-1.5">
              {isTurnBusy ? (
                <>
                  <AnimatePresence initial={false}>
                    {hasDraft && (
                      <motion.div
                        key="followup-actions"
                        initial={{ opacity: 0, x: 6, scale: 0.96 }}
                        animate={{ opacity: 1, x: 0, scale: 1 }}
                        exit={{ opacity: 0, x: 6, scale: 0.96 }}
                        transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
                        className="flex items-center gap-1.5"
                      >
                        <button
                          type="button"
                          data-composer-queue-btn="true"
                          data-is-default={followUpMode === "queue" ? "true" : "false"}
                          disabled={sendBlocked}
                          title={
                            sendBlocked
                              ? composerStatusCap?.message || singleModelAvail.reason
                              : lang === "zh-CN"
                                ? `加入发送队列${followUpMode === "queue" ? "（默认 · Enter）" : ""}`
                                : `Queue follow-up${followUpMode === "queue" ? " (Default · Enter)" : ""}`
                          }
                          onClick={() => submitFollowUp("queue")}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[12px] font-medium transition-colors select-none disabled:cursor-not-allowed disabled:opacity-45"
                          style={{
                            background:
                              followUpMode === "queue" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                            borderColor:
                              followUpMode === "queue" ? "var(--border-active)" : "var(--border-strong)",
                            color:
                              followUpMode === "queue" ? "var(--accent-ink)" : "var(--text-primary)",
                            fontWeight: followUpMode === "queue" ? 600 : 500,
                          }}
                        >
                          <ListPlus className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "队列" : "Queue"}</span>
                          {followUpMode === "queue" && <CornerDownLeft className="h-3 w-3 opacity-80" />}
                        </button>
                        <button
                          type="button"
                          data-composer-steer-btn="true"
                          data-is-default={followUpMode === "steer" ? "true" : "false"}
                          disabled={sendBlocked}
                          title={
                            sendBlocked
                              ? composerStatusCap?.message || singleModelAvail.reason
                              : lang === "zh-CN"
                                ? `立即引导纠偏${followUpMode === "steer" ? "（默认 · Enter）" : ""}`
                                : `Steer immediately${followUpMode === "steer" ? " (Default · Enter)" : ""}`
                          }
                          onClick={() => submitFollowUp("steer")}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[12px] font-medium transition-colors select-none disabled:cursor-not-allowed disabled:opacity-45"
                          style={{
                            background:
                              followUpMode === "steer" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                            borderColor:
                              followUpMode === "steer" ? "var(--border-active)" : "var(--border-strong)",
                            color:
                              followUpMode === "steer" ? "var(--accent-ink)" : "var(--text-primary)",
                            fontWeight: followUpMode === "steer" ? 600 : 500,
                          }}
                        >
                          <CornerUpRight className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "引导" : "Steer"}</span>
                          {followUpMode === "steer" && <CornerDownLeft className="h-3 w-3 opacity-80" />}
                        </button>
                      </motion.div>
                    )}
                  </AnimatePresence>

                  <button
                    type="button"
                    data-composer-stop-btn="true"
                    title={lang === "zh-CN" ? "停止当前生成" : "Stop current turn"}
                    onClick={() => onStopTurn?.()}
                    className="inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] px-3 py-1.5 text-[12px] font-semibold text-white transition-opacity select-none hover:opacity-90"
                    style={{
                      background: "var(--status-err)",
                    }}
                  >
                    <Square className="h-3 w-3 fill-current" />
                    <span>{lang === "zh-CN" ? "停止" : "Stop"}</span>
                  </button>
                </>
              ) : (
                <button
                  type="button"
                  data-composer-send-btn="true"
                  disabled={sendBlocked}
                  title={
                    sendBlocked
                      ? composerStatusCap?.message || singleModelAvail.reason
                      : undefined
                  }
                  onClick={submit}
                  className="inline-flex items-center gap-1.5 rounded-[7px] px-3 py-1.5 text-[12px] font-semibold transition-opacity select-none disabled:cursor-not-allowed disabled:opacity-45"
                  style={{
                    background: sendBlocked ? "var(--text-faint)" : "var(--accent)",
                    color: sendBlocked ? "var(--bg-card)" : "var(--accent-text)",
                    cursor: sendBlocked ? "not-allowed" : "pointer",
                  }}
                >
                  <span>{t(lang, "chat.send")}</span>
                  <CornerDownLeft className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
          </div>
            );
          })()}

          {/* Row 2: Unabbreviated Context Ring Popover, Cumulative Token Pie Chart & Output Speed */}
          <TelemetryBar
            lang={lang}
            session={session}
            providers={providers}
            compactAt={compactAt}
            compactAuto={compactAuto}
            compact={compact}
          />
        </div>
      </div>

      {/* Portaled Composer Toolbar Dropdown Menus — unclipped by single-row overflow fade strip */}
      {openMenu &&
        menuAnchor &&
        createPortal(
          <div
            ref={portalMenuRef}
            data-composer-portal-menu={openMenu}
            className="fixed z-[150] select-none"
            style={{ left: menuAnchor.left, bottom: menuAnchor.bottom }}
          >
            {openMenu === "model" && (
              <div
                className="w-[238px] rounded-[10px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold tracking-[0.04em] uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "编排模式与模型" : "Orchestration & Models"}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onChangeModel("Fusion");
                    closeComposerMenu();
                  }}
                  title={
                    liveBackend && !fusionReadiness.ready
                      ? fusionReadiness.blockReason
                      : fusionReadiness.hasFailover
                        ? fusionReadiness.failoverNotes.join("；")
                        : undefined
                  }
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[7px] px-2 py-1.5 text-left"
                  style={{
                    background: session.model === "Fusion" ? "var(--accent-tint)" : "transparent",
                  }}
                >
                  <div className="min-w-0">
                    <div
                      className="flex items-center gap-1.5 text-[12px] font-semibold"
                      style={{
                        color:
                          liveBackend && !fusionReadiness.ready
                            ? "var(--status-err)"
                            : session.model === "Fusion"
                              ? "var(--accent-ink)"
                              : "var(--text-primary)",
                      }}
                    >
                      <Sparkles
                        className="h-3 w-3 shrink-0"
                        style={{
                          color:
                            liveBackend && !fusionReadiness.ready
                              ? "var(--status-err)"
                              : "var(--accent)",
                        }}
                      />
                      <span>Fusion</span>
                      {liveBackend && !fusionReadiness.ready && (
                        <AlertCircle
                          className="h-3.5 w-3.5 shrink-0"
                          style={{ color: "var(--status-err)" }}
                        />
                      )}
                    </div>
                    <div
                      className="truncate text-[10.5px]"
                      style={{
                        color:
                          liveBackend && !fusionReadiness.ready
                            ? "var(--status-err)"
                            : liveBackend && fusionReadiness.hasFailover
                              ? resolvedTheme === "dark"
                                ? "#fbbf24"
                                : "#b45309"
                              : "var(--text-faint)",
                      }}
                    >
                      {liveBackend && !fusionReadiness.ready
                        ? lang === "zh-CN"
                          ? "同级无可用候选，已拦截发送"
                          : "Blocked — no same-tier fallback"
                        : liveBackend && fusionReadiness.hasFailover
                          ? lang === "zh-CN"
                            ? "已启用同级候选自动容灾"
                            : "Same-tier auto-failover active"
                          : lang === "zh-CN"
                            ? "L1/L2/L3 多模型智能编排"
                            : "L1/L2/L3 Multi-Model Orchestrator"}
                    </div>
                  </div>
                  {session.model === "Fusion" && (
                    <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  )}
                </button>
                <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                <div className="max-h-[260px] space-y-2 overflow-y-auto pr-0.5">
                  {backendGroups.length === 0 ? (
                    <div className="px-2 py-3 text-center text-[11.5px]" style={{ color: "var(--text-faint)" }}>
                      {lang === "zh-CN"
                        ? "尚未连接可用模型，请点击下方配置账号与模型。"
                        : "No connected models yet. Configure one below."}
                    </div>
                  ) : (
                    backendGroups.map((grp) => (
                      <div key={grp.backendName}>
                        <div
                          className="flex items-center justify-between gap-1.5 px-2 py-0.5 text-[10px] font-semibold tracking-[0.04em] uppercase"
                          title={grp.unavailable ? grp.unavailableReason : undefined}
                          style={{
                            color: grp.unavailable ? "var(--status-err)" : "var(--text-faint)",
                          }}
                        >
                          <span className="flex min-w-0 items-center gap-1">
                            <span className="truncate">{grp.backendName}</span>
                            {grp.unavailable && grp.unavailableLabel && (
                              <span className="shrink-0 text-[9.5px] font-semibold normal-case">
                                · {grp.unavailableLabel}
                              </span>
                            )}
                          </span>
                          {grp.badge && <span className="font-code shrink-0 opacity-80">{grp.badge}</span>}
                        </div>
                        <div className="space-y-0.5">
                          {grp.models.map((item) => {
                            const active =
                              Boolean(session.model) &&
                              session.model !== "Fusion" &&
                              modelMatchesKey(item, session.model);
                            return (
                              <button
                                key={`${grp.backendName}:${item.id}`}
                                type="button"
                                title={grp.unavailable ? grp.unavailableReason : undefined}
                                onClick={() => {
                                  onChangeModel(item.id);
                                  closeComposerMenu();
                                }}
                                className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[7px] px-2 py-1.5 text-left"
                                style={{
                                  background: active
                                    ? grp.unavailable
                                      ? "var(--status-err-bg)"
                                      : "var(--accent-tint)"
                                    : "transparent",
                                  opacity: grp.unavailable ? 0.86 : 1,
                                }}
                              >
                                <span className="flex min-w-0 items-center gap-1.5">
                                  <span
                                    className="truncate text-[12px] font-medium"
                                    style={{
                                      color: grp.unavailable
                                        ? "var(--text-secondary)"
                                        : active
                                          ? "var(--accent-ink)"
                                          : "var(--text-primary)",
                                    }}
                                  >
                                    {item.label}
                                  </span>
                                  {grp.unavailable && (
                                    <AlertCircle
                                      className="h-3.5 w-3.5 shrink-0"
                                      style={{ color: "var(--status-err)" }}
                                    />
                                  )}
                                </span>
                                <span className="flex shrink-0 items-center gap-1.5">
                                  {item.meta && (
                                    <span className="font-code text-[10px]" style={{ color: "var(--text-faint)" }}>
                                      {item.meta}
                                    </span>
                                  )}
                                  {active && (
                                    <Check
                                      className="h-3.5 w-3.5 shrink-0"
                                      style={{
                                        color: grp.unavailable
                                          ? "var(--status-err)"
                                          : "var(--accent)",
                                      }}
                                    />
                                  )}
                                </span>
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    ))
                  )}
                </div>
                {onOpenProviderSettings && (
                  <button
                    type="button"
                    onClick={() => {
                      closeComposerMenu();
                      onOpenProviderSettings();
                    }}
                    className="calm-ctl mt-1 flex w-full cursor-pointer items-center justify-between border-t px-2 pt-1.5 pb-1 text-[11px] font-medium"
                    style={{ borderColor: "var(--border)", color: "var(--accent-ink)" }}
                  >
                    <span>{lang === "zh-CN" ? "管理账号与模型..." : "Manage Accounts & Models..."}</span>
                    <ChevronRight className="h-3 w-3" />
                  </button>
                )}
              </div>
            )}

            {openMenu === "effort" && (
              <div
                className="w-[164px] rounded-[9px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "推理档位" : "Reasoning"}
                </div>
                {activeModelEfforts.map((ef) => {
                  const active = ef === activeEffortKey;
                  return (
                    <button
                      key={ef}
                      type="button"
                      onClick={() => {
                        onChangeEffort(ef);
                        closeComposerMenu();
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2 py-1.5 text-[12px]"
                      style={{
                        background: active ? "var(--accent-tint)" : "transparent",
                        color: active ? "var(--accent-ink)" : "var(--text-primary)",
                        fontWeight: active ? 600 : 400,
                      }}
                    >
                      <span>{formatEffortLabel(ef, lang)}</span>
                      {active && <Check className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />}
                    </button>
                  );
                })}
              </div>
            )}

            {openMenu === "permission" && (
              <div
                className="w-[212px] rounded-[9px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "执行权限策略" : "Execution Permission"}
                </div>
                {PERMISSION_OPTIONS.map((perm) => {
                  const active = perm.id === activePermission.id;
                  return (
                    <button
                      key={perm.id}
                      type="button"
                      onClick={() => {
                        onChangePermission?.(perm.id);
                        closeComposerMenu();
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[6px] px-2 py-1.5 text-left"
                      style={{
                        background: active ? "var(--accent-tint)" : "transparent",
                      }}
                    >
                      <div className="min-w-0">
                        <div
                          className="text-[12px]"
                          style={{
                            color: active ? "var(--accent-ink)" : "var(--text-primary)",
                            fontWeight: active ? 600 : 500,
                          }}
                        >
                          {lang === "zh-CN" ? perm.zhLabel : perm.label}
                        </div>
                        <div className="truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                          {lang === "zh-CN" ? perm.zhDesc : perm.desc}
                        </div>
                      </div>
                      {active && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                    </button>
                  );
                })}
              </div>
            )}

            {openMenu === "project" && onChangeProject && (
              <div
                className="w-[224px] rounded-[9px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "关联项目" : "Project Association"}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onChangeProject("", "");
                    closeComposerMenu();
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2 py-1.5 text-left text-[12px]"
                  style={{
                    background: !session.project ? "var(--accent-tint)" : "transparent",
                    color: !session.project ? "var(--accent-ink)" : "var(--text-secondary)",
                    fontWeight: !session.project ? 600 : 400,
                  }}
                >
                  <span>{lang === "zh-CN" ? "不关联项目（通用会话）" : "No Project (General)"}</span>
                  {!session.project && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                </button>
                {projects.length > 0 && (
                  <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                )}
                <div className="max-h-48 space-y-0.5 overflow-y-auto">
                  {projects.map((p) => {
                    const active =
                      (session.projectId && session.projectId === p.id) ||
                      session.project === p.name;
                    return (
                      <button
                        key={p.id}
                        type="button"
                        onClick={() => {
                          onChangeProject(p.id, p.name);
                          closeComposerMenu();
                        }}
                        className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[6px] px-2 py-1.5 text-left text-[12px]"
                        style={{
                          background: active ? "var(--accent-tint)" : "transparent",
                          color: active ? "var(--accent-ink)" : "var(--text-primary)",
                          fontWeight: active ? 600 : 400,
                        }}
                      >
                        <span className="flex min-w-0 items-center gap-1.5">
                          <Folder className="h-3 w-3 shrink-0 opacity-75" />
                          <span className="truncate">{p.name}</span>
                        </span>
                        {active && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            {openMenu === "team" && (
              <div
                className="w-60 rounded-[10px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 flex items-center justify-between px-2 py-1 text-[11px] font-semibold" style={{ color: "var(--text-faint)" }}>
                  <span>@TEAM</span>
                  <button
                    type="button"
                    onClick={() => {
                      closeComposerMenu();
                      onOpenTeamPanel();
                    }}
                    className="cursor-pointer font-medium"
                    style={{ color: "var(--accent-ink)" }}
                  >
                    {lang === "zh-CN" ? "查看 Team →" : "Open Team →"}
                  </button>
                </div>
                {agents.map((ag) => (
                  <button
                    key={ag.id}
                    type="button"
                    onClick={() => {
                      const tag = `@${ag.name.replace(/\s+/g, "")} `;
                      setDraft((d) => `${d}${d && !d.endsWith(" ") ? " " : ""}${tag}`);
                      closeComposerMenu();
                    }}
                    className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-md px-2 py-1.5 text-left text-[12px]"
                  >
                    <span className="font-medium" style={{ color: "var(--text-primary)" }}>
                      @{ag.name.replace(/\s+/g, "")}
                    </span>
                    <span className="text-[11px]" style={{ color: "var(--text-faint)" }}>
                      {ag.group === "main" ? "Main" : ag.group}
                    </span>
                  </button>
                ))}
              </div>
            )}
          </div>,
          document.body,
        )}

      {/* Custom Chat Message Right-Click Context Menu (#7: Copy / Quote / Ask, zero browser menu) */}
      {chatCtxMenu &&
        createPortal(
          <div
            ref={chatCtxMenuRef}
            data-chat-context-menu="true"
            onContextMenu={(e) => e.preventDefault()}
            className="fixed z-[165] w-[224px] rounded-[9px] border p-1 text-[12px] select-none"
            style={{
              left: chatCtxMenu.x,
              top: chatCtxMenu.y,
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(18px)",
            }}
          >
            <button
              type="button"
              data-chat-ctx-ask="true"
              onClick={() => attachChatContextChip("ask")}
              className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left font-medium"
              style={{ color: "var(--accent-ink)", background: "var(--accent-tint)" }}
            >
              <Sparkles className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
              <span className="truncate">
                {chatCtxMenu.selectedText
                  ? lang === "zh-CN"
                    ? `向 ${mainAgentName} 追问选中内容`
                    : `Ask ${mainAgentName} about selection`
                  : lang === "zh-CN"
                    ? `向 ${mainAgentName} 追问此消息`
                    : `Ask ${mainAgentName} about message`}
              </span>
            </button>

            <button
              type="button"
              data-chat-ctx-quote="true"
              onClick={() => attachChatContextChip("quote")}
              className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-primary)" }}
            >
              <Quote className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
              <span className="truncate">
                {chatCtxMenu.selectedText
                  ? lang === "zh-CN"
                    ? "引用选中内容"
                    : "Quote Selection"
                  : lang === "zh-CN"
                    ? "引用整条消息"
                    : "Quote Message"}
              </span>
            </button>

            <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />

            <button
              type="button"
              data-chat-ctx-copy="true"
              onClick={async () => {
                const toCopy = chatCtxMenu.selectedText || chatCtxMenu.messageText;
                if (toCopy) {
                  try {
                    await navigator.clipboard.writeText(toCopy);
                  } catch {
                    // Ignore restricted clipboard permissions.
                  }
                }
                setChatCtxMenu(null);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Copy className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>
                  {chatCtxMenu.selectedText
                    ? lang === "zh-CN"
                      ? "复制选中"
                      : "Copy Selection"
                    : lang === "zh-CN"
                      ? "复制消息"
                      : "Copy Message"}
                </span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+C
              </span>
            </button>

            <button
              type="button"
              data-chat-ctx-select-all="true"
              onClick={() => {
                const sel = window.getSelection();
                const el = document.elementFromPoint(chatCtxMenu.x, chatCtxMenu.y);
                const bubble = el?.closest("[data-chat-msg-bubble]");
                if (sel && bubble) {
                  const range = document.createRange();
                  range.selectNodeContents(bubble);
                  sel.removeAllRanges();
                  sel.addRange(range);
                }
                setChatCtxMenu(null);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <TextSelect className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "全选消息" : "Select Message"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+A
              </span>
            </button>
          </div>,
          document.body,
        )}
    </div>
  );
}
