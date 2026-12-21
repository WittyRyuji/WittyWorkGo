import { useEffect, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { Check, Copy, ExternalLink } from "lucide-react";
import type { HighlighterCore, ThemedToken } from "shiki/core";
import type { DiffAttachment, LanguageCode } from "../bridge/types";
import { t } from "../bridge/locale";

let highlighterPromise: Promise<HighlighterCore> | null = null;
const loadedLangPromises = new Map<string, Promise<void>>();

const SHIKI_LANG_LOADERS: Record<string, () => Promise<unknown>> = {
  go: () => import("@shikijs/langs/go"),
  typescript: () => import("@shikijs/langs/typescript"),
  javascript: () => import("@shikijs/langs/javascript"),
  tsx: () => import("@shikijs/langs/tsx"),
  python: () => import("@shikijs/langs/python"),
  rust: () => import("@shikijs/langs/rust"),
  sql: () => import("@shikijs/langs/sql"),
  json: () => import("@shikijs/langs/json"),
  yaml: () => import("@shikijs/langs/yaml"),
  bash: () => import("@shikijs/langs/bash"),
  markdown: () => import("@shikijs/langs/markdown"),
  html: () => import("@shikijs/langs/html"),
  css: () => import("@shikijs/langs/css"),
};

function getHighlighter(): Promise<HighlighterCore> {
  if (!highlighterPromise) {
    highlighterPromise = Promise.all([
      import("shiki/core"),
      import("shiki/engine/javascript"),
    ]).then(([{ createHighlighterCore }, { createJavaScriptRegexEngine }]) =>
      createHighlighterCore({
        themes: [
          import("@shikijs/themes/github-light"),
          import("@shikijs/themes/github-dark-default"),
        ],
        langs: [],
        engine: createJavaScriptRegexEngine(),
      }),
    );
  }
  return highlighterPromise;
}

async function getHighlighterForLang(langName: string): Promise<HighlighterCore> {
  const hl = await getHighlighter();
  const loader = SHIKI_LANG_LOADERS[langName];
  if (!loader) return hl;
  if (!hl.getLoadedLanguages().includes(langName)) {
    let p = loadedLangPromises.get(langName);
    if (!p) {
      p = loader()
        .then((mod) =>
          hl.loadLanguage(mod as Parameters<HighlighterCore["loadLanguage"]>[0]),
        )
        .catch(() => {
          loadedLangPromises.delete(langName);
        });
      loadedLangPromises.set(langName, p);
    }
    await p;
  }
  return hl;
}

interface DiffCardProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  diff: DiffAttachment;
  onApproveToggle: (diffId: string) => void;
  onOpenReview: (path: string) => void;
}

