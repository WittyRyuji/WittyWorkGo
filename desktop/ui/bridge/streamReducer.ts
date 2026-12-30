import { InlineStream } from "./inlineStream";
import { metrics } from "./streamDelivery";
// Real-time DataWitty streaming envelope reducer, inline thinking/tool timeline state machine, and interaction event applier.
import {
  WITTY_KIND, isRegisteredEvent,
  type DataWittyEnvelope,
  type InteractionEventDTO,
} from "./events";
import type {
  ActivityStep,
  ChatMessage,
  ChatMessageBlock,
  SessionRecord,
} from "./types";
import { formatTelemetryModelName } from "./modelCatalog";
import {
  classifyToolActivity,
  cloneMessageBlocks,
  extractSessionPlanFromTool,
  finalizeActivitySteps,
  finalizeMessageBlocks,
  flattenActivityStepsFromBlocks,
  flattenTextFromBlocks,
  formatActivityPayload,
  normalizeActivityToolStatus,
  projectSegments,
  type InlineThinkSegment,
} from "./activityExtractor";
import { settleRuntimeAgents, upsertRuntimeSubAgentFromTool } from "./personaCatalog";
import { formatClock, normalizeRunState } from "./windowHydrator";

interface LiveTurnTelemetry {
  startedAt: number;
  turnSeq?: number;
  retry?: { user: ChatMessage; card?: ChatMessage["specialCard"]; strip: boolean };
  modelId?: string;
  clientMessageId?: string;
  firstTextAt?: number;
  reasonStartedAt?: number;
  reasonDurationMs?: number;
  streamedTextChars: number;
  streamedReasonChars: number;
  reportedOutTokens: number;
  parser: InlineStream;
  itemId?: string;
  snapshot?: ChatMessageBlock[];
  prefix?: {id:string; text:string};
  toolStepMap: Map<string, string>;
  blocks: ChatMessageBlock[];
  activeTextBlockId?: string;
  activeThinkingLoc?: { blockId: string; stepId: string };
  inlineRunStartIdx?: number;
  inlineRunSeq?: number;
  checkpoint?: {run:number;index:number;block:number;thought:boolean};
  stepIndex: number;
  usageStepSeq: number;
  stepStartedAt: number;
  stepReasonStartedAt?: number;
  stepReasonDurationMs?: number;
  stepAwaitingNewBubble?: boolean;
  lastUsageBySeries: Map<
    string,
    { input: number; output: number; cacheRead: number; cacheWrite: number }
  >;
  lastSubModelUsage: Map<
    string,
    { input: number; output: number; cacheRead: number; cacheWrite: number }
  >;
}

// Only a server-issued pending ID can identify the recoverable input. Compact has its own action.
export function canRetryErrorCard(card: ChatMessage["specialCard"]): boolean {
  if (card?.kind !== "error" || card.continueId || card.needsReview) return false;
  if (card.code === "ERR_COMPACT_FAILED") return true;
  return card.pendingTurn === true && Boolean(card.pendingTurnId);
}

const liveTurnTelemetryMap = new Map<string, LiveTurnTelemetry>();
const userStoppedSessions = new Set<string>();

export function clearLiveTurnTelemetry(sid: string, markStopped = false): void {
  if (!markStopped || !liveTurnTelemetryMap.get(sid)?.retry) liveTurnTelemetryMap.delete(sid);
  if (markStopped) {
    userStoppedSessions.add(sid);
  } else {
    userStoppedSessions.delete(sid);
  }
}

export function clearSessionUserStopped(sid: string): void {
  userStoppedSessions.delete(sid);
}
const appliedFrameCache = new WeakMap<
  DataWittyEnvelope,
  { prev: SessionRecord[]; next: SessionRecord[] }
>();
const appliedInteractCache = new WeakMap<
  InteractionEventDTO,
  { prev: SessionRecord[]; next: SessionRecord[] }
>();

function createEmptyTelemetry(
  nowMs: number,
  modelId?: string,
  clientMessageId?: string,
  turnSeq?: number,
): LiveTurnTelemetry {
  return {
    startedAt: nowMs,
    turnSeq,
    modelId: modelId?.trim() || undefined,
    clientMessageId: clientMessageId?.trim() || undefined,
    streamedTextChars: 0,
    streamedReasonChars: 0,
    reportedOutTokens: 0,
    parser: new InlineStream(),
    toolStepMap: new Map(),
    blocks: [],
    stepIndex: 0,
    usageStepSeq: 0,
    stepStartedAt: nowMs,
    lastUsageBySeries: new Map(),
    lastSubModelUsage: new Map(),
  };
}

function beginNextSubStep(tel: LiveTurnTelemetry, nowMs: number): void {
  tel.stepIndex += 1;
  tel.stepStartedAt = nowMs;
  tel.stepReasonStartedAt = undefined;
  tel.stepReasonDurationMs = undefined;
  tel.parser = new InlineStream();
  tel.snapshot = tel.prefix = undefined;
  tel.toolStepMap = new Map();
  tel.blocks = [];
  tel.activeTextBlockId = undefined;
  tel.activeThinkingLoc = undefined;
  tel.inlineRunStartIdx = undefined;
  tel.inlineRunSeq = undefined;
  tel.checkpoint = undefined;
  tel.stepAwaitingNewBubble = false;
}

