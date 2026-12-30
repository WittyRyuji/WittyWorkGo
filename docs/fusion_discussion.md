# Phase 7 · `core/fusion` 架构待讨论稿（Discussion Draft）

> **状态**：待讨论（Pending Design Review — 未锁板，Phase 7 正式开发前收敛定稿为 `docs/fusion_design.md`）  
> **层级**：Layer 3（依赖 Layer 0–2：`core/harness`、`core/session`、`core/tool`、`core/safety`；`core/harness` 与 `core/cloud` 严禁反向依赖 `core/fusion`）  
> **创建日期**：2026-12-21  
> **使用方式**：按 **1–6** 编号逐项批注、补充或删改，待全部拍板后升格为锁定设计稿 `docs/fusion_design.md`。
> **接入边界**　[P4.4 设计](harness_p44_loop.md#capsule) 约定持久子 SID 共用根历史并隔离上下文。临时独立 QS 只用隔离的热数据，结束时仅将最终结果交给父方入库。席位组织和评审策略仍在本阶段讨论。

---

## 背景与核心目标

Phase 7 的 `core/fusion` 负责在单模型 `core/harness` 之上构建**本地多模型席位编排**与**本地 Fusion Drive**：
1. 无论 L1 主控是内置 `StreamBackend`（BYOK / OAuth）还是外置透传 ACP 代理（如 Antigravity `agy`），都能尽可能通过 WittyWorkGo 宿主派发 L2/L3 子席位，获得可观测的步骤追踪与按席位独立的 Token 账本；
2. 利用 **Fresh-Context（清零上下文）+ 跨厂商逆亲和（Anti-Affinity）QualitySampler（QS）+ Runner 实证探针**，将人工多轮“写完→外送独立审查→返工”的闭环内化为受控、可收敛的自动质量防线，同时严防过度挑刺与 Token 失控燃烧。

---

## 议题 1：L1 → L2/L3 主控编排与外置 ACP（如 `agy`）内部子代理收编

- **现状边界**：
  - Track-1 透传型 ACP（如 Antigravity `agy`）允许在内部自行拉起子代理；Phase 3.5 已通过白名单只读侧车 `transcript.jsonl` 实现了真实子代理模型与 Token 采集，但其路由权仍在外部 CLI 内部，无法由 WittyWorkGo 指定不同厂商模型执行 L2/L3。
- **拟议方案**：
  1. **主通路（MCP 引导）**：复用 Phase 4 的 ACP `MCPServers` 注入能力，向 L1 暴露轻量 `fusion_dispatch` MCP 工具，并在 Fusion 系统指令中明确要求 L1 通过 `fusion_dispatch` 派发模块级子任务，而非调用内部私有 `invoke_subagent`。
  2. **零 MCP 降级通路**：当某后端不支持 MCP 注入时，支持结构化 `FusionOrder` 块协议由宿主解析并调度 L2/L3。
  3. **不采用 ACP 权限拦截改写**：标准 ACP `session/request_permission` 回执仅含 `{ outcome, optionId }`，无引导文本字段，且透传 ACP 启动内部子代理可能根本不走权限回调；若外部 ACP 仍绕过 `fusion_dispatch` 自启子代理，则继续沿用 Phase 3.5 的白名单侧车采集与诚实 `Root-session billed` 兜底展示。
- **待讨论点**：
  - `1.1` `fusion_dispatch` 应暴露几个原子工具？（候选：单一 `fusion_dispatch(orders[])` 批量并行派发 + `fusion_status`，还是拆分 `dispatch_coder` / `dispatch_runner` / `dispatch_sampler`？）
  - `1.2` 当 L1 是透传 ACP 时，是否允许在 Fusion 设置中增加「强制偏好 Witty 席位派发（强约束 Prompt）」开关，还是默认在 Fusion 模式下自动注入？

---

## 议题 2：外置 Stdio MCP 回调鉴权与 `Steer` 安全点协调

- **拟议方案**：
  1. 若外部 ACP 仅支持 stdio MCP，需要极薄的进程外 stdio 桥接进程，通过仅环回监听的本地 HTTP/IPC 端点回调 WittyWorkGo Go 宿主，使用每次启动随机生成的 32B Bearer Token 鉴权（严格沿用 Phase 3.5 `--desktop-api` 零未鉴权环回红线）。
  2. `core/session/steer.go` 需感知活跃的 Fusion L2/L3 工单生命周期：当 L1 正在等待一个耗时 60s+ 的 L2 Coder/Runner 工单时，避免在 `12s` `steerSafePointTimeout` 误杀正常执行中的子席位，而是提供「在当前子席位安全点介入 / 中止在途子席位」的明确策略。
- **待讨论点**：
  - `2.1` 用户在 L2 子席位并行执行中途发送 `Steer` 指令时，默认行为应是：**A. 排队等当前在途 L2 回执汇总给 L1 后立刻交接**，还是 **B. 立即取消在途 L2 并把新指示连同已完成的局部进度交给 L1**？

---

## 议题 3：ACP 远端会话恢复的 `(mode, mcpConfigHash)` 指纹

- **问题根因**：
  - 当前 `core/provider/acp/protocol.go` 在 `resumed == true` 续聊时会跳过 `req.Instructions`，避免重复注入撑爆窗口；但用户如果在同一会话内从 `Single` 切到 `Fusion`（或反之），续聊旧 ACP 会话会导致 L1 看不到 Fusion 编排指令或 `fusion_dispatch` MCP 工具。
- **拟议方案**：
  - 远端 ACP 会话缓存键纳入 `(mode, mcpConfigHash)` 指纹；一旦模式切换或注入 MCP 清单变化，自动触发 `session/new`（带精简历史回放 + 新模式指令），确保模式边界 100% 一致。
- **待讨论点**：
  - `3.1` 从 `Fusion` 切回 `Single` 时，是否需要向新会话注入一条简短的 `[Mode switched to Single]` 过渡提示，避免模型继续尝试调用已移除的 `fusion_dispatch`？

---

## 议题 4：按席位独立记账（`BySeat`）与 L2/L3 双后端混合执行

- **现状与缺口**：
  - Phase 3.5 已在 `TokenLedger` 内落地 `ByModel` + `SubInput / SubOutput / SubCached / SubCacheWrite`（精确守恒 `L1 Own = Total - Sub`）。
  - 但在 Phase 7 多席位并发场景下，若「Backend Coder」与「Frontend Coder」共享同一个模型 ID，仅靠 `ByModel` 无法在历史重载后区分两个席位各自的明细。
- **拟议方案**：
  1. 在 `TokenLedger` / `TurnRecord` 扩展 `BySeat map[string]SeatTokenTotals`（含 `Input / Output / Cached / CacheWrite / Reasoning`），实现跨重启、跨 3 轮分页的席位级精准计量。
  2. L2/L3 席位同时支持 `StreamBackend`（走 `core/harness` 单模型引擎）与 `AgentBackend`（外置 ACP 隔离执行，在 Phase 5 将 `remoteSessionID` 迁入 `SessionHeader` 前使用独立键 `<sid>:seat:<seatID>` 避免串话）。
  3. **固定 Schema 回执（Fixed-Schema Receipt）**：L2/L3 席位只向 L1 回传结构化精简回执（改动文件清单、关键 diff 摘要、Runner 客观命令退出码与关键失败片段、遗留风险），严禁将数百 KB 的中间读文件噪音灌回 L1 上下文窗口。
- **待讨论点**：
  - `4.1` `BySeat` 的席位粒度是以「角色席位 ID（如 `go-coder`）」累计，还是以「单次工单 ID（`order_xxx`）」拆分后再按角色汇总？

---

## 议题 5：Plan 完成后的「逆亲和对抗性 QS 终审门控」（核心待议）

> 缘起：Phase 3.5 实战复盘表明，单一上下文写完代码再自测极易受证实偏误（Confirmation Bias）影响，而外部独立模型结合真实运行时探针的对抗审计能精准拦截底层引擎/上下游不变量遗漏；但无停止线的多轮 P2/P3 微雕又会触发 *Fix-Induced Regression*（修 6 个低频边界引入 2 个新边界）与 Token 消耗膨胀。

### 5.1 拟议核心机制
- **触发时机**：仅在**一个完整 Plan 全部步骤执行结束**后触发（不在每次零散单文件编辑后触发，控制成本并覆盖跨模块集成不变量）。
- **Fusion 开关**：在 Fusion 设置页提供独立开关（如 **「Plan 完成后逆亲和终审 / Post-Plan Anti-Affinity Audit」**），支持按需启停；开启时最大轮次上限固定封顶 **`<= 3` 轮**（默认 `3` 轮，或用户可在 `1–3` 之间选择）。
- **唯一自动退出条件**：**只要任一轮审计结果满足 `P0 == 0 && P1 == 0`，立即通过并终止循环**；达到第 `3` 轮上限无论结果如何强制熔断，把剩余争议与证据交给用户拍板。

### 5.2 防“过于对抗性挑刺”的 4 条协议级护栏
为防止逆亲和 QS 为了显得“严格”而将风格建议、主观重构偏好或空口猜测拔高成虚假 P1，拟在协议层（Fixed-Schema Receipt）硬性约束：
1. **证据门控定级（Evidence-Gated P0/P1）**：
   - `P0`：编译/静态门禁失败、崩溃/死锁、安全逃逸/越权、核心数据/账本损坏；
   - `P1`：具备明确代码行号 + 具体触发输入/状态序列的运行期逻辑错误、资源泄漏、状态机卡死或持久化丢失（鼓励并优先联动 Runner 在临时沙盒跑出可复现探针）；
   - **硬规则**：任何缺失明确触发链路或属于“建议抽象/命名优化/理论假设”的意见，协议层强制归为 `P2 / P3`，**不具备触发自动返工的权限**。
2. **`P2 / P3` 非阻断呈现**：
   - `P0 == 0 && P1 == 0` 即刻收尾放行；本轮记录的 `P2 / P3` 以折叠建议列表形式附在最终汇报中，**绝不自动打回 Coder**，由用户自行决定是否点击触发单独微雕。
3. **第 2–3 轮 Delta-Only 收敛作用域**：
   - **第 1 轮**：Fresh-Context 逆亲和 QS 对整个 Plan 的完整 Diff 与受影响不变量做全量终审；
   - **第 2 / 3 轮**：**严格限定只复核「上一轮 P0/P1 是否真正关闭 + 修复补丁本身是否引入新的 P0/P1 回归」**，严禁在第 2/3 轮扩大扫描面去翻未改动老代码的新毛病，从结构上保障 3 轮内单调收敛。
4. **Runner 证伪仲裁（防误报逼坏代码）**：
   - 若 Coder 联合 Runner 实测证明 QS 提出的某条 P1 属于误报（False Positive），允许在回执中附实测输出标记 `disputed_with_evidence` 上交 L1；若复核未达成一致，熔断升级给用户裁决，避免 Coder 为迎合错误审计意见改坏正确实现。

### 5.3 待你进一步思考拍板的开放问题
- `5.1` **默认开关态**：新装 Fusion 默认是 **开启（建议仅对多步 Plan 自动启用，单轮普通问答不触发）**，还是 **默认关闭由用户在 Settings / Fusion 面板手动开启**？
- `5.2` **逆亲和模型池不足时的降级策略**：如果用户当前只配置了**单一厂商**的可用模型（无法满足跨厂商逆亲和），Plan 终审应该：**A. 退化为「同厂商 + Fresh-Context 清零上下文 + 独立对抗提示词」继续执行**，还是 **B. 提示缺少异构模型并跳过终审**？
- `5.3` **单次终审的 Token / 时长预算软上限**：除了「最多 3 轮」，是否需要绑定 Fusion 现有的 `fusionMaxSeconds` / 成本滑块（例如滑块处于偏省流档时自动缩减为最多 1 轮，仅在高可靠档开放满 3 轮）？
- `5.4` **P2 可选一键微雕入口**：当终审 `P0/P1 = 0` 但列出若干实证 `P2` 时，是否在 UI 报告卡片底部提供一个显式的 **「仅修上述 P2（单轮不递归）」** 按钮，让用户一键决策同时避免自动递归失控？
- `5.5` **QS 触发 Runner 沙盒探针的边界**：QS 本身保持只读权限，需要运行复现脚本/探针时统一发工单给 `Runner` 席位在隔离临时目录执行（遵循 Phase 5 `core/sandbox` 约束），绝不赋予 QS 直接写工作区源码的权限——这点是否直接锁死？

---

## 议题 6：成本滑块退化、局部 Diff 采样与共享 Drive 接入

- **拟议方案**：
  1. **成本滑块极简退化**：当 Fusion 偏好滑块拉到最低档（省流/极速模式）时，直接退化为单模型 `core/harness` 直跑，跳过多席位派工与终审开销。
  2. **宿主侧确定性 Diff 采样**：当外部 ACP 席位改动工作区时，由 Go 宿主直接通过 Git Diff 提取确定性变更集喂给 QS，不依赖子代理自报修改列表（防止子代理漏报/瞒报改动）。
  3. **共享 Drive 接入与删除 `package temp`**　项目地图与文件版本沿用 [Drive 的公共能力](harness_p44_loop.md#drive)。Phase 7 负责多模型编排、语义地图与资产流转，完成本地能力对齐后按原计划移除旧桥接目录。
- **待讨论点**：
  - `6.1` Fusion 特有的中间产物如何暂存和回收？遵守[目录和路径预算](layout_spec.md#p44-layout)，避免复制已有工程正文或另建一套文件版本地图。
