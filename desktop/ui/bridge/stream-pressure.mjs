// Windows-only, opt-in local replay. No credentials, real workspaces or remote providers.
// Windows 隔离压测，显式启动，不接入真实密钥、工作区或上游。
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import http from "node:http";
import { spawn } from "node:child_process";
import { createRequire } from "node:module";
import { createHash } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { strict as assert } from "node:assert";

function option(name, otherwise) {
  const pos = process.argv.indexOf("--" + name);
  return pos < 0 ? otherwise : process.argv[pos + 1];
}

const specs = {
  "01": ["plain", 20, 160],
  "02": ["mixed", 15, 300],
  "03": ["markdown", 10, 450],
  "04": ["wide", 7, 540, 128],
  "05": ["wide", 12, 272, 16384],
  "06": ["wide", 7, 400, 1024],
  "07": ["markdown", 10, 880],
  "08": ["wide", 12, 256, 4096],
  "09": ["wide", 12, 256, 4096],
  10: ["wide", 12, 256, 4096],
  11: ["wide", 12, 272, 16384],
};
const transport = option("transport", "");
const native = transport === "wails";
const prefix = native ? "native" : "new";
const fault = option("fault", "");
const runs = Number(option("runs", 3));
const phase = option("phase", "after");
const build = path.resolve(option("build", "."));
const out = path.resolve(option("out", "output/playwright/" + Date.now()));
const executable = path.join(build, "ww.exe");
const html = path.join(build, "web");
const samples = option(
  "only",
  Object.keys(specs)
    .sort()
    .filter((k) => native || +k <= 6)
    .join(","),
).split(",");
const root = fileURLToPath(new URL("../../../", import.meta.url));
const csv = fs
  .readFileSync(path.join(root, "docs", "p44_desktop_stream_baseline.csv"), "utf8")
  .trim()
  .split(/\r?\n/);
const digest = (file) => createHash("sha256").update(fs.readFileSync(file)).digest("hex");
const baseline = createHash("sha256")
  .update(Buffer.from("\ufeff" + csv.join("\n") + "\n"))
  .digest("hex");
assert.equal(baseline, "769f286939e2f3278765371015667be5cb7dbcfbe02f27e3e2893f75b48cc2fb");
assert.ok(
  ["wails", "dev-api"].includes(transport) &&
    Number.isInteger(runs) &&
    runs > 0 &&
    samples.every((k) => specs[k]),
);
assert.ok(
  fs.existsSync(executable) && (native || fs.existsSync(path.join(html, "index.html"))),
  "Specify an isolated, instrumented --build directory",
);
const { chromium } = createRequire(import.meta.url)(process.env.WITTY_PLAYWRIGHT_PATH || "playwright");
fs.mkdirSync(path.dirname(out), { recursive: true });
fs.mkdirSync(out);
const data = fs.mkdtempSync(path.join(os.tmpdir(), "ww-replay-"));
const loopback = "127.0.0.1";
const httpRoot = "http://" + loopback + ":";
let current,
  app,
  browser,
  page,
  bytes404 = 0;
const dump = (p, x) => fs.writeFileSync(p, JSON.stringify(x));
const listen = (s) =>
  new Promise((resolve, reject) =>
    s.once("error", reject).listen(0, loopback, () => resolve(s.address().port)),
  );
const now = () => Date.now();
const frames = (spec, i) => {
  const [kind, , , size] = spec;
  const reasoning = kind === "mixed" && i < 150;
  const tag = (reasoning ? "R" : "T") + String(i + 1).padStart(5, "0");
  let text = tag + " 流式输出。 ";
  if (kind === "plain") text = tag + " ";
  if (kind === "wide") text = tag + " " + "x".repeat(size - 8) + "\n";
  if (kind === "markdown") {
    const tick = String.fromCharCode(96);
    const lead = i % 8 === 0 ? "\n\n### 模块状态\n\n" : i % 8 === 1 ? "- " : " ";
    text = lead + tag + " **检查** " + tick + "a.go" + tick + " 状态。" + (i % 8 === 7 ? "\n" : "");
  }
  return { reasoning, text };
};

