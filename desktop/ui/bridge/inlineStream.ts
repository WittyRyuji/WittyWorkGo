// Scan only incoming code units. Delimiters, never the whole step, cross calls.
// 只扫描新增字符。跨帧保留定界符状态，不重读历史。
import type { InlineThinkSegment } from "./activityExtractor";

const starts = ["<think>", "<thinking>", "<thought>"];
export class InlineStream {
  readonly segments: InlineThinkSegment[] = [];
  consumed = 0;
  scanned = 0;
  peakPending = 0;
  private closing = "";
  private tag = "";
  private padding = "";
  private indent = 0;
  private inline = 0;
  private fence = "";
  private length = 0;
  private header = false;
  private candidateClose = false;
  private repeat = "";
  private count = 0;

  private append(s: string) {
    if (!s) return;
    const last = this.segments.at(-1);
    if (last?.kind === "thought" && last.open) {
      if (!last.content) s = s.trimStart();
      const chunk = s.trimEnd();
      if (chunk) {
        last.content += this.padding + chunk;
        this.padding = s.slice(chunk.length);
      } else if (last.content) this.padding += s;
    } else if (last?.kind === "text") last.content += s;
    else this.segments.push({ kind: "text", content: s });
  }

  private delimiter() {
    const ch = this.repeat,
      n = this.count;
    this.repeat = "";
    this.count = 0;
    if (this.inline) {
      if (ch === "`" && this.inline === n) this.inline = 0;
    } else if (this.indent <= 3 && n >= 3) {
      if (!this.fence) {
        this.fence = ch;
        this.length = n;
        this.header = ch === "`";
      } else this.candidateClose = ch === this.fence && n >= this.length;
    } else if (ch === "`" && !this.fence) this.inline = n;
    this.indent = 4;
  }

  push(input: string): InlineThinkSegment[] {
    this.consumed += input.length;
    const special = /[<`~\n]/g;
    let i = 0;
    while (i < input.length) {
      const ch = input[i]!;
      if (this.tag) {
        const match = (this.tag + ch).toLowerCase();
        const choices = this.closing ? [this.closing] : starts;
        if (choices.includes(match)) {
          if (this.closing) {
            const last = this.segments.at(-1)!;
            if (last.kind === "thought") last.open = false;
            if (!last.content) this.segments.pop();
            this.closing = this.padding = "";
          } else {
            this.closing = "</" + match.slice(1);
            this.segments.push({ kind: "thought", content: "", open: true });
          }
          this.tag = "";
          this.indent = 4;
          this.scanned++;
          i++;
          continue;
        }
        if (choices.some((t) => t.startsWith(match))) {
          this.tag += ch;
          this.peakPending = Math.max(this.peakPending, this.tag.length);
          this.scanned++;
          i++;
          continue;
        }
        this.append(this.tag);
        this.tag = "";
        this.indent = 4;
      }
      if (this.repeat && ch !== this.repeat) this.delimiter();
      if (!this.closing && (ch === "`" || ch === "~")) {
        if (ch === "`" && this.header) {
          // A tick inside a backtick fence info line makes it an inline span.
          // 反引号围栏信息行再次遇到反引号时退回行内代码。
          this.fence = "";
          this.header = false;
          this.inline = this.length;
        }
        this.candidateClose = false;
        this.repeat = ch;
        const start = i++;
        while (input[i] === ch) i++;
        this.count += i - start;
        this.scanned += i - start;
        this.append(input.slice(start, i));
      } else if (ch === "<" && !this.inline && !this.fence) {
        this.tag = "<";
        this.scanned++;
        i++;
      } else if (ch === "\n") {
        if (this.candidateClose) this.fence = "";
        this.header = this.candidateClose = false;
        this.indent = 0;
        this.append(ch);
        this.scanned++;
        i++;
      } else {
        special.lastIndex = i + 1;
        const end = special.exec(input)?.index ?? input.length;
        const part = input.slice(i, end);
        if (this.indent <= 3) this.indent = /^ {1,3}$/.test(part) ? this.indent + part.length : 4;
        if (this.candidateClose && part.trim()) this.candidateClose = false;
        this.append(part);
        this.scanned += end - i;
        i = end;
      }
    }
    // A partial delimiter is provisional visible text, never permanent scanner input.
    // 未完整的标签临时按原文投影，不写回已解析前缀。
    if (!this.tag) return this.segments;
    const segs = this.segments.slice();
    const tail = segs.at(-1);
    if (tail && (tail.kind === "text" || tail.open))
      segs[segs.length - 1] = { ...tail, content: tail.content + this.padding + this.tag };
    else segs.push({ kind: "text", content: this.tag });
    return segs;
  }
}
