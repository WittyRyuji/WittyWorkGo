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

## 3. Next Phase Roadmap (Start Here on Home Machine)

### Phase 2: `core/harness`
Design first (mindmap + package/file spec review before coding, matching Phase 1 discipline), then migrate from legacy `WittyCode/core/harness` & `core/prompt` & `core/tools`:
1. **Architecture & Boundaries**:
   - Consumes `core/provider` (`Switcher` + `ModelData`) exclusively — zero vendor protocol knowledge inside `core/harness`.
   - Components to design cleanly under `core/harness/`:
     - Agentic execution loop & turn state machine (`harness.go`)
     - Tool registry & execution pipeline (`tools.go` / workspace read, edit, grep, glob, shell with OS process-tree guard)
     - Context budgeting, tool-result masking (`mask`), and compaction/summarization (`compact`)
     - Prompt envelope & system instructions builder
     - Harness-level routing (distinguished from `provider.Switcher`)
     - Rating / telemetry / token ledger hooks
2. **Migration Integration**:
   - Mount migrated `core/harness` onto `temp/` bridge and verify live chat + tool execution in Electron before starting Phase 3 (`core/fusion`) and Phase 4 (`core/session` + Wails v3).
