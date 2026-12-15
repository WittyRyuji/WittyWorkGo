import { useEffect, useRef, type ReactNode } from "react";
import { AnimatePresence, motion } from "motion/react";

export type OrbitStarShape = "star5" | "orb" | "star6" | "star4";

export interface OrbitSatelliteSpec {
  id: string;
  color: string;
  active: boolean;
  alert?: "asking" | "error";
  shape?: OrbitStarShape;
}

interface IrisDepthOrbitProps {
  /** Whether the 3D tilted orbital ring is visible (collapsed solo Iris mode). */
  visible: boolean;
  /** Portrait circular outer diameter in pixels (used to size the 3D orbit & illumination clip). */
  portraitSize: number;
  isDark: boolean;
  satellites: OrbitSatelliteSpec[];
  /** Iris's stationary circular portrait sandwiched between Back Plane (z-0), Lighting Plane (z-15), and Front Plane (z-20). */
  children: ReactNode;
}

interface ProjectedPoint {
  x: number;
  y: number;
  depth: number; // -1 (farthest behind Iris) .. +1 (closest in front of Iris)
  scale: number; // true perspective foreshortening factor
}

interface RGB {
  r: number;
  g: number;
  b: number;
}

const STAGE_SIZE = 264;
const CENTER = STAGE_SIZE / 2;
const CAM_Z = 250;

// Single clean 3D Saturn-like starlight ring with live axial precession rocking & elevation nutation
const ORBIT_R = 88;
const ORBIT_ELEV_BASE_RAD = (19.5 * Math.PI) / 180;
const ORBIT_ROLL_BASE_RAD = (-8 * Math.PI) / 180;

const SHAPE_CYCLE: OrbitStarShape[] = ["star5", "orb", "star6", "star4"];

function parseHexRGB(hex: string): RGB {
  const clean = hex.replace("#", "").trim();
  if (clean.length === 3) {
    return {
      r: parseInt(clean[0] + clean[0], 16) || 96,
      g: parseInt(clean[1] + clean[1], 16) || 165,
      b: parseInt(clean[2] + clean[2], 16) || 250,
    };
  }
  if (clean.length >= 6) {
    return {
      r: parseInt(clean.slice(0, 2), 16) || 96,
      g: parseInt(clean.slice(2, 4), 16) || 165,
      b: parseInt(clean.slice(4, 6), 16) || 250,
    };
  }
  return { r: 96, g: 165, b: 250 };
}

function rgba(c: RGB, a: number): string {
  return `rgba(${c.r}, ${c.g}, ${c.b}, ${Math.max(0, Math.min(1, a)).toFixed(3)})`;
}

function mixWithWhite(c: RGB, amount: number): RGB {
  return {
    r: Math.round(c.r + (255 - c.r) * amount),
    g: Math.round(c.g + (255 - c.g) * amount),
    b: Math.round(c.b + (255 - c.b) * amount),
  };
}

/**
 * Push a base accent RGB toward higher luminous energy without washing it out to flat white.
 * Gives starlight bloom vibrant neon presence on both Light and Dark canvases.
 */
function boostLuminance(c: RGB, factor = 1.24): RGB {
  const maxC = Math.max(c.r, c.g, c.b, 1);
  const scale = Math.min(255 / maxC, factor);
  return {
    r: Math.min(255, Math.round(c.r * scale + 18)),
    g: Math.min(255, Math.round(c.g * scale + 24)),
    b: Math.min(255, Math.round(c.b * scale + 22)),
  };
}

/**
 * Smooth C1 continuous atmospheric depth visibility across depth ∈ [-1, +1].
 * Strictly continuous through depth = 0 (semi-major axis) -> zero brightness flash.
 */
function continuousDepthAlpha(depth: number, minAlpha: number, maxAlpha: number): number {
  const t = Math.max(0, Math.min(1, (depth + 1) / 2));
  const eased = t * t * (3 - 2 * t);
  return minAlpha + (maxAlpha - minAlpha) * eased;
}

function projectOrbitPoint(
  theta: number,
  elevRad: number,
  rollRad: number,
  radius = ORBIT_R,
): ProjectedPoint {
  const x0 = radius * Math.cos(theta);
  const z0 = radius * Math.sin(theta); // > 0 = near/front, < 0 = far/back
  const y1 = z0 * Math.sin(elevRad);
  const z1 = z0 * Math.cos(elevRad);
  const p = CAM_Z / (CAM_Z - z1);
  const xp = x0 * p;
  const yp = y1 * p;

  const cosR = Math.cos(rollRad);
  const sinR = Math.sin(rollRad);
  return {
    x: CENTER + (xp * cosR - yp * sinR),
    y: CENTER + (xp * sinR + yp * cosR),
    depth: Math.sin(theta),
    scale: p,
  };
}

