// Inline <think> parser, tool activity classifier, activity step summaries, and execution plan extractor.
import { WITTY_KIND } from "./events";
import type {
  ActivityCategory,
  ActivityStep,
  ChatMessageBlock,
  LanguageCode,
  PlanStepItem,
  SessionPlan,
} from "./types";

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
  if (!raw.includes('<')) return [{kind:'text', content:raw}];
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
  return projectSegments(parseInlineThinkSegments(raw));
}

export function projectSegments(segs: InlineThinkSegment[]) {
  if (segs.length === 1 && segs[0]?.kind === 'text') {
    return {thoughts:[] as string[],visible:segs[0].content.trimStart(),inOpenThink:false};
  }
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

export function cloneActivitySteps(steps: ActivityStep[]): ActivityStep[] {
  return steps.map((s) => ({ ...s }));
}

export function cloneMessageBlocks(blocks: ChatMessageBlock[]): ChatMessageBlock[] {
  return blocks.map((b) =>
    b.kind === "activity"
      ? { ...b, steps: cloneActivitySteps(b.steps) }
      : { ...b },
  );
}

export function finalizeActivitySteps(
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

export function finalizeMessageBlocks(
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

export function flattenTextFromBlocks(blocks: ChatMessageBlock[]): string {
  return blocks
    .filter((b): b is Extract<ChatMessageBlock, { kind: "text" }> => b.kind === "text")
    .map((b) => b.content.trim())
    .filter(Boolean)
    .join("\n\n");
}

export function flattenActivityStepsFromBlocks(blocks: ChatMessageBlock[]): ActivityStep[] {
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

export function parseLooseJSONObj(raw: unknown): Record<string, unknown> | null {
  if (!raw) return null;
  if (typeof raw === "object" && !Array.isArray(raw)) {
    return raw as Record<string, unknown>;
  }
  if (typeof raw === "string") {
    const t = raw.trim();
    const tryParse = (candidate: string): Record<string, unknown> | null => {
      try {
        const parsed = JSON.parse(candidate);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          return parsed as Record<string, unknown>;
        }
      } catch {
        return null;
      }
      return null;
    };
    if (t.startsWith("{")) {
      const direct = tryParse(t);
      if (direct) return direct;
    }
    const first = t.indexOf("{");
    const last = t.lastIndexOf("}");
    if (first >= 0 && last > first) {
      return tryParse(t.slice(first, last + 1));
    }
  }
  return null;
}


