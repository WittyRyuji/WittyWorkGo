// Strongly-typed Wails v3 desktop contracts mirroring Go core & desktop services.

export type ThemeMode = "light" | "dark" | "system";
export type WorkspaceMode = "standard" | "pro";
export type AccentMode = "fixed" | "aaf";
export type RightPanelTab = string;
export type PreviewFileKind = "code" | "markdown" | "word" | "sheet" | "slides" | "pdf" | "image" | "video";

export type RightPaneModule =
  | { id: "team"; kind: "team"; title: string; closable: false }
  | { id: "chat"; kind: "chat"; title: string; closable: false }
  | { id: "plan"; kind: "plan"; title: string; closable: true }
  | { id: "review"; kind: "review"; title: string; closable: true }
  | {
      id: string;
      kind: "file";
      title: string;
      filePath: string;
      projectId?: string;
      relPath?: string;
      absPath?: string;
      fromChatLink?: boolean;
      highlightLines?: { start: number; end: number };
      fileKind: PreviewFileKind;
      inlineAttachment?: ChatAttachment;
      closable: true;
    }
  | {
      id: string;
      kind: "browser";
      title: string;
      url: string;
      loading?: boolean;
      progress?: number;
      closable: true;
    };

export type SessionBackendKind = "WittyHarness" | "WittyFusion" | "ACP";
export type LanguageCode = "en-US" | "zh-CN";
export type SessionRunState = "idle" | "working" | "asking" | "done" | "error";
export type PermissionMode = "always-ask" | "auto" | "full-access";
export type SessionSortMode = "recent" | "project" | "status" | "manual";

export interface InterfaceSettings {
  language: LanguageCode;
  theme: ThemeMode;
  fontFamily: string;
  monoFontFamily: string;
  fontSize: number;
  zoom: number;
  panelDensity: number; // Strictly clamped [0.90, 1.00], default 0.92
  backgroundImage: string;
  backgroundOpacity: number; // [0.00, 1.00], independent of panelDensity
  backgroundBlur: number; // [0, 24] px, default 12
  workspaceMode: WorkspaceMode;
  accentMode: AccentMode;
  reducedMotion: boolean;
  leftWidth: number; // Draggable left sidebar width [180, 480]
  rightWidth: number; // Draggable right panel width [340, 2400] (dynamically bounded by viewport)
  rightOpen?: boolean; // Persisted right panel expanded/collapsed state (default true)
}

export interface DiffLine {
  oldNo?: number;
  newNo?: number;
  kind: "ctx" | "add" | "del";
  text: string;
}

export interface DiffAttachment {
  id: string;
  path: string;
  lang: string;
  rangeLabel: string;
  added: number;
  removed: number;
  approved: boolean;
  lines: DiffLine[];
}

export interface SpecialMessageCard {
  needsReview?: boolean;
  continueId?: string;
  kind: "asking" | "permission" | "approval" | "error" | "notice";
  callId?: string;
  title: string;
  body: string;
  code?: string;
  command?: string;
  paths?: string[];
  rawInput?: string;
  privateZoneWarning?: boolean;
  disableRemember?: boolean;
  alwaysOnlyWarning?: boolean;
  options?: Array<{ id: string; label: string; hint?: string; kind?: string }>;
  selectedOptionId?: string;
  resolved?: "approved" | "denied" | "revised" | "retried";
  hasAttachments?: boolean;
  canRetryText?: boolean;
  pendingTurn?: boolean;
  pendingTurnId?: string;
}

export interface ComposerContextChip {
  id: string;
  kind: "ask" | "quote";
  filePath: string;
  fileName: string;
  lang: string;
  startLine: number;
  endLine: number;
  snippet: string;
}

export interface VideoFrameAttachment {
  label: string;
  dataUrl: string;
}

export interface ChatAttachment {
  name: string;
  sizeLabel: string;
  mimeType?: string;
  dataUrl?: string;
  frames?: VideoFrameAttachment[];
  previewUrl?: string;
  rawBase64?: string;
  origBytes?: number;
  sourcePath?: string;
  sha256?: string;
  textContent?: string;
  partial?: boolean;
  partialReason?: string;
}

export interface QueuedMessage {
  id: string;
  text: string;
  createdAt: string;
  attachments?: ChatAttachment[];
  contextChips?: ComposerContextChip[];
}

export type ActivityCategory =
  | "read"
  | "edit"
  | "command"
  | "plan"
  | "ask"
  | "memory"
  | "other";

