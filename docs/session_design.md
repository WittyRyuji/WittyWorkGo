# Phase 2 架构与实施计划：`core` + `core/capsule` + `core/session`

> 状态：**已落地并同步至 Phase 3.5（Updated 2026-12-21）**  
> 依赖基线：[docs/layout_spec.md](layout_spec.md) · [docs/go_style_guide.md](go_style_guide.md) · [docs/guideline.md](guideline.md)  
> 约束：`CGO_ENABLED=0`，本阶段仅引入纯 Go `modernc.org/sqlite`（仅用于 `core/capsule` 与 `core/session`；`package core` 保持 100% 标准库零外部依赖；全仓纯 Go 依赖总清单见 `docs/guideline.md`）。

---

## 1. 总体分层与依赖 DAG（严格单向无环）

```text
Layer 4 (未来消费方):  main.go · desktop/ (Phase 3 Wails v3)
                              │
                              ▼
Layer 2:                core/session
              (状态机 · index.db · 单流 DataWitty SSE · 懒切换 A→B · SyncDriver 钩子)
                       │                     │                    │
                       ▼                     ▼                    ▼
Layer 1:          core/capsule               │         (可选注入 SyncDriver,
            (8MB/90% 分片 · session_self.db  │          P2–P7 本地空实现,
             3轮窗口 · Mask/Compact · Recall)│          P8 接入 core/cloud)
                  │            │             │
                  ▼            ▼             ▼
Layer 0:        core      core/provider   core/locale
            (纯标准库内核) (中性 ModelData) (多端词表路由)
```

**核心架构不变量**：
1. **零厂商泄漏**：`core/capsule` 与 `core/session` 仅消费 `provider.Message`、`provider.ModelData`、`provider.Switcher` 与 `provider.SanitizeHistory`，绝不直接依赖 `api` / `gpt` / `grok` / `acp` / `wire`。
2. **DB 轻量化红线**：`session/index.db` 与 `session/<sid>/session_self.db` 绝不存放大正文或原始工具输出；正文与 `>4K token` 工具输出统一顺序追加到 `context.XXXX.jsonl` 分片，DB 只存 `(shard, offset, length)` 字节指针与 FTS5 `trigram` 倒排索引。
3. **单一真相与零旧壳补丁**：Phase 2 全程通过纯 Go 单元测试与离线模拟后端验证，**不向已冻结的 `temp/` 追加任何补丁**；所有契约直接面向 Phase 3 Wails v3 原生桌面端。

---

## 2. 三个包的文件清单与公开契约

### 2.1 Step 2A · `core/`（`package core` — Layer 0 纯标准库内核）

