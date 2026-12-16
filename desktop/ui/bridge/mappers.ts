// Pure DTO mappers translating Go desktop/service & core/session payloads into React UI state.
import { DEFAULT_RUNTIME_PREFS, resolveAssetUrl } from "./client";
import {
  WITTY_KIND,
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
  ChatMessage,
  InterfaceSettings,
  LanguageCode,
  PermissionMode,
  ProviderModelConfig,
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
  SessionRunState,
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

export function detectPreviewFileKind(pathOrName: string): "code" | "markdown" | "word" | "sheet" | "slides" | "pdf" | "image" {
  const lower = (pathOrName || "").trim().toLowerCase();
  const dot = lower.lastIndexOf(".");
  const ext = dot >= 0 ? lower.slice(dot) : "";
  if (ext === ".docx") return "word";
  if (ext === ".xlsx" || ext === ".xls" || ext === ".csv") return "sheet";
  if (ext === ".pptx") return "slides";
  if (ext === ".pdf") return "pdf";
  if ([".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg"].includes(ext)) return "image";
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

  const matchedProvider = providers.find((p) =>
    p.models.some((m) => m.id === raw || m.label === raw),
  );
  const matchedModel = matchedProvider?.models.find((m) => m.id === raw || m.label === raw);

  if (raw.startsWith("gpt:")) {
    const native = raw.slice(4);
    return `GPT Plan: ${prettifyNativeModelName(native, matchedModel?.label)}`;
  }
  if (raw.startsWith("grok:")) {
    const native = raw.slice(5);
    const short = native.replace(/^grok-/i, "");
    return `Grok: ${short || native}`;
  }
  if (raw.startsWith("acp:")) {
    const rest = raw.slice(4);
    const colon = rest.indexOf(":");
    const profile = (colon >= 0 ? rest.slice(0, colon) : rest).toLowerCase();
    const native = colon >= 0 ? rest.slice(colon + 1) : "";
    const backendLabel =
      profile === "factory"
        ? "Factory"
        : profile === "antigravity"
          ? "Antigravity"
          : profile === "devin"
            ? "Devin"
            : profile.charAt(0).toUpperCase() + profile.slice(1);
    if (!native) {
      return `${backendLabel}: ${matchedModel?.label || "ACP"}`;
    }
    return `${backendLabel}: ${matchedModel?.label || prettifyNativeModelName(native)}`;
  }
  if (raw.startsWith("api:")) {
    const rest = raw.slice(4);
    const colon = rest.indexOf(":");
    const native = colon >= 0 ? rest.slice(colon + 1) : rest;
    const provLabel = matchedProvider?.name?.replace(/\s*\(BYOK\)$/i, "").trim() || "API";
    return `${provLabel}: ${matchedModel?.label || prettifyNativeModelName(native)}`;
  }
  if (matchedProvider) {
    const shortProv = matchedProvider.name
      .replace(/\s*\(OAuth\)$/i, "")
      .replace(/\s*\(ACP\)$/i, "")
      .replace(/^ChatGPT Plan$/i, "GPT Plan")
      .replace(/^Grok Build$/i, "Grok")
      .replace(/^Factory CLI$/i, "Factory")
      .trim();
    return `${shortProv}: ${prettifyNativeModelName(matchedModel?.id ?? raw, matchedModel?.label)}`;
  }
  return prettifyNativeModelName(raw, matchedModel?.label);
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
      dto.defaultPermission === "read-only" || dto.defaultPermission === "full-access"
        ? dto.defaultPermission
        : "workspace-write",
    startupBehavior: dto.startupBehavior === "restore-last" ? "restore-last" : "blank-new",
    lastActiveSessionId: dto.lastActiveSessionId ?? base.lastActiveSessionId ?? "",
    followUpMode: dto.followUpMode === "steer" ? "steer" : "queue",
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
    storageMaxGiB: dto.storageMaxGiB || base.storageMaxGiB,
    storageAlertAt: dto.storageAlertAt || base.storageAlertAt,
    storageFullPolicy: dto.storageFullPolicy === "autoclean" ? "autoclean" : "stop",
    storageShares: dto.storageShares?.history ? dto.storageShares : base.storageShares,
    storageAutoclean: dto.storageAutoclean ?? base.storageAutoclean,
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
    storageMaxGiB: prefs.storageMaxGiB,
    storageAlertAt: prefs.storageAlertAt,
    storageFullPolicy: prefs.storageFullPolicy,
    storageShares: prefs.storageShares,
    storageAutoclean: prefs.storageAutoclean,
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

const THINK_TAG_RE = /<(think|thinking|thought)>([\s\S]*?)<\/\1>/gi;
const OPEN_THINK_RE = /<(think|thinking|thought)>([\s\S]*)$/i;

export function splitInlineThinkTags(raw: string): {
  thoughts: string[];
  visible: string;
  inOpenThink: boolean;
} {
  if (!raw) return { thoughts: [], visible: "", inOpenThink: false };
  const thoughts: string[] = [];
  let rest = raw.replace(THINK_TAG_RE, (_, _tag, inner: string) => {
    const clean = inner.trim();
    if (clean) thoughts.push(clean);
    return "";
  });
  let inOpenThink = false;
  const openMatch = OPEN_THINK_RE.exec(rest);
  if (openMatch) {
    inOpenThink = true;
    const inner = (openMatch[2] ?? "").trim();
    if (inner) thoughts.push(inner);
    rest = rest.slice(0, openMatch.index);
  }
  return {
    thoughts,
    visible: rest.replace(/^\s+/, ""),
    inOpenThink,
  };
}

function mapWindowTurnsToMessages(
  sid: string,
  turns: WindowTurnDTO[],
  defaultModel: string,
  avatarUrl: string,
): { messages: ChatMessage[]; activeGoal: { text: string; updatedAt?: string } | null } {
  const out: ChatMessage[] = [];
  let activeGoal: { text: string; updatedAt?: string } | null = null;
  for (const turn of turns) {
    const ts = formatClock(turn.createdAt);
    const userText = (turn.userBlocks ?? [])
      .map((b) => b.text || "")
      .filter(Boolean)
      .join("\n");
    const blocks = turn.assistantBlocks ?? [];
    const hasAssistantReply = blocks.some((b) => (b.text || "").trim().length > 0);
    if (userText) {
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
      });
    }
    let lastToolIdx = -1;
    for (let i = 0; i < blocks.length; i++) {
      const k = (blocks[i].kind || "").toLowerCase();
      if (k.includes("tool")) lastToolIdx = i;
    }
    const thoughtLines: string[] = [];
    const finalTextParts: string[] = [];
    const preToolTexts: string[] = [];
    for (let i = 0; i < blocks.length; i++) {
      const b = blocks[i];
      const k = (b.kind || "").toLowerCase();
      const txt = (b.text || "").trim();
      if (!txt) continue;
      if (k === "reasoning" || k === "thought" || k === "thinking") {
        thoughtLines.push(txt);
      } else if (k.includes("tool")) {
        thoughtLines.push(txt);
      } else {
        const split = splitInlineThinkTags(txt);
        if (split.thoughts.length > 0) thoughtLines.push(...split.thoughts);
        if (split.visible) {
          if (lastToolIdx >= 0 && i < lastToolIdx) {
            preToolTexts.push(split.visible);
            thoughtLines.push(split.visible);
          } else {
            finalTextParts.push(split.visible);
          }
        }
      }
    }
    const assistantText =
      finalTextParts.length > 0
        ? finalTextParts.join("\n\n")
        : preToolTexts.length > 0
          ? preToolTexts[preToolTexts.length - 1]
          : "";
    if (assistantText || thoughtLines.length > 0) {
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
        content: assistantText,
        tokens: turn.usage?.OutputTokens ?? 0,
      });
    }
  }
  return { messages: out, activeGoal };
}

