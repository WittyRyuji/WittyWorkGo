import type { Extension } from "@codemirror/state";
import type { Completion, CompletionContext, CompletionResult, CompletionSource } from "@codemirror/autocomplete";
import { HighlightStyle, StreamLanguage } from "@codemirror/language";
import { tags } from "@lezer/highlight";
import { go } from "@codemirror/lang-go";
import { javascript } from "@codemirror/lang-javascript";
import { css } from "@codemirror/lang-css";
import { html } from "@codemirror/lang-html";
import { markdown } from "@codemirror/lang-markdown";
import { sql } from "@codemirror/lang-sql";
import type {
  CodeHighlightStyleId,
  CustomCodeLanguage,
  CustomLanguageBaseGrammar,
} from "../bridge/types";

export interface HighlightTokenPalette {
  kw: string;
  fn: string;
  type: string;
  str: string;
  num: string;
  comment: string;
  op: string;
  prop: string;
  meta: string;
  def: string;
  heading: string;
  link: string;
}

export interface CommunityHighlightStyleSpec {
  id: CodeHighlightStyleId;
  name: string;
  zhDesc: string;
  enDesc: string;
  lightPalette: HighlightTokenPalette;
  darkPalette: HighlightTokenPalette;
  light: HighlightStyle;
  dark: HighlightStyle;
}

function buildHighlightStyle(p: HighlightTokenPalette): HighlightStyle {
  return HighlightStyle.define([
    { tag: [tags.keyword, tags.controlKeyword, tags.definitionKeyword, tags.moduleKeyword, tags.modifier], color: p.kw, fontWeight: "500" },
    { tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], color: p.fn },
    { tag: [tags.typeName, tags.className, tags.namespace, tags.standard(tags.typeName), tags.tagName], color: p.type },
    { tag: [tags.string, tags.special(tags.string), tags.regexp], color: p.str },
    { tag: [tags.number, tags.bool, tags.null, tags.atom], color: p.num },
    { tag: [tags.comment, tags.lineComment, tags.blockComment], color: p.comment, fontStyle: "italic" },
    { tag: [tags.operator, tags.punctuation, tags.separator, tags.bracket], color: p.op },
    { tag: [tags.propertyName, tags.attributeName, tags.labelName], color: p.prop },
    { tag: [tags.meta, tags.escape], color: p.meta },
    { tag: [tags.definition(tags.variableName)], color: p.def },
    { tag: [tags.heading, tags.heading1, tags.heading2, tags.heading3], color: p.heading, fontWeight: "600" },
    { tag: tags.strong, fontWeight: "600", color: p.heading },
    { tag: tags.emphasis, fontStyle: "italic" },
    { tag: [tags.link, tags.url], color: p.link, textDecoration: "underline" },
    { tag: tags.monospace, color: p.kw },
  ]);
}

function defineStyle(
  id: CodeHighlightStyleId,
  name: string,
  zhDesc: string,
  enDesc: string,
  lightPalette: HighlightTokenPalette,
  darkPalette: HighlightTokenPalette,
): CommunityHighlightStyleSpec {
  return {
    id,
    name,
    zhDesc,
    enDesc,
    lightPalette,
    darkPalette,
    light: buildHighlightStyle(lightPalette),
    dark: buildHighlightStyle(darkPalette),
  };
}

