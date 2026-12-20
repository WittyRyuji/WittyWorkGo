import { lazy, Suspense, type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  AlertCircle,
  Brain,
  Brush,
  Check,
  Code2,
  Cpu,
  FolderOpen,
  HardDrive,
  Info,
  KeyRound,
  Keyboard,
  Layers,
  Plug,
  SlidersHorizontal,
  Sparkles,
  X,
} from "lucide-react";
import type { LanguageCode, SettingsPageId } from "../bridge/types";
import { t } from "../bridge/locale";
import {
  buildUnifiedModelOptions,
  buildUnifiedModelOptionsWithCurrent,
  formatEffortLabel,
  getEffortsForModel,
} from "../bridge/mappers";
import { DEFAULT_CODING_PREFS } from "../bridge/client";
import {
  ALL_MODELS,
  DRAGON_PATH,
  DRAGON_VIEWBOX,
  type SettingsModalProps,
} from "./settings/shared";
import { AppearanceTab } from "./settings/AppearanceTab";
import { ProvidersTab } from "./settings/ProvidersTab";
import { SessionsTab } from "./settings/SessionsTab";
import { CustomizationTab } from "./settings/CustomizationTab";
import { MemoryTab } from "./settings/MemoryTab";
import { ProgramsTab } from "./settings/ProgramsTab";
import { ProjectsTab } from "./settings/ProjectsTab";
import { StorageTab } from "./settings/StorageTab";
import { ShortcutsTab } from "./settings/ShortcutsTab";
import { AboutTab } from "./settings/AboutTab";
import { LazyErrorBoundary } from "./LazyErrorBoundary";

const LazyCodingSettingsPanel = lazy(() =>
  import("./CodingSettingsPanel").then((m) => ({ default: m.CodingSettingsPanel })),
);
const LazyFusionTab = lazy(() =>
  import("./settings/FusionTab").then((m) => ({ default: m.FusionTab })),
);
const LazyConnectionsTab = lazy(() =>
  import("./settings/ConnectionsTab").then((m) => ({ default: m.ConnectionsTab })),
);

