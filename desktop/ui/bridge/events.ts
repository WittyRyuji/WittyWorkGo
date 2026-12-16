// Dual-transport bridge for Wails v3.1.0 native WebView2 IPC and optional --desktop-api dev loopback HTTP/SSE.
import type {
  CodingPrefs,
  FusionGroupSpec,
  FusionModelSlot,
  FusionRoleBinding,
  InterfaceSettings,
  LanguageCode,
  ShortcutBinding,
} from "./types";

export type TransportMode = "wails" | "dev-api" | "mock";

// Canonical DataWitty event kind numbers matching core/core.go.
export const WITTY_KIND = {
  SYSTEM_ERROR: 1,
  SYSTEM_NOTICE: 2,
  MODEL_STARTED: 1001,
  MODEL_TEXT_DELTA: 1002,
  MODEL_TEXT_DONE: 1003,
  MODEL_REASON_DELTA: 1004,
  MODEL_REASON_DONE: 1005,
  MODEL_TOOL_BEGUN: 1006,
  MODEL_TOOL_DONE: 1007,
  MODEL_TOOL_PROGRESS: 1008,
  MODEL_USAGE: 1009,
  MODEL_FINISHED: 1010,
  SESSION_OPENED: 2002,
  SESSION_STATE: 2003,
  SESSION_TURN_START: 2004,
  SESSION_TURN_DONE: 2005,
  SESSION_SWITCHED: 2006,
  SESSION_TITLED: 2007,
} as const;

export const BACKEND_EVENTS = {
  DATA: "witty:data",
  INTERACT: "witty:interact",
  AAF: "witty:aaf",
  AUTH: "witty:auth",
  BROWSER: "witty:browser",
  WINDOW_STATE: "witty:window-state",
} as const;

// ---- Go Service DTOs ------------------------------------------------------

export interface DesktopPrefsDTO {
  defaultAgentName?: string;
  defaultAgentAvatar?: string;
  defaultModel: string;
  defaultEffort: string;
  defaultPermission: string;
  startupBehavior?: string;
  lastActiveSessionId?: string;
  followUpMode: string;
  compactAuto: boolean;
  compactAt: number;
  maskAuto: boolean;
  maskKeep: number;
  maskAt: number;
  maxStepsEnabled: boolean;
  maxSteps: number;
  maxOpenSessions: number;
  reconnectIntervalSec: number;
  reconnectLimit: number;
  soundEnabled: boolean;
  soundQuestion: string;
  soundComplete: string;
  soundError: string;
  fusionMain: FusionModelSlot;
  fusionWorkers: FusionModelSlot[];
  fusionLights: FusionModelSlot[];
  fusionGroups: FusionGroupSpec[];
  fusionRoleBindings: FusionRoleBinding[];
  fusionPreference: number;
  fusionMaxSeconds: number;
  fusionMaxSecondsAdaptive: boolean;
  fusionMinSteps: number;
  fusionMinStepsAdaptive: boolean;
  fusionMaxSteps: number;
  fusionMaxStepsAdaptive: boolean;
  answerLanguage: string;
  thinkingLanguage: string;
  globalAgentsMd: string;
  projectAgentsMd?: Record<string, string>;
  aafEnabled: boolean;
  aafMode: string;
  aafPath: string;
  storageMaxGiB: number;
  storageAlertAt: number;
  storageFullPolicy: string;
  storageShares: { history: number; dump: number; cache: number; index: number };
  storageAutoclean: string[];
  hiddenModels: string[];
  modelEfforts?: Record<string, string>;
  disabledModelEfforts?: Record<string, string[]>;
  connections?: LocalExtensionDTO[];
  sessionOrder?: string[];
  coding?: CodingPrefs;
  shortcuts: ShortcutBinding[];
}

export interface LocaleBundleDTO {
  language: string;
  baseLanguage: string;
  entries: Array<{ key: string; value: string }>;
}

export interface BootstrapDTO {
  interface: InterfaceSettings;
  prefs: DesktopPrefsDTO;
  locale: LocaleBundleDTO;
  availableLanguages: string[];
  dataLocalDir: string;
  version: string;
  windowMaximized?: boolean;
}

export interface WallpaperDTO {
  url: string;
  bytes: number;
}

export interface UpdateStatusDTO {
  available: boolean;
  currentVersion: string;
  latestVersion: string;
  releaseUrl?: string;
  notes?: string;
  checkedAt: number;
}

