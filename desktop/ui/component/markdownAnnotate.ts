// Pure DOM Markdown selection anchoring and cross-node <mark data-comment-id> highlight engine (P3-5).
// Uses Range offsets relative to the container start so repeated phrases disambiguate accurately,
// and flattens text nodes so selections crossing <strong>/<em>/<code>/<a>/paragraphs highlight cleanly.

export interface MarkdownInlineComment {
  id: string;
  quote: string;
  prefix: string;
  suffix: string;
  comment: string;
}

export interface SelectionAnchor {
  quote: string;
  prefix: string;
  suffix: string;
}

const ANCHOR_CONTEXT_LEN = 32;

function collapseInlineWhitespace(s: string): string {
  return s.replace(/\s+/g, " ");
}

// Compute exact character offset of (container, offset) within root's flattened textContent,
// returning real prefix/quote/suffix anchored at the actual selection position (never blind indexOf).
export function extractSelectionAnchor(root: Element, range: Range): SelectionAnchor | null {
  if (!root || !range || range.collapsed) return null;
  if (!root.contains(range.commonAncestorContainer)) return null;
  const doc = root.ownerDocument;
  if (!doc) return null;

  const rawQuote = range.toString();
  const quote = rawQuote.trim();
  if (!quote || quote.length < 2) return null;

  const preRange = doc.createRange();
  preRange.selectNodeContents(root);
  preRange.setEnd(range.startContainer, range.startOffset);
  const leadingTrim = rawQuote.length - rawQuote.trimStart().length;
  const startCharOffset = preRange.toString().length + leadingTrim;

  const fullText = root.textContent ?? "";
  const endCharOffset = Math.min(fullText.length, startCharOffset + quote.length);

  const prefix = collapseInlineWhitespace(
    fullText.slice(Math.max(0, startCharOffset - ANCHOR_CONTEXT_LEN), startCharOffset),
  );
  const suffix = collapseInlineWhitespace(
    fullText.slice(endCharOffset, Math.min(fullText.length, endCharOffset + ANCHOR_CONTEXT_LEN)),
  );
  return { quote, prefix, suffix };
}

interface TextSegment {
  node: Text;
  start: number;
  end: number;
}

function collectTextStream(inert: Document, root: Element): { fullText: string; segments: TextSegment[] } {
  const showText = typeof NodeFilter !== "undefined" ? NodeFilter.SHOW_TEXT : 4;
  const walker = inert.createTreeWalker(root, showText);
  const segments: TextSegment[] = [];
  let fullText = "";
  let node: Node | null;
  while ((node = walker.nextNode())) {
    const parent = node.parentElement;
    if (!parent) continue;
    const text = node.nodeValue ?? "";
    if (!text) continue;
    const start = fullText.length;
    fullText += text;
    segments.push({ node: node as Text, start, end: fullText.length });
  }
  return { fullText, segments };
}

