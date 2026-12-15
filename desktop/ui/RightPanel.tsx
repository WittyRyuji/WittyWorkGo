import { type CSSProperties, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  ArrowLeft,
  ArrowRight,
  AtSign,
  Check,
  ChevronRight,
  Circle,
  CircleDot,
  Copy,
  Cpu,
  ExternalLink,
  FileCode2,
  GitCompare,
  Globe,
  ListTodo,
  Maximize2,
  Minimize2,
  PanelRightClose,
  RotateCw,
  Terminal,
} from "lucide-react";
import { marked } from "marked";
import type {
  AgentSeat,
  DiffAttachment,
  FusionGroupSpec,
  LanguageCode,
  PermissionMode,
  ProviderSummary,
  RightPanelTab,
  SessionRecord,
  WorkspaceFile,
  WorkspaceMode,
} from "../bridge/types";
import { t } from "../bridge/locale";
import { formatCompactTokens } from "../bridge/format";
import { HighlightedSource } from "./CodeBlock";
import { ChatStream } from "./ChatStream";
import { SubAgentAvatar } from "./AnimeSilhouetteAvatar";
import { SessionAgentFlow, type TeamGroupBucket } from "./SessionAgentFlow";
import { SelectField } from "./SelectField";

interface GroupThemeSpec {
  labelKey?: Parameters<typeof t>[1];
  fallbackLabel: string;
  accent: string;
  peak: string;
  tint: string;
  borderAlpha: string;
  runningClass: string;
}

const GROUP_THEME_TABLE: Record<string, GroupThemeSpec> = {
  coders: {
    labelKey: "group.coders",
    fallbackLabel: "Coders",
    accent: "#1A73E8",
    peak: "#60A5FA",
    tint: "var(--accent-tint)",
    borderAlpha: "rgba(26, 115, 232, 0.24)",
    runningClass: "running-border-blue",
  },
  runners: {
    labelKey: "group.runners",
    fallbackLabel: "Runners",
    accent: "#10A37F",
    peak: "#34D399",
    tint: "var(--status-ok-bg)",
    borderAlpha: "rgba(16, 185, 129, 0.26)",
    runningClass: "running-border",
  },
  "quality-samplers": {
    labelKey: "group.quality_samplers",
    fallbackLabel: "QualitySamplers",
    accent: "#7C3AED",
    peak: "#A78BFA",
    tint: "rgba(124, 58, 237, 0.11)",
    borderAlpha: "rgba(124, 58, 237, 0.26)",
    runningClass: "running-border-violet",
  },
  observers: {
    labelKey: "group.observers",
    fallbackLabel: "Observers",
    accent: "#0E7C7B",
    peak: "#2DD4BF",
    tint: "rgba(14, 124, 123, 0.11)",
    borderAlpha: "rgba(14, 124, 123, 0.26)",
    runningClass: "running-border",
  },
  verifiers: {
    labelKey: "group.verifiers",
    fallbackLabel: "Verifiers",
    accent: "#10A37F",
    peak: "#34D399",
    tint: "var(--status-ok-bg)",
    borderAlpha: "rgba(16, 185, 129, 0.26)",
    runningClass: "running-border",
  },
};

const DEFAULT_GROUP_ORDER = ["coders", "runners", "quality-samplers", "observers", "verifiers"];

function resolveGroupTheme(groupId: string, customGroups?: FusionGroupSpec[]): GroupThemeSpec {
  const custom = customGroups?.find((g) => g.groupId === groupId);
  if (custom && !custom.builtin) {
    return {
      fallbackLabel: custom.name,
      accent: custom.accent || "#6C8EE8",
      peak: custom.accent || "#93C5FD",
      tint: "var(--accent-tint)",
      borderAlpha: "rgba(108, 142, 232, 0.26)",
      runningClass: "running-border-blue",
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
    runningClass: "running-border-blue",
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
): { brief: string; steps: SubAgentTraceStep[] } {
  const zh = lang === "zh-CN";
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
          ? "可通过右上角「指派 @」直接向该成员下发子任务。"
          : "Use @Mention above to route a targeted task directly to this seat.",
      },
    ],
  };
}

