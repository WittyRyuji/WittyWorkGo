import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  ArrowUpDown,
  ChevronDown,
  ChevronRight,
  FileCode2,
  FilePlus2,
  FileText,
  Folder,
  FolderPlus,
  MessageSquarePlus,
  Plus,
  Search,
  Settings,
} from "lucide-react";
import type {
  LanguageCode,
  ProjectFolderItem,
  SessionRecord,
  SessionSortMode,
  WorkspaceFile,
} from "../bridge/types";
import { t } from "../bridge/locale";

interface SidebarProps {
  lang: LanguageCode;
  width: number;
  projects: ProjectFolderItem[];
  files: WorkspaceFile[];
  activeFilePath: string;
  sessions: SessionRecord[];
  openTabIds: string[];
  activeSessionId: string;
  sessionSort: SessionSortMode;
  onChangeSessionSort: (mode: SessionSortMode) => void;
  onSelectFile: (path: string) => void;
  onSelectSession: (id: string) => void;
  onNewSession: (projectName?: string) => void;
  onNewProject: (name: string, path: string) => void;
  onCreateProjectEntry: (projectName: string, kind: "file" | "folder", entryName: string) => void;
  onOpenCommandPalette: () => void;
  onOpenSettings: () => void;
}

export function Sidebar({
  lang,
  width,
  projects,
  files,
  activeFilePath,
  sessions,
  openTabIds,
  activeSessionId,
  sessionSort,
  onChangeSessionSort,
  onSelectFile,
  onSelectSession,
  onNewSession,
  onNewProject,
  onCreateProjectEntry,
  onOpenCommandPalette,
  onOpenSettings,
}: SidebarProps) {
  const [expandedProjects, setExpandedProjects] = useState<Record<string, boolean>>({
    WittyWorkGo: true,
    AgentAvatarFramework: false,
  });
  const [sortMenuOpen, setSortMenuOpen] = useState(false);
  const [sweepingKey, setSweepingKey] = useState("");
  const [ctxMenu, setCtxMenu] = useState<{
    x: number;
    y: number;
    projectName: string;
  } | null>(null);
  const [creatingEntry, setCreatingEntry] = useState<{
    projectName: string;
    kind: "file" | "folder";
    draft: string;
  } | null>(null);
  const [addingProject, setAddingProject] = useState(false);
  const [newProjName, setNewProjName] = useState("");
  const ctxRef = useRef<HTMLDivElement>(null);
  const sortRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!ctxMenu && !sortMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (ctxMenu && ctxRef.current && !ctxRef.current.contains(e.target as Node)) {
        setCtxMenu(null);
      }
      if (sortMenuOpen && sortRef.current && !sortRef.current.contains(e.target as Node)) {
        setSortMenuOpen(false);
      }
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setCtxMenu(null);
        setSortMenuOpen(false);
      }
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onEsc);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onEsc);
    };
  }, [ctxMenu, sortMenuOpen]);

  const fireSweep = (key: string) => {
    setSweepingKey("");
    requestAnimationFrame(() => setSweepingKey(key));
  };

  const stateRank: Record<string, number> = {
    error: 0,
    asking: 1,
    working: 2,
    done: 3,
    idle: 4,
  };

  const sortedSessions = [...sessions].sort((a, b) => {
    if (sessionSort === "project") {
      const pCmp = a.project.localeCompare(b.project);
      return pCmp !== 0 ? pCmp : (a.updatedOrder ?? 99) - (b.updatedOrder ?? 99);
    }
    if (sessionSort === "status") {
      const sCmp = (stateRank[a.runState] ?? 9) - (stateRank[b.runState] ?? 9);
      return sCmp !== 0 ? sCmp : (a.updatedOrder ?? 99) - (b.updatedOrder ?? 99);
    }
    return (a.updatedOrder ?? 99) - (b.updatedOrder ?? 99);
  });

  const renderSessionRow = (s: SessionRecord) => {
    const active = s.id === activeSessionId;
    const isOpened = openTabIds.includes(s.id);
    const isError = s.runState === "error";
    const isWorking = s.runState === "working";
    const isAsking = s.runState === "asking";
    const isDone = s.runState === "done";
    const isUnopenedIdle = !isOpened && s.runState === "idle";

    const stateBorderColor = isError
      ? "rgba(209, 59, 75, 0.72)"
      : isWorking
        ? "rgba(26, 115, 232, 0.72)"
        : isAsking
          ? "rgba(245, 158, 11, 0.75)"
          : isDone
            ? "rgba(16, 163, 127, 0.72)"
            : isUnopenedIdle
              ? "var(--border-strong)"
              : active
                ? "var(--border-active)"
                : "var(--border-strong)";

    const activeBgColor = isError
      ? "var(--bg-session-active-err)"
      : isAsking
        ? "var(--bg-session-active-ask)"
        : isWorking
          ? "var(--bg-session-active-work)"
          : isDone
            ? "var(--bg-session-active-done)"
            : "var(--bg-session-active)";

    return (
      <button
        key={s.id}
        type="button"
        data-sweeping={sweepingKey === `sess:${s.id}` ? "true" : "false"}
        onClick={() => {
          onSelectSession(s.id);
          fireSweep(`sess:${s.id}`);
        }}
        className="calm-ctl border-flow-only flex w-full cursor-pointer flex-col gap-0.5 rounded-[7px] border px-2.5 py-1.5 text-left transition-colors"
        style={{
          background: active ? activeBgColor : "var(--bg-card)",
          borderColor: stateBorderColor,
          boxShadow: "var(--shadow-card)",
        }}
      >
        <div className="flex w-full items-center justify-between gap-2">
          <span
            className="flex min-w-0 items-center gap-1.5 text-[12.5px]"
            style={{
              color: active ? "var(--text-primary)" : "var(--text-body)",
              fontWeight: active ? 600 : 500,
            }}
          >
            {isWorking || isError ? (
              <span className="relative flex h-2 w-2 shrink-0 items-center justify-center">
                <span
                  className="absolute inset-0 animate-ping rounded-full opacity-75"
                  style={{ background: isError ? "#D13B4B" : "#1A73E8" }}
                />
                <span
                  className="relative h-2 w-2 animate-pulse rounded-full"
                  style={{ background: isError ? "#D13B4B" : "#1A73E8" }}
                />
              </span>
            ) : isAsking ? (
              <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: "#F59E0B" }} />
            ) : isDone ? (
              <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: "#10A37F" }} />
            ) : (
              <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: "var(--text-faint)" }} />
            )}
            <span className="truncate">{s.title}</span>
          </span>
          <span
            className="font-code shrink-0 text-[10.5px]"
            style={{
              color: isError
                ? "#D13B4B"
                : isWorking
                  ? "#1A73E8"
                  : isAsking
                    ? "#D97706"
                    : isDone
                      ? "#10A37F"
                      : "var(--text-faint)",
            }}
          >
            {s.updatedAgo}
          </span>
        </div>
        <div className="flex items-center justify-between gap-1.5 pl-3.5 text-[11px]">
          <span className="truncate" style={{ color: "var(--text-faint)" }}>
            {s.subtitle}
          </span>
          <span
            className="font-code shrink-0 rounded px-1 py-0 text-[9.5px]"
            style={{
              background: "transparent",
              color: "var(--text-faint)",
            }}
          >
            {s.project}
          </span>
        </div>
      </button>
    );
  };

  return (
    <aside
      className="relative flex h-full shrink-0 flex-col justify-between px-2.5 pt-3 pb-2.5 select-none"
      style={{
        width: `${width}px`,
        background: "var(--bg-rail)",
        backdropFilter: "blur(20px) saturate(130%)",
      }}
    >
      <div className="min-h-0 flex-1 overflow-y-auto pr-0.5">
        {/* Quick search trigger */}
        <button
          type="button"
          onClick={onOpenCommandPalette}
          className="calm-ctl mb-4 flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-2.5 py-1.5 text-[12px]"
          style={{
            background: "var(--bg-card)",
            borderColor: "var(--border)",
            boxShadow: "var(--shadow-card)",
            color: "var(--text-faint)",
          }}
        >
          <span className="flex items-center gap-2 truncate">
            <Search className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">{t(lang, "sidebar.search")}</span>
          </span>
          <span
            className="font-code shrink-0 rounded border px-1.5 py-0.5 text-[10.5px]"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border)",
              color: "var(--text-secondary)",
            }}
          >
            Ctrl K
          </span>
        </button>

        {/* PROJECTS (#13 right-click New File/Folder, #14 + New Project) */}
        <div className="mb-4">
          <div
            className="flex items-center justify-between px-2 pb-1.5 text-[11px] font-semibold tracking-[0.06em]"
            style={{ color: "var(--text-faint)" }}
          >
            <span>
              {t(lang, "sidebar.projects")} · {projects.length}
            </span>
            <button
              type="button"
              title={lang === "zh-CN" ? "新建 / 挂载项目" : "New / Add Project"}
              aria-label={lang === "zh-CN" ? "新建 / 挂载项目" : "New / Add Project"}
              onClick={() => setAddingProject((v) => !v)}
              className="calm-ctl flex h-5 w-5 cursor-pointer items-center justify-center rounded"
              style={{ color: "var(--text-secondary)" }}
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>

          {addingProject && (
            <div
              className="mb-2 space-y-2 rounded-[9px] border p-2.5"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-card)",
              }}
            >
              <div className="text-[11px] font-semibold" style={{ color: "var(--text-primary)" }}>
                {lang === "zh-CN" ? "挂载工作区项目" : "Add Workspace Project"}
              </div>
              <input
                autoFocus
                type="text"
                value={newProjName}
                onChange={(e) => setNewProjName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && newProjName.trim()) {
                    const name = newProjName.trim();
                    onNewProject(name, `D:\\Development\\${name}`);
                    setExpandedProjects((prev) => ({ ...prev, [name]: true }));
                    setNewProjName("");
                    setAddingProject(false);
                  } else if (e.key === "Escape") {
                    setAddingProject(false);
                  }
                }}
                placeholder={lang === "zh-CN" ? "项目名称..." : "Project name..."}
                className="w-full rounded-[6px] border px-2 py-1 text-[11.5px] outline-none"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border)",
                  color: "var(--text-primary)",
                }}
              />
              <div className="flex items-center justify-end gap-1.5">
                <button
                  type="button"
                  onClick={() => {
                    setAddingProject(false);
                    setNewProjName("");
                  }}
                  className="calm-ctl cursor-pointer rounded px-2 py-0.5 text-[11px]"
                  style={{ color: "var(--text-secondary)" }}
                >
                  {lang === "zh-CN" ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    if (!newProjName.trim()) return;
                    const name = newProjName.trim();
                    onNewProject(name, `D:\\Development\\${name}`);
                    setExpandedProjects((prev) => ({ ...prev, [name]: true }));
                    setNewProjName("");
                    setAddingProject(false);
                  }}
                  className="calm-ctl cursor-pointer rounded px-2.5 py-0.5 text-[11px] font-semibold"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {lang === "zh-CN" ? "添加" : "Add"}
                </button>
              </div>
            </div>
          )}

          <div className="space-y-1">
            {projects.map((proj) => {
              const isOpen = expandedProjects[proj.name] ?? true;
              const projFiles = files.filter((f) => f.project === proj.name);
              return (
                <div key={proj.id}>
                  <div
                    onContextMenu={(e) => {
                      e.preventDefault();
                      setCtxMenu({ x: e.clientX, y: e.clientY, projectName: proj.name });
                    }}
                    className="calm-ctl group flex w-full items-center justify-between rounded-md px-2 py-1.5 text-[12.5px] font-medium"
                    style={{ color: "var(--text-body)" }}
                  >
                    <button
                      type="button"
                      onClick={() =>
                        setExpandedProjects((prev) => ({ ...prev, [proj.name]: !isOpen }))
                      }
                      className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left"
                    >
                      {isOpen ? (
                        <ChevronDown className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--text-secondary)" }} />
                      ) : (
                        <ChevronRight className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--text-secondary)" }} />
                      )}
                      <span className="truncate">{proj.name}</span>
                    </button>
                    <span className="flex shrink-0 items-center gap-1">
                      <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                        {proj.branch}
                      </span>
                    </span>
                  </div>

                  {/* Inline New File / Folder input triggered by Right-Click on Project */}
                  {creatingEntry && creatingEntry.projectName === proj.name && (
                    <div className="mt-1 mb-1 pl-4">
                      <div
                        className="flex items-center gap-1.5 rounded-md border px-2 py-1"
                        style={{ background: "var(--bg-card)", borderColor: "var(--border-active)" }}
                      >
                        {creatingEntry.kind === "folder" ? (
                          <FolderPlus className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                        ) : (
                          <FilePlus2 className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                        )}
                        <input
                          autoFocus
                          type="text"
                          value={creatingEntry.draft}
                          onChange={(e) =>
                            setCreatingEntry((prev) => (prev ? { ...prev, draft: e.target.value } : null))
                          }
                          onKeyDown={(e) => {
                            if (e.key === "Enter" && creatingEntry.draft.trim()) {
                              onCreateProjectEntry(
                                proj.name,
                                creatingEntry.kind,
                                creatingEntry.draft.trim(),
                              );
                              setExpandedProjects((prev) => ({ ...prev, [proj.name]: true }));
                              setCreatingEntry(null);
                            } else if (e.key === "Escape") {
                              setCreatingEntry(null);
                            }
                          }}
                          onBlur={() => setCreatingEntry(null)}
                          placeholder={
                            creatingEntry.kind === "folder"
                              ? lang === "zh-CN"
                                ? "新文件夹名..."
                                : "New folder name..."
                              : lang === "zh-CN"
                                ? "新文件名..."
                                : "New file name..."
                          }
                          className="font-code min-w-0 flex-1 bg-transparent text-[11.5px] outline-none"
                          style={{ color: "var(--text-primary)" }}
                        />
                      </div>
                    </div>
                  )}

                  {isOpen && (
                    <div
                      onContextMenu={(e) => {
                        e.preventDefault();
                        setCtxMenu({ x: e.clientX, y: e.clientY, projectName: proj.name });
                      }}
                      className="mt-0.5 space-y-0.5 pl-3"
                    >
                      {projFiles.length === 0 ? (
                        <div className="px-2 py-1 text-[11px]" style={{ color: "var(--text-faint)" }}>
                          {lang === "zh-CN" ? "右键新建文件 / 文件夹" : "Right-click to add files"}
                        </div>
                      ) : (
                        projFiles.map((f) => {
                          const active = f.path === activeFilePath;
                          return (
                            <button
                              key={f.path}
                              type="button"
                              data-sweeping={sweepingKey === `file:${f.path}` ? "true" : "false"}
                              onClick={() => {
                                if (f.kind !== "folder") {
                                  onSelectFile(f.path);
                                }
                                fireSweep(`file:${f.path}`);
                              }}
                              className="calm-ctl border-flow-only flex w-full cursor-pointer items-center justify-between rounded-md border px-2 py-1 text-[12px]"
                              style={{
                                background: active ? "var(--accent-tint)" : "transparent",
                                borderColor: active ? "var(--border-active)" : "transparent",
                                color: active ? "var(--text-primary)" : "var(--text-secondary)",
                                fontWeight: active ? 600 : 400,
                              }}
                            >
                              <span className="flex min-w-0 items-center gap-1.5">
                                {f.kind === "folder" ? (
                                  <Folder className="h-3.5 w-3.5 shrink-0 opacity-75" />
                                ) : f.lang === "markdown" ? (
                                  <FileText className="h-3.5 w-3.5 shrink-0 opacity-75" />
                                ) : (
                                  <FileCode2 className="h-3.5 w-3.5 shrink-0 opacity-75" />
                                )}
                                <span className="font-code truncate">{f.name}</span>
                              </span>
                              {(f.added > 0 || f.removed > 0) && (
                                <span className="font-code shrink-0 text-[11px]">
                                  <span style={{ color: "var(--status-ok)" }}>+{f.added}</span>
                                  {f.removed > 0 && (
                                    <span className="ml-1" style={{ color: "var(--status-err)" }}>
                                      -{f.removed}
                                    </span>
                                  )}
                                </span>
                              )}
                            </button>
                          );
                        })
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </div>

        {/* SESSIONS (#10 Multi-project matching layout + Sort options on right, #11 Persistent status-colored 1px borders) */}
        <div>
          <div
            className="flex items-center justify-between px-2 pb-1.5 text-[11px] font-semibold tracking-[0.06em]"
            style={{ color: "var(--text-faint)" }}
          >
            <span>
              {t(lang, "sidebar.sessions")} · {sessions.length}
            </span>
            <div ref={sortRef} className="relative flex items-center gap-0.5">
              <button
                type="button"
                title={lang === "zh-CN" ? "切换会话排序方式" : "Sort Sessions"}
                onClick={() => setSortMenuOpen((v) => !v)}
                className="calm-ctl flex h-5 items-center gap-1 rounded px-1.5 text-[10px] font-medium"
                style={{
                  color: sortMenuOpen ? "var(--accent-ink)" : "var(--text-secondary)",
                  background: sortMenuOpen ? "var(--accent-tint)" : "transparent",
                }}
              >
                <ArrowUpDown className="h-3 w-3" />
                <span>
                  {sessionSort === "recent"
                    ? lang === "zh-CN"
                      ? "时间"
                      : "Time"
                    : sessionSort === "project"
                      ? lang === "zh-CN"
                        ? "项目"
                        : "Proj"
                      : lang === "zh-CN"
                        ? "状态"
                        : "State"}
                </span>
              </button>
              <button
                type="button"
                title={t(lang, "tab.new")}
                onClick={() => onNewSession(projects[0]?.name)}
                className="calm-ctl flex h-5 w-5 cursor-pointer items-center justify-center rounded"
                style={{ color: "var(--text-secondary)" }}
              >
                <Plus className="h-3.5 w-3.5" />
              </button>

              {sortMenuOpen && (
                <div
                  className="absolute top-6 right-0 z-40 w-36 rounded-[9px] border p-1"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: "var(--border-strong)",
                    boxShadow: "var(--shadow-float)",
                  }}
                >
                  {(
                    [
                      { id: "recent", zh: "按最近时间", en: "By Recent Time" },
                      { id: "project", zh: "按所属项目", en: "By Project" },
                      { id: "status", zh: "按运行状态", en: "By Status" },
                    ] as const
                  ).map((opt) => (
                    <button
                      key={opt.id}
                      type="button"
                      onClick={() => {
                        onChangeSessionSort(opt.id);
                        setSortMenuOpen(false);
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left text-[11.5px] font-medium"
                      style={{
                        background: sessionSort === opt.id ? "var(--accent-tint)" : "transparent",
                        color: sessionSort === opt.id ? "var(--accent-ink)" : "var(--text-primary)",
                      }}
                    >
                      <span>{lang === "zh-CN" ? opt.zh : opt.en}</span>
                      {sessionSort === opt.id && (
                        <span className="h-1.5 w-1.5 rounded-full" style={{ background: "var(--accent)" }} />
                      )}
                    </button>
                  ))}
                </div>
              )}
            </div>
          </div>

          {sessionSort === "project" ? (
            <div className="space-y-2">
              {Array.from(new Set(sortedSessions.map((s) => s.project))).map((projName) => (
                <div key={projName} className="space-y-1">
                  <div
                    className="flex items-center justify-between px-2 pt-0.5 text-[10.5px] font-semibold"
                    style={{ color: "var(--text-faint)" }}
                  >
                    <span className="truncate">{projName}</span>
                    <span className="font-code">
                      {sortedSessions.filter((s) => s.project === projName).length}
                    </span>
                  </div>
                  <div className="space-y-[3px]">
                    {sortedSessions.filter((s) => s.project === projName).map(renderSessionRow)}
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div className="space-y-[3px]">{sortedSessions.map(renderSessionRow)}</div>
          )}
        </div>
      </div>

      {/* Bottom-left pinned utility footer (Settings ONLY) */}
      <div className="mt-2 flex flex-col gap-0.5 border-t pt-2" style={{ borderColor: "var(--border)" }}>
        <button
          type="button"
          onClick={onOpenSettings}
          className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-md px-2.5 py-2 text-[12.5px] font-medium"
          style={{ color: "var(--text-secondary)" }}
        >
          <span className="flex items-center gap-2.5">
            <Settings className="h-4 w-4 shrink-0" />
            <span>{t(lang, "sidebar.settings")}</span>
          </span>
          <span
            className="font-code rounded border px-1.5 py-0.5 text-[10px]"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border)",
              color: "var(--text-faint)",
            }}
          >
            Ctrl ,
          </span>
        </button>
      </div>

      {/* Project Right-Click Context Menu rendered via React Portal into document.body at z-[120] (#9 Zero coordinate drift, #17 Zero occlusion) */}
      {ctxMenu &&
        createPortal(
          <div
            ref={ctxRef}
            className="fixed z-[120] w-48 rounded-[9px] border p-1 shadow-lg"
            style={{
              left: Math.min(ctxMenu.x, (typeof window !== "undefined" ? window.innerWidth : 1600) - 208),
              top: Math.min(ctxMenu.y, (typeof window !== "undefined" ? window.innerHeight : 900) - 160),
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(16px)",
            }}
          >
            <div
              className="font-code border-b px-2.5 py-1 text-[10.5px] font-semibold"
              style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
            >
              {ctxMenu.projectName}
            </div>
            <button
              type="button"
              onClick={() => {
                setCreatingEntry({ projectName: ctxMenu.projectName, kind: "file", draft: "" });
                setExpandedProjects((prev) => ({ ...prev, [ctxMenu.projectName]: true }));
                setCtxMenu(null);
              }}
              className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
              style={{ color: "var(--text-primary)" }}
            >
              <FilePlus2 className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
              <span>{lang === "zh-CN" ? "新建文件..." : "New File..."}</span>
            </button>
            <button
              type="button"
              onClick={() => {
                setCreatingEntry({ projectName: ctxMenu.projectName, kind: "folder", draft: "" });
                setExpandedProjects((prev) => ({ ...prev, [ctxMenu.projectName]: true }));
                setCtxMenu(null);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
              style={{ color: "var(--text-primary)" }}
            >
              <FolderPlus className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
              <span>{lang === "zh-CN" ? "新建文件夹..." : "New Folder..."}</span>
            </button>
            <button
              type="button"
              onClick={() => {
                onNewSession(ctxMenu.projectName);
                setCtxMenu(null);
              }}
              className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 border-t px-2.5 py-1.5 pt-2 text-left text-[12px]"
              style={{ borderColor: "var(--border)", color: "var(--text-primary)" }}
            >
              <MessageSquarePlus className="h-3.5 w-3.5" style={{ color: "var(--status-ok)" }} />
              <span>{lang === "zh-CN" ? "在此项目新建会话" : "New Session in Project"}</span>
            </button>
          </div>,
          document.body,
        )}
    </aside>
  );
}