export function DiffCard({
  lang,
  resolvedTheme,
  diff,
  onApproveToggle,
  onOpenReview,
}: DiffCardProps) {
  const [tokenLines, setTokenLines] = useState<ThemedToken[][] | null>(null);
  const [copied, setCopied] = useState(false);
  const [expandedWhenApproved, setExpandedWhenApproved] = useState(false);
  const [sweeping, setSweeping] = useState(false);

  useEffect(() => {
    let cancelled = false;
    const rawCode = diff.lines.map((l) => l.text).join("\n");
    const targetLang = diff.lang || "go";
    getHighlighterForLang(targetLang)
      .then((hl) => {
        if (cancelled) return;
        const res = hl.codeToTokens(rawCode, {
          lang: hl.getLoadedLanguages().includes(targetLang) ? targetLang : "text",
          theme: resolvedTheme === "dark" ? "github-dark-default" : "github-light",
        });
        setTokenLines(res.tokens);
      })
      .catch(() => {
        if (!cancelled) setTokenLines(null);
      });
    return () => {
      cancelled = true;
    };
  }, [diff.lines, diff.lang, resolvedTheme]);

  const handleCopy = () => {
    const plain = diff.lines.map((l) => l.text).join("\n");
    navigator.clipboard?.writeText(plain).catch(() => {});
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  const handleApprove = () => {
    setSweeping(false);
    requestAnimationFrame(() => setSweeping(true));
    onApproveToggle(diff.id);
    if (!diff.approved) {
      setExpandedWhenApproved(false);
    }
  };

  const showBody = !diff.approved || expandedWhenApproved;

  return (
    <div
      className="overflow-hidden rounded-[9px] border transition-colors duration-200"
      style={{
        background: "var(--bg-card)",
        borderColor: diff.approved ? "var(--status-ok)" : "var(--border)",
        borderLeftWidth: "3px",
        borderLeftColor: diff.approved ? "var(--status-ok)" : "var(--accent)",
        boxShadow: "var(--shadow-card)",
      }}
    >
      <div
        className="flex flex-wrap items-center justify-between gap-2 border-b px-3 py-2 text-[12px]"
        style={{
          background: "var(--bg-card-soft)",
          borderColor: showBody ? "var(--border)" : "transparent",
        }}
      >
        <button
          type="button"
          onClick={() => diff.approved && setExpandedWhenApproved((v) => !v)}
          className="flex min-w-0 items-center gap-2.5 text-left"
          style={{ cursor: diff.approved ? "pointer" : "default" }}
        >
          <span className="font-code truncate font-medium" style={{ color: "var(--text-primary)" }}>
            {diff.path}
          </span>
          <span className="font-code shrink-0 text-[11.5px]" style={{ color: "var(--text-faint)" }}>
            {diff.rangeLabel}
          </span>
          <span className="font-code shrink-0 text-[11.5px]">
            <span style={{ color: "var(--status-ok)" }}>+{diff.added}</span>
            <span className="ml-1.5" style={{ color: "var(--status-err)" }}>
              -{diff.removed}
            </span>
          </span>
          {diff.approved && !expandedWhenApproved && (
            <span className="text-[11.5px]" style={{ color: "var(--status-ok)" }}>
              · {t(lang, "chat.approved_collapsed")}
            </span>
          )}
        </button>

        <div className="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            onClick={() => onOpenReview(diff.path)}
            className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md border px-2.5 py-1 text-[11.5px] font-medium"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border)",
              color: "var(--text-secondary)",
            }}
          >
            <ExternalLink className="h-3 w-3" />
            <span>{t(lang, "chat.open_review")}</span>
          </button>
          <button
            type="button"
            onClick={handleCopy}
            className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md border px-2.5 py-1 text-[11.5px] font-medium"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border)",
              color: "var(--text-secondary)",
            }}
          >
            {copied ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
            <span>{copied ? t(lang, "chat.copied") : t(lang, "chat.copy")}</span>
          </button>
          <button
            type="button"
            data-sweeping={sweeping ? "true" : "false"}
            onClick={handleApprove}
            className="select-sweep inline-flex cursor-pointer items-center gap-1 rounded-md px-3 py-1 text-[11.5px] font-semibold transition-colors duration-150"
            style={{
              background: diff.approved ? "var(--status-ok)" : "var(--accent)",
              color: diff.approved ? "#ffffff" : "var(--accent-text)",
            }}
          >
            {diff.approved && <Check className="h-3 w-3" />}
            <span>{diff.approved ? t(lang, "chat.approved") : t(lang, "chat.approve")}</span>
          </button>
        </div>
      </div>

      <AnimatePresence initial={false}>
        {showBody && (
          <motion.div
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            transition={{ duration: 0.26, ease: [0.22, 1, 0.36, 1] }}
            className="overflow-x-auto overflow-y-hidden"
          >
            <div className="font-code py-2 text-[12.3px] leading-[1.68]">
              {diff.lines.map((line, i) => {
                const bg =
                  line.kind === "add"
                    ? "var(--status-ok-bg)"
                    : line.kind === "del"
                      ? "var(--status-err-bg)"
                      : "transparent";
                const sign = line.kind === "add" ? "+" : line.kind === "del" ? "-" : " ";
                const signColor =
                  line.kind === "add"
                    ? "var(--status-ok)"
                    : line.kind === "del"
                      ? "var(--status-err)"
                      : "transparent";
                const lineNo = line.newNo ?? line.oldNo ?? "";
                const toks = tokenLines?.[i];

                return (
                  <div key={`${diff.id}-${i}`} className="flex px-3.5" style={{ background: bg }}>
                    <span
                      className="w-8 shrink-0 select-none pr-3 text-right"
                      style={{ color: "var(--text-faint)" }}
                    >
                      {lineNo}
                    </span>
                    <span
                      className="w-4 shrink-0 select-none font-semibold"
                      style={{ color: signColor }}
                    >
                      {sign}
                    </span>
                    <span className="min-w-0 flex-1 whitespace-pre">
                      {toks
                        ? toks.map((tk, ti) => (
                            <span key={ti} style={{ color: tk.color }}>
                              {tk.content}
                            </span>
                          ))
                        : line.text}
                    </span>
                  </div>
                );
              })}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

const SHIKI_LOADED_LANGS = new Set([
  "go",
  "typescript",
  "javascript",
  "tsx",
  "python",
  "rust",
  "sql",
  "json",
  "yaml",
  "bash",
  "markdown",
  "html",
  "css",
]);

const SHIKI_EXT_ALIASES: Record<string, string> = {
  ts: "typescript",
  mts: "typescript",
  cts: "typescript",
  tsx: "tsx",
  jsx: "tsx",
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  py: "python",
  rs: "rust",
  yml: "yaml",
  sh: "bash",
  zsh: "bash",
  ps1: "bash",
  md: "markdown",
  mdx: "markdown",
  htm: "html",
  jsonl: "json",
};

interface HighlightedSourceProps {
  code: string;
  lang: string;
  resolvedTheme: "light" | "dark";
  highlightLines?: { start: number; end: number };
}

export function HighlightedSource({
  code,
  lang,
  resolvedTheme,
  highlightLines,
}: HighlightedSourceProps) {
  const [tokenLines, setTokenLines] = useState<ThemedToken[][] | null>(null);
  const firstHighlightedRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    let cancelled = false;
    const norm = (lang || "").toLowerCase().replace(/^\./, "");
    const aliased = SHIKI_EXT_ALIASES[norm] ?? norm;
    const shikiLang = SHIKI_LOADED_LANGS.has(aliased) ? aliased : "text";
    if (shikiLang === "text") {
      setTokenLines(null);
      return;
    }
    getHighlighterForLang(shikiLang)
      .then((hl) => {
        if (cancelled) return;
        const res = hl.codeToTokens(code, {
          lang: hl.getLoadedLanguages().includes(shikiLang) ? shikiLang : "text",
          theme: resolvedTheme === "dark" ? "github-dark-default" : "github-light",
        });
        setTokenLines(res.tokens);
      })
      .catch(() => {
        if (!cancelled) setTokenLines(null);
      });
    return () => {
      cancelled = true;
    };
  }, [code, lang, resolvedTheme]);

  useEffect(() => {
    if (!highlightLines || highlightLines.start <= 0) return;
    const id = window.requestAnimationFrame(() => {
      firstHighlightedRef.current?.scrollIntoView({ block: "center", behavior: "smooth" });
    });
    return () => window.cancelAnimationFrame(id);
  }, [code, highlightLines?.start, highlightLines?.end]);

  const rawLines = code.split("\n");

  return (
    <div className="font-code py-3 text-[12.5px] leading-[1.68]">
      {rawLines.map((line, i) => {
        const lineNo = i + 1;
        const isHighlighted =
          Boolean(highlightLines) &&
          lineNo >= (highlightLines?.start ?? 0) &&
          lineNo <= (highlightLines?.end ?? 0);
        const isFirstHighlight = Boolean(highlightLines) && lineNo === highlightLines?.start;
        return (
          <div
            key={i}
            ref={isFirstHighlight ? firstHighlightedRef : undefined}
            className="flex px-4"
            style={
              isHighlighted
                ? {
                    background: "var(--accent-tint)",
                    boxShadow: "inset 2px 0 0 var(--accent)",
                  }
                : undefined
            }
          >
            <span
              className="w-10 shrink-0 select-none pr-3 text-right"
              style={{ color: isHighlighted ? "var(--accent-ink)" : "var(--text-faint)" }}
            >
              {lineNo}
            </span>
            <span className="min-w-0 flex-1 whitespace-pre">
              {tokenLines?.[i]
                ? tokenLines[i].map((tk, ti) => (
                    <span key={ti} style={{ color: tk.color }}>
                      {tk.content}
                    </span>
                  ))
                : line}
            </span>
          </div>
        );
      })}
    </div>
  );
}
