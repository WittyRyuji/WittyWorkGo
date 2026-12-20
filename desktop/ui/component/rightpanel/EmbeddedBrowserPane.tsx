// RightPanel Embedded Browser Pane: multi-tab browser toolbar, AG-style slim progress bar, native WebView2 dock host, and iframe guard.
import type { Dispatch, MutableRefObject, Ref, SetStateAction } from "react";
import {
  ArrowLeft,
  ArrowRight,
  ExternalLink,
  Globe,
  Loader2,
  Plus,
  RotateCw,
  ShieldAlert,
} from "lucide-react";
import type { LanguageCode } from "../../bridge/types";

export interface BrowserHistoryEntry {
  stack: string[];
  idx: number;
}

export interface BrowserProbeState {
  url: string;
  loading: boolean;
  embeddable: boolean;
  title?: string;
  reason?: string;
}

export interface EmbeddedBrowserPaneProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  activeBrowserId: string;
  currentBrowserUrl: string;
  isHttpBrowserUrl: boolean;
  useNativeDockedBrowser: boolean;
  embeddedBrowserObscured: boolean;
  browserLoading: boolean;
  browserProgress: number;
  browserInput: string;
  setBrowserInput: (val: string) => void;
  browserReloadKey: number;
  setBrowserReloadKey: Dispatch<SetStateAction<number>>;
  activeBrowserHistory: BrowserHistoryEntry;
  setBrowserHistories: Dispatch<SetStateAction<Record<string, BrowserHistoryEntry>>>;
  browserProbe: BrowserProbeState;
  probeCacheRef: MutableRefObject<Map<string, { embeddable: boolean; title?: string; reason?: string }>>;
  browserHostRef: Ref<HTMLDivElement>;
  previewSrcDoc: string;
  deriveBrowserTitle: (url: string) => string;
  navigateBrowser: (rawUrl: string) => void;
  onAddBrowserTab: (initialUrl?: string) => void;
  onUpdateBrowserTab: (
    moduleId: string,
    patch: { url?: string; title?: string; loading?: boolean; progress?: number },
  ) => void;
  onEmbeddedBrowserNav?: (tabId: string, action: "back" | "forward" | "reload") => void;
  onOpenExternalURL?: (url: string) => void;
}

