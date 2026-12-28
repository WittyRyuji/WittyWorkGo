# P4.1 修复与验收报告 · 基线 `b63a045`

> **历史验收记录 · 2026-12-27**。本轮以 `b63a045` 为基线，对照[当时的修复计划](p41_fix_plan_015ec9f.md)。行号及结论按该次修复保留。当前版本以[四批收尾报告](p41_final_fix_report.md)和 [P4.1 规范](harness_p41_prompt.md) 为准。

**本轮复核发现的 5 个 P1、2 个 P2 均已修复并通过离线复验。** 全部 7 项仓库门禁及 Windows 桌面构建通过。原生窗口交互与 L3 实网行为仍待验证。下表沿用本轮复核的编号，另列上一轮对应项，避免混用两轮编号。

## 1. 修复前后对照

| 本轮 | 上一轮对应项 | `b63a045` 上复现的行为 | 修复及实测结果 |
|---|---|---|---|
| P1-1 | P1-5 模型选择 | 下拉选择 m2，显式发往 m2、m3，下一条省略模型又回到 m2。 | 显式请求记录选择版本，通过执行校验后才消费旧选择。最终两条都到 m3，界面、会话头和实际目标一致。若 m2 已排队、随后选择 m3，则排队消息仍到 m2，下一条到 m3，保留 32k 窗口。 |
| P1-2 | P1-2 附件复用 | T1 发送附件 A，T2 发送 70,000 字节，T3 恢复失败后新会话前言已丢弃 A。T4 再附 A 时只发复用标签。 | 按远端会话记录已投递的正文摘要。新建时只登记前言实际保留的完整附件块和本轮发出的正文。五轮收到的 A 正文次数为 `1 / 0 / 0 / 1 / 0`。另测前言保留 A 时，下一轮只发引用。 |
| P1-3 | P1-3 ACP 预算 | 无可恢复的远端映射，26,000 字节新规则和 161,000 字节输入预检通过，执行时重复计入规则而超出 163,840 字节。 | 预检与出队执行共用同一估算逻辑。只有新建可用时，规则只出现在前言一次，第二轮正式请求成功。有恢复可能时，分别取两条路径的最大 token 和字节数。实际分支在 `session/prompt` 前再校验。普通发送在执行期超限时仅退回一次并携带原 `ClientMessageID`。 |
| P1-4 | P1-4 重试验真 | 失败回合的附件缓存被改写，恢复又失败。重试仍向缺少正文的新会话提交引用，导致待重试回合丢失。 | 只有目标会话确有正文时才允许复用。需要补发且无法验真时，停止在 `session/prompt` 之前，保留待重试回合，清除失效映射。恢复正确缓存后，重试成功且正文只出现一次。 |
| P1-5 | P1-6 PDF | 两份 PDF 末页仅十六进制字符串不同，提取结果都只剩第一页，摘要相同。 | 明文和 Flate 压缩流均可提取 `<…> Tj` 和混合 `TJ` 数组。末页 `LAST_PAGE_A`、`LAST_PAGE_B` 得到不同摘要。带 BOM 的 UTF-16 中文可读。混合文档中遇到无法可靠解码的十六进制字符串时，保留可读内容并标记 `partial`。 |
| P2-1 | P2-3 窗口优先级 | 同一模型配置为 128k、会话指定 32k。显式传模型绕过 32k，省略时却要求确认。 | 同一模型优先使用会话窗口。两种发送方式输入 2 万个汉字都按 `32,000 × 85% = 27,200` 要求确认，正式请求数为 0。发送短消息后仍保留 32k。 |
| P2-2 | P2-2 旧热缓存 | 旧版部分提取文件只有待提交的 `NextFileID=2`，没有附件引用表。重启重试后下一份附件重用了 1。 | 保留附件重试时继承待提交计数的下界。下一份完整文件编号为 2，移除附件重试时为 1。两种路径都只登记新完整文件，部分提取文档不进入全文复用表。 |

## 2. 证据与复现

先在基线代码上加入反例，确认六个 Go 场景和 PDF 断言失败，再用相同输入验证修复。另加排队期间改选模型、前言保留正文两个对照。以下测试使用临时数据目录、本地 HTTP 假上游和模拟 ACP 子进程。

