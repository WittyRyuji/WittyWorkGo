// Session lifecycle CRUD: selecting, opening tabs, blank drafts, pinning, archiving, renaming, forking, deleting, reordering, and model/effort switches.
import {
  type Dispatch,
  type MutableRefObject,
  type SetStateAction,
  useCallback,
  useRef,
} from "react";
import { createCleanSession, desktopApi } from "../../bridge/client";
import {
  canonicalizeModelId,
  findModelConfig,
  formatTelemetryModelName,
  getFirstReachableModel,
  mapDefaultPermissionToMode,
  mapGoSessionDetail,
  mapWindowTurnsToMessages,
  resolveEffectiveDefaultModel,
  resolvePreferredEffortForModel,
} from "../../bridge/mappers";
import type {
  AgentSeat,
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
  SessionSortMode,
} from "../../bridge/types";

export interface UseSessionCrudParams {
  liveBackend: boolean;
  activeSession: SessionRecord;
  activeSessionId: string;
  sessions: SessionRecord[];
  openTabIds: string[];
  agents: AgentSeat[];
  providers: ProviderSummary[];
  prefsRef: MutableRefObject<RuntimePreferences>;
  providersRef: MutableRefObject<ProviderSummary[]>;
  sessionsRef: MutableRefObject<SessionRecord[]>;
  activeWorkspaceIdRef: MutableRefObject<string>;
  liveSessionIdsRef: MutableRefObject<Set<string>>;
  sessionOpenSeqRef: MutableRefObject<Map<string, number>>;
  projectNameByIdRef: MutableRefObject<Map<string, string>>;
  draftManualOverrideRef: MutableRefObject<{
    model: boolean;
    effort: boolean;
    permission: boolean;
    project: boolean;
  }>;
  setSessions: Dispatch<SetStateAction<SessionRecord[]>>;
  setOpenTabIds: Dispatch<SetStateAction<string[]>>;
  setActiveSessionId: Dispatch<SetStateAction<string>>;
  setFocusComposerTick: Dispatch<SetStateAction<number>>;
  setSessionSort: Dispatch<SetStateAction<SessionSortMode>>;
  updatePrefs: (patch: Partial<RuntimePreferences>) => void;
  onPurgeSessionRightModules?: (sid: string) => void;
}

