import { useEffect, useRef, useState } from "react";
import type { LanguageCode, RuntimePreferences } from "../../bridge/types";
import { DEFAULT_GLOBAL_AGENTS_MD } from "../../bridge/client";
import { t } from "../../bridge/locale";
import { SelectField } from "../SelectField";
import { type NotifyFn, SectionHeading, SegControl, SettingRow } from "./shared";

const MAX_AGENTS_MD_BYTES = 32_768;
const MAX_PERSONA_BYTES = 4_096;

function clampUtf8Bytes(input: string, maxBytes: number): string {
  const encoder = new TextEncoder();
  if (encoder.encode(input).byteLength <= maxBytes) return input;
  let lo = 0;
  let hi = input.length;
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2);
    if (encoder.encode(input.slice(0, mid)).byteLength <= maxBytes) {
      lo = mid;
    } else {
      hi = mid - 1;
    }
  }
  return input.slice(0, lo);
}

interface CustomizationTabProps {
  lang: LanguageCode;
  prefs: RuntimePreferences;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  notify: NotifyFn;
}

export function CustomizationTab({
  lang,
  prefs,
  onChangePrefs,
  notify,
}: CustomizationTabProps) {
  const [ruleScope, setRuleScope] = useState<string>("__global__");
  const [ruleSavedBanner, setRuleSavedBanner] = useState(false);
  const [personaDraft, setPersonaDraft] = useState<string>(prefs.personaMd ?? "");
  const [personaSavedBanner, setPersonaSavedBanner] = useState(false);
  const personaDebounceRef = useRef<number>(0);
  const pendingPersonaRef = useRef<{ dirty: boolean; value: string }>({
    dirty: false,
    value: prefs.personaMd ?? "",
  });

  const commitPersonaText = (nextRaw: string) => {
    const next = clampUtf8Bytes(nextRaw, MAX_PERSONA_BYTES);
    pendingPersonaRef.current = { dirty: false, value: next };
    onChangePrefs({ personaMd: next });
  };
  const commitPersonaRef = useRef(commitPersonaText);
  commitPersonaRef.current = commitPersonaText;

  useEffect(() => {
    if (!pendingPersonaRef.current.dirty) {
      const persisted = prefs.personaMd ?? "";
      setPersonaDraft(persisted);
      pendingPersonaRef.current = { dirty: false, value: persisted };
    }
    setPersonaSavedBanner(false);
  }, [prefs.personaMd]);

  const handlePersonaChange = (raw: string) => {
    const rawBytes = new TextEncoder().encode(raw).byteLength;
    const clamped = clampUtf8Bytes(raw, MAX_PERSONA_BYTES);
    if (rawBytes > MAX_PERSONA_BYTES) {
      notify(t(lang, "settings.custom.paste_clamped"));
    }
    setPersonaDraft(clamped);
    pendingPersonaRef.current = { dirty: true, value: clamped };
    setPersonaSavedBanner(false);
    if (personaDebounceRef.current) window.clearTimeout(personaDebounceRef.current);
    personaDebounceRef.current = window.setTimeout(() => {
      personaDebounceRef.current = 0;
      if (pendingPersonaRef.current.dirty) {
        commitPersonaRef.current(pendingPersonaRef.current.value);
      }
    }, 350);
  };

  const selectedProj =
    ruleScope === "__global__"
      ? undefined
      : prefs.projects.find((p) => p.id === ruleScope || p.name === ruleScope);
  const persistedRuleText =
    ruleScope === "__global__"
      ? prefs.globalAgentsMd
      : ((selectedProj?.id ? prefs.projectAgentsMd[selectedProj.id] : undefined) ??
        (selectedProj?.name ? prefs.projectAgentsMd[selectedProj.name] : undefined) ??
        prefs.projectAgentsMd[ruleScope] ??
        "");

  const [draftText, setDraftText] = useState<string>(persistedRuleText);
  const debounceRef = useRef<number>(0);
  const pendingDraftRef = useRef<{ dirty: boolean; value: string }>({
    dirty: false,
    value: persistedRuleText,
  });

  const commitRuleText = (nextRaw: string) => {
    const next = clampUtf8Bytes(nextRaw, MAX_AGENTS_MD_BYTES);
    pendingDraftRef.current = { dirty: false, value: next };
    if (ruleScope === "__global__") {
      onChangePrefs({
        globalAgentsMd: next,
        globalAgentsMdCleared: next.trim().length === 0,
      });
    } else {
      const storageKey = selectedProj?.id || ruleScope;
      const nextMap = { ...prefs.projectAgentsMd, [storageKey]: next };
      if (selectedProj?.id && selectedProj.name && selectedProj.name !== selectedProj.id) {
        delete nextMap[selectedProj.name];
      }
      onChangePrefs({ projectAgentsMd: nextMap });
    }
  };
  const commitRuleTextRef = useRef(commitRuleText);
  commitRuleTextRef.current = commitRuleText;

  useEffect(() => {
    if (!pendingDraftRef.current.dirty) {
      setDraftText(persistedRuleText);
      pendingDraftRef.current = { dirty: false, value: persistedRuleText };
    }
    setRuleSavedBanner(false);
  }, [ruleScope, persistedRuleText]);

  useEffect(() => {
    return () => {
      if (personaDebounceRef.current) {
        window.clearTimeout(personaDebounceRef.current);
        personaDebounceRef.current = 0;
      }
      if (pendingPersonaRef.current.dirty) {
        pendingPersonaRef.current.dirty = false;
        commitPersonaRef.current(pendingPersonaRef.current.value);
      }
      if (debounceRef.current) {
        window.clearTimeout(debounceRef.current);
        debounceRef.current = 0;
      }
      if (pendingDraftRef.current.dirty) {
        pendingDraftRef.current.dirty = false;
        commitRuleTextRef.current(pendingDraftRef.current.value);
      }
    };
  }, []);

  const handleScopeChange = (nextScope: string) => {
    if (debounceRef.current) {
      window.clearTimeout(debounceRef.current);
      debounceRef.current = 0;
    }
    if (pendingDraftRef.current.dirty) {
      pendingDraftRef.current.dirty = false;
      commitRuleTextRef.current(pendingDraftRef.current.value);
    }
    setRuleScope(nextScope);
  };

  const handleDraftChange = (raw: string) => {
    const rawBytes = new TextEncoder().encode(raw).byteLength;
    const clamped = clampUtf8Bytes(raw, MAX_AGENTS_MD_BYTES);
    if (rawBytes > MAX_AGENTS_MD_BYTES) {
      notify(t(lang, "settings.custom.paste_clamped"));
    }
    setDraftText(clamped);
    pendingDraftRef.current = { dirty: true, value: clamped };
    setRuleSavedBanner(false);
    if (debounceRef.current) window.clearTimeout(debounceRef.current);
    debounceRef.current = window.setTimeout(() => {
      debounceRef.current = 0;
      if (pendingDraftRef.current.dirty) {
        commitRuleTextRef.current(pendingDraftRef.current.value);
      }
    }, 350);
  };

  const personaBytes = new Blob([personaDraft]).size;
  const draftBytes = new Blob([draftText]).size;

  return (
    <div>
      <SettingRow label={lang === "zh-CN" ? "回复语言" : "Response Language"}>
        <SegControl
          value={prefs.answerLanguage}
          onChange={(answerLanguage) => onChangePrefs({ answerLanguage })}
          options={[
            { id: "auto", label: lang === "zh-CN" ? "跟随提问" : "Follow Prompt" },
            { id: "zh-CN", label: "简体中文" },
            { id: "en-US", label: "English" },
          ]}
        />
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "思考与进度语言" : "Reasoning & Progress Language"}
        hint={lang === "zh-CN" ? "模型或上游服务端可能不完全遵循此偏好。" : "Upstream providers may treat this as a soft hint."}
      >
        <SegControl
          value={prefs.thinkingLanguage}
          onChange={(thinkingLanguage) => onChangePrefs({ thinkingLanguage })}
          options={[
            { id: "auto", label: lang === "zh-CN" ? "跟随提问" : "Follow Prompt" },
            { id: "zh-CN", label: "简体中文" },
            { id: "en-US", label: "English" },
          ]}
        />
      </SettingRow>

      <SectionHeading>{t(lang, "settings.custom.persona_heading")}</SectionHeading>
      <div className="mb-2 flex items-center justify-between gap-2">
        <span className="text-[11.5px]" style={{ color: "var(--text-muted)" }}>
          {t(lang, "settings.custom.persona_hint")}
        </span>
        <span
          className="font-code shrink-0 text-[11px]"
          style={{ color: personaBytes >= MAX_PERSONA_BYTES ? "var(--status-warn)" : "var(--text-faint)" }}
        >
          {personaBytes.toLocaleString()} / {MAX_PERSONA_BYTES.toLocaleString()} bytes
        </span>
      </div>
      <textarea
        rows={4}
        value={personaDraft}
        onChange={(e) => handlePersonaChange(e.target.value)}
        placeholder={t(lang, "settings.custom.persona_placeholder")}
        spellCheck={false}
        className="font-code w-full rounded-[9px] border p-3 text-[12px] leading-relaxed outline-none"
        style={{
          background: "var(--bg-card)",
          borderColor: "var(--border-strong)",
          color: "var(--text-primary)",
        }}
      />
      <div className="mb-4 mt-2 flex items-center gap-3">
        <button
          type="button"
          onClick={() => {
            if (personaDebounceRef.current) window.clearTimeout(personaDebounceRef.current);
            commitPersonaText(personaDraft);
            setPersonaSavedBanner(true);
            notify(t(lang, "settings.custom.persona_saved"));
          }}
          className="calm-ctl cursor-pointer rounded-[7px] border px-3 py-1.5 text-[12px] font-semibold"
          style={{
            background: "var(--bg-card-soft)",
            borderColor: "var(--border-strong)",
            color: "var(--text-primary)",
          }}
        >
          {t(lang, "settings.custom.save_persona")}
        </button>
        {personaSavedBanner && (
          <span className="text-[11.5px]" style={{ color: "var(--status-ok)" }}>
            {t(lang, "settings.custom.persona_saved")}
          </span>
        )}
      </div>

      <SectionHeading>{t(lang, "settings.custom.rules_heading")}</SectionHeading>
      <div className="mb-2 flex items-center justify-between gap-2">
        <SelectField
          value={ruleScope}
          onChange={handleScopeChange}
          options={[
            {
              value: "__global__",
              label: lang === "zh-CN" ? "WittyWorkGo 全局规则" : "WittyWorkGo Global",
            },
            ...prefs.projects.map((p) => ({
              value: p.id || p.name,
              label: p.path ? `${p.name} (${p.path})` : p.name,
            })),
          ]}
          className="h-[32px] min-w-[200px] rounded-[7px]"
          style={{ background: "var(--bg-card)" }}
        />
        <div className="flex items-center gap-2">
          {ruleScope === "__global__" && (
            <button
              type="button"
              onClick={() => {
                if (debounceRef.current) window.clearTimeout(debounceRef.current);
                setDraftText(DEFAULT_GLOBAL_AGENTS_MD);
                commitRuleText(DEFAULT_GLOBAL_AGENTS_MD);
                notify(
                  lang === "zh-CN"
                    ? "已载入默认全局 AGENTS.md 模板"
                    : "Restored default Global AGENTS.md template",
                );
              }}
              className="calm-ctl cursor-pointer rounded-[6px] border px-2 py-1 text-[11px] font-medium"
              style={{
                background: "var(--bg-card-soft)",
                borderColor: "var(--border)",
                color: "var(--text-secondary)",
              }}
            >
              {lang === "zh-CN" ? "恢复默认模板" : "Default Template"}
            </button>
          )}
          <span
            className="font-code text-[11px]"
            style={{ color: draftBytes >= MAX_AGENTS_MD_BYTES ? "var(--status-warn)" : "var(--text-faint)" }}
          >
            {draftBytes.toLocaleString()} / 32,768 bytes
          </span>
        </div>
      </div>

      <textarea
        rows={10}
        value={draftText}
        onChange={(e) => handleDraftChange(e.target.value)}
        spellCheck={false}
        className="font-code w-full rounded-[9px] border p-3 text-[12px] leading-relaxed outline-none"
        style={{
          background: "var(--bg-card)",
          borderColor: "var(--border-strong)",
          color: "var(--text-primary)",
        }}
      />

      <div className="mt-2.5 flex items-center gap-3">
        <button
          type="button"
          onClick={() => {
            if (debounceRef.current) window.clearTimeout(debounceRef.current);
            commitRuleText(draftText);
            setRuleSavedBanner(true);
            notify(lang === "zh-CN" ? "AGENTS.md 规则已保存" : "AGENTS.md rules saved");
          }}
          className="cursor-pointer rounded-[7px] px-3.5 py-1.5 text-[12px] font-semibold"
          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
        >
          {lang === "zh-CN" ? "保存规则" : "Save Rules"}
        </button>
        {ruleSavedBanner && (
          <span className="text-[11.5px]" style={{ color: "var(--status-ok)" }}>
            {lang === "zh-CN" ? "下一次发送消息时自动生效。" : "Active on next message."}
          </span>
        )}
      </div>
    </div>
  );
}