const fixture = http.createServer((req, res) => {
  const pathname = new URL(req.url, httpRoot + "1").pathname;
  if (req.method === "GET" && pathname.endsWith("/models")) {
    res.setHeader("Content-Type", "application/json");
    return res.end('{"data":[{"id":"deepseek-reasoner"}]}');
  }
  if (req.method === "GET" && !native) {
    const f = path.resolve(html, "." + (pathname === "/" ? "/index.html" : pathname));
    if (f.startsWith(html + path.sep) && fs.existsSync(f) && fs.statSync(f).isFile()) {
      res.setHeader(
        "Content-Type",
        {
          ".js": "text/javascript",
          ".css": "text/css",
          ".html": "text/html",
          ".svg": "image/svg+xml",
          ".png": "image/png",
          ".woff2": "font/woff2",
          ".ico": "image/x-icon",
        }[path.extname(f)] || "application/octet-stream",
      );
      return fs.createReadStream(f).pipe(res);
    }
  }
  if (!current || req.method !== "POST" || !pathname.endsWith("/chat/completions"))
    return res.writeHead(404).end();
  if (current.tabs) return current.handle(req, res);
  const record = current;
  if (++record.calls > 1) return res.writeHead(409).end();
  req.resume();
  req.on("end", () => {
    const spec = specs[record.key],
      [kind, , count] = spec;
    let i = 0;
    // Reconstruct baseline cadence on an absolute clock. The original CSV provides only duration and P95.
    // 用绝对时钟复现基线节奏，历史 CSV 只提供总时长与 P95，未保存逐帧时刻。
    const source = csv
      .slice(1)
      .find((v) => v.startsWith(record.tag + ","))
      .split(",");
    const ticks = count - 1,
      duration = Number(source[8]);
    const paired = Number(source[7]) === 30 && kind === "mixed";
    const pairs = paired ? Math.floor(ticks / 17) : 0;
    const dt = (duration - pairs * 30) / (ticks - pairs);
    let t0;
    res.writeHead(200, {
      "Content-Type": "text/event-stream; charset=utf-8",
      "Cache-Control": "no-cache",
      Connection: "keep-alive",
    });
    res.socket.setNoDelay(true);
    res.flushHeaders();
    const frame = (delta, reason = null) =>
      "data: " +
      JSON.stringify({
        id: "sim",
        model: "deepseek-reasoner",
        choices: [{ index: 0, delta, finish_reason: reason }],
      }) +
      "\n\n";
    function send() {
      if (res.destroyed) return;
      if (i === count) {
        res.end(
          frame({}, "stop") +
            "data: " +
            JSON.stringify({
              id: "sim",
              choices: [],
              usage: { prompt_tokens: 20, completion_tokens: count, total_tokens: count + 20 },
            }) +
            "\n\ndata: [DONE]\n\n",
        );
        return;
      }
      if (i === 0) t0 = performance.now();
      const doubled = paired ? Math.floor(i / 17) : 0;
      const toWait = t0 + (i - doubled) * dt + doubled * 30 - performance.now();
      if (toWait > 0) {
        setImmediate(send);
        return;
      }
      const { text, reasoning } = frames(spec, i++);
      record.times.push(now());
      res.write(frame(reasoning ? { reasoning_content: text } : { content: text }));
      setImmediate(send);
    }
    setTimeout(send, 160);
  });
});

async function boot() {
  const port = await listen(fixture),
    base = httpRoot + port;
  const api = base + "/v1",
    provider = "generic-chat-completion-api";
  const pid =
    "auto-" +
    createHash("sha1")
      .update(provider + "\0" + api)
      .digest("hex")
      .slice(0, 10);
  const modelId = "api:" + pid + ":stream";
  fs.mkdirSync(path.join(data, "auth"));
  dump(path.join(data, "auth/models.json"), {
    customModels: [
      {
        id: "stream",
        model: "deepseek-reasoner",
        provider,
        baseUrl: api,
        displayName: "Stream Fixture",
        apiKey: "isolated-local-only",
        maxContextLimit: 1048576,
        maxOutputTokens: 524288,
      },
    ],
  });
  dump(path.join(data, "settings.json"), {
    desktop: {
      prefs: { defaultModel: modelId, reconnectLimit: 0, aafEnabled: false },
      appearance: { language: "en-US" },
    },
  });
  const temp = http.createServer(),
    local = await listen(temp);
  await new Promise((resolve) => temp.close(resolve));
  const args = ["--data-dir", data];
  if (!native) args.push("--desktop-api", loopback + ":" + local);
  const env = {
    ...process.env,
    WITTYCODE_OFFLINE: "1",
    WW_TEST_PROFILE: path.join(data, "webview"),
    WW_TEST_PORT: String(local),
  };
  for (const key of Object.keys(env))
    if (/^(.*API_KEY|WITTYCODE_LEGACY_ROOT|WITTY_P44_LIVE)$/i.test(key)) delete env[key];
  app = spawn(executable, args, { cwd: build, env, windowsHide: true, stdio: ["ignore", "pipe", "pipe"] });
  let log = "";
  app.stdout.on("data", (x) => {
    log += x;
  });
  app.stderr.on("data", (x) => {
    log += x;
  });
  for (let tries = 0; tries < 100; tries++) {
    if (app.exitCode !== null) throw Error("test application exited");
    if (!native && log.includes("token=")) break;
    if (native) {
      try {
        const r = await fetch(httpRoot + local + "/json/list");
        if ((await r.json()).some((p) => p.type === "page")) break;
      } catch {}
    }
    await delay(125);
  }
  if (native) {
    browser = await chromium.connectOverCDP(httpRoot + local);
    page =
      browser
        .contexts()[0]
        .pages()
        .find((p) => p.url().startsWith("http://wails.localhost")) || browser.contexts()[0].pages()[0];
  } else {
    const tok = log.match(/token=([^)]+)/)?.[1];
    assert.ok(tok, "missing local API handshake");
    browser = await chromium.launch({ channel: "chrome", headless: true });
    page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    await page.addInitScript(
      ({ base, key, fault }) => {
        if (fault === "disconnect") {
          const Real = window.EventSource;
          window.EventSource = class extends Real {
            constructor(...args) {
              super(...args);
              this.addEventListener("message", (event) => {
                const data = JSON.parse(event.data);
                if (data.name === "witty:data" && data.data?.delivery?.end && window.__wwProbe) {
                  event.stopImmediatePropagation();
                  const wire = window.__wwProbe.wire;
                  wire.done = Date.now();
                  wire.injected++;
                  this.dispatchEvent(new Event("error"));
                  this.dispatchEvent(new Event("open"));
                }
              });
            }
          };
        }
        sessionStorage.setItem("wittyworkgo.devapi.base", base);
        sessionStorage.setItem("wittyworkgo.devapi.token", key);
      },
      { base: httpRoot + local, key: tok, fault },
    );
    await page.goto(base);
  }
  page.on("response", (r) => {
    if (r.status() === 404 && r.url().includes("/wails/eventpayload/")) bytes404++;
  });
  await page.locator('textarea[placeholder^="Ask Iris"]').first().waitFor({ timeout: 15000 });
  await page
    .getByRole("button", { name: /Stream Fixture/ })
    .first()
    .waitFor({ timeout: 15000 });
  const meta = await page.evaluate(() => ({
    width: innerWidth,
    height: innerHeight,
    zoom: devicePixelRatio,
    userAgent: navigator.userAgent,
  }));
  dump(path.join(out, "environment.json"), {
    ...meta,
    transport,
    phase,
    samples,
    runs,
    platform: os.platform(),
    os: os.release(),
    buildHash: digest(executable),
    browser: browser.version(),
    baseline,
  });
  console.log("READY", transport, meta.width, meta.height, meta.zoom);
  return modelId;
}

