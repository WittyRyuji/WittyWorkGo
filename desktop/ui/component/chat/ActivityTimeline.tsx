// Collapsible activity timeline rows and calm ThoughtPill capsule.
import { memo, useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertCircle,
  Check,
  ChevronDown,
  ChevronRight,
  Loader2,
  Minus,
  Sparkles,
  X,
} from "lucide-react";
import type { ActivityStep, LanguageCode } from "../../bridge/types";
import { formatActivityToolLabel, summarizeActivitySteps } from "../../bridge/mappers";

export function splitShellTokens(raw: string): string[] {
  const out: string[] = [];
  let cur = "";
  let quote: string | null = null;
  for (const ch of raw) {
    if (quote) {
      if (ch === quote) {
        quote = null;
      } else {
        cur += ch;
      }
    } else if (ch === "'" || ch === '"') {
      quote = ch;
    } else if (/\s/.test(ch)) {
      if (cur) {
        out.push(cur);
        cur = "";
      }
    } else {
      cur += ch;
    }
  }
  if (cur) out.push(cur);
  return out;
}

export function extractPermCommandLabel(title: string): string {
  const raw = (title || "").trim();
  if (!raw) return "";
  const fields = splitShellTokens(raw);
  if (fields.length === 0) return "";
  let idx = 0;
  if (fields[idx] === "&" && fields.length > 1) idx++;
  const baseName = (s: string) => {
    const clean = s.replace(/^["']+|["']+$/g, "").replace(/\\/g, "/");
    const parts = clean.split("/");
    return (parts[parts.length - 1] || clean).replace(/\.exe$/i, "");
  };
  let cmd = baseName(fields[idx]);
  const lower = cmd.toLowerCase();
  if (lower === "powershell" || lower === "pwsh" || lower === "cmd" || lower === "bash" || lower === "sh") {
    for (let j = idx + 1; j + 1 < fields.length; j++) {
      const flag = fields[j].toLowerCase();
      if (flag === "-c" || flag === "/c" || flag === "-command") {
        const inner = splitShellTokens(fields[j + 1]);
        if (inner.length > 0) {
          const innerIdx = inner[0] === "&" && inner.length > 1 ? 1 : 0;
          cmd = baseName(inner[innerIdx]);
        }
        break;
      }
    }
  }
  return cmd.length > 32 ? `${cmd.slice(0, 29)}…` : cmd;
}

export function formatCompactStepDuration(ms: number | undefined, lang: LanguageCode): string {
  if (ms === undefined || !Number.isFinite(ms) || ms <= 0) return "";
  const sec = Math.max(0.1, ms / 1000);
  if (sec < 9.95) return lang === "zh-CN" ? `${sec.toFixed(1)} 秒` : `${sec.toFixed(1)}s`;
  const total = Math.round(sec);
  if (total < 60) return lang === "zh-CN" ? `${total} 秒` : `${total}s`;
  const mins = Math.floor(total / 60);
  const rem = total % 60;
  return lang === "zh-CN"
    ? `${mins} 分 ${String(rem).padStart(2, "0")} 秒`
    : `${mins}m ${rem}s`;
}

export function clipInlinePreview(raw: string | undefined, maxChars: number): string {
  const flat = (raw ?? "").replace(/\s+/g, " ").trim();
  if (!flat) return "";
  const chars = Array.from(flat);
  return chars.length > maxChars ? `${chars.slice(0, maxChars - 1).join("")}…` : flat;
}

export function StepStatusIcon({ step }: { step: ActivityStep }) {
  if (step.kind === "thinking") {
    if (step.status === "running" || step.status === "pending") {
      return <Loader2 className="h-3 w-3 shrink-0 animate-spin" style={{ color: "var(--accent)" }} />;
    }
    return (
      <span
        className="inline-block h-1.5 w-1.5 shrink-0 rounded-full"
        style={{ background: "var(--text-faint)" }}
      />
    );
  }
  switch (step.status) {
    case "running":
    case "pending":
      return <Loader2 className="h-3 w-3 shrink-0 animate-spin" style={{ color: "var(--accent)" }} />;
    case "done":
      return <Check className="h-3 w-3 shrink-0" style={{ color: "var(--status-ok)" }} />;
    case "error":
      return <X className="h-3 w-3 shrink-0" style={{ color: "var(--status-err)" }} />;
    case "cancelled":
      return <Minus className="h-3 w-3 shrink-0" style={{ color: "var(--text-faint)" }} />;
    case "awaiting_permission":
      return <AlertCircle className="h-3 w-3 shrink-0" style={{ color: "#D97706" }} />;
    default:
      return <Check className="h-3 w-3 shrink-0" style={{ color: "var(--text-faint)" }} />;
  }
}

export function formatStepRightStatus(step: ActivityStep, lang: LanguageCode, liveNow?: number): string {
  const zh = lang === "zh-CN";
  if (step.kind === "thinking") {
    if (step.status === "running" || step.status === "pending") {
      // Never repeat "Thinking" on the right when the left label already says "Thinking"; show live elapsed duration instead.
      if (typeof liveNow === "number" && typeof step.startedAt === "number" && liveNow >= step.startedAt) {
        const elapsedMs = Math.max(100, liveNow - step.startedAt);
        return elapsedMs >= 60_000
          ? formatCompactStepDuration(elapsedMs, lang)
          : elapsedMs >= 10_000
            ? zh
              ? `${Math.round(elapsedMs / 1000)} 秒`
              : `${Math.round(elapsedMs / 1000)}s`
            : zh
              ? `${(elapsedMs / 1000).toFixed(1)} 秒`
              : `${(elapsedMs / 1000).toFixed(1)}s`;
      }
      return "";
    }
    return formatCompactStepDuration(step.durationMs, lang);
  }
  if (step.status === "done") {
    return formatCompactStepDuration(step.durationMs, lang);
  }
  switch (step.status) {
    case "pending":
      return zh ? "准备中" : "Pending";
    case "awaiting_permission":
      return zh ? "等待确认" : "Awaiting";
    case "running":
      return zh ? "运行中" : "Running";
    case "error":
      return zh ? "失败" : "Failed";
    case "cancelled":
      return zh ? "已取消" : "Cancelled";
    default:
      return "";
  }
}

export const ThoughtPill = memo(function ThoughtPill({
  lang,
  resolvedTheme = "light",
  summary,
  trace,
  activitySteps,
  startedAt,
  durationMs,
  active = false,
}: {
  lang: LanguageCode;
  resolvedTheme?: "light" | "dark";
  summary?: string;
  trace?: string[];
  activitySteps?: ActivityStep[];
  startedAt?: number;
  durationMs?: number;
  active?: boolean;
}) {
  // Always collapsed by default — click outer pill to view grouped steps, click any individual step to inspect detail.
  const [open, setOpen] = useState(false);
  const [openSteps, setOpenSteps] = useState<Record<string, boolean>>({});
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

  const effectiveSteps = useMemo<ActivityStep[]>(() => {
    if (activitySteps && activitySteps.length > 0) return activitySteps;
    if (!trace || trace.length === 0) return [];
    return trace
      .map((line) => line.trim())
      .filter(Boolean)
      .map((line, idx): ActivityStep => ({
        id: `legacy-trace-${idx}`,
        kind: "thinking",
        title: "",
        status: active && idx === trace.length - 1 ? "running" : "done",
        text: line,
      }));
  }, [activitySteps, trace, active]);

  const stats = useMemo(() => summarizeActivitySteps(effectiveSteps, lang), [effectiveSteps, lang]);
  const hasEntries = effectiveSteps.length > 0;
  const zh = lang === "zh-CN";

  const toggleSingleStep = (id: string) => {
    setOpenSteps((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const primaryLabel = (() => {
    if (hasEntries) {
      if (active && stats.toolCount === 0) {
        return zh ? "思考中…" : "Thinking…";
      }
      return stats.summaryText;
    }
    if (active) {
      return zh ? "思考中…" : "Working…";
    }
    if (summary && summary.trim() && summary !== "Reasoning..." && summary !== "Reasoning trace") {
      return summary.trim();
    }
    return zh ? "思考" : "Thought process";
  })();

  const liveActivityHint = (() => {
    if (!active) return "";
    if (stats.activeTool) {
      const prefix =
        stats.activeTool.status === "awaiting_permission"
          ? zh
            ? "等待确认："
            : "Awaiting: "
          : stats.activeTool.status === "running"
            ? zh
              ? "正在运行："
              : "Running: "
            : zh
              ? "准备："
              : "Preparing: ";
      const tLbl = formatActivityToolLabel(stats.activeTool, lang);
      return `${prefix}${clipInlinePreview(`${tLbl} ${stats.activeTool.title}`.trim(), 48)}`;
    }
    // Only append "Thinking…" hint when primaryLabel summarizes tool counts (avoid "Thinking · Thinking…").
    if (hasEntries && stats.toolCount > 0) {
      return zh ? "正在思考…" : "Thinking…";
    }
    return "";
  })();

  const timingText = (() => {
    if (active) {
      const elapsedSec = Math.max(0.1, (liveNow - mountTimeRef.current) / 1000);
      return elapsedSec >= 60
        ? formatCompactStepDuration(elapsedSec * 1000, lang)
        : elapsedSec >= 10
          ? zh
            ? `${Math.round(elapsedSec)} 秒`
            : `${Math.round(elapsedSec)}s`
          : zh
            ? `${elapsedSec.toFixed(1)} 秒`
            : `${elapsedSec.toFixed(1)}s`;
    }
    if (typeof durationMs === "number" && durationMs > 0) {
      return formatCompactStepDuration(durationMs, lang);
    }
    return "";
  })();

  const headerIcon = (() => {
    if (stats.activeTool?.status === "awaiting_permission") {
      return <AlertCircle className="h-3.5 w-3.5 shrink-0" style={{ color: "#D97706" }} />;
    }
    if (active) {
      return (
        <Sparkles
          className="h-3 w-3 shrink-0 animate-pulse"
          style={{ color: "var(--accent)" }}
        />
      );
    }
    if (stats.errors > 0) {
      return <AlertCircle className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--status-err)" }} />;
    }
    if (stats.cancelled > 0) {
      return <Minus className="h-3.5 w-3.5 shrink-0" style={{ color: "#D97706" }} />;
    }
    if (stats.toolCount > 0) {
      return <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--text-faint)" }} />;
    }
    return <Sparkles className="h-3 w-3 shrink-0" style={{ color: "var(--text-faint)" }} />;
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
        aria-expanded={open}
        onClick={() => hasEntries && setOpen((v) => !v)}
        className={`calm-ctl relative inline-flex max-w-full items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11.5px] select-none ${
          active ? "thought-pill-running" : ""
        } ${hasEntries ? "cursor-pointer" : "cursor-default"}`}
        style={{
          background: active ? "var(--accent-tint)" : "var(--bg-card-soft)",
          borderColor: active
            ? resolvedTheme === "dark"
              ? "rgba(125, 162, 248, 0.34)"
              : "rgba(26, 115, 232, 0.28)"
            : "var(--border)",
          color: active ? "var(--accent-ink)" : "var(--text-secondary)",
        }}
      >
        {headerIcon}
        {active && (
          <span className="inline-flex h-2.5 shrink-0 items-end gap-[2px]" aria-hidden="true">
            <span className="wave-bar h-2.5" style={{ animationDelay: "0ms" }} />
            <span className="wave-bar h-2.5" style={{ animationDelay: "180ms" }} />
            <span className="wave-bar h-2.5" style={{ animationDelay: "360ms" }} />
          </span>
        )}
        <span className={`font-code inline-flex h-[18px] items-center truncate text-[11.5px] font-medium leading-[18px] ${active ? "satin-ink" : ""}`}>
          {primaryLabel}
        </span>
        {liveActivityHint && (
          <span
            className="font-code hidden h-[18px] max-w-[260px] items-center truncate text-[11.5px] leading-[18px] opacity-80 sm:inline-flex"
            style={{ color: "var(--accent-ink)" }}
          >
            · {liveActivityHint}
          </span>
        )}
        {timingText && (
          <span
            className="font-code inline-flex h-[18px] shrink-0 items-center text-[11.5px] leading-[18px] tabular-nums opacity-75"
            style={{ color: active ? "var(--accent-ink)" : "var(--text-faint)" }}
          >
            · {timingText}
          </span>
        )}
        {hasEntries &&
          (open ? (
            <ChevronDown className="h-3.5 w-3.5 shrink-0 opacity-75" />
          ) : (
            <ChevronRight className="h-3.5 w-3.5 shrink-0 opacity-75" />
          ))}
      </button>

      <AnimatePresence initial={false}>
        {open && hasEntries && (
          <motion.div
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
            className="overflow-hidden"
          >
            <div
              data-activity-steps-list="true"
              className="max-h-[380px] divide-y overflow-y-auto rounded-[9px] border"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border)",
              }}
            >
              {effectiveSteps.map((step) => {
                const isStepOpen = Boolean(openSteps[step.id]);
                const toolNameLabel = formatActivityToolLabel(step, lang);
                const rowDesc =
                  step.kind === "thinking"
                    ? clipInlinePreview(step.text, 84)
                    : clipInlinePreview(step.title, 96);
                const rightText = formatStepRightStatus(step, lang, active ? liveNow : undefined);
                const hasDetail =
                  step.kind === "thinking"
                    ? Boolean((step.text || "").trim())
                    : Boolean(
                        step.input ||
                          step.output ||
                          (step.title && step.title.length > 64) ||
                          step.category === "command",
                      );

                return (
                  <div
                    key={step.id}
                    data-activity-step-id={step.id}
                    data-activity-step-kind={step.kind}
                    data-activity-step-open={isStepOpen ? "true" : "false"}
                    style={{ borderColor: "var(--border)" }}
                  >
                    <button
                      type="button"
                      aria-expanded={isStepOpen}
                      onClick={() => toggleSingleStep(step.id)}
                      className="calm-ctl font-code flex min-h-[30px] w-full cursor-pointer items-center gap-2 px-2.5 py-1.5 text-left text-[11.5px] leading-[18px] transition-colors"
                      style={{
                        background: isStepOpen ? "var(--bg-card-soft)" : "transparent",
                        color: "var(--text-body)",
                      }}
                    >
                      <span className="flex h-[18px] w-3 shrink-0 items-center justify-center">
                        <ChevronRight
                          className={`h-3 w-3 shrink-0 opacity-65 transition-transform duration-150 ${
                            isStepOpen ? "rotate-90" : ""
                          }`}
                        />
                      </span>
                      <span className="flex h-[18px] w-3.5 shrink-0 items-center justify-center">
                        <StepStatusIcon step={step} />
                      </span>
                      <span
                        className={`inline-flex h-[18px] shrink-0 items-center truncate font-medium leading-[18px] ${
                          zh ? "w-[60px]" : "w-[74px]"
                        }`}
                        style={{
                          color:
                            step.status === "error"
                              ? "var(--status-err)"
                              : step.kind === "thinking"
                                ? "var(--text-secondary)"
                                : "var(--text-primary)",
                        }}
                      >
                        {toolNameLabel}
                      </span>
                      {rowDesc && (
                        <span
                          className="block h-[18px] min-w-0 flex-1 truncate leading-[18px]"
                          style={{ color: "var(--text-secondary)" }}
                        >
                          {rowDesc}
                        </span>
                      )}
                      {!rowDesc && <span className="flex-1" />}
                      {rightText && (
                        <span
                          className="inline-flex h-[18px] min-w-[38px] shrink-0 items-center justify-end leading-[18px] tabular-nums"
                          style={{
                            color:
                              step.status === "error"
                                ? "var(--status-err)"
                                : step.status === "running" || step.status === "awaiting_permission"
                                  ? "var(--accent-ink)"
                                  : "var(--text-faint)",
                          }}
                        >
                          {rightText}
                        </span>
                      )}
                    </button>

                    {isStepOpen && (
                      <div
                        className="space-y-2 border-t px-3 py-2 text-[11.5px] leading-relaxed select-text"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        {step.kind === "thinking" ? (
                          <div className="whitespace-pre-wrap break-words" style={{ color: "var(--text-body)" }}>
                            {step.text || (zh ? "没有更多内容。" : "No additional details.")}
                          </div>
                        ) : !hasDetail ? (
                          <div className="text-[11px]" style={{ color: "var(--text-faint)" }}>
                            {zh ? "没有更多内容。" : "No additional details."}
                          </div>
                        ) : (
                          <>
                            {(step.category === "command" || (step.title && step.title.length > 64)) &&
                              step.title && (
                                <div className="space-y-1">
                                  <div
                                    className="text-[10px] font-semibold tracking-[0.04em] uppercase"
                                    style={{ color: "var(--text-faint)" }}
                                  >
                                    {step.category === "command"
                                      ? zh
                                        ? "命令"
                                        : "Command"
                                      : zh
                                        ? "目标"
                                        : "Target"}
                                  </div>
                                  <pre
                                    className="font-code m-0 max-h-[160px] overflow-auto rounded-[6px] border px-2.5 py-1.5 text-[11px] whitespace-pre-wrap break-all"
                                    style={{
                                      background: "var(--bg-card)",
                                      borderColor: "var(--border)",
                                      color: "var(--text-primary)",
                                    }}
                                  >
                                    {step.title}
                                  </pre>
                                </div>
                              )}
                            {step.input && (
                              <div className="space-y-1">
                                <div
                                  className="text-[10px] font-semibold tracking-[0.04em] uppercase"
                                  style={{ color: "var(--text-faint)" }}
                                >
                                  {zh ? "输入参数" : "Input"}
                                </div>
                                <pre
                                  className="font-code m-0 max-h-[180px] overflow-auto rounded-[6px] border px-2.5 py-1.5 text-[11px] whitespace-pre-wrap break-words"
                                  style={{
                                    background: "var(--bg-card)",
                                    borderColor: "var(--border)",
                                    color: "var(--text-primary)",
                                  }}
                                >
                                  {step.input}
                                </pre>
                              </div>
                            )}
                            {step.output && (
                              <div className="space-y-1">
                                <div
                                  className="text-[10px] font-semibold tracking-[0.04em] uppercase"
                                  style={{
                                    color:
                                      step.status === "error"
                                        ? "var(--status-err)"
                                        : "var(--text-faint)",
                                  }}
                                >
                                  {zh ? "输出" : "Output"}
                                </div>
                                <pre
                                  className="font-code m-0 max-h-[220px] overflow-auto rounded-[6px] border px-2.5 py-1.5 text-[11px] whitespace-pre-wrap break-words"
                                  style={{
                                    background:
                                      step.status === "error"
                                        ? "var(--status-err-bg)"
                                        : "var(--bg-card)",
                                    borderColor:
                                      step.status === "error"
                                        ? "rgba(209, 59, 75, 0.36)"
                                        : "var(--border)",
                                    color:
                                      step.status === "error"
                                        ? "var(--status-err)"
                                        : "var(--text-body)",
                                  }}
                                >
                                  {step.output}
                                </pre>
                              </div>
                            )}
                          </>
                        )}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
});

