import { type CSSProperties, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { AnimatePresence, motion } from "motion/react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  ChevronRight,
  Circle,
  CircleDot,
  Copy,
  ExternalLink,
  FileCode2,
  GitCompare,
  Globe,
  ListTodo,
  Maximize2,
  PanelRightClose,
  Play,
  RotateCcw,
  RotateCw,
  Upload,
  Volume2,
  X,
} from "lucide-react";
import { marked } from "marked";
import type {
  AgentSeat,
  DiffAttachment,
  LanguageCode,
  PermissionMode,
  ProviderSummary,
  RightPanelTab,
  SessionRecord,
  SessionRunState,
  WorkspaceFile,
  WorkspaceMode,
} from "../bridge/types";
import { t } from "../bridge/locale";
import { formatCompactTokens } from "../bridge/format";
import { HighlightedSource } from "./CodeBlock";
import { ChatStream } from "./ChatStream";
import { StarlightConstellation } from "./StarlightConstellation";
import { ModelBackdropLogo, SubAgentAvatar } from "./AnimeSilhouetteAvatar";

interface AAFManifestLive {
  available: boolean;
  packId?: string;
  name?: string;
  strollEnabled?: boolean;
  topPeekDisabled?: boolean;
  states?: Record<SessionRunState | "done", string>;
  peeks?: {
    side?: string[];
    bottom?: string;
  };
  fallbackImage?: string;
}

interface RightPanelProps {
  lang: LanguageCode;
  width: number;
  resolvedTheme: "light" | "dark";
  reducedMotion: boolean;
  hiddenModels: string[];
  compactAt: number;
  compactAuto: boolean;
  workspaceMode: WorkspaceMode;
  activeTab: RightPanelTab;
  agents: AgentSeat[];
  focusedAgentId: string;
  activeFile: WorkspaceFile;
  files: WorkspaceFile[];
  session: SessionRecord;
  sessions: SessionRecord[];
  providers: ProviderSummary[];
  composerSeed?: string;
  onClearComposerSeed?: () => void;
  onChangeTab: (tab: RightPanelTab) => void;
  onCollapse: () => void;
  onFocusAgent: (id: string) => void;
  onUpdateAgentPack: (agentId: string, patch: Partial<AgentSeat["pack"]>) => void;
  onResetAgentPack: (agentId: string) => void;
  onSelectFile: (path: string) => void;
  onSelectSession?: (id: string) => void;
  onOpenInPro: (path: string) => void;
  onOpenProviderSettings: () => void;
  onSendMessage: (text: string, attachments?: Array<{ name: string; sizeLabel: string }>) => void;
  onApproveDiff: (diffId: string) => void;
  onChangeModel: (model: string) => void;
  onChangeEffort: (effort: string) => void;
  onChangePermission: (mode: PermissionMode) => void;
  onTogglePlanStep?: (stepId: string) => void;
}

// Smooth YCbCr chroma-key matching AgentAvatarFramework/platform/windows/compositor.go
function smoothstep(edge0: number, edge1: number, x: number): number {
  const t = Math.max(0, Math.min(1, (x - edge0) / (edge1 - edge0)));
  return t * t * (3 - 2 * t);
}

const STAGE_SNOW_MOTES = [
  { left: "14%", top: "6%", size: 3.5, dur: "14s", delay: "0s" },
  { left: "28%", top: "12%", size: 2.5, dur: "16.5s", delay: "3.2s" },
  { left: "71%", top: "8%", size: 3.0, dur: "15s", delay: "1.8s" },
  { left: "86%", top: "14%", size: 2.5, dur: "17.5s", delay: "5.4s" },
  { left: "42%", top: "4%", size: 2.2, dur: "13.8s", delay: "7.1s" },
  { left: "63%", top: "11%", size: 2.8, dur: "15.8s", delay: "9.2s" },
];