export function SettingsModal({
  open,
  initialPage = "appearance",
  resolvedTheme,
  settings,
  prefs,
  providers,
  appVersion,
  dataLocalDir,
  updateStatus = null,
  isNativeWails,
  liveBackend = false,
  onClose,
  onChangeInterface,
  onResetInterface,
  onChangePrefs,
  onToggleProvider,
  onRefreshProviders,
  onToggleOAuth,
  onAddByokProvider,
  onDeleteByokProvider,
  onDiscoverModels,
  onImportWallpaperNative,
  onImportAvatarNative,
  onCheckForUpdates,
  onClearWallpaper,
  onPickProjectDirectory,
  onPickFfmpegFile,
  onAddProjectPath,
  onRemoveProject,
  onUpdateAafConfig,
  onUpdateAcpConfig,
  onRevealPath,
  onOpenExternalURL,
  onDiscoverLocalExtensions,
  onInstallMarketSkill,
  onUninstallMarketSkill,
  onFetchOnlineSkills,
  onFetchSkillContent,
}: SettingsModalProps) {
  const [page, setPage] = useState<SettingsPageId>(initialPage);
  const [refreshingProviders, setRefreshingProviders] = useState(false);
  const [statusToast, setStatusToast] = useState<{ text: string; tone: "ok" | "error" } | null>(null);
  const toastTimerRef = useRef<number | null>(null);

  useEffect(() => {
    if (open) setPage(initialPage);
  }, [open, initialPage]);

  useEffect(() => {
    return () => {
      if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    };
  }, []);

  const lang: LanguageCode = settings.language;

  // 13 Pages: Coding has its own dedicated tab; Shortcuts sits directly ABOVE About (#29).
  const pages: Array<{ id: SettingsPageId; label: string; icon: ReactNode; badge?: number }> = [
    { id: "appearance", label: t(lang, "settings.nav.appearance"), icon: <Brush className="h-4 w-4" /> },
    { id: "providers", label: t(lang, "settings.nav.providers"), icon: <KeyRound className="h-4 w-4" /> },
    { id: "sessions", label: t(lang, "settings.nav.sessions"), icon: <Layers className="h-4 w-4" /> },
    { id: "fusion", label: t(lang, "settings.nav.fusion"), icon: <Sparkles className="h-4 w-4" /> },
    { id: "coding", label: t(lang, "settings.nav.coding"), icon: <Code2 className="h-4 w-4" /> },
    { id: "customization", label: t(lang, "settings.nav.customization"), icon: <SlidersHorizontal className="h-4 w-4" /> },
    {
      id: "memory",
      label: t(lang, "settings.nav.memory"),
      icon: <Brain className="h-4 w-4" />,
      badge: prefs.memoryMuteNotify
        ? undefined
        : prefs.memoryNotes.filter((n) => n.status === "pending").length || undefined,
    },
    { id: "programs", label: t(lang, "settings.nav.programs"), icon: <Cpu className="h-4 w-4" /> },
    { id: "projects", label: t(lang, "settings.nav.projects"), icon: <FolderOpen className="h-4 w-4" /> },
    { id: "connections", label: t(lang, "settings.nav.connections"), icon: <Plug className="h-4 w-4" /> },
    { id: "storage", label: t(lang, "settings.nav.storage"), icon: <HardDrive className="h-4 w-4" /> },
    { id: "shortcuts", label: t(lang, "settings.nav.shortcuts"), icon: <Keyboard className="h-4 w-4" /> },
    { id: "about", label: t(lang, "settings.nav.about"), icon: <Info className="h-4 w-4" /> },
  ];

  const notify = (msg: string, tone: "ok" | "error" = "ok") => {
    setStatusToast({ text: msg, tone });
    if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => setStatusToast(null), 3200);
  };

  // Single canonical model dropdown list shared across Default Model, Fusion L1/L2/L3, and Team Role selectors.
  const unifiedModelOptions = useMemo(
    () =>
      buildUnifiedModelOptions(providers, {
        hiddenModels: prefs.hiddenModels,
        liveBackend,
        fallbackModels: ALL_MODELS,
      }),
    [providers, prefs.hiddenModels, liveBackend],
  );

  const modelOptionsWithCurrent = (current?: string, statusSuffix?: string) =>
    buildUnifiedModelOptionsWithCurrent(providers, unifiedModelOptions, current, {
      statusSuffix,
      emptyLabel: lang === "zh-CN" ? "（未启用可用模型）" : "(No visible models)",
    });

  const effortOptionsFor = (modelKey?: string) => {
    const list = getEffortsForModel(providers, modelKey || "", prefs.disabledModelEfforts);
    return list.map((ef) => ({ value: ef, label: formatEffortLabel(ef, lang) }));
  };

  const activePageMeta = pages.find((p) => p.id === page) ?? pages[0];

  return (
    <AnimatePresence>
      {open && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.16 }}
            onClick={onClose}
            className="absolute inset-0 bg-black/32 backdrop-blur-[4px]"
          />

          <motion.div
            role="dialog"
            data-settings-modal="true"
            aria-modal="true"
            aria-label={t(lang, "sidebar.settings")}
            initial={{ opacity: 0, scale: 0.97, y: 8 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.97, y: 8 }}
            transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
            className="relative z-10 flex h-[min(780px,90vh)] w-[min(1000px,94vw)] overflow-hidden rounded-[14px] border"
            style={{
              background: "var(--bg-settings-body)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
            }}
          >
            {/* LEFT 13-PAGE NAVIGATION RAIL */}
            <nav
              data-settings-rail="true"
              className="flex w-[212px] shrink-0 flex-col border-r p-3 select-none"
              style={{
                background: "var(--bg-settings-rail)",
                borderColor: "var(--border)",
              }}
            >
              <div className="mb-3 flex items-center gap-2 px-2.5 pt-1">
                <img
                  src="./icon/app_icon.png"
                  alt="WittyWorkGo"
                  className="h-5 w-5 rounded-[4px] border object-cover"
                  style={{ borderColor: "var(--border-strong)" }}
                />
                <span className="text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {t(lang, "sidebar.settings")}
                </span>
              </div>

              <div className="flex-1 space-y-0.5 overflow-y-auto">
                {pages.map((item) => {
                  const active = item.id === page;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => setPage(item.id)}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-2.5 py-2 text-left text-[12.5px]"
                      style={{
                        background: active ? "var(--accent-tint)" : "transparent",
                        borderColor: active ? "var(--border-active)" : "transparent",
                        boxShadow: active ? "inset 3px 0 0 var(--accent)" : "none",
                        color: active ? "var(--accent-ink)" : "var(--text-primary)",
                        fontWeight: active ? 600 : 500,
                      }}
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <span style={{ color: active ? "var(--accent)" : "var(--text-body)" }}>
                          {item.icon}
                        </span>
                        <span className="truncate">{item.label}</span>
                      </span>
                      {item.badge && (
                        <span
                          className="font-code rounded-full px-1.5 py-0.5 text-[10px] font-semibold"
                          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                        >
                          {item.badge}
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>
            </nav>

            {/* RIGHT ACTIVE SETTINGS PAGE BODY (+ bottom-right Dragon watermark) */}
            <div className="relative flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
              <div
                aria-hidden="true"
                className="pointer-events-none absolute right-5 bottom-[-10px] z-0 hidden sm:block"
                style={{
                  WebkitMaskImage:
                    "radial-gradient(ellipse 75% 75% at 60% 60%, black 30%, transparent 90%)",
                  maskImage:
                    "radial-gradient(ellipse 75% 75% at 60% 60%, black 30%, transparent 90%)",
                }}
              >
                <svg
                  width="210"
                  height="210"
                  viewBox={DRAGON_VIEWBOX}
                  fill="var(--accent)"
                  style={{
                    opacity: resolvedTheme === "dark" ? 0.065 : 0.05,
                    transform: "scaleX(-1)",
                  }}
                >
                  <path d={DRAGON_PATH} />
                </svg>
              </div>

              {/* Top header */}
              <div
                className="relative z-10 flex h-[54px] shrink-0 items-center justify-between border-b px-6 select-none"
                style={{ borderColor: "var(--border)" }}
              >
                <div className="flex items-center gap-2.5">
                  <span style={{ color: "var(--accent)" }}>{activePageMeta.icon}</span>
                  <h3 className="text-[15px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {activePageMeta.label}
                  </h3>
                  {statusToast && (
                    <span
                      className="ml-2 inline-flex max-w-[440px] items-center gap-1 truncate rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                      style={
                        statusToast.tone === "error"
                          ? { background: "rgba(209, 59, 75, 0.12)", color: "var(--status-err)" }
                          : { background: "var(--status-ok-bg)", color: "var(--status-ok)" }
                      }
                    >
                      {statusToast.tone === "error" ? (
                        <AlertCircle className="h-3 w-3 shrink-0" />
                      ) : (
                        <Check className="h-3 w-3 shrink-0" />
                      )}
                      <span className="truncate">{statusToast.text}</span>
                    </span>
                  )}
                </div>

                <button
                  type="button"
                  onClick={onClose}
                  aria-label={lang === "zh-CN" ? "关闭设置" : "Close settings"}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              {/* Scrollable page content */}
              <div className="relative z-10 min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 py-4 pb-6">
                {page === "appearance" && (
                  <AppearanceTab
                    lang={lang}
                    settings={settings}
                    isNativeWails={isNativeWails}
                    onChangeInterface={onChangeInterface}
                    onResetInterface={onResetInterface}
                    onImportWallpaperNative={onImportWallpaperNative}
                    onClearWallpaper={onClearWallpaper}
                    notify={notify}
                  />
                )}

                {page === "providers" && (
                  <ProvidersTab
                    lang={lang}
                    prefs={prefs}
                    providers={providers}
                    liveBackend={liveBackend}
                    refreshingProviders={refreshingProviders}
                    setRefreshingProviders={setRefreshingProviders}
                    onChangePrefs={onChangePrefs}
                    onToggleProvider={onToggleProvider}
                    onRefreshProviders={onRefreshProviders}
                    onToggleOAuth={onToggleOAuth}
                    onAddByokProvider={onAddByokProvider}
                    onDeleteByokProvider={onDeleteByokProvider}
                    onDiscoverModels={onDiscoverModels}
                    onOpenExternalURL={onOpenExternalURL}
                    notify={notify}
                  />
                )}

                {page === "sessions" && (
                  <SessionsTab
                    lang={lang}
                    prefs={prefs}
                    providers={providers}
                    isNativeWails={isNativeWails}
                    refreshingProviders={refreshingProviders}
                    setRefreshingProviders={setRefreshingProviders}
                    unifiedModelOptions={unifiedModelOptions}
                    modelOptionsWithCurrent={modelOptionsWithCurrent}
                    effortOptionsFor={effortOptionsFor}
                    onChangePrefs={onChangePrefs}
                    onRefreshProviders={onRefreshProviders}
                    onImportAvatarNative={onImportAvatarNative}
                    notify={notify}
                  />
                )}

                {page === "fusion" && (
                  <LazyErrorBoundary
                    resetKey={page}
                    lang={lang}
                    fallbackLabel={lang === "zh-CN" ? "Fusion 配置面板加载失败" : "Failed to load Fusion settings"}
                  >
                    <Suspense fallback={<div className="py-8 text-center text-[12px]" style={{ color: "var(--text-faint)" }}>Loading…</div>}>
                      <LazyFusionTab
                        lang={lang}
                        resolvedTheme={resolvedTheme}
                        prefs={prefs}
                        providers={providers}
                        liveBackend={liveBackend}
                        refreshingProviders={refreshingProviders}
                        setRefreshingProviders={setRefreshingProviders}
                        unifiedModelOptions={unifiedModelOptions}
                        modelOptionsWithCurrent={modelOptionsWithCurrent}
                        effortOptionsFor={effortOptionsFor}
                        onChangePrefs={onChangePrefs}
                        onRefreshProviders={onRefreshProviders}
                        notify={notify}
                      />
                    </Suspense>
                  </LazyErrorBoundary>
                )}

                {page === "coding" && (
                  <LazyErrorBoundary
                    resetKey={page}
                    lang={lang}
                    fallbackLabel={lang === "zh-CN" ? "代码编辑设置加载失败" : "Failed to load Coding settings"}
                  >
                    <Suspense fallback={<div className="py-8 text-center text-[12px]" style={{ color: "var(--text-faint)" }}>Loading…</div>}>
                      <LazyCodingSettingsPanel
                        lang={lang}
                        resolvedTheme={resolvedTheme}
                        coding={prefs.coding ?? DEFAULT_CODING_PREFS}
                        onChangeCoding={(patch) =>
                          onChangePrefs({
                            coding: {
                              ...(prefs.coding ?? DEFAULT_CODING_PREFS),
                              ...patch,
                            },
                          })
                        }
                        onNotify={notify}
                      />
                    </Suspense>
                  </LazyErrorBoundary>
                )}

                {page === "customization" && (
                  <CustomizationTab
                    lang={lang}
                    prefs={prefs}
                    onChangePrefs={onChangePrefs}
                    notify={notify}
                  />
                )}

                {page === "memory" && (
                  <MemoryTab
                    lang={lang}
                    resolvedTheme={resolvedTheme}
                    prefs={prefs}
                    onChangePrefs={onChangePrefs}
                    notify={notify}
                  />
                )}

                {page === "programs" && (
                  <ProgramsTab
                    lang={lang}
                    prefs={prefs}
                    isNativeWails={isNativeWails}
                    onChangePrefs={onChangePrefs}
                    onUpdateAafConfig={onUpdateAafConfig}
                    onUpdateAcpConfig={onUpdateAcpConfig}
                    onPickFfmpegFile={onPickFfmpegFile}
                    onOpenExternalURL={onOpenExternalURL}
                    notify={notify}
                  />
                )}

                {page === "projects" && (
                  <ProjectsTab
                    lang={lang}
                    prefs={prefs}
                    isNativeWails={isNativeWails}
                    onChangePrefs={onChangePrefs}
                    onPickProjectDirectory={onPickProjectDirectory}
                    onAddProjectPath={onAddProjectPath}
                    onRemoveProject={onRemoveProject}
                    notify={notify}
                  />
                )}

                {page === "connections" && (
                  <LazyErrorBoundary
                    resetKey={page}
                    lang={lang}
                    fallbackLabel={lang === "zh-CN" ? "扩展与连接器面板加载失败" : "Failed to load Connections settings"}
                  >
                    <Suspense fallback={<div className="py-8 text-center text-[12px]" style={{ color: "var(--text-faint)" }}>Loading…</div>}>
                      <LazyConnectionsTab
                        lang={lang}
                        resolvedTheme={resolvedTheme}
                        prefs={prefs}
                        onChangePrefs={onChangePrefs}
                        onOpenExternalURL={onOpenExternalURL}
                        onDiscoverLocalExtensions={onDiscoverLocalExtensions}
                        onInstallMarketSkill={onInstallMarketSkill}
                        onUninstallMarketSkill={onUninstallMarketSkill}
                        onFetchOnlineSkills={onFetchOnlineSkills}
                        onFetchSkillContent={onFetchSkillContent}
                        notify={notify}
                      />
                    </Suspense>
                  </LazyErrorBoundary>
                )}

                {page === "storage" && (
                  <StorageTab
                    lang={lang}
                    prefs={prefs}
                    onChangePrefs={onChangePrefs}
                  />
                )}

                {page === "shortcuts" && (
                  <ShortcutsTab
                    lang={lang}
                    prefs={prefs}
                    onChangePrefs={onChangePrefs}
                    notify={notify}
                  />
                )}

                {page === "about" && (
                  <AboutTab
                    lang={lang}
                    appVersion={appVersion}
                    dataLocalDir={dataLocalDir}
                    updateStatus={updateStatus}
                    onCheckForUpdates={onCheckForUpdates}
                    onRevealPath={onRevealPath}
                    onOpenExternalURL={onOpenExternalURL}
                    notify={notify}
                  />
                )}
              </div>
            </div>
          </motion.div>
        </div>
      )}
    </AnimatePresence>
  );
}
