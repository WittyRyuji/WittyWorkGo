import { type CSSProperties, useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  ArrowLeft,
  ArrowRight,
  AtSign,
  Check,
  Circle,
  CircleDot,
  Cpu,
  ExternalLink,
  FileCode2,
  FileSpreadsheet,
  FileText,
  FolderOpen,
  GitCompare,
  Globe,
  Image as ImageIcon,
  ListTodo,
  Loader2,
  Maximize2,
  MessageSquare,
  Minimize2,
  PanelRightClose,
  Plus,
  Presentation,
  RotateCw,
  ShieldAlert,
  Terminal,
  Users,
  X,
} from "lucide-react";
import type {
  AgentSeat,
  ChatAttachment,
  ComposerContextChip,
  DiffAttachment,
  FusionGroupSpec,
  LanguageCode,
  PermissionMode,
  ProjectFolderItem,
  ProviderSummary,
  RightPaneModule,
  RightPanelTab,
  SessionRecord,
  WorkspaceFile,
  WorkspaceMode,
} from "../bridge/types";
import type { BinaryFileDTO, EmbeddedBrowserSyncReq, WebProbeDTO } from "../bridge/client";
import { t } from "../bridge/locale";
import { formatCompactTokens } from "../bridge/format";
import {
  formatAgentMentionHandle,
  formatTelemetryModelName,
  getModelDisplayLabel,
  type FusionConfigSlice,
} from "../bridge/mappers";
import { ChatStream } from "./ChatStream";
import { SubAgentAvatar } from "./AnimeSilhouetteAvatar";
import { SessionAgentFlow, type TeamGroupBucket } from "./SessionAgentFlow";
import { FilePreviewPane } from "./FilePreviewPane";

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
          ? "可通过右上角「指派 @」直接向该成员下发子任务。"
          : "Use @Mention above to route a targeted task directly to this seat.",
      },
    ],
  };
}

