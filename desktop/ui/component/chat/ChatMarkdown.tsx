// Markdown block/inline renderer, safe link/path resolution, and LRU local-image preview cache.
import { metrics } from "../../bridge/streamDelivery";
import { memo, useRef, type ReactNode, useEffect, useMemo, useState } from "react";
import { Paperclip } from "lucide-react";
import { desktopApi } from "../../bridge/events";
import type {
  ChatAttachment,
  LanguageCode,
  ProjectFolderItem,
} from "../../bridge/types";

interface CachedMarkdownImage {
  dataUrl: string;
  mime: string;
  sizeBytes: number;
}

const MAX_MARKDOWN_IMAGE_CACHE_ITEMS = 120;
const MAX_MARKDOWN_IMAGE_CACHE_BYTES = 32 * 1024 * 1024;
const localMarkdownImageCache = new Map<string, CachedMarkdownImage>();
let localMarkdownImageCacheBytes = 0;

function cacheLocalMarkdownImage(key: string, entry: CachedMarkdownImage) {
  const existing = localMarkdownImageCache.get(key);
  if (existing) {
    localMarkdownImageCacheBytes = Math.max(0, localMarkdownImageCacheBytes - existing.sizeBytes);
    localMarkdownImageCache.delete(key);
  }
  const entryBytes = Math.max(entry.sizeBytes, entry.dataUrl.length);
  const stored: CachedMarkdownImage = { ...entry, sizeBytes: entryBytes };
  while (
    localMarkdownImageCache.size >= MAX_MARKDOWN_IMAGE_CACHE_ITEMS ||
    (localMarkdownImageCache.size > 0 &&
      localMarkdownImageCacheBytes + entryBytes > MAX_MARKDOWN_IMAGE_CACHE_BYTES)
  ) {
    const oldestKey = localMarkdownImageCache.keys().next().value;
    if (oldestKey === undefined) break;
    const oldest = localMarkdownImageCache.get(oldestKey);
    localMarkdownImageCache.delete(oldestKey);
    if (oldest) {
      localMarkdownImageCacheBytes = Math.max(0, localMarkdownImageCacheBytes - oldest.sizeBytes);
    }
  }
  localMarkdownImageCache.set(key, stored);
  localMarkdownImageCacheBytes += entryBytes;
}

// Preserve unsent composer drafts & attachments per session across Standard <-> PRO ChatStream unmount/remount.

export function unwrapMarkdownHref(rawUrl: string): string {
  const trimmed = (rawUrl || "").trim();
  if (trimmed.startsWith("<") && trimmed.endsWith(">") && trimmed.length >= 2) {
    return trimmed.slice(1, -1).trim();
  }
  return trimmed;
}

export function parseLineAnchor(rawUrl: string): { start: number; end: number } | undefined {
  const hashIdx = rawUrl.indexOf("#");
  if (hashIdx < 0) return undefined;
  const frag = rawUrl.slice(hashIdx + 1).trim();
  const m = /^L?(\d+)(?:-L?(\d+))?$/i.exec(frag);
  if (!m) return undefined;
  const start = Number(m[1]);
  const end = m[2] ? Number(m[2]) : start;
  if (!Number.isFinite(start) || start <= 0) return undefined;
  return { start, end: Number.isFinite(end) && end >= start ? end : start };
}

