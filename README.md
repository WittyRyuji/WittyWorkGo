# WittyWorkGo

English | [简体中文](README.zh-CN.md)

[![Go CI](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/Go-1.27%20%C2%B7%20CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)

**WittyWorkGo** is the pure-Go rebuild of **WittyCode**, converging `WittyCode` (coding agent & multi-model Fusion) and `WittyChat` (everyday multi-provider chat) into a single cross-platform binary (`Windows`, `macOS`, `Linux`) with a native Wails v3 desktop app.

> **Status:** Active Alpha Development (`dev` branch). Phases 1–3.5 (`core/provider`, `core/locale`, `core`, `core/capsule`, `core/session`, Layer 1 `core/tool` & `core/safety` baseline, and native Wails v3 `desktop/` shell, `HotCache` recovery & ACP sub-agent sidecar telemetry) are **DONE** and verified across all 7 strict gates and 6 build targets. Phase 4 (`core/harness`) is next.

---

## Core Architecture Highlights

- **Pure Go (`CGO_ENABLED=0`)**: Compiles statically for `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`, and `linux/{amd64,arm64}` with zero C compiler dependency; approved pure-Go dependencies are strictly scoped (`modernc.org/sqlite` for SQLite FTS5 `trigram`, `golang.org/x/text` for lossless multi-encoding detection/round-trip, and `github.com/wailsapp/wails/v3 v3.1.0` isolated exclusively to `desktop/launch_windows.go`).
- **Native Wails v3 Desktop Shell, Live Services & Stabilization (`desktop/`, `core/tool`, `core/safety`)**:
  - 5 strongly-typed pure-Go services (`Window`, `Settings`, `Provider`, `Session`, `Workspace`) + standalone external **AAF (Agent Avatar Framework)** companion (`desktop/aaf`), sanitized 2 MiB rolling `<DataRoot>/log/` diagnostics, plus opt-in loopback `--desktop-api` bridge (`desktop/devapi`) with per-launch Bearer token auth for Vite HMR debugging.
  - Self-contained React 19 + TypeScript + Tailwind + CodeMirror 6 frontend under `desktop/ui/` with `React.lazy` code-splitting, Standard & Pro workspaces, basic code autocomplete, 9 community highlight styles, custom multi-extension language rules (`Coding` settings), modular 13-page Settings, live provider reachability probing & Fusion fallback, click-to-add BYOK model discovery with per-model multi-select `reasoningEfforts`, 16 canonical AI-tan avatars, real ACP sub-agent sidecar model & token telemetry (with exact L1-vs-subagent `TokenLedger` conservation), embedded Windows PE icon & `ITaskbarList3` red notification badge, and multi-monitor-safe window geometry + split-pane layout persistence.
- **Unified Multi-Provider Engine (`core/provider`)**:
  - 5 pure-stdlib wire codecs: **OpenAI Responses**, **Generic Chat Completions**, **Anthropic Messages**, **AWS Bedrock Converse (SigV4 + EventStream)**, and **Google Gemini Native REST/SSE**.
  - Built-in backends: BYOK API (`api`), ChatGPT Plan OAuth PKCE (`gpt`), xAI Grok Device OAuth (`grok`), and stateless standard ACP CLI host (`acp` — Antigravity, Devin, Factory).
  - Cross-platform `SecretBox` credential encryption (`AES-256-GCM` + `HKDF-SHA256` with machine/user-bound key & AAD binding).
- **Multi-Surface Localization (`core/locale`)**:
  - Single-source Markdown catalogs (`core/locale/<surface>/<lang>.md`) embedded at compile time via `//go:embed`.
  - Routed by `Surface` index (`SurfaceCLI = 0`, `SurfaceDesktop = 1`, extensible for future frontends) with `en-US` as canonical base and default startup language.
- **Capsule & Session Storage (`core`, `core/capsule`, `core/session`)**:
  - 0-based JSONL transcript shards (**8 MiB** target / **90%** roll / **15.9 MiB** hard cap / **16 MiB** read gate) with **4 MiB** tool output capping and receipt-preserving storage pruning.
  - Human-readable `session/<sid>/session.json` as the sole session metadata truth, disposable per-session `session_self.db` (pointers + FTS5 `trigram`), and global sidebar `session/index.db` using **PostgreSQL + pgvector (PGV) 1:1 compatible SQL schemas** for zero-migration cloud sync in Phase 8.
  - Tier 1 instant 3-turn UI cache (`current_window.jsonl`) + lazy 3-turn pagination, single-track `hot_cache.json` interrupted-turn recovery & dual retry, single-stream `DataWitty` SSE with sub-step `Steer` handoff, cross-model/sub-agent `TokenLedger`, and lazy same-session `A → B` model switching (never forcing `EffortOff`, never calling dead Model A).

---

## 8-Phase Deployment Roadmap

| Phase | Domain | Scope | Status |
| :---: | :--- | :--- | :---: |
| **Phase 1** | `core/provider` + `core/locale` | 5 wire codecs, BYOK/GPT/Grok/ACP, `SecretBox`, multi-surface localization (`en-US` default), frozen `temp/` Strangler-Fig bridge | **DONE** |
| **Phase 2** | `core` + `core/capsule` + `core/session` | Kernel (`DataLocal`, `DataWitty`, Base36/62 IDs, `Settings`), 8 MiB shards, PGV-compatible SQLite FTS5, 3-turn window, lazy `A→B` switch, `SyncDriver` hook | **DONE** |
| **Phase 3 / 3.5** | `desktop/` + `core/tool` + `core/safety` baseline | Native `CGO_ENABLED=0` Wails v3.1.0 shell (`desktop/`, `desktop/service`, `desktop/aaf`, `desktop/devapi`, `desktop/ui`), full `core/locale`, modular 13-page Settings, live Providers/BYOK/ACP/AAF, Pro CodeMirror 6 + lossless codec, `HotCache` recovery, `Steer`, ACP sub-agent sidecar telemetry & 6D Audit closure | **DONE** |
| **Phase 4** | `core/harness` + `core/tool` | Single-model agent loop, basic IO/Shell tools (4 MiB cap), `PermissionRouter`, Plan/Goal + native tool/approval UI | **NEXT** |
| **Phase 5** | `core/safety` + `core/sandbox` + `browser/` `screen/` | Full Layer 1 `core/safety` (egress gate, optional Argon2id passphrase, AST shell auth, SHA-256 pinning), OS-level sandbox isolation, off-screen browser & computer use + native UI | Planned |
| **Phase 6** | `core/memory` | Cross-provider 100% self-contained local shared memory (`L0` index + `L1` daily Markdown & `asset/`) + native UI | Planned |
| **Phase 7** | `core/fusion` | Multi-model seat orchestration, cross-model handoff, local Fusion Drive + native UI (**delete `package temp`**) | Planned |
| **Phase 8** | `core/cloud` + UX-Reborn | Pluggable `SyncDriver` backends (BYO Git / WebDAV / cloud drives & optional hosted sync client), project `MetaId` cross-machine mapping & UX-Reborn release packaging | Planned |

---

## Quick Start (Development)

**Requirements:** Go **1.27+** (no C compiler required; `CGO_ENABLED=0`) and Node.js **20+** (for building the embedded `desktop/ui/` bundle).

```powershell
git clone https://github.com/WittyRyuji/WittyWorkGo.git
cd WittyWorkGo
git switch dev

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
go run . --desktop-api --api-addr 127.0.0.1:17420
# Terminal 2: launch Vite dev server and open http://localhost:5173/?devApi=http://127.0.0.1:17420&devToken=<TOKEN>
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
│   ├── locale/             # Layer 0 multi-surface localization router (cli/*.md, desktop/*.md)
│   ├── provider/           # Layer 0 vendor-neutral Switcher, ModelData, SecretBox, proxy_*.go & wire/api/gpt/grok/acp
│   ├── capsule/            # Layer 1 context engineering (shards, FTS5, session.json, 3-turn window, history)
│   ├── safety/             # Layer 1 shell tokenizer & Ask/Auto/Full authorization baseline (expanded in P5)
│   ├── tool/               # Layer 1 lossless text codec, image/GIF/ffmpeg media prep & console helpers (expanded in P4–5)
│   └── session/            # Layer 2 session runtime, HotCache, Steer, TokenLedger, sidebar catalog, SSE & lazy A->B switch
├── desktop/                # Layer 4 native Wails v3 shell (launch_windows.go isolation, assets.go)
│   ├── service/            # 5 pure-Go typed services: Window, Settings, Provider, Session, Workspace
│   ├── aaf/                # Standalone external Agent Avatar Framework (AAF) companion bridge
│   ├── devapi/             # Opt-in loopback-only --desktop-api RPC/SSE server for Vite HMR dev
│   └── ui/                 # Self-contained React 19 + TS + CodeMirror 6 frontend & categorized asset/
├── scripts/                # 7-gate verifier (verify_gates.ps1, audit_repo.go), desktop builder & PE icon generator
├── temp/                   # Frozen Strangler-Fig Electron/Python bridge (deleted at end of Phase 7)
└── docs/                   # Locked engineering specs and per-phase design documents
```

Key engineering documents:
- [docs/layout_spec.md](docs/layout_spec.md) — Locked `DataRoot` layout, `package core` contract, Tier 0–2 sync & Layer 0→4 DAG
- [docs/guideline.md](docs/guideline.md) — Engineering standards, pure-Go policy, bilingual comments, security & pre-push checks
- [docs/go_style_guide.md](docs/go_style_guide.md) — Go idioms, naming conventions, error handling & test rules
- [docs/provider_design.md](docs/provider_design.md) — Phase 1 `core/provider` specification
- [docs/session_design.md](docs/session_design.md) — Phase 2 `core`, `core/capsule`, `core/session` & PGV-compatible SQL specification
- [docs/desktop_design.md](docs/desktop_design.md) — Phase 3 & 3.5 native Wails v3 desktop architecture, 5 services, security model & AAF companion spec
- [docs/fusion_discussion.md](docs/fusion_discussion.md) — Phase 7 `core/fusion` pending architecture discussion draft (L1→L2/L3 orchestration & anti-affinity post-plan QS audit)
- [docs/HANDOFF.md](docs/HANDOFF.md) — Active roadmap status & cross-machine handoff notes

---

## Contributing, Security & License

- Contributions: please read [CONTRIBUTING.md](CONTRIBUTING.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) before opening a pull request.
- Security vulnerabilities: please report privately via [SECURITY.md](SECURITY.md) rather than opening a public issue.
- Release history: see [CHANGELOG.md](CHANGELOG.md).
- License: [Apache License 2.0](LICENSE), © 2026 NiuXiao@WittyLoong Studio (see [NOTICE](NOTICE)).
