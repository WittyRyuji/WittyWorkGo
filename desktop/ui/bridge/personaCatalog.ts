// AI-tan persona lineage detection (16 canonical close-ups + AAF packs) and runtime sub-agent roster projection.
import type { AafInstalledPackDTO } from "./events";
import type {
  ActivityStep,
  AgentSeat,
  AgentTraceStep,
  ProviderSummary,
  RuntimePreferences,
} from "./types";
import { parseLooseJSONObj } from "./activityExtractor";
import { formatTelemetryModelName, modelMatchesKey } from "./modelCatalog";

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
  if (/^(manage_subagents|send_message|define_subagent|list_subagents)$/i.test(trimmed)) {
    return true;
  }
  if (/^(get-childitem|set-location|select-string|git\s+|go\s+|npm\s+|powershell|cmd\s+)/i.test(trimmed)) {
    return true;
  }
  return false;
}

function extractSubAgentTokenUsage(
  outputObj: Record<string, unknown> | null,
): { input: number; output: number; cacheRead: number; total: number } | undefined {
  if (!outputObj) return undefined;
  const u = (outputObj.usage ?? outputObj.tokenUsage ?? outputObj) as Record<string, unknown>;
  const input = Number(u.inputTokens ?? u.input_tokens ?? u.input ?? 0) || 0;
  const output = Number(u.outputTokens ?? u.output_tokens ?? u.output ?? 0) || 0;
  const cacheRead = Number(u.cachedTokens ?? u.cached_tokens ?? u.cacheRead ?? 0) || 0;
  const total = Number(u.totalTokens ?? u.total_tokens ?? u.tokensUsed ?? input + output + cacheRead) || 0;
  if (total <= 0 && input <= 0 && output <= 0 && cacheRead <= 0) return undefined;
  return { input, output, cacheRead, total: total || input + output + cacheRead };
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

const CHILD_TOOL_STOPWORDS = new Set([
  "read",
  "file",
  "files",
  "line",
  "lines",
  "path",
  "startline",
  "endline",
  "command",
  "commandline",
  "query",
  "pattern",
  "tool",
  "search",
  "list",
  "dir",
  "run",
  "true",
  "false",
  "null",
  "development",
  "users",
  "windows",
  "appdata",
  "local",
  "roaming",
  "src",
  "index",
  "test",
  "spec",
  "json",
  "yaml",
  "toml",
  "txt",
  "utf8",
  "get",
  "set",
]);

function extractChildToolMatchTokens(rawTitle: string, rawInput: unknown): string[] {
  const parts: string[] = [];
  if (rawTitle) parts.push(rawTitle);
  if (typeof rawInput === "string") {
    parts.push(rawInput.slice(0, 600));
  } else if (rawInput && typeof rawInput === "object") {
    try {
      parts.push(JSON.stringify(rawInput).slice(0, 600));
    } catch {
      // Ignore non-serializable input.
    }
  }
  const combined = parts.join(" ").toLowerCase();
  if (!combined) return [];
  const seen = new Set<string>();
  const matches = combined.match(/[a-z0-9_.-]{3,}/g) ?? [];
  for (const rawTok of matches) {
    const tok = rawTok.replace(/^[.-]+|[.-]+$/g, "");
    if (tok.length < 3 || CHILD_TOOL_STOPWORDS.has(tok) || /^\d+$/.test(tok)) continue;
    seen.add(tok);
    if (seen.size >= 24) break;
  }
  return Array.from(seen);
}

function findBestUnboundSeatIndex(
  list: AgentSeat[],
  rawTitle: string,
  rawInput: unknown,
  historical?: boolean,
): number {
  const candidates: number[] = [];
  for (let i = 0; i < list.length; i++) {
    const seat = list[i]!;
    if (seat.conversationId) continue;
    if (!historical && seat.status !== "running") continue;
    candidates.push(i);
  }
  if (candidates.length === 0) return -1;
  if (candidates.length === 1) return candidates[0]!;
  const tokens = extractChildToolMatchTokens(rawTitle, rawInput);
  if (tokens.length === 0) return candidates[0]!;
  let bestIdx = candidates[0]!;
  let bestScore = 0;
  for (const idx of candidates) {
    const seat = list[idx]!;
    const haystack = `${seat.name} ${seat.roleLabel} ${seat.brief ?? ""} ${seat.activity}`.toLowerCase();
    let score = 0;
    for (const tok of tokens) {
      if (haystack.includes(tok)) {
        score += tok.includes(".") ? 3 : 1;
      }
    }
    if (score > bestScore) {
      bestScore = score;
      bestIdx = idx;
    }
  }
  return bestIdx;
}

/**
 * Resolves a sub-agent's raw model string (including ACP tier aliases such as "pro", "flash",
 * "flash_lite", and "inherit") into a human-readable model label backed by the active provider catalog.
 */
export function resolveSubAgentModelLabel(
  rawModel: string,
  effectiveMainModel: string,
  providers: ProviderSummary[] = [],
  prefs?: Pick<RuntimePreferences, "fusionMain" | "fusionWorkers" | "fusionLights">,
): string {
  const cleanRaw = (rawModel || "").trim();
  const lowerRaw = cleanRaw.toLowerCase();
  const cleanMain = (effectiveMainModel || "").trim();

  const formatConcrete = (id: string): string => {
    const trimmed = (id || "").trim();
    const low = trimmed.toLowerCase();
    if (!trimmed || low === "fusion" || low === "inherit") return "";
    return formatTelemetryModelName(trimmed, providers) || trimmed;
  };

  const mainLabel =
    formatConcrete(cleanMain) ||
    formatConcrete(prefs?.fusionMain?.model || "");

  const mainProvider =
    cleanMain
      ? providers.find((p) => p.models.some((m) => modelMatchesKey(m, cleanMain)))
      : undefined;

  if (!cleanRaw || lowerRaw === "inherit" || lowerRaw === "fusion") {
    return mainLabel || "Default";
  }

  if (lowerRaw === "pro") {
    const proModel = mainProvider?.models.find(
      (m) => /\bpro\b/i.test(`${m.id} ${m.label}`) && !/flash/i.test(`${m.id} ${m.label}`),
    );
    if (proModel) return formatConcrete(proModel.id);
    if (mainLabel) {
      return /\bpro\b/i.test(mainLabel) ? mainLabel : `${mainLabel} · Pro`;
    }
    return "Pro";
  }

  if (lowerRaw === "flash") {
    const flashModel = mainProvider?.models.find(
      (m) => /flash/i.test(`${m.id} ${m.label}`) && !/lite/i.test(`${m.id} ${m.label}`),
    );
    if (flashModel) return formatConcrete(flashModel.id);
    const workerModel = formatConcrete(prefs?.fusionWorkers?.[0]?.model || "");
    if (workerModel) return workerModel;
    if (detectPersonaLineage(cleanMain.toLowerCase()) === "google") return "Gemini Flash";
    return mainLabel ? `${mainLabel} · Flash` : "Flash";
  }

  if (lowerRaw === "flash_lite" || lowerRaw === "flash-lite") {
    const liteModel = mainProvider?.models.find(
      (m) => /flash[-_\s]?lite|\blite\b/i.test(`${m.id} ${m.label}`),
    );
    if (liteModel) return formatConcrete(liteModel.id);
    const lightModel = formatConcrete(prefs?.fusionLights?.[0]?.model || "");
    if (lightModel) return lightModel;
    if (detectPersonaLineage(cleanMain.toLowerCase()) === "google") return "Gemini Flash Lite";
    return mainLabel ? `${mainLabel} · Flash Lite` : "Flash Lite";
  }

  return formatTelemetryModelName(cleanRaw, providers) || cleanRaw;
}

export function upsertRuntimeSubAgentFromTool(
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
  const hasExistingSeat = Boolean(
    prevAgents?.some((a) => a.id === seatId || a.activeCallId === params.callId),
  );
  const normName = (params.rawName || "").trim().toLowerCase();
  const titleTrim = (params.rawTitle || "").trim();
  const runToken = /^run\s+([a-z0-9_.:/-]+)/i.exec(titleTrim)?.[1]?.toLowerCase() ?? "";

  // Route namespaced ACP child tool calls ("<conversationId>:call_...") directly into the matching sub-agent's live trace
  // before generic tool filters drop them, and NEVER spawn a new seat from child tool calls.
  const childCallMatch =
    /^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}):/i.exec(params.callId);
  if (childCallMatch && prevAgents && prevAgents.length > 0) {
    const ownerConvId = childCallMatch[1]!;
    const cleanedList = prevAgents.filter((a) => !isSuspiciousCommandName(a.name));
    let ownerIdx = cleanedList.findIndex(
      (a) => a.conversationId && a.conversationId.toLowerCase() === ownerConvId.toLowerCase(),
    );
    // Some ACP hosts (e.g. Antigravity) omit conversationId from invoke_subagent's rawOutput and emit
    // namespaced child tool calls directly; auto-bind the UUID to the best-matching unbound sub-agent seat.
    if (ownerIdx < 0) {
      ownerIdx = findBestUnboundSeatIndex(cleanedList, titleTrim, params.rawInput, params.historical);
    }
    if (ownerIdx >= 0) {
      const owner = cleanedList[ownerIdx]!;
      const stepId = `child-${params.callId}`;
      const label = titleTrim || normName || "Tool";
      const outPreview =
        typeof params.rawOutput === "string"
          ? params.rawOutput.trim().slice(0, 220)
          : "";
      const step: AgentTraceStep = {
        id: stepId,
        time: params.clock,
        kind: params.status === "error" ? "error" : "tool",
        label,
        detail: outPreview || (params.status === "done" ? "Completed" : "Running…"),
      };
      const prevSteps = owner.steps ?? [];
      const existingStepIdx = prevSteps.findIndex((st) => st.id === stepId);
      const nextSteps =
        existingStepIdx >= 0
          ? prevSteps.map((st, idx) => (idx === existingStepIdx ? step : st))
          : [...prevSteps, step].slice(-24);
      const nextStepCount =
        existingStepIdx >= 0
          ? Math.max(owner.stepCount ?? prevSteps.length, nextSteps.length)
          : (owner.stepCount ?? prevSteps.length) + 1;
      const nextList = [...cleanedList];
      nextList[ownerIdx] = {
        ...owner,
        conversationId: owner.conversationId || ownerConvId,
        activity: label.slice(0, 72),
        stepCount: nextStepCount,
        steps: nextSteps,
      };
      return nextList;
    }
    return cleanedList;
  }

  // Never misclassify shell commands or file/search tools whose command text happens to mention "subagent"/"task"/"swarm".
  if (!hasExistingSeat && NON_SUBAGENT_TOOL_NAMES.has(normName)) {
    return prevAgents;
  }

  const isDefine = normName === "define_subagent" || runToken === "define_subagent";
  if (isDefine) {
    return prevAgents?.filter((a) => !isSuspiciousCommandName(a.name));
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

  // Drop any legacy polluted seats whose name looks like a raw shell command or control tool.
  const list = [...(prevAgents ?? [])].filter((a) => !isSuspiciousCommandName(a.name));

  // Control tools (manage_subagents / send_message) MUST NEVER fall through to spawn new sub-agent seats,
  // even when the initial streaming tool_call frame arrives before rawInput JSON is populated.
  if (isManage) {
    if (inputObj) {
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
            return { ...ag, status: "idle", activity: "Completed", steps: steps.slice(-16) };
          }
          return ag;
        });
      }
    }
    return list;
  }

  if (isSend) {
    const recipient = String(
      inputObj?.Recipient ??
        inputObj?.recipient ??
        outputObj?.conversationId ??
        outputObj?.conversation_id ??
        "",
    ).trim();
    const msgBody = String(inputObj?.Message ?? inputObj?.message ?? "").trim();
    if (recipient) {
      const idx = list.findIndex((a) => a.conversationId === recipient || a.id === `sub-${recipient}`);
      if (idx >= 0) {
        const existing = list[idx]!;
        const step: AgentTraceStep = {
          id: `msg-${params.callId}`,
          time: params.clock,
          kind: "tool",
          label: "Message dispatched",
          detail: msgBody.slice(0, 260) || "Follow-up instruction sent",
        };
        const prevSteps = existing.steps ?? [];
        const hadStep = prevSteps.some((st) => st.id === step.id);
        const nextSteps = [...prevSteps.filter((st) => st.id !== step.id), step].slice(-24);
        const reportedSendModel = String(outputObj?.model ?? outputObj?.modelId ?? "").trim();
        const parsedSendUsage = extractSubAgentTokenUsage(outputObj);
        const reportedSendSteps = Number(outputObj?.stepCount ?? outputObj?.step_count ?? 0) || 0;
        const reportedSendStatus = String(outputObj?.status ?? "").trim().toLowerCase();
        const nextModel = reportedSendModel
          ? formatTelemetryModelName(reportedSendModel) || reportedSendModel
          : existing.model;
        const nextUsage = parsedSendUsage
          ? {
              input: Math.max(existing.usage?.input ?? 0, parsedSendUsage.input),
              output: Math.max(existing.usage?.output ?? 0, parsedSendUsage.output),
              cacheRead: Math.max(existing.usage?.cacheRead ?? 0, parsedSendUsage.cacheRead),
            }
          : existing.usage;
        const nextTokensUsed = nextUsage
          ? nextUsage.input + nextUsage.output + nextUsage.cacheRead
          : existing.tokensUsed;
        const nextSendStatus: AgentSeat["status"] =
          params.status === "error" || reportedSendStatus === "failed" || reportedSendStatus === "error"
            ? "error"
            : params.historical ||
                reportedSendStatus === "completed" ||
                reportedSendStatus === "cancelled" ||
                reportedSendStatus === "canceled"
              ? "idle"
              : "running";
        list[idx] = {
          ...existing,
          status: nextSendStatus,
          model: nextModel,
          usage: nextUsage,
          tokensUsed: nextTokensUsed,
          activity: msgBody ? msgBody.slice(0, 72) : existing.activity,
          stepCount: Math.max(
            hadStep
              ? Math.max(existing.stepCount ?? prevSteps.length, nextSteps.length)
              : (existing.stepCount ?? prevSteps.length) + 1,
            reportedSendSteps,
          ),
          steps: nextSteps,
          pack: {
            ...existing.pack,
            avatarUrl: reportedSendModel
              ? resolveProviderPersonaAvatar(reportedSendModel, params.fallbackModel)
              : existing.pack.avatarUrl,
            motionLabel:
              nextSendStatus === "running"
                ? "Working"
                : nextSendStatus === "error"
                  ? "Error"
                  : "Standby",
          },
        };
        return list;
      }
    }
    return list;
  }

  // Only swarm(action="add") spawns a worker; status/models/title/kill/model are control calls.
  if (normName === "swarm" || runToken === "swarm") {
    const swarmAction = String(inputObj?.action ?? inputObj?.Action ?? "").toLowerCase();
    if (swarmAction && swarmAction !== "add") {
      return list;
    }
  }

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
          inputObj.tasks !== undefined),
    );
    if (!hasSubagentKeys && !convId) {
      return list;
    }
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

  // Match exact callId / activeCallId / conversationId first so follow-up tool_call_update frames always update
  // the exact reused seat in place; otherwise reuse an idle slot across turns so Team never duplicates one logical sub-agent.
  let existingIdx = list.findIndex(
    (a) =>
      a.id === seatId ||
      a.activeCallId === params.callId ||
      (convId && a.conversationId === convId),
  );
  let matchedRunningSameTask = false;
  if (
    existingIdx < 0 &&
    !params.historical &&
    initialDisplayName &&
    !/^sub-?agent$/i.test(initialDisplayName) &&
    promptBrief
  ) {
    const normInitName = initialDisplayName.trim().toLowerCase();
    const normBrief = promptBrief.trim();
    existingIdx = list.findIndex(
      (a) =>
        a.status === "running" &&
        a.name.trim().toLowerCase() === normInitName &&
        (a.brief ?? "").trim() === normBrief,
    );
    matchedRunningSameTask = existingIdx >= 0;
  }
  if (existingIdx < 0 && initialDisplayName && !/^sub-?agent$/i.test(initialDisplayName)) {
    existingIdx = list.findIndex(
      (a) =>
        a.status === "idle" &&
        a.name.trim().toLowerCase() === initialDisplayName.trim().toLowerCase() &&
        (!convId || !a.conversationId || a.conversationId === convId) &&
        (!params.historical || !a.conversationId || a.conversationId === convId),
    );
  }
  if (existingIdx < 0 && !params.historical) {
    existingIdx = list.findIndex(
      (a) =>
        a.group === inferredGroup &&
        a.status === "idle" &&
        (!convId || !a.conversationId || a.conversationId === convId),
    );
  }
  const prev = existingIdx >= 0 ? list[existingIdx]! : undefined;
  const isSameCall = Boolean(
    prev &&
      (matchedRunningSameTask ||
        prev.id === seatId ||
        prev.activeCallId === params.callId ||
        (convId && prev.conversationId === convId)),
  );
  const isReusedForNewCall = Boolean(prev && !isSameCall);

  const isGenericModelAlias = (m: string): boolean => {
    const low = m.trim().toLowerCase();
    return (
      !low ||
      low === "inherit" ||
      low === "pro" ||
      low === "flash" ||
      low === "flash_lite" ||
      low === "flash-lite" ||
      low === "default" ||
      low === "auto"
    );
  };
  const reportedSubModel = String(outputObj?.model ?? outputObj?.modelId ?? "").trim();
  const prevConcreteModel =
    !isReusedForNewCall && prev?.model && !isGenericModelAlias(prev.model) ? prev.model : "";
  const resolvedModel = reportedSubModel
    ? formatTelemetryModelName(reportedSubModel) || reportedSubModel
    : prevConcreteModel
      ? prevConcreteModel
      : rawModel
        ? rawModel.toLowerCase() === "inherit"
          ? formatTelemetryModelName(params.fallbackModel) || params.fallbackModel || "inherit"
          : rawModel
        : (!isReusedForNewCall ? prev?.model : "") ||
          formatTelemetryModelName(params.fallbackModel) ||
          params.fallbackModel ||
          "inherit";

  const displayName =
    (!isSuspiciousCommandName(roleName) ? roleName : "") ||
    (!isReusedForNewCall ? prev?.name : "") ||
    safeTitleName ||
    (typeName ? `${typeName} Agent` : prev?.name || "Sub-Agent");
  const group = isReusedForNewCall ? inferredGroup : (prev?.group || inferredGroup);
  const accent = groupAccentForSubAgent(group);

  // invoke_subagent is asynchronous: returning a conversationId means the subagent was launched in background,
  // so keep its Team seat in "running" until turn completion/kill/error or explicit terminal status in outputObj.
  const isAsyncSpawn =
    normName === "invoke_subagent" ||
    runToken === "invoke_subagent" ||
    normName === "swarm" ||
    runToken === "swarm" ||
    Boolean(convId);
  const reportedStatus = String(outputObj?.status ?? "").trim().toLowerCase();
  let nextStatus: AgentSeat["status"];
  if (params.status === "error" || reportedStatus === "failed" || reportedStatus === "error") {
    nextStatus = "error";
  } else if (
    params.historical ||
    params.status === "cancelled" ||
    reportedStatus === "completed" ||
    reportedStatus === "cancelled" ||
    reportedStatus === "canceled"
  ) {
    nextStatus = "idle";
  } else if (params.status === "done") {
    nextStatus = isAsyncSpawn ? "running" : "idle";
  } else {
    nextStatus = "running";
  }

  const baseSteps: AgentTraceStep[] = isReusedForNewCall ? [] : [...(prev?.steps ?? [])];
  const nextSteps: AgentTraceStep[] = [...baseSteps];
  let addedSteps = 0;
  const launchStepId = `launch-${params.callId}`;
  if (promptBrief && !nextSteps.some((st) => st.id === launchStepId)) {
    nextSteps.push({
      id: launchStepId,
      time: params.clock,
      kind: "thought",
      label: typeName ? `Assigned · ${typeName}` : "Task Assigned",
      detail: promptBrief.slice(0, 360),
    });
    addedSteps += 1;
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
    else {
      nextSteps.push(outStep);
      addedSteps += 1;
    }
  }
  const baseStepCount = isReusedForNewCall ? 0 : (prev?.stepCount ?? baseSteps.length);
  const reportedStepCount = Number(outputObj?.stepCount ?? outputObj?.step_count ?? 0) || 0;
  const nextStepCount = Math.max(nextSteps.length, baseStepCount + addedSteps, reportedStepCount);

  const activityLine =
    params.status === "error"
      ? outputStr.slice(0, 72) || "Execution error"
      : promptBrief
        ? promptBrief.replace(/\s+/g, " ").slice(0, 76)
        : (!isReusedForNewCall ? prev?.activity : "") ||
          (nextStatus === "running" ? "Running sub-task..." : "Completed");

  const parsedUsage = extractSubAgentTokenUsage(outputObj);
  const nextUsage = parsedUsage
    ? {
        input: parsedUsage.input,
        output: parsedUsage.output,
        cacheRead: parsedUsage.cacheRead,
      }
    : isReusedForNewCall
      ? undefined
      : prev?.usage;
  const nextTokensUsed = parsedUsage
    ? parsedUsage.total
    : isReusedForNewCall
      ? 0
      : (prev?.tokensUsed ?? 0);
  const resolvedAvatar = resolveProviderPersonaAvatar(
    reportedSubModel || resolvedModel,
    params.fallbackModel,
  );
  const updated: AgentSeat = {
    id: prev?.id || seatId,
    group,
    name: displayName,
    mentionHandle: formatAgentMentionHandle(displayName),
    shortCode: makeShortCode(displayName),
    roleLabel: typeName || (!isReusedForNewCall ? prev?.roleLabel : "") || "Sub-Agent",
    status: nextStatus,
    activity: activityLine,
    model: resolvedModel,
    tokensUsed: nextTokensUsed,
    usage: nextUsage,
    brief: promptBrief || (!isReusedForNewCall ? prev?.brief : "") || activityLine,
    conversationId: convId || (isReusedForNewCall ? undefined : prev?.conversationId),
    activeCallId: params.callId,
    stepCount: nextStepCount,
    steps: nextSteps.slice(-24),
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
      accent,
      avatarUrl: reportedSubModel
        ? resolvedAvatar
        : (isReusedForNewCall ? resolvedAvatar : prev?.pack?.avatarUrl) || resolvedAvatar,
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

export function settleRuntimeAgents(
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


