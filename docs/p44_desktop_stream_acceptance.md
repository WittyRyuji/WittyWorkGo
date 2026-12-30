# P4.4 Desktop 流式显示修复与验收报告

2026-12-30　·　`dev` 工作区　·　Windows 真实 WebView2 与 Chrome Desktop API

[修复计划](p44_desktop_stream_fix_plan.md) · [原始 22 列基线](p44_desktop_stream_baseline.csv) · [修复前同机补测](p44_desktop_stream_before.csv) · [修后每次测量](p44_desktop_stream_after.csv) · [逐项对照、阈值与判定](p44_desktop_stream_comparison.csv)

## 结论

**验收通过。** 17 组配置的 57 条分阶段测量均达到计划门槛。最终矩阵的 51 次正式执行都得到完整、顺序正确的编号。原生 4.25 MiB 的两个样本原先只能显示 244/272 和 250/272，修复后 6 次都是 272/272。两条通道合计 0 次载荷 404、0 次自动回补、0 次重复请求。独立生产构建未包含测试端口标记。

**审查后又做了 15 次针对性复测，全部通过。** 下方主表保留 51 次完整矩阵的实测结果。修正接收器的合计内存限额后，独立复测 5 个分片配置。两组原生 4.25 MiB 的末段中位数是 11 和 9 ms。详见[审查与定向复验](#正式审查与定向复验)。

- **原生大回复**　4.25 MiB 的更新间隔 P95 从 508.0 / 700.9 ms 变为 39.9 / 39.9 ms。修前没有完整尾段，不能计算端到端改善百分比。修后末段延迟中位数分别为 14 和 10 ms。
- **原生 1 MiB**　三组末段延迟从 3,658 / 2,635 / 2,537 ms 变为 10 / 8 / 8 ms。9 次测量中最长更新间隔为 52.2 ms。CPU 采样开启一组，关闭两组。
- **浏览器 Desktop API**　4.25 MiB 更新间隔 P95 从 3,089.1 ms 降到 40 ms，末段延迟从 8,654 ms 降到 8 ms，降幅 99.91%。
- **并非所有指标都有改善。** 原生 mixed 正文 P95 从 20.4 ms 增至 49.9 ms。仍低于 60 ms 门槛，尾段从 73 ms 变为 23 ms。Desktop API 的 mixed 正文 P95 从 40.1 ms 增至 50.0 ms，低于 85 ms 门槛。逐项差异以对照 CSV 为准。


## 范围与依赖

- 以 `a153e29` 所在开发工作区的**实际文件**为起点。原有 P4.4 改动尚未提交。实施前保存 351 个路径的工作区指纹并在隔离工作树复现。修后仅交回本轮改变的 `desktop/` 文件、这份报告与三份 CSV。
- Lattice 继续管理 Context 和 Harness Loop 的热数据。未改动 `core/`、Lattice 额度、GC、SQLite、WebView2 参数、Wails 版本、Fusion、持久化格式、依赖、冻结目录、CI 或仓库脚本。没有恢复 Go 全文缓冲，也没有新增长期保存的回复副本。
- Windows 执行真实 Wails 窗口测试。浏览器对照使用独立 Chrome 进程连接本机 Desktop API。所有上游、会话和配置都在临时目录，未使用个人会话或真实供应商密钥。计量端口仅用于隔离测试构建，生产构建不带端口。
- 计划内的内容对照和诊断在当前窗口测量**结束后**单独执行。测试工具主动查看历史和重开窗口的次数独立于自动回补次数。正常展示路径不依赖这些操作。

## 修复怎样工作

| 问题 | 修改和边界 | 可核对的代码 |
|---|---|---|
| 大帧转为临时引用、正文缺段 | 先在同一 SID 的合帧器内按 ItemID 和事件类型分界，出锁后顺序派发。Desktop 增加执行身份、合帧后的连续编号与正文/思考各自的 UTF-8 长度和 CRC32。只保留活动计数和上一终态。seq=0 拒绝不占号 | [service/session.go](../desktop/service/session.go) · [stream_delivery.go](../desktop/service/stream_delivery.go) |
| 原生与 HTTP 交付差异 | 主窗口按实际 JSON 外壳的 6 KiB 限制选择整帧或分片。单片原始数据最多 3,840 B，重组后一次解码。SSE 保留完整事件，64 项溢出时断开慢客户端，其他连接继续 | [stream.go](../desktop/stream.go) · [launch_windows.go](../desktop/launch_windows.go) · [devapi.go](../desktop/devapi/devapi.go) |
| 交付不完整却显示成功 | 早期与正式原生监听、EventSource 共用接收器。检查执行代次、乱序、重复、片长与校验，缺口等待 250 ms。正常终态核对已应用字节、消息版本与显示游标。先重建局部视图，必要时只读取匹配的历史轮，最多初次加 100、300、900 ms 三次重试。失败保留未同步提示和只读重试 | [events.ts](../desktop/ui/bridge/events.ts) · [streamDelivery.ts](../desktop/ui/bridge/streamDelivery.ts) · [streamRecovery.ts](../desktop/ui/bridge/streamRecovery.ts) |
| 累计文本反复扫描 | 增量状态机跨帧保留候选标签、代码围栏、行内反引号和思考状态。原生思考直接追加活动步骤，空思考闭合会撤回临时活动块。历史仍可调用完整解析器，作为独立语义对照 | [inlineStream.ts](../desktop/ui/bridge/inlineStream.ts) · [activityExtractor.ts](../desktop/ui/bridge/activityExtractor.ts) · [streamReducer.ts](../desktop/ui/bridge/streamReducer.ts) |
| 长回复追赶、Markdown 与滚动 | 普通增量按帧批量发布，控制边界先排空。6 ms 是批量取数的让出预算，不能抢占已经开始的单次 React 提交。积压或终态直接追平。封闭段落、列表、表格及代码复用展示单元。贴底和主动阅读共用布局调度，翻页保护打开代次 | [useLiveBootstrap.ts](../desktop/ui/src/hooks/useLiveBootstrap.ts) · [SmoothStreamingText.tsx](../desktop/ui/component/chat/SmoothStreamingText.tsx) · [markdownTail.ts](../desktop/ui/bridge/markdownTail.ts) · [ChatMarkdown.tsx](../desktop/ui/component/chat/ChatMarkdown.tsx) · [ChatStream.tsx](../desktop/ui/component/ChatStream.tsx) |

## 压测方法

1. [本地回放入口](../desktop/ui/bridge/stream-pressure.mjs) 只连接本机的合成 Chat Completions SSE。逐段记录原始发出时间和完整编号。测试使用相同文本、段数、字节数、采样开关和窗口尺寸。原 CSV 没有逐帧时间戳，因此按其总时长和 P95 重建实际发送节奏。未将重建的时刻当成历史实测值。
2. 入口对每个配置单独预热一次，然后在三个新会话中各跑一次。11 个原生配置和 6 个浏览器配置分开运行，共 17 次预热和 51 次正式执行。两种 mixed 各分为思考和正文，所以有 57 条正式结果。原 CSV 的 `old` 是更早版本参照，仅保留原表。使用 `native` 和 `new` 与本次结果配对。
3. 观察器只标记 DOM 已变，绘制帧只读最新气泡的尾部。用完整编号改变时刻的差计算间隔。P95 使用排序下标 `floor((n−1)×0.95)`。首段与末段均按同机时钟，mixed 正文从第 151 段起算，思考从展开后采样。前端计数用 UTF-16 码元，传输校验用 UTF-8 字节，二者分开。
4. 每个样本的 P95 和末段延迟取三次中位数。最长间隔、超过 100 ms 次数、正文首段逐次检查，表中报告最差值。三次分别比对上游总时长 ±10% 和 P95 ±max(2 ms, 15%)。所有耗时单位为 ms。表中的 `—` 表示原始记录缺测。缺尾、缺值或分母为零时不计算耗时改善率。
5. 探针按标记顺序逐一校验全量 DOM。对纯文本负载另对照整段展示文本，对 Markdown 核对展示语义。按原始片段顺序合并临时 `current_context.jsonl` 中的正文与思考，和上游样本做 SHA-256 对照。分别读取 `current_sse_ui.jsonl`、目标轮历史和重开界面，覆盖实时、投影、持久化和再次打开。



## 最终矩阵

桌面宿主为 Windows 10.0.26300。Wails 使用 WebView2 159.0.4402.78，窗口 1440 × 900 CSS px，DPR 1.25。浏览器使用无头 Chrome 159.0.8154.113，1440 × 900，DPR 1。正式样本的上游时长、P95、可见性均满足可比条件。

下表的完整段数按整次请求计。mixed 前 150 段为展开思考，后 150 段为正文，共计 300 段，两行共享同一请求。首段最大值对正文验收，展开思考首段受人工等效点击时机影响。1 MiB 和 4.25 MiB 的尾部延迟按真实上游末段发出时刻计。

### 原生 WebView2 / Wails

短正文、mixed、Markdown 和 67.5 KiB 的门槛依次为 60 / 100 / 0 / 200，400 KiB 为 65 / 100 / 0 / 250，1 MiB 为 80 / 150 / 2 / 500，4.25 MiB 为 100 / 250 / 5 / 1,000。四个数依次对应 P95、最长更新间隔、超过 100 ms 的次数和末段落后。

| 样本 | 阶段 | P95 前 → 后 | 末段前 → 后 | 最长 | >100 次数 | 首段最大 | 前 → 后 / 预期段数 | 判定 |
|---|---|---:|---:|---:|---:|---:|---:|---|
| native01 | 正文 | 40.2 → 39.9 | 89 → 45 | 40.3 | 0 | 64 | 160 → 160 / 160 | 通过 |
| native02 | 展开思考 | 40.3 → 40 | — → 22 | 40.4 | 0 | 展开后 | 300 → 300 / 300 | 通过 |
| native02 | 正文 | 20.4 → 49.9 | 73 → 23 | 51.6 | 0 | 57 | 300 → 300 / 300 | 通过 |
| native03 | 正文 | 50.2 → 40.3 | 81 → 28 | 50.4 | 0 | 64 | 450 → 450 / 450 | 通过 |
| native04 | 正文 | 50.1 → 50.9 | 99 → 28 | 60.9 | 0 | 44 | 540 → 540 / 540 | 通过 |
| native05 | 正文 | 508 → 39.9 | — → 14 | 69.4 | 0 | 41 | 244 → 272 / 272 | 通过 |
| native06 | 正文 | 52.4 → 40 | 114 → 5 | 50.6 | 0 | 43 | 400 → 400 / 400 | 通过 |
| native07 | 正文 | 50.1 → 49.6 | 85 → 31 | 50.9 | 0 | 61 | 880 → 880 / 880 | 通过 |
| native08 | 正文 | 159.7 → 39.9 | 3658 → 10 | 40.5 | 0 | 45 | 256 → 256 / 256 | 通过 |
| native09 | 正文 | 129.2 → 39.9 | 2635 → 8 | 52.2 | 0 | 46 | 256 → 256 / 256 | 通过 |
| native10 | 正文 | 133.2 → 39.9 | 2537 → 8 | 40.4 | 0 | 41 | 256 → 256 / 256 | 通过 |
| native11 | 正文 | 700.9 → 39.9 | — → 10 | 72.3 | 0 | 45 | 250 → 272 / 272 | 通过 |

### Chrome / Desktop API

4.25 MiB 采用相同的 100 / 250 / 5 / 1,000。其他样本采用 85 / 150 / 2 / 250。

| 样本 | 阶段 | P95 前 → 后 | 末段前 → 后 | 最长 | >100 次数 | 首段最大 | 前 → 后 / 预期段数 | 判定 |
|---|---|---:|---:|---:|---:|---:|---:|---|
| new01 | 正文 | 40.8 → 39.9 | 86 → 30 | 40.3 | 0 | 59 | 160 → 160 / 160 | 通过 |
| new02 | 展开思考 | 41.2 → 40.1 | — → 21 | 40.2 | 0 | 展开后 | 300 → 300 / 300 | 通过 |
| new02 | 正文 | 40.1 → 50 | 82 → 33 | 50.5 | 0 | 66 | 300 → 300 / 300 | 通过 |
| new03 | 正文 | 60.4 → 40.6 | 81 → 38 | 50.5 | 0 | 65 | 450 → 450 / 450 | 通过 |
| new04 | 正文 | 61 → 60 | 95 → 28 | 61.4 | 0 | 43 | 540 → 540 / 540 | 通过 |
| new05 | 正文 | 3089.1 → 40 | 8654 → 8 | 59.1 | 0 | 42 | 272 → 272 / 272 | 通过 |
| new06 | 正文 | 70.8 → 40 | 93 → 7 | 50.2 | 0 | 46 | 400 → 400 / 400 | 通过 |

### 完整性与采样开销

- 51 次正式运行合计 52,666,662 B 原始增量，10,218 个编号逻辑事件。接收记录从 Start 到 Done 连续。每个 SID 的投递号与源 seq 分开核对。
- 原生场次合计 **10,800 个分片**。最大实测分片事件外壳 5,462 B，限制 6,144 B。每次 4.25 MiB 的分片总字节数为 6,433,394 B，包含 Base64 与分片元数据。此值是前端收到的 JSON 外壳长度，不含 WebView2 自身协议开销。Desktop API 没有进行原生分片。
- 51/51 个实时结果、历史轮、临时磁盘原始内容摘要与展示段数全部通过。23 次额外重开全部通过，每种配置至少一次，三个 4.25 MiB 配置每次都重开核对。36 次纯文本/宽行对照在去掉末尾展示空白后全文相等。
- 正文首段最长 66 ms，门槛 350 ms。上游持续发送期间未出现 500 ms 无进展。正式样本首末可见编号之间共记录 0 个浏览器 Long Task，所有正式测量的单次最长更新间隔为 72.3 ms，超过 100 ms 的次数为 0。各场探针自身 P95 最高 0.2 ms。布局调度器同帧最多 1 次，最长单次 1.00 ms。此计数覆盖聊天滚动调度器，未包括浏览器内部布局和输入框的独立布局。
- 4.25 MiB 的 ASCII 宽行样本单场扫描 4,456,448 个正文字符，解析阶段合计 54.2–57.0 ms。渲染器输入字符数、刷新次数、最大编号合并幅度及长任务数据在逐次 CSV 中。

### 短正文入场停顿的复现与修正

第一轮构建的 51 次正式测量通过，但新进程预热仍有停顿。补齐空思考、历史核对、锚点和显示游标后，第二轮 `release-perf-native01-after-1` 出现了 **115.7 ms** 的更新间隔，超过 100 ms 限制。第 4 至第 6 个可见编号之间，实际绘制帧间隔约 110 ms。同期桌面事件仍持续抵达，未记录到主线程 Long Task。这一轮判为未通过，原始数据完整保留。

在相同输入和同一个第二轮构建上，每场重新启动 WebView2。只对正在接收的助手气泡覆盖 `filter:none`，不修改模型节奏、逐字显示或采样方法。

| 独立进程 | 实时气泡模糊 | 预热最长间隔 | 后续首次正式间隔最大值 |
|---|---|---:|---:|
| `release-perf` | 保留 | 125.5 | 115.7 |
| `motion-b1-unfiltered` | 临时关闭 | 44.3 | 46.1 |
| `motion2-test` | 保留 | 165.9 | 40.3 |
| `motion2-unfiltered` | 临时关闭 | 44.5 | 40.4 |
| `final-perf` | 生产代码去除实时滤镜 | 42.3 | 40.2 |

这些结果支持减少实时气泡滤镜的处理方式，未进一步归因到显卡驱动。在 [ChatMessageStage.tsx](../desktop/ui/component/chat/ChatMessageStage.tsx) 保留位移、淡入、逐字显示和普通历史气泡效果，避免在实时回答上执行全气泡模糊。**主表来自最后一次完整矩阵**，未使用临时 CSS 覆盖，也没有拼接不同版本中表现最佳的测量值。

## 反例与实际结果

第二轮构建的故障验收使用 `runs/confirm-*`。修改入场滤镜后，在完整矩阵构建上重跑了中间片丢失、显示游标、上滚、六轮布局和 32 会话，证据位于 `runs/visual-*`。终态丢失、延迟投递和长挂起使用相同的传输与恢复代码，保留第二轮独立故障数据。

### 交付、故障与回补

[Go 宿主边界测试](../desktop/desktop_test.go) · [服务事件测试](../desktop/service/service_test.go) · [SSE 慢订阅者测试](../desktop/devapi/devapi_test.go) · [前端反例](../desktop/ui/bridge/bridge.test.mjs)

| 编号 | 实际注入及验收 |
|---|---|
| T01 | 按 Wails `name/data` 外壳验证 6,143、6,144、6,145、8,191、8,192、8,193、16,384、65,536 B，检查转义、UTF-8、多字节、超大头拒绝和重组字节。正式样本另记录真实 WebView2 收到的分片总量与最大封装 |
| T02 | 三次合帧保留最后源序号。切换 ItemID、Reason、工具和请求均分隔。seq=0 不消耗投递号。Flush 重入、单增量超时冲刷、请求结束仍未提交和真取消均有独立断言 |
| T03 | 前端分别丢首片、中片、尾片，重复、乱序、损坏、伪超长和 Done 先到。真机丢掉 4.25 MiB 中间一片后，完整矩阵构建从提交信号至补齐 **216 ms**，第二轮为 209 ms，读一次历史，恢复 272/272。延迟 100 ms 送达的片段重排成功，未补读 |
| T04 | WebView2 接收端挂起 62.5 s，缓存已经投递到前端入口的事件。释放后 **232 ms** 显示 272/272，无 404、无补读。Go 测试将慢订阅者塞满 64 项，正常订阅者收到 72 项，溢出者断开且能重新订阅 |
| T05 | Wails 整个 Done 被丢弃，后继状态触发核实，从 Done 原定到达时刻至显示结算 **44 ms**。浏览器拦截 Done 并在真实 EventSource 对象上注入 error/open，**38 ms** 结算。两者各回补一次。另测无流量的 2 s 判断、隐藏恢复、格式错误和 20 次挂载解绑 |
| T06 | 同 SID 后继回合、不同 SID、重复点击、读取中改变打开代次、关闭订阅、返回前一轮和未完成历史。错误页最多读四次，重试延迟分别为 100、300、900 ms，耗尽后仍保留原气泡并可手动只读重查。检测到终态水位被替换时，只有目标轮的 completed 记录能用于旧轮核对 |
| T07 | 覆盖工具进度、思考、用量、取消、Steer 排队和附件、Retry、Continue 及审批。恢复只调用目录/历史接口，不重放输入或工具。真机每个单轮故障场次均仅一次上游请求，草稿、后续气泡和用量另有前端断言 |
| T08 | 单测让 React 漏应用最后一次正文，仍收到完整终态并自动读回。原生窗口将末块显示游标改为 0，局部重建后游标追平，历史补读为 0。该场景不把首次绘制时刻当成恢复耗时 |

故障场次与正常性能分开。挂起模拟发生在 JS 订阅入口，未暂停整个 Windows 进程，也未修改框架内部 TTL。浏览器重连通过事件注入实现，服务端慢消费者断开另由 Go 测试验证。丢 Done 时后继空闲事件快于静默定时器，44 ms 不代表完全静默时也能达到同样延迟。

### 增量、长文本和多会话

| 编号 | 结果和计量边界 |
|---|---|
| P01、P02 | 全量参考与增量解析逐个切点、逐个前缀对照。覆盖标签大小写、空段、未闭合、跨行、emoji、CRLF、行内代码和两类围栏。额外复现并修正了 `A<think>  </think>B` 重复前缀，最终正文为 `AB` |
| P03 | 原生思考与内联交错，检查活动块、工具配对、封闭块引用、StrictMode 双调用和带正文的 Done 不重加。旧式仅 Done 的上游由原有 P4.4 投影测试覆盖，分别走 StreamBackend 和 AgentBackend |
| P04 | 1、8、256、4,096 字符与固定种子随机分段，覆盖 ASCII 长行、未闭合思考、未闭合代码。每类 128/256/512 KiB，扫描器计数为 131,072 / 262,144 / 524,288，增长 2.00×，门槛 2.2×。计数只表示增量语法状态机推进，不等同于浏览器、CRC 或 Markdown 的总工作量 |
| R01 | 3,999、4,000、4,001 字符边界，超长单行、表格、列表、代码和代理对切点。6 轮实测每轮都有可用表格和保留字面的代码，无替换字符，无可点击的危险 URL。验证可复制文本用 DOM/文本内容对照，未改写用户系统剪贴板 |
| R02 | 原生输出期间上滚锚点漂移 0 CSS px，恢复跟随后与底部相差约 0.20 px。另在减少动效下，从 3 轮向前翻到 6 轮，展开思考、图片高度从 1 变为 135 px、容器宽度变为 90%，最大漂移 **0.24 CSS px**，门槛 4 px |
| R03 | 本机 32 个真实会话峰值并发 32，前台切换 9 次，逐一读取并验证每个 SID 的 120 段，共 3,840 段。另将同一会话关闭重开 20 次。单测 20 轮重组器销毁，32 SID 交错、遗留分片清理与订阅释放均通过 |

### 上游协议与验证范围

Desktop 服务测试以本机 HTTP 替身经过真实 Chat、Responses、Gemini 解码器，ChatGPT Plan 与 Grok 按其 Responses 路径分别测试。ACP 使用统一事件替身。每条路径各有正常收尾和取消，共 12 个子用例。工具进度在统一事件边界注入，未执行外部命令。仓库门禁另含各 Provider 的既有测试、ACP 辅助进程和原生/ACP 两种回合投影。只有合成 Chat SSE 参加 51 次 GUI 吞吐对照，不能推算各家供应商的网络速度、登录链路或 macOS/Linux GUI 性能。

## 离线回归与生产构建

完整仓库门禁在实时气泡滤镜调整后重跑。正式审查中修正了接收器的合计限额，随后重跑 TypeScript、65 个桥接用例、静态审计、生产打包与受影响的窗口场次。Go 服务定向重复测试和 Linux race 对应相同的 Go 源码。

| 入口 | 结果 | 独立耗时 |
|---|---|---:|
| Desktop 四个 Go 包各 1 次 | 通过 | 21.23 s |
| Desktop 服务定向 10 次 | 通过 | 133.12 s |
| Desktop API SSE/Origin/Token 定向 10 次 | 通过 | 1.31 s |
| D1 排队 Steer 与取消隔离 100 次 | 通过 | 34.43 s |
| `verify_gates.ps1` 完整 7/7 | 通过。gofmt、vet、AST 双语注释、分层、Wails 导入与服务面、冻结目录、语言键、TypeScript、前端 11 组 64 个测试（审查后增加至 65 个）、Go 全仓覆盖率测试和六平台编译 | 81.91 s |
| Windows 独立生产构建 | 通过。31,558,656 B，检查到测量构建带 `WW_TEST_PORT`，生产二进制不含该标记 | 12.75 s |
| Linux amd64 Go 1.27.3 离线竞态检测 | 通过。四个 Desktop 包未报告数据竞争 | 50.59 s |

定向命令和七道门禁有重叠，不将它们相加充当用例总数。六平台为 Windows、Darwin、Linux 分别构建 amd64 与 arm64 的无头目标。Windows 原生生产打包另验。实现阶段曾发现测试夹具用了无效示例 SID，已改为仓库标准 ID 生成器。定时器重试断言从依赖 Windows 实际时间片改为确定性执行队列，仍严格断言 4 次读取和三次延迟。两项都经独立定向与最终门禁验证。

## 命令和复跑

离线验证从仓库根目录运行。CLI 使用 Windows PowerShell，Linux race 使用只读挂载的工作区与本地 Go 模块缓存，容器内先复制至临时目录再执行。

```powershell
$env:WITTYCODE_OFFLINE = '1'
go test ./desktop/... -count=1
go test ./desktop/service -run 'Delta|Coalesc|Handoff|Steer|Retry|Continue|Cancel|Stream' -count=10
go test ./desktop/devapi -run 'SSE|Stream|Origin|Token' -count=10
go test ./tests -run '^TestP41RemediationA1ThroughE3$/^D1_' -count=100 -timeout=5m
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/verify_gates.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -SkipGates -Out "$env:TEMP/desktop-final.exe"
```

```bash
CGO_ENABLED=1 WITTYCODE_OFFLINE=1 go test -buildvcs=false -race -count=1 ./desktop/...
```

### 隔离压测构建

需要本地已有 UI 依赖、Playwright、Chrome 与 WebView2。脚本默认从 Node 可解析的 `playwright` 加载，也可用环境变量 `WITTY_PLAYWRIGHT_PATH` 指向已有 Playwright 包目录。测试用的 Go overlay 仅向应用选项传入隔离用户目录与回环测量端口。夹具每次独立分配实际目录和端口，退出时清理。命令在一个新目录内运行，未修改产品启动配置。

```powershell
$folder = Join-Path $env:TEMP ("ww-stream-" + [Guid]::NewGuid().ToString("N"))
$null = New-Item -ItemType Directory -Path $folder
$original = (Resolve-Path -LiteralPath desktop/launch_windows.go).Path
$probe = Join-Path $folder 'probe.go'
$manifest = Join-Path $folder 'overlay.json'
$key = 'application.New(application.Options{'
$opts = 'Windows: application.WindowsOptions{WebviewUserDataPath:os.Getenv("WW_TEST_PROFILE"),AdditionalBrowserArgs:[]string{"--remote-debugging-address=127.0.0.1","--remote-debugging-port="+os.Getenv("WW_TEST_PORT"),"--disable-background-networking"}},'
$source = [IO.File]::ReadAllText($original)
if (!$source.Contains($key)) { throw 'Windows application constructor changed' }
$utf8 = [Text.UTF8Encoding]::new($false)
[IO.File]::WriteAllText($probe,$source.Replace($key,$key+$opts),$utf8)
[IO.File]::WriteAllText($manifest,(@{Replace=@{$original=$probe}} | ConvertTo-Json -Depth 4),$utf8)
$saved = $env:GOFLAGS
try {
    $env:GOFLAGS = "-overlay=$manifest"
    powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -SkipGates -Out "$folder/ww.exe"
    if ($LASTEXITCODE) { throw 'Probe build failed' }
} finally { $env:GOFLAGS = $saved }
Push-Location desktop/ui
try {
    npx --offline vite build --outDir "$folder/web"
    if ($LASTEXITCODE) { throw 'Fixture web build failed' }
} finally { Pop-Location }
$h = 'desktop/ui/bridge/stream-pressure.mjs'
node $h --build $folder --phase after --transport wails --runs 3 --only 01,02,03,04,06,07,08,09,10,05,11 --out "$folder/native"
node $h --build $folder --phase after --transport dev-api --runs 3 --only 01,02,03,04,06,05 --out "$folder/browser"
```

故障场次加 `--runs 1 --no-warmup` 并独占输出目录。原生 `--only 05` 配合 `--fault part`、`delay` 或 `hold`，原生 `--only 06` 配合 `done`、`dom` 或 `scroll`。浏览器用 `--only 06 --fault disconnect`。原生多会话及六轮布局分别运行 `--fault tabs` 和 `--fault layout`。不能将这些场次混入性能三次中位数。

## 证据与限制

- 原始基线文件的 SHA-256 为 `314ab631f21d756afaadf12be6119f49b4c67ce7254d61428f3eaa0433ce5e1b`，本轮未改动。夹具将行尾规范为 LF 后校验，等价内容的摘要为 `769f286939e2f3278765371015667be5cb7dbcfbe02f27e3e2893f75b48cc2fb`。主表采用原始工作区的保留数据，未用补测覆盖任何原值。
- 测量构建的 SHA-256 分别为修前 `76a642593404739fbed0a9ecd75e311e44470a4fc44e392df9141203375d6265`、首轮 `6a19ef91777e5c2a03fa84a228ffc9df6e0813f0a8d759418f405ee230239ebe`、第二轮 `13331ee25b2cf03412a49494a612d0fede5062f7a9b1a9609bcf2794f82edfca` 和完整矩阵 `4d77a635523c9ccda5c1e9c41202c9a49080bfef910e4410ffb8186b3e0c17aa`。审查修正后的测量构建为 `85d328aef30953b5c4ff7afd0cf792f427355fb450a7b26fcc756230c54a57c8`。最终独立生产构建的 SHA-256 为 `07da5368fce10388aac7dc346fb830b373a6f967a74d0b56e6fdf130344fb664`。
- 配套本地证据包 `sse-evidence.zip` 存放于本次交付的 `output/playwright/p44-desktop-8865956/`，未纳入产品目录。根目录有 `sse-events.jsonl`、`sse-warmup.csv`、`sse-before.csv`、`sse-after.csv`、`sse-comparison.csv` 和本报告。各场原始时间线与环境在 `runs/<批次>/`。运行编号带批次前缀，`times` 是发送时刻，`metrics.received` 按投递号记事件类型及桌面发出/收到时间，`metrics.parsed` 记批末号、解析时间和字符数，`events` 记绘制帧的时间、类型、末编号和同机时钟。仅保留合成样本的数值与摘要，不含消息正文、认证参数或真实会话。
- 不可比与未完成场次同样保留。最初自然定时的 `baseline-n` 中，mixed 与三组 1 MiB 节奏超差，4.25 MiB 两次都只有 230/272。校准阶段 `compare-n` 的夹具变量错误以及 `pre-n` 思考展开超时均发生于有效采样完成前，修正后重跑。另有一次丢片脚本未装入的 `part-test`，只作普通试跑。首轮 `full-perf/full-api` 在后续空思考、回补及滚动修正前完成，不与最终场次合并。第二轮 `release-perf/release-api` 仅短正文有一次 115.7 ms 超限。各轮均保留。预热和故障窗口的停顿另计。


## 正式审查与定向复验

完成全部实现、离线门禁、压力矩阵与真实窗口反例后进行一次正式审查。按实施前工作区而非只按 HEAD 核对改动，检查了新旧订阅、信任边界、释放与串行顺序、迟到回补、消息版本、渲染游标及数据可复算性。

**发现并已修复一项接收器限额问题。** 乱序整帧和未完成的分片原来分别计量。首个超大乱序组可能绕过 1 MiB 限制，同一顺序位置也可能被多个分组占用。已交付帧的重复片还可能被当成新组启动超时。新增反例在修正前确实失败。修正后每 SID 仅顺序接收的一组可以占用单事件组装空间，其他组按声明总长与乱序整帧共享 64 项和 1 MiB 的上限。已消费编号的迟到片直接释放。

定向验收包括首个超限乱序组、重复主组、跨队列字节与数量合计、孤立重复片。传输和恢复相关 8 个定向用例、全部 65 个前端测试、TypeScript、仓库审计和最终生产构建通过。未修改 Go 业务逻辑或门槛。此次限额修正后，按受影响的 5 个原生分片配置再各运行 1 次预热和 3 次正式测量。数据没有覆盖上面的 51 次完整矩阵。

| 样本 | P95 第一次 | 第二次 | 第三次 | 中位数 | 最长 | >100 次数 | 末段中位数 | 每轮实时段数 | 结论 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| native08 | 39.8 | 39.9 | 39.8 | 39.8 | 40.4 | 0 | 11 | 256/256 | 通过 |
| native09 | 39.8 | 40 | 39.8 | 39.8 | 51.5 | 0 | 7 | 256/256 | 通过 |
| native10 | 39.9 | 39.9 | 39.9 | 39.9 | 40.4 | 0 | 10 | 256/256 | 通过 |
| native05 | 39.7 | 40 | 40 | 40 | 59.1 | 0 | 11 | 272/272 | 通过 |
| native11 | 39.9 | 40 | 39.9 | 39.9 | 53.2 | 0 | 9 | 272/272 | 通过 |

15/15 次正式复测均无缺段、无重复、无正常路径回补、无载荷 404。再次丢一片后 **210 ms** 补齐，延迟片重排无须回补，Desktop API 断线事件注入后 **35 ms** 结算。同样只读历史，无重复请求。原始记录见证据包的 `sse-post-review.csv` 和 `runs/checked-*`。定向复验未发现剩余阻塞项。

本报告记录 Desktop 修复在合并提交前的验收，共涉及 28 个 Desktop 文件和 4 个文档交付物。P4.4 的执行与存储见[主报告](p44_acceptance_report.md)。远端检查按推送的提交 SHA 查看 [Go CI](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml)。
