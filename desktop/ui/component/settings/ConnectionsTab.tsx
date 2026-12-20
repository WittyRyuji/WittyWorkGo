import { useEffect, useState } from "react";
import { Check, Download, ExternalLink, Plus, RefreshCw, Search, Trash2 } from "lucide-react";
import type { ConnectionItem, LanguageCode, RuntimePreferences } from "../../bridge/types";
import type { OnlineSkillDTO } from "../../bridge/client";
import { McpServerManager } from "../McpServerManager";
import { SelectField } from "../SelectField";
import { DRAGON_PATH, DRAGON_VIEWBOX, type NotifyFn, SegControl, ToggleSwitch } from "./shared";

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

const CURATED_GITHUB_SKILL_REPOS = [
  "anthropics/skills",
  "openai/skills",
  "VoltAgent/awesome-agent-skills",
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

const onlineSkillsCache: Record<string, OnlineSkillDTO[]> = {};

interface ConnectionsTabProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  prefs: RuntimePreferences;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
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
  notify: NotifyFn;
}

export function ConnectionsTab({
  lang,
  resolvedTheme,
  prefs,
  onChangePrefs,
  onOpenExternalURL,
  onDiscoverLocalExtensions,
  onInstallMarketSkill,
  onUninstallMarketSkill,
  onFetchOnlineSkills,
  onFetchSkillContent,
  notify,
}: ConnectionsTabProps) {
  const [connTab, setConnTab] = useState<ConnectionItem["kind"]>("connectors");
  const [marketSearch, setMarketSearch] = useState("");
  const [marketCategory, setMarketCategory] = useState<"all" | SkillMarketCatalogItem["category"]>("all");
  const [marketRepo, setMarketRepo] = useState<string>("all");
  const [customSkillRepo, setCustomSkillRepo] = useState("");
  const [onlineSkillsByRepo, setOnlineSkillsByRepo] = useState<Record<string, OnlineSkillDTO[]>>(() => ({
    ...onlineSkillsCache,
  }));
  const [onlineSkillsLoading, setOnlineSkillsLoading] = useState(false);
  const [onlineSkillsError, setOnlineSkillsError] = useState("");
  const [marketBusySlug, setMarketBusySlug] = useState<string>("");
  const [connectorView, setConnectorView] = useState<"installed" | "store">("installed");
  const [skillView, setSkillView] = useState<"installed" | "store">("installed");
  const [pluginView, setPluginView] = useState<"installed" | "store">("installed");
  const [hookView, setHookView] = useState<"installed" | "store">("installed");
  const [addingCustomPlugin, setAddingCustomPlugin] = useState(false);
  const [customPluginName, setCustomPluginName] = useState("");
  const [customPluginSource, setCustomPluginSource] = useState("");
  const [addingCustomHook, setAddingCustomHook] = useState(false);
  const [customHookEvent, setCustomHookEvent] = useState<"PreToolUse" | "PostToolUse" | "Stop" | "Notification">("PreToolUse");
  const [customHookName, setCustomHookName] = useState("");
  const [customHookCmd, setCustomHookCmd] = useState("");
  const [addingMcp, setAddingMcp] = useState(false);
  const [discoveringExt, setDiscoveringExt] = useState<boolean>(false);

  const fetchOnlineSkillRepo = async (repoSpec: string, force = false) => {
    const clean = repoSpec.trim();
    if (!clean || !onFetchOnlineSkills) return;
    if (!force && onlineSkillsByRepo[clean]) return;
    setOnlineSkillsLoading(true);
    setOnlineSkillsError("");
    try {
      const items = await onFetchOnlineSkills(clean);
      const list = Array.isArray(items) ? items : [];
      onlineSkillsCache[clean] = list;
      setOnlineSkillsByRepo((prev) => ({ ...prev, [clean]: list }));
    } catch (err) {
      setOnlineSkillsError(err instanceof Error ? err.message : String(err));
    } finally {
      setOnlineSkillsLoading(false);
    }
  };

  const fetchAllCuratedRepos = async (force = false) => {
    if (!onFetchOnlineSkills) return;
    const targets = CURATED_GITHUB_SKILL_REPOS.filter((r) => force || !onlineSkillsCache[r]);
    if (targets.length === 0) {
      setOnlineSkillsByRepo((prev) => ({ ...onlineSkillsCache, ...prev }));
      return;
    }
    setOnlineSkillsLoading(true);
    setOnlineSkillsError("");
    try {
      const results = await Promise.allSettled(
        targets.map(async (repo) => {
          const items = await onFetchOnlineSkills(repo);
          const list = Array.isArray(items) ? items : [];
          onlineSkillsCache[repo] = list;
          return [repo, list] as const;
        }),
      );
      const patch: Record<string, OnlineSkillDTO[]> = {};
      for (const r of results) {
        if (r.status === "fulfilled") {
          patch[r.value[0]] = r.value[1];
        }
      }
      if (Object.keys(patch).length > 0) {
        setOnlineSkillsByRepo((prev) => ({ ...prev, ...patch }));
      }
    } finally {
      setOnlineSkillsLoading(false);
    }
  };

  useEffect(() => {
    if (!(connTab === "skill" && skillView === "store")) return;
    if (marketRepo === "all") {
      void fetchAllCuratedRepos(false);
    } else if (marketRepo.includes("/")) {
      void fetchOnlineSkillRepo(marketRepo);
    }
  }, [connTab, skillView, marketRepo]);

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <SegControl
          value={connTab}
          onChange={setConnTab}
          options={[
            { id: "connectors", label: lang === "zh-CN" ? "连接器" : "Connectors" },
            { id: "skill", label: "Skills" },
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
          {connTab === "skill" && (
            <SegControl
              value={skillView}
              onChange={setSkillView}
              options={[
                { id: "installed", label: lang === "zh-CN" ? "已安装" : "Installed" },
                { id: "store", label: lang === "zh-CN" ? "技能商店" : "Skill Market" },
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

      {(connTab === "connectors" || connTab === "plugin" || connTab === "hook") && (
        <div
          className="rounded-[9px] border px-3 py-2 text-[11.5px] leading-relaxed"
          style={{
            background: "var(--accent-tint)",
            borderColor: "var(--border-active)",
            color: "var(--text-secondary)",
          }}
        >
          <span className="font-semibold" style={{ color: "var(--accent-ink)" }}>
            {connTab === "hook"
              ? lang === "zh-CN"
                ? "Phase 4 / 5 预览目录 · "
                : "Phase 4 / 5 Preview Catalog · "
              : lang === "zh-CN"
                ? "Phase 4 预览目录 · "
                : "Phase 4 Preview Catalog · "}
          </span>
          {connTab === "hook"
            ? lang === "zh-CN"
              ? "生命周期 Hook（含安全拦截规则）仅在此保存偏好，真实运行时拦截与触发将于 Phase 4/5（core/harness + core/safety）接入，当前不会拦截工具执行。"
              : "Lifecycle hooks (including security interceptors) store preferences only; runtime execution and enforcement activate in Phase 4/5 (core/harness + core/safety)."
            : lang === "zh-CN"
              ? "第三方连接器与插件市场目录当前为 Phase 4 预览配置，真实工具链加载将于 Phase 4（core/harness）激活。"
              : "Third-party connectors and plugin marketplace entries are Phase 4 preview preferences; live runtime loading activates in Phase 4 (core/harness)."}
        </div>
      )}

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

      {connTab === "mcp" && (
        <McpServerManager
          lang={lang}
          discoveredServers={prefs.connections.filter((c) => c.kind === "mcp")}
          openComposer={addingMcp}
          onCloseComposer={() => setAddingMcp(false)}
          onNotify={notify}
        />
      )}

      {/* SKILL MARKET: Registry Dropdown + Live GitHub Fetch + Category Dropdown + Install */}
      {connTab === "skill" && skillView === "store" ? (() => {
        const activeRepo = marketRepo === "custom" ? customSkillRepo.trim() : marketRepo;
        const mapOnlineToCatalog = (os: OnlineSkillDTO): SkillMarketCatalogItem => ({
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
        });
        const liveOnlineItems: SkillMarketCatalogItem[] =
          activeRepo && activeRepo.includes("/") && onlineSkillsByRepo[activeRepo]
            ? onlineSkillsByRepo[activeRepo].map(mapOnlineToCatalog)
            : [];

        const mergedAllItems: SkillMarketCatalogItem[] = (() => {
          if (marketRepo !== "all") return [];
          const out: SkillMarketCatalogItem[] = [...SKILL_MARKET_CATALOG];
          const seen = new Set(out.map((s) => `${s.registry.toLowerCase()}:${s.slug.toLowerCase()}`));
          const seenSlugs = new Set(out.map((s) => s.slug.toLowerCase()));
          for (const repo of CURATED_GITHUB_SKILL_REPOS) {
            const list = onlineSkillsByRepo[repo];
            if (!list || list.length === 0) continue;
            for (const os of list) {
              const key = `${(os.registry || repo).toLowerCase()}:${os.slug.toLowerCase()}`;
              if (seen.has(key) || seenSlugs.has(os.slug.toLowerCase())) continue;
              seen.add(key);
              seenSlugs.add(os.slug.toLowerCase());
              out.push(mapOnlineToCatalog(os));
            }
          }
          return out;
        })();

        const sourceItems: SkillMarketCatalogItem[] =
          marketRepo === "all"
            ? mergedAllItems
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
              {(marketRepo === "all" || activeRepo.includes("/")) && onFetchOnlineSkills && (
                <button
                  type="button"
                  disabled={onlineSkillsLoading}
                  onClick={() =>
                    marketRepo === "all"
                      ? void fetchAllCuratedRepos(true)
                      : void fetchOnlineSkillRepo(activeRepo, true)
                  }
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
              <div className="py-2 text-center text-[12px]" style={{ color: "var(--text-secondary)" }}>
                {marketRepo === "all"
                  ? lang === "zh-CN"
                    ? "正在同步全部精选 GitHub 技能仓库索引..."
                    : "Syncing curated GitHub skill repositories..."
                  : lang === "zh-CN"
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
                        source: `DataLocal/cache/skill/${sk.slug}`,
                        registry: sk.registry,
                        official: sk.official,
                        content: fullContent || sk.description,
                      });
                    }
                    const nextItem: ConnectionItem = created ?? {
                      id: expectedId,
                      kind: "skill",
                      name: sk.name,
                      source: `DataLocal/cache/skill/${sk.slug}`,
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
      })() : connTab === "mcp" ? null : (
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
                          item.source.replace(/\\/g, "/").includes("DataLocal/cache/skill") &&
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
  );
}
