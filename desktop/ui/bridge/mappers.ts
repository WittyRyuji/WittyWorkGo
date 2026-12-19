// Pure DTO mappers translating Go desktop/service & core/session payloads into React UI state.
import { DEFAULT_RUNTIME_PREFS, resolveAssetUrl } from "./client";
import {
  WITTY_KIND,
  type AafInstalledPackDTO,
  type DataWittyEnvelope,
  type DesktopPrefsDTO,
  type FileTreeNodeDTO,
  type InteractionEventDTO,
  type ModelCatalogDTO,
  type ProviderSummaryDTO,
  type SessionCatalogDTO,
  type SessionDetailDTO,
  type WindowTurnDTO,
} from "./events";
import type {
  ActivityCategory,
  ActivityStep,
  AgentSeat,
  AgentTraceStep,
  ChatMessage,
  ChatMessageBlock,
  InterfaceSettings,
  LanguageCode,
  PermissionMode,
  PlanStepItem,
  ProviderModelConfig,
  ProviderSummary,
  RuntimePreferences,
  SessionPlan,
  SessionRecord,
  SessionRunState,
  TokenBreakdown,
  WorkspaceFile,
} from "./types";

export const CANONICAL_EFFORTS = [
  "off",
  "minimal",
  "low",
  "medium",
  "high",
  "xhigh",
  "max",
] as const;

export function normalizeEffortKey(raw?: string): string {
  const s = (raw ?? "").trim().toLowerCase();
  if (!s) return "";
  if (s === "none" || s === "off") return "off";
  if (s === "x-high" || s === "extra_high" || s === "extra-high") return "xhigh";
  return s;
}

export function formatEffortLabel(raw: string, lang: LanguageCode = "en-US"): string {
  const key = normalizeEffortKey(raw);
  const zh = lang === "zh-CN";
  switch (key) {
    case "off":
      return zh ? "关闭" : "Off";
    case "minimal":
      return zh ? "极简 (Minimal)" : "Minimal";
    case "low":
      return "Low";
    case "medium":
      return "Medium";
    case "high":
      return "High";
    case "xhigh":
      return "XHigh";
    case "max":
      return "Max";
    default:
      return raw ? raw.charAt(0).toUpperCase() + raw.slice(1) : "Medium";
  }
}

export function formatContextWindowShort(tokens?: number): string {
  if (!tokens || tokens <= 0) return "";
  if (tokens >= 1_000_000) {
    const m = tokens / 1_000_000;
    return `${Number.isInteger(m) ? m.toFixed(0) : Number(m.toFixed(2))}M`;
  }
  return `${Math.round(tokens / 1000)}K`;
}

const WIRE_PREFIX_RE = /^(?:acp:[^:]+:|api:[^:]+:|gpt:|grok:)/i;

export function stripModelWirePrefix(modelKey: string): string {
  const raw = (modelKey ?? "").trim();
  if (!raw) return "";
  if (raw.startsWith("acp:")) {
    const rest = raw.slice(4);
    const colon = rest.indexOf(":");
    return colon >= 0 ? rest.slice(colon + 1).trim() : rest.trim();
  }
  if (raw.startsWith("api:")) {
    const rest = raw.slice(4);
    const colon = rest.indexOf(":");
    const tail = colon >= 0 ? rest.slice(colon + 1).trim() : rest.trim();
    if (tail.startsWith("custom:")) {
      return tail.slice(7).replace(/-\d+$/, "").trim();
    }
    return tail;
  }
  if (raw.startsWith("gpt:")) return raw.slice(4).trim();
  if (raw.startsWith("grok:")) return raw.slice(5).trim();
  return raw;
}

export function findModelConfig(
  providers: ProviderSummary[],
  modelKey: string,
): ProviderModelConfig | undefined {
  const target = (modelKey ?? "").trim();
  if (!target) return undefined;
  const targetLower = target.toLowerCase();
  for (const p of providers) {
    const exact = p.models.find((m) => m.id === target || m.id.toLowerCase() === targetLower);
    if (exact) return exact;
  }
  // Qualified wire IDs (gpt:..., grok:..., acp:..., api:...) must NEVER fall back to fuzzy slug matching across other backends.
  if (WIRE_PREFIX_RE.test(target)) {
    return undefined;
  }
  for (const p of providers) {
    const byLabel = p.models.find((m) => m.label === target);
    if (byLabel) return byLabel;
  }
  const strippedTarget = stripModelWirePrefix(target).toLowerCase();
  if (strippedTarget) {
    for (const p of providers) {
      const byStripped = p.models.find(
        (m) => stripModelWirePrefix(m.id).toLowerCase() === strippedTarget,
      );
      if (byStripped) return byStripped;
    }
  }
  return undefined;
}

export function canonicalizeModelId(
  providers: ProviderSummary[],
  modelKey?: string,
): string {
  const clean = (modelKey ?? "").trim();
  if (!clean || clean === "Fusion") return clean;
  if (WIRE_PREFIX_RE.test(clean)) return clean;
  const matched = findModelConfig(providers, clean);
  return matched?.id?.trim() || clean;
}

export function isProviderSelectable(p: ProviderSummary): boolean {
  return Boolean(p.enabled && p.status === "connected");
}

export function modelMatchesKey(m: ProviderModelConfig, target: string): boolean {
  const clean = (target ?? "").trim();
  if (!clean) return false;
  if (m.id === clean || m.id.toLowerCase() === clean.toLowerCase()) return true;
  // Once a model key carries an explicit backend wire prefix (gpt:/grok:/acp:/api:), never cross-match another backend.
  if (WIRE_PREFIX_RE.test(clean)) {
    return false;
  }
  if (m.label === clean) return true;
  const strippedTarget = stripModelWirePrefix(clean).toLowerCase();
  if (!strippedTarget) return false;
  return stripModelWirePrefix(m.id).toLowerCase() === strippedTarget;
}

export function shortProviderTag(provider: ProviderSummary): string {
  const raw = (provider.name || "").trim();
  if (provider.id === "oauth-chatgpt") return "GPT Plan";
  if (provider.id === "oauth-grok") return "Grok Build";
  if (provider.id === "acp-antigravity") return "Antigravity";
  if (provider.id === "acp-devin") return "Devin";
  if (provider.id === "acp-factory") return "Factory";
  return raw.replace(/\s*\((?:OAuth|ACP|BYOK)\)\s*$/i, "").trim() || provider.id;
}

export function normalizeModelLabelForCollision(label: string): string {
  return (label ?? "").trim().toLowerCase().replace(/[\s_-]+/g, "");
}

export interface UnifiedModelOption {
  value: string;
  label: string;
}

/**
 * Formats a model identifier in the canonical Fusion selector style: "<Backend> · <ModelName>"
 * (e.g. "GPT Plan · GPT-6.3-Astra", "Devin · SWE-2.1", "Antigravity · Gemini 4 Neon").
 */
export function formatModelWithBackend(
  providers: ProviderSummary[],
  modelKey: string,
  ownerOverride?: ProviderSummary,
): string {
  const clean = (modelKey ?? "").trim();
  if (!clean) return "";
  if (clean === "Fusion") return "Fusion";
  const owner = ownerOverride ?? findOwningProvider(providers, clean);
  const cleanName = getModelDisplayLabel(providers, clean) || clean;
  return owner ? `${shortProviderTag(owner)} · ${cleanName}` : cleanName;
}

/**
 * Single source of truth for all model selector dropdowns across Settings (Default Model,
 * Fusion L1/L2/L3, Team Role / Identity pinned models). Every selector renders identical
 * "<Backend> · <ModelName>" entries ordered by connected provider.
 */
export function buildUnifiedModelOptions(
  providers: ProviderSummary[],
  options?: {
    hiddenModels?: string[];
    liveBackend?: boolean;
    fallbackModels?: string[];
  },
): UnifiedModelOption[] {
  const out: UnifiedModelOption[] = [];
  const seen = new Set<string>();
  const hidden = new Set(options?.hiddenModels ?? []);
  for (const p of providers) {
    if (!isProviderSelectable(p)) continue;
    const pTag = shortProviderTag(p);
    for (const m of p.models) {
      if (!m.id || seen.has(m.id)) continue;
      if (hidden.has(m.id) || (m.label && hidden.has(m.label))) continue;
      seen.add(m.id);
      const cleanName = m.label || getModelDisplayLabel(providers, m.id) || m.id;
      out.push({ value: m.id, label: `${pTag} · ${cleanName}` });
    }
  }
  if (out.length === 0 && !options?.liveBackend && options?.fallbackModels?.length) {
    return options.fallbackModels
      .filter((m) => !hidden.has(m))
      .map((m) => ({ value: m, label: m }));
  }
  return out;
}

/**
 * Wraps buildUnifiedModelOptions with the currently persisted value preserved at the top
 * (optionally annotated with an unavailable/disabled/hidden status suffix) and a localized
 * placeholder when no visible models exist.
 */
export function buildUnifiedModelOptionsWithCurrent(
  providers: ProviderSummary[],
  baseOptions: UnifiedModelOption[],
  current?: string,
  opts?: {
    statusSuffix?: string;
    emptyLabel?: string;
  },
): UnifiedModelOption[] {
  const clean = (current ?? "").trim();
  if (clean && !baseOptions.some((o) => o.value === clean)) {
    const baseLabel = formatModelWithBackend(providers, clean);
    const label = opts?.statusSuffix ? `${baseLabel} · ${opts.statusSuffix}` : baseLabel;
    return [{ value: clean, label }, ...baseOptions];
  }
  if (baseOptions.length === 0 && opts?.emptyLabel) {
    return [{ value: "", label: opts.emptyLabel }];
  }
  return baseOptions;
}

export function getFirstReachableModel(
  providers: ProviderSummary[],
  hiddenModels?: string[],
): ProviderModelConfig | undefined {
  const hidden = new Set(hiddenModels ?? []);
  for (const p of providers) {
    if (!isProviderSelectable(p)) continue;
    for (const m of p.models) {
      if (!m.id) continue;
      if (hidden.has(m.id) || (m.label && hidden.has(m.label))) continue;
      return m;
    }
  }
  return undefined;
}

export function isModelReachable(
  providers: ProviderSummary[],
  modelKey?: string,
  hiddenModels?: string[],
): boolean {
  const target = (modelKey ?? "").trim();
  if (!target) return false;
  if (target === "Fusion") {
    return Boolean(getFirstReachableModel(providers, hiddenModels));
  }
  const hidden = new Set(hiddenModels ?? []);
  for (const p of providers) {
    if (!isProviderSelectable(p)) continue;
    for (const m of p.models) {
      if (!modelMatchesKey(m, target)) continue;
      if (hidden.has(m.id) || (m.label && hidden.has(m.label))) continue;
      return true;
    }
  }
  return false;
}

export function isModelOwnedByConfiguredProvider(
  providers: ProviderSummary[],
  modelKey?: string,
): boolean {
  const target = (modelKey ?? "").trim();
  if (!target) return false;
  if (target === "Fusion") return true;
  for (const p of providers) {
    const configured =
      p.kind === "oauth"
        ? Boolean(p.signedIn || p.status === "connected")
        : p.kind === "acp"
          ? p.status !== "missing"
          : true;
    if (!configured) continue;
    if (p.models.some((m) => modelMatchesKey(m, target))) {
      return true;
    }
  }
  return false;
}

export function resolveEffectiveDefaultModel(
  providers: ProviderSummary[],
  preferredModel?: string,
  hiddenModels?: string[],
): string {
  const clean = (preferredModel ?? "").trim();
  if (clean && isModelReachable(providers, clean, hiddenModels)) {
    return clean;
  }
  return getFirstReachableModel(providers, hiddenModels)?.id ?? "";
}

export interface ModelAvailability {
  available: boolean;
  kind: "ok" | "empty" | "unreachable" | "disabled" | "signed_out" | "hidden";
  providerId?: string;
  providerName?: string;
  reason?: string;
}

export function findOwningProvider(
  providers: ProviderSummary[],
  modelKey?: string,
): ProviderSummary | undefined {
  const target = (modelKey ?? "").trim();
  if (!target || target === "Fusion") return undefined;
  for (const p of providers) {
    if (p.models.some((m) => modelMatchesKey(m, target))) {
      return p;
    }
  }
  const lower = target.toLowerCase();
  if (lower.startsWith("gpt:")) {
    return providers.find((p) => p.id === "oauth-chatgpt");
  }
  if (lower.startsWith("grok:")) {
    return providers.find((p) => p.id === "oauth-grok");
  }
  if (lower.startsWith("acp:")) {
    const rest = lower.slice(4);
    const colon = rest.indexOf(":");
    const profileId = colon >= 0 ? rest.slice(0, colon) : rest;
    if (profileId) {
      return providers.find((p) => p.id === `acp-${profileId}`);
    }
  }
  if (lower.startsWith("api:")) {
    const rest = target.slice(4);
    const colon = rest.indexOf(":");
    const provId = colon >= 0 ? rest.slice(0, colon) : "";
    if (provId) {
      return providers.find((p) => p.id === provId);
    }
  }
  return undefined;
}

export function getModelAvailability(
  providers: ProviderSummary[],
  modelKey: string | undefined,
  hiddenModels: string[] | undefined,
  lang: LanguageCode = "zh-CN",
): ModelAvailability {
  const zh = lang === "zh-CN";
  const clean = (modelKey ?? "").trim();
  if (!clean) {
    const hasErr = providers.some((p) => p.status === "error");
    return {
      available: false,
      kind: "empty",
      reason: hasErr
        ? zh
          ? "当前所有已配置通道均不可达，请检查网络或重新检测。"
          : "All configured model providers are currently unreachable. Check network or retry."
        : zh
          ? "当前无可用模型，请先在「设置 → 账号与模型」配置或启用通道。"
          : "No available model. Configure or enable a provider in Settings → Accounts & Models.",
    };
  }
  const owner = findOwningProvider(providers, clean);
  if (!owner) {
    return {
      available: false,
      kind: "signed_out",
      reason: zh
        ? `模型「${getModelDisplayLabel(providers, clean)}」所属通道已移除或未就绪，请切换模型或重新配置。`
        : `Provider for "${getModelDisplayLabel(providers, clean)}" is removed or unavailable. Switch model or reconfigure.`,
    };
  }
  if (owner.status === "error") {
    return {
      available: false,
      kind: "unreachable",
      providerId: owner.id,
      providerName: owner.name,
      reason: owner.errorText
        ? zh
          ? `${owner.name} 不可达：${owner.errorText}`
          : `${owner.name} unreachable: ${owner.errorText}`
        : zh
          ? `${owner.name} 当前不可达或 OAuth 校验失败，请检查网络后重试。`
          : `${owner.name} is unreachable or OAuth verification failed. Check network and retry.`,
    };
  }
  if (owner.status === "missing") {
    return {
      available: false,
      kind: "signed_out",
      providerId: owner.id,
      providerName: owner.name,
      reason:
        owner.kind === "oauth"
          ? zh
            ? `${owner.name} 已退出登录，请重新登录或切换其他可用模型。`
            : `${owner.name} is signed out. Sign in again or choose another model.`
          : zh
            ? `${owner.name} 未检测到可用程序或配置，请前往设置检查。`
            : `${owner.name} is not configured or missing. Check Settings.`,
    };
  }
  if (owner.status !== "connected") {
    return {
      available: false,
      kind: "unreachable",
      providerId: owner.id,
      providerName: owner.name,
      reason: zh
        ? `${owner.name} 正在授权或尚未连接完成。`
        : `${owner.name} is not connected yet.`,
    };
  }
  if (!owner.enabled) {
    return {
      available: false,
      kind: "disabled",
      providerId: owner.id,
      providerName: owner.name,
      reason: zh
        ? `${owner.name} 已在账号设置中停用，请重新启用或切换模型。`
        : `${owner.name} is disabled in Accounts & Models. Re-enable or switch models.`,
    };
  }
  const hidden = new Set(hiddenModels ?? []);
  const matched = owner.models.find((m) => modelMatchesKey(m, clean));
  if (
    hidden.has(clean) ||
    (matched && (hidden.has(matched.id) || (matched.label && hidden.has(matched.label))))
  ) {
    return {
      available: false,
      kind: "hidden",
      providerId: owner.id,
      providerName: owner.name,
      reason: zh
        ? `模型「${getModelDisplayLabel(providers, clean)}」已在设置中被隐藏，请取消隐藏或切换其他模型。`
        : `Model "${getModelDisplayLabel(providers, clean)}" is hidden in Settings. Unhide or switch models.`,
    };
  }
  return {
    available: true,
    kind: "ok",
    providerId: owner.id,
    providerName: owner.name,
  };
}

export type FusionTier = "L1" | "L2" | "L3";

export interface FusionConfigSlice {
  fusionMain: { model: string; effort: string };
  fusionWorkers: Array<{ model: string; effort: string }>;
  fusionLights: Array<{ model: string; effort: string }>;
  hiddenModels?: string[];
}

export interface FusionTierResolution {
  tier: FusionTier;
  configuredModels: string[];
  effectiveModels: string[];
  failedOver: boolean;
  blocked: boolean;
  note?: string;
}

export interface FusionReadiness {
  ready: boolean;
  hasFailover: boolean;
  effectiveMainModel: string;
  effectiveMainEffort: string;
  failoverNotes: string[];
  blockReason?: string;
  tiers: FusionTierResolution[];
}

const FUSION_L3_RE =
  /(?:^|[-_.\s/:])(mini|nano|flash|haiku|lite|hydrogen|luna|small|fast|tiny|instant|8b|7b|4b|3b)(?:$|[-_.\s/:])/i;
const FUSION_L1_RE =
  /(?:^|[-_.\s/:])(opus|astra|neon|ultra|max|orchestrator|pro|o1|o3|gpt-5\.4(?!-mini))(?:$|[-_.\s/:])/i;

export function inferModelFusionTier(
  modelKey: string,
  fusion?: FusionConfigSlice,
): FusionTier {
  const clean = (modelKey ?? "").trim();
  if (!clean) return "L2";
  if (fusion) {
    if (
      fusion.fusionMain?.model &&
      modelMatchesKey({ id: fusion.fusionMain.model, label: fusion.fusionMain.model }, clean)
    ) {
      return "L1";
    }
    if (
      fusion.fusionLights?.some((s) =>
        modelMatchesKey({ id: s.model, label: s.model }, clean),
      )
    ) {
      return "L3";
    }
    if (
      fusion.fusionWorkers?.some((s) =>
        modelMatchesKey({ id: s.model, label: s.model }, clean),
      )
    ) {
      return "L2";
    }
  }
  const native = stripModelWirePrefix(clean);
  if (FUSION_L3_RE.test(native)) return "L3";
  if (FUSION_L1_RE.test(native)) return "L1";
  return "L2";
}