function traceVariableRibbon(
  ctx: CanvasRenderingContext2D,
  pts: ProjectedPoint[],
  halfWidthAt: (pt: ProjectedPoint, idx: number) => number,
) {
  if (pts.length < 2) return;
  const leftX: number[] = [];
  const leftY: number[] = [];
  const rightX: number[] = [];
  const rightY: number[] = [];

  for (let i = 0; i < pts.length; i++) {
    const prev = pts[Math.max(0, i - 1)];
    const next = pts[Math.min(pts.length - 1, i + 1)];
    const dx = next.x - prev.x;
    const dy = next.y - prev.y;
    const len = Math.hypot(dx, dy) || 1;
    const nx = -dy / len;
    const ny = dx / len;
    const hw = halfWidthAt(pts[i], i);
    leftX.push(pts[i].x + nx * hw);
    leftY.push(pts[i].y + ny * hw);
    rightX.push(pts[i].x - nx * hw);
    rightY.push(pts[i].y - ny * hw);
  }

  ctx.beginPath();
  ctx.moveTo(leftX[0], leftY[0]);
  for (let i = 1; i < pts.length; i++) {
    ctx.lineTo(leftX[i], leftY[i]);
  }
  for (let i = pts.length - 1; i >= 0; i--) {
    ctx.lineTo(rightX[i], rightY[i]);
  }
  ctx.closePath();
}

function sampleArc(
  startTheta: number,
  endTheta: number,
  steps: number,
  elevRad: number,
  rollRad: number,
  radius = ORBIT_R,
): ProjectedPoint[] {
  const out: ProjectedPoint[] = [];
  for (let i = 0; i <= steps; i++) {
    const t = startTheta + ((endTheta - startTheta) * i) / steps;
    out.push(projectOrbitPoint(t, elevRad, rollRad, radius));
  }
  return out;
}

/**
 * Slender solid perspective-tapered 3D orbital curve (zero hollow centerline).
 */
function drawPerspectiveTrack(
  ctx: CanvasRenderingContext2D,
  isFront: boolean,
  elevRad: number,
  rollRad: number,
  baseRGB: RGB,
  isDark: boolean,
) {
  const pts = isFront
    ? sampleArc(0, Math.PI, 72, elevRad, rollRad)
    : sampleArc(Math.PI, Math.PI * 2, 64, elevRad, rollRad);
  const pStart = pts[0];
  const pMid = pts[Math.floor(pts.length / 2)];
  const pEnd = pts[pts.length - 1];

  const wingHW = 0.125;
  const wingAlpha = isDark ? 0.3 : 0.24;

  traceVariableRibbon(ctx, pts, (pt) => {
    if (isFront) {
      const crest = Math.max(0, pt.depth);
      return wingHW + Math.pow(crest, 1.3) * (0.31 - wingHW);
    }
    const far = Math.max(0, -pt.depth);
    return wingHW - Math.pow(far, 0.85) * (wingHW - 0.07);
  });

  if (isFront) {
    const grad = ctx.createLinearGradient(pStart.x, pStart.y, pEnd.x, pEnd.y);
    const crestColor = isDark ? mixWithWhite(baseRGB, 0.32) : baseRGB;
    const peakAlpha = isDark ? 0.8 : 0.66;
    grad.addColorStop(0, rgba(baseRGB, wingAlpha));
    grad.addColorStop(0.28, rgba(baseRGB, (wingAlpha + peakAlpha) * 0.56));
    grad.addColorStop(0.5, rgba(crestColor, peakAlpha));
    grad.addColorStop(0.72, rgba(baseRGB, (wingAlpha + peakAlpha) * 0.56));
    grad.addColorStop(1, rgba(baseRGB, wingAlpha));
    ctx.fillStyle = grad;
    ctx.fill();
  } else {
    const wingDist = Math.max(10, Math.hypot(pStart.x - pMid.x, pStart.y - pMid.y));
    const rearGrad = ctx.createRadialGradient(pMid.x, pMid.y, 4, pMid.x, pMid.y, wingDist);
    const rearAlpha = isDark ? 0.12 : 0.1;
    rearGrad.addColorStop(0, rgba(baseRGB, rearAlpha));
    rearGrad.addColorStop(1, rgba(baseRGB, wingAlpha));
    ctx.fillStyle = rearGrad;
    ctx.fill();
  }
}

/**
 * Slender pinpoint-tapered gradient comet tail following the live rocking 3D orbit.
 */
