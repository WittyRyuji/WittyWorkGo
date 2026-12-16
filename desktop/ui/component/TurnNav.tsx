import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { LanguageCode } from "../bridge/types";

export interface TurnNavItem {
  id: string;
  index: number;
  label: string;
  status: "running" | "done" | "failed";
  timestamp?: string;
}

interface TurnNavProps {
  items: TurnNavItem[];
  activeId: string | null;
  lang: LanguageCode;
  compact?: boolean;
  onSelect: (id: string, instant?: boolean) => void;
}

const STATUS_ZH = {
  running: "进行中",
  done: "已完成",
  failed: "本轮失败",
} as const;

const STATUS_EN = {
  running: "Running",
  done: "Done",
  failed: "Failed",
} as const;

/**
 * Binary-search the last turn whose top has crossed the reading line.
 * Mirrors legacy WittyCode navigation.ts so scroll-spy stays O(log N).
 */
export function readingIndex(
  count: number,
  topAt: (index: number) => number,
  readingLine: number,
  atEnd = false,
): number {
  if (!count) return -1;
  if (atEnd) return count - 1;
  let low = 0;
  let high = count;
  while (low < high) {
    const middle = (low + high) >>> 1;
    if (topAt(middle) <= readingLine) low = middle + 1;
    else high = middle;
  }
  return Math.max(0, low - 1);
}

function revealMarker(nav: HTMLElement, marker: HTMLElement) {
  const padding = parseFloat(getComputedStyle(nav).paddingTop) || 0;
  if (marker.offsetTop - padding < nav.scrollTop) {
    nav.scrollTop = marker.offsetTop - padding;
  } else if (
    marker.offsetTop + marker.offsetHeight + padding >
    nav.scrollTop + nav.clientHeight
  ) {
    nav.scrollTop =
      marker.offsetTop + marker.offsetHeight + padding - nav.clientHeight;
  }
}

/**
 * Quiet left-edge per-turn outline rail (matching legacy WittyCode / Codex / AG):
 * - Subtle horizontal ticks along the left margin of the conversation stage
 * - Active tick tracks the currently visible turn while scrolling
 * - Hover / keyboard focus shows a floating glass preview card of the turn prompt
 * - Single click smoothly jumps; pointer drag scrubs smoothly across turns
 */
