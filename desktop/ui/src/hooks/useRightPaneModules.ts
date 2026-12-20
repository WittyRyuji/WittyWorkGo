// Manages per-session dynamic Right Panel modules (Team, Plan, Review, Files, multi-tab Browser) and binary file preview payloads.
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { desktopApi, type BinaryFileDTO } from "../../bridge/client";
import { detectPreviewFileKind } from "../../bridge/mappers";
import type {
  InterfaceSettings,
  RightPaneModule,
  RightPanelTab,
  SessionRecord,
} from "../../bridge/types";

export interface UseRightPaneModulesParams {
  activeSession: SessionRecord;
  settings: InterfaceSettings;
  liveBackend: boolean;
  isNativeWails: boolean;
  rightOpen: boolean;
  setRightOpen: (nextOrUpdater: boolean | ((prev: boolean) => boolean)) => void;
}

export function useRightPaneModules({
  activeSession,
  settings,
  liveBackend,
  isNativeWails,
  rightOpen,
  setRightOpen,
}: UseRightPaneModulesParams) {
  const [rightTab, setRightTab] = useState<RightPanelTab>("team");
  const [sessionRightModules, setSessionRightModules] = useState<Record<string, RightPaneModule[]>>({});
  const [sessionRightActiveTab, setSessionRightActiveTab] = useState<Record<string, string>>({});
  const [closedAutoModules, setClosedAutoModules] = useState<Record<string, string[]>>({});
  const [filePayloads, setFilePayloads] = useState<
    Record<string, { loading?: boolean; error?: string; data?: BinaryFileDTO | null }>
  >({});
  const browserTabSeqRef = useRef<number>(0);
  const payloadLoadSeqRef = useRef<Map<string, number>>(new Map());
  const sessionRightModulesRef = useRef(sessionRightModules);
  sessionRightModulesRef.current = sessionRightModules;
  // Compute the active session's dynamic reusable Right Panel module tabs (on-demand Plan/Review/Files/N×Browser)
  const effectiveRightModules = useMemo<RightPaneModule[]>(() => {
    const sid = activeSession.id;
    const anchored: RightPaneModule[] =
      settings.workspaceMode === "pro"
        ? [
            { id: "chat", kind: "chat", title: "Chat", closable: false },
            { id: "team", kind: "team", title: "Team", closable: false },
          ]
        : [{ id: "team", kind: "team", title: "Team", closable: false }];
    const dynamic = sessionRightModules[sid] ?? [];
    const closed = new Set(closedAutoModules[sid] ?? []);
    const out: RightPaneModule[] = [...anchored];

    const hasPlanInDyn = dynamic.some((m) => m.kind === "plan");
    if (!hasPlanInDyn && activeSession.plan && activeSession.plan.steps.length > 0 && !closed.has("plan")) {
      out.push({ id: "plan", kind: "plan", title: "Plan", closable: true });
    }
    const hasReviewInDyn = dynamic.some((m) => m.kind === "review");
    const hasDiffs = activeSession.messages.some((m) => Boolean(m.diff));
    if (!hasReviewInDyn && hasDiffs && !closed.has("review")) {
      out.push({ id: "review", kind: "review", title: "Review", closable: true });
    }
    for (const mod of dynamic) {
      if (!out.some((existing) => existing.id === mod.id)) {
        out.push(mod);
      }
    }
    return out;
  }, [activeSession, settings.workspaceMode, sessionRightModules, closedAutoModules]);

  const effectiveRightTab = useMemo<string>(() => {
    const remembered = sessionRightActiveTab[activeSession.id] || rightTab;
    if (effectiveRightModules.some((m) => m.id === remembered)) {
      return remembered;
    }
    return effectiveRightModules[0]?.id ?? "team";
  }, [activeSession.id, sessionRightActiveTab, rightTab, effectiveRightModules]);

  const setActiveRightTabForSession = useCallback(
    (tabId: string, sidOverride?: string) => {
      const targetSid = sidOverride || activeSession.id;
      setRightTab(tabId);
      setSessionRightActiveTab((prev) => ({ ...prev, [targetSid]: tabId }));
    },
    [activeSession.id],
  );

  // Auto-open the Right Panel Plan tab once when a session receives a structured plan (unless user closed it).
  const autoOpenedPlanSessionsRef = useRef<Set<string>>(new Set());
  const activePlanStepCount = activeSession.plan?.steps.length ?? 0;
  useEffect(() => {
    const sid = activeSession.id;
    if (!sid || activePlanStepCount === 0) return;
    const manuallyClosed = (closedAutoModules[sid] ?? []).includes("plan");
    if (manuallyClosed || autoOpenedPlanSessionsRef.current.has(sid)) return;
    autoOpenedPlanSessionsRef.current.add(sid);
    setRightOpen(true);
    setActiveRightTabForSession("plan", sid);
  }, [
    activeSession.id,
    activePlanStepCount,
    closedAutoModules,
    setRightOpen,
    setActiveRightTabForSession,
  ]);

  const loadRightFilePayload = useCallback(
    async (mod: Extract<RightPaneModule, { kind: "file" }>) => {
      if (!liveBackend) return;
      const seq = (payloadLoadSeqRef.current.get(mod.id) ?? 0) + 1;
      payloadLoadSeqRef.current.set(mod.id, seq);
      setFilePayloads((prev) => ({ ...prev, [mod.id]: { loading: true, error: "", data: prev[mod.id]?.data ?? null } }));
      try {
        let dto: BinaryFileDTO;
        if (mod.absPath) {
          dto = mod.fromChatLink
            ? await desktopApi.workspace.readChatLinkFile(mod.absPath)
            : await desktopApi.workspace.readPickedFile(mod.absPath);
        } else if (mod.projectId && mod.relPath) {
          dto = await desktopApi.workspace.readBinaryFile(mod.projectId, mod.relPath);
        } else {
          if (payloadLoadSeqRef.current.get(mod.id) !== seq) return;
          setFilePayloads((prev) => ({ ...prev, [mod.id]: { loading: false, error: "" } }));
          return;
        }
        if (payloadLoadSeqRef.current.get(mod.id) !== seq) return;
        setFilePayloads((prev) => ({ ...prev, [mod.id]: { loading: false, error: "", data: dto } }));
      } catch (err) {
        if (payloadLoadSeqRef.current.get(mod.id) !== seq) return;
        setFilePayloads((prev) => ({
          ...prev,
          [mod.id]: {
            loading: false,
            error: err instanceof Error ? err.message : String(err),
            data: null,
          },
        }));
      }
    },
    [liveBackend],
  );

  const handleOpenModuleKind = useCallback(
    (kind: "plan" | "review") => {
      const sid = activeSession.id;
      setClosedAutoModules((prev) => ({
        ...prev,
        [sid]: (prev[sid] ?? []).filter((id) => id !== kind),
      }));
      setSessionRightModules((prev) => {
        const list = prev[sid] ?? [];
        if (list.some((m) => m.id === kind)) return prev;
        const mod: RightPaneModule =
          kind === "plan"
            ? { id: "plan", kind: "plan", title: "Plan", closable: true }
            : { id: "review", kind: "review", title: "Review", closable: true };
        return { ...prev, [sid]: [...list, mod] };
      });
      setRightOpen(true);
      setActiveRightTabForSession(kind, sid);
    },
    [activeSession.id, setActiveRightTabForSession],
  );

  const handleAddBrowserTab = useCallback(
    (initialUrl = "wittyworkgo://preview") => {
      const sid = activeSession.id;
      const tabId = `browser-${++browserTabSeqRef.current}`;
      const isHttp = /^https?:\/\//i.test(initialUrl);
      const isLocalHtml = /^file:\/\/\/.*\.html?([?#].*)?$/i.test(initialUrl);
      let label = settings.language === "zh-CN" ? `浏览器 ${browserTabSeqRef.current}` : `Browser ${browserTabSeqRef.current}`;
      if (isHttp) {
        try {
          const u = new URL(initialUrl);
          label = u.port ? `${u.hostname}:${u.port}` : u.hostname.replace(/^www\./i, "");
        } catch {
          // Keep default label
        }
      } else if (isLocalHtml) {
        const base = initialUrl.replace(/[?#].*$/, "").split("/").filter(Boolean).pop();
        try {
          if (base) label = decodeURIComponent(base);
        } catch {
          if (base) label = base;
        }
      }
      const nextMod: RightPaneModule = {
        id: tabId,
        kind: "browser",
        title: label,
        url: initialUrl,
        loading: isHttp || isLocalHtml,
        progress: isHttp || isLocalHtml ? 18 : 100,
        closable: true,
      };
      setSessionRightModules((prev) => ({
        ...prev,
        [sid]: [...(prev[sid] ?? []), nextMod],
      }));
      setRightOpen(true);
      setActiveRightTabForSession(tabId, sid);
    },
    [activeSession.id, settings.language, setActiveRightTabForSession],
  );

  const handleUpdateBrowserTab = useCallback(
    (tabId: string, patch: { url?: string; title?: string; loading?: boolean; progress?: number }) => {
      setSessionRightModules((prev) => {
        let changed = false;
        const next: Record<string, RightPaneModule[]> = {};
        for (const [sidKey, list] of Object.entries(prev)) {
          let listChanged = false;
          const mapped = list.map((m) => {
            if (m.kind === "browser" && m.id === tabId) {
              const noChange =
                (patch.url === undefined || patch.url === m.url) &&
                (patch.title === undefined || patch.title === m.title) &&
                (patch.loading === undefined || patch.loading === m.loading) &&
                (patch.progress === undefined || patch.progress === m.progress);
              if (noChange) {
                return m;
              }
              listChanged = true;
              changed = true;
              return { ...m, ...patch };
            }
            return m;
          });
          next[sidKey] = listChanged ? mapped : list;
        }
        return changed ? next : prev;
      });
    },
    [],
  );

  const handleCloseRightModule = useCallback(
    (moduleId: string) => {
      const sid = activeSession.id;
      if (moduleId === "plan" || moduleId === "review") {
        setClosedAutoModules((prev) => ({
          ...prev,
          [sid]: Array.from(new Set([...(prev[sid] ?? []), moduleId])),
        }));
      }
      if (moduleId.startsWith("browser-") && isNativeWails) {
        void desktopApi.window.closeEmbeddedBrowserTab(moduleId).catch(() => {});
      }
      const usedElsewhere = Object.entries(sessionRightModulesRef.current).some(
        ([otherSid, mods]) => otherSid !== sid && mods.some((m) => m.id === moduleId),
      );
      if (!usedElsewhere) {
        payloadLoadSeqRef.current.set(moduleId, (payloadLoadSeqRef.current.get(moduleId) ?? 0) + 1);
        setFilePayloads((prev) => {
          if (!(moduleId in prev)) return prev;
          const next = { ...prev };
          delete next[moduleId];
          return next;
        });
      }
      setSessionRightModules((prev) => ({
        ...prev,
        [sid]: (prev[sid] ?? []).filter((m) => m.id !== moduleId),
      }));
      if (effectiveRightTab === moduleId) {
        const remaining = effectiveRightModules.filter((m) => m.id !== moduleId);
        const fallback = remaining[remaining.length - 1]?.id ?? (settings.workspaceMode === "pro" ? "chat" : "team");
        setActiveRightTabForSession(fallback, sid);
      }
    },
    [activeSession.id, effectiveRightModules, effectiveRightTab, isNativeWails, settings.workspaceMode, setActiveRightTabForSession],
  );

  const handlePurgeSessionRightModules = useCallback(
    (sid: string) => {
      const removed = sessionRightModulesRef.current[sid] ?? [];
      for (const mod of removed) {
        if (mod.kind === "browser" && isNativeWails) {
          void desktopApi.window.closeEmbeddedBrowserTab(mod.id).catch(() => {});
        }
      }
      const stillReferenced = new Set<string>();
      for (const [otherSid, mods] of Object.entries(sessionRightModulesRef.current)) {
        if (otherSid === sid) continue;
        for (const m of mods) {
          stillReferenced.add(m.id);
        }
      }
      const orphanedFileIds = removed
        .filter((m) => m.kind === "file" && !stillReferenced.has(m.id))
        .map((m) => m.id);
      if (orphanedFileIds.length > 0) {
        for (const id of orphanedFileIds) {
          payloadLoadSeqRef.current.set(id, (payloadLoadSeqRef.current.get(id) ?? 0) + 1);
        }
        setFilePayloads((prev) => {
          let changed = false;
          const next = { ...prev };
          for (const id of orphanedFileIds) {
            if (id in next) {
              delete next[id];
              changed = true;
            }
          }
          return changed ? next : prev;
        });
      }
      setSessionRightModules((prev) => {
        if (!(sid in prev)) return prev;
        const next = { ...prev };
        delete next[sid];
        return next;
      });
      setSessionRightActiveTab((prev) => {
        if (!(sid in prev)) return prev;
        const next = { ...prev };
        delete next[sid];
        return next;
      });
      setClosedAutoModules((prev) => {
        if (!(sid in prev)) return prev;
        const next = { ...prev };
        delete next[sid];
        return next;
      });
      autoOpenedPlanSessionsRef.current.delete(sid);
    },
    [isNativeWails],
  );

  const handleOpenLocalFileDialog = useCallback(async () => {
    if (!liveBackend) return;
    try {
      const res = await desktopApi.window.pickFile({
        title: settings.language === "zh-CN" ? "选择要预览的文档或文件" : "Open File in Right Panel",
        filters: [
          {
            displayName: "Documents & Media",
            pattern: "*.docx;*.xlsx;*.xls;*.csv;*.pptx;*.pdf;*.md;*.markdown;*.png;*.jpg;*.jpeg;*.webp;*.gif;*.svg;*.txt;*.json;*.go;*.ts;*.tsx;*.py",
          },
          { displayName: "All Files", pattern: "*.*" },
        ],
      });
      if (res.cancelled || !res.path) return;
      const name = res.path.split(/[\\/]/).pop() || res.path;
      const fileKind = detectPreviewFileKind(res.path);
      const modId = `file-abs:${res.path}`;
      const mod: Extract<RightPaneModule, { kind: "file" }> = {
        id: modId,
        kind: "file",
        title: name,
        filePath: res.path,
        absPath: res.path,
        fileKind,
        closable: true,
      };
      const sid = activeSession.id;
      setSessionRightModules((prev) => {
        const list = prev[sid] ?? [];
        return list.some((m) => m.id === modId) ? prev : { ...prev, [sid]: [...list, mod] };
      });
      setRightOpen(true);
      setActiveRightTabForSession(modId, sid);
      void loadRightFilePayload(mod);
    } catch {
      // Ignore user cancellation
    }
  }, [activeSession.id, liveBackend, settings.language, setActiveRightTabForSession, loadRightFilePayload]);

  // Ensure docked native WebView2 hides immediately whenever the right panel is collapsed or active module is not a Browser tab
  useEffect(() => {
    if (!isNativeWails) return;
    const isBrowserTabActive = effectiveRightTab.startsWith("browser-");
    if (!rightOpen || !isBrowserTabActive) {
      void desktopApi.window
        .syncEmbeddedBrowser({
          visible: false,
          x: 0,
          y: 0,
          width: 0,
          height: 0,
          viewportWidth: 1,
          viewportHeight: 1,
        })
        .catch(() => {});
    }
  }, [isNativeWails, rightOpen, effectiveRightTab]);

  return {
    rightTab,
    setRightTab,
    sessionRightModules,
    setSessionRightModules,
    sessionRightActiveTab,
    setSessionRightActiveTab,
    closedAutoModules,
    setClosedAutoModules,
    filePayloads,
    setFilePayloads,
    effectiveRightModules,
    effectiveRightTab,
    setActiveRightTabForSession,
    loadRightFilePayload,
    handleOpenModuleKind,
    handleAddBrowserTab,
    handleUpdateBrowserTab,
    handleCloseRightModule,
    handlePurgeSessionRightModules,
    handleOpenLocalFileDialog,
  };
}
