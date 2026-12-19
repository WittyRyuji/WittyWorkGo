import { useState } from "react";
import { ArrowUpCircle, ExternalLink, FolderOpen, Mail, RefreshCw } from "lucide-react";
import type { LanguageCode } from "../../bridge/types";
import type { UpdateStatusDTO } from "../../bridge/client";
import type { NotifyFn } from "./shared";

interface AboutTabProps {
  lang: LanguageCode;
  appVersion?: string;
  dataLocalDir?: string;
  updateStatus?: UpdateStatusDTO | null;
  onCheckForUpdates?: () => Promise<UpdateStatusDTO>;
  onRevealPath?: (kind: "datalocal" | "logs" | "project", projectId?: string) => void;
  onOpenExternalURL?: (url: string) => void;
  notify: NotifyFn;
}

export function AboutTab({
  lang,
  appVersion,
  dataLocalDir,
  updateStatus = null,
  onCheckForUpdates,
  onRevealPath,
  onOpenExternalURL,
  notify,
}: AboutTabProps) {
  const [checkingUpdate, setCheckingUpdate] = useState<boolean>(false);

  return (
    <div
      className="flex items-start gap-5 rounded-[12px] border p-5"
      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
    >
      <img
        src="./icon/app_icon.png"
        alt="WittyWorkGo"
        className="h-16 w-16 shrink-0 rounded-[12px] border object-cover"
        style={{ borderColor: "var(--border-strong)" }}
      />
      <div className="min-w-0 flex-1 space-y-2.5">
        <div>
          <div className="brand-wordmark text-[18px] font-semibold" style={{ color: "var(--text-primary)" }}>
            WittyWorkGo
          </div>
          <div className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
            {lang === "zh-CN"
              ? "AI-Native 轻量桌面协审工作台（AI + Review ADE · Open AAF）"
              : "AI-Native Agentic Development Environment (AI + Review ADE · Open AAF)"}
          </div>
        </div>

        {/* #28 Strict 1-item-per-row vertical About list */}
        <dl className="font-code flex flex-col divide-y pt-1 text-[12px]" style={{ borderColor: "var(--border)" }}>
          <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
            <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "版本 (Version)" : "Version"}</dt>
            <dd data-about-version="true" className="font-medium" style={{ color: "var(--text-primary)" }}>
              {appVersion || "0.1.0-alpha"}
            </dd>
          </div>
          <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
            <dt style={{ color: "var(--text-faint)" }}>
              {lang === "zh-CN" ? "在线更新 (Updates)" : "Software Update"}
            </dt>
            <dd className="flex items-center gap-2.5">
              {updateStatus?.available ? (
                <span
                  className="rounded-full px-2 py-0.5 text-[10.5px] font-semibold"
                  style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                >
                  {lang === "zh-CN"
                    ? `可用新版本 v${updateStatus.latestVersion}`
                    : `v${updateStatus.latestVersion} available`}
                </span>
              ) : updateStatus?.checkedAt ? (
                <span className="text-[11px]" style={{ color: "var(--status-ok)" }}>
                  {lang === "zh-CN" ? "已是最新版本" : "Up to date"}
                </span>
              ) : null}
              <button
                type="button"
                data-about-update-btn="true"
                disabled={checkingUpdate}
                onClick={async () => {
                  if (updateStatus?.available && updateStatus.releaseUrl) {
                    if (onOpenExternalURL) {
                      onOpenExternalURL(updateStatus.releaseUrl);
                    } else {
                      window.open(updateStatus.releaseUrl, "_blank", "noopener,noreferrer");
                    }
                    return;
                  }
                  setCheckingUpdate(true);
                  try {
                    const res = await onCheckForUpdates?.();
                    if (res?.available) {
                      notify(
                        lang === "zh-CN"
                          ? `发现新版本 v${res.latestVersion}`
                          : `Update v${res.latestVersion} available`,
                      );
                    } else {
                      notify(
                        lang === "zh-CN"
                          ? `当前已是最新版本 (${res?.currentVersion || appVersion || "0.1.0-alpha"})`
                          : `Up to date (${res?.currentVersion || appVersion || "0.1.0-alpha"})`,
                      );
                    }
                  } catch (err) {
                    notify(String(err instanceof Error ? err.message : err), "error");
                  } finally {
                    window.setTimeout(() => setCheckingUpdate(false), 300);
                  }
                }}
                className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 font-sans text-[11.5px] font-medium disabled:opacity-60"
                style={{
                  background: updateStatus?.available ? "var(--accent)" : "var(--bg-card-soft)",
                  borderColor: updateStatus?.available ? "var(--accent)" : "var(--border-strong)",
                  color: updateStatus?.available ? "var(--accent-text)" : "var(--text-primary)",
                }}
              >
                {checkingUpdate ? (
                  <RefreshCw className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <ArrowUpCircle className="h-3.5 w-3.5" />
                )}
                <span>
                  {updateStatus?.available
                    ? lang === "zh-CN"
                      ? "立即更新"
                      : "Update Now"
                    : lang === "zh-CN"
                      ? "检查更新"
                      : "Check for Updates"}
                </span>
              </button>
            </dd>
          </div>
          <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
            <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "联系方式 (Contact)" : "Contact"}</dt>
            <dd className="flex items-center gap-2">
              <a
                href="mailto:ryuji@wittyloong.com"
                className="inline-flex items-center gap-1 hover:underline"
                style={{ color: "var(--accent-ink)" }}
              >
                <Mail className="h-3.5 w-3.5" />
                <span>ryuji@wittyloong.com</span>
              </a>
            </dd>
          </div>
          <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
            <dt style={{ color: "var(--text-faint)" }}>GitHub</dt>
            <dd className="flex flex-wrap items-center justify-end gap-3">
              <a
                href="https://github.com/WittyRyuji/WittyWorkGo"
                target="_blank"
                rel="noreferrer"
                onClick={(e) => {
                  if (onOpenExternalURL) {
                    e.preventDefault();
                    onOpenExternalURL("https://github.com/WittyRyuji/WittyWorkGo");
                  }
                }}
                className="inline-flex items-center gap-1 hover:underline"
                style={{ color: "var(--accent-ink)" }}
              >
                <span>WittyRyuji/WittyWorkGo</span>
                <ExternalLink className="h-3 w-3" />
              </a>
              <a
                href="https://github.com/WittyRyuji/WittyWorkGo/issues"
                target="_blank"
                rel="noreferrer"
                onClick={(e) => {
                  if (onOpenExternalURL) {
                    e.preventDefault();
                    onOpenExternalURL("https://github.com/WittyRyuji/WittyWorkGo/issues");
                  }
                }}
                className="inline-flex items-center gap-1 hover:underline"
                style={{ color: "var(--text-secondary)" }}
              >
                <span>{lang === "zh-CN" ? "Issues" : "Issues"}</span>
                <ExternalLink className="h-3 w-3" />
              </a>
            </dd>
          </div>
          {/* #29 Clickable DataLocal & Logs hyperlink */}
          <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
            <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "本地数据与日志目录 (DataLocal & Logs)" : "DataLocal & Logs"}</dt>
            <dd>
              <button
                type="button"
                data-about-datalocal="true"
                onClick={() => {
                  const targetDir = dataLocalDir || "%APPDATA%\\WittyWorkGo\\data\\";
                  if (onRevealPath) {
                    onRevealPath("datalocal");
                  }
                  navigator.clipboard?.writeText(targetDir).catch(() => {});
                  notify(
                    lang === "zh-CN"
                      ? `正在打开本地数据目录：${targetDir}`
                      : `Opening DataLocal directory: ${targetDir}`,
                  );
                }}
                className="inline-flex cursor-pointer items-center gap-1.5 underline decoration-dotted underline-offset-4 hover:decoration-solid"
                style={{ color: "var(--accent-ink)" }}
              >
                <FolderOpen className="h-3.5 w-3.5" />
                <span>{dataLocalDir || "%APPDATA%\\WittyWorkGo\\data\\"}</span>
                <ExternalLink className="h-3 w-3" />
              </button>
            </dd>
          </div>
          <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
            <dt style={{ color: "var(--text-faint)" }}>
              {lang === "zh-CN" ? "版权与开源许可" : "Copyright & License"}
            </dt>
            <dd style={{ color: "var(--text-secondary)" }}>
              © 2026 WittyLoong · Ryuji (Apache-2.0)
            </dd>
          </div>
        </dl>
      </div>
    </div>
  );
}
