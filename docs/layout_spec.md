# WittyWorkGo — Locked Directory & Storage Specification

> Status: **LOCKED** (2026-12-12)  
> Scope: Complete **UserData (`DataRoot`)** on-disk layout and **Go Repository (`WittyWorkGo/`)** package layout across Phases 1–8.  
> Hard Scope Rule: **Phases 1–8 contain ZERO experimental feature implementations.** Any experimental ideas are parked strictly in the Appendix outside the 8-phase roadmap.

---

## 1. UserData (`DataRoot`) Directory Specification

Default `DataRoot` paths (resolved exclusively by `core/userdata_layout.go`):
- **Windows**: `%AppData%\WittyCode`
- **macOS**: `~/Library/Application Support/WittyCode`
- **Linux**: `~/.config/WittyCode`

Naming rule: **all singular directory names** (`auth`, `cache`, `session`, `project`, `memory`, `log`, `output`, `asset`), uniform **`YYMMDD`** date buckets, and **zero cross-zone file references** between `session/`, `project/`, and `memory/`.

### 1.1 Final Locked Tree (2 Root Files + 6 Top-Level Directories)

```text
<DataRoot>/
├── settings.json                       # Global app preferences (theme, language, proxy, default model/permission; zero secrets)
├── workspace.json                      # Logical Workspace definitions (name, mounted [pid_1, pid_2...] pointers; 0 projects allowed)
├── auth/                               # [LOCAL ONLY — NEVER SYNC] Machine-bound SecretBox encrypted credentials & local CLI paths
│   ├── master.key                      # 256-bit AES-GCM master key wrapped to local host+user (0600)
│   ├── models.json                     # BYOK model definitions
│   ├── providers.json                  # BYOK provider endpoints & SecretBox encrypted key slots
│   ├── gpt/                            # ChatGPT Plan OAuth PKCE multi-account store (host.json, state.json, <cid>.json)
│   ├── grok.json                       # xAI Grok Build device-code OAuth sealed credential
│   ├── acp.json                        # Local ACP CLI binary paths & toggles (Antigravity / Devin / Factory)
│   └── account.json                    # [Phase 6] WittyCode cloud account token (UserID: 8-char case-sensitive Base62)
├── cache/                              # [LOCAL ONLY — NEVER SYNC] Disposable rebuildable caches
│   ├── model_spec.json                 # 24h TTL public OpenRouter model specs cache (window / efforts / cost)
│   └── sync_cursor.db                  # [Phase 6] Local machine sync cursor (deleting only triggers remote re-pull)
├── session/                            # [Phase 2] Self-contained per-session storage
│   ├── catalog.db                      # [LOCAL ONLY] Lightweight sidebar cache (sid, title, wid, pid, meta_id, updated_at, pinned)
│   └── <sid>/                          # SessionID: 12-char lowercase Base36 (xxxx-xxxx-xxxx, Windows NTFS case-safe)
│       ├── index.db                    # Per-session SQLite (modernc.org/sqlite): shard/offset pointers + FTS5 trigram + nullable meta_id
│       ├── current_context.jsonl       # Fixed-name active/compacted context snapshot (neutral provider.Message)
│       └── context.0001.jsonl          # Append-only verbatim context shards (letter-prefixed, 32MB/90% roll)
├── project/                            # [Phase 2 / 4 / 6] Physical per-project storage (1 project = 1 short pid)
│   └── <pid>/
│       ├── meta.json                   # Local path mapping (local-only) + Phase 6 immutable MetaId & multi-signal fingerprint
│       └── output/
│           └── YYMMDD/                 # Eager-externalized tool outputs > 4K tokens (pruned oldest-first via Storage Manager UI)
│               └── out_<hash>.dat
├── memory/                             # [Phase 5] 100% self-contained cross-provider local shared memory
│   ├── memory.db                       # SQLite: mid, day (YYMMDD), source_sid (provenance only), ranking, FTS5
│   ├── journal.jsonl                   # Append-only mutation & undo log (also Phase 6 incremental sync stream)
│   └── YYMMDD/                         # Self-contained daily memory bucket
│       ├── mem.ax82.md                 # Markdown + frontmatter + text summary + relative ./asset/... link (mid = 4-char Base36)
│       └── asset/                      # Independent copied media blobs owned by that day's memory
│           └── <hash>.<ext>
└── log/                                # [LOCAL ONLY — NEVER SYNC] Rolling local diagnostic logs (sanitized, zero secrets)
    └── witty.YYMMDD.log
```

