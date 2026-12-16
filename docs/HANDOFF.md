# WittyWorkGo — Cross-Machine Handoff & Status

Last Updated: 2026-12-17  
Active Branch: `dev` (`git@github.com:WittyRyuji/WittyWorkGo.git`)  
Go Version: `1.27.5` (`CGO_ENABLED=0`, pure-Go deps: `modernc.org/sqlite`, `github.com/wailsapp/wails/v3 v3.1.0`)

---

## 1. Completed Milestones

### Phase 1 — `core/provider` + `core/locale` + Frozen Strangler-Fig Bridge (`temp/`)

All 9 Phase 1 Go packages (`main`, `core/locale`, `core/provider`, `wire`, `api`, `gpt`, `grok`, `acp`, `temp`) are implemented, tested, bilingual-comment audited, and verified end-to-end with the real Electron UI + legacy Python sidecar.

### Phase 3 — Native Wails v3 Windows Desktop Shell & Live Go Backend Bridge (`docs/desktop_design.md`)
- **`desktop/aaf`** (`aaf.go`, `discovery.go`, `aaf_test.go`):
  - Dedicated external **AAF (Agent Avatar Framework)** companion package reading `%LOCALAPPDATA%\AAF\runtime.json` (`protocolVersion`, `addr`, `token`, `pid`, `activePack`), strictly rejecting non-loopback SSRF addresses, redacting Bearer tokens from UI `Status`, emitting session states (`idle`/`working`/`asking`/`error`/`done`), and running lightweight 10s heartbeats.
- **`desktop/service`** (`service.go`, `window.go`, `settings.go`, `provider.go`, `session.go`, `workspace.go`, `proc_windows.go`, `proc_other.go`, `service_test.go`):
  - 5 pure-Go strongly-typed desktop services (zero Wails imports, zero `map[string]any` across IPC):
    - `Window`: frameless controls, Win32 `WM_NCLBUTTONDOWN` edge resize, Windows PE icon embedding (`scripts/gen_winres.go`) + native `ITaskbarList3` red numeric taskbar badge for sessions awaiting attention, multi-monitor-safe window position/size/maximized persistence (`windowGeometryTracker`), docked `WS_CHILD` in-pane WebView2 browser (`SyncEmbeddedBrowser`/`EmbeddedBrowserNav`), native file/dir pickers, allowlisted `RevealPath`, `http/https`-only `OpenExternalURL`, and reusable-client `ProbeEmbedURL`.
    - `Settings`: 1-RPC cold-start `Bootstrap`, `core/locale` (`SurfaceDesktop=1`) hot catalog delivery (100% key parity), desktop-only prefs stored under `settings.json["desktop"]` (keeping `core/settings.go` lean via `LoadSettingsSection`/`SaveSettingsSection`), `>= 90%` panel density floor, persisted `leftWidth`/`rightWidth`/`rightOpen` layout state & `WindowBoundsDTO`, Coding settings (`CodingPrefsDTO`: Pro editor autocomplete, 9 community highlight styles, custom multi-extension languages), independent wallpaper/avatar caching (`CacheWallpaperDir`/`CacheAvatarDir`), Skill Market confined under `CacheSkillDir()`, diff-gated AAF sync + `SaveAAFPrefs`, and exact non-overlapping `StorageStats`.
    - `Provider`: BFF over `api`/`gpt`/`grok`/`acp` with `SecretBox` redaction (preserving existing sealed keys on BYOK edit & edit-mode `DiscoverModels`), non-blocking `<1ms` cold-start cache (`CacheProviderModelsFile()` + ACP memory warmup) + live background reachability probing (`RefreshProviders` / offline red-`!` & send-block guards + Fusion auto-fallback), BYOK click-to-add model discovery & per-model genuine multi-select `reasoningEfforts`, `OAuth -> ACP -> BYOK` ordering, OAuth PKCE/Device sign-in, and `auth/acp.json` CLI config persistence.
    - `Session`: facade over `core/session` with 3-turn instant hydration, lazy `A -> B` model switch + UI selection overlay, atomic TOCTOU-safe single-slot `Send`, timer-backed **24ms `deltaCoalescer`** for `DataWitty` streaming, `ResolveInteraction` wakeup, and `CompanionNotifier` mirroring into `desktop/aaf`.
    - `Workspace`: logical workspaces + mounted projects (`workspace.json` + `project/<pid>/meta.json`), symlink-confined file IO, Git HEAD diff baseline (`HideWindow: true` via `proc_windows.go`), `os.CreateTemp` atomic PRO saves, and pure-Go `FormatContent` (`gofmt`, JSON, whitespace).
