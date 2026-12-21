// Provider catalog reconciliation, live model probing, and local Skill/MCP discovery hook.
import { useRef, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { desktopApi } from "../../bridge/client";
import {
  canonicalizeModelId,
  findModelConfig,
  formatTelemetryModelName,
  getFirstReachableModel,
  getModelAvailability,
  isModelOwnedByConfiguredProvider,
  mapDefaultPermissionToMode,
  mapGoProviders,
  resolvePreferredEffortForModel,
  toDesktopPrefsDTO,
} from "../../bridge/mappers";
import type {
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
} from "../../bridge/types";

export interface UseProviderCatalogParams {
  liveBackend: boolean;
  prefsRef: MutableRefObject<RuntimePreferences>;
  providersRef: MutableRefObject<ProviderSummary[]>;
  disabledProvidersRef: MutableRefObject<Set<string>>;
  draftManualOverrideRef: MutableRefObject<{
    model: boolean;
    effort: boolean;
    permission: boolean;
    project: boolean;
  }>;
  irisActiveRef: MutableRefObject<boolean>;
  setPrefs: Dispatch<SetStateAction<RuntimePreferences>>;
  setProviders: Dispatch<SetStateAction<ProviderSummary[]>>;
  setSessions: Dispatch<SetStateAction<SessionRecord[]>>;
}

export function useProviderCatalog({
  liveBackend,
  prefsRef,
  providersRef,
  disabledProvidersRef,
  draftManualOverrideRef,
  irisActiveRef,
  setPrefs,
  setProviders,
  setSessions,
}: UseProviderCatalogParams) {
  const providerRefreshSeqRef = useRef<number>(0);

  const reconcileProvidersAndDraft = (mapped: ProviderSummary[], persistCleanup = true) => {
    const curPrefs = prefsRef.current;
    const hidden = curPrefs.hiddenModels ?? [];
    const firstReal = getFirstReachableModel(mapped, hidden);
    const hasAnyHealthy = Boolean(firstReal);
    const savedDefaultRaw = (curPrefs.defaultModel || "").trim();
    const savedDefault = savedDefaultRaw
      ? canonicalizeModelId(mapped, savedDefaultRaw)
      : "";
    if (savedDefault && savedDefault !== savedDefaultRaw) {
      setPrefs((prev) =>
        prev.defaultModel === savedDefaultRaw
          ? { ...prev, defaultModel: savedDefault }
          : prev,
      );
    }
    let nextSavedDefault = savedDefault;

    const savedGonePermanently =
      Boolean(savedDefault) && !isModelOwnedByConfiguredProvider(mapped, savedDefault);

    if (!savedDefault && firstReal) {
      // Fresh setup with no saved default yet -> bind the first available model.
      nextSavedDefault = firstReal.id;
      const prefEffort = resolvePreferredEffortForModel(
        mapped,
        firstReal.id,
        curPrefs.modelEfforts,
        curPrefs.defaultEffort,
        curPrefs.disabledModelEfforts,
      );
      setPrefs((prev) =>
        prev.defaultModel
          ? prev
          : {
              ...prev,
              defaultModel: firstReal.id,
              defaultEffort: prefEffort,
            },
      );
    } else if (!hasAnyHealthy && savedGonePermanently) {
      // Situation B (all providers signed out / removed): permanently clear stale defaultModel.
      nextSavedDefault = "";
      if (curPrefs.defaultModel || curPrefs.defaultEffort) {
        const nextPrefs = { ...curPrefs, defaultModel: "", defaultEffort: "" };
        prefsRef.current = nextPrefs;
        setPrefs((prev) =>
          !prev.defaultModel && !prev.defaultEffort
            ? prev
            : { ...prev, defaultModel: "", defaultEffort: "" },
        );
        if (persistCleanup && liveBackend) {
          void desktopApi.settings
            .updateRuntimePrefs(toDesktopPrefsDTO(nextPrefs, irisActiveRef.current))
            .catch(() => {});
        }
      }
    }

    // Situation A: keep user's configured defaultModel intact if its provider is broken/unreachable (shows red `!`),
    // EXCEPT if the user manually disabled that provider — move untouched blank draft smoothly to the next healthy model.
    // Situation B: zero healthy providers anywhere -> blank draft shows "No Available Model".
    const savedDefaultAvail = nextSavedDefault
      ? getModelAvailability(mapped, nextSavedDefault, hidden)
      : { available: false, kind: "empty" as const };
    const draftTargetDefault = hasAnyHealthy
      ? nextSavedDefault && savedDefaultAvail.kind !== "disabled"
        ? nextSavedDefault
        : firstReal!.id
      : "";

    setSessions((prev) =>
      prev.map((s) => {
        const isUntouchedDraft = s.id === "draft-session" && s.messages.length === 0;
        if (isUntouchedDraft) {
          let targetModel = draftTargetDefault;
          if (draftManualOverrideRef.current.model && s.model) {
            const canonDraft = canonicalizeModelId(mapped, s.model);
            const draftAvail =
              canonDraft === "Fusion"
                ? { available: true, kind: "ok" as const }
                : getModelAvailability(mapped, canonDraft, hidden);
            if (draftAvail.kind === "disabled") {
              draftManualOverrideRef.current.model = false;
              targetModel = draftTargetDefault;
            } else if (hasAnyHealthy || canonDraft === "Fusion") {
              targetModel = canonDraft;
            } else {
              draftManualOverrideRef.current.model = false;
            }
          }
          const mc =
            targetModel && targetModel !== "Fusion"
              ? findModelConfig(mapped, targetModel)
              : undefined;
          const resolvedEffort = !targetModel
            ? ""
            : targetModel === "Fusion"
              ? s.effort
              : draftManualOverrideRef.current.effort
                ? resolvePreferredEffortForModel(
                    mapped,
                    targetModel,
                    undefined,
                    s.effort,
                    curPrefs.disabledModelEfforts,
                  )
                : resolvePreferredEffortForModel(
                    mapped,
                    targetModel,
                    curPrefs.modelEfforts,
                    curPrefs.defaultEffort,
                    curPrefs.disabledModelEfforts,
                  );
          const resolvedPerm = draftManualOverrideRef.current.permission
            ? s.permissionMode
            : mapDefaultPermissionToMode(curPrefs.defaultPermission);
          const modelLabel = targetModel
            ? formatTelemetryModelName(targetModel, mapped) || mc?.label || targetModel
            : "";
          const nextSub = [modelLabel, s.project].filter(Boolean).join(" · ");
          return {
            ...s,
            model: targetModel,
            effort: resolvedEffort,
            permissionMode: resolvedPerm,
            contextWindowTokens: mc?.contextWindow || s.contextWindowTokens || 128000,
            subtitle: nextSub,
          };
        }

        // Never clobber an existing historical session's model during async provider refresh;
        // upgrade any legacy pre-v17 bare BYOK ID to its canonical wire ID, clamp disabled efforts, and enrich metadata cleanly.
        if (s.model && s.model.trim().length > 0) {
          const canonModel =
            s.model === "Fusion" ? "Fusion" : canonicalizeModelId(mapped, s.model);
          const mc = canonModel === "Fusion" ? undefined : findModelConfig(mapped, canonModel);
          const ctxWin = mc?.contextWindow || s.contextWindowTokens;
          const clampedEffort =
            canonModel === "Fusion"
              ? s.effort
              : resolvePreferredEffortForModel(
                  mapped,
                  canonModel,
                  undefined,
                  s.effort,
                  curPrefs.disabledModelEfforts,
                );
          const nextSub = `${formatTelemetryModelName(canonModel, mapped) || mc?.label || canonModel}${s.project ? ` · ${s.project}` : ""}`;
          return canonModel !== s.model ||
            ctxWin !== s.contextWindowTokens ||
            s.subtitle !== nextSub ||
            clampedEffort !== s.effort
            ? {
                ...s,
                model: canonModel,
                effort: clampedEffort,
                contextWindowTokens: ctxWin,
                subtitle: nextSub,
              }
            : s;
        }
        if (!draftTargetDefault) {
          return s;
        }
        const fallbackCfg = findModelConfig(mapped, draftTargetDefault) ?? firstReal;
        const fallbackEffort = resolvePreferredEffortForModel(
          mapped,
          draftTargetDefault,
          curPrefs.modelEfforts,
          curPrefs.defaultEffort,
          curPrefs.disabledModelEfforts,
        );
        const nextSub = `${formatTelemetryModelName(draftTargetDefault, mapped) || fallbackCfg?.label || draftTargetDefault}${s.project ? ` · ${s.project}` : ""}`;
        return {
          ...s,
          model: draftTargetDefault,
          effort: fallbackEffort,
          contextWindowTokens: fallbackCfg?.contextWindow || 128000,
          subtitle: nextSub,
        };
      }),
    );
  };

  // Refresh providers + model catalog from live Go ProviderService (uses Go disk cache on startup, then reconciles on background probe / force refresh)
  const refreshLiveProviders = async (forceProbe = false) => {
    if (!liveBackend) return;
    const reqSeq = ++providerRefreshSeqRef.current;
    try {
      const [provDtos, agy, devin, factory] = await Promise.all([
        forceProbe
          ? desktopApi.provider.refreshProviders()
          : desktopApi.provider.listProviders(),
        desktopApi.provider.acpStatus("antigravity").catch(() => null),
        desktopApi.provider.acpStatus("devin").catch(() => null),
        desktopApi.provider.acpStatus("factory").catch(() => null),
      ]);
      if (reqSeq !== providerRefreshSeqRef.current) return;
      if (Array.isArray(provDtos)) {
        const disabledIds = disabledProvidersRef.current;
        const mapped = mapGoProviders(provDtos, null).map((p) =>
          disabledIds.has(p.id) ? { ...p, enabled: false } : p,
        );
        providersRef.current = mapped;
        setProviders(mapped);
        reconcileProvidersAndDraft(mapped, true);
      }
      if (agy || devin || factory) {
        setPrefs((prev) => ({
          ...prev,
          antigravityMode: agy?.mode === "custom" ? "custom" : "auto",
          antigravityFound: agy?.resolvedPath ?? "",
          antigravityPath: agy?.customPath ?? prev.antigravityPath,
          devinMode: devin?.mode === "custom" ? "custom" : "auto",
          devinFound: devin?.resolvedPath ?? "",
          devinPath: devin?.customPath ?? prev.devinPath,
          factoryMode: factory?.mode === "custom" ? "custom" : "auto",
          factoryFound: factory?.resolvedPath ?? "",
          factoryPath: factory?.customPath ?? prev.factoryPath,
        }));
      }
    } catch {
      // Keep current providers if backend lookup fails transiently.
    }
  };

  // Refresh workspaces, active workspace projects, and confined file trees from live Go WorkspaceService

  // Discover read-only local Skills & MCP servers installed across user clients (#20)
  const refreshLocalExtensions = async (): Promise<number> => {
    if (!liveBackend) return 0;
    try {
      const discovered = await desktopApi.settings.discoverLocalExtensions();
      if (!Array.isArray(discovered)) return 0;
      setPrefs((prev) => {
        const prevMap = new Map(prev.connections.map((c) => [c.id, c]));
        const manual = prev.connections.filter(
          (c) => !c.id.startsWith("local-skill-") && !c.id.startsWith("local-mcp-"),
        );
        const mergedDiscovered = discovered.map((item) => {
          const old = prevMap.get(item.id);
          return {
            ...item,
            enabled: old ? old.enabled : item.enabled,
          };
        });
        return {
          ...prev,
          connections: [...mergedDiscovered, ...manual],
        };
      });
      return discovered.length;
    } catch {
      return 0;
    }
  };
  return {
    reconcileProvidersAndDraft,
    refreshLiveProviders,
    refreshLocalExtensions,
  };
}
