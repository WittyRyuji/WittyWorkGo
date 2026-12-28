# WittyWorkGo P4.2 实施与验收

**结论**　四批修改已通过离线验收。P4.2 交付了会话层的历史投影、分段压缩和读回能力。下一阶段为 [P4.3 Router](harness_design_v2.md#p43-router)。

**基线**　`dev` 分支的 `ad478917b202947fa18931014cbe465e199eb2543fe2c2e0f5a55b18228d2eb7`。2026-12-28 在 Windows amd64 上验收，使用 Go 1.27.3、Node.js 24.20.0 和 WebView2 159.0.4402.78。源码验收快照包括 38 个已跟踪文件和 12 个新增文件，共 50 个实现及测试文件。本文和设计文档单独计数。

[P4.2 正式规范](harness_p42_context.md) · [桌面授权](desktop_design.md#compact-confirmation) · [会话与存储](session_design.md) · [模型线路](provider_design.md) · [P4.1 基线](p41_final_fix_report.md)

## 交付与边界

| 批次 | 主要改动 | 对应入口 |
|---|---|---|
| 1 | 本地有序执行日志、稳定的工具回执与逐次索引、窗口引用、四种只读查询模式 | [runtime.go](../core/session/runtime.go)、[log_query.go](../core/session/log_query.go)、[calls.go](../core/capsule/calls.go) |
| 2 | 删除 MaskAt 百分比配置，单条 4096 token 规则独立于整次请求预算。按有效窗口和完整工具配对切分历史，累计摘要替换末尾裁剪 | [projection.go](../core/capsule/projection.go)、[switch.go](../core/session/switch.go)、[compaction.go](../core/session/compaction.go) |
| 3 | 分段进度、本机断点、暂停与有限重试、回合内接续及提交恢复 | [steps.go](../core/session/steps.go)、[compaction_test.go](../core/session/compaction_test.go) |
| 4 | 桌面有效窗口设置、单次换模授权、既有停止按钮、三入口及原生 API 与 ACP 独立验证 | [桌面服务](../desktop/service/session.go)、[跨线路测试](../tests/harness_p42_test.go) |

`recall` 共用一个入口，支持 `lines`、`keyword`、`diff` 和 `full`，默认页预算 4000 token，上限 4096，按请求返回一页。成功日志在所属回合安全提交且没有读回或恢复依赖时释放。异常日志留在本机，清理或删除会话后原回执不改写。进程被强杀或写盘失败时只能保证已落盘范围。七个基础工具的数量保持不变。

旧配置默认关闭长上下文阈值选项。开启后按当前模型实际窗口和有效正阈值中的较小值计算。1050000 窗口、272000 阈值和 85% 设置下触发线为 231200。图片计量采用本地尺寸估算，未知尺寸沿用 512 token。供应商最终用量和费用可能不同。

## 关键行为

- **运行日志与回执。** 每条回执从首次发送起就携带工具名、调用索引和终态。成功不写摘要，失败摘要不超过 100 字。日志只留在本机，按需交付的片段才进入模型请求。已有 Capsule 单记录的 4 MiB 限制不截断新的运行日志。
- **压缩预算。** 单条工具内容上限独立于整次模型请求。历史切分只跨完整步骤，每段带入上次摘要和连续的新内容。取消、超限无法继续或重试耗尽时保留最近一次成功断点，不发布半份摘要。
- **授权与停止。** 在全局关闭自动压缩后切到小窗口，若仅历史放不下，允许使用 `compactVersion` 确认一次。普通 Retry 仍要求 `pendingTurnId`。本次压缩授权与 P4.1 超限强制发送分开。停止沿用原有入口。

## 验证结果

- 完整门禁 7/7 通过。含格式、vet、静态和冻结目录检查、TypeScript、47 项桥接测试、20 个 Go 包的离线测试，以及 Windows、macOS、Linux 的 amd64 与 arm64 无头交叉编译。Vite、desktop 标签 vet 与 Windows Wails 构建通过。
- 五条原生 API 覆盖 OpenAI Responses、Chat Completions、Gemini、ChatGPT Plan 和 Grok。原生矩阵 65/65，Effort 缓存 10/10。新增验证逐条回执、日志正文隔离、一次性授权、有效窗口和 ACP 分段续接。
- 旧用例中固定“一次摘要”与“无摘要”的断言与按窗口分段冲突。调整后核对 400 token 小窗口每次预算、原始历史覆盖、模型档位及正式请求次数。32K 原生样本验证 3 段摘要完整包含 95000 字符且只发 1 次正式请求。旧低水位遮蔽测试改为要求 4096 以内结果保持完整。
- 真实临时 SQLite 与 JSONL 测试覆盖同轮 100 次同名工具乱序返回、重建索引、30 MiB 执行日志、跨重启按索引读回、指针过期、分页、多字节和错误恢复。模拟长回合完成第 60 步后下一步为 61，约 768K 历史在完成 40 段后取消，重开后从第 41 段恢复。另测错误重试、超窗缩段、无效断点、历史变更、写盘失败、删除与提交后缓存落后。
- WebView2 使用独立测试目录和只监听回环地址的本机 HTTP 模拟服务。用临时 Go overlay 指定测试用浏览器目录和调试端口。返回、关闭和 Esc 均恢复原草稿，确认前未发请求。停止时显示 1/2，重开不发请求，再次授权后仅续算第二段，随后原问题只发一次。输入 15000 含缓存 12000，加输出 1000，在 32K 窗口显示 50% 和 16K，重开保持一致。自动压缩偏好依然关闭。

### 反例与代码位置

| 证据入口 | 验证内容 |
|---|---|
| [调用索引](../core/capsule/calls_test.go) 与 [历史投影](../core/capsule/projection_test.go) | 同名调用乱序完成，SQLite 删除后重建，255、256、512、513、3000、4095、4096、4097 token，附件标签识别及并行调用配对 |
| [运行日志与查询](../core/session/runtime_test.go) | 30 MiB 文件的首尾、成功清理、失败重开、不可复用的编号、重复终态、游标失效、关键词及原始 diff |
| [窗口和断点](../core/session/compaction_test.go) | 60 步长回合、384 组历史、取消与续算、限次重试、来源变化、提交后恢复与选型变化 |
| [图片估算](../core/provider/image_budget_test.go) | 编码字节与数据 URL、跨 512 像素边界和未知格式 |
| [P4.2 跨包测试](../tests/harness_p42_test.go) | 五条原生线路的回执与日志隔离、Send / Steer / Retry 确认、有效窗口和 ACP 多段摘要 |
| [原生基线](../tests/harness_native_test.go) 与 [ACP 及输入保护](../tests/harness_p41_test.go) | 旧入口、重试身份、前缀、附件补发、模型切换与错误恢复 |
| [桌面桥接](../desktop/ui/bridge/bridge.test.mjs) | 缓存只计一次，忽略迟到的进度，流式日志按调用与序号归并 |

### WebView2 模拟上游记录

下表保留修正进度显示和用量计数后走查的最后四次请求。测试服务只记录调用顺序、路径、请求体大小和标记，不使用真实凭据。两次发送第二段的原因是第一次尚未完成就被停止。

| 顺序 | 请求 | 字节 | 携带上段摘要 | 包含原问题 |
|---|---|---:|:---:|:---:|
| 1 | 第一段摘要完成 | 47,606 | 否 | 否 |
| 2 | 第二段摘要被停止 | 28,799 | 是 | 否 |
| 3 | 重启并再次授权后续算第二段 | 28,799 | 是 | 否 |
| 4 | 唯一一次正式提问 | 41,903 | 是 | 是 |

### 复验方式

使用隔离工作区和临时数据目录。在仓库根目录准备 Go 模块及 `npm ci --prefix desktop/ui` 所需依赖，依赖已缓存后执行以下命令。构建脚本默认调用[七项门禁](../scripts/verify_gates.ps1)，结束时清理临时界面产物。

```powershell
$env:CGO_ENABLED = "0"
$env:WITTYCODE_OFFLINE = "1"
$env:GOPROXY = "off"
$env:npm_config_offline = "true"
$out = Join-Path $env:TEMP ("WittyWorkGo-p42-{0}.exe" -f [guid]::NewGuid())
pwsh -NoProfile -File .\scripts\build_desktop.ps1 -Out $out
```

针对性复核可运行 `go test -count=1 -run TestP42 ./core/capsule ./core/provider ./core/session ./tests`。要复现兼容性矩阵，再运行 `go test -count=1 -v ./tests`。WebView2 窗口走查是独立的本机验证步骤，自动门禁不会启动真实窗口。

## 正式审查与定向验收

完成一次正式审查。发现并复现了压缩游标与提示词状态不一致、过期日志编号可重用、外部修改候选快照可能被提交三个问题。修复后增加模型选择变化校验、旧提交重放校验和分片索引恢复保护。定向重验 Capsule、Session、跨线路、桌面服务和 DevAPI 五个包，重新执行格式、静态审计、相关 vet、六平台编译和最终桌面构建，全部通过。50 个交付文件与验证工作区逐个比对一致。

## 验收边界

P4.3 负责纯函数 Router，P4.4 接入真实工具循环，P4.5 完成七个工具的注册和执行接入。P4.2 用模拟工具步骤验证宿主能力，未调用真实付费上游，不能据此推断线上命中率或实际账单。Fusion 保持兼容验证范围。Windows 界面走查使用审查修正前的隔离测试构建，修正涉及的后端路径用定向自动化测试复验。最终交付程序为无测试 overlay 的常规构建。

本次验收的 Windows amd64 程序 `WittyWorkGo-p42-windows-amd64.exe`（31,007,744 字节） 的 SHA-256 为 `7C94F6A4E6187E9407EC7D061AD58B8C20D6475A8FA54F5B1B925F01CA48DB12`。
