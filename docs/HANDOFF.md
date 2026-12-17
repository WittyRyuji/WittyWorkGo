# WittyWorkGo — Cross-Machine Handoff & Status

Last Updated: 2026-12-17  
Active Branch: `dev` (`git@github.com:WittyRyuji/WittyWorkGo.git`)  
Go Version: `1.27.5` (`CGO_ENABLED=0`; active pure-Go deps: `modernc.org/sqlite`, `github.com/wailsapp/wails/v3 v3.1.0`; approved upcoming: `golang.org/x/text` in P3.5, `golang.org/x/crypto` planned in P5)

---

## 1. Completed & Active Stabilization Milestones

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
  - Isolated opt-in loopback-only `--desktop-api` JSON-RPC (`POST /api/call`) + SSE (`GET /api/events`) server with Bearer token auth and strict `url.Parse` loopback CORS for Vite HMR live Go debugging.
- **`desktop/ui/` Self-Contained Frontend & Asset Tree (`asset/{icon,image,sound}/`, `bridge/`, `component/`, `src/`)**:
  - All React/Vite/TS sources, configs, `node_modules/`, and categorized media (`asset/icon/`, `asset/image/`, `asset/sound/`) live cleanly inside `desktop/ui/` (dead `iris_alpha.png` & `iris_avatar.jpg` removed; zero legacy `assets/sound/` or root-path compat shims).
  - Zero-dependency dual-transport bridge auto-detecting native Wails v3.1.0 (`/wails/runtime.js`), `--desktop-api` loopback HTTP/SSE, or standalone browser Mock fallback.
- **Automated Strict Gates & Auto-Clean Build (`scripts/verify_gates.ps1`, `scripts/build_desktop.ps1`, `scripts/audit_repo.go`)**:
  - `scripts/verify_gates.ps1` enforces 7 strict checks: `gofmt`, `go vet`, AST bilingual comments + Layer DAG + Wails isolation + zero legacy shims/paths + asset taxonomy + no stale `ui/dist` + 100% locale parity, frozen `temp/`, frontend `tsc` + bridge tests, full `go test`, and 6-OS cross-compile.
  - `scripts/build_desktop.ps1` runs gates, builds temporary `desktop/ui/dist/`, runs `go vet -tags desktop`, compiles the Windows exe, and unconditionally deletes `desktop/ui/dist/` in `finally`.