// Observe one complete ordinal, not every character or every transport fragment.
// 逐帧仅观察已显示的完整编号，终态再独立核对全部编号。
function watch({ count, size, fault }) {
  const root = document.querySelector("[data-chat-dropzone]");
  if (!root) throw Error("conversation missing");
  window.__wwStreamMetrics = {
    backlog: 0,
    scanned: 0,
    parseMs: 0,
    maxLayouts: 0,
    layoutMs: 0,
    repairs: 0,
    received: [],
    parsed: [],
    gaps: [],
  };
  const s = (window.__wwProbe = {
    events: [],
    frames: [],
    long: [],
    visibility: [document.visibilityState],
    last: { R: 0, T: 0 },
    cost: [],
    doneAt: 0,
    finished: 0,
  });
  const host = window._wails,
    dispatch = host?.dispatchWailsEvent;
  const wire = (s.wire = { fault, parts: 0, physical: 0, largest: 0, done: 0, injected: 0, delivery: [] });
  const waiting = [];
  if (dispatch)
    host.dispatchWailsEvent = (ev) => {
      if (ev?.name === "witty:data-part") {
        const n = new TextEncoder().encode(JSON.stringify(ev)).length;
        wire.largest = Math.max(wire.largest, n);
        wire.parts++;
        wire.physical += n;
        if (fault === "part" && !wire.injected && wire.parts > 100 && ev.data?.partIndex === 2) {
          wire.injected++;
          return;
        }
        if (fault === "delay" && !wire.injected && wire.parts > 50) {
          wire.injected++;
          setTimeout(() => dispatch.call(host, ev), 100);
          return;
        }
      }
      if (ev?.data?.delivery && ev.name === "witty:data") {
        wire.delivery.push([ev.data.delivery.deliveryNo, ev.data.kind, Date.now()]);
        if (ev.data.delivery.end) {
          wire.done = Date.now();
          if (fault === "done") {
            wire.injected++;
            return;
          }
        }
      }
      if (fault === "hold" && (ev?.name === "witty:data" || ev?.name === "witty:data-part")) {
        waiting.push(ev);
        if (!wire.injected++) {
          setTimeout(() => {
            wire.released = Date.now();
            for (const item of waiting) dispatch.call(host, item);
          }, 62500);
        }
        return;
      }
      return dispatch.call(host, ev);
    };
  const changed = () => s.visibility.push(document.visibilityState);
  document.addEventListener("visibilitychange", changed);
  if (PerformanceObserver.supportedEntryTypes.includes("longtask")) {
    s.observer = new PerformanceObserver((list) => {
      for (const e of list.getEntries()) s.long.push([e.startTime, e.duration]);
    });
    s.observer.observe({ entryTypes: ["longtask"] });
  }
  function tail(node, n) {
    if (node.nodeType === 3) return node.nodeValue.slice(-n);
    let result = "";
    for (let child = node.lastChild; child && result.length < n; child = child.previousSibling)
      result = tail(child, n - result.length) + result;
    return result;
  }
  let dirty = true;
  const mut = new MutationObserver(() => {
    dirty = true;
    if (fault === "dom" && !wire.injected) {
      const el = root.querySelector('[data-stream-display="settled"] [data-revealed]');
      if (el) {
        wire.injected++;
        el.setAttribute("data-revealed", "0");
      }
    }
  });
  mut.observe(root, { subtree: true, characterData: true, childList: true });
  let handle = 0;
  const capture = (frame) => {
    const start = performance.now();
    s.frames.push(frame);
    if (dirty) {
      dirty = false;
      if (!wire.paint && root.querySelector('[data-stream-display="settled"] [data-revealed]'))
        wire.paint = Date.now();
      const text = root.querySelectorAll("[data-chat-msg-bubble]");
      const reason = root.querySelectorAll('[data-activity-step-kind="thinking"] > div');
      for (const [k, nodes] of [
        ["T", text],
        ["R", reason],
      ]) {
        const n = nodes[nodes.length - 1];
        if (!n) continue;
        const matches = tail(n, Math.max(170, size + 32)).match(k === "T" ? /T\d{5}/g : /R\d{5}/g);
        if (!matches?.length) continue;
        const index = Number(matches.at(-1).slice(1));
        if (index === s.last[k]) continue;
        s.events.push([start, k, index, Date.now()]);
        s.last[k] = index;
        if (index === count) s.doneAt = start;
      }
    }
    s.cost.push(performance.now() - start);
    handle = requestAnimationFrame(capture);
  };
  handle = requestAnimationFrame(capture);
  s.stop = () => {
    if (dispatch) host.dispatchWailsEvent = dispatch;
    cancelAnimationFrame(handle);
    mut.disconnect();
    s.observer?.disconnect();
    document.removeEventListener("visibilitychange", changed);
  };
}

