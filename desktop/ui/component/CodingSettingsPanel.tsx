import { useMemo, useState } from "react";
import { Check, Code2, Pencil, Plus, Sparkles, Trash2, X } from "lucide-react";
import type {
  CodeHighlightStyleId,
  CodingPrefs,
  CustomCodeLanguage,
  CustomLanguageBaseGrammar,
  LanguageCode,
} from "../bridge/types";
import { MultiSelectField, SelectField } from "./SelectField";
import {
  BASE_GRAMMAR_OPTIONS,
  COMMON_EXTENSION_OPTIONS,
  COMMUNITY_HIGHLIGHT_STYLES,
  COMMUNITY_LANGUAGE_PRESETS,
  getHighlightPalette,
  normalizeExtension,
} from "./codingEngine";

interface CodingSettingsPanelProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  coding: CodingPrefs;
  onChangeCoding: (patch: Partial<CodingPrefs>) => void;
  onNotify: (msg: string, tone?: "ok" | "error") => void;
}

interface CustomLangDraft {
  id?: string;
  name: string;
  extensions: string[];
  baseGrammar: CustomLanguageBaseGrammar;
  lineComment: string;
  keywordsText: string;
  typesText: string;
  snippetsText: string;
}

const BUILTIN_LANGUAGE_BADGES = [
  "Go (.go)",
  "TypeScript / JS (.ts .tsx .js .jsx)",
  "Python (.py)",
  "Rust (.rs)",
  "C / C++ / Java / C#",
  "SQL (.sql)",
  "HTML / CSS",
  "JSON / YAML / TOML",
  "Shell / PowerShell",
  "Markdown (.md)",
];

