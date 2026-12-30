import { compactDeltas, observeDelivery } from "../../bridge/streamRecovery";
import { metrics } from "../../bridge/streamDelivery";
// Cold-start two-stage non-blocking hydration, boot-cache persistence, and Go backend event bus subscription.
import {
  type Dispatch,
  type MutableRefObject,
  type SetStateAction,
  useEffect, useRef,
} from "react";
import {
  CLEAN_MAIN_AGENT,
  createCleanSession,
  desktopApi,
  ensureWailsRuntime,
  subscribeBackendEvents,
  WITTY_KIND,
  type AafStatusDTO,
  type BrowserEventDTO,
} from "../../bridge/client";
import {
  applyDataWittyFrame,
  applyInteractionEvent,
  getFirstReachableModel,
  hydrateInterfaceFromGo,
  mapDefaultPermissionToMode,
  mapGoSessionCatalog,
  mapGoSessionDetail,
  mergeDesktopPrefsFromGo,
  resolvePreferredEffortForModel,
} from "../../bridge/mappers";
import type {
  ChatMessage,
  InterfaceSettings,
  PermissionMode,
  ProviderSummary,
  RightPaneModule,
  RuntimePreferences,
  SessionRecord,
} from "../../bridge/types";
import { playNotificationSound } from "../../component/soundPlayer";
import { saveLiveBootCache } from "./bootCache";

export interface UseLiveBootstrapParams {
  liveBackend: boolean;
  settings: InterfaceSettings;
  prefs: RuntimePreferences;
  providers: ProviderSummary[];
  sessions: SessionRecord[];
  openTabIds: string[];
  activeSessionId: string;
  settingsRef: MutableRefObject<InterfaceSettings>;
  prefsRef: MutableRefObject<RuntimePreferences>;
  providersRef: MutableRefObject<ProviderSummary[]>;
  liveSessionIdsRef: MutableRefObject<Set<string>>;
  sessionOpenSeqRef: MutableRefObject<Map<string, number>>;
  projectNameByIdRef: MutableRefObject<Map<string, string>>;
  draftManualOverrideRef: MutableRefObject<{
    model: boolean;
    effort: boolean;
    permission: boolean;
    project: boolean;
  }>;
  setAppVersion: Dispatch<SetStateAction<string>>;
  setDataLocalDir: Dispatch<SetStateAction<string>>;
  setFullAccessUnlocked: Dispatch<SetStateAction<boolean>>;
  setSettings: Dispatch<SetStateAction<InterfaceSettings>>;
  setWindowMaximized: Dispatch<SetStateAction<boolean>>;
  setSettingsAlert: Dispatch<SetStateAction<{ message: string; corrupt?: boolean; backupPath?: string } | null>>;
  setIrisActive: Dispatch<SetStateAction<boolean>>;
  setPrefs: Dispatch<SetStateAction<RuntimePreferences>>;
  setSessions: Dispatch<SetStateAction<SessionRecord[]>>;
  setOpenTabIds: Dispatch<SetStateAction<string[]>>;
  setActiveSessionId: Dispatch<SetStateAction<string>>;
  setAafStatus: Dispatch<SetStateAction<AafStatusDTO | null>>;
  setSessionRightModules: Dispatch<SetStateAction<Record<string, RightPaneModule[]>>>;
  refreshLiveProviders: (forceProbe?: boolean) => Promise<void>;
  refreshLiveProjects: (preferredWorkspaceId?: string, preferredFilePath?: string) => Promise<void>;
  refreshLocalExtensions: () => Promise<number>;
  sessionsRef?: MutableRefObject<SessionRecord[]>;
  onRejectedMessage?: (sid: string, msg: ChatMessage) => void;
}