| 位置 | 验证项及用例 |
|---|---|
| [会话与实际请求](../tests/harness_p41_test.go#L2767) | P1-1 · `RegressionExplicitTargetConsumesOlderSelection`、`RegressionQueuedTargetKeepsNewerSelection`。P2-1 · `RegressionSameModelWindowOverride` |
| [旧热回合重启](../tests/harness_p41_test.go#L3422) | P2-2 · `RegressionLegacyPartialRetry`。以临时热缓存模拟 `015ec9f` 缺少引用表的记录，关闭并重开服务验证两条重试路径 |
| [ACP 实际出站内容](../tests/harness_p41_test.go#L3826) | P1-2 · `RegressionResumeAfterNewNeedsBody`、`RegressionResumeKeepsPreambleBody`。P1-3 · `RegressionFreshOnlyBudget`。P1-4 · `RegressionRetryFreshNeedsVerifiedBody` |
| [ACP 映射落盘](../core/provider/acp/acp_test.go#L1042) · [错误事件](../desktop/service/service_test.go#L3984) | `TestACPPromptHistoryAndRemoteSessionMapping` 校验重启后的正文摘要。`TestInitialOversizeErrorKeepsClientID` 校验错误次数和消息编号 |
| [Bridge 附件测试](../desktop/ui/bridge/bridge.test.mjs#L3078) | P1-5 · 在 `decodes GB18030 preview…` 测试内增加两种流和五类样本的断言。Bridge 测试总数仍为 40 |

在仓库根目录用 PowerShell 复现定向验证，需预装 Go 模块和前端依赖。

```powershell
$env:CGO_ENABLED = '0'
$env:WITTYCODE_OFFLINE = '1'
$env:GOPROXY = 'off'
$env:npm_config_offline = 'true'
go test -mod=readonly -count=1 -run '^TestP41ThirdReviewBatch[134]/^Regression' -v ./tests
go test -mod=readonly -count=1 -run '^TestInitialOversizeErrorKeepsClientID$|^TestACPPromptHistoryAndRemoteSessionMapping$' ./desktop/service ./core/provider/acp
Push-Location desktop/ui
try {
    node --import ./bridge/test-loader.mjs --test --test-name-pattern='decodes GB18030 preview' bridge/bridge.test.mjs
} finally {
    Pop-Location
}
```

## 3. 验收结果

| 检查 | 结果 |
|---|---|
| L1 包内测试与 Bridge | 通过。TypeScript 严格检查、Bridge 40/40，服务错误事件和远端缓存重启均通过 |
| L2 假上游 | 通过。8 个定向 Go 子测试全部通过。全量测试包含上一轮的预算边界、切换与压缩、附件重建、九字段接口、四条 HTTP 线路前缀及规则裁剪回归 |
| [完整门禁](../scripts/verify_gates.ps1) | 7/7 通过。含 gofmt、go vet、AST 与依赖边界审计、冻结目录检查、前端检查、`go test -cover -count=1 ./...`（20 个包返回 `ok`）及 Windows、macOS、Linux 的 amd64 和 arm64 交叉编译 |
| [桌面构建](../scripts/build_desktop.ps1) | 默认执行完整门禁后，Vite 打包、桌面标签 vet 和 Windows amd64 原生构建均通过。Vite 提示部分压缩后分块超过 500 kB，未调整打包策略 |
| 原生窗口与 L3 | 未验证真实窗口中的弹窗、草稿恢复和重启交互。未连接真实 ACP CLI 或付费模型，未测上游缓存命中率 |
| 最终审查 | 已对照修复界限、回归断言和门禁结果完成一次正式审查。重点核对了模型选择顺序、实际发送分支、失败重试及旧数据兼容性，未发现阻塞本次提交的问题 |

**构建溯源。** 本报告随修复一起提交。提交前验收产物为 `%TEMP%\wittyworkgo-p41-afaf9a6b-1b78-4942-81fb-c24db1c9b124.exe`，30,754,816 字节，SHA-256 为 `CE78D703B79A424745BEC865BEA9CFF30F37DCF190544C1E7FDC794CA0BB5DA6`。`go version -m` 显示基线 `b63a045`、`vcs.modified=true`，对应提交前工作区。可用 `git log -1 --diff-filter=A --format=%H -- docs/p41_fix_report_b63a045.md` 查得本次修复提交。构建产物与日志均不入库。

## 4. 修复界限与剩余风险

- [模型与预算](../core/session/switch.go)及[桌面入口](../desktop/service/session.go)沿用原有请求与队列。保留 85% 默认值、160 KiB 新增文本限制、强制发送和物理硬上限。未改公开 `RunAgent` 签名、`provider.Request` 九字段、HTTP 线路、Wails 接口或 P4.2 功能。
- [ACP 组装](../core/provider/acp/protocol.go)通过可选的 `AgentTurnOptions.HistoryDigests` 关联文件编号与完整摘要。[本机映射缓存](../core/provider/acp/acp.go)新增可选 `visibleBodies`，只持久化已投递摘要，不存正文。旧映射缺少证据时，首次再次引用可能补发一次正文。远端自行压缩或遗忘上下文的行为无法由本地投递记录保证。
- [重试](../core/session/turn.go)兼容旧热缓存，不改会话头格式、已有历史和冷分片，不批量迁移。未改真实用户数据、`temp/`、依赖或用户已有的 `.gitignore`。
- [PDF 提取](../desktop/ui/component/attachmentPrep.ts)沿用现有流数和解压上限。仅处理常见文字操作符，未引入 OCR、自定义字体映射或完整 PDF 解析器。部分提取结果仍按既有规则提示缺失，不能视为完整正文。
