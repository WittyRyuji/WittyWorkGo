# WittyWorkGo desktop shell and service contracts

> **Windows desktop · [P4.4 execution](#p44-desktop) and [stream delivery](#p44-delivery) · 2026-12-30**
> [P4.3 admission and dispatch](p43_acceptance_report.md) are implemented. See [execution and storage](p44_acceptance_report.md) and [desktop acceptance](p44_desktop_stream_acceptance.md).
> The native build targets Windows amd64 with Go 1.27, `CGO_ENABLED=0`, Wails v3.1.0 and WebView2. Other desktop platforms remain future work.
> See [P4.2 acceptance](p42_acceptance_report.md) for the Windows walkthrough and [P4.1 acceptance](p41_final_fix_report.md) for retry and attachment coverage.
> Frozen Boundary: `package temp` stays **strictly frozen** (kept only as `--legacy` fallback until deleted cleanly at the end of Phase 7).

---

## 1. Architectural Principles & Dependency Boundaries

1. **Zero Wails Leakage into `core/`**:
   - `core`, `core/locale`, `core/provider/*`, `core/capsule`, and `core/session` NEVER import Wails or `desktop`.
   - Inside `package desktop`, **only** `desktop/launch_windows.go` (`//go:build windows && desktop`) imports `github.com/wailsapp/wails/v3/pkg/application`.
   - `desktop/desktop.go`, `desktop/assets.go`, `desktop/logger.go`, `desktop/service/*` (`package service`), and `desktop/aaf/*` (`package aaf`) stay **100% pure Go stdlib + `core/*`** (with `desktop/assets.go` reading local AAF pack avatar paths through `desktop/aaf`), obeying a strictly unidirectional DAG (`main -> desktop -> {desktop/service, desktop/aaf} -> core/*`).
   - `core/settings.go` stays lean (`language`, `proxy`, `defaults`, shared base `interface` + generic atomic `LoadSettingsSection`/`SaveSettingsSection`); all desktop-exclusive visual prefs, shortcuts, AAF config, and pre-defined Phase 7 Fusion contracts live in `desktop/service/settings.go` under `settings.json["desktop"]`.
2. **Strict Strong Typing Across IPC**:
   - Every Go Service method accepts and returns concrete typed structs with explicit `json:"..."` tags — **zero `map[string]any`** across the Wails IPC boundary.
   - All user-facing errors returned to WebView are formatted through `core/locale` (`SurfaceDesktop = 1`), while low-level Go errors remain structured English diagnostics in `log/`.
3. **Zero Secret Leakage**:
   - `ProviderService` encrypts API keys & OAuth tokens inside `core/provider` (`SecretBox`: AES-256-GCM + HKDF-SHA256). Plaintext secrets **never** cross back from Go to WebView; only masked hints (`••••1234`), key slot names, and connection states are returned.
4. **Native External AAF Companion Decoupling**:
   - Global **Iris** desktop companion runs as an external native AAF process discovered automatically via **`%LOCALAPPDATA%\AAF\runtime.json`** (or user-configured custom path in `Settings -> External Programs`), verified against the live schema `{ protocolVersion, addr, token, pid, activePack }`.
   - Right Panel **`Team`** tab remains strictly **Session-Scoped** (`SessionAgentFlow` + collapsed L2D portrait & 3D starlight orbit + Sub-Agent inspector).
5. **Single Source of Truth for Desktop Localization (`desktop/ui/locale/`)**:
   - `desktop/ui/locale/{en-US,zh-CN}.md` is the canonical desktop catalog owned by the frontend; `desktop/ui/bridge/locale.ts` bundles it statically via Vite `?raw` (zero IPC latency, zero hardcoded TS catalog duplication), while Go `desktop.NewLocaleRouter` embeds the exact same `ui/locale/*.md` files via `Router.MountSurfaceFS` for Win32 native dialogs and service boundary errors (keeping `core/locale` free of Desktop UI strings).

---

## 2. Package Layout & Build-Tag Topology

```text
WittyWorkGo/
├── main.go                           # Mode dispatch: default Wails desktop (-tags desktop) | --legacy (frozen temp/) | --service | --desktop-api (dev loopback)
├── core/
│   ├── settings.go                   # [M3.1 DONE] Generic atomic LoadSettingsSection / SaveSettingsSection (zero desktop UI structs in core/)
│   └── data_local.go                 # [M3.1 DONE] CacheWallpaperDir() (<DataRoot>/cache/wallpaper)
└── desktop/                          # package desktop (minimal shell assembly + AssetHandler; bilingual comments on all declarations)
    ├── desktop.go                    # [DONE] .h-style header: Config, App, NewApp, AssetHandler, Close()
    ├── assets.go                     # [DONE] Safe /wallpaper/*, /avatar/* & /aaf-pack/<packId>/avatar (single-segment + nosniff) + embedded ui/dist SPA fallback
    ├── logger.go                     # [DONE] Sanitized 2 MiB rolling <DataRoot>/log/{info,error}.YYYYMMDD.XXXX.log diagnostics writer
    ├── desktop_test.go               # [DONE] Shell assembly, AAF restart persistence, rolling logger, and AssetHandler security tests
    ├── launch_windows.go             # [DONE] //go:build windows && desktop — Wails v3 application.New, frameless WebView2 window, //go:embed all:ui/dist
    ├── win32_windows.go              # [DONE] //go:build windows && desktop — Pure-Go Win32 syscalls, sibling clipping, taskbar badge PNG renderer & MessageBoxW (zero Wails imports)
    ├── launch_stub.go                # [DONE] //go:build !(windows && desktop) — headless CI stub
    ├── lock_windows.go               # [DONE] Single-instance Named Mutex + IPC wake-up pipe on Windows
    ├── lock_unix.go                  # [DONE] Single-instance flock guard on macOS/Linux
    ├── aaf/                          # [DONE] package aaf — dedicated external AAF companion bridge (future pack/behavior/IPC expansion)
    │   ├── aaf.go                    # aaf.Bridge (Wails service): Probe, SetEnabled, SetConfig, EmitSessionState, 10s heartbeat
    │   ├── discovery.go              # %LOCALAPPDATA%\AAF\runtime.json reader, 127.0.0.1 SSRF guard, short-timeout HTTP transport
    │   └── aaf_test.go               # Loopback SSRF, Bearer redaction, probe, event emission & heartbeat tests
    ├── devapi/                       # [DONE] package devapi — opt-in loopback --desktop-api dev HTTP JSON-RPC + SSE bridge
    │   ├── devapi.go                 # Serve, NewHandler, SSEEventHub, strict url.Parse loopback CORS
    │   └── devapi_test.go            # CORS regression, RPC route matrix, slow subscribers and SSE lifecycle tests
    ├── stream.go                     # Byte-bounded native event fragmentation
    ├── service/                      # [DONE] package service — 5 pure-Go core UI services (zero Wails import, zero service_ stutter)
    │   ├── service.go                # .h-style header: Deps, EventSink, WindowDelegate, CompanionNotifier, Bundle
    │   ├── window.go                 # service.Window: frameless Min/Max/Close, Win32 resize, docked WS_CHILD browser, native pickers, allowlisted RevealPath
    │   ├── settings.go               # service.Settings: desktop-only appearance (>=90% density), runtime prefs, core/locale bundle, wallpaper/avatar import
    │   ├── prefs_normalize.go        # Default builders and strict bounds clamping for appearance, window geometry, Fusion roster & runtime prefs
    │   ├── skill_market.go           # GitHub Skill Market discovery, SKILL.md frontmatter parser, and confined DataLocal/cache/skill install/uninstall
    │   ├── extension_scan.go         # Read-only local Skill/MCP discovery across installed clients and DataLocal StorageStats accounting
    │   ├── mcp_store.go              # SecretBox-sealed <DataRoot>/auth/mcp.json CRUD for managed MCP servers & redacted secrets
    │   ├── provider.go               # service.Provider: 4-backend BFF aggregator (api/gpt/grok/acp), BYOK CRUD, SecretBox redaction
    │   ├── provider_auth.go          # OAuth PKCE/Device sign-in orchestration and auth/acp.json custom binary path persistence
    │   ├── provider_probe.go         # Cold-start disk model cache, bounded background probe retries, and capability lookup
    │   ├── stream_delivery.go        # Delivery identity, terminal counters and catalog watermark
    │   ├── session.go                # Send/Steer/Retry admission, prompt resolution, model choices and DataWitty events
    │   ├── permission_store.go       # Interaction approval gateway, core/safety adapter, and SecretBox-sealed auth/permissions.json persistence
    │   ├── attachment_prep.go        # Decode text, validate document bodies, prepare media and attach trusted part references
    │   ├── workspace.go              # service.Workspace: workspace.json & project catalog CRUD, picked-path auth, Git branch cache
    │   ├── workspace_file.go         # EvalSymlinks-confined file tree, lossless core/tool encoding read/write, chat-link preview & go/format
    │   └── service_test.go           # Consolidated white-box tests covering all 5 services (CGO_ENABLED=0 WITTYCODE_OFFLINE=1)
    └── ui/                           # [DONE] Self-contained React 19 + TS + Vite frontend root (zero Node/Vite files at desktop/ root)
        ├── asset/{icon,image,sound}/ # Categorized static media (incl. 16 canonical AI-tan close-ups) served via Vite publicDir: "asset"
        ├── bridge/                   # Modular bridge: client, events, locale, composerDraftStore, mappers barrel + {modelCatalog,fusionReadiness,activityExtractor,personaCatalog,windowHydrator,streamReducer}
        ├── component/                # ADE UI components: chat/*, rightpanel/*, settings/*, AppSettingsHost, NewProjectModal, FullAccessUnlockModal, GlobalEditContextMenu, tokens.css
        ├── src/                      # React 19 application entry (App.tsx, main.tsx) + hooks/{bootCache,useFusionRoster,useRightPaneModules,useProviderCatalog,useWorkspaceExplorer,useSessionCrud,useTurnExecution,useLiveBootstrap}
        ├── index.html                # HTML shell referencing ./icon/favicon.ico
        ├── package.json              # Frontend package manifest + node_modules/ (gitignored)
        ├── tsconfig.json             # Strict TS config covering src/, component/, bridge/
        └── vite.config.ts            # Vite build emitting temporary ui/dist/ (auto-deleted by scripts/build_desktop.ps1)
```

### 2.1 Windows `CGO_ENABLED=0` Automated Build & Strict Gate Commands

```powershell
# 1. Run all 7 strict repository gates (gofmt, go vet, AST comments/DAG/Wails/shims/assets/locale, frozen temp/, tsc, tests, 6-OS cross-compile)
powershell -ExecutionPolicy Bypass -File scripts/verify_gates.ps1

# 2. Build native Windows Wails v3 executable (runs gates, builds temporary desktop/ui/dist, runs go vet -tags desktop, auto-cleans ui/dist in finally)
powershell -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -Out "$env:TEMP\wittyworkgo.exe"
```

> **Dependency Note (`go.mod`)**: Pure-Go third-party modules active through Phase 3.5 are strictly `modernc.org/sqlite`, `github.com/wailsapp/wails/v3` (isolated behind `//go:build windows && desktop` in `desktop/launch_windows.go`), and `golang.org/x/text` (Layer 1 `core/tool/encoding.go`) — zero CGo required.

---

## 3. Go ↔ Frontend Service Interface Contract (6 Services)

Every service method takes `ctx context.Context` (Wails v3 auto-injects request context) and returns `(Result, error)` with `*locale.Error` formatting at the boundary.

### 3.1 `service.Window` (`desktop/service/window.go`)

Supports the locked frameless Chrome-tab titlebar (`wails-drag` / `wails-no-drag`), Win32 edge resize, docked in-pane WebView2 browser, and OS-native pickers.

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `Minimize()` | — | `void` | Native Win32 minimize |
| `ToggleMaximize()` | — | `WindowStateDTO { maximized: bool }` | Double-click titlebar or `□` button |
| `Close()` | — | `void` | Closes docked browser child & initiates graceful shutdown (`session.Manager.Close()`) |
| `StartResize(edge string)` | `"e"\|"w"\|"n"\|"s"\|"ne"\|"nw"\|"se"\|"sw"` | `void` | Posts Win32 `WM_NCLBUTTONDOWN` for large frameless resize hit-targets |
| `PickDirectory(title string)` | `title` | `PathPickDTO { path: string, cancelled: bool }` | Used by `Add Project` & `Custom Path` |
| `PickFile(req FilePickReq)` | `{ title, filters[] }` | `PathPickDTO` | Used by Wallpaper, Avatar, Sound & AAF custom path |
| `RevealPath(kind, projectId string)` | `"datalocal" \| "logs" \| "project"` + optional `projectId` | `void` | Powers clickable `DataLocal & Logs` links in `Settings -> About` (highlights via `explorer.exe /select,`, validates path allowlist) |
| `OpenLocalPath(absPath string)` | Local file path | `void` | Opens safe local files in the OS default handler after rejecting executable/script/shortcut extensions and `isSensitivePreviewPath` credential files |
| `OpenExternalURL(url string)` | `url` (`https://` / `http://` only) | `void` | Opens OAuth authorize URLs & About contact/docs safely |
| `SyncEmbeddedBrowser(req)` | `EmbeddedBrowserSyncReq { tabId, visible, url, x, y, width, height, viewportWidth, viewportHeight }` | `void` | Docks frameless `WS_CHILD` WebView2 directly inside Right Panel Browser pane (no popup windows, bypasses `X-Frame-Options`) |
| `CloseEmbeddedBrowserTab(tabId string)` | `tabId` | `void` | Destroys a closed docked browser tab's native `WS_CHILD` WebView2 instance cleanly |
| `EmbeddedBrowserNav(tabId, action)` | `tabId`, `"back" \| "forward" \| "reload"` | `void` | Dispatches navigation commands to docked in-pane WebView2 |
| `SetTaskbarBadge(count int)` | `count` | `void` | Renders native Win32 `ITaskbarList3` red numeric badge for sessions awaiting attention |
| `ProbeEmbedURL(ctx, url string)` | `url` (`http`/`https`) | `WebProbeDTO { url, embeddable, title?, reason?, statusCode? }` | Inspects `X-Frame-Options` & CSP `frame-ancestors` using shared reusable HTTP client |

### 3.2 `service.Settings` (`desktop/service/settings.go`)

Owns `<DataRoot>/settings.json["desktop"]` atomic IO, `core/locale` (`SurfaceDesktop = 1`), custom wallpaper/avatar caching, Skill Market local install, and real storage stats.

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `Bootstrap()` | — | `BootstrapDTO` | Single cold-start RPC returning `{ interface, prefs, locale, availableLanguages, dataLocalDir, version }` |
| `LocaleBundle(lang string)` | `lang` (`"en-US"`, `"zh-CN"`, ...) | `LocaleBundleDTO { language, baseLanguage, entries[] }` | Served directly from embedded `core/locale` (`SurfaceDesktop`) |
| `Interface()` / `UpdateInterface(patch)` / `ResetInterface()` / `ResetCorruptSettings()` | Partial `InterfacePatchDTO` | `DesktopInterfaceDTO` | Clamps `panelDensity ∈ [0.90, 1.00]`, `backgroundOpacity ∈ [0, 1.00]`, `backgroundBlur ∈ [0, 24]`, `rightWidth ∈ [340, 2400]`; `ResetCorruptSettings` backs up corrupt JSON and resets cleanly |
| `RuntimePrefs()` / `UpdateRuntimePrefs(next)` | `DesktopPrefsDTO` | `DesktopPrefsDTO` | `personaMd`, `projectAgentsMd`, `globalAgentsMd` and `globalAgentsMdCleared` feed the server-side prompt resolver. Explicitly clearing global rules keeps them empty across restart. Session preferences also carry `useLongContextThreshold`, `compactAuto`, `compactAt`, `maskAuto` and `maskKeep`. |
| `ImportWallpaper(sourcePath)` / `ClearWallpaper()` | Local image (`png/jpg/webp/gif`, `<= 16 MiB`) | `WallpaperDTO { url: "/wallpaper/<file>", bytes }` | Copies into `DataLocal.CacheWallpaperDir()`, served zero-copy via `AssetHandler` |
| `ImportAvatar(sourcePath)` | Local image/GIF (`<= 16 MiB`) | `WallpaperDTO { url: "/avatar/<file>", bytes }` | Copies into `DataLocal.CacheAvatarDir()`, updates `defaultAgentAvatar` |
| `CheckForUpdates()` | — | `UpdateStatusDTO` | Reserved online updater snapshot (`currentVersion`, `latestVersion`, `releaseUrl`) |
| `StorageStats()` | — | `StorageStatsDTO { maxGiB, historyMiB, dumpMiB, cacheMiB, indexMiB, totalMiB }` | Exact non-overlapping disk usage across `session`, `cache`, `log`, `memory` |
| `DiscoverLocalExtensions()` | — | `[]LocalExtensionDTO` | Read-only scan of `DataLocal.CacheSkillDir()` + local AI client skill/MCP metadata (never reads env/secrets) |
| `FetchOnlineSkills(ctx, repo)` / `FetchSkillContent(ctx, rawUrl)` | GitHub `owner/repo` / allowlisted GitHub raw URL | `[]OnlineSkillDTO` / `string` | Queries GitHub Git Trees API for `SKILL.md` entries and fetches verified previews |
| `InstallMarketSkill(req)` / `UninstallMarketSkill(slug)` | `InstallSkillReq` / `slug` | `LocalExtensionDTO` / `void` | Confined under `DataLocal.CacheSkillDir()` (`<DataRoot>/cache/skill/<slug>/SKILL.md`) |
| `ListMCPServers()` / `SaveMCPServer(req)` / `DeleteMCPServer(id)` | `SaveMCPServerReq` / `id` | `[]MCPServerDTO` / `MCPServerDTO` / `void` | Manages SecretBox-encrypted custom MCP servers in `<DataRoot>/auth/mcp.json` (`mcp_store.go`), returning redacted key names only |

### 3.3 `service.Provider` (`desktop/service/provider.go`)

Thin, stateless facade over Phase 1 `core/provider` (`Switcher`, `api`, `gpt`, `grok`, `acp`, `Discovery`) with cold-start disk model caching (`DataLocal.CacheProviderModelsFile()`). **Zero secrets returned.**

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `ListProviders()` / `RefreshProviders()` | — | `[]ProviderSummaryDTO` | `ListProviders` is strictly non-blocking (`<1ms`) using local BYOK + `cache/provider_models.json`; `RefreshProviders` forces live reachability & catalog probe |
| `ListModels(refresh bool)` | `refresh` | `ModelCatalogDTO { models: []ModelInfoDTO, warnings: []string }` | Queries `Switcher.Models(ctx)` + `LookupBuiltinSpec` (context windows, efforts, vision) |
| `SaveByokProvider(req SaveByokProviderReq)` | `{ id?, name, apiProtocol, baseUrl, keyMode, envVar?, plaintextKey?, models[] }` | `ProviderSummaryDTO` | Seals `plaintextKey` via `SecretBox` (preserving existing sealed key on edit when protocol+baseURL unchanged) |
| `DeleteByokProvider(providerId string)` | `providerId` | `void` | Removes BYOK provider & its sealed slots |
| `TestProvider(req TestProviderReq)` | `{ apiProtocol, baseUrl, keyMode, envVar?, plaintextKey? }` | `ConnectionTestDTO { ok, latencyMs, message }` | Lightweight `GET /models` (`core/provider/api.TestConnection`); zero hidden inference calls |
| `DiscoverModels(req DiscoverModelsReq)` | `{ apiProtocol, baseUrl, keyMode, envVar?, plaintextKey? }` | `[]ProviderModelConfigDTO` | Powers "Fetch Models" button in BYOK editor |
| `StartOAuthSignIn(backend string)` | `"gpt" \| "grok"` | `SignInChallengeDTO { backend, authUrl, userCode? }` | Starts PKCE loopback (ChatGPT) or Device Code (Grok); emits `witty:auth` on completion |
| `SignOutOAuth(backend string)` | `backend` | `void` | Clears sealed OAuth account & cached model list cleanly |
| `AcpStatus(profileId string)` | `"antigravity" \| "devin" \| "factory"` | `AcpProfileStatusDTO` | Wraps `acp.Host.ProfileStatus` + `DiscoveredProfileModels` + disk cache fallback |
| `SetAcpConfig(req SetAcpConfigReq)` | `{ profileId, enabled, mode, customPath }` | `AcpProfileStatusDTO` | Updates `auth/acp.json` and re-probes binary without clobbering cached catalog on timeout |
| `RefreshModelSpecs()` | — | `SpecSyncDTO { count, updated }` | Triggers `provider.SyncRemoteSpecs` via injected proxy-aware HTTP client |

### 3.4 `service.Session` (`desktop/service/session.go`)

The desktop delegates turn ownership to `core/session`. The Wails and loopback development bridges call the same service methods. [The TypeScript facade](../desktop/ui/bridge/events.ts) supplies user content and preferences. The service resolves the project directory and builds prompts in Go. The three frontend turn requests omit `instructions`. Go callers retain the existing instruction fields.

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `ListCatalog(filter ListCatalogReq)` | `{ workspaceId?, projectId?, includeArchived?, limit? }` | `[]SessionCatalogDTO` | Reads the persisted catalog with live run state and permission overrides. The committed model and effort are authoritative. Optional `lastDelivery` holds the most recent terminal identity and counters for this host. |
| `Create(req CreateSessionReq)` | `{ title?, workspaceId?, projectId?, modelId, effort?, contextWindow? }` | `SessionDetailDTO` | Allocates `core.SessionID`, opens Capsule, returns initial hydrated session |
| `Open(sid string)` | `sid` | `SessionDetailDTO` | Returns the catalog, window, usage, optional active turn and optional `pendingTurn` with its current identity and retry capabilities. P4.2 also returns window budgets and any active or paused compression progress. |
| `LoadPageBefore(req LoadPageReq)` | `{ sid, beforeTurnSeq, pageSize }` | `capsule.WindowPage` | History pagination defaults to three turns. [Delivery repair](#p44-delivery) requests one exact committed turn. |
| `Rename(sid, title)` / `SetPinned(sid, pinned)` / `SetArchived(sid, archived)` / `SetProject(sid, pid)` / `Fork(sid)` / `Delete(sid)` | `sid` + value | `void` / `SessionDetailDTO` | Persists across `session.json` & `session/index.db` (tombstone delete, branch fork, and project binding) |
| `SelectModel(req)` | `{ sid, modelId?, origin?, effort?, contextWindow?, permissionMode? }` | `void` | Persists the selection immediately. An effort-only call preserves the selected model and window. Execution switches lazily. |
| `Send(req)` / `Steer(req)` | `SendTurnReq` with `sid`, `text`, optional `clientMessageId`, `attachments`, `contextChips` and turn options | `SendAckDTO` | Checks the projected input before reserving a slot or requesting a yield. A Steer may be queued. |
| `Retry(req)` | `RetryTurnReq` with `sid`, `pendingTurnId`, optional `stripAttachments`, `retryVersion` and turn options | `SendAckDTO` | Reconstructs the identified pending input in place. The caller cannot supply replacement text, files or references. |
| `Compact(req CompactSessionReq)` | `{ sid, modelId?, effort? }` | `CompactResultDTO` | Explicit `/compact` on an idle session. Only a committed change invalidates the old ACP binding. Stop interrupts the current operation. |
| `Cancel(sid, pendingClientIDs)` | `sid`, `pendingClientIDs?` | `CancelResultDTO { sid, unsentSteerIds }` | Returns the IDs of unsent steers in order. Only these queue entries are eligible for the existing cancel-and-return flow. |
| `ResolveInteraction(req ResolveInteractionReq)` | `{ sid, callId, action, optionId?, scope?, answers? }` | `void` | Wakes blocked ACP `provider.InteractFunc` channel and seals cross-project allow rules into `<DataRoot>/auth/permissions.json` |
| `IsFullAccessUnlocked()` / `UnlockFullAccess()` | — | `bool` / `void` | Queries or persists the one-time SecretBox-sealed `fullAccessUnlocked` authorization flag in `<DataRoot>/auth/permissions.json` required across all 6 Full-mode entry gates |

#### Retry client migration

**Breaking change.** A session ID alone no longer authorizes a retry. The error card must refer to the failure the user selected. Never obtain a new ID behind an old card and resubmit it automatically.

| Field | Source | Use |
|---|---|---|
| `clientMessageId` | Composer | Ties a Send or Steer to its optimistic bubble and any return to the composer. |
| `pendingTurnId` | `witty:data` error payload or `Open(sid).pendingTurn` | Identifies a recoverable failed or cancelled attempt. Keep the ID on both the user bubble and its error card. |
| `retryVersion` | An oversized retry preview | Confirms one specific preview. Keep the same pending ID, model, effort, attachment choice and other options. |

The initial call for a text-only retry carries the pending ID and the intended options. Values in angle brackets below are placeholders.

```json
{
  "sid": "<session-id>",
  "pendingTurnId": "<id-from-the-selected-failure>",
  "stripAttachments": true
}
```

If the reply has `accepted=false` and `needsOversizeConfirm=true`, show `oversizeReason`, token or byte estimates and limits, and the largest attachment when available. Only after the user confirms, repeat the original call with the additional `forceSend` and `retryVersion` fields.

```json
{
  "sid": "<session-id>",
  "pendingTurnId": "<id-from-the-selected-failure>",
  "stripAttachments": true,
  "forceSend": true,
  "retryVersion": "<version-from-this-preview>"
}
```

- `accepted=true` acknowledges admission or queueing. Use the event stream to learn whether the model started and whether the turn completed. Do not remove the error card on the RPC reply alone.
- An absent or stale pending ID requires refreshing the session view. A stale confirmation requires a new ordinary preview. A retry that fails again creates a new pending identity. Never persist either identifier in a draft or derive one from `turnSeq`.
- Send, Steer and Retry accept `compactAuto`, `compactAt` and the one-use `compactVersion` alongside model and turn options. An oversized input and a history-only window change use different confirmations. Attachment access checks and the physical record limit apply in both cases.
- Check [session admission](session_design.md#p41-retry) and [input budgets](harness_p41_prompt.md#54-一条消息太大时同步预检询问) for the corresponding Go rules.

#### Recovery in the composer

| Situation | Expected action |
|---|---|
| A fails after starting | Only A has a retryable card. Bind it to A by `pendingTurnId`. |
| B is rejected before it starts | Remove B’s optimistic bubble. Restore B and its attachments and references when the composer is empty. Preserve A. |
| The user already entered C | Keep C intact, even if it contains only an attachment or reference. Keep B separately in the same session until the user clears the composer and selects **Restore to composer**. Restoring B sends nothing. |
| Retry confirmation is cancelled with Back, Close or Esc | Preserve the original card, all attachments, references and draft, including after a text-only choice. |
| Text-only retry starts | Use the server’s `retryText` and remove attachment and reference presentation. If execution rejects the attempt while the original is still pending, restore that original input. |

[Draft recovery](../desktop/ui/bridge/composerDraftStore.ts) deduplicates rejected submissions by session and message ID in memory. The independent recovery control is local to the running UI. The persisted failed turn can be recovered after restart. A failed manual `/compact` retains its separate action.

<a id="compact-confirmation"></a>

### P4.2 · Window settings, confirmation and progress

**Settings → Sessions.** `useLongContextThreshold` defaults to false. With this enabled, a valid model-specific `longContextThreshold` can lower the effective window. The catalog and persisted model choice keep their physical capacity. `Session.Open` exposes `physicalWindow`, `longContextThreshold`, `effectiveWindow` and optional `compactProgress`. Changing the setting alone does not start a billable call.

The default `compactAt` is 85% of the effective window. `maskKeep` counts complete recent turns from 0 to 5. The old `maskAt` percentage is ignored. Optional projection of old arguments or attachments must preserve the evidence required by the current request.

| Preview result | Desktop action | Confirmation |
|---|---|---|
| Input alone exceeds the limit | Offer editing or the existing explicit send action | `needsOversizeConfirm` and `forceSend`. Retry also requires `retryVersion` |
| Auto-compaction is off and the selected smaller window requires history compaction | Offer **Back** or **Compact this time** | `needsCompactConfirm` and a single-use `compactVersion` |
| Auto-compaction is on and history alone is over budget | Show progress and keep Stop available | Run all required segments without another prompt per segment |

For one-time compaction, resubmit the same operation with the same input, target, client identity and options. Return the version from the preview with `forceSend` unset or false. Retry still requires `pendingTurnId`. A stale version, different request or reopened session requires a fresh preview. Back, close and Escape preserve the original draft and attachments or the original failed turn.

The progress display uses `jobId`, `phase`, `completed`, `estimatedTotal`, `attempt`, `resumable` and `reason`. Stop follows the existing cancellation path. Return unsent Steers by ID, preserve the last valid checkpoint and avoid automatic resubmission. Opening a session restores progress without starting a model request. The summary checkpoint does not restore an unsent composer draft across a process restart.

See [the session service](../desktop/service/session.go), [the turn hook](../desktop/ui/src/hooks/useTurnExecution.ts), [the reducer](../desktop/ui/bridge/streamReducer.ts) and [the context specification](harness_p42_context.md).

<a id="p44-desktop"></a>

#### P4.4 · Turn status, recovery and memory settings

[Execution contract](harness_p44_loop.md#turn-loop) · [Session state](session_design.md#p44-session) · [Memory policy](harness_p44_loop.md#lattice)

The desktop displays the active Turn and Step of the selected SID. One Session can host many Turns. Each Turn runs its own Loop. The service retains admission and FIFO handoff. UI state cannot grant a file borrow, start another Loop or release an owner.

| User action or state | Required behavior |
|---|---|
| Steer or Queue | Bind Steer to the active Turn and distinguish received from applied. A queued task starts a fresh Turn on admission. Stop returns unsent items by identity without overwriting a newer draft. |
| Waiting | Distinguish a model question with options or free input, a tool approval, one-time compaction consent and a resource wait. Only the first three expect a matching response. File waits resolve through Library. |
| Interrupted operation | Offer **Continue** after a confirmed Step. Offer **Retry** only for a matching, safe pending failure. Keep the existing oversize, attachment and draft protections. Show localized reasons with sensitive details removed. |
| Retry countdown | An explicit reconnect limit of zero disables automatic attempts. Stop interrupts the countdown. Discard events from a stale execution. |
| Root or child history | Read the root's three-turn UI projection from `current_sse_ui.jsonl` after migration. Load the selected child SID's latest three turns on demand and release its sidebar view when closed. A QS result enters the parent history only once. |
| Usage | Show effective context occupancy separately from cumulative actual usage, cache breakdown and local memory. Label estimates and missing values. Do not add a child's usage twice. |

Settings shows the **Lattice cache limit** shared across sessions. Its counter covers the registered buffers and cache pages between context storage and the Harness Loop. The Go runtime, WebView2 and SQLite query allocations are outside that counter. Default to a fixed 128 MiB, with optional **Free Mem** percentage, a user ceiling and an adjustable pressure threshold of 85% by default. Show the current effective limit and usage separately from configured values. Validate numeric bounds in the service as well as the form. The automatic cap follows external pressure and may fall below 128 MiB for safety. The 16 MiB Step buffer and its separate 8 MiB emergency allowance both count toward the host budget. Keep Lattice pressure independent of model compaction settings.

The live bridge exposes `Settings.MemoryStats()`, `Session.Continue({sid, continueId})` and `Session.ChildWindow({root, sid})`. Session detail includes the active Turn identity and available child SIDs. The frontend passes a targeted `steer` intent with the active Turn ID, preserves queue behavior and hides Retry on unverified executions. The pressure, free-memory share and fixed cap are independent of context compaction.

<a id="p44-delivery"></a>

#### P4.4 · Streaming from the host to the visible message

**Ownership.** Session commits a Turn once. Desktop checks separately that the user can see it. The [root UI projection](layout_spec.md#p44-layout) contains recent structured turns. In-flight fragments, React state and display cursors live in Desktop. They consume neither Lattice pages nor model input tokens. The model-facing [delta contract](provider_design.md#p44-provider) also applies to ACP after adaptation.

| Stage | Contract |
|---|---|
| Coalesce | [Session service](../desktop/service/session.go) merges adjacent deltas of the same SID, kind and ItemID within a 24 ms window. Control events flush the prior batch. A jump in source `seq` is normal. |
| Identify | [DeliverySink](../desktop/service/stream_delivery.go) binds `sid + turnSeq + turnId + epoch + streamId` at Turn start and assigns consecutive `deliveryNo` values after coalescing. `issuedMs` uses the host clock. Out-of-turn notices and `seq=0` rejections keep their identity. Dispatch runs outside the state lock. |
| Transport | [Windows host](../desktop/launch_windows.go) measures the complete event wrapper. At most 6 KiB goes inline, larger events use [parts](../desktop/stream.go) of at most 3,840 raw bytes exclusively in the main window. [Desktop API](../desktop/devapi/devapi.go) sends complete SSE events. A full 64-entry subscriber queue disconnects only that subscriber. |
| Receive | Early and official Wails subscriptions and EventSource use [one receiver](../desktop/ui/bridge/streamDelivery.ts). One sequential assembly can hold up to 16 MiB per SID. Out-of-order groups reserve their declared lengths and share **64 entries and 1 MiB** with waiting complete frames. Late parts of consumed frames cannot create another timer. A gap lasting 250 ms or a corrupt group requires reconciliation. |
| Check | Count raw UTF-8 text and reasoning separately with CRC32/IEEE before presentation. Model completion closes a request. Only the Session terminal event confirms a successful Turn. A committed response still needs a matching applied byte count, message identity, final delivery number and visible cursor. |

**Repair is read-only.** [Stream recovery](../desktop/ui/bridge/streamRecovery.ts) checks the visible tail after two frames and can remount the affected view before reading history. On an idle event, reconnect, visibility change or an unfinished foreground stream silent for two seconds, reconcile the catalog's `lastDelivery` with the bound execution. Silence or an idle catalog entry alone cannot prove completion. The host drops its per-SID terminal counters on deletion and at shutdown.

For target turn `t`, call `LoadPageBefore({sid, beforeTurnSeq: t + 1, pageSize: 1})`, using zero at the uint32 ceiling. Require the exact turn, a valid open generation and matching execution. A missing watermark needs a completed historical record. Never substitute an older turn, a cancelled attempt or a different SID. A failed first read allows three more attempts after 100, 300 and 900 ms. Exhaustion leaves the original text and a localized read-again action. Repair preserves pending inputs, attachments, approvals and Usage. It never calls Send, Steer, Retry, Continue or Compact.

**Rendering.** [The incremental scanner](../desktop/ui/bridge/inlineStream.ts) carries incomplete tags and code delimiters across deltas. Native reasoning appends to its active step. [The live hook](../desktop/ui/src/hooks/useLiveBootstrap.ts) batches ordinary deltas per frame and drains them at control boundaries. Its 6 ms dequeue budget cannot interrupt a React commit. [Markdown](../desktop/ui/bridge/markdownTail.ts) reuses completed units and targets 16 KiB for long tails. [Reveal](../desktop/ui/component/chat/SmoothStreamingText.tsx) catches up at 8,192 pending JS string units, 120 ms, visibility return or completion. Live replies retain the fade and position animation without applying a blur to a growing surface. [ChatStream](../desktop/ui/component/ChatStream.tsx) schedules one geometry pass per frame and keeps a reader's anchor when content above it changes.

[Repair plan](p44_desktop_stream_fix_plan.md) · [Windows acceptance and failure injection](p44_desktop_stream_acceptance.md) · [Comparison CSV](p44_desktop_stream_comparison.csv)

### 3.5 `service.Workspace` (`desktop/service/workspace.go`)

Confined workspace, project, and lightweight PRO editor IO (`workspace.json` + `project/<pid>/meta.json`).

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `ListWorkspaces()` / `CreateWorkspace(name)` / `DeleteWorkspace(wid)` | `name` / `wid` | `[]WorkspaceDTO` / `WorkspaceDTO` / `void` | Manages logical workspaces in `workspace.json` (protects last workspace; never deletes disk files) |
| `ListProjects()` / `AddProject(localPath)` / `AddProjectToWorkspace(req)` | `localPath` / `{ workspaceId, localPath, createIfMissing }` | `[]ProjectDTO` / `ProjectDTO` | Mounts or creates directory, writes `project/<pid>/meta.json`, detects Git branch (`HideWindow: true`) |
| `RemoveProject(pid)` / `RemoveProjectFromWorkspace(wid, pid)` | `wid`, `pid` | `void` | Unmounts metadata pointer only (never deletes user disk files) |
| `ListFiles(pid, maxDepth)` | `pid`, `maxDepth` | `[]FileTreeNodeDTO` | Skips `.git`, `node_modules`, `dist`; confined strictly inside project root |
| `ReadFile(pid, relPath)` / `ReadFileWithEncoding(pid, relPath)` / `ReadBinaryFile(pid, relPath)` / `ReadPickedFile(absPath)` / `ReadChatLinkFile(absPath)` | `pid` + `relPath` / `absPath` | `FileContentDTO` / `BinaryFileDTO` | `EvalSymlinks` prefix guard, lossless `core/tool` encoding preservation, picker/chat-link secret denylist, and `git show HEAD:<relPath>` diff baseline |
| `WriteFile(req WriteFileReq)` | `{ projectId, relPath, content, formatGo }` | `FileSaveDTO` | Unique `os.CreateTemp` atomic write inside mounted `pid`; optional pure-Go `go/format.Source` |
| `FormatContent(req FormatContentReq)` | `{ path, content }` | `FormatContentDTO` | In-memory formatter (`gofmt`, `json.Indent`, whitespace normalization) without extra trailing blank line |
| `CreateEntry(req CreateEntryReq)` | `{ projectId, relPath, kind: "file" \| "folder" }` | `FileTreeNodeDTO` | Safely creates new file or folder inside project root |

### 3.6 `aaf.Bridge` (`desktop/aaf/aaf.go`)

The native bridge reads the companion endpoint from the **Agent Avatar Framework (AAF)** runtime file (`%LOCALAPPDATA%\AAF\runtime.json`).

```json
{
  "protocolVersion": "1.0",
  "addr": "127.0.0.1:63473",
  "token": "<bearer>",
  "pid": 69716,
  "activePack": { "id": "gpt-chan", "name": "GPT娘", "version": "1.0.0" }
}
```

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `Probe()` | — | `AafStatusDTO { serviceState: "online" \| "unconfigured" \| "error", mode, resolvedPath, addr, pid, activePack?, errorText? }` | Resolves `%LOCALAPPDATA%\AAF\runtime.json` (or custom path), validates PID & loopback HTTP reachability — directly drives the **top-left `5.5px` service dot** on the titlebar Iris button |
| `SetEnabled(enabled bool)` | `enabled` | `AafStatusDTO` | Toggles event emission & companion linkage (`Desktop Companion` switch in popover) |
| `SetConfig(mode string, customPath string)` | `"auto" \| "custom"`, `customPath` | `AafStatusDTO` | Updates `Settings -> External Programs -> AAF` & triggers immediate `Probe()` |
| `EmitSessionState(sid string, state string, title string, detail string)` | Internal + optional manual test | `void` | Posts state update (`working` / `asking` / `done` / `error` / `idle`) to `http://<addr>` with `Authorization: Bearer <token>` (or `aaf emit` fallback) on every session transition; non-blocking with short timeout so AAF never stalls chat |

---

## 4. Real-Time Streaming & Event Bus Contract

The desktop transports the existing `core.DataWitty` envelope. [Delivery metadata](#p44-delivery) applies to a running Turn only. A native fragment is decoded before any business event is dispatched.

| Channel Name | Payload Type | Direction | Consumer |
| :--- | :--- | :--- | :--- |
| `witty:data` | `{seq, ts, kind, domain, sid, payload, delivery?}` | Go → Frontend | One logical event. The receiver verifies ordered delivery before the reducer updates text, reasoning, usage or Turn state. Legacy envelopes remain valid. |
| `witty:data-part` | `{sid, group, delivery?, partIndex, partCount, totalBytes, data}` | Go → Main WebView2 | Reassemble one serialized event from Base64 byte slices. Only the reconstructed event enters the reducer. |
| `witty:stream-reset` | Diagnostic signal | Go → Main WebView2 | Recheck pending identities if native delivery cannot frame an event. The signal grants no execution rights. |
| `witty:interact` | `InteractionEventDTO { sid, callId, kind, title, detail, options[] }` | Go → Frontend | Renders interactive `Asking` / `Approval` card in `ChatStream`; user reply calls `SessionService.ResolveInteraction` |
| `witty:aaf` | `AafStatusDTO` | Go → Frontend | Live background heartbeat (`10s` interval + on-demand `Re-probe AAF`) updating the `5.5px` top-left service dot (`green / gray / red`) |
| `witty:auth` | `AuthProgressDTO { backend, state, email?, errorText? }` | Go → Frontend | Updates OAuth sign-in state in `Settings -> Accounts & Models` when browser PKCE / Device Code completes |
| `witty:browser` | `BrowserEventDTO { tabId, url?, title?, loading, progress }` | Go → Frontend | Mirrors docked `WS_CHILD` WebView2 navigation state back into the Right Panel embedded browser address bar |
| `witty:window-state` | `{ maximized: boolean }` | Go → Frontend | Synchronizes native Win32 maximize/restore state with the frameless Titlebar controls |

### P4.3 dispatch and event identities

The service shares Send and Steer preflight. It reserves a runner or queues a follow-up through the session before acknowledging acceptance. Status labels only project that decision. An earlier runner cannot replace a newer status. Busy decisions use typed errors before translation.

The bridge declares `AgentRefDTO`, `HarnessTransitionDTO` and `LibraryEventDTO`. The existing `witty:interact` path continues to carry questions and approvals. Resource waiting needs no user response. Controlled dispatch emits separate numbered transitions with the existing timestamp and sequence. See the [event registry](harness_p43_router.md).

**P4.4 events.** Preserve the existing envelope and event identities. Mirror the [new domains](harness_p44_loop.md#events) only as registered. Validate unsigned values before conversion. Include the 32767 to 32768 boundary in bridge tests. Ordinary page reads and writeback blocks stay internal. Publish only state changes needed for display.

### Turn events used by the desktop

- `KindSystemError` may carry `pendingTurnId`. The UI offers ordinary retry only for a recoverable card with a matching identity. `pendingRetry=true` signals that the attempted retry was rejected and the original pending turn remains available.
- `KindSessionTurnStart` distinguishes retries via `retry` and `pendingTurnId`. For `stripAttachments=true` the payload includes `retryText`. [The reducer](../desktop/ui/bridge/streamReducer.ts) updates the matching message even when another bubble follows it.
- [Window hydration](../desktop/ui/bridge/windowHydrator.ts) restores the ID onto the failed user message and the card. Tool and attachment blocks may carry `index` and `brief`. The outer `DataWitty` envelope and existing numeric IDs are stable.
- `1007` completes the model's tool-call arguments. `1008` reports local execution progress or ACP updates. Sequence local chunks by call and chunk number. Display output without appending the raw stream to the next model prompt.
- `3003` starts compaction, `3007` reports progress or a pause and `3004` reports a committed snapshot. Reject stale work by session, job and sequence. A paused job keeps its completed count. An unchanged manual command must not report a remote reset.
- The context ring uses reported root occupancy when available. Native input already includes cached tokens. For 15,000 input with 12,000 cached and 1,000 output, display 16,000 used and a breakdown of 3,000 ordinary input, 12,000 cache and 1,000 output. Keep ACP sidecar accounting and Fusion attribution separate.

## 5. Minimal Extensions to `core` (Zero Desktop Leakage)

1. **`core/settings.go`**:
   - Keeps `core.Settings` strictly lean (`language`, `theme`, `fontFamily`, `monoFontFamily`, `fontSize`, `zoom`, `proxy`, `defaults`).
   - Adds generic atomic `LoadSettingsSection(path, key, dst)` and `SaveSettingsSection(path, key, value)` so `desktop/service/settings.go` stores all desktop-only appearance (`panelDensity ∈ [0.90, 1.00]`, `backgroundOpacity ∈ [0, 1.00]`, `backgroundBlur ∈ [0, 24]`, `rightWidth ∈ [340, 2400]`) and `DesktopPrefsDTO` cleanly inside `settings.json["desktop"]` without polluting `package core`.
2. **`core/data_local.go`**:
   - Adds centralized local-only cache resolvers strictly beneath the locked `<DataRoot>/cache/` singular directory: `CacheWallpaperDir()`, `CacheAvatarDir()`, `CacheSkillDir()`, `CacheProviderModelsFile()`, `CacheACPSessionsFile()`, `CacheAttachmentDir()` and `CacheAttachmentFile()`.
3. **`desktop/ui/locale/{en-US,zh-CN}.md` (Zero Desktop UI Copy in `core/`)**:
   - All Desktop UI & service catalogs live under `desktop/ui/locale/` (bundled directly into Vite via `?raw` and mounted into `core/locale.Router` via `desktop.NewLocaleRouter`), validated by `go test ./core/locale/... ./desktop/...`, `bridge.test.mjs`, and `scripts/audit_repo.go`.

---

## 6. Desktop milestones

| Milestone | Deliverable | Verification Gate |
| :--- | :--- | :--- |
| **M3.1 · `core` Schema + Pure-Go Services** | Extend `core/settings.go` & `desktop/ui/locale/*.md`; implement `desktop/desktop.go`, `assets.go`, modular `desktop/service/*`, `desktop/aaf/*`, and `desktop_test.go` (headless, zero Wails import) | `CGO_ENABLED=0 WITTYCODE_OFFLINE=1 go test -cover -count=1 ./...` 100% green, bilingual comment audit = 0, path-confinement & secret-redaction tests pass |
| **M3.2 · Wails v3 Windows `CGO_ENABLED=0` Shell** | Add `github.com/wailsapp/wails/v3` to `go.mod`; implement `desktop/launch_windows.go` (`//go:build windows && desktop`), `desktop/launch_stub.go` (headless stub), `desktop/devapi/` (`--desktop-api` loopback server), and `main.go` mode dispatch | `CGO_ENABLED=0 go build -tags desktop` produces standalone Windows `.exe` launching native frameless WebView2 window; headless CI build (`without -tags desktop`) stays green |
| **M3.3 · Frontend Bridge Cutover (`desktop/ui/bridge/`)** | Wire `desktop/ui/bridge/{client,events,streamReducer,windowHydrator,modelCatalog,personaCatalog}.ts` to live Wails v3 bindings (with graceful dev/mock fallback): real `Settings`, real project tree + PRO edit/save, real `DataWitty` streaming chat + lazy `A → B` model switching | End-to-end live native Windows smoke test: launch `.exe` → configure/verify provider → create session → stream real reply → switch model → edit & save file in PRO → verify real AAF `runtime.json` green service dot |
| **M3.4 · Phase 3.5 Stabilization, 6D Audit & P0 Integrity Closure** | `HotCache`, `session.json` truth separation, Layer 1 `core/tool` & `core/safety`, ACP sidecar sub-agent model/token telemetry, `TokenLedger` `Sub*` conservation, modularization & `React.lazy`, 5-item P0 integrity/security remediation (`docs/p35_integrity_fix.md`: 4-stage oversize degrade, FIFO steer + Stop draft return, `workspace/default/` default project & `FullAccessUnlockModal`, ACP real command approval, strict SSE EOF + incomplete badges), full docs sync | All 7 strict gates (`scripts/verify_gates.ps1`), `go vet -tags desktop ./desktop/...`, 38/38 frontend tests, 18/18 pure-Go packages, 6-OS cross-compile & trimmed Windows `.exe` green |
| **P4.1 · Prompt assembly and recovery** | Backend prompt resolver, persona and clearable rules, attachment extraction, oversize confirmation and identified retry | [Offline acceptance](p41_final_fix_report.md) |
| **P4.2 · Context management** | Effective window, one-time permission, progress and Stop, checkpoint restoration and native cache accounting | [Offline acceptance](p42_acceptance_report.md) |

---

## 7. Trust Boundary & Security Model (Phase 3.5 Locked)

WittyWorkGo treats the Go backend process as the sole **trusted computing base (TCB)** and enforces defense-in-depth between the main SPA WebView2, docked embedded third-party browser tabs, and the optional development loopback API:

1. **WebView Window Isolation (S0-1)**:
   - The main application window is named `"main"`; docked right-panel browser tabs are created as `"embed-<tabId>"` with `DevToolsEnabled: false`, autofill/password-save disabled, and all 7 WebView2 device/clipboard permissions explicitly set to `Deny`.
   - `wailsEventSink.Emit` unicasts backend events exclusively to `mainWin.DispatchWailsEvent(...)` — never global `app.Event.Emit(...)` — so untrusted pages in docked tabs can never eavesdrop on streaming tokens, prompts, or approvals.
   - `Assets.Middleware` checks `x-wails-window-name` and `x-wails-window-id` on every AssetServer request and returns `403 Forbidden` for any non-main window, blocking child tabs from reaching `/wails/runtime*`, `/wallpaper/*`, or `/avatar/*`.
2. **Main WebView XSS & CSP Hardening (S0-2)**:
   - All Markdown-to-HTML previews (`FilePreviewPane.tsx`, `ProEditor.tsx`) pass through a strict DOM whitelist sanitizer (`sanitizeHtml.ts`) that drops `<script>`, `<iframe>`, `<object>`, `<embed>`, `<svg>`, `<math>`, `on*` handlers, `style`, and unsafe schemes; `file:///` links are rewritten onto `data-local-href` (`href="#local-file"`) so WebView2 never navigates directly to local URIs, and clicks are intercepted via `handleSafeMarkdownClick` to route either to `onOpenLocalFile` (local preview) or `Window.OpenExternalURL` (`http(s)`).
   - `AssetHandler` serves HTML/SPA responses with `Content-Security-Policy` (`script-src 'self' 'wasm-unsafe-eval'`, `object-src 'none'`, `base-uri 'none'`, `form-action 'none'`), `X-Content-Type-Options: nosniff`, and `Referrer-Policy: no-referrer`.
3. **Development Loopback API Protection (`--desktop-api`, S0-3)**:
   - Disabled in production builds unless explicitly passed on the CLI; strictly bound to loopback (`127.0.0.1` / `localhost` / `::1`).
   - Enforces four checks on every request: loopback `Host` header (`403`, defeats DNS rebinding), non-loopback `Origin` rejection (`403`, defeats browser CSRF), `Content-Type: application/json` on `/api/call` (`415`), and a cryptographically random 32-byte per-launch Bearer token (`401`).
4. **Minimized Wails RPC Surface, Native Picker Allowlists & Local Open Isolation (H6)**:
   - Internal Go wiring hooks (`AllowPickedPath`, `SetHTTPClient`, `WindowBounds`, `SaveWindowBounds`, `SaveAAFPrefs`, `ProjectPath`, and `aaf.Bridge` lifecycle helpers `Configure`, `SetConfigSavedHook`, `EmitSessionState`, `StartHeartbeat`, `Close`) are unexported or package-level Go functions and never bound to WebView JS.
   - `Workspace.AddProject` / `AddProjectToWorkspace`, `Settings.ImportWallpaper`, and `Settings.ImportAvatar` strictly require prior explicit authorization from the native OS `PickFile` / `PickDirectory` dialog; `Workspace.ReadPickedFile` authorizes either dialog-picked files or verified raster images (extension + symlink confinement + magic-byte validation inside safe project/cache/temp/agent artifact roots, excluding `auth/` and credential dirs).
   - `Window.RevealPath` highlights files via `explorer.exe /select,<path>` without executing them; `Window.OpenLocalPath` delegates separately to the OS default handler only after rejecting executable/script/shortcut extensions and `isSensitivePreviewPath` credential files.
5. **Credential, Diagnostic Log & Secret Isolation**:
   - Provider API keys, OAuth tokens (ChatGPT under canonical `<DataLocal>/auth/gpt/`, Grok under `auth/grok.json`), custom MCP `env`/`headers`, and cross-project tool/command allow rules (`<DataLocal>/auth/permissions.json`) are encrypted at rest via `provider.SecretBox` (AES-256-GCM under local-only Never-Sync `<DataLocal>/auth/`, zeroed in memory on `App.Close()`). External MCP/CLI discoveries expose only server name, transport type, and executable basename and are never persisted into `settings.json`.
   - `desktop/logger.go` mirrors Go runtime diagnostics into sanitized 2 MiB rolling `<DataLocal>/log/{info,error}.YYYYMMDD.XXXX.log` shards with Bearer/API-key redaction so `-H=windowsgui` desktop builds preserve full black-box forensics without leaking secrets.

### Private paths in permission requests

Ask and Auto check both command tokens and explicit paths against the working directory. On Unix a backslash can be a literal filename character, so the guard checks both the native interpretation and the Windows-style separator interpretation. A match in either form triggers the private-zone warning for application-private paths and prevents saving the approval. A regular project file such as `.vscode/settings.json` remains eligible under the existing policy.

[Permission guard](../desktop/service/permission_store.go) · [Cross-platform regression](../desktop/service/service_test.go)
