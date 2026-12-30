// Transcript special cards: Tool Permission (Allow/Session/All Projects/Deny), Asking, Plan Approval, and Error Retry.
import { useState } from "react";
import {
  AlertTriangle,
  Check,
  HelpCircle,
  ListChecks,
  RotateCw,
  Shield,
  X,
} from "lucide-react";
import { t } from "../../bridge/locale";
import type { ChatMessage, LanguageCode } from "../../bridge/types";
import { canRetryErrorCard } from "../../bridge/streamReducer";
import { extractPermCommandLabel } from "./ActivityTimeline";

export interface TranscriptSpecialCardProps {
  msgId: string;
  card: NonNullable<ChatMessage["specialCard"]>;
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  onOpenPlanPanel?: () => void;
  onResolveSpecialCard?: (
    msgId: string,
    resolution: "approved" | "denied" | "revised" | "retried",
    optionId?: string,
    customAnswer?: string,
  ) => void;
}

export function TranscriptSpecialCard({
  msgId,
  card,
  lang,
  resolvedTheme,
  onOpenPlanPanel,
  onResolveSpecialCard,
}: TranscriptSpecialCardProps) {
  const [askingDraft, setAskingDraft] = useState<{ optionId?: string; customText: string } | undefined>(
    undefined,
  );
                  const sc = card;
                  const isPerm = sc.kind === "permission";
                  const permKindKey = (sc.body || "").trim().toLowerCase();
                  const permKindLabel = (() => {
                    const zh = lang === "zh-CN";
                    switch (permKindKey) {
                      case "execute":
                      case "exec":
                      case "bash":
                      case "shell":
                        return zh ? "命令执行" : "Execute";
                      case "edit":
                      case "write":
                        return zh ? "文件修改" : "Edit";
                      case "read":
                        return zh ? "文件读取" : "Read";
                      case "fetch":
                      case "network":
                        return zh ? "网络请求" : "Fetch";
                      case "delete":
                        return zh ? "删除操作" : "Delete";
                      case "search":
                        return zh ? "检索" : "Search";
                      default:
                        return sc.body?.trim() ? sc.body.trim().toUpperCase() : zh ? "工具调用" : "Tool";
                    }
                  })();
                  const formatPermOptionLabel = (rawLabel: string, hint?: string) => {
                    if (lang !== "zh-CN") return rawLabel;
                    const lower = `${hint || ""} ${rawLabel}`.toLowerCase();
                    if (/^allow_once\b|allow once/.test(lower)) return "允许本次";
                    if (/^allow_always\b|allow always|always allow/.test(lower)) return "始终允许";
                    if (/^reject_once\b|reject once|deny once/.test(lower)) return "拒绝本次";
                    if (/^reject_always\b|reject always|always reject|always deny/.test(lower)) return "始终拒绝";
                    if (/^reject\b|^deny\b/.test(lower)) return "拒绝";
                    if (/^allow\b|^approve\b/.test(lower)) return "允许";
                    return rawLabel;
                  };
                  return (
                  <div
                    data-special-card-kind={sc.kind}
                    className="rounded-[10px] border p-3.5"
                    style={{
                      background:
                        sc.kind === "error"
                          ? "var(--status-err-bg)"
                          : sc.kind === "approval" || sc.kind === "notice"
                            ? "var(--accent-tint)"
                            : isPerm
                              ? resolvedTheme === "dark"
                                ? "rgba(217, 119, 6, 0.08)"
                                : "rgba(217, 119, 6, 0.05)"
                              : "var(--bg-card)",
                      borderColor:
                        sc.kind === "error"
                          ? "rgba(209, 59, 75, 0.36)"
                          : sc.kind === "approval" || sc.kind === "notice"
                            ? "var(--border-active)"
                            : isPerm
                              ? "rgba(217, 119, 6, 0.36)"
                              : "var(--border-strong)",
                      boxShadow:
                        sc.kind === "error"
                          ? "inset 3px 0 0 var(--status-err), var(--shadow-card)"
                          : sc.kind === "approval" || sc.kind === "notice"
                            ? "inset 3px 0 0 var(--accent), var(--shadow-card)"
                            : "inset 3px 0 0 #D97706, var(--shadow-card)",
                    }}
                  >
                    <div className="mb-1.5 flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        {sc.kind === "error" ? (
                          <AlertTriangle className="h-4 w-4 shrink-0" style={{ color: "var(--status-err)" }} />
                        ) : sc.kind === "approval" ? (
                          <ListChecks className="h-4 w-4 shrink-0" style={{ color: "var(--accent)" }} />
                        ) : isPerm ? (
                          <Shield className="h-4 w-4 shrink-0" style={{ color: "#D97706" }} />
                        ) : (
                          <HelpCircle className="h-4 w-4 shrink-0" style={{ color: "#D97706" }} />
                        )}
                        <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          {isPerm
                            ? t(lang, "chat.card.permission_title")
                            : sc.title === "Turn Interrupted"
                              ? t(lang, "chat.card.turn_interrupted")
                              : sc.title === "Turn Failed"
                                ? t(lang, "chat.card.turn_failed")
                                : sc.title === "Runtime Error"
                                  ? t(lang, "chat.card.runtime_error")
                                  : sc.title === "Retry Failed"
                                    ? t(lang, "chat.card.retry_failed")
                                    : sc.title === "Could Not Send Turn"
                                      ? t(lang, "chat.card.send_failed")
                                      : sc.title === "Could Not Steer Turn"
                                        ? t(lang, "chat.card.steer_failed")
                                        : sc.title === "Action Confirmation"
                                          ? t(lang, "chat.card.action_confirmation")
                                          : sc.title}
                        </span>
                      </div>
                      {isPerm ? (
                        <span
                          className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                          style={{
                            background: "rgba(217, 119, 6, 0.14)",
                            color: resolvedTheme === "dark" ? "#fbbf24" : "#b45309",
                          }}
                        >
                          {permKindLabel}
                        </span>
                      ) : (
                        sc.code && (
                          <span
                            className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                            style={{ background: "rgba(209, 59, 75, 0.12)", color: "var(--status-err)" }}
                          >
                            {sc.code}
                          </span>
                        )
                      )}
                    </div>

                    {isPerm ? (
                      <div className="mb-2.5 space-y-2">
                        {sc.title && (
                          <div className="space-y-0.5">
                            <div
                              className="text-[10.5px] font-semibold uppercase"
                              style={{ color: "var(--text-faint)" }}
                            >
                              {t(lang, "chat.perm.agent_note")}
                            </div>
                            <div
                              data-perm-agent-note="true"
                              className="text-[12px] leading-relaxed break-words select-text"
                              style={{ color: "var(--text-secondary)" }}
                            >
                              {sc.title}
                            </div>
                          </div>
                        )}
                        {sc.command ? (
                          <div className="space-y-0.5">
                            <div
                              className="text-[10.5px] font-semibold uppercase"
                              style={{ color: "var(--text-faint)" }}
                            >
                              {t(lang, "chat.perm.command_label")}
                            </div>
                            <pre
                              data-perm-command="true"
                              className="font-code max-h-48 overflow-auto rounded-[7px] border px-3 py-2 text-[12px] leading-relaxed whitespace-pre-wrap break-all select-text"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border)",
                                color: "var(--text-primary)",
                              }}
                            >
                              {sc.command}
                            </pre>
                          </div>
                        ) : (
                          <div className="space-y-1.5">
                            <div
                              data-perm-no-command="true"
                              className="rounded-[7px] border px-2.5 py-1.5 text-[11.5px] font-medium"
                              style={{
                                background: "rgba(217, 119, 6, 0.1)",
                                borderColor: "rgba(217, 119, 6, 0.34)",
                                color: resolvedTheme === "dark" ? "#fbbf24" : "#b45309",
                              }}
                            >
                              {t(lang, "chat.perm.no_command_warning")}
                            </div>
                            {sc.rawInput && (
                              <div className="space-y-0.5">
                                <div
                                  className="text-[10.5px] font-semibold uppercase"
                                  style={{ color: "var(--text-faint)" }}
                                >
                                  {t(lang, "chat.perm.raw_input_label")}
                                </div>
                                <pre
                                  data-perm-raw-input="true"
                                  className="font-code max-h-48 overflow-auto rounded-[7px] border px-3 py-2 text-[11.5px] leading-relaxed whitespace-pre-wrap break-all select-text"
                                  style={{
                                    background: "var(--bg-card)",
                                    borderColor: "var(--border)",
                                    color: "var(--text-secondary)",
                                  }}
                                >
                                  {sc.rawInput}
                                </pre>
                              </div>
                            )}
                          </div>
                        )}
                        {sc.paths && sc.paths.length > 0 && (
                          <div className="space-y-0.5">
                            <div
                              className="text-[10.5px] font-semibold uppercase"
                              style={{ color: "var(--text-faint)" }}
                            >
                              {t(lang, "chat.perm.paths_label")}
                            </div>
                            <div
                              data-perm-paths="true"
                              className="font-code max-h-36 space-y-1 overflow-auto rounded-[7px] border px-3 py-2 text-[11.5px] leading-snug break-all select-text"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border)",
                                color: "var(--text-primary)",
                              }}
                            >
                              {sc.paths.map((p, idx) => (
                                <div key={idx}>{p}</div>
                              ))}
                            </div>
                          </div>
                        )}
                      </div>
                    ) : (
                      <div
                        className="mb-2.5 text-[12.5px] leading-relaxed whitespace-pre-line"
                        style={{ color: "var(--text-body)" }}
                      >
                        {sc.body}
                      </div>
                    )}

                    {isPerm && (() => {
                      const resolved = sc.resolved;
                      const cmdLabel = extractPermCommandLabel(sc.command || "");
                      const zh = lang === "zh-CN";
                      const pickedOpt = sc.options?.find((o) => o.id === sc.selectedOptionId);
                      const pickedText = pickedOpt
                        ? formatPermOptionLabel(pickedOpt.label, pickedOpt.hint)
                        : sc.selectedOptionId === "__allow_session__"
                          ? zh
                            ? cmdLabel
                              ? `当前会话始终允许 ${cmdLabel}`
                              : "当前会话始终允许"
                            : cmdLabel
                              ? `Allow all ${cmdLabel} (this session)`
                              : "Allow all (this session)"
                          : sc.selectedOptionId === "__allow_all_projects__"
                            ? zh
                              ? cmdLabel
                                ? `所有项目始终允许 ${cmdLabel}`
                                : "所有项目始终允许"
                              : cmdLabel
                                ? `Allow all ${cmdLabel} (all projects)`
                                : "Allow all (all projects)"
                            : sc.selectedOptionId === "__allow_always__"
                              ? zh
                                ? "始终允许"
                                : "Allow Always"
                              : sc.selectedOptionId === "__allow_once__"
                                ? zh
                                  ? "允许本次"
                                  : "Allow"
                                : sc.selectedOptionId === "__deny__"
                                  ? zh
                                    ? "拒绝"
                                    : "Deny"
                                  : "";
                      if (resolved === "approved") {
                        return (
                          <div
                            className="inline-flex items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[11.5px] font-medium"
                            style={{
                              background: "var(--status-ok-bg)",
                              borderColor: "rgba(16, 163, 127, 0.32)",
                              color: "var(--status-ok)",
                            }}
                          >
                            <Check className="h-3.5 w-3.5 shrink-0" />
                            <span>
                              {zh ? "已允许执行" : "Allowed"}
                              {pickedText ? ` · ${pickedText}` : ""}
                            </span>
                          </div>
                        );
                      }
                      if (resolved === "denied") {
                        return (
                          <div
                            className="inline-flex items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[11.5px] font-medium"
                            style={{
                              background: "var(--status-err-bg)",
                              borderColor: "rgba(209, 59, 75, 0.3)",
                              color: "var(--status-err)",
                            }}
                          >
                            <X className="h-3.5 w-3.5 shrink-0" />
                            <span>
                              {zh ? "已拒绝本次执行" : "Denied"}
                              {pickedText ? ` · ${pickedText}` : ""}
                            </span>
                          </div>
                        );
                      }
                      const rawOpts = sc.options ?? [];
                      const isDenySig = (sig: string) => /reject|deny|cancel/.test(sig);
                      const isAlwaysSig = (sig: string) => !isDenySig(sig) && /always/.test(sig);
                      const allowOnceOpt = rawOpts.find((o) => {
                        const sig = `${o.kind || ""} ${o.hint || ""} ${o.id} ${o.label}`.toLowerCase();
                        return !isDenySig(sig) && !isAlwaysSig(sig);
                      });
                      const allowAlwaysOpt = rawOpts.find((o) => {
                        const sig = `${o.kind || ""} ${o.hint || ""} ${o.id} ${o.label}`.toLowerCase();
                        return !isDenySig(sig) && isAlwaysSig(sig);
                      });
                      const denyOpt = rawOpts.find((o) => {
                        const sig = `${o.kind || ""} ${o.hint || ""} ${o.id} ${o.label}`.toLowerCase();
                        return isDenySig(sig);
                      });
                      const allowOnceId = allowOnceOpt?.id ?? allowAlwaysOpt?.id ?? "__allow_once__";
                      const denyId = denyOpt?.id ?? "__deny__";
                      const sessionAllowLabel = zh
                        ? cmdLabel
                          ? `当前会话始终允许 ${cmdLabel}`
                          : "当前会话始终允许此类命令"
                        : cmdLabel
                          ? `Allow all ${cmdLabel} for current session`
                          : "Allow all for current session";
                      const allProjectsAllowLabel = zh
                        ? cmdLabel
                          ? `所有项目始终允许 ${cmdLabel}`
                          : "所有项目始终允许此类命令"
                        : cmdLabel
                          ? `Allow all ${cmdLabel} for all projects`
                          : "Allow all for all projects";
                      const hideRemember = Boolean(sc.disableRemember || sc.privateZoneWarning || !sc.command);
                      return (
                        <div className="space-y-2 pt-0.5">
                          {sc.privateZoneWarning && (
                            <div
                              data-private-zone-warning="true"
                              className="rounded-[7px] border px-3 py-2 text-[11.5px] font-medium"
                              style={{
                                background: "rgba(209, 59, 75, 0.1)",
                                borderColor: "rgba(209, 59, 75, 0.36)",
                                color: "var(--status-err)",
                              }}
                            >
                              {t(lang, "chat.perm.private_zone_warning")}
                            </div>
                          )}
                          {sc.alwaysOnlyWarning && (
                            <div
                              data-always-only-warning="true"
                              className="rounded-[7px] border px-3 py-2 text-[11.5px] font-medium"
                              style={{
                                background: "rgba(217, 119, 6, 0.1)",
                                borderColor: "rgba(217, 119, 6, 0.36)",
                                color: resolvedTheme === "dark" ? "#fbbf24" : "#b45309",
                              }}
                            >
                              {t(lang, "chat.perm.always_only_warning")}
                            </div>
                          )}
                          <div className="flex flex-wrap items-center gap-2">
                            <button
                              type="button"
                              data-perm-action="allow-once"
                              onClick={() => onResolveSpecialCard?.(msgId, "approved", allowOnceId)}
                              className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-semibold"
                              style={{
                                background: "var(--accent)",
                                borderColor: "var(--accent)",
                                color: "#FFFFFF",
                              }}
                            >
                              {t(lang, "chat.card.allow_once")}
                            </button>
                            {!hideRemember && (
                              <>
                                <button
                                  type="button"
                                  data-perm-action="allow-session"
                                  onClick={() => onResolveSpecialCard?.(msgId, "approved", "__allow_session__")}
                                  className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                                  style={{
                                    background: "var(--bg-card)",
                                    borderColor: "var(--border-active)",
                                    color: "var(--accent-ink)",
                                  }}
                                >
                                  {sessionAllowLabel}
                                </button>
                                <button
                                  type="button"
                                  data-perm-action="allow-all-projects"
                                  onClick={() => onResolveSpecialCard?.(msgId, "approved", "__allow_all_projects__")}
                                  className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                                  style={{
                                    background: "var(--bg-card)",
                                    borderColor: "var(--border-strong)",
                                    color: "var(--text-primary)",
                                  }}
                                >
                                  {allProjectsAllowLabel}
                                </button>
                              </>
                            )}
                            <button
                              type="button"
                              data-perm-action="deny"
                              onClick={() => onResolveSpecialCard?.(msgId, "denied", denyId)}
                              className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "rgba(209, 59, 75, 0.36)",
                                color: "var(--status-err)",
                              }}
                            >
                              {t(lang, "chat.card.deny")}
                            </button>
                          </div>
                        </div>
                      );
                    })()}

                    {sc.kind === "asking" && (() => {
                      const draftState = askingDraft ?? {
                        optionId: sc.selectedOptionId,
                        customText: "",
                      };
                      const resolved = sc.resolved === "approved";
                      const canConfirm = Boolean(draftState.optionId || draftState.customText.trim());
                      return (
                        <div className="space-y-2">
                          {sc.options && (
                            <div className="space-y-1.5">
                              {sc.options.map((opt) => {
                                const picked = (draftState.optionId ?? sc.selectedOptionId) === opt.id;
                                return (
                                  <button
                                    key={opt.id}
                                    type="button"
                                    disabled={resolved}
                                    onClick={() =>
                                      setAskingDraft({ ...draftState, optionId: opt.id })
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
                                  setAskingDraft({ ...draftState, customText: e.target.value })
                                }
                                onKeyDown={(e) => {
                                  if (e.key === "Enter" && canConfirm) {
                                    onResolveSpecialCard?.(
                                      msgId,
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
                                    msgId,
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
                                <span>{t(lang, "chat.card.confirm")}</span>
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

                    {sc.kind === "approval" && (
                      <div className="flex flex-wrap items-center gap-2 pt-0.5">
                        <button
                          type="button"
                          disabled={Boolean(sc.resolved)}
                          onClick={() => onResolveSpecialCard?.(msgId, "approved")}
                          className="cursor-pointer rounded-[7px] px-3 py-1.5 text-[12px] font-semibold disabled:cursor-default disabled:opacity-65"
                          style={{
                            background: sc.resolved === "approved" ? "var(--status-ok)" : "var(--accent)",
                            color: "#FFFFFF",
                          }}
                        >
                          {sc.resolved === "approved"
                            ? t(lang, "chat.card.executing_plan")
                            : t(lang, "chat.card.approve_plan")}
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            onOpenPlanPanel?.();
                          }}
                          className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        >
                          {t(lang, "chat.card.inspect_plan")}
                        </button>
                      </div>
                    )}

                    {sc.needsReview && <p role="status">{t(lang,"chat.card.needs_review")}</p>}
                    {sc.continueId && (
                      <button type="button" className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                        onClick={() => onResolveSpecialCard?.(msgId,"retried","__continue__")}>{t(lang,"chat.card.continue_turn")}</button>
                    )}
                    {canRetryErrorCard(sc) && (
                      <div className="flex flex-wrap items-center gap-2 pt-0.5">
                        <button
                          type="button"
                          onClick={() => onResolveSpecialCard?.(msgId, "retried", "__retry_with_attachments__")}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "rgba(209, 59, 75, 0.36)",
                            color: "var(--status-err)",
                          }}
                        >
                          <RotateCw className="h-3.5 w-3.5" />
                          <span>
                            {sc.hasAttachments
                              ? t(lang, "chat.card.retry_with_attachments")
                              : t(lang, "chat.card.retry_plain")}
                          </span>
                        </button>
                        {sc.hasAttachments && sc.canRetryText !== false && (
                          <button
                            type="button"
                            onClick={() => onResolveSpecialCard?.(msgId, "retried", "__retry_text_only__")}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          >
                            <RotateCw className="h-3.5 w-3.5" />
                            <span>{t(lang, "chat.card.retry_text_only")}</span>
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                  );
}