export interface LocalExtensionDTO {
  id: string;
  kind: "connectors" | "skill" | "plugin" | "hook" | "mcp" | "marketplace";
  name: string;
  source: string;
  description: string;
  enabled: boolean;
  official: boolean;
  command?: string;
}

export interface InstallSkillReq {
  slug: string;
  name: string;
  description: string;
  source: string;
  registry?: string;
  official?: boolean;
  content: string;
}

export interface OnlineSkillDTO {
  slug: string;
  name: string;
  description: string;
  registry: string;
  category: "engineering" | "review" | "workflow" | "docs";
  path: string;
  rawUrl: string;
  repoUrl: string;
  official: boolean;
  tags: string[];
}

export interface StorageStatsDTO {
  maxGiB: number;
  historyMiB: number;
  dumpMiB: number;
  cacheMiB: number;
  indexMiB: number;
  totalMiB: number;
}

export interface AafActivePackDTO {
  id: string;
  name: string;
  version: string;
}

export interface AafStatusDTO {
  serviceState: "online" | "unconfigured" | "error";
  enabled: boolean;
  mode: string;
  resolvedPath: string;
  customPath: string;
  addr?: string;
  pid?: number;
  activePack?: AafActivePackDTO;
  errorText?: string;
}

export interface PathPickDTO {
  path: string;
  cancelled: boolean;
}

export interface WebProbeDTO {
  url: string;
  embeddable: boolean;
  title?: string;
  reason?: string;
  statusCode?: number;
}

export interface EmbeddedBrowserSyncReq {
  tabId?: string;
  visible: boolean;
  url?: string;
  x: number;
  y: number;
  width: number;
  height: number;
  viewportWidth: number;
  viewportHeight: number;
}

export interface BrowserEventDTO {
  tabId: string;
  url?: string;
  title?: string;
  loading: boolean;
  progress: number;
}

export interface BinaryFileDTO {
  path: string;
  name: string;
  ext: string;
  kind: "word" | "sheet" | "slides" | "pdf" | "image" | "markdown" | "code";
  mime: string;
  sizeBytes: number;
  base64?: string;
  text?: string;
}

export interface FilePickFilterDTO {
  displayName: string;
  pattern: string;
}

export interface ProviderModelConfigDTO {
  id: string;
  nativeId?: string;
  label: string;
  contextWindow: number;
  maxOutput: number;
  efforts?: string[];
  availableEfforts?: string[];
  defaultReasoning: string;
  supportsImages: boolean;
}

export interface ProviderSummaryDTO {
  id: string;
  name: string;
  backend: string;
  authKind: string;
  apiProtocol?: string;
  baseUrl?: string;
  keyMode?: string;
  keyHint?: string;
  signedIn?: boolean;
  accountEmail?: string;
  userCode?: string;
  verifyUrl?: string;
  status: string;
  errorText?: string;
  enabled: boolean;
  models: string[];
  modelConfigs?: ProviderModelConfigDTO[];
}

export interface ModelInfoDTO {
  id: string;
  nativeId: string;
  displayName: string;
  providerId: string;
  providerName: string;
  kind: string;
  contextWindow: number;
  maxOutput: number;
  images: boolean;
  efforts?: string[];
  defaultEffort?: string;
}

export interface ModelCatalogDTO {
  models: ModelInfoDTO[];
  warnings?: string[];
}

export interface SaveByokProviderReq {
  id?: string;
  name: string;
  apiProtocol: string;
  baseUrl: string;
  keyMode: string;
  envVar?: string;
  plaintextKey?: string;
  models: ProviderModelConfigDTO[];
}

export interface DiscoverModelsReq {
  providerId?: string;
  apiProtocol: string;
  baseUrl: string;
  keyMode: string;
  envVar?: string;
  plaintextKey?: string;
}

export interface ConnectionTestDTO {
  ok: boolean;
  latencyMs: number;
  message: string;
}

export interface SignInChallengeDTO {
  backend: string;
  authUrl: string;
  userCode?: string;
}

export interface AuthProgressDTO {
  backend: string;
  state: string;
  email?: string;
  userCode?: string;
  errorText?: string;
}

export interface AcpProfileStatusDTO {
  id: string;
  found: boolean;
  resolvedPath: string;
  customPath: string;
  mode: string;
  enabled: boolean;
  models?: string[];
}