export function evaluateFusionReadiness(
  providers: ProviderSummary[],
  fusion: FusionConfigSlice | undefined,
  lang: LanguageCode = "zh-CN",
): FusionReadiness {
  const zh = lang === "zh-CN";
  const hidden = fusion?.hiddenModels ?? [];
  const hiddenSet = new Set(hidden);

  // Collect all currently reachable visible models grouped by tier.
  const reachableByTier: Record<FusionTier, ProviderModelConfig[]> = {
    L1: [],
    L2: [],
    L3: [],
  };
  const allReachable: ProviderModelConfig[] = [];
  const seen = new Set<string>();
  for (const p of providers) {
    if (!isProviderSelectable(p)) continue;
    for (const m of p.models) {
      if (!m.id || seen.has(m.id)) continue;
      if (hiddenSet.has(m.id) || (m.label && hiddenSet.has(m.label))) continue;
      seen.add(m.id);
      allReachable.push(m);
      const tier = inferModelFusionTier(m.id, fusion);
      reachableByTier[tier].push(m);
    }
  }

  if (allReachable.length === 0) {
    const hasErr = providers.some((p) => p.status === "error");
    return {
      ready: false,
      hasFailover: false,
      effectiveMainModel: "",
      effectiveMainEffort: "",
      failoverNotes: [],
      blockReason: hasErr
        ? zh
          ? "Fusion 模式已拦截发送：当前所有模型通道均不可达，无可用候选模型。"
          : "Fusion blocked: all configured model providers are currently unreachable."
        : zh
          ? "Fusion 模式已拦截发送：当前未连接任何可用模型，请先配置账号与模型。"
          : "Fusion blocked: no connected models available. Configure Accounts & Models first.",
      tiers: [],
    };
  }

  const failoverNotes: string[] = [];
  const blockReasons: string[] = [];
  const tiers: FusionTierResolution[] = [];

  // 1. L1 Main Orchestrator
  const mainConfigured = (fusion?.fusionMain?.model || "").trim();
  const mainEffort = fusion?.fusionMain?.effort || "high";
  let effectiveMainModel = "";
  let effectiveMainEffort = mainEffort;
  if (mainConfigured && isModelReachable(providers, mainConfigured, hidden)) {
    effectiveMainModel = canonicalizeModelId(providers, mainConfigured);
    tiers.push({
      tier: "L1",
      configuredModels: [effectiveMainModel],
      effectiveModels: [effectiveMainModel],
      failedOver: false,
      blocked: false,
    });
  } else {
    // Strictly look for a same-tier (L1) reachable replacement candidate (distinct wire ID, even if same model slug on another healthy backend).
    const sameTierCandidate = reachableByTier.L1.find(
      (m) => !mainConfigured || m.id.toLowerCase() !== mainConfigured.toLowerCase(),
    );
    if (sameTierCandidate) {
      effectiveMainModel = sameTierCandidate.id;
      const fromLabel = mainConfigured
        ? getModelDisplayLabel(providers, mainConfigured)
        : zh
          ? "未配置"
          : "unconfigured";
      const toLabel = sameTierCandidate.label || getModelDisplayLabel(providers, sameTierCandidate.id);
      const note = zh
        ? `L1 主控已自动切换至同级模型 ${toLabel}（原 ${fromLabel} 不可用）`
        : `L1 Main failed over to same-tier ${toLabel} (${fromLabel} unavailable)`;
      failoverNotes.push(note);
      tiers.push({
        tier: "L1",
        configuredModels: mainConfigured ? [mainConfigured] : [],
        effectiveModels: [sameTierCandidate.id],
        failedOver: true,
        blocked: false,
        note,
      });
    } else {
      const fromLabel = mainConfigured
        ? getModelDisplayLabel(providers, mainConfigured)
        : "L1 Main";
      const reason = zh
        ? `L1 主控模型「${fromLabel}」不可用，且同级（L1）无可用候选模型`
        : `L1 Main model "${fromLabel}" is unavailable with no same-tier (L1) fallback`;
      blockReasons.push(reason);
      tiers.push({
        tier: "L1",
        configuredModels: mainConfigured ? [mainConfigured] : [],
        effectiveModels: [],
        failedOver: false,
        blocked: true,
        note: reason,
      });
    }
  }

  // 2. L2 Worker Pool (only evaluated if user configured L2 workers)
  const configuredWorkers = (fusion?.fusionWorkers ?? [])
    .map((s) => s.model.trim())
    .filter(Boolean);
  if (configuredWorkers.length > 0) {
    const healthyConfigured = configuredWorkers.filter((id) =>
      isModelReachable(providers, id, hidden),
    );
    if (healthyConfigured.length === configuredWorkers.length) {
      tiers.push({
        tier: "L2",
        configuredModels: configuredWorkers,
        effectiveModels: healthyConfigured,
        failedOver: false,
        blocked: false,
      });
    } else if (healthyConfigured.length > 0) {
      const downLabels = configuredWorkers
        .filter((id) => !healthyConfigured.includes(id))
        .map((id) => getModelDisplayLabel(providers, id))
        .join("、");
      const activeLabels = healthyConfigured
        .map((id) => getModelDisplayLabel(providers, id))
        .join("、");
      const note = zh
        ? `L2 执行池已跳过不可用模型（${downLabels}），使用同级可用模型 ${activeLabels}`
        : `L2 Workers skipped unavailable (${downLabels}), using same-tier ${activeLabels}`;
      failoverNotes.push(note);
      tiers.push({
        tier: "L2",
        configuredModels: configuredWorkers,
        effectiveModels: healthyConfigured,
        failedOver: true,
        blocked: false,
        note,
      });
    } else {
      const sameTierL2 = reachableByTier.L2;
      if (sameTierL2.length > 0) {
        const pick = sameTierL2[0]!;
        const note = zh
          ? `L2 执行池原模型不可用，已自动切换至同级候选 ${pick.label || pick.id}`
          : `L2 Workers failed over to same-tier ${pick.label || pick.id}`;
        failoverNotes.push(note);
        tiers.push({
          tier: "L2",
          configuredModels: configuredWorkers,
          effectiveModels: [pick.id],
          failedOver: true,
          blocked: false,
          note,
        });
      } else {
        const reason = zh
          ? `L2 执行池模型全部不可用，且同级（L2）无可用候选模型`
          : `All L2 Worker models are unavailable with no same-tier (L2) fallback`;
        blockReasons.push(reason);
        tiers.push({
          tier: "L2",
          configuredModels: configuredWorkers,
          effectiveModels: [],
          failedOver: false,
          blocked: true,
          note: reason,
        });
      }
    }
  }

  // 3. L3 Light Pool (only evaluated if user configured L3 lights)
  const configuredLights = (fusion?.fusionLights ?? [])
    .map((s) => s.model.trim())
    .filter(Boolean);
  if (configuredLights.length > 0) {
    const healthyConfigured = configuredLights.filter((id) =>
      isModelReachable(providers, id, hidden),
    );
    if (healthyConfigured.length === configuredLights.length) {
      tiers.push({
        tier: "L3",
        configuredModels: configuredLights,
        effectiveModels: healthyConfigured,
        failedOver: false,
        blocked: false,
      });
    } else if (healthyConfigured.length > 0) {
      const downLabels = configuredLights
        .filter((id) => !healthyConfigured.includes(id))
        .map((id) => getModelDisplayLabel(providers, id))
        .join("、");
      const activeLabels = healthyConfigured
        .map((id) => getModelDisplayLabel(providers, id))
        .join("、");
      const note = zh
        ? `L3 轻量池已跳过不可用模型（${downLabels}），使用同级可用模型 ${activeLabels}`
        : `L3 Light pool skipped unavailable (${downLabels}), using same-tier ${activeLabels}`;
      failoverNotes.push(note);
      tiers.push({
        tier: "L3",
        configuredModels: configuredLights,
        effectiveModels: healthyConfigured,
        failedOver: true,
        blocked: false,
        note,
      });
    } else {
      const sameTierL3 = reachableByTier.L3;
      if (sameTierL3.length > 0) {
        const pick = sameTierL3[0]!;
        const note = zh
          ? `L3 轻量池原模型不可用，已自动切换至同级候选 ${pick.label || pick.id}`
          : `L3 Light pool failed over to same-tier ${pick.label || pick.id}`;
        failoverNotes.push(note);
        tiers.push({
          tier: "L3",
          configuredModels: configuredLights,
          effectiveModels: [pick.id],
          failedOver: true,
          blocked: false,
          note,
        });
      } else {
        const reason = zh
          ? `L3 轻量池模型全部不可用，且同级（L3）无可用候选模型`
          : `All L3 Light models are unavailable with no same-tier (L3) fallback`;
        blockReasons.push(reason);
        tiers.push({
          tier: "L3",
          configuredModels: configuredLights,
          effectiveModels: [],
          failedOver: false,
          blocked: true,
          note: reason,
        });
      }
    }
  }

  const ready = blockReasons.length === 0 && Boolean(effectiveMainModel);
  return {
    ready,
    hasFailover: failoverNotes.length > 0,
    effectiveMainModel,
    effectiveMainEffort,
    failoverNotes,
    blockReason:
      blockReasons.length > 0
        ? zh
          ? `Fusion 模式已拦截发送：${blockReasons.join("；")}`
          : `Fusion blocked: ${blockReasons.join("; ")}`
        : undefined,
    tiers,
  };
}

export function getModelDisplayLabel(providers: ProviderSummary[], modelKey: string): string {
  const raw = (modelKey ?? "").trim();
  if (!raw) return "";
  if (raw === "Fusion") return "Fusion";
  const matched = findModelConfig(providers, raw);
  if (matched?.label && !WIRE_PREFIX_RE.test(matched.label.trim())) {
    return matched.label.trim();
  }
  return prettifyNativeModelName(stripModelWirePrefix(raw), matched?.label);
}

const SMART_GPT_CODENAME_RE = /^gpt-(\d+(?:\.\d+)?)-([a-z][a-z0-9]*)$/i;
const CLAUDE_FAM_VER_RE = /^claude-(haiku|sonnet|opus)-(\d+)[-.](\d+)(?:-.*)?$/i;
const CLAUDE_VER_FAM_RE = /^claude-(\d+)[-.](\d+)-(haiku|sonnet|opus)(?:-.*)?$/i;
const GPT_VER_RE = /^gpt-(\d+(?:\.\d+)?)(?:-(.+))?$/i;
const GEMINI_VER_RE = /^gemini-(\d+(?:\.\d+)?)(?:-(.+))?$/i;
const GROK_VER_RE = /^grok-(\d+(?:\.\d+)?)(?:-(.+))?$/i;

const SMART_MODEL_OVERRIDES: Record<string, string> = {
  "gpt-6.3-astra": "Astra-6.3",
  "gpt-6.2-astra": "Astra-6.2",
  "gpt-6.2-sol": "Sol-6.2",
  "gpt-6.1-terra": "Terra-6.1",
  "gpt-6.1-sol": "Sol-6.1",
  "gpt-6-astra": "Astra-6",
  "gpt-6-sol": "Sol-6",
  "gpt-6-luna": "Luna-6",
  "gpt-5.6-luna": "Luna-5.6",
};

function titleCaseTokens(s: string): string {
  return s
    .split(/[-_\s]+/)
    .filter(Boolean)
    .map((tok) => tok.charAt(0).toUpperCase() + tok.slice(1))
    .join(" ");
}

function prettifyNativeModelName(native: string, fallbackLabel?: string): string {
  const clean = stripModelWirePrefix(native);
  if (!clean) return native.trim();
  const lower = clean.toLowerCase();
  if (SMART_MODEL_OVERRIDES[lower]) {
    return SMART_MODEL_OVERRIDES[lower];
  }
  const m = SMART_GPT_CODENAME_RE.exec(clean);
  if (m) {
    const ver = m[1];
    const code = m[2].charAt(0).toUpperCase() + m[2].slice(1).toLowerCase();
    return `${code}-${ver}`;
  }
  if (fallbackLabel && fallbackLabel !== clean && !WIRE_PREFIX_RE.test(fallbackLabel) && !fallbackLabel.includes(":")) {
    return fallbackLabel;
  }
  const c1 = CLAUDE_FAM_VER_RE.exec(clean);
  if (c1) {
    const fam = c1[1].charAt(0).toUpperCase() + c1[1].slice(1).toLowerCase();
    return `Claude ${fam} ${c1[2]}.${c1[3]}`;
  }
  const c2 = CLAUDE_VER_FAM_RE.exec(clean);
  if (c2) {
    const fam = c2[3].charAt(0).toUpperCase() + c2[3].slice(1).toLowerCase();
    return `Claude ${fam} ${c2[1]}.${c2[2]}`;
  }
  const g = GPT_VER_RE.exec(clean);
  if (g) {
    return g[2] ? `GPT-${g[1]} ${titleCaseTokens(g[2])}` : `GPT-${g[1]}`;
  }
  const gm = GEMINI_VER_RE.exec(clean);
  if (gm) {
    return gm[2] ? `Gemini ${gm[1]} ${titleCaseTokens(gm[2])}` : `Gemini ${gm[1]}`;
  }
  const gk = GROK_VER_RE.exec(clean);
  if (gk) {
    return gk[2] ? `Grok ${gk[1]} ${titleCaseTokens(gk[2])}` : `Grok ${gk[1]}`;
  }
  return clean;
}

export function classifySessionBackend(modelKey?: string): "WittyHarness" | "WittyFusion" | "ACP" {
  const raw = (modelKey ?? "").trim().toLowerCase();
  if (raw === "fusion" || raw.startsWith("fusion:")) {
    return "WittyFusion";
  }
  if (raw.startsWith("acp:")) {
    return "ACP";
  }
  return "WittyHarness";
}

export function detectPreviewFileKind(pathOrName: string): "code" | "markdown" | "word" | "sheet" | "slides" | "pdf" | "image" | "video" {
  const lower = (pathOrName || "").trim().toLowerCase();
  const dot = lower.lastIndexOf(".");
  const ext = dot >= 0 ? lower.slice(dot) : "";
  if (ext === ".docx") return "word";
  if (ext === ".xlsx" || ext === ".xls" || ext === ".csv") return "sheet";
  if (ext === ".pptx") return "slides";
  if (ext === ".pdf") return "pdf";
  if ([".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg"].includes(ext)) return "image";
  if ([".mp4", ".m4v", ".webm", ".mov", ".mkv", ".avi"].includes(ext)) return "video";
  if ([".md", ".markdown", ".mdx"].includes(ext)) return "markdown";
  return "code";
}

export function formatTelemetryModelName(
  modelKey: string,
  providers: ProviderSummary[] = [],
): string {
  const raw = (modelKey ?? "").trim();
  if (!raw) return "";
  if (raw === "Fusion") return "Fusion";
  return getModelDisplayLabel(providers, raw);
}

export function getEffortsForModel(
  providers: ProviderSummary[],
  modelKey: string,
  disabledModelEfforts?: Record<string, string[]>,
): string[] {
  const mc = findModelConfig(providers, modelKey);
  const full =
    mc?.efforts && mc.efforts.length > 0
      ? mc.efforts.map((e) => normalizeEffortKey(e)).filter(Boolean)
      : ["low", "medium", "high"];
  if (!disabledModelEfforts) return full;
  const disabledRaw =
    disabledModelEfforts[modelKey] ??
    (mc ? disabledModelEfforts[mc.id] ?? disabledModelEfforts[mc.label] : undefined);
  if (!disabledRaw || disabledRaw.length === 0) return full;
  const blocked = new Set(disabledRaw.map((e) => normalizeEffortKey(e)).filter(Boolean));
  const filtered = full.filter((e) => !blocked.has(e));
  return filtered.length > 0 ? filtered : full;
}

export function mapDefaultPermissionToMode(raw?: string): PermissionMode {
  const s = (raw || "").trim().toLowerCase();
  if (s === "full-access" || s === "full") return "full-access";
  if (s === "read-only" || s === "always-ask" || s === "ask") return "always-ask";
  return "auto";
}

export function resolvePreferredEffortForModel(
  providers: ProviderSummary[],
  modelKey: string,
  modelEfforts?: Record<string, string>,
  fallback = "medium",
  disabledModelEfforts?: Record<string, string[]>,
): string {
  const supported = getEffortsForModel(providers, modelKey, disabledModelEfforts);
  const mc = findModelConfig(providers, modelKey);
  // Priority: per-model user choice -> user's configured defaultEffort -> model spec default -> first enabled level.
  const candidates = [
    modelEfforts?.[modelKey],
    mc ? modelEfforts?.[mc.id] : undefined,
    mc ? modelEfforts?.[mc.label] : undefined,
    fallback,
    mc?.defaultReasoning,
  ]
    .map((v) => normalizeEffortKey(v))
    .filter(Boolean);
  for (const c of candidates) {
    if (supported.includes(c)) return c;
  }
  return supported[0] || "medium";
}

