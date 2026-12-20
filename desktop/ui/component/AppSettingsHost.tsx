// Bridges App state & Go desktopApi service calls onto the 12-page SettingsModal cleanly.
import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import {
  DEFAULT_SETTINGS,
  desktopApi,
  resolveAssetUrl,
  saveLocalSettings,
  type AafStatusDTO,
  type UpdateStatusDTO,
} from "../bridge/client";
import {
  hydrateInterfaceFromGo,
  normalizeEffortKey,
} from "../bridge/mappers";
import type {
  InterfaceSettings,
  ProviderSummary,
  RuntimePreferences,
  SettingsPageId,
} from "../bridge/types";
import { SettingsModal } from "./SettingsModal";
import { saveDisabledProviders } from "../src/hooks/bootCache";

export interface AppSettingsHostProps {
  settingsOpen: boolean;
  setSettingsOpen: Dispatch<SetStateAction<boolean>>;
  settingsPage: SettingsPageId;
  resolvedTheme: "light" | "dark";
  settings: InterfaceSettings;
  setSettings: Dispatch<SetStateAction<InterfaceSettings>>;
  settingsRef: MutableRefObject<InterfaceSettings>;
  prefs: RuntimePreferences;
  setPrefs: Dispatch<SetStateAction<RuntimePreferences>>;
  prefsRef: MutableRefObject<RuntimePreferences>;
  providers: ProviderSummary[];
  setProviders: Dispatch<SetStateAction<ProviderSummary[]>>;
  providersRef: MutableRefObject<ProviderSummary[]>;
  disabledProvidersRef: MutableRefObject<Set<string>>;
  activeWorkspaceIdRef: MutableRefObject<string>;
  appVersion: string;
  dataLocalDir: string;
  updateStatus: UpdateStatusDTO | null;
  setUpdateStatus: Dispatch<SetStateAction<UpdateStatusDTO | null>>;
  setAafStatus: Dispatch<SetStateAction<AafStatusDTO | null>>;
  isNativeWails: boolean;
  liveBackend: boolean;
  updateSettings: (patch: Partial<InterfaceSettings>) => void;
  updatePrefs: (patch: Partial<RuntimePreferences>) => void;
  reconcileProvidersAndDraft: (mapped: ProviderSummary[], persistCleanup?: boolean) => void;
  refreshLiveProviders: (forceProbe?: boolean) => Promise<void>;
  refreshLiveProjects: (preferredWorkspaceId?: string, preferredFilePath?: string) => Promise<void>;
  refreshLocalExtensions: () => Promise<number>;
}

