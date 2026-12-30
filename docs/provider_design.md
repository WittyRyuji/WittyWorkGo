# core/provider 架构与线路契约

> [P4.4 执行与用量](#p44-provider)已接入。分别查看[真实上游记录](p44_provider_live_report.md)、[执行验收](p44_acceptance_report.md)和[桌面交付验证](p44_desktop_stream_acceptance.md)。

本设计遵守 [Go 工程规范](go_style_guide.md)。请求与消息结构保持厂商中立。会话层负责历史投影和可用预算，协议编码与用量解析由各线路适配。

---

## 1. 依赖层次（严格单向无环，子包零同级互引）

```text
上层业务: core/session (唯一会话与审批所有权) · core/harness (含 Agentic Router) · core/fusion · temp
                                         │
                                         ▼  唯一出口: provider.Switcher → 统一 provider.ModelData 流
              ┌────────────────────────────────────────────────────────────┐
              │       core/provider (父包 · 100% 厂商中立 · 零子包依赖)       │
              │  Switcher · ModelData · StreamEmitter · Discovery · Error  │
              │  HTTPClient · SanitizeHistory · SecretBox · RPCClient · Proxy │
              └──────────────────────────────▲─────────────────────────────┘
                                             │
                       ┌─────────────────────┼─────────────────────┐
                       │                     │                     │
              core/provider/wire             │             core/provider/acp
             (纯无状态 3 协议编解码)           │          (标准 ACP 宿主与协议桥)
              ▲        ▲        ▲            │   (无审批策略; 过渡期 remoteSessionID 映射于 P5 迁入 SessionHeader)
              │        │        │            │
     provider/api  provider/gpt  provider/grok
     (BYOK 3线)    (Plan SIWC)   (机器码 OAuth)
```

- **唯一出口**：`provider.Switcher`（内部 `map` 按后端前缀切换，绝不反向 `import` 子包；由 `main.go` 装配期调用 `RegisterStream` / `RegisterAgent` 注入）。
- **唯一信息流**：`provider.ModelData`（所有后端在离开 `provider` 前翻译成统一 `ModelData` 流，上层 `session` / `harness` / `fusion` 不写多后端 `switch`）。
- **ACP 边界。** 宿主保存远端会话绑定、实际可见的正文摘要和侧车游标。历史正文及回合状态由会话层持有，审批请求经 `InteractFunc` 向上交付。

### 1.1 请求前缀与思考档位

[中立请求](../core/provider/provider.go) 保持九字段。`Instructions` 携带本轮使用的开场块，`Messages` 保留中立历史，`Effort` 是独立请求参数。规则变化通过紧邻用户输入的 `RoleDeveloper` 更新块传递。重试标识和一次性确认止于会话层。

| 路径 | 稳定部分 | 改档与增量 |
|---|---|---|
| OpenAI Responses、ChatGPT Plan | 启用 `CacheDeveloperInstructions` 时将开场块置于 `input[0]`，顶层 `instructions` 留空。启用缓存键时沿用会话 ID | 通过 `reasoning.effort` 编码可用档位，更新块保留原时间位置 |
| Grok | 会话沿用 `x-grok-conv-id`。Grok OAuth 客户端按兼容要求去掉正文中的 `prompt_cache_key` | 沿用 Responses 编码。BYOK 直连 xAI 按实际线路配置处理缓存键 |
| Chat Completions | 固定首部 system。中途更新并到对应的 user 消息开头 | 通过 `reasoning_effort` 传递支持的档位，按模型能力处理历史推理内容 |
| Gemini | `systemInstruction` 及已有 `contents` 前缀保持稳定。中途更新随本轮用户内容编码 | `generationConfig.thinkingConfig` 按模型能力及已配置预算映射 |
| ACP | 复用合格的远端会话，按可见正文证据复用附件 | 使用支持的 `thought_level` 选项或模型变体，单改档不清空远端绑定 |

[原生线路测试](../tests/harness_native_test.go) 对照仅传档位、显式携带当前模型两种入口，检查 low → high → low 的有效档位、前缀字节、缓存路由标识和附件正文次数。真实供应商的 `CachedTokens` 仍须由授权实网结果确认。

### 1.2 ACP 恢复、新建与计量

1. `AgentBackend.RunAgent` 的公开签名不变。`StatefulAgentBackend` 提供 `EstimateAgentPayload` 和 `RunAgentWithOptions`。预检调用相同的内容组装逻辑，不启动 CLI 或发送 RPC。
2. 档案、工作目录及前置消息数匹配时才尝试续接。协议按能力使用 `session/resume` 或 `session/load`，失败时可回退 `session/new`。续接只发送本轮增量。新建时使用最新开场和受限历史，筛除已吸收的更新，前言中的规则不重复计入本轮。
3. `VisibleBodies` 只记录远端实际收到的可信正文摘要。对新建路径，仅将历史前言中实际保留的完整正文视为已提供。远端缺少正文时按可信引用补发并验真，资料不可用时在 `session/prompt` 前停止。读、写和落盘快照各自复制集合。512 项上限适用于侧车数据，不适用于该集合。
4. 对可用的恢复与新建分支，分别取 token 和 UTF-8 字节最大值。没有有效分支时返回组装错误。执行阶段按真实分支再校验。会话层在压缩可能清除旧绑定时，还要预判压缩后按新会话补发的正文。详见[预算与重试](harness_p41_prompt.md)及[ACP 集成测试](../tests/harness_p41_test.go)。

### 1.3 P4.2 窗口、摘要请求与工具回执

- **窗口能力。** [模型发现](../core/provider/discovery.go)传递 `Capabilities.ContextWindow` 和 `LongContextThreshold`。会话根据用户偏好派生有效窗口，[桌面模型目录](../desktop/service/provider.go)保留原始值。不能把某个模型的 272K 阈值套到其他模型上。
- **原生线路。** 默认摘要器使用目标模型与正常思考档位，通过 `Switcher.Stream` 发出独立摘要请求。普通请求携带仍可见的消息，已缓存输入在占用量中只计一次。Gemini 的失败回执仅放入 `functionResponse.response.error`，成功数据放入 `output`，同一结果不重复编码。
- **ACP。** 默认摘要器用独立的 `RunAgent` 请求，`SessionID` 留空。[摘要输入装配](../core/session/compaction.go)把本段可见材料和上次累计摘要放在新一轮内容中，避免经过常规历史前言的尾部裁剪。普通续接仍使用既有远端会话和 `VisibleBodies` 判定。摘要失败或暂停不清绑定，成功提交后下一次按新历史重建。
- **媒体估算。** [EstimateImageTokens](../core/provider/message.go)按编码图像的尺寸计算 512 像素分块，每块本地预留 512 token。无法取得尺寸时保留 512 token。ACP 的预估和实际发送复用同一估算函数，另行核对字节上限。
- **调用关联。** 模型侧终态回执含 `tool`、`index`、`status` 及可用的 `exitCode`。协议仍遵守各后端的工具名与 ID 契约。后续 `recall` 追加新的调用，通过 `sourceIndex` 指向原回执。运行日志正文不默认进入请求。外部 ACP 代理内部的工具数据由对方管理。

验证入口为 [P4.2 跨线路测试](../tests/harness_p42_test.go)、[图片预算测试](../core/provider/image_budget_test.go)和[验收报告](p42_acceptance_report.md)。离线测试检查请求内容与次数，不能证明供应商实际收费或缓存命中。

<a id="p44-provider"></a>

### 1.4 P4.4 执行、重试和用量

会话执行的流式请求通过 `provider.WithDeltaSink(ctx)` 显式接管文本及思考增量。三种原生 wire 和 ACP 的 `NewStreamEmitter` 在此模式下只向 Done 帧附加条目标识、边界和可选思考回放信息。独立调用方、独立摘要和默认 `NewEmitter` 仍可使用原来的完整 Done 契约。仅发 Done 的适配器由 Session 按条目标识补发一次增量。工具参数、Usage、工具进度与完成回执保持原语义。

**两段流式链路分别处理故障。** 原生 API 的上游 SSE 和 ACP 的远端更新先适配到 `ModelData`。是否能重试模型请求由执行层依据输出、副作用与取消状态决定。桌面合帧、Wails 分片、EventSource 重连和界面补读只作用于[下游投递](desktop_design.md#p44-delivery)。下游恢复不会重新提交上游请求，也不会把分片、显示刷新或重复事件算成 Usage。协议中的 `ItemID`、源 `seq` 和桌面 `deliveryNo` 各有用途。

[三线实测](p44_provider_live_report.md) 覆盖允许工具和禁用工具的对照。`Request` 保持 P4.1 的九字段和顺序。新增 `Request.Shape.ToolChoice`，在 [wire](../core/provider/wire/wire.go) 合并参数后强制 `none`，Router 仍拒绝在收尾阶段执行任何额外工具。

[每个 Turn 的 Loop](harness_p44_loop.md#turn-loop) 通过 Router 取得统一请求结果。Provider 保留能力、编码、取消、协议错误及用量解释权。协议适配器不接管宿主回合，也不根据模型输出自行访问工作树。

| 线路 | 执行与验证 |
|---|---|
| OpenAI Responses、Chat Completions、Gemini | 有工具和无工具共用单 Turn 入口。覆盖多调用配对、部分输出后断流及无内容重试。三种 wire 分别验证禁用工具的实际编码和上游行为（U1） |
| ChatGPT Plan、Grok | 通过现有适配器验证实际模型、思考档位、缓存前缀、停止及用量。保留五条原生线路[回归基线](p42_acceptance_report.md) |
| ACP | 按本地 SID 和后端绑定远端会话，换模和压缩仍遵循既有重建规则。只处理宿主可见的交互、停止与状态，不把远端内部调用重放为本地工具。独立验证续接、取消、外部副作用和用量缺失 |

- **重发边界**　明确区分未输出、已有正文、思考或工具增量、远端执行结果未知。仅在零内容、操作安全且协议错误可重试时允许有限重发。保留限流等待建议和结构化原因。等待可取消，显式零次有效。收尾请求禁用工具，最多一次。
- **用量边界**　区分每次尝试及增量、累计和最终回报，按来源防重。主请求、摘要、重试、收尾及子会话都记录实际发生的调用。缓存输入已计入总量时只做拆分，不能重复相加。缺失值标明未知，预估值保留来源。详见[恢复和用量](harness_p44_loop.md#recovery)。
- **上下文与缓存**　`current_context.jsonl` 是本 SID 有效模型输入的中立投影。协议侧按最终请求核算。Lattice 命中只证明本机数据可用，不能推出远端缓存命中，也不能跳过未送达的必要材料。Tool 回执身份始终保留。

---

## 2. 六个包文件与职责清单

### 2.1 `core/provider/`（`package provider` — 厂商中立父包）
| 文件 | 职责 |
| :--- | :--- |
| `provider.go` | 核心对外接口与结构体：`Switcher`、`ModelData`、`DataKind`、`Request`、`Message`/`Part`/`ReasoningOpaque`、`Usage`/`ModelUsage`/`Tokens`（含 `SubModels` 辅助模型分账）、`InteractionRequest`/`InteractionDecision`、`ModelInfo`/`Capabilities`/`Effort`、`StreamBackend`/`AgentBackend`/`AuthBackend`/`ModelSource` |
| `decode.go` | 统一流归约发射器 `StreamEmitter`（任意协议转 `ModelData` 的唯一规范化状态机：首帧 `Started` 去重、未关闭块自动 `Done` 收尾、缺失 ID 兜底、参数分片拼接、`Usage` + `Finished` 终态收口） |
| `discovery.go` | 通用模型发现与规格补全（配 `//go:embed model_specs.json`）：`DiscoverOpenAIModels`、`DiscoverGeminiModels`、`LookupBuiltinSpec`、`EnrichModelInfo`、`NormalizeEffort`、`CatalogCache` |
| `error.go` | 统一错误体系：`Error`、`ErrorKind`、`ClassifyHTTPStatus`、`IsRetryable` |
| `http.go` | 统一流式 HTTP 客户端：`HTTPClient`、`DoJSON`、`DoStream`、`SanitizeHeaders` |
| `message.go` | 跨源消息历史清洗：`SanitizeHistory`（按 `Origin` 与能力裁剪/保留原厂签名与附件）、`NormalizeOrigin`、`ParseDataURL` |
| `secret.go` | 单一跨平台纯 Go 密盒 `SecretBox`：`AES-256-GCM` + `HKDF-SHA256`（`crypto/rand` 生成 32B 随机主密钥，经本机用户 SID/主机指纹包装落盘 `0600`） |
| `jsonrpc.go` | 有序 stdio JSON-RPC 2.0 传输引擎：`RPCClient`（供 `acp` 及后续 MCP 复用） |
| `proxy_windows.go` / `proxy_other.go` | 跨平台系统代理探测与配置覆盖：`SystemProxyFunc`、`ProxyFuncFromSetting`（零依赖冻结 `temp/`，环回始终直连） |
| `provider_test.go` | 父包唯一汇总单测（`// region` 分区） |

### 2.2 `core/provider/wire/`（`package wire` — 纯无状态 3 协议编解码）
| 文件 | 职责 |
| :--- | :--- |
| `wire.go` | 公共编解码辅助、图片 DataURL 转换与安全字节上限 |
| `sse.go` | 流式 SSE 帧解码器：`SSEReader`、`SSEFrame`、`NewSSEReader`、`Next(ctx)`（突破 64 KiB 行长上限与空闲超时守护） |
| `responses.go` | OpenAI **Responses** 协议编解码（供 `api/openai`、BYOK xAI、`gpt`、`grok` 共用；仅 `response.completed`/`incomplete`/`failed`/`[DONE]` 视为终态，提前 EOF 报 `ErrUnexpectedEOF` 并归一化 `Incomplete`） |
| `chat.go` | Generic **Chat Completions** 协议编解码（DeepSeek / Qwen / OpenRouter / Ollama；仅非空 `finish_reason` 或 `[DONE]` 视为终态，提前 EOF 报 `ErrUnexpectedEOF` 并归一化 `Incomplete`） |
| `gemini.go` | **Google Gemini 原生 REST/SSE**（`streamGenerateContent?alt=sse`、`thoughtSignature`、`thinkingConfig`、`usageMetadata`、`inlineData`；仅 `finishReason`/`promptFeedback.blockReason`/`[DONE]` 视为终态，断流前先封存思考块再报 `ErrUnexpectedEOF`） |
| `wire_test.go` | 3 条协议线离线假流表驱动单测 |

### 2.3 `core/provider/api/`（`package api` — BYOK 配置、密钥与分发）
- `api.go`：`Config`、`Client`、`RouteKind`（5 种）、`ProviderEntry`、`ModelEntry`、`New(cfg)`、`Stream`、`Models`
- `store.go`：`models.json` 读写、环境变量优先 + `SecretBox` 密钥解析、`normalizeBaseURL`
- `api_test.go`：唯一汇总单测

### 2.4 `core/provider/gpt/`（`package gpt` — ChatGPT Plan 官方 SIWC 订阅）
- `gpt.go`：`Config`、`Client`、`Endpoints`、`TokenSet`、`AccountRecord`、`ServiceTier`、`New(cfg)`、`Stream`（401 流前重试，调 `wire.StreamResponses`）、`Models`、认证方法组
- `oauth.go`：官方 SIWC OAuth 2.0 + PKCE 回环登录、换码、刷新、注销
- `account.go`：多账号仓库、并发刷新锁、原子写盘、JWT 解析
- `gpt_test.go`：唯一汇总单测

### 2.5 `core/provider/grok/`（`package grok` — Grok 机器码 Device OAuth，可插拔）
- `grok.go`：`Config`、`Client`、`DeviceChallenge`、`New(cfg)`、`Stream`（Proxy 头 + 字段裁剪，调 `wire.StreamResponses`）、`Models`、认证方法组
- `device.go`：xAI Device Code 轮询、令牌续期与 `SecretBox` 存档
- `grok_test.go`：唯一汇总单测

### 2.6 `core/provider/acp/`（`package acp` — 标准 ACP 翻译器与只读侧车遥测）
- `acp.go` 管理 `Host`、档案、模型目录、`RunAgent` 及可选的有状态接口。`cache/acp_sessions.json` v2 在本机维护远端映射、可选 `visibleBodies`、侧车游标与子代理累计基线。
- `protocol.go` 负责 `initialize`、`session/new`、`session/resume`、`session/load`、`session/prompt`、实际出站计量、Steer / Stop 刷盘、工具调用关联和交互回调。
- `probe.go`：模型目录探测、Devin CLI `configOptions` 思考档位探测与思考等级变体折叠
- `stream_decode.go`：`session/update → ModelData` 流式解码、估算帧与精确 Wire 帧区分、Devin `cognition.ai/subagent_context` 节流子代理记账、权限请求真实 `Command`/`Paths`/`RawInput` 提取及普通允许禁静默选 `allow_always` 护栏
- `subagent_log.go`：Antigravity 子代理与主会话 `transcript.jsonl` 白名单只读侧车游标（UNC/软链/TOCTOU 防逃逸、半行容错、截断自愈、跨轮 `send_message` 补登与 `Usage.SubModels` 增量汇总）
- `locate_windows.go` / `locate_unix.go`：CLI 二进制路径探测与进程树护栏（Windows Win32 Job Object `KILL_ON_JOB_CLOSE`）
- `acp_test.go`：唯一汇总单测

---

## 3. 统一命名约定

| 类别 | 规范 | 示例 |
| :--- | :--- | :--- |
| 构造函数 | 子包统一叫 `New` | `api.New(cfg)`、`gpt.New(cfg)`、`grok.New(cfg)`、`acp.New(cfg)` |
| 推理与目录 | 子包签名严格一致 | `Stream(ctx, req, emit)`、`Models(ctx)`、`RunAgent(ctx, req, emit, onInteract)` |
| 订阅认证 | `gpt` / `grok` 对齐 | `AccountStatus(ctx)`、`StartSignIn(ctx)`、`CancelSignIn()`、`SignOut(ctx)` |
| 协议编解码 | `wire` 包统一动词 | `StreamResponses` / `Encode*Request` / `Decode*SSE` / `Decode*Stream` |
| 内部辅助 | 统一动词前缀 | `parse*`（纯解析）、`normalize*`（归一化）、`sanitize*`（安全过滤） |

---

## 4. 推进里程碑

1. **Step 1**：`core/provider` 父包 + `provider_test.go`
2. **Step 2**：`core/provider/wire` 3 条纯 HTTP 协议线（Gemini 原生 SSE、OpenAI Responses 与 Chat Completions）+ `wire_test.go`
3. **Step 3**：`core/provider/api` + `api_test.go`
4. **Step 4**：`core/provider/gpt` + `gpt_test.go`
5. **Step 5**：`core/provider/grok` + `grok_test.go`
6. **Step 6**：`core/provider/acp` + `acp_test.go`
7. **Step 7**：在 `main.go` 装配 `Switcher` 并经 `temp.Bridge` 切流联调老版桌面端
