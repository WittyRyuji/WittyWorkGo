// Computes the session-scoped Team AgentSeat roster combining Default Agent, live runtime sub-agents, and Fusion role templates.
import { useMemo } from "react";
import type { AafStatusDTO } from "../../bridge/events";
import {
  formatAgentMentionHandle,
  formatTelemetryModelName,
  resolveProviderPersonaAvatar,
  resolveSubAgentModelLabel,
} from "../../bridge/mappers";
import type {
  AgentSeat,
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
} from "../../bridge/types";

export interface UseFusionRosterParams {
  baseAgents: AgentSeat[];
  liveBackend: boolean;
  aafStatus: AafStatusDTO | null;
  activeSession: SessionRecord;
  providers: ProviderSummary[];
  prefs: RuntimePreferences;
}

export function useFusionRoster({
  baseAgents,
  liveBackend,
  aafStatus,
  activeSession,
  providers,
  prefs,
}: UseFusionRosterParams): AgentSeat[] {
  // Merge customized Default Agent (name + static/GIF avatar #6), live runtime subagents & Fusion roles into Team roster
  // with slot-level deduplication per group and 2-tier AI-tan persona avatar resolution (local AAF pack -> built-in closeup).
  const agents = useMemo<AgentSeat[]>(() => {
    const customName = prefs.defaultAgentName?.trim() || "Iris";
    const customAvatar = prefs.defaultAgentAvatar?.trim() || "./image/iris_closeup.png";
    const installedPacks = aafStatus?.installedPacks;
    const isFusionSession = activeSession.model.trim().toLowerCase() === "fusion";
    const effectiveMainModel = isFusionSession
      ? prefs.fusionMain?.model || activeSession.model
      : activeSession.model;
    const resolvedMainLabel =
      formatTelemetryModelName(effectiveMainModel, providers) ||
      formatTelemetryModelName(activeSession.model, providers) ||
      activeSession.model;
    const mainDisplayModel = isFusionSession
      ? resolvedMainLabel && resolvedMainLabel.toLowerCase() !== "fusion"
        ? `Fusion · ${resolvedMainLabel}`
        : "Fusion"
      : resolvedMainLabel;
    const hydratedBase: AgentSeat[] = baseAgents.map((ag) =>
      ag.group === "main"
        ? {
            ...ag,
            name: customName,
            mentionHandle: formatAgentMentionHandle(customName),
            shortCode: customName.slice(0, 2).toUpperCase(),
            status: liveBackend
              ? activeSession.runState === "working"
                ? "running"
                : activeSession.runState === "asking"
                  ? "asking"
                  : activeSession.runState === "error"
                    ? "error"
                    : "active"
              : ag.status,
            model: liveBackend ? mainDisplayModel || ag.model : ag.model,
            tokensUsed: liveBackend
              ? (activeSession.usage.input || 0) +
                (activeSession.usage.output || 0) +
                (activeSession.usage.cacheRead || 0) +
                (activeSession.usage.cacheWrite || 0)
              : ag.tokensUsed,
            pack: {
              ...ag.pack,
              name: customName,
              avatarUrl: customAvatar,
            },
          }
        : {
            ...ag,
            mentionHandle: ag.mentionHandle || formatAgentMentionHandle(ag.name),
          },
    );
    const groupAccentMap = new Map(prefs.fusionGroups.map((g) => [g.groupId, g.accent]));
    const configuredFusionSeats: AgentSeat[] = prefs.fusionRoleBindings
      .map((role) => {
        const resolvedModel =
          role.mode === "pinned"
            ? role.pinnedModel
            : role.tier === "L3"
              ? prefs.fusionLights[0]?.model ?? role.pinnedModel
              : prefs.fusionWorkers[0]?.model ?? role.pinnedModel;
        return { role, resolvedModel: (resolvedModel || "").trim() };
      })
      .filter(({ role, resolvedModel }) => isFusionSession && (!role.builtin || Boolean(resolvedModel)))
      .map(({ role, resolvedModel }) => {
        const accent = groupAccentMap.get(role.groupId) ?? "#6C8EE8";
        const avatarUrl = resolveProviderPersonaAvatar(resolvedModel, effectiveMainModel, installedPacks);
        const displayModel = resolveSubAgentModelLabel(resolvedModel, effectiveMainModel, providers, prefs);
        return {
          id: `fusion-${role.roleId}`,
          group: role.groupId,
          name: role.label,
          mentionHandle: formatAgentMentionHandle(role.label),
          shortCode: role.label.slice(0, 2).toUpperCase(),
          roleLabel: role.description || role.label,
          status: "idle",
          activity: role.description || `${role.tier} · ${role.mode === "pinned" ? displayModel : "Pool"}`,
          model: displayModel,
          tokensUsed: 0,
          pack: {
            id: `pack-${role.roleId}`,
            name: role.label,
            author: role.builtin ? "Fusion Roster" : "Custom Fusion",
            accent,
            framing: "half-body",
            alphaBackground: true,
            avatarUrl,
            stageUrl: "",
            stageKind: "image",
            motionLabel: "Standby",
          },
        };
      });

    // Pair static Fusion templates with live runtime subagents by group so a group never renders ghost duplicates.
    const templateByGroup = new Map<string, AgentSeat>();
    for (const tpl of configuredFusionSeats) {
      if (!templateByGroup.has(tpl.group)) {
        templateByGroup.set(tpl.group, tpl);
      }
    }
    const rawRuntimeSeats = activeSession.runtimeAgents ?? [];
    const runtimeGroupCounts = new Map<string, number>();
    for (const rt of rawRuntimeSeats) {
      runtimeGroupCounts.set(rt.group, (runtimeGroupCounts.get(rt.group) ?? 0) + 1);
    }
    const activeRuntimeGroups = new Set<string>();
    const usedHandles = new Set<string>();
    const mergedRuntimeSeats: AgentSeat[] = rawRuntimeSeats.map((rt) => {
      activeRuntimeGroups.add(rt.group);
      const tpl = templateByGroup.get(rt.group);
      const rawSeatModel = rt.model || tpl?.model || "";
      const displayModel = resolveSubAgentModelLabel(rawSeatModel, effectiveMainModel, providers, prefs);
      const personaAvatar =
        resolveProviderPersonaAvatar(rawSeatModel || displayModel, effectiveMainModel, installedPacks) ||
        tpl?.pack.avatarUrl ||
        rt.pack.avatarUrl;
      const groupCount = runtimeGroupCounts.get(rt.group) ?? 1;
      const cleanRtName = (rt.name || "").trim();
      const isGenericName = /^(sub-?agent|agent|worker|helper)$/i.test(cleanRtName);
      // P2-2: Preserve distinct runtime sub-agent names & handles when multiple siblings share a group or carry a specific Role.
      const keepRuntimeIdentity =
        Boolean(cleanRtName) &&
        !isGenericName &&
        (groupCount > 1 || (tpl && cleanRtName.toLowerCase() !== tpl.name.toLowerCase()));
      const displayName = keepRuntimeIdentity ? cleanRtName : (tpl ? tpl.name : rt.name);
      const rawHandle = keepRuntimeIdentity
        ? formatAgentMentionHandle(cleanRtName)
        : tpl?.mentionHandle || rt.mentionHandle || formatAgentMentionHandle(displayName);
      let uniqueHandle = rawHandle;
      if (usedHandles.has(uniqueHandle.toLowerCase())) {
        let suffix = 2;
        while (usedHandles.has(`${rawHandle}-${suffix}`.toLowerCase())) {
          suffix += 1;
        }
        uniqueHandle = `${rawHandle}-${suffix}`;
      }
      usedHandles.add(uniqueHandle.toLowerCase());
      const subTitle =
        tpl && displayName.toLowerCase() !== tpl.name.toLowerCase()
          ? rt.roleLabel && rt.roleLabel.toLowerCase() !== displayName.toLowerCase()
            ? rt.roleLabel
            : tpl.name
          : rt.roleLabel || tpl?.roleLabel || "Sub-Agent";
      return {
        ...rt,
        name: displayName,
        mentionHandle: uniqueHandle,
        shortCode: keepRuntimeIdentity
          ? cleanRtName.slice(0, 2).toUpperCase()
          : (tpl?.shortCode || rt.shortCode),
        roleLabel: subTitle,
        model: displayModel,
        pack: {
          ...rt.pack,
          name: displayName,
          accent: tpl?.pack.accent ?? rt.pack.accent,
          avatarUrl: personaAvatar,
        },
      };
    });

    const standbyFusionSeats = configuredFusionSeats.filter(
      (tpl) => !activeRuntimeGroups.has(tpl.group),
    );
    const seenIds = new Set<string>();
    const seenCallIds = new Set<string>();
    const seenConvIds = new Set<string>();
    const combined: AgentSeat[] = [];
    for (const seat of [...hydratedBase, ...mergedRuntimeSeats, ...standbyFusionSeats]) {
      if (seenIds.has(seat.id)) continue;
      if (seat.activeCallId && seenCallIds.has(seat.activeCallId)) continue;
      if (seat.conversationId && seenConvIds.has(seat.conversationId.toLowerCase())) continue;
      seenIds.add(seat.id);
      if (seat.activeCallId) seenCallIds.add(seat.activeCallId);
      if (seat.conversationId) seenConvIds.add(seat.conversationId.toLowerCase());
      combined.push(seat);
    }
    return combined;
  }, [
    baseAgents,
    liveBackend,
    aafStatus?.installedPacks,
    activeSession.runState,
    activeSession.model,
    activeSession.usage.input,
    activeSession.usage.output,
    activeSession.usage.cacheRead,
    activeSession.usage.cacheWrite,
    activeSession.runtimeAgents,
    providers,
    prefs.defaultAgentName,
    prefs.defaultAgentAvatar,
    prefs.fusionMain?.model,
    prefs.fusionGroups,
    prefs.fusionRoleBindings,
    prefs.fusionWorkers,
    prefs.fusionLights,
  ]);
  return agents;
}
