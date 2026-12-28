import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  Archive,
  ArchiveRestore,
  ArrowUpCircle,
  ArrowUpDown,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  CopyPlus,
  FileCode2,
  FilePlus2,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  GitFork,
  Layers,
  MessageSquarePlus,
  Pencil,
  Pin,
  PinOff,
  Plus,
  Search,
  Settings,
  Trash2,
} from "lucide-react";
import type {
  LanguageCode,
  ProjectFolderItem,
  ProviderSummary,
  SessionRecord,
  SessionSortMode,
  WorkspaceFile,
} from "../bridge/types";
import { classifySessionBackend } from "../bridge/mappers";
import { t } from "../bridge/locale";

const SESSION_DRAG_MIME = "application/x-wittyworkgo-session";

interface SidebarProps {
  lang: LanguageCode;
  width: number;
  workspaces: Array<{ id: string; name: string; projectCount: number }>;
  activeWorkspaceId: string;
  onSelectWorkspace: (id: string) => void;
  onCreateWorkspace: (name: string) => Promise<void> | void;
  onDeleteWorkspace?: (id: string) => Promise<void> | void;
  projects: ProjectFolderItem[];
  files: WorkspaceFile[];
  activeFilePath: string;
  sessions: SessionRecord[];
  providers?: ProviderSummary[];
  openTabIds: string[];
  activeSessionId: string;
  sessionSort: SessionSortMode;
  sessionOrder?: string[];
  onChangeSessionSort: (mode: SessionSortMode) => void;
  onSelectFile: (path: string) => void;
  onSelectSession: (id: string) => void;
  onNewSession: (projectName?: string) => void;
  onPinSession?: (sid: string, pinned: boolean) => void;
  onArchiveSession?: (sid: string, archived: boolean) => void;
  onRenameSession?: (sid: string, title: string) => void;
  onAssignSessionProject?: (sid: string, projectId: string, projectName: string) => void;
  onForkSession?: (sid: string, uptoTurnSeq?: number) => void;
  onDeleteSession?: (sid: string) => void;
  onReorderSession?: (draggedId: string, targetId: string, after: boolean) => void;
  onOpenAddProjectModal: () => void;
  onRevealDefaultProject?: () => void;
  onRemoveProject?: (projectId: string) => void;
  onCreateProjectEntry: (projectName: string, kind: "file" | "folder", entryName: string) => void;
  onOpenCommandPalette: () => void;
  onOpenSettings: () => void;
  updateAvailable?: { version: string; releaseUrl?: string } | null;
  onOpenUpdate?: () => void;
}

