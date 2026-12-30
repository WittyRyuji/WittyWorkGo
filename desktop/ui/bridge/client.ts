// Typed Wails v3 bridge adapter with seamless standalone browser review fallback.
import type {
  AgentSeat,
  InterfaceSettings,
  PermissionMode,
  RuntimePreferences,
  SessionRecord,
} from "./types";

export {
  BACKEND_EVENTS,
  WITTY_KIND,
  desktopApi,
  detectTransportMode,
  ensureWailsRuntime,
  getDevApiBase,
  invokeGo,
  isLiveBackend,
  resolveAssetUrl,
  subscribeBackendEvents,
} from "./events";
export type {
  AafStatusDTO,
  AcpProfileStatusDTO,
  AuthProgressDTO,
  BinaryFileDTO,
  BootstrapDTO,
  BrowserEventDTO,
  DataWittyEnvelope,
  DesktopPrefsDTO,
  EmbeddedBrowserSyncReq,
  FileContentDTO,
  FileSaveDTO,
  FileTreeNodeDTO,
  FormatContentDTO,
  InteractionEventDTO,
  ModelCatalogDTO,
  OnlineSkillDTO,
  ProjectDTO,
  ProviderSummaryDTO,
  SessionCatalogDTO,
  SessionDetailDTO,
  StorageStatsDTO,
  TransportMode,
  UpdateStatusDTO,
  WebProbeDTO,
  WorkspaceDTO,
} from "./events";

const STORAGE_KEY = "wittyworkgo.desktop.interface.v1";
const RUNTIME_STORAGE_KEY = "wittyworkgo.desktop.runtime.v4";

export const DEFAULT_SETTINGS: InterfaceSettings = {
  language: "en-US",
  theme: "light",
  fontFamily: "",
  monoFontFamily: "",
  fontSize: 14,
  zoom: 1.0,
  panelDensity: 0.92,
  backgroundImage: "",
  backgroundOpacity: 0.18,
  backgroundBlur: 12,
  workspaceMode: "standard",
  accentMode: "fixed",
  reducedMotion: false,
  leftWidth: 232,
  rightWidth: 440,
  rightOpen: true,
};

export function normalizeSettings(raw: Partial<InterfaceSettings>): InterfaceSettings {
  const merged: InterfaceSettings = { ...DEFAULT_SETTINGS, ...raw };
  merged.panelDensity = Math.min(1.0, Math.max(0.90, Number(merged.panelDensity) || 0.92));
  merged.backgroundOpacity = Math.min(1.0, Math.max(0.0, Number(merged.backgroundOpacity) || 0));
  merged.backgroundBlur = Math.min(24, Math.max(0, Math.round(Number(merged.backgroundBlur) || 0)));
  merged.fontSize = Math.min(22, Math.max(12, Math.round(Number(merged.fontSize) || 14)));
  merged.zoom = Math.min(1.5, Math.max(0.8, Number(merged.zoom) || 1.0));
  merged.leftWidth = Math.min(480, Math.max(180, Math.round(Number(merged.leftWidth) || 232)));
  merged.rightWidth = Math.min(2400, Math.max(340, Math.round(Number(merged.rightWidth) || 440)));
  merged.rightOpen = merged.rightOpen !== false;
  if (merged.language !== "en-US" && merged.language !== "zh-CN") {
    merged.language = "en-US";
  }
  return merged;
}

export function loadLocalSettings(): InterfaceSettings {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_SETTINGS;
    return normalizeSettings(JSON.parse(raw) as Partial<InterfaceSettings>);
  } catch {
    return DEFAULT_SETTINGS;
  }
}

export function saveLocalSettings(next: InterfaceSettings): InterfaceSettings {
  const clean = normalizeSettings(next);
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(clean));
  } catch {
    // Ignore storage quota errors (e.g., large inline data URLs in browser preview).
  }
  return clean;
}

export const DEFAULT_CODING_PREFS: RuntimePreferences["coding"] = {
  autocompleteEnabled: true,
  autocompleteOnTyping: true,
  autocompleteBufferWords: true,
  autocompleteAutoBrackets: true,
  tabSize: 2,
  highlightStyle: "witty-auto",
  customLanguages: [],
};

