# WittyWorkGo Phase 3 — Wails v3 Windows Native Shell & Interface Contract (`desktop/`)

> Status: **IMPLEMENTED & VERIFIED (Phase 3 — Wails v3.1.0 Windows `CGO_ENABLED=0` + Live Go Bridge)**  
> Date: 2026-12-16  
> Target Platform: **Windows x64 Native (`CGO_ENABLED=0`, Go `1.27.5`, Wails v3 + WebView2 COM)** — macOS/Linux desktop webviews deferred until Windows stabilizes.  
> Frozen Boundary: `package temp` stays **strictly frozen** (kept only as `--legacy` fallback until deleted cleanly at the end of Phase 7).

---

## 1. Architectural Principles & Dependency Boundaries

1. **Zero Wails Leakage into `core/`**:
   - `core`, `core/locale`, `core/provider/*`, `core/capsule`, and `core/session` NEVER import Wails or `desktop`.
   - Inside `package desktop`, **only** `desktop/launch_windows.go` (`//go:build windows && desktop`) imports `github.com/wailsapp/wails/v3/pkg/application`.
   - `desktop/desktop.go`, `desktop/assets.go`, `desktop/service/*` (`package service`), and `desktop/aaf/*` (`package aaf`) stay **100% pure Go stdlib + `core/*`**, obeying a strictly unidirectional DAG (`main -> desktop -> {desktop/service, desktop/aaf} -> core/*`).
   - `core/settings.go` stays lean (`language`, `proxy`, `defaults`, shared base `interface` + generic atomic `LoadSettingsSection`/`SaveSettingsSection`); all desktop-exclusive visual prefs, shortcuts, AAF config, and pre-defined Phase 7 Fusion contracts live in `desktop/service/settings.go` under `settings.json["desktop"]`.
2. **Strict Strong Typing Across IPC**:
   - Every Go Service method accepts and returns concrete typed structs with explicit `json:"..."` tags — **zero `map[string]any`** across the Wails IPC boundary.
   - All user-facing errors returned to WebView are formatted through `core/locale` (`SurfaceDesktop = 1`), while low-level Go errors remain structured English diagnostics in `log/`.
3. **Zero Secret Leakage**:
   - `ProviderService` encrypts API keys & OAuth tokens inside `core/provider` (`SecretBox`: AES-256-GCM + HKDF-SHA256). Plaintext secrets **never** cross back from Go to WebView; only masked hints (`••••1234`), key slot names, and connection states are returned.
4. **Native External AAF Companion Decoupling**:
   - Global **Iris** desktop companion runs as an external native AAF process discovered automatically via **`%LOCALAPPDATA%\AAF\runtime.json`** (or user-configured custom path in `Settings -> External Programs`), verified against the live schema `{ protocolVersion, addr, token, pid, activePack }`.
   - Right Panel **`Team`** tab remains strictly **Session-Scoped** (`SessionAgentFlow` + collapsed L2D portrait & 3D starlight orbit + Sub-Agent inspector).
5. **Single Source of Truth for Localization (`core/locale`)**:
   - `core/locale/desktop/{en-US,zh-CN}.md` is the canonical desktop catalog; `SettingsService.GetLocaleBundle(lang)` delivers the active key/value map to React, replacing hardcoded frontend catalog duplication.

---

## 2. Package Layout & Build-Tag Topology

