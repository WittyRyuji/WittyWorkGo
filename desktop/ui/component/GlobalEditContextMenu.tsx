// Native frameless window edge/corner resize handles and global native-style edit/copy context menu.
import type { RefObject } from "react";
import { createPortal } from "react-dom";
import { ClipboardPaste, Copy, Scissors, TextSelect } from "lucide-react";
import { desktopApi } from "../bridge/client";
import type { InterfaceSettings } from "../bridge/types";

export interface GlobalEditContextMenuState {
  x: number;
  y: number;
  kind: "editable" | "selection";
  selectedText: string;
  targetEl?: HTMLInputElement | HTMLTextAreaElement;
}

export interface GlobalWindowChromeOverlaysProps {
  isNativeWails: boolean;
  windowMaximized: boolean;
  settings: InterfaceSettings;
  globalCtxMenu: GlobalEditContextMenuState | null;
  setGlobalCtxMenu: (next: GlobalEditContextMenuState | null) => void;
  globalCtxMenuRef: RefObject<HTMLDivElement | null>;
}

export function GlobalWindowChromeOverlays({
  isNativeWails,
  windowMaximized,
  settings,
  globalCtxMenu,
  setGlobalCtxMenu,
  globalCtxMenuRef,
}: GlobalWindowChromeOverlaysProps) {
  return (
    <>
      {isNativeWails && !windowMaximized && (
        <>
          <div
            data-window-resize="e"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("e");
              }
            }}
            className="fixed top-[40px] right-0 bottom-[22px] z-[94] w-[7px] cursor-ew-resize"
          />
          <div
            data-window-resize="w"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("w");
              }
            }}
            className="fixed top-[40px] bottom-[18px] left-0 z-[94] w-[6px] cursor-ew-resize"
          />
          <div
            data-window-resize="s"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("s");
              }
            }}
            className="fixed right-[22px] bottom-0 left-[18px] z-[94] h-[7px] cursor-ns-resize"
          />
          <div
            data-window-resize="sw"
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("sw");
              }
            }}
            className="fixed bottom-0 left-0 z-[95] h-[18px] w-[18px] cursor-nesw-resize"
          />
          <div
            data-window-resize="se"
            title={settings.language === "zh-CN" ? "拖动调整窗口大小" : "Drag to resize window"}
            onPointerDown={(e) => {
              if (e.button === 0) {
                e.preventDefault();
                void desktopApi.window.startResize("se");
              }
            }}
            className="group fixed right-0 bottom-0 z-[95] flex h-[22px] w-[22px] cursor-nwse-resize items-end justify-end p-[3px]"
          >
            <svg
              width="12"
              height="12"
              viewBox="0 0 12 12"
              fill="none"
              className="opacity-35 transition-opacity group-hover:opacity-85"
              style={{ color: "var(--text-secondary)" }}
            >
              <path d="M11 3L3 11M11 7L7 11" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
            </svg>
          </div>
        </>
      )}

      {globalCtxMenu &&
        createPortal(
          <div
            ref={globalCtxMenuRef}
            data-global-edit-menu="true"
            onContextMenu={(e) => e.preventDefault()}
            className="fixed z-[180] w-[192px] rounded-[9px] border p-1 text-[12px] select-none"
            style={{
              left: globalCtxMenu.x,
              top: globalCtxMenu.y,
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(18px)",
            }}
          >
            {globalCtxMenu.kind === "editable" && globalCtxMenu.targetEl ? (
              <>
                <button
                  type="button"
                  disabled={!globalCtxMenu.selectedText || Boolean(globalCtxMenu.targetEl?.readOnly)}
                  onClick={async () => {
                    const el = globalCtxMenu.targetEl;
                    if (el && !el.readOnly && globalCtxMenu.selectedText) {
                      try {
                        await navigator.clipboard.writeText(globalCtxMenu.selectedText);
                      } catch {
                        // Ignore clipboard denial.
                      }
                      const start = el.selectionStart ?? 0;
                      const end = el.selectionEnd ?? 0;
                      const nextVal = el.value.slice(0, start) + el.value.slice(end);
                      const proto =
                        el instanceof HTMLTextAreaElement
                          ? HTMLTextAreaElement.prototype
                          : HTMLInputElement.prototype;
                      Object.getOwnPropertyDescriptor(proto, "value")?.set?.call(el, nextVal);
                      el.focus();
                      try {
                        el.setSelectionRange(start, start);
                      } catch {
                        // Ignore inputs (e.g. number/email) that do not support setSelectionRange.
                      }
                      el.dispatchEvent(new Event("input", { bubbles: true }));
                    }
                    setGlobalCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <Scissors className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "剪切" : "Cut"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+X
                  </span>
                </button>
                <button
                  type="button"
                  disabled={!globalCtxMenu.selectedText}
                  onClick={async () => {
                    if (globalCtxMenu.selectedText) {
                      try {
                        await navigator.clipboard.writeText(globalCtxMenu.selectedText);
                      } catch {
                        // Ignore clipboard denial.
                      }
                    }
                    setGlobalCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <Copy className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "复制" : "Copy"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+C
                  </span>
                </button>
                <button
                  type="button"
                  disabled={Boolean(globalCtxMenu.targetEl?.readOnly)}
                  onClick={async () => {
                    const el = globalCtxMenu.targetEl;
                    setGlobalCtxMenu(null);
                    if (!el || el.readOnly) return;
                    let pastedText = "";
                    try {
                      pastedText = await navigator.clipboard.readText();
                    } catch {
                      // Clipboard may contain an image instead of plain text; inspect binary items below.
                    }
                    try {
                      if (pastedText) {
                        const start = el.selectionStart ?? el.value.length;
                        const end = el.selectionEnd ?? el.value.length;
                        const nextVal = el.value.slice(0, start) + pastedText + el.value.slice(end);
                        const proto =
                          el instanceof HTMLTextAreaElement
                            ? HTMLTextAreaElement.prototype
                            : HTMLInputElement.prototype;
                        Object.getOwnPropertyDescriptor(proto, "value")?.set?.call(el, nextVal);
                        el.focus({ preventScroll: true });
                        const caret = start + pastedText.length;
                        try {
                          el.setSelectionRange(caret, caret);
                        } catch {
                          // Ignore inputs (e.g. number/email) that do not support setSelectionRange.
                        }
                        el.dispatchEvent(new Event("input", { bubbles: true }));
                      } else if (typeof navigator !== "undefined" && typeof navigator.clipboard?.read === "function") {
                        const clipItems = await navigator.clipboard.read();
                        const pastedImages: File[] = [];
                        for (const item of clipItems) {
                          const imgType = item.types.find((tp) => tp.startsWith("image/"));
                          if (!imgType) continue;
                          const blob = await item.getType(imgType);
                          const ext = imgType.split("/")[1]?.replace(/[^a-z0-9]/gi, "") || "png";
                          pastedImages.push(
                            new File([blob], `clipboard-${Date.now()}.${ext}`, { type: imgType }),
                          );
                        }
                        if (
                          pastedImages.length > 0 &&
                          !el.closest('[role="dialog"]') &&
                          !document.querySelector('[role="dialog"]')
                        ) {
                          window.dispatchEvent(
                            new CustomEvent("witty-paste-files", { detail: { files: pastedImages } }),
                          );
                        }
                      }
                    } catch {
                      // Ignore clipboard read denial.
                    } finally {
                      window.requestAnimationFrame(() => el.focus({ preventScroll: true }));
                    }
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left disabled:cursor-not-allowed disabled:opacity-40"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <ClipboardPaste className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "粘贴" : "Paste"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+V
                  </span>
                </button>
                <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                <button
                  type="button"
                  onClick={() => {
                    const el = globalCtxMenu.targetEl;
                    if (el) {
                      el.focus();
                      el.select();
                    }
                    setGlobalCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
                  style={{ color: "var(--text-body)" }}
                >
                  <span className="flex items-center gap-2">
                    <TextSelect className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                    <span>{settings.language === "zh-CN" ? "全选" : "Select All"}</span>
                  </span>
                  <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                    Ctrl+A
                  </span>
                </button>
              </>
            ) : (
              <button
                type="button"
                onClick={async () => {
                  if (globalCtxMenu.selectedText) {
                    try {
                      await navigator.clipboard.writeText(globalCtxMenu.selectedText);
                    } catch {
                      // Ignore clipboard denial.
                    }
                  }
                  setGlobalCtxMenu(null);
                }}
                className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
                style={{ color: "var(--text-body)" }}
              >
                <span className="flex items-center gap-2">
                  <Copy className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                  <span>{settings.language === "zh-CN" ? "复制选中" : "Copy Selection"}</span>
                </span>
                <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                  Ctrl+C
                </span>
              </button>
            )}
          </div>,
          document.body,
        )}
    </>
  );
}
