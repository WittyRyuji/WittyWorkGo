// Conversation message viewport: TurnNav rail, empty state, user/assistant bubbles, activity timelines, special cards, and Jump-to-Bottom control.
import type { Dispatch, MouseEvent, MutableRefObject, RefObject, SetStateAction } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertCircle,
  ArrowDown,
  ArrowUp,
  Check,
  FileCode2,
  GitFork,
  Loader2,
  Paperclip,
  Sparkles,
  Target,
} from "lucide-react";
import { resolveAssetUrl } from "../../bridge/events";
import { t } from "../../bridge/locale";
import { parseGoalCommand } from "../../bridge/mappers";
import type {
  ChatAttachment,
  ChatMessage,
  ComposerContextChip,
  LanguageCode,
  ProjectFolderItem,
  SessionRecord,
} from "../../bridge/types";
import { DiffCard } from "../CodeBlock";
import { TurnNav, type TurnNavItem } from "../TurnNav";
import { ThoughtPill } from "./ActivityTimeline";
import { SmoothStreamingText } from "./SmoothStreamingText";
import { TranscriptSpecialCard } from "./TranscriptCards";

export interface ChatMessageStageProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  session: SessionRecord;
  projects: ProjectFolderItem[];
  compact: boolean;
  liveBackend: boolean;
  padX: string;
  mainAgentName: string;
  mainAgentAvatar: string;
  hasUnreachableProviders: boolean;
  isTurnBusy: boolean;
  showSlashPopup: boolean;
  showMentionPopup: boolean;
  turnItems: TurnNavItem[];
  activeTurnId: string | null;
  turnAnchorSet: Set<string>;
  jumpToTurn: (id: string, instant?: boolean) => void;
  scrollContainerRef: RefObject<HTMLDivElement | null>;
  messagesBodyRef: RefObject<HTMLDivElement | null>;
  endRef: RefObject<HTMLDivElement | null>;
  pinnedToBottomRef: MutableRefObject<boolean>;
  jumpTargetRef: MutableRefObject<number | null>;
  measuredRef: MutableRefObject<{ content: number; viewport: number }>;
  applyScrollLayout: () => void;
  onRevealLayout?: () => void;
  scheduleSyncActiveTurn: () => void;
  scrollToBottom: (behavior?: ScrollBehavior) => void;
  showScrollDown: boolean;
  setShowScrollDown: Dispatch<SetStateAction<boolean>>;
  formatChipRange: (chip: ComposerContextChip) => string;
  openChatContextMenu: (
    e: MouseEvent,
    messageText: string,
    authorLabel: string,
    timestamp: string,
  ) => void;
  selectedChip: string;
  setSelectedChip: (path: string) => void;
  sweepingChip: string;
  setSweepingChip: (label: string) => void;
  setLightboxImage: (next: { src: string; name: string } | null) => void;
  onApproveDiff: (diffId: string) => void;
  onLoadOlderHistory?: () => void;
  onOpenFileReview: (path: string) => void;
  onOpenLocalFile?: (pathOrAbs: string, highlightLines?: { start: number; end: number }) => void;
  onPreviewAttachment?: (att: ChatAttachment) => void;
  onOpenProviderSettings?: () => void;
  onOpenPlanPanel?: () => void;
  onBranchFromTurn?: (turnSeq: number) => void;
  onResolveSpecialCard?: (
    msgId: string,
    resolution: "approved" | "denied" | "revised" | "retried",
    optionId?: string,
    customAnswer?: string,
  ) => void;
}