function formatRelativeAgo(unixSec: number): string {
  if (!unixSec) return "now";
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - unixSec);
  if (diff < 60) return "now";
  if (diff < 3600) return `${Math.floor(diff / 60)}m`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h`;
  return `${Math.floor(diff / 86400)}d`;
}

function formatClock(unixSec: number): string {
  if (!unixSec) return new Date().toTimeString().slice(0, 5);
  return new Date(unixSec * 1000).toTimeString().slice(0, 5);
}

function normalizeRunState(raw?: string): SessionRunState {
  switch (raw) {
    case "working":
    case "asking":
    case "done":
    case "error":
    case "idle":
      return raw;
    case "running":
    case "streaming":
    case "running_turn":
      return "working";
    case "waiting_user":
    case "awaiting_user":
      return "asking";
    case "failed":
      return "error";
    default:
      return "idle";
  }
}

function normalizeFileLang(raw?: string, fileName = ""): WorkspaceFile["lang"] {
  const s = (raw || "").toLowerCase().trim();
  const lower = fileName.toLowerCase();
  if (s === "go" || lower.endsWith(".go")) return "go";
  if (s === "sql" || lower.endsWith(".sql")) return "sql";
  if (s === "tsx" || lower.endsWith(".tsx")) return "tsx";
  if (s === "typescript" || s === "ts" || lower.endsWith(".ts") || lower.endsWith(".mts") || lower.endsWith(".cts")) return "typescript";
  if (s === "jsx" || lower.endsWith(".jsx")) return "jsx";
  if (s === "javascript" || s === "js" || lower.endsWith(".js") || lower.endsWith(".mjs") || lower.endsWith(".cjs")) return "javascript";
  if (s === "json" || lower.endsWith(".json") || lower.endsWith(".jsonc")) return "json";
  if (s === "css" || s === "scss" || lower.endsWith(".css") || lower.endsWith(".scss") || lower.endsWith(".less")) return "css";
  if (s === "html" || s === "xml" || lower.endsWith(".html") || lower.endsWith(".htm") || lower.endsWith(".xml") || lower.endsWith(".svg")) return "html";
  if (s === "python" || s === "py" || lower.endsWith(".py")) return "python";
  if (s === "rust" || s === "rs" || lower.endsWith(".rs")) return "rust";
  if (s === "yaml" || s === "yml" || lower.endsWith(".yaml") || lower.endsWith(".yml")) return "yaml";
  if (s === "toml" || lower.endsWith(".toml") || lower.endsWith(".ini")) return "toml";
  if (s === "bash" || s === "sh" || s === "shell" || lower.endsWith(".sh") || lower.endsWith(".bash") || lower.endsWith(".ps1")) return "bash";
  if (s === "c" || s === "cpp" || lower.endsWith(".c") || lower.endsWith(".cpp") || lower.endsWith(".h") || lower.endsWith(".hpp") || lower.endsWith(".java") || lower.endsWith(".cs")) return "cpp";
  if (s === "markdown" || s === "md" || lower.endsWith(".md") || lower.endsWith(".mdx")) return "markdown";
  return s || "text";
}

export function hydrateInterfaceFromGo(dto: InterfaceSettings): InterfaceSettings {
  return {
    ...dto,
    rightOpen: dto.rightOpen !== false,
    backgroundImage: resolveAssetUrl(dto.backgroundImage || ""),
  };
}

export function mergeDesktopPrefsFromGo(
  base: RuntimePreferences,
  dto: DesktopPrefsDTO,
): RuntimePreferences {
  return {
    ...base,
    defaultAgentName: dto.defaultAgentName?.trim() || base.defaultAgentName || "Iris",
    defaultAgentAvatar: dto.defaultAgentAvatar?.trim()
      ? resolveAssetUrl(dto.defaultAgentAvatar.trim())
      : "",
    defaultModel: dto.defaultModel || base.defaultModel,
    defaultEffort: dto.defaultEffort || base.defaultEffort,
    defaultPermission:
      dto.defaultPermission === "ask" || dto.defaultPermission === "read-only" || dto.defaultPermission === "always-ask"
        ? "ask"
        : dto.defaultPermission === "full" || dto.defaultPermission === "full-access"
          ? "full"
          : "auto",
    startupBehavior: dto.startupBehavior === "restore-last" ? "restore-last" : "blank-new",
    lastActiveSessionId: dto.lastActiveSessionId ?? base.lastActiveSessionId ?? "",
    followUpMode: dto.followUpMode === "steer" ? "steer" : "queue",
    maxImageSide:
      dto.maxImageSide === -1 ||
      dto.maxImageSide === 1024 ||
      dto.maxImageSide === 1280 ||
      dto.maxImageSide === 1568 ||
      dto.maxImageSide === 2048
        ? dto.maxImageSide
        : base.maxImageSide || 2048,
    maxAttachmentMB:
      typeof dto.maxAttachmentMB === "number" && dto.maxAttachmentMB > 0
        ? Math.max(5, Math.min(80, Math.round(dto.maxAttachmentMB)))
        : base.maxAttachmentMB || 20,
    compactAuto: dto.compactAuto,
    compactAt: dto.compactAt || base.compactAt,
    maskAuto: dto.maskAuto,
    maskKeep: dto.maskKeep ?? base.maskKeep,
    maskAt: dto.maskAt || base.maskAt,
    maxStepsEnabled: dto.maxStepsEnabled,
    maxSteps: dto.maxSteps || base.maxSteps,
    maxOpenSessions: dto.maxOpenSessions || base.maxOpenSessions,
    reconnectIntervalSec: dto.reconnectIntervalSec || base.reconnectIntervalSec,
    reconnectLimit: dto.reconnectLimit || base.reconnectLimit,
    soundEnabled: dto.soundEnabled,
    soundQuestion: dto.soundQuestion || base.soundQuestion,
    soundComplete: dto.soundComplete || base.soundComplete,
    soundError: dto.soundError || base.soundError,
    fusionMain: dto.fusionMain?.model ? dto.fusionMain : base.fusionMain,
    fusionWorkers: dto.fusionWorkers?.length ? dto.fusionWorkers : base.fusionWorkers,
    fusionLights: dto.fusionLights?.length ? dto.fusionLights : base.fusionLights,
    fusionGroups: dto.fusionGroups?.length ? dto.fusionGroups : DEFAULT_RUNTIME_PREFS.fusionGroups,
    fusionRoleBindings: dto.fusionRoleBindings?.length
      ? dto.fusionRoleBindings
      : DEFAULT_RUNTIME_PREFS.fusionRoleBindings,
    fusionPreference: dto.fusionPreference ?? base.fusionPreference,
    fusionMaxSeconds: dto.fusionMaxSeconds || base.fusionMaxSeconds,
    fusionMaxSecondsAdaptive: dto.fusionMaxSecondsAdaptive,
    fusionMinSteps: dto.fusionMinSteps || base.fusionMinSteps,
    fusionMinStepsAdaptive: dto.fusionMinStepsAdaptive,
    fusionMaxSteps: dto.fusionMaxSteps || base.fusionMaxSteps,
    fusionMaxStepsAdaptive: dto.fusionMaxStepsAdaptive,
    answerLanguage:
      dto.answerLanguage === "zh-CN" || dto.answerLanguage === "en-US"
        ? dto.answerLanguage
        : "auto",
    thinkingLanguage:
      dto.thinkingLanguage === "zh-CN" || dto.thinkingLanguage === "en-US"
        ? dto.thinkingLanguage
        : "auto",
    globalAgentsMd: dto.globalAgentsMd ?? base.globalAgentsMd,
    projectAgentsMd: dto.projectAgentsMd ?? base.projectAgentsMd,
    aafMode: dto.aafMode === "custom" ? "custom" : "auto",
    aafPath: dto.aafPath ?? base.aafPath,
    ffmpegPath: dto.ffmpegPath ?? base.ffmpegPath,
    storageMaxGiB: dto.storageMaxGiB || base.storageMaxGiB,
    storageAlertAt: dto.storageAlertAt || base.storageAlertAt,
    storageFullPolicy: dto.storageFullPolicy === "autoclean" ? "autoclean" : "stop",
    storageShares: dto.storageShares?.history ? dto.storageShares : base.storageShares,
    cleanTempCache: typeof dto.cleanTempCache === "boolean" ? dto.cleanTempCache : base.cleanTempCache,
    cleanRebuildableIndex:
      typeof dto.cleanRebuildableIndex === "boolean"
        ? dto.cleanRebuildableIndex
        : base.cleanRebuildableIndex,
    hiddenModels: dto.hiddenModels ?? [],
    modelEfforts: dto.modelEfforts ?? base.modelEfforts ?? {},
    disabledModelEfforts: dto.disabledModelEfforts ?? base.disabledModelEfforts ?? {},
    connections: dto.connections && dto.connections.length > 0 ? dto.connections : base.connections,
    sessionOrder: dto.sessionOrder ?? base.sessionOrder ?? [],
    coding: dto.coding
      ? {
          autocompleteEnabled: Boolean(dto.coding.autocompleteEnabled),
          autocompleteOnTyping: Boolean(dto.coding.autocompleteOnTyping),
          autocompleteBufferWords: Boolean(dto.coding.autocompleteBufferWords),
          autocompleteAutoBrackets: Boolean(dto.coding.autocompleteAutoBrackets),
          tabSize: dto.coding.tabSize === 4 ? 4 : 2,
          highlightStyle: dto.coding.highlightStyle || "witty-auto",
          customLanguages: Array.isArray(dto.coding.customLanguages)
            ? dto.coding.customLanguages
            : [],
        }
      : base.coding,
    shortcuts: dto.shortcuts?.length ? dto.shortcuts : DEFAULT_RUNTIME_PREFS.shortcuts,
  };
}

export function toDesktopPrefsDTO(
  prefs: RuntimePreferences,
  aafEnabled: boolean,
): DesktopPrefsDTO {
  const rawAvatar = (prefs.defaultAgentAvatar || "").trim();
  const persistedAvatar = rawAvatar && !rawAvatar.startsWith("./") ? rawAvatar : "";
  return {
    defaultAgentName: prefs.defaultAgentName || "Iris",
    defaultAgentAvatar: persistedAvatar,
    defaultModel: prefs.defaultModel,
    defaultEffort: prefs.defaultEffort,
    defaultPermission: prefs.defaultPermission,
    startupBehavior: prefs.startupBehavior,
    lastActiveSessionId: prefs.lastActiveSessionId,
    followUpMode: prefs.followUpMode,
    maxImageSide: prefs.maxImageSide,
    maxAttachmentMB: prefs.maxAttachmentMB,
    compactAuto: prefs.compactAuto,
    compactAt: prefs.compactAt,
    maskAuto: prefs.maskAuto,
    maskKeep: prefs.maskKeep,
    maskAt: prefs.maskAt,
    maxStepsEnabled: prefs.maxStepsEnabled,
    maxSteps: prefs.maxSteps,
    maxOpenSessions: prefs.maxOpenSessions,
    reconnectIntervalSec: prefs.reconnectIntervalSec,
    reconnectLimit: prefs.reconnectLimit,
    soundEnabled: prefs.soundEnabled,
    soundQuestion: prefs.soundQuestion,
    soundComplete: prefs.soundComplete,
    soundError: prefs.soundError,
    fusionMain: prefs.fusionMain,
    fusionWorkers: prefs.fusionWorkers,
    fusionLights: prefs.fusionLights,
    fusionGroups: prefs.fusionGroups,
    fusionRoleBindings: prefs.fusionRoleBindings,
    fusionPreference: prefs.fusionPreference,
    fusionMaxSeconds: prefs.fusionMaxSeconds,
    fusionMaxSecondsAdaptive: prefs.fusionMaxSecondsAdaptive,
    fusionMinSteps: prefs.fusionMinSteps,
    fusionMinStepsAdaptive: prefs.fusionMinStepsAdaptive,
    fusionMaxSteps: prefs.fusionMaxSteps,
    fusionMaxStepsAdaptive: prefs.fusionMaxStepsAdaptive,
    answerLanguage: prefs.answerLanguage,
    thinkingLanguage: prefs.thinkingLanguage,
    globalAgentsMd: prefs.globalAgentsMd,
    projectAgentsMd: prefs.projectAgentsMd,
    aafEnabled,
    aafMode: prefs.aafMode,
    aafPath: prefs.aafPath,
    ffmpegPath: prefs.ffmpegPath,
    storageMaxGiB: prefs.storageMaxGiB,
    storageAlertAt: prefs.storageAlertAt,
    storageFullPolicy: prefs.storageFullPolicy,
    storageShares: prefs.storageShares,
    cleanTempCache: prefs.cleanTempCache,
    cleanRebuildableIndex: prefs.cleanRebuildableIndex,
    hiddenModels: prefs.hiddenModels,
    modelEfforts: prefs.modelEfforts,
    disabledModelEfforts: prefs.disabledModelEfforts,
    connections: (prefs.connections ?? []).map((c) => ({
      ...c,
      official: Boolean(c.official),
    })),
    sessionOrder: prefs.sessionOrder ?? [],
    coding: prefs.coding,
    shortcuts: prefs.shortcuts,
  };
}

export function mapGoProviders(
  dtos: ProviderSummaryDTO[],
  catalog?: ModelCatalogDTO | null,
): ProviderSummary[] {
  const byProvider = new Map<string, ProviderModelConfig[]>();
  for (const m of catalog?.models ?? []) {
    const list = byProvider.get(m.providerId) ?? [];
    const efforts = (m.efforts ?? []).map((e) => normalizeEffortKey(e)).filter(Boolean);
    const ctxText = formatContextWindowShort(m.contextWindow);
    list.push({
      id: m.id,
      nativeId: m.nativeId || undefined,
      label: m.displayName || m.nativeId || m.id,
      contextWindow: m.contextWindow || 0,
      maxOutput: m.maxOutput || 0,
      efforts: efforts.length > 0 ? efforts : undefined,
      availableEfforts: efforts.length > 0 ? efforts : undefined,
      defaultReasoning: normalizeEffortKey(m.defaultEffort),
      supportsImages: m.images,
      note: ctxText ? `${ctxText} ctx` : undefined,
    });
    byProvider.set(m.providerId, list);
  }

  const resolveCatalogKey = (p: ProviderSummaryDTO): string => {
    if (p.id === "oauth-chatgpt") return "gpt";
    if (p.id === "oauth-grok") return "grok";
    if (p.id.startsWith("acp-")) return p.id.slice(4);
    return p.id;
  };

  return dtos.map((p) => {
    const kind: ProviderSummary["kind"] =
      p.authKind === "oauth" ? "oauth" : p.authKind === "acp" ? "acp" : "byok";
    const status: ProviderSummary["status"] =
      p.status === "connected"
        ? "connected"
        : p.status === "error"
          ? "error"
          : p.status === "missing"
            ? "missing"
            : "ready";
    const catalogKey = resolveCatalogKey(p);
    const catalogModels = byProvider.get(p.id) ?? byProvider.get(catalogKey) ?? [];
    const catalogById = new Map<string, ProviderModelConfig>();
    for (const cm of catalogModels) {
      catalogById.set(cm.id, cm);
      catalogById.set(cm.label, cm);
    }

    const explicitConfigs: ProviderModelConfig[] = (p.modelConfigs ?? []).map((mc) => {
      const enriched = catalogById.get(mc.id) ?? catalogById.get(mc.label);
      const rawEfforts = (mc.efforts && mc.efforts.length > 0 ? mc.efforts : enriched?.efforts) ?? [];
      const efforts = rawEfforts.map((e) => normalizeEffortKey(e)).filter(Boolean);
      const rawAvail =
        mc.availableEfforts && mc.availableEfforts.length > 0
          ? mc.availableEfforts
          : enriched?.availableEfforts ?? efforts;
      const availableEfforts = rawAvail.map((e) => normalizeEffortKey(e)).filter(Boolean);
      const ctxWin = mc.contextWindow || enriched?.contextWindow || 0;
      const ctxText = formatContextWindowShort(ctxWin);
      const rawLabel = mc.label?.trim() || "";
      const cleanLabel =
        rawLabel && !WIRE_PREFIX_RE.test(rawLabel)
          ? rawLabel
          : prettifyNativeModelName(stripModelWirePrefix(mc.id), rawLabel);
      return {
        id: mc.id,
        nativeId: mc.nativeId || enriched?.nativeId || undefined,
        label: cleanLabel || mc.id,
        contextWindow: ctxWin,
        maxOutput: mc.maxOutput || enriched?.maxOutput || 0,
        efforts: efforts.length > 0 ? efforts : undefined,
        availableEfforts: availableEfforts.length > 0 ? availableEfforts : undefined,
        defaultReasoning: normalizeEffortKey(mc.defaultReasoning || enriched?.defaultReasoning),
        supportsImages: mc.supportsImages,
        note: ctxText ? `${ctxText} ctx` : undefined,
      };
    });

    const fallbackModels: ProviderModelConfig[] = (p.models ?? []).map((name) => {
      const enriched = catalogById.get(name);
      if (enriched) return enriched;
      return {
        id: name,
        label: name,
        contextWindow: 0,
        maxOutput: 0,
        defaultReasoning: "",
        supportsImages: true,
      };
    });

    const models =
      explicitConfigs.length > 0
        ? explicitConfigs
        : status === "connected" && catalogModels.length > 0
          ? catalogModels
          : fallbackModels;

    let detail = "";
    if (status === "error") {
      const errBrief = p.errorText?.trim();
      if (kind === "oauth") {
        detail = errBrief
          ? `Unreachable · ${errBrief}`
          : "OAuth unreachable or expired — check network or sign in again";
      } else if (kind === "acp") {
        detail = errBrief ? `ACP probe failed · ${errBrief}` : "ACP CLI unreachable";
      } else {
        detail = errBrief ? `Connection failed · ${errBrief}` : `${p.baseUrl || "API"} unreachable`;
      }
    } else if (kind === "oauth") {
      detail = p.signedIn
        ? `Signed in${p.accountEmail ? ` · ${p.accountEmail}` : ""} · OAuth active`
        : "Not signed in — click OAuth Sign In to connect";
    } else if (kind === "acp") {
      detail =
        status === "connected"
          ? p.keyHint || "Local ACP CLI detected"
          : "Not found on PATH or default install paths — configure in External Programs";
    } else {
      detail = [p.baseUrl, p.keyHint ? `Key: ${p.keyHint}` : p.keyMode === "protected" ? "Encrypted" : ""]
        .filter(Boolean)
        .join(" · ");
    }

    return {
      id: p.id,
      name: p.name,
      kind,
      apiProtocol: p.apiProtocol as ProviderSummary["apiProtocol"],
      keyMode: p.keyMode as ProviderSummary["keyMode"],
      keyHint: p.keyHint,
      status,
      detail: detail || p.backend,
      errorText: p.errorText || undefined,
      signedIn: Boolean(p.signedIn),
      baseUrl: p.baseUrl,
      signedInAccount: p.accountEmail,
      userCode: p.userCode,
      verifyUrl: p.verifyUrl,
      modelsCount: models.length,
      enabled: p.enabled,
      models,
    };
  });
}

export function mapGoProjectFiles(
  projectName: string,
  nodes: FileTreeNodeDTO[],
): WorkspaceFile[] {
  return nodes
    .filter((n) => n.kind !== "dir" && n.kind !== "folder")
    .map((n) => ({
      path: `${projectName}/${n.path}`,
      name: n.name,
      project: projectName,
      kind: "file" as const,
      lang: normalizeFileLang(n.lang, n.name),
      added: n.added ?? 0,
      removed: n.removed ?? 0,
      content: "",
      originalContent: "",
    }));
}

const GOAL_CMD_RE = /^\/goal(?:\s+([\s\S]*))?$/i;

export function parseGoalCommand(raw: string): { isGoal: boolean; goalText: string } {
  const trimmed = (raw ?? "").trim();
  const m = GOAL_CMD_RE.exec(trimmed);
  if (!m) return { isGoal: false, goalText: raw };
  return { isGoal: true, goalText: (m[1] ?? "").trim() };
}

export type InlineThinkSegment =
  | { kind: "text"; content: string }
  | { kind: "thought"; content: string; open: boolean };

const INLINE_OPEN_TAG_RE = /^<(think|thinking|thought)>/i;

// parseInlineThinkSegments splits prose and <think>/<thinking>/<thought> tags while ignoring tags
// inside fenced code blocks (``` / ~~~) and inline backtick code spans (`...`).
export function parseInlineThinkSegments(raw: string): InlineThinkSegment[] {
  if (!raw) return [];
  const out: InlineThinkSegment[] = [];
  let visibleBuf = "";
  let i = 0;
  const n = raw.length;
  let fenceChar = "";
  let fenceLen = 0;

  const flushVisible = () => {
    if (!visibleBuf) return;
    const prev = out[out.length - 1];
    if (prev && prev.kind === "text") {
      prev.content += visibleBuf;
    } else {
      out.push({ kind: "text", content: visibleBuf });
    }
    visibleBuf = "";
  };

  while (i < n) {
    // Track fenced code blocks at line starts (up to 3 leading spaces, 3+ backticks or tildes).
    const atLineStart = i === 0 || raw[i - 1] === "\n";
    if (atLineStart) {
      let sp = i;
      while (sp < n && sp - i < 3 && raw[sp] === " ") sp++;
      const ch = raw[sp];
      if (ch === "`" || ch === "~") {
        let runEnd = sp;
        while (runEnd < n && raw[runEnd] === ch) runEnd++;
        const runLen = runEnd - sp;
        if (runLen >= 3) {
          let lineEnd = raw.indexOf("\n", runEnd);
          if (lineEnd === -1) lineEnd = n;
          else lineEnd += 1;
          if (!fenceChar) {
            // Opening fence: backtick fences cannot contain backticks in the info string.
            const infoStr = raw.slice(runEnd, lineEnd);
            if (ch === "~" || !infoStr.includes("`")) {
              fenceChar = ch;
              fenceLen = runLen;
              visibleBuf += raw.slice(i, lineEnd);
              i = lineEnd;
              continue;
            }
          } else if (ch === fenceChar && runLen >= fenceLen) {
            const rest = raw.slice(runEnd, lineEnd).trim();
            if (rest === "") {
              fenceChar = "";
              fenceLen = 0;
              visibleBuf += raw.slice(i, lineEnd);
              i = lineEnd;
              continue;
            }
          }
        }
      }
    }

    if (fenceChar) {
      let lineEnd = raw.indexOf("\n", i);
      if (lineEnd === -1) lineEnd = n;
      else lineEnd += 1;
      visibleBuf += raw.slice(i, lineEnd);
      i = lineEnd;
      continue;
    }

    // Skip inline backtick code spans (exact matching run length; unclosed spans while streaming
    // consume through EOF so partial `` `<think> `` never opens a phantom thinking pill).
    if (raw[i] === "`") {
      let tickEnd = i;
      while (tickEnd < n && raw[tickEnd] === "`") tickEnd++;
      const tickLen = tickEnd - i;
      let j = tickEnd;
      let foundClose = -1;
      while (j < n) {
        if (raw[j] === "`") {
          let closeEnd = j;
          while (closeEnd < n && raw[closeEnd] === "`") closeEnd++;
          if (closeEnd - j === tickLen) {
            foundClose = closeEnd;
            break;
          }
          j = closeEnd;
        } else {
          j++;
        }
      }
      if (foundClose !== -1) {
        visibleBuf += raw.slice(i, foundClose);
        i = foundClose;
      } else {
        visibleBuf += raw.slice(i);
        i = n;
      }
      continue;
    }

    if (raw[i] === "<") {
      const m = INLINE_OPEN_TAG_RE.exec(raw.slice(i));
      if (m) {
        flushVisible();
        const tag = m[1]!;
        const innerStart = i + m[0].length;
        const closeRe = new RegExp(`</${tag}>`, "i");
        const tailSlice = raw.slice(innerStart);
        const closeMatch = closeRe.exec(tailSlice);
        if (closeMatch) {
          const inner = tailSlice.slice(0, closeMatch.index).trim();
          if (inner) {
            out.push({ kind: "thought", content: inner, open: false });
          }
          i = innerStart + closeMatch.index + closeMatch[0].length;
          continue;
        }
        const inner = tailSlice.trim();
        out.push({ kind: "thought", content: inner, open: true });
        i = n;
        break;
      }
    }

    visibleBuf += raw[i];
    i++;
  }
  flushVisible();
  return out;
}

export function splitInlineThinkTags(raw: string): {
  thoughts: string[];
  visible: string;
  inOpenThink: boolean;
} {
  if (!raw) return { thoughts: [], visible: "", inOpenThink: false };
  const segs = parseInlineThinkSegments(raw);
  const thoughts: string[] = [];
  const visibleParts: string[] = [];
  let inOpenThink = false;
  for (const seg of segs) {
    if (seg.kind === "thought") {
      if (seg.open) inOpenThink = true;
      if (seg.content) thoughts.push(seg.content);
    } else {
      visibleParts.push(seg.content);
    }
  }
  return {
    thoughts,
    visible: visibleParts.join("").replace(/^\s+/, ""),
    inOpenThink,
  };
}

export const ACTIVITY_CATEGORY_ORDER: ActivityCategory[] = [
  "read",
  "edit",
  "command",
  "plan",
  "ask",
  "memory",
  "other",
];

const ACTIVITY_CATEGORY_LABELS: Record<ActivityCategory, { zh: string; en: string }> = {
  read: { zh: "读取", en: "Read" },
  edit: { zh: "编辑", en: "Edit" },
  command: { zh: "命令", en: "Command" },
  plan: { zh: "计划", en: "Plan" },
  ask: { zh: "提问", en: "Ask" },
  memory: { zh: "记忆", en: "Memory" },
  other: { zh: "其他", en: "Other" },
};

export function formatActivityCategoryLabel(cat: ActivityCategory, lang: LanguageCode): string {
  const entry = ACTIVITY_CATEGORY_LABELS[cat] ?? ACTIVITY_CATEGORY_LABELS.other;
  return lang === "zh-CN" ? entry.zh : entry.en;
}

export function formatActivityPayload(val: unknown): string {
  if (val === null || val === undefined) return "";
  let out = "";
  if (typeof val === "string") {
    const trimmed = val.trim();
    if (!trimmed || trimmed === "null" || trimmed === "{}" || trimmed === "[]" || trimmed === '""') {
      return "";
    }
    if (trimmed.startsWith("{") || trimmed.startsWith("[")) {
      try {
        const parsed = JSON.parse(trimmed);
        const pretty = JSON.stringify(parsed, null, 2);
        if (pretty && pretty !== "{}" && pretty !== "[]") {
          out = pretty;
        }
      } catch {
        out = trimmed;
      }
    } else {
      out = trimmed;
    }
  } else {
    try {
      const pretty = JSON.stringify(val, null, 2);
      if (pretty && pretty !== "null" && pretty !== "{}" && pretty !== "[]") {
        out = pretty;
      }
    } catch {
      out = String(val);
    }
  }
  if (out.length > 12000) {
    return `${out.slice(0, 12000)}\n… (truncated)`;
  }
  return out;
}

