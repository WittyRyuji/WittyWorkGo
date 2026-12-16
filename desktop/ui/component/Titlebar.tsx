import { useEffect, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { Copy, Minus, Plus, RefreshCw, Settings2, Square, X } from "lucide-react";
import type { LanguageCode, SessionRecord, WorkspaceMode } from "../bridge/types";
import { t } from "../bridge/locale";

export type AafServiceState = "online" | "unconfigured" | "error";

interface TitlebarProps {
  lang: LanguageCode;
  leftWidth: number;
  openTabIds: string[];
  sessions: SessionRecord[];
  activeSessionId: string;
  mode: WorkspaceMode;
  irisActive: boolean;
  aafServiceState: AafServiceState;
  aafDetail?: {
    addr?: string;
    activePackName?: string;
    errorText?: string;
  };
  onToggleIris: () => void;
  onProbeAaf?: () => Promise<void> | void;
  onOpenAafSettings?: () => void;
  onWindowMinimize?: () => void;
  onWindowToggleMaximize?: () => void;
  onWindowClose?: () => void;
  windowMaximized?: boolean;
  onSelectTab: (id: string) => void;
  onCloseTab: (id: string) => void;
  onNewTab: () => void;
  onChangeMode: (mode: WorkspaceMode) => void;
  onIrisPopoverOpenChange?: (open: boolean) => void;
}

export function Titlebar({
  lang,
  leftWidth,
  openTabIds,
  sessions,
  activeSessionId,
  mode,
  irisActive,
  aafServiceState,
  aafDetail,
  onToggleIris,
  onProbeAaf,
  onOpenAafSettings,
  onWindowMinimize,
  onWindowToggleMaximize,
  onWindowClose,
  windowMaximized = false,
  onSelectTab,
  onCloseTab,
  onNewTab,
  onChangeMode,
  onIrisPopoverOpenChange,
}: TitlebarProps) {
  const [sweepingKey, setSweepingKey] = useState<string>("");
  const [irisPopoverOpen, setIrisPopoverOpen] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const irisWrapRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    onIrisPopoverOpenChange?.(irisPopoverOpen);
  }, [irisPopoverOpen, onIrisPopoverOpenChange]);

  useEffect(() => {
    if (!irisPopoverOpen) return;
    const onDown = (e: MouseEvent) => {
      if (irisWrapRef.current && !irisWrapRef.current.contains(e.target as Node)) {
        setIrisPopoverOpen(false);
      }
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape") setIrisPopoverOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onEsc);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onEsc);
    };
  }, [irisPopoverOpen]);

  const fireSweep = (key: string) => {
    setSweepingKey("");
    requestAnimationFrame(() => setSweepingKey(key));
  };

  const sessionMap = new Map(sessions.map((s) => [s.id, s]));

  return (
    <header
      className="wails-drag relative z-50 flex h-[42px] shrink-0 select-none items-end border-b"
      onDoubleClick={(e) => {
        const el = e.target as HTMLElement | null;
        if (el?.closest(".wails-no-drag, button, input, a")) return;
        onWindowToggleMaximize?.();
      }}
      style={{
        background: "var(--bg-titlebar-solid)",
        borderColor: "var(--border)",
      }}
    >
      {/* Far-left: Legacy app icon + Brand wordmark strictly midline-aligned (#33) */}
      <div
        className="flex h-[42px] shrink-0 items-center gap-2.5 px-4"
        style={{ width: `${leftWidth}px` }}
      >
        <img
          src="./icon/app_icon.png"
          alt={t(lang, "app.name")}
          width={20}
          height={20}
          draggable={false}
          className="block h-[20px] w-[20px] shrink-0 rounded-[4px] border object-cover"
          style={{ borderColor: "var(--border-strong)" }}
        />
        <span
          className="brand-wordmark inline-flex h-[20px] items-center text-[15px] leading-none font-semibold"
          style={{ color: "var(--text-primary)", paddingTop: "1px" }}
        >
          {t(lang, "app.name")}
        </span>
      </div>

      {/* Middle: Seamless gap-0 Chrome Tabs on deeper titlebar strip (never renders phantom draft-session tab) */}
      <div className="flex h-[42px] min-w-0 flex-1 items-end gap-0 overflow-hidden pl-0 pr-2">
        {(() => {
          const visibleTabIds = openTabIds.filter(
            (tid) => tid !== "draft-session" && sessionMap.has(tid),
          );
          return (
            <AnimatePresence initial={false}>
              {visibleTabIds.map((tabId, idx) => {
                const sess = sessionMap.get(tabId);
                if (!sess) return null;
                const active = tabId === activeSessionId;
                const nextId = visibleTabIds[idx + 1];
                const showDivider = !active && nextId && nextId !== activeSessionId;
                const isError = sess.runState === "error";
                const isWorking = sess.runState === "working";
                const isAsking = sess.runState === "asking";

                return (
                  <motion.div
                    key={tabId}
                    layout="position"
                    initial={{ maxWidth: 0, opacity: 0 }}
                    animate={{ maxWidth: 210, opacity: 1 }}
                    exit={{ maxWidth: 0, opacity: 0 }}
                    transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
                    className="wails-no-drag flex h-[34px] items-center overflow-hidden"
                  >
                    <button
                      type="button"
                      data-sweeping={sweepingKey === `tab:${tabId}` ? "true" : "false"}
                      onClick={() => {
                        onSelectTab(tabId);
                        fireSweep(`tab:${tabId}`);
                      }}
                      className={`border-flow-only group mb-[-1px] flex h-[34px] max-w-[200px] cursor-pointer items-center gap-2 rounded-t-[8px] px-3 text-[12.5px] outline-none focus:outline-none transition-colors duration-150 ${
                        active ? "relative z-10 border border-b-0" : "hover:bg-[var(--bg-hover)]"
                      }`}
                      style={{
                        background: active ? "var(--bg-tab-active)" : "transparent",
                        borderColor: active ? "var(--border-tab-active)" : "transparent",
                        boxShadow: active ? "var(--shadow-tab-active)" : "none",
                        color: active ? "var(--text-primary)" : "var(--text-secondary)",
                        fontWeight: active ? 600 : 450,
                      }}
                    >
                      {/* Pure Status Indicator Dot ONLY: Working=blinking blue, Error=blinking red, Asking=orange, Opened/Ready=green Online */}
                      {isWorking || isError ? (
                        <span className="relative flex h-2 w-2 shrink-0 items-center justify-center">
                          <span
                            className="absolute inset-0 animate-ping rounded-full opacity-75"
                            style={{ background: isError ? "#D13B4B" : "#1A73E8" }}
                          />
                          <span
                            className="relative h-2 w-2 animate-pulse rounded-full"
                            style={{ background: isError ? "#D13B4B" : "#1A73E8" }}
                          />
                        </span>
                      ) : isAsking ? (
                        <span
                          className="h-2 w-2 shrink-0 rounded-full"
                          style={{ background: "#F59E0B" }}
                        />
                      ) : (
                        <span
                          title={lang === "zh-CN" ? "在线" : "Online"}
                          className="h-2 w-2 shrink-0 rounded-full"
                          style={{ background: "#10A37F" }}
                        />
                      )}

                      <span className="truncate leading-none">{sess.title}</span>

                      <span
                        role="button"
                        tabIndex={-1}
                        aria-label="Close tab"
                        onClick={(e) => {
                          e.stopPropagation();
                          onCloseTab(tabId);
                        }}
                        className="ml-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded opacity-60 transition-opacity hover:bg-[var(--bg-hover)] hover:opacity-100"
                      >
                        <X className="h-3.5 w-3.5" />
                      </span>
                    </button>
                    {showDivider && (
                      <span
                        className="h-[16px] w-px shrink-0"
                        style={{ background: "var(--border-strong)" }}
                      />
                    )}
                  </motion.div>
                );
              })}
            </AnimatePresence>
          );
        })()}

        {/* New Tab "+" matching exact 14px icon & 34px tab axis height (#34) */}
        <div className="wails-no-drag ml-1 flex h-[34px] shrink-0 items-center">
          <button
            type="button"
            data-titlebar-new-tab-btn="true"
            title={t(lang, "tab.new")}
            aria-label={t(lang, "tab.new")}
            onClick={onNewTab}
            className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded-md"
            style={{
              background: activeSessionId === "draft-session" ? "var(--accent-tint)" : "transparent",
              color: activeSessionId === "draft-session" ? "var(--accent-ink)" : "var(--text-secondary)",
            }}
          >
            <Plus className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {/* Far-right: Circular status-tinted Iris silhouette button + Standard | PRO switch */}
      <div className="wails-no-drag flex h-[42px] shrink-0 items-center gap-2.5 pr-3.5">
        {(() => {
          const hasError = sessions.some((s) => s.runState === "error");
          const hasAsking = sessions.some((s) => s.runState === "asking");
          const hasWorking = sessions.some((s) => s.runState === "working");
          const hasDone = sessions.some((s) => s.runState === "done");
          const irisStatus = hasError
            ? {
                label: lang === "zh-CN" ? "异常待排查" : "Error",
                gradient: "var(--iris-err-grad)",
                border: "var(--iris-err-border)",
                bg: "var(--iris-err-bg)",
                badgeBg: "var(--iris-err-badge-bg)",
                badgeInk: "var(--iris-err-badge-ink)",
              }
            : hasAsking
              ? {
                  label: lang === "zh-CN" ? "等待确认" : "Asking",
                  gradient: "var(--iris-ask-grad)",
                  border: "var(--iris-ask-border)",
                  bg: "var(--iris-ask-bg)",
                  badgeBg: "var(--iris-ask-bg)",
                  badgeInk: "var(--iris-ask-badge-ink)",
                }
              : hasWorking
                ? {
                    label: lang === "zh-CN" ? "运行中" : "Working",
                    gradient: "var(--iris-work-grad)",
                    border: "var(--iris-work-border)",
                    bg: "var(--iris-work-bg)",
                    badgeBg: "var(--iris-work-bg)",
                    badgeInk: "var(--iris-work-badge-ink)",
                  }
                : hasDone
                  ? {
                      label: lang === "zh-CN" ? "已完成" : "Done",
                      gradient: "var(--iris-ok-grad)",
                      border: "var(--iris-ok-border)",
                      bg: "var(--iris-ok-bg)",
                      badgeBg: "var(--iris-ok-bg)",
                      badgeInk: "var(--iris-ok-badge-ink)",
                    }
                  : {
                      label: lang === "zh-CN" ? "待机" : "Idle",
                      gradient: "var(--iris-idle-grad)",
                      border: "var(--iris-idle-border)",
                      bg: "var(--iris-idle-bg)",
                      badgeBg: "var(--iris-idle-bg)",
                      badgeInk: "var(--iris-idle-badge-ink)",
                    };

          const shouldBreathe = hasError || hasAsking || hasWorking;

          const svcMeta =
            aafServiceState === "online"
              ? {
                  dotColor: "var(--iris-svc-ok)",
                  label: lang === "zh-CN" ? "AAF 服务正常" : "AAF Online",
                  shortLabel: lang === "zh-CN" ? "服务正常" : "Online",
                }
              : aafServiceState === "error"
                ? {
                    dotColor: "var(--iris-svc-err)",
                    label: lang === "zh-CN" ? "AAF 服务报错" : "AAF Error",
                    shortLabel: lang === "zh-CN" ? "服务报错" : "Error",
                  }
                : {
                    dotColor: "var(--iris-svc-off)",
                    label: lang === "zh-CN" ? "AAF 未配置" : "AAF Unconfigured",
                    shortLabel: lang === "zh-CN" ? "未配置" : "Not Configured",
                  };

          return (
            <div ref={irisWrapRef} className="relative flex items-center">
              <button
                type="button"
                data-iris-companion-btn="true"
                data-aaf-service={aafServiceState}
                aria-expanded={irisPopoverOpen}
                onClick={() => setIrisPopoverOpen((v) => !v)}
                aria-label={`Iris · ${irisStatus.label} · ${svcMeta.label}`}
                title={
                  lang === "zh-CN"
                    ? `Iris 全局会话：${irisStatus.label} ｜ ${svcMeta.label}`
                    : `Iris Sessions: ${irisStatus.label} | ${svcMeta.label}`
                }
                className="calm-ctl relative flex h-[28px] w-[28px] shrink-0 cursor-pointer items-center justify-center overflow-hidden rounded-full border p-0"
                style={{
                  background: irisActive || irisPopoverOpen ? irisStatus.bg : "var(--bg-card-soft)",
                  borderColor: irisActive || irisPopoverOpen ? irisStatus.border : "var(--border-strong)",
                }}
              >
                <span
                  aria-hidden="true"
                  className={`block h-full w-full ${shouldBreathe ? "iris-companion-breath" : ""}`}
                  style={{
                    background: irisStatus.gradient,
                    WebkitMaskImage: 'url("./image/iris_silhouette.png")',
                    WebkitMaskSize: "contain",
                    WebkitMaskPosition: "center bottom",
                    WebkitMaskRepeat: "no-repeat",
                    maskImage: 'url("./image/iris_silhouette.png")',
                    maskSize: "contain",
                    maskPosition: "center bottom",
                    maskRepeat: "no-repeat",
                    transform: "scale(0.96) translateY(5%)",
                    transformOrigin: "50% 60%",
                  }}
                />
              </button>

              {/* Top-left AAF Service Status Dot: 5.5px centered exactly on the 28px circle's 10:30 border rim */}
              <span
                aria-hidden="true"
                data-aaf-service-dot="true"
                className={`pointer-events-none absolute z-10 h-[5.5px] w-[5.5px] rounded-full transition-colors ${
                  reconnecting ? "animate-pulse" : ""
                }`}
                style={{
                  left: "4.45px",
                  top: "4.45px",
                  transform: "translate(-50%, -50%)",
                  background: svcMeta.dotColor,
                  boxShadow: "0 0 0 1.25px var(--bg-titlebar-solid)",
                }}
              />

              <AnimatePresence>
                {irisPopoverOpen && (
                  <motion.div
                    data-iris-companion-popover="true"
                    initial={{ opacity: 0, y: -4, scale: 0.97 }}
                    animate={{ opacity: 1, y: 0, scale: 1 }}
                    exit={{ opacity: 0, y: -4, scale: 0.97 }}
                    transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
                    className="absolute top-[calc(100%+8px)] right-0 z-[150] w-[276px] rounded-[11px] border p-3.5 text-left"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      boxShadow: "var(--shadow-float)",
                      backdropFilter: "blur(18px)",
                    }}
                  >
                    <div className="mb-2 flex items-center justify-between gap-2">
                      <div className="flex items-center gap-1.5">
                        <span className="text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          Iris · AAF
                        </span>
                        <span
                          className="font-code rounded-full px-1.5 py-0.5 text-[9.5px] font-semibold"
                          style={{ background: irisStatus.badgeBg, color: irisStatus.badgeInk }}
                        >
                          {irisStatus.label}
                        </span>
                      </div>
                      <span
                        className="inline-flex items-center gap-1 rounded-full border px-1.5 py-0.5 text-[9.5px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        <span
                          className="h-[6px] w-[6px] rounded-full"
                          style={{ background: svcMeta.dotColor }}
                        />
                        <span>{svcMeta.shortLabel}</span>
                      </span>
                    </div>

                    <p className="mb-2.5 text-[11px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "AAF 本地伴侣通过 %LOCALAPPDATA%\\AAF\\runtime.json 自动解析并直连 WittyWorkGo，无需手动填写地址或端口。"
                        : "Local AAF companion auto-discovers WittyWorkGo via %LOCALAPPDATA%\\AAF\\runtime.json—no manual endpoint setup required."}
                    </p>
                    {(aafDetail?.activePackName || aafDetail?.addr || aafDetail?.errorText) && (
                      <div
                        className="font-code mb-2.5 rounded-[7px] border px-2.5 py-1.5 text-[10.5px]"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border)",
                          color: aafDetail.errorText ? "var(--status-err)" : "var(--text-secondary)",
                        }}
                      >
                        {aafDetail.activePackName && (
                          <div className="truncate font-semibold" style={{ color: "var(--text-primary)" }}>
                            Pack: {aafDetail.activePackName}
                          </div>
                        )}
                        {aafDetail.addr && <div className="truncate">{aafDetail.addr}</div>}
                        {aafDetail.errorText && <div className="truncate">{aafDetail.errorText}</div>}
                      </div>
                    )}

                    <div
                      className="mb-2.5 flex items-center justify-between rounded-[8px] border px-2.5 py-2 text-[11.5px]"
                      style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                    >
                      <span style={{ color: "var(--text-primary)" }}>
                        {lang === "zh-CN" ? "显示桌面伴侣" : "Desktop Companion"}
                      </span>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={irisActive}
                        onClick={onToggleIris}
                        className="relative inline-flex h-[20px] w-[36px] cursor-pointer items-center rounded-full border transition-colors"
                        style={{
                          background: irisActive ? "var(--accent)" : "var(--bg-hover)",
                          borderColor: irisActive ? "var(--accent)" : "var(--border-strong)",
                        }}
                      >
                        <span
                          className="h-3.5 w-3.5 rounded-full bg-white shadow transition-transform"
                          style={{ transform: irisActive ? "translateX(17px)" : "translateX(2px)" }}
                        />
                      </button>
                    </div>

                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={async () => {
                          setReconnecting(true);
                          try {
                            await onProbeAaf?.();
                          } finally {
                            window.setTimeout(() => setReconnecting(false), 550);
                          }
                        }}
                        className="calm-ctl inline-flex flex-1 cursor-pointer items-center justify-center gap-1 rounded-[7px] border px-2 py-1.5 text-[11px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-primary)",
                        }}
                      >
                        <RefreshCw className={`h-3 w-3 ${reconnecting ? "animate-spin" : ""}`} />
                        <span>
                          {reconnecting
                            ? lang === "zh-CN"
                              ? "已重探"
                              : "Probing..."
                            : lang === "zh-CN"
                              ? "重新探测 AAF"
                              : "Re-probe AAF"}
                        </span>
                      </button>
                      {onOpenAafSettings && (
                        <button
                          type="button"
                          onClick={() => {
                            setIrisPopoverOpen(false);
                            onOpenAafSettings();
                          }}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[11px] font-medium"
                          style={{
                            background: "var(--accent-tint)",
                            borderColor: "var(--border-active)",
                            color: "var(--accent-ink)",
                          }}
                        >
                          <Settings2 className="h-3 w-3" />
                          <span>{lang === "zh-CN" ? "高级设置" : "Settings"}</span>
                        </button>
                      )}
                    </div>
                  </motion.div>
                )}
              </AnimatePresence>
            </div>
          );
        })()}

        <div
          className="inline-flex items-center gap-0.5 rounded-[7px] border p-0.5"
          style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
        >
          {(["standard", "pro"] as WorkspaceMode[]).map((m) => {
            const active = mode === m;
            return (
              <button
                key={m}
                type="button"
                data-sweeping={sweepingKey === `mode:${m}` ? "true" : "false"}
                onClick={() => {
                  onChangeMode(m);
                  fireSweep(`mode:${m}`);
                }}
                className="border-flow-only cursor-pointer rounded-[5px] px-2.5 py-1 text-[12px] transition-colors duration-150"
                style={{
                  background: active ? "var(--accent)" : "transparent",
                  color: active ? "var(--accent-text)" : "var(--text-secondary)",
                  fontWeight: active ? 600 : 500,
                }}
              >
                {m === "standard" ? t(lang, "mode.standard") : t(lang, "mode.pro")}
              </button>
            );
          })}
        </div>

        <span className="h-4 w-px" style={{ background: "var(--border)" }} />

        <div className="flex items-center gap-1" style={{ color: "var(--text-secondary)" }}>
          <button
            type="button"
            aria-label="Minimize"
            onClick={() => onWindowMinimize?.()}
            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded"
          >
            <Minus className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            aria-label={windowMaximized ? "Restore" : "Maximize"}
            onClick={() => onWindowToggleMaximize?.()}
            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded"
          >
            {windowMaximized ? (
              <Copy className="h-3 w-3 -scale-x-100" />
            ) : (
              <Square className="h-3 w-3" />
            )}
          </button>
          <button
            type="button"
            aria-label="Close"
            onClick={() => onWindowClose?.()}
            className="win-close-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </header>
  );
}
