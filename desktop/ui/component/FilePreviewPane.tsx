import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  Check,
  Code2,
  Copy,
  FileCode2,
  FileSpreadsheet,
  FileText,
  Image as ImageIcon,
  Loader2,
  Presentation,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import { marked } from "marked";
import JSZip from "jszip";
import { parseAsync, renderDocument, type HElement } from "docx-preview";
import { read as readXlsx, utils as xlsxUtils, type WorkBook } from "xlsx";
import type { BinaryFileDTO } from "../bridge/client";
import type { LanguageCode, PreviewFileKind, WorkspaceFile } from "../bridge/types";
import { HighlightedSource } from "./CodeBlock";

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
              if (!safeCssValue(rule.style.getPropertyValue(prop))) {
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
          if (!safeCssValue(el.style.getPropertyValue(prop))) {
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
  const parsed = await parseAsync(bytes, opts);
  const frag = inert.createDocumentFragment();
  frag.append(...(await renderDocument(parsed, opts)));
  sanitizeWordTree(frag);
  return frag;
}

// ---- Excel / CSV Workbook Slicer ------------------------------------------

function sliceWorkbookSheet(book: WorkBook, sheetName: string, page: number) {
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
      ro.disconnect();
      shadow.replaceChildren();
    };
  }, [fragment]);

  return (
    <div ref={scrollRef} className="select-text min-h-0 flex-1 overflow-auto p-2">
      <div ref={hostRef} />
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

interface FilePreviewPaneProps {
  lang: LanguageCode;
  isDark: boolean;
  filePath: string;
  fileKind: PreviewFileKind;
  workspaceFile?: WorkspaceFile | null;
  binaryPayload?: BinaryFileDTO | null;
  loading?: boolean;
  errorText?: string;
  onRetry?: () => void;
}

export function FilePreviewPane({
  lang,
  isDark,
  filePath,
  fileKind,
  workspaceFile,
  binaryPayload,
  loading = false,
  errorText = "",
  onRetry,
}: FilePreviewPaneProps) {
  const zh = lang === "zh-CN";
  const [showMarkdownSource, setShowMarkdownSource] = useState(false);
  const [actualImageZoom, setActualImageZoom] = useState(false);
  const [copiedPath, setCopiedPath] = useState(false);

  const [parsedOffice, setParsedOffice] = useState<
    | { kind: "word"; fragment: DocumentFragment }
    | { kind: "sheet"; book: WorkBook }
    | { kind: "slides"; slides: ParsedSlide[] }
    | { kind: "error"; message: string }
    | null
  >(null);

  const effectiveKind: PreviewFileKind = (binaryPayload?.kind as PreviewFileKind) || fileKind;
  const textContent = binaryPayload?.text ?? workspaceFile?.content ?? "";

  useEffect(() => {
    setShowMarkdownSource(false);
    setActualImageZoom(false);
  }, [filePath]);

  useEffect(() => {
    if (effectiveKind !== "word" && effectiveKind !== "sheet" && effectiveKind !== "slides") {
      setParsedOffice(null);
      return;
    }
    if (!binaryPayload?.base64) {
      setParsedOffice(null);
      return;
    }
    let alive = true;
    const decodeAndParse = async () => {
      try {
        const bytes = decodeBase64Bytes(binaryPayload.base64);
        if (effectiveKind === "word") {
          const fragment = await parseDocxBytes(bytes);
          if (alive) setParsedOffice({ kind: "word", fragment });
        } else if (effectiveKind === "sheet") {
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
  }, [effectiveKind, binaryPayload?.base64, zh]);

  const markdownHtml = useMemo(() => {
    if (effectiveKind !== "markdown") return "";
    return marked.parse(textContent || "", { async: false }) as string;
  }, [effectiveKind, textContent]);

  const pdfDataUrl = useMemo(() => {
    if (effectiveKind !== "pdf" || !binaryPayload?.base64) return "";
    return `data:application/pdf;base64,${binaryPayload.base64}`;
  }, [effectiveKind, binaryPayload?.base64]);

  const imageDataUrl = useMemo(() => {
    if (effectiveKind !== "image" || !binaryPayload?.base64) return "";
    return `data:${binaryPayload.mime || "image/png"};base64,${binaryPayload.base64}`;
  }, [effectiveKind, binaryPayload?.base64, binaryPayload?.mime]);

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
      case "markdown":
        return { icon: <FileText className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />, label: "Markdown" };
      default:
        return { icon: <FileCode2 className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />, label: workspaceFile?.lang || "Code" };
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
        parsedOffice === null ? (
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
          <SheetTableViewer book={parsedOffice.book} lang={lang} />
        ) : (
          <SlidesViewer slides={parsedOffice.slides} lang={lang} />
        )
      ) : effectiveKind === "pdf" ? (
        pdfDataUrl ? (
          <iframe
            title={filePath}
            src={pdfDataUrl}
            className="h-full min-h-0 w-full flex-1 border-0 bg-white"
          />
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
        <div
          className="doc-prose select-text min-h-0 flex-1 overflow-y-auto px-4 py-3 text-[13px]"
          style={{ color: "var(--text-body)" }}
          dangerouslySetInnerHTML={{ __html: markdownHtml }}
        />
      ) : (
        <div className="select-text min-h-0 flex-1 overflow-auto p-3">
          <HighlightedSource
            code={textContent}
            lang={workspaceFile?.lang || binaryPayload?.ext?.replace(/^\./, "") || "text"}
            resolvedTheme={isDark ? "dark" : "light"}
          />
        </div>
      )}
    </div>
  );
}
