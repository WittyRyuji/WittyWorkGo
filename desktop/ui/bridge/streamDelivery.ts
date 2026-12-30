// A source seq can skip after coalescing. Only the Desktop delivery number is contiguous.
// 合帧后的源序号可以跳跃，仅使用桌面投递序号检查完整性。
import type { DataWittyEnvelope } from "./events";

export interface Delivery {
  version: number;
  sid: string;
  turnSeq: number;
  turnId: string;
  epoch: number;
  streamId: string;
  deliveryNo: number;
  issuedMs?: number;
  end?: { committed: boolean; textBytes: number; reasonBytes: number; textCRC: number; reasonCRC: number };
}

export interface DataPart {
  sid: string;
  group: string;
  delivery?: Delivery;
  partIndex: number;
  partCount: number;
  totalBytes: number;
  data: string;
}

export interface StreamMetrics {
  backlog: number;
  scanned: number;
  parseMs: number;
  maxLayouts: number;
  layoutMs: number;
  repairs: number;
  markdownChars?: number;
  repairAt?: number;
  checkedAt?: number;
  received?: number[][];
  parsed?: number[][];
  gaps?: number[];
}

declare global {
  interface Window {
    __wwStreamMetrics?: StreamMetrics;
  }
}

// Instrumentation allocates no event history and is enabled by the local replay harness only.
// 仅本机回放夹具开启计量，不收集正文或保存事件历史。
export function metrics() {
  return typeof window === "undefined" ? undefined : window.__wwStreamMetrics;
}

const crcTable = Uint32Array.from({ length: 256 }, (_, n) => {
  for (let i = 0; i < 8; i++) n = (n >>> 1) ^ (n & 1 ? 0xedb88320 : 0);
  return n;
});
const utf8 = new TextEncoder();

// CRC is used only to compare ordered delivery of presentation bytes.
// CRC 仅核对展示字节的到达顺序与内容。
export function updateCRC(prior: number, bytes: Uint8Array): number {
  let crc = ~prior;
  for (let i = 0; i < bytes.length; i++) crc = crcTable[(crc ^ bytes[i]!) & 255]! ^ (crc >>> 8);
  return ~crc >>> 0;
}

const valid = (d: Delivery) =>
  d.version === 1 &&
  !!d.sid &&
  !!d.turnId &&
  !!d.streamId &&
  [d.turnSeq, d.epoch, d.deliveryNo].every((v) => Number.isSafeInteger(v) && v > 0);
export const sameExecution = (a: Delivery, b: Delivery) =>
  a.sid === b.sid &&
  a.turnId === b.turnId &&
  a.turnSeq === b.turnSeq &&
  a.epoch === b.epoch &&
  a.streamId === b.streamId;

type Timer = ReturnType<typeof setTimeout>;
type Group = { head: DataPart; parts: Map<number, Uint8Array>; bytes: number; timer: Timer };
interface Flight {
  id: Delivery;
  seq: number;
  since: number;
  broken: boolean;
  textBytes: number;
  reasonBytes: number;
  textCRC: number;
  reasonCRC: number;
  seen: Map<number, number>;
  waiting: Map<number, DataWittyEnvelope>;
  bytes: number;
  gap?: Timer;
}
const maxEvent = 16 << 20;
const maxOutOfOrder = 1 << 20;

// Reassembly is isolated from React. No callbacks are posted after disposal.
// 重组和 React 更新隔离，销毁后不再投递异步结果。
export class StreamDelivery {
  private groups = new Map<string, Group>();
  private flows = new Map<string, Flight>();
  private retired = new Map<string, number>();
  private stopped = false;
  onActivity?: () => void;

  private readonly sink: (e: DataWittyEnvelope) => void;
  private readonly gap: (d: Delivery) => void;
  private readonly terminal: (d: Delivery, needsRepair: boolean) => void;
  constructor(
    sink: (e: DataWittyEnvelope) => void,
    gap: (d: Delivery) => void,
    terminal: (d: Delivery, needsRepair: boolean) => void,
  ) {
    this.sink = sink;
    this.gap = gap;
    this.terminal = terminal;
  }

  dispose() {
    this.stopped = true;
    this.onActivity = undefined;
    for (const group of this.groups.values()) clearTimeout(group.timer);
    for (const flow of this.flows.values()) clearTimeout(flow.gap);
    this.flows.clear();
    this.groups.clear();
    this.retired.clear();
  }

  private drop(key: string) {
    const g = this.groups.get(key);
    if (g) clearTimeout(g.timer);
    this.groups.delete(key);
  }

