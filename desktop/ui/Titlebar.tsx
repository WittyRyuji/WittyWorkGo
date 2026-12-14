import { useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { Minus, Plus, Square, X } from "lucide-react";
import type { LanguageCode, SessionRecord, WorkspaceMode } from "../bridge/types";
import { t } from "../bridge/locale";

interface TitlebarProps {
  lang: LanguageCode;
  leftWidth: number;
  openTabIds: string[];
  sessions: SessionRecord[];
  activeSessionId: string;
  mode: WorkspaceMode;
  onSelectTab: (id: string) => void;
  onCloseTab: (id: string) => void;
  onNewTab: () => void;
  onChangeMode: (mode: WorkspaceMode) => void;
}

export function Titlebar({
  lang,
  leftWidth,
  openTabIds,
  sessions,
  activeSessionId,
  mode,
  onSelectTab,
  onCloseTab,
  onNewTab,
  onChangeMode,
}: TitlebarProps) {
  const [sweepingKey, setSweepingKey] = useState<string>("");

  const fireSweep = (key: string) => {
    setSweepingKey("");
    requestAnimationFrame(() => setSweepingKey(key));
  };

  const sessionMap = new Map(sessions.map((s) => [s.id, s]));

  return (
    <header
      className="wails-drag flex h-[42px] shrink-0 select-none items-end border-b"
      style={{
        background: "var(--bg-titlebar)",
        borderColor: "var(--border)",
        backdropFilter: "blur(20px) saturate(130%)",
      }}
    >
      {/* Far-left: Legacy app icon + Brand wordmark strictly midline-aligned (#33) */}
      <div
        className="flex h-[42px] shrink-0 items-center gap-2.5 px-4"
        style={{ width: `${leftWidth}px` }}
      >
        <img
          src="./app_icon.png"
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

      {/* Middle: Seamless gap-0 Chrome Tabs on deeper titlebar strip */}
      <div className="flex h-[42px] min-w-0 flex-1 items-end gap-0 overflow-hidden pl-0 pr-2">
        <AnimatePresence initial={false}>
          {openTabIds.map((tabId, idx) => {
            const sess = sessionMap.get(tabId);
            if (!sess) return null;
            const active = tabId === activeSessionId;
            const nextId = openTabIds[idx + 1];
            const showDivider = !active && nextId && nextId !== activeSessionId;
            const isError = sess.runState === "error";
            const isWorking = sess.runState === "working";
            const isAsking = sess.runState === "asking";
            const isDone = sess.runState === "done";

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
                  className={`border-flow-only group mb-[-1px] flex h-[34px] max-w-[200px] cursor-pointer items-center gap-2 rounded-t-[8px] px-3 text-[12.5px] transition-colors duration-150 ${
                    active ? "border border-b-0" : "hover:bg-[var(--bg-hover)]"
                  }`}
                  style={{
                    background: active ? "var(--bg-main)" : "transparent",
                    borderColor: active ? "var(--border)" : "transparent",
                    color: active ? "var(--text-primary)" : "var(--text-secondary)",
                    fontWeight: active ? 600 : 450,
                  }}
                >
                  {/* Pure Status Indicator Dot ONLY (#5: Working=blinking blue, Error=blinking red, Asking=orange, Done=green) */}
                  {(isWorking || isError) ? (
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
                  ) : isDone ? (
                    <span
                      className="h-2 w-2 shrink-0 rounded-full"
                      style={{ background: "#10A37F" }}
                    />
                  ) : (
                    <span
                      className="h-2 w-2 shrink-0 rounded-full"
                      style={{ background: "var(--text-faint)" }}
                    />
                  )}

                  <span className="truncate leading-none">{sess.title}</span>

                  {openTabIds.length > 1 && (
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
                  )}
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

        {/* New Tab "+" matching exact 14px icon & 34px tab axis height (#34) */}
        <div className="wails-no-drag ml-1 flex h-[34px] shrink-0 items-center">
          <button
            type="button"
            title={t(lang, "tab.new")}
            aria-label={t(lang, "tab.new")}
            onClick={onNewTab}
            className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded-md"
            style={{ color: "var(--text-secondary)" }}
          >
            <Plus className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {/* Far-right: Standard | PRO switch directly beside native window buttons */}
      <div className="wails-no-drag flex h-[42px] shrink-0 items-center gap-3 pr-3.5">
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
            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded"
          >
            <Minus className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            aria-label="Maximize"
            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded"
          >
            <Square className="h-3 w-3" />
          </button>
          <button
            type="button"
            aria-label="Close"
            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded hover:bg-[#e81123] hover:text-white"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </header>
  );
}
