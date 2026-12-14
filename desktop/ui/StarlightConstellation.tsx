import { useEffect, useRef } from "react";
import type { AgentSeat } from "../bridge/types";

interface StarlightConstellationProps {
  subAgents: AgentSeat[];
  focusedAgentId: string;
  hoveredAgentId: string | null;
  edgePerch: "none" | "left" | "right" | "bottom";
  resolvedTheme: "light" | "dark";
  reducedMotion: boolean;
  onHoverAgent: (id: string | null) => void;
  onSelectAgent: (id: string) => void;
}

interface AmbientStar {
  xPct: number;
  yPct: number;
  baseRadius: number;
  freq: number;
  phase: number;
  hueMix: number;
  vx: number;
  vy: number;
}

const AMBIENT_STARS: AmbientStar[] = [
  { xPct: 0.11, yPct: 0.16, baseRadius: 1.5, freq: 1.7, phase: 0.2, hueMix: 0.1, vx: 0.21, vy: 0.16 },
  { xPct: 0.22, yPct: 0.12, baseRadius: 1.1, freq: 2.3, phase: 1.4, hueMix: 0.5, vx: 0.18, vy: 0.24 },
  { xPct: 0.84, yPct: 0.14, baseRadius: 1.7, freq: 1.4, phase: 2.8, hueMix: 0.9, vx: 0.25, vy: 0.15 },
  { xPct: 0.91, yPct: 0.24, baseRadius: 1.2, freq: 2.6, phase: 0.9, hueMix: 0.3, vx: 0.16, vy: 0.22 },
  { xPct: 0.08, yPct: 0.34, baseRadius: 1.3, freq: 1.9, phase: 3.6, hueMix: 0.6, vx: 0.22, vy: 0.19 },
  { xPct: 0.17, yPct: 0.44, baseRadius: 1.0, freq: 2.8, phase: 4.5, hueMix: 0.0, vx: 0.15, vy: 0.26 },
  { xPct: 0.87, yPct: 0.39, baseRadius: 1.4, freq: 2.1, phase: 5.1, hueMix: 0.85, vx: 0.19, vy: 0.17 },
  { xPct: 0.93, yPct: 0.55, baseRadius: 1.1, freq: 1.6, phase: 2.2, hueMix: 0.4, vx: 0.24, vy: 0.21 },
  { xPct: 0.09, yPct: 0.58, baseRadius: 1.4, freq: 2.4, phase: 1.1, hueMix: 0.7, vx: 0.17, vy: 0.20 },
  { xPct: 0.79, yPct: 0.22, baseRadius: 1.0, freq: 3.0, phase: 3.9, hueMix: 0.2, vx: 0.26, vy: 0.14 },
  { xPct: 0.15, yPct: 0.26, baseRadius: 1.6, freq: 1.3, phase: 5.7, hueMix: 0.55, vx: 0.14, vy: 0.23 },
  { xPct: 0.88, yPct: 0.72, baseRadius: 1.2, freq: 2.0, phase: 0.5, hueMix: 0.95, vx: 0.20, vy: 0.18 },
  { xPct: 0.12, yPct: 0.74, baseRadius: 1.1, freq: 2.5, phase: 4.1, hueMix: 0.15, vx: 0.23, vy: 0.25 },
];

function lerp(a: number, b: number, t: number): number {
  return a + (b - a) * t;
}

function mixRgb(
  c1: [number, number, number],
  c2: [number, number, number],
  t: number,
): [number, number, number] {
  return [
    Math.round(lerp(c1[0], c2[0], t)),
    Math.round(lerp(c1[1], c2[1], t)),
    Math.round(lerp(c1[2], c2[2], t)),
  ];
}

function drawFourPointFlare(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  r: number,
  rgba: string,
) {
  ctx.save();
  ctx.fillStyle = rgba;
  ctx.beginPath();
  ctx.moveTo(x, y - r);
  ctx.quadraticCurveTo(x + r * 0.14, y - r * 0.14, x + r, y);
  ctx.quadraticCurveTo(x + r * 0.14, y + r * 0.14, x, y + r);
  ctx.quadraticCurveTo(x - r * 0.14, y + r * 0.14, x - r, y);
  ctx.quadraticCurveTo(x - r * 0.14, y - r * 0.14, x, y - r);
  ctx.closePath();
  ctx.fill();
  ctx.restore();
}

