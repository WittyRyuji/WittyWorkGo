// Full Access first-use risk confirmation modal (red warning, Cancel focused by default, Esc cancels, Enter never confirms, checkbox gates Unlock).
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ShieldAlert, X } from "lucide-react";
import { t } from "../bridge/locale";
import type { LanguageCode } from "../bridge/types";

export interface FullAccessUnlockModalProps {
  open: boolean;
  lang: LanguageCode;
  busy?: boolean;
  error?: string;
  onCancel: () => void;
  onConfirm: () => void | Promise<void>;
}

export function FullAccessUnlockModal({
  open,
  lang,
  busy = false,
  error = "",
  onCancel,
  onConfirm,
}: FullAccessUnlockModalProps) {
  const [checked, setChecked] = useState(false);
  const cancelBtnRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!open) {
      setChecked(false);
      return;
    }
    const raf = requestAnimationFrame(() => {
      cancelBtnRef.current?.focus();
    });
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        if (!busy) onCancel();
      } else if (e.key === "Enter") {
        // Prevent accidental confirmation via Enter key anywhere inside the modal.
        e.preventDefault();
        e.stopPropagation();
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener("keydown", onKeyDown, true);
    };
  }, [open, busy, onCancel]);

  if (!open) return null;

  const bullets = [
    t(lang, "full_unlock.bullet_1"),
    t(lang, "full_unlock.bullet_2"),
    t(lang, "full_unlock.bullet_3"),
    t(lang, "full_unlock.bullet_4"),
    t(lang, "full_unlock.bullet_5"),
  ];

  return createPortal(
    <div
      data-full-unlock-modal="true"
      data-witty-overlay="true"
      role="dialog"
      aria-modal="true"
      aria-labelledby="full-unlock-modal-title"
      className="fixed inset-0 z-[260] flex items-center justify-center p-4"
      style={{
        background: "rgba(15, 23, 42, 0.56)",
        backdropFilter: "blur(6px)",
      }}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) {
          onCancel();
        }
      }}
    >
      <div
        className="w-full max-w-[490px] overflow-hidden rounded-[14px] border"
        style={{
          background: "var(--bg-card)",
          borderColor: "rgba(209, 59, 75, 0.55)",
          boxShadow: "0 20px 56px rgba(209, 59, 75, 0.22), var(--shadow-float)",
        }}
      >
        {/* Red alert header */}
        <div
          className="flex items-start justify-between gap-3 border-b px-5 py-4"
          style={{
            background: "rgba(209, 59, 75, 0.12)",
            borderColor: "rgba(209, 59, 75, 0.28)",
          }}
        >
          <div className="flex items-start gap-3">
            <div
              className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px]"
              style={{
                background: "rgba(209, 59, 75, 0.18)",
                color: "var(--status-err)",
              }}
            >
              <ShieldAlert className="h-5 w-5" />
            </div>
            <div className="min-w-0">
              <h2
                id="full-unlock-modal-title"
                className="text-[14.5px] font-semibold"
                style={{ color: "var(--status-err)" }}
              >
                {t(lang, "full_unlock.title")}
              </h2>
              <p className="mt-0.5 text-[12px] leading-snug" style={{ color: "var(--text-secondary)" }}>
                {t(lang, "full_unlock.subtitle")}
              </p>
            </div>
          </div>
          <button
            type="button"
            disabled={busy}
            onClick={onCancel}
            aria-label={t(lang, "full_unlock.cancel")}
            className="calm-ctl flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md disabled:opacity-45"
            style={{ color: "var(--text-secondary)" }}
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Warning bullets & acknowledgement checkbox */}
        <div className="space-y-4 px-5 py-4">
          <ul className="space-y-2 text-[12.5px] leading-[1.55]" style={{ color: "var(--text-primary)" }}>
            {bullets.map((line, idx) => (
              <li key={idx} className="flex items-start gap-2">
                <span
                  aria-hidden="true"
                  className="mt-[7px] h-1.5 w-1.5 shrink-0 rounded-full"
                  style={{ background: "var(--status-err)" }}
                />
                <span>{line}</span>
              </li>
            ))}
          </ul>

          <label
            className="flex cursor-pointer items-center gap-2.5 rounded-[9px] border px-3 py-2.5 text-[12.5px] font-medium select-none"
            style={{
              background: checked ? "rgba(209, 59, 75, 0.08)" : "var(--bg-card-soft)",
              borderColor: checked ? "rgba(209, 59, 75, 0.45)" : "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            <input
              type="checkbox"
              data-full-unlock-checkbox="true"
              checked={checked}
              disabled={busy}
              onChange={(e) => setChecked(e.target.checked)}
              className="h-4 w-4 shrink-0 cursor-pointer accent-[#D13B4B]"
            />
            <span>{t(lang, "full_unlock.checkbox")}</span>
          </label>

          {error && (
            <div
              role="alert"
              className="rounded-[8px] border px-3 py-2 text-[12px]"
              style={{
                background: "rgba(209, 59, 75, 0.1)",
                borderColor: "rgba(209, 59, 75, 0.35)",
                color: "var(--status-err)",
              }}
            >
              {error}
            </div>
          )}
        </div>

        {/* Actions: Cancel focused by default, Unlock gated by checkbox */}
        <div
          className="flex items-center justify-end gap-2.5 border-t px-5 py-3.5"
          style={{
            background: "var(--bg-card-soft)",
            borderColor: "var(--border)",
          }}
        >
          <button
            ref={cancelBtnRef}
            type="button"
            data-full-unlock-cancel="true"
            disabled={busy}
            onClick={onCancel}
            className="calm-ctl cursor-pointer rounded-[8px] border px-4 py-1.5 text-[12.5px] font-medium disabled:opacity-50"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            {t(lang, "full_unlock.cancel")}
          </button>
          <button
            type="button"
            data-full-unlock-confirm="true"
            disabled={!checked || busy}
            onClick={() => void onConfirm()}
            className="calm-ctl cursor-pointer rounded-[8px] border px-4 py-1.5 text-[12.5px] font-semibold disabled:cursor-not-allowed disabled:opacity-40"
            style={{
              background: "#D13B4B",
              borderColor: "#D13B4B",
              color: "#FFFFFF",
            }}
          >
            {t(lang, "full_unlock.confirm")}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
