// Portaled composer toolbar dropdown menus (Model, Effort, Permission, Project, and @Team).
import type { RefObject } from "react";
import { createPortal } from "react-dom";
import {
  AlertCircle,
  Check,
  ChevronRight,
  Folder,
  Sparkles,
} from "lucide-react";
import { resolveAssetUrl } from "../../bridge/client";
import {
  formatAgentMentionHandle,
  formatEffortLabel,
  modelMatchesKey,
  type FusionReadiness,
} from "../../bridge/mappers";
import type {
  AgentSeat,
  LanguageCode,
  PermissionMode,
  ProjectFolderItem,
  SessionRecord,
} from "../../bridge/types";
import { SubAgentAvatar } from "../AnimeSilhouetteAvatar";

export interface BackendModelGroup {
  backendName: string;
  badge?: string;
  unavailable?: boolean;
  unavailableLabel?: string;
  unavailableReason?: string;
  models: Array<{ id: string; label: string; meta?: string }>;
}

export interface PermissionOptionSpec {
  id: PermissionMode;
  label: string;
  zhLabel: string;
  desc: string;
  zhDesc: string;
}

export const PERMISSION_OPTIONS: PermissionOptionSpec[] = [
  {
    id: "always-ask",
    label: "Ask",
    zhLabel: "Ask",
    desc: "Approve writes & shell actions",
    zhDesc: "执行写入与终端命令前弹窗确认",
  },
  {
    id: "auto",
    label: "Auto",
    zhLabel: "Auto",
    desc: "Auto-approve safe workspace edits",
    zhDesc: "工作区内文件修改自动放行",
  },
  {
    id: "full-access",
    label: "Full",
    zhLabel: "Full",
    desc: "Unrestricted command & tool runs",
    zhDesc: "不提示直接执行所有工具链调用",
  },
];

export interface ComposerToolbarMenusProps {
  openMenu: "model" | "effort" | "permission" | "project" | "team" | null;
  menuAnchor: { left: number; bottom: number } | null;
  portalMenuRef: RefObject<HTMLDivElement | null>;
  closeComposerMenu: () => void;
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  session: SessionRecord;
  projects: ProjectFolderItem[];
  agents: AgentSeat[];
  liveBackend: boolean;
  fusionReadiness: FusionReadiness;
  backendGroups: BackendModelGroup[];
  activeModelEfforts: string[];
  activeEffortKey: string;
  activePermission: PermissionOptionSpec;
  onChangeModel: (model: string) => void;
  onChangeEffort: (effort: string) => void;
  onChangePermission?: (mode: PermissionMode) => void;
  onChangeProject?: (projectId: string, projectName: string) => void;
  onOpenProviderSettings?: () => void;
  onOpenTeamPanel: () => void;
  onPickTeamHandle: (handle: string) => void;
}