| 文件 | 核心类型 / 接口 | 构造与值函数 (`New<Type>` / `<Type><Action>`) | 职责 |
| :--- | :--- | :--- | :--- |
| **`core/core.go`** | `WittyDomain` (`uint8`: `0=System`, `1=Model`, `2=Session`, `3=Capsule`, `4=Harness`, `5=Tool`, `6=Memory`, `7=Fusion`, `8=Cloud`, `64=Plan`)<br>`WittyKind` (`uint16`, 每域 1,000 槽)<br>`DataEmitter`, `DataEmitterFunc`<br>包级哨兵错误 | `WittyDomainValidate(d) error`<br>`WittyKindToDomain(k) WittyDomain`<br>`WittyKindValidate(k) error`<br>`(WittyDomain).String() string` | `.h` 风格总契约头；注册 Phase 2 所需的 `System` / `Model` / `Session` / `Capsule` 事件号常量 |
| **`core/data_witty.go`** | `DataWitty` (`Seq uint32`, `Timestamp uint32`, `Kind WittyKind`, `Domain WittyDomain`, `SessionID SessionID`, `Payload any`)<br>`DataSequence` (原子单调发号器) | `NewDataWitty(kind, sid, seq, payload) (DataWitty, error)`<br>`DataWittyValidate(d) error`<br>`NewDataSequence() *DataSequence`<br>`(*DataSequence).Next(kind, sid, payload) (DataWitty, error)`<br>`(*DataSequence).NextSeq() uint32` | 统一紧凑事件信封与线程安全单调序号生成器；强制约束 `WittyKindToDomain(Kind) == Domain` |
| **`core/data_local.go`** | `DataLocal` (唯一本地数据根路径解析器) | `DataLocalDefaultDir() (string, error)`<br>`NewDataLocal(root string) (*DataLocal, error)`<br>`(*DataLocal).EnsureBaseDirs() error`<br>全套强类型路径方法：`SettingsFile`, `WorkspaceFile`, `AuthDir`, `AuthGPTDir`, `AuthMCPFile`, `AuthPermissionsFile`, `CacheDir`, `CacheWallpaperDir`, `CacheAvatarDir`, `CacheSkillDir`, `CacheProviderModelsFile`, `CacheACPSessionsFile`, `SessionDir`, `SessionIndexDB`, `SessionMetaFile`, `SessionSelfDB`, `SessionCurrentContext`, `SessionCurrentWindow`, `SessionHotCache`, `SessionContextShard`, `ProjectDir`, `ProjectMetaFile`, `MemoryIndexDB`, `MemoryJournalFile`, `MemoryNoteFile`, `MemoryAssetDir`, `LogErrorFile`, `LogInfoFile` | 锁定 `DataRoot`（2 根文件 + 6 单数目录），内置 ID 校验杜绝路径穿越，保障 Windows 260 字符 `MAX_PATH` 预算（最长相对路径 44 字符） |
| **`core/id_codec.go`** | `SessionID` (12位 Base36 `xxxx-xxxx-xxxx`)<br>`ProjectID` / `WorkspaceID` (8位 Base36 `xxxx-xxxx`)<br>`MemoryID` (4位 Base36 `xxxx`)<br>`UserID` (8位区分大小写 Base62 `xxxxxxxx`) | `NewSessionID()`, `NewProjectID()`, `NewWorkspaceID()`, `NewMemoryID()`<br>`*IDParse(raw) (T, error)` / `*IDValidate(id) error`<br>`DayFormat(t time.Time) string` / `DayValidate(day string) error` | 基于 `crypto/rand` 生成跨平台安全 ID（NTFS 大小写不敏感安全），所有 `*Validate` 统一返回 `error` |
| **`core/settings.go`** | `Settings` (含 `InterfaceSettings`: `Language` 默认 `en-US`, `Theme`, `FontFamily`, `MonoFontFamily`, `FontSize`, `Zoom`; `Proxy`; `Defaults`)<br>`WorkspaceDocument` / `WorkspaceEntry`<br>`ProjectMeta` (`ProjectID`, `LocalPath`, `MetaID`, `Fingerprint`) | `DefaultSettings() Settings`<br>`LoadSettings(path) (Settings, error)` / `SaveSettings(path, s) error`<br>`LoadWorkspaces(path) (WorkspaceDocument, error)` / `SaveWorkspaces(...)`<br>`LoadProjectMeta(path) (ProjectMeta, error)` / `SaveProjectMeta(...)` | 为 Phase 2 `session` 与 Phase 3 Wails 桌面端提供唯一强类型配置/工作区/项目元数据读写（保留未知旧字段并原子落盘） |
| **`core/core_test.go`** | — | — | 汇总表驱动白盒单测（ID 编解码与碰撞边界、Domain/Kind 校验、DataLocal 路径与穿越防护、Settings 原子读写） |

---

### 2.2 Step 2B · `core/capsule/`（`package capsule` — Layer 1 上下文工程）

> 依赖：`wittycode/core`、`wittycode/core/provider`、`modernc.org/sqlite`

