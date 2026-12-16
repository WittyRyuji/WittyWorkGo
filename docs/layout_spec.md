# WittyWorkGo — Locked Directory, `package core` & Storage Specification

> Status: **LOCKED** (2026-12-12)  
> Scope: Complete **Local UserData (`core.DataLocal`)** on-disk layout, **`package core` API contract**, **Tier 0–2 Cloud Sync model**, and **Go Repository (`WittyWorkGo/`)** package layout across Phases 1–8.  
> Hard Scope Rule: **Phases 1–8 contain ZERO experimental feature implementations.** Any experimental ideas are parked strictly in the Appendix outside the 8-phase roadmap.

---

## 1. Local UserData (`core.DataLocal`) Directory Specification

Default `DataLocal` root paths (resolved exclusively by `core/data_local.go` → `core.DataLocalDefaultDir()` / `core.NewDataLocal(root)`):
- **Windows**: `%AppData%\WittyCode`
- **macOS**: `~/Library/Application Support/WittyCode`
- **Linux**: `~/.config/WittyCode`

Naming rule: **all singular directory names** (`auth`, `cache`, `session`, `project`, `memory`, `log`, `asset`), uniform **`YYMMDD`** date buckets, and **zero cross-zone file references** between `session/`, `project/`, and `memory/`.

### 1.1 Final Locked Tree (2 Root Files + 6 Top-Level Directories)

```text
<DataRoot>/
├── settings.json                       # Global app preferences (interface: language/theme/fontFamily/monoFontFamily/fontSize/zoom, proxy, default model/permission; zero secrets)
├── workspace.json                      # Logical Workspace definitions (wid, name, mounted [pid_1, pid_2...] pointers; 0 projects allowed)
├── auth/                               # [LOCAL ONLY — NEVER SYNC] Machine-bound SecretBox encrypted credentials & local CLI paths
│   ├── master.key                      # 256-bit AES-GCM master key wrapped to local host+user (0600)
│   ├── models.json                     # BYOK model definitions
│   ├── providers.json                  # BYOK provider endpoints & SecretBox encrypted key slots
│   ├── gpt/                            # ChatGPT Plan OAuth PKCE multi-account store (host.json, state.json, <cid>.json)
│   ├── grok.json                       # xAI Grok Build device-code OAuth sealed credential
│   ├── acp.json                        # Local ACP CLI binary paths & toggles (Antigravity / Devin / Factory)
│   └── account.json                    # [Phase 8] WittyCode cloud account token (UserID: 8-char case-sensitive Base62)
├── cache/                              # [LOCAL ONLY — NEVER SYNC] Disposable rebuildable caches
│   ├── model_spec.json                 # 24h TTL public OpenRouter model specs cache (window / efforts / cost)
│   └── sync_cursor.db                  # [Phase 8] Local machine cloud sync cursor (deleting only triggers remote re-pull)
├── session/                            # [Phase 2] Self-contained session storage (NO separate output/ folder!)
│   ├── index.db                        # [Tier 0 SYNC metadata] Sidebar catalog index (sid, title, wid, pid, meta_id, updated_at, pinned)
│   └── <sid>/                          # SessionID: 12-char lowercase Base36 (xxxx-xxxx-xxxx, Windows NTFS case-safe)
│       ├── session_self.db             # Per-session SQLite (modernc.org/sqlite): shard/offset pointers + FTS5 trigram + nullable meta_id
│       ├── current_context.jsonl       # [Tier 1 SYNC] Fixed-name active/compacted LLM context snapshot (neutral provider.Message)
│       ├── current_window.jsonl        # [Tier 1 SYNC] Structured UI render cache of latest 3 turns (instant open on new machine)
│       └── context.0000.jsonl          # [Tier 2 LAZY SYNC] 0-based verbatim turns + >4K tool outputs (8MB/90% roll, 15.9MB cap, 16MB gate)
├── project/                            # [Phase 2 / 8] Physical per-project metadata (ProjectID: 8-char lowercase Base36 xxxx-xxxx)
│   └── <pid>/
│       └── meta.json                   # Local path mapping (local-only) + Phase 8 immutable MetaId & multi-signal fingerprint
├── memory/                             # [Phase 6] 100% self-contained cross-provider local shared memory (L0 → L1 recall)
│   ├── index.db                        # L0 minimal core memory summary + YYMMDD + mid + source_sid + ranking + FTS5
│   ├── journal.jsonl                   # Append-only mutation & undo log (also Phase 8 incremental sync stream)
│   └── YYMMDD/                         # Self-contained daily memory bucket
│       ├── mem.ax82.md                 # L1 full Markdown memory + frontmatter + ./asset/... relative link (MemoryID: 4-char Base36)
│       └── asset/                      # Independent copied media blobs owned by that day's memory
│           └── <hash>.<ext>
└── log/                                # [LOCAL ONLY — NEVER SYNC] Level-split 2MB rolling diagnostic logs (sanitized, zero secrets)
    ├── error.YYYYMMDD.0000.log         # Error-level rolling log shards (2MB per shard, 0-based)
    └── info.YYYYMMDD.0000.log          # Info-level rolling log shards (2MB per shard, 0-based)
```

