# WittyWorkGo — Engineering Guideline

> Authoritative project engineering standards for `module wittycode` (Go `1.27`, `CGO_ENABLED=0`).  
> Read alongside `docs/layout_spec.md` (locked storage & DAG), `docs/go_style_guide.md` (Go coding details), and `docs/HANDOFF.md` (active phase status).

---

## 1. Scope & Migration Discipline

- **Goal**: Rebuild `WittyCode` in pure Go and converge it with `WittyChat` into `WittyWorkGo` (Go core + CLI + Phase 3–8 Wails v3 desktop app) via an 8-phase Strangler-Fig migration (Phases 1–7 complete pure-local parity; Phase 8 optional cloud sync & release).
- **Zero Experimental Features in Phases 1–8**: Experimental explorations (such as 3-tier Soul/Workspace memory scope isolation and Workspace personas) stay parked outside Phases 1–8 in `docs/layout_spec.md` Appendix.
- **Strangler-Fig Isolation & Freeze (`temp/`)**: Keep all temporary Electron/Python bridge hooks strictly inside `package temp`. **`temp/` is frozen after Phase 1** (no new legacy UI patches; Phases 3–8 build all UI natively in Wails v3 `desktop/`), retained only as a legacy fallback/parity reference until `package temp` is cleanly deleted at the end of Phase 7. Avoid modifying tracked files in the sibling legacy checkout (`../WittyCode`); discuss with Ryuji first if an unavoidable edge case arises.

---

## 2. Pure-Go Dependency Discipline (`CGO_ENABLED=0`)

- Keep `go.mod` strictly free of third-party dependencies, with **one explicitly approved pure-Go exception**: **`modernc.org/sqlite`** (starting Phase 2 for SQLite FTS5 `trigram` indexing & Phase 6 local memory sharing).
- All OS-specific helpers (Windows Job Objects, Registry proxy/PATH lookup, process groups, sandbox guards) must cross-compile cleanly on `windows/amd64`, `darwin/arm64`, and `linux/amd64` with `CGO_ENABLED=0` via `*_windows.go` / `*_darwin.go` / `*_linux.go` / `*_unix.go` build-tag files.

---

## 3. Directory, File & Identifier Naming

Full rules live in `docs/go_style_guide.md` and `docs/layout_spec.md`:
- **No `internal/`**: Packages live directly under `core/` (`core` base + `core/<domain>/...`), strictly obeying the Layer 0→4 unidirectional DAG (zero import cycles; `core/cloud` has zero dependency on `core/provider`, `core/fusion`, or `core/memory`).
- **Single Lowercase Singular Names**: All Go packages (`core`, `locale`, `provider`, `capsule`, `session`, `harness`, `sandbox`, `tool`, `browser`, `screen`, `memory`, `cloud`, `fusion`, `desktop`) and `DataLocal` folders (`auth`, `cache`, `session`, `project`, `memory`, `log`, `asset`) use single lowercase singular English words. Plural folders exist only at repo root for non-build directories (`docs/`, `tests/`).
- **`.h`-Style Header + Consolidated Test**: Keep `<packageName>.go` crisp for core interfaces, domain constants, and sentinel errors, paired with one consolidated `<packageName>_test.go` per package using `// region ...` / `//endregion` sections.
- **No `<packageName>_` Stutter**: Name files concisely in `snake_case.go` without repeating the parent package name (`capsule/shard.go`, `capsule/history.go`, `session/stream.go`, `cloud/qos.go` — never `capsule_shard.go`). Use `<submodule>_<role>.go` when clustering multi-file sub-modules inside a package (`core/data_local.go`, `core/data_witty.go`, `core/id_codec.go`, `acp/locate_windows.go`, `acp/locate_unix.go`).
- **Frontend & Asset Isolation (`desktop/ui/`)**: Keep ALL React/Vite/TypeScript sources, configs (`package.json`, `tsconfig.json`, `vite.config.ts`, `index.html`), dependencies (`node_modules/`), and categorized static media (`asset/{icon,image,sound}/`) strictly inside `desktop/ui/`. Never place `public/`, `dist/`, `node_modules/`, or loose assets at `desktop/` root.
- **Zero Backward-Compat Shims & Clean Migration**: Never keep deprecated asset/config path shims (e.g. `assets/sound/`, root `./iris_*.png`, `DataLocal/skills`). Migrate cleanly in one pass and lock the retired paths into `scripts/audit_repo.go`.
- **Auto-Clean Temporary Build Artifacts (`desktop/ui/dist/`)**: `desktop/ui/dist/` is strictly ephemeral for `//go:embed all:ui/dist`. Always build native desktop binaries via `scripts/build_desktop.ps1`, which unconditionally removes `desktop/ui/dist/` in `finally`. Leaving `desktop/ui/dist/` behind fails `scripts/verify_gates.ps1`.
- **Constructors & Value-Type Operations**: Align primary structs with their file (`data_local.go` → `DataLocal`, `data_witty.go` → `DataWitty`), use `New<Type>` for constructors, and `<Type><Action>` for package-level validation/parsing/conversion helpers (`DataWittyValidate`, `SessionIDParse`, `SessionIDValidate`, `WittyKindToDomain`). All `*Validate` functions uniformly return `error`.
- **Strong Typing**: Never pass `map[string]any` across core boundaries; decode external JSON into concrete structs immediately at the boundary.