export function RightPanel({
  lang,
  width,
  resolvedTheme,
  reducedMotion,
  hiddenModels,
  compactAt,
  compactAuto,
  workspaceMode,
  activeTab,
  agents,
  focusedAgentId,
  activeFile,
  files,
  session,
  sessions,
  providers,
  composerSeed,
  onClearComposerSeed,
  onChangeTab,
  onCollapse,
  onFocusAgent,
  onUpdateAgentPack,
  onResetAgentPack,
  onSelectFile,
  onSelectSession,
  onOpenInPro,
  onOpenProviderSettings,
  onSendMessage,
  onApproveDiff,
  onChangeModel,
  onChangeEffort,
  onChangePermission,
  onTogglePlanStep,
}: RightPanelProps) {
  const [expandedStage, setExpandedStage] = useState(false);
  const [swapModalOpen, setSwapModalOpen] = useState(false);
  const [sweepingId, setSweepingId] = useState("");
  const [pulseSeq, setPulseSeq] = useState(0);
  const [dragHover, setDragHover] = useState(false);
  const [starfieldOn, setStarfieldOn] = useState(true);
  const [chromaKeyOn, setChromaKeyOn] = useState(false);
  const [hoveredStarId, setHoveredStarId] = useState<string | null>(null);
  const [aafManifest, setAafManifest] = useState<AAFManifestLive | null>(null);
  const [peekMode, setPeekMode] = useState<"none" | "left" | "right" | "bottom">("none");
  const [stageMenu, setStageMenu] = useState<{ x: number; y: number } | null>(null);
  const [copiedPath, setCopiedPath] = useState(false);
  const [browserHistory, setBrowserHistory] = useState<string[]>(["wittyworkgo://preview"]);
  const [browserIdx, setBrowserIdx] = useState(0);
  const [browserInput, setBrowserInput] = useState("wittyworkgo://preview");
  const [browserReloadKey, setBrowserReloadKey] = useState(0);

  const stageFileRef = useRef<HTMLInputElement>(null);
  const avatarFileRef = useRef<HTMLInputElement>(null);
  const voiceFileRef = useRef<HTMLInputElement>(null);
  const audioRef = useRef<HTMLAudioElement>(null);
  const chromaCanvasRef = useRef<HTMLCanvasElement>(null);
  const chromaVideoRef = useRef<HTMLVideoElement>(null);
  const chromaImgRef = useRef<HTMLImageElement>(null);
  const chromaRafRef = useRef<number>(0);
  const stageMenuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!stageMenu) return;
    const onDown = (e: MouseEvent) => {
      if (stageMenuRef.current && !stageMenuRef.current.contains(e.target as Node)) {
        setStageMenu(null);
      }
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") setStageMenu(null);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onEsc);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onEsc);
    };
  }, [stageMenu]);

  // Discover real local AAF pack (/aaf-live/manifest.json) for genuine green-screen state streaming (#9, #12)
  useEffect(() => {
    let cancelled = false;
    fetch("./aaf-live/manifest.json")
      .then((res) => (res.ok ? (res.json() as Promise<AAFManifestLive>) : { available: false }))
      .then((data) => {
        if (!cancelled && data?.available) {
          setAafManifest(data);
          setChromaKeyOn(true);
        }
      })
      .catch(() => {
        // Standalone build without local AAF runtime falls back cleanly to iris_alpha.png
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const mainAgent = agents.find((a) => a.group === "main") ?? agents[0];
  const focusedAgent = agents.find((a) => a.id === focusedAgentId) ?? mainAgent;
  const rawCoders = agents.filter((a) => a.group === "coders");
  const rawVerifiers = agents.filter((a) => a.group === "verifiers");

  // #2 True Global AAF Session Handler: aggregates across ALL sessions & targets the highest-priority session
  const errorSessions = sessions.filter((s) => s.runState === "error");
  const askingSessions = sessions.filter((s) => s.runState === "asking");
  const workingSessions = sessions.filter((s) => s.runState === "working");
  const prioritySession =
    errorSessions[0] ?? askingSessions[0] ?? workingSessions[0] ?? session;
  const globalRunState: SessionRunState =
    errorSessions.length > 0
      ? "error"
      : askingSessions.length > 0
        ? "asking"
        : workingSessions.length > 0
          ? "working"
          : sessions.some((s) => s.runState === "done")
            ? "done"
            : session.runState;
  // Pure Global Handler: Iris mirrors overall system urgency across sessions
  const aafEffectiveState: SessionRunState = globalRunState;

  // #4 Sync Sub-Agent statuses accurately with active problem (Asking -> Amber, Error -> Red, Working -> Running)
  const coders: AgentSeat[] =
    session.runState === "error"
      ? rawCoders.map((ag, idx) =>
          idx === 1 ? { ...ag, status: "error", activity: "HTTP 502 · Upstream" } : { ...ag, status: "idle" },
        )
      : session.runState === "working"
        ? rawCoders.map((ag, idx) =>
            idx === 0 ? { ...ag, status: "running", activity: "Editing shard.go" } : ag,
          )
        : rawCoders;
  const verifiers: AgentSeat[] =
    session.runState === "asking"
      ? rawVerifiers.map((ag, idx) =>
          idx === 0 ? { ...ag, status: "asking", activity: "Awaiting confirm" } : ag,
        )
      : session.runState === "error"
        ? rawVerifiers.map((ag, idx) =>
            idx === 0 ? { ...ag, status: "idle", activity: "Halted on error" } : ag,
          )
        : rawVerifiers;
  const subAgents = [...coders, ...verifiers];
  const totalAgentsCount = subAgents.length + 1;

  const codersRunning = coders.some((a) => a.status === "running");
  const codersAsking = coders.some((a) => a.status === "asking");
  const codersError = coders.some((a) => a.status === "error");
  const verifiersRunning = verifiers.some((a) => a.status === "running");
  const verifiersAsking = verifiers.some((a) => a.status === "asking");
  const verifiersError = verifiers.some((a) => a.status === "error");

  const useLiveAafForFocused =
    Boolean(aafManifest?.available) &&
    focusedAgent.id === mainAgent.id &&
    focusedAgent.pack.stageUrl === "./iris_alpha.png";

  const activePeekSrc =
    peekMode === "bottom"
      ? aafManifest?.peeks?.bottom
      : peekMode === "left" || peekMode === "right"
        ? aafManifest?.peeks?.side?.[peekMode === "left" ? 0 : 1]
        : undefined;

  const resolvedStageSrc = useLiveAafForFocused
    ? activePeekSrc ||
      aafManifest?.states?.[aafEffectiveState] ||
      aafManifest?.states?.idle ||
      focusedAgent.pack.stageUrl
    : focusedAgent.pack.stageUrl;

  const resolvedStageKind: "image" | "video" =
    useLiveAafForFocused && /\.(mp4|webm)$/i.test(resolvedStageSrc)
      ? "video"
      : focusedAgent.pack.stageKind;

  const isChromaActive = chromaKeyOn || (useLiveAafForFocused && resolvedStageSrc.includes("green_"));

  const triggerAgentFocus = (id: string) => {
    onFocusAgent(id);
    setPeekMode("none");
    setSweepingId("");
    requestAnimationFrame(() => setSweepingId(id));
    setPulseSeq((n) => n + 1);
  };

  const handleMediaDropOrPick = (file: File, slot: "stage" | "avatar" | "voice") => {
    const url = URL.createObjectURL(file);
    if (slot === "stage") {
      const isVideo = file.type.startsWith("video/") || /\.(webm|mp4|mov)$/i.test(file.name);
      if (/green/i.test(file.name)) {
        setChromaKeyOn(true);
      }
      onUpdateAgentPack(focusedAgent.id, {
        stageUrl: url,
        stageKind: isVideo ? "video" : "image",
        motionLabel: file.name,
      });
    } else if (slot === "avatar") {
      onUpdateAgentPack(focusedAgent.id, { avatarUrl: url });
    } else {
      onUpdateAgentPack(focusedAgent.id, { voiceUrl: url, voiceName: file.name });
    }
  };

  const drawChromaFrame = (source: HTMLVideoElement | HTMLImageElement) => {
    const canvas = chromaCanvasRef.current;
    if (!canvas) return;
    const sw = source instanceof HTMLVideoElement ? source.videoWidth : source.naturalWidth;
    const sh = source instanceof HTMLVideoElement ? source.videoHeight : source.naturalHeight;
    if (!sw || !sh) return;
    // Scale down large 1080p frames nicely to stage resolution (~480px wide) for effortless 60fps CPU chroma-key
    const scale = sw > 480 ? 480 / sw : 1;
    const dw = Math.round(sw * scale);
    const dh = Math.round(sh * scale);
    if (canvas.width !== dw || canvas.height !== dh) {
      canvas.width = dw;
      canvas.height = dh;
    }
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    if (!ctx) return;
    ctx.drawImage(source, 0, 0, dw, dh);
    const frame = ctx.getImageData(0, 0, dw, dh);
    const d = frame.data;
    for (let i = 0; i < d.length; i += 4) {
      const r = d[i] / 255;
      const g = d[i + 1] / 255;
      const b = d[i + 2] / 255;
      const maxRB = r > b ? r : b;
      const gDom = g - maxRB;
      if (gDom <= -0.04) continue;

      const cb = -0.168736 * r - 0.331264 * g + 0.5 * b;
      const cr = 0.5 * r - 0.418688 * g - 0.081312 * b;
      const dcb = cb + 0.331264;
      const dcr = cr + 0.418688;
      const distSq = dcb * dcb + dcr * dcr;

      if (distSq >= 0.2116) {
        if (g > maxRB) {
          const spill = g - maxRB;
          d[i + 1] = Math.round((maxRB + spill * 0.06) * 255);
        }
        continue;
      }

      const dist = Math.sqrt(distSq);
      let alpha = Math.max(smoothstep(0.26, 0.46, dist), (1 - smoothstep(0.05, 0.24, gDom)) * 0.94);
      if (gDom > 0.10 && dist < 0.36) {
        alpha *= 1 - smoothstep(0.10, 0.22, gDom) * (1 - smoothstep(0.24, 0.36, dist));
      }
      if (alpha < 0.92) alpha = smoothstep(0.08, 0.92, alpha);
      if (alpha <= 0.015) {
        d[i + 3] = 0;
        continue;
      }
      d[i + 3] = Math.round(Math.min(1, alpha) * 255);
      if (g > maxRB) {
        d[i + 1] = Math.round((maxRB + (g - maxRB) * 0.04) * 255);
      }
    }
    ctx.putImageData(frame, 0, 0);
  };

  useEffect(() => {
    return () => {
      if (chromaRafRef.current) cancelAnimationFrame(chromaRafRef.current);
    };
  }, []);

  const playVoice = () => {
    if (focusedAgent.pack.voiceUrl && audioRef.current) {
      audioRef.current.currentTime = 0;
      audioRef.current.play().catch(() => {});
    }
  };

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

  const stageStateBg =
    aafEffectiveState === "error"
      ? resolvedTheme === "dark"
        ? "radial-gradient(ellipse 84% 72% at 50% 42%, rgba(209, 59, 75, 0.28) 0%, rgba(127, 29, 29, 0.16) 56%, var(--bg-card-soft) 100%)"
        : "radial-gradient(ellipse 84% 72% at 50% 42%, rgba(239, 68, 68, 0.16) 0%, rgba(254, 226, 226, 0.42) 56%, var(--bg-card-soft) 100%)"
      : aafEffectiveState === "asking"
        ? resolvedTheme === "dark"
          ? "radial-gradient(ellipse 84% 72% at 50% 42%, rgba(245, 158, 11, 0.24) 0%, rgba(120, 53, 15, 0.16) 56%, var(--bg-card-soft) 100%)"
          : "radial-gradient(ellipse 84% 72% at 50% 42%, rgba(245, 158, 11, 0.17) 0%, rgba(254, 243, 199, 0.46) 56%, var(--bg-card-soft) 100%)"
        : "var(--bg-card-soft)";

  const stageStateBorder = dragHover
    ? "var(--accent)"
    : aafEffectiveState === "error"
      ? "rgba(209, 59, 75, 0.52)"
      : aafEffectiveState === "asking"
        ? "rgba(245, 158, 11, 0.52)"
        : "var(--border)";

  const overheadBubbleMeta =
    aafEffectiveState === "error"
      ? {
          color: "#D13B4B",
          bg: resolvedTheme === "dark" ? "rgba(38, 16, 22, 0.90)" : "rgba(255, 241, 242, 0.96)",
          border: "rgba(209, 59, 75, 0.48)",
          label:
            lang === "zh-CN"
              ? `⚡ ${errorSessions.length} 异常 · ${prioritySession.title}`
              : `⚡ ${errorSessions.length} Error · ${prioritySession.title}`,
        }
      : aafEffectiveState === "asking"
        ? {
            color: "#D97706",
            bg: resolvedTheme === "dark" ? "rgba(36, 26, 12, 0.90)" : "rgba(255, 251, 235, 0.96)",
            border: "rgba(245, 158, 11, 0.48)",
            label:
              lang === "zh-CN"
                ? `? ${askingSessions.length} 待确认 · ${prioritySession.title}`
                : `? ${askingSessions.length} Asking · ${prioritySession.title}`,
          }
        : aafEffectiveState === "working"
          ? {
              color: "#1A73E8",
              bg: resolvedTheme === "dark" ? "rgba(16, 24, 42, 0.90)" : "rgba(239, 246, 255, 0.96)",
              border: "rgba(26, 115, 232, 0.42)",
              label:
                lang === "zh-CN"
                  ? `✦ ${workingSessions.length} 运行中 · 全局调度`
                  : `✦ ${workingSessions.length} Working · Global`,
            }
          : aafEffectiveState === "done"
            ? {
                color: "#10A37F",
                bg: resolvedTheme === "dark" ? "rgba(12, 32, 26, 0.90)" : "rgba(236, 253, 245, 0.96)",
                border: "rgba(16, 163, 127, 0.42)",
                label: lang === "zh-CN" ? "✓ 全局任务已就绪" : "✓ All Sessions Verified",
              }
            : {
                color: "var(--text-secondary)",
                bg: "var(--stage-dock)",
                border: "var(--border)",
                label: lang === "zh-CN" ? "● 全局待命" : "● Global Standby",
              };

  // Window-frame perch alignment (#12/#13: NO stroll, NO top-perch — flush edge alignment for left/right/bottom!)
  const figureFrameClass =
    peekMode === "left"
      ? "items-end justify-start"
      : peekMode === "right"
        ? "items-end justify-end"
        : peekMode === "bottom"
          ? "items-end justify-center pb-0"
          : "items-end justify-center pt-5 pb-11";

  const figureEdgeOffsetStyle: CSSProperties =
    peekMode === "left"
      ? { transform: "translate(-22px, 10px)" }
      : peekMode === "right"
        ? { transform: "translate(22px, 10px) scaleX(-1)" }
        : peekMode === "bottom"
          ? { transform: "translateY(14px)" }
          : {};

  const renderStageFigure = (large = false) => (
    <div
      onContextMenu={(e) => {
        e.preventDefault();
        setStageMenu({ x: e.clientX, y: e.clientY });
      }}
      onDragOver={(e) => {
        e.preventDefault();
        setDragHover(true);
      }}
      onDragLeave={() => setDragHover(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragHover(false);
        const f = e.dataTransfer.files?.[0];
        if (f) {
          const isAudio = f.type.startsWith("audio/");
          handleMediaDropOrPick(f, isAudio ? "voice" : "stage");
        }
      }}
      className="relative flex w-full flex-1 flex-col items-center justify-end overflow-hidden rounded-[12px] border transition-all duration-300 select-none"
      style={{
        minHeight: large ? "72vh" : "240px",
        background: stageStateBg,
        borderColor: stageStateBorder,
        outline: dragHover ? "2px dashed var(--accent)" : "none",
      }}
    >
      {/* Dynamic Breathing Stage Backdrop Aura (#11 & #1 Error/Asking Tint) */}
      <div
        aria-hidden="true"
        className="stage-dynamic-aura pointer-events-none absolute inset-0 z-0"
        style={{
          background:
            aafEffectiveState === "error" || aafEffectiveState === "asking"
              ? stageStateBg
              : "var(--stage-aura)",
          opacity: 0.82,
        }}
      />

      {/* #1 Crimson Electrostatic Micro-Lightning Arcs when AAF is in ERROR state */}
      {aafEffectiveState === "error" && (
        <svg
          aria-hidden="true"
          viewBox="0 0 320 380"
          className="pointer-events-none absolute inset-0 z-[3] h-full w-full"
        >
          {[
            { d: "M 92 78 L 106 94 L 98 106 L 114 122", dur: "1.6s", delay: "0s" },
            { d: "M 228 84 L 214 102 L 222 114 L 204 134", dur: "2.1s", delay: "0.4s" },
            { d: "M 74 176 L 94 184 L 84 198 L 102 212", dur: "1.8s", delay: "0.9s" },
            { d: "M 244 190 L 224 202 L 234 214 L 216 230", dur: "2.3s", delay: "0.2s" },
            { d: "M 134 52 L 146 66 L 138 74 L 152 84", dur: "1.5s", delay: "1.1s" },
          ].map((arc, idx) => (
            <g key={`arc-${idx}`}>
              <path
                d={arc.d}
                fill="none"
                stroke="#EF4444"
                strokeWidth="2.2"
                strokeLinecap="round"
                strokeLinejoin="round"
                className="aaf-static-arc"
                style={
                  {
                    filter: "drop-shadow(0 0 5px rgba(239, 68, 68, 0.85))",
                    "--spark-dur": arc.dur,
                    "--spark-delay": arc.delay,
                  } as CSSProperties
                }
              />
              <path
                d={arc.d}
                fill="none"
                stroke="#FECACA"
                strokeWidth="0.9"
                strokeLinecap="round"
                strokeLinejoin="round"
                className="aaf-static-arc"
                style={
                  {
                    "--spark-dur": arc.dur,
                    "--spark-delay": arc.delay,
                  } as CSSProperties
                }
              />
            </g>
          ))}
        </svg>
      )}

      {/* #3 Clickable Overhead AAF Global Handler Thought Bubble (jumps to priority global session #2) */}
      {peekMode !== "bottom" && (
        <button
          type="button"
          onClick={() => onSelectSession?.(prioritySession.id)}
          title={lang === "zh-CN" ? `点击切换至 ${prioritySession.title}` : `Jump to ${prioritySession.title}`}
          className="absolute top-9 left-1/2 z-20 flex -translate-x-1/2 cursor-pointer flex-col items-center transition-opacity hover:opacity-90"
        >
          <div
            className="font-code inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[10.5px] font-semibold whitespace-nowrap"
            style={{
              background: overheadBubbleMeta.bg,
              borderColor: overheadBubbleMeta.border,
              color: overheadBubbleMeta.color,
              boxShadow: "var(--shadow-card)",
              backdropFilter: "blur(10px)",
            }}
          >
            <span
              className={`h-1.5 w-1.5 rounded-full ${
                aafEffectiveState === "working" || aafEffectiveState === "error" ? "animate-pulse" : ""
              }`}
              style={{ background: overheadBubbleMeta.color }}
            />
            <span>{overheadBubbleMeta.label}</span>
          </div>
          <span
            className="-mt-[1px] h-2 w-2 rotate-45 border-r border-b"
            style={{
              background: overheadBubbleMeta.bg,
              borderColor: overheadBubbleMeta.border,
            }}
          />
        </button>
      )}

      {/* Translucent Model Logo Watermark behind Iris (#3) */}
      <div className="pointer-events-none absolute inset-0 z-[1] flex items-center justify-center">
        <ModelBackdropLogo
          modelName={session.model}
          resolvedTheme={resolvedTheme}
          className="h-[215px] w-[215px] transition-all duration-500"
          style={{
            opacity: resolvedTheme === "dark" ? 0.22 : 0.16,
            transform: "translateY(-18px)",
          }}
        />
      </div>

      {/* SILKY 60FPS ORGANIC STARLIGHT CONSTELLATION + DYNAMIC PETAL/SNOW FALL (#2, #14, #15) */}
      {starfieldOn && (
        <>
          <StarlightConstellation
            subAgents={subAgents}
            focusedAgentId={focusedAgentId}
            hoveredAgentId={hoveredStarId}
            resolvedTheme={resolvedTheme}
            reducedMotion={reducedMotion}
            edgePerch={peekMode}
            onHoverAgent={setHoveredStarId}
            onSelectAgent={triggerAgentFocus}
          />
          <div className="pointer-events-none absolute inset-0 z-[1] overflow-hidden">
            {[
              { top: "6%", left: "78%", dur: "11.5s", delay: "0s" },
              { top: "12%", left: "18%", dur: "13.5s", delay: "3.8s" },
              { top: "18%", left: "86%", dur: "12.5s", delay: "7.2s" },
              { top: "9%", left: "34%", dur: "14.2s", delay: "5.4s" },
            ].map((pt, idx) => (
              <span
                key={`pt-${idx}`}
                className="iris-petal"
                style={
                  {
                    top: pt.top,
                    left: pt.left,
                    "--dur": pt.dur,
                    "--delay": pt.delay,
                  } as CSSProperties
                }
              />
            ))}
            {STAGE_SNOW_MOTES.map((mote, idx) => (
              <span
                key={`sm-${idx}`}
                className="stage-snow-mote"
                style={
                  {
                    left: mote.left,
                    top: mote.top,
                    width: mote.size,
                    height: mote.size,
                    "--dur": mote.dur,
                    "--delay": mote.delay,
                  } as CSSProperties
                }
              />
            ))}
          </div>
        </>
      )}

      {/* Top-Right HUD inside Stage ONLY (#7 removed "AAF · FULL-BODY · 4"!) */}
      <div className="absolute top-2.5 right-3 z-20 flex items-center gap-1.5 text-[11px]">
        {useLiveAafForFocused && (
          <span
            className="font-code inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px]"
            style={{
              background: "var(--stage-dock)",
              borderColor: "rgba(19, 138, 91, 0.34)",
              color: "var(--status-ok)",
              backdropFilter: "blur(10px)",
            }}
          >
            <span className="h-1.5 w-1.5 rounded-full" style={{ background: "var(--status-ok)" }} />
            AAF Live
          </span>
        )}
        <button
          type="button"
          onClick={() => setStarfieldOn((v) => !v)}
          className="font-code cursor-pointer rounded-full border px-2 py-0.5 transition-colors"
          style={{
            background: "var(--stage-dock)",
            borderColor: starfieldOn ? "var(--border-active)" : "var(--border)",
            color: starfieldOn ? "var(--accent-ink)" : "var(--text-secondary)",
            backdropFilter: "blur(10px)",
          }}
          title={t(lang, "aaf.starlight_title")}
        >
          {starfieldOn ? t(lang, "aaf.starlight_on") : t(lang, "aaf.starlight_off")}
        </button>
      </div>

      {/* LAYER 2 (MIDDLE, z-2): Double-Buffered Full-Body Transparent / Live AAF Chroma-Key Figure */}
      <AnimatePresence mode="wait">
        <motion.div
          key={`${focusedAgent.id}:${resolvedStageSrc}:${isChromaActive}:${peekMode}`}
          initial={{ opacity: 0, scale: 0.985 }}
          animate={{ opacity: 1, scale: 1 }}
          exit={{ opacity: 0, scale: 0.985 }}
          transition={{ duration: 0.24, ease: [0.22, 1, 0.36, 1] }}
          className={`pointer-events-none relative z-[2] flex h-full w-full transition-transform duration-300 ${figureFrameClass}`}
        >
          <div
            className="flex h-full w-full items-end justify-center"
            style={{
              justifyContent: peekMode === "left" ? "flex-start" : peekMode === "right" ? "flex-end" : "center",
              ...figureEdgeOffsetStyle,
            }}
          >
          {isChromaActive ? (
            <>
              <canvas
                ref={chromaCanvasRef}
                className="h-auto w-auto max-w-full object-contain object-bottom"
                style={{
                  maxHeight: large ? "68vh" : peekMode !== "none" ? "98%" : "92%",
                  filter: "drop-shadow(0 10px 20px rgba(15, 23, 42, 0.16))",
                }}
              />
              {resolvedStageKind === "video" ? (
                <video
                  ref={chromaVideoRef}
                  src={resolvedStageSrc}
                  autoPlay
                  loop
                  muted
                  playsInline
                  className="hidden"
                  onPlay={(e) => {
                    const v = e.currentTarget;
                    if (chromaRafRef.current) cancelAnimationFrame(chromaRafRef.current);
                    const step = () => {
                      if (v.paused || v.ended) return;
                      drawChromaFrame(v);
                      chromaRafRef.current = requestAnimationFrame(step);
                    };
                    chromaRafRef.current = requestAnimationFrame(step);
                  }}
                />
              ) : (
                <img
                  ref={chromaImgRef}
                  src={resolvedStageSrc}
                  alt=""
                  className="hidden"
                  onLoad={(e) => drawChromaFrame(e.currentTarget)}
                />
              )}
            </>
          ) : resolvedStageKind === "video" ? (
            <video
              src={resolvedStageSrc}
              autoPlay
              loop
              muted
              playsInline
              className="h-auto w-auto max-w-full object-contain object-bottom"
              style={{
                maxHeight: large ? "64vh" : "92%",
                filter: "drop-shadow(0 10px 20px rgba(15, 23, 42, 0.16))",
              }}
            />
          ) : (
            <img
              src={resolvedStageSrc}
              alt={focusedAgent.name}
              className="h-auto w-auto max-w-full object-contain object-bottom select-none"
              style={{
                maxHeight: large ? "68vh" : peekMode !== "none" ? "98%" : "92%",
                filter: "drop-shadow(0 10px 20px rgba(15, 23, 42, 0.16))",
              }}
            />
          )}
          </div>
        </motion.div>
      </AnimatePresence>

      {/* Subtle floor pedestal glow (hidden during flush edge-perch so frame touches cleanly #13) */}
      {peekMode === "none" && (
        <div
          className="pointer-events-none absolute bottom-10 left-1/2 z-[1] h-7 w-[220px] -translate-x-1/2 rounded-full"
          style={{ background: "var(--stage-pedestal)" }}
        />
      )}

      {/* Sleek Clean Glass Global Handler Dock (#1 Perch controls moved cleanly to right-click menu!) */}
      <div
        className={`absolute z-20 flex items-center justify-between gap-2 rounded-[9px] border px-3 py-1.5 ${
          peekMode === "bottom" ? "top-2.5 left-2.5" : "right-2.5 bottom-2.5 left-2.5"
        }`}
        style={{
          background: "var(--stage-dock)",
          borderColor: "var(--border)",
          boxShadow: "var(--shadow-card)",
          backdropFilter: "blur(14px)",
        }}
      >
        <div className="flex min-w-0 items-center gap-2">
          <span className="shrink-0 text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
            {focusedAgent.name}
          </span>
          {peekMode !== "bottom" && (
            <div className="font-code flex min-w-0 items-center gap-1.5 truncate text-[10.5px]">
              {errorSessions.length > 0 && (
                <button
                  type="button"
                  onClick={() => onSelectSession?.(errorSessions[0].id)}
                  className="cursor-pointer rounded px-1.5 py-0.5 font-semibold"
                  style={{ background: "rgba(209,59,75,0.14)", color: "#D13B4B" }}
                >
                  {errorSessions.length} Err
                </button>
              )}
              {askingSessions.length > 0 && (
                <button
                  type="button"
                  onClick={() => onSelectSession?.(askingSessions[0].id)}
                  className="cursor-pointer rounded px-1.5 py-0.5 font-semibold"
                  style={{ background: "rgba(245,158,11,0.16)", color: "#D97706" }}
                >
                  {askingSessions.length} Ask
                </button>
              )}
              {workingSessions.length > 0 && (
                <button
                  type="button"
                  onClick={() => onSelectSession?.(workingSessions[0].id)}
                  className="cursor-pointer rounded px-1.5 py-0.5 font-semibold"
                  style={{ background: "rgba(26,115,232,0.14)", color: "#1A73E8" }}
                >
                  {workingSessions.length} Run
                </button>
              )}
              <span className="hidden truncate sm:inline" style={{ color: "var(--text-faint)" }}>
                · Global Handler
              </span>
            </div>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          {focusedAgent.pack.voiceUrl && (
            <button
              type="button"
              title={t(lang, "aaf.modal.test_voice")}
              onClick={playVoice}
              className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded border"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                color: "var(--accent-ink)",
              }}
            >
              <Volume2 className="h-3 w-3" />
            </button>
          )}
          <button
            type="button"
            onClick={() => setSwapModalOpen(true)}
            className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-0.5 text-[11.5px] font-medium"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            {t(lang, "aaf.swap")}
          </button>
        </div>
      </div>
    </div>
  );

  const mainSelected = focusedAgentId === mainAgent.id;

  return (
    <>
      <aside
        className="flex h-full shrink-0 flex-col select-none"
        style={{
          width: `${width}px`,
          background: "var(--bg-rail)",
          backdropFilter: "blur(20px) saturate(130%)",
        }}
      >
        {/* Header tabs */}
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
                  className="inline-flex h-[40px] cursor-pointer items-center gap-1.5 border-b-2 text-[12.5px] transition-colors"
                  style={{
                    borderBottomColor: active ? "var(--accent)" : "transparent",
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
                </button>
              );
            })}
          </div>

          <div className="flex items-center gap-1" style={{ color: "var(--text-secondary)" }}>
            {activeTab === "team" && (
              <button
                type="button"
                title={t(lang, "right.expand")}
                onClick={() => setExpandedStage(true)}
                className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
              >
                <Maximize2 className="h-3.5 w-3.5" />
              </button>
            )}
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

        {/* BODY: TEAM VIEW — Exact 0.66 Stage / 0.34 Org Mindmap vertical split (#6 removed Dispatch Pulse, #4 continuous running flow) */}
        {activeTab === "team" && (
          <div className="flex min-h-0 flex-1 flex-col gap-2.5 overflow-hidden px-3.5 pt-3 pb-3">
            {/* TOP ZONE (0.66): Real AAF Stage + Model Backdrop + Starlight Constellation */}
            <div className="flex min-h-0 flex-[66] basis-0 flex-col">
              {renderStageFigure(false)}
            </div>

            {/* BOTTOM ZONE (0.34): Continuous Unbroken Top-Down Mindmap Circuit + Running Streaming Pulse */}
            <div className="flex min-h-0 flex-[34] basis-0 flex-col justify-center overflow-y-auto pt-1">
              <div>
                {/* LEVEL 1: Centered ROOT Main Node */}
                <div className="flex justify-center">
                  <button
                    type="button"
                    data-sweeping={sweepingId === mainAgent.id ? "true" : "false"}
                    onClick={() => triggerAgentFocus(mainAgent.id)}
                    className="calm-ctl select-sweep flex w-[78%] min-w-[260px] cursor-pointer items-center gap-2.5 rounded-[10px] border px-3 py-1.5 text-left"
                    style={{
                      background: mainSelected ? "var(--accent-tint)" : "var(--bg-card)",
                      borderColor: mainSelected ? "var(--border-active)" : "var(--border-strong)",
                      boxShadow: mainSelected
                        ? "inset 3px 0 0 var(--accent), var(--shadow-card)"
                        : "var(--shadow-card)",
                    }}
                  >
                    <SubAgentAvatar
                      src={mainAgent.pack.avatarUrl}
                      alt={mainAgent.name}
                      size={32}
                      borderColor="var(--accent)"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          {mainAgent.name} · Main
                        </span>
                        <div className="flex shrink-0 items-center gap-1">
                          <span
                            className="font-code rounded px-1.5 py-0.5 text-[9.5px] font-medium"
                            style={{ background: "var(--bg-card-soft)", color: "var(--text-secondary)" }}
                          >
                            {session.model || mainAgent.model}
                          </span>
                          <span
                            className="font-code rounded px-1.5 py-0.5 text-[9.5px] font-semibold"
                            style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                          >
                            ROOT
                          </span>
                        </div>
                      </div>
                      <div className="mt-0.5 flex items-center justify-between gap-2 text-[10.5px]" style={{ color: "var(--text-secondary)" }}>
                        <span className="flex min-w-0 items-center gap-1.5">
                          <span className="h-1.5 w-1.5 shrink-0 rounded-full" style={{ background: "var(--status-ok)" }} />
                          <span className="truncate">{mainAgent.activity}</span>
                        </span>
                        <span className="font-code shrink-0 tabular-nums" style={{ color: "var(--text-faint)" }}>
                          {formatCompactTokens(
                            session.usage.input +
                              session.usage.output +
                              (session.usage.cacheWrite ?? 0) +
                              session.usage.cacheRead,
                          )}
                        </span>
                      </div>
                    </div>
                  </button>
                </div>

                {/* UNBROKEN SINGLE-SVG ORTHOGONAL LIGHT-BAR CIRCUIT (continuous streaming light on running groups!) */}
                <div className="relative h-[22px] w-full shrink-0">
                  <svg
                    viewBox="0 0 400 28"
                    preserveAspectRatio="none"
                    className="block h-full w-full"
                    aria-hidden="true"
                  >
                    {/* Static base wires */}
                    <path
                      d="M 200 0 L 200 14 L 98 14 L 98 28"
                      fill="none"
                      stroke={codersError ? "var(--status-err)" : codersAsking ? "#F59E0B" : "var(--accent)"}
                      strokeOpacity={codersError || codersAsking ? "0.65" : "0.45"}
                      strokeWidth="2"
                      vectorEffect="non-scaling-stroke"
                    />
                    <path
                      d="M 200 0 L 200 14 L 302 14 L 302 28"
                      fill="none"
                      stroke={verifiersError ? "var(--status-err)" : verifiersAsking ? "#F59E0B" : "var(--status-ok)"}
                      strokeOpacity={verifiersError || verifiersAsking ? "0.65" : "0.52"}
                      strokeWidth="2"
                      vectorEffect="non-scaling-stroke"
                    />

                    {/* Continuous Running / Asking / Error Light Stream + Click Firing Pulse (#4) */}
                    <path
                      key={`mp-l-${pulseSeq}`}
                      pathLength={100}
                      d="M 200 0 L 200 14 L 98 14 L 98 28"
                      fill="none"
                      stroke={codersError ? "var(--status-err)" : codersAsking ? "#F59E0B" : "var(--accent)"}
                      strokeWidth="3"
                      strokeLinecap="square"
                      vectorEffect="non-scaling-stroke"
                      className={
                        codersRunning || codersError || codersAsking
                          ? "mindmap-pulse streaming"
                          : pulseSeq > 0
                            ? "mindmap-pulse firing"
                            : "mindmap-pulse"
                      }
                    />
                    <path
                      key={`mp-r-${pulseSeq}`}
                      pathLength={100}
                      d="M 200 0 L 200 14 L 302 14 L 302 28"
                      fill="none"
                      stroke={verifiersError ? "var(--status-err)" : verifiersAsking ? "#F59E0B" : "var(--status-ok)"}
                      strokeWidth="3"
                      strokeLinecap="square"
                      vectorEffect="non-scaling-stroke"
                      className={
                        verifiersRunning || verifiersError || verifiersAsking
                          ? "mindmap-pulse streaming"
                          : pulseSeq > 0
                            ? "mindmap-pulse firing"
                            : "mindmap-pulse"
                      }
                    />
                  </svg>
                  <span
                    aria-hidden="true"
                    className="pointer-events-none absolute top-1/2 left-1/2 h-[6px] w-[6px] -translate-x-1/2 -translate-y-1/2 rounded-full"
                    style={{
                      background: "var(--accent)",
                      boxShadow: "0 0 8px var(--accent-glow)",
                    }}
                  />
                </div>

                {/* LEVEL 2: Symmetric 2-Column Framed Mindmap Groups (#5 Anime Silhouette / Avatar, #4 Running & Error Border Glow!) */}
                <div className="grid grid-cols-2 gap-3">
                  {/* CODERS */}
                  <div
                    className="overflow-hidden rounded-[9px] border"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: codersError ? "rgba(209, 59, 75, 0.45)" : "var(--border)",
                    }}
                  >
                    <div
                      className={`lightbar-h ${codersRunning || codersError ? "lightbar-h-stream" : pulseSeq > 0 ? "lightbar-h-scan" : ""}`}
                      key={`hc-${pulseSeq}`}
                      style={{ borderRadius: 0 }}
                    >
                      <div
                        className="lightbar-h-fill"
                        style={{
                          borderRadius: 0,
                          background: codersError
                            ? "linear-gradient(90deg, transparent 0%, var(--status-err) 50%, transparent 100%)"
                            : "linear-gradient(90deg, transparent 0%, var(--accent) 50%, transparent 100%)",
                          boxShadow: codersError ? "0 0 8px rgba(209, 59, 75, 0.5)" : "0 0 8px var(--accent-glow)",
                        }}
                      />
                    </div>
                    <div className="space-y-1.5 p-2">
                      <div
                        className="flex items-center justify-between px-0.5 text-[10px] font-semibold tracking-[0.06em]"
                        style={{ color: "var(--text-secondary)" }}
                      >
                        <span>{t(lang, "group.coders")}</span>
                        <span className="font-code" style={{ color: codersError ? "var(--status-err)" : "var(--accent-ink)" }}>
                          {coders.length}
                        </span>
                      </div>
                      {coders.map((ag) => {
                        const selected = ag.id === focusedAgentId;
                        const running = ag.status === "running";
                        const isErr = ag.status === "error";
                        return (
                          <button
                            key={ag.id}
                            type="button"
                            data-sweeping={sweepingId === ag.id ? "true" : "false"}
                            onMouseEnter={() => setHoveredStarId(ag.id)}
                            onMouseLeave={() => setHoveredStarId(null)}
                            onClick={() => triggerAgentFocus(ag.id)}
                            className={`calm-ctl select-sweep ${
                              isErr ? "running-border-error" : running ? "running-border-blue" : ""
                            } flex w-full cursor-pointer items-center gap-2 rounded-[7px] border px-2 py-1.5 text-left`}
                            style={{
                              background: isErr
                                ? "var(--status-err-bg)"
                                : selected
                                  ? "var(--accent-tint)"
                                  : "var(--bg-card)",
                              borderColor: isErr
                                ? "rgba(209, 59, 75, 0.48)"
                                : selected
                                  ? "var(--border-active)"
                                  : "var(--border)",
                              boxShadow: isErr
                                ? "inset 3px 0 0 var(--status-err)"
                                : selected
                                  ? "inset 3px 0 0 var(--accent)"
                                  : "var(--shadow-card)",
                            }}
                          >
                            <SubAgentAvatar
                              src={ag.pack.avatarUrl}
                              alt={ag.name}
                              size={26}
                              active={selected || ag.status === "active" || running || isErr}
                              borderColor={isErr ? "var(--status-err)" : selected ? "var(--border-active)" : undefined}
                            />
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center justify-between gap-1">
                                <span className="truncate text-[11.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                  {ag.name}
                                </span>
                                {isErr && (
                                  <span
                                    className="font-code shrink-0 rounded px-1 text-[9px] font-semibold"
                                    style={{ background: "rgba(209, 59, 75, 0.16)", color: "#D13B4B" }}
                                  >
                                    ERR
                                  </span>
                                )}
                              </div>
                              <div className="flex items-center gap-1.5 truncate text-[10px]" style={{ color: isErr ? "var(--status-err)" : "var(--text-secondary)" }}>
                                <span
                                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${running || isErr ? "animate-pulse" : ""}`}
                                  style={{
                                    background: isErr
                                      ? "#D13B4B"
                                      : ag.status === "active" || running
                                        ? "var(--accent)"
                                        : "var(--text-faint)",
                                  }}
                                />
                                <span className="truncate">{ag.activity}</span>
                              </div>
                              <div
                                className="font-code mt-0.5 flex items-center justify-between gap-1 text-[9.5px] tabular-nums"
                                style={{ color: "var(--text-faint)" }}
                              >
                                <span className="truncate">{ag.model}</span>
                                <span className="shrink-0">{formatCompactTokens(ag.tokensUsed ?? 0)}</span>
                              </div>
                            </div>
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  {/* VERIFIERS */}
                  <div
                    className="overflow-hidden rounded-[9px] border"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: verifiersError
                        ? "rgba(209, 59, 75, 0.45)"
                        : verifiersAsking
                          ? "rgba(245, 158, 11, 0.5)"
                          : "var(--border)",
                    }}
                  >
                    <div
                      className={`lightbar-h ${verifiersRunning || verifiersError || verifiersAsking ? "lightbar-h-stream" : pulseSeq > 0 ? "lightbar-h-scan" : ""}`}
                      key={`hv-${pulseSeq}`}
                      style={{ borderRadius: 0 }}
                    >
                      <div
                        className="lightbar-h-fill"
                        style={{
                          borderRadius: 0,
                          background: verifiersError
                            ? "linear-gradient(90deg, transparent 0%, var(--status-err) 50%, transparent 100%)"
                            : verifiersAsking
                              ? "linear-gradient(90deg, transparent 0%, #F59E0B 50%, transparent 100%)"
                              : "linear-gradient(90deg, transparent 0%, var(--status-ok) 50%, transparent 100%)",
                          boxShadow: verifiersError
                            ? "0 0 8px rgba(209, 59, 75, 0.5)"
                            : verifiersAsking
                              ? "0 0 8px rgba(245, 158, 11, 0.5)"
                              : "0 0 8px var(--status-ok-glow)",
                        }}
                      />
                    </div>
                    <div className="space-y-1.5 p-2">
                      <div
                        className="flex items-center justify-between px-0.5 text-[10px] font-semibold tracking-[0.06em]"
                        style={{ color: "var(--text-secondary)" }}
                      >
                        <span>{t(lang, "group.verifiers")}</span>
                        <span
                          className="font-code"
                          style={{
                            color: verifiersError
                              ? "var(--status-err)"
                              : verifiersAsking
                                ? "#D97706"
                                : "var(--status-ok)",
                          }}
                        >
                          {verifiers.length}
                        </span>
                      </div>
                      {verifiers.map((ag) => {
                        const selected = ag.id === focusedAgentId;
                        const running = ag.status === "running";
                        const asking = ag.status === "asking";
                        const isErr = ag.status === "error";
                        return (
                          <button
                            key={ag.id}
                            type="button"
                            data-sweeping={sweepingId === ag.id ? "true" : "false"}
                            onMouseEnter={() => setHoveredStarId(ag.id)}
                            onMouseLeave={() => setHoveredStarId(null)}
                            onClick={() => triggerAgentFocus(ag.id)}
                            className={`calm-ctl select-sweep ${
                              isErr
                                ? "running-border-error"
                                : asking
                                  ? "running-border-asking"
                                  : running
                                    ? "running-border"
                                    : ""
                            } flex w-full cursor-pointer items-center gap-2 rounded-[7px] border px-2 py-1.5 text-left`}
                            style={{
                              background: isErr
                                ? "var(--status-err-bg)"
                                : asking
                                  ? resolvedTheme === "dark"
                                    ? "rgba(245, 158, 11, 0.14)"
                                    : "rgba(255, 251, 235, 0.92)"
                                  : selected || running
                                    ? "var(--status-ok-bg)"
                                    : "var(--bg-card)",
                              borderColor: isErr
                                ? "rgba(209, 59, 75, 0.48)"
                                : asking
                                  ? "rgba(245, 158, 11, 0.55)"
                                  : selected || running
                                    ? "rgba(16, 185, 129, 0.5)"
                                    : "var(--border)",
                              boxShadow: isErr
                                ? "inset 3px 0 0 var(--status-err)"
                                : asking
                                  ? "inset 3px 0 0 #F59E0B"
                                  : selected || running
                                    ? "inset 3px 0 0 var(--status-ok)"
                                    : "var(--shadow-card)",
                            }}
                          >
                            <SubAgentAvatar
                              src={ag.pack.avatarUrl}
                              alt={ag.name}
                              size={26}
                              active={selected || running || asking || isErr}
                              borderColor={
                                isErr
                                  ? "var(--status-err)"
                                  : asking
                                    ? "#F59E0B"
                                    : running
                                      ? "var(--status-ok)"
                                      : undefined
                              }
                            />
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center justify-between gap-1">
                                <span className="truncate text-[11.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                  {ag.name}
                                </span>
                                {isErr ? (
                                  <span
                                    className="font-code shrink-0 rounded px-1 text-[9px] font-semibold"
                                    style={{ background: "rgba(209, 59, 75, 0.16)", color: "#D13B4B" }}
                                  >
                                    ERR
                                  </span>
                                ) : asking ? (
                                  <span
                                    className="font-code shrink-0 rounded px-1 text-[9px] font-semibold"
                                    style={{ background: "rgba(245, 158, 11, 0.18)", color: "#D97706" }}
                                  >
                                    ASK
                                  </span>
                                ) : running ? (
                                  <span
                                    className="font-code shrink-0 rounded px-1 text-[9px] font-semibold"
                                    style={{ background: "rgba(16, 185, 129, 0.16)", color: "var(--status-ok)" }}
                                  >
                                    RUN
                                  </span>
                                ) : null}
                              </div>
                              <div
                                className="flex items-center gap-1.5 truncate text-[10px]"
                                style={{
                                  color: isErr ? "var(--status-err)" : asking ? "#D97706" : "var(--text-secondary)",
                                }}
                              >
                                <span
                                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${running || isErr || asking ? "animate-pulse" : ""}`}
                                  style={{
                                    background: isErr
                                      ? "#D13B4B"
                                      : asking
                                        ? "#F59E0B"
                                        : running
                                          ? "var(--status-ok)"
                                          : "var(--text-faint)",
                                  }}
                                />
                                <span className="truncate">{ag.activity}</span>
                              </div>
                              <div
                                className="font-code mt-0.5 flex items-center justify-between gap-1 text-[9.5px] tabular-nums"
                                style={{ color: "var(--text-faint)" }}
                              >
                                <span className="truncate">{ag.model}</span>
                                <span className="shrink-0">{formatCompactTokens(ag.tokensUsed ?? 0)}</span>
                              </div>
                            </div>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}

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
                <select
                  value={activeFile.path}
                  onChange={(e) => onSelectFile(e.target.value)}
                  className="font-code max-w-[140px] cursor-pointer rounded border px-2 py-1 text-[11px]"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                >
                  {files.map((f) => (
                    <option key={f.path} value={f.path}>
                      {f.path}
                    </option>
                  ))}
                </select>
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
                      <div className="font-code overflow-x-auto text-[11.5px] leading-[1.6]">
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
      </aside>

      <audio ref={audioRef} src={focusedAgent.pack.voiceUrl} className="hidden" />

      {/* SWAP AAF AVATAR PACK MODAL */}
      <AnimatePresence>
        {swapModalOpen && (
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs"
            onClick={() => setSwapModalOpen(false)}
          >
            <motion.div
              initial={{ opacity: 0, scale: 0.96, y: 8 }}
              animate={{ opacity: 1, scale: 1, y: 0 }}
              exit={{ opacity: 0, scale: 0.96, y: 8 }}
              transition={{ duration: 0.22, ease: [0.22, 1, 0.36, 1] }}
              onClick={(e) => e.stopPropagation()}
              className="w-full max-w-md rounded-xl border p-5"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
              }}
            >
              <div className="flex items-center justify-between pb-2">
                <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {t(lang, "aaf.modal.title", { name: focusedAgent.name })}
                </h3>
                <button
                  type="button"
                  onClick={() => setSwapModalOpen(false)}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
              <p className="mb-4 text-[12.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                {t(lang, "aaf.modal.desc")}
              </p>

              <div className="space-y-2.5 text-[12.5px]">
                <button
                  type="button"
                  onClick={() => stageFileRef.current?.click()}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-lg border px-3.5 py-2.5"
                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                >
                  <span className="flex items-center gap-2 font-medium" style={{ color: "var(--text-primary)" }}>
                    <Upload className="h-4 w-4" style={{ color: "var(--accent)" }} />
                    {t(lang, "aaf.modal.image_video")}
                  </span>
                  <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                    {focusedAgent.pack.motionLabel}
                  </span>
                </button>
                <input
                  ref={stageFileRef}
                  type="file"
                  accept="image/*,video/webm,video/mp4"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) handleMediaDropOrPick(f, "stage");
                  }}
                />

                <button
                  type="button"
                  onClick={() => avatarFileRef.current?.click()}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-lg border px-3.5 py-2.5"
                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                >
                  <span className="flex items-center gap-2 font-medium" style={{ color: "var(--text-primary)" }}>
                    <Upload className="h-4 w-4" style={{ color: "var(--accent)" }} />
                    {t(lang, "aaf.modal.avatar")}
                  </span>
                  <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                    avatar.gif
                  </span>
                </button>
                <input
                  ref={avatarFileRef}
                  type="file"
                  accept="image/*"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) handleMediaDropOrPick(f, "avatar");
                  }}
                />

                <label
                  className="flex cursor-pointer items-center justify-between rounded-lg border px-3.5 py-2.5"
                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                >
                  <div>
                    <div className="font-medium" style={{ color: "var(--text-primary)" }}>
                      Green-Screen Chroma Key (AAF `green_*.mp4`)
                    </div>
                    <div className="text-[11px]" style={{ color: "var(--text-faint)" }}>
                      Key out `#00FF00` background live over the Starlight stage
                    </div>
                  </div>
                  <input
                    type="checkbox"
                    checked={chromaKeyOn}
                    onChange={(e) => setChromaKeyOn(e.target.checked)}
                    className="h-4 w-4 cursor-pointer accent-[var(--accent)]"
                  />
                </label>

                <div
                  className="flex items-center justify-between rounded-lg border px-3.5 py-2"
                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                >
                  <button
                    type="button"
                    onClick={() => voiceFileRef.current?.click()}
                    className="flex flex-1 cursor-pointer items-center gap-2 text-left font-medium"
                    style={{ color: "var(--text-primary)" }}
                  >
                    <Upload className="h-4 w-4" style={{ color: "var(--accent)" }} />
                    <span>{t(lang, "aaf.modal.voice")}</span>
                  </button>
                  {focusedAgent.pack.voiceUrl && (
                    <button
                      type="button"
                      onClick={playVoice}
                      className="inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-[11.5px] font-medium"
                      style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                    >
                      <Play className="h-3 w-3" />
                      {t(lang, "aaf.modal.test_voice")}
                    </button>
                  )}
                  <input
                    ref={voiceFileRef}
                    type="file"
                    accept="audio/*"
                    className="hidden"
                    onChange={(e) => {
                      const f = e.target.files?.[0];
                      if (f) handleMediaDropOrPick(f, "voice");
                    }}
                  />
                </div>
              </div>

              <div className="mt-5 flex items-center justify-between">
                <button
                  type="button"
                  onClick={() => onResetAgentPack(focusedAgent.id)}
                  className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-3 py-1.5 text-[12px]"
                  style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  {t(lang, "aaf.modal.reset")}
                </button>
                <button
                  type="button"
                  onClick={() => setSwapModalOpen(false)}
                  className="cursor-pointer rounded-md px-4 py-1.5 text-[12px] font-semibold"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {t(lang, "aaf.modal.close")}
                </button>
              </div>
            </motion.div>
          </motion.div>
        )}
      </AnimatePresence>

      {/* EXPANDED FULL-HEIGHT AAF STAGE OVERLAY */}
      <AnimatePresence>
        {expandedStage && (
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-6 backdrop-blur-sm"
            onClick={() => setExpandedStage(false)}
          >
            <motion.div
              initial={{ opacity: 0, scale: 0.96 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: 0.96 }}
              transition={{ duration: 0.24, ease: [0.22, 1, 0.36, 1] }}
              onClick={(e) => e.stopPropagation()}
              className="flex h-[84vh] w-full max-w-3xl flex-col rounded-2xl border p-5"
              style={{
                background: "var(--bg-rail)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
              }}
            >
              <div className="mb-3 flex items-center justify-between">
                <span className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {focusedAgent.name} · {focusedAgent.roleLabel}
                </span>
                <button
                  type="button"
                  onClick={() => setExpandedStage(false)}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
              {renderStageFigure(true)}
            </motion.div>
          </motion.div>
        )}
      </AnimatePresence>

      {/* #1 AAF Stage Right-Click Perch & Companion Context Menu (via Portal z-[120]) */}
      {stageMenu &&
        createPortal(
          <div
            ref={stageMenuRef}
            className="fixed z-[120] w-48 rounded-[9px] border p-1 shadow-lg select-none"
            style={{
              left: Math.min(stageMenu.x, (typeof window !== "undefined" ? window.innerWidth : 1600) - 208),
              top: Math.min(stageMenu.y, (typeof window !== "undefined" ? window.innerHeight : 900) - 230),
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(16px)",
            }}
          >
            <div
              className="font-code border-b px-2.5 py-1 text-[10px] font-semibold uppercase"
              style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
            >
              {lang === "zh-CN" ? "AAF 贴边位置" : "AAF Stage Perch"}
            </div>
            {(
              [
                { id: "none", zh: "居中展示 (Center)", en: "Center Stage" },
                { id: "left", zh: "左侧贴边 (Left)", en: "Left Edge Perch" },
                { id: "right", zh: "右侧贴边 (Right)", en: "Right Edge Perch" },
                { id: "bottom", zh: "底部趴边 (Bottom)", en: "Bottom Perch" },
              ] as const
            ).map((opt) => (
              <button
                key={opt.id}
                type="button"
                onClick={() => {
                  setPeekMode(opt.id);
                  setStageMenu(null);
                }}
                className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                style={{
                  background: peekMode === opt.id ? "var(--accent-tint)" : "transparent",
                  color: peekMode === opt.id ? "var(--accent-ink)" : "var(--text-primary)",
                  fontWeight: peekMode === opt.id ? 600 : 450,
                }}
              >
                <span>{lang === "zh-CN" ? opt.zh : opt.en}</span>
                {peekMode === opt.id && <Check className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />}
              </button>
            ))}
            <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
            <button
              type="button"
              onClick={() => {
                setStarfieldOn((v) => !v);
                setStageMenu(null);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
              style={{ color: "var(--text-primary)" }}
            >
              <span>{starfieldOn ? t(lang, "aaf.starlight_on") : t(lang, "aaf.starlight_off")}</span>
            </button>
            <button
              type="button"
              onClick={() => {
                setSwapModalOpen(true);
                setStageMenu(null);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
              style={{ color: "var(--accent-ink)" }}
            >
              <span>{t(lang, "aaf.swap")}</span>
            </button>
          </div>,
          document.body,
        )}
    </>
  );
}