### 1.2 Local-Only vs Tiered Cloud-Sync Boundary (Phase 8)

| Path | Sync Tier | Sync Mechanism & QoS Policy |
| :--- | :---: | :--- |
| `auth/` | **Never Sync** | Machine-bound `master.key`, secrets, OS-specific CLI paths |
| `cache/` | **Never Sync** | Disposable & rebuildable locally |
| `log/` | **Never Sync** | Machine diagnostics only |
| `settings.json`, `workspace.json`, `project/<pid>/meta.json` | **Tier 0** | Lightweight config & `MetaId` / fingerprint (local disk paths stripped) |
| `session/index.db` *(logical catalog metadata)* | **Tier 0 (Highest)** | Synced first via Cloud PGV metadata table (or append-only manifest on BYO Git/WebDAV/Drive — never raw SQLite WAL overwrite) so sidebar loads in `< 1s` (`~80 KB` compressed for 1,500 sessions) |
| `session/<sid>/current_context.jsonl` + `current_window.jsonl` | **Tier 1 (Instant Open)** | Tiny (`~10–40 KB` compressed/session); opening a session on a new machine pulls both in `3–5s` for immediate 3-turn UI rendering + instant continuation |
| `session/<sid>/context.0000.jsonl`.. | **Tier 2 (Reverse Lazy + Priority)** | Background trickle downloads shards in **reverse order** (newest first) while a session is open. On explicit user scroll or model `recall`, background trickle suspends immediately so the requested shard downloads with elevated priority. Immutable completed shards never re-upload. |
| `memory/` (`index.db`, `journal.jsonl`, `YYMMDD/`) | **Tier 0/1** | L0 index + remote PGV sync + self-contained daily L1 `.md` & `asset/` |

### 1.3 Phase 1 → Phase 7 Strangler-Fig Compatibility (`temp/` Period)

- During Phases 1–7 while `temp/` remains frozen as a legacy fallback/parity reference, Phase 1 files currently at `<DataRoot>/` root (`models.json`, `providers.json`, `master.key`, `chatgpt/`, `grok.json`, `model-specs-cache.json`, `chatgpt_prefs.json`, `antigravity_prefs.json`) remain compatible in-place so existing signed-in credentials never break.
- `core/data_local.go` (`core.DataLocal`) is the sole path resolver and handles smooth migration into `auth/` and `cache/` when `temp/` is deleted at the end of Phase 7 (or via one-time migration when Phase 2 activates `core.DataLocal`).

### 1.4 Context Sharding, Instant Window, Inline Tool Outputs & Model Switching Rules

1. **Two-Tier Session Storage (`session/index.db` + `session/<sid>/session_self.db`)**:
   - `session/index.db` holds sidebar catalog fields (`sid, title, wid, pid, meta_id, updated_at, pinned`) so startup never scans every session directory; corrupt local DB rebuilds from `session/*/session_self.db` or Tier 0 remote catalog.
   - `session/<sid>/session_self.db` stores lightweight metadata, single-format shard byte-offset pointers `(shard, offset, len)`, FTS5 `trigram` index, and nullable `meta_id TEXT DEFAULT ''` ONLY — **never** verbatim transcripts or large tool outputs.