```text
WittyWorkGo/
├── main.go                           # Mode dispatch: default Wails desktop (-tags desktop) | --legacy (frozen temp/) | --service | --desktop-api (dev loopback)
├── core/
│   ├── settings.go                   # [M3.1 DONE] Generic atomic LoadSettingsSection / SaveSettingsSection (zero desktop UI structs in core/)
│   ├── data_local.go                 # [M3.1 DONE] CacheWallpaperDir() (<DataRoot>/cache/wallpaper)
│   └── locale/desktop/{en-US,zh-CN}.md  # [M3.1 DONE] Complete SurfaceDesktop=1 key parity covering locked UI
└── desktop/                          # package desktop (minimal shell assembly + AssetHandler; bilingual comments on all declarations)
    ├── desktop.go                    # [DONE] .h-style header: Config, App, NewApp, AssetHandler, Close()
    ├── assets.go                     # [DONE] Safe /wallpaper/* & /avatar/* (single-segment + nosniff) + embedded ui/dist SPA fallback
    ├── desktop_test.go               # [DONE] Shell assembly, AAF restart persistence, and AssetHandler security tests
    ├── launch_windows.go             # [DONE] //go:build windows && desktop — Wails v3 application.New, frameless WebView2 window, //go:embed all:ui/dist
    ├── launch_stub.go                # [DONE] //go:build !(windows && desktop) — headless CI stub
    ├── aaf/                          # [DONE] package aaf — dedicated external AAF companion bridge (future pack/behavior/IPC expansion)
    │   ├── aaf.go                    # aaf.Bridge (Wails service): Probe, SetEnabled, SetConfig, EmitSessionState, 10s heartbeat
    │   ├── discovery.go              # %LOCALAPPDATA%\AAF\runtime.json reader, 127.0.0.1 SSRF guard, short-timeout HTTP transport
    │   └── aaf_test.go               # Loopback SSRF, Bearer redaction, probe, event emission & heartbeat tests
    ├── devapi/                       # [DONE] package devapi — opt-in loopback --desktop-api dev HTTP JSON-RPC + SSE bridge
    │   ├── devapi.go                 # Serve, NewHandler, SSEEventHub, strict url.Parse loopback CORS
    │   └── devapi_test.go            # CORS bypass regression, 22-RPC route matrix, SSE & Serve lifecycle tests
    ├── service/                      # [DONE] package service — 5 pure-Go core UI services (zero Wails import, zero service_ stutter)
    │   ├── service.go                # .h-style header: Deps, EventSink, WindowDelegate, CompanionNotifier, Bundle
    │   ├── window.go                 # service.Window: frameless Min/Max/Close, Win32 resize, docked WS_CHILD browser, native pickers, allowlisted RevealPath
    │   ├── settings.go               # service.Settings: desktop-only appearance (>=90% density), runtime prefs, core/locale bundle, wallpaper/avatar/skill cache, disk stats
    │   ├── provider.go               # service.Provider: 4-backend BFF aggregator (api/gpt/grok/acp), cold-start disk cache, SecretBox redaction
    │   ├── session.go                # service.Session: core/session facade, 24ms DataWitty delta coalescing, lazy A->B switch, ResolveInteraction wakeup
    │   ├── workspace.go              # service.Workspace: workspace.json, EvalSymlinks-confined file tree, PRO atomic write + pure-Go go/format, Git HEAD diff
    │   ├── proc_windows.go           # HideWindow: true for Git subprocesses on Windows
    │   ├── proc_other.go             # Non-Windows subprocess helper
    │   └── service_test.go           # Consolidated white-box tests covering all 5 services (CGO_ENABLED=0 WITTYCODE_OFFLINE=1)
    └── ui/                           # [DONE] Self-contained React 19 + TS + Vite frontend root (zero Node/Vite files at desktop/ root)
        ├── asset/{icon,image,sound}/ # Categorized static media served via Vite publicDir: "asset" (zero dead media or legacy shims)
        ├── bridge/                   # Dual transport adapter: Wails v3 runtime | Dev HTTP+SSE (--desktop-api) | Vite mock fallback
        ├── component/                # Locked ADE UI components & tokens.css
        ├── src/                      # React 19 application entry (App.tsx, main.tsx)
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

> **Dependency Note (`go.mod`)**: Adding Wails v3 (`github.com/wailsapp/wails/v3`) introduces the second approved third-party module alongside `modernc.org/sqlite` — strictly isolated behind `//go:build windows && desktop` in `desktop/launch_windows.go`, zero CGo required on Windows.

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
| `RevealPath(kind, projectId string)` | `"datalocal" \| "logs" \| "project"` + optional `projectId` | `void` | Powers clickable `DataLocal & Logs` links in `Settings -> About` (validates path allowlist) |
| `OpenExternalURL(url string)` | `url` (`https://` / `http://` only) | `void` | Opens OAuth authorize URLs & About contact/docs safely |
| `SyncEmbeddedBrowser(req)` | `EmbeddedBrowserSyncReq { visible, url, x, y, width, height, viewportWidth, viewportHeight }` | `void` | Docks frameless `WS_CHILD` WebView2 directly inside Right Panel Browser pane (no popup windows, bypasses `X-Frame-Options`) |
| `EmbeddedBrowserNav(action string)` | `"back" \| "forward" \| "reload"` | `void` | Dispatches navigation commands to docked in-pane WebView2 |
| `ProbeEmbedURL(ctx, url string)` | `url` (`http`/`https`) | `WebProbeDTO { url, embeddable, title?, reason?, statusCode? }` | Inspects `X-Frame-Options` & CSP `frame-ancestors` using shared reusable HTTP client |