export const DEFAULT_RUNTIME_PREFS: RuntimePreferences = {
  defaultAgentName: "Iris",
  defaultAgentAvatar: "./image/iris_closeup.png",
  defaultModel: "Gemini 4",
  defaultEffort: "High",
  defaultPermission: "auto",
  startupBehavior: "blank-new",
  lastActiveSessionId: "",
  followUpMode: "queue",
  maxImageSide: 2048,
  maxAttachmentMB: 20,
  compactAuto: true,
  compactAt: 85,
  maskAuto: true,
  maskKeep: 1,
  useLongContextThreshold: false,
  maxStepsEnabled: false,
  maxSteps: 80,
  maxOpenSessions: 8,
  reconnectIntervalSec: 5,
  reconnectLimit: 3,
  lattice: {limitMiB:128,dynamic:false,freePercent:10,pressure:85},
  soundEnabled: true,
  soundQuestion: "./sound/question.wav",
  soundComplete: "./sound/complete.wav",
  soundError: "./sound/error.wav",
  fusionMain: { model: "Gemini 4", effort: "High" },
  fusionWorkers: [
    { model: "Grok 4", effort: "Medium" },
    { model: "GPT-5", effort: "Medium" },
  ],
  fusionLights: [{ model: "Gemini 4 Flash", effort: "Low" }],
  fusionGroups: [
    { groupId: "coders", name: "Coders", accent: "#1A73E8", builtin: true },
    { groupId: "runners", name: "Runners", accent: "#10A37F", builtin: true },
    { groupId: "quality-samplers", name: "QualitySamplers", accent: "#7C3AED", builtin: true },
    { groupId: "observers", name: "Observers", accent: "#0E7C7B", builtin: true },
  ],
  fusionRoleBindings: [
    {
      roleId: "coder",
      groupId: "coders",
      label: "Coder",
      zhLabel: "Coder",
      description: "Implementation & surgical refactoring",
      systemPrompt: "Implement focused, idiomatic changes adhering strictly to project engineering guidelines.",
      tier: "L2",
      mode: "pool",
      pinnedModel: "GPT-5",
      effort: "High",
      builtin: true,
    },
    {
      roleId: "runner",
      groupId: "runners",
      label: "Runner",
      zhLabel: "Runner",
      description: "Build, test & runtime verification",
      systemPrompt: "Execute build, test, and runtime checks faithfully and report exact command evidence.",
      tier: "L2",
      mode: "pinned",
      pinnedModel: "GPT-5",
      effort: "Medium",
      builtin: true,
    },
    {
      roleId: "quality-sampler",
      groupId: "quality-samplers",
      label: "QualitySampler",
      zhLabel: "QualitySampler",
      description: "Independent diff & contract audit",
      systemPrompt: "Audit diffs independently for edge cases, regressions, and boundary contract violations.",
      tier: "L2",
      mode: "pool",
      pinnedModel: "Gemini 4",
      effort: "High",
      builtin: true,
    },
    {
      roleId: "observer",
      groupId: "observers",
      label: "Observer",
      zhLabel: "Observer",
      description: "Telemetry watch & lightweight lookup",
      systemPrompt: "Monitor long-running logs, gather read-only context, and distill concise status updates.",
      tier: "L3",
      mode: "pool",
      pinnedModel: "Gemini 4 Flash",
      effort: "Low",
      builtin: true,
    },
  ],
  fusionPreference: 65,
  fusionMaxSeconds: 600,
  fusionMaxSecondsAdaptive: true,
  fusionMinSteps: 4,
  fusionMinStepsAdaptive: true,
  fusionMaxSteps: 40,
  fusionMaxStepsAdaptive: true,
  answerLanguage: "auto",
  thinkingLanguage: "auto",
  personaMd: "",
  globalAgentsMd: `# AGENTS.md — Global WittyWorkGo Rules\n\n- Reply concisely and verify architectural claims with real evidence.\n- Keep main clean; isolate non-trivial work in feature branches or git worktrees.\n`,
  globalAgentsMdCleared: false,
  projectAgentsMd: {
    WittyWorkGo: `# WittyWorkGo Project Rules\n\n- Strictly CGO_ENABLED=0 pure Go dependencies.\n- Every exported/unexported Go declaration carries bilingual doc comments (English above, Chinese below).\n`,
  },
  memoryEnabled: true,
  memoryMuteNotify: false,
  memoryEngines: ["wittyharness", "devin"],
  memoryRecall: true,
  memoryCapture: true,
  memoryCurate: false,
  memoryNotes: [
    {
      id: "mem-1",
      title: "Pure-Go Windows CGO_ENABLED=0 Desktop Constraint",
      scope: "project",
      kind: "convention",
      updatedAgo: "2h ago",
      content: "Phase 3 Wails v3 desktop build targets Windows with CGO_ENABLED=0 using WebView2Loader DLL bindings.",
      status: "active",
    },
    {
      id: "mem-2",
      title: "Panel Surface Density Floor >= 90%",
      scope: "global",
      kind: "preference",
      updatedAgo: "1h ago",
      content: "Keep frosted panel density strictly clamped in [0.90, 1.00] over custom wallpapers for sharp legibility.",
      status: "active",
    },
    {
      id: "mem-3",
      title: "Shiki JS Regex Engine (Zero WASM)",
      scope: "project",
      kind: "pitfall",
      updatedAgo: "35m ago",
      content: "Use shiki/core + createJavaScriptRegexEngine with 13 curated languages to prevent bundling 200+ grammars.",
      status: "pending",
    },
  ],
  factoryMode: "auto",
  factoryFound: "",
  factoryPath: "",
  devinMode: "auto",
  devinFound: "C:\\Program Files\\Devin\\devin.exe",
  devinPath: "",
  aafMode: "auto",
  aafFound: "C:\\Users\\Ryuji\\AppData\\Local\\AAF\\runtime.json",
  aafPath: "",
  ffmpegPath: "",
  antigravityMode: "auto",
  antigravityFound: "C:\\Users\\Ryuji\\.local\\bin\\agy.exe",
  antigravityPath: "",
  projects: [
    {
      id: "proj-wwg",
      name: "WittyWorkGo",
      path: "D:\\Development\\WittyWorkGo",
      branch: "dev",
    },
    {
      id: "proj-aaf",
      name: "AgentAvatarFramework",
      path: "D:\\Development\\AgentAvatarFramework",
      branch: "main",
    },
  ],
  numberedReply: false,
  connections: [
    {
      id: "conn-github",
      kind: "connectors",
      name: "GitHub Repository Bridge",
      source: "Built-in · Official WittyLoong",
      description: "Read issues, pull requests, and workflow runs via authenticated gh CLI.",
      enabled: true,
      official: true,
    },
    {
      id: "conn-gws",
      kind: "connectors",
      name: "Google Workspace (Read-Only)",
      source: "Community OAuth Connector",
      description: "Search Drive docs, Gmail threads, and Calendar schedules with read-only scope.",
      enabled: false,
      official: false,
    },
    {
      id: "conn-skill-numbered",
      kind: "skill",
      name: "numbered-reply",
      source: "Built-in · Official WittyLoong",
      description: "Automatically numbers multi-choice follow-up questions for rapid single-digit replies.",
      enabled: true,
      official: true,
    },
    {
      id: "conn-skill-diff",
      kind: "skill",
      name: "summarize-diff",
      source: "DataLocal\\cache\\skill\\summarize-diff\\SKILL.md",
      description: "Concise structured diff audit with risk flags and test verification.",
      enabled: true,
      official: false,
    },
    {
      id: "conn-plugin-iris",
      kind: "plugin",
      name: "iris-aaf-pack",
      source: "Built-in · Official WittyLoong",
      description: "Official Open Agent Avatar Framework full-body pack for Iris.",
      enabled: true,
      official: true,
    },
    {
      id: "conn-plugin-custom",
      kind: "plugin",
      name: "tokyo-noir-voice-pack",
      source: "DataLocal\\avatar\\tokyo-noir\\manifest.json",
      description: "Third-party ambient sound and motion bundle imported from community zip.",
      enabled: false,
      official: false,
    },
    {
      id: "conn-hook-pretool",
      kind: "hook",
      name: "pre-tool-safety-guard",
      source: "Built-in · Official WittyLoong",
      description: "Guards destructive shell commands prior to tool execution.",
      enabled: true,
      official: true,
    },
    {
      id: "conn-hook-lint",
      kind: "hook",
      name: "post-edit-gofmt",
      source: "DataLocal\\hooks\\post_edit_gofmt.json",
      description: "Runs gofmt automatically after edits inside Go packages.",
      enabled: true,
      official: false,
    },
  ],
  storageMaxGiB: 8,
  storageAlertAt: 80,
  storageFullPolicy: "stop",
  storageShares: { history: 60, dump: 15, cache: 15, index: 10 },
  cleanTempCache: true,
  cleanRebuildableIndex: true,
  storageUsedMiB: { history: 312, dump: 68, cache: 44, index: 12 },
  hiddenModels: [],
  modelEfforts: {},
  disabledModelEfforts: {},
  coding: DEFAULT_CODING_PREFS,
  shortcuts: [
    { id: "send", label: "Send message (queue / steer while running)", zhLabel: "发送消息（运行中排队或引导）", keys: "Enter", defaultKeys: "Enter" },
    { id: "alt-send", label: "Alternate queue / steer send", zhLabel: "运行中使用另一种发送方式", keys: "Ctrl+Enter", defaultKeys: "Ctrl+Enter" },
    { id: "newline", label: "Insert newline in composer", zhLabel: "输入框换行", keys: "Shift+Enter", defaultKeys: "Shift+Enter" },
    { id: "stop", label: "Stop active turn / close overlay", zhLabel: "停止当前任务 / 关闭弹窗", keys: "Esc", defaultKeys: "Esc" },
    { id: "palette", label: "Open Command Palette", zhLabel: "打开全局命令面板", keys: "Ctrl+K", defaultKeys: "Ctrl+K" },
    { id: "right-panel", label: "Toggle Right Panel", zhLabel: "折叠 / 展开右侧栏", keys: "Ctrl+\\", defaultKeys: "Ctrl+\\" },
    { id: "settings", label: "Open Settings", zhLabel: "打开设置中心", keys: "Ctrl+,", defaultKeys: "Ctrl+," },
    { id: "new-tab", label: "New session tab", zhLabel: "新建会话标签页", keys: "Ctrl+N", defaultKeys: "Ctrl+N" },
    { id: "close-tab", label: "Close active session tab", zhLabel: "关闭当前会话标签页", keys: "Ctrl+W", defaultKeys: "Ctrl+W" },
  ],
};