function drawCometTail(
  ctx: CanvasRenderingContext2D,
  theta: number,
  tailLen: number,
  elevRad: number,
  rollRad: number,
  wantFront: boolean,
  colorRGB: RGB,
  isDark: boolean,
  active: boolean,
  pulse: number,
) {
  const totalSteps = 36;
  const fullPts = sampleArc(theta - tailLen, theta, totalSteps, elevRad, rollRad);

  const slice: { pt: ProjectedPoint; u: number }[] = [];
  for (let i = 0; i < fullPts.length; i++) {
    const cur = fullPts[i];
    const uCur = i / totalSteps;
    const curFront = cur.depth >= 0;

    if (i > 0) {
      const prev = fullPts[i - 1];
      const uPrev = (i - 1) / totalSteps;
      const prevFront = prev.depth >= 0;
      if (prevFront !== curFront) {
        const denom = cur.depth - prev.depth;
        const f = Math.abs(denom) > 1e-6 ? -prev.depth / denom : 0.5;
        const crossPt: ProjectedPoint = {
          x: prev.x + (cur.x - prev.x) * f,
          y: prev.y + (cur.y - prev.y) * f,
          depth: 0,
          scale: prev.scale + (cur.scale - prev.scale) * f,
        };
        slice.push({ pt: crossPt, u: uPrev + (uCur - uPrev) * f });
      }
    }

    if (curFront === wantFront) {
      slice.push({ pt: cur, u: uCur });
    }
  }
  if (slice.length < 2) return;

  const pts = slice.map((s) => s.pt);
  const globalTip = fullPts[0];
  const globalHead = fullPts[fullPts.length - 1];
  const headDepthNorm = (globalHead.depth + 1) / 2;
  const depthScale = 0.58 + headDepthNorm * 0.68;
  const depthAlpha = continuousDepthAlpha(globalHead.depth, 0.36, 0.96);
  const intensity = 0.8 + 0.2 * pulse;

  // Slender tapered luminous trail with smooth 0% -> rich color fade (zero hollow white center)
  traceVariableRibbon(ctx, pts, (_pt, idx) => {
    const u = slice[idx].u;
    const maxHW = (active ? 1.05 : 0.62) * depthScale * (0.9 + 0.16 * pulse);
    return Math.pow(u, 1.85) * maxHW;
  });
  const neonRGB = boostLuminance(colorRGB, 1.25);
  const coreGrad = ctx.createLinearGradient(globalTip.x, globalTip.y, globalHead.x, globalHead.y);
  const midTint = isDark ? mixWithWhite(neonRGB, 0.3) : neonRGB;
  const headTint = isDark ? mixWithWhite(neonRGB, 0.5) : mixWithWhite(neonRGB, 0.18);
  coreGrad.addColorStop(0, rgba(colorRGB, 0));
  coreGrad.addColorStop(0.28, rgba(colorRGB, 0.2 * depthAlpha * intensity));
  coreGrad.addColorStop(0.7, rgba(midTint, 0.72 * depthAlpha * intensity));
  coreGrad.addColorStop(1, rgba(headTint, 0.96 * depthAlpha * intensity));

  ctx.save();
  if (active) {
    // Soft outer glowing halo around the comet tail
    ctx.shadowColor = rgba(neonRGB, (isDark ? 0.85 : 0.68) * depthAlpha);
    ctx.shadowBlur = 7.5 * depthScale;
  }
  ctx.fillStyle = coreGrad;
  ctx.fill();
  ctx.restore();
}

/**
 * Cast local colored starlight glow onto the orbital arc immediately beneath a passing star.
 */
function drawLocalTrackGlow(
  ctx: CanvasRenderingContext2D,
  theta: number,
  elevRad: number,
  rollRad: number,
  wantFront: boolean,
  colorRGB: RGB,
  isDark: boolean,
  pulse: number,
) {
  const span = 0.24;
  const steps = 16;
  const fullPts = sampleArc(theta - span, theta + span, steps, elevRad, rollRad);
  const slice: { pt: ProjectedPoint; u: number }[] = [];
  for (let i = 0; i < fullPts.length; i++) {
    if ((fullPts[i].depth >= 0) === wantFront) {
      slice.push({ pt: fullPts[i], u: i / steps });
    }
  }
  if (slice.length < 2) return;

  const pts = slice.map((s) => s.pt);
  const p0 = fullPts[0];
  const p1 = fullPts[fullPts.length - 1];
  const midPt = fullPts[Math.floor(fullPts.length / 2)];
  const depthAlpha = continuousDepthAlpha(midPt.depth, 0.28, 0.95);
  const neon = boostLuminance(colorRGB, 1.3);

  traceVariableRibbon(ctx, pts, (_pt, idx) => {
    const bell = Math.sin(slice[idx].u * Math.PI); // 0 at both ends -> 1 right under star
    return bell * (0.9 + 0.4 * pulse);
  });
  const grad = ctx.createLinearGradient(p0.x, p0.y, p1.x, p1.y);
  const peakA = (isDark ? 0.62 : 0.46) * depthAlpha * (0.75 + 0.25 * pulse);
  grad.addColorStop(0, rgba(neon, 0));
  grad.addColorStop(0.5, rgba(neon, peakA));
  grad.addColorStop(1, rgba(neon, 0));
  ctx.fillStyle = grad;
  ctx.fill();
}

