import { t } from "../bridge/locale";
import type { ChatAttachment, LanguageCode } from "../bridge/types";

export const MAX_ATTACHMENTS_PER_MESSAGE = 10;
export const DEFAULT_MAX_ATTACHMENT_MB = 20;
export const MIN_MAX_ATTACHMENT_MB = 5;
export const MAX_MAX_ATTACHMENT_MB = 80;
const MAX_PREVIEW_BIN_BYTES = 12 * 1024 * 1024;
const MAX_TEXT_CHARS = 120_000;
const HEAD_TEXT_CHARS = 80_000;
const TAIL_TEXT_CHARS = 40_000;

function clampAttachmentLimitMB(mb: number | undefined): number {
  if (typeof mb !== "number" || !Number.isFinite(mb) || mb <= 0) {
    return DEFAULT_MAX_ATTACHMENT_MB;
  }
  return Math.max(MIN_MAX_ATTACHMENT_MB, Math.min(MAX_MAX_ATTACHMENT_MB, Math.round(mb)));
}

function formatTooLargeReason(fileBytes: number, limitMB: number, lang: LanguageCode): string {
  return lang === "zh-CN"
    ? `文件体积过大（${formatBytesShort(fileBytes)} > ${limitMB} MB），可在「设置 → 会话」中调大单附件上限后重新上传。`
    : `File too large (${formatBytesShort(fileBytes)} > ${limitMB} MB). Increase Max Attachment Size in Settings -> Sessions and re-upload.`;
}

export interface PreparedAttachmentsResult {
  accepted: ChatAttachment[];
  rejected: Array<{ name: string; reason: string }>;
}

