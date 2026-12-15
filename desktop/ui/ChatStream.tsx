import { useEffect, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertTriangle,
  AtSign,
  Check,
  ChevronDown,
  ChevronRight,
  CornerDownLeft,
  HelpCircle,
  ListChecks,
  Paperclip,
  Plus,
  RotateCw,
  Shield,
  Sparkles,
  Users,
  X,
} from "lucide-react";
import type {
  AgentSeat,
  ChatMessage,
  LanguageCode,
  PermissionMode,
  ProviderSummary,
  SessionRecord,
} from "../bridge/types";
import { t } from "../bridge/locale";
import { formatCompactTokens } from "../bridge/format";
import { DiffCard } from "./CodeBlock";
import { TelemetryBar } from "./TelemetryBar";

interface ChatStreamProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  session: SessionRecord;
  agents: AgentSeat[];
  providers?: ProviderSummary[];
  hiddenModels?: string[];
  compactAt?: number;
  compactAuto?: boolean;
  compact?: boolean;
  composerSeed?: string;
  onClearComposerSeed?: () => void;
  onSendMessage: (text: string, attachments?: Array<{ name: string; sizeLabel: string }>) => void;
  onApproveDiff: (diffId: string) => void;
  onOpenFileReview: (path: string) => void;
  onOpenTeamPanel: () => void;
  onOpenPlanPanel?: () => void;
  onOpenProviderSettings?: () => void;
  onChangeModel: (model: string) => void;
  onChangeEffort: (effort: string) => void;
  onChangePermission?: (mode: PermissionMode) => void;
  onResolveSpecialCard?: (
    msgId: string,
    resolution: "approved" | "revised" | "retried",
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
const EFFORTS = ["Low", "Medium", "High"];
const PERMISSION_OPTIONS: Array<{
  id: PermissionMode;
  label: string;
  zhLabel: string;
  desc: string;
  zhDesc: string;
}> = [
  {
    id: "always-ask",
    label: "Always Ask",
    zhLabel: "始终询问",
    desc: "Approve writes & shell actions",
    zhDesc: "执行写入与终端命令前弹窗确认",
  },
  {
    id: "auto",
    label: "Auto",
    zhLabel: "工作区自动",
    desc: "Auto-approve safe workspace edits",
    zhDesc: "工作区内文件修改自动放行",
  },
  {
    id: "full-access",
    label: "Full Access",
    zhLabel: "完全权限",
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

function ThoughtPill({ summary, trace }: { summary: string; trace?: string[] }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="space-y-1.5">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="calm-ctl inline-flex cursor-pointer items-center gap-2 rounded-full border px-3 py-1 text-[12px]"
        style={{
          background: "var(--bg-card-soft)",
          borderColor: "var(--border)",
          color: "var(--text-secondary)",
        }}
      >
        <Sparkles className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
        <span className="satin-ink font-medium">{summary}</span>
        {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
      </button>

      <AnimatePresence initial={false}>
        {open && trace && trace.length > 0 && (
          <motion.div
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            transition={{ duration: 0.24, ease: [0.22, 1, 0.36, 1] }}
            className="overflow-hidden"
          >
            <div
              className="font-code space-y-1 rounded-lg border px-3 py-2 text-[11.5px] select-text"
              style={{
                background: "var(--bg-card-soft)",
                borderColor: "var(--border)",
                color: "var(--text-secondary)",
              }}
            >
              {trace.map((step, idx) => (
                <div key={idx} className="flex gap-2">
                  <span style={{ color: "var(--accent)" }}>{idx + 1}.</span>
                  <span>{step}</span>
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
  providers = [],
  hiddenModels = [],
  compactAt = 85,
  compactAuto = true,
  compact = false,
  composerSeed,
  onClearComposerSeed,
  onSendMessage,
  onApproveDiff,
  onOpenFileReview,
  onOpenTeamPanel,
  onOpenPlanPanel,
  onOpenProviderSettings,
  onChangeModel,
  onChangeEffort,
  onChangePermission,
  onResolveSpecialCard,
}: ChatStreamProps) {
  const [draft, setDraft] = useState("");
  const [askingDrafts, setAskingDrafts] = useState<
    Record<string, { optionId?: string; customText: string }>
  >({});
  const [attachments, setAttachments] = useState<Array<{ name: string; sizeLabel: string }>>([]);
  const [openMenu, setOpenMenu] = useState<"model" | "effort" | "permission" | "team" | null>(null);
  const [slashIndex, setSlashIndex] = useState(0);
  const [selectedChip, setSelectedChip] = useState<string>("core/capsule/shard.go");
  const [sweepingChip, setSweepingChip] = useState<string>("");
  const endRef = useRef<HTMLDivElement>(null);
  const uploadRef = useRef<HTMLInputElement>(null);
  const composerRef = useRef<HTMLDivElement>(null);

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

  useEffect(() => {
    if (!openMenu) return;
    const onDocDown = (e: MouseEvent) => {
      if (composerRef.current && !composerRef.current.contains(e.target as Node)) {
        setOpenMenu(null);
      }
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpenMenu(null);
    };
    document.addEventListener("mousedown", onDocDown);
    document.addEventListener("keydown", onEsc);
    return () => {
      document.removeEventListener("mousedown", onDocDown);
      document.removeEventListener("keydown", onEsc);
    };
  }, [openMenu]);

  useEffect(() => {
    if (composerSeed) {
      setDraft((prev) => (prev ? `${prev}\n${composerSeed}` : composerSeed));
      onClearComposerSeed?.();
    }
  }, [composerSeed, onClearComposerSeed]);

  useEffect(() => {
    endRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [session.messages.length]);

  const submit = () => {
    const clean = draft.trim();
    if (!clean && attachments.length === 0) return;
    onSendMessage(clean || `Review attached file(s): ${attachments.map((a) => a.name).join(", ")}`, attachments);
    setDraft("");
    setAttachments([]);
    setOpenMenu(null);
  };

  const handleAttachFiles = (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0) return;
    const next = Array.from(fileList).map((f) => ({
      name: f.name,
      sizeLabel: formatBytes(f.size),
    }));
    setAttachments((prev) => [...prev, ...next]);
  };

  const backendGroups: Array<{ backendName: string; badge?: string; models: Array<{ id: string; meta?: string }> }> =
    providers.length > 0
      ? providers
          .filter((p) => p.enabled)
          .map((p) => {
            const items = p.models
              .map((mc) => ({
                id: mc.label || mc.id,
                meta: mc.contextWindow ? `${Math.round(mc.contextWindow / 1000)}K` : mc.note,
              }))
              .filter((m) => m.id === session.model || !hiddenModels.includes(m.id));
            return {
              backendName: p.name,
              badge: p.kind.toUpperCase(),
              models: items,
            };
          })
          .filter((g) => g.models.length > 0)
      : [
          {
            backendName: "Backends",
            models: MODEL_CATALOG.filter(
              (m) => m.id === session.model || !hiddenModels.includes(m.id),
            ).map((m) => ({ id: m.id, meta: m.provider })),
          },
        ];

  const activePermission =
    PERMISSION_OPTIONS.find((p) => p.id === (session.permissionMode ?? "auto")) ?? PERMISSION_OPTIONS[1];

  const padX = compact ? "px-4" : "px-8";

  return (
    <div
      className="flex h-full min-h-0 min-w-0 flex-1 flex-col"
      style={{
        background: "var(--bg-main)",
        backdropFilter: "blur(20px) saturate(130%)",
      }}
    >
      {/* Conversation messages (Left Agent / Right User) */}
      <div className={`min-h-0 flex-1 space-y-5 overflow-y-auto pt-5 pb-3 ${padX}`}>
        {session.messages.map((msg: ChatMessage) =>
          msg.role === "user" ? (
            <motion.div
              key={msg.id}
              initial={{ opacity: 0, y: 6, filter: "blur(3px)" }}
              animate={{ opacity: 1, y: 0, filter: "blur(0px)" }}
              transition={{ duration: 0.24, ease: [0.22, 1, 0.36, 1] }}
              className="flex flex-col items-end gap-1.5"
            >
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
                className="max-w-[78%] rounded-[12px] rounded-br-[4px] border px-3.5 py-2.5 text-[13.5px] leading-[1.55] select-text"
                style={{
                  background: "var(--bg-user-pill)",
                  borderColor: "var(--border)",
                  color: "var(--text-primary)",
                }}
              >
                {msg.content}
              </div>
            </motion.div>
          ) : (
            <motion.div
              key={msg.id}
              initial={{ opacity: 0, y: 6, filter: "blur(4px)" }}
              animate={{ opacity: 1, y: 0, filter: "blur(0px)" }}
              transition={{ duration: 0.28, ease: [0.22, 1, 0.36, 1] }}
              className="flex items-start gap-3"
            >
              <img
                src={msg.avatarUrl || "./iris_closeup.png"}
                alt={msg.authorName}
                className="mt-0.5 h-[30px] w-[30px] shrink-0 rounded-full border object-cover object-[50%_15%]"
                style={{ borderColor: "var(--border-strong)" }}
              />

              <div className="min-w-0 flex-1 space-y-2.5">
                <div className="flex flex-wrap items-center gap-2 text-[12px] select-none">
                  <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                    {msg.authorName}
                  </span>
                  {msg.modelName && (
                    <span
                      className="font-code rounded-full border px-2 py-0.5 text-[11px]"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border)",
                        color: "var(--text-secondary)",
                      }}
                    >
                      {msg.modelName}
                    </span>
                  )}
                  <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                    {msg.timestamp}
                  </span>
                  {typeof msg.tokens === "number" && (
                    <span
                      className="font-code text-[11px]"
                      title={`${msg.tokens.toLocaleString()} Tokens`}
                      style={{ color: msg.streaming ? "var(--accent-ink)" : "var(--text-faint)" }}
                    >
                      {msg.streaming ? `${t(lang, "telemetry.streaming")} · ` : ""}
                      {formatCompactTokens(msg.tokens)} {t(lang, "telemetry.unit_tokens")}
                      {typeof msg.tps === "number" ? ` · ${msg.tps.toFixed(1)} TPS` : ""}
                    </span>
                  )}
                </div>

                {msg.thoughtSummary && (
                  <ThoughtPill summary={msg.thoughtSummary} trace={msg.thoughtTrace} />
                )}

                <div
                  className="text-[13.6px] leading-[1.64] select-text"
                  style={{ color: "var(--text-body)" }}
                >
                  {renderInlineMarkdown(msg.content)}
                  {msg.streaming && <span className="stream-cursor" />}
                </div>

                {msg.diff && !compact && (
                  <DiffCard
                    lang={lang}
                    resolvedTheme={resolvedTheme}
                    diff={msg.diff}
                    onApproveToggle={onApproveDiff}
                    onOpenReview={onOpenFileReview}
                  />
                )}

                {/* Special Transcript Cards: Asking / Plan Approval / Error (#37) */}
                {msg.specialCard && (
                  <div
                    className="rounded-[10px] border p-3.5"
                    style={{
                      background:
                        msg.specialCard.kind === "error"
                          ? "var(--status-err-bg)"
                          : msg.specialCard.kind === "approval"
                            ? "var(--accent-tint)"
                            : "var(--bg-card)",
                      borderColor:
                        msg.specialCard.kind === "error"
                          ? "rgba(209, 59, 75, 0.36)"
                          : msg.specialCard.kind === "approval"
                            ? "var(--border-active)"
                            : "var(--border-strong)",
                      boxShadow:
                        msg.specialCard.kind === "error"
                          ? "inset 3px 0 0 var(--status-err), var(--shadow-card)"
                          : msg.specialCard.kind === "approval"
                            ? "inset 3px 0 0 var(--accent), var(--shadow-card)"
                            : "inset 3px 0 0 #D97706, var(--shadow-card)",
                    }}
                  >
                    <div className="mb-1.5 flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        {msg.specialCard.kind === "error" ? (
                          <AlertTriangle className="h-4 w-4 shrink-0" style={{ color: "var(--status-err)" }} />
                        ) : msg.specialCard.kind === "approval" ? (
                          <ListChecks className="h-4 w-4 shrink-0" style={{ color: "var(--accent)" }} />
                        ) : (
                          <HelpCircle className="h-4 w-4 shrink-0" style={{ color: "#D97706" }} />
                        )}
                        <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          {msg.specialCard.title}
                        </span>
                      </div>
                      {msg.specialCard.code && (
                        <span
                          className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                          style={{ background: "rgba(209, 59, 75, 0.12)", color: "var(--status-err)" }}
                        >
                          {msg.specialCard.code}
                        </span>
                      )}
                    </div>

                    <div
                      className="mb-2.5 text-[12.5px] leading-relaxed whitespace-pre-line"
                      style={{ color: "var(--text-body)" }}
                    >
                      {msg.specialCard.body}
                    </div>

                    {msg.specialCard.kind === "asking" && (() => {
                      const draftState = askingDrafts[msg.id] ?? {
                        optionId: msg.specialCard?.selectedOptionId,
                        customText: "",
                      };
                      const resolved = msg.specialCard?.resolved === "approved";
                      const canConfirm = Boolean(draftState.optionId || draftState.customText.trim());
                      return (
                        <div className="space-y-2">
                          {msg.specialCard?.options && (
                            <div className="space-y-1.5">
                              {msg.specialCard.options.map((opt) => {
                                const picked = (draftState.optionId ?? msg.specialCard?.selectedOptionId) === opt.id;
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

                    {msg.specialCard.kind === "approval" && (
                      <div className="flex flex-wrap items-center gap-2 pt-0.5">
                        <button
                          type="button"
                          onClick={() => onResolveSpecialCard?.(msg.id, "approved")}
                          className="cursor-pointer rounded-[7px] px-3 py-1.5 text-[12px] font-semibold"
                          style={{
                            background: msg.specialCard.resolved === "approved" ? "var(--status-ok)" : "var(--accent)",
                            color: "#FFFFFF",
                          }}
                        >
                          {msg.specialCard.resolved === "approved"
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

                    {msg.specialCard.kind === "error" && (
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
                )}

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
        <div ref={endRef} />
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

        <div
          className="flex flex-col gap-2 rounded-[11px] border px-3.5 pt-2.5 pb-2"
          style={{
            background: "var(--bg-card)",
            borderColor: "var(--border-strong)",
            boxShadow: "var(--shadow-float)",
          }}
        >
          {/* Pending uploaded attachments */}
          {attachments.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 select-none">
              {attachments.map((att, idx) => (
                <span
                  key={`${att.name}-${idx}`}
                  className="font-code inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px]"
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
            rows={compact ? 2 : 1}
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
              if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                submit();
              }
            }}
            placeholder={`${t(lang, "chat.placeholder")} (${lang === "zh-CN" ? "键入 / 查看命令" : "Type / for commands"})`}
            className="w-full resize-none bg-transparent text-[13.5px] leading-relaxed outline-none"
            style={{ color: "var(--text-primary)" }}
          />

          {/* Row 1: [+ Attach] | [Model Dropdown] | [Effort Dropdown] | [@Team]  ...  [Send] */}
          <div className="flex flex-wrap items-center justify-between gap-2 select-none">
            <div className="flex flex-wrap items-center gap-1.5">
              {/* + Attach button immediately to the LEFT of the Model dropdown */}
              <button
                type="button"
                title={lang === "zh-CN" ? "添加附件" : "Attach file"}
                aria-label={lang === "zh-CN" ? "添加附件" : "Attach file"}
                onClick={() => uploadRef.current?.click()}
                className="calm-ctl flex h-[28px] w-[28px] cursor-pointer items-center justify-center rounded-md border"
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

              {/* Real interactive Model Dropdown */}
              <div className="relative">
                <button
                  type="button"
                  aria-expanded={openMenu === "model"}
                  onClick={() => setOpenMenu((m) => (m === "model" ? null : "model"))}
                  className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-1 text-[11.5px] font-medium select-none"
                  style={{
                    background: openMenu === "model" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                    borderColor: openMenu === "model" ? "var(--border-active)" : "var(--border)",
                    color: openMenu === "model" ? "var(--accent-ink)" : "var(--text-body)",
                  }}
                >
                  <span style={{ color: "var(--accent)" }}>✦</span>
                  <span>{session.model}</span>
                  <ChevronDown className="h-3 w-3 opacity-70" />
                </button>

                <AnimatePresence>
                  {openMenu === "model" && (
                    <motion.div
                      initial={{ opacity: 0, y: 6, scale: 0.98 }}
                      animate={{ opacity: 1, y: 0, scale: 1 }}
                      exit={{ opacity: 0, y: 6, scale: 0.98 }}
                      transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
                      className="absolute bottom-[calc(100%+6px)] left-0 z-40 w-[238px] rounded-[10px] border p-1.5 select-none"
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
                      {/* #3 Fusion Pinned at Top of Model Dropdown */}
                      <button
                        type="button"
                        onClick={() => {
                          onChangeModel("Fusion");
                          setOpenMenu(null);
                        }}
                        className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[7px] px-2 py-1.5 text-left"
                        style={{
                          background: session.model === "Fusion" ? "var(--accent-tint)" : "transparent",
                        }}
                      >
                        <div className="min-w-0">
                          <div
                            className="flex items-center gap-1.5 text-[12px] font-semibold"
                            style={{ color: session.model === "Fusion" ? "var(--accent-ink)" : "var(--text-primary)" }}
                          >
                            <Sparkles className="h-3 w-3 shrink-0" style={{ color: "var(--accent)" }} />
                            <span>Fusion</span>
                          </div>
                          <div className="truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                            {lang === "zh-CN" ? "L1/L2/L3 多模型智能编排" : "L1/L2/L3 Multi-Model Orchestrator"}
                          </div>
                        </div>
                        {session.model === "Fusion" && (
                          <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                        )}
                      </button>
                      <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                      <div className="max-h-[260px] space-y-2 overflow-y-auto pr-0.5">
                        {backendGroups.map((grp) => (
                          <div key={grp.backendName}>
                            <div
                              className="flex items-center justify-between px-2 py-0.5 text-[10px] font-semibold tracking-[0.04em] uppercase"
                              style={{ color: "var(--text-faint)" }}
                            >
                              <span className="truncate">{grp.backendName}</span>
                              {grp.badge && <span className="font-code opacity-80">{grp.badge}</span>}
                            </div>
                            <div className="space-y-0.5">
                              {grp.models.map((item) => {
                                const active = item.id === session.model;
                                return (
                                  <button
                                    key={`${grp.backendName}:${item.id}`}
                                    type="button"
                                    onClick={() => {
                                      onChangeModel(item.id);
                                      setOpenMenu(null);
                                    }}
                                    className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[7px] px-2 py-1.5 text-left"
                                    style={{
                                      background: active ? "var(--accent-tint)" : "transparent",
                                    }}
                                  >
                                    <span
                                      className="truncate text-[12px] font-medium"
                                      style={{ color: active ? "var(--accent-ink)" : "var(--text-primary)" }}
                                    >
                                      {item.id}
                                    </span>
                                    <span className="flex shrink-0 items-center gap-1.5">
                                      {item.meta && (
                                        <span className="font-code text-[10px]" style={{ color: "var(--text-faint)" }}>
                                          {item.meta}
                                        </span>
                                      )}
                                      {active && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                                    </span>
                                  </button>
                                );
                              })}
                            </div>
                          </div>
                        ))}
                      </div>
                      {onOpenProviderSettings && (
                        <button
                          type="button"
                          onClick={() => {
                            setOpenMenu(null);
                            onOpenProviderSettings();
                          }}
                          className="calm-ctl mt-1 flex w-full cursor-pointer items-center justify-between border-t px-2 pt-1.5 pb-1 text-[11px] font-medium"
                          style={{ borderColor: "var(--border)", color: "var(--accent-ink)" }}
                        >
                          <span>{lang === "zh-CN" ? "管理账号与模型..." : "Manage Accounts & Models..."}</span>
                          <ChevronRight className="h-3 w-3" />
                        </button>
                      )}
                    </motion.div>
                  )}
                </AnimatePresence>
              </div>

              {/* Real interactive Effort Dropdown (hidden when Fusion orchestrator is selected #5) */}
              {session.model !== "Fusion" && (
              <div className="relative">
                <button
                  type="button"
                  aria-expanded={openMenu === "effort"}
                  onClick={() => setOpenMenu((m) => (m === "effort" ? null : "effort"))}
                  className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11.5px] font-medium select-none"
                  style={{
                    background: openMenu === "effort" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                    borderColor: openMenu === "effort" ? "var(--border-active)" : "var(--border)",
                    color: openMenu === "effort" ? "var(--accent-ink)" : "var(--text-body)",
                  }}
                >
                  <span>{session.effort}</span>
                  <ChevronDown className="h-3 w-3 opacity-70" />
                </button>

                <AnimatePresence>
                  {openMenu === "effort" && (
                    <motion.div
                      initial={{ opacity: 0, y: 6, scale: 0.98 }}
                      animate={{ opacity: 1, y: 0, scale: 1 }}
                      exit={{ opacity: 0, y: 6, scale: 0.98 }}
                      transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
                      className="absolute bottom-[calc(100%+6px)] left-0 z-40 w-[148px] rounded-[9px] border p-1.5 select-none"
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
                      {EFFORTS.map((ef) => {
                        const active = ef === session.effort;
                        return (
                          <button
                            key={ef}
                            type="button"
                            onClick={() => {
                              onChangeEffort(ef);
                              setOpenMenu(null);
                            }}
                            className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2 py-1.5 text-[12px]"
                            style={{
                              background: active ? "var(--accent-tint)" : "transparent",
                              color: active ? "var(--accent-ink)" : "var(--text-primary)",
                              fontWeight: active ? 600 : 400,
                            }}
                          >
                            <span>{ef}</span>
                            {active && <Check className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />}
                          </button>
                        );
                      })}
                    </motion.div>
                  )}
                </AnimatePresence>
              </div>
              )}

              {/* Permission Mode Selector (#22 Always Ask / Auto / Full Access) */}
              <div className="relative">
                <button
                  type="button"
                  aria-expanded={openMenu === "permission"}
                  onClick={() => setOpenMenu((m) => (m === "permission" ? null : "permission"))}
                  className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11.5px] font-medium select-none"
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
                  <Shield className="h-3 w-3 opacity-80" />
                  <span>{lang === "zh-CN" ? activePermission.zhLabel : activePermission.label}</span>
                  <ChevronDown className="h-3 w-3 opacity-70" />
                </button>

                <AnimatePresence>
                  {openMenu === "permission" && (
                    <motion.div
                      initial={{ opacity: 0, y: 6, scale: 0.98 }}
                      animate={{ opacity: 1, y: 0, scale: 1 }}
                      exit={{ opacity: 0, y: 6, scale: 0.98 }}
                      transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
                      className="absolute bottom-[calc(100%+6px)] left-0 z-40 w-[212px] rounded-[9px] border p-1.5 select-none"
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
                              setOpenMenu(null);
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
                    </motion.div>
                  )}
                </AnimatePresence>
              </div>

              {/* @Team Dropdown */}
              <div className="relative">
                <button
                  type="button"
                  aria-expanded={openMenu === "team"}
                  onClick={() => setOpenMenu((m) => (m === "team" ? null : "team"))}
                  className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11.5px] font-medium select-none"
                  style={{
                    background: openMenu === "team" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                    borderColor: openMenu === "team" ? "var(--border-active)" : "var(--border)",
                    color: openMenu === "team" ? "var(--accent-ink)" : "var(--text-body)",
                  }}
                >
                  {compact ? <Users className="h-3 w-3" /> : <AtSign className="h-3 w-3" />}
                  <span>Team</span>
                </button>

                <AnimatePresence>
                  {openMenu === "team" && (
                    <motion.div
                      initial={{ opacity: 0, y: 6, scale: 0.98 }}
                      animate={{ opacity: 1, y: 0, scale: 1 }}
                      exit={{ opacity: 0, y: 6, scale: 0.98 }}
                      transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
                      className="absolute bottom-[calc(100%+6px)] left-0 z-40 w-60 rounded-[10px] border p-1.5 select-none"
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
                            setOpenMenu(null);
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
                            setOpenMenu(null);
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
                    </motion.div>
                  )}
                </AnimatePresence>
              </div>
            </div>

            <button
              type="button"
              onClick={submit}
              className="inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] px-3 py-1.5 text-[12px] font-semibold transition-opacity select-none hover:opacity-90"
              style={{
                background: "var(--accent)",
                color: "var(--accent-text)",
              }}
            >
              <span>{t(lang, "chat.send")}</span>
              <CornerDownLeft className="h-3.5 w-3.5" />
            </button>
          </div>

          {/* Row 2: Unabbreviated Context Ring Popover, Cumulative Token Pie Chart & Output Speed */}
          <TelemetryBar
            lang={lang}
            session={session}
            compactAt={compactAt}
            compactAuto={compactAuto}
            compact={compact}
          />
        </div>
      </div>
    </div>
  );
}
