# WittyWorkGo — Locked Directory, `package core` & Storage Specification

> **P4.4 storage and compatibility baseline · 2026-12-30**
> Apply [P4.4 storage](#p44-layout) and [package ownership](#p44-dag) to new sessions. Keep the old readers for existing histories. See [validation evidence](p44_acceptance_report.md).
> Scope: Complete **Local UserData (`core.DataLocal`)** on-disk layout, **`package core` API contract**, **Tier 0–2 Cloud Sync model**, and **Go Repository (`WittyWorkGo/`)** package layout across Phases 1–8.  
> Hard Scope Rule: **Phases 1–8 contain ZERO experimental feature implementations.** Any experimental ideas (including PGV-dependent $Q/K/\text{Warm}$ dynamic scoring, Weekly Dreaming procedural skills, `HyperMemory`, and `WittyFabric`) are parked strictly in the Appendix outside the 8-phase roadmap.

---

## 1. Local UserData (`core.DataLocal`) Directory Specification

Default `DataLocal` root paths (resolved exclusively by `core/data_local.go` → `core.DataLocalDefaultDir()` / `core.NewDataLocal(root)`):
- **Windows**: `%AppData%\WittyCode`
- **macOS**: `~/Library/Application Support/WittyCode`
- **Linux**: `~/.config/WittyCode`

Naming rule: **all singular directory names** (`auth`, `cache`, `session`, `project`, `memory`, `log`, `workspace`, `asset`), uniform **`YYMMDD`** date buckets, and **zero cross-zone file references** between `session/`, `project/`, and `memory/`.

### 1.1 Final Locked Tree (2 Root Files + 7 Top-Level Directories)

```text
<DataRoot>/
├── settings.json                       # Global app preferences (interface: language/theme/fontFamily/monoFontFamily/fontSize/zoom, proxy, default model/permission; Phase 5 adds networkPolicy; zero secrets)
├── workspace.json                      # Logical Workspace definitions (wid, name, mounted [pid_1, pid_2...] pointers; 0 projects allowed)
├── auth/                               # [LOCAL ONLY — NEVER SYNC] Machine-bound SecretBox encrypted credentials, CLI paths & sealed security policies
│   ├── master.key                      # 256-bit random AES-GCM MasterKey wrapped via local host+user HKDF (default) or optional Phase 5 Argon2id Master Passphrase (0600; zero OS DPAPI/Keychain dependency)
│   ├── models.json                     # BYOK model definitions (with user-overridable contextWindow & reasoningEfforts)
│   ├── providers.json                  # BYOK provider endpoints & SecretBox encrypted key slots
│   ├── gpt/                            # ChatGPT Plan OAuth PKCE multi-account store (host.json, state.json, <cid>.json)
│   ├── grok.json                       # xAI Grok Build device-code OAuth sealed credential
│   ├── acp.json                        # Local ACP CLI binary paths, (path, mtime, size) fingerprints (P4) & toggles (Antigravity / Devin / Factory)
│   ├── mcp.json                        # [Phase 3.5/5] Custom MCP servers (SecretBox encrypted env/headers + Phase 5 SHA-256 pinned tool schemas)
│   ├── permissions.json                # [Phase 3.5 baseline / Phase 5 Layer 1 migration] SecretBox AEAD-sealed persistent command allow rules, repo-config authorizations & local Full-mode first-use unlock flag (anti-tamper)
│   └── account.json                    # [Phase 8] WittyCode cloud account token (UserID: 8-char case-sensitive Base62)
├── cache/                              # [LOCAL ONLY — NEVER SYNC] Local caches (NOTE: wallpaper/, avatar/, skill/ are PERMANENTLY EXEMPT from StorageAutoclean)
│   ├── model_spec.json                 # 24h TTL public OpenRouter model specs cache (lazy-fetched on demand in Personal mode; disabled in Strict/Offline mode)
│   ├── provider_models.json            # <1ms cold-start discovered provider/ACP model catalog snapshot
│   ├── acp_sessions.json               # Local v2 remote bindings, optional visibleBodies, sidecar offsets and seat totals
│   ├── attachment/                     # Decoded text under <sha256[:16]>.txt, with <sha256>.txt as a collision fallback
│   ├── wallpaper/                      # User-imported custom desktop wallpapers (protected from auto-clean)
│   ├── avatar/                         # User-imported custom agent avatars (protected from auto-clean)
│   ├── skill/                          # Locally installed / cached market SKILL.md packages (protected from auto-clean)
│   └── sync_cursor.db                  # [Phase 8] Local machine cloud sync cursor (deleting only triggers remote re-pull)
├── session/                            # [Phase 2] Self-contained session storage (NO separate output/ folder!)
│   ├── index.db                        # [Tier 0 SYNC metadata] Global sidebar catalog index (sid, title, wid, pid, meta_id, model_id, effort, permission_mode, updated_at, last_opened_at, pinned; rebuilt from session/*/session.json)
│   └── <sid>/                          # SessionID: 12-char lowercase Base36 (xxxx-xxxx-xxxx, Windows NTFS case-safe)
│       ├── session.json                # Authoritative selection (modelId, effort, contextWindow), promptState, usage and metadata
│       ├── session_self.db             # Disposable cursors, shard pointers, FTS5, tool_calls and index_versions
│       ├── current_context.jsonl       # [Tier 1 SYNC] Fixed-name active/compacted LLM context snapshot (neutral provider.Message)
│       ├── current_sse_ui.jsonl        # [Tier 1 SYNC] Structured UI render cache of latest 3 turns (instant open on new machine)
│       ├── hot_cache.json              # One recoverable failed or interrupted turn with trusted attachment references. Local only
│       ├── hot_cache_oversize.json     # [Phase 3.5 — LOCAL ONLY, NEVER SYNC] Preserved raw backup created only when an oversized legacy hot_cache.json user text must be degraded to avoid deadlock
│       ├── compact_checkpoint.json      # Local only, last completed summary prefix and recovery identity
│       ├── runtime/                     # Local only, private execution data keyed by turn and invocation
│       │   ├── change/                  # Per-instance change evidence and recovery barriers, independent of expiring logs
│       │   ├── T12.37.json              # Example invocation manifest, terminal status and instance identity
│       │   ├── T12.37.log               # Ordered stdout and stderr bytes
│       │   └── T12.37.seq               # Stream boundaries for that invocation
│       └── context.0000.jsonl          # [Tier 2 LAZY SYNC] Turns, receipts, switches, summaries and legacy tool_output
├── project/                            # [Phase 2 / 8] Physical per-project metadata (ProjectID: 8-char lowercase Base36 xxxx-xxxx)
│   └── <pid>/
│       └── meta.json                   # Local path mapping (local-only) + Phase 8 immutable MetaId & multi-signal fingerprint
├── memory/                             # [Phase 6 — Simplified Deterministic Local Memory] 100% self-contained cross-provider shared memory (L0 → L1 recall)
│   ├── index.db                        # L0 minimal core memory summary + YYMMDD + mid + source_sid + deterministic tags/scope + FTS5 trigram (PGV 1:1 schema)
│   ├── journal.jsonl                   # Append-only mutation & undo log (also Phase 8 incremental sync stream)
│   └── YYMMDD/                         # Self-contained daily memory bucket
│       ├── mem.ax82.md                 # L1 full Markdown memory + frontmatter + ./asset/... relative link (MemoryID: 4-char Base36)
│       └── asset/                      # Independent copied media blobs owned by that day's memory
│           └── <hash>.<ext>
├── log/                                # [LOCAL ONLY — NEVER SYNC] Level-split 2MB rolling diagnostic logs (sanitized, zero secrets)
│   ├── error.YYYYMMDD.0000.log         # Error-level rolling log shards (2MB per shard, 0-based)
│   └── info.YYYYMMDD.0000.log          # Info-level rolling log shards (2MB per shard, 0-based)
└── workspace/                          # [LOCAL ONLY — NEVER SYNC] Built-in local workspace root (exempt from app private-zone guard; never touched by auto-clean)
    └── default/                        # Shared default project directory (reserved ProjectID: defa-ult0) used by all unbound sessions; never deleted when sessions are deleted
```

### 1.2 Local-Only vs Tiered Cloud-Sync Boundary (Phase 8)

| Path | Sync Tier | Sync Mechanism & QoS Policy |
| :--- | :---: | :--- |
| `auth/` | **Never Sync** | Machine-bound `master.key`, sealed secrets, OS-specific CLI paths, local `permissions.json` (allow rules + Full unlock flag) & `mcp.json` |
| `cache/` | **Never Sync** | Local model data, ACP bindings, delivered-body digests and decoded `attachment/` files. Wallpaper, avatar and skill directories retain their existing cleanup exclusions |
| `log/` | **Never Sync** | Machine diagnostics only |
| `workspace/` | **Never Sync** | Built-in default project (`workspace/default/`, reserved ID `defa-ult0`) for unbound sessions; user files stay local and are never auto-cleaned |
| `session/<sid>/hot_cache.json` and `hot_cache_oversize.json` | **Never Sync** | Interrupted input and legacy backup. The pending identity and confirmation version have no on-disk fields |
| `session/<sid>/compact_checkpoint.json` | **Never Sync** | Completed summary progress and recovery inputs. Separate from failed turns and one-use permissions |
| `session/<sid>/runtime/` | **Never Sync** | Raw execution logs and local lookup metadata. Exclude from snapshots, Fork, exports and general cache rotation |
| `settings.json`, `workspace.json`, `project/<pid>/meta.json` | **Tier 0** | Lightweight config & `MetaId` / fingerprint (local disk paths stripped) |
| `session/<sid>/session.json` and `session/index.db` (logical catalog metadata) | **Tier 0 (Highest)** | The session header owns the model and effort. The sidebar index is derived. Future sync must respect the local-only cache boundary and avoid copying raw SQLite WAL files |
| `session/<sid>/current_context.jsonl` + `current_sse_ui.jsonl` | **Tier 1 (Instant Open)** | Tiny (`~10–40 KB` compressed/session); opening a session on a new machine pulls both in `3–5s` for immediate 3-turn UI rendering + instant continuation |
| `session/<sid>/context.0000.jsonl`.. | **Tier 2 (Reverse Lazy + Priority)** | Background trickle downloads shards in **reverse order** (newest first) while a session is open. On explicit user scroll or model `recall`, background trickle suspends immediately so the requested shard downloads with elevated priority. Immutable completed shards never re-upload. |
| `memory/` (`index.db`, `journal.jsonl`, `YYMMDD/`) | **Tier 0/1** | L0 index + remote PGV sync + self-contained daily L1 `.md` & `asset/` |

### 1.3 Phase 1 → Phase 7 Strangler-Fig Compatibility (`temp/` Period)

- During Phases 1–7 while `temp/` remains frozen as a legacy fallback/parity reference, Phase 1 files currently at `<DataRoot>/` root (`models.json`, `providers.json`, `master.key`, `chatgpt/`, `grok.json`, `model-specs-cache.json`, `chatgpt_prefs.json`, `antigravity_prefs.json`) remain compatible in-place so existing signed-in credentials never break.
- `core/data_local.go` (`core.DataLocal`) is the sole path resolver and handles smooth migration into `auth/` and `cache/` when `temp/` is deleted at the end of Phase 7 (or via one-time migration when Phase 2 activates `core.DataLocal`).

### 1.4 Context Sharding, Runtime Logs, SQLite Concurrency & Model Switching Rules

1. **Clean Separation: `session.json` (Metadata Truth) + `session_self.db` (Context Index) + `session/index.db` (Sidebar Catalog Index)**:
   - `session/<sid>/session.json` owns the current selection (`modelId`, `effort`, `contextWindow`), permission mode, usage ledger and optional `promptState`. The latter holds the opening block, segment fingerprints, absorbed-update boundary, update budget, attachment metadata and next file ID. A local path in an attachment entry is not evidence that another device can read it.
   - `session/index.db` mirrors catalog entries. A validated model change is published before inference, even if the upstream request later fails. Rebuilds preserve a saved selection, including its default effort. Historical execution records supply a fallback only for missing legacy selections.
   - `session/<sid>/session_self.db` holds `context_state`, `records` byte offsets, FTS5, `tool_calls` and `index_versions`. Session metadata belongs in `session.json`. Rebuild durable call identity and status from shards. Local log availability must be checked on the current machine.
   - `hot_cache.json` holds one recoverable turn. `pendingTurnId` is an in-memory identity of that failure. `retryVersion` is a separate one-use approval for a particular oversize preview. Neither belongs in a shard, sync record or provider request. Reopening the session instance restores the input and issues a fresh identity.
   - `cache/acp_sessions.json` stores the optional `visibleBodies` set for each remote binding. A digest is added only for trusted text actually retained by the remote session. Rebuild the set from retained content on a fresh session. Clear an obsolete binding after compaction changes the context. The 512-entry bounds apply to sidecar offsets and seat totals, not this set.
2. **Execution output and receipts** ([P4.2 contract](harness_p42_context.md))
   - `DataLocal.SessionRuntime` resolves the private per-session runtime directory. Stream the full log to disk, including output larger than 4 MiB. Keep process output out of the model transcript and the searchable index. Only the stable receipt and evidence actually returned on demand become conversation data.
   - The existing `StoreToolOutput` path for persisted `tool_output` records retains its 4 MiB cap. `PruneToolOutputs` preserves receipts and updates physical offsets. The runtime log path bypasses this truncation.
   - Release a successful zero-exit log after the turn commits and no reader or recovery state needs it. Keep failed, timed-out, cancelled and interrupted logs locally across restarts until explicit cleanup or session deletion. A missing log must not redirect to another invocation.
   - `DataLocal.SessionCheckpoint` stores the last valid cumulative summary and source identity. A committed compaction records the retained messages, commit ID and covered step. Recover interrupted writes from the durable record without appending the same compaction again.
3. **Shard rolling and record limits**
   - Number transcript shards from `context.0000.jsonl`. The target is 8 MiB. At 90% of that target, finish the current record and roll before the next one. If an append would exceed the 15.9 MiB ceiling on a nonempty shard, roll first.
   - Enforce the record budget on encoded bytes. Readers apply a 16 MiB limit. P4.4 blocks support plain or DEFLATE encoding. The [execution report](p44_acceptance_report.md) distinguishes logical size from disk allocation.
4. **Instant window rendering and history pagination**
   - Only the root writes `current_sse_ui.jsonl` for the latest three turns. Persistent child views load their own recent turns from authorized records. Each SID keeps a separate `current_context.jsonl` model projection.
   - Ordinary history scrolls back three turns at a time. Desktop repair can request one exact historical turn. The [delivery budget](desktop_design.md#p44-delivery) applies to desktop messages and is independent of storage record limits.
5. **Selection and admission** ([session contract](session_design.md#p41-retry))
   - Selecting B persists the choice immediately. Execution switches lazily. A bound request keeps its original target, while a later selection governs subsequent requests. Usage follows the model that executed.
   - Before Send, Steer or Retry starts, sanitize the history for the effective target. If compaction would evict a reusable body, include its projected replacement in the input check. ACP checks the possible resume and fresh branches separately.
   - Preserve the physical model window in metadata. Derive the effective budget with `ResolveWindowBudget`. A single oversized input follows P4.1 confirmation. With automatic summaries off, a switch that needs a smaller history requires a separate one-use `compactVersion`. Changing reasoning effort alone does not reset the opening or ACP binding.
6. **Memory L0 → L1 Self-Containment (Phase 6 Simplified Deterministic Scope)**:
   - **`memory/index.db`** stores the **L0 minimal core memory summary** + `day` (`YYMMDD`) + `mid` (4-char lowercase Base36, $36^4 = 1,679,616$/day) + `source_sid` (provenance pointer to session shards) + deterministic scope/tags + PGV-compatible `content_hash` / `revision` / `deleted_at` + FTS5 `trigram`. Fast retrieval scans L0 first without reading files.
   - Drilling into a hit resolves **`memory/<YYMMDD>/mem.<mid>.md`** (L1 full detail) deterministically from `day + mid`.
   - Attached media is copied independently into **`memory/<YYMMDD>/asset/`** and linked via relative `./asset/<file>`; `memory/` never references `session/` or `project/` files.
   - **Scope Boundary**: Phase 6 implements clean deterministic CRUD, FTS5 recall, provenance linking, and PGV-compatible ANSI SQL schema only — **excluding** PGV-dependent $Q/K/\text{Warm}$ online scoring and Weekly Dreaming procedural skill generation (parked in Appendix).
7. **SQLite Dual-Handle & Single-Writer Group-Commit Pattern (Phase 6+ Concurrency Rule)**:
   - Under `CGO_ENABLED=0` (`modernc.org/sqlite` in WAL mode), SQLite supports concurrent readers alongside a single writer when Go's `database/sql` pool does not serialize reads behind one connection.
   - Each concurrent local SQLite database (`memory/index.db`, and `session/index.db` / `session_self.db` under Phase 7 multi-seat load) applies the same **independent per-package dual-handle pattern** (without cross-domain imports from `core/session` or `core/capsule` into `core/memory`):
     1. **`writerDB`**: `SetMaxOpenConns(1)`, owned by a single background writer Goroutine draining a bounded MPSC channel into micro-batched `BEGIN IMMEDIATE ... COMMIT` transactions (eliminating `SQLITE_BUSY` contention and reducing `fsync` overhead).
     2. **`readerDB`**: read-only DSN (`mode=ro`), `SetMaxOpenConns(4..8)`, serving non-blocking concurrent FTS5 queries and UI pagination alongside background writes.

### 1.5 Windows / UNC `MAX_PATH` (260-Char) Budget

- For a 14-character session ID such as `a7k2-m9p4-x3q8`, `session/<sid>/current_context.jsonl` uses 44 characters and `session/<sid>/hot_cache_oversize.json` uses 46.
- `cache/attachment/<16 hex digits>.txt` uses 37 characters. A conflicting short name can require the 85-character full-digest path. Existing paths are verified before reuse.
- Count the actual root, separator, relative name and any temporary file suffix when checking path limits. User-selected repository paths and UNC roots vary.

<a id="p44-layout"></a>

### 1.6 P4.4 · one Root Capsule per persistent session tree

See the [execution design](harness_p44_loop.md#capsule) and [session contract](session_design.md#p44-session). The layout below supersedes the single-SID examples for persistent subtrees. Sections 1.1–1.5 describe the existing storage and synchronization boundaries.

```text
session/
├── index.db                       # Root session catalog
└── <RootSID>/
    ├── session.json               # Root metadata, selection and own usage
    ├── session_self.db            # Rebuildable root index, scoped by SID
    ├── context.NNNN.jsonl         # Root append stream, including persistent child records
    ├── current_context.jsonl      # Effective root model context
    ├── current_sse_ui.jsonl       # Only the root persists the three-turn UI projection
    ├── compact_checkpoint.json    # Optional local root checkpoint
    ├── runtime/                   # Private root logs and change evidence
    └── agent/
        └── <SID>/                 # Persistent child, at any logical depth
            ├── session.json       # Child metadata, parent reference, selection and own usage
            ├── current_context.jsonl
            ├── compact_checkpoint.json
            └── runtime/
```

- Keep child paths flat under the root. The parent SID records logical nesting. Extend `core.DataLocal` for these paths and check the actual length including runtime manifests and atomic replacement suffixes on Windows and UNC. Child directories do not create extra root catalog entries. Ephemeral QS work has no per-child tree, shard, index or UI snapshot. The parent records only the final result in history.
- Each persistent SID owns its effective input and recovery scope. Only the root stores `current_sse_ui.jsonl`. Load a child's latest three turns from authorized records when the sidebar opens. Migrate `current_window.jsonl` after validating the new projection. Preserve the original on failure. Keep legacy hot snapshots readable through idempotent recovery.
- The root writer orders physical records by `RecordSeq`. Scope turn numbers, paging, tool receipts, compaction and projection cursors by SID. Use `(sid, turn_seq, tool_index)` to resolve calls. A child must never read a sibling's content just because they share the same shard. `session_self.db` stores rebuildable pointers, small metadata and a search index. Verify hits against history without retaining a second searchable copy of the full text.
- Preserve the existing local-only rules. Uncommitted blocks are local recovery data. Publish only authorized, committed records and projections. A mixed shard containing uncommitted or out-of-scope records cannot be synced wholesale. The new root UI projection inherits the prior Tier 1 role. Logs, change evidence, checkpoints, indexes, Lattice pages and machine paths remain local.
- [Desktop delivery](desktop_design.md#p44-delivery) keeps the stream identity, part buffers, terminal checksums and render cursors in the host or UI. They add no file, database column or sync tier. The root UI projection contains structured recent messages. Repair reads one committed turn by its SID and logical turn number through the existing history API. Neither UI transport nor Markdown rendering consumes the Lattice budget.
- [Lattice](harness_p44_loop.md#lattice) manages the in-memory Step buffer. A block acknowledgement allows page reuse. Step completion allows continuation. Turn completion publishes the logical history once. Do not serialize a second copy of the accumulated Turn. Apply record limits after encoding and preserve random access across shard rolls. Any compressed representation requires a versioned reader and a tested migration path.
- [Drive](harness_p44_loop.md#drive) maps project versions and result references. Keep live project content at its source. Use verified immutable references or retain only the necessary historical payload for exact recovery. Do not introduce cross-zone raw path references, full project mirrors or per-session copies of shared cache entries. Track project outputs separately from application data.

---

## 2. Go Repository Directory Specification (`WittyWorkGo/`)

Module: `module wittycode` · Go `1.27` · `CGO_ENABLED=0` · Explicitly approved pure-Go dependencies:
1. `modernc.org/sqlite` (Phase 2+, active — SQLite & FTS5 `trigram`)
2. `github.com/wailsapp/wails/v3` (Phase 3+, active — Windows native WebView2 shell, isolated to `desktop/launch_windows.go`)
3. `golang.org/x/text` (Phase 3.5+, active — Layer 1 `core/tool/encoding.go` lossless text encoding detection & conversion)
4. `golang.org/x/crypto` (**Planned in Phase 5** — Layer 1 `core/safety/passphrase.go` optional Argon2id Master Passphrase key derivation)

### 2.1 Locked Repository Tree

```text
WittyWorkGo/
├── main.go                             # Single executable entrypoint (CLI / stdio host + Mode Dispatch; Phase 3+ native Wails v3 desktop + CLI assembly)
├── main_test.go                        # Entrypoint unit tests
├── go.mod / go.sum                     # Pure-Go approved allowlist only (CGO_ENABLED=0)
├── AGENTS.md                           # Iris persona, thinking style, working methods & Git craft
├── LICENSE / .gitignore / .gitattributes
├── .github/workflows/                  # ci.yml & release.yml (actions/checkout@v7 for Git SHA-256)
├── docs/                               # Architecture & design docs (non-build)
│   ├── asset/                          # Persona reference artwork referenced by AGENTS.md (non-build; never embedded)
│   ├── guideline.md                    # Authoritative project engineering rules, security & pre-push checks
│   ├── go_style_guide.md               # Go style, no-stutter snake_case.go & New<Type>/<Type><Action> naming rules
│   ├── layout_spec.md                  # This locked DataLocal + package core + Repository layout spec
│   ├── HANDOFF.md                      # Cross-machine status & next phase handoff
│   ├── provider_design.md              # Wire formats, ACP, cache routing and effective reasoning effort
│   ├── session_design.md               # Session lifecycle, retry identity and model selection
│   ├── desktop_design.md               # Native and loopback service contracts
│   ├── harness_design_v2.md            # Phase 4 roadmap and stage ownership
│   ├── harness_p41_prompt.md           # P4.1 prompt, budget and attachment specification
│   ├── p41_final_fix_report.md         # P4.1 offline acceptance and residual limits
│   ├── harness_p42_context.md          # Execution logs, recall, budgets and recovery
│   ├── p42_acceptance_report.md        # P4.2 implementation and acceptance evidence
│   ├── harness_p43_router.md            # Library, per-agent routing and admission
│   ├── p43_acceptance_report.md         # P4.3 acceptance evidence
│   ├── harness_p44_loop.md              # P4.4 single-Turn Loop and resource design
│   ├── p44_implementation_plan.md       # Implementation batches
│   ├── p44_provider_live_report.md      # Isolated, authorized provider checks
│   ├── p44_acceptance_report.md         # Execution, storage and memory evidence
│   ├── p44_desktop_stream_fix_plan.md   # Desktop delivery and rendering requirements
│   ├── p44_desktop_stream_acceptance.md # WebView2 and Desktop API evidence
│   ├── p44_desktop_stream_*.csv         # Original, matched before, after and comparison data
│   ├── fusion_discussion.md            # Phase 7 core/fusion pending discussion draft (to be locked as fusion_design.md)
│   └── ...                             # One <phase>_design.md per phase
├── core/                               # Domain kernel & packages (NO internal/, all single lowercase singular words)
│   ├── core.go                         # [Phase 2 — DONE] .h-style header: WittyDomain (0..9, DomainCloud=9, DomainPlan=64), WittyKind, DataEmitter
│   ├── core_test.go                    # [Phase 2 — DONE] Consolidated unit tests for package core
│   ├── data_local.go                   # [Phase 2/3.5 — DONE] DataLocal struct, DataLocalDefaultDir, NewDataLocal, safe typed path resolvers (incl. SessionHotCache)
│   ├── data_witty.go                   # [Phase 2 — DONE] DataWitty envelope, NewDataWitty, DataWittyValidate, DataSequence, NewDataSequence
│   ├── id_codec.go                     # [Phase 2 — DONE] SessionID / ProjectID / WorkspaceID / MemoryID / UserID + New*ID / *IDParse / *IDValidate + Day*
│   ├── settings.go                     # [Phase 2/3 — DONE] Strongly-typed settings.json, Load/SaveSettingsSection, workspace.json & project meta.json IO
│   ├── locale/                         # [Phase 1/3.5 — DONE] Layer 0 localization engine (locale.go, router.go w/ MountSurfaceFS, cli/*.md; zero desktop UI files in core/)
│   ├── provider/                       # [Phase 1/3.5 — DONE] Switcher, ModelData, SecretBox, Discovery, message.go, proxy_*.go (stdlib only; safety hooks injected at Layer 4)
│   │   ├── wire/                       # 3 streaming codecs + shared SSE frame reader (responses, chat, gemini, sse)
│   │   ├── api/                        # BYOK API backend & encrypted key store
│   │   ├── gpt/                        # ChatGPT Plan OAuth PKCE multi-account backend
│   │   ├── grok/                       # xAI Grok Build device-code OAuth backend
│   │   └── acp/                        # CLI process lifecycle, local resume evidence, branch estimation and sidecar telemetry
│   ├── capsule/                        # Layer 1 history, calls.go, projection.go, window and index recovery
│   ├── library/                        # Layer 1 resource ownership, FIFO, versions, mutation evidence and recovery
│   ├── session/                        # Layer 2 admission, runtime.go, log_query.go, compaction.go, steps.go and sync hooks
│   ├── harness/                        # Layer 2 prompt assembly and per-Turn Loop
│   ├── router/                         # [P4.4] Layer 2 decisions and direct action dispatch
│   ├── drive/                          # [P4.4] Layer 1 project map and result references
│   ├── lattice/                        # [P4.4] Layer 1 context cache budget and Step buffers
│   ├── filesystem/                     # [P4.4] Layer 0 file observations and bounded IO
│   ├── safety/                         # [Phase 3.5 baseline DONE — safety.go; Phase 5 expansion] Shell tokenizer & Ask/Auto/Full boundary (P3.5); egress gate, Argon2id passphrase, scrubber, Layer-1 permissions store & SHA-256 pinning (P5)
│   ├── sandbox/                        # [Phase 5 — Planned] Standalone OS-level sandbox isolation, <DataRoot>/auth/ read-block & System Memory Safe guards
│   ├── tool/                           # [Phase 3.5 DONE — encoding.go, media.go, proc_*.go; Phase 4–5] Lossless text codec, media budget/GIF/ffmpeg & console guards (P3.5); stateless incremental edit & WriteScope (P4), PermissionRouter, IO/Shell with session-owned runtime logs
│   │   ├── browser/                    # [Phase 5 — Planned] Off-screen Web-Browser automation
│   │   └── screen/                     # [Phase 5 — Planned] Computer Use & Off-Screen Testing
│   ├── memory/                         # [Phase 6 — Planned] Simplified deterministic local cross-provider shared memory & per-package SQLite dual-handle store
│   ├── fusion/                         # [Phase 7 — Planned] Multi-model orchestration on Harness and shared Drive integration
│   └── cloud/                          # [Phase 8 — Planned] Layer 1 cloud client driven by session runtime SyncDriver (cloud.go, auth.go, drive.go, meta.go, pgv.go, qos.go)
├── desktop/                            # [Phase 3–8] Wails v3 desktop host + UX-Reborn (P3 native base -> P4–P8 vertical UI per domain)
│   ├── desktop.go                      # Go desktop shell assembly, AssetHandler, lifecycle Close() (incl. SecretBox zeroing)
│   ├── assets.go                       # Safe /wallpaper/*, /avatar/* & /aaf-pack/*/avatar streaming, //go:embed ui/locale/*.md NewLocaleRouter + embedded SPA fallback
│   ├── logger.go                       # [Phase 3.5 — DONE] Sanitized 2 MiB rolling file logger under <DataRoot>/log/{info,error}.YYYYMMDD.XXXX.log
│   ├── launch_windows.go               # Sole file importing Wails v3.1.0 & //go:embed all:ui/dist
│   ├── win32_windows.go                # Pure-Go Win32 frameless resize, taskbar badge & window geometry helpers
│   ├── lock_windows.go / lock_unix.go  # Single-instance DataRoot & Windows GUI mutex guards
│   ├── launch_stub.go                  # Headless CI stub (non-desktop builds)
│   ├── desktop_test.go                 # Consolidated desktop shell & asset security tests
│   ├── aaf/                            # package aaf — external AAF companion bridge
│   ├── devapi/                         # package devapi — opt-in loopback --desktop-api dev HTTP+SSE bridge
│   ├── service/                        # package service — 5 pure-Go strongly-typed desktop services
│   └── ui/                             # Self-contained React 19 + TS + Vite frontend root
│       ├── asset/{icon,image,sound}/   # Categorized static media (zero uncategorized files or dead media)
│       ├── bridge/                     # Dual-transport Go <-> Frontend bridge & ?raw locale parser
│       ├── component/                  # Locked ADE UI components, modular settings/* tabs (P3.5 DONE) & tokens.css
│       ├── locale/                     # Canonical Desktop UI & service Markdown catalogs (en-US.md, zh-CN.md)
│       └── src/                        # React application root (App.tsx, main.tsx)
├── scripts/                            # Automated verification & auto-clean build scripts (verify_gates.ps1, build_desktop.ps1, audit_repo.go)
├── temp/                               # [Phase 1–7 TEMPORARY, frozen after Phase 1] Electron/Python Strangler-Fig fallback (DELETE ENTIRELY at end of Phase 7)
└── tests/                              # Cross-package tests including harness_p41_test.go and harness_native_test.go
```

> `core/cloud` retains its package name. P4.3 inserted Library at domain 5 and moved the unused Tool, Memory, Fusion and Cloud domains to 6 through 9. Previously registered events keep their numbers.

### 2.2 Locked `package core` Public Contract

Naming convention across `package core` (and future value-type helpers):
- **Constructors**: **`New<Type>(...)`**
- **Operations & Gates**: **`<Type><Action>(...)`** (no bare `Validate()` / `Valid()`; every `*Validate` uniformly returns `error`, `nil` = valid)

| File | Types & Interfaces | Constructors (`New<Type>`) | Operations & Validation (`<Type><Action>`) |
| :--- | :--- | :--- | :--- |
| **`core/core.go`** | `WittyDomain` (`0=System`, `1=Model`, `2=Session`, `3=Capsule`, `4=Harness`, `5=Library`, `6=Tool`, `7=Memory`, `8=Fusion`, `9=Cloud`, `64=Plan`), `WittyKind`, `DataEmitter`, `DataEmitterFunc` | — | `WittyDomainValidate(d) error`<br>`WittyKindToDomain(k) WittyDomain`<br>`WittyKindToGroup(k) uint16`<br>`WittyKindValidate(k) error` |
| **`core/data_witty.go`** | `DataWitty`, `DataSequence` | `NewDataWitty(kind, sid, seq, payload)`<br>`NewDataSequence()` | `DataWittyValidate(d) error`<br>`(*DataSequence).Next(kind, sid, payload)`<br>`(*DataSequence).NextSeq() uint32` |
| **`core/data_local.go`** | `DataLocal` | `NewDataLocal(root)` | `DataLocalDefaultDir() (string, error)`<br>`(*DataLocal)` typed path & `EnsureBaseDirs()` methods (`AuthGPTDir`, `AuthMCPFile`, `AuthPermissionsFile`, `WorkspaceRootDir`, `DefaultWorkspaceDir`, `SessionIndexDB`, `SessionMetaFile`, `SessionSelfDB`, `SessionCurrentContext`, `SessionCurrentWindow`, `SessionHotCache`, `SessionHotCacheOversize`, `SessionRuntime`, `SessionCheckpoint`, `SessionContextShard`, `ProjectMetaFile`, `MemoryIndexDB`, `MemoryJournalFile`, `MemoryNoteFile`, `MemoryAssetDir`, `CacheAttachmentDir`, `CacheAttachmentFile`, `CacheWallpaperDir`, `CacheAvatarDir`, `CacheSkillDir`, `CacheProviderModelsFile`, `CacheACPSessionsFile`, `LogErrorFile`, `LogInfoFile`) |
| **`core/id_codec.go`** | `SessionID` (`xxxx-xxxx-xxxx` Base36)<br>`ProjectID` (`xxxx-xxxx` Base36; reserved `DefaultProjectID = "defa-ult0"`)<br>`WorkspaceID` (`xxxx-xxxx` Base36)<br>`MemoryID` (`xxxx` Base36)<br>`UserID` (`xxxxxxxx` Base62) | `NewSessionID()`<br>`NewProjectID()` *(skips `DefaultProjectID`)*<br>`NewWorkspaceID()`<br>`NewMemoryID()` | `SessionIDParse` / `SessionIDValidate`<br>`ProjectIDParse` / `ProjectIDValidate`<br>`WorkspaceIDParse` / `WorkspaceIDValidate`<br>`MemoryIDParse` / `MemoryIDValidate`<br>`UserIDParse` / `UserIDValidate`<br>`DayFormat(t)` / `DayValidate(day)` |
| **`core/core_test.go`** | — | — | Consolidated white-box unit tests |

The [P4.4 event design](harness_p44_loop.md#events) keeps `WittyKind` as `uint16` and the maximum domain at 64. Registered domains are 30 Router, 31 Drive, 32 Lattice and 33 FileSystem. The public names and paths in the table above describe the current registry.

### 2.3 Strict Unidirectional Dependency DAG & Dual-Branch Entry Dispatch (Zero Import Cycles)

- **Dual-Branch Turn Dispatch** at host entry (`main.go` / `desktop/`):
  - **Single-model path through P4.3.** The desktop injects a prompt resolver into `core/session`. Session owns the active operation and asks Capsule for projections and durable snapshots. See [P4.2](harness_p42_context.md) and the [shared Library and Router](harness_p43_router.md). P4.4 connects one Loop per Turn as described below.
  - **Multi-Model branch**: routes into **`core/fusion`** (Phase 7), which **depends downward on `core/harness`** to drive multiple coordinated agent seats.
  - `core/harness` **never** imports `core/fusion`.
- **Dependency Inversion for Layer 0 `core/provider` ↔ Layer 1 `core/safety`**:
  - `core/provider` stays strictly at Layer 0 (Go stdlib only) and **never** imports `core/safety`. Outbound `EgressCheck func(*url.URL) error` and Master Passphrase key-unsealing hooks are injected into `core/provider` by `main.go` / `desktop` at assembly time.
- **Session-Driven Cloud Sync (`core/session` Runtime State Machine → `core/cloud`)**:
  - `core/cloud` sits cleanly at **Layer 1** (depending **only on `core`** + Go stdlib `net/http` — **zero** coupling to `core/provider`, `core/safety`, `core/memory`, or `core/fusion`; proxy `*http.Client` and a tiny 2-method `Sealer` interface are injected by `main.go` at assembly time).
  - **`core/session`'s runtime state machine** (and memory sync hook) invokes `core/cloud` automatically according to session open / scroll / recall / idle state — so **any** session (pure chat, single-model Harness, or multi-model Fusion) gets identical Tier 0–2 lazy sync with priority preemption with zero import cycles.

| Layer | Packages | Allowed Internal Imports |
| :---: | :--- | :--- |
| **Layer 0** | `core`, `core/locale`, `core/provider` (`wire`, `api`, `gpt`, `grok`, `acp`) | Go stdlib only (`core`: none; `core/locale`: `core`; `core/provider`: `core`, `core/locale`) |
| **Layer 1** | `core/library`, **`core/safety`**, `core/capsule`, `core/sandbox`, `core/tool` (`browser`, `screen`), `core/memory`, **`core/cloud`** | `core`, `core/locale` (`library`, `tool` and `safety` are independent peers. Only `capsule` imports `core/provider` for neutral messages here; `core/tool` imports only `core`, `core/locale`, `core/tool/*` per `scripts/audit_repo.go`; **`cloud` has ZERO dependency on `provider`, `safety`, `memory`, or `fusion`**; `capsule` never imports `memory`) |
| **Layer 2** | `core/session`, `core/harness` | Session and Harness can use `core/library`. Session uses lower layers and a resolver callback. It never imports `harness` or `memory`. Harness may use `session`, `tool` and `safety`. Neither depends on `fusion` |
| **Layer 3** | `core/fusion` | Layer 0–2 (`fusion` depends on `harness` + `session`; neither `harness` nor `cloud` imports `fusion`) |
| **Layer 4** | `main.go`, `desktop/` (`aaf/`, `devapi/`, `service/`, `ui/`), `temp/` | Layer 0–3 (Mode Dispatch branches directly to `harness` for single-model OR `fusion` for multi-model) |

<a id="p44-dag"></a>

#### P4.4 dependencies

The [routing contract](harness_p44_loop.md#routing) preserves the preceding layers. The [import audit](../scripts/audit_repo.go) checks the registered package boundaries. Hosts wire dependencies through small consumer-owned interfaces.

| Layer | Target responsibility |
|---|---|
| 0 | `core/filesystem` provides platform-specific observation, range reads, append, atomic replacement and bounded IO scheduling. It has no session or policy knowledge. `core/provider` retains the protocol boundary. |
| 1 | Tool, Safety, Library, Drive, Lattice and Capsule are peers. Library owns borrow and version state. FileSystem supplies observations. Drive owns map metadata. Lattice manages memory. Capsule owns context and persistence semantics. No peer orchestrates another. |
| 2 | Session declares a single-Turn runner and controls admission. Harness implements the runner with one Loop per Turn. Harness invokes `core/router` for decisions and direct dispatch. Router owns no Loop and never imports Harness or Session. Session never imports Harness. |
| 3–4 | Fusion remains a future consumer. The host wires services, lifetimes and delivery. No external dispatcher bypasses Router to orchestrate the peer modules. |

### 2.4 Per-Package Structural Rules (`docs/go_style_guide.md`)

1. **No `internal/`** anywhere in the repository.
2. **All Go package names** are single lowercase singular words (`core`, `locale`, `provider`, `capsule`, `session`, `harness`, `safety`, `sandbox`, `tool`, `browser`, `screen`, `memory`, `cloud`, `fusion`, `desktop`, `temp`). Plural folders exist **only** for top-level non-build directories (`docs/`, `tests/`, `scripts/`).
3. **One `<packageName>.go`** per package as a `.h`-style crisp contract header, paired with **one `<packageName>_test.go`** consolidating white-box unit tests with `// region ...` / `//endregion` markers.
4. **No `<packageName>_` stutter on package files**: name files concisely by role (`index.go`, `shard.go`, `history.go`, `stream.go`, `encoding.go`, `qos.go`), and use `<submodule>_<role>.go` (`snake_case.go`) only to cluster multi-file sub-modules inside a package (e.g. `core/data_local.go`, `core/data_witty.go`, `core/id_codec.go`, `acp/locate_windows.go`, `acp/locate_unix.go`).
5. **Mandatory bilingual comments** (English above, Chinese below) on every `struct`, `interface`, `func`, method, package-level `var`, and `const`.

---

## Appendix: Future Experimental Backlog (Strictly Excluded from Phases 1–8)

The following concepts were explored during long-term architecture research and are **explicitly NOT part of Phases 1–8** (to be revisited only after Phase 8 stabilizes):

1. **Experimental — 3-Tier Memory Scope Isolation & Workspace Agent Persona**: Binding distinct Agent identities (personas) and isolated memory scopes (`ws:<wid>` vs `proj:<pid>`) per Workspace, plus a strictly user-gated global `soul` memory tier with Curator promotion proposals.
2. **Experimental — `HyperMemory` (PGV H-Space Projection, $Q/K/\text{Warm}$ Online Evolution & Weekly Dreaming Procedural Skills)**: Upgrading Phase 6/8 deterministic memory into full `HyperMemory` backed by PostgreSQL + pgvector (`PGV`), including UserSpace projection $P_{u,s}$ & dynamic $W_q$ activation, version-scoped $Q_i$ online quality learning with `Error × Warm` negative-feedback acceleration, and Weekly Dreaming extraction of high-$Q/K$ trajectories into transparent internal procedural skills.
3. **Experimental — `WittyFabric` Distributed Personal Domain Experts (`HyperExpert` + `HyperNexus`)**: Sequence-level distillation and local orchestration of specialized lightweight 4B–8B domain experts (e.g., Python/Math experts deployed on consumer multi-GPU workstations) unified with `HyperNexus` cognition control and `HyperMemory`.
4. **Future Enterprise Tier — System-Wide Managed Policy & Hardware KMS**: OS-protected read-only `policy.json` (`ProgramData` / `/etc`), hardware KMS private keys, 2FA, and ISO/SOC enterprise audit reporting.
