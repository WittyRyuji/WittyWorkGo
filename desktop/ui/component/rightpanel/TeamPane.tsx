// RightPanel Team Pane: session-scoped team orchestration flow and live Sub-Agent working context inspector.
import { useRef, useState, type CSSProperties, type Dispatch, type SetStateAction } from "react";
import {
  ArrowLeft,
  AtSign,
  Cpu,
  Maximize2,
  Minimize2,
  Terminal,
} from "lucide-react";
import { resolveAssetUrl } from "../../bridge/events";
import { formatCompactTokens } from "../../bridge/format";
import { t } from "../../bridge/locale";
import {
  formatAgentMentionHandle,
  formatTelemetryModelName,
} from "../../bridge/mappers";
import type {
  AgentSeat,
  FusionGroupSpec,
  LanguageCode,
  ProviderSummary,
  RightPanelTab,
  SessionRecord,
  WorkspaceMode,
} from "../../bridge/types";
import { SubAgentAvatar } from "../AnimeSilhouetteAvatar";
import { SessionAgentFlow, type TeamGroupBucket } from "../SessionAgentFlow";
interface GroupThemeSpec {
  labelKey?: Parameters<typeof t>[1];
  fallbackLabel: string;
  accent: string;
  peak: string;
  tint: string;
  borderAlpha: string;
}

const GROUP_THEME_TABLE: Record<string, GroupThemeSpec> = {
  coders: {
    labelKey: "group.coders",
    fallbackLabel: "Coders",
    accent: "#1A73E8",
    peak: "#60A5FA",
    tint: "var(--accent-tint)",
    borderAlpha: "rgba(26, 115, 232, 0.24)",
  },
  runners: {
    labelKey: "group.runners",
    fallbackLabel: "Runners",
    accent: "#10A37F",
    peak: "#34D399",
    tint: "var(--status-ok-bg)",
    borderAlpha: "rgba(16, 185, 129, 0.26)",
  },
  "quality-samplers": {
    labelKey: "group.quality_samplers",
    fallbackLabel: "QualitySamplers",
    accent: "#7C3AED",
    peak: "#A78BFA",
    tint: "rgba(124, 58, 237, 0.11)",
    borderAlpha: "rgba(124, 58, 237, 0.26)",
  },
  observers: {
    labelKey: "group.observers",
    fallbackLabel: "Observers",
    accent: "#0E7C7B",
    peak: "#2DD4BF",
    tint: "rgba(14, 124, 123, 0.11)",
    borderAlpha: "rgba(14, 124, 123, 0.26)",
  },
  verifiers: {
    labelKey: "group.verifiers",
    fallbackLabel: "Verifiers",
    accent: "#10A37F",
    peak: "#34D399",
    tint: "var(--status-ok-bg)",
    borderAlpha: "rgba(16, 185, 129, 0.26)",
  },
};

export const DEFAULT_GROUP_ORDER = ["coders", "runners", "quality-samplers", "observers", "verifiers"];

export function resolveGroupTheme(groupId: string, customGroups?: FusionGroupSpec[]): GroupThemeSpec {
  const custom = customGroups?.find((g) => g.groupId === groupId);
  if (custom && !custom.builtin) {
    return {
      fallbackLabel: custom.name,
      accent: custom.accent || "#6C8EE8",
      peak: custom.accent || "#93C5FD",
      tint: "var(--accent-tint)",
      borderAlpha: "rgba(108, 142, 232, 0.26)",
    };
  }
  const builtinSpec = GROUP_THEME_TABLE[groupId];
  if (builtinSpec) {
    return custom
      ? { ...builtinSpec, fallbackLabel: custom.name, accent: custom.accent || builtinSpec.accent }
      : builtinSpec;
  }
  return {
    fallbackLabel:
      custom?.name ||
      groupId
        .split(/[-_\s]+/)
        .filter(Boolean)
        .map((w) => w.charAt(0).toUpperCase() + w.slice(1))
        .join(" "),
    accent: custom?.accent || "#6C8EE8",
    peak: custom?.accent || "#93C5FD",
    tint: "var(--accent-tint)",
    borderAlpha: "rgba(108, 142, 232, 0.26)",
  };
}

interface SubAgentTraceStep {
  id: string;
  time: string;
  kind: "thought" | "tool" | "output" | "error" | "asking";
  label: string;
  detail: string;
}

