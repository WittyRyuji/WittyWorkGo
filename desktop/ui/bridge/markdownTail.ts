// Seal independent Markdown paragraphs or literal lines. Never split a surrogate pair.
// 按独立段落或纯文本行封闭展示片段，切点不能拆分代理对。
export interface MarkdownPart {
  start: number;
  text: string;
  mode: "plain" | "markdown" | "fragment" | "code" | "table" | "ul" | "ol";
}
export const segmentSize = 16 * 1024;

export function safeBoundary(value: string, offset: number) {
  if (
    offset > 0 &&
    offset < value.length &&
    (/[\uD800-\uDBFF]/.test(value[offset - 1]!) || (value[offset - 1] === "\r" && value[offset] === "\n"))
  )
    return offset - 1;
  return offset;
}

// Source text is append-only for one keyed live block. A replacement starts a new cursor.
// 同一活动块只追加，替换内容时创建新游标。
export class MarkdownTail {
  parts: MarkdownPart[] = [];
  offset = 0;
  private line = 0;
  private scanned = 0;
  private fence = false;
  private series: MarkdownPart["mode"] | undefined = undefined;
  private candidate = -1;
  private simple = true;
  private ambiguous = false;
  private witness = "";
  private seal(text: string, end: number, mode: MarkdownPart["mode"]) {
    this.parts.push({ start: this.offset, text: text.slice(this.offset, end), mode });
    this.offset = end;
  }
  update(text: string, streaming: boolean) {
    if (
      text.length < this.scanned ||
      this.witness !== text.slice(Math.max(0, this.scanned - 64), this.scanned)
    ) {
      return Object.assign(this, new MarkdownTail()).scan(text, streaming);
    }
    return this.scan(text, streaming);
  }
  private scan(text: string, streaming: boolean) {
    for (let i = this.scanned; i < text.length;) {
      const pos = text.indexOf("\n", i);
      const end = pos < 0 ? text.length : pos;
      const added = text.slice(i, end);
      if (/[`*~[|]/.test(added)) this.ambiguous = true;
      if (pos < 0) break;
      const line = text.slice(this.line, end);
      const ticks = /^\s*```/.test(line);
      const list = /^\s*[-*•]\s+/.test(line) ? "ul" : /^\s*\d+\.\s+/.test(line) ? "ol" : undefined;
      if (!this.fence) {
        const divider = this.candidate >= 0 && /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(line);
        if (this.series && (this.series === "table" ? !line.includes("|") : list !== this.series)) {
          this.seal(text, this.line, this.series);
          this.series = undefined;
          this.simple = true;
        }
        if (!this.series && (ticks || list || divider)) {
          const boundary = divider ? this.candidate : this.line;
          if (boundary > this.offset) this.seal(text, boundary, "markdown");
          this.series = ticks ? "code" : divider ? "table" : list;
        }
        this.candidate = line.includes("|") && !this.series ? this.line : -1;
      }
      if (ticks) {
        this.fence = !this.fence;
        if (!this.fence) {
          this.seal(text, end + 1, "markdown");
          this.series = undefined;
          this.line = i = end + 1;
          this.ambiguous = false;
          this.simple = true;
          continue;
        }
      }
      const empty = !line.trim();
      if (this.ambiguous || /^\s*(?:>|#{1,3}\s|[-•]\s|\d+\.\s|[-_]{3,}\s*$)/.test(line)) this.simple = false;
      if (!this.fence && empty) {
        this.seal(text, end + 1, "markdown");
        this.simple = true;
      } else if (!this.fence && this.simple && end + 1 - this.offset >= segmentSize) {
        this.seal(text, end + 1, "plain");
      }
      this.ambiguous = false;
      this.line = i = end + 1;
    }
    this.scanned = text.length;
    this.witness = text.slice(-64);
    // Long syntax units remain escaped until closure. The normal renderer alone creates URLs.
    // 未封闭的超长语法单元临时按纯文本展示，链接仍由原渲染器校验。
    const result = this.parts.slice();
    let start = this.offset;
    if (streaming && this.series && text.length - start > segmentSize) {
      result.push({ start, text: text.slice(start), mode: this.series });
      return result;
    }
    if (streaming && text.length - start > segmentSize) {
      while (text.length - start > segmentSize) {
        const stop = safeBoundary(text, start + segmentSize);
        result.push({ start, text: text.slice(start, stop), mode: "fragment" });
        start = stop;
      }
    }
    if (start < text.length)
      result.push({ start, text: text.slice(start), mode: start > this.offset ? "fragment" : "markdown" });
    return result;
  }
}
