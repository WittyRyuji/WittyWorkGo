# Phase 4 架构与实施计划：`core/harness` + `core/tool` 基础工具

> **历史设计 v1**　本文保留 2026-12-22 基于 `baa1314` 的方案、编号和测量依据。阶段边界见 [Harness 总图 v2](harness_design_v2.md)，已交付的装配、重试和预算契约以 [P4.1 规范](harness_p41_prompt.md) 为准。
> **P4.2 更新**　保留 v1 的提案和测量供追溯。第 4、5、9、10、11 节中的原始流程，以及 C1、C15、C16、N6、D4 的旧建议，涉及本地日志、遮蔽水位、读回、即时压缩和停止时，以 [P4.2 正式规范](harness_p42_context.md) 和[验收报告](p42_acceptance_report.md)为准。P4.3 不应沿用旧的 `MaskAt` 转移。
> **P4.4 设计衔接**　[单 Turn 循环](harness_p44_loop.md) 明确 Loop 归属、Router 直接派发、Lattice 步间写回及 Root Capsule 提交。旧稿中的整轮 HotCache 重写和直接派发示例仅保留作历史对照。执行和交付分别见[执行验收](p44_acceptance_report.md)与[桌面交付契约](desktop_design.md#p44-delivery)。
> 依赖基线：[docs/layout_spec.md](layout_spec.md) · [docs/go_style_guide.md](go_style_guide.md) · [docs/guideline.md](guideline.md) · [docs/session_design.md](session_design.md) · [docs/provider_design.md](provider_design.md)
> 约束：`CGO_ENABLED=0`；不新增第三方依赖；`core/harness` 只用标准库；`core/tool` 的第三方依赖仅限 `golang.org/x/text`；`core/session` 不 import `core/harness`。

---

## 1. 范围、非目标与标记约定

### 1.1 本稿覆盖：P4 第一刀

P4 的完整范围见 `docs/HANDOFF.md` 的阶段表。本稿只设计其中的第一刀：

1. **步循环引擎**：原生模型的 Tool Use 循环（`core/harness/loop.go`），以及它和 `core/session` 的接缝。
2. **六个基础工具**：`read`、`list`、`search`、`edit`、`write`、`shell`（`core/tool`）。
3. **读回工具**：由 `core/capsule` 提供定义和执行函数，harness 负责挂载和调度。
4. **权限**：Ask / Auto / Full 三档判定、审批结果处理、`PermissionRouter` 注入、`WriteScope` 守卫。
5. **回合控制**：回合内 Steer 注入、Stop、失败或崩溃后的「继续」。
6. **错误与重试**：结构化错误三元组、自动重试。
7. **持久化**：步边界刷 `hot_cache.json`，回合结束原子提交。
8. **事件**：1008 语义扩展，Harness 域 4001 至 4003。

### 1.2 属于 P4 但不在第一刀

| 项 | 本稿的处理 |
| :--- | :--- |
| `/plan` | 只预留：工具可以返回「结束回合及原因」，停止原因含 `plan` |
| `/goal` | 只预留：外循环位置在 A 层，`RunTurn` 如实返回停止原因 |
| MCP（`auth/mcp.json` 注入） | 只预留：工具集支持多来源且声明顺序固定，MCP 大输出走 T2a |
| `cache/skill/` 斜杠命令展开 | 不涉及 |
| ACP 二进制指纹与握手回退 | 不涉及，ACP 回合路径保持不变 |
| 原生工具与审批卡片、ReviewPane、Plan 勾选、多账号切换、存储维护、locale 迁移 | 只定义后端事件和载荷，界面另行设计 |

### 1.3 非目标

P5 及以后的内容不在本稿讨论：Shell AST 全量分解、MCP 与仓库配置的 SHA-256 pinning、OS 级沙箱、出口闸门、完整的双向 Scrubber、Browser 与 Screen 工具、Fusion。

### 1.4 标记约定

| 标记 | 含义 |
| :--- | :--- |
| 【已有】 | 代码已存在，位置见附录 A |
| 【已定】 | 讨论中由 Ryuji 选定 |
| 【导出】 | 由已定项推出的规则，讨论中提过且未被反对，但没有逐条确认 |
| 【要改】 | 现有行为不适用于原生回合，改法见第 12 节 |
| 【提案】 | 尚未确认，集中在第 15 节 |

正文以「文件加符号」定位代码。行号会过时，统一放在附录 A，基于 `baa1314`。

---

## 2. 分层与接缝

### 2.1 分层图

```text
Layer 4   desktop/service
          组装 TurnSpec，实现 PermissionRouter，转发 witty:interact，外层 Steer 循环（A9）
              |
              |  harness.RunTurn(ctx, sess, spec, emitter)
              v
Layer 2   core/harness  ----------------------->  core/tool    工具实现，不含策略
          A 层：装配、指令拼装、工具集            core/safety  规则键、三档判定
          B 层：loop.go 步循环，实现 session.TurnRunner
              |                                       ^
              |  sess.Send(SendRequest{..., Runner})  |  Runner.RunTurn(TurnRun)
              v                                       |  （A6 回调，接口定义在 session）
Layer 2   core/session  ------------------------------+
          回合外壳 A2 至 A9：状态机、模型切换、HotCache、提交、Steer 队列
              |
              v
Layer 1   core/capsule
          分片、索引、mask、压缩；读回工具的定义和执行函数
              |
              v
Layer 0   core, core/locale, core/provider
```

接缝【已定】：**注入式 Runner**。装配、指令、工具集和以后的 `/goal` `/plan` 外循环在 session 之上；步循环被 session 回调，把产出以 `provider.ModelData` 回吐给 session。

### 2.2 核心架构不变量

1. **session 不认识 harness**。`TurnRunner` 接口定义在 `core/session`，由 `core/harness` 实现，Layer 4 装配。审计规则禁止 `core/session` import `core/harness`。
2. **回合只有一个所有者**。会话锁、状态机、HotCache、提交、Steer 队列都在 session。步循环不直接写盘，唯一例外是大输出经 `TurnRun.StoreOutput` 转手入库（T2a）。
3. **落盘记录等于模型所见**。session 从 `ModelData` 流重建的消息序列，必须和 Runner 首次发给上游的消息序列逐条相等。回合内 mask 只改 Runner 手里的工作副本，不改记录。
4. **每个 tool call 必有一条结果**。成功、失败、被拒、被忽略、未派发、结果未知，六者必居其一。
5. **回合内前缀稳定**。回合内不改指令和工具集，消息只追加。
6. **`core/tool` 不含策略**。工具不 import `core/safety` 和 `core/provider`（现行审计规则如此）。权限由 harness 在调用前判定，`WriteScope` 由 harness 注入。
7. **回合原子**。正常结束时整回合一次 `AppendTurn`。步边界只刷 `hot_cache.json`，不碰 SQLite。T2a 是唯一例外，顺序固定为先入库再刷 `hot_cache.json`。

### 2.3 三层契约

| 层 | 构造位置 | 内容 |
| :--- | :--- | :--- |
| 桌面到 harness：`TurnSpec`（意图） | `desktop/service/session.go` 现有的 `SendRequest` 构造处 | 会话与项目、文本与附件、模型与 Effort、权限档位、偏好快照 |
| harness 到 session：`SendRequest`（成品） | `core/harness/harness.go` | 补上 `Instructions`、`Tools`、`Runner`，其余沿用现有字段 |
| session 到 Runner：`TurnRun` | A6，`core/session/turn.go` 的 `executeTurn` | `provider.Request`、`Caps`、回调函数 |

`TurnSpec` 草图（类型名是提案）：

```go
// core/harness/harness.go
type TurnSpec struct {
    Session    core.SessionID
    ProjectID  string
    Text       string
    Parts      []provider.Part
    ModelID    string
    Effort     string
    Permission PermissionMode // ask, auto, full
    Rules      Rules          // 全局规则、项目规则、回答语言、思考语言
    Limits     Limits         // 偏好快照
}

type Limits struct {
    MaxSteps        int           // 0 表示不限
    RetryLimit      int           // 取 ReconnectLimit
    RetryInterval   time.Duration // 取 ReconnectIntervalSec
    ShellTimeout    time.Duration // 默认值
    ShellTimeoutMax time.Duration // 上限
    InlineTokens    int           // 工具输出内联上限
}
```

`TurnSpec.Permission` 是发起回合时的档位快照，只在没有注入 `PermissionRouter` 时使用（测试、CLI）。注入之后，B7 以 Router 的实时值为准。

`TurnRun` 草图：

```go
// core/session
type TurnRunner interface {
    RunTurn(ctx context.Context, run TurnRun) (TurnOutcome, error)
}

type TurnRun struct {
    Request     provider.Request      // 历史、本回合用户消息、Instructions、Tools
    Caps        provider.Capabilities // 算水位用 ContextWindow；Tools 为 false 时工具集为空
    Emit        provider.EmitFunc     // 回吐 ModelData；session 记账、建记录、转发界面
    Interact    provider.InteractFunc // 审批上抛
    StepDone    func(StepReport) (StepSignal, error)
    StoreOutput func(ctx context.Context, callID, toolName string, statusCode int, ok bool, body []byte) (capsule.ToolReceipt, error)
    Notify      func(kind core.WittyKind, payload any) error
}

type StepReport struct {
    Step int
}

type StepSignal struct {
    Steer       []provider.Part // 待注入的 Steer 用户消息，nil 表示没有
    Yield       bool            // 步边界让出回合（带模型切换的 Steer）
    BudgetUsed  int             // 回合记录已用字节
    BudgetLimit int             // 回合记录字节上限
}

type TurnOutcome struct {
    Reason StopReason // 见 4.4
    Steps  int
}
```

`Request`、`Caps`、`Emit`、`Interact`、`StepDone` 五项是讨论中列过的。`StoreOutput` 和 `Notify` 是写稿时补的，理由见 15.2 的 D3。

---

## 3. 回合外壳（A1 至 A9）

### 3.1 流程

```text
A1  装配 SendRequest            【已定】 harness 备料：指令、工具声明、Runner
 |
A2  会话空闲？                  【已有】 否：返回 Busy。运行中的输入走 Steer，不进这里
 |  是
A3  下沉上一个未完成回合        【已有】 失败或被取消的回合此时才写进 Capsule。Retry 跳过这一步
 |
A4  模型就绪                    【已有】 模型切换、历史清洗、超窗口先压缩
 |
A5  建 HotCache，发 TurnStart   【要改】 建好立刻刷第一次盘，此时只含用户输入
 |
A6  按后端分发                  【已定】 ACP 后端：RunAgent
 |                                       原生模型且注入了 Runner：Runner.RunTurn，进入第 4 节
 |                                       没有 Runner：Stream
A7  回吐数据记账                【要改】 每条 ModelData 过 emitCB，额度规则见 9.3
 |
A8  RunTurn 返回                【已有】 正常：一次 AppendTurn，删 hot_cache.json，发 4003
 |                                       取消或出错：只写 hot_cache.json，发错误事件
A9  还有排队的 Steer？          【已有】 有：用它开下一回合，回 A2。没有：结束
```

回合外壳基本是现有代码。P4 的入口只有 A1 和 A6，另有 A5、A7 两处行为要改。第一刀里 A9 的外层循环留在桌面层不动；`/goal` 落地时，A9 和续跑判定一起收进 harness 的外循环。

### 3.2 A1 装配

A1 只备料，不做条件判断【导出】。条件判断放在 A6，因为 A4 之后才知道最终用哪个模型。

**指令拼装**【已定】：由后端 harness 拼，前端只传偏好值。现状是前端在 `useTurnExecution.ts` 里拼，而全局规则和项目规则本来就存在后端设置里（`GlobalAgentsMd`、`ProjectAgentsMd`）。

- 顺序固定：基础提示词、工具说明、全局规则、项目规则、语言偏好，易变的环境段（工作目录、操作系统与 shell、日期）放最后。
- 每回合重建，不做会话级缓存。拼装是纯函数，输入不变则输出逐字节相同，缓存前缀自然稳定。
- 权限档位不写进提示词。回合中途换档不会改动前缀。

**工具集**【导出】：

- 来源顺序固定：`core/tool` 的六个工具，然后是 Capsule 的读回工具，以后是 MCP。每个来源内部的声明顺序也固定。
- 模型不支持工具（`Caps.Tools` 为 false）时照常走 Runner，只是工具集为空，循环退化成一步。这样重试、软停、错误解释只有一条路径。

**其他由 harness 补齐的部分**：`WriteScope`（默认等于工作目录）、`PermissionRouter`、执行器表。

### 3.3 A6 分发

| 条件 | 路径 | 状态 |
| :--- | :--- | :--- |
| ACP 后端 | `Switcher.RunAgent`，不变 | 【已有】 |
| 原生模型，`SendRequest.Runner` 非空 | `Runner.RunTurn` | 【已定】 |
| `SendRequest.Runner` 为空 | `Switcher.Stream`，纯聊天，不变 | 【已有】 |

---

## 4. 步循环（B1 至 B11）

### 4.1 流程

```text
      Steer 随时到达：只入队，不取消回合，等 B10 来取
      Stop  随时到达：取消 ctx，在途请求中断，工具被杀

 +--> B1   已取消，或步数到上限？   取消：停止
 |     |                            到上限：软停收尾（step_limit）
 |    B2   上下文接近水位？         过 MaskAt：回合内 mask 一次，发 3002
 |     |                            仍过压缩水位：软停收尾（context_limit）
 |    B3   模型请求（流式）         文本、推理、tool call 边收边回吐，usage 按步累加
 |     |
 |    B4   流出错？                 本步零内容且可重试：等待后重发（8.3）
 |     |                            其余：返回错误，回到 A8
 |    B5   有 tool call？           没有，有内容：最终回答，跳到 B10
 |     |   有                       没有，且为空：提示一次，再空则停止（incomplete）
 |    B6   调用合法？               否：不执行，错误回执附 schema，交回模型
 |     |   是
 |    B7   权限判定                 放行、询问、拒绝（第 6 节）
 |     |   放行或已批准
 |    B8   执行工具                 分组并行，1008 发开始、输出、结束（第 5 节）
 |     |
 |    B9   结果回填                 每个 tool call 配一条结果
 |     |
 |    B10  步边界 StepDone(n)       session 刷 hot_cache.json，发 4001；取到 Steer 则发 4002
 |     |
 +-是- B11 继续？                   本步有 tool call，或取到了 Steer：回 B1
       |   否
      停止（done），RunTurn 返回，回到 A8
```

### 4.2 节点规则

| 节点 | 规则 | 状态 |
| :--- | :--- | :--- |
| B1 | 每步开始先查 ctx 和步数。步数到 `MaxSteps` 走软停收尾，以 `step_limit` 结束。`MaxSteps` 默认关闭（现有偏好 `MaxStepsEnabled` false，`MaxSteps` 80）。Stop 仍是硬停 | 【已定】 |
| B2 | 见 10.3 | 【导出】 |
| B3 | 全量历史加工具声明。现有代码对 usage 是覆盖，要改成按步累加 | 【已定】，usage【要改】 |
| B4 | 见 8.3 | 【已定】 |
| B5 | 只问一件事：这次响应里有没有 tool call。Plan 和 Goal 都不在这里判断。空响应追加一条固定提示再请求一次，仍为空则以 `incomplete` 结束 | 【已定】，空响应处理【导出】 |
| B6 | 工具存在，参数 JSON 能解析并通过 schema 检查。不合法就不执行，回执包含出错位置和原因、该工具的参数 schema 和说明（取声明里的同一份文本）。工具名不存在时回可用工具清单 | 【已定】 |
| B6 补充 | 参数因输出上限被截断时，回「参数被截断，请缩小内容或分多次」，不回 schema。同一响应里的调用各判各的，合法的照常执行。连续非法调用达到上限走软停收尾 | 【导出】，上限值【提案】 |
| B7 | 见第 6 节。权限档位在此处实时读取 | 【已定】 |
| B8 | 见第 5 节 | 【已定】 |
| B9 | 每个 tool call 配一条结果。固定文本见 5.10 | 【已定】 |
| B10 | session 的回调：刷 `hot_cache.json`，发 4001，取排队的 Steer。只写文件，不碰 SQLite。第 n 步之后崩溃，前 n 步还在 | 【已定】 |
| B11 | 本步有 tool call 或取到 Steer 则回 B1。工具返回「结束回合」时以它给的原因停止。都没有则以 `done` 停止 | 【已定】 |

### 4.3 软停收尾

软停是一个通用机制【已定】，B1 首先采用，其余触发点复用：

1. 不再执行工具。
2. 追加一条固定指令：不要再调用工具，说明已完成的、未完成的、建议的下一步。
3. 把 `ToolChoice` 设为 none 再请求一轮。这一轮不计步数。
4. 这一轮自己出错或空响应时，退回固定文案。
5. 回合以对应原因正常结束并提交。

用 `ToolChoice` 而不是去掉工具声明：去掉声明会改动请求前缀，这一轮缓存必然失效；而且历史里带着 tool call 却没有声明，三家上游是否都接受没有验证。`provider.Request` 现在没有这个字段，需要新增（第 12 节 C14）。

### 4.4 停止原因

| 原因 | 触发 | 回合状态 |
| :--- | :--- | :--- |
| `done` | 模型给出最终回答，且没有待注入的 Steer | completed |
| `step_limit` | B1 步数到上限后软停 | completed |
| `context_limit` | B2 mask 后仍过压缩水位，软停 | completed |
| `output_limit` | 回合记录字节额度到软停线（9.3） | completed |
| `invalid_calls` | 连续非法调用到上限 | completed |
| `repeat_calls` | 同一调用同参数重复到上限 | completed |
| `incomplete` | 空响应，提示一次后仍为空 | completed |
| `yield` | 带模型切换的 Steer 在步边界让出回合 | completed |
| `plan` | 工具要求结束回合。第一刀只预留 | completed |

取消和出错不走 `TurnOutcome`，由 `RunTurn` 的 `error` 返回，沿用 A8 的现有处理。`done`、`step_limit`、`incomplete`、`plan` 沿用旧版的名字，其余名字是写稿时起的，可以改（15.2 的 D10）。

---

## 5. 工具

### 5.1 清单

| 工具 | 来源 | 分组 | 可并行 | 输出规模控制 |
| :--- | :--- | :--- | :---: | :--- |
| `read` | `core/tool` | 只读 | 是 | 按 token 预算分页 |
| `list` | `core/tool` | 只读 | 是 | 自带条数上限 |
| `search` | `core/tool` | 只读 | 是 | 自带条数上限 |
| 读回 | `core/capsule` | 只读 | 是 | 按 token 预算分页 |
| `edit` | `core/tool` | 写 | 否 | 结果很小 |
| `write` | `core/tool` | 写 | 否 | 结果很小 |
| `shell` | `core/tool` | 执行 | 否 | 4 MiB 硬顶，超内联上限走 T2a |

### 5.2 工具契约

`core/tool` 不能 import `core/provider`，所以工具用自己的类型声明，由 harness 映射成 `provider.ToolDecl`。草图（类型名是提案）：

```go
// core/tool/tool.go
type Spec struct {
    Name        string
    Description string
    Schema      json.RawMessage // 直接映射为 provider.ToolDecl.Parameters
    Group       Group           // 只读、写、执行
}

type Tool interface {
    Spec() Spec
    Parse(args json.RawMessage) (Invocation, error) // B6：得到类型化参数
}

type Invocation interface {
    Access() []Access                                   // B7：声明要读写哪些路径、执行什么命令
    Run(ctx context.Context, env Env) (Result, error)   // B8
}

type Env struct {
    WorkDir    string
    WriteScope WriteScope         // 注入
    Progress   func(chunk string) // 实时输出，只给界面
    Limits     Limits
}

type Result struct {
    Text      string // 模型可见文本的原料，进入 T2
    IsError   bool
    ExitCode  *int
    Truncated bool
    EndTurn   string // 非空表示要求结束回合及原因。第一刀只预留
}
```

「harness 用类型化参数判权限」【已定】落在 `Parse` 和 `Access` 两步上：先解析成类型化参数，再由调用自己声明访问范围，`ask.go` 不解析原始 JSON。

### 5.3 并行

- 相邻的只读调用为一批，最多并行 4 个，结果按原顺序回填【导出】，4 是【提案】。
- `edit`、`write`、`shell` 串行。同文件的 `edit` 不并行【已定】。
- 例：模型一次给出 `read, read, edit, read`，执行顺序是前两个并行，然后 `edit`，然后最后一个 `read`。

### 5.4 输出链路（T1 至 T9）

```text
回合内，每次工具调用
T1   执行并收集输出             【已定】 内存。执行侧硬顶 4 MiB，超出保留头尾并标记截断
T2   超过内联上限？             【已定】 上限 4096 token，用 EstimateTokens 估算
                                         否：直接到 T3。是：先做 T2a
T2a  全量入分片，摘要入索引     【已有】 StoreToolOutput：完整正文和 240 字符摘要，返回回执
T3   生成模型可见文本           【已定】 未超限用原文；超限用头尾节选加回执，总量不超过内联上限
T4   回吐 1008，session 记入回合 【要改】 现状把输入输出各截到 12 KiB；原生来源须原样记入
T5   步边界刷盘                 【已定】 hot_cache.json 整份重写，只含模型可见文本

回合结束之后
T6   提交回合 AppendTurn        【已有】 整回合一条记录，JSON 编码后不得超过 15.9 MiB
T7   下一回合保留什么？         【要改】 ACP 回合维持折叠；原生回合改走 T8
T8   小结果原样，大结果换回执   【已有】 写入 current_context.jsonl。分支已写好，现在被 T7 的条件挡住
T9   更早的回合                 【已有】 到水位后 mask 旧结果；清理分片正文时回执永远保留
```

可见上限【已定】：**4096 token 单一阈值**，不设双阈值。它带来的连锁见 10.1。

T7 最要紧。不改的话，原生回合提交后，下一回合模型只看到一行清单，看不到任何工具结果。

### 5.5 `read`

- 一页不超过内联上限。按现有估算规则，4096 token 约等于 16 KiB 的 ASCII 文本，大致是 250 至 400 行代码，或约 2700 个汉字【导出】。
- 整行返回，带行号（`edit` 按行号定位）。同时给出总行数和下一页的起始行。
- 单行超过一页时截断并标记。
- 解码复用 `DetectAndDecode`。二进制文件拒绝。

### 5.6 `list` 与 `search`

忽略规则【已定】：**调 `git ls-files`**（旧版的做法），不手写匹配器。

直接执行 git 有风险：仓库配置和钩子可以让 git 运行任意程序。所以先做 Git 元数据检查，通过了才调 git【导出】：

- 把旧版的 Git 元数据检查移植到 `core/tool`。它只读 `.git` 里的元数据，不执行 git。`search`、`list` 和 `ask.go` 共用这一份。
- 检查通过时调用 git：带 `--no-optional-locks`，用 `-c core.hooksPath=NUL` 关掉钩子，清掉 `GIT_DIR` 等环境变量，用 `GIT_CONFIG_*` 压掉 6 项配置，限时 3 秒。
- 检查不通过或 git 不可用时，退回固定跳过清单：`.git`、`node_modules`、`__pycache__`、`.venv`、`venv`、`.mypy_cache`、`.pytest_cache`、`dist`、`build`。
- git 返回的每条路径都再校验一次，必须落在根目录内。

`search` 用纯 Go 实现（`regexp` 逐文件扫描，跳过二进制），不依赖外部 `rg`【导出】。两个工具都自带条数上限，保证结果不超过内联上限，超出时说明已截断并建议收窄范围。

这套检查和 P5 的「repo-config SHA-256 pinning」不冲突：这里只判断「现在调 git 是否安全」，P5 做的是「配置变了要重新确认」。

### 5.7 `edit` 与 `write`

`edit`【已定】：

- 两种改法：行范围替换；单行内的 `old_part` 换成 `new_part`。
- 行范围替换要带首行和尾行的文本做校验。不符就拒绝，并返回该位置的当前内容。
- 一次调用可以改多处。所有改动基于同一份快照，自下而上应用，原子生效；任意两处重叠则整体拒绝。
- 无状态：不依赖之前 `read` 的缓存，每次都重新读文件。
- 编码、BOM、换行风格保真。
- 同文件不并行。

校验的运行开销可以忽略：文件本来就整份读入，比对两行是内存操作。真正的成本是 token，每处修改多输出两行，换来的是不会改错位置。

`write`【导出】：整文件写入。新建文件用无 BOM 的 UTF-8；覆盖已有文件时沿用原编码和 BOM，遇到目标编码无法表示的字符就拒绝（`ErrUnrepresentableChar`）。落盘走 CreateTemp、Sync、Close、Rename。

`WriteScope`：

- 可注入的判定接口，默认范围等于工作目录。
- `ask.go` 用它判区内区外。判定前先把路径绝对化并解析符号链接。
- 工具落盘前再查一次。区外路径必须带本次调用的审批放行，否则拒绝。这是为了防住判定和执行之间路径被换掉。

### 5.8 `shell`

【已定】：

- Windows 固定使用 PowerShell 5.1。
- 每次调用起一个新进程，不保留会话状态。stdout 和 stderr 合并。
- 超时由调用参数指定。默认值 120 秒和上限 600 秒做成设置项（现在设置里没有）。
- 超时或 Stop 时杀掉整个进程树。现有 `core/tool/proc_windows.go` 只有隐藏窗口，需要补 Job Object。

一个耦合要记住：已定的「Steer 等工具自己结束」，最长等的就是这个上限。上限调到 1 小时，Steer 就可能等 1 小时，除非按 Stop。

### 5.9 读回工具

【已定】：由 Capsule 提供工具（声明、schema、执行函数），Session 转手，harness 挂载和调度。它不是 `core/tool` 的工具。

- Capsule 可以 import `core/provider`，声明直接用 `provider.ToolDecl`。
- 执行函数基于现有的 `ReadToolReceipt` 和 `ReadRecordBySeq`，按内联上限分页返回正文。
- 代码放进 `core/capsule/history.go`，不新建文件。审计脚本的 `retiredPaths` 禁止 `core/capsule/recall.go` 重新出现。
- 回执文本现在有两种格式：`FormatReceiptText`（带 `recordSeq` 的 JSON）和 `BuildActiveContextMessages` 里的那种（没有序号）。要统一成带 `recordSeq` 的一种，读回工具才有稳定的参数。

### 5.10 固定文本

工具结果里有四种固定文本【导出】。措辞是给模型看的英文常量，实现时定稿：

| 情形 | 何时产生 | 告诉模型什么 |
| :--- | :--- | :--- |
| 未派发 | Stop、软停、Steer 撞审批时，同批里还没开始的调用 | 没有执行，没有副作用 |
| 结果未知 | 已开始执行但被 Stop 杀掉；崩溃恢复时没有结果的调用 | 可能有副作用，先检查现状再决定 |
| 被忽略 | 等待审批时用户发来了新消息 | 没有执行，请求被搁置，仍需要就重新发起 |
| 被拒绝 | 用户拒绝，或策略拒绝 | 没有执行，不要原样重试 |

---

## 6. 权限

### 6.1 判定矩阵

【已定】：harness 用类型化参数算出放行、询问、拒绝三种结果，只有「询问」才走界面。

| 操作 | 范围 | Ask | Auto | Full |
| :--- | :--- | :--- | :--- | :--- |
| `read`、`list`、`search` | 工作区内 | 放行 | 放行 | 放行 |
| `read`、`list`、`search` | 工作区外 | 询问 | 询问 | 放行 |
| `edit`、`write` | `WriteScope` 内 | 询问，可记住 | 放行 | 放行 |
| `edit`、`write` | `WriteScope` 外 | 询问 | 询问 | 放行【导出】 |
| `shell` | 灾难性命令 | 询问 | 询问 | 询问 |
| `shell` | 其他命令 | 命中内置只读白名单或已记住的规则则放行，否则询问 | 沿用 `EvaluateShellPermission` | 放行 |
| 读回工具 | 本会话 | 放行 | 放行 | 放行【导出】 |

- `WriteScope` 外的 Full 档「放行」没有单独确认过，是按 Full 的既有语义类推的。
- 「拒绝」在第一刀只有一个来源【导出】：判定结果是询问，但没有可用的审批通道（`Interact` 为空）。

### 6.2 Ask 档的 shell

【已定】：Ask 档用内置只读白名单，不改 `EvaluateShellPermission`。做法是把「命中白名单」并入它的 `hasExplicitAllowRule` 入参。

白名单条目（规则键由现有的 `ExtractCommandRuleKey` 产出）【导出】：

- `execute:git:status`、`diff`、`log`、`show`、`blame`、`rev-parse`、`ls-files`
- `execute:ls`、`dir`、`get-childitem`、`gci`、`cat`、`type`、`get-content`、`gc`、`pwd`、`get-location`

附带三条规则：

- 配参数黑名单，例如 `git diff --output`、`--ext-diff`。
- 不放 `rg`、`findstr`、`where`。
- 白名单里的 git 条目也要先过 5.6 的 Git 元数据检查，不通过就询问。

带管道的复合命令，`ExtractCommandRuleKey` 返回空，所以 Ask 档一律询问，也不能记住。第一刀不支持拆解管道，那是 P5 的 Shell AST 分解。

### 6.3 审批结果

`ask.go` 负责判定和审批的五种结果：

| 结果 | harness 的处理 |
| :--- | :--- |
| 批准 | 执行 |
| 批准并记住 | 执行，并通过 `PermissionRouter` 写入规则 |
| 拒绝 | 不执行，结果写「被拒绝」 |
| 取消 | 回合已被取消，走 Stop 的路径 |
| 忽略（新增） | 见 7.2 |

### 6.4 `PermissionRouter`

【已定】：桌面层注入，薄封装现有的 `desktop/service/permission_store.go`。草图：

```go
type PermissionRouter interface {
    Policy(sid core.SessionID) string                          // 实时档位
    Allowed(sid core.SessionID, ruleKey string) bool           // 会话级或全局的已记住规则
    Remember(sid core.SessionID, ruleKey string, global bool)  // 批准并记住
}
```

现有代码里对应的能力是 `effectivePermissionPolicy`、`isPermissionAutoApproved`、`recordSessionAllowRule` 和 `recordGlobalAllowRule`。它们的签名和这里不同，所以需要一层薄封装。

询问本身走 `TurnRun.Interact`，最终到桌面的 `awaitInteraction`。那里现在有一段自动放行判定（`shouldAutoApprovePermission`），是给 ACP 请求用的。原生请求已经由 `ask.go` 判过，进来后要直接出卡片，不能再判一次。这需要在 `provider.InteractionRequest` 上加一个来源标记，字段名待定。

接口声明放在哪个包需要你确认，见 15.2 的 D2。

---

## 7. Steer、Stop 与恢复

### 7.1 Steer

【已定】：在步边界注入同一个回合。等工具自己结束，不杀工具。要立刻打断就用 Stop。

- Steer 到达时只入队。B10 的 `StepDone` 取走它，作为 user 消息追加，B11 回到 B1。
- 模型正在输出最终回答时来了 Steer：等流结束，在 B10 注入并继续【导出】。
- 最后一个步边界之后才到的 Steer 不会丢，A9 的现有外层循环会用它开新回合。
- ACP 回合遇到 Steer 走旧路：结束旧回合再开新回合。带模型切换的 Steer 在步边界让出回合（停止原因 `yield`），然后由 A9 用新模型开新回合【导出】。
- 现有的 12 秒安全点超时（`steerSafePointTimeout`）到点会结束回合。它对 Runner 回合不适用，要按来源区分（第 12 节 C18）。

### 7.2 Steer 撞上审批

【已定】：新增「忽略」动作，不复用 cancel 和 deny。

1. Steer 到达，挂起的审批以「忽略」结束。
2. 该调用不执行，结果写「被忽略」。
3. 同批里还没派发的调用标为「未派发」。已经在跑的工具跑完。
4. 步边界注入 Steer，模型看到新消息后自己决定是否重提。

不复用 cancel 的原因：cancel 现在表示回合被取消（`awaitInteraction` 在 ctx 结束时返回它），而忽略之后回合要继续，harness 必须分得清。不复用 deny 的原因：用户并没有拒绝。忽略不写入「记住」规则。审批卡片多一个「已忽略」状态。ACP 侧把忽略映射成 `cancelled`，因为 ACP 回合遇到 Steer 本来就是结束旧回合。

### 7.3 Stop

取消 ctx。在途的模型请求中断，工具被杀，`shell` 连进程树一起杀。缺的结果按 5.10 补上：没开始的是「未派发」，已开始的是「结果未知」。回合记为 cancelled，写入 `hot_cache.json`。

### 7.4 恢复

【已定】：「继续」等于把未完成的回合下沉（`sinkPendingHotCache`）之后开新回合。没有结果的 tool call 补「结果未知」。

粒度是步：步中途崩溃会丢这一步的半截文本和正在跑的工具。

---

## 8. 错误与重试

### 8.1 错误三元组

【已定】：

| 字段 | 内容 |
| :--- | :--- |
| `statusCode` | 稳定错误码，形如 `ERR_*` |
| `errShort` | 本地化的一句话，给用户看 |
| `errSelf` | 原始错误详情 |

- 上游的 HTTP 状态另存一个字段，不占 `statusCode`。
- 界面默认显示错误码和短文案。错误卡片可以展开看脱敏后的详情。不加全局调试开关。
- 现状是压扁的：`ErrorPayload` 只有一个 `Message` 字符串，前端靠正则猜是不是取消。要改成结构化字段。
- 短文案按 `docs/guideline.md` 第 5 节的规定走 `core/locale`，底层只带码。

统一解释器【导出】：一处把各层错误翻译成码、HTTP 状态、短文案键、详情、可否重试、本步是否已有内容。重试逻辑和界面都只读它。位置要低于 session，因为 `ErrorPayload` 是 session 发的。做法是各层错误自己实现一个小接口，解释器只认接口；码和接口放 `core` 根包。这要改 `docs/layout_spec.md` 2.2 节的锁定契约（第 16 节）。

详情的脱敏依赖 Scrubber，而它在 P4 只有钩子，见 15.2 的 D1。

### 8.2 错误码

| 码 | 触发条件 | 自动重试 |
| :--- | :--- | :--- |
| `ERR_NETWORK` | 连接失败 | 本步无内容时重试 |
| `ERR_RATE_LIMIT` | 408、429、流内限流事件 | 同上 |
| `ERR_UPSTREAM` | 500 及以上、流内过载事件 | 同上 |
| `ERR_STREAM_ABORTED` | 本步已有内容后断流 | 不重试，可点「继续」 |
| `ERR_AUTH` | 401、403 | gpt、grok 后端在流开始前刷新一次（已有） |
| `ERR_CONTEXT_LIMIT` | 400、413、422 且判为超窗 | 不重试 |
| `ERR_INVALID_REQUEST` | 其余 400、422 | 否 |
| `ERR_NOT_FOUND` | 404 | 否 |
| `ERR_OUTPUT_LIMIT` | 回合输出超过硬顶 | 否 |
| `ERR_TURN_CANCELLED` | 用户 Stop | 否 |

工具错误不在这张表里。它们作为工具结果回给模型，不是回合错误。

### 8.3 重试

【已定】：复用现有偏好 `ReconnectLimit`（默认 3 次）和 `ReconnectIntervalSec`（默认 5 秒）。这两项设置和界面都在，后端目前没有消费方。

1. 计数单位是一次模型请求，成功即清零。
2. 错误属于网络、限流、5xx，且**本步零内容**时，等设置的间隔后重发同一请求。「零内容」指本步还没有回吐任何文本、推理或 tool call 增量。
3. 上游给了 Retry-After 就取较大者。现在代码里没有解析这个头，要补。封顶值是【提案】。
4. 本步已有内容后断流，不自动续，报 `ERR_STREAM_ABORTED`。已完成的步都在 HotCache 里，用户点「继续」即可。
5. 等待期间发一个事件（4004，【提案】），界面显示「第 2/3 次重试，5 秒后」。等待可以被 Stop 立即打断。
6. 次数设为 0 即关闭。

第 2 条放宽了一个现有约定【已定】：1001 `DataStarted` 现在的语义是「上游已接收，此后禁止盲目重发」，放宽为「本步已有内容才禁止重发」。不放宽的话，流里报的过载和限流永远重试不了。代价是重发会多计一次输入 token。

重试的执行逻辑放 `core/harness/fallback.go`。

链路上现在有四处没接上，都列在第 12 节：回合路径没人读 `IsRetryable`；流内错误一律归为不可重试；`ErrStreamAborted` 定义了没人用；前端的「重试」是手动重发整回合。

---

## 9. 持久化与恢复

### 9.1 HotCache 就是日志

【已定】：回合原子，步边界刷 `hot_cache.json`。不另建事件日志。

| 时点 | 现状 | 第一刀 |
| :--- | :--- | :--- |
| A5 建好 HotCache | 不写盘 | 刷第一次，只含用户输入 |
| 每个步边界（B10） | 不写盘 | 整份重写 |
| 回合失败或取消 | 写盘 | 不变 |
| 提交失败 | 写盘 | 不变 |
| 关闭会话 | 写盘 | 不变 |
| 回合正常结束 | 一次 `AppendTurn`，删 `hot_cache.json` | 不变 |

现状是流式期间零写盘：进程被杀或断电时，连用户这条输入都不在盘上。

写盘是整份重写，不是追加。粗估 80 步、每步结果按内联上限约 16 KiB，回合约 1.3 MB，全程累计写约 50 MB、80 次 fsync。这是估算，没有实测。以后嫌重可以改成每步一行的追加文件，改动只在 session 内部。

### 9.2 形状变更

`HotCache.Assistant` 现在是单条消息，装不下回合中途注入的 Steer。改成有序消息列表【导出】。`TurnRecord.Messages` 本来就是列表，`AppendTurn` 能直接承载。

原生回合的记录形状按上游消息序列原样保存：assistant（推理、文本、tool call），然后 tool（tool result），如此往复，最后是 assistant（文本）。Steer 作为 user 消息插在步边界。

### 9.3 字节额度

这个额度的唯一目的，是保证整回合能写成一条不超过 15.9 MiB 的记录。所以应该按「最终落盘的回合记录」计，不是按「流过的所有字节」计【导出】。

| 情况 | 现状 | 第一刀 |
| :--- | :--- | :--- |
| 文本、推理增量 | 计入 | 不变 |
| tool call 名称和参数 | 计入 | 不变，`write` 的大参数确实要落盘 |
| 工具运行中的实时输出 | 按条目增长量计入，每条封顶 12 KiB | 只给界面，不入记录也不计 |
| 工具结束时的模型可见文本 | 同上 | 入记录并计入 |
| 外存到分片的完整正文 | 没有这条路径 | 不计，它是独立记录 |
| 回合中注入的 Steer（含图片） | 没有这条路径 | 计入 |
| 回合内 mask | 不回收 | 不回收，记录里保留原文 |

超限处理：现状是取消并当错误，回合不提交。多步回合干了 40 步再这样丢掉不合理。改为到软停线走软停收尾并正常提交（软停线是【提案】），硬顶保留做最后防线，对应 `ERR_OUTPUT_LIMIT`。

顺带读到一个缺口：额度按原始字节计，而记录上限检查的是 JSON 编码后的长度，`json.Marshal` 默认把 `<`、`>`、`&` 各转成 6 字节。接近满额且 HTML 很多的回合，可能计数没超，提交却报 `ErrRecordTooLarge`。这是读代码得出的，没有复现，见第 17 节。

### 9.4 大输出的写入顺序

T2a 是「步边界不碰 SQLite」的唯一例外【已定】。顺序固定：先 `StoreToolOutput` 入库，再在步边界刷 `hot_cache.json`。

在两者之间崩溃，分片里会留下一条没人引用的工具输出记录，无害。顺序反过来则会出现指向不存在记录的回执。

---

## 10. 上下文管理

### 10.1 4096 单一阈值的连锁

- `read` 按 token 预算分页（5.5）。
- `search`、`list` 自带上限，不会超。
- 第一刀里只有 `shell` 会走 T2a。以后 MCP 也会。
- T1 至 T9 按 5.4 的图成立，不需要第二个阈值。

### 10.2 回合内 mask

用 Capsule 现有的规则：达到 256 token 的旧工具结果换成 `[masked]` 摘要，模型需要时重跑工具【导出】。保留最近几步不 mask，步数是【提案】。

- 现有的 `MaskOldToolResults` 绑在 `current_context.jsonl` 上，要把 mask 抽成纯函数，Runner 才能对内存里的消息用。
- 只改 Runner 手里的工作副本。落盘记录保留原文（不变量 3）。
- 每次 B2 判断里最多 mask 一次，随后直接看压缩水位。

### 10.3 超限兜底（B2）

【导出】：

1. 每步开始估算请求的 token 数。
2. 超过 `MaskAt`（默认 50%）就做一次回合内 mask，发 3002。
3. mask 之后仍超过压缩水位（`CompactAt`，默认 85%）就软停，原因 `context_limit`。回合正常提交，下一回合开头在 A4 压缩。
4. 上游仍然拒绝，就以 `ERR_CONTEXT_LIMIT` 结束。

回合内自动压缩再续跑，留到 `/goal` 的外循环去做。自动压缩被关掉时第 3 步怎么办没有谈过，见 15.2 的 D4。

### 10.4 回合开头的 mask

`prepareModelBeforeSend` 里回合开头的 mask 参数现在是写死的（保留 2 条、最小 256 token），没有接 `MaskKeep` 和 `MaskAt` 偏好。P4 范围里有「`maskAuto` enforcement」，要接上（第 12 节 C15）。

---

## 11. 事件号规划

【已定】：工具执行复用 1008，按 `callID` 配对。Harness 域新增 4001 至 4003。回合内 mask 沿用 3002。审批沿用 `witty:interact`。

| Kind | 常量（新增的是提案名） | 状态 | 载荷 | 发出方 |
| :---: | :--- | :--- | :--- | :--- |
| 1008 | `KindModelToolProgress` | 已有，语义扩展 | `ToolProgress`，补退出码和截断标记 | Runner 经 `Emit` |
| 3002 | `KindCapsuleMasked` | 已有，新增回合内来源 | `CapsuleMaskedPayload` | Runner 经 `Notify` |
| 4001 | `KindHarnessStep` | 新增 | 回合序号、步序号 | session，在 `StepDone` 里 |
| 4002 | `KindHarnessSteered` | 新增 | 回合序号、步序号、`clientMessageId` | session，在 `StepDone` 里 |
| 4003 | `KindHarnessStopped` | 新增 | 回合序号、停止原因、步数 | session，在 A8 |
| 4004 | `KindHarnessRetry` | 【提案】 | 第几次、上限、等待秒数、错误码 | Runner 经 `Notify` |

- 1008 的终态条目带模型可见文本，它进入回合记录。运行中的条目带实时输出，只给界面。
- 新增载荷的结构体放在 `core/session`，和 `ErrorPayload` 一起放 `stream.go`。session 不能 import harness，而 3002 的载荷 `CapsuleMaskedPayload` 现在也定义在 session 包里（`switch.go`）。
- `DomainTool`（5000 段）已经预留，第一刀不用。
- 两处注释要同步：1001 的「此后禁止盲目重发」，1008 的「外部 ACP」。`core/core.go` 和 `core/provider/provider.go` 各有一份。

---

## 12. 需要改动的现有行为

行号见附录 A。阶段编号对应第 14 节。

| 编号 | 位置 | 现状 | 改法 | 阶段 |
| :--- | :--- | :--- | :--- | :---: |
| C1 | `capsule.BuildActiveContextMessages` | assistant 消息同时含 call 和 result 就整段折成不超过 1 KiB 的清单。注释的意图是折叠 ACP、保留原生，但条件写宽了 | 折叠只对 ACP 来源生效 | 1 |
| C2 | `executeTurn` 的 `emitCB`，`DataToolProgress` 分支 | 进度条目的输入输出各截到 12 KiB。这是提交 `10868c7` 为 ACP 轨迹引入的 | 原生来源原样记入 | 1 |
| C3 | `executeTurn` 的输出额度 | 只增不减，实时输出也计入，超限即取消报错 | 按 9.3 的规则记账，超限改软停 | 1 |
| C4 | `appendShardRecordLocked` 与额度记账 | 额度按原始字节计，上限检查按 JSON 编码后长度 | 先写复现测试，再让两边口径一致 | 1 |
| C5 | `persistHotCacheAtomic` 的调用点 | 只有失败、提交失败、关闭会话三处，流式期间零写盘 | A5 首刷，每个步边界刷 | 1 |
| C6 | `HotCache.Assistant` | 单条消息 | 改成消息列表 | 1 |
| C7 | `emitCB` 的 `DataUsage` 分支 | 覆盖 | 按步累加 | 1 |
| C8 | `session.ErrorPayload`；前端 `streamReducer.ts` | 只有 `Message`，前端用正则猜取消 | 结构化三元组，前端按码判断 | 1 |
| C9 | `wire` 三个解码器的流内错误 | 一律不可重试。Responses 和 Chat 没有状态码，Gemini 带了状态码但同样不可重试 | 流内限流和过载归类并标可重试 | 1 |
| C10 | `provider.ErrStreamAborted`、`provider.IsRetryable`、`ReconnectLimit`、`ReconnectIntervalSec` | 类别没人用；回合路径没人读可重试标记；两项偏好后端没有消费方 | 接进 `fallback.go` | 1 |
| C11 | provider 的 HTTP 层 | 不解析 Retry-After | 解析并带进错误 | 1 |
| C12 | 1001、1008 的注释 | 「禁止盲目重发」「外部 ACP」 | 按 8.3 和第 11 节改写 | 1 |
| C13 | `provider.InteractionAction`；桌面 Steer 路径；ACP 解码 | 没有「忽略」。桌面在 Steer 时回 `ActionDeny` | 新增 `ActionIgnore`，桌面改回忽略，ACP 映射为 `cancelled` | 3 |
| C14 | `provider.Request`；`wire` 三个编码器 | 没有 `ToolChoice`。Responses 和 Chat 写死 `auto`，Gemini 没有这个字段 | 新增字段，三家都编码 | 1 |
| C15 | `prepareModelBeforeSend`；`Capsule.MaskOldToolResults` | 回合开头 mask 参数写死；mask 绑在文件上 | 接 `MaskKeep`、`MaskAt`；抽出纯函数 | 1 |
| C16 | `capsule.FormatReceiptText` 与 `BuildActiveContextMessages` | 两种回执格式 | 统一成带 `recordSeq` 的一种 | 3 |
| C17 | 前端 `useTurnExecution.ts` | 前端拼指令 | 后移到 harness，前端只传偏好值 | 1 |
| C18 | `Session.Steer` | 有在途工具时最多等 12 秒，到点结束回合 | Runner 回合只入队，不触发安全点 | 3 |
| C19 | 桌面 `awaitInteraction` | 进来先做自动放行判定 | 原生请求跳过，直接出卡片 | 3 |
| C20 | `core/tool/proc_windows.go` | 只有隐藏窗口 | 补 Job Object 杀进程树 | 3 |
| C21 | `desktop/service/session.go` 的发送路径 | 直接构造 `SendRequest` 调 `sess.Send` | 改为构造 `TurnSpec` 调 harness | 1 |

---

## 13. 文件清单与公开契约

### 13.1 `core/harness/`（`package harness`，Layer 2）

文件名是 `docs/layout_spec.md` 已经锁定的六个，不新增。

| 文件 | 内容 | 阶段 |
| :--- | :--- | :---: |
| `harness.go` | 契约头：`TurnSpec`、`Limits`、`Rules`、`StopReason`、`PermissionRouter`、Scrubber 钩子；入口 `(*Harness).RunTurn`；指令拼装纯函数 | 1 |
| `router.go` | 工具集装配：多来源合并、固定顺序、`core/tool` 的 `Spec` 到 `provider.ToolDecl` 的映射、执行器表 | 1 |
| `loop.go` | 实现 `session.TurnRunner`，B1 至 B11 | 1 |
| `ask.go` | 权限判定和审批结果处理。阶段 1、2 只有放行和拒绝两态，阶段 3 补上询问 | 1 至 3 |
| `fallback.go` | 重试与等待、软停收尾、固定文本 | 1 |
| `plan.go` | 预留给 Plan 工具和 Goal 外循环。第一刀不写逻辑 | 预留 |
| `harness_test.go` | 汇总单测 | 1 |

### 13.2 `core/tool/`（`package tool`，Layer 1）

现有文件：`tool.go`、`encoding.go`、`media.go`、`proc_windows.go`、`proc_other.go`。新增文件名是提案（15.2 的 D11）。

| 文件 | 内容 | 阶段 |
| :--- | :--- | :---: |
| `tool.go` | 扩充契约：`Spec`、`Tool`、`Invocation`、`Env`、`Result`、`Access`、`WriteScope` | 1 |
| `read.go` | `read` | 1 |
| `list.go` | `list`、`search`、文件清单获取 | 1 |
| `git.go` | Git 元数据检查、受限的 `git ls-files` 调用 | 1 |
| `edit.go` | `edit`、`write` | 2 |
| `shell.go` | `shell` | 3 |
| `proc_windows.go` | 补 Job Object | 3 |

### 13.3 其他包的契约变更

| 包 | 变更 |
| :--- | :--- |
| `core` | 注册 4001 至 4003 事件常量；错误码与解释接口 |
| `core/locale` | 错误短文案的键 |
| `core/provider` | `Request.ToolChoice`；`ActionIgnore`；`ToolProgress` 补退出码和截断标记；`InteractionRequest` 加来源标记；流内错误分类；Retry-After |
| `core/capsule` | mask 纯函数；读回工具；回执格式统一；C1 |
| `core/session` | `TurnRunner`、`TurnRun`、`StepReport`、`StepSignal`、`TurnOutcome`；`SendRequest.Runner`；`HotCache` 形状；写盘点；额度记账；Harness 域载荷；结构化 `ErrorPayload` |
| `core/safety` | 新增内置只读白名单的查询函数。`EvaluateShellPermission` 不改 |
| `desktop/service` | 构造 `TurnSpec`；实现 `PermissionRouter`；Steer 回忽略；shell 超时两项设置 |

---

## 14. 分步实施与验收门禁

【已定】：分三段，每段都要过门禁。每段都跑 `scripts/verify_gates.ps1` 的全部门禁，另加下面的专项测试。专项测试按反例来写，不只测顺利路径。

在阶段 3 之前，判定结果为「询问」的调用一律按拒绝处理【导出】。

### 阶段 1：契约、循环、只读工具

范围：第 13 节标为 1 的全部内容。

专项测试：

1. 用脚本化的假后端驱动多步回合，session 记录的消息序列和 Runner 发给上游的逐条相等（不变量 3）。
2. 非法调用、未知工具名、参数截断，每个 tool call 都拿到结果（不变量 4）。
3. 第 n 步 `StepDone` 之后丢掉内存状态，从 `hot_cache.json` 恢复，前 n 步完整；「继续」后缺失的结果补成「结果未知」。
4. 重试：零内容的可重试错误重发到上限后失败；已有内容不重发；等待中 Stop 立即返回；次数为 0 时不重试。
5. 软停：步数上限、连续非法调用、连续两次空响应，各自以对应原因正常提交。
6. C1 的回归：原生回合提交后，下一回合的上下文里还有工具结果；ACP 回合仍然折叠。
7. C2 的回归：原生来源 20 KiB 的结果原样落盘；ACP 来源仍然截断。
8. C4 的复现：构造大量 `<`、`>`、`&` 的回合，额度和 `ErrRecordTooLarge` 不脱节。
9. `read`：整行分页、总行数、下一页起点、超长单行、GB18030 文件、二进制拒绝。
10. `list`、`search`：元数据检查不通过时退回固定跳过清单；返回路径都在根目录内；git 超时。
11. `ToolChoice` 为 none 时三家 `wire` 的编码结果。

### 阶段 2：`edit`、`write`、`WriteScope`

专项测试：

1. `edit`：首尾行不符则拒绝并返回当前内容；多处改动基于同一快照；重叠整体拒绝；中途失败文件不变。
2. `edit`：BOM、CRLF、GB18030 文件改完后编码和换行不变。
3. 同文件的两个 `edit` 串行执行。
4. `write`：新建文件是无 BOM 的 UTF-8；覆盖沿用原编码；不可表示的字符被拒绝。
5. `WriteScope`：区外路径、`..` 穿越、符号链接或 junction 指向区外。

### 阶段 3：`shell`、权限、Steer 注入

专项测试：

1. `shell`：超时杀掉整个进程树（子进程再起子进程）；Stop 同样；超过 4 MiB 时保留头尾。
2. T2a：在入库和刷 `hot_cache.json` 之间注入崩溃，恢复后没有悬空回执。
3. 权限矩阵逐格做表驱动测试；灾难性命令在 Full 档仍然询问；白名单的参数黑名单；管道命令在 Ask 档询问。
4. 审批的五种结果。
5. Steer 撞审批：该调用被忽略，同批未派发，在跑的跑完，Steer 注入。
6. Steer：步边界注入同一回合；最终回答期间到达；最后一个步边界之后到达；带模型切换。
7. 读回工具：按回执分页读回正文。
8. 桌面端走查：工具卡片、审批卡片、错误卡片展开详情。

---

## 15. 待批注

### 15.1 带数值的提案

这些数值没有逐项确认。「依据」一栏如实写了来源。

| 编号 | 项 | 提案值 | 依据 | 用在 |
| :--- | :--- | :--- | :--- | :--- |
| N1 | 回合输出额度的软停线 | 80% | 自定，没有实测 | 9.3 |
| N2 | 连续非法调用软停 | 3 次 | 自定 | B6 |
| N3 | 只读工具并行上限 | 4 | 旧版 `MAX_PARALLEL_READS = 4` | 5.3 |
| N4 | 同一调用同参数连续重复 | 3 次提醒，6 次软停 | 3 来自旧版 `REPEAT_AFTER`，6 是自定 | B9 |
| N5 | Retry-After 封顶 | 60 秒 | 自定 | 8.3 |
| N6 | 回合内 mask 保留最近步数 | 2 步 | 对齐回合开头现在写死的「保留 2 条」 | 10.2 |
| N7 | `.git` 目录内的写入 | Ask、Auto 档一律询问 | 自定 | 6.1 |
| N8 | `edit` 超长行的比对长度 | 前 200 字符 | 自定 | 5.7 |

N6 另有一个问题：`MaskKeep` 偏好（默认 1）现在后端没有消费方，单位也没有定义。回合内是否复用它，需要你定。

### 15.2 待定项

| 编号 | 问题 | 我的建议 |
| :--- | :--- | :--- |
| D1 | Scrubber 在 P4 做到哪一步。`core/` 里现在没有任何 Scrubber，HANDOFF 把 P4 写成「钩子」，完整实现在 P5。但已定的「错误卡片可展开看脱敏详情」依赖它 | P4 定义钩子，并由桌面层注入一个最小实现：对进程已知的密钥做精确匹配遮蔽，加上请求头模式遮蔽。P5 换成完整版。没有注入时不显示详情 |
| D2 | `PermissionRouter` 接口声明在哪个包。`docs/layout_spec.md` 的目录注释把它列在 `core/tool` | 放 `core/harness`，唯一的消费方是 `ask.go`。需要同步 layout_spec |
| D3 | `TurnRun` 比讨论时多了 `StoreOutput` 和 `Notify` 两个字段 | 保留。前者是「大输出回合中途入库」这个已定例外所必需的。后者用于只有 Runner 才知道的事件（回合内 mask、重试等待） |
| D4 | 自动压缩被关掉时，B2 在压缩水位上怎么办 | 不软停，照常请求。上游拒绝就以 `ERR_CONTEXT_LIMIT` 结束 |
| D5 | Runner 回合失败后的「重试」。现有 Retry 用原始输入从头重跑，已完成的步会从记录里消失，而磁盘上的改动还在 | 回合已有完成的步时，界面只给「继续」，不给「重试」 |
| D6 | `edit`、`write` 的「记住」记到什么粒度 | 会话级，按工具分两个规则键，范围限于 `WriteScope` 内 |
| D7 | 升级时磁盘上可能有旧形状的 `hot_cache.json` | 读取时转换一次，不丢用户的未完成回合 |
| D8 | `SearchHistory` 要不要也作为工具暴露给模型 | 第一刀不暴露，只做按回执读回 |
| D9 | 非 Windows 平台的 shell 选哪个 | 第一刀只保证能编译，不进验收 |
| D10 | 4.4 里新起的停止原因名 | 按表里的名字 |
| D11 | 13.2 里 `core/tool` 的新文件名 | 按表里的名字，随后同步 layout_spec |

---

## 16. 文档与门禁同步

本稿不改这些文件。实现获批后按阶段同步：

| 文件 | 要同步的内容 |
| :--- | :--- |
| `docs/HANDOFF.md` | P4 的进度和下一步 |
| `docs/layout_spec.md` | 2.2 节 `core` 契约加错误码与解释接口；`core/tool` 的新文件；`PermissionRouter` 的位置（D2） |
| `docs/layout_spec.md` | 2.3 节分层表写着「`tool` may import `safety` & `sandbox`」，而 `scripts/audit_repo.go` 只允许 `core/tool` import `core`、`core/locale` 和自己的子包。本稿按审计规则设计，两处需要对齐 |
| `docs/session_design.md` | `TurnRunner` 接缝；`HotCache` 的形状和写盘点；额度规则 |
| `docs/provider_design.md` | `ToolChoice`；`ActionIgnore`；1001 和 1008 的语义；`ToolProgress` 新字段 |
| `scripts/audit_repo.go` | `core/harness` 已注册，本稿的设计不需要新规则 |

---

## 17. 未验证项

| 编号 | 内容 | 影响 |
| :--- | :--- | :--- |
| U1 | 三家上游对 `ToolChoice` 为 none 的实际表现没有实测 | 软停收尾（4.3）。阶段 1 要先测 |
| U2 | 旧版注释称 `git status`、`git diff` 刷新索引时会运行默认钩子目录里的 `post-index-change`（基于 Git 2.50.1.windows.1）。本机没有重测 | 5.6 的检查强度和 6.2 的白名单 |
| U3 | 步边界整份重写的成本（约 50 MB 累计、80 次 fsync）是估算 | 9.1 |
| U4 | Git 元数据检查的移植量（500 至 600 行 Go 加测试）是估算 | 阶段 1 的工作量 |
| U5 | JSON 转义导致 `ErrRecordTooLarge` 的缺口只是读代码得出的，没有复现 | C4 |
| U6 | 错误解释器放 `core` 根包，还没有对照锁定契约逐条核对 | 8.1 |
| U7 | PowerShell 5.1 子进程输出的编码取决于控制台代码页，如何稳定解码没有实测 | 5.8。实现前要在临时沙箱里验证 |
| U8 | `baa1314` 刚把桌面词条搬到 `desktop/ui/locale`。错误短文案的词条具体落在哪个目录，没有核对 | 8.1 |

---

## 附录 A：证据行号（基于 `baa1314`）

| 结论 | 位置 |
| :--- | :--- |
| P4 范围原文 | `docs/HANDOFF.md:120` |
| harness 锁定的六个文件名 | `docs/layout_spec.md:173` |
| `core/tool` 目录注释（含 `PermissionRouter`） | `docs/layout_spec.md:176` |
| 分层表 | `docs/layout_spec.md:233-239` |
| `core/tool` 的 import 规则 | `scripts/audit_repo.go:277-279`、`310-313` |
| `core/session` 的 import 规则 | `scripts/audit_repo.go:326-329` |
| `core/harness` 的 import 规则 | `scripts/audit_repo.go:273`、`330-333` |
| `retiredPaths` | `scripts/audit_repo.go:40-60` |
| 事件域与事件号 | `core/core.go:44-55`、`59-141` |
| 1001、1008 注释 | `core/core.go:67-69`、`88-90`；`core/provider/provider.go:36-38`、`57-59` |
| 审批动作常量 | `core/provider/provider.go:143-149` |
| `provider.Request` | `core/provider/provider.go:217-227` |
| `ToolDecl`、`ToolCall` | `core/provider/provider.go:287-300` |
| `ToolProgress` | `core/provider/provider.go:315-322` |
| `Capabilities` | `core/provider/provider.go:368-378` |
| `InteractionRequest` | `core/provider/provider.go:420-426` |
| 错误类别、`Error` 结构 | `core/provider/error.go:31-40`、`51-59` |
| `ClassifyHTTPStatus`、`IsRetryable` | `core/provider/error.go:123-159`、`163-169` |
| 流内错误 | `core/provider/wire/responses.go:491-503`；`chat.go:271-277`；`gemini.go:292-299` |
| `tool_choice` 写死 | `core/provider/wire/responses.go:39`、`228`；`chat.go:38`、`217` |
| ACP 把 cancel 映射为 `cancelled` | `core/provider/acp/stream_decode.go:737-740` |
| `SendRequest` | `core/session/session.go:145-159` |
| `HotCache` | `core/session/hot_cache.go:48-68` |
| `writeHotCacheAtomic` 及其包装 | `core/session/hot_cache.go:98`；`core/session/turn.go:62` |
| HotCache 写盘点 | `core/session/turn.go:885`、`949`；`core/session/session.go:382` |
| `sinkPendingHotCache` | `core/session/turn.go:263` |
| `executeTurn` | `core/session/turn.go:340` |
| A2 至 A5 | `core/session/turn.go:357`、`413`、`421`、`448` |
| 额度与 12 KiB 常量 | `core/session/turn.go:514-518` |
| `emitCB` | `core/session/turn.go:570` |
| 进度条目截断 | `core/session/turn.go:672-691` |
| usage 覆盖 | `core/session/turn.go:741-744` |
| A6 分发、超限报错 | `core/session/turn.go:758-768` |
| A8 | `core/session/turn.go:852` |
| 提交时投影活跃上下文 | `core/session/turn.go:916` |
| `ErrorPayload` | `core/session/stream.go:84-86` |
| `Session.Cancel`、12 秒超时、`Session.Steer` | `core/session/steer.go:25`、`44`、`66-99` |
| 回合开头 mask 参数写死 | `core/session/switch.go:154-172` |
| 4 MiB、4096 token 常量 | `core/capsule/capsule.go:51`、`55` |
| `AppendTurn`、`StoreToolOutput`、`FormatReceiptText` | `core/capsule/capsule.go:446`、`530`、`675-681` |
| `EstimateTokens` | `core/capsule/history.go:116` |
| `BuildActiveContextMessages` 的注释与折叠条件 | `core/capsule/history.go:177-181`、`253` |
| 原生分支与无序号回执 | `core/capsule/history.go:307-320` |
| `MaskOldToolResults`、`SearchHistory` | `core/capsule/history.go:394`、`644` |
| 读取接口 | `core/capsule/shard.go:128`、`139`、`154` |
| 记录上限检查 | `core/capsule/shard.go:218-226` |
| 规则键、复合命令判定、三档判定 | `core/safety/safety.go:128`、`35`、`384-404` |
| 偏好字段与默认值 | `desktop/service/settings.go:220-229`、`248-249`；`desktop/service/prefs_normalize.go:98-113` |
| 桌面 `SendRequest` 构造、外层 Steer 循环 | `desktop/service/session.go:625`、`645-694` |
| Steer 时回 `ActionDeny` | `desktop/service/session.go:730-755` |
| `awaitInteraction` 的自动放行与 ctx 结束分支 | `desktop/service/permission_store.go:108`、`149-150` |
| 前端拼指令 | `desktop/ui/src/hooks/useTurnExecution.ts:205-216` |
| 前端正则猜取消 | `desktop/ui/bridge/streamReducer.ts:1231-1240` |
| 「重连设置 (P4+)」界面 | `desktop/ui/component/settings/SessionsTab.tsx:559` |
| 本地化规定 | `docs/guideline.md:52-53` |

## 附录 B：旧版参考（`D:\Development\WittyCode`，只读）

这些是设计时参考过的旧版实现，不是本仓库的依赖。

| 内容 | 位置 |
| :--- | :--- |
| 并行上限、重复检测、固定文本、输出上限 | `core\harness\command_call.py:33-48`、`325-339` |
| 步循环：Steer 续跑、空响应、重试与恢复 | `core\harness\runtime.py:328-330`、`351-363`、`405-470` |
| 默认值：步数 80、重连间隔 30 秒、最多 5 次 | `core\config.toml` |
| 只读白名单 | `core\harness\permissions.py:204-215`、`302-374` |
| Git 元数据检查与环境清理 | `core\tool\git_metadata.py`；`core\tool\git_environment.py`；`core\tool\file_inventory.py:24-87` |
| 按引用读回、读回工具 | `core\tool\read_output.py`；`core\harness\recall_tool.py` |
| 软停文案 | `core\harness\stop_note.py` |
| Goal 外循环、Plan | `core\session\goal.py`；`plan_mode.py` |