| 文件 | 核心类型 / 接口 | 关键方法 | 职责与硬指标 |
| :--- | :--- | :--- | :--- |
| **`capsule/capsule.go`** | `Capsule`, `Config`, `Summarizer` 接口, `Record`, `RecordKind`, `TurnRecord`, `ToolOutputRecord`, `ToolReceipt`, `CompactionRecord`, `WindowTurn`, `WindowBlock` | `New(cfg Config) (*Capsule, error)`<br>`(*Capsule).Close() error`<br>`(*Capsule).AppendTurn(ctx, turn) (ShardPointer, bool, error)`<br>`(*Capsule).StoreToolOutput(ctx, turnSeq, callID, toolName, statusCode, ok, rawBody) (ToolReceipt, bool, error)`<br>`(*Capsule).Messages() ([]provider.Message, error)` | 包契约入口与主控协调；串联分片写入、索引更新、活跃上下文与 3 轮窗口同步 |
| **`capsule/shard.go`** | `shardWriter`, `ShardPointer` (`Shard uint32`, `Offset int64`, `Length uint32`), `PruneStats` | `AppendRecord(rec Record) (ShardPointer, error)`<br>`ReadRecordAt(ptr ShardPointer) (Record, error)`<br>`ScanShard(shard uint32, fn) error`<br>`TruncateToolOutput(raw string) (string, bool)`<br>`(*Capsule).PruneToolOutputs(ctx, keepRecentTurns int) (PruneStats, error)` | **0-based `context.0000.jsonl` 滚卷策略**：<br>• 目标 **8 MB**，达 **90% (`7.2 MB`)** 在写完当前记录后滚动至下一分片<br>• 写入前防御性检查：非空分片若 `written + len > 15.9 MB` 先滚卷<br>• 单文件硬上限 **15.9 MB**，单次读取安全闸门 **16 MB**<br>• 单条工具输出 **4 MB 硬顶**（超长首尾截断并标 `[truncated]`）；`>4K token` 正文落分片、活跃上下文仅留最小回执 `ToolReceipt`<br>• **存储裁剪规则**：清理旧工具正文时**始终保留最小回执**并重写分片同步更新指针 |
| **`capsule/index.go`** | `selfIndex` (`*sql.DB` + `session.json`), `SearchHit`, `SessionHeader` | `openSelfIndex(dbPath, metaPath, sid)`<br>`ReadHeaderFromDir(dir, sid)`<br>`InsertRecord(ptr, rec, searchableText)`<br>`LookupTurnPointers(beforeTurnSeq, limit)`<br>`SearchFTS(query, limit) ([]SearchHit, error)`<br>`RebuildIndex(ctx) (int, error)` | 职责解耦：<br>• **`session/<sid>/session.json`**：会话基本信息唯一真相源（标题、模型/`Fusion`、档位、权限、置顶、Token 累计账本、轮数、时间戳），原子写盘且肉眼可读；旧库兜底回读采用 `mode=ro`（无 `-wal` 时附加 `immutable=1`）杜绝残留侧文件<br>• **`session/<sid>/session_self.db`**（WAL + `busy_timeout=5000`）：纯可抛弃重建的上下文索引库（`context_state` 分片游标 + `(shard_no, byte_offset, byte_len)` 指针表 + FTS5 `trigram` 倒排），删库后从 `context.*.jsonl` 一键 100% 无损重建 |
| **`capsule/window.go`** | `WindowPage` (`Turns []WindowTurn`, `HasMore bool`, `OldestTurnSeq uint32`) | `(*Capsule).LoadWindow() (WindowPage, error)`<br>`(*Capsule).LoadPageBefore(beforeTurnSeq uint32, pageSize int) (WindowPage, error)`<br>`(*Capsule).WriteCurrentContext(msgs []provider.Message) error`<br>`(*Capsule).ReadCurrentContext() ([]provider.Message, error)` | • 原子维护 `current_context.jsonl`（中性 `provider.Message` 快照，Tier 1 秒开续聊）<br>• 原子维护 `current_window.jsonl`（最新 **3 轮**结构化 UI 渲染缓存，Tier 1 零扫描渲染）<br>• 上滑翻页每次通过 `session_self.db` 字节偏移向前回溯 **3 轮**（`pageSize` 默认 3） |
| **`capsule/history.go`** | `MaskConfig`, `MaskResult`, `CompactRequest`, `CompactResult`, `HistoryQuery`, `HistoryExcerpt`, `HistoryResult` | `EstimateTokens(text string) int`<br>`EstimateMessagesTokens(msgs []provider.Message) int`<br>`(*Capsule).MaskOldToolResults(cfg MaskConfig) (MaskResult, error)`<br>`(*Capsule).Compact(ctx, req CompactRequest, sum Summarizer) (CompactResult, error)`<br>`(*Capsule).SearchHistory(ctx, req HistoryQuery) (HistoryResult, error)` | **会话历史双向生命周期**：<br>• 下放方向：保守 UTF-8 Token 估算、旧工具掩码、注入 `Summarizer` 摘要压缩并刷新 `current_context.jsonl`<br>• 检索方向：预算受控冷分片原文检索（FTS5 `trigram` 命中 → 按最新优先 `ReadRecordAt` 精确 seek → 去重已交付 ID → 扣减预算 → 返回带溯源摘录，与 Phase 6 `core/memory` 的 `Recall` 彻底去歧义） |
| **`capsule/capsule_test.go`** | — | — | 汇总白盒单测（8MB/90%/15.9MB/16MB 边界、4MB 工具截断、裁剪保留回执、FTS5 中英历史检索、损坏 DB 重建、3 轮窗口与翻页、Mask/Compact/SearchHistory 预算门禁） |

