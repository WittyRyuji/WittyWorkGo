import { type CSSProperties, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Check, ChevronDown } from "lucide-react";

export interface SelectOption {
  value: string;
  label: string;
}

interface SelectFieldProps {
  value: string;
  options: SelectOption[];
  onChange: (next: string) => void;
  disabled?: boolean;
  className?: string;
  style?: CSSProperties;
  "aria-label"?: string;
}

/**
 * Unified desktop dropdown control shared across Settings, BYOK forms, dialogs, and panels.
 * Replaces inconsistent OS-native `<select>` rendering with pixel-centered flex layout,
 * theme-matched floating portal menu, keyboard Escape dismissal, and viewport flip-up.
 * 全应用统一自定义下拉控件：彻底替代各端表现不一的原生 `<select>`，保证垂直居中对齐与明暗主题一致。
 */
export function SelectField({
  value,
  options,
  onChange,
  disabled = false,
  className = "",
  style,
  "aria-label": ariaLabel,
}: SelectFieldProps) {
  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<{ left: number; top: number; width: number }>({
    left: 0,
    top: 0,
    width: 120,
  });
  const btnRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const updatePos = () => {
      const r = btnRef.current?.getBoundingClientRect();
      if (!r) return;
      const estHeight = Math.min(240, options.length * 32 + 12);
      const flipUp = r.bottom + estHeight > window.innerHeight - 16;
      const menuWidth = Math.max(r.width, 96);
      setCoords({
        left: Math.max(8, Math.min(r.left, window.innerWidth - menuWidth - 12)),
        top: flipUp ? Math.max(12, r.top - estHeight - 4) : r.bottom + 4,
        width: menuWidth,
      });
    };
    updatePos();
    const onDown = (e: MouseEvent) => {
      if (
        btnRef.current?.contains(e.target as Node) ||
        menuRef.current?.contains(e.target as Node)
      ) {
        return;
      }
      setOpen(false);
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onEsc);
    window.addEventListener("scroll", updatePos, true);
    window.addEventListener("resize", updatePos);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onEsc);
      window.removeEventListener("scroll", updatePos, true);
      window.removeEventListener("resize", updatePos);
    };
  }, [open, options.length]);

  const currentLabel = options.find((o) => o.value === value)?.label ?? value;

  return (
    <>
      <button
        ref={btnRef}
        type="button"
        disabled={disabled}
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-label={ariaLabel}
        onClick={() => !disabled && setOpen((v) => !v)}
        className={`calm-ctl inline-flex cursor-pointer items-center justify-between gap-1.5 rounded-[6px] border px-2.5 text-[12px] leading-none select-none disabled:cursor-not-allowed disabled:opacity-45 ${className}`}
        style={{
          background: "var(--bg-card-soft)",
          borderColor: open ? "var(--border-active)" : "var(--border-strong)",
          color: "var(--text-primary)",
          ...style,
        }}
      >
        <span className="min-w-0 flex-1 truncate text-left leading-normal">{currentLabel}</span>
        <ChevronDown
          className={`h-3 w-3 shrink-0 opacity-65 transition-transform duration-150 ${open ? "rotate-180" : ""}`}
        />
      </button>
      {open &&
        createPortal(
          <div
            ref={menuRef}
            role="listbox"
            className="fixed z-[200] max-h-[240px] overflow-y-auto rounded-[8px] border p-1 select-none"
            style={{
              left: coords.left,
              top: coords.top,
              minWidth: coords.width,
              maxWidth: "min(360px, calc(100vw - 24px))",
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(16px)",
            }}
          >
            {options.map((opt) => {
              const selected = opt.value === value;
              return (
                <button
                  key={opt.value}
                  type="button"
                  role="option"
                  aria-selected={selected}
                  onClick={() => {
                    onChange(opt.value);
                    setOpen(false);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between gap-2 rounded-[5px] px-2.5 py-1.5 text-left text-[12px]"
                  style={{
                    background: selected ? "var(--accent-tint)" : "transparent",
                    color: selected ? "var(--accent-ink)" : "var(--text-primary)",
                    fontWeight: selected ? 600 : 450,
                  }}
                >
                  <span className="truncate leading-normal">{opt.label}</span>
                  {selected && <Check className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />}
                </button>
              );
            })}
          </div>,
          document.body,
        )}
    </>
  );
}
