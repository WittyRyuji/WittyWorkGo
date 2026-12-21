// Custom chat message right-click context menu (Ask / Quote / Copy / Link / Default App) and full-size image Lightbox.
import { useEffect, type RefObject } from "react";
import { createPortal } from "react-dom";
import {
  Copy,
  ExternalLink,
  Globe,
  Quote,
  Sparkles,
  TextSelect,
} from "lucide-react";
import { desktopApi } from "../../bridge/events";
import type { LanguageCode } from "../../bridge/types";

export interface ChatContextMenuState {
  x: number;
  y: number;
  selectedText: string;
  messageText: string;
  authorLabel: string;
  timestamp: string;
  linkUrl?: string;
  localPath?: string;
  isHtmlFile?: boolean;
  targetBubble?: HTMLElement | null;
}

export interface ChatContextMenuOverlayProps {
  lang: LanguageCode;
  liveBackend: boolean;
  mainAgentName: string;
  chatCtxMenu: ChatContextMenuState | null;
  chatCtxMenuRef: RefObject<HTMLDivElement | null>;
  setChatCtxMenu: (next: ChatContextMenuState | null) => void;
  attachChatContextChip: (kind: "ask" | "quote") => void;
  onOpenInEmbeddedBrowser?: (url: string) => void;
  lightboxImage: { src: string; name: string } | null;
  setLightboxImage: (next: { src: string; name: string } | null) => void;
}

