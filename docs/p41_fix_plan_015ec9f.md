# P4.1 修复计划与验收边界 · `015ec9f`

> **历史修复计划 · `80a958e` → `015ec9f`**。本计划针对当时的 6 项 P1、4 项 P2 和 1 项接口偏离，保留原行号和反例。后续验收见 [b63a045 复核](p41_fix_report_b63a045.md)及[四批收尾报告](p41_final_fix_report.md)。当前重试接口见[调用迁移](desktop_design.md#retry-client-migration)。

依据为[仓库 P4 总图](harness_design_v2.md#L164)、[P4.1 正式设计](harness_p41_prompt.md#L119)、[阶段状态](HANDOFF.md#L149)及仓库外 `p4_harness_plan.md` v2.1 §3.1.2、§5。沿用[首轮 A1–E3](p41_fix_recommendations.md)与[次轮 R1–R6、S1–S7](p41_fix_recommendations_80a958e.md)作为回归索引。上一轮样本的通过结果保留，本轮专门补足尚未覆盖的组合路径。

## 1. 修复顺序和交付物

按批次串行实施。先把对应反例写成能在基线失败的自动化测试，再改生产路径。每批只跑受影响的测试，最后统一执行仓库门禁。批次表示依赖顺序，不要求拆成多个 Git 提交。

| 批次 | 编号 | 对应旧项 | 本批完成条件 |
|---|---|---|---|
| 1 | P2-3、P1-5 | R6、R3 | 明确本轮目标和窗口。拒绝、取消后不污染下一轮选择 |
| 2 | P1-1 | R1、E1、E2 | 纯文本和附件共用压缩前后预检，确认前无摘要及正式请求 |
| 3 | P2-1、P1-4、P2-2 | R4、S3、S4 | 重试能区分正文与附件，读回先验真，部分文档编号连续 |
| 4 | 接口偏离、P1-2、P1-3 | R2、S2、S7 | 恢复中立接口，预检与真实 ACP 出站共用组装逻辑，正文只发一次 |
| 5 | P1-6、P2-4 | R5、S5 | 压缩 PDF 末页可验证，规则裁剪后代码与正文的语义位置正确 |

**交付物**为上述范围内的最小代码差异、可复现的仓库内测试，以及按编号列出的基线失败、修复后结果和未测风险。证据可写入交付说明，无需新建测试框架或额外报告系统。

## 2. 不可突破的边界

### 2.1 发送和持久化约束

1. 遵守[同步预检约定](harness_p41_prompt.md#L430)。`L = floor(ContextWindow × CompactAt / 100)`，默认 85%，沿用 50–95% 配置。原生比较固定部分加本轮，历史只参与是否需要压缩的判断。ACP 比较本轮 token 与新增文本的 UTF-8 字节，token 超过 `L` 或字节数超过 `163,840` 即询问。等于界限时该项放行，各项独立判断。
2. 预检超限且未确认时，`Send / Steer` 在占槽、入队、让位和压缩前返回 `Accepted=false`、`NeedsOversizeConfirm=true` 及现有估算字段。撤回对应乐观气泡，恢复原文、附件、引用、模型选择。该请求不得触发摘要、正式请求或切换记录，不得推进 `PromptState`、附件编号、压缩游标或远端同步进度。已有运行回合的合法写入单独计数。
3. 排队后环境可能改变。执行前重算，若此时才发现超限，已成功入队的请求按 `ClientMessageID` 只退回一次，沿用 `ERR_TURN_OVERSIZE` 或现有物理超限错误。同步拒绝与异步退回不得重复。`forceSend` 仅对明确确认的当次请求生效，跳过自动压缩，不能绕过 `validateUserMessageSize`、缓存验真或解析上限。不得给后续 Steer、Retry 继承强制标志。
4. 保持[附件四态](harness_p41_prompt.md#L244)和[完整性约定](harness_p41_prompt.md#L423)。当前实际可见正文或有权限且已验真的读回路径才允许复用。无工具且正文已移出时按原 ID 补发允许的正文。完整提取、全文身份和模型切片分开处理，保留 12 万字符、头 8 万加尾 4 万的规则。
5. 不改 `core.DataWitty`、`provider.ModelData`、`provider.Message`、`current_context.jsonl` 的结构和含义。`provider.Request` 只允许撤回本次额外字段，详见第 5 节。不得改写既有历史、冷分片或批量迁移会话头。旧会话、旧 HotCache 必须能打开，无法验真的附件按第 4 节处理。

### 2.2 允许改动的文件与职责

以下为最大范围，按实际需要取子集。允许在对应包内增加定向测试。每处生产改动须能指向本文一项验收断言。

| 位置 | 允许修改 | 到此为止 |
|---|---|---|
| `core/session/{session,manager,turn,switch,steer,hot_cache}.go` | 本轮候选目标、预算检查、回调参数、失败热回合轻量元数据 | 沿用 `PromptResolver`，禁止反向依赖 `core/harness`，不改通用执行循环 |
| `desktop/service/{session,attachment_prep}.go` | 目标解析、预检与实际调用的输入、出队、附件引用和退回 | 不新增第二套状态机，不改设置格式和其他业务入口 |
| `core/harness/{harness,prompt}.go` | 开场预览、文本裁剪、附件身份与重建 | 不变更八段顺序、规则来源、优先级、工具权限或预算档位 |
| `core/capsule/history.go` | 仅在需要共享时提取现有切点计算纯函数 | 不改保留策略、摘要算法、写盘时机与历史格式 |
| `core/provider/provider.go`、`core/provider/acp/{acp,protocol}.go` | 可选的有状态后端能力、远端分支判断、内容组装及计量 | 不改 HTTP 线路、模型路由、公开 `RunAgent` 签名或真实 CLI 协议 |
| `desktop/ui/component/attachmentPrep.ts` | PDF 原始流、解压结果与不完整提示 | 不扩展 Office、媒体或通用 PDF 解析能力 |
| `desktop/ui/src/hooks/{useTurnExecution,useLiveBootstrap}.ts`、`desktop/ui/bridge/streamReducer.ts` | 仅当测试证明现有退回路径有缺口时修复对应草稿和事件去重 | 不改交互流程、设置页、消息协议或整套界面 |
| `tests/harness_p41_test.go`、包内 `*_test.go`、`desktop/ui/bridge/bridge.test.mjs` | 反例、假上游、断言和必要的内存样本 | 不删旧断言，不靠放宽容差、增加超时或跳过失败用例通过 |

**范围外。** 不提前做 [P4.2 及后续阶段](harness_p41_prompt.md#L446)的分步压缩、Mask、工具、权限、Router、MCP 或基准评测。不改 `temp/`、依赖清单、构建门禁、用户真实数据或其他仓库。若某项只能通过改变冻结结构、增加持久化格式迁移或引入新依赖解决，单列该项的必要性、受影响读写端及兼容方案，保留失败证据，继续其余独立项，不把越界改动混入本补丁。

## 3. 模型选择与原生发送

### P2-3 · 旧会话没有窗口时，显式与隐式发送必须一致

**反例。** `api:p41-32k` 旧头的 `ContextWindow=0`。重启并发送 20,000 个“题”时，显式选模型按 27,200 token 询问，省略模型却直接调用。原因是 [EffectiveTarget](../core/session/switch.go#L258) 在[服务层查配置](../desktop/service/session.go#L1355)前已填入默认窗口。

**修法。** 先选本轮显式目标、已有待选目标、活动目标，最后用会话头兜底。仅复用同一模型的有效窗口。缺值时先查该模型配置，再用内置规格，最后才回退 128k。让预检与执行使用相同解析结果，区分真实配置值与兜底值。只在既有成功路径保存明确窗口，保留 Fusion 头语义。

- [ ] 同一旧头下两种请求均返回 `LimitTokens=27200`，上游调用为零。覆盖重启、Fork、只改 effort、32k → 128k 和反向切换。预检不得顺手改写旧头。

### P1-5 · 被拒绝的 Steer 不得改变后续请求的模型

**反例。** m1 正在运行，向 m2 排入 71,000 个“测”，等待时把规则改成 `NEW_RULE` 重复 3,600 次。出队时触发 `114,171 > 108,800`。会话头仍为 m1，[出队选择](../desktop/service/session.go#L912)留下的 [pendingModel](../core/session/switch.go#L251) 却指向 m2，下一次未指定模型的发送实际走 m2。

**修法。** 请求指定的目标跟随队列项，和用户独立操作下拉框产生的待选目标分开。收口普通发送、所有出队分支和 Retry 接续分支，禁止校验前写入共享待选值或[显示模型](../desktop/service/session.go#L1052)。通过最后校验后沿用[现有切换提交点](../core/session/switch.go#L713)，只消费本次采用的待选项。拒绝时丢弃本轮候选，不得无条件清空或回滚覆盖期间的新选择。

- [ ] 上例只退回原 `ClientMessageID` 一次，零次 m2 请求、零条切换记录。核对会话头、`EffectiveTarget()`、界面选择及下一次实际调用均为 m1。
- [ ] 增加等待时另选 m3、后续队列项指定其他模型、取消及正常切换四个对照。更新的显式选择不得被旧请求覆盖。入队前已知物理超限时 m1 不让位。

### P1-1 · 纯文本也要预判压缩后重建的开场

**反例。** 窗口 32,000。第 1 轮规则为 `short`，提问为 12,000 个 `p`。第 2 轮规则改为 `GLOBAL_V2` 加 13,000 个 `x`，发送 `hello`，再发 3 轮 `next`。第 6 轮只发 16,900 个“题”。用户部分 25,354 加新开场 2,467 已达 27,821，超过 27,200。[服务预览](../desktop/service/session.go#L1734)只处理带附件或引用的情况，基线发生 1 次摘要、1 次正式请求，`CompactionUpTo` 变为 5。

**修法。**

1. 把[固定部分和本轮估算](../core/session/switch.go#L492)收口到共享计算。纳入工具声明、开场、本轮 Developer 更新及实际用户 Parts。计算含历史总量时剔除已被开场吸收的更新。普通 Send 与 Steer 同样携带未确认保护。
2. 只要可能触发压缩，就用复制的状态、相同的目标与规则快照模拟 `Compacted=true`，即使没有附件也重算开场。复用[现有 RoleUser 切点](../core/capsule/history.go#L493)及短历史处理，禁止预检简单取末 4 条。不可确定正文是否保留时，以可能需要补发的正文估算。
3. 在首次可能改写历史的操作前执行[会话层保护](../core/session/switch.go#L522)。[压缩预览](../core/session/switch.go#L595)的解析、附件重建错误必须返回，不得当成通过。出队后重新取快照，最终发送前再校验实际 Parts 的预算和[物理大小](../core/session/switch.go#L707)。最终检查仅兜底，已发生摘要或历史写入的超限反例仍算失败。

- [ ] 上例同步询问，摘要与正式请求增量均为 0，游标、历史和 `PromptState` 与第 5 轮后相同。返回修改后材料完整，明确确认后仅 1 次正式请求且不压缩。
- [ ] 覆盖恰好 `L`、`L+1`、只有历史超限且压缩后本轮可容纳、禁用自动压缩、切模型以及附件在真实切点两侧。可正常压缩的短问题仍能发送。

## 4. Retry 的身份、内容与编号

### P2-1 · 不把用户举例的标签当附件

**反例。** 纯文本 `<file name="demo.txt" /> 这个标签有什么用？` 首次发送失败。[重建循环](../desktop/service/session.go#L1810)按前缀识别附件，Retry 对 `demo.txt (id=0)` 报错。

**修法。** 新热回合以可信 `PendingAttachmentRef.PartIndex` 定位，检查下标、类型及对应身份。无引用的普通文字、引用片段和示例原样透传。旧热回合只有整段符合应用生成的标签，且能和已登记的 ID、摘要及原始位置证据对应时才恢复引用。不得从用户文字生成可读取的路径或分配新 ID。已确认为附件但元数据冲突时明确报错。

- [ ] 上例重试成功，问题逐字节一致，无文件访问及新登记。另测整段伪标签、真附件加示例、带引用片段及旧格式真实附件。成功后待重试槽释放。

### P1-4 · 补发正文前校验实际读回的字节

**反例。** 首轮发 A，再发 4 轮，第 6 轮重附 A 并让上游失败。手动压缩移出原正文，将测试缓存替换为 `NEWER_WRONG_CACHE_BYTES`。Retry 经[无期望内容的校验](../core/harness/prompt.go#L1906)和[缓存读取](../core/harness/prompt.go#L1967)，把新内容挂在原摘要下发送。

**修法。**

1. 保持[现有文件身份算法](../core/harness/prompt.go#L1542)。原始附件按原始字节校验，提取文档按规范化全文校验。另以实际写入缓存的 UTF-8 全文计算完整 64 位十六进制 SHA-256，处理好解码、BOM 和 CRLF 归一化产生的差异。不得用发送切片的摘要代替。
2. 在[热回合引用](../core/session/hot_cache.go#L49)中按需追加可选缓存摘要，来源必须是当时可信正文。保留 `AddedAttachments`、原 ID 和顺序。重试再失败或重启时仍能取回证据，不额外持久化一份全文。
3. 原路径、当前 DataRoot 下的短名、全名和迁移后命中都走同一验真流程。校验缓存路径归属和内容后，用同一次读取的字节重建。禁止只凭文件名、可读性或[空期望值](../core/harness/prompt.go#L2022)放行，禁止从待验证文件生成它自己的期望摘要。
4. 旧记录无独立缓存摘要时，允许使用仍可信的原内联片段、验真的源文件或可由原完整摘要直接验证的等价正文。缺乏证据且需要补发时，保留可重试输入，提示重新提供附件，禁止发送错误正文或静默跳过。

- [ ] 上例在仅有损坏缓存时不发正式请求，不提交新附件状态，修复缓存后能重试。覆盖缺失、同长度替换、换 DataRoot、短名冲突、UTF-16、GB18030、CRLF，以及仍可见时无需补发的情况。合法读回须保持原 ID、正文、缩进和尾换行。

### P2-2 · 部分提取文档重试成功后仍占用原编号

**反例。** `notes.pdf` 带 `partial=true`，[首次组装](../core/harness/prompt.go#L1585)分配 ID 1，却在[引用生成](../desktop/service/attachment_prep.go#L289)时被排除。[重试合并](../desktop/service/session.go#L1462)只从完整登记恢复编号。重试成功后再发 `b.txt`，仍得到 ID 1。

**修法。** 轻量引用保留部分文档的位置、ID 和 partial 标识。重试保留原切片及缺失说明，不走全文缓存恢复。成功提交时 `NextFileID = max(已有值, 本轮实际保留的最大 ID + 1)`，和完整附件登记分开。取消、失败、去掉附件重试不得提前推进已提交编号。

- [ ] 部分文档重试成功后 `NextFileID=2`，下一份完整文本为 ID 2，部分文档不进入 `SeenAttachments`。覆盖连续失败、重启重试、混合完整与部分附件、去掉附件重试，保留完整附件 A/B/A 对应 1/2/1 的行为。

## 5. 中立接口与 ACP 出站

### 接口偏离 · 撤回 `Request.FreshFallback`，保留新建回退能力

**固定要求。** [P4.1 §3.1](harness_p41_prompt.md#L121)和外部计划 §3.1.2 冻结中立结构。`015ec9f` 在 [Request](../core/provider/provider.go#L237) 上新增 `FreshFallback`，由 [Session](../core/session/turn.go#L895) 填充。这项属于设计偏离，独立于下面两个可复现的发送缺陷。

**本计划选定的实现。** 将 `provider.Request` 恢复到 `80a958e` 的九个字段及类型，依次为 `ModelID`、`Instructions`、`Messages`、`Tools`、`Effort`、`SessionID`、`ServiceTier`、`WorkingDir`、`Shape`。保持 [AgentBackend.RunAgent](../core/provider/provider.go#L181) 和 [Switcher.RunAgent](../core/provider/provider.go#L688) 的签名。仅给需要有状态重建的后端提供可选扩展方法，传入本轮强类型参数，承载最新完整开场、已吸收历史边界、可补发 Parts 及附件位置与身份。该扩展是本计划的工程选择。

从[现有回调](../core/session/session.go#L190)取得材料，沿 Switcher 交给 [ACP Host](../core/provider/acp/acp.go#L972)。无扩展的后端仍走原调用。禁止将这些材料放进全局表、隐藏的上下文键、用户文字、HTTP 头或持久化历史。ACP 远端选择、前言渲染与协议块构造只在 `core/provider` 内进行。

- [ ] 校验字段名、顺序及类型与基线一致。现有假后端无须实现新方法即可编译运行。两会话交错发送及取消后重发均无串线，HTTP 各线路前缀字节测试仍通过。

### P1-2 · 同一轮两个文件名，共用一份正文

**反例。** ACP 首轮同时附 `notes.txt`、`file2.txt`，两者均为首尾标记加 91,000 个 `x`。[去重表](../core/provider/acp/protocol.go#L850)只记替换出来的正文，[回退匹配](../core/provider/acp/protocol.go#L968)又可能选中第一份。实测新增文本 182,589 字节，正文出现两次，第一个文件名重复，第二个文件名丢失。

**修法。** 以可信附件位置对应各自的文件名和 ID，以完整摘要判断同一内容。按真实顺序记录前言中完整保留、当前已内联及刚刚补发的正文。只有首次缺失正文的位置可以展开，其余保留各自的复用标签。仅残留片段、用户伪标签、相同 ID 或相同短摘要均不能单独证明正文可见。预览、正式发送和 Retry 复用这个组装函数。

- [ ] 上例最终恰好一份正文，两个文件名各在对应位置，ID 相同，第二个标签为 `reused="true"`，按去重后的字节数正常发送，无多余确认。覆盖同名异内容、同内容异名、前言被截、恢复失败转新建和再次重试。

### P1-3 · ACP 预检覆盖实际可达的恢复与新建路径

[桌面预检](../desktop/service/session.go#L1596)将切模型直接视为不能恢复，又用 [60 KiB 估算](../desktop/service/session.go#L1622)猜测正文是否还在。实际[远端绑定](../core/provider/acp/acp.go#L299)按会话、profile、工作目录和历史计数匹配，且[恢复尝试](../core/provider/acp/protocol.go#L567)仍可能失败。

| 必测分支 | 复现输入 | 基线漏检的新增文本 |
|---|---|---|
| 恢复失败转 `session/new` | 首轮 A 含 100,000 个 `X` 及标记，第 2 轮 70,000 个 `z`，第 3 轮 75,000 个 `q` 加 A，令恢复失败一次 | 前言已丢弃 A，补发后为 175,286 字节 |
| 同 profile 切模型且恢复成功 | `acp:fake → acp:fake:second`，首轮规则为空，下一轮规则为 26,000 个 `R`，提问 161,000 个 `a` | 连同更新共 187,185 字节 |

**修法。**

1. 在适配层复用[前言渲染](../core/provider/acp/protocol.go#L1063)和[内容块组装](../core/provider/acp/protocol.go#L804)，提供无副作用的估算入口。使用与执行一致的历史和目标。预检不启动 CLI、不发 RPC、不改变远端绑定。
2. 恢复或加载时计入本轮 Developer 增量。新建时把当前完整开场与实际保留历史按现有 64 KiB 前言预算单列，剔除已吸收的旧更新，补足缺失的正文。两条路径都从最终本轮块计量，包含附件标签、引用与提问。禁止把前言重复计入 160 KiB，禁止用字符数代替字节数。
3. **本计划采用保守预检。** 无匹配时只算新建。有匹配且恢复和回退均可能时分别算两条路径，跨路径分别取 token 数和字节数的最大值，不能把互斥路径相加。任一路径超限就先询问。代价是恢复本可成功时也可能多一次确认，换取恢复失败后不会静默发送超限正文。
4. 在[发出 session/prompt 前](../core/provider/acp/protocol.go#L701)，按真实分支对同一份内容块复核。若状态漂移造成未确认超限，终止该次发送并退回原输入，不将失败请求计入已同步历史。此时连接或握手可能已发生，单独记录，不能视为已成功交付。

- [ ] 两个反例均在同步阶段返回 `OversizeReason="bytes"`、`LimitBytes=163840`，无 `session/prompt`。明确确认后让假进程实际走对应分支，核对新增字节数、正文次数和更新顺序。每次只提交一次正式提问。
- [ ] 隔离 token 上限后，163,840 字节不询问，163,841 字节询问，含多字节中文。验证 `load`、`resume`、新建、同 profile 切换、不同目录及历史计数变化。恢复仅发一次更新，新建仅带最新有效规则，下一轮不重复补发。

## 6. PDF 提取与规则裁剪

### P1-6 · 压缩 PDF 末页丢失不能被标记为完整

**反例。** 两页 PDF，第一页明文 `first page`，第二页为 `/FlateDecode`、zlib 级别 6，只有 `LAST_PAGE_A / LAST_PAGE_B` 不同。[读取二进制流](../desktop/ui/component/attachmentPrep.ts#L603)经过 `TextDecoder("latin1")` 再[截成单字节](../desktop/ui/component/attachmentPrep.ts#L623)，样本中的 `0x9C` 变为 `0x53`。两份样本均丢末页、摘要相同，[partial 判断](../desktop/ui/component/attachmentPrep.ts#L636)也未报缺失。

**修法。** 用原始 `Uint8Array` 的字节区间读取流，按可验证的 `/Length` 和过滤器处理，保留现有明文流。解压结果区分成功、失败、不支持和超限。不得将解压失败的压缩数据当成明文。无法可靠解析的内容流应标明缺失原因和可知范围，有可用文字时返回 `partial=true`，完全无正文时明确提示，不伪造页码或完整摘要。

- [ ] 经实际前端入口处理两份样本，末页标记正确、全文摘要不同、后端切片可见末页。保留[原 21 页样本](../desktop/ui/bridge/bridge.test.mjs#L2943)。
- [ ] 保留 160 个流、单流输入 2 MiB、解压输出 16 MiB 限制。覆盖损坏压缩流、不支持过滤器、解压超限、扫描件。部分结果不得登记或复用为全文，编号按 P2-2 验证。不引入 OCR 或新解析引擎。

### P2-4 · 无标题规则裁剪后保留代码围栏的语义

**反例。** 仓库规则以 `Examples:`、`~~~python` 两行开始，中间为 3,400 行 `print(4)`，再以 `~~~` 和 `SAFETY_RULE_OUTSIDE` 两行结束。配 32 KiB 全局规则，在 32k、64k、128k 窗口下均出现围栏数量成对、末行规则却被包入代码的问题。

**修法。** [fitPlainHeadTail](../core/harness/prompt.go#L536) 按原文扫描切点处的围栏字符、长度和开闭状态，避免[从尾片段重新猜测](../core/harness/prompt.go#L564)。尾部截在代码中时，补回匹配开栏或舍去不完整代码片段，优先保留围栏外的末尾规则。将补栏、转义和省略标记纳入最终预算，不改变有标题章节优先级。

- [ ] 三档窗口同时断言末行仍存在且位于代码外、保留的代码仍在代码内、围栏最终闭合、渲染后不超预算。覆盖反引号、波浪号、不同长度、代码内 `#` 和原本无围栏的文本。

## 7. 回归验证与退出条件

### 7.1 证据如何采集

`015ec9f` 已通过此前的 Go 离线全测、`go vet`、仓库审计、TypeScript 检查、40 项 Bridge 测试及提交差异空白检查。本轮 10 个反例来自隔离探针，尚未固化为仓库测试。上述通过结果只能作为基线，不能用来关闭本计划中的问题。

| 层级 | 落点 | 最低证据 |
|---|---|---|
| L1 | Harness、Session、Service、Provider 包内测试及 Bridge 测试 | 相同输入在基线失败、补丁后通过。断言最终内容、摘要、位置、预算边界及错误类型 |
| L2 | [跨线路测试](../tests/harness_p41_test.go#L227)、[首轮回归](../tests/harness_p41_test.go#L701)、[次轮回归](../tests/harness_p41_test.go#L1749)旁增加独立用例 | 使用临时 DataRoot、本地假 HTTP 和[假 ACP 进程](../tests/harness_p41_test.go#L53)。记录真实出站块、摘要与正式调用数、事件顺序、会话头、热回合及重启后状态 |
| 桌面 | 隔离数据目录和本地假上游 | 走查返回修改、仍然发送、排队拒绝、重试与重启、PDF 缺失提示。附件、引用和输入不丢失，错误只显示一次 |
| L3 | [真实上游待验证项](harness_p41_prompt.md#L465) | 真实 CLI、付费调用与缓存命中率另行授权和记录。离线通过不得表述为实网通过 |

为同 profile 切换补齐假 ACP 对 `session/set_model` 与 `session/set_config_option` 的必要响应。用可控事件阻塞并释放队列，避免依赖固定延时。日志只记录测试标记、计量和必要断言。数值样本用于复现，遇到路径长度、日期等差异，按实际最终出站内容独立计量，不把样本总字节数写成跨机器常量。

**必须保留的正向结果**

- [ ] Responses、Grok、Chat、Gemini 的[前缀保真](harness_p41_prompt.md#L458)不退化。原生切 ACP 后只有最新 V3，长历史恢复失败后保留 V2 和 A 正文，无旧 V1。
- [ ] 4 张约 3.5 MiB PNG 的超大 Steer 在让位前拒绝，明确确认的正常回合只发一次且不压缩。正常 32k 会话重启与 Fork 继续使用正确窗口。
- [ ] 完整附件 A/B/A 的 ID 为 1/2/1，下一编号 3。普通 Retry、压缩后合法补发、缓存不可用报错、21 页 PDF、300 KB 日志末行、UTF-16、GB18030、Shift-JIS、Big5 及已有标题围栏用例继续通过。

### 7.2 执行命令

各批先用 `go test -mod=readonly -count=1 -run '用例名' 包路径` 运行对应 Go 测试。前端定向测试在 `desktop/ui` 执行 `node --import ./bridge/test-loader.mjs --test --test-name-pattern='用例名' bridge/bridge.test.mjs`。替换为实际包路径和测试名，确认有用例执行。全部修复完成后，在仓库根目录的新 PowerShell 会话执行以下收尾检查。需要预装 Go 模块、前端依赖和仓库要求的构建工具。[桌面构建](../scripts/build_desktop.ps1#L37)默认串行执行[完整门禁](../scripts/verify_gates.ps1#L47)，已含全量 Go、审计、TypeScript、Bridge 和交叉编译，不重复跑一遍。

```powershell
$ErrorActionPreference = 'Stop'
$env:CGO_ENABLED = '0'
$env:WITTYCODE_OFFLINE = '1'
$env:GOPROXY = 'off'
$env:npm_config_offline = 'true'
git --no-optional-locks status --short --branch
git diff --check 015ec9f --
if ($LASTEXITCODE -ne 0) { throw '差异空白检查失败' }

# 构建脚本会清理这些路径。若已有文件，保留原状并改用隔离的构建目录。
foreach ($path in @('desktop/ui/dist', 'desktop/ui/tsconfig.tsbuildinfo', 'rsrc_windows_amd64.syso')) {
    if (Test-Path -LiteralPath $path) { throw "构建输出位置已占用 $path" }
}
$out = Join-Path $env:TEMP ("wittyworkgo-p41-{0}.exe" -f [guid]::NewGuid())
& .\scripts\build_desktop.ps1 -Out $out
if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $out -PathType Leaf)) {
    throw '仓库门禁或桌面构建失败'
}
git --no-optional-locks status --short --branch
```

`git diff --check` 不覆盖未跟踪文件。按状态清单另查新增源码与测试，区分用户已有改动与本轮补丁。若桌面构建无法启动且尚未运行门禁，仍应在可用环境单独执行 `.\scripts\verify_gates.ps1` 并记录构建障碍，禁止用已有二进制替代本次产物。

### 7.3 最终验收

- [ ] 逐项列出 6 个 P1、4 个 P2、接口偏离各自的测试名、修复前失败、修复后结果和残余风险。核对本文第 2 节的禁改范围与实际差异。
- [ ] L1、L2、仓库门禁、桌面构建与走查分别给出结果。任何未运行项目保留“未验证”状态。发现错发模型、错误正文、无确认超限提交或历史损坏时，停止交付并保留可复现实例，不清除用户会话或真实缓存。
- [ ] 实现和验证完成后由 `main` 对最终差异做一次正式审查。发现阻塞时只修对应问题并定向复验。按[正式验收条款](harness_p41_prompt.md#L451)报告通过项、阻塞项和实网证据缺口。本文不授权暂存、提交、推送或改写历史。