  private release(id: Delivery) {
    for (const [key, g] of this.groups) if (g.head.delivery?.streamId === id.streamId) this.drop(key);
    const f = this.flows.get(id.sid);
    if (f && sameExecution(id, f.id)) {
      clearTimeout(f.gap);
      this.flows.delete(id.sid);
      this.onActivity?.();
    }
    this.retired.set(id.streamId, id.deliveryNo);
    if (this.retired.size > 512) this.retired.delete(this.retired.keys().next().value!);
  }

  forget(sid: string) {
    const f = this.flows.get(sid);
    if (f) this.release(f.id);
    for (const [key, g] of this.groups) if (g.head.sid === sid) this.drop(key);
  }

  // Reserve one sequential assembly. Incomplete future groups and complete waiting
  // events share the same count and byte limit, including their declared remainder.
  // 仅顺序接收的事件可独占组装空间，乱序分片以声明总长与整帧共享数量和字节上限。
  private room(sid: string, bytes: number, sequential = false) {
    const f = this.flows.get(sid);
    const next = (f?.seq ?? 0) + 1;
    let count = f?.waiting.size ?? 0;
    let reserved = f?.bytes ?? 0;
    for (const group of this.groups.values()) {
      const head = group.head;
      if (head.sid !== sid) continue;
      if (!head.delivery || head.delivery.deliveryNo === next) {
        if (sequential) return false;
        continue;
      }
      count++;
      reserved += head.totalBytes;
    }
    return sequential || (count < 64 && bytes + reserved <= maxOutOfOrder);
  }

  private invalidate(d?: Delivery) {
    if (!d || !valid(d) || this.retired.has(d.streamId)) return;
    const f = this.flows.get(d.sid);
    if (f && !sameExecution(d, f.id)) return;
    for (const [key, g] of this.groups) if (g.head.delivery?.streamId === d.streamId) this.drop(key);
    if (f && !f.broken) {
      f.broken = true;
      metrics()?.gaps?.push(d.deliveryNo);
      clearTimeout(f.gap);
      const pending = [...f.waiting.values()].sort((a, b) => a.delivery!.deliveryNo - b.delivery!.deliveryNo);
      f.waiting.clear();
      f.bytes = 0;
      this.gap(d);
      for (const v of pending) this.receive(v);
    } else if (!f) this.gap(d);
  }

  fragment(part: DataPart) {
    if (this.stopped || !part) return;
    const { sid, group, partIndex: i, partCount: n, totalBytes: total, delivery: d } = part;
    if (d && this.retired.has(d.streamId)) return;
    const key = sid + "/" + group;
    const reject = () => {
      this.drop(key);
      this.invalidate(d);
    };
    if (
      typeof group !== "string" ||
      !group ||
      group.length > 96 ||
      !sid ||
      !Number.isInteger(i) ||
      !Number.isInteger(n) ||
      !Number.isInteger(total) ||
      n < 1 ||
      n > Math.ceil(maxEvent / 240) ||
      i < 0 ||
      i >= n ||
      total < n ||
      total > maxEvent ||
      n * 3840 < total ||
      typeof part.data !== "string" ||
      part.data.length > 5120 ||
      (d && (!valid(d) || sid !== d.sid))
    )
      return reject();
    const active = this.flows.get(sid);
    if (d && active && sameExecution(d, active.id) && d.deliveryNo <= active.seq) {
      this.drop(key);
      return;
    }
    let g = this.groups.get(key);
    if (!g) {
      const sequential = !d || d.deliveryNo === (active?.seq ?? 0) + 1;
      if (!this.room(sid, total, sequential)) return reject();
      const timer = setTimeout(reject, 250);
      g = { head: part, parts: new Map(), bytes: 0, timer };
      this.groups.set(key, g);
    }
    const first = g.head;
    if (
      first.partCount !== n ||
      first.totalBytes !== total ||
      first.delivery?.deliveryNo !== d?.deliveryNo ||
      (d && (!first.delivery || !sameExecution(d, first.delivery)))
    )
      return reject();
    let block: Uint8Array;
    try {
      const data = atob(part.data);
      if (!data.length || data.length > 3840) return reject();
      block = new Uint8Array(data.length);
      for (let j = 0; j < data.length; j++) block[j] = data.charCodeAt(j);
    } catch {
      return reject();
    }
    const prev = g.parts.get(i);
    if (prev) {
      if (prev.length !== block.length || !prev.every((byte, j) => byte === block[j])) reject();
      return;
    }
    if ((g.bytes += block.length) > total) return reject();
    g.parts.set(i, block);
    if (g.parts.size !== n) return;
    this.drop(key);
    if (g.bytes !== total) return reject();
    const bytes = new Uint8Array(total);
    let pos = 0;
    for (let j = 0; j < n; j++) {
      const b = g.parts.get(j)!;
      bytes.set(b, pos);
      pos += b.length;
    }
    let event: DataWittyEnvelope;
    try {
      event = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
    } catch {
      return reject();
    }
    if (
      !event ||
      event.sid !== sid ||
      !Number.isInteger(event.kind) ||
      event.delivery?.deliveryNo !== d?.deliveryNo ||
      (d && (!event.delivery || !sameExecution(d, event.delivery)))
    )
      return reject();
    this.receive(event);
  }