/**
 * Trace exact solid star geometry (for both crisp jewel fill AND contour-matched glow).
 */
function traceStarPath(
  ctx: CanvasRenderingContext2D,
  shape: OrbitStarShape,
  r: number,
  spinRad: number,
) {
  ctx.beginPath();
  if (shape === "orb") {
    ctx.arc(0, 0, r * 0.4, 0, Math.PI * 2);
    return;
  }
  if (shape === "star5") {
    const innerR = r * 0.42;
    for (let i = 0; i < 10; i++) {
      const a = spinRad - Math.PI / 2 + (i * Math.PI) / 5;
      const rad = i % 2 === 0 ? r : innerR;
      const px = Math.cos(a) * rad;
      const py = Math.sin(a) * rad;
      if (i === 0) ctx.moveTo(px, py);
      else ctx.lineTo(px, py);
    }
    ctx.closePath();
    return;
  }
  if (shape === "star6") {
    const midR = r * 0.78;
    const innerR = r * 0.3;
    for (let i = 0; i < 12; i++) {
      const a = spinRad - Math.PI / 2 + (i * Math.PI) / 6;
      const rad = i % 2 === 1 ? innerR : i % 4 === 0 ? r : midR;
      const px = Math.cos(a) * rad;
      const py = Math.sin(a) * rad;
      if (i === 0) ctx.moveTo(px, py);
      else ctx.lineTo(px, py);
    }
    ctx.closePath();
    return;
  }
  // Slender solid concave 4-point star
  const rx = r * 0.82;
  const ry = r * 1.12;
  const waist = Math.max(0.55, r * 0.14);
  const cos = Math.cos(spinRad);
  const sin = Math.sin(spinRad);
  const rot = (x: number, y: number): [number, number] => [x * cos - y * sin, x * sin + y * cos];
  const [t0x, t0y] = rot(0, -ry);
  const [c1x, c1y] = rot(waist, -waist);
  const [t1x, t1y] = rot(rx, 0);
  const [c2x, c2y] = rot(waist, waist);
  const [t2x, t2y] = rot(0, ry);
  const [c3x, c3y] = rot(-waist, waist);
  const [t3x, t3y] = rot(-rx, 0);
  const [c4x, c4y] = rot(-waist, -waist);
  ctx.moveTo(t0x, t0y);
  ctx.quadraticCurveTo(c1x, c1y, t1x, t1y);
  ctx.quadraticCurveTo(c2x, c2y, t2x, t2y);
  ctx.quadraticCurveTo(c3x, c3y, t3x, t3y);
  ctx.quadraticCurveTo(c4x, c4y, t0x, t0y);
  ctx.closePath();
}

/**
 * Draw 100% solid, gently self-rotating, breathing celestial stars with physically-calibrated
 * multi-tier optical Bloom/Glow (unmistakably radiant at 100% zoom on BOTH Light & Dark modes,
 * ZERO harsh round-sticker edge, ZERO white hollow center dot!).
 */