function ensureTailActivityBlock(
  tel: LiveTurnTelemetry,
  nowMs: number,
  seq: number,
  preserveParser = false,
): Extract<ChatMessageBlock, { kind: "activity" }> {
  const tail = tel.blocks[tel.blocks.length - 1];
  if (tail && tail.kind === "activity") {
    if (!preserveParser) {
      tel.parser = new InlineStream();
      tel.inlineRunStartIdx = undefined;
      tel.inlineRunSeq = undefined;
      tel.checkpoint = undefined;
    }
    return tail;
  }
  // Freeze the current visible text block cleanly in place — NEVER retract or swallow visible text into Thinking!
  tel.activeTextBlockId = undefined;
  if (!preserveParser) {
    tel.parser = new InlineStream();
    tel.inlineRunStartIdx = undefined;
    tel.inlineRunSeq = undefined;
    tel.checkpoint = undefined;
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
  // Commit all but the current candidate and its predecessor. An empty thought may
  // disappear at its closing tag, joining the two adjacent text runs.
  // 保留活动段和前一段，空思考闭合时相邻正文可能合并。
  const saved=tel.checkpoint?.run===runSeq?tel.checkpoint:undefined;
  const resume=saved?.block??startIdx;
  const prevRun = tel.blocks.slice(resume);
  const prevTextBlocks = prevRun.filter(
    (b): b is Extract<ChatMessageBlock, { kind: "text" }> => b.kind === "text",
  );
  const nextRun: ChatMessageBlock[] = [];
  let sawThought = saved?.thought??false;
  let textOrdinal = 0;
  for (let i = saved?.index??0; i < segs.length; i++) {
    if(i===Math.max(0,segs.length-2)){
      tel.checkpoint={run:runSeq,index:i,block:resume+nextRun.length,thought:sawThought};
    }
    const seg = segs[i]!;
    if (seg.kind === "thought") {
      sawThought = true;
      const clean = seg.content;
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
      // Preserve existing text block IDs across inline <think> transitions so SmoothStreamingText
      // never unmounts/replays when a thought tag arrives after initial visible text.
      const txtId = prevTextBlocks[textOrdinal]?.id ?? `itxt-${tel.stepIndex}-${runSeq}-${i}`;
      textOrdinal += 1;
      nextRun.push({
        id: txtId,
        kind: "text",
        content: textContent,
      });
    }
  }

  tel.blocks.splice(resume, tel.blocks.length - resume, ...nextRun);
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

// Publish immutable snapshots, sharing unchanged blocks up to the active suffix.
// 仅复制本次有变化的尾块，之前发布的快照不再修改。
function publishTail(tel: LiveTurnTelemetry, from: number) {
  const prior = tel.snapshot;
  const blocks = tel.blocks.map((block, i) => {
    if (i < from && prior?.[i]?.id === block.id) return prior[i]!;
    return block.kind === "text" ? { ...block } : { ...block, steps: block.steps.map((s) => ({ ...s })) };
  });
  tel.snapshot = blocks;
  const steps = blocks.flatMap((b) => (b.kind === "activity" ? b.steps : []));
  const tail = blocks.at(-1);
  let text = "";
  if (tail) {
    if (tel.prefix?.id !== tail.id) {
      const parts: string[] = [];
      for (let i = 0; i < blocks.length - 1; i++) {
        const block = blocks[i]!;
        if (block.kind === "text" && block.content.trim()) parts.push(block.content.trim());
      }
      tel.prefix = { id: tail.id, text: parts.join("\n\n") };
    }
    const suffix = tail.kind === "text" ? tail.content.trim() : "";
    text = tel.prefix.text + (tel.prefix.text && suffix ? "\n\n" : "") + suffix;
  }
  return { blocks, steps, text };
}

function buildCombinedThoughtTrace(tel: LiveTurnTelemetry): string[] {
  const out: string[] = [];
  for (const b of tel.blocks) {
    if (b.kind === "activity")
      for (const step of b.steps) {
        if (step.kind === "thinking" && step.text?.trim()) out.push(step.text.trim());
      }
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
  // P1-1: StrictMode invokes state updaters twice with identical (prev, env) refs; memoize per envelope so liveTurnTelemetryMap is mutated exactly once.
  const cached = appliedFrameCache.get(env);
  if (cached && cached.prev === sessions) {
    return cached.next;
  }
  const payload = env.payload ?? {};
  const nowMs = Date.now();

  const nextSessions: SessionRecord[] = sessions.map((s): SessionRecord => {
    if (s.id !== sid) return s;

    if (env.kind >= 4001 && env.kind <= 4209 && isRegisteredEvent(env.kind)) {
      const transition = payload as { agent?: {turnId?:string;epoch?:number}; step?:number; action?: {id?:string;delayNs?:number} };
      const actor = transition.agent;
      if (!s.activeTurnId || actor?.turnId !== s.activeTurnId || (s.execution && (env.seq <= s.execution.seq || actor?.epoch !== s.execution.epoch))) return s;
      const phases:Record<number,string> = {4001:"step",4002:"steer",4003:"stop",4004:"retry",4007:"final",4102:"resource",4104:"tool",4201:"answer",4204:"permission",4207:"consent"};
      const messages = env.kind === WITTY_KIND.HARNESS_STEERED
        ? s.messages.map(m => m.steeringPending && m.id === transition.action?.id ? {...m,steeringPending:false,deliveryState:"delivered" as const} : m) : s.messages;
      return {...s,messages,execution:{step:transition.step ?? 0,phase:phases[env.kind] ?? "model",seq:env.seq,epoch:actor.epoch ?? 0,
        retryAt: env.kind === WITTY_KIND.HARNESS_RETRY ? nowMs + Number(transition.action?.delayNs ?? 0) / 1e6 : undefined}};
    }
    if (env.kind === WITTY_KIND.CAPSULE_COMPACT_START) {
      userStoppedSessions.delete(sid);
      return { ...s, compactSeq: env.seq, runState: "working", compactProgress: {
        jobId: "", phase: "running", completed: 0, estimatedTotal: 0, resumable: false,
      }};
    }
    if (env.kind === WITTY_KIND.CAPSULE_COMPACT_PROGRESS) {
      const jobId = String(payload.jobId ?? "");
      const phase = String(payload.phase ?? "");
      if (!jobId || (env.seq > 0 && env.seq <= (s.compactSeq ?? 0)) ||
        (s.compactProgress?.jobId && s.compactProgress.jobId !== jobId) ||
        (userStoppedSessions.has(sid) && phase !== "paused")) return s;
      const completed = Number(payload.completed ?? 0);
      if (completed < (s.compactProgress?.completed ?? 0)) return s;
      return { ...s, compactSeq: env.seq, runState: phase === "paused" ? "idle" : "working",
        compactProgress: {jobId, phase, completed, estimatedTotal: Number(payload.estimatedTotal ?? 0),
          resumable: Boolean(payload.resumable), attempt: Number(payload.attempt ?? 0),
          reason: String(payload.reason ?? "")},
      };
    }
    if (env.kind === WITTY_KIND.SESSION_TURN_START) {
      if (payload.turnId) s = {...s,desktopStream:env.delivery?.streamId,appliedBytes:0,lastRenderedStream:undefined,activeTurnId:String(payload.turnId),execution:{epoch:Number(payload.epoch),step:0,phase:"model",seq:env.seq}};
      userStoppedSessions.delete(sid);
      const turnModelId = String(payload.modelId ?? payload.ModelID ?? "").trim();
      const clientMessageId = String(payload.clientMessageId ?? payload.ClientMessageID ?? "").trim();
      const startTurnSeq = Number(payload.turnSeq ?? payload.TurnSeq ?? 0) || undefined;
      const telemetry = createEmptyTelemetry(nowMs, turnModelId, clientMessageId, startTurnSeq);
      liveTurnTelemetryMap.set(sid, telemetry);
      if (payload.retry ?? payload.Retry) {
        const id = String(payload.pendingTurnId ?? payload.PendingTurnID ?? "");
        const user = id && s.messages.find((m) => m.role === "user" && m.pendingTurnId === id);
        if (!user) return s;
        const idx = s.messages.indexOf(user);
        const strip = Boolean(payload.stripAttachments ?? payload.StripAttachments);
        const cardIndex = s.messages.findIndex((m, i) =>
          i > idx && m.specialCard?.kind === "error" && m.specialCard.pendingTurnId === id,
        );
        const card = s.messages[cardIndex]?.specialCard;
        telemetry.retry = { user, card, strip };
        telemetry.clientMessageId = user.id;
        const messages = s.messages.filter((m, i) =>
          i !== cardIndex && !(i > idx && i < cardIndex && m.role === "assistant" && m.failed && !m.specialCard),
        );
        messages[idx] = {
          ...user,
          deliveryState: "sending",
          ...(strip ? {
            content: String(payload.retryText ?? payload.RetryText ?? user.content),
            attachments: undefined,
            contextChips: undefined,
          } : {}),
        };
        return { ...s, runState: "working", updatedAgo: "now", messages };
      }
      // A new turn starting sinks any earlier failed turn into Capsule, so earlier non-compact error cards are no longer retryable.
      const settledErrors = s.messages.map((m) =>
        m.specialCard?.kind === "error" &&
        m.specialCard.code !== "ERR_COMPACT_FAILED" &&
        m.specialCard.pendingTurn !== false
          ? { ...m, specialCard: { ...m.specialCard, pendingTurn: false } }
          : m,
      );
      const msgs = markLatestSendingUserMessage(
        settledErrors,
        { steeringPending: false },
        clientMessageId || undefined,
      );
      return { ...s, updatedAgo: "now", messages: msgs };
    }

    // Ignore late in-flight model deltas/tool/usage frames belonging to a turn the user explicitly stopped.
    if (
      userStoppedSessions.has(sid) &&
      (env.kind === WITTY_KIND.MODEL_STARTED ||
        env.kind === WITTY_KIND.MODEL_TEXT_DELTA ||
        env.kind === WITTY_KIND.MODEL_REASON_DELTA ||
        env.kind === WITTY_KIND.MODEL_TOOL_BEGUN ||
        env.kind === WITTY_KIND.MODEL_TOOL_PROGRESS ||
        env.kind === WITTY_KIND.MODEL_TOOL_DONE ||
        env.kind === WITTY_KIND.MODEL_USAGE ||
        env.kind === WITTY_KIND.MODEL_FINISHED)
    ) {
      return s;
    }

    if (env.kind === WITTY_KIND.MODEL_STARTED) {
      const prevTel = liveTurnTelemetryMap.get(sid);
      const startedModelId =
        String(payload.modelId ?? payload.ModelID ?? "").trim() || prevTel?.modelId;
      const clientMessageId = prevTel?.clientMessageId;
      liveTurnTelemetryMap.set(
        sid,
        {
          ...createEmptyTelemetry(nowMs, startedModelId, clientMessageId, prevTel?.turnSeq),
          retry: prevTel?.retry,
        },
      );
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

    if (env.kind === WITTY_KIND.MODEL_TEXT_DONE) {
      const tel = liveTurnTelemetryMap.get(sid);
      if (tel) {
        tel.parser = new InlineStream();
        tel.activeTextBlockId = tel.checkpoint = undefined;
        tel.inlineRunStartIdx = tel.inlineRunSeq = undefined;
      }
      return s;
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
      tel.snapshot=tel.prefix=undefined;
      tel.parser=new InlineStream();
      tel.checkpoint=undefined;
      tel.inlineRunStartIdx=tel.inlineRunSeq=undefined;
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
        const chunk = Number(tp.Chunk ?? 0);
        if (chunk > 0 && chunk <= (prevStep.chunk ?? 0)) return s;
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
          toolIndex: String(tp.Index ?? prevStep.toolIndex ?? "") || undefined,
          chunk: chunk || prevStep.chunk,
          output: chunk > 0
            ? ((prevStep.output ?? "") + String(tp.Output ?? "")).slice(-16384)
            : formattedOutput || prevStep.output,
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
          output: tp.Chunk ? String(tp.Output ?? "").slice(-16384) : formattedOutput || undefined,
          toolIndex: String(tp.Index ?? "") || undefined,
          chunk: Number(tp.Chunk ?? 0) || undefined,
        });
        actBlk.durationMs = undefined;
      }

      const combinedTrace = buildCombinedThoughtTrace(tel);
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
          desktopStream: env.delivery?.streamId, turnSeq: env.delivery?.turnSeq,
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
      if (env.delivery)
        s = { ...s, appliedBytes: (s.appliedBytes ?? 0) + new TextEncoder().encode(delta).length };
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
        const itemId = String(payload.ItemID ?? payload.itemId ?? "");
        if (tel.itemId !== itemId) {
          tel.itemId = itemId;
          tel.parser = new InlineStream();
          tel.checkpoint = undefined;
          tel.inlineRunStartIdx = tel.inlineRunSeq = undefined;
          tel.activeTextBlockId = undefined;
        }
      }
      const stats = metrics();
      const start = stats ? performance.now() : 0;
      const before = tel.parser.scanned;
      const segs = !isReason ? tel.parser.push(delta) : [];
      const lastSegment = segs.at(-1);
      const hasInlineThink = segs.length > 1 || lastSegment?.kind === "thought";
      const split = hasInlineThink
        ? {
            visible: segs.find((seg) => seg.kind === "text" && seg.content.trimStart())?.content ?? "",
            inOpenThink: lastSegment?.kind === "thought" && lastSegment.open,
          }
        : projectSegments(segs);
      if (!isReason) {
        if (hasInlineThink || tel.checkpoint) {
          closeActiveThinkingStep(tel, nowMs);
          if (tel.inlineRunStartIdx === undefined && tel.activeTextBlockId) {
            const prevIdx = tel.blocks.findIndex((b) => b.kind === "text" && b.id === tel.activeTextBlockId);
            if (prevIdx >= 0) {
              tel.inlineRunStartIdx = prevIdx;
              tel.inlineRunSeq = env.seq;
            }
          }
          syncInlineTextRunBlocks(tel, segs, nowMs, env.seq);
          if (!hasInlineThink) tel.checkpoint = undefined;
          if (hasInlineThink) {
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
      const combinedTrace = buildCombinedThoughtTrace(tel);
      const from = Math.max(
        0,
        Math.min(tel.snapshot?.length ?? 0, tel.blocks.length) - (hasInlineThink ? 2 : 1),
      );
      const published = publishTail(tel, from);
      const snapshotBlocks = published.blocks.length ? published.blocks : undefined;
      const snapshotSteps = published.steps;
      const combinedText = published.text;
      if (stats) {
        stats.parsed?.push([env.delivery?.deliveryNo ?? 0, Date.now(), delta.length]);
        stats.scanned += tel.parser.scanned - before;
        stats.parseMs += performance.now() - start;
      }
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
          thoughtTrace: combinedTrace.length > 0 ? combinedTrace : undefined,
          activitySteps: snapshotSteps.length > 0 ? snapshotSteps : undefined,
          blocks: snapshotBlocks,
          content: combinedText,
          thoughtDurationMs: combinedText ? (target.thoughtDurationMs ?? tel.stepReasonDurationMs) : undefined,
          tokens: liveSpeed.outputTokens,
          tps: liveSpeed.tokensPerSecond,
        };
      } else {
        msgs.push({
          id: `stream-${sid}-${env.seq}`,
          desktopStream: env.delivery?.streamId, turnSeq: env.delivery?.turnSeq,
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
      const rawInput = Number(usageObj.InputTokens ?? usageObj.inputTokens ?? 0);
      const outTok = Number(usageObj.OutputTokens ?? usageObj.outputTokens ?? 0);
      const cachedTok = Number(usageObj.CachedTokens ?? usageObj.cachedTokens ?? 0);
      const rawCW = usageObj.CacheWriteTokens ?? usageObj.cacheWriteTokens;
      const cw = rawCW === null || rawCW === undefined ? null : Number(rawCW);
      const ctxUsed = Number(usageObj.ContextUsed ?? usageObj.contextUsed ?? 0);
      const ctxWin = Number(usageObj.ContextWindow ?? usageObj.contextWindow ?? 0);

      const tel = ensureTurnTelemetry(sid, nowMs);
      const physicalWindow = s.physicalWindow || ctxWin || s.contextWindowTokens || 128000;
      const nextWindow = s.windowCap ? Math.min(physicalWindow, s.windowCap) : physicalWindow;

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

      // Native prompt totals include the cached subset. ACP sidecar counters are disjoint.
      const nativeUsage = s.model !== "Fusion" && /^(api|gpt|grok):/i.test(usageModelKey);
      const inTok = nativeUsage ? Math.max(0, rawInput - cachedTok - (cw ?? 0)) : rawInput;

      // Deduplicate repeated or monotonically cumulative MODEL_USAGE frames within the same inference call
      // (keyed by usageStepSeq incremented on MODEL_FINISHED — never stepIndex, so mid-turn permission prompts
      // in Ask mode never reset the cumulative series and double-count whole-turn ACP DataUsage).
      const seriesKey = `${tel.usageStepSeq}:${usageModelKey || "_"}`;
      const prevSeen = tel.lastUsageBySeries.get(seriesKey);
      const isEstimateToExactCacheSplit =
        Boolean(prevSeen) &&
        prevSeen!.cacheRead === 0 &&
        cachedTok > 0 &&
        inTok < prevSeen!.input;
      const isCumulativeOrDup =
        Boolean(prevSeen) &&
        inTok >= prevSeen!.input &&
        outTok >= prevSeen!.output &&
        cachedTok >= prevSeen!.cacheRead &&
        (cw === null || cw >= prevSeen!.cacheWrite);
      const deltaIn = isEstimateToExactCacheSplit
        ? inTok - prevSeen!.input
        : isCumulativeOrDup
          ? inTok - prevSeen!.input
          : inTok;
      const deltaOut = isEstimateToExactCacheSplit
        ? Math.max(0, outTok - prevSeen!.output)
        : isCumulativeOrDup
          ? outTok - prevSeen!.output
          : outTok;
      const deltaCached = isEstimateToExactCacheSplit
        ? cachedTok
        : isCumulativeOrDup
          ? cachedTok - prevSeen!.cacheRead
          : cachedTok;
      const deltaCW =
        cw !== null
          ? isEstimateToExactCacheSplit
            ? Math.max(0, cw - prevSeen!.cacheWrite)
            : isCumulativeOrDup
              ? cw - prevSeen!.cacheWrite
              : cw
          : null;
      tel.lastUsageBySeries.set(seriesKey, {
        input: inTok,
        output: isEstimateToExactCacheSplit ? Math.max(prevSeen!.output, outTok) : outTok,
        cacheRead: cachedTok,
        cacheWrite:
          cw ?? (isCumulativeOrDup || isEstimateToExactCacheSplit ? prevSeen!.cacheWrite : 0),
      });
      if (deltaOut > 0) {
        tel.reportedOutTokens += deltaOut;
      }
      const nextSpeed = buildLiveSpeed(tel, tel.reportedOutTokens, nowMs);

      let totalDeltaIn = deltaIn;
      let totalDeltaOut = deltaOut;
      let totalDeltaCached = deltaCached;
      let totalDeltaCW: number | null = deltaCW;

      // Root context occupancy MUST remain isolated to the root model's window (never inflate with subModels).
      const used =
        ctxUsed > 0
          ? ctxUsed
          : inTok + cachedTok + (cw ?? 0) + outTok;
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

      const nextByModel: Record<string, number> = { ...s.usage.byModel };
      const nextModelDetails: Record<string, typeof s.usage.modelDetails[string]> = {
        ...s.usage.modelDetails,
      };
      if (usageModelKey && usageModelKey.toLowerCase() !== "fusion") {
        const nextDet = {
          input: Math.max(0, (nextModelDetails[usageModelKey]?.input ?? 0) + deltaIn),
          output: Math.max(0, (nextModelDetails[usageModelKey]?.output ?? 0) + deltaOut),
          cacheWrite:
            deltaCW !== null
              ? Math.max(0, (nextModelDetails[usageModelKey]?.cacheWrite ?? 0) + deltaCW)
              : (nextModelDetails[usageModelKey]?.cacheWrite ?? null),
          cacheRead: Math.max(0, (nextModelDetails[usageModelKey]?.cacheRead ?? 0) + deltaCached),
        };
        const nextModelTotal =
          nextDet.input + nextDet.output + nextDet.cacheRead + (nextDet.cacheWrite ?? 0);
        if (nextModelTotal > 0 || nextModelDetails[usageModelKey]) {
          nextModelDetails[usageModelKey] = nextDet;
          nextByModel[usageModelKey] = nextModelTotal;
        }
      }

      // Fold auxiliary/sub-agent model usage (Usage.SubModels) incrementally into aggregate totals & per-model slices.
      let subDeltaIn = 0;
      let subDeltaOut = 0;
      let subDeltaCached = 0;
      let subDeltaCW: number | null = null;
      const rawSubModels = (usageObj.SubModels ?? usageObj.subModels) as
        | Record<string, Record<string, unknown>>
        | undefined;
      if (rawSubModels && typeof rawSubModels === "object") {
        for (const [rawSubKey, subObj] of Object.entries(rawSubModels)) {
          const subModelKey = rawSubKey.trim();
          if (!subModelKey || subModelKey.toLowerCase() === "fusion" || !subObj || typeof subObj !== "object") {
            continue;
          }
          const sIn = Number(subObj.inputTokens ?? subObj.InputTokens ?? 0) || 0;
          const sOut = Number(subObj.outputTokens ?? subObj.OutputTokens ?? 0) || 0;
          const sCache = Number(subObj.cachedTokens ?? subObj.CachedTokens ?? 0) || 0;
          const sRawCW = subObj.cacheWriteTokens ?? subObj.CacheWriteTokens;
          const sCW = sRawCW === null || sRawCW === undefined ? null : Number(sRawCW) || 0;

          const prevSub = tel.lastSubModelUsage.get(subModelKey);
          const dSubIn = prevSub ? Math.max(0, sIn - prevSub.input) : sIn;
          const dSubOut = prevSub ? Math.max(0, sOut - prevSub.output) : sOut;
          const dSubCache = prevSub ? Math.max(0, sCache - prevSub.cacheRead) : sCache;
          const dSubCW =
            sCW !== null ? (prevSub ? Math.max(0, sCW - prevSub.cacheWrite) : sCW) : null;
          tel.lastSubModelUsage.set(subModelKey, {
            input: Math.max(prevSub?.input ?? 0, sIn),
            output: Math.max(prevSub?.output ?? 0, sOut),
            cacheRead: Math.max(prevSub?.cacheRead ?? 0, sCache),
            cacheWrite: Math.max(prevSub?.cacheWrite ?? 0, sCW ?? 0),
          });

          const subDeltaTotal = dSubIn + dSubOut + dSubCache + (dSubCW ?? 0);
          if (subDeltaTotal <= 0) continue;
          totalDeltaIn += dSubIn;
          totalDeltaOut += dSubOut;
          totalDeltaCached += dSubCache;
          subDeltaIn += dSubIn;
          subDeltaOut += dSubOut;
          subDeltaCached += dSubCache;
          if (dSubCW !== null && (dSubCW > 0 || s.usage.cacheWrite !== null || deltaCW !== null)) {
            totalDeltaCW = (totalDeltaCW ?? 0) + dSubCW;
          }
          if (
            dSubCW !== null &&
            (dSubCW > 0 || (s.usage.subCacheWrite !== null && s.usage.subCacheWrite !== undefined))
          ) {
            subDeltaCW = (subDeltaCW ?? 0) + dSubCW;
          }
          nextByModel[subModelKey] = (nextByModel[subModelKey] ?? 0) + subDeltaTotal;
          nextModelDetails[subModelKey] = {
            input: (nextModelDetails[subModelKey]?.input ?? 0) + dSubIn,
            output: (nextModelDetails[subModelKey]?.output ?? 0) + dSubOut,
            cacheWrite:
              dSubCW !== null
                ? (nextModelDetails[subModelKey]?.cacheWrite ?? 0) + dSubCW
                : (nextModelDetails[subModelKey]?.cacheWrite ?? null),
            cacheRead: (nextModelDetails[subModelKey]?.cacheRead ?? 0) + dSubCache,
          };
        }
      }

      const nextIn = Math.max(0, s.usage.input + totalDeltaIn);
      const nextOut = Math.max(0, s.usage.output + totalDeltaOut);
      const nextCached = Math.max(0, s.usage.cacheRead + totalDeltaCached);
      const nextCW =
        totalDeltaCW !== null
          ? Math.max(0, (s.usage.cacheWrite ?? 0) + totalDeltaCW)
          : s.usage.cacheWrite;
      const nextSubIn = (s.usage.subInput ?? 0) + subDeltaIn;
      const nextSubOut = (s.usage.subOutput ?? 0) + subDeltaOut;
      const nextSubCached = (s.usage.subCached ?? 0) + subDeltaCached;
      const nextSubCW =
        subDeltaCW !== null
          ? (s.usage.subCacheWrite ?? 0) + subDeltaCW
          : (s.usage.subCacheWrite ?? null);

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
          subInput: nextSubIn,
          subOutput: nextSubOut,
          subCached: nextSubCached,
          subCacheWrite: nextSubCW,
          byModel: nextByModel,
          modelDetails: nextModelDetails,
        },
        messages: msgs,
      };
    }

    if (env.kind === WITTY_KIND.MODEL_FINISHED) {
      // Intermediate model step completion inside an active turn: advance usage epoch so the next model step
      // starts a fresh accounting series, update speed/token metrics, and never overwrite "asking" runState.
      const tel = liveTurnTelemetryMap.get(sid);
      let stepSpeed = s.speed;
      if (tel) {
        tel.usageStepSeq += 1;
        if (tel.reportedOutTokens > 0 || tel.streamedTextChars > 0 || tel.streamedReasonChars > 0) {
          stepSpeed = buildLiveSpeed(tel, tel.reportedOutTokens, nowMs);
        }
      }
      return {
        ...s,
        runState: s.runState === "asking" ? "asking" : "working",
        updatedAgo: "now",
        lastTps: stepSpeed.tokensPerSecond || s.lastTps,
        speed: stepSpeed,
        messages: s.messages.map((m) =>
          m.streaming
            ? {
                ...m,
                tokens: stepSpeed.outputTokens || m.tokens,
                tps: stepSpeed.tokensPerSecond || m.tps,
              }
            : m,
        ),
      };
    }

    if (env.kind === WITTY_KIND.SESSION_TURN_DONE) {
      s = {...s,lastRenderedStream:env.delivery?.streamId,activeTurnId:undefined,execution:undefined};
      userStoppedSessions.delete(sid);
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
        if(!env.delivery)liveTurnTelemetryMap.delete(sid);
      }
      const doneTurnSeq =
        Number(payload.turnSeq ?? payload.TurnSeq ?? 0) || tel?.turnSeq || undefined;
      const incompleteReason =
        String(payload.incompleteReason ?? payload.IncompleteReason ?? "").trim() || undefined;
      const deliveredClock = formatClock(env.ts);
      const stepTurnMs = tel ? Math.max(100, nowMs - tel.stepStartedAt) : undefined;
      // Only inspect trailing user bubbles after the last assistant message so stale failed historical bubbles never lock runState="working".
      let hasSteeredFollowUpPending = false;
      for (let i = s.messages.length - 1; i >= 0; i--) {
        const msg = s.messages[i]!;
        if (msg.role === "assistant") break;
        if (msg.role === "user" && msg.steeringPending && msg.deliveryState === "sending") {
          hasSteeredFollowUpPending = true;
          break;
        }
      }
      let attachedIncomplete = false;
      const nextMessages = s.messages.map((m) => {
        if (m.role === "user" && m.goalMode && m.goalState === "active") {
          return { ...m, goalState: "completed" as const };
        }
        if (!m.streaming) return m;
        attachedIncomplete = true;
        const ownElapsedMs = m.thoughtStartedAt
          ? Math.max(100, nowMs - m.thoughtStartedAt)
          : stepTurnMs;
        return {
          ...m,
          turnSeq: doneTurnSeq ?? m.turnSeq,
          desktopStream: env.delivery?.streamId ?? m.desktopStream, deliveryNo:env.delivery?.deliveryNo,
          streaming: false,
          deliveryState: "delivered" as const,
          backendConfirmed: true,
          timestamp: deliveredClock,
          incompleteReason: incompleteReason ?? m.incompleteReason,
          activitySteps: finalizeActivitySteps(m.activitySteps, nowMs, "done"),
          blocks: finalizeMessageBlocks(m.blocks, nowMs, "done"),
          thoughtDurationMs:
            m.failed || m.specialCard?.kind === "error"
              ? undefined
              : m.thoughtDurationMs ??
                finalStepReasonMs ??
                (m.content.trim().length > 0 || Boolean(m.thoughtTrace?.length) || Boolean(m.activitySteps?.length)
                  ? ownElapsedMs
                  : undefined),
          tokens: finalSpeed.outputTokens || m.tokens,
          tps: finalSpeed.tokensPerSecond || m.tps,
        };
      });
      if (incompleteReason && !attachedIncomplete) {
        nextMessages.push({
          id: `${sid}-t${doneTurnSeq ?? env.seq}-a`,
          turnSeq: doneTurnSeq,
          role: "assistant",
          authorName: "Iris",
          modelName: s.model,
          avatarUrl,
          timestamp: deliveredClock,
          deliveryState: "delivered",
          backendConfirmed: true,
          content: "",
          incompleteReason,
        });
      }
      return {
        ...s,
        turnCount:
          doneTurnSeq && doneTurnSeq > (s.turnCount ?? 0) ? doneTurnSeq : s.turnCount,
        runState: hasSteeredFollowUpPending ? "working" : "done",
        runtimeAgents: settleRuntimeAgents(s.runtimeAgents, "idle"),
        activeGoal: null,
        updatedAgo: "now",
        lastTps: finalSpeed.tokensPerSecond || s.lastTps,
        speed: finalSpeed,
        messages: nextMessages,
      };
    }

    if (env.kind === WITTY_KIND.CAPSULE_COMPACT_DONE && env.payload) {
      const cp = env.payload as Record<string, unknown>;
      const tokensAfter = Number(cp.TokensAfter ?? cp.tokensAfter ?? 0);
      if (tokensAfter >= 0) {
        const win = s.contextWindowTokens > 0 ? s.contextWindowTokens : 128000;
        const pct = Math.min(100, Math.max(0, Math.round((tokensAfter / win) * 100)));
        return {
          ...s,
          compactProgress: undefined,
          compactSeq: env.seq,
          contextUsedTokens: tokensAfter,
          contextPercent: pct,
          contextTokensLabel: `${pct}% · ${Math.round(tokensAfter / 1000)}K/${Math.round(win / 1000)}K`,
        };
      }
      return s;
    }

    if (env.kind === WITTY_KIND.SYSTEM_NOTICE) {
      const noticeText = String(payload.message ?? payload.Message ?? "").trim();
      const noticeCode = String(payload.code ?? payload.Code ?? "NOTICE").trim();
      if (!noticeText) return s;
      const noticeId = `notice-${sid}-${env.seq}`;
      if (s.messages.some((m) => m.id === noticeId)) return s;
      return {
        ...s,
        messages: [
          ...s.messages,
          {
            id: noticeId,
            role: "assistant",
            authorName: "Iris",
            modelName: s.model,
            avatarUrl,
            timestamp: formatClock(env.ts),
            deliveryState: "delivered",
            content: "",
            specialCard: {
              kind: "notice",
              code: noticeCode,
              title: "System Notice",
              body: noticeText,
            },
          },
        ],
      };
    }

    if (env.kind === WITTY_KIND.SYSTEM_ERROR) {
      userStoppedSessions.delete(sid);
      // ACP can reject the actual branch after initialization. Restore the pending input in that case.
      const pendingRetry = Boolean(payload.pendingRetry ?? payload.PendingRetry);
      const pendingId = String(payload.pendingTurnId ?? payload.PendingTurnID ?? "");
      const tel = liveTurnTelemetryMap.get(sid);
      const retry = tel?.retry;
      const retryUser = pendingRetry && retry?.user;
      liveTurnTelemetryMap.delete(sid);
      const messages = retryUser ? s.messages.map((m) => m.id === retryUser.id ? retryUser : m) : s.messages;
      const msgText = String(payload.message ?? payload.Message ?? "Provider error");
      const rawCode = String(payload.code ?? payload.Code ?? "").trim();
      const errClientMsgId = String(payload.clientMessageId ?? payload.ClientMessageID ?? "").trim();
      const failedId = errClientMsgId || retry?.user.id || tel?.clientMessageId;
      const lastUser = messages.find((m) => m.role === "user" &&
        (pendingRetry ? !!pendingId && m.pendingTurnId === pendingId : m.id === failedId));
      const priorCard = pendingRetry
        ? retry?.card ?? messages.find((m) => m.specialCard?.kind === "error" && m.specialCard.pendingTurnId === pendingId)?.specialCard
        : retry?.strip ? undefined : retry?.card;
      const hasAttachments = priorCard?.hasAttachments ?? Boolean(lastUser?.attachments?.length || lastUser?.contextChips?.length);
      const canRetryText = priorCard?.canRetryText ?? Boolean(lastUser?.content.trim());
      const isCancelled =
        rawCode === "ERR_TURN_CANCELLED" ||
        /\b(context canceled|context cancelled|user cancel|cancelled by user|canceled by user|turn cancel|aborted by user)\b|^cancel(?:led|ed)?$/i.test(
          msgText.trim(),
        );
      const errCode = rawCode || (isCancelled ? "ERR_TURN_CANCELLED" : "ERR_SESSION_RUNTIME");
      const isUnexecutableTurnErr = !pendingRetry &&
        ((!pendingId && !!errClientMsgId) || errCode === "ERR_MESSAGE_TOO_LARGE" || errCode === "ERR_TURN_OVERSIZE");
      const allowPendingRetry = !!pendingId && !!lastUser && !isUnexecutableTurnErr;
      const baseMsgs = messages.filter((m) => {
        if (isUnexecutableTurnErr && errClientMsgId && m.id === errClientMsgId) return false;
        if (allowPendingRetry && m.specialCard?.kind === "error" && m.specialCard.pendingTurnId === pendingId) return false;
        return true;
      });
      const updatedMsgs = baseMsgs.map((m): ChatMessage => {
        if (m === lastUser && allowPendingRetry) {
          if (pendingRetry) return m;
          return { ...m, pendingTurnId: pendingId, deliveryState: "failed", steeringPending: false,
            goalState: m.goalMode ? "failed" : m.goalState };
        }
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
        if (m.role === "user" && !m.steeringPending && m.goalMode && m.goalState === "active") {
          return { ...m, goalState: "failed" as const };
        }
        return m;
      });
      const errCardMsg: ChatMessage = {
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
          code: errCode,
          title: isCancelled ? "Turn Interrupted" : "Runtime Error",
          body: msgText,
          hasAttachments: allowPendingRetry ? hasAttachments : false,
          canRetryText: allowPendingRetry ? canRetryText : false,
          continueId: payload.continueId ? String(payload.continueId) : undefined,
          needsReview: Boolean(payload.needsReview),
          pendingTurn: allowPendingRetry && !payload.continueId && !payload.needsReview,
          pendingTurnId: allowPendingRetry ? pendingId : undefined,
        },
      };
      // Insert the error card strictly BEFORE the first trailing steeringPending user bubble so queued steers stay below it.
      const firstPendingSteerIdx = updatedMsgs.findIndex(
        (m) => m.role === "user" && Boolean(m.steeringPending),
      );
      const nextMsgs =
        firstPendingSteerIdx >= 0
          ? [
              ...updatedMsgs.slice(0, firstPendingSteerIdx),
              errCardMsg,
              ...updatedMsgs.slice(firstPendingSteerIdx),
            ]
          : [...updatedMsgs, errCardMsg];
      return {
        ...s,
        activeTurnId: undefined, execution: undefined,
        runState: firstPendingSteerIdx >= 0 ? "working" : isCancelled ? "idle" : "error",
        runtimeAgents: settleRuntimeAgents(
          s.runtimeAgents,
          isCancelled ? "idle" : "error",
        ),
        activeGoal: null,
        subtitle: [formatTelemetryModelName(s.model) || s.model, msgText].filter(Boolean).join(" · "),
        messages: nextMsgs,
      };
    }

    return s;
  });
  appliedFrameCache.set(env, { prev: sessions, next: nextSessions });
  return nextSessions;
}

export function applyInteractionEvent(
  sessions: SessionRecord[],
  ev: InteractionEventDTO,
  avatarUrl: string,
): SessionRecord[] {
  const cached = appliedInteractCache.get(ev);
  if (cached && cached.prev === sessions) {
    return cached.next;
  }
  const nowMs = Date.now();
  const clock = new Date(nowMs).toTimeString().slice(0, 5);
  const nextSessions: SessionRecord[] = sessions.map((s): SessionRecord => {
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
            command: ev.command || undefined,
            paths: ev.paths && ev.paths.length > 0 ? ev.paths : undefined,
            rawInput: ev.rawInput || undefined,
            privateZoneWarning: Boolean(ev.privateZoneWarning),
            disableRemember: Boolean(ev.disableRemember),
            alwaysOnlyWarning: Boolean(ev.alwaysOnlyWarning),
            options: (ev.options ?? []).map((o) => ({
              id: o.id,
              label: o.label,
              hint: o.description,
              kind: o.kind,
            })),
          },
        },
      ],
    };
  });
  appliedInteractCache.set(ev, { prev: sessions, next: nextSessions });
  return nextSessions;
}