- **`desktop/` Shell & Entry (`desktop.go`, `assets.go`, `launch_windows.go`, `launch_stub.go`, `desktop_test.go`, `main.go`)**:
  - `desktop/launch_windows.go` (`//go:build windows && desktop`) is the ONLY file importing Wails v3.1.0 & `//go:embed all:ui/dist` (keeping headless Linux/macOS/Windows CI green without `desktop/ui/dist`).
  - `desktop/assets.go` serves `/wallpaper/*` and `/avatar/*` with `X-Content-Type-Options: nosniff` and strict single-segment path validation.
- **`desktop/devapi/` (`devapi.go`, `devapi_test.go`)**:
  - Isolated opt-in loopback-only `--desktop-api` JSON-RPC (`POST /api/call`) + SSE (`GET /api/events`) server with strict `url.Parse` loopback CORS for Vite HMR live Go debugging.
- **`desktop/ui/` Self-Contained Frontend & Asset Tree (`asset/{icon,image,sound}/`, `bridge/`, `component/`, `src/`)**:
  - All React/Vite/TS sources, configs, `node_modules/`, and categorized media (`asset/icon/`, `asset/image/`, `asset/sound/`) live cleanly inside `desktop/ui/` (dead `iris_alpha.png` & `iris_avatar.jpg` removed; zero legacy `assets/sound/` or root-path compat shims).
  - Zero-dependency dual-transport bridge auto-detecting native Wails v3.1.0 (`/wails/runtime.js`), `--desktop-api` loopback HTTP/SSE, or standalone browser Mock fallback.
- **Automated Strict Gates & Auto-Clean Build (`scripts/verify_gates.ps1`, `scripts/build_desktop.ps1`, `scripts/audit_repo.go`)**:
  - `scripts/verify_gates.ps1` enforces 7 strict checks: `gofmt`, `go vet`, AST bilingual comments + Layer DAG + Wails isolation + zero legacy shims/paths + asset taxonomy + no stale `ui/dist` + 100% locale parity, frozen `temp/`, frontend `tsc`, full 16-package `go test`, and 6-OS cross-compile.
  - `scripts/build_desktop.ps1` runs gates, builds temporary `desktop/ui/dist/`, runs `go vet -tags desktop`, compiles the Windows exe, and unconditionally deletes `desktop/ui/dist/` in `finally`.

### Phase 2 — Kernel (`core`), Context Engine (`core/capsule`), and Session Runtime (`core/session`) (`docs/session_design.md`)
- **`core`** (`core.go`, `id_codec.go`, `data_witty.go`, `data_local.go`, `settings.go`, `core_test.go`):
  - Pure stdlib Layer 0 kernel: `WittyDomain` (`0..8`, `64=Plan`), `WittyKind` (1,000 slots/domain), `DataWitty` + atomic `DataSequence`, strongly typed Base36/Base62 IDs (`SessionID`, `ProjectID`, `WorkspaceID`, `MemoryID`, `UserID`) + `YYMMDD`/`YYYYMMDD` validators, sole `DataLocal` path resolver (44-char worst-case relative path), and atomic `Settings` (`InterfaceSettings` default `en-US`) / `WorkspaceDocument` / `ProjectMeta` IO.
