# WittyWorkGo P4.1 四批修复与验收报告

**结论**　以 `4463ab5` 为修复前基线，四批共 2 项 P1、5 项 P2 和 3 项 P3 已通过离线验收。后续的 [P4.2 上下文投影与压缩](p42_acceptance_report.md) 已另行验收，以下保留 P4.1 当时的验证口径。

**基线**　`4463ab58c25350963c07929dcaeb1b1d898b9e0996841cb30a32c11f53c7134e`。验收日期为 2026-12-28，环境为 Windows amd64、Go 1.27.3、Node.js 24.20.0、WebView2 159.0.4402.78。

**依据**　[提示词装配与验收规范](harness_p41_prompt.md) · [桌面调用迁移](desktop_design.md#retry-client-migration) · [会话契约](session_design.md#p41-retry) · [供应商线路](provider_design.md)

## 1. 需要同步适配的调用方

**普通 Retry 必须显式关联失败回合。** 桌面端、开发接口和无头调用应从失败事件或当前会话的 `pendingTurn.pendingTurnId` 取得标识。桌面服务提交 `sid` 和 `pendingTurnId`，直接调用 Go 会话时在 `RetryOptions` 中携带 `PendingTurnID`。仅传会话 ID 的旧调用会被拒绝。

**强制确认单次有效。** 预检若返回 `needsOversizeConfirm`，用户同意后原样保留请求选项并带回 `forceSend=true` 与 `retryVersion`。提交新选项须重新预检。重开会话实例后重新读取当前失败回合标识。标识与确认仅在内存维护，不修改旧热缓存文件格式。

## 2. 四批实施与反例结果

| 批次与编号 | 修复落点 | 验收证据 |
|---|---|---|
| 一 · P1-1 | [错误卡与消息关联](../desktop/ui/bridge/streamReducer.ts#L69) 和 [未发送草稿](../desktop/ui/bridge/composerDraftStore.ts#L154) | B 在占槽前被拒绝后无法重发 A。空框恢复 B，已有草稿 C 则独立保留 B，恢复不触发发送。覆盖同 ID 不同对象的重复通知 |
| 一 · P2-1 | [核心预检和占槽](../core/session/turn.go#L150) 与 [桌面 Retry](../desktop/service/session.go#L1117) | 漏传、跨会话、改变选项、旧确认重放均拒绝。双并发确认只有一次执行。已用有效回合 ID 单独验证确认失效原因 |
| 一 · P3-2 | [前端事件回放](../desktop/ui/bridge/bridge.test.mjs#L3263) | 取消保留原卡。仅重试文本成功后，正文、已送达气泡及重载结果一致。只有引用且无独立正文时不提供纯文本重试 |
| 一 · P3-3 | [Bridge 请求声明](../desktop/ui/bridge/events.ts) | Send、Steer、Retry 移除前端 `instructions` 声明。保留后端提示词组装及 Provider 九字段契约 |
| 二 · P1-2 | [统一预算预判](../core/session/switch.go#L637) 和 [ACP 回归用例](../tests/harness_p41_test.go#L4148) | 新建、同档案切换、运行中 Steer、Retry、大输入、关闭自动压缩六项通过。确认前没有新增摘要或正式请求，压缩游标不变 |
| 三 · P2-2 | [索引重建](../core/capsule/index.go#L842) | 历史执行 low、选型已为 high 时，重建和重启均保留 high。补齐重建后的档位断言 |
| 三 · P2-3 | [选型提交](../core/session/switch.go#L313) 与 [桌面会话服务](../desktop/service/session.go) | 选型提交后立即更新目录。显式换模后注入 500，列表、详情、会话头和有效目标均保留已提交的选型。较新选择不被旧请求覆盖 |
| 三 · P3-1 | [交错请求](../core/session/session_test.go#L2440) 和 [缓存对照](../tests/harness_native_test.go#L741) | 只传 Effort 保留当前会话选型。较早的 B/low 按原参数执行，改档时选中 A 则后续用 A/high。重启前后一致 |
| 四 · P2-4 | [PDF 文字提取](../desktop/ui/component/attachmentPrep.ts#L618) | 明文及 Flate 流中，单引号、双引号、混排、仅含新操作符的流均能提取。尾文不同的样本得到不同摘要。错误操作数标出缺失 |
| 四 · P2-5 | [PDF 正文校验](../core/harness/prompt.go#L1946) 和 [TestLegacyPDFRetryGuard](../desktop/service/service_test.go#L4601) | 使用旧格式等价样本，覆盖内联、读回、部分提取、旧引用和空白正文。非法正文返回附件错误，保留原记录，未登记全文。可仅发送合法用户文字 |

## 3. 最终自动验证

[原生矩阵](../tests/harness_native_test.go) 覆盖 OpenAI Responses、Chat Completions、Gemini、ChatGPT Plan 和 Grok。每条路径各运行 13 项，包含前缀、临界值、发送、排队引导、重试、正常压缩、规则更新、错误消息关联、缺失确认、更换去附件选项、重放、换模失败及索引重建。

确认类负例先取得有效的 `pendingTurnId`，再单独检验 `retryVersion` 的失效原因。重启重放测试在重新取得有效回合标识后，仍然必须拒绝旧确认。[ACP 测试](../tests/harness_p41_test.go) 独立检查预检阶段的 RPC 增量、压缩游标和实际分支内容。

| 检查 | 结果 |
|---|---|
| 原生 API 基线 | OpenAI Responses、Chat Completions、Gemini、ChatGPT Plan、Grok 各 13 组，共 **65/65**。35 组已有行为保持，25 组原失败断言通过，5 组 A/B 检查请求归属与次数 |
| 原生改档缓存 | **10/10**。五条路径各测只传档位、同时传当前模型两种入口。low → high → low，校验有效请求参数、历史前缀、缓存路由及附件正文次数 |
| ACP | 新增 6 项预算预判和 1 项改档续接均通过。模拟 ACP 改档测试观测到 1 次新建、2 次续接、正文仅 1 次。已有恢复回退及快照测试继续通过 |
| 预算边界 | 32k 窗口 85% 水位下 27,200 token 放行，27,201 先询问。ACP 字节检查隔离 token 限制后，163,840 字节放行，163,841 先询问 |
| 前端 | TypeScript 严格检查通过，Bridge **44/44** |
| 工程门禁 | gofmt、go vet、静态审计、冻结目录、前端检查、全量 Go 离线测试、六平台无头交叉编译，**7/7**。20 个 Go 包报告 ok |
| 原生构建 | Vite、desktop 标签 vet、Windows Wails 构建通过。Windows、macOS、Linux 的 amd64 与 arm64 无头交叉编译均通过 |
| 审查与交付 | 唯一一次正式审查发现重复退回可能产生第二个恢复入口。按会话和消息 ID 去重后，重复对象测试、窗口定向复验和最终构建均通过。无剩余已知阻塞项 |

先在仓库根目录运行 `npm ci --prefix desktop/ui`，准备好 Go 模块缓存。最终构建使用下面的命令。脚本会清理产物目录，复验时应在已准备好依赖的隔离工作区运行。

```powershell
$env:CGO_ENABLED = "0"
$env:WITTYCODE_OFFLINE = "1"
$env:GOPROXY = "off"
$env:npm_config_offline = "true"
$env:GOFLAGS = "-v"
$out = Join-Path $env:TEMP ("WittyWorkGo-p41-{0}.exe" -f [guid]::NewGuid())
pwsh -NoProfile -File .\scripts\build_desktop.ps1 -Out $out
```

## 4. WebView2 实机走查

- 使用独立数据目录、本地 HTTP 模拟上游、两份文本附件和引用片段。通过临时 Go overlay 为测试进程开启独立浏览器目录及本机调试端口。用 Playwright 操作实际 Wails 窗口。
- 首轮测试中 A 失败，B 写入附件缓存时被拒。空白输入框自动恢复 B。再次拒绝 B 并在响应前输入 C，C 保持原样，B 独立保留。切换会话不串入，清空后可以恢复 B。含损坏文字的 PDF 显示部分提取提示。
- 小窗口下选择仅重试文本，分别执行返回、关闭和 Esc。三次操作前后的热缓存文件 SHA-256 均一致，无新增请求。
- 重启后带附件重试，双击确认只发出一次请求。模拟失败后再次出现确认。改用纯文本重试，原文成功送达，附件及引用均未出现在本轮正文，草稿保持不变，重载后显示一致。
- 最终 EXE 已独立验证启动。Wails 清除外部调试参数，因此最终修正后的交互复验采用与交付源码哈希相同的副本及临时调试配置。C 仍在时仅重试 A，随后清空 C 并恢复 B，只出现一份 B 与其附件。模拟上游共收到 A 的首次请求和主动重试两次，恢复 B 无新增请求。

## 5. 验收边界与版本追溯

**跨平台审批回归。** `cee4abb` 的 Ubuntu CI 暴露出 Windows 风格相对路径在 Unix 上的识别差异。补充[路径分类与交互断言](../desktop/service/service_test.go#L3198)，同时检查命令、显式路径、斜杠、反斜杠、环境变量及普通项目文件。处理方式见[桌面审批边界](desktop_design.md#private-paths-in-permission-requests)。


- 仅验证客户端出站行为和模拟上游。未调用真实付费服务，未测供应商真实 `CachedTokens` 命中率，未运行 Go Race Detector。
- Windows 创建文件符号链接所需权限不足，A1 中该项最佳努力检查跳过。同组目录 Junction 越界检查通过。Vite 提示部分压缩后分块大于 500 kB。测试窗口有既有的 `/wails/custom.js` 404，未观察到对本次交互的影响。
- Fusion 仅做已有行为回归。`VisibleBodies` 容量与淘汰策略保持原样。未引入 OCR、历史迁移、P4.2 压缩改造或新依赖。
- 交付构建未加载调试 overlay。`go version -m` 记录基线为 `4463ab5` 且 `vcs.modified=true`。包大小 30,770,176 字节，SHA-256 为 `A3844496B10638F401184690052A956163EF4C8C059A9B12C4B75B5F034DDB71`。
- 构建摘要仅对应四批修复完成时的本地工作区。发布或复验时以实际构建版本和摘要为准。旧报告可用 `git show 4463ab5:docs/p41_final_fix_report.md` 查阅。
