# WittyWorkGo

English | [简体中文](README.zh-CN.md)

[![Go CI](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/Go-1.27%20%C2%B7%20CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)

**WittyWorkGo** is the pure-Go rebuild of **WittyCode**, converging `WittyCode` (coding agent & multi-model Fusion) and `WittyChat` (everyday multi-provider chat) into a single cross-platform binary (`Windows`, `macOS`, `Linux`) with a native Wails v3 desktop app.

> **Status:** Active Alpha Development (`dev` branch). Phases 1–2 (`core/provider`, `core/locale`, `core`, `core/capsule`, `core/session`) are implemented and CI-verified across 6 build targets.

---

## Core Architecture Highlights

- **Pure Go (`CGO_ENABLED=0`)**: Compiles statically for `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`, and `linux/{amd64,arm64}` with only one approved third-party pure-Go dependency (`modernc.org/sqlite` for SQLite FTS5 `trigram` indexing).
- **Unified Multi-Provider Engine (`core/provider`)**:
  - 5 pure-stdlib wire codecs: **OpenAI Responses**, **Generic Chat Completions**, **Anthropic Messages**, **AWS Bedrock Converse (SigV4 + EventStream)**, and **Google Gemini Native REST/SSE**.
  - Built-in backends: BYOK API (`api`), ChatGPT Plan OAuth PKCE (`gpt`), xAI Grok Device OAuth (`grok`), and stateless standard ACP CLI host (`acp` — Antigravity, Devin, Factory).
  - Cross-platform `SecretBox` credential encryption (`AES-256-GCM` + `HKDF-SHA256` with machine/user-bound key & AAD binding).
- **Multi-Surface Localization (`core/locale`)**:
  - Single-source Markdown catalogs (`core/locale/<surface>/<lang>.md`) embedded at compile time via `//go:embed`.
  - Routed by `Surface` index (`SurfaceCLI = 0`, `SurfaceDesktop = 1`, extensible for future frontends) with `en-US` as canonical base and default startup language.
- **Capsule & Session Storage (`core`, `core/capsule`, `core/session`)**:
  - 0-based JSONL transcript shards (**8 MiB** target / **90%** roll / **15.9 MiB** hard cap / **16 MiB** read gate) with **4 MiB** tool output capping and receipt-preserving storage pruning.
  - Per-session `session_self.db` (pointers + FTS5 `trigram`) and global sidebar `session/index.db` using **PostgreSQL + pgvector (PGV) 1:1 compatible SQL schemas** for zero-migration cloud sync in Phase 8.
  - Tier 1 instant 3-turn UI cache (`current_window.jsonl`) + lazy 3-turn pagination, single-stream `DataWitty` SSE, and lazy same-session `A → B` model switching (never forcing `EffortOff`, never calling dead Model A).

---

## 8-Phase Deployment Roadmap

| Phase | Domain | Scope | Status |
| :---: | :--- | :--- | :---: |
| **Phase 1** | `core/provider` + `core/locale` | 5 wire codecs, BYOK/GPT/Grok/ACP, `SecretBox`, multi-surface localization (`en-US` default), frozen `temp/` Strangler-Fig bridge | **DONE** |
| **Phase 2** | `core` + `core/capsule` + `core/session` | Kernel (`DataLocal`, `DataWitty`, Base36/62 IDs, `Settings`), 8 MiB shards, PGV-compatible SQLite FTS5, 3-turn window, lazy `A→B` switch, `SyncDriver` hook | **DONE** |
| **Phase 3** | `desktop/` (Wails v3 Base) | Native Wails v3 desktop host, full `core/locale`, Interface Settings (language, theme, fonts, font size, zoom), Providers/ACP management, streaming chat | **NEXT** |
| **Phase 4** | `core/harness` + `core/tool` | Single-model agent loop, basic IO/Shell tools (4 MiB cap), `PermissionRouter`, Plan/Goal + native tool/approval UI | Planned |
| **Phase 5** | `core/sandbox` + `browser/` `screen/` | OS-level sandbox isolation, System Memory Safe guards, off-screen browser & computer use + native UI | Planned |
| **Phase 6** | `core/memory` | Cross-provider 100% self-contained local shared memory (`L0` index + `L1` daily Markdown & `asset/`) + native UI | Planned |
| **Phase 7** | `core/fusion` | Multi-model seat orchestration, cross-model handoff, local Fusion Drive + native UI (**delete `package temp`**) | Planned |
| **Phase 8** | `core/cloud` + UX-Reborn | Pluggable `SyncDriver` backends (BYO Git / WebDAV / cloud drives & optional hosted sync client), project `MetaId` cross-machine mapping & UX-Reborn release packaging | Planned |

---

## Quick Start (Development)

**Requirements:** Go **1.27+** (no C compiler required; `CGO_ENABLED=0`).

```powershell
git clone https://github.com/WittyRyuji/WittyWorkGo.git
cd WittyWorkGo
git switch dev

# Format, vet, and run the full offline unit test suite
$env:CGO_ENABLED = "0"
$env:WITTYCODE_OFFLINE = "1"
gofmt -l .
go vet ./...
go test -cover -count=1 ./...

# Build binary
go build -trimpath -o wittycode.exe .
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
├── main.go                 # Single executable entrypoint (CLI / stdio host / mode dispatch)
├── core/                   # Layer 0 kernel: core.go, data_local.go, data_witty.go, id_codec.go, settings.go
│   ├── locale/             # Layer 0 multi-surface localization router (cli/*.md, desktop/*.md)
│   ├── provider/           # Layer 0 vendor-neutral Switcher, ModelData, SecretBox, wire/api/gpt/grok/acp
│   ├── capsule/            # Layer 1 context engineering (shards, FTS5, 3-turn window, compact, recall)
│   └── session/            # Layer 2 session runtime, sidebar catalog, single-stream SSE, lazy A->B switch
├── temp/                   # Frozen Strangler-Fig Electron/Python bridge (deleted at end of Phase 7)
└── docs/                   # Locked engineering specs and per-phase design documents
```

Key engineering documents:
- [docs/layout_spec.md](docs/layout_spec.md) — Locked `DataRoot` layout, `package core` contract, Tier 0–2 sync & Layer 0→4 DAG
- [docs/guideline.md](docs/guideline.md) — Engineering standards, pure-Go policy, bilingual comments, security & pre-push checks
- [docs/go_style_guide.md](docs/go_style_guide.md) — Go idioms, naming conventions, error handling & test rules
- [docs/provider_design.md](docs/provider_design.md) — Phase 1 `core/provider` specification
- [docs/session_design.md](docs/session_design.md) — Phase 2 `core`, `core/capsule`, `core/session` & PGV-compatible SQL specification
- [docs/HANDOFF.md](docs/HANDOFF.md) — Active roadmap status & cross-machine handoff notes

---

## Contributing, Security & License

- Contributions: please read [CONTRIBUTING.md](CONTRIBUTING.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) before opening a pull request.
- Security vulnerabilities: please report privately via [SECURITY.md](SECURITY.md) rather than opening a public issue.
- Release history: see [CHANGELOG.md](CHANGELOG.md).
- License: [Apache License 2.0](LICENSE), © 2026 NiuXiao@WittyLoong Studio (see [NOTICE](NOTICE)).