- **`core/capsule`** (`capsule.go`, `shard.go`, `index.go`, `window.go`, `history.go`, `capsule_test.go`):
  - 0-based `context.XXXX.jsonl` shards (**8 MiB target / 90% roll / 15.9 MiB hard cap / 16 MiB read gate**), **4 MiB** UTF-8-safe tool output cap, receipt-preserving `PruneToolOutputs`, PGV-compatible `session_self.db` (`session_header`, `records` with `shard_no`/`byte_offset`/`byte_len`/`content_hash`, FTS5 `trigram` + short-query fallback, `RebuildIndex`), `current_context.jsonl` + 3-turn `current_window.jsonl` + lazy pagination, and unified `history.go` (`MaskOldToolResults`, injectable `Summarizer` `Compact`, and budget-gated `SearchHistory`).
- **`core/session`** (`session.go`, `index.go`, `stream.go`, `switch.go`, `sync.go`, `session_test.go`):
  - `Manager` + single-slot `Session` runtime state machine, cross-model cumulative `TokenLedger`, PGV-compatible global sidebar `session/index.db` + `RebuildCatalog`, single-stream `DataWitty` SSE (`StreamBridge` + `EncodeSSE` in `stream.go`), lazy same-session `A → B` switching (sanitized direct send or Model-B normal-quality compaction; never forces `EffortOff`, never calls dead A), and optional 5-hook `SyncDriver` (`OnHistoryMiss` / `NopSyncDriver` locally; Phase 8 `core/cloud` ready).

### `core/locale` Multi-Surface Localization Router (`core/locale/`)
- Standalone Layer 0 stdlib-only package (`locale.go`, `router.go`, `locale_test.go`, `cli/*.md`, `desktop/*.md`).
- Routes lookups by `Surface` index enum (`SurfaceCLI = 0`, `SurfaceDesktop = 1`, extensible for future frontends) via O(1) embedded `//go:embed` Markdown catalogs (`key: "JSON string"`, `{name}` named placeholders).
- Canonical schema & startup default language: **`en-US`** (`BaseLanguage`), with exact → primary language family → `en-US` fallback and strict CI parity validation across every shipped language file.
- Structured `*locale.Error` preserves stable `en-US` diagnostic text in `Error()` for logs while `Router.FormatError(err)` renders user-facing output in the active language.

### `core/provider` Architecture (`docs/provider_design.md`)
- **`core/provider`** (`provider.go`, `decode.go`, `discovery.go`, `error.go`, `http.go`, `jsonrpc.go`, `message.go`, `secret.go`, `model_specs.json`):
  - Unified `ModelData` stream protocol (`StreamEmitter`), `Switcher` (`StreamBackend` + `AgentBackend`), normalized `provider.Error`.
  - `SecretBox`: AES-256-GCM + HKDF-SHA256 + machine/user-derived key + AAD purpose binding.
  - `Discovery` + Online Public Spec Sync: `LoadSpecCache` & `SyncRemoteSpecs` fetch unauthenticated `https://openrouter.ai/api/v1/models` (24h TTL, atomic write to `<profile>/model-specs-cache.json`), skipping `:batch`/`:free` and `openrouter/*` meta-routers.
  - `LookupBuiltinSpec`: checks online cache first, then embedded `model_specs.json`; handles vendor prefixes, date suffixes, `-latest`, `-fast`/`-ultrafast`, dot/hyphen aliases (`4-6` <-> `4.6`), and conservative consensus prefix fallback (`qwen3.8-max` -> `qwen3.8-max-0902`, `mistral-large-4` -> `mistral-large-4-0`).
  - Distinct `EffortMax` vs `EffortXHigh`, `ClampEffort`, `ParseRawEfforts` (object + string array tolerant).
