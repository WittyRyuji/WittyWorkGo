// Lightweight zero-dependency Node built-in unit tests for frontend bridge mappers, events, and Markdown sanitizer.
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  applyDataWittyFrame,
  applyInteractionEvent,
  buildUnifiedModelOptions,
  classifyToolActivity,
  detectPreviewFileKind,
  extractSessionPlanFromTool,
  formatAgentMentionHandle,
  formatTelemetryModelName,
  mapDefaultPermissionToMode,
  mapGoSessionDetail,
  mergeDesktopPrefsFromGo,
  resolveProviderPersonaAvatar,
  splitInlineThinkTags,
  summarizeActivitySteps,
} from "./mappers.ts";
import { WITTY_KIND } from "./events.ts";
import { sanitizeMarkdownHtml } from "../component/sanitizeHtml.ts";
import { DEFAULT_RUNTIME_PREFS } from "./client.ts";

describe("bridge/mappers", () => {
  it("normalizes defaultPermission cleanly across legacy and canonical ask/auto/full values", () => {
    assert.equal(mapDefaultPermissionToMode("ask"), "always-ask");
    assert.equal(mapDefaultPermissionToMode("read-only"), "always-ask");
    assert.equal(mapDefaultPermissionToMode("auto"), "auto");
    assert.equal(mapDefaultPermissionToMode("workspace-write"), "auto");
    assert.equal(mapDefaultPermissionToMode("full"), "full-access");
    assert.equal(mapDefaultPermissionToMode("full-access"), "full-access");
  });

  it("merges Go DesktopPrefsDTO including maxImageSide and unified ask/auto/full permission", () => {
    const merged = mergeDesktopPrefsFromGo(DEFAULT_RUNTIME_PREFS, {
      defaultModel: "gpt:gpt-5",
      defaultEffort: "high",
      defaultPermission: "ask",
      followUpMode: "steer",
      maxImageSide: 1280,
      maxAttachmentMB: 120,
      compactAuto: true,
      compactAt: 85,
      maskAuto: true,
      maskKeep: 1,
      maskAt: 50,
      maxStepsEnabled: false,
      maxSteps: 100,
      maxOpenSessions: 3,
      reconnectIntervalSec: 5,
      reconnectLimit: 3,
      soundEnabled: true,
      soundQuestion: "./sound/question.wav",
      soundComplete: "./sound/complete.wav",
      soundError: "./sound/error.wav",
      fusionMain: { model: "", effort: "high" },
      fusionWorkers: [],
      fusionLights: [],
      fusionGroups: [],
      fusionRoleBindings: [],
      fusionPreference: 50,
      fusionMaxSeconds: 600,
      fusionMaxSecondsAdaptive: true,
      fusionMinSteps: 4,
      fusionMinStepsAdaptive: true,
      fusionMaxSteps: 40,
      fusionMaxStepsAdaptive: true,
      answerLanguage: "auto",
      thinkingLanguage: "auto",
      globalAgentsMd: "",
      aafEnabled: true,
      aafMode: "auto",
      aafPath: "",
      storageMaxGiB: 10,
      storageAlertAt: 80,
      storageFullPolicy: "warn",
      storageShares: { history: 50, dump: 20, cache: 20, index: 10 },
      cleanTempCache: true,
      cleanRebuildableIndex: false,
      hiddenModels: [],
      shortcuts: [],
    });
    assert.equal(merged.defaultPermission, "ask");
    assert.equal(merged.maxImageSide, 1280);
    assert.equal(merged.maxAttachmentMB, 80);
    assert.equal(merged.followUpMode, "steer");
  });

  it("detects video, office, pdf, image, markdown, and code preview file kinds accurately", () => {
    assert.equal(detectPreviewFileKind("clip.mp4"), "video");
    assert.equal(detectPreviewFileKind("demo.MOV"), "video");
    assert.equal(detectPreviewFileKind("report.docx"), "word");
    assert.equal(detectPreviewFileKind("metrics.xlsx"), "sheet");
    assert.equal(detectPreviewFileKind("deck.pptx"), "slides");
    assert.equal(detectPreviewFileKind("spec.pdf"), "pdf");
    assert.equal(detectPreviewFileKind("anim.gif"), "image");
    assert.equal(detectPreviewFileKind("README.md"), "markdown");
    assert.equal(detectPreviewFileKind("main.go"), "code");
  });

  it("builds unified <Backend> · <ModelName> options and strips backend prefix in telemetry", () => {
    const providers = [
      {
        id: "oauth-chatgpt",
        name: "ChatGPT Plan",
        category: "oauth",
        authKind: "oauth",
        status: "connected",
        enabled: true,
        models: [
          {
            id: "gpt:gpt-5",
            label: "GPT-5",
            contextWindow: 200000,
            maxOutput: 32000,
            supportsImages: true,
          },
        ],
      },
    ];
    const opts = buildUnifiedModelOptions(providers, { hiddenModels: [] });
    assert.equal(opts.length, 1);
    assert.equal(opts[0].value, "gpt:gpt-5");
    assert.match(opts[0].label, /GPT-5/);
    assert.equal(formatTelemetryModelName("gpt:gpt-5", providers), "GPT-5");
  });
  it("hydrates detail.pendingTurn into uncommitted error card with dual-retry metadata", () => {
    const sess = mapGoSessionDetail(
      {
        catalog: {
          id: "s-hot",
          title: "Hot Recovery",
          workspaceId: "ws-1",
          projectId: "",
          modelId: "gpt:gpt-5",
          effort: "high",
          runState: "error",
          pinned: false,
          archived: false,
          turnCount: 0,
          createdAt: 1700000000000,
          updatedAt: 1700000001000,
        },
        window: { turns: [], hasMore: false, oldestTurnSeq: 0 },
        usage: { totalInput: 0, totalOutput: 0, totalCached: 0, totalCacheWrite: 0 },
        pendingTurn: {
          turn: {
            turnSeq: 1,
            modelId: "gpt:gpt-5",
            effort: "high",
            status: "failed",
            errorText: "upstream timeout",
            userBlocks: [{ kind: "text", text: "analyze screenshot" }],
            assistantBlocks: [],
            createdAt: 1700000001000,
          },
          hasAttachments: true,
          canRetryText: true,
        },
      },
      "",
    );
    const errMsg = sess.messages.find((m) => m.specialCard?.kind === "error");
    assert.ok(errMsg, "pendingTurn must hydrate an error card");
    assert.equal(errMsg.specialCard?.hasAttachments, true);
    assert.equal(errMsg.specialCard?.canRetryText, true);
    assert.equal(errMsg.specialCard?.pendingTurn, true);
    assert.match(errMsg.specialCard?.body || "", /upstream timeout/);
  });

  it("attributes Fusion live MODEL_USAGE frames strictly to concrete executed models, never 'Fusion'", () => {
    let sessions = [
      {
        id: "s-fusion",
        title: "Fusion Session",
        subtitle: "Fusion",
        project: "",
        model: "Fusion",
        effort: "High",
        runState: "idle",
        updatedAgo: "now",
        contextWindowTokens: 128000,
        contextUsedTokens: 0,
        contextPercent: 0,
        contextTokensLabel: "0%",
        lastTps: 0,
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: {
          tokensPerSecond: 0,
          outputTokens: 0,
          modelSeconds: 0,
          firstTokenSeconds: null,
          generationTokensPerSecond: 0,
        },
        messages: [],
      },
    ];

    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 1,
        domain: 2,
        kind: WITTY_KIND.SESSION_TURN_START,
        sid: "s-fusion",
        ts: Date.now(),
        payload: { turnSeq: 1, modelId: "gpt:gpt-6.3-astra" },
      },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      { seq: 2, domain: 1, kind: WITTY_KIND.MODEL_STARTED, sid: "s-fusion", ts: Date.now(), payload: {} },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 3,
        domain: 1,
        kind: WITTY_KIND.MODEL_USAGE,
        sid: "s-fusion",
        ts: Date.now(),
        payload: { InputTokens: 1200, OutputTokens: 300, CachedTokens: 100 },
      },
      "",
    );
    // Second model called in same Fusion session
    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 4,
        domain: 2,
        kind: WITTY_KIND.SESSION_TURN_START,
        sid: "s-fusion",
        ts: Date.now(),
        payload: { turnSeq: 2, modelId: "api:google-gemini:gemini-4-neon" },
      },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 5,
        domain: 1,
        kind: WITTY_KIND.MODEL_USAGE,
        sid: "s-fusion",
        ts: Date.now(),
        payload: { InputTokens: 800, OutputTokens: 200, CachedTokens: 0 },
      },
      "",
    );

    const u = sessions[0].usage;
    assert.equal(u.byModel["Fusion"], undefined, "Fusion orchestrator must never appear in byModel");
    assert.equal(u.byModel["gpt:gpt-6.3-astra"], 1600);
    assert.equal(u.byModel["api:google-gemini:gemini-4-neon"], 1000);
    assert.equal(u.modelDetails["gpt:gpt-6.3-astra"].input, 1200);
    assert.equal(u.modelDetails["gpt:gpt-6.3-astra"].output, 300);
    assert.equal(u.modelDetails["api:google-gemini:gemini-4-neon"].input, 800);
  });

  it("freezes completed sub-steps on interaction cards and isolates per-step counters & timers", async () => {
    const initial = [
      {
        id: "s-steps",
        title: "Multi-step ACP",
        subtitle: "",
        project: "WittyWorkGo",
        backend: "ACP",
        model: "acp:antigravity:gemini-4-carbon",
        effort: "high",
        contextPercent: 0,
        contextTokensLabel: "0% · 0K/128K",
        contextWindowTokens: 128000,
        contextUsedTokens: 0,
        lastTps: 0,
        updatedAgo: "now",
        runState: "working",
        pinned: false,
        permission: "always-ask",
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: 0 },
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        messages: [{ id: "u-1", role: "user", authorName: "Ryuji", timestamp: "18:52", content: "List files" }],
      },
    ];
    let sessions = applyDataWittyFrame(
      initial,
      { seq: 1, domain: 2, kind: WITTY_KIND.SESSION_TURN_START, sid: "s-steps", ts: Date.now(), payload: { turnSeq: 1 } },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      { seq: 2, domain: 1, kind: WITTY_KIND.MODEL_STARTED, sid: "s-steps", ts: Date.now(), payload: {} },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 3,
        domain: 1,
        kind: WITTY_KIND.MODEL_TOOL_BEGUN,
        sid: "s-steps",
        ts: Date.now(),
        payload: { CallID: "c1", Title: "Get-ChildItem", Status: "pending" },
      },
      "",
    );
    assert.equal(sessions[0].messages.length, 2);
    assert.equal(sessions[0].messages[1].streaming, true);
    assert.equal(sessions[0].messages[1].stepIndex, 1);
    assert.equal(sessions[0].messages[1].stepToolCount, 1);

    // Permission card arrives -> Step 1 MUST freeze immediately (never remain Streaming / Working).
    sessions = applyInteractionEvent(
      sessions,
      {
        sid: "s-steps",
        callId: "c1",
        kind: "permission",
        title: "Get-ChildItem -Force 'D:\\Repo'",
        detail: "execute",
        options: [
          { id: "allow", label: "Allow", description: "allow_once" },
          { id: "deny", label: "Deny", description: "reject_once" },
        ],
      },
      "",
    );
    assert.equal(sessions[0].messages.length, 3);
    const frozenStep1 = sessions[0].messages[1];
    assert.equal(frozenStep1.streaming, false, "Step 1 must freeze when permission card arrives");
    assert.ok((frozenStep1.thoughtDurationMs ?? 0) >= 100, "Step 1 must lock a frozen thoughtDurationMs");
    assert.equal(frozenStep1.stepIndex, 1);

    // Step 2 begins below the permission card with an independent timer and stepIndex=2.
    await new Promise((r) => setTimeout(r, 15));
    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 4,
        domain: 1,
        kind: WITTY_KIND.MODEL_TOOL_BEGUN,
        sid: "s-steps",
        ts: Date.now(),
        payload: { CallID: "c2", Title: "git status", Status: "in_progress" },
      },
      "",
    );
    assert.equal(sessions[0].messages.length, 4);
    assert.equal(sessions[0].messages[1].streaming, false, "Step 1 must stay frozen while Step 2 works");
    assert.equal(sessions[0].messages[1].thoughtDurationMs, frozenStep1.thoughtDurationMs);
    const activeStep2 = sessions[0].messages[3];
    assert.equal(activeStep2.streaming, true);
    assert.equal(activeStep2.stepIndex, 2);
    assert.equal(activeStep2.stepToolCount, 1);
    assert.ok(
      (activeStep2.thoughtStartedAt ?? 0) > (frozenStep1.thoughtStartedAt ?? 0),
      "Step 2 must start its own timer instead of inheriting Step 1's startedAt",
    );
    assert.equal(activeStep2.thoughtTrace?.length, 1, "Step 2 trace must not duplicate Step 1's tools");

    // Finalizing the turn freezes Step 2 without touching Step 1.
    sessions = applyDataWittyFrame(
      sessions,
      { seq: 5, domain: 1, kind: WITTY_KIND.MODEL_TEXT_DELTA, sid: "s-steps", ts: Date.now(), payload: { Text: "All clear." } },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      { seq: 6, domain: 2, kind: WITTY_KIND.SESSION_TURN_DONE, sid: "s-steps", ts: Date.now(), payload: {} },
      "",
    );
    assert.equal(sessions[0].messages[1].streaming, false);
    assert.equal(sessions[0].messages[1].thoughtDurationMs, frozenStep1.thoughtDurationMs);
    assert.equal(sessions[0].messages[3].streaming, false);
    assert.equal(sessions[0].messages[3].content, "All clear.");
    assert.equal(sessions[0].messages[3].stepIndex, 2);
  });
});

