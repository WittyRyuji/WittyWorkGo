import { useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import type { LanguageCode, ProviderSummary, SessionRecord, TokenBreakdown } from "../bridge/types";
import { t } from "../bridge/locale";
import { formatCompactTokens } from "../bridge/format";
import { formatTelemetryModelName } from "../bridge/mappers";

interface TelemetryBarProps {
  lang: LanguageCode;
  session: SessionRecord;
  providers?: ProviderSummary[];
  compactAt: number;
  compactAuto: boolean;
  compact?: boolean;
}

interface UsageSlice {
  id: string;
  label: string;
  tokens: number;
  share: number;
  color: string;
  midAngle: number;
  path: string;
  breakdown?: TokenBreakdown;
}

// Curated editorial flat jewel tones (no muddy gradients; clean in both Spotless Light & S3 Dark)
const SLICE_COLORS = [
  "#2F74EB", // Clear Iris Blue
  "#10A37F", // Crisp Emerald
  "#845EF7", // Soft Amethyst
  "#0EA5E9", // Sky Cyan
  "#E64980", // Rose Quartz
  "#64748B", // Neutral Slate
];

function mergeBreakdown(
  acc: TokenBreakdown | undefined,
  next: TokenBreakdown | undefined,
): TokenBreakdown | undefined {
  if (!next) return acc;
  if (!acc) return { ...next };
  const hasCW = acc.cacheWrite !== null || next.cacheWrite !== null;
  return {
    input: acc.input + next.input,
    output: acc.output + next.output,
    cacheRead: acc.cacheRead + next.cacheRead,
    cacheWrite: hasCW ? (acc.cacheWrite ?? 0) + (next.cacheWrite ?? 0) : null,
  };
}

function buildUsageSlices(
  total: number,
  byModel: Record<string, number>,
  modelDetails: Record<string, TokenBreakdown> | undefined,
  unassignedLabel: string,
  providers: ProviderSummary[],
  cx: number,
  cy: number,
  r: number,
): UsageSlice[] {
  if (!Number.isFinite(total) || total <= 0) return [];
  // Aggregate raw model keys that map to the same concrete display name (e.g. legacy bare ID + prefixed wire ID),
  // and exclude any stray "Fusion" orchestrator label so each real model's consumption is shown cleanly.
  const grouped = new Map<
    string,
    { label: string; tokens: number; breakdown?: TokenBreakdown }
  >();
  for (const [rawId, n] of Object.entries(byModel)) {
    if (!Number.isFinite(n) || n <= 0) continue;
    const trimmed = rawId.trim();
    if (!trimmed || trimmed.toLowerCase() === "fusion") continue;
    const label = formatTelemetryModelName(trimmed, providers) || trimmed;
    if (label.toLowerCase() === "fusion") continue;
    const groupKey = label.toLowerCase();
    const prev = grouped.get(groupKey);
    const detail = modelDetails?.[rawId];
    if (prev) {
      prev.tokens += n;
      prev.breakdown = mergeBreakdown(prev.breakdown, detail);
    } else {
      grouped.set(groupKey, {
        label,
        tokens: n,
        breakdown: detail ? { ...detail } : undefined,
      });
    }
  }

  const entries = Array.from(grouped.entries()).sort(
    (a, b) => b[1].tokens - a[1].tokens || a[1].label.localeCompare(b[1].label),
  );
  const counted = entries.reduce((sum, [, item]) => sum + item.tokens, 0);
  const parts: Array<{
    id: string;
    label: string;
    tokens: number;
    breakdown?: TokenBreakdown;
  }> =
    counted > total
      ? []
      : entries.map(([key, item]) => ({
          id: key,
          label: item.label,
          tokens: item.tokens,
          breakdown: item.breakdown,
        }));
  const rest = total - (counted > total ? 0 : counted);
  if (rest > 0) {
    parts.push({ id: "__unassigned__", label: unassignedLabel, tokens: rest });
  }

  let angle = -Math.PI / 2;
  return parts.map((part, idx) => {
    const share = part.tokens / total;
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

    return {
      id: part.id,
      label: part.label,
      tokens: part.tokens,
      share,
      color: part.id === "__unassigned__" ? "#72777B" : SLICE_COLORS[idx % SLICE_COLORS.length],
      midAngle,
      path,
      breakdown: part.breakdown,
    };
  });
}

function formatShare(share: number): string {
  if (share > 0 && share < 0.001) return "<0.1%";
  return `${(share * 100).toFixed(1)}%`;
}

function breakdownTotal(b: TokenBreakdown): number {
  return b.input + b.output + (b.cacheWrite ?? 0) + b.cacheRead;
}

export function TelemetryBar({
  lang,
  session,
  providers = [],
  compactAt,
  compactAuto,
  compact = false,
}: TelemetryBarProps) {
  const [openTip, setOpenTip] = useState<"context" | "token" | "speed" | null>(null);
  const [pinnedTip, setPinnedTip] = useState<"context" | "token" | "speed" | null>(null);
  const [hoveredSliceId, setHoveredSliceId] = useState<string | null>(null);

  const activeTip = pinnedTip ?? openTip;

  const used = session.contextUsedTokens;
  const windowSize = session.contextWindowTokens;
  const freeTokens = Math.max(0, windowSize - used);
  const usedPct = windowSize > 0 ? Math.min(100, (used / windowSize) * 100) : 0;
  const freePct = Math.max(0, 100 - usedPct);

  const u = session.usage;
  const totalTokens = breakdownTotal(u);
  const slices = buildUsageSlices(
    totalTokens,
    u.byModel,
    u.modelDetails,
    t(lang, "telemetry.unassigned"),
    providers,
    64,
    64,
    52,
  );
  const displaySessionModel = formatTelemetryModelName(session.model, providers) || session.model;

  // Dynamically switch bottom breakdown table to hovered model slice, reverting to session total on leave!
  // Never fabricate synthetic percentages when per-model detail is unavailable.
  const hoveredSlice = hoveredSliceId ? slices.find((s) => s.id === hoveredSliceId) ?? null : null;
  const activeBreakdown: TokenBreakdown | null = hoveredSlice
    ? (hoveredSlice.breakdown ?? null)
    : u;
  const activeTotal = hoveredSlice ? hoveredSlice.tokens : totalTokens;
  const activeCacheDenom = activeBreakdown
    ? activeBreakdown.input + activeBreakdown.cacheRead + (activeBreakdown.cacheWrite ?? 0)
    : 0;
  const activeCacheHitPct =
    activeBreakdown && activeCacheDenom > 0
      ? (activeBreakdown.cacheRead / activeCacheDenom) * 100
      : null;

  const ringStroke =
    usedPct >= compactAt
      ? "var(--status-err)"
      : usedPct >= 65
        ? "#D97706"
        : "var(--accent)";

  const togglePin = (which: "context" | "token" | "speed") => {
    setPinnedTip((prev) => (prev === which ? null : which));
  };

  return (
    <div
      className="font-code relative flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 border-t pt-1.5 text-[11px] select-none"
      style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
      onMouseLeave={() => {
        setOpenTip(null);
        setHoveredSliceId(null);
      }}
    >
      {/* LEFT: Context Window Ring + Full Label */}
      <div className="relative" onMouseEnter={() => setOpenTip("context")}>
        <button
          type="button"
          onClick={() => togglePin("context")}
          aria-expanded={activeTip === "context"}
          className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-0.5 transition-colors select-none"
          style={{
            background: activeTip === "context" ? "var(--accent-tint)" : "transparent",
            color: activeTip === "context" ? "var(--text-primary)" : "var(--text-secondary)",
          }}
        >
          <svg width="15" height="15" viewBox="0 0 20 20" aria-hidden="true">
            <circle
              cx="10"
              cy="10"
              r="7.5"
              fill="none"
              stroke="var(--border-strong)"
              strokeWidth="2.3"
            />
            <circle
              cx="10"
              cy="10"
              r="7.5"
              fill="none"
              stroke={ringStroke}
              strokeWidth="2.3"
              strokeLinecap="round"
              strokeDasharray={`${Math.round((usedPct / 100) * 47.1)} 48`}
              transform="rotate(-90 10 10)"
            />
          </svg>
          <span>
            {t(lang, "telemetry.context")} {usedPct.toFixed(0)}%
          </span>
        </button>

        <AnimatePresence>
          {activeTip === "context" && (
            <motion.div
              initial={{ opacity: 0, y: 6, scale: 0.98 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, y: 6, scale: 0.98 }}
              transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
              className="absolute bottom-[calc(100%+8px)] left-0 z-40 w-[308px] rounded-[11px] border p-3.5 text-left font-sans select-none"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
                backdropFilter: "blur(18px)",
              }}
            >
              <div className="mb-1.5 flex items-center justify-between gap-2">
                <span className="shrink-0 text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {t(lang, "telemetry.context.title")}
                </span>
                <span
                  title={session.model}
                  className="font-code max-w-[180px] truncate rounded-full border px-2 py-0.5 text-[10.5px]"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border)",
                    color: "var(--accent-ink)",
                  }}
                >
                  {displaySessionModel}
                </span>
              </div>

              <p className="mb-2.5 truncate text-[11.5px] leading-snug" style={{ color: "var(--text-secondary)" }}>
                {t(lang, "telemetry.context.desc")}
              </p>

              {/* Window Usage Bar */}
              <div
                className="relative mb-2.5 h-2 w-full overflow-hidden rounded-full"
                style={{ background: "var(--bg-hover)" }}
              >
                <div
                  className="h-full rounded-full transition-all duration-300"
                  style={{ width: `${usedPct.toFixed(1)}%`, background: ringStroke }}
                />
                {compactAuto && (
                  <span
                    title={`${t(lang, "telemetry.context.compact_at")} ${compactAt}%`}
                    className="absolute top-0 bottom-0 w-[1.5px]"
                    style={{ left: `${compactAt}%`, background: "var(--text-faint)" }}
                  />
                )}
              </div>

              <dl className="font-code space-y-1.5 text-[11.5px]">
                <div className="flex items-center justify-between">
                  <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.context.window")}</dt>
                  <dd
                    data-context-window-value="true"
                    className="font-semibold"
                    title={`${windowSize.toLocaleString()} Token`}
                    style={{ color: "var(--text-primary)" }}
                  >
                    {formatCompactTokens(windowSize)}
                  </dd>
                </div>
                <div className="flex items-center justify-between">
                  <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.context.used")}</dt>
                  <dd title={`${used.toLocaleString()} Tokens`} style={{ color: "var(--text-primary)" }}>
                    {formatCompactTokens(used)} ({usedPct.toFixed(1)}%)
                  </dd>
                </div>
                <div className="flex items-center justify-between">
                  <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.context.free")}</dt>
                  <dd
                    className="font-semibold"
                    title={`${freeTokens.toLocaleString()} Tokens`}
                    style={{ color: "var(--status-ok)" }}
                  >
                    {formatCompactTokens(freeTokens)} ({freePct.toFixed(1)}%)
                  </dd>
                </div>
                <div
                  className="flex items-center justify-between border-t pt-1.5"
                  style={{ borderColor: "var(--border)" }}
                >
                  <dt style={{ color: "var(--text-faint)" }}>{t(lang, "telemetry.context.compact_at")}</dt>
                  <dd style={{ color: "var(--text-secondary)" }}>
                    {compactAuto ? `${compactAt}%` : t(lang, "telemetry.off")}
                  </dd>
                </div>
              </dl>
            </motion.div>
          )}
        </AnimatePresence>
      </div>

      {/* RIGHT: Baseline-aligned Token Compact Total + Speed TPS (zero space before TPS #21) */}
      <div className="flex flex-wrap items-baseline gap-2.5">
        <div className="relative" onMouseEnter={() => setOpenTip("token")}>
          <button
            type="button"
            onClick={() => togglePin("token")}
            aria-expanded={activeTip === "token"}
            title={`${totalTokens.toLocaleString()} Tokens`}
            className="calm-ctl inline-flex cursor-pointer items-baseline gap-1 rounded-md px-1.5 py-0.5 leading-none tabular-nums transition-colors select-none"
            style={{
              background: activeTip === "token" ? "var(--accent-tint)" : "transparent",
              color: activeTip === "token" ? "var(--text-primary)" : "var(--text-secondary)",
            }}
          >
            <span>{t(lang, "telemetry.token")}</span>
            <span className="font-medium" style={{ color: "var(--text-primary)" }}>
              {formatCompactTokens(totalTokens)}
            </span>
          </button>

          <AnimatePresence>
            {activeTip === "token" && (
              <motion.div
                initial={{ opacity: 0, y: 6, scale: 0.98 }}
                animate={{ opacity: 1, y: 0, scale: 1 }}
                exit={{ opacity: 0, y: 6, scale: 0.98 }}
                transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
                onMouseLeave={() => setHoveredSliceId(null)}
                className="absolute right-0 bottom-[calc(100%+8px)] z-40 w-[356px] rounded-[11px] border p-3.5 text-left font-sans select-none"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(18px)",
                }}
              >
                <div className="mb-2 flex min-h-[22px] items-center justify-between gap-2">
                  <span className="text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {t(lang, "telemetry.token.title")}
                  </span>
                  {hoveredSlice && (
                    <span
                      className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-semibold"
                      style={{
                        background: `${hoveredSlice.color}1F`,
                        color: hoveredSlice.color,
                      }}
                    >
                      <span
                        className="h-1.5 w-1.5 rounded-full"
                        style={{ background: hoveredSlice.color }}
                      />
                      {hoveredSlice.label}
                    </span>
                  )}
                </div>

                {/* Clean Solid Editorial Full Pie Chart (NO muddy gradients, NO center counter, hover enlarges wedge!) */}
                <div className="mb-3 flex items-center gap-3.5">
                  <svg
                    width="112"
                    height="112"
                    viewBox="0 0 128 128"
                    role="img"
                    aria-label={t(lang, "telemetry.token.pie_aria")}
                    className="shrink-0 overflow-visible"
                  >
                    {slices.length === 1 ? (
                      <circle
                        cx="64"
                        cy="64"
                        r="52"
                        fill={slices[0].color}
                        onMouseEnter={() => setHoveredSliceId(slices[0].id)}
                        onMouseLeave={() => setHoveredSliceId(null)}
                        style={{
                          cursor: "pointer",
                          transformOrigin: "64px 64px",
                          transform: hoveredSliceId === slices[0].id ? "scale(1.06)" : "scale(1)",
                          transition: "transform 180ms cubic-bezier(0.22, 1, 0.36, 1)",
                        }}
                      />
                    ) : (
                      slices.map((s) => {
                        const isHovered = hoveredSliceId === s.id;
                        const dimmed = hoveredSliceId !== null && !isHovered;
                        const popDx = isHovered ? Math.cos(s.midAngle) * 3.8 : 0;
                        const popDy = isHovered ? Math.sin(s.midAngle) * 3.8 : 0;
                        return (
                          <path
                            key={s.id}
                            d={s.path}
                            fill={s.color}
                            stroke="var(--bg-card)"
                            strokeWidth="1"
                            strokeLinejoin="round"
                            onMouseEnter={() => setHoveredSliceId(s.id)}
                            onMouseLeave={() => setHoveredSliceId(null)}
                            style={{
                              cursor: "pointer",
                              transformOrigin: "64px 64px",
                              transform: isHovered
                                ? `translate(${popDx.toFixed(2)}px, ${popDy.toFixed(2)}px) scale(1.065)`
                                : "translate(0px, 0px) scale(1)",
                              opacity: dimmed ? 0.62 : 1,
                              transition:
                                "transform 190ms cubic-bezier(0.22, 1, 0.36, 1), opacity 160ms ease-out",
                            }}
                          />
                        );
                      })
                    )}
                  </svg>

                  <ul className="min-w-0 flex-1 space-y-1 text-[11.5px]">
                    {slices.map((s) => {
                      const isHovered = hoveredSliceId === s.id;
                      return (
                        <li
                          key={s.id}
                          onMouseEnter={() => setHoveredSliceId(s.id)}
                          onMouseLeave={() => setHoveredSliceId(null)}
                          className="flex cursor-pointer items-center justify-between gap-2 rounded-[6px] px-1.5 py-1 transition-colors"
                          style={{
                            background: isHovered ? "var(--bg-hover)" : "transparent",
                          }}
                          title={`${s.label} · ${s.tokens.toLocaleString()} Tokens`}
                        >
                          <span className="flex min-w-0 items-center gap-1.5">
                            <span
                              className="h-2.5 w-2.5 shrink-0 rounded-[3px]"
                              style={{ background: s.color }}
                            />
                            <span
                              className="break-words font-medium leading-tight"
                              style={{ color: isHovered ? "var(--text-primary)" : "var(--text-body)" }}
                            >
                              {s.label}
                            </span>
                          </span>
                          <span className="font-code shrink-0 text-[11px]" style={{ color: "var(--text-secondary)" }}>
                            {formatShare(s.share)}
                          </span>
                        </li>
                      );
                    })}
                  </ul>
                </div>

                {/* Live Scope Breakdown (Shows Hovered Model Data on hover, Session Total when idle) */}
                <div
                  className="mb-1.5 flex items-center justify-between border-t pt-2 text-[10.5px] font-semibold uppercase tracking-[0.04em]"
                  style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                >
                  <span>
                    {hoveredSlice
                      ? `${hoveredSlice.label} (${formatShare(hoveredSlice.share)})`
                      : t(lang, "telemetry.token.session_scope")}
                  </span>
                </div>

                <dl className="font-code space-y-1 text-[11.5px]">
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.token.total")}</dt>
                    <dd
                      className="font-semibold"
                      title={activeTotal.toLocaleString()}
                      style={{ color: "var(--text-primary)" }}
                    >
                      {formatCompactTokens(activeTotal)}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.token.input")}</dt>
                    <dd
                      title={activeBreakdown ? activeBreakdown.input.toLocaleString() : "Unavailable"}
                      style={{ color: activeBreakdown ? "var(--text-primary)" : "var(--text-faint)" }}
                    >
                      {activeBreakdown ? formatCompactTokens(activeBreakdown.input) : "—"}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.token.output")}</dt>
                    <dd
                      title={activeBreakdown ? activeBreakdown.output.toLocaleString() : "Unavailable"}
                      style={{ color: activeBreakdown ? "var(--text-primary)" : "var(--text-faint)" }}
                    >
                      {activeBreakdown ? formatCompactTokens(activeBreakdown.output) : "—"}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.token.cache_write")}</dt>
                    <dd
                      title={
                        !activeBreakdown || activeBreakdown.cacheWrite === null
                          ? "Unknown"
                          : activeBreakdown.cacheWrite.toLocaleString()
                      }
                      style={{
                        color:
                          !activeBreakdown || activeBreakdown.cacheWrite === null
                            ? "var(--text-faint)"
                            : "var(--text-primary)",
                      }}
                    >
                      {!activeBreakdown
                        ? "—"
                        : activeBreakdown.cacheWrite === null
                          ? t(lang, "telemetry.unknown")
                          : formatCompactTokens(activeBreakdown.cacheWrite)}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.token.cache_read")}</dt>
                    <dd
                      title={activeBreakdown ? activeBreakdown.cacheRead.toLocaleString() : "Unavailable"}
                      style={{ color: activeBreakdown ? "var(--text-primary)" : "var(--text-faint)" }}
                    >
                      {activeBreakdown ? formatCompactTokens(activeBreakdown.cacheRead) : "—"}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.token.cache_hit")}</dt>
                    <dd className="font-semibold" style={{ color: "var(--status-ok)" }}>
                      {activeCacheHitPct === null ? "—" : `${activeCacheHitPct.toFixed(1)}%`}
                    </dd>
                  </div>
                </dl>
              </motion.div>
            )}
          </AnimatePresence>
        </div>

        {/* Speed: cleanly shows "Speed 68.4 TPS" */}
        <div className="relative" onMouseEnter={() => setOpenTip("speed")}>
          <button
            type="button"
            onClick={() => togglePin("speed")}
            aria-expanded={activeTip === "speed"}
            className="calm-ctl inline-flex cursor-pointer items-baseline gap-1 rounded-md px-1.5 py-0.5 leading-none tabular-nums transition-colors select-none"
            style={{
              background: activeTip === "speed" ? "var(--accent-tint)" : "transparent",
              color: "var(--accent-ink)",
            }}
          >
            {!compact && (
              <span style={{ color: "var(--text-secondary)" }}>
                {t(lang, "telemetry.speed_label")}
              </span>
            )}
            <span className="font-medium">{session.speed.tokensPerSecond.toFixed(1)}TPS</span>
          </button>

          <AnimatePresence>
            {activeTip === "speed" && (
              <motion.div
                initial={{ opacity: 0, y: 6, scale: 0.98 }}
                animate={{ opacity: 1, y: 0, scale: 1 }}
                exit={{ opacity: 0, y: 6, scale: 0.98 }}
                transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
                className="absolute right-0 bottom-[calc(100%+8px)] z-40 w-[268px] rounded-[11px] border p-3.5 text-left font-sans select-none"
                style={{
                  background: "var(--bg-card)",
                  borderColor: "var(--border-strong)",
                  boxShadow: "var(--shadow-float)",
                  backdropFilter: "blur(18px)",
                }}
              >
                <div className="mb-2 text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {t(lang, "telemetry.speed.title")}
                </div>
                <dl className="font-code space-y-1.5 text-[11.5px]">
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.speed.throughput")}</dt>
                    <dd className="font-semibold" style={{ color: "var(--accent-ink)" }}>
                      {session.speed.tokensPerSecond.toFixed(1)}TPS
                    </dd>
                  </div>
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.speed.output")}</dt>
                    <dd
                      data-speed-output-value="true"
                      title={`${session.speed.outputTokens.toLocaleString()} Token`}
                      style={{ color: "var(--text-primary)" }}
                    >
                      {formatCompactTokens(session.speed.outputTokens)} {t(lang, "telemetry.unit_tokens")}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between">
                    <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.speed.elapsed")}</dt>
                    <dd style={{ color: "var(--text-primary)" }}>
                      {session.speed.modelSeconds.toFixed(1)} {t(lang, "telemetry.unit_seconds")}
                    </dd>
                  </div>
                  {session.speed.firstTokenSeconds !== null && (
                    <div className="flex items-center justify-between">
                      <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.speed.ttft")}</dt>
                      <dd style={{ color: "var(--text-primary)" }}>
                        {session.speed.firstTokenSeconds.toFixed(1)} {t(lang, "telemetry.unit_seconds")}
                      </dd>
                    </div>
                  )}
                  {session.speed.generationTokensPerSecond !== null && (
                    <div className="flex items-center justify-between">
                      <dt style={{ color: "var(--text-secondary)" }}>{t(lang, "telemetry.speed.gen_rate")}</dt>
                      <dd style={{ color: "var(--text-primary)" }}>
                        {session.speed.generationTokensPerSecond.toFixed(1)}TPS
                      </dd>
                    </div>
                  )}
                </dl>
              </motion.div>
            )}
          </AnimatePresence>
        </div>
      </div>
    </div>
  );
}
