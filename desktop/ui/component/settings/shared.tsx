import type { ReactNode } from "react";
import { Minus, Plus } from "lucide-react";
import type {
  ConnectionItem,
  InterfaceSettings,
  ProviderModelConfig,
  ProviderSummary,
  RuntimePreferences,
  SettingsPageId,
} from "../../bridge/types";
import type { OnlineSkillDTO, UpdateStatusDTO } from "../../bridge/client";

export type NotifyFn = (msg: string, tone?: "ok" | "error") => void;

export interface SettingsModalProps {
  open: boolean;
  initialPage?: SettingsPageId;
  resolvedTheme: "light" | "dark";
  settings: InterfaceSettings;
  prefs: RuntimePreferences;
  providers: ProviderSummary[];
  appVersion?: string;
  dataLocalDir?: string;
  updateStatus?: UpdateStatusDTO | null;
  isNativeWails?: boolean;
  liveBackend?: boolean;
  onClose: () => void;
  onChangeInterface: (patch: Partial<InterfaceSettings>) => void;
  onResetInterface: () => void;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  onToggleProvider: (id: string) => void;
  onRefreshProviders?: () => Promise<void>;
  onToggleOAuth: (
    id: string,
  ) => Promise<{ backend: string; authUrl: string; userCode?: string } | null | void> | void;
  onAddByokProvider: (
    provider: ProviderSummary,
    raw?: { plaintextKey?: string; isEdit?: boolean },
  ) => Promise<void> | void;
  onDeleteByokProvider?: (id: string) => Promise<void> | void;
  onDiscoverModels?: (req: {
    providerId?: string;
    apiProtocol: string;
    baseUrl: string;
    keyMode: string;
    envVar: string;
    plaintextKey: string;
  }) => Promise<ProviderModelConfig[] | null>;
  onImportWallpaperNative?: () => Promise<string | null>;
  onImportAvatarNative?: () => Promise<string | null>;
  onCheckForUpdates?: () => Promise<UpdateStatusDTO>;
  onClearWallpaper?: () => Promise<void> | void;
  onPickProjectDirectory?: () => Promise<string | null>;
  onPickFfmpegFile?: () => Promise<string | null>;
  onAddProjectPath?: (localPath: string, fallbackName?: string) => Promise<void> | void;
  onRemoveProject?: (projectId: string) => Promise<void> | void;
  onUpdateAafConfig?: (
    mode: "auto" | "custom",
    customPath: string,
  ) => Promise<{ found: boolean; resolvedPath?: string; detail?: string } | null | void> | void;
  onUpdateAcpConfig?: (
    id: "antigravity" | "devin" | "factory",
    mode: "auto" | "custom",
    customPath: string,
  ) => Promise<{ found: boolean; resolvedPath?: string; detail?: string } | null | void> | void;
  onRevealPath?: (kind: "datalocal" | "logs" | "project", projectId?: string) => void;
  onOpenExternalURL?: (url: string) => void;
  onDiscoverLocalExtensions?: () => Promise<number>;
  onInstallMarketSkill?: (req: {
    slug: string;
    name: string;
    description: string;
    source: string;
    registry?: string;
    official?: boolean;
    content: string;
  }) => Promise<ConnectionItem | null>;
  onUninstallMarketSkill?: (slug: string) => Promise<void>;
  onFetchOnlineSkills?: (repo: string) => Promise<OnlineSkillDTO[]>;
  onFetchSkillContent?: (rawUrl: string) => Promise<string>;
}

export const ALL_MODELS = [
  "Gemini 4",
  "GPT-5",
  "Grok 4",
  "Gemini 4 Flash",
  "GPT-5 Mini",
  "DeepSeek R1",
];

export const DRAGON_VIEWBOX = "3.457486867904663 2.483306646347046 25.11260414123535 27.003215789794922";
export const DRAGON_PATH =
  "M28,14.86h0l.56-3.24a.48.48,0,0,0-.34-.56L14,6.6l-5-4a.48.48,0,0,0-.54-.06A.48.48,0,0,0,8.25,3l.18,6.7L3.72,12.3a.5.5,0,0,0,0,.88L8,15.52,5.08,20a.53.53,0,0,0,0,.53.46.46,0,0,0,.46.24l3.21-.15L5.82,28.82a.51.51,0,0,0,.31.64l.16,0a.5.5,0,0,0,.48-.33l3.16-8.86a.48.48,0,0,0-.07-.46.46.46,0,0,0-.42-.2l-3,.14,2.68-4.16A.51.51,0,0,0,9,14.9L5,12.74,9.11,10.5,11.56,10a.46.46,0,0,0,.26-.15l2.12-2.22,13.53,4.26-.4,2.3L18.8,12.59h-.14a.53.53,0,0,0-.17,0h0a.36.36,0,0,0-.14.11l0,.05a.43.43,0,0,0,0,.07l-1.83,3.85-.7-.07h0a.63.63,0,0,0-.19,0l-.05,0a.45.45,0,0,0-.14.1l0,0a0,0,0,0,0,0,0l0,0-1.89,3.2a.53.53,0,0,0,0,.39l1.49,5.22L14.88,29a.49.49,0,0,0,.5.48h0a.5.5,0,0,0,.49-.51v-.06l3.33.57a.51.51,0,0,0,.59-.54l-.38-4a0,0,0,0,0,0,0v0s0,0,0,0a.19.19,0,0,0,0-.08l-2.92-7.11,10.36,1a.51.51,0,0,0,.55-.41l.2-1.18h0ZM9.33,6.34l1.72-.84.56.45L9.36,7.41Zm.86-1.53-.89.43,0-1.16ZM11.2,9l-1.78.37,0-.83,3-2,.62.5Zm15.52,7.14-1.43-1a.53.53,0,0,0-.53,0l-1.36.75-1-1.17a.52.52,0,0,0-.61-.11l-1.37.71-.78-1.57,7.29,1.4Zm-8.5,8.46-2.56.42L15.07,23l2.06-1Zm-2.37,3.25,0-1.84,2.66-.44.27,2.77Zm.9-6.84-2,1-.46-1.59,1.27-2.15Zm.74-4.23,1.23-2.59,1,2a.48.48,0,0,0,.29.25.5.5,0,0,0,.38,0l1.49-.76,1,1.17a.5.5,0,0,0,.61.11L25,16.18l1.56,1.09-.07.43Zm-2.63-5.35-.57-1.14a.49.49,0,0,1,.1-.58A.5.5,0,0,1,15,9.67l2.65,1.38a.49.49,0,0,1,.24.59.49.49,0,0,1-.47.36h-.06l-2.09-.25A.49.49,0,0,1,14.86,11.47Z";

