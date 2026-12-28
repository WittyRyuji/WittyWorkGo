import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { PanelRightOpen } from "lucide-react";
import {
  CLEAN_MAIN_AGENT,
  CLEAN_RUNTIME_PREFS,
  DEFAULT_SETTINGS,
  createCleanSession,
  desktopApi,
  detectTransportMode,
  isLiveBackend,
  loadLocalSettings,
  loadRuntimePrefs,
  saveLocalSettings,
  saveRuntimePrefs,
  type AafStatusDTO,
  type EmbeddedBrowserSyncReq,
  type UpdateStatusDTO,
  type WorkspaceDTO,
} from "../bridge/client";
import {
  getFirstReachableModel,
  createRejectedDrafts,
  getSessionDraftEntry,
  hydrateInterfaceFromGo,
  mapDefaultPermissionToMode,
  mergeDesktopPrefsFromGo,
  resolveEffectiveDefaultModel,
  resolvePreferredEffortForModel,
  returnSteersToSessionDraftCache,
  setSessionDraftEntry,
  toDesktopPrefsDTO,
} from "../bridge/mappers";
import type {
  AgentSeat,
  ChatAttachment,
  ChatMessage,
  ComposerContextChip,
  InterfaceSettings,
  PermissionMode,
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
  SessionSortMode,
  SettingsPageId,
  WorkspaceFile,
} from "../bridge/types";
import { Titlebar } from "../component/Titlebar";
import { Sidebar } from "../component/Sidebar";
import { ChatStream } from "../component/ChatStream";
import { RightPanel } from "../component/RightPanel";
import {
  loadDisabledProviders,
  loadLiveBootCache,
  resolveTheme,
} from "./hooks/bootCache";
import { useFusionRoster } from "./hooks/useFusionRoster";
import { useRightPaneModules } from "./hooks/useRightPaneModules";
import { NewProjectModal } from "../component/NewProjectModal";
import { FullAccessUnlockModal } from "../component/FullAccessUnlockModal";
import { OversizeMessageModal } from "../component/OversizeMessageModal";
import { GlobalWindowChromeOverlays } from "../component/GlobalEditContextMenu";
import { useProviderCatalog } from "./hooks/useProviderCatalog";
import { useWorkspaceExplorer } from "./hooks/useWorkspaceExplorer";
import { useSessionCrud } from "./hooks/useSessionCrud";
import { useTurnExecution } from "./hooks/useTurnExecution";

import { useLiveBootstrap } from "./hooks/useLiveBootstrap";
import { LazyErrorBoundary } from "../component/LazyErrorBoundary";

const LazyProEditor = lazy(() =>
  import("../component/ProEditor").then((m) => ({ default: m.ProEditor })),
);
const LazyAppSettingsHost = lazy(() =>
  import("../component/AppSettingsHost").then((m) => ({ default: m.AppSettingsHost })),
);
const LazyCommandPalette = lazy(() =>
  import("../component/Drawers").then((m) => ({ default: m.CommandPalette })),
);

import { findModelConfig } from "../bridge/modelCatalog";

