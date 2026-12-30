# 会话运行时与存储设计 · core、capsule、session

> 2026-12-30 · [P4.4 会话执行](#p44-session) 已接入。保留 [Retry](#p41-retry) 和 [P4.2 上下文](#p42-session) 契约。[验收记录](p44_acceptance_report.md)。
> 依赖基线：[docs/layout_spec.md](layout_spec.md) · [docs/go_style_guide.md](go_style_guide.md) · [docs/guideline.md](guideline.md)  
> 约束：`CGO_ENABLED=0`，本阶段仅引入纯 Go `modernc.org/sqlite`（仅用于 `core/capsule` 与 `core/session`；`package core` 保持 100% 标准库零外部依赖；全仓纯 Go 依赖总清单见 `docs/guideline.md`）。

---

## 1. 总体分层与依赖 DAG（严格单向无环）

本节与第 2 节文件表保留早期接口及实现基线。P4.4 的现行分层与迁移见[会话接入](#p44-session)和[包依赖](layout_spec.md#p44-dag)。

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
1. **依赖边界。** `core/session` 和 `core/capsule` 只依赖中立的 Provider 类型、能力与接口。桌面服务注入 `PromptResolver`，由 `core/harness` 完成装配。会话包不直接引用 `harness`、`api`、`gpt`、`grok`、`acp` 或 `wire`。
2. **数据归属。** `session/index.db` 管理侧栏。`session/<sid>/session_self.db` 索引分片位置、可检索文本和逐次调用元数据。原始会话消息写入 `context.XXXX.jsonl`。新工具的 stdout 和 stderr 只存于本机 `runtime/`，不得复制到历史、FTS5 或摘要断点。
3. **单一真相与零旧壳补丁**：Phase 2 全程通过纯 Go 单元测试与离线模拟后端验证，**不向已冻结的 `temp/` 追加任何补丁**；所有契约直接面向 Phase 3 Wails v3 原生桌面端。

---

## 2. 三个包的文件清单与公开契约

### 2.1 Step 2A · `core/`（`package core` — Layer 0 纯标准库内核）

| 文件 | 核心类型 / 接口 | 构造与值函数 (`New<Type>` / `<Type><Action>`) | 职责 |
| :--- | :--- | :--- | :--- |
| **`core/core.go`** | `WittyDomain` (`uint8`: `0=System`, `1=Model`, `2=Session`, `3=Capsule`, `4=Harness`, `5=Library`, `6=Tool`, `7=Memory`, `8=Fusion`, `9=Cloud`, `64=Plan`)<br>`WittyKind` (`uint16`, 每域 1,000 槽)<br>`DataEmitter`, `DataEmitterFunc`<br>包级哨兵错误 | `WittyDomainValidate(d) error`<br>`WittyKindToDomain(k) WittyDomain`<br>`WittyKindValidate(k) error`<br>`(WittyDomain).String() string` | `.h` 风格总契约头；注册 Phase 2 所需的 `System` / `Model` / `Session` / `Capsule` 事件号常量 |
| **`core/data_witty.go`** | `DataWitty` (`Seq uint32`, `Timestamp uint32`, `Kind WittyKind`, `Domain WittyDomain`, `SessionID SessionID`, `Payload any`)<br>`DataSequence` (原子单调发号器) | `NewDataWitty(kind, sid, seq, payload) (DataWitty, error)`<br>`DataWittyValidate(d) error`<br>`NewDataSequence() *DataSequence`<br>`(*DataSequence).Next(kind, sid, payload) (DataWitty, error)`<br>`(*DataSequence).NextSeq() uint32` | 统一紧凑事件信封与线程安全单调序号生成器；强制约束 `WittyKindToDomain(Kind) == Domain` |
| **`core/data_local.go`** | `DataLocal` (唯一本地数据根路径解析器) | `DataLocalDefaultDir() (string, error)`<br>`NewDataLocal(root string) (*DataLocal, error)`<br>`(*DataLocal).EnsureBaseDirs() error`<br>全套强类型路径方法：`SettingsFile`, `WorkspaceFile`, `AuthDir`, `AuthGPTDir`, `AuthMCPFile`, `AuthPermissionsFile`, `CacheDir`, `CacheAttachmentDir`, `CacheAttachmentFile`, `CacheWallpaperDir`, `CacheAvatarDir`, `CacheSkillDir`, `CacheProviderModelsFile`, `CacheACPSessionsFile`, `SessionDir`, `SessionIndexDB`, `SessionMetaFile`, `SessionSelfDB`, `SessionCurrentContext`, `SessionCurrentWindow`, `SessionHotCache`, `SessionHotCacheOversize`, `SessionContextShard`, `ProjectDir`, `ProjectMetaFile`, `MemoryIndexDB`, `MemoryJournalFile`, `MemoryNoteFile`, `MemoryAssetDir`, `LogErrorFile`, `LogInfoFile` | 校验 ID 并按[存储规范](layout_spec.md)解析路径。根目录有 2 个文件与 7 个子目录，附件缓存可回退到完整摘要文件名 |
| **`core/id_codec.go`** | `SessionID` (12位 Base36 `xxxx-xxxx-xxxx`)<br>`ProjectID` / `WorkspaceID` (8位 Base36 `xxxx-xxxx`)<br>`MemoryID` (4位 Base36 `xxxx`)<br>`UserID` (8位区分大小写 Base62 `xxxxxxxx`) | `NewSessionID()`, `NewProjectID()`, `NewWorkspaceID()`, `NewMemoryID()`<br>`*IDParse(raw) (T, error)` / `*IDValidate(id) error`<br>`DayFormat(t time.Time) string` / `DayValidate(day string) error` | 基于 `crypto/rand` 生成跨平台安全 ID（NTFS 大小写不敏感安全），所有 `*Validate` 统一返回 `error` |
| **`core/settings.go`** | `Settings` (含 `InterfaceSettings`: `Language` 默认 `en-US`, `Theme`, `FontFamily`, `MonoFontFamily`, `FontSize`, `Zoom`; `Proxy`; `Defaults`)<br>`WorkspaceDocument` / `WorkspaceEntry`<br>`ProjectMeta` (`ProjectID`, `LocalPath`, `MetaID`, `Fingerprint`) | `DefaultSettings() Settings`<br>`LoadSettings(path) (Settings, error)` / `SaveSettings(path, s) error`<br>`LoadWorkspaces(path) (WorkspaceDocument, error)` / `SaveWorkspaces(...)`<br>`LoadProjectMeta(path) (ProjectMeta, error)` / `SaveProjectMeta(...)` | 为 Phase 2 `session` 与 Phase 3 Wails 桌面端提供唯一强类型配置/工作区/项目元数据读写（保留未知旧字段并原子落盘） |
| **`core/core_test.go`** | — | — | 汇总表驱动白盒单测（ID 编解码与碰撞边界、Domain/Kind 校验、DataLocal 路径与穿越防护、Settings 原子读写） |

---

### 2.2 Step 2B · `core/capsule/`（`package capsule` — Layer 1 上下文工程）

> 依赖：`wittycode/core`、`wittycode/core/provider`、`modernc.org/sqlite`

| 文件 | 核心类型 / 接口 | 关键方法 | 职责与硬指标 |
| :--- | :--- | :--- | :--- |
| **`capsule/capsule.go`** | `Capsule`, `Config`, `Summarizer` 接口, `Record`, `RecordKind`, `TurnRecord`, `ToolOutputRecord`, `ToolReceipt`, `CompactionRecord`, `WindowTurn`, `WindowBlock` | `New(cfg Config) (*Capsule, error)`<br>`(*Capsule).Close() error`<br>`(*Capsule).AppendTurn(ctx, turn) (ShardPointer, bool, error)`<br>`(*Capsule).StoreToolOutput(ctx, turnSeq, callID, toolName, statusCode, ok, rawBody) (ToolReceipt, bool, error)`<br>`(*Capsule).Messages() ([]provider.Message, error)` | 包契约入口与主控协调；串联分片写入、索引更新、活跃上下文与 3 轮窗口同步 |
| **`capsule/shard.go`** | `ShardPointer`、`PruneStats` | `ReadRecordBySeq`、`ReadToolReceipt`、`PruneToolOutputs` | 8 MiB 目标、90% 滚卷、15.9 MiB 硬上限、16 MiB 读取闸门。旧式 `tool_output` 记录仍按 4 MiB 截断，裁剪后保留回执并更新物理指针 |
| **`capsule/index.go`** | `selfIndex` (`*sql.DB` + `session.json`), `SearchHit`, `SessionHeader` | `openSelfIndex(dbPath, metaPath, sid)`<br>`ReadHeaderFromDir(dir, sid)`<br>`InsertRecord(ptr, rec, searchableText)`<br>`LookupTurnPointers(beforeTurnSeq, limit)`<br>`SearchFTS(query, limit) ([]SearchHit, error)`<br>`RebuildIndex(ctx) (int, error)` | 职责解耦：<br>• **`session/<sid>/session.json`**：会话基本信息唯一真相源（标题、模型/`Fusion`、档位、权限、置顶、Token 累计账本、轮数、时间戳），原子写盘且肉眼可读；旧库兜底回读采用 `mode=ro`（无 `-wal` 时附加 `immutable=1`）杜绝残留侧文件<br>• **`session/<sid>/session_self.db`**（WAL + `busy_timeout=5000`）：纯可抛弃重建的上下文索引库（`context_state` 分片游标 + `(shard_no, byte_offset, byte_len)` 指针表 + FTS5 `trigram`、逐次调用表及版本），从 `context.*.jsonl` 恢复已提交索引 |
| **`capsule/window.go`** | `WindowPage` (`Turns []WindowTurn`, `HasMore bool`, `OldestTurnSeq uint32`) | `(*Capsule).LoadWindow() (WindowPage, error)`<br>`(*Capsule).LoadPageBefore(beforeTurnSeq uint32, pageSize int) (WindowPage, error)`<br>`(*Capsule).WriteCurrentContext(msgs []provider.Message) error`<br>`(*Capsule).ReadCurrentContext() ([]provider.Message, error)` | • 原子维护 `current_context.jsonl`（中性 `provider.Message` 快照，Tier 1 秒开续聊）<br>• 根会话维护 `current_sse_ui.jsonl`（最新 **3 轮**的结构化 UI 投影）。`current_window.jsonl` 仅供迁移<br>• 上滑翻页每次通过 `session_self.db` 字节偏移向前回溯 **3 轮**（`pageSize` 默认 3） |
| **`capsule/history.go`** | `CompactRequest`、`CompactResult`、`HistoryQuery` | `CommitContext`、`LastCompaction`、`SearchHistory` | 保存已复核快照，检查来源和提交身份。历史检索与运行日志查询分别处理 |
| **`capsule/projection.go`** | `ProjectionOptions`、`Projection` | `Project`、`StepEnds`、`SplitHistory`、`RecoveryHints` | 在工作副本上投影旧参数与附件。完整步骤之间才允许切分 |
| **`capsule/calls.go`** | `ToolOutcome`、`ToolEntry` | `ToolCall`、`TurnContext` | 按发起顺序编号，以调用 ID 匹配乱序结果并重建索引 |
| **`capsule/capsule_test.go`** | — | — | 汇总白盒单测（8MB/90%/15.9MB/16MB 边界、4MB 工具截断、裁剪保留回执、FTS5 中英历史检索、损坏 DB 重建、3 轮窗口与翻页、Mask/Compact/SearchHistory 预算门禁） |

---

### 2.3 Step 2C · `core/session/`（`package session` — Layer 2 会话运行时）

> 依赖：`wittycode/core`、`wittycode/core/provider`、`wittycode/core/capsule`、`modernc.org/sqlite`

| 文件 | 核心类型 / 接口 | 关键方法 | 职责与规则 |
| :--- | :--- | :--- | :--- |
| **`session/session.go`** | `Manager`, `ManagerConfig`, `Session`, `State` (`Idle`/`Running`/`Compacting`/`Switching`/`Closed`), `SendRequest`, `CatalogEntry`, `TokenLedger` | 包级 `.h` 风格契约头（类型定义、哨兵错误、状态常量与会话读访问器） | 声明 `core/session` 对外契约与状态枚举，零冗余业务实现 |
| **`session/manager.go`** | `Manager` CRUD & 生命周期方法 | `NewManager(cfg) (*Manager, error)`<br>`(*Manager).Create / Open / List / Rename / Pin / Archive / Fork / Delete / Close` | 管理 `session/index.db` 侧栏目录、多会话句柄池、软删除防复活与空闲附件卸载 |
| **`session/turn.go`** | 单槽执行与待重试快照 | `PreviewSend`、`PreviewRetry`、`Send`、`Retry`、`PendingTurn` | 按相同的有效输入预检和执行。成功后提交 Capsule，失败或中断时保留热回合 |
| **`session/steer.go` 与 `dispatch.go`** | FIFO、单次交接身份、运行槽预留 | `Admit`、`NextDispatch`、`Cancel` | 预留与入队共享会话锁，判空与退出原子完成。未启动 ID 只退回一次。队列不跨宿主重启 |
| **`session/ledger.go`** | `TokenLedger`（含 `SubInput/SubOutput/SubCached/SubCacheWrite`）, `ModelTokenTotals` | `(*TokenLedger).RecordTurnUsageForModel`<br>`(*Session).Usage() TokenLedger` | 跨模型、跨重启的累计 Token 账本与分模型明细序列化，精确守恒 `L1 Own = Total - Sub`（跨 3 轮分页、换模型与 `Model: "inherit"` 零漂移） |
| **`session/hot_cache.go`** | `HotCache`、`PendingTurnView`、`PendingAttachmentRef`、`RetryOptions` | `writeHotCacheAtomic`、`loadHotCacheFromDisk`、`cloneHotCache` | 保存正文、附件位置与摘要证据，支持进程重启后恢复。临时身份和超限确认不写盘 |
| **`session/index.go`** | `catalogDB` (`*sql.DB`), `ListFilter` | `openCatalogDB(path) (*catalogDB, error)`<br>`Upsert(entry CatalogEntry) error`<br>`List(filter) ([]CatalogEntry, error)`<br>`RebuildFromSessions(ctx, local) (int, error)` | 管辖 `session/index.db` 侧栏目录索引（`sid, title, wid, pid, meta_id, model_id, effort, permission_mode, updated_at, last_opened_at, created_at, pinned, archived, turn_count`），启动 `<1ms` 无需遍历子目录；损坏时自动扫描 `session/*/session.json` 重建 |
| **`session/stream.go`** | `StreamBridge`, `SSEEncoder` | `NewStreamBridge(sid, seq, emit) *StreamBridge`<br>`(*StreamBridge).EmitModelData(d provider.ModelData) error`<br>`(*StreamBridge).EmitEvent(kind core.WittyKind, payload any) error`<br>`EncodeSSE(w io.Writer, evt core.DataWitty) error` | **标准化单流 `DataWitty` 下行编码**：将 `provider.ModelData` 与会话/胶囊状态变更统一封装为有序 `core.DataWitty` 推向单条消费流（与 `wire/sse.go` 上行流解析清晰区分） |
| **`session/switch.go`** | `SwitchTarget`、`SwitchOutcome`、`RetryPreview` | `SelectAndPersistModel`、`BindRequestTarget`、`EffectiveTargetRaw`、`prepareModelBeforeSend`、`commitRequestTarget` | 捕获请求目标和选型版本，预测压缩后的输入，校验通过后提交切换并发布目录 |
| **`session/compaction.go`** | `ContextPolicy`、`WindowBudget`、`CompactProgress` | `ResolveWindowBudget`、`CompressionProgress` | 预算、分段请求、有限重试、断点和授权 |
| **`session/steps.go`** | `StepRequest`、`StepView` | `PrepareStep`、`PendingStep`、`CommitStepTurn` | 热回合接续和最终发布。P4.4 的活跃 Loop 使用已绑定的内部执行路径 |
| **`session/runtime.go`、`session/log_query.go`** | `ToolLog`、`ToolEvent`、`RecallQuery`、`RecallPage` | `BeginToolLog`、`WriteChunk`、`Finish`、`Recall`、`ClearRuntimeLogs` | 本机有序收集、终态确认和受控分页读回 |
| **`session/sync.go`** | `SyncDriver` 接口, `SyncEvent`, `NopSyncDriver` | `OnSessionOpen(ctx, sid)`<br>`OnTurnCommitted(ctx, sid, latestShard)`<br>`OnScrollMiss(ctx, sid, shard)`<br>`OnHistoryMiss(ctx, sid, shard)`<br>`OnCatalogChanged(ctx, sid)` | 为 Phase 8 `core/cloud` 预留的极简驱动契约（5 个事件钩子），Phase 2–7 默认注入 `NopSyncDriver`，Phase 8 无缝接入 Tier 0–2 同步与高优按需拉取 |
| **`session/session_test.go`** | — | — | 汇总集成单测（使用内存假 `StreamBackend`/`AgentBackend`：完整 `Send → DataWitty SSE → 落盘 → 重开 3 轮窗口 → 上滑分页`、跨模型 Token 账本、懒切换 `A→B` 直发与 B 正常质量压缩、损坏 `index.db` 自动重建、`SyncDriver` 钩子断言） |

### P4.1 Retry

**调用顺序。** 桌面和开发接口从 `Open(sid).pendingTurn` 或失败事件取得 `pendingTurnId`。无头 Go 调用方从当前 `Session.PendingTurn()` 取得 `PendingTurnID`。返回空视图时没有可供选择的待重试记录。调用方必须携带用户实际选中的标识，不能只传会话 ID，也不能在失败后自动换用最新标识。

| 阶段 | 核心层行为 | 调用方处理 |
|---|---|---|
| 失败或中断 | 本机保留一个待重试回合。失败事件和会话视图指向同一份记录 | 将标识关联到原用户消息与错误卡 |
| 普通预检 | `PreviewRetry` 校验身份，复制完整内容，按当前选项重建并计量 | 需要确认时展示估算。未超限时使用同一回合标识进入执行 |
| 确认超限 | `RetryPreview.Version` 对应桌面返回的 `retryVersion` | 仅在用户确认后，按原选项传 `ForceSend=true` 和此版本。核心调用使用 `SkipCompaction=true` 与 `ExpectedVersion` |
| 正式执行 | 进入执行槽时再次核对当前记录和尝试序号，消费一次性确认。并发提交至多执行一次 | `KindSessionTurnStart` 到达时只更新关联气泡 |
| 成功或再次失败 | 成功后原地提交一次并删除热记录。再次失败会产生新的待重试标识 | 废弃旧卡与旧确认。下一次重新预检 |
| 恢复会话实例 | 从磁盘恢复正文并按需分配新的内存标识。同一实例内查询或卸载大附件不改变标识 | 重新读取待重试视图。重启前的确认不得重放 |

**校验层次。** `PendingTurnID` 标识这次失败的输入，`TurnSeq` 可能在原地重试时复用。`clientMessageId` 只负责定位提交的气泡。`RetryVersion` 是服务端签发的一次性确认，绑定有效模型、档位、附件取舍、工作目录、权限、预算选项、提示词和可见输入。无效回合返回 `ErrNoPendingTurn`，确认缺失或不匹配返回 `ErrRetryConfirmation`。会话忙、目录不可用、权限不足、物理超限及附件验真失败仍可独立拒绝请求。

**状态边界。** 预检不占执行槽，不提交选型、摘要或 `PromptState`。执行前才发现超限时保留原热回合并只报告一次。仅重试文本取独立的用户原文，去掉附件和引用。缺少可用原文时拒绝该选项。普通新消息会按既有规则下沉上一份待处理的失败记录。

### 模型选择、执行快照与目录

- **用户选择。** `SelectAndPersistModel` 持久化会话选型，随后在内存发布对应选择。显式选择模型时记录目标窗口。省略 `ModelID` 只改 `Effort` 时，保留当时选定的模型、来源、能力和窗口，包含已经选定但尚未执行的目标。
- **执行归属。** 请求绑定后沿用自己的模型和档位。旧请求提交时如果选型版本已经变化，保留更新的会话选择。先绑定 B/low、再为当前选中的 A 单改 high，旧请求按 B/low 执行并记账，下一次省略模型时使用 A/high。若已明确选中 B 再改档，下一轮使用 B/high。
- **提交时点。** 请求指定的换模须先通过校验。提交前拒绝不得污染下一轮。提交后立即更新 `session/index.db`，即使上游随后返回 500，列表、详情和有效目标也能对应同一份选择。较新的用户操作仍有优先权。
- **缓存影响。** 单改思考档位不应独自触发换模、压缩、重组开场块或重发可见附件。真实换模或窗口分档变化仍按[提示词规范](harness_p41_prompt.md)处理，确认内容变化时重新预检。

[桌面请求与事件示例](desktop_design.md#retry-client-migration) · [身份及并发测试](../core/session/session_test.go) · [跨线路验证](../tests/harness_native_test.go)

<a id="p42-session"></a>

### P4.2 会话接口

完整计算方式见[上下文管理规范](harness_p42_context.md)。下表列出会话层的状态责任。

| 操作 | 输入与结果 | 写入时机 |
|---|---|---|
| 预检 | `PreviewSend`、`PreviewRetry`，返回 `RetryPreview` | 共享实际保留范围。预检不占执行槽、发起摘要或提交模型变化 |
| 单次授权 | `SendRequest.CompactVersion`、`RetryOptions.CompactVersion` | 只在执行通过绑定校验时消费。与 `retryVersion`、`forceSend` 分开 |
| 手动压缩 | `CompactNow` 使用会话单活槽和现有取消上下文 | 最终复核通过且有净收益才提交，未改变历史时保留远端绑定 |
| 回合内压缩 | `PrepareStep` 接受完整的未提交回合，返回新的工作副本与 `NextStep` | 分段成功写本机断点。`CommitStepTurn` 校验来源、候选内容和选型后归档原始回合并发布 |
| 恢复 | `PendingStep`、`CompressionProgress` | 打开会话只恢复本地状态。已发布快照按 `CommitID` 去重，不自动调用上游或重放工具 |

正常压缩按 `CompactionUpTo` 记录覆盖的回合，`StepEnd` 补充轮内位置，`KeptMessages` 记录保留段。会话打开时核对分片、索引、摘要及保留段的一致性。工作副本、正式历史和 `hot_cache.json` 各自独立。失败不能把临时摘要写成正式历史。

---

### P4.3 会话调度和资源生命周期

`Admit` 预留当前调度循环或追加引导。`NextDispatch` 将 FIFO 队首标记为在途，执行前复核并消费该身份。调度者清理前的短暂 Idle 不能用于普通请求抢占。暂停的压缩保留队列，显式恢复由原有压缩契约校验。

`Manager.Resources` 与 `Session.Resources` 返回同一宿主的资源管理器。执行意图和完成记录保存在 `runtime/change/`，不依赖上下文索引。重启先恢复未结束的修改保护，再打开会话。详见[设计与恢复约束](harness_p43_router.md)。

<a id="p44-session"></a>

### P4.4 单 Turn 执行与会话存储

[正式设计](harness_p44_loop.md) · [调用关系](harness_p44_loop.md#routing) · [数据归属](harness_p44_loop.md#capsule) · [恢复判据](harness_p44_loop.md#recovery)

**生命周期。** 一个 Session 可以包含多个 Turn。每个 Turn 归属于本 SID 的 Agent，有且只有一个 Harness Loop。每个 Loop 可执行多个 Step，并在 Turn 内反复触发 Router。持久子 Agent 有自己的 SID、父 SID 和根 SID。角色、模型与远端 ACP 会话标识单独记录。一个 SID 仅有一个活跃 Turn，不同 SID 可以并行。

| 边界 | Session 负责 | 当前 Turn 内的行为 |
|---|---|---|
| 准入 | 预留运行槽、绑定输入和执行代次，置 `StateRunning` | 通过 Session 定义、Harness 实现的 `TurnRunner` 启动一次 Loop |
| 执行 | 保持取消、完成通知与队列身份。投递回答、Steer 和 Stop | 在所属 Turn 内调度模型、工具、压缩和等待。独立入口的 Idle 检查不得使活跃 Turn 再次抢槽 |
| 恢复 | 校验逻辑 Turn、执行代次、输入和选型，阻止过期操作 | 尚无 `TurnEnd` 时允许从可靠位置继续。已提交的回合只能补清理，不得再次执行 |
| 结束 | 收到唯一终态后完成交接，处理下一条获准的输入 | 停止在途修改，Capsule 确认 `TurnEnd` 后释放本轮 Owner 并通知 Session。异常路径保留待核对保护 |

**提交和可见性。** 每个持久 SID 维护自己的 `current_context.jsonl`。Lattice 的脏数据只覆盖当前 Step。写回块确认只允许复用相应空间，`StepEnd` 允许继续，`TurnEnd` 才发布完整回合。历史与压缩快照共享已确认记录的引用，禁止整轮复制。用量按请求实时记账并防重，父视图汇总时避免重复计入子项。UI 只在主 SID 保存 `current_sse_ui.jsonl`。持久子会话按需加载三轮，独立 QS 只由父方收录最终结果。

**根索引迁移。** [当前布局](layout_spec.md#p44-layout) 为一个主会话树共用一份 Root Capsule。物理 `RecordSeq` 在根内唯一，逻辑工具键扩为 `(sid, turn_seq, tool_index)`。游标、历史分页、压缩、重建与召回必须按 SID 限定。删除一个子会话不能删除兄弟记录或解除其他 SID 的保护。存在未删除的持久子会话时，父会话删除返回忙。管理器保持根级写锁至宿主关闭，重开父视图不改变子会话的写入互斥关系。旧库以其原 SID 迁移，保留旧身份和记录位置的映射。FTS5 仅维护检索索引，命中后按记录指针核对正文。

#### 已提交但当前窗口缺字

`Session.LoadPageBefore` 沿现有根索引读取历史，限定为请求的 SID。普通向上翻页默认三轮。桌面核对目标轮 `t` 时使用 `beforeTurnSeq=t+1` 和 `pageSize=1`，达到 uint32 上界时使用 0，再严格比对返回轮号。没有目标轮时不能取前一轮顶替。

[桌面投递层](desktop_design.md#p44-delivery)在 `SessionCatalogDTO.lastDelivery` 附带宿主内最近一次结束的执行身份、末号、终态与校验计数。它不写入会话元数据或历史。前端同时核对 SID、Turn、Epoch、流身份和打开代次。缺少水位时，只接受精确匹配且状态为 `completed` 的记录。读取目录、恢复页面可见或收到 Idle 只是核对时机。失败、取消和待核对任务继续保留各自的恢复身份。

显示回补只替换对应助手消息。不要循环调用会刷新打开信息的 `Open`。保留用户草稿、附件、审批卡、已加载的历史与后续回合。执行恢复仍按下一节处理。

#### 实际入口与恢复判据

- 生产调用在 `ManagerConfig.Runner` 注入 `harness.NewRunner()`。缺失时返回配置错误。`TurnRun` 绑定本次执行身份，`StepStore` 由 Router 实现。单次调用的自定义工具解析与准入通过受控端口注入。
- `GuideTurn` 需指定 `TargetTurn`。`QueueTurn` 等待后继回合。未携带新意图字段的客户端沿用 P4.3 交接协议。
- `PendingTurnView.continueId` 指示可继续的前缀。`needsReview` 指示不得重放的未核实执行。`Session.Continue` 单次消费恢复身份，已确认的最终回答只补回合发布。
- `Manager.CreateChild` 绑定父会话和根会话。`ChildWindow` 按根校验最近三轮。`TreeUsage` 汇总各持久 SID 的账本。普通 `Usage` 保持当前 SID 口径。
- `session_self.db` 用 `frames` 定位步骤完成关系，用 `search_overflow` 标记需回读长正文的候选。事务内重建可抛弃表，复制正文的旧 FTS 表在迁移后退出使用。

## 3. SQLite 与 PostgreSQL / pgvector（PGV）1:1 兼容表结构

以下为 P4.3 运行基线，保留旧库迁移所需的实际列名、单会话主键和全文表结构。P4.4 的根级复合键及仅索引检索见 [index.go](../core/capsule/index.go)。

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

### 3.2 单会话元数据、本机恢复文件与可重建索引
- `session/<sid>/session.json` 保存会话选择（`modelId`、`effort`、`contextWindow`）、权限、使用量和 `promptState` 等元数据。重建索引时保留已有模型及其档位，包括默认档位。只有旧记录缺少选型信息时才用执行历史补全，避免把别的模型的档位套到当前选择上。
- `session/<sid>/hot_cache.json` 是本机独占的单轮恢复快照。失败、取消或退出时原子落盘。保留正文、原始用户输入、工具和附件引用。进程内的 `pendingTurnId`、`retryVersion` 及本次强制标记均不进入该文件。
- `session/<sid>/runtime/` 保存按调用编号组织的本机日志、流边界和状态文件。成功日志满足条件后可清理，异常日志跨重启保留到用户明确清理或删除会话。物理位置不会写入模型回执。
- `session/<sid>/compact_checkpoint.json` 保存最近完成的累计摘要、来源校验、执行位置和恢复所需输入。原子替换，不参与同步，不存确认凭证。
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

-- 一份会话库内按发起顺序唯一定位，record_seq 可以被多个调用共用。
CREATE TABLE IF NOT EXISTS tool_calls (
    turn_seq   INTEGER NOT NULL,
    tool_index INTEGER NOT NULL,
    call_id    TEXT NOT NULL,
    tool_name  TEXT NOT NULL,
    record_seq INTEGER NOT NULL,
    status     TEXT NOT NULL,
    exit_code  INTEGER,
    summary    TEXT,
    PRIMARY KEY (turn_seq, tool_index)
);
CREATE TABLE IF NOT EXISTS index_versions (
    name    TEXT PRIMARY KEY,
    version INTEGER NOT NULL
);

-- 端侧离线全文索引（不直接同步到云端；rowid 与 records.seq 严格 1:1 对应）
CREATE VIRTUAL TABLE IF NOT EXISTS records_fts USING fts5(
    content,
    tokenize = 'trigram'
);
```

[索引实现](../core/capsule/index.go)与[绑定逻辑](../core/capsule/calls.go)在写回合时使用同一事务。旧库首次打开补建逐次索引，保留原会话头。`T12.37` 表示第 12 轮第 37 次调用，不能单独用工具名、返回次序或 `record_seq` 区分。日志可用性以本机文件及执行实例为准，索引重建不会恢复已清理的日志。

---

## 4. `DataWitty` 事件号与压缩进度

延续 `core.WittyDomain` 每域 1,000 槽规则（`WittyKindToDomain(kind) == domain`）：

| Domain | 槽位范围 | Phase 2 首批注册常量 |
| :--- | :--- | :--- |
| `DomainSystem (0)` | `0–999` | `KindSystemError (1)` 可携带 `clientMessageId`、`pendingTurnId`、`pendingRetry` 和错误码。`KindSystemNotice (2)` 传递提示 |
| `DomainModel (1)` | `1000–1999` | `KindModelStarted (1001)`, `KindModelTextDelta (1002)`, `KindModelTextDone (1003)`, `KindModelReasonDelta (1004)`, `KindModelReasonDone (1005)`, `KindModelToolBegun (1006)`, `KindModelToolDone (1007)`, `KindModelToolProgress (1008)`, `KindModelUsage (1009)`, `KindModelFinished (1010)` |
| `DomainSession (2)` | `2000–2999` | `KindSessionCreated (2001)`、`KindSessionOpened (2002)`、`KindSessionState (2003)`、`KindSessionTurnStart (2004)`、`KindSessionTurnDone (2005)`、`KindSessionSwitched (2006)`、`KindSessionTitled (2007)`、`KindSessionWindow (2008)` |
| `DomainCapsule (3)` | `3000–3999` | `KindCapsuleShardRolled (3001)`, `KindCapsuleMasked (3002)`, `KindCapsuleCompactStart (3003)`, `KindCapsuleCompactDone (3004)`, `KindCapsuleRecalled (3005)`, `KindCapsulePruned (3006)`, `KindCapsuleCompactProgress (3007)` |
| `DomainHarness (4)` | `4000–4999` | 执行、派发及交互事件 |
| `DomainLibrary (5)` | `5000–5999` | 归属、借用、变更及恢复事件，见[注册表](harness_p43_router.md) |

[P4.4 注册域](harness_p44_loop.md#events) 为 30K Router、31K Drive、32K Lattice、33K FileSystem。保留 `uint16`、最高域 64、每域 1,000 槽与按功能划分的百位。原事件身份继续有效。

`TurnStartPayload` 保留 `clientMessageId`、模型与轮次。重试时还携带 `pendingTurnId`、`retry` 和按需设置的 `stripAttachments`、`retryText`。`pendingRetry=true` 表示这次重试未能执行，原记录还可以重试。事件外层与事件编号保持不变。

---

## 5. Phase 2 实施记录与当前验收

[P4.2 实施与验收报告](p42_acceptance_report.md)和 [P4.1 最终报告](p41_final_fix_report.md)记录当前验证边界。下列步骤保留 Phase 2 的实现顺序。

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