interface RightPanelProps {
  lang: LanguageCode;
  width: number;
  resolvedTheme: "light" | "dark";
  hiddenModels: string[];
  compactAt: number;
  compactAuto: boolean;
  workspaceMode: WorkspaceMode;
  activeTab: RightPanelTab;
  agents: AgentSeat[];
  fusionGroups?: FusionGroupSpec[];
  focusedAgentId: string;
  activeFile: WorkspaceFile;
  files: WorkspaceFile[];
  session: SessionRecord;
  providers: ProviderSummary[];
  composerSeed?: string;
  onClearComposerSeed?: () => void;
  onChangeTab: (tab: RightPanelTab) => void;
  onCollapse: () => void;
  onFocusAgent: (id: string) => void;
  onMentionAgent: (tag: string) => void;
  onSelectFile: (path: string) => void;
  onOpenInPro: (path: string) => void;
  onOpenProviderSettings: () => void;
  onSendMessage: (text: string, attachments?: Array<{ name: string; sizeLabel: string }>) => void;
  onApproveDiff: (diffId: string) => void;
  onChangeModel: (model: string) => void;
  onChangeEffort: (effort: string) => void;
  onChangePermission: (mode: PermissionMode) => void;
  onTogglePlanStep?: (stepId: string) => void;
}