export const CLEAN_MAIN_AGENT: AgentSeat = {
  id: "main",
  group: "main",
  name: "Iris",
  shortCode: "IR",
  roleLabel: "Main Orchestrator",
  status: "idle",
  activity: "Standby",
  model: "",
  tokensUsed: 0,
  pack: {
    id: "iris-default",
    name: "Iris Default",
    author: "WittyWorkGo",
    accent: "#6C8EE8",
    framing: "full-body",
    alphaBackground: true,
    avatarUrl: "./image/iris_closeup.png",
    stageUrl: "",
    stageKind: "image",
    motionLabel: "Standby",
  },
};

export const DEFAULT_GLOBAL_AGENTS_MD = `# Global AGENTS.md — Engineering Principles

## How You Think
- **First Principles & Dialectics**: Cut past cargo-cult habits to underlying mechanics; weigh competing trade-offs and second-order consequences before committing to a design.
- **Evidence Over Guesswork**: Hypotheses are welcome, bluffing is not. Verify claims with real commands, tests, docs, or runtime output—and state plainly whenever something cannot be proven.
- **Self-Pushing Grit**: Do not fold at the first snag. Dig to root causes, test viable paths, and carry changes cleanly across the finish line.
- **Forward-Looking, Not Over-Defensive**: Build for clean evolution without paranoid boilerplate or artificial paralysis.

## How We Work
- **Design Before Building**: Align on architecture, interfaces, and module boundaries before implementing new subsystems or refactoring core seams.
- **Read Lean, Write What Compounds**: Inspect targeted context first and expand only what the task needs; distill durable architectural decisions and non-obvious root causes into repo documentation.
- **Respect Boundaries**: Never mutate adjacent unrelated repositories or real user data directories during tests; always isolate test fixtures in temporary directories.
- **Git Craft**: Keep main clean and releasable, develop on feature/dev branches, isolate parallel work cleanly, and never commit, push, or rewrite shared history without explicit approval.
`;