### 1.2 Local-Only vs Cloud-Sync Boundary (Phase 6–7)

| Path | Local-Only (Never Sync) | Cloud-Syncable (P6–7) | Notes |
| :--- | :---: | :---: | :--- |
| `auth/` | ✅ | ❌ | Machine-bound `master.key`, secrets, OS-specific CLI paths |
| `cache/` | ✅ | ❌ | Fully disposable & rebuildable |
| `log/` | ✅ | ❌ | Machine diagnostics only |
| `session/catalog.db` | ✅ | ❌ | Rebuilt automatically from `session/*/index.db` |
| `project/<pid>/output/` | ✅ (Default) | Optional | Pruned oldest-first via Storage Manager UI |
| `settings.json` | Machine paths stripped | ✅ | Cross-device preferences |
| `workspace.json` | — | ✅ | Logical workspace & project pointer grouping |
| `session/<sid>/` | — | ✅ | `current_context.jsonl`, `context.*.jsonl`, metadata (`index.db` rebuildable) |
| `project/<pid>/meta.json` | Local disk path stays local | ✅ (`MetaId` + fingerprint) | Supports Git and non-Git project matching across machines |
| `memory/` | — | ✅ | `YYMMDD/` (Markdown + `asset/`), `journal.jsonl`, remote PGV index |

### 1.3 Phase 1 → Phase 8 Strangler-Fig Compatibility (`temp/` Period)

- During Phases 1–7 while `temp/` coexists with legacy Python, Phase 1 files currently at `<DataRoot>/` root (`models.json`, `providers.json`, `master.key`, `chatgpt/`, `grok.json`, `model-specs-cache.json`, `chatgpt_prefs.json`, `antigravity_prefs.json`) remain compatible in-place so existing signed-in credentials never break.
- `core/userdata_layout.go` is the sole path resolver and handles smooth migration into `auth/` and `cache/` when `temp/` is retired in Phase 8 (or via one-time migration when Phase 2 activates `userdata_layout.go`).

### 1.4 Context Sharding, Lazy Loading, Externalization & Model Switching Rules

1. **Two-Tier Per-Session Storage**:
   - `session/<sid>/index.db` stores lightweight metadata, byte-offset pointers `(shard, offset, length)`, FTS5 `trigram` index, and nullable `meta_id TEXT DEFAULT ''` ONLY — **never** verbatim transcripts or large tool outputs.
   - `session/catalog.db` holds only sidebar display fields so startup never scans all sessions; deleting it triggers automatic rebuild from `session/*/index.db`.
2. **Eager Tool-Output Externalization (`> 4K tokens`)**:
   - Any tool output exceeding **4K tokens** is written directly to `project/<pid>/output/YYMMDD/out_<hash>.dat`, leaving only a minimal receipt (status + pointer) in context.
3. **Shard Rolling (`32MB / 90% / 63.9MB / 64MB`)**:
   - Shard filenames are letter-prefixed (`context.0001.jsonl`, `context.0002.jsonl`, ...).
   - Target shard size: **32 MB**. When reaching **90% (`28.8 MB`)**, finish writing the current JSONL line intact, then open the next shard for the subsequent record (every JSONL record stays intact within one shard).
   - Hard single-file ceiling: **63.9 MB**; reader single-read ceiling: **64 MB**. (Because `> 4K` outputs are eagerly externalized, the `28.8 MB → 63.9 MB` headroom is ample without extra pre-roll heuristics.)
4. **Window Activation Lazy Pagination**:
   - Activating a session window seeks only the latest **3 turns** via `index.db` byte offsets; scrolling up loads **3 additional turns** per page.
