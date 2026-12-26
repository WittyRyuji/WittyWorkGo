// Bottom composer shell: Slash/Mention popups, Model/Fusion status caps, Goal & Queue caps, attachment chips, auto-growing textarea, single-row toolbar, and TelemetryBar.
import type { Dispatch, RefObject, SetStateAction } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertCircle,
  AlertTriangle,
  AtSign,
  ChevronDown,
  CornerDownLeft,
  CornerUpRight,
  ExternalLink,
  FileCode2,
  Folder,
  ListOrdered,
  ListPlus,
  Paperclip,
  Plus,
  RotateCw,
  Shield,
  Sparkles,
  Square,
  Target,
  X,
} from "lucide-react";
import { resolveAssetUrl } from "../../bridge/client";
import { t } from "../../bridge/locale";
import {
  formatAgentMentionHandle,
  formatEffortLabel,
  type FusionReadiness,
  type ModelAvailability,
} from "../../bridge/mappers";
import type {
  AgentSeat,
  ChatAttachment,
  ComposerContextChip,
  LanguageCode,
  ProviderSummary,
  SessionRecord,
} from "../../bridge/types";
import { SubAgentAvatar } from "../AnimeSilhouetteAvatar";
import { TelemetryBar } from "../TelemetryBar";
import type { PermissionOptionSpec } from "./ToolbarMenus";

export interface SlashCommandSpec {
  name: string;
  args?: string;
  desc: string;
  zhDesc: string;
}

export interface ComposerStatusCapSpec {
  tone: "error" | "warn";
  title: string;
  message: string;
  showFusionLink: boolean;
}

export interface ChatComposerProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  session: SessionRecord;
  providers: ProviderSummary[];
  compact: boolean;
  compactAt: number;
  compactAuto: boolean;
  padX: string;
  mainAgentName: string;
  followUpMode: "queue" | "steer";
  composerRef: RefObject<HTMLDivElement | null>;
  textareaRef: RefObject<HTMLTextAreaElement | null>;
  uploadRef: RefObject<HTMLInputElement | null>;
  leftStripRef: RefObject<HTMLDivElement | null>;
  draft: string;
  setDraft: (nextOrUpdater: string | ((prev: string) => string)) => void;
  setCaretPos: Dispatch<SetStateAction<number>>;
  attachments: ChatAttachment[];
  removeComposerAttachment: (targetIdx: number) => void;
  attachmentNotice: string | null;
  setAttachmentNotice: (next: string | null) => void;
  pendingContextChips: ComposerContextChip[];
  onRemoveContextChip?: (id: string) => void;
  formatChipRange: (chip: ComposerContextChip) => string;
  handleAttachFiles: (fileList: FileList | File[] | null) => void;
  onPreviewAttachment?: (att: ChatAttachment) => void;
  setLightboxImage: (next: { src: string; name: string } | null) => void;
  showSlashPopup: boolean;
  filteredSlash: SlashCommandSpec[];
  slashIndex: number;
  setSlashIndex: Dispatch<SetStateAction<number>>;
  setSlashDismissedDraft?: (draft: string) => void;
  runSlashCommand: (cmdName: string) => void;
  showMentionPopup: boolean;
  filteredMentions: AgentSeat[];
  mentionIndex: number;
  setMentionIndex: Dispatch<SetStateAction<number>>;
  atTriggerKey: string;
  setMentionDismissedKey: (key: string) => void;
  insertAgentMention: (ag: AgentSeat) => void;
  composerStatusCap: ComposerStatusCapSpec | null;
  hasStatusCap: boolean;
  hasNoClaudeCap: boolean;
  hasGoalCap: boolean;
  hasQueueCap: boolean;
  hasTopCap: boolean;
  onOpenInEmbeddedBrowser?: (url: string) => void;
  queuedList: NonNullable<SessionRecord["queuedMessages"]>;
  blockedPulseTick: number;
  retryingProviders: boolean;
  setRetryingProviders: (v: boolean) => void;
  onRefreshProviders?: () => Promise<void>;
  onOpenFusionSettings?: () => void;
  onOpenProviderSettings?: () => void;
  onClearActiveGoal?: () => void;
  onSendQueuedNow?: (queueId: string) => void;
  onRemoveQueuedMessage?: (queueId: string) => void;
  stripFade: { left: boolean; right: boolean };
  updateStripFade: () => void;
  openMenu: "model" | "effort" | "permission" | "project" | "team" | null;
  toggleComposerMenu: (
    kind: "model" | "effort" | "permission" | "project" | "team",
    triggerEl: HTMLElement | null,
    menuW: number,
  ) => void;
  selectedModelUnavailable: boolean;
  isFusionSelected: boolean;
  fusionReadiness: FusionReadiness;
  singleModelAvail: ModelAvailability;
  activeModelDisplay: string;
  activeModelEfforts: string[];
  activeEffortKey: string;
  activePermission: PermissionOptionSpec;
  fullAccessUnlocked?: boolean;
  onChangeProject?: (projectId: string, projectName: string) => void;
  isTurnBusy: boolean;
  hasDraft: boolean;
  sendBlocked: boolean;
  onStopTurn?: () => void;
  submit: () => void;
  submitFollowUp: (mode: "queue" | "steer") => void;
}

