import { useEffect, useMemo, useState } from "react";
import { desktopApi, isLiveBackend } from "../../bridge/events";
import type { LanguageCode, RuntimePreferences } from "../../bridge/types";
import { SegControl, SettingRow, Stepper, ToggleSwitch } from "./shared";

const STORAGE_COLORS: Record<"history" | "dump" | "cache" | "index", string> = {
  history: "#2F74EB",
  dump: "#845EF7",
  cache: "#10A37F",
  index: "#0EA5E9",
};

function formatMax2(n: number): string {
  if (!Number.isFinite(n) || Math.abs(n) < 1e-9) return "0";
  return Number(n.toFixed(2)).toString();
}

function formatStoragePct(pct: number, usedMiB: number): string {
  if (!Number.isFinite(pct) || usedMiB <= 0 || pct <= 0) return "0%";
  if (pct < 0.01) return "<0.01%";
  return `${formatMax2(Math.min(100, pct))}%`;
}

function buildStorageWedges(
  used: Record<"history" | "dump" | "cache" | "index", number>,
  total: number,
  cx: number,
  cy: number,
  r: number,
) {
  const keys: Array<"history" | "dump" | "cache" | "index"> = ["history", "dump", "cache", "index"];
  let angle = -Math.PI / 2;
  return keys.map((key) => {
    const val = used[key];
    const share = total > 0 ? val / total : 0.25;
    const start = angle;
    const end = angle + share * Math.PI * 2;
    const midAngle = (start + end) * 0.5;
    angle = end;
    const x1 = cx + r * Math.cos(start);
    const y1 = cy + r * Math.sin(start);
    const x2 = cx + r * Math.cos(end);
    const y2 = cy + r * Math.sin(end);
    const largeArc = share > 0.5 ? 1 : 0;
    const path = `M${cx},${cy} L${x1.toFixed(2)},${y1.toFixed(2)} A${r},${r} 0 ${largeArc},1 ${x2.toFixed(2)},${y2.toFixed(2)} Z`;
    return { key, val, share, midAngle, path, color: STORAGE_COLORS[key] };
  });
}

interface StorageTabProps {
  lang: LanguageCode;
  prefs: RuntimePreferences;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
}