5. **Same-Session Cross-Model Switching (`A → B`)**:
   - Switching the model dropdown does not fire background calls; trigger lazily when the user sends a message.
   - Read neutral `current_context.jsonl` + `provider.SanitizeHistory`.
   - If it fits **Model B**'s context window: send directly to **B** (zero compaction, never call **A**).
   - If it exceeds **B**'s window: run compaction using **Model B** at its **normal quality reasoning level** (never force `EffortOff`, never call dead/quota-exhausted Model **A**), update `current_context.jsonl`, then handle the user's request.
6. **Memory Self-Containment (Phase 5)**:
   - `memory/` never references files inside `session/` or `project/`.
   - Media attached to a memory note is copied independently into `memory/YYMMDD/asset/` and referenced via relative `./asset/<file>` from `memory/YYMMDD/mem.xxxx.md` (`mid`: 4-char lowercase Base36, $36^4 = 1,679,616$ per day).
   - `memory.db` stores `source_sid` strictly as provenance metadata; deleting old sessions or outputs never breaks any memory.

### 1.5 Windows / UNC `MAX_PATH` (260-Char) Budget

- Longest relative path across the entire `DataRoot`: `project\p7k2-m9p4\output\261212\out_9f86d081.dat` (**48 chars**).
- Standard Windows AppData (`C:\Users\Ryuji\AppData\Roaming\WittyCode`, 39 chars): worst-case **88 / 260 (34%)**.
- Deep Enterprise UNC (`\\corp-nas-01.internal.local\homes\ryuji\AppData\Roaming\WittyCode`, 68 chars): worst-case **117 / 260 (45%)**.

---

## 2. Go Repository Directory Specification (`WittyWorkGo/`)

Module: `module wittycode` · Go `1.27` · `CGO_ENABLED=0` · Sole approved 3rd-party dependency: `modernc.org/sqlite` (starting Phase 2).

### 2.1 Locked Repository Tree

```text
WittyWorkGo/
├── main.go                             # Single executable entrypoint (CLI / stdio host; Phase 8 desktop + CLI assembly)
├── main_test.go                        # Entrypoint unit tests
├── go.mod / go.sum                     # Stdlib + modernc.org/sqlite (P2+)
├── AGENTS.md                           # Cross-machine agent & developer hard rules
├── LICENSE / .gitignore / .gitattributes
├── .github/workflows/                  # ci.yml & release.yml (actions/checkout@v7 for Git SHA-256)
├── docs/                               # Architecture & design docs (non-build)
│   ├── go_style_guide.md               # Go style, naming, error & test rules
│   ├── layout_spec.md                  # This locked DataRoot + Repository layout spec
│   ├── HANDOFF.md                      # Cross-machine status & next phase handoff
│   ├── provider_design.md              # Phase 1 design spec
│   └── ...                             # One <phase>_design.md per phase
├── core/                               # Domain kernel & packages (NO internal/, all lowercase singular names)
│   ├── core.go                         # [P2 Base] package core: WittyData, WittyDomain (0..64), WittyKind (1000/domain), Sink
│   ├── data_gate.go                    # [P2 Base] ID generation & format/invariant validation (Base36 SID/MID, Base62 UID, Domain/Kind gate)
│   ├── userdata_layout.go              # [P2 Base] Single source of truth for all DataRoot paths & safe path join
│   ├── core_test.go                    # Consolidated unit tests for package core
│   ├── provider/                       # [Phase 1 — DONE] Switcher, ModelData, SecretBox, Discovery (stdlib only)
│   │   ├── wire/                       # 5 streaming codecs (responses, chat, anthropic, bedrock, gemini)
│   │   ├── api/                        # BYOK API backend & encrypted key store
│   │   ├── gpt/                        # ChatGPT Plan OAuth PKCE multi-account backend
│   │   ├── grok/                       # xAI Grok Build device-code OAuth backend
│   │   └── acp/                        # Stateless ACP CLI host (Antigravity / Devin / Factory)
│   ├── capsule/                        # [Phase 2 — NEXT] Context engineering (Basis, index.db, 32MB shards, >4K output store, Compact, Recall)
│   ├── session/                        # [Phase 2 — NEXT] Session lifecycle, single-stream WittyData SSE, catalog.db, 3-turn lazy load, A→B switch
│   ├── harness/                        # [Phase 3] Router, Loop Control, Asking, Fallback, Plan/Goal, Self-Pushing
│   ├── tool/                           # [Phase 3–4] PermissionRouter (AlwaysAsk/Automatic/Full; P3 runs Full), basic IO/Shell, memguard
│   │   ├── sandbox/                    # [Phase 4] OS-level sandbox isolation & System Memory Safe guards
│   │   ├── browser/                    # [Phase 4] Off-screen Web-Browser automation
│   │   └── screen/                     # [Phase 4] Computer Use & Off-Screen Testing
│   ├── memory/                         # [Phase 5] Local cross-provider shared memory (memory.db, journal.jsonl, YYMMDD/asset)
│   ├── cloudsync/                      # [Phase 6] User login, Project MetaId, remote PGV, Git/WebDAV/GDrive/OneDrive/Dropbox/iCloud/WittyCloud
│   └── fusion/                         # [Phase 7] Multi-model seat orchestration & Fusion Drive (Bring Your Work Anywhere)
├── desktop/                            # [Phase 8] Wails v3 desktop host + UX-Reborn frontend (converges WittyChat + WittyCode)
│   ├── desktop.go
│   ├── desktop_test.go
│   └── frontend/
├── temp/                               # [Phase 1–7 TEMPORARY] Electron/Python Strangler-Fig bridge (DELETE ENTIRELY in Phase 8)
└── tests/                              # [On-Demand] Cross-package E2E / eval suites (only *_test.go, non-library)
```