export function decodeLocalFileRef(rawUrl: string): string | null {
  const trimmed = unwrapMarkdownHref(rawUrl);
  if (!trimmed) return null;
  if (/^file:\/\//i.test(trimmed)) {
    let stripped = trimmed.replace(/^file:\/\//i, "").replace(/#.*$/, "");
    try {
      stripped = decodeURIComponent(stripped);
    } catch {
      // Keep raw path if percent-encoding is malformed.
    }
    if (/^\/[A-Za-z]:\//.test(stripped)) {
      stripped = stripped.slice(1);
    }
    return stripped;
  }
  if (/^[A-Za-z]:[\\/]/.test(trimmed)) {
    return trimmed.replace(/#.*$/, "");
  }
  if (trimmed.startsWith("/") && !trimmed.startsWith("//")) {
    return trimmed.replace(/#.*$/, "");
  }
  return null;
}

export function resolveRelativeFileRef(
  rawUrl: string,
  projects?: ProjectFolderItem[],
  activeProjectName?: string,
): { localPath: string; projectRel: string } | null {
  const trimmed = unwrapMarkdownHref(rawUrl);
  if (!trimmed || trimmed.startsWith("#")) return null;
  // Reject explicit URI schemes (http:, https:, mailto:, conversation:, etc.) and absolute paths.
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed) || trimmed.startsWith("/")) return null;
  const cleanRel = trimmed
    .replace(/#.*$/, "")
    .replace(/\\/g, "/")
    .replace(/^\.\//, "");
  if (!cleanRel || cleanRel.startsWith("..") || cleanRel.includes("/../")) return null;
  // Require a path separator or recognizable file extension so plain non-path labels aren't misread.
  if (!cleanRel.includes("/") && !/\.[A-Za-z0-9]{1,10}$/.test(cleanRel)) return null;
  if (!projects || projects.length === 0 || !activeProjectName) return null;
  const preferred = projects.find((p) => p.name === activeProjectName && p.path);
  if (!preferred || !preferred.path || !preferred.name) return null;
  const normRoot = preferred.path.replace(/\\/g, "/").replace(/\/+$/, "");
  return {
    localPath: `${normRoot}/${cleanRel}`,
    projectRel: `${preferred.name}/${cleanRel}`,
  };
}

export function isSafeHttpUrl(rawUrl: string): boolean {
  return /^https?:\/\//i.test(unwrapMarkdownHref(rawUrl));
}

export function isSafeInlineImageUrl(rawUrl: string): boolean {
  const u = unwrapMarkdownHref(rawUrl);
  return /^data:image\/(png|jpe?g|gif|webp|bmp|x-icon);base64,/i.test(u) || /^https?:\/\//i.test(u);
}

export function resolveProjectRelPath(
  localPath: string,
  projects?: ProjectFolderItem[],
): string | null {
  if (!localPath || !projects?.length) return null;
  const normTarget = localPath.replace(/\\/g, "/").replace(/\/+$/, "");
  const isWinPath = /^[A-Za-z]:\//.test(normTarget);
  const cmpTarget = isWinPath ? normTarget.toLowerCase() : normTarget;
  let bestMatch: { name: string; rel: string; rootLen: number } | null = null;
  for (const proj of projects) {
    if (!proj.path || !proj.name) continue;
    const normRoot = proj.path.replace(/\\/g, "/").replace(/\/+$/, "");
    if (!normRoot) continue;
    const cmpRoot = isWinPath ? normRoot.toLowerCase() : normRoot;
    if (cmpTarget.startsWith(`${cmpRoot}/`)) {
      const rel = normTarget.slice(normRoot.length + 1);
      if (rel && (!bestMatch || normRoot.length > bestMatch.rootLen)) {
        bestMatch = { name: proj.name, rel, rootLen: normRoot.length };
      }
    }
  }
  return bestMatch ? `${bestMatch.name}/${bestMatch.rel}` : null;
}

export function ChatMarkdownImage({
  src,
  alt,
  lang,
  liveBackend,
  onPreviewAttachment,
}: {
  src: string;
  alt: string;
  lang: LanguageCode;
  liveBackend: boolean;
  onPreviewAttachment?: (att: ChatAttachment) => void;
}) {
  const localPath = useMemo(() => decodeLocalFileRef(src), [src]);
  const directSafe = useMemo(() => isSafeInlineImageUrl(src), [src]);
  const cached = localPath ? localMarkdownImageCache.get(localPath) : undefined;
  const [resolved, setResolved] = useState<CachedMarkdownImage | null>(
    () => (directSafe ? { dataUrl: src, mime: "image/png", sizeBytes: 0 } : cached ?? null),
  );
  const [failed, setFailed] = useState<boolean>(false);
  const [loading, setLoading] = useState<boolean>(() => Boolean(localPath && !cached && liveBackend));
  const [retrySeq, setRetrySeq] = useState<number>(0);

  useEffect(() => {
    if (directSafe) {
      setResolved({ dataUrl: src, mime: "image/png", sizeBytes: 0 });
      setFailed(false);
      setLoading(false);
      return;
    }
    if (!localPath || !liveBackend) {
      setFailed(true);
      setLoading(false);
      return;
    }
    const hit = retrySeq === 0 ? localMarkdownImageCache.get(localPath) : undefined;
    if (hit) {
      setResolved(hit);
      setFailed(false);
      setLoading(false);
      return;
    }
    let alive = true;
    setLoading(true);
    setFailed(false);
    void desktopApi.workspace
      .readPickedFile(localPath)
      .then((dto) => {
        if (!alive) return;
        if (dto?.base64 && dto.kind === "image") {
          const entry: CachedMarkdownImage = {
            dataUrl: `data:${dto.mime || "image/png"};base64,${dto.base64}`,
            mime: dto.mime || "image/png",
            sizeBytes: dto.sizeBytes || 0,
          };
          cacheLocalMarkdownImage(localPath, entry);
          setResolved(entry);
          setFailed(false);
        } else {
          setFailed(true);
        }
      })
      .catch(() => {
        if (!alive) return;
        setFailed(true);
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [src, localPath, directSafe, liveBackend, retrySeq]);

  const fileName = (() => {
    const clean = (localPath || src).replace(/\\/g, "/");
    const seg = clean.split("/").pop();
    return seg || alt || "image";
  })();

  if (loading) {
    return (
      <span
        className="font-code my-1.5 inline-flex items-center gap-2 rounded-[9px] border px-3 py-2 text-[11.5px]"
        style={{
          background: "var(--bg-card-soft)",
          borderColor: "var(--border)",
          color: "var(--text-faint)",
        }}
      >
        <Paperclip className="h-3.5 w-3.5 animate-pulse" />
        <span>{lang === "zh-CN" ? `正在加载图片 ${alt || fileName}…` : `Loading image ${alt || fileName}…`}</span>
      </span>
    );
  }

  if (failed || !resolved) {
    return (
      <button
        type="button"
        onClick={() => {
          if (localPath && liveBackend) {
            setRetrySeq((n) => n + 1);
          }
        }}
        className="font-code my-1.5 inline-flex max-w-full cursor-pointer items-center gap-1.5 rounded-[8px] border px-2.5 py-1.5 text-[11.5px] transition-opacity hover:opacity-85"
        title={
          localPath && liveBackend
            ? lang === "zh-CN"
              ? `点击重试加载图片：${localPath}`
              : `Click to retry loading image: ${localPath}`
            : localPath || src
        }
        style={{
          background: "var(--bg-card-soft)",
          borderColor: "var(--border)",
          color: "var(--text-secondary)",
        }}
      >
        <Paperclip className="h-3.5 w-3.5 shrink-0 opacity-75" />
        <span className="truncate">{alt || fileName}</span>
      </button>
    );
  }

  const formatSize = (bytes: number) =>
    bytes <= 0
      ? ""
      : bytes >= 1024 * 1024
        ? `${(bytes / (1024 * 1024)).toFixed(1)} MB`
        : `${Math.max(1, Math.round(bytes / 1024))} KB`;

  return (
    <span className="my-2 block">
      <button
        type="button"
        onClick={() =>
          onPreviewAttachment?.({
            name: alt || fileName,
            mimeType: resolved.mime,
            sizeLabel: formatSize(resolved.sizeBytes),
            dataUrl: resolved.dataUrl,
          })
        }
        title={lang === "zh-CN" ? `点击在右侧预览 ${alt || fileName}` : `Click to preview ${alt || fileName}`}
        className="group inline-block cursor-zoom-in overflow-hidden rounded-[10px] border transition-opacity hover:opacity-95"
        style={{
          background: "var(--bg-card)",
          borderColor: "var(--border-strong)",
          boxShadow: "var(--shadow-card)",
        }}
      >
        <img
          src={resolved.dataUrl}
          alt={alt || fileName}
          onError={() => setFailed(true)}
          className="block max-h-[300px] max-w-[420px] object-contain"
        />
      </button>
    </span>
  );
}

export interface MarkdownRenderOptions {
  lang?: LanguageCode;
  liveBackend?: boolean;
  projects?: ProjectFolderItem[];
  activeProjectName?: string;
  onOpenLocalFile?: (pathOrAbs: string, highlightLines?: { start: number; end: number }) => void;
  onPreviewAttachment?: (att: ChatAttachment) => void;
}

export function renderInlineMarkdown(text: string, opts?: MarkdownRenderOptions): ReactNode {
  const lang = opts?.lang ?? "en-US";
  const liveBackend = Boolean(opts?.liveBackend);
  // Match backtick-labeled Markdown links ([`file.ts`](url)) first, then plain inline code (`...`) so literal
  // `[foo](https://...)` inside backticks stays code; general images/links follow, and **...**/~~...~~ recurse cleanly.
  const parts = text.split(
    /(!\[[^\]]*\]\((?:<[^>\n]+>|[^)\n]+)\)|\[`[^`\n]+`\]\((?:<[^>\n]+>|[^)\n]+)\)|`[^`]+`|\[[^\]]+\]\((?:<[^>\n]+>|[^)\n]+)\)|\*\*[^*\n]+\*\*|~~[^~\n]+~~)/g,
  );
  return parts.map((part, idx) => {
    if (!part) return null;
    if (part.startsWith("`") && part.endsWith("`")) {
      return (
        <code
          key={idx}
          className="font-code mx-0.5 rounded-[5px] border px-1.5 py-0.5 text-[0.88em]"
          style={{
            background: "var(--bg-card-soft)",
            borderColor: "var(--border)",
            color: "var(--text-primary)",
          }}
        >
          {part.slice(1, -1)}
        </code>
      );
    }
    const imgMatch = /^!\[([^\]]*)\]\(((?:<[^>\n]+>|[^)\n]+))\)$/.exec(part);
    if (imgMatch) {
      return (
        <ChatMarkdownImage
          key={idx}
          alt={imgMatch[1]}
          src={unwrapMarkdownHref(imgMatch[2])}
          lang={lang}
          liveBackend={liveBackend}
          onPreviewAttachment={opts?.onPreviewAttachment}
        />
      );
    }
    const linkMatch = /^\[([^\]]+)\]\(((?:<[^>\n]+>|[^)\n]+))\)$/.exec(part);
    if (linkMatch) {
      const rawLabel = linkMatch[1];
      const isBoldLabel =
        rawLabel.startsWith("**") && rawLabel.endsWith("**") && rawLabel.length > 4;
      const unwrappedLabel = isBoldLabel ? rawLabel.slice(2, -2) : rawLabel;
      const label =
        unwrappedLabel.startsWith("`") && unwrappedLabel.endsWith("`") && unwrappedLabel.length >= 2
          ? unwrappedLabel.slice(1, -1)
          : unwrappedLabel;
      const labelNode = isBoldLabel ? <strong className="font-semibold">{label}</strong> : label;
      const href = unwrapMarkdownHref(linkMatch[2]);
      const lineAnchor = parseLineAnchor(href);
      const absLocalPath = decodeLocalFileRef(href);
      const relResolved = !absLocalPath
        ? resolveRelativeFileRef(href, opts?.projects, opts?.activeProjectName)
        : null;
      const localPath = absLocalPath || relResolved?.localPath || null;
      if (isSafeHttpUrl(href)) {
        return (
          <a
            key={idx}
            href={href}
            data-ctx-web-url={href}
            target="_blank"
            rel="noopener noreferrer"
            onClick={(e) => {
              if (liveBackend) {
                e.preventDefault();
                void desktopApi.window.openExternalURL(href).catch(() => {});
              }
            }}
            className="underline decoration-current/40 underline-offset-2 transition-opacity hover:opacity-80"
            style={{ color: "var(--accent)" }}
          >
            {labelNode}
          </a>
        );
      }
      if (localPath) {
        const isImgPath = /\.(png|jpe?g|gif|webp|bmp|ico)$/i.test(localPath);
        const isHtmlPath = /\.html?$/i.test(localPath);
        const projectRel = relResolved?.projectRel || resolveProjectRelPath(localPath, opts?.projects);
        const openTarget = projectRel || localPath;
        const lineSuffix = lineAnchor
          ? lineAnchor.end > lineAnchor.start
            ? ` (L${lineAnchor.start}–L${lineAnchor.end})`
            : ` (L${lineAnchor.start})`
          : "";
        const tip =
          lang === "zh-CN"
            ? `点击在右侧预览 ${openTarget}${lineSuffix}`
            : `Click to preview ${openTarget}${lineSuffix}`;
        return (
          <button
            key={idx}
            type="button"
            data-ctx-local-path={localPath}
            data-ctx-is-html={isHtmlPath ? "true" : undefined}
            title={tip}
            onClick={() => {
              if (opts?.onOpenLocalFile) {
                opts.onOpenLocalFile(openTarget, lineAnchor);
                return;
              }
              if (isImgPath && liveBackend && opts?.onPreviewAttachment) {
                void desktopApi.workspace
                  .readChatLinkFile(localPath)
                  .then((dto) => {
                    if (dto?.base64 && dto.kind === "image") {
                      opts.onPreviewAttachment?.({
                        name: dto.name || label,
                        mimeType: dto.mime || "image/png",
                        sizeLabel: dto.sizeBytes ? `${Math.max(1, Math.round(dto.sizeBytes / 1024))} KB` : "",
                        dataUrl: `data:${dto.mime || "image/png"};base64,${dto.base64}`,
                      });
                    }
                  })
                  .catch(() => {});
                return;
              }
              if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
                void navigator.clipboard.writeText(localPath).catch(() => {});
              }
            }}
            className="font-code inline cursor-pointer underline decoration-current/40 underline-offset-2 transition-opacity hover:opacity-80"
            style={{ color: "var(--accent)" }}
          >
            {labelNode}
          </button>
        );
      }
      return <span key={idx}>{labelNode}</span>;
    }
    if (part.startsWith("**") && part.endsWith("**") && part.length > 4) {
      return (
        <strong key={idx} className="font-semibold" style={{ color: "var(--text-primary)" }}>
          {renderInlineMarkdown(part.slice(2, -2), opts)}
        </strong>
      );
    }
    if (part.startsWith("~~") && part.endsWith("~~") && part.length > 4) {
      return (
        <del key={idx} className="opacity-75">
          {renderInlineMarkdown(part.slice(2, -2), opts)}
        </del>
      );
    }
    return <span key={idx}>{part}</span>;
  });
}