export const COMMUNITY_HIGHLIGHT_STYLES: CommunityHighlightStyleSpec[] = [
  defineStyle(
    "witty-auto",
    "Witty Signature",
    "内置 Spotless Light / S3 Dark 清爽配色",
    "Built-in Spotless Light & S3 Dark signature palette",
    {
      kw: "#1565D8",
      fn: "#0E7C7B",
      type: "#7C3AED",
      str: "#138A5B",
      num: "#B45309",
      comment: "#858E9E",
      op: "#525C6E",
      prop: "#0369A1",
      meta: "#9333EA",
      def: "#0F766E",
      heading: "#111318",
      link: "#1A73E8",
    },
    {
      kw: "#8FB0F7",
      fn: "#7AC2C8",
      type: "#C4A7F5",
      str: "#6EE7B7",
      num: "#E0B370",
      comment: "#707685",
      op: "#9BA3B4",
      prop: "#93C5FD",
      meta: "#D8B4FE",
      def: "#5EEAD4",
      heading: "#ECEEF2",
      link: "#8FB0F7",
    },
  ),
  defineStyle(
    "github",
    "GitHub",
    "经典 GitHub Light / Dark 社区阅读风格",
    "Classic GitHub Light & Dark syntax palette",
    {
      kw: "#CF222E",
      fn: "#8250DF",
      type: "#953800",
      str: "#0A3069",
      num: "#0550AE",
      comment: "#6E7781",
      op: "#24292F",
      prop: "#0550AE",
      meta: "#8250DF",
      def: "#953800",
      heading: "#0550AE",
      link: "#0969DA",
    },
    {
      kw: "#FF7B72",
      fn: "#D2A8FF",
      type: "#FFA657",
      str: "#A5D6FF",
      num: "#79C0FF",
      comment: "#8B949E",
      op: "#C9D1D9",
      prop: "#79C0FF",
      meta: "#D2A8FF",
      def: "#FFA657",
      heading: "#79C0FF",
      link: "#58A6FF",
    },
  ),
  defineStyle(
    "one-dark",
    "One Dark Pro",
    "VS Code 最受欢迎的 Atom One 柔和均衡色",
    "Atom & VS Code classic balanced One palette",
    {
      kw: "#A626A4",
      fn: "#4078F2",
      type: "#C18401",
      str: "#50A14F",
      num: "#986801",
      comment: "#A0A1A7",
      op: "#383A42",
      prop: "#E45649",
      meta: "#0184BC",
      def: "#4078F2",
      heading: "#E45649",
      link: "#4078F2",
    },
    {
      kw: "#C678DD",
      fn: "#61AFEF",
      type: "#E5C07B",
      str: "#98C379",
      num: "#D19A66",
      comment: "#7F848E",
      op: "#ABB2BF",
      prop: "#E06C75",
      meta: "#56B6C2",
      def: "#61AFEF",
      heading: "#E06C75",
      link: "#61AFEF",
    },
  ),
  defineStyle(
    "tokyo-night",
    "Tokyo Night",
    "清爽蓝紫夜空渐变（Day / Storm 自适应）",
    "Crisp indigo & violet Tokyo Night Day/Storm",
    {
      kw: "#7847BD",
      fn: "#2E7DE9",
      type: "#007197",
      str: "#587539",
      num: "#B15C00",
      comment: "#848CB5",
      op: "#3760BF",
      prop: "#007197",
      meta: "#9854F1",
      def: "#2E7DE9",
      heading: "#3760BF",
      link: "#2E7DE9",
    },
    {
      kw: "#BB9AF7",
      fn: "#7AA2F7",
      type: "#2AC3DE",
      str: "#9ECE6A",
      num: "#FF9E64",
      comment: "#565F89",
      op: "#89DDFF",
      prop: "#73DACA",
      meta: "#9D7CD8",
      def: "#7AA2F7",
      heading: "#7AA2F7",
      link: "#7AA2F7",
    },
  ),
  defineStyle(
    "dracula",
    "Dracula",
    "高对比洋红与青绿荧光经典暗/亮适配",
    "High-contrast magenta, cyan & green classic",
    {
      kw: "#C2185B",
      fn: "#2E7D32",
      type: "#00838F",
      str: "#9A6700",
      num: "#6A1B9A",
      comment: "#6272A4",
      op: "#44475A",
      prop: "#00838F",
      meta: "#C2185B",
      def: "#2E7D32",
      heading: "#6A1B9A",
      link: "#0277BD",
    },
    {
      kw: "#FF79C6",
      fn: "#50FA7B",
      type: "#8BE9FD",
      str: "#F1FA8C",
      num: "#BD93F9",
      comment: "#6272A4",
      op: "#F8F8F2",
      prop: "#8BE9FD",
      meta: "#FFB86C",
      def: "#50FA7B",
      heading: "#BD93F9",
      link: "#8BE9FD",
    },
  ),
  defineStyle(
    "nord",
    "Nord",
    "北欧极地冰蓝低疲劳护眼配色",
    "Arctic north-bluish low-glare palette",
    {
      kw: "#4C6A92",
      fn: "#3B7A8C",
      type: "#2F6F7E",
      str: "#4F7D43",
      num: "#8C5A82",
      comment: "#7B88A1",
      op: "#4C566A",
      prop: "#3B7A8C",
      meta: "#A85D43",
      def: "#3B7A8C",
      heading: "#2E3440",
      link: "#4C6A92",
    },
    {
      kw: "#81A1C1",
      fn: "#88C0D0",
      type: "#8FBCBB",
      str: "#A3BE8C",
      num: "#B48EAD",
      comment: "#616E88",
      op: "#D8DEE9",
      prop: "#88C0D0",
      meta: "#D08770",
      def: "#88C0D0",
      heading: "#ECEFF4",
      link: "#88C0D0",
    },
  ),
  defineStyle(
    "catppuccin",
    "Catppuccin",
    "Latte / Mocha 柔和马卡龙粉彩社区主题",
    "Soothing pastel Catppuccin Latte & Mocha",
    {
      kw: "#8839EF",
      fn: "#1E66F5",
      type: "#DF8E1D",
      str: "#40A02B",
      num: "#FE640B",
      comment: "#7C7F93",
      op: "#04A5E5",
      prop: "#179299",
      meta: "#EA76CB",
      def: "#1E66F5",
      heading: "#4C4F69",
      link: "#1E66F5",
    },
    {
      kw: "#CBA6F7",
      fn: "#89B4FA",
      type: "#F9E2AF",
      str: "#A6E3A1",
      num: "#FAB387",
      comment: "#6C7086",
      op: "#89DCEB",
      prop: "#94E2D5",
      meta: "#F5C2E7",
      def: "#89B4FA",
      heading: "#CDD6F4",
      link: "#89B4FA",
    },
  ),
  defineStyle(
    "monokai",
    "Monokai Pro",
    "温暖高辨识度经典 Sublime / Monokai 配色",
    "Warm, crisp Monokai Pro contrast",
    {
      kw: "#D81B60",
      fn: "#558B2F",
      type: "#00838F",
      str: "#B26A00",
      num: "#6A1B9A",
      comment: "#75715E",
      op: "#49483E",
      prop: "#00838F",
      meta: "#D84315",
      def: "#558B2F",
      heading: "#272822",
      link: "#00838F",
    },
    {
      kw: "#FF6188",
      fn: "#A9DC76",
      type: "#78DCE8",
      str: "#FFD866",
      num: "#AB9DF2",
      comment: "#727072",
      op: "#FCFCFA",
      prop: "#78DCE8",
      meta: "#FC9867",
      def: "#A9DC76",
      heading: "#FCFCFA",
      link: "#78DCE8",
    },
  ),
  defineStyle(
    "solarized",
    "Solarized",
    "精密科学色彩对比（Solarized Light / Dark）",
    "Precision-calibrated Solarized Light & Dark",
    {
      kw: "#859900",
      fn: "#268BD2",
      type: "#B58900",
      str: "#2AA198",
      num: "#D33682",
      comment: "#93A1A1",
      op: "#586E75",
      prop: "#268BD2",
      meta: "#CB4B16",
      def: "#268BD2",
      heading: "#073642",
      link: "#268BD2",
    },
    {
      kw: "#859900",
      fn: "#268BD2",
      type: "#B58900",
      str: "#2AA198",
      num: "#D33682",
      comment: "#586E75",
      op: "#839496",
      prop: "#268BD2",
      meta: "#CB4B16",
      def: "#268BD2",
      heading: "#EEE8D5",
      link: "#268BD2",
    },
  ),
];

export function getHighlightStyle(
  styleId: CodeHighlightStyleId | string | undefined,
  theme: "light" | "dark",
): HighlightStyle {
  const found =
    COMMUNITY_HIGHLIGHT_STYLES.find((s) => s.id === styleId) ??
    COMMUNITY_HIGHLIGHT_STYLES[0]!;
  return theme === "dark" ? found.dark : found.light;
}

export function getHighlightPalette(
  styleId: CodeHighlightStyleId | string | undefined,
  theme: "light" | "dark",
): HighlightTokenPalette {
  const found =
    COMMUNITY_HIGHLIGHT_STYLES.find((s) => s.id === styleId) ??
    COMMUNITY_HIGHLIGHT_STYLES[0]!;
  return theme === "dark" ? found.darkPalette : found.lightPalette;
}

// ---------------------------------------------------------------------------
// StreamLanguage Grammars (Built-in + User Custom Languages)
// ---------------------------------------------------------------------------

export const jsonStreamLang = StreamLanguage.define({
  token(stream) {
    if (stream.eatSpace()) return null;
    if (stream.match("//")) {
      stream.skipToEnd();
      return "comment";
    }
    if (stream.match(/^"(?:\\.|[^"\\])*"(?=\s*:)/)) return "propertyName";
    if (stream.match(/^"(?:\\.|[^"\\])*"/)) return "string";
    if (stream.match(/^-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/)) return "number";
    if (stream.match(/^(?:true|false|null)\b/)) return "atom";
    if (stream.match(/^[{}[\],:]/)) return "punctuation";
    stream.next();
    return null;
  },
});