export interface ProjectDTO {
  id: string;
  name: string;
  path: string;
  branch: string;
  exists: boolean;
}

export interface WorkspaceDTO {
  id: string;
  name: string;
  projects: ProjectDTO[];
  createdAt: number;
  updatedAt: number;
}

export interface FileTreeNodeDTO {
  path: string;
  name: string;
  kind: string;
  lang: string;
  added?: number;
  removed?: number;
}

export interface FileContentDTO {
  path: string;
  name: string;
  lang: string;
  content: string;
  originalContent: string;
  readOnly: boolean;
}

export interface FileSaveDTO {
  bytes: number;
  formatted: boolean;
  content: string;
}

export interface FormatContentDTO {
  content: string;
  formatted: boolean;
  changed: boolean;
  engine: string;
  error?: string;
}

export interface SessionCatalogDTO {
  id: string;
  title: string;
  workspaceId?: string;
  projectId?: string;
  modelId?: string;
  effort?: string;
  turnCount: number;
  pinned: boolean;
  archived: boolean;
  runState: string;
  createdAt: number;
  updatedAt: number;
}

export interface WindowBlockDTO {
  kind: string;
  text?: string;
  callId?: string;
  toolName?: string;
  args?: string;
}

export interface ProviderUsageDTO {
  InputTokens?: number;
  CachedTokens?: number;
  OutputTokens?: number;
  ReasoningTokens?: number;
  CacheWriteTokens?: number | null;
  ContextUsed?: number;
  ContextWindow?: number;
}

export interface WindowTurnDTO {
  turnSeq: number;
  modelId?: string;
  effort?: string;
  userBlocks?: WindowBlockDTO[];
  assistantBlocks?: WindowBlockDTO[];
  usage?: ProviderUsageDTO;
  createdAt: number;
}

export interface WindowPageDTO {
  turns: WindowTurnDTO[];
  hasMore: boolean;
  oldestTurnSeq: number;
}

export interface TokenLedgerDTO {
  totalInput: number;
  totalOutput: number;
  totalCached: number;
  totalCacheWrite: number;
  seen?: Record<string, ProviderUsageDTO>;
}

export interface SessionDetailDTO {
  catalog: SessionCatalogDTO;
  window: WindowPageDTO;
  usage: TokenLedgerDTO;
}

export interface DataWittyEnvelope {
  seq: number;
  ts: number;
  kind: number;
  domain: number;
  sid?: string;
  payload?: Record<string, unknown>;
}

export interface InteractionEventDTO {
  sid: string;
  callId: string;
  kind: string;
  title: string;
  detail?: string;
  options?: Array<{ id: string; label: string; description?: string }>;
}

export interface BackendEventHandlers {
  onData?: (env: DataWittyEnvelope) => void;
  onInteract?: (ev: InteractionEventDTO) => void;
  onAaf?: (status: AafStatusDTO) => void;
  onAuth?: (progress: AuthProgressDTO) => void;
  onBrowser?: (ev: BrowserEventDTO) => void;
  onWindowState?: (state: { maximized: boolean }) => void;
}

// ---- Wails v3.1.0 & Dev-API Transport Layer -------------------------------

interface WailsInternalWindow extends Window {
  _wails?: {
    invoke?: (msg: string) => void;
    dispatchWailsEvent?: (ev: { name: string; data?: unknown; sender?: string }) => void;
    flags?: Record<string, unknown>;
    environment?: Record<string, unknown>;
  };
}

interface WailsRuntimeModule {
  Call?: { ByName: (methodName: string, ...args: unknown[]) => Promise<unknown> };
  Events?: {
    On: (name: string, cb: (ev: { name: string; data?: unknown }) => void) => () => void;
  };
}

const WAILS_CHUNK_THRESHOLD = 512 * 1024;
const CLIENT_ID = `wwg-${Math.random().toString(36).slice(2, 10)}${Date.now().toString(36)}`;
let callCounter = 0;
let wailsRuntimePromise: Promise<WailsRuntimeModule | null> | null = null;
let loadedWailsRuntime: WailsRuntimeModule | null = null;

function isLoopbackUrl(raw: string): boolean {
  try {
    const u = new URL(raw);
    return (
      (u.protocol === "http:" || u.protocol === "https:") &&
      (u.hostname === "127.0.0.1" || u.hostname === "localhost" || u.hostname === "::1")
    );
  } catch {
    return false;
  }
}