// Locate the best match of (prefix, quote, suffix) inside fullText (ignoring whitespace variations in context).
function findAnchoredSpan(
  fullText: string,
  item: MarkdownInlineComment,
): { start: number; end: number } | null {
  const q = item.quote.trim();
  if (!q) return null;

  const candidates: number[] = [];
  let from = 0;
  while (from <= fullText.length - q.length) {
    const idx = fullText.indexOf(q, from);
    if (idx < 0) break;
    candidates.push(idx);
    from = idx + 1;
  }

  // Also support cross-paragraph/whitespace-normalized quote fallback when exact substring misses.
  if (candidates.length === 0) {
    const normTokens = q.split(/\s+/).filter(Boolean);
    if (normTokens.length === 0) return null;
    const escaped = normTokens.map((tok) => tok.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
    const re = new RegExp(escaped.join("\\s+"), "g");
    let bestSpan: { start: number; end: number; score: number } | null = null;
    let m: RegExpExecArray | null;
    while ((m = re.exec(fullText)) !== null) {
      const start = m.index;
      const end = start + m[0].length;
      const score = scoreContextMatch(fullText, start, end, item.prefix, item.suffix);
      if (!bestSpan || score > bestSpan.score) {
        bestSpan = { start, end, score };
      }
    }
    return bestSpan ? { start: bestSpan.start, end: bestSpan.end } : null;
  }

  if (candidates.length === 1) {
    return { start: candidates[0], end: candidates[0] + q.length };
  }

  let bestIdx = candidates[0];
  let bestScore = -1;
  for (const idx of candidates) {
    const score = scoreContextMatch(fullText, idx, idx + q.length, item.prefix, item.suffix);
    if (score > bestScore) {
      bestScore = score;
      bestIdx = idx;
    }
  }
  return { start: bestIdx, end: bestIdx + q.length };
}

function scoreContextMatch(
  fullText: string,
  start: number,
  end: number,
  wantPrefix: string,
  wantSuffix: string,
): number {
  let score = 0;
  const normWantPre = collapseInlineWhitespace(wantPrefix || "").trim();
  const normWantSuf = collapseInlineWhitespace(wantSuffix || "").trim();
  if (normWantPre) {
    const actualPre = collapseInlineWhitespace(
      fullText.slice(Math.max(0, start - Math.max(ANCHOR_CONTEXT_LEN, normWantPre.length + 12)), start),
    ).trim();
    if (actualPre.endsWith(normWantPre)) {
      score += normWantPre.length * 2 + 20;
    } else {
      // Count matching trailing characters from the anchor boundary outward.
      let k = 0;
      while (
        k < actualPre.length &&
        k < normWantPre.length &&
        actualPre[actualPre.length - 1 - k] === normWantPre[normWantPre.length - 1 - k]
      ) {
        k++;
      }
      score += k;
    }
  }
  if (normWantSuf) {
    const actualSuf = collapseInlineWhitespace(
      fullText.slice(end, Math.min(fullText.length, end + Math.max(ANCHOR_CONTEXT_LEN, normWantSuf.length + 12))),
    ).trim();
    if (actualSuf.startsWith(normWantSuf)) {
      score += normWantSuf.length * 2 + 20;
    } else {
      let k = 0;
      while (k < actualSuf.length && k < normWantSuf.length && actualSuf[k] === normWantSuf[k]) {
        k++;
      }
      score += k;
    }
  }
  return score;
}

// Wrap every intersecting text node segment across inline/block boundaries in <mark data-comment-id="...">.
export function applyCommentHighlights(safeHtml: string, comments: MarkdownInlineComment[]): string {
  if (!safeHtml || comments.length === 0 || typeof document === "undefined") {
    return safeHtml;
  }
  const inert = document.implementation.createHTMLDocument("");
  const root = inert.createElement("div");
  root.innerHTML = safeHtml;

  for (const item of comments) {
    const { fullText, segments } = collectTextStream(inert, root);
    const span = findAnchoredSpan(fullText, item);
    if (!span || span.end <= span.start) continue;

    // Collect intersecting text segments first so DOM mutations don't invalidate traversal.
    const hits = segments.filter((seg) => seg.end > span.start && seg.start < span.end);
    for (const seg of hits) {
      const parent = seg.node.parentElement;
      if (!parent || parent.closest("mark")) continue;
      const text = seg.node.nodeValue ?? "";
      const localStart = Math.max(0, span.start - seg.start);
      const localEnd = Math.min(text.length, span.end - seg.start);
      if (localEnd <= localStart) continue;

      const before = text.slice(0, localStart);
      const match = text.slice(localStart, localEnd);
      const after = text.slice(localEnd);
      const frag = inert.createDocumentFragment();
      if (before) frag.appendChild(inert.createTextNode(before));
      const mark = inert.createElement("mark");
      mark.setAttribute("data-comment-id", item.id);
      mark.className = "rounded px-0.5 text-inherit";
      mark.textContent = match;
      frag.appendChild(mark);
      if (after) frag.appendChild(inert.createTextNode(after));
      parent.replaceChild(frag, seg.node);
    }
  }
  return root.innerHTML;
}
