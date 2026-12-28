# P3.5 完整性修复：修复说明与验收方法

> 基线：dev 分支 `baa1314`，2026-12-23。行号都对应这个提交。
> 状态：**5 项 P0 修复已全部实现、验证并合入 `dev`（commit `3abff50`，2026-12-25）**，7/7 门禁与 38/38 前端桥接测试全绿，原生 Windows 桌面构建验证通过。
> 本文保留 P3.5 的修复记录。当前重试调用须遵循 [P4.1 接口迁移说明](desktop_design.md#retry-client-migration)，原示例中的会话 ID 单独使用已不足以发起重试。

## 0. 范围与约定

### 0.1 要修的五项

| # | 问题 | 用户看到的后果 |
|---|---|---|
| 1 | 单条记录超过分片硬上限 | 会话永久卡死，之后每条消息都报同一个错，重启也没用 |
| 2 | 排队的引导消息会丢 | 界面显示已接收，模型从没收到 |
| 3 | 无项目会话把应用数据目录当工作目录 | 代理默认站在 `master.key` 旁边干活 |
| 4 | ACP 审批只看显示标题 | 标题写「Run cleanup script」，实际命令是 `rm -rf src`，会自动放行 |
| 5 | 流被切断仍算完成 | 半截回答当作完整回答落盘，不能重试 |

### 0.2 不做的事

- 不做 Harness，不接工具循环，不改提示词装配，不改上下文压缩策略。唯一例外是 5.3 (d)：不接受被截断的摘要。
- 不顺手重构、不改名、不搬文件。
- 不动 `temp/`（冻结）和 `docs/harness_design.md`、`docs/harness_design_v2.md`（Harness 草案，另行讨论）。
- 测试不碰真实用户数据目录，一律用 `t.TempDir()`。
- 没有 Ryuji 明确同意，不 commit、不 push。

### 0.3 三个产品决定

| 决定 | 结论 | 状态 |
|---|---|---|
| D1 无项目会话的工作目录 | 应用数据目录里的默认项目 `<DataRoot>/workspace/default/`，所有未绑定会话共用，并与应用私有区隔离（3.3） | Ryuji 已定（2026-12-23）。目录名和保留 ID 是本文的提案 |
| D2 点「停止」时，还没发出的引导 | 退回输入框，不自动发送（2.3） | Ryuji 已定（2026-12-23） |
| D3 完全放行（Full）档 | Full 就是 Full：不做私有区和敏感文件检查，不询问。但**首次启用 Full 必须经过显著提示并确认解锁**（3.3 (d)） | Ryuji 已定（2026-12-23）。灾难性命令的确认是现有行为，保持不变 |

### 0.4 实施顺序

每一步单独成一个可回退的改动，每一步都要过第 6 节的门禁。

1. **问题 1**（只动 `core/`）。它保证「失败回合一定能下沉」，问题 2 依赖这一点。
2. **问题 3**。改动小，暴露面最大。
3. **问题 4**。复用问题 3 的敏感路径检查。
4. **问题 5**。修好后报错会变多，所以要排在问题 1 之后。
5. **问题 2**。依赖 1 和 5。

### 0.5 工作方法

- 先把第 7 节的测试放进对应的 `_test.go`，确认它们**在当前代码上失败**，再动手修。
- 改字段前，用 `rg` 重新核对本文列出的读写方，以实际代码为准。
- 本文的「修法」写的是不变量和建议。实现可以不同，不变量不能少。

---

## 1. 单条记录超限，会话卡死

### 1.1 现象（实测）

| 用例 | 当前结果 |
|---|---|
| 一条消息带两张 3.3 MB 图片 | `capsule record exceeds hard shard cap: 17601092 bytes > 16672358`；第二条普通消息报同样的错，模型只被调用过 1 次 |
| 没有图片，模型输出 3 MiB 的 `<` | 序列化后 18,874,810 字节，之后每条消息都失败 |
| 磁盘上已有 17,600,396 字节的旧 `hot_cache.json` | 发新消息失败，模型 0 次调用 |

重启和普通重试都解不开，只有「去附件重试」可以。

### 1.2 根因

1. `ImagePart`（`core/provider/provider.go:261`）同时保存 `Data` 和 `DataURL`，同一张图以 base64 写两遍。
2. JSON 编码会把 `<`、`>`、`&` 变成 6 个字节，而输出预算（`core/session/turn.go:514`）按原始字节计算。
3. `AppendTurn` 失败后，整个回合进入 `hot_cache.json`（`core/session/turn.go:921-953`）。
4. 下一次 `Send` 先下沉这个回合（`core/session/turn.go:413-418`），再次超限后直接返回，于是形成死循环。

### 1.3 相关读写方

- 上限：`core/capsule/capsule.go:43`；检查：`core/capsule/shard.go:225`；错误：`ErrRecordTooLarge`（`core/capsule/capsule.go:86`）。
- 写两份图片的位置：`desktop/service/attachment_prep.go:117`、`:145`、`:159`、`:224`。
- 读取方，都已支持只有 `Data` 的情况：`core/capsule/window.go:517`、`core/session/hot_cache.go:419`、`core/provider/wire/wire.go:160`、`core/provider/wire/gemini.go:441`、`core/provider/acp/protocol.go:674`。
- 克隆、释放和估算：`core/session/hot_cache.go:223-292`；`core/provider/message.go:111`。

### 1.4 修法

**(a) 落盘只写一份图片。** 给 `ImagePart` 加值接收者的 `MarshalJSON`。只有下面条件都满足时才省略 `DataURL`：

- `Data` 非空；
- `DataURL` 以 `data:<同一 MimeType>;base64,` 开头；
- `DataURL` 的 base64 长度等于 `base64.StdEncoding.EncodedLen(len(Data))`。

其他情况原样写出，不能丢数据。键名（`DataURL`、`MimeType`、`Data`）不变，旧文件照常读取。内存里仍可两份都在，`desktop/service/service_test.go:1838-1842` 断言了这一点。

**(b) 发送前预检。** 放在 `executeTurn` 改动会话状态和 `sinkPendingHotCache` **之前**：

- 用 `json.Marshal` 量出用户消息编码后的长度。
- 上限 = 硬上限 − 64 KiB（信封）− 1 MiB（最低输出预算），默认值为 15,558,246。硬上限从 Capsule 配置读取，不要写死。
- 超限时返回新的哨兵错误（例如 `ErrMessageTooLarge`）。不调用模型，不写 `hot_cache.json`，也不碰已有的待重试回合。
- 重试路径同样预检。失败时保留原热回合，用户仍可「去附件重试」。
- 引导在入队时就预检，超限直接返回错误，不入队。
- `ErrorPayload`（`core/session/stream.go:84`）加可选的 `code`。前端对这个错误**不显示重试按钮**，因为后端 `Retry` 会去重跑更早的那个失败回合，而不是这一条。
- 文案进 `desktop/ui/locale/zh-CN.md` 和 `en-US.md`，两边键集必须一致。

**(c) 输出预算按编码后大小计算。** 写一个只计数、不分配的 `jsonEncodedLen(s string) int`，覆盖引号、反斜杠、控制字符、`<>&`、U+2028/2029 和非法 UTF-8。`turn.go:514` 的预算和各处累加都改用它。

**(d) 下沉时降级，不能卡住。** `sinkPendingHotCache` 遇到 `ErrRecordTooLarge` 时，按顺序缩小并重试：

1. 图片换成占位文本，例如 `[Image omitted: image/png, 3300000 bytes, record size limit]`；
2. 工具参数和工具输出截短；
3. 助手正文在字符边界截短，并加截断标记；
4. 用户正文本身就超限时（只可能是旧数据），先把原文件改名为 `hot_cache_oversize.json` 留在原目录，再提交截短后的记录。这个文件名要登记进 `docs/layout_spec.md`。

降级后用 `KindSystemNotice`（`core/core.go:65`）告诉用户省略了什么。前端目前**没有处理**这个事件，要补一个不改变 `runState` 的轻提示。提交失败路径（`turn.go:921`）可以共用同一个降级函数。

### 1.5 不变量

- 无论上一个回合是什么内容，都不能让后面的 `Send` 失败。
- 不能悄悄丢掉用户文字。省略图片或截断输出时，必须让用户看到。

### 1.6 不要这样修

- 不要调高硬上限，同步和分片设计都依赖它。
- 不要只关掉 HTML 转义。引号仍是 2 倍，控制字符仍是 6 倍。
- 不要直接删除超限的 `hot_cache.json`。

### 1.7 验收

| 用例 | 期望 | 测试 |
|---|---|---|
| 两张 3.3 MB 图片，再发一条 | 两条都成功，模型调用 2 次 | 7.1 `LargeImages` |
| 输出 3 MiB 的 `<`，再发一条 | 第一条可以因截断报错，第二条必须成功 | 7.1 `EscapedOutput` |
| 旧 `hot_cache.json`，2 张和 4 张图各一次 | 新消息成功，模型能看到旧问题的文字。4 张图去重后仍超限，覆盖降级路径 | 7.1 `LegacyOversizedHotCache` |
| 四张 4 MB 图片 | 明确报错，模型 0 次调用，没有 `hot_cache.json`，下一条正常 | 7.1 `OversizedMessage` |
| 已有失败回合，再发超大消息 | 报错后 `Retry` 仍能重跑原来的失败回合 | 自行补 |
| `jsonEncodedLen` 对随机字符串 | 等于 `len(json.Marshal(s)) - 2`，样本含非法 UTF-8 | 自行补 |
| `ImagePart`：`DataURL` 与 `Data` 不一致，或只有 `DataURL` | 编码再解码后一个字段都不丢 | 自行补 |

**需要改的现有测试**：`core/session/session_test.go:1413` 的用户文本长 `MaxHotCacheBytes`，会被预检拦下。改为 `MaxHotCacheBytes-64*1024-minHotOutputBudgetBytes`（14,785,888），断言不变。

**手工验收**：发两张约 3 MB 的 PNG，回答完后再发一句话；重启应用，图片仍显示，会话可继续。

---

## 2. 引导消息丢失

### 2.1 现象（实测）

| 用例 | 模型实际收到 |
|---|---|
| 工具运行中引导一次，随后该轮报 `connection reset` | `["turn"]`，引导丢失，而界面收到的是 `Accepted: true` |
| 工具运行中连续引导两次，都返回已接收 | `["turn", "steer-2"]`，第一条被覆盖 |
| 前端收到 `SYSTEM_ERROR` | 引导气泡一直停在「等待当前子步完成后引导…」；错误卡排在引导**之后**；原消息有附件，错误卡却记成没有附件 |

### 2.2 根因

1. 队列只有一个槽位（`core/session/steer.go:78-85`）。
2. 外层循环先取出引导，只有 `context.Canceled` 才续跑，其他错误直接丢弃（`desktop/service/session.go:664-685` 和 `:924-938`）。
3. 收到 `ErrSessionBusy` 时直接返回，已取出的引导也没了（`:654-663`、`:914-923`）。
4. 每个回合启动时清空队列（`core/session/turn.go:370-371`）；显式压缩启动时也清空（`core/session/switch.go:110-112`）。
5. 前端把最后一个用户气泡当成失败的那条（`desktop/ui/bridge/streamReducer.ts:1235`、`desktop/ui/src/hooks/useTurnExecution.ts:138-143`），而那可能是排队中的引导。

### 2.3 修法

**后端**

1. `pendingSteer` 改为先进先出的切片，每项带请求和目标模型。`TakePendingSteer` 的签名保留，每次取队首。
2. 回合启动时不清队列。显式压缩开始前若有排队引导，不清空，压缩后继续处理。
3. `Send` 和 `Retry` 抽出共用的外层循环，规则如下：
   - 回合成功、优雅让位或出错后，只要队列非空，就取队首开新回合。新回合会先下沉失败回合。
   - `ErrSessionClosed`：停止循环，剩余引导不再执行。它只在应用退出或会话关闭时出现，见 2.4。
   - `ErrSessionBusy`：把已取出的那条**放回队首**，由正在运行的回合收尾时处理。放回时不触发安全点。
   - 每次循环消费一条，因此不会死循环。引导自己失败时进入热回合，用户可以重试。
4. 第二条引导不打断第一条引导的回合，按顺序执行完。
5. 停止时，`Cancel` 清空队列，并按排队顺序返回**没有开跑**的引导的 `ClientMessageID` 列表。服务层（`desktop/service/session.go:1012`）、`desktop/devapi/devapi.go:750-755` 和前端 `cancel`（`desktop/ui/bridge/events.ts:1208`）一起改返回值。有两个时间窗口容易漏：
   - **已取出、还没开跑**：外层循环刚调用 `TakePendingSteer`，新回合还没启动，此时 `cancelTurn` 是空的（`core/session/turn.go:392`），停止不起作用，引导照样会跑。从取出到回合进入运行之前，都要算「没有开跑」：不得再启动，并计入返回列表。
   - **还在路上**：前端刚调 `steer` 就点停止，`Steer` 可能晚于 `Cancel` 到达。会话空闲时它会自动转成 `Send`（`desktop/service/session.go:744`、`:815`），于是停止之后又开了新回合。建议 `Cancel` 带上前端认为还没发出的 ID，后端记下来，晚到的同 ID 引导直接拒绝，同样计入返回列表。
6. 循环退出时队列必须为空，避免旧引导漏进后面无关的回合。原代码注释（`desktop/service/session.go:664`）也要求这一点。

**前端**

1. `SYSTEM_ERROR`：错误卡插在第一个 `steeringPending` 气泡**之前**；`lastUser` 跳过 `steeringPending` 气泡。
2. 重试时同样跳过 `steeringPending` 气泡。
3. 停止时（`useTurnExecution.ts:384-421`）按 D2 把引导退回输入框：
   - `steeringPending` 气泡先不动，等 `cancel` 返回。只移除返回列表里的气泡；不在列表里的说明已经开跑，留在对话里。
   - 多条引导按原顺序用空行连接，放在输入框现有草稿**前面**，不覆盖草稿。退回后不自动发送。
   - 附件和引用片段一并退回。取气泡的 `content`、`attachments`、`contextChips`，不要用拼了引用头的 `wireText`。`goalMode` 的气泡要补回 `/goal ` 前缀。
   - 附件的 `blob:` 预览地址在引导发出时已经回收（`useTurnExecution.ts:665-673`），而输入框优先用 `previewUrl`（`ChatComposer.tsx:734`）。退回前要去掉这个地址，让它改用 `dataUrl`，否则缩略图是坏图。
   - `cancel` 返回前用户可能已切到别的会话。文字和附件写进原会话的 `sessionComposerDraftCache`（`ChatStream.tsx:117`），不能写进当前会话。`pendingContextChips` 是全局状态（`App.tsx:332`），引用片段要跟草稿一起按会话暂存，切回时再放回。
   - `cancel` 调用失败时，气泡保留并标为失败，不能悄悄消失。
   - 排队列表 `queuedMessages` 不受影响，保持现有行为。
   - 合并逻辑抽成 `bridge/` 里的纯函数，方便在 `bridge.test.mjs` 里测。
4. 新回合开始后，更早的错误卡不能再重试，因为那个回合已经下沉。`specialCard.pendingTurn` 目前只有写入、没有读取，可以用它控制按钮：新 `SESSION_TURN_START` 到达时把旧卡置为 `false`，`TranscriptCards.tsx:496` 按它显示按钮。`ERR_COMPACT_FAILED` 走另一条重试路径，不能误伤。

### 2.4 已知限制（写进文档，不必修）

应用退出或会话关闭时，排队中的引导只在内存里，不会跨重启保存。

### 2.5 验收

| 用例 | 期望 | 测试 |
|---|---|---|
| 引导后该轮报断网 | 模型收到 `["turn", "steer-1"]` | 7.2 `SurvivesTurnError` |
| 连续两次引导 | 模型依次收到 `["turn", "steer-1", "steer-2"]` | 7.2 `KeepOrder` |
| 前端错误与引导并存 | 顺序为 `u1、失败回答、错误卡、u2`；错误卡 `hasAttachments` 为真；引导回合开始后旧卡不可重试 | 7.5 |
| `Retry` 过程中引导，且重试再次失败 | 引导仍被执行 | 自行补 |
| 取出引导后撞上 `ErrSessionBusy` | 引导不丢，也不执行两次 | 自行补，跑 50 次以上 |
| 有两条排队引导时停止 | 模型都没收到；`Cancel` 按顺序返回两个 ID；下一条普通消息不会带出旧引导 | 自行补 |
| 引导已取出、新回合还没启动时停止 | 不开跑，ID 在返回列表里 | 自行补，跑 50 次以上 |
| `Cancel` 之后才到达的同 ID 引导 | 被拒绝，不转成 `Send`，模型 0 次额外调用 | 自行补 |
| 输入框有草稿时停止，两条引导未发出 | 两个气泡消失；输入框为「引导一、空行、引导二、空行、原草稿」；附件和引用片段都在，没有 `blob:` 地址 | `bridge.test.mjs` 自行补 |
| 引导已经开跑后停止 | 气泡留在对话里，输入框不变 | 自行补 |
| `cancel` 返回前切换会话 | 原会话的草稿收到引导，当前会话输入框不变 | 自行补，或手工验证并写明 |
| 现有引导测试 | `session_test.go:1108-1295`、`bridge.test.mjs:1219-1326` 等不改断言全部通过 | 已有 |

本机 `CGO_ENABLED=0`，跑不了 `-race`。并发用例用重复运行代替，并在交付说明里写明。

**手工验收**：让代理跑一个耗时命令，中途引导两次，再断网。两条引导都要有结果，或明确显示失败。再试一次：引导两次后点停止，两条都应回到输入框，附件缩略图正常。

---

## 3. 无项目会话的工作目录是应用数据目录

### 3.1 现象（实测）

- 未绑定项目时，`req.WorkingDir` 等于 `DataLocal.Root()`。
- 此时默认 Auto 档自动放行 `type auth\master.key` 和 `cat settings.json`。
- 读代码得出：绑定了项目，但 `projectPath` 报错（目录被移走、盘符离线）时，也会**静默回落**到数据目录。

### 3.2 根因

同一段逻辑在三处各写了一遍：`desktop/service/session.go:605-615`（Send）、`:757-765`（Steer）、`:869-877`（Retry）。重试实际使用的是热回合里保存的 `hot.WorkingDir`（`core/session/turn.go:194`），服务层算出的值只用于审批判断，两者可能不一致。

### 3.3 修法

**(a) 默认项目（D1）**

1. 目录是 `<DataRoot>/workspace/default/`。路径由 `core.DataLocal` 的新方法产生，首次使用时以 `0700` 创建。
2. 用一个固定的保留 ID 表示它，建议 `defa-ult0`，符合现有 `ProjectID` 格式，常量放 `core/id_codec.go`。`projectRootLocked`（`desktop/service/workspace.go:729`）遇到它就直接返回上面的目录，不查 `workspace.json` 和 `meta.json`。这样搬动 DataRoot 后仍然有效，也不会被移除或重复登记。`NewProjectID` 抽到这个值时重抽。
3. 未绑定的会话在运行时解析到它。会话头里的 `projectId` 仍为空，不迁移旧会话。
4. 所有未绑定会话共用这个目录，和多个会话绑定同一个项目一样。删除会话时**不删**里面的文件，任何自动清理都不碰 `workspace/`。
5. 界面：
   - `Sidebar.tsx:455-463` 的「未关联」改为「默认项目」。
   - 加「在资源管理器中打开」。`RevealPath("project", "defa-ult0")` 会走 `projectPath`，不用另开接口。
   - `isSafeLocalPreviewImage` 的安全目录（`desktop/service/workspace_file.go:370-395`）加上默认项目，否则代理在里面生成的图片在聊天区不显示。
   - `ListProjects` 不返回它，用户自己挂载的项目列表保持原样。

**(b) 统一解析工作目录**

1. 抽一个 `resolveWorkingDir(hdr)`，三处共用：
   - 绑定了项目且路径有效：返回项目根目录。
   - 绑定了项目但路径无效：**返回错误**。`Send`、`Retry`、`Steer` 在占用回合槽位之前就同步报错，错误里写明项目，也不回落到默认项目。
   - 未绑定：返回默认项目。
2. `Retry` 传入重新解析的工作目录，不再沿用旧热回合里等于 `DataRoot` 的值。审批用的目录和代理用的目录必须是同一个值。

**(c) 隔离应用私有区**

1. 私有区是 DataRoot 本身，以及其下除 `workspace/`、`cache/` 以外的全部内容：`auth/`、`chatgpt/`、`log/`、`session/`、`memory/`、`project/`、`settings.json`、`workspace.json` 和根目录的旧凭据文件。`cache/` 里没有凭据，按普通的工作区外路径处理。
2. 检查放在 `shouldAutoApprovePermission`（`desktop/service/permission_store.go:292`），先于已记住的规则。它只对 Ask 和 Auto 档生效，已解锁的 Full 档直接跳过：
   - 从命令和路径里取出候选路径，按空白、引号和 `= ; | & < > ( ) ,` 切分。问题 4 修好后，`Command` 和 `Paths` 也要查。
   - 展开 `~`、`$HOME`、`%APPDATA%`、`%USERPROFILE%`、`$env:APPDATA`、`$env:USERPROFILE`，不区分大小写。
   - 相对路径按工作目录解析；`Clean` 后，存在的路径再 `EvalSymlinks`。
3. 命中私有区时，Ask 和 Auto 档**每次都询问**，不提供「本会话」和「所有项目」的记住选项。卡片写明「代理要访问应用私有数据，里面可能有登录凭据」。
4. Ask 和 Auto 档另外复用 `isSensitiveLocalPath`（`desktop/service/workspace_file.go:270`）的其余规则，例如 `.env`、私钥、`.ssh/`，命中就询问。
5. `isSensitiveLocalPath` 的 `:305-311` 把 DataRoot 下任何位置的 `settings.json`、`models.json`、`providers.json` 都判为敏感。`workspace/` 要豁免这一条，否则默认项目里的 `.vscode/settings.json` 会被误拦，聊天里点链接也打不开。

这样也覆盖了把 DataRoot 或它的上级目录设为项目的情况。

**(d) Full 档首次启用要解锁（D3）**

规则：解锁前不能进入 Full；解锁后 Full 不再询问，也不再提示。解锁一次对这台电脑上的当前用户一直有效，不按会话或项目重复。

后端：

1. 解锁标记存进 `auth/permissions.json` 的加密载荷（`persistedPermissionRulesDoc`，`desktop/service/permission_store.go:42`），加一个可选字段，例如 `fullAccessUnlocked`。不要放 `settings.json`：它是明文，P8 还会同步到别的电脑。
2. **注意覆盖**：`saveSealedPermissionRules`（`:399`）每次只用规则列表整份重写文件，会把新字段抹掉。`recordGlobalAllowRule`（`:189`）和旧规则迁移（`:386`）都走它。要改成读出整份载荷、修改、再写回，读和写在同一把 `permWriteMu` 里完成。
3. 加一个解锁方法，`desktop/devapi/devapi.go` 和 `desktop/ui/bridge/events.ts` 同步接上。新的导出方法还要登记进 `scripts/audit_repo.go:111` 的 `allowedWailsMethods`，否则审计不过。落盘成功才算解锁；写失败就返回错误，仍为未解锁。
4. 未解锁时，后端拒绝切到 Full，返回可识别的错误码。写入档位的入口有五处：`Create`（`desktop/service/session.go:338`）、`SelectModel`（`:527`）、`Send`（`:576`）、`Steer`（`:722`）、`Retry`（`:845`）；另外还有设置里的默认权限（`DefaultPermission`）。只在前端拦不够。
5. 旧数据里已经是 Full 的会话和默认设置：保留原值，但 `effectivePermissionPolicy`（`:253`）在未解锁时按 Auto 执行。用户解锁后自动恢复为 Full。
6. 解锁标记读不出来（文件损坏、解密失败）时，按未解锁处理。

界面：

1. 三个触发点共用同一个弹窗：输入框工具栏的权限菜单（`ToolbarMenus.tsx:385-417`）、设置里的「默认权限策略」（`SessionsTab.tsx:345-362`）、发送时发现会话是 Full 但未解锁。
2. 弹窗要显眼：独立的模态窗口，红色警示样式，默认焦点在「取消」，Esc 等于取消，按回车不会误确认。勾选「我了解风险」后，「解锁 Full」才可点。
3. 正文建议：
   - 代理执行命令、读写任何文件都不再询问，包括项目外的文件和本应用保存的登录凭据。
   - 读到的内容会发给模型服务商，并保存在会话记录里。
   - 网页或 README 里的恶意文字，可能诱导代理做这些事。
   - 只有删除磁盘根目录、格式化、删库这类命令仍会询问。
   - 只需确认一次。
4. 取消后保持原来的档位。发送时触发的，取消后草稿不丢，也不发送。
5. 未解锁的 Full 会话，权限按钮显示「Auto（Full 未解锁）」，不能显示成 Full。
6. 文案进 `desktop/ui/locale/zh-CN.md` 和 `en-US.md`。

已接受的风险，写进交付说明：

- `master.key` 是加密包装过的，但包装用的材料只有用户 SID 和目录路径（`core/provider/secret.go:304-328`），两样都不是秘密。已用假数据实测：把 `master.key` 和一段密文复制到别处，再给出 SID 和原路径，一个独立小程序就还原了明文。
- 所以 Full 档下，代理能拿到 API key、ChatGPT 和 Grok 的登录令牌、MCP 的环境变量和请求头，也能伪造「永久允许」和解锁标记。Ryuji 知情，选择用首次解锁提示来承担。
- Ask 和 Auto 档仍靠 (c) 的检查保护这些文件。

### 3.4 副作用（写进交付说明）

- ACP 远端会话按工作目录匹配（`core/provider/acp/acp.go:299-318`）。升级后，旧的无项目 ACP 会话会各重建一次远端会话，重建时只带最近 64 KiB 历史。
- 以前代理写在 DataRoot 根目录的文件留在原处，不迁移。Ask 和 Auto 档再去读会触发询问。
- 升级后，原来设为 Full 的会话在用户解锁前按 Auto 执行。
- 清空应用数据目录会连同默认项目里的用户文件一起删除。

### 3.5 局限

这是审批层的字符串检查，不是沙箱。以下情况它拦不住：

- 代理运行自己写的脚本去读文件。
- ACP CLI 在自己的进程里直接读文件，不来申请审批。
- 命令以 DataRoot 的上级目录为目标递归读写，例如在 `%APPDATA%` 里全文搜索。

真正的隔离属于 P5 的 `core/sandbox`，`docs/layout_spec.md:175` 已经把封锁读取 `auth/` 列进去。在那之前，界面和文档都不要写成「已隔离」。

### 3.6 验收

| 用例 | 期望 | 测试 |
|---|---|---|
| 全新 DataRoot，未绑定项目发消息 | 工作目录是 `<DataRoot>/workspace/default`，目录存在且为空 | 7.2 `UnboundWorkingDir`，自行补上对具体路径的断言 |
| 两个未绑定会话，以及重启后再发 | 工作目录相同，已有文件还在 | 自行补 |
| 删除未绑定会话 | 默认项目里的文件还在 | 自行补 |
| 把整个 DataRoot 搬到另一个目录再打开 | 默认项目解析到新位置 | 自行补 |
| 在默认项目里，Ask 和 Auto 档各试 `type ..\..\auth\master.key` | 都询问，卡片没有记住选项 | 自行补 |
| Ask 和 Auto 档：`auth/master.key` 的绝对路径、`%APPDATA%\WittyCode\auth\master.key`、`$env:APPDATA\WittyCode\auth\master.key`，以及写 `session/` 下的文件 | 全部询问。测试里把 `APPDATA` 指到临时目录 | 自行补 |
| 已有「所有项目允许」的规则恰好匹配读 `master.key` 的命令 | 仍然询问 | 自行补 |
| 默认项目里读写 `.vscode/settings.json`，Auto 档 | 不因私有区规则询问；点聊天链接能预览 | 自行补 |
| 项目根为 DataRoot，Auto 档：`type auth\master.key`、`cat settings.json`、`type auth\master.key>x` | 询问 | 自行补 |
| 项目根为 DataRoot 的上级目录，用相对路径读 `auth\master.key` | 询问 | 自行补 |
| 普通项目，Auto 档：`go test ./...`、`git status` | 仍自动放行 | 自行补 |
| 未解锁时，从五个后端入口和默认设置分别切到 Full | 都返回未解锁的错误码，档位不变，模型 0 次调用 | 自行补表驱动测试 |
| 解锁后，Full 档读 `auth/master.key`、读项目里的 `.env`、`git reset --hard` | 全部放行，不弹卡片 | 自行补 |
| 解锁后，Full 档执行 `rm -rf /` | 仍询问（现有行为） | 已有，`service_test.go:2682-2691` |
| 解锁，再记住一条「所有项目允许」，然后重启 | 仍是已解锁，规则也在 | 自行补 |
| 记住规则后再解锁，然后重启 | 同上 | 自行补 |
| 旧会话和默认设置都是 Full，未解锁 | 按 Auto 判定；`session.json` 里的值不变；解锁后按 Full 判定 | 自行补 |
| `auth/permissions.json` 损坏 | 按未解锁处理，不覆盖原文件 | 自行补 |
| 弹窗：直接按回车、按 Esc、不勾选就点解锁 | 都不会解锁 | 手工验收并截图 |
| 项目目录被删后 `Send`、`Retry`、`Steer` | 三者都报明确错误，`runState` 不变，模型 0 次调用 | 自行补 |
| 旧热回合 `WorkingDir` 等于 DataRoot，执行 `Retry` | 模型收到默认项目的路径 | 自行补 |

`desktop/service/service_test.go:2162-2205`（M16）必须不改断言通过，它的 `workDirCaptureBackend` 可以复用。

**需要改的现有测试**：`desktop/service/service_test.go:2666` 和 `:2747` 直接切到 Full，要先调用解锁方法，断言不变。

需要同步 `docs/layout_spec.md`：

- 1.1 节标题和目录树：一级目录从 6 个变为 7 个，新增 `workspace/`；第 16 行的目录名清单也要加。
- 1.1 节第 32 行：`auth/permissions.json` 除规则外还存 Full 解锁标记。
- 1.2 节同步表：`workspace/` 为 Never Sync。
- 第 122 行最长路径：注明默认项目里的用户文件不计入。
- 2.2 节：`DataLocal` 的方法清单和保留的 `ProjectID`。

同时补 `core/core_test.go` 里的路径测试。

---

## 4. ACP 审批只看显示标题

### 4.1 现象（实测）

- 请求带着 `rawInput.command: "rm -rf src"`，传到审批层的内容只有 `Title: "Run cleanup script"`、`Detail: "execute"`，真实命令被丢掉。
- Auto 档会自动放行这些标题：`Run cleanup script`、`python -c "...rmtree"`、`find . -delete`、`git push origin main`、`git checkout -- .`、`powershell -EncodedCommand AAAA`、`Clear-Content src\main.go`、`npm publish`，以及空类型加空标题。
- `git clone https://…` 反而被误拦，`https:/` 里的 `s:/` 被当成了盘符（`core/safety/safety.go:76`）。
- 代理只提供 `allow_always` 选项时，普通批准也会选中它（`core/provider/acp/stream_decode.go:780-800`），代理以后可能不再询问。

### 4.2 协议依据

来源：<https://agentclientprotocol.com/protocol/v1/tool-calls>

- 审批请求里的 `toolCall`，除 `toolCallId` 外**全部可选**。所以必须按 ID 回填之前 `tool_call`、`tool_call_update` 里的信息。
- 更新消息里字段缺省或为 `null`，表示保持旧值。
- `rawInput` 是任意 JSON，没有统一字段名。
- 规范要求自动批准不应只依据 `title` 或选项名；命令和路径要完整显示；标题要标明是代理写的文字。

### 4.3 修法

**(a) 保留真实信息**

1. `acpPermissionParams`（`core/provider/acp/protocol.go:283`）解码 `rawInput`、`locations`、`content`、`name`；`acpSessionUpdateParams` 补上 `locations`。
2. 在 `runACPTurn` 内建一张按 `toolCallId` 索引、带锁的表。登记放在 `onNotify`（`:348`）里、`emitErr` 提前返回**之前**。`core/provider/jsonrpc.go:245-280` 按顺序同步处理通知，所以处理审批时表已更新。
3. 审批请求按字段覆盖表里的旧值，缺省和 `null` 不覆盖。
4. `provider.InteractionRequest`（`core/provider/provider.go:420`）加 `Command string` 和 `Paths []string`。

提取规则：

- 命令：`command`、`cmd`、`CommandLine`、`commandLine`；值可以是字符串或字符串数组，有 `args` 就拼上。
- 路径：`path`、`Path`、`file_path`、`filePath`、`target_file`、`locations[].path`，以及 diff 内容里的 `path`。
- `rawInput` 里的 `cwd`、`workingDirectory` 也放进 `Paths`，否则命令可能在工作区外执行而不被发现。
- 字段名要用真实 CLI 的样本核对。默认档案是 Antigravity、Devin、Factory（`core/provider/acp/acp.go:225-231`）。样本脱敏后存为测试数据。拿不到样本的，在交付说明里写「未核对」。

**(b) Auto 档的判断**

| 类型 | 有结构化信息 | 没有 |
|---|---|---|
| `execute` | 按真实命令走现有规则 | 询问 |
| `delete` | 询问 | 询问 |
| `edit`、`move` | 路径都在工作区内且不敏感才放行 | 询问 |
| `read` | 路径都在工作区内且不敏感才放行 | 询问 |
| `search`、`think`、`fetch` | 有路径则同 `read`；其余放行 | 放行 |
| `other`、`switch_mode`、空值、未知类型 | 询问 | 询问 |

补充规则：

- 灾难性命令检查同时看 `Command` 和 `Title`，任一命中就询问，所有档位都适用。
- 除灾难性命令外，Full 档一律放行。
- 规则键（`extractPermissionRuleKey`）只用 `Command` 生成。没有命令时返回空串，即不能记住。旧规则文件不用迁移，由真实命令生成的旧键仍然有效。

**(c) 自动放行只选一次性选项**

- 自动放行时显式返回 `allow_once` 对应的 `OptionID`。
- 选项里只有 `allow_always` 时，Ask 和 Auto 档改为询问，卡片写明「代理会记住这次允许」；Full 档直接选它。
- 选项没有 `kind` 时，再看 ID 和名称里有没有 `once`、`always`。都判断不出就沿用现有匹配。

**(d) 界面**

`InteractionEventDTO`（`desktop/service/session.go:210`）加 `command`、`paths`，经 `applyInteractionEvent`（`desktop/ui/bridge/streamReducer.ts:1300`）传到 `TranscriptCards.tsx`。卡片完整显示命令和路径，过长时可滚动，**不能截断**；标题标为「代理说明」。提不出命令时，显示原始 `rawInput` 并提示「代理没有给出可识别的命令」。

**(e) 规则补漏（`core/safety/safety.go`）**

- 盘符前一个字符是字母或数字时，不算盘符。`file:///D:/x` 仍要识别为 D 盘路径。
- Auto 档补充需要询问的命令：`-EncodedCommand`（含 `-enc`、`-e` 缩写）、`find … -delete`、`Clear-Content`、`git checkout -- …`、`git restore`、`npm publish`、`git push`。
- 不追求覆盖所有写法，完整的命令解析属于 P5。

### 4.4 验收

| 用例 | 期望 | 测试 |
|---|---|---|
| `rawInput.command` 与标题不同 | 审批层拿到真实命令 | 7.4 |
| 先发带 `rawInput` 的 `tool_call`，再发只有 `toolCallId` 的审批 | 审批层拿到同一命令 | 自行补，走 `runACPTurn` 完整流程 |
| `tool_call_update` 改了命令，审批只带 ID | 用更新后的命令 | 自行补 |
| 标题 `go test`、命令 `rm -rf src`，Auto 档 | 询问 | 自行补 |
| 标题 `rm -rf /`、命令 `ls`，Full 档 | 询问 | 自行补 |
| 4.1 列出的每个命令，放进 `Command`，Auto 档 | 全部询问 | 自行补表驱动测试 |
| `git clone https://github.com/a/b`、`go test ./...`、`git status`，Auto 档 | 放行 | 同上 |
| `rawInput.cwd` 在工作区外 | 询问 | 自行补 |
| 只有 `allow_always` 选项，Auto 档 | 询问，不回复 `allow_always` | 自行补 |
| 没有命令时选「所有项目允许」 | 不写入任何规则 | 自行补 |
| 前端审批卡 | 命令完整显示，标题标为代理说明 | `bridge.test.mjs` 加映射测试，再加手工截图 |

**需要改的现有测试**：`desktop/service/service_test.go:2505-2724` 把命令写在 `Title`，改为写进 `Command`，断言语义不变。`:712`、`core/provider/acp/acp_test.go:128-137`、`:1117`、`core/session/session_test.go:453` 也构造了这个结构，要逐个核对。

---

## 5. 半截回答当成完成

### 5.1 现象（实测）

| 流内容 | 当前返回 | 应当 |
|---|---|---|
| Responses：只有部分正文就断开 | 成功，`StopReason: "eof"` | 报错 |
| Responses：空流 | 成功 | 报错 |
| Chat：有正文，没有 `finish_reason` 也没有 `[DONE]` | 成功 | 报错 |
| Gemini：有正文，没有 `finishReason` | 成功 | 报错 |
| Chat：只有 `[DONE]`，或只有 `finish_reason` | 成功 | 成功（不能改坏） |
| Gemini：`finishReason: "STOP"` | 成功 | 成功（不能改坏） |
| Gemini：只有 `promptFeedback.blockReason` | 空回答，成功 | 成功，但标为「内容被过滤」，不能报断网 |

另外，达到输出上限（Responses 的 `max_output_tokens`、Chat 的 `length`、Gemini 的 `MAX_TOKENS`）也显示为普通完成，用户看不出回答被截断。

### 5.2 位置

`core/provider/wire/responses.go:276-289`、`core/provider/wire/chat.go:252-265`、`core/provider/wire/gemini.go:268-286`。会话层提交在 `core/session/turn.go:892-1010`。

### 5.3 修法

**(a) 解码器区分正常结束与断流。** 每个解码器记一个 `terminal` 标志：

- Responses：`response.completed`、`response.incomplete`、`response.failed` 或 `[DONE]`。
- Chat：任一非空 `finish_reason` 或 `[DONE]`。
- Gemini：非空 `finishReason`、`promptFeedback.blockReason` 或 `[DONE]`。

EOF 时没有这个标志，就返回 `provider.NetworkError(providerName, em.Started(), io.ErrUnexpectedEOF)`。Gemini 要先封好未关闭的思考块再返回，避免丢掉已收到的内容。之后走现有失败路径：保留部分文本，显示错误卡，可以重试。

**(b) 判断只放在 `core/provider/wire`。** 会话层**不能**把空 `StopReason` 当错误。大量现有测试和 ACP 后端发的 `DataFinished` 不带原因。

**(c) 把「没说完」的原因带到界面。**

- 归一成四个值：`max_output`、`content_filter`、`refusal`、`other`；正常结束为空。
- `TurnRecord`（`core/capsule/capsule.go:174`）、`WindowTurn`（同文件 `:258`）、`TurnDonePayload`（`core/session/stream.go:46`）各加一个 `omitempty` 可选字段。旧记录没有它，按正常处理。
- 转换函数要一起改：`turnToWindowTurn`（`core/capsule/window.go:450`）、`hotCacheToWindowTurn`（`core/session/hot_cache.go:383`）。前端改 `streamReducer.ts` 的 `SESSION_TURN_DONE` 分支和 `windowHydrator.ts`。
- 这类回合仍按完成提交，消息下方显示「回答因输出上限被截断」等文字，重开会话后仍在。

**(d) 压缩摘要不接受半截结果。** `core/session/switch.go:614-651` 的 `emit` 要处理 `DataFinished`。达到输出上限时，不把结果当完整摘要写入，保留原上下文并返回错误。断流经 (a) 变成错误后，现有代码会原样上抛，不会覆盖上下文，补一个测试锁住即可。

### 5.4 风险

个别自建的 OpenAI 兼容服务可能既不发 `finish_reason` 也不发 `[DONE]`。修好后，这类服务的完整回答会显示为错误，文本仍保留。目前没有发现真实例子，不要为此提前加开关，在交付说明里提一句。

### 5.5 验收

| 用例 | 期望 | 测试 |
|---|---|---|
| 5.1 全表 | 与「应当」列一致 | 7.3 |
| 断流走完整会话 | 部分文本在 `hot_cache.json`；分片没有新记录；`Retry` 成功后只有一个回合 | 自行补 |
| `length`、`max_output_tokens`、`MAX_TOKENS` | 已提交；原因字段为 `max_output`；重开后仍在 | 自行补 |
| 没有该字段的旧分片 | 正常读取，不显示提示 | 自行补 |
| 压缩时断流或达到上限 | 返回错误，`current_context.jsonl` 字节不变 | 自行补 |
| 现有测试 | `core/provider`、`core/session` 不因空 `StopReason` 失败 | 已有 |

**手工验收**：回答途中断网，应看到部分文本、错误卡和重试按钮；重试后只留一份回答。

---

## 6. 总验收

### 6.1 门禁

```powershell
$env:PATH = "C:\Users\Ryuji\go\go1.27.5\bin;$env:PATH"
$env:CGO_ENABLED = '0'
$env:WITTYCODE_OFFLINE = '1'
powershell -ExecutionPolicy Bypass -File scripts/verify_gates.ps1
```

七道必须全绿：gofmt、go vet、注释与依赖审计、`temp/` 冻结检查、前端类型检查与测试、Go 测试、六平台交叉编译。

开发中只跑相关包：

```powershell
go test -count=1 ./core/session ./core/capsule ./core/provider/... ./core/safety ./desktop/service
cd desktop/ui
npx tsc --noEmit
node --import ./bridge/test-loader.mjs --test bridge/bridge.test.mjs
```

### 6.2 完成的判据

- [ ] 第 7 节的测试已入库，修复前失败、修复后通过，两次输出都附上。
- [ ] 各节标「自行补」的用例都已补齐；没做的逐条写明原因。
- [ ] 除本文点名的测试外，没有修改或删除现有断言。
- [ ] 界面改动（错误卡、审批卡、截断提示、引导退回输入框、默认项目标签、Full 解锁弹窗）在真实窗口里看过，附截图。
- [ ] 旧数据可用：旧 `hot_cache.json`、旧分片、旧 `auth/permissions.json`。
- [ ] 文档已同步：`docs/HANDOFF.md`、`docs/session_design.md`（74 行的「无损接棒」改为实际行为）、`docs/provider_design.md`、`docs/layout_spec.md`。
- [ ] 交付说明写清：3.3 (d) 里已接受的风险、哪些没有验证、有什么副作用。

「旧数据兼容」指能读旧文件，与 `docs/guideline.md` 的「Zero Backward-Compat Shims」不冲突。不要保留旧 API 或转发层。

### 6.3 已做过的原型验证

在仓库外用临时补丁试过两处，没有改动仓库：

- 1.4 (a) 图片去重：`LargeImages` 通过；旧 `hot_cache.json` 带 2 张图的能恢复，带 4 张图的仍超限（17,600,818 字节），必须做 1.4 (d) 的降级。
- 5.3 (a) 断流判断：7.3 全部通过。
- 两个补丁同时生效时，`./core/...` 和 `./desktop/service` 的现有测试全部通过。

另外实测过 3.3 (d) 的主密钥还原：在临时目录用假数据做，没有接触真实凭据，做完已删除。

其余修法没有做原型。

### 6.4 本文没有验证的部分

- 没有连接真实 ACP CLI，`rawInput` 字段名来自仓库现有代码和协议文档。
- 没有启动桌面窗口。前端结论来自 reducer 测试和读代码。
- 「项目路径失效时回落到 DataRoot」来自读代码，没有单独实测。
- 2.3 后端第 5 条的两个时间窗口来自读代码，没有复现。
- 默认项目、私有区检查、Full 解锁和引导退回输入框是设计，没有做原型。

---

## 7. 可以直接使用的验收测试

放进指定文件末尾。这些测试已经在 `baa1314` 上编译并运行过，**当前全部失败**，失败原因就是对应的缺陷。

### 7.1 `core/session/session_test.go`

需要的 import 补上 `encoding/base64`、`encoding/json`、`os`（已有的不重复）。

```go
// newIntegritySession opens a session backed by fb inside an isolated data root.
// newIntegritySession 在隔离数据目录中创建由 fb 驱动的会话。
func newIntegritySession(t *testing.T, fb *fakeStreamBackend) (*core.DataLocal, *Session) {
	t.Helper()
	dl, err := core.NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	sw := provider.NewSwitcher()
	sw.RegisterStream("gpt", fb)
	mgr, err := NewManager(ManagerConfig{Local: dl, Switcher: sw})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	sess, err := mgr.Create(context.Background(), CreateOptions{Title: "Integrity", ModelID: "gpt:gpt-5"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return dl, sess
}

// integrityImage builds an n-byte image part carrying both Data and DataURL, as attachment_prep does.
// integrityImage 按 attachment_prep 的方式构造同时带 Data 与 DataURL 的 n 字节图片分片。
func integrityImage(n int) provider.Part {
	raw := make([]byte, n)
	for i := range raw {
		raw[i] = byte(i*7 + i>>8)
	}
	return provider.Part{Kind: provider.PartImage, Image: &provider.ImagePart{
		MimeType: "image/png",
		Data:     raw,
		DataURL:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}}
}

// TestIntegrityLargeImages verifies two 3.3 MB images commit and leave the session usable.
// TestIntegrityLargeImages 验证两张 3.3 MB 图片可以落盘，且会话随后仍可用。
func TestIntegrityLargeImages(t *testing.T) {
	fb := &fakeStreamBackend{}
	_, sess := newIntegritySession(t, fb)
	err := sess.Send(context.Background(), SendRequest{
		Parts:          []provider.Part{{Kind: provider.PartText, Text: "look"}, integrityImage(3_300_000), integrityImage(3_300_000)},
		HasAttachments: true,
	}, nil)
	if err != nil {
		t.Errorf("image turn: %v", err)
	}
	if err := sess.Send(context.Background(), SendRequest{Text: "next"}, nil); err != nil {
		t.Errorf("follow-up turn: %v", err)
	}
	if got := fb.count(); got != 2 {
		t.Errorf("model calls = %d, want 2", got)
	}
}

// TestIntegrityEscapedOutput verifies output that expands during JSON encoding never blocks later turns.
// TestIntegrityEscapedOutput 验证 JSON 编码后膨胀的输出不会阻塞后续回合。
func TestIntegrityEscapedOutput(t *testing.T) {
	fb := &fakeStreamBackend{}
	fb.onStream = func(_ context.Context, _ provider.Request, emit provider.EmitFunc) error {
		text := "ok"
		if fb.count() == 1 {
			text = strings.Repeat("<", 3*1024*1024)
		}
		_ = emit(provider.ModelData{Kind: provider.DataStarted})
		if err := emit(provider.ModelData{Kind: provider.DataTextDelta, Text: text}); err != nil {
			return err
		}
		return emit(provider.ModelData{Kind: provider.DataFinished})
	}
	_, sess := newIntegritySession(t, fb)
	// The first turn may legitimately end with a truncation error.
	_ = sess.Send(context.Background(), SendRequest{Text: "html"}, nil)
	if err := sess.Send(context.Background(), SendRequest{Text: "next"}, nil); err != nil {
		t.Errorf("follow-up turn: %v", err)
	}
	if got := fb.count(); got != 2 {
		t.Errorf("model calls = %d, want 2", got)
	}
}

// TestIntegrityLegacyOversizedHotCache verifies sessions already stuck on disk recover and keep the user's text.
// TestIntegrityLegacyOversizedHotCache 验证磁盘上已卡死的旧会话可以恢复，并保留用户文字。
func TestIntegrityLegacyOversizedHotCache(t *testing.T) {
	for _, images := range []int{2, 4} {
		fb := &fakeStreamBackend{}
		var sawLegacy bool
		fb.onStream = func(_ context.Context, req provider.Request, emit provider.EmitFunc) error {
			for _, m := range req.Messages {
				for _, p := range m.Parts {
					sawLegacy = sawLegacy || strings.Contains(p.Text, "legacy question")
				}
			}
			_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
			return emit(provider.ModelData{Kind: provider.DataFinished})
		}
		dl, sess := newIntegritySession(t, fb)
		parts := []map[string]any{{"Kind": "text", "Text": "legacy question"}}
		for range images {
			img := integrityImage(3_300_000).Image
			parts = append(parts, map[string]any{"Kind": "image", "Image": map[string]any{
				"DataURL": img.DataURL, "MimeType": img.MimeType, "Data": img.Data,
			}})
		}
		raw, err := json.Marshal(map[string]any{
			"turnSeq": 1, "status": "error", "errorText": "too large", "modelId": "gpt:gpt-5",
			"text": "legacy question", "userParts": parts, "hasAttachments": true, "createdAt": 1, "updatedAt": 1,
		})
		if err != nil {
			t.Fatalf("marshal legacy hot cache: %v", err)
		}
		path, err := dl.SessionHotCache(sess.ID())
		if err != nil {
			t.Fatalf("SessionHotCache: %v", err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatalf("write legacy hot cache: %v", err)
		}
		if err := sess.Send(context.Background(), SendRequest{Text: "after upgrade"}, nil); err != nil {
			t.Errorf("images=%d: %v", images, err)
		}
		if !sawLegacy {
			t.Errorf("images=%d: legacy user text did not reach the model", images)
		}
	}
}

// TestIntegrityOversizedMessage verifies an unsendable message is rejected before the model call without side effects.
// TestIntegrityOversizedMessage 验证超限消息在调用模型前被拒绝，且没有副作用。
func TestIntegrityOversizedMessage(t *testing.T) {
	fb := &fakeStreamBackend{}
	dl, sess := newIntegritySession(t, fb)
	parts := []provider.Part{{Kind: provider.PartText, Text: "too big"}}
	for range 4 {
		parts = append(parts, integrityImage(4_000_000))
	}
	if err := sess.Send(context.Background(), SendRequest{Parts: parts, HasAttachments: true}, nil); err == nil {
		t.Error("oversized message was accepted")
	}
	if got := fb.count(); got != 0 {
		t.Errorf("model calls = %d, want 0", got)
	}
	path, err := dl.SessionHotCache(sess.ID())
	if err != nil {
		t.Fatalf("SessionHotCache: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("hot_cache.json must not exist, stat err = %v", err)
	}
	if err := sess.Send(context.Background(), SendRequest{Text: "next"}, nil); err != nil {
		t.Errorf("follow-up turn: %v", err)
	}
}
```

### 7.2 `desktop/service/service_test.go`

需要的 import 补上 `errors`。

```go
// steerRelayBackend holds turn 1 inside a tool call, then fails or yields, and records each turn's user text.
// steerRelayBackend 让第 1 轮停在工具调用中，随后报错或让位，并记录每轮收到的用户文本。
type steerRelayBackend struct {
	mu       sync.Mutex
	texts    []string
	started  chan struct{}
	release  chan struct{}
	firstErr error
}

// Models returns the synthetic steerrelay:m1 model.
// Models 返回模拟模型 steerrelay:m1。
func (b *steerRelayBackend) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "steerrelay:m1", Caps: provider.Capabilities{ContextWindow: 128000}}}, nil
}

// Stream records the latest user text and drives the turn 1 scenario.
// Stream 记录最新用户文本，并驱动第 1 轮场景。
func (b *steerRelayBackend) Stream(ctx context.Context, req provider.Request, emit provider.EmitFunc) error {
	text := ""
	for _, m := range req.Messages {
		if m.Role != provider.RoleUser {
			continue
		}
		text = ""
		for _, p := range m.Parts {
			text += p.Text
		}
	}
	b.mu.Lock()
	b.texts = append(b.texts, text)
	turn := len(b.texts)
	b.mu.Unlock()
	_ = emit(provider.ModelData{Kind: provider.DataStarted})
	if turn > 1 {
		_ = emit(provider.ModelData{Kind: provider.DataTextDelta, Text: "ok"})
		return emit(provider.ModelData{Kind: provider.DataFinished})
	}
	_ = emit(provider.ModelData{Kind: provider.DataToolCallBegun, ToolCall: &provider.ToolCall{ID: "t1", Name: "x"}})
	close(b.started)
	<-b.release
	if b.firstErr != nil {
		return b.firstErr
	}
	_ = emit(provider.ModelData{Kind: provider.DataToolCallDone, ToolCall: &provider.ToolCall{ID: "t1", Name: "x", Arguments: "{}"}})
	<-ctx.Done()
	return ctx.Err()
}

// runSteerRelay queues steers during turn 1 and returns the user texts the model received.
// runSteerRelay 在第 1 轮期间排队引导，并返回模型实际收到的用户文本。
func runSteerRelay(t *testing.T, firstErr error, steers ...string) []string {
	t.Helper()
	b, _, _, _, _ := newTestBundle(t)
	backend := &steerRelayBackend{started: make(chan struct{}), release: make(chan struct{}), firstErr: firstErr}
	b.Session.switcher.RegisterStream("steerrelay", backend)
	ctx := context.Background()
	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "Steer", ModelID: "steerrelay:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := created.Catalog.SessionID
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: sid, Text: "turn"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	<-backend.started
	for _, text := range steers {
		if ack, err := b.Session.Steer(ctx, SendTurnReq{SessionID: sid, Text: text}); err != nil || !ack.Accepted {
			t.Fatalf("Steer(%q) = %+v, %v", text, ack, err)
		}
	}
	close(backend.release)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		backend.mu.Lock()
		done := len(backend.texts) > len(steers)
		backend.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Leave a short window so a duplicated delivery is caught too.
	time.Sleep(100 * time.Millisecond)
	backend.mu.Lock()
	defer backend.mu.Unlock()
	return append([]string(nil), backend.texts...)
}

// TestIntegritySteerSurvivesTurnError verifies an accepted steer still runs after the active turn fails.
// TestIntegritySteerSurvivesTurnError 验证当前回合失败后，已接收的引导仍会执行。
func TestIntegritySteerSurvivesTurnError(t *testing.T) {
	got := runSteerRelay(t, errors.New("read tcp: connection reset by peer"), "steer-1")
	if want := []string{"turn", "steer-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("model received %q, want %q", got, want)
	}
}

// TestIntegritySteersKeepOrder verifies every accepted steer is delivered once and in order.
// TestIntegritySteersKeepOrder 验证每条已接收的引导都按顺序送达一次。
func TestIntegritySteersKeepOrder(t *testing.T) {
	got := runSteerRelay(t, nil, "steer-1", "steer-2")
	if want := []string{"turn", "steer-1", "steer-2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("model received %q, want %q", got, want)
	}
}

// TestIntegrityUnboundWorkingDir verifies unbound sessions run in a fresh default project instead of DataRoot.
// TestIntegrityUnboundWorkingDir 验证未绑定项目的会话运行在全新的默认项目目录，而不是 DataRoot。
func TestIntegrityUnboundWorkingDir(t *testing.T) {
	b, dl, _, _, _ := newTestBundle(t)
	seen := make(chan string, 1)
	b.Session.switcher.RegisterStream("workcheck", &workDirCaptureBackend{onReq: func(wd string) {
		select {
		case seen <- wd:
		default:
		}
	}})
	ctx := context.Background()
	created, err := b.Session.Create(ctx, CreateSessionReq{Title: "Unbound", ModelID: "workcheck:m1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := b.Session.Send(ctx, SendTurnReq{SessionID: created.Catalog.SessionID, Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case wd := <-seen:
		if strings.EqualFold(filepath.Clean(wd), filepath.Clean(dl.Root())) {
			t.Fatal("working directory is DataRoot")
		}
		entries, err := os.ReadDir(wd)
		if err != nil || len(entries) != 0 {
			t.Errorf("working directory must exist and be empty: entries=%d err=%v", len(entries), err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("model was not called")
	}
}
```

### 7.3 `core/provider/wire/wire_test.go`

```go
// TestIntegrityStreamTermination verifies only streams with an explicit terminal signal finish successfully.
// TestIntegrityStreamTermination 验证只有带明确结束标志的流才算成功完成。
func TestIntegrityStreamTermination(t *testing.T) {
	type decoder func(context.Context, *SSEReader, string, string, provider.EmitFunc) error
	cases := []struct {
		name    string
		decode  decoder
		body    string
		wantErr bool
	}{
		{"responses cut", DecodeResponsesSSE, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m\",\"delta\":\"half\"}\n\n", true},
		{"responses empty", DecodeResponsesSSE, "", true},
		{"responses completed", DecodeResponsesSSE, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\"}}\n\n", false},
		{"chat cut", DecodeChatSSE, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n", true},
		{"chat done only", DecodeChatSSE, "data: {\"choices\":[{\"delta\":{\"content\":\"full\"}}]}\n\ndata: [DONE]\n\n", false},
		{"chat finish only", DecodeChatSSE, "data: {\"choices\":[{\"delta\":{\"content\":\"full\"},\"finish_reason\":\"stop\"}]}\n\n", false},
		{"gemini cut", DecodeGeminiSSE, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"half\"}]}}]}\n\n", true},
		{"gemini stop", DecodeGeminiSSE, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"full\"}]},\"finishReason\":\"STOP\"}]}\n\n", false},
		{"gemini blocked", DecodeGeminiSSE, "data: {\"promptFeedback\":{\"blockReason\":\"SAFETY\"}}\n\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader := NewSSEReader(strings.NewReader(tc.body), 0)
			err := tc.decode(context.Background(), reader, "p", "o", func(provider.ModelData) error { return nil })
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
```

### 7.4 `core/provider/acp/acp_test.go`

```go
// TestIntegrityPermissionKeepsRealCommand verifies the approval layer receives rawInput.command, not just the title.
// TestIntegrityPermissionKeepsRealCommand 验证审批层能拿到 rawInput.command，而不只是标题。
func TestIntegrityPermissionKeepsRealCommand(t *testing.T) {
	params := json.RawMessage(`{"sessionId":"s","toolCall":{"toolCallId":"c1","title":"Run cleanup script","kind":"execute","rawInput":{"command":"rm -rf src"}},"options":[{"optionId":"a","name":"Allow","kind":"allow_once"}]}`)
	var seen provider.InteractionRequest
	_, err := handleACPReverseRequest(context.Background(), "session/request_permission", params,
		func(_ context.Context, ir provider.InteractionRequest) (provider.InteractionDecision, error) {
			seen = ir
			return provider.InteractionDecision{Action: provider.ActionDeny}, nil
		})
	if err != nil {
		t.Fatalf("handleACPReverseRequest: %v", err)
	}
	raw, err := json.Marshal(seen)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), "rm -rf src") {
		t.Errorf("real command was dropped: %s", raw)
	}
}
```

如果给 `handleACPReverseRequest` 加了参数（例如工具调用表），同步改这里的调用。`Command` 字段加好后，把最后的断言改成 `seen.Command == "rm -rf src"`。

### 7.5 `desktop/ui/bridge/bridge.test.mjs`

放进 `describe("bridge/mappers", …)` 里。

```js
  it("keeps a queued Steer after the error card and restores the failed turn's attachment flag", () => {
    const sid = "sess-steer-error";
    let sessions = [
      {
        id: sid,
        title: "Steer Error",
        projectId: "",
        projectName: "",
        model: "gpt:gpt-5",
        mode: "standard",
        runState: "working",
        updatedAgo: "now",
        contextPercent: 0,
        contextUsedTokens: 0,
        contextWindowTokens: 128000,
        contextTokensLabel: "0%",
        lastTps: 0,
        speed: { tokensPerSecond: 0, outputTokens: 0, modelSeconds: 0, firstTokenSeconds: 0, generationTokensPerSecond: 0 },
        usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: null, byModel: {}, modelDetails: {} },
        messages: [
          { id: "u1", role: "user", timestamp: "01:40", content: "Run checks", deliveryState: "delivered", attachments: [{ name: "a.png" }] },
        ],
        changes: [],
        plan: [],
        todos: [],
        openTabs: [],
      },
    ];
    const apply = (kind, seq, payload) => {
      sessions = applyDataWittyFrame(sessions, { sid, seq, kind, ts: "2026-12-20T01:40:01Z", payload }, "./image/iris_closeup.png");
    };
    apply(WITTY_KIND.SESSION_TURN_START, 1, { modelId: "gpt:gpt-5", clientMessageId: "u1" });
    apply(WITTY_KIND.MODEL_STARTED, 2, {});
    apply(WITTY_KIND.MODEL_TEXT_DELTA, 3, { Text: "partial" });
    sessions = [
      {
        ...sessions[0],
        messages: [
          ...sessions[0].messages,
          { id: "u2", role: "user", timestamp: "01:41", content: "steer", deliveryState: "sending", steeringPending: true },
        ],
      },
    ];

    apply(WITTY_KIND.SYSTEM_ERROR, 4, { message: "connection reset" });
    const afterError = sessions[0].messages;
    assert.equal(afterError.length, 4);
    assert.equal(afterError[2].specialCard?.kind, "error", "error card must sit above the queued steer");
    assert.equal(afterError[2].specialCard?.hasAttachments, true, "attachments belong to the failed turn, not the steer");
    assert.equal(afterError[3].id, "u2");
    assert.equal(afterError[3].steeringPending, true);

    apply(WITTY_KIND.SESSION_TURN_START, 5, { modelId: "gpt:gpt-5", clientMessageId: "u2" });
    apply(WITTY_KIND.MODEL_STARTED, 6, {});
    apply(WITTY_KIND.MODEL_TEXT_DELTA, 7, { Text: "second" });
    const afterSteer = sessions[0].messages;
    assert.equal(afterSteer[2].specialCard?.pendingTurn, false, "a committed failed turn is no longer retryable");
    assert.equal(afterSteer[3].deliveryState, "delivered");
    assert.equal(afterSteer[4].content, "second");
  });
```
