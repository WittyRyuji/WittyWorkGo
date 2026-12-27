# P4.1 最终修复与验收报告

**验收日期** 2026-12-28 · **分支** `dev` · **基线** `140cfcf` · **范围** P4.1 五批收尾及两项补修

**结论**　本轮七道离线门禁和 Windows 桌面构建全部通过。最后复现的两个问题均已修复。无头客户端单改思考档位后，下一次省略模型的请求使用新档位。PDF 中无法可靠解码的文字不会作为完整正文进入附件复用表。`VisibleBodies` 沿用此前完成的快照隔离与生命周期策略，本次补修未调整容量或淘汰规则。

## 1. 最后两项补修

### 1.1 单改 Effort 时同步展示和执行状态

旧实现允许 `SelectModelReq` 省略 `ModelID`，但只更新会话头和磁盘目录。已有的桌面选型缓存会盖住新值，执行层也仍会从旧目标取档位。若存在待切换的模型，执行切换时还可能把旧档位写回 `session.json`。

[桌面服务](../desktop/service/session.go) 现在同步已有的展示缓存并推进选择版本。[会话层](../core/session/switch.go) 将新档位应用到当前有效目标。有待选模型时复制后再更新，使已捕获的请求继续使用原快照。单改档位不替换模型、来源、能力或窗口，不把 Fusion 发给上游。

| 场景 | 修复前的实测行为 | 本轮验证结果 |
|---|---|---|
| 未建立展示缓存，m1 从 low 改为 high | 目录可显示 high，实际请求仍为 low | 下一轮使用 m1/high，32k 窗口保留 |
| m1/low 已完成一轮，再单改 high | 磁盘为 high，界面和下一次请求仍为 low | 目录、磁盘、有效目标与实际请求均为 high |
| 待选 m2/low，再单改 high | 使用 m2/low，之后磁盘退回 low | 使用 m2/high，64k 窗口与新档位保留 |
| 已选择 Fusion，再单改 high | 实际模型仍使用旧档位 | 保持 Fusion 展示和窗口 0，当前具体模型使用 high |
| 请求以 low 绑定，随后用户改为 high | 旧请求提交时可覆盖新档位 | 旧请求仍为 low，下一次隐式请求为 high |

