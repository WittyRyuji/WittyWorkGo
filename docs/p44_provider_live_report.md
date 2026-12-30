# P4.4 真实上游验证记录

2026-12-30 · Windows amd64 · [U1 实测入口](../tests/harness_p44_test.go)

**OpenAI Responses、DeepSeek Chat Completions、Gemini 原生 SSE 的三组对照通过。** 每家均完成显式禁止工具、允许调用一次受控工具和 Loop 软停后的禁用工具收尾。禁用阶段共六次成功请求，零次工具调用。允许阶段三次请求，分别调用一次。

下文的用量只统计本次真实上游验证。后续[桌面投递压测](p44_desktop_stream_acceptance.md)使用本机替身，单独验证 UI 交付。两组数据不合并计算，桌面读回历史不触发上游调用。

## 1. 方法与边界

仅发送短合成问题和测试声明 `p44_probe`。该工具只声明临时目录内的只读文件，返回固定结果。普通测试默认关闭实网。`WITTYCODE_OFFLINE=1` 优先于付费测试开关。当前验收使用显式单线路选择，禁用隐式重定向和自动重试。

模型凭据从用户指定的本机配置与环境变量读取。没有将原始认证头、密钥、用户工程、会话原文或完整响应写入本报告。每个请求前记录预算预留，确认后结算。Loop 对照使用一轮一步的上限，首次调用完成后由 Router 决定禁用工具收尾。

| 线路 | 模型 | 禁用字段 |
|---|---|---|
| Responses | `gpt-4.1-mini` | `tool_choice = none` |
| Chat Completions | `deepseek-flash` | `tool_choice = none` |
| Gemini Developer API | `gemini-3.1-flash-lite` | `toolConfig.functionCallingConfig.mode = NONE` |

## 2. 成功请求

| 模型 | 请求阶段 | HTTP | 输入 | 输出 | 缓存读取 | 工具调用 |
|---|---|---:|---:|---:|---:|---:|
| GPT-4.1 mini | 显式禁用 | 200 | 59 | 2 | 0 | 0 |
| GPT-4.1 mini | 允许工具 | 200 | 61 | 12 | 0 | 1 |
| GPT-4.1 mini | Loop 软停 | 200 | 103 | 2 | 0 | 0 |
| DeepSeek Flash | 显式禁用 | 200 | 57 | 69 | 0 | 0 |
| DeepSeek Flash | 允许工具 | 200 | 306 | 47 | 0 | 1 |
| DeepSeek Flash | Loop 软停 | 200 | 139 | 2 | 0 | 0 |
| Gemini 3.1 Flash Lite | 显式禁用 | 200 | 57 | 1 | 0 | 0 |
| Gemini 3.1 Flash Lite | 允许工具 | 200 | 57 | 12 | 0 | 1 |
| Gemini 3.1 Flash Lite | Loop 软停 | 200 | 109 | 1 | 0 | 0 |
| **合计** | **9 次成功请求** | | **948** | **148** | **0** | **3** |

OpenAI 合计 239 token，DeepSeek 合计 620 token，Gemini 合计 237 token。以上均采用适配器读取的上游 Usage 口径，未另加已包含的思考量。

## 3. 异常、预算与限制

- 原 OpenAI 环境变量在模型目录检查时返回 HTTP 401 和 `expired_secret_key`。用户更新了指定文件中的密钥，重新检查目录成功。推理实测使用更新后的凭据。
- 首次 Gemini 目录探测选择了 Vertex Express 路径并返回 404，首次禁止工具请求返回 403，未取得可靠 Usage。Developer API 的目录核验成功后，三项实测都通过。实测程序按确认的 API 路由发送。
- 付费验证总上限为 **100,000,000 token**。九次成功响应合计 **1,096 token**。403 尝试保留 **2,500,000 token** 的保守预留，账本可用额度为 **97,498,904 token**。预留额仅用于阻止超预算请求，无法据此推断实际扣费。
- 仅三条上述线路进行了付费请求。ChatGPT Plan、Grok 和 ACP 使用独立离线覆盖。样本未报告缓存读取，不能据此评估生产缓存命中率。没有进行真实工程修改、长上下文付费压测或账单对账。

相关材料见[实施计划](p44_implementation_plan.md)和[完整报告](p44_acceptance_report.md)。
