// RightPanel Review Pane: dedicated session code diff inspection with precise file targets and approval actions.
import { GitCompare } from "lucide-react";
import { t } from "../../bridge/locale";
import type {
  DiffAttachment,
  LanguageCode,
  SessionRecord,
  WorkspaceFile,
} from "../../bridge/types";

export interface ReviewPaneProps {
  lang: LanguageCode;
  session: SessionRecord;
  activeFile: WorkspaceFile | null;
  onApproveDiff: (diffId: string) => void;
  onOpenInPro: (path: string) => void;
}

export function ReviewPane({
  lang,
  session,
  activeFile,
  onApproveDiff,
  onOpenInPro,
}: ReviewPaneProps) {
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
                          {diff.approved
                            ? lang === "zh-CN"
                              ? "已批准 ✓"
                              : "Approved ✓"
                            : lang === "zh-CN"
                              ? "批准补丁"
                              : "Approve Patch"}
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
}