证据见 [TestEffortOnlySelection](../desktop/service/service_test.go#L4266) 和 [TestEffortOnlySurvivesOlderRequest](../core/session/session_test.go#L1845)。测试使用独立数据目录，读取实际 `session.json`，同时核对目录和模拟 Provider 捕获的请求。

### 1.2 PDF 控制字节与正文完整性

修复前，`(A\000B) Tj` 和 `<410042> Tj` 会得到不同的完整性判定。极端样本 `(\000) Tj` 甚至会生成仅含 NUL 的附件。通过桌面服务送入该内容时，模拟上游收到了 NUL，`SeenAttachments` 也新增了一条记录。

[附件提取器](../desktop/ui/component/attachmentPrep.ts#L592) 统一校验字面量、八进制转义与十六进制操作数。允许可打印 ASCII、制表符、换行和回车。带 BOM 的 UTF-16 按声明端序严格解码，再检查控制字符。对于未知字体映射的裸高字节、非法控制字符和损坏编码，放弃不可信的操作数，保留其余可读内容。

| 输入或入口 | 验收结果 |
|---|---|
| 明文及 Flate 流中的嵌套括号、转义括号、八进制括号、混合 `TJ` 数组 | 正文顺序完整。仅末页不同的文档生成不同摘要，字符串内的 `] TJ` 不会提前结束数组 |
| 不可靠的 `Tj` 字符串或 `TJ` 数组项，前后仍有文字 | 保留可读文字，标注 `partial` 和缺失提示，不登记可复用全文 |
| 只有 NUL、裸高字节或无可读文字 | 前端拒收。直接向服务提交带非法控制字符或只有空白的 PDF 提取文本时，即使强制发送也在写缓存前拒绝 |
| 可打印文本、合法空白、带 BOM 的 UTF-16LE / UTF-16BE 中文 | 字面量与十六进制结果一致，同一内容的摘要相同 |

证据见 [Bridge 字节和摘要测试](../desktop/ui/bridge/bridge.test.mjs#L2885)、[服务入口校验](../desktop/service/attachment_prep.go) 和 [TestPDFTextBeforeRegistration](../desktop/service/service_test.go#L4374)。服务接收的是提取后的 Unicode 文本，原始字节和字体映射由提取器判断。

## 2. 五批修复回顾

| 批次 | 修复与验收要点 |
|---|---|
| 1 · D3 | PDF 按字符串、转义和数组边界提取文字。损坏流和未闭合字符串给出缺失提示，流数超限单独提示。保留 21 页、扫描件、损坏压缩流和 170 流回归用例 |
| 2 · F1 | m1 执行期间选择 Fusion，或先选 m2 再选 Fusion，完成后重启仍保持 Fusion。回合记录和用量归属 m1，后续请求使用具体主模型。较新的模型和档位不会被旧回合追加覆盖 |
| 3 · F2、Q2-B | Retry 读取完整热回合副本，按最新规则、实际窗口、历史、压缩后可能补发的正文及去附件选项预检。ACP 的恢复和新建分支独立组装，对可用分支分别取 token、字节最大值。没有有效分支时返回具体错误 |
| 4 · Q2-A | ACP 保存、读取和持久化快照隔离正文摘要集合。修改输入或读取副本不再污染已发布状态。旧缓存没有摘要证据时按实际需要补发 |
| 5 · Q1、D1、D2 | 调整涉及的 Go 多字段赋值、长签名、结构体和双语注释。对齐 [存储布局](layout_spec.md)、[Harness 设计](harness_design_v2.md)、[P4.1 规格](harness_p41_prompt.md) 与 [交接文档](HANDOFF.md) |

核心回归入口包括 [Fusion 执行期改选](../tests/harness_p41_test.go#L2767)、[会话头与索引重建](../core/capsule/capsule_test.go#L521)、[ACP 快照隔离与重启](../core/provider/acp/acp_test.go#L1042) 和 [ACP 分支估算](../core/session/session_test.go#L1911)。

### Retry 验收边界

| 场景 | 实测结果 |
|---|---|
| 128k 失败回合换到 32k，默认水位 85% | 27,200 token 放行，27,201 token 要求确认。确认前没有摘要和上游请求，原热回合文件不变 |
| 自动压缩预计会移出可复用附件正文 | 预检将补发正文计入本轮。确认后跳过无意义压缩，只发送一次，历史中正文不重复 |
| ACP 恢复时 150,000 字节输入叠加约 26,000 字节新规则 | 要求确认。仅新建且规则已在前言中时不重复计量。隔离 token 限制后，163,840 字节放行，163,841 字节询问 |
| 超限弹窗中的返回、关闭或 Esc | 取消本次尝试。即使选择仅重试文本，原错误卡、全部附件、引用、重试入口和当前草稿仍保留 |
| 旧确认、重复点击及下次重试 | 待重试回合被替换后旧确认失效。强制标记仅对当前尝试有效，不持久化。权限、附件验真与物理上限仍生效 |
| 未确认的请求到执行期才超限 | 保留待重试记录，只提示一次。错误卡以明确的待重试状态决定按钮可见性。普通发送或引导被退回时不开放该入口 |

证据见 [窗口切换、重启和单次确认](../tests/harness_p41_test.go#L3507)、[压缩前补发预测](../tests/harness_p41_test.go#L3597)、[ACP 规则与字节预算](../tests/harness_p41_test.go#L4107)、[临界值](../core/session/session_test.go#L1871)、[执行期错误事件](../desktop/service/service_test.go#L4025) 和 [错误卡渲染条件](../desktop/ui/component/chat/TranscriptCards.tsx)。

## 3. 完整验证和构建溯源

本轮在 Windows amd64、Go 1.27.3、Node.js 24.20.0 下执行 [build_desktop.ps1](../scripts/build_desktop.ps1)，未跳过任何门禁。依赖来自本机缓存，测试使用临时数据目录、本地 HTTP 假上游和模拟 ACP 子进程。

| 检查 | 结果 |
|---|---|
| 1 · gofmt、2 · go vet | 通过 |
| 3 · 静态审计、4 · 冻结目录 | 双语注释、分层依赖、Wails 隔离、事件常量、资源和多语言检查通过。`temp/` 差异为 0，清单校验通过 |
| 5 · TypeScript 和 Bridge | 严格类型检查通过，41 项通过，0 失败 |
| 6 · Go 全量离线测试 | `CGO_ENABLED=0`，20 个包返回 `ok`，包含会话、桌面服务、ACP、Capsule 和跨线路集成测试 |
| 7 · 无头交叉编译 | Windows、macOS、Linux 各 amd64 和 arm64，6 个目标全部通过 |
| 原生桌面 | Vite 打包、`go vet -tags desktop ./desktop/...`、Windows Wails 可执行文件构建通过，构建脚本已清理临时资源 |
| 差异检查 | `git diff --check` 与 `git diff --check ab8034c --` 均通过 |

**构建产物**　`%TEMP%\wittyworkgo-p41-beb118ed-6a4d-4c3f-a797-d6e0124772b4.exe`，30,769,152 字节。同名 `.exe.log` 保存完整日志。产物与日志均不入库。

**SHA-256**　`D0227045E0A22E5E8206A97A6D5073E5C54FB3CF0A46599BE846F31F6F1E9161`

`go version -m` 记录 `140cfcfb9ba276ffc53ec2c65ee20b723707d69fb102d79d41062ea892896ed4` 和 `vcs.modified=true`，对应提交前验收的工作区。用下列命令可定位包含本报告的修复提交。

```powershell
git log -1 --diff-filter=A --format=%H -- docs/p41_final_fix_report.md
```

### 复现步骤

使用已安装的前端依赖和 Go 模块缓存。先确认 `desktop/ui/dist/`、`desktop/ui/tsconfig.tsbuildinfo` 与 `rsrc_windows_amd64.syso` 没有需要保留的文件，脚本会清理这些临时产物。

```powershell
$env:CGO_ENABLED = "0"
$env:WITTYCODE_OFFLINE = "1"
$env:GOPROXY = "off"
$env:npm_config_offline = "true"
$out = Join-Path $env:TEMP ("wittyworkgo-p41-{0}.exe" -f [guid]::NewGuid())
& pwsh -NoProfile -File .\scripts\build_desktop.ps1 -Out $out
```

## 4. 证据范围与剩余风险

- **窗口走查**沿用前五批的隔离 WebView2 实测。调试包通过临时 Go overlay 增加本机调试端口及独立浏览器目录。三种取消操作前后，热回合文件摘要一致。重启后仍可使用两份附件和引用重试，双击「仍然发送」仅新增一次请求。损坏 PDF 的缺失提示已在窗口核对。草稿保留的验证范围为取消操作本身。
- **本轮补修**通过 Go 服务集成测试及前端真实文件字节样本复验。最终构建不含调试 overlay，未在该包上重复窗口走查。Vite 报告部分压缩后分块超过 500 kB。此前走查遇到 `/wails/custom.js` 返回 404，未观察到对上述交互的影响。
- **ACP 容量**保持现状。普通重启可恢复摘要，远端新建时按实际保留正文重建，压缩确实改写上下文后清理旧绑定。没有增加固定条目上限。超长会话仍可能积累较多摘要。
- **兼容性与非目标**保留 `provider.Request` 九字段、`provider.Message`、`core.DataWitty` 外层结构、`RunAgent` 签名和历史存储格式。未引入依赖或迁移。保留 PDF 160 流、单流输入 2 MiB、解压输出 16 MiB 及附件 12 万字符切片上限。未增加 OCR 或字体映射引擎，未进入 P4.2。
- **未执行**真实供应商 L3 实网验证和 Go Race Detector。并发快照测试覆盖输入隔离、并发读写与重启，不能替代竞态检测。
