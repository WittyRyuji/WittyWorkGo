import { useEffect, useRef, useState } from "react";

export type IrisExpression = "neutral" | "blink" | "happy" | "wink" | "laugh";

interface IrisLivePortraitProps {
  src: string;
  blinkSrc?: string;
  happySrc?: string;
  winkSrc?: string;
  laughSrc?: string;
  alt: string;
  size: number;
  /** When false (expanded org-tree view), L2D animation & expressions pause cleanly in neutral static state. */
  enabled?: boolean;
}

interface Spring1D {
  pos: number;
  vel: number;
}

/**
 * Critically damped 2nd-order spring integrator (C1 continuous velocity, zero abrupt jerks or frame-rate stutter).
 */
function stepSpring(s: Spring1D, target: number, omega: number, dt: number): number {
  const f = 1 + 2 * dt * omega;
  const oo = omega * omega;
  const hoo = dt * oo;
  const hhoo = dt * hoo;
  const detInv = 1 / (f + hhoo);
  const nextPos = (f * s.pos + dt * s.vel + hhoo * target) * detInv;
  const nextVel = (s.vel + hoo * (target - s.pos)) * detInv;
  s.pos = nextPos;
  s.vel = nextVel;
  return nextPos;
}

function prefersReducedMotion(): boolean {
  if (typeof window === "undefined") return false;
  if (document.documentElement.dataset.reducedMotion === "true") return true;
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
}

/**
 * Silky 60fps spring-integrated Live2D-inspired anime portrait grounded at her shoulders:
 * - Only active when `enabled` is true (collapsed solo Iris mode); completely static & crisp when expanded
 * - Critically damped 2nd-order spring physics + clamped `dt` + smooth entrance blend -> zero stutter or snapping
 * - Double-click safe (`e.detail > 1` cancels click joy) + calm hover hysteresis so edge brushes never flicker
 * - Zero vertical floating (`translateY === 0`, anchored at `50% 96%`)
 * 临界阻尼二阶弹簧驱动的类 Live2D 头像：展开态完全静止清晰，折叠独奏态平滑渐入无卡顿跳变、防双击误触、零上下漂移。
 */