export function useLiveBootstrap({
  liveBackend,
  settings,
  prefs,
  providers,
  sessions,
  openTabIds,
  activeSessionId,
  settingsRef,
  prefsRef,
  providersRef,
  liveSessionIdsRef,
  sessionOpenSeqRef,
  projectNameByIdRef,
  draftManualOverrideRef,
  setAppVersion,
  setDataLocalDir,
  setFullAccessUnlocked,
  setSettings,
  setWindowMaximized,
  setSettingsAlert,
  setIrisActive,
  setPrefs,
  setSessions,
  setOpenTabIds,
  setActiveSessionId,
  setAafStatus,
  setSessionRightModules,
  refreshLiveProviders,
  refreshLiveProjects,
  refreshLocalExtensions,
  sessionsRef,
  onRejectedMessage,
}: UseLiveBootstrapParams) {
  // Persist lightweight non-sensitive boot cache so subsequent native launches paint sessions & theme in 0ms.
  const visibleSid=useRef(activeSessionId);
  visibleSid.current=activeSessionId;

  // Skip writing mid-stream and debounce 800ms so localStorage never stalls streaming or rapid startup updates.
  useEffect(() => {
    if (!liveBackend) return;
    if (sessions.some((s) => s.runState === "working")) return;
    const realSessions = sessions.filter((s) => s.id !== "draft-session");
    if (realSessions.length === 0 && providers.length === 0) return;
    const timer = window.setTimeout(() => {
      saveLiveBootCache({
        settings,
        providers,
        sessions: realSessions,
        startupBehavior: prefs.startupBehavior,
        lastActiveSessionId: prefs.lastActiveSessionId,
        defaultModel: prefs.defaultModel,
        defaultEffort: prefs.defaultEffort,
        defaultPermission: prefs.defaultPermission,
        modelEfforts: prefs.modelEfforts,
        disabledModelEfforts: prefs.disabledModelEfforts,
        defaultAgentName: prefs.defaultAgentName,
        defaultAgentAvatar: prefs.defaultAgentAvatar,
        openTabIds: openTabIds.filter((id) => id !== "draft-session"),
        activeSessionId,
      });
    }, 800);
    return () => window.clearTimeout(timer);
  }, [
    liveBackend,
    settings,
    providers,
    sessions,
    prefs.startupBehavior,
    prefs.lastActiveSessionId,
    prefs.defaultModel,
    prefs.defaultEffort,
    prefs.defaultPermission,
    prefs.modelEfforts,
    prefs.disabledModelEfforts,
    prefs.defaultAgentName,
    prefs.defaultAgentAvatar,
    openTabIds,
    activeSessionId,
  ]);

  // Cold-start two-stage non-blocking hydration:
  // Stage 1 (Critical Path <10ms): bootstrap + session catalog run in parallel; respects startupBehavior ("blank-new" vs "restore-last").
  // Stage 2 (Background): providers, projects, AAF probe, storage walk, and local extension scan NEVER block startup!
  useEffect(() => {
    void ensureWailsRuntime();
    if (!liveBackend) return;
    let cancelled = false;

    const loadStage1 = async () => {
      const [boot, catalogRes] = await Promise.all([
        desktopApi.settings.bootstrap().catch(() => null),
        desktopApi.session.listCatalog({ limit: 80, includeArchived: true }).catch(() => null),
      ]);
      if (cancelled) return;

      let startupMode: "blank-new" | "restore-last" =
        prefsRef.current.startupBehavior === "restore-last" ? "restore-last" : "blank-new";
      let rememberedId = prefsRef.current.lastActiveSessionId || "";
      let defModel = prefsRef.current.defaultModel || "";
      let defEffort = prefsRef.current.defaultEffort || "medium";
      let defPerm: PermissionMode = mapDefaultPermissionToMode(prefsRef.current.defaultPermission);
      let defModelEfforts = prefsRef.current.modelEfforts;
      let defDisabledEfforts = prefsRef.current.disabledModelEfforts;

      if (boot) {
        setAppVersion(boot.version || "0.1.0-alpha");
        setDataLocalDir(boot.dataLocalDir || "");
        setFullAccessUnlocked(Boolean(boot.fullAccessUnlocked));
        const hydrated = hydrateInterfaceFromGo(boot.interface);
        settingsRef.current = hydrated;
        setSettings(hydrated);
        if (typeof boot.windowMaximized === "boolean") {
          setWindowMaximized(boot.windowMaximized);
        }
        if (boot.settingsCorrupt) {
          setSettingsAlert({
            message: boot.settingsError || "settings.json is corrupt",
            corrupt: true,
            backupPath: boot.settingsBackupPath,
          });
        }
        setIrisActive(Boolean(boot.prefs?.aafEnabled));
        setPrefs((prev) => {
          const merged = mergeDesktopPrefsFromGo(prev, boot.prefs);
          prefsRef.current = merged;
          return merged;
        });
        startupMode = boot.prefs?.startupBehavior === "restore-last" ? "restore-last" : "blank-new";
        rememberedId = (boot.prefs?.lastActiveSessionId || "").trim();
        defModel = boot.prefs?.defaultModel || defModel;
        defEffort = boot.prefs?.defaultEffort || defEffort;
        defPerm = mapDefaultPermissionToMode(boot.prefs?.defaultPermission);
        defModelEfforts = boot.prefs?.modelEfforts ?? defModelEfforts;
        defDisabledEfforts = boot.prefs?.disabledModelEfforts ?? defDisabledEfforts;
      }

      const catalogList = Array.isArray(catalogRes) ? catalogRes : [];
      liveSessionIdsRef.current = new Set(catalogList.map((c) => c.id));

      const restoreTarget =
        startupMode === "restore-last" &&
        rememberedId &&
        catalogList.some((c) => c.id === rememberedId)
          ? rememberedId
          : "";

      if (restoreTarget) {
        setSessions((prev) => {
          const prevById = new Map(prev.map((s) => [s.id, s]));
          return catalogList.map((c, idx) =>
            mapGoSessionCatalog(c, idx, projectNameByIdRef.current, prevById.get(c.id), defPerm),
          );
        });
        setOpenTabIds([restoreTarget]);
        setActiveSessionId(restoreTarget);

        const openSeq = (sessionOpenSeqRef.current.get(restoreTarget) ?? 0) + 1;
        sessionOpenSeqRef.current.set(restoreTarget, openSeq);
        const firstDetail = await desktopApi.session.open(restoreTarget).catch(() => null);
        if (
          !cancelled &&
          firstDetail &&
          sessionOpenSeqRef.current.get(restoreTarget) === openSeq
        ) {
          setSessions((prev) =>
            prev.map((s) =>
              s.id === firstDetail.catalog.id
                ? mapGoSessionDetail(
                    firstDetail,
                    projectNameByIdRef.current,
                    CLEAN_MAIN_AGENT.pack.avatarUrl,
                    { ...s, messages: [] },
                    defPerm,
                  )
                : s,
            ),
          );
        }
      } else {
        // Blank New Conversation startup: always respect user's configured default model, valid effort, and permission.
        setSessions((prev) => {
          const prevById = new Map(prev.map((s) => [s.id, s]));
          const existingDraft = prevById.get("draft-session");
          const stage1Hidden = boot?.prefs?.hiddenModels ?? prefsRef.current.hiddenModels;
          const stage1FirstHealthy = getFirstReachableModel(providersRef.current, stage1Hidden);
          const effectiveDefModel =
            providersRef.current.length > 0
              ? stage1FirstHealthy
                ? defModel || stage1FirstHealthy.id
                : ""
              : defModel;
          const resolvedModel =
            draftManualOverrideRef.current.model &&
            existingDraft?.model &&
            (providersRef.current.length === 0 || Boolean(stage1FirstHealthy) || existingDraft.model === "Fusion")
              ? existingDraft.model
              : effectiveDefModel;
          const resolvedEffort = resolvedModel
            ? resolvePreferredEffortForModel(
                providersRef.current,
                resolvedModel,
                defModelEfforts,
                defEffort,
                defDisabledEfforts,
              )
            : "";
          const resolvedPerm =
            draftManualOverrideRef.current.permission && existingDraft
              ? existingDraft.permissionMode
              : defPerm;
          const defaultProj = prefsRef.current.projects[0];
          const manualProj = draftManualOverrideRef.current.project;
          const draft = existingDraft
            ? {
                ...existingDraft,
                project: manualProj ? existingDraft.project : (existingDraft.project || defaultProj?.name || ""),
                projectId: manualProj ? existingDraft.projectId : (existingDraft.projectId || defaultProj?.id),
                model: resolvedModel,
                effort: resolvedEffort,
                permissionMode: resolvedPerm,
              }
            : {
                ...createCleanSession(
                  resolvedModel,
                  resolvedEffort,
                  defaultProj?.name || "",
                  "New Conversation",
                  resolvedPerm,
                ),
                projectId: defaultProj?.id,
              };
          const mappedHistory = catalogList.map((c, idx) =>
            mapGoSessionCatalog(c, idx + 1, projectNameByIdRef.current, prevById.get(c.id), defPerm),
          );
          return [draft, ...mappedHistory];
        });
        setOpenTabIds([]);
        setActiveSessionId("draft-session");
      }
    };

    const loadAafBg = async () => {
      const aafRes = await desktopApi.aaf.probe().catch(() => null);
      if (cancelled || !aafRes) return;
      setAafStatus(aafRes);
      setIrisActive(aafRes.enabled);
      setPrefs((prev) => ({
        ...prev,
        aafMode: aafRes.mode === "custom" ? "custom" : "auto",
        aafFound: aafRes.resolvedPath || prev.aafFound,
        aafPath: aafRes.customPath || prev.aafPath,
      }));
    };

    const loadStorageBg = async () => {
      const statsRes = await desktopApi.settings.storageStats().catch(() => null);
      if (cancelled || !statsRes) return;
      setPrefs((prev) => ({
        ...prev,
        storageMaxGiB: statsRes.maxGiB || prev.storageMaxGiB,
        storageUsedMiB: {
          history: Number(statsRes.historyMiB.toFixed(2)),
          dump: Number(statsRes.dumpMiB.toFixed(2)),
          cache: Number(statsRes.cacheMiB.toFixed(2)),
          index: Number(statsRes.indexMiB.toFixed(2)),
        },
      }));
    };

    // Launch Stage 1 (boot + active session) and provider cache immediately,
    // and stagger heavy disk-walking scans (projects, AAF, storage stats, external skills/MCP)
    // so initial window paint and session hydration run with zero I/O contention.
    void loadStage1();
    void refreshLiveProviders();
    const bgTimers: number[] = [
      window.setTimeout(() => {
        if (!cancelled) void refreshLiveProjects();
      }, 60),
      window.setTimeout(() => {
        if (!cancelled) void loadAafBg();
      }, 150),
      window.setTimeout(() => {
        if (!cancelled) {
          void loadStorageBg();
          void refreshLocalExtensions();
        }
      }, 600),
    ];

    // Coalesce bursty text/reason IPC delta frames to at most 1 React commit per display frame (VSync rAF),
    // flushing synchronously ahead of any structural/tool/done/interact event so strict ordering is 100% preserved.
    let pendingDeltas: import("../../bridge/events").DataWittyEnvelope[] = [];
    let deltaRafId = 0;
    const defaultAvatar = CLEAN_MAIN_AGENT.pack.avatarUrl;

    const flushPendingDeltas = (budgeted = false) => {
      if (deltaRafId) {
        window.cancelAnimationFrame(deltaRafId);
        deltaRafId = 0;
      }
      if (pendingDeltas.length === 0) return;
      const until = performance.now() + 6;
      let n = 0;
      let size = 0;
      while (n < pendingDeltas.length) {
        const payload = pendingDeltas[n++]!.payload;
        size += String(payload?.Text ?? payload?.text ?? "").length;
        if (budgeted && (size >= 128 * 1024 || performance.now() >= until)) break;
      }
      const batch = compactDeltas(pendingDeltas.splice(0, n));
      if (pendingDeltas.length) deltaRafId = window.requestAnimationFrame(() => flushPendingDeltas(true));
      setSessions((prev) => {
        let cur = prev;
        for (let i = 0; i < batch.length; i++) {
          cur = applyDataWittyFrame(cur, batch[i]!, defaultAvatar);
        }
        return cur;
      });
    };

    const delivery = observeDelivery({
      flush: flushPendingDeltas,
      avatar: defaultAvatar,
      current: (sid) => sessionsRef?.current.find((s) => s.id === sid),
      generation: (sid) => sessionOpenSeqRef.current.get(sid) ?? 0,
      visible: (sid) => visibleSid.current === sid,
      update: (sid, fn) => setSessions((prev) => prev.map((s) => (s.id === sid ? fn(s) : s))),
      send: (env) => {
        if (env.kind === WITTY_KIND.MODEL_TEXT_DELTA || env.kind === WITTY_KIND.MODEL_REASON_DELTA) {
          pendingDeltas.push(env);
          const trace = metrics();
          if (trace) trace.backlog = Math.max(trace.backlog, pendingDeltas.length);
          if (document.hidden && pendingDeltas.length >= 64) {
            flushPendingDeltas();
            return;
          }
          if (!deltaRafId) {
            deltaRafId = window.requestAnimationFrame(() => flushPendingDeltas(true));
          }
          return;
        }
        flushPendingDeltas();
        if (prefsRef.current.soundEnabled) {
          if (env.kind === WITTY_KIND.SESSION_TURN_DONE) {
            playNotificationSound("complete", prefsRef.current.soundComplete);
          } else if (env.kind === WITTY_KIND.SYSTEM_ERROR) {
            playNotificationSound("error", prefsRef.current.soundError);
          }
        }
        if (env.kind === WITTY_KIND.SYSTEM_ERROR && onRejectedMessage && sessionsRef && env.sid) {
          const errSid = env.sid;
          const p = (env.payload ?? {}) as Record<string, unknown>;
          const clientMsgId = String(p.clientMessageId ?? p.ClientMessageID ?? "").trim();
          if (!p.pendingTurnId && !p.PendingTurnID && !(p.pendingRetry ?? p.PendingRetry) && clientMsgId) {
            const targetSess = sessionsRef.current.find((s) => s.id === errSid);
            const failedMsg = targetSess?.messages.find((m) => m.id === clientMsgId);
            if (failedMsg) {
              onRejectedMessage(errSid, failedMsg);
            }
          }
        }
        setSessions((prev) => applyDataWittyFrame(prev, env, defaultAvatar));
      },
    });
    const unsubscribe = subscribeBackendEvents({
      onData: (env) => {
        const open = env.sid && delivery.receiver.pending(env.sid);
        delivery.receiver.receive(env);
        if (
          open &&
          (env.kind === WITTY_KIND.SESSION_TURN_START ||
            (env.kind === WITTY_KIND.SESSION_STATE && String(env.payload?.state).toLowerCase() === "idle"))
        )
          delivery.reset();
      },
      onPart: (part) => delivery.receiver.fragment(part),
      onStreamReset: delivery.reset,
      onInteract: (ev) => {
        flushPendingDeltas();
        if (prefsRef.current.soundEnabled) {
          playNotificationSound("question", prefsRef.current.soundQuestion);
        }
        setSessions((prev) => applyInteractionEvent(prev, ev, defaultAvatar));
      },
      onAaf: (status) => {
        setAafStatus(status);
        setIrisActive(status.enabled);
        setPrefs((prev) => ({
          ...prev,
          aafFound: status.resolvedPath || prev.aafFound,
        }));
      },
      onAuth: () => {
        void refreshLiveProviders();
      },
      onBrowser: (ev: BrowserEventDTO) => {
        if (!ev?.tabId) return;
        setSessionRightModules((prev) => {
          let changed = false;
          const next: Record<string, RightPaneModule[]> = {};
          for (const [sidKey, list] of Object.entries(prev)) {
            let listChanged = false;
            const mapped = list.map((mod) => {
              if (mod.kind === "browser" && mod.id === ev.tabId) {
                listChanged = true;
                changed = true;
                return {
                  ...mod,
                  loading: ev.loading,
                  progress: ev.progress,
                  ...(ev.title ? { title: ev.title } : {}),
                };
              }
              return mod;
            });
            next[sidKey] = listChanged ? mapped : list;
          }
          return changed ? next : prev;
        });
      },
      onWindowState: (st) => {
        if (st && typeof st.maximized === "boolean") {
          setWindowMaximized(st.maximized);
        }
      },
    });

    return () => {
      cancelled = true;
      for (const tid of bgTimers) {
        window.clearTimeout(tid);
      }
      if (deltaRafId) {
        window.cancelAnimationFrame(deltaRafId);
        deltaRafId = 0;
      }
      pendingDeltas = [];
      delivery.close();
      unsubscribe();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [liveBackend]);
}
