import { useState } from "react";
import { FolderOpen, RefreshCw } from "lucide-react";
import type { LanguageCode, RuntimePreferences } from "../../bridge/types";
import { type NotifyFn, SegControl } from "./shared";

interface ProgramsTabProps {
  lang: LanguageCode;
  prefs: RuntimePreferences;
  isNativeWails?: boolean;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  onUpdateAafConfig?: (
    mode: "auto" | "custom",
    customPath: string,
  ) => Promise<{ found: boolean; resolvedPath?: string; detail?: string } | null | void> | void;
  onUpdateAcpConfig?: (
    id: "antigravity" | "devin" | "factory",
    mode: "auto" | "custom",
    customPath: string,
  ) => Promise<{ found: boolean; resolvedPath?: string; detail?: string } | null | void> | void;
  onPickFfmpegFile?: () => Promise<string | null>;
  onOpenExternalURL?: (url: string) => void;
  notify: NotifyFn;
}

export function ProgramsTab({
  lang,
  prefs,
  isNativeWails,
  onChangePrefs,
  onUpdateAafConfig,
  onUpdateAcpConfig,
  onPickFfmpegFile,
  onOpenExternalURL,
  notify,
}: ProgramsTabProps) {
  const [probingProgramId, setProbingProgramId] = useState<string>("");

  return (
    <div className="space-y-3">
      <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
        {lang === "zh-CN"
          ? "WittyWorkGo 内置原生引擎不依赖外部程序；下方用于管理 AAF 桌面伴侣自动识别及可选 ACP 外部运行时路径。"
          : "Built-in WittyWorkGo providers require zero external CLIs. Manage AAF Companion auto-discovery and optional ACP runtimes below."}
      </p>
      {(
        [
          {
            id: "aaf" as const,
            label:
              lang === "zh-CN"
                ? "Agent Avatar Framework (AAF · Iris 伴侣)"
                : "Agent Avatar Framework (AAF · Iris Companion)",
            hint:
              lang === "zh-CN"
                ? "通过 %LOCALAPPDATA%\\AAF\\runtime.json 自动探测"
                : "Auto-discovered via %LOCALAPPDATA%\\AAF\\runtime.json",
            modeKey: "aafMode",
            foundKey: "aafFound",
            pathKey: "aafPath",
            placeholder: "C:\\Path\\To\\runtime.json",
          },
          {
            id: "antigravity" as const,
            label: "Antigravity CLI (agy)",
            hint: undefined,
            modeKey: "antigravityMode",
            foundKey: "antigravityFound",
            pathKey: "antigravityPath",
            placeholder: "C:\\Path\\To\\agy.exe",
          },
          {
            id: "devin" as const,
            label: "Devin CLI (devin)",
            hint: undefined,
            modeKey: "devinMode",
            foundKey: "devinFound",
            pathKey: "devinPath",
            placeholder: "C:\\Path\\To\\devin.exe",
          },
          {
            id: "factory" as const,
            label: "Factory CLI (droid)",
            hint: undefined,
            modeKey: "factoryMode",
            foundKey: "factoryFound",
            pathKey: "factoryPath",
            placeholder: "C:\\Path\\To\\droid.exe",
          },
        ] as const
      ).map((prog) => {
        const mode = prefs[prog.modeKey];
        const found = prefs[prog.foundKey];
        const customPath = prefs[prog.pathKey];
        const isProbing = probingProgramId === prog.id;
        const syncProgram = async (nextMode: "auto" | "custom", nextPath: string) => {
          setProbingProgramId(prog.id);
          try {
            const res =
              prog.id === "aaf"
                ? await onUpdateAafConfig?.(nextMode, nextPath)
                : await onUpdateAcpConfig?.(prog.id, nextMode, nextPath);
            if (res) {
              if (res.found) {
                notify(
                  lang === "zh-CN"
                    ? `已检测到 ${prog.label}：${res.resolvedPath || res.detail || "OK"}`
                    : `Detected ${prog.label}: ${res.resolvedPath || res.detail || "OK"}`,
                  "ok",
                );
              } else {
                notify(
                  lang === "zh-CN"
                    ? `未检测到 ${prog.label}${res.detail ? `（${res.detail}）` : ""}`
                    : `${prog.label} not found${res.detail ? ` (${res.detail})` : ""}`,
                  "error",
                );
              }
            }
          } catch (err) {
            notify(String(err instanceof Error ? err.message : err), "error");
          } finally {
            window.setTimeout(() => setProbingProgramId(""), 350);
          }
        };
        return (
          <div
            key={prog.modeKey}
            className="rounded-[10px] border p-4"
            style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
          >
            <div className="mb-2 flex items-center justify-between gap-3">
              <div className="min-w-0 flex-1">
                <span className="block truncate text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {prog.label}
                </span>
                {prog.hint && (
                  <span className="mt-0.5 block truncate text-[11px]" style={{ color: "var(--text-secondary)" }}>
                    {prog.hint}
                  </span>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                {mode === "auto" && (
                  <button
                    type="button"
                    title={lang === "zh-CN" ? "重新自动探测" : "Re-detect now"}
                    onClick={() => void syncProgram("auto", "")}
                    className="calm-ctl flex h-[30px] w-[30px] cursor-pointer items-center justify-center rounded-[7px] border"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border)",
                      color: "var(--text-secondary)",
                    }}
                  >
                    <RefreshCw className={`h-3.5 w-3.5 ${isProbing ? "animate-spin" : ""}`} />
                  </button>
                )}
                <SegControl
                  value={mode}
                  onChange={(v) => {
                    onChangePrefs({ [prog.modeKey]: v });
                    void syncProgram(v, v === "auto" ? "" : customPath);
                  }}
                  options={[
                    { id: "auto", label: lang === "zh-CN" ? "自动检测" : "Auto-Detect" },
                    { id: "custom", label: lang === "zh-CN" ? "指定路径" : "Custom Path" },
                  ]}
                />
              </div>
            </div>
            {mode === "auto" ? (
              <div
                className="font-code rounded-[6px] border px-3 py-1.5 text-[11.5px] select-text"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border)",
                  color: found ? "var(--text-primary)" : "var(--text-faint)",
                }}
              >
                {found ||
                  (lang === "zh-CN"
                    ? "（未在 PATH 或默认安装路径中检测到）"
                    : "(Not found in PATH or default install paths)")}
              </div>
            ) : (
              <input
                type="text"
                value={customPath}
                onChange={(e) => {
                  const val = e.target.value;
                  onChangePrefs({ [prog.pathKey]: val });
                }}
                onBlur={(e) => syncProgram("custom", e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    syncProgram("custom", (e.target as HTMLInputElement).value);
                  }
                }}
                placeholder={prog.placeholder}
                className="font-code w-full rounded-[6px] border px-3 py-1.5 text-[12px] outline-none"
                style={{
                  background: "var(--bg-card-soft)",
                  borderColor: "var(--border-strong)",
                  color: "var(--text-primary)",
                }}
              />
            )}
          </div>
        );
      })}

      {/* Optional Local FFmpeg Fallback Card (P3-1) */}
      <div
        className="rounded-[10px] border p-4"
        style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
      >
        <div className="mb-2 flex items-center justify-between gap-3">
          <div className="min-w-0 flex-1">
            <span className="block truncate text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
              {lang === "zh-CN" ? "FFmpeg（可选 · 特殊视频格式兜底）" : "FFmpeg (Optional · Fallback Video Decoder)"}
            </span>
            <span className="mt-0.5 block text-[11px]" style={{ color: "var(--text-faint)" }}>
              {lang === "zh-CN"
                ? "普通 H.264 MP4/WebM 视频由内置 WebView 原生抽帧；仅在 H.265/MKV 无法被浏览器解码时回落本机 ffmpeg（留空自动查找系统 PATH）。"
                : "Standard H.264 MP4/WebM videos extract natively in WebView; local ffmpeg is only used when browser codecs cannot decode H.265/MKV (leave blank to search system PATH)."}
            </span>
          </div>
          <button
            type="button"
            onClick={() => {
              const url = "https://ffmpeg.org/download.html";
              if (onOpenExternalURL) {
                onOpenExternalURL(url);
              } else {
                window.open(url, "_blank", "noopener,noreferrer");
              }
            }}
            className="shrink-0 cursor-pointer rounded-md border px-2.5 py-1 text-[11px] font-medium hover:opacity-85"
            style={{
              borderColor: "var(--border-strong)",
              color: "var(--accent-ink)",
              background: "var(--accent-tint)",
            }}
          >
            {lang === "zh-CN" ? "FFmpeg 官网下载" : "Download FFmpeg"}
          </button>
        </div>
        <div className="flex items-center gap-2">
          <input
            type="text"
            value={prefs.ffmpegPath || ""}
            onChange={(e) => onChangePrefs({ ffmpegPath: e.target.value })}
            placeholder="C:\Path\To\ffmpeg.exe"
            className="font-code min-w-0 flex-1 rounded-[6px] border px-3 py-1.5 text-[12px] outline-none"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          />
          <button
            type="button"
            onClick={async () => {
              if (isNativeWails && onPickFfmpegFile) {
                try {
                  const picked = await onPickFfmpegFile();
                  if (picked) {
                    onChangePrefs({ ffmpegPath: picked });
                    notify(
                      lang === "zh-CN" ? `已选择 FFmpeg：${picked}` : `Selected FFmpeg: ${picked}`,
                      "ok",
                    );
                  }
                } catch (err) {
                  notify(String(err instanceof Error ? err.message : err), "error");
                }
                return;
              }
              notify(
                lang === "zh-CN"
                  ? "浏览器预览模式无法调用原生文件选框，请直接在桌面客户端选择或手动填写完整路径。"
                  : "Native file picker requires the desktop app; enter the full ffmpeg executable path manually here.",
                "error",
              );
            }}
            title={lang === "zh-CN" ? "选择本地 ffmpeg 可执行文件" : "Browse for local ffmpeg executable"}
            className="calm-ctl inline-flex h-[32px] shrink-0 cursor-pointer items-center gap-1.5 rounded-[6px] border px-2.5 text-[12px] font-medium"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            <FolderOpen className="h-3.5 w-3.5" />
            <span>{lang === "zh-CN" ? "选择…" : "Browse…"}</span>
          </button>
        </div>
      </div>
    </div>
  );
}
