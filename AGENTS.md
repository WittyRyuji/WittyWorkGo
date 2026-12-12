# WittyWorkGo — Agent & Developer Guide

> This file is automatically discovered by Antigravity and other coding agents across machines.
> Read `docs/HANDOFF.md` for current migration status, solved pitfalls, and the active next phase.

## 1. Mission & Migration Architecture

- **Goal**: Rebuild `WittyCode` in pure Go (`module wittycode`) and converge it with `WittyChat` into `WittyWorkGo` (Go core + CLI + future Wails v3 desktop UI).
- **Strangler-Fig Migration Order** (strictly one layer at a time, design + mindmap approved before coding, solid & complete before moving on):
  1. **Phase 1 — `core/provider`** — **DONE** (unified `ModelData` stream, `Switcher`, `SecretBox`, `wire`, `api`, `gpt`, `grok`, stateless `acp`, plus temporary Electron/Python bridge in `temp/`).
  2. **Phase 2 — `core` (Base) + `core/capsule` + `core/session`** — **NEXT**:
     - `core`: Thin stdlib-only kernel (`core.go`, `data_gate.go`, `userdata_layout.go`) defining `WittyData` / `WittyDomain` / `WittyKind`, ID/invariant gates, and the sole `DataRoot` path resolver.
     - `core/capsule`: Dedicated context-engineering package (Context Basis, Local Caching, per-session SQLite `index.db` pointers + FTS5 `trigram`, 32MB/90% sharded JSONL, `> 4K token` eager tool-output externalization, Context Compact, Persistence & Recall).
     - `core/session`: Session lifecycle, standardized single-stream `WittyData` SSE, `session/catalog.db` sidebar cache, 3-turn lazy pagination, and same-session `A → B` model switching.
  3. **Phase 3 — `core/harness` + `core/tool` (Base)**: Router, Basic Tool Use (starts on `Full` mode with `PermissionRouter` struct `AlwaysAsk / Automatic / Full` pre-wired in `core/tool`), Loop Control, Asking, Fallback, Plan/Goal, Self-Pushing.
  4. **Phase 4 — `core/tool` (`sandbox/`, `browser/`, `screen/`)**: Computer Use, Off-Screen Testing, Off-Screen Web-Browsers, Sandbox Control, Permission Control (wired behind Phase 3 `PermissionRouter`), System Memory Safe.
  5. **Phase 5 — Local Memory Sharing (`core/memory`)**: Cross-provider local shared memory (`memory/memory.db`, `journal.jsonl`, self-contained `memory/YYMMDD/mem.xxxx.md` + `asset/`) across all native, BYOK, and ACP engines.
  6. **Phase 6 — Remote Context/Memory & Thin Cloud Services (`core/cloudsync`)**: Session Context Indexing Remote PGV (pgvector), Remote Memory Sync (PGV), Project-Level `MetaId` Remote IO (one-time Project First Init), User Login (WittyCode Users, thin services for remote functions, BYO Git/WebDAV/Drive + official metered cloud storage). Package named `core/cloudsync` to avoid Go stdlib `sync` collisions.
  7. **Phase 7 — `core/fusion` & Fusion Drive**: Multi-model collaboration, seat orchestration, and Bring Your Work Anywhere end-to-end sync.
  8. **Phase 8 — `desktop/` (Wails v3 UI + UX-Reborn)**: Converge `WittyChat` + `WittyCode` into `WittyWorkGo`, replace temporary Electron/Python bridge, and delete `package temp` cleanly.
  - **Hard Scope Rule**: **Phases 1–8 contain ZERO experimental feature implementations** (experimental ideas such as 3-tier Soul/Workspace memory scope isolation & Workspace personas live strictly outside Phases 1–8; see `docs/layout_spec.md`).

## 2. Hard Rules & Non-Negotiable Conventions

1. **Pure-Go Dependency Discipline (`CGO_ENABLED=0`)**:
   - Keep `go.mod` strictly free of third-party dependencies, with **one explicitly approved pure-Go exception**: `modernc.org/sqlite` (starting Phase 2 for SQLite FTS5 indexing & Phase 5 local memory sharing).
   - All Windows/Unix platform helpers (Job Objects, Registry proxy/PATH lookup, DPAPI-free crypto, process groups) must compile cleanly across `windows/amd64`, `darwin/arm64`, and `linux/amd64` with `CGO_ENABLED=0`.
2. **Directory & Package Layout** (see `docs/go_style_guide.md` and `docs/layout_spec.md`):
   - **NEVER** create Go's `internal/` directory; packages live directly under `core/` (`core` base + `core/<domain>/...`), strictly following the Layer 0→4 unidirectional DAG in `docs/layout_spec.md`.
   - All Go packages and `DataRoot` folders use lowercase singular names (`auth`, `cache`, `session`, `project`, `memory`, `log`, `output`, `asset`); plural folders are allowed only for top-level non-build directories (`docs/`, `tests/`).
   - Each package declares its core interfaces, structs, and public entrypoints in `<packageName>.go` (e.g. `core.go`, `provider.go`, `acp.go`, `api.go`).
   - Consolidate white-box unit tests into **one** `<packageName>_test.go` per package (e.g. `core_test.go`, `provider_test.go`, `wire_test.go`, `temp_test.go`, `main_test.go`) rather than scattering many `*_test.go` files.
   - Follow `docs/go_style_guide.md` file header banners and `// region ...` / `//endregion ...` section markers.