function formatBytesShort(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 1024) return `${Math.max(0, Math.round(bytes))} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function inferImageMime(file: File): string {
  if (file.type && file.type.startsWith("image/")) return file.type.toLowerCase();
  const lower = file.name.toLowerCase();
  if (lower.endsWith(".png")) return "image/png";
  if (lower.endsWith(".jpg") || lower.endsWith(".jpeg")) return "image/jpeg";
  if (lower.endsWith(".webp")) return "image/webp";
  if (lower.endsWith(".gif")) return "image/gif";
  if (lower.endsWith(".bmp")) return "image/bmp";
  if (lower.endsWith(".svg")) return "image/svg+xml";
  return "";
}

function inferVideoMime(file: File): string {
  if (file.type && file.type.startsWith("video/")) return file.type.toLowerCase();
  const lower = file.name.toLowerCase();
  if (lower.endsWith(".mp4") || lower.endsWith(".m4v")) return "video/mp4";
  if (lower.endsWith(".webm")) return "video/webm";
  if (lower.endsWith(".mov")) return "video/quicktime";
  if (lower.endsWith(".mkv")) return "video/x-matroska";
  if (lower.endsWith(".avi")) return "video/x-msvideo";
  return "";
}

function readRawDataURL(file: File, fallbackMime: string): Promise<string> {
  return new Promise((resolve) => {
    const reader = new FileReader();
    reader.onload = () => {
      const rawUrl = typeof reader.result === "string" ? reader.result : "";
      const fixedUrl = rawUrl.startsWith("data:application/octet-stream;base64,")
        ? `data:${fallbackMime};base64,${rawUrl.slice("data:application/octet-stream;base64,".length)}`
        : rawUrl;
      resolve(fixedUrl);
    };
    reader.onerror = () => resolve("");
    reader.readAsDataURL(file);
  });
}

function bytesToBase64(bytes: Uint8Array): string {
  let binary = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(binary);
}

// Convert only formats Go stdlib image package cannot decode natively (WebP/BMP/SVG) into PNG;
// PNG/JPEG/GIF pass straight to the single Go backend pipeline (which owns resizing & GIF 3-frame sampling).
function convertNonStdlibImageToPNG(file: File, maxImageSide = 2048): Promise<string> {
  if (typeof document === "undefined" || typeof URL === "undefined" || typeof URL.createObjectURL !== "function") {
    return Promise.resolve("");
  }
  return new Promise((resolve) => {
    const objUrl = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => {
      const canvas = document.createElement("canvas");
      try {
        const srcW = img.naturalWidth || img.width || 1;
        const srcH = img.naturalHeight || img.height || 1;
        const capSide = maxImageSide > 0 ? Math.min(maxImageSide, 4096) : 4096;
        let w = srcW;
        let h = srcH;
        if (Math.max(srcW, srcH) > capSide) {
          if (srcW >= srcH) {
            w = capSide;
            h = Math.max(1, Math.round((srcH * capSide) / srcW));
          } else {
            h = capSide;
            w = Math.max(1, Math.round((srcW * capSide) / srcH));
          }
        }
        canvas.width = w;
        canvas.height = h;
        const ctx = canvas.getContext("2d");
        if (ctx) {
          ctx.drawImage(img, 0, 0, w, h);
          const pngUrl = canvas.toDataURL("image/png");
          resolve(pngUrl);
          return;
        }
      } catch {
        // Fallback below
      } finally {
        canvas.width = 0;
        canvas.height = 0;
        URL.revokeObjectURL(objUrl);
      }
      resolve("");
    };
    img.onerror = () => {
      URL.revokeObjectURL(objUrl);
      resolve("");
    };
    img.src = objUrl;
  });
}

function clampExtractedText(raw: string, fileSize: number): { text: string; truncated: boolean; totalChars: number } {
  const cleaned = raw.replace(/\r\n/g, "\n");
  const codePoints = Array.from(cleaned);
  if (codePoints.length <= MAX_TEXT_CHARS) {
    return { text: cleaned, truncated: false, totalChars: codePoints.length };
  }
  const omitted = codePoints.length - HEAD_TEXT_CHARS - TAIL_TEXT_CHARS;
  const head = codePoints.slice(0, HEAD_TEXT_CHARS).join("");
  const tail = codePoints.slice(codePoints.length - TAIL_TEXT_CHARS).join("");
  return {
    text: `${head}\n\n... [truncated: omitted ${omitted.toLocaleString()} middle chars from ${formatBytesShort(fileSize)}; sent first ${HEAD_TEXT_CHARS.toLocaleString()} + last ${TAIL_TEXT_CHARS.toLocaleString()} chars] ...\n\n${tail}`,
    truncated: true,
    totalChars: codePoints.length,
  };
}

function detectUTF16BOM(sample: Uint8Array): "utf-16le" | "utf-16be" | null {
  if (sample.length >= 2) {
    if (sample[0] === 0xff && sample[1] === 0xfe) return "utf-16le";
    if (sample[0] === 0xfe && sample[1] === 0xff) return "utf-16be";
  }
  return null;
}

type LegacyEncodingName = "gb18030" | "shift_jis" | "big5" | "windows-1252";

function normalizeDeclaredEncoding(raw: string): LegacyEncodingName | "utf-8" | null {
  const norm = raw.trim().toLowerCase().replace(/_/g, "-");
  if (norm === "utf-8" || norm === "utf8") return "utf-8";
  if (norm === "gb18030" || norm === "gbk" || norm === "gb2312" || norm === "cp936" || norm === "x-gbk") {
    return "gb18030";
  }
  if (norm === "shift-jis" || norm === "sjis" || norm === "cp932" || norm === "ms932" || norm === "windows-31j") {
    return "shift_jis";
  }
  if (norm === "big5" || norm === "big5-hkscs" || norm === "cp950") {
    return "big5";
  }
  if (norm === "windows-1252" || norm === "cp1252" || norm === "latin1" || norm === "iso-8859-1") {
    return "windows-1252";
  }
  return null;
}

// Mirror core/tool/encoding.go header declaration sniffing (Python PEP 263, XML prolog, HTML meta charset) on non-UTF-8 byte streams (S6).
function sniffDeclaredEncoding(rawBytes: Uint8Array): LegacyEncodingName | null {
  const headLen = Math.min(rawBytes.length, 4096);
  const latin = new TextDecoder("latin1").decode(rawBytes.subarray(0, headLen));
  const lines = latin.split(/\r?\n/);
  const firstTwo = lines.slice(0, 2).join("\n");
  const pyMatch = /coding[:=]\s*([-\w.]+)/i.exec(firstTwo);
  if (pyMatch?.[1]) {
    const mapped = normalizeDeclaredEncoding(pyMatch[1]);
    if (mapped && mapped !== "utf-8") return mapped;
  }
  const xmlMatch = /<\?xml[^>]*encoding\s*=\s*["']([^"']+)["']/i.exec(latin);
  if (xmlMatch?.[1]) {
    const mapped = normalizeDeclaredEncoding(xmlMatch[1]);
    if (mapped && mapped !== "utf-8") return mapped;
  }
  const htmlMatch = /<meta[^>]*charset\s*=\s*["']?\s*([-\w.]+)/i.exec(latin);
  if (htmlMatch?.[1]) {
    const mapped = normalizeDeclaredEncoding(htmlMatch[1]);
    if (mapped && mapped !== "utf-8") return mapped;
  }
  return null;
}

// Mirror core/tool/encoding.go evaluateDecodedScore so Shift-JIS, Big5, GB18030, and Windows-1252 previews match backend DetectAndDecode (S6).
function evaluateLegacyDecodedScore(rawBytes: Uint8Array, text: string, enc: LegacyEncodingName): { score: number; ok: boolean } {
  let total = 0;
  let invalid = 0;
  let ctrl = 0;
  let nonASCII = 0;
  let latinRun = 0;
  let score = 0;

  for (const ch of text) {
    const cp = ch.codePointAt(0) ?? 0;
    total++;
    if (cp === 0xfffd) {
      invalid++;
      continue;
    }
    if (cp < 0x20 && cp !== 9 && cp !== 10 && cp !== 13 && cp !== 12) {
      ctrl++;
      score -= 12;
      latinRun = 0;
      continue;
    }
    if (cp >= 0x7f && cp <= 0x9f) {
      ctrl++;
      score -= 10;
      latinRun = 0;
      continue;
    }
    if (cp < 0x7f) {
      score += 0.6;
      latinRun = 0;
      continue;
    }
    nonASCII++;
    if (cp >= 0x4e00 && cp <= 0x9fff) {
      score += 7.0;
      latinRun = 0;
    } else if (cp >= 0x3040 && cp <= 0x30ff) {
      score += enc === "shift_jis" ? 10.0 : 3.0;
      latinRun = 0;
    } else if ((cp >= 0x3000 && cp <= 0x303f) || (cp >= 0xff01 && cp <= 0xff60)) {
      score += 5.0;
      latinRun = 0;
    } else if (
      (cp >= 0x00a0 && cp <= 0x024f) ||
      cp === 0x20ac ||
      cp === 0x2014 ||
      cp === 0x2013 ||
      cp === 0x201c ||
      cp === 0x201d ||
      cp === 0x2019
    ) {
      if (enc === "windows-1252") {
        latinRun++;
        score += latinRun >= 3 ? -3.5 : 1.6;
      } else {
        score += 0.4;
        latinRun = 0;
      }
    } else {
      score += 0.2;
      latinRun = 0;
    }
  }

  if (total === 0 || invalid > 0) return { score: -1e9, ok: false };
  if (ctrl / total > 0.1) return { score: -1e9, ok: false };

  if (enc === "gb18030" && rawBytes.length >= 2) {
    let gbPairs = 0;
    for (let i = 0; i + 1 < rawBytes.length; i++) {
      if (rawBytes[i] >= 0xb0 && rawBytes[i] <= 0xd7 && rawBytes[i + 1] >= 0xa1 && rawBytes[i + 1] <= 0xfe) {
        gbPairs++;
        i++;
      }
    }
    score += gbPairs * 2.5;
  }
  if (enc === "windows-1252" && nonASCII > 0) {
    score -= 0.5;
  }
  return { score: score / Math.max(1, rawBytes.length), ok: true };
}

// Strict BOM -> UTF-8 -> header declaration -> multi-encoding byte scorer matching core/tool/encoding.go DetectAndDecode (C3/S6).
export function decodeTextBytesForPreview(rawBytes: Uint8Array): { text: string; encoding: string } {
  if (rawBytes.length === 0) return { text: "", encoding: "utf-8" };
  if (rawBytes.length >= 3 && rawBytes[0] === 0xef && rawBytes[1] === 0xbb && rawBytes[2] === 0xbf) {
    try {
      return { text: new TextDecoder("utf-8", { fatal: true }).decode(rawBytes.subarray(3)), encoding: "utf-8-bom" };
    } catch {
      // fall through
    }
  }
  const utf16 = detectUTF16BOM(rawBytes);
  if (utf16) {
    return { text: new TextDecoder(utf16, { fatal: false }).decode(rawBytes), encoding: utf16 };
  }
  try {
    return { text: new TextDecoder("utf-8", { fatal: true }).decode(rawBytes), encoding: "utf-8" };
  } catch {
    // Non-UTF-8 legacy encoding; check explicit header declarations before byte scoring.
  }

  const declared = sniffDeclaredEncoding(rawBytes);
  if (declared) {
    try {
      const decoded = new TextDecoder(declared, { fatal: true }).decode(rawBytes);
      if (!decoded.includes("\ufffd")) {
        return { text: decoded, encoding: declared };
      }
    } catch {
      // Fall through to multi-encoding byte scorer.
    }
  }

  const maxSample = 256 * 1024;
  let sample = rawBytes;
  if (rawBytes.length > maxSample) {
    let cut = maxSample;
    const minCut = Math.max(cut - 64, 0);
    while (cut > minCut && rawBytes[cut - 1] >= 0x80) cut--;
    sample = rawBytes.subarray(0, cut);
  }

  const candidates: LegacyEncodingName[] = ["gb18030", "shift_jis", "big5", "windows-1252"];
  const scored: Array<{ enc: LegacyEncodingName; text: string; score: number }> = [];
  for (const enc of candidates) {
    try {
      let decoded = new TextDecoder(enc, { fatal: true }).decode(sample);
      if (sample.length < rawBytes.length && decoded.endsWith("\ufffd")) {
        decoded = decoded.slice(0, -1);
      }
      const { score, ok } = evaluateLegacyDecodedScore(sample, decoded, enc);
      if (ok) {
        scored.push({ enc, text: decoded, score });
      }
    } catch {
      // Invalid byte sequence for this candidate.
    }
  }

  if (scored.length > 0) {
    scored.sort((a, b) => b.score - a.score);
    if (sample.length === rawBytes.length) {
      return { text: scored[0].text, encoding: scored[0].enc };
    }
    let bestFull: { text: string; enc: LegacyEncodingName; score: number } | null = null;
    for (const cand of scored) {
      try {
        const fullText = new TextDecoder(cand.enc, { fatal: true }).decode(rawBytes);
        const { score, ok } = evaluateLegacyDecodedScore(rawBytes, fullText, cand.enc);
        if (ok && (!bestFull || score > bestFull.score)) {
          bestFull = { text: fullText, enc: cand.enc, score };
        }
      } catch {
        // Ignore candidate that fails on tail bytes.
      }
    }
    if (bestFull) {
      return { text: bestFull.text, encoding: bestFull.enc };
    }
  }
  return { text: new TextDecoder("utf-8", { fatal: false }).decode(rawBytes), encoding: "utf-8" };
}

// Compute full 64-char SHA-256 hex digest using WebCrypto (with deterministic pure-JS fallback when subtle is absent).
async function sha256HexBytes(data: Uint8Array): Promise<string> {
  if (typeof globalThis.crypto?.subtle?.digest === "function") {
    try {
      const copy = new Uint8Array(data.byteLength);
      copy.set(data);
      const buf = await globalThis.crypto.subtle.digest("SHA-256", copy.buffer);
      return Array.from(new Uint8Array(buf))
        .map((b) => b.toString(16).padStart(2, "0"))
        .join("");
    } catch {
      // Fall back to pure-JS SHA-256 below.
    }
  }
  return sha256PureJS(data);
}

const SHA256_K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

function sha256PureJS(msg: Uint8Array): string {
  const len = msg.length;
  const bitLenHi = Math.floor((len * 8) / 0x100000000);
  const bitLenLo = (len * 8) >>> 0;
  const paddedLen = ((len + 9 + 63) >> 6) << 6;
  const buf = new Uint8Array(paddedLen);
  buf.set(msg);
  buf[len] = 0x80;
  const dv = new DataView(buf.buffer);
  dv.setUint32(paddedLen - 8, bitLenHi, false);
  dv.setUint32(paddedLen - 4, bitLenLo, false);

  let h0 = 0x6a09e667, h1 = 0xbb67ae85, h2 = 0x3c6ef372, h3 = 0xa54ff53a;
  let h4 = 0x510e527f, h5 = 0x9b05688c, h6 = 0x1f83d9ab, h7 = 0x5be0cd19;
  const w = new Uint32Array(64);
  for (let off = 0; off < paddedLen; off += 64) {
    for (let i = 0; i < 16; i++) w[i] = dv.getUint32(off + i * 4, false);
    for (let i = 16; i < 64; i++) {
      const s0 = ((w[i - 15] >>> 7) | (w[i - 15] << 25)) ^ ((w[i - 15] >>> 18) | (w[i - 15] << 14)) ^ (w[i - 15] >>> 3);
      const s1 = ((w[i - 2] >>> 17) | (w[i - 2] << 15)) ^ ((w[i - 2] >>> 19) | (w[i - 2] << 13)) ^ (w[i - 2] >>> 10);
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }
    let a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
    for (let i = 0; i < 64; i++) {
      const S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
      const ch = (e & f) ^ (~e & g);
      const t1 = (h + S1 + ch + SHA256_K[i] + w[i]) >>> 0;
      const S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const t2 = (S0 + maj) >>> 0;
      h = g; g = f; f = e; e = (d + t1) >>> 0;
      d = c; c = b; b = a; a = (t1 + t2) >>> 0;
    }
    h0 = (h0 + a) >>> 0; h1 = (h1 + b) >>> 0; h2 = (h2 + c) >>> 0; h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0; h5 = (h5 + f) >>> 0; h6 = (h6 + g) >>> 0; h7 = (h7 + h) >>> 0;
  }
  return [h0, h1, h2, h3, h4, h5, h6, h7].map((v) => v.toString(16).padStart(8, "0")).join("");
}

const MAX_OFFICE_XML_BYTES = 32 * 1024 * 1024;

async function extractDocxText(bytes: Uint8Array): Promise<string> {
  const { default: JSZip } = await import("jszip");
  const zip = await JSZip.loadAsync(bytes);
  const entry = zip.file("word/document.xml");
  if (!entry) return "";
  const docBytes = await entry.async("uint8array");
  if (docBytes.byteLength > MAX_OFFICE_XML_BYTES) {
    throw new Error("Office document exceeds safe uncompressed XML size limit.");
  }
  const docXml = new TextDecoder("utf-8", { fatal: false }).decode(docBytes);
  const doc = new DOMParser().parseFromString(docXml, "application/xml");
  const paragraphs = Array.from(doc.getElementsByTagNameNS("*", "p"));
  const lines: string[] = [];
  for (const p of paragraphs) {
    const runs = Array.from(p.getElementsByTagNameNS("*", "t"))
      .map((n) => n.textContent ?? "")
      .join("");
    if (runs.trim()) lines.push(runs);
  }
  return lines.join("\n");
}

interface ExtractedDocResult {
  text: string;
  partial: boolean;
  partialKind?: "pdf" | "unreadable_pdf" | "pptx";
  processed?: number;
  total?: number;
}

async function extractPptxText(bytes: Uint8Array): Promise<ExtractedDocResult> {
  const { default: JSZip } = await import("jszip");
  const zip = await JSZip.loadAsync(bytes);
  const slidePaths = Object.keys(zip.files)
    .filter((p) => /^ppt\/slides\/slide\d+\.xml$/i.test(p))
    .sort((a, b) => {
      const na = Number(a.match(/slide(\d+)\.xml$/i)?.[1] ?? 0);
      const nb = Number(b.match(/slide(\d+)\.xml$/i)?.[1] ?? 0);
      return na - nb;
    });
  const out: string[] = [];
  let totalXmlBytes = 0;
  let processed = 0;
  let partial = false;
  for (let i = 0; i < slidePaths.length; i++) {
    const entry = zip.file(slidePaths[i]);
    if (!entry) continue;
    const rawSlide = await entry.async("uint8array");
    totalXmlBytes += rawSlide.byteLength;
    if (totalXmlBytes > MAX_OFFICE_XML_BYTES) {
      partial = true;
      break;
    }
    processed++;
    const xml = new TextDecoder("utf-8", { fatal: false }).decode(rawSlide);
    const doc = new DOMParser().parseFromString(xml, "application/xml");
    const texts = Array.from(doc.getElementsByTagNameNS("*", "t"))
      .map((n) => n.textContent ?? "")
      .filter((s) => s.trim().length > 0);
    if (texts.length > 0) {
      out.push(`--- Slide ${i + 1} ---\n${texts.join(" ")}`);
    }
  }
  return {
    text: out.join("\n\n"),
    partial,
    partialKind: partial ? "pptx" : undefined,
    processed,
    total: slidePaths.length,
  };
}

async function extractXlsxText(bytes: Uint8Array): Promise<string> {
  const { read: readXlsx, utils: xlsxUtils } = await import("xlsx");
  const wb = readXlsx(bytes, { type: "array", cellFormula: false, cellHTML: false, bookVBA: false });
  const sections: string[] = [];
  for (const sheetName of wb.SheetNames) {
    const ws = wb.Sheets[sheetName];
    if (!ws) continue;
    const csv = xlsxUtils.sheet_to_csv(ws, { blankrows: false }).trim();
    if (csv) {
      sections.push(`--- Sheet: ${sheetName} ---\n${csv}`);
    }
  }
  return sections.join("\n\n");
}

const MAX_INFLATE_OUTPUT_BYTES = 16 * 1024 * 1024;

type InflateResult =
  | { status: "ok"; data: Uint8Array }
  | { status: "exceeded" }
  | { status: "failed" };

// True 1:1 ISO-8859-1 raw byte-to-codepoint conversion (0x00..0xFF), never using WHATWG TextDecoder("latin1") which maps to Windows-1252 and corrupts 0x80..0x9F bytes like zlib 0x9C (P1-6).
function bytesToRawISO88591(data: Uint8Array): string {
  const chunkSize = 0x8000;
  let out = "";
  for (let i = 0; i < data.length; i += chunkSize) {
    out += String.fromCharCode(...data.subarray(i, i + chunkSize));
  }
  return out;
}

async function inflateBytesDetailed(data: Uint8Array): Promise<InflateResult> {
  if (typeof DecompressionStream === "undefined") return { status: "failed" };
  let sawExceeded = false;
  for (const fmt of ["deflate", "deflate-raw"] as const) {
    try {
      const ds = new DecompressionStream(fmt);
      const stream = new Blob([data as unknown as BlobPart]).stream().pipeThrough(ds);
      const reader = stream.getReader();
      const chunks: Uint8Array[] = [];
      let total = 0;
      let exceeded = false;
      try {
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          if (!value || value.byteLength === 0) continue;
          total += value.byteLength;
          if (total > MAX_INFLATE_OUTPUT_BYTES) {
            exceeded = true;
            await reader.cancel().catch(() => {});
            break;
          }
          chunks.push(value);
        }
      } finally {
        reader.releaseLock();
      }
      if (exceeded) {
        sawExceeded = true;
        continue;
      }
      if (total > 0) {
        const merged = new Uint8Array(total);
        let offset = 0;
        for (const c of chunks) {
          merged.set(c, offset);
          offset += c.byteLength;
        }
        return { status: "ok", data: merged };
      }
    } catch {
      // Try next format.
    }
  }
  return sawExceeded ? { status: "exceeded" } : { status: "failed" };
}

// Both literal and hex operands carry bytes. Only a BOM gives us a reliable
// Unicode encoding here. Never register binary glyph IDs as extracted text.
function decodePdfTextBytes(raw: string): string | null {
  if (!/[^\t\n\r\x20-\x7e]/.test(raw)) return raw;
  const utf16 = detectUTF16BOM(Uint8Array.of(raw.charCodeAt(0), raw.charCodeAt(1)));
  if (!utf16) return null;
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  try {
    const text = new TextDecoder(utf16, { fatal: true }).decode(bytes);
    return /[\x00-\x08\x0b\x0c\x0e-\x1f\x7f-\x9f]/.test(text) ? null : text;
  } catch {
    return null;
  }
}

function decodePdfHexString(source: string): string | null {
  const hex = source.replace(/[\x00\t\n\f\r ]/g, "");
  if (/[^0-9a-f]/i.test(hex)) return null;
  const bytes = new Uint8Array(Math.ceil(hex.length / 2));
  for (let i = 0; i < hex.length; i += 2) {
    bytes[i / 2] = Number.parseInt(hex.slice(i, i + 2).padEnd(2, "0"), 16);
  }
  return decodePdfTextBytes(bytesToRawISO88591(bytes));
}

// Read PDF strings before looking for operators. A literal may contain balanced
// parentheses, array delimiters and even the text "] TJ".
function decodePdfTextOperators(content: string): { lines: string[]; partial: boolean } {
  const lines: string[] = [];
  let partial = false;
  let i = 0;
  const escapes: Record<string, string> = {
    n: "\n", r: "\r", t: "\t", b: "\b", f: "\f",
  };
  function readLiteral(): string {
    let depth = 1;
    let text = "";
    let start = i;
    while (i < content.length) {
      const c = content[i++];
      if (c === "(") depth++;
      if (c === ")" && --depth === 0) return text + content.slice(start, i - 1);
      if (c !== "\\" && c !== "\r") continue;
      text += content.slice(start, i - 1);
      if (c === "\r") {
        if (content[i] === "\n") i++;
        text += "\n";
      } else if (i < content.length) {
        const e = content[i++];
        if (e === "\r" || e === "\n") {
          if (e === "\r" && content[i] === "\n") i++;
        } else if (e >= "0" && e <= "7") {
          const octalStart = i - 1;
          while (i - octalStart < 3 && content[i] >= "0" && content[i] <= "7") i++;
          text += String.fromCharCode(Number.parseInt(content.slice(octalStart, i), 8) & 0xff);
        } else {
          text += escapes[e] ?? e;
        }
      }
      start = i;
    }
    partial = true;
    return "";
  }

  const whitespace = /[\x00\t\n\f\r ]/;
  const delimiter = /[\x00\t\n\f\r ()<>\[\]{}/%]/;
  const spacing = /^[+-]?(?:\d+\.?\d*|\.\d+)$/;
  let stringOperand: string | undefined;
  let arrayOperand: string | undefined;
  let depth = 0;
  let validArray = true;
  let numbers = 0;
  let spacingOperands = 0;
  while (i < content.length) {
    const c = content[i++];
    if (whitespace.test(c)) continue;
    if (c === "%") {
      while (i < content.length && content[i] !== "\r" && content[i] !== "\n") i++;
      continue;
    }
    if (c === "[") {
      if (depth++ === 0) {
        numbers = 0;
        stringOperand = undefined;
        arrayOperand = "";
        validArray = true;
      } else {
        validArray = false;
      }
      continue;
    }
    if (c === "]" && depth > 0) {
      depth--;
      continue;
    }
    if (c === "(" || (c === "<" && content[i] !== "<")) {
      let value: string | null;
      if (c === "(") {
        value = decodePdfTextBytes(readLiteral());
      } else {
        const end = content.indexOf(">", i);
        if (end < 0) {
          partial = true;
          break;
        }
        value = decodePdfHexString(content.slice(i, end));
        i = end + 1;
      }
      if (depth > 0) {
        if (value === null) validArray = false;
        arrayOperand += value ?? "";
      } else {
        spacingOperands = numbers;
        numbers = 0;
        stringOperand = value ?? undefined;
        arrayOperand = undefined;
      }
      continue;
    }
    const start = i - 1;
    if (c === "<" && content[i] === "<") i++;
    else if (c === "/" || !delimiter.test(c)) {
      while (i < content.length && !delimiter.test(content[i])) i++;
    }
    const word = content.slice(start, i);
    if (depth > 0) {
      if (!spacing.test(word)) validArray = false;
      continue;
    }
    // A double quote takes word spacing, character spacing and a string, in that order.
    if (word === "Tj" || word === "TJ" || word === "'" || word === '"') {
      const value = word === "TJ" ? arrayOperand : stringOperand;
      if (value === undefined || (word === '"' && spacingOperands !== 2)) {
        partial = true;
      } else {
        if (word === "TJ" && !validArray) partial = true;
        if (value.trim()) lines.push(value.trim());
      }
    }
    numbers = spacing.test(word) ? numbers + 1 : 0;
    stringOperand = undefined;
    arrayOperand = undefined;
  }
  return { lines, partial: partial || depth !== 0 };
}

const MAX_PDF_STREAMS = 160;
const PDF_KW_STREAM = new Uint8Array([0x73, 0x74, 0x72, 0x65, 0x61, 0x6d]); // "stream"
const PDF_KW_ENDSTREAM = new Uint8Array([0x65, 0x6e, 0x64, 0x73, 0x74, 0x72, 0x65, 0x61, 0x6d]); // "endstream"

function findAsciiBytes(haystack: Uint8Array, needle: Uint8Array, from: number): number {
  const limit = haystack.length - needle.length;
  outer: for (let i = Math.max(0, from); i <= limit; i++) {
    for (let j = 0; j < needle.length; j++) {
      if (haystack[i + j] !== needle[j]) continue outer;
    }
    return i;
  }
  return -1;
}

function isPdfDelimiterOrWS(b: number): boolean {
  return b === 0x20 || b === 0x09 || b === 0x0a || b === 0x0d || b === 0x0c || b === 0x3e || b === 0x5d;
}

function parsePdfStreamDict(dictText: string): {
  length: number | null;
  filters: string[];
  isImage: boolean;
} {
  let length: number | null = null;
  const lenMatch = /\/Length\s+(\d+)(?!\s+\d+\s+R\b)/.exec(dictText);
  if (lenMatch?.[1]) {
    const n = Number(lenMatch[1]);
    if (Number.isSafeInteger(n) && n >= 0) length = n;
  }
  const filters: string[] = [];
  const arrMatch = /\/Filter\s*\[([^\]]*)\]/.exec(dictText);
  if (arrMatch?.[1]) {
    const nameRe = /\/([A-Za-z0-9]+)/g;
    let nm: RegExpExecArray | null;
    while ((nm = nameRe.exec(arrMatch[1])) !== null) {
      filters.push(nm[1]);
    }
  } else {
    const singleMatch = /\/Filter\s*\/([A-Za-z0-9]+)/.exec(dictText);
    if (singleMatch?.[1]) {
      filters.push(singleMatch[1]);
    }
  }
  const isImage = /\/Subtype\s*\/Image\b/.test(dictText);
  return { length, filters, isImage };
}

function looksLikeZlibHeader(b: Uint8Array): boolean {
  if (b.length < 2 || b[0] !== 0x78) return false;
  return b[1] === 0x01 || b[1] === 0x5e || b[1] === 0x9c || b[1] === 0xda;
}

// Extract PDF text directly from raw Uint8Array byte ranges honoring /Length and /Filter (P1-6/R5).
// Never passes raw compressed binary through Windows-1252/latin1 decoding, never treats failed compressed streams as plaintext,
// and explicitly marks partial=true whenever streams exceed limits, fail decompression, or use unsupported filters.
async function extractPdfText(bytes: Uint8Array): Promise<ExtractedDocResult> {
  const extracted: string[] = [];
  let cursor = 0;
  let totalStreams = 0;
  let processedOK = 0;
  let skippedOversize = 0;
  let failedStreams = 0;
  let unsupportedStreams = 0;

  while (cursor < bytes.length) {
    const kwIdx = findAsciiBytes(bytes, PDF_KW_STREAM, cursor);
    if (kwIdx < 0) break;
    // Reject substrings like "endstream" or identifiers ending in "stream".
    if (kwIdx > 0 && !isPdfDelimiterOrWS(bytes[kwIdx - 1])) {
      cursor = kwIdx + 1;
      continue;
    }
    const afterKw = kwIdx + PDF_KW_STREAM.length;
    if (afterKw >= bytes.length) break;
    let dataStart = -1;
    if (bytes[afterKw] === 0x0d && afterKw + 1 < bytes.length && bytes[afterKw + 1] === 0x0a) {
      dataStart = afterKw + 2;
    } else if (bytes[afterKw] === 0x0a) {
      dataStart = afterKw + 1;
    } else if (bytes[afterKw] === 0x0d) {
      dataStart = afterKw + 1;
    } else {
      cursor = afterKw;
      continue;
    }

    // Parse enclosing << ... >> stream dictionary immediately preceding "stream".
    const dictWindowStart = Math.max(0, kwIdx - 1024);
    const dictWindow = bytesToRawISO88591(bytes.subarray(dictWindowStart, kwIdx));
    const dictOpen = dictWindow.lastIndexOf("<<");
    const dictText = dictOpen >= 0 ? dictWindow.slice(dictOpen) : "";
    const meta = parsePdfStreamDict(dictText);

    // Resolve exact raw byte range [dataStart, dataEnd) directly inside Uint8Array.
    let dataEnd = -1;
    let nextCursor = dataStart;
    if (meta.length !== null && dataStart + meta.length <= bytes.length) {
      let checkPos = dataStart + meta.length;
      while (checkPos < bytes.length && (bytes[checkPos] === 0x0d || bytes[checkPos] === 0x0a || bytes[checkPos] === 0x20)) {
        checkPos++;
      }
      const endCheck = findAsciiBytes(bytes, PDF_KW_ENDSTREAM, checkPos);
      if (endCheck === checkPos) {
        dataEnd = dataStart + meta.length;
        nextCursor = endCheck + PDF_KW_ENDSTREAM.length;
      }
    }
    if (dataEnd < 0) {
      const endIdx = findAsciiBytes(bytes, PDF_KW_ENDSTREAM, dataStart);
      if (endIdx < 0) {
        totalStreams++;
        failedStreams++;
        break;
      }
      dataEnd = endIdx;
      if (dataEnd >= dataStart + 2 && bytes[dataEnd - 2] === 0x0d && bytes[dataEnd - 1] === 0x0a) {
        dataEnd -= 2;
      } else if (dataEnd >= dataStart + 1 && (bytes[dataEnd - 1] === 0x0a || bytes[dataEnd - 1] === 0x0d)) {
        dataEnd -= 1;
      }
      nextCursor = endIdx + PDF_KW_ENDSTREAM.length;
    }
    cursor = nextCursor;

    // Ignore embedded raster image XObjects so images in text PDFs do not falsely flag text extraction as partial.
    if (
      meta.isImage &&
      meta.filters.some((f) => /^(DCTDecode|JPXDecode|JBIG2Decode|CCITTFaxDecode)$/i.test(f))
    ) {
      continue;
    }

    totalStreams++;
    if (totalStreams > MAX_PDF_STREAMS) {
      continue;
    }

    const rawSlice = bytes.subarray(dataStart, dataEnd);
    if (rawSlice.byteLength === 0) {
      processedOK++;
      continue;
    }
    if (rawSlice.byteLength > 2 * 1024 * 1024) {
      skippedOversize++;
      continue;
    }

    let textChunk = "";
    if (meta.filters.length > 0) {
      const isSingleFlate = meta.filters.length === 1 && /^FlateDecode$/i.test(meta.filters[0]);
      if (!isSingleFlate) {
        unsupportedStreams++;
        continue;
      }
      const inf = await inflateBytesDetailed(rawSlice);
      if (inf.status !== "ok") {
        failedStreams++;
        continue;
      }
      textChunk = bytesToRawISO88591(inf.data);
    } else if (looksLikeZlibHeader(rawSlice)) {
      const inf = await inflateBytesDetailed(rawSlice);
      if (inf.status === "ok") {
        textChunk = bytesToRawISO88591(inf.data);
      } else if (inf.status === "exceeded") {
        failedStreams++;
        continue;
      } else {
        textChunk = bytesToRawISO88591(rawSlice);
      }
    } else {
      textChunk = bytesToRawISO88591(rawSlice);
    }

    if (textChunk.includes("Tj") || textChunk.includes("TJ") || (!meta.isImage && /['"]/.test(textChunk))) {
      const decoded = decodePdfTextOperators(textChunk);
      if (decoded.lines.length > 0) extracted.push(decoded.lines.join(" "));
      if (decoded.partial) {
        unsupportedStreams++;
        continue;
      }
    }
    processedOK++;
  }

  const partial =
    totalStreams > MAX_PDF_STREAMS || skippedOversize > 0 || failedStreams > 0 || unsupportedStreams > 0;
  return {
    text: extracted.join("\n").trim(),
    partial,
    partialKind: failedStreams || unsupportedStreams ? "unreadable_pdf" : partial ? "pdf" : undefined,
    processed: processedOK,
    total: totalStreams,
  };
}

function sniffLooksText(sample: Uint8Array): boolean {
  if (detectUTF16BOM(sample) !== null) return true;
  const limit = Math.min(sample.length, 8192);
  let suspicious = 0;
  for (let i = 0; i < limit; i++) {
    const b = sample[i];
    if (b === 0) return false;
    if (b < 32 && b !== 9 && b !== 10 && b !== 12 && b !== 13 && b !== 27) {
      suspicious++;
    }
  }
  return limit === 0 || suspicious / limit < 0.05;
}

const VIDEO_LOAD_TIMEOUT_MS = 4000;
const VIDEO_SEEK_TIMEOUT_MS = 2500;
const MAX_VIDEO_EXTRACTED_FRAMES = 8;

export function computeAdaptiveVideoTimestamps(durationSec: number): number[] {
  if (!Number.isFinite(durationSec) || durationSec <= 0) return [];
  const count =
    durationSec <= 5
      ? 3
      : durationSec <= 20
        ? 5
        : durationSec <= 45
          ? 6
          : MAX_VIDEO_EXTRACTED_FRAMES;
  const maxT = Math.max(0, durationSec - 0.1);
  if (count <= 1) return [0];
  const out: number[] = [];
  for (let i = 0; i < count; i++) {
    out.push((maxT * i) / (count - 1));
  }
  return out;
}

// Primary WebView native video keyframe extraction with H.265 zero-size black-frame guard and strict decoder teardown (P3-1).
export async function extractVideoFramesInBrowser(
  file: File,
  maxImageSide = 2048,
): Promise<Array<{ label: string; dataUrl: string }> | null> {
  if (typeof document === "undefined" || typeof URL === "undefined" || typeof URL.createObjectURL !== "function") {
    return null;
  }
  const blobUrl = URL.createObjectURL(file);
  const video = document.createElement("video");
  video.preload = "auto";
  video.muted = true;
  video.playsInline = true;
  video.crossOrigin = "anonymous";

  try {
    const loaded = await new Promise<boolean>((resolve) => {
      let settled = false;
      const done = (ok: boolean) => {
        if (settled) return;
        settled = true;
        window.clearTimeout(timer);
        video.removeEventListener("loadeddata", onLoaded);
        video.removeEventListener("error", onError);
        resolve(ok);
      };
      const onLoaded = () => done(true);
      const onError = () => done(false);
      const timer = window.setTimeout(() => done(false), VIDEO_LOAD_TIMEOUT_MS);
      video.addEventListener("loadeddata", onLoaded, { once: true });
      video.addEventListener("error", onError, { once: true });
      video.src = blobUrl;
      video.load();
    });

    // H.265 / missing-codec zero-size guard: reject immediately rather than emitting silent all-black frames.
    if (
      !loaded ||
      !Number.isFinite(video.duration) ||
      video.duration <= 0 ||
      video.videoWidth <= 0 ||
      video.videoHeight <= 0
    ) {
      return null;
    }

    const srcW = video.videoWidth;
    const srcH = video.videoHeight;
    const targetSide = maxImageSide > 0 ? maxImageSide : 0;
    let dstW = srcW;
    let dstH = srcH;
    if (targetSide > 0 && Math.max(srcW, srcH) > targetSide) {
      if (srcW >= srcH) {
        dstW = targetSide;
        dstH = Math.max(1, Math.round((srcH * targetSide) / srcW));
      } else {
        dstH = targetSide;
        dstW = Math.max(1, Math.round((srcW * targetSide) / srcH));
      }
    }

    const canvas = document.createElement("canvas");
    canvas.width = dstW;
    canvas.height = dstH;
    const ctx = canvas.getContext("2d");
    if (!ctx) {
      canvas.width = 0;
      canvas.height = 0;
      return null;
    }

    try {
      const stamps = computeAdaptiveVideoTimestamps(video.duration);
      const frames: Array<{ label: string; dataUrl: string }> = [];
      const HAVE_CURRENT_DATA = typeof HTMLMediaElement !== "undefined" ? HTMLMediaElement.HAVE_CURRENT_DATA : 2;

      for (let i = 0; i < stamps.length; i++) {
        const ts = stamps[i];
        // When video is already positioned at ts (commonly frame 0 at t=0 after loadeddata),
        // Chromium does not fire a redundant 'seeked' event — capture immediately without stalling 2.5s!
        const alreadyAtTarget =
          Math.abs(video.currentTime - ts) < 1e-3 && video.readyState >= HAVE_CURRENT_DATA;
        const seekOk = alreadyAtTarget
          ? true
          : await new Promise<boolean>((resolve) => {
              let settled = false;
              const done = (ok: boolean) => {
                if (settled) return;
                settled = true;
                window.clearTimeout(timer);
                video.removeEventListener("seeked", onSeeked);
                video.removeEventListener("error", onErr);
                resolve(ok);
              };
              const onSeeked = () => done(true);
              const onErr = () => done(false);
              const timer = window.setTimeout(() => done(false), VIDEO_SEEK_TIMEOUT_MS);
              video.addEventListener("seeked", onSeeked, { once: true });
              video.addEventListener("error", onErr, { once: true });
              try {
                video.currentTime = ts;
              } catch {
                done(false);
              }
            });
        if (!seekOk || video.readyState < HAVE_CURRENT_DATA || video.videoWidth <= 0 || video.videoHeight <= 0) {
          continue;
        }
        ctx.drawImage(video, 0, 0, dstW, dstH);
        const dataUrl = canvas.toDataURL("image/jpeg", 0.84);
        if (dataUrl && dataUrl.startsWith("data:image/jpeg;base64,")) {
          frames.push({
            label: `frame ${frames.length + 1}/${stamps.length} · t=${ts.toFixed(1)}s`,
            dataUrl,
          });
        }
      }
      return frames.length > 0 ? frames : null;
    } finally {
      canvas.width = 0;
      canvas.height = 0;
    }
  } catch {
    return null;
  } finally {
    // Always release underlying hardware video decoder slots cleanly.
    video.pause();
    video.removeAttribute("src");
    video.load();
    URL.revokeObjectURL(blobUrl);
  }
}

export async function prepareComposerAttachments(
  fileList: FileList | File[],
  lang: LanguageCode,
  existingCount = 0,
  maxImageSide = 2048,
  maxAttachmentMB = DEFAULT_MAX_ATTACHMENT_MB,
): Promise<PreparedAttachmentsResult> {
  const files = Array.from(fileList);
  const accepted: ChatAttachment[] = [];
  const rejected: Array<{ name: string; reason: string }> = [];
  const limitMB = clampAttachmentLimitMB(maxAttachmentMB);
  const maxFileBytes = limitMB * 1024 * 1024;

  for (const f of files) {
    const name = f.name || "attachment";
    if (existingCount + accepted.length >= MAX_ATTACHMENTS_PER_MESSAGE) {
      rejected.push({
        name,
        reason:
          lang === "zh-CN"
            ? `单条消息最多附加 ${MAX_ATTACHMENTS_PER_MESSAGE} 个文件。`
            : `Maximum ${MAX_ATTACHMENTS_PER_MESSAGE} attachments per message.`,
      });
      continue;
    }
    const lower = name.toLowerCase();

    // 1. Images & GIFs -> single Go backend pipeline handles resizing (user maxImageSide) & GIF 3-frame sampling.
    const imgMime = inferImageMime(f);
    if (imgMime) {
      if (f.size > maxFileBytes) {
        rejected.push({
          name,
          reason: formatTooLargeReason(f.size, limitMB, lang),
        });
        continue;
      }
      const needsPngDecode = imgMime === "image/webp" || imgMime === "image/bmp" || imgMime === "image/svg+xml";
      const dataUrl = needsPngDecode
        ? (await convertNonStdlibImageToPNG(f, maxImageSide)) || (await readRawDataURL(f, imgMime))
        : await readRawDataURL(f, imgMime);
      accepted.push({
        name,
        sizeLabel: formatBytesShort(f.size),
        mimeType: needsPngDecode && dataUrl.startsWith("data:image/png") ? "image/png" : imgMime,
        dataUrl: dataUrl || undefined,
        previewUrl: imgMime === "image/gif" ? URL.createObjectURL(f) : undefined,
      });
      continue;
    }

    // 2. Videos -> Primary WebView native <video>+<canvas> extraction (with H.265 zero-size guard);
    // only fall back to raw dataUrl for optional local ffmpeg when browser codecs cannot decode this container/codec.
    const vidMime = inferVideoMime(f);
    if (vidMime) {
      if (f.size > maxFileBytes) {
        rejected.push({
          name,
          reason: formatTooLargeReason(f.size, limitMB, lang),
        });
        continue;
      }
      const extractedFrames = await extractVideoFramesInBrowser(f, maxImageSide);
      if (extractedFrames && extractedFrames.length > 0) {
        accepted.push({
          name,
          sizeLabel: `${formatBytesShort(f.size)} · ${extractedFrames.length}f`,
          mimeType: vidMime,
          frames: extractedFrames,
          previewUrl: URL.createObjectURL(f),
        });
      } else {
        const dataUrl = await readRawDataURL(f, vidMime);
        accepted.push({
          name,
          sizeLabel: formatBytesShort(f.size),
          mimeType: vidMime,
          dataUrl: dataUrl || undefined,
          previewUrl: URL.createObjectURL(f),
        });
      }
      continue;
    }

    // 3. Office & PDF documents -> extract readable text + retain rawBase64 for click-to-preview in RightPanel.
    if (
      lower.endsWith(".docx") ||
      lower.endsWith(".xlsx") ||
      lower.endsWith(".xls") ||
      lower.endsWith(".pptx") ||
      lower.endsWith(".pdf")
    ) {
      if (f.size > maxFileBytes) {
        rejected.push({
          name,
          reason: formatTooLargeReason(f.size, limitMB, lang),
        });
        continue;
      }
      try {
        const bytes = new Uint8Array(await f.arrayBuffer());
        let docRes: ExtractedDocResult = { text: "", partial: false };
        if (lower.endsWith(".docx")) docRes = { text: await extractDocxText(bytes), partial: false };
        else if (lower.endsWith(".xlsx") || lower.endsWith(".xls")) docRes = { text: await extractXlsxText(bytes), partial: false };
        else if (lower.endsWith(".pptx")) docRes = await extractPptxText(bytes);
        else if (lower.endsWith(".pdf")) docRes = await extractPdfText(bytes);

        if (!docRes.text.trim()) {
          rejected.push({
            name,
            reason:
              lower.endsWith(".pdf")
                ? lang === "zh-CN"
                  ? "未从该 PDF 提取到纯文本（可能是扫描件或特殊编码字体），请截图后作为图片发送。"
                  : "No extractable text found in this PDF (possibly scanned); attach screenshots instead."
                : lang === "zh-CN"
                  ? "文档内容为空或无法解析。"
                  : "Document appears empty or unreadable.",
          });
          continue;
        }
        const fullExtracted = docRes.text.replace(/\r\n/g, "\n");
        const digestHex = await sha256HexBytes(new TextEncoder().encode(fullExtracted));
        const bounded = clampExtractedText(fullExtracted, f.size);
        const sentK = Math.max(1, Math.round((bounded.truncated ? MAX_TEXT_CHARS : bounded.totalChars) / 1000));
        let partialReason: string | undefined;
        if (docRes.partial) {
          const key = docRes.partialKind === "pptx" ? "chat.attach.partial_pptx"
            : docRes.partialKind === "unreadable_pdf" ? "chat.attach.unreadable_pdf"
            : "chat.attach.partial_pdf";
          partialReason = t(lang, key, {
            processed: docRes.processed ?? 0,
            total: docRes.total ?? 0,
          });
        }
        const sizeLabel = docRes.partial
          ? t(lang, "chat.attach.partial_badge", { size: formatBytesShort(f.size) })
          : bounded.truncated
            ? t(lang, "chat.attach.truncated_chars", { size: formatBytesShort(f.size), chars: sentK })
            : `${formatBytesShort(f.size)} · ${sentK}K chars`;
        accepted.push({
          name,
          sizeLabel,
          mimeType: f.type || "application/octet-stream",
          origBytes: f.size,
          sha256: digestHex,
          rawBase64: bytes.byteLength <= MAX_PREVIEW_BIN_BYTES ? bytesToBase64(bytes) : undefined,
          textContent: fullExtracted,
          partial: docRes.partial || undefined,
          partialReason,
        });
      } catch {
        rejected.push({
          name,
          reason:
            lang === "zh-CN" ? "文档解析失败（可能已损坏或加密）。" : "Failed to parse document (corrupt or encrypted).",
        });
      }
      continue;
    }

    // 4. Audio or unsupported archives/executables -> explicit rejection.
    if (
      f.type.startsWith("audio/") ||
      /\.(mp3|wav|ogg|flac|aac|m4a|exe|dll|so|dylib|zip|rar|7z|tar|gz|iso|dmg|msi|bin|sqlite|db)$/i.test(lower)
    ) {
      rejected.push({
        name,
        reason:
          lang === "zh-CN"
            ? "暂不支持直接发送二进制/音频/压缩包文件，模型无法读取其原始字节。"
            : "Binary, audio, and archive files cannot be sent directly to the model.",
      });
      continue;
    }

    // 5. Code & plain text files: preserve full raw bytes & full SHA-256 identity for backend DetectAndDecode + cache (C1),
    // and decode preview via strict UTF-8/GB18030/UTF-16 detection to prevent mojibake (C3).
    if (f.size > maxFileBytes) {
      rejected.push({
        name,
        reason: formatTooLargeReason(f.size, limitMB, lang),
      });
      continue;
    }
    try {
      const headSample = new Uint8Array(await f.slice(0, Math.min(f.size, 8192)).arrayBuffer());
      if (!sniffLooksText(headSample)) {
        rejected.push({
          name,
          reason:
            lang === "zh-CN"
              ? "检测到非文本二进制文件，模型无法直接读取。"
              : "Detected binary file; models cannot read raw binary bytes.",
        });
        continue;
      }
      const rawBytes = new Uint8Array(await f.arrayBuffer());
      const digestHex = await sha256HexBytes(rawBytes);
      const { text: previewDecoded } = decodeTextBytesForPreview(rawBytes);
      const bounded = clampExtractedText(previewDecoded, f.size);
      const sentK = Math.max(1, Math.round((bounded.truncated ? MAX_TEXT_CHARS : bounded.totalChars) / 1000));
      accepted.push({
        name,
        sizeLabel: bounded.truncated
          ? t(lang, "chat.attach.truncated_chars", { size: formatBytesShort(f.size), chars: sentK })
          : formatBytesShort(f.size),
        mimeType: f.type || "text/plain",
        origBytes: f.size,
        sha256: digestHex,
        rawBase64: bytesToBase64(rawBytes),
        textContent: bounded.text,
      });
    } catch {
      rejected.push({
        name,
        reason: lang === "zh-CN" ? "读取文件失败。" : "Failed to read file.",
      });
    }
  }

  return { accepted, rejected };
}