export function getDevApiBase(): string {
  if (typeof window === "undefined") return "";
  try {
    const params = new URLSearchParams(window.location.search);
    const fromQuery = params.get("api")?.trim() ?? "";
    if (fromQuery && isLoopbackUrl(fromQuery)) {
      return fromQuery.replace(/\/+$/, "");
    }
  } catch {
    // Ignore malformed query string.
  }
  const fromEnv =
    ((import.meta as unknown as { env?: Record<string, string | undefined> }).env
      ?.VITE_DESKTOP_API ?? "").trim();
  if (fromEnv && isLoopbackUrl(fromEnv)) {
    return fromEnv.replace(/\/+$/, "");
  }
  return "";
}

export function detectTransportMode(): TransportMode {
  if (typeof window === "undefined") return "mock";
  const w = window as WailsInternalWindow;
  const host = window.location.hostname;
  if (
    host === "wails.localhost" ||
    host.endsWith(".wails.localhost") ||
    typeof w._wails?.invoke === "function" ||
    Boolean(w._wails?.flags)
  ) {
    return "wails";
  }
  if (getDevApiBase()) {
    return "dev-api";
  }
  return "mock";
}

export function isLiveBackend(): boolean {
  return detectTransportMode() !== "mock";
}

export function resolveAssetUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) return "";
  if (
    trimmed.startsWith("data:") ||
    trimmed.startsWith("blob:") ||
    trimmed.startsWith("http://") ||
    trimmed.startsWith("https://")
  ) {
    return trimmed;
  }
  if (
    (trimmed.startsWith("/wallpaper/") || trimmed.startsWith("/avatar/")) &&
    detectTransportMode() === "dev-api"
  ) {
    return `${getDevApiBase()}${trimmed}`;
  }
  return trimmed;
}

// Loads Wails v3.1.0's built-in /wails/runtime.js strictly inside native WebView2
// so frameless --wails-draggable window drag/resize and official Events/Call activate automatically.
export function ensureWailsRuntime(): Promise<WailsRuntimeModule | null> {
  if (detectTransportMode() !== "wails") {
    return Promise.resolve(null);
  }
  if (loadedWailsRuntime) {
    return Promise.resolve(loadedWailsRuntime);
  }
  if (!wailsRuntimePromise) {
    const runtimeUrl = "/wails/runtime.js";
    wailsRuntimePromise = import(/* @vite-ignore */ runtimeUrl)
      .then((mod) => {
        loadedWailsRuntime = mod as WailsRuntimeModule;
        return loadedWailsRuntime;
      })
      .catch(() => null);
  }
  return wailsRuntimePromise;
}

async function fetchWailsRuntime(
  headers: Record<string, string>,
  bodyStr: string,
): Promise<Response> {
  const url = `${window.location.origin}/wails/runtime`;
  if (bodyStr.length <= WAILS_CHUNK_THRESHOLD) {
    return fetch(url, { method: "POST", headers, body: bodyStr });
  }
  const chunkId = `${CLIENT_ID}-chk-${++callCounter}`;
  const bytes = new TextEncoder().encode(bodyStr);
  const total = Math.ceil(bytes.length / WAILS_CHUNK_THRESHOLD);
  for (let i = 0; i < total - 1; i++) {
    const chunk = bytes.subarray(i * WAILS_CHUNK_THRESHOLD, (i + 1) * WAILS_CHUNK_THRESHOLD);
    const resp = await fetch(url, {
      method: "POST",
      headers: {
        ...headers,
        "x-wails-chunk-id": chunkId,
        "x-wails-chunk-index": String(i),
        "x-wails-chunk-total": String(total),
      },
      body: chunk,
    });
    if (!resp.ok) {
      throw new Error(await resp.text());
    }
  }
  return fetch(url, {
    method: "POST",
    headers: {
      ...headers,
      "x-wails-chunk-id": chunkId,
      "x-wails-chunk-index": String(total - 1),
      "x-wails-chunk-total": String(total),
    },
    body: bytes.subarray((total - 1) * WAILS_CHUNK_THRESHOLD),
  });
}