export function IrisLivePortrait({
  src,
  blinkSrc,
  happySrc,
  winkSrc,
  laughSrc,
  alt,
  size,
  enabled = true,
}: IrisLivePortraitProps) {
  const frameRef = useRef<HTMLSpanElement>(null);
  const rigRef = useRef<HTMLSpanElement>(null);
  const sheenRef = useRef<HTMLSpanElement>(null);

  const [isBlinking, setIsBlinking] = useState(false);
  const [mood, setMood] = useState<"neutral" | "happy" | "wink" | "laugh">("neutral");
  const [hovered, setHovered] = useState(false);

  const moodRef = useRef(mood);
  const hoveredRef = useRef(hovered);
  const hoverTimerRef = useRef<number | null>(null);
  const clickIntentTimerRef = useRef<number | null>(null);
  const clickHoldTimerRef = useRef<number | null>(null);

  moodRef.current = mood;
  hoveredRef.current = hovered;

  // Cleanly reset all expression state whenever L2D is turned off (expanded org-tree view)
  useEffect(() => {
    if (!enabled) {
      setIsBlinking(false);
      setMood("neutral");
      setHovered(false);
      if (hoverTimerRef.current !== null) {
        window.clearTimeout(hoverTimerRef.current);
        hoverTimerRef.current = null;
      }
      if (clickIntentTimerRef.current !== null) {
        window.clearTimeout(clickIntentTimerRef.current);
        clickIntentTimerRef.current = null;
      }
      if (clickHoldTimerRef.current !== null) {
        window.clearTimeout(clickHoldTimerRef.current);
        clickHoldTimerRef.current = null;
      }
    }
  }, [enabled]);

  useEffect(() => {
    return () => {
      if (hoverTimerRef.current !== null) window.clearTimeout(hoverTimerRef.current);
      if (clickIntentTimerRef.current !== null) window.clearTimeout(clickIntentTimerRef.current);
      if (clickHoldTimerRef.current !== null) window.clearTimeout(clickHoldTimerRef.current);
    };
  }, []);

  // 1. Unified calm eye-blink & expression beat choreography (only runs when `enabled` is true)
  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    const timers: number[] = [];

    const wait = (ms: number, fn: () => void) => {
      const id = window.setTimeout(() => {
        if (!cancelled) fn();
      }, ms);
      timers.push(id);
    };

    // Blink loop
    const scheduleBlink = (initial = false) => {
      if (!blinkSrc) return;
      if (prefersReducedMotion()) {
        wait(2000, () => scheduleBlink(false));
        return;
      }
      const delay = initial ? 1400 + Math.random() * 800 : 2600 + Math.random() * 2200;
      wait(delay, () => {
        if (prefersReducedMotion()) {
          scheduleBlink(false);
          return;
        }
        if (moodRef.current !== "neutral" || hoveredRef.current) {
          scheduleBlink(false);
          return;
        }
        setIsBlinking(true);
        wait(135, () => {
          setIsBlinking(false);
          if (Math.random() < 0.24) {
            wait(130, () => {
              if (moodRef.current === "neutral" && !hoveredRef.current) {
                setIsBlinking(true);
                wait(120, () => {
                  setIsBlinking(false);
                  scheduleBlink(false);
                });
              } else {
                scheduleBlink(false);
              }
            });
          } else {
            scheduleBlink(false);
          }
        });
      });
    };

    // Gentle autonomous mood beats (happy smile -> wink -> laugh)
    const sequence: Array<"happy" | "wink" | "laugh"> = ["happy", "wink", "laugh"];
    let beatIdx = 0;
    const scheduleMood = (initial = false) => {
      if (!happySrc && !winkSrc && !laughSrc) return;
      if (prefersReducedMotion()) {
        wait(2500, () => scheduleMood(false));
        return;
      }
      const pauseMs = initial ? 3200 : 5200 + Math.random() * 2600;
      wait(pauseMs, () => {
        if (prefersReducedMotion() || hoveredRef.current || moodRef.current !== "neutral") {
          scheduleMood(false);
          return;
        }
        const nextMood = sequence[beatIdx % sequence.length];
        beatIdx += 1;
        setIsBlinking(false);
        setMood(nextMood);

        const holdMs = nextMood === "laugh" ? 1500 : 2100;
        wait(holdMs, () => {
          setMood((cur) => (cur === nextMood ? "neutral" : cur));
          scheduleMood(false);
        });
      });
    };

    scheduleBlink(true);
    scheduleMood(true);
    return () => {
      cancelled = true;
      for (const id of timers) window.clearTimeout(id);
    };
  }, [enabled, blinkSrc, happySrc, winkSrc, laughSrc]);

  // 2. Critically damped 2nd-order spring Live2D articulation (smooth entrance, continuous velocity, zero stutter)
  useEffect(() => {
    const rig = rigRef.current;
    const sheen = sheenRef.current;
    if (!enabled) {
      if (rig) rig.style.transform = "none";
      if (sheen) sheen.style.opacity = "0";
      return;
    }

    const pointer = { x: 0, y: 0, active: false, lastMoveAt: 0 };
    const spYaw: Spring1D = { pos: 0, vel: 0 };
    const spPitch: Spring1D = { pos: 0, vel: 0 };
    const spRoll: Spring1D = { pos: 0, vel: 0 };
    const spTx: Spring1D = { pos: 0, vel: 0 };
    const spScale: Spring1D = { pos: 1.0, vel: 0 };
    let pointerWeight = 0;

    const onPointerMove = (e: PointerEvent) => {
      const el = frameRef.current;
      if (!el) return;
      const rect = el.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      const cx = rect.left + rect.width / 2;
      const cy = rect.top + rect.height / 2;
      const radius = Math.max(150, rect.width * 2.3);
      pointer.x = Math.tanh((e.clientX - cx) / radius);
      pointer.y = Math.tanh((e.clientY - cy) / radius);
      pointer.active = true;
      pointer.lastMoveAt = performance.now();
    };

    const onPointerLeave = () => {
      pointer.active = false;
    };

    window.addEventListener("pointermove", onPointerMove, { passive: true });
    window.addEventListener("blur", onPointerLeave);
    document.addEventListener("mouseleave", onPointerLeave);

    const startTime = performance.now();
    let lastNow = startTime;
    let rafId = 0;

    const tick = (now: number) => {
      const curRig = rigRef.current;
      const curSheen = sheenRef.current;
      // Clamp dt to 32ms so GC pauses or tab switches NEVER produce a sudden visual jump!
      const dt = Math.min(0.032, Math.max(0.001, (now - lastNow) / 1000));
      lastNow = now;

      if (prefersReducedMotion()) {
        if (curRig) curRig.style.transform = "none";
        if (curSheen) curSheen.style.opacity = "0";
        rafId = window.requestAnimationFrame(tick);
        return;
      }

      const elapsed = (now - startTime) / 1000;
      // Smooth C1 ramp-in over 700ms after double-click collapse so Iris glides effortlessly into motion
      const u = Math.min(1, elapsed / 0.7);
      const entrance = u * u * (3 - 2 * u);

      // Smoothly decay pointer gaze weight over 1.5s after 3.5s idle (NEVER a hard boolean snap!)
      const idleSinceMove = pointer.active ? (now - pointer.lastMoveAt) / 1000 : 99;
      const targetPtrWeight =
        !pointer.active
          ? 0
          : idleSinceMove < 3.5
            ? 1
            : Math.max(0, 1 - (idleSinceMove - 3.5) / 1.5);
      pointerWeight += (targetPtrWeight - pointerWeight) * Math.min(1, dt * 4.5);

      const activeMood =
        moodRef.current === "laugh"
          ? "laugh"
          : hoveredRef.current
            ? "wink"
            : moodRef.current;

      const poseRoll =
        activeMood === "wink"
          ? 3.6
          : activeMood === "laugh"
            ? -2.8
            : activeMood === "happy"
              ? -2.0
              : 0;
      const poseYaw =
        activeMood === "wink" ? 3.2 : activeMood === "happy" || activeMood === "laugh" ? -2.6 : 0;

      // Calm, organic C-infinity idle sway (graceful & continuous)
      const breath = Math.sin(elapsed * 1.25);
      const idleYaw = Math.sin(elapsed * 0.52) * 4.4 * entrance;
      const idlePitch = Math.cos(elapsed * 0.72 + 0.5) * 1.9 * entrance;
      const idleRoll = Math.sin(elapsed * 0.48 + 0.8) * 2.4 * entrance;

      const targetYaw = pointer.x * pointerWeight * 8.2 * entrance + idleYaw + poseYaw * entrance;
      const targetPitch = -pointer.y * pointerWeight * 4.8 * entrance + idlePitch;
      const targetRoll = pointer.x * pointerWeight * 2.4 * entrance + idleRoll + poseRoll * entrance;
      const targetTx = pointer.x * pointerWeight * 1.6 * entrance;
      const targetScale = 1 + (0.065 + breath * 0.007) * entrance;

      // Critically damped 2nd-order spring integration (omega = 5.2 rad/s -> butter-smooth, zero overshoot!)
      const yaw = stepSpring(spYaw, targetYaw, 5.2, dt);
      const pitch = stepSpring(spPitch, targetPitch, 5.2, dt);
      const roll = stepSpring(spRoll, targetRoll, 4.6, dt);
      const tx = stepSpring(spTx, targetTx, 5.6, dt);
      const scale = stepSpring(spScale, targetScale, 4.8, dt);

      if (curRig) {
        // Gentle perspective(520px) keeps anime lineart razor-crisp without resampling shimmer!
        curRig.style.transform = `perspective(520px) translate3d(${tx.toFixed(3)}px, 0px, 0) rotateY(${yaw.toFixed(3)}deg) rotateX(${pitch.toFixed(3)}deg) rotateZ(${roll.toFixed(3)}deg) scale(${scale.toFixed(4)})`;
      }
      if (curSheen) {
        const sx = 50 - pointer.x * pointerWeight * 22 - Math.sin(elapsed * 0.52) * 8;
        const sy = 24 - pointer.y * pointerWeight * 14;
        curSheen.style.background = `radial-gradient(circle at ${sx.toFixed(1)}% ${sy.toFixed(1)}%, rgba(255,255,255,0.22) 0%, rgba(210,224,255,0.05) 38%, transparent 72%)`;
        curSheen.style.opacity = (0.52 * entrance).toFixed(3);
      }

      rafId = window.requestAnimationFrame(tick);
    };

    rafId = window.requestAnimationFrame(tick);
    return () => {
      window.cancelAnimationFrame(rafId);
      window.removeEventListener("pointermove", onPointerMove);
      window.removeEventListener("blur", onPointerLeave);
      document.removeEventListener("mouseleave", onPointerLeave);
    };
  }, [enabled]);

  const activeExpression: IrisExpression = !enabled
    ? "neutral"
    : mood === "laugh" && laughSrc
      ? "laugh"
      : hovered && winkSrc
        ? "wink"
        : mood === "wink" && winkSrc
          ? "wink"
          : mood === "happy" && happySrc
            ? "happy"
            : isBlinking && blinkSrc
              ? "blink"
              : "neutral";

  const handlePointerEnter = () => {
    if (!enabled) return;
    if (hoverTimerRef.current !== null) window.clearTimeout(hoverTimerRef.current);
    // 140ms hysteresis prevents rapid flicker when cursor brushes edge
    hoverTimerRef.current = window.setTimeout(() => {
      setHovered(true);
      hoverTimerRef.current = null;
    }, 140);
  };

  const handlePointerLeave = () => {
    if (hoverTimerRef.current !== null) window.clearTimeout(hoverTimerRef.current);
    hoverTimerRef.current = window.setTimeout(() => {
      setHovered(false);
      hoverTimerRef.current = null;
    }, 120);
  };

  const handleClick = (e: React.MouseEvent<HTMLSpanElement>) => {
    if (!enabled || prefersReducedMotion() || !laughSrc) return;
    // Double-click guard: cancel pending single-click joy immediately on 2nd click so expand/collapse NEVER snaps!
    if (e.detail > 1) {
      if (clickIntentTimerRef.current !== null) {
        window.clearTimeout(clickIntentTimerRef.current);
        clickIntentTimerRef.current = null;
      }
      return;
    }
    if (clickIntentTimerRef.current !== null) window.clearTimeout(clickIntentTimerRef.current);
    clickIntentTimerRef.current = window.setTimeout(() => {
      clickIntentTimerRef.current = null;
      if (clickHoldTimerRef.current !== null) window.clearTimeout(clickHoldTimerRef.current);
      setMood("laugh");
      clickHoldTimerRef.current = window.setTimeout(() => {
        setMood((cur) => (cur === "laugh" ? "neutral" : cur));
        clickHoldTimerRef.current = null;
      }, 1300);
    }, 220);
  };

  return (
    <span
      ref={frameRef}
      data-iris-l2d={enabled ? "true" : "false"}
      data-iris-expression={activeExpression}
      onPointerEnter={handlePointerEnter}
      onPointerLeave={handlePointerLeave}
      onClick={handleClick}
      className="relative block overflow-hidden rounded-full select-none"
      style={{ width: size, height: size }}
    >
      <span
        ref={rigRef}
        data-iris-l2d-rig="true"
        className="relative block h-full w-full will-change-transform"
        style={{
          transform: "none",
          transformOrigin: "50% 96%",
          backfaceVisibility: "hidden",
        }}
      >
        <img
          src={src}
          alt={alt}
          width={size}
          height={size}
          draggable={false}
          className="block h-full w-full object-cover object-center select-none"
        />
        {blinkSrc && (
          <img
            src={blinkSrc}
            alt=""
            aria-hidden="true"
            width={size}
            height={size}
            draggable={false}
            data-iris-blink-frame={activeExpression === "blink" ? "closed" : "open"}
            className="pointer-events-none absolute inset-0 block h-full w-full object-cover object-center select-none"
            style={{
              opacity: activeExpression === "blink" ? 1 : 0,
              transition: "opacity 50ms linear",
            }}
          />
        )}
        {happySrc && (
          <img
            src={happySrc}
            alt=""
            aria-hidden="true"
            width={size}
            height={size}
            draggable={false}
            className="pointer-events-none absolute inset-0 block h-full w-full object-cover object-center select-none"
            style={{
              opacity: activeExpression === "happy" ? 1 : 0,
              transition: "opacity 140ms cubic-bezier(0.22, 1, 0.36, 1)",
            }}
          />
        )}
        {laughSrc && (
          <img
            src={laughSrc}
            alt=""
            aria-hidden="true"
            width={size}
            height={size}
            draggable={false}
            className="pointer-events-none absolute inset-0 block h-full w-full object-cover object-center select-none"
            style={{
              opacity: activeExpression === "laugh" ? 1 : 0,
              transition: "opacity 130ms cubic-bezier(0.22, 1, 0.36, 1)",
            }}
          />
        )}
        {winkSrc && (
          <img
            src={winkSrc}
            alt=""
            aria-hidden="true"
            width={size}
            height={size}
            draggable={false}
            className="pointer-events-none absolute inset-0 block h-full w-full object-cover object-center select-none"
            style={{
              opacity: activeExpression === "wink" ? 1 : 0,
              transition: "opacity 130ms cubic-bezier(0.22, 1, 0.36, 1)",
            }}
          />
        )}
      </span>
      <span
        ref={sheenRef}
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 rounded-full mix-blend-soft-light"
        style={{ opacity: 0 }}
      />
    </span>
  );
}
