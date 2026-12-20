import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  Check,
  Code2,
  Copy,
  FileCode2,
  FileSpreadsheet,
  FileText,
  Film,
  Image as ImageIcon,
  Loader2,
  MessageSquarePlus,
  Presentation,
  Send,
  Trash2,
  X,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import { marked } from "marked";
import type { HElement } from "docx-preview";
import type { WorkBook, XLSX$Utils } from "xlsx";
import { desktopApi, type BinaryFileDTO } from "../bridge/client";
import type { ChatAttachment, LanguageCode, PreviewFileKind, WorkspaceFile } from "../bridge/types";
import { HighlightedSource } from "./CodeBlock";
import { handleSafeMarkdownClick, sanitizeMarkdownHtml } from "./sanitizeHtml";
import {
  applyCommentHighlights,
  extractSelectionAnchor,
  type MarkdownInlineComment,
} from "./markdownAnnotate";

interface SlideParagraph {
  text: string;
  level: number;
  bullet: boolean;
}
type SlideBlock =
  | { kind: "text"; paragraphs: SlideParagraph[] }
  | { kind: "table"; rows: string[][] }
  | { kind: "picture"; src: string; alt: string };

interface ParsedSlide {
  title: string;
  blocks: SlideBlock[];
}

const SHEET_PAGE_ROWS = 100;
const MAX_SHEET_ROWS = 2000;
const MAX_SHEET_COLS = 200;

const REL_NS = [
  "http://schemas.openxmlformats.org/officeDocument/2006/relationships",
  "http://purl.oclc.org/ooxml/officeDocument/relationships",
];
const RASTER_MIME: Record<string, string> = {
  png: "png",
  jpg: "jpeg",
  jpeg: "jpeg",
  gif: "gif",
  bmp: "bmp",
  webp: "webp",
};

