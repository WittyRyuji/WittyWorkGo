import { metrics } from "../bridge/streamDelivery";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { t } from "../bridge/locale";
import { Upload } from "lucide-react";
import type {
  AgentSeat,
  ChatAttachment,
  ChatMessage,
  ComposerContextChip,
  LanguageCode,
  PermissionMode,
  ProjectFolderItem,
  ProviderSummary,
  SessionRecord,
} from "../bridge/types";
import {
  clearSessionDraftEntry,
  evaluateFusionReadiness,
  formatAgentMentionHandle,
  formatContextWindowShort,
  getEffortsForModel,
  getModelAvailability,
  getModelDisplayLabel,
  getSessionDraftEntry,
  isClaudeModelActiveInSession,
  modelMatchesKey,
  normalizeEffortKey,
  parseGoalCommand,
  setSessionDraftEntry,
  type FusionConfigSlice,
} from "../bridge/mappers";
import { prepareComposerAttachments } from "./attachmentPrep";
import { readingIndex, type TurnNavItem } from "./TurnNav";
import { ComposerToolbarMenus, PERMISSION_OPTIONS } from "./chat/ToolbarMenus";
import { ChatContextMenuOverlay } from "./chat/ChatContextMenu";
import { ChatComposer } from "./chat/ChatComposer";
import { ChatMessageStage } from "./chat/ChatMessageStage";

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
  useLongContextThreshold?: boolean;
  maxImageSide?: number;
  maxAttachmentMB?: number;
  compact?: boolean;
  liveBackend?: boolean;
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
  onSendMessage: (
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => boolean | void;
  onLoadOlderHistory?: () => Promise<void> | void;
  onApproveDiff: (diffId: string) => void;
  onOpenFileReview: (path: string) => void;
  onOpenLocalFile?: (pathOrAbs: string, highlightLines?: { start: number; end: number }) => void;
  onOpenInEmbeddedBrowser?: (url: string) => void;
  onPreviewAttachment?: (att: ChatAttachment) => void;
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
  { id: "GPT-5", provider: "ChatGPT Plan (OAuth)" },
  { id: "Grok 4", provider: "xAI Grok Build (OAuth)" },
  { id: "Gemini 4 Flash", provider: "Gemini Developer · Fast" },
  { id: "DeepSeek R1", provider: "OpenAI-Compatible BYOK" },
];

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
  useLongContextThreshold = false,
  maxImageSide = 2048,
  maxAttachmentMB = 20,
  compact = false,
  liveBackend = false,
  fullAccessUnlocked = true,
  clearComposerTick = 0,
  draftSyncTick = 0,
  rejectedDrafts = [],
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
  onSendMessage,
  onLoadOlderHistory,
  onApproveDiff,
  onOpenFileReview,
  onOpenLocalFile,
  onOpenInEmbeddedBrowser,
  onPreviewAttachment,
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
  const [draftState, setDraftState] = useState<{
    sid: string;
    text: string;
    attachments: ChatAttachment[];
  }>(() => {
    const cached = getSessionDraftEntry(session.id);
    return {
      sid: session.id,
      text: cached.draft,
      attachments: cached.attachments,
    };
  });
  const sessionIdRef = useRef<string>(session.id);
  sessionIdRef.current = session.id;
  useEffect(() => {
    const cached = getSessionDraftEntry(session.id);
    setDraftState({
      sid: session.id,
      text: cached.draft,
      attachments: cached.attachments,
    });
  }, [session.id, draftSyncTick]);
  const draft =
    draftState.sid === session.id
      ? draftState.text
      : getSessionDraftEntry(session.id).draft;
  const attachments =
    draftState.sid === session.id
      ? draftState.attachments
      : getSessionDraftEntry(session.id).attachments;
  const setDraft = useCallback((nextOrUpdater: string | ((prev: string) => string)) => {
    const sid = sessionIdRef.current;
    setDraftState((prev) => {
      const existing = getSessionDraftEntry(sid);
      const baseText = prev.sid === sid ? prev.text : existing.draft;
      const baseAtts = prev.sid === sid ? prev.attachments : existing.attachments;
      const nextText = typeof nextOrUpdater === "function" ? nextOrUpdater(baseText) : nextOrUpdater;
      setSessionDraftEntry(sid, {
        draft: nextText,
        attachments: baseAtts,
        contextChips: existing.contextChips,
      });
      return { sid, text: nextText, attachments: baseAtts };
    });
  }, []);
  const setAttachments = useCallback(
    (nextOrUpdater: ChatAttachment[] | ((prev: ChatAttachment[]) => ChatAttachment[])) => {
      const sid = sessionIdRef.current;
      setDraftState((prev) => {
        const existing = getSessionDraftEntry(sid);
        const baseText = prev.sid === sid ? prev.text : existing.draft;
        const baseAtts = prev.sid === sid ? prev.attachments : existing.attachments;
        const nextAtts =
          typeof nextOrUpdater === "function" ? nextOrUpdater(baseAtts) : nextOrUpdater;
        setSessionDraftEntry(sid, {
          draft: baseText,
          attachments: nextAtts,
          contextChips: existing.contextChips,
        });
        return { sid, text: baseText, attachments: nextAtts };
      });
    },
    [],
  );
  const removeComposerAttachment = (targetIdx: number) => {
    setAttachments((prev) => {
      const removed = prev[targetIdx];
      if (removed?.previewUrl && removed.previewUrl.startsWith("blob:")) {
        try {
          URL.revokeObjectURL(removed.previewUrl);
        } catch {
          // Ignore revoke failures.
        }
      }
      return prev.filter((_, i) => i !== targetIdx);
    });
  };
  const [attachmentNotice, setAttachmentNotice] = useState<string | null>(null);
  const [lightboxImage, setLightboxImage] = useState<{ src: string; name: string } | null>(null);
  const [openMenu, setOpenMenu] = useState<"model" | "effort" | "permission" | "project" | "team" | null>(null);
  const [menuAnchor, setMenuAnchor] = useState<{ left: number; bottom: number } | null>(null);
  const [stripFade, setStripFade] = useState<{ left: boolean; right: boolean }>({
    left: false,
    right: false,
  });
  const leftStripRef = useRef<HTMLDivElement>(null);
  const portalMenuRef = useRef<HTMLDivElement>(null);
  const [slashIndex, setSlashIndex] = useState(0);
  const [slashDismissedDraft, setSlashDismissedDraft] = useState<string>("");
  const [caretPos, setCaretPos] = useState(0);
  const [mentionIndex, setMentionIndex] = useState(0);
  const [mentionDismissedKey, setMentionDismissedKey] = useState<string>("");
  const wasTextareaFocusedOnBlurRef = useRef(false);
  const lastTextareaWidthRef = useRef(0);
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
    linkUrl?: string;
    localPath?: string;
    isHtmlFile?: boolean;
    targetBubble?: HTMLElement | null;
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

  useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    const resize = () => {
      const minH = compact ? 44 : 24;
      const maxH = compact ? 156 : 220;
      el.style.height = "auto";
      const nextH = Math.min(maxH, Math.max(minH, el.scrollHeight));
      el.style.height = `${nextH}px`;
      el.style.overflowY = el.scrollHeight > maxH ? "auto" : "hidden";
    };
    resize();
  }, [draft, compact, session.id]);

  // Separate width-only ResizeObserver so typing never recreates observers or causes self-resize jitter.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    lastTextareaWidthRef.current = el.clientWidth;
    const ro = new ResizeObserver(() => {
      const curW = el.clientWidth;
      if (Math.abs(curW - lastTextareaWidthRef.current) < 1) return;
      lastTextareaWidthRef.current = curW;
      const minH = compact ? 44 : 24;
      const maxH = compact ? 156 : 220;
      el.style.height = "auto";
      const nextH = Math.min(maxH, Math.max(minH, el.scrollHeight));
      el.style.height = `${nextH}px`;
      el.style.overflowY = el.scrollHeight > maxH ? "auto" : "hidden";
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [compact]);

  const slashMatch = /^\/([A-Za-z0-9-]*)$/.exec(draft);
  const slashQuery = slashMatch ? slashMatch[1].toLowerCase() : null;
  const filteredSlash = SLASH_COMMANDS.filter(
    (c) => slashQuery === null || c.name.startsWith(slashQuery),
  );
  const exactNoArgSlash =
    slashQuery !== null &&
    filteredSlash.length === 1 &&
    filteredSlash[0]!.name === slashQuery &&
    !filteredSlash[0]!.args;
  const showSlashPopup =
    slashQuery !== null &&
    filteredSlash.length > 0 &&
    slashDismissedDraft !== draft &&
    !exactNoArgSlash;

  // Cursor-aware inline @ mention autocomplete (mirrors / Slash popup).
  const safeCaret = Math.min(caretPos, draft.length);
  const atMatch = /(?:^|[\s(（])@([^\s@]*)$/.exec(draft.slice(0, safeCaret));
  const atQuery = atMatch ? atMatch[1].toLowerCase() : null;
  const atTriggerKey = atMatch ? `${safeCaret - atMatch[1].length - 1}:${atMatch[1]}` : "";
  const filteredMentions = useMemo(() => {
    if (atQuery === null) return [];
    return agents.filter((ag) => {
      if (!atQuery) return true;
      const handle = (ag.mentionHandle || formatAgentMentionHandle(ag.name)).toLowerCase();
      return (
        handle.includes(atQuery) ||
        ag.name.toLowerCase().includes(atQuery) ||
        ag.roleLabel.toLowerCase().includes(atQuery) ||
        ag.group.toLowerCase().includes(atQuery)
      );
    });
  }, [agents, atQuery]);
  const showMentionPopup =
    !showSlashPopup &&
    atQuery !== null &&
    filteredMentions.length > 0 &&
    mentionDismissedKey !== atTriggerKey;

  const insertAgentMention = useCallback(
    (ag: AgentSeat) => {
      const handle = ag.mentionHandle || formatAgentMentionHandle(ag.name);
      const token = `@${handle} `;
      const curPos = textareaRef.current?.selectionStart ?? safeCaret;
      const before = draft.slice(0, curPos);
      const after = draft.slice(curPos);
      const match = /(?:^|[\s(（])@([^\s@]*)$/.exec(before);
      let nextDraft: string;
      let nextCaret: number;
      if (match) {
        const atOffset = before.length - match[1].length - 1;
        nextDraft = `${before.slice(0, atOffset)}${token}${after}`;
        nextCaret = atOffset + token.length;
      } else {
        const sep = before && !/\s$/.test(before) ? " " : "";
        nextDraft = `${before}${sep}${token}${after}`;
        nextCaret = before.length + sep.length + token.length;
      }
      setDraft(nextDraft);
      setCaretPos(nextCaret);
      setMentionIndex(0);
      setMentionDismissedKey("");
      requestAnimationFrame(() => {
        const el = textareaRef.current;
        if (!el) return;
        el.focus({ preventScroll: true });
        el.setSelectionRange(nextCaret, nextCaret);
      });
    },
    [draft, safeCaret, setDraft],
  );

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
    if (cmdName === "compact") {
      setSlashDismissedDraft("/compact");
      setDraft("/compact");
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
      let nextLen = composerSeed.length;
      setDraft((prev) => {
        const next = prev ? `${prev}\n${composerSeed}` : composerSeed;
        nextLen = next.length;
        return next;
      });
      setCaretPos(nextLen);
      onClearComposerSeed?.();
      requestAnimationFrame(() => {
        const el = textareaRef.current;
        if (!el) return;
        el.focus({ preventScroll: true });
        const end = el.value.length;
        try {
          el.setSelectionRange(end, end);
        } catch {
          // Ignore non-selectable inputs.
        }
        setCaretPos(end);
      });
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

  const syncActiveTurn = (distFromBottom: number) => {
    const el = scrollContainerRef.current;
    const body = messagesBodyRef.current;
    const items = turnItemsRef.current;
    if (!el || !body || items.length === 0) {
      setActiveTurnId((prev) => (prev === null ? prev : null));
      return;
    }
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

  // All observers share one geometry read and at most one write per paint.
  // 所有布局来源合用一个读写周期，写入位置后不再同步读高度。
  const scrollRequest = useRef<ScrollBehavior | null>(null);
  const layoutCounter = useRef({ ts: -1, n: 0 });
  const scrollChanged = useRef(false);
  const readingAnchor = useRef<{ element: HTMLElement; y: number; top: number } | null>(null);
  const writtenTop = useRef<number | null>(null);
  const measureLayout = (timestamp: number) => {
    const el = scrollContainerRef.current;
    if (!el) return;
    const trace = metrics(),
      start = trace ? performance.now() : 0;
    const content = el.scrollHeight,
      viewport = el.clientHeight,
      top = el.scrollTop;
    const bottom = Math.max(0, content - viewport),
      dist = bottom - top;
    const behavior = scrollRequest.current;
    scrollRequest.current = null;
    const scrolled = scrollChanged.current;
    scrollChanged.current = false;
    const jumping = jumpTargetRef.current;
    if (jumping !== null && (Math.abs(top - jumping) <= 4 || jumping > bottom)) jumpTargetRef.current = null;
    const manual =
      scrolled &&
      !behavior &&
      jumping === null &&
      (writtenTop.current === null || Math.abs(top - writtenTop.current) > 2);
    if (manual) {
      pinnedToBottomRef.current = dist <= 48;
      readingAnchor.current = null;
      if (top <= 96 && dist > 48 && session.hasMoreHistory && !session.loadingOlderHistory)
        handleLoadOlderWithAnchor();
    }
    measuredRef.current = { content, viewport };
    writtenTop.current = top;
    syncActiveTurn(dist);
    if (behavior || pinnedToBottomRef.current) {
      setShowScrollDown((prev) => (prev ? false : prev));
      readingAnchor.current = null;
      // A moving bottom invalidates the destination of native smooth scrolling.
      // 增量流入期间滚动目标持续移动，点击贴底后直接跟随新底部。
      if (behavior === "smooth" && !lastMessage?.streaming) {
        jumpTargetRef.current = Math.abs(dist) >= 4 ? bottom : null;
        el.scrollTo({ top: bottom, behavior });
      } else if (Math.abs(dist) > 1 && jumpTargetRef.current === null) {
        writtenTop.current = bottom;
        el.scrollTop = bottom;
      }
    } else {
      // Keep the visible message fixed when earlier content changes its intrinsic height.
      // 上方图片或活动块改变高度时，保持首个可见消息相对容器的位置。
      const edge = el.getBoundingClientRect().top;
      const fixed = readingAnchor.current;
      if (
        fixed &&
        fixed.element.isConnected &&
        !manual &&
        Math.abs(top - fixed.top) < 2 &&
        jumping === null
      ) {
        const movement = fixed.element.getBoundingClientRect().top - edge - fixed.y;
        if (Math.abs(movement) > 1) {
          fixed.top = writtenTop.current = Math.max(0, Math.min(bottom, top + movement));
          el.scrollTop = fixed.top;
        }
      } else {
        const anchors = el.querySelectorAll<HTMLElement>("[data-turn-anchor],[data-stream-message]");
        let anchor: HTMLElement | undefined;
        for (const item of anchors)
          if (item.getBoundingClientRect().bottom > edge) {
            anchor = item;
            break;
          }
        readingAnchor.current = anchor
          ? { element: anchor, y: anchor.getBoundingClientRect().top - edge, top }
          : null;
      }
      const show = dist > 48 && content > viewport + 48;
      setShowScrollDown((prev) => (prev === show ? prev : show));
    }
    if (trace) {
      const count = layoutCounter.current;
      if (count.ts !== timestamp) {
        count.ts = timestamp;
        count.n = 0;
      }
      trace.maxLayouts = Math.max(++count.n, trace.maxLayouts);
      trace.layoutMs = Math.max(trace.layoutMs, performance.now() - start);
    }
  };
  const measureRef = useRef(measureLayout);
  measureRef.current = measureLayout;
  const applyScrollLayout = useCallback(() => {
    if (activeRafRef.current) return;
    activeRafRef.current = requestAnimationFrame((timestamp) => {
      activeRafRef.current = 0;
      measureRef.current(timestamp);
    });
  }, []);
  const scheduleSyncActiveTurn = () => {
    scrollChanged.current = true;
    applyScrollLayout();
  };
  const onRevealLayoutStable = applyScrollLayout;
  const scrollToBottom = (behavior: ScrollBehavior = "auto") => {
    scrollRequest.current = behavior;
    applyScrollLayout();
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

  const prependAnchorRef = useRef<{
    sid: string;
    scrollHeight: number;
    scrollTop: number;
    prevCount: number;
  } | null>(null);

  const handleLoadOlderWithAnchor = useCallback(() => {
    if (!onLoadOlderHistory || !session.hasMoreHistory || session.loadingOlderHistory) return;
    const el = scrollContainerRef.current;
    if (el) {
      pinnedToBottomRef.current = false;
      prependAnchorRef.current = {
        sid: session.id,
        scrollHeight: el.scrollHeight,
        scrollTop: el.scrollTop,
        prevCount: session.messages.length,
      };
    }
    void onLoadOlderHistory();
  }, [onLoadOlderHistory, session.id, session.hasMoreHistory, session.loadingOlderHistory, session.messages.length]);

  // Restore exact scroll viewport position synchronously before paint whenever older turns prepend at the top.
  useLayoutEffect(() => {
    const anchor = prependAnchorRef.current;
    const el = scrollContainerRef.current;
    if (!anchor || !el) return;
    if (anchor.sid !== session.id) {
      prependAnchorRef.current = null;
      return;
    }
    if (session.messages.length > anchor.prevCount) {
      measuredRef.current = { content: el.scrollHeight, viewport: el.clientHeight };
      const delta = measuredRef.current.content - anchor.scrollHeight;
      if (delta > 0) {
        el.scrollTop = anchor.scrollTop + delta;
      }
      prependAnchorRef.current = null;
    } else if (!session.loadingOlderHistory) {
      prependAnchorRef.current = null;
    }
  }, [session.id, session.messages.length, session.loadingOlderHistory]);

  // Snap to latest message whenever switching or opening a session.
  useEffect(() => {
    prependAnchorRef.current = null;
    pinnedToBottomRef.current = true;
    jumpTargetRef.current = null;
    setShowScrollDown(false);
    scrollToBottom("auto");
    return () => {
      scrollRequest.current=null;
      scrollChanged.current=false;
      readingAnchor.current=null;
      writtenTop.current=null;
      if (activeRafRef.current) {
        cancelAnimationFrame(activeRafRef.current);
        activeRafRef.current = 0;
      }
    };
  }, [session.id]);

  // Follow streaming assistant text, reasoning deltas, new user/assistant messages, and working-state transitions
  // whenever the user is pinned near the bottom (never hijacks scroll if user intentionally scrolled up to read history).
  useEffect(() => {
    applyScrollLayout();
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
  const hasNoClaudeCap = useMemo(
    () => isClaudeModelActiveInSession(session.model, providers, fusionConfig),
    [session.model, providers, fusionConfig],
  );
  const hasTopCap = hasStatusCap || hasNoClaudeCap || hasGoalCap || hasQueueCap;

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
    clearSessionDraftEntry(session.id);
    setDraft("");
    setAttachments([]);
    onClearContextChips?.();
    setOpenMenu(null);
  };

  useEffect(() => {
    if (!clearComposerTick) return;
    clearSessionDraftEntry(session.id);
    setDraft("");
    setAttachments([]);
    onClearContextChips?.();
    setOpenMenu(null);
  }, [clearComposerTick]);

  const submit = () => {
    if (sendBlocked) {
      setBlockedPulseTick((n) => n + 1);
      return;
    }
    if (!hasDraft) return;
    pinnedToBottomRef.current = true;
    setShowScrollDown(false);
    const sent = onSendMessage(buildPayloadText(), attachments, pendingContextChips);
    if (sent === false) return;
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
    let sent: boolean | void = true;
    if (mode === "steer") {
      if (onSteerMessage) {
        sent = onSteerMessage(payload, attachments, pendingContextChips);
      } else {
        onStopTurn?.();
        sent = onSendMessage(payload, attachments, pendingContextChips);
      }
    } else if (onQueueMessage) {
      sent = onQueueMessage(payload, attachments, pendingContextChips);
    } else {
      sent = onSendMessage(payload, attachments, pendingContextChips);
    }
    if (sent === false) return;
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
    const targetEl = e.target as HTMLElement | null;
    const hitEl = targetEl?.closest?.(
      "[data-ctx-web-url], [data-ctx-local-path]",
    ) as HTMLElement | null;
    const targetBubble = targetEl?.closest?.("[data-chat-msg-bubble]") as HTMLElement | null;
    const linkUrl = hitEl?.dataset.ctxWebUrl?.trim() || undefined;
    const localPath = hitEl?.dataset.ctxLocalPath?.trim() || undefined;
    const isHtmlFile = hitEl?.dataset.ctxIsHtml === "true";
    const menuW = 240;
    const menuH = linkUrl || isHtmlFile ? 308 : localPath ? 274 : 196;
    setChatCtxMenu({
      x: Math.max(8, Math.min(e.clientX, window.innerWidth - menuW)),
      y: Math.max(8, Math.min(e.clientY, window.innerHeight - menuH)),
      selectedText: sel,
      messageText: messageText.trim(),
      authorLabel,
      timestamp,
      linkUrl,
      localPath,
      isHtmlFile,
      targetBubble,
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

  const handleAttachFiles = useCallback(
    (fileList: FileList | File[] | null) => {
      if (!fileList || fileList.length === 0) return;
      // P2-6a: Pin attachments to the session active when upload began so switching tabs mid-compression never leaks files into another session.
      const targetSid = sessionIdRef.current;
      setAttachmentNotice(null);
      const prevEl = textareaRef.current;
      const hadFocus = Boolean(prevEl && document.activeElement === prevEl);
      const selStart = prevEl?.selectionStart ?? null;
      const selEnd = prevEl?.selectionEnd ?? null;
      const existingCount =
        sessionIdRef.current === targetSid
          ? attachments.length
          : getSessionDraftEntry(targetSid).attachments.length;
      void prepareComposerAttachments(
        fileList,
        lang,
        existingCount,
        maxImageSide,
        maxAttachmentMB,
      ).then(({ accepted, rejected }) => {
        if (accepted.length > 0) {
          if (sessionIdRef.current === targetSid) {
            setAttachments((prev) => [...prev, ...accepted]);
          } else {
            const cached = getSessionDraftEntry(targetSid);
            setSessionDraftEntry(targetSid, {
              draft: cached.draft,
              attachments: [...cached.attachments, ...accepted],
              contextChips: cached.contextChips,
            });
          }
        }
        if (sessionIdRef.current !== targetSid) {
          return;
        }
        const noticeItems: string[] = [
          ...rejected.map((r) => `${r.name}: ${r.reason}`),
          ...accepted
            .filter((a) => a.partial && a.partialReason)
            .map((a) => `${a.name}: ${a.partialReason}`),
        ];
        if (noticeItems.length > 0) {
          setAttachmentNotice(noticeItems.join(lang === "zh-CN" ? "；" : "; "));
        }
        // Re-anchor WebView2 / Windows TSF IME focus after attachment strip layout shift.
        requestAnimationFrame(() => {
          const el = textareaRef.current;
          if (!el || sessionIdRef.current !== targetSid) return;
          if (hadFocus || document.activeElement === document.body || document.activeElement === null) {
            el.focus({ preventScroll: true });
            if (selStart !== null && selEnd !== null) {
              const clampedStart = Math.min(selStart, el.value.length);
              const clampedEnd = Math.min(selEnd, el.value.length);
              el.setSelectionRange(clampedStart, clampedEnd);
            }
          }
        });
      });
    },
    [attachments.length, lang, maxAttachmentMB, maxImageSide, setAttachments],
  );

  // Restore IME/composer focus after OS screenshot overlays (Win+Shift+S / Snipaste / PixPin) return focus to the frameless WebView2 window,
  // and handle window-level Ctrl+V screenshot paste or right-click Paste image events.
  useEffect(() => {
    const onWinBlur = () => {
      wasTextareaFocusedOnBlurRef.current = Boolean(
        textareaRef.current && document.activeElement === textareaRef.current,
      );
    };
    const onWinFocus = () => {
      if (!wasTextareaFocusedOnBlurRef.current) return;
      wasTextareaFocusedOnBlurRef.current = false;
      requestAnimationFrame(() => {
        const el = textareaRef.current;
        if (!el) return;
        const active = document.activeElement;
        const modalOpen = Boolean(document.querySelector('[role="dialog"], [data-global-edit-menu="true"]'));
        if (!modalOpen && (!active || active === document.body || active === document.documentElement)) {
          el.focus({ preventScroll: true });
        }
      });
    };
    const onWinPaste = (e: ClipboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target === textareaRef.current) return;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (document.querySelector('[role="dialog"]')) return;
      const items = e.clipboardData?.items;
      if (!items || items.length === 0) return;
      const pastedFiles: File[] = [];
      for (let i = 0; i < items.length; i++) {
        const it = items[i];
        if (it.kind === "file" && it.type.startsWith("image/")) {
          const f = it.getAsFile();
          if (f) pastedFiles.push(f);
        }
      }
      if (pastedFiles.length > 0) {
        e.preventDefault();
        textareaRef.current?.focus({ preventScroll: true });
        handleAttachFiles(pastedFiles);
      }
    };
    const onCustomPasteFiles = (ev: Event) => {
      if (document.querySelector('[role="dialog"]')) return;
      const files = (ev as CustomEvent<{ files?: File[] }>).detail?.files;
      if (files && files.length > 0) {
        textareaRef.current?.focus({ preventScroll: true });
        handleAttachFiles(files);
      }
    };
    window.addEventListener("blur", onWinBlur);
    window.addEventListener("focus", onWinFocus);
    window.addEventListener("paste", onWinPaste);
    window.addEventListener("witty-paste-files", onCustomPasteFiles);
    return () => {
      window.removeEventListener("blur", onWinBlur);
      window.removeEventListener("focus", onWinFocus);
      window.removeEventListener("paste", onWinPaste);
      window.removeEventListener("witty-paste-files", onCustomPasteFiles);
    };
  }, [handleAttachFiles]);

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
                meta: formatContextWindowShort(useLongContextThreshold && mc.longContextThreshold && mc.contextWindow ? Math.min(mc.contextWindow, mc.longContextThreshold) : mc.contextWindow) || mc.note,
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

  // Keep stable ref-backed callbacks for ChatMessageStage / SmoothStreamingText so memoized
  // completed bubbles never re-render on unrelated state updates yet always invoke fresh handlers.
  const hasOpenLocalFile = Boolean(onOpenLocalFile);
  const onOpenLocalFileRef = useRef(onOpenLocalFile);
  onOpenLocalFileRef.current = onOpenLocalFile;
  const onOpenLocalFileStable = useMemo(
    () =>
      hasOpenLocalFile
        ? (pathOrAbs: string, highlightLines?: { start: number; end: number }) =>
            onOpenLocalFileRef.current?.(pathOrAbs, highlightLines)
        : undefined,
    [hasOpenLocalFile],
  );
  const hasPreviewAttachment = Boolean(onPreviewAttachment);
  const onPreviewAttachmentRef = useRef(onPreviewAttachment);
  onPreviewAttachmentRef.current = onPreviewAttachment;
  const onPreviewAttachmentStable = useMemo(
    () =>
      hasPreviewAttachment
        ? (att: ChatAttachment) => onPreviewAttachmentRef.current?.(att)
        : undefined,
    [hasPreviewAttachment],
  );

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
      <ChatMessageStage
        lang={lang}
        resolvedTheme={resolvedTheme}
        session={session}
        projects={projects}
        compact={compact}
        liveBackend={liveBackend}
        padX={padX}
        mainAgentName={mainAgentName}
        mainAgentAvatar={mainAgentAvatar}
        hasUnreachableProviders={hasUnreachableProviders}
        isTurnBusy={isTurnBusy}
        showSlashPopup={showSlashPopup}
        showMentionPopup={showMentionPopup}
        turnItems={turnItems}
        activeTurnId={activeTurnId}
        turnAnchorSet={turnAnchorSet}
        jumpToTurn={jumpToTurn}
        scrollContainerRef={scrollContainerRef}
        messagesBodyRef={messagesBodyRef}
        endRef={endRef}
        pinnedToBottomRef={pinnedToBottomRef}
        jumpTargetRef={jumpTargetRef}
        measuredRef={measuredRef}
        onRevealLayout={onRevealLayoutStable}
        scheduleSyncActiveTurn={scheduleSyncActiveTurn}
        scrollToBottom={scrollToBottom}
        showScrollDown={showScrollDown}
        setShowScrollDown={setShowScrollDown}
        formatChipRange={formatChipRange}
        openChatContextMenu={openChatContextMenu}
        selectedChip={selectedChip}
        setSelectedChip={setSelectedChip}
        sweepingChip={sweepingChip}
        setSweepingChip={setSweepingChip}
        setLightboxImage={setLightboxImage}
        onApproveDiff={onApproveDiff}
        onLoadOlderHistory={handleLoadOlderWithAnchor}
        onOpenFileReview={onOpenFileReview}
        onOpenLocalFile={onOpenLocalFileStable}
        onPreviewAttachment={onPreviewAttachmentStable}
        onOpenProviderSettings={onOpenProviderSettings}
        onOpenPlanPanel={onOpenPlanPanel}
        onBranchFromTurn={onBranchFromTurn}
        onResolveSpecialCard={onResolveSpecialCard}
      />

      {rejectedDrafts.length > 0 && (
        <div className="mx-auto max-h-32 w-full max-w-3xl shrink-0 overflow-y-auto px-4" role="status">
          {rejectedDrafts.map((msg) => (
            <div key={msg.id} className="flex items-center gap-3 py-1 text-[12px]">
              <span className="min-w-0 flex-1 truncate" style={{ color: "var(--text-secondary)" }}>
                {t(lang, "chat.unsent.label")} · {msg.content || msg.attachments?.[0]?.name || msg.contextChips?.[0]?.filePath}
              </span>
              <button
                type="button"
                disabled={hasDraft || draft.length > 0}
                className="calm-ctl shrink-0 rounded px-2 py-1 disabled:opacity-60"
                onClick={() => onRecoverRejected?.(session.id, msg.id)}
              >
                {t(lang, hasDraft || draft.length ? "chat.unsent.busy" : "chat.unsent.restore")}
              </button>
            </div>
          ))}
        </div>
      )}
      {session.streamSync && (
        <div role="status" className="flex gap-2 px-4 py-1 text-xs">
          {t(lang,session.streamSync.failed?"chat.stream.unsynced":"chat.stream.syncing")}
          {session.streamSync.failed && <button type="button" onClick={()=>
            window.dispatchEvent(new CustomEvent("ww:read-stream",{detail:session.streamSync?.id}))}>
            {t(lang,"chat.stream.read")}
          </button>}
        </div>
      )}
      {session.execution && (
        <div role="status" className="flex gap-3 px-4 py-1 text-[12px] tabular-nums" style={{color:"var(--text-muted)"}}>
          <span>{t(lang,"chat.execution.step_label",{step:Math.max(1,session.execution.step)})}</span>
          <span>{t(lang,`chat.execution.${session.execution.phase}`)}</span>
          {session.execution.retryAt && <RetryCountdown until={session.execution.retryAt}/>}
        </div>
      )}
      {session.compactProgress && (
        <div role="status" aria-live="polite" data-compact-phase={session.compactProgress.phase}
          className="flex items-center justify-between gap-3 px-5 py-2 text-xs" style={{color:"var(--text-secondary)"}}>
          <span>{session.compactProgress.phase === "paused"
            ? (lang === "zh-CN" ? "压缩已暂停 · 再次发起时校验断点" : "Paused · resume on the next compression")
            : session.compactProgress.phase === "waiting"
              ? (lang === "zh-CN" ? "压缩等待重试" : "Waiting to retry")
              : (lang === "zh-CN" ? "正在压缩上下文" : "Compacting context")}</span>
          <span className="tabular-nums">{session.compactProgress.completed} / {session.compactProgress.estimatedTotal || "…"} {lang === "zh-CN" ? "段（预计）" : "segments (est.)"}</span>
        </div>
      )}
      <ChatComposer
        lang={lang}
        resolvedTheme={resolvedTheme}
        session={session}
        providers={providers}
        compact={compact}
        compactAt={compactAt}
        compactAuto={compactAuto}
        padX={padX}
        mainAgentName={mainAgentName}
        followUpMode={followUpMode}
        composerRef={composerRef}
        textareaRef={textareaRef}
        uploadRef={uploadRef}
        leftStripRef={leftStripRef}
        draft={draft}
        setDraft={setDraft}
        setCaretPos={setCaretPos}
        attachments={attachments}
        removeComposerAttachment={removeComposerAttachment}
        attachmentNotice={attachmentNotice}
        setAttachmentNotice={setAttachmentNotice}
        pendingContextChips={pendingContextChips}
        onRemoveContextChip={onRemoveContextChip}
        formatChipRange={formatChipRange}
        handleAttachFiles={handleAttachFiles}
        onPreviewAttachment={onPreviewAttachment}
        setLightboxImage={setLightboxImage}
        showSlashPopup={showSlashPopup}
        filteredSlash={filteredSlash}
        slashIndex={slashIndex}
        setSlashIndex={setSlashIndex}
        setSlashDismissedDraft={setSlashDismissedDraft}
        runSlashCommand={runSlashCommand}
        showMentionPopup={showMentionPopup}
        filteredMentions={filteredMentions}
        mentionIndex={mentionIndex}
        setMentionIndex={setMentionIndex}
        atTriggerKey={atTriggerKey}
        setMentionDismissedKey={setMentionDismissedKey}
        insertAgentMention={insertAgentMention}
        composerStatusCap={composerStatusCap}
        hasStatusCap={hasStatusCap}
        hasNoClaudeCap={hasNoClaudeCap}
        hasGoalCap={hasGoalCap}
        hasQueueCap={hasQueueCap}
        hasTopCap={hasTopCap}
        onOpenInEmbeddedBrowser={onOpenInEmbeddedBrowser}
        queuedList={queuedList}
        blockedPulseTick={blockedPulseTick}
        retryingProviders={retryingProviders}
        setRetryingProviders={setRetryingProviders}
        onRefreshProviders={onRefreshProviders}
        onOpenFusionSettings={onOpenFusionSettings}
        onOpenProviderSettings={onOpenProviderSettings}
        onClearActiveGoal={onClearActiveGoal}
        onSendQueuedNow={onSendQueuedNow}
        onRemoveQueuedMessage={onRemoveQueuedMessage}
        stripFade={stripFade}
        updateStripFade={updateStripFade}
        openMenu={openMenu}
        toggleComposerMenu={toggleComposerMenu}
        selectedModelUnavailable={selectedModelUnavailable}
        isFusionSelected={isFusionSelected}
        fusionReadiness={fusionReadiness}
        singleModelAvail={singleModelAvail}
        activeModelDisplay={activeModelDisplay}
        activeModelEfforts={activeModelEfforts}
        activeEffortKey={activeEffortKey}
        activePermission={activePermission}
        fullAccessUnlocked={fullAccessUnlocked}
        onChangeProject={onChangeProject}
        isTurnBusy={isTurnBusy}
        hasDraft={hasDraft}
        sendBlocked={sendBlocked}
        onStopTurn={onStopTurn}
        submit={submit}
        submitFollowUp={submitFollowUp}
      />

      <ComposerToolbarMenus
        openMenu={openMenu}
        menuAnchor={menuAnchor}
        portalMenuRef={portalMenuRef}
        closeComposerMenu={closeComposerMenu}
        lang={lang}
        resolvedTheme={resolvedTheme}
        session={session}
        projects={projects}
        agents={agents}
        liveBackend={liveBackend}
        fusionReadiness={fusionReadiness}
        backendGroups={backendGroups}
        activeModelEfforts={activeModelEfforts}
        activeEffortKey={activeEffortKey}
        activePermission={activePermission}
        onChangeModel={onChangeModel}
        onChangeEffort={onChangeEffort}
        onChangePermission={onChangePermission}
        onChangeProject={onChangeProject}
        onOpenProviderSettings={onOpenProviderSettings}
        onOpenTeamPanel={onOpenTeamPanel}
        onPickTeamHandle={(handle) => {
          const tag = `@${handle} `;
          setDraft((d) => `${d}${d && !d.endsWith(" ") ? " " : ""}${tag}`);
          requestAnimationFrame(() => textareaRef.current?.focus({ preventScroll: true }));
        }}
      />

      <ChatContextMenuOverlay
        lang={lang}
        liveBackend={liveBackend}
        mainAgentName={mainAgentName}
        chatCtxMenu={chatCtxMenu}
        chatCtxMenuRef={chatCtxMenuRef}
        setChatCtxMenu={setChatCtxMenu}
        attachChatContextChip={attachChatContextChip}
        onOpenInEmbeddedBrowser={onOpenInEmbeddedBrowser}
        lightboxImage={lightboxImage}
        setLightboxImage={setLightboxImage}
      />
    </div>
  );
}
function RetryCountdown({until}:{until:number}) {
  const [now,setNow]=useState(Date.now);
  useEffect(()=>{
    const timer=setInterval(()=>setNow(Date.now()),500);
    return ()=>clearInterval(timer);
  },[until]);
  return <span>{Math.max(0,Math.ceil((until-now)/1000))} s</span>;
}
