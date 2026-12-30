# P4.3 正式设计 · Library 与 Router

> 2026-12-28 · 基线 `82c0c06` · 交付证据见[验收报告](p43_acceptance_report.md)，实施顺序见[计划](p43_implementation_plan.md)。
> [P4 总图](harness_design_v2.md#p43-router) · [P4.2 上下文契约](harness_p42_context.md) · [连续 Steer 交接缺陷](#steer-handoff)
> **版本边界**　下文按 P4.3 的已交付文件与 `Dispatcher` 行为描述。[P4.4 接入](harness_p44_loop.md#routing) 保留资源规则、事件号和原子交接，调整调用与提交位置。

P4.3 是一个阶段。每个 Agent 独立运行 Router。一个 Manager 内的所有会话共享 Library。现有桌面发送路径已接入核心调度预留。P4.4 已接入[单回合执行循环](harness_p44_loop.md#turn-loop)，P4.5 负责生产工具注册。

## 1. 谁决定下一步

| 组件 | 职责 | 边界 |
|---|---|---|
| `core/harness/router.go` | 按 Agent 和逻辑 Turn 运行 `Next(state, event) → (state, actions)`。每次工具调用按稳定索引单独跟踪 | 纯函数。时间、预算、授权、用户选择、资源结果由外部传入 |
| `core/library/` | Layer 1。按工作树和资源维护 Owner、临时借用、版本、等待顺序与实际修改记录 | 不依赖 Harness、Session 或模型。只在更新资源状态时持锁，等待、工具执行和事件回调均在锁外 |
| `core/session/` | 负责当前会话的运行槽、Steer 队列、交接、取消、压缩与持久化 | 现有单会话单运行槽约束继续生效。会话消息队列和文件请求队列分开管理 |
| `desktop/service/` | 投影状态、转发用户操作、在边界本地化错误 | `runStates` 供展示，不能据此抢占运行槽、转移文件或二次派发 |

主 Agent、子 Agent 和其他会话的 Agent 各有身份。一个 Agent 等待资源时，其他 Agent 仍可在不冲突的资源上前进。等待用户回答、等待工具审批、等待本次压缩确认和等待资源分别记录。只接受匹配当前请求及执行代次的回复，迟到或重复事件不得唤醒新任务。压缩成功回到预算复核，已完成的工具不得重放。

`core/tool` 的 `ParseShell` 及 `Invocation.Access` 解析命令并声明读写范围。`core/harness/dispatch.go` 通过宿主注入的安全检查后才申请 Library 许可。Layer 1 的 Tool、Safety、Library 互不引用。排队期间权限或版本可能变化，唤醒后重新检查。无需提示词或模型申请借用，模型不能指定 Owner、版本或豁免。等待事件留在宿主和界面，模型收到带 `tool`、`index`、`status` 的终态回执。未执行的版本冲突明确返回 `executed=false` 与 `file_version_changed`。

## 2. 文件归属与排队规则

1. **只读不取 Owner。** `read`、`list`、`search` 临时借用稳定版本，读取结束立即归还。`recall` 只查询可访问的历史记录。写入进行中不得读到半份内容。
2. **写入前取得 Owner。** `edit`、`write` 通过修改准入时，由 Library 将文件从 Free 交给当前 Agent 的逻辑 Turn。新文件按父目录和目标名称协调，重命名同时覆盖源和目标。不同路径指向同一文件时不得取得两个 Owner。
3. **Owner 存续期间允许共享读取，禁止其他 Agent 可变借用。** 其他写入按资源 FIFO 排队。连续兼容的读请求可合并，后来读者不可无限越过等候写者。当前 Owner 在自己已有的范围内继续操作，不能排在等待它归还的请求后面。
4. **归还后重新验证。** 正常结束或异常退出时，先撤销旧执行资格、确认相关写入停止，再归还并唤醒等待者。步骤切换、等待回答、回合内压缩和短暂的 `StateIdle` 都不构成归还。尚未开始的取消请求从队列移除。对跨资源循环等待返回可诊断冲突，禁止强夺 Owner。
5. **旧修改不能覆盖新内容。** 等待者重新核对文件身份和版本。补丁的原文及上下文仍唯一、精确匹配时才直接应用，整文件覆盖要求基线一致。其余情况保留当前内容并返回冲突，无需对每次排队都重新推理。

<a id="shell-owner"></a>

## 3. Shell 默认 TakeOwner

宿主默认将 `shell` 视为可能写入。只读例外由 `core/tool/shell_access.go` 检查可信解析结果、参数和完整调用结构。当前简单只读命令使用工作树读借用，宿主注入的程序绑定失效时禁止执行。可直接使用受控的只读实现。无法证明时走写入路径。现有 [Safety 判定](../core/safety/safety.go)决定是否需要审批，Full 或免批均不能绕过 Library。

| 调用 | 准入范围 |
|---|---|
| 已核实的简单 `ls`、`grep`，或 `ll` 展开后确认为同一受控只读操作 | 临时读借用，无 Owner |
| `ls > out.txt` | 至少覆盖 `out.txt` 的写入。仅当宿主能约束全部副作用时才限于该文件 |
| 未知别名或函数、管道、命令串、命令替换、脚本、Git、构建、测试 | 默认 TakeOwner。能可靠限制写入范围时按该范围申请，否则申请工作树独占 |

**工作树独占期限。** 默认使用共享工作树。范围未知的命令在启动前先等待冲突的文件 Owner、活动借用和其他独占操作结束。命令及其子进程停止后，若能可靠核对变更，在同一次状态更新中将实际变更文件的 Owner 保留至 Turn 结束，释放其余范围。只保留原有 Owner 与可信的净变化。写后还原和临时创建再删除仅留过程记录。存疑路径单独禁止写入，无法缩小范围时保护整个工作树，核对成功后重新读取基线，历史存疑修改禁止自动认领。无法确认进程已停时进入回收流程，不能直接解锁。若不能约束命令对工作树外或共享 Git 元数据的影响，须单独校验相应范围，不能靠工作树独占推定安全。

每次实际创建、修改、删除或移动都要留下工作树、路径、Agent、Turn、ToolIndex、前后版本与结果。失败或取消也可能留下修改。执行前已有的用户改动和无法确认来源的改动不得自动归入本任务。禁止用 `git add .` 推断或提交本任务改动。Library 只能协调接入宿主的执行路径，外部编辑器和自主执行的 ACP 工具仍需版本复核。

<a id="steer-handoff"></a>

## 4. 已修复缺陷 · 连续 Steer 在交接窗口被拒绝

[Ubuntu CI 52215709103](https://github.com/WittyRyuji/WittyWorkGo/actions/runs/52215709103/job/161469703640) 在 `c5b2798` 上记录了 `steer-a2` 被拒、`httptest.Server.Close` 阻塞及 10 分钟超时。另一次 Windows 隔离复现仅保护测试清理，`82c0c06` 仍有 25 次中的 3 次拒收 A2。该数据用于确认路径仍存在，不能估算线上概率。现有证据指向调度和清理，未证明附件去重算法有误。

| 优先级和位置 | 可复现的问题 | 修复要求 |
|---|---|---|
| P1 · [turn.go](../core/session/turn.go)、[steer.go](../core/session/steer.go) | 当前回合清理时已置 `StateIdle`，队列里仍有 A1。另一窗口中 A1 已出队放入 `handedOffSteer`，尚未占用运行槽。此时 B1 可能被当作普通 Send | 同一同步边界内决定排队、预留空闲运行槽或明确拒绝。交接期间保留唯一调度者，已接收消息始终有人负责 |
| P1 · [desktop/service/session.go](../desktop/service/session.go)、[service.go](../desktop/service/service.go) | 桌面层提前清空 `working`，B1 退回 Send 后依赖错误文本包含 `busy` 才能重新排队。中英文译文都不含该词。即使 B1 重新入队，A2 也可能直接转 Send 与 B1 抢槽 | 移除两条依据空闲快照转 Send 的竞态路径。按核心层的准入结果调度，在 `formatBoundaryError` 前处理结构化错误。真正忙碌时仍准确拒绝 |
| P2 · [tests/harness_p41_test.go](../tests/harness_p41_test.go) 的 D1 | 断言提前退出时 `release` 或 `release2` 可能没关闭，HTTP handler 挂起。第二次等待 `started2` 没有上限 | 两组门闩都做幂等释放，保证先于服务器关闭。handler 监听请求取消，启动与结束等待均有明确上限 |

**交接不变量**

- 仅当没有运行者、调度预留、排队项和已出队待启动项，且会话允许新请求时，才可为普通新请求占槽。队列为空的判断与退出调度必须原子完成，防止最后一条已接收消息无人处理。
- `runTurnLoop` 的成功、让位、失败、Retry 和压缩结束路径遵守同一规则。旧调度者迟到的 `done` 或 `idle` 不能覆盖新运行状态。保留 `takeAfterCompaction` 的暂停语义，不抢跑后续 Steer，不重复使用 Retry 或压缩的一次性授权。
- 取消与启动竞争时，未启动的 ID 恰好退回一次，已启动的 ID 不得再作为未发送退回。取消和过期交接不能执行工具、分配附件 ID 或释放其他 Turn 的 Owner。

## 5. 验收条件与实施界限

| 反例 | 必须观察到的结果 |
|---|---|
| A、B 同读文件，A 先写，B 读后排队写，C 操作另一文件 | 读取不取 Owner，B 只读到稳定版本，C 不被阻塞。A 结束后 B 按版本安全应用或收到冲突 |
| 未知 `ll`、`ls > out.txt`、`grep x a \| tee b`、脚本改文件后失败、子进程尚未退出 | 无只读误放，无执行后补申请。核对归属再缩小范围，未结束进程不得提前释放。已有用户改动保持原归属 |
| 两个 Owner 交叉等待、取消排队、旧执行者迟到、用户回答和审批交错 | 无死锁、越权、重复派发或错误唤醒。固定种子重放一万条事件序列，结果可重复，终态不可逆 |
| 原生 API 的 D1 在可控工具安全点依次接收 A1、B1、A2 | 首轮加三次引导共四次请求，附件 ID 依次为 `1、2、1`，末次复用，`NextFileID=3`、去重记录数为 2。取消 C 不污染状态 |
| 单独用同步屏障卡住回合清理后、出队未启动、队列排空退出三个窗口，再注入 Steer 或 Cancel | 无词表、`zh-CN`、`en-US` 三种环境均按 FIFO 恰好一次处理。覆盖真正 Busy、Retry 失败、压缩暂停和恢复。原生 API 与 ACP 分别验证，不以其中一路代替另一路 |
| 人为让 D1 在两道门闩释放前分别失败 | 保留首个失败原因，服务和协程及时退出。禁止以休眠、重试发送、放宽断言或延长 CI 超时替代修复 |

在可控反例通过后，重复运行 D1 和既有 Steer、Cancel 回归。按 [CI 工作流](../.github/workflows/ci.yml) 在 Ubuntu 与 Windows 跑全量测试，Linux 运行竞态检测。实际执行记录见[验收报告](p43_acceptance_report.md)。

```sh
go test ./tests -run '^TestP41RemediationA1ThroughE3$/^D1_' -count=100 -timeout=5m
go test ./core/session ./desktop/service -run 'Steer|Handoff|Cancel' -count=1
go test ./... -count=1
go test -race -count=1 ./...
```

- [依赖审计](../scripts/audit_repo.go) 约束 Layer 1 的 Library、Tool 和 Safety 互不依赖，Session 和 Harness 可向下使用 Library。
- P4.3 使用受控执行器验证资源与路由契约，修复现有 Session 和桌面服务的交接链路。P4.4 接入真实 Loop，P4.5 注册七个基础工具。保留 Git 与本地更改设置所需的工作树和归属接口。此阶段不切换用户分支、不自动提交、不改 Fusion 执行逻辑。

## 6. 执行契约

1. `core.AgentRef` 绑定 Session、Agent、逻辑 Turn 和执行代次。`NewAgent` 配置上限，`Next` 以序号去重，不访问网络、磁盘和时钟。`Dispatcher.Apply` 接收宿主事件，返回动作。步骤内按原序保留调用状态，按索引和调用 ID 接收各自结果。Stop 转入 Stopping，收到 Drained 后方可释放。
2. `InvocationRequest` 携带已分配的回合、轮内序号、调用及基线。宿主生成执行实例。`Acquire` 先原子预留整组目标，锁外核对版本及持久化意图，`Validate` 在执行前再检查。排队期间权限变化时直接拒绝。只允许同一文件的唯一精确原文匹配刷新补丁基线。
3. `Release` 只接受读许可。所有修改通过 `Complete` 提交事实。`Quiescent` 表示写入活动已停止，`Complete` 表示证据完整。未停止时保持许可，宿主通过 `Settle` 提交最终证据。只有可靠净变化加入既有所有权集合。存疑范围由 `Reconcile` 在确认停止和重新核对后恢复，历史不明改动不能自动认领。`Library.Baseline` 绑定最近的核对代次，旧补丁即使仍可精确匹配也不能跨越该屏障。删除会话遇到在途执行返回 `ErrRunning`，遇到存疑记录返回 `ErrReview`，完成核对后才能删除。
4. 实例清单位于 `session/<sid>/runtime/change/<InstanceID>.json`，包含调用索引、来源、目标、操作与前后版本。只保存在本机，不随日志清理。启动扫描未结束和存疑记录。未核对完毕时禁止通过删除会话丢弃保护。工作树扫描用于本阶段隔离验证，时间与范围内文件总量相关。只有受控执行证据能确认中间写入，外部进程没有完整追踪保证。
5. 执行限制由宿主传入。默认输出软停 80%，连续非法 3 次，相同调用 3 次提醒、6 次收尾，上游重试建议最长 60 秒。仅零内容可重试。连续两次空响应终止，收尾最多一次。已完成工具不随压缩重发。

### P4.4 迁移结果

1. 每个 Turn 由自己的 Harness Loop 反复触发 `core/router`。`Next` 保持可重放。Router 直接向平级模块派发。原 `core/harness/router.go`、`dispatch.go` 的实现已迁入 [Router](../core/router/router.go) 和[动作派发](../core/router/dispatch.go)。桌面只投影状态，界面重连和补读均不会再派发工具。
2. Library 保留准入、排队、借用、版本判定和恢复屏障。Tool 继续判断 Shell 的访问模式。实际文件观测、读取和写入调度由 FileSystem 提供，Router 按执行身份把版本证据送回 Library。命中可复用结果也要复核当前权限与版本。
3. `ReleaseTurn` 表达结束决定。正常路径先收口在途修改，再由 Capsule 确认 `TurnEnd`，归还本轮 Owner 后通知 Session。异常退出遵循[故障恢复](harness_p44_loop.md#recovery)，不能为释放资源而伪造成功提交。

## 7. 事件注册

千位及以上为业务域，百位为功能类别，最后两位区分事件。`WittyKindToGroup` 保留完整前缀，如 5103 → 51，64012 → 640。按实际功能分配，未用百段不预设用途，允许同一功能继续申请新百段。保留 DataWitty 时间戳、序号、会话和强类型载荷。40、41、42 分别覆盖执行、派发及交互，50、51、52、53 分别覆盖归属、借用调度、变更及恢复。

| 编号 | 事件 | 语义 |
|---|---|---|
| 4001 | `KindHarnessStep` | 执行步骤完成 |
| 4002 | `KindHarnessSteered` | 已注入排队引导 |
| 4003 | `KindHarnessStopped` | 逻辑回合终止 |
| 4004 | `KindHarnessRetry` | 进入重试等待 |
| 4005 | `KindHarnessRetryResumed` | 重试等待结束并恢复请求 |
| 4006 | `KindHarnessRetryExhausted` | 重试次数耗尽 |
| 4007 | `KindHarnessFinalizing` | 进入禁用工具的收尾阶段 |
| 4101 | `KindHarnessCallValidated` | 调用参数校验通过 |
| 4102 | `KindHarnessResourceWaiting` | 调用正在等待资源 |
| 4103 | `KindHarnessResourceReady` | 派发前资源就绪 |
| 4104 | `KindHarnessDispatched` | 调用已交付执行器 |
| 4105 | `KindHarnessNotDispatched` | 调用未实际派发 |
| 4106 | `KindHarnessResultPaired` | 终态结果与调用完成配对 |
| 4201 | `KindHarnessQuestion` | 等待用户回答 |
| 4202 | `KindHarnessAnswered` | 已接收匹配的用户回答 |
| 4203 | `KindHarnessQuestionCancelled` | 提问已取消 |
| 4204 | `KindHarnessPermissionRequested` | 工具等待审批 |
| 4205 | `KindHarnessPermissionGranted` | 工具审批通过 |
| 4206 | `KindHarnessPermissionDenied` | 工具审批拒绝 |
| 4207 | `KindHarnessCompactRequested` | 等待单次压缩授权 |
| 4208 | `KindHarnessCompactGranted` | 单次压缩授权通过 |
| 4209 | `KindHarnessCompactDenied` | 用户拒绝本次压缩 |
| 5001 | `KindLibraryFree` | 资源进入无主状态 |
| 5002 | `KindLibraryAcquired` | 回合取得所有权 |
| 5003 | `KindLibraryReleased` | 回合归还所有权 |
| 5004 | `KindLibraryExclusiveAcquired` | 取得范围独占 |
| 5005 | `KindLibraryScopeReduced` | 独占范围收缩为已确认的文件所有权 |
| 5006 | `KindLibraryExclusiveReleased` | 释放范围独占 |
| 5101 | `KindLibraryRequested` | 收到访问请求 |
| 5102 | `KindLibraryQueued` | 请求进入等待队列 |
| 5103 | `KindLibraryAwakened` | 排队请求被唤醒 |
| 5104 | `KindLibraryGranted` | 签发临时借用许可 |
| 5105 | `KindLibraryReturned` | 归还临时借用许可 |
| 5106 | `KindLibraryDenied` | 拒绝资源访问 |
| 5107 | `KindLibraryCancelled` | 取消并移除请求 |
| 5108 | `KindLibraryTimedOut` | 等待请求超时 |
| 5109 | `KindLibraryRevoked` | 撤销失效许可 |
| 5201 | `KindLibraryVersionValidated` | 版本校验通过 |
| 5202 | `KindLibraryVersionInvalidated` | 旧版本基线失效 |
| 5203 | `KindLibraryCreated` | 创建文件 |
| 5204 | `KindLibraryModified` | 修改文件内容 |
| 5205 | `KindLibraryDeleted` | 删除文件 |
| 5206 | `KindLibraryMoved` | 重命名或移动文件 |
| 5207 | `KindLibraryModeChanged` | 修改文件有效属性 |
| 5208 | `KindLibraryChangeRecorded` | 变更证据已持久化 |
| 5301 | `KindLibraryVersionConflict` | 文件版本冲突 |
| 5302 | `KindLibraryScopeConflict` | 资源范围冲突 |
| 5303 | `KindLibraryDeadlock` | 拒绝导致循环等待的请求 |
| 5304 | `KindLibraryPendingReview` | 存疑范围进入写保护 |
| 5305 | `KindLibraryReconciled` | 建立新的已核对基线 |
| 5306 | `KindLibraryInterrupted` | 执行活动中断 |
| 5307 | `KindLibraryRecovering` | 开始恢复 |
| 5308 | `KindLibraryRecovered` | 恢复完成 |
| 5309 | `KindLibraryRecoveryFailed` | 恢复失败 |
