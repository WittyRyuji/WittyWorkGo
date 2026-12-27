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
const MAX_FULL_RAW_TEXT_BYTES = 8 * 1024 * 1024;
const HEAD_RAW_SLICE_BYTES = 512 * 1024;
const TAIL_RAW_SLICE_BYTES = 256 * 1024;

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

function clampExtractedText(raw: string, fileSize: number): { text: string; truncated: boolean } {
  const cleaned = raw.replace(/\r\n/g, "\n").trim();
  if (cleaned.length <= MAX_TEXT_CHARS) {
    return { text: cleaned, truncated: false };
  }
  const omitted = cleaned.length - HEAD_TEXT_CHARS - TAIL_TEXT_CHARS;
  const head = cleaned.slice(0, HEAD_TEXT_CHARS);
  const tail = cleaned.slice(cleaned.length - TAIL_TEXT_CHARS);
  return {
    text: `${head}\n\n... [truncated: omitted ${omitted.toLocaleString()} middle chars from ${formatBytesShort(fileSize)}; sent first ${HEAD_TEXT_CHARS.toLocaleString()} + last ${TAIL_TEXT_CHARS.toLocaleString()} chars] ...\n\n${tail}`,
    truncated: true,
  };
}

function detectUTF16BOM(sample: Uint8Array): "utf-16le" | "utf-16be" | null {
  if (sample.length >= 2) {
    if (sample[0] === 0xff && sample[1] === 0xfe) return "utf-16le";
    if (sample[0] === 0xfe && sample[1] === 0xff) return "utf-16be";
  }
  return null;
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

async function extractPptxText(bytes: Uint8Array): Promise<string> {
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
  for (let i = 0; i < slidePaths.length; i++) {
    const entry = zip.file(slidePaths[i]);
    if (!entry) continue;
    const rawSlide = await entry.async("uint8array");
    totalXmlBytes += rawSlide.byteLength;
    if (totalXmlBytes > MAX_OFFICE_XML_BYTES) break;
    const xml = new TextDecoder("utf-8", { fatal: false }).decode(rawSlide);
    const doc = new DOMParser().parseFromString(xml, "application/xml");
    const texts = Array.from(doc.getElementsByTagNameNS("*", "t"))
      .map((n) => n.textContent ?? "")
      .filter((s) => s.trim().length > 0);
    if (texts.length > 0) {
      out.push(`--- Slide ${i + 1} ---\n${texts.join(" ")}`);
    }
  }
  return out.join("\n\n");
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

async function inflateBytes(data: Uint8Array): Promise<Uint8Array | null> {
  if (typeof DecompressionStream === "undefined") return null;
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
      if (exceeded) return null;
      if (total > 0) {
        const merged = new Uint8Array(total);
        let offset = 0;
        for (const c of chunks) {
          merged.set(c, offset);
          offset += c.byteLength;
        }
        return merged;
      }
    } catch {
      // Try next format.
    }
  }
  return null;
}

function decodePdfLiteralStrings(content: string): string[] {
  const parts: string[] = [];
  const tjRe = /\(([^()\\]*(?:\\.[^()\\]*)*)\)\s*Tj|\[([\s\S]*?)\]\s*TJ/g;
  const unescapePdf = (s: string) =>
    s
      .replace(/\\n/g, "\n")
      .replace(/\\r/g, "\r")
      .replace(/\\t/g, "\t")
      .replace(/\\([()\\])/g, "$1");
  let m: RegExpExecArray | null;
  while ((m = tjRe.exec(content)) !== null) {
    if (m[1]) {
      const txt = unescapePdf(m[1]).trim();
      if (txt) parts.push(txt);
    } else if (m[2]) {
      const innerRe = /\(([^()\\]*(?:\\.[^()\\]*)*)\)/g;
      let im: RegExpExecArray | null;
      const joined: string[] = [];
      while ((im = innerRe.exec(m[2])) !== null) {
        joined.push(unescapePdf(im[1]));
      }
      const txt = joined.join("").trim();
      if (txt) parts.push(txt);
    }
  }
  return parts;
}