export const yamlTomlStreamLang = StreamLanguage.define({
  token(stream) {
    if (stream.sol()) {
      stream.eatSpace();
      if (stream.match(/^\[[^\]]+\]/)) return "typeName";
      if (stream.match(/^#.*$/)) return "comment";
      if (stream.match(/^[\w.-]+(?=\s*[:=])/)) return "propertyName";
    }
    if (stream.eatSpace()) return null;
    if (stream.match(/^#.*$/)) return "comment";
    if (stream.match(/^"(?:\\.|[^"\\])*"|^'(?:\\.|[^'\\])*'/)) return "string";
    if (stream.match(/^(?:true|false|null|yes|no|on|off)\b/i)) return "atom";
    if (stream.match(/^-?\d+(?:\.\d+)?\b/)) return "number";
    if (stream.match(/^[:=,\-[\]{}]/)) return "punctuation";
    stream.next();
    return null;
  },
});

export function makeKeywordStreamLang(
  keywords: Set<string>,
  types: Set<string>,
  lineComment: string,
) {
  return StreamLanguage.define({
    token(stream) {
      if (stream.eatSpace()) return null;
      if (lineComment && stream.match(lineComment)) {
        stream.skipToEnd();
        return "comment";
      }
      if (stream.match(/^\/\*[\s\S]*?\*\//)) return "comment";
      if (stream.match(/^"(?:\\.|[^"\\])*"|^'(?:\\.|[^'\\])*'|^`(?:\\.|[^`\\])*`/)) return "string";
      if (stream.match(/^@[A-Za-z_]\w*/)) return "meta";
      if (stream.match(/^0x[0-9a-fA-F_]+|^\d+(?:\.\d+)?/)) return "number";
      if (stream.match(/^[A-Za-z_]\w*/)) {
        const w = stream.current();
        if (keywords.has(w)) return "keyword";
        if (types.has(w)) return "typeName";
        if (stream.peek() === "(") return "function";
        return null;
      }
      if (stream.match(/^[+\-*/%=!<>&|^~?:.,;()[\]{}]/)) return "operator";
      stream.next();
      return null;
    },
  });
}

const PYTHON_KEYWORDS = [
  "and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del",
  "elif", "else", "except", "finally", "for", "from", "global", "if", "import", "in",
  "is", "lambda", "nonlocal", "not", "or", "pass", "raise", "return", "try", "while",
  "with", "yield", "True", "False", "None", "match", "case",
];
const PYTHON_TYPES = [
  "int", "str", "float", "bool", "list", "dict", "set", "tuple", "bytes", "object",
  "Any", "Optional", "Sequence", "Mapping", "Callable", "Iterable", "Union", "Path",
];

const RUST_KEYWORDS = [
  "as", "async", "await", "break", "const", "continue", "crate", "dyn", "else", "enum",
  "extern", "false", "fn", "for", "if", "impl", "in", "let", "loop", "match", "mod",
  "move", "mut", "pub", "ref", "return", "self", "Self", "static", "struct", "super",
  "trait", "true", "type", "unsafe", "use", "where", "while",
];
const RUST_TYPES = [
  "i8", "i16", "i32", "i64", "i128", "isize", "u8", "u16", "u32", "u64", "u128", "usize",
  "f32", "f64", "bool", "char", "str", "String", "Vec", "Option", "Result", "Box", "Arc", "HashMap", "Mutex",
];

const CLIKE_KEYWORDS = [
  "auto", "break", "case", "catch", "class", "const", "continue", "default", "do", "else",
  "enum", "export", "extends", "false", "finally", "for", "if", "implements", "import",
  "inline", "interface", "namespace", "new", "null", "nullptr", "override", "package",
  "private", "protected", "public", "return", "static", "struct", "switch", "template",
  "this", "throw", "true", "try", "typedef", "typename", "using", "virtual", "void", "while",
];
const CLIKE_TYPES = [
  "bool", "byte", "char", "double", "float", "int", "int32_t", "int64_t", "long", "short",
  "size_t", "string", "String", "uint32_t", "uint64_t", "unsigned", "var", "vector", "map",
];

const SHELL_KEYWORDS = [
  "if", "then", "else", "elif", "fi", "for", "in", "do", "done", "while", "until", "case",
  "esac", "function", "return", "exit", "export", "local", "set", "unset", "echo", "cd",
  "param", "foreach", "switch", "try", "catch", "finally", "throw", "Write-Host", "Get-ChildItem",
];
const SHELL_TYPES = ["true", "false", "$true", "$false", "$null"];

const pythonStreamLang = makeKeywordStreamLang(new Set(PYTHON_KEYWORDS), new Set(PYTHON_TYPES), "#");
const rustStreamLang = makeKeywordStreamLang(new Set(RUST_KEYWORDS), new Set(RUST_TYPES), "//");
const cLikeStreamLang = makeKeywordStreamLang(new Set(CLIKE_KEYWORDS), new Set(CLIKE_TYPES), "//");
const shellStreamLang = makeKeywordStreamLang(new Set(SHELL_KEYWORDS), new Set(SHELL_TYPES), "#");

export function normalizeExtension(raw: string): string {
  const clean = (raw || "").trim().toLowerCase();
  if (!clean) return "";
  return clean.startsWith(".") ? clean : `.${clean}`;
}

function buildGrammarFromBase(base: CustomLanguageBaseGrammar): Extension {
  switch (base) {
    case "go":
      return go();
    case "javascript":
      return javascript({ typescript: true, jsx: true });
    case "python":
      return pythonStreamLang;
    case "rust":
      return rustStreamLang;
    case "sql":
      return sql();
    case "html":
      return html();
    case "css":
      return css();
    case "json":
      return jsonStreamLang;
    case "yaml":
      return yamlTomlStreamLang;
    case "shell":
      return shellStreamLang;
    case "markdown":
      return markdown();
    default:
      return cLikeStreamLang;
  }
}

export interface ResolvedEditorLanguage {
  extension: Extension;
  languageKey: string;
  displayName: string;
  customLang?: CustomCodeLanguage;
}

export function resolveEditorLanguage(
  filePath: string,
  rawLang: string,
  customLanguages?: CustomCodeLanguage[],
): ResolvedEditorLanguage {
  const lowerPath = (filePath || "").toLowerCase();
  const normLang = String(rawLang || "").toLowerCase();

  // 1. User-defined custom languages match first by longest extension suffix.
  let bestCustom: CustomCodeLanguage | undefined;
  let bestExtLen = 0;
  for (const cl of customLanguages ?? []) {
    for (const rawExt of cl.extensions ?? []) {
      const ext = normalizeExtension(rawExt);
      if (ext && lowerPath.endsWith(ext) && ext.length > bestExtLen) {
        bestCustom = cl;
        bestExtLen = ext.length;
      }
    }
  }
  if (bestCustom) {
    const hasCustomVocab =
      (bestCustom.keywords?.length ?? 0) > 0 || (bestCustom.types?.length ?? 0) > 0;
    const extension = hasCustomVocab
      ? makeKeywordStreamLang(
          new Set(bestCustom.keywords.filter(Boolean)),
          new Set(bestCustom.types.filter(Boolean)),
          bestCustom.lineComment ?? "//",
        )
      : buildGrammarFromBase(bestCustom.baseGrammar || "c-like");
    return {
      extension,
      languageKey: `custom:${bestCustom.id}`,
      displayName: bestCustom.name,
      customLang: bestCustom,
    };
  }

  // 2. Built-in languages.
  if (normLang === "go" || lowerPath.endsWith(".go")) {
    return { extension: go(), languageKey: "go", displayName: "Go" };
  }
  if (normLang === "sql" || lowerPath.endsWith(".sql")) {
    return { extension: sql(), languageKey: "sql", displayName: "SQL" };
  }
  if (
    normLang === "tsx" ||
    normLang === "typescript" ||
    lowerPath.endsWith(".ts") ||
    lowerPath.endsWith(".tsx") ||
    lowerPath.endsWith(".mts")
  ) {
    return {
      extension: javascript({ typescript: true, jsx: lowerPath.endsWith(".tsx") }),
      languageKey: "typescript",
      displayName: lowerPath.endsWith(".tsx") ? "TSX" : "TypeScript",
    };
  }
  if (
    normLang === "jsx" ||
    normLang === "javascript" ||
    lowerPath.endsWith(".js") ||
    lowerPath.endsWith(".jsx") ||
    lowerPath.endsWith(".mjs")
  ) {
    return {
      extension: javascript({ jsx: lowerPath.endsWith(".jsx") }),
      languageKey: "javascript",
      displayName: lowerPath.endsWith(".jsx") ? "JSX" : "JavaScript",
    };
  }
  if (normLang === "json" || lowerPath.endsWith(".json") || lowerPath.endsWith(".jsonc")) {
    return { extension: jsonStreamLang, languageKey: "json", displayName: "JSON" };
  }
  if (normLang === "css" || lowerPath.endsWith(".css") || lowerPath.endsWith(".scss")) {
    return { extension: css(), languageKey: "css", displayName: "CSS" };
  }
  if (
    normLang === "html" ||
    lowerPath.endsWith(".html") ||
    lowerPath.endsWith(".htm") ||
    lowerPath.endsWith(".xml") ||
    lowerPath.endsWith(".svg")
  ) {
    return { extension: html(), languageKey: "html", displayName: "HTML" };
  }
  if (normLang === "python" || lowerPath.endsWith(".py") || lowerPath.endsWith(".pyw") || lowerPath.endsWith(".pyi")) {
    return { extension: pythonStreamLang, languageKey: "python", displayName: "Python" };
  }
  if (normLang === "rust" || lowerPath.endsWith(".rs")) {
    return { extension: rustStreamLang, languageKey: "rust", displayName: "Rust" };
  }
  if (
    normLang === "yaml" ||
    normLang === "toml" ||
    lowerPath.endsWith(".yaml") ||
    lowerPath.endsWith(".yml") ||
    lowerPath.endsWith(".toml") ||
    lowerPath.endsWith(".ini")
  ) {
    return { extension: yamlTomlStreamLang, languageKey: "yaml", displayName: "YAML/TOML" };
  }
  if (
    normLang === "bash" ||
    lowerPath.endsWith(".sh") ||
    lowerPath.endsWith(".bash") ||
    lowerPath.endsWith(".zsh") ||
    lowerPath.endsWith(".ps1")
  ) {
    return { extension: shellStreamLang, languageKey: "shell", displayName: "Shell" };
  }
  if (normLang === "cpp" || /\.(c|cpp|cc|cxx|h|hpp|java|cs)$/.test(lowerPath)) {
    return { extension: cLikeStreamLang, languageKey: "c-like", displayName: "C / C++ / Java" };
  }
  return { extension: markdown(), languageKey: "markdown", displayName: "Markdown" };
}

// ---------------------------------------------------------------------------
// Basic Code Completion Engine (Keywords, Types, Builtins, Dot-Members & Buffer Words)
// ---------------------------------------------------------------------------

interface LanguageCompletionPack {
  keywords: string[];
  types: string[];
  builtins: Array<{ label: string; detail?: string; apply?: string; type?: string }>;
  members?: Record<string, Array<{ label: string; detail?: string; apply?: string; type?: string }>>;
}

const BUILTIN_COMPLETIONS: Record<string, LanguageCompletionPack> = {
  python: {
    keywords: PYTHON_KEYWORDS,
    types: PYTHON_TYPES,
    builtins: [
      { label: "print", detail: "builtin", apply: "print()", type: "function" },
      { label: "len", detail: "builtin", apply: "len()", type: "function" },
      { label: "range", detail: "builtin", apply: "range()", type: "function" },
      { label: "enumerate", detail: "builtin", apply: "enumerate()", type: "function" },
      { label: "isinstance", detail: "builtin", apply: "isinstance()", type: "function" },
      { label: "open", detail: "builtin", apply: "open()", type: "function" },
      { label: "sorted", detail: "builtin", apply: "sorted()", type: "function" },
      { label: "zip", detail: "builtin", apply: "zip()", type: "function" },
      { label: "map", detail: "builtin", apply: "map()", type: "function" },
      { label: "filter", detail: "builtin", apply: "filter()", type: "function" },
      { label: "sum", detail: "builtin", apply: "sum()", type: "function" },
      { label: "min", detail: "builtin", apply: "min()", type: "function" },
      { label: "max", detail: "builtin", apply: "max()", type: "function" },
      { label: "any", detail: "builtin", apply: "any()", type: "function" },
      { label: "all", detail: "builtin", apply: "all()", type: "function" },
      { label: "super", detail: "builtin", apply: "super()", type: "function" },
      { label: "getattr", detail: "builtin", apply: "getattr()", type: "function" },
      { label: "hasattr", detail: "builtin", apply: "hasattr()", type: "function" },
      { label: "ValueError", detail: "exception", type: "class" },
      { label: "RuntimeError", detail: "exception", type: "class" },
      { label: "KeyError", detail: "exception", type: "class" },
      { label: "TypeError", detail: "exception", type: "class" },
      { label: "__name__", detail: "special", type: "variable" },
      { label: "__init__", detail: "method", apply: "def __init__(self):", type: "method" },
    ],
    members: {
      os: [
        { label: "path", detail: "module os.path", type: "namespace" },
        { label: "getcwd", detail: "() -> str", apply: "getcwd()", type: "function" },
        { label: "listdir", detail: "(path='.') -> list[str]", apply: "listdir()", type: "function" },
        { label: "environ", detail: "mapping", type: "variable" },
        { label: "getenv", detail: "(key, default=None)", apply: "getenv()", type: "function" },
        { label: "makedirs", detail: "(name, exist_ok=False)", apply: "makedirs()", type: "function" },
        { label: "remove", detail: "(path)", apply: "remove()", type: "function" },
        { label: "rename", detail: "(src, dst)", apply: "rename()", type: "function" },
        { label: "walk", detail: "(top)", apply: "walk()", type: "function" },
        { label: "system", detail: "(command)", apply: "system()", type: "function" },
        { label: "sep", detail: "str", type: "constant" },
      ],
      "os.path": [
        { label: "join", detail: "(*paths) -> str", apply: "join()", type: "function" },
        { label: "exists", detail: "(path) -> bool", apply: "exists()", type: "function" },
        { label: "isfile", detail: "(path) -> bool", apply: "isfile()", type: "function" },
        { label: "isdir", detail: "(path) -> bool", apply: "isdir()", type: "function" },
        { label: "abspath", detail: "(path) -> str", apply: "abspath()", type: "function" },
        { label: "dirname", detail: "(path) -> str", apply: "dirname()", type: "function" },
        { label: "basename", detail: "(path) -> str", apply: "basename()", type: "function" },
        { label: "splitext", detail: "(path) -> tuple", apply: "splitext()", type: "function" },
      ],
      sys: [
        { label: "argv", detail: "list[str]", type: "variable" },
        { label: "exit", detail: "(code=0)", apply: "exit()", type: "function" },
        { label: "path", detail: "list[str]", type: "variable" },
        { label: "stdin", detail: "TextIO", type: "variable" },
        { label: "stdout", detail: "TextIO", type: "variable" },
        { label: "stderr", detail: "TextIO", type: "variable" },
        { label: "version", detail: "str", type: "constant" },
        { label: "platform", detail: "str", type: "constant" },
      ],
      json: [
        { label: "loads", detail: "(s) -> Any", apply: "loads()", type: "function" },
        { label: "dumps", detail: "(obj, indent=2) -> str", apply: "dumps()", type: "function" },
        { label: "load", detail: "(fp) -> Any", apply: "load()", type: "function" },
        { label: "dump", detail: "(obj, fp)", apply: "dump()", type: "function" },
      ],
      re: [
        { label: "compile", detail: "(pattern)", apply: "compile()", type: "function" },
        { label: "search", detail: "(pattern, string)", apply: "search()", type: "function" },
        { label: "match", detail: "(pattern, string)", apply: "match()", type: "function" },
        { label: "findall", detail: "(pattern, string)", apply: "findall()", type: "function" },
        { label: "sub", detail: "(pattern, repl, string)", apply: "sub()", type: "function" },
      ],
      math: [
        { label: "sqrt", detail: "(x)", apply: "sqrt()", type: "function" },
        { label: "floor", detail: "(x)", apply: "floor()", type: "function" },
        { label: "ceil", detail: "(x)", apply: "ceil()", type: "function" },
        { label: "sin", detail: "(x)", apply: "sin()", type: "function" },
        { label: "cos", detail: "(x)", apply: "cos()", type: "function" },
        { label: "pi", detail: "3.14159...", type: "constant" },
      ],
    },
  },
  go: {
    keywords: [
      "break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough",
      "for", "func", "go", "goto", "if", "import", "interface", "map", "package", "range",
      "return", "select", "struct", "switch", "type", "var", "true", "false", "nil", "iota",
    ],
    types: [
      "any", "bool", "byte", "comparable", "error", "float32", "float64", "int", "int8",
      "int16", "int32", "int64", "rune", "string", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
    ],
    builtins: [
      { label: "append", detail: "builtin", apply: "append()", type: "function" },
      { label: "make", detail: "builtin", apply: "make()", type: "function" },
      { label: "len", detail: "builtin", apply: "len()", type: "function" },
      { label: "cap", detail: "builtin", apply: "cap()", type: "function" },
      { label: "copy", detail: "builtin", apply: "copy()", type: "function" },
      { label: "delete", detail: "builtin", apply: "delete()", type: "function" },
      { label: "close", detail: "builtin", apply: "close()", type: "function" },
      { label: "clear", detail: "builtin", apply: "clear()", type: "function" },
      { label: "min", detail: "builtin", apply: "min()", type: "function" },
      { label: "max", detail: "builtin", apply: "max()", type: "function" },
      { label: "panic", detail: "builtin", apply: "panic()", type: "function" },
      { label: "recover", detail: "builtin", apply: "recover()", type: "function" },
      { label: "if err != nil", detail: "snippet", apply: "if err != nil {\n\treturn err\n}", type: "text" },
    ],
    members: {
      fmt: [
        { label: "Println", detail: "(a ...any)", apply: "Println()", type: "function" },
        { label: "Printf", detail: "(format string, a ...any)", apply: "Printf()", type: "function" },
        { label: "Sprintf", detail: "(format string, a ...any) string", apply: "Sprintf()", type: "function" },
        { label: "Errorf", detail: "(format string, a ...any) error", apply: "Errorf()", type: "function" },
      ],
      strings: [
        { label: "TrimSpace", detail: "(s string) string", apply: "TrimSpace()", type: "function" },
        { label: "HasPrefix", detail: "(s, prefix string) bool", apply: "HasPrefix()", type: "function" },
        { label: "HasSuffix", detail: "(s, suffix string) bool", apply: "HasSuffix()", type: "function" },
        { label: "Contains", detail: "(s, substr string) bool", apply: "Contains()", type: "function" },
        { label: "Split", detail: "(s, sep string) []string", apply: "Split()", type: "function" },
        { label: "Join", detail: "(elems []string, sep string) string", apply: "Join()", type: "function" },
        { label: "ToLower", detail: "(s string) string", apply: "ToLower()", type: "function" },
        { label: "Builder", detail: "type strings.Builder", type: "class" },
      ],
      os: [
        { label: "ReadFile", detail: "(name string) ([]byte, error)", apply: "ReadFile()", type: "function" },
        { label: "WriteFile", detail: "(name string, data []byte, perm)", apply: "WriteFile()", type: "function" },
        { label: "MkdirAll", detail: "(path string, perm)", apply: "MkdirAll()", type: "function" },
        { label: "Stat", detail: "(name string) (FileInfo, error)", apply: "Stat()", type: "function" },
        { label: "Getenv", detail: "(key string) string", apply: "Getenv()", type: "function" },
      ],
      json: [
        { label: "Marshal", detail: "(v any) ([]byte, error)", apply: "Marshal()", type: "function" },
        { label: "MarshalIndent", detail: "(v any, prefix, indent string)", apply: "MarshalIndent()", type: "function" },
        { label: "Unmarshal", detail: "(data []byte, v any) error", apply: "Unmarshal()", type: "function" },
      ],
      context: [
        { label: "Context", detail: "interface", type: "interface" },
        { label: "Background", detail: "() Context", apply: "Background()", type: "function" },
        { label: "WithTimeout", detail: "(parent, timeout)", apply: "WithTimeout()", type: "function" },
        { label: "WithCancel", detail: "(parent)", apply: "WithCancel()", type: "function" },
      ],
    },
  },
  typescript: {
    keywords: [
      "async", "await", "break", "case", "catch", "class", "const", "continue", "default",
      "delete", "do", "else", "enum", "export", "extends", "false", "finally", "for", "from",
      "function", "if", "implements", "import", "in", "instanceof", "interface", "keyof",
      "let", "new", "null", "of", "private", "protected", "public", "readonly", "return",
      "static", "super", "switch", "this", "throw", "true", "try", "type", "typeof",
      "undefined", "void", "while", "yield", "as", "satisfies",
    ],
    types: [
      "string", "number", "boolean", "unknown", "never", "any", "void", "Record", "Partial",
      "Required", "Pick", "Omit", "Readonly", "Promise", "Array", "Map", "Set", "ReactNode",
    ],
    builtins: [
      { label: "useState", detail: "React hook", apply: "useState()", type: "function" },
      { label: "useEffect", detail: "React hook", apply: "useEffect(() => {\n  \n}, [])", type: "function" },
      { label: "useMemo", detail: "React hook", apply: "useMemo(() => , [])", type: "function" },
      { label: "useRef", detail: "React hook", apply: "useRef(null)", type: "function" },
      { label: "useCallback", detail: "React hook", apply: "useCallback(() => {}, [])", type: "function" },
      { label: "console", detail: "global", type: "namespace" },
      { label: "JSON", detail: "global", type: "namespace" },
      { label: "Object", detail: "global", type: "namespace" },
      { label: "Math", detail: "global", type: "namespace" },
      { label: "fetch", detail: "Web API", apply: "fetch()", type: "function" },
      { label: "setTimeout", detail: "timer", apply: "setTimeout()", type: "function" },
      { label: "requestAnimationFrame", detail: "browser", apply: "requestAnimationFrame()", type: "function" },
    ],
    members: {
      console: [
        { label: "log", detail: "(...data)", apply: "log()", type: "function" },
        { label: "warn", detail: "(...data)", apply: "warn()", type: "function" },
        { label: "error", detail: "(...data)", apply: "error()", type: "function" },
        { label: "table", detail: "(data)", apply: "table()", type: "function" },
      ],
      JSON: [
        { label: "parse", detail: "(text: string)", apply: "parse()", type: "function" },
        { label: "stringify", detail: "(value, replacer?, space?)", apply: "stringify()", type: "function" },
      ],
      Object: [
        { label: "keys", detail: "(o) -> string[]", apply: "keys()", type: "function" },
        { label: "values", detail: "(o) -> any[]", apply: "values()", type: "function" },
        { label: "entries", detail: "(o) -> [string, any][]", apply: "entries()", type: "function" },
        { label: "assign", detail: "(target, ...sources)", apply: "assign()", type: "function" },
      ],
      Math: [
        { label: "max", detail: "(...values)", apply: "max()", type: "function" },
        { label: "min", detail: "(...values)", apply: "min()", type: "function" },
        { label: "round", detail: "(x)", apply: "round()", type: "function" },
        { label: "floor", detail: "(x)", apply: "floor()", type: "function" },
        { label: "ceil", detail: "(x)", apply: "ceil()", type: "function" },
      ],
      Promise: [
        { label: "all", detail: "(values)", apply: "all([])", type: "function" },
        { label: "allSettled", detail: "(values)", apply: "allSettled([])", type: "function" },
        { label: "resolve", detail: "(value)", apply: "resolve()", type: "function" },
        { label: "reject", detail: "(reason)", apply: "reject()", type: "function" },
      ],
    },
  },
  javascript: {
    keywords: [
      "async", "await", "break", "case", "catch", "class", "const", "continue", "default",
      "delete", "do", "else", "export", "extends", "false", "finally", "for", "from",
      "function", "if", "import", "in", "instanceof", "let", "new", "null", "of", "return",
      "static", "super", "switch", "this", "throw", "true", "try", "typeof", "undefined",
      "var", "void", "while", "yield",
    ],
    types: ["Array", "Object", "Promise", "Map", "Set", "Date", "RegExp", "Error"],
    builtins: [
      { label: "console", detail: "global", type: "namespace" },
      { label: "JSON", detail: "global", type: "namespace" },
      { label: "Math", detail: "global", type: "namespace" },
      { label: "fetch", detail: "Web API", apply: "fetch()", type: "function" },
      { label: "setTimeout", detail: "timer", apply: "setTimeout()", type: "function" },
    ],
  },
  rust: {
    keywords: RUST_KEYWORDS,
    types: RUST_TYPES,
    builtins: [
      { label: "println!", detail: "macro", apply: 'println!("{}")', type: "function" },
      { label: "format!", detail: "macro", apply: 'format!("{}")', type: "function" },
      { label: "vec!", detail: "macro", apply: "vec![]", type: "function" },
      { label: "Some", detail: "Option", apply: "Some()", type: "function" },
      { label: "None", detail: "Option", type: "constant" },
      { label: "Ok", detail: "Result", apply: "Ok()", type: "function" },
      { label: "Err", detail: "Result", apply: "Err()", type: "function" },
      { label: "assert_eq!", detail: "macro", apply: "assert_eq!()", type: "function" },
    ],
  },
  sql: {
    keywords: [
      "SELECT", "FROM", "WHERE", "JOIN", "LEFT JOIN", "INNER JOIN", "ON", "GROUP BY",
      "ORDER BY", "HAVING", "LIMIT", "OFFSET", "INSERT INTO", "VALUES", "UPDATE", "SET",
      "DELETE FROM", "CREATE TABLE", "ALTER TABLE", "DROP TABLE", "INDEX", "PRIMARY KEY",
      "FOREIGN KEY", "NOT NULL", "UNIQUE", "DEFAULT", "DISTINCT", "AS", "AND", "OR", "IN", "IS NULL",
    ],
    types: ["INTEGER", "TEXT", "REAL", "BLOB", "BOOLEAN", "VARCHAR", "TIMESTAMP", "JSONB"],
    builtins: [
      { label: "COUNT(*)", detail: "aggregate", type: "function" },
      { label: "COALESCE", detail: "function", apply: "COALESCE()", type: "function" },
      { label: "SUM", detail: "aggregate", apply: "SUM()", type: "function" },
      { label: "AVG", detail: "aggregate", apply: "AVG()", type: "function" },
    ],
  },
  "c-like": {
    keywords: CLIKE_KEYWORDS,
    types: CLIKE_TYPES,
    builtins: [
      { label: "printf", detail: "stdio", apply: "printf()", type: "function" },
      { label: "sizeof", detail: "operator", apply: "sizeof()", type: "keyword" },
      { label: "std::cout", detail: "iostream", type: "variable" },
      { label: "std::string", detail: "string", type: "type" },
      { label: "std::vector", detail: "vector", type: "type" },
    ],
  },
  shell: {
    keywords: SHELL_KEYWORDS,
    types: SHELL_TYPES,
    builtins: [
      { label: "Write-Output", detail: "PowerShell", type: "function" },
      { label: "Get-Content", detail: "PowerShell", type: "function" },
      { label: "Test-Path", detail: "PowerShell", type: "function" },
      { label: "Select-String", detail: "PowerShell", type: "function" },
    ],
  },
  css: {
    keywords: ["@media", "@keyframes", "@layer", "@import", "!important", "var()", "calc()"],
    types: ["flex", "grid", "block", "inline-flex", "relative", "absolute", "fixed", "sticky", "none"],
    builtins: [
      { label: "display", detail: "property", apply: "display: ", type: "property" },
      { label: "background", detail: "property", apply: "background: ", type: "property" },
      { label: "border-radius", detail: "property", apply: "border-radius: ", type: "property" },
      { label: "justify-content", detail: "property", apply: "justify-content: ", type: "property" },
      { label: "align-items", detail: "property", apply: "align-items: ", type: "property" },
      { label: "transition", detail: "property", apply: "transition: ", type: "property" },
    ],
  },
  html: {
    keywords: ["<!DOCTYPE html>", "class", "style", "id", "href", "src", "type", "value", "aria-label"],
    types: ["div", "span", "section", "header", "footer", "main", "button", "input", "form", "script", "link"],
    builtins: [
      { label: "<div class=\"\"></div>", detail: "element", type: "text" },
      { label: "<button type=\"button\"></button>", detail: "element", type: "text" },
    ],
  },
  json: {
    keywords: ["true", "false", "null"],
    types: [],
    builtins: [],
  },
  yaml: {
    keywords: ["true", "false", "null", "yes", "no"],
    types: [],
    builtins: [],
  },
  markdown: {
    keywords: [],
    types: [],
    builtins: [
      { label: "```", detail: "code fence", apply: "```\n\n```", type: "text" },
      { label: "- [ ] ", detail: "task item", type: "text" },
    ],
  },
};

function collectBufferIdentifiers(docText: string, excludeWord: string): string[] {
  const seen = new Set<string>();
  const re = /\b[A-Za-z_][A-Za-z0-9_]{1,48}\b/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(docText)) !== null) {
    const w = m[0];
    if (w !== excludeWord && !seen.has(w)) {
      seen.add(w);
      if (seen.size >= 360) break;
    }
  }
  return Array.from(seen);
}

export function buildCompletionSource(opts: {
  languageKey: string;
  customLang?: CustomCodeLanguage;
  includeBufferWords: boolean;
}): CompletionSource {
  const { languageKey, customLang, includeBufferWords } = opts;

  const packKey =
    languageKey === "javascript"
      ? "typescript"
      : languageKey.startsWith("custom:")
        ? customLang?.baseGrammar || "c-like"
        : languageKey;
  const pack = BUILTIN_COMPLETIONS[packKey] ?? BUILTIN_COMPLETIONS["c-like"]!;

  const staticOptions: Completion[] = [];
  const seenStatic = new Set<string>();
  const pushOption = (c: Completion) => {
    if (!c.label || seenStatic.has(c.label)) return;
    seenStatic.add(c.label);
    staticOptions.push(c);
  };

  if (customLang) {
    for (const kw of customLang.keywords ?? []) {
      pushOption({ label: kw, type: "keyword", detail: customLang.name, boost: 4 });
    }
    for (const tp of customLang.types ?? []) {
      pushOption({ label: tp, type: "type", detail: customLang.name, boost: 3 });
    }
    for (const sn of customLang.snippets ?? []) {
      pushOption({ label: sn, type: "function", detail: `${customLang.name} snippet`, boost: 5 });
    }
  } else {
    for (const b of pack.builtins) {
      pushOption({
        label: b.label,
        detail: b.detail,
        apply: b.apply,
        type: b.type || "function",
        boost: 4,
      });
    }
    for (const kw of pack.keywords) {
      pushOption({ label: kw, type: "keyword", boost: 2 });
    }
    for (const tp of pack.types) {
      pushOption({ label: tp, type: "type", boost: 2 });
    }
  }

  return (context: CompletionContext): CompletionResult | null => {
    // 1. Check dotted member access (e.g. "os.", "os.pa", "fmt.Pr", "console.l")
    const memberMatch = context.matchBefore(/[A-Za-z_][\w.]*\.\w*/);
    if (memberMatch && pack.members) {
      const dotIdx = memberMatch.text.lastIndexOf(".");
      const obj = memberMatch.text.slice(0, dotIdx);
      const memberItems = Object.hasOwn(pack.members, obj) ? pack.members[obj] : undefined;
      if (Array.isArray(memberItems) && memberItems.length > 0) {
        return {
          from: memberMatch.from + dotIdx + 1,
          options: memberItems.map((item) => ({
            label: item.label,
            detail: item.detail,
            apply: item.apply,
            type: item.type || "property",
            boost: 10,
          })),
          validFor: /^\w*$/,
        };
      }
    }

    // 2. Standard identifier / keyword / buffer-symbol completion
    const word = context.matchBefore(/[A-Za-z_@][\w$-]*/);
    if (!word) {
      if (!context.explicit) return null;
      return {
        from: context.pos,
        options: staticOptions,
      };
    }
    if (!context.explicit && word.from === word.to) return null;

    const options: Completion[] = [...staticOptions];
    if (includeBufferWords) {
      const words = collectBufferIdentifiers(context.state.doc.toString(), word.text);
      for (const w of words) {
        if (!seenStatic.has(w)) {
          options.push({ label: w, type: "text", detail: "file", boost: 1 });
        }
      }
    }

    if (options.length === 0) return null;
    return {
      from: word.from,
      options,
      validFor: /^[\w$-]*$/,
    };
  };
}

// ---------------------------------------------------------------------------
// Curated Multi-Select Extensions & One-Click Community Language Presets
// ---------------------------------------------------------------------------

export const BASE_GRAMMAR_OPTIONS: Array<{
  value: CustomLanguageBaseGrammar;
  label: string;
}> = [
  { value: "c-like", label: "C-Like (//, { })" },
  { value: "python", label: "Python-Style (#)" },
  { value: "shell", label: "Shell / Script (#)" },
  { value: "javascript", label: "JS / TS" },
  { value: "go", label: "Go" },
  { value: "rust", label: "Rust" },
  { value: "sql", label: "SQL" },
  { value: "html", label: "HTML / XML" },
  { value: "css", label: "CSS / Style" },
  { value: "json", label: "JSON" },
  { value: "yaml", label: "YAML / TOML / INI" },
  { value: "markdown", label: "Markdown" },
];

export const COMMON_EXTENSION_OPTIONS: string[] = [
  ".lua", ".luau", ".zig", ".proto", ".glsl", ".vert", ".frag", ".wgsl", ".hlsl",
  ".rb", ".kt", ".kts", ".swift", ".php", ".dart", ".ex", ".exs",
  ".vue", ".svelte", ".astro", ".graphql", ".gql", ".tf", ".hcl",
  ".nix", ".cmake", ".mk", ".dockerfile", ".env", ".conf", ".cfg",
  ".xml", ".r", ".jl", ".scala", ".groovy", ".sol", ".v", ".sv", ".bat", ".cmd",
];

export const COMMUNITY_LANGUAGE_PRESETS: Array<Omit<CustomCodeLanguage, "id">> = [
  {
    name: "Lua",
    extensions: [".lua", ".luau"],
    baseGrammar: "c-like",
    lineComment: "--",
    keywords: ["local", "function", "end", "if", "then", "else", "elseif", "for", "while", "do", "repeat", "until", "return", "break", "and", "or", "not", "in", "nil", "true", "false"],
    types: ["table", "string", "number", "boolean", "thread", "userdata"],
    snippets: ["print()", "require()", "pairs()", "ipairs()", "table.insert()", "string.format()"],
  },
  {
    name: "Zig",
    extensions: [".zig", ".zon"],
    baseGrammar: "rust",
    lineComment: "//",
    keywords: ["const", "var", "fn", "pub", "return", "if", "else", "switch", "while", "for", "defer", "errdefer", "try", "catch", "struct", "enum", "union", "error", "comptime", "inline", "test", "true", "false", "null", "undefined"],
    types: ["u8", "u16", "u32", "u64", "usize", "i32", "i64", "f32", "f64", "bool", "void", "anyerror"],
    snippets: ["@import(\"std\")", "std.debug.print()", "std.ArrayList()", "std.mem.Allocator"],
  },
  {
    name: "GLSL / WGSL Shader",
    extensions: [".glsl", ".vert", ".frag", ".wgsl", ".hlsl"],
    baseGrammar: "c-like",
    lineComment: "//",
    keywords: ["uniform", "in", "out", "inout", "layout", "location", "binding", "const", "struct", "fn", "var", "let", "return", "if", "else", "for", "discard", "true", "false"],
    types: ["void", "bool", "int", "uint", "float", "vec2", "vec3", "vec4", "mat3", "mat4", "sampler2D", "f32", "u32"],
    snippets: ["vec4()", "vec3()", "mix()", "smoothstep()", "clamp()", "normalize()", "dot()", "texture()"],
  },
  {
    name: "Protobuf",
    extensions: [".proto"],
    baseGrammar: "c-like",
    lineComment: "//",
    keywords: ["syntax", "package", "import", "option", "message", "enum", "service", "rpc", "returns", "repeated", "optional", "oneof", "map", "reserved", "stream"],
    types: ["string", "bytes", "bool", "int32", "int64", "uint32", "uint64", "sint32", "float", "double"],
    snippets: ['syntax = "proto3";', "message ", "service ", "rpc "],
  },
  {
    name: "Ruby",
    extensions: [".rb", ".rake", ".gemspec"],
    baseGrammar: "python",
    lineComment: "#",
    keywords: ["def", "end", "class", "module", "if", "elsif", "else", "unless", "case", "when", "while", "until", "for", "do", "begin", "rescue", "ensure", "return", "yield", "require", "include", "true", "false", "nil", "self"],
    types: ["String", "Integer", "Float", "Array", "Hash", "Symbol", "Time", "File"],
    snippets: ["puts ", "attr_accessor ", "require_relative ", "each do |item|"],
  },
  {
    name: "Kotlin",
    extensions: [".kt", ".kts"],
    baseGrammar: "c-like",
    lineComment: "//",
    keywords: ["package", "import", "fun", "val", "var", "class", "data", "sealed", "object", "interface", "enum", "if", "else", "when", "for", "while", "return", "suspend", "override", "private", "public", "internal", "companion", "null", "true", "false"],
    types: ["String", "Int", "Long", "Double", "Boolean", "Unit", "Any", "List", "Map", "MutableList"],
    snippets: ["println()", "listOf()", "mapOf()", "fun main()"],
  },
  {
    name: "Swift",
    extensions: [".swift"],
    baseGrammar: "c-like",
    lineComment: "//",
    keywords: ["import", "func", "let", "var", "struct", "class", "enum", "protocol", "extension", "if", "else", "guard", "switch", "case", "for", "in", "while", "return", "async", "await", "throws", "try", "catch", "self", "nil", "true", "false"],
    types: ["String", "Int", "Double", "Bool", "Void", "Array", "Dictionary", "Optional", "Result"],
    snippets: ["print()", "guard let ", "if let "],
  },
  {
    name: "Vue / Svelte",
    extensions: [".vue", ".svelte", ".astro"],
    baseGrammar: "html",
    lineComment: "//",
    keywords: ["script", "template", "style", "setup", "lang", "scoped", "export", "import", "const", "let", "return", "async", "await"],
    types: ["ref", "reactive", "computed", "watch", "onMounted"],
    snippets: ["<script setup lang=\"ts\">", "<template>", "<style scoped>", "defineProps<>()", "defineEmits<>()"],
  },
  {
    name: "GraphQL",
    extensions: [".graphql", ".gql"],
    baseGrammar: "c-like",
    lineComment: "#",
    keywords: ["type", "input", "interface", "union", "enum", "scalar", "query", "mutation", "subscription", "fragment", "on", "schema", "extend", "implements"],
    types: ["ID", "String", "Int", "Float", "Boolean"],
    snippets: ["query ", "mutation ", "type Query {"],
  },
  {
    name: "Terraform / HCL",
    extensions: [".tf", ".tfvars", ".hcl"],
    baseGrammar: "yaml",
    lineComment: "#",
    keywords: ["resource", "data", "variable", "output", "locals", "module", "provider", "terraform", "for_each", "count", "depends_on", "true", "false", "null"],
    types: ["string", "number", "bool", "list", "map", "object", "set"],
    snippets: ['resource "" "" {', 'variable "" {', 'output "" {'],
  },
];
