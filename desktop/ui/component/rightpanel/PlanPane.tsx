// RightPanel Plan Pane: structured execution plan checklist with progress bar and interactive step toggles.
import { Check, Circle, CircleDot, ListTodo } from "lucide-react";
import { t } from "../../bridge/locale";
import type { LanguageCode, SessionRecord } from "../../bridge/types";

export interface PlanPaneProps {
  lang: LanguageCode;
  session: SessionRecord;
  onTogglePlanStep?: (stepId: string) => void;
}

export function PlanPane({ lang, session, onTogglePlanStep }: PlanPaneProps) {
  return (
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
                      {session.plan.title === "Execution Plan"
                        ? t(lang, "chat.card.execution_plan")
                        : session.plan.title}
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
                              className="text-[12.5px] leading-snug font-medium"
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
  );
}