export function ComposerToolbarMenus({
  openMenu,
  menuAnchor,
  portalMenuRef,
  closeComposerMenu,
  lang,
  resolvedTheme,
  session,
  projects,
  agents,
  liveBackend,
  fusionReadiness,
  backendGroups,
  activeModelEfforts,
  activeEffortKey,
  activePermission,
  onChangeModel,
  onChangeEffort,
  onChangePermission,
  onChangeProject,
  onOpenProviderSettings,
  onOpenTeamPanel,
  onPickTeamHandle,
}: ComposerToolbarMenusProps) {
  return (
    <>
      {openMenu &&
        menuAnchor &&
        createPortal(
          <div
            ref={portalMenuRef}
            data-witty-overlay="true"
            data-composer-portal-menu={openMenu}
            className="fixed z-[150] select-none"
            style={{ left: menuAnchor.left, bottom: menuAnchor.bottom }}
          >
            {openMenu === "model" && (
              <div
                className="w-[238px] rounded-[10px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold tracking-[0.04em] uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "编排模式与模型" : "Orchestration & Models"}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onChangeModel("Fusion");
                    closeComposerMenu();
                  }}
                  title={
                    liveBackend && !fusionReadiness.ready
                      ? fusionReadiness.blockReason
                      : fusionReadiness.hasFailover
                        ? fusionReadiness.failoverNotes.join("；")
                        : undefined
                  }
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[7px] px-2 py-1.5 text-left"
                  style={{
                    background: session.model === "Fusion" ? "var(--accent-tint)" : "transparent",
                  }}
                >
                  <div className="min-w-0">
                    <div
                      className="flex items-center gap-1.5 text-[12px] font-semibold"
                      style={{
                        color:
                          liveBackend && !fusionReadiness.ready
                            ? "var(--status-err)"
                            : session.model === "Fusion"
                              ? "var(--accent-ink)"
                              : "var(--text-primary)",
                      }}
                    >
                      <Sparkles
                        className="h-3 w-3 shrink-0"
                        style={{
                          color:
                            liveBackend && !fusionReadiness.ready
                              ? "var(--status-err)"
                              : "var(--accent)",
                        }}
                      />
                      <span>Fusion</span>
                      {liveBackend && !fusionReadiness.ready && (
                        <AlertCircle
                          className="h-3.5 w-3.5 shrink-0"
                          style={{ color: "var(--status-err)" }}
                        />
                      )}
                    </div>
                    <div
                      className="truncate text-[10.5px]"
                      style={{
                        color:
                          liveBackend && !fusionReadiness.ready
                            ? "var(--status-err)"
                            : liveBackend && fusionReadiness.hasFailover
                              ? resolvedTheme === "dark"
                                ? "#fbbf24"
                                : "#b45309"
                              : "var(--text-faint)",
                      }}
                    >
                      {liveBackend && !fusionReadiness.ready
                        ? lang === "zh-CN"
                          ? "同级无可用候选，已拦截发送"
                          : "Blocked — no same-tier fallback"
                        : liveBackend && fusionReadiness.hasFailover
                          ? lang === "zh-CN"
                            ? "已启用同级候选自动容灾"
                            : "Same-tier auto-failover active"
                          : lang === "zh-CN"
                            ? "L1/L2/L3 多模型智能编排"
                            : "L1/L2/L3 Multi-Model Orchestrator"}
                    </div>
                  </div>
                  {session.model === "Fusion" && (
                    <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  )}
                </button>
                <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                <div className="max-h-[260px] space-y-2 overflow-y-auto pr-0.5">
                  {backendGroups.length === 0 ? (
                    <div className="px-2 py-3 text-center text-[11.5px]" style={{ color: "var(--text-faint)" }}>
                      {lang === "zh-CN"
                        ? "尚未连接可用模型，请点击下方配置账号与模型。"
                        : "No connected models yet. Configure one below."}
                    </div>
                  ) : (
                    backendGroups.map((grp) => (
                      <div key={grp.backendName}>
                        <div
                          className="flex items-center justify-between gap-1.5 px-2 py-0.5 text-[10px] font-semibold tracking-[0.04em] uppercase"
                          title={grp.unavailable ? grp.unavailableReason : undefined}
                          style={{
                            color: grp.unavailable ? "var(--status-err)" : "var(--text-faint)",
                          }}
                        >
                          <span className="flex min-w-0 items-center gap-1">
                            <span className="truncate">{grp.backendName}</span>
                            {grp.unavailable && grp.unavailableLabel && (
                              <span className="shrink-0 text-[9.5px] font-semibold normal-case">
                                · {grp.unavailableLabel}
                              </span>
                            )}
                          </span>
                          {grp.badge && <span className="font-code shrink-0 opacity-80">{grp.badge}</span>}
                        </div>
                        <div className="space-y-0.5">
                          {grp.models.map((item) => {
                            const active =
                              Boolean(session.model) &&
                              session.model !== "Fusion" &&
                              modelMatchesKey(item, session.model);
                            return (
                              <button
                                key={`${grp.backendName}:${item.id}`}
                                type="button"
                                title={grp.unavailable ? grp.unavailableReason : undefined}
                                onClick={() => {
                                  onChangeModel(item.id);
                                  closeComposerMenu();
                                }}
                                className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[7px] px-2 py-1.5 text-left"
                                style={{
                                  background: active
                                    ? grp.unavailable
                                      ? "var(--status-err-bg)"
                                      : "var(--accent-tint)"
                                    : "transparent",
                                  opacity: grp.unavailable ? 0.86 : 1,
                                }}
                              >
                                <span className="flex min-w-0 items-center gap-1.5">
                                  <span
                                    className="truncate text-[12px] font-medium"
                                    style={{
                                      color: grp.unavailable
                                        ? "var(--text-secondary)"
                                        : active
                                          ? "var(--accent-ink)"
                                          : "var(--text-primary)",
                                    }}
                                  >
                                    {item.label}
                                  </span>
                                  {grp.unavailable && (
                                    <AlertCircle
                                      className="h-3.5 w-3.5 shrink-0"
                                      style={{ color: "var(--status-err)" }}
                                    />
                                  )}
                                </span>
                                <span className="flex shrink-0 items-center gap-1.5">
                                  {item.meta && (
                                    <span className="font-code text-[10px]" style={{ color: "var(--text-faint)" }}>
                                      {item.meta}
                                    </span>
                                  )}
                                  {active && (
                                    <Check
                                      className="h-3.5 w-3.5 shrink-0"
                                      style={{
                                        color: grp.unavailable
                                          ? "var(--status-err)"
                                          : "var(--accent)",
                                      }}
                                    />
                                  )}
                                </span>
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    ))
                  )}
                </div>
                {onOpenProviderSettings && (
                  <button
                    type="button"
                    onClick={() => {
                      closeComposerMenu();
                      onOpenProviderSettings();
                    }}
                    className="calm-ctl mt-1 flex w-full cursor-pointer items-center justify-between border-t px-2 pt-1.5 pb-1 text-[11px] font-medium"
                    style={{ borderColor: "var(--border)", color: "var(--accent-ink)" }}
                  >
                    <span>{lang === "zh-CN" ? "管理账号与模型..." : "Manage Accounts & Models..."}</span>
                    <ChevronRight className="h-3 w-3" />
                  </button>
                )}
              </div>
            )}

            {openMenu === "effort" && (
              <div
                className="w-[164px] rounded-[9px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "推理档位" : "Reasoning"}
                </div>
                {activeModelEfforts.map((ef) => {
                  const active = ef === activeEffortKey;
                  return (
                    <button
                      key={ef}
                      type="button"
                      onClick={() => {
                        onChangeEffort(ef);
                        closeComposerMenu();
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2 py-1.5 text-[12px]"
                      style={{
                        background: active ? "var(--accent-tint)" : "transparent",
                        color: active ? "var(--accent-ink)" : "var(--text-primary)",
                        fontWeight: active ? 600 : 400,
                      }}
                    >
                      <span>{formatEffortLabel(ef, lang)}</span>
                      {active && <Check className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />}
                    </button>
                  );
                })}
              </div>
            )}

            {openMenu === "permission" && (
              <div
                className="w-[212px] rounded-[9px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "执行权限策略" : "Execution Permission"}
                </div>
                {PERMISSION_OPTIONS.map((perm) => {
                  const active = perm.id === activePermission.id;
                  return (
                    <button
                      key={perm.id}
                      type="button"
                      onClick={() => {
                        onChangePermission?.(perm.id);
                        closeComposerMenu();
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[6px] px-2 py-1.5 text-left"
                      style={{
                        background: active ? "var(--accent-tint)" : "transparent",
                      }}
                    >
                      <div className="min-w-0">
                        <div
                          className="text-[12px]"
                          style={{
                            color: active ? "var(--accent-ink)" : "var(--text-primary)",
                            fontWeight: active ? 600 : 500,
                          }}
                        >
                          {lang === "zh-CN" ? perm.zhLabel : perm.label}
                        </div>
                        <div className="truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                          {lang === "zh-CN" ? perm.zhDesc : perm.desc}
                        </div>
                      </div>
                      {active && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                    </button>
                  );
                })}
              </div>
            )}

            {openMenu === "project" && onChangeProject && (
              <div
                className="w-[224px] rounded-[9px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 px-2 py-0.5 text-[10.5px] font-semibold uppercase" style={{ color: "var(--text-faint)" }}>
                  {lang === "zh-CN" ? "关联项目" : "Project Association"}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onChangeProject("", "");
                    closeComposerMenu();
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2 py-1.5 text-left text-[12px]"
                  style={{
                    background: !session.project ? "var(--accent-tint)" : "transparent",
                    color: !session.project ? "var(--accent-ink)" : "var(--text-secondary)",
                    fontWeight: !session.project ? 600 : 400,
                  }}
                >
                  <span>{lang === "zh-CN" ? "默认项目（未绑定外部目录）" : "Default Project (Built-in)"}</span>
                  {!session.project && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                </button>
                {projects.length > 0 && (
                  <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                )}
                <div className="max-h-48 space-y-0.5 overflow-y-auto">
                  {projects.map((p) => {
                    const active =
                      (session.projectId && session.projectId === p.id) ||
                      session.project === p.name;
                    return (
                      <button
                        key={p.id}
                        type="button"
                        onClick={() => {
                          onChangeProject(p.id, p.name);
                          closeComposerMenu();
                        }}
                        className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[6px] px-2 py-1.5 text-left text-[12px]"
                        style={{
                          background: active ? "var(--accent-tint)" : "transparent",
                          color: active ? "var(--accent-ink)" : "var(--text-primary)",
                          fontWeight: active ? 600 : 400,
                        }}
                      >
                        <span className="flex min-w-0 items-center gap-1.5">
                          <Folder className="h-3 w-3 shrink-0 opacity-75" />
                          <span className="truncate">{p.name}</span>
                        </span>
                        {active && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            {openMenu === "team" && (
              <div
                className="w-60 rounded-[10px] border p-1.5"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(16px)",
                }}
              >
                <div className="mb-1 flex items-center justify-between px-2 py-1 text-[11px] font-semibold" style={{ color: "var(--text-faint)" }}>
                  <span>@TEAM</span>
                  <button
                    type="button"
                    onClick={() => {
                      closeComposerMenu();
                      onOpenTeamPanel();
                    }}
                    className="cursor-pointer font-medium"
                    style={{ color: "var(--accent-ink)" }}
                  >
                    {lang === "zh-CN" ? "查看 Team →" : "Open Team →"}
                  </button>
                </div>
                {agents.map((ag) => {
                  const handle = ag.mentionHandle || formatAgentMentionHandle(ag.name);
                  return (
                    <button
                      key={ag.id}
                      type="button"
                      onClick={() => {
                        onPickTeamHandle(handle);
                        closeComposerMenu();
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-[12px]"
                    >
                      <span className="flex min-w-0 items-center gap-1.5">
                        <SubAgentAvatar
                          src={ag.pack.avatarUrl ? resolveAssetUrl(ag.pack.avatarUrl) : ""}
                          alt={ag.name}
                          size={18}
                          active={ag.status === "running" || ag.status === "active"}
                          borderColor="var(--border)"
                        />
                        <span className="truncate font-medium" style={{ color: "var(--text-primary)" }}>
                          @{handle}
                        </span>
                      </span>
                      <span className="shrink-0 text-[11px]" style={{ color: "var(--text-faint)" }}>
                        {ag.group === "main" ? "Main" : ag.group}
                      </span>
                    </button>
                  );
                })}
              </div>
            )}
          </div>,
          document.body,
        )}
    </>
  );
}