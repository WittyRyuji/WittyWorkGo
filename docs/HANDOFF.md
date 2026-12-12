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
| **Phase 2** | **Kernel, Session & Capsule** (`core` + `core/capsule` + `core/session`) | `core` (`core.go`, `data_local.go`, `data_witty.go`, `id_codec.go`); `core/capsule` (Basis, per-session `session_self.db` pointers+FTS5, 0-based 8MB/90% shards w/ inline `>4K` tool outputs, `current_window.jsonl`, Compact, Recall); `core/session` (lifecycle, single-stream `DataWitty` SSE, `session/index.db`, 3-turn instant window + lazy pagination, `A→B` switch) | **NEXT** |
| **Phase 3** | **Harness & Basic Tool** (`core/harness` + `core/tool` base) | Single-model Agent Engine (Router, Basic Tool Use on `Full` mode + `PermissionRouter` struct `AlwaysAsk/Automatic/Full` + 4MB tool output cap, Loop Control, Asking, Fallback, Plan/Goal, Self-Pushing) | Planned |
| **Phase 4** | **Sandbox & Tool** (`core/sandbox` + `core/tool`: `browser/`, `screen/`) | Standalone OS Sandbox Control & System Memory Safe (`core/sandbox`), Computer Use, Off-Screen Testing, Off-Screen Web-Browsers, Permission Control (wired into Phase 3 `PermissionRouter`) | Planned |
| **Phase 5** | **Local Memory Sharing** (`core/memory`) | Cross-provider 100% self-contained local shared memory (`memory/index.db` L0 + FTS5, `journal.jsonl`, `YYMMDD/mem.xxxx.md` L1 + `YYMMDD/asset/`) across all native / BYOK / ACP providers | Planned |
| **Phase 6** | **Remote Sync & Cloud Services** (`core/cloud`) | Layer 1 cloud client driven by `core/session` runtime state machine (for ANY session): Remote PGV (context/memory), Tier 0–2 sync w/ reverse-order lazy download & QoS burst bandwidth, Project-Level `MetaId` Remote IO, User Login | Planned |
| **Phase 7** | **Fusion & Fusion Drive** (`core/fusion`) | Multi-model seat orchestration (on top of `core/harness`), cross-model handoff, and Bring Your Work Anywhere Drive experience | Planned |
| **Phase 8** | **Desktop UI + UX-Reborn** (`desktop/`) | Unified `WittyChat` + `WittyCode` Wails v3 desktop app (`desktop/ui/`, `desktop/src/`, optional `desktop/bridge/`), UX-Reborn, cleanly delete `package temp` | Planned |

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
  - `session/<sid>/context.0000.jsonl`: 0-based append-only verbatim + `>4K` tool output shards (**8 MB** target, roll at **90% = 7.2 MB** after finishing current record intact; **15.9 MB** hard cap; **16 MB** reader single-read gate; single tool output capped at **4 MB**; pruning strips raw bodies while preserving minimal receipt). Tier 2 reverse-order background lazy sync (50 KB/s) with QoS priority preemption (≥ 100 KB/s floor + dynamic burst up to 50% idle egress bandwidth).
  - `project/<pid>/meta.json`: Local path mapping + Phase 6 `MetaId` & fingerprint (no separate `output/` folder).
  - Same-session switch `A → B`: lazy on Send from `current_context.jsonl`; fits B → send directly; exceeds B → B compacts at normal quality (never forces `EffortOff`, never calls A).
  - `memory/` (Phase 5, 100% self-contained, L0 → L1 recall): `index.db` (L0 minimal core summary + `YYMMDD` + `mid` + `source_sid` provenance + FTS5), `journal.jsonl`, `YYMMDD/mem.xxxx.md` (L1 full detail, 4-char Base36 `mid`) + `YYMMDD/asset/` (independent media copies).
- **4. Unified `DataWitty` Envelope & Strongly Typed ID Formats**:
  - `WittyDomain` (`uint8`, hard cap `0..64`) + `WittyKind` (`uint16`, 1,000 slots/domain; `WittyKindToDomain(kind) == domain`):
    - `0=System` (`0–999`), `1=Model` (`1000–1999`), `2=Session` (`2000–2999`), `3=Capsule` (`3000–3999`), `4=Harness` (`4000–4999`), `5=Tool` (`5000–5999`), `6=Memory` (`6000–6999`), `7=Fusion` (`7000–7999`), `8=Cloud` (`8000–8999`).
    - Paid/commercial domains allocate downward from `64`: `64=Plan` (`64000–64999`), `63`, `62`...
  - Compact header (`core.DataWitty`): `Seq uint32` (issued via `core.DataSequence`), `Timestamp uint32` (Unix seconds, valid until 2106), `Kind WittyKind` (`uint16`), `Domain WittyDomain` (`uint8`), `SessionID SessionID`, `Payload any` (typed structs only).
  - `SessionID`: 12-char lowercase Base36 (`[a-z0-9]`, `xxxx-xxxx-xxxx`, Windows NTFS case-insensitive safe, $36^{12} \approx 4.74 \times 10^{18}$).
  - `ProjectID` / `WorkspaceID`: 8-char lowercase Base36 (`xxxx-xxxx`, $36^8 \approx 2.82 \times 10^{12}$).
  - `MemoryID`: 4-char lowercase Base36 per day (`mem.xxxx.md`, $36^4 = 1,679,616$/day).
  - Cloud `UserID` (Phase 6): 8-char case-sensitive Base62 (`[A-Za-z0-9]`, `xxxxxxxx`, $62^8 \approx 2.18 \times 10^{14}$).
- **5. Zero Vendor Leakage**: Both `core/session` and `core/capsule` consume `provider.ModelData` / `provider.Message` exclusively.

### Phase 6–7 Product & Compliance Architecture Notes (Recorded for Continuity)
- **Project-Level `MetaId`**: Immutable UUID/ULID primary key stored in `project/<pid>/meta.json` decoupled from mutable folder content hashes; resolved across machines via zero-intrusion local path mapping + multi-signal fingerprint candidate confirmation (Git remote/root commit, cloud-drive relative path, top-level structure similarity).
- **Pluggable Sync Backends (`core/cloud`)**: Git, WebDAV, official metered WittyCloud (fixed-bandwidth unmetered server + internal-free S3 + PGVector, dynamic bandwidth metering without harsh single-file size caps), plus mainstream cloud drives (**Google Drive, OneDrive, Dropbox, iCloud**, and later **AliyunDrive**; Baidu / Jianguoyun explicitly excluded).
- **Subscription Tiers & Hong Kong Entity Compliance Boundaries**:
  - **Starter (\$4–\$8/mo)**: Cloud PGVector memory sync & indexing (with monthly write/size quotas) + BYO storage.
  - **Plus (\$20/mo)**: Official 20GB cloud space + guaranteed `> 100KB/s` bandwidth floor + native Bring Your Work Anywhere.
  - **Pro (\$60/mo)**: 100GB + `> 300KB/s` + bundled ~\$50 equivalent API credits strictly restricted to regions legally supported for a Hong Kong entity (e.g. Google/Gemini/Antigravity, DeepSeek, MiniMax, Qwen). No reselling of OpenAI / Anthropic official API credits (users connect their own BYOK / personal subscriptions locally).

