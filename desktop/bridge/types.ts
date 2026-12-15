// Strongly-typed Wails v3 desktop contracts mirroring Go core & desktop services.

export type ThemeMode = "light" | "dark" | "system";
export type WorkspaceMode = "standard" | "pro";
export type AccentMode = "fixed" | "aaf";
export type RightPanelTab = "team" | "plan" | "file" | "review" | "browser" | "chat";
export type LanguageCode = "en-US" | "zh-CN";
export type SessionRunState = "idle" | "working" | "asking" | "done" | "error";
export type PermissionMode = "always-ask" | "auto" | "full-access";
export type SessionSortMode = "recent" | "project" | "status";

export interface InterfaceSettings {
  language: LanguageCode;
  theme: ThemeMode;
  fontFamily: string;
  monoFontFamily: string;
  fontSize: number;
  zoom: number;
  panelDensity: number; // Strictly clamped [0.90, 1.00], default 0.92
  backgroundImage: string;
  backgroundOpacity: number; // [0.00, 0.35], default 0.16
  backgroundBlur: number; // [0, 24] px, default 12
  workspaceMode: WorkspaceMode;
  accentMode: AccentMode;
  reducedMotion: boolean;
  leftWidth: number; // Draggable left sidebar width [180, 360]
  rightWidth: number; // Draggable right panel width [380, 720]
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
  kind: "asking" | "approval" | "error";
  title: string;
  body: string;
  code?: string;
  options?: Array<{ id: string; label: string; hint?: string }>;
  selectedOptionId?: string;
  resolved?: "approved" | "revised" | "retried";
}

export interface ChatMessage {
  id: string;
  role: "user" | "assistant";
  authorName: string;
  modelName?: string;
  avatarUrl?: string;
  timestamp: string;
  thoughtSummary?: string;
  thoughtTrace?: string[];
  content: string;
  diff?: DiffAttachment;
  specialCard?: SpecialMessageCard;
  chips?: Array<{ label: string; path?: string; added?: number; removed?: number; kind?: "file" | "doc" | "pass" }>;
  tokens?: number;
  tps?: number;
  attachments?: Array<{ name: string; sizeLabel: string }>;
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
}

export interface SessionSpeed {
  tokensPerSecond: number;
  outputTokens: number;
  modelSeconds: number;
  firstTokenSeconds: number | null;
  generationTokensPerSecond: number | null;
}

export interface SessionRecord {
  id: string;
  title: string;
  project: string;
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
  messages: ChatMessage[];
}

export interface WorkspaceFile {
  path: string;
  name: string;
  project: string;
  kind?: "file" | "folder";
  lang: "go" | "markdown" | "sql";
  added: number;
  removed: number;
  content: string;
  originalContent: string;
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

export interface AgentSeat {
  id: string;
  group: "main" | "coders" | "runners" | "quality-samplers" | "observers" | "verifiers" | (string & {});
  name: string;
  shortCode: string;
  roleLabel: string;
  status: "active" | "running" | "asking" | "error" | "idle";
  activity: string;
  model: string;
  tokensUsed?: number;
  pack: AAFPack;
}

export interface ProviderModelConfig {
  id: string;
  label: string;
  contextWindow?: number;
  maxOutput?: number;
  defaultReasoning?: "" | "Low" | "Medium" | "High";
  supportsImages?: boolean;
  note?: string;
}

export interface ProviderSummary {
  id: string;
  name: string;
  kind: "byok" | "oauth" | "acp";
  apiProtocol?: "openai-chat" | "openai-responses" | "anthropic" | "gemini";
  keyMode?: "env" | "protected" | "none";
  keyHint?: string;
  status: "connected" | "ready" | "missing";
  detail: string;
  baseUrl?: string;
  signedInAccount?: string;
  modelsCount: number;
  enabled: boolean;
  models: ProviderModelConfig[];
}

export type SettingsPageId =
  | "appearance"
  | "providers"
  | "sessions"
  | "fusion"
  | "customization"
  | "memory"
  | "programs"
  | "projects"
  | "connections"
  | "storage"
  | "shortcuts"
  | "about";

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
  // Sessions & Behavior
  defaultModel: string;
  defaultEffort: string;
  defaultPermission: "workspace-write" | "read-only" | "full-access";
  followUpMode: "queue" | "steer";
  compactAuto: boolean;
  compactAt: number; // 50..95
  maskAuto: boolean;
  maskKeep: number; // 0..5
  maskAt: number; // 5..90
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
  globalAgentsMd: string;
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
  storageAutoclean: string[];
  storageUsedMiB: { history: number; dump: number; cache: number; index: number };
  // Model visibility & customizable shortcuts
  hiddenModels: string[];
  shortcuts: ShortcutBinding[];
}