2. **Unified Shard Storage for `> 4K token` Tool Outputs (Zero `output/` Small-File Explosion)**:
   - Tool outputs `<= 4K tokens` stay inline in `current_context.jsonl` and `context.XXXX.jsonl`.
   - Tool outputs `> 4K tokens` are capped at a realistic **4 MB** hard safety ceiling in `core/tool` (head/tail truncated with `[truncated]` notice if a runaway command emits more) and appended directly into `context.XXXX.jsonl` as a `tool_output` JSONL record, recording `(shard, offset, len)` in `session_self.db`. (`7.2 MB + 4 MB = 11.2 MB < 15.9 MB` hard cap.)
   - `current_context.jsonl` keeps ONLY the minimal receipt (`status code + ok/err + shortest evidence + shard/offset/len pointer`).
   - **Storage Pruning Rule**: When Storage Manager UI prunes old bloated `tool_output` bodies from historical shards, strip only the raw output body and **always preserve the minimal receipt (`status code + shortest evidence`)** matching `current_context.jsonl`, rewriting the compacted shard and refreshing `session_self.db` offsets.
3. **Cloud-Optimized Shard Rolling (`8MB / 90% / 15.9MB / 16MB`)**:
   - Shard filenames are 0-based and letter-prefixed (`context.0000.jsonl`, `context.0001.jsonl`, ...).
   - Target shard size: **8 MB** (`~2 MB` zstd-compressed for fast on-demand remote recall).
   - Roll trigger: when reaching **90% (`7.2 MB`)**, finish writing the current JSONL record intact, then open the next shard for the subsequent record (plus defensive guard: if `written + len > 15.9 MB` on a non-empty shard, roll before writing).
   - Hard single-file ceiling: **15.9 MB**; reader single-read gate: **16 MB**.
4. **Instant Window Rendering (`current_window.jsonl`) & 3-Turn Lazy Pagination**:
   - `session/<sid>/current_window.jsonl` caches the latest **3 rendered turns** in structured JSONL (preserving user blocks, thinking blocks, tool cards, assistant Markdown, and stats) for 1-read instant UI hydration locally and on new machines (Tier 1 sync).
   - Scrolling up past the latest 3 turns seeks **3 additional turns** per page via `session_self.db` byte offsets into `context.XXXX.jsonl`.
5. **Same-Session Cross-Model Switching (`A → B`)**:
   - Switching the model dropdown triggers lazily on Send (not on dropdown select).
   - Read neutral `current_context.jsonl` + `provider.SanitizeHistory`.
   - Fits **Model B**'s context window → send directly to **B** (zero compaction, never call **A**).
   - Exceeds **B**'s window → run compaction using **Model B** at its **normal quality reasoning level** (never force `EffortOff`, never call dead/quota-exhausted Model **A**), update `current_context.jsonl`, then answer.
6. **Memory L0 → L1 Self-Containment (Phase 6)**:
   - **`memory/index.db`** stores the **L0 minimal core memory summary** + `day` (`YYMMDD`) + `mid` (4-char lowercase Base36, $36^4 = 1,679,616$/day) + `source_sid` (provenance only) + ranking + FTS5. Fast retrieval scans L0 first without reading files.
   - Drilling into a hit resolves **`memory/<YYMMDD>/mem.<mid>.md`** (L1 full detail) deterministically from `day + mid`.
   - Attached media is copied independently into **`memory/<YYMMDD>/asset/`** and linked via relative `./asset/<file>`; `memory/` never references `session/` or `project/` files.

### 1.5 Windows / UNC `MAX_PATH` (260-Char) Budget

- Longest relative path across the entire `DataRoot`: `session\a7k2-m9p4-x3q8\current_context.jsonl` (**44 chars**).
- Standard Windows AppData (`C:\Users\alice\AppData\Roaming\WittyCode`, 39 chars): worst-case **84 / 260 (32%)**.
- Deep Enterprise UNC (`\\nas-01.example.local\homes\alice\AppData\Roaming\WittyCode`, 68 chars): worst-case **113 / 260 (43%)**.

---

## 2. Go Repository Directory Specification (`WittyWorkGo/`)

Module: `module wittycode` · Go `1.27` · `CGO_ENABLED=0` · Sole approved 3rd-party dependency: `modernc.org/sqlite` (starting Phase 2).

### 2.1 Locked Repository Tree