export interface ActivityStep {
  toolIndex?: string;
  chunk?: number;
  id: string;
  kind: "thinking" | "tool";
  category?: ActivityCategory;
  name?: string;
  title: string;
  status: "pending" | "running" | "done" | "error" | "cancelled" | "awaiting_permission";
  startedAt?: number;
  durationMs?: number;
  text?: string;
  input?: string;
  output?: string;
}

export type ChatMessageBlock =
  | {
      id: string;
      kind: "activity";
      steps: ActivityStep[];
      startedAt?: number;
      durationMs?: number;
    }
  | {
      id: string;
      kind: "text";
      content: string;
    };

export interface ChatMessage {
  desktopStream?: string;
  deliveryNo?: number;
  pendingTurnId?: string;
  id: string;
  turnSeq?: number;
  role: "user" | "assistant";
  authorName: string;
  modelName?: string;
  avatarUrl?: string;
  timestamp: string;
  deliveryState?: "sending" | "delivered" | "failed";
  steeringPending?: boolean;
  backendConfirmed?: boolean;
  failed?: boolean;
  goalMode?: boolean;
  goalState?: "active" | "completed" | "failed";
  thoughtSummary?: string;
  thoughtTrace?: string[];
  activitySteps?: ActivityStep[];
  blocks?: ChatMessageBlock[];
  thoughtStartedAt?: number;
  thoughtDurationMs?: number;
  stepIndex?: number;
  stepToolCount?: number;
  content: string;
  incompleteReason?: string;
  diff?: DiffAttachment;
  specialCard?: SpecialMessageCard;
  chips?: Array<{ label: string; path?: string; added?: number; removed?: number; kind?: "file" | "doc" | "pass" }>;
  contextChips?: ComposerContextChip[];
  tokens?: number;
  tps?: number;
  attachments?: ChatAttachment[];
  streaming?: boolean;
}

export interface PlanStepItem {
  id: string;
  text: string;
  state: "completed" | "in_progress" | "pending";
  owner?: string;
}

export interface SessionPlan {
  title: string;
  modeActive: boolean;
  steps: PlanStepItem[];
}

export interface TokenBreakdown {
  input: number;
  output: number;
  cacheWrite: number | null;
  cacheRead: number;
}

export interface SessionUsage extends TokenBreakdown {
  byModel: Record<string, number>;
  modelDetails: Record<string, TokenBreakdown>;
  subInput?: number;
  subOutput?: number;
  subCached?: number;
  subCacheWrite?: number | null;
}

export interface SessionSpeed {
  tokensPerSecond: number;
  outputTokens: number;
  modelSeconds: number;
  firstTokenSeconds: number | null;
  generationTokensPerSecond: number | null;
}

export interface CompactProgress {
  jobId: string;
  phase: string;
  completed: number;
  estimatedTotal: number;
  attempt?: number;
  resumable: boolean;
  reason?: string;
}

export interface SessionRecord {
  desktopStream?: string;
  lastRenderedStream?: string;
  appliedBytes?: number;
  renderGeneration?:number;
  streamSync?: {id:string; failed:boolean};
  activeTurnId?: string;
  children?: string[];
  execution?: {step:number;phase:string;seq:number;epoch:number;retryAt?:number};
  compactProgress?: CompactProgress;
  compactSeq?: number;
  physicalWindow?: number;
  longContextThreshold?: number;
  windowCap?: number;
  id: string;
  title: string;
  project: string;
  projectId?: string;
  pinned?: boolean;
  archived?: boolean;
  turnCount?: number;
  hasMoreHistory?: boolean;
  oldestTurnSeq?: number;
  loadingOlderHistory?: boolean;
  model: string;
  effort: string;
  permissionMode: PermissionMode;
  runState: SessionRunState;
  updatedAgo: string;
  updatedOrder: number;
  subtitle: string;
  contextPercent: number;
  contextUsedTokens: number;
  contextWindowTokens: number;
  lastTps: number;
  contextTokensLabel: string;
  usage: SessionUsage;
  speed: SessionSpeed;
  plan?: SessionPlan;
  runtimeAgents?: AgentSeat[];
  activeGoal?: { text: string; updatedAt?: string } | null;
  queuedMessages?: QueuedMessage[];
  messages: ChatMessage[];
}

export interface WorkspaceFile {
  path: string;
  name: string;
  project: string;
  kind?: "file" | "folder";
  lang: string;
  added: number;
  removed: number;
  content: string;
  originalContent: string;
  savedContent?: string;
  hash?: string;
  encoding?: string;
  hasBom?: boolean;
  readOnly?: boolean;
  isBinary?: boolean;
}