export function RightPanel({
  lang,
  width,
  resolvedTheme,
  hiddenModels,
  compactAt,
  compactAuto,
  workspaceMode,
  activeTab,
  agents,
  fusionGroups,
  focusedAgentId,
  activeFile,
  files,
  session,
  providers,
  composerSeed,
  onClearComposerSeed,
  onChangeTab,
  onCollapse,
  onFocusAgent,
  onMentionAgent,
  onSelectFile,
  onOpenInPro,
  onOpenProviderSettings,
  onSendMessage,
  onApproveDiff,
  onChangeModel,
  onChangeEffort,
  onChangePermission,
  onTogglePlanStep,
}: RightPanelProps) {
  const [copiedPath, setCopiedPath] = useState(false);
  const [expandedContext, setExpandedContext] = useState(false);
  const [browserHistory, setBrowserHistory] = useState<string[]>(["wittyworkgo://preview"]);
  const [browserIdx, setBrowserIdx] = useState(0);
  const [browserInput, setBrowserInput] = useState("wittyworkgo://preview");
  const [browserReloadKey, setBrowserReloadKey] = useState(0);

  const mainAgent = agents.find((a) => a.group === "main") ?? agents[0];
  const rawSubAgents = agents.filter((a) => a.group !== "main");

  // Synchronize sub-agent seat statuses to active session.runState uniformly across arbitrary groups
  const scopedSubAgents: AgentSeat[] = rawSubAgents.map((ag) => {
    if (session.runState === "error") {
      if (ag.id === "ui-coder") {
        return { ...ag, status: "error", activity: "HTTP 502 · Upstream" };
      }
      if (ag.id === "qa-runner") {
        return { ...ag, status: "idle", activity: "Halted on error" };
      }
      return { ...ag, status: "idle" };
    }
    if (session.runState === "asking") {
      if (ag.id === "qa-runner") {
        return { ...ag, status: "asking", activity: "Awaiting confirm" };
      }
      return ag;
    }
    if (session.runState === "working") {
      if (ag.id === "go-coder") {
        return { ...ag, status: "running", activity: "Editing shard.go" };
      }
      if (ag.id === "qa-runner") {
        return { ...ag, status: "running", activity: "go test" };
      }
      if (ag.id === "quality-sampler") {
        return { ...ag, status: "running", activity: "Sampling diff" };
      }
      return ag;
    }
    return ag;
  });

  // Group sub-agents dynamically so Coders, Runners, QualitySamplers, Observers, or future groups all render cleanly
  const discoveredGroups = Array.from(new Set(scopedSubAgents.map((a) => a.group))).sort((a, b) => {
    const ia = DEFAULT_GROUP_ORDER.indexOf(a);
    const ib = DEFAULT_GROUP_ORDER.indexOf(b);
    return (ia === -1 ? 999 : ia) - (ib === -1 ? 999 : ib);
  });

  const teamGroups: TeamGroupBucket[] = discoveredGroups.map((groupId) => {
    const members = scopedSubAgents.filter((a) => a.group === groupId);
    const spec = resolveGroupTheme(groupId, fusionGroups);
    const hasError = members.some((a) => a.status === "error");
    const hasAsking = members.some((a) => a.status === "asking");
    const hasRunning = members.some((a) => a.status === "running");
    const status: TeamGroupBucket["status"] = hasError
      ? "error"
      : hasAsking
        ? "asking"
        : hasRunning
          ? "running"
          : "idle";
    return {
      id: groupId,
      label: spec.labelKey ? t(lang, spec.labelKey) : spec.fallbackLabel,
      accent: spec.accent,
      members,
      status,
    };
  });

  const mainScoped: AgentSeat = {
    ...mainAgent,
    model: session.model || mainAgent.model,
    status:
      session.runState === "error"
        ? "error"
        : session.runState === "asking"
          ? "asking"
          : session.runState === "working"
            ? "running"
            : "active",
    activity:
      session.runState === "error"
        ? lang === "zh-CN"
          ? "上游异常 · 待排查"
          : "Upstream fault · Review needed"
        : session.runState === "asking"
          ? lang === "zh-CN"
            ? "等待用户审批确认"
            : "Waiting for user decision"
          : session.runState === "working"
            ? lang === "zh-CN"
              ? "正在并行调度当前会话"
              : "Orchestrating active turn"
            : mainAgent.activity,
    tokensUsed:
      session.usage.input +
      session.usage.output +
      (session.usage.cacheWrite ?? 0) +
      session.usage.cacheRead,
  };

  const sessionTeamAgents = [mainScoped, ...scopedSubAgents];
  const focusedAgent =
    sessionTeamAgents.find((a) => a.id === focusedAgentId) ?? mainScoped;
  const totalAgentsCount = sessionTeamAgents.length;

  const tabs: Array<{ id: RightPanelTab; label: string; count?: number }> =
    workspaceMode === "pro"
      ? [
          { id: "chat", label: t(lang, "right.chat") },
          {
            id: "plan",
            label: t(lang, "right.plan"),
            count: session.plan?.steps.length,
          },
          { id: "team", label: t(lang, "right.team"), count: totalAgentsCount },
          { id: "browser", label: t(lang, "right.browser") },
        ]
      : [
          { id: "team", label: t(lang, "right.team"), count: totalAgentsCount },
          {
            id: "plan",
            label: t(lang, "right.plan"),
            count: session.plan?.steps.length,
          },
          { id: "file", label: t(lang, "right.file") },
          {
            id: "review",
            label: t(lang, "right.review"),
            count: session.messages.filter((m) => Boolean(m.diff)).length || undefined,
          },
          { id: "browser", label: t(lang, "right.browser") },
        ];

  const navigateBrowser = (nextUrl: string) => {
    const clean = nextUrl.trim() || "wittyworkgo://preview";
    setBrowserInput(clean);
    setBrowserHistory((prev) => [...prev.slice(0, browserIdx + 1), clean]);
    setBrowserIdx((i) => i + 1);
  };
  const currentBrowserUrl = browserHistory[browserIdx] || "wittyworkgo://preview";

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
                  ? "当前节点归属此会话编制，随时可通过下方 @ 快捷指派到输入框。"
                  : "Assigned to this session team roster and ready via @mention routing.",
            };

  return (
    <aside
      className="flex h-full shrink-0 flex-col select-none"
      style={{
        width: `${width}px`,
        background: "var(--bg-rail)",
        backdropFilter: "blur(20px) saturate(130%)",
      }}
    >
      {/* Header tabs with restored silk spring sliding indicator */}
      <div
        className="flex h-[40px] shrink-0 items-center justify-between border-b px-4"
        style={{ borderColor: "var(--border)" }}
      >
        <div className="flex h-[40px] items-center gap-5">
          {tabs.map((tab) => {
            const active = activeTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => onChangeTab(tab.id)}
                className="relative inline-flex h-[40px] cursor-pointer items-center gap-1.5 text-[12.5px] transition-colors"
                style={{
                  color: active ? "var(--accent-ink)" : "var(--text-secondary)",
                  fontWeight: active ? 600 : 500,
                }}
              >
                <span>{tab.label}</span>
                {typeof tab.count === "number" && (
                  <span
                    className="font-code rounded-full px-1.5 text-[11px]"
                    style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                  >
                    {tab.count}
                  </span>
                )}
                {active && (
                  <motion.span
                    layoutId="right-panel-tab-indicator"
                    transition={{ type: "spring", stiffness: 520, damping: 38 }}
                    className="pointer-events-none absolute right-0 bottom-0 left-0 h-[2px] rounded-full"
                    style={{ background: "var(--accent)" }}
                  />
                )}
              </button>
            );
          })}
        </div>

        <div className="flex items-center gap-1" style={{ color: "var(--text-secondary)" }}>
          <button
            type="button"
            title={t(lang, "right.collapse")}
            onClick={onCollapse}
            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
          >
            <PanelRightClose className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Smooth Silk Tab Content Transition */}
      <AnimatePresence mode="wait" initial={false}>
        <motion.div
          key={activeTab}
          initial={{ opacity: 0, y: 5 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: -4 }}
          transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
          className="flex min-h-0 flex-1 flex-col overflow-hidden"
        >
      {/* BODY: PURE SESSION-SCOPED TEAM ORCHESTRATION & LIVE SUB-AGENT WORKING CONTEXT */}
      {activeTab === "team" && (() => {
        const workingCtx = buildWorkingContext(focusedAgent, session, lang);
        const totalTok = focusedAgent.tokensUsed ?? 0;
        const inTok = Math.round(totalTok * 0.52);
        const outTok = Math.round(totalTok * 0.18);
        const cacheTok = Math.max(0, totalTok - inTok - outTok);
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
                <span className="truncate">{session.project} · {session.permissionMode.toUpperCase()}</span>
                <span className="shrink-0">{session.model}</span>
              </div>
            </div>
          )}

          {/* 2. WittyCode-Style Left-to-Right Expandable Team Orchestration Tree */}
          {!expandedContext && (
            <SessionAgentFlow
              lang={lang}
              resolvedTheme={resolvedTheme}
              mainAgent={mainScoped}
              groups={teamGroups}
              focusedAgentId={focusedAgent.id}
              onFocusAgent={onFocusAgent}
            />
          )}

          {/* 3. Live Sub-Agent Working Context & Work-Order Inspector (WittyCode AgentPanel parity) */}
          <div
            className={`relative flex min-h-0 flex-col overflow-hidden rounded-[12px] border p-3 ${
              expandedContext ? "flex-1" : "flex-[46] basis-0"
            }`}
            style={{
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
                      src={focusedAgent.pack.avatarUrl}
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
                      <span>{focusedAgent.roleLabel}</span>
                      <span>·</span>
                      <span className="inline-flex items-center gap-0.5">
                        <Cpu className="h-2.5 w-2.5" />
                        {focusedAgent.model}
                      </span>
                    </div>
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() => onMentionAgent(`@${focusedAgent.name} `)}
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

              {/* WittyCode-style compact token breakdown + task brief */}
              <div
                className="font-code flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 rounded-[7px] border px-2.5 py-1 text-[10px] tabular-nums"
                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
              >
                <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                  {lang === "zh-CN" ? "合计" : "Total"} {formatCompactTokens(totalTok)}
                </span>
                <span>In {formatCompactTokens(inTok)}</span>
                <span>Out {formatCompactTokens(outTok)}</span>
                <span>Cache {formatCompactTokens(cacheTok)}</span>
              </div>

              <div
                className="rounded-[7px] border px-2.5 py-1.5 text-[11px] leading-snug"
                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
              >
                <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                  {lang === "zh-CN" ? "任务：" : "Task: "}
                </span>
                {workingCtx.brief}
              </div>
            </div>

            {/* Scrollable Live Working Context Transcript */}
            <div className="relative z-10 mt-2.5 flex min-h-0 flex-1 flex-col overflow-hidden">
              <div className="mb-1.5 flex shrink-0 items-center justify-between text-[10px] font-semibold uppercase tracking-[0.05em]" style={{ color: "var(--text-faint)" }}>
                <span className="inline-flex items-center gap-1">
                  <Terminal className="h-3 w-3" />
                  <span>{lang === "zh-CN" ? "Working 上下文实况" : "Working Context Trace"}</span>
                </span>
                <span className="font-code" style={{ color: focusedStatusMeta.color }}>
                  {focusedAgent.activity}
                </span>
              </div>

              <div className="min-h-0 flex-1 space-y-1.5 overflow-y-auto pr-0.5">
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
                      className="rounded-[7px] border px-2.5 py-1.5"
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
                      <div className="flex items-center justify-between gap-2 text-[10.5px]">
                        <span className="font-code truncate font-semibold" style={{ color: accent }}>
                          {step.label}
                        </span>
                        <span className="font-code shrink-0 text-[9.5px]" style={{ color: "var(--text-faint)" }}>
                          {step.time}
                        </span>
                      </div>
                      <div className="mt-0.5 text-[11px] leading-snug" style={{ color: "var(--text-secondary)" }}>
                        {step.detail}
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>

            {/* Footer */}
            <div className="relative z-10 mt-2 flex shrink-0 items-center justify-between gap-2 border-t pt-2 text-[10.5px]" style={{ borderColor: "var(--border)" }}>
              <span className="truncate" style={{ color: "var(--text-faint)" }}>
                {lang === "zh-CN"
                  ? "Iris 全局伴侣由独立 AAF 桌宠承载（待 Wails 接入）"
                  : "Global Iris companion runs via external AAF (Wails pending)"}
              </span>
              {workspaceMode === "standard" && (
                <button
                  type="button"
                  onClick={() => onChangeTab(session.plan ? "plan" : "review")}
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
        );
      })()}

        {/* BODY: PLAN MODE LIST (#38 right-panel structured Plan checklist!) */}
        {activeTab === "plan" && (
          <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-3.5">
            {session.plan ? (
              <div
                className="rounded-[11px] border p-4"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-card)",
                }}
              >
                <div className="mb-3 flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <ListTodo className="h-4 w-4" style={{ color: "var(--accent)" }} />
                    <span className="text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                      {session.plan.title}
                    </span>
                  </div>
                  <span
                    className="font-code rounded-full px-2 py-0.5 text-[11px] font-semibold"
                    style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                  >
                    {session.plan.steps.filter((s) => s.state === "completed").length}/{session.plan.steps.length}
                  </span>
                </div>

                {/* Progress Meter */}
                <div
                  className="mb-4 h-1.5 w-full overflow-hidden rounded-full"
                  style={{ background: "var(--bg-hover)" }}
                >
                  <div
                    className="h-full rounded-full transition-all duration-300"
                    style={{
                      background: "var(--accent)",
                      width: `${
                        (session.plan.steps.filter((s) => s.state === "completed").length /
                          Math.max(1, session.plan.steps.length)) *
                        100
                      }%`,
                    }}
                  />
                </div>

                <ol className="space-y-2">
                  {session.plan.steps.map((step, i) => {
                    const done = step.state === "completed";
                    const inProg = step.state === "in_progress";
                    return (
                      <li key={step.id}>
                        <button
                          type="button"
                          onClick={() => onTogglePlanStep?.(step.id)}
                          className="calm-ctl flex w-full cursor-pointer items-start gap-2.5 rounded-[8px] border px-3 py-2.5 text-left"
                          style={{
                            background: inProg
                              ? "var(--accent-tint)"
                              : done
                                ? "var(--status-ok-bg)"
                                : "var(--bg-card-soft)",
                            borderColor: inProg
                              ? "var(--border-active)"
                              : done
                                ? "rgba(19, 138, 91, 0.28)"
                                : "var(--border)",
                          }}
                        >
                          <span className="mt-0.5 shrink-0">
                            {done ? (
                              <Check className="h-4 w-4" style={{ color: "var(--status-ok)" }} />
                            ) : inProg ? (
                              <CircleDot className="h-4 w-4" style={{ color: "var(--accent)" }} />
                            ) : (
                              <Circle className="h-4 w-4" style={{ color: "var(--text-faint)" }} />
                            )}
                          </span>
                          <div className="min-w-0 flex-1">
                            <div
                              className={`text-[12.5px] leading-snug ${done ? "line-through opacity-75" : "font-medium"}`}
                              style={{ color: "var(--text-primary)" }}
                            >
                              {i + 1}. {step.text}
                            </div>
                            {step.owner && (
                              <div className="font-code mt-1 text-[10.5px]" style={{ color: "var(--text-secondary)" }}>
                                {step.owner} · {step.state.replace("_", " ")}
                              </div>
                            )}
                          </div>
                        </button>
                      </li>
                    );
                  })}
                </ol>
              </div>
            ) : (
              <div
                className="flex flex-1 flex-col items-center justify-center rounded-[11px] border p-6 text-center"
                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
              >
                <ListTodo className="mb-2 h-7 w-7 opacity-40" style={{ color: "var(--text-faint)" }} />
                <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
                  {lang === "zh-CN" ? "当前会话暂无 Plan 清单" : "No active Plan for this session"}
                </div>
                <div className="mt-1 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                  {lang === "zh-CN"
                    ? "在输入框键入 /plan 即可让 Iris 先输出可审批分步方案。"
                    : "Type /plan in the composer to generate an approvable execution plan."}
                </div>
              </div>
            )}
          </div>
        )}

        {/* BODY: AG-STYLE FILE PREVIEW TAB (#16) */}
        {activeTab === "file" && (
          <div className="flex min-h-0 flex-1 flex-col">
            <div
              className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b px-3.5 py-2 text-[12px]"
              style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)" }}
            >
              <div className="flex min-w-0 flex-1 items-center gap-1">
                <FileCode2 className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                {activeFile.path.split("/").map((seg, idx, arr) => (
                  <span key={`${seg}-${idx}`} className="flex items-center gap-1 truncate">
                    <span
                      className="font-code truncate text-[11.5px]"
                      style={{
                        color: idx === arr.length - 1 ? "var(--text-primary)" : "var(--text-faint)",
                        fontWeight: idx === arr.length - 1 ? 600 : 400,
                      }}
                    >
                      {seg}
                    </span>
                    {idx < arr.length - 1 && <ChevronRight className="h-3 w-3 shrink-0" style={{ color: "var(--text-faint)" }} />}
                  </span>
                ))}
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <SelectField
                  value={activeFile.path}
                  onChange={onSelectFile}
                  options={files.map((f) => ({ value: f.path, label: f.path }))}
                  className="font-code h-7 w-[144px] text-[11px]"
                  style={{ background: "var(--bg-card)" }}
                />
                <button
                  type="button"
                  onClick={() => {
                    navigator.clipboard?.writeText(activeFile.path).catch(() => {});
                    setCopiedPath(true);
                    setTimeout(() => setCopiedPath(false), 1200);
                  }}
                  title={lang === "zh-CN" ? "复制路径" : "Copy Path"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: "var(--border)",
                    color: copiedPath ? "var(--status-ok)" : "var(--text-secondary)",
                  }}
                >
                  {copiedPath ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                </button>
                <button
                  type="button"
                  onClick={() => onOpenInPro(activeFile.path)}
                  className="calm-ctl cursor-pointer rounded-md border px-2.5 py-1 text-[11.5px] font-medium"
                  style={{
                    background: "var(--accent-tint)",
                    borderColor: "var(--border-active)",
                    color: "var(--accent-ink)",
                  }}
                >
                  {t(lang, "pro.open_in_pro")}
                </button>
              </div>
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto">
              {activeFile.lang === "markdown" ? (
                <div
                  className="doc-prose p-5 text-[13px]"
                  dangerouslySetInnerHTML={{
                    __html: marked.parse(activeFile.content, { async: false }) as string,
                  }}
                />
              ) : (
                <HighlightedSource
                  code={activeFile.content}
                  lang={activeFile.lang}
                  resolvedTheme={resolvedTheme}
                />
              )}
            </div>
          </div>
        )}

        {/* BODY: REVIEW VIEW — Dedicated Code Diff Inspection with Precise File Target & Hunks (#16) */}
        {activeTab === "review" && (() => {
          const sessionDiffs: DiffAttachment[] = session.messages
            .map((m) => m.diff)
            .filter((d): d is DiffAttachment => Boolean(d));
          return (
            <div className="flex min-h-0 flex-1 flex-col">
              <div
                className="flex shrink-0 items-center justify-between gap-2 border-b px-4 py-2 text-[12px]"
                style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)" }}
              >
                <div className="flex min-w-0 items-center gap-2">
                  <GitCompare className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  <span className="truncate font-semibold" style={{ color: "var(--text-primary)" }}>
                    {lang === "zh-CN" ? "代码变更审核" : "Code Diff Review"}
                  </span>
                  <span
                    className="font-code shrink-0 rounded px-1.5 py-0.5 text-[10.5px]"
                    style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                  >
                    {sessionDiffs.length > 0 ? `${sessionDiffs.length} patch` : activeFile.path}
                  </span>
                </div>
                <button
                  type="button"
                  onClick={() => onOpenInPro(sessionDiffs[0]?.path || activeFile.path)}
                  className="calm-ctl shrink-0 cursor-pointer rounded-md border px-2.5 py-1 text-[11.5px] font-medium"
                  style={{
                    background: "var(--accent-tint)",
                    borderColor: "var(--border-active)",
                    color: "var(--accent-ink)",
                  }}
                >
                  {t(lang, "pro.open_in_pro")}
                </button>
              </div>

              <div className="min-h-0 flex-1 space-y-3 overflow-y-auto p-3.5">
                {sessionDiffs.length > 0 ? (
                  sessionDiffs.map((diff) => (
                    <div
                      key={diff.id}
                      className="overflow-hidden rounded-[9px] border"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)" }}
                    >
                      <div
                        className="flex items-center justify-between gap-2 border-b px-3 py-2"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                      >
                        <div className="min-w-0">
                          <div className="font-code truncate text-[12px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {diff.path}
                          </div>
                          <div className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                            {diff.rangeLabel} · +{diff.added} -{diff.removed} · {session.project}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={() => onApproveDiff(diff.id)}
                          disabled={diff.approved}
                          className="calm-ctl shrink-0 cursor-pointer rounded-md border px-2.5 py-1 text-[11px] font-semibold"
                          style={{
                            background: diff.approved ? "var(--status-ok-bg)" : "var(--accent-tint)",
                            borderColor: diff.approved ? "rgba(19,138,91,0.35)" : "var(--border-active)",
                            color: diff.approved ? "var(--status-ok)" : "var(--accent-ink)",
                          }}
                        >
                          {diff.approved ? "Approved ✓" : "Approve Patch"}
                        </button>
                      </div>
                      <div className="font-code overflow-x-auto text-[11.5px] leading-[1.6] select-text">
                        {diff.lines.map((ln, idx) => (
                          <div
                            key={`${diff.id}-${idx}`}
                            className="flex px-3 py-0.5 whitespace-pre"
                            style={{
                              background:
                                ln.kind === "add"
                                  ? "rgba(16, 163, 127, 0.12)"
                                  : ln.kind === "del"
                                    ? "rgba(209, 59, 75, 0.12)"
                                    : "transparent",
                              color:
                                ln.kind === "add"
                                  ? "var(--status-ok)"
                                  : ln.kind === "del"
                                    ? "var(--status-err)"
                                    : "var(--text-body)",
                            }}
                          >
                            <span className="mr-2.5 w-3 shrink-0 select-none opacity-75">
                              {ln.kind === "add" ? "+" : ln.kind === "del" ? "-" : " "}
                            </span>
                            <span>{ln.text}</span>
                          </div>
                        ))}
                      </div>
                    </div>
                  ))
                ) : (
                  <div
                    className="rounded-[9px] border p-4 text-center"
                    style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                  >
                    <div className="font-code text-[12px] font-medium" style={{ color: "var(--text-primary)" }}>
                      {activeFile.path}
                    </div>
                    <div className="mt-1 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "当前会话暂无待审核 Git Diff 补丁，可切换至“文件预览”查看源码全文。"
                        : "No pending diff hunks in this session. Switch to File tab to inspect source."}
                    </div>
                  </div>
                )}
              </div>
            </div>
          );
        })()}

        {/* BODY: BUILT-IN EMBEDDED BROWSER WINDOW (#7) */}
        {activeTab === "browser" && (
          <div className="flex min-h-0 flex-1 flex-col">
            <div
              className="flex shrink-0 flex-col gap-2 border-b px-3.5 py-2.5"
              style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)" }}
            >
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  disabled={browserIdx <= 0}
                  onClick={() => {
                    const nextIdx = Math.max(0, browserIdx - 1);
                    setBrowserIdx(nextIdx);
                    setBrowserInput(browserHistory[nextIdx]);
                  }}
                  title={lang === "zh-CN" ? "后退" : "Back"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border disabled:opacity-35"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ArrowLeft className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  disabled={browserIdx >= browserHistory.length - 1}
                  onClick={() => {
                    const nextIdx = Math.min(browserHistory.length - 1, browserIdx + 1);
                    setBrowserIdx(nextIdx);
                    setBrowserInput(browserHistory[nextIdx]);
                  }}
                  title={lang === "zh-CN" ? "前进" : "Forward"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border disabled:opacity-35"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ArrowRight className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => setBrowserReloadKey((k) => k + 1)}
                  title={lang === "zh-CN" ? "刷新页面" : "Reload"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <RotateCw className="h-3.5 w-3.5" />
                </button>

                <form
                  className="flex min-w-0 flex-1 items-center gap-1.5 rounded-md border px-2.5 py-1"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)" }}
                  onSubmit={(e) => {
                    e.preventDefault();
                    navigateBrowser(browserInput);
                  }}
                >
                  <Globe className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  <input
                    type="text"
                    value={browserInput}
                    onChange={(e) => setBrowserInput(e.target.value)}
                    placeholder="https://... or http://127.0.0.1:..."
                    className="font-code min-w-0 flex-1 bg-transparent text-[11.5px] outline-none"
                    style={{ color: "var(--text-primary)" }}
                  />
                </form>

                <a
                  href={currentBrowserUrl.startsWith("http") ? currentBrowserUrl : "http://127.0.0.1:5173/"}
                  target="_blank"
                  rel="noreferrer"
                  title={lang === "zh-CN" ? "在系统浏览器中打开" : "Open externally"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ExternalLink className="h-3.5 w-3.5" />
                </a>
              </div>

              <div className="flex flex-wrap items-center gap-1.5 text-[10.5px]">
                {[
                  { label: lang === "zh-CN" ? "本地应用预览" : "Local App Preview", url: "wittyworkgo://preview" },
                  { label: "Go Docs", url: "https://pkg.go.dev/" },
                  { label: "WittyWorkGo GitHub", url: "https://github.com/WittyRyuji/WittyWorkGo" },
                ].map((bm) => (
                  <button
                    key={bm.url}
                    type="button"
                    onClick={() => navigateBrowser(bm.url)}
                    className="calm-ctl cursor-pointer rounded-full border px-2 py-0.5 font-medium"
                    style={{
                      background: currentBrowserUrl === bm.url ? "var(--accent-tint)" : "var(--bg-card)",
                      borderColor: currentBrowserUrl === bm.url ? "var(--border-active)" : "var(--border)",
                      color: currentBrowserUrl === bm.url ? "var(--accent-ink)" : "var(--text-secondary)",
                    }}
                  >
                    {bm.label}
                  </button>
                ))}
              </div>
            </div>

            <div className="relative min-h-0 flex-1 overflow-hidden" style={{ background: "var(--bg-main)" }}>
              {currentBrowserUrl === "wittyworkgo://preview" ? (
                <iframe
                  key={`preview-${browserReloadKey}-${resolvedTheme}`}
                  title="Built-in WittyWorkGo Local Preview"
                  sandbox="allow-scripts"
                  className="h-full w-full border-0"
                  srcDoc={`<!doctype html><html><body style="margin:0;padding:20px;font-family:system-ui,-apple-system,sans-serif;background:${
                    resolvedTheme === "dark" ? "#121316" : "#FFFFFF"
                  };color:${
                    resolvedTheme === "dark" ? "#E8ECF4" : "#111827"
                  };"><div style="border:1px solid ${
                    resolvedTheme === "dark" ? "#272A34" : "#E5E7EB"
                  };border-radius:12px;padding:18px;background:${
                    resolvedTheme === "dark" ? "#1A1C22" : "#F9FAFB"
                  };"><div style="display:flex;align-items:center;justify-content:space-between;margin-bottom:12px;"><strong style="font-size:14px;">WittyWorkGo Embedded WebView</strong><span style="font-family:monospace;font-size:11px;padding:2px 8px;border-radius:99px;background:rgba(16,163,127,0.16);color:#10A37F;">LIVE · 200 OK</span></div><p style="font-size:12.5px;line-height:1.6;opacity:0.84;margin:0 0 12px 0;">Built-in WebView pane for live local dev servers, Swagger/UI previews, and documentation inspection without leaving WittyWorkGo.</p><div style="display:grid;grid-template-columns:1fr 1fr;gap:8px;font-family:monospace;font-size:11px;"><div style="padding:10px;border-radius:8px;border:1px solid ${
                    resolvedTheme === "dark" ? "#2D313D" : "#E5E7EB"
                  };">Target: <strong>127.0.0.1:5173</strong></div><div style="padding:10px;border-radius:8px;border:1px solid ${
                    resolvedTheme === "dark" ? "#2D313D" : "#E5E7EB"
                  };">Active File: <strong>${activeFile.name}</strong></div></div></div></body></html>`}
                />
              ) : (
                <iframe
                  key={`ext-${currentBrowserUrl}-${browserReloadKey}`}
                  title="Embedded Browser Frame"
                  src={currentBrowserUrl}
                  sandbox="allow-scripts allow-same-origin allow-forms"
                  className="h-full w-full border-0 bg-white"
                />
              )}
            </div>
          </div>
        )}

        {/* BODY: PRO AI CO-REVIEWER CHAT */}
        {activeTab === "chat" && (
          <div className="min-h-0 flex-1">
            <ChatStream
              lang={lang}
              resolvedTheme={resolvedTheme}
              session={session}
              agents={agents}
              providers={providers}
              hiddenModels={hiddenModels}
              compactAt={compactAt}
              compactAuto={compactAuto}
              compact
              composerSeed={composerSeed}
              onClearComposerSeed={onClearComposerSeed}
              onSendMessage={onSendMessage}
              onApproveDiff={onApproveDiff}
              onOpenFileReview={onOpenInPro}
              onOpenTeamPanel={() => onChangeTab("team")}
              onOpenPlanPanel={() => onChangeTab("plan")}
              onOpenProviderSettings={onOpenProviderSettings}
              onChangeModel={onChangeModel}
              onChangeEffort={onChangeEffort}
              onChangePermission={onChangePermission}
            />
          </div>
        )}
        </motion.div>
      </AnimatePresence>
    </aside>
  );
}
