# Changelog

All notable changes to **WittyWorkGo** are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and releases follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- [P4.2 context management](docs/harness_p42_context.md) with local summary checkpoints, progress, Stop, per-model effective windows and one-time compaction consent when switching models.
- Per-invocation receipts, local runtime logs and the session-side `recall` interface for lines, keywords, diff hunks and paged full reads. The [acceptance report](docs/p42_acceptance_report.md) distinguishes simulated steps from the upcoming tool loop.

- **[P4.1 prompt assembly](docs/harness_p41_prompt.md)** for native API and ACP sessions. The backend builds an eight-part opening block, discovers bound-repository `AGENTS.md` files, supports a separate persona and explicit clearing of global rules, and appends updates when instructions change.
- Content-addressed text attachments, references with collision-safe fences and partial extraction notices. Reuse depends on verified access to the body. The desktop estimates which attachment bodies compaction would evict and asks before starting a summary if the rebuilt input is too large.
- [Native regression matrix](tests/harness_native_test.go) for five routes plus ACP subprocess tests, including effort changes and session recovery. See the [acceptance report](docs/p41_final_fix_report.md) for coverage and limitations.

- **Phase 3.5 — Stabilization, `HotCache`, Layer 1 `core/tool` & `core/safety`, ACP Sub-Agent Sidecar Telemetry & Full-Repo 6D Audit Closure** (`core/tool`, `core/safety`, `core/session`, `core/capsule`, `core/provider/acp`, `desktop/`):
  - Single-track `HotCache` interrupted/failed turn recovery (`session/<sid>/hot_cache.json`) with dual-mode retry ("Retry with attachments" / "Retry text only"), sub-step safe-point `Steer` handoff, and human-readable `session/<sid>/session.json` as the sole session metadata source of truth (decoupled from disposable `session_self.db`, with clean `immutable=1` read-only fallback on legacy WAL DBs).
  - Layer 1 `core/tool` (lossless `golang.org/x/text` multi-encoding detection with full-file re-scoring past 256 KiB, adaptive image/3-frame GIF/ffmpeg media prep, console window guards) and Layer 1 `core/safety` (shell tokenizer & Ask/Auto/Full authorization baseline), plus SecretBox AEAD-sealed `<DataRoot>/auth/permissions.json` & `<DataRoot>/auth/mcp.json`, unified `<DataRoot>/auth/gpt/` OAuth storage, native `core/provider/proxy_*.go`, and sanitized 2 MiB rolling `<DataRoot>/log/` diagnostics.
  - Real ACP sub-agent model & token sidecar telemetry (`core/provider/acp/subagent_log.go` + `stream_decode.go` + v2 `cache/acp_sessions.json` persistence with linked 512-entry eviction and UNC/symlink/TOCTOU fail-closed allowlists), exact `TokenLedger` L1-vs-subagent conservation (`SubInput`/`SubOutput`/`SubCached`/`SubCacheWrite`), ACP effort/tier variant display normalization (`Gemini Helium`, `SWE-2.1`), 16 canonical AI-tan avatars, active streaming/thinking tail indicators, and nested Escape overlay isolation.
  - Major modularization & `React.lazy` code-splitting (`SettingsModal.tsx` -> 13 modular tabs, modular `desktop/service/*`, `core/session/*`, `desktop/ui/bridge/*`, `desktop/ui/src/hooks/*`), plus 5-item P0 integrity & security remediation (`docs/p35_integrity_fix.md`: `ImagePart` disk deduplication + 4-stage oversize degrade, FIFO Steer queue + Stop draft return via `composerDraftStore.ts`, shared default project `<DataRoot>/workspace/default/` + `FullAccessUnlockModal` first-use unlock, ACP per-turn `toolCallId` real command approval, and strict SSE EOF + `IncompleteReason` badges), verified across all 7 strict gates, 38 frontend bridge unit tests, and 18 pure-Go test packages.
- **Phase 3 — Native Wails v3 Desktop Shell, Live Go Services & UX Base** (`desktop/`, `desktop/service`, `desktop/aaf`, `desktop/devapi`, `desktop/ui`, `scripts/`):
  - Pure-Go `CGO_ENABLED=0` Windows Wails v3.1.0 shell isolated solely in `desktop/launch_windows.go`, with embedded Windows PE icon (`scripts/gen_winres.go`), native `ITaskbarList3` red numeric taskbar notification badge, docked `WS_CHILD` in-pane WebView2 browser, and multi-monitor-safe window geometry + split-pane (`leftWidth`/`rightWidth`/`rightOpen`) persistence.
  - 5 strongly-typed Go BFF services (`Window`, `Settings`, `Provider`, `Session`, `Workspace`) + standalone external **AAF (Agent Avatar Framework)** companion bridge (`desktop/aaf`) + opt-in loopback `--desktop-api` dev server (`desktop/devapi`).
  - Self-contained React 19 + TypeScript + CodeMirror 6 frontend under `desktop/ui/` with Standard/Pro modes, basic code autocomplete, 9 community highlight styles & custom multi-extension language rules (`Coding` settings page), live provider reachability probing & offline/Fusion send guards, click-to-add BYOK model discovery, in-place BYOK provider editing, genuine per-model multi-select `reasoningEfforts`, and dedicated Tool Execution Permission approval cards.
  - 7-gate automated verification (`scripts/verify_gates.ps1`, `scripts/audit_repo.go`) and auto-cleaning native desktop builder (`scripts/build_desktop.ps1`).