```text
WittyWorkGo/
├── main.go                             # Single executable entrypoint (CLI / stdio host + Mode Dispatch; Phase 3+ native Wails v3 desktop + CLI assembly)
├── main_test.go                        # Entrypoint unit tests
├── go.mod / go.sum                     # Stdlib + modernc.org/sqlite (P2+)
├── AGENTS.md                           # Iris persona, thinking style, working methods & Git craft
├── LICENSE / .gitignore / .gitattributes
├── .github/workflows/                  # ci.yml & release.yml (actions/checkout@v7 for Git SHA-256)
├── docs/                               # Architecture & design docs (non-build)
│   ├── guideline.md                    # Authoritative project engineering rules, security & pre-push checks
│   ├── go_style_guide.md               # Go style, no-stutter snake_case.go & New<Type>/<Type><Action> naming rules
│   ├── layout_spec.md                  # This locked DataLocal + package core + Repository layout spec
│   ├── HANDOFF.md                      # Cross-machine status & next phase handoff
│   ├── provider_design.md              # Phase 1 design spec
│   └── ...                             # One <phase>_design.md per phase
├── core/                               # Domain kernel & packages (NO internal/, all single lowercase singular words)
│   ├── core.go                         # [Phase 2 — DONE] .h-style header: WittyDomain (0..8, DomainCloud=8, DomainPlan=64), WittyKind, DataEmitter
│   ├── core_test.go                    # [Phase 2 — DONE] Consolidated unit tests for package core
│   ├── data_local.go                   # [Phase 2 — DONE] DataLocal struct, DataLocalDefaultDir, NewDataLocal, safe typed path resolvers
│   ├── data_witty.go                   # [Phase 2 — DONE] DataWitty envelope, NewDataWitty, DataWittyValidate, DataSequence, NewDataSequence
│   ├── id_codec.go                     # [Phase 2 — DONE] SessionID / ProjectID / WorkspaceID / MemoryID / UserID + New*ID / *IDParse / *IDValidate + Day*
│   ├── settings.go                     # [Phase 2 — DONE] Strongly-typed settings.json (InterfaceSettings default en-US), workspace.json & project meta.json IO
│   ├── locale/                         # [Phase 1 — DONE] Layer 0 multi-surface localization router (locale.go, router.go, cli/*.md, desktop/*.md; SurfaceCLI=0, SurfaceDesktop=1; default en-US)
│   ├── provider/                       # [Phase 1 — DONE] Switcher, ModelData, SecretBox, Discovery, message.go (stdlib only)
│   │   ├── wire/                       # 5 streaming codecs + shared SSE frame reader (responses, chat, anthropic, bedrock, gemini, sse)
│   │   ├── api/                        # BYOK API backend & encrypted key store
│   │   ├── gpt/                        # ChatGPT Plan OAuth PKCE multi-account backend
│   │   ├── grok/                       # xAI Grok Build device-code OAuth backend
│   │   └── acp/                        # Stateless ACP CLI host (Antigravity / Devin / Factory)
│   ├── capsule/                        # [Phase 2 — DONE] Context engineering (capsule.go, index.go, shard.go, window.go, history.go)
│   ├── session/                        # [Phase 2 — DONE] Session runtime & sync state machine (session.go, index.go, stream.go, switch.go, sync.go)
│   ├── harness/                        # [Phase 4] Single-model Agent Engine (harness.go, router.go, loop.go, ask.go, fallback.go, plan.go)
│   ├── sandbox/                        # [Phase 5] Standalone OS-level sandbox isolation & System Memory Safe guards (sandbox.go, policy.go, guard_*.go)
│   ├── tool/                           # [Phase 4–5] PermissionRouter (AlwaysAsk/Automatic/Full; P4 runs Full), basic IO/Shell (4MB cap)
│   │   ├── browser/                    # [Phase 5] Off-screen Web-Browser automation
│   │   └── screen/                     # [Phase 5] Computer Use & Off-Screen Testing
│   ├── memory/                         # [Phase 6] Local cross-provider shared memory (memory.go, index.go, journal.go, asset.go)
│   ├── fusion/                         # [Phase 7] Local multi-model seat orchestration (built ON TOP OF core/harness) & local Fusion Drive (fusion.go, seat.go, drive.go)
│   └── cloud/                          # [Phase 8] Layer 1 cloud client driven by session runtime SyncDriver (cloud.go, auth.go, drive.go, meta.go, pgv.go, qos.go)
├── desktop/                            # [Phase 3–8] Wails v3 desktop host + UX-Reborn (P3 native base -> P4–P8 vertical UI per domain)
│   ├── desktop.go                      # Go desktop shell assembly, AssetHandler, lifecycle Close()
│   ├── assets.go                       # Safe /wallpaper/* & /avatar/* streaming + embedded SPA fallback
│   ├── launch_windows.go               # Sole file importing Wails v3.1.0 & //go:embed all:ui/dist
│   ├── launch_stub.go                  # Headless CI stub (non-desktop builds)
│   ├── desktop_test.go                 # Consolidated desktop shell & asset security tests
│   ├── aaf/                            # package aaf — external AAF companion bridge
│   ├── devapi/                         # package devapi — opt-in loopback --desktop-api dev HTTP+SSE bridge
│   ├── service/                        # package service — 5 pure-Go strongly-typed desktop services
│   └── ui/                             # Self-contained React 19 + TS + Vite frontend root
│       ├── asset/{icon,image,sound}/   # Categorized static media (zero uncategorized files or dead media)
│       ├── bridge/                     # Dual-transport Go <-> Frontend bridge & locale mirror
│       ├── component/                  # Locked ADE UI components & tokens.css
│       └── src/                        # React application root (App.tsx, main.tsx)
├── scripts/                            # Automated verification & auto-clean build scripts (verify_gates.ps1, build_desktop.ps1, audit_repo.go)
├── temp/                               # [Phase 1–7 TEMPORARY, frozen after Phase 1] Electron/Python Strangler-Fig fallback (DELETE ENTIRELY at end of Phase 7)
└── tests/                              # [On-Demand] Cross-package E2E / eval suites (only *_test.go, non-library)
```

