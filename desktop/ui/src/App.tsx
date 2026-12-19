import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { AnimatePresence, motion } from "motion/react";
import {
  ClipboardPaste,
  Copy,
  FolderOpen,
  FolderPlus,
  PanelRightOpen,
  Scissors,
  TextSelect,
  X,
} from "lucide-react";
import {
  CLEAN_MAIN_AGENT,
  CLEAN_RUNTIME_PREFS,
  DEFAULT_SETTINGS,
  INITIAL_AGENTS,
  INITIAL_FILES,
  INITIAL_PROVIDERS,
  INITIAL_SESSIONS,
  WITTY_KIND,
  createCleanSession,
  desktopApi,
  detectTransportMode,
  ensureWailsRuntime,
  isLiveBackend,
  loadLocalSettings,
  loadRuntimePrefs,
  resolveAssetUrl,
  saveLocalSettings,
  saveRuntimePrefs,
  subscribeBackendEvents,
  type AafStatusDTO,
  type BinaryFileDTO,
  type BrowserEventDTO,
  type EmbeddedBrowserSyncReq,
  type UpdateStatusDTO,
  type WorkspaceDTO,
} from "../bridge/client";
import { hydrateLocaleCatalog } from "../bridge/locale";
import {
  applyDataWittyFrame,
  applyInteractionEvent,
  canonicalizeModelId,
  detectPreviewFileKind,
  evaluateFusionReadiness,
  findModelConfig,
  formatAgentMentionHandle,
  formatTelemetryModelName,
  getFirstReachableModel,
  getModelAvailability,
  hydrateInterfaceFromGo,
  isModelOwnedByConfiguredProvider,
  mapDefaultPermissionToMode,
  mapGoProjectFiles,
  mapGoProviders,
  mapGoSessionCatalog,
  mapGoSessionDetail,
  mergeDesktopPrefsFromGo,
  normalizeEffortKey,
  parseGoalCommand,
  resolveEffectiveDefaultModel,
  resolvePreferredEffortForModel,
  resolveProviderPersonaAvatar,
  toDesktopPrefsDTO,
} from "../bridge/mappers";
import { playNotificationSound } from "../component/soundPlayer";
import type {
  AgentSeat,
  ChatMessage,
  ChatAttachment,
  ComposerContextChip,
  InterfaceSettings,
  PermissionMode,
  ProviderSummary,
  RightPaneModule,
  RightPanelTab,
  RuntimePreferences,
  SessionRecord,
  SessionSortMode,
  SettingsPageId,
  WorkspaceFile,
  WorkspaceMode,
} from "../bridge/types";
import { Titlebar } from "../component/Titlebar";
import { Sidebar } from "../component/Sidebar";
import { ChatStream } from "../component/ChatStream";
import { ProEditor } from "../component/ProEditor";
import { RightPanel } from "../component/RightPanel";
import { CommandPalette, SettingsModal } from "../component/Drawers";

function resolveTheme(mode: InterfaceSettings["theme"]): "light" | "dark" {
  if (mode === "light" || mode === "dark") return mode;
  return window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

interface LiveBootCache {
  settings?: InterfaceSettings;
  providers?: ProviderSummary[];
  sessions?: SessionRecord[];
  startupBehavior?: "blank-new" | "restore-last";
  lastActiveSessionId?: string;
  defaultModel?: string;
  defaultEffort?: string;
  defaultPermission?: RuntimePreferences["defaultPermission"];
  modelEfforts?: Record<string, string>;
  disabledModelEfforts?: Record<string, string[]>;
  defaultAgentName?: string;
  defaultAgentAvatar?: string;
  openTabIds?: string[];
  activeSessionId?: string;
}

const LIVE_BOOT_CACHE_KEY = "wittyworkgo:live-boot-cache:v4";
const DISABLED_PROVIDERS_KEY = "wittyworkgo:disabled-providers:v1";

function loadDisabledProviders(): Set<string> {
  try {
    const raw = window.localStorage.getItem(DISABLED_PROVIDERS_KEY);
    if (!raw) return new Set();
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed)
      ? new Set(parsed.filter((x): x is string => typeof x === "string" && x.length > 0))
      : new Set();
  } catch {
    return new Set();
  }
}

function saveDisabledProviders(ids: Set<string>): void {
  try {
    window.localStorage.setItem(DISABLED_PROVIDERS_KEY, JSON.stringify(Array.from(ids)));
  } catch {
    // Ignore localStorage quota errors.
  }
}

