# WittyWorkGo — Agent & Developer Guide

> This file is automatically discovered by Antigravity and other coding agents across machines.
> Read `docs/HANDOFF.md` for current migration status, solved pitfalls, and the active next phase.

## 1. Mission & Migration Architecture

- **Goal**: Rebuild `WittyCode` in pure Go (`module wittycode`) and converge it with `WittyChat` into `WittyWorkGo` (Go core + CLI + future Wails v3 desktop UI).
- **Strangler-Fig Migration Order** (strictly one layer at a time, design + mindmap approved before coding, solid & complete before moving on):
  1. **Phase 1 — `core/provider`** — **DONE** (unified `ModelData` stream, `Switcher`, `SecretBox`, `wire`, `api`, `gpt`, `grok`, stateless `acp`, plus temporary Electron/Python bridge in `temp/`).
  2. **Phase 2 — `core/session` (Session Core)** — **NEXT**: Session SSE, Context Local Caching, Indexing Local SQLite, Context Compact, Context Persistence, Context Basis.
  3. **Phase 3 — `core/harness` (Harness Core)**: Router, Basic Tool Use, Loop Control, Asking, Fallback, Plan/Goal, Self-Pushing.
  4. **Phase 4 — Tool & Sandbox**: Computer Use, Off-Screen Testing, Off-Screen Web-Browsers, Sandbox Control, Permission Control, System Memory Safe.
  5. **Phase 5 — Local Memory Sharing (`core/memory`)**: Cross-provider local shared memory (SQLite) across all native, BYOK, and ACP engines.
  6. **Phase 6 — Remote Context/Memory & Thin Cloud Services (`core/sync`)**: Session Context Indexing Remote PGV (pgvector), Remote Memory Sync (PGV), Project-Level `MetaId` Remote IO, User Login (WittyCode Users, thin services for remote functions, BYO Git/WebDAV/Drive + official metered cloud storage).
  7. **Phase 7 — `core/fusion` & Fusion Drive**: Multi-model collaboration, seat orchestration, and Bring Your Work Anywhere end-to-end sync.
  8. **Phase 8 — Wails v3 UI + UX-Reborn**: Converge `WittyChat` + `WittyCode` into `WittyWorkGo`, replace temporary Electron/Python bridge, and delete `package temp` cleanly.

## 2. Hard Rules & Non-Negotiable Conventions

1. **Zero External Dependencies (`CGO_ENABLED=0`)**:
   - Keep `go.mod` strictly free of third-party dependencies unless explicitly approved by Ryuji.
   - All Windows/Unix platform helpers (Job Objects, Registry proxy/PATH lookup, DPAPI-free crypto, process groups) must compile cleanly across `windows/amd64`, `darwin/arm64`, and `linux/amd64` with `CGO_ENABLED=0`.
2. **Directory & Package Layout** (see `docs/go_style_guide.md`):
   - **NEVER** create Go's `internal/` directory; packages live directly under `core/<domain>/...`.
   - Each package declares its core interfaces, structs, and public entrypoints in `<packageName>.go` (e.g. `provider.go`, `acp.go`, `api.go`).
   - Consolidate white-box unit tests into **one** `<packageName>_test.go` per package (e.g. `provider_test.go`, `wire_test.go`, `temp_test.go`, `main_test.go`) rather than scattering many `*_test.go` files.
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
6. **Provider Architecture Boundaries**:
   - `core/provider` is the **sole** multi-backend adapter (`Switcher`), emitting unified `provider.ModelData` streams so upper layers (`harness`, `fusion`, `session`) never switch on backend-specific payloads.
   - `core/provider/acp` is strictly stateless (zero session store, zero approval policy); interactive permissions/questions delegate upward via `provider.InteractFunc` (defaulting to safe cancellation when `nil`).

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