export function normalizeActivityToolStatus(
  rawStatus: string,
  eventKind?: number,
): ActivityStep["status"] {
  const s = (rawStatus || "").trim().toLowerCase();
  if (s === "completed" || s === "done" || s === "succeeded" || s === "success" || s === "ok") {
    return "done";
  }
  if (s === "failed" || s === "error" || s === "errored") {
    return "error";
  }
  if (s === "cancelled" || s === "canceled" || s === "aborted" || s === "denied" || s === "rejected") {
    return "cancelled";
  }
  if (s === "awaiting_permission" || s === "waiting_permission" || s === "permission") {
    return "awaiting_permission";
  }
  if (s === "pending" || s === "queued") {
    return "pending";
  }
  if (!s && eventKind === WITTY_KIND.MODEL_TOOL_DONE) {
    return "done";
  }
  return "running";
}

export function classifyToolActivity(
  rawName: string,
  rawTitle: string,
): { category: ActivityCategory; name: string; title: string } {
  const nameRaw = (rawName || "").trim();
  const titleRaw = (rawTitle || "").trim();
  const nameLower = nameRaw.toLowerCase();
  const titleLower = titleRaw.toLowerCase();
  const runMatch = /^run\s+([a-z0-9_.:/-]+)/i.exec(titleRaw);
  const runToken = (runMatch?.[1] ?? "").toLowerCase();
  const sig = `${nameLower} ${runToken}`.trim();

  // Memory tools
  if (
    sig.includes("memory_") ||
    sig.includes("wittycode-memory") ||
    sig.includes("wittyworkgo-memory") ||
    nameLower === "memory"
  ) {
    const cleanTitle = runMatch ? titleRaw.replace(/^run\s+/i, "").trim() : titleRaw;
    return { category: "memory", name: runToken || nameRaw || "memory", title: cleanTitle };
  }

  // Plan / steps / focus / todo tools
  if (
    /(?:^|\b)(todowrite|todo|update_steps|update_focus|plan_init|task_budget|exitspecmode|plan)(?:\b|$)/.test(
      sig,
    ) ||
    /^(?:plan|update_steps|update_focus|todowrite)\b/.test(titleLower)
  ) {
    const cleanTitle = runMatch ? titleRaw.replace(/^run\s+/i, "").trim() : titleRaw;
    return { category: "plan", name: runToken || nameRaw || "plan", title: cleanTitle };
  }

  // Ask / user question tools
  if (/(?:^|\b)(askuser|ask_question|ask_user|elicitation)(?:\b|$)/.test(sig)) {
    const cleanTitle = runMatch ? titleRaw.replace(/^run\s+/i, "").trim() : titleRaw;
    return { category: "ask", name: runToken || nameRaw || "ask", title: cleanTitle };
  }

  // Sub-agent / workflow delegation
  if (
    /(?:^|\b)(task|invoke_subagent|define_subagent|manage_subagents|subagent|swarm|run_workflow)(?:\b|$)/.test(
      sig,
    )
  ) {
    const cleanTitle = runMatch ? titleRaw.replace(/^run\s+/i, "").trim() : titleRaw;
    return { category: "other", name: "Task", title: cleanTitle };
  }

  // Read / Search / Glob / List / Web tools
  if (
    /(?:^|\b)(read|read_file|readfile|view_file|read_resource|readoutput|read_output|grep|grep_search|search|glob|find_by_name|find_files|ls|list_dir|list_files|list_resources|websearch|search_web|web_search|fetch|fetchurl|fetch_url|read_url_content)(?:\b|$)/.test(
      sig,
    ) ||
    /^file\s+/i.test(titleRaw)
  ) {
    let canonicalName = runToken || nameRaw || "Read";
    if (/^file\s+/i.test(titleRaw) && (!nameLower || nameLower === "read" || nameLower === "other")) {
      canonicalName = "Read";
    }
    const cleanTitle = /^file\s+/i.test(titleRaw)
      ? titleRaw.replace(/^file\s+/i, "").trim()
      : runMatch
        ? titleRaw.replace(/^run\s+/i, "").trim()
        : titleRaw;
    return { category: "read", name: canonicalName, title: cleanTitle };
  }

  // Edit / Write / Create / Patch / Delete tools
  if (
    /(?:^|\b)(edit|edit_file|multiedit|multi_replace_file_content|replace_file_content|write|write_file|write_to_file|create|applypatch|apply_patch|patch|delete|move)(?:\b|$)/.test(
      sig,
    ) ||
    /^(?:edit|write|create|patch)\s+/i.test(titleRaw)
  ) {
    const cleanTitle = runMatch ? titleRaw.replace(/^run\s+/i, "").trim() : titleRaw;
    return { category: "edit", name: runToken || nameRaw || "Edit", title: cleanTitle };
  }

  // Shell / terminal / command execution
  if (
    /(?:^|\b)(execute|exec|bash|shell|terminal|run_command|command|powershell|pwsh|cmd)(?:\b|$)/.test(
      sig,
    ) ||
    /^(?:set-location|get-childitem|get-content|git|go|npm|npx|node|python|cargo|rg|grep|ls|cat|dir)\b/i.test(
      titleRaw,
    )
  ) {
    return { category: "command", name: "Execute", title: titleRaw };
  }

  const cleanTitle = runMatch ? titleRaw.replace(/^run\s+/i, "").trim() : titleRaw;
  return {
    category: "other",
    name: runToken || (nameLower && nameLower !== "other" ? nameRaw : "Tool"),
    title: cleanTitle || nameRaw || "Tool",
  };
}

export function formatActivityToolLabel(
  step: Pick<ActivityStep, "kind" | "name" | "category">,
  lang: LanguageCode,
): string {
  const zh = lang === "zh-CN";
  if (step.kind === "thinking") return zh ? "思考" : "Thinking";
  const raw = (step.name || "").trim();
  const low = raw.toLowerCase();
  if (low === "read" || low === "read_file" || low === "view_file" || low === "read_resource") {
    return zh ? "读取" : "Read";
  }
  if (low === "readoutput" || low === "read_output") return zh ? "读取输出" : "Read Output";
  if (low === "ls" || low === "list_dir" || low === "list_files" || low === "list_resources") {
    return zh ? "列目录" : "List";
  }
  if (low === "glob" || low === "find_by_name" || low === "find_files") {
    return zh ? "找文件" : "Glob";
  }
  if (low === "grep" || low === "grep_search" || low === "search") {
    return zh ? "搜索" : "Search";
  }
  if (low === "execute" || low === "exec" || low === "bash" || low === "shell" || low === "run_command" || low === "command") {
    return zh ? "命令" : "Command";
  }
  if (low === "edit" || low === "edit_file" || low === "replace_file_content") {
    return zh ? "编辑" : "Edit";
  }
  if (low === "multiedit" || low === "multi_replace_file_content") {
    return zh ? "多处编辑" : "Multi-Edit";
  }
  if (low === "create" || low === "write" || low === "write_file" || low === "write_to_file") {
    return zh ? "创建" : "Write";
  }
  if (low === "applypatch" || low === "apply_patch" || low === "patch") {
    return zh ? "补丁" : "Patch";
  }
  if (low === "todowrite" || low === "update_steps" || low === "plan" || low === "plan_init" || low === "task_budget") {
    return zh ? "计划" : "Plan";
  }
  if (low === "update_focus") return zh ? "状态" : "Focus";
  if (low === "exitspecmode") return zh ? "提交方案" : "Submit Plan";
  if (low === "askuser" || low === "ask_question" || low === "ask_user" || low === "elicitation") {
    return zh ? "提问" : "Ask";
  }
  if (low === "websearch" || low === "search_web" || low === "web_search") {
    return zh ? "网络搜索" : "Web Search";
  }
  if (low === "fetch" || low === "fetchurl" || low === "fetch_url" || low === "read_url_content") {
    return zh ? "抓取网页" : "Fetch";
  }
  if (low === "task" || low === "invoke_subagent" || low === "subagent" || low === "swarm" || low === "run_workflow") {
    return "Sub-Agent";
  }
  if (low === "skill") return zh ? "技能" : "Skill";
  if (low.endsWith("memory_search")) return zh ? "回忆" : "Recall";
  if (low.endsWith("memory_read")) return zh ? "读取记忆" : "Read Memory";
  if (low.endsWith("memory_write")) return zh ? "记住" : "Remember";
  if (low.endsWith("memory_update")) return zh ? "修改记忆" : "Update Memory";
  if (low.endsWith("memory_forget")) return zh ? "忘记" : "Forget";
  if (step.category && step.category !== "other") {
    return formatActivityCategoryLabel(step.category, lang);
  }
  return raw && low !== "tool" && low !== "other" ? raw : zh ? "工具" : "Tool";
}

export function summarizeActivitySteps(
  steps: ActivityStep[] | undefined,
  lang: LanguageCode,
): {
  toolCount: number;
  thinkingCount: number;
  counts: Partial<Record<ActivityCategory, number>>;
  errors: number;
  cancelled: number;
  activeTool?: ActivityStep;
  thinkingNow: boolean;
  summaryText: string;
} {
  const list = steps ?? [];
  const tools = list.filter((e) => e.kind === "tool");
  const counts: Partial<Record<ActivityCategory, number>> = {};
  for (const t of tools) {
    const cat = t.category ?? "other";
    counts[cat] = (counts[cat] ?? 0) + 1;
  }
  const errors = tools.filter((t) => t.status === "error").length;
  const cancelled = tools.filter((t) => t.status === "cancelled").length;
  const thinkingCount = list.filter((e) => e.kind === "thinking").length;
  const activeTool =
    tools.find((t) => t.status === "awaiting_permission") ??
    [...tools].reverse().find((t) => t.status === "running" || t.status === "pending");
  const thinkingNow = list.some((e) => e.kind === "thinking" && e.status === "running");

  const zh = lang === "zh-CN";
  const detail = ACTIVITY_CATEGORY_ORDER.filter((c) => counts[c])
    .map((c) => `${formatActivityCategoryLabel(c, lang)} ${counts[c]}`)
    .join(" · ");

  let summaryText = "";
  if (tools.length > 0) {
    const countPart = zh ? `${tools.length} 步` : tools.length === 1 ? "1 step" : `${tools.length} steps`;
    summaryText = detail ? `${countPart} · ${detail}` : countPart;
  } else if (thinkingCount > 0) {
    summaryText = zh ? "思考" : "Thinking";
  } else {
    summaryText = zh ? "无操作" : "No steps";
  }
  if (errors > 0) {
    summaryText += zh ? ` · ${errors} 个失败` : ` · ${errors} failed`;
  }
  if (cancelled > 0) {
    summaryText += zh ? ` · ${cancelled} 个已取消` : ` · ${cancelled} cancelled`;
  }

  return {
    toolCount: tools.length,
    thinkingCount,
    counts,
    errors,
    cancelled,
    activeTool,
    thinkingNow,
    summaryText,
  };
}

function cloneActivitySteps(steps: ActivityStep[]): ActivityStep[] {
  return steps.map((s) => ({ ...s }));
}

function cloneMessageBlocks(blocks: ChatMessageBlock[]): ChatMessageBlock[] {
  return blocks.map((b) =>
    b.kind === "activity"
      ? { ...b, steps: cloneActivitySteps(b.steps) }
      : { ...b },
  );
}

function finalizeActivitySteps(
  steps: ActivityStep[] | undefined,
  nowMs: number,
  terminalStatus: "done" | "error" | "cancelled" = "done",
): ActivityStep[] | undefined {
  if (!steps || steps.length === 0) return steps;
  return steps.map((step) => {
    if (step.status !== "running" && step.status !== "pending") {
      return step;
    }
    return {
      ...step,
      status: terminalStatus,
      durationMs:
        step.durationMs ?? (step.startedAt ? Math.max(100, nowMs - step.startedAt) : undefined),
    };
  });
}

function finalizeMessageBlocks(
  blocks: ChatMessageBlock[] | undefined,
  nowMs: number,
  terminalStatus: "done" | "error" | "cancelled" = "done",
): ChatMessageBlock[] | undefined {
  if (!blocks || blocks.length === 0) return blocks;
  return blocks.map((b) => {
    if (b.kind !== "activity") return b;
    const finalized = finalizeActivitySteps(b.steps, nowMs, terminalStatus) ?? [];
    return {
      ...b,
      steps: finalized,
      durationMs:
        b.durationMs ?? (b.startedAt ? Math.max(100, nowMs - b.startedAt) : undefined),
    };
  });
}

function flattenTextFromBlocks(blocks: ChatMessageBlock[]): string {
  return blocks
    .filter((b): b is Extract<ChatMessageBlock, { kind: "text" }> => b.kind === "text")
    .map((b) => b.content.trim())
    .filter(Boolean)
    .join("\n\n");
}

function flattenActivityStepsFromBlocks(blocks: ChatMessageBlock[]): ActivityStep[] {
  const out: ActivityStep[] = [];
  for (const b of blocks) {
    if (b.kind === "activity") {
      out.push(...cloneActivitySteps(b.steps));
    }
  }
  return out;
}

function normalizePlanStepState(raw: unknown): PlanStepItem["state"] {
  const s = String(raw ?? "").trim().toLowerCase();
  if (s === "done" || s === "completed" || s === "complete" || s === "finished" || s === "skipped") {
    return "completed";
  }
  if (s === "in_progress" || s === "in-progress" || s === "running" || s === "active" || s === "working") {
    return "in_progress";
  }
  return "pending";
}

export function extractSessionPlanFromTool(
  callId: string,
  rawName: string,
  rawTitle: string,
  rawInput: unknown,
  prevPlan?: SessionPlan,
): SessionPlan | null {
  const sig = `${callId} ${rawName} ${rawTitle}`.toLowerCase();
  const isPlanSignal =
    callId === "acp:plan" ||
    /(?:^|\b)(update_steps|todowrite|todo_write|plan_init|plan)(?:\b|$)/.test(sig);
  if (!isPlanSignal) return null;

  let parsed: unknown = rawInput;
  if (typeof rawInput === "string") {
    const trimmed = rawInput.trim();
    if (!trimmed || (trimmed[0] !== "{" && trimmed[0] !== "[")) return null;
    try {
      parsed = JSON.parse(trimmed);
    } catch {
      return null;
    }
  }
  if (!parsed || typeof parsed !== "object") return null;

  let rawList: unknown[] | null = null;
  let customTitle = "";
  if (Array.isArray(parsed)) {
    rawList = parsed;
  } else {
    const rec = parsed as Record<string, unknown>;
    if (typeof rec.title === "string" && rec.title.trim()) {
      customTitle = rec.title.trim();
    }
    const candidate = rec.steps ?? rec.entries ?? rec.todos ?? rec.items ?? rec.plan;
    if (Array.isArray(candidate)) {
      rawList = candidate;
    }
  }
  if (!rawList || rawList.length === 0) return null;

  const steps: PlanStepItem[] = [];
  rawList.forEach((item, idx) => {
    if (!item || typeof item !== "object") return;
    const obj = item as Record<string, unknown>;
    const text = String(obj.title ?? obj.content ?? obj.text ?? obj.task ?? obj.description ?? "").trim();
    if (!text) return;
    const id = String(obj.id ?? "").trim() || `plan-step-${idx + 1}`;
    const state = normalizePlanStepState(obj.status ?? obj.state);
    const owner = String(obj.owner ?? obj.assignee ?? "").trim() || undefined;
    steps.push({ id, text, state, owner });
  });
  if (steps.length === 0) return null;

  return {
    title: customTitle || prevPlan?.title || "Execution Plan",
    modeActive: true,
    steps,
  };
}

function parseLooseJSONObj(raw: unknown): Record<string, unknown> | null {
  if (!raw) return null;
  if (typeof raw === "object" && !Array.isArray(raw)) {
    return raw as Record<string, unknown>;
  }
  if (typeof raw === "string") {
    const t = raw.trim();
    if (!t.startsWith("{")) return null;
    try {
      const parsed = JSON.parse(t);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>;
      }
    } catch {
      return null;
    }
  }
  return null;
}

function classifySubAgentGroup(modelRaw: string, roleRaw: string, typeRaw: string): AgentSeat["group"] {
  const m = modelRaw.toLowerCase();
  const r = `${roleRaw} ${typeRaw}`.toLowerCase();
  if (/verify|audit|review|security|qa|critic|sampler/.test(r)) {
    return /sampler|pro\b/.test(`${r} ${m}`) ? "quality-samplers" : "verifiers";
  }
  if (m === "pro" || /opus|pro|o1|o3|r1|carbon|neon/.test(m)) {
    return "quality-samplers";
  }
  if (m === "flash_lite" || /lite|mini|haiku|runner|test|bench/.test(`${m} ${r}`)) {
    return "runners";
  }
  if (m === "flash" || /coder|build|impl|fix|dev|edit|write/.test(`${m} ${r}`)) {
    return "coders";
  }
  return "observers";
}

function groupAccentForSubAgent(group: AgentSeat["group"]): string {
  switch (group) {
    case "coders":
      return "#3B82F6";
    case "runners":
      return "#10B981";
    case "quality-samplers":
      return "#8B5CF6";
    case "verifiers":
      return "#F59E0B";
    default:
      return "#06B6D4";
  }
}