---

### 2.3 Step 2C · `core/session/`（`package session` — Layer 2 会话运行时）

> 依赖：`wittycode/core`、`wittycode/core/provider`、`wittycode/core/capsule`、`modernc.org/sqlite`

| 文件 | 核心类型 / 接口 | 关键方法 | 职责与规则 |
| :--- | :--- | :--- | :--- |
| **`session/session.go`** | `Manager`, `ManagerConfig`, `Session`, `State` (`Idle`/`Running`/`Compacting`/`Switching`/`Closed`), `SendRequest`, `CatalogEntry`, `TokenLedger` | 包级 `.h` 风格契约头（类型定义、哨兵错误、状态常量与会话读访问器） | 声明 `core/session` 对外契约与状态枚举，零冗余业务实现 |
| **`session/manager.go`** | `Manager` CRUD & 生命周期方法 | `NewManager(cfg) (*Manager, error)`<br>`(*Manager).Create / Open / List / Rename / Pin / Archive / Fork / Delete / Close` | 管理 `session/index.db` 侧栏目录、多会话句柄池、软删除防复活与空闲附件卸载 |
| **`session/turn.go`** | 单槽流式执行与时间序 `timeline` 组装 | `(*Session).Send / Retry / Cancel`<br>`(*Session).executeTurn` | 单会话单活槽位执行、有界内存流式采集、完成下沉 Capsule 与异常原子回写 `HotCache` |
| **`session/steer.go`** | FIFO 引导队列、停止竞态防漏与活跃热回合视图 | `(*Session).Steer`<br>`(*Session).TakePendingSteer`<br>`(*Session).PushFrontPendingSteer`<br>`(*Session).SendPendingSteer`<br>`(*Session).Cancel(pendingClientIDs...) []string` | 按先进先出维护待执行引导切片：活跃回合正常结束、安全点让位或失败后均顺序续跑下一条引导（撞上 `ErrSessionBusy` 时放回队首；后续引导不打断执行中的引导回合）；点击停止时清空未开跑与在途延迟引导并按序返回未开跑 `ClientMessageID` 供前端退回输入框（进程退出/关闭会话时排队引导仅存内存、不跨重启保存） |
| **`session/ledger.go`** | `TokenLedger`（含 `SubInput/SubOutput/SubCached/SubCacheWrite`）, `ModelTokenTotals` | `(*TokenLedger).RecordTurnUsageForModel`<br>`(*Session).Usage() TokenLedger` | 跨模型、跨重启的累计 Token 账本与分模型明细序列化，精确守恒 `L1 Own = Total - Sub`（跨 3 轮分页、换模型与 `Model: "inherit"` 零漂移） |
| **`session/hot_cache.go`** | `HotCache`, `PendingTurnSummary` | `appendBoundedString`<br>`persistHotCacheAtomic` / `loadHotCacheFile` | 单轨本机独占 `hot_cache.json` 原子读写与带/不带附件原地重试 |
| **`session/index.go`** | `catalogDB` (`*sql.DB`), `ListFilter` | `openCatalogDB(path) (*catalogDB, error)`<br>`Upsert(entry CatalogEntry) error`<br>`List(filter) ([]CatalogEntry, error)`<br>`RebuildFromSessions(ctx, local) (int, error)` | 管辖 `session/index.db` 侧栏目录索引（`sid, title, wid, pid, meta_id, model_id, effort, permission_mode, updated_at, last_opened_at, created_at, pinned, archived, turn_count`），启动 `<1ms` 无需遍历子目录；损坏时自动扫描 `session/*/session.json` 重建 |
| **`session/stream.go`** | `StreamBridge`, `SSEEncoder` | `NewStreamBridge(sid, seq, emit) *StreamBridge`<br>`(*StreamBridge).EmitModelData(d provider.ModelData) error`<br>`(*StreamBridge).EmitEvent(kind core.WittyKind, payload any) error`<br>`EncodeSSE(w io.Writer, evt core.DataWitty) error` | **标准化单流 `DataWitty` 下行编码**：将 `provider.ModelData` 与会话/胶囊状态变更统一封装为有序 `core.DataWitty` 推向单条消费流（与 `wire/sse.go` 上行流解析清晰区分） |
| **`session/switch.go`** | `SwitchTarget` (`ModelID`, `Origin`, `Effort`, `ContextWindow`, `Caps`), `SwitchOutcome` | `(*Session).SelectModel(target SwitchTarget)`<br>`(*Session).prepareModelBeforeSend(ctx, emit) (SwitchOutcome, error)` | **同会话懒切换 `A → B`**：<br>1. 下拉选 B 仅记录待切换目标（零网络/零磁盘开销）<br>2. 真正 `Send` 时读中性 `current_context.jsonl` + `provider.SanitizeHistory`<br>3. 装得下 B 窗口 → 直接发给 B（零压缩、绝不调 A）<br>4. 超出 B 窗口 → 使用 **B 自身的正常推理质量档位**调用 `Capsule.Compact`（**绝不强行 `EffortOff`，绝不调用已失效/超额的模型 A**），更新 `current_context.jsonl` 后继续回答 |
| **`session/sync.go`** | `SyncDriver` 接口, `SyncEvent`, `NopSyncDriver` | `OnSessionOpen(ctx, sid)`<br>`OnTurnCommitted(ctx, sid, latestShard)`<br>`OnScrollMiss(ctx, sid, shard)`<br>`OnHistoryMiss(ctx, sid, shard)`<br>`OnCatalogChanged(ctx, sid)` | 为 Phase 8 `core/cloud` 预留的极简驱动契约（5 个事件钩子），Phase 2–7 默认注入 `NopSyncDriver`，Phase 8 无缝接入 Tier 0–2 同步与高优按需拉取 |
| **`session/session_test.go`** | — | — | 汇总集成单测（使用内存假 `StreamBackend`/`AgentBackend`：完整 `Send → DataWitty SSE → 落盘 → 重开 3 轮窗口 → 上滑分页`、跨模型 Token 账本、懒切换 `A→B` 直发与 B 正常质量压缩、损坏 `index.db` 自动重建、`SyncDriver` 钩子断言） |