interface RightPanelProps {
  lang: LanguageCode;
  width: number;
  uiZoom?: number;
  resolvedTheme: "light" | "dark";
  hiddenModels: string[];
  disabledModelEfforts?: Record<string, string[]>;
  compactAt: number;
  compactAuto: boolean;
  maxImageSide?: number;
  maxAttachmentMB?: number;
  workspaceMode: WorkspaceMode;
  activeTab: RightPanelTab;
  modules: RightPaneModule[];
  agents: AgentSeat[];
  projects?: ProjectFolderItem[];
  fusionGroups?: FusionGroupSpec[];
  focusedAgentId: string;
  activeFile?: WorkspaceFile | null;
  files: WorkspaceFile[];
  filePayloads?: Record<string, { loading?: boolean; error?: string; data?: BinaryFileDTO | null }>;
  session: SessionRecord;
  providers: ProviderSummary[];
  liveBackend?: boolean;
  isNativeWails?: boolean;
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
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => void;
  onSteerMessage?: (
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => void;
  onRemoveQueuedMessage?: (queueId: string) => void;
  onSendQueuedNow?: (queueId: string) => void;
  onChangeTab: (tab: RightPanelTab) => void;
  onCloseModule: (moduleId: string) => void;
  onAddBrowserTab: (initialUrl?: string) => void;
  onUpdateBrowserTab: (
    tabId: string,
    patch: { url?: string; title?: string; loading?: boolean; progress?: number },
  ) => void;
  onOpenLocalFileDialog?: () => void;
  onOpenModuleKind?: (kind: "plan" | "review") => void;
  onRetryLoadFile?: (mod: Extract<RightPaneModule, { kind: "file" }>) => void;
  onSubmitMarkdownComments?: (filePath: string, formattedPrompt: string) => void;
  onCollapse: () => void;
  onFocusAgent: (id: string) => void;
  onMentionAgent: (tag: string) => void;
  onSelectFile: (path: string, highlightLines?: { start: number; end: number }) => void;
  onPreviewAttachment?: (att: ChatAttachment) => void;
  onOpenInPro: (path: string) => void;
  onOpenProviderSettings: () => void;
  onOpenFusionSettings?: () => void;
  onRefreshProviders?: () => Promise<void>;
  fusionConfig?: FusionConfigSlice;
  onSendMessage: (
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => void;
  onApproveDiff: (diffId: string) => void;
  onResolveSpecialCard?: (
    msgId: string,
    resolution: "approved" | "denied" | "revised" | "retried",
    optionId?: string,
    customAnswer?: string,
  ) => void;
  onChangeModel: (model: string) => void;
  onChangeEffort: (effort: string) => void;
  onChangePermission: (mode: PermissionMode) => void;
  onChangeProject?: (projectId: string, projectName: string) => void;
  onBranchFromTurn?: (turnSeq: number) => void;
  onTogglePlanStep?: (stepId: string) => void;
  embeddedBrowserObscured?: boolean;
  onProbeEmbedUrl?: (url: string) => Promise<WebProbeDTO | null>;
  onSyncEmbeddedBrowser?: (req: EmbeddedBrowserSyncReq) => void;
  onEmbeddedBrowserNav?: (tabId: string, action: "back" | "forward" | "reload") => void;
  onOpenExternalURL?: (url: string) => void;
}

export function RightPanel({
  lang,
  width,
  uiZoom = 1,
  resolvedTheme,
  hiddenModels,
  disabledModelEfforts,
  compactAt,
  compactAuto,
  maxImageSide = 2048,
  maxAttachmentMB = 20,
  workspaceMode,
  activeTab,
  modules,
  agents,
  projects = [],
  fusionGroups,
  focusedAgentId,
  activeFile,
  files,
  filePayloads = {},
  session,
  providers,
  liveBackend = false,
  isNativeWails = false,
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
  onChangeTab,
  onCloseModule,
  onAddBrowserTab,
  onUpdateBrowserTab,
  onOpenLocalFileDialog,
  onOpenModuleKind,
  onRetryLoadFile,
  onSubmitMarkdownComments,
  onCollapse,
  onFocusAgent,
  onMentionAgent,
  onSelectFile,
  onPreviewAttachment,
  onOpenInPro,
  onOpenProviderSettings,
  onOpenFusionSettings,
  onRefreshProviders,
  fusionConfig,
  onSendMessage,
  onApproveDiff,
  onResolveSpecialCard,
  onChangeModel,
  onChangeEffort,
  onChangePermission,
  onChangeProject,
  onBranchFromTurn,
  onTogglePlanStep,
  embeddedBrowserObscured = false,
  onProbeEmbedUrl,
  onSyncEmbeddedBrowser,
  onEmbeddedBrowserNav,
  onOpenExternalURL,
}: RightPanelProps) {
  const [expandedContext, setExpandedContext] = useState(false);
  const [addMenuOpen, setAddMenuOpen] = useState(false);
  const addMenuRef = useRef<HTMLDivElement>(null);
  const tabStripRef = useRef<HTMLDivElement>(null);
  const [browserHistories, setBrowserHistories] = useState<
    Record<string, { stack: string[]; idx: number }>
  >({});
  const [browserInput, setBrowserInput] = useState("wittyworkgo://preview");
  const [browserReloadKey, setBrowserReloadKey] = useState(0);
  const [browserProbe, setBrowserProbe] = useState<{
    url: string;
    loading: boolean;
    embeddable: boolean;
    title?: string;
    reason?: string;
  }>({ url: "wittyworkgo://preview", loading: false, embeddable: true });

  const browserHostRef = useRef<HTMLDivElement>(null);
  const probeCacheRef = useRef<Map<string, { embeddable: boolean; title?: string; reason?: string }>>(
    new Map(),
  );
  const onProbeEmbedUrlRef = useRef(onProbeEmbedUrl);
  onProbeEmbedUrlRef.current = onProbeEmbedUrl;
  const onSyncEmbeddedBrowserRef = useRef(onSyncEmbeddedBrowser);
  onSyncEmbeddedBrowserRef.current = onSyncEmbeddedBrowser;
  const lastEmbeddedSyncSigRef = useRef<string>("hidden");

  const mainAgent = agents.find((a) => a.group === "main") ?? agents[0];
  const rawSubAgents = agents.filter((a) => a.group !== "main");

  // Synchronize sub-agent seat statuses to active session.runState uniformly across arbitrary groups
  const scopedSubAgents: AgentSeat[] = liveBackend
    ? rawSubAgents
    : rawSubAgents.map((ag) => {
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

  const activeModelName = getModelDisplayLabel(providers, session.model) || mainAgent.model || "—";
  const mainScoped: AgentSeat = {
    ...mainAgent,
    model: activeModelName,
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

  const activeModule: RightPaneModule =
    modules.find((m) => m.id === activeTab) ??
    modules[0] ?? {
      id: workspaceMode === "pro" ? "chat" : "team",
      kind: workspaceMode === "pro" ? "chat" : "team",
      title: workspaceMode === "pro" ? t(lang, "right.chat") : t(lang, "right.team"),
      closable: false,
    };

  const activeBrowserMod = activeModule.kind === "browser" ? activeModule : null;
  const activeBrowserId = activeBrowserMod?.id ?? "";
  const activeBrowserUrl = activeBrowserMod?.url || "wittyworkgo://preview";
  const activeBrowserHistory = activeBrowserId
    ? browserHistories[activeBrowserId] ?? { stack: [activeBrowserUrl], idx: 0 }
    : { stack: ["wittyworkgo://preview"], idx: 0 };
  const currentBrowserUrl =
    activeBrowserMod?.url || activeBrowserHistory.stack[activeBrowserHistory.idx] || "wittyworkgo://preview";
  const browserLoading = Boolean(activeBrowserMod?.loading);
  const browserProgress = activeBrowserMod?.progress ?? 0;

  // Keep address bar input synchronized whenever active browser tab or its URL changes
  useEffect(() => {
    if (activeBrowserMod) {
      setBrowserInput(activeBrowserMod.url || "wittyworkgo://preview");
    }
  }, [activeBrowserId, activeBrowserMod?.url]);

  // Close the "+" module picker menu on outside click or Escape
  useEffect(() => {
    if (!addMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (addMenuRef.current && !addMenuRef.current.contains(e.target as Node)) {
        setAddMenuOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setAddMenuOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [addMenuOpen]);

  // Smooth AG-style trickle progress while a browser tab is loading (snaps to 100% on real WebViewNavigationCompleted)
  useEffect(() => {
    if (!activeBrowserId || !browserLoading) return;
    const timer = window.setInterval(() => {
      onUpdateBrowserTab(activeBrowserId, {
        progress: Math.min(88, Math.max(18, browserProgress + Math.max(2, Math.round((90 - browserProgress) * 0.22)))),
      });
    }, 240);
    // Safety cap so stalled third-party analytics scripts never leave the bar stuck forever
    const capTimer = window.setTimeout(() => {
      onUpdateBrowserTab(activeBrowserId, { loading: false, progress: 100 });
    }, 12000);
    return () => {
      window.clearInterval(timer);
      window.clearTimeout(capTimer);
    };
  }, [activeBrowserId, browserLoading, browserProgress, onUpdateBrowserTab]);

  const normalizeBrowserInput = (raw: string): string => {
    const trimmed = raw.trim();
    if (!trimmed) return "wittyworkgo://preview";
    if (trimmed === "wittyworkgo://preview" || /^https?:\/\//i.test(trimmed) || /^file:\/\/\/.*\.html?([?#].*)?$/i.test(trimmed)) {
      return trimmed;
    }
    if (/^(127\.0\.0\.1|localhost|\[::1\])(:\d+)?(\/|$)/i.test(trimmed)) {
      return `http://${trimmed}`;
    }
    return `https://${trimmed}`;
  };

  const deriveBrowserTitle = (urlStr: string): string => {
    if (urlStr === "wittyworkgo://preview") {
      return lang === "zh-CN" ? "本地预览" : "Preview";
    }
    if (/^file:\/\//i.test(urlStr)) {
      const base = urlStr.replace(/[?#].*$/, "").split("/").filter(Boolean).pop();
      try {
        return base ? decodeURIComponent(base) : lang === "zh-CN" ? "本地网页" : "Local HTML";
      } catch {
        return base || (lang === "zh-CN" ? "本地网页" : "Local HTML");
      }
    }
    try {
      const u = new URL(urlStr);
      return u.port ? `${u.hostname}:${u.port}` : u.hostname.replace(/^www\./i, "");
    } catch {
      return lang === "zh-CN" ? "浏览器" : "Browser";
    }
  };

  const navigateBrowser = (nextUrl: string) => {
    if (!activeBrowserId) return;
    const clean = normalizeBrowserInput(nextUrl);
    setBrowserInput(clean);
    const cur = browserHistories[activeBrowserId] ?? { stack: [currentBrowserUrl], idx: 0 };
    if (clean !== currentBrowserUrl) {
      const nextStack = [...cur.stack.slice(0, cur.idx + 1), clean];
      setBrowserHistories((prev) => ({
        ...prev,
        [activeBrowserId]: { stack: nextStack, idx: nextStack.length - 1 },
      }));
    }
    const isHttp = /^https?:\/\//i.test(clean);
    onUpdateBrowserTab(activeBrowserId, {
      url: clean,
      title: deriveBrowserTitle(clean),
      loading: isHttp,
      progress: isHttp ? 18 : 100,
    });
  };

  const isHttpBrowserUrl = /^https?:\/\//i.test(currentBrowserUrl);
  const isLocalHtmlBrowserUrl = /^file:\/\/\/.*\.html?([?#].*)?$/i.test(currentBrowserUrl);
  const useNativeDockedBrowser = Boolean(
    isNativeWails && onSyncEmbeddedBrowser && (isHttpBrowserUrl || isLocalHtmlBrowserUrl),
  );
  const shouldShowNativeBrowser = Boolean(
    activeModule.kind === "browser" &&
      activeBrowserId &&
      useNativeDockedBrowser &&
      !embeddedBrowserObscured &&
      !addMenuOpen,
  );

  // Memoize built-in local preview HTML so parent re-renders never reload the preview iframe
  const previewSrcDoc = useMemo(() => {
    const bg = resolvedTheme === "dark" ? "#121316" : "#FFFFFF";
    const fg = resolvedTheme === "dark" ? "#E8ECF4" : "#111827";
    const cardBg = resolvedTheme === "dark" ? "#1A1C22" : "#F9FAFB";
    const border = resolvedTheme === "dark" ? "#272A34" : "#E5E7EB";
    const tileBorder = resolvedTheme === "dark" ? "#2D313D" : "#E5E7EB";
    const safeFile = (activeFile?.name || "None")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;");
    return `<!doctype html><html><body style="margin:0;padding:20px;font-family:system-ui,-apple-system,sans-serif;background:${bg};color:${fg};"><div style="border:1px solid ${border};border-radius:12px;padding:18px;background:${cardBg};"><div style="display:flex;align-items:center;justify-content:space-between;margin-bottom:12px;"><strong style="font-size:14px;">WittyWorkGo Embedded WebView</strong><span style="font-family:monospace;font-size:11px;padding:2px 8px;border-radius:99px;background:rgba(16,163,127,0.16);color:#10A37F;">LIVE · 200 OK</span></div><p style="font-size:12.5px;line-height:1.6;opacity:0.84;margin:0 0 12px 0;">Built-in in-pane WebView2 browser for local dev servers (localhost / 127.0.0.1) and external HTTPS sites such as GitHub, docked seamlessly inside the side panel.</p><div style="display:grid;grid-template-columns:1fr 1fr;gap:8px;font-family:monospace;font-size:11px;"><div style="padding:10px;border-radius:8px;border:1px solid ${tileBorder};">Target: <strong>127.0.0.1:5173</strong></div><div style="padding:10px;border-radius:8px;border:1px solid ${tileBorder};">Active File: <strong>${safeFile}</strong></div></div></div></body></html>`;
  }, [resolvedTheme, activeFile?.name]);

  // Synchronize docked native Win32 child WebView2 geometry/URL directly inside the Right Panel Browser viewport
  useEffect(() => {
    const syncFn = onSyncEmbeddedBrowserRef.current;
    if (!isNativeWails || !syncFn) return;

    const sendHide = () => {
      if (lastEmbeddedSyncSigRef.current === "hidden") return;
      lastEmbeddedSyncSigRef.current = "hidden";
      onSyncEmbeddedBrowserRef.current?.({
        visible: false,
        x: 0,
        y: 0,
        width: 0,
        height: 0,
        viewportWidth: 1,
        viewportHeight: 1,
      });
    };

    if (!shouldShowNativeBrowser) {
      sendHide();
      return;
    }

    let rafId = 0;
    const syncNow = () => {
      const hostEl = browserHostRef.current;
      if (!hostEl) return;
      const shellEl =
        (document.querySelector('[data-app-shell-root="true"]') as HTMLElement | null) ??
        document.documentElement;
      const paneRect = hostEl.getBoundingClientRect();
      const shellRect = shellEl.getBoundingClientRect();
      const vw = Math.max(1, Math.round(shellRect.width));
      const vh = Math.max(1, Math.round(shellRect.height));
      const x = Math.max(0, Math.round(paneRect.left - shellRect.left));
      const y = Math.max(0, Math.round(paneRect.top - shellRect.top));
      const w = Math.max(0, Math.round(paneRect.width));
      const h = Math.max(0, Math.round(paneRect.height));
      if (w < 20 || h < 20) {
        sendHide();
        return;
      }
      const sig = `show|${activeBrowserId}|${currentBrowserUrl}|${x}|${y}|${w}|${h}|${vw}|${vh}`;
      if (sig === lastEmbeddedSyncSigRef.current) {
        return;
      }
      lastEmbeddedSyncSigRef.current = sig;
      onSyncEmbeddedBrowserRef.current?.({
        tabId: activeBrowserId,
        visible: true,
        url: currentBrowserUrl,
        x,
        y,
        width: w,
        height: h,
        viewportWidth: vw,
        viewportHeight: vh,
      });
    };

    const scheduleSync = () => {
      if (rafId) window.cancelAnimationFrame(rafId);
      rafId = window.requestAnimationFrame(syncNow);
    };

    scheduleSync();
    // Re-sample once right after the 160ms tab-enter motion settles so final Y coordinate is pixel-exact
    const settleTimer = window.setTimeout(syncNow, 190);
    window.addEventListener("resize", scheduleSync);

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined" && browserHostRef.current) {
      ro = new ResizeObserver(scheduleSync);
      ro.observe(browserHostRef.current);
    }

    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
      window.clearTimeout(settleTimer);
      window.removeEventListener("resize", scheduleSync);
      ro?.disconnect();
    };
  }, [isNativeWails, shouldShowNativeBrowser, activeBrowserId, currentBrowserUrl, width, uiZoom]);

  // Hide docked native WebView2 on component unmount
  useEffect(() => {
    return () => {
      if (lastEmbeddedSyncSigRef.current !== "hidden") {
        lastEmbeddedSyncSigRef.current = "hidden";
        onSyncEmbeddedBrowserRef.current?.({
          visible: false,
          x: 0,
          y: 0,
          width: 0,
          height: 0,
          viewportWidth: 1,
          viewportHeight: 1,
        });
      }
    };
  }, []);

  // Probe iframe policy strictly in non-native preview mode; cache per URL and never depend on callback identity
  useEffect(() => {
    if (activeModule.kind !== "browser") return;
    if (useNativeDockedBrowser) {
      setBrowserProbe((prev) =>
        prev.url === currentBrowserUrl && !prev.loading && prev.embeddable
          ? prev
          : { url: currentBrowserUrl, loading: false, embeddable: true },
      );
      return;
    }
    if (currentBrowserUrl === "wittyworkgo://preview") {
      setBrowserProbe((prev) =>
        prev.url === currentBrowserUrl && !prev.loading && prev.embeddable
          ? prev
          : { url: currentBrowserUrl, loading: false, embeddable: true },
      );
      return;
    }
    let parsedHost = "";
    try {
      parsedHost = new URL(currentBrowserUrl).hostname.toLowerCase();
    } catch {
      setBrowserProbe({
        url: currentBrowserUrl,
        loading: false,
        embeddable: false,
        reason: "Invalid URL",
      });
      return;
    }
    if (parsedHost === "localhost" || parsedHost === "127.0.0.1" || parsedHost === "::1") {
      setBrowserProbe((prev) =>
        prev.url === currentBrowserUrl && !prev.loading && prev.embeddable
          ? prev
          : { url: currentBrowserUrl, loading: false, embeddable: true, title: parsedHost },
      );
      return;
    }

    const cached = probeCacheRef.current.get(currentBrowserUrl);
    if (cached) {
      setBrowserProbe((prev) =>
        prev.url === currentBrowserUrl &&
        !prev.loading &&
        prev.embeddable === cached.embeddable &&
        prev.reason === cached.reason
          ? prev
          : {
              url: currentBrowserUrl,
              loading: false,
              embeddable: cached.embeddable,
              title: cached.title || parsedHost,
              reason: cached.reason,
            },
      );
      return;
    }

    const probeFn = onProbeEmbedUrlRef.current;
    let cancelled = false;
    if (probeFn) {
      setBrowserProbe({
        url: currentBrowserUrl,
        loading: true,
        embeddable: false,
        title: parsedHost,
      });
      void probeFn(currentBrowserUrl)
        .then((res) => {
          if (cancelled) return;
          const entry = !res
            ? {
                embeddable: false,
                title: parsedHost,
                reason: "Remote host restricts iframe embedding",
              }
            : {
                embeddable: res.embeddable,
                title: res.title || parsedHost,
                reason: res.reason,
              };
          probeCacheRef.current.set(currentBrowserUrl, entry);
          setBrowserProbe({ url: currentBrowserUrl, loading: false, ...entry });
        })
        .catch(() => {
          if (cancelled) return;
          const entry = {
            embeddable: false,
            title: parsedHost,
            reason: "Unable to probe remote framing policy",
          };
          probeCacheRef.current.set(currentBrowserUrl, entry);
          setBrowserProbe({ url: currentBrowserUrl, loading: false, ...entry });
        });
      return () => {
        cancelled = true;
      };
    }

    // Standalone Vite browser preview fallback: guard known X-Frame-Options/CSP sites cleanly
    const knownBlocked =
      parsedHost === "github.com" ||
      parsedHost.endsWith(".github.com") ||
      parsedHost === "pkg.go.dev" ||
      parsedHost === "google.com" ||
      parsedHost.endsWith(".google.com") ||
      parsedHost === "x.com" ||
      parsedHost === "twitter.com";
    const entry = {
      embeddable: !knownBlocked,
      title: parsedHost,
      reason: knownBlocked ? "Blocked by X-Frame-Options / CSP frame-ancestors" : undefined,
    };
    probeCacheRef.current.set(currentBrowserUrl, entry);
    setBrowserProbe({ url: currentBrowserUrl, loading: false, ...entry });
  }, [activeModule.kind, currentBrowserUrl, browserReloadKey, useNativeDockedBrowser]);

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
      className="relative z-10 flex h-full shrink-0 flex-col select-none"
      style={{
        width: `${width}px`,
        background: "var(--bg-rail)",
        backdropFilter: "var(--rail-backdrop)",
      }}
    >
      {/* Dynamic Per-Session Reusable Module Tab Strip (Team anchored; Plan / Review / Files / N×Browser on-demand) */}
      <div
        className="flex h-[40px] shrink-0 items-center justify-between gap-1.5 border-b px-2.5"
        style={{ borderColor: "var(--border)" }}
      >
        <div
          ref={tabStripRef}
          onWheel={(e) => {
            if (tabStripRef.current && Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
              tabStripRef.current.scrollLeft += e.deltaY;
            }
          }}
          className="flex h-[40px] min-w-0 flex-1 items-center gap-1 overflow-x-auto"
          style={{ scrollbarWidth: "none" }}
        >
          {modules.map((mod) => {
            const active = activeModule.id === mod.id;
            const badgeCount =
              mod.kind === "team"
                ? totalAgentsCount
                : mod.kind === "plan"
                  ? session.plan?.steps.length
                  : mod.kind === "review"
                    ? session.messages.filter((m) => Boolean(m.diff)).length || undefined
                    : undefined;
            const modIcon = (() => {
              if (mod.kind === "team") return <Users className="h-3.5 w-3.5 shrink-0" />;
              if (mod.kind === "chat") return <MessageSquare className="h-3.5 w-3.5 shrink-0" />;
              if (mod.kind === "plan") return <ListTodo className="h-3.5 w-3.5 shrink-0" />;
              if (mod.kind === "review") return <GitCompare className="h-3.5 w-3.5 shrink-0" />;
              if (mod.kind === "browser") {
                return mod.loading ? (
                  <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" style={{ color: "var(--accent)" }} />
                ) : (
                  <Globe className="h-3.5 w-3.5 shrink-0" />
                );
              }
              switch (mod.fileKind) {
                case "word":
                  return <FileText className="h-3.5 w-3.5 shrink-0" style={{ color: "#2563EB" }} />;
                case "sheet":
                  return <FileSpreadsheet className="h-3.5 w-3.5 shrink-0" style={{ color: "#10A37F" }} />;
                case "slides":
                  return <Presentation className="h-3.5 w-3.5 shrink-0" style={{ color: "#D97706" }} />;
                case "pdf":
                  return <FileText className="h-3.5 w-3.5 shrink-0" style={{ color: "#D13B4B" }} />;
                case "image":
                  return <ImageIcon className="h-3.5 w-3.5 shrink-0" style={{ color: "#7C3AED" }} />;
                default:
                  return <FileCode2 className="h-3.5 w-3.5 shrink-0" />;
              }
            })();

            const label =
              mod.kind === "team"
                ? t(lang, "right.team")
                : mod.kind === "chat"
                  ? t(lang, "right.chat")
                  : mod.kind === "plan"
                    ? t(lang, "right.plan")
                    : mod.kind === "review"
                      ? t(lang, "right.review")
                      : mod.title;

            return (
              <div
                key={mod.id}
                role="tab"
                aria-selected={active}
                onClick={() => onChangeTab(mod.id)}
                title={mod.kind === "browser" ? mod.url : mod.kind === "file" ? mod.filePath : label}
                className="group relative inline-flex h-[40px] max-w-[168px] shrink-0 cursor-pointer items-center gap-1.5 rounded-t-md px-2 text-[12px] transition-colors"
                style={{
                  color: active ? "var(--accent-ink)" : "var(--text-secondary)",
                  fontWeight: active ? 600 : 500,
                }}
              >
                {modIcon}
                <span className="truncate">{label}</span>
                {typeof badgeCount === "number" && (
                  <span
                    className="font-code shrink-0 rounded-full px-1.5 text-[10.5px]"
                    style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                  >
                    {badgeCount}
                  </span>
                )}
                {mod.closable && (
                  <button
                    type="button"
                    aria-label="Close panel tab"
                    onClick={(e) => {
                      e.stopPropagation();
                      onCloseModule(mod.id);
                    }}
                    className="ml-0.5 flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded opacity-55 transition-opacity hover:bg-[var(--bg-hover)] hover:opacity-100"
                  >
                    <X className="h-3 w-3" />
                  </button>
                )}
                {active && (
                  <motion.span
                    layoutId="right-panel-tab-indicator"
                    transition={{ type: "spring", stiffness: 520, damping: 38 }}
                    className="pointer-events-none absolute right-1 bottom-0 left-1 h-[2px] rounded-full"
                    style={{ background: "var(--accent)" }}
                  />
                )}
              </div>
            );
          })}
        </div>

        {/* "+" Quick-Add Module Button (New Browser Tab / Open Word·Excel·PPT·PDF·MD·Code / Plan / Review) & Collapse */}
        <div className="relative flex shrink-0 items-center gap-0.5" style={{ color: "var(--text-secondary)" }}>
          <div ref={addMenuRef} className="relative">
            <button
              type="button"
              data-right-add-module-btn="true"
              title={lang === "zh-CN" ? "打开新模块（浏览器标签 / 文件预览 / 计划 / 审阅）" : "Open Module (Browser Tab / File Preview / Plan / Review)"}
              onClick={() => setAddMenuOpen((v) => !v)}
              className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
              style={{
                background: addMenuOpen ? "var(--accent-tint)" : "transparent",
                color: addMenuOpen ? "var(--accent-ink)" : "var(--text-secondary)",
              }}
            >
              <Plus className="h-4 w-4" />
            </button>

            {addMenuOpen && (
              <div
                data-right-add-module-menu="true"
                className="absolute top-8 right-0 z-50 w-56 rounded-[10px] border p-1.5 shadow-lg"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div
                  className="px-2 py-1 text-[10px] font-semibold tracking-[0.05em] uppercase"
                  style={{ color: "var(--text-faint)" }}
                >
                  {lang === "zh-CN" ? "添加右侧模块" : "Open Right Module"}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onAddBrowserTab();
                    setAddMenuOpen(false);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                  style={{ color: "var(--text-primary)" }}
                >
                  <Globe className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
                  <span>{lang === "zh-CN" ? "新建浏览器标签" : "New Browser Tab"}</span>
                </button>
                {onOpenLocalFileDialog && (
                  <button
                    type="button"
                    onClick={() => {
                      setAddMenuOpen(false);
                      onOpenLocalFileDialog();
                    }}
                    className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                    style={{ color: "var(--text-primary)" }}
                  >
                    <FolderOpen className="h-3.5 w-3.5" style={{ color: "#10A37F" }} />
                    <span>{lang === "zh-CN" ? "打开文档 / 媒体预览…" : "Open Document / File…"}</span>
                  </button>
                )}
                {onOpenModuleKind && (
                  <>
                    <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                    <button
                      type="button"
                      onClick={() => {
                        onOpenModuleKind("plan");
                        setAddMenuOpen(false);
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                      style={{ color: "var(--text-primary)" }}
                    >
                      <ListTodo className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                      <span>{t(lang, "right.plan")}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        onOpenModuleKind("review");
                        setAddMenuOpen(false);
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                      style={{ color: "var(--text-primary)" }}
                    >
                      <GitCompare className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                      <span>{t(lang, "right.review")}</span>
                    </button>
                  </>
                )}
              </div>
            )}
          </div>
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
          key={activeModule.id}
          initial={{ opacity: 0, y: 5 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: -4 }}
          transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
          className="flex min-h-0 flex-1 flex-col overflow-hidden"
        >
      {/* BODY: PURE SESSION-SCOPED TEAM ORCHESTRATION & LIVE SUB-AGENT WORKING CONTEXT */}
      {activeModule.kind === "team" && (() => {
        const telemetryModel = formatTelemetryModelName(session.model, providers) || activeModelName;
        const workingCtx = buildWorkingContext(
          focusedAgent,
          session,
          lang,
          liveBackend,
          telemetryModel,
        );
        const isMainFocused = focusedAgent.group === "main" || focusedAgent.id === mainScoped.id;
        const inTok = liveBackend
          ? isMainFocused
            ? session.usage.input || 0
            : 0
          : Math.round((focusedAgent.tokensUsed ?? 0) * 0.52);
        const outTok = liveBackend
          ? isMainFocused
            ? session.usage.output || 0
            : 0
          : Math.round((focusedAgent.tokensUsed ?? 0) * 0.18);
        const cacheTok = liveBackend
          ? isMainFocused
            ? (session.usage.cacheRead || 0) + (session.usage.cacheWrite || 0)
            : 0
          : Math.max(0, (focusedAgent.tokensUsed ?? 0) - inTok - outTok);
        const totalTok =
          liveBackend && isMainFocused
            ? inTok + outTok + cacheTok
            : (focusedAgent.tokensUsed ?? 0);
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
                  ? "Iris 全局伴侣由独立 AAF 桌面端承载"
                  : "Global Iris companion runs via external AAF"}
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
        {activeModule.kind === "plan" && (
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

        {/* BODY: RICH ON-DEMAND FILE / OFFICE / PDF / IMAGE / MARKDOWN / CODE PREVIEW TAB */}
        {activeModule.kind === "file" && (() => {
          const wsMatch = files.find((f) => f.path === activeModule.filePath) ?? null;
          const payloadEntry = filePayloads[activeModule.id];
          return (
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
              {wsMatch && (activeModule.fileKind === "code" || activeModule.fileKind === "markdown") && (
                <div
                  className="flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1.5 text-[11px]"
                  style={{ borderColor: "var(--border)", background: "var(--bg-card)" }}
                >
                  <span className="font-code truncate" style={{ color: "var(--text-faint)" }}>
                    {activeModule.filePath}
                  </span>
                  <button
                    type="button"
                    onClick={() => onOpenInPro(activeModule.filePath)}
                    className="calm-ctl shrink-0 cursor-pointer rounded-md border px-2 py-0.5 text-[11px] font-medium"
                    style={{
                      background: "var(--accent-tint)",
                      borderColor: "var(--border-active)",
                      color: "var(--accent-ink)",
                    }}
                  >
                    {t(lang, "pro.open_in_pro")}
                  </button>
                </div>
              )}
              <FilePreviewPane
                lang={lang}
                isDark={resolvedTheme === "dark"}
                filePath={activeModule.filePath}
                fileKind={activeModule.fileKind}
                highlightLines={activeModule.highlightLines}
                workspaceFile={wsMatch}
                binaryPayload={payloadEntry?.data ?? null}
                inlineAttachment={activeModule.inlineAttachment ?? null}
                loading={Boolean(payloadEntry?.loading)}
                errorText={payloadEntry?.error || ""}
                onRetry={onRetryLoadFile ? () => onRetryLoadFile(activeModule) : undefined}
                onSubmitMarkdownComments={onSubmitMarkdownComments}
              />
            </div>
          );
        })()}

        {/* BODY: REVIEW VIEW — Dedicated Code Diff Inspection with Precise File Target & Hunks (#16) */}
        {activeModule.kind === "review" && (() => {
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
                    {sessionDiffs.length > 0
                      ? `${sessionDiffs.length} patch`
                      : activeFile?.path || (lang === "zh-CN" ? "无变更" : "Clean")}
                  </span>
                </div>
                {(sessionDiffs[0]?.path || activeFile?.path) && (
                <button
                  type="button"
                  onClick={() => onOpenInPro(sessionDiffs[0]?.path || activeFile?.path || "")}
                  className="calm-ctl shrink-0 cursor-pointer rounded-md border px-2.5 py-1 text-[11.5px] font-medium"
                  style={{
                    background: "var(--accent-tint)",
                    borderColor: "var(--border-active)",
                    color: "var(--accent-ink)",
                  }}
                >
                  {t(lang, "pro.open_in_pro")}
                </button>
                )}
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
                    {activeFile?.path && (
                      <div className="font-code text-[12px] font-medium" style={{ color: "var(--text-primary)" }}>
                        {activeFile.path}
                      </div>
                    )}
                    <div className="mt-1 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "当前会话暂无待审核 Git Diff 补丁。"
                        : "No pending diff hunks in this session."}
                    </div>
                  </div>
                )}
              </div>
            </div>
          );
        })()}

        {/* BODY: MULTI-TAB EMBEDDED BROWSER WINDOW WITH AG-STYLE LOADING PROGRESS BAR */}
        {activeModule.kind === "browser" && (
          <div className="flex min-h-0 flex-1 flex-col">
            <div
              className="relative flex shrink-0 flex-col gap-2 border-b px-3.5 py-2.5"
              style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)" }}
            >
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  disabled={!useNativeDockedBrowser && activeBrowserHistory.idx <= 0}
                  onClick={() => {
                    if (useNativeDockedBrowser && onEmbeddedBrowserNav && activeBrowserId) {
                      onEmbeddedBrowserNav(activeBrowserId, "back");
                      return;
                    }
                    const nextIdx = Math.max(0, activeBrowserHistory.idx - 1);
                    const nextUrl = activeBrowserHistory.stack[nextIdx] || "wittyworkgo://preview";
                    setBrowserHistories((prev) => ({
                      ...prev,
                      [activeBrowserId]: { stack: activeBrowserHistory.stack, idx: nextIdx },
                    }));
                    setBrowserInput(nextUrl);
                    onUpdateBrowserTab(activeBrowserId, { url: nextUrl, title: deriveBrowserTitle(nextUrl) });
                  }}
                  title={lang === "zh-CN" ? "后退" : "Back"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border disabled:opacity-35"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ArrowLeft className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  disabled={
                    !useNativeDockedBrowser &&
                    activeBrowserHistory.idx >= activeBrowserHistory.stack.length - 1
                  }
                  onClick={() => {
                    if (useNativeDockedBrowser && onEmbeddedBrowserNav && activeBrowserId) {
                      onEmbeddedBrowserNav(activeBrowserId, "forward");
                      return;
                    }
                    const nextIdx = Math.min(
                      activeBrowserHistory.stack.length - 1,
                      activeBrowserHistory.idx + 1,
                    );
                    const nextUrl = activeBrowserHistory.stack[nextIdx] || "wittyworkgo://preview";
                    setBrowserHistories((prev) => ({
                      ...prev,
                      [activeBrowserId]: { stack: activeBrowserHistory.stack, idx: nextIdx },
                    }));
                    setBrowserInput(nextUrl);
                    onUpdateBrowserTab(activeBrowserId, { url: nextUrl, title: deriveBrowserTitle(nextUrl) });
                  }}
                  title={lang === "zh-CN" ? "前进" : "Forward"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border disabled:opacity-35"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ArrowRight className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => {
                    if (useNativeDockedBrowser && onEmbeddedBrowserNav && activeBrowserId) {
                      onUpdateBrowserTab(activeBrowserId, { loading: true, progress: 20 });
                      onEmbeddedBrowserNav(activeBrowserId, "reload");
                      return;
                    }
                    probeCacheRef.current.delete(currentBrowserUrl);
                    onUpdateBrowserTab(activeBrowserId, { loading: isHttpBrowserUrl, progress: 22 });
                    setBrowserReloadKey((k) => k + 1);
                  }}
                  title={lang === "zh-CN" ? "刷新页面" : "Reload"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <RotateCw className={`h-3.5 w-3.5 ${browserLoading ? "animate-spin" : ""}`} />
                </button>

                <form
                  className="flex min-w-0 flex-1 items-center gap-1.5 rounded-md border px-2.5 py-1"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: browserLoading ? "var(--border-active)" : "var(--border-strong)",
                  }}
                  onSubmit={(e) => {
                    e.preventDefault();
                    navigateBrowser(browserInput);
                  }}
                >
                  {browserLoading ? (
                    <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" style={{ color: "var(--accent)" }} />
                  ) : (
                    <Globe className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  )}
                  <input
                    type="text"
                    value={browserInput}
                    onChange={(e) => setBrowserInput(e.target.value)}
                    placeholder="https://... or http://127.0.0.1:..."
                    className="font-code min-w-0 flex-1 bg-transparent text-[11.5px] outline-none"
                    style={{ color: "var(--text-primary)" }}
                  />
                  {browserLoading && (
                    <span
                      data-browser-loading-pill="true"
                      className="font-code shrink-0 rounded-full px-1.5 py-0 text-[9.5px] font-medium"
                      style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                    >
                      {lang === "zh-CN" ? `加载中 ${Math.min(99, Math.round(browserProgress))}%` : `${Math.min(99, Math.round(browserProgress))}%`}
                    </span>
                  )}
                </form>

                <button
                  type="button"
                  onClick={() => onAddBrowserTab()}
                  title={lang === "zh-CN" ? "新建浏览器标签" : "New Browser Tab"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>

                <button
                  type="button"
                  onClick={() => {
                    const target = currentBrowserUrl.startsWith("http")
                      ? currentBrowserUrl
                      : "http://127.0.0.1:5173/";
                    if (onOpenExternalURL) {
                      onOpenExternalURL(target);
                    } else {
                      window.open(target, "_blank", "noopener,noreferrer");
                    }
                  }}
                  title={lang === "zh-CN" ? "在系统浏览器中打开" : "Open in System Browser"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ExternalLink className="h-3.5 w-3.5" />
                </button>
              </div>

              <div className="flex flex-wrap items-center gap-1.5 text-[10.5px]">
                {[
                  { label: lang === "zh-CN" ? "本地预览" : "Local Preview", url: "wittyworkgo://preview" },
                  { label: "Local :5173", url: "http://127.0.0.1:5173" },
                  { label: "Local :8080", url: "http://127.0.0.1:8080" },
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

              {/* AG-Style Slim Linear Loading Progress Bar flush along bottom of browser toolbar */}
              <div
                aria-hidden="true"
                data-browser-progress-bar="true"
                className="pointer-events-none absolute right-0 bottom-0 left-0 h-[2.5px] overflow-hidden transition-opacity duration-300"
                style={{
                  opacity: browserLoading ? 1 : 0,
                  background: "var(--lightbar-track)",
                }}
              >
                <div
                  className="h-full transition-[width] duration-200 ease-out"
                  style={{
                    width: `${Math.max(8, Math.min(100, browserProgress || 18))}%`,
                    background: "linear-gradient(90deg, var(--accent) 0%, #60A5FA 100%)",
                    boxShadow: "0 0 8px var(--accent-glow)",
                  }}
                />
              </div>
            </div>

            <div className="relative min-h-0 flex-1 overflow-hidden" style={{ background: "var(--bg-main)" }}>
              {currentBrowserUrl === "wittyworkgo://preview" ? (
                <iframe
                  key={`preview-${browserReloadKey}-${resolvedTheme}`}
                  title="Built-in WittyWorkGo Local Preview"
                  sandbox="allow-scripts"
                  className="h-full w-full border-0"
                  srcDoc={previewSrcDoc}
                />
              ) : useNativeDockedBrowser ? (
                <div className="h-full w-full pr-[4px] pb-[4px]">
                  <div
                    ref={browserHostRef}
                    data-native-browser-host="true"
                    className="flex h-full w-full flex-col items-center justify-center gap-2 p-6 text-center select-none"
                    style={{ background: "var(--bg-card)" }}
                  >
                    <Globe className="h-5 w-5 opacity-60" style={{ color: "var(--accent)" }} />
                    <div className="text-[12px] font-medium" style={{ color: "var(--text-secondary)" }}>
                      {embeddedBrowserObscured
                        ? lang === "zh-CN"
                          ? "弹窗打开时已暂时收起内嵌网页视图"
                          : "Embedded web view paused while modal is open"
                        : lang === "zh-CN"
                          ? "正在右侧栏原生 WebView2 中渲染页面…"
                          : "Rendering natively inside right-panel WebView2…"}
                    </div>
                    <div
                      className="font-code max-w-full truncate px-4 text-[10.5px]"
                      style={{ color: "var(--text-faint)" }}
                    >
                      {currentBrowserUrl}
                    </div>
                  </div>
                </div>
              ) : browserProbe.loading && browserProbe.url === currentBrowserUrl ? (
                <div className="flex h-full flex-col items-center justify-center gap-2.5 p-6 text-center select-none">
                  <RotateCw className="h-5 w-5 animate-spin" style={{ color: "var(--accent)" }} />
                  <div className="text-[12px] font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "正在探测页面内嵌策略..." : "Checking page embed policy..."}
                  </div>
                </div>
              ) : !browserProbe.embeddable && browserProbe.url === currentBrowserUrl ? (
                <div
                  data-browser-guard="true"
                  className="flex h-full flex-col items-center justify-center p-6 select-none"
                >
                  <div
                    className="w-full max-w-[360px] space-y-3.5 rounded-[12px] border p-5 text-left"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      boxShadow: "var(--shadow-card)",
                    }}
                  >
                    <div className="flex items-start gap-3">
                      <div
                        className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border"
                        style={{
                          background: "var(--accent-tint)",
                          borderColor: "var(--border-active)",
                          color: "var(--accent)",
                        }}
                      >
                        <ShieldAlert className="h-4.5 w-4.5" />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          {browserProbe.title || currentBrowserUrl}
                        </div>
                        <div className="font-code mt-0.5 truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                          {currentBrowserUrl}
                        </div>
                      </div>
                    </div>

                    <p className="text-[12px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "当前处于浏览器预览模式，目标站点设置了防 iframe 嵌套头（桌面原生版会直接在右侧栏内嵌 WebView2 渲染）。可点击下方在系统浏览器中打开。"
                        : "In standalone browser preview, this site blocks iframe embedding (native WittyWorkGo Desktop renders it directly inside this panel via docked WebView2)."}
                    </p>

                    {browserProbe.reason && (
                      <div
                        className="font-code rounded-[7px] border px-2.5 py-1.5 text-[10.5px]"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border)",
                          color: "var(--text-faint)",
                        }}
                      >
                        {browserProbe.reason}
                      </div>
                    )}

                    <div className="flex flex-col gap-2 pt-1">
                      <button
                        type="button"
                        onClick={() => {
                          if (onOpenExternalURL) {
                            onOpenExternalURL(currentBrowserUrl);
                          } else {
                            window.open(currentBrowserUrl, "_blank", "noopener,noreferrer");
                          }
                        }}
                        className="calm-ctl inline-flex w-full cursor-pointer items-center justify-center gap-2 rounded-[8px] border px-3 py-2 text-[12px] font-semibold"
                        style={{
                          background: "var(--accent)",
                          borderColor: "var(--accent)",
                          color: "var(--accent-text)",
                        }}
                      >
                        <ExternalLink className="h-3.5 w-3.5" />
                        <span>
                          {lang === "zh-CN" ? "在系统浏览器中打开" : "Open in System Browser"}
                        </span>
                      </button>
                    </div>
                  </div>
                </div>
              ) : (
                <iframe
                  key={`ext-${activeBrowserId}-${currentBrowserUrl}-${browserReloadKey}`}
                  title="Embedded Browser Frame"
                  src={currentBrowserUrl}
                  onLoad={() => {
                    if (activeBrowserId) {
                      onUpdateBrowserTab(activeBrowserId, { loading: false, progress: 100 });
                    }
                  }}
                  sandbox="allow-scripts allow-same-origin allow-forms"
                  className="h-full w-full border-0 bg-white"
                />
              )}
            </div>
          </div>
        )}

        {/* BODY: PRO AI CO-REVIEWER CHAT */}
        {activeModule.kind === "chat" && (
          <div className="min-h-0 flex-1">
            <ChatStream
              lang={lang}
              resolvedTheme={resolvedTheme}
              session={session}
              agents={agents}
              projects={projects}
              providers={providers}
              hiddenModels={hiddenModels}
              disabledModelEfforts={disabledModelEfforts}
              fusionConfig={fusionConfig}
              compactAt={compactAt}
              compactAuto={compactAuto}
              maxImageSide={maxImageSide}
              maxAttachmentMB={maxAttachmentMB}
              compact
              liveBackend={liveBackend}
              composerSeed={composerSeed}
              onClearComposerSeed={onClearComposerSeed}
              pendingContextChips={pendingContextChips}
              onRemoveContextChip={onRemoveContextChip}
              onClearContextChips={onClearContextChips}
              focusComposerTick={focusComposerTick}
              followUpMode={followUpMode}
              onClearActiveGoal={onClearActiveGoal}
              onAttachContextChip={onAttachContextChip}
              onStopTurn={onStopTurn}
              onQueueMessage={onQueueMessage}
              onSteerMessage={onSteerMessage}
              onRemoveQueuedMessage={onRemoveQueuedMessage}
              onSendQueuedNow={onSendQueuedNow}
              onSendMessage={onSendMessage}
              onApproveDiff={onApproveDiff}
              onResolveSpecialCard={onResolveSpecialCard}
              onOpenFileReview={onOpenInPro}
              onOpenLocalFile={onSelectFile}
              onOpenInEmbeddedBrowser={onAddBrowserTab}
              onPreviewAttachment={onPreviewAttachment}
              onOpenTeamPanel={() => onChangeTab("team")}
              onOpenPlanPanel={() => (onOpenModuleKind ? onOpenModuleKind("plan") : onChangeTab("plan"))}
              onOpenProviderSettings={onOpenProviderSettings}
              onOpenFusionSettings={onOpenFusionSettings}
              onRefreshProviders={onRefreshProviders}
              onChangeModel={onChangeModel}
              onChangeEffort={onChangeEffort}
              onChangePermission={onChangePermission}
              onChangeProject={onChangeProject}
              onBranchFromTurn={onBranchFromTurn}
            />
          </div>
        )}
        </motion.div>
      </AnimatePresence>
    </aside>
  );
}