export function SettingRow({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <div
      className="flex flex-wrap items-center justify-between gap-4 border-b py-3.5 last:border-b-0"
      style={{ borderColor: "var(--border)" }}
    >
      <div className="min-w-[200px] flex-1">
        <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
          {label}
        </div>
        {hint && (
          <div className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
            {hint}
          </div>
        )}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

export function SegControl<T extends string>({
  value,
  options,
  onChange,
}: {
  value: T;
  options: Array<{ id: T; label: string }>;
  onChange: (next: T) => void;
}) {
  return (
    <div
      className="inline-flex shrink-0 rounded-[8px] border p-0.5 select-none"
      style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
    >
      {options.map((opt) => {
        const active = value === opt.id;
        return (
          <button
            key={opt.id}
            type="button"
            onClick={() => onChange(opt.id)}
            className="calm-ctl cursor-pointer rounded-[6px] px-2.5 py-1 text-[12px] font-medium whitespace-nowrap transition-colors"
            style={{
              background: active ? "var(--accent)" : "transparent",
              color: active ? "var(--accent-text)" : "var(--text-secondary)",
            }}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

export function ToggleSwitch({
  checked,
  onChange,
  ariaLabel,
  disabled = false,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  ariaLabel: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      disabled={disabled}
      aria-checked={checked}
      aria-label={ariaLabel}
      onClick={() => !disabled && onChange(!checked)}
      className="relative inline-flex h-[22px] w-[40px] shrink-0 cursor-pointer items-center rounded-full border transition-colors select-none disabled:cursor-not-allowed disabled:opacity-40"
      style={{
        background: checked && !disabled ? "var(--accent)" : "var(--bg-hover)",
        borderColor: checked && !disabled ? "var(--accent)" : "var(--border-strong)",
      }}
    >
      <span
        className="inline-block h-[16px] w-[16px] rounded-full bg-white shadow transition-transform"
        style={{ transform: checked && !disabled ? "translateX(20px)" : "translateX(2px)" }}
      />
    </button>
  );
}

export function Stepper({
  value,
  min,
  max,
  step = 1,
  editableLabel,
  suffix = "",
  onChange,
}: {
  value: number;
  min: number;
  max: number;
  step?: number;
  editableLabel?: string;
  suffix?: string;
  onChange: (next: number) => void;
}) {
  return (
    <div
      className="inline-flex items-center rounded-[7px] border select-none"
      style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-strong)" }}
    >
      <button
        type="button"
        disabled={value <= min}
        onClick={() => onChange(Math.max(min, value - step))}
        className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-l-[6px] disabled:opacity-35"
        style={{ color: "var(--text-primary)" }}
      >
        <Minus className="h-3.5 w-3.5" />
      </button>
      {editableLabel ? (
        <label className="font-code flex items-center gap-1 text-[12px]">
          <input type="number" key={value} aria-label={editableLabel} min={min} max={max} defaultValue={value}
            className="w-[84px] bg-transparent text-right" style={{color:"var(--text-primary)"}}
            onKeyDown={e=>{if(e.key==="Enter")e.currentTarget.blur();}}
            onBlur={e=>{
              const n=e.currentTarget.valueAsNumber;
              if(Number.isSafeInteger(n)&&n>=min&&n<=max)onChange(n);
              else e.currentTarget.value=String(value);
            }}/>
          {suffix}
        </label>
      ) : (
      <span
        className="font-code min-w-[52px] px-2 text-center text-[12px] font-semibold"
        style={{ color: "var(--text-primary)" }}
      >
        {value}
        {suffix}
      </span>
      )}
      <button
        type="button"
        disabled={value >= max}
        onClick={() => onChange(Math.min(max, value + step))}
        className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-r-[6px] disabled:opacity-35"
        style={{ color: "var(--text-primary)" }}
      >
        <Plus className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

export function SectionHeading({ children }: { children: ReactNode }) {
  return (
    <h4
      className="mt-5 mb-2 text-[11px] font-semibold tracking-[0.06em] uppercase select-none first:mt-0"
      style={{ color: "var(--text-faint)" }}
    >
      {children}
    </h4>
  );
}
