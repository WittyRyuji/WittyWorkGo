// Recovery is local to the desktop. Only committed history may replace a live response.
// 桌面独立核对显示结果，只有已提交的目标轮允许覆盖对应回答。
import type { SessionRecord, ChatMessage } from "./types";
import { desktopApi, type DataWittyEnvelope, type WindowTurnDTO } from "./events";
import { StreamDelivery, metrics, sameExecution, type Delivery } from "./streamDelivery";
import { mapWindowTurnsToMessages } from "./windowHydrator";
import { clearLiveTurnTelemetry } from "./streamReducer";

export function restoreAssistant(
  s: SessionRecord,
  d: Delivery,
  turn: WindowTurnDTO,
  avatar: string,
): SessionRecord {
  if (
    s.id !== d.sid ||
    turn.turnSeq !== d.turnSeq ||
    d.end?.committed === false ||
    turn.errorText ||
    (turn.status && turn.status !== "completed") ||
    (!d.end && turn.status !== "completed")
  )
    return s;
  if (s.activeTurnId === d.turnId && s.execution && s.execution.epoch !== d.epoch) return s;
  if (
    s.messages.some(
      (m) =>
        m.role === "assistant" &&
        m.turnSeq === d.turnSeq &&
        m.desktopStream &&
        m.desktopStream !== d.streamId,
    )
  )
    return s;
  const active = s.desktopStream === d.streamId;
  const matches = (m: ChatMessage) =>
    m.role === "assistant" && !m.specialCard && m.desktopStream === d.streamId;
  const incoming = mapWindowTurnsToMessages(s.id, [turn], s.model, avatar).messages.filter(
    (m) => m.role === "assistant",
  );
  if (!incoming.length && (!d.end || d.end.textBytes || d.end.reasonBytes)) return s;
  const prior = s.messages.find(matches);
  if (!active && !prior) return s;
  const patch = incoming.map((m, i) => ({
    ...m,
    id: i === 0 && prior ? prior.id : m.id,
    desktopStream: d.streamId,
    deliveryNo: d.deliveryNo,
  }));
  let messages = s.messages.slice();
  let index = messages.findIndex(matches);
  if (index < 0) {
    index = messages.findIndex((m) => m.steeringPending === true);
    if (index < 0) index = messages.length;
  }
  messages = messages.filter((m) => !matches(m));
  messages.splice(index, 0, ...patch);
  return {
    ...s,
    messages,
    turnCount: Math.max(s.turnCount ?? 0, d.turnSeq),
    streamSync: s.streamSync?.id === d.streamId ? undefined : s.streamSync,
    ...(active
      ? {
          lastRenderedStream: d.streamId,
          renderGeneration: (s.renderGeneration ?? 0) + 1,
          activeTurnId: undefined,
          execution: undefined,
          runState: messages.some((m) => m.steeringPending) ? ("working" as const) : ("done" as const),
        }
      : {}),
  };
}

export function compactDeltas(batch: DataWittyEnvelope[]): DataWittyEnvelope[] {
  const pending: DataWittyEnvelope[] = [];
  let head: DataWittyEnvelope | undefined;
  let parts: string[] = [];
  const finish = () => {
    if (!head) return;
    pending.push(parts.length === 1 ? head : { ...head, payload: { ...head.payload, Text: parts.join("") } });
    parts = [];
  };
  for (const next of batch) {
    const p = next.payload;
    if (
      head &&
      (head.sid !== next.sid ||
        head.kind !== next.kind ||
        head.delivery?.streamId !== next.delivery?.streamId ||
        (head.payload?.ItemID ?? head.payload?.itemId) !== (p?.ItemID ?? p?.itemId))
    )
      finish();
    parts.push(String(p?.Text ?? p?.text ?? ""));
    head = next;
  }
  finish();
  return pending;
}

interface RecoveryPorts {
  avatar: string;
  flush: () => void;
  send: (frame: DataWittyEnvelope) => void;
  current: (sid: string) => SessionRecord | undefined;
  generation: (sid: string) => number;
  update: (sid: string, fn: (s: SessionRecord) => SessionRecord) => void;
  visible: (sid: string) => boolean;
}