> **Why `core/cloudsync` (not `core/sync` or `core/cloud`)**: Verified against Go 1.27.5 `go list std` (`sync`, `sync/atomic`, `internal/sync`) — `core/cloudsync` completely avoids Go stdlib `sync` import-alias friction and generic `cloud` variable shadowing while keeping `core.DomainSync = 8` on the event bus.

### 2.2 Strict Unidirectional Dependency DAG (Zero Import Cycles)

| Layer | Packages | Allowed Internal Imports |
| :---: | :--- | :--- |
| **Layer 0** | `core`, `core/provider` (`wire`, `api`, `gpt`, `grok`, `acp`) | **None** (Go stdlib only) |
| **Layer 1** | `core/capsule`, `core/tool` (`sandbox`, `browser`, `screen`), `core/memory` | `core` (+ `core/provider` for `capsule`) |
| **Layer 2** | `core/session`, `core/harness` | Layer 0–1 (`harness` may import `session`; `session` never imports `harness`) |
| **Layer 3** | `core/cloudsync`, `core/fusion` | Layer 0–2 (`fusion` may import `cloudsync`; `cloudsync` never imports `fusion`) |
| **Layer 4** | `main.go`, `desktop/`, `temp/` | Layer 0–3 |

### 2.3 Per-Package Structural Rules (`docs/go_style_guide.md`)

1. **No `internal/`** anywhere in the repository.
2. **All Go package names** are single lowercase singular words (`core`, `provider`, `capsule`, `session`, `harness`, `tool`, `sandbox`, `browser`, `screen`, `memory`, `cloudsync`, `fusion`, `desktop`, `temp`). Plural folders exist **only** for top-level non-build directories (`docs/`, `tests/`).
3. **One `<packageName>.go`** per package declaring core interfaces, structs, and public entrypoints.
4. **One `<packageName>_test.go`** per package consolidating white-box unit tests with `// region ...` / `//endregion` markers.
5. **Mandatory bilingual comments** (English above, Chinese below) on every `struct`, `interface`, `func`, method, package-level `var`, and `const`.

---

## Appendix: Future Experimental Backlog (Strictly Excluded from Phases 1–8)

The following concepts were discussed during architecture exploration and are **explicitly NOT part of Phases 1–8**:
- **Experimental — 3-Tier Memory Scope Isolation & Workspace Agent Persona**: Binding distinct Agent identities (personas) and isolated memory scopes (`ws:<wid>` vs `proj:<pid>`) per Workspace, plus a strictly user-gated global `soul` memory tier with Curator promotion proposals. Revisit only after Phase 8 stabilizes.