function extractConversationID(text: string): string {
  if (!text) return "";
  const m =
    /conversation(?:Id|_id)["']?\s*[:=]\s*["']?([A-Za-z0-9_-]{6,64})/i.exec(text) ||
    /\b([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\b/i.exec(text);
  return m?.[1]?.trim() || "";
}

function makeShortCode(name: string): string {
  const words = name
    .replace(/[^A-Za-z0-9\u4e00-\u9fff]+/g, " ")
    .trim()
    .split(/\s+/)
    .filter(Boolean);
  if (words.length >= 2) {
    return `${words[0]![0] ?? ""}${words[1]![0] ?? ""}`.toUpperCase();
  }
  return name.trim().slice(0, 2).toUpperCase() || "SA";
}

export const NON_SUBAGENT_TOOL_NAMES = new Set([
  "execute",
  "exec",
  "bash",
  "shell",
  "run_command",
  "command",
  "terminal",
  "read",
  "read_file",
  "view_file",
  "edit",
  "edit_file",
  "replace_file_content",
  "multi_replace_file_content",
  "write",
  "write_file",
  "write_to_file",
  "grep",
  "grep_search",
  "glob",
  "find",
  "find_by_name",
  "search",
  "list",
  "list_dir",
  "fetch",
  "http",
  "browser",
  "delete",
]);

const SUBAGENT_INVOKE_TOKENS = new Set([
  "invoke_subagent",
  "subagent",
  "task",
  "run_workflow",
  "swarm",
  "spawn_agent",
]);

export function formatAgentMentionHandle(rawName: string): string {
  const cleaned = (rawName || "")
    .replace(/\([^)]*\)/g, " ")
    .replace(/[^A-Za-z0-9_\u4e00-\u9fff-]+/g, "")
    .trim();
  if (cleaned) return cleaned.slice(0, 32);
  const fallback = (rawName || "").replace(/[^A-Za-z0-9_\u4e00-\u9fff-]+/g, "").trim();
  return (fallback || "Agent").slice(0, 32);
}

function isSuspiciousCommandName(name: string): boolean {
  const trimmed = (name || "").trim();
  if (!trimmed || trimmed.length > 48) return true;
  if (/[|;"'\\/$=`<>]/.test(trimmed)) return true;
  if (/^(get-childitem|set-location|select-string|git\s+|go\s+|npm\s+|powershell|cmd\s+)/i.test(trimmed)) {
    return true;
  }
  return false;
}

type PersonaLineage =
  | "google"
  | "openai"
  | "anthropic"
  | "xai"
  | "hunyuan"
  | "deepseek"
  | "kimi"
  | "glm"
  | "qwen"
  | "seed"
  | "minimax"
  | "llama"
  | "mistral"
  | "perplexity"
  | "wenxin"
  | "doubao";

const PERSONA_CLOSEUP_ASSET: Record<PersonaLineage, string> = {
  google: "./image/iris_closeup.png",
  openai: "./image/gpt_closeup.png",
  anthropic: "./image/claude_closeup.png",
  xai: "./image/grok_closeup.png",
  hunyuan: "./image/hunyuan_closeup.png",
  deepseek: "./image/deepseek_closeup.png",
  kimi: "./image/kimi_closeup.png",
  glm: "./image/glm_closeup.png",
  qwen: "./image/qwen_closeup.png",
  seed: "./image/seed_closeup.png",
  minimax: "./image/minimax_closeup.png",
  llama: "./image/llama_closeup.png",
  mistral: "./image/mistral_closeup.png",
  perplexity: "./image/perplexity_closeup.png",
  wenxin: "./image/wenxin_closeup.png",
  doubao: "./image/doubao_closeup.png",
};

const PERSONA_AAF_PACK_MATCHER: Record<PersonaLineage, RegExp> = {
  google: /iris|gemini|google/i,
  openai: /gpt|openai|codex/i,
  anthropic: /claude|anthropic/i,
  xai: /grok|xai/i,
  hunyuan: /hunyuan|混元|tencent/i,
  deepseek: /deepseek/i,
  kimi: /kimi|moonshot/i,
  glm: /glm|zhipu|chatglm/i,
  qwen: /qwen|tongyi|千问|通义/i,
  seed: /\bseed\b|seed-/i,
  minimax: /minimax/i,
  llama: /(^|[-_\s])llama/i,
  mistral: /mistral|codestral|devstral/i,
  perplexity: /perplexity|sonar/i,
  wenxin: /wenxin|ernie|文心/i,
  doubao: /doubao|豆包/i,
};

function detectPersonaLineage(effective: string): PersonaLineage | null {
  // Stage 1: Explicit model family tokens (wins over generic BYOK gateway prefixes such as "openai-compatible:deepseek-r1").
  if (/(^|[:/._\s-])hunyuan(?=$|[:/._\s\d-])|hunyuan-|混元/.test(effective)) return "hunyuan";
  if (/(^|[:/._\s-])deepseek(?=$|[:/._\s\d-])|deepseek-/.test(effective)) return "deepseek";
  if (/(^|[:/._\s-])kimi(?=$|[:/._\s\d-])|kimi-/.test(effective)) return "kimi";
  if (/(^|[:/._\s-])(glm\d*|chatglm\d*)(?=$|[:/._\s-])|glm-/.test(effective)) return "glm";
  if (/(^|[:/._\s-])(qwen[\d.]*|qwq|qvq)(?=$|[:/._\s-])|qwen-|通义|千问/.test(effective)) return "qwen";
  if (/(^|[:/._\s-])seed(?=$|[:/._\s\d-])|seed-/.test(effective)) return "seed";
  if (/(^|[:/._\s-])(minimax|abab[\d.]*)(?=$|[:/._\s-])|minimax-/.test(effective)) return "minimax";
  if (/(^|[:/._\s-])(llama[\d.]*|meta-llama)(?=$|[:/._\s-])|llama-/.test(effective)) return "llama";
  if (/(^|[:/._\s-])(mistral|mixtral|codestral|devstral|pixtral|magistral)(?=$|[:/._\s\d-])|mistral-/.test(effective)) return "mistral";
  if (/(^|[:/._\s-])(perplexity|sonar)(?=$|[:/._\s-])|sonar-/.test(effective)) return "perplexity";
  if (/(^|[:/._\s-])(ernie[\d.]*|wenxin)(?=$|[:/._\s-])|ernie-|文心/.test(effective)) return "wenxin";
  if (/(^|[:/._\s-])doubao(?=$|[:/._\s-])|doubao-|豆包/.test(effective)) return "doubao";
  if (/(^|[:/._\s-])(claude[\d.]*|sonnet|opus|haiku)(?=$|[:/._\s-])|claude-/.test(effective)) return "anthropic";
  if (/(^|[:/._\s-])grok[\d.]*(?=$|[:/._\s-])|grok-/.test(effective)) return "xai";
  if (/(^|[:/._\s-])(gpt[\d.]*|o[134](?=$|[:/._\s-])|codex|astra|chatgpt)(?=$|[:/._\s-])|gpt-/.test(effective)) return "openai";
  if (/(^|[:/._\s-])(gemini[\d.]*|iris|carbon|neon|helium|hydrogen)(?=$|[:/._\s-])|gemini-/.test(effective)) return "google";

  // Stage 2: Provider / vendor fallback when the model name itself carries no family prefix.
  if (/(^|[:/._\s-])tencent(?=$|[:/._\s-])/.test(effective)) return "hunyuan";
  if (/(^|[:/._\s-])moonshot(?=$|[:/._\s-])/.test(effective)) return "kimi";
  if (/(^|[:/._\s-])(zhipu|z-ai|zai)(?=$|[:/._\s-])/.test(effective)) return "glm";
  if (/(^|[:/._\s-])(alibaba|dashscope|tongyi)(?=$|[:/._\s-])/.test(effective)) return "qwen";
  if (/(^|[:/._\s-])baidu(?=$|[:/._\s-])/.test(effective)) return "wenxin";
  if (/(^|[:/._\s-])(bytedance|volcengine)(?=$|[:/._\s-])/.test(effective)) return "doubao";
  if (/(^|[:/._\s-])anthropic(?=$|[:/._\s-])/.test(effective)) return "anthropic";
  if (/(^|[:/._\s-])xai(?=$|[:/._\s-])/.test(effective)) return "xai";
  if (/(^|[:/._\s-])openai(?=$|[:/._\s-])/.test(effective)) return "openai";
  if (/(^|[:/._\s-])(antigravity|google)(?=$|[:/._\s-])/.test(effective)) return "google";
  return null;
}

export function resolveProviderPersonaAvatar(
  modelId: string,
  effectiveMainModel?: string,
  installedAafPacks?: AafInstalledPackDTO[],
): string {
  const raw = (modelId || "").trim();
  const lowerRaw = raw.toLowerCase();
  const isBareTierOrFusion =
    !raw ||
    lowerRaw === "fusion" ||
    lowerRaw === "inherit" ||
    lowerRaw === "pro" ||
    lowerRaw === "flash" ||
    lowerRaw === "flash_lite" ||
    lowerRaw === "flash-lite" ||
    lowerRaw === "l1" ||
    lowerRaw === "l2" ||
    lowerRaw === "l3";
  const effective = (isBareTierOrFusion ? (effectiveMainModel || raw) : raw).trim().toLowerCase();
  if (!effective) return "";

  const lineage = detectPersonaLineage(effective);
  if (!lineage) return "";

  // Tier 1: Installed local AAF avatar packs (/aaf-pack/<packId>/avatar).
  if (installedAafPacks && installedAafPacks.length > 0) {
    const rx = PERSONA_AAF_PACK_MATCHER[lineage];
    const hit = installedAafPacks.find(
      (p) => Boolean(p.avatarUrl) && (rx.test(p.id) || rx.test(p.name)),
    );
    if (hit?.avatarUrl) {
      return hit.avatarUrl;
    }
  }

  // Tier 2: Built-in canonical AI-tan close-up portraits matching iris_closeup.png art style & orientation.
  return PERSONA_CLOSEUP_ASSET[lineage];
}

function upsertRuntimeSubAgentFromTool(
  prevAgents: AgentSeat[] | undefined,
  params: {
    callId: string;
    rawName: string;
    rawTitle: string;
    rawInput: unknown;
    rawOutput: unknown;
    status: ActivityStep["status"];
    clock: string;
    fallbackModel: string;
    historical?: boolean;
  },
): AgentSeat[] | undefined {
  const seatId = `sub-${params.callId}`;
  const hasExistingSeat = Boolean(prevAgents?.some((a) => a.id === seatId));
  const normName = (params.rawName || "").trim().toLowerCase();
  const titleTrim = (params.rawTitle || "").trim();
  const runToken = /^run\s+([a-z0-9_.:/-]+)/i.exec(titleTrim)?.[1]?.toLowerCase() ?? "";

  // Never misclassify shell commands or file/search tools whose command text happens to mention "subagent"/"task"/"swarm".
  if (!hasExistingSeat && NON_SUBAGENT_TOOL_NAMES.has(normName)) {
    return prevAgents;
  }

  const isInvoke = SUBAGENT_INVOKE_TOKENS.has(normName) || SUBAGENT_INVOKE_TOKENS.has(runToken);
  const isSend = normName === "send_message" || runToken === "send_message";
  const isManage = normName === "manage_subagents" || runToken === "manage_subagents";
  if (!isInvoke && !isSend && !isManage && !hasExistingSeat) {
    return prevAgents;
  }

  const inputObj = parseLooseJSONObj(params.rawInput);
  const outputObj = parseLooseJSONObj(params.rawOutput);
  const outputStr =
    typeof params.rawOutput === "string"
      ? params.rawOutput.trim()
      : outputObj
        ? JSON.stringify(outputObj)
        : "";
  const convId =
    String(outputObj?.conversationId ?? outputObj?.conversation_id ?? "").trim() ||
    extractConversationID(outputStr);

  if (isInvoke && !hasExistingSeat) {
    const hasSubagentKeys = Boolean(
      inputObj &&
        (inputObj.Role !== undefined ||
          inputObj.role !== undefined ||
          inputObj.Prompt !== undefined ||
          inputObj.prompt !== undefined ||
          inputObj.TypeName !== undefined ||
          inputObj.typeName !== undefined ||
          inputObj.subagent_type !== undefined ||
          inputObj.Script !== undefined ||
          inputObj.script !== undefined ||
          inputObj.brief !== undefined ||
          inputObj.Brief !== undefined ||
          inputObj.action !== undefined ||
          inputObj.Action !== undefined ||
          inputObj.tasks !== undefined),
    );
    if (!hasSubagentKeys && !convId) {
      return prevAgents;
    }
  }

  // Drop any legacy polluted seats whose name looks like a raw shell command.
  const list = [...(prevAgents ?? [])].filter((a) => !isSuspiciousCommandName(a.name));

  if (isManage && inputObj) {
    const action = String(inputObj.Action ?? inputObj.action ?? "").toLowerCase();
    if (action === "kill_all" || action === "kill") {
      const targetIds = Array.isArray(inputObj.ConversationIds ?? inputObj.conversationIds)
        ? new Set(
            ((inputObj.ConversationIds ?? inputObj.conversationIds) as unknown[]).map((v) =>
              String(v ?? "").trim(),
            ),
          )
        : null;
      return list.map((ag) => {
        if (action === "kill_all" || (targetIds && ag.conversationId && targetIds.has(ag.conversationId))) {
          const steps: AgentTraceStep[] = [
            ...(ag.steps ?? []),
            {
              id: `step-${params.callId}-kill`,
              time: params.clock,
              kind: "output",
              label: "Stopped",
              detail: action === "kill_all" ? "Stopped by coordinator" : "Terminated cleanly",
            },
          ];
          return { ...ag, status: "idle", activity: "Completed", steps: steps.slice(-12) };
        }
        return ag;
      });
    }
    return prevAgents;
  }

  if (isSend && inputObj) {
    const recipient = String(inputObj.Recipient ?? inputObj.recipient ?? "").trim();
    const msgBody = String(inputObj.Message ?? inputObj.message ?? "").trim();
    if (!recipient) return prevAgents;
    const idx = list.findIndex((a) => a.conversationId === recipient || a.id === `sub-${recipient}`);
    if (idx < 0) return prevAgents;
    const existing = list[idx]!;
    const step: AgentTraceStep = {
      id: `msg-${params.callId}`,
      time: params.clock,
      kind: "tool",
      label: "Message dispatched",
      detail: msgBody.slice(0, 260) || "Follow-up instruction sent",
    };
    const nextSteps = [...(existing.steps ?? []).filter((st) => st.id !== step.id), step].slice(-12);
    list[idx] = {
      ...existing,
      status: params.historical ? "idle" : params.status === "error" ? "error" : "running",
      activity: msgBody ? msgBody.slice(0, 72) : existing.activity,
      steps: nextSteps,
    };
    return list;
  }

  const roleName = String(
    inputObj?.Role ??
      inputObj?.role ??
      inputObj?.name ??
      inputObj?.Name ??
      inputObj?.subagent_type ??
      inputObj?.TypeName ??
      "",
  ).trim();
  const typeName = String(inputObj?.TypeName ?? inputObj?.typeName ?? inputObj?.subagent_type ?? "").trim();
  const promptBrief = String(
    inputObj?.Prompt ??
      inputObj?.prompt ??
      inputObj?.brief ??
      inputObj?.Brief ??
      inputObj?.Description ??
      inputObj?.description ??
      "",
  ).trim();
  const rawModel = String(inputObj?.Model ?? inputObj?.model ?? "").trim();

  const candidateTitleName =
    titleTrim && !/^(run\s+)?(invoke_subagent|task|swarm|run_workflow|tool)$/i.test(titleTrim)
      ? titleTrim.replace(/^(?:Run|Sub-Agent)\s+/i, "").trim()
      : "";
  const safeTitleName = !isSuspiciousCommandName(candidateTitleName) ? candidateTitleName : "";
  const initialDisplayName =
    (!isSuspiciousCommandName(roleName) ? roleName : "") ||
    safeTitleName ||
    (typeName ? `${typeName} Agent` : "Sub-Agent");
  const inferredGroup = classifySubAgentGroup(rawModel || params.fallbackModel, initialDisplayName, typeName);

  // Match exact callId / conversationId first; otherwise reuse an idle historical slot in the same group so Team stays compact.
  let existingIdx = list.findIndex(
    (a) => a.id === seatId || (convId && a.conversationId === convId),
  );
  if (existingIdx < 0 && !params.historical) {
    existingIdx = list.findIndex((a) => a.group === inferredGroup && a.status === "idle");
  }
  const prev = existingIdx >= 0 ? list[existingIdx]! : undefined;
  const resolvedModel = rawModel
    ? rawModel.toLowerCase() === "inherit"
      ? formatTelemetryModelName(params.fallbackModel) || params.fallbackModel || "inherit"
      : rawModel
    : prev?.model || formatTelemetryModelName(params.fallbackModel) || params.fallbackModel || "inherit";

  const displayName =
    (!isSuspiciousCommandName(roleName) ? roleName : "") ||
    prev?.name ||
    safeTitleName ||
    (typeName ? `${typeName} Agent` : "Sub-Agent");
  const group = prev?.group || inferredGroup;
  const accent = groupAccentForSubAgent(group);

  // invoke_subagent is asynchronous: returning a conversationId means the subagent was launched in background,
  // so keep its Team seat in "running" until turn completion/kill/error.
  const isAsyncSpawn =
    normName === "invoke_subagent" ||
    runToken === "invoke_subagent" ||
    normName === "swarm" ||
    runToken === "swarm" ||
    Boolean(convId);
  let nextStatus: AgentSeat["status"];
  if (params.historical) {
    nextStatus = params.status === "error" ? "error" : "idle";
  } else if (params.status === "error") {
    nextStatus = "error";
  } else if (params.status === "cancelled") {
    nextStatus = "idle";
  } else if (params.status === "done") {
    nextStatus = isAsyncSpawn ? "running" : "idle";
  } else {
    nextStatus = "running";
  }

  const nextSteps: AgentTraceStep[] = [...(prev?.steps ?? [])];
  const launchStepId = `launch-${params.callId}`;
  if (promptBrief && !nextSteps.some((st) => st.id === launchStepId)) {
    nextSteps.push({
      id: launchStepId,
      time: params.clock,
      kind: "thought",
      label: typeName ? `Assigned · ${typeName}` : "Task Assigned",
      detail: promptBrief.slice(0, 360),
    });
  }
  if (outputStr) {
    const outStepId = `out-${params.callId}`;
    const outStep: AgentTraceStep = {
      id: outStepId,
      time: params.clock,
      kind: params.status === "error" ? "error" : isAsyncSpawn ? "tool" : "output",
      label:
        params.status === "error"
          ? "Sub-Agent Error"
          : isAsyncSpawn
            ? convId
              ? `Running · ${convId.slice(0, 8)}`
              : "Dispatched in background"
            : "Completed Result",
      detail: outputStr.slice(0, 360),
    };
    const outIdx = nextSteps.findIndex((st) => st.id === outStepId);
    if (outIdx >= 0) nextSteps[outIdx] = outStep;
    else nextSteps.push(outStep);
  }

  const activityLine =
    params.status === "error"
      ? outputStr.slice(0, 72) || "Execution error"
      : promptBrief
        ? promptBrief.replace(/\s+/g, " ").slice(0, 76)
        : prev?.activity || (nextStatus === "running" ? "Running sub-task..." : "Completed");

  const resolvedAvatar = resolveProviderPersonaAvatar(resolvedModel, params.fallbackModel);
  const updated: AgentSeat = {
    id: prev?.id || seatId,
    group,
    name: displayName,
    mentionHandle: formatAgentMentionHandle(displayName),
    shortCode: makeShortCode(displayName),
    roleLabel: typeName || prev?.roleLabel || "Sub-Agent",
    status: nextStatus,
    activity: activityLine,
    model: resolvedModel,
    tokensUsed: prev?.tokensUsed ?? 0,
    brief: promptBrief || prev?.brief || activityLine,
    conversationId: convId || prev?.conversationId,
    steps: nextSteps.slice(-12),
    pack: {
      ...(prev?.pack ?? {
        id: `pack-${seatId}`,
        name: displayName,
        author: "Runtime Sub-Agent",
        accent,
        framing: "half-body" as const,
        alphaBackground: true,
        avatarUrl: resolvedAvatar,
        stageUrl: "",
        stageKind: "image" as const,
        motionLabel: nextStatus === "running" ? "Working" : "Standby",
      }),
      name: displayName,
      avatarUrl: prev?.pack?.avatarUrl || resolvedAvatar,
      motionLabel: nextStatus === "running" ? "Working" : "Standby",
    },
  };

  if (existingIdx >= 0) {
    list[existingIdx] = updated;
  } else {
    list.push(updated);
  }
  return list;
}

function settleRuntimeAgents(
  agents: AgentSeat[] | undefined,
  terminal: "idle" | "error",
): AgentSeat[] | undefined {
  if (!agents || agents.length === 0) return agents;
  let changed = false;
  const next = agents.map((ag) => {
    if (ag.status !== "running" && ag.status !== "asking") return ag;
    changed = true;
    return {
      ...ag,
      status: terminal,
      pack: { ...ag.pack, motionLabel: terminal === "error" ? "Error" : "Standby" },
    };
  });
  return changed ? next : agents;
}

function mapWindowTurnsToMessages(
  sid: string,
  turns: WindowTurnDTO[],
  defaultModel: string,
  avatarUrl: string,
): {
  messages: ChatMessage[];
  activeGoal: { text: string; updatedAt?: string } | null;
  plan?: SessionPlan;
  runtimeAgents?: AgentSeat[];
} {
  const out: ChatMessage[] = [];
  let activeGoal: { text: string; updatedAt?: string } | null = null;
  let latestPlan: SessionPlan | undefined;
  let runtimeAgents: AgentSeat[] | undefined;
  for (const turn of turns) {
    const ts = formatClock(turn.createdAt);
    const userBlocks = turn.userBlocks ?? [];
    const userText = userBlocks
      .filter((b) => b.kind !== "image")
      .map((b) => b.text || "")
      .filter(Boolean)
      .join("\n");
    const userAttachments = userBlocks
      .filter((b) => b.kind === "image" && Boolean(b.dataUrl))
      .map((b, idx) => {
        const mime = b.mimeType || "image/png";
        const ext = mime.split("/")[1]?.replace(/[^a-z0-9]/gi, "") || "png";
        return {
          name: `image-${idx + 1}.${ext}`,
          sizeLabel: "image",
          mimeType: mime,
          dataUrl: b.dataUrl,
        };
      });
    const blocks = turn.assistantBlocks ?? [];
    const hasAssistantReply = blocks.some((b) => (b.text || "").trim().length > 0);
    if (userText || userAttachments.length > 0) {
      const parsedGoal = parseGoalCommand(userText);
      if (parsedGoal.isGoal && parsedGoal.goalText && !hasAssistantReply) {
        activeGoal = { text: parsedGoal.goalText, updatedAt: ts };
      } else if (parsedGoal.isGoal && hasAssistantReply) {
        activeGoal = null;
      }
      out.push({
        id: `${sid}-t${turn.turnSeq}-u`,
        role: "user",
        authorName: "Ryuji",
        timestamp: ts,
        deliveryState: "delivered",
        backendConfirmed: true,
        goalMode: parsedGoal.isGoal || undefined,
        goalState: parsedGoal.isGoal
          ? hasAssistantReply
            ? "completed"
            : "active"
          : undefined,
        content: parsedGoal.isGoal ? parsedGoal.goalText || userText : userText,
        attachments: userAttachments.length > 0 ? userAttachments : undefined,
      });
    }
    const thoughtLines: string[] = [];
    const msgBlocks: ChatMessageBlock[] = [];
    const pushActivityStep = (step: ActivityStep, idx: number) => {
      const tail = msgBlocks[msgBlocks.length - 1];
      if (tail && tail.kind === "activity") {
        tail.steps.push(step);
      } else {
        msgBlocks.push({
          id: `${sid}-t${turn.turnSeq}-act-${idx}`,
          kind: "activity",
          steps: [step],
        });
      }
    };
    const pushTextBlock = (text: string, idx: number) => {
      const clean = text.trim();
      if (!clean) return;
      const tail = msgBlocks[msgBlocks.length - 1];
      if (tail && tail.kind === "text") {
        tail.content = `${tail.content}\n\n${clean}`;
      } else {
        msgBlocks.push({
          id: `${sid}-t${turn.turnSeq}-txt-${idx}`,
          kind: "text",
          content: clean,
        });
      }
    };
    for (let i = 0; i < blocks.length; i++) {
      const b = blocks[i];
      const k = (b.kind || "").toLowerCase();
      const txt = (b.text || "").trim();
      if (k === "reasoning" || k === "thought" || k === "thinking") {
        if (!txt) continue;
        thoughtLines.push(txt);
        pushActivityStep(
          {
            id: `${sid}-t${turn.turnSeq}-think-${i}`,
            kind: "thinking",
            title: "",
            status: "done",
            text: txt,
          },
          i,
        );
      } else if (k === "tool_result") {
        const rawToolName = (b.toolName || "").trim();
        const callId = (b.callId || "").trim();
        const stepStatus: ActivityStep["status"] = b.isError ? "error" : "done";
        const formattedOutput = formatActivityPayload(txt);
        let matchedStep: ActivityStep | null = null;
        if (callId) {
          for (let bi = msgBlocks.length - 1; bi >= 0 && !matchedStep; bi--) {
            const blk = msgBlocks[bi];
            if (blk.kind !== "activity") continue;
            for (let si = blk.steps.length - 1; si >= 0; si--) {
              const st = blk.steps[si];
              if (st.kind === "tool" && st.id === callId) {
                matchedStep = st;
                break;
              }
            }
          }
        }
        if (!matchedStep && rawToolName) {
          for (let bi = msgBlocks.length - 1; bi >= 0 && !matchedStep; bi--) {
            const blk = msgBlocks[bi];
            if (blk.kind !== "activity") continue;
            for (let si = blk.steps.length - 1; si >= 0; si--) {
              const st = blk.steps[si];
              if (st.kind === "tool" && !st.output && st.name === rawToolName) {
                matchedStep = st;
                break;
              }
            }
          }
        }
        if (matchedStep) {
          if (formattedOutput) matchedStep.output = formattedOutput;
          matchedStep.status = stepStatus;
          runtimeAgents = upsertRuntimeSubAgentFromTool(runtimeAgents, {
            callId: matchedStep.id,
            rawName: matchedStep.name || rawToolName,
            rawTitle: matchedStep.title || rawToolName || "Tool",
            rawInput: matchedStep.input,
            rawOutput: txt,
            status: stepStatus,
            clock: ts,
            fallbackModel: turn.modelId || defaultModel,
            historical: true,
          });
        } else {
          const rawTitle = rawToolName || "Tool";
          const classified = classifyToolActivity(rawToolName, rawTitle);
          runtimeAgents = upsertRuntimeSubAgentFromTool(runtimeAgents, {
            callId: callId || `${sid}-t${turn.turnSeq}-tool-${i}`,
            rawName: rawToolName,
            rawTitle,
            rawInput: undefined,
            rawOutput: txt,
            status: stepStatus,
            clock: ts,
            fallbackModel: turn.modelId || defaultModel,
            historical: true,
          });
          if (txt) thoughtLines.push(txt);
          pushActivityStep(
            {
              id: callId || `${sid}-t${turn.turnSeq}-tool-${i}`,
              kind: "tool",
              category: classified.category,
              name: classified.name,
              title: classified.title,
              status: stepStatus,
              output: formattedOutput || undefined,
            },
            i,
          );
        }
      } else if (k.includes("tool")) {
        const rawToolName = (b.toolName || "").trim();
        const parsedArgsObj = parseLooseJSONObj(b.args);
        const argDerivedTitle = parsedArgsObj
          ? String(
              parsedArgsObj._title ??
                parsedArgsObj.title ??
                parsedArgsObj.Path ??
                parsedArgsObj.path ??
                parsedArgsObj.CommandLine ??
                parsedArgsObj.command ??
                parsedArgsObj.query ??
                parsedArgsObj.pattern ??
                "",
            ).trim()
          : "";
        const rawTitle = txt || argDerivedTitle || rawToolName || "Tool";
        const parsedPlan = extractSessionPlanFromTool(
          b.callId || "",
          rawToolName,
          rawTitle,
          b.args,
          latestPlan,
        );
        if (parsedPlan) {
          latestPlan = parsedPlan;
        }
        runtimeAgents = upsertRuntimeSubAgentFromTool(runtimeAgents, {
          callId: b.callId || `${sid}-t${turn.turnSeq}-tool-${i}`,
          rawName: rawToolName,
          rawTitle,
          rawInput: b.args,
          rawOutput: txt,
          status: b.isError ? "error" : "done",
          clock: ts,
          fallbackModel: turn.modelId || defaultModel,
          historical: true,
        });
        const classified = classifyToolActivity(rawToolName, rawTitle);
        // Hide internal _title-only wrapper when formatting display Input so collapsed details stay clean.
        let displayArgsSource: unknown = b.args;
        if (parsedArgsObj && "_title" in parsedArgsObj) {
          const restKeys = Object.keys(parsedArgsObj).filter((key) => key !== "_title");
          if (restKeys.length === 0) {
            displayArgsSource = undefined;
          } else {
            const stripped: Record<string, unknown> = {};
            for (const key of restKeys) stripped[key] = parsedArgsObj[key];
            displayArgsSource = stripped;
          }
        }
        const formattedInput = formatActivityPayload(displayArgsSource);
        if (txt) thoughtLines.push(txt);
        else if (rawTitle && rawTitle !== rawToolName) thoughtLines.push(`↳ ${rawTitle}`);
        else if (rawToolName) thoughtLines.push(`↳ ${rawToolName}`);
        pushActivityStep(
          {
            id: b.callId || `${sid}-t${turn.turnSeq}-tool-${i}`,
            kind: "tool",
            category: classified.category,
            name: classified.name,
            title: classified.title,
            status: b.isError ? "error" : "done",
            input: formattedInput || undefined,
          },
          i,
        );
      } else {
        if (!txt) continue;
        const segs = parseInlineThinkSegments(txt);
        let sawThought = false;
        segs.forEach((seg, sIdx) => {
          if (seg.kind === "thought") {
            sawThought = true;
            if (!seg.content) return;
            thoughtLines.push(seg.content);
            pushActivityStep(
              {
                id: `${sid}-t${turn.turnSeq}-ithink-${i}-${sIdx}`,
                kind: "thinking",
                title: "",
                status: "done",
                text: seg.content,
              },
              i,
            );
          } else {
            const cleaned = sawThought ? seg.content.replace(/^\s+/, "") : seg.content;
            if (cleaned.trim()) {
              pushTextBlock(cleaned, i * 100 + sIdx);
            }
          }
        });
      }
    }
    const assistantText = flattenTextFromBlocks(msgBlocks);
    const flatSteps = flattenActivityStepsFromBlocks(msgBlocks);
    if (assistantText || thoughtLines.length > 0 || flatSteps.length > 0) {
      out.push({
        id: `${sid}-t${turn.turnSeq}-a`,
        role: "assistant",
        authorName: "Iris",
        modelName: turn.modelId || defaultModel,
        avatarUrl,
        timestamp: ts,
        deliveryState: "delivered",
        backendConfirmed: true,
        thoughtTrace: thoughtLines.length > 0 ? thoughtLines : undefined,
        activitySteps: flatSteps.length > 0 ? flatSteps : undefined,
        blocks: msgBlocks.length > 0 ? msgBlocks : undefined,
        content: assistantText,
        tokens: turn.usage?.OutputTokens ?? 0,
      });
    }
  }
  return { messages: out, activeGoal, plan: latestPlan, runtimeAgents };
}

export function mapGoSessionCatalog(
  cat: SessionCatalogDTO,
  order: number,
  projectNameById: Map<string, string>,
  existing?: SessionRecord,
  defaultPermissionMode: PermissionMode = "auto",
): SessionRecord {
  const projectId = (cat.projectId || existing?.projectId || "").trim();
  const projName =
    (projectId && projectNameById.get(projectId)) ||
    existing?.project ||
    "";
  const model = cat.modelId || existing?.model || "";
  const effort = normalizeEffortKey(cat.effort || existing?.effort) || "medium";
  const runState = normalizeRunState(cat.runState);
  const formattedModel = formatTelemetryModelName(model);
  return {
    id: cat.id,
    title: cat.title?.trim() || "New Conversation",
    project: projName,
    projectId: projectId || undefined,
    pinned: Boolean(cat.pinned ?? existing?.pinned),
    archived: Boolean(cat.archived ?? existing?.archived),
    turnCount: cat.turnCount ?? existing?.turnCount ?? 0,
    model,
    effort,
    permissionMode: cat.permissionMode
      ? mapDefaultPermissionToMode(cat.permissionMode)
      : existing?.permissionMode ?? defaultPermissionMode,
    runState,
    updatedAgo: formatRelativeAgo(cat.updatedAt),
    updatedOrder: order,
    subtitle: formattedModel || model,
    contextPercent: existing?.contextPercent ?? 1,
    contextUsedTokens: existing?.contextUsedTokens ?? 0,
    contextWindowTokens: existing?.contextWindowTokens ?? 128000,
    lastTps: existing?.lastTps ?? 0,
    contextTokensLabel: existing?.contextTokensLabel ?? "0% · 0/128K",
    usage: existing?.usage ?? {
      input: 0,
      output: 0,
      cacheWrite: null,
      cacheRead: 0,
      byModel: {},
      modelDetails: {},
    },
    speed: existing?.speed ?? {
      tokensPerSecond: 0,
      outputTokens: 0,
      modelSeconds: 0,
      firstTokenSeconds: null,
      generationTokensPerSecond: null,
    },
    plan: existing?.plan,
    messages: existing?.messages ?? [],
  };
}

export function mapGoSessionDetail(
  detail: SessionDetailDTO,
  projectNameById: Map<string, string>,
  avatarUrl: string,
  existing?: SessionRecord,
  defaultPermissionMode: PermissionMode = "auto",
): SessionRecord {
  const base = mapGoSessionCatalog(
    detail.catalog,
    existing?.updatedOrder ?? 0,
    projectNameById,
    existing,
    defaultPermissionMode,
  );
  const hydrated = mapWindowTurnsToMessages(
    detail.catalog.id,
    detail.window?.turns ?? [],
    base.model,
    avatarUrl,
  );
  const messages = [...hydrated.messages];
  let preservedInflight = false;
  if (detail.pendingTurn?.turn) {
    const pt = detail.pendingTurn;
    const ptHydrated = mapWindowTurnsToMessages(
      `${detail.catalog.id}-hot`,
      [pt.turn],
      pt.turn.modelId || base.model,
      avatarUrl,
    );
    const isCancelled = (pt.turn.status || "").toLowerCase() === "cancelled";
    for (const pm of ptHydrated.messages) {
      if (pm.role === "user") {
        messages.push({ ...pm, deliveryState: "failed", backendConfirmed: false });
      } else {
        messages.push({ ...pm, deliveryState: "failed", failed: true, backendConfirmed: false });
      }
    }
    messages.push({
      id: `pending-${detail.catalog.id}-t${pt.turn.turnSeq}`,
      role: "assistant",
      authorName: "Iris",
      modelName: pt.turn.modelId || base.model,
      avatarUrl,
      timestamp: formatClock(pt.turn.createdAt),
      deliveryState: "failed",
      failed: true,
      content: "",
      specialCard: {
        kind: "error",
        code: isCancelled ? "ERR_TURN_CANCELLED" : "ERR_SESSION_RUNTIME",
        title: isCancelled ? "Turn Interrupted" : "Turn Failed",
        body:
          (pt.turn.errorText || "").trim() ||
          (isCancelled
            ? "This turn was interrupted before completion. Retry in place below."
            : "This turn failed before completion. Retry in place below."),
        hasAttachments: pt.hasAttachments,
        canRetryText: pt.canRetryText,
        pendingTurn: true,
      },
    });
  } else {
    // Preserve any live uncommitted in-flight turn (user bubble + streaming assistant/interaction bubbles)
    // whenever Session.Open runs mid-turn so clicking tabs, switching sessions, or toggling PRO mode
    // can NEVER swallow the in-flight user message or live streaming steps.
    const existingMsgs = existing?.messages ?? [];
    let lastUserIdx = -1;
    for (let i = existingMsgs.length - 1; i >= 0; i--) {
      if (existingMsgs[i].role === "user") {
        lastUserIdx = i;
        break;
      }
    }
    if (lastUserIdx >= 0) {
      const lastUser = existingMsgs[lastUserIdx]!;
      const afterLastUser = existingMsgs.slice(lastUserIdx + 1);
      const hasLiveTail =
        lastUser.deliveryState === "sending" ||
        afterLastUser.some(
          (m) =>
            m.streaming ||
            m.id.startsWith("stream-") ||
            m.id.startsWith("interact-"),
        );
      const isOptimisticUser =
        lastUser.id.startsWith("u-") ||
        lastUser.id.includes("-hot-") ||
        lastUser.deliveryState === "sending";
      const backendInflight =
        Boolean(detail.activeTurn) ||
        base.runState === "working" ||
        base.runState === "asking";
      const detailDidNotCommitNewerTurn =
        (detail.catalog.turnCount ?? 0) <= (existing?.turnCount ?? 0);
      const shouldPreserveExistingTail =
        (backendInflight && (isOptimisticUser || hasLiveTail)) ||
        (!backendInflight &&
          detailDidNotCommitNewerTurn &&
          (lastUser.deliveryState === "sending" ||
            afterLastUser.some((m) => Boolean(m.streaming))));
      if (shouldPreserveExistingTail) {
        messages.push(...existingMsgs.slice(lastUserIdx));
        preservedInflight = true;
      }
    }
    // Fallback when frontend had no local in-flight messages yet (e.g. cold open while Go turn is running):
    // hydrate the running HotCache user turn from Go so the user prompt & attachments remain visible.
    if (!preservedInflight && detail.activeTurn) {
      const actHydrated = mapWindowTurnsToMessages(
        `${detail.catalog.id}-active`,
        [detail.activeTurn],
        detail.activeTurn.modelId || base.model,
        avatarUrl,
      );
      for (const am of actHydrated.messages) {
        if (am.role === "user") {
          messages.push({ ...am, deliveryState: "delivered", backendConfirmed: true });
        } else {
          messages.push({ ...am, streaming: true });
        }
      }
      preservedInflight = true;
    }
  }
  const ledger = detail.usage;
  const totalIn = ledger?.totalInput ?? 0;
  const totalOut = ledger?.totalOutput ?? 0;
  const totalCached = ledger?.totalCached ?? 0;
  const totalCacheWrite = ledger?.totalCacheWrite ?? 0;
  const turns = detail.window?.turns ?? [];
  let latestCtxWin = 0;
  let latestCtxUsed = 0;
  for (let i = turns.length - 1; i >= 0; i--) {
    const tu = turns[i]?.usage;
    if (!tu) continue;
    if (latestCtxWin <= 0 && (tu.ContextWindow ?? 0) > 0) {
      latestCtxWin = tu.ContextWindow ?? 0;
    }
    if (latestCtxUsed <= 0) {
      if ((tu.ContextUsed ?? 0) > 0) {
        latestCtxUsed = tu.ContextUsed ?? 0;
      } else if ((tu.InputTokens ?? 0) + (tu.OutputTokens ?? 0) > 0) {
        latestCtxUsed =
          (tu.InputTokens ?? 0) +
          (tu.CachedTokens ?? 0) +
          (tu.CacheWriteTokens ?? 0) +
          (tu.OutputTokens ?? 0);
      }
    }
    if (latestCtxWin > 0 && latestCtxUsed > 0) break;
  }
  const ledgerTotal = totalIn + totalOut + totalCached + totalCacheWrite;
  const used = latestCtxUsed > 0 ? latestCtxUsed : totalIn + totalOut;
  const win = latestCtxWin > 0 ? latestCtxWin : base.contextWindowTokens || 128000;
  const pct = used > 0 ? Math.min(100, Math.max(1, Math.round((used / win) * 100))) : 0;

  const byModel: Record<string, number> = {};
  const modelDetails: Record<string, TokenBreakdown> = {};
  if (ledger?.byModel && Object.keys(ledger.byModel).length > 0) {
    for (const [mId, stats] of Object.entries(ledger.byModel)) {
      if (!mId.trim() || mId.trim().toLowerCase() === "fusion") continue;
      const mIn = stats.input ?? 0;
      const mOut = stats.output ?? 0;
      const mCached = stats.cached ?? 0;
      const mCW = stats.cacheWrite ?? 0;
      const mTotal = mIn + mOut + mCached + mCW;
      if (mTotal <= 0) continue;
      byModel[mId] = mTotal;
      modelDetails[mId] = {
        input: mIn,
        output: mOut,
        cacheWrite: stats.hasCacheWrite || mCW > 0 ? mCW : null,
        cacheRead: mCached,
      };
    }
  } else if (turns.length > 0) {
    for (const turn of turns) {
      const tu = turn.usage;
      if (!tu) continue;
      const mId = (turn.modelId || base.model || "").trim();
      if (!mId || mId.toLowerCase() === "fusion") continue;
      const mIn = tu.InputTokens ?? 0;
      const mOut = tu.OutputTokens ?? 0;
      const mCached = tu.CachedTokens ?? 0;
      const hasCW = tu.CacheWriteTokens !== null && tu.CacheWriteTokens !== undefined;
      const mCW = hasCW ? (tu.CacheWriteTokens ?? 0) : 0;
      const mTotal = mIn + mOut + mCached + mCW;
      if (mTotal <= 0) continue;
      byModel[mId] = (byModel[mId] ?? 0) + mTotal;
      const prev = modelDetails[mId];
      modelDetails[mId] = {
        input: (prev?.input ?? 0) + mIn,
        output: (prev?.output ?? 0) + mOut,
        cacheWrite: hasCW ? (prev?.cacheWrite ?? 0) + mCW : (prev?.cacheWrite ?? null),
        cacheRead: (prev?.cacheRead ?? 0) + mCached,
      };
    }
  }
  if (
    Object.keys(byModel).length === 0 &&
    ledgerTotal > 0 &&
    base.model &&
    base.model.trim().toLowerCase() !== "fusion"
  ) {
    byModel[base.model] = ledgerTotal;
    modelDetails[base.model] = {
      input: totalIn,
      output: totalOut,
      cacheWrite: ledger?.hasCacheWrite || totalCacheWrite > 0 ? totalCacheWrite : null,
      cacheRead: totalCached,
    };
  }

  const effectiveRunState =
    base.runState === "working" || base.runState === "asking"
      ? base.runState
      : preservedInflight &&
          (existing?.runState === "working" || existing?.runState === "asking")
        ? existing.runState
        : base.runState;

  return {
    ...base,
    runState: effectiveRunState,
    plan: preservedInflight ? (existing?.plan ?? hydrated.plan ?? base.plan) : (hydrated.plan ?? base.plan),
    runtimeAgents: preservedInflight
      ? (existing?.runtimeAgents && existing.runtimeAgents.length > 0
          ? existing.runtimeAgents
          : hydrated.runtimeAgents)
      : (hydrated.runtimeAgents ?? existing?.runtimeAgents),
    activeGoal: preservedInflight
      ? (existing?.activeGoal ?? hydrated.activeGoal ?? null)
      : (hydrated.activeGoal ?? existing?.activeGoal ?? null),
    contextWindowTokens: win,
    contextUsedTokens: used,
    contextPercent: pct,
    contextTokensLabel: `${pct}% · ${Math.round(used / 1000)}K/${Math.round(win / 1000)}K`,
    usage: {
      input: totalIn,
      output: totalOut,
      cacheWrite: ledger?.hasCacheWrite || totalCacheWrite > 0 ? totalCacheWrite : null,
      cacheRead: totalCached,
      byModel,
      modelDetails,
    },
    messages:
      messages.length > 0
        ? messages
        : existing?.messages?.length
          ? existing.messages
          : [],
  };
}

interface LiveTurnTelemetry {
  startedAt: number;
  modelId?: string;
  clientMessageId?: string;
  firstTextAt?: number;
  reasonStartedAt?: number;
  reasonDurationMs?: number;
  streamedTextChars: number;
  streamedReasonChars: number;
  reportedOutTokens: number;
  rawTextBuf: string;
  reasonBuf: string;
  archivedThoughts: string[];
  toolStepMap: Map<string, string>;
  blocks: ChatMessageBlock[];
  activeTextBlockId?: string;
  activeThinkingLoc?: { blockId: string; stepId: string };
  inlineRunStartIdx?: number;
  inlineRunSeq?: number;
  stepIndex: number;
  stepStartedAt: number;
  stepReasonStartedAt?: number;
  stepReasonDurationMs?: number;
  stepAwaitingNewBubble?: boolean;
}

const liveTurnTelemetryMap = new Map<string, LiveTurnTelemetry>();

function createEmptyTelemetry(
  nowMs: number,
  modelId?: string,
  clientMessageId?: string,
): LiveTurnTelemetry {
  return {
    startedAt: nowMs,
    modelId: modelId?.trim() || undefined,
    clientMessageId: clientMessageId?.trim() || undefined,
    streamedTextChars: 0,
    streamedReasonChars: 0,
    reportedOutTokens: 0,
    rawTextBuf: "",
    reasonBuf: "",
    archivedThoughts: [],
    toolStepMap: new Map(),
    blocks: [],
    stepIndex: 0,
    stepStartedAt: nowMs,
  };
}

function beginNextSubStep(tel: LiveTurnTelemetry, nowMs: number): void {
  tel.stepIndex += 1;
  tel.stepStartedAt = nowMs;
  tel.stepReasonStartedAt = undefined;
  tel.stepReasonDurationMs = undefined;
  tel.rawTextBuf = "";
  tel.reasonBuf = "";
  tel.archivedThoughts = [];
  tel.toolStepMap = new Map();
  tel.blocks = [];
  tel.activeTextBlockId = undefined;
  tel.activeThinkingLoc = undefined;
  tel.inlineRunStartIdx = undefined;
  tel.inlineRunSeq = undefined;
  tel.stepAwaitingNewBubble = false;
}

function ensureTailActivityBlock(
  tel: LiveTurnTelemetry,
  nowMs: number,
  seq: number,
  preserveRawTextBuf = false,
): Extract<ChatMessageBlock, { kind: "activity" }> {
  const tail = tel.blocks[tel.blocks.length - 1];
  if (tail && tail.kind === "activity") {
    if (!preserveRawTextBuf) {
      tel.rawTextBuf = "";
      tel.inlineRunStartIdx = undefined;
      tel.inlineRunSeq = undefined;
    }
    return tail;
  }
  // Freeze the current visible text block cleanly in place — NEVER retract or swallow visible text into Thinking!
  tel.activeTextBlockId = undefined;
  if (!preserveRawTextBuf) {
    tel.rawTextBuf = "";
    tel.inlineRunStartIdx = undefined;
    tel.inlineRunSeq = undefined;
  }
  const fresh: Extract<ChatMessageBlock, { kind: "activity" }> = {
    id: `act-${tel.stepIndex}-${seq}`,
    kind: "activity",
    steps: [],
    startedAt: nowMs,
  };
  tel.blocks.push(fresh);
  return fresh;
}

function settleActivityBlockDuration(
  blk: Extract<ChatMessageBlock, { kind: "activity" }>,
  nowMs: number,
): void {
  const hasActive = blk.steps.some(
    (s) => s.status === "running" || s.status === "pending" || s.status === "awaiting_permission",
  );
  if (!hasActive && blk.startedAt) {
    blk.durationMs = Math.max(100, nowMs - blk.startedAt);
  }
}

function closeActiveThinkingStep(tel: LiveTurnTelemetry, nowMs: number): void {
  if (!tel.activeThinkingLoc) return;
  const { blockId, stepId } = tel.activeThinkingLoc;
  const blk = tel.blocks.find(
    (b): b is Extract<ChatMessageBlock, { kind: "activity" }> =>
      b.kind === "activity" && b.id === blockId,
  );
  if (blk) {
    const target = blk.steps.find((e) => e.kind === "thinking" && e.id === stepId);
    if (target) {
      target.status = "done";
      target.durationMs = Math.max(100, nowMs - (target.startedAt ?? nowMs));
    }
    // Keep tail activity block duration open until visible text starts or the bubble freezes/completes.
    const isTailBlock = tel.blocks[tel.blocks.length - 1]?.id === blk.id;
    if (!isTailBlock) {
      settleActivityBlockDuration(blk, nowMs);
    }
  }
  tel.activeThinkingLoc = undefined;
}

function syncInlineTextRunBlocks(
  tel: LiveTurnTelemetry,
  segs: InlineThinkSegment[],
  nowMs: number,
  seq: number,
): void {
  if (tel.inlineRunStartIdx === undefined) {
    tel.inlineRunStartIdx = tel.blocks.length;
    tel.inlineRunSeq = seq;
  }
  const startIdx = tel.inlineRunStartIdx;
  const runSeq = tel.inlineRunSeq ?? seq;
  const prevRun = tel.blocks.slice(startIdx);
  const nextRun: ChatMessageBlock[] = [];
  let sawThought = false;

  for (let i = 0; i < segs.length; i++) {
    const seg = segs[i]!;
    if (seg.kind === "thought") {
      sawThought = true;
      const clean = seg.content.trim();
      const status: ActivityStep["status"] = seg.open ? "running" : "done";
      const blkId = `iact-${tel.stepIndex}-${runSeq}-${i}`;
      const stepId = `ithink-${tel.stepIndex}-${runSeq}-${i}`;
      const prevBlk = prevRun.find(
        (b): b is Extract<ChatMessageBlock, { kind: "activity" }> =>
          b.kind === "activity" && b.id === blkId,
      );
      const prevStep = prevBlk?.steps.find((e) => e.kind === "thinking" && e.id === stepId);
      const startedAt = prevStep?.startedAt ?? prevBlk?.startedAt ?? nowMs;
      const durationMs =
        status === "done"
          ? prevStep?.durationMs ?? Math.max(100, nowMs - startedAt)
          : undefined;
      const steps: ActivityStep[] = clean
        ? [
            {
              id: stepId,
              kind: "thinking",
              title: "",
              status,
              startedAt,
              durationMs,
              text: clean,
            },
          ]
        : [];
      if (steps.length > 0 || seg.open) {
        const hasVisibleAfter = segs
          .slice(i + 1)
          .some((nextSeg) => nextSeg.kind === "text" && nextSeg.content.trim().length > 0);
        const blk: Extract<ChatMessageBlock, { kind: "activity" }> = {
          id: blkId,
          kind: "activity",
          steps,
          startedAt: prevBlk?.startedAt ?? startedAt,
          durationMs:
            status === "done" && hasVisibleAfter
              ? prevBlk?.durationMs ?? durationMs
              : undefined,
        };
        if (steps.length === 0 && seg.open) {
          blk.steps.push({
            id: stepId,
            kind: "thinking",
            title: "",
            status: "running",
            startedAt,
            text: "",
          });
        }
        nextRun.push(blk);
      }
    } else {
      const textContent = sawThought ? seg.content.replace(/^\s+/, "") : seg.content;
      if (!textContent) continue;
      const txtId = `itxt-${tel.stepIndex}-${runSeq}-${i}`;
      nextRun.push({
        id: txtId,
        kind: "text",
        content: textContent,
      });
    }
  }

  tel.blocks.splice(startIdx, tel.blocks.length - startIdx, ...nextRun);
  const tail = tel.blocks[tel.blocks.length - 1];
  tel.activeTextBlockId = tail && tail.kind === "text" ? tail.id : undefined;
}

function findExistingToolInBlocks(
  tel: LiveTurnTelemetry,
  callId: string,
): { blk: Extract<ChatMessageBlock, { kind: "activity" }>; idx: number } | null {
  for (let i = tel.blocks.length - 1; i >= 0; i--) {
    const b = tel.blocks[i];
    if (b.kind !== "activity") continue;
    const idx = b.steps.findIndex((s) => s.kind === "tool" && s.id === callId);
    if (idx >= 0) {
      return { blk: b, idx };
    }
  }
  return null;
}

function freezeStreamingAssistantMessages(
  msgs: ChatMessage[],
  nowMs: number,
  fallbackClock: string,
  tel?: LiveTurnTelemetry,
): ChatMessage[] {
  let changed = false;
  const next = msgs.map((m) => {
    if (m.role !== "assistant" || !m.streaming) return m;
    changed = true;
    const stepDuration =
      m.failed || m.specialCard?.kind === "error"
        ? undefined
        : m.thoughtDurationMs ??
          tel?.stepReasonDurationMs ??
          (m.thoughtStartedAt ? Math.max(100, nowMs - m.thoughtStartedAt) : 100);
    return {
      ...m,
      streaming: false,
      deliveryState: "delivered" as const,
      backendConfirmed: true,
      timestamp: m.timestamp || fallbackClock,
      thoughtDurationMs: stepDuration,
      activitySteps: finalizeActivitySteps(m.activitySteps, nowMs, "done"),
      blocks: finalizeMessageBlocks(m.blocks, nowMs, "done"),
    };
  });
  return changed ? next : msgs;
}

function ensureTurnTelemetry(sid: string, nowMs: number): LiveTurnTelemetry {
  let cur = liveTurnTelemetryMap.get(sid);
  if (!cur) {
    cur = createEmptyTelemetry(nowMs);
    liveTurnTelemetryMap.set(sid, cur);
  }
  return cur;
}

function buildCombinedThoughtTrace(tel: LiveTurnTelemetry, inlineThoughts: string[]): string[] {
  const out: string[] = [];
  for (const t of tel.archivedThoughts) {
    if (t.trim()) out.push(t.trim());
  }
  if (tel.reasonBuf.trim()) {
    out.push(tel.reasonBuf.trim());
  }
  for (const t of inlineThoughts) {
    if (t.trim()) out.push(t.trim());
  }
  for (const step of tel.toolStepMap.values()) {
    if (step.trim()) out.push(step.trim());
  }
  return out;
}

function buildLiveSpeed(tel: LiveTurnTelemetry, outTokens: number, nowMs: number) {
  const modelSec = Math.max(0.05, (nowMs - tel.startedAt) / 1000);
  const ttftSec = tel.firstTextAt
    ? Number(Math.max(0.01, (tel.firstTextAt - tel.startedAt) / 1000).toFixed(2))
    : null;
  const genSec = tel.firstTextAt
    ? Math.max(0.05, (nowMs - tel.firstTextAt) / 1000)
    : modelSec;
  const effectiveOut =
    outTokens > 0
      ? outTokens
      : Math.max(1, Math.round((tel.streamedTextChars + tel.streamedReasonChars) / 3));
  const tps = Number((effectiveOut / modelSec).toFixed(1));
  const genTps = Number((effectiveOut / genSec).toFixed(1));
  return {
    tokensPerSecond: tps,
    outputTokens: effectiveOut,
    modelSeconds: Number(modelSec.toFixed(1)),
    firstTokenSeconds: ttftSec,
    generationTokensPerSecond: genTps,
  };
}

function markLatestSendingUserMessage(
  msgs: ChatMessage[],
  patch: Partial<ChatMessage>,
  preferredId?: string,
): ChatMessage[] {
  let targetIdx = -1;
  if (preferredId) {
    for (let i = msgs.length - 1; i >= 0; i--) {
      const m = msgs[i]!;
      if (m.role === "user" && m.id === preferredId) {
        targetIdx = i;
        break;
      }
    }
  }
  if (targetIdx < 0) {
    for (let i = msgs.length - 1; i >= 0; i--) {
      const m = msgs[i]!;
      // Protect queued Steer bubbles: only strict preferredId === m.id may resolve steeringPending.
      if (m.role === "user" && m.deliveryState === "sending" && !m.steeringPending) {
        targetIdx = i;
        break;
      }
    }
  }
  if (targetIdx < 0) return msgs;
  return msgs.map((m, idx) => (idx === targetIdx ? { ...m, ...patch } : m));
}

function findActiveStreamingAssistantIndex(msgs: ChatMessage[]): number {
  let idx = msgs.length - 1;
  // Skip trailing Steer-queued user bubbles waiting for the old turn's in-flight sub-step to settle.
  while (idx >= 0 && msgs[idx]!.role === "user" && msgs[idx]!.steeringPending) {
    idx--;
  }
  if (idx >= 0 && msgs[idx]!.role === "assistant" && msgs[idx]!.streaming) {
    return idx;
  }
  return -1;
}

export function applyDataWittyFrame(
  sessions: SessionRecord[],
  env: DataWittyEnvelope,
  avatarUrl: string,
): SessionRecord[] {
  const sid = env.sid;
  if (!sid) return sessions;
  const payload = env.payload ?? {};
  const nowMs = Date.now();

  return sessions.map((s) => {
    if (s.id !== sid) return s;

    if (env.kind === WITTY_KIND.SESSION_TURN_START) {
      const turnModelId = String(payload.modelId ?? payload.ModelID ?? "").trim();
      const clientMessageId = String(payload.clientMessageId ?? payload.ClientMessageID ?? "").trim();
      liveTurnTelemetryMap.set(sid, createEmptyTelemetry(nowMs, turnModelId, clientMessageId));
      const msgs = markLatestSendingUserMessage(
        s.messages,
        { steeringPending: false },
        clientMessageId || undefined,
      );
      return { ...s, updatedAgo: "now", messages: msgs };
    }

    if (env.kind === WITTY_KIND.MODEL_STARTED) {
      const prevTel = liveTurnTelemetryMap.get(sid);
      const startedModelId =
        String(payload.modelId ?? payload.ModelID ?? "").trim() || prevTel?.modelId;
      const clientMessageId = prevTel?.clientMessageId;
      liveTurnTelemetryMap.set(sid, createEmptyTelemetry(nowMs, startedModelId, clientMessageId));
      const deliveredClock = formatClock(env.ts);
      const frozen = freezeStreamingAssistantMessages(s.messages, nowMs, deliveredClock);
      const msgs = markLatestSendingUserMessage(
        frozen,
        {
          deliveryState: "delivered",
          steeringPending: false,
          backendConfirmed: true,
          timestamp: deliveredClock,
        },
        clientMessageId,
      );
      return { ...s, runState: "working", updatedAgo: "now", messages: msgs };
    }

    if (env.kind === WITTY_KIND.SESSION_TITLED) {
      const nextTitle = String(payload.title ?? payload.Title ?? "").trim();
      if (!nextTitle) return s;
      return { ...s, title: nextTitle };
    }

    if (env.kind === WITTY_KIND.SESSION_STATE) {
      const nextState = normalizeRunState(String(payload.state ?? ""));
      const lastMsg = s.messages[s.messages.length - 1];
      if (
        nextState === "working" &&
        lastMsg &&
        lastMsg.role === "user" &&
        lastMsg.deliveryState === "sending"
      ) {
        // Hold Working visual state until remote provider emits MODEL_STARTED (DataStarted ACK).
        return s;
      }
      // Do not allow trailing post-turn StateIdle to overwrite "done" or "error" terminal visual state.
      if (nextState === "idle" && (s.runState === "done" || s.runState === "error")) {
        return s;
      }
      return { ...s, runState: nextState };
    }

    if (env.kind === WITTY_KIND.MODEL_REASON_DONE) {
      const tel = ensureTurnTelemetry(sid, nowMs);
      closeActiveThinkingStep(tel, nowMs);
      if (tel.stepReasonStartedAt && !tel.stepReasonDurationMs) {
        tel.stepReasonDurationMs = Math.max(100, nowMs - tel.stepReasonStartedAt);
      }
      if (tel.reasonStartedAt && !tel.reasonDurationMs) {
        tel.reasonDurationMs = Math.max(100, nowMs - tel.reasonStartedAt);
      }
      const nextBlocks = tel.blocks.length > 0 ? cloneMessageBlocks(tel.blocks) : undefined;
      const nextSteps = tel.blocks.length > 0 ? flattenActivityStepsFromBlocks(tel.blocks) : undefined;
      const reasonTargetIdx = findActiveStreamingAssistantIndex(s.messages);
      const msgs = s.messages.map((m, idx) =>
        idx === reasonTargetIdx
          ? {
              ...m,
              thoughtDurationMs:
                tel.stepReasonDurationMs ??
                (m.thoughtStartedAt ? Math.max(100, nowMs - m.thoughtStartedAt) : m.thoughtDurationMs),
              activitySteps: nextSteps && nextSteps.length > 0 ? nextSteps : m.activitySteps,
              blocks: nextBlocks ?? m.blocks,
            }
          : m,
      );
      return { ...s, messages: msgs };
    }

    if (
      env.kind === WITTY_KIND.MODEL_TOOL_BEGUN ||
      env.kind === WITTY_KIND.MODEL_TOOL_DONE ||
      env.kind === WITTY_KIND.MODEL_TOOL_PROGRESS
    ) {
      const tp = (payload.ToolProgress ??
        payload.toolProgress ??
        payload.ToolCall ??
        payload.toolCall ??
        payload) as Record<string, unknown>;
      const callId = String(tp.CallID ?? tp.callId ?? tp.ID ?? tp.id ?? `tool-${env.seq}`);
      const rawName = String(tp.Name ?? tp.name ?? tp.Kind ?? tp.kind ?? "").trim();
      const rawTitle = String(tp.Title ?? tp.title ?? rawName ?? "Tool").trim();
      const rawStatus = String(tp.Status ?? tp.status ?? "").trim();
      const rawInputVal = tp.Input ?? tp.input ?? tp.RawInput ?? tp.rawInput ?? tp.Arguments ?? tp.arguments;
      const extractedPlan = extractSessionPlanFromTool(callId, rawName, rawTitle, rawInputVal, s.plan);

      // Native ACP sessionUpdate="plan" updates the Right Panel Plan checklist without adding synthetic tool rows.
      if (callId === "acp:plan") {
        if (!extractedPlan) return s;
        return { ...s, plan: extractedPlan, updatedAgo: "now" };
      }

      const tel = ensureTurnTelemetry(sid, nowMs);
      const activeStreamIdxBefore = findActiveStreamingAssistantIndex(s.messages);
      const needsNewBubble = Boolean(tel.stepAwaitingNewBubble) || activeStreamIdxBefore < 0;
      if (needsNewBubble) {
        beginNextSubStep(tel, nowMs);
      }
      closeActiveThinkingStep(tel, nowMs);
      tel.stepReasonStartedAt ??= tel.stepStartedAt;
      tel.reasonStartedAt ??= tel.startedAt;
      if (tel.reasonBuf.trim()) {
        tel.archivedThoughts.push(tel.reasonBuf.trim());
        tel.reasonBuf = "";
      }

      const normStatus = normalizeActivityToolStatus(rawStatus, env.kind);
      const formattedInput = formatActivityPayload(rawInputVal);
      const formattedOutput = formatActivityPayload(
        tp.Output ?? tp.output ?? tp.RawOutput ?? tp.rawOutput,
      );
      const stepLabel = rawStatus ? `↳ ${rawTitle} (${rawStatus})` : `↳ ${rawTitle}`;
      tel.toolStepMap.set(callId, stepLabel);

      const isTerminal = normStatus === "done" || normStatus === "error" || normStatus === "cancelled";
      const existingLoc = findExistingToolInBlocks(tel, callId);
      if (existingLoc) {
        const prevStep = existingLoc.blk.steps[existingLoc.idx]!;
        const effectiveName = rawName || prevStep.name || "";
        const effectiveTitle = rawTitle && rawTitle !== "Tool" ? rawTitle : prevStep.title || rawTitle;
        const classified = classifyToolActivity(effectiveName, effectiveTitle);
        const nextDuration = isTerminal
          ? prevStep.durationMs ?? Math.max(100, nowMs - (prevStep.startedAt ?? nowMs))
          : prevStep.durationMs;
        existingLoc.blk.steps[existingLoc.idx] = {
          ...prevStep,
          category: rawName || (rawTitle && rawTitle !== "Tool") ? classified.category : prevStep.category,
          name: rawName ? classified.name : prevStep.name || classified.name,
          title: rawTitle && rawTitle !== "Tool" ? classified.title : prevStep.title || classified.title,
          status: normStatus,
          durationMs: nextDuration,
          input: formattedInput || prevStep.input,
          output: formattedOutput || prevStep.output,
        };
        // Only settle non-tail activity blocks here; the live tail block stays open while the model continues thinking between steps.
        if (tel.blocks[tel.blocks.length - 1]?.id !== existingLoc.blk.id) {
          settleActivityBlockDuration(existingLoc.blk, nowMs);
        }
      } else {
        // New tool call: if visible text was already emitted, keep that text block permanently visible and open a new activity block right below it!
        const actBlk = ensureTailActivityBlock(tel, nowMs, env.seq);
        const classified = classifyToolActivity(rawName, rawTitle);
        actBlk.steps.push({
          id: callId,
          kind: "tool",
          category: classified.category,
          name: classified.name,
          title: classified.title,
          status: normStatus,
          startedAt: nowMs,
          durationMs: isTerminal ? 100 : undefined,
          input: formattedInput || undefined,
          output: formattedOutput || undefined,
        });
        actBlk.durationMs = undefined;
      }

      const combinedTrace = buildCombinedThoughtTrace(tel, []);
      const snapshotBlocks = cloneMessageBlocks(tel.blocks);
      const snapshotSteps = flattenActivityStepsFromBlocks(tel.blocks);
      const combinedText = flattenTextFromBlocks(tel.blocks);
      const clock = formatClock(env.ts);
      const baseMsgs = needsNewBubble
        ? freezeStreamingAssistantMessages(s.messages, nowMs, clock, tel)
        : s.messages;
      const msgs = markLatestSendingUserMessage(
        baseMsgs,
        { deliveryState: "delivered", steeringPending: false, backendConfirmed: true },
        tel.clientMessageId,
      );
      const activeStreamIdx = findActiveStreamingAssistantIndex(msgs);
      if (!needsNewBubble && activeStreamIdx >= 0) {
        const target = msgs[activeStreamIdx]!;
        msgs[activeStreamIdx] = {
          ...target,
          backendConfirmed: true,
          stepIndex: target.stepIndex ?? (tel.stepIndex || 1),
          stepToolCount: tel.toolStepMap.size,
          thoughtStartedAt: target.thoughtStartedAt ?? tel.stepStartedAt,
          thoughtDurationMs: undefined,
          thoughtTrace: combinedTrace,
          activitySteps: snapshotSteps,
          blocks: snapshotBlocks,
          content: combinedText,
        };
      } else {
        msgs.push({
          id: `stream-${sid}-${env.seq}`,
          role: "assistant",
          authorName: "Iris",
          modelName: tel.modelId || s.model,
          avatarUrl,
          timestamp: clock,
          deliveryState: "sending",
          backendConfirmed: true,
          stepIndex: tel.stepIndex || 1,
          stepToolCount: tel.toolStepMap.size,
          thoughtStartedAt: tel.stepStartedAt,
          thoughtTrace: combinedTrace,
          activitySteps: snapshotSteps,
          blocks: snapshotBlocks,
          content: combinedText,
          streaming: true,
        });
      }
      const updatedRuntimeAgents = upsertRuntimeSubAgentFromTool(s.runtimeAgents, {
        callId,
        rawName,
        rawTitle,
        rawInput: rawInputVal,
        rawOutput: tp.Output ?? tp.output ?? tp.RawOutput ?? tp.rawOutput,
        status: normStatus,
        clock,
        fallbackModel: tel.modelId || s.model,
      });
      return {
        ...s,
        plan: extractedPlan ?? s.plan,
        runtimeAgents: updatedRuntimeAgents,
        runState: "working",
        updatedAgo: "now",
        messages: msgs,
      };
    }

    if (env.kind === WITTY_KIND.MODEL_TEXT_DELTA || env.kind === WITTY_KIND.MODEL_REASON_DELTA) {
      const delta = String(payload.Text ?? payload.text ?? "");
      if (!delta) return s;
      const isReason = env.kind === WITTY_KIND.MODEL_REASON_DELTA;
      const tel = ensureTurnTelemetry(sid, nowMs);
      const activeStreamIdxBefore = findActiveStreamingAssistantIndex(s.messages);
      const needsNewBubble = Boolean(tel.stepAwaitingNewBubble) || activeStreamIdxBefore < 0;
      if (needsNewBubble) {
        beginNextSubStep(tel, nowMs);
      }
      if (isReason) {
        tel.stepReasonStartedAt ??= nowMs;
        tel.reasonStartedAt ??= nowMs;
        tel.streamedReasonChars += delta.length;
        tel.reasonBuf += delta;
        const tail = tel.blocks[tel.blocks.length - 1];
        if (
          tel.activeThinkingLoc &&
          tail &&
          tail.kind === "activity" &&
          tail.id === tel.activeThinkingLoc.blockId
        ) {
          const curThink = tail.steps.find(
            (e) => e.kind === "thinking" && e.id === tel.activeThinkingLoc!.stepId,
          );
          if (curThink) {
            curThink.text = `${curThink.text ?? ""}${delta}`;
          }
        } else {
          const actBlk = ensureTailActivityBlock(tel, nowMs, env.seq);
          const thinkId = `think-${tel.stepIndex}-${env.seq}`;
          tel.activeThinkingLoc = { blockId: actBlk.id, stepId: thinkId };
          actBlk.durationMs = undefined;
          actBlk.steps.push({
            id: thinkId,
            kind: "thinking",
            title: "",
            status: "running",
            startedAt: nowMs,
            text: delta,
          });
        }
      } else {
        tel.streamedTextChars += delta.length;
        tel.rawTextBuf += delta;
      }
      const segs = !isReason ? parseInlineThinkSegments(tel.rawTextBuf) : [];
      const hasInlineThink = segs.some((seg) => seg.kind === "thought");
      const split = !isReason
        ? splitInlineThinkTags(tel.rawTextBuf)
        : { thoughts: [], visible: "", inOpenThink: false };
      if (!isReason) {
        if (hasInlineThink) {
          closeActiveThinkingStep(tel, nowMs);
          if (tel.inlineRunStartIdx === undefined && tel.activeTextBlockId) {
            const prevIdx = tel.blocks.findIndex(
              (b) => b.kind === "text" && b.id === tel.activeTextBlockId,
            );
            if (prevIdx >= 0) {
              tel.inlineRunStartIdx = prevIdx;
              tel.inlineRunSeq = env.seq;
            }
          }
          syncInlineTextRunBlocks(tel, segs, nowMs, env.seq);
          if (split.inOpenThink || split.thoughts.length > 0) {
            tel.stepReasonStartedAt ??= nowMs;
            tel.reasonStartedAt ??= nowMs;
          }
          if (!split.inOpenThink && split.visible) {
            tel.firstTextAt ??= nowMs;
            if (tel.stepReasonStartedAt && !tel.stepReasonDurationMs) {
              tel.stepReasonDurationMs = Math.max(100, nowMs - tel.stepReasonStartedAt);
            }
            if (tel.reasonStartedAt && !tel.reasonDurationMs) {
              tel.reasonDurationMs = Math.max(100, nowMs - tel.reasonStartedAt);
            }
          }
        } else if (split.visible) {
          closeActiveThinkingStep(tel, nowMs);
          tel.firstTextAt ??= nowMs;
          if (tel.stepReasonStartedAt && !tel.stepReasonDurationMs) {
            tel.stepReasonDurationMs = Math.max(100, nowMs - tel.stepReasonStartedAt);
          }
          if (tel.reasonStartedAt && !tel.reasonDurationMs) {
            tel.reasonDurationMs = Math.max(100, nowMs - tel.reasonStartedAt);
          }
          const tail = tel.blocks[tel.blocks.length - 1];
          if (tail && tail.kind === "text" && tail.id === tel.activeTextBlockId) {
            tail.content = split.visible;
          } else {
            if (tail && tail.kind === "activity") {
              settleActivityBlockDuration(tail, nowMs);
            }
            if (tel.inlineRunStartIdx === undefined) {
              tel.inlineRunStartIdx = tel.blocks.length;
              tel.inlineRunSeq = env.seq;
            }
            const txtId = `txt-${tel.stepIndex}-${env.seq}`;
            tel.activeTextBlockId = txtId;
            tel.blocks.push({
              id: txtId,
              kind: "text",
              content: split.visible,
            });
          }
        }
      }
      const combinedTrace = buildCombinedThoughtTrace(tel, split.thoughts);
      const snapshotBlocks = tel.blocks.length > 0 ? cloneMessageBlocks(tel.blocks) : undefined;
      const snapshotSteps = tel.blocks.length > 0 ? flattenActivityStepsFromBlocks(tel.blocks) : [];
      const combinedText = flattenTextFromBlocks(tel.blocks);
      const liveSpeed = buildLiveSpeed(tel, tel.reportedOutTokens, nowMs);
      const clock = formatClock(env.ts);
      const baseMsgs = needsNewBubble
        ? freezeStreamingAssistantMessages(s.messages, nowMs, clock, tel)
        : s.messages;
      const msgs = markLatestSendingUserMessage(
        baseMsgs,
        { deliveryState: "delivered", steeringPending: false, backendConfirmed: true },
        tel.clientMessageId,
      );
      const activeStreamIdx = findActiveStreamingAssistantIndex(msgs);
      if (!needsNewBubble && activeStreamIdx >= 0) {
        const target = msgs[activeStreamIdx]!;
        msgs[activeStreamIdx] = {
          ...target,
          backendConfirmed: true,
          stepIndex: target.stepIndex ?? (tel.stepIndex || 1),
          stepToolCount: tel.toolStepMap.size || target.stepToolCount,
          thoughtStartedAt: target.thoughtStartedAt ?? tel.stepReasonStartedAt ?? tel.stepStartedAt,
          thoughtTrace: combinedTrace.length > 0 ? combinedTrace : target.thoughtTrace,
          activitySteps: snapshotSteps.length > 0 ? snapshotSteps : target.activitySteps,
          blocks: snapshotBlocks ?? target.blocks,
          content: combinedText,
          thoughtDurationMs: combinedText ? (target.thoughtDurationMs ?? tel.stepReasonDurationMs) : undefined,
          tokens: liveSpeed.outputTokens,
          tps: liveSpeed.tokensPerSecond,
        };
      } else {
        msgs.push({
          id: `stream-${sid}-${env.seq}`,
          role: "assistant",
          authorName: "Iris",
          modelName: tel.modelId || s.model,
          avatarUrl,
          timestamp: clock,
          deliveryState: "sending",
          backendConfirmed: true,
          stepIndex: tel.stepIndex || 1,
          stepToolCount: tel.toolStepMap.size || undefined,
          thoughtStartedAt: tel.stepReasonStartedAt ?? tel.stepStartedAt,
          thoughtTrace: combinedTrace.length > 0 ? combinedTrace : undefined,
          activitySteps: snapshotSteps.length > 0 ? snapshotSteps : undefined,
          blocks: snapshotBlocks,
          content: combinedText,
          tokens: liveSpeed.outputTokens,
          tps: liveSpeed.tokensPerSecond,
          streaming: true,
        });
      }
      return {
        ...s,
        runState: "working",
        updatedAgo: "now",
        lastTps: liveSpeed.tokensPerSecond,
        speed: liveSpeed,
        messages: msgs,
      };
    }

    if (env.kind === WITTY_KIND.MODEL_USAGE) {
      const usageObj = (payload.Usage ?? payload.usage ?? payload) as Record<string, unknown>;
      const inTok = Number(usageObj.InputTokens ?? usageObj.inputTokens ?? 0);
      const outTok = Number(usageObj.OutputTokens ?? usageObj.outputTokens ?? 0);
      const cachedTok = Number(usageObj.CachedTokens ?? usageObj.cachedTokens ?? 0);
      const rawCW = usageObj.CacheWriteTokens ?? usageObj.cacheWriteTokens;
      const cw = rawCW === null || rawCW === undefined ? null : Number(rawCW);
      const ctxUsed = Number(usageObj.ContextUsed ?? usageObj.contextUsed ?? 0);
      const ctxWin = Number(usageObj.ContextWindow ?? usageObj.contextWindow ?? 0);

      const tel = ensureTurnTelemetry(sid, nowMs);
      if (outTok > 0) {
        tel.reportedOutTokens = outTok;
      }
      const nextSpeed = buildLiveSpeed(tel, outTok, nowMs);
      const nextWindow = ctxWin > 0 ? ctxWin : s.contextWindowTokens || 128000;

      const nextIn = s.usage.input + inTok;
      const nextOut = s.usage.output + outTok;
      const nextCached = s.usage.cacheRead + cachedTok;
      const nextCW = cw !== null ? (s.usage.cacheWrite ?? 0) + cw : s.usage.cacheWrite;
      const callDeltaTotal = inTok + outTok + cachedTok + (cw ?? 0);

      const used =
        ctxUsed > 0
          ? ctxUsed
          : Math.max(s.contextUsedTokens, inTok + cachedTok + (cw ?? 0) + outTok);
      const pct =
        used > 0 ? Math.min(100, Math.max(1, Math.round((used / nextWindow) * 100))) : 0;

      let usageTargetIdx = findActiveStreamingAssistantIndex(s.messages);
      if (usageTargetIdx < 0) {
        let idx = s.messages.length - 1;
        while (idx >= 0 && s.messages[idx]!.role === "user" && s.messages[idx]!.steeringPending) {
          idx--;
        }
        if (idx >= 0 && s.messages[idx]!.role === "assistant") {
          usageTargetIdx = idx;
        }
      }
      const msgs = s.messages.map((m, idx) =>
        idx === usageTargetIdx
          ? {
              ...m,
              tokens: nextSpeed.outputTokens,
              tps: nextSpeed.tokensPerSecond,
            }
          : m,
      );

      // Attribute live usage strictly to the concrete executed model ID (never "Fusion").
      const usageModelKey =
        String(
          payload.ModelID ??
            payload.modelId ??
            usageObj.ModelID ??
            usageObj.modelId ??
            "",
        ).trim() ||
        tel.modelId ||
        (s.model && s.model.trim().toLowerCase() !== "fusion" ? s.model.trim() : "");

      const nextByModel =
        usageModelKey && usageModelKey.toLowerCase() !== "fusion"
          ? {
              ...s.usage.byModel,
              [usageModelKey]: (s.usage.byModel[usageModelKey] ?? 0) + callDeltaTotal,
            }
          : s.usage.byModel;
      const nextModelDetails =
        usageModelKey && usageModelKey.toLowerCase() !== "fusion"
          ? {
              ...s.usage.modelDetails,
              [usageModelKey]: {
                input: (s.usage.modelDetails[usageModelKey]?.input ?? 0) + inTok,
                output: (s.usage.modelDetails[usageModelKey]?.output ?? 0) + outTok,
                cacheWrite:
                  cw !== null
                    ? (s.usage.modelDetails[usageModelKey]?.cacheWrite ?? 0) + cw
                    : (s.usage.modelDetails[usageModelKey]?.cacheWrite ?? null),
                cacheRead: (s.usage.modelDetails[usageModelKey]?.cacheRead ?? 0) + cachedTok,
              },
            }
          : s.usage.modelDetails;

      return {
        ...s,
        contextWindowTokens: nextWindow,
        contextUsedTokens: used,
        contextPercent: pct,
        contextTokensLabel: `${pct}% · ${Math.round(used / 1000)}K/${Math.round(nextWindow / 1000)}K`,
        lastTps: nextSpeed.tokensPerSecond,
        speed: nextSpeed,
        usage: {
          ...s.usage,
          input: nextIn,
          output: nextOut,
          cacheRead: nextCached,
          cacheWrite: nextCW,
          byModel: nextByModel,
          modelDetails: nextModelDetails,
        },
        messages: msgs,
      };
    }

    if (env.kind === WITTY_KIND.SESSION_TURN_DONE || env.kind === WITTY_KIND.MODEL_FINISHED) {
      const tel = liveTurnTelemetryMap.get(sid);
      let finalSpeed = s.speed;
      let finalStepReasonMs = tel?.stepReasonDurationMs;
      if (tel) {
        if (tel.stepReasonStartedAt && !finalStepReasonMs) {
          finalStepReasonMs = Math.max(100, nowMs - tel.stepReasonStartedAt);
        }
        if (tel.reportedOutTokens > 0 || tel.streamedTextChars > 0 || tel.streamedReasonChars > 0) {
          finalSpeed = buildLiveSpeed(tel, tel.reportedOutTokens, nowMs);
        }
        if (env.kind === WITTY_KIND.SESSION_TURN_DONE) {
          liveTurnTelemetryMap.delete(sid);
        }
      }
      const deliveredClock = formatClock(env.ts);
      const stepTurnMs = tel ? Math.max(100, nowMs - tel.stepStartedAt) : undefined;
      const hasSteeredFollowUpPending = s.messages.some(
        (m) => m.role === "user" && (m.steeringPending || m.deliveryState === "sending"),
      );
      return {
        ...s,
        runState: hasSteeredFollowUpPending ? "working" : "done",
        runtimeAgents: settleRuntimeAgents(s.runtimeAgents, "idle"),
        activeGoal: null,
        updatedAgo: "now",
        lastTps: finalSpeed.tokensPerSecond || s.lastTps,
        speed: finalSpeed,
        messages: s.messages.map((m) => {
          if (m.role === "user" && m.goalMode && m.goalState !== "completed") {
            return { ...m, goalState: "completed" as const };
          }
          if (!m.streaming) return m;
          const recoveredContent =
            m.content.trim().length > 0
              ? m.content
              : tel && tel.archivedThoughts.length > 0
                ? tel.archivedThoughts[tel.archivedThoughts.length - 1]
                : m.content;
          const ownElapsedMs = m.thoughtStartedAt
            ? Math.max(100, nowMs - m.thoughtStartedAt)
            : stepTurnMs;
          return {
            ...m,
            content: recoveredContent,
            streaming: false,
            deliveryState: "delivered",
            backendConfirmed: true,
            timestamp: deliveredClock,
            activitySteps: finalizeActivitySteps(m.activitySteps, nowMs, "done"),
            blocks: finalizeMessageBlocks(m.blocks, nowMs, "done"),
            thoughtDurationMs:
              m.failed || m.specialCard?.kind === "error"
                ? undefined
                : m.thoughtDurationMs ??
                  finalStepReasonMs ??
                  (recoveredContent.trim().length > 0 || Boolean(m.thoughtTrace?.length) || Boolean(m.activitySteps?.length)
                    ? ownElapsedMs
                    : undefined),
            tokens: finalSpeed.outputTokens || m.tokens,
            tps: finalSpeed.tokensPerSecond || m.tps,
          };
        }),
      };
    }

    if (env.kind === WITTY_KIND.SYSTEM_ERROR) {
      liveTurnTelemetryMap.delete(sid);
      const msgText = String(payload.message ?? payload.Message ?? "Provider error");
      const lastUser = [...s.messages].reverse().find((m) => m.role === "user");
      const hasAttachments = Boolean(lastUser?.attachments && lastUser.attachments.length > 0);
      const canRetryText = Boolean((lastUser?.content || "").trim().length > 0);
      const isCancelled = /cancel|interrupt/i.test(msgText);
      return {
        ...s,
        runState: isCancelled ? "idle" : "error",
        runtimeAgents: settleRuntimeAgents(s.runtimeAgents, isCancelled ? "idle" : "error"),
        activeGoal: null,
        subtitle: [formatTelemetryModelName(s.model) || s.model, msgText].filter(Boolean).join(" · "),
        messages: [
          ...markLatestSendingUserMessage(
            s.messages.map((m) => {
              if (m.streaming) {
                const term = isCancelled ? "cancelled" : "error";
                return {
                  ...m,
                  streaming: false,
                  failed: true,
                  deliveryState: "failed" as const,
                  thoughtDurationMs: undefined,
                  activitySteps: finalizeActivitySteps(m.activitySteps, nowMs, term),
                  blocks: finalizeMessageBlocks(m.blocks, nowMs, term),
                };
              }
              if (m.role === "user" && m.goalMode && m.goalState === "active") {
                return { ...m, goalState: "failed" as const };
              }
              return m;
            }),
            { deliveryState: "failed", steeringPending: false },
          ),
          {
            id: `err-${sid}-${env.seq}`,
            role: "assistant",
            authorName: "Iris",
            modelName: s.model,
            avatarUrl,
            timestamp: formatClock(env.ts),
            deliveryState: "failed",
            failed: true,
            content: "",
            specialCard: {
              kind: "error",
              code: isCancelled ? "ERR_TURN_CANCELLED" : "ERR_SESSION_RUNTIME",
              title: isCancelled ? "Turn Interrupted" : "Runtime Error",
              body: msgText,
              hasAttachments,
              canRetryText,
              pendingTurn: true,
            },
          },
        ],
      };
    }

    return s;
  });
}

export function applyInteractionEvent(
  sessions: SessionRecord[],
  ev: InteractionEventDTO,
  avatarUrl: string,
): SessionRecord[] {
  const nowMs = Date.now();
  const clock = new Date(nowMs).toTimeString().slice(0, 5);
  return sessions.map((s) => {
    if (s.id !== ev.sid) return s;
    const tel = liveTurnTelemetryMap.get(ev.sid);
    // Freeze any in-flight sub-step bubble immediately so completed steps above an interaction card never stay stuck in "Streaming… / Working…".
    const frozenMsgs = freezeStreamingAssistantMessages(s.messages, nowMs, clock, tel);
    if (tel) {
      tel.stepAwaitingNewBubble = true;
    }
    return {
      ...s,
      runState: "asking",
      messages: [
        ...frozenMsgs,
        {
          id: `interact-${ev.callId}`,
          role: "assistant",
          authorName: "Iris",
          modelName: s.model,
          avatarUrl,
          timestamp: clock,
          content: "",
          specialCard: {
            kind:
              ev.kind === "question"
                ? "asking"
                : ev.kind === "permission"
                  ? "permission"
                  : "approval",
            callId: ev.callId,
            title: ev.title || "Action Confirmation",
            body: ev.detail || "",
            options: (ev.options ?? []).map((o) => ({
              id: o.id,
              label: o.label,
              hint: o.description,
            })),
          },
        },
      ],
    };
  });
}
