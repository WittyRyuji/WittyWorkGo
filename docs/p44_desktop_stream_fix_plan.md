# P4.4 Desktop 流式显示修复计划

2026-12-30 · 适用工作区 `dev` · **已实施并完成验收**。本文保留原始对照、计划和门槛。执行结果见[修复报告](p44_desktop_stream_acceptance.md)、[完整矩阵](p44_desktop_stream_after.csv)和[逐项对照](p44_desktop_stream_comparison.csv)。

[原始压测 CSV](p44_desktop_stream_baseline.csv) · [桌面契约](desktop_design.md#p44-desktop) · [P4.4 设计](harness_p44_loop.md#routing) · [此前的内存压测](p44_acceptance_report.md#stream-pressure)

**首要目标是用户在当前窗口拿到完整回答。** 其次是持续出字时保持界面响应，避免长回复反复解析和布局。即使上游已经结束，界面落后的部分也要自动追平。用户无需重新打开会话、重新请求模型或重新执行工具。

| 顺序 | 优先级 | 本批可独立验证的结果 |
|---|---|---|
| 0 | 基线 | 锁定原始样本，建立可复跑的同负载测量 |
| 1 | P1 交付完整性 | 大事件不走 Wails 临时载荷路径。缺段可检测，提交后按目标回合自动补齐 |
| 2 | P1 增量解析 | 每个正文增量只扫描一次，跨帧语法和原生思考块的顺序保持正确 |
| 3 | P2 渲染与滚动 | 封闭块稳定复用，未闭合长块有独立上限，滚动布局每帧合并 |
| 4 | 联合验收 | 原生 Wails 和 Desktop API 分别跑对应的原始样本矩阵，交付原始复测数据和逐项对照 |

> [!IMPORTANT]
> **生产代码、测试和压测入口限定在 `desktop/`。** 计划阶段保留本文与原始 CSV。实施阶段另交付验收报告和前后对照。不得修改 `core/` 下的任何包，尤其是 Lattice、Harness、Session、Provider、Router、Capsule 和 FileSystem。保留现有写回、压缩、Usage、日志、历史格式、恢复和工具权限契约。禁止让 Lattice 保存桌面重放队列、DOM、滚动状态或 SQLite 查询内存。
>
> 实施须遵守 [guideline.md](guideline.md)、[go_style_guide.md](go_style_guide.md)、[layout_spec.md](layout_spec.md#p44-dag) 和 [HANDOFF.md](HANDOFF.md)。所有新增或修改的 Go 声明和测试函数使用英文在上、中文紧随的有效注释，解释锁、代次、异步回调与清理顺序。使用强类型 DTO、表驱动测试及各包现有聚合测试文件。用户文案进入 `desktop/ui/locale/{en-US,zh-CN}.md`，两种语言同步键与占位符。保持 Pure Go、Windows 构建隔离和既有审计门禁。

## 1. 证据与边界

### 1.1 目前能确认的事实

1. **原生窗口存在缺尾。** 每次输出 4,456,448 字节，272 段。`native05` 实时结束仅 244 段，`native11` 为 250 段。两次重开和磁盘均为 272 段。控制台分别报告 14 和 11 次 `/wails/eventpayload/` 取回失败。必须在实时窗口处理该故障。
2. **404 与积压高度相关，尚未逐事件证实过期原因。** 仓库使用的 Wails v3.1.0 在 `pkg/application/webview_window.go` 的 `DispatchWailsEvent` 中对 `event.ToJSON()` 计长。大于 8,192 字节的事件可能被暂存，`event_payload_store.go` 的保留时间为 30 秒，按窗口一次性取回。过期、已取回或窗口不匹配均可能导致 404。不能把 30 秒当成正常传输预算。
3. **解析开销随累计正文增长。** [streamReducer.ts](../desktop/ui/bridge/streamReducer.ts#L797) 在同一正文分支调用 `parseInlineThinkSegments` 与 `splitInlineThinkTags`，后者在 [activityExtractor.ts](../desktop/ui/bridge/activityExtractor.ts#L159) 再调用前者。每次都传入累计的 `rawTextBuf`。Go 端移除全文缓冲后，前端仍有自己的 `rawTextBuf` 和 `reasonBuf`。
4. **布局和绘制存在独立热点。** 在 1 MiB 的一次采样中，`scrollHeight` 读取约占 28.5% 的 CPU 采样点。关闭 CPU 采样后两次仍有 15 和 14 次超过 100 ms 的停顿。旧版与当前版在同一 Chrome / Desktop API 环境的大回复都会卡顿，缺少旧版原生 Wails 的同条件样本，不能把差异归因于某次 Go 改动。

### 1.2 明确不做

- 不恢复 Go `textBuf`、`reasonBuf` 或带全文的会话 Done 帧。正文和思考仍以增量到达，结束帧只负责边界及已有元数据。
- 不升级、补丁修改或替换 Wails，不调整其 TTL、全局事件容量、系统内存或 GC 参数。不通过放慢上游、扩大队列、降低刷新率、禁用 Markdown、截尾或重开窗口取得通过。
- 不修改 `scripts/`、`tests/`、`main.go`、`go.mod`、依赖锁文件、CI 或公共事件编号。可运行现有门禁及跨包测试。保持 `witty:interact`、授权、远端 ACP、Fusion 和主窗口信任边界。
- 不增加 Wails 导出方法，不复用发送、重试、继续、压缩等有副作用的接口进行修复。不直接读取 SQLite、分片或 `current_sse_ui.jsonl` 来生成生产界面。测试夹具可只读核实临时数据目录。

<a id="baseline"></a>

## 2. 第 0 批 · 固定可比较的基线

### 2.1 原始数据不可覆盖

[`p44_desktop_stream_baseline.csv`](p44_desktop_stream_baseline.csv) 保留原始实测数据。UTF-8 BOM，22 列、26 条记录、23 个独立样本。`native02`、`old02`、`new02` 各有思考和正文两行。源文件 4,058 字节，原始 SHA-256 为 `314ab631f21d756afaadf12be6119f49b4c67ce7254d61428f3eaa0433ce5e1b`。仓库按 LF 规范化时，只将 CRLF 转为 LF 并保留 BOM，SHA-256 为 `769f286939e2f3278765371015667be5cb7dbcfbe02f27e3e2893f75b48cc2fb`。不要修改原文件、列顺序、行顺序或空值。

压测使用含未提交 P4.4 实现的 `dev` 工作区，HEAD 为 `a153e29`。仅检出该提交无法复现本次桌面状态。计划编写时的桌面源码指纹为 `176ceeba281b28e9722afefb56b99c994d36a1c26cd7817d8d78bfd514dafe03`，覆盖桌面目录内 Git 跟踪及未忽略的 149 个现存文件。算法为路径按字典序排列，依次累计相对路径 UTF-8、一个零字节、文件 SHA-256 原始 32 字节，再对整体取 SHA-256。该指纹用于判断后续重跑的源码是否变化。

**CSV 里的“改动前 / 改动后”描述的是上一轮 Go SSE 正文收敛。** 本次 Desktop 修复的主对照是 `native01–11` 和 `new01–06`。`old01–06` 仅作更早版本的参考。同名编号跨传输不合并统计。原文件只包含汇总数据，无法从中恢复未保存的逐帧轨迹。

| 本轮修复前样本 | 负载 | 编号更新 P95 / 最长，ms | >100 ms 次数 | 末段落后，ms | 实时结束 |
|---|---|---:|---:|---:|---:|
| native01 | 短正文 | 40.2 / 60.0 | 0 | 89 | 160/160 |
| native02 | 展开思考、正文 | 40.3 / 50.2，20.4 / 40.2 | 0，0 | 正文 73 | 300/300 |
| native03 / native07 | Markdown 16,946 / 33,110 B | 50.2 / 50.6，50.1 / 53.2 | 0，0 | 81，85 | 450/450，880/880 |
| native04 / native06 | 67.5 / 400 KiB | 50.1 / 51.6，52.4 / 79.7 | 0，0 | 99，114 | 540/540，400/400 |
| native08 | 1 MiB，CPU 采样开 | 159.7 / 189.6 | 24 | 3,658 | 256/256 |
| native09 / native10 | 1 MiB，CPU 采样关 | 129.2 / 183.0，133.2 / 148.8 | 15，14 | 2,635，2,537 | 各 256/256 |
| native05 | 4.25 MiB，采样提前终止 | 508.0 / 552.4 | 至少 63 | 缺测 | 244/272 |
| native11 | 4.25 MiB | 700.9 / 791.4 | 91 | 缺测 | 250/272 |
| new01 | 当前 Desktop API，短正文 | 40.8 / 60.3 | 0 | 86 | 160/160 |
| new02 | 当前 Desktop API，展开思考、正文 | 41.2 / 60.1，40.1 / 60.3 | 0，0 | 正文 82 | 300/300 |
| new03 | 当前 Desktop API，Markdown | 60.4 / 71.2 | 0 | 81 | 450/450 |
| new04 / new06 | 当前 Desktop API，67.5 / 400 KiB | 61.0 / 81.3，70.8 / 100.5 | 0，1 | 95，93 | 540/540，400/400 |
| old05 | 旧版 Desktop API，4.25 MiB | 3,636.9 / 4,852.4 | 10 | 9,476 | 272/272 |
| new05 | 当前 Desktop API，4.25 MiB | 3,089.1 / 4,636.4 | 9 | 8,654 | 272/272 |

`native05` 的 192 是逐帧探针最后观察到的编号，244 是另行核对的实时结束数量。`native11` 缺 22 段。两者末段都未实时出现，不能填 0、用重开延迟代替或计算末段提升百分比。`native06–08` 开启了 CPU 采样。思考只从展开后计时，终态仍核对完整编号。

### 2.2 重建负载及计量方法

实施时将离线回放入口置于 `desktop/ui/bridge/stream-pressure.mjs`，与普通测试隔离。复用本地 Node、现有前端工具和隔离的 WebView2 测试启动方式。固定命令接口为 `node desktop/ui/bridge/stream-pressure.mjs --transport wails --runs 3 --out output/playwright/<run-id>`，测试 Chrome 时将 `wails` 换成 `dev-api`。运行编号由夹具生成或传入，新建目录时拒绝覆盖其他运行结果。不得在生产程序启用调试端口，禁止访问真实密钥、付费服务或用户会话。原试验使用 Windows amd64、1440 × 900、前台可见窗口和全新会话。原生用正式 UI 加临时测试 overlay 指定独立 WebView2 目录和回环调试端口。Chrome 使用同一 UI 构建加本机 Desktop API。记录系统、WebView2 / Chrome 版本、缩放、刷新率、可见性、构建标识及 CPU 采样开关。

| 编号 | 场景 | 分段 | 原定时器 ms |
|---|---|---:|---:|
| native01，new01 | plain | 160 | 20 |
| native02，new02 | mixed，前 150 段思考 | 300 | 15 |
| native03，new03 | markdown | 450 | 10 |
| native04，new04 | wide | 540 × 128 B | 7 |
| native05、11，new05 | wide | 272 × 16,384 B | 12 |
| native06，new06 | wide | 400 × 1,024 B | 7 |
| native07 | markdown | 880 | 10 |
| native08、09、10 | wide | 256 × 4,096 B | 12 |

复用前次合成内容。下面的 JavaScript 仅描述测试数据，`i` 从 0 开始。长度统计只计算增量字段的 UTF-8 字节，排除 SSE 帧头与 JSON 外壳。

```js
const reasoning = kind === "mixed" && i < count / 2
const tag = (reasoning ? "R" : "T") + String(i + 1).padStart(5, "0")
const tick = String.fromCharCode(96)
let text = tag + " 流式输出。 "
if (kind === "plain") text = tag + " "
if (kind === "wide") text = tag + " " + "x".repeat(size - 8) + "\n"
if (kind === "markdown") {
  const lead = i % 8 === 0 ? "\n\n### 模块状态\n\n" : i % 8 === 1 ? "- " : " "
  text = lead + tag + " **检查** " + tick + "a.go" + tick + " 状态。" + (i % 8 === 7 ? "\n" : "")
}
```

- 本机 Chat Completions SSE 每帧只带一个 `reasoning_content` 或 `content` 字段。首帧前等 160 ms，之后按表中间隔逐帧发送，最后发送 stop、Usage 和 `[DONE]`。保留每段真实发送时刻。原测实际发送间隔 P95 多为 16 或 31 ms，以 CSV 中的值为准。
- 保持原探针口径。`MutationObserver` 只置脏，`requestAnimationFrame` 只检查当前气泡尾部及展开的思考项末尾。记录末个完整编号改变的时刻。相邻改变之差取排序后 `floor((n−1)×0.95)` 项。统计严格大于 100 ms 的次数，另记最长间隔、最大编号跳幅和首次可见延迟。末段落后为最后编号首次显示时间减去同机上游发送该段的时间。跨进程统一时钟基准，禁止拿秒级 `DataWitty.ts` 推算毫秒耗时。
- 收集输入时刻、桌面发出、前端收到、解析完成和实际可见时刻，用同一编号关联。另记 rAF 间隔、主线程长任务、解析扫描量、Markdown 重绘量、布局读取、积压和回补原因。热路径不逐帧查询全 DOM，不记录真实消息。数字合并显示不等于丢段，终态单独按顺序核对每个标记。
- 首先在未改动的源码上用新夹具跑一遍，保存为补充基线。每种配置预热一次，再独立运行三次。每次使用新会话，两个传输串行，保持窗口可见且固定大小。实际发送时长与对应原样本相差超过 10%，或发送间隔 P95 相差超过 `max(2 ms, 15%)`，该轮仍保存，但性能对照标为不可比，需在恢复同等节奏后补测。超时、漏段和错误不能以不可比为由移除。

<a id="delivery"></a>

## 3. 第一批 · P1 大事件交付与缺尾恢复

**选择**　正常流使用有界内联分片。遇到缺口先在前端等候迟到片段，回合提交后从现有只读历史自动核对并补齐。整个过程中不维护另一份可重放的 Go 端全文。出现不可恢复的在途缺口时，界面显示同步状态，保留已验证前缀。历史提交前无法保证恢复尚未持久化的内容。

### 3.1 代码位置和职责

| 位置 | 实施内容 |
|---|---|
| [desktop/service/session.go](../desktop/service/session.go#L1812) | 保留 `deltaCoalescer` 的 24 ms 窗口、首个增量起算、代次和非增量前 Flush。合并条件补充 ItemID、回合和请求边界。Send、Steer、Retry、Continue、Compact 的所有发送出口均须覆盖 |
| [desktop/desktop.go](../desktop/desktop.go#L230)、[service.go](../desktop/service/service.go#L60) | 在宿主装配处包装现有 EventSink。保持内部接收 `core.DataWitty` 的契约及原测试。新增 `desktop/service/stream_delivery.go`，只负责桥接编号、完整性统计与小型终态摘要 |
| [desktop/launch_windows.go](../desktop/launch_windows.go#L88) | 仅主窗口的 `wailsEventSink.Emit` 处理本机传输分片。用实际 `CustomEvent.ToJSON()` 字节数验限。Wails 依赖仍只出现在原有 Windows 文件 |
| [desktop/devapi/devapi.go](../desktop/devapi/devapi.go#L164) | 处理 `SSEEventHub` 每客户端 64 项队列的静默丢弃。保留回环限制、Host、Origin、Bearer 和现有路由 |
| [events.ts](../desktop/ui/bridge/events.ts#L1078)、拟新增 `desktop/ui/bridge/streamDelivery.ts` | 早期 Wails 监听、正式监听与 EventSource 统一校验身份、去重、重排、重组和缺口标记，之后才交给 React |
| [useLiveBootstrap.ts](../desktop/ui/src/hooks/useLiveBootstrap.ts#L374)、[streamReducer.ts](../desktop/ui/bridge/streamReducer.ts#L1235) | 批量消费与终态屏障，区分已接收、已应用、已显示、已提交。状态推进不依赖动画是否完成 |
| [windowHydrator.ts](../desktop/ui/bridge/windowHydrator.ts#L73)、[useSessionCrud.ts](../desktop/ui/src/hooks/useSessionCrud.ts#L436) | 复用历史映射及打开代次保护，只修复匹配回合，保留前后其他消息和当前滚动锚点 |

### 3.2 桌面传输契约

1. **编号位置。** 仅在桌面合帧完成后为每个逻辑事件分配 `deliveryNo`，从 1 连续增长。以 `sid + turnSeq + turnId + epoch + streamId` 标识一次投递，`streamId` 是本次桌面投递的临时标识。Start 绑定身份，后续事件沿用，结束或重试隔离。保留原 `seq/ts/kind/domain/payload`。禁止使用 `seq + 1` 判断缺包，合帧本来就保留最后一个源序号。回合外提示、`seq=0` 的发送拒绝和独立 Compact 保持原身份，不能串入另一轮。
2. **元数据。** 在传输 DTO 上增加可选 `delivery`，含版本、上述身份、`deliveryNo` 和最终校验信息。小事件沿用 `witty:data`，无扩展字段的旧事件仍可消费。普通调用方、Go 核心事件号和 Session 状态类型均不改变。对外发布按同一流串行，禁止在状态锁内调用 WebView 或等待客户端。
3. **原生大事件。** 对完整封装以 **6 KiB** 为内联目标，给 8,192 B 阈值留余量。超出时仅在 Wails 桥内把一条已序列化的逻辑事件拆为 `witty:data-part`。每片包含身份、编号、`partIndex`、`partCount`、`totalBytes` 和至多 3,840 个原始字节的 Base64 数据。实际封装仍超过目标时递减片长。按字节合并后一次严格 UTF-8 解码并解析 JSON，不逐片解释字符或触发业务事件。原消息只走一种投递方式，普通帧与分片共用同一个编号空间。早期和正式监听均订阅分片，两套监听按流身份去重，卸载时清理。Wails 分片数和物理传输字节单独计量。原始模型增量只记一次，多片重组后只允许一次业务归约。不得给嵌入浏览器子窗口发送正文。
4. **限流与顺序。** 仅相邻同 SID、同回合、同模型请求、同增量类型和同 ItemID 可合并。切换工具、思考、用户交互、Usage、错误和终态前排空前序增量。保留不可合并事件。每个 SID 最多暂存 64 条乱序逻辑事件，乱序净载荷最多 1 MiB。单个正常在组装的事件另限 16 MiB，一次仅保留一个连续事件的组装空间。先验长度、片数、索引与重复片一致性，再申请实际需要的空间。超限、损坏或 250 ms 未补齐转为待核对，释放孤立片段。只把连续前缀交付正文解析器。
5. **Desktop API。** 保留 SSE 的完整逻辑事件，不施加 Wails 内联限制。单订阅者队列满时标记该客户端失步并有序断开，由 EventSource 重连。发送端不能堵住其他客户端。关停、连接移除和取消共用一次关闭路径。前端收到重连或无效数据时核对所有受影响的在途 SID，不能静默忽略。不得把鉴权信息放进诊断结果。
6. **终态摘要。** 桌面发送端对每轮的正文及思考按顺序分别增量统计 UTF-8 字节数和 CRC32/IEEE，并记录逻辑事件末号和终态。前端在去重和重组后、解析或裁剪前计算同口径结果。校验值只用于发现传输错漏。`MODEL_FINISHED` 仅结束一次请求，`SESSION_TURN_DONE` 才表示成功提交。工具结果、交互、Usage 和通知各消费一次，不计入正文摘要。摘要本身保持小型。每个 SID 只保留最近一次完成身份和计数，切换至下一轮时锁定上一轮等待核对的身份，删除会话及宿主关闭时释放。

### 3.3 回补与终态处理

| 触发条件 | 处理 |
|---|---|
| 连续、计数一致且所有待应用增量已排空 | 立即收尾。结束动画追赶，直接展示剩余内容。正常路径不额外取一份全文 |
| 乱序、重复或单片迟到 | 同身份同内容只消费一次。等待期间若恢复连续则按序提交。不同内容占用同一位置视为损坏 |
| 交付不连续、解析异常、终态长度或摘要不符 | 保留已验证正文，标为“正在同步”。后续普通控制事件仍能驱动 Stop、错误及恢复，不得等待缺失正文后才处理终态 |
| 终态事件本身丢失 | 以空闲事件、新一轮 Start、重新订阅、页面恢复可见和发送后未闭合的静默检查触发核实。前台存在未闭合回合且 2 秒没有新事件时只读轻量状态。同一窗口合并查询，仍在运行时至多每 2 秒查询一次，出现新事件重新计时，终态立即停止。后台暂停定时，恢复可见时立即核对 |
| 失败、拒绝、取消、暂停或待核对的执行 | 沿用既有错误卡与 pending 身份，保留草稿、附件、Retry、Continue 和审批状态。无对应成功提交记录时不得拼接旧回答、伪造完成或触发模型 |
| 用户切换 SID、Retry/Continue 启动新代次、删除、窗口关闭 | 取消旧订阅、计时器、rAF 和可取消的读请求。迟到结果按完整身份丢弃。同 SID 下一轮不得覆盖前一轮仍待核对的气泡 |

**具体读取路径**

- 缺失最后事件时复用 `Session.ListCatalog` 的运行状态和轮数作为核实线索，在现有 `SessionCatalogDTO` 中增加可选的 `lastDelivery`，只含最近结束的身份、终态、末号和校验计数。只向已获准的 SID 返回同范围的元数据。兼容读取旧响应，缺失摘要时按已知目标轮号核对历史。不得以 `turnCount` 或 Idle 单独证明某轮已提交。
- 已知目标轮号 `t` 时使用 [Session.LoadPageBefore](../desktop/service/session.go#L478)，传入 `sid`、`beforeTurnSeq=t+1`、`pageSize=1`。当 `t` 为 uint32 最大值时用 `beforeTurnSeq=0` 取最新。**必须检查返回的 `turnSeq == t`**，不能取前一轮补位。用真实 Wails RPC 验证一个 4.25 MiB 回合的只读回补，不能仅在 Go 单测中确认读到了历史。此方法返回既有 WindowPage，适用于已提交历史。未提交的 `ActiveTurn` 不保证有完整正文。
- 服务层 [Session.Open](../desktop/service/session.go#L442) 会更新打开时间并可能派生标题，禁止将它用作循环补读。只有正常重新打开、缺失 Start 身份或原有会话恢复流程才使用一次打开结果。没有可靠身份时不猜测目标。
- 同一目标最多一个在途读。已收到提交信号后若暂时读不到，按 100、300、900 ms 追加三次有界重试。失败时明确显示“显示未同步”和**只重新读取**入口，保持原内容。连续三次状态查询失败时停止自动探测，保留可恢复标记，连接恢复或页面重新可见时重新核对。对已经确认仍在运行的任务，不以沉默时长推断结束。自动补读不得调用 `Send / Steer / Retry / Continue / Compact`。
- `WindowTurn` 没有 TurnID 和 Epoch，故请求发出及返回时均须核验本地绑定、会话打开代次、目标轮号和当前投递身份。先在独立草稿中生成该轮的助手投影，再原子替换目标助手段。保持已存在的用户输入、工具顺序、思考块、未发送消息、选区、审批卡、已加载旧页和后续回合。历史映射的正常裁剪和展示转换不能直接与原始 SSE 字节比较。
- **校验到最终显示。** 成功接收只证明传输完成。将末号传至目标消息的展示版本，在 React 提交后核对该版本、尾块身份和显示游标。页面可见且连续两个绘制帧仍未追平时，先用已解析的稳定块重建局部视图。若仍异常，再进入同一次有界历史核对。不要每帧扫描整个 DOM，也不能把终态的 `liveTurnTelemetryMap.delete` 放在最后一次校验之前。
- 回补只更新展示。不得再次累计 Usage、重复提示音、重发工具或新增历史。区分业务已停止和 UI 仍在核对，界面没有追平时禁止用“完成”掩盖缺尾。

<a id="parser"></a>

## 4. 第二批 · P1 将累计全文扫描改成增量解析

### 4.1 代码位置

| 位置 | 修改界限 |
|---|---|
| [activityExtractor.ts](../desktop/ui/bridge/activityExtractor.ts#L29) 的 `parseInlineThinkSegments`、`splitInlineThinkTags` | 抽出共享语法规则和一次扫描后的投影逻辑。保留完整输入接口供历史、导出和对照测试使用 |
| [streamReducer.ts](../desktop/ui/bridge/streamReducer.ts#L31) 的 `LiveTurnTelemetry`、`beginNextSubStep`、`syncInlineTextRunBlocks` 及 [正文分支](../desktop/ui/bridge/streamReducer.ts#L797) | 将 `rawTextBuf` 的全文追加与双重扫描替换为当前文本段的解析状态。原生思考直接追加对应活动块，避免 `reasonBuf` 与步骤文本长期双写 |
| [useLiveBootstrap.ts](../desktop/ui/src/hooks/useLiveBootstrap.ts#L374) | 在进入 React 更新前按 SID 和段落边界合批。每帧一次发布，防止批内逐事件重建全部消息 |
| [windowHydrator.ts](../desktop/ui/bridge/windowHydrator.ts#L73) 和 [types.ts](../desktop/ui/bridge/types.ts) | 复用同一展示语义。保留原消息、工具卡、附件、计量、复制和错误卡字段的外部契约 |

### 4.2 状态、推进与回退

1. **先消除第二次扫描。** 让 `splitInlineThinkTags` 的提取逻辑接受已生成的 segments，一次结果同时提供可见文本、思考段和开闭状态。保留原始全量算法的固定输入输出作为独立测试依据，不能让两个对照路径共同依赖待测错误逻辑。
2. **按执行身份隔离。** 每个 `sid / turnId / epoch / step / 文本段` 保存已消费偏移、当前模式、活动块 ID、候选标签前缀、行首缩进、围栏字符与长度、行内反引号长度、待决换行和所属 ItemID。保留输出片段与稳定块引用。未闭合思考和超长代码块不得把整段历史留作下次重新扫描的输入。
3. **只推进新增字符。** 快速路径批量追加没有特殊字符的连续文本。匹配 `<think>`、`<thinking>`、`<thought>` 和对应结束标签，维持大小写、空白及不完整标签处理。跟踪反引号、波浪线围栏、缩进、行内代码、CRLF 和跨增量 Unicode。待决状态只存短前缀、计数和引用。遇到可能回溯的代码围栏头只暂存尚未判定的当前行，解析位置继续向前。
4. **固定边界。** 原生 Reason Delta / Done 与内联思考分别处理，不能相互吞并。同 ItemID 的补全帧不能重复生成正文。工具开始、结果、模型结束、多步接续、Steer、错误和取消均为顺序边界。先处理前序正文，再切换活动块。跨步不能拼接半个标签。正常结束时一次结清尾部，失败按已确认内容及原有中断语义结算。
5. **保持已有消息语义。** 热路径只替换变化的尾块及其父节点。不能每个 delta 调用 `cloneMessageBlocks`、`flattenTextFromBlocks` 或全量 `splitInlineThinkTags` 重建整条回复。整串文本在复制、导出、最终归档或一次性恢复时按版本合成。已封闭块保持引用和 key 稳定。React StrictMode 重复执行 updater 时不二次消费外部游标，不重复累计用量。
6. **可验证复杂度。** 测试构建统计输入字符、实际扫描字符、重新扫描的已封闭前缀、全量解析次数和峰值待决长度。先解析后在同一阶段再次扫描已消费前缀视为失败。长串无标签、整行代码和未闭合标签都要覆盖。

<a id="render"></a>

## 5. 第三批 · P2 渲染调度与滚动布局

| 位置 | 处理方式 |
|---|---|
| [SmoothStreamingText.tsx](../desktop/ui/component/chat/SmoothStreamingText.tsx#L142) | 区分已接收、已解析和已显示游标。保留短输出的渐进展开、减少动态效果偏好和安全字符边界。结束时直接追平，禁止按剩余字符逐字补播 |
| [ChatMarkdown.tsx](../desktop/ui/component/chat/ChatMarkdown.tsx#L474) | 保留 Markdown 语义和安全策略。把全量 `renderMarkdownBlocks(visibleText)` 收敛为稳定块加活动尾部，按块增量解析和渲染 |
| [ChatMessageStage.tsx](../desktop/ui/component/chat/ChatMessageStage.tsx#L648) | 用消息身份、块身份和内容版本复用成品块。单个气泡不连带重绘整段历史。保持代码复制、链接、工具卡、展开状态和思考计时 |
| [ChatStream.tsx](../desktop/ui/component/ChatStream.tsx#L664) | 整合 `scrollToBottom`、`applyScrollLayout`、`onRevealLayoutStable`、ResizeObserver 与活动锚点计算。统一按滚动容器读写 |
| [useLiveBootstrap.ts](../desktop/ui/src/hooks/useLiveBootstrap.ts#L374)、[useSessionCrud.ts](../desktop/ui/src/hooks/useSessionCrud.ts#L436) | 订阅切换、后台标签、回补和历史分页使用同一执行身份与取消检查。窗口恢复前台时直接追到当前已解析位置 |

### 5.1 渲染规则

- **按帧发布。** 传输接收独立于绘制。相邻同类片段在解析前合并，普通正文每个可见帧至多发布一次。非文本边界保持顺序。一次前台 JS 消费初始预算 6 ms，余量不足时让出主线程，下一帧继续。后台积压只保留待处理片段与游标，不能每条事件安排一个 rAF。不可见时仍接收终态和取消信号。
- **限制追赶延迟。** 原有 4,000 字符后约 40 ms 的展示节流只用于正常渐进效果。最旧未显示内容落后超过 120 ms 或积压超过 8 KiB 时，下一次展示直接追至最新安全边界。恢复到低于 40 ms 且不足 2 KiB 后才恢复渐进速度。禁止降低接收速度来制造均匀动画。
- **稳定块。** 按源文本范围记录段落、标题、列表、引用、表格与围栏代码的边界。保留会影响上一行解释的候选尾部，例如表头和分隔行。封闭块只在内容、语言、主题或链接解析依赖变化时重算。表格按行、代码按行组、超长普通段落按稳定片段追加。块键不能依赖当前可见长度或整段数组下标。
- **超长未闭合块。** 活动尾部默认以 16 KiB 为分段目标。在安全字符边界切分显示单元，语法状态独立保留。单个超长行、代码围栏和未闭合链接不能迫使每帧重新渲染全文。对无法提前确定的行内样式先以转义文本展示，闭合时只重算受影响的语法单元。禁止插入额外换行、破坏表格、把代码里的标签当思考或放宽 URL 校验。
- **布局。** 每个容器每帧至多一轮“读取几何量、计算、写入位置”。`useLayoutEffect` 和 ResizeObserver 只提交布局请求，复用同帧读到的高度。不得在写入 `scrollTop` 后同帧再读取 `scrollHeight`。段落展开、图片加载和回补共用同一调度器，避免 ResizeObserver 回环。
- **滚动意图。** 沿用现有贴底判定。贴底时跟随到末尾，主动上滚时锚定首个可见消息与偏移，不强拉到底。翻页、切换会话、展开思考、调整窗口大小及终态补读都要保持锚点。重新点击回到底部后恢复跟随。

<a id="negative"></a>

## 6. 必须先建立的反例

实施时先在未修复版本留证，再逐批修正。新增 Go 用例归入 [service_test.go](../desktop/service/service_test.go)、[devapi_test.go](../desktop/devapi/devapi_test.go) 与 [desktop_test.go](../desktop/desktop_test.go) 对应包。前端纯逻辑归入 [bridge.test.mjs](../desktop/ui/bridge/bridge.test.mjs)，真实布局使用第 0 批的隔离夹具。

| ID | 注入条件 | 必须观察到的行为 |
|---|---|---|
| T01 | 完整事件序列化后分别为 6,143、6,144、6,145、8,191、8,192、8,193 B，再测 16 KiB、64 KiB。含中文、emoji、反斜杠、引号、换行和 HTML 转义 | 每个实际 Wails 事件 ≤6 KiB。按字节复原内容一致，无乱码、重复、额外换行或控制帧误拆 |
| T02 | 三个 delta 合成一帧，源 seq 跳号。交错 ItemID、文本和思考，同一 SID 多个请求，外加 seq=0 拒绝事件 | 正常合并不触发缺口。稳定顺序、首段计时、单增量定时冲刷和取消均保持 |
| T03 | 首片、中片、尾片分别丢失，乱序、重复、损坏、伪造超大长度。Done 先于正文到达 | 不把不连续内容当作完成。重复只消费一次，损坏不分配无界空间，提交后只修复目标轮 |
| T04 | 原生挂起接收超过 30 秒及一次清扫周期，模拟取回 404。DevAPI 的一个订阅者故意塞满 64 项且另一个正常 | 新正文帧不依赖过期引用，慢客户端可恢复。另一个客户端仍可完整接收，无生产者死锁 |
| T05 | 整个 Done 缺失、启动时早期监听与正式监听重叠、EventSource 断开重连、窗口隐藏再恢复 | 界面自动识别已提交轮并追平。未提交内容不标成功，不能重复触发提示音或用量 |
| T06 | 回补期间同 SID 新 Turn、旧 Epoch 迟到、切换 SID、同轮号不同 SID、回补读到 t−1、删除会话、重复点击恢复 | 保留新输入、草稿、附件、后继引导、滚动与错误卡。旧数据不覆盖新状态，失效任务不继续操作 |
| T07 | 收尾时已有工具、问答、审批、Pause、Retry、Continue、Stop 或压缩事件 | 事件边界正确。恢复只读，模型、工具、重试及审批调用次数均不增加。旧消息身份和 Usage 不变 |
| T08 | 原始事件和校验值完整，故意漏掉前端最后一次状态发布，或者在 Done 前取消最后一个 rAF | 即使网络无丢包也能识别展示游标落后。当前窗口自动显示末段，不重复发请求或新增气泡 |
| P01 | 对三种思考标签及关闭标签逐字符切分、大小写混合、连续多段、空段、最终未闭合、跨 CRLF 和 emoji | 流式最终结果与原全量参考逐块一致。无思考泄漏、重复、丢字和跨步污染 |
| P02 | 反引号个数不同的行内代码、波浪线及反引号围栏、缩进、代码内字面标签、表格头和链接跨帧 | 保留字面内容，闭合后展示一致，代码、链接、图片及复制操作正常 |
| P03 | 原生思考与内联标签交错，工具返回后继续正文，React StrictMode 双调用，历史恢复后重放同一事件 | 顺序、计时和工具配对正确，无重复解析、重复消息和重复计量 |
| P04 | 相同长正文使用单字符、8 字节、256 字节、4 KiB 及固定种子随机切分。连续无标签、单个超长行、长未闭合思考 | 已封闭前缀重扫计数为零。输入 128 KiB、256 KiB、512 KiB 逐级翻倍时，解析扫描量增长每级 ≤2.2 倍 |
| R01 | 3,999、4,000、4,001 字符，超长未闭合段落、代码块、列表和表格，持续流式输出 | 没有整条消息逐帧重绘。播放到结束自动追平。代码复制和最终完整内容一致 |
| R02 | 贴底、主动上滚、历史翻页、展开思考、动态图片高度、缩放、切换前后台、减少动效 | 不抢滚动、不抖动，用户手动上滚时同一锚点稳定后偏差 ≤4 CSS px，回到底部后恢复跟随 |
| R03 | 32 个 SID 并发，前台一个持续显示，其余轮流切换。结束后反复打开关闭 20 次 | 无跨 SID 内容，无重复订阅。清空待重组片段、定时器、观察器和失效回补任务。后台不积累无界渲染任务 |

<a id="acceptance"></a>

## 7. 第四批 · 最终验收与交付

### 7.1 零容忍的正确性条件

- 正常压测两种传输都要在**当前窗口**达到全部样本编号按序、完整、无重复，4.25 MiB 两个原生样本各 **272/272**。不得依赖手工刷新、重新打开、自动重载整页或后台重新发送。正常运行补读次数为 0，流式事件载荷 404 为 0。
- 正常与故障测试分别记账。故障注入后，在提交可读取且连接恢复、页面可见的最后一个条件满足后 3 秒内自动恢复已知缺口。故意只丢最终信号的静默场景允许含检测期共 5 秒。读失败持续至重试用尽时保留可见降级状态和只读重试入口，不能宣称完整。
- 检查三层证据。提交前核对原始增量和投递序列。提交后比对实时展示、同一轮历史页面、重新打开及临时磁盘投影。逻辑文本和思考分别校验，Markdown 语法字符按展示语义核对，原始字节按解码层检查。即使后续实现按视口渲染，也须逐段遍历验证可访问性、末段可见和完整复制。
- 原生 API 与 ACP 分开验证。真实窗口沿用合成 Chat SSE 对照，另用本机替身覆盖 Responses、Gemini、ChatGPT Plan、Grok 及 ACP 的思考、工具进度、终止与取消。旧式仅 Done 的上游继续由既有接口适配，不能再在前端重复追加正文。
- 严禁恢复动作引起模型调用、工具重跑、Usage 重计、权限变化、历史改写或新 Turn。任何未授权读、重复执行、正文缺尾或错误完成均阻断验收。

### 7.2 性能目标

以下为实施前确定的发布门槛。实测结果见[验收报告](p44_desktop_stream_acceptance.md)。采用原始编号更新间隔，单位 ms。正文和展开思考分开统计。每个正式样本保留三次原始结果，P95 与末段落后取三次中位数，最长间隔和超过 100 ms 次数逐次检查。CPU 开关分组，不跨传输计算提升。

| 前台场景 | 更新间隔 P95 ≤ | 任一次最长间隔 ≤ | 每次 >100 ms 次数 ≤ | 末段落后 ≤ |
|---|---:|---:|---:|---:|
| Wails 短正文、mixed、两组 Markdown、67.5 KiB | 60 | 100 | 0 | 200 |
| Wails 400 KiB | 65 | 100 | 0 | 250 |
| Wails 1 MiB，分别覆盖开关 CPU 采样 | 80 | 150 | 2 | 500 |
| Wails 4.25 MiB | 100 | 250 | 5 | 1,000 |
| Desktop API 短正文、mixed、Markdown、67.5 KiB、400 KiB | 85 | 150 | 2 | 250 |
| Desktop API 4.25 MiB | 100 | 250 | 5 | 1,000 |

**防止数据失真。** 对持续超过 1 秒的正文负载，首个上游完整编号发出至界面首次显示 ≤350 ms。正常 1 MiB 和 4.25 MiB 不允许整段攒到结束再显示。任意连续 500 ms 上游持续发送时应有可见进展。每轮同时报告首段、最大跳幅、真实显示刷新次数、主线程长任务与末段落后。没有足够观测点、窗口失焦、测量超时或末段未出现须明确标注。不能通过少采样或只统计完成前的短区间通过验收。

### 7.3 回归入口

在仓库根执行。压测入口在第 0 批实现，普通测试保持离线。所有新代码位于 Desktop，命令可复用仓库已有验证工具。

```powershell
$env:WITTYCODE_OFFLINE = '1'
go test ./desktop/... -count=1
go test ./desktop/service -run 'Delta|Coalesc|Handoff|Steer|Retry|Continue|Cancel|Stream' -count=10
go test ./desktop/devapi -run 'SSE|Stream|Origin|Token' -count=10
go test ./tests -run '^TestP41RemediationA1ThroughE3$/^D1_' -count=100 -timeout=5m
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/verify_gates.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -SkipGates
```

- Linux 运行 `CGO_ENABLED=1 WITTYCODE_OFFLINE=1 go test -race -count=1 ./desktop/...`。Windows 核实生产构建和有测量端口的隔离构建分离。检查三类监听入口，包括 Wails 早期监听、正式监听和 DevAPI SSE。
- 先跑正确性与恢复，再跑常规和压力性能。每批只做受影响的定向检查。所有实现和验证完成后进行一次正式审查，对阻断修复仅做定向复验。无法取得真实 Wails 证据时，不能仅凭浏览器或 Go 测试宣称通过。
- 以实施前工作区快照核对本次差异，不能把尚未提交的 P4.4 代码误判为本批变更。生产和测试改动均在 `desktop/`。`core/`、Lattice、依赖、审计脚本、冻结目录、已有测试断言与本次基线保持原样。

### 7.4 前后对照文件

实施时按运行编号输出到独立的 `output/playwright/<run-id>/`，不得写回本次 CSV。正式验收附件记录运行参数、失败样本和复测结果，不含密钥、真实会话内容、机器私有路径或临时调试凭据。

| 文件 | 约定 |
|---|---|
| `sse-after.csv` | 保留基线 22 列的字段顺序与含义，追加基线样本 ID、场次、构建、可比性、窗口可见性、首段延迟、同步状态及回补次数。复测使用新 ID，旧版 old 组不强行分配新结果 |
| `sse-comparison.csv` | 用基线样本 ID、阶段、传输、负载、字节数、段数及 CPU 开关关联。输出前值、后三次各值、中位数、绝对差、相对变化、验收阈值和结论 |
| `sse-events.jsonl` | 每一轮的脱敏编号时间线、投递缺口、长任务、可见进度、控制事件、回补和错误计数。记录窗口及采样工具开销 |
| `sse-acceptance.md` | 分列原生与浏览器对照、逐项门槛、故障注入、规范检查、正式审查和剩余限制。附上所有证据路径及基线校验值 |

耗时改善率按 `(修复前 − 修复后中位数) / 修复前` 计算。缺测、原值为 0、采样被截断或条件不匹配时留空，并写明原因。按当前映射，原生 11 个样本和当前 Desktop API 6 个样本每个复测三次，共 **51 次正式执行、57 条分阶段结果**，另计预热、补充基线与故障注入。不得将 mixed 的两行算成两次请求。