> **Why `core/cloud` + `DomainCloud = 8`**: Verified against Go 1.27.5 `go list std` (zero `cloud` packages in stdlib; avoids Go stdlib `sync` collision), maintains pure single-word package naming across every `core/*` package, and aligns package name 1:1 with `DomainCloud = 8`.

### 2.2 Locked `package core` Public Contract

Naming convention across `package core` (and future value-type helpers):
- **Constructors**: **`New<Type>(...)`**
- **Operations & Gates**: **`<Type><Action>(...)`** (no bare `Validate()` / `Valid()`; every `*Validate` uniformly returns `error`, `nil` = valid)

| File | Types & Interfaces | Constructors (`New<Type>`) | Operations & Validation (`<Type><Action>`) |
| :--- | :--- | :--- | :--- |
| **`core/core.go`** | `WittyDomain` (`0=System`, `1=Model`, `2=Session`, `3=Capsule`, `4=Harness`, `5=Tool`, `6=Memory`, `7=Fusion`, `8=Cloud`, `64=Plan`), `WittyKind`, `DataEmitter`, `DataEmitterFunc` | — | `WittyDomainValidate(d) error`<br>`WittyKindToDomain(k) WittyDomain`<br>`WittyKindValidate(k) error` |
| **`core/data_witty.go`** | `DataWitty`, `DataSequence` | `NewDataWitty(kind, sid, seq, payload)`<br>`NewDataSequence()` | `DataWittyValidate(d) error`<br>`(*DataSequence).Next(kind, sid, payload)`<br>`(*DataSequence).NextSeq() uint32` |
| **`core/data_local.go`** | `DataLocal` | `NewDataLocal(root)` | `DataLocalDefaultDir() (string, error)`<br>`(*DataLocal)` typed path & `EnsureBaseDirs()` methods (`SessionIndexDB`, `SessionSelfDB`, `SessionCurrentContext`, `SessionCurrentWindow`, `SessionContextShard`, `ProjectMetaFile`, `MemoryIndexDB`, `MemoryJournalFile`, `MemoryNoteFile`, `MemoryAssetDir`, `LogErrorFile`, `LogInfoFile`) |
| **`core/id_codec.go`** | `SessionID` (`xxxx-xxxx-xxxx` Base36)<br>`ProjectID` (`xxxx-xxxx` Base36)<br>`WorkspaceID` (`xxxx-xxxx` Base36)<br>`MemoryID` (`xxxx` Base36)<br>`UserID` (`xxxxxxxx` Base62) | `NewSessionID()`<br>`NewProjectID()`<br>`NewWorkspaceID()`<br>`NewMemoryID()` | `SessionIDParse` / `SessionIDValidate`<br>`ProjectIDParse` / `ProjectIDValidate`<br>`WorkspaceIDParse` / `WorkspaceIDValidate`<br>`MemoryIDParse` / `MemoryIDValidate`<br>`UserIDParse` / `UserIDValidate`<br>`DayFormat(t)` / `DayValidate(day)` |
| **`core/core_test.go`** | — | — | Consolidated white-box unit tests |

