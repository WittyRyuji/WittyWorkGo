// Strict DOM-based HTML whitelist sanitizer and safe external link handler for rendered Markdown.
import type { MouseEvent } from "react";
import { desktopApi, isLiveBackend } from "../bridge/events";

const ALLOWED_MD_TAGS = new Set([
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "p",
  "br",
  "hr",
  "blockquote",
  "pre",
  "code",
  "span",
  "strong",
  "b",
  "em",
  "i",
  "del",
  "s",
  "u",
  "sub",
  "sup",
  "mark",
  "ul",
  "ol",
  "li",
  "a",
  "img",
  "table",
  "thead",
  "tbody",
  "tfoot",
  "tr",
  "th",
  "td",
  "details",
  "summary",
  "input",
  "kbd",
  "dl",
  "dt",
  "dd",
]);

const DROP_SUBTREE_TAGS = new Set([
  "script",
  "style",
  "iframe",
  "object",
  "embed",
  "applet",
  "svg",
  "math",
  "form",
  "link",
  "meta",
  "base",
  "template",
  "noscript",
]);

const SAFE_HREF_RE = /^(?:https?:\/\/|mailto:|#)/i;
const SAFE_LOCAL_FILE_HREF_RE = /^file:\/\/\//i;
const SAFE_IMG_SRC_RE = /^(?:https?:\/\/|data:image\/(?:png|jpeg|gif|webp|bmp);base64,[a-z0-9+/=]+$)/i;

function decodeSanitizedLocalHref(rawUrl: string): {
  localPath: string;
  highlightLines?: { start: number; end: number };
} | null {
  const trimmed = (rawUrl || "").trim();
  if (!SAFE_LOCAL_FILE_HREF_RE.test(trimmed)) return null;
  let highlightLines: { start: number; end: number } | undefined;
  const hashIdx = trimmed.indexOf("#");
  if (hashIdx >= 0) {
    const frag = trimmed.slice(hashIdx + 1).trim();
    const m = /^L?(\d+)(?:-L?(\d+))?$/i.exec(frag);
    if (m) {
      const start = Number(m[1]);
      const end = m[2] ? Number(m[2]) : start;
      if (Number.isFinite(start) && start > 0) {
        highlightLines = { start, end: Number.isFinite(end) && end >= start ? end : start };
      }
    }
  }
  let stripped = trimmed.replace(/^file:\/\//i, "").replace(/#.*$/, "");
  try {
    stripped = decodeURIComponent(stripped);
  } catch {
    // Keep raw path if percent-encoding is malformed.
  }
  if (/^\/[A-Za-z]:\//.test(stripped)) {
    stripped = stripped.slice(1);
  }
  return stripped ? { localPath: stripped, highlightLines } : null;
}

const GLOBAL_ALLOWED_ATTRS = new Set(["class", "title"]);

function sanitizeNode(node: Element): void {
  const children = Array.from(node.children);
  for (const child of children) {
    const tag = child.tagName.toLowerCase();
    if (DROP_SUBTREE_TAGS.has(tag)) {
      child.remove();
      continue;
    }
    if (!ALLOWED_MD_TAGS.has(tag)) {
      // Unwrap unknown elements while preserving plain text inside.
      const text = child.ownerDocument.createTextNode(child.textContent ?? "");
      child.replaceWith(text);
      continue;
    }

    // Strip any untrusted pre-existing data-local-href before scanning attributes so raw HTML
    // cannot smuggle a spoofed local-file redirect onto a benign https:// anchor.
    child.removeAttribute("data-local-href");

    // Strip disallowed or executable attributes.
    for (const attr of Array.from(child.attributes)) {
      const name = attr.name.toLowerCase();
      if (name.startsWith("on") || name === "style" || name === "srcdoc" || name === "data-local-href") {
        child.removeAttributeNode(attr);
        continue;
      }
      if (tag === "a" && name === "href") {
        const val = attr.value.trim();
        if (SAFE_LOCAL_FILE_HREF_RE.test(val)) {
          // Move local file:/// href onto a controlled data attribute so WebView2 never navigates directly to file:///.
          child.setAttribute("data-local-href", val);
          child.setAttribute("href", "#local-file");
        } else if (!SAFE_HREF_RE.test(val)) {
          child.removeAttributeNode(attr);
        }
        continue;
      }
      if (tag === "img" && (name === "src" || name === "alt" || name === "width" || name === "height")) {
        if (name === "src" && !SAFE_IMG_SRC_RE.test(attr.value.trim())) {
          child.removeAttributeNode(attr);
        }
        continue;
      }
      if (tag === "input") {
        if (name === "type" && attr.value.toLowerCase() === "checkbox") continue;
        if (name === "checked" || name === "disabled") continue;
        child.removeAttributeNode(attr);
        continue;
      }
      if ((tag === "td" || tag === "th") && (name === "colspan" || name === "rowspan" || name === "align")) {
        continue;
      }
      if (tag === "details" && name === "open") {
        continue;
      }
      if (tag === "mark" && name === "data-comment-id") {
        continue;
      }
      if (!GLOBAL_ALLOWED_ATTRS.has(name)) {
        child.removeAttributeNode(attr);
      }
    }

    if (tag === "input") {
      if (child.getAttribute("type")?.toLowerCase() !== "checkbox") {
        child.remove();
        continue;
      }
      child.setAttribute("disabled", "");
    }

    if (tag === "a" && child.hasAttribute("href")) {
      child.setAttribute("rel", "noopener noreferrer");
    }

    sanitizeNode(child);
  }
}

export function sanitizeMarkdownHtml(rawHtml: string): string {
  if (!rawHtml) return "";
  if (typeof document === "undefined") {
    return rawHtml
      .replace(/<script[\s\S]*?<\/script>/gi, "")
      .replace(/<(?:iframe|object|embed|svg|math|style|form|link|meta|base)[^>]*>/gi, "")
      .replace(/\son[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, "")
      .replace(/(?:javascript|vbscript):/gi, "");
  }
  const inert = document.implementation.createHTMLDocument("");
  const root = inert.createElement("div");
  root.innerHTML = rawHtml;
  sanitizeNode(root);
  return root.innerHTML;
}

export function handleSafeMarkdownClick(
  e: MouseEvent<HTMLElement>,
  onOpenLocalFile?: (pathOrAbs: string, highlightLines?: { start: number; end: number }) => void,
): void {
  const target = e.target as HTMLElement | null;
  const anchor = target?.closest?.("a[href], a[data-local-href]") as HTMLAnchorElement | null;
  if (!anchor) return;
  const localHref = (anchor.getAttribute("data-local-href") ?? "").trim();
  if (localHref) {
    e.preventDefault();
    e.stopPropagation();
    const decoded = decodeSanitizedLocalHref(localHref);
    if (decoded && onOpenLocalFile) {
      onOpenLocalFile(decoded.localPath, decoded.highlightLines);
    }
    return;
  }
  const href = (anchor.getAttribute("href") ?? "").trim();
  if (!href) return;
  if (href.startsWith("#")) return;
  e.preventDefault();
  e.stopPropagation();
  if (!SAFE_HREF_RE.test(href)) return;
  if (isLiveBackend()) {
    void desktopApi.window.openExternalURL(href);
  } else {
    window.open(href, "_blank", "noopener,noreferrer");
  }
}