function extract() {
  const ids = (selector, re) =>
    Array.from(document.querySelectorAll(selector)).flatMap((el) =>
      Array.from(el.textContent.matchAll(re), (m) => +m[0].slice(1)),
    );
  const T = ids("[data-chat-dropzone] [data-chat-msg-bubble]", /T\d{5}/g);
  const R = ids('[data-chat-dropzone] [data-activity-step-kind="thinking"] > div', /R\d{5}/g);
  const combined = R.concat(T);
  return { n: combined.length, ordered: combined.every((v, i) => v === i + 1), T: T.length, R: R.length };
}

function summarize(values, q) {
  if (!values.length) return "";
  const sorted = [...values].sort((a, b) => a - b);
  return Math.round(sorted[Math.floor((sorted.length - 1) * q)] * 10) / 10;
}
const diff = (a) => a.slice(1).map((v, i) => v - a[i]);
const stats = (a) => [
  summarize(a, 0.5),
  summarize(a, 0.95),
  summarize(a, 1),
  a.filter((t) => t > 100).length,
];
const csvValue = (x) => '"' + String(x ?? "").replaceAll('"', '""') + '"';
const headers =
  csv[0] +
  ",基线样本,轮次,有效可见,首段延迟 ms,载荷404,自动回补,可比,内容完整,可见间隔数,rAF P95 ms,长任务数,探针P95 ms,构建标识,接收最大积压,解析字符,解析毫秒,每帧布局次数,最大布局毫秒";
const results = path.join(out, "sse-" + phase + ".csv");
const logPath = path.join(out, "sse-events.jsonl");
const hash = digest(executable);
// Measure actual anchor drift and return-to-bottom with a live layout, outside throughput samples.
// 在独立窗口场次测量主动上滚后的锚点偏差及恢复跟随。
async function verifyScroll() {
  await page.waitForFunction(() => window.__wwProbe.last.T > 80, null, { timeout: 8000 });
  const view = page
    .locator('[data-chat-dropzone] [class*="overflow-y-auto"]')
    .filter({ has: page.locator('[data-chat-msg-bubble="assistant"]') })
    .last();
  const read = () =>
    view.evaluate((el) => {
      const rect = el.getBoundingClientRect();
      const first = el.querySelector('[data-chat-msg-bubble="assistant"]');
      return {
        top: el.scrollTop,
        gap: el.scrollHeight - el.scrollTop - el.clientHeight,
        y: first.getBoundingClientRect().top - rect.top,
      };
    });
  const initial = await read();
  await view.evaluate((el) => {
    el.dispatchEvent(new WheelEvent("wheel", { deltaY: -1000, bubbles: true }));
    el.scrollTop = 300;
  });
  await page.waitForTimeout(180);
  const anchor = await read();
  await page.waitForTimeout(700);
  const stable = await read();
  const jump = page.locator("[data-jump-to-bottom-btn]").first();
  await jump.click({ timeout: 3000 });
  await page.waitForTimeout(1700);
  const follow = await read();
  return { initial, anchor, stable, drift: Math.abs(anchor.y - stable.y), follow };
}

const rpc = async (method, ...args) =>
  page.evaluate(
    async ({ method, args }) => {
      const rt = await import("/wails/runtime.js");
      return rt.Call.ByName("wittycode/desktop/service.Session." + method, ...args);
    },
    { method, args },
  );