### 2.3 Strict Unidirectional Dependency DAG & Dual-Branch Entry Dispatch (Zero Import Cycles)

- **Dual-Branch Turn Dispatch** at host entry (`main.go` / `desktop/`):
  - **Single-Model branch**: routes **directly into `core/harness`** (independent since Phase 4; zero dependency on `core/fusion`).
  - **Multi-Model branch**: routes into **`core/fusion`** (Phase 7), which **depends downward on `core/harness`** to drive multiple coordinated agent seats.
  - `core/harness` **never** imports `core/fusion`.
- **Session-Driven Cloud Sync (`core/session` Runtime State Machine → `core/cloud`)**:
  - `core/cloud` sits cleanly at **Layer 1** (depending **only on `core`** + Go stdlib `net/http` — **zero** coupling to `core/provider` or `core/fusion`; proxy `*http.Client` and a tiny 2-method `Sealer` interface are injected by `main.go` at assembly time).
  - **`core/session`'s runtime state machine** (and memory sync hook) invokes `core/cloud` automatically according to session open / scroll / recall / idle state — so **any** session (pure chat, single-model Harness, or multi-model Fusion) gets identical Tier 0–2 lazy sync with priority preemption with zero import cycles.

| Layer | Packages | Allowed Internal Imports |
| :---: | :--- | :--- |
| **Layer 0** | `core`, `core/locale`, `core/provider` (`wire`, `api`, `gpt`, `grok`, `acp`) | **None** (Go stdlib only) |
| **Layer 1** | `core/capsule`, `core/sandbox`, `core/tool` (`browser`, `screen`), `core/memory`, **`core/cloud`** | `core` (+ `core/provider` for `capsule` neutral `Message` only; `tool` may import `sandbox`; **`cloud` has ZERO dependency on `provider`**) |
| **Layer 2** | `core/session`, `core/harness` | Layer 0–1 (`session` runtime state machine invokes `cloud`; `harness` may import `session`; `session` never imports `harness`) |
| **Layer 3** | `core/fusion` | Layer 0–2 (`fusion` depends on `harness` + `session`; neither `harness` nor `cloud` imports `fusion`) |
| **Layer 4** | `main.go`, `desktop/` (`aaf/`, `devapi/`, `service/`, `ui/`), `temp/` | Layer 0–3 (Mode Dispatch branches directly to `harness` for single-model OR `fusion` for multi-model) |

### 2.4 Per-Package Structural Rules (`docs/go_style_guide.md`)

1. **No `internal/`** anywhere in the repository.
2. **All Go package names** are single lowercase singular words (`core`, `locale`, `provider`, `capsule`, `session`, `harness`, `sandbox`, `tool`, `browser`, `screen`, `memory`, `cloud`, `fusion`, `desktop`, `temp`). Plural folders exist **only** for top-level non-build directories (`docs/`, `tests/`).
3. **One `<packageName>.go`** per package as a `.h`-style crisp contract header, paired with **one `<packageName>_test.go`** consolidating white-box unit tests with `// region ...` / `//endregion` markers.
4. **No `<packageName>_` stutter on package files**: name files concisely by role (`index.go`, `shard.go`, `history.go`, `stream.go`, `qos.go`), and use `<submodule>_<role>.go` (`snake_case.go`) only to cluster multi-file sub-modules inside a package (e.g. `core/data_local.go`, `core/data_witty.go`, `core/id_codec.go`, `acp/locate_windows.go`, `acp/locate_unix.go`).
5. **Mandatory bilingual comments** (English above, Chinese below) on every `struct`, `interface`, `func`, method, package-level `var`, and `const`.

---

## Appendix: Future Experimental Backlog (Strictly Excluded from Phases 1–8)

The following concepts were discussed during architecture exploration and are **explicitly NOT part of Phases 1–8**:
- **Experimental — 3-Tier Memory Scope Isolation & Workspace Agent Persona**: Binding distinct Agent identities (personas) and isolated memory scopes (`ws:<wid>` vs `proj:<pid>`) per Workspace, plus a strictly user-gated global `soul` memory tier with Curator promotion proposals. Revisit only after Phase 8 stabilizes.