### Phase 3.5 — Stabilization, Single-Track `HotTurn`, Layer 1 Text Codec & `SettingsModal` Split (`Plan Locked — In Progress`)
- **Planned Deliverables (tracking in local execution plan; marked `DONE` only after all 7 gates pass)**:
  - **Single-Track `HotTurn` Recovery (`core/session`)**: Remove dangling `BeginTurn/AppendStep/CommitTurn/TurnHandle`; buffer active streaming turns in bounded memory (0 SQLite writes during streaming), sinking to `Capsule` on completion or persisting atomically (`f.Sync -> f.Close -> os.Rename` with single-goroutine ownership) to local-only `session/<sid>/hot_turn.json` on error/cancel/close with in-place retry ("Retry with attachments" / "Retry text only").
  - **Layer 1 Lossless Text Encoding (`core/tool`)**: Introduce `golang.org/x/text` cleanly at Layer 1 (`core/tool/tool.go` + `encoding.go`) so `desktop/service/workspace.go` preserves original file encodings on edit/save (with conflict Diff dialog) and Phase 4 Agent file tools reuse it directly without DAG violations.
  - **Hardened WebView Media, Proxy SSRF, Native Confirm & Modular Settings**: WebView `<video>+<canvas>` frame extraction with `loadeddata` zero-dimension H.265 black-frame guard + decoder cleanup (and optional user-installed `ffmpeg` fallback pointing to `https://ffmpeg.org/download.html`); `ConfirmAction(ctx, ...)` Fail-Closed headless guard in `desktop/launch_windows.go`; proxy-aware `ProbeEmbedURL` with intranet hostname filtering; `locale.NewError` AST key gate; `SettingsModal.tsx` split from 7,161 lines into 13 modular tab components under `desktop/ui/component/settings/`.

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
  - `SecretBox`: AES-256-GCM + HKDF-SHA256 + random 256-bit `MasterKey` wrapped by local host/user fingerprint + AAD purpose binding.
  - `Discovery` + Online Public Spec Sync: `LoadSpecCache` & `SyncRemoteSpecs` fetch unauthenticated `https://openrouter.ai/api/v1/models` (24h TTL, atomic write to `<DataLocal>/cache/model_spec.json`), skipping `:batch`/`:free` and `openrouter/*` meta-routers.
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
- `temp/python.go`, `temp/python_entry.go`, `temp/provider_bridge.go`: Frozen legacy Electron + Python sidecar bridge. Zero modifications allowed (`git diff temp/` and LF-normalized SHA-256 manifest strictly gated by `scripts/verify_gates.ps1`); deleted cleanly at the end of Phase 7.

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

  # 3. Optional dev mode with Vite HMR + live Go backend (copy printed Bearer token into ?token=...)
  go run . --desktop-api 127.0.0.1:18473
  # in a second terminal: Set-Location desktop\ui; npm run dev
  # then open http://127.0.0.1:5173/?api=http://127.0.0.1:18473&token=<printed-bearer-token>
  ```

---

## 3. Master 8-Phase Deployment Roadmap (Phase 3.5 Closing → Phase 4 Next)

Follow Phase 1–3 discipline for every phase: **architecture mindmap + package/file spec (`docs/<phase>_design.md`) approved first -> implement with bilingual comments & consolidated `<pkg>_test.go` -> verify natively (pure Go tests + native Wails v3 UI) -> push green CI**.

| Phase | Domain | Core Scope | Status |
| :--- | :--- | :--- | :--- |
| **Phase 1** | `core/provider` + `core/locale` | Unified `ModelData`, `Switcher`, `SecretBox`, `wire` (5 codecs), `api`, `gpt`, `grok`, stateless `acp`, multi-surface `core/locale` (`en-US` default) + frozen `temp/` bridge | **DONE** |
| **Phase 2** | **Kernel, Session & Capsule** (`core` + `core/capsule` + `core/session`) | `core` (`core.go`, `data_local.go`, `data_witty.go`, `id_codec.go`, `settings.go`); `core/capsule` (PGV-compatible `session_self.db` pointers+FTS5, 0-based 8MB/90% shards w/ inline `>4K` tool outputs & 4MB cap, `current_window.jsonl`, Mask/Compact, SearchHistory); `core/session` (lifecycle, single-stream `DataWitty` SSE, PGV-compatible `session/index.db`, 3-turn instant window + lazy pagination, lazy `A→B` switch, `SyncDriver` hook) | **DONE** |
| **Phase 3 / 3.5** | **Desktop UI Base (`desktop/` Wails v3)** | Phase 3 native Windows `CGO_ENABLED=0` Wails v3.1.0 shell (`desktop/`, `desktop/service`, `desktop/aaf`, `desktop/devapi`, `desktop/ui`) **DONE**; Phase 3.5 stabilization (`HotTurn` single-slot recovery, Layer 1 `core/tool/encoding.go` via `golang.org/x/text`, WebView video extraction, proxy-aware SSRF, modular 13-tab `SettingsModal`) **IN PROGRESS** | **P3 DONE / P3.5 IN PROGRESS** |
| **Phase 4** | **Harness & Basic Tool** (`core/harness` + `core/tool` base) | Single-model Agent Engine (Router, Basic Tool Use on `Full` mode + `PermissionRouter` & `Scrubber` hooks + injectable `WriteScope` guard + 4MB tool output cap, stateless incremental `edit` tool via line-range & single-line `old_part -> new_part` match, ACP `(path, mtime, size)` binary fingerprint + bounded `initialize` handshake fallback, Loop Control, Asking, Plan/Goal) + native tool/approval UI in `desktop/` | **NEXT** |
| **Phase 5** | **Safety, Sandbox & Advanced Tool** (`core/safety` + `core/sandbox` + `core/tool`: `browser/`, `screen/`) | Dedicated **`core/safety`** (zero-telemetry egress gate Personal vs Strict/Offline, user-selected Standard vs Argon2id Master Passphrase w/ TTL exemption & zero DPAPI/Keychain dependency, bidirectional prompt-injection/secret scrubber & write-back anti-clobber guard, Shell AST decomposition + `SecretBox`-sealed `auth/permissions.json` + MCP/repo-config SHA-256 pinning) + **`core/sandbox`** (OS-level confinement & explicit `<DataRoot>/auth/` reverse-read denial) + Browser/Screen tools + native security/approval UI | Planned |
| **Phase 6** | **Simplified Local Memory** (`core/memory`) | Cross-provider 100% self-contained deterministic local shared memory (`memory/index.db` L0 + FTS5 `trigram` w/ PGV 1:1 ANSI SQL schema, `journal.jsonl`, `YYMMDD/mem.xxxx.md` L1 + `YYMMDD/asset/`) + per-package SQLite dual-handle concurrency (`writerDB` `MaxOpenConns(1)` MPSC group-commit + concurrent `readerDB` pool) + native memory UI in `desktop/` (zero PGV-dependent $Q/K/\text{Warm}$ scoring in Phase 6) | Planned |
| **Phase 7** | **Fusion & Local Fusion Drive** (`core/fusion`) | Multi-model seat orchestration on top of `core/harness`: L1 resident discussion & in-place order dispatch (lowest cost-slider degrades to direct `core/harness`), L2/L3 fixed-schema receipts isolating execution noise from L1, fresh-context cross-vendor anti-affinity QS, host-side deterministic Diff sampling for external ACP seats, and local Fusion Drive + native Fusion UI. **100% pure-local parity complete — cleanly DELETE `package temp`** | Planned |
| **Phase 8** | **Remote Sync, Cloud Services & UX-Reborn Release** (`core/cloud` + `desktop/` polish) | Layer 1 cloud client wired into `core/session` `SyncDriver` (User Login, Remote PGV 1:1 sync for context & L0/L1 memory, Tier 0–2 lazy sync with priority preemption, `MetaId` Remote IO, Bring Your Work Anywhere) + lightweight E2EE remote-control relay hooks (`EventSink` tee, in-memory `DataWitty.Seq` ring replay buffer, close-to-tray option) & UX-Reborn release packaging | Planned |

> **Hard Scope Rule**: **Phases 1–8 contain ZERO experimental feature implementations.** Experimental concepts (3-tier Soul/Workspace memory isolation, PGV-dependent $Q/K/\text{Warm}$ online evolution & Weekly Dreaming procedural skills, `HyperMemory`, and `WittyFabric` personal domain experts) are parked strictly outside Phases 1–8 in `docs/layout_spec.md` Appendix.

### Phase 2 Core Quick-Reference (`core` + `core/capsule` + `core/session`)
- Full locked `DataRoot` and Go Repository specification: **`docs/layout_spec.md`**.
- **Unified `DataWitty` Envelope & Strongly Typed ID Formats**:
  - `WittyDomain` (`uint8`, `0..64`) + `WittyKind` (`uint16`, 1,000 slots/domain; `WittyKindToDomain(kind) == domain`):
    - `0=System` (`0–999`), `1=Model` (`1000–1999`), `2=Session` (`2000–2999`), `3=Capsule` (`3000–3999`), `4=Harness` (`4000–4999`), `5=Tool` (`5000–5999`), `6=Memory` (`6000–6999`), `7=Fusion` (`7000–7999`), `8=Cloud` (`8000–8999`); extension/plan domains downward from `64=Plan` (`64000–64999`).
  - `SessionID`: 12-char lowercase Base36 (`xxxx-xxxx-xxxx`, Windows NTFS case-safe); `ProjectID` / `WorkspaceID`: 8-char Base36 (`xxxx-xxxx`); `MemoryID`: 4-char Base36 (`mem.xxxx.md`); Cloud `UserID` (P8): 8-char Base62 (`xxxxxxxx`).
- **Storage & Sharding Budgets**:
  - Top-level `<DataRoot>`: `settings.json`, `workspace.json`, + 6 singular dirs (`auth/`, `cache/`, `session/`, `project/`, `memory/`, `log/`; worst-case relative path 44 chars).
  - Shards (`context.0000.jsonl`): **8 MB** target, **90% (7.2 MB)** roll after current record, **15.9 MB** hard cap, **16 MB** read gate, **4 MB** single tool output cap.
  - Same-session switch `A → B`: lazy on Send from `current_context.jsonl`; fits B → direct send; exceeds B → Model B normal-quality compaction (never forces `EffortOff`, never calls dead A).
- **Zero Vendor Leakage**: Both `core/session` and `core/capsule` consume `provider.ModelData` / `provider.Message` exclusively.

### Phase 5–8 Architectural Direction Notes *(Detailed Specs Locked Per Phase via `docs/<phase>_design.md`)*
- **Phase 5 (`core/safety` + `core/sandbox`, Layer 1)**: Zero-telemetry outbound egress gate injected via hooks into Layer 0 `core/provider`; unified pure-Go cross-platform `MasterKey` model (first-launch user choice between default host-fingerprint passwordless mode + sandbox `<DataRoot>/auth/` read denial vs. optional `Argon2id` Master Passphrase with TTL exemption and zero OS DPAPI/Keychain dependency); bidirectional prompt-injection/secret scrubbing + write-back anti-clobber guard; Shell AST decomposition (`auth/permissions.json`) and MCP/repo-config SHA-256 pinning. Exact file layout & interfaces will be locked in `docs/safety_design.md`.
- **Phase 6 (`core/memory`, Layer 1)**: Deterministic local L0/L1 memory with PGV-compatible ANSI SQL (`no AUTOINCREMENT`, `no INSERT OR REPLACE`) and FTS5 `trigram`, using independent per-package SQLite dual-handle concurrency (`writerDB` single-writer MPSC batch + concurrent `readerDB` `mode=ro` pool — zero imports from `session`/`capsule` into `memory`). Exact DDL & APIs will be locked in `docs/memory_design.md`.
- **Phase 8 Open-Core Sync Boundary (`core/cloud`, Layer 1)**: Immutable `ProjectMeta.MetaId` decoupled from mutable folder hashes; pluggable `SyncDriver` abstraction for BYO backends (Git, WebDAV, standard cloud drives) and optional hosted cloud sync (hosted server-side indexing, metering, and billing live strictly outside this Apache-2.0 repository).
