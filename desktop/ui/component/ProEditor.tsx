import { useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { AnimatePresence, motion } from "motion/react";
import {
  ArrowDown,
  ArrowUp,
  Check,
  ChevronDown,
  ChevronRight,
  ClipboardPaste,
  Copy,
  Quote,
  Replace,
  Save,
  Scissors,
  Search,
  Sparkles,
  TextSelect,
  Wand2,
  X,
} from "lucide-react";
import { EditorState } from "@codemirror/state";
import {
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
} from "@codemirror/view";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import {
  acceptCompletion,
  autocompletion,
  closeBrackets,
  closeBracketsKeymap,
  completionKeymap,
} from "@codemirror/autocomplete";
import {
  bracketMatching,
  indentOnInput,
  syntaxHighlighting,
} from "@codemirror/language";
import {
  SearchQuery,
  findNext,
  findPrevious,
  highlightSelectionMatches,
  replaceAll,
  replaceNext,
  search,
  setSearchQuery,
} from "@codemirror/search";
import { marked } from "marked";
import { handleSafeMarkdownClick, sanitizeMarkdownHtml } from "./sanitizeHtml";
import type {
  CodingPrefs,
  ComposerContextChip,
  DiffAttachment,
  LanguageCode,
  WorkspaceFile,
} from "../bridge/types";
import {
  DEFAULT_CODING_PREFS,
  type FileContentDTO,
  type FileSaveDTO,
  type FormatContentDTO,
} from "../bridge/client";
import { t } from "../bridge/locale";
import { DiffCard, HighlightedSource } from "./CodeBlock";
import {
  buildCompletionSource,
  getHighlightStyle,
  resolveEditorLanguage,
} from "./codingEngine";

type EditorSubMode = "edit" | "diff" | "doc";

function formatLocalTextBuffer(path: string, raw: string): FormatContentDTO {
  const lower = path.toLowerCase();
  if (lower.endsWith(".json")) {
    const trimmed = raw.trim();
    if (!trimmed) {
      return { content: "", formatted: true, changed: raw !== "", engine: "json" };
    }
    try {
      const pretty = JSON.stringify(JSON.parse(trimmed), null, 2);
      return { content: pretty, formatted: true, changed: pretty !== raw, engine: "json" };
    } catch (err) {
      return {
        content: raw,
        formatted: false,
        changed: false,
        engine: "json",
        error: err instanceof Error ? err.message : "Invalid JSON syntax",
      };
    }
  }

  const normalized = raw.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const isBraceLang =
    lower.endsWith(".js") ||
    lower.endsWith(".jsx") ||
    lower.endsWith(".ts") ||
    lower.endsWith(".tsx") ||
    lower.endsWith(".css") ||
    lower.endsWith(".scss") ||
    lower.endsWith(".go");

  const lines = normalized.split("\n");
  const out: string[] = [];
  let blankRun = 0;
  let indentLevel = 0;
  const indentUnit = lower.endsWith(".go") ? "\t" : "  ";

  for (const line of lines) {
    const trimmedRight = line.replace(/[ \t]+$/, "");
    if (trimmedRight.trim() === "") {
      blankRun++;
      if (blankRun > 1) continue;
      out.push("");
      continue;
    }
    blankRun = 0;

    if (isBraceLang) {
      const stripped = trimmedRight.trim();
      const leadingClose = stripped.startsWith("}") || stripped.startsWith("]") || stripped.startsWith(")");
      const effectiveIndent = Math.max(0, leadingClose ? indentLevel - 1 : indentLevel);
      out.push(`${indentUnit.repeat(effectiveIndent)}${stripped}`);

      // Adjust brace balance ignoring quotes/comments roughly
      const noStr = stripped.replace(/(["'`])(?:\\.|(?!\1).)*\1/g, "").replace(/\/\/.*$/, "");
      const opens = (noStr.match(/[{([]/g) ?? []).length;
      const closes = (noStr.match(/[})\]]/g) ?? []).length;
      indentLevel = Math.max(0, indentLevel + opens - closes);
    } else {
      out.push(trimmedRight);
    }
  }

  while (out.length > 0 && out[out.length - 1] === "") {
    out.pop();
  }
  const result = out.length > 0 ? out.join("\n") : "";
  return {
    content: result,
    formatted: true,
    changed: result !== raw,
    engine: isBraceLang ? "indent" : "whitespace",
  };
}

const SUPPORTED_ENCODINGS: { id: string; label: string }[] = [
  { id: "utf-8", label: "UTF-8" },
  { id: "utf-8-bom", label: "UTF-8 BOM" },
  { id: "utf-16le", label: "UTF-16 LE" },
  { id: "utf-16be", label: "UTF-16 BE" },
  { id: "gb18030", label: "GB18030 / GBK" },
  { id: "big5", label: "Big5" },
  { id: "shift_jis", label: "Shift_JIS" },
  { id: "windows-1252", label: "Windows-1252" },
];

function formatEncodingLabel(enc?: string): string {
  const norm = (enc || "utf-8").toLowerCase();
  return SUPPORTED_ENCODINGS.find((e) => e.id === norm)?.label ?? norm.toUpperCase();
}

interface ProEditorProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  file?: WorkspaceFile | null;
  agentName?: string;
  codingPrefs?: CodingPrefs;
  onUpdateFileContent: (path: string, content: string) => void;
  onSaveFile?: (
    path: string,
    content: string,
    formatGo: boolean,
    opts?: { encoding?: string; forceOverwrite?: boolean },
  ) => Promise<FileSaveDTO | string | void> | void;
  onReopenEncoding?: (path: string, encoding: string) => Promise<FileContentDTO | null> | void;
  onAcceptDiskVersion?: (path: string, content: string, hash: string, encoding: string) => void;
  onFormatFile?: (path: string, content: string) => Promise<FormatContentDTO | null>;
  onAttachContextChip: (chip: ComposerContextChip) => void;
}

function buildQuickDiff(file: WorkspaceFile): DiffAttachment {
  const orig = file.originalContent.replace(/\r\n/g, "\n").split("\n");
  const curr = file.content.replace(/\r\n/g, "\n").split("\n");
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
  agentName = "Iris",
  codingPrefs,
  onUpdateFileContent,
  onSaveFile,
  onReopenEncoding,
  onAcceptDiskVersion,
  onFormatFile,
  onAttachContextChip,
}: ProEditorProps) {
  const effectiveCoding = codingPrefs ?? DEFAULT_CODING_PREFS;
  const codingDepsKey = useMemo(() => JSON.stringify(effectiveCoding), [effectiveCoding]);
  const [subMode, setSubMode] = useState<EditorSubMode>("edit");
  const [savedFlash, setSavedFlash] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [encodingMenuOpen, setEncodingMenuOpen] = useState(false);
  const [encodingMode, setEncodingMode] = useState<"reopen" | "saveAs">("reopen");
  const [conflictModal, setConflictModal] = useState<{
    diskContent: string;
    diskHash: string;
    diskEncoding: string;
  } | null>(null);
  const [formatState, setFormatState] = useState<{
    kind: "idle" | "formatted" | "clean" | "error";
    detail?: string;
  }>({ kind: "idle" });
  const formatTimerRef = useRef<number>(0);
  const activePathRef = useRef<string>(file?.path ?? "");
  activePathRef.current = file?.path ?? "";

  useEffect(() => {
    setConflictModal(null);
    setSaveError(null);
    setEncodingMenuOpen(false);
    setFormatState({ kind: "idle" });
  }, [file?.path]);

  useEffect(() => {
    return () => {
      if (formatTimerRef.current) window.clearTimeout(formatTimerRef.current);
    };
  }, []);
  const [selectionRange, setSelectionRange] = useState<{
    start: number;
    end: number;
    text: string;
  } | null>(null);
  const [diffApproved, setDiffApproved] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [replaceOpen, setReplaceOpen] = useState(false);
  const [findText, setFindText] = useState("");
  const [replaceText, setReplaceText] = useState("");
  const [findCase, setFindCase] = useState(false);
  const [findWord, setFindWord] = useState(false);
  const [findRegex, setFindRegex] = useState(false);
  const [matchStats, setMatchStats] = useState<{ current: number; total: number }>({
    current: 0,
    total: 0,
  });
  const [ctxMenu, setCtxMenu] = useState<{
    x: number;
    y: number;
    selectedText: string;
    startLine: number;
    endLine: number;
  } | null>(null);
  const hostRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const ctxMenuRef = useRef<HTMLDivElement>(null);
  const findInputRef = useRef<HTMLInputElement>(null);
  const saveActionRef = useRef<() => void>(() => {});
  const openFindRef = useRef<(withReplace: boolean) => void>(() => {});
  const closeFindRef = useRef<() => void>(() => {});
  const recomputeMatchesRef = useRef<() => void>(() => {});

  useEffect(() => {
    if (!ctxMenu) return;
    const onDown = (e: MouseEvent) => {
      if (ctxMenuRef.current && !ctxMenuRef.current.contains(e.target as Node)) {
        setCtxMenu(null);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setCtxMenu(null);
    };
    const onBlur = () => setCtxMenu(null);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    window.addEventListener("blur", onBlur);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("blur", onBlur);
    };
  }, [ctxMenu]);

  useEffect(() => {
    if (!encodingMenuOpen && !conflictModal) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (conflictModal) {
        setConflictModal(null);
      } else if (encodingMenuOpen) {
        setEncodingMenuOpen(false);
      }
    };
    document.addEventListener("keydown", onEsc);
    return () => document.removeEventListener("keydown", onEsc);
  }, [encodingMenuOpen, conflictModal]);

  const dirty = file ? file.content !== (file.savedContent ?? file.originalContent) : false;

  const syncSearchQuery = (
    nextSearch: string,
    nextReplace: string,
    caseSensitive: boolean,
    wholeWord: boolean,
    regexp: boolean,
  ) => {
    const view = viewRef.current;
    if (!view) {
      setMatchStats({ current: 0, total: 0 });
      return;
    }
    const query = new SearchQuery({
      search: nextSearch,
      replace: nextReplace,
      caseSensitive,
      wholeWord,
      regexp,
    });
    view.dispatch({ effects: setSearchQuery.of(query) });
    if (!nextSearch || !query.valid) {
      setMatchStats({ current: 0, total: 0 });
      return;
    }
    try {
      const cursor = query.getCursor(view.state.doc);
      const selFrom = view.state.selection.main.from;
      const selTo = view.state.selection.main.to;
      let total = 0;
      let current = 0;
      for (let item = cursor.next(); !item.done && total < 2000; item = cursor.next()) {
        total++;
        if (item.value.from === selFrom && item.value.to === selTo) {
          current = total;
        } else if (current === 0 && item.value.from >= selFrom) {
          current = total;
        }
      }
      if (current === 0 && total > 0) current = 1;
      setMatchStats({ current, total });
    } catch {
      setMatchStats({ current: 0, total: 0 });
    }
  };

  recomputeMatchesRef.current = () => {
    if (!findOpen) return;
    syncSearchQuery(findText, replaceText, findCase, findWord, findRegex);
  };

  openFindRef.current = (withReplace: boolean) => {
    setFindOpen(true);
    if (withReplace) setReplaceOpen(true);
    const view = viewRef.current;
    if (view) {
      const sel = view.state.selection.main;
      if (!sel.empty) {
        const picked = view.state.sliceDoc(sel.from, sel.to);
        if (picked && !picked.includes("\n") && picked.length <= 160) {
          setFindText(picked);
        }
      }
    }
    requestAnimationFrame(() => {
      findInputRef.current?.focus();
      findInputRef.current?.select();
    });
  };

  closeFindRef.current = () => {
    setFindOpen(false);
    setReplaceOpen(false);
    const view = viewRef.current;
    if (view) {
      view.dispatch({ effects: setSearchQuery.of(new SearchQuery({ search: "" })) });
      view.focus();
    }
    setMatchStats({ current: 0, total: 0 });
  };

  useEffect(() => {
    if (!findOpen) return;
    syncSearchQuery(findText, replaceText, findCase, findWord, findRegex);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [findOpen, findText, replaceText, findCase, findWord, findRegex, file?.path, subMode]);

  useEffect(() => {
    if (!file || subMode !== "edit" || !hostRef.current) return;

    const resolvedLang = resolveEditorLanguage(
      file.path,
      String(file.lang),
      effectiveCoding.customLanguages,
    );
    const langExt = resolvedLang.extension;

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
          backgroundColor: "rgba(var(--rail-rgb), 0.24)",
          borderRight: "1px solid var(--border)",
          color: "var(--text-faint)",
          paddingRight: "8px",
        },
        ".cm-activeLine": {
          backgroundColor:
            resolvedTheme === "dark"
              ? "rgba(108, 142, 232, 0.10)"
              : "rgba(26, 115, 232, 0.065)",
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
        ".cm-matchingBracket": {
          backgroundColor:
            resolvedTheme === "dark"
              ? "rgba(108, 142, 232, 0.26)"
              : "rgba(26, 115, 232, 0.16)",
          outline:
            resolvedTheme === "dark"
              ? "1px solid rgba(143, 176, 247, 0.55)"
              : "1px solid rgba(26, 115, 232, 0.42)",
          borderRadius: "2px",
        },
        ".cm-searchMatch": {
          backgroundColor:
            resolvedTheme === "dark"
              ? "rgba(245, 158, 11, 0.28)"
              : "rgba(245, 158, 11, 0.24)",
          borderRadius: "2px",
        },
        ".cm-searchMatch-selected": {
          backgroundColor:
            resolvedTheme === "dark"
              ? "rgba(245, 158, 11, 0.52)"
              : "rgba(245, 158, 11, 0.48)",
          outline: "1px solid #D97706",
          borderRadius: "2px",
        },
        ".cm-selectionMatch": {
          backgroundColor:
            resolvedTheme === "dark"
              ? "rgba(108, 142, 232, 0.16)"
              : "rgba(26, 115, 232, 0.10)",
          borderRadius: "2px",
        },
        ".cm-tooltip": {
          backgroundColor: "var(--bg-card)",
          border: "1px solid var(--border-strong)",
          borderRadius: "8px",
          boxShadow: "var(--shadow-float)",
          overflow: "hidden",
          color: "var(--text-primary)",
        },
        ".cm-tooltip.cm-tooltip-autocomplete > ul": {
          fontFamily: "var(--font-mono)",
          fontSize: "12px",
          padding: "4px",
          maxHeight: "240px",
        },
        ".cm-tooltip.cm-tooltip-autocomplete > ul > li": {
          borderRadius: "6px",
          padding: "4px 8px",
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: "12px",
          color: "var(--text-primary)",
        },
        ".cm-tooltip.cm-tooltip-autocomplete > ul > li[aria-selected]": {
          backgroundColor: "var(--accent-tint)",
          color: "var(--accent-ink)",
          fontWeight: "600",
        },
        ".cm-completionDetail": {
          color: "var(--text-faint)",
          fontSize: "11px",
          fontStyle: "normal",
          marginLeft: "8px",
        },
        ".cm-completionMatchedText": {
          textDecoration: "none",
          color: "var(--accent)",
          fontWeight: "600",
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
        recomputeMatchesRef.current();
      }
      if (update.selectionSet) {
        const sel = update.state.selection.main;
        if (!sel.empty) {
          const start = update.state.doc.lineAt(sel.from).number;
          const end = update.state.doc.lineAt(sel.to).number;
          const text = update.state.sliceDoc(sel.from, sel.to);
          setSelectionRange({ start, end, text });
        } else {
          setSelectionRange(null);
        }
        recomputeMatchesRef.current();
      }
    });

    const completionExts = effectiveCoding.autocompleteEnabled
      ? [
          autocompletion({
            override: [
              buildCompletionSource({
                languageKey: resolvedLang.languageKey,
                customLang: resolvedLang.customLang,
                includeBufferWords: effectiveCoding.autocompleteBufferWords,
              }),
            ],
            activateOnTyping: effectiveCoding.autocompleteOnTyping,
            icons: false,
            maxRenderedOptions: 14,
          }),
        ]
      : [];

    const bracketExts = effectiveCoding.autocompleteAutoBrackets
      ? [
          closeBrackets(),
          EditorState.languageData.of(() => [
            { closeBrackets: { brackets: ["(", "[", "{", "'", '"', "`"] } },
          ]),
        ]
      : [];

    const state = EditorState.create({
      doc: file.content,
      extensions: [
        lineNumbers(),
        highlightActiveLine(),
        highlightActiveLineGutter(),
        history(),
        indentOnInput(),
        EditorState.tabSize.of(effectiveCoding.tabSize === 4 ? 4 : 2),
        EditorState.readOnly.of(Boolean(file.readOnly || file.isBinary)),
        bracketMatching(),
        ...bracketExts,
        ...completionExts,
        search(),
        highlightSelectionMatches(),
        keymap.of([
          {
            key: "Mod-s",
            run: () => {
              saveActionRef.current();
              return true;
            },
          },
          {
            key: "Mod-f",
            run: () => {
              openFindRef.current(false);
              return true;
            },
          },
          {
            key: "Mod-h",
            run: () => {
              openFindRef.current(true);
              return true;
            },
          },
          {
            key: "Escape",
            run: () => {
              closeFindRef.current();
              return false;
            },
          },
          ...(effectiveCoding.autocompleteEnabled
            ? [{ key: "Tab", run: acceptCompletion }, ...completionKeymap]
            : []),
          indentWithTab,
          ...(effectiveCoding.autocompleteAutoBrackets ? closeBracketsKeymap : []),
          ...defaultKeymap,
          ...historyKeymap,
        ]),
        langExt,
        syntaxHighlighting(
          getHighlightStyle(effectiveCoding.highlightStyle, resolvedTheme),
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
    // Rebuild editor cleanly when switching file, theme, coding preferences, or returning to edit mode.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [file?.path, resolvedTheme, subMode, codingDepsKey]);

  // Sync asynchronously hydrated file content from disk into the already-mounted CodeMirror view
  useEffect(() => {
    if (!file || subMode !== "edit" || !viewRef.current) return;
    const view = viewRef.current;
    const cur = view.state.doc.toString();
    if (cur !== file.content) {
      const nextAnchor = Math.min(view.state.selection.main.anchor, file.content.length);
      view.dispatch({
        changes: { from: 0, to: cur.length, insert: file.content },
        selection: { anchor: nextAnchor },
      });
    }
  }, [file?.path, file?.content, subMode]);

  const diffData = useMemo(() => {
    if (!file) return null;
    const d = buildQuickDiff(file);
    d.approved = diffApproved;
    return d;
  }, [file, diffApproved]);

  const renderedMarkdown = useMemo(() => {
    if (!file || file.lang !== "markdown") return "";
    return sanitizeMarkdownHtml(marked.parse(file.content, { async: false }) as string);
  }, [file]);

  if (!file) {
    return (
      <div
        data-pro-editor-surface="true"
        className="relative z-10 flex h-full min-h-0 min-w-0 flex-1 flex-col items-center justify-center p-8 text-center select-none"
        style={{
          background: "var(--bg-pro-editor)",
          backdropFilter: "var(--pro-editor-backdrop)",
        }}
      >
        <div className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
          {lang === "zh-CN" ? "尚未打开文件" : "No File Open in PRO Workbench"}
        </div>
        <p className="mt-1.5 max-w-[340px] text-[12px]" style={{ color: "var(--text-secondary)" }}>
          {lang === "zh-CN"
            ? "在左侧挂载项目文件夹并选择任意源码文件，即可在此直接编辑、对比 Git Diff 或运行 gofmt 格式化。"
            : "Mount a project folder in the sidebar and select any file to edit, inspect Git diffs, or format with gofmt."}
        </p>
      </div>
    );
  }

  const isReadOnlyFile = Boolean(file.readOnly || file.isBinary);

  const handleSave = async (opts?: { encoding?: string; forceOverwrite?: boolean }) => {
    if (isReadOnlyFile) return;
    const targetPath = file.path;
    const targetEncoding = file.encoding ?? "utf-8";
    setSaveError(null);
    const liveContent = viewRef.current ? viewRef.current.state.doc.toString() : file.content;
    if (liveContent !== file.content) {
      onUpdateFileContent(targetPath, liveContent);
    }
    try {
      const saved = await onSaveFile?.(targetPath, liveContent, false, opts);
      if (activePathRef.current !== targetPath) return;
      if (saved && typeof saved === "object" && "conflict" in saved && saved.conflict) {
        setConflictModal({
          diskContent: saved.diskContent ?? "",
          diskHash: saved.diskHash ?? "",
          diskEncoding: saved.diskEncoding ?? targetEncoding,
        });
        return;
      }
      setConflictModal(null);
      const savedContent =
        typeof saved === "string"
          ? saved
          : saved && typeof saved === "object" && typeof saved.content === "string"
            ? saved.content
            : undefined;
      if (typeof savedContent === "string" && savedContent !== liveContent) {
        onUpdateFileContent(targetPath, savedContent);
        if (viewRef.current && activePathRef.current === targetPath) {
          viewRef.current.dispatch({
            changes: { from: 0, to: viewRef.current.state.doc.length, insert: savedContent },
          });
        }
      }
      setSavedFlash(true);
      setTimeout(() => setSavedFlash(false), 1400);
    } catch (err) {
      if (activePathRef.current !== targetPath) return;
      setSaveError(err instanceof Error ? err.message : String(err));
    }
  };
  saveActionRef.current = () => {
    void handleSave();
  };

  const handleReopenWithEncoding = async (enc: string) => {
    const targetPath = file.path;
    setEncodingMenuOpen(false);
    setSaveError(null);
    try {
      const dto = await onReopenEncoding?.(targetPath, enc);
      if (activePathRef.current !== targetPath) return;
      if (dto && viewRef.current) {
        viewRef.current.dispatch({
          changes: { from: 0, to: viewRef.current.state.doc.length, insert: dto.content },
        });
      }
    } catch (err) {
      if (activePathRef.current !== targetPath) return;
      setSaveError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleSaveWithEncoding = async (enc: string) => {
    setEncodingMenuOpen(false);
    await handleSave({ encoding: enc });
  };

  const openEditorContextMenu = (e: React.MouseEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    const view = viewRef.current;
    let selectedText = "";
    let startLine = 1;
    let endLine = 1;
    if (view) {
      const sel = view.state.selection.main;
      startLine = view.state.doc.lineAt(sel.from).number;
      endLine = view.state.doc.lineAt(sel.to).number;
      if (!sel.empty) {
        selectedText = view.state.sliceDoc(sel.from, sel.to);
      }
    }
    const menuW = 248;
    const menuH = file.lang === "go" ? 380 : 348;
    setCtxMenu({
      x: Math.max(8, Math.min(e.clientX, window.innerWidth - menuW)),
      y: Math.max(8, Math.min(e.clientY, window.innerHeight - menuH)),
      selectedText,
      startLine,
      endLine,
    });
  };

  const formatLineRef = (startLine: number, endLine: number) =>
    startLine === endLine ? `L${startLine}` : `L${startLine}-L${endLine}`;

  const buildContextChip = (
    kind: "ask" | "quote",
    startLine: number,
    endLine: number,
    selectedText: string,
  ): ComposerContextChip => {
    let snippet = selectedText.trim();
    if (!snippet && viewRef.current) {
      const clamped = Math.max(1, Math.min(startLine, viewRef.current.state.doc.lines));
      snippet = viewRef.current.state.doc.line(clamped).text.trim();
    }
    return {
      id: `ctx-${kind}-${file.path}-${startLine}-${endLine}-${Date.now()}`,
      kind,
      filePath: file.path,
      fileName: file.name,
      lang: file.lang,
      startLine,
      endLine,
      snippet,
    };
  };

  const handleContextAsk = () => {
    if (!ctxMenu) return;
    onAttachContextChip(
      buildContextChip("ask", ctxMenu.startLine, ctxMenu.endLine, ctxMenu.selectedText),
    );
    setCtxMenu(null);
  };

  const handleContextQuote = () => {
    if (!ctxMenu) return;
    onAttachContextChip(
      buildContextChip("quote", ctxMenu.startLine, ctxMenu.endLine, ctxMenu.selectedText),
    );
    setCtxMenu(null);
  };

  const handleContextCopy = async () => {
    const view = viewRef.current;
    if (!view) {
      setCtxMenu(null);
      return;
    }
    const sel = view.state.selection.main;
    const text = sel.empty
      ? view.state.doc.lineAt(sel.from).text
      : view.state.sliceDoc(sel.from, sel.to);
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // Ignore clipboard denial in restricted iframe contexts.
    }
    setCtxMenu(null);
  };

  const handleContextCut = async () => {
    const view = viewRef.current;
    if (!view) {
      setCtxMenu(null);
      return;
    }
    const sel = view.state.selection.main;
    if (!sel.empty) {
      const text = view.state.sliceDoc(sel.from, sel.to);
      try {
        await navigator.clipboard.writeText(text);
      } catch {
        // Ignore clipboard denial.
      }
      view.dispatch({ changes: { from: sel.from, to: sel.to, insert: "" } });
      view.focus();
    }
    setCtxMenu(null);
  };

  const handleContextPaste = async () => {
    const view = viewRef.current;
    if (!view) {
      setCtxMenu(null);
      return;
    }
    try {
      const clip = await navigator.clipboard.readText();
      if (clip) {
        const sel = view.state.selection.main;
        view.dispatch({
          changes: { from: sel.from, to: sel.to, insert: clip },
          selection: { anchor: sel.from + clip.length },
        });
        view.focus();
      }
    } catch {
      // Ignore clipboard denial.
    }
    setCtxMenu(null);
  };

  const handleContextSelectAll = () => {
    const view = viewRef.current;
    if (view) {
      view.dispatch({ selection: { anchor: 0, head: view.state.doc.length } });
      view.focus();
    }
    setCtxMenu(null);
  };

  const flashFormatState = (
    kind: "formatted" | "clean" | "error",
    detail?: string,
    durationMs = 1800,
  ) => {
    if (formatTimerRef.current) window.clearTimeout(formatTimerRef.current);
    setFormatState({ kind, detail });
    formatTimerRef.current = window.setTimeout(() => {
      setFormatState({ kind: "idle" });
    }, durationMs);
  };

  const handleFormat = async () => {
    if (isReadOnlyFile) return;
    const targetPath = file.path;
    const currentText = viewRef.current ? viewRef.current.state.doc.toString() : file.content;
    const lowerPath = targetPath.toLowerCase();
    let result: FormatContentDTO | null = null;

    if (onFormatFile && (lowerPath.endsWith(".go") || lowerPath.endsWith(".json"))) {
      try {
        result = await onFormatFile(targetPath, currentText);
      } catch {
        result = null;
      }
      if (activePathRef.current !== targetPath) return;
    }
    if (!result) {
      result = formatLocalTextBuffer(targetPath, currentText);
    }

    if (!result.formatted) {
      flashFormatState(
        "error",
        result.error || (lang === "zh-CN" ? "语法有误，无法格式化" : "Syntax error — unable to format"),
        4200,
      );
      return;
    }

    if (result.content !== currentText) {
      onUpdateFileContent(targetPath, result.content);
      if (viewRef.current && activePathRef.current === targetPath) {
        const prevAnchor = Math.min(viewRef.current.state.selection.main.anchor, result.content.length);
        viewRef.current.dispatch({
          changes: { from: 0, to: viewRef.current.state.doc.length, insert: result.content },
          selection: { anchor: prevAnchor },
        });
      }
      flashFormatState("formatted", result.engine);
    } else {
      flashFormatState("clean", result.engine);
    }
  };

  const formatHint = (() => {
    const lp = file.path.toLowerCase();
    if (lp.endsWith(".go")) return lang === "zh-CN" ? "使用 gofmt 规范 Go 源码（不自动保存）" : "Format Go source with gofmt (buffer only)";
    if (lp.endsWith(".json")) return lang === "zh-CN" ? "使用 2 空格缩进美化 JSON" : "Pretty-print JSON with 2-space indent";
    if (/\.(ts|tsx|js|jsx|css|scss)$/.test(lp)) return lang === "zh-CN" ? "规范缩进、换行符与行尾空白" : "Normalize code indentation, line endings & whitespace";
    return lang === "zh-CN" ? "规范换行符、清除行尾多余空白与连续空行" : "Normalize line endings, trim trailing spaces & extra blank lines";
  })();

  return (
    <div
      data-pro-editor-surface="true"
      className="relative z-10 flex h-full min-h-0 min-w-0 flex-1 flex-col"
      style={{
        background: "var(--bg-pro-editor)",
        backdropFilter: "var(--pro-editor-backdrop)",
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
                title={lang === "zh-CN" ? "已修改（未保存）" : "Modified (unsaved)"}
              />
            )}
          </span>

          <div
            className="inline-flex shrink-0 items-center gap-0.5 rounded-md border p-0.5"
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
                  className="shrink-0 cursor-pointer whitespace-nowrap rounded px-2 py-0.5 text-[11.5px] transition-colors duration-150"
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
          {subMode === "edit" && (
            <button
              type="button"
              data-pro-find-btn="true"
              title={lang === "zh-CN" ? "查找与替换 (Ctrl+F / Ctrl+H)" : "Find & Replace (Ctrl+F / Ctrl+H)"}
              onClick={() => openFindRef.current(false)}
              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-1 text-[11.5px] font-medium"
              style={{
                background: findOpen ? "var(--accent-tint)" : "var(--bg-card)",
                borderColor: findOpen ? "var(--border-active)" : "var(--border)",
                color: findOpen ? "var(--accent-ink)" : "var(--text-secondary)",
              }}
            >
              <Search className="h-3 w-3" />
              <span>{lang === "zh-CN" ? "查找" : "Find"}</span>
            </button>
          )}
          <button
            type="button"
            data-pro-format-btn="true"
            disabled={isReadOnlyFile}
            title={formatHint}
            onClick={() => void handleFormat()}
            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1 text-[11.5px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-45"
            style={{
              background:
                formatState.kind === "formatted"
                  ? "var(--status-ok-bg)"
                  : formatState.kind === "clean"
                    ? "var(--accent-tint)"
                    : formatState.kind === "error"
                      ? "var(--status-err-bg)"
                      : "var(--bg-card)",
              borderColor:
                formatState.kind === "formatted"
                  ? "rgba(19, 138, 91, 0.38)"
                  : formatState.kind === "clean"
                    ? "var(--border-active)"
                    : formatState.kind === "error"
                      ? "rgba(209, 59, 75, 0.42)"
                      : "var(--border)",
              color:
                formatState.kind === "formatted"
                  ? "var(--status-ok)"
                  : formatState.kind === "clean"
                    ? "var(--accent-ink)"
                    : formatState.kind === "error"
                      ? "var(--status-err)"
                      : "var(--text-secondary)",
            }}
          >
            {formatState.kind === "formatted" || formatState.kind === "clean" ? (
              <Check className="h-3 w-3" />
            ) : (
              <Wand2 className="h-3 w-3" />
            )}
            <span>
              {formatState.kind === "formatted"
                ? lang === "zh-CN"
                  ? "已格式化"
                  : "Formatted"
                : formatState.kind === "clean"
                  ? lang === "zh-CN"
                    ? "已规范"
                    : "Clean"
                  : formatState.kind === "error"
                    ? lang === "zh-CN"
                      ? "格式错误"
                      : "Format Error"
                    : t(lang, "pro.format")}
            </span>
          </button>
          {/* Encoding Badge + Reopen / Save-As Popover (P2-6) */}
          <div className="relative">
            <button
              type="button"
              data-pro-encoding-btn="true"
              disabled={isReadOnlyFile}
              onClick={() => setEncodingMenuOpen((v) => !v)}
              title={lang === "zh-CN" ? "文件编码（点击以其他编码重新打开或另存）" : "File encoding (reopen or save with another encoding)"}
              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-medium disabled:cursor-not-allowed disabled:opacity-45"
              style={{
                background: encodingMenuOpen ? "var(--accent-tint)" : "var(--bg-card)",
                borderColor: encodingMenuOpen ? "var(--border-active)" : "var(--border)",
                color: encodingMenuOpen ? "var(--accent-ink)" : "var(--text-secondary)",
              }}
            >
              <span className="font-code">{formatEncodingLabel(file.encoding)}</span>
              <ChevronDown className="h-3 w-3" />
            </button>
            {encodingMenuOpen && !isReadOnlyFile && (
              <div
                data-pro-encoding-menu="true"
                data-witty-overlay="true"
                className="absolute right-0 top-full z-40 mt-1.5 w-[236px] rounded-[10px] border p-2 text-[11.5px] shadow-xl"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                }}
              >
                <div className="mb-1 flex items-center justify-between px-1">
                  <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                    {lang === "zh-CN" ? "编码操作" : "Encoding"}
                  </span>
                  <button
                    type="button"
                    onClick={() => setEncodingMenuOpen(false)}
                    className="cursor-pointer rounded p-0.5 hover:opacity-75"
                    style={{ color: "var(--text-secondary)" }}
                  >
                    <X className="h-3 w-3" />
                  </button>
                </div>
                <div className="mb-1.5 flex gap-1 rounded-md p-0.5" style={{ background: "var(--bg-card-soft)" }}>
                  <button
                    type="button"
                    onClick={() => setEncodingMode("reopen")}
                    className="flex-1 cursor-pointer rounded px-1.5 py-1 text-[11px] font-medium"
                    style={{
                      background: encodingMode === "reopen" ? "var(--accent-tint)" : "transparent",
                      color: encodingMode === "reopen" ? "var(--accent-ink)" : "var(--text-secondary)",
                    }}
                  >
                    {lang === "zh-CN" ? "以编码重新打开" : "Reopen"}
                  </button>
                  <button
                    type="button"
                    onClick={() => setEncodingMode("saveAs")}
                    className="flex-1 cursor-pointer rounded px-1.5 py-1 text-[11px] font-medium"
                    style={{
                      background: encodingMode === "saveAs" ? "var(--accent-tint)" : "transparent",
                      color: encodingMode === "saveAs" ? "var(--accent-ink)" : "var(--text-secondary)",
                    }}
                  >
                    {lang === "zh-CN" ? "另存为编码" : "Save As"}
                  </button>
                </div>
                <div className="max-h-[210px] space-y-0.5 overflow-y-auto">
                  {SUPPORTED_ENCODINGS.map((enc) => {
                    const active = (file.encoding || "utf-8").toLowerCase() === enc.id;
                    return (
                      <button
                        key={enc.id}
                        type="button"
                        onClick={() =>
                          void (encodingMode === "reopen"
                            ? handleReopenWithEncoding(enc.id)
                            : handleSaveWithEncoding(enc.id))
                        }
                        className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-md px-2 py-1 text-left"
                        style={{
                          background: active ? "var(--accent-tint)" : "transparent",
                          color: active ? "var(--accent-ink)" : "var(--text-body)",
                        }}
                      >
                        <span className="font-code text-[11px]">{enc.label}</span>
                        {active && <Check className="h-3 w-3" />}
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </div>
          <button
            type="button"
            disabled={isReadOnlyFile}
            onClick={() => void handleSave()}
            className="inline-flex cursor-pointer items-center gap-1.5 rounded-md px-2.5 py-1 text-[11.5px] font-semibold transition-colors disabled:cursor-not-allowed disabled:opacity-45"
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

      {/* Binary / Read-Only Notice Banner (P2-6) */}
      {isReadOnlyFile && (
        <div
          data-pro-binary-banner="true"
          className="flex shrink-0 items-center justify-between gap-2 border-b px-4 py-1.5 text-[11.5px]"
          style={{
            background: "var(--status-warn-bg)",
            borderColor: "var(--border)",
            color: "var(--text-primary)",
          }}
        >
          <span>
            {lang === "zh-CN"
              ? "检测到二进制或不可编辑文件：已进入只读保护模式并禁用保存，防止损坏原始字节流。"
              : "Binary or read-only file detected: editing and saving are disabled to prevent data corruption."}
          </span>
        </div>
      )}

      {/* Save / Encoding Error Banner (P2-6) */}
      {saveError && (
        <div
          data-pro-save-error="true"
          className="flex shrink-0 items-center justify-between gap-2 border-b px-4 py-1.5 text-[11.5px]"
          style={{
            background: "var(--status-err-bg)",
            borderColor: "rgba(209, 59, 75, 0.30)",
            color: "var(--status-err)",
          }}
        >
          <span className="truncate">{saveError}</span>
          <button
            type="button"
            onClick={() => setSaveError(null)}
            className="cursor-pointer rounded p-0.5 hover:opacity-75"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {/* Format syntax error feedback strip */}
      {formatState.kind === "error" && formatState.detail && (
        <div
          data-pro-format-error="true"
          className="flex shrink-0 items-center justify-between gap-2 border-b px-4 py-1.5 text-[11.5px]"
          style={{
            background: "var(--status-err-bg)",
            borderColor: "rgba(209, 59, 75, 0.30)",
            color: "var(--status-err)",
          }}
        >
          <span className="font-code truncate">{formatState.detail}</span>
          <button
            type="button"
            onClick={() => setFormatState({ kind: "idle" })}
            className="cursor-pointer rounded p-0.5 hover:opacity-75"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {/* Main Editor / Diff / Doc Surface */}
      <div className="relative min-h-0 flex-1 overflow-hidden">
        {/* Glass Find & Replace Floating Bar (Ctrl+F / Ctrl+H) */}
        <AnimatePresence>
          {subMode === "edit" && findOpen && (
            <motion.div
              data-pro-find-bar="true"
              initial={{ opacity: 0, y: -8, scale: 0.98 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, y: -8, scale: 0.98 }}
              transition={{ duration: 0.14, ease: [0.22, 1, 0.36, 1] }}
              className="absolute top-2.5 right-4 z-30 flex w-[360px] flex-col gap-1.5 rounded-[10px] border p-2 text-[12px] select-none"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
                backdropFilter: "blur(18px)",
              }}
            >
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  title={lang === "zh-CN" ? "展开替换" : "Toggle Replace"}
                  onClick={() => setReplaceOpen((v) => !v)}
                  className="calm-ctl flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded"
                  style={{ color: "var(--text-secondary)" }}
                >
                  {replaceOpen ? (
                    <ChevronDown className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5" />
                  )}
                </button>
                <input
                  ref={findInputRef}
                  data-pro-find-input="true"
                  type="text"
                  value={findText}
                  onChange={(e) => setFindText(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") {
                      e.preventDefault();
                      closeFindRef.current();
                    } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "h") {
                      e.preventDefault();
                      setReplaceOpen(true);
                    } else if (e.key === "Enter" && viewRef.current) {
                      e.preventDefault();
                      if (e.shiftKey) {
                        findPrevious(viewRef.current);
                      } else {
                        findNext(viewRef.current);
                      }
                      recomputeMatchesRef.current();
                    }
                  }}
                  placeholder={lang === "zh-CN" ? "查找内容..." : "Find..."}
                  className="font-code min-w-0 flex-1 rounded-[6px] border px-2 py-1 text-[11.5px] outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
                <span
                  data-pro-find-count="true"
                  className="font-code w-11 shrink-0 text-right text-[10.5px]"
                  style={{
                    color:
                      findText && matchStats.total === 0
                        ? "var(--status-err)"
                        : "var(--text-faint)",
                  }}
                >
                  {findText ? `${matchStats.current}/${matchStats.total}` : "0/0"}
                </span>
                <button
                  type="button"
                  title={lang === "zh-CN" ? "区分大小写" : "Match Case"}
                  onClick={() => setFindCase((v) => !v)}
                  className="font-code flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded border text-[10.5px] font-semibold"
                  style={{
                    background: findCase ? "var(--accent-tint)" : "transparent",
                    borderColor: findCase ? "var(--border-active)" : "transparent",
                    color: findCase ? "var(--accent-ink)" : "var(--text-faint)",
                  }}
                >
                  Aa
                </button>
                <button
                  type="button"
                  title={lang === "zh-CN" ? "全词匹配" : "Whole Word"}
                  onClick={() => setFindWord((v) => !v)}
                  className="font-code flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded border text-[10.5px] font-semibold"
                  style={{
                    background: findWord ? "var(--accent-tint)" : "transparent",
                    borderColor: findWord ? "var(--border-active)" : "transparent",
                    color: findWord ? "var(--accent-ink)" : "var(--text-faint)",
                  }}
                >
                  W
                </button>
                <button
                  type="button"
                  title={lang === "zh-CN" ? "正则表达式" : "Regular Expression"}
                  onClick={() => setFindRegex((v) => !v)}
                  className="font-code flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded border text-[10.5px] font-semibold"
                  style={{
                    background: findRegex ? "var(--accent-tint)" : "transparent",
                    borderColor: findRegex ? "var(--border-active)" : "transparent",
                    color: findRegex ? "var(--accent-ink)" : "var(--text-faint)",
                  }}
                >
                  .*
                </button>
                <button
                  type="button"
                  title={lang === "zh-CN" ? "上一个 (Shift+Enter)" : "Previous Match"}
                  onClick={() => {
                    if (viewRef.current) {
                      findPrevious(viewRef.current);
                      recomputeMatchesRef.current();
                    }
                  }}
                  className="calm-ctl flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <ArrowUp className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  title={lang === "zh-CN" ? "下一个 (Enter)" : "Next Match"}
                  onClick={() => {
                    if (viewRef.current) {
                      findNext(viewRef.current);
                      recomputeMatchesRef.current();
                    }
                  }}
                  className="calm-ctl flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <ArrowDown className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  title={lang === "zh-CN" ? "关闭 (Esc)" : "Close (Esc)"}
                  onClick={() => closeFindRef.current()}
                  className="calm-ctl flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>

              {replaceOpen && (
                <div className="flex items-center gap-1.5 pl-7">
                  <input
                    data-pro-replace-input="true"
                    type="text"
                    value={replaceText}
                    onChange={(e) => setReplaceText(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Escape") {
                        e.preventDefault();
                        closeFindRef.current();
                      } else if (e.key === "Enter" && viewRef.current) {
                        e.preventDefault();
                        const beforeDoc = viewRef.current.state.doc;
                        replaceNext(viewRef.current);
                        if (viewRef.current.state.doc === beforeDoc) {
                          replaceNext(viewRef.current);
                        }
                        recomputeMatchesRef.current();
                      }
                    }}
                    placeholder={lang === "zh-CN" ? "替换为..." : "Replace with..."}
                    className="font-code min-w-0 flex-1 rounded-[6px] border px-2 py-1 text-[11.5px] outline-none"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  />
                  <button
                    type="button"
                    data-pro-replace-one="true"
                    onClick={() => {
                      if (viewRef.current) {
                        const beforeDoc = viewRef.current.state.doc;
                        replaceNext(viewRef.current);
                        if (viewRef.current.state.doc === beforeDoc) {
                          replaceNext(viewRef.current);
                        }
                        recomputeMatchesRef.current();
                      }
                    }}
                    className="calm-ctl shrink-0 cursor-pointer rounded-[6px] border px-2 py-1 text-[11px] font-medium"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border)",
                      color: "var(--text-primary)",
                    }}
                  >
                    {lang === "zh-CN" ? "替换" : "Replace"}
                  </button>
                  <button
                    type="button"
                    data-pro-replace-all="true"
                    onClick={() => {
                      if (viewRef.current) {
                        replaceAll(viewRef.current);
                        recomputeMatchesRef.current();
                      }
                    }}
                    className="calm-ctl shrink-0 cursor-pointer rounded-[6px] border px-2 py-1 text-[11px] font-semibold"
                    style={{
                      background: "var(--accent-tint)",
                      borderColor: "var(--border-active)",
                      color: "var(--accent-ink)",
                    }}
                  >
                    {lang === "zh-CN" ? "全部" : "All"}
                  </button>
                </div>
              )}
            </motion.div>
          )}
        </AnimatePresence>

        {subMode === "edit" && (
          <div
            ref={hostRef}
            onContextMenu={openEditorContextMenu}
            className="h-full w-full"
          />
        )}

        {subMode === "diff" && diffData && (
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
                onClick={handleSafeMarkdownClick}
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

        {/* Floating Selection Action: Ask Agent about Lx-Ly */}
        <AnimatePresence>
          {subMode === "edit" && selectionRange && (
            <motion.button
              type="button"
              initial={{ opacity: 0, scale: 0.92, y: 6 }}
              animate={{ opacity: 1, scale: 1, y: 0 }}
              exit={{ opacity: 0, scale: 0.92, y: 6 }}
              transition={{ duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
              onClick={() => {
                onAttachContextChip(
                  buildContextChip(
                    "ask",
                    selectionRange.start,
                    selectionRange.end,
                    selectionRange.text,
                  ),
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
                {lang === "zh-CN"
                  ? `向 ${agentName} 提问 L${selectionRange.start}–L${selectionRange.end}`
                  : `Ask ${agentName} · L${selectionRange.start}–L${selectionRange.end}`}
              </span>
            </motion.button>
          )}
        </AnimatePresence>
      </div>

      {/* Custom IDE Right-Click Context Menu (replaces bloated WebView2 default menu #4) */}
      {ctxMenu &&
        createPortal(
          <div
            ref={ctxMenuRef}
            data-pro-context-menu="true"
            data-witty-overlay="true"
            onContextMenu={(e) => e.preventDefault()}
            className="fixed z-[160] w-[236px] rounded-[9px] border p-1 text-[12px] select-none"
            style={{
              left: ctxMenu.x,
              top: ctxMenu.y,
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(18px)",
            }}
          >
            <button
              type="button"
              onClick={handleContextAsk}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left font-medium"
              style={{ color: "var(--accent-ink)", background: "var(--accent-tint)" }}
            >
              <span className="flex items-center gap-2 truncate">
                <Sparkles className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                <span className="truncate">
                  {ctxMenu.selectedText.trim()
                    ? lang === "zh-CN"
                      ? `向 ${agentName} 提问 (${formatLineRef(ctxMenu.startLine, ctxMenu.endLine)})`
                      : `Ask ${agentName} (${formatLineRef(ctxMenu.startLine, ctxMenu.endLine)})`
                    : lang === "zh-CN"
                      ? `向 ${agentName} 提问当前文件`
                      : `Ask ${agentName} about file`}
                </span>
              </span>
            </button>

            <button
              type="button"
              onClick={handleContextQuote}
              className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-primary)" }}
            >
              <span className="flex items-center gap-2 truncate">
                <Quote className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                <span className="truncate">
                  {ctxMenu.selectedText.trim()
                    ? lang === "zh-CN"
                      ? `引用到对话 (@${formatLineRef(ctxMenu.startLine, ctxMenu.endLine)})`
                      : `Quote Reference (@${formatLineRef(ctxMenu.startLine, ctxMenu.endLine)})`
                    : lang === "zh-CN"
                      ? `引用行号 (@L${ctxMenu.startLine})`
                      : `Quote Line (@L${ctxMenu.startLine})`}
                </span>
              </span>
            </button>

            <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />

            <button
              type="button"
              disabled={!ctxMenu.selectedText}
              onClick={() => void handleContextCut()}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Scissors className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "剪切" : "Cut"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+X
              </span>
            </button>

            <button
              type="button"
              onClick={() => void handleContextCopy()}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Copy className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "复制" : "Copy"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+C
              </span>
            </button>

            <button
              type="button"
              onClick={() => void handleContextPaste()}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <ClipboardPaste className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "粘贴" : "Paste"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+V
              </span>
            </button>

            <button
              type="button"
              onClick={handleContextSelectAll}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <TextSelect className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "全选" : "Select All"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+A
              </span>
            </button>

            <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />

            <button
              type="button"
              onClick={() => {
                setCtxMenu(null);
                openFindRef.current(false);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Search className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "查找" : "Find"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+F
              </span>
            </button>

            <button
              type="button"
              onClick={() => {
                setCtxMenu(null);
                openFindRef.current(true);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Replace className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "查找与替换" : "Find & Replace"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+H
              </span>
            </button>

            <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />

            <button
              type="button"
              disabled={isReadOnlyFile}
              onClick={() => {
                setCtxMenu(null);
                void handleSave();
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Save className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "保存文件" : "Save File"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+S
              </span>
            </button>

            <button
              type="button"
              disabled={isReadOnlyFile}
              onClick={() => {
                setCtxMenu(null);
                void handleFormat();
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Wand2 className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>
                  {file.lang === "go"
                    ? lang === "zh-CN"
                      ? "格式化 Go (gofmt)"
                      : "Format Go (gofmt)"
                    : lang === "zh-CN"
                      ? "格式化文档"
                      : "Format Document"}
                </span>
              </span>
            </button>
          </div>,
          document.body,
        )}
      {/* External Disk Conflict Diff Resolution Modal (P2-6) */}
      {conflictModal &&
        createPortal(
          <div
            data-pro-conflict-modal="true"
            data-witty-overlay="true"
            className="fixed inset-0 z-[170] flex items-center justify-center bg-black/50 p-4 backdrop-blur-sm"
          >
            <div
              className="flex max-h-[82vh] w-full max-w-[780px] flex-col overflow-hidden rounded-[12px] border shadow-2xl"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
              }}
            >
              <div
                className="flex items-center justify-between border-b px-4 py-3"
                style={{ borderColor: "var(--border)" }}
              >
                <div>
                  <div className="text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {lang === "zh-CN" ? "检测到外部磁盘变更冲突" : "Disk File Changed Externally"}
                  </div>
                  <div className="mt-0.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN"
                      ? `文件 ${file.name}（磁盘编码 ${formatEncodingLabel(conflictModal.diskEncoding)}）已被外部修改。下方对比「磁盘最新版」与「你的当前缓冲」：`
                      : `${file.name} (disk encoding: ${formatEncodingLabel(conflictModal.diskEncoding)}) changed on disk. Compare Disk vs Your Buffer below:`}
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => setConflictModal(null)}
                  className="cursor-pointer rounded p-1 hover:opacity-75"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
              <div className="min-h-0 flex-1 overflow-y-auto p-4">
                <DiffCard
                  lang={lang}
                  resolvedTheme={resolvedTheme}
                  diff={buildQuickDiff({
                    ...file,
                    originalContent: conflictModal.diskContent,
                    content: file.content,
                  })}
                  onApproveToggle={() => {}}
                  onOpenReview={() => {}}
                />
              </div>
              <div
                className="flex flex-wrap items-center justify-end gap-2 border-t px-4 py-3"
                style={{ borderColor: "var(--border)" }}
              >
                <button
                  type="button"
                  onClick={() => setConflictModal(null)}
                  className="calm-ctl cursor-pointer rounded-md border px-3 py-1.5 text-[12px]"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border)",
                    color: "var(--text-secondary)",
                  }}
                >
                  {lang === "zh-CN" ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    const { diskContent, diskHash, diskEncoding } = conflictModal;
                    onAcceptDiskVersion?.(file.path, diskContent, diskHash, diskEncoding);
                    if (viewRef.current) {
                      viewRef.current.dispatch({
                        changes: { from: 0, to: viewRef.current.state.doc.length, insert: diskContent },
                      });
                    }
                    setConflictModal(null);
                  }}
                  className="calm-ctl cursor-pointer rounded-md border px-3 py-1.5 text-[12px] font-medium"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                >
                  {lang === "zh-CN" ? "放弃修改并加载磁盘最新版" : "Discard Mine & Load Disk Version"}
                </button>
                <button
                  type="button"
                  onClick={() => void handleSave({ forceOverwrite: true })}
                  className="cursor-pointer rounded-md px-3 py-1.5 text-[12px] font-semibold"
                  style={{
                    background: "var(--accent)",
                    color: "var(--accent-text)",
                  }}
                >
                  {lang === "zh-CN" ? "用我的版本强制覆盖" : "Overwrite Disk with Mine"}
                </button>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
}
