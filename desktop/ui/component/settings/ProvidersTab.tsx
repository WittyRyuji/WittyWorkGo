import { useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertCircle,
  Check,
  ChevronRight,
  ExternalLink,
  LogIn,
  LogOut,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  X,
} from "lucide-react";
import type {
  LanguageCode,
  ProviderModelConfig,
  ProviderSummary,
  RuntimePreferences,
} from "../../bridge/types";
import {
  formatContextWindowShort,
  formatEffortLabel,
  normalizeEffortKey,
} from "../../bridge/mappers";
import { MultiSelectField, SelectField } from "../SelectField";
import { type NotifyFn, ToggleSwitch } from "./shared";

interface ProvidersTabProps {
  lang: LanguageCode;
  prefs: RuntimePreferences;
  providers: ProviderSummary[];
  liveBackend: boolean;
  refreshingProviders: boolean;
  setRefreshingProviders: (next: boolean) => void;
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
  onOpenExternalURL?: (url: string) => void;
  notify: NotifyFn;
}

export function ProvidersTab({
  lang,
  prefs,
  providers,
  liveBackend,
  refreshingProviders,
  setRefreshingProviders,
  onChangePrefs,
  onToggleProvider,
  onRefreshProviders,
  onToggleOAuth,
  onAddByokProvider,
  onDeleteByokProvider,
  onDiscoverModels,
  onOpenExternalURL,
  notify,
}: ProvidersTabProps) {
  const [expandedProviders, setExpandedProviders] = useState<Record<string, boolean>>({
    "byok-gemini": true,
  });
  const [addingByok, setAddingByok] = useState(false);
  const [editingByokId, setEditingByokId] = useState<string | null>(null);
  const byokFormRef = useRef<HTMLDivElement | null>(null);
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
  const [oauthBusyId, setOauthBusyId] = useState<string>("");
  const [oauthDevicePrompts, setOauthDevicePrompts] = useState<
    Record<string, { userCode: string; authUrl: string }>
  >({});

  const setModelsVisible = (modelIds: string[], visible: boolean) => {
    const next = visible
      ? prefs.hiddenModels.filter((id) => !modelIds.includes(id))
      : Array.from(new Set([...prefs.hiddenModels, ...modelIds]));
    onChangePrefs({ hiddenModels: next });
  };

  return (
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
                    checked={p.enabled && (p.status === "connected" || p.status === "error")}
                    disabled={!p.enabled && p.status !== "connected" && p.status !== "error"}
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
  );
}
