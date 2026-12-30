import type { DataPart, Delivery } from "./streamDelivery";
// Dual-transport bridge for Wails v3.1.0 native WebView2 IPC and optional --desktop-api dev loopback HTTP/SSE.
import type {
  CodingPrefs,
  CompactProgress,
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
  CAPSULE_COMPACT_START: 3003,
  CAPSULE_COMPACT_DONE: 3004,
  CAPSULE_COMPACT_PROGRESS: 3007,
  HARNESS_STEP: 4001,
  HARNESS_STEERED: 4002,
  HARNESS_STOPPED: 4003,
  HARNESS_RETRY: 4004,
  HARNESS_RETRY_RESUMED: 4005,
  HARNESS_RETRY_EXHAUSTED: 4006,
  HARNESS_FINALIZING: 4007,
  HARNESS_CALL_VALIDATED: 4101,
  HARNESS_RESOURCE_WAITING: 4102,
  HARNESS_RESOURCE_READY: 4103,
  HARNESS_DISPATCHED: 4104,
  HARNESS_NOT_DISPATCHED: 4105,
  HARNESS_RESULT_PAIRED: 4106,
  HARNESS_QUESTION: 4201,
  HARNESS_ANSWERED: 4202,
  HARNESS_QUESTION_CANCELLED: 4203,
  HARNESS_PERMISSION_REQUESTED: 4204,
  HARNESS_PERMISSION_GRANTED: 4205,
  HARNESS_PERMISSION_DENIED: 4206,
  HARNESS_COMPACT_REQUESTED: 4207,
  HARNESS_COMPACT_GRANTED: 4208,
  HARNESS_COMPACT_DENIED: 4209,
  LIBRARY_FREE: 5001,
  LIBRARY_ACQUIRED: 5002,
  LIBRARY_RELEASED: 5003,
  LIBRARY_EXCLUSIVE_ACQUIRED: 5004,
  LIBRARY_SCOPE_REDUCED: 5005,
  LIBRARY_EXCLUSIVE_RELEASED: 5006,
  LIBRARY_REQUESTED: 5101,
  LIBRARY_QUEUED: 5102,
  LIBRARY_AWAKENED: 5103,
  LIBRARY_GRANTED: 5104,
  LIBRARY_RETURNED: 5105,
  LIBRARY_DENIED: 5106,
  LIBRARY_CANCELLED: 5107,
  LIBRARY_TIMED_OUT: 5108,
  LIBRARY_REVOKED: 5109,
  LIBRARY_VERSION_VALIDATED: 5201,
  LIBRARY_VERSION_INVALIDATED: 5202,
  LIBRARY_CREATED: 5203,
  LIBRARY_MODIFIED: 5204,
  LIBRARY_DELETED: 5205,
  LIBRARY_MOVED: 5206,
  LIBRARY_MODE_CHANGED: 5207,
  LIBRARY_CHANGE_RECORDED: 5208,
  LIBRARY_VERSION_CONFLICT: 5301,
  LIBRARY_SCOPE_CONFLICT: 5302,
  LIBRARY_DEADLOCK: 5303,
  LIBRARY_PENDING_REVIEW: 5304,
  LIBRARY_RECONCILED: 5305,
  LIBRARY_INTERRUPTED: 5306,
  LIBRARY_RECOVERING: 5307,
  LIBRARY_RECOVERED: 5308,
  LIBRARY_RECOVERY_FAILED: 5309,
  ROUTER_DECISION: 30001,
  ROUTER_BLOCKED: 30101,
  ROUTER_RESUMED: 30201,
  DRIVE_OBSERVED: 31001,
  DRIVE_REUSED: 31101,
  DRIVE_INVALIDATED: 31201,
  LATTICE_RESIDENT: 32001,
  LATTICE_FLUSHED: 32101,
  LATTICE_PRESSURE: 32201,
  FILE_SYSTEM_OBSERVED: 33001,
  FILE_SYSTEM_DRAINING: 33101,
  FILE_SYSTEM_FAILED: 33201,
} as const;

const registeredKinds = new Set<number>(Object.values(WITTY_KIND));