- **Phase 2 — Kernel, Context Capsule & Session Runtime** (`core`, `core/capsule`, `core/session`):
  - Pure-stdlib Layer 0 `package core`: `WittyDomain` (`0..8`, `64=Plan`), `WittyKind`, `DataWitty` compact event envelope, atomic `DataSequence`, NTFS-safe Base36/Base62 ID codecs (`SessionID`, `ProjectID`, `WorkspaceID`, `MemoryID`, `UserID`), sole `DataLocal` path resolver (44-char worst-case relative path), and strongly typed `Settings` / `WorkspaceDocument` / `ProjectMeta` atomic IO.
  - Layer 1 `package core/capsule` (backed by pure-Go `modernc.org/sqlite`): 0-based `context.XXXX.jsonl` shards (8 MiB target / 90% roll / 15.9 MiB hard cap / 16 MiB read gate), 4 MiB UTF-8-safe tool output cap, receipt-preserving `PruneToolOutputs`, PostgreSQL + pgvector (PGV) 1:1 compatible `session_self.db` with FTS5 `trigram` + short-query fallback and `RebuildIndex`, `current_context.jsonl` + 3-turn `current_window.jsonl` + lazy pagination, `MaskOldToolResults`, injectable `Summarizer` compaction, and budget-gated `Recall`.
  - Layer 2 `package core/session`: `Manager` + single-slot `Session` runtime state machine, cross-model cumulative `TokenLedger`, PGV-compatible global sidebar `session/index.db` + `RebuildCatalog`, single-stream `DataWitty` SSE (`StreamBridge` + `EncodeSSE`), lazy same-session `A → B` model switching (direct send or Model-B normal-quality compaction), and optional 5-hook `SyncDriver` contract for Phase 8 `core/cloud`.
- **Multi-Surface Localization (`core/locale`)**:
  - Standalone Layer 0 stdlib-only localization router dispatched by `Surface` index (`SurfaceCLI = 0`, `SurfaceDesktop = 1`) with `//go:embed` single-source Markdown catalogs (`en-US` canonical base & default startup language, `zh-CN`), CI parity gate, and structured `*locale.Error`.
  - Temporary Interface Settings panel injected in `temp/` supporting live language switching, color scheme, UI/code fonts, font size, and zoom scale persisted in `settings.json`.
- **Phase 1 — Unified Multi-Provider Core (`core/provider`)**:
  - Pure-stdlib `Switcher`, unified `ModelData` stream, `SecretBox` (`AES-256-GCM` + `HKDF-SHA256`), online public model spec sync, 5 wire codecs (`responses`, `chat`, `anthropic`, `bedrock`, `gemini`), `api` BYOK store, `gpt` OAuth PKCE, `grok` device-code OAuth, and `acp` CLI host (`agy`, `devin`, `droid`).
- **Repository & CI Infrastructure**:
  - GitHub Actions `Go CI` running `gofmt`, `go vet`, `go mod verify`, Ubuntu (`-race`) + Windows tests, and 6-platform `CGO_ENABLED=0` cross-builds on `dev` and `main`.
  - Repository documentation (`README.md`, `README.zh-CN.md`, `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, `NOTICE`, PR & Issue templates).

### Changed

- Removed the `maskAt` percentage. The 4,096-token content limit is independent of the model window. Rolling summaries carry prior results forward, and native usage accounting counts cached inputs once.

- **Breaking change for [Retry callers](docs/desktop_design.md#retry-client-migration).** Supply the pending turn ID with every retry. A forced retry requires the matching single-use confirmation version. Refresh the pending view after reopening the session.
- Reasoning effort can change independently of the selected model. The sidebar, session header and next request agree even after an upstream failure or an index rebuild.

- Adopted **`Apache 2.0-NC` (No Claude)** license, physically removed native Anthropic Messages and AWS Bedrock wire adapters (retaining 3 core wire codecs: `responses`, `chat`, `gemini`), and consolidated canonical desktop localization catalogs into `desktop/ui/locale/{en-US,zh-CN}.md`.
- Reordered 8-phase deployment roadmap to bring Phase 3 Wails v3 native desktop base forward, freeze `temp/` after Phase 1, complete pure-local parity and delete `package temp` at the end of Phase 7 (`core/fusion`), and deliver pluggable `core/cloud` sync client + UX-Reborn release in Phase 8.

### Fixed

- A rejected submission can be recovered independently of an earlier failed turn and a newer draft. Text-only retry now removes attachment and reference labels from the displayed message.
- ACP Send and Steer account for attachment bodies that compaction would evict. A rejected oversized submission no longer triggers a summary before confirmation.
- PDF extraction handles the single- and double-quote text operators. Retry validates legacy PDF bodies before sending them or recording them for reuse.