export type AAFMotionState = "idle" | "thinking" | "speaking" | "delegating" | "working";

export interface AAFPack {
  id: string;
  name: string;
  author: string;
  accent: string;
  framing: "full-body" | "half-body";
  alphaBackground: boolean;
  avatarUrl: string; // Empty string => render monochrome anime-girl silhouette placeholder
  stageUrl: string;
  stageKind: "image" | "video";
  motionLabel: string;
  voiceUrl?: string;
  voiceName?: string;
}

export interface AgentTraceStep {
  id: string;
  time: string;
  kind: "thought" | "tool" | "output" | "error" | "asking";
  label: string;
  detail: string;
}

export interface AgentSeat {
  id: string;
  group: "main" | "coders" | "runners" | "quality-samplers" | "observers" | "verifiers" | (string & {});
  name: string;
  mentionHandle?: string;
  shortCode: string;
  roleLabel: string;
  status: "active" | "running" | "asking" | "error" | "idle";
  activity: string;
  model: string;
  tokensUsed?: number;
  usage?: { input: number; output: number; cacheRead: number };
  brief?: string;
  conversationId?: string;
  activeCallId?: string;
  stepCount?: number;
  steps?: AgentTraceStep[];
  pack: AAFPack;
}

export interface ProviderModelConfig {
  id: string;
  nativeId?: string;
  label: string;
  contextWindow?: number;
  longContextThreshold?: number;
  maxOutput?: number;
  efforts?: string[];
  availableEfforts?: string[];
  defaultReasoning?: string;
  supportsImages?: boolean;
  note?: string;
}

export interface ProviderSummary {
  id: string;
  name: string;
  kind: "byok" | "oauth" | "acp";
  apiProtocol?: "openai-chat" | "openai-responses" | "gemini";
  keyMode?: "env" | "protected" | "none";
  keyHint?: string;
  status: "connected" | "ready" | "missing" | "error";
  detail: string;
  errorText?: string;
  signedIn?: boolean;
  baseUrl?: string;
  signedInAccount?: string;
  userCode?: string;
  verifyUrl?: string;
  modelsCount: number;
  enabled: boolean;
  models: ProviderModelConfig[];
}

export type SettingsPageId =
  | "appearance"
  | "providers"
  | "sessions"
  | "fusion"
  | "coding"
  | "customization"
  | "memory"
  | "programs"
  | "projects"
  | "connections"
  | "storage"
  | "shortcuts"
  | "about";

export type CodeHighlightStyleId =
  | "witty-auto"
  | "github"
  | "one-dark"
  | "tokyo-night"
  | "dracula"
  | "nord"
  | "catppuccin"
  | "monokai"
  | "solarized";

export type CustomLanguageBaseGrammar =
  | "c-like"
  | "python"
  | "shell"
  | "yaml"
  | "json"
  | "javascript"
  | "go"
  | "rust"
  | "sql"
  | "html"
  | "css"
  | "markdown";

export interface CustomCodeLanguage {
  id: string;
  name: string;
  extensions: string[];
  baseGrammar: CustomLanguageBaseGrammar;
  lineComment: string;
  keywords: string[];
  types: string[];
  snippets: string[];
}

export interface CodingPrefs {
  autocompleteEnabled: boolean;
  autocompleteOnTyping: boolean;
  autocompleteBufferWords: boolean;
  autocompleteAutoBrackets: boolean;
  tabSize: number;
  highlightStyle: CodeHighlightStyleId;
  customLanguages: CustomCodeLanguage[];
}

export interface ShortcutBinding {
  id: string;
  label: string;
  zhLabel: string;
  keys: string;
  defaultKeys: string;
}

export interface FusionModelSlot {
  model: string;
  effort: string;
}

export interface MemoryNoteItem {
  id: string;
  title: string;
  scope: "global" | "project";
  kind: "preference" | "convention" | "pitfall";
  updatedAgo: string;
  content: string;
  status: "active" | "pending";
}

export interface ProjectFolderItem {
  id: string;
  name: string;
  path: string;
  branch: string;
}

/**
 * Pre-defined frontend <-> Go backend contract for Phase 7 `core/fusion` Team Groups.
 * Mirrors planned Go struct `fusion.GroupSpec` (strictly typed, zero `map[string]any`).
 */
export interface FusionGroupSpec {
  groupId: string;
  name: string;
  accent: string;
  builtin?: boolean;
}

