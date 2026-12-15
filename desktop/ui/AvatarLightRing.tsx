import { useId, useMemo, type CSSProperties } from "react";

export type AvatarRingMode = "idle" | "working" | "asking" | "error";

interface AvatarLightRingProps {
  /** Outer diameter matching the circular avatar container in pixels. */
  size: number;
  mode: AvatarRingMode;
  color: string;
  peakColor: string;
  durationSec?: number;
  /** When false (expanded org-tree view), renders a crisp static hairline border with zero animated glow halo. */
  animated?: boolean;
}

const VB = 100;
const CX = 50;
const CY = 50;
const RING_R = 48.6;

/**
 * Build a seamless closed SVG ribbon path for a tapered luminous comet arc along a circle.
 * Smoothly swells from a 0px pinpoint tail to a gleaming crest and rounds off cleanly at the nose.
 */
function buildTaperedArcPath(
  startDeg: number,
  endDeg: number,
  peakHalfWidth: number,
  steps = 44,
): { d: string; tailX: number; tailY: number; headX: number; headY: number } {
  const outer: string[] = [];
  const inner: string[] = [];
  let tailX = CX;
  let tailY = CY;
  let headX = CX;
  let headY = CY;

  for (let i = 0; i <= steps; i++) {
    const u = i / steps; // 0 = trailing tip, 1 = leading nose
    const deg = startDeg + (endDeg - startDeg) * u;
    const rad = (deg * Math.PI) / 180;
    const cos = Math.cos(rad);
    const sin = Math.sin(rad);

    // Asymmetric comet thickness profile: pinpoint 0px tail -> smooth swell -> rounded bright nose
    const crestU = 0.87;
    let profile: number;
    if (u <= crestU) {
      profile = Math.pow(u / crestU, 1.65);
    } else {
      const f = (u - crestU) / (1 - crestU);
      profile = Math.sqrt(Math.max(0, 1 - f * f));
    }
    const hw = peakHalfWidth * profile;

    const ox = CX + (RING_R + hw) * cos;
    const oy = CY + (RING_R + hw) * sin;
    const ix = CX + (RING_R - hw) * cos;
    const iy = CY + (RING_R - hw) * sin;
    outer.push(`${i === 0 ? "M" : "L"}${ox.toFixed(2)} ${oy.toFixed(2)}`);
    inner.push(`L${ix.toFixed(2)} ${iy.toFixed(2)}`);

    if (i === 0) {
      tailX = CX + RING_R * cos;
      tailY = CY + RING_R * sin;
    }
    if (i === Math.round(steps * crestU)) {
      headX = CX + RING_R * cos;
      headY = CY + RING_R * sin;
    }
  }

  inner.reverse();
  return {
    d: `${outer.join(" ")} ${inner.join(" ")} Z`,
    tailX,
    tailY,
    headX,
    headY,
  };
}

/**
 * Ultra-fine unbroken circular outer ring with a GPU-rotated variable-width tapered luminous sweep.
 * Replaces flat-width CSS border/conic-gradient rings so the rim stays slender, continuous, and tapered.
 * 纤细不断线外描边 + 变宽收尖流光弧：底座 360° 极细闭合不断线，流光从 0px 针尖平滑加粗至亮白光头。
 */
export function AvatarLightRing({
  size,
  mode,
  color,
  peakColor,
  durationSec = 2.7,
  animated = true,
}: AvatarLightRingProps) {
  const uid = useId().replace(/:/g, "");
  const active = animated && mode !== "idle";

  // Keep hairline base stroke & tapered comet proportionally delicate across Main (96px) & Sub-Agent (54px) sizes
  const scaleToPx = 100 / Math.max(40, size);
  const baseStroke = (active ? 0.85 : mode === "idle" ? 1.0 : 1.15) * scaleToPx;
  const cometPeakHW = (size >= 84 ? 0.92 : 0.82) * scaleToPx;

  const arcs = useMemo(() => {
    if (mode === "error") {
      return [
        buildTaperedArcPath(-115, 0, cometPeakHW, 36),
        buildTaperedArcPath(65, 180, cometPeakHW, 36),
      ];
    }
    return [buildTaperedArcPath(-155, 0, cometPeakHW, 48)];
  }, [mode, cometPeakHW]);

  const spinDur = mode === "error" ? "1.85s" : mode === "asking" ? "3.1s" : `${durationSec}s`;

  return (
    <svg
      width={size}
      height={size}
      viewBox={`0 0 ${VB} ${VB}`}
      aria-hidden="true"
      className="pointer-events-none absolute inset-0 z-[14] overflow-visible"
    >
      <defs>
        {arcs.map((arc, idx) => (
          <linearGradient
            key={`grad-${idx}`}
            id={`${uid}-comet-${idx}`}
            gradientUnits="userSpaceOnUse"
            x1={arc.tailX}
            y1={arc.tailY}
            x2={arc.headX}
            y2={arc.headY}
          >
            <stop offset="0%" stopColor={color} stopOpacity="0" />
            <stop offset="32%" stopColor={color} stopOpacity="0.42" />
            <stop offset="72%" stopColor={peakColor} stopOpacity="0.9" />
            <stop offset="92%" stopColor="#FFFFFF" stopOpacity="0.98" />
            <stop offset="100%" stopColor={peakColor} stopOpacity="0.82" />
          </linearGradient>
        ))}
      </defs>

      {/* Continuous unbroken 360° hairline base ring */}
      <circle
        cx={CX}
        cy={CY}
        r={RING_R}
        fill="none"
        stroke={color}
        strokeOpacity={active ? 0.42 : mode === "idle" ? 0.65 : 0.88}
        strokeWidth={baseStroke}
      />

      {/* GPU-rotated tapered variable-width luminous light-sweep */}
      {active && (
        <g
          className={`avatar-light-sweep ${mode === "asking" ? "asking" : ""}`}
          style={
            {
              transformOrigin: "50px 50px",
              ["--ring-dur" as string]: spinDur,
              filter: `drop-shadow(0 0 2px ${color})`,
            } as CSSProperties
          }
        >
          {arcs.map((arc, idx) => (
            <path key={`arc-${idx}`} d={arc.d} fill={`url(#${uid}-comet-${idx})`} />
          ))}
        </g>
      )}
    </svg>
  );
}
