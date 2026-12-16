import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertCircle,
  ArrowUpCircle,
  BellOff,
  Brain,
  Brush,
  Check,
  CheckCheck,
  ChevronRight,
  Code2,
  Cpu,
  Download,
  ExternalLink,
  FolderOpen,
  HardDrive,
  Info,
  KeyRound,
  Keyboard,
  Layers,
  LogIn,
  LogOut,
  Mail,
  Minus,
  Pencil,
  Plug,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Upload,
  Volume2,
  X,
} from "lucide-react";
import type {
  ConnectionItem,
  FusionGroupSpec,
  FusionRoleBinding,
  InterfaceSettings,
  LanguageCode,
  MemoryNoteItem,
  ProviderModelConfig,
  ProviderSummary,
  RuntimePreferences,
  SettingsPageId,
} from "../bridge/types";
import { t } from "../bridge/locale";
import {
  evaluateFusionReadiness,
  findOwningProvider,
  formatContextWindowShort,
  formatEffortLabel,
  getEffortsForModel,
  getModelAvailability,
  getModelDisplayLabel,
  isModelReachable,
  normalizeEffortKey,
  normalizeModelLabelForCollision,
  shortProviderTag,
} from "../bridge/mappers";
import { DEFAULT_CODING_PREFS, DEFAULT_GLOBAL_AGENTS_MD, type OnlineSkillDTO, type UpdateStatusDTO } from "../bridge/client";
import { CodingSettingsPanel } from "./CodingSettingsPanel";
import { MemoryStarMap } from "./MemoryStarMap";
import { MultiSelectField, SelectField } from "./SelectField";
import { playNotificationSound } from "./soundPlayer";

interface SettingsModalProps {
  open: boolean;
  initialPage?: SettingsPageId;
  resolvedTheme: "light" | "dark";
  settings: InterfaceSettings;
  prefs: RuntimePreferences;
  providers: ProviderSummary[];
  appVersion?: string;
  dataLocalDir?: string;
  updateStatus?: UpdateStatusDTO | null;
  isNativeWails?: boolean;
  liveBackend?: boolean;
  onClose: () => void;
  onChangeInterface: (patch: Partial<InterfaceSettings>) => void;
  onResetInterface: () => void;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  onToggleProvider: (id: string) => void;
  onRefreshProviders?: () => Promise<void>;
  onToggleOAuth: (
    id: string,
  ) => Promise<{ backend: string; authUrl: string; userCode?: string } | null | void> | void;
  onAddByokProvider: (
    provider: ProviderSummary,
    raw?: { plaintextKey?: string; isEdit?: boolean },
  ) => Promise<void> | void;
  onDeleteByokProvider?: (id: string) => Promise<void> | void;
  onDiscoverModels?: (req: {
    providerId?: string;
    apiProtocol: string;
    baseUrl: string;
    keyMode: string;
    envVar: string;
    plaintextKey: string;
  }) => Promise<ProviderModelConfig[] | null>;
  onImportWallpaperNative?: () => Promise<string | null>;
  onImportAvatarNative?: () => Promise<string | null>;
  onCheckForUpdates?: () => Promise<UpdateStatusDTO>;
  onClearWallpaper?: () => Promise<void> | void;
  onPickProjectDirectory?: () => Promise<string | null>;
  onAddProjectPath?: (localPath: string, fallbackName?: string) => Promise<void> | void;
  onRemoveProject?: (projectId: string) => Promise<void> | void;
  onUpdateAafConfig?: (
    mode: "auto" | "custom",
    customPath: string,
  ) => Promise<{ found: boolean; resolvedPath?: string; detail?: string } | null | void> | void;
  onUpdateAcpConfig?: (
    id: "antigravity" | "devin" | "factory",
    mode: "auto" | "custom",
    customPath: string,
  ) => Promise<{ found: boolean; resolvedPath?: string; detail?: string } | null | void> | void;
  onRevealPath?: (kind: "datalocal" | "logs" | "project", projectId?: string) => void;
  onOpenExternalURL?: (url: string) => void;
  onDiscoverLocalExtensions?: () => Promise<number>;
  onInstallMarketSkill?: (req: {
    slug: string;
    name: string;
    description: string;
    source: string;
    registry?: string;
    official?: boolean;
    content: string;
  }) => Promise<ConnectionItem | null>;
  onUninstallMarketSkill?: (slug: string) => Promise<void>;
  onFetchOnlineSkills?: (repo: string) => Promise<OnlineSkillDTO[]>;
  onFetchSkillContent?: (rawUrl: string) => Promise<string>;
}

interface SkillMarketCatalogItem {
  slug: string;
  name: string;
  zhName: string;
  category: "engineering" | "review" | "workflow" | "docs";
  registry: string;
  official: boolean;
  rawUrl?: string;
  repoUrl?: string;
  description: string;
  zhDescription: string;
  tags: string[];
  content: string;
}

interface ExtensionCatalogItem {
  id: string;
  kind: "connectors" | "plugin" | "hook";
  name: string;
  zhName: string;
  source: string;
  official: boolean;
  description: string;
  zhDescription: string;
  command?: string;
  tags: string[];
}

const ONLINE_SKILL_REPOS = [
  { id: "all", label: "All Curated Sources", zhLabel: "全部精选仓库" },
  { id: "WittyWorkGo", label: "WittyWorkGo Official", zhLabel: "WittyWorkGo 官方技能" },
  { id: "anthropics/skills", label: "GitHub · anthropics/skills (Live)", zhLabel: "GitHub · anthropics/skills（在线全量）" },
  { id: "openai/skills", label: "GitHub · openai/skills (Live)", zhLabel: "GitHub · openai/skills（在线全量）" },
  { id: "VoltAgent/awesome-agent-skills", label: "GitHub · awesome-agent-skills (Live)", zhLabel: "GitHub · awesome-agent-skills（在线全量）" },
  { id: "custom", label: "Custom GitHub Repo...", zhLabel: "自定义 GitHub 仓库..." },
] as const;

const THIRD_PARTY_CONNECTORS_CATALOG: ExtensionCatalogItem[] = [
  {
    id: "conn-3p-github",
    kind: "connectors",
    name: "GitHub MCP",
    zhName: "GitHub 工具连接器",
    source: "modelcontextprotocol/servers · Third-Party",
    official: false,
    description: "Issues, pull requests, code search, and repository actions via official GitHub MCP.",
    zhDescription: "接入 GitHub Issues、Pull Requests、代码搜索与仓库工作流。",
    command: "npx -y @modelcontextprotocol/server-github",
    tags: ["GitHub", "MCP", "Third-Party"],
  },
  {
    id: "conn-3p-playwright",
    kind: "connectors",
    name: "Playwright Browser",
    zhName: "Playwright 浏览器自动化",
    source: "microsoft/playwright-mcp · Third-Party",
    official: false,
    description: "Headless & visual web automation, DOM inspection, and screenshot verification.",
    zhDescription: "端到端网页自动化操作、DOM 检查与可视化截图验证。",
    command: "npx -y @playwright/mcp@latest",
    tags: ["Browser", "E2E", "Third-Party"],
  },
  {
    id: "conn-3p-context7",
    kind: "connectors",
    name: "Context7 Docs",
    zhName: "Context7 实时文档检索",
    source: "upstash/context7 · Third-Party",
    official: false,
    description: "Fetches up-to-date version-specific library docs directly into agent context.",
    zhDescription: "实时拉取最新版开源框架与库文档，消除过期 API 幻觉。",
    command: "npx -y @upstash/context7-mcp",
    tags: ["Docs", "MCP", "Third-Party"],
  },
  {
    id: "conn-3p-postgres",
    kind: "connectors",
    name: "PostgreSQL & pgvector",
    zhName: "PostgreSQL / PGV 数据库",
    source: "modelcontextprotocol/servers · Third-Party",
    official: false,
    description: "Read-only schema inspection and parameterized SQL diagnostics for Postgres / PGV.",
    zhDescription: "PostgreSQL / pgvector 表结构探查与安全 SQL 诊断连接器。",
    command: "npx -y @modelcontextprotocol/server-postgres",
    tags: ["SQL", "PGV", "Third-Party"],
  },
  {
    id: "conn-3p-notion",
    kind: "connectors",
    name: "Notion Workspace",
    zhName: "Notion 文档协作",
    source: "makenotion/notion-mcp-server · Third-Party",
    official: false,
    description: "Search, read, and update specs, meeting notes, and trackers in Notion.",
    zhDescription: "检索、阅读并同步更新 Notion 规格文档、笔记与项目看板。",
    command: "npx -y @notionhq/notion-mcp-server",
    tags: ["Docs", "Wiki", "Third-Party"],
  },
  {
    id: "conn-3p-figma",
    kind: "connectors",
    name: "Figma Design",
    zhName: "Figma 设计稿解析",
    source: "figma/mcp · Third-Party",
    official: false,
    description: "Inspect component trees, tokens, and spacing specs directly from Figma files.",
    zhDescription: "直读 Figma 组件树、设计令牌与标注尺寸，辅助高保真前端实现。",
    command: "npx -y figma-developer-mcp",
    tags: ["Design", "UI", "Third-Party"],
  },
];

const PLUGIN_MARKET_CATALOG: ExtensionCatalogItem[] = [
  {
    id: "plugin-witty-git-flow",
    kind: "plugin",
    name: "Git Worktree Suite",
    zhName: "Git Worktree 协作套件",
    source: "WittyWorkGo Official",
    official: true,
    description: "Bundled skills & commands for worktree branching, scoped diffs, and safe cleanup.",
    zhDescription: "内置 worktree 分支隔离、原子 Diff 审阅与合并后自动清理工作流。",
    tags: ["Official", "Git", "Workflow"],
  },
  {
    id: "plugin-witty-go-craft",
    kind: "plugin",
    name: "Pure-Go Engineering Pack",
    zhName: "纯 Go 工程质量插件包",
    source: "WittyWorkGo Official",
    official: true,
    description: "DAG boundary verification, CGO_ENABLED=0 cross-compile checks, and race audit prompts.",
    zhDescription: "内置单向 DAG 校验、零 CGO 交叉编译门禁与并发竞态审查模板。",
    tags: ["Official", "Go", "Audit"],
  },
  {
    id: "plugin-community-frontend",
    kind: "plugin",
    name: "Frontend Craft & Motion",
    zhName: "前端视觉工艺插件包",
    source: "community/frontend-craft",
    official: false,
    description: "Design-token hygiene, Tailwind CSS v4 audit rules, and motion accessibility checks.",
    zhDescription: "涵盖设计令牌校验、Tailwind CSS v4 排版规范与动效无障碍检查。",
    tags: ["Community", "React", "UX"],
  },
  {
    id: "plugin-community-security",
    kind: "plugin",
    name: "AppSec & Boundary Guard",
    zhName: "应用安全边界审计包",
    source: "community/appsec-pack",
    official: false,
    description: "Checks SSRF, CORS origin parsing, symlink traversal, and secret-redaction invariants.",
    zhDescription: "专项排查 SSRF、CORS 来源绕过、符号链接逃逸与密钥脱敏红线。",
    tags: ["Community", "Security", "Review"],
  },
];

const HOOK_MARKET_CATALOG: ExtensionCatalogItem[] = [
  {
    id: "hook-witty-gofmt",
    kind: "hook",
    name: "Auto-Format on Edit",
    zhName: "编辑后自动格式化",
    source: "PostToolUse · WittyWorkGo Official",
    official: true,
    description: "Runs gofmt / JSON formatter automatically after code file edits finish.",
    zhDescription: "代码文件修改完成后自动执行 gofmt 与 JSON 无损格式化。",
    command: "PostToolUse:Edit -> gofmt -w $FILE",
    tags: ["PostToolUse", "Format", "Official"],
  },
  {
    id: "hook-witty-secret-guard",
    kind: "hook",
    name: "Secret & Key Leak Guard",
    zhName: "敏感密钥防泄露守卫",
    source: "PreToolUse · WittyWorkGo Official",
    official: true,
    description: "Blocks accidental staging or echoing of API keys, master.key, and .env secrets.",
    zhDescription: "在执行命令或写入前拦截 API 密钥、master.key 与 .env 明文外泄。",
    command: "PreToolUse:Shell -> block-secret-patterns",
    tags: ["PreToolUse", "Security", "Official"],
  },
  {
    id: "hook-community-test-gate",
    kind: "hook",
    name: "Pre-Commit Test Gate",
    zhName: "提交前单测门禁 Hook",
    source: "PreToolUse · community/hooks",
    official: false,
    description: "Requires unit tests to pass before allowing git commit commands.",
    zhDescription: "拦截未通过单元测试的 git commit 指令，防止带病提交。",
    command: "PreToolUse:Shell(git commit) -> go test ./...",
    tags: ["PreToolUse", "CI", "Community"],
  },
  {
    id: "hook-community-audit-log",
    kind: "hook",
    name: "Tool Execution Audit Log",
    zhName: "工具调用审计日志 Hook",
    source: "PostToolUse · community/hooks",
    official: false,
    description: "Appends structured JSONL audit entries for every shell and file mutation.",
    zhDescription: "为每次命令执行与文件写入记录结构化 JSONL 审计轨迹。",
    command: "PostToolUse:* -> append-audit-jsonl",
    tags: ["PostToolUse", "Audit", "Community"],
  },
];

const SKILL_MARKET_CATALOG: SkillMarketCatalogItem[] = [
  {
    slug: "go-architecture-review",
    name: "Go Architecture Review",
    zhName: "Go 架构与并发审阅",
    category: "review",
    registry: "WittyWorkGo",
    official: true,
    description: "Audits package DAG boundaries, race conditions, error wrapping, and pure-Go constraints.",
    zhDescription: "审查 Go 包分层边界、并发竞争风险、错误包装规范与零 CGO 纯 Go 约束。",
    tags: ["Go", "Review", "Concurrency"],
    content:
      "Review Go packages strictly for DAG layering compliance, goroutine leak safety, context propagation, explicit error wrapping, and table-driven test coverage.",
  },
  {
    slug: "test-driven-development",
    name: "Test-Driven Development",
    zhName: "测试驱动开发 (TDD)",
    category: "engineering",
    registry: "anthropics/skills",
    official: false,
    description: "Writes failing unit tests first, implements minimal passing logic, and refactors safely.",
    zhDescription: "严格遵循先写失败单测、最小实现通过、再安全重构的红绿重构闭环。",
    tags: ["TDD", "Testing", "Quality"],
    content:
      "Always write a minimal reproducing or behavioral failing test before editing production code, confirm it fails for the right reason, implement the minimal fix, and verify the full test suite passes.",
  },
  {
    slug: "systematic-debugging",
    name: "Systematic Root-Cause Debugging",
    zhName: "系统化根因排障",
    category: "engineering",
    registry: "VoltAgent/awesome-agent-skills",
    official: false,
    description: "Reproduces defects deterministically, isolates hypotheses with evidence, and verifies regressions.",
    zhDescription: "先稳定复现问题，用日志与断言隔离根因，再编写防回归验证，杜绝猜修。",
    tags: ["Debug", "Root Cause", "Diagnostics"],
    content:
      "Never patch symptoms blindly. Reproduce the failure first, inspect state transitions and wire payloads to prove the root cause, fix at the invariant boundary, and run targeted regression tests.",
  },
  {
    slug: "frontend-craft",
    name: "Frontend UI Craft & Motion",
    zhName: "前端视觉工艺与交互动效",
    category: "engineering",
    registry: "anthropics/skills",
    official: false,
    description: "Enforces high-craft typography, theme token hygiene, crisp alignment, and grounded motion.",
    zhDescription: "把控界面排版对齐、明暗主题令牌一致性、克制丝滑动效与无障碍焦点交互。",
    tags: ["React", "CSS", "UX"],
    content:
      "Design calm, high-contrast interfaces with consistent CSS design tokens, tabular numeric alignment, zero layout shift on hover, and purposeful transitions in both Light and Dark themes.",
  },
  {
    slug: "security-threat-audit",
    name: "Security & Path Boundary Audit",
    zhName: "安全与路径边界审计",
    category: "review",
    registry: "VoltAgent/awesome-agent-skills",
    official: false,
    description: "Checks path traversal, SSRF/URL allowlists, secret leakage across IPC, and command injection.",
    zhDescription: "重点排查路径穿越、外链协议白名单、IPC 密钥泄露与子进程命令注入风险。",
    tags: ["Security", "IPC", "Audit"],
    content:
      "Audit every filesystem read/write for root containment, reject non-http(s) external URLs, keep API secrets strictly server-side, and validate subprocess arguments without shell interpolation.",
  },
  {
    slug: "git-worktree-flow",
    name: "Git Worktree & Clean Commit Flow",
    zhName: "Git Worktree 隔离与规范提交",
    category: "workflow",
    registry: "WittyWorkGo",
    official: true,
    description: "Guides isolated git worktree branches, scoped diffs, pre-push verification, and cleanup.",
    zhDescription: "规范使用 git worktree 隔离并行改动、保持最小原子 diff 与合并后清理。",
    tags: ["Git", "Worktree", "CI"],
    content:
      "Isolate non-trivial feature work in dedicated git worktrees, verify formatting and test gates before committing, keep diffs tightly scoped, and prune completed worktrees after integration.",
  },
  {
    slug: "sql-query-tuning",
    name: "SQLite & SQL Query Tuning",
    zhName: "SQLite 索引与查询调优",
    category: "engineering",
    registry: "VoltAgent/awesome-agent-skills",
    official: false,
    description: "Analyzes EXPLAIN QUERY PLAN, composite indexes, WAL tuning, and write batching.",
    zhDescription: "分析 EXPLAIN QUERY PLAN、复合索引设计、WAL 模式参数与批量事务写入优化。",
    tags: ["SQLite", "SQL", "Performance"],
    content:
      "Inspect query plans before adding indexes, prefer covering composite indexes aligned to WHERE/ORDER BY clauses, batch write transactions atomically, and avoid N+1 query loops.",
  },
  {
    slug: "adr-spec-writer",
    name: "Architecture Spec & ADR Writer",
    zhName: "架构规格与 ADR 决策文档",
    category: "docs",
    registry: "anthropics/skills",
    official: false,
    description: "Produces crisp design docs with explicit contracts, trade-off tables, and failure modes.",
    zhDescription: "输出包含边界契约、方案权衡矩阵与异常降级策略的高信噪比设计文档。",
    tags: ["Docs", "ADR", "Architecture"],
    content:
      "Structure design specs around problem framing, explicit interface contracts, rejected alternatives with trade-offs, failure modes, and concrete verification gates.",
  },
];

const ALL_MODELS = [
  "Gemini 4",
  "Claude 4.5",
  "GPT-5",
  "Gemini 4 Flash",
  "Claude 4.5 Haiku",
  "GPT-5 Mini",
  "DeepSeek R1",
];

const FUSION_GROUP_ACCENTS = [
  { hex: "#1A73E8", name: "Blue" },
  { hex: "#10A37F", name: "Emerald" },
  { hex: "#7C3AED", name: "Violet" },
  { hex: "#0E7C7B", name: "Teal" },
  { hex: "#D97706", name: "Amber" },
  { hex: "#D9483B", name: "Vermilion" },
];

function slugifyFusionId(raw: string, fallback: string): string {
  const s = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return s || fallback;
}

const DRAGON_VIEWBOX = "3.457486867904663 2.483306646347046 25.11260414123535 27.003215789794922";
const DRAGON_PATH =
  "M28,14.86h0l.56-3.24a.48.48,0,0,0-.34-.56L14,6.6l-5-4a.48.48,0,0,0-.54-.06A.48.48,0,0,0,8.25,3l.18,6.7L3.72,12.3a.5.5,0,0,0,0,.88L8,15.52,5.08,20a.53.53,0,0,0,0,.53.46.46,0,0,0,.46.24l3.21-.15L5.82,28.82a.51.51,0,0,0,.31.64l.16,0a.5.5,0,0,0,.48-.33l3.16-8.86a.48.48,0,0,0-.07-.46.46.46,0,0,0-.42-.2l-3,.14,2.68-4.16A.51.51,0,0,0,9,14.9L5,12.74,9.11,10.5,11.56,10a.46.46,0,0,0,.26-.15l2.12-2.22,13.53,4.26-.4,2.3L18.8,12.59h-.14a.53.53,0,0,0-.17,0h0a.36.36,0,0,0-.14.11l0,.05a.43.43,0,0,0,0,.07l-1.83,3.85-.7-.07h0a.63.63,0,0,0-.19,0l-.05,0a.45.45,0,0,0-.14.1l0,0a0,0,0,0,0,0,0l0,0-1.89,3.2a.53.53,0,0,0,0,.39l1.49,5.22L14.88,29a.49.49,0,0,0,.5.48h0a.5.5,0,0,0,.49-.51v-.06l3.33.57a.51.51,0,0,0,.59-.54l-.38-4a0,0,0,0,0,0,0v0s0,0,0,0a.19.19,0,0,0,0-.08l-2.92-7.11,10.36,1a.51.51,0,0,0,.55-.41l.2-1.18h0ZM9.33,6.34l1.72-.84.56.45L9.36,7.41Zm.86-1.53-.89.43,0-1.16ZM11.2,9l-1.78.37,0-.83,3-2,.62.5Zm15.52,7.14-1.43-1a.53.53,0,0,0-.53,0l-1.36.75-1-1.17a.52.52,0,0,0-.61-.11l-1.37.71-.78-1.57,7.29,1.4Zm-8.5,8.46-2.56.42L15.07,23l2.06-1Zm-2.37,3.25,0-1.84,2.66-.44.27,2.77Zm.9-6.84-2,1-.46-1.59,1.27-2.15Zm.74-4.23,1.23-2.59,1,2a.48.48,0,0,0,.29.25.5.5,0,0,0,.38,0l1.49-.76,1,1.17a.5.5,0,0,0,.61.11L25,16.18l1.56,1.09-.07.43Zm-2.63-5.35-.57-1.14a.49.49,0,0,1,.1-.58A.5.5,0,0,1,15,9.67l2.65,1.38a.49.49,0,0,1,.24.59.49.49,0,0,1-.47.36h-.06l-2.09-.25A.49.49,0,0,1,14.86,11.47Z";

const STORAGE_COLORS: Record<"history" | "dump" | "cache" | "index", string> = {
  history: "#2F74EB",
  dump: "#845EF7",
  cache: "#10A37F",
  index: "#0EA5E9",
};

function formatMax2(n: number): string {
  if (!Number.isFinite(n) || Math.abs(n) < 1e-9) return "0";
  return Number(n.toFixed(2)).toString();
}

function formatStoragePct(pct: number, usedMiB: number): string {
  if (!Number.isFinite(pct) || usedMiB <= 0 || pct <= 0) return "0%";
  if (pct < 0.01) return "<0.01%";
  return `${formatMax2(Math.min(100, pct))}%`;
}