function drawCelestialStar(
  ctx: CanvasRenderingContext2D,
  shape: OrbitStarShape,
  x: number,
  y: number,
  depthScale: number,
  pulse: number, // 0..1 smooth breathing wave
  spinRad: number,
  colorRGB: RGB,
  isDark: boolean,
  active: boolean,
  alpha: number,
) {
  ctx.save();
  ctx.translate(x, y);

  // Restrained, graceful breathing pulse (orb stays delicately capped; pointed stars breathe subtly)
  const breatheScale = shape === "orb" ? 0.84 + pulse * 0.22 : 0.82 + pulse * 0.3;
  const s = depthScale * breatheScale;
  const baseR = (active ? 6.0 : 4.5) * s;

  const neonRGB = boostLuminance(colorRGB, 1.28);
  const brightEdge = mixWithWhite(neonRGB, isDark ? 0.48 : 0.26);
  const glowPulse = 0.72 + 0.46 * pulse; // bloom visibly breathes brighter & wider!

  // TIER 1: True exponential inverse-square outer optical bloom (0.02 at 76% -> zero hard circular rim, vivid center radiance!)
  const bloomR = (active ? (shape === "orb" ? 21 : 25) : 14) * depthScale * (0.86 + 0.26 * pulse);
  const expBloom = ctx.createRadialGradient(0, 0, baseR * 0.15, 0, 0, bloomR);
  const peakBloom = Math.min(0.95, (isDark ? 0.82 : 0.62) * alpha * glowPulse);
  expBloom.addColorStop(0, rgba(brightEdge, peakBloom));
  expBloom.addColorStop(0.16, rgba(neonRGB, peakBloom * 0.72));
  expBloom.addColorStop(0.34, rgba(neonRGB, peakBloom * 0.36));
  expBloom.addColorStop(0.56, rgba(colorRGB, peakBloom * 0.13));
  expBloom.addColorStop(0.78, rgba(colorRGB, peakBloom * 0.032));
  expBloom.addColorStop(1, rgba(colorRGB, 0));
  ctx.fillStyle = expBloom;
  ctx.beginPath();
  ctx.arc(0, 0, bloomR, 0, Math.PI * 2);
  ctx.fill();

  // TIER 2: Contour-conforming neon corona (hugs the exact 5-point / 6-point / 4-point / orb silhouette!)
  ctx.save();
  traceStarPath(ctx, shape, baseR * (1.36 + 0.12 * pulse), spinRad);
  ctx.fillStyle = rgba(neonRGB, (isDark ? 0.44 : 0.32) * alpha * glowPulse);
  ctx.shadowColor = rgba(neonRGB, (isDark ? 0.95 : 0.85) * alpha);
  ctx.shadowBlur = (active ? 7.5 : 4.5) * depthScale;
  ctx.fill();

  traceStarPath(ctx, shape, baseR * (1.16 + 0.06 * pulse), spinRad);
  ctx.fillStyle = rgba(brightEdge, (isDark ? 0.68 : 0.52) * alpha * glowPulse);
  ctx.shadowBlur = (active ? 4.0 : 2.5) * depthScale;
  ctx.fill();
  ctx.restore();

  // TIER 3: Crisp luminous optical diffraction glints on active stars (breathing light needles!)
  if (active) {
    const streakLen = baseR * (shape === "orb" ? 1.85 + 0.55 * pulse : 2.15 + 0.75 * pulse);
    const streakAlpha = (isDark ? 0.78 : 0.64) * alpha * (0.65 + 0.35 * pulse);
    const drawAnamorphicRay = (len: number, thickness: number, angleRad: number) => {
      ctx.save();
      ctx.rotate(angleRad);
      const grad = ctx.createLinearGradient(-len, 0, len, 0);
      grad.addColorStop(0, rgba(neonRGB, 0));
      grad.addColorStop(0.28, rgba(neonRGB, streakAlpha * 0.48));
      grad.addColorStop(0.5, rgba(brightEdge, streakAlpha));
      grad.addColorStop(0.72, rgba(neonRGB, streakAlpha * 0.48));
      grad.addColorStop(1, rgba(neonRGB, 0));
      ctx.fillStyle = grad;
      ctx.beginPath();
      ctx.moveTo(-len, 0);
      ctx.quadraticCurveTo(0, -thickness, len, 0);
      ctx.quadraticCurveTo(0, thickness, -len, 0);
      ctx.closePath();
      ctx.fill();
      ctx.restore();
    };
    drawAnamorphicRay(streakLen, Math.max(0.6, baseR * 0.11), 0);
    if (shape !== "orb") {
      drawAnamorphicRay(streakLen * 0.68, Math.max(0.48, baseR * 0.09), Math.PI / 2);
    }
  }

  // TIER 4: 100% SOLID energized luminous star body (NO white hole, NO highlight dot on orb!)
  ctx.save();
  traceStarPath(ctx, shape, baseR, spinRad);
  if (shape === "orb") {
    // Pure, completely uniform solid luminous emerald/jewel orb — zero specular dot!
    ctx.fillStyle = rgba(isDark ? mixWithWhite(neonRGB, 0.28) : neonRGB, alpha);
  } else {
    const solidGrad = ctx.createRadialGradient(0, 0, 0, 0, 0, baseR * 1.05);
    if (isDark) {
      solidGrad.addColorStop(0, rgba(mixWithWhite(neonRGB, 0.52), alpha));
      solidGrad.addColorStop(0.55, rgba(neonRGB, alpha));
      solidGrad.addColorStop(1, rgba(colorRGB, alpha * 0.96));
    } else {
      solidGrad.addColorStop(0, rgba(mixWithWhite(neonRGB, 0.24), alpha));
      solidGrad.addColorStop(0.55, rgba(neonRGB, alpha));
      solidGrad.addColorStop(1, rgba(colorRGB, alpha * 0.96));
    }
    ctx.fillStyle = solidGrad;
  }
  ctx.shadowColor = rgba(brightEdge, (isDark ? 0.95 : 0.85) * alpha);
  ctx.shadowBlur = 4.5 * depthScale;
  ctx.fill();
  ctx.restore();

  ctx.restore();
}

/**
 * Pure volumetric directional starlight gradient softly illuminating Iris's hair & shoulders.
 * ZERO harsh painted inner ring stroke — strictly smooth exponential photographic light falloff.
 */
