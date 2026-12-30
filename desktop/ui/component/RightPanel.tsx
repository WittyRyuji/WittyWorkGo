import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  FileCode2,
  FileSpreadsheet,
  FileText,
  FolderOpen,
  GitCompare,
  Globe,
  Image as ImageIcon,
  ListTodo,
  Loader2,
  MessageSquare,
  PanelRightClose,
  Plus,
  Presentation,
  Users,
  X,
} from "lucide-react";
import type {
  AgentSeat,
  ChatAttachment,
  ChatMessage,
  ComposerContextChip,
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
import { desktopApi, type WindowPageDTO } from "../bridge/events";
import {
  getModelDisplayLabel,
  type FusionConfigSlice,
} from "../bridge/mappers";
import { ChatStream } from "./ChatStream";
import { type TeamGroupBucket } from "./SessionAgentFlow";
import {
  DEFAULT_GROUP_ORDER,
  resolveGroupTheme,
  TeamPane,
} from "./rightpanel/TeamPane";

const LazyFilePreviewPane = lazy(() =>
  import("./FilePreviewPane").then((m) => ({ default: m.FilePreviewPane })),
);
import { LazyErrorBoundary } from "./LazyErrorBoundary";
import { PlanPane } from "./rightpanel/PlanPane";
import { ReviewPane } from "./rightpanel/ReviewPane";
import { EmbeddedBrowserPane } from "./rightpanel/EmbeddedBrowserPane";

interface RightPanelProps {
  lang: LanguageCode;
  width: number;
  uiZoom?: number;
  resolvedTheme: "light" | "dark";
  hiddenModels: string[];
  disabledModelEfforts?: Record<string, string[]>;
  compactAt: number;
  compactAuto: boolean;
  useLongContextThreshold?: boolean;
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
  fullAccessUnlocked?: boolean;
  clearComposerTick?: number;
  draftSyncTick?: number;
  rejectedDrafts?: ChatMessage[];
  onRecoverRejected?: (sid: string, id: string) => void;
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
  ) => boolean | void;
  onSteerMessage?: (
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => boolean | void;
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
  onSubmitMarkdownComments?: (filePath: string, formattedPrompt: string) => boolean | void;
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
  ) => boolean | void;
  onLoadOlderHistory?: () => Promise<void> | void;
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
  useLongContextThreshold,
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
  fullAccessUnlocked = true,
  clearComposerTick = 0,
  draftSyncTick = 0,
  rejectedDrafts,
  onRecoverRejected,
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
  onLoadOlderHistory,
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

  const [browserHostEl, setBrowserHostEl] = useState<HTMLDivElement | null>(null);
  const browserProgressRef = useRef(0);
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
  browserProgressRef.current = browserProgress;
  useEffect(() => {
    if (!activeBrowserId || !browserLoading) return;
    const timer = window.setInterval(() => {
      const cur = browserProgressRef.current;
      if (cur >= 88) return;
      const next = Math.min(88, Math.max(18, cur + Math.max(2, Math.round((90 - cur) * 0.22))));
      browserProgressRef.current = next;
      onUpdateBrowserTab(activeBrowserId, { progress: next });
    }, 240);
    // Safety cap so stalled third-party analytics scripts never leave the bar stuck forever
    const capTimer = window.setTimeout(() => {
      onUpdateBrowserTab(activeBrowserId, { loading: false, progress: 100 });
    }, 12000);
    return () => {
      window.clearInterval(timer);
      window.clearTimeout(capTimer);
    };
  }, [activeBrowserId, browserLoading, onUpdateBrowserTab]);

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
  const [domOverlayOccluded, setDomOverlayOccluded] = useState(false);
  useEffect(() => {
    if (!useNativeDockedBrowser || activeModule.kind !== "browser") {
      setDomOverlayOccluded(false);
      return;
    }
    let rafId = 0;
    const checkOverlay = () => {
      rafId = 0;
      setDomOverlayOccluded(
        Boolean(
          document.querySelector(
            '[data-witty-overlay="true"], [data-chat-context-menu="true"], [role="dialog"][aria-modal="true"]',
          ),
        ),
      );
    };
    const scheduleCheck = () => {
      if (!rafId) {
        rafId = window.requestAnimationFrame(checkOverlay);
      }
    };
    checkOverlay();
    const obs = new MutationObserver(scheduleCheck);
    obs.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["data-witty-overlay"],
    });
    return () => {
      obs.disconnect();
      if (rafId) window.cancelAnimationFrame(rafId);
    };
  }, [useNativeDockedBrowser, activeModule.kind]);
  const shouldShowNativeBrowser = Boolean(
    activeModule.kind === "browser" &&
      activeBrowserId &&
      useNativeDockedBrowser &&
      !embeddedBrowserObscured &&
      !domOverlayOccluded &&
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

    if (!shouldShowNativeBrowser || !browserHostEl) {
      sendHide();
      return;
    }

    let rafId = 0;
    const syncNow = () => {
      if (!browserHostEl.isConnected) return;
      const shellEl =
        (document.querySelector('[data-app-shell-root="true"]') as HTMLElement | null) ??
        document.documentElement;
      const paneRect = browserHostEl.getBoundingClientRect();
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
    // Re-sample once right after the 160ms exit + 160ms enter AnimatePresence motion settles so final Y coordinate is pixel-exact
    const settleTimer = window.setTimeout(syncNow, 360);
    window.addEventListener("resize", scheduleSync);

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(scheduleSync);
      ro.observe(browserHostEl);
    }

    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
      window.clearTimeout(settleTimer);
      window.removeEventListener("resize", scheduleSync);
      ro?.disconnect();
    };
  }, [isNativeWails, shouldShowNativeBrowser, browserHostEl, activeBrowserId, currentBrowserUrl, width, uiZoom]);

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
                role="menu"
                data-witty-overlay="true"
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
      {activeModule.kind === "team" && Boolean(session.children?.length) &&
        <ChildHistory key={session.id} root={session.id} ids={session.children ?? []} lang={lang} />}
      {/* BODY: PURE SESSION-SCOPED TEAM ORCHESTRATION & LIVE SUB-AGENT WORKING CONTEXT */}
      {activeModule.kind === "team" && (
        <TeamPane
          lang={lang}
          resolvedTheme={resolvedTheme}
          workspaceMode={workspaceMode}
          session={session}
          providers={providers}
          liveBackend={liveBackend}
          activeModelName={activeModelName}
          mainScoped={mainScoped}
          focusedAgent={focusedAgent}
          teamGroups={teamGroups}
          expandedContext={expandedContext}
          setExpandedContext={setExpandedContext}
          onFocusAgent={onFocusAgent}
          onMentionAgent={onMentionAgent}
          onChangeTab={onChangeTab}
          onOpenModuleKind={onOpenModuleKind}
        />
      )}

      {/* BODY: PLAN MODE LIST */}
      {activeModule.kind === "plan" && (
        <PlanPane
          lang={lang}
          session={session}
          onTogglePlanStep={onTogglePlanStep}
        />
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
              <LazyErrorBoundary
                resetKey={activeModule.id}
                lang={lang}
                fallbackLabel={
                  lang === "zh-CN" ? "文件预览器加载失败" : "Failed to load file preview"
                }
              >
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 text-[12px]"
                      style={{ color: "var(--text-faint)" }}
                    >
                      <Loader2 className="h-4 w-4 animate-spin" />
                      <span>{lang === "zh-CN" ? "正在加载预览器..." : "Loading preview..."}</span>
                    </div>
                  }
                >
                  <LazyFilePreviewPane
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
                    onOpenLocalFile={onSelectFile}
                    onSubmitMarkdownComments={onSubmitMarkdownComments}
                  />
                </Suspense>
              </LazyErrorBoundary>
            </div>
          );
        })()}
      {/* BODY: REVIEW VIEW */}
      {activeModule.kind === "review" && (
        <ReviewPane
          lang={lang}
          session={session}
          activeFile={activeFile ?? null}
          onApproveDiff={onApproveDiff}
          onOpenInPro={onOpenInPro}
        />
      )}

      {/* BODY: MULTI-TAB EMBEDDED BROWSER WINDOW */}
      {activeModule.kind === "browser" && (
        <EmbeddedBrowserPane
          lang={lang}
          resolvedTheme={resolvedTheme}
          activeBrowserId={activeBrowserId}
          currentBrowserUrl={currentBrowserUrl}
          isHttpBrowserUrl={isHttpBrowserUrl}
          useNativeDockedBrowser={useNativeDockedBrowser}
          embeddedBrowserObscured={embeddedBrowserObscured}
          browserLoading={browserLoading}
          browserProgress={browserProgress}
          browserInput={browserInput}
          setBrowserInput={setBrowserInput}
          browserReloadKey={browserReloadKey}
          setBrowserReloadKey={setBrowserReloadKey}
          activeBrowserHistory={activeBrowserHistory}
          setBrowserHistories={setBrowserHistories}
          browserProbe={browserProbe}
          probeCacheRef={probeCacheRef}
          browserHostRef={setBrowserHostEl}
          previewSrcDoc={previewSrcDoc}
          deriveBrowserTitle={deriveBrowserTitle}
          navigateBrowser={navigateBrowser}
          onAddBrowserTab={onAddBrowserTab}
          onUpdateBrowserTab={onUpdateBrowserTab}
          onEmbeddedBrowserNav={onEmbeddedBrowserNav}
          onOpenExternalURL={onOpenExternalURL}
        />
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
              useLongContextThreshold={useLongContextThreshold}
              maxImageSide={maxImageSide}
              maxAttachmentMB={maxAttachmentMB}
              compact
              liveBackend={liveBackend}
              fullAccessUnlocked={fullAccessUnlocked}
              clearComposerTick={clearComposerTick}
              draftSyncTick={draftSyncTick}
              rejectedDrafts={rejectedDrafts}
              onRecoverRejected={onRecoverRejected}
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
              onLoadOlderHistory={onLoadOlderHistory}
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
function ChildHistory({root,ids,lang}:{root:string;ids:string[];lang:LanguageCode}) {
  const [selected,select]=useState("");
  const [page,setPage]=useState<WindowPageDTO>();
  const [failed,setFailed]=useState(false);
  useEffect(()=>{
    let current=true;
    if (selected) {
      void desktopApi.session.childWindow(root,selected)
        .then(value=>{if(current)setPage(value);})
        .catch(()=>{if(current)setFailed(true);});
    }
    return ()=>{current=false;};
  },[root,selected]);
  return <div className="max-h-[45%] overflow-auto border-b p-3 text-[12px]">
    <div className="mb-2 font-medium">{t(lang,"chat.children")}</div>
    <div className="flex flex-wrap gap-1">{ids.map(sid=>
      <button type="button" className="calm-ctl rounded border px-2 py-1" key={sid} aria-expanded={selected===sid}
        onClick={()=>{setPage(undefined);setFailed(false);select(selected===sid?"":sid);}}>{sid}</button>)}</div>
    {failed && <p role="alert">{t(lang,"chat.children.error")}</p>}
    {page?.turns?.slice(-3).map(turn=><div key={turn.turnSeq} className="mt-2 whitespace-pre-wrap break-words">
      <strong>{turn.turnSeq} · {turn.modelId}</strong>
      {[...(turn.userBlocks ?? []),...(turn.assistantBlocks ?? [])].map((block,i)=>
        <p key={i}>{block.text ?? block.brief ?? block.toolName}</p>)}
    </div>)}
  </div>;
}
