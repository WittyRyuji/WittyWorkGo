# `core/provider` 架构与命名设计（定稿）

本设计严格遵守 [docs/go_style_guide.md](go_style_guide.md)：**单向无环依赖、零第三方 SDK（`CGO_ENABLED=0`）、强类型禁止内部 `map[string]any`、每包唯一 `<packageName>.go` 契约锚点 + 唯一 `<packageName>_test.go` 汇总单测、文件内 `// region ...` / `//endregion` 分区。**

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
- **ACP 边界**：`core/provider/acp` 不存 `Transcript`、不做审批决策；收到外部 CLI 权限/提问 RPC 后经 `InteractFunc` 回调上抛给 `core/session`。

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
- `acp.go`：`Config`、`Host`、`Profile`、`New(cfg)`、`Models`、`RunAgent`、`Close`、预设（`PresetAntigravity` / `PresetDevin` / `PresetFactory` / `CustomProfile`）及 `cache/acp_sessions.json` v2 持久化（远端会话映射 + 有界 512 条侧车游标与子代理累计基线）
- `protocol.go`：标准 ACP JSON-RPC 会话生命周期（`initialize` / `session/new` / `session/load` / `session/prompt` / Steer 与 Stop 提前刷盘、单回合 `toolCallId` 状态表合并回填、`request_permission / elicitation → onInteract`）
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
