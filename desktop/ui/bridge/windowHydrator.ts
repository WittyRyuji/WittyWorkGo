// Session catalog and 3-turn Window hydration from Go desktop/service snapshots into React SessionRecord state.
import type {
  SessionCatalogDTO,
  SessionDetailDTO,
  WindowTurnDTO,
} from "./events";
import type {
  ActivityStep,
  AgentSeat,
  ChatMessage,
  ChatMessageBlock,
  PermissionMode,
  SessionPlan,
  SessionRecord,
  SessionRunState,
  TokenBreakdown,
} from "./types";
import {
  formatTelemetryModelName,
  mapDefaultPermissionToMode,
  normalizeEffortKey,
} from "./modelCatalog";
import {
  classifyToolActivity,
  extractSessionPlanFromTool,
  flattenActivityStepsFromBlocks,
  flattenTextFromBlocks,
  formatActivityPayload,
  parseGoalCommand,
  parseInlineThinkSegments,
  parseLooseJSONObj,
} from "./activityExtractor";
import { upsertRuntimeSubAgentFromTool } from "./personaCatalog";


export function formatRelativeAgo(unixSec: number): string {
  if (!unixSec) return "now";
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - unixSec);
  if (diff < 60) return "now";
  if (diff < 3600) return `${Math.floor(diff / 60)}m`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h`;
  return `${Math.floor(diff / 86400)}d`;
}

export function formatClock(unixSec: number): string {
  if (!unixSec) return new Date().toTimeString().slice(0, 5);
  return new Date(unixSec * 1000).toTimeString().slice(0, 5);
}

export function normalizeRunState(raw?: string): SessionRunState {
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


export function mapWindowTurnsToMessages(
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
        authorName: "You",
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
    const rawInputByCallId = new Map<string, string>();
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
        if (!matchedStep && !callId && rawToolName) {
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
          if (b.index) matchedStep.toolIndex = b.index;
          if (formattedOutput) matchedStep.output = formattedOutput;
          matchedStep.status = stepStatus;
          runtimeAgents = upsertRuntimeSubAgentFromTool(runtimeAgents, {
            callId: matchedStep.id,
            rawName: matchedStep.name || rawToolName,
            rawTitle: matchedStep.title || rawToolName || "Tool",
            rawInput: rawInputByCallId.get(matchedStep.id) ?? matchedStep.input,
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
              toolIndex: b.index,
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
        const stepId = b.callId || `${sid}-t${turn.turnSeq}-tool-${i}`;
        if (b.args) rawInputByCallId.set(stepId, b.args);
        runtimeAgents = upsertRuntimeSubAgentFromTool(runtimeAgents, {
          callId: stepId,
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
            id: stepId,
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
    const incompleteReason = turn.incompleteReason?.trim() || undefined;
    if (assistantText || thoughtLines.length > 0 || flatSteps.length > 0 || incompleteReason) {
      out.push({
        id: `${sid}-t${turn.turnSeq}-a`,
        turnSeq: turn.turnSeq,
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
        incompleteReason,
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
        messages.push({ ...pm, pendingTurnId: pt.pendingTurnId, deliveryState: "failed", backendConfirmed: false });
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
        continueId: pt.continueId,
        needsReview: pt.needsReview,
        pendingTurn: Boolean(pt.pendingTurnId) && !pt.continueId && !pt.needsReview,
        pendingTurnId: pt.pendingTurnId,
      },
    });
  } else {
    // Preserve any live uncommitted in-flight turn (user bubble + streaming assistant/interaction bubbles)
    // whenever Session.Open runs mid-turn so clicking tabs, switching sessions, or toggling PRO mode
    // can NEVER swallow the in-flight user message or live streaming steps.
    const existingMsgs = existing?.messages ?? [];
    let lastUserIdx = -1;
    for (let i = existingMsgs.length - 1; i >= 0; i--) {
      const em = existingMsgs[i]!;
      // Skip queued/in-flight steering user bubbles so [u1, a1(streaming), u2(steeringPending)]
      // preserves the entire active turn tail (u1 + a1 + u2) instead of dropping u1 and a1.
      if (em.role === "user" && !em.steeringPending) {
        lastUserIdx = i;
        break;
      }
    }
    if (lastUserIdx < 0) {
      for (let i = existingMsgs.length - 1; i >= 0; i--) {
        if (existingMsgs[i]!.role === "user") {
          lastUserIdx = i;
          break;
        }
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
            m.steeringPending ||
            m.deliveryState === "sending" ||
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
      // Only preserve an unconfirmed local Sending bubble when Go reports idle if it was just sent
      // within the 95s turn-start window (aligned with backend 90s StartTimeout), so stale Sending
      // entries from localStorage/previous runs can NEVER resurrect as permanent zombie bubbles.
      const localSendMatch = /^u-(\d+)(?:-|$)/.exec(lastUser.id);
      const isFreshLocalSend = localSendMatch
        ? Math.abs(Date.now() - Number(localSendMatch[1])) < 95_000
        : false;
      const shouldPreserveExistingTail =
        (backendInflight && (isOptimisticUser || hasLiveTail)) ||
        (!backendInflight &&
          detailDidNotCommitNewerTurn &&
          isFreshLocalSend &&
          (lastUser.deliveryState === "sending" ||
            afterLastUser.some((m) => Boolean(m.streaming))));
      if (shouldPreserveExistingTail) {
        if (!detailDidNotCommitNewerTurn) {
          // u1 + a1 just committed into detail.window.turns during a Steer handoff:
          // append ONLY any trailing steeringPending user bubble(s) so u1 + a1 never duplicate briefly.
          const trailingSteers = afterLastUser.filter((m) => m.steeringPending);
          if (trailingSteers.length > 0) {
            messages.push(...trailingSteers);
            preservedInflight = true;
          }
        } else {
          messages.push(...existingMsgs.slice(lastUserIdx));
          preservedInflight = true;
        }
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
  const includesCache = (id: string) => base.model !== "Fusion" && /^(api|gpt|grok):/i.test(id);
  const byModelLedger = Object.entries(ledger?.byModel ?? {});
  const countedCache = byModelLedger.length
    ? byModelLedger.reduce((sum, [id, stats]) => sum + (includesCache(id)
        ? Math.min(stats.input ?? 0, (stats.cached ?? 0) + (stats.cacheWrite ?? 0)) : 0), 0)
    : includesCache(base.model) ? (ledger?.totalCached ?? 0) + (ledger?.totalCacheWrite ?? 0) : 0;
  const totalIn = Math.max(0, (ledger?.totalInput ?? 0) - countedCache);
  const totalOut = ledger?.totalOutput ?? 0;
  const totalCached = ledger?.totalCached ?? 0;
  const totalCacheWrite = ledger?.totalCacheWrite ?? 0;
  let subIn = ledger?.subInput ?? 0;
  let subOut = ledger?.subOutput ?? 0;
  let subCached = ledger?.subCached ?? 0;
  let subCacheWrite = ledger?.subCacheWrite ?? 0;
  let subHasCW = Boolean(ledger?.subHasCacheWrite || subCacheWrite > 0);
  const hasLedgerSubTotals =
    (ledger?.subInput ?? 0) > 0 ||
    (ledger?.subOutput ?? 0) > 0 ||
    (ledger?.subCached ?? 0) > 0 ||
    (ledger?.subCacheWrite ?? 0) > 0;
  const turns = detail.window?.turns ?? [];
  if (!hasLedgerSubTotals && turns.length > 0) {
    for (const turn of turns) {
      const subModels = turn.usage?.subModels ?? turn.usage?.SubModels;
      if (!subModels || typeof subModels !== "object") continue;
      for (const su of Object.values(subModels)) {
        if (!su) continue;
        subIn += su.inputTokens ?? su.InputTokens ?? 0;
        subOut += su.outputTokens ?? su.OutputTokens ?? 0;
        subCached += su.cachedTokens ?? su.CachedTokens ?? 0;
        const rawSCW = su.cacheWriteTokens ?? su.CacheWriteTokens;
        if (rawSCW !== null && rawSCW !== undefined) {
          subHasCW = true;
          subCacheWrite += rawSCW;
        }
      }
    }
  }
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
          (includesCache(turns[i]?.modelId || base.model) ? 0 : (tu.CachedTokens ?? 0) + (tu.CacheWriteTokens ?? 0)) +
          (tu.OutputTokens ?? 0);
      }
    }
    if (latestCtxWin > 0 && latestCtxUsed > 0) break;
  }
  const ledgerTotal = totalIn + totalOut + totalCached + totalCacheWrite;
  // Never conflate cumulative multi-turn token totals with single-request context window occupancy.
  const used = latestCtxUsed > 0 ? latestCtxUsed : 0;
  const physicalWindow = detail.physicalWindow || latestCtxWin || base.contextWindowTokens || 128000;
  const win = detail.effectiveWindow || physicalWindow;
  const pct = used > 0 ? Math.min(100, Math.max(1, Math.round((used / win) * 100))) : 0;

  const byModel: Record<string, number> = {};
  const modelDetails: Record<string, TokenBreakdown> = {};
  if (ledger?.byModel && Object.keys(ledger.byModel).length > 0) {
    for (const [mId, stats] of Object.entries(ledger.byModel)) {
      if (!mId.trim() || mId.trim().toLowerCase() === "fusion") continue;
      const mIn = Math.max(0, (stats.input ?? 0) - (includesCache(mId) ? (stats.cached ?? 0) + (stats.cacheWrite ?? 0) : 0));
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
      const mIn = Math.max(0, (tu.InputTokens ?? 0) - (includesCache(mId) ? (tu.CachedTokens ?? 0) + (tu.CacheWriteTokens ?? 0) : 0));
      const mOut = tu.OutputTokens ?? 0;
      const mCached = tu.CachedTokens ?? 0;
      const hasCW = tu.CacheWriteTokens !== null && tu.CacheWriteTokens !== undefined;
      const mCW = hasCW ? (tu.CacheWriteTokens ?? 0) : 0;
      const mTotal = mIn + mOut + mCached + mCW;
      if (mTotal > 0) {
        byModel[mId] = (byModel[mId] ?? 0) + mTotal;
        const prev = modelDetails[mId];
        modelDetails[mId] = {
          input: (prev?.input ?? 0) + mIn,
          output: (prev?.output ?? 0) + mOut,
          cacheWrite: hasCW ? (prev?.cacheWrite ?? 0) + mCW : (prev?.cacheWrite ?? null),
          cacheRead: (prev?.cacheRead ?? 0) + mCached,
        };
      }
      const subModels = tu.subModels ?? tu.SubModels;
      if (subModels && typeof subModels === "object") {
        for (const [subKey, su] of Object.entries(subModels)) {
          const smId = subKey.trim();
          if (!smId || smId.toLowerCase() === "fusion" || !su) continue;
          const sIn = su.inputTokens ?? su.InputTokens ?? 0;
          const sOut = su.outputTokens ?? su.OutputTokens ?? 0;
          const sCached = su.cachedTokens ?? su.CachedTokens ?? 0;
          const rawSCW = su.cacheWriteTokens ?? su.CacheWriteTokens;
          const hasSCW = rawSCW !== null && rawSCW !== undefined;
          const sCW = hasSCW ? (rawSCW ?? 0) : 0;
          const sTotal = sIn + sOut + sCached + sCW;
          if (sTotal <= 0) continue;
          byModel[smId] = (byModel[smId] ?? 0) + sTotal;
          const prevSub = modelDetails[smId];
          modelDetails[smId] = {
            input: (prevSub?.input ?? 0) + sIn,
            output: (prevSub?.output ?? 0) + sOut,
            cacheWrite: hasSCW ? (prevSub?.cacheWrite ?? 0) + sCW : (prevSub?.cacheWrite ?? null),
            cacheRead: (prevSub?.cacheRead ?? 0) + sCached,
          };
        }
      }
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

  // Preserve any older paginated turns the user already scrolled up to load when Session.Open refreshes the 3-turn tail.
  let finalMessages =
    messages.length > 0
      ? messages
      : existing?.messages?.length
        ? existing.messages
        : [];
  let hasMoreHistory = Boolean(detail.window?.hasMore);
  let oldestTurnSeq = detail.window?.oldestTurnSeq ?? 0;
  if (messages.length > 0 && existing?.messages?.length) {
    const firstNewId = messages[0]!.id;
    const overlapIdx = existing.messages.findIndex((m) => m.id === firstNewId);
    if (overlapIdx > 0) {
      finalMessages = [...existing.messages.slice(0, overlapIdx), ...messages];
      if (
        typeof existing.oldestTurnSeq === "number" &&
        existing.oldestTurnSeq > 0 &&
        (oldestTurnSeq <= 0 || existing.oldestTurnSeq < oldestTurnSeq)
      ) {
        oldestTurnSeq = existing.oldestTurnSeq;
        hasMoreHistory = Boolean(existing.hasMoreHistory);
      }
    }
  }

  return {
    ...base,
    runState: effectiveRunState,
    hasMoreHistory,
    oldestTurnSeq,
    loadingOlderHistory: existing?.loadingOlderHistory ?? false,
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
    physicalWindow,
    longContextThreshold: detail.longContextThreshold,
    windowCap: win < physicalWindow ? win : undefined,
    activeTurnId: detail.activeTurnId,
    children: detail.children,
    compactProgress: detail.compactProgress ?? (preservedInflight ? existing?.compactProgress : undefined),
    contextUsedTokens: used,
    contextPercent: pct,
    contextTokensLabel: `${pct}% · ${Math.round(used / 1000)}K/${Math.round(win / 1000)}K`,
    usage: {
      input: totalIn,
      output: totalOut,
      cacheWrite: ledger?.hasCacheWrite || totalCacheWrite > 0 ? totalCacheWrite : null,
      cacheRead: totalCached,
      subInput: subIn,
      subOutput: subOut,
      subCached: subCached,
      subCacheWrite: subHasCW ? subCacheWrite : null,
      byModel,
      modelDetails,
    },
    messages: finalMessages,
  };
}


