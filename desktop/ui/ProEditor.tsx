import { useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { Check, Save, Sparkles, Wand2 } from "lucide-react";
import { EditorState } from "@codemirror/state";
import {
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
} from "@codemirror/view";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
import { tags } from "@lezer/highlight";
import { go } from "@codemirror/lang-go";
import { markdown } from "@codemirror/lang-markdown";
import { sql } from "@codemirror/lang-sql";
import { marked } from "marked";
import type { DiffAttachment, LanguageCode, WorkspaceFile } from "../bridge/types";
import { t } from "../bridge/locale";
import { DiffCard, HighlightedSource } from "./CodeBlock";

type EditorSubMode = "edit" | "diff" | "doc";

interface ProEditorProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  file: WorkspaceFile;
  onUpdateFileContent: (path: string, content: string) => void;
  onAskIrisSelection: (prompt: string) => void;
}

// Explicit Spotless Light & S3 Dark CodeMirror 6 HighlightStyles so Edit Mode has crisp syntax highlighting in BOTH themes.
const spotlessLightHighlight = HighlightStyle.define([
  { tag: [tags.keyword, tags.controlKeyword, tags.definitionKeyword, tags.moduleKeyword, tags.modifier], color: "#1565D8", fontWeight: "500" },
  { tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], color: "#0E7C7B" },
  { tag: [tags.typeName, tags.className, tags.namespace, tags.standard(tags.typeName)], color: "#7C3AED" },
  { tag: [tags.string, tags.special(tags.string)], color: "#138A5B" },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], color: "#B45309" },
  { tag: [tags.comment, tags.lineComment, tags.blockComment], color: "#858E9E", fontStyle: "italic" },
  { tag: [tags.operator, tags.punctuation, tags.separator, tags.bracket], color: "#525C6E" },
  { tag: [tags.propertyName, tags.attributeName], color: "#0369A1" },
  { tag: [tags.heading, tags.heading1, tags.heading2, tags.heading3], color: "#111318", fontWeight: "600" },
  { tag: tags.strong, fontWeight: "600", color: "#111318" },
  { tag: tags.emphasis, fontStyle: "italic" },
  { tag: [tags.link, tags.url], color: "#1A73E8", textDecoration: "underline" },
  { tag: tags.monospace, color: "#1565D8" },
]);

const s3DarkHighlight = HighlightStyle.define([
  { tag: [tags.keyword, tags.controlKeyword, tags.definitionKeyword, tags.moduleKeyword, tags.modifier], color: "#8FB0F7", fontWeight: "500" },
  { tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], color: "#7AC2C8" },
  { tag: [tags.typeName, tags.className, tags.namespace, tags.standard(tags.typeName)], color: "#C4A7F5" },
  { tag: [tags.string, tags.special(tags.string)], color: "#6EE7B7" },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], color: "#E0B370" },
  { tag: [tags.comment, tags.lineComment, tags.blockComment], color: "#707685", fontStyle: "italic" },
  { tag: [tags.operator, tags.punctuation, tags.separator, tags.bracket], color: "#9BA3B4" },
  { tag: [tags.propertyName, tags.attributeName], color: "#93C5FD" },
  { tag: [tags.heading, tags.heading1, tags.heading2, tags.heading3], color: "#ECEEF2", fontWeight: "600" },
  { tag: tags.strong, fontWeight: "600", color: "#ECEEF2" },
  { tag: tags.emphasis, fontStyle: "italic" },
  { tag: [tags.link, tags.url], color: "#8FB0F7", textDecoration: "underline" },
  { tag: tags.monospace, color: "#8FB0F7" },
]);

function buildQuickDiff(file: WorkspaceFile): DiffAttachment {
  const orig = file.originalContent.split("\n");
  const curr = file.content.split("\n");
  const lines = [];
  let added = 0;
  let removed = 0;
  const maxLen = Math.max(orig.length, curr.length);
  for (let i = 0; i < maxLen; i++) {
    const a = orig[i];
    const b = curr[i];
    if (a === b && a !== undefined) {
      lines.push({ oldNo: i + 1, newNo: i + 1, kind: "ctx" as const, text: a });
    } else {
      if (a !== undefined) {
        lines.push({ oldNo: i + 1, kind: "del" as const, text: a });
        removed++;
      }
      if (b !== undefined) {
        lines.push({ newNo: i + 1, kind: "add" as const, text: b });
        added++;
      }
    }
  }
  return {
    id: `pro-diff-${file.path}`,
    path: file.path,
    lang: file.lang,
    rangeLabel: `L1–L${curr.length}`,
    added,
    removed,
    approved: false,
    lines,
  };
}