export function ChatMessageStage({
  lang,
  resolvedTheme,
  session,
  projects,
  compact,
  liveBackend,
  padX,
  mainAgentName,
  mainAgentAvatar,
  hasUnreachableProviders,
  isTurnBusy,
  showSlashPopup,
  showMentionPopup,
  turnItems,
  activeTurnId,
  turnAnchorSet,
  jumpToTurn,
  scrollContainerRef,
  messagesBodyRef,
  endRef,
  pinnedToBottomRef,
  jumpTargetRef,
  measuredRef,
  applyScrollLayout,
  onRevealLayout,
  scheduleSyncActiveTurn,
  scrollToBottom,
  showScrollDown,
  setShowScrollDown,
  formatChipRange,
  openChatContextMenu,
  selectedChip,
  setSelectedChip,
  sweepingChip,
  setSweepingChip,
  setLightboxImage,
  onApproveDiff,
  onLoadOlderHistory,
  onOpenFileReview,
  onOpenLocalFile,
  onPreviewAttachment,
  onOpenProviderSettings,
  onOpenPlanPanel,
  onBranchFromTurn,
  onResolveSpecialCard,
}: ChatMessageStageProps) {
  return (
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
              if (
                el.scrollTop <= 24 &&
                session.hasMoreHistory &&
                !session.loadingOlderHistory &&
                onLoadOlderHistory
              ) {
                onLoadOlderHistory();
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
              if (
                el.scrollTop <= 96 &&
                !nearBottom &&
                session.hasMoreHistory &&
                !session.loadingOlderHistory &&
                onLoadOlderHistory
              ) {
                onLoadOlderHistory();
              }
            }
          }}
          style={{ overflowAnchor: "none" }}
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
        {session.hasMoreHistory && onLoadOlderHistory && (
          <div className="flex justify-center pb-1">
            <button
              type="button"
              disabled={Boolean(session.loadingOlderHistory)}
              onClick={onLoadOlderHistory}
              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-3 py-1 text-[11.5px] font-medium transition-opacity disabled:cursor-default disabled:opacity-70"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                color: "var(--text-secondary)",
              }}
            >
              {session.loadingOlderHistory ? (
                <>
                  <Loader2 className="h-3 w-3 animate-spin" style={{ color: "var(--accent)" }} />
                  {lang === "zh-CN" ? "正在加载更早的对话…" : "Loading earlier turns…"}
                </>
              ) : (
                <>
                  <ArrowUp className="h-3 w-3" style={{ color: "var(--accent)" }} />
                  {lang === "zh-CN"
                    ? `加载更早的历史对话${session.oldestTurnSeq && session.oldestTurnSeq > 1 ? `（当前最早第 ${session.oldestTurnSeq} 轮）` : ""}`
                    : `Load earlier turns${session.oldestTurnSeq && session.oldestTurnSeq > 1 ? ` (from turn #${session.oldestTurnSeq})` : ""}`}
                </>
              )}
            </button>
          </div>
        )}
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
                {msg.attachments && msg.attachments.length > 0 && (() => {
                  const isVideoAtt = (a: ChatAttachment) =>
                    Boolean(a.mimeType?.toLowerCase().startsWith("video/")) ||
                    /\.(mp4|m4v|webm|mov|mkv|avi)$/i.test(a.name);
                  const imgAtts = msg.attachments.filter((a) => !isVideoAtt(a) && Boolean(a.previewUrl || a.dataUrl));
                  const fileAtts = msg.attachments.filter((a) => isVideoAtt(a) || !(a.previewUrl || a.dataUrl));
                  return (
                    <div className="flex max-w-[78%] flex-col items-end gap-1.5">
                      {imgAtts.length > 0 && (
                        <div className="flex flex-wrap justify-end gap-2">
                          {imgAtts.map((att, idx) => {
                            const src = att.previewUrl || att.dataUrl!;
                            return (
                              <button
                                key={`img-${idx}`}
                                type="button"
                                title={lang === "zh-CN" ? `点击预览 ${att.name}` : `Preview ${att.name}`}
                                onClick={() => {
                                  if (onPreviewAttachment) {
                                    onPreviewAttachment(att);
                                  } else {
                                    setLightboxImage({ src, name: att.name });
                                  }
                                }}
                                className="group relative cursor-zoom-in overflow-hidden rounded-[10px] border transition-opacity hover:opacity-95"
                                style={{
                                  background: "var(--bg-card)",
                                  borderColor: "var(--border-strong)",
                                  boxShadow: "var(--shadow-card)",
                                }}
                              >
                                <img
                                  src={src}
                                  alt={att.name}
                                  className="block max-h-[220px] max-w-[280px] object-contain"
                                />
                              </button>
                            );
                          })}
                        </div>
                      )}
                      {fileAtts.length > 0 && (
                        <div className="flex flex-wrap justify-end gap-1.5">
                          {fileAtts.map((att, idx) => (
                            <button
                              key={`file-${idx}`}
                              type="button"
                              onClick={() => onPreviewAttachment?.(att)}
                              title={lang === "zh-CN" ? `在右侧预览 ${att.name}` : `Preview ${att.name} in right panel`}
                              className="font-code inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] transition-opacity hover:opacity-85"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border)",
                                color: "var(--text-secondary)",
                              }}
                            >
                              <Paperclip className="h-3 w-3" />
                              {att.name} ({att.sizeLabel})
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  );
                })()}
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
                    <span>
                      {msg.steeringPending
                        ? lang === "zh-CN"
                          ? "等待当前子步完成后引导…"
                          : "Steering after current step…"
                        : lang === "zh-CN"
                          ? "发送中…"
                          : "Sending…"}
                    </span>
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
                src={resolveAssetUrl(
                  msg.authorName === "Iris" || msg.authorName === mainAgentName
                    ? mainAgentAvatar
                    : msg.avatarUrl || mainAgentAvatar,
                )}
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
                    className={
                      msg.streaming
                        ? "font-code inline-flex items-center gap-1.5 text-[11px] font-medium"
                        : "font-code text-[11px]"
                    }
                    style={{
                      color:
                        msg.deliveryState === "failed" || msg.failed
                          ? "var(--status-err)"
                          : msg.streaming
                            ? "var(--accent-ink)"
                            : "var(--text-faint)",
                    }}
                  >
                    {msg.streaming && (
                      <span
                        aria-hidden="true"
                        className="h-1.5 w-1.5 rounded-full animate-pulse"
                        style={{ background: "var(--accent)" }}
                      />
                    )}
                    {msg.streaming
                      ? lang === "zh-CN"
                        ? "接收中…"
                        : "Streaming…"
                      : msg.timestamp}
                  </span>
                  {!msg.streaming && onBranchFromTurn && session.id !== "draft-session" && (() => {
                    // Use authoritative turnSeq from window hydration or SESSION_TURN_DONE (never guess from loaded message count,
                    // which breaks on 3-turn lazy-loaded sessions and falsely attaches Branch onto /compact notice cards).
                    const turnMatch = /-t(\d+)-a$/.exec(msg.id);
                    const turnSeq =
                      typeof msg.turnSeq === "number" && msg.turnSeq > 0
                        ? msg.turnSeq
                        : turnMatch
                          ? Number(turnMatch[1])
                          : 0;
                    if (!turnSeq || msg.id.startsWith("compact-") || msg.id.startsWith("err-")) return null;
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

                {!msg.failed && msg.specialCard?.kind !== "error" && msg.blocks && msg.blocks.length > 0 ? (
                  (() => {
                    const blocks = msg.blocks!;
                    let hasActiveActivityBlock = false;
                    let lastNonEmptyKind: "activity" | "text" | null = null;
                    for (let i = 0; i < blocks.length; i++) {
                      const b = blocks[i]!;
                      if (b.kind === "activity") {
                        lastNonEmptyKind = "activity";
                        const isLast = i === blocks.length - 1;
                        const hasRunning = b.steps.some(
                          (st) =>
                            st.status === "running" ||
                            st.status === "pending" ||
                            st.status === "awaiting_permission",
                        );
                        if (msg.streaming && (hasRunning || (isLast && session.runState !== "error"))) {
                          hasActiveActivityBlock = true;
                        }
                      } else if (b.content) {
                        lastNonEmptyKind = "text";
                      }
                    }
                    return (
                      <>
                        {blocks.map((blk, bIdx) => {
                          const isLastBlk = bIdx === blocks.length - 1;
                          if (blk.kind === "activity") {
                            const blkActive = Boolean(
                              msg.streaming &&
                                (blk.steps.some(
                                  (st) =>
                                    st.status === "running" ||
                                    st.status === "pending" ||
                                    st.status === "awaiting_permission",
                                ) ||
                                  (isLastBlk && session.runState !== "error")),
                            );
                            return (
                              <ThoughtPill
                                key={blk.id}
                                lang={lang}
                                resolvedTheme={resolvedTheme}
                                activitySteps={blk.steps}
                                startedAt={blk.startedAt ?? msg.thoughtStartedAt}
                                durationMs={blk.durationMs}
                                active={blkActive}
                              />
                            );
                          }
                          if (!blk.content) return null;
                          return (
                            <div
                              key={blk.id}
                              data-chat-msg-bubble="assistant"
                              onContextMenu={(e) =>
                                openChatContextMenu(
                                  e,
                                  blk.content,
                                  msg.authorName === "Iris" ? mainAgentName : msg.authorName,
                                  msg.timestamp,
                                )
                              }
                              className="text-[13.6px] leading-[1.64] select-text"
                              style={{ color: "var(--text-body)" }}
                            >
                              <SmoothStreamingText
                                content={blk.content}
                                streaming={Boolean(msg.streaming && isLastBlk)}
                                lang={lang}
                                liveBackend={liveBackend}
                                projects={projects}
                                activeProjectName={session.project}
                                onOpenLocalFile={onOpenLocalFile}
                                onPreviewAttachment={onPreviewAttachment}
                                onRevealLayout={onRevealLayout}
                              />
                            </div>
                          );
                        })}
                        {msg.streaming &&
                          session.runState !== "error" &&
                          !hasActiveActivityBlock &&
                          lastNonEmptyKind === "text" && (
                            <ThoughtPill
                              key={`${msg.id}-tail-live`}
                              lang={lang}
                              resolvedTheme={resolvedTheme}
                              active
                            />
                          )}
                      </>
                    );
                  })()
                ) : (
                  <>
                    {!msg.failed &&
                      msg.specialCard?.kind !== "error" &&
                      (Boolean(msg.activitySteps?.length) ||
                        Boolean(msg.thoughtTrace?.length) ||
                        Boolean(msg.thoughtSummary) ||
                        typeof msg.thoughtDurationMs === "number" ||
                        (msg.streaming && !msg.content)) && (
                        <ThoughtPill
                          lang={lang}
                          resolvedTheme={resolvedTheme}
                          summary={msg.thoughtSummary}
                          trace={msg.thoughtTrace}
                          activitySteps={msg.activitySteps}
                          startedAt={msg.thoughtStartedAt}
                          durationMs={msg.thoughtDurationMs}
                          active={Boolean(
                            msg.streaming &&
                              (!msg.content ||
                                msg.activitySteps?.some(
                                  (st) => st.status === "running" || st.status === "awaiting_permission",
                                )),
                          )}
                        />
                      )}

                    {Boolean(msg.content) && (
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
                        <SmoothStreamingText
                          content={msg.content}
                          streaming={Boolean(msg.streaming)}
                          lang={lang}
                          liveBackend={liveBackend}
                          projects={projects}
                          activeProjectName={session.project}
                          onOpenLocalFile={onOpenLocalFile}
                          onPreviewAttachment={onPreviewAttachment}
                          onRevealLayout={onRevealLayout}
                        />
                      </div>
                    )}
                    {msg.streaming &&
                      !msg.failed &&
                      msg.specialCard?.kind !== "error" &&
                      session.runState !== "error" &&
                      Boolean(msg.content) &&
                      !msg.activitySteps?.some(
                        (st) => st.status === "running" || st.status === "awaiting_permission",
                      ) && (
                        <ThoughtPill
                          key={`${msg.id}-tail-live`}
                          lang={lang}
                          resolvedTheme={resolvedTheme}
                          active
                        />
                      )}
                  </>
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
                {msg.specialCard && (
                  <TranscriptSpecialCard
                    msgId={msg.id}
                    card={msg.specialCard}
                    lang={lang}
                    resolvedTheme={resolvedTheme}
                    onOpenPlanPanel={onOpenPlanPanel}
                    onResolveSpecialCard={onResolveSpecialCard}
                  />
                )}

                {msg.incompleteReason && !msg.streaming && (
                  <div
                    data-incomplete-reason={msg.incompleteReason}
                    className="inline-flex items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                    style={{
                      background: "rgba(217, 119, 6, 0.09)",
                      borderColor: "rgba(217, 119, 6, 0.34)",
                      color: resolvedTheme === "dark" ? "#fbbf24" : "#b45309",
                    }}
                  >
                    <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                    <span>
                      {msg.incompleteReason === "max_output"
                        ? t(lang, "chat.incomplete.max_output")
                        : msg.incompleteReason === "content_filter"
                          ? t(lang, "chat.incomplete.content_filter")
                          : msg.incompleteReason === "refusal"
                            ? t(lang, "chat.incomplete.refusal")
                            : t(lang, "chat.incomplete.other")}
                    </span>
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
                    src={resolveAssetUrl(mainAgentAvatar)}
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
            {showScrollDown && !showSlashPopup && !showMentionPopup && session.messages.length > 0 && (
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
  );
}
