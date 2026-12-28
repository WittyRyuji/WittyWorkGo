# WittyWorkGo — Engineering Guideline

> Authoritative project engineering standards for `module wittycode` (Go `1.27`, `CGO_ENABLED=0`).  
> Read alongside `docs/layout_spec.md` (locked storage & DAG), `docs/go_style_guide.md` (Go coding details), and `docs/HANDOFF.md` (active phase status).

---

## 1. Scope & Migration Discipline

- **Goal**: Rebuild `WittyCode` in pure Go and converge it with `WittyChat` into `WittyWorkGo` (Go core + CLI + Phase 3–8 Wails v3 desktop app) via an 8-phase Strangler-Fig migration (Phases 1–7 complete pure-local parity; Phase 8 optional cloud sync & release).
- **Zero Experimental Features in Phases 1–8**: Experimental explorations (3-tier Soul/Workspace memory scope isolation, PGV-dependent $Q/K/\text{Warm}$ online quality evolution, Weekly Dreaming procedural skills, `HyperMemory`, and `WittyFabric` personal domain experts) stay parked strictly outside Phases 1–8 in `docs/layout_spec.md` Appendix.
- **Strangler-Fig Isolation & Freeze (`temp/`)**: Keep all temporary Electron/Python bridge hooks strictly inside `package temp`. **`temp/` is frozen after Phase 1** (no new legacy UI patches; Phases 3–8 build all UI natively in Wails v3 `desktop/`), retained only as a legacy fallback/parity reference until `package temp` is cleanly deleted at the end of Phase 7. Avoid modifying tracked files in the sibling legacy checkout (`../WittyCode`); discuss with Ryuji first if an unavoidable edge case arises.

---

## 2. Pure-Go Dependency Discipline (`CGO_ENABLED=0`)

- Keep `go.mod` strictly free of unapproved third-party dependencies. Only the following **four pure-Go modules** are approved across Phases 1–8:
  1. **`modernc.org/sqlite`** (Phase 2+, active — SQLite FTS5 `trigram` indexing & Phase 6 local memory sharing).
  2. **`github.com/wailsapp/wails/v3`** (Phase 3+, active — Windows native desktop shell, strictly isolated behind `//go:build windows && desktop` in a single file `desktop/launch_windows.go`).
  3. **`golang.org/x/text`** (Phase 3.5+, active — Layer 1 `core/tool/encoding.go` for BOM/header/multi-charset detection and lossless encoding round-trip).
  4. **`golang.org/x/crypto`** (**Planned in Phase 5**, not imported until Phase 5 — Layer 1 `core/safety/passphrase.go` for optional Argon2id Master Passphrase key derivation).
- All OS-specific helpers (Windows Job Objects, Registry proxy/PATH lookup, Linux Landlock LSM, process groups, sandbox guards) must cross-compile cleanly on `windows`, `darwin`, and `linux` (`amd64` & `arm64`) with `CGO_ENABLED=0` via `*_windows.go` / `*_darwin.go` / `*_linux.go` / `*_unix.go` build-tag files.

---

## 3. Directory, File & Identifier Naming

Full rules live in `docs/go_style_guide.md` and `docs/layout_spec.md`:
- **No `internal/`**: Packages live directly under `core/` (`core` base + `core/<domain>/...`), strictly obeying the Layer 0→4 unidirectional DAG (zero import cycles; `core/cloud` has zero dependency on `core/provider`, `core/safety`, `core/fusion`, or `core/memory`; `core/session` and `core/capsule` never import `core/memory`).
- **Single Lowercase Singular Names**: All Go packages (`core`, `locale`, `provider`, `capsule`, `session`, `harness`, `safety`, `sandbox`, `tool`, `browser`, `screen`, `memory`, `cloud`, `fusion`, `desktop`) and `DataLocal` folders (`auth`, `cache`, `session`, `project`, `memory`, `log`, `asset`) use single lowercase singular English words. Plural folders exist only at repo root for non-build directories (`docs/`, `tests/`, `scripts/`).
- **Permanent Cache Protection Rule**: Inside `<DataRoot>/cache/`, the three user-asset/extension subdirectories **`cache/wallpaper/`**, **`cache/avatar/`**, and **`cache/skill/`** are permanently exempt from any automatic storage cleanup (`StorageAutoclean`).
- **`.h`-Style Header + Consolidated Test**: Keep `<packageName>.go` crisp for core interfaces, domain constants, and sentinel errors, paired with one consolidated `<packageName>_test.go` per package using `// region ...` / `//endregion` sections.
- **No `<packageName>_` Stutter**: Name files concisely in `snake_case.go` without repeating the parent package name (`capsule/shard.go`, `capsule/history.go`, `session/stream.go`, `tool/encoding.go`, `cloud/qos.go` — never `capsule_shard.go`). Use `<submodule>_<role>.go` when clustering multi-file sub-modules inside a package (`core/data_local.go`, `core/data_witty.go`, `core/id_codec.go`, `acp/locate_windows.go`, `acp/locate_unix.go`).
- **Frontend & Asset Isolation (`desktop/ui/`)**: Keep ALL React/Vite/TypeScript sources, configs (`package.json`, `tsconfig.json`, `vite.config.ts`, `index.html`), dependencies (`node_modules/`), and categorized static media (`asset/{icon,image,sound}/`) strictly inside `desktop/ui/`. Never place `public/`, `dist/`, `node_modules/`, or loose assets at `desktop/` root.
- **Zero Backward-Compat Shims & Clean Migration**: Never keep deprecated asset/config path shims (e.g. `assets/sound/`, root `./iris_*.png`, `DataLocal/skills`, `<DataRoot>/bin`). Migrate cleanly in one pass and lock the retired paths into `scripts/audit_repo.go`.
- **Auto-Clean Temporary Build Artifacts (`desktop/ui/dist/`)**: `desktop/ui/dist/` is strictly ephemeral for `//go:embed all:ui/dist`. Always build native desktop binaries via `scripts/build_desktop.ps1`, which unconditionally removes `desktop/ui/dist/` in `finally`. Leaving `desktop/ui/dist/` behind fails `scripts/verify_gates.ps1`.
- **Constructors & Value-Type Operations**: Align primary structs with their file (`data_local.go` → `DataLocal`, `data_witty.go` → `DataWitty`), use `New<Type>` for constructors, and `<Type><Action>` for package-level validation/parsing/conversion helpers (`DataWittyValidate`, `SessionIDParse`, `SessionIDValidate`, `WittyKindToDomain`). All `*Validate` functions uniformly return `error`.
- **Strong Typing**: Never pass `map[string]any` across core or Wails IPC boundaries; decode external JSON into concrete structs immediately at the boundary.