export function EmbeddedBrowserPane({
  lang,
  resolvedTheme,
  activeBrowserId,
  currentBrowserUrl,
  isHttpBrowserUrl,
  useNativeDockedBrowser,
  embeddedBrowserObscured,
  browserLoading,
  browserProgress,
  browserInput,
  setBrowserInput,
  browserReloadKey,
  setBrowserReloadKey,
  activeBrowserHistory,
  setBrowserHistories,
  browserProbe,
  probeCacheRef,
  browserHostRef,
  previewSrcDoc,
  deriveBrowserTitle,
  navigateBrowser,
  onAddBrowserTab,
  onUpdateBrowserTab,
  onEmbeddedBrowserNav,
  onOpenExternalURL,
}: EmbeddedBrowserPaneProps) {
  return (
          <div className="flex min-h-0 flex-1 flex-col">
            <div
              className="relative flex shrink-0 flex-col gap-2 border-b px-3.5 py-2.5"
              style={{ borderColor: "var(--border)", background: "var(--bg-card-soft)" }}
            >
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  disabled={!useNativeDockedBrowser && activeBrowserHistory.idx <= 0}
                  onClick={() => {
                    if (useNativeDockedBrowser && onEmbeddedBrowserNav && activeBrowserId) {
                      onEmbeddedBrowserNav(activeBrowserId, "back");
                      return;
                    }
                    const nextIdx = Math.max(0, activeBrowserHistory.idx - 1);
                    const nextUrl = activeBrowserHistory.stack[nextIdx] || "wittyworkgo://preview";
                    setBrowserHistories((prev) => ({
                      ...prev,
                      [activeBrowserId]: { stack: activeBrowserHistory.stack, idx: nextIdx },
                    }));
                    setBrowserInput(nextUrl);
                    onUpdateBrowserTab(activeBrowserId, { url: nextUrl, title: deriveBrowserTitle(nextUrl) });
                  }}
                  title={lang === "zh-CN" ? "后退" : "Back"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border disabled:opacity-35"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ArrowLeft className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  disabled={
                    !useNativeDockedBrowser &&
                    activeBrowserHistory.idx >= activeBrowserHistory.stack.length - 1
                  }
                  onClick={() => {
                    if (useNativeDockedBrowser && onEmbeddedBrowserNav && activeBrowserId) {
                      onEmbeddedBrowserNav(activeBrowserId, "forward");
                      return;
                    }
                    const nextIdx = Math.min(
                      activeBrowserHistory.stack.length - 1,
                      activeBrowserHistory.idx + 1,
                    );
                    const nextUrl = activeBrowserHistory.stack[nextIdx] || "wittyworkgo://preview";
                    setBrowserHistories((prev) => ({
                      ...prev,
                      [activeBrowserId]: { stack: activeBrowserHistory.stack, idx: nextIdx },
                    }));
                    setBrowserInput(nextUrl);
                    onUpdateBrowserTab(activeBrowserId, { url: nextUrl, title: deriveBrowserTitle(nextUrl) });
                  }}
                  title={lang === "zh-CN" ? "前进" : "Forward"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border disabled:opacity-35"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ArrowRight className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => {
                    if (useNativeDockedBrowser && onEmbeddedBrowserNav && activeBrowserId) {
                      onUpdateBrowserTab(activeBrowserId, { loading: true, progress: 20 });
                      onEmbeddedBrowserNav(activeBrowserId, "reload");
                      return;
                    }
                    probeCacheRef.current.delete(currentBrowserUrl);
                    onUpdateBrowserTab(activeBrowserId, { loading: isHttpBrowserUrl, progress: 22 });
                    setBrowserReloadKey((k) => k + 1);
                  }}
                  title={lang === "zh-CN" ? "刷新页面" : "Reload"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <RotateCw className={`h-3.5 w-3.5 ${browserLoading ? "animate-spin" : ""}`} />
                </button>

                <form
                  className="flex min-w-0 flex-1 items-center gap-1.5 rounded-md border px-2.5 py-1"
                  style={{
                    background: "var(--bg-card)",
                    borderColor: browserLoading ? "var(--border-active)" : "var(--border-strong)",
                  }}
                  onSubmit={(e) => {
                    e.preventDefault();
                    navigateBrowser(browserInput);
                  }}
                >
                  {browserLoading ? (
                    <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" style={{ color: "var(--accent)" }} />
                  ) : (
                    <Globe className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--accent)" }} />
                  )}
                  <input
                    type="text"
                    value={browserInput}
                    onChange={(e) => setBrowserInput(e.target.value)}
                    placeholder="https://... or http://127.0.0.1:..."
                    className="font-code min-w-0 flex-1 bg-transparent text-[11.5px] outline-none"
                    style={{ color: "var(--text-primary)" }}
                  />
                  {browserLoading && (
                    <span
                      data-browser-loading-pill="true"
                      className="font-code shrink-0 rounded-full px-1.5 py-0 text-[9.5px] font-medium"
                      style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                    >
                      {lang === "zh-CN" ? `加载中 ${Math.min(99, Math.round(browserProgress))}%` : `${Math.min(99, Math.round(browserProgress))}%`}
                    </span>
                  )}
                </form>

                <button
                  type="button"
                  onClick={() => onAddBrowserTab()}
                  title={lang === "zh-CN" ? "新建浏览器标签" : "New Browser Tab"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>

                <button
                  type="button"
                  onClick={() => {
                    const target = currentBrowserUrl.startsWith("http")
                      ? currentBrowserUrl
                      : "http://127.0.0.1:5173/";
                    if (onOpenExternalURL) {
                      onOpenExternalURL(target);
                    } else {
                      window.open(target, "_blank", "noopener,noreferrer");
                    }
                  }}
                  title={lang === "zh-CN" ? "在系统浏览器中打开" : "Open in System Browser"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md border"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-secondary)" }}
                >
                  <ExternalLink className="h-3.5 w-3.5" />
                </button>
              </div>

              <div className="flex flex-wrap items-center gap-1.5 text-[10.5px]">
                {[
                  { label: lang === "zh-CN" ? "本地预览" : "Local Preview", url: "wittyworkgo://preview" },
                  { label: "Local :5173", url: "http://127.0.0.1:5173" },
                  { label: "Local :8080", url: "http://127.0.0.1:8080" },
                  { label: "WittyWorkGo GitHub", url: "https://github.com/WittyRyuji/WittyWorkGo" },
                ].map((bm) => (
                  <button
                    key={bm.url}
                    type="button"
                    onClick={() => navigateBrowser(bm.url)}
                    className="calm-ctl cursor-pointer rounded-full border px-2 py-0.5 font-medium"
                    style={{
                      background: currentBrowserUrl === bm.url ? "var(--accent-tint)" : "var(--bg-card)",
                      borderColor: currentBrowserUrl === bm.url ? "var(--border-active)" : "var(--border)",
                      color: currentBrowserUrl === bm.url ? "var(--accent-ink)" : "var(--text-secondary)",
                    }}
                  >
                    {bm.label}
                  </button>
                ))}
              </div>

              {/* AG-Style Slim Linear Loading Progress Bar flush along bottom of browser toolbar */}
              <div
                aria-hidden="true"
                data-browser-progress-bar="true"
                className="pointer-events-none absolute right-0 bottom-0 left-0 h-[2.5px] overflow-hidden transition-opacity duration-300"
                style={{
                  opacity: browserLoading ? 1 : 0,
                  background: "var(--lightbar-track)",
                }}
              >
                <div
                  className="h-full transition-[width] duration-200 ease-out"
                  style={{
                    width: `${Math.max(8, Math.min(100, browserProgress || 18))}%`,
                    background: "linear-gradient(90deg, var(--accent) 0%, #60A5FA 100%)",
                    boxShadow: "0 0 8px var(--accent-glow)",
                  }}
                />
              </div>
            </div>

            <div className="relative min-h-0 flex-1 overflow-hidden" style={{ background: "var(--bg-main)" }}>
              {currentBrowserUrl === "wittyworkgo://preview" ? (
                <iframe
                  key={`preview-${browserReloadKey}-${resolvedTheme}`}
                  title="Built-in WittyWorkGo Local Preview"
                  sandbox="allow-scripts"
                  className="h-full w-full border-0"
                  srcDoc={previewSrcDoc}
                />
              ) : useNativeDockedBrowser ? (
                <div className="h-full w-full pr-[4px] pb-[4px]">
                  <div
                    ref={browserHostRef}
                    data-native-browser-host="true"
                    className="flex h-full w-full flex-col items-center justify-center gap-2 p-6 text-center select-none"
                    style={{ background: "var(--bg-card)" }}
                  >
                    <Globe className="h-5 w-5 opacity-60" style={{ color: "var(--accent)" }} />
                    <div className="text-[12px] font-medium" style={{ color: "var(--text-secondary)" }}>
                      {embeddedBrowserObscured
                        ? lang === "zh-CN"
                          ? "弹窗打开时已暂时收起内嵌网页视图"
                          : "Embedded web view paused while modal is open"
                        : lang === "zh-CN"
                          ? "正在右侧栏原生 WebView2 中渲染页面…"
                          : "Rendering natively inside right-panel WebView2…"}
                    </div>
                    <div
                      className="font-code max-w-full truncate px-4 text-[10.5px]"
                      style={{ color: "var(--text-faint)" }}
                    >
                      {currentBrowserUrl}
                    </div>
                  </div>
                </div>
              ) : browserProbe.loading && browserProbe.url === currentBrowserUrl ? (
                <div className="flex h-full flex-col items-center justify-center gap-2.5 p-6 text-center select-none">
                  <RotateCw className="h-5 w-5 animate-spin" style={{ color: "var(--accent)" }} />
                  <div className="text-[12px] font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "正在探测页面内嵌策略..." : "Checking page embed policy..."}
                  </div>
                </div>
              ) : !browserProbe.embeddable && browserProbe.url === currentBrowserUrl ? (
                <div
                  data-browser-guard="true"
                  className="flex h-full flex-col items-center justify-center p-6 select-none"
                >
                  <div
                    className="w-full max-w-[360px] space-y-3.5 rounded-[12px] border p-5 text-left"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      boxShadow: "var(--shadow-card)",
                    }}
                  >
                    <div className="flex items-start gap-3">
                      <div
                        className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border"
                        style={{
                          background: "var(--accent-tint)",
                          borderColor: "var(--border-active)",
                          color: "var(--accent)",
                        }}
                      >
                        <ShieldAlert className="h-4.5 w-4.5" />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          {browserProbe.title || currentBrowserUrl}
                        </div>
                        <div className="font-code mt-0.5 truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                          {currentBrowserUrl}
                        </div>
                      </div>
                    </div>

                    <p className="text-[12px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "当前处于浏览器预览模式，目标站点设置了防 iframe 嵌套头（桌面原生版会直接在右侧栏内嵌 WebView2 渲染）。可点击下方在系统浏览器中打开。"
                        : "In standalone browser preview, this site blocks iframe embedding (native WittyWorkGo Desktop renders it directly inside this panel via docked WebView2)."}
                    </p>

                    {browserProbe.reason && (
                      <div
                        className="font-code rounded-[7px] border px-2.5 py-1.5 text-[10.5px]"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border)",
                          color: "var(--text-faint)",
                        }}
                      >
                        {browserProbe.reason}
                      </div>
                    )}

                    <div className="flex flex-col gap-2 pt-1">
                      <button
                        type="button"
                        onClick={() => {
                          if (onOpenExternalURL) {
                            onOpenExternalURL(currentBrowserUrl);
                          } else {
                            window.open(currentBrowserUrl, "_blank", "noopener,noreferrer");
                          }
                        }}
                        className="calm-ctl inline-flex w-full cursor-pointer items-center justify-center gap-2 rounded-[8px] border px-3 py-2 text-[12px] font-semibold"
                        style={{
                          background: "var(--accent)",
                          borderColor: "var(--accent)",
                          color: "var(--accent-text)",
                        }}
                      >
                        <ExternalLink className="h-3.5 w-3.5" />
                        <span>
                          {lang === "zh-CN" ? "在系统浏览器中打开" : "Open in System Browser"}
                        </span>
                      </button>
                    </div>
                  </div>
                </div>
              ) : (
                <iframe
                  key={`ext-${activeBrowserId}-${currentBrowserUrl}-${browserReloadKey}`}
                  title="Embedded Browser Frame"
                  src={currentBrowserUrl}
                  onLoad={() => {
                    if (activeBrowserId) {
                      onUpdateBrowserTab(activeBrowserId, { loading: false, progress: 100 });
                    }
                  }}
                  sandbox="allow-scripts allow-same-origin allow-forms"
                  className="h-full w-full border-0 bg-white"
                />
              )}
            </div>
          </div>
  );
}