function drawPortraitIllumination(
  ctx: CanvasRenderingContext2D,
  lightSize: number,
  satStates: Array<{
    pt: ProjectedPoint;
    rgb: RGB;
    active: boolean;
    pulse: number;
  }>,
  isDark: boolean,
) {
  const half = lightSize / 2;
  const r = half;
  ctx.clearRect(0, 0, lightSize, lightSize);

  ctx.save();
  ctx.beginPath();
  ctx.arc(half, half, r, 0, Math.PI * 2);
  ctx.clip();
  ctx.globalCompositeOperation = "lighter";

  for (const { pt, rgb, active, pulse } of satStates) {
    if (!active) continue;
    const dx = pt.x - CENTER;
    const dy = pt.y - CENTER;
    const dist = Math.hypot(dx, dy) || 1;
    const angle = Math.atan2(dy, dx);

    const depthWeight = continuousDepthAlpha(pt.depth, 0.24, 1.0);
    const proximity = Math.max(0.42, Math.min(1.18, (r * 1.75) / Math.max(r * 0.72, dist)));
    const strength = depthWeight * proximity * (0.8 + 0.25 * pulse);

    // Anchor directional light softly outside/at the facing edge for natural photographic falloff
    const anchorDist = Math.min(dist, r * 1.12);
    const lx = half + Math.cos(angle) * anchorDist;
    const ly = half + Math.sin(angle) * anchorDist;

    const neonRGB = boostLuminance(rgb, 1.24);
    const softTint = mixWithWhite(neonRGB, isDark ? 0.35 : 0.22);

    // Pure exponential volumetric radial light falloff (ZERO hard inner border line!)
    const spillR = r * 1.38;
    const spillGrad = ctx.createRadialGradient(lx, ly, 0, lx, ly, spillR);
    const peak = Math.min(0.42, (isDark ? 0.36 : 0.28) * strength);
    spillGrad.addColorStop(0, rgba(softTint, peak));
    spillGrad.addColorStop(0.22, rgba(neonRGB, peak * 0.64));
    spillGrad.addColorStop(0.48, rgba(neonRGB, peak * 0.26));
    spillGrad.addColorStop(0.75, rgba(rgb, peak * 0.06));
    spillGrad.addColorStop(1, rgba(rgb, 0));
    ctx.fillStyle = spillGrad;
    ctx.fillRect(0, 0, lightSize, lightSize);
  }

  ctx.restore();
}

function prefersReducedMotion(): boolean {
  if (typeof window === "undefined") return false;
  if (document.documentElement.dataset.reducedMotion === "true") return true;
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
}

/**
 * Single clean 3D perspective depth-sorted starlight orbit with:
 * - Live gyroscopic axial precession rocking & gentle pitch nutation
 * - 100% solid self-rotating & breathing varied celestial stars (star5 / orb / star6 / star4)
 * - Contour-matched starlight glow + optical anamorphic glints (zero hollow center, zero dull round blob)
 * - Real-time `mix-blend-mode: screen` directional illumination & Fresnel rim-light cast onto Iris's portrait
 * 单层纯净 3D 景深星轨：实心自转呼吸多形态星体、随形辉光与星芒衍射、以及对 Iris 头像的实时彩色边缘照明。
 */