// One owner per subscription. Stale reads cannot mutate another tab, epoch or retry.
// 每次订阅持有独立状态，迟到的读取不能覆盖其他标签、代次或重试。
export function observeDelivery(ports: RecoveryPorts) {
  const flights = new Map<string, Delivery>();
  const running = new Set<string>();
  const frames = new Set<number>();
  const timers = new Map<number, () => void>();
  let disposed = false,
    checking = false,
    failures = 0,
    lastQuery = 0;
  function later(fn: () => void) {
    const raf = requestAnimationFrame(() => {
      frames.delete(raf);
      if (!disposed) fn();
    });
    frames.add(raf);
  }
  function wait(ms: number) {
    return new Promise<void>((resolve) => {
      const tid = window.setTimeout(() => {
        timers.delete(tid);
        resolve();
      }, ms);
      timers.set(tid, resolve);
    });
  }
  function mark(d: Delivery, failed = false) {
    if (disposed) return;
    flights.set(d.streamId, d);
    refreshTimer();
    ports.update(d.sid, (s) =>
      s.desktopStream &&
      s.desktopStream !== d.streamId &&
      !s.messages.some((m) => m.desktopStream === d.streamId) &&
      (s.activeTurnId !== undefined || (s.turnCount ?? 0) >= d.turnSeq)
        ? s
        : {
            ...s,
            streamSync: { id: d.streamId, failed },
            desktopStream: s.messages.some((m) => m.desktopStream === d.streamId)
              ? s.desktopStream
              : d.streamId,
          },
    );
  }
  function valid(d: Delivery, generation: number) {
    if (disposed || ports.generation(d.sid) !== generation) return false;
    const s = ports.current(d.sid);
    if (!s || !sameExecution(flights.get(d.streamId) ?? d, d)) return false;
    if (s.activeTurnId === d.turnId && s.execution && s.execution.epoch !== d.epoch) return false;
    return s.desktopStream === d.streamId || s.messages.some((m) => m.desktopStream === d.streamId);
  }
  async function repair(d: Delivery) {
    if (running.has(d.streamId) || d.end?.committed === false || disposed) return;
    const gen = ports.generation(d.sid);
    mark(d);
    running.add(d.streamId);
    const measure = metrics();
    if (measure) {
      measure.repairs++;
      measure.repairAt = Date.now();
    }
    try {
      for (const ms of [0, 100, 300, 900]) {
        if (ms) await wait(ms);
        if (disposed || ports.generation(d.sid) !== gen) return;
        try {
          const page = await desktopApi.session.loadPageBefore({
            sid: d.sid,
            beforeTurnSeq: d.turnSeq === 0xffffffff ? 0 : d.turnSeq + 1,
            pageSize: 1,
          });
          if (!valid(d, gen)) return;
          const turn = page.turns?.find((t) => t.turnSeq === d.turnSeq);
          if (!turn) continue;
          const current = ports.current(d.sid)!;
          const fixed = restoreAssistant(current, d, turn, ports.avatar);
          if (fixed === current) continue;
          if (receiver.pending(d.sid)?.streamId === d.streamId) receiver.forget(d.sid);
          if (current.desktopStream === d.streamId) clearLiveTurnTelemetry(d.sid);
          if (measure) measure.checkedAt = Date.now();
          ports.update(d.sid, (s) =>
            ports.generation(d.sid) !== gen
              ? s
              : s === current
                ? fixed
                : restoreAssistant(s, d, turn, ports.avatar),
          );
          flights.delete(d.streamId);
          return;
        } catch {
          /* A transient page read is retried only for this execution. */
        }
      }
      if (valid(d, gen)) mark(d, true);
    } finally {
      running.delete(d.streamId);
      refreshTimer();
    }
  }
  function terminal(d: Delivery, broken: boolean) {
    ports.flush();
    if (!d.end?.committed) {
      flights.delete(d.streamId);
      refreshTimer();
      ports.update(d.sid, (s) => (s.streamSync?.id === d.streamId ? { ...s, streamSync: undefined } : s));
      return;
    }
    if (broken) {
      void repair(d);
      return;
    }
    // Verify a committed render after two paints, without reading the entire DOM.
    // 两帧后按消息身份核对提交，不扫描整个 DOM。
    const gen = ports.generation(d.sid);
    const verify = (retry: boolean) => {
      if (disposed || ports.generation(d.sid) !== gen) return;
      const s = ports.current(d.sid);
      if (!s || s.desktopStream !== d.streamId) return;
      const message = s.messages
        .slice()
        .reverse()
        .find((m) => m.desktopStream === d.streamId && m.role === "assistant");
      const bytes = (d.end?.textBytes ?? 0) + (d.end?.reasonBytes ?? 0);
      const settled =
        s.lastRenderedStream === d.streamId &&
        (s.appliedBytes ?? 0) === bytes &&
        (!bytes || (message && !message.streaming && message.deliveryNo === d.deliveryNo));
      let rendered = true;
      if (ports.visible(d.sid) && message) {
        const node = document.querySelector(
          '[data-stream-id="' +
            CSS.escape(d.streamId) +
            '"][data-stream-message="' +
            CSS.escape(message.id) +
            '"][data-stream-no="' +
            d.deliveryNo +
            '"][data-stream-display="settled"]',
        );
        const cursors = node?.querySelectorAll("[data-revealed]");
        const tail = cursors?.[cursors.length - 1];
        const lastText = message.blocks?.filter((b) => b.kind === "text" && b.content).at(-1);
        const expected = lastText?.kind === "text" ? lastText.content.length : message.content.length;
        rendered =
          !!node && (!expected || (!!tail && Number(tail.getAttribute("data-revealed")) === expected));
      }
      if (settled && rendered) {
        if (s.streamSync?.id === d.streamId)
          ports.update(d.sid, (cur) => ({ ...cur, streamSync: undefined }));
        if (!receiver.pending(d.sid)) clearLiveTurnTelemetry(d.sid);
        flights.delete(d.streamId);
        return;
      }
      if (retry) {
        void repair(d);
        return;
      }
      ports.update(d.sid, (cur) => ({ ...cur, renderGeneration: (cur.renderGeneration ?? 0) + 1 }));
      later(() => later(() => verify(true)));
    };
    later(() => later(() => verify(false)));
  }
  const receiver = new StreamDelivery(
    ports.send,
    (d) => {
      ports.flush();
      mark(d);
    },
    terminal,
  );
  const check = async (force = false) => {
    if (
      disposed ||
      checking ||
      document.hidden ||
      (!force && (failures >= 3 || Date.now() - lastQuery < 2000))
    )
      return;
    const missing = force ? receiver.silent(Infinity) : receiver.silent();
    const targets = [...missing, ...[...flights.values()].filter((d) => !d.end)];
    if (!targets.length) return;
    checking = true;
    lastQuery = Date.now();
    try {
      const list = await desktopApi.session.listCatalog({ includeArchived: true, limit: 1000 });
      if (disposed) return;
      failures = 0;
      for (const d of targets) {
        const item = list.find((i) => i.id === d.sid);
        const last = item?.lastDelivery;
        const pending = receiver.pending(d.sid);
        const matching = pending && sameExecution(d, pending);
        if (last?.end && sameExecution(d, last)) {
          if (matching) receiver.reconcile(last);
          else if (flights.has(d.streamId)) terminal(last, true);
        } else if (
          item &&
          item.turnCount >= d.turnSeq &&
          item.runState !== "working" &&
          item.runState !== "asking" &&
          (!last || last.turnSeq > d.turnSeq) &&
          (matching || flights.has(d.streamId)) &&
          (force || !ports.current(d.sid)?.streamSync?.failed)
        ) {
          // A missing or superseded watermark is only a reason to check the exact record.
          // 水位缺失或被下一轮替换时，只有目标轮的 completed 记录能证明已提交。
          void repair(d);
        }
      }
    } catch {
      if (++failures >= 3) for (const d of targets) mark(d, true);
    } finally {
      checking = false;
      refreshTimer();
    }
  };
  let timer: number | undefined;
  function refreshTimer() {
    const needed =
      !disposed &&
      !document.hidden &&
      failures < 3 &&
      (receiver.silent(Infinity).length > 0 || [...flights.values()].some((d) => !d.end));
    if (!needed) {
      if (timer !== undefined) window.clearInterval(timer);
      timer = undefined;
    } else if (timer === undefined) timer = window.setInterval(() => void check(), 1000);
  }
  receiver.onActivity = refreshTimer;
  const reset = () => {
    failures = 0;
    refreshTimer();
    void check(true);
  };
  const retry = (e: Event) => {
    const d = flights.get((e as CustomEvent<string>).detail);
    if (d?.end?.committed) void repair(d);
    else reset();
  };
  const forget = (e: Event) => {
    const sid = (e as CustomEvent<string>).detail;
    receiver.forget(sid);
    clearLiveTurnTelemetry(sid);
    for (const [key, d] of flights) if (d.sid === sid) flights.delete(key);
    refreshTimer();
  };
  window.addEventListener("ww:forget-stream", forget);
  window.addEventListener("ww:read-stream", retry);
  document.addEventListener("visibilitychange", reset);
  return {
    receiver,
    reset,
    close() {
      disposed = true;
      receiver.dispose();
      window.removeEventListener("ww:forget-stream", forget);
      window.removeEventListener("ww:read-stream", retry);
      document.removeEventListener("visibilitychange", reset);
      if (timer !== undefined) window.clearInterval(timer);
      for (const f of frames) cancelAnimationFrame(f);
      for (const [id, resolve] of timers) {
        clearTimeout(id);
        resolve();
      }
      flights.clear();
      frames.clear();
      timers.clear();
      running.clear();
    },
  };
}