---

## 4. Mandatory Bilingual Comments (English Above, Chinese Below)

- Every `struct`, `interface`, `func`, method, package-level `var`, and `const` in `core/...`, `desktop/...`, `main.go`, `scripts/audit_repo.go`, and `temp/provider_bridge.go` must carry **English doc comments on top and Chinese doc comments directly below**.
- Maintain **zero** missing or monolingual declarations across the codebase (enforced automatically by `scripts/verify_gates.ps1` -> `scripts/audit_repo.go`).

---

## 5. Localization (`core/locale` Engine + Surface-Owned Catalogs)

- **No Hardcoded User-Facing Copy**: All user-facing UI labels, status messages, CLI output, and user-facing error texts must go through `core/locale` (`Router` + `Surface` index enum: `SurfaceCLI = 0`, `SurfaceDesktop = 1`, extensible for future frontends) using Markdown catalog keys (`core/locale/cli/<lang>.md` for CLI; `desktop/ui/locale/<lang>.md` as the single source of truth for Desktop, bundled statically by Vite `?raw` in `desktop/ui/bridge/locale.ts` and mounted by Go `desktop.NewLocaleRouter` via `Router.MountSurfaceFS`), never hardcoded natural-language literals or duplicated frontend/backend tables.
- **Language-Neutral Internals vs. Localized Boundaries**: Low-level packages (`core/provider`, storage/transport internals) remain language-neutral and return structured or sentinel errors for stable English diagnostics in logs; boundary layers return `*locale.Error` or format output via `Router.Text(surface, key, args...)` / `Router.FormatError(err)`.
- **Catalog Parity & Literal Key AST Gate**: Within each surface directory (`core/locale/cli` and `desktop/ui/locale`), every `<lang>.md` catalog must match `en-US.md` in exact key set and `{arg}` placeholder set (`core/locale/locale_test.go`), and every literal `locale.NewError(surface, "key", ...)` call in Go plus every literal `t(lang, "key")` call in TSX is verified by `scripts/audit_repo.go`.

---

## 6. Security, Crypto & Privacy Boundaries (`core/safety` & `core/sandbox`)

- **Zero Telemetry & Outbound Egress Gate (`core/safety`, Phase 5)**:
  - Ship **zero** telemetry, analytics, or silent background probes. Cold start emits zero unsolicited network packets.
  - First-launch network mode supports `Personal` (public convenience fetches such as `openrouter.ai` model specs run lazily only when opening Providers settings past TTL) and `Strict / Offline` (blocks all public convenience endpoints, enforces an explicit outbound domain allowlist, and relies on embedded `model_specs.json` + manual BYOK `contextWindow` override).
