import { useRef } from "react";
import { RotateCcw, Trash2, Upload } from "lucide-react";
import type { InterfaceSettings, LanguageCode } from "../../bridge/types";
import { t } from "../../bridge/locale";
import { SelectField } from "../SelectField";
import { type NotifyFn, SectionHeading, SegControl, SettingRow, ToggleSwitch } from "./shared";

interface AppearanceTabProps {
  lang: LanguageCode;
  settings: InterfaceSettings;
  isNativeWails?: boolean;
  onChangeInterface: (patch: Partial<InterfaceSettings>) => void;
  onResetInterface: () => void;
  onImportWallpaperNative?: () => Promise<string | null>;
  onClearWallpaper?: () => Promise<void> | void;
  notify: NotifyFn;
}

export function AppearanceTab({
  lang,
  settings,
  isNativeWails,
  onChangeInterface,
  onResetInterface,
  onImportWallpaperNative,
  onClearWallpaper,
  notify,
}: AppearanceTabProps) {
  const wpFileRef = useRef<HTMLInputElement>(null);

  const handleWallpaperPick = (file: File | undefined) => {
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === "string") {
        onChangeInterface({ backgroundImage: reader.result });
      }
    };
    reader.readAsDataURL(file);
  };

  return (
    <div>
      <SectionHeading>{t(lang, "appearance.title")}</SectionHeading>

      <SettingRow label={t(lang, "appearance.theme")}>
        <SegControl
          value={settings.theme}
          onChange={(theme) => onChangeInterface({ theme })}
          options={[
            { id: "light", label: t(lang, "appearance.theme.light") },
            { id: "dark", label: t(lang, "appearance.theme.dark") },
            { id: "system", label: t(lang, "appearance.theme.system") },
          ]}
        />
      </SettingRow>

      <SettingRow label={t(lang, "appearance.language")}>
        <SegControl
          value={settings.language}
          onChange={(language) => onChangeInterface({ language })}
          options={[
            { id: "en-US", label: "English" },
            { id: "zh-CN", label: "简体中文" },
          ]}
        />
      </SettingRow>

      <SettingRow
        label={t(lang, "appearance.density")}
        hint={t(lang, "appearance.density.hint")}
      >
        <div className="flex items-center gap-3">
          <input
            type="range"
            min={0.9}
            max={1.0}
            step={0.01}
            value={settings.panelDensity}
            onChange={(e) =>
              onChangeInterface({ panelDensity: Number(e.target.value) })
            }
            className="w-36 accent-[var(--accent)]"
          />
          <span className="font-code w-10 text-right text-[12px] font-semibold" style={{ color: "var(--accent-ink)" }}>
            {Math.round(settings.panelDensity * 100)}%
          </span>
        </div>
      </SettingRow>

      <SettingRow
        label={t(lang, "appearance.wallpaper")}
        hint={
          lang === "zh-CN"
            ? "底图拥有独立透明度（0–100%）与模糊度，不继承上方磨砂面板不透明度。"
            : "Background uses independent opacity (0–100%) & blur, decoupled from panel surface opacity."
        }
      >
        <div className="flex flex-col items-end gap-2">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={async () => {
                if (isNativeWails && onImportWallpaperNative) {
                  try {
                    const importedUrl = await onImportWallpaperNative();
                    if (importedUrl) {
                      notify(
                        lang === "zh-CN"
                          ? "已导入自定义壁纸并应用"
                          : "Custom wallpaper imported",
                      );
                    }
                  } catch (err) {
                    notify(String(err instanceof Error ? err.message : err), "error");
                  }
                  return;
                }
                wpFileRef.current?.click();
              }}
              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                color: "var(--text-primary)",
              }}
            >
              <Upload className="h-3.5 w-3.5" />
              <span>{t(lang, "appearance.wallpaper.choose")}</span>
            </button>
            {settings.backgroundImage && (
              <button
                type="button"
                onClick={() => {
                  if (onClearWallpaper) {
                    void onClearWallpaper();
                  } else {
                    onChangeInterface({ backgroundImage: "" });
                  }
                }}
                className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[12px]"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border)",
                  color: "var(--status-err)",
                }}
              >
                <Trash2 className="h-3.5 w-3.5" />
                <span>{t(lang, "appearance.wallpaper.clear")}</span>
              </button>
            )}
            <input
              ref={wpFileRef}
              type="file"
              accept="image/*"
              className="hidden"
              onChange={(e) => handleWallpaperPick(e.target.files?.[0])}
            />
          </div>
          <div className="flex flex-wrap items-center justify-end gap-4 text-[11px]" style={{ color: "var(--text-secondary)" }}>
            <label className="flex items-center gap-1.5">
              <span>{lang === "zh-CN" ? "背景透明度" : "Background Opacity"}</span>
              <input
                type="range"
                data-bg-opacity-slider="true"
                min={0}
                max={1}
                step={0.01}
                value={settings.backgroundOpacity}
                onChange={(e) =>
                  onChangeInterface({ backgroundOpacity: Number(e.target.value) })
                }
                className="w-24 accent-[var(--accent)]"
              />
              <span className="font-code w-9 text-right">{Math.round(settings.backgroundOpacity * 100)}%</span>
            </label>
            <label className="flex items-center gap-1.5">
              <span>{t(lang, "appearance.wallpaper.blur")}</span>
              <input
                type="range"
                min={0}
                max={24}
                step={1}
                value={settings.backgroundBlur}
                onChange={(e) =>
                  onChangeInterface({ backgroundBlur: Number(e.target.value) })
                }
                className="w-20 accent-[var(--accent)]"
              />
              <span className="font-code w-8 text-right">{settings.backgroundBlur}px</span>
            </label>
          </div>
        </div>
      </SettingRow>

      <SectionHeading>{t(lang, "appearance.typography")}</SectionHeading>

      <SettingRow label={t(lang, "appearance.font_ui")}>
        <SelectField
          value={settings.fontFamily}
          onChange={(fontFamily) => onChangeInterface({ fontFamily })}
          options={[
            {
              value: "",
              label:
                lang === "zh-CN"
                  ? "系统默认 (Segoe UI Variable / Inter)"
                  : "System Default (Segoe UI Variable / Inter)",
            },
            {
              value: '"Segoe UI Variable Text", "Inter", "Segoe UI", system-ui, sans-serif',
              label: "Segoe UI Variable / Inter",
            },
            {
              value: '"Microsoft YaHei UI", "PingFang SC", "Segoe UI", sans-serif',
              label: "Microsoft YaHei UI / PingFang",
            },
            {
              value: '"Segoe UI", system-ui, -apple-system, sans-serif',
              label: "Segoe UI Classic",
            },
            {
              value: "system-ui, -apple-system, BlinkMacSystemFont, sans-serif",
              label: "Native System UI",
            },
          ]}
          className="h-[32px] min-w-[240px] rounded-[7px]"
          style={{ background: "var(--bg-card)" }}
        />
      </SettingRow>

      <SettingRow label={t(lang, "appearance.font_mono")}>
        <SelectField
          value={settings.monoFontFamily}
          onChange={(monoFontFamily) => onChangeInterface({ monoFontFamily })}
          options={[
            {
              value: "",
              label:
                lang === "zh-CN"
                  ? "系统默认 (JetBrains Mono / Cascadia)"
                  : "System Default (JetBrains Mono / Cascadia)",
            },
            {
              value: '"JetBrains Mono", "Cascadia Mono", "Consolas", monospace',
              label: "JetBrains Mono / Cascadia",
            },
            {
              value: '"Cascadia Code", "Cascadia Mono", "Consolas", monospace',
              label: "Cascadia Code",
            },
            {
              value: '"Consolas", "Courier New", monospace',
              label: "Consolas",
            },
            {
              value: "ui-monospace, SFMono-Regular, Menlo, monospace",
              label: "System Monospace",
            },
          ]}
          className="font-code h-[32px] min-w-[240px] rounded-[7px]"
          style={{ background: "var(--bg-card)" }}
        />
      </SettingRow>

      <SettingRow label={t(lang, "appearance.font_size")}>
        <div className="flex items-center gap-3">
          <input
            type="range"
            min={12}
            max={20}
            step={1}
            value={settings.fontSize}
            onChange={(e) =>
              onChangeInterface({ fontSize: Number(e.target.value) })
            }
            className="w-32 accent-[var(--accent)]"
          />
          <span className="font-code w-10 text-right text-[12px]" style={{ color: "var(--text-primary)" }}>
            {settings.fontSize}px
          </span>
        </div>
      </SettingRow>

      <SettingRow label={t(lang, "appearance.zoom")}>
        <div className="flex items-center gap-3">
          <input
            type="range"
            min={0.85}
            max={1.3}
            step={0.05}
            value={settings.zoom}
            onChange={(e) =>
              onChangeInterface({ zoom: Number(e.target.value) })
            }
            className="w-32 accent-[var(--accent)]"
          />
          <span className="font-code w-10 text-right text-[12px]" style={{ color: "var(--text-primary)" }}>
            {Math.round(settings.zoom * 100)}%
          </span>
        </div>
      </SettingRow>

      <SettingRow label={t(lang, "appearance.accent")}>
        <SegControl
          value={settings.accentMode}
          onChange={(accentMode) => onChangeInterface({ accentMode })}
          options={[
            { id: "fixed", label: t(lang, "appearance.accent.fixed") },
            { id: "aaf", label: t(lang, "appearance.accent.aaf") },
          ]}
        />
      </SettingRow>

      <SettingRow label={t(lang, "appearance.reduced_motion")}>
        <ToggleSwitch
          checked={settings.reducedMotion}
          onChange={(reducedMotion) => onChangeInterface({ reducedMotion })}
          ariaLabel={t(lang, "appearance.reduced_motion")}
        />
      </SettingRow>

      <div className="pt-4">
        <button
          type="button"
          onClick={() => {
            onResetInterface();
            notify(lang === "zh-CN" ? "已恢复默认界面设置" : "Interface defaults restored");
          }}
          className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
          style={{
            background: "var(--bg-card-soft)",
            borderColor: "var(--border-strong)",
            color: "var(--text-secondary)",
          }}
        >
          <RotateCcw className="h-3.5 w-3.5" />
          <span>{t(lang, "appearance.reset")}</span>
        </button>
      </div>
    </div>
  );
}