export function ChatComposer({
  lang,
  resolvedTheme,
  session,
  providers,
  compact,
  compactAt,
  compactAuto,
  padX,
  mainAgentName,
  followUpMode,
  composerRef,
  textareaRef,
  uploadRef,
  leftStripRef,
  draft,
  setDraft,
  setCaretPos,
  attachments,
  removeComposerAttachment,
  attachmentNotice,
  setAttachmentNotice,
  pendingContextChips,
  onRemoveContextChip,
  formatChipRange,
  handleAttachFiles,
  onPreviewAttachment,
  setLightboxImage,
  showSlashPopup,
  filteredSlash,
  slashIndex,
  setSlashIndex,
  setSlashDismissedDraft,
  runSlashCommand,
  showMentionPopup,
  filteredMentions,
  mentionIndex,
  setMentionIndex,
  atTriggerKey,
  setMentionDismissedKey,
  insertAgentMention,
  composerStatusCap,
  hasStatusCap,
  hasNoClaudeCap,
  hasGoalCap,
  hasQueueCap,
  hasTopCap,
  onOpenInEmbeddedBrowser,
  queuedList,
  blockedPulseTick,
  retryingProviders,
  setRetryingProviders,
  onRefreshProviders,
  onOpenFusionSettings,
  onOpenProviderSettings,
  onClearActiveGoal,
  onSendQueuedNow,
  onRemoveQueuedMessage,
  stripFade,
  updateStripFade,
  openMenu,
  toggleComposerMenu,
  selectedModelUnavailable,
  isFusionSelected,
  fusionReadiness,
  singleModelAvail,
  activeModelDisplay,
  activeModelEfforts,
  activeEffortKey,
  activePermission,
  fullAccessUnlocked = true,
  onChangeProject,
  isTurnBusy,
  hasDraft,
  sendBlocked,
  onStopTurn,
  submit,
  submitFollowUp,
}: ChatComposerProps) {
  return (
      <div ref={composerRef} className={`relative shrink-0 pt-2 pb-4 ${padX}`}>

        {/* / Slash Command Menu (#36) */}
        <AnimatePresence>
          {showSlashPopup && (
            <motion.div
              data-witty-overlay="true"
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

        {/* Inline @ Teammate Mention Autocomplete Popup */}
        <AnimatePresence>
          {showMentionPopup && (
            <motion.div
              data-witty-overlay="true"
              data-at-mention-popup="true"
              initial={{ opacity: 0, y: 6, scale: 0.98 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, y: 6, scale: 0.98 }}
              transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
              className="mb-2 max-h-[240px] w-full overflow-y-auto rounded-[10px] border p-1.5 select-none"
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
                <span>{lang === "zh-CN" ? "@ 指派团队成员" : "@ Mention Teammate"}</span>
                <span className="font-code">↑↓ Tab / Enter</span>
              </div>
              {filteredMentions.map((ag, i) => {
                const active = i === mentionIndex % filteredMentions.length;
                const handle = ag.mentionHandle || formatAgentMentionHandle(ag.name);
                return (
                  <button
                    key={ag.id}
                    type="button"
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseEnter={() => setMentionIndex(i)}
                    onClick={() => insertAgentMention(ag)}
                    className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2.5 rounded-[7px] px-2.5 py-1.5 text-left"
                    style={{
                      background: active ? "var(--accent-tint)" : "transparent",
                    }}
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <SubAgentAvatar
                        src={ag.pack.avatarUrl ? resolveAssetUrl(ag.pack.avatarUrl) : ""}
                        alt={ag.name}
                        size={22}
                        active={ag.status === "running" || ag.status === "active"}
                        borderColor={active ? "var(--accent)" : "var(--border)"}
                      />
                      <span
                        className="font-code shrink-0 text-[12px] font-semibold"
                        style={{ color: active ? "var(--accent-ink)" : "var(--text-primary)" }}
                      >
                        @{handle}
                      </span>
                      {ag.roleLabel && ag.roleLabel.toLowerCase() !== ag.name.toLowerCase() && (
                        <span className="truncate text-[11px]" style={{ color: "var(--text-secondary)" }}>
                          {ag.roleLabel}
                        </span>
                      )}
                    </div>
                    <span className="shrink-0 text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                      {ag.group === "main" ? "Main" : ag.group}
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

        {/* Permanent No Claude Community Appeal & Active Goal Stacked Header Caps docked above Composer */}
        <AnimatePresence initial={false}>
          {hasNoClaudeCap && (
            <motion.div
              data-no-claude-bar="true"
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
                    ? "rgba(217, 119, 6, 0.14)"
                    : "rgba(217, 119, 6, 0.08)",
                borderColor: "var(--border-strong)",
                backdropFilter: "blur(14px)",
              }}
            >
              <div className="flex min-w-0 items-center gap-2">
                <span
                  className="inline-flex shrink-0 items-center gap-1 font-semibold"
                  style={{ color: resolvedTheme === "dark" ? "#FBBF24" : "#B45309" }}
                >
                  <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                  <span>{t(lang, "chat.no_claude.badge")}:</span>
                </span>
                <span
                  data-no-claude-text="true"
                  className="truncate font-medium"
                  title={t(lang, "chat.no_claude.message")}
                  style={{ color: "var(--text-primary)" }}
                >
                  {t(lang, "chat.no_claude.message")}
                </span>
              </div>
              {onOpenInEmbeddedBrowser && (
                <button
                  type="button"
                  data-no-claude-link="true"
                  onClick={() => onOpenInEmbeddedBrowser("https://no-claude.com/")}
                  className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: "var(--border-strong)",
                    color: resolvedTheme === "dark" ? "#FBBF24" : "#B45309",
                  }}
                >
                  <span>{t(lang, "chat.no_claude.link")}</span>
                  <ExternalLink className="h-2.5 w-2.5" />
                </button>
              )}
            </motion.div>
          )}
        </AnimatePresence>

        <AnimatePresence initial={false}>
          {hasGoalCap && (
            <motion.div
              data-active-goal-bar="true"
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: 4 }}
              transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
              className={`flex items-center justify-between gap-2.5 border border-b-0 px-3.5 py-1.5 text-[12px] select-none ${
                hasStatusCap || hasNoClaudeCap ? "rounded-none" : "rounded-t-[11px]"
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
                hasStatusCap || hasNoClaudeCap || hasGoalCap ? "rounded-none" : "rounded-t-[11px]"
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
              {attachments.map((att, idx) =>
                !att.mimeType?.toLowerCase().startsWith("video/") &&
                !/\.(mp4|m4v|webm|mov|mkv|avi)$/i.test(att.name) &&
                (att.previewUrl || att.dataUrl) ? (
                  <div
                    key={`${att.name}-${idx}`}
                    title={`${att.name} (${att.sizeLabel})`}
                    className="group relative h-[52px] w-[52px] shrink-0 overflow-hidden rounded-[8px] border"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-active)",
                    }}
                  >
                    <button
                      type="button"
                      onClick={() => {
                        if (onPreviewAttachment) {
                          onPreviewAttachment(att);
                        } else {
                          setLightboxImage({ src: (att.previewUrl || att.dataUrl)!, name: att.name });
                        }
                      }}
                      className="block h-full w-full cursor-zoom-in"
                    >
                      <img
                        src={att.previewUrl || att.dataUrl}
                        alt={att.name}
                        className="h-full w-full object-cover"
                      />
                    </button>
                    <button
                      type="button"
                      aria-label={lang === "zh-CN" ? "移除图片" : "Remove image"}
                      onClick={() => removeComposerAttachment(idx)}
                      className="absolute top-0.5 right-0.5 flex h-4 w-4 cursor-pointer items-center justify-center rounded-full text-white opacity-85 transition-opacity hover:opacity-100"
                      style={{ background: "rgba(15, 23, 42, 0.72)" }}
                    >
                      <X className="h-2.5 w-2.5" />
                    </button>
                  </div>
                ) : (
                  <span
                    key={`${att.name}-${idx}`}
                    className="font-code inline-flex items-center gap-1.5 rounded-[7px] border px-2 py-0.5 text-[11px]"
                    style={{
                      background: "var(--accent-tint)",
                      borderColor: "var(--border-active)",
                      color: "var(--text-primary)",
                    }}
                  >
                    <button
                      type="button"
                      onClick={() => onPreviewAttachment?.(att)}
                      className="inline-flex cursor-pointer items-center gap-1.5 hover:opacity-80"
                    >
                      <Paperclip className="h-3 w-3" style={{ color: "var(--accent)" }} />
                      <span className="max-w-[140px] truncate">{att.name}</span>
                      <span style={{ color: "var(--text-faint)" }}>{att.sizeLabel}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => removeComposerAttachment(idx)}
                      className="cursor-pointer opacity-70 hover:opacity-100"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                ),
              )}
            </div>
          )}

          {attachmentNotice && (
            <div
              className="flex items-center justify-between gap-2 rounded-[7px] border px-2.5 py-1 text-[11.5px]"
              style={{
                background: "rgba(245, 158, 11, 0.1)",
                borderColor: "rgba(245, 158, 11, 0.35)",
                color: "var(--text-primary)",
              }}
            >
              <span className="min-w-0 truncate" title={attachmentNotice}>
                {attachmentNotice}
              </span>
              <button
                type="button"
                aria-label={lang === "zh-CN" ? "关闭提示" : "Dismiss"}
                onClick={() => setAttachmentNotice(null)}
                className="shrink-0 cursor-pointer opacity-70 hover:opacity-100"
              >
                <X className="h-3 w-3" />
              </button>
            </div>
          )}

          <textarea
            ref={textareaRef}
            rows={compact ? 2 : 1}
            spellCheck={false}
            value={draft}
            onChange={(e) => {
              const nextVal = e.target.value;
              setDraft(nextVal);
              setCaretPos(e.target.selectionStart ?? nextVal.length);
              setSlashIndex(0);
              setMentionIndex(0);
            }}
            onClick={(e) => {
              setCaretPos(e.currentTarget.selectionStart ?? 0);
            }}
            onSelect={(e) => {
              setCaretPos(e.currentTarget.selectionStart ?? 0);
            }}
            onKeyUp={(e) => {
              setCaretPos(e.currentTarget.selectionStart ?? 0);
            }}
            onPaste={(e) => {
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
                e.currentTarget.focus({ preventScroll: true });
                handleAttachFiles(pastedFiles);
              }
            }}
            onKeyDown={(e) => {
              if (showMentionPopup && !e.nativeEvent.isComposing) {
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setMentionIndex((i) => (i + 1) % filteredMentions.length);
                  return;
                }
                if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setMentionIndex((i) => (i - 1 + filteredMentions.length) % filteredMentions.length);
                  return;
                }
                if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
                  e.preventDefault();
                  const picked = filteredMentions[mentionIndex % filteredMentions.length];
                  if (picked) insertAgentMention(picked);
                  return;
                }
                if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  setMentionDismissedKey(atTriggerKey);
                  return;
                }
              }
              if (showSlashPopup && !e.nativeEvent.isComposing) {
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
                if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  setSlashDismissedDraft?.(draft);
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
                  // Ctrl+Enter / Cmd+Enter triggers alternate follow-up mode (Queue <-> Steer); plain Enter uses default followUpMode.
                  const effectiveMode =
                    e.ctrlKey || e.metaKey
                      ? followUpMode === "queue"
                        ? "steer"
                        : "queue"
                      : followUpMode;
                  submitFollowUp(effectiveMode);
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
            style={{
              color: "var(--text-primary)",
              minHeight: compact ? "44px" : "24px",
              maxHeight: compact ? "156px" : "220px",
            }}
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
                    activePermission.id === "full-access" && fullAccessUnlocked
                      ? "#D97706"
                      : openMenu === "permission"
                        ? "var(--accent-ink)"
                        : "var(--text-body)",
                }}
              >
                <Shield className="h-3 w-3 shrink-0 opacity-80" />
                <span>
                  {activePermission.id === "full-access" && !fullAccessUnlocked
                    ? t(lang, "chat.perm.auto_full_locked")
                    : lang === "zh-CN"
                      ? activePermission.zhLabel
                      : activePermission.label}
                </span>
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
                    {session.project || t(lang, "sidebar.default_project")}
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
  );
}