export function TurnNav({
  items,
  activeId,
  lang,
  compact = false,
  onSelect,
}: TurnNavProps) {
  const navRef = useRef<HTMLElement>(null);
  const pointerDownRef = useRef(false);
  const scrubStartYRef = useRef(0);
  const scrubbingRef = useRef(false);
  const suppressClickRef = useRef(false);
  const lastScrubIdRef = useRef<string | null>(null);
  const [preview, setPreview] = useState<{
    id: string;
    left: number;
    top: number;
  } | null>(null);

  useEffect(() => {
    const nav = navRef.current;
    const current = nav?.querySelector<HTMLElement>("[aria-current='step']");
    if (!nav || !current) return;
    revealMarker(nav, current);
  }, [activeId, items.length]);

  useEffect(() => {
    const stopScrub = () => {
      if (!pointerDownRef.current && !scrubbingRef.current) return;
      pointerDownRef.current = false;
      scrubbingRef.current = false;
      lastScrubIdRef.current = null;
    };
    window.addEventListener("pointerup", stopScrub);
    window.addEventListener("pointercancel", stopScrub);
    return () => {
      window.removeEventListener("pointerup", stopScrub);
      window.removeEventListener("pointercancel", stopScrub);
    };
  }, []);

  if (!items.length) return null;

  const showPreview = (id: string, button: HTMLButtonElement) => {
    if (navRef.current) revealMarker(navRef.current, button);
    const rect = button.getBoundingClientRect();
    setPreview({
      id,
      left: rect.right + 10,
      top: Math.max(52, Math.min(rect.top - 16, window.innerHeight - 136)),
    });
  };

  const dense = items.length > 22;
  const shownIdx = preview ? items.findIndex((item) => item.id === preview.id) : -1;
  const shownItem = shownIdx >= 0 ? items[shownIdx] : null;
  const statusMap = lang === "zh-CN" ? STATUS_ZH : STATUS_EN;

  const handleScrubAt = (clientY: number) => {
    const nav = navRef.current;
    if (!nav) return;
    const buttons = nav.querySelectorAll<HTMLButtonElement>("button[data-turn-id]");
    if (!buttons.length) return;
    let best: HTMLButtonElement = buttons[0];
    let bestDist = Infinity;
    for (let i = 0; i < buttons.length; i++) {
      const btn = buttons[i];
      const r = btn.getBoundingClientRect();
      const mid = r.top + r.height / 2;
      const d = Math.abs(clientY - mid);
      if (d < bestDist) {
        bestDist = d;
        best = btn;
      }
    }
    const id = best.dataset.turnId;
    if (!id) return;
    showPreview(id, best);
    if (lastScrubIdRef.current !== id) {
      lastScrubIdRef.current = id;
      onSelect(id, true);
    }
  };

  return (
    <>
      <nav
        ref={navRef}
        data-turn-nav="true"
        className={`turn-nav select-none${compact ? " is-compact" : ""}${dense ? " is-dense" : ""}`}
        aria-label={lang === "zh-CN" ? "回合快速跳转" : "Turn quick navigation"}
        onMouseLeave={() => {
          if (!scrubbingRef.current) setPreview(null);
        }}
        onPointerDown={(e) => {
          if (e.button !== 0) return;
          pointerDownRef.current = true;
          scrubbingRef.current = false;
          suppressClickRef.current = false;
          scrubStartYRef.current = e.clientY;
          lastScrubIdRef.current = null;
        }}
        onPointerMove={(e) => {
          if (!pointerDownRef.current || (e.buttons & 1) === 0) return;
          if (!scrubbingRef.current) {
            if (Math.abs(e.clientY - scrubStartYRef.current) < 4) return;
            scrubbingRef.current = true;
            suppressClickRef.current = true;
            e.currentTarget.setPointerCapture?.(e.pointerId);
          }
          handleScrubAt(e.clientY);
        }}
        onPointerUp={(e) => {
          const wasScrubbing = scrubbingRef.current;
          pointerDownRef.current = false;
          scrubbingRef.current = false;
          lastScrubIdRef.current = null;
          if (e.currentTarget.hasPointerCapture?.(e.pointerId)) {
            e.currentTarget.releasePointerCapture(e.pointerId);
          }
          if (wasScrubbing) {
            const r = e.currentTarget.getBoundingClientRect();
            const inside =
              e.clientX >= r.left &&
              e.clientX <= r.right &&
              e.clientY >= r.top &&
              e.clientY <= r.bottom;
            if (!inside) setPreview(null);
          }
        }}
        onKeyDown={(event) => {
          const buttons = [
            ...(navRef.current?.querySelectorAll<HTMLButtonElement>("button[data-turn-id]") ??
              []),
          ];
          const index = buttons.indexOf(event.target as HTMLButtonElement);
          if (index < 0) return;
          let next: number;
          if (event.key === "ArrowDown") next = Math.min(index + 1, items.length - 1);
          else if (event.key === "ArrowUp") next = Math.max(index - 1, 0);
          else if (event.key === "Home") next = 0;
          else if (event.key === "End") next = items.length - 1;
          else return;
          event.preventDefault();
          buttons[next]?.focus({ preventScroll: true });
          onSelect(items[next]!.id, false);
        }}
      >
        {items.map((item) => {
          const isCurrent = item.id === activeId;
          return (
            <button
              key={item.id}
              type="button"
              className={`turn-marker st-${item.status}`}
              data-turn-id={item.id}
              aria-label={
                lang === "zh-CN"
                  ? `第 ${item.index} 轮：${item.label}`
                  : `Turn ${item.index}: ${item.label}`
              }
              aria-current={isCurrent ? "step" : undefined}
              aria-describedby={preview?.id === item.id ? "turn-nav-preview" : undefined}
              tabIndex={item.id === (activeId ?? items[0]?.id) ? 0 : -1}
              onMouseEnter={(event) => showPreview(item.id, event.currentTarget)}
              onFocus={(event) => showPreview(item.id, event.currentTarget)}
              onBlur={() => setPreview(null)}
              onClick={() => {
                if (suppressClickRef.current) {
                  suppressClickRef.current = false;
                  return;
                }
                onSelect(item.id, false);
              }}
            >
              <span aria-hidden="true" />
            </button>
          );
        })}
      </nav>
      {preview &&
        shownItem &&
        createPortal(
          <div
            id="turn-nav-preview"
            data-turn-preview="true"
            className="turn-preview select-none"
            role="tooltip"
            style={{
              left: preview.left,
              top: preview.top,
            }}
          >
            <div className="turn-preview-head">
              <span className="font-code font-semibold" style={{ color: "var(--accent-ink)" }}>
                {lang === "zh-CN" ? `第 ${shownItem.index} 轮` : `Turn #${shownItem.index}`}
              </span>
              <span className="flex items-center gap-1.5">
                {shownItem.timestamp && (
                  <span className="font-code opacity-80">{shownItem.timestamp}</span>
                )}
                <span
                  className="rounded px-1.5 py-0.5 text-[10px] font-medium"
                  style={{
                    background:
                      shownItem.status === "failed"
                        ? "var(--status-err-bg)"
                        : shownItem.status === "running"
                          ? "var(--accent-tint)"
                          : "var(--bg-hover)",
                    color:
                      shownItem.status === "failed"
                        ? "var(--status-err)"
                        : shownItem.status === "running"
                          ? "var(--accent-ink)"
                          : "var(--text-secondary)",
                  }}
                >
                  {statusMap[shownItem.status]}
                </span>
              </span>
            </div>
            <div className="turn-preview-text">{shownItem.label}</div>
          </div>,
          document.body,
        )}
    </>
  );
}
