// Pure DTO mappers translating Go desktop/service & core/session payloads into React UI state.
// Re-exports modularized domain mappers so existing callers stay stable without circular dependencies.
import { DEFAULT_RUNTIME_PREFS, resolveAssetUrl } from "./client";
import type {
  DesktopPrefsDTO,
  FileTreeNodeDTO,
  ModelCatalogDTO,
  ProviderSummaryDTO,
} from "./events";
import type {
  InterfaceSettings,
  ProviderModelConfig,
  ProviderSummary,
  RuntimePreferences,
  WorkspaceFile,
} from "./types";
import {
  formatContextWindowShort,
  normalizeEffortKey,
  prettifyNativeModelName,
  stripModelWirePrefix,
  WIRE_PREFIX_RE,
} from "./modelCatalog";

export * from "./modelCatalog";
export * from "./fusionReadiness";
export * from "./activityExtractor";
export * from "./personaCatalog";
export * from "./windowHydrator";
export * from "./streamReducer";
export * from "./composerDraftStore";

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
    useLongContextThreshold: dto.useLongContextThreshold ?? false,
    maxStepsEnabled: dto.maxStepsEnabled,
    maxSteps: dto.maxSteps || base.maxSteps,
    maxOpenSessions: dto.maxOpenSessions || base.maxOpenSessions,
    reconnectIntervalSec: dto.reconnectIntervalSec ?? base.reconnectIntervalSec,
    lattice: dto.lattice ?? base.lattice,
    reconnectLimit: dto.reconnectLimit ?? base.reconnectLimit,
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
    fusionMaxSeconds: dto.fusionMaxSeconds ?? base.fusionMaxSeconds,
    fusionMaxSecondsAdaptive: dto.fusionMaxSecondsAdaptive,
    fusionMinSteps: dto.fusionMinSteps ?? base.fusionMinSteps,
    fusionMinStepsAdaptive: dto.fusionMinStepsAdaptive,
    fusionMaxSteps: dto.fusionMaxSteps ?? base.fusionMaxSteps,
    fusionMaxStepsAdaptive: dto.fusionMaxStepsAdaptive,
    answerLanguage:
      dto.answerLanguage === "zh-CN" || dto.answerLanguage === "en-US"
        ? dto.answerLanguage
        : "auto",
    thinkingLanguage:
      dto.thinkingLanguage === "zh-CN" || dto.thinkingLanguage === "en-US"
        ? dto.thinkingLanguage
        : "auto",
    personaMd: dto.personaMd ?? base.personaMd ?? "",
    globalAgentsMd: dto.globalAgentsMd ?? base.globalAgentsMd,
    globalAgentsMdCleared: Boolean(dto.globalAgentsMdCleared),
    projectAgentsMd: dto.projectAgentsMd ?? base.projectAgentsMd,
    aafMode: dto.aafMode === "custom" ? "custom" : "auto",
    aafPath: dto.aafPath ?? base.aafPath,
    ffmpegPath: dto.ffmpegPath ?? base.ffmpegPath,
    storageMaxGiB: dto.storageMaxGiB ?? base.storageMaxGiB,
    storageAlertAt: dto.storageAlertAt ?? base.storageAlertAt,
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
    useLongContextThreshold: prefs.useLongContextThreshold,
    maxStepsEnabled: prefs.maxStepsEnabled,
    maxSteps: prefs.maxSteps,
    maxOpenSessions: prefs.maxOpenSessions,
    reconnectIntervalSec: prefs.reconnectIntervalSec,
    lattice: prefs.lattice,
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
    personaMd: prefs.personaMd ?? "",
    globalAgentsMd: prefs.globalAgentsMd,
    globalAgentsMdCleared: Boolean(prefs.globalAgentsMdCleared),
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
      longContextThreshold: m.longContextThreshold,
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
        longContextThreshold: mc.longContextThreshold || enriched?.longContextThreshold,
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