export function ChatContextMenuOverlay({
  lang,
  liveBackend,
  mainAgentName,
  chatCtxMenu,
  chatCtxMenuRef,
  setChatCtxMenu,
  attachChatContextChip,
  onOpenInEmbeddedBrowser,
  lightboxImage,
  setLightboxImage,
}: ChatContextMenuOverlayProps) {
  useEffect(() => {
    if (!lightboxImage) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      setLightboxImage(null);
    };
    window.addEventListener("keydown", onEsc, true);
    return () => window.removeEventListener("keydown", onEsc, true);
  }, [lightboxImage, setLightboxImage]);

  return (
    <>
      {/* Custom Chat Message Right-Click Context Menu (#7: Copy / Quote / Ask, zero browser menu) */}
      {chatCtxMenu &&
        createPortal(
          <div
            ref={chatCtxMenuRef}
            data-chat-context-menu="true"
            data-witty-overlay="true"
            onContextMenu={(e) => e.preventDefault()}
            className="fixed z-[165] w-[236px] rounded-[9px] border p-1 text-[12px] select-none"
            style={{
              left: chatCtxMenu.x,
              top: chatCtxMenu.y,
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(18px)",
            }}
          >
            {(chatCtxMenu.linkUrl || chatCtxMenu.isHtmlFile) && (() => {
              const targetUrl =
                chatCtxMenu.linkUrl ||
                (chatCtxMenu.localPath
                  ? `file:///${chatCtxMenu.localPath
                      .replace(/\\/g, "/")
                      .replace(/^\/+/, "")
                      .split("/")
                      .map((seg, idx) => (idx === 0 && /^[A-Za-z]:$/.test(seg) ? seg : encodeURIComponent(seg)))
                      .join("/")}`
                  : "");
              const copyTarget = chatCtxMenu.linkUrl || chatCtxMenu.localPath || "";
              return (
                <>
                  <button
                    type="button"
                    data-chat-ctx-open-ext="true"
                    onClick={() => {
                      if (chatCtxMenu.linkUrl) {
                        if (liveBackend) {
                          void desktopApi.window.openExternalURL(chatCtxMenu.linkUrl).catch(() => {});
                        } else {
                          window.open(chatCtxMenu.linkUrl, "_blank", "noopener,noreferrer");
                        }
                      } else if (chatCtxMenu.localPath && liveBackend) {
                        void desktopApi.window.openLocalPath(chatCtxMenu.localPath).catch(() => {});
                      }
                      setChatCtxMenu(null);
                    }}
                    className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left"
                    style={{ color: "var(--text-primary)" }}
                  >
                    <ExternalLink className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                    <span className="truncate">
                      {lang === "zh-CN" ? "在外部浏览器打开" : "Open in External Browser"}
                    </span>
                  </button>
                  <button
                    type="button"
                    data-chat-ctx-open-embed="true"
                    onClick={() => {
                      if (targetUrl) {
                        onOpenInEmbeddedBrowser?.(targetUrl);
                      }
                      setChatCtxMenu(null);
                    }}
                    className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left"
                    style={{ color: "var(--text-primary)" }}
                  >
                    <Globe className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                    <span className="truncate">
                      {lang === "zh-CN" ? "在内部浏览器打开" : "Open in Embedded Browser"}
                    </span>
                  </button>
                  <button
                    type="button"
                    data-chat-ctx-copy-target="true"
                    onClick={async () => {
                      if (copyTarget) {
                        try {
                          await navigator.clipboard.writeText(copyTarget);
                        } catch {
                          // Ignore restricted clipboard permissions.
                        }
                      }
                      setChatCtxMenu(null);
                    }}
                    className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left"
                    style={{ color: "var(--text-body)" }}
                  >
                    <Copy className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--text-secondary)" }} />
                    <span className="truncate">
                      {chatCtxMenu.linkUrl
                        ? lang === "zh-CN"
                          ? "复制链接"
                          : "Copy Link"
                        : lang === "zh-CN"
                          ? "复制路径"
                          : "Copy Path"}
                    </span>
                  </button>
                  <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
                </>
              );
            })()}

            {!chatCtxMenu.linkUrl && chatCtxMenu.localPath && !chatCtxMenu.isHtmlFile && (
              <>
                <button
                  type="button"
                  data-chat-ctx-open-default="true"
                  onClick={() => {
                    if (chatCtxMenu.localPath && liveBackend) {
                      void desktopApi.window.openLocalPath(chatCtxMenu.localPath).catch(() => {});
                    }
                    setChatCtxMenu(null);
                  }}
                  className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left"
                  style={{ color: "var(--text-primary)" }}
                >
                  <ExternalLink className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  <span className="truncate">
                    {lang === "zh-CN" ? "用默认程序打开" : "Open with Default App"}
                  </span>
                </button>
                <button
                  type="button"
                  data-chat-ctx-copy-path="true"
                  onClick={async () => {
                    if (chatCtxMenu.localPath) {
                      try {
                        await navigator.clipboard.writeText(chatCtxMenu.localPath);
                      } catch {
                        // Ignore restricted clipboard permissions.
                      }
                    }
                    setChatCtxMenu(null);
                  }}
                  className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left"
                  style={{ color: "var(--text-body)" }}
                >
                  <Copy className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--text-secondary)" }} />
                  <span className="truncate">
                    {lang === "zh-CN" ? "复制路径" : "Copy Path"}
                  </span>
                </button>
                <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />
              </>
            )}

            <button
              type="button"
              data-chat-ctx-ask="true"
              onClick={() => attachChatContextChip("ask")}
              className="calm-ctl flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left font-medium"
              style={{ color: "var(--accent-ink)", background: "var(--accent-tint)" }}
            >
              <Sparkles className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
              <span className="truncate">
                {chatCtxMenu.selectedText
                  ? lang === "zh-CN"
                    ? `向 ${mainAgentName} 追问选中内容`
                    : `Ask ${mainAgentName} about selection`
                  : lang === "zh-CN"
                    ? `向 ${mainAgentName} 追问此消息`
                    : `Ask ${mainAgentName} about message`}
              </span>
            </button>

            <button
              type="button"
              data-chat-ctx-quote="true"
              onClick={() => attachChatContextChip("quote")}
              className="calm-ctl mt-0.5 flex w-full cursor-pointer items-center gap-2 rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-primary)" }}
            >
              <Quote className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
              <span className="truncate">
                {chatCtxMenu.selectedText
                  ? lang === "zh-CN"
                    ? "引用选中内容"
                    : "Quote Selection"
                  : lang === "zh-CN"
                    ? "引用整条消息"
                    : "Quote Message"}
              </span>
            </button>

            <div className="my-1 border-t" style={{ borderColor: "var(--border)" }} />

            <button
              type="button"
              data-chat-ctx-copy="true"
              onClick={async () => {
                const toCopy = chatCtxMenu.selectedText || chatCtxMenu.messageText;
                if (toCopy) {
                  try {
                    await navigator.clipboard.writeText(toCopy);
                  } catch {
                    // Ignore restricted clipboard permissions.
                  }
                }
                setChatCtxMenu(null);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <Copy className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>
                  {chatCtxMenu.selectedText
                    ? lang === "zh-CN"
                      ? "复制选中"
                      : "Copy Selection"
                    : lang === "zh-CN"
                      ? "复制消息"
                      : "Copy Message"}
                </span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+C
              </span>
            </button>

            <button
              type="button"
              data-chat-ctx-select-all="true"
              onClick={() => {
                const sel = window.getSelection();
                const bubble =
                  chatCtxMenu.targetBubble ??
                  document.elementFromPoint(chatCtxMenu.x, chatCtxMenu.y)?.closest("[data-chat-msg-bubble]");
                if (sel && bubble) {
                  const range = document.createRange();
                  range.selectNodeContents(bubble);
                  sel.removeAllRanges();
                  sel.addRange(range);
                }
                setChatCtxMenu(null);
              }}
              className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[6px] px-2.5 py-1.5 text-left"
              style={{ color: "var(--text-body)" }}
            >
              <span className="flex items-center gap-2">
                <TextSelect className="h-3.5 w-3.5" style={{ color: "var(--text-secondary)" }} />
                <span>{lang === "zh-CN" ? "全选消息" : "Select Message"}</span>
              </span>
              <span className="font-code text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                Ctrl+A
              </span>
            </button>
          </div>,
          document.body,
        )}

      {/* Full-size Image Attachment Lightbox */}
      {lightboxImage &&
        createPortal(
          <div
            role="dialog"
            aria-modal="true"
            data-witty-overlay="true"
            aria-label={lightboxImage.name}
            onClick={() => setLightboxImage(null)}
            className="fixed inset-0 z-[260] flex items-center justify-center p-6 select-none"
            style={{ background: "rgba(10, 12, 18, 0.78)", backdropFilter: "blur(6px)" }}
          >
            <div
              onClick={(e) => e.stopPropagation()}
              className="relative flex max-h-[90vh] max-w-[90vw] flex-col items-center gap-2"
            >
              <img
                src={lightboxImage.src}
                alt={lightboxImage.name}
                className="max-h-[82vh] max-w-[88vw] rounded-[12px] border object-contain"
                style={{ borderColor: "rgba(255,255,255,0.16)", boxShadow: "0 20px 60px rgba(0,0,0,0.5)" }}
              />
              <div className="flex items-center gap-3 text-[12px] text-white/85">
                <span className="font-code max-w-[60vw] truncate">{lightboxImage.name}</span>
                <button
                  type="button"
                  onClick={() => setLightboxImage(null)}
                  className="cursor-pointer rounded-md border border-white/20 bg-white/10 px-2.5 py-0.5 text-[11.5px] hover:bg-white/20"
                >
                  {lang === "zh-CN" ? "关闭" : "Close"}
                </button>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </>
  );
}