- **Credentials & User-Selected Master Passphrase (`SecretBox` + Phase 5 `core/safety`)**:
  - Use one **open, 100% pure-Go cross-platform** envelope encryption model across Windows, macOS, and Rocky Linux 9.x: a randomly generated 256-bit `MasterKey` (DEK) seals API keys, OAuth tokens, MCP `env`/`headers` (`auth/mcp.json`), and persistent authorizations (`auth/permissions.json`) via `SecretBox` (AES-256-GCM + HKDF-SHA256 + AAD purpose binding).
  - **No legacy DPAPI fallback and no OS-proprietary DPAPI/Keychain dependency**: avoid platform-fragmented black-box keychains (macOS re-signing prompt storms, headless Linux D-Bus failures, and OS-account migration lockouts).
  - **First-Launch Explicit User Choice (Phase 5, switchable anytime in Settings by re-wrapping only `master.key`)**:
    - **Standard Passwordless Mode (default)**: wraps `auth/master.key` with local host/user/path fingerprint HKDF (`0600` permissions) — protects against single-file leaks, cross-machine accidental copy, and non-owner reads, complemented by Phase 5 `core/sandbox` denying spawned child processes read access to `<DataRoot>/auth/`.
    - **Optional Master Passphrase Mode (Phase 5, Argon2id)**: wraps `auth/master.key` via `golang.org/x/crypto/argon2` KEK with in-memory key zeroization on lock/exit and a configurable **TTL exemption window** — protects against offline full-disk theft and locked-state credential stealers, with passphrase strength guidance and an explicit notice that lost passphrases have no cloud recovery.
- **No Native Anthropic / Claude Support (`Apache 2.0-NC`)**: WittyWorkGo adopts the `Apache 2.0-NC` (No Claude) license and does not maintain native Anthropic Messages (`anthropic.go`), AWS Bedrock Anthropic (`bedrock.go`), or Claude OAuth adapters. Core wire protocols are strictly OpenAI Responses, OpenAI Chat Completions, and Google Gemini REST/SSE.
- **Bidirectional Scrubbing & Stateless Incremental Edit (Phase 4/5)**:
  - **Inbound**: Strip hidden prompt-injection Unicode tag/Bidi control characters and forged tool/system boundary tags from external file, web, and MCP outputs before LLM ingestion.
  - **Outbound & Write-Back**: Block high-risk secret files (`.env*`, `*.pem`, `*id_rsa*`) by default and mask detected secret tokens (`[REDACTED_SECRET]`). Pair stateless read-time masking with line-range / single-line `old_part -> new_part` incremental `edit` (never column-offset counting), and reject any file write that would clobber real on-disk secret lines with literal mask tokens.
- **AST Command Authorization & Config SHA-256 Pinning (Phase 5)**:
  - Built-in file and Git operations execute via parameterized Go APIs (never `sh -c` or `cmd.exe /c`).
  - Free-form Shell commands in `Automatic` mode undergo lexical/AST decomposition; compound/redirected/unlisted nodes fall back to `AlwaysAsk`, and user-approved persistent rules are sealed in `auth/permissions.json` matched per AST simple-command node.
  - Pin SHA-256 hashes of approved MCP tool schemas (`auth/mcp.json`) and repo-bundled executable configs/hooks/skills, prompting user Diff confirmation on mutation (avoiding intrusive global Workspace Trust popups for ordinary code browsing/editing).
- **Test Isolation & Zero Hidden Inference Probes**:
  - Always isolate filesystem state inside `t.TempDir()` with `WITTYCODE_OFFLINE=1` — never touch the user's real `%APPDATA%\WittyCode` directory during unit or E2E tests.
  - `TestConnection` tests connectivity only (`GET /models` or equivalent); model discovery queries `/models` only — never send unsolicited `:countTokens` or `:generateContent` inference probes.
- **Provider & ACP Boundaries**:
  - `core/provider` owns protocol encoding and sends a unified `ModelData` stream upstream. The ACP host may retain local resume metadata, delivery digests and sidecar state. Session owns the transcript and retry identity. Route approvals through `provider.InteractFunc` and cancel safely if it is absent. See [the provider contract](provider_design.md).
  - Keep retry identity and confirmation inside the session and desktop layers. Use a pending ID from a real failure in positive tests. Verify the reason for rejection in negative tests, especially when exercising expired confirmations or unavailable attachments.

---

## 7. Git, LFS & Pre-Push Verification

- **Git SHA-256 Object Format**: This repository uses `extensions.objectformat=sha256`. Always use `actions/checkout@v7` (or `>= v6`) in GitHub Actions workflows (`v4`/`v5` fail on SHA-256 remotes).
- **Git LFS**: Configured in `.gitattributes` for binary assets (images, fonts, installers, archives).
- **Branch & Worktree Workflow**:
  - Keep `main` clean and green; build new phases/features on `dev` or feature branches using `git worktree` when isolating edits, and remove/prune temporary worktrees once merged.
  - Never commit, push, or force-push without explicit confirmation from Ryuji.
- **Required Checks Before Pushing (Single Strict Gate Command)**:
  ```powershell
  # Runs all 7 strict gates: gofmt, go vet, AST comments + DAG + Wails isolation + zero legacy shims
  # + asset taxonomy + no stale ui/dist + locale parity, frozen temp/, tsc --noEmit, full tests, 6-OS cross-compile
  powershell -ExecutionPolicy Bypass -File scripts/verify_gates.ps1

  # Build native Windows Wails v3 exe (auto-runs gates, builds temporary ui/dist, auto-cleans ui/dist in finally)
  powershell -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -Out "$env:TEMP\wittyworkgo.exe"
  ```