async function parseJsonOrError<T>(resp: Response): Promise<T> {
  if (!resp.ok) {
    const ct = resp.headers.get("Content-Type") ?? "";
    if (ct.includes("application/json")) {
      const errBody = (await resp.json().catch(() => null)) as { message?: string } | null;
      throw new Error(errBody?.message || `RPC error (${resp.status})`);
    }
    throw new Error((await resp.text()) || `RPC error (${resp.status})`);
  }
  const ct = resp.headers.get("Content-Type") ?? "";
  if (ct.includes("application/json")) {
    return (await resp.json()) as T;
  }
  const text = await resp.text();
  if (!text) return undefined as T;
  try {
    return JSON.parse(text) as T;
  } catch {
    return text as unknown as T;
  }
}

export async function invokeGo<T>(fqn: string, ...args: unknown[]): Promise<T> {
  const mode = detectTransportMode();
  if (mode === "mock") {
    throw new Error(`No live Go backend active for ${fqn}`);
  }
  if (mode === "dev-api") {
    const resp = await fetch(`${getDevApiBase()}/api/call`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ method: fqn, args }),
    });
    return parseJsonOrError<T>(resp);
  }

  // Native Wails v3.1.0 IPC
  const rt = loadedWailsRuntime ?? (await ensureWailsRuntime());
  if (rt?.Call?.ByName) {
    return (await rt.Call.ByName(fqn, ...args)) as T;
  }
  const callId = `${CLIENT_ID}-${++callCounter}`;
  const bodyStr = JSON.stringify({
    object: 0,
    method: 0,
    args: {
      "call-id": callId,
      methodName: fqn,
      args,
    },
  });
  const resp = await fetchWailsRuntime(
    {
      "Content-Type": "application/json",
      "x-wails-client-id": CLIENT_ID,
    },
    bodyStr,
  );
  return parseJsonOrError<T>(resp);
}

// ---- Unified Event Subscription (Wails native + Dev-API SSE) --------------

export function subscribeBackendEvents(handlers: BackendEventHandlers): () => void {
  const mode = detectTransportMode();
  if (mode === "mock") {
    return () => {};
  }

  const route = (name: string, data: unknown) => {
    if (name === BACKEND_EVENTS.DATA && handlers.onData && data) {
      handlers.onData(data as DataWittyEnvelope);
    } else if (name === BACKEND_EVENTS.INTERACT && handlers.onInteract && data) {
      handlers.onInteract(data as InteractionEventDTO);
    } else if (name === BACKEND_EVENTS.AAF && handlers.onAaf && data) {
      handlers.onAaf(data as AafStatusDTO);
    } else if (name === BACKEND_EVENTS.AUTH && handlers.onAuth && data) {
      handlers.onAuth(data as AuthProgressDTO);
    } else if (name === BACKEND_EVENTS.BROWSER && handlers.onBrowser && data) {
      handlers.onBrowser(data as BrowserEventDTO);
    } else if (name === BACKEND_EVENTS.WINDOW_STATE && handlers.onWindowState && data) {
      handlers.onWindowState(data as { maximized: boolean });
    }
  };

  if (mode === "dev-api") {
    const es = new EventSource(`${getDevApiBase()}/api/events`);
    es.onmessage = (ev) => {
      try {
        const parsed = JSON.parse(ev.data) as { name?: string; data?: unknown };
        if (parsed.name) {
          route(parsed.name, parsed.data);
        }
      } catch {
        // Ignore non-JSON keepalive comments.
      }
    };
    return () => es.close();
  }

  // Native Wails v3 mode: attach via official Events.On once loaded, and bridge early dispatchWailsEvent calls.
  let disposed = false;
  const cleanups: Array<() => void> = [];
  let usingOfficialEvents = false;

  const w = window as WailsInternalWindow;
  w._wails = w._wails || {};
  const prevDispatch = w._wails.dispatchWailsEvent;
  const wrappedDispatch = (ev: { name: string; data?: unknown; sender?: string }) => {
    prevDispatch?.(ev);
    if (!usingOfficialEvents && !disposed && ev?.name) {
      route(ev.name, ev.data);
    }
  };
  w._wails.dispatchWailsEvent = wrappedDispatch;

  void ensureWailsRuntime().then((rt) => {
    if (disposed || !rt?.Events?.On) return;
    usingOfficialEvents = true;
    for (const evName of Object.values(BACKEND_EVENTS)) {
      const off = rt.Events.On(evName, (ev) => {
        if (!disposed) route(ev.name, ev.data);
      });
      cleanups.push(off);
    }
  });

  return () => {
    disposed = true;
    for (const fn of cleanups) {
      try {
        fn();
      } catch {
        // Ignore teardown errors.
      }
    }
    if (w._wails?.dispatchWailsEvent === wrappedDispatch) {
      w._wails.dispatchWailsEvent = prevDispatch;
    }
  };
}

