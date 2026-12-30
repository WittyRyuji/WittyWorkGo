# P4.4 实施计划 · 每个 Turn 的 Loop 与资源调度

基线为 `dev` 的 `a153e29` 和 [P4.4 正式设计](harness_p44_loop.md)。八批实施已完成。本计划保留实施顺序、接口决策与验证入口。结果见[实施与验收报告](p44_acceptance_report.md)及[真实上游记录](p44_provider_live_report.md)。

> [!IMPORTANT]
> **每批阻断项**　遵循[工程规范](guideline.md)、[Go 代码规范](go_style_guide.md)、[分层与存储](layout_spec.md#p44-dag)和[交接](HANDOFF.md)。所有新增及修改的类型、结构体、接口、函数、方法、包级变量、常量、公共事件及测试函数必须先英文注释、再紧接中文。锁、代次、借用、取消、释放和写回确认须解释其边界。正式审查人工覆盖自动审计未检查的测试文件和注释顺序。
>
> 使用单数小写包、包名契约头、包名聚合测试、无重复前缀的 snake_case 文件、强类型接口和消费方小接口。严格限制依赖方向，保持 Pure Go、平台文件隔离和词表一致性。不得通过改弱门禁、取消原始断言、扩大超时或隐藏错误取得通过。

## 1. 固定的执行关系

一个 Session 有多个 Turn。当前 SID 的 Agent 拥有其 Turn。每个 Turn 恰好一个 Harness Loop，每个 Loop 可以推进多个 Step。Router 由 Loop 反复触发，直接派发到各目标。Session 管理准入与后继任务交接。不同 SID 独立推进。核心代码不依赖桌面。

| 数据边界 | 实施契约 |
|---|---|
| 执行者 | 本地 SID、RootSID、ParentSID 与模型配置和远端 ACP 标识分别记录。新执行者的兼容 AgentID 由 SID 派生 |
| 执行代次 | `TurnID + Epoch` 限定活动资格。恢复同一逻辑回合时递增代次，不能复用旧审批 |
| 步骤 | `StepSeq + BlockSeq` 定位确认前缀。调用通过 `ToolIndex + CallID + InstanceID` 核对 |
| 持久化 | Root 物理 `RecordSeq` 唯一。块、步骤、回合依次确认。回合终态确认后才能归还正常完成的 Owner |
| 数据复用 | 工程版本和结果引用归 Drive，热页归 Lattice，状态及版本准入归 Library，实际文件访问归 FileSystem |
| 恢复 | 只有明确无副作用的首步失败允许 Retry。已确认步骤从 Continue 接续。存疑执行先核对，已提交回合只补清理 |

## 2. 八批实施顺序

### 第一批　注册与公共契约

- [核心类型](../core/core.go)、[路径解析](../core/data_local.go)、[审计](../scripts/audit_repo.go)与[桌面事件](../desktop/ui/bridge/events.ts)同步变更。预留 30K Router、31K Drive、32K Lattice、33K FileSystem，保留 4K、5K 及已发布编号。
- 使用 `uint16`、域上限 64、每域 1,000 槽。按功能划分百段，无固定百段数。外部数值先校验再缩窄。合法编号与已注册事件分别判断。
- 反例覆盖 32767、32768、32999、33000、33999、64000、64999、65000、65535、65536，验证 Go 和 TS 运行语义。

### 第二批　FileSystem 与 Lattice

- [文件系统](../core/filesystem/filesystem.go)提供物理身份、范围读取和可信观测。[写队列](../core/filesystem/queue.go)固定根路由、合并相邻小写、独立完成凭据、提交屏障和排空关闭。普通合批 5 ms 或 1 MiB，屏障立即执行。
- [内存预算](../core/lattice/lattice.go)默认 128 MiB，可选 Free Mem 10%，压力 85%。外部内存下降立即收紧。常规采样 2 秒，压力时 500 ms，恢复滞后 10 个百分点并连续三次确认。
- [步骤缓冲](../core/lattice/buffer.go)按需申请页，每 4 MiB 封块。常规并发块最多四个。优先复用已确认页，额外 8 MiB 限应急使用。无确认则背压，禁止覆盖。宿主总额度对所有 SID 生效。
- 验证临界值前后一字节、延迟及乱序 ACK、全阻塞、错误凭据、外部压力、旧句柄、短尾部和取消。

### 第三批　Root Capsule 与存储升级

- [根与迁移](../core/capsule/root.go)、[分块记录](../core/capsule/record.go)、[索引](../core/capsule/index.go)和[恢复](../core/capsule/recovery.go)维护可信提交。根和持久子 SID 共用分片与索引，子目录按 `agent/<SID>` 平铺。
- 使用 `Frame` 版本 2，记录 `TurnBegin`、`StepBegin`、`StepChunk`、`StepEnd`、`TurnEnd`。终态引用已有记录。旧式 Turn 保持可读。根 UI 迁移到 `current_sse_ui.jsonl`，子 SID 侧栏按需读取三轮。
- 保留 8 MiB 分片目标、90% 滚卷、15.9 MiB 单条编码限制与 16 MiB 读取限制。分块压缩使用标准库 DEFLATE，4 KiB 起尝试，预期节省约 12.5% 以上才采用。解码有界并校验。
- `tool_calls` 以 SID、回合和序号为主键。FTS5 使用仅索引模式，长查询按 trigram 召回，短词按范围分页读取，均回原文核对。索引迁移通过同库事务重建派生表。
- 验证断点前后异常退出、跨卷、旧数据库、索引删除、重复提交、短词、同轮号、子会话删除及投影恢复。

### 第四批　Drive、Library 与 Router

- [Drive](../core/drive/drive.go)以版本和工具指纹定位授权结果。参数包含范围、工作树、环境、编码、权限作用域和工具版本。只复用可验证无副作用的操作。
- [Library](../core/library/borrow.go)保留 Owner、借用、排队和冲突仲裁。Shell 访问声明继续由 Tool 负责。改回原样或临时创建后删除只保留可观察证据。存疑范围禁止写入和自动归属。
- [路由转移](../core/router/transition.go)、[派发](../core/router/dispatch.go)、[存储端口](../core/router/storage.go)和[读取复用](../core/router/result.go)统一迁移到 `core/router`。`Next` 保持纯函数，异步结果按身份处理。
- 验证稳定共享读、同文件写入竞争、权限撤回、过期版本、工作树独占收缩、重复及乱序事件、同内容跨 SID 命中与模型可见范围。

### 第五批　Provider 与用量

- [中立请求](../core/provider/provider.go)通过 `Request.Shape.ToolChoice` 控制三种 wire，保留 P4.1 九字段契约。附加参数合并后强制禁用工具。收尾只允许一次。
- [HTTP](../core/provider/http.go)解析上游等待建议，默认间隔 5 秒、最多 3 次重试、上游建议封顶 60 秒，显式 0 次有效。有输出增量或远端执行不明时禁止自动重放。
- [请求计量](../core/session/run.go)独立更新实际模型账本，主请求、摘要、重试、收尾逐次记录。实际用量、估算及未知值分别处理，Cached 不重复计入总输入。
- 五条原生线路与 ACP 分开验证，付费三线执行边界见 [U1](p44_provider_live_report.md)。

### 第六批　Harness 与 Session 接入

- [单回合 Loop](../core/harness/loop.go)实现 Session 定义的 `TurnRunner`。[发送](../core/session/turn.go)保留 P4.1 输入、附件和选型预检。[步骤](../core/session/steps.go)复用运行槽，不重复申请 Idle。
- 在安全点顺序合并定向引导。Queue 获准后创建新 Turn。显式换模让位，单改 Effort 保持缓存规则。每个调用只产生一次终态。失去前提的操作不派发。
- [子会话](../core/session/child.go)维持独立身份和私有投影。[临时审查](../core/session/review.go)仅提供隔离数据契约，父方接收最终结果一次。
- 验证空响应、重试等待中 Stop、D1 原始四请求交接、同回合多条引导、已完成工具后中断、恢复身份轮换和已提交回合防重。

### 第七批　桌面与交互

- 在 [Sessions 设置页](../desktop/ui/component/settings/SessionsTab.tsx)调整 Lattice 的共享上下文缓存额度、动态模式、比例和压力阈值。[运行事件归约](../desktop/ui/bridge/streamReducer.ts)依据 SID、Turn、Epoch 和序号拒绝过期状态。
- [桌面会话](../desktop/service/session.go)接入 Continue、子会话历史和明确的引导意图。模型提问、工具审批、压缩确认和文件等待分别展示。同步 DevAPI、Wails 白名单、TS 类型及两种语言词表。
- 验证恢复卡、设置重启、0 次重试、等待状态、取消退回、三轮加载和过期事件。

补充交付按[桌面修复计划](p44_desktop_stream_fix_plan.md)执行，覆盖原生分片、SSE 重连、增量解析和显示追赶。实现限定在 Desktop。见[桌面验收](p44_desktop_stream_acceptance.md)。

### 第八批　系统验收

1. 正常构建运行七项工程门禁和 Windows 桌面构建。Linux 普通测试与竞态检测独立执行。六平台分别交叉编译。
2. 隔离目录运行 [P4.4 反例](../tests/harness_p44_test.go)、D1 双平台各 100 次、32 SID 并发、500 Step、本机大日志、跨分片与异常退出恢复。
3. 运行 Windows WebView2 隔离走查。对缺少实际运行环境的平台单独列出证据边界。
4. 三家真实上游使用合成输入和受控工具，总上限 100,000,000 token。普通 CI 不触发付费请求，不在仓库保存凭据。
5. 全部实现和验证结束后仅进行一次正式审查，发现问题在对应范围修复和定向复验。

## 3. 修改界限与最终判据

不注册 P4.5 的七个真实工具，不改变 P4.6 权限产品、Fusion 编排、用户分支、工作树偏好或实际工程内容。保留 P4.2 的 4096 token 模型可见结果约束和本机日志回收条件。不可用的旧文件版本不能替换成当前内容。

完整验收以[正式设计第九节](harness_p44_loop.md#acceptance)为准。需要同时提供功能、反例、真实线路、计量、稳定性、并发、迁移、注释与分层证据。平台交叉编译与平台实际运行分别记录，任何未覆盖场景明确披露。