export function Sidebar({
  lang,
  width,
  workspaces,
  activeWorkspaceId,
  onSelectWorkspace,
  onCreateWorkspace,
  onDeleteWorkspace,
  projects,
  files,
  activeFilePath,
  sessions,
  openTabIds,
  activeSessionId,
  sessionSort,
  sessionOrder = [],
  onChangeSessionSort,
  onSelectFile,
  onSelectSession,
  onNewSession,
  onPinSession,
  onArchiveSession,
  onRenameSession,
  onAssignSessionProject,
  onForkSession,
  onDeleteSession,
  onReorderSession,
  onOpenAddProjectModal,
  onRevealDefaultProject,
  onRemoveProject,
  onCreateProjectEntry,
  onOpenCommandPalette,
  onOpenSettings,
  updateAvailable = null,
  onOpenUpdate,
}: SidebarProps) {
  const [expandedProjects, setExpandedProjects] = useState<Record<string, boolean>>({
    WittyWorkGo: true,
    AgentAvatarFramework: false,
  });
  const [sortMenuOpen, setSortMenuOpen] = useState(false);
  const [wsMenuOpen, setWsMenuOpen] = useState(false);
  const [newWsName, setNewWsName] = useState("");
  const [wsError, setWsError] = useState("");
  const [sweepingKey, setSweepingKey] = useState("");
  const [ctxMenu, setCtxMenu] = useState<{
    x: number;
    y: number;
    projectId: string;
    projectName: string;
  } | null>(null);
  const [sessCtxMenu, setSessCtxMenu] = useState<{
    x: number;
    y: number;
    session: SessionRecord;
    subPanel: null | "project" | "branch";
  } | null>(null);
  const [renamingSession, setRenamingSession] = useState<{ id: string; draft: string } | null>(null);
  const [archivedOpen, setArchivedOpen] = useState(false);
  const [dropHint, setDropHint] = useState<{ id: string; pos: "before" | "after" } | null>(null);
  const draggedSessionIdRef = useRef<string | null>(null);
  const [creatingEntry, setCreatingEntry] = useState<{
    projectName: string;
    kind: "file" | "folder";
    draft: string;
  } | null>(null);
  const ctxRef = useRef<HTMLDivElement>(null);
  const sessCtxRef = useRef<HTMLDivElement>(null);
  const sortRef = useRef<HTMLDivElement>(null);
  const wsRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!ctxMenu && !sessCtxMenu && !sortMenuOpen && !wsMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (ctxMenu && ctxRef.current && !ctxRef.current.contains(e.target as Node)) {
        setCtxMenu(null);
      }
      if (sessCtxMenu && sessCtxRef.current && !sessCtxRef.current.contains(e.target as Node)) {
        setSessCtxMenu(null);
      }
      if (sortMenuOpen && sortRef.current && !sortRef.current.contains(e.target as Node)) {
        setSortMenuOpen(false);
      }
      if (wsMenuOpen && wsRef.current && !wsRef.current.contains(e.target as Node)) {
        setWsMenuOpen(false);
        setWsError("");
      }
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setCtxMenu(null);
        setSessCtxMenu(null);
        setSortMenuOpen(false);
        setWsMenuOpen(false);
        setWsError("");
      }
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onEsc);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onEsc);
    };
  }, [ctxMenu, sessCtxMenu, sortMenuOpen, wsMenuOpen]);

  const activeWorkspace =
    workspaces.find((w) => w.id === activeWorkspaceId) ?? workspaces[0] ?? { id: "default", name: "Default", projectCount: projects.length };

  const submitNewWorkspace = async () => {
    const clean = newWsName.trim();
    if (!clean) return;
    setWsError("");
    try {
      await onCreateWorkspace(clean);
      setNewWsName("");
      setWsMenuOpen(false);
    } catch (err) {
      setWsError(err instanceof Error ? err.message : String(err));
    }
  };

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

  const orderIndexMap = new Map(sessionOrder.map((id, i) => [id, i]));

  const compareSessions = (a: SessionRecord, b: SessionRecord): number => {
    if (sessionSort === "manual") {
      const ia = orderIndexMap.has(a.id) ? orderIndexMap.get(a.id)! : 999999;
      const ib = orderIndexMap.has(b.id) ? orderIndexMap.get(b.id)! : 999999;
      if (ia !== ib) return ia - ib;
      return (a.updatedOrder ?? 99) - (b.updatedOrder ?? 99);
    }
    if (sessionSort === "project") {
      const pCmp = a.project.localeCompare(b.project);
      return pCmp !== 0 ? pCmp : (a.updatedOrder ?? 99) - (b.updatedOrder ?? 99);
    }
    if (sessionSort === "status") {
      const sCmp = (stateRank[a.runState] ?? 9) - (stateRank[b.runState] ?? 9);
      return sCmp !== 0 ? sCmp : (a.updatedOrder ?? 99) - (b.updatedOrder ?? 99);
    }
    return (a.updatedOrder ?? 99) - (b.updatedOrder ?? 99);
  };

  const realSessions = sessions.filter((s) => !(s.id === "draft-session" && s.messages.length === 0));
  const archivedSessions = realSessions.filter((s) => s.archived).sort(compareSessions);
  const activeListSessions = realSessions.filter((s) => !s.archived);
  const pinnedSessions = activeListSessions.filter((s) => s.pinned).sort(compareSessions);
  const sortedSessions = activeListSessions.filter((s) => !s.pinned).sort(compareSessions);
  const visibleActiveCount = pinnedSessions.length + sortedSessions.length;

  const renderSessionRow = (s: SessionRecord) => {
    const active = s.id === activeSessionId;
    const isOpened = openTabIds.includes(s.id) && s.id !== "draft-session";
    const isError = s.runState === "error";
    const isWorking = s.runState === "working";
    const isAsking = s.runState === "asking";
    const isDone = s.runState === "done";
    const isOnline = isDone || isOpened;
    const isUnopenedIdle = !isOpened && s.runState === "idle";
    const backendLabel = classifySessionBackend(s.model);
    const projectLabel = s.project?.trim() || "";
    const isRenaming = renamingSession?.id === s.id;
    const rowDrop = dropHint?.id === s.id ? dropHint.pos : null;

    const stateBorderColor = isError
      ? "rgba(209, 59, 75, 0.72)"
      : isWorking
        ? "rgba(26, 115, 232, 0.72)"
        : isAsking
          ? "rgba(245, 158, 11, 0.75)"
          : active
            ? "var(--border-active)"
            : isOnline
              ? "rgba(16, 163, 127, 0.62)"
              : isUnopenedIdle
                ? "var(--border-strong)"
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

    const canDropHere = (dragId: string | null): boolean => {
      if (!dragId || dragId === s.id || !onReorderSession) return false;
      const dragged = realSessions.find((item) => item.id === dragId);
      if (!dragged) return false;
      return Boolean(dragged.pinned) === Boolean(s.pinned) && !dragged.archived && !s.archived;
    };

    return (
      <div
        key={s.id}
        draggable={!isRenaming && Boolean(onReorderSession)}
        onDragStart={(e) => {
          draggedSessionIdRef.current = s.id;
          e.dataTransfer.setData(SESSION_DRAG_MIME, s.id);
          e.dataTransfer.effectAllowed = "move";
        }}
        onDragEnd={() => {
          draggedSessionIdRef.current = null;
          setDropHint(null);
        }}
        onDragOver={(e) => {
          if (!canDropHere(draggedSessionIdRef.current)) {
            if (dropHint?.id === s.id) setDropHint(null);
            return;
          }
          e.preventDefault();
          e.dataTransfer.dropEffect = "move";
          const rect = e.currentTarget.getBoundingClientRect();
          const pos = e.clientY > rect.top + rect.height / 2 ? "after" : "before";
          setDropHint({ id: s.id, pos });
        }}
        onDragLeave={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null) && dropHint?.id === s.id) {
            setDropHint(null);
          }
        }}
        onDrop={(e) => {
          setDropHint(null);
          const dragId = draggedSessionIdRef.current || e.dataTransfer.getData(SESSION_DRAG_MIME);
          draggedSessionIdRef.current = null;
          if (!canDropHere(dragId) || !dragId) return;
          e.preventDefault();
          e.stopPropagation();
          const rect = e.currentTarget.getBoundingClientRect();
          onReorderSession?.(dragId, s.id, e.clientY > rect.top + rect.height / 2);
        }}
        className="relative"
      >
        {rowDrop === "before" && (
          <div
            className="pointer-events-none absolute -top-[2px] right-1 left-1 z-20 h-[2px] rounded-full"
            style={{ background: "var(--accent)" }}
          />
        )}
        <button
          type="button"
          data-sweeping={sweepingKey === `sess:${s.id}` ? "true" : "false"}
          data-session-online={isOnline ? "true" : "false"}
          data-session-backend={backendLabel}
          onClick={() => {
            if (isRenaming) return;
            onSelectSession(s.id);
            fireSweep(`sess:${s.id}`);
          }}
          onContextMenu={(e) => {
            e.preventDefault();
            e.stopPropagation();
            setCtxMenu(null);
            setSessCtxMenu({ x: e.clientX, y: e.clientY, session: s, subPanel: null });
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
              className="flex min-w-0 flex-1 items-center gap-1.5 text-[12.5px]"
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
              ) : isOnline ? (
                <span
                  title={lang === "zh-CN" ? "在线" : "Online"}
                  className="h-2 w-2 shrink-0 rounded-full"
                  style={{ background: "#10A37F" }}
                />
              ) : (
                <span
                  title={lang === "zh-CN" ? "离线" : "Offline"}
                  className="h-2 w-2 shrink-0 rounded-full"
                  style={{ background: "var(--text-faint)" }}
                />
              )}
              {isRenaming ? (
                <input
                  autoFocus
                  type="text"
                  value={renamingSession.draft}
                  onClick={(e) => e.stopPropagation()}
                  onChange={(e) =>
                    setRenamingSession((prev) => (prev ? { ...prev, draft: e.target.value } : null))
                  }
                  onKeyDown={(e) => {
                    e.stopPropagation();
                    if (e.key === "Enter" && renamingSession.draft.trim()) {
                      onRenameSession?.(s.id, renamingSession.draft.trim());
                      setRenamingSession(null);
                    } else if (e.key === "Escape") {
                      setRenamingSession(null);
                    }
                  }}
                  onBlur={() => {
                    if (renamingSession?.draft.trim() && renamingSession.draft.trim() !== s.title) {
                      onRenameSession?.(s.id, renamingSession.draft.trim());
                    }
                    setRenamingSession(null);
                  }}
                  className="min-w-0 flex-1 rounded border px-1 py-0 text-[12px] outline-none"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: "var(--border-active)",
                    color: "var(--text-primary)",
                  }}
                />
              ) : (
                <span className="truncate">{s.title}</span>
              )}
            </span>
            <span className="flex shrink-0 items-center gap-1">
              {s.pinned && (
                <Pin className="h-2.5 w-2.5 shrink-0" style={{ color: "var(--accent)" }} />
              )}
              <span
                className="font-code text-[10.5px]"
                style={{
                  color: isError
                    ? "#D13B4B"
                    : isWorking
                      ? "#1A73E8"
                      : isAsking
                        ? "#D97706"
                        : isOnline
                          ? "#10A37F"
                          : "var(--text-faint)",
                }}
              >
                {s.updatedAgo}
              </span>
            </span>
          </div>
          <div className="flex items-center justify-between gap-1.5 pl-3.5 text-[11px]">
            <span
              className="font-code min-w-0 truncate text-[10.5px]"
              style={{
                color: "var(--text-faint)",
              }}
            >
              {backendLabel}
            </span>
            <span
              title={projectLabel || t(lang, "sidebar.default_project")}
              className="font-code max-w-[54%] shrink-0 truncate rounded border px-1.5 py-[0.5px] text-[9.5px]"
              style={{
                background: projectLabel ? "var(--bg-card-soft)" : "transparent",
                borderColor: projectLabel ? "var(--border)" : "transparent",
                color: projectLabel ? "var(--text-secondary)" : "var(--text-faint)",
              }}
            >
              {projectLabel || t(lang, "sidebar.default_project")}
            </span>
          </div>
        </button>
        {rowDrop === "after" && (
          <div
            className="pointer-events-none absolute right-1 -bottom-[2px] left-1 z-20 h-[2px] rounded-full"
            style={{ background: "var(--accent)" }}
          />
        )}
      </div>
    );
  };

  return (
    <aside
      className="relative z-10 flex h-full shrink-0 flex-col justify-between px-2.5 pt-3 pb-2.5 select-none"
      style={{
        width: `${width}px`,
        background: "var(--bg-rail)",
        backdropFilter: "var(--rail-backdrop)",
      }}
    >
      <div className="min-h-0 flex-1 overflow-y-auto pr-0.5">
        {/* Quick search trigger */}
        <button
          type="button"
          onClick={onOpenCommandPalette}
          className="calm-ctl mb-1.5 flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-2.5 py-1.5 text-[12px]"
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

        {/* Quick New Conversation action directly under Search */}
        <button
          type="button"
          data-sidebar-new-conv-btn="true"
          onClick={() => onNewSession(projects[0]?.name)}
          className="calm-ctl mb-2.5 flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-2.5 py-1.5 text-[12px] font-medium"
          style={{
            background: activeSessionId === "draft-session" ? "var(--accent-tint)" : "var(--bg-card)",
            borderColor: activeSessionId === "draft-session" ? "var(--border-active)" : "var(--border)",
            boxShadow: "var(--shadow-card)",
            color: activeSessionId === "draft-session" ? "var(--accent-ink)" : "var(--text-primary)",
          }}
        >
          <span className="flex items-center gap-2 truncate">
            <MessageSquarePlus className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
            <span className="truncate">
              {lang === "zh-CN" ? "新建对话" : "New Conversation"}
            </span>
          </span>
          <span
            className="font-code shrink-0 rounded border px-1.5 py-0.5 text-[10.5px]"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border)",
              color: "var(--text-secondary)",
            }}
          >
            Ctrl N
          </span>
        </button>

        {/* WORKSPACE SWITCHER (#3 Create & Switch Workspaces) */}
        <div ref={wsRef} className="relative mb-3" data-workspace-switcher="true">
          <button
            type="button"
            onClick={() => {
              setWsMenuOpen((v) => !v);
              setWsError("");
            }}
            className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-2.5 py-1.5 text-[12px]"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: wsMenuOpen ? "var(--border-active)" : "var(--border)",
              color: "var(--text-primary)",
            }}
          >
            <span className="flex min-w-0 items-center gap-2">
              <Layers className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
              <span className="truncate font-medium">{activeWorkspace.name}</span>
            </span>
            <span className="flex shrink-0 items-center gap-1.5">
              <span
                className="font-code rounded px-1 py-0 text-[10px]"
                style={{ background: "var(--bg-card)", color: "var(--text-faint)" }}
              >
                {activeWorkspace.projectCount}
              </span>
              <ChevronDown
                className={`h-3.5 w-3.5 transition-transform ${wsMenuOpen ? "rotate-180" : ""}`}
                style={{ color: "var(--text-faint)" }}
              />
            </span>
          </button>

          {wsMenuOpen && (
            <div
              data-workspace-menu="true"
              data-witty-overlay="true"
              className="mt-1.5 space-y-1.5 rounded-[9px] border p-2"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
              }}
            >
              <div
                className="px-1 text-[10px] font-semibold tracking-[0.06em] uppercase"
                style={{ color: "var(--text-faint)" }}
              >
                {lang === "zh-CN" ? "工作区列表" : "Workspaces"}
              </div>
              <div className="max-h-36 space-y-0.5 overflow-y-auto">
                {workspaces.map((ws) => {
                  const selected = ws.id === activeWorkspace.id;
                  return (
                    <div
                      key={ws.id}
                      className="flex items-center justify-between gap-1 rounded-[6px] px-1.5 py-1"
                      style={{
                        background: selected ? "var(--accent-tint)" : "transparent",
                      }}
                    >
                      <button
                        type="button"
                        onClick={() => {
                          onSelectWorkspace(ws.id);
                          setWsMenuOpen(false);
                        }}
                        className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left text-[12px]"
                        style={{
                          color: selected ? "var(--accent-ink)" : "var(--text-body)",
                          fontWeight: selected ? 600 : 500,
                        }}
                      >
                        {selected ? (
                          <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                        ) : (
                          <span className="inline-block h-3.5 w-3.5 shrink-0" />
                        )}
                        <span className="truncate">{ws.name}</span>
                        <span className="font-code ml-auto text-[10px]" style={{ color: "var(--text-faint)" }}>
                          {ws.projectCount}
                        </span>
                      </button>
                      {workspaces.length > 1 && onDeleteWorkspace && (
                        <button
                          type="button"
                          title={lang === "zh-CN" ? "删除工作区（不删除磁盘文件）" : "Delete workspace (keeps disk files)"}
                          onClick={(e) => {
                            e.stopPropagation();
                            void onDeleteWorkspace(ws.id);
                          }}
                          className="calm-ctl flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded opacity-65 hover:opacity-100"
                          style={{ color: "var(--text-faint)" }}
                        >
                          <Trash2 className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                  );
                })}
              </div>

              <div className="border-t pt-1.5" style={{ borderColor: "var(--border)" }}>
                <div className="flex items-center gap-1">
                  <input
                    type="text"
                    value={newWsName}
                    onChange={(e) => setNewWsName(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") void submitNewWorkspace();
                    }}
                    placeholder={lang === "zh-CN" ? "新建工作区名称..." : "New workspace name..."}
                    className="min-w-0 flex-1 rounded-[6px] border px-2 py-1 text-[11.5px] outline-none"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border)",
                      color: "var(--text-primary)",
                    }}
                  />
                  <button
                    type="button"
                    disabled={!newWsName.trim()}
                    onClick={() => void submitNewWorkspace()}
                    className="cursor-pointer rounded-[6px] px-2 py-1 text-[11px] font-semibold disabled:opacity-40"
                    style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                  >
                    <Plus className="h-3.5 w-3.5" />
                  </button>
                </div>
                {wsError && (
                  <div className="mt-1 text-[10.5px]" style={{ color: "var(--status-err)" }}>
                    {wsError}
                  </div>
                )}
              </div>
            </div>
          )}
        </div>

        {/* PROJECTS (#3 Unified Real Mount / Create Project Modal, #13 Right-Click New File/Folder) */}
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
              data-add-project-btn="true"
              title={lang === "zh-CN" ? "新建或挂载项目" : "New / Mount Project"}
              aria-label={lang === "zh-CN" ? "新建或挂载项目" : "New / Mount Project"}
              onClick={onOpenAddProjectModal}
              className="calm-ctl flex h-5 w-5 cursor-pointer items-center justify-center rounded"
              style={{ color: "var(--text-secondary)" }}
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>

          {projects.length === 0 && (
            <button
              type="button"
              onClick={onOpenAddProjectModal}
              className="calm-ctl mb-1 flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-[7px] border border-dashed px-2.5 py-2 text-[11.5px]"
              style={{
                borderColor: "var(--border-strong)",
                color: "var(--text-faint)",
              }}
            >
              <FolderPlus className="h-3.5 w-3.5" />
              <span>{lang === "zh-CN" ? "挂载或新建项目目录" : "Mount or create a project"}</span>
            </button>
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
                      setCtxMenu({ x: e.clientX, y: e.clientY, projectId: proj.id, projectName: proj.name });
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
                        setCtxMenu({ x: e.clientX, y: e.clientY, projectId: proj.id, projectName: proj.name });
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
              {t(lang, "sidebar.sessions")} · {visibleActiveCount}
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
                  {sessionSort === "manual"
                    ? lang === "zh-CN"
                      ? "手动"
                      : "Manual"
                    : sessionSort === "recent"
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
                  data-witty-overlay="true"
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
                      { id: "manual", zh: "手动拖拽排序", en: "Manual Order" },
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

          {/* Pinned sessions partition */}
          {pinnedSessions.length > 0 && (
            <div className="mb-2 space-y-[3px]">
              <div
                className="flex items-center gap-1 px-2 pt-0.5 text-[10px] font-semibold tracking-[0.05em] uppercase"
                style={{ color: "var(--text-faint)" }}
              >
                <Pin className="h-2.5 w-2.5" style={{ color: "var(--accent)" }} />
                <span>{lang === "zh-CN" ? `已置顶 · ${pinnedSessions.length}` : `Pinned · ${pinnedSessions.length}`}</span>
              </div>
              {pinnedSessions.map(renderSessionRow)}
            </div>
          )}

          {sessionSort === "project" ? (
            <div className="space-y-2">
              {Array.from(new Set(sortedSessions.map((s) => s.project))).map((projName) => (
                <div key={projName} className="space-y-1">
                  <div
                    className="flex items-center justify-between gap-1 px-2 pt-0.5 text-[10.5px] font-semibold"
                    style={{ color: "var(--text-faint)" }}
                  >
                    <span className="truncate">
                      {projName || t(lang, "sidebar.default_project")}
                    </span>
                    <span className="flex shrink-0 items-center gap-1">
                      {!projName && onRevealDefaultProject && (
                        <button
                          type="button"
                          data-reveal-default-project-btn="true"
                          title={t(lang, "sidebar.reveal_default_project")}
                          aria-label={t(lang, "sidebar.reveal_default_project")}
                          onClick={onRevealDefaultProject}
                          className="calm-ctl flex h-4 w-4 cursor-pointer items-center justify-center rounded"
                          style={{ color: "var(--text-secondary)" }}
                        >
                          <FolderOpen className="h-3 w-3" />
                        </button>
                      )}
                      <span className="font-code">
                        {sortedSessions.filter((s) => s.project === projName).length}
                      </span>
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

          {/* Collapsible Archived Sessions Drawer */}
          {archivedSessions.length > 0 && (
            <div className="mt-3">
              <button
                type="button"
                onClick={() => setArchivedOpen((v) => !v)}
                className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-md px-2 py-1 text-[10.5px] font-semibold"
                style={{ color: "var(--text-faint)" }}
              >
                <span className="flex items-center gap-1.5">
                  {archivedOpen ? (
                    <ChevronDown className="h-3 w-3" />
                  ) : (
                    <ChevronRight className="h-3 w-3" />
                  )}
                  <Archive className="h-3 w-3" />
                  <span>
                    {lang === "zh-CN"
                      ? `已归档 · ${archivedSessions.length}`
                      : `Archived · ${archivedSessions.length}`}
                  </span>
                </span>
              </button>
              {archivedOpen && (
                <div className="mt-1 space-y-1 pl-1">
                  {archivedSessions.map((arch) => (
                    <div
                      key={arch.id}
                      className="flex items-center justify-between gap-1.5 rounded-[7px] border px-2.5 py-1.5 opacity-80"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border)",
                      }}
                    >
                      <button
                        type="button"
                        onClick={() => onSelectSession(arch.id)}
                        className="min-w-0 flex-1 cursor-pointer text-left"
                      >
                        <div className="truncate text-[12px] font-medium" style={{ color: "var(--text-secondary)" }}>
                          {arch.title}
                        </div>
                        <div className="font-code truncate text-[10px]" style={{ color: "var(--text-faint)" }}>
                          {[classifySessionBackend(arch.model), arch.project || (lang === "zh-CN" ? "未关联" : "No Project"), arch.updatedAgo]
                            .filter(Boolean)
                            .join(" · ")}
                        </div>
                      </button>
                      {onArchiveSession && (
                        <button
                          type="button"
                          title={lang === "zh-CN" ? "取消归档" : "Restore"}
                          onClick={() => onArchiveSession(arch.id, false)}
                          className="calm-ctl flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded"
                          style={{ color: "var(--accent)" }}
                        >
                          <ArchiveRestore className="h-3.5 w-3.5" />
                        </button>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      </div>

      {/* Bottom-left pinned utility footer (Conditional Update quick row aligned above Settings #4) */}
      <div className="mt-2 flex flex-col gap-0.5 border-t pt-2" style={{ borderColor: "var(--border)" }}>
        {updateAvailable && (
          <button
            type="button"
            data-sidebar-update-btn="true"
            onClick={onOpenUpdate}
            className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-md px-2.5 py-2 text-[12.5px] font-medium"
            style={{ color: "var(--accent-ink)", background: "var(--accent-tint)" }}
          >
            <span className="flex min-w-0 items-center gap-2.5">
              <ArrowUpCircle className="h-4 w-4 shrink-0" style={{ color: "var(--accent)" }} />
              <span className="truncate">
                {lang === "zh-CN" ? "发现新版本" : "Update Available"}
              </span>
            </span>
            <span
              className="font-code shrink-0 rounded border px-1.5 py-0.5 text-[10px] font-semibold"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-active)",
                color: "var(--accent-ink)",
              }}
            >
              {updateAvailable.version.startsWith("v")
                ? updateAvailable.version
                : `v${updateAvailable.version}`}
            </span>
          </button>
        )}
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
            data-witty-overlay="true"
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
            {onRemoveProject && (
              <button
                type="button"
                onClick={() => {
                  onRemoveProject(ctxMenu.projectId);
                  setCtxMenu(null);
                }}
                className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                style={{ color: "var(--status-err)" }}
              >
                <Trash2 className="h-3.5 w-3.5" />
                <span>{lang === "zh-CN" ? "从工作区移除" : "Remove from Workspace"}</span>
              </button>
            )}
          </div>,
          document.body,
        )}

      {/* Session Right-Click Context Menu: Pin / Rename / Assign Project / Fork / Branch / Archive / Delete */}
      {sessCtxMenu &&
        createPortal(
          <div
            ref={sessCtxRef}
            data-witty-overlay="true"
            data-session-ctx-menu="true"
            className="fixed z-[120] w-56 rounded-[10px] border p-1.5 shadow-lg select-none"
            style={{
              left: Math.min(sessCtxMenu.x, (typeof window !== "undefined" ? window.innerWidth : 1600) - 240),
              top: Math.min(sessCtxMenu.y, (typeof window !== "undefined" ? window.innerHeight : 900) - 380),
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(16px)",
            }}
          >
            <div
              className="truncate border-b px-2.5 py-1 text-[10.5px] font-semibold"
              style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
            >
              {sessCtxMenu.session.title}
            </div>

            {onPinSession && (
              <button
                type="button"
                onClick={() => {
                  onPinSession(sessCtxMenu.session.id, !sessCtxMenu.session.pinned);
                  setSessCtxMenu(null);
                }}
                className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                style={{ color: "var(--text-primary)" }}
              >
                {sessCtxMenu.session.pinned ? (
                  <PinOff className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                ) : (
                  <Pin className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
                )}
                <span>
                  {sessCtxMenu.session.pinned
                    ? lang === "zh-CN"
                      ? "取消置顶"
                      : "Unpin"
                    : lang === "zh-CN"
                      ? "置顶会话"
                      : "Pin to Top"}
                </span>
              </button>
            )}

            {onRenameSession && (
              <button
                type="button"
                onClick={() => {
                  setRenamingSession({ id: sessCtxMenu.session.id, draft: sessCtxMenu.session.title });
                  setSessCtxMenu(null);
                }}
                className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                style={{ color: "var(--text-primary)" }}
              >
                <Pencil className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "重命名" : "Rename"}</span>
              </button>
            )}

            <button
              type="button"
              onClick={() => {
                const sid = sessCtxMenu.session.id;
                const fallbackCopy = () => {
                  try {
                    const ta = document.createElement("textarea");
                    ta.value = sid;
                    ta.style.position = "fixed";
                    ta.style.opacity = "0";
                    document.body.appendChild(ta);
                    ta.focus();
                    ta.select();
                    document.execCommand("copy");
                    document.body.removeChild(ta);
                  } catch {
                    // ignore clipboard fallback errors
                  }
                };
                if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
                  void navigator.clipboard.writeText(sid).catch(fallbackCopy);
                } else {
                  fallbackCopy();
                }
                setSessCtxMenu(null);
              }}
              title={sessCtxMenu.session.id}
              className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
              style={{ color: "var(--text-primary)" }}
            >
              <Copy className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--text-secondary)" }} />
              <span className="whitespace-nowrap">{lang === "zh-CN" ? "复制会话 ID" : "Copy Session ID"}</span>
            </button>

            {!sessCtxMenu.session.project && onRevealDefaultProject && (
              <button
                type="button"
                data-ctx-reveal-default-project="true"
                onClick={() => {
                  onRevealDefaultProject();
                  setSessCtxMenu(null);
                }}
                className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                style={{ color: "var(--text-primary)" }}
              >
                <FolderOpen className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
                <span>{t(lang, "sidebar.reveal_default_project")}</span>
              </button>
            )}

            {onAssignSessionProject && (
              <div>
                <button
                  type="button"
                  onClick={() =>
                    setSessCtxMenu((prev) =>
                      prev ? { ...prev, subPanel: prev.subPanel === "project" ? null : "project" } : null,
                    )
                  }
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                  style={{
                    background: sessCtxMenu.subPanel === "project" ? "var(--accent-tint)" : "transparent",
                    color: sessCtxMenu.subPanel === "project" ? "var(--accent-ink)" : "var(--text-primary)",
                  }}
                >
                  <span className="flex items-center gap-2">
                    <Folder className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
                    <span>{lang === "zh-CN" ? "关联到项目" : "Assign Project"}</span>
                  </span>
                  <ChevronRight
                    className={`h-3.5 w-3.5 transition-transform ${sessCtxMenu.subPanel === "project" ? "rotate-90" : ""}`}
                  />
                </button>
                {sessCtxMenu.subPanel === "project" && (
                  <div
                    className="my-1 ml-3 max-h-36 space-y-0.5 overflow-y-auto border-l pl-2"
                    style={{ borderColor: "var(--border)" }}
                  >
                    <button
                      type="button"
                      onClick={() => {
                        onAssignSessionProject(sessCtxMenu.session.id, "", "");
                        setSessCtxMenu(null);
                      }}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded px-2 py-1 text-left text-[11.5px]"
                      style={{
                        color: !sessCtxMenu.session.project ? "var(--accent-ink)" : "var(--text-secondary)",
                      }}
                    >
                      <span>{lang === "zh-CN" ? "取消项目关联" : "Unlink Project"}</span>
                      {!sessCtxMenu.session.project && <Check className="h-3 w-3" />}
                    </button>
                    {projects.map((p) => {
                      const matched =
                        (sessCtxMenu.session.projectId && sessCtxMenu.session.projectId === p.id) ||
                        sessCtxMenu.session.project === p.name;
                      return (
                        <button
                          key={p.id}
                          type="button"
                          onClick={() => {
                            onAssignSessionProject(sessCtxMenu.session.id, p.id, p.name);
                            setSessCtxMenu(null);
                          }}
                          className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-1.5 rounded px-2 py-1 text-left text-[11.5px]"
                          style={{
                            color: matched ? "var(--accent-ink)" : "var(--text-primary)",
                            fontWeight: matched ? 600 : 400,
                          }}
                        >
                          <span className="truncate">{p.name}</span>
                          {matched && <Check className="h-3 w-3 shrink-0" />}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            )}

            {onForkSession && (
              <>
                <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                <button
                  type="button"
                  onClick={() => {
                    onForkSession(sessCtxMenu.session.id, 0);
                    setSessCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                  style={{ color: "var(--text-primary)" }}
                >
                  <CopyPlus className="h-3.5 w-3.5" style={{ color: "var(--status-ok)" }} />
                  <span>{lang === "zh-CN" ? "Fork（克隆完整副本）" : "Fork (Full Clone)"}</span>
                </button>
                <div>
                  <button
                    type="button"
                    onClick={() => {
                      const totalTurns = Math.max(
                        sessCtxMenu.session.turnCount ?? 0,
                        sessCtxMenu.session.messages.filter((m) => m.role === "assistant").length,
                      );
                      if (totalTurns <= 1) {
                        onForkSession(sessCtxMenu.session.id, 1);
                        setSessCtxMenu(null);
                        return;
                      }
                      setSessCtxMenu((prev) =>
                        prev ? { ...prev, subPanel: prev.subPanel === "branch" ? null : "branch" } : null,
                      );
                    }}
                    className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                    style={{
                      background: sessCtxMenu.subPanel === "branch" ? "var(--accent-tint)" : "transparent",
                      color: sessCtxMenu.subPanel === "branch" ? "var(--accent-ink)" : "var(--text-primary)",
                    }}
                  >
                    <span className="flex items-center gap-2">
                      <GitFork className="h-3.5 w-3.5" style={{ color: "#7C3AED" }} />
                      <span>{lang === "zh-CN" ? "分叉新分支…" : "Branch from Turn…"}</span>
                    </span>
                    <ChevronRight
                      className={`h-3.5 w-3.5 transition-transform ${sessCtxMenu.subPanel === "branch" ? "rotate-90" : ""}`}
                    />
                  </button>
                  {sessCtxMenu.subPanel === "branch" && (() => {
                    const totalTurns = Math.max(
                      1,
                      sessCtxMenu.session.turnCount ?? 0,
                      sessCtxMenu.session.messages.filter((m) => m.role === "assistant").length,
                    );
                    const choices = Array.from({ length: Math.min(totalTurns, 12) }, (_, i) => totalTurns - i);
                    return (
                      <div
                        className="my-1 ml-3 max-h-36 space-y-0.5 overflow-y-auto border-l pl-2"
                        style={{ borderColor: "var(--border)" }}
                      >
                        {choices.map((turnNum) => (
                          <button
                            key={turnNum}
                            type="button"
                            onClick={() => {
                              onForkSession(sessCtxMenu.session.id, turnNum);
                              setSessCtxMenu(null);
                            }}
                            className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded px-2 py-1 text-left text-[11.5px]"
                            style={{ color: "var(--text-primary)" }}
                          >
                            <span>
                              {lang === "zh-CN"
                                ? `从第 ${turnNum} 轮分叉`
                                : `Branch at Turn #${turnNum}`}
                            </span>
                            {turnNum === totalTurns && (
                              <span className="font-code text-[9.5px]" style={{ color: "var(--text-faint)" }}>
                                {lang === "zh-CN" ? "最新" : "latest"}
                              </span>
                            )}
                          </button>
                        ))}
                      </div>
                    );
                  })()}
                </div>
              </>
            )}

            <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
            {onArchiveSession && (
              <button
                type="button"
                onClick={() => {
                  onArchiveSession(sessCtxMenu.session.id, !sessCtxMenu.session.archived);
                  setSessCtxMenu(null);
                }}
                className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                style={{ color: "var(--text-primary)" }}
              >
                {sessCtxMenu.session.archived ? (
                  <ArchiveRestore className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
                ) : (
                  <Archive className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                )}
                <span>
                  {sessCtxMenu.session.archived
                    ? lang === "zh-CN"
                      ? "取消归档"
                      : "Unarchive"
                    : lang === "zh-CN"
                      ? "归档会话"
                      : "Archive"}
                </span>
              </button>
            )}
            {onDeleteSession && (
              <button
                type="button"
                onClick={() => {
                  onDeleteSession(sessCtxMenu.session.id);
                  setSessCtxMenu(null);
                }}
                className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left text-[12px]"
                style={{ color: "var(--status-err)" }}
              >
                <Trash2 className="h-3.5 w-3.5" />
                <span>{lang === "zh-CN" ? "删除会话" : "Delete Session"}</span>
              </button>
            )}
          </div>,
          document.body,
        )}
    </aside>
  );
}