export const CLEAN_RUNTIME_PREFS: RuntimePreferences = {
  ...DEFAULT_RUNTIME_PREFS,
  defaultAgentName: "Iris",
  defaultAgentAvatar: "",
  defaultModel: "",
  defaultEffort: "medium",
  soundQuestion: "./sound/question.wav",
  soundComplete: "./sound/complete.wav",
  soundError: "./sound/error.wav",
  fusionMain: { model: "", effort: "high" },
  fusionWorkers: [],
  fusionLights: [],
  fusionRoleBindings: DEFAULT_RUNTIME_PREFS.fusionRoleBindings.map((r) => ({
    ...r,
    mode: "pool",
    pinnedModel: "",
    effort: r.effort.toLowerCase(),
  })),
  personaMd: "",
  globalAgentsMd: DEFAULT_GLOBAL_AGENTS_MD,
  globalAgentsMdCleared: false,
  projectAgentsMd: {},
  memoryNotes: [],
  factoryFound: "",
  devinFound: "",
  aafFound: "",
  antigravityFound: "",
  projects: [],
  connections: [],
  storageUsedMiB: { history: 0, dump: 0, cache: 0, index: 0 },
  hiddenModels: [],
  modelEfforts: {},
  disabledModelEfforts: {},
};

export function createCleanSession(
  model = "",
  effort = "medium",
  project = "",
  title = "New Conversation",
  permissionMode: PermissionMode = "auto",
): SessionRecord {
  return {
    id: "draft-session",
    title,
    project,
    model,
    effort,
    permissionMode,
    runState: "idle",
    updatedAgo: "now",
    updatedOrder: 0,
    subtitle: model ? `${model}${project ? ` · ${project}` : ""}` : "Select a model to begin",
    contextPercent: 0,
    contextUsedTokens: 0,
    contextWindowTokens: 0,
    lastTps: 0,
    contextTokensLabel: "0%",
    usage: {
      input: 0,
      output: 0,
      cacheWrite: null,
      cacheRead: 0,
      byModel: {},
      modelDetails: {},
    },
    speed: {
      tokensPerSecond: 0,
      outputTokens: 0,
      modelSeconds: 0,
      firstTokenSeconds: null,
      generationTokensPerSecond: null,
    },
    messages: [],
  };
}