function decodeBase64Bytes(b64?: string): Uint8Array {
  const clean = (b64 || "").trim();
  if (!clean) return new Uint8Array(0);
  const bin = atob(clean);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function formatByteSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(2)} MB`;
}

// ---- Sanitized Word (.docx) Parser & Shadow DOM Renderer ------------------

const HTML_NS = "http://www.w3.org/1999/xhtml";
const SVG_NS = "http://www.w3.org/2000/svg";
const MATH_NS = "http://www.w3.org/1998/Math/MathML";
const ALLOWED_HTML = new Set(
  "a article b br col colgroup del div em footer h1 h2 h3 h4 h5 h6 header i img ins li ol p section source span strong style sub sup table tbody td th thead tr u ul wbr".split(
    " ",
  ),
);
const ALLOWED_SVG = new Set("svg ellipse g image line rect foreignobject".split(" "));
const ALLOWED_MATH = new Set(
  "math mi mn mo mrow mtext msqrt mroot mfrac msup msub msubsup munderover munder mover mtable mtr mtd".split(" "),
);
const ALLOWED_BY_NS = new Map([
  [HTML_NS, ALLOWED_HTML],
  [SVG_NS, ALLOWED_SVG],
  [MATH_NS, ALLOWED_MATH],
]);
const PLAIN_ATTRS = new Set(["class", "id", "alt", "title", "colspan", "rowspan", "datetime"]);
const SVG_GEOM = new Set("width height x y x1 y1 x2 y2 rx ry cx cy".split(" "));
const DATA_IMAGE_RE = /^data:image\/(?:png|jpeg|gif|bmp|webp|svg\+xml|x-icon);base64,[\w+/=]+$/i;

function safeCssValue(val: string): boolean {
  if (/[\\\u0000-\u001f\u007f]|\/\*/.test(val)) return false;
  const rest = val.replace(/url\(\s*(?:"([^"]*)"|'([^']*)'|([^\s)]+))\s*\)/gi, (all, d, s, b) => {
    const u: string = d ?? s ?? b ?? "";
    return DATA_IMAGE_RE.test(u) ? "" : all;
  });
  return [...rest.matchAll(/([\w-]+)\(/g)].every(([, name]) =>
    /^(?:var|rgb|rgba|hsl|hsla|calc|min|max|clamp|counter|counters|rotate|scale|translate|matrix|rect|inset)$/i.test(
      name,
    ),
  );
}

function sanitizeWordTree(root: ParentNode): void {
  for (const el of Array.from(root.querySelectorAll("*"))) {
    const tag = el.localName.toLowerCase();
    const ns = el.namespaceURI ?? "";
    if (!ALLOWED_BY_NS.get(ns)?.has(tag)) {
      el.remove();
      continue;
    }
    if (tag === "style") {
      try {
        const sheet = new CSSStyleSheet();
        sheet.replaceSync(el.textContent ?? "");
        const kept: string[] = [];
        for (const rule of Array.from(sheet.cssRules)) {
          if (rule instanceof CSSStyleRule && !/\\|:host/i.test(rule.selectorText)) {
            for (const prop of Array.from(rule.style)) {
              const propVal = rule.style.getPropertyValue(prop);
              if (
                !safeCssValue(propVal) ||
                (prop.toLowerCase() === "position" && /^\s*(?:fixed|sticky)\b/i.test(propVal))
              ) {
                rule.style.removeProperty(prop);
              }
            }
            kept.push(`${rule.selectorText} { ${rule.style.cssText} }`);
          }
        }
        el.textContent = kept.join("\n");
      } catch {
        el.textContent = "";
      }
    }
    const isMedia = tag === "img" || tag === "source" || tag === "image";
    const mediaAttr = tag === "image" ? "href" : "src";
    if (isMedia && !DATA_IMAGE_RE.test(el.getAttribute(mediaAttr) ?? "")) {
      el.remove();
      continue;
    }
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (attr.namespaceURI) {
        el.removeAttributeNode(attr);
        continue;
      }
      if (tag === "a" && name === "href") {
        const v = attr.value.trim();
        if (!(v.startsWith("#") || /^(?:https?:\/\/|mailto:)/i.test(v))) {
          el.removeAttributeNode(attr);
        }
      } else if (name === "style" && (el instanceof HTMLElement || el instanceof SVGElement)) {
        for (const prop of Array.from(el.style)) {
          const propVal = el.style.getPropertyValue(prop);
          if (
            !safeCssValue(propVal) ||
            (prop.toLowerCase() === "position" && /^\s*(?:fixed|sticky)\b/i.test(propVal))
          ) {
            el.style.removeProperty(prop);
          }
        }
      } else if (
        !(
          PLAIN_ATTRS.has(name) ||
          (isMedia && name === mediaAttr) ||
          (ns === SVG_NS && (SVG_GEOM.has(name) || (["stroke", "fill", "stroke-width"].includes(name) && safeCssValue(attr.value))))
        )
      ) {
        el.removeAttributeNode(attr);
      }
    }
  }
}

async function parseDocxBytes(bytes: Uint8Array): Promise<DocumentFragment> {
  const inert = document.implementation.createHTMLDocument("");
  const h = (value: HElement | Node | string): Node => {
    if (value instanceof Node) return value;
    if (typeof value === "string") return inert.createTextNode(value);
    const { ns = HTML_NS, tagName, className, style, children = [] } = value;
    if (tagName === "#comment") return inert.createComment("");
    if (tagName === "#fragment") {
      const frag = inert.createDocumentFragment();
      frag.append(...children.map(h));
      return frag;
    }
    const el = ALLOWED_BY_NS.get(ns)?.has(tagName.toLowerCase())
      ? inert.createElementNS(ns, tagName)
      : inert.createElement("span");
    if (className) el.setAttribute("class", className);
    if (typeof style === "string") el.setAttribute("style", style);
    else if (style && (el instanceof HTMLElement || el instanceof SVGElement)) {
      Object.assign(el.style, style);
    }
    for (const key of ["id", "href", "colSpan", "rowSpan", "dateTime"] as const) {
      const rec = value as unknown as Record<string, unknown>;
      if (rec[key] !== undefined) el.setAttribute(key.toLowerCase(), String(rec[key]));
    }
    el.append(...children.map(h));
    return el;
  };
  const opts = {
    className: "ww-docx",
    useBase64URL: true,
    renderAltChunks: false,
    renderComments: false,
    experimental: false,
    h,
  };
  const { parseAsync, renderDocument } = await import("docx-preview");
  const parsed = await parseAsync(bytes, opts);
  const frag = inert.createDocumentFragment();
  frag.append(...(await renderDocument(parsed, opts)));
  sanitizeWordTree(frag);
  return frag;
}

// ---- Excel / CSV Workbook Slicer ------------------------------------------

let cachedXlsxUtils: XLSX$Utils | null = null;

function sliceWorkbookSheet(book: WorkBook, sheetName: string, page: number) {
  const xlsxUtils = cachedXlsxUtils;
  if (!xlsxUtils) return null;
  const sheet = book.Sheets[sheetName];
  const ref = sheet?.["!ref"];
  if (!sheet || !ref) return null;
  const { s, e } = xlsxUtils.decode_range(ref);
  if (e.r < s.r || e.c < s.c) return null;
  const totalRows = Math.min(e.r - s.r + 1, MAX_SHEET_ROWS);
  const lastCol = Math.min(e.c, s.c + MAX_SHEET_COLS - 1);
  const firstRow = s.r + page * SHEET_PAGE_ROWS;
  const lastRow = Math.min(firstRow + SHEET_PAGE_ROWS - 1, s.r + totalRows - 1);
  const columns = Array.from({ length: lastCol - s.c + 1 }, (_, i) => xlsxUtils.encode_col(s.c + i));
  const pages = Math.max(1, Math.ceil(totalRows / SHEET_PAGE_ROWS));
  const truncated = e.r - s.r + 1 > MAX_SHEET_ROWS || e.c > lastCol;
  const textAt = (r: number, c: number) => {
    const cell = sheet[xlsxUtils.encode_cell({ r, c })];
    return cell?.w ?? (cell?.v == null ? "" : String(cell.v));
  };
  const merges = new Map<string, { colSpan: number; rowSpan: number; text: string } | null>();
  for (const m of sheet["!merges"] ?? []) {
    const top = Math.max(m.s.r, firstRow);
    const bottom = Math.min(m.e.r, lastRow);
    const left = Math.max(m.s.c, s.c);
    const right = Math.min(m.e.c, lastCol);
    if (top > bottom || left > right || merges.has(`${top},${left}`)) continue;
    for (let r = top; r <= bottom; r++) {
      for (let c = left; c <= right; c++) {
        const key = `${r},${c}`;
        if (!merges.has(key)) {
          merges.set(
            key,
            r === top && c === left
              ? { colSpan: right - left + 1, rowSpan: bottom - top + 1, text: textAt(m.s.r, m.s.c) }
              : null,
          );
        }
      }
    }
  }
  const rows: Array<{
    num: number;
    cells: Array<{ col: number; text: string; colSpan: number; rowSpan: number }>;
  }> = [];
  for (let r = firstRow; r <= lastRow; r++) {
    const cells: Array<{ col: number; text: string; colSpan: number; rowSpan: number }> = [];
    for (let c = s.c; c <= lastCol; c++) {
      const m = merges.get(`${r},${c}`);
      if (m !== null) {
        cells.push({
          col: c,
          text: m ? m.text : textAt(r, c),
          colSpan: m ? m.colSpan : 1,
          rowSpan: m ? m.rowSpan : 1,
        });
      }
    }
    rows.push({ num: r + 1, cells });
  }
  return { columns, rows, pages, truncated };
}

// ---- PowerPoint (.pptx) OOXML Slide Parser --------------------------------

function xmlChildren(node: Element | undefined, local?: string): Element[] {
  return Array.from(node?.children ?? []).filter((el) => !local || el.localName === local);
}

function xmlChild(node: Element | undefined, local: string): Element | undefined {
  return xmlChildren(node, local)[0];
}

function xmlRelId(node: Element | undefined, attr: string): string {
  for (const ns of REL_NS) {
    const v = node?.getAttributeNS(ns, attr);
    if (v) return v;
  }
  return "";
}

function resolveZipPart(source: string, target: string): string | null {
  let clean: string;
  try {
    clean = decodeURIComponent(target);
  } catch {
    return null;
  }
  if (!clean || /[:?#\\\u0000-\u0020]/.test(clean) || clean.startsWith("//")) return null;
  const parts = clean.startsWith("/") ? [] : source.split("/").slice(0, -1);
  for (const seg of clean.split("/")) {
    if (!seg || seg === ".") continue;
    if (seg === "..") {
      if (!parts.length) return null;
      parts.pop();
    } else {
      parts.push(seg);
    }
  }
  return parts.join("/");
}

function parseSlideParagraphs(body: Element | undefined): SlideParagraph[] {
  return xmlChildren(body, "p")
    .map((p) => {
      const pPr = xmlChild(p, "pPr");
      const text = xmlChildren(p)
        .map((run) => (run.localName === "br" ? "\n" : xmlChild(run, "t")?.textContent ?? ""))
        .join("");
      const level = Math.max(0, Math.min(8, Number(pPr?.getAttribute("lvl")) || 0));
      const bullet =
        !xmlChild(pPr, "buNone") &&
        (level > 0 || Boolean(xmlChild(pPr, "buChar")) || Boolean(xmlChild(pPr, "buAutoNum")));
      return { text, level, bullet };
    })
    .filter((p) => p.text.trim().length > 0);
}

async function parsePptxBytes(bytes: Uint8Array): Promise<ParsedSlide[]> {
  const { default: JSZip } = await import("jszip");
  const zip = await JSZip.loadAsync(bytes);
  const parser = new DOMParser();
  const readXml = async (path: string): Promise<Element | undefined> => {
    const text = await zip.file(path)?.async("string");
    if (!text || /<!DOCTYPE/i.test(text)) return undefined;
    const doc = parser.parseFromString(text, "application/xml");
    return doc.getElementsByTagName("parsererror").length ? undefined : doc.documentElement;
  };
  const readRels = async (source: string) => {
    const slash = source.lastIndexOf("/") + 1;
    const root = await readXml(`${source.slice(0, slash)}_rels/${source.slice(slash)}.rels`);
    const map = new Map<string, { path: string; type: string }>();
    for (const rel of xmlChildren(root, "Relationship")) {
      if ((rel.getAttribute("TargetMode") ?? "Internal").toLowerCase() !== "internal") continue;
      const path = resolveZipPart(source, rel.getAttribute("Target") ?? "");
      if (path) {
        map.set(rel.getAttribute("Id") ?? "", {
          path,
          type: (rel.getAttribute("Type") ?? "").split("/").at(-1) ?? "",
        });
      }
    }
    return map;
  };
  const main = "ppt/presentation.xml";
  const pres = await readXml(main);
  const sldIdLst = xmlChild(pres, "sldIdLst");
  if (!pres || pres.localName !== "presentation" || !sldIdLst) {
    throw new Error("Invalid presentation structure");
  }
  const presRels = await readRels(main);
  const imageCache = new Map<string, string>();
  const slides: ParsedSlide[] = [];

  for (const sldId of xmlChildren(sldIdLst, "sldId")) {
    const rel = presRels.get(xmlRelId(sldId, "id"));
    if (rel?.type !== "slide") continue;
    const root = await readXml(rel.path);
    const spTree = xmlChild(xmlChild(root, "cSld"), "spTree");
    if (!spTree) continue;
    const rels = await readRels(rel.path);
    const slide: ParsedSlide = { title: "", blocks: [] };
    const stack = xmlChildren(spTree).reverse();
    while (stack.length > 0) {
      const shape = stack.pop()!;
      if (shape.localName === "grpSp") {
        for (const nested of xmlChildren(shape).reverse()) stack.push(nested);
      } else if (shape.localName === "sp") {
        const paras = parseSlideParagraphs(xmlChild(shape, "txBody"));
        if (!paras.length) continue;
        const ph = xmlChild(xmlChild(xmlChild(shape, "nvSpPr"), "nvPr"), "ph")?.getAttribute("type");
        if (!slide.title && (ph === "title" || ph === "ctrTitle")) {
          slide.title = paras.map((p) => p.text).join("\n");
        } else {
          slide.blocks.push({ kind: "text", paragraphs: paras });
        }
      } else if (shape.localName === "graphicFrame") {
        const tbl = xmlChild(xmlChild(xmlChild(shape, "graphic"), "graphicData"), "tbl");
        if (tbl) {
          const rows = xmlChildren(tbl, "tr").map((row) =>
            xmlChildren(row, "tc").map((cell) =>
              parseSlideParagraphs(xmlChild(cell, "txBody"))
                .map((p) => p.text)
                .join("\n"),
            ),
          );
          slide.blocks.push({ kind: "table", rows });
        }
      } else if (shape.localName === "pic") {
        const asset = rels.get(xmlRelId(xmlChild(xmlChild(shape, "blipFill"), "blip"), "embed"));
        if (asset?.type !== "image") continue;
        const ext = asset.path.split(".").at(-1)?.toLowerCase() ?? "";
        const mime = RASTER_MIME[ext];
        if (!mime) continue;
        let src = imageCache.get(asset.path);
        if (!src) {
          const b64 = await zip.file(asset.path)?.async("base64");
          if (!b64) continue;
          src = `data:image/${mime};base64,${b64}`;
          imageCache.set(asset.path, src);
        }
        const alt = xmlChild(xmlChild(shape, "nvPicPr"), "cNvPr")?.getAttribute("descr") ?? "";
        slide.blocks.push({ kind: "picture", src, alt });
      }
    }
    slides.push(slide);
  }
  return slides;
}

// ---- Sub-Viewers ----------------------------------------------------------

function WordShadowViewer({ fragment }: { fragment: DocumentFragment }) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const hostRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const box = scrollRef.current;
    const host = hostRef.current;
    if (!box || !host) return;
    const shadow = host.shadowRoot ?? host.attachShadow({ mode: "open" });
    const style = document.createElement("style");
    style.textContent = `
      .ww-docx-wrapper { padding: 12px; background: transparent; color: #171717; }
      .ww-docx-wrapper > section.ww-docx { margin: 0 auto 12px; box-shadow: 0 2px 10px rgba(0,0,0,0.08); border-radius: 4px; background: #ffffff; }
      .ww-docx-wrapper a[href] { color: #1a73e8; text-decoration: underline; cursor: pointer; }
    `;
    shadow.replaceChildren(fragment.cloneNode(true), style);
    const onShadowClick = (e: Event) => {
      const target = e.target as HTMLElement | null;
      const anchor = target?.closest?.("a[href]") as HTMLAnchorElement | null;
      if (!anchor) return;
      const href = (anchor.getAttribute("href") ?? "").trim();
      e.preventDefault();
      e.stopPropagation();
      if (!href) return;
      if (href.startsWith("#")) {
        const anchorId = href.slice(1);
        if (anchorId) {
          shadow.getElementById(anchorId)?.scrollIntoView({ behavior: "smooth", block: "nearest" });
        }
        return;
      }
      if (/^(?:https?:\/\/|mailto:)/i.test(href)) {
        void desktopApi.window.openExternalURL(href).catch(() => {});
      }
    };
    shadow.addEventListener("click", onShadowClick);
    const paper = shadow.querySelector<HTMLElement>(".ww-docx-wrapper");
    const fit = () => {
      if (!paper) return;
      const w = Math.max(
        1,
        ...Array.from(paper.children, (child) => (child as HTMLElement).offsetWidth || 680),
      );
      paper.style.zoom = String(Math.min(1, Math.max(0.45, (box.clientWidth - 20) / w)));
    };
    fit();
    const ro = new ResizeObserver(fit);
    ro.observe(box);
    return () => {
      shadow.removeEventListener("click", onShadowClick);
      ro.disconnect();
      shadow.replaceChildren();
    };
  }, [fragment]);

  return (
    <div ref={scrollRef} className="select-text min-h-0 flex-1 overflow-auto p-2">
      <div ref={hostRef} style={{ contain: "layout paint" }} />
    </div>
  );
}

function SheetTableViewer({ book, lang }: { book: WorkBook; lang: LanguageCode }) {
  const zh = lang === "zh-CN";
  const [sheetIdx, setSheetIdx] = useState(0);
  const [page, setPage] = useState(0);
  const sheetName = book.SheetNames[sheetIdx] ?? book.SheetNames[0];
  const view = useMemo(
    () => (sheetName ? sliceWorkbookSheet(book, sheetName, page) : null),
    [book, sheetName, page],
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <div
        className="flex shrink-0 items-center gap-1 overflow-x-auto border-b px-2.5 py-1.5"
        style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)" }}
      >
        {book.SheetNames.map((name, i) => (
          <button
            key={name}
            type="button"
            onClick={() => {
              setSheetIdx(i);
              setPage(0);
            }}
            className="calm-ctl shrink-0 cursor-pointer rounded-md border px-2.5 py-0.5 text-[11px] font-medium"
            style={{
              background: i === sheetIdx ? "var(--accent-tint)" : "var(--bg-card)",
              borderColor: i === sheetIdx ? "var(--border-active)" : "var(--border)",
              color: i === sheetIdx ? "var(--accent-ink)" : "var(--text-secondary)",
            }}
          >
            {name}
          </button>
        ))}
      </div>
      {view?.truncated && (
        <div
          className="border-b px-3 py-1 text-[11px]"
          style={{ borderColor: "var(--border)", color: "var(--text-faint)", background: "var(--bg-card-soft)" }}
        >
          {zh ? "工作表较大，仅预览前 2000 行 × 200 列。" : "Large sheet truncated to first 2,000 rows × 200 cols."}
        </div>
      )}
      {!view ? (
        <div className="flex flex-1 items-center justify-center text-[12px]" style={{ color: "var(--text-faint)" }}>
          {zh ? "当前工作表为空。" : "Empty worksheet."}
        </div>
      ) : (
        <>
          <div className="select-text min-h-0 flex-1 overflow-auto">
            <table className="w-full border-collapse text-[11.5px]">
              <thead className="sticky top-0 z-10" style={{ background: "var(--bg-card-soft)" }}>
                <tr>
                  <th
                    className="font-code border px-2 py-1 text-right text-[10px]"
                    style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                  >
                    #
                  </th>
                  {view.columns.map((col) => (
                    <th
                      key={col}
                      className="font-code border px-2 py-1 text-left text-[10.5px] font-semibold"
                      style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                    >
                      {col}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {view.rows.map((row) => (
                  <tr key={row.num}>
                    <th
                      className="font-code border px-2 py-1 text-right text-[10px]"
                      style={{
                        borderColor: "var(--border)",
                        background: "var(--bg-card-soft)",
                        color: "var(--text-faint)",
                      }}
                    >
                      {row.num}
                    </th>
                    {row.cells.map((cell) => (
                      <td
                        key={cell.col}
                        colSpan={cell.colSpan}
                        rowSpan={cell.rowSpan}
                        className="border px-2 py-1 whitespace-pre-wrap"
                        style={{ borderColor: "var(--border)", color: "var(--text-body)" }}
                      >
                        {cell.text}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {view.pages > 1 && (
            <div
              className="flex shrink-0 items-center justify-center gap-3 border-t px-3 py-1.5 text-[11.5px]"
              style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)", color: "var(--text-secondary)" }}
            >
              <button
                type="button"
                disabled={page <= 0}
                onClick={() => setPage((p) => Math.max(0, p - 1))}
                className="calm-ctl cursor-pointer rounded border px-2 py-0.5 disabled:opacity-40"
                style={{ borderColor: "var(--border)", background: "var(--bg-card)" }}
              >
                {zh ? "上一页" : "Prev"}
              </button>
              <span className="font-code">
                {page + 1} / {view.pages}
              </span>
              <button
                type="button"
                disabled={page + 1 >= view.pages}
                onClick={() => setPage((p) => p + 1)}
                className="calm-ctl cursor-pointer rounded border px-2 py-0.5 disabled:opacity-40"
                style={{ borderColor: "var(--border)", background: "var(--bg-card)" }}
              >
                {zh ? "下一页" : "Next"}
              </button>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function SlidesViewer({ slides, lang }: { slides: ParsedSlide[]; lang: LanguageCode }) {
  const zh = lang === "zh-CN";
  if (slides.length === 0) {
    return (
      <div className="flex flex-1 items-center justify-center text-[12px]" style={{ color: "var(--text-faint)" }}>
        {zh ? "该演示文稿没有可预览的幻灯片。" : "No slides found in this presentation."}
      </div>
    );
  }
  return (
    <div className="select-text min-h-0 flex-1 space-y-3 overflow-y-auto p-3">
      {slides.map((slide, idx) => (
        <section
          key={idx}
          className="rounded-xl border p-4"
          style={{
            background: "var(--bg-card)",
            borderColor: "var(--border-strong)",
            boxShadow: "var(--shadow-card)",
          }}
        >
          <div className="font-code mb-2 text-[10.5px] font-semibold" style={{ color: "var(--text-faint)" }}>
            {zh ? `第 ${idx + 1} 页 / 共 ${slides.length} 页` : `Slide ${idx + 1} / ${slides.length}`}
          </div>
          {slide.title && (
            <h3 className="mb-2 text-[15px] font-semibold" style={{ color: "var(--text-primary)" }}>
              {slide.title}
            </h3>
          )}
          <div className="space-y-2 text-[12.5px]" style={{ color: "var(--text-body)" }}>
            {slide.blocks.map((blk, bIdx) =>
              blk.kind === "picture" ? (
                <img
                  key={bIdx}
                  src={blk.src}
                  alt={blk.alt}
                  className="max-h-72 max-w-full rounded-lg border object-contain"
                  style={{ borderColor: "var(--border)" }}
                />
              ) : blk.kind === "table" ? (
                <div key={bIdx} className="overflow-x-auto">
                  <table className="w-full border-collapse text-[11.5px]">
                    <tbody>
                      {blk.rows.map((r, rIdx) => (
                        <tr key={rIdx}>
                          {r.map((cell, cIdx) => (
                            <td
                              key={cIdx}
                              className="border px-2 py-1"
                              style={{ borderColor: "var(--border)" }}
                            >
                              {cell}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : (
                <div key={bIdx} className="space-y-1">
                  {blk.paragraphs.map((p, pIdx) => (
                    <p
                      key={pIdx}
                      className="leading-relaxed"
                      style={{ paddingInlineStart: `${p.level * 12}px` }}
                    >
                      {p.bullet && <span className="mr-1.5 opacity-60">•</span>}
                      {p.text}
                    </p>
                  ))}
                </div>
              ),
            )}
          </div>
        </section>
      ))}
    </div>
  );
}

// ---- Unified Right-Panel Rich File Previewer ------------------------------

export type { MarkdownInlineComment };

interface FilePreviewPaneProps {
  lang: LanguageCode;
  isDark: boolean;
  filePath: string;
  fileKind: PreviewFileKind;
  highlightLines?: { start: number; end: number };
  workspaceFile?: WorkspaceFile | null;
  binaryPayload?: BinaryFileDTO | null;
  inlineAttachment?: ChatAttachment | null;
  loading?: boolean;
  errorText?: string;
  onRetry?: () => void;
  onOpenLocalFile?: (pathOrAbs: string, highlightLines?: { start: number; end: number }) => void;
  onSubmitMarkdownComments?: (filePath: string, formattedPrompt: string) => boolean | void;
}

export function FilePreviewPane({
  lang,
  isDark,
  filePath,
  fileKind,
  highlightLines,
  workspaceFile,
  binaryPayload,
  inlineAttachment,
  loading = false,
  errorText = "",
  onRetry,
  onOpenLocalFile,
  onSubmitMarkdownComments,
}: FilePreviewPaneProps) {
  const zh = lang === "zh-CN";
  const [showMarkdownSource, setShowMarkdownSource] = useState(false);
  const [actualImageZoom, setActualImageZoom] = useState(false);
  const [copiedPath, setCopiedPath] = useState(false);

  // Right-pane AG-style Markdown inline selection comments.
  const mdWrapRef = useRef<HTMLDivElement | null>(null);
  const mdBodyRef = useRef<HTMLDivElement | null>(null);
  const [comments, setComments] = useState<MarkdownInlineComment[]>([]);
  const [drawerOpen, setDrawerOpen] = useState(true);
  const [selectionDraft, setSelectionDraft] = useState<{
    quote: string;
    prefix: string;
    suffix: string;
    top: number;
    left: number;
    editing: boolean;
  } | null>(null);
  const [commentInput, setCommentInput] = useState("");

  const [parsedOffice, setParsedOffice] = useState<
    | { kind: "word"; fragment: DocumentFragment }
    | { kind: "sheet"; book: WorkBook }
    | { kind: "slides"; slides: ParsedSlide[] }
    | { kind: "error"; message: string }
    | null
  >(null);

  const effectiveKind: PreviewFileKind = (binaryPayload?.kind as PreviewFileKind) || fileKind;
  const effectiveBase64 = useMemo(() => {
    if (binaryPayload?.base64) return binaryPayload.base64;
    if (inlineAttachment?.rawBase64) return inlineAttachment.rawBase64;
    const url = inlineAttachment?.dataUrl || "";
    const comma = url.indexOf(",");
    if (url.startsWith("data:") && comma >= 0) {
      return url.slice(comma + 1);
    }
    return "";
  }, [binaryPayload?.base64, inlineAttachment?.rawBase64, inlineAttachment?.dataUrl]);
  const textContent = binaryPayload?.text ?? workspaceFile?.content ?? inlineAttachment?.textContent ?? "";

  useEffect(() => {
    setShowMarkdownSource(false);
    setActualImageZoom(false);
    setComments([]);
    setSelectionDraft(null);
    setCommentInput("");
  }, [filePath]);

  useEffect(() => {
    if (effectiveKind !== "word" && effectiveKind !== "sheet" && effectiveKind !== "slides") {
      setParsedOffice(null);
      return;
    }
    if (!effectiveBase64) {
      setParsedOffice(null);
      return;
    }
    let alive = true;
    const decodeAndParse = async () => {
      try {
        const bytes = decodeBase64Bytes(effectiveBase64);
        if (effectiveKind === "word") {
          const fragment = await parseDocxBytes(bytes);
          if (alive) setParsedOffice({ kind: "word", fragment });
        } else if (effectiveKind === "sheet") {
          const { read: readXlsx, utils } = await import("xlsx");
          cachedXlsxUtils = utils;
          const book = readXlsx(bytes, { type: "array", cellFormula: false, cellHTML: false, bookVBA: false });
          if (alive) setParsedOffice({ kind: "sheet", book });
        } else if (effectiveKind === "slides") {
          const slides = await parsePptxBytes(bytes);
          if (alive) setParsedOffice({ kind: "slides", slides });
        }
      } catch (err) {
        if (alive) {
          setParsedOffice({
            kind: "error",
            message: err instanceof Error ? err.message : zh ? "文档解析失败" : "Failed to parse document",
          });
        }
      }
    };
    void decodeAndParse();
    return () => {
      alive = false;
    };
  }, [effectiveKind, effectiveBase64, zh]);

  const markdownHtml = useMemo(() => {
    if (effectiveKind !== "markdown") return "";
    const safe = sanitizeMarkdownHtml(marked.parse(textContent || "", { async: false }) as string);
    return applyCommentHighlights(safe, comments);
  }, [effectiveKind, textContent, comments]);

  const handleMarkdownMouseUp = () => {
    const sel = window.getSelection();
    const wrap = mdWrapRef.current;
    const body = mdBodyRef.current;
    if (!sel || sel.isCollapsed || !wrap || !body || sel.rangeCount === 0) {
      if (selectionDraft && !selectionDraft.editing) {
        setSelectionDraft(null);
      }
      return;
    }
    const range = sel.getRangeAt(0);
    if (!body.contains(range.commonAncestorContainer)) {
      return;
    }
    const anchor = extractSelectionAnchor(body, range);
    if (!anchor) {
      return;
    }
    const { quote, prefix, suffix } = anchor;
    const rect = range.getBoundingClientRect();
    const wrapRect = wrap.getBoundingClientRect();
    const top = Math.max(8, rect.top - wrapRect.top - 34);
    const left = Math.min(Math.max(12, rect.left - wrapRect.left), Math.max(12, wrapRect.width - 140));
    setSelectionDraft({ quote, prefix, suffix, top, left, editing: false });
  };

  const commitInlineComment = () => {
    if (!selectionDraft) return;
    const text = commentInput.trim();
    if (!text) return;
    setComments((prev) => [
      ...prev,
      {
        id: `cmt-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        quote: selectionDraft.quote,
        prefix: selectionDraft.prefix,
        suffix: selectionDraft.suffix,
        comment: text,
      },
    ]);
    setCommentInput("");
    setSelectionDraft(null);
    setDrawerOpen(true);
    window.getSelection()?.removeAllRanges();
  };

  const submitAllComments = () => {
    if (comments.length === 0 || !onSubmitMarkdownComments) return;
    const lines: string[] = [`Comments on file: ${filePath}`, ""];
    for (const c of comments) {
      lines.push("Selection:");
      if (c.prefix) lines.push(`Text before: …${c.prefix}`);
      lines.push(`> ${c.quote}`);
      if (c.suffix) lines.push(`Text after: ${c.suffix}…`);
      lines.push(`Comment: "${c.comment}"`);
      lines.push("");
    }
    const sent = onSubmitMarkdownComments(filePath, lines.join("\n").trim());
    if (sent === false) return;
    setComments([]);
    setSelectionDraft(null);
  };

  const pdfDataUrl = useMemo(() => {
    if (effectiveKind !== "pdf") return "";
    if (effectiveBase64) return `data:application/pdf;base64,${effectiveBase64}`;
    return inlineAttachment?.previewUrl || "";
  }, [effectiveKind, effectiveBase64, inlineAttachment?.previewUrl]);

  const imageDataUrl = useMemo(() => {
    if (effectiveKind !== "image") return "";
    if (binaryPayload?.base64) return `data:${binaryPayload.mime || "image/png"};base64,${binaryPayload.base64}`;
    return inlineAttachment?.previewUrl || inlineAttachment?.dataUrl || "";
  }, [effectiveKind, binaryPayload?.base64, binaryPayload?.mime, inlineAttachment?.previewUrl, inlineAttachment?.dataUrl]);

  const videoSrc = useMemo(() => {
    if (effectiveKind !== "video") return "";
    if (inlineAttachment?.previewUrl || inlineAttachment?.dataUrl) {
      return inlineAttachment.previewUrl || inlineAttachment.dataUrl || "";
    }
    if (binaryPayload?.base64) {
      return `data:${binaryPayload.mime || "video/mp4"};base64,${binaryPayload.base64}`;
    }
    return "";
  }, [effectiveKind, inlineAttachment?.previewUrl, inlineAttachment?.dataUrl, binaryPayload?.base64, binaryPayload?.mime]);

  const kindBadge = (() => {
    switch (effectiveKind) {
      case "word":
        return { icon: <FileText className="h-3.5 w-3.5" style={{ color: "#2563EB" }} />, label: "Word" };
      case "sheet":
        return { icon: <FileSpreadsheet className="h-3.5 w-3.5" style={{ color: "#10A37F" }} />, label: "Excel" };
      case "slides":
        return { icon: <Presentation className="h-3.5 w-3.5" style={{ color: "#D97706" }} />, label: "PowerPoint" };
      case "pdf":
        return { icon: <FileText className="h-3.5 w-3.5" style={{ color: "#D13B4B" }} />, label: "PDF" };
      case "image":
        return { icon: <ImageIcon className="h-3.5 w-3.5" style={{ color: "#7C3AED" }} />, label: "Image" };
      case "video":
        return { icon: <Film className="h-3.5 w-3.5" style={{ color: "#0EA5E9" }} />, label: "Video" };
      case "markdown":
        return { icon: <FileText className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />, label: "Markdown" };
      default:
        return {
          icon: <FileCode2 className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />,
          label: workspaceFile?.lang || binaryPayload?.ext?.replace(/^\./, "").toUpperCase() || "Code",
        };
    }
  })();

  const copyPath = () => {
    if (typeof navigator !== "undefined" && navigator.clipboard) {
      void navigator.clipboard.writeText(filePath);
    }
    setCopiedPath(true);
    window.setTimeout(() => setCopiedPath(false), 1200);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      {/* Compact file facts bar */}
      <div
        className="flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1.5 text-[11px]"
        style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)" }}
      >
        <div className="flex min-w-0 items-center gap-1.5">
          {kindBadge.icon}
          <span className="font-code truncate font-medium" title={filePath} style={{ color: "var(--text-primary)" }}>
            {binaryPayload?.name || filePath.split(/[\\/]/).pop() || filePath}
          </span>
          <span
            className="shrink-0 rounded px-1.5 py-0 text-[9.5px] font-medium"
            style={{ background: "var(--bg-card)", color: "var(--text-faint)", border: "1px solid var(--border)" }}
          >
            {kindBadge.label}
          </span>
          {highlightLines && highlightLines.start > 0 && (
            <span
              className="font-code shrink-0 rounded px-1.5 py-0 text-[9.5px] font-medium"
              style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
            >
              {highlightLines.end > highlightLines.start
                ? `L${highlightLines.start}–L${highlightLines.end}`
                : `L${highlightLines.start}`}
            </span>
          )}
          {binaryPayload && binaryPayload.sizeBytes > 0 && (
            <span className="font-code shrink-0 text-[10px]" style={{ color: "var(--text-faint)" }}>
              {formatByteSize(binaryPayload.sizeBytes)}
            </span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {effectiveKind === "markdown" && (
            <button
              type="button"
              onClick={() => setShowMarkdownSource((v) => !v)}
              className="calm-ctl flex cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[10.5px] font-medium"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border)",
                color: "var(--text-secondary)",
              }}
            >
              <Code2 className="h-3 w-3" />
              <span>{showMarkdownSource ? (zh ? "文档视图" : "Preview") : zh ? "源码" : "Source"}</span>
            </button>
          )}
          {effectiveKind === "image" && (
            <button
              type="button"
              onClick={() => setActualImageZoom((v) => !v)}
              className="calm-ctl flex cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[10.5px] font-medium"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border)",
                color: "var(--text-secondary)",
              }}
            >
              {actualImageZoom ? <ZoomOut className="h-3 w-3" /> : <ZoomIn className="h-3 w-3" />}
              <span>{actualImageZoom ? (zh ? "适应窗口" : "Fit") : "1:1"}</span>
            </button>
          )}
          <button
            type="button"
            title={zh ? "复制路径" : "Copy path"}
            onClick={copyPath}
            className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
            style={{ color: copiedPath ? "var(--status-ok)" : "var(--text-faint)" }}
          >
            {copiedPath ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
          </button>
        </div>
      </div>

      {/* Body */}
      {loading ? (
        <div className="flex flex-1 items-center justify-center gap-2 text-[12px]" style={{ color: "var(--text-faint)" }}>
          <Loader2 className="h-4 w-4 animate-spin" style={{ color: "var(--accent)" }} />
          <span>{zh ? "正在读取文件…" : "Loading preview…"}</span>
        </div>
      ) : errorText ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center text-[12px]">
          <div style={{ color: "var(--status-err)" }}>{errorText}</div>
          {onRetry && (
            <button
              type="button"
              onClick={onRetry}
              className="calm-ctl cursor-pointer rounded-md border px-3 py-1 text-[11.5px]"
              style={{ borderColor: "var(--border-strong)", background: "var(--bg-card)", color: "var(--text-primary)" }}
            >
              {zh ? "重试" : "Retry"}
            </button>
          )}
        </div>
      ) : effectiveKind === "word" || effectiveKind === "sheet" || effectiveKind === "slides" ? (
        !effectiveBase64 && textContent ? (
          <div className="select-text min-h-0 flex-1 overflow-auto p-4 text-[12.5px] leading-relaxed whitespace-pre-wrap" style={{ color: "var(--text-body)" }}>
            {textContent}
          </div>
        ) : parsedOffice === null ? (
          <div className="flex flex-1 items-center justify-center gap-2 text-[12px]" style={{ color: "var(--text-faint)" }}>
            <Loader2 className="h-4 w-4 animate-spin" style={{ color: "var(--accent)" }} />
            <span>{zh ? "正在渲染 Office 文档…" : "Rendering Office document…"}</span>
          </div>
        ) : parsedOffice.kind === "error" ? (
          <div className="flex flex-1 items-center justify-center p-6 text-center text-[12px]" style={{ color: "var(--status-err)" }}>
            {parsedOffice.message}
          </div>
        ) : parsedOffice.kind === "word" ? (
          <WordShadowViewer fragment={parsedOffice.fragment} />
        ) : parsedOffice.kind === "sheet" ? (
          <SheetTableViewer key={filePath} book={parsedOffice.book} lang={lang} />
        ) : (
          <SlidesViewer slides={parsedOffice.slides} lang={lang} />
        )
      ) : effectiveKind === "video" ? (
        videoSrc ? (
          <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto bg-black/90 p-3">
            <video
              src={videoSrc}
              controls
              playsInline
              className="max-h-full max-w-full rounded-lg"
            />
          </div>
        ) : (
          <div className="flex flex-1 items-center justify-center text-[12px]" style={{ color: "var(--text-faint)" }}>
            {zh ? "视频预览不可用。" : "Video preview unavailable."}
          </div>
        )
      ) : effectiveKind === "pdf" ? (
        pdfDataUrl ? (
          <iframe
            title={filePath}
            src={pdfDataUrl}
            className="h-full min-h-0 w-full flex-1 border-0 bg-white"
          />
        ) : textContent ? (
          <div className="select-text min-h-0 flex-1 overflow-auto p-4 text-[12.5px] leading-relaxed whitespace-pre-wrap" style={{ color: "var(--text-body)" }}>
            {textContent}
          </div>
        ) : (
          <div className="flex flex-1 items-center justify-center text-[12px]" style={{ color: "var(--text-faint)" }}>
            {zh ? "PDF 预览数据为空。" : "Empty PDF payload."}
          </div>
        )
      ) : effectiveKind === "image" ? (
        imageDataUrl ? (
          <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto p-4">
            <img
              src={imageDataUrl}
              alt={filePath}
              draggable={false}
              onClick={() => setActualImageZoom((v) => !v)}
              className={`cursor-zoom-in rounded-lg border ${actualImageZoom ? "max-w-none" : "max-h-full max-w-full object-contain"}`}
              style={{ borderColor: "var(--border)" }}
            />
          </div>
        ) : (
          <div className="flex flex-1 items-center justify-center text-[12px]" style={{ color: "var(--text-faint)" }}>
            {zh ? "图片加载失败。" : "Image preview unavailable."}
          </div>
        )
      ) : effectiveKind === "markdown" && !showMarkdownSource ? (
        <div ref={mdWrapRef} className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
          <div
            ref={mdBodyRef}
            className="doc-prose select-text min-h-0 flex-1 overflow-y-auto px-4 py-3 text-[13px] [&_mark]:bg-amber-200/75 dark:[&_mark]:bg-amber-500/35"
            style={{ color: "var(--text-body)" }}
            onClick={(e) => handleSafeMarkdownClick(e, onOpenLocalFile)}
            onMouseUp={handleMarkdownMouseUp}
            dangerouslySetInnerHTML={{ __html: markdownHtml }}
          />

          {/* Floating Selection "+ Comment" Pill / Inline Popover */}
          {selectionDraft && !selectionDraft.editing && (
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setSelectionDraft((prev) => (prev ? { ...prev, editing: true } : null))}
              className="calm-ctl absolute z-20 inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-1 text-[11px] font-medium shadow-md"
              style={{
                top: selectionDraft.top,
                left: selectionDraft.left,
                background: "var(--accent)",
                borderColor: "var(--accent)",
                color: "var(--accent-text)",
              }}
            >
              <MessageSquarePlus className="h-3 w-3" />
              <span>{zh ? "添加批注" : "+ Comment"}</span>
            </button>
          )}

          {selectionDraft && selectionDraft.editing && (
            <div
              className="absolute right-3 left-3 z-30 space-y-2 rounded-xl border p-3 shadow-lg"
              style={{
                top: Math.min(selectionDraft.top + 24, 180),
                background: "var(--bg-card)",
                borderColor: "var(--border-active)",
              }}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="truncate text-[11px] font-medium" style={{ color: "var(--text-faint)" }}>
                  “{selectionDraft.quote.slice(0, 64)}
                  {selectionDraft.quote.length > 64 ? "…" : ""}”
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setSelectionDraft(null);
                    setCommentInput("");
                  }}
                  className="cursor-pointer rounded p-0.5"
                  style={{ color: "var(--text-faint)" }}
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
              <textarea
                autoFocus
                rows={2}
                value={commentInput}
                onChange={(e) => setCommentInput(e.target.value)}
                onKeyDown={(e) => {
                  if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                    e.preventDefault();
                    commitInlineComment();
                  } else if (e.key === "Escape") {
                    setSelectionDraft(null);
                    setCommentInput("");
                  }
                }}
                placeholder={zh ? "输入批注意见… (Ctrl+Enter 确认)" : "Write a review comment… (Ctrl+Enter to add)"}
                className="w-full resize-none rounded-lg border px-2.5 py-1.5 text-[12px] outline-none"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border-strong)",
                  color: "var(--text-primary)",
                }}
              />
              <div className="flex items-center justify-end gap-1.5">
                <button
                  type="button"
                  onClick={() => {
                    setSelectionDraft(null);
                    setCommentInput("");
                  }}
                  className="calm-ctl cursor-pointer rounded-md border px-2.5 py-1 text-[11px]"
                  style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  {zh ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  onClick={commitInlineComment}
                  className="cursor-pointer rounded-md px-2.5 py-1 text-[11px] font-semibold"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {zh ? "添加" : "Add"}
                </button>
              </div>
            </div>
          )}

          {/* Collapsible Review Comments Drawer & Submit Bar */}
          {comments.length > 0 && (
            <div
              className="shrink-0 border-t"
              style={{ borderColor: "var(--border-strong)", background: "var(--bg-card-soft)" }}
            >
              <div className="flex items-center justify-between gap-2 px-3 py-1.5">
                <button
                  type="button"
                  onClick={() => setDrawerOpen((v) => !v)}
                  className="cursor-pointer text-[11px] font-semibold"
                  style={{ color: "var(--text-primary)" }}
                >
                  {zh ? `待发送批注 (${comments.length})` : `Pending Comments (${comments.length})`}{" "}
                  {drawerOpen ? "▾" : "▸"}
                </button>
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() => setComments([])}
                    className="calm-ctl cursor-pointer rounded px-2 py-0.5 text-[10.5px]"
                    style={{ color: "var(--text-faint)" }}
                  >
                    {zh ? "清空" : "Clear"}
                  </button>
                  {onSubmitMarkdownComments && (
                    <button
                      type="button"
                      onClick={submitAllComments}
                      className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md px-2.5 py-1 text-[11px] font-semibold"
                      style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                    >
                      <Send className="h-3 w-3" />
                      <span>{zh ? `发送批注 (${comments.length})` : `Submit (${comments.length})`}</span>
                    </button>
                  )}
                </div>
              </div>
              {drawerOpen && (
                <div className="max-h-36 space-y-1.5 overflow-y-auto px-3 pb-2">
                  {comments.map((c) => (
                    <div
                      key={c.id}
                      className="flex items-start justify-between gap-2 rounded-lg border px-2.5 py-1.5 text-[11px]"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                    >
                      <div className="min-w-0 flex-1 space-y-0.5">
                        <div className="truncate font-medium" style={{ color: "var(--text-faint)" }}>
                          “{c.quote}”
                        </div>
                        <div style={{ color: "var(--text-primary)" }}>{c.comment}</div>
                      </div>
                      <button
                        type="button"
                        onClick={() => setComments((prev) => prev.filter((item) => item.id !== c.id))}
                        className="shrink-0 cursor-pointer p-0.5 opacity-60 hover:opacity-100"
                        style={{ color: "var(--status-err)" }}
                      >
                        <Trash2 className="h-3 w-3" />
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      ) : (
        <div className="select-text min-h-0 flex-1 overflow-auto p-3">
          <HighlightedSource
            code={textContent}
            lang={workspaceFile?.lang || binaryPayload?.ext?.replace(/^\./, "") || "text"}
            resolvedTheme={isDark ? "dark" : "light"}
            highlightLines={highlightLines}
          />
        </div>
      )}
    </div>
  );
}
