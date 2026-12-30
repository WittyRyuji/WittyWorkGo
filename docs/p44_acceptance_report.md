# P4.4 实施与验收报告

2026-12-30 · 基线 `dev` / `a153e29` · Go 1.27.3 · Windows amd64 与 Linux amd64

[实施计划](p44_implementation_plan.md) · [正式设计](harness_p44_loop.md) · [三线实测与用量](p44_provider_live_report.md) · [阶段总图](harness_design_v2.md#p44-loop)

## 1. 交付结论

单 Turn Loop 已接入桌面和无头运行契约。Windows 工程门禁、Linux 全量及竞态、三个真实协议的禁用工具与软停对照通过。macOS 有双架构交叉编译证据，缺少 macOS 主机实跑。**本次覆盖 P4.4 的受控执行路径，P4 大阶段仍在进行。**

| 批次 | 主要落点 | 本次结果 |
|---|---|---|
| 1. 契约 | [核心事件](../core/core.go)、[路径](../core/data_local.go)、[审计](../scripts/audit_repo.go) | 注册 30K 至 33K，保留 uint16、域 64 及既有编号。Go 和 TS 验证跨符号位、保留编号与越界输入 |
| 2. 文件及内存 | [FileSystem](../core/filesystem/filesystem.go)、[写入调度](../core/filesystem/queue.go)、[Lattice](../core/lattice/lattice.go)、[写回](../core/lattice/buffer.go) | 根级顺序、边界检查、异步确认、按需扩容、共享额度和外部压力调节 |
| 3. 历史 | [记录](../core/capsule/record.go)、[恢复](../core/capsule/recovery.go)、[索引](../core/capsule/index.go) | 版本 2 的逻辑记录、单回合发布、跨分片读回、仅索引 FTS5、旧索引事务迁移及 UI 改名 |
| 4. 资源 | [Drive](../core/drive/drive.go)、[Library](../core/library/borrow.go)、[Router](../core/router/dispatch.go) | P4.3 资源准入与变更核对保留。决策与派发迁往独立包，受控读取按版本和权限复用 |
| 5. 线路与计量 | [wire](../core/provider/wire/wire.go)、[会话运行接口](../core/session/run.go) | 禁用工具覆盖附加参数。重试、摘要和收尾用量独立计入，累计快照去重 |
| 6. 执行 | [Loop](../core/harness/loop.go)、[单槽入口](../core/session/turn.go)、[存储派发](../core/router/storage.go) | 新 Turn 启动新 Loop。步骤内保持 Running，定向引导与排队分离，按失败位置区分继续、重试与待核对 |
| 7. 桌面 | [服务](../desktop/service/session.go)、[设置](../desktop/ui/component/settings/SessionsTab.tsx)、[前端事件](../desktop/ui/bridge/streamReducer.ts) | 新增内存设定、实际额度、等待状态、继续入口、子会话三轮视图、重试倒计时 |
| 8. 验收 | [跨包验证](../tests/harness_p44_test.go)、[桥接用例](../desktop/ui/bridge/bridge.test.mjs) | 对照五条原生线路、独立 ACP、三条付费协议、存储迁移、强制退出和大日志 |

## 2. 执行、兼容及修改界限

一个 SID 同时只有一个活跃 Turn。每个 Turn 拥有一个 Loop，循环内反复触发 Router。主会话和持久子会话共享同一个物理历史与调用索引。子 SID 单独保存生效的输入投影和私有证据。临时审查只接收明确提供的输入，最终结果经父回合交接，任务结束释放临时额度。

- 保留 `Session.Admit`、`NextDispatch` 和桌面交接职责。`session.ManagerConfig.Runner` 显式注入，缺少执行者时拒绝发送。`PrepareStep` 和 `CommitStepTurn` 独立入口仍保护空闲槽，活跃回合走内部已绑定路径。
- `provider.Request` 保持原有九字段。新增的强类型工具控制放在 `Request.Shape.ToolChoice`。原接口断言继续通过。
- 原先的三轮回放文件改为 `current_sse_ui.jsonl`，读取端使用 `DataLocal.SessionCurrentWindow` 和 `Session.LoadWindow`。迁移时从历史重建验证后才删除旧投影。旧失败记录仍可读，保留失败消息、附件及已有超大备份的兼容处理。
- 新历史在 `TurnEnd` 记录引用。应用打开时根据确认记录判断是否需要继续，不自动发起推理。旧版本不能安全写入已升级的分片，不建议对同一数据目录交替运行新旧二进制。
- 仍保留 P4.2 的单次 4096 token 可见结果约束、模型窗口策略、日志本机留存和压缩断点规则。输入预算、实际 Usage 与 Lattice 字节相互独立。
- 真实七工具注册留给 P4.5。P4.6 权限产品和 Phase 7 Fusion 编排未开放。未自动暂存工程修改、创建分支、提交或推送。

## 3. 反例与修复证据

| 场景 | 观测与处理 |
|---|---|
| 零内容重试、已有输出、Stop 中断等待 | 显式 0 不重试，2 次重试最多 3 次尝试。有部分输出时不盲目重发。停止打断等待 |
| 多条定向引导、旧目标、独立队列 | 忽略过期身份，同回合按序注入。D1 保留旧协议四个独立请求和附件编号 1、2、1 的断言 |
| 失败后继续 | 已完成工具的第二次模型请求失败后，普通 Retry 被拒绝。Continue 恢复后工具只执行一次，重复 Continue 被拒绝 |
| 六个进程退出点 | 独立测试进程在输入确认、步骤开始、块确认、步骤确认、最终回答确认、回合确认时直接退出。重开后不把未核对的调用当作成功，最终回答只补发布，已提交历史不重复 |
| 跨分片与重复确认 | 10 MiB 合成正文跨卷保存。相同块再次提交返回相同位置。重复 TurnEnd 被拒绝。删除指针库后可重新生成原文 |
| 仅索引检索 | 旧 FTS 表与旧投影迁移后，实际 SQLite 查询得到一条索引记录、零个可读全文列值。中文单字、双字、长句及英文短语均能定位原文 |
| 父子会话隔离 | 同一根下两个 SID 各保存两轮，删除根索引后重开。历史和用量按 SID 正确，拒绝错误根读取。删除子 SID 后根仍可访问 |
| 同版本读取 | A 首读、B 首读、B 再读、文件改动后 B 再读共四次。两次热页命中。B 首次仍获得内容，下一次只收到原位置引用，文件修改后获得新正文 |
| 独立临时审查 | 私有输入未进入父方请求，最终报告只接收一次。释放后回到原内存占用，无持久子目录 |
| 4、8、12、16 MiB 前后一个字节 | 短尾部与整块均确认，第四块滞后时复用已确认空间。全阻塞时普通写入等待，应急区上界 8 MiB，错误确认不能伪装成功 |
| 桌面增量合并 | 全量复测捕获首个文本批次被拆成两帧。计时改到首个增量到达处，旧定时器按代次失效。新增反例与既有两项测试在 Windows 和 Linux 各复验 10 次 |

开发中还修正了首次 Usage 回报遇到空分模型表、预算收缩到零后无法恢复、共享根增量写入未遵守滚卷线、截断文本丢失、旧引导中断时工具缺少配对等问题。

新版本自动重试会消耗旧测试只注入一次的 HTTP 500。手动 Retry 夹具明确把自动重试设置为 0，并断言该设置生效。保留原失败卡、附件、缓存和请求次数断言。自动重试使用独立的反例测试覆盖。

## 4. 压力测试与占用量

`TestP44Stress` 只在显式启用时运行。测试数据来自临时目录和本地模型替身，未向真实上游发送压力请求。

| 指标 | Windows amd64 | Linux amd64 |
|---|---:|---:|
| 并发逻辑 SID | 32 | 32 |
| 根汇总模拟输入 token | 1,024 | 1,024 |
| 32 SID 用例中 Lattice 在管峰值 | 532,480 B | 515,840 B |
| 单回合模拟步骤 | 500 | 500 |
| 已配对受控工具 | 499 | 499 |
| 500 步用例中 Lattice 在管峰值 | 16,640 B | 16,640 B |
| 整组压力用例耗时 | 20.04 秒 | 11.78 秒 |

首轮 32 SID 试验因每个短响应预占 4 MiB 而超出 128 MiB 总预算。改为短页起步、尾部按实际大小申请、扩容前计入新旧分配，并在压力时提前封块。复验时所有会话完成，32 SID 阶段结束时在管占用回到 0。

下表是 32 SID 用例追加 5、64、256 MiB 各一份成功与失败运行日志后的**文件逻辑长度**。每条日志按真实字节长度验证。此时尚未提交这些日志对应的第二轮任务，因此成功日志仍在保留期。

| DataLocal 分类 | Windows 字节 | Linux 字节 |
|---|---:|---:|
| 本机运行日志 | 681,574,400 | 681,574,400 |
| stdout / stderr 边界 | 374,400 | 374,400 |
| 历史分片 | 80,149 | 80,142 |
| 各 SID 的模型上下文 | 8,896 | 8,896 |
| 根界面投影 | 312 | 312 |
| SQLite 及其附属文件 | 4,316,792 | 4,399,192 |
| 其他元数据及执行清单 | 35,934 | 35,934 |

工程源码、工程原生日志、编译产物和 Git 工作树在本项压力测试中都未生成。工具日志共 650 MiB，历史没有相应增长到日志量级。成功日志回收和异常留存另由 P4.2 运行日志测试覆盖。

Windows 压力测试进程在日志阶段之后的一次系统采样给出当时累计峰值工作集 81,332 KiB、写传输 722,821,163 B。这项采样只覆盖测试进程和该采样时刻之前的活动。文件逻辑长度、操作系统传输量、Lattice 记账和 SSD 实际写放大不能互相替代。未测量完整 Unreal 工程、物理块占用、硬件寿命或生产模型的节省比例。

<a id="stream-pressure"></a>

### 4.1 后续验证 · Context 与 Harness Loop 间的 SSE 增量

原先的 32 SID 用例每个会话只产生短回复。650 MiB 来自工具进程日志。它们分别测试会话并发和运行日志隔离，无法说明长回复在内存中的副本数量。为此增加了 [TestP44StreamingPressure](../tests/harness_p44_test.go)，原用例仍然保留。

本轮将正文及思考增量交给 StepBuffer。会话保留条目标识、区间长度、签名与工具顺序，协议适配器只在请求显式选择增量模式时省去 Done 全文。Capsule 用分块校验时恢复的同一份消息向 Loop 交付上下文。单个生产者等待其他步骤的写回时可被取消。设置页显示的是 **Lattice 缓存上限**。Go 运行时、GC、WebView2 和 SQLite 查询保持原有管理方式。

使用真实 Chat SSE 解码器处理本机生成的 8 KiB 增量，每个会话先接收 2 MiB 思考，再接收正文。全部流到达最后一个增量并阻塞在 Done 之前时，采样 Go 堆相对测试空载的增量。统一采样点后仍会受异步写回进度影响。测试代码在采样前主动回收垃圾，产品 GC 设置未改动。测试不发起付费请求。

| Windows amd64 | 8 SID × 10.25 MiB | 32 SID × 8.25 MiB |
|---|---:|---:|
| 同批有效增量总量 | 82 MiB | 264 MiB |
| 修改前单次测量 | 326.84 MiB | 额度耗尽，未跑完 |
| 交接修复后三次测量 | 68.73、72.57、72.56 MiB | 126.71、117.04、64.49 MiB |
| 修改前 Done 重复正文 | 82 MiB | 未跑完 |
| 修改后 Done 重复正文 | 0 B | 0 B |
| 修改后前台增量及历史正文校验 | 3/3 通过 | 3/3 通过 |

Linux amd64 最终独立复验中，8 路和 32 路的在途堆增量分别为 56.76 MiB、89.03 MiB，重复正文均为 0 B。32 路的缓存池峰值为 134,216,448 字节，所有请求完成后池内已用额度归零。

Windows 8 路交接修复后三次测量的中位数为 72.56 MiB，比修改前单次基线低约 77.8%。该数字只反映测试时刻的在途堆增量。不能据此推算完整进程峰值、全模型请求的内存降幅或计费 token 节省量。

另测原生和 ACP 交错帧、延迟到达的思考签名、仅发送 Done 的旧适配器、独立 Provider 调用兼容性、跨块中文字符、中断后已确认块及尾部恢复、慢写盘下的跨 Step 等待和取消。逐会话比对前台增量与落盘读回的 SHA-256，调用结束后检查 Lattice 已用额度归零。

本轮 SSE 调整通过 Windows 七项门禁、51 项前端测试及 Linux 全量与竞态测试。正式审查发现旧版安全点 Steer 会把已接收正文的收尾写入一起取消。37 字节和刚好 4 MiB 两个反例均可复现。修正后，普通生产等待仍响应取消，已封块按原身份完成确认，收尾元数据使用回合提交上下文。两个反例和相关取消、交接测试通过定向复验，Windows D1 连续 100 次通过，Linux 相关竞态复验和 Windows 桌面构建通过。上表使用修复后的最终样本。本轮无新增付费请求。

复验入口如下。它与原来的 `WITTY_P44_STRESS` 日志负载分开。

```powershell
$env:WITTYCODE_OFFLINE = '1'
$env:WITTY_P44_STREAM_PRESSURE = '1'
go test ./tests -run '^TestP44StreamingPressure$' -count=3 -timeout=7m -v
```

### 4.2 桌面流式显示与交付

[桌面修复计划](p44_desktop_stream_fix_plan.md) · [完整验收](p44_desktop_stream_acceptance.md) · [原始基线](p44_desktop_stream_baseline.csv) · [修前补测](p44_desktop_stream_before.csv) · [修后逐次记录](p44_desktop_stream_after.csv) · [逐项对照](p44_desktop_stream_comparison.csv)

第 4.1 节在 Go 层核对增量与持久化。Windows 原生窗口曾在历史完整时只显示 244/272、250/272 段。后续修复把传输完整性、增量解析和滚动调度限定在 Desktop。完整矩阵中，33 次原生与 18 次浏览器执行均按序显示全部内容，正常路径无补读或重复请求。六次原生大回复均为 272/272。审查修正乱序预算后又做了 15 次原生定向复验，单独记录。Lattice 仍只管理 Context 与 Loop 间的缓存。

## 5. 验收命令与结果

| 检查 | 结果 |
|---|---|
| `scripts/verify_gates.ps1` | 7/7。格式、vet、AST 双语与依赖、Wails 和事件一致性、旧桥接冻结、本地化、TS、51/51 桥接测试、25 个有测试的 Go 包及六平台构建通过 |
| Windows D1 独立 100 次 | 通过，36.685 秒 |
| Linux 普通 Go 全量 | 通过，独立容器使用只读代码与本机模块缓存，禁用外部网络 |
| Linux `go test -race -count=1 ./...` | 通过。最后一项桌面合并计时调整后单独复验受影响的三个测试，竞态模式 10 次通过 |
| Linux D1 独立 100 次 | 通过，桌面计时调整后再次运行耗时 18.362 秒 |
| Windows 桌面正式构建 | `scripts/build_desktop.ps1 -SkipGates` 复用已通过的门禁，桌面标签 vet、Vite 和 Wails 构建通过，临时产物清理成功 |
| 真实线路 U1 | OpenAI、DeepSeek、Gemini 各 3 次成功请求。9 次上游实报合计 1,096 token。一次 403 无准确用量，预算继续保留安全预留 |

复验入口为：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/verify_gates.ps1
go test ./tests -run '^TestP41RemediationA1ThroughE3$/^D1_' -count=100 -timeout=5m
go test ./tests -run '^TestP44' -count=1
$env:WITTY_P44_STRESS = '1'
go test ./tests -run '^TestP44Stress$' -count=1 -v -timeout=6m
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -SkipGates
```

真实付费测试不随上述命令运行。Linux 复验在 `golang:1.27.3-bookworm` 中使用 `CGO_ENABLED=0` 的普通测试及 `CGO_ENABLED=1` 的竞态测试。产品构建保持 Pure Go。

## 6. Windows 桌面走查

通过隔离的 WebView2 用户目录与临时 Go overlay 连接仅供本次测试使用的回环调试端口。独立正式构建未包含调试 overlay。

1. 进入 Settings 的 Sessions 页面。初始固定 128 MiB，压力阈值 85%。
2. 更改为 256 MiB、Free Mem 11%、压力 84%、重试次数 0。检查隔离设置文件并重启，四项均保持正确。
3. 最终界面可直接输入 131072 MiB。自动模式下观察到有效额度 7416 MiB，配置额度和实时允许额度分别显示。该值随外部可用内存变化。
4. 调试窗口已关闭。走查期间 WebView2 报告 `/wails/custom.js` 返回 404，运行时正常装载，未阻止上述操作。Vite 仍有个别压缩分块大于 500 kB 的提示。

交互、错误恢复、旧消息和子会话边界还使用服务层及桥接用例验证。未通过真实用户账号和真实工作区手动遍历所有故障场景。

## 7. 唯一一次正式审查与定向验收

在实施、完整工程验证和桌面走查后，按执行归属、调用配对、持久化、并发、迁移、安全、用量、注释和依赖约束进行了一次正式审查。审查提出的两项阻塞风险已修复。

| 风险 | 处置及定向证据 |
|---|---|
| 根视图关闭后子 SID 仍在使用原写锁，重开根视图可能创建新的锁 | Manager 按 RootSID 保持同一个写入锁。树成员创建和删除互斥。存在持久子会话时拒绝删除父会话。混合 SID 或未闭合分片不触发原始分片同步通知。扩展 `TestP44SharedRoot` 覆盖根重开、父删除、隔离和禁止直接同步 |
| 已提交历史与旧会话头并存，旧投影可能掩盖已完成的步骤 | 打开时对照索引的最大已提交回合、会话头和物理分片，发现落后则重建并强制刷新投影。`TestP44HeaderGap` 在两轮历史中回写旧头和旧上下文，重开恢复两轮且不重新推理 |

修复后在 Windows 运行 Capsule 全包、Session 与桌面相关测试、P4.2/P4.4 及恢复用例，并执行受影响包的 vet 和仓库审计。Linux 运行 Capsule 全包及 Capsule、Session、跨包相关用例的竞态复验。两个核心包在 Windows、Linux、macOS 的 amd64 与 arm64 六个目标上重新编译。常规 Windows 桌面构建再次通过，未引入调试 overlay。以上均通过。没有进行第二轮全面审查。

**验收结论**　正式审查发现的阻塞项已清除。下列平台证据与适用范围仍需区分。

## 8. 范围与后续风险

- macOS amd64、arm64 交叉编译已通过。缺少 macOS 真机的系统内存采样、文件身份、写回和异常退出证据。
- 内存预算限定 Lattice 管理的分配。Go 运行时、模型输入投影、SQLite 和 WebView2 仍会在池外分配。未确认尾部可能在进程异常退出时丢失。
- 位于本机的运行日志与变更证据不直接进入 Capsule。受控写入能提供可靠归属，外部编辑或证据不足时保留核对屏障。
- Drive 的跨 SID 复用适用于可信读取端口。生产七工具、完整权限交互、Fusion 编排及真实云同步不在本轮交付范围。
- 本报告记录提交前的本机验收。远端结果请按提交 SHA 查看 [Go CI](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml)。