---

## 3. SQLite 与 PostgreSQL / pgvector（PGV）1:1 兼容表结构

为保证 Phase 8 迁移/同步到云端 PostgreSQL + pgvector（PGV）时**零表结构改造、零字段重命名、零冲突重写**，所有本地 SQL 严格遵循以下兼容军规：
1. **禁用 SQLite 专有语法**：严禁使用 `AUTOINCREMENT`、`WITHOUT ROWID`、`INSERT OR REPLACE`、`GLOB`；统一采用 ANSI 标准 `ON CONFLICT (...) DO UPDATE SET ...`。
2. **避开 PostgreSQL 保留字**：指针列统一命名为 **`shard_no`、`byte_offset`、`byte_len`**（绝不用 PG 保留字 `offset`）。
3. **跨库一致数据类型**：文本用 `TEXT`，64 位整数与 Unix 时间戳用 `BIGINT`（仅 `records.seq` 使用 SQLite `INTEGER PRIMARY KEY` 以便 FTS5 `rowid` 1:1 映射，对应云端 `BIGINT`），布尔统一用 `BOOLEAN NOT NULL DEFAULT FALSE`。
4. **原生支持 Tier 0 同步与 PGV 增量向量化**：
   - `sessions` 表与 `session/<sid>/session.json`（旧库回退表 `session_header` 已迁移退役）均内置 `revision BIGINT`（单调同步版本）与 `deleted_at BIGINT`（软删除墓碑，防跨机复活）；
   - `records` 内置 `content_hash TEXT`（SHA-256 摘要，Phase 8 云端 PGV 可据此跳过未变更记录的重复 Embedding 计算）；
   - 本地 `records_fts` 仅作为端侧离线检索辅助索引，云端 PGV 侧直接以 `(user_id, sid, seq)` 外挂 `embedding vector(N)` 列与 HNSW 索引即可，业务表零改动。

