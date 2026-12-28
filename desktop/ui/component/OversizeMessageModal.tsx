// Escape, backdrop, close and the default button cancel the same attempt.
import { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { AlertTriangle, X } from "lucide-react";
import { t } from "../bridge/locale";
import type { LanguageCode } from "../bridge/types";

export interface OversizeMessageModalProps {
  open: boolean;
  isRetry?: boolean;
  compactOnly?: boolean;
  lang: LanguageCode;
  oversizeReason?: "tokens" | "bytes";
  estimatedTokens: number;
  limitTokens: number;
  estimatedBytes?: number;
  limitBytes?: number;
  largestAttachment?: string;
  largestTokens?: number;
  onEdit: () => void;
  onSendAnyway: () => void;
}

export function OversizeMessageModal({
  open,
  isRetry,
  compactOnly,
  lang,
  oversizeReason = "tokens",
  estimatedTokens,
  limitTokens,
  estimatedBytes,
  limitBytes,
  largestAttachment,
  largestTokens,
  onEdit,
  onSendAnyway,
}: OversizeMessageModalProps) {
  const backLabel = t(lang, (compactOnly || isRetry) ? "chat.oversize.retry_back_btn" : "chat.oversize.edit_btn");
  const editBtnRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const raf = requestAnimationFrame(() => {
      editBtnRef.current?.focus();
    });
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onEdit();
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener("keydown", onKeyDown, true);
    };
  }, [open, onEdit]);

  if (!open) return null;

  return createPortal(
    <div
      data-oversize-modal="true"
      data-witty-overlay="true"
      role="dialog"
      aria-modal="true"
      aria-labelledby="oversize-modal-title"
      className="fixed inset-0 z-[260] flex items-center justify-center p-4"
      style={{
        background: "rgba(15, 23, 42, 0.56)",
        backdropFilter: "blur(6px)",
      }}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onEdit();
        }
      }}
    >
      <div
        className="w-full max-w-[460px] overflow-hidden rounded-[14px] border"
        style={{
          background: "var(--bg-card)",
          borderColor: "var(--status-warn)",
          boxShadow: "0 18px 48px rgba(0, 0, 0, 0.28), var(--shadow-float)",
        }}
      >
        <div
          className="flex items-start justify-between gap-3 border-b px-5 py-4"
          style={{ borderColor: "var(--border)" }}
        >
          <div className="flex items-center gap-2.5">
            <AlertTriangle size={18} style={{ color: "var(--status-warn)" }} />
            <h2
              id="oversize-modal-title"
              className="text-[14px] font-semibold"
              style={{ color: "var(--text-primary)" }}
            >
              {t(lang, compactOnly ? "chat.compact.once_title" : "chat.oversize.title")}
            </h2>
          </div>
          <button
            type="button"
            onClick={onEdit}
            className="calm-ctl cursor-pointer rounded-[6px] p-1"
            style={{ color: "var(--text-muted)" }}
            aria-label={backLabel}
          >
            <X size={15} />
          </button>
        </div>

        <div className="space-y-3 px-5 py-4 text-[12.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
          <p>
            {compactOnly ? t(lang, "chat.compact.once_body") : oversizeReason === "bytes"
              ? t(lang, "chat.oversize.body_bytes", {
                  estimated: (estimatedBytes ?? 0).toLocaleString(),
                  limit: (limitBytes ?? 0).toLocaleString(),
                })
              : t(lang, "chat.oversize.body", {
                  estimated: estimatedTokens.toLocaleString(),
                  limit: limitTokens.toLocaleString(),
                })}
          </p>
          {largestAttachment && (largestTokens ?? 0) > 0 && (
            <div
              className="rounded-[8px] border px-3 py-2 font-code text-[11.5px]"
              style={{
                background: "var(--bg-card-soft)",
                borderColor: "var(--border)",
                color: "var(--text-primary)",
              }}
            >
              {t(lang, "chat.oversize.largest", {
                name: largestAttachment,
                tokens: (largestTokens ?? 0).toLocaleString(),
              })}
            </div>
          )}
        </div>

        <div
          className="flex items-center justify-end gap-2.5 border-t px-5 py-3.5"
          style={{ borderColor: "var(--border)" }}
        >
          <button
            ref={editBtnRef}
            type="button"
            onClick={onEdit}
            className="calm-ctl cursor-pointer rounded-[8px] border px-3.5 py-1.5 text-[12px] font-semibold"
            style={{
              background: "var(--accent)",
              borderColor: "var(--accent)",
              color: "var(--accent-text)",
            }}
          >
            {backLabel}
          </button>
          <button
            type="button"
            onClick={onSendAnyway}
            className="calm-ctl cursor-pointer rounded-[8px] border px-3.5 py-1.5 text-[12px] font-medium"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            {t(lang, compactOnly ? "chat.compact.once_confirm" : "chat.oversize.send_anyway_btn")}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
