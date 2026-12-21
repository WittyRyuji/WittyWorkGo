// Model effort normalization, backend-prefixed catalog options, and reachability evaluators.
import type {
  LanguageCode,
  PermissionMode,
  ProviderModelConfig,
  ProviderSummary,
} from "./types";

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

export const WIRE_PREFIX_RE = /^(?:acp:[^:]+:|api:[^:]+:|gpt:|grok:)/i;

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


const EFFORT_VARIANT_SUFFIX_RE =
  /-(?:tiered-(?:off|minimal|low|medium|high|xhigh|extra-high|max)|off|minimal|low|medium|high|xhigh|extra-high)$/i;

export function getModelDisplayLabel(providers: ProviderSummary[], modelKey: string): string {
  const raw = (modelKey ?? "").trim();
  if (!raw) return "";
  if (raw === "Fusion") return "Fusion";
  const matched = findModelConfig(providers, raw);
  if (matched?.label && !WIRE_PREFIX_RE.test(matched.label.trim())) {
    return matched.label.trim();
  }
  // Retry same-provider catalog lookup after stripping trailing ACP effort/tier variant suffix
  // (e.g. "acp:antigravity:gemini-helium-tiered-xhigh" -> "acp:antigravity:gemini-helium",
  // "acp:devin:swe-2-1-medium" -> "acp:devin:swe-2-1") without crossing backend namespaces.
  if (EFFORT_VARIANT_SUFFIX_RE.test(raw)) {
    const baseRaw = raw.replace(EFFORT_VARIANT_SUFFIX_RE, "");
    if (baseRaw && baseRaw !== raw && !baseRaw.endsWith(":")) {
      const baseMatched = findModelConfig(providers, baseRaw);
      if (baseMatched?.label && !WIRE_PREFIX_RE.test(baseMatched.label.trim())) {
        return baseMatched.label.trim();
      }
    }
  }
  return prettifyNativeModelName(stripModelWirePrefix(raw), matched?.label);
}

const SMART_GPT_CODENAME_RE = /^gpt-(\d+(?:\.\d+)?)-([a-z][a-z0-9]*)$/i;
const CLAUDE_FAM_VER_RE = /^claude-(haiku|sonnet|opus)-(\d+)[-.](\d+)(?:-.*)?$/i;
const CLAUDE_VER_FAM_RE = /^claude-(\d+)[-.](\d+)-(haiku|sonnet|opus)(?:-.*)?$/i;
const GPT_VER_RE = /^gpt-(\d+(?:\.\d+)?)(?:-(.+))?$/i;
const GEMINI_CODENAME_RE =
  /^gemini-(?:(\d+(?:\.\d+)?)-)?(carbon|helium|neon|hydrogen|pro|flash|ultra)(?:-(?:tiered-)?(?:off|minimal|low|medium|high|xhigh|extra-high|max))?$/i;
const GEMINI_VER_RE = /^gemini-(\d+(?:\.\d+)?)(?:-(.+))?$/i;
const GROK_VER_RE = /^grok-(\d+(?:\.\d+)?)(?:-(.+))?$/i;
const SWE_VER_RE =
  /^swe-(\d+)[-.](\d+)(?:-(?:tiered-)?(?:off|minimal|low|medium|high|xhigh|extra-high|max))?(?:-(.+))?$/i;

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

export function prettifyNativeModelName(native: string, fallbackLabel?: string): string {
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
  const gc = GEMINI_CODENAME_RE.exec(clean);
  if (gc) {
    const fam = gc[2].charAt(0).toUpperCase() + gc[2].slice(1).toLowerCase();
    return gc[1] ? `Gemini ${gc[1]} ${fam}` : `Gemini ${fam}`;
  }
  const gm = GEMINI_VER_RE.exec(clean);
  if (gm) {
    const rest = gm[2]
      ? gm[2].replace(/-(?:tiered-)?(?:off|minimal|low|medium|high|xhigh|extra-high)$/i, "")
      : "";
    return rest ? `Gemini ${gm[1]} ${titleCaseTokens(rest)}` : `Gemini ${gm[1]}`;
  }
  const gk = GROK_VER_RE.exec(clean);
  if (gk) {
    return gk[2] ? `Grok ${gk[1]} ${titleCaseTokens(gk[2])}` : `Grok ${gk[1]}`;
  }
  const sw = SWE_VER_RE.exec(clean);
  if (sw) {
    const rest = sw[3]
      ? sw[3].replace(/-(?:tiered-)?(?:off|minimal|low|medium|high|xhigh|extra-high)$/i, "")
      : "";
    return rest ? `SWE-${sw[1]}.${sw[2]} ${titleCaseTokens(rest)}` : `SWE-${sw[1]}.${sw[2]}`;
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

const CLAUDE_FAMILY_TOKEN_RE = /(?:^|[:/_.\-\s])(?:claude|anthropic)(?:[:/_.\-\s\d]|$)/i;

export function isClaudeModelSpec(raw?: string): boolean {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return false;
  return CLAUDE_FAMILY_TOKEN_RE.test(trimmed);
}

export function isClaudeModelActiveInSession(
  modelKey: string,
  providers: ProviderSummary[] = [],
  fusionConfig?: {
    fusionMain?: { model?: string };
    fusionWorkers?: Array<{ model?: string }>;
    fusionLights?: Array<{ model?: string }>;
    fusionRoleBindings?: Array<{ mode?: string; pinnedModel?: string }>;
  },
): boolean {
  const matchesSingle = (key?: string): boolean => {
    const k = (key ?? "").trim();
    if (!k) return false;
    if (isClaudeModelSpec(k)) return true;
    const mc = findModelConfig(providers, k);
    if (!mc) return false;
    return isClaudeModelSpec(mc.id) || isClaudeModelSpec(mc.nativeId) || isClaudeModelSpec(mc.label);
  };

  if (classifySessionBackend(modelKey) === "WittyFusion") {
    if (matchesSingle(fusionConfig?.fusionMain?.model)) return true;
    if ((fusionConfig?.fusionWorkers ?? []).some((w) => matchesSingle(w.model))) return true;
    if ((fusionConfig?.fusionLights ?? []).some((l) => matchesSingle(l.model))) return true;
    if (
      (fusionConfig?.fusionRoleBindings ?? []).some(
        (r) => r.mode === "pinned" && matchesSingle(r.pinnedModel),
      )
    ) {
      return true;
    }
    return false;
  }

  return matchesSingle(modelKey);
}