function buildWorkingContext(
  agent: AgentSeat,
  session: SessionRecord,
  lang: LanguageCode,
  liveBackend: boolean,
  activeModelLabel?: string,
): { brief: string; steps: SubAgentTraceStep[] } {
  const zh = lang === "zh-CN";
  if (liveBackend) {
    if (agent.group !== "main" && (agent.brief || (agent.steps && agent.steps.length > 0))) {
      const metaHeader = [
        agent.model,
        agent.conversationId ? `ID ${agent.conversationId.slice(0, 8)}` : "",
      ]
        .filter(Boolean)
        .join(" · ");
      const steps: SubAgentTraceStep[] =
        agent.steps && agent.steps.length > 0
          ? agent.steps
          : [
              {
                id: `${agent.id}-status`,
                time: session.updatedAgo || "now",
                kind: agent.status === "error" ? "error" : "tool",
                label: agent.roleLabel || agent.name,
                detail: metaHeader || agent.activity,
              },
            ];
      return {
        brief: agent.brief || agent.activity,
        steps,
      };
    }
    const modelLine = [activeModelLabel || session.model, session.project]
      .filter(Boolean)
      .join(" · ");
    if (agent.group !== "main") {
      return {
        brief:
          agent.brief ||
          agent.activity ||
          (zh
            ? `成员「${agent.name}」当前待命中，可在输入框 @ 引用参与协同。`
            : `${agent.name} is standing by in this session roster.`),
        steps: [
          {
            id: `${agent.id}-standby`,
            time: "—",
            kind: "output",
            label: zh ? "待命 · 未分配独立子任务" : "Standby · No active sub-task",
            detail:
              agent.model ||
              (zh
                ? "多模型独立席位路由将于 Phase 7（core/fusion）激活。"
                : "Independent multi-model seat dispatch activates in Phase 7 (core/fusion)."),
          },
        ],
      };
    }
    const latestAssistant = [...session.messages]
      .reverse()
      .find((m) => m.role === "assistant" && m.activitySteps && m.activitySteps.length > 0);
    const liveActivitySteps: SubAgentTraceStep[] = (latestAssistant?.activitySteps ?? [])
      .slice(-6)
      .map((st, idx) => ({
        id: `main-act-${st.id || idx}`,
        time: latestAssistant?.timestamp || session.updatedAgo || "now",
        kind:
          st.kind === "thinking"
            ? "thought"
            : st.status === "error"
              ? "error"
              : st.status === "awaiting_permission"
                ? "asking"
                : "tool",
        label: st.kind === "thinking" ? (zh ? "推理思考" : "Thinking") : st.title || st.name || "Tool",
        detail:
          st.kind === "thinking"
            ? (st.text || "").slice(0, 220)
            : (st.output || st.input || modelLine || st.status).slice(0, 220),
      }));
    return {
      brief:
        session.runState === "working"
          ? zh
            ? `正在会话「${session.title}」中执行推理与协作任务...`
            : `Executing active turn in "${session.title}"...`
          : session.runState === "error"
            ? zh
              ? `会话「${session.title}」遇到运行时错误，请检查主对话流错误卡片。`
              : `Session "${session.title}" hit a runtime error. Inspect the stream card for details.`
            : zh
              ? `当前会话「${session.title}」已就绪，待发起对话或派工。`
              : `Session "${session.title}" is standing by with a clean working context.`,
      steps:
        liveActivitySteps.length > 0
          ? liveActivitySteps
          : session.messages.length === 0
            ? [
                {
                  id: "live-standby",
                  time: "—",
                  kind: "output",
                  label: zh ? "待命 · 干净上下文" : "Standby · Clean Context",
                  detail:
                    modelLine ||
                    (zh
                      ? "发起对话后，实时推理与子代理执行轨迹将同步显示于此。"
                      : "Live reasoning and sub-agent execution traces will stream here once a turn starts."),
                },
              ]
            : [
                {
                  id: "live-turns",
                  time: session.updatedAgo || "now",
                  kind: session.runState === "error" ? "error" : "output",
                  label: zh
                    ? `会话消息数 · ${session.messages.length}`
                    : `Session Messages · ${session.messages.length}`,
                  detail:
                    modelLine ||
                    (zh ? "已与本地 Capsule 同步" : "Synced with local Capsule"),
                },
              ],
    };
  }
  if (agent.status === "error") {
    return {
      brief: zh
        ? `定位 ${session.title} 中的上游调用故障并生成最小修复补丁。`
        : `Diagnose upstream fault in ${session.title} and prepare minimal patch.`,
      steps: [
        {
          id: "err-1",
          time: "18:56",
          kind: "tool",
          label: "dispatch · locale_router_test.go",
          detail: zh ? "调用核心路由测试集并捕获响应头" : "Invoking locale router test suite and capturing headers",
        },
        {
          id: "err-2",
          time: "18:57",
          kind: "error",
          label: "HTTP 502 · Upstream Gateway",
          detail: "upstream timeout after 15.0s · waiting for user Retry or model switch",
        },
      ],
    };
  }
  if (agent.status === "asking") {
    return {
      brief: zh
        ? `验证 core/capsule/shard.go 15.9 MiB 硬上限防线，并向用户确认压测范围。`
        : `Verify 15.9 MiB hard shard cap in core/capsule/shard.go and confirm stress-test scope.`,
      steps: [
        {
          id: "ask-1",
          time: "16:18",
          kind: "tool",
          label: "go test -race ./core/capsule/...",
          detail: "PASS · ok wittyworkgo/core/capsule 1.42s (12/12 assertions green)",
        },
        {
          id: "ask-2",
          time: "16:19",
          kind: "asking",
          label: zh ? "等待审批 · 16 MiB 边界压测策略" : "Awaiting Decision · 16 MiB Stress Fixture",
          detail: zh
            ? "已在主对话流发出审批卡片，等待确认是否运行完整 16 MiB 竞态压测。"
            : "Decision prompt posted to session stream; paused until user confirms.",
        },
      ],
    };
  }
  if (agent.id === "go-coder") {
    return {
      brief: zh
        ? `实现 shard.go 预写边界防线，确保单条 4 MiB 工具输出不会突破 15.9 MiB 硬上限。`
        : `Implement pre-write boundary guard in shard.go so 4 MiB payloads never breach 15.9 MiB cap.`,
      steps: [
        {
          id: "go-1",
          time: "18:56",
          kind: "thought",
          label: zh ? "分析 WriteRecord 滚动条件" : "Analyzing WriteRecord roll guard",
          detail: zh
            ? "检查 w.written + len(payload) > HardShardCapBytes，避免大块日志越界。"
            : "Guarding w.written + len(payload) > HardShardCapBytes prior to appendAtomic.",
        },
        {
          id: "go-2",
          time: "18:57",
          kind: "tool",
          label: "edit · core/capsule/shard.go (+6 -2)",
          detail: "Applied pre-write rollLocked() check · gofmt verified cleanly.",
        },
      ],
    };
  }
  if (agent.id === "qa-runner") {
    return {
      brief: zh
        ? `在独立只读沙箱运行单元测试与竞态检测，回传客观通过证据。`
        : `Run unit suite & race detector in isolated sandbox and return objective verification evidence.`,
      steps: [
        {
          id: "qa-1",
          time: "18:57",
          kind: "tool",
          label: "go test -v -race ./core/capsule/...",
          detail: "Running TestShardRollGuard, TestCompactWindow, TestRecallIndex...",
        },
        {
          id: "qa-2",
          time: "18:58",
          kind: "output",
          label: "stdout · 12/12 passed (1.42s)",
          detail: "0 race conditions detected · streaming summary back to Iris Orchestrator.",
        },
      ],
    };
  }
  if (agent.id === "quality-sampler") {
    return {
      brief: zh
        ? `独立抽查本轮 Diff 改动与实测证据，核对边界条件与双语注释规范。`
        : `Independently sample diff hunks and test evidence against boundary & style specs.`,
      steps: [
        {
          id: "qs-1",
          time: "18:58",
          kind: "thought",
          label: zh ? "抽检 L38–L50 边界条件" : "Sampling diff hunks L38–L50",
          detail: zh
            ? "核实 w.written > 0 守卫可避免空分片死循环切分；双语注释完整。"
            : "Verified w.written > 0 prevents infinite empty-shard roll loop; bilingual comments intact.",
        },
        {
          id: "qs-2",
          time: "18:58",
          kind: "output",
          label: zh ? "抽检状态 · 进行中" : "Sampling verdict · In progress",
          detail: zh ? "等待 QA Runner 完整测试日志汇总后签发验收。" : "Waiting for QA Runner final log to seal sign-off.",
        },
      ],
    };
  }
  if (agent.group === "main") {
    return {
      brief: zh
        ? `主控编排当前会话「${session.title}」，按 Fusion 策略分发编码、执行与独立抽检工单。`
        : `Orchestrating "${session.title}" and routing work orders across Coders, Runners, and QualitySamplers.`,
      steps: [
        {
          id: "mn-1",
          time: "18:56",
          kind: "thought",
          label: zh ? "路由决策 · Fusion L2 并发派工" : "Route Plan · Fusion L2 Parallel Dispatch",
          detail: zh
            ? "已派发 Go Coder 修改 shard.go，并行触发 QA Runner 与 QualitySampler 交叉校验。"
            : "Dispatched Go Coder for shard.go patch; spawned QA Runner & QualitySampler in parallel.",
        },
        {
          id: "mn-2",
          time: "18:58",
          kind: "output",
          label: zh ? "主控汇总" : "Orchestrator Sync",
          detail: zh ? "所有子工单上下文均实时镜像于右侧检查区，可随时点击节点切看。" : "Live sub-agent traces mirrored below; select any node in the flow tree to inspect.",
        },
      ],
    };
  }
  return {
    brief: zh
      ? `归属当前会话 ${agent.roleLabel} 席位，待主代理按需派工。`
      : `Standing by as ${agent.roleLabel} in this session roster.`,
    steps: [
      {
        id: "idle-1",
        time: "—",
        kind: "output",
        label: zh ? "待命 · 无活跃上下文" : "Standby · Clean Context",
        detail: zh
          ? "可通过右上角「指派 @」在输入框插入 @成员标识（独立多模型席位调度将在 Phase 7 Fusion 激活）。"
          : "Use @Mention above to insert @handle into the prompt (independent multi-model seat dispatch activates in Phase 7 Fusion).",
      },
    ],
  };
}


