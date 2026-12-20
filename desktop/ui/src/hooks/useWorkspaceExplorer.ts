// Workspace & project catalog CRUD, confined file hydration/saving, chat-link previews, and PRO editor file actions.
import {
  type Dispatch,
  type MutableRefObject,
  type SetStateAction,
  useCallback,
} from "react";
import { desktopApi, type WorkspaceDTO } from "../../bridge/client";
import {
  detectPreviewFileKind,
  mapGoProjectFiles,
} from "../../bridge/mappers";
import type {
  ChatAttachment,
  InterfaceSettings,
  RightPaneModule,
  RuntimePreferences,
  SessionRecord,
  WorkspaceFile,
  WorkspaceMode,
} from "../../bridge/types";
import type { ProjectModalState } from "../../component/NewProjectModal";

export interface UseWorkspaceExplorerParams {
  liveBackend: boolean;
  settings: InterfaceSettings;
  prefs: RuntimePreferences;
  prefsRef: MutableRefObject<RuntimePreferences>;
  activeSession: SessionRecord;
  workspaces: WorkspaceDTO[];
  activeWorkspaceId: string;
  activeWorkspaceIdRef: MutableRefObject<string>;
  activeFilePathRef: MutableRefObject<string>;
  projectModal: ProjectModalState | null;
  projectIdByNameRef: MutableRefObject<Map<string, string>>;
  projectNameByIdRef: MutableRefObject<Map<string, string>>;
  draftManualOverrideRef: MutableRefObject<{
    model: boolean;
    effort: boolean;
    permission: boolean;
    project: boolean;
  }>;
  loadedFilePathsRef: MutableRefObject<Set<string>>;
  files: WorkspaceFile[];
  setPrefs: Dispatch<SetStateAction<RuntimePreferences>>;
  setSessions: Dispatch<SetStateAction<SessionRecord[]>>;
  setWorkspaces: Dispatch<SetStateAction<WorkspaceDTO[]>>;
  setActiveWorkspaceId: Dispatch<SetStateAction<string>>;
  setProjectModal: Dispatch<SetStateAction<ProjectModalState | null>>;
  setFiles: Dispatch<SetStateAction<WorkspaceFile[]>>;
  setActiveFilePath: Dispatch<SetStateAction<string>>;
  setRightOpen: (nextOrUpdater: boolean | ((prev: boolean) => boolean)) => void;
  setSessionRightModules: Dispatch<SetStateAction<Record<string, RightPaneModule[]>>>;
  setActiveRightTabForSession: (tabId: string, sidOverride?: string) => void;
  loadRightFilePayload: (mod: Extract<RightPaneModule, { kind: "file" }>) => Promise<void>;
  activeFile: WorkspaceFile | null;
  effectiveRightTab: string;
  updateSettings: (patch: Partial<InterfaceSettings>) => void;
  updatePrefs: (patch: Partial<import("../../bridge/types").RuntimePreferences>) => void;
}