// Exercise the pre-existing UI controls and inspect geometry only after the requested action settles.
// 通过原有界面操作验证翻页、思考、异步高度及视口变化后的阅读位置。
async function verifyLayout(modelId) {
  const name = "StreamLayout";
  const tick = String.fromCharCode(96);
  const fence = tick.repeat(3);
  let calls = 0;
  const source = Array.from({ length: 6 }, (_, i) => {
    const p = [
      "### Sample " + (i + 1),
      "",
      "block " + (i + 1),
      "",
      "[docs](https://example.invalid) [ignored](javascript:noop)",
      "",
      "| A | B |",
      "| --- | --- |",
      "| 1 | 2 |",
      "",
      fence + "txt",
      "<think>literal</think>",
      fence,
      "",
    ];
    p.push(("📘 row " + (i + 1) + "\n").repeat(42));
    return p.join("\n");
  });
  current = {
    tabs: true,
    handle(req, res) {
      req.resume();
      req.once("end", () => {
        const text = source[calls++];
        res.writeHead(200, { "Content-Type": "text/event-stream" });
        const pieces = [{ reasoning_content: "layout reasoning " + calls }];
        const units = Array.from(text);
        for (let j = 0; j < units.length; j += 33) pieces.push({ content: units.slice(j, j + 33).join("") });
        for (const delta of pieces)
          res.write("data: " + JSON.stringify({ id: "m", choices: [{ index: 0, delta }] }) + "\n\n");
        res.end('data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
      });
    },
  };
  const { catalog } = await rpc("Create", { title: name, modelId, contextWindow: 1048576 });
  const sid = catalog.id;
  for (let i = 0; i < 6; i++) {
    const ack = await rpc("Send", { sid, text: "turn number " + (i + 1), modelId });
    assert.ok(ack.accepted);
    let complete = false;
    for (let j = 0; j < 80; ++j) {
      await page.waitForTimeout(75);
      const row = (await rpc("ListCatalog", {})).find((row) => row.id === sid);
      if (row?.turnCount === i + 1 && row.runState !== "working") {
        complete = true;
        break;
      }
    }
    assert.ok(complete);
  }
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.reload({ waitUntil: "domcontentloaded" });
  await page
    .getByRole("button", { name: /StreamLayout/ })
    .filter({ hasNotText: "Close tab" })
    .last()
    .click({ timeout: 7000 });
  const view = page
    .locator('[data-chat-dropzone] [class*="overflow-y-auto"]')
    .filter({ has: page.locator('[data-chat-msg-bubble="assistant"]') })
    .last();
  const earlier = page.getByRole("button", { name: /Load earlier turns/ }).first();
  await earlier.waitFor({ timeout: 8000 });
  await page.waitForTimeout(600);
  const response = page.locator('[data-chat-msg-bubble="assistant"]').filter({ hasText: "Sample 5" }).first();
  const position = () =>
    response.evaluate((node) => {
      let el = node.parentElement;
      while (el && getComputedStyle(el).overflowY !== "auto") el = el.parentElement;
      return node.getBoundingClientRect().top - el.getBoundingClientRect().top;
    });
  await response.evaluate((node) => node.scrollIntoView({ block: "start", behavior: "instant" }));
  await view.evaluate((el) => (el.scrollTop += 60));
  await page.waitForTimeout(300);
  const anchor = await position();
  await earlier.evaluate((el) => el.click());
  await page.waitForFunction(
    () => document.querySelectorAll('[data-chat-msg-bubble="assistant"]').length === 6,
    null,
    { timeout: 3500 },
  );
  await page.waitForTimeout(500);
  const prepended = await position();
  const pill = page.locator("[data-thought-pill]").first();
  if (await pill.count())
    await pill
      .locator("button")
      .first()
      .evaluate((n) => n.click());
  await page.waitForTimeout(450);
  const expanded = await position();
  await view.evaluate((el) => {
    const image = document.createElement("img");
    image.width = 48;
    image.height = 1;
    image.alt = "";
    image.id = "fixture-image";
    el.querySelector('[data-chat-msg-bubble="assistant"]').appendChild(image);
    setTimeout(() => (image.height = 135), 50);
  });
  await page.waitForTimeout(400);
  const resized = await position();
  await view.evaluate((el) => {
    el.style.width = "90%";
  });
  await page.waitForTimeout(250);
  const width = await position();
  const data = await view.evaluate((el) => ({
    turns: el.querySelectorAll('[data-chat-msg-bubble="assistant"]').length,
    tables: el.querySelectorAll("table").length,
    literal: [...el.querySelectorAll("pre code")].filter((n) => n.textContent === "<think>literal</think>")
      .length,
    unsafe: el.querySelectorAll('a[href^="javascript:"]').length,
    reduced: matchMedia("(prefers-reduced-motion: reduce)").matches,
    imageHeight: document.getElementById("fixture-image")?.height,
    replacementCharacters: el.textContent.split("\ufffd").length - 1,
  }));
  const stats = {
    calls,
    anchor,
    prepended,
    expanded,
    resized,
    width,
    drift: Math.max(...[prepended, expanded, resized, width].map((v) => Math.abs(v - anchor))),
    ...data,
  };
  dump(path.join(out, "layout.json"), stats);
  console.log("layout", JSON.stringify(stats));
  assert.equal(stats.turns, 6);
  assert.equal(stats.tables, 6);
  assert.equal(stats.literal, 6);
  assert.equal(stats.unsafe, 0);
  assert.ok(stats.drift <= 4);
}
// Simultaneous independent real sessions, served only by this local fixture.
// 在本地替身上同时运行独立真实会话，按 SID 检查切换及反复关闭。
async function verifyTabs(modelId) {
  const title = (i) => "StreamSlot" + String(i).padStart(2, "0");
  const calls = new Map();
  const results = { parallel: 0, peaks: 0, verified: 0, switches: 0, reopens: 0 };
  let active = 0;
  current = {
    tabs: true,
    handle(req, res) {
      let raw = "";
      req.on("data", (b) => {
        raw += b;
      });
      req.on("end", () => {
        const code = raw.match(/StreamSlot\d\d/)?.[0];
        if (!code || calls.has(code)) return res.writeHead(409).end();
        calls.set(code, true);
        results.peaks = Math.max(results.peaks, ++active);
        res.writeHead(200, { "Content-Type": "text/event-stream", Connection: "keep-alive" });
        res.flushHeaders();
        let n = 0;
        const timer = setInterval(() => {
          if (res.destroyed) {
            clearInterval(timer);
            active--;
            return;
          }
          n++;
          const token = code + "x" + String(n).padStart(3, "0") + " ";
          res.write(
            "data: " +
              JSON.stringify({
                id: code,
                choices: [{ index: 0, delta: { content: token }, finish_reason: null }],
              }) +
              "\n\n",
          );
          if (n === 120) {
            clearInterval(timer);
            active--;
            res.end('data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
          }
        }, 95);
      });
    },
  };
  const sessions = [];
  for (let i = 0; i < 32; i++) {
    const detail = await rpc("Create", { title: title(i), modelId, contextWindow: 1048576 });
    sessions.push(detail.catalog.id);
  }
  await page.reload({ waitUntil: "domcontentloaded" });
  const select = async (i) => {
    const b = page
      .getByRole("button", { name: new RegExp(title(i) + "( |$)") })
      .filter({ hasNotText: "Close tab" })
      .last();
    await b.click({ timeout: 7000 });
  };
  await select(31);
  await Promise.all(sessions.map((sid, i) => rpc("Send", { sid, text: title(i), modelId })));
  for (const i of [31, 28, 26, 30, 25, 29, 27, 24, 31]) {
    await select(i);
    await page.waitForFunction(
      (tag) => {
        const v = [...document.querySelectorAll('[data-chat-msg-bubble="assistant"]')]
          .map((n) => n.textContent)
          .join("");
        return v.includes(tag + "x") && [...v.matchAll(/StreamSlot\d\dx/g)].every((m) => m[0] === tag + "x");
      },
      title(i),
      { timeout: 5000 },
    );
    results.switches++;
  }
  await page.waitForFunction(
    () => document.querySelector('[data-chat-msg-bubble="assistant"]')?.textContent.includes("x120"),
    null,
    { timeout: 20000 },
  );
  for (let i = 0; i < 32; i++) {
    const turns = (await rpc("LoadPageBefore", { sid: sessions[i], pageSize: 1, beforeTurnSeq: 2 })).turns;
    assert.equal(turns[0].turnSeq, 1);
    const body = turns[0].assistantBlocks
      .map((b) => b.text)
      .join("")
      .trim();
    assert.equal(
      body,
      Array.from({ length: 120 }, (_, j) => title(i) + "x" + String(j + 1).padStart(3, "0")).join(" "),
    );
    results.verified++;
  }
  for (let j = 0; j < 20; j++) {
    await select(31);
    await page.waitForFunction(
      () =>
        document
          .querySelector('[data-chat-msg-bubble="assistant"]')
          ?.textContent.includes("StreamSlot31x120"),
      null,
      { timeout: 2500 },
    );
    await page.keyboard.press("Control+w");
    await page.waitForFunction(
      () =>
        !document
          .querySelector('[data-chat-msg-bubble="assistant"]')
          ?.textContent.includes("StreamSlot31x120"),
      null,
      { timeout: 2500 },
    );
    results.reopens++;
  }
  results.parallel = calls.size;
  dump(path.join(out, "tabs.json"), results);
  console.log("tabs", JSON.stringify(results));
  assert.equal(results.peaks, 32);
  assert.equal(results.verified, 32);
}

async function expandReason() {
  const pill = page.locator("[data-chat-dropzone] [data-thought-pill]").last();
  await pill.waitFor({ state: "visible", timeout: 5000 });
  if ((await pill.getAttribute("data-thought-open")) !== "true")
    await pill.locator("button").first().click({ timeout: 2500 });
  const step = page.locator('[data-chat-dropzone] [data-activity-step-kind="thinking"]').last();
  await step.waitFor({ state: "visible", timeout: 3000 });
  if ((await step.getAttribute("data-activity-step-open")) !== "true")
    await step.locator("button").first().click({ timeout: 2500 });
}

async function measure(key, run) {
  const [kind, interval, count, size = 0] = specs[key];
  const tag = prefix + key,
    id = tag + "-" + phase + "-" + run;
  const cpu = native && ["06", "07", "08"].includes(key);
  const rows = csv
    .slice(1)
    .filter((v) => v.startsWith(tag + ","))
    .map((row) => row.split(","));
  assert.ok(rows.length);
  let length = 0;
  const expected = createHash("sha256");
  for (let i = 0; i < count; i++) {
    const f = frames(specs[key], i);
    length += Buffer.byteLength(f.text);
    expected.update(f.text);
  }
  assert.equal(length, Number(rows[0][4]));
  const record = (current = {
    key,
    id,
    run,
    tag,
    kind,
    interval,
    count,
    size,
    cpu,
    calls: 0,
    times: [],
    length,
  });
  const errorsBefore = bytes404;
  const newSession = page.getByRole("button", { name: "New Conversation Ctrl N" }).first();
  await newSession.click({ timeout: 8000 });
  await page.waitForTimeout(450);
  const box = page.locator('textarea[placeholder^="Ask Iris"]').first();
  const label = "Measure " + id;
  await box.fill(label, { timeout: 5000 });
  await page.evaluate(() => window.dispatchEvent(new Event("ww:probe:start")));
  // Same traffic, same probe. This isolated experiment changes only compositor effects.
  // 对照场保持输入及采样逻辑不变，只移除流式气泡的合成滤镜。
  if (fault === "unfiltered") {
    await page.addStyleTag({ content: '[data-stream-display="live"] {filter:none !important}' });
  }
  await page.evaluate(watch, { count, size, fault });
  let cdp;
  if (cpu) {
    cdp = await page.context().newCDPSession(page);
    await cdp.send("Profiler.enable");
    await cdp.send("Profiler.setSamplingInterval", { interval: 1500 });
    await cdp.send("Profiler.start");
  }
  await page.waitForTimeout(320);
  await box.press("Enter");
  if (kind === "mixed") {
    await expandReason();
  }
  if (fault === "scroll") record.scroll = await verifyScroll();
  const until = Date.now() + Math.max(fault === "hold" ? 82000 : 50000, count * interval * 2 + 16000);
  while (!record.times.length && Date.now() < until) await delay(50);
  await page
    .waitForFunction(() => window.__wwProbe?.doneAt > 0, null, { timeout: Math.max(1, until - Date.now()) })
    .catch(() => {
      record.timeout = true;
    });
  const idle = page.getByRole("button", { name: "Send", exact: true }).first();
  await idle.waitFor({ state: "visible", timeout: 9000 }).catch(() => {
    record.timeout = true;
  });
  if (fault === "done" || fault === "disconnect")
    await page
      .waitForFunction(() => window.__wwStreamMetrics.repairs > 0, null, { timeout: 6500 })
      .catch(() => {
        record.timeout = true;
      });
  await page.waitForTimeout(850);
  if (cdp) {
    const { profile } = await cdp.send("Profiler.stop");
    record.cpuSamples = profile.samples?.length;
    await cdp.detach();
  }
  const snapshot = await page.evaluate(() => {
    const s = window.__wwProbe;
    s.stop();
    return {
      wire: s.wire,
      settled: document.querySelectorAll('[data-stream-display="settled"]').length,
      events: s.events,
      frames: s.frames,
      long: s.long,
      visibility: s.visibility,
      cost: s.cost,
      metrics: window.__wwStreamMetrics || {},
    };
  });
  const final = await page.evaluate(extract);
  if (record.scroll)
    record.scroll.end = await page.evaluate(() => {
      let el = document.querySelector('[data-chat-msg-bubble="assistant"]');
      while (el && getComputedStyle(el).overflowY !== "auto") el = el.parentElement;
      return el ? el.scrollHeight - el.clientHeight - el.scrollTop : null;
    });
  final.closed = await page.evaluate(() =>
    Array.from(document.querySelectorAll("[data-revealed]")).every(
      (e) => e.dataset.revealed === e.dataset.expected,
    ),
  );
  const times = record.times,
    markers = snapshot.events;
  assert.equal(times.length, count, id + " input incomplete");
  const expectedR = kind === "mixed" ? 150 : 0,
    complete = final.n === count && final.ordered && final.R === expectedR;
  const missed = bytes404 - errorsBefore;
  const end = markers.at(-1)?.[0] || Infinity,
    start = markers[0]?.[0] || 0;
  const raf = diff(snapshot.frames.filter((n) => n >= start && n <= end));
  const long = snapshot.long.filter(([t, d]) => t + d >= start && t <= end);
  const visible = snapshot.visibility.every((x) => x === "visible");
  const sourceP95 = summarize(diff(times), 0.95),
    duration = times.at(-1) - times[0];
  const expectedDigest = expected.digest("hex");
  let disk = "",
    reopened = "",
    diskOK = false;
  const dirs = fs
    .readdirSync(path.join(data, "session"), { withFileTypes: true })
    .filter((f) => f.isDirectory());
  for (const dir of dirs) {
    const base = path.join(data, "session", dir.name);
    const meta = path.join(base, "session.json");
    if (!fs.existsSync(meta) || !fs.readFileSync(meta, "utf8").includes(label)) continue;
    const read = (name) => fs.readFileSync(path.join(base, name), "utf8").trim().split(/\n/).map(JSON.parse);
    const messages = read("current_context.jsonl");
    const blocks = read("current_sse_ui.jsonl").at(-1).assistantBlocks;
    const context = messages
      .filter((m) => (m.role ?? m.Role) === "assistant")
      .flatMap((m) => m.parts ?? m.Parts)
      .map((p) => p.Text || p.text || p.Reasoning?.Text || p.reasoning?.text || "")
      .join("");
    const display = blocks.map((b) => b.text || "").join("");
    disk = (display.match(/[RT]\d{5}/g) || []).length;
    diskOK = disk === count && createHash("sha256").update(context).digest("hex") === expectedDigest;
    // Verification starts after measurement. This read is not an automatic repair.
    // 计量冻结后额外读取目标历史页，仅核对结果，不触发界面回补。
    record.history = await page
      .evaluate(
        async ({ sid, native }) => {
          const method = "wittycode/desktop/service.Session.LoadPageBefore";
          const arg = { sid, pageSize: 1, beforeTurnSeq: 2 };
          let data;
          if (native) {
            const rt = await import("/wails/runtime.js");
            data = await rt.Call.ByName(method, arg);
          } else {
            const r = await fetch(sessionStorage.getItem("wittyworkgo.devapi.base") + "/api/call", {
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                Authorization: "Bearer " + sessionStorage.getItem("wittyworkgo.devapi.token"),
              },
              body: JSON.stringify({ method, args: [arg] }),
            });
            if (!r.ok) throw Error("history status " + r.status);
            data = await r.json();
          }
          const t = data.turns?.[0],
            body = t?.assistantBlocks?.map((b) => b.text ?? "").join("") ?? "";
          const ids = [...body.matchAll(/[RT](\d{5})/g)].map((m) => Number(m[1]));
          return {
            turn: t?.turnSeq,
            status: t?.status,
            n: ids.length,
            ordered: ids.every((v, i) => v === i + 1),
          };
        },
        { sid: dir.name, native },
      )
      .catch(() => ({ failed: true }));
    if (kind === "wide" || kind === "plain") {
      const rendered = await page.evaluate(() =>
        [...document.querySelectorAll('[data-chat-msg-bubble="assistant"]')]
          .map((e) => e.textContent)
          .join(""),
      );
      record.displayTextOK = rendered.trimEnd() === display.trimEnd();
    }
    break;
  }
  if (key === "05" || key === "11" || !complete || run === 3) {
    await page.reload({ waitUntil: "domcontentloaded" });
    const item = page
      .getByRole("button", { name: new RegExp(label + "( |$)") })
      .filter({ hasNotText: "Close tab" })
      .last();
    await item.click({ timeout: 16000 });
    await page.waitForTimeout(1100);
    if (kind === "mixed") await expandReason();
    const reopenedContent = await page.evaluate(extract);
    reopened = reopenedContent.n;
    record.reopenedOrder = reopenedContent.ordered;
  }
  const measured = {
    ...record,
    ...snapshot,
    final,
    complete,
    missed,
    disk,
    diskOK,
    reopened,
    expectedDigest,
  };
  delete measured.cost;
  fs.appendFileSync(logPath, JSON.stringify(measured) + "\n");
  const metric = snapshot.metrics;
  for (const row of rows) {
    const channel = row[6] === "展开思考" ? "R" : "T";
    const hit = markers.filter((m) => m[1] === channel);
    const gaps = diff(hit.map((m) => m[0]));
    const [p50, p95, max, over] = stats(gaps);
    const step = summarize(diff(hit.map((m) => m[2])), 1);
    const tail =
      hit.at(-1)?.[2] === (channel === "T" ? count : expectedR)
        ? hit.at(-1)[3] - times[channel === "T" ? count - 1 : expectedR - 1]
        : "";
    const comparable =
      visible &&
      Math.abs(duration / Number(row[8]) - 1) <= 0.1 &&
      Math.abs(sourceP95 - Number(row[7])) <= Math.max(2, 0.15 * Number(row[7]));
    const notes = [
      record.timeout ? "timeout" : "",
      run === 0 ? "warmup" : "",
      diskOK ? "" : "disk check failed",
    ]
      .filter(Boolean)
      .join(" ");
    const line = [
      id,
      row[1],
      phase,
      kind,
      length,
      count,
      row[6],
      sourceP95,
      duration,
      hit[0]?.[2],
      hit.at(-1)?.[2],
      p50,
      p95,
      max,
      over,
      step,
      tail,
      final.n,
      reopened,
      disk,
      cpu ? "是" : "否",
      notes,
      tag,
      run,
      visible,
      hit[0]?.[3] - times[channel === "T" ? expectedR : 0],
      missed,
      metric.repairs ?? 0,
      comparable,
      complete,
      gaps.length,
      summarize(raf, 0.95),
      long.length,
      summarize(snapshot.cost, 0.95),
      hash,
      metric.backlog,
      metric.scanned,
      metric.parseMs,
      metric.maxLayouts,
      metric.layoutMs,
    ];
    fs.appendFileSync(results, line.map(csvValue).join(",") + "\n");
    console.log(
      id,
      channel,
      final.n + "/" + count,
      "history",
      record.history?.n,
      "source",
      duration,
      "gap",
      p95,
      max,
      over,
      "tail",
      tail,
      "404",
      missed,
      "reopen",
      reopened,
      "disk",
      diskOK,
      "comparable",
      comparable,
    );
  }
  current = null;
}

try {
  fs.writeFileSync(results, "\ufeff" + headers + "\n");
  const defaultId = await boot();
  if (fault === "tabs") await verifyTabs(defaultId);
  else if (fault === "layout") await verifyLayout(defaultId);
  else
    for (const key of samples) {
      const first = process.argv.includes("--no-warmup") ? 1 : 0;
      for (let i = first; i <= runs; i++) await measure(key, i);
    }
} finally {
  if (browser) await browser.close().catch(() => {});
  if (app && app.exitCode === null) {
    app.kill();
    await delay(500);
  }
  fixture.closeAllConnections();
  fixture.close();
  if (data.startsWith(path.join(os.tmpdir(), "ww-replay-")) && path.dirname(data) === os.tmpdir()) {
    fs.rmSync(data, { recursive: true, force: true, maxRetries: 5, retryDelay: 250 });
  }
}