3. **Mandatory Bilingual Comments (English Above, Chinese Below)**:
   - Every `struct`, `interface`, `func`, method, package-level `var`, and `const` in `core/...`, `main.go`, and `temp/provider_bridge.go` MUST have **English doc comments on top and Chinese doc comments directly below**.
   - Keep zero missing/monolingual declarations across the codebase.
4. **Legacy `WittyCode` Repo is Strictly Read-Only**:
   - **NEVER** modify tracked files in the sibling legacy Python/Electron checkout (`../WittyCode`).
   - All temporary Electron/Python Strangler-Fig hooks (stdio frame bridge, loopback HTTP callbacks, Python bootstrap hooks, runtime-injected HTML cards) live strictly inside `temp/` so deleting `temp/` removes all legacy scaffolding cleanly.
5. **Security, Crypto & Privacy**:
   - API keys and OAuth tokens are encrypted via `provider.SecretBox` (AES-256-GCM + HKDF-SHA256 + machine/user-bound salt + AAD purpose binding). No legacy DPAPI fallback needed.
   - Claude OAuth is intentionally out of scope (third-party subscription OAuth is unsupported by Anthropic); Claude runs via BYOK API / Bedrock / ACP CLIs.
   - **Never** read, write, or mutate the user's real `%APPDATA%\WittyCode` directory during unit or E2E tests (always isolate in `t.TempDir()`).
   - **Never** add hidden/unsolicited inference probes (`:countTokens`, `:generateContent`) to `TestConnection`: connection tests test connectivity only, and model discovery queries `/models` only.
6. **Provider, WittyData & Storage Architecture Boundaries**:
   - `core/provider` is the **sole** multi-backend adapter (`Switcher`), emitting unified `provider.ModelData` streams so upper layers (`session`, `capsule`, `harness`, `fusion`) never switch on backend-specific payloads.
   - `core/provider/acp` is strictly stateless (zero session store, zero approval policy); interactive permissions/questions delegate upward via `provider.InteractFunc` (defaulting to safe cancellation when `nil`).
   - Unified upper-layer output envelope is **`WittyData`** (standardized single stream, no multi-subscriber pub-sub broker): `Domain WittyDomain` (`uint8`, `0..64`), `Kind WittyKind` (`uint16`, 1,000 slots per domain where `domain == kind/1000`), `Seq uint32`, `Timestamp uint32` (Unix seconds), `SessionID string` (12-char lowercase Base36 `xxxx-xxxx-xxxx`).
     - Domain registry: `0=System`, `1=Model`, `2=Session`, `3=Capsule`, `4=Harness`, `5=Tool`, `6=Memory`, `7=Fusion`, `8=Sync`; commercial/paid domains allocate downward from `64` (`64=Plan`).
   - Cloud `UserID` uses 8-char case-sensitive Base62 (`xxxxxxxx`, `[A-Za-z0-9]`).
   - **Locked `DataRoot` Two-Tier Storage** (full spec in `docs/layout_spec.md`, all singular names, uniform `YYMMDD`, Windows/UNC `MAX_PATH=260` safe, max relative path 48 chars):
     - Root files: `settings.json`, `workspace.json`; 6 top-level directories: `auth/` (local-only secrets), `cache/` (local-only disposable cache), `session/`, `project/`, `memory/`, `log/` (local-only).
     - `session/`: `catalog.db` (local sidebar cache) + `<sid>/index.db` (per-session SQLite pointers + FTS5 `trigram` + nullable `meta_id`, NEVER verbatim text), `<sid>/current_context.jsonl` (neutral active snapshot), `<sid>/context.0001.jsonl` (32MB target, roll at 90% = 28.8MB, 63.9MB hard cap, 64MB read limit). Window activation lazy-loads latest 3 turns (+3 on scroll up).
     - `project/<pid>/`: `meta.json` + `output/YYMMDD/` (`> 4K token` tool outputs eagerly externalized on write).
     - `memory/` (Phase 5, 100% self-contained, zero cross-zone references): `memory.db` (`mid`, `day`, `source_sid` provenance only, FTS5), `journal.jsonl`, `YYMMDD/mem.xxxx.md` (4-char Base36 `mid`) + `YYMMDD/asset/` (independent copied media blobs).
     - Same-session model switch `A → B`: lazy on Send from neutral `current_context.jsonl`; fits B → send directly; exceeds B → B compacts at normal quality (never calls A).

## 3. Repository & CI Notes

- This repository uses **Git SHA-256 object format** (`extensions.objectformat=sha256`).
  - Always use `actions/checkout@v7` (or `>= v6`) in GitHub Actions workflows — `v4`/`v5` fail on SHA-256 remotes.
- Git LFS is configured in `.gitattributes` for binary assets (images, fonts, installers, archives).
- Before pushing:
  ```powershell
  gofmt -w .
  go vet ./...
  $env:CGO_ENABLED="0"; $env:WITTYCODE_OFFLINE="1"; go test -cover -count=1 ./...
  ```
- Language preference: respond concisely in **Chinese**, report only genuinely verified results, and link files with clickable `file:///` paths.