- **`core/provider/wire`** (`wire.go`, `sse.go`, `responses.go`, `chat.go`, `anthropic.go`, `bedrock.go`, `gemini.go`):
  - Pure stdlib SSE / AWS EventStream decoders for OpenAI Responses, OpenAI Chat Completions, Anthropic Messages, AWS Bedrock Converse (SigV4), and native Gemini Developer / Vertex Express API.
  - `gemini.go`: Gemini 3/4/Gemma 4 `thinkingLevel` vs Gemini 2.5 `thinkingBudget`; recursive `sanitizeGeminiSchema` (strips `additionalProperties`/unsupported JSON Schema keys, converts numeric/boolean `enum` like Fusion's `[-1, 0, 1]` to typed bounds + notes, collapses nullable unions, adds default array `items`); omits outgoing `id` on `functionCall`/`functionResponse`; backfills `FunctionResponse.Name`; uses `"skip_thought_signature_validator"` fallback for unsigned cross-model tool calls.
- **`core/provider/api`** (`api.go`, `store.go`):
  - BYOK `models.json` + `providers.json` store with `SecretBox` key slots, multi-key selection, pure `TestConnection` (lightweight `GET /models` only), pure `Discover` (`ContextSource: "server"` vs `"catalog"`), and `ResolveModelEfforts`.
- **`core/provider/gpt`** (`gpt.go`, `account.go`, `oauth.go`):
  - ChatGPT Plan OAuth PKCE multi-account sign-in, token refresh, and Codex Responses streaming.
- **`core/provider/grok`** (`grok.go`, `device.go`):
  - xAI Grok Build device-code OAuth sign-in, resilient polling, object-shaped `/v1/models` decoding.
- **`core/provider/acp`** (`acp.go`, `protocol.go`, `locate_windows.go`, `locate_unix.go`):
  - Stateless standard ACP JSON-RPC 2.0 host with presets: `PresetAntigravity()` (`agy acp`), `PresetDevin()` (`devin acp`), `PresetFactory()` (`droid exec --output-format acp`).
  - Windows pure-Go Win32 Job Object (`KILL_ON_JOB_CLOSE`), Registry `Path` discovery, `Factory\app-*\resources\bin\droid.exe`, `agy.exe`/`agy.cmd` (`.cmd`/`.bat` launched via `cmd.exe /d /c`), `ProfileStatus`, `SetProfilePath`, `ProbeModels` (`session/new` `availableModels` + `session/set_model`).

### `temp/` Strangler-Fig Bridge (Frozen After Phase 1; Delete at End of Phase 7)
- `temp/python.go` & `temp/python_entry.go`:
  - Hosts unmodified legacy Electron + Python sidecar; writes sidecar bootstrap to a temporary `.py` file (avoiding Windows' 32KB `CreateProcess` command-line limit).
  - Syncs ChatGPT Plan, Grok, BYOK API, and Antigravity ACP catalogs to Python's `ModelMenu` via non-blocking `?scope=local` (<1ms) + `?scope=gpt` (10s bounded) and monotonic `catalogVersion` watcher.
  - Enriches Factory Droid model `contextWindow` via `POST /v1/provider/enrich-windows` (live verified 79/80 concrete models populated; only dynamic `factory:auto` stays `0`).
  - Runtime-patches a temporary copy of `desktop/ui_dist/index.html` (`preparePatchedPageFile`) with:
    1. **Interface Settings panel** (`.witty-interface-panel` under Appearance: live `core/locale` language switcher, theme, UI/code fonts, font size, zoom scale, persisted to `settings.json` `"interface"`).
    2. **Antigravity CLI (ACP) card** (`.antigravity-card` beside Factory/Devin with status dot, recheck, enable toggle, custom path input, live `wittycode:locale-changed` re-render) tunneled through Electron's allowlisted `providers.envStatus` command.
    3. **ProviderEditor reasoning effort filter** (`__meta__:model:efforts`) hiding unsupported reasoning levels per model row in the API editor dropdown.
- `temp/provider_bridge.go`:
  - Native Go RPC handlers (`chatgpt.*`, `grok.*`, `providers.*`, `antigravity.*`, `interface.*`, `provider.status`), all user-facing errors and notices routed through `core/locale` (`SurfaceDesktop`), `callID -> thoughtSignature` ring cache for legacy Python multi-turn Gemini replay, and loopback streaming (`POST /v1/provider/stream`) dispatching `acp:*` / `api:antigravity:*` to `Switcher.RunAgent`.
- **Freeze Rule**: Starting Phase 2, **`temp/` is frozen** (no new UI patches or legacy bridge hacks); it remains strictly as a legacy fallback/parity reference while Phases 3–7 build every native UI directly in Wails v3 `desktop/`, and is deleted cleanly at the end of Phase 7.

---

## 2. Known Local Environment Notes

- Legacy checkout path: `--legacy-root` or `WITTYCODE_LEGACY_ROOT` (auto-discovers sibling `../WittyCode`).
- System proxy on Windows is read automatically via `temp.SystemProxyFunc()` (env vars first, then Windows Internet Settings registry; loopback always bypassed).
- Build & verify locally on Windows:
  ```powershell
  # 1. Run all 7 strict repository gates
  powershell -ExecutionPolicy Bypass -File scripts/verify_gates.ps1

  # 2. Build native Wails v3 Windows desktop executable (CGO_ENABLED=0, auto-cleans desktop/ui/dist/)
  powershell -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -Out "$env:TEMP\wittyworkgo-p3.exe"
  & "$env:TEMP\wittyworkgo-p3.exe"

  # 3. Optional dev mode with Vite HMR + live Go backend
  go run . --desktop-api 127.0.0.1:18473
  # in a second terminal: Set-Location desktop\ui; npm run dev
  # then open http://127.0.0.1:5173/?api=http://127.0.0.1:18473
  ```

---

## 3. Master 8-Phase Deployment Roadmap (Start at Phase 4)

Follow Phase 1 discipline for every phase: **architecture mindmap + package/file spec approved first -> implement with bilingual comments & consolidated `<pkg>_test.go` -> verify natively (pure Go tests in Phase 2; native Wails v3 UI from Phase 3 onward) -> push green CI**.

| Phase | Domain | Core Scope | Status |
| :--- | :--- | :--- | :--- |
| **Phase 1** | `core/provider` + `core/locale` | Unified `ModelData`, `Switcher`, `SecretBox`, `wire` (5 codecs), `api`, `gpt`, `grok`, stateless `acp`, multi-surface `core/locale` (`en-US` default) + frozen `temp/` bridge | **DONE** |
| **Phase 2** | **Kernel, Session & Capsule** (`core` + `core/capsule` + `core/session`) | `core` (`core.go`, `data_local.go`, `data_witty.go`, `id_codec.go`, `settings.go`); `core/capsule` (PGV-compatible `session_self.db` pointers+FTS5, 0-based 8MB/90% shards w/ inline `>4K` tool outputs & 4MB cap, `current_window.jsonl`, Mask/Compact, Recall); `core/session` (lifecycle, single-stream `DataWitty` SSE, PGV-compatible `session/index.db`, 3-turn instant window + lazy pagination, lazy `A→B` switch, `SyncDriver` hook) | **DONE** |
| **Phase 3** | **Desktop UI Base (`desktop/` Wails v3)** | Native Windows `CGO_ENABLED=0` Wails v3.1.0 shell (`desktop/`, `desktop/service`, `desktop/aaf`, `desktop/bridge`), frameless WebView2 UI, `core/locale` (`en-US` default), complete 12-page Settings, Providers/ACP/AAF companion integration, PRO CodeMirror 6 + `gofmt`, and `DataWitty` streaming chat | **DONE** |
| **Phase 4** | **Harness & Basic Tool** (`core/harness` + `core/tool` base) | Single-model Agent Engine (Router, Basic Tool Use on `Full` mode + `PermissionRouter` struct `AlwaysAsk/Automatic/Full` + 4MB tool output cap, Loop Control, Asking, Fallback, Plan/Goal, Self-Pushing) + native tool/approval UI in `desktop/` | **NEXT** |
| **Phase 5** | **Sandbox & Tool** (`core/sandbox` + `core/tool`: `browser/`, `screen/`) | Standalone OS Sandbox Control & System Memory Safe (`core/sandbox`), Computer Use, Off-Screen Testing, Off-Screen Web-Browsers, Permission Control (wired into Phase 4 `PermissionRouter`) + native preview/approval UI in `desktop/` | Planned |
| **Phase 6** | **Local Memory Sharing** (`core/memory`) | Cross-provider 100% self-contained local shared memory (`memory/index.db` L0 + FTS5, `journal.jsonl`, `YYMMDD/mem.xxxx.md` L1 + `YYMMDD/asset/`) across all native / BYOK / ACP providers + native memory UI in `desktop/` | Planned |
| **Phase 7** | **Fusion & Local Fusion Drive** (`core/fusion`) | Multi-model seat orchestration (on top of `core/harness`), cross-model handoff, and local Fusion Drive + native Fusion UI in `desktop/`. **100% pure-local parity complete — cleanly DELETE `package temp`** | Planned |
| **Phase 8** | **Remote Sync, Cloud Services & UX-Reborn Release** (`core/cloud` + `desktop/` polish) | Layer 1 cloud client wired into `core/session` `SyncDriver` (for ANY session): User Login, Remote PGV (context/memory), Tier 0–2 lazy sync with priority recall, Project-Level `MetaId` Remote IO, multi-drive / Bring Your Work Anywhere, plus UX-Reborn final polish & release packaging (on a 100% zero-`temp/` repo) | Planned |

> **Hard Scope Rule**: **Phases 1–8 contain ZERO experimental feature implementations.** Any experimental concepts (such as 3-tier Soul/Workspace memory isolation & Workspace personas) are parked strictly outside Phases 1–8 in `docs/layout_spec.md` Appendix.

### Phase 2 Locked Design Decisions (`core` + `core/capsule` + `core/session`)
- Full locked `DataRoot` and Go Repository specification: **`docs/layout_spec.md`**.
- Reference legacy implementation (read-only): `../WittyCode/core/session/` (`transcript.py`, `turn.py`, `context.py`, `token_count.py`, `archive*.py`, `checkpoint_*.py`, `output_store.py`, `masking.py`, `recall.py`, `event_journal.py`) and `../WittyCode/core/harness/compact.py`, `mask.py`.
- **1. Package Split (Unidirectional DAG)**:
  - `core` (`core.go`, `data_local.go`, `data_witty.go`, `id_codec.go`, `core_test.go`): Thin stdlib-only kernel holding `DataWitty` / `WittyDomain` / `WittyKind` / `DataEmitter` / `DataSequence`, strongly typed IDs (`SessionID`, `ProjectID`, `WorkspaceID`, `MemoryID`, `UserID`) with `New<Type>` + `<Type><Action>` helpers, and the sole `DataLocal` path resolver (zero circular imports across all 8 phases).
  - `core/capsule`: Dedicated single-word context-engineering package (Context Basis, Local Caching, per-session SQLite `session_self.db` pointer+FTS5, 0-based 8MB/90% sharded JSONL with inline `>4K` tool outputs capped at 4MB, `current_window.jsonl` 3-turn UI cache, Context Compact with injectable `Summarizer`, Persistence & Recall).
  - `core/session`: Session state machine + runtime cloud-sync driver, standardized single-stream **`DataWitty` SSE** (no multi-subscriber pub-sub), `session/index.db` sidebar catalog, 3-turn instant window + lazy pagination, and lazy same-session `A → B` model switching.
- **2. Approved SQLite Driver**: `modernc.org/sqlite` (sole approved third-party dependency, pure Go, `CGO_ENABLED=0`, native SQLite FTS5 + `trigram`).
- **3. Locked `DataRoot` Storage (`docs/layout_spec.md`, All Singular Names, Uniform `YYMMDD` Buckets + `YYYYMMDD` Logs, Max Relative Path 44 Chars)**:
  - Top-level: `settings.json`, `workspace.json`, plus 6 singular dirs: `auth/` (local-only secrets), `cache/` (local-only disposable caches), `session/`, `project/`, `memory/`, `log/` (local-only: `error.YYYYMMDD.0000.log` & `info.YYYYMMDD.0000.log`, 2MB shards). Phase 1 root files remain compatible during `temp/` transition.
  - `session/index.db`: Sidebar catalog index (Tier 0 metadata sync via PGV / append-only manifest; local rebuild from `session/*/session_self.db`).
  - `session/<sid>/session_self.db`: Per-session SQLite holding single-format `(shard, offset, len)` byte-offset pointers, FTS5 `trigram`, and nullable `meta_id TEXT DEFAULT ''` ONLY (never bulky transcripts).
  - `session/<sid>/current_context.jsonl` + `current_window.jsonl`: Tier 1 instant-open files (neutral LLM context snapshot + structured latest-3-turn UI render cache; scrolling up seeks 3 more turns per page via `session_self.db`).
  - `session/<sid>/context.0000.jsonl`: 0-based append-only verbatim + `>4K` tool output shards (**8 MB** target, roll at **90% = 7.2 MB** after finishing current record intact; **15.9 MB** hard cap; **16 MB** reader single-read gate; single tool output capped at **4 MB**; pruning strips raw bodies while preserving minimal receipt). Tier 2 reverse-order background lazy sync with priority preemption on user scroll or recall.
  - `project/<pid>/meta.json`: Local path mapping + Phase 8 `MetaId` & fingerprint (no separate `output/` folder).
  - Same-session switch `A → B`: lazy on Send from `current_context.jsonl`; fits B → send directly; exceeds B → B compacts at normal quality (never forces `EffortOff`, never calls A).
  - `memory/` (Phase 6, 100% self-contained, L0 → L1 recall): `index.db` (L0 minimal core summary + `YYMMDD` + `mid` + `source_sid` provenance + FTS5), `journal.jsonl`, `YYMMDD/mem.xxxx.md` (L1 full detail, 4-char Base36 `mid`) + `YYMMDD/asset/` (independent media copies).
- **4. Unified `DataWitty` Envelope & Strongly Typed ID Formats**:
  - `WittyDomain` (`uint8`, hard cap `0..64`) + `WittyKind` (`uint16`, 1,000 slots/domain; `WittyKindToDomain(kind) == domain`):
    - `0=System` (`0–999`), `1=Model` (`1000–1999`), `2=Session` (`2000–2999`), `3=Capsule` (`3000–3999`), `4=Harness` (`4000–4999`), `5=Tool` (`5000–5999`), `6=Memory` (`6000–6999`), `7=Fusion` (`7000–7999`), `8=Cloud` (`8000–8999`).
    - Extension/plan domains allocate downward from `64`: `64=Plan` (`64000–64999`), `63`, `62`...
  - Compact header (`core.DataWitty`): `Seq uint32` (issued via `core.DataSequence`), `Timestamp uint32` (Unix seconds, valid until 2106), `Kind WittyKind` (`uint16`), `Domain WittyDomain` (`uint8`), `SessionID SessionID`, `Payload any` (typed structs only).
  - `SessionID`: 12-char lowercase Base36 (`[a-z0-9]`, `xxxx-xxxx-xxxx`, Windows NTFS case-insensitive safe, $36^{12} \approx 4.74 \times 10^{18}$).
  - `ProjectID` / `WorkspaceID`: 8-char lowercase Base36 (`xxxx-xxxx`, $36^8 \approx 2.82 \times 10^{12}$).
  - `MemoryID`: 4-char lowercase Base36 per day (`mem.xxxx.md`, $36^4 = 1,679,616$/day).
  - Cloud `UserID` (Phase 8): 8-char case-sensitive Base62 (`[A-Za-z0-9]`, `xxxxxxxx`, $62^8 \approx 2.18 \times 10^{14}$).
- **5. Zero Vendor Leakage**: Both `core/session` and `core/capsule` consume `provider.ModelData` / `provider.Message` exclusively.

### Phase 8 Open-Core Sync Boundary
- **Project-Level `MetaId`**: Immutable UUID/ULID primary key stored in `project/<pid>/meta.json` decoupled from mutable folder content hashes; resolved across machines via zero-intrusion local path mapping and multi-signal fingerprint confirmation.
- **Pluggable Sync Backends (`core/cloud`)**: Open-core client `SyncDriver` abstraction supporting bring-your-own storage backends (Git, WebDAV, standard cloud drives) and optional hosted cloud sync via a thin HTTP client. Hosted server-side indexing, metering, and billing live strictly outside this Apache-2.0 repository.