// ---- Strongly-Typed Service Facades (6 Go Services) -----------------------

export const desktopApi = {
  window: {
    minimize: () => invokeGo<void>("wittycode/desktop/service.Window.Minimize"),
    toggleMaximize: () => invokeGo<{ maximized: boolean }>("wittycode/desktop/service.Window.ToggleMaximize"),
    close: () => invokeGo<void>("wittycode/desktop/service.Window.Close"),
    startResize: (edge: "e" | "w" | "n" | "s" | "ne" | "nw" | "se" | "sw") =>
      invokeGo<void>("wittycode/desktop/service.Window.StartResize", edge),
    pickDirectory: (title: string): Promise<PathPickDTO> =>
      detectTransportMode() === "wails"
        ? invokeGo<PathPickDTO>("wittycode/desktop/service.Window.PickDirectory", title)
        : Promise.resolve({ path: "", cancelled: true }),
    pickFile: (req: { title: string; filters?: FilePickFilterDTO[] }): Promise<PathPickDTO> =>
      detectTransportMode() === "wails"
        ? invokeGo<PathPickDTO>("wittycode/desktop/service.Window.PickFile", req)
        : Promise.resolve({ path: "", cancelled: true }),
    revealPath: (kind: "datalocal" | "logs" | "project", projectId = "") =>
      invokeGo<void>("wittycode/desktop/service.Window.RevealPath", kind, projectId),
    openExternalURL: (url: string) =>
      invokeGo<void>("wittycode/desktop/service.Window.OpenExternalURL", url),
    syncEmbeddedBrowser: (req: EmbeddedBrowserSyncReq) =>
      invokeGo<void>("wittycode/desktop/service.Window.SyncEmbeddedBrowser", req),
    embeddedBrowserNav: (tabId: string, action: "back" | "forward" | "reload") =>
      invokeGo<void>("wittycode/desktop/service.Window.EmbeddedBrowserNav", tabId, action),
    closeEmbeddedBrowserTab: (tabId: string) =>
      invokeGo<void>("wittycode/desktop/service.Window.CloseEmbeddedBrowserTab", tabId),
    probeEmbedUrl: (url: string) =>
      invokeGo<WebProbeDTO>("wittycode/desktop/service.Window.ProbeEmbedURL", url),
    setTaskbarBadge: (count: number) =>
      invokeGo<void>("wittycode/desktop/service.Window.SetTaskbarBadge", count),
  },
  settings: {
    bootstrap: () => invokeGo<BootstrapDTO>("wittycode/desktop/service.Settings.Bootstrap"),
    localeBundle: (lang: LanguageCode) =>
      invokeGo<LocaleBundleDTO>("wittycode/desktop/service.Settings.LocaleBundle", lang),
    getInterface: () => invokeGo<InterfaceSettings>("wittycode/desktop/service.Settings.Interface"),
    updateInterface: (patch: Partial<InterfaceSettings>) =>
      invokeGo<InterfaceSettings>("wittycode/desktop/service.Settings.UpdateInterface", patch),
    resetInterface: () =>
      invokeGo<InterfaceSettings>("wittycode/desktop/service.Settings.ResetInterface"),
    runtimePrefs: () =>
      invokeGo<DesktopPrefsDTO>("wittycode/desktop/service.Settings.RuntimePrefs"),
    updateRuntimePrefs: (prefs: DesktopPrefsDTO) =>
      invokeGo<DesktopPrefsDTO>("wittycode/desktop/service.Settings.UpdateRuntimePrefs", prefs),
    importWallpaper: (srcPath: string) =>
      invokeGo<WallpaperDTO>("wittycode/desktop/service.Settings.ImportWallpaper", srcPath),
    clearWallpaper: () =>
      invokeGo<InterfaceSettings>("wittycode/desktop/service.Settings.ClearWallpaper"),
    importAvatar: (srcPath: string) =>
      invokeGo<WallpaperDTO>("wittycode/desktop/service.Settings.ImportAvatar", srcPath),
    checkForUpdates: () =>
      invokeGo<UpdateStatusDTO>("wittycode/desktop/service.Settings.CheckForUpdates"),
    storageStats: () =>
      invokeGo<StorageStatsDTO>("wittycode/desktop/service.Settings.StorageStats"),
    discoverLocalExtensions: () =>
      invokeGo<LocalExtensionDTO[]>("wittycode/desktop/service.Settings.DiscoverLocalExtensions"),
    installMarketSkill: (req: InstallSkillReq) =>
      invokeGo<LocalExtensionDTO>("wittycode/desktop/service.Settings.InstallMarketSkill", req),
    uninstallMarketSkill: (slug: string) =>
      invokeGo<void>("wittycode/desktop/service.Settings.UninstallMarketSkill", slug),
    fetchOnlineSkills: (repo: string) =>
      invokeGo<OnlineSkillDTO[]>("wittycode/desktop/service.Settings.FetchOnlineSkills", repo),
    fetchSkillContent: (rawUrl: string) =>
      invokeGo<string>("wittycode/desktop/service.Settings.FetchSkillContent", rawUrl),
  },
  provider: {
    listProviders: () =>
      invokeGo<ProviderSummaryDTO[]>("wittycode/desktop/service.Provider.ListProviders"),
    refreshProviders: () =>
      invokeGo<ProviderSummaryDTO[]>("wittycode/desktop/service.Provider.RefreshProviders"),
    listModels: (refresh = false) =>
      invokeGo<ModelCatalogDTO>("wittycode/desktop/service.Provider.ListModels", refresh),
    saveByokProvider: (req: SaveByokProviderReq) =>
      invokeGo<ProviderSummaryDTO>("wittycode/desktop/service.Provider.SaveByokProvider", req),
    deleteByokProvider: (providerId: string) =>
      invokeGo<void>("wittycode/desktop/service.Provider.DeleteByokProvider", providerId),
    testProvider: (req: DiscoverModelsReq) =>
      invokeGo<ConnectionTestDTO>("wittycode/desktop/service.Provider.TestProvider", req),
    discoverModels: (req: DiscoverModelsReq) =>
      invokeGo<ProviderModelConfigDTO[]>("wittycode/desktop/service.Provider.DiscoverModels", req),
    startOAuthSignIn: (backend: string) =>
      invokeGo<SignInChallengeDTO>("wittycode/desktop/service.Provider.StartOAuthSignIn", backend),
    signOutOAuth: (backend: string) =>
      invokeGo<void>("wittycode/desktop/service.Provider.SignOutOAuth", backend),
    acpStatus: (id: string) =>
      invokeGo<AcpProfileStatusDTO>("wittycode/desktop/service.Provider.AcpStatus", id),
    setAcpConfig: (req: { profileId: string; mode: string; customPath: string; enabled: boolean }) =>
      invokeGo<AcpProfileStatusDTO>("wittycode/desktop/service.Provider.SetAcpConfig", req),
    refreshModelSpecs: () =>
      invokeGo<{ count: number; updated: boolean }>("wittycode/desktop/service.Provider.RefreshModelSpecs"),
  },
  session: {
    listCatalog: (req: { workspaceId?: string; projectId?: string; includeArchived?: boolean; limit?: number } = {}) =>
      invokeGo<SessionCatalogDTO[]>("wittycode/desktop/service.Session.ListCatalog", req),
    create: (req: { title?: string; workspaceId?: string; projectId?: string; modelId: string; effort?: string; contextWindow?: number }) =>
      invokeGo<SessionDetailDTO>("wittycode/desktop/service.Session.Create", req),
    open: (sid: string) =>
      invokeGo<SessionDetailDTO>("wittycode/desktop/service.Session.Open", sid),
    loadPageBefore: (req: { sid: string; beforeTurnSeq: number; pageSize: number }) =>
      invokeGo<WindowPageDTO>("wittycode/desktop/service.Session.LoadPageBefore", req),
    rename: (sid: string, title: string) =>
      invokeGo<void>("wittycode/desktop/service.Session.Rename", sid, title),
    setPinned: (sid: string, pinned: boolean) =>
      invokeGo<void>("wittycode/desktop/service.Session.SetPinned", sid, pinned),
    setArchived: (sid: string, archived: boolean) =>
      invokeGo<void>("wittycode/desktop/service.Session.SetArchived", sid, archived),
    delete: (sid: string) =>
      invokeGo<void>("wittycode/desktop/service.Session.Delete", sid),
    setProject: (req: { sid: string; workspaceId?: string; projectId?: string }) =>
      invokeGo<SessionCatalogDTO>("wittycode/desktop/service.Session.SetProject", req),
    fork: (req: { sid: string; uptoTurnSeq?: number; title?: string }) =>
      invokeGo<SessionDetailDTO>("wittycode/desktop/service.Session.Fork", req),
    selectModel: (req: { sid: string; modelId: string; origin?: string; effort?: string; contextWindow?: number }) =>
      invokeGo<void>("wittycode/desktop/service.Session.SelectModel", req),
    send: (req: { sid: string; text: string; instructions?: string; workingDir?: string; modelId?: string; effort?: string }) =>
      invokeGo<{ sid: string; accepted: boolean }>("wittycode/desktop/service.Session.Send", req),
    cancel: (sid: string) =>
      invokeGo<void>("wittycode/desktop/service.Session.Cancel", sid),
    resolveInteraction: (req: { sid: string; callId: string; action: string; optionId?: string; answers?: Record<string, string> }) =>
      invokeGo<void>("wittycode/desktop/service.Session.ResolveInteraction", req),
  },
  workspace: {
    listWorkspaces: () =>
      invokeGo<WorkspaceDTO[]>("wittycode/desktop/service.Workspace.ListWorkspaces"),
    createWorkspace: (name: string) =>
      invokeGo<WorkspaceDTO>("wittycode/desktop/service.Workspace.CreateWorkspace", name),
    deleteWorkspace: (workspaceId: string) =>
      invokeGo<void>("wittycode/desktop/service.Workspace.DeleteWorkspace", workspaceId),
    listProjects: () =>
      invokeGo<ProjectDTO[]>("wittycode/desktop/service.Workspace.ListProjects"),
    addProject: (localPath: string) =>
      invokeGo<ProjectDTO>("wittycode/desktop/service.Workspace.AddProject", localPath),
    addProjectToWorkspace: (req: { workspaceId: string; localPath: string; createIfMissing: boolean }) =>
      invokeGo<ProjectDTO>("wittycode/desktop/service.Workspace.AddProjectToWorkspace", req),
    removeProject: (projectId: string) =>
      invokeGo<void>("wittycode/desktop/service.Workspace.RemoveProject", projectId),
    removeProjectFromWorkspace: (workspaceId: string, projectId: string) =>
      invokeGo<void>("wittycode/desktop/service.Workspace.RemoveProjectFromWorkspace", workspaceId, projectId),
    listFiles: (projectId: string, maxDepth = 4) =>
      invokeGo<FileTreeNodeDTO[]>("wittycode/desktop/service.Workspace.ListFiles", projectId, maxDepth),
    readFile: (projectId: string, relPath: string) =>
      invokeGo<FileContentDTO>("wittycode/desktop/service.Workspace.ReadFile", projectId, relPath),
    readBinaryFile: (projectId: string, relPath: string) =>
      invokeGo<BinaryFileDTO>("wittycode/desktop/service.Workspace.ReadBinaryFile", projectId, relPath),
    readPickedFile: (absPath: string) =>
      invokeGo<BinaryFileDTO>("wittycode/desktop/service.Workspace.ReadPickedFile", absPath),
    writeFile: (req: { projectId: string; relPath: string; content: string; formatGo: boolean }) =>
      invokeGo<FileSaveDTO>("wittycode/desktop/service.Workspace.WriteFile", req),
    formatContent: (req: { path: string; content: string }) =>
      invokeGo<FormatContentDTO>("wittycode/desktop/service.Workspace.FormatContent", req),
    createEntry: (req: { projectId: string; relPath: string; kind: "file" | "folder" }) =>
      invokeGo<FileTreeNodeDTO>("wittycode/desktop/service.Workspace.CreateEntry", req),
  },
  aaf: {
    probe: () => invokeGo<AafStatusDTO>("wittycode/desktop/aaf.Bridge.Probe"),
    status: () => invokeGo<AafStatusDTO>("wittycode/desktop/aaf.Bridge.Status"),
    setEnabled: (enabled: boolean) =>
      invokeGo<AafStatusDTO>("wittycode/desktop/aaf.Bridge.SetEnabled", enabled),
    setConfig: (mode: string, customPath: string) =>
      invokeGo<AafStatusDTO>("wittycode/desktop/aaf.Bridge.SetConfig", mode, customPath),
  },
};
