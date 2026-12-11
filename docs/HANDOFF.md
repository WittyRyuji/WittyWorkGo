# WittyWorkGo — Cross-Machine Handoff & Status

Last Updated: 2026-12-12  
Active Branch: `main` (`git@github.com:WittyRyuji/WittyWorkGo.git`)  
Go Version: `1.27` (`CGO_ENABLED=0`, zero external dependencies)

---

## 1. Completed Milestone: Phase 1 — `core/provider` + Temporary Strangler-Fig Bridge (`temp/`)

All 8 Go packages (`main`, `core/provider`, `wire`, `api`, `gpt`, `grok`, `acp`, `temp`) are implemented, tested, bilingual-comment audited (`ISSUES: 0`), and verified end-to-end with the real Electron UI + legacy Python sidecar.

### `core/provider` Architecture (`docs/provider_design.md`)
- **`core/provider`** (`provider.go`, `decode.go`, `discovery.go`, `error.go`, `handoff.go`, `http.go`, `jsonrpc.go`, `secret.go`, `sse.go`, `model_specs.json`):
  - Unified `ModelData` stream protocol (`StreamEmitter`), `Switcher` (`StreamBackend` + `AgentBackend`), normalized `provider.Error`.
  - `SecretBox`: AES-256-GCM + HKDF-SHA256 + machine/user-derived key + AAD purpose binding.
  - `Discovery` + Online Public Spec Sync: `LoadSpecCache` & `SyncRemoteSpecs` fetch unauthenticated `https://openrouter.ai/api/v1/models` (24h TTL, atomic write to `<profile>/model-specs-cache.json`), skipping `:batch`/`:free` and `openrouter/*` meta-routers.
  - `LookupBuiltinSpec`: checks online cache first, then embedded `model_specs.json`; handles vendor prefixes, date suffixes, `-latest`, `-fast`/`-ultrafast`, dot/hyphen aliases (`4-6` <-> `4.6`), and conservative consensus prefix fallback (`qwen3.8-max` -> `qwen3.8-max-0902`, `mistral-large-4` -> `mistral-large-4-0`).
  - Distinct `EffortMax` vs `EffortXHigh`, `ClampEffort`, `ParseRawEfforts` (object + string array tolerant).
- **`core/provider/wire`** (`wire.go`, `responses.go`, `chat.go`, `anthropic.go`, `bedrock.go`, `gemini.go`):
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