### 3.1 全局侧栏目录：`session/index.db`（对应云端 PGV `sessions` 表）
```sql
CREATE TABLE IF NOT EXISTS sessions (
    sid             TEXT PRIMARY KEY,                 -- 12-char Base36 xxxx-xxxx-xxxx（云端加 user_id 联合主键）
    title           TEXT NOT NULL DEFAULT '',
    wid             TEXT NOT NULL DEFAULT '',         -- 8-char WorkspaceID（可选）
    pid             TEXT NOT NULL DEFAULT '',         -- 8-char ProjectID（可选）
    meta_id         TEXT NOT NULL DEFAULT '',         -- Phase 8 项目级不可变 MetaId
    model_id        TEXT NOT NULL DEFAULT '',         -- 当前会话选型（"Fusion" 或具体 ModelID）
    effort          TEXT NOT NULL DEFAULT '',         -- 当前推理档位
    permission_mode TEXT NOT NULL DEFAULT '',         -- 当前会话执行权限（ask / auto / full）
    turn_count      BIGINT NOT NULL DEFAULT 0,
    pinned          BOOLEAN NOT NULL DEFAULT FALSE,
    archived        BOOLEAN NOT NULL DEFAULT FALSE,
    revision        BIGINT NOT NULL DEFAULT 1,        -- Tier 0 单调同步版本号
    created_at      BIGINT NOT NULL,                  -- Unix 秒
    updated_at      BIGINT NOT NULL,                  -- Unix 秒
    last_opened_at  BIGINT NOT NULL DEFAULT 0,        -- 上次打开 Unix 秒
    deleted_at      BIGINT NOT NULL DEFAULT 0         -- 0=活跃，>0=软删除 Unix 秒
);
CREATE INDEX IF NOT EXISTS idx_sessions_list ON sessions (deleted_at, archived, pinned DESC, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_proj ON sessions (pid, deleted_at, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_meta ON sessions (meta_id, deleted_at, updated_at DESC);
```

### 3.2 单会话基本信息与 Context 索引：`session.json` + `hot_cache.json` + `session_self.db`
- `session/<sid>/session.json`：唯一可读的会话基本信息真相源（`sid, title, wid, pid, metaId, modelId, effort, permissionMode, turnCount, pinned, archived, revision, usage, createdAt, updatedAt, lastOpenedAt, deletedAt`）。
- `session/<sid>/hot_cache.json`：本机独占（Never Sync）的单轮断点热缓存，仅在失败/取消/正常退出时由单协程原子 `f.Sync -> f.Close -> os.Rename` 落盘，支持“带附件重试 / 仅重试文本”。
- `session/<sid>/session_self.db`（纯可重建 Context 索引库，对应云端 PGV `session_records`）：
```sql
-- 仅保存与 context.*.jsonl 分片强绑定的游标（可从分片 100% 无损重建）
CREATE TABLE IF NOT EXISTS context_state (
    sid             TEXT PRIMARY KEY,
    active_shard    BIGINT NOT NULL DEFAULT 0,        -- 当前活跃 0-based 分片号
    last_turn_seq   BIGINT NOT NULL DEFAULT 0,        -- 最新 1-based 回合号
    compaction_upto BIGINT NOT NULL DEFAULT 0         -- 已压缩覆盖的最高回合号
);

-- 不可变分片指针表（绝不存大正文；云端 PGV 直接复用全列并挂载 vector(N) 列）
CREATE TABLE IF NOT EXISTS records (
    seq          INTEGER PRIMARY KEY,             -- 1-based 会话内单调序号（无 AUTOINCREMENT，PG 对应 BIGINT）
    sid          TEXT NOT NULL,                   -- 冗余会话 ID，便于直接同步到云端 PGV 多租户表
    turn_seq     BIGINT NOT NULL,                 -- 1-based 回合序号
    kind         TEXT NOT NULL,                   -- turn | tool_output | compaction | switch
    role         TEXT NOT NULL DEFAULT '',
    shard_no     BIGINT NOT NULL,                 -- 0-based 分片编号 (0000 -> 0)
    byte_offset  BIGINT NOT NULL,                 -- 分片内起始字节偏移（避开 PG 保留字 offset）
    byte_len     BIGINT NOT NULL,                 -- JSONL 行字节长度（含换行）
    content_hash TEXT NOT NULL DEFAULT '',        -- 文本 SHA-256 摘要（云端 PGV 增量向量去重键）
    pruned       BOOLEAN NOT NULL DEFAULT FALSE,  -- 工具正文是否已被存储管理器裁剪（回执永留）
    created_at   BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_records_turn  ON records (turn_seq DESC, seq DESC);
CREATE INDEX IF NOT EXISTS idx_records_shard ON records (shard_no, byte_offset);

-- 端侧离线全文索引（不直接同步到云端；rowid 与 records.seq 严格 1:1 对应）
CREATE VIRTUAL TABLE IF NOT EXISTS records_fts USING fts5(
    content,
    tokenize = 'trigram'
);
```