export interface TeamPaneProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  workspaceMode: WorkspaceMode;
  session: SessionRecord;
  providers: ProviderSummary[];
  liveBackend: boolean;
  activeModelName: string;
  mainScoped: AgentSeat;
  focusedAgent: AgentSeat;
  teamGroups: TeamGroupBucket[];
  expandedContext: boolean;
  setExpandedContext: Dispatch<SetStateAction<boolean>>;
  onFocusAgent: (id: string) => void;
  onMentionAgent: (mentionToken: string) => void;
  onChangeTab: (tab: RightPanelTab) => void;
  onOpenModuleKind?: (kind: "plan" | "review") => void;
}

const TEAM_SPLIT_RATIO_KEY = "wittyworkgo:team-split-ratio:v1";

function loadInitialTeamSplitRatio(): number {
  try {
    const raw = window.localStorage.getItem(TEAM_SPLIT_RATIO_KEY);
    if (!raw) return 0.52;
    const n = Number(raw);
    if (Number.isFinite(n) && n >= 0.2 && n <= 0.8) return n;
  } catch {
    // Ignore storage read errors.
  }
  return 0.52;
}

export function TeamPane({
  lang,
  resolvedTheme,
  workspaceMode,
  session,
  providers,
  liveBackend,
  activeModelName,
  mainScoped,
  focusedAgent,
  teamGroups,
  expandedContext,
  setExpandedContext,
  onFocusAgent,
  onMentionAgent,
  onChangeTab,
  onOpenModuleKind,
}: TeamPaneProps) {
  const splitWrapRef = useRef<HTMLDivElement>(null);
  const [flowRatio, setFlowRatio] = useState<number>(loadInitialTeamSplitRatio);
  const [resizingSplit, setResizingSplit] = useState(false);
  const splitDragRef = useRef<{ pointerId: number; startY: number; origRatio: number; totalH: number } | null>(null);

  const persistRatio = (r: number) => {
    try {
      window.localStorage.setItem(TEAM_SPLIT_RATIO_KEY, r.toFixed(3));
    } catch {
      // Ignore storage quota errors.
    }
  };

  const sessionStateBadge =
    session.runState === "error"
      ? {
          label: lang === "zh-CN" ? "异常 · Error" : "Error",
          color: "#D13B4B",
          bg: "var(--status-err-bg)",
          border: "rgba(209, 59, 75, 0.42)",
        }
      : session.runState === "asking"
        ? {
            label: lang === "zh-CN" ? "待确认 · Asking" : "Asking",
            color: "#D97706",
            bg: resolvedTheme === "dark" ? "rgba(245, 158, 11, 0.14)" : "rgba(255, 251, 235, 0.94)",
            border: "rgba(245, 158, 11, 0.44)",
          }
        : session.runState === "working"
          ? {
              label: lang === "zh-CN" ? "运行中 · Working" : "Working",
              color: "var(--accent-ink)",
              bg: "var(--accent-tint)",
              border: "var(--border-active)",
            }
          : session.runState === "done"
            ? {
                label: lang === "zh-CN" ? "已完成 · Done" : "Done",
                color: "var(--status-ok)",
                bg: "var(--status-ok-bg)",
                border: "rgba(16, 185, 129, 0.36)",
              }
            : {
                label: lang === "zh-CN" ? "待命 · Idle" : "Idle",
                color: "var(--text-secondary)",
                bg: "var(--bg-card)",
                border: "var(--border)",
              };

  const focusedStatusMeta =
    focusedAgent.status === "error"
      ? {
          badge: "ERR",
          color: "#D13B4B",
          bg: "var(--status-err-bg)",
          border: "rgba(209, 59, 75, 0.46)",
          note:
            lang === "zh-CN"
              ? "检测到当前会话工具调用异常，可在对话流点击 Retry 或直接 @ 对应成员接管。"
              : "Tool execution fault detected in this session. Retry or @mention this agent to inspect.",
        }
      : focusedAgent.status === "asking"
        ? {
            badge: "ASK",
            color: "#D97706",
            bg: resolvedTheme === "dark" ? "rgba(245, 158, 11, 0.14)" : "rgba(255, 251, 235, 0.94)",
            border: "rgba(245, 158, 11, 0.50)",
            note:
              lang === "zh-CN"
                ? "正在等待你在当前会话对话流中选择方案并点击 Confirm。"
                : "Paused awaiting your confirmation in the active session stream.",
          }
        : focusedAgent.status === "running"
          ? {
              badge: "RUN",
              color: "var(--accent-ink)",
              bg: "var(--accent-tint)",
              border: "var(--border-active)",
              note:
                lang === "zh-CN"
                  ? "正在当前会话沙箱内并行执行子任务，输出会实时回流至主调度。"
                  : "Actively executing a scoped sub-task and streaming output back to Orchestrator.",
            }
          : {
              badge: focusedAgent.group === "main" ? "ROOT" : "IDLE",
              color: "var(--accent-ink)",
              bg: "var(--accent-tint)",
              border: "var(--border-active)",
              note:
                lang === "zh-CN"
                  ? "当前节点归属此会话编制，可通过上方 @ 插入引用到输入框（多模型独立席位路由将于 Phase 7 激活）。"
                  : "Assigned to this session team roster; use @Mention above to reference in prompt (Phase 7 enables independent seat routing).",
            };
        const telemetryModel = formatTelemetryModelName(session.model, providers) || activeModelName;
        const workingCtx = buildWorkingContext(
          focusedAgent,
          session,
          lang,
          liveBackend,
          telemetryModel,
        );
        const isMainFocused = focusedAgent.group === "main" || focusedAgent.id === mainScoped.id;
        const runtimeSubs = (session.runtimeAgents ?? []).filter(
          (ag) => ag.group !== "main" && ag.id !== mainScoped.id,
        );
        const subUsageTotals = runtimeSubs.reduce(
          (acc, ag) => {
            if (!ag.usage) return acc;
            acc.input += ag.usage.input ?? 0;
            acc.output += ag.usage.output ?? 0;
            acc.cache += ag.usage.cacheRead ?? 0;
            return acc;
          },
          { input: 0, output: 0, cache: 0 },
        );
        const ledgerSubIn = session.usage.subInput ?? 0;
        const ledgerSubOut = session.usage.subOutput ?? 0;
        const ledgerSubCache =
          (session.usage.subCached ?? 0) + (session.usage.subCacheWrite ?? 0);
        const hasLedgerSubTotals = ledgerSubIn + ledgerSubOut + ledgerSubCache > 0;
        const effectiveSubIn = hasLedgerSubTotals ? ledgerSubIn : subUsageTotals.input;
        const effectiveSubOut = hasLedgerSubTotals ? ledgerSubOut : subUsageTotals.output;
        const effectiveSubCache = hasLedgerSubTotals ? ledgerSubCache : subUsageTotals.cache;
        const subTotalAll = effectiveSubIn + effectiveSubOut + effectiveSubCache;
        const sessionTotalAll =
          (session.usage.input || 0) +
          (session.usage.output || 0) +
          (session.usage.cacheRead || 0) +
          (session.usage.cacheWrite || 0);
        // L1 Own = Session Total - Ledger Subagent Total (exact across 3-turn pagination, model switches, and Model: "inherit").
        const mainOwnIn = Math.max(0, (session.usage.input || 0) - effectiveSubIn);
        const mainOwnOut = Math.max(0, (session.usage.output || 0) - effectiveSubOut);
        const mainOwnCache = Math.max(
          0,
          (session.usage.cacheRead || 0) + (session.usage.cacheWrite || 0) - effectiveSubCache,
        );
        const hasSeatUsage =
          Boolean(focusedAgent.usage) &&
          ((focusedAgent.usage?.input ?? 0) +
            (focusedAgent.usage?.output ?? 0) +
            (focusedAgent.usage?.cacheRead ?? 0) >
            0);
        const inTok = liveBackend
          ? isMainFocused
            ? mainOwnIn
            : focusedAgent.usage?.input ?? 0
          : Math.round((focusedAgent.tokensUsed ?? 0) * 0.52);
        const outTok = liveBackend
          ? isMainFocused
            ? mainOwnOut
            : focusedAgent.usage?.output ?? 0
          : Math.round((focusedAgent.tokensUsed ?? 0) * 0.18);
        const cacheTok = liveBackend
          ? isMainFocused
            ? mainOwnCache
            : focusedAgent.usage?.cacheRead ?? 0
          : Math.max(0, (focusedAgent.tokensUsed ?? 0) - inTok - outTok);
        const totalTok =
          liveBackend && isMainFocused
            ? inTok + outTok + cacheTok
            : hasSeatUsage
              ? inTok + outTok + cacheTok
              : (focusedAgent.tokensUsed ?? 0);
        const showMainSessionTotalBar =
          liveBackend && isMainFocused && (subTotalAll > 0 || sessionTotalAll > totalTok);
        const showAcpAggregatedNote = liveBackend && !isMainFocused && !hasSeatUsage && totalTok === 0;
        const traceStepCount = focusedAgent.stepCount ?? focusedAgent.steps?.length ?? 0;
        return (
        <div className="flex min-h-0 flex-1 flex-col gap-2.5 overflow-hidden px-3.5 pt-3 pb-3">
          {/* 1. Active Session Scope Banner */}
          {!expandedContext && (
            <div
              className="shrink-0 rounded-[10px] border px-3 py-2"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-card)",
              }}
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-1.5">
                  <span
                    className="font-code shrink-0 rounded px-1.5 py-0.5 text-[9.5px] font-semibold uppercase tracking-[0.06em]"
                    style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                  >
                    {lang === "zh-CN" ? "会话编制" : "Session Team"}
                  </span>
                  <span className="truncate text-[12px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {session.title}
                  </span>
                </div>
                <span
                  className="font-code shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-semibold"
                  style={{
                    background: sessionStateBadge.bg,
                    borderColor: sessionStateBadge.border,
                    color: sessionStateBadge.color,
                  }}
                >
                  {sessionStateBadge.label}
                </span>
              </div>
              <div
                className="font-code mt-1 flex items-center justify-between gap-2 text-[10.5px]"
                style={{ color: "var(--text-faint)" }}
              >
                <span className="truncate">
                  {[session.project, session.permissionMode.toUpperCase()].filter(Boolean).join(" · ")}
                </span>
                <span className="shrink-0">{activeModelName}</span>
              </div>
            </div>
          )}

          {/* Resizable Split Container: Top Team Orchestration Tree <-> Bottom Live Agent Inspector */}
          <div ref={splitWrapRef} className="flex min-h-0 flex-1 flex-col overflow-hidden">
            {!expandedContext && (
              <>
                <div
                  className="flex min-h-[120px] flex-col overflow-hidden"
                  style={{ flex: `${Math.round(flowRatio * 1000)} 1 0%` }}
                >
                  <SessionAgentFlow
                    lang={lang}
                    resolvedTheme={resolvedTheme}
                    mainAgent={mainScoped}
                    groups={teamGroups}
                    focusedAgentId={focusedAgent.id}
                    onFocusAgent={onFocusAgent}
                  />
                </div>

                {/* Draggable Horizontal Split Handle (double-click to reset) */}
                <div
                  role="separator"
                  aria-orientation="horizontal"
                  title={lang === "zh-CN" ? "上下拖拽调整分区高度（双击恢复默认）" : "Drag to resize split (double-click to reset)"}
                  data-team-split-handle="true"
                  onDoubleClick={() => {
                    setFlowRatio(0.52);
                    persistRatio(0.52);
                  }}
                  onPointerDown={(e) => {
                    if (e.button !== 0) return;
                    const wrap = splitWrapRef.current;
                    if (!wrap) return;
                    const totalH = Math.max(240, wrap.getBoundingClientRect().height);
                    e.currentTarget.setPointerCapture(e.pointerId);
                    splitDragRef.current = {
                      pointerId: e.pointerId,
                      startY: e.clientY,
                      origRatio: flowRatio,
                      totalH,
                    };
                    setResizingSplit(true);
                  }}
                  onPointerMove={(e) => {
                    const drag = splitDragRef.current;
                    if (!drag || drag.pointerId !== e.pointerId) return;
                    const delta = (e.clientY - drag.startY) / drag.totalH;
                    const next = Math.max(0.22, Math.min(0.78, drag.origRatio + delta));
                    setFlowRatio(next);
                  }}
                  onPointerUp={(e) => {
                    const drag = splitDragRef.current;
                    if (!drag || drag.pointerId !== e.pointerId) return;
                    const delta = (e.clientY - drag.startY) / drag.totalH;
                    const next = Math.max(0.22, Math.min(0.78, drag.origRatio + delta));
                    splitDragRef.current = null;
                    setResizingSplit(false);
                    setFlowRatio(next);
                    persistRatio(next);
                  }}
                  onPointerCancel={() => {
                    splitDragRef.current = null;
                    setResizingSplit(false);
                  }}
                  className="group flex h-2.5 shrink-0 cursor-row-resize items-center justify-center select-none"
                  style={{ touchAction: "none" }}
                >
                  <span
                    className="h-[3px] w-10 rounded-full transition-colors duration-150"
                    style={{
                      background: resizingSplit ? "var(--accent)" : "var(--border-strong)",
                    }}
                  />
                </div>
              </>
            )}

            {/* 3. Live Sub-Agent Working Context & Work-Order Inspector (WittyCode AgentPanel parity) */}
            <div
              className="relative flex min-h-[140px] flex-col overflow-hidden rounded-[12px] border p-3"
              style={{
                flex: expandedContext ? "1 1 0%" : `${Math.round((1 - flowRatio) * 1000)} 1 0%`,
                background: "var(--bg-card)",
                borderColor: focusedStatusMeta.border,
                boxShadow: "var(--shadow-card)",
              }}
            >
            {expandedContext && (
              <div
                className="relative z-10 mb-2 flex shrink-0 items-center justify-between border-b pb-2 text-[11.5px]"
                style={{ borderColor: "var(--border)" }}
              >
                <button
                  type="button"
                  onClick={() => setExpandedContext(false)}
                  className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md px-1.5 py-0.5 font-medium"
                  style={{ color: "var(--accent-ink)" }}
                >
                  <ArrowLeft className="h-3.5 w-3.5" />
                  <span>{lang === "zh-CN" ? "返回 Team 编排图" : "Back to Team Flow"}</span>
                </button>
                <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "Sub-Agent 运行上下文" : "Sub-Agent Working Context"}
                </span>
              </div>
            )}

            {/* Header + Token Strip */}
            <div className="relative z-10 shrink-0 space-y-2">
              <div className="flex items-start justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2.5">
                  <div
                    className="relative flex shrink-0 items-center justify-center rounded-full p-[1.5px]"
                    style={{
                      border:
                        focusedAgent.status === "running" ||
                        focusedAgent.status === "asking" ||
                        focusedAgent.status === "error"
                          ? `1.75px solid color-mix(in srgb, ${focusedStatusMeta.color} 28%, transparent)`
                          : `1.5px solid ${focusedStatusMeta.color}`,
                      background: "var(--bg-card)",
                    }}
                  >
                    {(focusedAgent.status === "running" ||
                      focusedAgent.status === "asking" ||
                      focusedAgent.status === "error") && (
                      <span
                        aria-hidden="true"
                        className={`avatar-orbit-ring ${
                          focusedAgent.status === "asking"
                            ? "asking"
                            : focusedAgent.status === "error"
                              ? "error"
                              : ""
                        }`}
                        style={
                          {
                            ["--ring-c" as string]: focusedStatusMeta.color,
                            ["--ring-peak" as string]:
                              focusedAgent.status === "error"
                                ? "#FB7185"
                                : focusedAgent.status === "asking"
                                  ? "#FCD34D"
                                  : "#34D399",
                            ["--ring-w" as string]: "1.75px",
                            ["--ring-dur" as string]: "2.3s",
                          } as CSSProperties
                        }
                      />
                    )}
                    <SubAgentAvatar
                      src={resolveAssetUrl(focusedAgent.pack.avatarUrl)}
                      alt={focusedAgent.name}
                      size={36}
                      active={focusedAgent.status !== "idle"}
                      borderColor="transparent"
                    />
                  </div>
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                        {focusedAgent.name}
                      </span>
                      <span
                        className="font-code shrink-0 rounded px-1.5 py-0.5 text-[9px] font-semibold"
                        style={{ background: focusedStatusMeta.bg, color: focusedStatusMeta.color }}
                      >
                        {focusedStatusMeta.badge}
                      </span>
                    </div>
                    <div className="font-code flex items-center gap-1.5 truncate text-[10.5px]" style={{ color: "var(--text-secondary)" }}>
                      <span className="truncate">{focusedAgent.roleLabel}</span>
                      <span className="shrink-0">·</span>
                      <span className="inline-flex min-w-0 items-center gap-0.5 truncate">
                        <Cpu className="h-2.5 w-2.5 shrink-0" />
                        <span className="truncate">{focusedAgent.model}</span>
                      </span>
                    </div>
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() =>
                      onMentionAgent(
                        `@${focusedAgent.mentionHandle || formatAgentMentionHandle(focusedAgent.name)} `,
                      )
                    }
                    className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2 py-1 text-[11px] font-medium"
                    style={{
                      background: "var(--accent-tint)",
                      borderColor: "var(--border-active)",
                      color: "var(--accent-ink)",
                    }}
                  >
                    <AtSign className="h-3 w-3" />
                    <span>{lang === "zh-CN" ? "指派 @" : "Mention"}</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => setExpandedContext((v) => !v)}
                    title={
                      expandedContext
                        ? lang === "zh-CN"
                          ? "收起为分屏视图"
                          : "Restore split view"
                        : lang === "zh-CN"
                          ? "全高展开 Sub-Agent 运行上下文"
                          : "Expand Sub-Agent Working Context"
                    }
                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-[7px] border"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border)",
                      color: "var(--text-secondary)",
                    }}
                  >
                    {expandedContext ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
                  </button>
                </div>
              </div>

              {/* WittyCode-style structured token breakdown (always visible; shows "—" + root-billed note when external ACP omits per-seat usage) */}
              <div
                className="font-code flex flex-col gap-1 rounded-[7px] border px-2.5 py-1.5 text-[10px] tabular-nums"
                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
              >
                <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5">
                  <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                    {lang === "zh-CN" ? "合计" : "Total"} {showAcpAggregatedNote ? "—" : formatCompactTokens(totalTok)}
                  </span>
                  <span>In {showAcpAggregatedNote ? "—" : formatCompactTokens(inTok)}</span>
                  <span>Out {showAcpAggregatedNote ? "—" : formatCompactTokens(outTok)}</span>
                  <span>Cache {showAcpAggregatedNote ? "—" : formatCompactTokens(cacheTok)}</span>
                </div>
                {showAcpAggregatedNote ? (
                  <div
                    className="flex items-center justify-between gap-2 border-t pt-1 text-[9.5px]"
                    style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                  >
                    <span>
                      {lang === "zh-CN"
                        ? `执行记录 ${traceStepCount} 步`
                        : `${traceStepCount} trace step(s)`}
                    </span>
                    <span
                      title={
                        lang === "zh-CN"
                          ? "外部 ACP 代理（如 Antigravity）仅按主会话汇总上报 Token，协议未拆分单个子代理用量；原生 Fusion 或上报子代理用量的后端会显示精确分项。"
                          : "External ACP agents report cumulative tokens at the root session level without per-subagent breakdown."
                      }
                    >
                      {lang === "zh-CN" ? "Token 计入主会话汇总" : "Root-session billed"}
                    </span>
                  </div>
                ) : showMainSessionTotalBar ? (
                  <div
                    className="flex items-center justify-between gap-2 border-t pt-1 text-[9.5px]"
                    style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                  >
                    <span>
                      {lang === "zh-CN" ? "主控席位自身消耗" : "Main seat own usage"}
                    </span>
                    <span title={sessionTotalAll.toLocaleString()}>
                      {lang === "zh-CN"
                        ? `全会话总计 ${formatCompactTokens(sessionTotalAll)}`
                        : `Session Total: ${formatCompactTokens(sessionTotalAll)}`}
                    </span>
                  </div>
                ) : !isMainFocused && traceStepCount > 0 ? (
                  <div
                    className="flex items-center justify-between gap-2 border-t pt-1 text-[9.5px]"
                    style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                  >
                    <span>
                      {lang === "zh-CN"
                        ? `执行记录 ${traceStepCount} 步`
                        : `${traceStepCount} trace step(s)`}
                    </span>
                    <span>{focusedAgent.model}</span>
                  </div>
                ) : null}
              </div>

              {focusedStatusMeta.note && (
                <div
                  className="rounded-[7px] border px-2.5 py-1.5 text-[11px] leading-relaxed"
                  style={{
                    background: focusedStatusMeta.bg,
                    borderColor: focusedStatusMeta.border,
                    color: "var(--text-secondary)",
                  }}
                >
                  {focusedStatusMeta.note}
                </div>
              )}
            </div>

            {/* Unified Scrollable Inspector Body: Task Brief + Live Working Context Transcript */}
            <div className="relative z-10 mt-2 flex min-h-0 flex-1 flex-col gap-2.5 overflow-x-hidden overflow-y-auto pr-1">
              <div
                className="shrink-0 rounded-[7px] border px-2.5 py-1.5 text-[11px] leading-relaxed break-words whitespace-pre-wrap [overflow-wrap:anywhere] select-text"
                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
              >
                <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                  {lang === "zh-CN" ? "任务：" : "Task: "}
                </span>
                {workingCtx.brief}
              </div>

              <div className="flex min-w-0 flex-col">
                <div className="mb-1.5 flex shrink-0 items-center justify-between gap-2 text-[10px] font-semibold uppercase tracking-[0.05em]" style={{ color: "var(--text-faint)" }}>
                  <span className="inline-flex shrink-0 items-center gap-1">
                    <Terminal className="h-3 w-3" />
                    <span>{lang === "zh-CN" ? "Working 上下文实况" : "Working Context Trace"}</span>
                  </span>
                  <span className="font-code min-w-0 truncate text-right" style={{ color: focusedStatusMeta.color }}>
                    {focusedAgent.activity}
                  </span>
                </div>

                <div className="space-y-1.5">
                  {workingCtx.steps.map((step) => {
                    const accent =
                      step.kind === "error"
                        ? "#D13B4B"
                        : step.kind === "asking"
                          ? "#D97706"
                          : step.kind === "tool"
                            ? "var(--accent)"
                            : step.kind === "output"
                              ? "var(--status-ok)"
                              : "var(--text-secondary)";
                    return (
                      <div
                        key={step.id}
                        className="min-w-0 rounded-[7px] border px-2.5 py-1.5"
                        style={{
                          background:
                            step.kind === "error"
                              ? "var(--status-err-bg)"
                              : step.kind === "asking"
                                ? resolvedTheme === "dark"
                                  ? "rgba(245, 158, 11, 0.12)"
                                  : "rgba(255, 251, 235, 0.90)"
                                : "var(--bg-card-soft)",
                          borderColor:
                            step.kind === "error"
                              ? "rgba(209, 59, 75, 0.35)"
                              : step.kind === "asking"
                                ? "rgba(245, 158, 11, 0.35)"
                                : "var(--border)",
                        }}
                      >
                        <div className="flex min-w-0 items-center justify-between gap-2 text-[10.5px]">
                          <span className="font-code min-w-0 truncate font-semibold" style={{ color: accent }}>
                            {step.label}
                          </span>
                          <span className="font-code shrink-0 text-[9.5px]" style={{ color: "var(--text-faint)" }}>
                            {step.time}
                          </span>
                        </div>
                        <div
                          className="mt-0.5 text-[11px] leading-snug break-words whitespace-pre-wrap [overflow-wrap:anywhere] select-text"
                          style={{ color: "var(--text-secondary)" }}
                        >
                          {step.detail}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            </div>

            {/* Footer */}
            <div className="relative z-10 mt-2 flex shrink-0 items-center justify-between gap-2 border-t pt-2 text-[10.5px]" style={{ borderColor: "var(--border)" }}>
              <span className="truncate" style={{ color: "var(--text-faint)" }}>
                {lang === "zh-CN"
                  ? "Iris 全局伴侣由独立 AAF 桌面端承载"
                  : "Global Iris companion runs via external AAF"}
              </span>
              {workspaceMode === "standard" && (
                <button
                  type="button"
                  onClick={() => {
                    const targetKind = session.plan ? "plan" : "review";
                    if (onOpenModuleKind) {
                      onOpenModuleKind(targetKind);
                    } else {
                      onChangeTab(targetKind);
                    }
                  }}
                  className="calm-ctl font-code shrink-0 cursor-pointer rounded border px-2 py-0.5 text-[10px] font-medium"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border)",
                    color: "var(--text-primary)",
                  }}
                >
                  {session.plan
                    ? lang === "zh-CN"
                      ? "查看 Plan →"
                      : "Plan →"
                    : lang === "zh-CN"
                      ? "审核 Diff →"
                      : "Review →"}
                </button>
              )}
            </div>
            </div>
          </div>
        </div>
  );
}