  receive(event: DataWittyEnvelope) {
    if (this.stopped) return;
    const d = event.delivery;
    if (!d) {
      this.sink(event);
      return;
    }
    if (!valid(d) || d.sid !== event.sid || this.retired.has(d.streamId)) return;
    let f = this.flows.get(d.sid);
    if (f && !sameExecution(d, f.id)) {
      if (d.turnSeq < f.id.turnSeq || (d.turnId === f.id.turnId && d.epoch <= f.id.epoch)) return;
      if (d.deliveryNo !== 1 || event.kind !== 2004) return;
      this.invalidate(f.id);
      this.release(f.id);
      f = undefined;
    }
    if (!f) {
      f = {
        id: d,
        seq: 0,
        since: Date.now(),
        broken: false,
        seen: new Map(),
        waiting: new Map(),
        bytes: 0,
        textCRC: 0,
        reasonCRC: 0,
        textBytes: 0,
        reasonBytes: 0,
      };
      this.flows.set(d.sid, f);
      this.onActivity?.();
    }
    if (d.deliveryNo <= f.seq) {
      const prior = f.seen.get(d.deliveryNo);
      if (prior !== undefined && prior !== this.digest(event)) this.invalidate(d);
      return;
    }
    if (!f.broken && d.deliveryNo > f.seq + 1) {
      const pending = f.waiting.get(d.deliveryNo);
      if (pending) {
        if (JSON.stringify(pending) !== JSON.stringify(event)) this.invalidate(d);
        return;
      }
      const size = utf8.encode(JSON.stringify(event)).length;
      if (this.room(d.sid, size)) {
        f.bytes += size;
        f.waiting.set(d.deliveryNo, event);
        f.gap ??= setTimeout(() => this.invalidate(d), 250);
        return;
      }
      this.invalidate(d);
      if (this.retired.has(d.streamId) || d.deliveryNo <= f.seq) return;
    }
    this.apply(f, event, d);
    while (f.waiting.has(f.seq + 1) && !this.retired.has(d.streamId)) {
      const next = f.waiting.get(f.seq + 1)!;
      f.waiting.delete(f.seq + 1);
      f.bytes -= utf8.encode(JSON.stringify(next)).length;
      this.apply(f, next, next.delivery!);
    }
    if (!f.waiting.size) {
      clearTimeout(f.gap);
      f.gap = undefined;
    }
  }

  private digest(event: DataWittyEnvelope) {
    return updateCRC(0, utf8.encode(JSON.stringify(event)));
  }

  private apply(f: Flight, event: DataWittyEnvelope, d: Delivery) {
    f.seq = d.deliveryNo;
    f.since = Date.now();
    f.seen.set(f.seq, this.digest(event));
    if (f.seen.size > 64) f.seen.delete(f.seen.keys().next().value!);
    metrics()?.received?.push([d.deliveryNo, event.kind, d.issuedMs ?? 0, f.since]);
    const isText = event.kind === 1002,
      isReason = event.kind === 1004;
    if (isText || isReason) {
      if (f.broken) return;
      const bytes = utf8.encode(String(event.payload?.Text ?? event.payload?.text ?? ""));
      if (isText) {
        f.textBytes += bytes.length;
        f.textCRC = updateCRC(f.textCRC, bytes);
      } else {
        f.reasonBytes += bytes.length;
        f.reasonCRC = updateCRC(f.reasonCRC, bytes);
      }
    }
    if (!d.end) {
      this.sink(event);
      return;
    }
    const end = d.end;
    const mismatch =
      f.broken ||
      end.textBytes !== f.textBytes ||
      end.reasonBytes !== f.reasonBytes ||
      end.textCRC !== f.textCRC ||
      end.reasonCRC !== f.reasonCRC;
    this.release(d);
    if (!end.committed || !mismatch) this.sink(event);
    this.terminal(d, mismatch);
  }

  // A catalog watermark can close a lost terminal event but never creates a new turn.
  // 目录水位只用于核对丢失的终态，不创建新回合。
  reconcile(last: Delivery) {
    if (!valid(last) || this.retired.has(last.streamId) || !last.end) return;
    const f = this.flows.get(last.sid);
    if (f && !sameExecution(f.id, last)) return;
    this.release(last);
    this.terminal(last, true);
  }

  silent(now = Date.now()) {
    return [...this.flows.values()].filter((f) => now - f.since >= 2000).map((f) => f.id);
  }

  pending(sid: string) {
    return this.flows.get(sid)?.id;
  }
}