### 3.2 `service.Settings` (`desktop/service/settings.go`)

Owns `<DataRoot>/settings.json["desktop"]` atomic IO, `core/locale` (`SurfaceDesktop = 1`), custom wallpaper/avatar caching, Skill Market local install, and real storage stats.

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `Bootstrap()` | — | `BootstrapDTO` | Single cold-start RPC returning `{ interface, prefs, locale, availableLanguages, dataLocalDir, version }` |
| `LocaleBundle(lang string)` | `lang` (`"en-US"`, `"zh-CN"`, ...) | `LocaleBundleDTO { language, baseLanguage, entries[] }` | Served directly from embedded `core/locale` (`SurfaceDesktop`) |
| `Interface()` / `UpdateInterface(patch)` / `ResetInterface()` | Partial `InterfacePatchDTO` | `DesktopInterfaceDTO` | Clamps `panelDensity ∈ [0.90, 1.00]`, `backgroundOpacity ∈ [0, 1.00]`, `backgroundBlur ∈ [0, 24]`, `rightWidth ∈ [340, 2400]` |
| `RuntimePrefs()` / `UpdateRuntimePrefs(next)` | `DesktopPrefsDTO` (startupBehavior, lastActiveSessionId, followUpMode, fusion pools/groups/identities, AAF, storage, shortcuts) | `DesktopPrefsDTO` | Persists cleanly in `settings.json["desktop"]`; triggers `onAAFConfig` strictly when AAF fields change |
| `ImportWallpaper(sourcePath)` / `ClearWallpaper()` | Local image (`png/jpg/webp/gif`, `<= 16 MiB`) | `WallpaperDTO { url: "/wallpaper/<file>", bytes }` | Copies into `DataLocal.CacheWallpaperDir()`, served zero-copy via `AssetHandler` |
| `ImportAvatar(sourcePath)` | Local image/GIF (`<= 16 MiB`) | `WallpaperDTO { url: "/avatar/<file>", bytes }` | Copies into `DataLocal.CacheAvatarDir()`, updates `defaultAgentAvatar` |
| `CheckForUpdates()` | — | `UpdateStatusDTO` | Reserved online updater snapshot (`currentVersion`, `latestVersion`, `releaseUrl`) |
| `StorageStats()` | — | `StorageStatsDTO { maxGiB, historyMiB, dumpMiB, cacheMiB, indexMiB, totalMiB }` | Exact non-overlapping disk usage across `session`, `cache`, `log`, `memory` |
| `DiscoverLocalExtensions()` | — | `[]LocalExtensionDTO` | Read-only scan of `DataLocal.CacheSkillDir()` + local AI client skill/MCP metadata (never reads env/secrets) |
| `InstallMarketSkill(req)` / `UninstallMarketSkill(slug)` | `InstallSkillReq` / `slug` | `LocalExtensionDTO` / `void` | Confined under `DataLocal.CacheSkillDir()` (`<DataRoot>/cache/skill/<slug>/SKILL.md`) |

### 3.3 `service.Provider` (`desktop/service/provider.go`)

Thin, stateless facade over Phase 1 `core/provider` (`Switcher`, `api`, `gpt`, `grok`, `acp`, `Discovery`) with cold-start disk model caching (`DataLocal.CacheProviderModelsFile()`). **Zero secrets returned.**

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `ListProviders()` | — | `[]ProviderSummaryDTO` | Strictly non-blocking (`<1ms`); serves local BYOK + `cache/provider_models.json`, then refreshes OAuth/ACP asynchronously |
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