import { Window as HappyWindow } from "happy-dom";
import {
  applyCommentHighlights,
  extractSelectionAnchor,
} from "../component/markdownAnnotate.ts";

describe("bridge/events & sanitizeHtml (P3-3 happy-dom real DOM)", () => {
  it("exports canonical WITTY_KIND numeric codes", () => {
    assert.equal(WITTY_KIND.SYSTEM_ERROR, 1);
    assert.equal(WITTY_KIND.MODEL_STARTED, 1001);
    assert.equal(WITTY_KIND.SESSION_TURN_DONE, 2005);
  });

  it("strips dangerous XSS tags, event handlers, and javascript: URLs in Markdown fallback sanitizer", () => {
    const dirty = `<p>Safe</p><script>alert(1)</script><img src="x" onerror="alert(2)"><a href="javascript:alert(3)">click</a>`;
    const clean = sanitizeMarkdownHtml(dirty);
    assert.ok(!clean.includes("<script"), "script tag must be stripped");
    assert.ok(!clean.includes("onerror"), "onerror handler must be stripped");
    assert.ok(!clean.includes("javascript:"), "javascript: protocol must be stripped");
    assert.ok(clean.includes("Safe"), "safe text must remain");
  });

  it("enforces real-DOM whitelist sanitization under happy-dom (drops SVG/script/style/srcdoc, unwraps unknown tags, preserves mark data-comment-id)", () => {
    const win = new HappyWindow();
    const prevDoc = globalThis.document;
    globalThis.document = win.document;
    try {
      const dirty = [
        `<p style="color:red" onclick="alert(1)">Hello <mark data-comment-id="c-1" onclick="evil()">annotated</mark></p>`,
        `<script>window.pwn = 1</script>`,
        `<svg onload="alert(2)"><circle r="5"/></svg>`,
        `<iframe srcdoc="<script>alert(3)</script>"></iframe>`,
        `<a href="javascript:alert(4)" title="bad">BadLink</a>`,
        `<a href="https://example.com/docs">GoodLink</a>`,
        `<custom-widget data-secret="x">UnwrappedText</custom-widget>`,
      ].join("");

      const clean = sanitizeMarkdownHtml(dirty);
      assert.ok(!clean.includes("<script"), "script subtree must be dropped");
      assert.ok(!clean.includes("<svg"), "svg subtree must be dropped");
      assert.ok(!clean.includes("<iframe"), "iframe subtree must be dropped");
      assert.ok(!clean.includes("srcdoc"), "srcdoc must be stripped");
      assert.ok(!clean.includes("onclick"), "onclick must be stripped");
      assert.ok(!clean.includes("style="), "inline style must be stripped");
      assert.ok(!clean.includes("javascript:"), "javascript: href must be stripped");
      assert.ok(!clean.includes("<custom-widget"), "unknown tag must be unwrapped");
      assert.ok(clean.includes("UnwrappedText"), "plain text inside unwrapped unknown tag must survive");
      assert.ok(clean.includes(`data-comment-id="c-1"`), "valid <mark data-comment-id> must be preserved");
      assert.ok(clean.includes(`href="https://example.com/docs"`), "safe https link must be preserved");
      assert.ok(clean.includes(`rel="noopener noreferrer"`), "safe external links must get noopener noreferrer");
    } finally {
      globalThis.document = prevDoc;
      win.happyDOM.close();
    }
  });
});

