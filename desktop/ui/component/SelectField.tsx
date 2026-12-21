import { type CSSProperties, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Check, ChevronDown } from "lucide-react";

export interface SelectOption {
  value: string;
  label: string;
}

interface MenuCoords {
  left: number;
  top: number;
  width: number;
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

function measureMenuCoords(
  btn: HTMLButtonElement | null,
  optionCount: number,
  minWidth = 96,
): MenuCoords | null {
  if (!btn) return null;
  const r = btn.getBoundingClientRect();
  if (r.width === 0 && r.height === 0) return null;
  const estHeight = Math.min(256, Math.max(1, optionCount) * 32 + 12);
  const flipUp = r.bottom + estHeight > window.innerHeight - 16;
  const menuWidth = Math.max(r.width, minWidth);
  return {
    left: Math.max(8, Math.min(r.left, window.innerWidth - menuWidth - 12)),
    top: flipUp ? Math.max(12, r.top - estHeight - 4) : r.bottom + 4,
    width: menuWidth,
  };
}

/**
 * Unified desktop dropdown control shared across Settings, BYOK forms, dialogs, and panels.
 * Computes portal coordinates synchronously before open to eliminate top-left (0,0) paint flash.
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
  const [coords, setCoords] = useState<MenuCoords | null>(null);
  const btnRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  const syncPosition = useCallback(() => {
    const next = measureMenuCoords(btnRef.current, options.length, 96);
    if (next) setCoords(next);
  }, [options.length]);

  useLayoutEffect(() => {
    if (!open) return;
    syncPosition();
  }, [open, syncPosition]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (
        btnRef.current?.contains(e.target as Node) ||
        menuRef.current?.contains(e.target as Node)
      ) {
        return;
      }
      setOpen(false);
      setCoords(null);
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        setCoords(null);
      }
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onEsc);
    window.addEventListener("scroll", syncPosition, true);
    window.addEventListener("resize", syncPosition);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onEsc);
      window.removeEventListener("scroll", syncPosition, true);
      window.removeEventListener("resize", syncPosition);
    };
  }, [open, syncPosition]);

  const matched = options.find((o) => o.value === value);
  const currentLabel = matched ? matched.label : value || options[0]?.label || "";

  const handleToggle = () => {
    if (disabled) return;
    if (open) {
      setOpen(false);
      setCoords(null);
      return;
    }
    const next = measureMenuCoords(btnRef.current, options.length, 96);
    setCoords(next);
    setOpen(true);
  };

  return (
    <>
      <button
        ref={btnRef}
        type="button"
        disabled={disabled}
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-label={ariaLabel}
        onClick={handleToggle}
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
        coords !== null &&
        createPortal(
          <div
            ref={menuRef}
            role="listbox"
            data-witty-overlay="true"
            className="fixed z-[200] max-h-[256px] overflow-y-auto rounded-[8px] border p-1 select-none"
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
                    setCoords(null);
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

interface MultiSelectFieldProps {
  selectedValues: string[];
  options: SelectOption[];
  onChange: (nextSelected: string[]) => void;
  summaryLabel: string;
  minSelected?: number;
  disabled?: boolean;
  className?: string;
  style?: CSSProperties;
  "aria-label"?: string;
}

/**
 * Multi-select checkbox dropdown sharing the exact zero-flash portal positioning of SelectField.
 * Used for per-model reasoning effort selection (all checked by default).
 */
export function MultiSelectField({
  selectedValues,
  options,
  onChange,
  summaryLabel,
  minSelected = 1,
  disabled = false,
  className = "",
  style,
  "aria-label": ariaLabel,
}: MultiSelectFieldProps) {
  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<MenuCoords | null>(null);
  const btnRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  const syncPosition = useCallback(() => {
    const next = measureMenuCoords(btnRef.current, options.length, 136);
    if (next) setCoords(next);
  }, [options.length]);

  useLayoutEffect(() => {
    if (!open) return;
    syncPosition();
  }, [open, syncPosition]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (
        btnRef.current?.contains(e.target as Node) ||
        menuRef.current?.contains(e.target as Node)
      ) {
        return;
      }
      setOpen(false);
      setCoords(null);
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        setCoords(null);
      }
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onEsc);
    window.addEventListener("scroll", syncPosition, true);
    window.addEventListener("resize", syncPosition);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onEsc);
      window.removeEventListener("scroll", syncPosition, true);
      window.removeEventListener("resize", syncPosition);
    };
  }, [open, syncPosition]);

  const handleToggle = () => {
    if (disabled) return;
    if (open) {
      setOpen(false);
      setCoords(null);
      return;
    }
    const next = measureMenuCoords(btnRef.current, options.length, 136);
    setCoords(next);
    setOpen(true);
  };

  const toggleItem = (val: string) => {
    const has = selectedValues.includes(val);
    if (has) {
      if (selectedValues.length <= minSelected) return;
      onChange(selectedValues.filter((v) => v !== val));
    } else {
      const set = new Set([...selectedValues, val]);
      onChange(options.map((o) => o.value).filter((v) => set.has(v)));
    }
  };

  return (
    <>
      <button
        ref={btnRef}
        type="button"
        disabled={disabled}
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-label={ariaLabel}
        onClick={handleToggle}
        className={`calm-ctl inline-flex cursor-pointer items-center justify-between gap-1.5 rounded-[6px] border px-2.5 text-[11.5px] leading-none select-none disabled:cursor-not-allowed disabled:opacity-45 ${className}`}
        style={{
          background: "var(--bg-card-soft)",
          borderColor: open ? "var(--border-active)" : "var(--border-strong)",
          color: "var(--text-primary)",
          ...style,
        }}
      >
        <span className="min-w-0 flex-1 truncate text-left leading-normal">{summaryLabel}</span>
        <ChevronDown
          className={`h-3 w-3 shrink-0 opacity-65 transition-transform duration-150 ${open ? "rotate-180" : ""}`}
        />
      </button>
      {open &&
        coords !== null &&
        createPortal(
          <div
            ref={menuRef}
            role="listbox"
            aria-multiselectable="true"
            data-witty-overlay="true"
            className="fixed z-[200] max-h-[256px] overflow-y-auto rounded-[8px] border p-1 select-none"
            style={{
              left: coords.left,
              top: coords.top,
              minWidth: coords.width,
              maxWidth: "min(280px, calc(100vw - 24px))",
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(16px)",
            }}
          >
            {options.map((opt) => {
              const checked = selectedValues.includes(opt.value);
              const lockedLast = checked && selectedValues.length <= minSelected;
              return (
                <button
                  key={opt.value}
                  type="button"
                  role="option"
                  aria-selected={checked}
                  disabled={lockedLast}
                  onClick={() => toggleItem(opt.value)}
                  className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[5px] px-2.5 py-1.5 text-left text-[12px] disabled:cursor-not-allowed disabled:opacity-65"
                  style={{
                    background: checked ? "var(--accent-tint)" : "transparent",
                    color: checked ? "var(--accent-ink)" : "var(--text-primary)",
                    fontWeight: checked ? 550 : 420,
                  }}
                >
                  <span
                    className="flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-[3px] border"
                    style={{
                      background: checked ? "var(--accent)" : "transparent",
                      borderColor: checked ? "var(--accent)" : "var(--border-strong)",
                      color: "var(--accent-text)",
                    }}
                  >
                    {checked && <Check className="h-2.5 w-2.5" strokeWidth={3} />}
                  </span>
                  <span className="truncate leading-normal">{opt.label}</span>
                </button>
              );
            })}
          </div>,
          document.body,
        )}
    </>
  );
}