export function AppSettingsHost({
  settingsOpen,
  setSettingsOpen,
  settingsPage,
  resolvedTheme,
  settings,
  setSettings,
  settingsRef,
  prefs,
  setPrefs,
  prefsRef,
  providers,
  setProviders,
  providersRef,
  disabledProvidersRef,
  activeWorkspaceIdRef,
  appVersion,
  dataLocalDir,
  updateStatus,
  setUpdateStatus,
  setAafStatus,
  isNativeWails,
  liveBackend,
  updateSettings,
  updatePrefs,
  reconcileProvidersAndDraft,
  refreshLiveProviders,
  refreshLiveProjects,
  refreshLocalExtensions,
}: AppSettingsHostProps) {
  return (
      <SettingsModal
        open={settingsOpen}
        initialPage={settingsPage}
        resolvedTheme={resolvedTheme}
        settings={settings}
        prefs={prefs}
        providers={providers}
        appVersion={appVersion}
        dataLocalDir={dataLocalDir}
        updateStatus={updateStatus}
        isNativeWails={isNativeWails}
        liveBackend={liveBackend}
        onClose={() => setSettingsOpen(false)}
        onChangeInterface={updateSettings}
        onResetInterface={() => {
          if (liveBackend) {
            void desktopApi.settings
              .resetInterface()
              .then((dto) => {
                const next = hydrateInterfaceFromGo(dto);
                settingsRef.current = next;
                setSettings(next);
              })
              .catch(() => {
                settingsRef.current = DEFAULT_SETTINGS;
                setSettings(DEFAULT_SETTINGS);
              });
            return;
          }
          const saved = saveLocalSettings(DEFAULT_SETTINGS);
          settingsRef.current = saved;
          setSettings(saved);
        }}
        onChangePrefs={updatePrefs}
        onToggleProvider={(id) => {
          const curList = providersRef.current;
          const target = curList.find((p) => p.id === id);
          const nextEnabled = target ? !target.enabled : true;
          if (nextEnabled) {
            disabledProvidersRef.current.delete(id);
          } else {
            disabledProvidersRef.current.add(id);
          }
          const next = curList.map((p) => (p.id === id ? { ...p, enabled: nextEnabled } : p));
          providersRef.current = next;
          setProviders(next);
          if (liveBackend) {
            saveDisabledProviders(disabledProvidersRef.current);
            if (id.startsWith("acp-")) {
              const profileId = id.slice(4);
              const mode =
                profileId === "antigravity"
                  ? prefsRef.current.antigravityMode
                  : profileId === "devin"
                    ? prefsRef.current.devinMode
                    : prefsRef.current.factoryMode;
              const customPath =
                profileId === "antigravity"
                  ? prefsRef.current.antigravityPath
                  : profileId === "devin"
                    ? prefsRef.current.devinPath
                    : prefsRef.current.factoryPath;
              void desktopApi.provider
                .setAcpConfig({
                  profileId,
                  mode,
                  customPath,
                  enabled: nextEnabled,
                })
                .catch(() => {});
            }
          }
          reconcileProvidersAndDraft(next, false);
        }}
        onRefreshProviders={liveBackend ? () => refreshLiveProviders(true) : undefined}
        onToggleOAuth={async (id) => {
          if (liveBackend) {
            const target = providers.find((p) => p.id === id);
            const backend = id.includes("grok") ? "grok" : "gpt";
            if (target?.signedIn || target?.status === "connected") {
              await desktopApi.provider.signOutOAuth(backend).catch(() => {});
              await refreshLiveProviders();
              return null;
            }
            const challenge = await desktopApi.provider.startOAuthSignIn(backend);
            // In native Wails, Go's winDel.OpenURL already opened the browser once; only open from frontend in dev-api mode (#1)
            if (challenge?.authUrl && !isNativeWails) {
              void desktopApi.window.openExternalURL(challenge.authUrl).catch(() => {});
            }
            await refreshLiveProviders();
            return challenge ?? null;
          }
          setProviders((prev) =>
            prev.map((p) => {
              if (p.id !== id) return p;
              const nextConnected = p.status !== "connected";
              return {
                ...p,
                status: nextConnected ? "connected" : "ready",
                signedInAccount: nextConnected ? "ryuji@wittyloong.com" : undefined,
                detail: nextConnected
                  ? "Signed in · ryuji@wittyloong.com · OAuth active"
                  : "Not signed in — click OAuth Sign In to connect",
              };
            }),
          );
          return null;
        }}
        onAddByokProvider={async (created, raw) => {
          if (liveBackend) {
            await desktopApi.provider.saveByokProvider({
              id: raw?.isEdit ? created.id : undefined,
              name: created.name,
              apiProtocol: created.apiProtocol || "openai-responses",
              baseUrl: created.baseUrl || "",
              keyMode: created.keyMode || "env",
              envVar: created.keyHint || "",
              plaintextKey: raw?.plaintextKey || "",
              models: created.models.map((m) => ({
                id: m.id,
                nativeId: m.nativeId || m.id,
                label: m.label || m.id,
                contextWindow: m.contextWindow || 128000,
                maxOutput: m.maxOutput || 16384,
                efforts: Array.isArray(m.efforts) ? m.efforts : [],
                availableEfforts: Array.isArray(m.availableEfforts) ? m.availableEfforts : undefined,
                defaultReasoning: m.defaultReasoning || "",
                supportsImages: Boolean(m.supportsImages),
              })),
            });
            await refreshLiveProviders();
            return;
          }
          setProviders((prev) =>
            raw?.isEdit
              ? prev.map((p) => (p.id === created.id ? created : p))
              : [...prev, created],
          );
        }}
        onDeleteByokProvider={
          liveBackend
            ? async (id) => {
                await desktopApi.provider.deleteByokProvider(id);
                await refreshLiveProviders();
              }
            : undefined
        }
        onDiscoverModels={
          liveBackend
            ? async (req) => {
                const discovered = await desktopApi.provider.discoverModels(req);
                if (!discovered || discovered.length === 0) return [];
                return discovered.map((m) => {
                  const efforts = Array.isArray(m.efforts)
                    ? m.efforts.map((e) => normalizeEffortKey(e)).filter(Boolean)
                    : [];
                  const avail = Array.isArray(m.availableEfforts)
                    ? m.availableEfforts.map((e) => normalizeEffortKey(e)).filter(Boolean)
                    : efforts;
                  const def = normalizeEffortKey(m.defaultReasoning);
                  return {
                    id: m.id,
                    nativeId: m.nativeId || m.id,
                    label: m.label || m.id,
                    contextWindow: m.contextWindow || 128000,
                    maxOutput: m.maxOutput || 16384,
                    efforts,
                    availableEfforts: avail,
                    defaultReasoning: def,
                    supportsImages: m.supportsImages,
                  };
                });
              }
            : undefined
        }
        onImportWallpaperNative={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickFile({
                  title: "Choose Custom Wallpaper",
                  filters: [
                    {
                      displayName: "Images (*.png, *.jpg, *.jpeg, *.webp, *.gif)",
                      pattern: "*.png;*.jpg;*.jpeg;*.webp;*.gif",
                    },
                  ],
                });
                if (!picked || picked.cancelled || !picked.path) return null;
                const wp = await desktopApi.settings.importWallpaper(picked.path);
                const resolvedUrl = resolveAssetUrl(wp.url);
                const nextSettings = { ...settingsRef.current, backgroundImage: resolvedUrl };
                settingsRef.current = nextSettings;
                setSettings(nextSettings);
                return resolvedUrl;
              }
            : undefined
        }
        onImportAvatarNative={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickFile({
                  title: "Choose Default Agent Avatar",
                  filters: [
                    {
                      displayName: "Images & GIF (*.png, *.jpg, *.jpeg, *.webp, *.gif)",
                      pattern: "*.png;*.jpg;*.jpeg;*.webp;*.gif",
                    },
                  ],
                });
                if (!picked || picked.cancelled || !picked.path) return null;
                const av = await desktopApi.settings.importAvatar(picked.path);
                const resolvedUrl = resolveAssetUrl(av.url);
                const nextPrefs = { ...prefsRef.current, defaultAgentAvatar: resolvedUrl };
                prefsRef.current = nextPrefs;
                setPrefs(nextPrefs);
                return resolvedUrl;
              }
            : undefined
        }
        onCheckForUpdates={async () => {
          if (liveBackend) {
            const res = await desktopApi.settings.checkForUpdates();
            setUpdateStatus((prev) => (prev?.available && !res.available ? prev : res));
            return res;
          }
          const fallback: UpdateStatusDTO = {
            available: Boolean(updateStatus?.available),
            currentVersion: appVersion,
            latestVersion: updateStatus?.latestVersion || appVersion,
            releaseUrl: "https://github.com/WittyRyuji/WittyWorkGo/releases",
            checkedAt: Math.floor(Date.now() / 1000),
          };
          setUpdateStatus(fallback);
          return fallback;
        }}
        onClearWallpaper={async () => {
          if (liveBackend) {
            const dto = await desktopApi.settings.clearWallpaper().catch(() => null);
            if (dto) {
              const nextSettings = hydrateInterfaceFromGo(dto);
              settingsRef.current = nextSettings;
              setSettings(nextSettings);
              return;
            }
          }
          updateSettings({ backgroundImage: "" });
        }}
        onPickProjectDirectory={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickDirectory("Select Project Folder");
                if (!picked || picked.cancelled || !picked.path) return null;
                return picked.path;
              }
            : undefined
        }
        onPickFfmpegFile={
          isNativeWails
            ? async () => {
                const picked = await desktopApi.window.pickFile({
                  title:
                    settings.language === "zh-CN"
                      ? "选择本地 FFmpeg 可执行文件"
                      : "Select Local FFmpeg Executable",
                  filters: [
                    {
                      displayName: "FFmpeg Executable (ffmpeg.exe; *.exe)",
                      pattern: "ffmpeg.exe;*.exe",
                    },
                  ],
                });
                if (!picked || picked.cancelled || !picked.path) return null;
                return picked.path;
              }
            : undefined
        }
        onAddProjectPath={async (localPath, fallbackName) => {
          if (liveBackend) {
            await desktopApi.workspace.addProjectToWorkspace({
              workspaceId: activeWorkspaceIdRef.current,
              localPath,
              createIfMissing: false,
            });
            await refreshLiveProjects(activeWorkspaceIdRef.current);
            return;
          }
          const name = fallbackName || localPath.split(/[\\/]/).filter(Boolean).pop() || "Project";
          updatePrefs({
            projects: [
              ...prefs.projects,
              { id: `proj-${Date.now()}`, name, path: localPath, branch: "main" },
            ],
          });
        }}
        onRemoveProject={async (projectId) => {
          if (liveBackend) {
            await desktopApi.workspace.removeProjectFromWorkspace(
              activeWorkspaceIdRef.current,
              projectId,
            );
            await refreshLiveProjects(activeWorkspaceIdRef.current);
            return;
          }
          updatePrefs({ projects: prefs.projects.filter((p) => p.id !== projectId) });
        }}
        onUpdateAafConfig={async (mode, customPath) => {
          if (!liveBackend) return null;
          const st = await desktopApi.aaf.setConfig(mode, customPath);
          setAafStatus(st);
          setPrefs((prev) => ({
            ...prev,
            aafMode: st.mode === "custom" ? "custom" : "auto",
            aafFound: st.resolvedPath || "",
            aafPath: st.customPath || "",
          }));
          return {
            found: st.serviceState === "online",
            resolvedPath: st.resolvedPath,
            detail: st.activePack?.name || st.errorText || st.serviceState,
          };
        }}
        onUpdateAcpConfig={async (profileId, mode, customPath) => {
          if (!liveBackend) return null;
          const existingProv = providers.find((p) => p.id === `acp-${profileId}`);
          const keepEnabled = existingProv ? (existingProv.status === "connected" ? existingProv.enabled : true) : true;
          const st = await desktopApi.provider.setAcpConfig({
            profileId,
            mode,
            customPath,
            enabled: keepEnabled,
          });
          await refreshLiveProviders();
          return {
            found: st.found,
            resolvedPath: st.resolvedPath,
            detail: st.found ? undefined : "Not found in PATH or default install paths",
          };
        }}
        onDiscoverLocalExtensions={liveBackend ? refreshLocalExtensions : undefined}
        onInstallMarketSkill={
          liveBackend
            ? async (req) => {
                const ext = await desktopApi.settings.installMarketSkill(req);
                await refreshLocalExtensions();
                return {
                  id: ext.id,
                  kind: "skill",
                  name: ext.name,
                  source: ext.source,
                  description: ext.description,
                  enabled: ext.enabled,
                  official: ext.official,
                };
              }
            : undefined
        }
        onUninstallMarketSkill={
          liveBackend
            ? async (slug) => {
                await desktopApi.settings.uninstallMarketSkill(slug);
                await refreshLocalExtensions();
              }
            : undefined
        }
        onFetchOnlineSkills={
          liveBackend ? (repo) => desktopApi.settings.fetchOnlineSkills(repo) : undefined
        }
        onFetchSkillContent={
          liveBackend ? (rawUrl) => desktopApi.settings.fetchSkillContent(rawUrl) : undefined
        }
        onRevealPath={
          liveBackend
            ? (kind, projectId) => {
                void desktopApi.window.revealPath(kind, projectId).catch(() => {});
              }
            : undefined
        }
        onOpenExternalURL={
          liveBackend
            ? (url) => {
                void desktopApi.window.openExternalURL(url).catch(() => {});
              }
            : undefined
        }
      />
  );
}
