import { useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { FileCode2, MessageSquare, Search, Settings, SunMoon, Zap } from "lucide-react";
import type { LanguageCode, SessionRecord, WorkspaceFile } from "../bridge/types";
import { t } from "../bridge/locale";

export { SettingsModal } from "./SettingsModal";

export function CommandPalette({
  open,
  lang,
  sessions,
  files,
  onClose,
  onSelectSession,
  onSelectFile,
  onToggleTheme,
  onToggleMode,
  onOpenSettings,
}: {
  open: boolean;
  lang: LanguageCode;
  sessions: SessionRecord[];
  files: WorkspaceFile[];
  onClose: () => void;
  onSelectSession: (id: string) => void;
  onSelectFile: (path: string) => void;
  onToggleTheme: () => void;
  onToggleMode: () => void;
  onOpenSettings: () => void;
}) {
  const [query, setQuery] = useState("");
  const q = query.trim().toLowerCase();

  const items = [
    {
      id: "act-mode",
      label: "Toggle Standard / PRO Mode",
      meta: "Mode",
      icon: <Zap className="h-3.5 w-3.5" />,
      run: () => onToggleMode(),
    },
    {
      id: "act-theme",
      label: "Toggle Light / Dark Color Scheme",
      meta: "Appearance",
      icon: <SunMoon className="h-3.5 w-3.5" />,
      run: () => onToggleTheme(),
    },
    {
      id: "act-settings",
      label: t(lang, "sidebar.settings"),
      meta: "Ctrl+,",
      icon: <Settings className="h-3.5 w-3.5" />,
      run: () => onOpenSettings(),
    },
    ...sessions.map((s) => ({
      id: `sess-${s.id}`,
      label: s.title,
      meta: s.model,
      icon: <MessageSquare className="h-3.5 w-3.5" />,
      run: () => onSelectSession(s.id),
    })),
    ...files.map((f) => ({
      id: `file-${f.path}`,
      label: f.path,
      meta: f.lang.toUpperCase(),
      icon: <FileCode2 className="h-3.5 w-3.5" />,
      run: () => onSelectFile(f.path),
    })),
  ].filter((item) => !q || item.label.toLowerCase().includes(q) || item.meta.toLowerCase().includes(q));

  return (
    <AnimatePresence>
      {open && (
        <div className="fixed inset-0 z-50 flex items-start justify-center pt-[14vh]">
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.14 }}
            onClick={onClose}
            className="absolute inset-0 bg-black/28 backdrop-blur-[3px]"
          />
          <motion.div
            initial={{ opacity: 0, scale: 0.96, y: -6 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.96, y: -6 }}
            transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
            className="relative z-10 w-[520px] max-w-[92vw] overflow-hidden rounded-[12px] border"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
            }}
          >
            <div
              className="flex items-center gap-2.5 border-b px-3.5 py-3"
              style={{ borderColor: "var(--border)" }}
            >
              <Search className="h-4 w-4" style={{ color: "var(--text-faint)" }} />
              <input
                autoFocus
                type="text"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t(lang, "cmd.placeholder")}
                className="w-full bg-transparent text-[13.5px] outline-none"
                style={{ color: "var(--text-primary)" }}
              />
            </div>

            <div className="max-h-[300px] space-y-0.5 overflow-y-auto p-2">
              {items.length === 0 ? (
                <div className="py-6 text-center text-[12.5px]" style={{ color: "var(--text-faint)" }}>
                  {t(lang, "cmd.empty")}
                </div>
              ) : (
                items.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => {
                      item.run();
                      setQuery("");
                      onClose();
                    }}
                    className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[7px] px-3 py-2 text-left text-[12.5px]"
                    style={{ color: "var(--text-primary)" }}
                  >
                    <span className="flex items-center gap-2.5">
                      <span style={{ color: "var(--text-secondary)" }}>{item.icon}</span>
                      <span>{item.label}</span>
                    </span>
                    <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                      {item.meta}
                    </span>
                  </button>
                ))
              )}
            </div>
          </motion.div>
        </div>
      )}
    </AnimatePresence>
  );
}