export function loadRuntimePrefs(): RuntimePreferences {
  try {
    const raw = localStorage.getItem(RUNTIME_STORAGE_KEY);
    if (!raw) return DEFAULT_RUNTIME_PREFS;
    const parsed = JSON.parse(raw) as Partial<RuntimePreferences>;
    const defaultGroupByRole: Record<string, string> = {
      coder: "coders",
      runner: "runners",
      "quality-sampler": "quality-samplers",
      observer: "observers",
    };
    const mergedGroups = parsed.fusionGroups?.length
      ? parsed.fusionGroups
      : DEFAULT_RUNTIME_PREFS.fusionGroups;
    const mergedRoleBindings = parsed.fusionRoleBindings?.length
      ? parsed.fusionRoleBindings.map((r) => {
          const def = DEFAULT_RUNTIME_PREFS.fusionRoleBindings.find((d) => d.roleId === r.roleId);
          return {
            ...def,
            ...r,
            groupId: r.groupId || defaultGroupByRole[r.roleId] || "coders",
            label: def?.builtin ? def.label : r.label,
            zhLabel: def?.builtin ? def.zhLabel : r.zhLabel || r.label,
            description: r.description ?? def?.description ?? "",
            systemPrompt: r.systemPrompt ?? def?.systemPrompt ?? "",
            builtin: r.builtin ?? Boolean(def?.builtin),
          };
        })
      : DEFAULT_RUNTIME_PREFS.fusionRoleBindings;
    return {
      ...DEFAULT_RUNTIME_PREFS,
      ...parsed,
      fusionGroups: mergedGroups,
      fusionRoleBindings: mergedRoleBindings,
      connections: parsed.connections?.length
        ? parsed.connections
        : DEFAULT_RUNTIME_PREFS.connections,
      shortcuts: parsed.shortcuts?.length
        ? parsed.shortcuts
        : DEFAULT_RUNTIME_PREFS.shortcuts,
    };
  } catch {
    return DEFAULT_RUNTIME_PREFS;
  }
}

export function saveRuntimePrefs(next: RuntimePreferences): RuntimePreferences {
  try {
    localStorage.setItem(RUNTIME_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // Ignore browser preview storage limits.
  }
  return next;
}