describe("component/markdownAnnotate (P3-5 Range anchoring & cross-node highlight)", () => {
  it("anchors duplicate phrases accurately to the selected occurrence rather than first indexOf match", () => {
    const win = new HappyWindow();
    const prevDoc = globalThis.document;
    const prevNF = globalThis.NodeFilter;
    globalThis.document = win.document;
    globalThis.NodeFilter = win.NodeFilter;
    try {
      const html = `<p>First target word here, and later second target word end.</p>`;
      const container = win.document.createElement("div");
      container.innerHTML = html;
      const pText = container.querySelector("p").firstChild;
      const secondIdx = pText.nodeValue.lastIndexOf("target word");
      const range = win.document.createRange();
      range.setStart(pText, secondIdx);
      range.setEnd(pText, secondIdx + "target word".length);

      const anchor = extractSelectionAnchor(container, range);
      assert.ok(anchor, "anchor must be computed");
      assert.equal(anchor.quote, "target word");
      assert.match(anchor.prefix, /second\s*$/);
      assert.match(anchor.suffix, /^\s*end\./);

      const highlighted = applyCommentHighlights(html, [
        { id: "c-second", ...anchor, comment: "clarify second occurrence" },
      ]);
      const outDiv = win.document.createElement("div");
      outDiv.innerHTML = highlighted;
      const marks = outDiv.querySelectorAll('mark[data-comment-id="c-second"]');
      assert.equal(marks.length, 1);
      assert.equal(marks[0].textContent, "target word");
      // Verify the first occurrence remained unhighlighted while the second occurrence was wrapped.
      assert.ok(highlighted.startsWith("<p>First target word here, and later second <mark"));
    } finally {
      globalThis.document = prevDoc;
      globalThis.NodeFilter = prevNF;
      win.happyDOM.close();
    }
  });

  it("highlights selections crossing bold, italic, code, and link nodes cleanly", () => {
    const win = new HappyWindow();
    const prevDoc = globalThis.document;
    const prevNF = globalThis.NodeFilter;
    globalThis.document = win.document;
    globalThis.NodeFilter = win.NodeFilter;
    try {
      const html = `<p>Check <strong>bold <em>and</em></strong> <a href="https://example.com">linked</a> text.</p>`;
      const highlighted = applyCommentHighlights(html, [
        {
          id: "c-cross",
          quote: "bold and linked",
          prefix: "Check ",
          suffix: " text.",
          comment: "cross-node note",
        },
      ]);
      const outDiv = win.document.createElement("div");
      outDiv.innerHTML = highlighted;
      const marks = Array.from(outDiv.querySelectorAll('mark[data-comment-id="c-cross"]'));
      assert.ok(marks.length >= 3, `expected >=3 wrapped segments across inline tags, got ${marks.length}: ${highlighted}`);
      const joined = marks.map((m) => m.textContent).join("").replace(/\s+/g, " ").trim();
      assert.equal(joined, "bold and linked");
      assert.ok(outDiv.querySelector("strong"), "strong tag structure preserved");
      assert.ok(outDiv.querySelector("em"), "em tag structure preserved");
      assert.ok(outDiv.querySelector('a[href="https://example.com"]'), "anchor tag structure preserved");
    } finally {
      globalThis.document = prevDoc;
      globalThis.NodeFilter = prevNF;
      win.happyDOM.close();
    }
  });
});