---

## 4. `DataWitty` Phase 2 事件号规划

延续 `core.WittyDomain` 每域 1,000 槽规则（`WittyKindToDomain(kind) == domain`）：

| Domain | 槽位范围 | Phase 2 首批注册常量 |
| :--- | :--- | :--- |
| `DomainSystem (0)` | `0–999` | `KindSystemError (1)`, `KindSystemNotice (2)` |
| `DomainModel (1)` | `1000–1999` | `KindModelStarted (1001)`, `KindModelTextDelta (1002)`, `KindModelTextDone (1003)`, `KindModelReasonDelta (1004)`, `KindModelReasonDone (1005)`, `KindModelToolBegun (1006)`, `KindModelToolDone (1007)`, `KindModelToolProgress (1008)`, `KindModelUsage (1009)`, `KindModelFinished (1010)` |
| `DomainSession (2)` | `2000–2999` | `KindSessionCreated (2001)`, `KindSessionOpened (2002)`, `KindSessionState (2003)`, `KindSessionTurnStart (2004, 携带 ClientMessageID)`, `KindSessionTurnDone (2005)`, `KindSessionSwitched (2006)`, `KindSessionTitled (2007)`, `KindSessionWindow (2008)` |
| `DomainCapsule (3)` | `3000–3999` | `KindCapsuleShardRolled (3001)`, `KindCapsuleMasked (3002)`, `KindCapsuleCompactStart (3003)`, `KindCapsuleCompactDone (3004)`, `KindCapsuleRecalled (3005)`, `KindCapsulePruned (3006)` |

---

## 5. 分步实施与验收门禁

1. **Step 2A — `package core`**：
   - 实现 `core.go`、`data_local.go`、`data_witty.go`、`id_codec.go`、`settings.go`、`core_test.go`。
   - 验收：`CGO_ENABLED=0 go test -cover ./core` 全绿，零外部依赖。
2. **Step 2B — 引入 `modernc.org/sqlite` + `package core/capsule`**：
   - 执行 `go get modernc.org/sqlite`，验证 `windows/amd64`、`darwin/arm64`、`linux/amd64` 均在 `CGO_ENABLED=0` 下通过交叉编译。
   - 实现 `capsule.go`、`shard.go`、`index.go`、`window.go`、`history.go`（整合压缩与召回）、`capsule_test.go`。
   - 验收：分片滚卷阈值（`7.2MB / 15.9MB / 16MB`）、`4MB` 工具截断、裁剪保留回执、FTS5 中英 `trigram` 召回、损坏 DB 重建、3 轮窗口与翻页全部通过。
3. **Step 2C — `package core/session`**：
   - 实现 `session.go`、`manager.go`、`turn.go`、`steer.go`、`ledger.go`、`hot_cache.go`、`index.go`、`stream.go`、`switch.go`、`sync.go`、`session_test.go`。
   - 验收：完整流式回合 → `DataWitty` SSE → 持久化重开 → 懒切换 `A→B`（直发 + B 正常质量压缩）→ 跨模型 Token 账本 → `index.db` 重建 → `SyncDriver` 钩子验证。
4. **全仓门禁**：
   - 全文件双语注释审计（英上中下，0 遗漏）
   - `gofmt -w .` & `go vet ./...`
   - `CGO_ENABLED=0 WITTYCODE_OFFLINE=1 go test -cover -count=1 ./...`
   - 三平台交叉编译通过后，汇报并等待确认提交 `dev`。