### `temp/` Strangler-Fig Bridge (Delete Once Wails v3 Replaces Electron/Python)
- `temp/python.go` & `temp/python_entry.go`:
  - Hosts unmodified legacy Electron + Python sidecar; writes sidecar bootstrap to a temporary `.py` file (avoiding Windows' 32KB `CreateProcess` command-line limit).
  - Syncs ChatGPT Plan, Grok, BYOK API, and Antigravity ACP catalogs to Python's `ModelMenu` via non-blocking `?scope=local` (<1ms) + `?scope=gpt` (10s bounded) and monotonic `catalogVersion` watcher.
  - Enriches Factory Droid model `contextWindow` via `POST /v1/provider/enrich-windows` (live verified 79/80 concrete models populated; only dynamic `factory:auto` stays `0`).
  - Runtime-patches a temporary copy of `desktop/ui_dist/index.html` (`preparePatchedPageFile`) with:
    1. **Antigravity CLI (ACP) card** (`.antigravity-card` beside Factory/Devin with status dot, recheck, enable toggle, custom path input) tunneled through Electron's allowlisted `providers.envStatus` command.
    2. **ProviderEditor reasoning effort filter** (`__meta__:model:efforts`) hiding unsupported reasoning levels per model row in the API editor dropdown.
- `temp/provider_bridge.go`:
  - Native Go RPC handlers (`chatgpt.*`, `grok.*`, `providers.*`, `antigravity.*`, `provider.status`), `callID -> thoughtSignature` ring cache for legacy Python multi-turn Gemini replay, and loopback streaming (`POST /v1/provider/stream`) dispatching `acp:*` / `api:antigravity:*` to `Switcher.RunAgent`.

---

## 2. Known Local Environment Notes (Home vs Work Machine)

- Legacy checkout path: `--legacy-root` or `WITTYCODE_LEGACY_ROOT` (auto-discovers sibling `../WittyCode`).
- System proxy on Windows is read automatically via `temp.SystemProxyFunc()` (env vars first, then Windows Internet Settings registry; loopback always bypassed).
- Build & run locally on Windows:
  ```powershell
  $env:CGO_ENABLED = "0"
  go build -o "$env:TEMP\wittycode-latest.exe" .
  & "$env:TEMP\wittycode-latest.exe"
  ```

---

## 3. Master 8-Phase Deployment Roadmap (Start at Phase 2 on Home Machine)

Follow Phase 1 discipline for every phase: **architecture mindmap + package/file spec approved first -> implement with bilingual comments & consolidated `<pkg>_test.go` -> mount on `temp/` bridge & verify E2E -> push green CI**.

| Phase | Domain | Core Scope | Status |
| :--- | :--- | :--- | :--- |
| **Phase 1** | `core/provider` | Unified `ModelData`, `Switcher`, `SecretBox`, `wire` (5 codecs), `api`, `gpt`, `grok`, stateless `acp` + `temp/` bridge | **DONE** |
| **Phase 2** | **Session Core** (`core/session`) | Session SSE, Context Local Caching, Indexing Local SQLite, Context Compact, Context Persistence, Context Basis | **NEXT** |
| **Phase 3** | **Harness Core** (`core/harness`) | Router, Basic Tool Use, Loop Control, Asking, Fallback, Plan/Goal, Self-Pushing | Planned |
| **Phase 4** | **Tool & Sandbox** | Computer Use, Off-Screen Testing, Off-Screen Web-Browsers, Sandbox Control, Permission Control, System Memory Safe | Planned |
| **Phase 5** | **Local Memory Sharing** (`core/memory`) | Cross-provider local shared memory (SQLite) shared across all native / BYOK / ACP providers | Planned |
| **Phase 6** | **Remote Sync & Cloud Services** | Session Context Indexing Remote PGV (pgvector), Remote Memory Sync (PGV), Project-Level `MetaId` Remote IO, User Login (WittyCode Users, thin services for remote functions) | Planned |
| **Phase 7** | **Fusion & Fusion Drive** (`core/fusion`) | Multi-model seat orchestration, cross-model handoff, and Bring Your Work Anywhere Drive experience | Planned |
| **Phase 8** | **Wails v3 UI + UX-Reborn** | Unified `WittyChat` + `WittyCode` desktop app, UX-Reborn, cleanly delete `package temp` | Planned |

### Phase 2 Starting Notes (`core/session` — Session Core)
- Reference legacy implementation (read-only): `../WittyCode/core/session/` (`transcript.py`, `turn.py`, `context.py`, `token_count.py`, `archive*.py`, `checkpoint_*.py`, `output_store.py`, `masking.py`, `recall.py`, `event_journal.py`) and `../WittyCode/core/harness/compact.py`, `mask.py`.
- **Key Architectural Invariants to Lock in Phase 2**:
  1. **SQLite & `CGO_ENABLED=0` Decision (Confirm Before Coding)**: Decide with Ryuji whether Phase 2 approves a pure-Go SQLite dependency (e.g. `modernc.org/sqlite`, zero CGO) for local SQLite FTS5 indexing, or starts with a zero-dependency local index layer behind a `SessionIndex` interface.
  2. **Cloud-Ready Content/Logical Pointers from Day 1**: Compaction summaries and externalized tool outputs must reference immutable logical/content IDs (`arch:<session_id>:<gen>`, `out:<sha256>`, `ws:<workspace_id>`) — never raw local OS paths or SQLite auto-increment rowids — so Phase 5/6/7 PGVector & cross-machine sync plug in with zero rewrite.
  3. **Zero Vendor Leakage**: `core/session` consumes `provider.ModelData` and `provider.Message` exclusively.

### Phase 6–7 Product & Compliance Architecture Notes (Recorded for Continuity)
- **Project-Level `MetaId` (`workspace_id`)**: Immutable UUID/ULID primary key decoupled from mutable folder content hashes; resolved across machines via optional workspace anchor + zero-intrusion local path mapping (`%UserData%/WittyCode/workspaces.json`) + multi-signal fingerprint candidate confirmation (Git remote/root commit, cloud-drive relative path, top-level structure similarity).
- **Pluggable Sync Backends (`core/sync`)**: Git, WebDAV, official metered WittyCloud (fixed-bandwidth unmetered server + internal-free S3 + PGVector, dynamic bandwidth metering without harsh single-file size caps), plus mainstream cloud drives (**Google Drive, OneDrive, Dropbox, iCloud**, and later **AliyunDrive**; Baidu / Jianguoyun explicitly excluded).
- **Subscription Tiers & Hong Kong Entity Compliance Boundaries**:
  - **Starter (\$4–\$8/mo)**: Cloud PGVector memory sync & indexing (with monthly write/size quotas) + BYO storage.
  - **Plus (\$20/mo)**: Official 20GB cloud space + guaranteed `> 100KB/s` bandwidth floor + native Bring Your Work Anywhere.
  - **Pro (\$60/mo)**: 100GB + `> 300KB/s` + bundled ~\$50 equivalent API credits strictly restricted to regions legally supported for a Hong Kong entity (e.g. Google/Gemini/Antigravity, DeepSeek, MiniMax, Qwen). No reselling of OpenAI / Anthropic official API credits (users connect their own BYOK / personal subscriptions locally).

