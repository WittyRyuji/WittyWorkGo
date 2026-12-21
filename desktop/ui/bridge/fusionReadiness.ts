// Fusion tier inference (L1/L2/L3), model pool readiness, and degraded fallback routing.
import type { LanguageCode, ProviderModelConfig, ProviderSummary } from "./types";
import {
  canonicalizeModelId,
  getModelDisplayLabel,
  isModelReachable,
  isProviderSelectable,
  modelMatchesKey,
  stripModelWirePrefix,
} from "./modelCatalog";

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