/**
 * Dual high-DPI <canvas> + GPU-transform Starlight & Firefly Constellation:
 * - #2: Waist-level orbit raised cleanly to cy=55.5% (with hard face protection above 44%).
 * - #14: In frame-perched mode (left/right/bottom), hides orbit tracks and releases stars into calm firefly wander.
 * - #15: In bottom perch, smoothly launches stars upward with upward gaze alignment so Iris watches the rising fireflies.
 */
export function StarlightConstellation({
  subAgents,
  focusedAgentId,
  hoveredAgentId,
  edgePerch,
  resolvedTheme,
  reducedMotion,
  onHoverAgent,
  onSelectAgent,
}: StarlightConstellationProps) {
  const hostRef = useRef<HTMLDivElement>(null);
  const backCanvasRef = useRef<HTMLCanvasElement>(null);
  const frontCanvasRef = useRef<HTMLCanvasElement>(null);
  const starBtnRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const starGlyphRefs = useRef<Record<string, SVGSVGElement | null>>({});
  const trailsRef = useRef<Record<string, Array<{ x: number; y: number; inFront: boolean }>>>({});
  const bottomFlightRef = useRef<{ active: boolean; progress: number }>({
    active: edgePerch === "bottom",
    progress: edgePerch === "bottom" ? 1 : 0,
  });
  const prevPerchRef = useRef(edgePerch);

  const stateRef = useRef({
    subAgents,
    focusedAgentId,
    hoveredAgentId,
    edgePerch,
    resolvedTheme,
    reducedMotion,
  });
  stateRef.current = {
    subAgents,
    focusedAgentId,
    hoveredAgentId,
    edgePerch,
    resolvedTheme,
    reducedMotion,
  };

  if (prevPerchRef.current !== edgePerch) {
    prevPerchRef.current = edgePerch;
    if (edgePerch === "bottom") {
      bottomFlightRef.current = { active: true, progress: 0 };
    } else {
      bottomFlightRef.current = { active: false, progress: 0 };
    }
  }

  useEffect(() => {
    const host = hostRef.current;
    const backCanvas = backCanvasRef.current;
    const frontCanvas = frontCanvasRef.current;
    if (!host || !backCanvas || !frontCanvas) return;

    let width = host.clientWidth || 440;
    let height = host.clientHeight || 340;
    let dpr = Math.min(window.devicePixelRatio || 1, 2);

    const resize = () => {
      width = Math.max(120, host.clientWidth);
      height = Math.max(120, host.clientHeight);
      dpr = Math.min(window.devicePixelRatio || 1, 2);
      for (const c of [backCanvas, frontCanvas]) {
        c.width = Math.round(width * dpr);
        c.height = Math.round(height * dpr);
      }
    };
    resize();

    const ro = new ResizeObserver(resize);
    ro.observe(host);

    let rafId = 0;
    let lastTs = performance.now();
    let elapsed = 0;
    let orbitAngle = 0.42;
    let speedFactor = 1.0;
    let fireflyBlend = edgePerch === "none" ? 0 : 1;

    // #2 Raised waist-height orbit: cy = 0.555h (right around Iris's waist & ribbons!)
    const evalOrbitPoint = (
      theta: number,
      w: number,
      h: number,
      rxScale = 1,
      ryScale = 1,
      tiltDeg = -9.5,
      cyPct = 0.555,
      radialBoost = 1,
      bobY = 0,
    ) => {
      const cx = w * 0.5;
      const cy = h * cyPct;
      const rx = w * 0.425 * rxScale * radialBoost;
      const ry = h * 0.088 * ryScale * radialBoost;
      const tilt = (tiltDeg * Math.PI) / 180;
      const rawX = rx * Math.cos(theta);
      const rawY = ry * Math.sin(theta);
      const x = cx + rawX * Math.cos(tilt) - rawY * Math.sin(tilt);
      let y = cy + rawX * Math.sin(tilt) + rawY * Math.cos(tilt) + bobY;
      const depth = Math.sin(theta);
      const inFront = depth >= 0;

      // Face protection guard strictly preserves chest/chin/face clarity
      if (inFront && Math.abs(x - cx) < w * 0.22) {
        y = Math.max(y, h * 0.46);
      }
      return { x, y, depth, inFront };
    };

    const drawTaperedRibbon = (
      ctx: CanvasRenderingContext2D,
      frontHalf: boolean,
      w: number,
      h: number,
      t: number,
      isDark: boolean,
      ribbonOpacity: number,
      cfg: {
        rxScale: number;
        ryScale: number;
        tiltDeg: number;
        cyPct: number;
        phaseShift: number;
        maxWidth: number;
        baseAlpha: number;
      },
    ) => {
      if (ribbonOpacity <= 0.02) return;
      const cBlue: [number, number, number] = isDark ? [125, 164, 248] : [37, 115, 232];
      const cLavender: [number, number, number] = isDark ? [178, 152, 250] : [132, 114, 232];
      const cEmerald: [number, number, number] = isDark ? [71, 184, 129] : [19, 138, 91];

      const steps = 112;
      ctx.lineCap = "round";

      for (let i = 0; i < steps; i++) {
        const a0 = (i / steps) * Math.PI * 2;
        const a1 = ((i + 1.15) / steps) * Math.PI * 2;
        const mid = (a0 + a1) * 0.5;
        const depth = Math.sin(mid);
        if (frontHalf ? depth < 0 : depth >= 0) continue;

        const shimmer1 = 0.5 + 0.5 * Math.sin(mid * 2 - t * 0.14 + cfg.phaseShift);
        const shimmer2 = 0.5 + 0.5 * Math.sin(mid * 3 + t * 0.08 + cfg.phaseShift * 1.7);
        const envelope = Math.pow(shimmer1, 1.35) * 0.72 + shimmer2 * 0.28;
        if (envelope < 0.08) continue;

        const undulate0 = Math.sin(a0 * 3 + t * 0.18 + cfg.phaseShift) * (h * 0.005);
        const undulate1 = Math.sin(a1 * 3 + t * 0.18 + cfg.phaseShift) * (h * 0.005);

        const p0 = evalOrbitPoint(a0, w, h, cfg.rxScale, cfg.ryScale, cfg.tiltDeg, cfg.cyPct, 1, undulate0);
        const p1 = evalOrbitPoint(a1, w, h, cfg.rxScale, cfg.ryScale, cfg.tiltDeg, cfg.cyPct, 1, undulate1);

        const hueWave = 0.5 + 0.5 * Math.sin(mid + t * 0.06 + cfg.phaseShift);
        const rgb =
          hueWave < 0.5
            ? mixRgb(cBlue, cLavender, hueWave * 2)
            : mixRgb(cLavender, cEmerald, (hueWave - 0.5) * 2);

        const depthFactor = frontHalf ? 0.65 + depth * 0.35 : 0.28 + (1 + depth) * 0.34;
        const alpha = cfg.baseAlpha * envelope * depthFactor * ribbonOpacity;
        const strokeW = 0.35 + cfg.maxWidth * Math.pow(envelope, 1.25) * (frontHalf ? 1.0 : 0.72);

        ctx.strokeStyle = `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${alpha.toFixed(3)})`;
        ctx.lineWidth = strokeW;
        ctx.beginPath();
        ctx.moveTo(p0.x, p0.y);
        ctx.lineTo(p1.x, p1.y);
        ctx.stroke();
      }
    };

    const tick = (now: number) => {
      const dt = Math.min(0.05, Math.max(0.001, (now - lastTs) / 1000));
      lastTs = now;

      const {
        subAgents: agents,
        focusedAgentId: focusId,
        hoveredAgentId: hoverId,
        edgePerch: curPerch,
        resolvedTheme: theme,
        reducedMotion: reduced,
      } = stateRef.current;
      const isDark = theme === "dark";

      const isFireflyMode = curPerch !== "none";
      fireflyBlend += ((isFireflyMode ? 1 : 0) - fireflyBlend) * Math.min(1, dt * 4.5);

      if (bottomFlightRef.current.active && bottomFlightRef.current.progress < 1) {
        bottomFlightRef.current.progress = Math.min(1, bottomFlightRef.current.progress + dt * 0.9);
      }

      const targetSpeed = reduced ? 0 : hoverId ? 0.03 : 1.0;
      speedFactor += (targetSpeed - speedFactor) * Math.min(1, dt * 3.8);

      elapsed += dt * (reduced ? 0 : 1);
      orbitAngle = (orbitAngle + dt * 0.050 * speedFactor) % (Math.PI * 2);

      const backCtx = backCanvas.getContext("2d");
      const frontCtx = frontCanvas.getContext("2d");

      if (backCtx && frontCtx) {
        backCtx.setTransform(dpr, 0, 0, dpr, 0, 0);
        frontCtx.setTransform(dpr, 0, 0, dpr, 0, 0);
        backCtx.clearRect(0, 0, width, height);
        frontCtx.clearRect(0, 0, width, height);

        // 1. Ambient outer-sky stars (gentle firefly drift in perch mode; calm twinkle in center mode)
        for (const s of AMBIENT_STARS) {
          const tw = 0.36 + 0.64 * Math.pow(0.5 + 0.5 * Math.sin(elapsed * (s.freq * 0.34) + s.phase), 2.0);
          const wanderX = fireflyBlend * Math.sin(elapsed * s.vx + s.phase) * width * 0.05;
          const wanderY =
            fireflyBlend * Math.cos(elapsed * s.vy + s.phase * 1.3) * height * 0.045 -
            (curPerch === "bottom" ? height * 0.14 * bottomFlightRef.current.progress : 0);
          const x = Math.max(12, Math.min(width - 12, s.xPct * width + wanderX));
          const y = Math.max(16, Math.min(height - 32, s.yPct * height + wanderY));
          const r = s.baseRadius * (0.78 + tw * 0.58) * (1 + fireflyBlend * 0.25);
          const cA: [number, number, number] = isDark ? [155, 186, 255] : [59, 130, 246];
          const cB: [number, number, number] = isDark ? [110, 231, 183] : [19, 138, 91];
          const rgb = mixRgb(cA, cB, s.hueMix);
          const alpha = (isDark ? 0.68 : 0.46) * tw;
          drawFourPointFlare(
            backCtx,
            x,
            y,
            r * 2.5,
            `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${alpha.toFixed(3)})`,
          );
        }

        // 2. Waistline Tapered Ribbons — fade out completely in edge-perch firefly mode (#14)
        const ribbonOpacity = Math.max(0, 1 - fireflyBlend);
        if (ribbonOpacity > 0.02) {
          const primaryRibbon = {
            rxScale: 1.0,
            ryScale: 1.0,
            tiltDeg: -9.5,
            cyPct: 0.555,
            phaseShift: 0.4,
            maxWidth: 1.85,
            baseAlpha: isDark ? 0.56 : 0.46,
          };
          const secondaryRibbon = {
            rxScale: 0.88,
            ryScale: 0.86,
            tiltDeg: 7.0,
            cyPct: 0.58,
            phaseShift: 2.7,
            maxWidth: 1.25,
            baseAlpha: isDark ? 0.34 : 0.28,
          };

          drawTaperedRibbon(backCtx, false, width, height, elapsed, isDark, ribbonOpacity, primaryRibbon);
          drawTaperedRibbon(backCtx, false, width, height, elapsed, isDark, ribbonOpacity, secondaryRibbon);
          drawTaperedRibbon(frontCtx, true, width, height, elapsed, isDark, ribbonOpacity, primaryRibbon);
          drawTaperedRibbon(frontCtx, true, width, height, elapsed, isDark, ribbonOpacity, secondaryRibbon);
        }

        // 3. Evaluate each 1:1 Sub-Agent Starburst: Smooth Blend Orbit <-> Free Firefly Wander + Upward Gaze Launch
        const count = Math.max(1, agents.length);
        agents.forEach((ag, idx) => {
          const basePhase = (idx / count) * Math.PI * 2 + 0.38;
          const theta = basePhase + orbitAngle;

          const bobFreq1 = 0.26 + idx * 0.055;
          const bobFreq2 = 0.44 + idx * 0.042;
          const bobY =
            Math.sin(elapsed * bobFreq1 + idx * 1.9) * (height * 0.016) +
            Math.cos(elapsed * bobFreq2 + idx * 3.1) * (height * 0.008);
          const radialBoost = 1 + 0.036 * Math.sin(elapsed * (0.21 + idx * 0.04) + idx * 2.4);

          const orbitPos = evalOrbitPoint(theta, width, height, 1, 1, -9.5, 0.555, radialBoost, bobY);

          // Firefly wander position (#14): spread naturally across open sky; (#15) bottom perch lifts upward into her gaze!
          const seedAnchorX =
            curPerch === "left"
              ? lerp(0.45, 0.88, idx / Math.max(1, count - 1))
              : curPerch === "right"
                ? lerp(0.12, 0.55, idx / Math.max(1, count - 1))
                : lerp(0.16, 0.84, idx / Math.max(1, count - 1));
          const flyAnchorY =
            curPerch === "bottom"
              ? 0.24 + (idx % 2) * 0.09
              : 0.25 + (idx % 3) * 0.14;

          // Subtle upward flutter impulse when entering bottom mode (#15)
          const p = bottomFlightRef.current.progress;
          const surge = curPerch === "bottom" ? Math.sin(Math.min(1, p) * Math.PI) * 0.08 + p * 0.07 : 0;

          const fx =
            width * seedAnchorX +
            Math.sin(elapsed * (0.24 + idx * 0.07) + idx * 2.1) * (width * 0.09) +
            Math.cos(elapsed * (0.14 + idx * 0.04) + idx) * (width * 0.04);
          const fy =
            height * (flyAnchorY - surge) +
            Math.cos(elapsed * (0.28 + idx * 0.06) + idx * 1.7) * (height * 0.055) +
            Math.sin(elapsed * (0.17 + idx * 0.05) + idx * 3.2) * (height * 0.03);

          const x = lerp(orbitPos.x, Math.max(26, Math.min(width - 26, fx)), fireflyBlend);
          const y = lerp(orbitPos.y, Math.max(36, Math.min(height - 62, fy)), fireflyBlend);
          const inFront = fireflyBlend > 0.5 ? true : orbitPos.inFront;
          const depth01 = fireflyBlend > 0.5 ? 0.72 + 0.24 * Math.sin(elapsed * 0.4 + idx) : (orbitPos.depth + 1) * 0.5;

          const selected = ag.id === focusId;
          const hovered = ag.id === hoverId;
          const active = ag.status === "active" || ag.status === "running";

          const twWave = 0.5 + 0.5 * Math.sin(elapsed * (0.78 + idx * 0.14) + idx * 1.65);
          const glint = Math.pow(Math.max(0, Math.sin(elapsed * (0.42 + idx * 0.09) + idx * 4.3)), 10);
          const twinkleScale = 0.86 + twWave * 0.24 + glint * 0.22;
          const depthScale = 0.68 + depth01 * 0.50;
          const finalScale =
            selected || hovered
              ? Math.max(depthScale, 1.06) * (0.95 + twWave * 0.10)
              : depthScale * twinkleScale;

          const baseOpacity = 0.50 + depth01 * 0.48;
          const finalOpacity =
            selected || hovered ? 1 : Math.min(1, baseOpacity * (0.80 + twWave * 0.20 + glint * 0.18));

          // Record recent smooth trail for silky comet / firefly wake!
          const trail = trailsRef.current[ag.id] ?? [];
          trail.unshift({ x, y, inFront });
          if (trail.length > 20) trail.length = 20;
          trailsRef.current[ag.id] = trail;

          const rgb: [number, number, number] =
            ag.group === "verifiers"
              ? isDark
                ? [71, 184, 129]
                : [19, 138, 91]
              : isDark
                ? [125, 164, 248]
                : [26, 115, 232];
          const pearl: [number, number, number] = isDark ? [242, 247, 255] : [255, 255, 255];

          for (let s = 1; s < trail.length; s++) {
            const p0 = trail[s - 1];
            const p1 = trail[s];
            const frac = s / trail.length;
            const fade = Math.pow(1 - frac, 1.85);
            const c = mixRgb(pearl, rgb, Math.min(1, frac * 1.6));
            const targetCtx = p1.inFront ? frontCtx : backCtx;
            const tailAlpha = fade * (selected ? 0.78 : active ? 0.60 : 0.40) * (p1.inFront ? 1 : 0.55);
            targetCtx.strokeStyle = `rgba(${c[0]}, ${c[1]}, ${c[2]}, ${tailAlpha.toFixed(3)})`;
            targetCtx.lineWidth = Math.max(0.3, (selected ? 2.4 : 1.9) * fade * (0.7 + depth01 * 0.45));
            targetCtx.lineCap = "round";
            targetCtx.beginPath();
            targetCtx.moveTo(p0.x, p0.y);
            targetCtx.lineTo(p1.x, p1.y);
            targetCtx.stroke();
          }

          const btn = starBtnRefs.current[ag.id];
          if (btn) {
            btn.style.transform = `translate3d(${x.toFixed(2)}px, ${y.toFixed(2)}px, 0) translate(-50%, -50%) scale(${finalScale.toFixed(3)})`;
            btn.style.opacity = finalOpacity.toFixed(3);
            btn.style.zIndex = inFront ? "4" : "1";
          }

          const glyph = starGlyphRefs.current[ag.id];
          if (glyph) {
            const rotDeg = Math.sin(elapsed * (0.36 + idx * 0.07) + idx * 2.1) * 11 + glint * 12;
            const glowPx = (selected ? 9.5 : active ? 6.8 : 4.5) + twWave * 3.6 + glint * 5;
            const hex =
              ag.group === "verifiers"
                ? isDark
                  ? "#47B881"
                  : "#138A5B"
                : isDark
                  ? "#7DA4F8"
                  : "#1A73E8";
            glyph.style.transform = `rotate(${rotDeg.toFixed(1)}deg) scale(${(0.94 + twWave * 0.12 + glint * 0.18).toFixed(3)})`;
            glyph.style.filter = `drop-shadow(0 0 ${glowPx.toFixed(1)}px ${hex})`;
          }
        });
      }

      rafId = requestAnimationFrame(tick);
    };

    rafId = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(rafId);
      ro.disconnect();
    };
  }, [edgePerch]);

  return (
    <div ref={hostRef} className="pointer-events-none absolute inset-0 overflow-hidden">
      <canvas
        ref={backCanvasRef}
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 z-[1] h-full w-full"
      />
      <canvas
        ref={frontCanvasRef}
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 z-[3] h-full w-full"
      />

      {subAgents.map((ag) => {
        const selected = ag.id === focusedAgentId;
        const hovered = ag.id === hoveredAgentId;
        const active = ag.status === "active" || ag.status === "running";
        const starColor =
          ag.group === "verifiers"
            ? resolvedTheme === "dark"
              ? "#47B881"
              : "#138A5B"
            : resolvedTheme === "dark"
              ? "#7DA4F8"
              : "#1A73E8";
        const starSize = selected ? 34 : active ? 29 : 25;

        return (
          <button
            key={ag.id}
            ref={(el) => {
              starBtnRefs.current[ag.id] = el;
            }}
            type="button"
            onMouseEnter={() => onHoverAgent(ag.id)}
            onMouseLeave={() => onHoverAgent(null)}
            onClick={() => onSelectAgent(ag.id)}
            title={`${ag.name} · ${ag.activity}`}
            className="pointer-events-auto absolute top-0 left-0 flex cursor-pointer items-center gap-1 will-change-transform focus:outline-none"
            style={{ transform: "translate3d(50%, 55%, 0) translate(-50%, -50%)" }}
          >
            <svg
              ref={(el) => {
                starGlyphRefs.current[ag.id] = el;
              }}
              width={starSize}
              height={starSize}
              viewBox="0 0 36 36"
              fill="none"
              aria-hidden="true"
              className="will-change-transform"
            >
              <circle
                cx="18"
                cy="18"
                r={selected ? 14 : active ? 11.5 : 9.5}
                fill={starColor}
                fillOpacity={selected ? 0.24 : active ? 0.16 : 0.11}
                stroke={starColor}
                strokeOpacity={selected ? 0.68 : active ? 0.36 : 0.22}
                strokeWidth="1"
              />
              <path
                d="M18 7.5L19.6 16.4L28.5 18L19.6 19.6L18 28.5L16.4 19.6L7.5 18L16.4 16.4L18 7.5Z"
                fill={starColor}
                fillOpacity="0.46"
                transform="rotate(45 18 18)"
              />
              <path
                d="M18 1.2L20.6 14.8L34.8 18L20.6 21.2L18 34.8L15.4 21.2L1.2 18L15.4 14.8L18 1.2Z"
                fill={starColor}
              />
              <path
                d="M18 8.2L19.7 16.3L27.8 18L19.7 19.7L18 27.8L16.3 19.7L8.2 18L16.3 16.3L18 8.2Z"
                fill="#FFFFFF"
              />
            </svg>
            <span
              className="font-code rounded-full border px-1.5 py-0.5 text-[10px] leading-none font-semibold whitespace-nowrap"
              style={{
                background: selected ? starColor : "var(--stage-dock)",
                borderColor: selected ? starColor : "var(--border-strong)",
                color: selected ? "#ffffff" : "var(--text-primary)",
                boxShadow: selected ? `0 0 10px ${starColor}` : "var(--shadow-card)",
                backdropFilter: "blur(8px)",
              }}
            >
              {hovered || selected ? ag.name : ag.shortCode}
            </span>
          </button>
        );
      })}
    </div>
  );
}
