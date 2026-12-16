// Typed Wails v3 bridge adapter with seamless standalone browser review fallback.
import { detectTransportMode } from "./events";
import type {
  AgentSeat,
  InterfaceSettings,
  PermissionMode,
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
  WorkspaceFile,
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

export function isWailsRuntime(): boolean {
  return detectTransportMode() === "wails";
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

export const INITIAL_FILES: WorkspaceFile[] = [
  {
    path: "core/capsule/shard.go",
    name: "shard.go",
    project: "WittyWorkGo",
    lang: "go",
    added: 6,
    removed: 2,
    originalContent: `package capsule

const (
\tRollTriggerBytes  = 7200 * 1024
\tHardShardCapBytes = 15900 * 1024
)

func (w *ShardWriter) WriteRecord(payload []byte) (int64, error) {
\tif int64(len(payload)) > MaxSingleReadBytes {
\t\treturn 0, ErrRecordTooLarge
\t}
\tif w.written >= RollTriggerBytes {
\t\tif err := w.rollLocked(); err != nil {
\t\t\treturn 0, err
\t\t}
\t}
\treturn w.appendAtomic(payload)
}
`,
    content: `package capsule

const (
\tRollTriggerBytes  = 7200 * 1024  // 90% of 8 MiB target shard
\tHardShardCapBytes = 15900 * 1024 // 15.9 MiB hard single-shard cap
)

// WriteRecord appends a JSONL record atomically, rolling shards strictly before HardShardCapBytes.
// WriteRecord 原子追加单条 JSONL 记录，在触及 15.9 MiB 硬上限前自动切分新分片。
func (w *ShardWriter) WriteRecord(payload []byte) (int64, error) {
\tif int64(len(payload)) > MaxSingleReadBytes {
\t\treturn 0, ErrRecordTooLarge
\t}
\tif w.written > 0 && (w.written >= RollTriggerBytes ||
\t\tw.written+int64(len(payload)) > HardShardCapBytes) {
\t\tif err := w.rollLocked(); err != nil {
\t\t\treturn 0, err
\t\t}
\t}
\treturn w.appendAtomic(payload)
}
`,
  },
  {
    path: "docs/desktop_design.md",
    name: "desktop_design.md",
    project: "WittyWorkGo",
    lang: "markdown",
    added: 18,
    removed: 4,
    originalContent: `# WittyWorkGo Phase 3 — Desktop UI & AAF Specification\n\nInitial draft.\n`,
    content: `# WittyWorkGo Phase 3 — Desktop UI & AAF Specification

> **AI + Review** lightweight ADE on native **Windows \`CGO_ENABLED=0\` Wails v3**.

## Locked Design System

| Layer | Spotless Light | S3 Neutral Dark | Density |
| :--- | :--- | :--- | :---: |
| \`L1 Rail\` | \`#FAFAFB\` | \`#121316\` | \`>= 90%\` |
| \`L2 Main\` | \`#FFFFFF\` | \`#181A1F\` | \`>= 92%\` |
| \`L3 Card\` | \`#FFFFFF\` | \`#202229\` | \`>= 94%\` |
| \`Accent\` | \`#1A73E8\` | \`#6C8EE8\` | Clear |

## Full-Body Transparent AAF Stage

- Frameless \`1:2.5\` vertical standing canvas (\`object-fit: contain; object-position: bottom center\`)
- Zero square background box — supports transparent VP9 \`.webm\`, \`.gif\`, \`.png\`, and event \`.ogg\` voice clips
- Straight **Luminous Light Bars** bridge Main Iris to grouped \`CODERS\` and \`VERIFIERS\`
`,
  },
  {
    path: "core/session/index.sql",
    name: "index.sql",
    project: "WittyWorkGo",
    lang: "sql",
    added: 4,
    removed: 0,
    originalContent: `CREATE TABLE IF NOT EXISTS sessions (sid TEXT PRIMARY KEY);\n`,
    content: `-- PostgreSQL + PGV 1:1 compatible sidebar catalog schema
CREATE TABLE IF NOT EXISTS sessions (
    sid          TEXT    PRIMARY KEY,
    title        TEXT    NOT NULL DEFAULT '',
    wid          TEXT    NOT NULL DEFAULT '',
    pid          TEXT    NOT NULL DEFAULT '',
    meta_id      TEXT    NOT NULL DEFAULT '',
    pinned       BOOLEAN NOT NULL DEFAULT FALSE,
    revision     BIGINT  NOT NULL DEFAULT 1,
    updated_at   BIGINT  NOT NULL DEFAULT 0,
    deleted_at   BIGINT  NOT NULL DEFAULT 0
);

INSERT INTO sessions (sid, title, updated_at)
VALUES (?, ?, ?)
ON CONFLICT (sid) DO UPDATE SET
    title      = excluded.title,
    revision   = sessions.revision + 1,
    updated_at = excluded.updated_at;
`,
  },
];

export const INITIAL_AGENTS: AgentSeat[] = [
  {
    id: "main",
    group: "main",
    name: "Iris",
    shortCode: "IR",
    roleLabel: "Main Orchestrator",
    status: "active",
    activity: "Delegating",
    model: "Gemini 4",
    tokensUsed: 34200,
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
      motionLabel: "motion/delegating.webm · alpha",
    },
  },
  {
    id: "go-coder",
    group: "coders",
    name: "Go Coder",
    shortCode: "Go",
    roleLabel: "Backend Engineer",
    status: "active",
    activity: "shard.go",
    model: "Gemini 4",
    tokensUsed: 18400,
    pack: {
      id: "go-coder-default",
      name: "Go Coder",
      author: "WittyWorkGo",
      accent: "#1A73E8",
      framing: "full-body",
      alphaBackground: true,
      avatarUrl: "./image/iris_closeup.png",
      stageUrl: "",
      stageKind: "image",
      motionLabel: "motion/working.webm · alpha",
    },
  },
  {
    id: "ui-coder",
    group: "coders",
    name: "UI Coder",
    shortCode: "UI",
    roleLabel: "Desktop Frontend",
    status: "idle",
    activity: "Idle",
    model: "Claude 4.5",
    tokensUsed: 4800,
    pack: {
      id: "ui-coder-default",
      name: "UI Coder",
      author: "WittyWorkGo",
      accent: "#3B82F6",
      framing: "full-body",
      alphaBackground: true,
      avatarUrl: "",
      stageUrl: "",
      stageKind: "image",
      motionLabel: "motion/idle.webm · alpha",
    },
  },
  {
    id: "qa-runner",
    group: "runners",
    name: "QA Runner",
    shortCode: "QA",
    roleLabel: "Test & CI Runner",
    status: "running",
    activity: "go test",
    model: "GPT-5",
    tokensUsed: 12800,
    pack: {
      id: "qa-runner-default",
      name: "QA Runner",
      author: "WittyWorkGo",
      accent: "#138A5B",
      framing: "full-body",
      alphaBackground: true,
      avatarUrl: "./image/iris_closeup.png",
      stageUrl: "",
      stageKind: "image",
      motionLabel: "motion/testing.webm · alpha",
    },
  },
  {
    id: "build-runner",
    group: "runners",
    name: "Build Runner",
    shortCode: "BD",
    roleLabel: "Binary & Lint Check",
    status: "idle",
    activity: "Idle",
    model: "Gemini 4 Flash",
    tokensUsed: 3600,
    pack: {
      id: "build-runner-default",
      name: "Build Runner",
      author: "WittyWorkGo",
      accent: "#10A37F",
      framing: "full-body",
      alphaBackground: true,
      avatarUrl: "",
      stageUrl: "",
      stageKind: "image",
      motionLabel: "motion/idle.webm · alpha",
    },
  },
  {
    id: "quality-sampler",
    group: "quality-samplers",
    name: "QualitySampler",
    shortCode: "QS",
    roleLabel: "Independent Diff Reviewer",
    status: "idle",
    activity: "Standby",
    model: "Gemini 4",
    tokensUsed: 6400,
    pack: {
      id: "quality-sampler-default",
      name: "QualitySampler",
      author: "WittyWorkGo",
      accent: "#7C3AED",
      framing: "full-body",
      alphaBackground: true,
      avatarUrl: "",
      stageUrl: "",
      stageKind: "image",
      motionLabel: "motion/idle.webm · alpha",
    },
  },
  {
    id: "observer",
    group: "observers",
    name: "Observer",
    shortCode: "OB",
    roleLabel: "Telemetry & Spec Watch",
    status: "idle",
    activity: "Telemetry",
    model: "Gemini 4 Flash",
    tokensUsed: 2100,
    pack: {
      id: "observer-default",
      name: "Observer",
      author: "WittyWorkGo",
      accent: "#0E7C7B",
      framing: "full-body",
      alphaBackground: true,
      avatarUrl: "",
      stageUrl: "",
      stageKind: "image",
      motionLabel: "motion/idle.webm · alpha",
    },
  },
];

export const INITIAL_SESSIONS: SessionRecord[] = [
  {
    id: "shard-roll-guard",
    title: "Shard Roll Guard",
    project: "WittyWorkGo",
    model: "Gemini 4",
    effort: "High",
    permissionMode: "auto",
    runState: "asking",
    updatedAgo: "2m",
    updatedOrder: 1,
    subtitle: "Gemini 4 · Awaiting answer",
    contextPercent: 18,
    contextUsedTokens: 23480,
    contextWindowTokens: 128000,
    lastTps: 68.4,
    contextTokensLabel: "18% · 23.5K/128K",
    usage: {
      input: 16240,
      output: 5180,
      cacheWrite: 3820,
      cacheRead: 42960,
      byModel: {
        "Gemini 4": 41200,
        "Claude 4.5": 16800,
        "GPT-5": 8400,
      },
      modelDetails: {
        "Gemini 4": { input: 9400, output: 3120, cacheWrite: 2280, cacheRead: 26400 },
        "Claude 4.5": { input: 4320, output: 1280, cacheWrite: 1540, cacheRead: 9660 },
        "GPT-5": { input: 2120, output: 680, cacheWrite: null, cacheRead: 5600 },
      },
    },
    speed: {
      tokensPerSecond: 68.4,
      outputTokens: 1420,
      modelSeconds: 20.8,
      firstTokenSeconds: 0.6,
      generationTokensPerSecond: 70.4,
    },
    plan: {
      title: "Phase 3 Desktop & Capsule Guard Plan",
      modeActive: true,
      steps: [
        { id: "ps-1", text: "Audit 15.9 MiB shard pre-write roll guard in core/capsule/shard.go", state: "completed", owner: "Go Coder" },
        { id: "ps-2", text: "Run CGO_ENABLED=0 unit & race verification across core/capsule", state: "completed", owner: "QA Runner" },
        { id: "ps-3", text: "Wire Wails v3 live AAF stage & Three.js 3D Memory Star Map", state: "in_progress", owner: "UI Coder" },
        { id: "ps-4", text: "Bind Go desktop services & verify Windows native binary launch", state: "pending", owner: "Iris · Main" },
      ],
    },
    messages: [
      {
        id: "m1",
        role: "user",
        authorName: "Ryuji",
        timestamp: "16:17",
        content:
          "Verify the 15.9MB shard roll guard in core/capsule/shard.go and confirm a max 4MB tool output never overflows.",
      },
      {
        id: "m2",
        role: "assistant",
        authorName: "Iris",
        modelName: "Gemini 4",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "16:18",
        thoughtSummary: "Inspected shard.go & capsule_test.go · 2 tools · 0.84s",
        thoughtTrace: [
          "Read core/capsule/shard.go (L1–L56) — verified RollTriggerBytes (7.2 MiB) & HardShardCapBytes (15.9 MiB)",
          "Simulated 4 MiB UTF-8 capped tool output appended at 7.2 MiB -> 11.2 MiB < 15.9 MiB",
          "Executed CGO_ENABLED=0 go test ./core/capsule/... -> PASS (69.4% coverage)",
        ],
        content:
          "Verified the pre-write boundary check in `core/capsule/shard.go`. Rolling triggers at 90% (`7.2 MiB`) and checks `w.written + len(payload) > 15.9 MiB` before flushing, so a max-capped `4 MiB` tool output stays safely inside the hard cap (`11.2 MiB < 15.9 MiB`).",
        diff: {
          id: "diff-shard-1",
          path: "core/capsule/shard.go",
          lang: "go",
          rangeLabel: "L38–L50",
          added: 6,
          removed: 2,
          approved: false,
          lines: [
            { oldNo: 38, newNo: 38, kind: "ctx", text: "func (w *ShardWriter) WriteRecord(payload []byte) (int64, error) {" },
            { oldNo: 39, newNo: 39, kind: "ctx", text: "    if int64(len(payload)) > MaxSingleReadBytes {" },
            { oldNo: 40, newNo: 40, kind: "ctx", text: "        return 0, ErrRecordTooLarge" },
            { oldNo: 41, newNo: 41, kind: "ctx", text: "    }" },
            { oldNo: 42, kind: "del", text: "    if w.written >= RollTriggerBytes {" },
            { newNo: 42, kind: "add", text: "    if w.written > 0 && (w.written >= RollTriggerBytes ||" },
            { newNo: 43, kind: "add", text: "        w.written+int64(len(payload)) > HardShardCapBytes) { // 15.9 MiB" },
            { oldNo: 43, newNo: 44, kind: "ctx", text: "        if err := w.rollLocked(); err != nil {" },
            { oldNo: 44, newNo: 45, kind: "ctx", text: "            return 0, err" },
            { oldNo: 45, newNo: 46, kind: "ctx", text: "        }" },
            { oldNo: 46, newNo: 47, kind: "ctx", text: "    }" },
            { oldNo: 47, newNo: 48, kind: "ctx", text: "    return w.appendAtomic(payload)" },
            { oldNo: 48, newNo: 49, kind: "ctx", text: "}" },
          ],
        },
        chips: [
          { label: "core/capsule/shard.go", path: "core/capsule/shard.go", added: 6, removed: 2, kind: "file" },
          { label: "docs/desktop_design.md", path: "docs/desktop_design.md", kind: "doc" },
          { label: "✓ go test ./... · 12/12 (1.42s)", kind: "pass" },
        ],
        tokens: 1420,
        tps: 68.4,
      },
      {
        id: "m3-ask",
        role: "assistant",
        authorName: "Iris",
        modelName: "Gemini 4",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "16:19",
        content: "",
        specialCard: {
          kind: "asking",
          title: "Confirm Shard Roll Verification Strategy",
          body: "Before merging into `main`, should QA Runner also run the 16 MiB boundary stress fixture or keep CI fast with unit tests only?",
          options: [
            { id: "opt-1", label: "1. Run full 16 MiB stress test + race detector", hint: "Recommended · ~4.2s" },
            { id: "opt-2", label: "2. Fast unit coverage pass only", hint: "~1.4s" },
          ],
        },
      },
    ],
  },
  {
    id: "phase-3-ade",
    title: "Phase 3 ADE",
    project: "WittyWorkGo",
    model: "Claude 4.5",
    effort: "High",
    permissionMode: "always-ask",
    runState: "working",
    updatedAgo: "14m",
    updatedOrder: 2,
    subtitle: "Claude 4.5 · Running verification...",
    contextPercent: 12,
    contextUsedTokens: 24100,
    contextWindowTokens: 200000,
    lastTps: 54.2,
    contextTokensLabel: "12% · 24.1K/200K",
    usage: {
      input: 18400,
      output: 4650,
      cacheWrite: 2450,
      cacheRead: 29100,
      byModel: {
        "Claude 4.5": 38900,
        "Gemini 4": 15700,
      },
      modelDetails: {
        "Claude 4.5": { input: 12800, output: 3350, cacheWrite: 1850, cacheRead: 20900 },
        "Gemini 4": { input: 5600, output: 1300, cacheWrite: 600, cacheRead: 8200 },
      },
    },
    speed: {
      tokensPerSecond: 54.2,
      outputTokens: 890,
      modelSeconds: 16.4,
      firstTokenSeconds: 0.8,
      generationTokensPerSecond: 57.1,
    },
    messages: [
      {
        id: "p3-1",
        role: "user",
        authorName: "Ryuji",
        timestamp: "18:56",
        content: "Replace the curved org lines with straight luminous light bars and switch AAF to a tall frameless full-body alpha standing stage.",
      },
      {
        id: "p3-2",
        role: "assistant",
        authorName: "Iris",
        modelName: "Claude 4.5",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "18:57",
        thoughtSummary: "Updated desktop_design.md & Wails React frontend · 0.62s",
        thoughtTrace: [
          "Replaced curved SVG bracket connectors with straight vertical/horizontal luminous light bars",
          "Rebuilt right Team view with tall 1:2.5 frameless full-body alpha AAF standing canvas",
          "Added live Swap Pack uploader for transparent .webm / .gif / .png & event voice clips",
        ],
        content:
          "Done — try switching **Light / Dark** in Appearance, testing the **PRO** direct editor with CodeMirror 6, clicking any Agent-tan card to fire the **Light-Bar pulse & one-shot selection sweep**, or dropping a real transparent full-body `.webm` / `.png` into **Swap Pack**.",
        chips: [
          { label: "docs/desktop_design.md", path: "docs/desktop_design.md", kind: "doc" },
          { label: "core/session/index.sql", path: "core/session/index.sql", added: 4, removed: 0, kind: "file" },
        ],
        tokens: 890,
        tps: 54.2,
      },
      {
        id: "p3-plan-approve",
        role: "assistant",
        authorName: "Iris",
        modelName: "Claude 4.5",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "18:58",
        content: "",
        specialCard: {
          kind: "approval",
          title: "Plan Ready — Awaiting Approval",
          body: "Step 1: Extend core/data_local.go with avatar/ layout.\nStep 2: Implement pure-Go Wails v3 service bindings (CGO_ENABLED=0).\nStep 3: Stream live AAF packs over /aaf/* AssetHandler.",
        },
      },
    ],
  },
  {
    id: "locale-router",
    title: "Locale Router",
    project: "AgentAvatarFramework",
    model: "GPT-5",
    effort: "Medium",
    permissionMode: "auto",
    runState: "error",
    updatedAgo: "1h",
    updatedOrder: 3,
    subtitle: "GPT-5 · HTTP 502 upstream timeout",
    contextPercent: 7,
    contextUsedTokens: 9120,
    contextWindowTokens: 128000,
    lastTps: 72.8,
    contextTokensLabel: "7% · 9.1K/128K",
    usage: {
      input: 6420,
      output: 1940,
      cacheWrite: null,
      cacheRead: 11240,
      byModel: {
        "GPT-5": 14800,
        "Gemini 4": 4800,
      },
      modelDetails: {
        "GPT-5": { input: 4620, output: 1420, cacheWrite: null, cacheRead: 8760 },
        "Gemini 4": { input: 1800, output: 520, cacheWrite: 0, cacheRead: 2480 },
      },
    },
    speed: {
      tokensPerSecond: 72.8,
      outputTokens: 512,
      modelSeconds: 7.0,
      firstTokenSeconds: 0.5,
      generationTokensPerSecond: 78.8,
    },
    messages: [
      {
        id: "lr-1",
        role: "user",
        authorName: "Ryuji",
        timestamp: "15:10",
        content: "Confirm desktop strings default to en-US and switch live to zh-CN via core/locale SurfaceDesktop.",
      },
      {
        id: "lr-2",
        role: "assistant",
        authorName: "Iris",
        modelName: "GPT-5",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "15:11",
        content:
          "Confirmed. Open **Appearance** at the bottom-left and switch `Language` between `en-US` and `zh-CN` to inspect instant hot-swapping across all ADE chrome, buttons, and AAF controls.",
        tokens: 512,
        tps: 72.8,
      },
      {
        id: "lr-err",
        role: "assistant",
        authorName: "Iris",
        modelName: "GPT-5",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "15:12",
        content: "",
        specialCard: {
          kind: "error",
          code: "ERR_UPSTREAM_502",
          title: "Upstream Provider Stream Interrupted",
          body: "Received HTTP 502 Bad Gateway after 3 reconnect attempts while streaming token delta. Local session transcript remains intact.",
        },
      },
    ],
  },
  {
    id: "aaf-chroma-tuning",
    title: "Chroma Key YCbCr",
    project: "AgentAvatarFramework",
    model: "Gemini 4",
    effort: "High",
    permissionMode: "auto",
    runState: "done",
    updatedAgo: "2h",
    updatedOrder: 4,
    subtitle: "Gemini 4 · All checks passed",
    contextPercent: 6,
    contextUsedTokens: 7600,
    contextWindowTokens: 128000,
    lastTps: 76.4,
    contextTokensLabel: "6% · 7.6K/128K",
    usage: {
      input: 5200,
      output: 2400,
      cacheWrite: 0,
      cacheRead: 0,
      byModel: { "Gemini 4": 7600 },
      modelDetails: {
        "Gemini 4": { input: 5200, output: 2400, cacheWrite: 0, cacheRead: 0 },
      },
    },
    speed: {
      tokensPerSecond: 76.4,
      outputTokens: 680,
      modelSeconds: 8.9,
      firstTokenSeconds: 0.4,
      generationTokensPerSecond: 81.2,
    },
    messages: [
      {
        id: "aaf-m1",
        role: "assistant",
        authorName: "Iris",
        modelName: "Gemini 4",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "14:15",
        content: "YCbCr chroma-key green spill suppression tuned cleanly.",
        tokens: 680,
        tps: 76.4,
      },
    ],
  },
  {
    id: "aaf-idle-archive",
    title: "Pack Zip Archive Guard",
    project: "AgentAvatarFramework",
    model: "Claude 4.5",
    effort: "Low",
    permissionMode: "full-access",
    runState: "idle",
    updatedAgo: "5h",
    updatedOrder: 5,
    subtitle: "Archived · Unopened tab",
    contextPercent: 3,
    contextUsedTokens: 3900,
    contextWindowTokens: 200000,
    lastTps: 61.0,
    contextTokensLabel: "3% · 3.9K/200K",
    usage: {
      input: 2900,
      output: 1000,
      cacheWrite: 0,
      cacheRead: 0,
      byModel: { "Claude 4.5": 3900 },
      modelDetails: {
        "Claude 4.5": { input: 2900, output: 1000, cacheWrite: 0, cacheRead: 0 },
      },
    },
    speed: {
      tokensPerSecond: 61.0,
      outputTokens: 420,
      modelSeconds: 6.9,
      firstTokenSeconds: 0.5,
      generationTokensPerSecond: 65.6,
    },
    messages: [
      {
        id: "arc-m1",
        role: "assistant",
        authorName: "Iris",
        modelName: "Claude 4.5",
        avatarUrl: "./image/iris_closeup.png",
        timestamp: "11:10",
        content: "Closed session ready to reopen from the left sidebar.",
        tokens: 420,
        tps: 61.0,
      },
    ],
  },
];

export const INITIAL_PROVIDERS: ProviderSummary[] = [
  {
    id: "byok-gemini",
    name: "Gemini Developer / Vertex (BYOK)",
    kind: "byok",
    apiProtocol: "gemini",
    keyMode: "env",
    keyHint: "GEMINI_API_KEY",
    status: "connected",
    detail: "SecretBox slot ••••8f2a · 184 ms",
    baseUrl: "https://generativelanguage.googleapis.com/v1beta",
    modelsCount: 3,
    enabled: true,
    models: [
      { id: "Gemini 4", label: "Gemini 4", contextWindow: 1000000, maxOutput: 65536, defaultReasoning: "High", supportsImages: true, note: "1M context · Reasoning" },
      { id: "Gemini 4 Flash", label: "Gemini 4 Flash", contextWindow: 1000000, maxOutput: 65536, defaultReasoning: "Low", supportsImages: true, note: "Low latency · L3" },
      { id: "DeepSeek R1", label: "DeepSeek R1", contextWindow: 128000, maxOutput: 16384, defaultReasoning: "High", supportsImages: false, note: "OpenAI-Compatible BYOK" },
    ],
  },
  {
    id: "byok-anthropic",
    name: "Anthropic Messages API (BYOK)",
    kind: "byok",
    apiProtocol: "anthropic",
    keyMode: "env",
    keyHint: "ANTHROPIC_API_KEY",
    status: "connected",
    detail: "SecretBox slot ••••c41d · Prompt Cache active",
    baseUrl: "https://api.anthropic.com/v1",
    modelsCount: 2,
    enabled: true,
    models: [
      { id: "Claude 4.5", label: "Claude 4.5", contextWindow: 200000, maxOutput: 16384, defaultReasoning: "High", supportsImages: true, note: "200K context · Coding" },
      { id: "Claude 4.5 Haiku", label: "Claude 4.5 Haiku", contextWindow: 200000, maxOutput: 8192, defaultReasoning: "Low", supportsImages: true, note: "Fast verify · L3" },
    ],
  },
  {
    id: "chatgpt-oauth",
    name: "ChatGPT Plan",
    kind: "oauth",
    status: "connected",
    detail: "Signed in · ryuji@wittyloong.com · Codex Responses wire",
    signedInAccount: "ryuji@wittyloong.com",
    modelsCount: 2,
    enabled: true,
    models: [
      { id: "GPT-5", label: "GPT-5", contextWindow: 128000, maxOutput: 32768, defaultReasoning: "Medium", supportsImages: true, note: "128K context · Plan" },
      { id: "GPT-5 Mini", label: "GPT-5 Mini", contextWindow: 128000, maxOutput: 16384, defaultReasoning: "Low", supportsImages: true, note: "Lightweight · L3" },
    ],
  },
  {
    id: "grok-oauth",
    name: "xAI Grok",
    kind: "oauth",
    status: "ready",
    detail: "Not signed in — click OAuth Sign In to connect",
    modelsCount: 2,
    enabled: true,
    models: [
      { id: "Grok 4", label: "Grok 4", contextWindow: 256000, maxOutput: 16384, defaultReasoning: "High", supportsImages: true, note: "Reasoning" },
      { id: "Grok 4 Fast", label: "Grok 4 Fast", contextWindow: 256000, maxOutput: 16384, defaultReasoning: "Low", supportsImages: false, note: "Fast tier" },
    ],
  },
  {
    id: "acp-antigravity",
    name: "Antigravity CLI (ACP · agy acp)",
    kind: "acp",
    status: "connected",
    detail: "Stateless JSON-RPC 2.0 host detected",
    modelsCount: 2,
    enabled: true,
    models: [
      { id: "AGY Default", label: "AGY Default", contextWindow: 200000, defaultReasoning: "Medium", supportsImages: true, note: "ACP host routed" },
      { id: "AGY Pro", label: "AGY Pro", contextWindow: 200000, defaultReasoning: "High", supportsImages: true, note: "Deep planning" },
    ],
  },
  {
    id: "acp-devin",
    name: "Devin CLI (ACP · devin acp)",
    kind: "acp",
    status: "ready",
    detail: "Optional external agent runtime",
    modelsCount: 1,
    enabled: false,
    models: [{ id: "Devin Autonomous", label: "Devin Autonomous", contextWindow: 128000, note: "External ACP" }],
  },
  {
    id: "acp-factory",
    name: "Factory CLI (droid)",
    kind: "acp",
    status: "missing",
    detail: "Not found on PATH — configure in External Programs",
    modelsCount: 1,
    enabled: false,
    models: [{ id: "Factory Droid", label: "Factory Droid", contextWindow: 128000, note: "External CLI" }],
  },
];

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
  defaultPermission: "workspace-write",
  startupBehavior: "blank-new",
  lastActiveSessionId: "",
  followUpMode: "queue",
  compactAuto: true,
  compactAt: 85,
  maskAuto: true,
  maskKeep: 1,
  maskAt: 50,
  maxStepsEnabled: false,
  maxSteps: 80,
  maxOpenSessions: 8,
  reconnectIntervalSec: 5,
  reconnectLimit: 3,
  soundEnabled: true,
  soundQuestion: "./sound/question.wav",
  soundComplete: "./sound/complete.wav",
  soundError: "./sound/error.wav",
  fusionMain: { model: "Gemini 4", effort: "High" },
  fusionWorkers: [
    { model: "Claude 4.5", effort: "Medium" },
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
      pinnedModel: "Claude 4.5",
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
  globalAgentsMd: `# AGENTS.md — Global WittyWorkGo Rules\n\n- Reply concisely and verify architectural claims with real evidence.\n- Keep main clean; isolate non-trivial work in feature branches or git worktrees.\n`,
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
    {
      id: "conn-mcp-sqlite",
      kind: "mcp",
      name: "local-workspace-mcp",
      source: "Built-in · Official WittyLoong",
      description: "Local stdio MCP tool host for schema and index inspection.",
      enabled: true,
      official: true,
      command: "wittyworkgo mcp serve --readonly",
    },
    {
      id: "conn-mcp-context7",
      kind: "mcp",
      name: "context7-docs",
      source: "DataLocal\\mcp\\servers.json",
      description: "Community MCP server providing version-pinned library documentation lookup.",
      enabled: false,
      official: false,
      command: "npx -y @upstash/context7-mcp",
    },
  ],
  storageMaxGiB: 8,
  storageAlertAt: 80,
  storageFullPolicy: "stop",
  storageShares: { history: 60, dump: 15, cache: 15, index: 10 },
  storageAutoclean: ["cache", "index"],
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
  globalAgentsMd: DEFAULT_GLOBAL_AGENTS_MD,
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
