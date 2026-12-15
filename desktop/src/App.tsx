import { useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { MessageSquarePlus, PanelRightOpen, X } from "lucide-react";
import {
  DEFAULT_SETTINGS,
  INITIAL_AGENTS,
  INITIAL_FILES,
  INITIAL_PROVIDERS,
  INITIAL_SESSIONS,
  loadLocalSettings,
  loadRuntimePrefs,
  saveLocalSettings,
  saveRuntimePrefs,
} from "../bridge/client";
import type {
  AgentSeat,
  ChatMessage,
  InterfaceSettings,
  PermissionMode,
  ProviderSummary,
  RightPanelTab,
  RuntimePreferences,
  SessionRecord,
  SessionSortMode,
  SettingsPageId,
  WorkspaceFile,
  WorkspaceMode,
} from "../bridge/types";
import { Titlebar } from "../ui/Titlebar";
import { Sidebar } from "../ui/Sidebar";
import { SelectField } from "../ui/SelectField";
import { ChatStream } from "../ui/ChatStream";
import { ProEditor } from "../ui/ProEditor";
import { RightPanel } from "../ui/RightPanel";
import { CommandPalette, SettingsModal } from "../ui/Drawers";

function resolveTheme(mode: InterfaceSettings["theme"]): "light" | "dark" {
  if (mode === "light" || mode === "dark") return mode;
  return window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

export function App() {
  const [settings, setSettings] = useState<InterfaceSettings>(() => loadLocalSettings());
  const [prefs, setPrefs] = useState<RuntimePreferences>(() => loadRuntimePrefs());
  const [providers, setProviders] = useState<ProviderSummary[]>(INITIAL_PROVIDERS);
  const [sessions, setSessions] = useState<SessionRecord[]>(INITIAL_SESSIONS);
  const [openTabIds, setOpenTabIds] = useState<string[]>(
    INITIAL_SESSIONS.slice(0, 4).map((s) => s.id),
  );
  const [activeSessionId, setActiveSessionId] = useState<string>(INITIAL_SESSIONS[0].id);
  const [sessionSort, setSessionSort] = useState<SessionSortMode>("recent");

  const [newSessionDialog, setNewSessionDialog] = useState<{
    title: string;
    project: string;
    model: string;
    permissionMode: PermissionMode;
  } | null>(null);

  const [files, setFiles] = useState<WorkspaceFile[]>(INITIAL_FILES);
  const [activeFilePath, setActiveFilePath] = useState<string>(INITIAL_FILES[0].path);

  const [baseAgents] = useState<AgentSeat[]>(INITIAL_AGENTS);
  const [focusedAgentId, setFocusedAgentId] = useState<string>("main");

  // Merge user-defined Fusion identities into the live Team roster & @mention menu
  const agents = useMemo<AgentSeat[]>(() => {
    const groupAccentMap = new Map(prefs.fusionGroups.map((g) => [g.groupId, g.accent]));
    const customSeats: AgentSeat[] = prefs.fusionRoleBindings
      .filter((role) => !role.builtin)
      .map((role) => {
        const resolvedModel =
          role.mode === "pinned"
            ? role.pinnedModel
            : role.tier === "L3"
              ? prefs.fusionLights[0]?.model ?? role.pinnedModel
              : prefs.fusionWorkers[0]?.model ?? role.pinnedModel;
        const accent = groupAccentMap.get(role.groupId) ?? "#6C8EE8";
        return {
          id: `fusion-${role.roleId}`,
          group: role.groupId,
          name: role.label,
          shortCode: role.label.slice(0, 2).toUpperCase(),
          roleLabel: role.description || role.label,
          status: "idle",
          activity: role.description || `${role.tier} · ${role.mode === "pinned" ? resolvedModel : "Pool"}`,
          model: resolvedModel,
          tokensUsed: 0,
          pack: {
            id: `pack-${role.roleId}`,
            name: role.label,
            author: "Custom Fusion",
            accent,
            framing: "half-body",
            alphaBackground: true,
            avatarUrl: "",
            stageUrl: "",
            stageKind: "image",
            motionLabel: "Standby",
          },
        };
      });
    return [...baseAgents, ...customSeats];
  }, [baseAgents, prefs.fusionGroups, prefs.fusionRoleBindings, prefs.fusionWorkers, prefs.fusionLights]);

  const [rightOpen, setRightOpen] = useState<boolean>(true);
  const [rightTab, setRightTab] = useState<RightPanelTab>("team");
  const [irisActive, setIrisActive] = useState<boolean>(false);

  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsPage, setSettingsPage] = useState<SettingsPageId>("appearance");
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [composerSeed, setComposerSeed] = useState("");

  const openSettingsAt = (pageId: SettingsPageId = "appearance") => {
    setSettingsPage(pageId);
    setSettingsOpen(true);
  };

  // Draggable split-pane state
  const [draggingSide, setDraggingSide] = useState<"left" | "right" | null>(null);
  const dragStartRef = useRef<{ x: number; initial: number }>({ x: 0, initial: 0 });

  const resolvedTheme = useMemo(() => resolveTheme(settings.theme), [settings.theme]);

  // Apply locked CSS variables to document root
  useEffect(() => {
    const root = document.documentElement;
    root.setAttribute("data-theme", resolvedTheme);
    root.setAttribute("data-reduced-motion", settings.reducedMotion ? "true" : "false");
    root.style.setProperty("--density", settings.panelDensity.toFixed(2));
    root.style.setProperty("--density-main", Math.min(1, settings.panelDensity + 0.04).toFixed(2));
    root.style.setProperty("--density-card", Math.min(1, settings.panelDensity + 0.06).toFixed(2));
    root.style.setProperty("--wp-opacity", settings.backgroundOpacity.toFixed(2));
    root.style.setProperty("--wp-blur", `${settings.backgroundBlur}px`);
    root.style.setProperty("--font-size-base", `${settings.fontSize}px`);
    if (settings.fontFamily) root.style.setProperty("--font-ui", settings.fontFamily);
    if (settings.monoFontFamily) root.style.setProperty("--font-mono", settings.monoFontFamily);
  }, [resolvedTheme, settings]);

  // Smooth pointer drag for resizable left sidebar & right panel
  useEffect(() => {
    if (!draggingSide) return;
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";

    const onMove = (e: PointerEvent) => {
      const dx = (e.clientX - dragStartRef.current.x) / settings.zoom;
      if (draggingSide === "left") {
        const nextLeft = Math.min(360, Math.max(180, Math.round(dragStartRef.current.initial + dx)));
        setSettings((prev) => ({ ...prev, leftWidth: nextLeft }));
      } else {
        const nextRight = Math.min(720, Math.max(380, Math.round(dragStartRef.current.initial - dx)));
        setSettings((prev) => ({ ...prev, rightWidth: nextRight }));
      }
    };

    const onUp = () => {
      setDraggingSide(null);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      setSettings((prev) => saveLocalSettings(prev));
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
    };
  }, [draggingSide, settings.zoom]);

  // Keyboard shortcuts
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key === ",") {
        e.preventDefault();
        setSettingsOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key === "\\") {
        e.preventDefault();
        setRightOpen((v) => !v);
      } else if (e.key === "Escape") {
        setPaletteOpen(false);
        setSettingsOpen(false);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const updateSettings = (patch: Partial<InterfaceSettings>) => {
    setSettings((prev) => saveLocalSettings({ ...prev, ...patch }));
  };

  const updatePrefs = (patch: Partial<RuntimePreferences>) => {
    setPrefs((prev) => saveRuntimePrefs({ ...prev, ...patch }));
  };

  const activeSession =
    sessions.find((s) => s.id === activeSessionId) ?? sessions[0];
  const activeFile =
    files.find((f) => f.path === activeFilePath) ?? files[0];

  const handleSelectSession = (id: string) => {
    setActiveSessionId(id);
    if (!openTabIds.includes(id)) {
      setOpenTabIds((prev) => [...prev, id]);
    }
  };

  const handleCloseTab = (id: string) => {
    if (openTabIds.length <= 1) return;
    const idx = openTabIds.indexOf(id);
    const nextTabs = openTabIds.filter((tId) => tId !== id);
    setOpenTabIds(nextTabs);
    if (activeSessionId === id) {
      setActiveSessionId(nextTabs[Math.max(0, idx - 1)]);
    }
  };

  const openNewSessionModal = (projectName?: string) => {
    const proj = projectName || prefs.projects[0]?.name || "WittyWorkGo";
    setNewSessionDialog({
      title: "",
      project: proj,
      model: prefs.defaultModel || "Gemini 4",
      permissionMode: "auto",
    });
  };

  const createSessionNow = (
    projectName?: string,
    customTitle?: string,
    customModel?: string,
    customPerm: PermissionMode = "auto",
  ) => {
    const proj = projectName || prefs.projects[0]?.name || "WittyWorkGo";
    const num = sessions.length + 1;
    const id = `session-${Date.now()}`;
    const model = customModel || prefs.defaultModel || "Gemini 4";
    const effort = prefs.defaultEffort || "High";
    const title = customTitle?.trim() || `Session #${num}`;
    const created: SessionRecord = {
      id,
      title,
      project: proj,
      model,
      effort,
      permissionMode: customPerm,
      runState: "idle",
      updatedAgo: "now",
      updatedOrder: 0,
      subtitle: `${model} · ${proj}`,
      contextPercent: 1,
      contextUsedTokens: 1200,
      contextWindowTokens: 128000,
      lastTps: 66.0,
      contextTokensLabel: "1% · 1.2K/128K",
      usage: {
        input: 920,
        output: 180,
        cacheWrite: 100,
        cacheRead: 0,
        byModel: { [model]: 1200 },
        modelDetails: {
          [model]: { input: 920, output: 180, cacheWrite: 100, cacheRead: 0 },
        },
      },
      speed: {
        tokensPerSecond: 66.0,
        outputTokens: 180,
        modelSeconds: 2.7,
        firstTokenSeconds: 0.4,
        generationTokensPerSecond: 78.3,
      },
      messages: [
        {
          id: `${id}-m0`,
          role: "assistant",
          authorName: "Iris",
          modelName: model,
          avatarUrl: agents[0].pack.avatarUrl,
          timestamp: new Date().toTimeString().slice(0, 5),
          content: `Ready in project **${proj}**.`,
          tokens: 180,
          tps: 66.0,
        },
      ],
    };
    setSessions((prev) => [
      created,
      ...prev.map((s) => ({ ...s, updatedOrder: s.updatedOrder + 1 })),
    ]);
    setOpenTabIds((prev) => [...prev, id]);
    setActiveSessionId(id);
  };

  const handleChangeWorkspaceMode = (mode: WorkspaceMode) => {
    updateSettings({ workspaceMode: mode });
    if (mode === "pro") {
      setRightTab("chat");
      setRightOpen(true);
    } else if (rightTab === "chat") {
      setRightTab("team");
    }
  };

  const handleOpenFile = (path: string) => {
    setActiveFilePath(path);
    setRightOpen(true);
    if (settings.workspaceMode === "standard") {
      setRightTab("file");
    }
  };

  const handleOpenInPro = (path: string) => {
    setActiveFilePath(path);
    updateSettings({ workspaceMode: "pro" });
    setRightTab("chat");
    setRightOpen(true);
  };

  const handleSendMessage = (
    text: string,
    attachments?: Array<{ name: string; sizeLabel: string }>,
  ) => {
    const now = new Date().toTimeString().slice(0, 5);
    const promptTokEst = Math.max(24, Math.round(text.length * 0.45) + (attachments?.length ?? 0) * 180);
    const userMsg: ChatMessage = {
      id: `u-${Date.now()}`,
      role: "user",
      authorName: "Ryuji",
      timestamp: now,
      content: text,
      attachments,
    };
    const replyId = `a-${Date.now() + 1}`;
    const fullReply =
      settings.workspaceMode === "pro"
        ? `Checked \`${activeFile.path}\` in PRO context. Boundary invariants look clean; click **Diff** to inspect live edits or **Format** before saving.`
        : `Acknowledged in **${activeSession.model}** (\`${activeSession.effort}\` effort). Delegated verification from **Iris · Main** down the conducting light bars to **Go Coder** & **QA Runner**.`;

    const assistantMsg: ChatMessage = {
      id: replyId,
      role: "assistant",
      authorName: "Iris",
      modelName: activeSession.model,
      avatarUrl: agents[0].pack.avatarUrl,
      timestamp: now,
      thoughtSummary: `Routing via ${activeSession.model} · 0.42s`,
      thoughtTrace: [
        `Loaded context window (${activeSession.contextUsedTokens.toLocaleString()} / ${activeSession.contextWindowTokens.toLocaleString()} tokens)`,
        `Checked active workspace file ${activeFile.path}`,
      ],
      content: "",
      tokens: 0,
      tps: 0,
      streaming: true,
    };

    const startTime = performance.now();
    const baseUsed = activeSession.contextUsedTokens + promptTokEst;

    setSessions((prev) =>
      prev.map((s) =>
        s.id === activeSession.id
          ? {
              ...s,
              updatedAgo: "now",
              contextUsedTokens: baseUsed,
              contextPercent: Math.min(100, Math.max(1, Math.round((baseUsed / s.contextWindowTokens) * 100))),
              messages: [...s.messages, userMsg, assistantMsg],
            }
          : s,
      ),
    );

    let cursor = 0;
    const timer = window.setInterval(() => {
      cursor += 6;
      const done = cursor >= fullReply.length;
      const slice = fullReply.slice(0, cursor);
      const outTokens = Math.max(8, Math.round(slice.length * 0.65));
      const elapsedSec = Math.max(0.08, (performance.now() - startTime) / 1000);
      const liveTps = Number((outTokens / elapsedSec).toFixed(1));
      const totalUsed = baseUsed + outTokens;

      setSessions((prev) =>
        prev.map((s) =>
          s.id === activeSession.id
            ? {
                ...s,
                contextUsedTokens: totalUsed,
                contextPercent: Math.min(100, Math.max(1, Math.round((totalUsed / s.contextWindowTokens) * 100))),
                lastTps: liveTps,
                usage: done
                  ? {
                      ...s.usage,
                      input: s.usage.input + promptTokEst,
                      output: s.usage.output + outTokens,
                      byModel: {
                        ...s.usage.byModel,
                        [s.model]: (s.usage.byModel[s.model] ?? 0) + promptTokEst + outTokens,
                      },
                      modelDetails: {
                        ...s.usage.modelDetails,
                        [s.model]: {
                          input: (s.usage.modelDetails[s.model]?.input ?? 0) + promptTokEst,
                          output: (s.usage.modelDetails[s.model]?.output ?? 0) + outTokens,
                          cacheWrite: s.usage.modelDetails[s.model]?.cacheWrite ?? null,
                          cacheRead: s.usage.modelDetails[s.model]?.cacheRead ?? 0,
                        },
                      },
                    }
                  : s.usage,
                speed: {
                  tokensPerSecond: liveTps,
                  outputTokens: outTokens,
                  modelSeconds: Number(elapsedSec.toFixed(1)),
                  firstTokenSeconds: 0.4,
                  generationTokensPerSecond: Number((outTokens / Math.max(0.05, elapsedSec - 0.1)).toFixed(1)),
                },
                messages: s.messages.map((m) =>
                  m.id === replyId
                    ? {
                        ...m,
                        content: slice,
                        tokens: outTokens,
                        tps: liveTps,
                        streaming: !done,
                      }
                    : m,
                ),
              }
            : s,
        ),
      );
      if (done) window.clearInterval(timer);
    }, 32);
  };

  const handleApproveDiff = (diffId: string) => {
    setSessions((prev) =>
      prev.map((s) => ({
        ...s,
        messages: s.messages.map((m) =>
          m.diff && m.diff.id === diffId
            ? { ...m, diff: { ...m.diff, approved: !m.diff.approved } }
            : m,
        ),
      })),
    );
  };

  const handleUpdateFileContent = (path: string, content: string) => {
    setFiles((prev) => prev.map((f) => (f.path === path ? { ...f, content } : f)));
  };

  return (
    <div
      className="relative flex h-full w-full flex-col overflow-hidden"
      style={{ zoom: settings.zoom }}
    >
      {/* Layer 0: Optional Custom User Wallpaper */}
      {settings.backgroundImage && (
        <div
          aria-hidden="true"
          className="pointer-events-none fixed inset-0 z-0 bg-cover bg-center"
          style={{
            backgroundImage: `url("${settings.backgroundImage}")`,
            filter: `blur(${settings.backgroundBlur}px)`,
            opacity: settings.backgroundOpacity,
            transform: "scale(1.04)",
          }}
        />
      )}

      {/* Layer 1: Adaptive Theme Scrim */}
      {settings.backgroundImage && (
        <div
          aria-hidden="true"
          className="pointer-events-none fixed inset-0 z-0"
          style={{ background: "var(--scrim)" }}
        />
      )}

      {/* Layer 2: Crisp >=90% WittyWorkGo ADE Shell */}
      <div className="relative z-10 flex h-full min-h-0 w-full flex-col">
        <Titlebar
          lang={settings.language}
          leftWidth={settings.leftWidth}
          openTabIds={openTabIds}
          sessions={sessions}
          activeSessionId={activeSession.id}
          mode={settings.workspaceMode}
          irisActive={irisActive}
          aafServiceState={(() => {
            if (!irisActive) return "unconfigured" as const;
            if (prefs.aafMode === "custom") {
              const p = prefs.aafPath.trim();
              if (!p) return "unconfigured" as const;
              if (/(error|missing|invalid)/i.test(p) || !/\.(json|exe|app)$/i.test(p)) {
                return "error" as const;
              }
              return "online" as const;
            }
            return prefs.aafFound.trim() ? ("online" as const) : ("unconfigured" as const);
          })()}
          onToggleIris={() => setIrisActive((v) => !v)}
          onOpenAafSettings={() => {
            setSettingsPage("programs");
            setSettingsOpen(true);
          }}
          onSelectTab={handleSelectSession}
          onCloseTab={handleCloseTab}
          onNewTab={() => openNewSessionModal(activeSession.project)}
          onChangeMode={handleChangeWorkspaceMode}
        />

        <div className="relative flex min-h-0 flex-1 overflow-hidden">
          <Sidebar
            lang={settings.language}
            width={settings.leftWidth}
            projects={prefs.projects}
            files={files}
            activeFilePath={activeFile.path}
            sessions={sessions}
            openTabIds={openTabIds}
            activeSessionId={activeSession.id}
            sessionSort={sessionSort}
            onChangeSessionSort={setSessionSort}
            onSelectFile={handleOpenFile}
            onSelectSession={handleSelectSession}
            onNewSession={openNewSessionModal}
            onNewProject={(name, path) => {
              if (prefs.projects.some((p) => p.name.toLowerCase() === name.toLowerCase())) return;
              updatePrefs({
                projects: [
                  ...prefs.projects,
                  { id: `proj-${Date.now()}`, name, path, branch: "main" },
                ],
              });
            }}
            onCreateProjectEntry={(projectName, kind, entryName) => {
              const clean = entryName.trim();
              if (!clean) return;
              const isFolder = kind === "folder";
              const path = `${projectName}/${clean}`;
              const ext = clean.split(".").pop()?.toLowerCase();
              const langType: WorkspaceFile["lang"] =
                ext === "md" ? "markdown" : ext === "sql" ? "sql" : "go";
              const created: WorkspaceFile = {
                path,
                name: clean,
                project: projectName,
                kind,
                lang: langType,
                added: isFolder ? 0 : 1,
                removed: 0,
                originalContent: "",
                content: isFolder
                  ? ""
                  : langType === "markdown"
                    ? `# ${clean}\n\n`
                    : langType === "sql"
                      ? `-- ${clean}\n`
                      : `package main\n\n// ${clean}\n`,
              };
              setFiles((prev) => [...prev, created]);
              if (!isFolder) setActiveFilePath(path);
            }}
            onOpenCommandPalette={() => setPaletteOpen(true)}
            onOpenSettings={() => openSettingsAt("appearance")}
          />

          {/* Draggable Left Splitter (Double-click resets to 232px) */}
          <div
            role="separator"
            aria-orientation="vertical"
            title="Drag to resize sidebar (double-click to reset)"
            data-dragging={draggingSide === "left" ? "true" : "false"}
            onPointerDown={(e) => {
              dragStartRef.current = { x: e.clientX, initial: settings.leftWidth };
              setDraggingSide("left");
            }}
            onDoubleClick={() => updateSettings({ leftWidth: DEFAULT_SETTINGS.leftWidth })}
            className="resize-handle"
          />

          {/* Center Primary Stage */}
          {settings.workspaceMode === "standard" ? (
            <div className="flex min-h-0 min-w-0 flex-1">
              <ChatStream
                lang={settings.language}
                resolvedTheme={resolvedTheme}
                session={activeSession}
                agents={agents}
                providers={providers}
                hiddenModels={prefs.hiddenModels}
                compactAt={prefs.compactAt}
                compactAuto={prefs.compactAuto}
                composerSeed={composerSeed}
                onClearComposerSeed={() => setComposerSeed("")}
                onSendMessage={handleSendMessage}
                onApproveDiff={handleApproveDiff}
                onOpenFileReview={(path) => {
                  setActiveFilePath(path);
                  setRightOpen(true);
                  setRightTab("review");
                }}
                onResolveSpecialCard={(msgId, resolution, optionId, customAnswer) => {
                  setSessions((prev) =>
                    prev.map((s) => {
                      if (s.id !== activeSession.id) return s;
                      const updatedMsgs = s.messages.map((m) =>
                        m.id === msgId && m.specialCard
                          ? {
                              ...m,
                              specialCard: {
                                ...m.specialCard,
                                resolved: resolution,
                                selectedOptionId: optionId ?? m.specialCard.selectedOptionId,
                              },
                            }
                          : m,
                      );
                      const replyMsg: ChatMessage | null = customAnswer
                        ? {
                            id: `u-ask-${Date.now()}`,
                            role: "user",
                            authorName: "Ryuji",
                            timestamp: new Date().toTimeString().slice(0, 5),
                            content: customAnswer,
                          }
                        : null;
                      return {
                        ...s,
                        runState:
                          resolution === "retried" || resolution === "approved"
                            ? "working"
                            : s.runState,
                        messages: replyMsg ? [...updatedMsgs, replyMsg] : updatedMsgs,
                      };
                    }),
                  );
                }}
                onOpenTeamPanel={() => {
                  setRightOpen(true);
                  setRightTab("team");
                }}
                onOpenPlanPanel={() => {
                  setRightOpen(true);
                  setRightTab("plan");
                }}
                onOpenProviderSettings={() => openSettingsAt("providers")}
                onChangeModel={(model) =>
                  setSessions((prev) =>
                    prev.map((s) => (s.id === activeSession.id ? { ...s, model } : s)),
                  )
                }
                onChangeEffort={(effort) =>
                  setSessions((prev) =>
                    prev.map((s) => (s.id === activeSession.id ? { ...s, effort } : s)),
                  )
                }
                onChangePermission={(permissionMode) =>
                  setSessions((prev) =>
                    prev.map((s) => (s.id === activeSession.id ? { ...s, permissionMode } : s)),
                  )
                }
              />
            </div>
          ) : (
            <ProEditor
              lang={settings.language}
              resolvedTheme={resolvedTheme}
              file={activeFile}
              onUpdateFileContent={handleUpdateFileContent}
              onAskIrisSelection={(prompt) => {
                setRightOpen(true);
                setRightTab("chat");
                setComposerSeed(prompt);
              }}
            />
          )}

          {/* Draggable Right Splitter + Right Panel */}
          {rightOpen ? (
            <>
              <div
                role="separator"
                aria-orientation="vertical"
                title="Drag to resize right panel (double-click to reset)"
                data-dragging={draggingSide === "right" ? "true" : "false"}
                onPointerDown={(e) => {
                  dragStartRef.current = { x: e.clientX, initial: settings.rightWidth };
                  setDraggingSide("right");
                }}
                onDoubleClick={() => updateSettings({ rightWidth: DEFAULT_SETTINGS.rightWidth })}
                className="resize-handle"
              />
              <RightPanel
                lang={settings.language}
                width={settings.rightWidth}
                resolvedTheme={resolvedTheme}
                hiddenModels={prefs.hiddenModels}
                compactAt={prefs.compactAt}
                compactAuto={prefs.compactAuto}
                workspaceMode={settings.workspaceMode}
                activeTab={rightTab}
                agents={agents}
                fusionGroups={prefs.fusionGroups}
                focusedAgentId={focusedAgentId}
                activeFile={activeFile}
                files={files}
                session={activeSession}
                providers={providers}
                composerSeed={composerSeed}
                onClearComposerSeed={() => setComposerSeed("")}
                onChangeTab={setRightTab}
                onCollapse={() => setRightOpen(false)}
                onFocusAgent={setFocusedAgentId}
                onMentionAgent={(tag) => {
                  setComposerSeed(tag);
                  if (settings.workspaceMode === "pro") {
                    setRightTab("chat");
                  }
                }}
                onSelectFile={handleOpenFile}
                onOpenInPro={handleOpenInPro}
                onOpenProviderSettings={() => openSettingsAt("providers")}
                onSendMessage={handleSendMessage}
                onApproveDiff={handleApproveDiff}
                onChangeModel={(model) =>
                  setSessions((prev) =>
                    prev.map((s) => (s.id === activeSession.id ? { ...s, model } : s)),
                  )
                }
                onChangeEffort={(effort) =>
                  setSessions((prev) =>
                    prev.map((s) => (s.id === activeSession.id ? { ...s, effort } : s)),
                  )
                }
                onChangePermission={(permissionMode) =>
                  setSessions((prev) =>
                    prev.map((s) => (s.id === activeSession.id ? { ...s, permissionMode } : s)),
                  )
                }
                onTogglePlanStep={(stepId) =>
                  setSessions((prev) =>
                    prev.map((s) =>
                      s.id === activeSession.id && s.plan
                        ? {
                            ...s,
                            plan: {
                              ...s.plan,
                              steps: s.plan.steps.map((st) =>
                                st.id === stepId
                                  ? {
                                      ...st,
                                      state:
                                        st.state === "completed"
                                          ? "pending"
                                          : st.state === "in_progress"
                                            ? "completed"
                                            : "in_progress",
                                    }
                                  : st,
                              ),
                            },
                          }
                        : s,
                    ),
                  )
                }
              />
            </>
          ) : (
            <button
              type="button"
              title="Open Right Panel (Ctrl+\\)"
              onClick={() => setRightOpen(true)}
              className="calm-ctl absolute top-2.5 right-3 z-20 flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg border"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                color: "var(--text-secondary)",
                boxShadow: "var(--shadow-card)",
              }}
            >
              <PanelRightOpen className="h-4 w-4" />
            </button>
          )}
        </div>
      </div>

      {/* Unified Glass Modal for New Session ("+" Tab / Sidebar New Session #8) */}
      <AnimatePresence>
        {newSessionDialog && (
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            className="fixed inset-0 z-[90] flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs"
            onClick={() => setNewSessionDialog(null)}
          >
            <motion.div
              initial={{ opacity: 0, scale: 0.96, y: 8 }}
              animate={{ opacity: 1, scale: 1, y: 0 }}
              exit={{ opacity: 0, scale: 0.96, y: 8 }}
              transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
              onClick={(e) => e.stopPropagation()}
              className="w-full max-w-md space-y-4 rounded-[13px] border p-5 select-none"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
                backdropFilter: "blur(20px)",
              }}
            >
              <div className="flex items-center justify-between border-b pb-3" style={{ borderColor: "var(--border)" }}>
                <div className="flex items-center gap-2">
                  <MessageSquarePlus className="h-4 w-4" style={{ color: "var(--accent)" }} />
                  <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {settings.language === "zh-CN" ? "新建协作会话" : "New Collaboration Session"}
                  </h3>
                </div>
                <button
                  type="button"
                  onClick={() => setNewSessionDialog(null)}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              <div className="space-y-3 text-[12px]">
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {settings.language === "zh-CN" ? "会话主题 (留空自动命名)" : "Session Title"}
                  </label>
                  <input
                    autoFocus
                    type="text"
                    value={newSessionDialog.title}
                    onChange={(e) =>
                      setNewSessionDialog((d) => (d ? { ...d, title: e.target.value } : d))
                    }
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        createSessionNow(
                          newSessionDialog.project,
                          newSessionDialog.title,
                          newSessionDialog.model,
                          newSessionDialog.permissionMode,
                        );
                        setNewSessionDialog(null);
                      } else if (e.key === "Escape") {
                        setNewSessionDialog(null);
                      }
                    }}
                    placeholder={`Session #${sessions.length + 1}`}
                    className="w-full rounded-[7px] border px-3 py-1.5 text-[12.5px] outline-none"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  />
                </div>

                <div className="grid grid-cols-2 gap-2.5">
                  <div>
                    <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                      {settings.language === "zh-CN" ? "所属项目" : "Project"}
                    </label>
                    <SelectField
                      value={newSessionDialog.project}
                      onChange={(next) =>
                        setNewSessionDialog((d) => (d ? { ...d, project: next } : d))
                      }
                      options={prefs.projects.map((p) => ({ value: p.name, label: p.name }))}
                      className="h-[32px] w-full rounded-[7px]"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                      {settings.language === "zh-CN" ? "权限策略" : "Permission"}
                    </label>
                    <SelectField
                      value={newSessionDialog.permissionMode}
                      onChange={(next) =>
                        setNewSessionDialog((d) =>
                          d ? { ...d, permissionMode: next as PermissionMode } : d,
                        )
                      }
                      options={[
                        {
                          value: "always-ask",
                          label: settings.language === "zh-CN" ? "始终询问 (Always Ask)" : "Always Ask",
                        },
                        {
                          value: "auto",
                          label: settings.language === "zh-CN" ? "工作区自动 (Auto)" : "Auto",
                        },
                        {
                          value: "full-access",
                          label: settings.language === "zh-CN" ? "完全权限 (Full Access)" : "Full Access",
                        },
                      ]}
                      className="h-[32px] w-full rounded-[7px]"
                    />
                  </div>
                </div>

                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {settings.language === "zh-CN" ? "默认协同模型" : "Model"}
                  </label>
                  <SelectField
                    value={newSessionDialog.model}
                    onChange={(next) =>
                      setNewSessionDialog((d) => (d ? { ...d, model: next } : d))
                    }
                    options={[
                      { value: "Fusion", label: "✦ Fusion (L1/L2/L3 Orchestrator)" },
                      ...providers
                        .filter((p) => p.enabled)
                        .flatMap((p) =>
                          p.models.map((m) => ({
                            value: m.label || m.id,
                            label: `${p.name} · ${m.label || m.id}`,
                          })),
                        ),
                    ]}
                    className="h-[32px] w-full rounded-[7px]"
                  />
                </div>
              </div>

              <div className="flex items-center justify-end gap-2 border-t pt-3" style={{ borderColor: "var(--border)" }}>
                <button
                  type="button"
                  onClick={() => setNewSessionDialog(null)}
                  className="calm-ctl cursor-pointer rounded-[7px] border px-3.5 py-1.5 text-[12px]"
                  style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
                >
                  {settings.language === "zh-CN" ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    createSessionNow(
                      newSessionDialog.project,
                      newSessionDialog.title,
                      newSessionDialog.model,
                      newSessionDialog.permissionMode,
                    );
                    setNewSessionDialog(null);
                  }}
                  className="cursor-pointer rounded-[7px] px-4 py-1.5 text-[12px] font-semibold"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {settings.language === "zh-CN" ? "创建并切换" : "Create Session"}
                </button>
              </div>
            </motion.div>
          </motion.div>
        )}
      </AnimatePresence>

      {/* Unified 12-Page Settings Modal & Command Palette */}
      <SettingsModal
        open={settingsOpen}
        initialPage={settingsPage}
        resolvedTheme={resolvedTheme}
        settings={settings}
        prefs={prefs}
        providers={providers}
        onClose={() => setSettingsOpen(false)}
        onChangeInterface={updateSettings}
        onResetInterface={() => setSettings(saveLocalSettings(DEFAULT_SETTINGS))}
        onChangePrefs={updatePrefs}
        onToggleProvider={(id) =>
          setProviders((prev) =>
            prev.map((p) => (p.id === id ? { ...p, enabled: !p.enabled } : p)),
          )
        }
        onToggleOAuth={(id) =>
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
          )
        }
        onAddByokProvider={(created) => setProviders((prev) => [created, ...prev])}
      />
      <CommandPalette
        open={paletteOpen}
        lang={settings.language}
        sessions={sessions}
        files={files}
        onClose={() => setPaletteOpen(false)}
        onSelectSession={handleSelectSession}
        onSelectFile={handleOpenFile}
        onToggleTheme={() =>
          updateSettings({ theme: resolvedTheme === "dark" ? "light" : "dark" })
        }
        onToggleMode={() =>
          handleChangeWorkspaceMode(
            settings.workspaceMode === "standard" ? "pro" : "standard",
          )
        }
        onOpenSettings={() => setSettingsOpen(true)}
      />
    </div>
  );
}