Thin facade over Phase 2 `core/session.Manager` & `core/capsule`.

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `ListCatalog(filter ListCatalogReq)` | `{ workspaceId?, projectId?, includeArchived?, limit? }` | `[]SessionCatalogDTO` | `<1ms` read from `session/index.db`, merged with live `runState` and `selectedModels` overlay |
| `Create(req CreateSessionReq)` | `{ title?, workspaceId?, projectId?, modelId, effort?, contextWindow? }` | `SessionDetailDTO` | Allocates `core.SessionID`, opens Capsule, returns initial hydrated session |
| `Open(sid string)` | `sid` | `SessionDetailDTO` | Calls `Manager.Open` + `Session.LoadWindow()` (latest 3 turns) + cumulative `TokenLedger` |
| `LoadPageBefore(req LoadPageReq)` | `{ sid, beforeTurnSeq, pageSize }` | `capsule.WindowPage` | Lazy 3-turn upward scroll pagination via `session_self.db` byte offsets |
| `Rename(sid, title)` / `SetPinned(sid, pinned)` / `SetArchived(sid, archived)` / `Delete(sid)` | `sid` + value | `void` | Persists across `session_self.db` & `session/index.db` (tombstone delete) |
| `SelectModel(req SelectModelReq)` | `{ sid, modelId, origin?, effort?, contextWindow? }` | `void` | Registers **lazy** `A → B` switch target + UI authority overlay (zero compaction until Send) |
| `Send(req SendTurnReq)` | `{ sid, text, instructions?, workingDir?, modelId?, effort? }` | `SendAckDTO { sid, accepted: true }` | Atomically reserves single slot, streams timer-backed 24ms coalesced `DataWitty` frames, mirrors to `CompanionNotifier` |
| `Cancel(sid string)` | `sid` | `void` | Calls `Session.Cancel()` immediately |
| `ResolveInteraction(req ResolveInteractionReq)` | `{ sid, callId, action, optionId?, answers? }` | `void` | Wakes blocked ACP `provider.InteractFunc` channel |

### 3.5 `service.Workspace` (`desktop/service/workspace.go`)

Confined workspace, project, and lightweight PRO editor IO (`workspace.json` + `project/<pid>/meta.json`).

| Method | Request DTO | Response DTO | Notes |
| :--- | :--- | :--- | :--- |
| `ListWorkspaces()` / `CreateWorkspace(name)` / `DeleteWorkspace(wid)` | `name` / `wid` | `[]WorkspaceDTO` / `WorkspaceDTO` / `void` | Manages logical workspaces in `workspace.json` (protects last workspace; never deletes disk files) |
| `ListProjects()` / `AddProject(localPath)` / `AddProjectToWorkspace(req)` | `localPath` / `{ workspaceId, localPath, createIfMissing }` | `[]ProjectDTO` / `ProjectDTO` | Mounts or creates directory, writes `project/<pid>/meta.json`, detects Git branch (`HideWindow: true`) |
| `RemoveProject(pid)` / `RemoveProjectFromWorkspace(wid, pid)` | `wid`, `pid` | `void` | Unmounts metadata pointer only (never deletes user disk files) |
| `ListFiles(pid, maxDepth)` | `pid`, `maxDepth` | `[]FileTreeNodeDTO` | Skips `.git`, `node_modules`, `dist`; confined strictly inside project root |
| `ReadFile(pid, relPath)` | `pid`, `relPath` | `FileContentDTO` | `EvalSymlinks` prefix guard; `originalContent` from `git show HEAD:<relPath>` when tracked |
| `WriteFile(req WriteFileReq)` | `{ projectId, relPath, content, formatGo }` | `FileSaveDTO` | Unique `os.CreateTemp` atomic write inside mounted `pid`; optional pure-Go `go/format.Source` |
| `FormatContent(req FormatContentReq)` | `{ path, content }` | `FormatContentDTO` | In-memory formatter (`gofmt`, `json.Indent`, whitespace normalization) without extra trailing blank line |
| `CreateEntry(req CreateEntryReq)` | `{ projectId, relPath, kind: "file" \| "folder" }` | `FileTreeNodeDTO` | Safely creates new file or folder inside project root |

### 3.6 `aaf.Bridge` (`desktop/aaf/aaf.go`)

Native bridge to the external **Agent Avatar Framework (AAF)** desktop companion — directly verified against Ryuji's live AAF installation (`%LOCALAPPDATA%\AAF\runtime.json`).