export function StorageTab({ lang, prefs, onChangePrefs }: StorageTabProps) {
  const [hoveredStorageKey, setHoveredStorageKey] = useState<
    "history" | "dump" | "cache" | "index" | null
  >(null);
  const [liveUsed, setLiveUsed] = useState<Record<"history" | "dump" | "cache" | "index", number> | null>(null);

  useEffect(() => {
    if (!isLiveBackend()) return;
    let alive = true;
    void desktopApi.settings
      .storageStats()
      .then((st) => {
        if (!alive || !st) return;
        setLiveUsed({
          history: st.historyMiB,
          dump: st.dumpMiB,
          cache: st.cacheMiB,
          index: st.indexMiB,
        });
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, []);

  const usedMiB = liveUsed ?? prefs.storageUsedMiB;

  const storageSum =
    prefs.storageShares.history +
    prefs.storageShares.dump +
    prefs.storageShares.cache +
    prefs.storageShares.index;

  const totalUsedMiB =
    usedMiB.history +
    usedMiB.dump +
    usedMiB.cache +
    usedMiB.index;

  const storageWedges = useMemo(
    () => buildStorageWedges(usedMiB, totalUsedMiB, 64, 64, 52),
    [usedMiB, totalUsedMiB],
  );

  return (
    <div>
      <div
        className="mb-4 flex items-center gap-6 rounded-[11px] border p-4 select-none"
        style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
        onMouseLeave={() => setHoveredStorageKey(null)}
      >
        <svg
          width="124"
          height="124"
          viewBox="0 0 128 128"
          className="shrink-0 overflow-visible"
          role="img"
          aria-label={lang === "zh-CN" ? "存储空间占用分布饼图" : "Storage distribution pie chart"}
        >
          {(() => {
            const activeWedges = storageWedges.filter((w) => w.val > 0);
            if (activeWedges.length === 0) {
              return (
                <circle
                  cx="64"
                  cy="64"
                  r="52"
                  fill="var(--bg-hover)"
                  stroke="var(--border)"
                  strokeWidth="1"
                />
              );
            }
            if (activeWedges.length === 1) {
              const only = activeWedges[0];
              const isHovered = hoveredStorageKey === only.key;
              return (
                <circle
                  data-storage-pie-circle="true"
                  cx="64"
                  cy="64"
                  r="52"
                  fill={only.color}
                  onMouseEnter={() => setHoveredStorageKey(only.key)}
                  onMouseLeave={() => setHoveredStorageKey(null)}
                  style={{
                    cursor: "pointer",
                    transformOrigin: "64px 64px",
                    transform: isHovered ? "scale(1.06)" : "scale(1)",
                    transition: "transform 190ms cubic-bezier(0.22, 1, 0.36, 1)",
                  }}
                />
              );
            }
            return activeWedges.map((w) => {
              const isHovered = hoveredStorageKey === w.key;
              const dimmed = hoveredStorageKey !== null && !isHovered;
              const dx = isHovered ? Math.cos(w.midAngle) * 3.8 : 0;
              const dy = isHovered ? Math.sin(w.midAngle) * 3.8 : 0;
              return (
                <path
                  key={w.key}
                  d={w.path}
                  fill={w.color}
                  stroke="var(--bg-card)"
                  strokeWidth="1"
                  strokeLinejoin="round"
                  onMouseEnter={() => setHoveredStorageKey(w.key)}
                  onMouseLeave={() => setHoveredStorageKey(null)}
                  style={{
                    cursor: "pointer",
                    transformOrigin: "64px 64px",
                    transform: isHovered
                      ? `translate(${dx.toFixed(2)}px, ${dy.toFixed(2)}px) scale(1.065)`
                      : "translate(0px, 0px) scale(1)",
                    opacity: dimmed ? 0.62 : 1,
                    transition:
                      "transform 190ms cubic-bezier(0.22, 1, 0.36, 1), opacity 160ms ease-out",
                  }}
                />
              );
            });
          })()}
        </svg>

        <div className="min-w-0 flex-1 space-y-1 text-[12px]">
          <div className="mb-1.5 flex items-center justify-between border-b pb-1.5" style={{ borderColor: "var(--border)" }}>
            <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
              {lang === "zh-CN" ? "已统计本地占用" : "Measured Local Storage"}
            </span>
            <span
              data-storage-total="true"
              className="font-code font-semibold"
              style={{ color: "var(--accent-ink)" }}
            >
              {formatMax2(totalUsedMiB)} MiB / {formatMax2(prefs.storageMaxGiB)} GiB (
              {formatStoragePct(
                prefs.storageMaxGiB > 0
                  ? (totalUsedMiB / (prefs.storageMaxGiB * 1024)) * 100
                  : 0,
                totalUsedMiB,
              )}
              )
            </span>
          </div>
          {(
            [
              ["history", lang === "zh-CN" ? "完整历史分片" : "Full History"],
              ["dump", lang === "zh-CN" ? "诊断日志" : "Diagnostic Logs"],
              ["cache", lang === "zh-CN" ? "本地缓存" : "Cache"],
              ["index", lang === "zh-CN" ? "可重建索引" : "Rebuildable Index"],
            ] as const
          ).map(([k, label]) => {
            const isHovered = hoveredStorageKey === k;
            const bucketUsedMiB = usedMiB[k];
            const quotaGiB = (prefs.storageMaxGiB * prefs.storageShares[k]) / 100;
            const quotaMiB = quotaGiB * 1024;
            const quotaPct = quotaMiB > 0 ? (bucketUsedMiB / quotaMiB) * 100 : 0;
            return (
              <div
                key={k}
                data-storage-row={k}
                onMouseEnter={() => setHoveredStorageKey(k)}
                onMouseLeave={() => setHoveredStorageKey(null)}
                className="flex cursor-pointer items-center justify-between gap-2 rounded-[6px] px-1.5 py-1 transition-colors"
                style={{ background: isHovered ? "var(--bg-hover)" : "transparent" }}
              >
                <span className="flex items-center gap-2">
                  <span className="h-2.5 w-2.5 rounded-[3px]" style={{ background: STORAGE_COLORS[k] }} />
                  <span style={{ color: isHovered ? "var(--text-primary)" : "var(--text-body)" }}>
                    {label}
                  </span>
                </span>
                <span className="font-code text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                  {formatMax2(bucketUsedMiB)} MiB / {formatMax2(quotaGiB)} GiB (
                  {formatStoragePct(quotaPct, bucketUsedMiB)})
                </span>
              </div>
            );
          })}
        </div>
      </div>

      <SettingRow
        label={lang === "zh-CN" ? "全局存储上限 (GiB)" : "Global Storage Cap (GiB)"}
        hint={lang === "zh-CN" ? "DataLocal 托管数据总量上限。" : "Hard cap for managed DataLocal shards and caches."}
      >
        <Stepper
          value={prefs.storageMaxGiB}
          min={1}
          max={128}
          suffix=" GiB"
          onChange={(storageMaxGiB) => onChangePrefs({ storageMaxGiB })}
        />
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "分类配额占比（合计须 100%）" : "Category Quota Split (must total 100%)"}
        hint={
          storageSum === 100
            ? lang === "zh-CN"
              ? "当前合计 100%，配额有效。"
              : "Current total: 100% (valid)."
            : lang === "zh-CN"
              ? `当前合计 ${storageSum}%，请调整至 100%。`
              : `Current total: ${storageSum}% — adjust to 100%.`
        }
      >
        <div className="grid grid-cols-2 gap-2 text-[11.5px]">
          {(["history", "dump", "cache", "index"] as const).map((k) => (
            <label key={k} className="flex items-center justify-between gap-2">
              <span className="capitalize" style={{ color: "var(--text-secondary)" }}>{k}</span>
              <input
                type="number"
                min={0}
                max={100}
                value={prefs.storageShares[k]}
                onChange={(e) =>
                  onChangePrefs({
                    storageShares: {
                      ...prefs.storageShares,
                      [k]: Math.max(0, Math.min(100, Number(e.target.value) || 0)),
                    },
                  })
                }
                className="font-code w-16 rounded-[6px] border px-2 py-1 text-right"
                style={{
                  background: "var(--bg-card)",
                  borderColor: storageSum === 100 ? "var(--border-strong)" : "var(--status-err)",
                  color: "var(--text-primary)",
                }}
              />
            </label>
          ))}
        </div>
      </SettingRow>

      <SettingRow label={lang === "zh-CN" ? "容量预警阈值" : "Storage Alert Threshold"}>
        <Stepper
          value={prefs.storageAlertAt}
          min={50}
          max={100}
          step={5}
          suffix="%"
          onChange={(storageAlertAt) => onChangePrefs({ storageAlertAt })}
        />
      </SettingRow>

      <SettingRow label={lang === "zh-CN" ? "达到上限时策略" : "When Storage Cap Is Reached"}>
        <SegControl
          value={prefs.storageFullPolicy}
          onChange={(storageFullPolicy) => onChangePrefs({ storageFullPolicy })}
          options={[
            { id: "stop", label: lang === "zh-CN" ? "提醒并暂停写入" : "Warn & Stop" },
            { id: "autoclean", label: lang === "zh-CN" ? "自动清理缓存/索引" : "Auto-Clean Cache" },
          ]}
        />
      </SettingRow>

      {prefs.storageFullPolicy === "autoclean" && (
        <>
          <SettingRow
            label={lang === "zh-CN" ? "允许自动清理临时缓存" : "Clean Temporary Cache"}
            hint={
              lang === "zh-CN"
                ? "仅清理可丢弃临时缓存，绝不删除完整对话分片、自定义壁纸/头像或已安装技能。"
                : "Cleans disposable temporary cache only; never touches conversation history, wallpapers, avatars, or installed skills."
            }
          >
            <ToggleSwitch
              checked={prefs.cleanTempCache}
              onChange={(cleanTempCache) => onChangePrefs({ cleanTempCache })}
              ariaLabel={lang === "zh-CN" ? "允许自动清理临时缓存" : "Clean Temporary Cache"}
            />
          </SettingRow>
          <SettingRow
            label={lang === "zh-CN" ? "允许自动清理可重建索引" : "Clean Rebuildable Index"}
            hint={
              lang === "zh-CN"
                ? "清理本地检索索引缓存（下次打开会话时可从历史分片自动重建）。"
                : "Cleans local search index files that can be rebuilt from conversation shards."
            }
          >
            <ToggleSwitch
              checked={prefs.cleanRebuildableIndex}
              onChange={(cleanRebuildableIndex) => onChangePrefs({ cleanRebuildableIndex })}
              ariaLabel={lang === "zh-CN" ? "允许自动清理可重建索引" : "Clean Rebuildable Index"}
            />
          </SettingRow>
        </>
      )}
    </div>
  );
}