async function extractPdfText(bytes: Uint8Array): Promise<string> {
  const latin = new TextDecoder("latin1").decode(bytes);
  const extracted: string[] = [];
  const streamRe = /stream\r?\n([\s\S]*?)\r?\nendstream/g;
  let match: RegExpExecArray | null;
  let streamCount = 0;
  while ((match = streamRe.exec(latin)) !== null && streamCount < 160) {
    streamCount++;
    const rawSlice = match[1];
    if (!rawSlice || rawSlice.length > 2 * 1024 * 1024) continue;
    const rawBytes = new Uint8Array(rawSlice.length);
    for (let i = 0; i < rawSlice.length; i++) rawBytes[i] = rawSlice.charCodeAt(i) & 0xff;
    let textChunk = "";
    const inflated = await inflateBytes(rawBytes);
    if (inflated) {
      textChunk = new TextDecoder("latin1").decode(inflated);
    } else {
      textChunk = rawSlice;
    }
    if (textChunk.includes("Tj") || textChunk.includes("TJ")) {
      const lines = decodePdfLiteralStrings(textChunk);
      if (lines.length > 0) extracted.push(lines.join(" "));
    }
    if (extracted.join("\n").length >= MAX_TEXT_CHARS) break;
  }
  return extracted.join("\n").trim();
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
        let extracted = "";
        if (lower.endsWith(".docx")) extracted = await extractDocxText(bytes);
        else if (lower.endsWith(".xlsx") || lower.endsWith(".xls")) extracted = await extractXlsxText(bytes);
        else if (lower.endsWith(".pptx")) extracted = await extractPptxText(bytes);
        else if (lower.endsWith(".pdf")) extracted = await extractPdfText(bytes);

        if (!extracted.trim()) {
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
        const bounded = clampExtractedText(extracted, f.size);
        const sentK = Math.max(1, Math.round((bounded.truncated ? MAX_TEXT_CHARS : bounded.text.length) / 1000));
        accepted.push({
          name,
          sizeLabel: bounded.truncated
            ? t(lang, "chat.attach.truncated_chars", { size: formatBytesShort(f.size), chars: sentK })
            : `${formatBytesShort(f.size)} · ${sentK}K chars`,
          mimeType: f.type || "application/octet-stream",
          origBytes: f.size,
          rawBase64: bytes.byteLength <= MAX_PREVIEW_BIN_BYTES ? bytesToBase64(bytes) : undefined,
          textContent: bounded.text,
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

    // 5. Code & plain text files: preserve UTF-16 BOM, send raw bytes for authoritative Go DetectAndDecode + head/tail truncation.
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
      const utf16 = detectUTF16BOM(headSample);
      let rawBytes: Uint8Array;
      let slicedMiddle = false;
      if (f.size <= MAX_FULL_RAW_TEXT_BYTES) {
        rawBytes = new Uint8Array(await f.arrayBuffer());
      } else {
        slicedMiddle = true;
        const headBuf = new Uint8Array(await f.slice(0, HEAD_RAW_SLICE_BYTES).arrayBuffer());
        const tailStart = Math.max(HEAD_RAW_SLICE_BYTES, f.size - TAIL_RAW_SLICE_BYTES);
        const alignedTailStart = utf16 && tailStart % 2 === 1 ? tailStart + 1 : tailStart;
        const tailBuf = new Uint8Array(await f.slice(alignedTailStart, f.size).arrayBuffer());
        if (utf16) {
          const merged = new Uint8Array(headBuf.byteLength + tailBuf.byteLength);
          merged.set(headBuf, 0);
          merged.set(tailBuf, headBuf.byteLength);
          rawBytes = merged;
        } else {
          const marker = new TextEncoder().encode("\n\n... [middle bytes omitted] ...\n\n");
          const merged = new Uint8Array(headBuf.byteLength + marker.byteLength + tailBuf.byteLength);
          merged.set(headBuf, 0);
          merged.set(marker, headBuf.byteLength);
          merged.set(tailBuf, headBuf.byteLength + marker.byteLength);
          rawBytes = merged;
        }
      }
      const previewDecoded = new TextDecoder(utf16 ?? "utf-8", { fatal: false }).decode(rawBytes);
      const bounded = clampExtractedText(previewDecoded, f.size);
      const wasTruncated = slicedMiddle || bounded.truncated;
      const sentK = Math.max(1, Math.round((wasTruncated ? MAX_TEXT_CHARS : bounded.text.length) / 1000));
      accepted.push({
        name,
        sizeLabel: wasTruncated
          ? t(lang, "chat.attach.truncated_chars", { size: formatBytesShort(f.size), chars: sentK })
          : formatBytesShort(f.size),
        mimeType: f.type || "text/plain",
        origBytes: f.size,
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