export function useSessionCrud({
  liveBackend,
  activeSession,
  activeSessionId,
  sessions,
  openTabIds,
  agents,
  providers,
  prefsRef,
  providersRef,
  sessionsRef,
  activeWorkspaceIdRef,
  liveSessionIdsRef,
  sessionOpenSeqRef,
  projectNameByIdRef,
  draftManualOverrideRef,
  setSessions,
  setOpenTabIds,
  setActiveSessionId,
  setFocusComposerTick,
  setSessionSort,
  updatePrefs,
  onPurgeSessionRightModules,
}: UseSessionCrudParams) {
  const loadingOlderSidsRef = useRef<Set<string>>(new Set());

  const rememberLastSession = (sid: string) => {
    const clean = sid && sid !== "draft-session" ? sid : "";
    if (prefsRef.current.lastActiveSessionId === clean) return;
    updatePrefs({ lastActiveSessionId: clean });
  };

  const handleSelectSession = (id: string) => {
    const isAlreadyActive = id === activeSessionId;
    setActiveSessionId(id);
    rememberLastSession(id);
    if (id !== "draft-session") {
      setOpenTabIds((prev) => {
        const cleaned = prev.filter((tid) => tid !== "draft-session");
        return cleaned.includes(id) ? cleaned : [...cleaned, id];
      });
    }
    if (liveBackend && liveSessionIdsRef.current.has(id)) {
      const existing = sessionsRef.current.find((s) => s.id === id);
      const hasActiveInflight = Boolean(
        existing &&
          (existing.runState === "working" ||
            existing.runState === "asking" ||
            existing.messages.some((m) => m.deliveryState === "sending" || m.streaming)),
      );
      // Clicking the already-active tab/sidebar item during an in-flight turn must NEVER re-hydrate from disk and clobber live streaming state.
      if (existing && (isAlreadyActive || existing.desktopStream) && existing.messages.length > 0 && hasActiveInflight) {
        return;
      }
      const openSeq = (sessionOpenSeqRef.current.get(id) ?? 0) + 1;
      sessionOpenSeqRef.current.set(id, openSeq);
      void desktopApi.session
        .open(id)
        .then((detail) => {
          if (sessionOpenSeqRef.current.get(id) !== openSeq) return;
          setSessions((prev) =>
            prev.map((s) =>
              s.id === detail.catalog.id
                ? mapGoSessionDetail(
                    detail,
                    projectNameByIdRef.current,
                    agents[0].pack.avatarUrl,
                    s,
                  )
                : s,
            ),
          );
        })
        .catch(() => {});
    }
  };

  const handleCloseTab = (id: string) => {
    const idx = openTabIds.indexOf(id);
    const nextTabs = openTabIds.filter((tId) => tId !== id && tId !== "draft-session");
    // Closing an opened idle/done tab returns its sidebar indicator to Offline (idle) while keeping running turns visible.
    setSessions((prev) =>
      prev.map((s) => (s.id === id && s.runState === "done" ? { ...s, runState: "idle" } : s)),
    );
    if (nextTabs.length === 0) {
      setOpenTabIds([]);
      openBlankSession();
      return;
    }
    setOpenTabIds(nextTabs);
    if (activeSessionId === id) {
      const nextId = nextTabs[Math.max(0, idx - 1)];
      setActiveSessionId(nextId);
      rememberLastSession(nextId);
    }
  };

  const openBlankSession = (projectName?: string) => {
    const p = prefsRef.current;
    const provs = providersRef.current;
    const explicitProjectArg = projectName !== undefined;
    const projObj = explicitProjectArg
      ? projectName
        ? p.projects.find((item) => item.name === projectName)
        : undefined
      : p.projects[0];
    const proj = explicitProjectArg ? projectName : (projObj?.name ?? "");
    const firstHealthy = getFirstReachableModel(provs, p.hiddenModels);
    const model = liveBackend
      ? firstHealthy
        ? p.defaultModel || firstHealthy.id
        : ""
      : p.defaultModel ||
        resolveEffectiveDefaultModel(provs, "", p.hiddenModels) ||
        "Gemini 4";
    const effort = model
      ? resolvePreferredEffortForModel(
          provs,
          model,
          p.modelEfforts,
          p.defaultEffort || "medium",
          p.disabledModelEfforts,
        )
      : "";
    const permissionMode = mapDefaultPermissionToMode(p.defaultPermission);
    const mc = model && model !== "Fusion" ? findModelConfig(provs, model) : undefined;

    draftManualOverrideRef.current = {
      model: false,
      effort: false,
      permission: false,
      project: explicitProjectArg,
    };
    const cleanDraft: SessionRecord = {
      ...createCleanSession(model, effort, proj, "New Conversation", permissionMode),
      projectId: projObj?.id,
    };
    if (mc?.contextWindow) {
      cleanDraft.contextWindowTokens = mc.contextWindow;
    }

    setSessions((prev) => [cleanDraft, ...prev.filter((s) => s.id !== "draft-session")]);
    setOpenTabIds((prev) => prev.filter((tid) => tid !== "draft-session"));
    setActiveSessionId("draft-session");
    rememberLastSession("");
    requestAnimationFrame(() => setFocusComposerTick((n) => n + 1));
  };


  const handleChangeSessionProject = useCallback(
    (sid: string, projectId: string, projectName: string) => {
      if (sid === "draft-session") {
        draftManualOverrideRef.current.project = true;
      }
      setSessions((prev) =>
        prev.map((s) =>
          s.id === sid ? { ...s, project: projectName, projectId: projectId || undefined } : s,
        ),
      );
      if (liveBackend && liveSessionIdsRef.current.has(sid)) {
        void desktopApi.session
          .setProject({
            sid,
            workspaceId: activeWorkspaceIdRef.current || "",
            projectId,
          })
          .catch(() => {});
      }
    },
    [liveBackend],
  );

  const handlePinSession = useCallback(
    (sid: string, pinned: boolean) => {
      setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, pinned } : s)));
      if (liveBackend && liveSessionIdsRef.current.has(sid)) {
        void desktopApi.session.setPinned(sid, pinned).catch(() => {});
      }
    },
    [liveBackend],
  );

  const handleArchiveSession = useCallback(
    (sid: string, archived: boolean) => {
      setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, archived } : s)));
      if (archived) {
        setOpenTabIds((prev) => prev.filter((tid) => tid !== sid));
        if (activeSessionId === sid) {
          openBlankSession();
        }
      }
      if (liveBackend && liveSessionIdsRef.current.has(sid)) {
        void desktopApi.session.setArchived(sid, archived).catch(() => {});
      }
    },
    [liveBackend, activeSessionId],
  );

  const handleRenameSession = useCallback(
    (sid: string, title: string) => {
      const clean = title.trim();
      if (!clean) return;
      setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, title: clean } : s)));
      if (liveBackend && liveSessionIdsRef.current.has(sid)) {
        void desktopApi.session.rename(sid, clean).catch(() => {});
      }
    },
    [liveBackend],
  );

  const handleForkSession = useCallback(
    async (sid: string, uptoTurnSeq = 0) => {
      if (liveBackend && liveSessionIdsRef.current.has(sid)) {
        try {
          const detail = await desktopApi.session.fork({ sid, uptoTurnSeq });
          liveSessionIdsRef.current.add(detail.catalog.id);
          const mapped = mapGoSessionDetail(
            detail,
            projectNameByIdRef.current,
            agents[0].pack.avatarUrl,
          );
          setSessions((prev) => [mapped, ...prev]);
          setOpenTabIds((prev) => [...prev.filter((tid) => tid !== "draft-session"), mapped.id]);
          setActiveSessionId(mapped.id);
          rememberLastSession(mapped.id);
          return;
        } catch {
          return;
        }
      }
      // Fallback mock/offline clone
      const src = sessions.find((s) => s.id === sid);
      if (!src) return;
      const newId = `fork-${Date.now()}`;
      const clonedMsgs =
        uptoTurnSeq > 0 ? src.messages.slice(0, uptoTurnSeq * 2) : [...src.messages];
      const suffix = uptoTurnSeq > 0 ? ` (Branch #${uptoTurnSeq})` : " (Fork)";
      const cloned: SessionRecord = {
        ...src,
        id: newId,
        title: `${src.title}${suffix}`,
        pinned: false,
        archived: false,
        updatedAgo: "now",
        updatedOrder: 0,
        messages: clonedMsgs,
      };
      setSessions((prev) => [cloned, ...prev]);
      setOpenTabIds((prev) => [...prev.filter((tid) => tid !== "draft-session"), newId]);
      setActiveSessionId(newId);
    },
    [liveBackend, agents, sessions],
  );

  const handleDeleteSession = useCallback(
    (sid: string) => {
      if (liveBackend && liveSessionIdsRef.current.has(sid)) {
        sessionOpenSeqRef.current.set(sid,(sessionOpenSeqRef.current.get(sid)??0)+1);
        window.dispatchEvent(new CustomEvent("ww:forget-stream",{detail:sid}));
        void desktopApi.session.delete(sid).catch(() => {});
        liveSessionIdsRef.current.delete(sid);
      }
      const nextTabs = openTabIds.filter((tid) => tid !== sid && tid !== "draft-session");
      onPurgeSessionRightModules?.(sid);
      setSessions((prev) => prev.filter((s) => s.id !== sid));
      setOpenTabIds(nextTabs);
      if (activeSessionId === sid) {
        if (nextTabs.length > 0) {
          setActiveSessionId(nextTabs[0]);
          rememberLastSession(nextTabs[0]);
        } else {
          openBlankSession();
        }
      }
    },
    [liveBackend, activeSessionId, openTabIds],
  );

  const handleReorderSession = useCallback(
    (draggedId: string, targetId: string, after: boolean) => {
      const currentIds = sessions
        .filter((s) => s.id !== "draft-session" && !s.archived)
        .map((s) => s.id);
      const baseOrder = [...(prefsRef.current.sessionOrder ?? [])].filter((id) =>
        currentIds.includes(id),
      );
      for (const id of currentIds) {
        if (!baseOrder.includes(id)) baseOrder.push(id);
      }
      const withoutDragged = baseOrder.filter((id) => id !== draggedId);
      const targetIdx = withoutDragged.indexOf(targetId);
      if (targetIdx < 0) return;
      const insertAt = after ? targetIdx + 1 : targetIdx;
      withoutDragged.splice(insertAt, 0, draggedId);
      setSessionSort("manual");
      updatePrefs({ sessionOrder: withoutDragged });
    },
    [sessions],
  );


  const handleChangeSessionModel = (model: string) => {
    const sid = activeSession.id;
    if (sid === "draft-session") {
      draftManualOverrideRef.current.model = true;
    }
    const nextEffort = resolvePreferredEffortForModel(
      providers,
      model,
      prefsRef.current.modelEfforts,
      activeSession.effort,
      prefsRef.current.disabledModelEfforts,
    );
    const mc = findModelConfig(providers, model);
    const displayModel = formatTelemetryModelName(model, providers) || mc?.label || model;
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? {
              ...s,
              model,
              effort: model === "Fusion" ? s.effort : nextEffort,
              contextWindowTokens: mc?.contextWindow || s.contextWindowTokens,
              physicalWindow: mc?.contextWindow,
              longContextThreshold: mc?.longContextThreshold,
              windowCap: undefined,
              subtitle: `${displayModel}${s.project ? ` · ${s.project}` : ""}`,
            }
          : s,
      ),
    );
    if (liveBackend && liveSessionIdsRef.current.has(sid)) {
      const wireModelId =
        model === "Fusion" ? "Fusion" : canonicalizeModelId(providersRef.current, model);
      const wireEffort = model === "Fusion" ? activeSession.effort : nextEffort;
      if (wireModelId) {
        void desktopApi.session
          .selectModel({
            sid,
            modelId: wireModelId,
            effort: wireEffort.toLowerCase(),
            contextWindow: mc?.contextWindow || 0,
          })
          .catch(() => {});
      }
    }
  };

  const handleChangeSessionEffort = (effort: string) => {
    const sid = activeSession.id;
    if (sid === "draft-session") {
      draftManualOverrideRef.current.effort = true;
    }
    setSessions((prev) =>
      prev.map((s) => (s.id === sid ? { ...s, effort } : s)),
    );
    if (liveBackend && liveSessionIdsRef.current.has(sid)) {
      const wireModelId =
        activeSession.model === "Fusion"
          ? "Fusion"
          : canonicalizeModelId(providersRef.current, activeSession.model);
      if (wireModelId) {
        void desktopApi.session
          .selectModel({
            sid,
            modelId: wireModelId,
            effort: effort.toLowerCase(),
          })
          .catch(() => {});
      }
    }
  };

  const handleLoadOlderHistory = useCallback(
    async (sid: string) => {
      if (!liveBackend || !liveSessionIdsRef.current.has(sid)) return;
      if (loadingOlderSidsRef.current.has(sid)) return;
      const cur = sessionsRef.current.find((s) => s.id === sid);
      if (!cur || !cur.hasMoreHistory) return;
      const beforeSeq = cur.oldestTurnSeq ?? 0;
      if (beforeSeq <= 1) {
        setSessions((prev) =>
          prev.map((s) => (s.id === sid ? { ...s, hasMoreHistory: false } : s)),
        );
        return;
      }
      const generation=sessionOpenSeqRef.current.get(sid);
      loadingOlderSidsRef.current.add(sid);
      setSessions((prev) =>
        prev.map((s) => (s.id === sid ? { ...s, loadingOlderHistory: true } : s)),
      );
      try {
        const page = await desktopApi.session.loadPageBefore({
          sid,
          beforeTurnSeq: beforeSeq,
          pageSize: 3,
        });
        const avatarUrl = agents[0]?.pack.avatarUrl || "./image/iris_closeup.png";
        const older = mapWindowTurnsToMessages(sid, page.turns ?? [], cur.model, avatarUrl);
        setSessions((prev) =>
          prev.map((s) => {
            if (s.id !== sid) return s;
            // Guard against concurrent Session.Open changing the oldestTurnSeq cursor while loadPageBefore was in flight.
            if (sessionOpenSeqRef.current.get(sid)!==generation || s.oldestTurnSeq !== beforeSeq) {
              return { ...s, loadingOlderHistory: false };
            }
            const existingIds = new Set(s.messages.map((m) => m.id));
            const uniqueOlder = older.messages.filter((m) => !existingIds.has(m.id));
            const nextOldest =
              page.oldestTurnSeq && page.oldestTurnSeq > 0
                ? page.oldestTurnSeq
                : s.oldestTurnSeq;
            const hasMore = Boolean(page.hasMore) && (nextOldest ?? 0) > 1 && uniqueOlder.length > 0;
            return {
              ...s,
              loadingOlderHistory: false,
              hasMoreHistory: hasMore,
              oldestTurnSeq: nextOldest,
              messages: uniqueOlder.length > 0 ? [...uniqueOlder, ...s.messages] : s.messages,
            };
          }),
        );
      } catch {
        setSessions((prev) =>
          prev.map((s) => (s.id === sid ? { ...s, loadingOlderHistory: false } : s)),
        );
      } finally {
        loadingOlderSidsRef.current.delete(sid);
      }
    },
    [liveBackend, agents],
  );

  return {
    rememberLastSession,
    handleSelectSession,
    handleCloseTab,
    openBlankSession,
    handleChangeSessionProject,
    handlePinSession,
    handleArchiveSession,
    handleRenameSession,
    handleForkSession,
    handleDeleteSession,
    handleReorderSession,
    handleChangeSessionModel,
    handleChangeSessionEffort,
    handleLoadOlderHistory,
  };
}