export function ProEditor({
  lang,
  resolvedTheme,
  file,
  onUpdateFileContent,
  onAskIrisSelection,
}: ProEditorProps) {
  const [subMode, setSubMode] = useState<EditorSubMode>("edit");
  const [savedFlash, setSavedFlash] = useState(false);
  const [selectionRange, setSelectionRange] = useState<{ start: number; end: number } | null>(null);
  const [diffApproved, setDiffApproved] = useState(false);
  const hostRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);

  const dirty = file.content !== file.originalContent;

  useEffect(() => {
    if (subMode !== "edit" || !hostRef.current) return;

    const langExt =
      file.lang === "go" ? go() : file.lang === "sql" ? sql() : markdown();

    const baseTheme = EditorView.theme(
      {
        "&": {
          height: "100%",
          backgroundColor: "transparent",
          fontSize: "13px",
          fontFamily: "var(--font-mono)",
        },
        ".cm-scroller": {
          overflow: "auto",
          fontFamily: "var(--font-mono)",
          lineHeight: "1.68",
          paddingTop: "10px",
        },
        ".cm-gutters": {
          backgroundColor: "transparent",
          borderRight: "1px solid var(--border)",
          color: "var(--text-faint)",
          paddingRight: "8px",
        },
        ".cm-activeLine": {
          backgroundColor: "var(--accent-tint)",
        },
        ".cm-activeLineGutter": {
          backgroundColor: "transparent",
          color: "var(--accent-ink)",
          fontWeight: "600",
        },
        ".cm-selectionBackground, ::selection": {
          backgroundColor:
            resolvedTheme === "dark"
              ? "rgba(108, 142, 232, 0.28) !important"
              : "rgba(26, 115, 232, 0.18) !important",
        },
        ".cm-content": {
          caretColor: "var(--accent)",
          color: "var(--text-primary)",
        },
        "&.cm-focused": {
          outline: "none",
        },
      },
      { dark: resolvedTheme === "dark" },
    );

    const updateListener = EditorView.updateListener.of((update) => {
      if (update.docChanged) {
        onUpdateFileContent(file.path, update.state.doc.toString());
      }
      if (update.selectionSet) {
        const sel = update.state.selection.main;
        if (!sel.empty) {
          const start = update.state.doc.lineAt(sel.from).number;
          const end = update.state.doc.lineAt(sel.to).number;
          setSelectionRange({ start, end });
        } else {
          setSelectionRange(null);
        }
      }
    });

    const state = EditorState.create({
      doc: file.content,
      extensions: [
        lineNumbers(),
        highlightActiveLine(),
        highlightActiveLineGutter(),
        history(),
        keymap.of([...defaultKeymap, ...historyKeymap]),
        langExt,
        syntaxHighlighting(
          resolvedTheme === "dark" ? s3DarkHighlight : spotlessLightHighlight,
        ),
        baseTheme,
        updateListener,
      ],
    });
    const view = new EditorView({ state, parent: hostRef.current });
    viewRef.current = view;

    return () => {
      view.destroy();
      viewRef.current = null;
    };
    // Rebuild editor cleanly when switching file, theme, or returning to edit mode.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [file.path, resolvedTheme, subMode]);

  const diffData = useMemo(() => {
    const d = buildQuickDiff(file);
    d.approved = diffApproved;
    return d;
  }, [file, diffApproved]);

  const renderedMarkdown = useMemo(() => {
    if (file.lang !== "markdown") return "";
    return marked.parse(file.content, { async: false }) as string;
  }, [file.content, file.lang]);

  const handleSave = () => {
    setSavedFlash(true);
    setTimeout(() => setSavedFlash(false), 1400);
  };

  const handleFormat = () => {
    const trimmed = file.content
      .split("\n")
      .map((l) => l.replace(/[ \t]+$/, ""))
      .join("\n");
    onUpdateFileContent(file.path, trimmed);
    if (viewRef.current) {
      viewRef.current.dispatch({
        changes: { from: 0, to: viewRef.current.state.doc.length, insert: trimmed },
      });
    }
  };

  return (
    <div
      className="relative flex h-full min-h-0 min-w-0 flex-1 flex-col"
      style={{
        background: "var(--bg-main)",
        backdropFilter: "blur(20px) saturate(130%)",
      }}
    >
      {/* Minimal PRO Workbench Top Bar */}
      <div
        className="flex h-[40px] shrink-0 items-center justify-between gap-3 border-b px-4 text-[12px]"
        style={{ borderColor: "var(--border)" }}
      >
        <div className="flex min-w-0 items-center gap-3">
          <span
            className="font-code flex items-center gap-2 truncate font-medium"
            style={{ color: "var(--text-primary)" }}
          >
            <span>{file.path}</span>
            {dirty && (
              <span
                className="h-2 w-2 rounded-full"
                style={{ background: "var(--accent)" }}
                title="Modified"
              />
            )}
          </span>

          <div
            className="inline-flex items-center gap-0.5 rounded-md border p-0.5"
            style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
          >
            {(
              [
                ["edit", t(lang, "pro.edit")],
                ["diff", t(lang, "pro.diff")],
                ["doc", t(lang, "pro.doc")],
              ] as [EditorSubMode, string][]
            ).map(([k, label]) => {
              const active = subMode === k;
              return (
                <button
                  key={k}
                  type="button"
                  onClick={() => setSubMode(k)}
                  className="cursor-pointer rounded px-2.5 py-0.5 text-[11.5px] transition-colors duration-150"
                  style={{
                    background: active ? "var(--accent-tint)" : "transparent",
                    color: active ? "var(--accent-ink)" : "var(--text-secondary)",
                    fontWeight: active ? 600 : 500,
                  }}
                >
                  {label}
                </button>
              );
            })}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            onClick={handleFormat}
            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1 text-[11.5px] font-medium"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border)",
              color: "var(--text-secondary)",
            }}
          >
            <Wand2 className="h-3 w-3" />
            <span>{t(lang, "pro.format")}</span>
          </button>
          <button
            type="button"
            onClick={handleSave}
            className="inline-flex cursor-pointer items-center gap-1.5 rounded-md px-2.5 py-1 text-[11.5px] font-semibold transition-colors"
            style={{
              background: savedFlash ? "var(--status-ok)" : "var(--accent)",
              color: savedFlash ? "#ffffff" : "var(--accent-text)",
            }}
          >
            {savedFlash ? <Check className="h-3 w-3" /> : <Save className="h-3 w-3" />}
            <span>{savedFlash ? t(lang, "pro.saved") : t(lang, "pro.save")}</span>
          </button>
        </div>
      </div>

      {/* Main Editor / Diff / Doc Surface */}
      <div className="relative min-h-0 flex-1 overflow-hidden">
        {subMode === "edit" && <div ref={hostRef} className="h-full w-full" />}

        {subMode === "diff" && (
          <div className="h-full overflow-y-auto p-5">
            <DiffCard
              lang={lang}
              resolvedTheme={resolvedTheme}
              diff={diffData}
              onApproveToggle={() => setDiffApproved((v) => !v)}
              onOpenReview={() => setSubMode("edit")}
            />
          </div>
        )}

        {subMode === "doc" && (
          <div className="h-full overflow-y-auto px-7 py-5">
            {file.lang === "markdown" ? (
              <div
                className="doc-prose max-w-3xl"
                dangerouslySetInnerHTML={{ __html: renderedMarkdown }}
              />
            ) : (
              <div
                className="overflow-hidden rounded-lg border"
                style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
              >
                <HighlightedSource
                  code={file.content}
                  lang={file.lang}
                  resolvedTheme={resolvedTheme}
                />
              </div>
            )}
          </div>
        )}

        {/* Floating Selection Action: Ask Iris about Lx-Ly */}
        <AnimatePresence>
          {subMode === "edit" && selectionRange && (
            <motion.button
              type="button"
              initial={{ opacity: 0, scale: 0.92, y: 6 }}
              animate={{ opacity: 1, scale: 1, y: 0 }}
              exit={{ opacity: 0, scale: 0.92, y: 6 }}
              transition={{ duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
              onClick={() => {
                onAskIrisSelection(
                  `Review ${file.path}:L${selectionRange.start}-L${selectionRange.end} — verify edge cases and clarity.`,
                );
                setSelectionRange(null);
              }}
              className="absolute right-6 bottom-5 z-20 inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-3.5 py-1.5 text-[12px] font-semibold"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-active)",
                color: "var(--accent-ink)",
                boxShadow: "var(--shadow-float)",
              }}
            >
              <Sparkles className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
              <span>
                {t(lang, "pro.ask_iris", {
                  start: selectionRange.start,
                  end: selectionRange.end,
                })}
              </span>
            </motion.button>
          )}
        </AnimatePresence>
      </div>
    </div>
  );
}