/**
 * Pre-defined frontend <-> Go backend contract for Phase 7 `core/fusion` Sub-Agent Identities.
 * Mirrors planned Go struct `fusion.IdentitySpec`.
 */
export interface FusionRoleBinding {
  roleId: string;
  groupId: string;
  label: string;
  zhLabel: string;
  description?: string;
  systemPrompt?: string;
  tier: "L2" | "L3";
  mode: "pool" | "pinned";
  pinnedModel: string;
  effort: string;
  builtin?: boolean;
}

export interface ConnectionItem {
  id: string;
  kind: "connectors" | "skill" | "plugin" | "hook" | "mcp" | "marketplace";
  name: string;
  source: string;
  description: string;
  enabled: boolean;
  official?: boolean;
  command?: string;
}

export interface RuntimePreferences {
  lattice?: {limitMiB:number; dynamic:boolean; freePercent:number; pressure:number};
  // Default Agent & Session Defaults
  defaultAgentName: string;
  defaultAgentAvatar: string;
  defaultModel: string;
  defaultEffort: string;
  defaultPermission: "ask" | "auto" | "full";
  startupBehavior: "blank-new" | "restore-last";
  lastActiveSessionId: string;
  followUpMode: "queue" | "steer";
  maxImageSide: number;
  maxAttachmentMB: number; // 5..80 (default 20)
  compactAuto: boolean;
  compactAt: number; // 50..95
  maskAuto: boolean;
  maskKeep: number; // 0..5
  useLongContextThreshold: boolean;
  maxStepsEnabled: boolean; // Default OFF (false)
  maxSteps: number;
  maxOpenSessions: number; // 1..16
  reconnectIntervalSec: number;
  reconnectLimit: number;
  soundEnabled: boolean;
  soundQuestion: string;
  soundComplete: string;
  soundError: string;
  // Fusion (L1 Main, L2 Worker Pool, L3 Light Pool, Team Groups & Identity Bindings)
  fusionMain: FusionModelSlot;
  fusionWorkers: FusionModelSlot[];
  fusionLights: FusionModelSlot[];
  fusionGroups: FusionGroupSpec[];
  fusionRoleBindings: FusionRoleBinding[];
  fusionPreference: number; // 0 (Cost) .. 100 (Quality)
  fusionMaxSeconds: number;
  fusionMaxSecondsAdaptive: boolean;
  fusionMinSteps: number;
  fusionMinStepsAdaptive: boolean;
  fusionMaxSteps: number;
  fusionMaxStepsAdaptive: boolean;
  // Customization
  answerLanguage: "auto" | "zh-CN" | "en-US";
  thinkingLanguage: "auto" | "zh-CN" | "en-US";
  personaMd: string;
  globalAgentsMd: string;
  globalAgentsMdCleared?: boolean;
  projectAgentsMd: Record<string, string>;
  // Shared Memory
  memoryEnabled: boolean;
  memoryMuteNotify: boolean;
  memoryEngines: Array<"wittyharness" | "devin" | "factory">;
  memoryRecall: boolean;
  memoryCapture: boolean;
  memoryCurate: boolean;
  memoryNotes: MemoryNoteItem[];
  // External Programs
  factoryMode: "auto" | "custom";
  factoryFound: string;
  factoryPath: string;
  devinMode: "auto" | "custom";
  devinFound: string;
  devinPath: string;
  aafMode: "auto" | "custom";
  aafFound: string;
  aafPath: string;
  ffmpegPath: string;
  antigravityMode: "auto" | "custom";
  antigravityFound: string;
  antigravityPath: string;
  // Projects
  projects: ProjectFolderItem[];
  // Connections / Plugins & MCP
  numberedReply: boolean;
  connections: ConnectionItem[];
  // Storage
  storageMaxGiB: number;
  storageAlertAt: number;
  storageFullPolicy: "stop" | "autoclean";
  storageShares: { history: number; dump: number; cache: number; index: number };
  cleanTempCache: boolean;
  cleanRebuildableIndex: boolean;
  storageUsedMiB: { history: number; dump: number; cache: number; index: number };
  // Pro Coding & Autocomplete
  coding: CodingPrefs;
  // Model visibility, per-model reasoning effort selection & customizable shortcuts
  hiddenModels: string[];
  modelEfforts: Record<string, string>;
  disabledModelEfforts: Record<string, string[]>;
  sessionOrder?: string[];
  shortcuts: ShortcutBinding[];
}
