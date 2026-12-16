// Compact K / M / B token formatter for crisp telemetry without raw 6-digit noise.

export function formatCompactTokens(value: number): string {
  if (!Number.isFinite(value)) return "0";
  const abs = Math.abs(value);
  const sign = value < 0 ? "-" : "";
  const trimZero = (n: string) => (n.endsWith(".0") ? n.slice(0, -2) : n);
  if (abs >= 1_000_000_000) {
    return `${sign}${trimZero((abs / 1_000_000_000).toFixed(abs >= 10_000_000_000 ? 1 : 2))}B`;
  }
  if (abs >= 1_000_000) {
    return `${sign}${trimZero((abs / 1_000_000).toFixed(abs >= 10_000_000 ? 1 : 2))}M`;
  }
  if (abs >= 1_000) {
    return `${sign}${trimZero((abs / 1_000).toFixed(abs >= 100_000 ? 0 : 1))}K`;
  }
  return `${sign}${Math.round(abs)}`;
}