---

## 4. Mandatory Bilingual Comments (English Above, Chinese Below)

- Every `struct`, `interface`, `func`, method, package-level `var`, and `const` in `core/...`, `desktop/...`, `main.go`, `scripts/audit_repo.go`, and `temp/provider_bridge.go` must carry **English doc comments on top and Chinese doc comments directly below**.
- Maintain **zero** missing or monolingual declarations across the codebase (enforced automatically by `scripts/verify_gates.ps1` -> `scripts/audit_repo.go`).

---

## 5. Localization (`core/locale`)

- **No Hardcoded User-Facing Copy**: All user-facing UI labels, status messages, CLI output, and user-facing error texts must go through `core/locale` (`Router` + `Surface` index enum: `SurfaceCLI = 0`, `SurfaceDesktop = 1`, extensible for future frontends) using Markdown catalog keys (`core/locale/<surface>/<lang>.md`), never hardcoded natural-language literals.
- **Language-Neutral Internals vs. Localized Boundaries**: Low-level packages (`core/provider`, storage/transport internals) remain language-neutral and return structured or sentinel errors for stable English diagnostics in logs; boundary layers return `*locale.Error` or format output via `Router.Text(surface, key, args...)` / `Router.FormatError(err)`.
- **Catalog Parity Gate**: Within each surface directory, every `<lang>.md` catalog must match `en-US.md` in exact key set and `{arg}` placeholder set (enforced by `core/locale/locale_test.go`).

---

## 6. Security, Crypto & Privacy Boundaries

- **Credentials**: Encrypt API keys and OAuth tokens via `SecretBox` (AES-256-GCM + HKDF-SHA256 + machine/user-bound salt + AAD purpose binding). No legacy DPAPI fallback.
- **Claude OAuth Out of Scope**: Third-party subscription OAuth is unsupported by Anthropic; Claude runs via BYOK API / Bedrock / ACP CLIs.
- **Test Isolation**: Always isolate filesystem state inside `t.TempDir()` — avoid touching the user's real `%APPDATA%\WittyCode` directory during unit or E2E tests.
- **No Hidden Inference Probes**: `TestConnection` tests connectivity only (`GET /models` or equivalent); model discovery queries `/models` only — never send unsolicited `:countTokens` or `:generateContent` probes.
- **Provider & ACP Boundaries**: `core/provider` is the sole multi-backend adapter (`Switcher` + unified `ModelData`); `core/provider/acp` stays strictly stateless (interactive approvals delegate upward via `provider.InteractFunc`, defaulting to safe cancellation when `nil`).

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
