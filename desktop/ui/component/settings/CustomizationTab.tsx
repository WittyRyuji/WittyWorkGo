import { useState } from "react";
import type { LanguageCode, RuntimePreferences } from "../../bridge/types";
import { DEFAULT_GLOBAL_AGENTS_MD } from "../../bridge/client";
import { SelectField } from "../SelectField";
import { type NotifyFn, SectionHeading, SegControl, SettingRow } from "./shared";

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

  const currentRuleText =
    ruleScope === "__global__"
      ? prefs.globalAgentsMd
      : (prefs.projectAgentsMd[ruleScope] ?? "");

  const updateRuleText = (next: string) => {
    if (ruleScope === "__global__") {
      onChangePrefs({ globalAgentsMd: next });
    } else {
      onChangePrefs({
        projectAgentsMd: { ...prefs.projectAgentsMd, [ruleScope]: next },
      });
    }
    setRuleSavedBanner(false);
  };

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

      <SectionHeading>AGENTS.md</SectionHeading>
      <div className="mb-2 flex items-center justify-between gap-2">
        <SelectField
          value={ruleScope}
          onChange={setRuleScope}
          options={[
            {
              value: "__global__",
              label: lang === "zh-CN" ? "WittyWorkGo 全局规则" : "WittyWorkGo Global",
            },
            ...prefs.projects.map((p) => ({ value: p.name, label: p.name })),
          ]}
          className="h-[32px] min-w-[200px] rounded-[7px]"
          style={{ background: "var(--bg-card)" }}
        />
        <div className="flex items-center gap-2">
          {ruleScope === "__global__" && (
            <button
              type="button"
              onClick={() => {
                updateRuleText(DEFAULT_GLOBAL_AGENTS_MD);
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
          <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
            {new Blob([currentRuleText]).size.toLocaleString()} / 32,768 bytes
          </span>
        </div>
      </div>

      <textarea
        rows={10}
        value={currentRuleText}
        onChange={(e) => updateRuleText(e.target.value)}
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