describe("bridge/activitySteps (grouped collapsible Steps UI)", () => {
  it("classifies ACP and native tools into legacy grouped categories and preserves input/output across updates", () => {
    assert.equal(classifyToolActivity("read", "File AGENTS.md").category, "read");
    assert.equal(classifyToolActivity("read", "File AGENTS.md").title, "AGENTS.md");
    assert.equal(classifyToolActivity("other", "Run update_steps").category, "plan");
    assert.equal(classifyToolActivity("execute", "git status --short").category, "command");
    assert.equal(classifyToolActivity("edit", "Edit core/session/session.go").category, "edit");

    let sessions = [
      {
        id: "s-steps",
        title: "Steps Test",
        project: "WittyWorkGo",
        pinned: false,
        archived: false,
        turnCount: 0,
        model: "acp:antigravity:gemini-4",
        effort: "high",
        permissionMode: "auto",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "Gemini 4",
        contextPercent: 1,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "0% · 0/128K",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    sessions = applyDataWittyFrame(sessions, { seq: 1, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-steps", payload: {} }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_REASON_DELTA, domain: 1, sid: "s-steps", payload: { Text: "Inspecting layout specs..." } }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 3,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-steps",
      payload: { ToolProgress: { CallID: "c1", Name: "read", Title: "File AGENTS.md", Status: "in_progress", Input: { Path: "AGENTS.md" } } },
    }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 4,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_DONE,
      domain: 1,
      sid: "s-steps",
      payload: { ToolProgress: { CallID: "c1", Status: "completed", Output: "# AGENTS.md\nOK" } },
    }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 5,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-steps",
      payload: { ToolProgress: { CallID: "c2", Name: "read", Title: "File docs/HANDOFF.md", Status: "completed" } },
    }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 6,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-steps",
      payload: { ToolProgress: { CallID: "c3", Name: "execute", Title: "git status --short", Status: "completed", Output: "M README.md" } },
    }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 7,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-steps",
      payload: { ToolProgress: { CallID: "c4", Name: "other", Title: "Run update_steps", Status: "failed", Output: "boom" } },
    }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 8, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-steps", payload: { Text: "Done." } }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 9, ts: now, kind: WITTY_KIND.SESSION_TURN_DONE, domain: 2, sid: "s-steps", payload: {} }, "");

    const assistantMsg = sessions[0].messages[0];
    assert.ok(assistantMsg?.activitySteps, "activitySteps must be populated");
    assert.equal(assistantMsg.activitySteps.length, 5);
    assert.equal(assistantMsg.activitySteps[0].kind, "thinking");
    assert.equal(assistantMsg.activitySteps[0].status, "done");
    assert.equal(assistantMsg.activitySteps[1].title, "AGENTS.md");
    assert.ok(assistantMsg.activitySteps[1].input?.includes("AGENTS.md"), "input must survive partial completion update");
    assert.equal(assistantMsg.activitySteps[1].output, "# AGENTS.md\nOK");

    const zhSummary = summarizeActivitySteps(assistantMsg.activitySteps, "zh-CN");
    assert.equal(zhSummary.summaryText, "4 步 · 读取 2 · 命令 1 · 计划 1 · 1 个失败");
    const enSummary = summarizeActivitySteps(assistantMsg.activitySteps, "en-US");
    assert.equal(enSummary.summaryText, "4 steps · Read 2 · Command 1 · Plan 1 · 1 failed");
  });

  it("hydrates structured activitySteps from persisted SessionDetailDTO turns", () => {
    const mapped = mapGoSessionDetail(
      {
        catalog: {
          id: "s-hist",
          title: "History",
          modelId: "gpt:gpt-5",
          effort: "medium",
          turnCount: 1,
          pinned: false,
          archived: false,
          runState: "idle",
          createdAt: 1700000000,
          updatedAt: 1700000010,
        },
        window: {
          hasMore: false,
          oldestTurnSeq: 1,
          turns: [
            {
              turnSeq: 1,
              modelId: "gpt:gpt-5",
              createdAt: 1700000000,
              userBlocks: [{ kind: "text", text: "Check AGENTS.md" }],
              assistantBlocks: [
                { kind: "reasoning", text: "Let me inspect AGENTS.md." },
                { kind: "tool_call", callId: "tc-1", toolName: "read_file", text: "File AGENTS.md", args: '{"Path":"AGENTS.md"}' },
                { kind: "text", text: "All verified." },
              ],
            },
          ],
        },
        usage: { totalInput: 100, totalOutput: 50, totalCached: 0, totalCacheWrite: 0 },
      },
      new Map(),
      "",
    );
    const assistant = mapped.messages.find((m) => m.role === "assistant");
    assert.ok(assistant?.activitySteps, "persisted turns must hydrate activitySteps");
    assert.equal(assistant.activitySteps.length, 2);
    assert.equal(assistant.activitySteps[0].kind, "thinking");
    assert.equal(assistant.activitySteps[1].kind, "tool");
    assert.equal(assistant.activitySteps[1].category, "read");
    assert.equal(assistant.activitySteps[1].title, "AGENTS.md");
    assert.ok(assistant.activitySteps[1].input?.includes("AGENTS.md"));
  });

  it("splits chronological activity and visible text blocks without retracting narration, and wires update_steps + acp:plan into session.plan", () => {
    let sessions = [
      {
        id: "s-split",
        title: "Split Blocks & Plan Test",
        project: "WittyWorkGo",
        pinned: false,
        archived: false,
        turnCount: 0,
        model: "acp:antigravity:gemini-4",
        effort: "high",
        permissionMode: "auto",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "Gemini 4",
        contextPercent: 1,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "0% · 0/128K",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    sessions = applyDataWittyFrame(sessions, { seq: 1, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-split", payload: {} }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_REASON_DELTA, domain: 1, sid: "s-split", payload: { Text: "Checking git log..." } }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 3,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-split",
      payload: { ToolProgress: { CallID: "cmd-1", Name: "execute", Title: "git log -n 5", Status: "completed", Output: "b30ae49" } },
    }, "");
    // Visible assistant narration emitted between two tool batches: MUST remain permanently visible as a text block!
    sessions = applyDataWittyFrame(sessions, {
      seq: 4,
      ts: now,
      kind: WITTY_KIND.MODEL_TEXT_DELTA,
      domain: 1,
      sid: "s-split",
      payload: { Text: "检测到当前 git log 仍在 b30ae49，接下来按批次审计。" },
    }, "");
    // Subsequent update_steps + read tool batch MUST open a NEW activity block below the visible narration and populate session.plan!
    sessions = applyDataWittyFrame(sessions, {
      seq: 5,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-split",
      payload: {
        ToolProgress: {
          CallID: "plan-1",
          Name: "other",
          Title: "Run update_steps",
          Status: "completed",
          Input: {
            steps: [
              { title: "Audit storage changes", status: "done" },
              { title: "Verify UI blocks", status: "in_progress" },
              { title: "Rebuild desktop exe", status: "pending" },
            ],
          },
        },
      },
    }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 6,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-split",
      payload: { ToolProgress: { CallID: "read-1", Name: "read", Title: "File docs/private/handoff.md", Status: "in_progress" } },
    }, "");
    // Also verify native ACP sessionUpdate="plan" updates session.plan without adding a synthetic tool step.
    sessions = applyDataWittyFrame(sessions, {
      seq: 7,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_PROGRESS,
      domain: 1,
      sid: "s-split",
      payload: {
        ToolProgress: {
          CallID: "acp:plan",
          Name: "plan",
          Title: "Plan",
          Status: "completed",
          Input: [
            { content: "Audit storage changes", status: "completed" },
            { content: "Verify UI blocks", status: "completed" },
            { content: "Rebuild desktop exe", status: "in_progress" },
          ],
        },
      },
    }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 8,
      ts: now,
      kind: WITTY_KIND.MODEL_TEXT_DELTA,
      domain: 1,
      sid: "s-split",
      payload: { Text: "全部核验完毕。" },
    }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 9, ts: now, kind: WITTY_KIND.SESSION_TURN_DONE, domain: 2, sid: "s-split", payload: {} }, "");

    const msg = sessions[0].messages[0];
    assert.ok(msg.blocks && msg.blocks.length === 4, `expected 4 chronological blocks [activity, text, activity, text], got ${msg.blocks?.length}`);
    assert.equal(msg.blocks[0].kind, "activity");
    assert.equal(msg.blocks[0].steps.length, 2);
    assert.equal(msg.blocks[1].kind, "text");
    assert.equal(msg.blocks[1].content, "检测到当前 git log 仍在 b30ae49，接下来按批次审计。");
    assert.equal(msg.blocks[2].kind, "activity");
    assert.equal(msg.blocks[2].steps.length, 2, "acp:plan must not pollute activity steps");
    assert.equal(msg.blocks[3].kind, "text");
    assert.equal(msg.blocks[3].content, "全部核验完毕。");

    assert.ok(sessions[0].plan, "session.plan must be wired from update_steps and acp:plan");
    assert.equal(sessions[0].plan.steps.length, 3);
    assert.equal(sessions[0].plan.steps[0].state, "completed");
    assert.equal(sessions[0].plan.steps[1].state, "completed");
    assert.equal(sessions[0].plan.steps[2].state, "in_progress");

    // Verify TodoWrite format extraction directly as well.
    const todoPlan = extractSessionPlanFromTool("tc-todo", "TodoWrite", "TodoWrite", {
      todos: [
        { content: "Task A", status: "completed" },
        { content: "Task B", status: "pending" },
      ],
    });
    assert.equal(todoPlan?.steps.length, 2);
    assert.equal(todoPlan?.steps[0].text, "Task A");
    assert.equal(todoPlan?.steps[0].state, "completed");
  });

  it("ignores <think> tags inside inline backticks and fenced code blocks and keeps rawTextBuf intact when streaming", () => {
    const prose = "讨论 `</think>` 和 `<think>示例</think>` 时绝不能撕裂正文。\n```html\n<think>代码内标签</think>\n```\n尾部正常。";
    const split = splitInlineThinkTags(prose);
    assert.deepEqual(split.thoughts, []);
    assert.equal(split.inOpenThink, false);
    assert.equal(split.visible, prose);

    // Partial streaming inline backtick `<think> must not trigger inOpenThink.
    const partial = "正在写 `<think>";
    const splitPartial = splitInlineThinkTags(partial);
    assert.deepEqual(splitPartial.thoughts, []);
    assert.equal(splitPartial.inOpenThink, false);

    // Real streaming <think> arriving AFTER visible prose must NOT wipe rawTextBuf or leak thoughts into visible text.
    let sessions = [
      {
        id: "s-inline-think",
        title: "Inline Think",
        project: "WittyWorkGo",
        pinned: false,
        archived: false,
        turnCount: 0,
        model: "gpt:gpt-5",
        effort: "medium",
        permissionMode: "auto",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "GPT-5",
        contextPercent: 1,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "0% · 0/128K",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    sessions = applyDataWittyFrame(sessions, { seq: 1, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-inline-think", payload: {} }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-inline-think", payload: { Text: "先看代码。\n" } }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 3, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-inline-think", payload: { Text: "<think>分析原因" } }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 4, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-inline-think", payload: { Text: "</think>结论如下。" } }, "");
    sessions = applyDataWittyFrame(sessions, { seq: 5, ts: now, kind: WITTY_KIND.SESSION_TURN_DONE, domain: 2, sid: "s-inline-think", payload: {} }, "");

    const msg = sessions[0].messages[0];
    assert.ok(msg.blocks && msg.blocks.length === 3, `expected 3 blocks [text, activity, text], got ${msg.blocks?.length}`);
    assert.equal(msg.blocks[0].kind, "text");
    assert.equal(msg.blocks[0].content, "先看代码。\n");
    assert.equal(msg.blocks[1].kind, "activity");
    assert.equal(msg.blocks[1].steps[0].kind, "thinking");
    assert.equal(msg.blocks[1].steps[0].text, "分析原因");
    assert.equal(msg.blocks[1].steps[0].status, "done");
    assert.equal(msg.blocks[2].kind, "text");
    assert.equal(msg.blocks[2].content, "结论如下。");
    assert.ok(!msg.content.includes("分析原因"), "thought text must not leak into visible content");
    assert.ok(!msg.content.includes("</think>"), "closing tag must not leak into visible content");
  });

  it("extracts live runtimeAgents for Team panel from invoke_subagent, send_message, and settles them on turn end", () => {
    let sessions = [
      {
        id: "s-team",
        title: "Team Test",
        project: "WittyWorkGo",
        pinned: false,
        archived: false,
        turnCount: 0,
        model: "acp:antigravity:gemini-4-carbon",
        effort: "high",
        permissionMode: "auto",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "Gemini 4",
        contextPercent: 1,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "0% · 0/128K",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    sessions = applyDataWittyFrame(sessions, { seq: 1, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-team", payload: {} }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 2,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_BEGUN,
      domain: 1,
      sid: "s-team",
      payload: {
        ToolProgress: {
          CallID: "call-sub-1",
          Name: "invoke_subagent",
          Title: "Run invoke_subagent",
          Status: "in_progress",
          Input: {
            TypeName: "research",
            Role: "Security Auditor",
            Model: "pro",
            Prompt: "Audit SSRF and workspace path confinement.",
          },
        },
      },
    }, "");
    sessions = applyDataWittyFrame(sessions, {
      seq: 3,
      ts: now,
      kind: WITTY_KIND.MODEL_TOOL_DONE,
      domain: 1,
      sid: "s-team",
      payload: {
        ToolProgress: {
          CallID: "call-sub-1",
          Status: "completed",
          Output: '{"conversationId":"11111111-2222-3333-4444-555555555555"}',
        },
      },
    }, "");

    // Async invoke_subagent stays running until turn finishes or killed.
    assert.equal(sessions[0].runtimeAgents?.length, 1);
    assert.equal(sessions[0].runtimeAgents[0].name, "Security Auditor");
    assert.equal(sessions[0].runtimeAgents[0].group, "quality-samplers");
    assert.equal(sessions[0].runtimeAgents[0].status, "running");
    assert.equal(sessions[0].runtimeAgents[0].conversationId, "11111111-2222-3333-4444-555555555555");

    sessions = applyDataWittyFrame(sessions, { seq: 4, ts: now, kind: WITTY_KIND.SESSION_TURN_DONE, domain: 2, sid: "s-team", payload: {} }, "");
    assert.equal(sessions[0].runtimeAgents[0].status, "idle");
  });

  it("preserves in-flight user message + attachments and streaming bubble when Session.Open resolves mid-turn", () => {
    const existing = {
      id: "s-inflight",
      title: "Inflight Session",
      project: "WittyWorkGo",
      pinned: false,
      archived: false,
      turnCount: 1,
      model: "Fusion",
      effort: "high",
      permissionMode: "full-access",
      runState: "working",
      updatedAgo: "now",
      updatedOrder: 0,
      subtitle: "Fusion",
      contextPercent: 5,
      contextUsedTokens: 6000,
      contextWindowTokens: 128000,
      lastTps: 42,
      contextTokensLabel: "5% · 6K/128K",
      usage: { input: 4000, output: 2000, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
      speed: { tokensPerSecond: 42, outputTokens: 120, modelSeconds: 2.8, firstTokenSeconds: 0.4, generationTokensPerSecond: 50 },
      messages: [
        {
          id: "s-inflight-t1-u",
          role: "user",
          authorName: "Ryuji",
          timestamp: "19:39",
          deliveryState: "delivered",
          backendConfirmed: true,
          content: "turn 1 user",
        },
        {
          id: "s-inflight-t1-a",
          role: "assistant",
          authorName: "Iris",
          timestamp: "19:39",
          deliveryState: "delivered",
          backendConfirmed: true,
          content: "turn 1 answer",
        },
        {
          id: "u-1797680431000",
          role: "user",
          authorName: "Ryuji",
          timestamp: "19:40",
          deliveryState: "delivered",
          backendConfirmed: true,
          content: "右侧还是没显示。你看下原因",
          attachments: [{ name: "shot.png", mimeType: "image/png", sizeLabel: "115 KB", dataUrl: "data:image/png;base64,AA==" }],
        },
        {
          id: "stream-s-inflight-12",
          role: "assistant",
          authorName: "Iris",
          timestamp: "19:41",
          deliveryState: "sending",
          backendConfirmed: true,
          content: "正在检查...",
          streaming: true,
        },
      ],
    };

    const midTurnDetail = {
      catalog: {
        id: "s-inflight",
        title: "Inflight Session",
        modelId: "Fusion",
        effort: "high",
        permissionMode: "full",
        turnCount: 1,
        pinned: false,
        archived: false,
        runState: "working",
        createdAt: 1797680300,
        updatedAt: 1797680357,
      },
      window: {
        turns: [
          {
            turnSeq: 1,
            modelId: "acp:antigravity:gemini-4-carbon",
            createdAt: 1797680357,
            userBlocks: [{ kind: "text", text: "turn 1 user" }],
            assistantBlocks: [{ kind: "text", text: "turn 1 answer" }],
          },
        ],
        hasMore: false,
        oldestTurnSeq: 1,
      },
      usage: { totalInput: 4000, totalOutput: 2000, totalCached: 0, totalCacheWrite: 0, byModel: {} },
      activeTurn: {
        turnSeq: 2,
        modelId: "acp:antigravity:gemini-4-carbon",
        status: "running",
        createdAt: 1797680431,
        userBlocks: [
          { kind: "text", text: "右侧还是没显示。你看下原因" },
          { kind: "image", mimeType: "image/png", dataUrl: "data:image/png;base64,AA==" },
        ],
      },
      pendingTurn: null,
    };

    // 1. Existing in-flight user bubble + streaming assistant bubble MUST survive Session.Open mid-turn.
    const preserved = mapGoSessionDetail(midTurnDetail, new Map(), "", existing, "auto");
    assert.equal(preserved.runState, "working");
    assert.equal(preserved.messages.length, 4);
    assert.equal(preserved.messages[2].role, "user");
    assert.equal(preserved.messages[2].content, "右侧还是没显示。你看下原因");
    assert.equal(preserved.messages[2].attachments?.length, 1);
    assert.equal(preserved.messages[3].id, "stream-s-inflight-12");
    assert.equal(preserved.messages[3].streaming, true);

    // 2. Cold open mid-turn (no existing messages yet) MUST still hydrate activeTurn user bubble from Go.
    const coldOpened = mapGoSessionDetail(midTurnDetail, new Map(), "", undefined, "auto");
    assert.equal(coldOpened.messages.length, 3);
    assert.equal(coldOpened.messages[2].role, "user");
    assert.equal(coldOpened.messages[2].content, "右侧还是没显示。你看下原因");
    assert.equal(coldOpened.messages[2].attachments?.length, 1);

    // 3. Once Turn 2 commits on disk (turnCount=2, runState=idle, activeTurn=null), reopening MUST NOT duplicate Turn 2.
    const committedDetail = {
      ...midTurnDetail,
      catalog: { ...midTurnDetail.catalog, turnCount: 2, runState: "idle" },
      window: {
        turns: [
          ...midTurnDetail.window.turns,
          {
            turnSeq: 2,
            modelId: "acp:antigravity:gemini-4-carbon",
            createdAt: 1797680431,
            userBlocks: [{ kind: "text", text: "右侧还是没显示。你看下原因" }],
            assistantBlocks: [
              { kind: "tool_call", callId: "tc-1", toolName: "read_file", args: '{"path":"App.tsx"}' },
              { kind: "tool_result", callId: "tc-1", toolName: "read_file", text: "permission denied", isError: true },
              { kind: "text", text: "破案了" },
            ],
          },
        ],
        hasMore: false,
        oldestTurnSeq: 1,
      },
      activeTurn: null,
    };
    const afterCommit = mapGoSessionDetail(committedDetail, new Map(), "", preserved, "auto");
    assert.equal(afterCommit.messages.length, 4);
    assert.equal(afterCommit.messages[2].content, "右侧还是没显示。你看下原因");
    assert.equal(afterCommit.messages[3].content, "破案了");
    assert.equal(afterCommit.messages[3].activitySteps?.length, 1, "tool_result must merge into matching tool_call without duplicating");
    assert.equal(afterCommit.messages[3].activitySteps[0].status, "error");
    assert.equal(afterCommit.messages[3].activitySteps[0].output, "permission denied");
  });

  it("ignores shell commands mentioning subagent/task, resolves AI-tan persona avatars, keeps tail activity block open while streaming, and clears non-tail Sending user bubble", () => {
    // 1. Shell command containing "subagent" & "task" MUST NOT create a fake runtimeAgent seat.
    let sessions = [
      {
        id: "s-audit",
        title: "Audit Regression",
        project: "WittyWorkGo",
        pinned: false,
        archived: false,
        turnCount: 0,
        model: "Fusion",
        effort: "high",
        permissionMode: "auto",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "Fusion",
        contextPercent: 1,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "0% · 0/128K",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [
          {
            id: "u-steer-1",
            role: "user",
            authorName: "Ryuji",
            timestamp: "23:00",
            deliveryState: "sending",
            steeringPending: true,
            content: "steered follow-up",
          },
          {
            id: "err-stale-1",
            role: "assistant",
            authorName: "Iris",
            timestamp: "23:00",
            deliveryState: "failed",
            failed: true,
            content: "",
          },
        ],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    // Non-tail user message (followed by stale err card) MUST still clear sending/steeringPending on SESSION_TURN_START + MODEL_STARTED!
    sessions = applyDataWittyFrame(
      sessions,
      { seq: 1, ts: now, kind: WITTY_KIND.SESSION_TURN_START, domain: 2, sid: "s-audit", payload: { modelId: "gpt:gpt-5", clientMessageId: "u-steer-1" } },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      { seq: 2, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-audit", payload: { modelId: "gpt:gpt-5" } },
      "",
    );
    assert.equal(sessions[0].messages[0].deliveryState, "delivered");
    assert.equal(sessions[0].messages[0].steeringPending, false);

    // Shell command mentioning "subagent" / "task" / "swarm" MUST NOT create a runtimeAgent, AND finishing the tool MUST NOT prematurely close tail activity block durationMs.
    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 3,
        ts: now,
        kind: WITTY_KIND.MODEL_TOOL_BEGUN,
        domain: 1,
        sid: "s-audit",
        payload: {
          ToolProgress: {
            CallID: "cmd-1",
            Name: "execute",
            Title: 'Get-ChildItem | Select-String -Pattern "fusion|subagent|task|swarm"',
            Status: "in_progress",
            Input: { CommandLine: 'Get-ChildItem | Select-String -Pattern "subagent|task"' },
          },
        },
      },
      "",
    );
    sessions = applyDataWittyFrame(
      sessions,
      {
        seq: 4,
        ts: now,
        kind: WITTY_KIND.MODEL_TOOL_DONE,
        domain: 1,
        sid: "s-audit",
        payload: { ToolProgress: { CallID: "cmd-1", Status: "completed", Output: "ok" } },
      },
      "",
    );
    assert.equal(sessions[0].runtimeAgents?.length ?? 0, 0, "shell command mentioning subagent must not spawn runtimeAgent");
    const streamMsg = sessions[0].messages[sessions[0].messages.length - 1];
    assert.equal(streamMsg.streaming, true);
    assert.equal(streamMsg.blocks?.[0]?.kind, "activity");
    assert.equal(
      streamMsg.blocks?.[0]?.durationMs,
      undefined,
      "tail activity block durationMs must stay open while model continues thinking between steps",
    );

    // 2. Mention handles and 2-tier AI-tan persona avatar resolution.
    assert.equal(formatAgentMentionHandle("Code Inspector (L2 Flash)"), "CodeInspector");
    assert.equal(
      resolveProviderPersonaAvatar("gpt:gpt-6.3-astra", "", [
        { id: "gpt-chan", name: "GPT娘", version: "1.0.0", avatarUrl: "/aaf-pack/gpt-chan/avatar" },
      ]),
      "/aaf-pack/gpt-chan/avatar",
    );
    assert.equal(resolveProviderPersonaAvatar("gpt:gpt-6.3-astra", "", []), "./image/gpt_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("claude-4-sonnet", "", []), "./image/claude_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("grok:grok-4.7", "", []), "./image/grok_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("flash", "acp:antigravity:gemini-4-carbon", []), "./image/iris_closeup.png");
    // Extended AI-tan roster + BYOK OpenAI-compatible precedence checks.
    assert.equal(resolveProviderPersonaAvatar("byok:openai-compatible:hunyuan-turbos", "", []), "./image/hunyuan_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("腾讯混元-T1", "", []), "./image/hunyuan_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("byok:openai-compatible:deepseek-r1", "", []), "./image/deepseek_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("moonshot:kimi-k2", "", []), "./image/kimi_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("zhipu:glm-4.5", "", []), "./image/glm_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("ollama:qwen3-coder", "", []), "./image/qwen_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("doubao-seed-1.6-thinking", "", []), "./image/seed_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("MiniMax-M2.5", "", []), "./image/minimax_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("ollama:llama3.3:70b", "", []), "./image/llama_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("mistral:devstral-small", "", []), "./image/mistral_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("perplexity:sonar-pro", "", []), "./image/perplexity_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("baidu:ernie-4.5-turbo", "", []), "./image/wenxin_closeup.png");
    assert.equal(resolveProviderPersonaAvatar("doubao-1.5-pro-32k", "", []), "./image/doubao_closeup.png");
  });

  it("keeps Turn 1 settling frames above a queued Steer user bubble without prematurely clearing steeringPending", () => {
    const sid = "sess-steer-order-1";
    let sessions = [
      {
        id: sid,
        title: "Steer Ordering",
        projectId: "proj-1",
        projectName: "WittyWorkGo",
        model: "acp:antigravity:gemini-4-carbon",
        mode: "standard",
        runState: "working",
        updatedAgo: "now",
        contextPercent: 0,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        contextTokensLabel: "0%",
        lastTps: 0,
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: 0, generationTokensPerSecond: 0 },
        usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: null, byModel: {}, modelDetails: {} },
        messages: [
          {
            id: "u1",
            role: "user",
            authorName: "You",
            timestamp: "01:40",
            content: "Run checks",
            deliveryState: "delivered",
            backendConfirmed: true,
          },
        ],
        changes: [],
        plan: [],
        todos: [],
        openTabs: [],
      },
    ];
    const apply = (kind, seq, payload) => {
      sessions = applyDataWittyFrame(
        sessions,
        { sid, seq, kind, ts: "2026-12-20T01:40:01Z", payload },
        "./image/iris_closeup.png",
      );
    };

    // Turn 1 begins and runs a tool.
    apply(WITTY_KIND.SESSION_TURN_START, 1, { modelId: "acp:antigravity:gemini-4-carbon", clientMessageId: "u1" });
    apply(WITTY_KIND.MODEL_STARTED, 2, { modelId: "acp:antigravity:gemini-4-carbon" });
    apply(WITTY_KIND.MODEL_TOOL_PROGRESS, 3, {
      CallID: "call-1",
      Name: "read_file",
      Title: "Read main.go",
      Status: "in_progress",
    });
    assert.equal(sessions[0].messages.length, 2);

    // User clicks Steer while call-1 is still in flight -> u2 appended with steeringPending=true.
    sessions = [
      {
        ...sessions[0],
        messages: [
          ...sessions[0].messages,
          {
            id: "u2",
            role: "user",
            authorName: "You",
            timestamp: "01:40",
            content: "Switch to fixing tokens.css instead",
            deliveryState: "sending",
            steeringPending: true,
          },
        ],
      },
    ];

    // Turn 1 in-flight tool settles and emits trailing text + usage BEFORE Turn 2 starts.
    apply(WITTY_KIND.MODEL_TOOL_PROGRESS, 4, {
      CallID: "call-1",
      Name: "read_file",
      Title: "Read main.go",
      Status: "completed",
      Output: "ok",
    });
    apply(WITTY_KIND.MODEL_TEXT_DELTA, 5, { Text: "Checked main.go." });
    apply(WITTY_KIND.MODEL_USAGE, 6, { InputTokens: 100, OutputTokens: 20 });

    // MUST stay strictly 3 messages: [u1, stream1 (updated in place), u2 (still steeringPending & sending)].
    assert.equal(sessions[0].messages.length, 3, "Turn 1 trailing frames must not open a new bubble below u2");
    assert.equal(sessions[0].messages[1].role, "assistant");
    assert.equal(sessions[0].messages[1].content, "Checked main.go.");
    assert.equal(sessions[0].messages[1].activitySteps?.[0]?.status, "done");
    assert.equal(sessions[0].messages[2].id, "u2");
    assert.equal(sessions[0].messages[2].steeringPending, true, "u2 must keep steeringPending=true until Turn 2 starts");
    assert.equal(sessions[0].messages[2].deliveryState, "sending", "u2 must stay sending until Turn 2 starts");

    // Turn 1 finishes gracefully, then Turn 2 begins with clientMessageId="u2".
    apply(WITTY_KIND.SESSION_TURN_DONE, 7, {});
    assert.equal(sessions[0].runState, "working");
    assert.equal(sessions[0].messages[1].streaming, false);
    assert.equal(sessions[0].messages[2].steeringPending, true);

    apply(WITTY_KIND.SESSION_TURN_START, 8, { modelId: "acp:antigravity:gemini-4-carbon", clientMessageId: "u2" });
    apply(WITTY_KIND.MODEL_STARTED, 9, { modelId: "acp:antigravity:gemini-4-carbon" });
    apply(WITTY_KIND.MODEL_TEXT_DELTA, 10, { Text: "Fixing tokens.css now." });

    assert.equal(sessions[0].messages.length, 4);
    assert.equal(sessions[0].messages[2].steeringPending, false);
    assert.equal(sessions[0].messages[2].deliveryState, "delivered");
    assert.equal(sessions[0].messages[3].role, "assistant");
    assert.equal(sessions[0].messages[3].content, "Fixing tokens.css now.");
  });

  it("hydrates persisted ACP _title from JSON tool_call args cleanly on session reopen", () => {
    const rec = mapGoSessionDetail(
      {
        catalog: {
          id: "sess-acp-reopen",
          title: "ACP Reopen",
          projectId: "",
          modelId: "acp:antigravity:gemini-4-carbon",
          effort: "high",
          turnCount: 1,
          pinned: false,
          archived: false,
          runState: "idle",
          createdAt: 1797700000,
          updatedAt: 1797700000,
        },
        window: {
          hasMore: false,
          turns: [
            {
              turnSeq: 1,
              modelId: "acp:antigravity:gemini-4-carbon",
              status: "completed",
              createdAt: 1797700000,
              userBlocks: [{ kind: "text", text: "inspect test.py" }],
              assistantBlocks: [
                {
                  kind: "tool_call",
                  callId: "acp-step-1",
                  toolName: "read_file",
                  args: '{"_title":"File D:/WittyWorkGoTestProject/test.py"}',
                },
                {
                  kind: "tool_result",
                  callId: "acp-step-1",
                  toolName: "read_file",
                  text: "print('ok')",
                },
                {
                  kind: "text",
                  text: "All verified.",
                },
              ],
            },
          ],
        },
      },
      new Map(),
      "./image/iris_closeup.png",
      undefined,
      "auto",
    );
    const msgs = rec.messages;
    assert.equal(msgs.length, 2);
    const asst = msgs[1];
    assert.equal(asst.blocks?.[0]?.kind, "activity", "steps capsule must precede final text on reopen");
    assert.equal(asst.blocks?.[1]?.kind, "text");
    assert.equal(asst.blocks?.[1]?.content, "All verified.");
    const step = asst.blocks?.[0]?.steps?.[0];
    assert.equal(step?.title, "D:/WittyWorkGoTestProject/test.py");
    assert.equal(step?.input, undefined, "_title-only internal wrapper must not clutter displayed Input");
    assert.equal(step?.output, "print('ok')");
  });
});