export function mapGoSessionCatalog(
  cat: SessionCatalogDTO,
  order: number,
  projectNameById: Map<string, string>,
  existing?: SessionRecord,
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
    permissionMode: existing?.permissionMode ?? "auto",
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
): SessionRecord {
  const base = mapGoSessionCatalog(
    detail.catalog,
    existing?.updatedOrder ?? 0,
    projectNameById,
    existing,
  );
  const hydrated = mapWindowTurnsToMessages(
    detail.catalog.id,
    detail.window?.turns ?? [],
    base.model,
    avatarUrl,
  );
  const messages = hydrated.messages;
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

  return {
    ...base,
    activeGoal: hydrated.activeGoal ?? existing?.activeGoal ?? null,
    contextWindowTokens: win,
    contextUsedTokens: used,
    contextPercent: pct,
    contextTokensLabel: `${pct}% · ${Math.round(used / 1000)}K/${Math.round(win / 1000)}K`,
    usage: {
      input: totalIn,
      output: totalOut,
      cacheWrite: totalCacheWrite > 0 ? totalCacheWrite : null,
      cacheRead: totalCached,
      byModel: ledgerTotal > 0 ? { [base.model]: ledgerTotal } : {},
      modelDetails:
        ledgerTotal > 0
          ? {
              [base.model]: {
                input: totalIn,
                output: totalOut,
                cacheWrite: totalCacheWrite > 0 ? totalCacheWrite : null,
                cacheRead: totalCached,
              },
            }
          : {},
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
}

const liveTurnTelemetryMap = new Map<string, LiveTurnTelemetry>();

function createEmptyTelemetry(nowMs: number): LiveTurnTelemetry {
  return {
    startedAt: nowMs,
    streamedTextChars: 0,
    streamedReasonChars: 0,
    reportedOutTokens: 0,
    rawTextBuf: "",
    reasonBuf: "",
    archivedThoughts: [],
    toolStepMap: new Map(),
  };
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
      liveTurnTelemetryMap.set(sid, createEmptyTelemetry(nowMs));
      return { ...s, updatedAgo: "now" };
    }

    if (env.kind === WITTY_KIND.MODEL_STARTED) {
      liveTurnTelemetryMap.set(sid, createEmptyTelemetry(nowMs));
      const deliveredClock = formatClock(env.ts);
      const msgs = s.messages.map((m, idx) =>
        idx === s.messages.length - 1 && m.role === "user" && m.deliveryState === "sending"
          ? { ...m, deliveryState: "delivered" as const, backendConfirmed: true, timestamp: deliveredClock }
          : m,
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
      if (tel.reasonStartedAt && !tel.reasonDurationMs) {
        tel.reasonDurationMs = Math.max(100, nowMs - tel.reasonStartedAt);
      }
      const msgs = s.messages.map((m, idx) =>
        idx === s.messages.length - 1 && m.role === "assistant" && m.streaming
          ? {
              ...m,
              thoughtDurationMs:
                tel.reasonDurationMs ??
                (m.thoughtStartedAt ? Math.max(100, nowMs - m.thoughtStartedAt) : m.thoughtDurationMs),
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
      const tel = ensureTurnTelemetry(sid, nowMs);
      tel.reasonStartedAt ??= tel.startedAt;
      // Fold any intermediate pre-tool commentary (e.g. Claude "I'll check X first...") into hidden ThoughtTrace!
      if (tel.rawTextBuf.trim()) {
        const pre = splitInlineThinkTags(tel.rawTextBuf);
        if (pre.thoughts.length > 0) tel.archivedThoughts.push(...pre.thoughts);
        if (pre.visible.trim()) tel.archivedThoughts.push(pre.visible.trim());
        tel.rawTextBuf = "";
      }
      if (tel.reasonBuf.trim()) {
        tel.archivedThoughts.push(tel.reasonBuf.trim());
        tel.reasonBuf = "";
      }
      const tp = (payload.ToolProgress ??
        payload.toolProgress ??
        payload.ToolCall ??
        payload.toolCall ??
        payload) as Record<string, unknown>;
      const callId = String(tp.CallID ?? tp.callId ?? tp.ID ?? tp.id ?? `tool-${env.seq}`);
      const title = String(tp.Title ?? tp.title ?? tp.Name ?? tp.name ?? "Tool").trim();
      const status = String(tp.Status ?? tp.status ?? "").trim();
      const stepLabel = status ? `↳ ${title} (${status})` : `↳ ${title}`;
      tel.toolStepMap.set(callId, stepLabel);

      const combinedTrace = buildCombinedThoughtTrace(tel, []);
      const msgs = s.messages.map((m, idx) =>
        idx === s.messages.length - 1 && m.role === "user" && m.deliveryState === "sending"
          ? { ...m, deliveryState: "delivered" as const, backendConfirmed: true }
          : m,
      );
      const last = msgs[msgs.length - 1];
      if (last && last.role === "assistant" && last.streaming) {
        msgs[msgs.length - 1] = {
          ...last,
          backendConfirmed: true,
          thoughtStartedAt: last.thoughtStartedAt ?? tel.startedAt,
          thoughtDurationMs: undefined,
          thoughtTrace: combinedTrace,
          content: "",
        };
      } else {
        msgs.push({
          id: `stream-${sid}-${env.seq}`,
          role: "assistant",
          authorName: "Iris",
          modelName: s.model,
          avatarUrl,
          timestamp: formatClock(env.ts),
          deliveryState: "sending",
          backendConfirmed: true,
          thoughtStartedAt: tel.startedAt,
          thoughtTrace: combinedTrace,
          content: "",
          streaming: true,
        });
      }
      return { ...s, runState: "working", updatedAgo: "now", messages: msgs };
    }

    if (env.kind === WITTY_KIND.MODEL_TEXT_DELTA || env.kind === WITTY_KIND.MODEL_REASON_DELTA) {
      const delta = String(payload.Text ?? payload.text ?? "");
      if (!delta) return s;
      const isReason = env.kind === WITTY_KIND.MODEL_REASON_DELTA;
      const tel = ensureTurnTelemetry(sid, nowMs);
      if (isReason) {
        tel.reasonStartedAt ??= nowMs;
        tel.streamedReasonChars += delta.length;
        tel.reasonBuf += delta;
      } else {
        tel.streamedTextChars += delta.length;
        tel.rawTextBuf += delta;
      }
      const split = splitInlineThinkTags(tel.rawTextBuf);
      const visibleContent = split.visible;
      if (!isReason && visibleContent && !split.inOpenThink) {
        tel.firstTextAt ??= nowMs;
        if (tel.reasonStartedAt && !tel.reasonDurationMs) {
          tel.reasonDurationMs = Math.max(100, nowMs - tel.reasonStartedAt);
        }
      } else if (split.inOpenThink || split.thoughts.length > 0) {
        tel.reasonStartedAt ??= nowMs;
      }
      const combinedTrace = buildCombinedThoughtTrace(tel, split.thoughts);
      const liveSpeed = buildLiveSpeed(tel, tel.reportedOutTokens, nowMs);
      const msgs = s.messages.map((m, idx) =>
        idx === s.messages.length - 1 && m.role === "user" && m.deliveryState === "sending"
          ? { ...m, deliveryState: "delivered" as const, backendConfirmed: true }
          : m,
      );
      const last = msgs[msgs.length - 1];
      if (last && last.role === "assistant" && last.streaming) {
        msgs[msgs.length - 1] = {
          ...last,
          backendConfirmed: true,
          thoughtStartedAt: last.thoughtStartedAt ?? tel.reasonStartedAt ?? tel.startedAt,
          thoughtTrace: combinedTrace.length > 0 ? combinedTrace : last.thoughtTrace,
          content: visibleContent,
          thoughtDurationMs: visibleContent ? (last.thoughtDurationMs ?? tel.reasonDurationMs) : undefined,
          tokens: liveSpeed.outputTokens,
          tps: liveSpeed.tokensPerSecond,
        };
      } else {
        msgs.push({
          id: `stream-${sid}-${env.seq}`,
          role: "assistant",
          authorName: "Iris",
          modelName: s.model,
          avatarUrl,
          timestamp: formatClock(env.ts),
          deliveryState: "sending",
          backendConfirmed: true,
          thoughtStartedAt: tel.reasonStartedAt ?? tel.startedAt,
          thoughtTrace: combinedTrace.length > 0 ? combinedTrace : undefined,
          content: visibleContent,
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

      const msgs = s.messages.map((m, idx) =>
        idx === s.messages.length - 1 && m.role === "assistant"
          ? {
              ...m,
              tokens: nextSpeed.outputTokens,
              tps: nextSpeed.tokensPerSecond,
            }
          : m,
      );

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
          byModel: {
            ...s.usage.byModel,
            [s.model]: (s.usage.byModel[s.model] ?? 0) + callDeltaTotal,
          },
          modelDetails: {
            ...s.usage.modelDetails,
            [s.model]: {
              input: (s.usage.modelDetails[s.model]?.input ?? 0) + inTok,
              output: (s.usage.modelDetails[s.model]?.output ?? 0) + outTok,
              cacheWrite:
                cw !== null
                  ? (s.usage.modelDetails[s.model]?.cacheWrite ?? 0) + cw
                  : (s.usage.modelDetails[s.model]?.cacheWrite ?? null),
              cacheRead: (s.usage.modelDetails[s.model]?.cacheRead ?? 0) + cachedTok,
            },
          },
        },
        messages: msgs,
      };
    }

    if (env.kind === WITTY_KIND.SESSION_TURN_DONE || env.kind === WITTY_KIND.MODEL_FINISHED) {
      const tel = liveTurnTelemetryMap.get(sid);
      let finalSpeed = s.speed;
      let finalReasonMs = tel?.reasonDurationMs;
      if (tel) {
        if (tel.reasonStartedAt && !finalReasonMs) {
          finalReasonMs = Math.max(100, nowMs - tel.reasonStartedAt);
        }
        if (tel.reportedOutTokens > 0 || tel.streamedTextChars > 0 || tel.streamedReasonChars > 0) {
          finalSpeed = buildLiveSpeed(tel, tel.reportedOutTokens, nowMs);
        }
        if (env.kind === WITTY_KIND.SESSION_TURN_DONE) {
          liveTurnTelemetryMap.delete(sid);
        }
      }
      const deliveredClock = formatClock(env.ts);
      const totalTurnMs = tel ? Math.max(100, nowMs - tel.startedAt) : undefined;
      return {
        ...s,
        runState: "done",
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
          return {
            ...m,
            content: recoveredContent,
            streaming: false,
            deliveryState: "delivered",
            backendConfirmed: true,
            timestamp: deliveredClock,
            thoughtDurationMs:
              m.failed || m.specialCard?.kind === "error"
                ? undefined
                : m.thoughtDurationMs ??
                  finalReasonMs ??
                  (recoveredContent.trim().length > 0 || Boolean(m.thoughtTrace?.length)
                    ? totalTurnMs ??
                      (m.thoughtStartedAt ? Math.max(100, nowMs - m.thoughtStartedAt) : undefined)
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
      return {
        ...s,
        runState: "error",
        activeGoal: null,
        subtitle: [formatTelemetryModelName(s.model) || s.model, msgText].filter(Boolean).join(" · "),
        messages: [
          ...s.messages.map((m, idx) => {
            if (m.streaming) {
              return {
                ...m,
                streaming: false,
                failed: true,
                deliveryState: "failed" as const,
                thoughtDurationMs: undefined,
              };
            }
            if (idx === s.messages.length - 1 && m.role === "user" && m.deliveryState === "sending") {
              return {
                ...m,
                deliveryState: "failed" as const,
                goalState: m.goalMode ? ("failed" as const) : m.goalState,
              };
            }
            if (m.role === "user" && m.goalMode && m.goalState === "active") {
              return { ...m, goalState: "failed" as const };
            }
            return m;
          }),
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
              code: "ERR_SESSION_RUNTIME",
              title: "Runtime Error",
              body: msgText,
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
  return sessions.map((s) => {
    if (s.id !== ev.sid) return s;
    return {
      ...s,
      runState: "asking",
      messages: [
        ...s.messages,
        {
          id: `interact-${ev.callId}`,
          role: "assistant",
          authorName: "Iris",
          modelName: s.model,
          avatarUrl,
          timestamp: new Date().toTimeString().slice(0, 5),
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