export function App() {
  // Detect live Go backend synchronously on first render so native desktop starts 100% clean (zero mock test filler)
  const liveBackend = useMemo(() => isLiveBackend(), []);
  const isNativeWails = useMemo(() => detectTransportMode() === "wails", []);
  const initialBootCache = useMemo(
    () => (liveBackend ? loadLiveBootCache() : null),
    [liveBackend],
  );
  const initialRestoreTarget =
    liveBackend &&
    initialBootCache?.startupBehavior === "restore-last" &&
    initialBootCache.lastActiveSessionId &&
    initialBootCache.sessions?.some((s) => s.id === initialBootCache.lastActiveSessionId)
      ? initialBootCache.lastActiveSessionId
      : "";

  const [settings, setSettings] = useState<InterfaceSettings>(() =>
    liveBackend ? (initialBootCache?.settings ?? DEFAULT_SETTINGS) : loadLocalSettings(),
  );
  const settingsRef = useRef<InterfaceSettings>(settings);
  settingsRef.current = settings;
  const [prefs, setPrefs] = useState<RuntimePreferences>(() =>
    liveBackend
      ? {
          ...CLEAN_RUNTIME_PREFS,
          defaultAgentName: initialBootCache?.defaultAgentName || CLEAN_RUNTIME_PREFS.defaultAgentName,
          defaultAgentAvatar: initialBootCache?.defaultAgentAvatar || "",
          defaultModel: initialBootCache?.defaultModel || "",
          defaultEffort: initialBootCache?.defaultEffort || CLEAN_RUNTIME_PREFS.defaultEffort,
          defaultPermission:
            initialBootCache?.defaultPermission || CLEAN_RUNTIME_PREFS.defaultPermission,
          modelEfforts: initialBootCache?.modelEfforts ?? {},
          disabledModelEfforts: initialBootCache?.disabledModelEfforts ?? {},
          startupBehavior:
            initialBootCache?.startupBehavior === "restore-last" ? "restore-last" : "blank-new",
          lastActiveSessionId: initialBootCache?.lastActiveSessionId || "",
        }
      : loadRuntimePrefs(),
  );
  const [providers, setProviders] = useState<ProviderSummary[]>(() => {
    const disabled = liveBackend ? loadDisabledProviders() : new Set<string>();
    const initial = liveBackend ? (initialBootCache?.providers ?? []) : [];
    return initial.map((p) => (disabled.has(p.id) ? { ...p, enabled: false } : p));
  });
  const disabledProvidersRef = useRef<Set<string>>(
    liveBackend ? loadDisabledProviders() : new Set<string>(),
  );
  const [sessions, setSessions] = useState<SessionRecord[]>(() => {
    if (!liveBackend) return [createCleanSession("", "", "", "New Conversation", "auto")];
    const cached = (initialBootCache?.sessions ?? []).filter((s) => s.id !== "draft-session");
    if (initialRestoreTarget) {
      return cached;
    }
    const initProvs = initialBootCache?.providers ?? [];
    const initHasAnyHealthy = Boolean(getFirstReachableModel(initProvs));
    const initModel =
      initProvs.length > 0
        ? initHasAnyHealthy
          ? initialBootCache?.defaultModel || resolveEffectiveDefaultModel(initProvs)
          : ""
        : initialBootCache?.defaultModel || "";
    const initEffort = initModel
      ? resolvePreferredEffortForModel(
          initProvs,
          initModel,
          initialBootCache?.modelEfforts,
          initialBootCache?.defaultEffort || "medium",
          initialBootCache?.disabledModelEfforts,
        )
      : "";
    const initPerm = mapDefaultPermissionToMode(initialBootCache?.defaultPermission);
    return [createCleanSession(initModel, initEffort, "", "New Conversation", initPerm), ...cached];
  });
  const [openTabIds, setOpenTabIds] = useState<string[]>(() => {
    if (!liveBackend) return [];
    return initialRestoreTarget ? [initialRestoreTarget] : [];
  });
  const [activeSessionId, setActiveSessionId] = useState<string>(() => {
    if (!liveBackend) return "draft-session";
    return initialRestoreTarget || "draft-session";
  });
  const [sessionSort, setSessionSort] = useState<SessionSortMode>("recent");
  const draftManualOverrideRef = useRef<{
    model: boolean;
    effort: boolean;
    permission: boolean;
    project: boolean;
  }>({
    model: false,
    effort: false,
    permission: false,
    project: false,
  });
  // Per-session monotonic token preventing stale async Session.Open responses from overwriting newer in-flight sends/retries.
  const sessionOpenSeqRef = useRef<Map<string, number>>(new Map());

  const [workspaces, setWorkspaces] = useState<WorkspaceDTO[]>(() =>
    liveBackend
      ? []
      : [
          {
            id: "ws-default",
            name: "Default",
            projects: [],
            createdAt: 0,
            updatedAt: 0,
          },
        ],
  );
  const [activeWorkspaceId, setActiveWorkspaceId] = useState<string>(() =>
    liveBackend ? "" : "ws-default",
  );
  const activeWorkspaceIdRef = useRef<string>(activeWorkspaceId);
  activeWorkspaceIdRef.current = activeWorkspaceId;

  const [projectModal, setProjectModal] = useState<{
    mode: "existing" | "create";
    existingPath: string;
    parentPath: string;
    folderName: string;
    busy: boolean;
    error: string;
  } | null>(null);
  const projectModalRef = useRef(projectModal);
  projectModalRef.current = projectModal;
  const [windowMaximized, setWindowMaximized] = useState(false);

  const [files, setFiles] = useState<WorkspaceFile[]>([]);
  const [activeFilePath, setActiveFilePath] = useState<string>("");
  const activeFilePathRef = useRef<string>(activeFilePath);
  activeFilePathRef.current = activeFilePath;

  const [baseAgents, setBaseAgents] = useState<AgentSeat[]>([CLEAN_MAIN_AGENT]);
  const [focusedAgentId, setFocusedAgentId] = useState<string>("main");

  // Load offline preview mock fixtures dynamically ONLY when running without Go backend so Vite keeps them out of production index.js.
  useEffect(() => {
    if (liveBackend) return;
    let cancelled = false;
    void import("../bridge/mockFixtures").then((mod) => {
      if (cancelled) return;
      setProviders(mod.INITIAL_PROVIDERS);
      setSessions(mod.INITIAL_SESSIONS);
      setOpenTabIds(mod.INITIAL_SESSIONS.slice(0, 4).map((s) => s.id));
      if (mod.INITIAL_SESSIONS[0]?.id) {
        setActiveSessionId(mod.INITIAL_SESSIONS[0].id);
      }
      setFiles(mod.INITIAL_FILES);
      if (mod.INITIAL_FILES[0]?.path) {
        setActiveFilePath(mod.INITIAL_FILES[0].path);
        activeFilePathRef.current = mod.INITIAL_FILES[0].path;
      }
      setBaseAgents(mod.INITIAL_AGENTS);
    });
    return () => {
      cancelled = true;
    };
  }, [liveBackend]);

  const rightOpen = settings.rightOpen !== false;
  const setRightOpen = useCallback(
    (nextOrUpdater: boolean | ((prev: boolean) => boolean)) => {
      const prevOpen = settingsRef.current.rightOpen !== false;
      const nextOpen =
        typeof nextOrUpdater === "function" ? nextOrUpdater(prevOpen) : nextOrUpdater;
      if (nextOpen === prevOpen) return;
      const merged: InterfaceSettings = { ...settingsRef.current, rightOpen: nextOpen };
      settingsRef.current = merged;
      setSettings(liveBackend ? merged : saveLocalSettings(merged));
      if (liveBackend) {
        void desktopApi.settings.updateInterface({ rightOpen: nextOpen }).catch(reportSettingsError);
      }
    },
    [liveBackend],
  );
  const [irisActive, setIrisActive] = useState<boolean>(false);
  const [irisPopoverOpen, setIrisPopoverOpen] = useState<boolean>(false);
  const irisPopoverOpenRef = useRef(irisPopoverOpen);
  irisPopoverOpenRef.current = irisPopoverOpen;
  const [viewportWidth, setViewportWidth] = useState<number>(() =>
    typeof window !== "undefined" ? window.innerWidth : 1440,
  );

  const [settingsAlert, setSettingsAlert] = useState<{
    message: string;
    corrupt?: boolean;
    backupPath?: string;
  } | null>(null);
  const reportSettingsError = useCallback((err: unknown) => {
    const msg = err instanceof Error ? err.message : String(err);
    setSettingsAlert({
      message: msg,
      corrupt: /invalid settings|corrupt/i.test(msg),
    });
  }, []);
  const handleResetCorruptSettings = useCallback(async () => {
    if (!liveBackend) {
      setSettingsAlert(null);
      return;
    }
    try {
      const boot = await desktopApi.settings.resetCorruptSettings();
      if (boot?.interface) {
        const mapped = hydrateInterfaceFromGo(boot.interface);
        settingsRef.current = mapped;
        setSettings(mapped);
      }
      if (boot?.prefs) {
        setPrefs((prev) => {
          const merged = mergeDesktopPrefsFromGo(prev, boot.prefs);
          prefsRef.current = merged;
          return merged;
        });
      }
      setSettingsAlert(null);
    } catch (err) {
      reportSettingsError(err);
    }
  }, [liveBackend, reportSettingsError]);
  // Live Go backend metadata (populated only when running in Wails v3 or --desktop-api mode)
  const [appVersion, setAppVersion] = useState<string>("0.1.0-alpha");
  const [dataLocalDir, setDataLocalDir] = useState<string>("");
  const [fullAccessUnlocked, setFullAccessUnlocked] = useState<boolean>(() => !liveBackend);
  const fullAccessUnlockedRef = useRef<boolean>(fullAccessUnlocked);
  fullAccessUnlockedRef.current = fullAccessUnlocked;
  const [fullUnlockPrompt, setFullUnlockPrompt] = useState<{
    busy: boolean;
    error: string;
  } | null>(null);
  const fullUnlockActionRef = useRef<(() => void) | null>(null);
  const [clearComposerTick, setClearComposerTick] = useState(0);
  const [draftSyncTick, setDraftSyncTick] = useState(0);
  const [aafStatus, setAafStatus] = useState<AafStatusDTO | null>(null);
  const [updateStatus, setUpdateStatus] = useState<UpdateStatusDTO | null>(() => {
    if (!(import.meta as ImportMeta & { env?: { DEV?: boolean } }).env?.DEV) return null;
    try {
      const mockVer = new URLSearchParams(window.location.search).get("mockUpdate");
      if (mockVer) {
        return {
          available: true,
          currentVersion: "0.1.0-phase3.5",
          latestVersion: mockVer,
          releaseUrl: "https://github.com/WittyRyuji/WittyWorkGo/releases",
          notes: "Preview update banner",
          checkedAt: Math.floor(Date.now() / 1000),
        };
      }
    } catch {
      // Ignore URL parsing errors.
    }
    return null;
  });
  const liveSessionIdsRef = useRef<Set<string>>(new Set());
  const projectIdByNameRef = useRef<Map<string, string>>(new Map());
  const projectNameByIdRef = useRef<Map<string, string>>(new Map());
  const loadedFilePathsRef = useRef<Set<string>>(new Set());
  const prefsRef = useRef<RuntimePreferences>(prefs);
  const providersRef = useRef<ProviderSummary[]>(providers);
  const irisActiveRef = useRef<boolean>(irisActive);
  prefsRef.current = prefs;
  providersRef.current = providers;
  irisActiveRef.current = irisActive;

  const [settingsOpen, setSettingsOpen] = useState(false);
  const settingsOpenRef = useRef(settingsOpen);
  settingsOpenRef.current = settingsOpen;
  const [settingsPage, setSettingsPage] = useState<SettingsPageId>("appearance");
  const [paletteOpen, setPaletteOpen] = useState(false);
  const paletteOpenRef = useRef(paletteOpen);
  paletteOpenRef.current = paletteOpen;
  const [composerSeed, setComposerSeed] = useState("");
  const [pendingContextChips, setPendingContextChips] = useState<ComposerContextChip[]>([]);
  const [focusComposerTick, setFocusComposerTick] = useState(0);
  const [globalCtxMenu, setGlobalCtxMenu] = useState<{
    x: number;
    y: number;
    kind: "editable" | "selection";
    targetEl?: HTMLInputElement | HTMLTextAreaElement;
    selectedText: string;
  } | null>(null);
  const globalCtxMenuOpenRef = useRef(globalCtxMenu);
  globalCtxMenuOpenRef.current = globalCtxMenu;
  const globalCtxMenuRef = useRef<HTMLDivElement>(null);
  const previewTimersRef = useRef<Map<string, { timeout?: number; interval?: number }>>(new Map());
  const userStoppedRef = useRef<Set<string>>(new Set());
  const sessionsRef = useRef<SessionRecord[]>(sessions);
  sessionsRef.current = sessions;

  const updateActiveSessionContextChips = useCallback(
    (updater: (prev: ComposerContextChip[]) => ComposerContextChip[]) => {
      const sid = activeSessionIdRef.current;
      setPendingContextChips((prev) => {
        const next = updater(prev);
        if (sid) {
          const cur = getSessionDraftEntry(sid);
          setSessionDraftEntry(sid, { ...cur, contextChips: next });
        }
        return next;
      });
    },
    [],
  );

  const handleAttachContextChip = (chip: ComposerContextChip) => {
    updateActiveSessionContextChips((prev) => {
      const existsIdx = prev.findIndex(
        (c) =>
          c.kind === chip.kind &&
          c.filePath === chip.filePath &&
          c.startLine === chip.startLine &&
          c.endLine === chip.endLine &&
          c.snippet === chip.snippet,
      );
      if (existsIdx >= 0) {
        const next = [...prev];
        next[existsIdx] = chip;
        return next;
      }
      return [...prev, chip];
    });
    if (!chip.filePath.startsWith("chat/") && settings.workspaceMode === "pro") {
      setRightOpen(true);
      setActiveRightTabForSession("chat");
    }
    setFocusComposerTick((n) => n + 1);
  };

  useEffect(() => {
    const cached = getSessionDraftEntry(activeSessionId);
    setPendingContextChips(cached.contextChips);
  }, [activeSessionId]);

  const [promptNotices, setPromptNotices] = useState<string[]>([]);
  const promptNoticeTimerRef = useRef<number>(0);
  const handlePromptNotices = useCallback((notices: string[]) => {
    const clean = notices.map((n) => n.trim()).filter(Boolean);
    if (clean.length === 0) return;
    setPromptNotices(clean);
    if (promptNoticeTimerRef.current) window.clearTimeout(promptNoticeTimerRef.current);
    promptNoticeTimerRef.current = window.setTimeout(() => {
      promptNoticeTimerRef.current = 0;
      setPromptNotices([]);
    }, 7000);
  }, []);

  const [rejectedDrafts] = useState(createRejectedDrafts);
  useEffect(() => {
    rejectedDrafts.prune(new Set(sessions.map((s) => s.id)));
  }, [rejectedDrafts, sessions]);

  const syncReturnedInput = useCallback((sid: string) => {
    if (sid !== activeSessionIdRef.current) return;
    setPendingContextChips(getSessionDraftEntry(sid).contextChips);
    setDraftSyncTick((n) => n + 1);
  }, []);

  const handleRejectedMessage = useCallback((sid: string, msg: ChatMessage) => {
    rejectedDrafts.reject(sid, msg);
    syncReturnedInput(sid);
  }, [rejectedDrafts, syncReturnedInput]);

  const recoverRejectedMessage = (sid: string, id: string) => {
    if (sid === activeSessionIdRef.current && rejectedDrafts.recover(sid, id)) {
      syncReturnedInput(sid);
      setFocusComposerTick((n) => n + 1);
    }
  };

  const handleReturnSteersToDraft = useCallback((targetSid: string, returned: ChatMessage[]) => {
    const merged = returnSteersToSessionDraftCache(targetSid, returned);
    if (targetSid === activeSessionIdRef.current) {
      setPendingContextChips(merged.contextChips);
      setDraftSyncTick((n) => n + 1);
    }
  }, []);

  // Sync Windows native taskbar red notification count badge strictly to sessions requiring user intervention (asking / error).
  const taskbarAttentionCount = useMemo(
    () =>
      sessions.filter(
        (s) => !s.archived && (s.runState === "asking" || s.runState === "error"),
      ).length,
    [sessions],
  );

  useEffect(() => {
    if (!liveBackend) return;
    void desktopApi.window.setTaskbarBadge(taskbarAttentionCount).catch(() => {});
  }, [liveBackend, taskbarAttentionCount]);

  // Global desktop hygiene (#1 & #7):
  // 1. Prevent WebView2 from navigating away if a file is dropped outside ChatStream.
  // 2. Globally suppress Chromium/WebView2 default browser context menu (Back/Refresh/Save as/Print/Inspect)
  //    and replace it with a clean native-style Edit/Copy menu for inputs & text selections!
  useEffect(() => {
    const preventNavDrag = (e: DragEvent) => {
      if (Array.from(e.dataTransfer?.types ?? []).includes("Files")) {
        e.preventDefault();
      }
    };
    const onGlobalContextMenu = (e: MouseEvent) => {
      if (e.defaultPrevented) return;
      e.preventDefault();
      const target = e.target as HTMLElement | null;
      const editable = target?.closest("input, textarea") as
        | HTMLInputElement
        | HTMLTextAreaElement
        | null;
      if (
        editable &&
        !editable.disabled &&
        editable.type !== "password" &&
        editable.type !== "checkbox" &&
        editable.type !== "radio" &&
        editable.type !== "range"
      ) {
        const selStart = editable.selectionStart ?? 0;
        const selEnd = editable.selectionEnd ?? 0;
        const selectedText = selEnd > selStart ? editable.value.slice(selStart, selEnd) : "";
        setGlobalCtxMenu({
          x: Math.max(8, Math.min(e.clientX, window.innerWidth - 204)),
          y: Math.max(8, Math.min(e.clientY, window.innerHeight - 176)),
          kind: "editable",
          targetEl: editable,
          selectedText,
        });
        return;
      }
      const selText = window.getSelection()?.toString().trim() ?? "";
      if (selText) {
        setGlobalCtxMenu({
          x: Math.max(8, Math.min(e.clientX, window.innerWidth - 184)),
          y: Math.max(8, Math.min(e.clientY, window.innerHeight - 64)),
          kind: "selection",
          selectedText: selText,
        });
      } else {
        setGlobalCtxMenu(null);
      }
    };
    window.addEventListener("dragover", preventNavDrag);
    window.addEventListener("drop", preventNavDrag);
    window.addEventListener("contextmenu", onGlobalContextMenu);
    return () => {
      window.removeEventListener("dragover", preventNavDrag);
      window.removeEventListener("drop", preventNavDrag);
      window.removeEventListener("contextmenu", onGlobalContextMenu);
    };
  }, []);

  useEffect(() => {
    if (!globalCtxMenu) return;
    const onDown = (e: MouseEvent) => {
      if (globalCtxMenuRef.current && !globalCtxMenuRef.current.contains(e.target as Node)) {
        setGlobalCtxMenu(null);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setGlobalCtxMenu(null);
    };
    const onBlur = () => setGlobalCtxMenu(null);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    window.addEventListener("blur", onBlur);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("blur", onBlur);
    };
  }, [globalCtxMenu]);

  // Reconcile defaultModel & untouched New Conversation draft against live provider availability:
  // - Situation A (some providers healthy, selected/default model unavailable): NEVER silently switch away; keep user's model so ChatStream displays red `!` & blocks Send with clear reason.
  // - Situation B (zero reachable providers anywhere): clear draft model to "" ("No Available Model") and hide effort pill; clean saved defaultModel only if its provider was signed out / removed.
  const selectedSession = sessions.find((s) => s.id === activeSessionId) ?? sessions[0];
  const activeSession = useMemo(() => {
    const s = selectedSession;
    if (!s || s.model === "Fusion") return s;
    const mc = findModelConfig(providers, s.model);
    const raw = s.physicalWindow || mc?.contextWindow || s.contextWindowTokens;
    const hint = mc?.longContextThreshold || s.longContextThreshold || 0;
    const win = prefs.useLongContextThreshold && hint > 0 ? Math.min(raw, hint) : raw;
    if (!win || win === s.contextWindowTokens) return s;
    const pct = Math.min(100, Math.round(100 * s.contextUsedTokens / win));
    return { ...s, contextWindowTokens: win, contextPercent: pct,
      contextTokensLabel: `${pct}% · ${Math.round(s.contextUsedTokens / 1000)}K/${Math.round(win / 1000)}K` };
  }, [selectedSession, providers, prefs.useLongContextThreshold]);
  const activeFile: WorkspaceFile | null =
    files.find((f) => f.path === activeFilePath) ?? files[0] ?? null;

  const updateSettings = (patch: Partial<InterfaceSettings>) => {
    const prev = settingsRef.current;
    const merged: InterfaceSettings = { ...prev, ...patch };
    const next = liveBackend ? merged : saveLocalSettings(merged);
    settingsRef.current = next;
    setSettings(next);
    if (liveBackend) {
      void desktopApi.settings.updateInterface(patch).catch(reportSettingsError);
    }
  };

  const requestFullAccessUnlock = useCallback((onUnlocked: () => void) => {
    fullUnlockActionRef.current = onUnlocked;
    setFullUnlockPrompt({ busy: false, error: "" });
  }, []);

  const handleConfirmFullUnlock = useCallback(async () => {
    setFullUnlockPrompt((prev) => (prev ? { ...prev, busy: true, error: "" } : null));
    try {
      if (liveBackend) {
        await desktopApi.session.unlockFullAccess();
      }
      fullAccessUnlockedRef.current = true;
      setFullAccessUnlocked(true);
      const action = fullUnlockActionRef.current;
      fullUnlockActionRef.current = null;
      setFullUnlockPrompt(null);
      action?.();
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setFullUnlockPrompt((prev) => (prev ? { ...prev, busy: false, error: msg } : null));
    }
  }, [liveBackend]);

  const applyPrefsUpdate = (patch: Partial<RuntimePreferences>) => {
    const merged = { ...prefsRef.current, ...patch };
    const next = liveBackend ? merged : saveRuntimePrefs(merged);
    prefsRef.current = next;
    setPrefs(next);

    if (liveBackend) {
      void desktopApi.settings
        .updateRuntimePrefs(toDesktopPrefsDTO(next, irisActiveRef.current))
        .catch(reportSettingsError);
    }

    if (
      "defaultModel" in patch ||
      "defaultEffort" in patch ||
      "defaultPermission" in patch ||
      "modelEfforts" in patch ||
      "disabledModelEfforts" in patch ||
      "hiddenModels" in patch
    ) {
      setSessions((prevSessions) =>
        prevSessions.map((s) => {
          if (s.id === "draft-session" && s.messages.length === 0) {
            const firstHealthy = getFirstReachableModel(providersRef.current, next.hiddenModels);
            const effectiveModel = firstHealthy
              ? next.defaultModel || firstHealthy.id
              : "";
            const nextModel =
              draftManualOverrideRef.current.model && s.model
                ? s.model
                : effectiveModel;
            const nextEffort = nextModel
              ? resolvePreferredEffortForModel(
                  providersRef.current,
                  nextModel,
                  next.modelEfforts,
                  next.defaultEffort,
                  next.disabledModelEfforts,
                )
              : "";
            const nextPerm = draftManualOverrideRef.current.permission
              ? s.permissionMode
              : mapDefaultPermissionToMode(next.defaultPermission);
            return { ...s, model: nextModel, effort: nextEffort, permissionMode: nextPerm };
          }
          if ("disabledModelEfforts" in patch && s.model && s.model !== "Fusion") {
            const clamped = resolvePreferredEffortForModel(
              providersRef.current,
              s.model,
              undefined,
              s.effort,
              next.disabledModelEfforts,
            );
            return clamped !== s.effort ? { ...s, effort: clamped } : s;
          }
          return s;
        }),
      );
    }
  };

  const updatePrefs = (patch: Partial<RuntimePreferences>) => {
    if (
      patch.defaultPermission === "full" &&
      prefsRef.current.defaultPermission !== "full" &&
      liveBackend &&
      !fullAccessUnlockedRef.current
    ) {
      requestFullAccessUnlock(() => applyPrefsUpdate(patch));
      return;
    }
    applyPrefsUpdate(patch);
  };

  const {
    setSessionRightModules,
    setSessionRightActiveTab,
    filePayloads,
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
  } = useRightPaneModules({
    activeSession,
    settings,
    liveBackend,
    isNativeWails,
    rightOpen,
    setRightOpen,
  });

  const {
    reconcileProvidersAndDraft,
    refreshLiveProviders,
    refreshLocalExtensions,
  } = useProviderCatalog({
    liveBackend,
    prefsRef,
    providersRef,
    disabledProvidersRef,
    draftManualOverrideRef,
    irisActiveRef,
    setPrefs,
    setProviders,
    setSessions,
  });

  const {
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
  } = useWorkspaceExplorer({
    liveBackend,
    settings,
    prefs,
    prefsRef,
    activeSession,
    activeFile,
    effectiveRightTab,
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
    updateSettings,
    updatePrefs,
  });

  const agents = useFusionRoster({
    baseAgents,
    liveBackend,
    aafStatus,
    activeSession,
    providers,
    prefs,
  });

  const {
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
  } = useSessionCrud({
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
    onPurgeSessionRightModules: handlePurgeSessionRightModules,
  });

  const {
    handleResolveSpecialCard,
    handleStopTurn,
    handleQueueMessage,
    handleRemoveQueuedMessage,
    handleSteerMessage,
    handleSendQueuedNow,
    handleSendMessage,
    handleApproveDiff,
    oversizePrompt,
  } = useTurnExecution({
    liveBackend,
    settings,
    prefs,
    agents,
    sessions,
    activeSession,
    activeFile,
    settingsRef,
    prefsRef,
    providersRef,
    activeWorkspaceIdRef,
    sessionsRef,
    liveSessionIdsRef,
    sessionOpenSeqRef,
    previewTimersRef,
    userStoppedRef,
    setSessions,
    setOpenTabIds,
    setActiveSessionId,
    setSessionRightModules,
    setSessionRightActiveTab,
    rememberLastSession,
    onRejectedMessage: handleRejectedMessage,
    onReturnSteersToDraft: handleReturnSteersToDraft,
    onPromptNotices: handlePromptNotices,
  });

  useLiveBootstrap({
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
    sessionsRef,
    onRejectedMessage: handleRejectedMessage,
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
  });

  const applySessionPermission = (sid: string, permissionMode: PermissionMode) => {
    if (sid === "draft-session") {
      draftManualOverrideRef.current.permission = true;
    }
    setSessions((prev) =>
      prev.map((s) => (s.id === sid ? { ...s, permissionMode } : s)),
    );
    if (liveBackend && liveSessionIdsRef.current.has(sid)) {
      void desktopApi.session
        .selectModel({ sid, modelId: "", permissionMode })
        .catch(() => {});
    }
  };

  const handleChangeSessionPermission = (permissionMode: PermissionMode) => {
    const sid = activeSession.id;
    if (permissionMode === "full-access" && liveBackend && !fullAccessUnlockedRef.current) {
      requestFullAccessUnlock(() => applySessionPermission(sid, "full-access"));
      return;
    }
    applySessionPermission(sid, permissionMode);
  };

  const handleSendMessageGuarded = (
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ): boolean | void => {
    if (
      activeSession.permissionMode === "full-access" &&
      liveBackend &&
      !fullAccessUnlockedRef.current
    ) {
      requestFullAccessUnlock(() => {
        const res = handleSendMessage(text, attachments, contextChips);
        if (res !== false) {
          setClearComposerTick((n) => n + 1);
        }
      });
      return false;
    }
    return handleSendMessage(text, attachments, contextChips);
  };

  const openSettingsAt = (pageId: SettingsPageId = "appearance") => {
    setSettingsPage(pageId);
    setSettingsOpen(true);
  };

  // Draggable split-pane state with dynamic viewport-aware right panel max width
  const [draggingSide, setDraggingSide] = useState<"left" | "right" | null>(null);
  const dragStartRef = useRef<{ x: number; initial: number }>({ x: 0, initial: 0 });

  const computeMaxRightWidth = useCallback((leftW: number, zoom: number, vpWidth?: number) => {
    const rawW = vpWidth ?? (typeof window !== "undefined" ? window.innerWidth : 1440);
    const logicalViewport = Math.floor(rawW / Math.max(0.5, zoom || 1));
    // Reserve >= 300px for center workspace + splitters while allowing wide right panels up to 2400px
    return Math.min(2400, Math.max(520, logicalViewport - leftW - 300));
  }, []);

  const effectiveRightWidth = useMemo(() => {
    const maxR = computeMaxRightWidth(settings.leftWidth, settings.zoom, viewportWidth);
    return Math.min(maxR, Math.max(340, settings.rightWidth));
  }, [computeMaxRightWidth, settings.leftWidth, settings.rightWidth, settings.zoom, viewportWidth]);

  useEffect(() => {
    const onResize = () => setViewportWidth(window.innerWidth);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  // Stable Browser callbacks so RightPanel never re-probes or reloads iframes on parent re-renders
  const handleProbeEmbedUrl = useCallback(
    (url: string) => desktopApi.window.probeEmbedUrl(url).catch(() => null),
    [],
  );
  const handleSyncEmbeddedBrowser = useCallback((req: EmbeddedBrowserSyncReq) => {
    void desktopApi.window.syncEmbeddedBrowser(req).catch(() => {});
  }, []);
  const handleEmbeddedBrowserNav = useCallback(
    (tabId: string, action: "back" | "forward" | "reload") => {
      void desktopApi.window.embeddedBrowserNav(tabId, action).catch(() => {});
    },
    [],
  );
  const handleOpenExternalURL = useCallback((url: string) => {
    void desktopApi.window.openExternalURL(url).catch(() => {});
  }, []);

  const resolvedTheme = useMemo(() => resolveTheme(settings.theme), [settings.theme]);

  // Apply locked CSS variables to document root
  useEffect(() => {
    const root = document.documentElement;
    const hasWallpaper = Boolean(settings.backgroundImage);
    root.setAttribute("data-theme", resolvedTheme);
    root.setAttribute("data-reduced-motion", settings.reducedMotion ? "true" : "false");
    root.setAttribute("data-has-wallpaper", hasWallpaper ? "true" : "false");
    root.style.setProperty("--density", settings.panelDensity.toFixed(2));
    root.style.setProperty("--density-main", Math.min(1, settings.panelDensity + 0.04).toFixed(2));
    root.style.setProperty("--density-card", Math.min(1, settings.panelDensity + 0.06).toFixed(2));
    root.style.setProperty("--wp-opacity", settings.backgroundOpacity.toFixed(2));
    root.style.setProperty("--wp-blur", `${settings.backgroundBlur}px`);
    root.style.setProperty("--font-size-base", `${settings.fontSize}px`);
    if (settings.fontFamily) {
      root.style.setProperty("--font-ui", settings.fontFamily);
    } else {
      root.style.removeProperty("--font-ui");
    }
    if (settings.monoFontFamily) {
      root.style.setProperty("--font-mono", settings.monoFontFamily);
    } else {
      root.style.removeProperty("--font-mono");
    }
  }, [resolvedTheme, settings]);

  // Smooth pointer drag for resizable left sidebar & right panel (persists reliably on pointerup, pointercancel, and blur)
  useEffect(() => {
    if (!draggingSide) return;
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    let finished = false;

    const onMove = (e: PointerEvent) => {
      const dx = (e.clientX - dragStartRef.current.x) / settings.zoom;
      if (draggingSide === "left") {
        const nextLeft = Math.min(480, Math.max(180, Math.round(dragStartRef.current.initial + dx)));
        const next: InterfaceSettings = { ...settingsRef.current, leftWidth: nextLeft };
        settingsRef.current = next;
        setSettings(next);
      } else {
        const maxRight = computeMaxRightWidth(settingsRef.current.leftWidth, settings.zoom);
        const nextRight = Math.min(maxRight, Math.max(340, Math.round(dragStartRef.current.initial - dx)));
        const next: InterfaceSettings = { ...settingsRef.current, rightWidth: nextRight };
        settingsRef.current = next;
        setSettings(next);
      }
    };

    const finishDrag = () => {
      if (finished) return;
      finished = true;
      setDraggingSide(null);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      const latest = settingsRef.current;
      if (liveBackend) {
        void desktopApi.settings
          .updateInterface({ leftWidth: latest.leftWidth, rightWidth: latest.rightWidth })
          .catch(reportSettingsError);
      } else {
        saveLocalSettings(latest);
      }
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", finishDrag);
    window.addEventListener("pointercancel", finishDrag);
    window.addEventListener("blur", finishDrag);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", finishDrag);
      window.removeEventListener("pointercancel", finishDrag);
      window.removeEventListener("blur", finishDrag);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
    };
  }, [draggingSide, settings.zoom, liveBackend, computeMaxRightWidth]);

  const openBlankSessionRef = useRef(openBlankSession);
  openBlankSessionRef.current = openBlankSession;
  const handleCloseTabRef = useRef(handleCloseTab);
  handleCloseTabRef.current = handleCloseTab;
  const handleStopTurnRef = useRef(handleStopTurn);
  handleStopTurnRef.current = handleStopTurn;
  const handleChangeWorkspaceModeRef = useRef(handleChangeWorkspaceMode);
  handleChangeWorkspaceModeRef.current = handleChangeWorkspaceMode;
  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;

  // Dynamic keyboard shortcuts driven by user-configured prefs.shortcuts (fallback to canonical defaults).
  useEffect(() => {
    const parseShortcut = (spec: string) => {
      const parts = spec
        .split("+")
        .map((p) => p.trim().toLowerCase())
        .filter(Boolean);
      if (parts.length === 0) return null;
      const wantCtrl = parts.includes("ctrl") || parts.includes("cmd") || parts.includes("meta");
      const wantAlt = parts.includes("alt");
      const wantShift = parts.includes("shift");
      const keyTok = parts[parts.length - 1]!;
      return { wantCtrl, wantAlt, wantShift, keyTok, hasMod: wantCtrl || wantAlt || wantShift };
    };
    const matchesShortcut = (e: KeyboardEvent, spec: string): boolean => {
      const parsed = parseShortcut(spec);
      if (!parsed) return false;
      if (parsed.wantCtrl !== (e.ctrlKey || e.metaKey)) return false;
      if (parsed.wantAlt !== e.altKey) return false;
      if (parsed.wantShift !== e.shiftKey) return false;
      const k = e.key.toLowerCase();
      if (parsed.keyTok === "esc" || parsed.keyTok === "escape") return k === "escape";
      if (parsed.keyTok === "enter") return k === "enter";
      if (parsed.keyTok === "space") return k === " ";
      return k === parsed.keyTok;
    };
    const isEditableTarget = (target: EventTarget | null): boolean => {
      if (!(target instanceof HTMLElement)) return false;
      if (target.isContentEditable) return true;
      const tag = target.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
      return Boolean(target.closest(".cm-content, [contenteditable='true']"));
    };
    const keyFor = (id: string, fallback: string) =>
      prefsRef.current.shortcuts?.find((s) => s.id === id)?.keys?.trim() || fallback;

    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || e.repeat) return;
      const inEditable = isEditableTarget(e.target);
      const allowSpec = (spec: string) => {
        if (!inEditable) return true;
        const p = parseShortcut(spec);
        if (!p) return false;
        return p.wantCtrl || p.wantAlt || p.keyTok === "esc" || p.keyTok === "escape" || /^f(?:[1-9]|1[0-2])$/i.test(p.keyTok);
      };

      const paletteKey = keyFor("palette", "Ctrl+K");
      const settingsKey = keyFor("settings", "Ctrl+,");
      const rightPanelKey = keyFor("right-panel", "Ctrl+\\");
      const newTabKey = keyFor("new-tab", "Ctrl+N");
      const closeTabKey = keyFor("close-tab", "Ctrl+W");
      const stopKey = keyFor("stop", "Esc");

      if (allowSpec(paletteKey) && matchesShortcut(e, paletteKey)) {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      } else if (allowSpec(settingsKey) && matchesShortcut(e, settingsKey)) {
        e.preventDefault();
        setSettingsOpen((v) => !v);
      } else if (allowSpec(rightPanelKey) && matchesShortcut(e, rightPanelKey)) {
        e.preventDefault();
        setRightOpen((v) => !v);
      } else if (allowSpec(newTabKey) && matchesShortcut(e, newTabKey)) {
        e.preventDefault();
        openBlankSessionRef.current();
      } else if (allowSpec(closeTabKey) && matchesShortcut(e, closeTabKey)) {
        if (settingsRef.current.workspaceMode === "pro" && activeFilePathRef.current) {
          e.preventDefault();
          setActiveFilePath("");
          activeFilePathRef.current = "";
          handleChangeWorkspaceModeRef.current("standard");
          return;
        }
        const curSid = activeSessionIdRef.current;
        if (curSid && curSid !== "draft-session") {
          e.preventDefault();
          handleCloseTabRef.current(curSid);
        }
      } else if (allowSpec(stopKey) && matchesShortcut(e, stopKey)) {
        if (e.key === "Escape") {
          if (globalCtxMenuOpenRef.current) {
            e.preventDefault();
            setGlobalCtxMenu(null);
            return;
          }
          if (irisPopoverOpenRef.current) {
            e.preventDefault();
            setIrisPopoverOpen(false);
            return;
          }
          if (paletteOpenRef.current) {
            e.preventDefault();
            setPaletteOpen(false);
            return;
          }
          if (projectModalRef.current) {
            e.preventDefault();
            setProjectModal(null);
            return;
          }
          if (document.querySelector('[data-settings-submodal="true"]')) {
            return;
          }
          if (settingsOpenRef.current) {
            e.preventDefault();
            setSettingsOpen(false);
            return;
          }
          if (
            document.querySelector(
              '[role="dialog"], [role="menu"], [data-witty-overlay="true"], [data-pro-find-bar="true"]',
            )
          ) {
            // Let the active overlay or in-editor find bar consume Escape without killing background AI turns.
            return;
          }
        }
        const curSid = activeSessionIdRef.current;
        const curSess = sessionsRef.current.find((s) => s.id === curSid);
        if (curSess && (curSess.runState === "working" || curSess.runState === "asking")) {
          e.preventDefault();
          handleStopTurnRef.current(curSid);
          return;
        }
      } else if (e.key === "Escape") {
        if (document.querySelector('[data-settings-submodal="true"]')) {
          return;
        }
        setGlobalCtxMenu(null);
        setIrisPopoverOpen(false);
        setPaletteOpen(false);
        setProjectModal(null);
        setSettingsOpen(false);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

      return (
    <div
      data-app-shell-root="true"
      className="relative flex h-full w-full flex-col overflow-hidden"
      style={{ zoom: settings.zoom }}
    >
      {/* Layer 2: Crisp WittyWorkGo ADE Shell (Titlebar stays solid above wallpaper) */}
      <div className="relative z-10 flex h-full min-h-0 w-full flex-col overflow-hidden">
        <Titlebar
          lang={settings.language}
          leftWidth={settings.leftWidth}
          openTabIds={openTabIds}
          sessions={sessions}
          activeSessionId={activeSession.id}
          mode={settings.workspaceMode}
          irisActive={irisActive}
          aafServiceState={(() => {
            if (liveBackend && aafStatus) {
              return aafStatus.serviceState;
            }
            if (!irisActive) return "unconfigured" as const;
            if (prefs.aafMode === "custom") {
              const p = prefs.aafPath.trim();
              if (!p) return "unconfigured" as const;
              if (/(error|missing|invalid)/i.test(p) || !/\.(json|exe|app)$/i.test(p)) {
                return "error" as const;
              }
              return "online" as const;
            }
            return prefs.aafFound.trim() ? ("online" as const) : ("unconfigured" as const);
          })()}
          aafDetail={
            aafStatus
              ? {
                  addr: aafStatus.addr,
                  activePackName: aafStatus.activePack?.name,
                  errorText: aafStatus.errorText,
                }
              : undefined
          }
          onToggleIris={() => {
            const next = !irisActive;
            setIrisActive(next);
            if (liveBackend) {
              void desktopApi.aaf
                .setEnabled(next)
                .then((st) => setAafStatus(st))
                .catch(() => {});
            }
          }}
          onProbeAaf={async () => {
            if (!liveBackend) return;
            const st = await desktopApi.aaf.probe().catch(() => null);
            if (st) {
              setAafStatus(st);
              setIrisActive(st.enabled);
              setPrefs((prev) => ({
                ...prev,
                aafFound: st.resolvedPath || prev.aafFound,
              }));
            }
          }}
          onOpenAafSettings={() => {
            setSettingsPage("programs");
            setSettingsOpen(true);
          }}
          onWindowMinimize={() => {
            if (liveBackend) void desktopApi.window.minimize().catch(() => {});
          }}
          onWindowToggleMaximize={() => {
            if (liveBackend) {
              void desktopApi.window
                .toggleMaximize()
                .then((st) => {
                  if (st && typeof st.maximized === "boolean") {
                    setWindowMaximized(st.maximized);
                  }
                })
                .catch(() => {});
            }
          }}
          onWindowClose={() => {
            if (liveBackend) void desktopApi.window.close().catch(() => {});
          }}
          windowMaximized={windowMaximized}
          onSelectTab={handleSelectSession}
          onCloseTab={handleCloseTab}
          onNewTab={() => openBlankSession(activeSession.project)}
          onChangeMode={handleChangeWorkspaceMode}
          onIrisPopoverOpenChange={setIrisPopoverOpen}
        />

        {settingsAlert && (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-2 border-b px-3.5 py-2 text-[12px]"
            style={{
              background: "rgba(209, 59, 75, 0.10)",
              borderColor: "rgba(209, 59, 75, 0.30)",
              color: "var(--status-err)",
            }}
          >
            <span className="min-w-0 flex-1 truncate font-medium">
              {settings.language === "zh-CN"
                ? `配置文件读写异常：${settingsAlert.message}${settingsAlert.backupPath ? `（已留存备份：${settingsAlert.backupPath}）` : ""}`
                : `Settings error: ${settingsAlert.message}${settingsAlert.backupPath ? ` (backup: ${settingsAlert.backupPath})` : ""}`}
            </span>
            <div className="flex shrink-0 items-center gap-1.5">
              <button
                type="button"
                onClick={() => {
                  if (liveBackend) void desktopApi.window.revealPath("datalocal", "");
                }}
                className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "rgba(209, 59, 75, 0.35)",
                  color: "var(--text-primary)",
                }}
              >
                {settings.language === "zh-CN" ? "打开数据目录" : "Open Data Dir"}
              </button>
              <button
                type="button"
                onClick={() => void handleResetCorruptSettings()}
                className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "rgba(209, 59, 75, 0.45)",
                  color: "var(--status-err)",
                }}
              >
                {settings.language === "zh-CN" ? "恢复默认设置" : "Reset Defaults"}
              </button>
              <button
                type="button"
                onClick={() => setSettingsAlert(null)}
                className="calm-ctl cursor-pointer rounded-[6px] px-1.5 py-1 text-[11.5px]"
                style={{ color: "var(--text-secondary)" }}
                aria-label="Dismiss"
              >
                ×
              </button>
            </div>
          </div>
        )}

        <div className="relative flex min-h-0 flex-1 overflow-hidden">
          {/* Layer 0: Full-Workspace Background Wallpaper strictly below Titlebar (clipped to prevent any scrollbar) */}
          {settings.backgroundImage && (
            <div
              aria-hidden="true"
              data-wallpaper-layer="true"
              className="pointer-events-none absolute inset-0 z-0 overflow-hidden"
            >
              <div
                className="absolute -inset-6 bg-cover bg-center"
                style={{
                  backgroundImage: `url("${settings.backgroundImage}")`,
                  filter: settings.backgroundBlur > 0 ? `blur(${settings.backgroundBlur}px)` : "none",
                  opacity: Math.min(1, Math.max(0, settings.backgroundOpacity)),
                }}
              />
            </div>
          )}

          <Sidebar
            lang={settings.language}
            width={settings.leftWidth}
            workspaces={
              workspaces.length > 0
                ? workspaces.map((w) => ({
                    id: w.id,
                    name: w.name,
                    projectCount: liveBackend ? w.projects.length : prefs.projects.length,
                  }))
                : [{ id: "ws-default", name: "Default", projectCount: prefs.projects.length }]
            }
            activeWorkspaceId={activeWorkspaceId || workspaces[0]?.id || "ws-default"}
            onSelectWorkspace={handleSelectWorkspace}
            onCreateWorkspace={handleCreateWorkspace}
            onDeleteWorkspace={handleDeleteWorkspace}
            projects={prefs.projects}
            files={files}
            activeFilePath={activeFile?.path ?? ""}
            sessions={sessions}
            providers={providers}
            openTabIds={openTabIds}
            activeSessionId={activeSession.id}
            sessionSort={sessionSort}
            sessionOrder={prefs.sessionOrder ?? []}
            onChangeSessionSort={setSessionSort}
            onSelectFile={handleOpenFile}
            onSelectSession={handleSelectSession}
            onNewSession={openBlankSession}
            onPinSession={handlePinSession}
            onArchiveSession={handleArchiveSession}
            onRenameSession={handleRenameSession}
            onAssignSessionProject={handleChangeSessionProject}
            onForkSession={(sid, uptoTurnSeq) => void handleForkSession(sid, uptoTurnSeq)}
            onDeleteSession={handleDeleteSession}
            onReorderSession={handleReorderSession}
            onOpenAddProjectModal={() =>
              setProjectModal({
                mode: "existing",
                existingPath: "",
                parentPath: "",
                folderName: "",
                busy: false,
                error: "",
              })
            }
            onRevealDefaultProject={
              liveBackend
                ? () => {
                    void desktopApi.window.revealPath("project", "defa-ult0").catch(() => {});
                  }
                : undefined
            }
            onRemoveProject={(projectId) => {
              if (liveBackend) {
                void desktopApi.workspace
                  .removeProjectFromWorkspace(activeWorkspaceIdRef.current, projectId)
                  .then(() => refreshLiveProjects(activeWorkspaceIdRef.current))
                  .catch(() => {});
                return;
              }
              updatePrefs({ projects: prefs.projects.filter((p) => p.id !== projectId) });
            }}
            onCreateProjectEntry={(projectName, kind, entryName) => {
              const clean = entryName.trim();
              if (!clean) return;
              const isFolder = kind === "folder";
              const newFullPath = `${projectName}/${clean}`;
              if (liveBackend) {
                const projId = projectIdByNameRef.current.get(projectName);
                if (projId) {
                  void desktopApi.workspace
                    .createEntry({ projectId: projId, relPath: clean, kind })
                    .then(() =>
                      refreshLiveProjects(
                        activeWorkspaceIdRef.current,
                        isFolder ? undefined : newFullPath,
                      ),
                    )
                    .catch(() => {});
                  return;
                }
              }
              const path = newFullPath;
              const ext = clean.split(".").pop()?.toLowerCase();
              const langType: WorkspaceFile["lang"] =
                ext === "md"
                  ? "markdown"
                  : ext === "sql"
                    ? "sql"
                    : ext === "json"
                      ? "json"
                      : ext === "ts" || ext === "tsx"
                        ? "typescript"
                        : ext === "js" || ext === "jsx"
                          ? "javascript"
                          : ext === "py"
                            ? "python"
                            : ext === "rs"
                              ? "rust"
                              : ext === "css"
                                ? "css"
                                : ext === "html"
                                  ? "html"
                                  : ext === "yaml" || ext === "yml"
                                    ? "yaml"
                                    : ext === "go"
                                      ? "go"
                                      : "text";
              const created: WorkspaceFile = {
                path,
                name: clean,
                project: projectName,
                kind,
                lang: langType,
                added: isFolder ? 0 : 1,
                removed: 0,
                originalContent: "",
                content: isFolder
                  ? ""
                  : langType === "markdown"
                    ? `# ${clean}\n\n`
                    : langType === "sql"
                      ? `-- ${clean}\n`
                      : langType === "json"
                        ? `{\n  "name": "${clean}"\n}`
                        : langType === "go"
                          ? `package main\n\n// ${clean}\n`
                          : "",
              };
              setFiles((prev) => [...prev, created]);
              if (!isFolder) {
                setActiveFilePath(path);
                activeFilePathRef.current = path;
              }
            }}
            onOpenCommandPalette={() => setPaletteOpen(true)}
            onOpenSettings={() => openSettingsAt("appearance")}
            updateAvailable={
              updateStatus?.available
                ? { version: updateStatus.latestVersion, releaseUrl: updateStatus.releaseUrl }
                : null
            }
            onOpenUpdate={() => openSettingsAt("about")}
          />

          {/* Draggable Left Splitter (Double-click resets to 232px) */}
          <div
            role="separator"
            aria-orientation="vertical"
            title="Drag to resize sidebar (double-click to reset)"
            data-dragging={draggingSide === "left" ? "true" : "false"}
            onPointerDown={(e) => {
              try {
                e.currentTarget.setPointerCapture(e.pointerId);
              } catch {
                // Ignore synthetic pointer events without capture id.
              }
              dragStartRef.current = { x: e.clientX, initial: settings.leftWidth };
              setDraggingSide("left");
            }}
            onDoubleClick={() => updateSettings({ leftWidth: DEFAULT_SETTINGS.leftWidth })}
            className="resize-handle relative z-10"
          />

          {/* Center Primary Stage */}
          {settings.workspaceMode === "standard" ? (
            <div className="relative z-10 flex min-h-0 min-w-0 flex-1">
              <ChatStream
                lang={settings.language}
                resolvedTheme={resolvedTheme}
                session={activeSession}
                agents={agents}
                projects={prefs.projects}
                providers={providers}
                hiddenModels={prefs.hiddenModels}
                disabledModelEfforts={prefs.disabledModelEfforts}
                fusionConfig={{
                  fusionMain: prefs.fusionMain,
                  fusionWorkers: prefs.fusionWorkers,
                  fusionLights: prefs.fusionLights,
                  hiddenModels: prefs.hiddenModels,
                }}
                compactAt={prefs.compactAt}
                compactAuto={prefs.compactAuto}
                useLongContextThreshold={prefs.useLongContextThreshold}
                maxImageSide={prefs.maxImageSide ?? 2048}
                maxAttachmentMB={prefs.maxAttachmentMB ?? 20}
                liveBackend={liveBackend}
                fullAccessUnlocked={fullAccessUnlocked}
                clearComposerTick={clearComposerTick}
                draftSyncTick={draftSyncTick}
                rejectedDrafts={rejectedDrafts.list(activeSession.id)}
                onRecoverRejected={recoverRejectedMessage}
                composerSeed={composerSeed}
                onClearComposerSeed={() => setComposerSeed("")}
                pendingContextChips={pendingContextChips}
                onRemoveContextChip={(id) =>
                  updateActiveSessionContextChips((prev) => prev.filter((c) => c.id !== id))
                }
                onClearContextChips={() => updateActiveSessionContextChips(() => [])}
                focusComposerTick={focusComposerTick}
                followUpMode={prefs.followUpMode}
                onAttachContextChip={handleAttachContextChip}
                onStopTurn={() => handleStopTurn(activeSession.id)}
                onQueueMessage={(text, atts, chips) =>
                  handleQueueMessage(activeSession.id, text, atts, chips)
                }
                onSteerMessage={(text, atts, chips) =>
                  handleSteerMessage(activeSession.id, text, atts, chips)
                }
                onRemoveQueuedMessage={(qid) =>
                  handleRemoveQueuedMessage(activeSession.id, qid)
                }
                onSendQueuedNow={(qid) => handleSendQueuedNow(activeSession.id, qid)}
                onClearActiveGoal={() =>
                  setSessions((prev) =>
                    prev.map((s) =>
                      s.id === activeSession.id
                        ? {
                            ...s,
                            activeGoal: null,
                            messages: s.messages.map((m) =>
                              m.role === "user" && m.goalMode && m.goalState === "active"
                                ? { ...m, goalState: "completed" }
                                : m,
                            ),
                          }
                        : s,
                    ),
                  )
                }
                onSendMessage={handleSendMessageGuarded}
                onLoadOlderHistory={() => handleLoadOlderHistory(activeSession.id)}
                onApproveDiff={handleApproveDiff}
                onOpenFileReview={(path) => {
                  setActiveFilePath(path);
                  handleOpenModuleKind("review");
                }}
                onOpenLocalFile={handleOpenFile}
                onOpenInEmbeddedBrowser={handleAddBrowserTab}
                onPreviewAttachment={handlePreviewAttachment}
                onResolveSpecialCard={handleResolveSpecialCard}
                onOpenTeamPanel={() => {
                  setRightOpen(true);
                  setActiveRightTabForSession("team");
                }}
                onOpenPlanPanel={() => {
                  handleOpenModuleKind("plan");
                }}
                onOpenProviderSettings={() => openSettingsAt("providers")}
                onOpenFusionSettings={() => openSettingsAt("fusion")}
                onRefreshProviders={liveBackend ? () => refreshLiveProviders(true) : undefined}
                onChangeModel={handleChangeSessionModel}
                onChangeEffort={handleChangeSessionEffort}
                onChangePermission={handleChangeSessionPermission}
                onChangeProject={(projectId, projectName) =>
                  handleChangeSessionProject(activeSession.id, projectId, projectName)
                }
                onBranchFromTurn={(turnSeq) => void handleForkSession(activeSession.id, turnSeq)}
              />
            </div>
          ) : (
            <LazyErrorBoundary
              resetKey={activeFile?.path || settings.workspaceMode}
              lang={settings.language}
              fallbackLabel={
                settings.language === "zh-CN" ? "PRO 编辑器加载失败" : "Failed to load PRO editor"
              }
            >
              <Suspense
                fallback={
                  <div
                    className="flex flex-1 items-center justify-center text-[12px]"
                    style={{ background: "var(--bg-pro-editor)", color: "var(--text-faint)" }}
                  >
                    {settings.language === "zh-CN" ? "正在加载 PRO 编辑器..." : "Loading PRO editor..."}
                  </div>
                }
              >
                <LazyProEditor
                  lang={settings.language}
                  resolvedTheme={resolvedTheme}
                  file={activeFile}
                  agentName={agents[0]?.name || "Iris"}
                  codingPrefs={prefs.coding}
                  onUpdateFileContent={handleUpdateFileContent}
                  onSaveFile={handleSaveFile}
                  onReopenEncoding={liveBackend ? handleReopenFileWithEncoding : undefined}
                  onAcceptDiskVersion={handleAcceptDiskVersion}
                  onFormatFile={liveBackend ? handleFormatFile : undefined}
                  onAttachContextChip={handleAttachContextChip}
                />
              </Suspense>
            </LazyErrorBoundary>
          )}

          {/* Draggable Right Splitter + Right Panel */}
          {rightOpen ? (
            <>
              <div
                role="separator"
                aria-orientation="vertical"
                title="Drag to resize right panel (double-click to reset)"
                data-dragging={draggingSide === "right" ? "true" : "false"}
                onPointerDown={(e) => {
                  try {
                    e.currentTarget.setPointerCapture(e.pointerId);
                  } catch {
                    // Ignore synthetic pointer events without capture id.
                  }
                  dragStartRef.current = { x: e.clientX, initial: effectiveRightWidth };
                  setDraggingSide("right");
                }}
                onDoubleClick={() => updateSettings({ rightWidth: DEFAULT_SETTINGS.rightWidth })}
                className="resize-handle relative z-10"
              />
              <RightPanel
                lang={settings.language}
                width={effectiveRightWidth}
                uiZoom={settings.zoom}
                resolvedTheme={resolvedTheme}
                hiddenModels={prefs.hiddenModels}
                disabledModelEfforts={prefs.disabledModelEfforts}
                fusionConfig={{
                  fusionMain: prefs.fusionMain,
                  fusionWorkers: prefs.fusionWorkers,
                  fusionLights: prefs.fusionLights,
                  hiddenModels: prefs.hiddenModels,
                }}
                compactAt={prefs.compactAt}
                compactAuto={prefs.compactAuto}
                useLongContextThreshold={prefs.useLongContextThreshold}
                maxImageSide={prefs.maxImageSide ?? 2048}
                maxAttachmentMB={prefs.maxAttachmentMB ?? 20}
                workspaceMode={settings.workspaceMode}
                activeTab={effectiveRightTab}
                modules={effectiveRightModules}
                agents={agents}
                projects={prefs.projects}
                fusionGroups={prefs.fusionGroups}
                focusedAgentId={focusedAgentId}
                activeFile={activeFile}
                files={files}
                filePayloads={filePayloads}
                session={activeSession}
                providers={providers}
                liveBackend={liveBackend}
                isNativeWails={isNativeWails}
                fullAccessUnlocked={fullAccessUnlocked}
                clearComposerTick={clearComposerTick}
                draftSyncTick={draftSyncTick}
                rejectedDrafts={rejectedDrafts.list(activeSession.id)}
                onRecoverRejected={recoverRejectedMessage}
                composerSeed={composerSeed}
                onClearComposerSeed={() => setComposerSeed("")}
                pendingContextChips={pendingContextChips}
                onRemoveContextChip={(id) =>
                  updateActiveSessionContextChips((prev) => prev.filter((c) => c.id !== id))
                }
                onClearContextChips={() => updateActiveSessionContextChips(() => [])}
                focusComposerTick={focusComposerTick}
                followUpMode={prefs.followUpMode}
                onAttachContextChip={handleAttachContextChip}
                onStopTurn={() => handleStopTurn(activeSession.id)}
                onQueueMessage={(text, atts, chips) =>
                  handleQueueMessage(activeSession.id, text, atts, chips)
                }
                onSteerMessage={(text, atts, chips) =>
                  handleSteerMessage(activeSession.id, text, atts, chips)
                }
                onRemoveQueuedMessage={(qid) =>
                  handleRemoveQueuedMessage(activeSession.id, qid)
                }
                onSendQueuedNow={(qid) => handleSendQueuedNow(activeSession.id, qid)}
                onClearActiveGoal={() =>
                  setSessions((prev) =>
                    prev.map((s) =>
                      s.id === activeSession.id
                        ? {
                            ...s,
                            activeGoal: null,
                            messages: s.messages.map((m) =>
                              m.role === "user" && m.goalMode && m.goalState === "active"
                                ? { ...m, goalState: "completed" }
                                : m,
                            ),
                          }
                        : s,
                    ),
                  )
                }
                onChangeTab={(tabId) => setActiveRightTabForSession(tabId)}
                onCloseModule={handleCloseRightModule}
                onAddBrowserTab={handleAddBrowserTab}
                onUpdateBrowserTab={handleUpdateBrowserTab}
                onOpenLocalFileDialog={liveBackend ? () => void handleOpenLocalFileDialog() : undefined}
                onOpenModuleKind={handleOpenModuleKind}
                onRetryLoadFile={(mod) => void loadRightFilePayload(mod)}
                onSubmitMarkdownComments={(_filePath, formattedPrompt) =>
                  handleSendMessage(formattedPrompt)
                }
                onCollapse={() => setRightOpen(false)}
                onFocusAgent={setFocusedAgentId}
                onMentionAgent={(tag) => {
                  setComposerSeed(tag);
                  if (settings.workspaceMode === "pro") {
                    setActiveRightTabForSession("chat");
                  }
                  setFocusComposerTick((n) => n + 1);
                }}
                onSelectFile={handleOpenFile}
                onPreviewAttachment={handlePreviewAttachment}
                onOpenInPro={handleOpenInPro}
                onOpenProviderSettings={() => openSettingsAt("providers")}
                onOpenFusionSettings={() => openSettingsAt("fusion")}
                onRefreshProviders={liveBackend ? () => refreshLiveProviders(true) : undefined}
                onSendMessage={handleSendMessageGuarded}
                onLoadOlderHistory={() => handleLoadOlderHistory(activeSession.id)}
                onApproveDiff={handleApproveDiff}
                onResolveSpecialCard={handleResolveSpecialCard}
                onChangeModel={handleChangeSessionModel}
                onChangeEffort={handleChangeSessionEffort}
                onChangePermission={handleChangeSessionPermission}
                onChangeProject={(projectId, projectName) =>
                  handleChangeSessionProject(activeSession.id, projectId, projectName)
                }
                onBranchFromTurn={(turnSeq) => void handleForkSession(activeSession.id, turnSeq)}
                onTogglePlanStep={(stepId) =>
                  setSessions((prev) =>
                    prev.map((s) =>
                      s.id === activeSession.id && s.plan
                        ? {
                            ...s,
                            plan: {
                              ...s.plan,
                              steps: s.plan.steps.map((st) =>
                                st.id === stepId
                                  ? {
                                      ...st,
                                      state:
                                        st.state === "completed"
                                          ? "pending"
                                          : st.state === "in_progress"
                                            ? "completed"
                                            : "in_progress",
                                    }
                                  : st,
                              ),
                            },
                          }
                        : s,
                    ),
                  )
                }
                embeddedBrowserObscured={Boolean(
                  settingsOpen ||
                    paletteOpen ||
                    projectModal ||
                    fullUnlockPrompt ||
                    globalCtxMenu ||
                    irisPopoverOpen,
                )}
                onProbeEmbedUrl={liveBackend ? handleProbeEmbedUrl : undefined}
                onSyncEmbeddedBrowser={isNativeWails ? handleSyncEmbeddedBrowser : undefined}
                onEmbeddedBrowserNav={isNativeWails ? handleEmbeddedBrowserNav : undefined}
                onOpenExternalURL={liveBackend ? handleOpenExternalURL : undefined}
              />
            </>
          ) : (
            <button
              type="button"
              title={
                settings.language === "zh-CN"
                  ? "展开右侧面板 (Ctrl+\\)"
                  : "Open Right Panel (Ctrl+\\)"
              }
              onClick={() => setRightOpen(true)}
              className="calm-ctl absolute top-2.5 right-3 z-20 flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg border"
              style={{
                position: "absolute",
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                color: "var(--text-secondary)",
                boxShadow: "var(--shadow-card)",
              }}
            >
              <PanelRightOpen className="h-4 w-4" />
            </button>
          )}
        </div>
      </div>

      {settingsOpen && (
        <LazyErrorBoundary
          resetKey={settingsPage}
          lang={settings.language}
          fallbackLabel={
            settings.language === "zh-CN" ? "设置面板加载失败" : "Failed to load Settings"
          }
        >
          <Suspense fallback={null}>
            <LazyAppSettingsHost
              settingsOpen={settingsOpen}
              setSettingsOpen={setSettingsOpen}
              settingsPage={settingsPage}
              resolvedTheme={resolvedTheme}
              settings={settings}
              setSettings={setSettings}
              settingsRef={settingsRef}
              prefs={prefs}
              setPrefs={setPrefs}
              prefsRef={prefsRef}
              providers={providers}
              setProviders={setProviders}
              providersRef={providersRef}
              disabledProvidersRef={disabledProvidersRef}
              activeWorkspaceIdRef={activeWorkspaceIdRef}
              appVersion={appVersion}
              dataLocalDir={dataLocalDir}
              updateStatus={updateStatus}
              setUpdateStatus={setUpdateStatus}
              setAafStatus={setAafStatus}
              isNativeWails={isNativeWails}
              liveBackend={liveBackend}
              updateSettings={updateSettings}
              updatePrefs={updatePrefs}
              reconcileProvidersAndDraft={reconcileProvidersAndDraft}
              refreshLiveProviders={refreshLiveProviders}
              refreshLiveProjects={refreshLiveProjects}
              refreshLocalExtensions={refreshLocalExtensions}
            />
          </Suspense>
        </LazyErrorBoundary>
      )}
      <NewProjectModal
        projectModal={projectModal}
        setProjectModal={setProjectModal}
        settings={settings}
        isNativeWails={isNativeWails}
        workspaces={workspaces}
        activeWorkspaceId={activeWorkspaceId}
        joinProjectPath={joinProjectPath}
        handleSubmitProjectModal={handleSubmitProjectModal}
      />
      <FullAccessUnlockModal
        open={Boolean(fullUnlockPrompt)}
        lang={settings.language}
        busy={Boolean(fullUnlockPrompt?.busy)}
        error={fullUnlockPrompt?.error || ""}
        onCancel={() => {
          if (!fullUnlockPrompt?.busy) {
            fullUnlockActionRef.current = null;
            setFullUnlockPrompt(null);
          }
        }}
        onConfirm={handleConfirmFullUnlock}
      />
      <OversizeMessageModal
        open={Boolean(oversizePrompt)}
        isRetry={oversizePrompt?.isRetry}
        compactOnly={oversizePrompt?.compactOnly}
        lang={settings.language}
        oversizeReason={oversizePrompt?.oversizeReason}
        estimatedTokens={oversizePrompt?.estimatedTokens ?? 0}
        limitTokens={oversizePrompt?.limitTokens ?? 0}
        estimatedBytes={oversizePrompt?.estimatedBytes}
        limitBytes={oversizePrompt?.limitBytes}
        largestAttachment={oversizePrompt?.largestAttachment}
        largestTokens={oversizePrompt?.largestTokens}
        onEdit={() => oversizePrompt?.onEdit()}
        onSendAnyway={() => oversizePrompt?.onSendAnyway()}
      />
      {promptNotices.length > 0 && (
        <div
          role="status"
          className="fixed bottom-4 right-4 z-[240] max-w-[420px] rounded-[10px] border px-3.5 py-2.5 text-[11.5px] leading-snug shadow-lg"
          style={{
            background: "var(--bg-card)",
            borderColor: "var(--status-warn)",
            color: "var(--text-primary)",
          }}
        >
          <div className="flex items-start justify-between gap-3">
            <div className="space-y-1">
              {promptNotices.map((msg, idx) => (
                <div key={idx}>{msg}</div>
              ))}
            </div>
            <button
              type="button"
              onClick={() => setPromptNotices([])}
              className="calm-ctl shrink-0 cursor-pointer rounded px-1 text-[11px]"
              style={{ color: "var(--text-muted)" }}
              aria-label="Dismiss"
            >
              ×
            </button>
          </div>
        </div>
      )}
      {paletteOpen && (
        <LazyErrorBoundary
          resetKey={paletteOpen ? "open" : "closed"}
          lang={settings.language}
          fallbackLabel={
            settings.language === "zh-CN" ? "命令面板加载失败" : "Failed to load Command Palette"
          }
        >
          <Suspense fallback={null}>
            <LazyCommandPalette
              open={paletteOpen}
              lang={settings.language}
              sessions={sessions}
              files={files}
              onClose={() => setPaletteOpen(false)}
              onSelectSession={handleSelectSession}
              onSelectFile={handleOpenFile}
              onToggleTheme={() =>
                updateSettings({ theme: resolvedTheme === "dark" ? "light" : "dark" })
              }
              onToggleMode={() =>
                handleChangeWorkspaceMode(
                  settings.workspaceMode === "standard" ? "pro" : "standard",
                )
              }
              onOpenSettings={() => setSettingsOpen(true)}
            />
          </Suspense>
        </LazyErrorBoundary>
      )}

      <GlobalWindowChromeOverlays
        isNativeWails={isNativeWails}
        windowMaximized={windowMaximized}
        settings={settings}
        globalCtxMenu={globalCtxMenu}
        setGlobalCtxMenu={setGlobalCtxMenu}
        globalCtxMenuRef={globalCtxMenuRef}
      />
    </div>
  );
}
