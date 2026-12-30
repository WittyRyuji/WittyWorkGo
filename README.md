# WittyWorkGo

English | [简体中文](README.zh-CN.md)

[![Go CI](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/Go-1.27%20%C2%B7%20CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache--2.0--NC-blue.svg)](LICENSE)

**WittyWorkGo** is the pure-Go rebuild of **WittyCode**, converging `WittyCode` (coding agent & multi-model Fusion) and `WittyChat` (everyday multi-provider chat) into a single cross-platform binary (`Windows`, `macOS`, `Linux`) with a native Wails v3 desktop app.

> **Alpha · P4.4 complete on `dev`.** Phases 1–3.5 and P4.1–P4.4 are implemented. [Turn execution and recovery](docs/harness_p44_loop.md) and [desktop streaming](docs/desktop_design.md#p44-delivery) have passed acceptance. Phase 4 continues with P4.5, which will register the seven production tools.

---

## Core Architecture Highlights

- **Pure Go (`CGO_ENABLED=0`)**: Compiles statically for `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`, and `linux/{amd64,arm64}` with zero C compiler dependency; approved pure-Go dependencies are strictly scoped (`modernc.org/sqlite` for SQLite FTS5 `trigram`, `golang.org/x/text` for lossless multi-encoding detection/round-trip, and `github.com/wailsapp/wails/v3 v3.1.0` isolated exclusively to `desktop/launch_windows.go`).
- **Native Wails v3 Desktop Shell, Live Services & Stabilization (`desktop/`, `core/tool`, `core/safety`)**:
  - 5 strongly-typed pure-Go services (`Window`, `Settings`, `Provider`, `Session`, `Workspace`) + standalone external **AAF (Agent Avatar Framework)** companion (`desktop/aaf`), sanitized 2 MiB rolling `<DataRoot>/log/` diagnostics, plus opt-in loopback `--desktop-api` bridge (`desktop/devapi`) with per-launch Bearer token auth for Vite HMR debugging.
  - Self-contained React 19 + TypeScript + Tailwind + CodeMirror 6 frontend under `desktop/ui/` with `React.lazy` code-splitting, Standard & Pro workspaces, basic code autocomplete, 9 community highlight styles, custom multi-extension language rules (`Coding` settings), modular 13-page Settings, live provider reachability probing & Fusion fallback, click-to-add BYOK model discovery with per-model multi-select `reasoningEfforts`, 16 canonical AI-tan avatars, real ACP sub-agent sidecar model & token telemetry (with exact L1-vs-subagent `TokenLedger` conservation), embedded Windows PE icon & `ITaskbarList3` red notification badge, and multi-monitor-safe window geometry + split-pane layout persistence.
- **Unified Multi-Provider Engine (`core/provider`)**:
  - 3 pure-stdlib wire codecs: **OpenAI Responses**, **Generic Chat Completions**, and **Google Gemini Native REST/SSE**.
  - BYOK API (`api`), ChatGPT Plan OAuth PKCE (`gpt`), xAI Grok device OAuth (`grok`), and an ACP CLI host with local resume metadata (`acp` for Antigravity, Devin and Factory).
  - Cross-platform `SecretBox` credential encryption (`AES-256-GCM` + `HKDF-SHA256` with machine/user-bound key & AAD binding).
- **Multi-Surface Localization (`core/locale`)**:
  - The CLI uses `core/locale/cli/`. The desktop embeds `desktop/ui/locale/` in both Go and Vite.
  - Routed by `Surface` index (`SurfaceCLI = 0`, `SurfaceDesktop = 1`, extensible for future frontends) with `en-US` as canonical base and default startup language.
- **Capsule & Session Storage (`core`, `core/capsule`, `core/session`)**:
  - Transcript shards roll at 90% of 8 MiB, with a 15.9 MiB record ceiling and a 16 MiB read limit. The legacy 4 MiB limit on stored tool outputs applies separately from the local execution log.
  - `session/<sid>/session.json` owns session metadata. The root-scoped `session_self.db` indexes shard locations, tool calls and searchable history. The sidebar uses `session/index.db`.
  - The root keeps three UI turns in `current_sse_ui.jsonl`. Persistent children use the same history index and load their own turns on demand. Step markers protect completed work across restarts. Model choice and reasoning effort survive index rebuilds. Usage follows the model that actually ran.
- **Prompt assembly and recovery (`core/harness`, P4.1)**
  - The backend assembles repository rules, personal preferences, attachments and references. It checks the input budget before Send, Steer or Retry can trigger a summary.
  - If a new message is rejected before it starts, you can recover it without resending the previous turn or overwriting a newer draft. [Retry clients](docs/desktop_design.md#retry-client-migration) must supply `pendingTurnId`. An oversized retry also requires the matching one-use `retryVersion`.
- **Long sessions and context budgets (P4.2)**
  - In **Settings → Sessions**, enable **Use the model’s long-context threshold** to apply a model-specific lower window to usage and compaction. With the default 85% setting, a 272,000-token effective window triggers compaction above 231,200 tokens.
  - Compaction saves each completed summary segment locally. Stop interrupts the current operation. A later matching request can resume from that point. With auto-compaction off, switching to a smaller window can prompt for one-time permission.
  - The session layer supports indexed tool receipts and four read modes through `recall`. Offline tests exercise these interfaces with simulated tool steps. P4.4 runs the loop with controlled executors. P4.5 will register the production tools.
- **Shared workspace coordination (P4.3)**
  - Sessions within a host share a resource manager. Controlled tools can borrow stable reads, queue competing writes and retain ownership of verified changes until the turn ends.
  - The desktop queues follow-ups through one session reservation. The native model loop does not yet expose shell access.
- **Turn execution and recovery (P4.4)**
  - One Harness Loop runs each Turn and repeatedly invokes Router. Safe transient failures can retry before output starts. Set the reconnect limit to zero to disable retries. Use Continue for a recoverable step boundary.
  - Lattice shares a 128 MiB default budget across active Step buffers and reusable context pages. Desktop delivery and rendering have separate limits. **Settings → Sessions** exposes the cap, Free Mem share and pressure threshold. Drive identifies reusable project results by version and access scope. FileSystem handles bounded writes.
  - The desktop detects missing text and reasoning, then reads only the affected committed turn. This recovery never resends a model request or reruns a tool. On Windows, all six 4.25 MiB WebView2 runs displayed all 272 segments in the current window. See the [results and test conditions](docs/p44_desktop_stream_acceptance.md).
  - [Live protocol checks](docs/p44_provider_live_report.md) cover OpenAI Responses, DeepSeek Chat Completions and Gemini with an isolated test declaration.

---

## 8-Phase Deployment Roadmap

| Phase | Domain | Scope | Status |
| :---: | :--- | :--- | :---: |
| **Phase 1** | `core/provider` + `core/locale` | 3 wire codecs, BYOK/GPT/Grok/ACP, `SecretBox`, multi-surface localization (`en-US` default), frozen `temp/` Strangler-Fig bridge | **DONE** |
| **Phase 2** | `core` + `core/capsule` + `core/session` | Kernel (`DataLocal`, `DataWitty`, Base36/62 IDs, `Settings`), 8 MiB shards, PGV-compatible SQLite FTS5, 3-turn window, lazy `A→B` switch, `SyncDriver` hook | **DONE** |
| **Phase 3 / 3.5** | `desktop/` + `core/tool` + `core/safety` baseline | Native `CGO_ENABLED=0` Wails v3.1.0 shell (`desktop/`, `desktop/service`, `desktop/aaf`, `desktop/devapi`, `desktop/ui`), full `core/locale`, modular 13-page Settings, live Providers/BYOK/ACP/AAF, Pro CodeMirror 6 + lossless codec, `HotCache` recovery, `Steer`, ACP sub-agent sidecar telemetry & 6D Audit closure | **DONE** |
| **Phase 4** | `core/harness` + `core/router` + shared session, storage and tool services | **P4.1–P4.4 complete**, including the per-turn Loop and desktop stream recovery. P4.5 adds production tool registration. | **IN PROGRESS** |
| **Phase 5** | `core/safety` + `core/sandbox` + `browser/` `screen/` | Full Layer 1 `core/safety` (egress gate, optional Argon2id passphrase, AST shell auth, SHA-256 pinning), OS-level sandbox isolation, off-screen browser & computer use + native UI | Planned |
| **Phase 6** | `core/memory` | Cross-provider 100% self-contained local shared memory (`L0` index + `L1` daily Markdown & `asset/`) + native UI | Planned |
| **Phase 7** | `core/fusion` | Multi-model seat orchestration, cross-model handoff, local Fusion Drive + native UI (**delete `package temp`**) | Planned |
| **Phase 8** | `core/cloud` + UX-Reborn | Pluggable `SyncDriver` backends (BYO Git / WebDAV / cloud drives & optional hosted sync client), project `MetaId` cross-machine mapping & UX-Reborn release packaging | Planned |

---

## Quick Start (Development)

**Development environment.** Go 1.27 and Node.js 24 match the CI toolchain. The desktop and headless cross-builds use `CGO_ENABLED=0`.

```powershell
git clone https://github.com/WittyRyuji/WittyWorkGo.git
cd WittyWorkGo
git switch dev
npm ci --prefix desktop/ui

# Run all 7 strict verification gates (gofmt, go vet, AST audit, frozen temp/, tsc, full tests, 6-OS cross-compile)
powershell -ExecutionPolicy Bypass -File scripts/verify_gates.ps1

# Build native Windows Wails v3 desktop executable (auto-builds & auto-cleans temporary desktop/ui/dist/)
powershell -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -Out "$env:TEMP\wittyworkgo.exe"
& "$env:TEMP\wittyworkgo.exe"

# Optional: build headless CLI binary only
$env:CGO_ENABLED = "0"
go build -trimpath -o wittycode.exe .

# Optional: Vite HMR live debugging with loopback-only --desktop-api (Bearer token required)
# Terminal 1: start Go backend bridge (prints a per-session random Bearer token on stdout)
$env:CGO_ENABLED = "0"
go run . --desktop-api 127.0.0.1:17420
# Terminal 2: launch Vite dev server and open http://localhost:5173/?api=http://127.0.0.1:17420&token=<TOKEN>
# (or pass Authorization: Bearer <TOKEN> on /api/* and ?token=<TOKEN> on /api/events SSE; non-loopback addresses are refused)
Set-Location desktop/ui
npm run dev
```

On macOS / Linux:

```bash
CGO_ENABLED=0 WITTYCODE_OFFLINE=1 go test -cover -count=1 ./...
CGO_ENABLED=0 go build -trimpath -o wittycode .
```

> **Git SHA-256 note:** This repository uses Git's `sha256` object format (`extensions.objectformat=sha256`). Use a modern Git client and `actions/checkout@v7` (or `>= v6`) in CI workflows.

---

## Repository Layout & Documentation

```text
WittyWorkGo/
├── main.go                 # Single executable entrypoint (desktop / --desktop-api / CLI / stdio dispatch)
├── core/                   # Layer 0 kernel: core.go, data_local.go, data_witty.go, id_codec.go, settings.go
│   ├── locale/             # Layer 0 localization router and CLI catalogs
│   ├── provider/           # Layer 0 vendor-neutral Switcher, ModelData, SecretBox, proxy_*.go & wire/api/gpt/grok/acp
│   ├── capsule/            # Layer 1 history, call index, projection, step boundaries and snapshots
│   ├── safety/             # Layer 1 shell tokenizer & Ask/Auto/Full authorization baseline (expanded in P5)
│   ├── tool/               # Layer 1 lossless text codec, image/GIF/ffmpeg media prep & console helpers (expanded in P4–5)
│   ├── filesystem/         # Layer 0 file identity, ranges and write scheduling
│   ├── library/            # Layer 1 ownership, version checks and recovery barriers
│   ├── drive/              # Layer 1 project map and result references
│   ├── lattice/            # Layer 1 context cache and Step writeback budget
│   ├── router/             # Layer 2 deterministic transitions and dispatch
│   ├── harness/            # Layer 2 prompt assembly, attachments and one Loop per Turn
│   └── session/            # Layer 2 admission, runtime logs, recall, resumable compaction and model selection
├── desktop/                # Layer 4 native Wails v3 shell (launch_windows.go isolation, assets.go)
│   ├── service/            # 5 pure-Go typed services: Window, Settings, Provider, Session, Workspace
│   ├── aaf/                # Standalone external Agent Avatar Framework (AAF) companion bridge
│   ├── devapi/             # Opt-in loopback-only --desktop-api RPC/SSE server for Vite HMR dev
│   └── ui/                 # Self-contained React 19 + TS + CodeMirror 6 frontend & categorized asset/
├── scripts/                # 7-gate verifier (verify_gates.ps1, audit_repo.go), desktop builder & PE icon generator
├── tests/                  # Cross-package native HTTP/SSE and ACP regression tests
├── temp/                   # Frozen Strangler-Fig Electron/Python bridge (deleted at end of Phase 7)
└── docs/                   # Locked engineering specs and per-phase design documents
```

Key engineering documents:
- [docs/layout_spec.md](docs/layout_spec.md) — Locked `DataRoot` layout, `package core` contract, Tier 0–2 sync & Layer 0→4 DAG
- [docs/guideline.md](docs/guideline.md) — Engineering standards, pure-Go policy, bilingual comments, security & pre-push checks
- [docs/go_style_guide.md](docs/go_style_guide.md) — Go idioms, naming conventions, error handling & test rules
- [Provider design](docs/provider_design.md) — wire adapters, prompt prefixes and ACP resume behavior
- [Session design](docs/session_design.md) — model selection, recovery, confirmation and storage
- [Desktop contract](docs/desktop_design.md) — Wails, development bridge, retry migration and draft recovery
- [Phase 4 roadmap](docs/harness_design_v2.md) · [P4.1 specification](docs/harness_p41_prompt.md) · [P4.1 acceptance](docs/p41_final_fix_report.md)
- [P4.4 single-turn loop](docs/harness_p44_loop.md) · [Implementation plan](docs/p44_implementation_plan.md) · [Acceptance report](docs/p44_acceptance_report.md) · [Live protocols](docs/p44_provider_live_report.md)
- [P4.4 desktop delivery](docs/desktop_design.md#p44-delivery) · [Acceptance report](docs/p44_desktop_stream_acceptance.md) · [Before and after (CSV)](docs/p44_desktop_stream_comparison.csv)
- [P4.3 shared resources and routing](docs/harness_p43_router.md) · [Implementation plan](docs/p43_implementation_plan.md) · [Acceptance report](docs/p43_acceptance_report.md)
- [P4.2 context management](docs/harness_p42_context.md) · [P4.2 implementation and acceptance report](docs/p42_acceptance_report.md)
- [docs/fusion_discussion.md](docs/fusion_discussion.md) — Phase 7 `core/fusion` pending architecture discussion draft (L1→L2/L3 orchestration & anti-affinity post-plan QS audit)
- [docs/HANDOFF.md](docs/HANDOFF.md) — Active roadmap status & cross-machine handoff notes

---

## Contributing, Security & License

- Contributions: please read [CONTRIBUTING.md](CONTRIBUTING.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) before opening a pull request.
- Security vulnerabilities: please report privately via [SECURITY.md](SECURITY.md) rather than opening a public issue.
- Release history: see [CHANGELOG.md](CHANGELOG.md).
- License: [Apache 2.0-NC License](LICENSE) ([no-claude.com](https://no-claude.com/)), © 2026 NiuXiao@WittyLoong Studio (see [NOTICE](NOTICE)).
