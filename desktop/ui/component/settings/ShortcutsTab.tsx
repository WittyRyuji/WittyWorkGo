import { useEffect, useState } from "react";
import { RotateCcw } from "lucide-react";
import type { LanguageCode, RuntimePreferences } from "../../bridge/types";
import type { NotifyFn } from "./shared";

interface ShortcutsTabProps {
  lang: LanguageCode;
  prefs: RuntimePreferences;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  notify: NotifyFn;
}

export function ShortcutsTab({
  lang,
  prefs,
  onChangePrefs,
  notify,
}: ShortcutsTabProps) {
  const [capturingShortcutId, setCapturingShortcutId] = useState<string | null>(null);

  // Capture custom keyboard shortcut combination when a Shortcuts row is recording (#29)
  useEffect(() => {
    if (!capturingShortcutId) return;
    const onKeyDown = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (["Control", "Shift", "Alt", "Meta"].includes(e.key)) return;
      if (e.key === "Escape") {
        setCapturingShortcutId(null);
        return;
      }
      const parts: string[] = [];
      if (e.ctrlKey || e.metaKey) parts.push("Ctrl");
      if (e.altKey) parts.push("Alt");
      if (e.shiftKey) parts.push("Shift");
      const k = e.key.length === 1 ? e.key.toUpperCase() : e.key;
      const isFunctionKey = /^F(?:[1-9]|1[0-2])$/i.test(k);
      // Require at least one modifier for non-function keys so users cannot bind bare letters ("K") and hijack typing.
      if (parts.length === 0 && !isFunctionKey) {
        notify(
          lang === "zh-CN"
            ? "请配合 Ctrl / Alt / Shift 组合键（或功能键 F1–F12），避免单字母拦截输入。"
            : "Include Ctrl, Alt, or Shift (or use F1–F12) so single letters do not hijack typing.",
          "error",
        );
        return;
      }
      parts.push(k);
      const combo = parts.join("+");
      onChangePrefs({
        shortcuts: prefs.shortcuts.map((sc) =>
          sc.id === capturingShortcutId ? { ...sc, keys: combo } : sc,
        ),
      });
      setCapturingShortcutId(null);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [capturingShortcutId, prefs.shortcuts, onChangePrefs]);

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
          {lang === "zh-CN"
            ? "点击任意快捷键按钮后按下新的组合键即可自定义（按 Esc 取消录制）。"
            : "Click any key binding and press a new key combination to customize (Esc to cancel)."}
        </p>
        <button
          type="button"
          onClick={() => {
            onChangePrefs({
              shortcuts: prefs.shortcuts.map((sc) => ({ ...sc, keys: sc.defaultKeys })),
            });
            notify(lang === "zh-CN" ? "快捷键已恢复默认" : "Shortcuts reset to defaults");
          }}
          className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
          style={{
            background: "var(--bg-card-soft)",
            borderColor: "var(--border-strong)",
            color: "var(--text-secondary)",
          }}
        >
          <RotateCcw className="h-3.5 w-3.5" />
          <span>{lang === "zh-CN" ? "全部恢复默认" : "Reset All"}</span>
        </button>
      </div>

      <div className="divide-y rounded-[10px] border" style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}>
        {prefs.shortcuts.map((sc) => {
          const recording = capturingShortcutId === sc.id;
          const modified = sc.keys !== sc.defaultKeys;
          return (
            <div
              key={sc.id}
              className="flex items-center justify-between gap-3 px-4 py-2.5"
              style={{ borderColor: "var(--border)" }}
            >
              <span className="text-[12.5px] font-medium" style={{ color: "var(--text-primary)" }}>
                {lang === "zh-CN" ? sc.zhLabel : sc.label}
              </span>

              <div className="flex shrink-0 items-center gap-2">
                {modified && (
                  <button
                    type="button"
                    title="Reset shortcut"
                    onClick={() =>
                      onChangePrefs({
                        shortcuts: prefs.shortcuts.map((item) =>
                          item.id === sc.id ? { ...item, keys: item.defaultKeys } : item,
                        ),
                      })
                    }
                    className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
                    style={{ color: "var(--text-faint)" }}
                  >
                    <RotateCcw className="h-3 w-3" />
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => setCapturingShortcutId(recording ? null : sc.id)}
                  className="font-code min-w-[116px] cursor-pointer rounded-[6px] border px-2.5 py-1 text-center text-[11.5px] font-semibold transition-colors"
                  style={{
                    background: recording ? "var(--accent)" : "var(--bg-card-soft)",
                    borderColor: recording ? "var(--accent)" : "var(--border-strong)",
                    color: recording ? "var(--accent-text)" : "var(--text-primary)",
                  }}
                >
                  {recording
                    ? lang === "zh-CN"
                      ? "按下快捷键..."
                      : "Press keys..."
                    : sc.keys}
                </button>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
