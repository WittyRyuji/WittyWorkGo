// Lightweight zero-dependency Node built-in unit tests for frontend bridge mappers, events, and Markdown sanitizer.
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  applyCancelUnsentSteers,
  applyDataWittyFrame,
  applyInteractionEvent,
  canRetryErrorCard,
  createRejectedDrafts,
  clearSessionDraftEntry,
  getSessionDraftEntry,
  mergeReturnedSteersIntoDraft,
  returnSteersToSessionDraftCache,
  setSessionDraftEntry,
  buildUnifiedModelOptions,
  classifyToolActivity,
  detectPreviewFileKind,
  extractSessionPlanFromTool,
  formatAgentMentionHandle,
  formatTelemetryModelName,
  isClaudeModelActiveInSession,
  isClaudeModelSpec,
  mapDefaultPermissionToMode,
  mapGoSessionDetail,
  mergeDesktopPrefsFromGo,
  resolveProviderPersonaAvatar,
  resolveSubAgentModelLabel,
  settleRuntimeAgents,
  splitInlineThinkTags,
  summarizeActivitySteps,
  toDesktopPrefsDTO,
  upsertRuntimeSubAgentFromTool,
} from "./mappers.ts";
import { WITTY_KIND, validEventNumber, isRegisteredEvent } from "./events.ts";
import { sanitizeMarkdownHtml } from "../component/sanitizeHtml.ts";
import { DEFAULT_RUNTIME_PREFS } from "./client.ts";
import { getLocaleCatalog, parseLocaleMarkdown, t } from "./locale.ts";
import { decodeTextBytesForPreview, prepareComposerAttachments } from "../component/attachmentPrep.ts";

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
      useLongContextThreshold: false,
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
          pendingTurnId: "from-disk",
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
    assert.equal(errMsg.specialCard.pendingTurnId, "from-disk");
    assert.equal(sess.messages[0].pendingTurnId, "from-disk");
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

  it("keeps a queued Steer after the error card and restores the failed turn's attachment flag", () => {
    const sid = "sess-steer-error";
    let sessions = [
      {
        id: sid,
        title: "Steer Error",
        projectId: "",
        projectName: "",
        model: "gpt:gpt-5",
        mode: "standard",
        runState: "working",
        updatedAgo: "now",
        contextPercent: 0,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        contextTokensLabel: "0%",
        lastTps: 0,
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: null, byModel: {}, modelDetails: {} },
        messages: [
          { id: "u1", role: "user", timestamp: "01:40", content: "Run checks", deliveryState: "delivered", attachments: [{ name: "a.png" }] },
        ],
        changes: [],
        plan: [],
        todos: [],
        openTabs: [],
      },
    ];
    const apply = (kind, seq, payload) => {
      sessions = applyDataWittyFrame(sessions, { sid, seq, kind, ts: "2026-12-20T01:40:01Z", payload }, "./image/iris_closeup.png");
    };
    apply(WITTY_KIND.SESSION_TURN_START, 1, { modelId: "gpt:gpt-5", clientMessageId: "u1" });
    apply(WITTY_KIND.MODEL_STARTED, 2, {});
    apply(WITTY_KIND.MODEL_TEXT_DELTA, 3, { Text: "partial" });
    sessions = [
      {
        ...sessions[0],
        messages: [
          ...sessions[0].messages,
          { id: "u2", role: "user", timestamp: "01:41", content: "steer", deliveryState: "sending", steeringPending: true },
        ],
      },
    ];

    apply(WITTY_KIND.SYSTEM_ERROR, 4, { message: "connection reset", pendingTurnId: "p1" });
    const afterError = sessions[0].messages;
    assert.equal(afterError.length, 4);
    assert.equal(afterError[2].specialCard?.kind, "error", "error card must sit above the queued steer");
    assert.equal(afterError[2].specialCard?.hasAttachments, true, "attachments belong to the failed turn, not the steer");
    assert.equal(afterError[3].id, "u2");
    assert.equal(afterError[3].steeringPending, true);

    apply(WITTY_KIND.SESSION_TURN_START, 5, { modelId: "gpt:gpt-5", clientMessageId: "u2" });
    apply(WITTY_KIND.MODEL_STARTED, 6, {});
    apply(WITTY_KIND.MODEL_TEXT_DELTA, 7, { Text: "second" });
    const afterSteer = sessions[0].messages;
    assert.equal(afterSteer[2].specialCard?.pendingTurn, false, "a committed failed turn is no longer retryable");
    assert.equal(afterSteer[3].deliveryState, "delivered");
    assert.equal(afterSteer[4].content, "second");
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

  it("keeps applyDataWittyFrame 100% idempotent under React StrictMode double-invocation (P1-1)", () => {
    const base = [
      {
        id: "s-strict",
        title: "StrictMode",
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
    // Simulate React StrictMode invoking every state updater twice with identical (prev, env).
    const strictStep = (prev, env) => {
      const first = applyDataWittyFrame(prev, env, "");
      const second = applyDataWittyFrame(prev, env, "");
      assert.strictEqual(second, first, "StrictMode second call must return memoized result");
      return second;
    };
    let s = strictStep(base, { seq: 1, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-strict", payload: {} });
    s = strictStep(s, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_REASON_DELTA, domain: 1, sid: "s-strict", payload: { Text: "ThinkOnce" } });
    s = strictStep(s, { seq: 3, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-strict", payload: { Text: "HelloWorld" } });
    s = strictStep(s, { seq: 4, ts: now, kind: WITTY_KIND.SESSION_TURN_DONE, domain: 2, sid: "s-strict", payload: {} });

    const msg = s[0].messages[0];
    assert.equal(msg.content, "HelloWorld", "delta must never duplicate under StrictMode");
    assert.equal(msg.blocks?.[0]?.steps?.[0]?.text, "ThinkOnce", "reason delta must never duplicate under StrictMode");
    assert.equal(s[0].runState, "done");
  });

  it("never resurrects a stale Sending bubble across app restart when backend reports idle", () => {
    const staleExisting = {
      id: "s-stale",
      title: "Restarted Session",
      project: "WittyWorkGo",
      pinned: false,
      archived: false,
      turnCount: 1,
      model: "Fusion",
      effort: "high",
      permissionMode: "full",
      runState: "idle",
      updatedAgo: "5m",
      updatedOrder: 0,
      subtitle: "Fusion",
      contextPercent: 45,
      contextUsedTokens: 0,
      contextWindowTokens: 128000,
      lastTps: 0,
      contextTokensLabel: "45%",
      usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
      speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
      messages: [
        {
          id: "u-1700000000000",
          role: "user",
          authorName: "Ryuji",
          timestamp: "05:36",
          deliveryState: "sending",
          backendConfirmed: false,
          content: "重新完整review一次看看",
        },
      ],
    };
    const rec = mapGoSessionDetail(
      {
        catalog: {
          id: "s-stale",
          title: "Restarted Session",
          modelId: "Fusion",
          effort: "high",
          permissionMode: "full",
          runState: "idle",
          turnCount: 1,
          updatedAt: 1797716000,
        },
        window: {
          hasMore: false,
          turns: [
            {
              turnSeq: 1,
              modelId: "acp:antigravity:gemini-4-carbon",
              status: "completed",
              createdAt: 1797715000,
              userBlocks: [{ kind: "text", text: "previous turn" }],
              assistantBlocks: [{ kind: "text", text: "done" }],
            },
          ],
        },
      },
      new Map(),
      "./image/iris_closeup.png",
      staleExisting,
      "full",
    );
    assert.equal(rec.runState, "idle");
    assert.equal(rec.messages.length, 2, "stale Sending bubble must be discarded when backend is idle");
    assert.ok(!rec.messages.some((m) => m.deliveryState === "sending"));
  });

  it("preserves full in-flight turn tail [u1, a1(streaming), u2(steeringPending)] across mid-turn Session.Open", () => {
    const nowMs = Date.now();
    const midTurnExisting = {
      id: "s-steer",
      title: "Steering Turn",
      project: "WittyWorkGo",
      pinned: false,
      archived: false,
      turnCount: 1,
      model: "Fusion",
      effort: "high",
      permissionMode: "full",
      runState: "working",
      updatedAgo: "now",
      updatedOrder: 0,
      subtitle: "Fusion",
      contextPercent: 10,
      contextUsedTokens: 0,
      contextWindowTokens: 128000,
      lastTps: 0,
      contextTokensLabel: "10%",
      usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
      speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
      messages: [
        { id: "u-prev", role: "user", authorName: "Ryuji", timestamp: "05:00", deliveryState: "delivered", content: "turn 1" },
        { id: "a-prev", role: "assistant", authorName: "Iris", timestamp: "05:01", deliveryState: "delivered", content: "reply 1" },
        { id: `u-${nowMs}`, role: "user", authorName: "Ryuji", timestamp: "05:10", deliveryState: "delivered", backendConfirmed: true, content: "u1 active prompt" },
        { id: "stream-s-steer-10", role: "assistant", authorName: "Iris", timestamp: "05:10", deliveryState: "sending", streaming: true, content: "partial answer..." },
        { id: `u-${nowMs + 500}`, role: "user", authorName: "Ryuji", timestamp: "05:11", deliveryState: "sending", steeringPending: true, content: "u2 steer follow-up" },
      ],
    };
    const rec = mapGoSessionDetail(
      {
        catalog: {
          id: "s-steer",
          title: "Steering Turn",
          modelId: "Fusion",
          effort: "high",
          permissionMode: "full",
          runState: "running",
          turnCount: 1,
          updatedAt: Math.floor(nowMs / 1000),
        },
        window: {
          hasMore: false,
          turns: [
            {
              turnSeq: 1,
              modelId: "acp:antigravity:gemini-4-carbon",
              status: "completed",
              createdAt: Math.floor(nowMs / 1000) - 60,
              userBlocks: [{ kind: "text", text: "turn 1" }],
              assistantBlocks: [{ kind: "text", text: "reply 1" }],
            },
          ],
        },
      },
      new Map(),
      "./image/iris_closeup.png",
      midTurnExisting,
      "full",
    );
    assert.equal(rec.messages.length, 5, "must preserve committed turn 1 + [u1, a1(streaming), u2(steeringPending)]");
    assert.equal(rec.messages[2].content, "u1 active prompt");
    assert.equal(rec.messages[3].content, "partial answer...");
    assert.equal(rec.messages[4].content, "u2 steer follow-up");
    assert.equal(rec.messages[4].steeringPending, true);
  });

  it("preserves initial text block ID when an inline <think> tag arrives mid-stream", () => {
    const base = [
      {
        id: "s-inline-id",
        title: "Inline Think ID",
        project: "WittyWorkGo",
        pinned: false,
        archived: false,
        turnCount: 0,
        model: "gpt-5",
        effort: "high",
        permissionMode: "auto",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "GPT-5",
        contextPercent: 1,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "0%",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    let s = applyDataWittyFrame(base, { seq: 1, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-inline-id", payload: {} }, "");
    s = applyDataWittyFrame(s, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-inline-id", payload: { Text: "Intro text " } }, "");
    const firstIdBefore = s[0].messages[0].blocks[0].id;
    s = applyDataWittyFrame(s, { seq: 3, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-inline-id", payload: { Text: "<think>checking</think>Final text" } }, "");
    const blocksAfter = s[0].messages[0].blocks;
    assert.equal(blocksAfter.length, 3);
    assert.equal(blocksAfter[0].kind, "text");
    assert.equal(blocksAfter[0].id, firstIdBefore, "initial text block ID must stay stable to avoid SmoothStreamingText unmount/replay");
    assert.equal(blocksAfter[1].kind, "activity");
    assert.equal(blocksAfter[2].kind, "text");
    assert.equal(blocksAfter[2].content, "Final text");
  });

  it("hydrates hasMoreHistory/oldestTurnSeq and preserves previously loaded older pages across Session.Open", () => {
    const baseDetail = {
      catalog: {
        id: "s-paged",
        title: "Long Session",
        modelId: "Fusion",
        effort: "high",
        permissionMode: "full",
        runState: "idle",
        turnCount: 39,
        updatedAt: 1797717600,
      },
      window: {
        hasMore: true,
        oldestTurnSeq: 37,
        turns: [
          {
            turnSeq: 37,
            modelId: "acp:antigravity:gemini-4-carbon",
            status: "completed",
            createdAt: 1797717000,
            userBlocks: [{ kind: "text", text: "turn 37 q" }],
            assistantBlocks: [{ kind: "text", text: "turn 37 a" }],
          },
          {
            turnSeq: 38,
            modelId: "acp:antigravity:gemini-4-carbon",
            status: "completed",
            createdAt: 1797717300,
            userBlocks: [{ kind: "text", text: "turn 38 q" }],
            assistantBlocks: [{ kind: "text", text: "turn 38 a" }],
          },
        ],
      },
    };
    const first = mapGoSessionDetail(baseDetail, new Map(), "./image/iris_closeup.png", undefined, "full");
    assert.equal(first.hasMoreHistory, true);
    assert.equal(first.oldestTurnSeq, 37);
    assert.equal(first.messages.length, 4);

    // Simulate user scrolling up and loading turn 36 ahead of turn 37.
    const withOlder = {
      ...first,
      oldestTurnSeq: 36,
      hasMoreHistory: true,
      messages: [
        { id: "s-paged-t36-u", role: "user", authorName: "Ryuji", timestamp: "05:00", content: "turn 36 q" },
        { id: "s-paged-t36-a", role: "assistant", authorName: "Iris", timestamp: "05:01", content: "turn 36 a" },
        ...first.messages,
      ],
    };
    const refreshed = mapGoSessionDetail(baseDetail, new Map(), "./image/iris_closeup.png", withOlder, "full");
    assert.equal(refreshed.messages.length, 6, "refreshing Session.Open must preserve already-loaded older turns");
    assert.equal(refreshed.oldestTurnSeq, 36);
    assert.equal(refreshed.hasMoreHistory, true);
  });

  it("never spawns ghost Team seats for manage_subagents/define_subagent and routes <convId>:call child steps into owning subagent", () => {
    let agents = upsertRuntimeSubAgentFromTool(undefined, {
      callId: "call_define_1",
      rawName: "other",
      rawTitle: "Run define_subagent",
      rawInput: { Name: "readonly_auditor", Description: "auditor" },
      rawOutput: "",
      status: "done",
      clock: "06:10",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length ?? 0, 0, "define_subagent must never spawn a Team seat");

    // Empty-input manage_subagents initial frame must never fall through and create a ghost seat.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call_manage_1",
      rawName: "other",
      rawTitle: "Run manage_subagents",
      rawInput: "",
      rawOutput: "",
      status: "running",
      clock: "06:10",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length ?? 0, 0, "manage_subagents with empty input must never spawn a Team seat");

    // Real invoke_subagent spawns exactly 1 seat with conversationId.
    const convUuid = "488351eb-3458-494e-8726-ecca5feed082";
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call_sub_1",
      rawName: "other",
      rawTitle: "Run invoke_subagent",
      rawInput: { Role: "Backend Auditor", TypeName: "readonly_auditor", Model: "pro", Prompt: "Audit backend" },
      rawOutput: JSON.stringify({ conversationId: convUuid }),
      status: "done",
      clock: "06:11",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length, 1);
    assert.equal(agents[0].name, "Backend Auditor");

    // Child tool call "<convUuid>:call_read_1" attaches to Backend Auditor's trace instead of spawning another node.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: `${convUuid}:call_read_1`,
      rawName: "read",
      rawTitle: "File manager.go",
      rawInput: { Path: "core/session/manager.go" },
      rawOutput: "Showing lines 1-100",
      status: "done",
      clock: "06:12",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length, 1, "child tool call must not spawn duplicate Team seat");
    assert.ok(
      agents[0].steps?.some((st) => st.label === "File manager.go"),
      "child tool step must route into owning subagent Working Context trace",
    );

    // Follow-up manage_subagents(Action: list) must still keep exactly 1 seat.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call_manage_2",
      rawName: "other",
      rawTitle: "Run manage_subagents",
      rawInput: { Action: "list" },
      rawOutput: "",
      status: "done",
      clock: "06:13",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length, 1);
  });

  it("stamps authoritative turnSeq on SESSION_TURN_DONE and avoids duplicating u1+a1 during Steer handoff", () => {
    const base = [
      {
        id: "s-seq",
        title: "TurnSeq Test",
        project: "WittyWorkGo",
        pinned: false,
        archived: false,
        turnCount: 39,
        model: "gpt-5",
        effort: "high",
        permissionMode: "auto",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "GPT-5",
        contextPercent: 10,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "10%",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    let s = applyDataWittyFrame(base, { seq: 1, ts: now, kind: WITTY_KIND.SESSION_TURN_START, domain: 2, sid: "s-seq", payload: { TurnSeq: 40 } }, "");
    s = applyDataWittyFrame(s, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_TEXT_DELTA, domain: 1, sid: "s-seq", payload: { Text: "Turn 40 answer" } }, "");
    s = applyDataWittyFrame(s, { seq: 3, ts: now, kind: WITTY_KIND.SESSION_TURN_DONE, domain: 2, sid: "s-seq", payload: { TurnSeq: 40 } }, "");
    assert.equal(s[0].messages[0].turnSeq, 40, "SESSION_TURN_DONE must stamp authoritative TurnSeq for Branch");
    assert.equal(s[0].turnCount, 40);
  });

  it("never duplicates a reused subagent seat across turns, auto-binds unbound ACP child UUIDs, and resolves tier model labels", () => {
    // Turn 1: launch seat with an old callId and settle to idle.
    let agents = upsertRuntimeSubAgentFromTool(undefined, {
      callId: "call_t1_chat",
      rawName: "other",
      rawTitle: "Run invoke_subagent",
      rawInput: {
        Role: "Chat, Team & Bridge Auditor",
        TypeName: "full_repo_auditor",
        Model: "pro",
        Prompt: "Audit old Chat & Bridge turn 1",
      },
      rawOutput: JSON.stringify({
        conversationId: "aaaaaaaa-1111-2222-3333-444444444444",
        usage: { inputTokens: 900, outputTokens: 200, cachedTokens: 100 },
      }),
      status: "done",
      clock: "07:00",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    agents = settleRuntimeAgents(agents, "idle");
    assert.equal(agents?.length, 1);
    assert.equal(agents[0].status, "idle");

    // Turn 2 frame 1: AGY launches same Role with new callId and EMPTY rawOutput -> reuses idle seat and resets stale turn 1 data.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call_t2_chat",
      rawName: "other",
      rawTitle: "Run invoke_subagent",
      rawInput: {
        Role: "Chat, Team & Bridge Auditor",
        TypeName: "full_repo_auditor",
        Model: "pro",
        Prompt: "Audit desktop/ui/component/rightpanel/TeamPane.tsx and desktop/ui/bridge/personaCatalog.ts",
      },
      rawOutput: "",
      status: "running",
      clock: "07:05",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length, 1, "reusing idle slot must keep exactly 1 seat");
    assert.equal(agents[0].activeCallId, "call_t2_chat");
    assert.equal(agents[0].conversationId, undefined, "stale turn 1 conversationId must be cleared on slot reuse");
    assert.equal(agents[0].tokensUsed, 0, "stale turn 1 tokensUsed must be cleared on slot reuse");

    // Turn 2 frame 2: tool_call_update(completed) for SAME call_t2_chat with empty rawInput/rawOutput MUST NOT duplicate the seat!
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call_t2_chat",
      rawName: "other",
      rawTitle: "Run invoke_subagent",
      rawInput: "",
      rawOutput: "",
      status: "done",
      clock: "07:05",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length, 1, "follow-up tool_call_update on reused slot must NEVER spawn a duplicate seat");
    assert.equal(agents[0].name, "Chat, Team & Bridge Auditor");
    assert.equal(agents[0].status, "running");

    // Launch a second parallel subagent (Backend Core Auditor) with empty rawOutput.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call_t2_be",
      rawName: "other",
      rawTitle: "Run invoke_subagent",
      rawInput: {
        Role: "Backend Core Auditor",
        TypeName: "full_repo_auditor",
        Model: "pro",
        Prompt: "Audit core/session/manager.go and core/capsule/window.go",
      },
      rawOutput: "",
      status: "done",
      clock: "07:05",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    assert.equal(agents?.length, 2);

    // Emit unbound "<uuid>:call_..." child tool calls and verify path-clue auto-binding + accurate cumulative stepCount.
    const uuidBe = "11111111-aaaa-bbbb-cccc-000000000001";
    const uuidChat = "22222222-aaaa-bbbb-cccc-000000000002";
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: `${uuidBe}:call_read_1`,
      rawName: "read",
      rawTitle: "File core/session/manager.go",
      rawInput: { Path: "core/session/manager.go" },
      rawOutput: "ok",
      status: "done",
      clock: "07:06",
      fallbackModel: "acp:antigravity:gemini-4-carbon",
    });
    for (let i = 1; i <= 30; i++) {
      agents = upsertRuntimeSubAgentFromTool(agents, {
        callId: `${uuidChat}:call_read_${i}`,
        rawName: "read",
        rawTitle: `File desktop/ui/component/rightpanel/TeamPane.tsx`,
        rawInput: { Path: "desktop/ui/component/rightpanel/TeamPane.tsx" },
        rawOutput: "ok",
        status: "done",
        clock: "07:06",
        fallbackModel: "acp:antigravity:gemini-4-carbon",
      });
    }
    assert.equal(agents?.length, 2, "child tool calls must never create extra Team seats");
    const chatSeat = agents.find((a) => a.name === "Chat, Team & Bridge Auditor");
    const beSeat = agents.find((a) => a.name === "Backend Core Auditor");
    assert.equal(beSeat?.conversationId, uuidBe, "backend UUID must auto-bind via manager.go path clue");
    assert.equal(chatSeat?.conversationId, uuidChat, "chat UUID must auto-bind via TeamPane.tsx path clue");
    assert.equal(chatSeat?.stepCount, 31, "stepCount must track cumulative steps beyond 24-item ring buffer");
    assert.equal(chatSeat?.steps?.length, 24, "steps preview ring buffer stays bounded at 24");

    // Verify sub-agent tier alias resolution against provider catalog.
    const agyProviders = [
      {
        id: "acp-antigravity",
        name: "Antigravity (ACP)",
        kind: "acp",
        status: "connected",
        enabled: true,
        models: [
          { id: "acp:antigravity:gemini-4-carbon", label: "Gemini Carbon" },
          { id: "acp:antigravity:gemini-4-neon", label: "Gemini Neon" },
        ],
      },
      {
        id: "api-google",
        name: "Google Gemini",
        kind: "byok",
        status: "connected",
        enabled: true,
        models: [
          { id: "api:google:gemini-2.5-pro", label: "Gemini 2.5 Pro" },
          { id: "api:google:gemini-2.5-flash", label: "Gemini 2.5 Flash" },
          { id: "api:google:gemini-2.5-flash-lite", label: "Gemini 2.5 Flash Lite" },
        ],
      },
    ];
    assert.equal(
      resolveSubAgentModelLabel("pro", "acp:antigravity:gemini-4-carbon", agyProviders),
      "Gemini Carbon · Pro",
    );
    assert.equal(
      resolveSubAgentModelLabel("inherit", "acp:antigravity:gemini-4-carbon", agyProviders),
      "Gemini Carbon",
    );
    assert.equal(
      resolveSubAgentModelLabel("flash", "acp:antigravity:gemini-4-carbon", agyProviders),
      "Gemini Flash",
    );
    assert.equal(
      resolveSubAgentModelLabel("flash_lite", "acp:antigravity:gemini-4-carbon", agyProviders),
      "Gemini Flash Lite",
    );
    assert.equal(
      resolveSubAgentModelLabel("pro", "api:google:gemini-2.5-pro", agyProviders),
      "Gemini 2.5 Pro",
    );
    assert.equal(
      resolveSubAgentModelLabel("flash", "api:google:gemini-2.5-pro", agyProviders),
      "Gemini 2.5 Flash",
    );
  });

  it("rewrites file:/// anchors safely in sanitizeMarkdownHtml and enforces strict streamReducer/hydrator invariants", async () => {
    const { Window } = await import("happy-dom");
    const win = new Window();
    const prevDoc = globalThis.document;
    globalThis.document = win.document;
    try {
      const cleaned = sanitizeMarkdownHtml(
        '<p><a href="file:///D:/WittyWorkGoTestProject/WittyWorkGo_Full_Repo_6D_Audit_2026-12-20.md#L10-L20">Audit</a> <a href="javascript:alert(1)">Bad</a> <a href="https://github.com/safe" data-local-href="file:///C:/secret.txt">Spoof</a></p>',
      );
      assert.match(cleaned, /data-local-href="file:\/\/\/D:\/WittyWorkGoTestProject\/WittyWorkGo_Full_Repo_6D_Audit_2026-12-20\.md#L10-L20"/);
      assert.match(cleaned, /href="#local-file"/);
      assert.doesNotMatch(cleaned, /javascript:/i);
      assert.doesNotMatch(cleaned, /C:\/secret\.txt/, "untrusted raw data-local-href on https anchor must be stripped");
    } finally {
      globalThis.document = prevDoc;
      await win.close();
    }

    // Stream reducer: MODEL_STARTED keeps turnSeq, MODEL_FINISHED keeps runState="working" & activeGoal & streaming
    // without leaking archivedThoughts into visible content, MODEL_USAGE deduplicates cumulative frames,
    // and "network interrupted" stays an error (never misclassified as user cancel).
    const base = [
      {
        id: "s-p2",
        title: "P2 Stream Test",
        project: "",
        model: "gpt:gpt-5",
        effort: "medium",
        permissionMode: "auto",
        runState: "working",
        activeGoal: { text: "Finish audit", updatedAt: "08:00" },
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "GPT-5",
        contextPercent: 0,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        lastTps: 0,
        contextTokensLabel: "0%",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    const now = Math.floor(Date.now() / 1000);
    let s = applyDataWittyFrame(base, { seq: 1, ts: now, kind: WITTY_KIND.SESSION_TURN_START, domain: 2, sid: "s-p2", payload: { TurnSeq: 7 } }, "");
    s = applyDataWittyFrame(s, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-p2", payload: { ModelID: "gpt:gpt-5" } }, "");
    s = applyDataWittyFrame(s, { seq: 3, ts: now, kind: WITTY_KIND.MODEL_REASON_DELTA, domain: 1, sid: "s-p2", payload: { Text: "internal thought only" } }, "");
    s = applyDataWittyFrame(s, { seq: 31, ts: now, kind: WITTY_KIND.MODEL_USAGE, domain: 1, sid: "s-p2", payload: { InputTokens: 500, OutputTokens: 100 } }, "");
    s = applyDataWittyFrame(s, { seq: 32, ts: now, kind: WITTY_KIND.MODEL_USAGE, domain: 1, sid: "s-p2", payload: { InputTokens: 500, OutputTokens: 100 } }, "");
    assert.equal(s[0].usage.input, 500, "duplicate MODEL_USAGE frame in same step must not double-count");
    s = applyDataWittyFrame(s, { seq: 4, ts: now, kind: WITTY_KIND.MODEL_FINISHED, domain: 1, sid: "s-p2", payload: {} }, "");
    assert.equal(s[0].runState, "working", "MODEL_FINISHED must keep runState=working until SESSION_TURN_DONE");
    assert.equal(s[0].activeGoal?.text, "Finish audit", "MODEL_FINISHED must not clear activeGoal mid-turn");
    assert.equal(s[0].messages[0].streaming, true, "MODEL_FINISHED must keep streaming=true until SESSION_TURN_DONE");
    s = applyDataWittyFrame(s, { seq: 5, ts: now, kind: WITTY_KIND.SESSION_TURN_DONE, domain: 2, sid: "s-p2", payload: {} }, "");
    assert.equal(s[0].runState, "done", "SESSION_TURN_DONE transitions runState to done");
    assert.equal(s[0].messages[0].turnSeq, 7, "MODEL_STARTED must preserve SESSION_TURN_START turnSeq through SESSION_TURN_DONE");
    assert.equal(s[0].messages[0].content, "", "archived internal thoughts must never leak into visible message content");

    const errState = applyDataWittyFrame(
      base,
      { seq: 6, ts: now, kind: WITTY_KIND.SYSTEM_ERROR, domain: 0, sid: "s-p2", payload: { Message: "network interrupted by peer" } },
      "",
    );
    assert.equal(errState[0].runState, "error", "network interrupted must remain error, never misclassified as user cancel");

    // Hydrator: cumulative multi-turn ledger totals must NEVER inflate contextUsedTokens when per-turn ContextUsed is absent.
    const hydrated = mapGoSessionDetail(
      {
        catalog: {
          id: "s-ctx",
          title: "Long Chat",
          projectId: "",
          modelId: "gpt:gpt-5",
          effort: "medium",
          permissionMode: "auto",
          turnCount: 25,
          createdAt: now,
          updatedAt: now,
        },
        usage: { totalInput: 500000, totalOutput: 100000, totalCached: 0, totalCacheWrite: 0 },
        window: { turns: [], hasMore: false, oldestTurnSeq: 0 },
      },
      new Map(),
      "",
    );
    assert.equal(hydrated.contextUsedTokens, 0, "cumulative multi-turn ledger must not masquerade as current context occupancy");

    // Round 4 P1 regressions: multi-step MODEL_USAGE across MODEL_FINISHED must accumulate step 2+ tokens
    // even when step 2 has smaller output than step 1, and MODEL_FINISHED must preserve runState="asking".
    const multiBase = [
      {
        ...base[0],
        id: "s-multistep",
        runState: "working",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        messages: [],
      },
    ];
    let ms = applyDataWittyFrame(multiBase, { seq: 101, ts: now, kind: WITTY_KIND.SESSION_TURN_START, domain: 2, sid: "s-multistep", payload: { TurnSeq: 1 } }, "");
    ms = applyDataWittyFrame(ms, { seq: 102, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-multistep", payload: { ModelID: "gpt:gpt-5" } }, "");
    ms = applyDataWittyFrame(ms, { seq: 103, ts: now, kind: WITTY_KIND.MODEL_USAGE, domain: 1, sid: "s-multistep", payload: { InputTokens: 1000, OutputTokens: 500 } }, "");
    ms = applyDataWittyFrame(ms, { seq: 104, ts: now, kind: WITTY_KIND.MODEL_FINISHED, domain: 1, sid: "s-multistep", payload: {} }, "");
    ms = applyDataWittyFrame(ms, { seq: 105, ts: now, kind: WITTY_KIND.MODEL_USAGE, domain: 1, sid: "s-multistep", payload: { InputTokens: 1200, OutputTokens: 120 } }, "");
    assert.equal(ms[0].usage.input, 2200, "step 2 MODEL_USAGE after MODEL_FINISHED must accumulate input tokens");
    assert.equal(ms[0].usage.output, 620, "step 2 smaller output tokens must not be swallowed by step 1 prevSeen");

    const askingBase = [{ ...ms[0], runState: "asking" }];
    const afterAskFinish = applyDataWittyFrame(askingBase, { seq: 106, ts: now, kind: WITTY_KIND.MODEL_FINISHED, domain: 1, sid: "s-multistep", payload: {} }, "");
    assert.equal(afterAskFinish[0].runState, "asking", "MODEL_FINISHED arriving during asking must preserve asking state");
  });

  it("restores real subagent model, stepCount, usage, and SubModels ledger slices without inflating root contextUsedTokens", () => {
    const now = Math.floor(Date.now() / 1000);
    const rootModel = "acp:antigravity:gemini-4-carbon";
    const subModel = "acp:antigravity:gemini-helium-tiered-xhigh";
    const convId = "8777a859-b6cf-4807-8264-d62d92e173bd";

    const liveBase = [
      {
        id: "s-subtel",
        title: "Subagent Telemetry",
        project: "",
        model: rootModel,
        effort: "high",
        permissionMode: "full",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "Gemini 4 Carbon",
        contextPercent: 0,
        contextUsedTokens: 0,
        contextWindowTokens: 1000000,
        lastTps: 0,
        contextTokensLabel: "0%",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];

    let s = applyDataWittyFrame(liveBase, { seq: 1, ts: now, kind: WITTY_KIND.SESSION_TURN_START, domain: 2, sid: "s-subtel", payload: { TurnSeq: 1 } }, "");
    s = applyDataWittyFrame(s, { seq: 2, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-subtel", payload: { ModelID: rootModel } }, "");
    s = applyDataWittyFrame(
      s,
      {
        seq: 3,
        ts: now,
        kind: WITTY_KIND.MODEL_TOOL_PROGRESS,
        domain: 1,
        sid: "s-subtel",
        payload: {
          CallID: "call-sub-1",
          Name: "invoke_subagent",
          Title: "Run invoke_subagent",
          Status: "completed",
          Input: { Role: "Backend Auditor", TypeName: "research", Model: "pro", Prompt: "Audit Go backend" },
          Output: JSON.stringify({
            conversationId: convId,
            model: subModel,
            stepCount: 16,
            usage: { inputTokens: 492621, cachedTokens: 4256335, outputTokens: 39922, totalTokens: 4788878 },
          }),
        },
      },
      "",
    );

    const subSeat = s[0].runtimeAgents?.find((a) => a.conversationId === convId);
    assert.ok(subSeat, "expected runtime subagent seat bound to conversationId");
    assert.equal(subSeat.model, "Gemini Helium", `expected real subagent model label, got ${subSeat.model}`);
    assert.equal(subSeat.stepCount, 16, "expected real transcript stepCount=16 on subagent seat");
    assert.equal(subSeat.usage?.input, 492621);
    assert.equal(subSeat.usage?.cacheRead, 4256335);
    assert.equal(subSeat.usage?.output, 39922);

    // Emit live MODEL_USAGE with SubModels twice (monotonic + final duplicate) -> no double-counting, root context stays isolated.
    const usagePayload = {
      InputTokens: 100000,
      CachedTokens: 400000,
      OutputTokens: 20000,
      ContextUsed: 120000,
      ContextWindow: 1000000,
      subModels: {
        [subModel]: { inputTokens: 492621, cachedTokens: 4256335, outputTokens: 39922 },
      },
    };
    s = applyDataWittyFrame(s, { seq: 4, ts: now, kind: WITTY_KIND.MODEL_USAGE, domain: 1, sid: "s-subtel", payload: usagePayload }, "");
    s = applyDataWittyFrame(s, { seq: 5, ts: now, kind: WITTY_KIND.MODEL_USAGE, domain: 1, sid: "s-subtel", payload: usagePayload }, "");

    assert.equal(s[0].usage.input, 592621, "session total input = root + subagent (no double-count)");
    assert.equal(s[0].usage.cacheRead, 4656335, "session total cacheRead = root + subagent");
    assert.equal(s[0].usage.output, 59922, "session total output = root + subagent");
    assert.equal(s[0].usage.byModel[rootModel], 520000, "byModel root slice matches L1 only");
    assert.equal(s[0].usage.byModel[subModel], 4788878, "byModel subagent slice matches Helium subagent only");
    assert.equal(s[0].contextUsedTokens, 120000, "root contextUsedTokens must stay isolated from SubModels");

    // Verify historical hydration restores real subagent model, stepCount, usage, and SubModels ledger slices across restart.
    const hydrated = mapGoSessionDetail(
      {
        catalog: {
          id: "s-subtel-reopen",
          title: "Reopened Subagent Session",
          projectId: "",
          modelId: rootModel,
          effort: "high",
          permissionMode: "full",
          turnCount: 1,
          createdAt: now,
          updatedAt: now,
        },
        usage: {
          totalInput: 592621,
          totalOutput: 59922,
          totalCached: 4656335,
          totalCacheWrite: 0,
          byModel: {
            [rootModel]: { input: 100000, output: 20000, cached: 400000, cacheWrite: 0, hasCacheWrite: false },
            [subModel]: { input: 492621, output: 39922, cached: 4256335, cacheWrite: 0, hasCacheWrite: false },
          },
        },
        window: {
          turns: [
            {
              turnSeq: 1,
              modelId: rootModel,
              effort: "high",
              status: "completed",
              createdAt: now,
              usage: usagePayload,
              userBlocks: [{ kind: "text", text: "audit repo" }],
              assistantBlocks: [
                {
                  kind: "tool_call",
                  callId: "call-sub-1",
                  toolName: "invoke_subagent",
                  text: JSON.stringify({ Role: "Backend Auditor", TypeName: "research", Model: "pro" }),
                },
                {
                  kind: "tool_result",
                  callId: "call-sub-1",
                  toolName: "invoke_subagent",
                  text: JSON.stringify({
                    conversationId: convId,
                    model: subModel,
                    stepCount: 16,
                    usage: { inputTokens: 492621, cachedTokens: 4256335, outputTokens: 39922, totalTokens: 4788878 },
                  }),
                },
                { kind: "text", text: "Audit finished." },
              ],
            },
          ],
          hasMore: false,
          oldestTurnSeq: 1,
        },
      },
      new Map(),
      "",
    );
    const reopenedSeat = hydrated.runtimeAgents?.find((a) => a.conversationId === convId);
    assert.ok(reopenedSeat, "reopened session must restore subagent seat from Capsule tool_result");
    assert.equal(reopenedSeat.model, "Gemini Helium", `reopened model=${reopenedSeat.model}`);
    assert.equal(reopenedSeat.stepCount, 16);
    assert.equal(reopenedSeat.usage?.input, 492621);
    assert.equal(reopenedSeat.usage?.cacheRead, 4256335);
    assert.equal(reopenedSeat.usage?.output, 39922);
    assert.equal(hydrated.contextUsedTokens, 120000, "reopened contextUsedTokens stays root-only");
    assert.equal(hydrated.usage.byModel[rootModel], 520000);
    assert.equal(hydrated.usage.byModel[subModel], 4788878);
    assert.equal(hydrated.usage.subInput, 492621, "reopened subInput falls back cleanly from turn subModels");
    assert.equal(hydrated.usage.subCached, 4256335);
    assert.equal(hydrated.usage.subOutput, 39922);
  });

  it("handles v6 estimate-to-exact cache split, ledger subInput accounting, send_message telemetry, and alias preservation", () => {
    const rootModel = "acp:antigravity:gemini-4-carbon";
    const subModel = "acp:antigravity:gemini-helium-tiered-xhigh";
    const convA = "11111111-aaaa-bbbb-cccc-000000000001";
    const convB = "22222222-aaaa-bbbb-cccc-000000000002";
    const now = Date.now();
    const liveBase = [
      {
        id: "s-v6",
        title: "v6 Hardening",
        project: "",
        model: rootModel,
        effort: "high",
        permissionMode: "full",
        runState: "working",
        updatedAgo: "now",
        updatedOrder: 0,
        subtitle: "Gemini 4 Carbon",
        contextPercent: 0,
        contextUsedTokens: 0,
        contextWindowTokens: 1000000,
        lastTps: 0,
        contextTokensLabel: "0%",
        usage: { input: 0, output: 0, cacheWrite: null, cacheRead: 0, byModel: {}, modelDetails: {} },
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: null, generationTokensPerSecond: null },
        messages: [],
      },
    ];
    let s = applyDataWittyFrame(
      liveBase,
      { seq: 1, ts: now, kind: WITTY_KIND.SESSION_TURN_START, domain: 2, sid: "s-v6", payload: { TurnSeq: 1 } },
      "",
    );
    s = applyDataWittyFrame(
      s,
      { seq: 2, ts: now, kind: WITTY_KIND.MODEL_STARTED, domain: 1, sid: "s-v6", payload: { ModelID: rootModel } },
      "",
    );

    // 1. P1-1 double-insurance: estimate frame (415,100 input, 0 cached) replaced by exact cache-split frame must converge without 2x inflation.
    s = applyDataWittyFrame(
      s,
      {
        seq: 3,
        ts: now + 50,
        kind: WITTY_KIND.MODEL_USAGE,
        domain: 1,
        sid: "s-v6",
        payload: {
          ModelID: rootModel,
          Usage: { InputTokens: 415100, CachedTokens: 0, OutputTokens: 0, ContextUsed: 415100, ContextWindow: 1000000 },
        },
      },
      "",
    );
    s = applyDataWittyFrame(
      s,
      {
        seq: 4,
        ts: now + 200,
        kind: WITTY_KIND.MODEL_USAGE,
        domain: 1,
        sid: "s-v6",
        payload: {
          ModelID: rootModel,
          Usage: {
            InputTokens: 2257,
            CachedTokens: 415061,
            OutputTokens: 1505,
            ContextUsed: 417318,
            ContextWindow: 1000000,
            subModels: {
              [subModel]: { inputTokens: 10000, cachedTokens: 50000, outputTokens: 2000, cacheWriteTokens: 0 },
            },
          },
        },
      },
      "",
    );
    assert.equal(s[0].usage.input, 12257, "estimate replaced cleanly: 2257 root + 10000 sub");
    assert.equal(s[0].usage.cacheRead, 465061, "415061 root + 50000 sub");
    assert.equal(s[0].usage.output, 3505, "1505 root + 2000 sub");
    assert.equal(s[0].usage.cacheWrite, null, "subagent zero cacheWrite must not clobber unknown root null");
    assert.equal(s[0].usage.subInput, 10000, "live subInput tracked for exact L1 Own subtraction");
    assert.equal(s[0].usage.subCached, 50000);
    assert.equal(s[0].usage.subOutput, 2000);
    assert.equal(s[0].usage.byModel[rootModel], 418823, "root byModel converged to exact 418,823 (no 834K 2x inflation)");
    assert.equal(s[0].usage.byModel[subModel], 62000);

    // 1b. Ask-mode permission card increments stepIndex mid-turn -> subsequent cumulative ACP MODEL_USAGE must NOT double-count!
    s = applyInteractionEvent(s, {
      sid: "s-v6",
      callId: "perm-1",
      kind: "permission",
      title: "Run go test",
      detail: "Allow shell command?",
      options: [{ id: "allow", label: "Allow" }],
    });
    s = applyDataWittyFrame(
      s,
      {
        seq: 5,
        ts: now + 350,
        kind: WITTY_KIND.MODEL_USAGE,
        domain: 1,
        sid: "s-v6",
        payload: {
          ModelID: rootModel,
          Usage: {
            InputTokens: 2500,
            CachedTokens: 415061,
            OutputTokens: 1700,
            ContextUsed: 417561,
            ContextWindow: 1000000,
          },
        },
      },
      "",
    );
    assert.equal(s[0].usage.input, 12500, "Ask permission mid-turn must apply only +243 root delta (2500 + 10000 sub)");
    assert.equal(s[0].usage.cacheRead, 465061, "Ask permission mid-turn must not double-count cached tokens");
    assert.equal(s[0].usage.output, 3700, "Ask permission mid-turn must apply only +195 output delta");

    // 2. P1-2 & P2-4: prefixed JSON output, concrete model preservation over "pro" alias, send_message telemetry, and distinct convId isolation.
    let agents = upsertRuntimeSubAgentFromTool(undefined, {
      callId: "call-a",
      rawName: "invoke_subagent",
      rawTitle: "Run invoke_subagent",
      rawInput: { Role: "Backend Auditor", TypeName: "research", Model: "pro", Prompt: "Audit core" },
      rawOutput: `Created the following subagent:\n{"conversationId":"${convA}","model":"${subModel}","stepCount":4,"usage":{"inputTokens":5000,"cachedTokens":20000,"outputTokens":500}}`,
      status: "done",
      clock: "10:00",
      fallbackModel: rootModel,
    });
    assert.equal(agents?.length, 1);
    assert.equal(agents[0].model, "Gemini Helium");

    // Subsequent update carrying generic alias "pro" without reported model must NOT downgrade concrete model.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call-a",
      rawName: "invoke_subagent",
      rawTitle: "Run invoke_subagent",
      rawInput: { Role: "Backend Auditor", Model: "pro" },
      rawOutput: "",
      status: "done",
      clock: "10:01",
      fallbackModel: rootModel,
    });
    assert.equal(agents[0].model, "Gemini Helium", "generic alias must not downgrade learned concrete model");

    // 3. Telemetry model display normalization for ACP variant slugs (gemini-helium-tiered-xhigh, swe-2-1-medium) without stripping real -max names.
    const acpProviders = [
      {
        id: "acp-antigravity",
        name: "Antigravity (ACP)",
        kind: "acp",
        enabled: true,
        status: "connected",
        models: [{ id: "acp:antigravity:gemini-helium", label: "Gemini Helium" }],
      },
      {
        id: "acp-devin",
        name: "Devin (ACP)",
        kind: "acp",
        enabled: true,
        status: "connected",
        models: [{ id: "acp:devin:swe-2-1", label: "SWE-2.1" }],
      },
    ];
    assert.equal(formatTelemetryModelName("acp:antigravity:gemini-helium-tiered-xhigh", acpProviders), "Gemini Helium");
    assert.equal(formatTelemetryModelName("acp:antigravity:gemini-helium-tiered-xhigh", []), "Gemini Helium");
    assert.equal(formatTelemetryModelName("gemini-helium-tiered-xhigh", []), "Gemini Helium");
    assert.equal(formatTelemetryModelName("acp:devin:swe-2-1-medium", acpProviders), "SWE-2.1");
    assert.equal(formatTelemetryModelName("acp:devin:swe-2-1-medium", []), "SWE-2.1");
    assert.equal(formatTelemetryModelName("swe-2-1-medium", []), "SWE-2.1");
    assert.equal(formatTelemetryModelName("qwen-max", []), "qwen-max", "must not strip legitimate -max model suffix");

    // send_message updates existing seat's cumulative usage, stepCount, and terminal status.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call-send-a",
      rawName: "send_message",
      rawTitle: "Run send_message",
      rawInput: { Recipient: convA, Message: "check edge case" },
      rawOutput: JSON.stringify({
        conversationId: convA,
        model: subModel,
        stepCount: 7,
        status: "completed",
        usage: { inputTokens: 8000, cachedTokens: 30000, outputTokens: 900 },
      }),
      status: "done",
      clock: "10:02",
      fallbackModel: rootModel,
    });
    assert.equal(agents[0].stepCount, 7);
    assert.equal(agents[0].usage?.input, 8000);
    assert.equal(agents[0].usage?.cacheRead, 30000);
    assert.equal(agents[0].status, "idle");

    // Distinct explicit conversationId convB with same Role name must NOT overwrite idle seat convA.
    agents = upsertRuntimeSubAgentFromTool(agents, {
      callId: "call-b",
      rawName: "invoke_subagent",
      rawTitle: "Run invoke_subagent",
      rawInput: { Role: "Backend Auditor", TypeName: "research", Model: "pro", Prompt: "Second run" },
      rawOutput: JSON.stringify({
        conversationId: convB,
        model: subModel,
        stepCount: 2,
        usage: { inputTokens: 1200, cachedTokens: 4000, outputTokens: 300 },
      }),
      status: "done",
      clock: "10:05",
      fallbackModel: rootModel,
    });
    assert.equal(agents?.length, 2, "explicitly distinct conversationId must keep its own seat");
    assert.equal(agents.find((a) => a.conversationId === convA)?.usage?.input, 8000);
    assert.equal(agents.find((a) => a.conversationId === convB)?.usage?.input, 1200);
  });

  it("detects third-party/ACP Claude models accurately for permanent No Claude banner without false positives", () => {
    assert.equal(isClaudeModelSpec("acp:antigravity:claude-opus-4-6"), true);
    assert.equal(isClaudeModelSpec("api:byok-or:anthropic/claude-sonnet-4.6"), true);
    assert.equal(isClaudeModelSpec("Claude 4.5 Haiku"), true);
    assert.equal(isClaudeModelSpec("gemini-4-carbon"), false);
    assert.equal(isClaudeModelSpec("gpt-5.4"), false);
    assert.equal(isClaudeModelSpec("claudette-coder-7b"), false);

    const providers = [
      {
        id: "byok-or",
        name: "OpenRouter",
        kind: "byok",
        apiProtocol: "openai-chat",
        status: "connected",
        detail: "ok",
        modelsCount: 2,
        enabled: true,
        models: [
          { id: "api:byok-or:my-alias", nativeId: "anthropic/claude-3.7-sonnet", label: "Custom Alias" },
          { id: "api:byok-or:deepseek-r1", nativeId: "deepseek/deepseek-r1", label: "DeepSeek R1" },
        ],
      },
    ];
    // Custom alias wrapping an underlying Claude nativeId must still trigger the banner.
    assert.equal(isClaudeModelActiveInSession("api:byok-or:my-alias", providers), true);
    assert.equal(isClaudeModelActiveInSession("api:byok-or:deepseek-r1", providers), false);

    // Fusion mode checks active seats and pinned role bindings.
    assert.equal(
      isClaudeModelActiveInSession("Fusion", providers, {
        fusionMain: { model: "Gemini 4" },
        fusionWorkers: [{ model: "GPT-5" }],
        fusionLights: [{ model: "Gemini 4 Flash" }],
        fusionRoleBindings: [{ mode: "pool", pinnedModel: "Claude 4.5" }],
      }),
      false,
    );
    assert.equal(
      isClaudeModelActiveInSession("Fusion", providers, {
        fusionMain: { model: "Gemini 4" },
        fusionWorkers: [{ model: "acp:devin:claude-sonnet-4-5" }],
        fusionLights: [{ model: "Gemini 4 Flash" }],
      }),
      true,
    );
  });

  it("loads desktop/ui/locale/*.md directly via ?raw with 100% EN/ZH key and placeholder parity", () => {
    const en = getLocaleCatalog("en-US");
    const zh = getLocaleCatalog("zh-CN");
    const enKeys = Object.keys(en).sort();
    const zhKeys = Object.keys(zh).sort();
    assert.ok(enKeys.length >= 190, `expected >= 190 desktop locale keys, got ${enKeys.length}`);
    assert.deepEqual(enKeys, zhKeys, "en-US.md and zh-CN.md must have identical key sets");

    const extractPlaceholders = (str) =>
      Array.from(str.matchAll(/\{(\w+)\}/g), (m) => m[1]).sort();
    for (const key of enKeys) {
      assert.deepEqual(
        extractPlaceholders(en[key]),
        extractPlaceholders(zh[key]),
        `placeholder mismatch for key ${key}`,
      );
    }

    assert.equal(t("zh-CN", "pro.ask_iris", { start: 10, end: 20 }), "向 Iris 追问 L10–L20");
    assert.equal(t("en-US", "pro.ask_iris", { start: 10 }), "Ask Iris about L10–L{end}");
    assert.equal(t("zh-CN", "missing.nonexistent.key"), "missing.nonexistent.key");

    const parsed = parseLocaleMarkdown('# comment\n\nsample.key: "Hello \\"Iris\\" {n}"\n');
    assert.equal(parsed["sample.key"], 'Hello "Iris" {n}');
  });

  it("maps structured ACP permission command, paths, rawInput, privateZoneWarning, and alwaysOnlyWarning onto SpecialMessageCard", () => {
    const sid = "sess-perm-card";
    const baseSessions = [
      {
        id: sid,
        title: "Perm Mapping",
        projectId: "",
        projectName: "",
        model: "acp:antigravity:gemini-4",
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
        messages: [],
        changes: [],
        plan: [],
        todos: [],
        openTabs: [],
      },
    ];
    const next = applyInteractionEvent(
      baseSessions,
      {
        sid,
        callId: "call-perm-acp",
        kind: "permission",
        title: "Run cleanup script",
        detail: "execute",
        command: "rm -rf src && echo done",
        paths: ["C:\\Outside\\secret.txt", "src/main.go"],
        rawInput: '{"command":"rm -rf src && echo done","cwd":"C:\\\\Outside"}',
        privateZoneWarning: true,
        disableRemember: true,
        alwaysOnlyWarning: true,
        options: [
          { id: "opt_always", label: "Allow always", description: "allow_always", kind: "allow_always" },
          { id: "opt_deny", label: "Reject", description: "reject_once", kind: "reject_once" },
        ],
      },
      "./image/iris_closeup.png",
    );
    const card = next[0].messages[0].specialCard;
    assert.equal(card.kind, "permission");
    assert.equal(card.title, "Run cleanup script");
    assert.equal(card.command, "rm -rf src && echo done");
    assert.deepEqual(card.paths, ["C:\\Outside\\secret.txt", "src/main.go"]);
    assert.equal(card.rawInput, '{"command":"rm -rf src && echo done","cwd":"C:\\\\Outside"}');
    assert.equal(card.privateZoneWarning, true);
    assert.equal(card.disableRemember, true);
    assert.equal(card.alwaysOnlyWarning, true);
    assert.equal(card.options[0].kind, "allow_always");
  });

  it("propagates incompleteReason on SESSION_TURN_DONE and preserves it when hydrating persisted WindowTurns", () => {
    const sid = "sess-trunc";
    let sessions = [
      {
        id: sid,
        title: "Trunc",
        projectId: "",
        projectName: "",
        model: "gpt:gpt-5",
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
        messages: [{ id: "u1", role: "user", timestamp: "01:40", content: "write essay", deliveryState: "delivered" }],
        changes: [],
        plan: [],
        todos: [],
        openTabs: [],
      },
    ];
    sessions = applyDataWittyFrame(
      sessions,
      { sid, seq: 1, kind: WITTY_KIND.SESSION_TURN_START, ts: "2026-12-23T01:40:00Z", payload: { modelId: "gpt:gpt-5", clientMessageId: "u1" } },
      "./image/iris_closeup.png",
    );
    sessions = applyDataWittyFrame(
      sessions,
      { sid, seq: 2, kind: WITTY_KIND.MODEL_TEXT_DELTA, ts: "2026-12-23T01:40:01Z", payload: { Text: "partial essay" } },
      "./image/iris_closeup.png",
    );
    sessions = applyDataWittyFrame(
      sessions,
      { sid, seq: 3, kind: WITTY_KIND.SESSION_TURN_DONE, ts: "2026-12-23T01:40:02Z", payload: { turnSeq: 1, incompleteReason: "max_output" } },
      "./image/iris_closeup.png",
    );
    assert.equal(sessions[0].messages[1].incompleteReason, "max_output");

    const hydrated = mapGoSessionDetail(
      {
        catalog: { id: sid, title: "Trunc", modelId: "gpt:gpt-5", turnCount: 1, runState: "done", updatedAt: 1 },
        window: {
          turns: [
            {
              turnSeq: 1,
              modelId: "gpt:gpt-5",
              status: "completed",
              incompleteReason: "max_output",
              userBlocks: [{ kind: "text", text: "write essay" }],
              assistantBlocks: [{ kind: "text", text: "partial essay" }],
              createdAt: 1,
            },
          ],
          hasMore: false,
          oldestTurnSeq: 1,
        },
        usage: { totalInput: 10, totalOutput: 20, totalCached: 0, totalCacheWrite: 0 },
      },
      new Map(),
      "./image/iris_closeup.png",
    );
    assert.equal(hydrated.messages[1].incompleteReason, "max_output");
  });

  it("returns unsent steers on Stop ahead of existing draft, strips blob URLs, keeps started steers, and isolates cross-session switches", () => {
    const sidA = "sess-stop-a";
    const sidB = "sess-stop-b";
    clearSessionDraftEntry(sidA);
    clearSessionDraftEntry(sidB);

    const existingChip = {
      id: "chip-existing",
      kind: "quote",
      filePath: "a.go",
      fileName: "a.go",
      lang: "go",
      startLine: 1,
      endLine: 3,
      snippet: "existing",
    };
    const steerChip = {
      id: "chip-steer",
      kind: "ask",
      filePath: "b.go",
      fileName: "b.go",
      lang: "go",
      startLine: 10,
      endLine: 12,
      snippet: "steer snippet",
    };
    setSessionDraftEntry(sidA, {
      draft: "existing draft",
      attachments: [{ name: "draft.txt", sizeLabel: "1 KB", textContent: "keep" }],
      contextChips: [existingChip],
    });
    setSessionDraftEntry(sidB, {
      draft: "session B untouched",
      attachments: [],
      contextChips: [],
    });

    const msgs = [
      { id: "u1", role: "user", authorName: "You", timestamp: "01:00", content: "turn 1", deliveryState: "delivered" },
      { id: "u-started", role: "user", authorName: "You", timestamp: "01:01", content: "already started steer", deliveryState: "delivered" },
      {
        id: "u-s1",
        role: "user",
        authorName: "You",
        timestamp: "01:02",
        content: "first unsent steer",
        deliveryState: "sending",
        steeringPending: true,
        attachments: [
          {
            name: "shot.png",
            sizeLabel: "20 KB",
            mimeType: "image/png",
            previewUrl: "blob:http://localhost/revoked-uuid",
            dataUrl: "data:image/png;base64,AAAA",
          },
        ],
        contextChips: [steerChip],
      },
      {
        id: "u-s2",
        role: "user",
        authorName: "You",
        timestamp: "01:03",
        content: "ship release cleanly",
        goalMode: true,
        goalState: "active",
        deliveryState: "sending",
        steeringPending: true,
      },
    ];

    // Backend reports only u-s1 and u-s2 were unsent; u-started already started so it stays in transcript!
    const { nextMessages, returned } = applyCancelUnsentSteers(msgs, ["u-s1", "u-s2"]);
    assert.deepEqual(
      nextMessages.map((m) => m.id),
      ["u1", "u-started"],
      "started steer must remain in conversation while unsent steers are removed",
    );
    assert.deepEqual(
      returned.map((m) => m.id),
      ["u-s1", "u-s2"],
    );

    // Even if user already switched to sidB before Cancel resolved, returning steers writes strictly to sidA's cache.
    const mergedA = returnSteersToSessionDraftCache(sidA, returned);
    assert.equal(mergedA.draft, "first unsent steer\n\n/goal ship release cleanly\n\nexisting draft");
    assert.equal(mergedA.attachments.length, 2);
    assert.equal(mergedA.attachments[0].name, "shot.png");
    assert.equal(mergedA.attachments[0].previewUrl, undefined, "revoked blob: previewUrl must be stripped");
    assert.equal(mergedA.attachments[0].dataUrl, "data:image/png;base64,AAAA");
    assert.equal(mergedA.attachments[1].name, "draft.txt");
    assert.deepEqual(
      mergedA.contextChips.map((c) => c.id),
      ["chip-steer", "chip-existing"],
    );

    // Session B's composer draft must be 100% untouched.
    assert.equal(getSessionDraftEntry(sidB).draft, "session B untouched");

    // Empty unsent list leaves existing draft and messages untouched.
    const noOp = mergeReturnedSteersIntoDraft([], getSessionDraftEntry(sidB));
    assert.equal(noOp.draft, "session B untouched");

    clearSessionDraftEntry(sidA);
    clearSessionDraftEntry(sidB);
  });

  it("maps P4.1 personaMd and globalAgentsMdCleared round-trip between DesktopPrefsDTO and RuntimePreferences", () => {
    const mapped = mergeDesktopPrefsFromGo(DEFAULT_RUNTIME_PREFS, {
      answerLanguage: "zh-CN",
      thinkingLanguage: "auto",
      personaMd: "You are Iris.",
      globalAgentsMd: "",
      globalAgentsMdCleared: true,
      projectAgentsMd: { "p1a2-b3c4": "project rule" },
      aafEnabled: true,
      aafMode: "auto",
      aafPath: "",
      defaultAgentName: "Iris",
      defaultAgentAvatar: "",
      defaultModel: "",
      defaultEffort: "medium",
      defaultPermission: "auto",
      startupBehavior: "blank-new",
      followUpMode: "queue",
      maxImageSide: 2048,
      maxAttachmentMB: 20,
      compactAuto: true,
      compactAt: 85,
      maskAuto: true,
      maskKeep: 1,
      useLongContextThreshold: false,
      maxStepsEnabled: false,
      maxSteps: 80,
      maxOpenSessions: 8,
      reconnectIntervalSec: 5,
      reconnectLimit: 3,
      soundEnabled: true,
      soundQuestion: "",
      soundComplete: "",
      soundError: "",
      fusionMain: { model: "", effort: "high" },
      fusionWorkers: [],
      fusionLights: [],
      fusionGroups: [],
      fusionRoleBindings: [],
      fusionPreference: 65,
      fusionMaxSeconds: 600,
      fusionMaxSecondsAdaptive: true,
      fusionMinSteps: 4,
      fusionMinStepsAdaptive: true,
      fusionMaxSteps: 40,
      fusionMaxStepsAdaptive: true,
      storageMaxGiB: 8,
      storageAlertAt: 80,
      storageFullPolicy: "stop",
      storageShares: { history: 60, dump: 15, cache: 15, index: 10 },
      cleanTempCache: true,
      cleanRebuildableIndex: true,
      hiddenModels: [],
      shortcuts: [],
    });
    assert.equal(mapped.personaMd, "You are Iris.");
    assert.equal(mapped.globalAgentsMd, "");
    assert.equal(mapped.globalAgentsMdCleared, true);

    const back = toDesktopPrefsDTO(mapped, true);
    assert.equal(back.personaMd, "You are Iris.");
    assert.equal(back.globalAgentsMd, "");
    assert.equal(back.globalAgentsMdCleared, true);
  });

  it("applies the same PDF byte checks to literal, octal and hex strings before hashing", async () => {
    const { deflateSync } = await import("node:zlib");
    const pdf = (body, compressed = false) => {
      const raw = Buffer.from(body, "latin1");
      const data = compressed ? deflateSync(raw) : raw;
      const filter = compressed ? "/Filter /FlateDecode " : "";
      return new File([
        "%PDF-1.4\n1 0 obj\n<< " + filter + "/Length " + data.length + " >>\nstream\n",
        data, "\nendstream\nendobj\n%%EOF",
      ], "sample.pdf", { type: "application/pdf" });
    };
    for (const compressed of [false, true]) {
      const parse = (s) => prepareComposerAttachments([pdf(s, compressed)], "en-US", 0, 2048, 20);
      for (const bad of ["(A\\000B)", "(A\x00B)", "<410042>", "(A\\377B)", "(A\xffB)", "<41ff42>",
                         "(\\b)", "(\\f)", "(\\177)", "<FEFF0000>", "(\\376\\377\\000)"]) {
        const { accepted } = await parse("(before) Tj " + bad + " Tj (after) Tj");
        assert.equal(accepted.length, 1, bad);
        assert.equal(accepted[0].partial, true, bad);
        assert.equal(accepted[0].textContent, "before after", bad);
        const array = await parse("[(left) " + bad + " 10 (right)] TJ");
        assert.equal(array.accepted[0].partial, true, bad);
        assert.equal(array.accepted[0].textContent, "leftright", bad);
      }
      for (const empty of ["(\\000) Tj", "(\x00) Tj", "<00> Tj", "[(\\377)] TJ"]) {
        const result = await parse(empty);
        assert.equal(result.accepted.length, 0, empty);
        assert.equal(result.rejected.length, 1, empty);
      }
      for (const [literal, hex, expected] of [
        ["(a\\tb\\nc\\rd)", "<6109620a630d64>", "a\tb\nc\rd"],
        ["(\\376\\377\\116\\055\\145\\207)", "<FEFF4E2D6587>", "中文"],
        ["(\\377\\376\\055\\116\\207\\145)", "<FFFE2D4E8765>", "中文"],
      ]) {
        const a = (await parse(literal + " Tj")).accepted[0];
        const b = (await parse(hex + " Tj")).accepted[0];
        assert.equal(a.textContent, expected);
        assert.equal(a.sha256, b.sha256);
        assert.ok(!a.partial && !b.partial);
      }
    }
  });

  it("decodes GB18030 preview cleanly, distinguishes 8.4MB logs differing by 1 middle byte, handles UTF-16/emoji/scanned PDF, and formats ACP byte oversize copy (C1/C3/E3)", async () => {
    // C3: GB18030 sample "中文报告\npanic: tail_err" must preview cleanly without replacement characters.
    const gbBytes = new Uint8Array([0xd6, 0xd0, 0xce, 0xc4, 0xb1, 0xa8, 0xb8, 0xe6, 0x0a, 0x70, 0x61, 0x6e, 0x69, 0x63]);
    const gbPreview = decodeTextBytesForPreview(gbBytes);
    assert.equal(gbPreview.text.includes("中文报告"), true, `expected GB18030 Chinese preview, got: ${gbPreview.text}`);
    assert.equal(gbPreview.text.includes("\uFFFD"), false, "GB18030 preview must not contain mojibake replacement chars");

    const gbFile = new File([gbBytes], "report.log", { type: "text/plain" });
    const gbRes = await prepareComposerAttachments([gbFile], "zh-CN", 0, 2048, 20);
    assert.equal(gbRes.accepted.length, 1);
    assert.equal(gbRes.accepted[0].textContent?.includes("中文报告"), true);
    assert.equal(gbRes.accepted[0].sha256?.length, 64);

    // UTF-16LE + non-BMP emoji log preview.
    const u16Bytes = new Uint8Array([0xff, 0xfe, 0x48, 0x00, 0x69, 0x00]);
    const u16Res = await prepareComposerAttachments([new File([u16Bytes], "u16.txt")], "en-US", 0, 2048, 20);
    assert.equal(u16Res.accepted.length, 1);
    assert.equal(u16Res.accepted[0].textContent, "Hi");

    const emojiLog = new File(["🚀".repeat(100) + "\ntail_ok"], "emoji.log", { type: "text/plain" });
    const emojiRes = await prepareComposerAttachments([emojiLog], "en-US", 0, 2048, 20);
    assert.equal(emojiRes.accepted.length, 1);
    assert.equal(emojiRes.accepted[0].textContent?.endsWith("tail_ok"), true);

    // C1: Two 8,388,609-byte logs identical at head and tail, differing by 1 middle byte, must get distinct SHA-256 and full rawBase64.
    const size = 8_388_609;
    const logA = new Uint8Array(size);
    const logB = new Uint8Array(size);
    logA.fill(0x61); // 'a'
    logB.fill(0x61);
    logB[Math.floor(size / 2)] = 0x62; // 'b' in the middle
    const resAB = await prepareComposerAttachments(
      [new File([logA], "a.log"), new File([logB], "b.log")],
      "en-US",
      0,
      2048,
      20,
    );
    assert.equal(resAB.accepted.length, 2);
    assert.notEqual(resAB.accepted[0].sha256, resAB.accepted[1].sha256, "two 8.4MB logs differing in middle must have distinct SHA-256");
    assert.notEqual(resAB.accepted[0].rawBase64, resAB.accepted[1].rawBase64, "frontend must not slice away middle bytes before sending to backend");

    // Scanned PDF (no extractable Tj/TJ text) must be rejected with clear screenshot hint.
    const scannedPdf = new File([new TextEncoder().encode("%PDF-1.4\n%%EOF\n")], "scan.pdf", { type: "application/pdf" });
    const pdfRes = await prepareComposerAttachments([scannedPdf], "zh-CN", 0, 2048, 20);
    assert.equal(pdfRes.accepted.length, 0);
    assert.equal(pdfRes.rejected.length, 1);
    assert.equal(pdfRes.rejected[0].reason.includes("截图"), true);

    // E3: ACP byte-ceiling oversize copy formats exact byte counts in both EN and ZH.
    assert.equal(
      t("en-US", "chat.oversize.body_bytes", { estimated: "165,000", limit: "163,840" }).includes("165,000"),
      true,
    );
    assert.equal(
      t("zh-CN", "chat.oversize.body_bytes", { estimated: "165,000", limit: "163,840" }).includes("163,840"),
      true,
    );

    // R5: Two 21-page PDFs (20 pages x 60 lines x 100 ASCII chars + page 21 LAST_PAGE_A vs LAST_PAGE_B) must NOT stop at 120k chars.
    const buildTestPdf = (pageCount, lastPageMarker) => {
      const chunks = ["%PDF-1.4\n"];
      const line100 = "X".repeat(100);
      const body60 = Array.from({ length: 60 }, () => `(${line100}) Tj`).join("\n");
      for (let p = 1; p <= pageCount; p++) {
        const content = p === pageCount ? `(${lastPageMarker}) Tj` : body60;
        chunks.push(`${p} 0 obj\n<< /Length ${content.length} >>\nstream\n${content}\nendstream\nendobj\n`);
      }
      chunks.push("%%EOF\n");
      return new TextEncoder().encode(chunks.join(""));
    };
    const pdf21A = new File([buildTestPdf(21, "LAST_PAGE_A")], "report_a.pdf", { type: "application/pdf" });
    const pdf21B = new File([buildTestPdf(21, "LAST_PAGE_B")], "report_b.pdf", { type: "application/pdf" });
    const pdf21Res = await prepareComposerAttachments([pdf21A, pdf21B], "en-US", 0, 2048, 20);
    assert.equal(pdf21Res.accepted.length, 2);
    assert.equal(pdf21Res.accepted[0].partial, undefined);
    assert.equal(pdf21Res.accepted[1].partial, undefined);
    assert.equal(pdf21Res.accepted[0].textContent?.includes("LAST_PAGE_A"), true, "21-page PDF A must retain trailing page");
    assert.equal(pdf21Res.accepted[1].textContent?.includes("LAST_PAGE_B"), true, "21-page PDF B must retain trailing page");
    assert.notEqual(pdf21Res.accepted[0].sha256, pdf21Res.accepted[1].sha256, "21-page PDFs differing on page 21 must have distinct SHA-256");

    // R5 control: 3-page PDFs remain distinguishable, and >160-stream PDF reports partial extraction with localized scope.
    const pdf3A = new File([buildTestPdf(3, "P3_A")], "p3a.pdf", { type: "application/pdf" });
    const pdf3B = new File([buildTestPdf(3, "P3_B")], "p3b.pdf", { type: "application/pdf" });
    const pdf3Res = await prepareComposerAttachments([pdf3A, pdf3B], "en-US", 0, 2048, 20);
    assert.equal(pdf3Res.accepted.length, 2);
    assert.notEqual(pdf3Res.accepted[0].sha256, pdf3Res.accepted[1].sha256);

    const pdf170 = new File([buildTestPdf(170, "PAGE_170_OMITTED")], "huge170.pdf", { type: "application/pdf" });
    const pdf170Res = await prepareComposerAttachments([pdf170], "zh-CN", 0, 2048, 20);
    assert.equal(pdf170Res.accepted.length, 1);
    assert.equal(pdf170Res.accepted[0].partial, true, ">160-stream PDF must be marked partial");
    assert.equal(pdf170Res.accepted[0].partialReason?.includes("160/170"), true);
    assert.equal(pdf170Res.accepted[0].sizeLabel.includes("部分提取"), true);

    // S6: Shift-JIS Japanese & XML-declared Big5 bytes (matching core/tool/tool_test.go) must decode identically to backend DetectAndDecode.
    // Shift_JIS bytes for "これは日本語のShift_JISテストファイルです。かなと漢字を含みます。"
    const sjisBytes = new Uint8Array([
      0x82, 0xb1, 0x82, 0xea, 0x82, 0xcd, 0x93, 0xfa, 0x96, 0x7b, 0x8c, 0xea, 0x82, 0xcc,
      0x53, 0x68, 0x69, 0x66, 0x74, 0x5f, 0x4a, 0x49, 0x53,
      0x83, 0x65, 0x83, 0x58, 0x83, 0x67, 0x83, 0x74, 0x83, 0x40, 0x83, 0x43, 0x83, 0x8b,
      0x82, 0xc5, 0x82, 0xb7, 0x81, 0x42, 0x82, 0xa9, 0x82, 0xc8, 0x82, 0xc6, 0x8a, 0xbf,
      0x8e, 0x9a, 0x82, 0xf0, 0x8a, 0xdc, 0x82, 0xdd, 0x82, 0xdc, 0x82, 0xb7, 0x81, 0x42,
    ]);
    const sjisDec = decodeTextBytesForPreview(sjisBytes);
    assert.equal(sjisDec.encoding, "shift_jis");
    assert.equal(sjisDec.text, "これは日本語のShift_JISテストファイルです。かなと漢字を含みます。");

    // Big5 bytes for '<?xml version="1.0" encoding="big5"?>\n<root>繁體中文測試內容</root>\n'
    const big5Prefix = new TextEncoder().encode('<?xml version="1.0" encoding="big5"?>\n<root>');
    const big5Body = new Uint8Array([
      0xc1, 0x63, 0xc5, 0xe9, 0xa4, 0xa4, 0xa4, 0xe5, 0xb4, 0xfa, 0xb8, 0xd5, 0xa4, 0xba, 0xae, 0x65,
    ]);
    const big5Suffix = new TextEncoder().encode("</root>\n");
    const big5Bytes = new Uint8Array(big5Prefix.length + big5Body.length + big5Suffix.length);
    big5Bytes.set(big5Prefix, 0);
    big5Bytes.set(big5Body, big5Prefix.length);
    big5Bytes.set(big5Suffix, big5Prefix.length + big5Body.length);
    const big5Dec = decodeTextBytesForPreview(big5Bytes);
    assert.equal(big5Dec.encoding, "big5");
    assert.equal(big5Dec.text, '<?xml version="1.0" encoding="big5"?>\n<root>繁體中文測試內容</root>\n');

    // R3/R1 reducer: ERR_MESSAGE_TOO_LARGE / ERR_TURN_OVERSIZE with clientMessageId removes the rejected queued steer bubble & disables PendingRetry.
    const r3Sess = {
      id: "s-r3",
      title: "R3 Session",
      model: "api:m1",
      effort: "medium",
      permissionMode: "ask",
      runState: "working",
      updatedAgo: "now",
      contextPercent: 10,
      contextUsedTokens: 1000,
      contextWindowTokens: 128000,
      usage: { input: 0, output: 0, byModel: {} },
      messages: [
        { id: "u1", role: "user", authorName: "You", timestamp: "12:00", content: "hi" },
        { id: "u-steer-big", role: "user", authorName: "You", timestamp: "12:01", content: "too big", steeringPending: true, deliveryState: "sending" },
      ],
    };
    const r3After = applyDataWittyFrame(
      [r3Sess],
      {
        kind: WITTY_KIND.SYSTEM_ERROR,
        sid: "s-r3",
        seq: 99,
        ts: Date.now(),
        payload: { code: "ERR_TURN_OVERSIZE", message: "oversize after wait", clientMessageId: "u-steer-big" },
      },
      "./avatar.png",
    )[0];
    assert.equal(r3After.messages.some((m) => m.id === "u-steer-big"), false, "rejected queued steer bubble must be removed");
    const r3ErrCard = r3After.messages.find((m) => m.specialCard?.kind === "error");
    assert.equal(r3ErrCard?.specialCard?.pendingTurn, false);
    assert.equal(canRetryErrorCard(r3ErrCard.specialCard), false);
    assert.equal(canRetryErrorCard({ kind: "error", code: "ERR_TURN_OVERSIZE" }), false);
    assert.equal(canRetryErrorCard({ kind: "error", code: "ERR_COMPACT_FAILED", pendingTurn: false }), true);
    assert.equal(canRetryErrorCard({ kind: "error", code: "ERR_MESSAGE_TOO_LARGE", pendingTurn: true }), false);
    assert.equal(canRetryErrorCard({ kind: "error", code: "ERR_MESSAGE_TOO_LARGE", pendingTurn: true, pendingTurnId: "p" }), true);
    // Retry leaves the old turn untouched until turn_start. Even a late ACP rejection restores the full input.
    const pending = {
      ...r3Sess,
      runState: "error",
      speed: { tokensPerSecond: 0 },
      messages: [
        { ...r3Sess.messages[0], pendingTurnId: "p", attachments: [{ name: "a.txt" }], contextChips: [{ path: "refs" }] },
        { id: "err-1", role: "assistant", failed: true, specialCard: { kind: "error", pendingTurn: true, pendingTurnId: "p" } },
        r3Sess.messages[1],
      ],
    };
    const frame = (s, kind, payload) => applyDataWittyFrame(
      [s], { kind, sid: s.id, seq: 100, ts: Date.now(), payload }, "./avatar.png",
    )[0];
    const limit = { code: "ERR_TURN_OVERSIZE", message: "current branch too large", pendingRetry: true, pendingTurnId: "p" };
    for (const afterStart of [false, true]) {
      let view = pending;
      if (afterStart) {
        view = frame(view, WITTY_KIND.SESSION_TURN_START, { retry: true, pendingTurnId: "p", stripAttachments: true, retryText: "hi" });
        assert.deepEqual(view.messages.map((m) => m.id), ["u1", "u-steer-big"]);
        assert.equal(view.messages[0].attachments, undefined);
        view = frame(view, WITTY_KIND.MODEL_STARTED, {});
      }
      view = frame(view, WITTY_KIND.SYSTEM_ERROR, limit);
      assert.equal(view.messages.length, 3);
      assert.deepEqual(view.messages[0], pending.messages[0]);
      assert.equal(view.messages[1].specialCard.pendingTurn, true);
      assert.equal(canRetryErrorCard(view.messages[1].specialCard), true);
      assert.equal(view.messages[1].specialCard.hasAttachments, true);
      assert.equal(view.messages[2].steeringPending, true);
      view = frame(view, WITTY_KIND.SESSION_TURN_START, { retry: true, pendingTurnId: "p" });
      assert.deepEqual(view.messages[0].attachments, pending.messages[0].attachments);
      assert.equal(view.messages[0].deliveryState, "sending");
      frame(view, WITTY_KIND.SESSION_TURN_DONE, {});
    const hydrated = {
      ...pending,
      messages: [
        { id: "label", role: "user", pendingTurnId: "p", content: "[Attached file: keep.txt]" },
        { id: "retry", role: "assistant", specialCard: {
          kind: "error", pendingTurn: true, pendingTurnId: "p", hasAttachments: true, canRetryText: false,
        } },
      ],
    };
    const reloaded = frame(hydrated, WITTY_KIND.SESSION_TURN_START, { retry: true, pendingTurnId: "p" });
    const retained = frame(reloaded, WITTY_KIND.SYSTEM_ERROR, limit).messages[1].specialCard;
    assert.equal(retained.hasAttachments, true);
    assert.equal(retained.canRetryText, false);
    assert.equal(canRetryErrorCard(retained), true);
    }

    // P1-6: Compressed /FlateDecode (zlib level 6 with 0x78 0x9C header) 2-page PDFs differing only on page 2 must preserve trailing page & distinct SHA-256;
    // corrupt or unsupported compressed streams must report partial=true (never falsely complete).
    const { deflateSync } = await import("node:zlib");
    const buildCompressedTwoPagePdf = (page2PayloadBytes, filterDecl = "/Filter /FlateDecode ") => {
      const enc = new TextEncoder();
      const p1 = enc.encode(
        "%PDF-1.4\n1 0 obj\n<< /Length 16 >>\nstream\n(first page) Tj\nendstream\nendobj\n" +
          `2 0 obj\n<< ${filterDecl}/Length ${page2PayloadBytes.length} >>\nstream\n`,
      );
      const p3 = enc.encode("\nendstream\nendobj\n%%EOF\n");
      const merged = new Uint8Array(p1.length + page2PayloadBytes.length + p3.length);
      merged.set(p1, 0);
      merged.set(page2PayloadBytes, p1.length);
      merged.set(p3, p1.length + page2PayloadBytes.length);
      return merged;
    };
    const flateA = new Uint8Array(deflateSync(Buffer.from("(LAST_PAGE_A) Tj"), { level: 6 }));
    const flateB = new Uint8Array(deflateSync(Buffer.from("(LAST_PAGE_B) Tj"), { level: 6 }));
    assert.equal(flateA[0], 0x78);
    assert.equal(flateA[1], 0x9c, "zlib level-6 header must contain 0x9C byte");
    const compRes = await prepareComposerAttachments(
      [
        new File([buildCompressedTwoPagePdf(flateA)], "comp_a.pdf", { type: "application/pdf" }),
        new File([buildCompressedTwoPagePdf(flateB)], "comp_b.pdf", { type: "application/pdf" }),
      ],
      "en-US",
      0,
      2048,
      20,
    );
    assert.equal(compRes.accepted.length, 2);
    assert.equal(compRes.accepted[0].partial, undefined);
    assert.equal(compRes.accepted[1].partial, undefined);
    assert.equal(compRes.accepted[0].textContent?.includes("first page"), true);
    assert.equal(compRes.accepted[0].textContent?.includes("LAST_PAGE_A"), true, "P1-6 compressed PDF A lost page 2 LAST_PAGE_A");
    assert.equal(compRes.accepted[1].textContent?.includes("LAST_PAGE_B"), true, "P1-6 compressed PDF B lost page 2 LAST_PAGE_B");
    assert.notEqual(compRes.accepted[0].sha256, compRes.accepted[1].sha256, "P1-6 compressed PDFs differing on page 2 must have distinct SHA-256");

    // A PDF hex string is text too, both in Tj and in a mixed TJ array.
    for (const compressed of [false, true]) {
      const pdf = (op, name) => {
        const bytes = Buffer.from("BT " + op + " ET");
        const doc = buildCompressedTwoPagePdf(
          compressed ? deflateSync(bytes) : bytes,
          compressed ? "/Filter /FlateDecode " : "",
        );
        return new File([doc], name, { type: "application/pdf" });
      };
      const result = await prepareComposerAttachments([
        pdf("<4C4153545F50 4147455F41> Tj", "hex-a.pdf"),
        pdf("<4C4153545F504147455F42> Tj", "hex-b.pdf"),
        pdf("[(LAST_) 20 <50414745> (_C)] TJ", "mixed.pdf"),
        pdf("<FEFF4E2D6587> Tj", "unicode.pdf"),
        pdf("<0041FF> Tj", "unknown-encoding.pdf"),
      ], "en-US", 0, 2048, 20);
      assert.equal(result.accepted.length, 5);
      const [a, b, mixed, unicode, unknown] = result.accepted;
      assert.match(a.textContent, /LAST_PAGE_A/);
      assert.match(b.textContent, /LAST_PAGE_B/);
      assert.notEqual(a.sha256, b.sha256);
      assert.match(mixed.textContent, /LAST_PAGE_C/);
      assert.match(unicode.textContent, /中文/);
      assert.equal(unknown.partial, true);
      assert.ok(unknown.partialReason);

      const variants = await prepareComposerAttachments([
        pdf("(Hello (world)) Tj", "balanced-a.pdf"),
        pdf("(Hello (there)) Tj", "balanced-b.pdf"),
        pdf("(Hello \\(world\\)) Tj", "escaped.pdf"),
        pdf("(Hello \\050world\\051) Tj", "octal.pdf"),
        pdf("[(a]b)] TJ", "bracket.pdf"),
        pdf("[(a] TJ b) 10 <21>] TJ", "embedded.pdf"),
        pdf("(ok) Tj (unclosed Tj", "broken.pdf"),
        pdf("[(first) /Unexpected (last)] TJ", "bad-array.pdf"),
      ], "en-US", 0, 2048, 20);
      assert.equal(variants.accepted.length, 8);
      const [left, right, escaped, octal, bracket, embedded, broken, badArray] = variants.accepted;
      assert.match(left.textContent, /Hello \(world\)/);
      assert.match(right.textContent, /Hello \(there\)/);
      assert.notEqual(left.sha256, right.sha256);
      assert.equal(escaped.textContent, left.textContent);
      assert.equal(octal.textContent, left.textContent);
      assert.match(bracket.textContent, /a\]b/);
      assert.match(embedded.textContent, /a\] TJ b!/);
      for (const f of variants.accepted.slice(0, 6)) assert.ok(!f.partial);
      assert.match(broken.textContent, /ok/);
      assert.ok(broken.partial && broken.partialReason);
      assert.ok(badArray.partial && badArray.partialReason);
      assert.match(broken.partialReason, /text may be missing/);
      assert.doesNotMatch(badArray.partialReason, /limit reached/);
    }
    const truncatedStream = new File([
      "%PDF-1.4\nstream\n(ok) Tj\nendstream\nstream\n(lost) Tj",
    ], "incomplete.pdf", { type: "application/pdf" });
    const damaged = await prepareComposerAttachments([truncatedStream], "zh-CN", 0, 2048, 20);
    assert.match(damaged.accepted[0].partialReason, /可能缺少文字/);
    assert.match(damaged.accepted[0].partialReason, /1\/2/);

    // Corrupt /FlateDecode stream on page 2 (while page 1 is plaintext) must report partial=true.
    const corruptFlate = new Uint8Array([0x78, 0x9c, 0xff, 0xff, 0x00, 0xde, 0xad, 0xbe, 0xef]);
    const corruptRes = await prepareComposerAttachments(
      [new File([buildCompressedTwoPagePdf(corruptFlate)], "corrupt.pdf", { type: "application/pdf" })],
      "en-US",
      0,
      2048,
      20,
    );
    assert.equal(corruptRes.accepted.length, 1);
    assert.equal(corruptRes.accepted[0].partial, true, "P1-6 corrupt compressed stream must be marked partial");

    // Unsupported /LZWDecode filter on page 2 must report partial=true.
    const lzwRes = await prepareComposerAttachments(
      [new File([buildCompressedTwoPagePdf(new Uint8Array([0x80, 0x01, 0x02]), "/Filter /LZWDecode ")], "lzw.pdf", { type: "application/pdf" })],
      "en-US",
      0,
      2048,
      20,
    );
    assert.equal(lzwRes.accepted.length, 1);
    assert.equal(lzwRes.accepted[0].partial, true, "P1-6 unsupported /LZWDecode stream must be marked partial");
  });
});

describe("Pending turn identity", () => {
  it("restores unsent input once, never replaces text, attachments or references in another draft", () => {
    const empty = { draft: "", attachments: [], contextChips: [] };
    const sid = "recover";
    for (const other of [null, {draft:"C"}, {attachments:[{name:"C.txt"}]}, {contextChips:[{id:"C"}]}]) {
      const store = createRejectedDrafts();
      const current = { ...empty, ...other };
      const msg = { id:"b", content:"B", attachments:[{name:"B.txt"}], contextChips:[{id:"B"}] };
      setSessionDraftEntry(sid, current);
      store.reject(sid, msg);
      store.reject(sid, { ...msg });
      assert.equal(store.list(sid).length, other ? 1 : 0);
      if (other) {
        assert.equal(store.recover("elsewhere", msg.id), false);
        assert.equal(store.recover(sid, msg.id), false);
        assert.deepEqual(getSessionDraftEntry(sid), current);
        clearSessionDraftEntry(sid);
        assert.equal(store.recover(sid, msg.id), true);
      }
      assert.deepEqual(getSessionDraftEntry(sid), {draft:"B",attachments:msg.attachments,contextChips:msg.contextChips});
      assert.equal(store.recover(sid, msg.id), false);
      clearSessionDraftEntry(sid);
      store.reject(sid, { ...msg });
      assert.deepEqual(getSessionDraftEntry(sid), empty);
      store.reject("other", { ...msg });
      assert.equal(getSessionDraftEntry("other").draft, "B");
      clearSessionDraftEntry("other");
    }
  });

  it("routes a retry to A even when B is the last bubble, and strips hydrated labels and chips", () => {
    const sid = "ab";
    const a = { id:"A", role:"user", content:"[Attached file: a.txt] TEXT", contextChips:[{id:"a"}], pendingTurnId:"id-A" };
    const b = { id:"B", role:"user", content:"unsent", deliveryState:"failed" };
    const error = { kind:"error", pendingTurn:true, pendingTurnId:"id-A" };
    const rejected = { kind:"error", code:"ERR_SEND_FAILED" };
    assert.equal(canRetryErrorCard(rejected),false);
    const base = {id:sid, speed:{tokensPerSecond:0}, messages:[a, {id:"cardA",role:"assistant",specialCard:error}, b,
      {id:"cardB",role:"assistant",specialCard:rejected}]};
    let seq = 0;
    const frame = (s,kind,payload) => applyDataWittyFrame([s],{sid,kind,payload,ts:Date.now(),seq:++seq},"")[0];
    const start = {retry:true, stripAttachments:true, retryText:"TEXT"};
    assert.deepEqual(frame(base,WITTY_KIND.SESSION_TURN_START,{...start,pendingTurnId:"wrong"}).messages,base.messages);
    let s = frame(base,WITTY_KIND.SESSION_TURN_START,{...start,pendingTurnId:"id-A"});
    s = frame(s,WITTY_KIND.MODEL_STARTED,{});
    s = frame(s,WITTY_KIND.SESSION_TURN_DONE,{});
    assert.equal(s.messages[0].content, "TEXT");
    assert.equal(s.messages[0].contextChips, undefined);
    assert.equal(s.messages[0].deliveryState,"delivered");
    assert.deepEqual(s.messages.find(m=>m.id==="B"),b);
    assert.ok(!s.messages.find(m=>m.id==="cardA"));
    assert.ok(s.messages.find(m=>m.id==="cardB"));
  });
});

describe("PDF text-showing operators", () => {
  it("extracts quote-only, mixed and last-stream text and excludes numeric spacing operands", async () => {
    const { deflateSync } = await import("node:zlib");
    const pdf = (texts, compressed) => {
      const blocks = ["%PDF-1.4\n"];
      for (const [index,content] of texts.entries()) {
        const input = Buffer.from("BT " + content + " ET", "latin1");
        const data = compressed ? deflateSync(input) : input;
        blocks.push((index+1) + " 0 obj\n<< " + (compressed ? "/Filter /FlateDecode " : "") +
          "/Length " + data.length + " >>\nstream\n", data, "\nendstream\nendobj\n");
      }
      return new File([...blocks, "%%EOF"], "quotes.pdf", {type:"application/pdf"});
    };
    for (const compressed of [false,true]) {
      const parse = async (...texts) => {
        const result = await prepareComposerAttachments([pdf(texts, compressed)], "en-US", 0, 2048, 20);
        assert.equal(result.accepted.length,1,JSON.stringify(result.rejected));
        return result.accepted[0];
      };
      for (const op of [`(TAIL_A) '`, `-1.5 +.3 (TAIL_A) "`]) {
        const a = await parse("(FIRST) Tj", op);
        const b = await parse("(FIRST) Tj", op.replace("A)", "B)"));
        assert.equal(a.textContent, "FIRST\nTAIL_A");
        assert.notEqual(a.sha256,b.sha256);
        assert.ok(!a.partial && !b.partial);
        assert.equal((await parse(op)).textContent,"TAIL_A");
      }
      const mixed = await parse(`(a ' ") Tj % (ignored) '\n[(b)] TJ (c)' 0 0 <64>"`);
      assert.equal(mixed.textContent,`a ' " b c d`);
      assert.ok(!mixed.partial);
      for (const bad of [`0 (oops) "`,`(\\000) '`,`0 0 <ff> "`]) {
        const p = await parse("(first) Tj "+bad+" (last) Tj");
        assert.equal(p.partial,true);
        assert.equal(p.textContent,"first last");
      }
    }
  });
});

describe("P4.2 budget, progress and local log events", () => {
  const base = (id) => ({
    id, model: "gpt:gpt-5.4", runState: "working", contextWindowTokens:272000,
    physicalWindow:1050000, windowCap:272000, contextUsedTokens:90000,
    usage:{input:0,output:0,cacheRead:0,cacheWrite:null,byModel:{}},
    messages:[], speed:{tokensPerSecond:0}
  });
  const frame=(session,kind,payload,seq=1)=>applyDataWittyFrame([session],{sid:session.id,kind,ts:Date.now(),seq,payload},"")[0];
  it("counts already cached tokens once and keeps the selected effective window",()=>{
    const s =frame(base("win-42"),WITTY_KIND.MODEL_USAGE,{Usage:{InputTokens:15000,CachedTokens:12000,OutputTokens:1000,ContextWindow:1050000}});
    assert.equal(s.contextWindowTokens,272000);
    assert.equal(s.contextUsedTokens,16000);
    assert.equal(s.usage.input,3000);
    assert.equal(s.usage.cacheRead,12000);
    const opened=mapGoSessionDetail({
      catalog:{id:s.id, modelId:s.model, runState:"done"},window:{turns:[{turnSeq:1,usage:{InputTokens:15000,CachedTokens:12000,OutputTokens:1000,ContextWindow:1050000}}]},usage:{totalInput:15000,totalCached:12000,totalOutput:1000},physicalWindow:1050000,effectiveWindow:272000
    },new Map(),"",s);
    assert.equal(opened.contextWindowTokens,272000);
    assert.equal(opened.contextUsedTokens,16000);
    assert.equal(opened.usage.input,3000);
  });
  it("ignores stale progress and settles only the current job",()=>{
    const P=WITTY_KIND.CAPSULE_COMPACT_PROGRESS;
    let s=frame(base("cp-42"),WITTY_KIND.CAPSULE_COMPACT_START,{},1);
    s=frame(s,P,{jobId:"x",completed:40,estimatedTotal:60,phase:"saved"},3);
    s=frame(s,P,{jobId:"x",completed:39,phase:"running"},2);
    s=frame(s,P,{jobId:"other",completed:99,phase:"running"},4);
    assert.equal(s.compactProgress.completed,40);
    s=frame(s,P,{jobId:"x",completed:40,phase:"paused",resumable:true},5);
    assert.equal(s.runState,"idle");
    s=frame(s,WITTY_KIND.CAPSULE_COMPACT_DONE,{tokensAfter:1234},6);
    assert.equal(s.compactProgress,undefined);
    assert.equal(s.contextUsedTokens,1234);
  });
  it("appends only new local stream chunks to one tool and preserves its index",()=>{
    let s=frame(base("rt-42"),WITTY_KIND.MODEL_STARTED,{});
    for(const [n,str] of [[1,"one"],[2,"two"],[2,"two"],[3,"end"]]){
      s=frame(s,WITTY_KIND.MODEL_TOOL_PROGRESS,{Index:"T1.1",Chunk:n,CallID:"c1",Name:"git",Status:"running",Output:str},n+1);
    }
    const step=s.messages.at(-1).blocks.find(b=>b.kind==="activity").steps[0];
    assert.equal(step.output,"onetwoend");
    assert.equal(step.toolIndex,"T1.1");
  });
});

describe("P4.4 scoped execution", () => {
  it("keeps unsigned domain boundaries distinct from actual event registration",()=>{
    for(const k of [32767,32768,32999,33000,33999,64000,64999]) assert.ok(validEventNumber(k));
    for(const k of [-1,0,1.5,65000,65535,65536]) assert.ok(!validEventNumber(k));
    assert.equal(isRegisteredEvent(32999),false);
    assert.equal(isRegisteredEvent(33201),true);
  });
  const apply = (s, kind, seq, payload) =>
    applyDataWittyFrame([s], {sid: s.id, kind, seq, payload, ts: Date.now()}, "")[0];
  it("drops stale turn and epoch transitions, including after a later state", () => {
    const s = {id:"p44-session", model:"test", messages:[], activeTurnId:"B",
      execution:{phase:"model", step:1, seq:10, epoch:3}};
    const frame = (turnId,epoch)=>({agent:{turnId,epoch},step:2});
    assert.equal(apply(s,WITTY_KIND.HARNESS_RESOURCE_WAITING,11,frame("A",3)).execution.phase,"model");
    assert.equal(apply(s,WITTY_KIND.HARNESS_QUESTION,12,frame("B",2)).execution.phase,"model");
    const waiting=apply(s,WITTY_KIND.HARNESS_QUESTION,13,frame("B",3));
    assert.equal(waiting.execution.phase,"answer");
    assert.equal(apply(waiting,WITTY_KIND.HARNESS_RETRY,12,frame("B",3)).execution.phase,"answer");
  });
  it("separates Continue and review barriers from retry", () => {
    const card = {kind:"error",pendingTurn:true,pendingTurnId:"x"};
    assert.equal(canRetryErrorCard(card),true);
    assert.equal(canRetryErrorCard({...card,continueId:"opaque"}),false);
    assert.equal(canRetryErrorCard({...card,needsReview:true}),false);
  });
  it("preserves user limits through both preference mappers", () => {
    const lattice={limitMiB:131072,dynamic:true,freePercent:10,pressure:85};
    const prefs=mergeDesktopPrefsFromGo(DEFAULT_RUNTIME_PREFS,{lattice,reconnectLimit:0});
    assert.equal(prefs.reconnectLimit,0);
    assert.deepEqual(toDesktopPrefsDTO(prefs,true).lattice,lattice);
    assert.equal(WITTY_KIND.FILE_SYSTEM_FAILED,33201);
    assert.equal(WITTY_KIND.LATTICE_PRESSURE,32201);
  });
});
// Desktop stream counterexamples. The reference parser is intentionally independent.
// 桌面流式反例。全量参考解析器必须与增量状态机相互独立。
import { InlineStream } from "./inlineStream.ts";
import { parseInlineThinkSegments, projectSegments } from "./activityExtractor.ts";
import { MarkdownTail, segmentSize } from "./markdownTail.ts";
import { StreamDelivery, updateCRC } from "./streamDelivery.ts";
import { compactDeltas, restoreAssistant, observeDelivery } from "./streamRecovery.ts";
import { desktopApi, subscribeBackendEvents } from "./events.ts";

describe("Desktop incremental stream",()=>{
 it("P01/P02 matches full grammar at all split points and every partial prefix",()=>{
   const corpus=[
     "中文🙂A<thINK> x\r\ny </ThINk>文本<thought>二</thought>尾",
     "<think></think>!<thinking> \n </thinking><thought>still open",
     "A<think>  </think>B<thinking>ok</thinking>C<thought>t</thought>D",
     "``x`<think>literal</think>``<THINK>real</think>",
     "  ~~~~go\r\n<think>x</think>\n~~~\n~~~~   \r\n<thought>ok</thought>",
     "   ````js\n<think>code</think>\n```\n```` \r\n<think>x</think>",
     "```info`word```<think>ok</think>\n`<thinking>open",
     "x <think>abc<Thi</think> z <thi",
     "a | b\n--- | ---\n[x](https://a.b) | <thought>Z</thought>",
     "    ~~~\n<think>indent</think>\n~~~\r\n",
   ];
   for(const raw of corpus){
     const expected=parseInlineThinkSegments(raw);
     const scan=new InlineStream();
     for(let i=0;i<raw.length;i++){
       const result=scan.push(raw[i]);
       assert.deepEqual(result,parseInlineThinkSegments(raw.slice(0,i+1)),raw.slice(0,i+1));
       assert.deepEqual(projectSegments(result),splitInlineThinkTags(raw.slice(0,i+1)));
       const split=new InlineStream();split.push(raw.slice(0,i));assert.deepEqual(split.push(raw.slice(i)),expected);
     }
     assert.equal(scan.scanned,raw.length);assert.ok(scan.peakPending<=10);
   }
 });
 it("P03 preserves ordered native thinking, block snapshots, tool boundaries and StrictMode replay",()=>{
  const sid="stream-p3";
  let state=[{id:sid,model:"test",messages:[],turnCount:0}];
  let seq=0;
  const emit=(kind,payload)=>{
   const e={sid,kind,payload,ts:1,seq:++seq};
   const after=applyDataWittyFrame(state,e,"");
   assert.equal(after,applyDataWittyFrame(state,e,""));
   state=after;
   return after[0].messages.at(-1);
  };
  emit(1001,{});
  const original=emit(1004,{Text:"a"});
  emit(1004,{Text:"b"});emit(1005,{});
  assert.equal(original.blocks[0].steps[0].text,"a");
  emit(1002,{Text:"before<think>inside</think>after"});
  const before=emit(1002,{Text:"!"});
  const frozen=before.blocks[0];
  const next=emit(1002,{Text:"tail"});
  assert.equal(next.blocks[0],frozen);assert.equal(before.blocks.at(-1).content,"after!");
  emit(1003,{Text:"duplicate"});
  emit(1006,{CallID:"tool",Name:"git",Status:"running"});
  emit(1007,{CallID:"tool",Name:"git",Status:"done"});
  const last=emit(1002,{Text:"next"});
  assert.equal(last.blocks.at(-1).content,"next");
  assert.ok(!last.content.includes("duplicate"));
  assert.deepEqual(last.activitySteps.filter(x=>x.kind==="thinking").map(x=>x.text),["ab","inside"]);
  assert.equal(last.activitySteps.filter(x=>x.kind==="tool").length,1);
  emit(2005,{turnSeq:1});
 });
 it("P01 retracts an empty inline activity instead of duplicating the preceding prose",()=>{
    for(const raw of ["A<think>  </think>B","<thinking></thinking>正文","a<thought>one</thought>b<think>  </think>c"]){
      const sid="empty-"+raw;
      let state=[{id:sid,messages:[],model:"test"}],seq=0;
      for(const Text of raw)state=applyDataWittyFrame(state,{sid,seq:++seq,kind:1002,payload:{Text}},"");
      assert.equal(state[0].messages.at(-1).content,parseInlineThinkSegments(raw).filter(s=>s.kind==="text").map(s=>s.content).join("\n\n"));
    }
 });
 it("P04 scans 128/256/512 KiB once for fixed and random cuts including long unclosed spans",()=>{
   let seed=44;
   for(const size of [1,8,256,4096,0])for(const prefix of ["","<thinking>","```go\n"]){
     let previous=0;
     for(const kib of [128,256,512]){
       const raw=prefix+"x".repeat(kib*1024-prefix.length),p=new InlineStream();
       let segments;
       for(let i=0;i<raw.length;){
        seed=(Math.imul(seed,1664525)+1013904223)>>>0;
        const width=size||1+seed%5001;
        segments=p.push(raw.slice(i,i+width));i+=width;
       }
       assert.equal(p.scanned,raw.length);
       assert.ok(!previous||p.scanned/previous<=2.2);
       assert.equal(segments[0].content.length,raw.length-(prefix==="<thinking>"?10:0));
       previous=p.scanned;
     }
   }
 });
 it("R01 preserves every source unit, code, tables, lists and surrogate boundaries",()=>{
  for(const text of ["t".repeat(3999),"z".repeat(4000),"z".repeat(4001),"x".repeat(segmentSize-1)+"🙂"+"y".repeat(50000),"```go\n"+"a\n".repeat(10000),"x | y\n---|---\n"+"a | b\n".repeat(3500),"- item\n".repeat(4096)]){
    const cursor=new MarkdownTail();
    for(let i=1;i<text.length+4096;i+=4096){
      const v=text.slice(0,i);
      const runs=cursor.update(v,true);
      assert.equal(runs.map(x=>x.text).join(""),v);
      assert.ok(runs.slice(0,-1).every(x=>!(/[\uD800-\uDBFF]$/).test(x.text)));
    }
    assert.equal(cursor.update(text,false).map(x=>x.text).join(""),text);
    assert.equal(cursor.update("reset",true)[0].text,"reset");
  }
 });
});

describe("Desktop post-coalescing delivery",()=>{
 const raw="文🙂<>&".repeat(408),bytes=Buffer.from(raw),check=updateCRC(0,bytes);
 const id=(n,sid="a")=>({version:1,sid,streamId:"s-"+sid,turnSeq:7,turnId:"turn",epoch:4,deliveryNo:n});
 const frame=(n,sid="a")=>({sid,seq:n*4,kind:n===1?2004:n===2?1002:2005,payload:n===2?{Text:raw}:{},delivery:n===3?{...id(3,sid),end:{committed:true,textBytes:bytes.length,reasonBytes:0,textCRC:check,reasonCRC:0}}:id(n,sid)});
 const pieces=(sid="a")=>{
   const e=frame(2,sid),b=Buffer.from(JSON.stringify(e)),length=1351;
   const partCount=Math.ceil(b.length/length);
   return Array.from({length:partCount},(_,i)=>({group:"g",sid,delivery:e.delivery,partIndex:i,partCount,totalBytes:b.length,data:b.subarray(i*length,(i+1)*length).toString("base64")}));
 };
 const setup=()=>{
  const log=[],gaps=[],ends=[];
  return {log,gaps,ends,r:new StreamDelivery(e=>log.push(e),d=>gaps.push(d),(d,f)=>ends.push([d,f]))};
 };
 it("T02 compacts only identical adjacent data kinds, items and executions",()=>{
  const a=frame(2),b={...a,payload:{ItemID:"b",Text:"b"}},c={...b,kind:1004};
  const result=compactDeltas([a,a,b,c,frame(2,"z")]);
  assert.equal(result.length,4);assert.equal(result[0].payload.Text,raw+raw);assert.equal(result[1].payload.Text,"b");
 });
 it("T03 accepts reordered fragments once, even when Done and two listeners arrive first",()=>{
  const {r,log,gaps,ends}=setup();
  r.receive(frame(1));r.receive(frame(1));r.receive(frame(3));
  for(const p of pieces().reverse()){r.fragment(p);r.fragment(p)}
  r.receive(frame(2));r.receive(frame(3));
  assert.equal(check,0+updateCRC(updateCRC(0,bytes.slice(0,33)),bytes.slice(33)));
  assert.deepEqual(log.map(e=>e.seq),[4,8,12]);
  assert.equal(log[1].payload.Text,raw);assert.equal(gaps.length,0);assert.equal(ends.length,1);assert.equal(ends[0][1],false);
  r.dispose();
 });
 it("T03 charges unfinished parts and reordered frames to one budget per SID",()=>{
   for(const mode of ["future","second-primary","combined","count","orphan"]){
     const {r,gaps}=setup();
     r.receive(frame(1));
     const p=pieces()[0];
     const future={...p,delivery:id(4),group:"future",totalBytes:700000,partCount:183};
     if(mode==="future"){
       r.fragment({...future,totalBytes:1200000,partCount:313});
     }else if(mode==="second-primary"){
       r.fragment(p);
       r.fragment({...p,group:"other"});
     }else if(mode==="combined"){
       r.fragment(future);
       r.receive({...frame(2),delivery:id(5),payload:{Text:"a".repeat(500000)}});
     }else if(mode==="count"){
       r.fragment(future);
       for(let i=0;i<64;i++)r.receive({...frame(2),delivery:id(5+i),payload:{Text:"a"}});
     }else{
       for(const part of pieces())r.fragment(part);
       r.fragment(p);
     }
     assert.equal(gaps.length,mode==="orphan"?0:1,mode);
     assert.equal(r.groups.size,0,mode);
     r.dispose();
   }
 });
 it("T03 rejects missing first, middle, last and corrupt parts without delivering a false success",async()=>{
  const {r,log,gaps,ends}=setup();
  const count=pieces().length;
  for(const missing of [0,1,count-1,"oversize","corrupt"]){
   const sid="s"+missing,p=pieces(sid);
   r.receive(frame(1,sid));
   if(missing==="oversize")r.fragment({...p[0],totalBytes:1<<29});
   else if(missing==="corrupt"){r.fragment(p[0]);r.fragment({...p[0],data:"AAAA"})}
   else p.forEach((v,i)=>{if(i!==missing)r.fragment(v)});
   r.receive(frame(3,sid));
  }
  await new Promise(resolve=>setTimeout(resolve,295));
  assert.equal(log.length,5);assert.equal(gaps.length,5);assert.equal(ends.length,5);
  assert.ok(ends.every(([,wrong])=>wrong));r.dispose();
 });
 it("T05 reconciles a lost Done once and T07 excludes old hooks, wrong checksums and failed turns",()=>{
   const {r,ends}=setup();
   r.receive(frame(1));r.receive(frame(2));
   assert.equal(r.silent(0).length,0);assert.equal(r.silent(Infinity).length,1);
   r.reconcile(frame(3).delivery);r.reconcile(frame(3).delivery);
   assert.equal(ends.length,1);assert.equal(ends[0][1],true);
   r.receive(frame(1,"b"));r.receive(frame(2,"b"));
   const end=frame(3,"b");end.delivery.end.textCRC++;r.receive(end);
   assert.equal(ends[1][1],true);
   r.receive(frame(1,"c"));r.receive({...frame(2,"c"),kind:1,delivery:{...id(2,"c"),end:{committed:false}}});
   assert.equal(ends[2][0].end.committed,false);
   r.dispose();
 });
 it("T06 recovers exactly the requested historical response without clobbering successor or draft",()=>{
   const input={role:"user",content:"draft",attachments:[{}]},later={role:"assistant",desktopStream:"next",streaming:true,content:"new"},error={role:"assistant",specialCard:{kind:"error"}};
   const s={id:"a",model:"test",messages:[input,{role:"assistant",id:"stable",desktopStream:"s-a",content:"partial"},error,later],desktopStream:"next",turnCount:8,runState:"working",usage:{input:10},draft:"typed"};
   const d=frame(3).delivery,t={turnSeq:7,createdAt:1,assistantBlocks:[{kind:"text",text:"full"}]};
   for(const fake of [{...d,sid:"b"},{...d,end:{committed:false}}])assert.equal(restoreAssistant(s,fake,t,""),s);
   assert.equal(restoreAssistant(s,d,{...t,turnSeq:6},""),s);
   for(const status of ["error","cancelled","pending"])assert.equal(restoreAssistant(s,d,{...t,status},""),s);
   const result=restoreAssistant(s,d,t,"");
   assert.equal(result.messages[1].id,"stable");assert.equal(result.messages[1].content,"full");
   assert.equal(result.messages[0],input);assert.equal(result.messages[2],error);assert.equal(result.messages[3],later);
   assert.equal(result.draft,"typed");assert.equal(result.usage,s.usage);assert.equal(result.runState,"working");
 });
 it("R03 isolates 32 interleaved sessions and releases all partial groups on each of 20 teardowns",()=>{
  for(let loop=0;loop<20;loop++){
   const {r,log,ends}=setup();
   const ids=Array.from({length:32},(_,i)=>String(i));
   for(const s of ids){r.receive(frame(1,s));r.fragment(pieces(s)[0])}
   for(const s of ids.reverse()){
     if(s!=="0")for(const p of pieces(s).slice(1))r.fragment(p);
     if(s!=="0")r.receive(frame(3,s));
   }
   assert.equal(ends.length,31);assert.ok(ends.every(([,problem])=>!problem));
   assert.ok(log.every(e=>e.sid===e.delivery.sid));
   r.dispose();assert.deepEqual(r.silent(Infinity),[]);assert.equal(r.groups.size,0);
  }
 });
 it("T05/T06/T08 tests recovery budgets, hidden-tab wake, missing final render, stale generation and teardown", async()=>{
   const save={window:globalThis.window,document:globalThis.document,requestAnimationFrame:globalThis.requestAnimationFrame,cancelAnimationFrame:globalThis.cancelAnimationFrame};
   const {Window}=await import("happy-dom");
   const w=new Window(), reads=[],delays=[];
   let hidden=false,generation=1,requests=0,lag=true;
   const page=desktopApi.session.loadPageBefore,list=desktopApi.session.listCatalog;
   const initial=()=>({id:"a",model:"x",turnCount:0,desktopStream:"s-a",activeTurnId:"turn",execution:{epoch:4},messages:[{id:"target",role:"assistant",desktopStream:"s-a",content:"prefix",streaming:true}],usage:{input:9},draft:"keep"});
   let s=initial(),active;
   const turn={turnSeq:7,createdAt:1,assistantBlocks:[{kind:"text",text:raw}]};
   const drain=async()=>{for(let n=0;n<12;n++)await new Promise(resolve=>setImmediate(resolve))};
   const start=()=>{
     active?.close();
     s=initial();
     active=observeDelivery({flush:()=>{},avatar:"",current:()=>s,update:(_,fn)=>{s=fn(s)},generation:()=>generation,visible:()=>false,
       send:e=>{if(e.delivery.end){
        // A transport-complete terminal whose previous React update never landed.
        // 模拟传输完整但界面丢掉最后一批更新。
        s={...s,lastRenderedStream:"s-a",appliedBytes:lag?0:bytes.length,messages:[{...s.messages[0],deliveryNo:3,streaming:false}]};
       }}
     });
     active.receiver.receive(frame(1));
     active.receiver.receive(frame(2));
     return active;
   };
   try{
    Object.assign(globalThis,{window:w,document:w.document,requestAnimationFrame:fn=>setImmediate(fn),cancelAnimationFrame:clearImmediate});
    Object.defineProperty(w.document,"hidden",{get:()=>hidden,configurable:true});
    w.setTimeout=(fn,ms)=>{delays.push(ms);return setImmediate(fn)};
    w.clearTimeout=clearImmediate;
    desktopApi.session.loadPageBefore=async request=>{reads.push(request);return {turns:[turn]}};
    desktopApi.session.listCatalog=async()=>{requests++;return [{id:"a",lastDelivery:frame(3).delivery}]};
    start().receiver.receive(frame(3));
    await drain();
    assert.deepEqual(reads,[{sid:"a",beforeTurnSeq:8,pageSize:1}]);
    assert.equal(s.messages[0].content,raw);assert.equal(s.messages.length,1);assert.equal(s.draft,"keep");assert.equal(s.usage.input,9);
    lag=false;
    start().receiver.receive(frame(3));
    await drain();assert.equal(reads.length,1);
    hidden=true;
    start().reset();await drain();assert.equal(requests,0);
    hidden=false;w.document.dispatchEvent(new w.Event("visibilitychange"));await drain();
    assert.equal(requests,1);assert.equal(reads.length,2);assert.equal(s.messages[0].content,raw);
    let resolve;
    desktopApi.session.loadPageBefore=()=>new Promise(r=>{resolve=r});
    start().receiver.reconcile(frame(3).delivery);
    generation++;s=initial();resolve({turns:[turn]});await drain();
    assert.equal(s.messages[0].content,"prefix");
    let attempts=0;
    desktopApi.session.loadPageBefore=async()=>{attempts++;return {turns:[{...turn,turnSeq:6}]}};
    start().receiver.reconcile(frame(3).delivery);
    await drain();assert.deepEqual(delays,[100,300,900]);assert.equal(attempts,4);assert.equal(s.streamSync.failed,true);
    assert.equal(s.messages[0].content,"prefix");
    desktopApi.session.loadPageBefore=async()=>{attempts++;return {turns:[turn]}};
    for(let i=0;i<3;i++)w.dispatchEvent(new w.CustomEvent("ww:read-stream",{detail:"s-a"}));
    await drain();assert.equal(attempts,5);assert.equal(s.messages[0].content,raw);
    desktopApi.session.loadPageBefore=()=>new Promise(r=>{resolve=r});
    start().receiver.reconcile(frame(3).delivery);
    active.close();resolve({turns:[turn]});await drain();assert.equal(s.messages[0].content,"prefix");
   }finally{
    active?.close();
    desktopApi.session.loadPageBefore=page;desktopApi.session.listCatalog=list;
    Object.assign(globalThis,save);
    await w.happyDOM.close();
   }
 });
});

describe("Desktop subscription lifetime",()=>{
 it("T05 keeps one listener after reconnects, malformed SSE and 20 mount cycles",async()=>{
  const {Window}=await import("happy-dom");
  const saved={window:globalThis.window,sessionStorage:globalThis.sessionStorage,EventSource:globalThis.EventSource};
  const w=new Window({url:"http://127.0.0.1/"});
  let sources=[],received=0,resets=0,parts=0;
  class LocalSource {
   constructor(){sources.push(this)}
   close(){this.closed=true}
  }
  const handler={onData:()=>received++,onStreamReset:()=>resets++,onPart:()=>parts++};
  try{
   Object.assign(globalThis,{window:w,sessionStorage:w.sessionStorage,EventSource:LocalSource});
   w.sessionStorage.setItem("wittyworkgo.devapi.base","http://127.0.0.1");
   w.sessionStorage.setItem("wittyworkgo.devapi.token","test");
   for(let i=0;i<20;i++){
    const off=subscribeBackendEvents(handler);
    const e=sources.at(-1);e.onopen();e.onerror();e.onopen();
    e.onmessage({data:"{"});
    e.onmessage({data:JSON.stringify({name:"witty:data",data:{seq:0}})});
    off();assert.ok(e.closed);assert.equal(e.onmessage,null);assert.equal(e.onopen,null);assert.equal(e.onerror,null);
   }
   assert.equal(received,20);assert.equal(resets,60);
   w._wails={flags:{test:true}};
   for(let i=0;i<20;i++){
    const off=subscribeBackendEvents(handler);
    w._wails.dispatchWailsEvent({name:"witty:data-part",data:{partIndex:0}});
    off();w._wails.dispatchWailsEvent({name:"witty:data-part",data:{partIndex:1}});
   }
   assert.equal(parts,20);
   await new Promise(r=>setImmediate(r));
  }finally{
    Object.assign(globalThis,saved);
    await w.happyDOM.close();
  }
 });
});