export function validEventNumber(kind:number) {
  return Number.isInteger(kind) && kind > 0 && kind < 65000;
}

export function isRegisteredEvent(kind:number) {
  return validEventNumber(kind) && registeredKinds.has(kind);
}

export const BACKEND_EVENTS = {
  PART: "witty:data-part",
  RESET: "witty:stream-reset",
  DATA: "witty:data",
  INTERACT: "witty:interact",
  AAF: "witty:aaf",
  AUTH: "witty:auth",
  BROWSER: "witty:browser",
  WINDOW_STATE: "witty:window-state",
} as const;

// ---- Go Service DTOs ------------------------------------------------------

export interface DesktopPrefsDTO {
  lattice?: {limitMiB:number; dynamic:boolean; freePercent:number; pressure:number};
  defaultAgentName?: string;
  defaultAgentAvatar?: string;
  defaultModel: string;
  defaultEffort: string;
  defaultPermission: string;
  startupBehavior?: string;
  lastActiveSessionId?: string;
  followUpMode: string;
  maxImageSide?: number;
  maxAttachmentMB?: number;
  compactAuto: boolean;
  compactAt: number;
  maskAuto: boolean;
  maskKeep: number;
  useLongContextThreshold: boolean;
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
  personaMd?: string;
  globalAgentsMd: string;
  globalAgentsMdCleared?: boolean;
  projectAgentsMd?: Record<string, string>;
  aafEnabled: boolean;
  aafMode: string;
  aafPath: string;
  ffmpegPath?: string;
  storageMaxGiB: number;
  storageAlertAt: number;
  storageFullPolicy: string;
  storageShares: { history: number; dump: number; cache: number; index: number };
  cleanTempCache: boolean;
  cleanRebuildableIndex: boolean;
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
  fullAccessUnlocked?: boolean;
  windowMaximized?: boolean;
  settingsCorrupt?: boolean;
  settingsError?: string;
  settingsBackupPath?: string;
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

export interface MCPServerDTO {
  id: string;
  name: string;
  transport: "stdio" | "http" | "sse" | string;
  enabled: boolean;
  command?: string;
  args?: string[];
  cwd?: string;
  url?: string;
  envKeys?: string[];
  headerKeys?: string[];
  updatedAt?: number;
}

export interface SaveMCPServerReq {
  id?: string;
  name: string;
  transport: "stdio" | "http" | "sse";
  enabled: boolean;
  command?: string;
  args?: string[];
  cwd?: string;
  url?: string;
  env?: Record<string, string>;
  headers?: Record<string, string>;
  keepKeys?: string[];
  keepHeaderKeys?: string[];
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

export interface AafInstalledPackDTO {
  id: string;
  name: string;
  version: string;
  avatarUrl: string;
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
  installedPacks?: AafInstalledPackDTO[];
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
  kind: "word" | "sheet" | "slides" | "pdf" | "image" | "video" | "markdown" | "code";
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
  longContextThreshold?: number;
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
  longContextThreshold?: number;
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
  hash?: string;
  encoding?: string;
  hasBom?: boolean;
  readOnly: boolean;
  isBinary?: boolean;
}

export interface FileSaveDTO {
  bytes: number;
  formatted: boolean;
  content: string;
  hash?: string;
  encoding?: string;
  conflict?: boolean;
  diskContent?: string;
  diskHash?: string;
  diskEncoding?: string;
}

export interface FormatContentDTO {
  content: string;
  formatted: boolean;
  changed: boolean;
  engine: string;
  error?: string;
}

export interface SessionCatalogDTO {
  lastDelivery?: Delivery;
  id: string;
  title: string;
  workspaceId?: string;
  projectId?: string;
  modelId?: string;
  effort?: string;
  permissionMode?: string;
  turnCount: number;
  pinned: boolean;
  archived: boolean;
  runState: string;
  createdAt: number;
  updatedAt: number;
  lastOpenedAt?: number;
}

export interface WindowBlockDTO {
  index?: string;
  brief?: string;
  kind: string;
  text?: string;
  mimeType?: string;
  dataUrl?: string;
  callId?: string;
  toolName?: string;
  args?: string;
  isError?: boolean;
}

export interface SendContextChipDTO {
  kind: string;
  filePath: string;
  startLine: number;
  endLine: number;
  lang: string;
  snippet: string;
}

export interface SendAttachmentDTO {
  name: string;
  mimeType?: string;
  sizeLabel?: string;
  sourcePath?: string;
  rawBase64?: string;
  origBytes?: number;
  sha256?: string;
  dataUrl?: string;
  frames?: Array<{ label: string; dataUrl: string }>;
  textContent?: string;
  partial?: boolean;
  partialReason?: string;
}

export interface SendAckDTO {
  sid: string;
  accepted: boolean;
  retryVersion?: string;
  cancelled?: boolean;
  needsOversizeConfirm?: boolean;
  needsCompactConfirm?: boolean;
  compactVersion?: string;
  oversizeReason?: "tokens" | "bytes";
  estimatedTokens?: number;
  limitTokens?: number;
  estimatedBytes?: number;
  limitBytes?: number;
  largestAttachment?: string;
  largestTokens?: number;
  promptNotices?: string[];
}

export interface ModelUsageDTO {
  inputTokens?: number;
  cachedTokens?: number;
  outputTokens?: number;
  reasoningTokens?: number;
  cacheWriteTokens?: number | null;
  InputTokens?: number;
  CachedTokens?: number;
  OutputTokens?: number;
  ReasoningTokens?: number;
  CacheWriteTokens?: number | null;
}

export interface ProviderUsageDTO {
  InputTokens?: number;
  CachedTokens?: number;
  OutputTokens?: number;
  ReasoningTokens?: number;
  CacheWriteTokens?: number | null;
  ContextUsed?: number;
  ContextWindow?: number;
  subModels?: Record<string, ModelUsageDTO>;
  SubModels?: Record<string, ModelUsageDTO>;
}

export interface WindowTurnDTO {
  turnSeq: number;
  modelId?: string;
  effort?: string;
  status?: string;
  errorText?: string;
  incompleteReason?: string;
  userBlocks?: WindowBlockDTO[];
  assistantBlocks?: WindowBlockDTO[];
  usage?: ProviderUsageDTO;
  createdAt: number;
}

export interface PendingTurnViewDTO {
  needsReview?: boolean;
  continueId?: string;
  pendingTurnId: string;
  turn: WindowTurnDTO;
  hasAttachments: boolean;
  canRetryText: boolean;
}

export interface WindowPageDTO {
  turns: WindowTurnDTO[];
  hasMore: boolean;
  oldestTurnSeq: number;
}

export interface ModelTokenTotalsDTO {
  input: number;
  output: number;
  cached: number;
  cacheWrite: number;
  hasCacheWrite?: boolean;
}

export interface TokenLedgerDTO {
  totalInput: number;
  totalOutput: number;
  totalCached: number;
  totalCacheWrite: number;
  hasCacheWrite?: boolean;
  subInput?: number;
  subOutput?: number;
  subCached?: number;
  subCacheWrite?: number;
  subHasCacheWrite?: boolean;
  byModel?: Record<string, ModelTokenTotalsDTO>;
  seen?: Record<string, ProviderUsageDTO>;
}

export interface SessionDetailDTO {
  children?: string[];
  activeTurnId?: string;
  compactProgress?: CompactProgress;
  physicalWindow?: number;
  effectiveWindow?: number;
  longContextThreshold?: number;
  catalog: SessionCatalogDTO;
  window: WindowPageDTO;
  usage: TokenLedgerDTO;
  activeTurn?: WindowTurnDTO | null;
  pendingTurn?: PendingTurnViewDTO | null;
}

export interface AgentRefDTO {
  sid: string;
  agentId: string;
  turnId: string;
  epoch: number;
}

export interface HarnessTransitionDTO {
  agent: AgentRefDTO;
  sequence: number;
  step: number;
  action: {
    effect: string;
    kind: number;
    index: string;
    id: string;
    reason: string;
    delayNs: number;
  };
}

export interface LibraryEventDTO {
  kind: number;
  agent: AgentRefDTO;
  requestId: string;
  resource: { worktreeId: string; path: string };
}

export interface DataWittyEnvelope {
  delivery?: Delivery;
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
  command?: string;
  paths?: string[];
  rawInput?: string;
  options?: Array<{ id: string; label: string; description?: string; kind?: string }>;
  privateZoneWarning?: boolean;
  disableRemember?: boolean;
  alwaysOnlyWarning?: boolean;
}

export interface BackendEventHandlers {
  onPart?: (part:DataPart)=>void;
  onStreamReset?: ()=>void;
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

const DEV_API_TOKEN_KEY = "wittyworkgo.devapi.token";
const DEV_API_BASE_KEY = "wittyworkgo.devapi.base";

function scrubSensitiveQueryParams(): void {
  if (typeof window === "undefined" || !window.history?.replaceState) return;
  try {
    const url = new URL(window.location.href);
    if (!url.searchParams.has("token")) return;
    url.searchParams.delete("token");
    const clean = `${url.pathname}${url.search}${url.hash}`;
    window.history.replaceState(window.history.state, "", clean);
  } catch {
    // Ignore history API restrictions.
  }
}

export function getDevApiToken(): string {
  if (typeof window === "undefined") return "";
  try {
    const params = new URLSearchParams(window.location.search);
    const fromQuery = params.get("token")?.trim() ?? "";
    if (fromQuery) {
      const apiParam = params.get("api")?.trim() ?? "";
      try {
        sessionStorage.setItem(DEV_API_TOKEN_KEY, fromQuery);
        if (apiParam && isLoopbackUrl(apiParam)) {
          sessionStorage.setItem(DEV_API_BASE_KEY, apiParam.replace(/\/+$/, ""));
        }
      } catch {
        // Ignore sessionStorage restrictions.
      }
      scrubSensitiveQueryParams();
      return fromQuery;
    }
    const stored = sessionStorage.getItem(DEV_API_TOKEN_KEY)?.trim() ?? "";
    if (stored) return stored;
  } catch {
    // Ignore malformed query string.
  }
  return (
    ((import.meta as unknown as { env?: Record<string, string | undefined> }).env
      ?.VITE_DESKTOP_API_TOKEN ?? "").trim()
  );
}

export function getDevApiBase(): string {
  if (typeof window === "undefined") return "";
  try {
    const params = new URLSearchParams(window.location.search);
    const fromQuery = params.get("api")?.trim() ?? "";
    const hasQueryToken = Boolean(params.get("token")?.trim());
    const hasStoredToken = Boolean(sessionStorage.getItem(DEV_API_TOKEN_KEY)?.trim());
    if (fromQuery && isLoopbackUrl(fromQuery) && (hasQueryToken || hasStoredToken)) {
      // Persist token + base and scrub ?token= from address bar/history cleanly.
      if (hasQueryToken) {
        getDevApiToken();
      }
      return fromQuery.replace(/\/+$/, "");
    }
    const storedBase = sessionStorage.getItem(DEV_API_BASE_KEY)?.trim() ?? "";
    if (storedBase && hasStoredToken && isLoopbackUrl(storedBase)) {
      return storedBase.replace(/\/+$/, "");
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
    (trimmed.startsWith("/wallpaper/") ||
      trimmed.startsWith("/avatar/") ||
      trimmed.startsWith("/aaf-pack/")) &&
    detectTransportMode() === "dev-api"
  ) {
    const tok = getDevApiToken();
    const suffix = tok ? `?token=${encodeURIComponent(tok)}` : "";
    return `${getDevApiBase()}${trimmed}${suffix}`;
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
      .catch(() => {
        // Clear cached rejected promise so subsequent retries can succeed once runtime is ready.
        wailsRuntimePromise = null;
        return null;
      });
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
  return invokeGoWithOptions<T>(fqn, {}, ...args);
}

async function invokeGoWithOptions<T>(
  fqn: string,
  opts: { devConfirmed?: boolean },
  ...args: unknown[]
): Promise<T> {
  const mode = detectTransportMode();
  if (mode === "mock") {
    throw new Error(`No live Go backend active for ${fqn}`);
  }
  if (mode === "dev-api") {
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    const tok = getDevApiToken();
    if (tok) {
      headers.Authorization = `Bearer ${tok}`;
    }
    if (opts.devConfirmed) {
      headers["X-Witty-Confirmed"] = "1";
    }
    const resp = await fetch(`${getDevApiBase()}/api/call`, {
      method: "POST",
      headers,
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

type EarlyWailsDispatchListener = (ev: { name: string; data?: unknown; sender?: string }) => void;

let wailsEarlyHookInstalled = false;
const wailsEarlyListeners = new Set<EarlyWailsDispatchListener>();

function ensureWailsEarlyDispatchHook(): void {
  if (wailsEarlyHookInstalled || typeof window === "undefined") return;
  const w = window as WailsInternalWindow;
  w._wails = w._wails || {};
  const origDispatch = w._wails.dispatchWailsEvent;
  w._wails.dispatchWailsEvent = (ev: { name: string; data?: unknown; sender?: string }) => {
    origDispatch?.(ev);
    for (const listener of wailsEarlyListeners) {
      try {
        listener(ev);
      } catch {
        // Isolate subscriber exceptions so sibling listeners always receive the frame.
      }
    }
  };
  wailsEarlyHookInstalled = true;
}

export function subscribeBackendEvents(handlers: BackendEventHandlers): () => void {
  const mode = detectTransportMode();
  if (mode === "mock") {
    return () => {};
  }

  const route = (name: string, data: unknown) => {
    if (name === BACKEND_EVENTS.DATA && handlers.onData && data) {
      handlers.onData(data as DataWittyEnvelope);
    } else if(name===BACKEND_EVENTS.PART && data){
      handlers.onPart?.(data as DataPart);
    } else if(name===BACKEND_EVENTS.RESET){
      handlers.onStreamReset?.();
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
    const tok = getDevApiToken();
    const qs = tok ? `?token=${encodeURIComponent(tok)}` : "";
    const es = new EventSource(`${getDevApiBase()}/api/events${qs}`);
    let connected = false;
    es.onopen=()=>{if(connected)handlers.onStreamReset?.();connected=true};
    es.onerror=()=>handlers.onStreamReset?.();
    es.onmessage = (ev) => {
      try {
        const parsed = JSON.parse(ev.data) as { name?: string; data?: unknown };
        if (parsed.name) {
          route(parsed.name, parsed.data);
        }
      } catch {
        handlers.onStreamReset?.();
      }
    };
    return () => { es.onopen=null;es.onerror=null;es.onmessage=null;es.close(); };
  }

  // Native Wails v3 mode: use a single singleton Set dispatcher for early frames (no nested wrapper leaks)
  // and switch cleanly to official Events.On once /wails/runtime.js resolves.
  let disposed = false;
  const cleanups: Array<() => void> = [];
  let usingOfficialEvents = false;

  ensureWailsEarlyDispatchHook();
  const earlyListener: EarlyWailsDispatchListener = (ev) => {
    if (!usingOfficialEvents && !disposed && ev?.name) {
      route(ev.name, ev.data);
    }
  };
  wailsEarlyListeners.add(earlyListener);

  void ensureWailsRuntime().then((rt) => {
    if (disposed || !rt?.Events?.On) return;
    usingOfficialEvents = true;
    wailsEarlyListeners.delete(earlyListener);
    for (const evName of Object.values(BACKEND_EVENTS)) {
      const off = rt.Events.On(evName, (ev) => {
        if (!disposed) route(ev.name, ev.data);
      });
      cleanups.push(off);
    }
  });

  return () => {
    disposed = true;
    wailsEarlyListeners.delete(earlyListener);
    for (const fn of cleanups) {
      try {
        fn();
      } catch {
        // Ignore teardown errors.
      }
    }
  };
}

async function invokePathWithDevConfirm<T>(
  fqn: string,
  promptMessage: string,
  ...args: unknown[]
): Promise<T> {
  if (detectTransportMode() === "dev-api") {
    const confirmed = typeof window !== "undefined" ? window.confirm(promptMessage) : false;
    if (!confirmed) {
      throw new Error("Operation cancelled by user.");
    }
    return invokeGoWithOptions<T>(fqn, { devConfirmed: true }, ...args);
  }
  return invokeGo<T>(fqn, ...args);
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
    openLocalPath: (path: string) =>
      invokeGo<void>("wittycode/desktop/service.Window.OpenLocalPath", path),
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
    resetCorruptSettings: () =>
      invokeGo<BootstrapDTO>("wittycode/desktop/service.Settings.ResetCorruptSettings"),
    memoryStats: () => invokeGo<{limit:number;used:number;pressure:boolean}>("wittycode/desktop/service.Settings.MemoryStats"),
    runtimePrefs: () =>
      invokeGo<DesktopPrefsDTO>("wittycode/desktop/service.Settings.RuntimePrefs"),
    updateRuntimePrefs: (prefs: DesktopPrefsDTO) =>
      invokeGo<DesktopPrefsDTO>("wittycode/desktop/service.Settings.UpdateRuntimePrefs", prefs),
    importWallpaper: (srcPath: string) =>
      invokePathWithDevConfirm<WallpaperDTO>(
        "wittycode/desktop/service.Settings.ImportWallpaper",
        `Allow WittyWorkGo to import this local image?\n\n${srcPath}`,
        srcPath,
      ),
    clearWallpaper: () =>
      invokeGo<InterfaceSettings>("wittycode/desktop/service.Settings.ClearWallpaper"),
    importAvatar: (srcPath: string) =>
      invokePathWithDevConfirm<WallpaperDTO>(
        "wittycode/desktop/service.Settings.ImportAvatar",
        `Allow WittyWorkGo to import this local image?\n\n${srcPath}`,
        srcPath,
      ),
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
    listMcpServers: () =>
      invokeGo<MCPServerDTO[]>("wittycode/desktop/service.Settings.ListMCPServers"),
    saveMcpServer: (req: SaveMCPServerReq) =>
      invokeGo<MCPServerDTO>("wittycode/desktop/service.Settings.SaveMCPServer", req),
    deleteMcpServer: (id: string) =>
      invokeGo<void>("wittycode/desktop/service.Settings.DeleteMCPServer", id),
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
    create: (req: {
      title?: string;
      workspaceId?: string;
      projectId?: string;
      modelId: string;
      effort?: string;
      permissionMode?: string;
      contextWindow?: number;
    }) => invokeGo<SessionDetailDTO>("wittycode/desktop/service.Session.Create", req),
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
    selectModel: (req: {
      sid: string;
      modelId: string;
      origin?: string;
      effort?: string;
      contextWindow?: number;
      permissionMode?: string;
    }) => invokeGo<void>("wittycode/desktop/service.Session.SelectModel", req),
    send: (req: {
      sid: string;
      text: string;
      clientMessageId?: string;
      attachments?: SendAttachmentDTO[];
      contextChips?: SendContextChipDTO[];
      maxImageSide?: number;
      workingDir?: string;
      modelId?: string;
      sessionModelId?: string;
      effort?: string;
      permissionMode?: string;
      compactAuto?: boolean;
      compactAt?: number;
      compactVersion?: string;
      forceSend?: boolean;
    }) => invokeGo<SendAckDTO>("wittycode/desktop/service.Session.Send", req),
    childWindow: (root:string,sid:string) => invokeGo<WindowPageDTO>("wittycode/desktop/service.Session.ChildWindow",{root,sid}),
    continueTurn: (sid:string,continueId:string) => invokeGo<SendAckDTO>("wittycode/desktop/service.Session.Continue",{sid,continueId}),
    steer: (req: {
      intent?: "steer" | "queue";
      targetTurn?: string;
      sid: string;
      text: string;
      clientMessageId?: string;
      attachments?: SendAttachmentDTO[];
      contextChips?: SendContextChipDTO[];
      maxImageSide?: number;
      workingDir?: string;
      modelId?: string;
      sessionModelId?: string;
      effort?: string;
      permissionMode?: string;
      compactAuto?: boolean;
      compactAt?: number;
      compactVersion?: string;
      forceSend?: boolean;
    }) => invokeGo<SendAckDTO>("wittycode/desktop/service.Session.Steer", req),
    retry: (req: {
      sid: string;
      pendingTurnId: string;
      stripAttachments?: boolean;
      forceSend?: boolean;
      retryVersion?: string;
      modelId?: string;
      sessionModelId?: string;
      effort?: string;
      permissionMode?: string;
      compactAuto?: boolean;
      compactAt?: number;
      compactVersion?: string;
      maxImageSide?: number;
    }) => invokeGo<SendAckDTO>("wittycode/desktop/service.Session.Retry", req),
    compact: (req: {
      sid: string;
      modelId?: string;
      effort?: string;
    }) =>
      invokeGo<{
        sid: string;
        compacted: boolean;
        tokensBefore: number;
        tokensAfter: number;
        activeMessages: number;
      }>("wittycode/desktop/service.Session.Compact", req),
    cancel: (sid: string, pendingClientIds?: string[]) =>
      invokeGo<{ sid: string; unsentSteerIds: string[] }>(
        "wittycode/desktop/service.Session.Cancel",
        sid,
        pendingClientIds ?? [],
      ),
    resolveInteraction: (req: {
      sid: string;
      callId: string;
      action: string;
      optionId?: string;
      scope?: "once" | "session" | "all_projects";
      answers?: Record<string, string>;
    }) => invokeGo<void>("wittycode/desktop/service.Session.ResolveInteraction", req),
    isFullAccessUnlocked: () =>
      invokeGo<boolean>("wittycode/desktop/service.Session.IsFullAccessUnlocked"),
    unlockFullAccess: () =>
      invokeGo<void>("wittycode/desktop/service.Session.UnlockFullAccess"),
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
      invokePathWithDevConfirm<ProjectDTO>(
        "wittycode/desktop/service.Workspace.AddProject",
        `Allow WittyWorkGo to mount and access this directory?\n\n${localPath}`,
        localPath,
      ),
    addProjectToWorkspace: (req: { workspaceId: string; localPath: string; createIfMissing: boolean }) =>
      invokePathWithDevConfirm<ProjectDTO>(
        "wittycode/desktop/service.Workspace.AddProjectToWorkspace",
        `Allow WittyWorkGo to mount and access this directory?\n\n${req.localPath}`,
        req,
      ),
    removeProject: (projectId: string) =>
      invokeGo<void>("wittycode/desktop/service.Workspace.RemoveProject", projectId),
    removeProjectFromWorkspace: (workspaceId: string, projectId: string) =>
      invokeGo<void>("wittycode/desktop/service.Workspace.RemoveProjectFromWorkspace", workspaceId, projectId),
    listFiles: (projectId: string, maxDepth = 4) =>
      invokeGo<FileTreeNodeDTO[]>("wittycode/desktop/service.Workspace.ListFiles", projectId, maxDepth),
    readFile: (projectId: string, relPath: string) =>
      invokeGo<FileContentDTO>("wittycode/desktop/service.Workspace.ReadFile", projectId, relPath),
    readFileWithEncoding: (projectId: string, relPath: string, encoding: string) =>
      invokeGo<FileContentDTO>(
        "wittycode/desktop/service.Workspace.ReadFileWithEncoding",
        projectId,
        relPath,
        encoding,
      ),
    readBinaryFile: (projectId: string, relPath: string) =>
      invokeGo<BinaryFileDTO>("wittycode/desktop/service.Workspace.ReadBinaryFile", projectId, relPath),
    readPickedFile: (absPath: string) =>
      invokeGo<BinaryFileDTO>("wittycode/desktop/service.Workspace.ReadPickedFile", absPath),
    readChatLinkFile: (absPath: string) =>
      invokeGo<BinaryFileDTO>("wittycode/desktop/service.Workspace.ReadChatLinkFile", absPath),
    writeFile: (req: {
      projectId: string;
      relPath: string;
      content: string;
      expectedHash?: string;
      encoding?: string;
      formatGo: boolean;
    }) => invokeGo<FileSaveDTO>("wittycode/desktop/service.Workspace.WriteFile", req),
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