function SettingRow({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <div
      className="flex flex-wrap items-center justify-between gap-4 border-b py-3.5 last:border-b-0"
      style={{ borderColor: "var(--border)" }}
    >
      <div className="min-w-[200px] flex-1">
        <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
          {label}
        </div>
        {hint && (
          <div className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
            {hint}
          </div>
        )}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

function SegControl<T extends string>({
  value,
  options,
  onChange,
}: {
  value: T;
  options: Array<{ id: T; label: string }>;
  onChange: (next: T) => void;
}) {
  return (
    <div
      className="inline-flex shrink-0 rounded-[8px] border p-0.5 select-none"
      style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
    >
      {options.map((opt) => {
        const active = value === opt.id;
        return (
          <button
            key={opt.id}
            type="button"
            onClick={() => onChange(opt.id)}
            className="calm-ctl cursor-pointer rounded-[6px] px-2.5 py-1 text-[12px] font-medium whitespace-nowrap transition-colors"
            style={{
              background: active ? "var(--accent)" : "transparent",
              color: active ? "var(--accent-text)" : "var(--text-secondary)",
            }}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

function ToggleSwitch({
  checked,
  onChange,
  ariaLabel,
  disabled = false,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  ariaLabel: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      disabled={disabled}
      aria-checked={checked}
      aria-label={ariaLabel}
      onClick={() => !disabled && onChange(!checked)}
      className="relative inline-flex h-[22px] w-[40px] shrink-0 cursor-pointer items-center rounded-full border transition-colors select-none disabled:cursor-not-allowed disabled:opacity-40"
      style={{
        background: checked && !disabled ? "var(--accent)" : "var(--bg-hover)",
        borderColor: checked && !disabled ? "var(--accent)" : "var(--border-strong)",
      }}
    >
      <span
        className="inline-block h-[16px] w-[16px] rounded-full bg-white shadow transition-transform"
        style={{ transform: checked && !disabled ? "translateX(20px)" : "translateX(2px)" }}
      />
    </button>
  );
}

function Stepper({
  value,
  min,
  max,
  step = 1,
  suffix = "",
  onChange,
}: {
  value: number;
  min: number;
  max: number;
  step?: number;
  suffix?: string;
  onChange: (next: number) => void;
}) {
  return (
    <div
      className="inline-flex items-center rounded-[7px] border select-none"
      style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-strong)" }}
    >
      <button
        type="button"
        disabled={value <= min}
        onClick={() => onChange(Math.max(min, value - step))}
        className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-l-[6px] disabled:opacity-35"
        style={{ color: "var(--text-primary)" }}
      >
        <Minus className="h-3.5 w-3.5" />
      </button>
      <span
        className="font-code min-w-[52px] px-2 text-center text-[12px] font-semibold"
        style={{ color: "var(--text-primary)" }}
      >
        {value}
        {suffix}
      </span>
      <button
        type="button"
        disabled={value >= max}
        onClick={() => onChange(Math.min(max, value + step))}
        className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-r-[6px] disabled:opacity-35"
        style={{ color: "var(--text-primary)" }}
      >
        <Plus className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

function SectionHeading({ children }: { children: ReactNode }) {
  return (
    <h4
      className="mt-5 mb-2 text-[11px] font-semibold tracking-[0.06em] uppercase select-none first:mt-0"
      style={{ color: "var(--text-faint)" }}
    >
      {children}
    </h4>
  );
}

function buildStorageWedges(
  used: Record<"history" | "dump" | "cache" | "index", number>,
  total: number,
  cx: number,
  cy: number,
  r: number,
) {
  const keys: Array<"history" | "dump" | "cache" | "index"> = ["history", "dump", "cache", "index"];
  let angle = -Math.PI / 2;
  return keys.map((key) => {
    const val = used[key];
    const share = total > 0 ? val / total : 0.25;
    const start = angle;
    const end = angle + share * Math.PI * 2;
    const midAngle = (start + end) * 0.5;
    angle = end;
    const x1 = cx + r * Math.cos(start);
    const y1 = cy + r * Math.sin(start);
    const x2 = cx + r * Math.cos(end);
    const y2 = cy + r * Math.sin(end);
    const largeArc = share > 0.5 ? 1 : 0;
    const path = `M${cx},${cy} L${x1.toFixed(2)},${y1.toFixed(2)} A${r},${r} 0 ${largeArc},1 ${x2.toFixed(2)},${y2.toFixed(2)} Z`;
    return { key, val, share, midAngle, path, color: STORAGE_COLORS[key] };
  });
}

export function SettingsModal({
  open,
  initialPage = "appearance",
  resolvedTheme,
  settings,
  prefs,
  providers,
  appVersion,
  dataLocalDir,
  updateStatus = null,
  isNativeWails,
  liveBackend = false,
  onClose,
  onChangeInterface,
  onResetInterface,
  onChangePrefs,
  onToggleProvider,
  onRefreshProviders,
  onToggleOAuth,
  onAddByokProvider,
  onDeleteByokProvider,
  onDiscoverModels,
  onImportWallpaperNative,
  onImportAvatarNative,
  onCheckForUpdates,
  onClearWallpaper,
  onPickProjectDirectory,
  onAddProjectPath,
  onRemoveProject,
  onUpdateAafConfig,
  onUpdateAcpConfig,
  onRevealPath,
  onOpenExternalURL,
  onDiscoverLocalExtensions,
  onInstallMarketSkill,
  onUninstallMarketSkill,
  onFetchOnlineSkills,
  onFetchSkillContent,
}: SettingsModalProps) {
  const [page, setPage] = useState<SettingsPageId>(initialPage);
  const [expandedProviders, setExpandedProviders] = useState<Record<string, boolean>>({
    "byok-gemini": true,
  });
  const [addingByok, setAddingByok] = useState(false);
  const [editingByokId, setEditingByokId] = useState<string | null>(null);
  const byokFormRef = useRef<HTMLDivElement | null>(null);
  const [refreshingProviders, setRefreshingProviders] = useState(false);
  const [byokPreset, setByokPreset] = useState("openai");
  const [byokName, setByokName] = useState("OpenAI Compatible BYOK");
  const [byokProtocol, setByokProtocol] = useState<
    "openai-responses" | "openai-chat" | "anthropic" | "gemini"
  >("openai-responses");
  const [byokUrl, setByokUrl] = useState("https://api.openai.com/v1");
  const [byokKeyMode, setByokKeyMode] = useState<"env" | "protected" | "none">("env");
  const [byokKeyHint, setByokKeyHint] = useState("OPENAI_API_KEY");
  const [byokSecretValue, setByokSecretValue] = useState("");
  const [byokFetchingModels, setByokFetchingModels] = useState(false);
  const [byokModelConfigs, setByokModelConfigs] = useState<ProviderModelConfig[]>([]);
  const [byokDiscoveredModels, setByokDiscoveredModels] = useState<ProviderModelConfig[]>([]);
  const [byokDiscoverFilter, setByokDiscoverFilter] = useState("");
  const [byokDiscoverStatus, setByokDiscoverStatus] = useState<{
    ok: boolean;
    text: string;
  } | null>(null);

  const BYOK_EFFORT_ORDER = ["off", "minimal", "low", "medium", "high", "xhigh", "max"] as const;

  const normalizeByokEfforts = (efforts?: string[], fallbackDefault?: string): string[] => {
    const rawList = Array.isArray(efforts)
      ? efforts
      : fallbackDefault
        ? [fallbackDefault]
        : [];
    const set = new Set(rawList.map((e) => normalizeEffortKey(e)).filter(Boolean));
    return BYOK_EFFORT_ORDER.filter((e) => set.has(e));
  };

  const resolveByokRowAvailableEfforts = (mc: ProviderModelConfig): string[] => {
    // 1. If the model has an explicit genuine capability pool (from Fetch Models or saved builtin spec),
    //    NEVER fabricate non-existent effort levels outside that pool (even when empty for non-reasoning models).
    if (Array.isArray(mc.availableEfforts)) {
      return normalizeByokEfforts(mc.availableEfforts);
    }
    // 2. If the typed ID matches a discovered model in the current session, inherit its genuine pool.
    const cleanId = mc.id.trim().toLowerCase();
    if (cleanId) {
      const matched = byokDiscoveredModels.find(
        (d) =>
          d.id.trim().toLowerCase() === cleanId ||
          (d.nativeId ?? "").trim().toLowerCase() === cleanId,
      );
      if (matched) {
        return normalizeByokEfforts(matched.availableEfforts ?? matched.efforts ?? []);
      }
    }
    // 3. Fallback for manually typed unknown custom models: protocol-faithful genuine defaults matching Go ResolveModelEfforts.
    if (byokProtocol === "gemini" || cleanId.startsWith("gemini-") || cleanId.startsWith("gemma-4")) {
      return ["low", "medium", "high"];
    }
    if (byokProtocol === "anthropic") {
      return ["off", "low", "medium", "high", "max"];
    }
    if (byokProtocol === "openai-responses") {
      return ["low", "medium", "high", "xhigh"];
    }
    return ["low", "medium", "high"];
  };

  const deriveByokDefaultEffort = (efforts: string[], current?: string): string => {
    if (efforts.length === 0) return "";
    const cur = normalizeEffortKey(current);
    if (cur && efforts.includes(cur)) return cur;
    if (efforts.includes("medium")) return "medium";
    return efforts[0];
  };

  const resetByokDraft = () => {
    setEditingByokId(null);
    setByokSecretValue("");
    setByokModelConfigs([]);
    setByokDiscoveredModels([]);
    setByokDiscoverFilter("");
    setByokDiscoverStatus(null);
  };

  const openEditByokProvider = (p: ProviderSummary) => {
    setEditingByokId(p.id);
    setByokPreset("");
    setByokName(p.name);
    setByokProtocol(p.apiProtocol || "openai-responses");
    setByokUrl(p.baseUrl || "");
    const km = p.keyMode || "env";
    setByokKeyMode(km);
    setByokKeyHint(km === "env" ? (p.keyHint || "") : "");
    setByokSecretValue("");
    setByokDiscoveredModels([]);
    setByokDiscoverFilter("");
    setByokDiscoverStatus(null);
    setByokModelConfigs(
      p.models.map((m) => {
        const nativeId = m.nativeId || m.id;
        const avail = Array.isArray(m.availableEfforts)
          ? normalizeByokEfforts(m.availableEfforts)
          : Array.isArray(m.efforts) && m.efforts.length > 0
            ? normalizeByokEfforts(m.efforts)
            : undefined;
        const selected = normalizeByokEfforts(m.efforts ?? [], m.defaultReasoning);
        return {
          id: nativeId,
          nativeId,
          label: m.label || nativeId,
          contextWindow: m.contextWindow || 128000,
          maxOutput: m.maxOutput || 16384,
          efforts: selected,
          availableEfforts: avail,
          defaultReasoning: deriveByokDefaultEffort(selected, m.defaultReasoning),
          supportsImages: Boolean(m.supportsImages),
        };
      }),
    );
    setAddingByok(true);
    requestAnimationFrame(() => {
      byokFormRef.current?.scrollIntoView({ behavior: "smooth", block: "nearest" });
    });
  };

  const [ruleScope, setRuleScope] = useState<string>("__global__");
  const [ruleSavedBanner, setRuleSavedBanner] = useState(false);
  const [connTab, setConnTab] = useState<ConnectionItem["kind"] | "skill-market">("connectors");
  const [marketSearch, setMarketSearch] = useState("");
  const [marketCategory, setMarketCategory] = useState<"all" | SkillMarketCatalogItem["category"]>("all");
  const [marketRepo, setMarketRepo] = useState<string>("all");
  const [customSkillRepo, setCustomSkillRepo] = useState("");
  const [onlineSkillsByRepo, setOnlineSkillsByRepo] = useState<Record<string, OnlineSkillDTO[]>>({});
  const [onlineSkillsLoading, setOnlineSkillsLoading] = useState(false);
  const [onlineSkillsError, setOnlineSkillsError] = useState("");
  const [marketBusySlug, setMarketBusySlug] = useState<string>("");
  const [connectorView, setConnectorView] = useState<"installed" | "store">("installed");
  const [pluginView, setPluginView] = useState<"installed" | "store">("installed");
  const [hookView, setHookView] = useState<"installed" | "store">("installed");
  const [addingCustomPlugin, setAddingCustomPlugin] = useState(false);
  const [customPluginName, setCustomPluginName] = useState("");
  const [customPluginSource, setCustomPluginSource] = useState("");
  const [addingCustomHook, setAddingCustomHook] = useState(false);
  const [customHookEvent, setCustomHookEvent] = useState<"PreToolUse" | "PostToolUse" | "Stop" | "Notification">("PreToolUse");
  const [customHookName, setCustomHookName] = useState("");
  const [customHookCmd, setCustomHookCmd] = useState("");

  const fetchOnlineSkillRepo = async (repoSpec: string, force = false) => {
    const clean = repoSpec.trim();
    if (!clean || !onFetchOnlineSkills) return;
    if (!force && onlineSkillsByRepo[clean]) return;
    setOnlineSkillsLoading(true);
    setOnlineSkillsError("");
    try {
      const items = await onFetchOnlineSkills(clean);
      setOnlineSkillsByRepo((prev) => ({ ...prev, [clean]: Array.isArray(items) ? items : [] }));
    } catch (err) {
      setOnlineSkillsError(err instanceof Error ? err.message : String(err));
    } finally {
      setOnlineSkillsLoading(false);
    }
  };

  useEffect(() => {
    if (!open || page !== "connections" || connTab !== "skill-market") return;
    if (marketRepo.includes("/")) {
      void fetchOnlineSkillRepo(marketRepo);
    }
  }, [open, page, connTab, marketRepo]);
  const [memSearch, setMemSearch] = useState("");
  const [selectedNoteId, setSelectedNoteId] = useState<string | null>(
    prefs.memoryNotes[0]?.id ?? null,
  );
  const [editingNoteId, setEditingNoteId] = useState<string | null>(null);
  const [editNoteDraft, setEditNoteDraft] = useState<{
    title: string;
    kind: MemoryNoteItem["kind"];
    scope: MemoryNoteItem["scope"];
    content: string;
  } | null>(null);
  const [hoveredStorageKey, setHoveredStorageKey] = useState<
    "history" | "dump" | "cache" | "index" | null
  >(null);
  const [capturingShortcutId, setCapturingShortcutId] = useState<string | null>(null);
  const [addingProjectModal, setAddingProjectModal] = useState(false);
  const [newProjectNameInput, setNewProjectNameInput] = useState("");
  const [newProjectPath, setNewProjectPath] = useState("");
  const [addingMcp, setAddingMcp] = useState(false);
  const [mcpName, setMcpName] = useState("");
  const [mcpCmd, setMcpCmd] = useState("");
  const [fusionGroupFilter, setFusionGroupFilter] = useState<string>("__all__");
  const [addingFusionGroup, setAddingFusionGroup] = useState(false);
  const [newGroupName, setNewGroupName] = useState("");
  const [newGroupAccent, setNewGroupAccent] = useState(FUSION_GROUP_ACCENTS[5].hex);
  const [identityModal, setIdentityModal] = useState<{
    isNew: boolean;
    roleId: string;
    builtin: boolean;
    label: string;
    groupId: string;
    creatingGroup: boolean;
    inlineGroupName: string;
    inlineGroupAccent: string;
    description: string;
    systemPrompt: string;
    tier: "L2" | "L3";
    mode: "pool" | "pinned";
    pinnedModel: string;
    effort: string;
  } | null>(null);
  const [statusToast, setStatusToast] = useState<{ text: string; tone: "ok" | "error" } | null>(null);
  const [probingProgramId, setProbingProgramId] = useState<string>("");
  const [oauthBusyId, setOauthBusyId] = useState<string>("");
  const [oauthDevicePrompts, setOauthDevicePrompts] = useState<
    Record<string, { userCode: string; authUrl: string }>
  >({});
  const [discoveringExt, setDiscoveringExt] = useState<boolean>(false);
  const [checkingUpdate, setCheckingUpdate] = useState<boolean>(false);
  const toastTimerRef = useRef<number | null>(null);

  const wpFileRef = useRef<HTMLInputElement>(null);
  const avatarFileRef = useRef<HTMLInputElement>(null);
  const soundFileRefs = useRef<Record<string, HTMLInputElement | null>>({});

  useEffect(() => {
    if (open) setPage(initialPage);
  }, [open, initialPage]);

  // Capture custom keyboard shortcut combination when a Shortcuts row is recording (#29)
  useEffect(() => {
    if (!capturingShortcutId) return;
    const onKeyDown = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (["Control", "Shift", "Alt", "Meta"].includes(e.key)) return;
      if (e.key === "Escape") {
        setCapturingShortcutId(null);
        return;
      }
      const parts: string[] = [];
      if (e.ctrlKey || e.metaKey) parts.push("Ctrl");
      if (e.altKey) parts.push("Alt");
      if (e.shiftKey) parts.push("Shift");
      const k = e.key.length === 1 ? e.key.toUpperCase() : e.key;
      parts.push(k);
      const combo = parts.join("+");
      onChangePrefs({
        shortcuts: prefs.shortcuts.map((sc) =>
          sc.id === capturingShortcutId ? { ...sc, keys: combo } : sc,
        ),
      });
      setCapturingShortcutId(null);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [capturingShortcutId, prefs.shortcuts, onChangePrefs]);

  const lang: LanguageCode = settings.language;

  // 13 Pages: Coding has its own dedicated tab; Shortcuts sits directly ABOVE About (#29).
  const pages: Array<{ id: SettingsPageId; label: string; icon: ReactNode; badge?: number }> = [
    { id: "appearance", label: t(lang, "settings.nav.appearance"), icon: <Brush className="h-4 w-4" /> },
    { id: "providers", label: t(lang, "settings.nav.providers"), icon: <KeyRound className="h-4 w-4" /> },
    { id: "sessions", label: t(lang, "settings.nav.sessions"), icon: <Layers className="h-4 w-4" /> },
    { id: "fusion", label: t(lang, "settings.nav.fusion"), icon: <Sparkles className="h-4 w-4" /> },
    { id: "coding", label: t(lang, "settings.nav.coding"), icon: <Code2 className="h-4 w-4" /> },
    { id: "customization", label: t(lang, "settings.nav.customization"), icon: <SlidersHorizontal className="h-4 w-4" /> },
    {
      id: "memory",
      label: t(lang, "settings.nav.memory"),
      icon: <Brain className="h-4 w-4" />,
      badge: prefs.memoryMuteNotify
        ? undefined
        : prefs.memoryNotes.filter((n) => n.status === "pending").length || undefined,
    },
    { id: "programs", label: t(lang, "settings.nav.programs"), icon: <Cpu className="h-4 w-4" /> },
    { id: "projects", label: t(lang, "settings.nav.projects"), icon: <FolderOpen className="h-4 w-4" /> },
    { id: "connections", label: t(lang, "settings.nav.connections"), icon: <Plug className="h-4 w-4" /> },
    { id: "storage", label: t(lang, "settings.nav.storage"), icon: <HardDrive className="h-4 w-4" /> },
    { id: "shortcuts", label: t(lang, "settings.nav.shortcuts"), icon: <Keyboard className="h-4 w-4" /> },
    { id: "about", label: t(lang, "settings.nav.about"), icon: <Info className="h-4 w-4" /> },
  ];

  const notify = (msg: string, tone: "ok" | "error" = "ok") => {
    setStatusToast({ text: msg, tone });
    if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => setStatusToast(null), 3200);
  };

  // Dynamic model list strictly respecting user's visible toggles in Accounts & Models (#14, #17),
  // appending a compact provider tag whenever two different backends expose the same model name.
  const availableModels = useMemo(() => {
    const rawItems: Array<{ value: string; label: string; providerTag: string; norm: string }> = [];
    const seen = new Set<string>();
    const hidden = new Set(prefs.hiddenModels ?? []);
    const labelCounts = new Map<string, number>();
    for (const p of providers) {
      if (!p.enabled || p.status !== "connected") continue;
      const pTag = shortProviderTag(p);
      for (const m of p.models) {
        if (!m.id || seen.has(m.id)) continue;
        if (hidden.has(m.id)) continue;
        seen.add(m.id);
        const label = m.label || m.id;
        const norm = normalizeModelLabelForCollision(label);
        labelCounts.set(norm, (labelCounts.get(norm) ?? 0) + 1);
        rawItems.push({ value: m.id, label, providerTag: pTag, norm });
      }
    }
    const out = rawItems.map((item) => ({
      value: item.value,
      label:
        (labelCounts.get(item.norm) ?? 0) > 1
          ? `${item.label} · ${item.providerTag}`
          : item.label,
    }));
    if (out.length === 0 && !liveBackend) {
      return ALL_MODELS.filter((m) => !hidden.has(m)).map((m) => ({ value: m, label: m }));
    }
    return out;
  }, [providers, prefs.hiddenModels, liveBackend]);

  // Fusion model selectors ALWAYS display backend prefix (e.g. "GPT Plan · GPT-6.3-Astra").
  const fusionModelOptions = useMemo(() => {
    const out: Array<{ value: string; label: string }> = [];
    const seen = new Set<string>();
    const hidden = new Set(prefs.hiddenModels ?? []);
    for (const p of providers) {
      if (!p.enabled || p.status !== "connected") continue;
      const pTag = shortProviderTag(p);
      for (const m of p.models) {
        if (!m.id || seen.has(m.id)) continue;
        if (hidden.has(m.id) || (m.label && hidden.has(m.label))) continue;
        seen.add(m.id);
        const cleanName = m.label || getModelDisplayLabel(providers, m.id) || m.id;
        out.push({ value: m.id, label: `${pTag} · ${cleanName}` });
      }
    }
    if (out.length === 0 && !liveBackend) {
      return ALL_MODELS.filter((m) => !hidden.has(m)).map((m) => ({ value: m, label: m }));
    }
    return out;
  }, [providers, prefs.hiddenModels, liveBackend]);

  const fusionModelOptionsWithCurrent = (current?: string) => {
    const clean = (current ?? "").trim();
    if (clean && !fusionModelOptions.some((o) => o.value === clean)) {
      const owner = findOwningProvider(providers, clean);
      const cleanName = getModelDisplayLabel(providers, clean) || clean;
      const label = owner ? `${shortProviderTag(owner)} · ${cleanName}` : cleanName;
      return [{ value: clean, label }, ...fusionModelOptions];
    }
    if (fusionModelOptions.length === 0) {
      return [{ value: "", label: lang === "zh-CN" ? "（未启用可用模型）" : "(No visible models)" }];
    }
    return fusionModelOptions;
  };

  const effortOptionsFor = (modelKey?: string) => {
    const list = getEffortsForModel(providers, modelKey || "", prefs.disabledModelEfforts);
    return list.map((ef) => ({ value: ef, label: formatEffortLabel(ef, lang) }));
  };

  const handleWallpaperPick = (file: File | undefined) => {
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === "string") {
        onChangeInterface({ backgroundImage: reader.result });
      }
    };
    reader.readAsDataURL(file);
  };

  const setModelsVisible = (modelIds: string[], visible: boolean) => {
    const next = visible
      ? prefs.hiddenModels.filter((id) => !modelIds.includes(id))
      : Array.from(new Set([...prefs.hiddenModels, ...modelIds]));
    onChangePrefs({ hiddenModels: next });
  };

  const currentRuleText =
    ruleScope === "__global__"
      ? prefs.globalAgentsMd
      : (prefs.projectAgentsMd[ruleScope] ?? "");

  const updateRuleText = (next: string) => {
    if (ruleScope === "__global__") {
      onChangePrefs({ globalAgentsMd: next });
    } else {
      onChangePrefs({
        projectAgentsMd: { ...prefs.projectAgentsMd, [ruleScope]: next },
      });
    }
    setRuleSavedBanner(false);
  };

  const filteredNotes = useMemo(() => {
    const q = memSearch.trim().toLowerCase();
    if (!q) return prefs.memoryNotes;
    return prefs.memoryNotes.filter(
      (n) => n.title.toLowerCase().includes(q) || n.content.toLowerCase().includes(q),
    );
  }, [memSearch, prefs.memoryNotes]);

  const matchIds = useMemo(() => {
    if (!memSearch.trim()) return null;
    return new Set(filteredNotes.map((n) => n.id));
  }, [memSearch, filteredNotes]);

  const storageSum =
    prefs.storageShares.history +
    prefs.storageShares.dump +
    prefs.storageShares.cache +
    prefs.storageShares.index;

  const totalUsedMiB =
    prefs.storageUsedMiB.history +
    prefs.storageUsedMiB.dump +
    prefs.storageUsedMiB.cache +
    prefs.storageUsedMiB.index;

  const storageWedges = useMemo(
    () => buildStorageWedges(prefs.storageUsedMiB, totalUsedMiB, 64, 64, 52),
    [prefs.storageUsedMiB, totalUsedMiB],
  );

  const activePageMeta = pages.find((p) => p.id === page) ?? pages[0];

  const updateRoleBinding = (
    roleId: FusionRoleBinding["roleId"],
    patch: Partial<FusionRoleBinding>,
  ) => {
    onChangePrefs({
      fusionRoleBindings: prefs.fusionRoleBindings.map((r) =>
        r.roleId === roleId ? { ...r, ...patch } : r,
      ),
    });
  };

  const openNewIdentityModal = () => {
    const preferredGroup =
      fusionGroupFilter !== "__all__"
        ? fusionGroupFilter
        : prefs.fusionGroups[0]?.groupId ?? "coders";
    setIdentityModal({
      isNew: true,
      roleId: "",
      builtin: false,
      label: "",
      groupId: preferredGroup,
      creatingGroup: false,
      inlineGroupName: "",
      inlineGroupAccent: FUSION_GROUP_ACCENTS[5].hex,
      description: "",
      systemPrompt: "",
      tier: "L2",
      mode: "pool",
      pinnedModel: availableModels[0]?.value || "",
      effort: "medium",
    });
  };

  const openEditIdentityModal = (role: FusionRoleBinding) => {
    setIdentityModal({
      isNew: false,
      roleId: role.roleId,
      builtin: Boolean(role.builtin),
      label: role.label,
      groupId: role.groupId || "coders",
      creatingGroup: false,
      inlineGroupName: "",
      inlineGroupAccent: FUSION_GROUP_ACCENTS[5].hex,
      description: role.description ?? "",
      systemPrompt: role.systemPrompt ?? "",
      tier: role.tier,
      mode: role.mode,
      pinnedModel: role.pinnedModel,
      effort: role.effort,
    });
  };

  const handleCreateFusionGroup = () => {
    const cleanName = newGroupName.trim();
    if (!cleanName) return;
    const baseSlug = slugifyFusionId(cleanName, `group-${Date.now()}`);
    const existing = prefs.fusionGroups.find(
      (g) => g.groupId === baseSlug || g.name.toLowerCase() === cleanName.toLowerCase(),
    );
    if (existing) {
      setFusionGroupFilter(existing.groupId);
      setAddingFusionGroup(false);
      setNewGroupName("");
      return;
    }
    const created: FusionGroupSpec = {
      groupId: baseSlug,
      name: cleanName,
      accent: newGroupAccent,
      builtin: false,
    };
    onChangePrefs({ fusionGroups: [...prefs.fusionGroups, created] });
    setFusionGroupFilter(created.groupId);
    setAddingFusionGroup(false);
    setNewGroupName("");
    notify(lang === "zh-CN" ? `已创建分组 ${cleanName}` : `Created group ${cleanName}`);
  };

  const handleDeleteFusionGroup = (groupId: string) => {
    const inUse = prefs.fusionRoleBindings.some((r) => r.groupId === groupId);
    if (inUse) {
      notify(
        lang === "zh-CN"
          ? "该分组下仍有身份，请先移出或删除身份"
          : "Reassign or remove identities in this group first",
      );
      return;
    }
    onChangePrefs({
      fusionGroups: prefs.fusionGroups.filter((g) => g.groupId !== groupId),
    });
    if (fusionGroupFilter === groupId) setFusionGroupFilter("__all__");
  };

  const handleSaveIdentityModal = () => {
    if (!identityModal) return;
    const cleanLabel = identityModal.label.trim();
    if (!cleanLabel) return;

    let nextGroups = prefs.fusionGroups;
    let resolvedGroupId = identityModal.groupId;

    if (identityModal.creatingGroup) {
      const gName = identityModal.inlineGroupName.trim();
      if (!gName) return;
      const gSlug = slugifyFusionId(gName, `group-${Date.now()}`);
      const existing = nextGroups.find(
        (g) => g.groupId === gSlug || g.name.toLowerCase() === gName.toLowerCase(),
      );
      if (existing) {
        resolvedGroupId = existing.groupId;
      } else {
        resolvedGroupId = gSlug;
        nextGroups = [
          ...nextGroups,
          { groupId: gSlug, name: gName, accent: identityModal.inlineGroupAccent, builtin: false },
        ];
      }
    }

    if (identityModal.isNew) {
      let nextRoleId = slugifyFusionId(cleanLabel, `role-${Date.now()}`);
      if (prefs.fusionRoleBindings.some((r) => r.roleId === nextRoleId)) {
        nextRoleId = `${nextRoleId}-${Date.now().toString(36).slice(-3)}`;
      }
      const created: FusionRoleBinding = {
        roleId: nextRoleId,
        groupId: resolvedGroupId,
        label: cleanLabel,
        zhLabel: cleanLabel,
        description: identityModal.description.trim(),
        systemPrompt: identityModal.systemPrompt.trim(),
        tier: identityModal.tier,
        mode: identityModal.mode,
        pinnedModel: identityModal.pinnedModel,
        effort: identityModal.effort,
        builtin: false,
      };
      onChangePrefs({
        fusionGroups: nextGroups,
        fusionRoleBindings: [...prefs.fusionRoleBindings, created],
      });
      notify(lang === "zh-CN" ? `已新增身份 ${cleanLabel}` : `Added identity ${cleanLabel}`);
    } else {
      onChangePrefs({
        fusionGroups: nextGroups,
        fusionRoleBindings: prefs.fusionRoleBindings.map((r) =>
          r.roleId === identityModal.roleId
            ? {
                ...r,
                label: r.builtin ? r.label : cleanLabel,
                zhLabel: r.builtin ? r.zhLabel : cleanLabel,
                groupId: resolvedGroupId,
                description: identityModal.description.trim(),
                systemPrompt: identityModal.systemPrompt.trim(),
                tier: identityModal.tier,
                mode: identityModal.mode,
                pinnedModel: identityModal.pinnedModel,
                effort: identityModal.effort,
              }
            : r,
        ),
      });
      notify(lang === "zh-CN" ? `已更新身份 ${cleanLabel}` : `Updated identity ${cleanLabel}`);
    }
    setIdentityModal(null);
  };

  const handleDeleteIdentity = (roleId: string) => {
    const target = prefs.fusionRoleBindings.find((r) => r.roleId === roleId);
    if (!target || target.builtin) return;
    onChangePrefs({
      fusionRoleBindings: prefs.fusionRoleBindings.filter((r) => r.roleId !== roleId),
    });
    if (identityModal?.roleId === roleId) setIdentityModal(null);
    notify(lang === "zh-CN" ? `已删除身份 ${target.label}` : `Removed identity ${target.label}`);
  };

  const prefTierLabel =
    prefs.fusionPreference <= 20
      ? lang === "zh-CN"
        ? "极致成本优先"
        : "Cost Priority"
      : prefs.fusionPreference <= 45
        ? lang === "zh-CN"
          ? "偏向经济"
          : "Cost Leaning"
        : prefs.fusionPreference <= 65
          ? lang === "zh-CN"
            ? "成本 / 质量均衡"
            : "Balanced"
          : prefs.fusionPreference <= 85
            ? lang === "zh-CN"
              ? "偏向深度推理"
              : "Quality Leaning"
            : lang === "zh-CN"
              ? "极致质量优先"
              : "Quality Priority";

  return (
    <>
    <AnimatePresence>
      {open && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.16 }}
            onClick={onClose}
            className="absolute inset-0 bg-black/32 backdrop-blur-[4px]"
          />

          <motion.div
            role="dialog"
            data-settings-modal="true"
            aria-modal="true"
            aria-label={t(lang, "sidebar.settings")}
            initial={{ opacity: 0, scale: 0.97, y: 8 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.97, y: 8 }}
            transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
            className="relative z-10 flex h-[min(780px,90vh)] w-[min(1000px,94vw)] overflow-hidden rounded-[14px] border"
            style={{
              background: "var(--bg-settings-body)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
            }}
          >
            {/* LEFT 12-PAGE NAVIGATION RAIL (#32 darker background & deeper text, #30 zero footer text/divider) */}
            <nav
              data-settings-rail="true"
              className="flex w-[212px] shrink-0 flex-col border-r p-3 select-none"
              style={{
                background: "var(--bg-settings-rail)",
                borderColor: "var(--border)",
              }}
            >
              <div className="mb-3 flex items-center gap-2 px-2.5 pt-1">
                <img
                  src="./icon/app_icon.png"
                  alt="WittyWorkGo"
                  className="h-5 w-5 rounded-[4px] border object-cover"
                  style={{ borderColor: "var(--border-strong)" }}
                />
                <span className="text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {t(lang, "sidebar.settings")}
                </span>
              </div>

              <div className="flex-1 space-y-0.5 overflow-y-auto">
                {pages.map((item) => {
                  const active = item.id === page;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => setPage(item.id)}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-2.5 py-2 text-left text-[12.5px]"
                      style={{
                        background: active ? "var(--accent-tint)" : "transparent",
                        borderColor: active ? "var(--border-active)" : "transparent",
                        boxShadow: active ? "inset 3px 0 0 var(--accent)" : "none",
                        color: active ? "var(--accent-ink)" : "var(--text-primary)",
                        fontWeight: active ? 600 : 500,
                      }}
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <span style={{ color: active ? "var(--accent)" : "var(--text-body)" }}>
                          {item.icon}
                        </span>
                        <span className="truncate">{item.label}</span>
                      </span>
                      {item.badge && (
                        <span
                          className="font-code rounded-full px-1.5 py-0.5 text-[10px] font-semibold"
                          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                        >
                          {item.badge}
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>
            </nav>

            {/* RIGHT ACTIVE SETTINGS PAGE BODY (+ #31 bottom-right Dragon watermark!) */}
            <div className="relative flex min-w-0 flex-1 flex-col overflow-hidden">
              {/* Subtle enlarged rotated faded Dragon watermark in Settings bottom-right corner (#31) */}
              <div
                aria-hidden="true"
                className="pointer-events-none absolute right-5 bottom-[-10px] z-0 hidden sm:block"
                style={{
                  WebkitMaskImage:
                    "radial-gradient(ellipse 75% 75% at 60% 60%, black 30%, transparent 90%)",
                  maskImage:
                    "radial-gradient(ellipse 75% 75% at 60% 60%, black 30%, transparent 90%)",
                }}
              >
                <svg
                  width="210"
                  height="210"
                  viewBox={DRAGON_VIEWBOX}
                  fill="var(--accent)"
                  style={{
                    opacity: resolvedTheme === "dark" ? 0.065 : 0.05,
                    transform: "scaleX(-1)",
                  }}
                >
                  <path d={DRAGON_PATH} />
                </svg>
              </div>

              {/* Top header */}
              <div
                className="relative z-10 flex h-[54px] shrink-0 items-center justify-between border-b px-6 select-none"
                style={{ borderColor: "var(--border)" }}
              >
                <div className="flex items-center gap-2.5">
                  <span style={{ color: "var(--accent)" }}>{activePageMeta.icon}</span>
                  <h3 className="text-[15px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {activePageMeta.label}
                  </h3>
                  {statusToast && (
                    <span
                      className="ml-2 inline-flex max-w-[440px] items-center gap-1 truncate rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                      style={
                        statusToast.tone === "error"
                          ? { background: "rgba(209, 59, 75, 0.12)", color: "var(--status-err)" }
                          : { background: "var(--status-ok-bg)", color: "var(--status-ok)" }
                      }
                    >
                      {statusToast.tone === "error" ? (
                        <AlertCircle className="h-3 w-3 shrink-0" />
                      ) : (
                        <Check className="h-3 w-3 shrink-0" />
                      )}
                      <span className="truncate">{statusToast.text}</span>
                    </span>
                  )}
                </div>

                <button
                  type="button"
                  onClick={onClose}
                  aria-label="Close settings"
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              {/* Scrollable page content */}
              <div className="relative z-10 min-h-0 flex-1 overflow-y-auto px-6 py-4">
                {/* 1. APPEARANCE & INTERFACE (#23 clean Light/Dark/System, Language without (), Surface Opacity) */}
                {page === "appearance" && (
                  <div>
                    <SectionHeading>{t(lang, "appearance.title")}</SectionHeading>

                    <SettingRow label={t(lang, "appearance.theme")}>
                      <SegControl
                        value={settings.theme}
                        onChange={(theme) => onChangeInterface({ theme })}
                        options={[
                          { id: "light", label: t(lang, "appearance.theme.light") },
                          { id: "dark", label: t(lang, "appearance.theme.dark") },
                          { id: "system", label: t(lang, "appearance.theme.system") },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.language")}>
                      <SegControl
                        value={settings.language}
                        onChange={(language) => onChangeInterface({ language })}
                        options={[
                          { id: "en-US", label: "English" },
                          { id: "zh-CN", label: "简体中文" },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow
                      label={t(lang, "appearance.density")}
                      hint={t(lang, "appearance.density.hint")}
                    >
                      <div className="flex items-center gap-3">
                        <input
                          type="range"
                          min={0.9}
                          max={1.0}
                          step={0.01}
                          value={settings.panelDensity}
                          onChange={(e) =>
                            onChangeInterface({ panelDensity: Number(e.target.value) })
                          }
                          className="w-36 accent-[var(--accent)]"
                        />
                        <span className="font-code w-10 text-right text-[12px] font-semibold" style={{ color: "var(--accent-ink)" }}>
                          {Math.round(settings.panelDensity * 100)}%
                        </span>
                      </div>
                    </SettingRow>

                    <SettingRow
                      label={t(lang, "appearance.wallpaper")}
                      hint={
                        lang === "zh-CN"
                          ? "底图拥有独立透明度（0–100%）与模糊度，不继承上方磨砂面板不透明度。"
                          : "Background uses independent opacity (0–100%) & blur, decoupled from panel surface opacity."
                      }
                    >
                      <div className="flex flex-col items-end gap-2">
                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={async () => {
                              if (isNativeWails && onImportWallpaperNative) {
                                try {
                                  const importedUrl = await onImportWallpaperNative();
                                  if (importedUrl) {
                                    notify(
                                      lang === "zh-CN"
                                        ? "已导入自定义壁纸并应用"
                                        : "Custom wallpaper imported",
                                    );
                                  }
                                } catch (err) {
                                  notify(String(err instanceof Error ? err.message : err), "error");
                                }
                                return;
                              }
                              wpFileRef.current?.click();
                            }}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          >
                            <Upload className="h-3.5 w-3.5" />
                            <span>{t(lang, "appearance.wallpaper.choose")}</span>
                          </button>
                          {settings.backgroundImage && (
                            <button
                              type="button"
                              onClick={() => {
                                if (onClearWallpaper) {
                                  void onClearWallpaper();
                                } else {
                                  onChangeInterface({ backgroundImage: "" });
                                }
                              }}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[12px]"
                              style={{
                                background: "var(--bg-card-soft)",
                                borderColor: "var(--border)",
                                color: "var(--status-err)",
                              }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              <span>{t(lang, "appearance.wallpaper.clear")}</span>
                            </button>
                          )}
                          <input
                            ref={wpFileRef}
                            type="file"
                            accept="image/*"
                            className="hidden"
                            onChange={(e) => handleWallpaperPick(e.target.files?.[0])}
                          />
                        </div>
                        <div className="flex flex-wrap items-center justify-end gap-4 text-[11px]" style={{ color: "var(--text-secondary)" }}>
                          <label className="flex items-center gap-1.5">
                            <span>{lang === "zh-CN" ? "背景透明度" : "Background Opacity"}</span>
                            <input
                              type="range"
                              data-bg-opacity-slider="true"
                              min={0}
                              max={1}
                              step={0.01}
                              value={settings.backgroundOpacity}
                              onChange={(e) =>
                                onChangeInterface({ backgroundOpacity: Number(e.target.value) })
                              }
                              className="w-24 accent-[var(--accent)]"
                            />
                            <span className="font-code w-9 text-right">{Math.round(settings.backgroundOpacity * 100)}%</span>
                          </label>
                          <label className="flex items-center gap-1.5">
                            <span>{t(lang, "appearance.wallpaper.blur")}</span>
                            <input
                              type="range"
                              min={0}
                              max={24}
                              step={1}
                              value={settings.backgroundBlur}
                              onChange={(e) =>
                                onChangeInterface({ backgroundBlur: Number(e.target.value) })
                              }
                              className="w-20 accent-[var(--accent)]"
                            />
                            <span className="font-code w-8 text-right">{settings.backgroundBlur}px</span>
                          </label>
                        </div>
                      </div>
                    </SettingRow>

                    <SectionHeading>{t(lang, "appearance.typography")}</SectionHeading>

                    <SettingRow label={t(lang, "appearance.font_ui")}>
                      <SelectField
                        value={settings.fontFamily}
                        onChange={(fontFamily) => onChangeInterface({ fontFamily })}
                        options={[
                          {
                            value: "",
                            label:
                              lang === "zh-CN"
                                ? "系统默认 (Segoe UI Variable / Inter)"
                                : "System Default (Segoe UI Variable / Inter)",
                          },
                          {
                            value: '"Segoe UI Variable Text", "Inter", "Segoe UI", system-ui, sans-serif',
                            label: "Segoe UI Variable / Inter",
                          },
                          {
                            value: '"Microsoft YaHei UI", "PingFang SC", "Segoe UI", sans-serif',
                            label: "Microsoft YaHei UI / PingFang",
                          },
                          {
                            value: '"Segoe UI", system-ui, -apple-system, sans-serif',
                            label: "Segoe UI Classic",
                          },
                          {
                            value: "system-ui, -apple-system, BlinkMacSystemFont, sans-serif",
                            label: "Native System UI",
                          },
                        ]}
                        className="h-[32px] min-w-[240px] rounded-[7px]"
                        style={{ background: "var(--bg-card)" }}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.font_mono")}>
                      <SelectField
                        value={settings.monoFontFamily}
                        onChange={(monoFontFamily) => onChangeInterface({ monoFontFamily })}
                        options={[
                          {
                            value: "",
                            label:
                              lang === "zh-CN"
                                ? "系统默认 (JetBrains Mono / Cascadia)"
                                : "System Default (JetBrains Mono / Cascadia)",
                          },
                          {
                            value: '"JetBrains Mono", "Cascadia Mono", "Consolas", monospace',
                            label: "JetBrains Mono / Cascadia",
                          },
                          {
                            value: '"Cascadia Code", "Cascadia Mono", "Consolas", monospace',
                            label: "Cascadia Code",
                          },
                          {
                            value: '"Consolas", "Courier New", monospace',
                            label: "Consolas",
                          },
                          {
                            value: "ui-monospace, SFMono-Regular, Menlo, monospace",
                            label: "System Monospace",
                          },
                        ]}
                        className="font-code h-[32px] min-w-[240px] rounded-[7px]"
                        style={{ background: "var(--bg-card)" }}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.font_size")}>
                      <div className="flex items-center gap-3">
                        <input
                          type="range"
                          min={12}
                          max={20}
                          step={1}
                          value={settings.fontSize}
                          onChange={(e) =>
                            onChangeInterface({ fontSize: Number(e.target.value) })
                          }
                          className="w-32 accent-[var(--accent)]"
                        />
                        <span className="font-code w-10 text-right text-[12px]" style={{ color: "var(--text-primary)" }}>
                          {settings.fontSize}px
                        </span>
                      </div>
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.zoom")}>
                      <div className="flex items-center gap-3">
                        <input
                          type="range"
                          min={0.85}
                          max={1.3}
                          step={0.05}
                          value={settings.zoom}
                          onChange={(e) =>
                            onChangeInterface({ zoom: Number(e.target.value) })
                          }
                          className="w-32 accent-[var(--accent)]"
                        />
                        <span className="font-code w-10 text-right text-[12px]" style={{ color: "var(--text-primary)" }}>
                          {Math.round(settings.zoom * 100)}%
                        </span>
                      </div>
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.accent")}>
                      <SegControl
                        value={settings.accentMode}
                        onChange={(accentMode) => onChangeInterface({ accentMode })}
                        options={[
                          { id: "fixed", label: t(lang, "appearance.accent.fixed") },
                          { id: "aaf", label: t(lang, "appearance.accent.aaf") },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.reduced_motion")}>
                      <ToggleSwitch
                        checked={settings.reducedMotion}
                        onChange={(reducedMotion) => onChangeInterface({ reducedMotion })}
                        ariaLabel={t(lang, "appearance.reduced_motion")}
                      />
                    </SettingRow>

                    <div className="pt-4">
                      <button
                        type="button"
                        onClick={() => {
                          onResetInterface();
                          notify(lang === "zh-CN" ? "已恢复默认界面设置" : "Interface defaults restored");
                        }}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        <RotateCcw className="h-3.5 w-3.5" />
                        <span>{t(lang, "appearance.reset")}</span>
                      </button>
                    </div>
                  </div>
                )}

                {/* 2. ACCOUNTS & MODELS */}
                {page === "providers" && (
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-end gap-2">
                      {onRefreshProviders && (
                        <button
                          type="button"
                          disabled={refreshingProviders}
                          onClick={async () => {
                            setRefreshingProviders(true);
                            try {
                              await onRefreshProviders();
                              notify(
                                lang === "zh-CN"
                                  ? "已完成账号与模型连通性检测"
                                  : "Provider connectivity check complete",
                              );
                            } catch (err) {
                              notify(String(err instanceof Error ? err.message : err), "error");
                            } finally {
                              setRefreshingProviders(false);
                            }
                          }}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium disabled:cursor-wait disabled:opacity-65"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        >
                          <RefreshCw className={`h-3.5 w-3.5${refreshingProviders ? " animate-spin" : ""}`} />
                          <span>{lang === "zh-CN" ? "检测连通性" : "Refresh Status"}</span>
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => {
                          if (addingByok && !editingByokId) {
                            resetByokDraft();
                            setAddingByok(false);
                          } else {
                            resetByokDraft();
                            setByokPreset("openai");
                            setByokName("OpenAI Compatible BYOK");
                            setByokProtocol("openai-responses");
                            setByokUrl("https://api.openai.com/v1");
                            setByokKeyMode("env");
                            setByokKeyHint("OPENAI_API_KEY");
                            setAddingByok(true);
                          }
                        }}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-semibold"
                        style={{
                          background: "var(--accent)",
                          borderColor: "var(--accent)",
                          color: "var(--accent-text)",
                        }}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        <span>{lang === "zh-CN" ? "新建 API 提供商 (BYOK)" : "New API Provider (BYOK)"}</span>
                      </button>
                    </div>

                    {addingByok && (
                      <div
                        ref={byokFormRef}
                        className="space-y-3 rounded-[10px] border p-4"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {editingByokId
                              ? lang === "zh-CN"
                                ? `编辑 API 提供商：${byokName || "BYOK"}`
                                : `Edit API Provider: ${byokName || "BYOK"}`
                              : lang === "zh-CN"
                                ? "新建 API 提供商 (BYOK 完整配置)"
                                : "New API Provider (BYOK Config)"}
                          </div>
                          {/* Presets (#19) — only fill endpoint & auth hints, never inject placeholder models */}
                          <div className="flex flex-wrap gap-1">
                            {(
                              [
                                {
                                  id: "openai",
                                  label: "OpenAI",
                                  proto: "openai-responses" as const,
                                  url: "https://api.openai.com/v1",
                                  env: "OPENAI_API_KEY",
                                },
                                {
                                  id: "anthropic",
                                  label: "Anthropic",
                                  proto: "anthropic" as const,
                                  url: "https://api.anthropic.com",
                                  env: "ANTHROPIC_API_KEY",
                                },
                                {
                                  id: "gemini",
                                  label: "Gemini",
                                  proto: "gemini" as const,
                                  url: "https://generativelanguage.googleapis.com/v1beta",
                                  env: "GEMINI_API_KEY",
                                },
                                {
                                  id: "deepseek",
                                  label: "DeepSeek",
                                  proto: "openai-chat" as const,
                                  url: "https://api.deepseek.com/v1",
                                  env: "DEEPSEEK_API_KEY",
                                },
                                {
                                  id: "ollama",
                                  label: "Local Ollama",
                                  proto: "openai-chat" as const,
                                  url: "http://127.0.0.1:11434/v1",
                                  env: "",
                                },
                              ] as const
                            ).map((preset) => (
                              <button
                                key={preset.id}
                                type="button"
                                onClick={() => {
                                  setByokPreset(preset.id);
                                  setByokName(`${preset.label} BYOK`);
                                  setByokProtocol(preset.proto);
                                  setByokUrl(preset.url);
                                  setByokKeyMode(preset.env ? "env" : "none");
                                  setByokKeyHint(preset.env);
                                  setByokDiscoveredModels([]);
                                  setByokDiscoverFilter("");
                                  setByokDiscoverStatus(null);
                                }}
                                className="calm-ctl cursor-pointer rounded-full border px-2 py-0.5 text-[10.5px] font-medium"
                                style={{
                                  background: byokPreset === preset.id ? "var(--accent-tint)" : "var(--bg-card)",
                                  borderColor: byokPreset === preset.id ? "var(--border-active)" : "var(--border)",
                                  color: byokPreset === preset.id ? "var(--accent-ink)" : "var(--text-secondary)",
                                }}
                              >
                                {preset.label}
                              </button>
                            ))}
                          </div>
                        </div>

                        {/* Basic Connection Fields: Name + Protocol on Row 1, full-width Base URL on Row 2 */}
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <div>
                            <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN" ? "提供商名称" : "Provider Name"}
                            </label>
                            <input
                              type="text"
                              value={byokName}
                              onChange={(e) => setByokName(e.target.value)}
                              placeholder="OpenRouter / DeepSeek"
                              className="w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                              style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                            />
                          </div>
                          <div>
                            <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN" ? "API 协议标准" : "API Protocol"}
                            </label>
                            <SelectField
                              value={byokProtocol}
                              onChange={(next) => {
                                setByokProtocol(
                                  next as "openai-responses" | "openai-chat" | "anthropic" | "gemini",
                                );
                                setByokDiscoveredModels([]);
                                setByokDiscoverFilter("");
                                setByokDiscoverStatus(null);
                              }}
                              options={[
                                { value: "openai-responses", label: "OpenAI Responses" },
                                { value: "openai-chat", label: "OpenAI Chat Completions" },
                                { value: "anthropic", label: "Anthropic Messages" },
                                { value: "gemini", label: "Google Gemini REST" },
                              ]}
                              className="h-[32px] w-full"
                              style={{ background: "var(--bg-card)" }}
                            />
                          </div>
                        </div>

                        <div>
                          <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                            {lang === "zh-CN" ? "Base URL 端点" : "Base URL"}
                          </label>
                          <input
                            type="text"
                            value={byokUrl}
                            onChange={(e) => {
                              setByokUrl(e.target.value);
                              setByokDiscoveredModels([]);
                              setByokDiscoverFilter("");
                              setByokDiscoverStatus(null);
                            }}
                            placeholder="https://api.example.com/v1"
                            className="font-code w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                        </div>

                        {/* Credential Mode + Secret/Env Input */}
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <div>
                            <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN" ? "密钥托管模式" : "Key Mode"}
                            </label>
                            <SelectField
                              value={byokKeyMode}
                              onChange={(next) => setByokKeyMode(next as "env" | "protected" | "none")}
                              options={[
                                {
                                  value: "env",
                                  label: lang === "zh-CN" ? "环境变量名 (Env Var)" : "Environment Variable",
                                },
                                {
                                  value: "protected",
                                  label: lang === "zh-CN" ? "直接填入密钥（本机加密）" : "Direct API Key (Encrypted)",
                                },
                                {
                                  value: "none",
                                  label: lang === "zh-CN" ? "无需密钥 (本地服务)" : "No Key (Local Server)",
                                },
                              ]}
                              className="h-[32px] w-full"
                              style={{ background: "var(--bg-card)" }}
                            />
                          </div>
                          {byokKeyMode !== "none" && (
                            <div>
                              <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                                {byokKeyMode === "env"
                                  ? lang === "zh-CN"
                                    ? "环境变量名"
                                    : "Env Var Name"
                                  : "API Key"}
                              </label>
                              <input
                                type={byokKeyMode === "protected" ? "password" : "text"}
                                value={byokKeyMode === "env" ? byokKeyHint : byokSecretValue}
                                onChange={(e) =>
                                  byokKeyMode === "env"
                                    ? setByokKeyHint(e.target.value)
                                    : setByokSecretValue(e.target.value)
                                }
                                placeholder={
                                  byokKeyMode === "env"
                                    ? "OPENAI_API_KEY"
                                    : editingByokId
                                      ? lang === "zh-CN"
                                        ? "已加密保存（留空保留原密钥，输入可替换）"
                                        : "Saved encrypted (leave blank to keep)"
                                      : "sk-..."
                                }
                                className="font-code w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                                style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                              />
                            </div>
                          )}
                        </div>

                        {/* Models Table + Fetch from Server button (#19) */}
                        <div className="space-y-2 rounded-[8px] border p-2.5" style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}>
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <span className="text-[11.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? "模型能力清单 (上下文 / 输出 / 默认思考等级)" : "Models & Capabilities"}
                            </span>
                            <div className="flex items-center gap-1.5">
                              <button
                                type="button"
                                disabled={byokFetchingModels}
                                onClick={async () => {
                                  setByokFetchingModels(true);
                                  setByokDiscoverStatus(null);
                                  setByokDiscoverFilter("");
                                  try {
                                    let discovered: ProviderModelConfig[] = [];
                                    if (onDiscoverModels) {
                                      const liveFetched = await onDiscoverModels({
                                        providerId: editingByokId ?? undefined,
                                        apiProtocol: byokProtocol,
                                        baseUrl: byokUrl,
                                        keyMode: byokKeyMode,
                                        envVar: byokKeyHint,
                                        plaintextKey: byokSecretValue,
                                      });
                                      discovered = (liveFetched ?? []).map((m) => {
                                        const avail = normalizeByokEfforts(m.availableEfforts ?? m.efforts ?? []);
                                        const efforts = normalizeByokEfforts(m.efforts ?? []);
                                        return {
                                          ...m,
                                          label: m.label || m.id,
                                          efforts,
                                          availableEfforts: avail,
                                          defaultReasoning: deriveByokDefaultEffort(efforts, m.defaultReasoning),
                                        };
                                      });
                                    } else {
                                      const res = await fetch(`${byokUrl.replace(/\/$/, "")}/models`, {
                                        signal: AbortSignal.timeout(4000),
                                      });
                                      if (!res.ok) {
                                        throw new Error(`HTTP ${res.status}`);
                                      }
                                      const data = (await res.json()) as { data?: Array<{ id: string }> };
                                      if (Array.isArray(data.data)) {
                                        discovered = data.data
                                          .filter((d) => typeof d?.id === "string" && d.id.trim().length > 0)
                                          .map((d) => ({
                                            id: d.id,
                                            label: d.id,
                                            contextWindow: 128000,
                                            maxOutput: 16384,
                                            efforts: [],
                                            defaultReasoning: "",
                                            supportsImages: true,
                                          }));
                                      }
                                    }
                                    setByokDiscoveredModels(discovered);
                                    if (discovered.length > 0) {
                                      const msg =
                                        lang === "zh-CN"
                                          ? `已获取 ${discovered.length} 个模型，点选下方标签即可添加到清单`
                                          : `Fetched ${discovered.length} models — click below to add`;
                                      setByokDiscoverStatus({ ok: true, text: msg });
                                      notify(msg);
                                    } else {
                                      const msg =
                                        lang === "zh-CN"
                                          ? "服务端未返回任何模型，请检查 Base URL 与密钥，或手动点击「新增模型行」添加。"
                                          : "No models returned by server. Check Base URL & credentials, or click Add Row manually.";
                                      setByokDiscoverStatus({ ok: false, text: msg });
                                      notify(msg, "error");
                                    }
                                  } catch (err) {
                                    const rawErr = err instanceof Error ? err.message : String(err);
                                    const msg =
                                      lang === "zh-CN"
                                        ? `获取模型列表失败：${rawErr}`
                                        : `Failed to fetch models: ${rawErr}`;
                                    setByokDiscoveredModels([]);
                                    setByokDiscoverStatus({ ok: false, text: msg });
                                    notify(msg, "error");
                                  } finally {
                                    setByokFetchingModels(false);
                                  }
                                }}
                                className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2 py-1 text-[11px] font-medium disabled:cursor-wait disabled:opacity-65"
                                style={{ background: "var(--accent-tint)", borderColor: "var(--border-active)", color: "var(--accent-ink)" }}
                              >
                                <RefreshCw className={`h-3 w-3 ${byokFetchingModels ? "animate-spin" : ""}`} />
                                <span>{lang === "zh-CN" ? "从服务器获取模型" : "Fetch Models"}</span>
                              </button>
                              <button
                                type="button"
                                onClick={() =>
                                  setByokModelConfigs((prev) => [
                                    ...prev,
                                    {
                                      id: "",
                                      label: "",
                                      contextWindow: 128000,
                                      maxOutput: 16384,
                                      efforts: [],
                                      defaultReasoning: "",
                                      supportsImages:
                                        byokProtocol === "openai-responses" ||
                                        byokProtocol === "openai-chat" ||
                                        byokProtocol === "anthropic" ||
                                        byokProtocol === "gemini",
                                    },
                                  ])
                                }
                                className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2 py-1 text-[11px] font-medium"
                                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                              >
                                <Plus className="h-3 w-3" />
                                <span>{lang === "zh-CN" ? "新增模型行" : "Add Row"}</span>
                              </button>
                            </div>
                          </div>

                          {byokModelConfigs.length === 0 ? (
                            <div
                              className="rounded-[6px] border border-dashed px-3 py-4 text-center text-[11.5px]"
                              style={{
                                borderColor: "var(--border-strong)",
                                background: "var(--bg-card-soft)",
                                color: "var(--text-secondary)",
                              }}
                            >
                              {lang === "zh-CN"
                                ? "尚未添加模型。点击右上角「从服务器获取模型」后在下方点选，或点击「新增模型行」手动填写。"
                                : "No models added yet. Click \"Fetch Models\" to pick from server below, or \"Add Row\" to enter manually."}
                            </div>
                          ) : (
                            <div className="space-y-1.5">
                              <div className="grid grid-cols-[1.15fr_1fr_78px_74px_112px_44px_24px] gap-1.5 px-1 text-[10px] font-semibold" style={{ color: "var(--text-faint)" }}>
                                <span>Model ID</span>
                                <span>{lang === "zh-CN" ? "显示名" : "Display"}</span>
                                <span>Context</span>
                                <span>Max Out</span>
                                <span>{lang === "zh-CN" ? "思考等级 (多选)" : "Efforts"}</span>
                                <span>Vision</span>
                                <span />
                              </div>
                              {byokModelConfigs.map((mc, mIdx) => {
                                const availEffs = resolveByokRowAvailableEfforts(mc);
                                const rawSelectedEffs = normalizeByokEfforts(mc.efforts ?? []);
                                const selectedEffs =
                                  availEffs.length > 0
                                    ? rawSelectedEffs.filter((e) => availEffs.includes(e))
                                    : [];
                                const effSummary =
                                  availEffs.length === 0
                                    ? lang === "zh-CN"
                                      ? "不支持"
                                      : "N/A"
                                    : selectedEffs.length === 0
                                      ? lang === "zh-CN"
                                        ? "无"
                                        : "None"
                                      : selectedEffs.length === availEffs.length
                                        ? lang === "zh-CN"
                                          ? `全部 (${availEffs.length})`
                                          : `All (${availEffs.length})`
                                        : selectedEffs.length <= 2
                                          ? selectedEffs.map((e) => formatEffortLabel(e, lang)).join(", ")
                                          : `${selectedEffs.length} / ${availEffs.length}`;
                                return (
                                <div key={`mc-${mIdx}`} className="grid grid-cols-[1.15fr_1fr_78px_74px_112px_44px_24px] items-center gap-1.5">
                                  <input
                                    type="text"
                                    value={mc.id}
                                    placeholder={lang === "zh-CN" ? "模型 ID" : "model-id"}
                                    onChange={(e) => {
                                      const next = [...byokModelConfigs];
                                      next[mIdx] = {
                                        ...mc,
                                        id: e.target.value,
                                        availableEfforts: undefined,
                                      };
                                      setByokModelConfigs(next);
                                    }}
                                    className="font-code rounded border px-1.5 py-1 text-[11px] outline-none"
                                    style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                  />
                                  <input
                                    type="text"
                                    value={mc.label}
                                    placeholder={mc.id || (lang === "zh-CN" ? "显示名（可选）" : "Display name")}
                                    onChange={(e) => {
                                      const next = [...byokModelConfigs];
                                      next[mIdx] = { ...mc, label: e.target.value };
                                      setByokModelConfigs(next);
                                    }}
                                    className="rounded border px-1.5 py-1 text-[11px] outline-none"
                                    style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                  />
                                  <input
                                    type="number"
                                    value={mc.contextWindow}
                                    onChange={(e) => {
                                      const next = [...byokModelConfigs];
                                      next[mIdx] = { ...mc, contextWindow: Number(e.target.value) || 128000 };
                                      setByokModelConfigs(next);
                                    }}
                                    className="font-code rounded border px-1.5 py-1 text-right text-[11px] outline-none"
                                    style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                  />
                                  <input
                                    type="number"
                                    value={mc.maxOutput}
                                    onChange={(e) => {
                                      const next = [...byokModelConfigs];
                                      next[mIdx] = { ...mc, maxOutput: Number(e.target.value) || 16384 };
                                      setByokModelConfigs(next);
                                    }}
                                    className="font-code rounded border px-1.5 py-1 text-right text-[11px] outline-none"
                                    style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                  />
                                  <span
                                    className="min-w-0"
                                    title={
                                      availEffs.length === 0
                                        ? lang === "zh-CN"
                                          ? "该模型不支持思考等级调节"
                                          : "This model does not support reasoning effort levels"
                                        : selectedEffs.length > 0
                                          ? selectedEffs.map((e) => formatEffortLabel(e, lang)).join(", ")
                                          : lang === "zh-CN"
                                            ? "未启用思考等级"
                                            : "No reasoning efforts enabled"
                                    }
                                  >
                                    <MultiSelectField
                                      selectedValues={selectedEffs}
                                      minSelected={0}
                                      disabled={availEffs.length === 0}
                                      summaryLabel={effSummary}
                                      onChange={(nextSelected) => {
                                        const ordered = normalizeByokEfforts(nextSelected).filter((e) =>
                                          availEffs.includes(e),
                                        );
                                        const nextArr = [...byokModelConfigs];
                                        nextArr[mIdx] = {
                                          ...mc,
                                          efforts: ordered,
                                          availableEfforts: availEffs,
                                          defaultReasoning: deriveByokDefaultEffort(
                                            ordered,
                                            mc.defaultReasoning,
                                          ),
                                        };
                                        setByokModelConfigs(nextArr);
                                      }}
                                      options={availEffs.map((ef) => ({
                                        value: ef,
                                        label: formatEffortLabel(ef, lang),
                                      }))}
                                      className="h-[26px] w-full rounded px-1.5 text-[11px]"
                                      style={{
                                        background: "var(--bg-card-soft)",
                                        borderColor: "var(--border)",
                                        color:
                                          selectedEffs.length > 0
                                            ? "var(--text-primary)"
                                            : "var(--text-faint)",
                                      }}
                                    />
                                  </span>
                                  <label className="flex cursor-pointer justify-center">
                                    <input
                                      type="checkbox"
                                      checked={mc.supportsImages}
                                      onChange={(e) => {
                                        const next = [...byokModelConfigs];
                                        next[mIdx] = { ...mc, supportsImages: e.target.checked };
                                        setByokModelConfigs(next);
                                      }}
                                      className="accent-[var(--accent)]"
                                    />
                                  </label>
                                  <button
                                    type="button"
                                    title={lang === "zh-CN" ? "移除此模型" : "Remove model"}
                                    onClick={() =>
                                      setByokModelConfigs((prev) => prev.filter((_, idx) => idx !== mIdx))
                                    }
                                    className="flex h-6 w-6 cursor-pointer items-center justify-center rounded hover:opacity-80"
                                    style={{ color: "var(--status-err)" }}
                                  >
                                    <X className="h-3 w-3" />
                                  </button>
                                </div>
                                );
                              })}
                            </div>
                          )}

                          {/* Fetch status banner (when error or empty) */}
                          {byokDiscoverStatus && !byokDiscoverStatus.ok && (
                            <div
                              className="flex items-start gap-1.5 rounded-[6px] border px-2.5 py-1.5 text-[11px]"
                              style={{
                                background: "var(--status-err-bg)",
                                borderColor: "color-mix(in srgb, var(--status-err) 32%, var(--border))",
                                color: "var(--status-err)",
                              }}
                            >
                              <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                              <span>{byokDiscoverStatus.text}</span>
                            </div>
                          )}

                          {/* Discovered Models Click-to-Add Tray (matching legacy WittyCode UX) */}
                          {byokDiscoveredModels.length > 0 && (() => {
                            const needle = byokDiscoverFilter.trim().toLowerCase();
                            const filtered = needle
                              ? byokDiscoveredModels.filter(
                                  (m) =>
                                    m.id.toLowerCase().includes(needle) ||
                                    (m.label || "").toLowerCase().includes(needle),
                                )
                              : byokDiscoveredModels;
                            const addedIds = new Set(
                              byokModelConfigs.map((m) => m.id.trim()).filter(Boolean),
                            );
                            return (
                              <div
                                className="space-y-2 rounded-[7px] border p-2.5"
                                style={{
                                  background: "var(--bg-card-soft)",
                                  borderColor: "var(--border)",
                                }}
                              >
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                  <span className="text-[11px] font-medium" style={{ color: "var(--text-secondary)" }}>
                                    {lang === "zh-CN"
                                      ? `点击下方模型即可加入清单（已获取 ${byokDiscoveredModels.length} 个，已选 ${addedIds.size} 个）`
                                      : `Click a model to add (${byokDiscoveredModels.length} fetched, ${addedIds.size} added)`}
                                  </span>
                                  <div className="flex items-center gap-1.5">
                                    {byokDiscoveredModels.length > 8 && (
                                      <div className="relative flex items-center">
                                        <Search
                                          className="pointer-events-none absolute left-2 h-3 w-3"
                                          style={{ color: "var(--text-faint)" }}
                                        />
                                        <input
                                          type="text"
                                          value={byokDiscoverFilter}
                                          onChange={(e) => setByokDiscoverFilter(e.target.value)}
                                          placeholder={lang === "zh-CN" ? "筛选模型..." : "Filter models..."}
                                          className="w-[156px] rounded-[5px] border py-0.5 pl-6 pr-2 text-[11px] outline-none"
                                          style={{
                                            background: "var(--bg-card)",
                                            borderColor: "var(--border)",
                                            color: "var(--text-primary)",
                                          }}
                                        />
                                      </div>
                                    )}
                                    <button
                                      type="button"
                                      onClick={() => {
                                        setByokDiscoveredModels([]);
                                        setByokDiscoverFilter("");
                                        setByokDiscoverStatus(null);
                                      }}
                                      className="calm-ctl cursor-pointer rounded-[5px] border px-2 py-0.5 text-[10.5px]"
                                      style={{
                                        background: "var(--bg-card)",
                                        borderColor: "var(--border)",
                                        color: "var(--text-secondary)",
                                      }}
                                    >
                                      {lang === "zh-CN" ? "收起" : "Hide"}
                                    </button>
                                  </div>
                                </div>

                                <div className="flex max-h-[188px] flex-wrap gap-1.5 overflow-y-auto pr-0.5">
                                  {filtered.length === 0 ? (
                                    <span className="py-1 text-[11px]" style={{ color: "var(--text-faint)" }}>
                                      {lang === "zh-CN" ? "无匹配模型" : "No matching models"}
                                    </span>
                                  ) : (
                                    filtered.map((candidate) => {
                                      const have = addedIds.has(candidate.id.trim());
                                      const ctxShort = candidate.contextWindow
                                        ? formatContextWindowShort(candidate.contextWindow)
                                        : "";
                                      const tipParts = [
                                        candidate.label && candidate.label !== candidate.id
                                          ? candidate.label
                                          : "",
                                        candidate.contextWindow
                                          ? `Context ${formatContextWindowShort(candidate.contextWindow)}`
                                          : "",
                                        candidate.maxOutput
                                          ? `Max Out ${formatContextWindowShort(candidate.maxOutput)}`
                                          : "",
                                        have
                                          ? lang === "zh-CN"
                                            ? "已加入，点击移出"
                                            : "Added — click to remove"
                                          : lang === "zh-CN"
                                            ? "点击加入清单"
                                            : "Click to add",
                                      ].filter(Boolean);
                                      return (
                                        <button
                                          key={candidate.id}
                                          type="button"
                                          title={tipParts.join(" · ")}
                                          onClick={() => {
                                            if (have) {
                                              setByokModelConfigs((prev) =>
                                                prev.filter((m) => m.id.trim() !== candidate.id.trim()),
                                              );
                                            } else {
                                              const avail = normalizeByokEfforts(
                                                candidate.availableEfforts ?? candidate.efforts ?? [],
                                              );
                                              const efforts = normalizeByokEfforts(candidate.efforts ?? []);
                                              setByokModelConfigs((prev) => [
                                                ...prev.filter((m) => m.id.trim().length > 0),
                                                {
                                                  ...candidate,
                                                  label: candidate.label || candidate.id,
                                                  efforts,
                                                  availableEfforts: avail,
                                                  defaultReasoning: deriveByokDefaultEffort(
                                                    efforts,
                                                    candidate.defaultReasoning,
                                                  ),
                                                },
                                              ]);
                                            }
                                          }}
                                          className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2 py-1 text-[11px] transition-colors"
                                          style={{
                                            background: have ? "var(--accent-tint)" : "var(--bg-card)",
                                            borderColor: have ? "var(--border-active)" : "var(--border)",
                                            color: have ? "var(--accent-ink)" : "var(--text-primary)",
                                          }}
                                        >
                                          {have ? (
                                            <Check className="h-3 w-3 shrink-0" />
                                          ) : (
                                            <Plus
                                              className="h-3 w-3 shrink-0"
                                              style={{ color: "var(--text-faint)" }}
                                            />
                                          )}
                                          <span className="font-code">{candidate.id}</span>
                                          {ctxShort && (
                                            <span
                                              className="font-code text-[10px]"
                                              style={{
                                                color: have ? "var(--accent-ink)" : "var(--text-faint)",
                                                opacity: have ? 0.85 : 1,
                                              }}
                                            >
                                              · {ctxShort}
                                            </span>
                                          )}
                                        </button>
                                      );
                                    })
                                  )}
                                </div>
                              </div>
                            );
                          })()}
                        </div>

                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={async () => {
                              const name = byokName.trim() || "Custom BYOK";
                              const validModels = byokModelConfigs
                                .map((m) => {
                                  const avail = resolveByokRowAvailableEfforts(m);
                                  const efforts = normalizeByokEfforts(m.efforts ?? []).filter((e) =>
                                    avail.includes(e),
                                  );
                                  return {
                                    ...m,
                                    id: m.id.trim(),
                                    nativeId: m.id.trim(),
                                    label: m.label.trim() || m.id.trim(),
                                    efforts,
                                    availableEfforts: avail,
                                    defaultReasoning: deriveByokDefaultEffort(efforts, m.defaultReasoning),
                                  };
                                })
                                .filter((m) => m.id.length > 0);
                              if (validModels.length === 0) {
                                notify(
                                  lang === "zh-CN"
                                    ? "请至少添加一个模型（可点击「从服务器获取模型」点选，或手动新增模型行）"
                                    : "Please add at least one model before saving.",
                                  "error",
                                );
                                return;
                              }
                              const seenIds = new Set<string>();
                              for (const m of validModels) {
                                if (seenIds.has(m.id)) {
                                  notify(
                                    lang === "zh-CN"
                                      ? `存在重复的模型 ID：${m.id}`
                                      : `Duplicate model ID: ${m.id}`,
                                    "error",
                                  );
                                  return;
                                }
                                seenIds.add(m.id);
                              }
                              const isEdit = Boolean(editingByokId);
                              try {
                                await onAddByokProvider(
                                  {
                                    id: editingByokId || `byok-${Date.now()}`,
                                    name,
                                    kind: "byok",
                                    apiProtocol: byokProtocol,
                                    keyMode: byokKeyMode,
                                    keyHint: byokKeyHint,
                                    status: "connected",
                                    detail: `${byokUrl} · ${
                                      byokKeyMode === "env"
                                        ? `Env: ${byokKeyHint || "API_KEY"}`
                                        : byokKeyMode === "protected"
                                          ? "Encrypted"
                                          : "No Key"
                                    }`,
                                    baseUrl: byokUrl,
                                    modelsCount: validModels.length,
                                    enabled: true,
                                    models: validModels.map((m) => ({
                                      ...m,
                                      note: `${Math.round((m.contextWindow ?? 128000) / 1000)}K ctx`,
                                    })),
                                  },
                                  {
                                    plaintextKey: byokKeyMode === "protected" ? byokSecretValue : "",
                                    isEdit,
                                  },
                                );
                                resetByokDraft();
                                setByokName("OpenAI Compatible BYOK");
                                setAddingByok(false);
                                notify(
                                  isEdit
                                    ? lang === "zh-CN"
                                      ? `已更新 BYOK 提供商：${name}`
                                      : `Updated BYOK provider: ${name}`
                                    : lang === "zh-CN"
                                      ? `已添加 BYOK 提供商：${name}`
                                      : `Added BYOK provider: ${name}`,
                                );
                              } catch (err) {
                                notify(String(err instanceof Error ? err.message : err), "error");
                              }
                            }}
                            className="cursor-pointer rounded-[6px] px-3 py-1 text-[12px] font-semibold"
                            style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                          >
                            {editingByokId
                              ? lang === "zh-CN"
                                ? "保存修改"
                                : "Save Changes"
                              : lang === "zh-CN"
                                ? "保存提供商"
                                : "Save Provider"}
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              resetByokDraft();
                              setAddingByok(false);
                            }}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-3 py-1 text-[12px]"
                            style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                          >
                            {lang === "zh-CN" ? "取消" : "Cancel"}
                          </button>
                        </div>
                      </div>
                    )}

                    <div className="space-y-2.5">
                      {[...providers]
                        .sort((a, b) => {
                          const rank = (k: ProviderSummary["kind"]) =>
                            k === "oauth" ? 0 : k === "acp" ? 1 : 2;
                          return rank(a.kind) - rank(b.kind);
                        })
                        .map((p) => {
                        const isOpen = Boolean(expandedProviders[p.id]);
                        const ids = p.models.map((m) => m.id);
                        const shownCount = p.models.filter((m) => !prefs.hiddenModels.includes(m.id)).length;
                        const kindLabel = p.kind === "oauth" ? "OAuth" : p.kind.toUpperCase();
                        return (
                          <div
                            key={p.id}
                            className="overflow-hidden rounded-[10px] border"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border)",
                              boxShadow: "var(--shadow-card)",
                            }}
                          >
                            <div className="flex items-center justify-between gap-3 px-4 py-3">
                              <div className="min-w-0">
                                <div className="flex items-center gap-2">
                                  <span
                                    className="h-2 w-2 shrink-0 rounded-full"
                                    style={{
                                      background:
                                        p.status === "connected"
                                          ? "var(--status-ok)"
                                          : p.status === "error"
                                            ? "var(--status-err)"
                                            : p.status === "ready"
                                              ? "var(--accent)"
                                              : "var(--text-faint)",
                                    }}
                                  />
                                  <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                    {p.name}
                                  </span>
                                  <span
                                    className="font-code rounded px-1.5 py-0.5 text-[10px] font-semibold"
                                    style={{ background: "var(--bg-card-soft)", color: "var(--text-secondary)" }}
                                  >
                                    {kindLabel}
                                  </span>
                                  {p.status === "error" && (
                                    <span
                                      className="rounded px-1.5 py-0.5 text-[10px] font-semibold"
                                      style={{
                                        background: "var(--status-err-bg)",
                                        color: "var(--status-err)",
                                      }}
                                    >
                                      {lang === "zh-CN" ? "不可达" : "Unreachable"}
                                    </span>
                                  )}
                                </div>
                                <div
                                  className="mt-1 text-[11.5px]"
                                  style={{
                                    color:
                                      p.status === "error"
                                        ? "var(--status-err)"
                                        : "var(--text-secondary)",
                                  }}
                                >
                                  {p.detail}
                                </div>
                              </div>

                              <div className="flex shrink-0 items-center gap-2.5">
                                {p.status === "error" && onRefreshProviders && (
                                  <button
                                    type="button"
                                    disabled={refreshingProviders}
                                    onClick={async () => {
                                      setRefreshingProviders(true);
                                      try {
                                        await onRefreshProviders();
                                      } finally {
                                        setRefreshingProviders(false);
                                      }
                                    }}
                                    className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2 py-1 text-[11.5px] font-medium disabled:cursor-wait disabled:opacity-65"
                                    style={{
                                      background: "var(--bg-card-soft)",
                                      borderColor: "var(--border-strong)",
                                      color: "var(--text-secondary)",
                                    }}
                                  >
                                    <RefreshCw className={`h-3 w-3${refreshingProviders ? " animate-spin" : ""}`} />
                                    <span>{lang === "zh-CN" ? "重试" : "Retry"}</span>
                                  </button>
                                )}
                                {p.kind === "oauth" && (
                                  <button
                                    type="button"
                                    disabled={oauthBusyId === p.id}
                                    onClick={async () => {
                                      setOauthBusyId(p.id);
                                      const isSignedIn = Boolean(p.signedIn || p.status === "connected");
                                      try {
                                        const ch = await onToggleOAuth(p.id);
                                        if (isSignedIn) {
                                          setOauthDevicePrompts((prev) => {
                                            const copy = { ...prev };
                                            delete copy[p.id];
                                            return copy;
                                          });
                                          notify(
                                            lang === "zh-CN"
                                              ? `已退出 ${p.name}`
                                              : `Signed out of ${p.name}`,
                                          );
                                        } else if (ch && ch.userCode) {
                                          setOauthDevicePrompts((prev) => ({
                                            ...prev,
                                            [p.id]: { userCode: ch.userCode!, authUrl: ch.authUrl },
                                          }));
                                          notify(
                                            lang === "zh-CN"
                                              ? `设备码 ${ch.userCode} 已生成，浏览器已打开授权页`
                                              : `Device code ${ch.userCode} ready — browser opened`,
                                          );
                                        } else {
                                          notify(
                                            liveBackend
                                              ? lang === "zh-CN"
                                                ? `正在打开浏览器完成 ${p.name} 授权...`
                                                : `Opening browser for ${p.name} sign-in...`
                                              : lang === "zh-CN"
                                                ? `已完成 ${p.name} OAuth 授权`
                                                : `OAuth connected: ${p.name}`,
                                          );
                                        }
                                      } catch (err) {
                                        notify(String(err instanceof Error ? err.message : err), "error");
                                      } finally {
                                        setOauthBusyId("");
                                      }
                                    }}
                                    className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium disabled:cursor-wait disabled:opacity-65"
                                      style={{
                                        background:
                                          p.signedIn || p.status === "connected"
                                            ? "var(--bg-card-soft)"
                                            : "var(--accent-tint)",
                                        borderColor:
                                          p.signedIn || p.status === "connected"
                                            ? "var(--border-strong)"
                                            : "var(--border-active)",
                                        color:
                                          p.signedIn || p.status === "connected"
                                            ? "var(--text-secondary)"
                                            : "var(--accent-ink)",
                                      }}
                                    >
                                      {oauthBusyId === p.id ? (
                                        <>
                                          <RefreshCw className="h-3.5 w-3.5 animate-spin" />
                                          <span>{lang === "zh-CN" ? "请求授权中..." : "Connecting..."}</span>
                                        </>
                                      ) : p.signedIn || p.status === "connected" ? (
                                        <>
                                          <LogOut className="h-3.5 w-3.5" />
                                          <span>{lang === "zh-CN" ? "退出登录" : "Sign Out"}</span>
                                        </>
                                      ) : (
                                        <>
                                          <LogIn className="h-3.5 w-3.5" />
                                          <span>{lang === "zh-CN" ? "OAuth 登录" : "OAuth Sign In"}</span>
                                        </>
                                      )}
                                    </button>
                                )}
                                {p.kind === "byok" && (
                                  <button
                                    type="button"
                                    title={lang === "zh-CN" ? "编辑 BYOK 提供商" : "Edit BYOK Provider"}
                                    onClick={() => openEditByokProvider(p)}
                                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                                    style={{
                                      color:
                                        editingByokId === p.id
                                          ? "var(--accent)"
                                          : "var(--text-faint)",
                                      background:
                                        editingByokId === p.id
                                          ? "var(--accent-tint)"
                                          : "transparent",
                                    }}
                                  >
                                    <Pencil className="h-3.5 w-3.5" />
                                  </button>
                                )}
                                {p.kind === "byok" && onDeleteByokProvider && (
                                  <button
                                    type="button"
                                    title={lang === "zh-CN" ? "删除 BYOK 提供商" : "Delete BYOK Provider"}
                                    onClick={async () => {
                                      try {
                                        await onDeleteByokProvider(p.id);
                                        notify(
                                          lang === "zh-CN" ? `已删除 ${p.name}` : `Removed ${p.name}`,
                                        );
                                      } catch (err) {
                                        notify(String(err instanceof Error ? err.message : err), "error");
                                      }
                                    }}
                                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                                    style={{ color: "var(--text-faint)" }}
                                  >
                                    <Trash2 className="h-3.5 w-3.5" />
                                  </button>
                                )}
                                <ToggleSwitch
                                  checked={p.enabled && p.status === "connected"}
                                  disabled={p.status !== "connected"}
                                  onChange={() => onToggleProvider(p.id)}
                                  ariaLabel={`Toggle ${p.name}`}
                                />
                              </div>
                            </div>

                            {/* Inline Device Code Banner (Grok RFC 8628 verification code + Reopen) */}
                            {p.kind === "oauth" &&
                              p.status !== "connected" &&
                              (p.userCode || oauthDevicePrompts[p.id]?.userCode) && (
                                <div
                                  className="flex flex-wrap items-center justify-between gap-2 border-t px-4 py-2 text-[11.5px]"
                                  style={{
                                    background: "var(--accent-tint)",
                                    borderColor: "var(--border)",
                                  }}
                                >
                                  <div className="flex items-center gap-2">
                                    <span style={{ color: "var(--text-secondary)" }}>
                                      {lang === "zh-CN" ? "设备验证码：" : "Device Code:"}
                                    </span>
                                    <code
                                      className="font-code select-text rounded border px-2 py-0.5 text-[12px] font-bold tracking-wider"
                                      style={{
                                        background: "var(--bg-card)",
                                        borderColor: "var(--border-active)",
                                        color: "var(--accent-ink)",
                                      }}
                                    >
                                      {p.userCode || oauthDevicePrompts[p.id]?.userCode}
                                    </code>
                                  </div>
                                  <div className="flex items-center gap-1.5">
                                    <button
                                      type="button"
                                      onClick={() => {
                                        const code = p.userCode || oauthDevicePrompts[p.id]?.userCode || "";
                                        if (code) {
                                          void navigator.clipboard?.writeText(code);
                                          notify(
                                            lang === "zh-CN"
                                              ? `已复制验证码 ${code}`
                                              : `Copied code ${code}`,
                                          );
                                        }
                                      }}
                                      className="calm-ctl cursor-pointer rounded border px-2 py-0.5 text-[11px] font-medium"
                                      style={{
                                        background: "var(--bg-card)",
                                        borderColor: "var(--border-strong)",
                                        color: "var(--text-primary)",
                                      }}
                                    >
                                      {lang === "zh-CN" ? "复制码" : "Copy"}
                                    </button>
                                    {(p.verifyUrl || oauthDevicePrompts[p.id]?.authUrl) && onOpenExternalURL && (
                                      <button
                                        type="button"
                                        onClick={() =>
                                          onOpenExternalURL(
                                            p.verifyUrl || oauthDevicePrompts[p.id]?.authUrl || "",
                                          )
                                        }
                                        className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium"
                                        style={{
                                          background: "var(--bg-card)",
                                          borderColor: "var(--border-strong)",
                                          color: "var(--accent-ink)",
                                        }}
                                      >
                                        <ExternalLink className="h-3 w-3" />
                                        <span>{lang === "zh-CN" ? "重新打开" : "Reopen"}</span>
                                      </button>
                                    )}
                                  </div>
                                </div>
                              )}

                            {p.models.length > 0 && (
                              <div className="border-t" style={{ borderColor: "var(--border)" }}>
                                <button
                                  type="button"
                                  aria-expanded={isOpen}
                                  onClick={() =>
                                    setExpandedProviders((prev) => ({ ...prev, [p.id]: !prev[p.id] }))
                                  }
                                  className="calm-ctl flex w-full cursor-pointer items-center justify-between px-4 py-2 text-left text-[12px] select-none"
                                  style={{
                                    background: "var(--bg-card-soft)",
                                    color: "var(--text-secondary)",
                                  }}
                                >
                                  <span className="inline-flex items-center gap-1.5 font-medium">
                                    <ChevronRight
                                      className="h-3.5 w-3.5 transition-transform duration-150"
                                      style={{ transform: isOpen ? "rotate(90deg)" : "rotate(0deg)" }}
                                    />
                                    <span>
                                      {lang === "zh-CN" ? "对话页显示的模型" : "Models shown in chat menu"}
                                    </span>
                                  </span>
                                  <span className="font-code text-[11px]" style={{ color: "var(--accent-ink)" }}>
                                    {shownCount} / {p.models.length}
                                  </span>
                                </button>

                                <AnimatePresence initial={false}>
                                  {isOpen && (
                                    <motion.div
                                      initial={{ height: 0, opacity: 0 }}
                                      animate={{ height: "auto", opacity: 1 }}
                                      exit={{ height: 0, opacity: 0 }}
                                      transition={{ duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
                                      className="overflow-hidden"
                                    >
                                      <div className="space-y-2 px-4 py-3">
                                        <div className="flex items-center justify-between gap-2 text-[11px]" style={{ color: "var(--text-faint)" }}>
                                          <span>
                                            {lang === "zh-CN"
                                              ? "关闭的模型不会出现在输入框模型下拉菜单中（当前使用中的模型仍保留）。"
                                              : "Hidden models are omitted from the composer dropdown (active model stays visible)."}
                                          </span>
                                          <div className="flex shrink-0 items-center gap-1.5">
                                            <button
                                              type="button"
                                              disabled={shownCount === p.models.length}
                                              onClick={() => setModelsVisible(ids, true)}
                                              className="calm-ctl cursor-pointer rounded border px-2 py-0.5 text-[11px] disabled:opacity-40"
                                              style={{ borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                                            >
                                              {lang === "zh-CN" ? "全部显示" : "Show All"}
                                            </button>
                                            <button
                                              type="button"
                                              disabled={shownCount === 0}
                                              onClick={() => setModelsVisible(ids, false)}
                                              className="calm-ctl cursor-pointer rounded border px-2 py-0.5 text-[11px] disabled:opacity-40"
                                              style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
                                            >
                                              {lang === "zh-CN" ? "全部隐藏" : "Hide All"}
                                            </button>
                                          </div>
                                        </div>

                                        <div className="divide-y rounded-[8px] border" style={{ borderColor: "var(--border)" }}>
                                          {p.models.map((m) => {
                                            const visible = !prefs.hiddenModels.includes(m.id);
                                            const modelEffs =
                                              m.efforts && m.efforts.length > 0
                                                ? m.efforts.map((e) => normalizeEffortKey(e)).filter(Boolean)
                                                : [];
                                            const disabledSet = new Set(
                                              (prefs.disabledModelEfforts?.[m.id] ?? []).map((e) =>
                                                normalizeEffortKey(e),
                                              ),
                                            );
                                            const enabledEffs = modelEffs.filter((e) => !disabledSet.has(e));
                                            const activeEffs = enabledEffs.length > 0 ? enabledEffs : modelEffs;
                                            const effortSummary =
                                              activeEffs.length === modelEffs.length
                                                ? lang === "zh-CN"
                                                  ? `全部 (${modelEffs.length})`
                                                  : `All (${modelEffs.length})`
                                                : activeEffs.length <= 2
                                                  ? activeEffs.map((e) => formatEffortLabel(e, lang)).join(", ")
                                                  : `${activeEffs.length} / ${modelEffs.length}`;
                                            const ctxLabel = formatContextWindowShort(m.contextWindow);
                                            const subtitle =
                                              [
                                                ctxLabel ? `${ctxLabel} ctx` : m.note,
                                                modelEffs.length > 0
                                                  ? `${activeEffs.length}/${modelEffs.length} ${lang === "zh-CN" ? "档思考" : "efforts"}`
                                                  : "",
                                              ]
                                                .filter(Boolean)
                                                .join(" · ");
                                            return (
                                              <div
                                                key={m.id}
                                                className="flex items-center justify-between gap-3 px-3 py-2"
                                                style={{ borderColor: "var(--border)" }}
                                              >
                                                <div className="min-w-0 flex-1">
                                                  <div className="truncate text-[12.5px] font-medium" style={{ color: "var(--text-primary)" }}>
                                                    {m.label}
                                                  </div>
                                                  {subtitle && (
                                                    <div className="text-[11px]" style={{ color: "var(--text-faint)" }}>
                                                      {subtitle}
                                                    </div>
                                                  )}
                                                </div>
                                                <div className="flex shrink-0 items-center gap-2.5">
                                                  {modelEffs.length > 0 && (
                                                    <MultiSelectField
                                                      selectedValues={activeEffs}
                                                      summaryLabel={effortSummary}
                                                      onChange={(nextSelected) => {
                                                        const nextDisabled = modelEffs.filter(
                                                          (ef) => !nextSelected.includes(ef),
                                                        );
                                                        const nextMap = {
                                                          ...(prefs.disabledModelEfforts ?? {}),
                                                        };
                                                        if (nextDisabled.length === 0) {
                                                          delete nextMap[m.id];
                                                        } else {
                                                          nextMap[m.id] = nextDisabled;
                                                        }
                                                        onChangePrefs({ disabledModelEfforts: nextMap });
                                                      }}
                                                      options={modelEffs.map((ef) => ({
                                                        value: ef,
                                                        label: formatEffortLabel(ef, lang),
                                                      }))}
                                                      className="h-[26px] min-w-[116px] rounded-[6px] text-[11px]"
                                                      style={{
                                                        background: "var(--bg-card-soft)",
                                                        borderColor: "var(--border)",
                                                        color: "var(--text-secondary)",
                                                      }}
                                                    />
                                                  )}
                                                  <ToggleSwitch
                                                    checked={visible}
                                                    onChange={(v) => setModelsVisible([m.id], v)}
                                                    ariaLabel={`Show ${m.label}`}
                                                  />
                                                </div>
                                              </div>
                                            );
                                          })}
                                        </div>
                                      </div>
                                    </motion.div>
                                  )}
                                </AnimatePresence>
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )}

                {/* 3. SESSIONS (Default Agent + New Session Defaults + Context Governance + Sounds) */}
                {page === "sessions" && (
                  <div>
                    <SectionHeading>
                      {lang === "zh-CN" ? "默认主代理 (Default Agent)" : "Default Agent"}
                    </SectionHeading>

                    <div
                      className="mb-3 flex flex-wrap items-center justify-between gap-4 rounded-[10px] border p-3.5"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                    >
                      <div className="flex min-w-0 items-center gap-3">
                        <img
                          src={prefs.defaultAgentAvatar || "./image/iris_closeup.png"}
                          alt={prefs.defaultAgentName || "Iris"}
                          data-default-agent-avatar="true"
                          className="h-12 w-12 shrink-0 rounded-full border object-cover object-[50%_15%]"
                          style={{ borderColor: "var(--border-strong)", background: "var(--bg-card-soft)" }}
                        />
                        <div className="min-w-0 space-y-1">
                          <label
                            className="block text-[11px] font-medium"
                            style={{ color: "var(--text-secondary)" }}
                          >
                            {lang === "zh-CN" ? "主代理名称（默认 Iris）" : "Agent Display Name (default Iris)"}
                          </label>
                          <input
                            type="text"
                            data-default-agent-name="true"
                            value={prefs.defaultAgentName}
                            maxLength={40}
                            onChange={(e) => onChangePrefs({ defaultAgentName: e.target.value })}
                            placeholder="Iris"
                            className="h-[30px] w-[196px] rounded-[6px] border px-2.5 text-[12.5px] font-medium outline-none"
                            style={{
                              background: "var(--bg-card-soft)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          />
                        </div>
                      </div>

                      <div className="flex shrink-0 items-center gap-2">
                        <input
                          ref={avatarFileRef}
                          type="file"
                          accept="image/png,image/jpeg,image/webp,image/gif,.png,.jpg,.jpeg,.webp,.gif"
                          className="hidden"
                          onChange={(e) => {
                            const file = e.target.files?.[0];
                            if (file) {
                              const reader = new FileReader();
                              reader.onload = () => {
                                if (typeof reader.result === "string") {
                                  onChangePrefs({ defaultAgentAvatar: reader.result });
                                  notify(
                                    lang === "zh-CN"
                                      ? `已更换主代理头像：${file.name}`
                                      : `Updated agent avatar: ${file.name}`,
                                  );
                                }
                              };
                              reader.readAsDataURL(file);
                            }
                            e.target.value = "";
                          }}
                        />
                        <button
                          type="button"
                          onClick={async () => {
                            if (isNativeWails && onImportAvatarNative) {
                              try {
                                const imported = await onImportAvatarNative();
                                if (imported) {
                                  notify(
                                    lang === "zh-CN"
                                      ? "已导入自定义头像（支持动态 GIF）"
                                      : "Custom agent avatar imported",
                                  );
                                }
                              } catch (err) {
                                notify(String(err instanceof Error ? err.message : err), "error");
                              }
                              return;
                            }
                            avatarFileRef.current?.click();
                          }}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        >
                          <Upload className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "更换头像 (含 GIF)" : "Choose Avatar / GIF"}</span>
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            onChangePrefs({
                              defaultAgentName: "Iris",
                              defaultAgentAvatar: "",
                            });
                            notify(
                              lang === "zh-CN"
                                ? "已恢复默认主代理 Iris"
                                : "Restored default agent Iris",
                            );
                          }}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[12px]"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border)",
                            color: "var(--text-secondary)",
                          }}
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "恢复默认" : "Reset"}</span>
                        </button>
                      </div>
                    </div>

                    <SectionHeading>
                      {lang === "zh-CN" ? "新会话默认值" : "New Session Defaults"}
                    </SectionHeading>

                    {(() => {
                      const hasAnyAvailable = availableModels.length > 0;
                      const savedDefault = (prefs.defaultModel || "").trim();
                      const savedAvail = getModelAvailability(
                        providers,
                        savedDefault,
                        prefs.hiddenModels,
                        lang,
                      );
                      const savedDefaultUnavailable = Boolean(
                        savedDefault && !isModelReachable(providers, savedDefault, prefs.hiddenModels),
                      );
                      const savedDefaultManuallyOff =
                        savedDefaultUnavailable &&
                        (savedAvail.kind === "disabled" || savedAvail.kind === "hidden");
                      const savedDefaultBroken = savedDefaultUnavailable && !savedDefaultManuallyOff;
                      // Situation A (some providers healthy, saved default unavailable): keep showing the saved model with an explicit unavailable marker rather than silently jumping to another model.
                      // Situation B (zero available models anywhere): display "(No available models)".
                      const displayedDefaultModel = hasAnyAvailable ? savedDefault : "";
                      const defaultOptions = !hasAnyAvailable
                        ? [
                            {
                              value: "",
                              label:
                                lang === "zh-CN" ? "（当前无可用模型）" : "(No available models)",
                            },
                          ]
                        : savedDefaultUnavailable
                          ? [
                              {
                                value: savedDefault,
                                label: `${getModelDisplayLabel(providers, savedDefault)} · ${
                                  savedDefaultManuallyOff
                                    ? savedAvail.kind === "disabled"
                                      ? lang === "zh-CN"
                                        ? "已停用"
                                        : "Disabled"
                                      : lang === "zh-CN"
                                        ? "已隐藏"
                                        : "Hidden"
                                    : lang === "zh-CN"
                                      ? "不可用"
                                      : "Unavailable"
                                }`,
                              },
                              ...availableModels,
                            ]
                          : availableModels;
                      return (
                        <>
                          <SettingRow label={lang === "zh-CN" ? "默认模型" : "Default Model"}>
                            <div className="flex items-center gap-2">
                              <SelectField
                                value={displayedDefaultModel}
                                disabled={!hasAnyAvailable}
                                onChange={(defaultModel) => {
                                  if (!defaultModel) return;
                                  const effs = getEffortsForModel(
                                    providers,
                                    defaultModel,
                                    prefs.disabledModelEfforts,
                                  );
                                  const nextEff = effs.includes(normalizeEffortKey(prefs.defaultEffort))
                                    ? normalizeEffortKey(prefs.defaultEffort)
                                    : effs[Math.min(1, effs.length - 1)] || "medium";
                                  onChangePrefs({ defaultModel, defaultEffort: nextEff });
                                }}
                                options={defaultOptions}
                                className="h-[32px] min-w-[200px] rounded-[7px]"
                                style={
                                  hasAnyAvailable && savedDefaultBroken
                                    ? {
                                        borderColor: "rgba(209, 59, 75, 0.48)",
                                        color: "var(--status-err)",
                                      }
                                    : undefined
                                }
                              />
                              {hasAnyAvailable && savedDefaultBroken && (
                                <AlertCircle
                                  className="h-4 w-4 shrink-0"
                                  style={{ color: "var(--status-err)" }}
                                />
                              )}
                            </div>
                          </SettingRow>

                          {savedDefaultUnavailable && (
                            <div
                              data-default-model-warning="true"
                              className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border px-3 py-2 text-[11.5px]"
                              style={
                                savedDefaultBroken
                                  ? {
                                      background: "var(--status-err-bg)",
                                      borderColor: "rgba(209, 59, 75, 0.28)",
                                      color: "var(--status-err)",
                                    }
                                  : {
                                      background: "var(--bg-card-soft)",
                                      borderColor: "var(--border)",
                                      color: "var(--text-secondary)",
                                    }
                              }
                            >
                              <span className="flex min-w-0 items-center gap-1.5">
                                {savedDefaultBroken && <AlertCircle className="h-3.5 w-3.5 shrink-0" />}
                                <span>
                                  {savedAvail.reason ||
                                    (lang === "zh-CN"
                                      ? `默认模型「${getModelDisplayLabel(providers, savedDefault)}」当前不可用，选择该模型时将拦截发送。`
                                      : `Default model "${getModelDisplayLabel(providers, savedDefault)}" is unavailable and sending is blocked until restored or switched.`)}
                                </span>
                              </span>
                              {onRefreshProviders && (
                                <button
                                  type="button"
                                  disabled={refreshingProviders}
                                  onClick={async () => {
                                    setRefreshingProviders(true);
                                    try {
                                      await onRefreshProviders();
                                    } finally {
                                      setRefreshingProviders(false);
                                    }
                                  }}
                                  className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium"
                                  style={{
                                    background: "var(--bg-card)",
                                    borderColor: "var(--border-strong)",
                                    color: "var(--text-primary)",
                                  }}
                                >
                                  <RefreshCw className={`h-3 w-3${refreshingProviders ? " animate-spin" : ""}`} />
                                  <span>{lang === "zh-CN" ? "重新检测" : "Retry"}</span>
                                </button>
                              )}
                            </div>
                          )}

                          <SettingRow label={lang === "zh-CN" ? "默认推理档位" : "Default Reasoning Effort"}>
                            {(() => {
                              if (!displayedDefaultModel || savedDefaultUnavailable) {
                                return (
                                  <span className="text-[12px]" style={{ color: "var(--text-faint)" }}>
                                    —
                                  </span>
                                );
                              }
                              const opts = effortOptionsFor(displayedDefaultModel);
                              const cur =
                                normalizeEffortKey(prefs.defaultEffort) || opts[0]?.value || "medium";
                              if (opts.length > 4) {
                                return (
                                  <SelectField
                                    value={cur}
                                    onChange={(defaultEffort) => onChangePrefs({ defaultEffort })}
                                    options={opts}
                                    className="h-[32px] min-w-[168px] rounded-[7px]"
                                  />
                                );
                              }
                              return (
                                <SegControl
                                  value={cur}
                                  onChange={(defaultEffort) => onChangePrefs({ defaultEffort })}
                                  options={opts.map((o) => ({ id: o.value, label: o.label }))}
                                />
                              );
                            })()}
                          </SettingRow>
                        </>
                      );
                    })()}

                    <SettingRow
                      label={lang === "zh-CN" ? "默认权限策略" : "Default Permission Mode"}
                      hint={
                        lang === "zh-CN"
                          ? "完全访问模式不启用操作系统沙箱隔离。"
                          : "Full access bypasses OS sandbox restrictions."
                      }
                    >
                      <SegControl
                        value={prefs.defaultPermission}
                        onChange={(defaultPermission) => onChangePrefs({ defaultPermission })}
                        options={[
                          { id: "read-only", label: "Ask" },
                          { id: "workspace-write", label: "Auto" },
                          { id: "full-access", label: "Full" },
                        ]}
                      />
                    </SettingRow>

                    <SectionHeading>
                      {lang === "zh-CN" ? "会话行为与上下文治理" : "Session Behavior & Context Governance"}
                    </SectionHeading>

                    <SettingRow
                      label={lang === "zh-CN" ? "启动会话行为" : "On Startup"}
                      hint={
                        lang === "zh-CN"
                          ? "选择打开软件时进入空白新对话，还是恢复退出前最后选中的会话。"
                          : "Start with a blank new session or restore your last selected session."
                      }
                    >
                      <SegControl
                        value={prefs.startupBehavior}
                        onChange={(startupBehavior) => onChangePrefs({ startupBehavior })}
                        options={[
                          { id: "blank-new", label: lang === "zh-CN" ? "空白新对话" : "Blank New" },
                          { id: "restore-last", label: lang === "zh-CN" ? "记忆上次会话" : "Restore Last" },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "运行中按 Enter" : "Enter While Running"}
                      hint={lang === "zh-CN" ? "Ctrl+Enter 执行另一种行为。" : "Ctrl+Enter performs the opposite action."}
                    >
                      <SegControl
                        value={prefs.followUpMode}
                        onChange={(followUpMode) => onChangePrefs({ followUpMode })}
                        options={[
                          { id: "queue", label: lang === "zh-CN" ? "排队" : "Queue" },
                          { id: "steer", label: lang === "zh-CN" ? "立即引导" : "Steer Immediately" },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "自动压缩上下文" : "Auto-Compact Context"}
                      hint={
                        lang === "zh-CN"
                          ? "接近上下文上限时生成摘要，完整胶囊分片保留在本地。"
                          : "Summarizes near window cap while preserving complete JSONL capsule shards."
                      }
                    >
                      <ToggleSwitch
                        checked={prefs.compactAuto}
                        onChange={(compactAuto) => onChangePrefs({ compactAuto })}
                        ariaLabel="Auto-compact context"
                      />
                    </SettingRow>

                    {prefs.compactAuto && (
                      <SettingRow
                        label={lang === "zh-CN" ? "压缩触发阈值" : "Compact Threshold"}
                        hint={lang === "zh-CN" ? "上下文窗口的 50–95%，默认 85%。" : "50–95% of context window (default 85%)."}
                      >
                        <Stepper
                          value={prefs.compactAt}
                          min={50}
                          max={95}
                          step={5}
                          suffix="%"
                          onChange={(compactAt) => onChangePrefs({ compactAt })}
                        />
                      </SettingRow>
                    )}

                    <SettingRow
                      label={lang === "zh-CN" ? "遮蔽旧工具输出" : "Mask Old Tool Outputs"}
                      hint={
                        lang === "zh-CN"
                          ? "把更早轮次的大段工具输出替换为句柄编号，原文保留可按需读回。"
                          : "Replaces large prior tool outputs with readable handles; full text remains retrievable."
                      }
                    >
                      <ToggleSwitch
                        checked={prefs.maskAuto}
                        onChange={(maskAuto) => onChangePrefs({ maskAuto })}
                        ariaLabel="Mask old tool outputs"
                      />
                    </SettingRow>

                    {prefs.maskAuto && (
                      <>
                        <SettingRow
                          label={lang === "zh-CN" ? "原样保留轮数" : "Keep Recent Turns Unmasked"}
                          hint={lang === "zh-CN" ? "0–5 轮，默认 1。" : "0–5 recent turns (default 1)."}
                        >
                          <Stepper
                            value={prefs.maskKeep}
                            min={0}
                            max={5}
                            onChange={(maskKeep) => onChangePrefs({ maskKeep })}
                          />
                        </SettingRow>
                        <SettingRow
                          label={lang === "zh-CN" ? "遮蔽触发占比" : "Mask Trigger Ratio"}
                          hint={lang === "zh-CN" ? "5–90%，默认 50%。" : "5–90% of context window (default 50%)."}
                        >
                          <Stepper
                            value={prefs.maskAt}
                            min={5}
                            max={90}
                            step={5}
                            suffix="%"
                            onChange={(maskAt) => onChangePrefs({ maskAt })}
                          />
                        </SettingRow>
                      </>
                    )}

                    {/* #25 Max Steps per Turn: Default OFF, gated by aligned ToggleSwitch + uniform --bg-card-soft Stepper */}
                    <SettingRow
                      label={lang === "zh-CN" ? "单轮步数上限" : "Max Steps per Turn"}
                      hint={
                        lang === "zh-CN"
                          ? "默认关闭；开启后限制单轮最多请求模型的次数。"
                          : "Disabled by default; enable to cap maximum model iterations per turn."
                      }
                    >
                      <div className="flex items-center gap-3">
                        <ToggleSwitch
                          checked={prefs.maxStepsEnabled}
                          onChange={(maxStepsEnabled) => onChangePrefs({ maxStepsEnabled })}
                          ariaLabel="Enable Max Steps per Turn"
                        />
                        {prefs.maxStepsEnabled && (
                          <Stepper
                            value={prefs.maxSteps}
                            min={1}
                            max={500}
                            step={10}
                            onChange={(maxSteps) => onChangePrefs({ maxSteps })}
                          />
                        )}
                      </div>
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "同时打开会话上限" : "Max Open Sessions"}
                      hint={lang === "zh-CN" ? "超出时自动折叠最久未用会话，记录仍保留。" : "Auto-closes least recently used idle tabs (1–16)."}
                    >
                      <Stepper
                        value={prefs.maxOpenSessions}
                        min={1}
                        max={16}
                        onChange={(maxOpenSessions) => onChangePrefs({ maxOpenSessions })}
                      />
                    </SettingRow>

                    <SectionHeading>{lang === "zh-CN" ? "重连设置" : "Auto-Reconnect"}</SectionHeading>

                    <SettingRow
                      label={lang === "zh-CN" ? "重连间隔（秒）" : "Reconnect Interval (seconds)"}
                      hint={lang === "zh-CN" ? "正文请求遇到 HTTP 502 时的重试等待间隔。" : "Delay before retrying HTTP 502 responses."}
                    >
                      <Stepper
                        value={prefs.reconnectIntervalSec}
                        min={1}
                        max={60}
                        suffix="s"
                        onChange={(reconnectIntervalSec) => onChangePrefs({ reconnectIntervalSec })}
                      />
                    </SettingRow>

                    <SettingRow label={lang === "zh-CN" ? "重连次数上限" : "Max Reconnect Retries"}>
                      <Stepper
                        value={prefs.reconnectLimit}
                        min={0}
                        max={10}
                        onChange={(reconnectLimit) => onChangePrefs({ reconnectLimit })}
                      />
                    </SettingRow>

                    <SectionHeading>{lang === "zh-CN" ? "提示音设置" : "Notification Sounds"}</SectionHeading>

                    <SettingRow
                      label={lang === "zh-CN" ? "启用提示音" : "Enable Notification Sounds"}
                      hint={lang === "zh-CN" ? "问题、完成与错误支持自定义本地 WAV / MP3 音效。" : "Distinct chimes for question, completion, and error events."}
                    >
                      <ToggleSwitch
                        checked={prefs.soundEnabled}
                        onChange={(soundEnabled) => onChangePrefs({ soundEnabled })}
                        ariaLabel="Enable sounds"
                      />
                    </SettingRow>

                    {/* #18/#19/#26 Sound Rows using real bundled legacy WAV chimes with Customize, Reset, and crisp Preview */}
                    {(
                      [
                        ["question", "soundQuestion", "./sound/question.wav", lang === "zh-CN" ? "等待确认 / 提问" : "Question / Approval"],
                        ["complete", "soundComplete", "./sound/complete.wav", lang === "zh-CN" ? "任务完成" : "Turn Complete"],
                        ["error", "soundError", "./sound/error.wav", lang === "zh-CN" ? "执行错误" : "Error / Disconnect"],
                      ] as const
                    ).map(([kind, field, defPath, label]) => (
                      <div
                        key={kind}
                        className="flex flex-wrap items-center justify-between gap-2.5 border-b py-2.5 last:border-b-0"
                        style={{ borderColor: "var(--border)" }}
                      >
                        <span className="w-36 shrink-0 text-[12px] font-medium" style={{ color: "var(--text-primary)" }}>
                          {label}
                        </span>
                        <input
                          type="text"
                          value={
                            prefs[field].startsWith("data:")
                              ? lang === "zh-CN"
                                ? "已导入自定义音频"
                                : "Custom Audio Clip"
                              : prefs[field]
                          }
                          readOnly
                          className="font-code min-w-0 flex-1 rounded-[6px] border px-2.5 py-1 text-[11.5px]"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border)",
                            color: "var(--text-secondary)",
                          }}
                        />
                        <input
                          ref={(el) => {
                            soundFileRefs.current[kind] = el;
                          }}
                          type="file"
                          accept=".wav,.mp3,.ogg,audio/*"
                          className="hidden"
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (f) {
                              const reader = new FileReader();
                              reader.onload = () => {
                                const res = typeof reader.result === "string" ? reader.result : f.name;
                                onChangePrefs({ [field]: res });
                                notify(`${label}: ${f.name}`);
                              };
                              reader.readAsDataURL(f);
                            }
                            e.target.value = "";
                          }}
                        />
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() => soundFileRefs.current[kind]?.click()}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--accent-ink)",
                            }}
                          >
                            {lang === "zh-CN" ? "自定义..." : "Customize..."}
                          </button>
                          <button
                            type="button"
                            onClick={() => onChangePrefs({ [field]: defPath })}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-2 py-1 text-[11.5px]"
                            style={{
                              background: "var(--bg-card-soft)",
                              borderColor: "var(--border)",
                              color: "var(--text-secondary)",
                            }}
                          >
                            {lang === "zh-CN" ? "默认" : "Default"}
                          </button>
                          <button
                            type="button"
                            disabled={!prefs.soundEnabled}
                            onClick={() => playNotificationSound(kind, prefs[field])}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2.5 py-1 text-[11.5px] disabled:opacity-40"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          >
                            <Volume2 className="h-3.5 w-3.5" />
                            <span>{lang === "zh-CN" ? "试听" : "Preview"}</span>
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}

                {/* 4. FUSION (#20 center alignment, #21 Codex gradient slider, #22 Adaptive Step Budget checkboxes) */}
                {page === "fusion" && (
                  <div className="space-y-4">
                    <p className="text-[12px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "三层协同编排：L1 主模型负责拆解与终审，L2 工作模型池执行 Sub-Agent 编码与校验工单，L3 轻量模型池处理观察与快捷任务。"
                        : "3-tier orchestration: L1 Main decomposes & verifies, L2 Worker Pool runs Sub-Agent coding/verification orders, L3 Light Pool handles fast observation & lookup."}
                    </p>

                    {liveBackend &&
                      (() => {
                        const fr = evaluateFusionReadiness(
                          providers,
                          {
                            fusionMain: prefs.fusionMain,
                            fusionWorkers: prefs.fusionWorkers,
                            fusionLights: prefs.fusionLights,
                            hiddenModels: prefs.hiddenModels,
                          },
                          lang,
                        );
                        if (fr.ready && !fr.hasFailover) return null;
                        const isBlocked = !fr.ready;
                        return (
                          <div
                            data-fusion-readiness-banner="true"
                            className="flex flex-wrap items-center justify-between gap-2 rounded-[9px] border px-3.5 py-2 text-[11.5px]"
                            style={{
                              background: isBlocked
                                ? "var(--status-err-bg)"
                                : resolvedTheme === "dark"
                                  ? "rgba(245, 158, 11, 0.14)"
                                  : "rgba(245, 158, 11, 0.09)",
                              borderColor: isBlocked
                                ? "rgba(209, 59, 75, 0.32)"
                                : "rgba(217, 119, 6, 0.34)",
                              color: isBlocked
                                ? "var(--status-err)"
                                : resolvedTheme === "dark"
                                  ? "#fbbf24"
                                  : "#b45309",
                            }}
                          >
                            <span className="flex min-w-0 items-center gap-1.5">
                              <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                              <span>
                                {isBlocked
                                  ? fr.blockReason
                                  : fr.failoverNotes.join(lang === "zh-CN" ? "；" : "; ")}
                              </span>
                            </span>
                            {onRefreshProviders && (
                              <button
                                type="button"
                                disabled={refreshingProviders}
                                onClick={async () => {
                                  setRefreshingProviders(true);
                                  try {
                                    await onRefreshProviders();
                                  } finally {
                                    setRefreshingProviders(false);
                                  }
                                }}
                                className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium"
                                style={{
                                  background: "var(--bg-card)",
                                  borderColor: "var(--border-strong)",
                                  color: "var(--text-primary)",
                                }}
                              >
                                <RefreshCw className={`h-3 w-3${refreshingProviders ? " animate-spin" : ""}`} />
                                <span>{lang === "zh-CN" ? "重新检测" : "Retry"}</span>
                              </button>
                            )}
                          </div>
                        );
                      })()}

                    {/* L1 MAIN */}
                    <div
                      className="rounded-[10px] border p-4"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="flex items-center gap-2">
                          <span
                            className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                            style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                          >
                            L1
                          </span>
                          <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN" ? "主模型编排层 (Main Orchestrator)" : "Main Orchestrator"}
                          </span>
                        </div>
                        <div className="flex items-center gap-2">
                          <SelectField
                            value={prefs.fusionMain.model}
                            onChange={(val) =>
                              onChangePrefs({ fusionMain: { ...prefs.fusionMain, model: val } })
                            }
                            options={fusionModelOptionsWithCurrent(prefs.fusionMain.model)}
                            className="h-[32px] w-[252px]"
                          />
                          <SelectField
                            value={normalizeEffortKey(prefs.fusionMain.effort) || "high"}
                            onChange={(val) =>
                              onChangePrefs({ fusionMain: { ...prefs.fusionMain, effort: val } })
                            }
                            options={effortOptionsFor(prefs.fusionMain.model)}
                            className="h-[32px] w-[118px]"
                            style={{ color: "var(--text-secondary)" }}
                          />
                        </div>
                      </div>
                    </div>

                    {/* L2 WORKER POOL & L3 LIGHT POOL */}
                    <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                      <div
                        className="flex flex-col rounded-[10px] border p-4"
                        style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                      >
                        <div className="mb-2.5 flex items-center justify-between">
                          <div className="flex items-center gap-2">
                            <span
                              className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                              style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                            >
                              L2
                            </span>
                            <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? "工作模型池 (Worker Pool)" : "Worker Model Pool"}
                            </span>
                          </div>
                          <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                            {prefs.fusionWorkers.length}
                          </span>
                        </div>
                        <div className="flex-1 space-y-2">
                          {prefs.fusionWorkers.map((slot, idx) => (
                            <div
                              key={`l2-${idx}`}
                              className="grid grid-cols-[minmax(0,1fr)_96px_30px] items-center gap-1.5"
                            >
                              <SelectField
                                value={slot.model}
                                onChange={(val) => {
                                  const next = [...prefs.fusionWorkers];
                                  next[idx] = { ...slot, model: val };
                                  onChangePrefs({ fusionWorkers: next });
                                }}
                                options={fusionModelOptionsWithCurrent(slot.model)}
                                className="h-[30px] w-full"
                              />
                              <SelectField
                                value={normalizeEffortKey(slot.effort) || "medium"}
                                onChange={(val) => {
                                  const next = [...prefs.fusionWorkers];
                                  next[idx] = { ...slot, effort: val };
                                  onChangePrefs({ fusionWorkers: next });
                                }}
                                options={effortOptionsFor(slot.model)}
                                className="h-[30px] w-full"
                                style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                              />
                              <button
                                type="button"
                                disabled={prefs.fusionWorkers.length <= 1}
                                onClick={() =>
                                  onChangePrefs({
                                    fusionWorkers: prefs.fusionWorkers.filter((_, i) => i !== idx),
                                  })
                                }
                                className="calm-ctl flex h-[30px] w-[30px] cursor-pointer items-center justify-center rounded-[6px] border disabled:opacity-30"
                                style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                                title="Remove"
                              >
                                <X className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          ))}
                        </div>
                        <button
                          type="button"
                          onClick={() =>
                            onChangePrefs({
                              fusionWorkers: [
                                ...prefs.fusionWorkers,
                                { model: availableModels[0]?.value || "", effort: "medium" },
                              ],
                            })
                          }
                          className="calm-ctl mt-3 inline-flex w-fit cursor-pointer items-center gap-1 rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border)",
                            color: "var(--accent-ink)",
                          }}
                        >
                          <Plus className="h-3 w-3" />
                          <span>{lang === "zh-CN" ? "添加 L2 工作模型" : "Add L2 Worker"}</span>
                        </button>
                      </div>

                      <div
                        className="flex flex-col rounded-[10px] border p-4"
                        style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                      >
                        <div className="mb-2.5 flex items-center justify-between">
                          <div className="flex items-center gap-2">
                            <span
                              className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                              style={{ background: "var(--status-ok-bg)", color: "var(--status-ok)" }}
                            >
                              L3
                            </span>
                            <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? "轻量模型池 (Light Pool)" : "Light Model Pool"}
                            </span>
                          </div>
                          <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                            {prefs.fusionLights.length}
                          </span>
                        </div>
                        <div className="flex-1 space-y-2">
                          {prefs.fusionLights.map((slot, idx) => (
                            <div
                              key={`l3-${idx}`}
                              className="grid grid-cols-[minmax(0,1fr)_96px_30px] items-center gap-1.5"
                            >
                              <SelectField
                                value={slot.model}
                                onChange={(val) => {
                                  const next = [...prefs.fusionLights];
                                  next[idx] = { ...slot, model: val };
                                  onChangePrefs({ fusionLights: next });
                                }}
                                options={fusionModelOptionsWithCurrent(slot.model)}
                                className="h-[30px] w-full"
                              />
                              <SelectField
                                value={normalizeEffortKey(slot.effort) || "low"}
                                onChange={(val) => {
                                  const next = [...prefs.fusionLights];
                                  next[idx] = { ...slot, effort: val };
                                  onChangePrefs({ fusionLights: next });
                                }}
                                options={effortOptionsFor(slot.model)}
                                className="h-[30px] w-full"
                                style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                              />
                              <button
                                type="button"
                                disabled={prefs.fusionLights.length <= 1}
                                onClick={() =>
                                  onChangePrefs({
                                    fusionLights: prefs.fusionLights.filter((_, i) => i !== idx),
                                  })
                                }
                                className="calm-ctl flex h-[30px] w-[30px] cursor-pointer items-center justify-center rounded-[6px] border disabled:opacity-30"
                                style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                                title="Remove"
                              >
                                <X className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          ))}
                        </div>
                        <button
                          type="button"
                          onClick={() =>
                            onChangePrefs({
                              fusionLights: [
                                ...prefs.fusionLights,
                                { model: availableModels[0]?.value || "", effort: "low" },
                              ],
                            })
                          }
                          className="calm-ctl mt-3 inline-flex w-fit cursor-pointer items-center gap-1 rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border)",
                            color: "var(--status-ok)",
                          }}
                        >
                          <Plus className="h-3 w-3" />
                          <span>{lang === "zh-CN" ? "添加 L3 轻量模型" : "Add L3 Light Model"}</span>
                        </button>
                      </div>
                    </div>

                    {/* ROLE / IDENTITY BINDINGS & CUSTOM TEAM GROUPS */}
                    <div
                      className="rounded-[10px] border p-4"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                    >
                      <div className="mb-3 flex flex-wrap items-start justify-between gap-2">
                        <div>
                          <div className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN"
                              ? "专家身份与分组 (Identities & Team Groups)"
                              : "Agent Identities & Team Groups"}
                          </div>
                          <div className="text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                            {lang === "zh-CN"
                              ? "为每个 Sub-Agent 身份指定分组与模型池；同组 ≥ 2 个身份将自动在右侧 Team 树聚合成群像组。"
                              : "Assign identities to Team groups & pools; 2+ identities sharing a group auto-cluster on the Team tree."}
                          </div>
                        </div>
                        <button
                          type="button"
                          data-add-fusion-identity="true"
                          onClick={openNewIdentityModal}
                          className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-[7px] px-2.5 py-1.5 text-[11.5px] font-semibold"
                          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                        >
                          <Plus className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "新增身份" : "New Identity"}</span>
                        </button>
                      </div>

                      {/* Group Filter & Creation Strip */}
                      <div
                        className="mb-3 rounded-[8px] border px-2.5 py-2"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                      >
                        <div className="flex flex-wrap items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() => setFusionGroupFilter("__all__")}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium"
                            style={{
                              background:
                                fusionGroupFilter === "__all__" ? "var(--accent-tint)" : "var(--bg-card)",
                              borderColor:
                                fusionGroupFilter === "__all__" ? "var(--border-active)" : "var(--border)",
                              color:
                                fusionGroupFilter === "__all__" ? "var(--accent-ink)" : "var(--text-secondary)",
                            }}
                          >
                            <span>{lang === "zh-CN" ? "全部" : "All"}</span>
                            <span className="font-code text-[10px] opacity-75">
                              {prefs.fusionRoleBindings.length}
                            </span>
                          </button>

                          {prefs.fusionGroups.map((grp) => {
                            const count = prefs.fusionRoleBindings.filter(
                              (r) => r.groupId === grp.groupId,
                            ).length;
                            const active = fusionGroupFilter === grp.groupId;
                            return (
                              <div
                                key={grp.groupId}
                                className="inline-flex items-center rounded-full border transition-colors"
                                style={{
                                  background: active ? "var(--accent-tint)" : "var(--bg-card)",
                                  borderColor: active ? grp.accent : "var(--border)",
                                }}
                              >
                                <button
                                  type="button"
                                  data-fusion-group-pill={grp.groupId}
                                  onClick={() =>
                                    setFusionGroupFilter(active ? "__all__" : grp.groupId)
                                  }
                                  className="inline-flex cursor-pointer items-center gap-1.5 py-1 pl-2.5 pr-2 text-[11px] font-medium"
                                  style={{
                                    color: active ? "var(--text-primary)" : "var(--text-secondary)",
                                  }}
                                >
                                  <span
                                    className="h-2 w-2 shrink-0 rounded-full"
                                    style={{ background: grp.accent }}
                                  />
                                  <span>{grp.name}</span>
                                  <span className="font-code text-[10px] opacity-70">{count}</span>
                                </button>
                                {!grp.builtin && count === 0 && (
                                  <button
                                    type="button"
                                    onClick={() => handleDeleteFusionGroup(grp.groupId)}
                                    title={lang === "zh-CN" ? "删除空分组" : "Delete empty group"}
                                    className="mr-1.5 flex h-4 w-4 cursor-pointer items-center justify-center rounded-full hover:bg-black/10"
                                    style={{ color: "var(--text-faint)" }}
                                  >
                                    <X className="h-2.5 w-2.5" />
                                  </button>
                                )}
                              </div>
                            );
                          })}

                          {!addingFusionGroup && (
                            <button
                              type="button"
                              data-add-fusion-group="true"
                              onClick={() => setAddingFusionGroup(true)}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-full border border-dashed px-2.5 py-1 text-[11px] font-medium"
                              style={{ borderColor: "var(--border-strong)", color: "var(--accent-ink)" }}
                            >
                              <Plus className="h-3 w-3" />
                              <span>{lang === "zh-CN" ? "新建分组" : "New Group"}</span>
                            </button>
                          )}
                        </div>

                        {addingFusionGroup && (
                          <div
                            className="mt-2 flex flex-wrap items-center gap-2 border-t pt-2"
                            style={{ borderColor: "var(--border)" }}
                          >
                            <input
                              autoFocus
                              type="text"
                              data-new-group-input="true"
                              value={newGroupName}
                              onChange={(e) => setNewGroupName(e.target.value)}
                              onKeyDown={(e) => {
                                if (e.key === "Enter") handleCreateFusionGroup();
                                if (e.key === "Escape") {
                                  setAddingFusionGroup(false);
                                  setNewGroupName("");
                                }
                              }}
                              placeholder={lang === "zh-CN" ? "组名，如 Security / Architects" : "Group name, e.g. Security"}
                              className="h-[28px] min-w-[168px] flex-1 rounded-[6px] border px-2.5 text-[11.5px] outline-none"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border-strong)",
                                color: "var(--text-primary)",
                              }}
                            />
                            <div className="flex items-center gap-1.5">
                              {FUSION_GROUP_ACCENTS.map((c) => {
                                const picked = newGroupAccent === c.hex;
                                return (
                                  <button
                                    key={c.hex}
                                    type="button"
                                    title={c.name}
                                    onClick={() => setNewGroupAccent(c.hex)}
                                    className="h-4 w-4 cursor-pointer rounded-full transition-transform"
                                    style={{
                                      background: c.hex,
                                      boxShadow: picked
                                        ? `0 0 0 2px var(--bg-card-soft), 0 0 0 3.5px ${c.hex}`
                                        : "none",
                                      transform: picked ? "scale(1.08)" : "scale(1)",
                                    }}
                                  />
                                );
                              })}
                            </div>
                            <div className="flex items-center gap-1">
                              <button
                                type="button"
                                data-save-fusion-group="true"
                                disabled={!newGroupName.trim()}
                                onClick={handleCreateFusionGroup}
                                className="cursor-pointer rounded-[6px] px-2.5 py-1 text-[11px] font-semibold disabled:opacity-40"
                                style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                              >
                                {lang === "zh-CN" ? "创建" : "Create"}
                              </button>
                              <button
                                type="button"
                                onClick={() => {
                                  setAddingFusionGroup(false);
                                  setNewGroupName("");
                                }}
                                className="calm-ctl cursor-pointer rounded-[6px] border px-2 py-1 text-[11px]"
                                style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                              >
                                {lang === "zh-CN" ? "取消" : "Cancel"}
                              </button>
                            </div>
                          </div>
                        )}
                      </div>

                      {/* Identity Rows */}
                      {(() => {
                        const groupMap = new Map(prefs.fusionGroups.map((g) => [g.groupId, g]));
                        const visibleRoles =
                          fusionGroupFilter === "__all__"
                            ? prefs.fusionRoleBindings
                            : prefs.fusionRoleBindings.filter((r) => r.groupId === fusionGroupFilter);

                        if (visibleRoles.length === 0) {
                          return (
                            <div
                              className="rounded-[8px] border border-dashed py-6 text-center text-[12px]"
                              style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                            >
                              {lang === "zh-CN"
                                ? "该分组下暂无身份，点击右上角「新增身份」即可添加并自动成组。"
                                : "No identities in this group yet. Click New Identity above to add one."}
                            </div>
                          );
                        }

                        return (
                          <div className="divide-y" style={{ borderColor: "var(--border)" }}>
                            {visibleRoles.map((role) => {
                              const grp = groupMap.get(role.groupId);
                              const grpColor = grp?.accent ?? "#6C8EE8";
                              const grpName = grp?.name ?? role.groupId;
                              return (
                                <div
                                  key={role.roleId}
                                  data-fusion-role-row={role.roleId}
                                  className="grid grid-cols-[minmax(0,1.15fr)_58px_98px_minmax(0,1.35fr)_80px_56px] items-center gap-1.5 py-2.5 first:pt-0 last:pb-0"
                                  style={{ borderColor: "var(--border)" }}
                                >
                                  <div className="min-w-0 pr-1">
                                    <div className="flex items-center gap-1.5">
                                      <span
                                        className="truncate text-[12.5px] font-semibold"
                                        style={{ color: "var(--text-primary)" }}
                                      >
                                        {role.label}
                                      </span>
                                      <span
                                        className="inline-flex shrink-0 items-center gap-1 rounded-full border px-1.5 py-0.25 text-[10px] font-medium"
                                        style={{
                                          background: "var(--bg-card-soft)",
                                          borderColor: "var(--border)",
                                          color: "var(--text-secondary)",
                                        }}
                                      >
                                        <span
                                          className="h-1.5 w-1.5 rounded-full"
                                          style={{ background: grpColor }}
                                        />
                                        <span>{grpName}</span>
                                      </span>
                                    </div>
                                    {role.description && (
                                      <div
                                        className="mt-0.5 truncate text-[11px]"
                                        style={{ color: "var(--text-faint)" }}
                                      >
                                        {role.description}
                                      </div>
                                    )}
                                  </div>

                                  <SelectField
                                    value={role.tier}
                                    onChange={(val) =>
                                      updateRoleBinding(role.roleId, { tier: val as "L2" | "L3" })
                                    }
                                    options={[
                                      { value: "L2", label: "L2" },
                                      { value: "L3", label: "L3" },
                                    ]}
                                    className="font-code h-[28px] w-full text-[11px] font-semibold"
                                    style={{
                                      background:
                                        role.tier === "L2" ? "var(--accent-tint)" : "var(--status-ok-bg)",
                                      borderColor: "var(--border)",
                                      color:
                                        role.tier === "L2" ? "var(--accent-ink)" : "var(--status-ok)",
                                    }}
                                  />
                                  <SelectField
                                    value={role.mode}
                                    onChange={(val) =>
                                      updateRoleBinding(role.roleId, { mode: val as "pool" | "pinned" })
                                    }
                                    options={[
                                      { value: "pool", label: lang === "zh-CN" ? "跟随池" : "Auto Pool" },
                                      { value: "pinned", label: lang === "zh-CN" ? "指定模型" : "Pin Model" },
                                    ]}
                                    className="h-[28px] w-full text-[11.5px]"
                                  />
                                  <SelectField
                                    disabled={role.mode === "pool"}
                                    value={role.pinnedModel}
                                    onChange={(val) =>
                                      updateRoleBinding(role.roleId, { pinnedModel: val })
                                    }
                                    options={fusionModelOptionsWithCurrent(role.pinnedModel)}
                                    className="h-[28px] w-full text-[11.5px]"
                                    style={{ borderColor: "var(--border)" }}
                                  />
                                  <SelectField
                                    disabled={role.mode === "pool"}
                                    value={normalizeEffortKey(role.effort) || "medium"}
                                    onChange={(val) => updateRoleBinding(role.roleId, { effort: val })}
                                    options={effortOptionsFor(role.mode === "pinned" ? role.pinnedModel : prefs.fusionMain.model)}
                                    className="h-[28px] w-full text-[11.5px]"
                                    style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                                  />
                                  <div className="flex items-center justify-end gap-1">
                                    <button
                                      type="button"
                                      onClick={() => openEditIdentityModal(role)}
                                      title={lang === "zh-CN" ? "编辑身份与职责 Prompt" : "Edit identity & role prompt"}
                                      className="calm-ctl flex h-[26px] w-[26px] cursor-pointer items-center justify-center rounded-[6px] border"
                                      style={{
                                        borderColor: "var(--border)",
                                        color: "var(--text-secondary)",
                                      }}
                                    >
                                      <Pencil className="h-3 w-3" />
                                    </button>
                                    {!role.builtin ? (
                                      <button
                                        type="button"
                                        onClick={() => handleDeleteIdentity(role.roleId)}
                                        title={lang === "zh-CN" ? "删除自定义身份" : "Delete custom identity"}
                                        className="calm-ctl flex h-[26px] w-[26px] cursor-pointer items-center justify-center rounded-[6px] border"
                                        style={{
                                          borderColor: "var(--border)",
                                          color: "var(--status-err)",
                                        }}
                                      >
                                        <Trash2 className="h-3 w-3" />
                                      </button>
                                    ) : (
                                      <span className="h-[26px] w-[26px]" aria-hidden="true" />
                                    )}
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        );
                      })()}
                    </div>

                    {/* Budget & Codex-style Gradient Slider + Adaptive Step Budget (#20, #21, #22) */}
                    <div>
                      <SettingRow
                        label={lang === "zh-CN" ? "成本与质量倾向" : "Cost vs Quality Preference"}
                        hint={prefTierLabel}
                      >
                        <div className="w-[260px] select-none">
                          {/* Codex-style multi-stop stepped gradient track */}
                          <div className="relative flex h-6 items-center">
                            <div
                              className="h-2 w-full rounded-full"
                              style={{
                                background:
                                  "linear-gradient(90deg, #10A37F 0%, #0EA5E9 38%, #3B82F6 68%, #845EF7 100%)",
                              }}
                            />
                            <input
                              type="range"
                              min={0}
                              max={100}
                              step={5}
                              value={prefs.fusionPreference}
                              onChange={(e) => onChangePrefs({ fusionPreference: Number(e.target.value) })}
                              aria-label="Cost vs Quality Preference"
                              className="absolute inset-0 h-full w-full cursor-pointer opacity-0"
                            />
                            <div
                              className="pointer-events-none absolute top-1/2 h-4 w-4 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white shadow-md transition-all"
                              style={{
                                left: `${prefs.fusionPreference}%`,
                                background:
                                  prefs.fusionPreference < 35
                                    ? "#10A37F"
                                    : prefs.fusionPreference < 70
                                      ? "#3B82F6"
                                      : "#845EF7",
                              }}
                            />
                          </div>
                          <div className="font-code mt-1 flex items-center justify-between text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                            <span>{lang === "zh-CN" ? "经济" : "Economy"}</span>
                            <span style={{ color: "var(--accent-ink)", fontWeight: 600 }}>
                              {prefs.fusionPreference} / 100
                            </span>
                            <span>{lang === "zh-CN" ? "深思" : "Quality"}</span>
                          </div>
                        </div>
                      </SettingRow>

                      <SettingRow
                        label={lang === "zh-CN" ? "单个专家最长运行秒数" : "Max Expert Timeout (seconds)"}
                        hint={lang === "zh-CN" ? "Adaptive 模式下按工单复杂度动态估算。" : "Adaptive estimates timeout per work order."}
                      >
                        <div className="grid grid-cols-[40px_90px_88px] items-center gap-2 text-[12px]">
                          <span className="font-code text-right text-[11px]" style={{ color: "var(--text-faint)" }}>
                            Sec
                          </span>
                          <label className="flex cursor-pointer items-center gap-1.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                            <input
                              type="checkbox"
                              checked={prefs.fusionMaxSecondsAdaptive}
                              onChange={(e) => onChangePrefs({ fusionMaxSecondsAdaptive: e.target.checked })}
                              className="h-3.5 w-3.5 accent-[var(--accent)]"
                            />
                            <span>Adaptive</span>
                          </label>
                          <input
                            type="number"
                            min={10}
                            max={86400}
                            disabled={prefs.fusionMaxSecondsAdaptive}
                            value={prefs.fusionMaxSeconds}
                            onChange={(e) => onChangePrefs({ fusionMaxSeconds: Number(e.target.value) || 600 })}
                            className="font-code h-[30px] w-full rounded-[6px] border px-2 text-right text-[12px] disabled:opacity-45"
                            style={{
                              background: "var(--bg-card-soft)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          />
                        </div>
                      </SettingRow>

                      {/* #7 Aligned Timeout & 2-row Step Budget checkboxes + inputs in exact matching columns */}
                      <SettingRow
                        label={lang === "zh-CN" ? "委派步数范围 (Step Budget)" : "Delegated Step Budget"}
                        hint={
                          lang === "zh-CN"
                            ? "勾选 Adaptive 的一侧由 Fusion 估算，取消勾选使用手填值。"
                            : "Checked Adaptive bounds are estimated automatically; unchecked use explicit limits."
                        }
                      >
                        <div className="flex flex-col items-end gap-2 text-[12px]">
                          <div className="grid grid-cols-[40px_90px_88px] items-center gap-2">
                            <span className="font-code text-right font-medium" style={{ color: "var(--text-secondary)" }}>
                              Min
                            </span>
                            <label className="flex cursor-pointer items-center gap-1.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                              <input
                                type="checkbox"
                                checked={prefs.fusionMinStepsAdaptive}
                                onChange={(e) =>
                                  onChangePrefs({ fusionMinStepsAdaptive: e.target.checked })
                                }
                                className="h-3.5 w-3.5 accent-[var(--accent)]"
                              />
                              <span>Adaptive</span>
                            </label>
                            <input
                              type="number"
                              min={1}
                              max={100}
                              disabled={prefs.fusionMinStepsAdaptive}
                              value={prefs.fusionMinSteps}
                              onChange={(e) => onChangePrefs({ fusionMinSteps: Number(e.target.value) || 4 })}
                              className="font-code h-[30px] w-full rounded-[6px] border px-2 text-right text-[12px] disabled:opacity-45"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                            />
                          </div>

                          <div className="grid grid-cols-[40px_90px_88px] items-center gap-2">
                            <span className="font-code text-right font-medium" style={{ color: "var(--text-secondary)" }}>
                              Max
                            </span>
                            <label className="flex cursor-pointer items-center gap-1.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                              <input
                                type="checkbox"
                                checked={prefs.fusionMaxStepsAdaptive}
                                onChange={(e) =>
                                  onChangePrefs({ fusionMaxStepsAdaptive: e.target.checked })
                                }
                                className="h-3.5 w-3.5 accent-[var(--accent)]"
                              />
                              <span>Adaptive</span>
                            </label>
                            <input
                              type="number"
                              min={1}
                              max={500}
                              disabled={prefs.fusionMaxStepsAdaptive}
                              value={prefs.fusionMaxSteps}
                              onChange={(e) => onChangePrefs({ fusionMaxSteps: Number(e.target.value) || 40 })}
                              className="font-code h-[30px] w-full rounded-[6px] border px-2 text-right text-[12px] disabled:opacity-45"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                            />
                          </div>
                        </div>
                      </SettingRow>
                    </div>
                  </div>
                )}

                {/* 5. CODING (PRO Autocomplete, Community Highlight Styles & Custom Multi-Extension Languages) */}
                {page === "coding" && (
                  <CodingSettingsPanel
                    lang={lang}
                    resolvedTheme={resolvedTheme}
                    coding={prefs.coding ?? DEFAULT_CODING_PREFS}
                    onChangeCoding={(patch) =>
                      onChangePrefs({
                        coding: {
                          ...(prefs.coding ?? DEFAULT_CODING_PREFS),
                          ...patch,
                        },
                      })
                    }
                    onNotify={notify}
                  />
                )}

                {/* 6. CUSTOMIZATION */}
                {page === "customization" && (
                  <div>
                    <SettingRow label={lang === "zh-CN" ? "回复语言" : "Response Language"}>
                      <SegControl
                        value={prefs.answerLanguage}
                        onChange={(answerLanguage) => onChangePrefs({ answerLanguage })}
                        options={[
                          { id: "auto", label: lang === "zh-CN" ? "跟随提问" : "Follow Prompt" },
                          { id: "zh-CN", label: "简体中文" },
                          { id: "en-US", label: "English" },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "思考与进度语言" : "Reasoning & Progress Language"}
                      hint={lang === "zh-CN" ? "模型或上游服务端可能不完全遵循此偏好。" : "Upstream providers may treat this as a soft hint."}
                    >
                      <SegControl
                        value={prefs.thinkingLanguage}
                        onChange={(thinkingLanguage) => onChangePrefs({ thinkingLanguage })}
                        options={[
                          { id: "auto", label: lang === "zh-CN" ? "跟随提问" : "Follow Prompt" },
                          { id: "zh-CN", label: "简体中文" },
                          { id: "en-US", label: "English" },
                        ]}
                      />
                    </SettingRow>

                    <SectionHeading>AGENTS.md</SectionHeading>
                    <div className="mb-2 flex items-center justify-between gap-2">
                      <SelectField
                        value={ruleScope}
                        onChange={setRuleScope}
                        options={[
                          {
                            value: "__global__",
                            label: lang === "zh-CN" ? "WittyWorkGo 全局规则" : "WittyWorkGo Global",
                          },
                          ...prefs.projects.map((p) => ({ value: p.name, label: p.name })),
                        ]}
                        className="h-[32px] min-w-[200px] rounded-[7px]"
                        style={{ background: "var(--bg-card)" }}
                      />
                      <div className="flex items-center gap-2">
                        {ruleScope === "__global__" && (
                          <button
                            type="button"
                            onClick={() => {
                              updateRuleText(DEFAULT_GLOBAL_AGENTS_MD);
                              notify(
                                lang === "zh-CN"
                                  ? "已载入默认全局 AGENTS.md 模板"
                                  : "Restored default Global AGENTS.md template",
                              );
                            }}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-2 py-1 text-[11px] font-medium"
                            style={{
                              background: "var(--bg-card-soft)",
                              borderColor: "var(--border)",
                              color: "var(--text-secondary)",
                            }}
                          >
                            {lang === "zh-CN" ? "恢复默认模板" : "Default Template"}
                          </button>
                        )}
                        <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                          {new Blob([currentRuleText]).size.toLocaleString()} / 32,768 bytes
                        </span>
                      </div>
                    </div>

                    <textarea
                      rows={10}
                      value={currentRuleText}
                      onChange={(e) => updateRuleText(e.target.value)}
                      spellCheck={false}
                      className="font-code w-full rounded-[9px] border p-3 text-[12px] leading-relaxed outline-none"
                      style={{
                        background: "var(--bg-card)",
                        borderColor: "var(--border-strong)",
                        color: "var(--text-primary)",
                      }}
                    />

                    <div className="mt-2.5 flex items-center gap-3">
                      <button
                        type="button"
                        onClick={() => {
                          setRuleSavedBanner(true);
                          notify(lang === "zh-CN" ? "AGENTS.md 规则已保存" : "AGENTS.md rules saved");
                        }}
                        className="cursor-pointer rounded-[7px] px-3.5 py-1.5 text-[12px] font-semibold"
                        style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                      >
                        {lang === "zh-CN" ? "保存规则" : "Save Rules"}
                      </button>
                      {ruleSavedBanner && (
                        <span className="text-[11.5px]" style={{ color: "var(--status-ok)" }}>
                          {lang === "zh-CN" ? "下一次发送消息时自动生效。" : "Active on next message."}
                        </span>
                      )}
                    </div>
                  </div>
                )}

                {/* 6. SHARED MEMORY (#18 Mark All Read + Mute Notifications, #19 Three.js 3D Star Map) */}
                {page === "memory" && (
                  <div>
                    <SettingRow
                      label={lang === "zh-CN" ? "启用共享记忆" : "Enable Shared Memory"}
                      hint={
                        lang === "zh-CN"
                          ? "WittyHarness、Devin 与 Factory 共享你的偏好、项目约定与排坑笔记。"
                          : "Shares user preferences, project conventions, and root-cause notes across engines."
                      }
                    >
                      <ToggleSwitch
                        checked={prefs.memoryEnabled}
                        onChange={(memoryEnabled) => onChangePrefs({ memoryEnabled })}
                        ariaLabel="Enable shared memory"
                      />
                    </SettingRow>

                    {prefs.memoryEnabled && (
                      <>
                        <SettingRow label={lang === "zh-CN" ? "参与引擎" : "Enabled Engines"}>
                          <div className="flex flex-wrap gap-3 text-[12px]">
                            {(["wittyharness", "devin", "factory"] as const).map((eng) => {
                              const on = prefs.memoryEngines.includes(eng);
                              return (
                                <label key={eng} className="flex cursor-pointer items-center gap-1.5" style={{ color: "var(--text-primary)" }}>
                                  <input
                                    type="checkbox"
                                    checked={on}
                                    onChange={(e) =>
                                      onChangePrefs({
                                        memoryEngines: e.target.checked
                                          ? [...prefs.memoryEngines, eng]
                                          : prefs.memoryEngines.filter((x) => x !== eng),
                                      })
                                    }
                                    className="accent-[var(--accent)]"
                                  />
                                  <span className="capitalize">{eng}</span>
                                </label>
                              );
                            })}
                          </div>
                        </SettingRow>

                        <SettingRow label={lang === "zh-CN" ? "新会话首条消息自动带入相关笔记" : "Auto-Recall Notes on First Turn"}>
                          <ToggleSwitch
                            checked={prefs.memoryRecall}
                            onChange={(memoryRecall) => onChangePrefs({ memoryRecall })}
                            ariaLabel="Auto recall"
                          />
                        </SettingRow>

                        {/* #18 One-Click Mark All Read & Mute Notifications */}
                        <div className="mt-4 mb-2 flex flex-wrap items-center justify-between gap-2">
                          <h4
                            className="text-[11px] font-semibold tracking-[0.06em] uppercase select-none"
                            style={{ color: "var(--text-faint)" }}
                          >
                            {lang === "zh-CN" ? "3D 记忆星图与笔记" : "3D Memory Star Map & Notes"} ({filteredNotes.length})
                          </h4>

                          <div className="flex items-center gap-2">
                            <button
                              type="button"
                              onClick={() => {
                                onChangePrefs({
                                  memoryNotes: prefs.memoryNotes.map((n) => ({ ...n, status: "active" })),
                                });
                                notify(lang === "zh-CN" ? "已全部标为已读" : "All memory notes marked as read");
                              }}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border-strong)",
                                color: "var(--text-primary)",
                              }}
                            >
                              <CheckCheck className="h-3.5 w-3.5" style={{ color: "var(--status-ok)" }} />
                              <span>{lang === "zh-CN" ? "一键已读" : "Mark All Read"}</span>
                            </button>

                            <button
                              type="button"
                              onClick={() =>
                                onChangePrefs({ memoryMuteNotify: !prefs.memoryMuteNotify })
                              }
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                              style={{
                                background: prefs.memoryMuteNotify ? "var(--accent-tint)" : "var(--bg-card)",
                                borderColor: prefs.memoryMuteNotify ? "var(--border-active)" : "var(--border-strong)",
                                color: prefs.memoryMuteNotify ? "var(--accent-ink)" : "var(--text-secondary)",
                              }}
                            >
                              <BellOff className="h-3.5 w-3.5" />
                              <span>
                                {prefs.memoryMuteNotify
                                  ? lang === "zh-CN"
                                    ? "已静音提醒"
                                    : "Muted Notify"
                                  : lang === "zh-CN"
                                    ? "静音提醒"
                                    : "Mute Notify"}
                              </span>
                            </button>
                          </div>
                        </div>

                        <MemoryStarMap
                          lang={lang}
                          resolvedTheme={resolvedTheme}
                          notes={prefs.memoryNotes}
                          selectedId={selectedNoteId}
                          matchIds={matchIds}
                          onSelect={setSelectedNoteId}
                        />

                        <input
                          type="text"
                          value={memSearch}
                          onChange={(e) => setMemSearch(e.target.value)}
                          placeholder={lang === "zh-CN" ? "筛选笔记并在 3D 星图高亮..." : "Filter notes and highlight 3D stars..."}
                          className="mb-3 w-full rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        />

                        <div className="space-y-2">
                          {filteredNotes.map((note) => {
                            const selected = note.id === selectedNoteId;
                            const beginEdit = () => {
                              setSelectedNoteId(note.id);
                              setEditingNoteId(note.id);
                              setEditNoteDraft({
                                title: note.title,
                                kind: note.kind,
                                scope: note.scope,
                                content: note.content,
                              });
                            };
                            return (
                              <div
                                key={note.id}
                                onClick={() => setSelectedNoteId(note.id)}
                                onDoubleClick={beginEdit}
                                title={lang === "zh-CN" ? "双击打开记忆编辑弹窗" : "Double-click to open edit dialog"}
                                className="cursor-pointer rounded-[9px] border p-3 transition-colors"
                                style={{
                                  background: selected ? "var(--accent-tint)" : "var(--bg-card)",
                                  borderColor:
                                    selected || note.status === "pending"
                                      ? "var(--border-active)"
                                      : "var(--border)",
                                  boxShadow: selected ? "inset 3px 0 0 var(--accent)" : "none",
                                }}
                              >
                                <div className="flex items-center justify-between gap-2">
                                  <div className="flex items-center gap-2">
                                    <span className="text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                      {note.title}
                                    </span>
                                    <span
                                      className="font-code rounded px-1.5 py-0.5 text-[10px]"
                                      style={{
                                        background: note.status === "pending" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                                        color: note.status === "pending" ? "var(--accent-ink)" : "var(--text-secondary)",
                                      }}
                                    >
                                      {note.status === "pending"
                                        ? lang === "zh-CN"
                                          ? "待确认"
                                          : "Pending"
                                        : note.kind}
                                    </span>
                                  </div>
                                  <div className="flex items-center gap-1.5">
                                    {note.status === "pending" && (
                                      <button
                                        type="button"
                                        onClick={(e) => {
                                          e.stopPropagation();
                                          onChangePrefs({
                                            memoryNotes: prefs.memoryNotes.map((n) =>
                                              n.id === note.id ? { ...n, status: "active" } : n,
                                            ),
                                          });
                                        }}
                                        className="cursor-pointer rounded px-2 py-0.5 text-[11px] font-medium"
                                        style={{ background: "var(--status-ok-bg)", color: "var(--status-ok)" }}
                                      >
                                        {lang === "zh-CN" ? "批准" : "Approve"}
                                      </button>
                                    )}
                                    <button
                                      type="button"
                                      title={lang === "zh-CN" ? "编辑记忆" : "Edit Note"}
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        beginEdit();
                                      }}
                                      className="calm-ctl flex h-6 cursor-pointer items-center gap-1 rounded px-1.5 text-[11px]"
                                      style={{ color: "var(--accent-ink)" }}
                                    >
                                      <Pencil className="h-3 w-3" />
                                      <span>{lang === "zh-CN" ? "编辑" : "Edit"}</span>
                                    </button>
                                    <button
                                      type="button"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        onChangePrefs({
                                          memoryNotes: prefs.memoryNotes.filter((n) => n.id !== note.id),
                                        });
                                      }}
                                      className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
                                      style={{ color: "var(--text-faint)" }}
                                    >
                                      <Trash2 className="h-3.5 w-3.5" />
                                    </button>
                                  </div>
                                </div>
                                <p className="mt-1 text-[11.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                                  {note.content}
                                </p>
                              </div>
                            );
                          })}
                        </div>
                      </>
                    )}
                  </div>
                )}

                {/* 7. EXTERNAL PROGRAMS */}
                {page === "programs" && (
                  <div className="space-y-3">
                    <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "WittyWorkGo 内置原生引擎不依赖外部程序；下方用于管理 AAF 桌面伴侣自动识别及可选 ACP 外部运行时路径。"
                        : "Built-in WittyWorkGo providers require zero external CLIs. Manage AAF Companion auto-discovery and optional ACP runtimes below."}
                    </p>
                    {(
                      [
                        {
                          id: "aaf" as const,
                          label:
                            lang === "zh-CN"
                              ? "Agent Avatar Framework (AAF · Iris 伴侣)"
                              : "Agent Avatar Framework (AAF · Iris Companion)",
                          hint:
                            lang === "zh-CN"
                              ? "通过 %LOCALAPPDATA%\\AAF\\runtime.json 自动探测"
                              : "Auto-discovered via %LOCALAPPDATA%\\AAF\\runtime.json",
                          modeKey: "aafMode",
                          foundKey: "aafFound",
                          pathKey: "aafPath",
                          placeholder: "C:\\Path\\To\\runtime.json",
                        },
                        {
                          id: "antigravity" as const,
                          label: "Antigravity CLI (agy)",
                          hint: undefined,
                          modeKey: "antigravityMode",
                          foundKey: "antigravityFound",
                          pathKey: "antigravityPath",
                          placeholder: "C:\\Path\\To\\agy.exe",
                        },
                        {
                          id: "devin" as const,
                          label: "Devin CLI (devin)",
                          hint: undefined,
                          modeKey: "devinMode",
                          foundKey: "devinFound",
                          pathKey: "devinPath",
                          placeholder: "C:\\Path\\To\\devin.exe",
                        },
                        {
                          id: "factory" as const,
                          label: "Factory CLI (droid)",
                          hint: undefined,
                          modeKey: "factoryMode",
                          foundKey: "factoryFound",
                          pathKey: "factoryPath",
                          placeholder: "C:\\Path\\To\\droid.exe",
                        },
                      ] as const
                    ).map((prog) => {
                      const mode = prefs[prog.modeKey];
                      const found = prefs[prog.foundKey];
                      const customPath = prefs[prog.pathKey];
                      const isProbing = probingProgramId === prog.id;
                      const syncProgram = async (nextMode: "auto" | "custom", nextPath: string) => {
                        setProbingProgramId(prog.id);
                        try {
                          const res =
                            prog.id === "aaf"
                              ? await onUpdateAafConfig?.(nextMode, nextPath)
                              : await onUpdateAcpConfig?.(prog.id, nextMode, nextPath);
                          if (res) {
                            if (res.found) {
                              notify(
                                lang === "zh-CN"
                                  ? `已检测到 ${prog.label}：${res.resolvedPath || res.detail || "OK"}`
                                  : `Detected ${prog.label}: ${res.resolvedPath || res.detail || "OK"}`,
                                "ok",
                              );
                            } else {
                              notify(
                                lang === "zh-CN"
                                  ? `未检测到 ${prog.label}${res.detail ? `（${res.detail}）` : ""}`
                                  : `${prog.label} not found${res.detail ? ` (${res.detail})` : ""}`,
                                "error",
                              );
                            }
                          }
                        } catch (err) {
                          notify(String(err instanceof Error ? err.message : err), "error");
                        } finally {
                          window.setTimeout(() => setProbingProgramId(""), 350);
                        }
                      };
                      return (
                        <div
                          key={prog.modeKey}
                          className="rounded-[10px] border p-4"
                          style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                        >
                          <div className="mb-2 flex items-center justify-between gap-3">
                            <div className="min-w-0 flex-1">
                              <span className="block truncate text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                {prog.label}
                              </span>
                              {prog.hint && (
                                <span className="mt-0.5 block truncate text-[11px]" style={{ color: "var(--text-secondary)" }}>
                                  {prog.hint}
                                </span>
                              )}
                            </div>
                            <div className="flex shrink-0 items-center gap-1.5">
                              {mode === "auto" && (
                                <button
                                  type="button"
                                  title={lang === "zh-CN" ? "重新自动探测" : "Re-detect now"}
                                  onClick={() => void syncProgram("auto", "")}
                                  className="calm-ctl flex h-[30px] w-[30px] cursor-pointer items-center justify-center rounded-[7px] border"
                                  style={{
                                    background: "var(--bg-card-soft)",
                                    borderColor: "var(--border)",
                                    color: "var(--text-secondary)",
                                  }}
                                >
                                  <RefreshCw className={`h-3.5 w-3.5 ${isProbing ? "animate-spin" : ""}`} />
                                </button>
                              )}
                              <SegControl
                                value={mode}
                                onChange={(v) => {
                                  onChangePrefs({ [prog.modeKey]: v });
                                  void syncProgram(v, v === "auto" ? "" : customPath);
                                }}
                                options={[
                                  { id: "auto", label: lang === "zh-CN" ? "自动检测" : "Auto-Detect" },
                                  { id: "custom", label: lang === "zh-CN" ? "指定路径" : "Custom Path" },
                                ]}
                              />
                            </div>
                          </div>
                          {mode === "auto" ? (
                            <div
                              className="font-code rounded-[6px] border px-3 py-1.5 text-[11.5px] select-text"
                              style={{
                                background: "var(--bg-card-soft)",
                                borderColor: "var(--border)",
                                color: found ? "var(--text-primary)" : "var(--text-faint)",
                              }}
                            >
                              {found ||
                                (lang === "zh-CN"
                                  ? "（未在 PATH 或默认安装路径中检测到）"
                                  : "(Not found in PATH or default install paths)")}
                            </div>
                          ) : (
                            <input
                              type="text"
                              value={customPath}
                              onChange={(e) => {
                                const val = e.target.value;
                                onChangePrefs({ [prog.pathKey]: val });
                              }}
                              onBlur={(e) => syncProgram("custom", e.target.value)}
                              onKeyDown={(e) => {
                                if (e.key === "Enter") {
                                  syncProgram("custom", (e.target as HTMLInputElement).value);
                                }
                              }}
                              placeholder={prog.placeholder}
                              className="font-code w-full rounded-[6px] border px-3 py-1.5 text-[12px] outline-none"
                              style={{
                                background: "var(--bg-card-soft)",
                                borderColor: "var(--border-strong)",
                                color: "var(--text-primary)",
                              }}
                            />
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}

                {/* 8. PROJECTS */}
                {page === "projects" && (
                  <div className="space-y-3">
                    <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "管理侧边栏挂载的项目文件夹；从列表中移除不会删除磁盘文件或已保存会话。"
                        : "Workspace project folders shown in the sidebar. Removing an entry never deletes disk files or sessions."}
                    </p>

                    <div className="space-y-2">
                      {prefs.projects.map((proj) => (
                        <div
                          key={proj.id}
                          className="flex items-center justify-between gap-3 rounded-[9px] border px-3.5 py-2.5"
                          style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                        >
                          <div className="min-w-0">
                            <div className="flex items-center gap-2">
                              <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                {proj.name}
                              </span>
                              <span
                                className="font-code rounded px-1.5 py-0.5 text-[10.5px]"
                                style={{ background: "var(--bg-card-soft)", color: "var(--text-secondary)" }}
                              >
                                {proj.branch}
                              </span>
                            </div>
                            <div className="font-code mt-0.5 truncate text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                              {proj.path}
                            </div>
                          </div>
                          <button
                            type="button"
                            onClick={() => {
                              if (onRemoveProject) {
                                void onRemoveProject(proj.id);
                              } else {
                                onChangePrefs({
                                  projects: prefs.projects.filter((p) => p.id !== proj.id),
                                });
                              }
                            }}
                            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                            style={{ color: "var(--text-faint)" }}
                            title={lang === "zh-CN" ? "从列表移除" : "Remove from list"}
                          >
                            <Trash2 className="h-4 w-4" />
                          </button>
                        </div>
                      ))}
                    </div>

                    {/* #26 Clean Add Project button only (no raw path text input box!) */}
                    <div className="pt-1">
                      <button
                        type="button"
                        onClick={async () => {
                          if (isNativeWails && onPickProjectDirectory && onAddProjectPath) {
                            try {
                              const picked = await onPickProjectDirectory();
                              if (picked) {
                                await onAddProjectPath(picked);
                                notify(
                                  lang === "zh-CN"
                                    ? `已挂载项目：${picked}`
                                    : `Mounted project: ${picked}`,
                                );
                              }
                            } catch (err) {
                              notify(String(err instanceof Error ? err.message : err));
                            }
                            return;
                          }
                          setAddingProjectModal((v) => !v);
                        }}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[8px] border px-3.5 py-2 text-[12px] font-semibold"
                        style={{
                          background: "var(--accent)",
                          borderColor: "var(--accent)",
                          color: "var(--accent-text)",
                        }}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        <span>{lang === "zh-CN" ? "Add Project (添加项目)" : "Add Project"}</span>
                      </button>

                      {addingProjectModal && (
                        <div
                          className="mt-2.5 space-y-2.5 rounded-[10px] border p-3.5"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            boxShadow: "var(--shadow-card)",
                          }}
                        >
                          <div className="text-[12px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN" ? "选择 / 挂载工作区目录" : "Mount Workspace Directory"}
                          </div>
                          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                            <input
                              autoFocus
                              type="text"
                              value={newProjectNameInput}
                              onChange={(e) => setNewProjectNameInput(e.target.value)}
                              placeholder={lang === "zh-CN" ? "项目名称" : "Project Name"}
                              className="rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                            />
                            <input
                              type="text"
                              value={newProjectPath}
                              onChange={(e) => setNewProjectPath(e.target.value)}
                              placeholder="D:\\Development\\MyApp"
                              className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                            />
                          </div>
                          <div className="flex items-center justify-end gap-2">
                            <button
                              type="button"
                              onClick={() => setAddingProjectModal(false)}
                              className="calm-ctl cursor-pointer rounded-[6px] border px-3 py-1 text-[11.5px]"
                              style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                            >
                              {lang === "zh-CN" ? "取消" : "Cancel"}
                            </button>
                            <button
                              type="button"
                              onClick={async () => {
                                const name = newProjectNameInput.trim() || "NewWorkspace";
                                const path = newProjectPath.trim() || `D:\\Development\\${name}`;
                                try {
                                  if (onAddProjectPath) {
                                    await onAddProjectPath(path, name);
                                  } else {
                                    onChangePrefs({
                                      projects: [
                                        ...prefs.projects,
                                        { id: `proj-${Date.now()}`, name, path, branch: "main" },
                                      ],
                                    });
                                  }
                                  setNewProjectNameInput("");
                                  setNewProjectPath("");
                                  setAddingProjectModal(false);
                                  notify(lang === "zh-CN" ? `已挂载项目 ${name}` : `Added project ${name}`);
                                } catch (err) {
                                  notify(String(err instanceof Error ? err.message : err), "error");
                                }
                              }}
                              className="cursor-pointer rounded-[6px] px-3 py-1 text-[11.5px] font-semibold"
                              style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                            >
                              {lang === "zh-CN" ? "确认挂载" : "Mount"}
                            </button>
                          </div>
                        </div>
                      )}
                    </div>
                  </div>
                )}

                {/* 9. PLUGINS & MCP (Connectors Official+3P, Skills + Live GitHub Skill Market, Plugins + Market, Hooks + Market, MCP) */}
                {page === "connections" && (
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <SegControl
                        value={connTab}
                        onChange={setConnTab}
                        options={[
                          { id: "connectors", label: lang === "zh-CN" ? "连接器" : "Connectors" },
                          { id: "skill", label: "Skills" },
                          { id: "skill-market", label: lang === "zh-CN" ? "技能商店" : "Skill Market" },
                          { id: "plugin", label: lang === "zh-CN" ? "插件包" : "Plugins" },
                          { id: "hook", label: "Hooks" },
                          { id: "mcp", label: "MCP" },
                        ]}
                      />
                      <div className="flex items-center gap-1.5">
                        {connTab === "connectors" && (
                          <SegControl
                            value={connectorView}
                            onChange={setConnectorView}
                            options={[
                              { id: "installed", label: lang === "zh-CN" ? "已启用" : "Installed" },
                              { id: "store", label: lang === "zh-CN" ? "第三方工具库" : "Tool Catalog" },
                            ]}
                          />
                        )}
                        {connTab === "plugin" && (
                          <>
                            <SegControl
                              value={pluginView}
                              onChange={setPluginView}
                              options={[
                                { id: "installed", label: lang === "zh-CN" ? "已安装" : "Installed" },
                                { id: "store", label: lang === "zh-CN" ? "插件商店" : "Plugin Market" },
                              ]}
                            />
                            <button
                              type="button"
                              onClick={() => setAddingCustomPlugin((v) => !v)}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1 text-[12px] font-medium"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border-strong)",
                                color: "var(--accent-ink)",
                              }}
                            >
                              <Plus className="h-3.5 w-3.5" />
                              <span>{lang === "zh-CN" ? "导入插件" : "Add Plugin"}</span>
                            </button>
                          </>
                        )}
                        {connTab === "hook" && (
                          <>
                            <SegControl
                              value={hookView}
                              onChange={setHookView}
                              options={[
                                { id: "installed", label: lang === "zh-CN" ? "已启用" : "Installed" },
                                { id: "store", label: lang === "zh-CN" ? "Hook 商店" : "Hook Market" },
                              ]}
                            />
                            <button
                              type="button"
                              onClick={() => setAddingCustomHook((v) => !v)}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1 text-[12px] font-medium"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border-strong)",
                                color: "var(--accent-ink)",
                              }}
                            >
                              <Plus className="h-3.5 w-3.5" />
                              <span>{lang === "zh-CN" ? "新建 Hook" : "New Hook"}</span>
                            </button>
                          </>
                        )}
                        {onDiscoverLocalExtensions && (connTab === "skill" || connTab === "mcp") && (
                          <button
                            type="button"
                            disabled={discoveringExt}
                            onClick={async () => {
                              setDiscoveringExt(true);
                              try {
                                const count = await onDiscoverLocalExtensions();
                                notify(
                                  lang === "zh-CN"
                                    ? `已扫描本机客户端目录，发现 ${count} 项本地扩展`
                                    : `Discovered ${count} local extension(s) on this machine`,
                                );
                              } finally {
                                window.setTimeout(() => setDiscoveringExt(false), 300);
                              }
                            }}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[12px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          >
                            <RefreshCw className={`h-3.5 w-3.5 ${discoveringExt ? "animate-spin" : ""}`} />
                            <span>{lang === "zh-CN" ? "扫描本机发现" : "Discover Local"}</span>
                          </button>
                        )}
                        {connTab === "mcp" && (
                          <button
                            type="button"
                            onClick={() => setAddingMcp((v) => !v)}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1 text-[12px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--accent-ink)",
                            }}
                          >
                            <Plus className="h-3.5 w-3.5" />
                            <span>{lang === "zh-CN" ? "添加 MCP" : "Add MCP"}</span>
                          </button>
                        )}
                      </div>
                    </div>

                    {/* Custom Plugin Import Drawer */}
                    {addingCustomPlugin && connTab === "plugin" && (
                      <div
                        className="space-y-2 rounded-[9px] border p-3"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                      >
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <input
                            type="text"
                            value={customPluginName}
                            onChange={(e) => setCustomPluginName(e.target.value)}
                            placeholder={lang === "zh-CN" ? "插件名称（如 My Code Pack）" : "Plugin Name (e.g. My Code Pack)"}
                            className="rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                          <input
                            type="text"
                            value={customPluginSource}
                            onChange={(e) => setCustomPluginSource(e.target.value)}
                            placeholder={lang === "zh-CN" ? "GitHub 仓库（owner/repo）或本地路径" : "GitHub repo (owner/repo) or local path"}
                            className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                        </div>
                        <div className="flex items-center justify-end gap-2">
                          <button
                            type="button"
                            onClick={() => setAddingCustomPlugin(false)}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-1 text-[11.5px]"
                            style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                          >
                            {lang === "zh-CN" ? "取消" : "Cancel"}
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              const name = customPluginName.trim();
                              const src = customPluginSource.trim();
                              if (!name || !src) return;
                              onChangePrefs({
                                connections: [
                                  ...prefs.connections,
                                  {
                                    id: `plugin-custom-${Date.now()}`,
                                    kind: "plugin",
                                    name,
                                    source: src,
                                    description: lang === "zh-CN" ? `自定义导入插件：${src}` : `Custom imported plugin: ${src}`,
                                    enabled: true,
                                    official: false,
                                  },
                                ],
                              });
                              setCustomPluginName("");
                              setCustomPluginSource("");
                              setAddingCustomPlugin(false);
                              setPluginView("installed");
                              notify(lang === "zh-CN" ? `已导入插件「${name}」` : `Imported plugin "${name}"`);
                            }}
                            className="cursor-pointer rounded-[6px] px-3 py-1 text-[11.5px] font-semibold"
                            style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                          >
                            {lang === "zh-CN" ? "保存并启用" : "Install Plugin"}
                          </button>
                        </div>
                      </div>
                    )}

                    {/* Custom Hook Builder Drawer */}
                    {addingCustomHook && connTab === "hook" && (
                      <div
                        className="space-y-2 rounded-[9px] border p-3"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                      >
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                          <SelectField
                            value={customHookEvent}
                            onChange={(v) => setCustomHookEvent(v as typeof customHookEvent)}
                            options={[
                              { value: "PreToolUse", label: "PreToolUse" },
                              { value: "PostToolUse", label: "PostToolUse" },
                              { value: "Stop", label: "Stop" },
                              { value: "Notification", label: "Notification" },
                            ]}
                            className="h-[32px] w-full"
                            style={{ background: "var(--bg-card)" }}
                          />
                          <input
                            type="text"
                            value={customHookName}
                            onChange={(e) => setCustomHookName(e.target.value)}
                            placeholder={lang === "zh-CN" ? "Hook 名称" : "Hook Name"}
                            className="rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                          <input
                            type="text"
                            value={customHookCmd}
                            onChange={(e) => setCustomHookCmd(e.target.value)}
                            placeholder={lang === "zh-CN" ? "执行命令（如 gofmt -w $FILE）" : "Command (e.g. gofmt -w $FILE)"}
                            className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                        </div>
                        <div className="flex items-center justify-end gap-2">
                          <button
                            type="button"
                            onClick={() => setAddingCustomHook(false)}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-1 text-[11.5px]"
                            style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                          >
                            {lang === "zh-CN" ? "取消" : "Cancel"}
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              const name = customHookName.trim();
                              const cmd = customHookCmd.trim();
                              if (!name || !cmd) return;
                              onChangePrefs({
                                connections: [
                                  ...prefs.connections,
                                  {
                                    id: `hook-custom-${Date.now()}`,
                                    kind: "hook",
                                    name,
                                    source: `${customHookEvent} · Custom Hook`,
                                    description: `${customHookEvent} -> ${cmd}`,
                                    enabled: true,
                                    official: false,
                                    command: cmd,
                                  },
                                ],
                              });
                              setCustomHookName("");
                              setCustomHookCmd("");
                              setAddingCustomHook(false);
                              setHookView("installed");
                              notify(lang === "zh-CN" ? `已创建 Hook「${name}」` : `Created hook "${name}"`);
                            }}
                            className="cursor-pointer rounded-[6px] px-3 py-1 text-[11.5px] font-semibold"
                            style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                          >
                            {lang === "zh-CN" ? "保存 Hook" : "Save Hook"}
                          </button>
                        </div>
                      </div>
                    )}

                    {addingMcp && connTab === "mcp" && (
                      <div
                        className="space-y-2 rounded-[9px] border p-3"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                      >
                        <div className="grid grid-cols-2 gap-2">
                          <input
                            type="text"
                            value={mcpName}
                            onChange={(e) => setMcpName(e.target.value)}
                            placeholder="MCP Server Name"
                            className="rounded-[6px] border px-2.5 py-1.5 text-[12px]"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                          <input
                            type="text"
                            value={mcpCmd}
                            onChange={(e) => setMcpCmd(e.target.value)}
                            placeholder="Command (e.g. npx -y ...)"
                            className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px]"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                        </div>
                        <button
                          type="button"
                          onClick={() => {
                            if (!mcpName.trim() || !mcpCmd.trim()) return;
                            onChangePrefs({
                              connections: [
                                ...prefs.connections,
                                {
                                  id: `mcp-${Date.now()}`,
                                  kind: "mcp",
                                  name: mcpName.trim(),
                                  source: "Custom MCP Server",
                                  description: mcpCmd.trim(),
                                  enabled: true,
                                  official: false,
                                  command: mcpCmd.trim(),
                                },
                              ],
                            });
                            setMcpName("");
                            setMcpCmd("");
                            setAddingMcp(false);
                            notify(lang === "zh-CN" ? "MCP 服务已添加" : "MCP server added");
                          }}
                          className="cursor-pointer rounded-[6px] px-3 py-1 text-[12px] font-semibold"
                          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                        >
                          {lang === "zh-CN" ? "保存 MCP" : "Save MCP"}
                        </button>
                      </div>
                    )}

                    {/* SKILL MARKET: Registry Dropdown + Live GitHub Fetch + Category Dropdown + Install */}
                    {connTab === "skill-market" ? (() => {
                      const activeRepo = marketRepo === "custom" ? customSkillRepo.trim() : marketRepo;
                      const liveOnlineItems: SkillMarketCatalogItem[] =
                        activeRepo && activeRepo.includes("/") && onlineSkillsByRepo[activeRepo]
                          ? onlineSkillsByRepo[activeRepo].map((os) => ({
                              slug: os.slug,
                              name: os.name,
                              zhName: os.name,
                              category: os.category || "engineering",
                              registry: os.registry,
                              official: false,
                              rawUrl: os.rawUrl,
                              repoUrl: os.repoUrl,
                              description: os.description,
                              zhDescription: os.description,
                              tags: os.tags?.length ? os.tags : [os.registry],
                              content: "",
                            }))
                          : [];

                      const sourceItems: SkillMarketCatalogItem[] =
                        marketRepo === "all"
                          ? SKILL_MARKET_CATALOG
                          : marketRepo === "WittyWorkGo"
                            ? SKILL_MARKET_CATALOG.filter((s) => s.official)
                            : liveOnlineItems.length > 0
                              ? liveOnlineItems
                              : SKILL_MARKET_CATALOG.filter(
                                  (s) => s.registry.toLowerCase() === activeRepo.toLowerCase(),
                                );

                      const filteredSkills = sourceItems.filter((sk) => {
                        if (marketCategory !== "all" && sk.category !== marketCategory) return false;
                        const q = marketSearch.trim().toLowerCase();
                        if (!q) return true;
                        return (
                          sk.name.toLowerCase().includes(q) ||
                          sk.zhName.toLowerCase().includes(q) ||
                          sk.slug.includes(q) ||
                          sk.description.toLowerCase().includes(q) ||
                          sk.zhDescription.toLowerCase().includes(q) ||
                          sk.tags.some((tg) => tg.toLowerCase().includes(q))
                        );
                      });

                      return (
                        <div className="space-y-3" data-skill-market-panel="true">
                          <div className="flex flex-wrap items-center gap-2">
                            <div className="min-w-[215px]">
                              <SelectField
                                value={marketRepo}
                                onChange={(val) => {
                                  setMarketRepo(val);
                                  setOnlineSkillsError("");
                                }}
                                options={ONLINE_SKILL_REPOS.map((r) => ({
                                  value: r.id,
                                  label: lang === "zh-CN" ? r.zhLabel : r.label,
                                }))}
                                className="h-[32px] w-full"
                                style={{ background: "var(--bg-card)" }}
                              />
                            </div>
                            <div className="min-w-[126px]">
                              <SelectField
                                value={marketCategory}
                                onChange={(val) =>
                                  setMarketCategory(val as "all" | SkillMarketCatalogItem["category"])
                                }
                                options={[
                                  { value: "all", label: lang === "zh-CN" ? "全部分类" : "All Categories" },
                                  { value: "engineering", label: lang === "zh-CN" ? "工程" : "Engineering" },
                                  { value: "review", label: lang === "zh-CN" ? "审阅" : "Review" },
                                  { value: "workflow", label: lang === "zh-CN" ? "工作流" : "Workflow" },
                                  { value: "docs", label: lang === "zh-CN" ? "文档" : "Docs" },
                                ]}
                                className="h-[32px] w-full"
                                style={{ background: "var(--bg-card)" }}
                              />
                            </div>
                            <div className="relative min-w-[180px] flex-1">
                              <Search
                                className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2"
                                style={{ color: "var(--text-faint)" }}
                              />
                              <input
                                type="text"
                                data-skill-market-search="true"
                                value={marketSearch}
                                onChange={(e) => setMarketSearch(e.target.value)}
                                placeholder={
                                  lang === "zh-CN"
                                    ? "搜索技能名称、标签..."
                                    : "Search skills or tags..."
                                }
                                className="h-[32px] w-full rounded-[7px] border pr-3 pl-8 text-[12px] outline-none"
                                style={{
                                  background: "var(--bg-card)",
                                  borderColor: "var(--border-strong)",
                                  color: "var(--text-primary)",
                                }}
                              />
                            </div>
                            {activeRepo.includes("/") && onFetchOnlineSkills && (
                              <button
                                type="button"
                                disabled={onlineSkillsLoading}
                                onClick={() => void fetchOnlineSkillRepo(activeRepo, true)}
                                className="calm-ctl inline-flex h-[32px] cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 text-[12px] font-medium disabled:opacity-50"
                                style={{
                                  background: "var(--bg-card)",
                                  borderColor: "var(--border-strong)",
                                  color: "var(--text-primary)",
                                }}
                              >
                                <RefreshCw className={`h-3.5 w-3.5 ${onlineSkillsLoading ? "animate-spin" : ""}`} />
                                <span>{lang === "zh-CN" ? "拉取最新" : "Refresh"}</span>
                              </button>
                            )}
                          </div>

                          {marketRepo === "custom" && (
                            <div className="flex items-center gap-2">
                              <input
                                type="text"
                                value={customSkillRepo}
                                onChange={(e) => setCustomSkillRepo(e.target.value)}
                                onKeyDown={(e) => {
                                  if (e.key === "Enter" && customSkillRepo.trim()) {
                                    void fetchOnlineSkillRepo(customSkillRepo.trim(), true);
                                  }
                                }}
                                placeholder="owner/repo (e.g. anthropics/skills or https://github.com/owner/repo)"
                                className="font-code h-[32px] min-w-0 flex-1 rounded-[7px] border px-2.5 text-[12px] outline-none"
                                style={{
                                  background: "var(--bg-card)",
                                  borderColor: "var(--border-strong)",
                                  color: "var(--text-primary)",
                                }}
                              />
                              <button
                                type="button"
                                disabled={onlineSkillsLoading || !customSkillRepo.trim()}
                                onClick={() => void fetchOnlineSkillRepo(customSkillRepo.trim(), true)}
                                className="cursor-pointer rounded-[7px] px-3 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                                style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                              >
                                {lang === "zh-CN" ? "在线拉取" : "Fetch Repo"}
                              </button>
                            </div>
                          )}

                          {onlineSkillsError && (
                            <div
                              className="rounded-[8px] border px-3 py-2 text-[11.5px]"
                              style={{
                                background: "var(--status-err-bg)",
                                borderColor: "var(--status-err)",
                                color: "var(--status-err)",
                              }}
                            >
                              {onlineSkillsError}
                            </div>
                          )}

                          {onlineSkillsLoading && (
                            <div className="py-4 text-center text-[12px]" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN"
                                ? `正在从 GitHub 拉取 ${activeRepo} 全部 SKILL.md 列表...`
                                : `Fetching full SKILL.md index from GitHub (${activeRepo})...`}
                            </div>
                          )}

                          {!onlineSkillsLoading && (
                            <div className="flex items-center justify-between text-[11px]" style={{ color: "var(--text-faint)" }}>
                              <span>
                                {lang === "zh-CN"
                                  ? `共 ${filteredSkills.length} 项技能${activeRepo.includes("/") ? ` · 来自 ${activeRepo}` : ""}`
                                  : `${filteredSkills.length} skill(s) available${activeRepo.includes("/") ? ` · ${activeRepo}` : ""}`}
                              </span>
                            </div>
                          )}

                          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                            {filteredSkills.map((sk) => {
                              const expectedId = `local-skill-${sk.slug}`;
                              const installedItem = prefs.connections.find(
                                (c) =>
                                  c.kind === "skill" &&
                                  (c.id === expectedId ||
                                    c.name.toLowerCase() === sk.name.toLowerCase() ||
                                    c.name.toLowerCase() === sk.slug.toLowerCase()),
                              );
                              const isInstalled = Boolean(installedItem);
                              const isBusy = marketBusySlug === sk.slug;

                              const handleInstall = async () => {
                                setMarketBusySlug(sk.slug);
                                try {
                                  let fullContent = sk.content;
                                  if (!fullContent && sk.rawUrl && onFetchSkillContent) {
                                    fullContent = await onFetchSkillContent(sk.rawUrl);
                                  }
                                  let created: ConnectionItem | null = null;
                                  if (onInstallMarketSkill) {
                                    created = await onInstallMarketSkill({
                                      slug: sk.slug,
                                      name: sk.name,
                                      description: sk.description,
                                      source: `DataLocal\\cache\\skill\\${sk.slug}`,
                                      registry: sk.registry,
                                      official: sk.official,
                                      content: fullContent || sk.description,
                                    });
                                  }
                                  const nextItem: ConnectionItem = created ?? {
                                    id: expectedId,
                                    kind: "skill",
                                    name: sk.name,
                                    source: `DataLocal\\cache\\skill\\${sk.slug}`,
                                    description: sk.description,
                                    enabled: true,
                                    official: sk.official,
                                  };
                                  if (!prefs.connections.some((c) => c.id === nextItem.id)) {
                                    onChangePrefs({ connections: [...prefs.connections, nextItem] });
                                  }
                                  notify(
                                    lang === "zh-CN"
                                      ? `已安装技能「${sk.zhName}」到 Skills`
                                      : `Installed skill "${sk.name}" into Skills`,
                                  );
                                } catch (err) {
                                  notify(String(err instanceof Error ? err.message : err), "error");
                                } finally {
                                  setMarketBusySlug("");
                                }
                              };

                              const handleUninstall = async () => {
                                setMarketBusySlug(sk.slug);
                                try {
                                  if (onUninstallMarketSkill) {
                                    await onUninstallMarketSkill(sk.slug);
                                  }
                                  onChangePrefs({
                                    connections: prefs.connections.filter(
                                      (c) =>
                                        !(
                                          c.kind === "skill" &&
                                          (c.id === expectedId ||
                                            c.name.toLowerCase() === sk.name.toLowerCase())
                                        ),
                                    ),
                                  });
                                  notify(
                                    lang === "zh-CN"
                                      ? `已卸载技能「${sk.zhName}」`
                                      : `Uninstalled skill "${sk.name}"`,
                                  );
                                } catch (err) {
                                  notify(String(err instanceof Error ? err.message : err), "error");
                                } finally {
                                  setMarketBusySlug("");
                                }
                              };

                              return (
                                <div
                                  key={`${sk.registry}:${sk.slug}`}
                                  data-market-skill={sk.slug}
                                  data-installed={isInstalled ? "true" : "false"}
                                  className="flex flex-col justify-between gap-2.5 rounded-[10px] border p-3.5"
                                  style={{
                                    background: "var(--bg-card)",
                                    borderColor: isInstalled ? "var(--border-active)" : "var(--border)",
                                    boxShadow: "var(--shadow-card)",
                                  }}
                                >
                                  <div className="space-y-1.5">
                                    <div className="flex items-start justify-between gap-2">
                                      <div className="min-w-0">
                                        <div className="flex items-center gap-1.5">
                                          <div
                                            className="truncate text-[13px] font-semibold"
                                            style={{ color: "var(--text-primary)" }}
                                          >
                                            {lang === "zh-CN" ? sk.zhName : sk.name}
                                          </div>
                                          <span
                                            className="font-code shrink-0 rounded-full px-1.5 py-0.5 text-[9.5px] font-semibold"
                                            style={{
                                              background: sk.official ? "var(--accent-tint)" : "var(--bg-card-soft)",
                                              color: sk.official ? "var(--accent-ink)" : "var(--text-faint)",
                                            }}
                                          >
                                            {sk.official
                                              ? lang === "zh-CN"
                                                ? "官方"
                                                : "Official"
                                              : lang === "zh-CN"
                                                ? "社区"
                                                : "Community"}
                                          </span>
                                        </div>
                                        <div
                                          className="font-code truncate text-[10.5px]"
                                          style={{ color: "var(--text-faint)" }}
                                        >
                                          {sk.registry} · {sk.slug}
                                        </div>
                                      </div>
                                      <div className="flex shrink-0 items-center gap-1">
                                        {isInstalled ? (
                                          <>
                                            <span
                                              className="inline-flex items-center gap-1 rounded-[6px] border px-2 py-1 text-[11px] font-semibold select-none"
                                              style={{
                                                background: "var(--status-ok-bg)",
                                                borderColor: "rgba(16, 163, 127, 0.30)",
                                                color: "var(--status-ok)",
                                              }}
                                            >
                                              <Check className="h-3 w-3" />
                                              <span>{lang === "zh-CN" ? "已安装" : "Installed"}</span>
                                            </span>
                                            <button
                                              type="button"
                                              disabled={isBusy}
                                              title={lang === "zh-CN" ? "卸载技能" : "Uninstall skill"}
                                              data-market-uninstall={sk.slug}
                                              onClick={() => void handleUninstall()}
                                              className="calm-ctl flex h-[26px] w-[26px] cursor-pointer items-center justify-center rounded-[6px] border disabled:opacity-45"
                                              style={{
                                                background: "var(--bg-card-soft)",
                                                borderColor: "var(--border)",
                                                color: "var(--text-secondary)",
                                              }}
                                            >
                                              <Trash2 className="h-3 w-3" />
                                            </button>
                                          </>
                                        ) : (
                                          <button
                                            type="button"
                                            disabled={isBusy}
                                            data-market-install={sk.slug}
                                            onClick={() => void handleInstall()}
                                            className="inline-flex cursor-pointer items-center gap-1 rounded-[6px] px-2.5 py-1 text-[11px] font-semibold transition-opacity hover:opacity-90 disabled:opacity-50"
                                            style={{
                                              background: "var(--accent)",
                                              color: "var(--accent-text)",
                                            }}
                                          >
                                            <Download className="h-3 w-3" />
                                            <span>
                                              {isBusy
                                                ? lang === "zh-CN"
                                                  ? "安装中…"
                                                  : "Installing…"
                                                : lang === "zh-CN"
                                                  ? "一键安装"
                                                  : "Install"}
                                            </span>
                                          </button>
                                        )}
                                      </div>
                                    </div>

                                    <p
                                      className="text-[11.5px] leading-relaxed"
                                      style={{ color: "var(--text-secondary)" }}
                                    >
                                      {lang === "zh-CN" ? sk.zhDescription : sk.description}
                                    </p>
                                  </div>

                                  <div className="flex flex-wrap items-center justify-between gap-1 select-none">
                                    <div className="flex flex-wrap items-center gap-1">
                                      {sk.tags.map((tg) => (
                                        <span
                                          key={tg}
                                          className="font-code rounded px-1.5 py-0.5 text-[10px]"
                                          style={{
                                            background: "var(--bg-card-soft)",
                                            color: "var(--text-faint)",
                                          }}
                                        >
                                          {tg}
                                        </span>
                                      ))}
                                    </div>
                                    {sk.repoUrl && onOpenExternalURL && (
                                      <button
                                        type="button"
                                        onClick={() => onOpenExternalURL(sk.repoUrl!)}
                                        className="inline-flex cursor-pointer items-center gap-0.5 text-[10.5px] hover:underline"
                                        style={{ color: "var(--accent-ink)" }}
                                      >
                                        <span>GitHub</span>
                                        <ExternalLink className="h-2.5 w-2.5" />
                                      </button>
                                    )}
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        </div>
                      );
                    })() : (connTab === "connectors" && connectorView === "store") ||
                      (connTab === "plugin" && pluginView === "store") ||
                      (connTab === "hook" && hookView === "store") ? (() => {
                      const storeCatalog =
                        connTab === "connectors"
                          ? THIRD_PARTY_CONNECTORS_CATALOG
                          : connTab === "plugin"
                            ? PLUGIN_MARKET_CATALOG
                            : HOOK_MARKET_CATALOG;
                      return (
                        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                          {storeCatalog.map((entry) => {
                            const installed = prefs.connections.some((c) => c.id === entry.id);
                            return (
                              <div
                                key={entry.id}
                                className="flex flex-col justify-between gap-2.5 rounded-[10px] border p-3.5"
                                style={{
                                  background: "var(--bg-card)",
                                  borderColor: installed ? "var(--border-active)" : "var(--border)",
                                  boxShadow: "var(--shadow-card)",
                                }}
                              >
                                <div className="space-y-1.5">
                                  <div className="flex items-start justify-between gap-2">
                                    <div className="min-w-0">
                                      <div className="flex items-center gap-1.5">
                                        <span className="truncate text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                          {lang === "zh-CN" ? entry.zhName : entry.name}
                                        </span>
                                        <span
                                          className="font-code shrink-0 rounded-full px-1.5 py-0.5 text-[9.5px] font-semibold"
                                          style={{
                                            background: entry.official ? "var(--accent-tint)" : "var(--bg-card-soft)",
                                            color: entry.official ? "var(--accent-ink)" : "var(--text-faint)",
                                          }}
                                        >
                                          {entry.official
                                            ? lang === "zh-CN"
                                              ? "官方"
                                              : "Official"
                                            : lang === "zh-CN"
                                              ? "第三方"
                                              : "Third-Party"}
                                        </span>
                                      </div>
                                      <div className="font-code truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                                        {entry.source}
                                      </div>
                                    </div>
                                    {installed ? (
                                      <button
                                        type="button"
                                        onClick={() => {
                                          onChangePrefs({
                                            connections: prefs.connections.filter((c) => c.id !== entry.id),
                                          });
                                          notify(
                                            lang === "zh-CN"
                                              ? `已移除「${entry.zhName}」`
                                              : `Removed "${entry.name}"`,
                                          );
                                        }}
                                        className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-[6px] border px-2 py-1 text-[11px] font-medium"
                                        style={{
                                          background: "var(--bg-card-soft)",
                                          borderColor: "var(--border)",
                                          color: "var(--text-secondary)",
                                        }}
                                      >
                                        <Trash2 className="h-3 w-3" />
                                        <span>{lang === "zh-CN" ? "卸载" : "Remove"}</span>
                                      </button>
                                    ) : (
                                      <button
                                        type="button"
                                        onClick={() => {
                                          onChangePrefs({
                                            connections: [
                                              ...prefs.connections,
                                              {
                                                id: entry.id,
                                                kind: entry.kind,
                                                name: lang === "zh-CN" ? entry.zhName : entry.name,
                                                source: entry.source,
                                                description: lang === "zh-CN" ? entry.zhDescription : entry.description,
                                                enabled: true,
                                                official: entry.official,
                                                command: entry.command,
                                              },
                                            ],
                                          });
                                          notify(
                                            lang === "zh-CN"
                                              ? `已安装「${entry.zhName}」`
                                              : `Installed "${entry.name}"`,
                                          );
                                        }}
                                        className="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-[6px] px-2.5 py-1 text-[11px] font-semibold"
                                        style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                                      >
                                        <Download className="h-3 w-3" />
                                        <span>{lang === "zh-CN" ? "安装" : "Install"}</span>
                                      </button>
                                    )}
                                  </div>
                                  <p className="text-[11.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                                    {lang === "zh-CN" ? entry.zhDescription : entry.description}
                                  </p>
                                  {entry.command && (
                                    <div className="font-code truncate rounded px-2 py-1 text-[10px]" style={{ background: "var(--bg-card-soft)", color: "var(--text-faint)" }}>
                                      {entry.command}
                                    </div>
                                  )}
                                </div>
                                <div className="flex flex-wrap gap-1 select-none">
                                  {entry.tags.map((tg) => (
                                    <span
                                      key={tg}
                                      className="font-code rounded px-1.5 py-0.5 text-[10px]"
                                      style={{ background: "var(--bg-card-soft)", color: "var(--text-faint)" }}
                                    >
                                      {tg}
                                    </span>
                                  ))}
                                </div>
                              </div>
                            );
                          })}
                        </div>
                      );
                    })() : (
                    <div className="space-y-2.5">
                      {prefs.connections.filter((c) => c.kind === connTab).length === 0 && (
                        <div
                          className="rounded-[10px] border border-dashed px-4 py-6 text-center text-[12px]"
                          style={{ borderColor: "var(--border-strong)", color: "var(--text-faint)" }}
                        >
                          {connTab === "skill"
                            ? lang === "zh-CN"
                              ? "暂未安装本地 Skill，可切换到「技能商店」下拉选择 GitHub 仓库一键安装。"
                              : "No skills installed yet. Switch to Skill Market above to browse GitHub repos and install."
                            : connTab === "plugin"
                              ? lang === "zh-CN"
                                ? "暂未安装插件包，可切换到上方「插件商店」一键安装，或点击「导入插件」。"
                                : "No plugins installed yet. Switch to Plugin Market above or click Add Plugin."
                              : connTab === "hook"
                                ? lang === "zh-CN"
                                  ? "暂未启用 Hook，可切换到上方「Hook 商店」一键安装，或点击「新建 Hook」。"
                                  : "No hooks active yet. Switch to Hook Market above or click New Hook."
                                : lang === "zh-CN"
                                  ? "当前分类暂无已启用条目，可从商店安装或手动添加。"
                                  : "No items in this category yet. Install from the catalog or add one above."}
                        </div>
                      )}
                      {prefs.connections
                        .filter((c) => c.kind === connTab)
                        .map((item) => {
                          const isOfficial = Boolean(item.official);
                          const canRemove = !isOfficial || item.kind !== "connectors";
                          return (
                            <div
                              key={item.id}
                              data-official={isOfficial ? "true" : "false"}
                              className="relative flex items-center justify-between gap-4 overflow-hidden rounded-[10px] border px-4 py-3"
                              style={{
                                background: isOfficial
                                  ? resolvedTheme === "dark"
                                    ? "linear-gradient(118deg, rgba(108, 142, 232, 0.14) 0%, var(--bg-card) 68%)"
                                    : "linear-gradient(118deg, #EFF6FF 0%, var(--bg-card) 68%)"
                                  : "var(--bg-card)",
                                borderColor: isOfficial ? "var(--border-active)" : "var(--border)",
                                boxShadow: "var(--shadow-card)",
                              }}
                            >
                              {isOfficial && (
                                <div
                                  data-dragon-watermark="true"
                                  aria-hidden="true"
                                  className="pointer-events-none absolute top-1/2 right-[98px] z-0 -translate-y-1/2"
                                  style={{
                                    WebkitMaskImage:
                                      "radial-gradient(ellipse 80% 80% at 50% 50%, black 35%, transparent 92%)",
                                    maskImage:
                                      "radial-gradient(ellipse 80% 80% at 50% 50%, black 35%, transparent 92%)",
                                  }}
                                >
                                  <svg
                                    width="108"
                                    height="108"
                                    viewBox={DRAGON_VIEWBOX}
                                    fill="var(--accent)"
                                    style={{
                                      opacity: resolvedTheme === "dark" ? 0.13 : 0.10,
                                      transform: "scaleX(-1) scale(1.12)",
                                    }}
                                  >
                                    <path d={DRAGON_PATH} />
                                  </svg>
                                </div>
                              )}

                              <div className="relative z-10 min-w-0 flex-1 pr-6">
                                <div className="flex items-center gap-2">
                                  <span className="truncate text-[13px] leading-tight font-semibold" style={{ color: "var(--text-primary)" }}>
                                    {item.name}
                                  </span>
                                  <span
                                    className="font-code inline-flex h-[20px] shrink-0 items-center rounded-full px-2 text-[10px] leading-none font-semibold"
                                    style={{
                                      background: isOfficial ? "var(--accent-tint)" : "var(--bg-card-soft)",
                                      color: isOfficial ? "var(--accent-ink)" : "var(--text-faint)",
                                    }}
                                  >
                                    {isOfficial
                                      ? lang === "zh-CN"
                                        ? "官方内置"
                                        : "Official"
                                      : item.kind === "connectors"
                                        ? lang === "zh-CN"
                                          ? "第三方"
                                          : "Third-Party"
                                        : lang === "zh-CN"
                                          ? "社区"
                                          : "Community"}
                                  </span>
                                </div>
                                <div className="mt-0.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                                  {item.description}
                                </div>
                                <div className="font-code mt-1 truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                                  {item.source}
                                </div>
                              </div>

                              <div className="relative z-10 flex shrink-0 items-center gap-2">
                                {canRemove && (
                                  <button
                                    type="button"
                                    title={lang === "zh-CN" ? "移除" : "Remove"}
                                    onClick={async () => {
                                      if (
                                        item.kind === "skill" &&
                                        item.id.startsWith("local-skill-") &&
                                        item.source.includes("DataLocal\\cache\\skill") &&
                                        onUninstallMarketSkill
                                      ) {
                                        const slug = item.source.split(/[\\/]/).pop() || item.id.replace(/^local-skill-/, "");
                                        await onUninstallMarketSkill(slug).catch(() => {});
                                      }
                                      onChangePrefs({
                                        connections: prefs.connections.filter((c) => c.id !== item.id),
                                      });
                                    }}
                                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                                    style={{ color: "var(--text-faint)" }}
                                  >
                                    <Trash2 className="h-3.5 w-3.5" />
                                  </button>
                                )}
                                <ToggleSwitch
                                  checked={item.enabled}
                                  onChange={(enabled) =>
                                    onChangePrefs({
                                      connections: prefs.connections.map((c) =>
                                        c.id === item.id ? { ...c, enabled } : c,
                                      ),
                                    })
                                  }
                                  ariaLabel={`Toggle ${item.name}`}
                                />
                              </div>
                            </div>
                          );
                        })}
                    </div>
                    )}
                  </div>
                )}

                {/* 10. STORAGE (#28 crisp 1px wedge gap) */}
                {page === "storage" && (
                  <div>
                    <div
                      className="mb-4 flex items-center gap-6 rounded-[11px] border p-4 select-none"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                      onMouseLeave={() => setHoveredStorageKey(null)}
                    >
                      <svg
                        width="124"
                        height="124"
                        viewBox="0 0 128 128"
                        className="shrink-0 overflow-visible"
                        role="img"
                        aria-label={lang === "zh-CN" ? "存储空间占用分布饼图" : "Storage distribution pie chart"}
                      >
                        {(() => {
                          const activeWedges = storageWedges.filter((w) => w.val > 0);
                          if (activeWedges.length === 0) {
                            return (
                              <circle
                                cx="64"
                                cy="64"
                                r="52"
                                fill="var(--bg-hover)"
                                stroke="var(--border)"
                                strokeWidth="1"
                              />
                            );
                          }
                          if (activeWedges.length === 1) {
                            const only = activeWedges[0];
                            const isHovered = hoveredStorageKey === only.key;
                            return (
                              <circle
                                data-storage-pie-circle="true"
                                cx="64"
                                cy="64"
                                r="52"
                                fill={only.color}
                                onMouseEnter={() => setHoveredStorageKey(only.key)}
                                onMouseLeave={() => setHoveredStorageKey(null)}
                                style={{
                                  cursor: "pointer",
                                  transformOrigin: "64px 64px",
                                  transform: isHovered ? "scale(1.06)" : "scale(1)",
                                  transition: "transform 190ms cubic-bezier(0.22, 1, 0.36, 1)",
                                }}
                              />
                            );
                          }
                          return activeWedges.map((w) => {
                            const isHovered = hoveredStorageKey === w.key;
                            const dimmed = hoveredStorageKey !== null && !isHovered;
                            const dx = isHovered ? Math.cos(w.midAngle) * 3.8 : 0;
                            const dy = isHovered ? Math.sin(w.midAngle) * 3.8 : 0;
                            return (
                              <path
                                key={w.key}
                                d={w.path}
                                fill={w.color}
                                stroke="var(--bg-card)"
                                strokeWidth="1"
                                strokeLinejoin="round"
                                onMouseEnter={() => setHoveredStorageKey(w.key)}
                                onMouseLeave={() => setHoveredStorageKey(null)}
                                style={{
                                  cursor: "pointer",
                                  transformOrigin: "64px 64px",
                                  transform: isHovered
                                    ? `translate(${dx.toFixed(2)}px, ${dy.toFixed(2)}px) scale(1.065)`
                                    : "translate(0px, 0px) scale(1)",
                                  opacity: dimmed ? 0.62 : 1,
                                  transition:
                                    "transform 190ms cubic-bezier(0.22, 1, 0.36, 1), opacity 160ms ease-out",
                                }}
                              />
                            );
                          });
                        })()}
                      </svg>

                      <div className="min-w-0 flex-1 space-y-1 text-[12px]">
                        <div className="mb-1.5 flex items-center justify-between border-b pb-1.5" style={{ borderColor: "var(--border)" }}>
                          <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN" ? "已统计本地占用" : "Measured Local Storage"}
                          </span>
                          <span
                            data-storage-total="true"
                            className="font-code font-semibold"
                            style={{ color: "var(--accent-ink)" }}
                          >
                            {formatMax2(totalUsedMiB)} MiB / {formatMax2(prefs.storageMaxGiB)} GiB (
                            {formatStoragePct(
                              prefs.storageMaxGiB > 0
                                ? (totalUsedMiB / (prefs.storageMaxGiB * 1024)) * 100
                                : 0,
                              totalUsedMiB,
                            )}
                            )
                          </span>
                        </div>
                        {(
                          [
                            ["history", lang === "zh-CN" ? "完整历史分片" : "Full History"],
                            ["dump", lang === "zh-CN" ? "转储与附件" : "Dumps & Blobs"],
                            ["cache", lang === "zh-CN" ? "本地缓存" : "Cache"],
                            ["index", lang === "zh-CN" ? "可重建索引" : "Rebuildable Index"],
                          ] as const
                        ).map(([k, label]) => {
                          const isHovered = hoveredStorageKey === k;
                          const usedMiB = prefs.storageUsedMiB[k];
                          const quotaGiB = (prefs.storageMaxGiB * prefs.storageShares[k]) / 100;
                          const quotaMiB = quotaGiB * 1024;
                          const quotaPct = quotaMiB > 0 ? (usedMiB / quotaMiB) * 100 : 0;
                          return (
                            <div
                              key={k}
                              data-storage-row={k}
                              onMouseEnter={() => setHoveredStorageKey(k)}
                              onMouseLeave={() => setHoveredStorageKey(null)}
                              className="flex cursor-pointer items-center justify-between gap-2 rounded-[6px] px-1.5 py-1 transition-colors"
                              style={{ background: isHovered ? "var(--bg-hover)" : "transparent" }}
                            >
                              <span className="flex items-center gap-2">
                                <span className="h-2.5 w-2.5 rounded-[3px]" style={{ background: STORAGE_COLORS[k] }} />
                                <span style={{ color: isHovered ? "var(--text-primary)" : "var(--text-body)" }}>
                                  {label}
                                </span>
                              </span>
                              <span className="font-code text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                                {formatMax2(usedMiB)} MiB / {formatMax2(quotaGiB)} GiB (
                                {formatStoragePct(quotaPct, usedMiB)})
                              </span>
                            </div>
                          );
                        })}
                      </div>
                    </div>

                    <SettingRow
                      label={lang === "zh-CN" ? "全局存储上限 (GiB)" : "Global Storage Cap (GiB)"}
                      hint={lang === "zh-CN" ? "DataLocal 托管数据总量上限。" : "Hard cap for managed DataLocal shards and caches."}
                    >
                      <Stepper
                        value={prefs.storageMaxGiB}
                        min={1}
                        max={128}
                        suffix=" GiB"
                        onChange={(storageMaxGiB) => onChangePrefs({ storageMaxGiB })}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "分类配额占比（合计须 100%）" : "Category Quota Split (must total 100%)"}
                      hint={
                        storageSum === 100
                          ? lang === "zh-CN"
                            ? "当前合计 100%，配额有效。"
                            : "Current total: 100% (valid)."
                          : lang === "zh-CN"
                            ? `当前合计 ${storageSum}%，请调整至 100%。`
                            : `Current total: ${storageSum}% — adjust to 100%.`
                      }
                    >
                      <div className="grid grid-cols-2 gap-2 text-[11.5px]">
                        {(["history", "dump", "cache", "index"] as const).map((k) => (
                          <label key={k} className="flex items-center justify-between gap-2">
                            <span className="capitalize" style={{ color: "var(--text-secondary)" }}>{k}</span>
                            <input
                              type="number"
                              min={0}
                              max={100}
                              value={prefs.storageShares[k]}
                              onChange={(e) =>
                                onChangePrefs({
                                  storageShares: {
                                    ...prefs.storageShares,
                                    [k]: Math.max(0, Math.min(100, Number(e.target.value) || 0)),
                                  },
                                })
                              }
                              className="font-code w-16 rounded-[6px] border px-2 py-1 text-right"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: storageSum === 100 ? "var(--border-strong)" : "var(--status-err)",
                                color: "var(--text-primary)",
                              }}
                            />
                          </label>
                        ))}
                      </div>
                    </SettingRow>

                    <SettingRow label={lang === "zh-CN" ? "容量预警阈值" : "Storage Alert Threshold"}>
                      <Stepper
                        value={prefs.storageAlertAt}
                        min={50}
                        max={100}
                        step={5}
                        suffix="%"
                        onChange={(storageAlertAt) => onChangePrefs({ storageAlertAt })}
                      />
                    </SettingRow>

                    <SettingRow label={lang === "zh-CN" ? "达到上限时策略" : "When Storage Cap Is Reached"}>
                      <SegControl
                        value={prefs.storageFullPolicy}
                        onChange={(storageFullPolicy) => onChangePrefs({ storageFullPolicy })}
                        options={[
                          { id: "stop", label: lang === "zh-CN" ? "提醒并暂停写入" : "Warn & Stop" },
                          { id: "autoclean", label: lang === "zh-CN" ? "自动清理缓存/索引" : "Auto-Clean Cache" },
                        ]}
                      />
                    </SettingRow>
                  </div>
                )}

                {/* 11. SHORTCUTS (Separate Tab Directly Above About — Customizable!) (#29) */}
                {page === "shortcuts" && (
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                        {lang === "zh-CN"
                          ? "点击任意快捷键按钮后按下新的组合键即可自定义（按 Esc 取消录制）。"
                          : "Click any key binding and press a new key combination to customize (Esc to cancel)."}
                      </p>
                      <button
                        type="button"
                        onClick={() => {
                          onChangePrefs({
                            shortcuts: prefs.shortcuts.map((sc) => ({ ...sc, keys: sc.defaultKeys })),
                          });
                          notify(lang === "zh-CN" ? "快捷键已恢复默认" : "Shortcuts reset to defaults");
                        }}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        <RotateCcw className="h-3.5 w-3.5" />
                        <span>{lang === "zh-CN" ? "全部恢复默认" : "Reset All"}</span>
                      </button>
                    </div>

                    <div className="divide-y rounded-[10px] border" style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}>
                      {prefs.shortcuts.map((sc) => {
                        const recording = capturingShortcutId === sc.id;
                        const modified = sc.keys !== sc.defaultKeys;
                        return (
                          <div
                            key={sc.id}
                            className="flex items-center justify-between gap-3 px-4 py-2.5"
                            style={{ borderColor: "var(--border)" }}
                          >
                            <span className="text-[12.5px] font-medium" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? sc.zhLabel : sc.label}
                            </span>

                            <div className="flex shrink-0 items-center gap-2">
                              {modified && (
                                <button
                                  type="button"
                                  title="Reset shortcut"
                                  onClick={() =>
                                    onChangePrefs({
                                      shortcuts: prefs.shortcuts.map((item) =>
                                        item.id === sc.id ? { ...item, keys: item.defaultKeys } : item,
                                      ),
                                    })
                                  }
                                  className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
                                  style={{ color: "var(--text-faint)" }}
                                >
                                  <RotateCcw className="h-3 w-3" />
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() => setCapturingShortcutId(recording ? null : sc.id)}
                                className="font-code min-w-[116px] cursor-pointer rounded-[6px] border px-2.5 py-1 text-center text-[11.5px] font-semibold transition-colors"
                                style={{
                                  background: recording ? "var(--accent)" : "var(--bg-card-soft)",
                                  borderColor: recording ? "var(--accent)" : "var(--border-strong)",
                                  color: recording ? "var(--accent-text)" : "var(--text-primary)",
                                }}
                              >
                                {recording
                                  ? lang === "zh-CN"
                                    ? "按下快捷键..."
                                    : "Press keys..."
                                  : sc.keys}
                              </button>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )}

                {/* 12. ABOUT */}
                {page === "about" && (
                  <div
                    className="flex items-start gap-5 rounded-[12px] border p-5"
                    style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                  >
                    <img
                      src="./icon/app_icon.png"
                      alt="WittyWorkGo"
                      className="h-16 w-16 shrink-0 rounded-[12px] border object-cover"
                      style={{ borderColor: "var(--border-strong)" }}
                    />
                    <div className="min-w-0 flex-1 space-y-2.5">
                      <div>
                        <div className="brand-wordmark text-[18px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          WittyWorkGo
                        </div>
                        <div className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                          {lang === "zh-CN"
                            ? "AI-Native 轻量桌面协审工作台（AI + Review ADE · Open AAF）"
                            : "AI-Native Agentic Development Environment (AI + Review ADE · Open AAF)"}
                        </div>
                      </div>

                      {/* #28 Strict 1-item-per-row vertical About list */}
                      <dl className="font-code flex flex-col divide-y pt-1 text-[12px]" style={{ borderColor: "var(--border)" }}>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "版本 (Version)" : "Version"}</dt>
                          <dd data-about-version="true" className="font-medium" style={{ color: "var(--text-primary)" }}>
                            {appVersion || "0.1.0-alpha"}
                          </dd>
                        </div>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>
                            {lang === "zh-CN" ? "在线更新 (Updates)" : "Software Update"}
                          </dt>
                          <dd className="flex items-center gap-2.5">
                            {updateStatus?.available ? (
                              <span
                                className="rounded-full px-2 py-0.5 text-[10.5px] font-semibold"
                                style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                              >
                                {lang === "zh-CN"
                                  ? `可用新版本 v${updateStatus.latestVersion}`
                                  : `v${updateStatus.latestVersion} available`}
                              </span>
                            ) : updateStatus?.checkedAt ? (
                              <span className="text-[11px]" style={{ color: "var(--status-ok)" }}>
                                {lang === "zh-CN" ? "已是最新版本" : "Up to date"}
                              </span>
                            ) : null}
                            <button
                              type="button"
                              data-about-update-btn="true"
                              disabled={checkingUpdate}
                              onClick={async () => {
                                if (updateStatus?.available && updateStatus.releaseUrl) {
                                  if (onOpenExternalURL) {
                                    onOpenExternalURL(updateStatus.releaseUrl);
                                  } else {
                                    window.open(updateStatus.releaseUrl, "_blank", "noopener,noreferrer");
                                  }
                                  return;
                                }
                                setCheckingUpdate(true);
                                try {
                                  const res = await onCheckForUpdates?.();
                                  if (res?.available) {
                                    notify(
                                      lang === "zh-CN"
                                        ? `发现新版本 v${res.latestVersion}`
                                        : `Update v${res.latestVersion} available`,
                                    );
                                  } else {
                                    notify(
                                      lang === "zh-CN"
                                        ? `当前已是最新版本 (${res?.currentVersion || appVersion || "0.1.0-alpha"})`
                                        : `Up to date (${res?.currentVersion || appVersion || "0.1.0-alpha"})`,
                                    );
                                  }
                                } catch (err) {
                                  notify(String(err instanceof Error ? err.message : err), "error");
                                } finally {
                                  window.setTimeout(() => setCheckingUpdate(false), 300);
                                }
                              }}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 font-sans text-[11.5px] font-medium disabled:opacity-60"
                              style={{
                                background: updateStatus?.available ? "var(--accent)" : "var(--bg-card-soft)",
                                borderColor: updateStatus?.available ? "var(--accent)" : "var(--border-strong)",
                                color: updateStatus?.available ? "var(--accent-text)" : "var(--text-primary)",
                              }}
                            >
                              {checkingUpdate ? (
                                <RefreshCw className="h-3.5 w-3.5 animate-spin" />
                              ) : (
                                <ArrowUpCircle className="h-3.5 w-3.5" />
                              )}
                              <span>
                                {updateStatus?.available
                                  ? lang === "zh-CN"
                                    ? "立即更新"
                                    : "Update Now"
                                  : lang === "zh-CN"
                                    ? "检查更新"
                                    : "Check for Updates"}
                              </span>
                            </button>
                          </dd>
                        </div>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "联系方式 (Contact)" : "Contact"}</dt>
                          <dd className="flex items-center gap-2">
                            <a
                              href="mailto:ryuji@wittyloong.com"
                              className="inline-flex items-center gap-1 hover:underline"
                              style={{ color: "var(--accent-ink)" }}
                            >
                              <Mail className="h-3.5 w-3.5" />
                              <span>ryuji@wittyloong.com</span>
                            </a>
                          </dd>
                        </div>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>GitHub</dt>
                          <dd className="flex flex-wrap items-center justify-end gap-3">
                            <a
                              href="https://github.com/WittyRyuji/WittyWorkGo"
                              target="_blank"
                              rel="noreferrer"
                              onClick={(e) => {
                                if (onOpenExternalURL) {
                                  e.preventDefault();
                                  onOpenExternalURL("https://github.com/WittyRyuji/WittyWorkGo");
                                }
                              }}
                              className="inline-flex items-center gap-1 hover:underline"
                              style={{ color: "var(--accent-ink)" }}
                            >
                              <span>WittyRyuji/WittyWorkGo</span>
                              <ExternalLink className="h-3 w-3" />
                            </a>
                            <a
                              href="https://github.com/WittyRyuji/WittyWorkGo/issues"
                              target="_blank"
                              rel="noreferrer"
                              onClick={(e) => {
                                if (onOpenExternalURL) {
                                  e.preventDefault();
                                  onOpenExternalURL("https://github.com/WittyRyuji/WittyWorkGo/issues");
                                }
                              }}
                              className="inline-flex items-center gap-1 hover:underline"
                              style={{ color: "var(--text-secondary)" }}
                            >
                              <span>{lang === "zh-CN" ? "Issues" : "Issues"}</span>
                              <ExternalLink className="h-3 w-3" />
                            </a>
                          </dd>
                        </div>
                        {/* #29 Clickable DataLocal & Logs hyperlink */}
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "本地数据与日志目录 (DataLocal & Logs)" : "DataLocal & Logs"}</dt>
                          <dd>
                            <a
                              href="file:///C:/Users/Ryuji/AppData/Roaming/WittyWorkGo/data/"
                              data-about-datalocal="true"
                              onClick={(e) => {
                                e.preventDefault();
                                const targetDir = dataLocalDir || "%APPDATA%\\WittyWorkGo\\data\\";
                                if (onRevealPath) {
                                  onRevealPath("datalocal");
                                }
                                navigator.clipboard?.writeText(targetDir).catch(() => {});
                                notify(
                                  lang === "zh-CN"
                                    ? `正在打开本地数据目录：${targetDir}`
                                    : `Opening DataLocal directory: ${targetDir}`,
                                );
                              }}
                              className="inline-flex items-center gap-1.5 underline decoration-dotted underline-offset-4 hover:decoration-solid"
                              style={{ color: "var(--accent-ink)" }}
                            >
                              <FolderOpen className="h-3.5 w-3.5" />
                              <span>{dataLocalDir || "%APPDATA%\\WittyWorkGo\\data\\"}</span>
                              <ExternalLink className="h-3 w-3" />
                            </a>
                          </dd>
                        </div>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>
                            {lang === "zh-CN" ? "版权与开源许可" : "Copyright & License"}
                          </dt>
                          <dd style={{ color: "var(--text-secondary)" }}>
                            © 2026 WittyLoong · Ryuji (Apache-2.0)
                          </dd>
                        </div>
                      </dl>
                    </div>
                  </div>
                )}
              </div>
            </div>
          </motion.div>
        </div>
      )}
    </AnimatePresence>

    {/* #9 Dedicated Spacious Memory Note Edit Modal Popup (aligned SelectField dropdowns) */}
    {editingNoteId &&
      editNoteDraft &&
      createPortal(
        <div
          className="fixed inset-0 z-[130] flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs select-none"
          onClick={() => {
            setEditingNoteId(null);
            setEditNoteDraft(null);
          }}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg space-y-4 rounded-[13px] border p-5"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(20px)",
            }}
          >
            <div className="flex items-center justify-between border-b pb-3" style={{ borderColor: "var(--border)" }}>
              <div className="flex items-center gap-2">
                <Brain className="h-4 w-4" style={{ color: "var(--accent)" }} />
                <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {lang === "zh-CN" ? "编辑共享记忆条目" : "Edit Shared Memory Note"}
                </h3>
              </div>
              <button
                type="button"
                onClick={() => {
                  setEditingNoteId(null);
                  setEditNoteDraft(null);
                }}
                className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                style={{ color: "var(--text-secondary)" }}
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="space-y-3 text-[12px]">
              <div>
                <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                  {lang === "zh-CN" ? "记忆标题" : "Title"}
                </label>
                <input
                  autoFocus
                  type="text"
                  value={editNoteDraft.title}
                  onChange={(e) =>
                    setEditNoteDraft((d) => (d ? { ...d, title: e.target.value } : d))
                  }
                  className="w-full rounded-[7px] border px-3 py-2 text-[12.5px] font-medium outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>

              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "分类 (Kind)" : "Kind"}
                  </label>
                  <SelectField
                    value={editNoteDraft.kind}
                    onChange={(val) =>
                      setEditNoteDraft((d) => (d ? { ...d, kind: val as MemoryNoteItem["kind"] } : d))
                    }
                    options={[
                      { value: "preference", label: lang === "zh-CN" ? "偏好 (preference)" : "preference" },
                      { value: "convention", label: lang === "zh-CN" ? "约定 (convention)" : "convention" },
                      { value: "pitfall", label: lang === "zh-CN" ? "排坑 (pitfall)" : "pitfall" },
                    ]}
                    className="h-[32px] w-full"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "作用域 (Scope)" : "Scope"}
                  </label>
                  <SelectField
                    value={editNoteDraft.scope}
                    onChange={(val) =>
                      setEditNoteDraft((d) => (d ? { ...d, scope: val as MemoryNoteItem["scope"] } : d))
                    }
                    options={[
                      { value: "global", label: lang === "zh-CN" ? "全局 (global)" : "global" },
                      { value: "project", label: lang === "zh-CN" ? "当前项目 (project)" : "project" },
                    ]}
                    className="h-[32px] w-full"
                  />
                </div>
              </div>

              <div>
                <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                  {lang === "zh-CN" ? "记忆正文内容" : "Content"}
                </label>
                <textarea
                  rows={5}
                  value={editNoteDraft.content}
                  onChange={(e) =>
                    setEditNoteDraft((d) => (d ? { ...d, content: e.target.value } : d))
                  }
                  className="w-full rounded-[7px] border px-3 py-2 text-[12.5px] leading-relaxed outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-body)",
                  }}
                />
              </div>
            </div>

            <div className="flex items-center justify-end gap-2 border-t pt-3" style={{ borderColor: "var(--border)" }}>
              <button
                type="button"
                onClick={() => {
                  setEditingNoteId(null);
                  setEditNoteDraft(null);
                }}
                className="calm-ctl cursor-pointer rounded-[7px] border px-3.5 py-1.5 text-[12px]"
                style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
              >
                {lang === "zh-CN" ? "取消" : "Cancel"}
              </button>
              <button
                type="button"
                onClick={() => {
                  onChangePrefs({
                    memoryNotes: prefs.memoryNotes.map((n) =>
                      n.id === editingNoteId
                        ? {
                            ...n,
                            title: editNoteDraft.title.trim() || n.title,
                            kind: editNoteDraft.kind,
                            scope: editNoteDraft.scope,
                            content: editNoteDraft.content.trim() || n.content,
                          }
                        : n,
                    ),
                  });
                  setEditingNoteId(null);
                  setEditNoteDraft(null);
                  notify(lang === "zh-CN" ? "记忆条目已保存" : "Memory note saved");
                }}
                className="cursor-pointer rounded-[7px] px-4 py-1.5 text-[12px] font-semibold"
                style={{ background: "var(--accent)", color: "var(--accent-text)" }}
              >
                {lang === "zh-CN" ? "保存修改" : "Save Note"}
              </button>
            </div>
          </div>
        </div>,
        document.body,
      )}

    {/* Fusion Custom Identity & Group Editor Modal (Pre-defined Phase 7 core/fusion Contract) */}
    {identityModal &&
      createPortal(
        <div
          data-fusion-identity-modal="true"
          className="fixed inset-0 z-[135] flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs select-none"
          onClick={() => setIdentityModal(null)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-[540px] space-y-4 rounded-[13px] border p-5"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(20px)",
            }}
          >
            <div className="flex items-center justify-between border-b pb-3" style={{ borderColor: "var(--border)" }}>
              <div className="flex items-center gap-2">
                <Sparkles className="h-4 w-4" style={{ color: "var(--accent)" }} />
                <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {identityModal.isNew
                    ? lang === "zh-CN"
                      ? "新增专家身份"
                      : "New Agent Identity"
                    : lang === "zh-CN"
                      ? `编辑专家身份 · ${identityModal.label}`
                      : `Edit Identity · ${identityModal.label}`}
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setIdentityModal(null)}
                className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                style={{ color: "var(--text-secondary)" }}
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="space-y-3 text-[12px]">
              {/* Row 1: Identity Name + Group Selector */}
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "身份名称 (Identity Name)" : "Identity Name"}
                  </label>
                  <input
                    autoFocus={identityModal.isNew}
                    disabled={identityModal.builtin}
                    type="text"
                    data-identity-name-input="true"
                    value={identityModal.label}
                    onChange={(e) =>
                      setIdentityModal((m) => (m ? { ...m, label: e.target.value } : m))
                    }
                    placeholder="e.g. SecurityAuditor"
                    className="h-[32px] w-full rounded-[7px] border px-2.5 text-[12.5px] font-medium outline-none disabled:opacity-60"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "所属分组 (Team Group)" : "Team Group"}
                  </label>
                  <SelectField
                    value={identityModal.creatingGroup ? "__new__" : identityModal.groupId}
                    onChange={(val) => {
                      if (val === "__new__") {
                        setIdentityModal((m) => (m ? { ...m, creatingGroup: true } : m));
                      } else {
                        setIdentityModal((m) =>
                          m ? { ...m, creatingGroup: false, groupId: val } : m,
                        );
                      }
                    }}
                    options={[
                      ...prefs.fusionGroups.map((g) => ({ value: g.groupId, label: g.name })),
                      {
                        value: "__new__",
                        label: lang === "zh-CN" ? "+ 新建自定义分组..." : "+ Create new group...",
                      },
                    ]}
                    className="h-[32px] w-full"
                  />
                </div>
              </div>

              {/* Optional Inline New Group Creation */}
              {identityModal.creatingGroup && (
                <div
                  className="flex flex-wrap items-center gap-2.5 rounded-[8px] border p-2.5"
                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                >
                  <input
                    autoFocus
                    type="text"
                    data-identity-new-group-input="true"
                    value={identityModal.inlineGroupName}
                    onChange={(e) =>
                      setIdentityModal((m) => (m ? { ...m, inlineGroupName: e.target.value } : m))
                    }
                    placeholder={lang === "zh-CN" ? "新分组名，如 Security / Designers" : "New group name, e.g. Security"}
                    className="h-[30px] min-w-[180px] flex-1 rounded-[6px] border px-2.5 text-[12px] outline-none"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  />
                  <div className="flex items-center gap-1.5">
                    {FUSION_GROUP_ACCENTS.map((c) => {
                      const picked = identityModal.inlineGroupAccent === c.hex;
                      return (
                        <button
                          key={c.hex}
                          type="button"
                          title={c.name}
                          onClick={() =>
                            setIdentityModal((m) => (m ? { ...m, inlineGroupAccent: c.hex } : m))
                          }
                          className="h-4 w-4 cursor-pointer rounded-full transition-transform"
                          style={{
                            background: c.hex,
                            boxShadow: picked
                              ? `0 0 0 2px var(--bg-card-soft), 0 0 0 3.5px ${c.hex}`
                              : "none",
                            transform: picked ? "scale(1.08)" : "scale(1)",
                          }}
                        />
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Row 2: Short Responsibility */}
              <div>
                <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                  {lang === "zh-CN" ? "职责简述 (Responsibility)" : "Short Responsibility"}
                </label>
                <input
                  type="text"
                  data-identity-desc-input="true"
                  value={identityModal.description}
                  onChange={(e) =>
                    setIdentityModal((m) => (m ? { ...m, description: e.target.value } : m))
                  }
                  placeholder={
                    lang === "zh-CN"
                      ? "例如：审计鉴权边界、SQL 注入与纯 Go 依赖约束"
                      : "e.g. Audit auth boundaries, SQL safety & dependency rules"
                  }
                  className="h-[32px] w-full rounded-[7px] border px-2.5 text-[12px] outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>

              {/* Row 3: Tier / Mode / Model / Effort */}
              <div className="grid grid-cols-[72px_108px_minmax(0,1fr)_88px] gap-2">
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "模型池" : "Tier"}
                  </label>
                  <SelectField
                    value={identityModal.tier}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, tier: val as "L2" | "L3" } : m))
                    }
                    options={[
                      { value: "L2", label: "L2" },
                      { value: "L3", label: "L3" },
                    ]}
                    className="font-code h-[30px] w-full text-[11.5px] font-semibold"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "调度模式" : "Routing"}
                  </label>
                  <SelectField
                    value={identityModal.mode}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, mode: val as "pool" | "pinned" } : m))
                    }
                    options={[
                      { value: "pool", label: lang === "zh-CN" ? "跟随池" : "Auto Pool" },
                      { value: "pinned", label: lang === "zh-CN" ? "指定模型" : "Pin Model" },
                    ]}
                    className="h-[30px] w-full text-[11.5px]"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "锁定模型" : "Pinned Model"}
                  </label>
                  <SelectField
                    disabled={identityModal.mode === "pool"}
                    value={identityModal.pinnedModel}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, pinnedModel: val } : m))
                    }
                    options={fusionModelOptionsWithCurrent(identityModal.pinnedModel)}
                    className="h-[30px] w-full text-[11.5px]"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "推理档位" : "Effort"}
                  </label>
                  <SelectField
                    disabled={identityModal.mode === "pool"}
                    value={normalizeEffortKey(identityModal.effort) || "medium"}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, effort: val } : m))
                    }
                    options={effortOptionsFor(identityModal.mode === "pinned" ? identityModal.pinnedModel : prefs.fusionMain.model)}
                    className="h-[30px] w-full text-[11.5px]"
                  />
                </div>
              </div>

              {/* Row 4: Pre-defined Phase 7 Role System Prompt */}
              <div>
                <div className="mb-1 flex items-center justify-between">
                  <label className="font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "角色指令 (Role System Prompt)" : "Role System Prompt"}
                  </label>
                  <span
                    className="font-code rounded px-1.5 py-0.5 text-[10px]"
                    style={{ background: "var(--bg-card-soft)", color: "var(--text-faint)" }}
                  >
                    core/fusion · Phase 7 Contract
                  </span>
                </div>
                <textarea
                  rows={4}
                  data-identity-prompt-input="true"
                  value={identityModal.systemPrompt}
                  onChange={(e) =>
                    setIdentityModal((m) => (m ? { ...m, systemPrompt: e.target.value } : m))
                  }
                  placeholder={
                    lang === "zh-CN"
                      ? "预定义该 Sub-Agent 派单时的角色约束、审阅标准与输出格式（Phase 7 接 Go core/fusion 后直传执行）。"
                      : "Pre-defined role instructions, verification criteria, and output format passed to this sub-agent in Phase 7 core/fusion."
                  }
                  className="select-text w-full rounded-[7px] border px-3 py-2 text-[12px] leading-relaxed outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-body)",
                  }}
                />
              </div>
            </div>

            <div className="flex items-center justify-between gap-2 border-t pt-3" style={{ borderColor: "var(--border)" }}>
              <div>
                {!identityModal.isNew && !identityModal.builtin && (
                  <button
                    type="button"
                    onClick={() => handleDeleteIdentity(identityModal.roleId)}
                    className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-3 py-1.5 text-[12px]"
                    style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    <span>{lang === "zh-CN" ? "删除身份" : "Delete"}</span>
                  </button>
                )}
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setIdentityModal(null)}
                  className="calm-ctl cursor-pointer rounded-[7px] border px-3.5 py-1.5 text-[12px]"
                  style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
                >
                  {lang === "zh-CN" ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  data-save-fusion-identity="true"
                  disabled={
                    !identityModal.label.trim() ||
                    (identityModal.creatingGroup && !identityModal.inlineGroupName.trim())
                  }
                  onClick={handleSaveIdentityModal}
                  className="cursor-pointer rounded-[7px] px-4 py-1.5 text-[12px] font-semibold disabled:opacity-40"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {identityModal.isNew
                    ? lang === "zh-CN"
                      ? "保存并加入编排"
                      : "Create Identity"
                    : lang === "zh-CN"
                      ? "保存修改"
                      : "Save Changes"}
                </button>
              </div>
            </div>
          </div>
        </div>,
        document.body,
      )}
    </>
  );
}