export function useWorkspaceExplorer({
  liveBackend,
  settings,
  prefs,
  prefsRef,
  activeSession,
  workspaces,
  activeWorkspaceId,
  activeWorkspaceIdRef,
  activeFilePathRef,
  projectModal,
  projectIdByNameRef,
  projectNameByIdRef,
  draftManualOverrideRef,
  loadedFilePathsRef,
  files,
  setPrefs,
  setSessions,
  setWorkspaces,
  setActiveWorkspaceId,
  setProjectModal,
  setFiles,
  setActiveFilePath,
  setRightOpen,
  setSessionRightModules,
  setActiveRightTabForSession,
  loadRightFilePayload,
  activeFile,
  effectiveRightTab,
  updateSettings,
  updatePrefs,
}: UseWorkspaceExplorerParams) {
  const refreshLiveProjects = async (preferredWorkspaceId?: string, preferredFilePath?: string) => {
    if (!liveBackend) return;
    try {
      const wsList = await desktopApi.workspace.listWorkspaces();
      setWorkspaces(wsList);

      const targetId =
        preferredWorkspaceId ||
        (wsList.some((w) => w.id === activeWorkspaceIdRef.current)
          ? activeWorkspaceIdRef.current
          : wsList[0]?.id || "");
      setActiveWorkspaceId(targetId);
      activeWorkspaceIdRef.current = targetId;

      const activeWS = wsList.find((w) => w.id === targetId) ?? wsList[0];
      const projs = activeWS?.projects ?? [];

      const idByName = new Map<string, string>();
      const nameById = new Map<string, string>();
      for (const ws of wsList) {
        for (const p of ws.projects) {
          idByName.set(p.name, p.id);
          nameById.set(p.id, p.name);
        }
      }
      projectIdByNameRef.current = idByName;
      projectNameByIdRef.current = nameById;

      setPrefs((prev) => ({
        ...prev,
        projects: projs.map((p) => ({
          id: p.id,
          name: p.name,
          path: p.path,
          branch: p.branch || "main",
        })),
      }));

      // Backfill project ownership onto catalog sessions loaded before projects resolved, and default blank draft to active workspace project.
      setSessions((prev) =>
        prev.map((s) => {
          if (s.id === "draft-session" && s.messages.length === 0) {
            if (!s.project && !draftManualOverrideRef.current.project && projs.length > 0) {
              return { ...s, project: projs[0].name, projectId: projs[0].id };
            }
            return s;
          }
          if (s.projectId) {
            const resolvedName = nameById.get(s.projectId);
            if (resolvedName && resolvedName !== s.project) {
              return { ...s, project: resolvedName };
            }
          }
          return s;
        }),
      );

      if (projs.length > 0) {
        const trees = await Promise.all(
          projs.map(async (p) => {
            const tree = await desktopApi.workspace.listFiles(p.id, 3).catch(() => []);
            return { proj: p, files: mapGoProjectFiles(p.name, tree) };
          }),
        );
        const mappedFiles = trees.flatMap((t) => t.files);
        loadedFilePathsRef.current.clear();
        // Preserve already-loaded unsaved editor buffers across background file-tree refreshes so edits are never overwritten.
        setFiles((prev) => {
          const prevDirtyByPath = new Map<string, WorkspaceFile>();
          for (const pf of prev) {
            if (pf.kind !== "folder" && pf.content !== (pf.savedContent ?? pf.originalContent)) {
              prevDirtyByPath.set(pf.path, pf);
              loadedFilePathsRef.current.add(pf.path);
            }
          }
          if (prevDirtyByPath.size === 0) return mappedFiles;
          return mappedFiles.map((mf) => prevDirtyByPath.get(mf.path) ?? mf);
        });
        const desiredPath = preferredFilePath || activeFilePathRef.current;
        const targetFile =
          (desiredPath && mappedFiles.find((f) => f.kind !== "folder" && f.path === desiredPath)) ||
          mappedFiles.find((f) => f.kind !== "folder");
        if (targetFile) {
          setActiveFilePath(targetFile.path);
          activeFilePathRef.current = targetFile.path;
          // Skip eager disk + git HEAD file read on Standard Mode startup; Pro mode & file clicks hydrate on demand.
          if (settings.workspaceMode === "pro" || Boolean(preferredFilePath)) {
            const ownerProj = projs.find((p) => p.name === targetFile.project) ?? projs[0];
            const relPath = targetFile.path.slice(ownerProj.name.length + 1);
            const contentDto = await desktopApi.workspace
              .readFile(ownerProj.id, relPath)
              .catch(() => null);
            if (contentDto) {
              loadedFilePathsRef.current.add(targetFile.path);
              setFiles((prev) =>
                prev.map((f) => {
                  if (f.path !== targetFile.path) return f;
                  // Never clobber an active unsaved editor buffer during background workspace refresh.
                  if (f.content !== (f.savedContent ?? f.originalContent)) return f;
                  return {
                    ...f,
                    content: contentDto.content,
                    originalContent: contentDto.originalContent,
                    savedContent: contentDto.content,
                    hash: contentDto.hash,
                    encoding: contentDto.encoding || "utf-8",
                    hasBom: contentDto.hasBom,
                    readOnly: contentDto.readOnly,
                    isBinary: contentDto.isBinary,
                  };
                }),
              );
            }
          }
        } else {
          setActiveFilePath("");
          activeFilePathRef.current = "";
        }
      } else {
        loadedFilePathsRef.current.clear();
        setFiles([]);
        setActiveFilePath("");
        activeFilePathRef.current = "";
      }
    } catch {
      // Keep fallback state on transient workspace errors.
    }
  };

  const handleSelectWorkspace = (wid: string) => {
    setActiveWorkspaceId(wid);
    activeWorkspaceIdRef.current = wid;
    if (liveBackend) {
      void refreshLiveProjects(wid);
    }
  };

  const handleCreateWorkspace = async (name: string) => {
    const clean = name.trim();
    if (!clean) return;
    if (liveBackend) {
      const created = await desktopApi.workspace.createWorkspace(clean);
      await refreshLiveProjects(created.id);
      return;
    }
    const created: WorkspaceDTO = {
      id: `ws-${Date.now()}`,
      name: clean,
      projects: [],
      createdAt: Math.floor(Date.now() / 1000),
      updatedAt: Math.floor(Date.now() / 1000),
    };
    setWorkspaces((prev) => [...prev, created]);
    setActiveWorkspaceId(created.id);
  };

  const handleDeleteWorkspace = async (wid: string) => {
    if (liveBackend) {
      await desktopApi.workspace.deleteWorkspace(wid);
      await refreshLiveProjects();
      return;
    }
    setWorkspaces((prev) => {
      const next = prev.filter((w) => w.id !== wid);
      if (next.length === 0) return prev;
      if (activeWorkspaceId === wid) setActiveWorkspaceId(next[0].id);
      return next;
    });
  };

  const joinProjectPath = (parent: string, folder: string): string => {
    const p = parent.trim().replace(/[\\/]+$/, "");
    const f = folder.trim().replace(/^[\\/]+/, "");
    if (!p || !f) return "";
    const sep = p.includes("\\") || /^[A-Za-z]:/.test(p) ? "\\" : "/";
    return `${p}${sep}${f}`;
  };

  const handleSubmitProjectModal = async () => {
    if (!projectModal || projectModal.busy) return;
    const isCreate = projectModal.mode === "create";
    const targetPath = isCreate
      ? joinProjectPath(projectModal.parentPath, projectModal.folderName)
      : projectModal.existingPath.trim();
    if (!targetPath) {
      setProjectModal((m) =>
        m
          ? {
              ...m,
              error:
                settings.language === "zh-CN"
                  ? isCreate
                    ? "请填写父目录与新项目文件夹名称"
                    : "请选择或填写有效的本地项目路径"
                  : isCreate
                    ? "Please enter both a parent directory and a project folder name."
                    : "Please select or enter a valid local directory path.",
            }
          : null,
      );
      return;
    }
    setProjectModal((m) => (m ? { ...m, busy: true, error: "" } : null));
    try {
      if (liveBackend) {
        await desktopApi.workspace.addProjectToWorkspace({
          workspaceId: activeWorkspaceIdRef.current,
          localPath: targetPath,
          createIfMissing: isCreate,
        });
        await refreshLiveProjects(activeWorkspaceIdRef.current);
      } else {
        const name = targetPath.split(/[\\/]/).filter(Boolean).pop() || "Project";
        if (!prefs.projects.some((p) => p.name.toLowerCase() === name.toLowerCase())) {
          updatePrefs({
            projects: [
              ...prefs.projects,
              { id: `proj-${Date.now()}`, name, path: targetPath, branch: "main" },
            ],
          });
        }
      }
      setProjectModal(null);
    } catch (err) {
      setProjectModal((m) =>
        m
          ? {
              ...m,
              busy: false,
              error: err instanceof Error ? err.message : String(err),
            }
          : null,
      );
    }
  };


  const handleChangeWorkspaceMode = (mode: WorkspaceMode) => {
    updateSettings({ workspaceMode: mode });
    if (mode === "pro") {
      setActiveRightTabForSession("chat");
      setRightOpen(true);
      if (activeFile) {
        setActiveFilePath(activeFile.path);
        activeFilePathRef.current = activeFile.path;
        hydrateFileFromDisk(activeFile.path);
      }
    } else if (effectiveRightTab === "chat") {
      setActiveRightTabForSession("team");
    }
  };

  const hydrateFileFromDisk = (fullPath: string) => {
    if (!liveBackend || loadedFilePathsRef.current.has(fullPath)) return;
    const slash = fullPath.indexOf("/");
    if (slash <= 0) return;
    const projName = fullPath.slice(0, slash);
    const relPath = fullPath.slice(slash + 1);
    const projId = projectIdByNameRef.current.get(projName);
    if (!projId || !relPath) return;
    void desktopApi.workspace
      .readFile(projId, relPath)
      .then((dto) => {
        loadedFilePathsRef.current.add(fullPath);
        setFiles((prev) => {
          const exists = prev.some((f) => f.path === fullPath);
          if (exists) {
            return prev.map((f) =>
              f.path === fullPath
                ? {
                    ...f,
                    content: dto.content,
                    originalContent: dto.originalContent,
                    savedContent: dto.content,
                    hash: dto.hash,
                    encoding: dto.encoding || "utf-8",
                    hasBom: dto.hasBom,
                    readOnly: dto.readOnly,
                    isBinary: dto.isBinary,
                  }
                : f,
            );
          }
          const fileName = fullPath.split("/").pop() || fullPath;
          const langGuess = (dto.lang || "text") as WorkspaceFile["lang"];
          return [
            ...prev,
            {
              path: fullPath,
              name: fileName,
              project: projName,
              lang: langGuess,
              modified: false,
              added: 0,
              removed: 0,
              content: dto.content,
              originalContent: dto.originalContent,
              savedContent: dto.content,
              hash: dto.hash,
              encoding: dto.encoding || "utf-8",
              hasBom: dto.hasBom,
              readOnly: dto.readOnly,
              isBinary: dto.isBinary,
            },
          ];
        });
      })
      .catch(() => {});
  };

  const resolveAnyWorkspaceProjectPath = (absPath: string): string | null => {
    const normTarget = absPath.replace(/\\/g, "/").replace(/\/+$/, "");
    const isWinPath = /^[A-Za-z]:\//.test(normTarget);
    const cmpTarget = isWinPath ? normTarget.toLowerCase() : normTarget;
    const candidates: Array<{ name: string; path: string }> = [
      ...prefsRef.current.projects.map((p) => ({ name: p.name, path: p.path })),
      ...workspaces.flatMap((ws) => ws.projects.map((p) => ({ name: p.name, path: p.path }))),
    ];
    let best: { name: string; rel: string; rootLen: number } | null = null;
    for (const proj of candidates) {
      if (!proj.name || !proj.path) continue;
      const normRoot = proj.path.replace(/\\/g, "/").replace(/\/+$/, "");
      if (!normRoot) continue;
      const cmpRoot = isWinPath ? normRoot.toLowerCase() : normRoot;
      if (cmpTarget.startsWith(`${cmpRoot}/`)) {
        const rel = normTarget.slice(normRoot.length + 1);
        if (rel && (!best || normRoot.length > best.rootLen)) {
          best = { name: proj.name, rel, rootLen: normRoot.length };
        }
      }
    }
    return best ? `${best.name}/${best.rel}` : null;
  };

  const handleOpenFile = (
    rawPath: string,
    highlightLines?: { start: number; end: number },
  ) => {
    const cleanInput = (rawPath || "").trim();
    if (!cleanInput) return;
    const isAbsInput = /^[A-Za-z]:[\\/]/.test(cleanInput) || cleanInput.startsWith("/");
    const resolvedProjectRel = isAbsInput ? resolveAnyWorkspaceProjectPath(cleanInput) : null;
    const path = resolvedProjectRel ?? cleanInput;
    const fileKind = detectPreviewFileKind(path);
    const isBinaryPreview =
      fileKind === "word" ||
      fileKind === "sheet" ||
      fileKind === "slides" ||
      fileKind === "pdf" ||
      fileKind === "image" ||
      fileKind === "video";

    // External local file (outside registered projects) clicked from chat: open directly in Right Panel preview.
    if (isAbsInput && !resolvedProjectRel) {
      const normAbs = cleanInput.replace(/\\/g, "/");
      const name = normAbs.split("/").filter(Boolean).pop() || cleanInput;
      const modId = `file-link:${normAbs}`;
      const mod: Extract<RightPaneModule, { kind: "file" }> = {
        id: modId,
        kind: "file",
        title: name,
        filePath: cleanInput,
        absPath: cleanInput,
        fromChatLink: true,
        highlightLines,
        fileKind,
        closable: true,
      };
      const sid = activeSession.id;
      setSessionRightModules((prev) => {
        const list = prev[sid] ?? [];
        const exists = list.some((m) => m.id === modId);
        return exists
          ? { ...prev, [sid]: list.map((m) => (m.id === modId ? mod : m)) }
          : { ...prev, [sid]: [...list, mod] };
      });
      setRightOpen(true);
      setActiveRightTabForSession(modId, sid);
      if (liveBackend) {
        void loadRightFilePayload(mod);
      }
      return;
    }

    setActiveFilePath(path);
    activeFilePathRef.current = path;
    if (!isBinaryPreview) {
      hydrateFileFromDisk(path);
    }
    if (settings.workspaceMode === "standard" || isBinaryPreview) {
      const slash = path.indexOf("/");
      const projName = slash > 0 ? path.slice(0, slash) : "";
      const relPath = slash > 0 ? path.slice(slash + 1) : path;
      const projId = projectIdByNameRef.current.get(projName);
      const name = path.split(/[\\/]/).pop() || path;
      const modId = `file:${path}`;
      const mod: Extract<RightPaneModule, { kind: "file" }> = {
        id: modId,
        kind: "file",
        title: name,
        filePath: path,
        projectId: projId,
        relPath,
        highlightLines,
        fileKind,
        closable: true,
      };
      const sid = activeSession.id;
      setSessionRightModules((prev) => {
        const list = prev[sid] ?? [];
        const exists = list.some((m) => m.id === modId);
        return exists
          ? { ...prev, [sid]: list.map((m) => (m.id === modId ? mod : m)) }
          : { ...prev, [sid]: [...list, mod] };
      });
      setRightOpen(true);
      setActiveRightTabForSession(modId, sid);
      if (liveBackend && projId && relPath) {
        void loadRightFilePayload(mod);
      }
    }
  };

  const handlePreviewAttachment = useCallback(
    (att: ChatAttachment) => {
      const mime = (att.mimeType || "").toLowerCase();
      let fileKind = detectPreviewFileKind(att.name);
      if (mime.startsWith("image/")) fileKind = "image";
      else if (mime.startsWith("video/")) fileKind = "video";
      else if (mime === "application/pdf") fileKind = "pdf";
      const modId = `att:${att.name}:${att.sizeLabel}`;
      const mod: Extract<RightPaneModule, { kind: "file" }> = {
        id: modId,
        kind: "file",
        title: att.name,
        filePath: att.name,
        fileKind,
        inlineAttachment: att,
        closable: true,
      };
      const sid = activeSession.id;
      setSessionRightModules((prev) => {
        const list = prev[sid] ?? [];
        const exists = list.some((m) => m.id === modId);
        return exists
          ? { ...prev, [sid]: list.map((m) => (m.id === modId ? mod : m)) }
          : { ...prev, [sid]: [...list, mod] };
      });
      setRightOpen(true);
      setActiveRightTabForSession(modId, sid);
    },
    [activeSession.id, setActiveRightTabForSession],
  );

  const handleOpenInPro = (path: string) => {
    setActiveFilePath(path);
    activeFilePathRef.current = path;
    hydrateFileFromDisk(path);
    updateSettings({ workspaceMode: "pro" });
    setActiveRightTabForSession("chat");
    setRightOpen(true);
  };

  const handleFormatFile = useCallback(
    (path: string, content: string) =>
      desktopApi.workspace.formatContent({ path, content }).catch(() => null),
    [],
  );


  const handleSaveFile = async (
    path: string,
    content: string,
    formatGo: boolean,
    opts?: { encoding?: string; forceOverwrite?: boolean },
  ) => {
    if (!liveBackend) return content;
    const slash = path.indexOf("/");
    if (slash <= 0) return content;
    const projName = path.slice(0, slash);
    const relPath = path.slice(slash + 1);
    const projId = projectIdByNameRef.current.get(projName);
    if (!projId || !relPath) return content;
    const curFile = files.find((f) => f.path === path);
    const res = await desktopApi.workspace.writeFile({
      projectId: projId,
      relPath,
      content,
      expectedHash: opts?.forceOverwrite ? undefined : curFile?.hash,
      encoding: opts?.encoding ?? curFile?.encoding,
      formatGo,
    });
    if (!res.conflict) {
      setFiles((prev) =>
        prev.map((f) =>
          f.path === path
            ? {
                ...f,
                content: res.content,
                savedContent: res.content,
                hash: res.hash ?? f.hash,
                encoding: res.encoding ?? f.encoding,
              }
            : f,
        ),
      );
    }
    return res;
  };

  const handleReopenFileWithEncoding = async (path: string, encoding: string) => {
    if (!liveBackend) return null;
    const slash = path.indexOf("/");
    if (slash <= 0) return null;
    const projName = path.slice(0, slash);
    const relPath = path.slice(slash + 1);
    const projId = projectIdByNameRef.current.get(projName);
    if (!projId || !relPath) return null;
    const dto = await desktopApi.workspace.readFileWithEncoding(projId, relPath, encoding);
    setFiles((prev) =>
      prev.map((f) =>
        f.path === path
          ? {
              ...f,
              content: dto.content,
              originalContent: dto.originalContent,
              savedContent: dto.content,
              hash: dto.hash,
              encoding: dto.encoding || encoding,
              hasBom: dto.hasBom,
              readOnly: dto.readOnly,
              isBinary: dto.isBinary,
            }
          : f,
      ),
    );
    return dto;
  };

  const handleAcceptDiskVersion = (
    path: string,
    diskContent: string,
    diskHash: string,
    diskEncoding: string,
  ) => {
    setFiles((prev) =>
      prev.map((f) =>
        f.path === path
          ? {
              ...f,
              content: diskContent,
              originalContent: diskContent,
              savedContent: diskContent,
              hash: diskHash,
              encoding: diskEncoding || f.encoding,
            }
          : f,
      ),
    );
  };


  const handleUpdateFileContent = (path: string, content: string) => {
    setFiles((prev) => prev.map((f) => (f.path === path ? { ...f, content } : f)));
  };
  return {
    refreshLiveProjects,
    handleSelectWorkspace,
    handleCreateWorkspace,
    handleDeleteWorkspace,
    joinProjectPath,
    handleSubmitProjectModal,
    handleChangeWorkspaceMode,
    handleOpenFile,
    handlePreviewAttachment,
    handleOpenInPro,
    handleFormatFile,
    handleSaveFile,
    handleReopenFileWithEncoding,
    handleAcceptDiskVersion,
    handleUpdateFileContent,
  };
}