export function IrisDepthOrbit({
  visible,
  portraitSize,
  isDark,
  satellites,
  children,
}: IrisDepthOrbitProps) {
  const backCanvasRef = useRef<HTMLCanvasElement>(null);
  const lightCanvasRef = useRef<HTMLCanvasElement>(null);
  const frontCanvasRef = useRef<HTMLCanvasElement>(null);

  // Persistent clock & live refs so clicking/focusing/re-rendering NEVER resets or hard-cuts the 3D orbit!
  const startTimeRef = useRef<number | null>(null);
  const isDarkRef = useRef(isDark);
  const parsedSatsRef = useRef(
    satellites.map((s, idx) => ({
      ...s,
      shape: s.shape ?? SHAPE_CYCLE[idx % SHAPE_CYCLE.length],
      rgb: parseHexRGB(s.color),
      spinSpeed: (idx % 2 === 0 ? 1 : -1) * (0.24 + (idx % 3) * 0.07),
      pulseFreq: s.active ? 2.1 + idx * 0.35 : 1.45 + idx * 0.25,
    })),
  );

  isDarkRef.current = isDark;
  parsedSatsRef.current = satellites.map((s, idx) => ({
    ...s,
    shape: s.shape ?? SHAPE_CYCLE[idx % SHAPE_CYCLE.length],
    rgb: parseHexRGB(s.color),
    spinSpeed: (idx % 2 === 0 ? 1 : -1) * (0.24 + (idx % 3) * 0.07),
    pulseFreq: s.active ? 2.1 + idx * 0.35 : 1.45 + idx * 0.25,
  }));

  // Strictly match inner portrait diameter (portraitSize - 2px) -> 0px gap under the hairline outer ring!
  const lightSize = Math.max(40, portraitSize - 2);

  useEffect(() => {
    if (!visible) return;
    const backCanvas = backCanvasRef.current;
    const lightCanvas = lightCanvasRef.current;
    const frontCanvas = frontCanvasRef.current;
    if (!backCanvas || !lightCanvas || !frontCanvas) return;

    const backCtx = backCanvas.getContext("2d");
    const lightCtx = lightCanvas.getContext("2d");
    const frontCtx = frontCanvas.getContext("2d");
    if (!backCtx || !lightCtx || !frontCtx) return;

    const dpr = Math.min(window.devicePixelRatio || 1, 2) * 1.5;
    const stagePx = Math.round(STAGE_SIZE * dpr);
    const lightPx = Math.round(lightSize * dpr);
    backCanvas.width = stagePx;
    backCanvas.height = stagePx;
    frontCanvas.width = stagePx;
    frontCanvas.height = stagePx;
    lightCanvas.width = lightPx;
    lightCanvas.height = lightPx;

    if (startTimeRef.current === null) {
      startTimeRef.current = performance.now();
    }

    let rafId = 0;
    const omega = (Math.PI * 2) / 14.2;

    const render = (elapsedSec: number) => {
      const darkNow = isDarkRef.current;
      const parsedSats = parsedSatsRef.current;
      const count = Math.max(1, parsedSats.length);
      const trackRGB: RGB = darkNow ? { r: 125, g: 185, b: 255 } : { r: 59, g: 130, b: 246 };

      backCtx.setTransform(dpr, 0, 0, dpr, 0, 0);
      frontCtx.setTransform(dpr, 0, 0, dpr, 0, 0);
      lightCtx.setTransform(dpr, 0, 0, dpr, 0, 0);
      backCtx.clearRect(0, 0, STAGE_SIZE, STAGE_SIZE);
      frontCtx.clearRect(0, 0, STAGE_SIZE, STAGE_SIZE);

      // Live gyroscopic axial roll precession + subtle pitch nutation
      const dynamicRollRad =
        ORBIT_ROLL_BASE_RAD +
        ((15.5 * Math.PI) / 180) * Math.sin(elapsedSec * 0.64) +
        ((4.2 * Math.PI) / 180) * Math.sin(elapsedSec * 0.38 + 1.15);
      const dynamicElevRad =
        ORBIT_ELEV_BASE_RAD + ((4.0 * Math.PI) / 180) * Math.cos(elapsedSec * 0.46 + 0.5);

      // 1. Single slender variable-width 3D orbital curve
      drawPerspectiveTrack(backCtx, false, dynamicElevRad, dynamicRollRad, trackRGB, darkNow);
      drawPerspectiveTrack(frontCtx, true, dynamicElevRad, dynamicRollRad, trackRGB, darkNow);

      // 2. Compute satellite states (position, continuous breathing pulse, continuous slow self-spin)
      const satStates = parsedSats.map((sat, i) => {
        const theta = ((i / count) * Math.PI * 2 + 0.62 + elapsedSec * omega) % (Math.PI * 2);
        const pt = projectOrbitPoint(theta, dynamicElevRad, dynamicRollRad);
        const pulse = 0.5 + 0.5 * Math.sin(elapsedSec * sat.pulseFreq + i * 1.9);
        const spinRad = elapsedSec * sat.spinSpeed + i * 0.8;
        return { sat, theta, pt, pulse, spinRad, idx: i };
      });

      // 3. Pure soft volumetric directional light wash across Iris's portrait (ZERO thick inner ring!)
      drawPortraitIllumination(
        lightCtx,
        lightSize,
        satStates.map((s) => ({
          pt: s.pt,
          rgb: s.sat.rgb,
          active: s.sat.active,
          pulse: s.pulse,
        })),
        darkNow,
      );

      // 4. Draw depth-sorted local track glow, comet tails + solid spinning/breathing varied stars
      satStates.sort((a, b) => a.pt.depth - b.pt.depth);

      for (const { sat, theta, pt, pulse, spinRad, idx } of satStates) {
        if (sat.active) {
          drawLocalTrackGlow(backCtx, theta, dynamicElevRad, dynamicRollRad, false, sat.rgb, darkNow, pulse);
          drawLocalTrackGlow(frontCtx, theta, dynamicElevRad, dynamicRollRad, true, sat.rgb, darkNow, pulse);
        }
        const tailLen = sat.active ? 0.66 : 0.36;
        drawCometTail(
          backCtx,
          theta,
          tailLen,
          dynamicElevRad,
          dynamicRollRad,
          false,
          sat.rgb,
          darkNow,
          sat.active,
          pulse,
        );
        drawCometTail(
          frontCtx,
          theta,
          tailLen,
          dynamicElevRad,
          dynamicRollRad,
          true,
          sat.rgb,
          darkNow,
          sat.active,
          pulse,
        );

        // Delicate micro-stardust droplets shedding off active tails
        if (sat.active) {
          for (let k = 1; k <= 2; k++) {
            const sparkTheta = theta - 0.14 * k - 0.04 * Math.sin(elapsedSec * 2.1 + idx + k);
            const sp = projectOrbitPoint(
              sparkTheta,
              dynamicElevRad,
              dynamicRollRad,
              ORBIT_R + (k === 1 ? 2.2 : -2.0),
            );
            const sCtx = sp.depth >= 0 ? frontCtx : backCtx;
            const sAlpha =
              continuousDepthAlpha(sp.depth, 0.22, 0.68) *
              (0.45 + 0.55 * Math.abs(Math.sin(elapsedSec * 4.0 + idx * 1.7 + k * 2.5)));
            sCtx.fillStyle = rgba(mixWithWhite(sat.rgb, 0.35), sAlpha);
            sCtx.beginPath();
            sCtx.arc(
              sp.x,
              sp.y,
              (k === 1 ? 1.0 : 0.75) * (0.65 + (sp.depth + 1) * 0.25),
              0,
              Math.PI * 2,
            );
            sCtx.fill();
          }
        }

        const depthNorm = (pt.depth + 1) / 2;
        const depthScale = 0.58 + depthNorm * 0.64;
        const starAlpha = continuousDepthAlpha(pt.depth, 0.36, 1.0);
        drawCelestialStar(
          pt.depth >= 0 ? frontCtx : backCtx,
          sat.shape,
          pt.x,
          pt.y,
          depthScale,
          pulse,
          spinRad,
          sat.rgb,
          darkNow,
          sat.active,
          starAlpha,
        );
      }

      frontCanvas.dataset.orbitPhase = elapsedSec.toFixed(2);
      frontCanvas.dataset.orbitRollDeg = ((dynamicRollRad * 180) / Math.PI).toFixed(1);
      lightCanvas.dataset.litStars = String(satStates.length);
    };

    const tick = (now: number) => {
      const origin = startTimeRef.current ?? now;
      const elapsedSec = prefersReducedMotion() ? 2.2 : (now - origin) / 1000;
      render(elapsedSec);
      if (!prefersReducedMotion()) {
        rafId = window.requestAnimationFrame(tick);
      }
    };

    const initialElapsed = prefersReducedMotion()
      ? 2.2
      : (performance.now() - (startTimeRef.current ?? performance.now())) / 1000;
    render(initialElapsed);
    if (!prefersReducedMotion()) {
      rafId = window.requestAnimationFrame(tick);
    }
    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
    };
  }, [visible, lightSize]);

  const offset = (portraitSize - STAGE_SIZE) / 2;

  return (
    <div
      className="relative flex items-center justify-center"
      style={{ width: portraitSize, height: portraitSize }}
    >
      {/* BACK PLANE (z-0): Far gossamer orbital arc, receding tails & occluded stars BEHIND Iris */}
      <AnimatePresence>
        {visible && (
          <motion.canvas
            key="orbit-back"
            ref={backCanvasRef}
            data-iris-orbit-layer="back"
            aria-hidden="true"
            initial={{ opacity: 0, scale: 0.78 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.78 }}
            transition={{ duration: 0.32, ease: [0.22, 1, 0.36, 1] }}
            className="pointer-events-none absolute z-0"
            style={{
              left: offset,
              top: offset,
              width: STAGE_SIZE,
              height: STAGE_SIZE,
            }}
          />
        )}
      </AnimatePresence>

      {/* MIDDLE PLANE (z-10): Stationary circular Iris portrait disc */}
      <div className="relative z-10 flex items-center justify-center">{children}</div>

      {/* PORTRAIT ILLUMINATION PLANE (z-15): Real-time starlight directional glaze & Fresnel rim-light onto Iris */}
      <AnimatePresence>
        {visible && (
          <motion.canvas
            key="orbit-portrait-light"
            ref={lightCanvasRef}
            data-iris-orbit-layer="lighting"
            aria-hidden="true"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.32, ease: [0.22, 1, 0.36, 1] }}
            className="pointer-events-none absolute z-[15] rounded-full"
            style={{
              width: lightSize,
              height: lightSize,
            }}
          />
        )}
      </AnimatePresence>

      {/* FRONT PLANE (z-20): Slender luminous front arc, gradient tails & solid spinning/breathing stars IN FRONT OF Iris */}
      <AnimatePresence>
        {visible && (
          <motion.canvas
            key="orbit-front"
            ref={frontCanvasRef}
            data-iris-orbit-layer="front"
            aria-hidden="true"
            initial={{ opacity: 0, scale: 0.78 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.78 }}
            transition={{ duration: 0.32, ease: [0.22, 1, 0.36, 1] }}
            className="pointer-events-none absolute z-20"
            style={{
              left: offset,
              top: offset,
              width: STAGE_SIZE,
              height: STAGE_SIZE,
            }}
          />
        )}
      </AnimatePresence>
    </div>
  );
}