function loadLiveBootCache(): LiveBootCache | null {
  try {
    const raw = window.localStorage.getItem(LIVE_BOOT_CACHE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as LiveBootCache;
    return parsed && typeof parsed === "object" ? parsed : null;
  } catch {
    return null;
  }
}

function saveLiveBootCache(snap: LiveBootCache): void {
  try {
    const trimmedSessions = (snap.sessions ?? [])
      .filter((s) => s.id !== "draft-session")
      .slice(0, 20)
      .map((s) => ({
        ...s,
        runState: "idle" as const,
        messages: s.id === snap.activeSessionId ? s.messages.slice(-8) : [],
      }));
    const lastId =
      snap.lastActiveSessionId && snap.lastActiveSessionId !== "draft-session"
        ? snap.lastActiveSessionId
        : snap.activeSessionId && snap.activeSessionId !== "draft-session"
          ? snap.activeSessionId
          : "";
    window.localStorage.setItem(
      LIVE_BOOT_CACHE_KEY,
      JSON.stringify({
        settings: snap.settings,
        providers: snap.providers,
        sessions: trimmedSessions,
        startupBehavior: snap.startupBehavior === "restore-last" ? "restore-last" : "blank-new",
        lastActiveSessionId: lastId,
        defaultModel: snap.defaultModel || "",
        defaultEffort: snap.defaultEffort || "",
        defaultPermission: snap.defaultPermission,
        modelEfforts: snap.modelEfforts,
        disabledModelEfforts: snap.disabledModelEfforts,
        defaultAgentName: snap.defaultAgentName || "",
        defaultAgentAvatar: snap.defaultAgentAvatar || "",
        openTabIds: lastId ? [lastId] : [],
        activeSessionId: lastId,
      }),
    );
  } catch {
    // Ignore localStorage quota errors.
  }
}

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
    const initial = liveBackend ? (initialBootCache?.providers ?? []) : INITIAL_PROVIDERS;
    return initial.map((p) => (disabled.has(p.id) ? { ...p, enabled: false } : p));
  });
  const disabledProvidersRef = useRef<Set<string>>(
    liveBackend ? loadDisabledProviders() : new Set<string>(),
  );
  const [sessions, setSessions] = useState<SessionRecord[]>(() => {
    if (!liveBackend) return INITIAL_SESSIONS;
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
    if (!liveBackend) return INITIAL_SESSIONS.slice(0, 4).map((s) => s.id);
    return initialRestoreTarget ? [initialRestoreTarget] : [];
  });
  const [activeSessionId, setActiveSessionId] = useState<string>(() => {
    if (!liveBackend) return INITIAL_SESSIONS[0].id;
    return initialRestoreTarget || "draft-session";
  });
  const [sessionSort, setSessionSort] = useState<SessionSortMode>("recent");
  const draftManualOverrideRef = useRef<{ model: boolean; effort: boolean; permission: boolean }>({
    model: false,
    effort: false,
    permission: false,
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
  const [windowMaximized, setWindowMaximized] = useState(false);

  const [files, setFiles] = useState<WorkspaceFile[]>(() =>
    liveBackend ? [] : INITIAL_FILES,
  );
  const [activeFilePath, setActiveFilePath] = useState<string>(() =>
    liveBackend ? "" : INITIAL_FILES[0].path,
  );
  const activeFilePathRef = useRef<string>(activeFilePath);
  activeFilePathRef.current = activeFilePath;

  const [baseAgents] = useState<AgentSeat[]>(() =>
    liveBackend ? [CLEAN_MAIN_AGENT] : INITIAL_AGENTS,
  );
  const [focusedAgentId, setFocusedAgentId] = useState<string>("main");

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
  const [rightTab, setRightTab] = useState<RightPanelTab>("team");
  const [sessionRightModules, setSessionRightModules] = useState<Record<string, RightPaneModule[]>>({});
  const [sessionRightActiveTab, setSessionRightActiveTab] = useState<Record<string, string>>({});
  const [closedAutoModules, setClosedAutoModules] = useState<Record<string, string[]>>({});
  const [filePayloads, setFilePayloads] = useState<
    Record<string, { loading?: boolean; error?: string; data?: BinaryFileDTO | null }>
  >({});
  const browserTabSeqRef = useRef<number>(0);
  const [irisActive, setIrisActive] = useState<boolean>(false);
  const [irisPopoverOpen, setIrisPopoverOpen] = useState<boolean>(false);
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
      if (boot?.locale?.entries?.length) {
        const lang = boot.locale.language === "zh-CN" ? "zh-CN" : "en-US";
        hydrateLocaleCatalog(lang, boot.locale.entries);
        setLocaleTick((n) => n + 1);
      }
      setSettingsAlert(null);
    } catch (err) {
      reportSettingsError(err);
    }
  }, [liveBackend, reportSettingsError]);
  // Live Go backend metadata (populated only when running in Wails v3 or --desktop-api mode)
  const [appVersion, setAppVersion] = useState<string>("0.1.0-alpha");
  const [dataLocalDir, setDataLocalDir] = useState<string>("");
  const [aafStatus, setAafStatus] = useState<AafStatusDTO | null>(null);
  const [updateStatus, setUpdateStatus] = useState<UpdateStatusDTO | null>(() => {
    try {
      const mockVer = new URLSearchParams(window.location.search).get("mockUpdate");
      if (mockVer) {
        return {
          available: true,
          currentVersion: "0.1.0-alpha",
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
  const [, setLocaleTick] = useState<number>(0);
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
  const [settingsPage, setSettingsPage] = useState<SettingsPageId>("appearance");
  const [paletteOpen, setPaletteOpen] = useState(false);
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
  const globalCtxMenuRef = useRef<HTMLDivElement>(null);
  const previewTimersRef = useRef<Map<string, { timeout?: number; interval?: number }>>(new Map());
  const userStoppedRef = useRef<Set<string>>(new Set());
  const sessionsRef = useRef<SessionRecord[]>(sessions);
  sessionsRef.current = sessions;

  const handleAttachContextChip = (chip: ComposerContextChip) => {
    setPendingContextChips((prev) => {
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
      setRightTab("chat");
    }
    setFocusComposerTick((n) => n + 1);
  };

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
      if (editable && !editable.disabled && editable.type !== "checkbox" && editable.type !== "radio" && editable.type !== "range") {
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
  const reconcileProvidersAndDraft = (mapped: ProviderSummary[], persistCleanup = true) => {
    const curPrefs = prefsRef.current;
    const hidden = curPrefs.hiddenModels ?? [];
    const firstReal = getFirstReachableModel(mapped, hidden);
    const hasAnyHealthy = Boolean(firstReal);
    const savedDefaultRaw = (curPrefs.defaultModel || "").trim();
    const savedDefault = savedDefaultRaw
      ? canonicalizeModelId(mapped, savedDefaultRaw)
      : "";
    if (savedDefault && savedDefault !== savedDefaultRaw) {
      setPrefs((prev) =>
        prev.defaultModel === savedDefaultRaw
          ? { ...prev, defaultModel: savedDefault }
          : prev,
      );
    }
    let nextSavedDefault = savedDefault;

    const savedGonePermanently =
      Boolean(savedDefault) && !isModelOwnedByConfiguredProvider(mapped, savedDefault);

    if (!savedDefault && firstReal) {
      // Fresh setup with no saved default yet -> bind the first available model.
      nextSavedDefault = firstReal.id;
      const prefEffort = resolvePreferredEffortForModel(
        mapped,
        firstReal.id,
        curPrefs.modelEfforts,
        curPrefs.defaultEffort,
        curPrefs.disabledModelEfforts,
      );
      setPrefs((prev) =>
        prev.defaultModel
          ? prev
          : {
              ...prev,
              defaultModel: firstReal.id,
              defaultEffort: prefEffort,
            },
      );
    } else if (!hasAnyHealthy && savedGonePermanently) {
      // Situation B (all providers signed out / removed): permanently clear stale defaultModel.
      nextSavedDefault = "";
      setPrefs((prev) => {
        if (!prev.defaultModel && !prev.defaultEffort) return prev;
        const next = { ...prev, defaultModel: "", defaultEffort: "" };
        if (persistCleanup && liveBackend) {
          void desktopApi.settings
            .updateRuntimePrefs(toDesktopPrefsDTO(next, irisActiveRef.current))
            .catch(() => {});
        }
        return next;
      });
    }

    // Situation A: keep user's configured defaultModel intact if its provider is broken/unreachable (shows red `!`),
    // EXCEPT if the user manually disabled that provider — move untouched blank draft smoothly to the next healthy model.
    // Situation B: zero healthy providers anywhere -> blank draft shows "No Available Model".
    const savedDefaultAvail = nextSavedDefault
      ? getModelAvailability(mapped, nextSavedDefault, hidden)
      : { available: false, kind: "empty" as const };
    const draftTargetDefault = hasAnyHealthy
      ? nextSavedDefault && savedDefaultAvail.kind !== "disabled"
        ? nextSavedDefault
        : firstReal!.id
      : "";

    setSessions((prev) =>
      prev.map((s) => {
        const isUntouchedDraft = s.id === "draft-session" && s.messages.length === 0;
        if (isUntouchedDraft) {
          let targetModel = draftTargetDefault;
          if (draftManualOverrideRef.current.model && s.model) {
            const canonDraft = canonicalizeModelId(mapped, s.model);
            const draftAvail =
              canonDraft === "Fusion"
                ? { available: true, kind: "ok" as const }
                : getModelAvailability(mapped, canonDraft, hidden);
            if (draftAvail.kind === "disabled") {
              draftManualOverrideRef.current.model = false;
              targetModel = draftTargetDefault;
            } else if (hasAnyHealthy || canonDraft === "Fusion") {
              targetModel = canonDraft;
            } else {
              draftManualOverrideRef.current.model = false;
            }
          }
          const mc =
            targetModel && targetModel !== "Fusion"
              ? findModelConfig(mapped, targetModel)
              : undefined;
          const resolvedEffort = !targetModel
            ? ""
            : targetModel === "Fusion"
              ? s.effort
              : draftManualOverrideRef.current.effort
                ? resolvePreferredEffortForModel(
                    mapped,
                    targetModel,
                    undefined,
                    s.effort,
                    curPrefs.disabledModelEfforts,
                  )
                : resolvePreferredEffortForModel(
                    mapped,
                    targetModel,
                    curPrefs.modelEfforts,
                    curPrefs.defaultEffort,
                    curPrefs.disabledModelEfforts,
                  );
          const resolvedPerm = draftManualOverrideRef.current.permission
            ? s.permissionMode
            : mapDefaultPermissionToMode(curPrefs.defaultPermission);
          const modelLabel = targetModel
            ? formatTelemetryModelName(targetModel, mapped) || mc?.label || targetModel
            : "";
          const nextSub = [modelLabel, s.project].filter(Boolean).join(" · ");
          return {
            ...s,
            model: targetModel,
            effort: resolvedEffort,
            permissionMode: resolvedPerm,
            contextWindowTokens: mc?.contextWindow || s.contextWindowTokens || 128000,
            subtitle: nextSub,
          };
        }

        // Never clobber an existing historical session's model during async provider refresh;
        // upgrade any legacy pre-v17 bare BYOK ID to its canonical wire ID, clamp disabled efforts, and enrich metadata cleanly.
        if (s.model && s.model.trim().length > 0) {
          const canonModel =
            s.model === "Fusion" ? "Fusion" : canonicalizeModelId(mapped, s.model);
          const mc = canonModel === "Fusion" ? undefined : findModelConfig(mapped, canonModel);
          const ctxWin = mc?.contextWindow || s.contextWindowTokens;
          const clampedEffort =
            canonModel === "Fusion"
              ? s.effort
              : resolvePreferredEffortForModel(
                  mapped,
                  canonModel,
                  undefined,
                  s.effort,
                  curPrefs.disabledModelEfforts,
                );
          const nextSub = `${formatTelemetryModelName(canonModel, mapped) || mc?.label || canonModel}${s.project ? ` · ${s.project}` : ""}`;
          return canonModel !== s.model ||
            ctxWin !== s.contextWindowTokens ||
            s.subtitle !== nextSub ||
            clampedEffort !== s.effort
            ? {
                ...s,
                model: canonModel,
                effort: clampedEffort,
                contextWindowTokens: ctxWin,
                subtitle: nextSub,
              }
            : s;
        }
        if (!draftTargetDefault) {
          return s;
        }
        const fallbackCfg = findModelConfig(mapped, draftTargetDefault) ?? firstReal;
        const fallbackEffort = resolvePreferredEffortForModel(
          mapped,
          draftTargetDefault,
          curPrefs.modelEfforts,
          curPrefs.defaultEffort,
          curPrefs.disabledModelEfforts,
        );
        const nextSub = `${formatTelemetryModelName(draftTargetDefault, mapped) || fallbackCfg?.label || draftTargetDefault}${s.project ? ` · ${s.project}` : ""}`;
        return {
          ...s,
          model: draftTargetDefault,
          effort: fallbackEffort,
          contextWindowTokens: fallbackCfg?.contextWindow || 128000,
          subtitle: nextSub,
        };
      }),
    );
  };

  // Refresh providers + model catalog from live Go ProviderService (uses Go disk cache on startup, then reconciles on background probe / force refresh)
  const refreshLiveProviders = async (forceProbe = false) => {
    if (!liveBackend) return;
    try {
      const [provDtos, agy, devin, factory] = await Promise.all([
        forceProbe
          ? desktopApi.provider.refreshProviders()
          : desktopApi.provider.listProviders(),
        desktopApi.provider.acpStatus("antigravity").catch(() => null),
        desktopApi.provider.acpStatus("devin").catch(() => null),
        desktopApi.provider.acpStatus("factory").catch(() => null),
      ]);
      if (Array.isArray(provDtos)) {
        const disabledIds = disabledProvidersRef.current;
        const mapped = mapGoProviders(provDtos, null).map((p) =>
          disabledIds.has(p.id) ? { ...p, enabled: false } : p,
        );
        providersRef.current = mapped;
        setProviders(mapped);
        reconcileProvidersAndDraft(mapped, true);
      }
      if (agy || devin || factory) {
        setPrefs((prev) => ({
          ...prev,
          antigravityMode: agy?.mode === "custom" ? "custom" : "auto",
          antigravityFound: agy?.resolvedPath ?? "",
          antigravityPath: agy?.customPath ?? prev.antigravityPath,
          devinMode: devin?.mode === "custom" ? "custom" : "auto",
          devinFound: devin?.resolvedPath ?? "",
          devinPath: devin?.customPath ?? prev.devinPath,
          factoryMode: factory?.mode === "custom" ? "custom" : "auto",
          factoryFound: factory?.resolvedPath ?? "",
          factoryPath: factory?.customPath ?? prev.factoryPath,
        }));
      }
    } catch {
      // Keep current providers if backend lookup fails transiently.
    }
  };

  // Refresh workspaces, active workspace projects, and confined file trees from live Go WorkspaceService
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
            if (!s.project && projs.length > 0) {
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
          projs.slice(0, 8).map(async (p) => {
            const tree = await desktopApi.workspace.listFiles(p.id, 3).catch(() => []);
            return { proj: p, files: mapGoProjectFiles(p.name, tree) };
          }),
        );
        const mappedFiles = trees.flatMap((t) => t.files);
        loadedFilePathsRef.current.clear();
        setFiles(mappedFiles);
        const desiredPath = preferredFilePath || activeFilePathRef.current;
        const targetFile =
          (desiredPath && mappedFiles.find((f) => f.kind !== "folder" && f.path === desiredPath)) ||
          mappedFiles.find((f) => f.kind !== "folder");
        if (targetFile) {
          setActiveFilePath(targetFile.path);
          activeFilePathRef.current = targetFile.path;
          const ownerProj = projs.find((p) => p.name === targetFile.project) ?? projs[0];
          const relPath = targetFile.path.slice(ownerProj.name.length + 1);
          const contentDto = await desktopApi.workspace
            .readFile(ownerProj.id, relPath)
            .catch(() => null);
          if (contentDto) {
            loadedFilePathsRef.current.add(targetFile.path);
            setFiles((prev) =>
              prev.map((f) =>
                f.path === targetFile.path
                  ? {
                      ...f,
                      content: contentDto.content,
                      originalContent: contentDto.originalContent,
                      hash: contentDto.hash,
                      encoding: contentDto.encoding || "utf-8",
                      hasBom: contentDto.hasBom,
                      readOnly: contentDto.readOnly,
                      isBinary: contentDto.isBinary,
                    }
                  : f,
              ),
            );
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

  // Discover read-only local Skills & MCP servers installed across user clients (#20)
  const refreshLocalExtensions = async (): Promise<number> => {
    if (!liveBackend) return 0;
    try {
      const discovered = await desktopApi.settings.discoverLocalExtensions();
      if (!Array.isArray(discovered)) return 0;
      setPrefs((prev) => {
        const prevMap = new Map(prev.connections.map((c) => [c.id, c]));
        const manual = prev.connections.filter(
          (c) => !c.id.startsWith("local-skill-") && !c.id.startsWith("local-mcp-"),
        );
        const mergedDiscovered = discovered.map((item) => {
          const old = prevMap.get(item.id);
          return {
            ...item,
            enabled: old ? old.enabled : item.enabled,
          };
        });
        return {
          ...prev,
          connections: [...mergedDiscovered, ...manual],
        };
      });
      return discovered.length;
    } catch {
      return 0;
    }
  };

  // Persist lightweight non-sensitive boot cache so subsequent native launches paint sessions & theme in 0ms
  useEffect(() => {
    if (!liveBackend) return;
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
    }, 350);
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
        const lang = (boot.interface.language === "zh-CN" ? "zh-CN" : "en-US") as InterfaceSettings["language"];
        hydrateLocaleCatalog(lang, boot.locale?.entries ?? []);
        setLocaleTick((n) => n + 1);
        setAppVersion(boot.version || "0.1.0-alpha");
        setDataLocalDir(boot.dataLocalDir || "");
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
                    INITIAL_AGENTS[0].pack.avatarUrl,
                    s,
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
          const draft = existingDraft
            ? {
                ...existingDraft,
                project: existingDraft.project || defaultProj?.name || "",
                projectId: existingDraft.projectId || defaultProj?.id,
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

    // Launch Stage 1 (boot + sessions) and Stage 2 (background probes) independently without mutual blocking!
    void loadStage1();
    void refreshLiveProjects();
    void refreshLiveProviders();
    void loadAafBg();
    void loadStorageBg();
    void refreshLocalExtensions();

    const unsubscribe = subscribeBackendEvents({
      onData: (env) => {
        if (prefsRef.current.soundEnabled) {
          if (env.kind === WITTY_KIND.SESSION_TURN_DONE) {
            playNotificationSound("complete", prefsRef.current.soundComplete);
          } else if (env.kind === WITTY_KIND.SYSTEM_ERROR) {
            playNotificationSound("error", prefsRef.current.soundError);
          }
        }
        setSessions((prev) =>
          applyDataWittyFrame(prev, env, INITIAL_AGENTS[0].pack.avatarUrl),
        );
      },
      onInteract: (ev) => {
        if (prefsRef.current.soundEnabled) {
          playNotificationSound("question", prefsRef.current.soundQuestion);
        }
        setSessions((prev) =>
          applyInteractionEvent(prev, ev, INITIAL_AGENTS[0].pack.avatarUrl),
        );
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
      unsubscribe();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [liveBackend]);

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

  // Ensure docked native WebView2 hides immediately whenever the right panel is collapsed or active module is not a Browser tab
  useEffect(() => {
    if (!isNativeWails) return;
    const curRightTab = sessionRightActiveTab[activeSessionId] || rightTab;
    const isBrowserTabActive = curRightTab.startsWith("browser-");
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
  }, [isNativeWails, rightOpen, rightTab, activeSessionId, sessionRightActiveTab]);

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

  // Keyboard shortcuts
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key === ",") {
        e.preventDefault();
        setSettingsOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key === "\\") {
        e.preventDefault();
        setRightOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "n") {
        e.preventDefault();
        openBlankSession();
      } else if (e.key === "Escape") {
        setPaletteOpen(false);
        setSettingsOpen(false);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const updateSettings = (patch: Partial<InterfaceSettings>) => {
    const prev = settingsRef.current;
    const merged: InterfaceSettings = { ...prev, ...patch };
    const next = liveBackend ? merged : saveLocalSettings(merged);
    settingsRef.current = next;
    setSettings(next);
    if (liveBackend) {
      void desktopApi.settings.updateInterface(patch).catch(reportSettingsError);
      if (patch.language && patch.language !== prev.language) {
        void desktopApi.settings
          .localeBundle(patch.language)
          .then((bundle) => {
            hydrateLocaleCatalog(patch.language!, bundle.entries ?? []);
            setLocaleTick((n) => n + 1);
          })
          .catch(() => {});
      }
    }
  };

  const updatePrefs = (patch: Partial<RuntimePreferences>) => {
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

  const activeSession =
    sessions.find((s) => s.id === activeSessionId) ?? sessions[0];
  const activeFile: WorkspaceFile | null =
    files.find((f) => f.path === activeFilePath) ?? files[0] ?? null;

  // Merge customized Default Agent (name + static/GIF avatar #6), live runtime subagents & Fusion roles into Team roster
  // with slot-level deduplication per group and 2-tier AI-tan persona avatar resolution (local AAF pack -> built-in closeup).
  const agents = useMemo<AgentSeat[]>(() => {
    const customName = prefs.defaultAgentName?.trim() || "Iris";
    const customAvatar = prefs.defaultAgentAvatar?.trim() || "./image/iris_closeup.png";
    const installedPacks = aafStatus?.installedPacks;
    const isFusionSession = activeSession.model.trim().toLowerCase() === "fusion";
    const effectiveMainModel = isFusionSession
      ? prefs.fusionMain?.model || activeSession.model
      : activeSession.model;
    const hydratedBase: AgentSeat[] = baseAgents.map((ag) =>
      ag.group === "main"
        ? {
            ...ag,
            name: customName,
            mentionHandle: formatAgentMentionHandle(customName),
            shortCode: customName.slice(0, 2).toUpperCase(),
            status: liveBackend
              ? activeSession.runState === "working"
                ? "running"
                : activeSession.runState === "asking"
                  ? "asking"
                  : activeSession.runState === "error"
                    ? "error"
                    : "active"
              : ag.status,
            model: liveBackend
              ? formatTelemetryModelName(activeSession.model) || activeSession.model || ag.model
              : ag.model,
            tokensUsed: liveBackend
              ? (activeSession.usage.input || 0) +
                (activeSession.usage.output || 0) +
                (activeSession.usage.cacheRead || 0) +
                (activeSession.usage.cacheWrite || 0)
              : ag.tokensUsed,
            pack: {
              ...ag.pack,
              name: customName,
              avatarUrl: customAvatar,
            },
          }
        : {
            ...ag,
            mentionHandle: ag.mentionHandle || formatAgentMentionHandle(ag.name),
          },
    );
    const groupAccentMap = new Map(prefs.fusionGroups.map((g) => [g.groupId, g.accent]));
    const configuredFusionSeats: AgentSeat[] = prefs.fusionRoleBindings
      .map((role) => {
        const resolvedModel =
          role.mode === "pinned"
            ? role.pinnedModel
            : role.tier === "L3"
              ? prefs.fusionLights[0]?.model ?? role.pinnedModel
              : prefs.fusionWorkers[0]?.model ?? role.pinnedModel;
        return { role, resolvedModel: (resolvedModel || "").trim() };
      })
      .filter(({ role, resolvedModel }) => !role.builtin || (isFusionSession && Boolean(resolvedModel)))
      .map(({ role, resolvedModel }) => {
        const accent = groupAccentMap.get(role.groupId) ?? "#6C8EE8";
        const avatarUrl = resolveProviderPersonaAvatar(resolvedModel, effectiveMainModel, installedPacks);
        return {
          id: `fusion-${role.roleId}`,
          group: role.groupId,
          name: role.label,
          mentionHandle: formatAgentMentionHandle(role.label),
          shortCode: role.label.slice(0, 2).toUpperCase(),
          roleLabel: role.description || role.label,
          status: "idle",
          activity: role.description || `${role.tier} · ${role.mode === "pinned" ? resolvedModel : "Pool"}`,
          model: resolvedModel,
          tokensUsed: 0,
          pack: {
            id: `pack-${role.roleId}`,
            name: role.label,
            author: role.builtin ? "Fusion Roster" : "Custom Fusion",
            accent,
            framing: "half-body",
            alphaBackground: true,
            avatarUrl,
            stageUrl: "",
            stageKind: "image",
            motionLabel: "Standby",
          },
        };
      });

    // Pair static Fusion templates with live runtime subagents by group so a group never renders ghost duplicates.
    const templateByGroup = new Map<string, AgentSeat>();
    for (const tpl of configuredFusionSeats) {
      if (!templateByGroup.has(tpl.group)) {
        templateByGroup.set(tpl.group, tpl);
      }
    }
    const rawRuntimeSeats = activeSession.runtimeAgents ?? [];
    const activeRuntimeGroups = new Set<string>();
    const mergedRuntimeSeats: AgentSeat[] = rawRuntimeSeats.map((rt) => {
      activeRuntimeGroups.add(rt.group);
      const tpl = templateByGroup.get(rt.group);
      const seatModel = rt.model || tpl?.model || effectiveMainModel;
      const personaAvatar =
        resolveProviderPersonaAvatar(seatModel, effectiveMainModel, installedPacks) ||
        tpl?.pack.avatarUrl ||
        rt.pack.avatarUrl;
      const displayName = tpl ? tpl.name : rt.name;
      const subTitle =
        tpl && rt.name && rt.name.toLowerCase() !== tpl.name.toLowerCase()
          ? rt.name
          : rt.roleLabel || tpl?.roleLabel || "Sub-Agent";
      return {
        ...rt,
        name: displayName,
        mentionHandle: tpl?.mentionHandle || rt.mentionHandle || formatAgentMentionHandle(displayName),
        shortCode: tpl?.shortCode || rt.shortCode,
        roleLabel: subTitle,
        pack: {
          ...rt.pack,
          name: displayName,
          accent: tpl?.pack.accent ?? rt.pack.accent,
          avatarUrl: personaAvatar,
        },
      };
    });

    const standbyFusionSeats = configuredFusionSeats.filter(
      (tpl) => !activeRuntimeGroups.has(tpl.group),
    );
    const seenIds = new Set<string>();
    const combined: AgentSeat[] = [];
    for (const seat of [...hydratedBase, ...mergedRuntimeSeats, ...standbyFusionSeats]) {
      if (seenIds.has(seat.id)) continue;
      seenIds.add(seat.id);
      combined.push(seat);
    }
    return combined;
  }, [
    baseAgents,
    liveBackend,
    aafStatus?.installedPacks,
    activeSession.runState,
    activeSession.model,
    activeSession.usage.input,
    activeSession.usage.output,
    activeSession.usage.cacheRead,
    activeSession.usage.cacheWrite,
    activeSession.runtimeAgents,
    prefs.defaultAgentName,
    prefs.defaultAgentAvatar,
    prefs.fusionMain?.model,
    prefs.fusionGroups,
    prefs.fusionRoleBindings,
    prefs.fusionWorkers,
    prefs.fusionLights,
  ]);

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
      if (isAlreadyActive && existing && existing.messages.length > 0 && hasActiveInflight) {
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
    const projObj =
      (projectName ? p.projects.find((item) => item.name === projectName) : undefined) ??
      p.projects[0];
    const proj = projectName ?? projObj?.name ?? "";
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

    draftManualOverrideRef.current = { model: false, effort: false, permission: false };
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
          setFilePayloads((prev) => ({ ...prev, [mod.id]: { loading: false, error: "" } }));
          return;
        }
        setFilePayloads((prev) => ({ ...prev, [mod.id]: { loading: false, error: "", data: dto } }));
      } catch (err) {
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

  const handleChangeSessionProject = useCallback(
    (sid: string, projectId: string, projectName: string) => {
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
        void desktopApi.session.delete(sid).catch(() => {});
        liveSessionIdsRef.current.delete(sid);
      }
      setSessions((prev) => prev.filter((s) => s.id !== sid));
      setOpenTabIds((prev) => {
        const next = prev.filter((tid) => tid !== sid && tid !== "draft-session");
        if (activeSessionId === sid) {
          if (next.length > 0) {
            setActiveSessionId(next[0]);
          } else {
            openBlankSession();
          }
        }
        return next;
      });
    },
    [liveBackend, activeSessionId],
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
      fileKind === "word" || fileKind === "sheet" || fileKind === "slides" || fileKind === "pdf" || fileKind === "image";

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
              hash: diskHash,
              encoding: diskEncoding || f.encoding,
            }
          : f,
      ),
    );
  };

  const clearPreviewTimer = (sid: string) => {
    const timers = previewTimersRef.current.get(sid);
    if (!timers) return;
    if (timers.timeout) window.clearTimeout(timers.timeout);
    if (timers.interval) window.clearInterval(timers.interval);
    previewTimersRef.current.delete(sid);
  };

  const handleResolveSpecialCard = (
    msgId: string,
    resolution: "approved" | "denied" | "revised" | "retried",
    optionId?: string,
    customAnswer?: string,
  ) => {
    const sess = activeSession;
    const targetMsg = sess.messages.find((m) => m.id === msgId);
    const card = targetMsg?.specialCard;

    if (resolution === "retried" && card?.kind === "error") {
      const stripAttachments = optionId === "__retry_text_only__";
      const lastUserIdx = (() => {
        for (let i = sess.messages.length - 1; i >= 0; i--) {
          if (sess.messages[i].role === "user") return i;
        }
        return -1;
      })();
      const lastUser = lastUserIdx >= 0 ? sess.messages[lastUserIdx] : undefined;

      if (liveBackend && liveSessionIdsRef.current.has(sess.id)) {
        userStoppedRef.current.delete(sess.id);
        sessionOpenSeqRef.current.set(sess.id, (sessionOpenSeqRef.current.get(sess.id) ?? 0) + 1);
        setSessions((prev) =>
          prev.map((s) => {
            if (s.id !== sess.id) return s;
            const trimmedMsgs: ChatMessage[] = [];
            for (let i = 0; i < s.messages.length; i++) {
              const m = s.messages[i];
              if (i === lastUserIdx && m.role === "user") {
                trimmedMsgs.push({
                  ...m,
                  deliveryState: "sending",
                  attachments: stripAttachments ? undefined : m.attachments,
                });
                continue;
              }
              if (i > lastUserIdx && (m.failed || m.specialCard?.kind === "error" || m.id === msgId)) {
                continue;
              }
              trimmedMsgs.push(m);
            }
            return {
              ...s,
              runState: "working",
              messages: trimmedMsgs,
            };
          }),
        );
        let retryModelId = sess.model;
        let retryEffort = sess.effort;
        if (sess.model === "Fusion") {
          const readiness = evaluateFusionReadiness(
            providersRef.current,
            {
              fusionMain: prefsRef.current.fusionMain,
              fusionWorkers: prefsRef.current.fusionWorkers,
              fusionLights: prefsRef.current.fusionLights,
              hiddenModels: prefsRef.current.hiddenModels,
            },
            settings.language,
          );
          retryModelId = readiness.effectiveMainModel || "";
          retryEffort = readiness.effectiveMainEffort || sess.effort;
        } else {
          retryModelId = canonicalizeModelId(providersRef.current, retryModelId);
        }
        void desktopApi.session
          .retry({
            sid: sess.id,
            stripAttachments,
            modelId: retryModelId || undefined,
            sessionModelId: sess.model === "Fusion" ? "Fusion" : undefined,
            effort: retryEffort,
            permissionMode: sess.permissionMode,
          })
          .catch((err) => {
            const errMsg = err instanceof Error ? err.message : String(err);
            setSessions((prev) =>
              prev.map((s) =>
                s.id === sess.id
                  ? {
                      ...s,
                      runState: "error",
                      messages: [
                        ...s.messages,
                        {
                          id: `retry-err-${Date.now()}`,
                          role: "assistant",
                          authorName: "Iris",
                          modelName: s.model,
                          avatarUrl: agents[0].pack.avatarUrl,
                          timestamp: new Date().toTimeString().slice(0, 5),
                          deliveryState: "failed",
                          failed: true,
                          content: "",
                          specialCard: {
                            kind: "error",
                            code: "ERR_RETRY_FAILED",
                            title: settingsRef.current.language === "zh-CN" ? "重试失败" : "Retry Failed",
                            body: errMsg,
                            hasAttachments: card.hasAttachments,
                            canRetryText: card.canRetryText,
                            pendingTurn: true,
                          },
                        },
                      ],
                    }
                  : s,
              ),
            );
          });
        return;
      }

      setSessions((prev) =>
        prev.map((s) =>
          s.id === sess.id
            ? {
                ...s,
                messages: s.messages.map((m) =>
                  m.id === msgId && m.specialCard
                    ? { ...m, specialCard: { ...m.specialCard, resolved: "retried" } }
                    : m,
                ),
              }
            : s,
        ),
      );
      if (lastUser) {
        handleSendMessage(
          lastUser.content,
          stripAttachments ? undefined : lastUser.attachments,
          lastUser.contextChips,
          sess.id,
        );
      }
      return;
    }

    const callId = card?.callId;
    if (liveBackend && callId && liveSessionIdsRef.current.has(sess.id)) {
      let wireAction = "deny";
      let wireOptionId = optionId ?? "";
      let wireScope: "once" | "session" | "all_projects" | undefined;

      if (card?.kind === "asking") {
        wireAction = resolution === "denied" ? "cancel" : "answer";
      } else if (card?.kind === "permission") {
        if (wireOptionId === "__allow_once__") {
          wireAction = "approve";
          wireOptionId = "";
          wireScope = "once";
        } else if (wireOptionId === "__allow_session__") {
          wireAction = "approve";
          wireOptionId = "";
          wireScope = "session";
        } else if (wireOptionId === "__allow_all_projects__") {
          wireAction = "approve";
          wireOptionId = "";
          wireScope = "all_projects";
        } else if (wireOptionId === "__allow_always__") {
          wireAction = "approve_always";
          wireOptionId = "";
        } else if (wireOptionId === "__deny__") {
          wireAction = "deny";
          wireOptionId = "";
        } else {
          const optMeta = card.options?.find((o) => o.id === wireOptionId);
          const sig = `${optMeta?.hint || ""} ${wireOptionId} ${optMeta?.label || ""}`.toLowerCase();
          if (resolution === "denied" || /reject|deny|cancel/.test(sig)) {
            wireAction = "deny";
          } else if (/always/.test(sig)) {
            wireAction = "approve_always";
          } else {
            wireAction = "approve";
          }
        }
      } else {
        wireAction = resolution === "approved" ? "approve" : "deny";
      }

      void desktopApi.session
        .resolveInteraction({
          sid: sess.id,
          callId,
          action: wireAction,
          optionId: wireOptionId,
          scope: wireScope,
          answers: customAnswer ? { answer: customAnswer } : undefined,
        })
        .catch(() => {});
    }

    setSessions((prev) =>
      prev.map((s) => {
        if (s.id !== sess.id) return s;
        const updatedMsgs = s.messages.map((m) =>
          m.id === msgId && m.specialCard
            ? {
                ...m,
                specialCard: {
                  ...m.specialCard,
                  resolved: resolution,
                  selectedOptionId: optionId ?? m.specialCard.selectedOptionId,
                },
              }
            : m,
        );
        const replyMsg: ChatMessage | null = customAnswer
          ? {
              id: `u-ask-${Date.now()}`,
              role: "user",
              authorName: "Ryuji",
              timestamp: new Date().toTimeString().slice(0, 5),
              content: customAnswer,
            }
          : null;
        const shouldResumeWorking =
          resolution === "approved" ||
          (card?.kind === "permission" && resolution === "denied");
        return {
          ...s,
          runState: shouldResumeWorking ? "working" : s.runState,
          messages: replyMsg ? [...updatedMsgs, replyMsg] : updatedMsgs,
        };
      }),
    );
  };

  const handleStopTurn = (sid: string, markUserStopped = true) => {
    if (markUserStopped) {
      userStoppedRef.current.add(sid);
    }
    clearPreviewTimer(sid);
    if (liveBackend && liveSessionIdsRef.current.has(sid)) {
      void desktopApi.session.cancel(sid).catch(() => {});
    }
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? {
              ...s,
              runState: "idle",
              activeGoal: null,
              messages: s.messages.map((m) => {
                if (m.streaming) {
                  return { ...m, streaming: false, deliveryState: "delivered" as const };
                }
                if (m.role === "user" && m.deliveryState === "sending") {
                  return {
                    ...m,
                    deliveryState: "failed" as const,
                    goalState: m.goalMode ? ("failed" as const) : m.goalState,
                  };
                }
                if (m.role === "user" && m.goalMode && m.goalState === "active") {
                  return { ...m, goalState: "failed" as const };
                }
                return m;
              }),
            }
          : s,
      ),
    );
  };

  const handleQueueMessage = (
    sid: string,
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => {
    const now = new Date().toTimeString().slice(0, 5);
    const item = {
      id: `q-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      text,
      createdAt: now,
      attachments: attachments && attachments.length > 0 ? [...attachments] : undefined,
      contextChips: contextChips && contextChips.length > 0 ? [...contextChips] : undefined,
    };
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid ? { ...s, queuedMessages: [...(s.queuedMessages ?? []), item] } : s,
      ),
    );
  };

  const handleRemoveQueuedMessage = (sid: string, queueId: string) => {
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? { ...s, queuedMessages: (s.queuedMessages ?? []).filter((q) => q.id !== queueId) }
          : s,
      ),
    );
  };

  const handleSteerMessage = (
    sid: string,
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => {
    userStoppedRef.current.delete(sid);
    clearPreviewTimer(sid);
    if (!liveBackend || !liveSessionIdsRef.current.has(sid)) {
      setSessions((prev) =>
        prev.map((s) =>
          s.id === sid
            ? {
                ...s,
                runState: "idle",
                messages: s.messages.map((m) =>
                  m.streaming ? { ...m, streaming: false, deliveryState: "delivered" as const } : m,
                ),
              }
            : s,
        ),
      );
      handleSendMessage(text, attachments, contextChips, sid);
      return;
    }

    const target = sessionsRef.current.find((s) => s.id === sid) ?? activeSession;
    let dispatchModelId = target.model;
    let dispatchEffort = target.effort;
    if (target.model === "Fusion") {
      const readiness = evaluateFusionReadiness(
        providersRef.current,
        {
          fusionMain: prefsRef.current.fusionMain,
          fusionWorkers: prefsRef.current.fusionWorkers,
          fusionLights: prefsRef.current.fusionLights,
          hiddenModels: prefsRef.current.hiddenModels,
        },
        settings.language,
      );
      if (!readiness.ready || !readiness.effectiveMainModel) {
        return;
      }
      dispatchModelId = readiness.effectiveMainModel;
      dispatchEffort = readiness.effectiveMainEffort || target.effort;
    } else {
      const avail = getModelAvailability(
        providersRef.current,
        target.model,
        prefsRef.current.hiddenModels,
        settings.language,
      );
      if (!avail.available) {
        return;
      }
      dispatchModelId = canonicalizeModelId(providersRef.current, dispatchModelId);
    }

    const cleanChips = contextChips && contextChips.length > 0 ? contextChips : undefined;
    const contextHeader = cleanChips
      ? cleanChips
          .map((c) => {
            const range =
              c.startLine <= 0
                ? ""
                : c.startLine === c.endLine
                  ? `#L${c.startLine}`
                  : `#L${c.startLine}-L${c.endLine}`;
            return c.snippet
              ? `[${c.kind === "ask" ? "Ask" : "Ref"} ${c.filePath}${range}]\n\`\`\`${c.lang}\n${c.snippet}\n\`\`\``
              : `[${c.kind === "ask" ? "Ask" : "Ref"} ${c.filePath}${range}]`;
          })
          .join("\n\n")
      : "";
    const wireText = contextHeader ? `${contextHeader}\n\n${text}` : text;
    const now = new Date().toTimeString().slice(0, 5);
    const goalParsed = parseGoalCommand(text);
    const displayUserText = goalParsed.isGoal ? goalParsed.goalText || text : text;
    const nextGoalPatch =
      goalParsed.isGoal && goalParsed.goalText
        ? { activeGoal: { text: goalParsed.goalText, updatedAt: now } }
        : {};
    const userMsgId = `u-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
    const userMsg: ChatMessage = {
      id: userMsgId,
      role: "user",
      authorName: "Ryuji",
      timestamp: now,
      deliveryState: "sending",
      steeringPending: true,
      backendConfirmed: false,
      goalMode: goalParsed.isGoal || undefined,
      goalState: goalParsed.isGoal ? "active" : undefined,
      content: displayUserText,
      attachments,
      contextChips: cleanChips,
    };

    const proj =
      (target.projectId
        ? prefsRef.current.projects.find((p) => p.id === target.projectId)
        : undefined) ??
      prefsRef.current.projects.find((p) => p.name === target.project) ??
      prefsRef.current.projects[0];

    sessionOpenSeqRef.current.set(sid, (sessionOpenSeqRef.current.get(sid) ?? 0) + 1);
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? {
              ...s,
              ...nextGoalPatch,
              updatedAgo: "now",
              messages: [...s.messages, userMsg],
            }
          : s,
      ),
    );

    const wireAttachments =
      attachments && attachments.length > 0
        ? attachments.map((a) => ({
            name: a.name,
            mimeType: a.mimeType,
            sizeLabel: a.sizeLabel,
            dataUrl: a.dataUrl,
            frames: a.frames,
            textContent: a.textContent,
          }))
        : undefined;

    void desktopApi.session
      .steer({
        sid,
        text: wireText,
        clientMessageId: userMsgId,
        attachments: wireAttachments,
        workingDir: proj?.path ?? "",
        modelId: dispatchModelId,
        sessionModelId: target.model === "Fusion" ? "Fusion" : undefined,
        effort: dispatchEffort.toLowerCase(),
        permissionMode: target.permissionMode,
        maxImageSide: prefs.maxImageSide ?? 2048,
      })
      .then((ack) => {
        if (!ack?.accepted) {
          throw new Error("Backend did not confirm steer delivery.");
        }
      })
      .catch((err) => {
        const msgText = err instanceof Error ? err.message : String(err);
        setSessions((prev) =>
          prev.map((s) =>
            s.id === sid
              ? {
                  ...s,
                  runState: "error",
                  messages: [
                    ...s.messages.map((m) =>
                      m.id === userMsgId
                        ? { ...m, deliveryState: "failed" as const, steeringPending: false }
                        : m,
                    ),
                    {
                      id: `err-steer-${Date.now()}`,
                      role: "assistant",
                      authorName: "Iris",
                      modelName: s.model,
                      avatarUrl: agents[0].pack.avatarUrl,
                      timestamp: new Date().toTimeString().slice(0, 5),
                      deliveryState: "failed",
                      failed: true,
                      content: "",
                      specialCard: {
                        kind: "error",
                        code: "ERR_STEER_FAILED",
                        title: settingsRef.current.language === "zh-CN" ? "引导发送失败" : "Could Not Steer Turn",
                        body: msgText,
                      },
                    },
                  ],
                }
              : s,
          ),
        );
      });
  };

  const handleSendQueuedNow = (sid: string, queueId: string) => {
    const targetSess = sessionsRef.current.find((s) => s.id === sid);
    const item = targetSess?.queuedMessages?.find((q) => q.id === queueId);
    if (!item) return;
    handleRemoveQueuedMessage(sid, queueId);
    handleSteerMessage(sid, item.text, item.attachments, item.contextChips);
  };

  const handleSendMessage = (
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
    targetSessionId?: string,
  ) => {
    const targetSess =
      (targetSessionId ? sessionsRef.current.find((s) => s.id === targetSessionId) : undefined) ??
      activeSession;
    userStoppedRef.current.delete(targetSess.id);
    clearPreviewTimer(targetSess.id);

    const cleanChips = contextChips && contextChips.length > 0 ? contextChips : undefined;
    const contextHeader = cleanChips
      ? cleanChips
          .map((c) => {
            const range =
              c.startLine <= 0
                ? ""
                : c.startLine === c.endLine
                  ? `#L${c.startLine}`
                  : `#L${c.startLine}-L${c.endLine}`;
            return c.snippet
              ? `[${c.kind === "ask" ? "Ask" : "Ref"} ${c.filePath}${range}]\n\`\`\`${c.lang}\n${c.snippet}\n\`\`\``
              : `[${c.kind === "ask" ? "Ask" : "Ref"} ${c.filePath}${range}]`;
          })
          .join("\n\n")
      : "";
    const wireText = contextHeader ? `${contextHeader}\n\n${text}` : text;

    const now = new Date().toTimeString().slice(0, 5);
    const promptTokEst = Math.max(
      24,
      Math.round(wireText.length * 0.45) + (attachments?.length ?? 0) * 180,
    );
    const goalParsed = parseGoalCommand(text);
    const displayUserText = goalParsed.isGoal ? goalParsed.goalText || text : text;
    const nextGoalPatch =
      goalParsed.isGoal && goalParsed.goalText
        ? { activeGoal: { text: goalParsed.goalText, updatedAt: now } }
        : {};

    const userMsgId = `u-${Date.now()}`;
    const userMsg: ChatMessage = {
      id: userMsgId,
      role: "user",
      authorName: "Ryuji",
      timestamp: now,
      deliveryState: liveBackend ? "sending" : "delivered",
      backendConfirmed: !liveBackend,
      goalMode: goalParsed.isGoal || undefined,
      goalState: goalParsed.isGoal ? "active" : undefined,
      content: displayUserText,
      attachments,
      contextChips: cleanChips,
    };

    // Live Go backend path: enforce availability / Fusion same-tier failover guard BEFORE dispatching any turn.
    if (liveBackend) {
      const target = targetSess;
      let dispatchModelId = target.model;
      let dispatchEffort = target.effort;
      if (target.model === "Fusion") {
        const readiness = evaluateFusionReadiness(
          providersRef.current,
          {
            fusionMain: prefsRef.current.fusionMain,
            fusionWorkers: prefsRef.current.fusionWorkers,
            fusionLights: prefsRef.current.fusionLights,
            hiddenModels: prefsRef.current.hiddenModels,
          },
          settings.language,
        );
        if (!readiness.ready || !readiness.effectiveMainModel) {
          return;
        }
        dispatchModelId = readiness.effectiveMainModel;
        dispatchEffort = readiness.effectiveMainEffort || target.effort;
      } else {
        const avail = getModelAvailability(
          providersRef.current,
          target.model,
          prefsRef.current.hiddenModels,
          settings.language,
        );
        if (!avail.available) {
          return;
        }
        // Always upgrade any legacy unprefixed BYOK model ID (e.g. bare "gemini-4-hydrogen")
        // to its canonical backend-prefixed wire ID ("api:<providerId>:<customID>") before Go Switcher routing.
        dispatchModelId = canonicalizeModelId(providersRef.current, dispatchModelId);
      }
      const proj =
        (target.projectId
          ? prefsRef.current.projects.find((p) => p.id === target.projectId)
          : undefined) ??
        prefsRef.current.projects.find((p) => p.name === target.project) ??
        prefsRef.current.projects[0];
      const runLiveSend = async () => {
        let sid = target.id;
        if (!liveSessionIdsRef.current.has(sid)) {
          const isPlaceholder =
            !target.title.trim() ||
            /^(new session|new conversation|untitled session|untitled|新对话|新建会话)$/i.test(
              target.title.trim(),
            );
          const detail = await desktopApi.session.create({
            title: isPlaceholder ? "" : target.title,
            workspaceId: activeWorkspaceIdRef.current || "",
            projectId: proj?.id ?? "",
            modelId: target.model === "Fusion" ? "Fusion" : dispatchModelId,
            effort: dispatchEffort.toLowerCase(),
            permissionMode: target.permissionMode,
          });
          sid = detail.catalog.id;
          liveSessionIdsRef.current.add(sid);
          setSessions((prev) =>
            prev.map((s) =>
              s.id === target.id
                ? {
                    ...s,
                    id: sid,
                    project: proj?.name || s.project,
                    projectId: proj?.id || s.projectId,
                    title: detail.catalog.title?.trim() || s.title,
                  }
                : s,
            ),
          );
          setOpenTabIds((prev) => {
            const cleaned = prev.filter((tid) => tid !== target.id && tid !== "draft-session");
            return cleaned.includes(sid) ? cleaned : [...cleaned, sid];
          });
          // Carry over any right-panel browser/file modules opened while drafting this conversation
          if (target.id === "draft-session") {
            setSessionRightModules((prev) => {
              const draftMods = prev["draft-session"];
              if (!draftMods || draftMods.length === 0) return prev;
              const next = { ...prev, [sid]: draftMods };
              delete next["draft-session"];
              return next;
            });
            setSessionRightActiveTab((prev) => {
              const draftTab = prev["draft-session"];
              if (!draftTab) return prev;
              const next = { ...prev, [sid]: draftTab };
              delete next["draft-session"];
              return next;
            });
          }
          setActiveSessionId(sid);
          rememberLastSession(sid);
        }
        // Invalidate any older in-flight Session.Open RPC so it can never overwrite this new user turn.
        sessionOpenSeqRef.current.set(sid, (sessionOpenSeqRef.current.get(sid) ?? 0) + 1);
        // Append user message as "sending" first — DO NOT show Working until Go backend confirms delivery!
        setSessions((prev) =>
          prev.map((s) =>
            s.id === sid
              ? {
                  ...s,
                  ...nextGoalPatch,
                  updatedAgo: "now",
                  messages: [...s.messages, userMsg],
                }
              : s,
          ),
        );
        try {
          const wireAttachments =
            attachments && attachments.length > 0
              ? attachments.map((a) => ({
                  name: a.name,
                  mimeType: a.mimeType,
                  sizeLabel: a.sizeLabel,
                  dataUrl: a.dataUrl,
                  frames: a.frames,
                  textContent: a.textContent,
                }))
              : undefined;
          const ack = await desktopApi.session.send({
            sid,
            text: wireText,
            clientMessageId: userMsgId,
            attachments: wireAttachments,
            workingDir: proj?.path ?? "",
            modelId: dispatchModelId,
            sessionModelId: target.model === "Fusion" ? "Fusion" : undefined,
            effort: dispatchEffort.toLowerCase(),
            permissionMode: target.permissionMode,
            maxImageSide: prefs.maxImageSide ?? 2048,
          });
          if (!ack?.accepted) {
            throw new Error("Backend did not confirm delivery of this turn.");
          }
          // Wait for remote provider DataStarted (MODEL_STARTED) frame before marking delivered & entering Working.
        } catch (err) {
          const msgText = err instanceof Error ? err.message : String(err);
          setSessions((prev) =>
            prev.map((s) =>
              s.id === sid
                ? {
                    ...s,
                    runState: "error",
                    activeGoal: null,
                    messages: [
                      ...s.messages.map((m) =>
                        m.id === userMsgId
                          ? {
                              ...m,
                              deliveryState: "failed" as const,
                              goalState: m.goalMode ? ("failed" as const) : m.goalState,
                            }
                          : m,
                      ),
                      {
                        id: `err-send-${Date.now()}`,
                        role: "assistant",
                        authorName: "Iris",
                        modelName: s.model,
                        avatarUrl: agents[0].pack.avatarUrl,
                        timestamp: new Date().toTimeString().slice(0, 5),
                        deliveryState: "failed",
                        failed: true,
                        content: "",
                        specialCard: {
                          kind: "error",
                          code: "ERR_SEND_FAILED",
                          title: "Could Not Send Turn",
                          body: msgText,
                        },
                      },
                    ],
                  }
                : s,
            ),
          );
        }
      };
      void runLiveSend();
      return;
    }

    const sid = targetSess.id;
    const replyId = `a-${Date.now() + 1}`;
    const fullReply =
      settings.workspaceMode === "pro" && activeFile
        ? `Checked \`${activeFile.path}\` in PRO context. Boundary invariants look clean; click **Diff** to inspect live edits or **Format** before saving.`
        : `Acknowledged in **${targetSess.model}** (\`${targetSess.effort}\` effort). Delegated verification from **Iris · Main** down the conducting light bars to **Go Coder** & **QA Runner**.`;

    const startWallMs = Date.now();
    const assistantMsg: ChatMessage = {
      id: replyId,
      role: "assistant",
      authorName: "Iris",
      modelName: targetSess.model,
      avatarUrl: agents[0].pack.avatarUrl,
      timestamp: now,
      deliveryState: "sending",
      backendConfirmed: true,
      thoughtStartedAt: startWallMs,
      thoughtTrace: [
        `Loaded context window (${targetSess.contextUsedTokens.toLocaleString()} / ${targetSess.contextWindowTokens.toLocaleString()} tokens)`,
        `Checked active workspace file ${activeFile?.path || "(none)"}`,
      ],
      content: "",
      tokens: 0,
      tps: 0,
      streaming: true,
    };

    const startTime = performance.now();
    const baseUsed = targetSess.contextUsedTokens + promptTokEst;

    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? {
              ...s,
              ...nextGoalPatch,
              runState: "working",
              updatedAgo: "now",
              contextUsedTokens: baseUsed,
              contextPercent: Math.min(100, Math.max(1, Math.round((baseUsed / s.contextWindowTokens) * 100))),
              messages: [...s.messages, userMsg, assistantMsg],
            }
          : s,
      ),
    );

    let cursor = 0;
    const handleObj: { timeout?: number; interval?: number } = {};
    previewTimersRef.current.set(sid, handleObj);

    handleObj.timeout = window.setTimeout(() => {
      if (previewTimersRef.current.get(sid) !== handleObj) return;
      const thinkDoneMs = Math.max(250, Date.now() - startWallMs);
      handleObj.interval = window.setInterval(() => {
        if (previewTimersRef.current.get(sid) !== handleObj) {
          if (handleObj.interval) window.clearInterval(handleObj.interval);
          return;
        }
        cursor += 6;
        const done = cursor >= fullReply.length;
        const slice = fullReply.slice(0, cursor);
        const outTokens = Math.max(8, Math.round(slice.length * 0.65));
        const elapsedSec = Math.max(0.08, (performance.now() - startTime) / 1000);
        const liveTps = Number((outTokens / elapsedSec).toFixed(1));
        const totalUsed = baseUsed + outTokens;
        const doneClock = new Date().toTimeString().slice(0, 5);

        setSessions((prev) =>
          prev.map((s) =>
            s.id === sid
              ? {
                  ...s,
                  runState: done ? "done" : "working",
                  activeGoal: done ? null : s.activeGoal,
                  contextUsedTokens: totalUsed,
                  contextPercent: Math.min(100, Math.max(1, Math.round((totalUsed / s.contextWindowTokens) * 100))),
                  lastTps: liveTps,
                  usage: done
                    ? (() => {
                        const mockUsageModel =
                          s.model === "Fusion"
                            ? prefsRef.current.fusionMain?.model || "Gemini 4"
                            : s.model;
                        return {
                          ...s.usage,
                          input: s.usage.input + promptTokEst,
                          output: s.usage.output + outTokens,
                          byModel: {
                            ...s.usage.byModel,
                            [mockUsageModel]:
                              (s.usage.byModel[mockUsageModel] ?? 0) + promptTokEst + outTokens,
                          },
                          modelDetails: {
                            ...s.usage.modelDetails,
                            [mockUsageModel]: {
                              input: (s.usage.modelDetails[mockUsageModel]?.input ?? 0) + promptTokEst,
                              output: (s.usage.modelDetails[mockUsageModel]?.output ?? 0) + outTokens,
                              cacheWrite: s.usage.modelDetails[mockUsageModel]?.cacheWrite ?? null,
                              cacheRead: s.usage.modelDetails[mockUsageModel]?.cacheRead ?? 0,
                            },
                          },
                        };
                      })()
                    : s.usage,
                  speed: {
                    tokensPerSecond: liveTps,
                    outputTokens: outTokens,
                    modelSeconds: Number(elapsedSec.toFixed(1)),
                    firstTokenSeconds: Number((thinkDoneMs / 1000).toFixed(2)),
                    generationTokensPerSecond: Number((outTokens / Math.max(0.05, elapsedSec - 0.1)).toFixed(1)),
                  },
                  messages: s.messages.map((m) =>
                    m.id === replyId
                      ? {
                          ...m,
                          content: slice,
                          timestamp: done ? doneClock : m.timestamp,
                          deliveryState: done ? "delivered" : "sending",
                          thoughtDurationMs: m.thoughtDurationMs ?? thinkDoneMs,
                          tokens: outTokens,
                          tps: liveTps,
                          streaming: !done,
                        }
                      : done && m.id === userMsgId && m.goalMode
                        ? { ...m, goalState: "completed" }
                        : m,
                  ),
                }
              : s,
          ),
        );
        if (done) {
          clearPreviewTimer(sid);
        }
      }, 32);
    }, 650);
  };

  // Auto-dispatch next queued follow-up message when a turn completes naturally (never fires after explicit Stop)
  useEffect(() => {
    for (const s of sessions) {
      if (
        s.runState === "done" &&
        (s.queuedMessages?.length ?? 0) > 0 &&
        !userStoppedRef.current.has(s.id)
      ) {
        const nextItem = s.queuedMessages![0];
        setSessions((prev) =>
          prev.map((item) =>
            item.id === s.id
              ? { ...item, queuedMessages: (item.queuedMessages ?? []).slice(1) }
              : item,
          ),
        );
        window.setTimeout(() => {
          handleSendMessage(nextItem.text, nextItem.attachments, nextItem.contextChips, s.id);
        }, 60);
        break;
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessions]);

  const handleApproveDiff = (diffId: string) => {
    setSessions((prev) =>
      prev.map((s) => ({
        ...s,
        messages: s.messages.map((m) =>
          m.diff && m.diff.id === diffId
            ? { ...m, diff: { ...m.diff, approved: !m.diff.approved } }
            : m,
        ),
      })),
    );
  };

  const handleUpdateFileContent = (path: string, content: string) => {
    setFiles((prev) => prev.map((f) => (f.path === path ? { ...f, content } : f)));
  };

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
                maxImageSide={prefs.maxImageSide ?? 2048}
                maxAttachmentMB={prefs.maxAttachmentMB ?? 20}
                liveBackend={liveBackend}
                composerSeed={composerSeed}
                onClearComposerSeed={() => setComposerSeed("")}
                pendingContextChips={pendingContextChips}
                onRemoveContextChip={(id) =>
                  setPendingContextChips((prev) => prev.filter((c) => c.id !== id))
                }
                onClearContextChips={() => setPendingContextChips([])}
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
                onSendMessage={handleSendMessage}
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
                onChangePermission={(permissionMode) => {
                  const sid = activeSession.id;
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
                }}
                onChangeProject={(projectId, projectName) =>
                  handleChangeSessionProject(activeSession.id, projectId, projectName)
                }
                onBranchFromTurn={(turnSeq) => void handleForkSession(activeSession.id, turnSeq)}
              />
            </div>
          ) : (
            <ProEditor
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
                composerSeed={composerSeed}
                onClearComposerSeed={() => setComposerSeed("")}
                pendingContextChips={pendingContextChips}
                onRemoveContextChip={(id) =>
                  setPendingContextChips((prev) => prev.filter((c) => c.id !== id))
                }
                onClearContextChips={() => setPendingContextChips([])}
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
                onSubmitMarkdownComments={(_filePath, formattedPrompt) => {
                  handleSendMessage(formattedPrompt);
                }}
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
                onSendMessage={handleSendMessage}
                onApproveDiff={handleApproveDiff}
                onResolveSpecialCard={handleResolveSpecialCard}
                onChangeModel={handleChangeSessionModel}
                onChangeEffort={handleChangeSessionEffort}
                onChangePermission={(permissionMode) => {
                  const sid = activeSession.id;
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
                }}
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
              title="Open Right Panel (Ctrl+\\)"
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

      {/* Unified 12-Page Settings Modal & Command Palette */}
      <SettingsModal
        open={settingsOpen}
        initialPage={settingsPage}
        resolvedTheme={resolvedTheme}
        settings={settings}
        prefs={prefs}
        providers={providers}
        appVersion={appVersion}
        dataLocalDir={dataLocalDir}
        updateStatus={updateStatus}
        isNativeWails={isNativeWails}
        liveBackend={liveBackend}
        onClose={() => setSettingsOpen(false)}
        onChangeInterface={updateSettings}
        onResetInterface={() => {
          if (liveBackend) {
            void desktopApi.settings
              .resetInterface()
              .then((dto) => setSettings(hydrateInterfaceFromGo(dto)))
              .catch(() => setSettings(DEFAULT_SETTINGS));
            return;
          }
          setSettings(saveLocalSettings(DEFAULT_SETTINGS));
        }}
        onChangePrefs={updatePrefs}
        onToggleProvider={(id) =>
          setProviders((prev) => {
            const target = prev.find((p) => p.id === id);
            const nextEnabled = target ? !target.enabled : true;
            if (nextEnabled) {
              disabledProvidersRef.current.delete(id);
            } else {
              disabledProvidersRef.current.add(id);
            }
            if (liveBackend) {
              saveDisabledProviders(disabledProvidersRef.current);
              if (id.startsWith("acp-")) {
                const profileId = id.slice(4);
                const mode =
                  profileId === "antigravity"
                    ? prefsRef.current.antigravityMode
                    : profileId === "devin"
                      ? prefsRef.current.devinMode
                      : prefsRef.current.factoryMode;
                const customPath =
                  profileId === "antigravity"
                    ? prefsRef.current.antigravityPath
                    : profileId === "devin"
                      ? prefsRef.current.devinPath
                      : prefsRef.current.factoryPath;
                void desktopApi.provider
                  .setAcpConfig({
                    profileId,
                    mode,
                    customPath,
                    enabled: nextEnabled,
                  })
                  .catch(() => {});
              }
            }
            const next = prev.map((p) => (p.id === id ? { ...p, enabled: nextEnabled } : p));
            providersRef.current = next;
            queueMicrotask(() => reconcileProvidersAndDraft(next, false));
            return next;
          })
        }
        onRefreshProviders={liveBackend ? () => refreshLiveProviders(true) : undefined}
        onToggleOAuth={async (id) => {
          if (liveBackend) {
            const target = providers.find((p) => p.id === id);
            const backend = id.includes("grok") ? "grok" : "gpt";
            if (target?.signedIn || target?.status === "connected") {
              await desktopApi.provider.signOutOAuth(backend).catch(() => {});
              await refreshLiveProviders();
              return null;
            }
            const challenge = await desktopApi.provider.startOAuthSignIn(backend);
            // In native Wails, Go's winDel.OpenURL already opened the browser once; only open from frontend in dev-api mode (#1)
            if (challenge?.authUrl && !isNativeWails) {
              void desktopApi.window.openExternalURL(challenge.authUrl).catch(() => {});
            }
            await refreshLiveProviders();
            return challenge ?? null;
          }
          setProviders((prev) =>
            prev.map((p) => {
              if (p.id !== id) return p;
              const nextConnected = p.status !== "connected";
              return {
                ...p,
                status: nextConnected ? "connected" : "ready",
                signedInAccount: nextConnected ? "ryuji@wittyloong.com" : undefined,
                detail: nextConnected
                  ? "Signed in · ryuji@wittyloong.com · OAuth active"
                  : "Not signed in — click OAuth Sign In to connect",
              };
            }),
          );
          return null;
        }}
        onAddByokProvider={async (created, raw) => {
          if (liveBackend) {
            await desktopApi.provider.saveByokProvider({
              id: raw?.isEdit ? created.id : undefined,
              name: created.name,
              apiProtocol: created.apiProtocol || "openai-responses",
              baseUrl: created.baseUrl || "",
              keyMode: created.keyMode || "env",
              envVar: created.keyHint || "",
              plaintextKey: raw?.plaintextKey || "",
              models: created.models.map((m) => ({
                id: m.id,
                nativeId: m.nativeId || m.id,
                label: m.label || m.id,
                contextWindow: m.contextWindow || 128000,
                maxOutput: m.maxOutput || 16384,
                efforts: Array.isArray(m.efforts) ? m.efforts : [],
                availableEfforts: Array.isArray(m.availableEfforts) ? m.availableEfforts : undefined,
                defaultReasoning: m.defaultReasoning || "",
                supportsImages: Boolean(m.supportsImages),
              })),
            });
            await refreshLiveProviders();
            return;
          }
          setProviders((prev) =>
            raw?.isEdit
              ? prev.map((p) => (p.id === created.id ? created : p))
              : [...prev, created],
          );
        }}
        onDeleteByokProvider={
          liveBackend
            ? async (id) => {
                await desktopApi.provider.deleteByokProvider(id);
                await refreshLiveProviders();
              }
            : undefined
        }
        onDiscoverModels={
          liveBackend
            ? async (req) => {
                const discovered = await desktopApi.provider.discoverModels(req);
                if (!discovered || discovered.length === 0) return [];
                return discovered.map((m) => {
                  const efforts = Array.isArray(m.efforts)
                    ? m.efforts.map((e) => normalizeEffortKey(e)).filter(Boolean)
                    : [];
                  const avail = Array.isArray(m.availableEfforts)
                    ? m.availableEfforts.map((e) => normalizeEffortKey(e)).filter(Boolean)
                    : efforts;
                  const def = normalizeEffortKey(m.defaultReasoning);
                  return {
                    id: m.id,
                    nativeId: m.nativeId || m.id,
                    label: m.label || m.id,
                    contextWindow: m.contextWindow || 128000,
                    maxOutput: m.maxOutput || 16384,
                    efforts,
                    availableEfforts: avail,
                    defaultReasoning: def,
                    supportsImages: m.supportsImages,
                  };
                });
              }
            : undefined
        }
        onImportWallpaperNative={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickFile({
                  title: "Choose Custom Wallpaper",
                  filters: [
                    {
                      displayName: "Images (*.png, *.jpg, *.jpeg, *.webp, *.gif)",
                      pattern: "*.png;*.jpg;*.jpeg;*.webp;*.gif",
                    },
                  ],
                });
                if (!picked || picked.cancelled || !picked.path) return null;
                const wp = await desktopApi.settings.importWallpaper(picked.path);
                const resolvedUrl = resolveAssetUrl(wp.url);
                setSettings((prev) => ({ ...prev, backgroundImage: resolvedUrl }));
                return resolvedUrl;
              }
            : undefined
        }
        onImportAvatarNative={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickFile({
                  title: "Choose Default Agent Avatar",
                  filters: [
                    {
                      displayName: "Images & GIF (*.png, *.jpg, *.jpeg, *.webp, *.gif)",
                      pattern: "*.png;*.jpg;*.jpeg;*.webp;*.gif",
                    },
                  ],
                });
                if (!picked || picked.cancelled || !picked.path) return null;
                const av = await desktopApi.settings.importAvatar(picked.path);
                const resolvedUrl = resolveAssetUrl(av.url);
                setPrefs((prev) => ({ ...prev, defaultAgentAvatar: resolvedUrl }));
                return resolvedUrl;
              }
            : undefined
        }
        onCheckForUpdates={async () => {
          if (liveBackend) {
            const res = await desktopApi.settings.checkForUpdates();
            setUpdateStatus((prev) => (prev?.available && !res.available ? prev : res));
            return res;
          }
          const fallback: UpdateStatusDTO = {
            available: Boolean(updateStatus?.available),
            currentVersion: appVersion,
            latestVersion: updateStatus?.latestVersion || appVersion,
            releaseUrl: "https://github.com/WittyRyuji/WittyWorkGo/releases",
            checkedAt: Math.floor(Date.now() / 1000),
          };
          setUpdateStatus(fallback);
          return fallback;
        }}
        onClearWallpaper={async () => {
          if (liveBackend) {
            const dto = await desktopApi.settings.clearWallpaper().catch(() => null);
            if (dto) {
              setSettings(hydrateInterfaceFromGo(dto));
              return;
            }
          }
          updateSettings({ backgroundImage: "" });
        }}
        onPickProjectDirectory={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickDirectory("Select Project Folder");
                if (!picked || picked.cancelled || !picked.path) return null;
                return picked.path;
              }
            : undefined
        }
        onPickFfmpegFile={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickFile({
                  title:
                    settings.language === "zh-CN"
                      ? "选择本地 FFmpeg 可执行文件"
                      : "Select Local FFmpeg Executable",
                  filters: [
                    {
                      displayName: "FFmpeg Executable (ffmpeg.exe; *.exe)",
                      pattern: "ffmpeg.exe;*.exe",
                    },
                  ],
                });
                if (!picked || picked.cancelled || !picked.path) return null;
                return picked.path;
              }
            : undefined
        }
        onAddProjectPath={async (localPath, fallbackName) => {
          if (liveBackend) {
            await desktopApi.workspace.addProjectToWorkspace({
              workspaceId: activeWorkspaceIdRef.current,
              localPath,
              createIfMissing: false,
            });
            await refreshLiveProjects(activeWorkspaceIdRef.current);
            return;
          }
          const name = fallbackName || localPath.split(/[\\/]/).filter(Boolean).pop() || "Project";
          updatePrefs({
            projects: [
              ...prefs.projects,
              { id: `proj-${Date.now()}`, name, path: localPath, branch: "main" },
            ],
          });
        }}
        onRemoveProject={async (projectId) => {
          if (liveBackend) {
            await desktopApi.workspace.removeProjectFromWorkspace(
              activeWorkspaceIdRef.current,
              projectId,
            );
            await refreshLiveProjects(activeWorkspaceIdRef.current);
            return;
          }
          updatePrefs({ projects: prefs.projects.filter((p) => p.id !== projectId) });
        }}
        onUpdateAafConfig={async (mode, customPath) => {
          if (!liveBackend) return null;
          const st = await desktopApi.aaf.setConfig(mode, customPath);
          setAafStatus(st);
          setPrefs((prev) => ({
            ...prev,
            aafMode: st.mode === "custom" ? "custom" : "auto",
            aafFound: st.resolvedPath || "",
            aafPath: st.customPath || "",
          }));
          return {
            found: st.serviceState === "online",
            resolvedPath: st.resolvedPath,
            detail: st.activePack?.name || st.errorText || st.serviceState,
          };
        }}
        onUpdateAcpConfig={async (profileId, mode, customPath) => {
          if (!liveBackend) return null;
          const existingProv = providers.find((p) => p.id === `acp-${profileId}`);
          const keepEnabled = existingProv ? (existingProv.status === "connected" ? existingProv.enabled : true) : true;
          const st = await desktopApi.provider.setAcpConfig({
            profileId,
            mode,
            customPath,
            enabled: keepEnabled,
          });
          await refreshLiveProviders();
          return {
            found: st.found,
            resolvedPath: st.resolvedPath,
            detail: st.found ? undefined : "Not found in PATH or default install paths",
          };
        }}
        onDiscoverLocalExtensions={liveBackend ? refreshLocalExtensions : undefined}
        onInstallMarketSkill={
          liveBackend
            ? async (req) => {
                const ext = await desktopApi.settings.installMarketSkill(req);
                await refreshLocalExtensions();
                return {
                  id: ext.id,
                  kind: "skill",
                  name: ext.name,
                  source: ext.source,
                  description: ext.description,
                  enabled: ext.enabled,
                  official: ext.official,
                };
              }
            : undefined
        }
        onUninstallMarketSkill={
          liveBackend
            ? async (slug) => {
                await desktopApi.settings.uninstallMarketSkill(slug);
                await refreshLocalExtensions();
              }
            : undefined
        }
        onFetchOnlineSkills={
          liveBackend ? (repo) => desktopApi.settings.fetchOnlineSkills(repo) : undefined
        }
        onFetchSkillContent={
          liveBackend ? (rawUrl) => desktopApi.settings.fetchSkillContent(rawUrl) : undefined
        }
        onRevealPath={
          liveBackend
            ? (kind, projectId) => {
                void desktopApi.window.revealPath(kind, projectId).catch(() => {});
              }
            : undefined
        }
        onOpenExternalURL={
          liveBackend
            ? (url) => {
                void desktopApi.window.openExternalURL(url).catch(() => {});
              }
            : undefined
        }
      />
      {/* Unified Glass Modal for Mounting Existing Folder or Creating Real Project on Disk (#3) */}
      <AnimatePresence>
        {projectModal && (
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            className="fixed inset-0 z-[92] flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs"
            onClick={() => !projectModal.busy && setProjectModal(null)}
          >
            <motion.div
              data-project-modal="true"
              initial={{ opacity: 0, scale: 0.96, y: 8 }}
              animate={{ opacity: 1, scale: 1, y: 0 }}
              exit={{ opacity: 0, scale: 0.96, y: 8 }}
              transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
              onClick={(e) => e.stopPropagation()}
              className="w-full max-w-md space-y-4 rounded-[13px] border p-5 select-none"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
                backdropFilter: "blur(20px)",
              }}
            >
              <div className="flex items-center justify-between border-b pb-3" style={{ borderColor: "var(--border)" }}>
                <div className="flex items-center gap-2">
                  <FolderPlus className="h-4 w-4" style={{ color: "var(--accent)" }} />
                  <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {settings.language === "zh-CN" ? "新建或挂载项目" : "Add or Create Project"}
                  </h3>
                </div>
                <button
                  type="button"
                  onClick={() => !projectModal.busy && setProjectModal(null)}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              <div className="flex items-center justify-between text-[11.5px]">
                <span style={{ color: "var(--text-secondary)" }}>
                  {settings.language === "zh-CN" ? "目标工作区" : "Target Workspace"}
                </span>
                <span
                  className="font-code rounded-full border px-2 py-0.5 text-[11px] font-medium"
                  style={{
                    background: "var(--accent-tint)",
                    borderColor: "var(--border-active)",
                    color: "var(--accent-ink)",
                  }}
                >
                  {workspaces.find((w) => w.id === activeWorkspaceId)?.name || "Default"}
                </span>
              </div>

              <div
                className="grid grid-cols-2 gap-1 rounded-[8px] border p-1 text-[12px]"
                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
              >
                <button
                  type="button"
                  onClick={() => setProjectModal((m) => (m ? { ...m, mode: "existing", error: "" } : null))}
                  className="cursor-pointer rounded-[6px] px-2.5 py-1.5 font-medium transition-colors"
                  style={{
                    background: projectModal.mode === "existing" ? "var(--bg-card)" : "transparent",
                    color: projectModal.mode === "existing" ? "var(--accent-ink)" : "var(--text-secondary)",
                    boxShadow: projectModal.mode === "existing" ? "var(--shadow-card)" : "none",
                  }}
                >
                  {settings.language === "zh-CN" ? "挂载已有目录" : "Mount Existing Folder"}
                </button>
                <button
                  type="button"
                  onClick={() => setProjectModal((m) => (m ? { ...m, mode: "create", error: "" } : null))}
                  className="cursor-pointer rounded-[6px] px-2.5 py-1.5 font-medium transition-colors"
                  style={{
                    background: projectModal.mode === "create" ? "var(--bg-card)" : "transparent",
                    color: projectModal.mode === "create" ? "var(--accent-ink)" : "var(--text-secondary)",
                    boxShadow: projectModal.mode === "create" ? "var(--shadow-card)" : "none",
                  }}
                >
                  {settings.language === "zh-CN" ? "新建真实项目" : "Create New Project"}
                </button>
              </div>

              {projectModal.mode === "existing" ? (
                <div className="space-y-2 text-[12px]">
                  <label className="block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {settings.language === "zh-CN" ? "本地项目文件夹路径" : "Existing Local Folder Path"}
                  </label>
                  <div className="flex items-center gap-2">
                    <input
                      autoFocus
                      type="text"
                      value={projectModal.existingPath}
                      onChange={(e) =>
                        setProjectModal((m) => (m ? { ...m, existingPath: e.target.value, error: "" } : null))
                      }
                      onKeyDown={(e) => {
                        if (e.key === "Enter") void handleSubmitProjectModal();
                      }}
                      placeholder="D:\Development\MyProject"
                      className="font-code min-w-0 flex-1 rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border-strong)",
                        color: "var(--text-primary)",
                      }}
                    />
                    {isNativeWails && (
                      <button
                        type="button"
                        onClick={async () => {
                          const picked = await desktopApi.window.pickDirectory("Select Existing Project Folder");
                          if (picked && !picked.cancelled && picked.path) {
                            setProjectModal((m) => (m ? { ...m, existingPath: picked.path, error: "" } : null));
                          }
                        }}
                        className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1.5 text-[12px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-primary)",
                        }}
                      >
                        <FolderOpen className="h-3.5 w-3.5" />
                        <span>{settings.language === "zh-CN" ? "浏览" : "Browse"}</span>
                      </button>
                    )}
                  </div>
                </div>
              ) : (
                <div className="space-y-3 text-[12px]">
                  <div>
                    <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                      {settings.language === "zh-CN" ? "父级目录位置" : "Parent Directory"}
                    </label>
                    <div className="flex items-center gap-2">
                      <input
                        autoFocus
                        type="text"
                        value={projectModal.parentPath}
                        onChange={(e) =>
                          setProjectModal((m) => (m ? { ...m, parentPath: e.target.value, error: "" } : null))
                        }
                        placeholder="D:\Development"
                        className="font-code min-w-0 flex-1 rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-primary)",
                        }}
                      />
                      {isNativeWails && (
                        <button
                          type="button"
                          onClick={async () => {
                            const picked = await desktopApi.window.pickDirectory("Select Parent Folder");
                            if (picked && !picked.cancelled && picked.path) {
                              setProjectModal((m) => (m ? { ...m, parentPath: picked.path, error: "" } : null));
                            }
                          }}
                          className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1.5 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        >
                          <FolderOpen className="h-3.5 w-3.5" />
                          <span>{settings.language === "zh-CN" ? "选择" : "Browse"}</span>
                        </button>
                      )}
                    </div>
                  </div>
                  <div>
                    <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                      {settings.language === "zh-CN" ? "新项目文件夹名称" : "New Project Folder Name"}
                    </label>
                    <input
                      type="text"
                      value={projectModal.folderName}
                      onChange={(e) =>
                        setProjectModal((m) => (m ? { ...m, folderName: e.target.value, error: "" } : null))
                      }
                      onKeyDown={(e) => {
                        if (e.key === "Enter") void handleSubmitProjectModal();
                      }}
                      placeholder="my-witty-project"
                      className="font-code w-full rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border-strong)",
                        color: "var(--text-primary)",
                      }}
                    />
                  </div>
                  {joinProjectPath(projectModal.parentPath, projectModal.folderName) && (
                    <div
                      className="font-code truncate rounded-[7px] border px-2.5 py-1.5 text-[11px]"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border)",
                        color: "var(--text-secondary)",
                      }}
                    >
                      {settings.language === "zh-CN" ? "将在磁盘新建: " : "Will create: "}
                      <span style={{ color: "var(--text-primary)" }}>
                        {joinProjectPath(projectModal.parentPath, projectModal.folderName)}
                      </span>
                    </div>
                  )}
                </div>
              )}

              {projectModal.error && (
                <div
                  className="rounded-[7px] border px-3 py-2 text-[11.5px]"
                  style={{
                    background: "var(--status-err-bg)",
                    borderColor: "rgba(209, 59, 75, 0.35)",
                    color: "var(--status-err)",
                  }}
                >
                  {projectModal.error}
                </div>
              )}

              <div className="flex items-center justify-end gap-2 border-t pt-3" style={{ borderColor: "var(--border)" }}>
                <button
                  type="button"
                  disabled={projectModal.busy}
                  onClick={() => setProjectModal(null)}
                  className="calm-ctl cursor-pointer rounded-[7px] border px-3.5 py-1.5 text-[12px]"
                  style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
                >
                  {settings.language === "zh-CN" ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  disabled={projectModal.busy}
                  onClick={() => void handleSubmitProjectModal()}
                  className="cursor-pointer rounded-[7px] px-4 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {projectModal.busy
                    ? settings.language === "zh-CN"
                      ? "处理中..."
                      : "Working..."
                    : projectModal.mode === "create"
                      ? settings.language === "zh-CN"
                        ? "创建目录并挂载"
                        : "Create & Mount"
                      : settings.language === "zh-CN"
                        ? "挂载项目"
                        : "Mount Folder"}
                </button>
              </div>
            </motion.div>
          </motion.div>
        )}
      </AnimatePresence>

      {/* Generous Native Frameless Window Resize Handles & Bottom-Right Corner Grip (#1) */}
      {isNativeWails && !windowMaximized && (
        <>
          <div
            data-window-resize="e"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("e");
              }
            }}
            className="fixed top-[40px] right-0 bottom-[22px] z-[94] w-[7px] cursor-ew-resize"
          />
          <div
            data-window-resize="w"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("w");
              }
            }}
            className="fixed top-[40px] bottom-[18px] left-0 z-[94] w-[6px] cursor-ew-resize"
          />
          <div
            data-window-resize="s"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("s");
              }
            }}
            className="fixed right-[22px] bottom-0 left-[18px] z-[94] h-[7px] cursor-ns-resize"
          />
          <div
            data-window-resize="sw"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("sw");
              }
            }}
            className="fixed bottom-0 left-0 z-[95] h-[18px] w-[18px] cursor-nesw-resize"
          />
          <div
            data-window-resize="se"
            title={settings.language === "zh-CN" ? "拖动调整窗口大小" : "Drag to resize window"}
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("se");
              }
            }}
            className="group fixed right-0 bottom-0 z-[95] flex h-[22px] w-[22px] cursor-nwse-resize items-end justify-end p-[3px]"
          >
            <svg
              width="12"
              height="12"
              viewBox="0 0 12 12"
              fill="none"
              className="opacity-35 transition-opacity group-hover:opacity-85"
              style={{ color: "var(--text-secondary)" }}
            >
              <path d="M11 3L3 11M11 7L7 11" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
            </svg>
          </div>
        </>
      )}

      <CommandPalette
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

      {/* Global Native-Style Edit / Copy Context Menu (replaces WebView2 browser menu everywhere #7) */}
      {globalCtxMenu &&
        createPortal(
          <div
            ref={globalCtxMenuRef}
            data-global-edit-menu="true"
            onContextMenu={(e) => e.preventDefault()}
            className="fixed z-[180] w-[192px] rounded-[9px] border p-1 text-[12px] select-none"
            style={{
              left: globalCtxMenu.x,
              top: globalCtxMenu.y,
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(18px)",
            }}
          >
            {globalCtxMenu.kind === "editable" && globalCtxMenu.targetEl ? (
              <>
                <button
                  type="button"
                  disabled={!globalCtxMenu.selectedText}
                  onClick={async () => {
                    const el = globalCtxMenu.targetEl;
                    if (el && globalCtxMenu.selectedText) {
                      try {
                        await navigator.clipboard.writeText(globalCtxMenu.selectedText);
                      } catch {
                        // Ignore clipboard denial.
                      }
                      const start = el.selectionStart ?? 0;
                      const end = el.selectionEnd ?? 0;
                      const nextVal = el.value.slice(0, start) + el.value.slice(end);
                      const proto =
                        el instanceof HTMLTextAreaElement
                          ? HTMLTextAreaElement.prototype
                          : HTMLInputElement.prototype;
                      Object.getOwnPropertyDescriptor(proto, "value")?.set?.call(el, nextVal);
                      el.focus();
                      el.setSelectionRange(start, start);
                      el.dispatchEvent(new Event("input", { bubbles: true }));
                    }
                    setGlobalCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <Scissors className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "剪切" : "Cut"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+X
                  </span>
                </button>
                <button
                  type="button"
                  disabled={!globalCtxMenu.selectedText}
                  onClick={async () => {
                    if (globalCtxMenu.selectedText) {
                      try {
                        await navigator.clipboard.writeText(globalCtxMenu.selectedText);
                      } catch {
                        // Ignore clipboard denial.
                      }
                    }
                    setGlobalCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <Copy className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "复制" : "Copy"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+C
                  </span>
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    const el = globalCtxMenu.targetEl;
                    setGlobalCtxMenu(null);
                    if (!el) return;
                    let pastedText = "";
                    try {
                      pastedText = await navigator.clipboard.readText();
                    } catch {
                      // Clipboard may contain an image instead of plain text; inspect binary items below.
                    }
                    try {
                      if (pastedText) {
                        const start = el.selectionStart ?? el.value.length;
                        const end = el.selectionEnd ?? el.value.length;
                        const nextVal = el.value.slice(0, start) + pastedText + el.value.slice(end);
                        const proto =
                          el instanceof HTMLTextAreaElement
                            ? HTMLTextAreaElement.prototype
                            : HTMLInputElement.prototype;
                        Object.getOwnPropertyDescriptor(proto, "value")?.set?.call(el, nextVal);
                        el.focus({ preventScroll: true });
                        const caret = start + pastedText.length;
                        el.setSelectionRange(caret, caret);
                        el.dispatchEvent(new Event("input", { bubbles: true }));
                      } else if (typeof navigator !== "undefined" && typeof navigator.clipboard?.read === "function") {
                        const clipItems = await navigator.clipboard.read();
                        const pastedImages: File[] = [];
                        for (const item of clipItems) {
                          const imgType = item.types.find((tp) => tp.startsWith("image/"));
                          if (!imgType) continue;
                          const blob = await item.getType(imgType);
                          const ext = imgType.split("/")[1]?.replace(/[^a-z0-9]/gi, "") || "png";
                          pastedImages.push(
                            new File([blob], `clipboard-${Date.now()}.${ext}`, { type: imgType }),
                          );
                        }
                        if (pastedImages.length > 0) {
                          window.dispatchEvent(
                            new CustomEvent("witty-paste-files", { detail: { files: pastedImages } }),
                          );
                        }
                      }
                    } catch {
                      // Ignore clipboard read denial.
                    } finally {
                      window.requestAnimationFrame(() => el.focus({ preventScroll: true }));
                    }
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <ClipboardPaste className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "粘贴" : "Paste"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+V
                  </span>
                </button>
                <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                <button
                  type="button"
                  onClick={() => {
                    const el = globalCtxMenu.targetEl;
                    if (el) {
                      el.focus();
                      el.select();
                    }
                    setGlobalCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <TextSelect className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "全选" : "Select All"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+A
                  </span>
                </button>
              </>
            ) : (
              <button
                type="button"
                onClick={async () => {
                  if (globalCtxMenu.selectedText) {
                    try {
                      await navigator.clipboard.writeText(globalCtxMenu.selectedText);
                    } catch {
                      // Ignore clipboard denial.
                    }
                  }
                  setGlobalCtxMenu(null);
                }}
                className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
                style={{ color: "var(--text-body)" }}
              >
                <span className="flex items-center gap-2">
                  <Copy className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                  <span>{settings.language === "zh-CN" ? "复制选中" : "Copy Selection"}</span>
                </span>
                <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                  Ctrl+C
                </span>
              </button>
            )}
          </div>,
          document.body,
        )}
    </div>
  );
}