```json
// Live verified %LOCALAPPDATA%\AAF\runtime.json (protocolVersion 1.0)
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

Instead of inventing a second event protocol, Phase 3 directly forwards Phase 2's locked single-stream **`core.DataWitty`** envelopes from `core/session` to the React UI:

| Channel Name | Payload Type | Direction | Consumer |
| :--- | :--- | :--- | :--- |
| `witty:data` | `core.DataWitty` (`{ seq, ts, kind, domain, sid, payload }`) | Go → Frontend | `desktop/bridge/events.ts` routes by `sid` & `kind`: `KindModelTextDelta` (stream Markdown), `KindModelReasonDelta` (dynamic Thought capsule), `KindModelUsage` (live Token pie + TPS + Context ring), `KindSessionState` (Tab blink + Left sidebar rim + Iris silhouette tint), `KindSessionSwitched` (toast & model badge), `KindSessionTurnDone` (commit turn), `KindSystemError` (Error card) |
| `witty:interact` | `InteractionEventDTO { sid, callId, kind, title, detail, options[] }` | Go → Frontend | Renders interactive `Asking` / `Approval` card in `ChatStream`; user reply calls `SessionService.ResolveInteraction` |
| `witty:aaf` | `AafStatusDTO` | Go → Frontend | Live background heartbeat (`10s` interval + on-demand `Re-probe AAF`) updating the `5.5px` top-left service dot (`green / gray / red`) |
| `witty:auth` | `AuthProgressDTO { backend, state, email?, errorText? }` | Go → Frontend | Updates OAuth sign-in state in `Settings -> Accounts & Models` when browser PKCE / Device Code completes |

---

## 5. Minimal Extensions to `core` (Zero Desktop Leakage)

1. **`core/settings.go`**:
   - Keeps `core.Settings` strictly lean (`language`, `theme`, `fontFamily`, `monoFontFamily`, `fontSize`, `zoom`, `proxy`, `defaults`).
   - Adds generic atomic `LoadSettingsSection(path, key, dst)` and `SaveSettingsSection(path, key, value)` so `desktop/service/settings.go` stores all desktop-only appearance (`panelDensity ∈ [0.90, 1.00]`, `backgroundOpacity ∈ [0, 1.00]`, `backgroundBlur ∈ [0, 24]`, `rightWidth ∈ [340, 2400]`) and `DesktopPrefsDTO` cleanly inside `settings.json["desktop"]` without polluting `package core`.
2. **`core/data_local.go`**:
   - Adds centralized local-only cache resolvers strictly beneath the locked `<DataRoot>/cache/` singular directory: `CacheWallpaperDir()`, `CacheAvatarDir()`, `CacheSkillDir()`, and `CacheProviderModelsFile()`.
3. **`core/locale/desktop/{en-US,zh-CN}.md`**:
   - Synchronizes 100% of desktop UI keys from `desktop/bridge/locale.ts` (including AAF, Settings, Telemetry, and Phase 3 security error keys) validated by `go test ./core/locale/...`.

---

## 6. Phase 3 Incremental Implementation Milestones

| Milestone | Deliverable | Verification Gate |
| :--- | :--- | :--- |
| **M3.1 · `core` Schema + 6 Pure-Go Services** | Extend `core/settings.go` & `core/locale/desktop/*.md`; implement `desktop/desktop.go`, `assets.go`, all 6 `service_*.go`, and `desktop_test.go` (headless, zero Wails import yet) | `CGO_ENABLED=0 WITTYCODE_OFFLINE=1 go test -cover -count=1 ./...` 100% green, bilingual comment audit = 0, path-confinement & secret-redaction tests pass |
| **M3.2 · Wails v3 Windows `CGO_ENABLED=0` Shell** | Add `github.com/wailsapp/wails/v3` to `go.mod`; implement `desktop/launch_windows.go` (`//go:build windows && desktop`), `desktop/launch_stub.go` (`--desktop-api` loopback server), and `main.go` mode dispatch | `CGO_ENABLED=0 go build -tags desktop` produces standalone Windows `.exe` launching native frameless WebView2 window; headless CI build (`without -tags desktop`) stays green |
| **M3.3 · Frontend Bridge Cutover (`desktop/bridge/`)** | Wire `desktop/bridge/client.ts` & `events.ts` to live Wails v3 bindings (with graceful dev fallback): real `Settings -> Appearance / Accounts & Models / External Programs (AAF & ACP)`, real project tree + PRO edit/save, real `DataWitty` streaming chat + lazy `A → B` model switching | End-to-end live native Windows smoke test: launch `.exe` → configure/verify provider → create session → stream real reply → switch model → edit & save file in PRO → verify real AAF `runtime.json` green service dot |
| **M3.4 · Stabilization & Handoff** | Update `docs/HANDOFF.md` with Phase 3 completion notes, verify `temp/` remains completely untouched, full `gofmt` + `go vet` + `go test` + `npm run build` | All automated checks & live Windows native verification green |

---

## 7. Trust Boundary & Security Model (Phase 3.5 Locked)

WittyWorkGo treats the Go backend process as the sole **trusted computing base (TCB)** and enforces defense-in-depth between the main SPA WebView2, docked embedded third-party browser tabs, and the optional development loopback API:

1. **WebView Window Isolation (S0-1)**:
   - The main application window is named `"main"`; docked right-panel browser tabs are created as `"embed-<tabId>"` with `DevToolsEnabled: false`, autofill/password-save disabled, and all 7 WebView2 device/clipboard permissions explicitly set to `Deny`.
   - `wailsEventSink.Emit` unicasts backend events exclusively to `mainWin.DispatchWailsEvent(...)` — never global `app.Event.Emit(...)` — so untrusted pages in docked tabs can never eavesdrop on streaming tokens, prompts, or approvals.
   - `Assets.Middleware` checks `x-wails-window-name` and `x-wails-window-id` on every AssetServer request and returns `403 Forbidden` for any non-main window, blocking child tabs from reaching `/wails/runtime*`, `/wallpaper/*`, or `/avatar/*`.
2. **Main WebView XSS & CSP Hardening (S0-2)**:
   - All Markdown-to-HTML previews (`FilePreviewPane.tsx`, `ProEditor.tsx`) pass through a strict DOM whitelist sanitizer (`sanitizeHtml.ts`) that drops `<script>`, `<iframe>`, `<object>`, `<embed>`, `<svg>`, `<math>`, `on*` handlers, `style`, and non-`http(s)/mailto/#` links. Anchor clicks are intercepted and delegated to `Window.OpenExternalURL`.
   - `AssetHandler` serves HTML/SPA responses with `Content-Security-Policy` (`script-src 'self' 'wasm-unsafe-eval'`, `object-src 'none'`, `base-uri 'none'`, `form-action 'none'`), `X-Content-Type-Options: nosniff`, and `Referrer-Policy: no-referrer`.
3. **Development Loopback API Protection (`--desktop-api`, S0-3)**:
   - Disabled in production builds unless explicitly passed on the CLI; strictly bound to loopback (`127.0.0.1` / `localhost` / `::1`).
   - Enforces four checks on every request: loopback `Host` header (`403`, defeats DNS rebinding), non-loopback `Origin` rejection (`403`, defeats browser CSRF), `Content-Type: application/json` on `/api/call` (`415`), and a cryptographically random 32-byte per-launch Bearer token (`401`).
4. **Minimized Wails RPC Surface & Native Picker Allowlists (H6)**:
   - Internal Go wiring hooks (`AllowPickedPath`, `SetHTTPClient`, `WindowBounds`, `SaveWindowBounds`, `SaveAAFPrefs`, `ProjectPath`, and `aaf.Bridge` lifecycle helpers `Configure`, `SetConfigSavedHook`, `EmitSessionState`, `StartHeartbeat`, `Close`) are unexported or package-level Go functions and never bound to WebView JS.
   - `Workspace.ReadPickedFile`, `Workspace.AddProject` / `AddProjectToWorkspace`, `Settings.ImportWallpaper`, and `Settings.ImportAvatar` strictly require prior explicit authorization from the native OS `PickFile` / `PickDirectory` dialog.
5. **Credential & Secret Isolation**:
   - Provider API keys, OAuth tokens, and custom MCP `env`/`headers` are encrypted at rest via `provider.SecretBox` (AES-256-GCM under `<DataLocal>/auth/`). External MCP/CLI discoveries expose only server name, transport type, and executable basename and are never persisted into `settings.json`.