function parseTokenList(raw: string): string[] {
  return Array.from(
    new Set(
      raw
        .split(/[\s,;\n]+/)
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  );
}

function parseSnippetList(raw: string): string[] {
  return Array.from(
    new Set(
      raw
        .split(/[,\n]+/)
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  );
}

function TogglePill({
  checked,
  onChange,
  ariaLabel,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  ariaLabel: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      onClick={() => onChange(!checked)}
      className="relative inline-flex h-[22px] w-[40px] shrink-0 cursor-pointer items-center rounded-full transition-colors"
      style={{
        background: checked ? "var(--accent)" : "var(--border-strong)",
      }}
    >
      <span
        className="inline-block h-[16px] w-[16px] rounded-full bg-white shadow transition-transform"
        style={{ transform: checked ? "translateX(20px)" : "translateX(3px)" }}
      />
    </button>
  );
}

export function CodingSettingsPanel({
  lang,
  resolvedTheme,
  coding,
  onChangeCoding,
  onNotify,
}: CodingSettingsPanelProps) {
  const zh = lang === "zh-CN";
  const [draft, setDraft] = useState<CustomLangDraft | null>(null);
  const [customExtInput, setCustomExtInput] = useState("");

  const activePalette = useMemo(
    () => getHighlightPalette(coding.highlightStyle, resolvedTheme),
    [coding.highlightStyle, resolvedTheme],
  );

  const openNewDraft = () => {
    setDraft({
      name: "",
      extensions: [".lua"],
      baseGrammar: "c-like",
      lineComment: "//",
      keywordsText: "",
      typesText: "",
      snippetsText: "",
    });
    setCustomExtInput("");
  };

  const openEditDraft = (item: CustomCodeLanguage) => {
    setDraft({
      id: item.id,
      name: item.name,
      extensions: [...item.extensions],
      baseGrammar: item.baseGrammar || "c-like",
      lineComment: item.lineComment ?? "//",
      keywordsText: (item.keywords ?? []).join(", "),
      typesText: (item.types ?? []).join(", "),
      snippetsText: (item.snippets ?? []).join(", "),
    });
    setCustomExtInput("");
  };

  const addCustomExtToDraft = () => {
    if (!draft) return;
    const parts = customExtInput
      .split(/[\s,;]+/)
      .map(normalizeExtension)
      .filter((s) => s.length >= 2);
    if (parts.length === 0) return;
    const next = Array.from(new Set([...draft.extensions, ...parts]));
    setDraft({ ...draft, extensions: next });
    setCustomExtInput("");
  };

  const handleSaveDraft = () => {
    if (!draft) return;
    const name = draft.name.trim();
    const extensions = Array.from(
      new Set(draft.extensions.map(normalizeExtension).filter((s) => s.length >= 2)),
    );
    if (!name) {
      onNotify(zh ? "请填写代码语言名称" : "Please enter a language name", "error");
      return;
    }
    if (extensions.length === 0) {
      onNotify(
        zh ? "请至少选择一个文件后缀（例如 .lua）" : "Please select at least one file extension",
        "error",
      );
      return;
    }
    const record: CustomCodeLanguage = {
      id: draft.id || `lang-${Date.now().toString(36)}`,
      name,
      extensions,
      baseGrammar: draft.baseGrammar,
      lineComment: draft.lineComment.trim(),
      keywords: parseTokenList(draft.keywordsText),
      types: parseTokenList(draft.typesText),
      snippets: parseSnippetList(draft.snippetsText),
    };
    const existing = coding.customLanguages ?? [];
    const next = draft.id
      ? existing.map((x) => (x.id === draft.id ? record : x))
      : [...existing, record];
    onChangeCoding({ customLanguages: next });
    setDraft(null);
    onNotify(
      zh
        ? `已保存自定义语言「${record.name}」(${record.extensions.join(" ")})`
        : `Saved custom language "${record.name}" (${record.extensions.join(" ")})`,
    );
  };

  const handleAddPreset = (preset: Omit<CustomCodeLanguage, "id">) => {
    const existing = coding.customLanguages ?? [];
    if (existing.some((c) => c.name.toLowerCase() === preset.name.toLowerCase())) {
      onNotify(
        zh ? `已存在语言「${preset.name}」` : `Language "${preset.name}" is already configured`,
      );
      return;
    }
    const created: CustomCodeLanguage = {
      ...preset,
      id: `lang-${preset.name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}-${Date.now().toString(36).slice(-4)}`,
    };
    onChangeCoding({ customLanguages: [...existing, created] });
    onNotify(
      zh
        ? `已添加「${created.name}」高亮与补全规则`
        : `Added "${created.name}" highlighting & completion`,
    );
  };

  const handleDeleteCustom = (id: string, name: string) => {
    const next = (coding.customLanguages ?? []).filter((c) => c.id !== id);
    onChangeCoding({ customLanguages: next });
    if (draft?.id === id) setDraft(null);
    onNotify(zh ? `已移除语言「${name}」` : `Removed "${name}"`);
  };

  const extDropdownOptions = useMemo(() => {
    const merged = Array.from(
      new Set([...COMMON_EXTENSION_OPTIONS, ...(draft?.extensions ?? [])]),
    );
    return merged.map((ext) => ({ value: ext, label: ext }));
  }, [draft?.extensions]);

  return (
    <div className="space-y-5" data-coding-settings-page="true">
      {/* 1. Autocomplete & Editor Behavior */}
      <div>
        <div
          className="mb-2 text-[11px] font-semibold tracking-[0.06em] uppercase"
          style={{ color: "var(--text-faint)" }}
        >
          {zh ? "代码补全与编辑器行为" : "Code Completion & Editor Behavior"}
        </div>

        <div
          className="divide-y rounded-[10px] border px-4"
          style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
        >
          <div className="flex items-center justify-between gap-4 py-3">
            <div className="min-w-0">
              <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
                {zh ? "启用基础代码补全" : "Enable Code Completion"}
              </div>
              <div className="mt-0.5 truncate text-[11.5px]" style={{ color: "var(--text-faint)" }}>
                {zh
                  ? "支持语言关键字、常用标准库成员（如 os. / fmt.）与当前文件符号补全，Ctrl+Space 随时唤起。"
                  : "Keywords, stdlib dot-members (os., fmt., console.) & buffer symbols; Ctrl+Space triggers anytime."}
              </div>
            </div>
            <TogglePill
              checked={coding.autocompleteEnabled}
              onChange={(autocompleteEnabled) => onChangeCoding({ autocompleteEnabled })}
              ariaLabel="Enable Code Completion"
            />
          </div>

          <div className="flex items-center justify-between gap-4 py-3">
            <div className="min-w-0">
              <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
                {zh ? "键入时自动弹出补全" : "Auto-Trigger While Typing"}
              </div>
              <div className="mt-0.5 truncate text-[11.5px]" style={{ color: "var(--text-faint)" }}>
                {zh
                  ? "关闭后仅在按 Ctrl+Space 时手动触发补全菜单。"
                  : "When off, completion opens only on Ctrl+Space."}
              </div>
            </div>
            <TogglePill
              checked={coding.autocompleteOnTyping}
              onChange={(autocompleteOnTyping) => onChangeCoding({ autocompleteOnTyping })}
              ariaLabel="Auto-Trigger While Typing"
            />
          </div>

          <div className="flex items-center justify-between gap-4 py-3">
            <div className="min-w-0">
              <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
                {zh ? "当前文件标识符补全" : "Current-File Symbol Completion"}
              </div>
              <div className="mt-0.5 truncate text-[11.5px]" style={{ color: "var(--text-faint)" }}>
                {zh
                  ? "自动收录当前打开源码中的变量、函数与类型名作为补全候选。"
                  : "Collects local variable, function, and type identifiers from the open buffer."}
              </div>
            </div>
            <TogglePill
              checked={coding.autocompleteBufferWords}
              onChange={(autocompleteBufferWords) => onChangeCoding({ autocompleteBufferWords })}
              ariaLabel="Current-File Symbol Completion"
            />
          </div>

          <div className="flex items-center justify-between gap-4 py-3">
            <div className="min-w-0">
              <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
                {zh ? "自动补全括号与引号" : "Auto-Close Brackets & Quotes"}
              </div>
              <div className="mt-0.5 truncate text-[11.5px]" style={{ color: "var(--text-faint)" }}>
                {zh
                  ? "输入 ( [ { ' \" ` 时自动配对闭合符号。"
                  : "Automatically pairs (), [], {}, '', \"\", and ``."}
              </div>
            </div>
            <TogglePill
              checked={coding.autocompleteAutoBrackets}
              onChange={(autocompleteAutoBrackets) => onChangeCoding({ autocompleteAutoBrackets })}
              ariaLabel="Auto-Close Brackets & Quotes"
            />
          </div>

          <div className="flex items-center justify-between gap-4 py-3">
            <div className="min-w-0">
              <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
                {zh ? "制表符缩进宽度 (Tab Size)" : "Tab Indent Size"}
              </div>
              <div className="mt-0.5 truncate text-[11.5px]" style={{ color: "var(--text-faint)" }}>
                {zh ? "控制 PRO 编辑器中的缩进宽度。" : "Controls indentation width inside the PRO editor."}
              </div>
            </div>
            <div
              className="inline-flex rounded-[7px] border p-0.5 select-none"
              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
            >
              {[2, 4].map((sz) => {
                const active = (coding.tabSize === 4 ? 4 : 2) === sz;
                return (
                  <button
                    key={sz}
                    type="button"
                    onClick={() => onChangeCoding({ tabSize: sz })}
                    className="cursor-pointer rounded-[5px] px-3 py-1 text-[12px] font-medium transition-colors"
                    style={{
                      background: active ? "var(--bg-card)" : "transparent",
                      color: active ? "var(--accent-ink)" : "var(--text-secondary)",
                      boxShadow: active ? "var(--shadow-card)" : "none",
                    }}
                  >
                    {sz} {zh ? "空格" : "Spaces"}
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      </div>

      {/* 2. Community Highlight Styles */}
      <div>
        <div className="mb-2 flex items-center justify-between">
          <div
            className="text-[11px] font-semibold tracking-[0.06em] uppercase"
            style={{ color: "var(--text-faint)" }}
          >
            {zh ? "社区语法高亮风格 (Highlight Style)" : "Community Syntax Highlight Style"}
          </div>
          <span className="text-[11px]" style={{ color: "var(--text-faint)" }}>
            {zh ? "自动适配当前浅色 / 深色界面" : "Adapts cleanly to Light / Dark theme"}
          </span>
        </div>

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
          {COMMUNITY_HIGHLIGHT_STYLES.map((st) => {
            const active = (coding.highlightStyle || "witty-auto") === st.id;
            const pal = resolvedTheme === "dark" ? st.darkPalette : st.lightPalette;
            return (
              <button
                key={st.id}
                type="button"
                data-highlight-style-card={st.id}
                onClick={() => onChangeCoding({ highlightStyle: st.id as CodeHighlightStyleId })}
                className="calm-ctl flex cursor-pointer flex-col items-start rounded-[9px] border p-2.5 text-left"
                style={{
                  background: active ? "var(--accent-tint)" : "var(--bg-card)",
                  borderColor: active ? "var(--border-active)" : "var(--border)",
                }}
              >
                <div className="flex w-full items-center justify-between gap-1.5">
                  <span
                    className="truncate text-[12.5px] font-semibold"
                    style={{ color: active ? "var(--accent-ink)" : "var(--text-primary)" }}
                  >
                    {st.name}
                  </span>
                  {active && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                </div>
                <div className="mt-1 flex items-center gap-1.5">
                  {[pal.kw, pal.fn, pal.type, pal.str, pal.num].map((hex, i) => (
                    <span
                      key={i}
                      className="h-2.5 w-2.5 rounded-full border"
                      style={{
                        background: hex,
                        borderColor: "rgba(128,128,128,0.22)",
                      }}
                    />
                  ))}
                </div>
                <div
                  className="mt-1.5 line-clamp-1 text-[10.5px]"
                  style={{ color: "var(--text-faint)" }}
                >
                  {zh ? st.zhDesc : st.enDesc}
                </div>
              </button>
            );
          })}
        </div>

        {/* Live Syntax Preview Strip */}
        <div
          className="font-code mt-2.5 rounded-[9px] border px-3.5 py-2.5 text-[12px] leading-[1.65]"
          style={{
            background: "var(--bg-card)",
            borderColor: "var(--border)",
          }}
        >
          <div>
            <span style={{ color: activePalette.comment, fontStyle: "italic" }}>
              # {zh ? "实时配色预览" : "Live highlight preview"} ·{" "}
              {COMMUNITY_HIGHLIGHT_STYLES.find((s) => s.id === coding.highlightStyle)?.name ??
                "Witty Signature"}
            </span>
          </div>
          <div>
            <span style={{ color: activePalette.kw, fontWeight: 500 }}>import</span>{" "}
            <span style={{ color: "var(--text-primary)" }}>os</span>
            <span style={{ color: activePalette.op }}>,</span>{" "}
            <span style={{ color: "var(--text-primary)" }}>sys</span>
          </div>
          <div>
            <span style={{ color: activePalette.kw, fontWeight: 500 }}>def</span>{" "}
            <span style={{ color: activePalette.fn }}>greet</span>
            <span style={{ color: activePalette.op }}>(</span>
            <span style={{ color: "var(--text-primary)" }}>name</span>
            <span style={{ color: activePalette.op }}>:</span>{" "}
            <span style={{ color: activePalette.type }}>str</span>
            <span style={{ color: activePalette.op }}>,</span>{" "}
            <span style={{ color: "var(--text-primary)" }}>retries</span>
            <span style={{ color: activePalette.op }}> = </span>
            <span style={{ color: activePalette.num }}>3</span>
            <span style={{ color: activePalette.op }}>):</span>
          </div>
          <div className="pl-4">
            <span style={{ color: activePalette.kw, fontWeight: 500 }}>return</span>{" "}
            <span style={{ color: activePalette.fn }}>print</span>
            <span style={{ color: activePalette.op }}>(</span>
            <span style={{ color: activePalette.str }}>{'"Hello, WittyWork!"'}</span>
            <span style={{ color: activePalette.op }}>,</span>{" "}
            <span style={{ color: "var(--text-primary)" }}>os</span>
            <span style={{ color: activePalette.op }}>.</span>
            <span style={{ color: activePalette.fn }}>getcwd</span>
            <span style={{ color: activePalette.op }}>())</span>
          </div>
        </div>
      </div>

      {/* 3. Custom Code Languages & Multi-Extension Recognition */}
      <div>
        <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
          <div
            className="text-[11px] font-semibold tracking-[0.06em] uppercase"
            style={{ color: "var(--text-faint)" }}
          >
            {zh ? "自定义代码语言与多后缀识别" : "Custom Languages & Multi-Extension Mapping"}
          </div>
          <button
            type="button"
            data-add-custom-lang-btn="true"
            onClick={openNewDraft}
            className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-semibold"
            style={{
              background: "var(--accent)",
              borderColor: "var(--accent)",
              color: "#FFFFFF",
            }}
          >
            <Plus className="h-3.5 w-3.5" />
            <span>{zh ? "新增自定义语言" : "Add Custom Language"}</span>
          </button>
        </div>

        {/* Built-in language coverage summary */}
        <div
          className="mb-2.5 rounded-[9px] border px-3.5 py-2.5"
          style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
        >
          <div className="mb-1.5 text-[11px] font-medium" style={{ color: "var(--text-secondary)" }}>
            {zh ? "内置开箱即用语言（含高亮与基础补全）：" : "Built-in Languages (Highlighting + Completion):"}
          </div>
          <div className="flex flex-wrap gap-1.5">
            {BUILTIN_LANGUAGE_BADGES.map((b) => (
              <span
                key={b}
                className="font-code rounded-md border px-2 py-0.5 text-[10.5px]"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border)",
                  color: "var(--text-secondary)",
                }}
              >
                {b}
              </span>
            ))}
          </div>
        </div>

        {/* One-Click Community Language Presets */}
        <div
          className="mb-3 rounded-[9px] border px-3.5 py-2.5"
          style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
        >
          <div className="mb-1.5 flex items-center gap-1.5 text-[11px] font-medium" style={{ color: "var(--text-secondary)" }}>
            <Sparkles className="h-3 w-3" style={{ color: "var(--accent)" }} />
            <span>
              {zh ? "一键添加社区常用语言模板（含多后缀、高亮与补全）：" : "Quick-Add Community Language Templates:"}
            </span>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {COMMUNITY_LANGUAGE_PRESETS.map((preset) => {
              const added = (coding.customLanguages ?? []).some(
                (c) => c.name.toLowerCase() === preset.name.toLowerCase(),
              );
              return (
                <button
                  key={preset.name}
                  type="button"
                  disabled={added}
                  onClick={() => handleAddPreset(preset)}
                  className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium disabled:cursor-default disabled:opacity-55"
                  style={{
                    background: added ? "var(--status-ok-bg)" : "var(--bg-card-soft)",
                    borderColor: added ? "rgba(16, 163, 127, 0.3)" : "var(--border)",
                    color: added ? "var(--status-ok)" : "var(--text-primary)",
                  }}
                >
                  {added ? <Check className="h-3 w-3" /> : <Plus className="h-3 w-3" />}
                  <span>{preset.name}</span>
                  <span className="font-code text-[10px] opacity-70">{preset.extensions[0]}</span>
                </button>
              );
            })}
          </div>
        </div>

        {/* Interactive Add / Edit Custom Language Form */}
        {draft && (
          <div
            data-custom-lang-form="true"
            className="mb-3 space-y-3 rounded-[10px] border p-4"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-active)",
              boxShadow: "var(--shadow-card)",
            }}
          >
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-1.5 text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                <Code2 className="h-4 w-4" style={{ color: "var(--accent)" }} />
                <span>
                  {draft.id
                    ? zh
                      ? "编辑自定义代码语言"
                      : "Edit Custom Language"
                    : zh
                      ? "新增自定义代码语言"
                      : "New Custom Code Language"}
                </span>
              </div>
              <button
                type="button"
                onClick={() => setDraft(null)}
                className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded-md"
                style={{ color: "var(--text-secondary)" }}
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div>
                <label className="mb-1 block text-[11.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                  {zh ? "语言名称" : "Language Name"}
                </label>
                <input
                  type="text"
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                  placeholder={zh ? "如 Lua / Zig / GLSL" : "e.g. Lua, Zig, GLSL"}
                  className="h-[32px] w-full rounded-[7px] border px-2.5 text-[12px] outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>

              <div>
                <label className="mb-1 block text-[11.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                  {zh ? "基础语法解析器" : "Base Grammar"}
                </label>
                <SelectField
                  value={draft.baseGrammar}
                  onChange={(v) =>
                    setDraft({ ...draft, baseGrammar: v as CustomLanguageBaseGrammar })
                  }
                  options={BASE_GRAMMAR_OPTIONS}
                  className="h-[32px] w-full"
                />
              </div>

              <div>
                <label className="mb-1 block text-[11.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                  {zh ? "行注释前缀" : "Line Comment"}
                </label>
                <input
                  type="text"
                  value={draft.lineComment}
                  onChange={(e) => setDraft({ ...draft, lineComment: e.target.value })}
                  placeholder="// or # or --"
                  className="font-code h-[32px] w-full rounded-[7px] border px-2.5 text-[12px] outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>
            </div>

            {/* Multi-select file extension picker + custom suffix tag input */}
            <div>
              <label className="mb-1 block text-[11.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                {zh ? "识别文件后缀（支持多选 + 手动追加自定义后缀）" : "File Extensions (Multi-Select + Custom Suffixes)"}
              </label>
              <div className="flex flex-wrap items-center gap-2">
                <MultiSelectField
                  selectedValues={draft.extensions}
                  options={extDropdownOptions}
                  minSelected={0}
                  onChange={(extensions) => setDraft({ ...draft, extensions })}
                  summaryLabel={
                    draft.extensions.length > 0
                      ? zh
                        ? `已选 ${draft.extensions.length} 个后缀`
                        : `${draft.extensions.length} extensions`
                      : zh
                        ? "多选社区后缀..."
                        : "Select extensions..."
                  }
                  className="h-[32px] min-w-[180px]"
                />
                <div className="flex min-w-[180px] flex-1 items-center gap-1.5">
                  <input
                    type="text"
                    value={customExtInput}
                    onChange={(e) => setCustomExtInput(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        addCustomExtToDraft();
                      }
                    }}
                    placeholder={zh ? "自定义后缀，如 .wgsl .shader（回车添加）" : "Add custom ext, e.g. .wgsl .shader"}
                    className="font-code h-[32px] flex-1 rounded-[7px] border px-2.5 text-[12px] outline-none"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  />
                  <button
                    type="button"
                    onClick={addCustomExtToDraft}
                    className="calm-ctl h-[32px] shrink-0 cursor-pointer rounded-[7px] border px-2.5 text-[11.5px] font-medium"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border-strong)",
                      color: "var(--accent-ink)",
                    }}
                  >
                    {zh ? "追加" : "Add"}
                  </button>
                </div>
              </div>
              {draft.extensions.length > 0 && (
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {draft.extensions.map((ext) => (
                    <span
                      key={ext}
                      className="font-code inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium"
                      style={{
                        background: "var(--accent-tint)",
                        borderColor: "var(--border-active)",
                        color: "var(--accent-ink)",
                      }}
                    >
                      <span>{ext}</span>
                      <button
                        type="button"
                        onClick={() =>
                          setDraft({
                            ...draft,
                            extensions: draft.extensions.filter((x) => x !== ext),
                          })
                        }
                        className="cursor-pointer opacity-75 hover:opacity-100"
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </span>
                  ))}
                </div>
              )}
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label className="mb-1 block text-[11.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                  {zh ? "高亮与补全关键字（空格或逗号分隔）" : "Keywords (Highlight & Completion)"}
                </label>
                <textarea
                  rows={2}
                  value={draft.keywordsText}
                  onChange={(e) => setDraft({ ...draft, keywordsText: e.target.value })}
                  placeholder="local, function, end, return, if, then, else"
                  className="font-code w-full resize-none rounded-[7px] border px-2.5 py-1.5 text-[11.5px] outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>

              <div>
                <label className="mb-1 block text-[11.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                  {zh ? "类型词表（空格或逗号分隔）" : "Type Names (Highlight & Completion)"}
                </label>
                <textarea
                  rows={2}
                  value={draft.typesText}
                  onChange={(e) => setDraft({ ...draft, typesText: e.target.value })}
                  placeholder="string, number, vec3, vec4, mat4"
                  className="font-code w-full resize-none rounded-[7px] border px-2.5 py-1.5 text-[11.5px] outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>
            </div>

            <div>
              <label className="mb-1 block text-[11.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                {zh ? "常用补全词条 / 内置函数（逗号或换行分隔）" : "Extra Completion Builtins / Snippets (comma or newline separated)"}
              </label>
              <textarea
                rows={2}
                value={draft.snippetsText}
                onChange={(e) => setDraft({ ...draft, snippetsText: e.target.value })}
                placeholder="print(), require(), table.insert(), string.format()"
                className="font-code w-full resize-none rounded-[7px] border px-2.5 py-1.5 text-[11.5px] outline-none"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border-strong)",
                  color: "var(--text-primary)",
                }}
              />
            </div>

            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={() => setDraft(null)}
                className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border-strong)",
                  color: "var(--text-secondary)",
                }}
              >
                {zh ? "取消" : "Cancel"}
              </button>
              <button
                type="button"
                onClick={handleSaveDraft}
                className="cursor-pointer rounded-[7px] px-3.5 py-1.5 text-[12px] font-semibold text-white"
                style={{ background: "var(--accent)" }}
              >
                {zh ? "保存语言规则" : "Save Language"}
              </button>
            </div>
          </div>
        )}

        {/* Saved Custom Languages List */}
        {(coding.customLanguages ?? []).length === 0 ? (
          <div
            className="rounded-[9px] border border-dashed px-4 py-5 text-center text-[12px]"
            style={{ borderColor: "var(--border-strong)", color: "var(--text-faint)" }}
          >
            {zh
              ? "尚未添加自定义代码语言。可点击上方社区模板一键导入，或点击「新增自定义语言」按多选后缀注册。"
              : "No custom languages added yet. Pick a community template above or click Add Custom Language."}
          </div>
        ) : (
          <div className="space-y-2">
            {(coding.customLanguages ?? []).map((item) => (
              <div
                key={item.id}
                data-custom-lang-card={item.id}
                className="flex items-center justify-between gap-3 rounded-[9px] border px-3.5 py-2.5"
                style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                      {item.name}
                    </span>
                    {item.extensions.map((ext) => (
                      <span
                        key={ext}
                        className="font-code rounded px-1.5 py-0.25 text-[10.5px] font-medium"
                        style={{
                          background: "var(--accent-tint)",
                          color: "var(--accent-ink)",
                        }}
                      >
                        {ext}
                      </span>
                    ))}
                  </div>
                  <div className="mt-1 truncate text-[11px]" style={{ color: "var(--text-faint)" }}>
                    {zh ? "语法基座" : "Base"}: {item.baseGrammar} ·{" "}
                    {zh ? "关键字" : "Keywords"}: {item.keywords.length} ·{" "}
                    {zh ? "类型" : "Types"}: {item.types.length} ·{" "}
                    {zh ? "补全词条" : "Snippets"}: {item.snippets.length}
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-1">
                  <button
                    type="button"
                    title={zh ? "编辑" : "Edit"}
                    onClick={() => openEditDraft(item)}
                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                    style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                  >
                    <Pencil className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    title={zh ? "删除" : "Delete"}
                    onClick={() => handleDeleteCustom(item.id, item.name)}
                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                    style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