export function renderMarkdownBlocks(raw: string, streaming = false, opts?: MarkdownRenderOptions) {
  if (!raw) {
    return streaming ? <span className="stream-cursor" /> : null;
  }
  const lines = raw.replace(/\r\n/g, "\n").split("\n");
  const blocks: ReactNode[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];
    if (!line.trim()) {
      i++;
      continue;
    }

    // Fenced code block ```lang
    if (line.trimStart().startsWith("```")) {
      const langLabel = line.trimStart().slice(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trimStart().startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      blocks.push(
        <div
          key={`code-${blocks.length}`}
          className="my-2 overflow-x-auto rounded-[8px] border"
          style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
        >
          {langLabel && (
            <div
              className="font-code border-b px-3 py-1 text-[10.5px] font-medium select-none"
              style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
            >
              {langLabel}
            </div>
          )}
          <pre
            className="font-code m-0 px-3 py-2 text-[12px] leading-relaxed select-text"
            style={{ color: "var(--text-primary)" }}
          >
            <code>{codeLines.join("\n")}</code>
          </pre>
        </div>,
      );
      continue;
    }

    // GFM Markdown table
    if (
      line.includes("|") &&
      i + 1 < lines.length &&
      /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[i + 1])
    ) {
      const splitRow = (row: string) =>
        row
          .trim()
          .replace(/^\|/, "")
          .replace(/\|$/, "")
          .split("|")
          .map((cell) => cell.trim());
      const headers = splitRow(line);
      i += 2;
      const bodyRows: string[][] = [];
      while (i < lines.length && lines[i].includes("|") && lines[i].trim() !== "") {
        bodyRows.push(splitRow(lines[i]));
        i++;
      }
      blocks.push(
        <div
          key={`tbl-${blocks.length}`}
          className="my-2 overflow-x-auto rounded-[8px] border"
          style={{ borderColor: "var(--border)" }}
        >
          <table className="w-full border-collapse text-[12.5px]">
            <thead>
              <tr style={{ background: "var(--bg-card-soft)" }}>
                {headers.map((h, hIdx) => (
                  <th
                    key={hIdx}
                    className="border-b px-2.5 py-1.5 text-left font-semibold"
                    style={{ borderColor: "var(--border)", color: "var(--text-primary)" }}
                  >
                    {renderInlineMarkdown(h, opts)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {bodyRows.map((row, rIdx) => (
                <tr
                  key={rIdx}
                  className="border-b last:border-b-0"
                  style={{ borderColor: "var(--border)" }}
                >
                  {row.map((cell, cIdx) => (
                    <td key={cIdx} className="px-2.5 py-1.5" style={{ color: "var(--text-body)" }}>
                      {renderInlineMarkdown(cell, opts)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }

    // Horizontal rule (---, ***, ___)
    if (/^\s*(?:-{3,}|\*{3,}|_{3,})\s*$/.test(line)) {
      blocks.push(
        <hr
          key={`hr-${blocks.length}`}
          className="my-2.5 border-0 border-t"
          style={{ borderColor: "var(--border)" }}
        />,
      );
      i++;
      continue;
    }

    // Heading (#, ##, ###)
    const headingMatch = /^(#{1,3})\s+(.+)$/.exec(line.trim());
    if (headingMatch) {
      const lvl = headingMatch[1].length;
      const sizeCls =
        lvl === 1 ? "text-[15.5px] font-semibold mt-2.5 mb-1" : lvl === 2 ? "text-[14.5px] font-semibold mt-2 mb-1" : "text-[13.8px] font-semibold mt-1.5 mb-0.5";
      blocks.push(
        <div key={`h-${blocks.length}`} className={sizeCls} style={{ color: "var(--text-primary)" }}>
          {renderInlineMarkdown(headingMatch[2], opts)}
        </div>,
      );
      i++;
      continue;
    }

    // Unordered bullet list
    if (/^\s*[-*•]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*•]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*•]\s+/, ""));
        i++;
      }
      blocks.push(
        <ul key={`ul-${blocks.length}`} className="my-1.5 list-disc space-y-1 pl-5">
          {items.map((it, idx) => (
            <li key={idx}>{renderInlineMarkdown(it, opts)}</li>
          ))}
        </ul>,
      );
      continue;
    }

    // Ordered numbered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ""));
        i++;
      }
      blocks.push(
        <ol key={`ol-${blocks.length}`} className="my-1.5 list-decimal space-y-1 pl-5">
          {items.map((it, idx) => (
            <li key={idx}>{renderInlineMarkdown(it, opts)}</li>
          ))}
        </ol>,
      );
      continue;
    }

    // Blockquote
    if (line.trimStart().startsWith(">")) {
      const qLines: string[] = [];
      while (i < lines.length && lines[i].trimStart().startsWith(">")) {
        qLines.push(lines[i].trimStart().replace(/^>\s?/, ""));
        i++;
      }
      blocks.push(
        <blockquote
          key={`bq-${blocks.length}`}
          className="my-1.5 rounded-r-[6px] border-l-[3px] px-3 py-1"
          style={{
            borderColor: "var(--accent)",
            background: "var(--accent-tint)",
            color: "var(--text-body)",
          }}
        >
          {renderInlineMarkdown(qLines.join(" "), opts)}
        </blockquote>,
      );
      continue;
    }

    // Regular paragraph (consume consecutive plain lines)
    const paraLines: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== "" &&
      !lines[i].trimStart().startsWith("```") &&
      !/^\s*(?:-{3,}|\*{3,}|_{3,})\s*$/.test(lines[i]) &&
      !/^#{1,3}\s+/.test(lines[i].trim()) &&
      !/^\s*[-*•]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i]) &&
      !lines[i].trimStart().startsWith(">") &&
      !(
        lines[i].includes("|") &&
        i + 1 < lines.length &&
        /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[i + 1])
      )
    ) {
      paraLines.push(lines[i]);
      i++;
    }
    if (paraLines.length > 0) {
      const isTailBlock = i >= lines.length;
      blocks.push(
        <div key={`p-${blocks.length}`} className="my-1 first:mt-0 last:mb-0 whitespace-pre-wrap">
          {renderInlineMarkdown(paraLines.join("\n"), opts)}
          {streaming && isTailBlock && <span className="stream-cursor" />}
        </div>,
      );
    }
  }

  return <div className="space-y-1">{blocks}</div>;
}


// Rows are immutable after their newline. Keep one table/list and one scrollable code pane.
// 换行后行内容固定。表格、列表和代码分别维持单一容器。
const StreamRow=memo(function StreamRow({text,mode,options}:{
  text:string;mode:string;options:MarkdownRenderOptions;
}){
  if(mode==="code")return <>{text}</>;
  if(mode==="ul"||mode==="ol")return <li>{renderInlineMarkdown(text.replace(/^\s*(?:[-*•]|\d+\.)\s+/,""),options)}</li>;
  const Cell=mode==="header"?"th":"td";
  return <tr className="border-b last:border-b-0" style={{borderColor:"var(--border)"}}>
    {text.trim().replace(/^\|/,"").replace(/\|$/,"").split("|").map((cell,i)=>
      <Cell key={i} className="px-2.5 py-1.5 text-left">{renderInlineMarkdown(cell.trim(),options)}</Cell>)}
  </tr>;
});

function StreamSeries({text,mode,options}:{text:string;mode:string;options:MarkdownRenderOptions}){
  const ref=useRef({at:0,scanned:0,lines:[] as {start:number;text:string}[]});
  const state=ref.current;
  if(text.length<state.scanned){state.at=state.scanned=0;state.lines=[]}
  while(state.at<text.length){
    const end=text.indexOf("\n",Math.max(state.at,state.scanned));
    if(end<0)break;
    state.lines.push({start:state.at,text:text.slice(state.at,end).replace(/\r$/,"")});
    state.at=end+1;
  }
  state.scanned=text.length;
  const rows=state.lines.slice();
  if(state.at<text.length)rows.push({start:state.at,text:text.slice(state.at)});
  const row=(r:typeof rows[number])=><StreamRow key={r.start} mode={mode} text={r.text} options={options}/>;
  if(mode==="code"){
    const title=rows[0]?.text.trimStart().slice(3).trim();
    const code=rows.slice(1);
    if(code.at(-1)?.text.trimStart().startsWith("```"))code.pop();
    return <div className="my-2 overflow-x-auto rounded-[8px] border" style={{background:"var(--bg-card-soft)",borderColor:"var(--border)"}}>
      {title&&<div className="font-code border-b px-3 py-1 text-[10.5px] select-none">{title}</div>}
      <pre className="font-code m-0 px-3 py-2 text-[12px] leading-relaxed select-text"><code>{code.map((r,i)=>
        <StreamRow key={r.start} text={(i?"\n":"")+r.text} mode={mode} options={options}/>)}</code></pre>
    </div>;
  }
  if(mode==="table")return <div className="my-2 overflow-x-auto rounded-[8px] border">
    <table className="w-full border-collapse text-[12.5px]">
      <thead><StreamRow mode="header" text={rows[0]?.text??""} options={options}/></thead>
      <tbody>{rows.slice(2).map(row)}</tbody>
    </table></div>;
  return mode==="ul"?<ul className="my-1.5 list-disc space-y-1 pl-5">{rows.map(row)}</ul>
    :<ol className="my-1.5 list-decimal space-y-1 pl-5">{rows.map(row)}</ol>;
}

// Keep already painted units mounted. Only the last unit owns the cursor.
// 稳定片段保持挂载，仅活动尾段持有光标。
export const MarkdownUnit = memo(function MarkdownUnit({text,mode,active,options}:{
  text:string;
  mode:import("../../bridge/markdownTail").MarkdownPart["mode"];
  active:boolean;
  options:MarkdownRenderOptions;
}){
  const trace=metrics();
  if(trace)trace.markdownChars=(trace.markdownChars??0)+text.length;
  if(mode==="markdown"||(!active&&mode!=="fragment"&&mode!=="plain"))return renderMarkdownBlocks(text,active,options);
  if(mode==="table"||mode==="code"||mode==="ol"||mode==="ul")return <StreamSeries text={text} mode={mode} options={options}/>;
  if(mode==="fragment")return <span className="whitespace-pre-wrap">{text}</span>;
  return <div className="whitespace-pre-wrap" style={{contain:"layout style"}}>{text}{active&&<span className="stream-cursor"/>}</div>;
});
