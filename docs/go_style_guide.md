# Go 工程与架构代码规范（Google Go Style 定制版）

本规范基于 **Google Go Style Guide** 与 **Effective Go** 提炼，针对跨平台系统软件（Windows / macOS / Rocky Linux 9.x）及多代理协作工程定制。核心目标：**原生高效率、白话级可读性、严肃克制的单向架构、零炫技代码**。

---

## 1. 五大核心准则（按优先级排序）

当两条写法产生冲突时，严格按以下先后顺序取舍：

1. **清晰性（Clarity）**：读者一眼就能看清代码**在做什么**以及**为什么这么做**，拒绝隐藏魔法。
2. **简单性（Simplicity）**：用最朴素的机制解决问题。能用普通函数就不建结构体，能用基础切片就不套复杂泛型。
3. **精炼性（Conciseness）**：提高信噪比，砍掉重复废话前缀，但绝不为了“省行数”把多步逻辑硬塞进一行。
4. **可维护性（Maintainability）**：依赖显式传入，修改局部实现绝不牵连无关模块。
5. **一致性（Consistency）**：全库排版、命名、错误处理手法如同出自一人之手。

---

## 2. 目录、包（Package）与文件规范

### 2.1 包与文件夹（1:1 严格绑定）
- **纯小写单数名词**：包名只用一个纯小写英文单数单词，**禁止驼峰、禁止下划线**。
  - ✅ `provider`、`session`、`sandbox`、`tool`、`memory`
  - ❌ `Providers`、`chat_session`、`openAI`
- **禁止“垃圾桶包名”**（Google Go 铁律）：**严禁**创建 `util`、`utils`、`common`、`misc`、`helper`、`types`、`models` 这类语义模糊的大杂烩目录。按真实职责命名（如 `token`、`pathcheck`、`sse`）。
- **禁止按语法词性横切文件**：同一个包内按**业务职责**拆文件（`client.go`、`auth.go`、`sse.go`），**严禁**拆成 `structs.go`、`interfaces.go`、`consts.go`。
- **单向无环依赖**：依赖方向只能自上而下（如 `cmd -> session -> harness -> provider`）。父包定契约，子包去实现，父包绝不反向导入子包。

### 2.2 文件命名与跨平台隔离
- **一律全小写 `snake_case.go`（子模块前缀在前、严禁重复包名）**：
  - 每个包固定以 **`<packageName>.go`** 作为类似 `.h` 的清爽总契约入口（放核心对外接口、领域常量注册表、包级哨兵错误），紧跟唯一的聚合单测 **`<packageName>_test.go`**。
  - 包内其余业务文件直接按职责命名（如 `index.go`、`shard.go`、`history.go`、`stream.go`），**严禁重复所在包名作前缀**（例如 `capsule/` 下写 `shard.go` 而非 `capsule_shard.go`）。只有当包内同一子模块有多个关联文件时，才按 **`<submodule>_<role>.go`** 聚簇排序（如 `core/` 下的 `data_local.go`、`data_witty.go`、`id_codec.go`，或 `acp/` 下的 `locate_windows.go`、`locate_unix.go`）。禁止大写文件名（避免 Windows/macOS 与 Rocky Linux 文件系统大小写敏感度不一致引发 Git 冲突）。
- **编译期平台隔离**：核心层保持 `CGO_ENABLED=0`。涉及操作系统底层差异时，**严禁**在通用业务代码中散落运行时系统判断，统一使用编译器保留后缀隔离：
  - `xxx_windows.go`（Windows 10/11）
  - `xxx_darwin.go`（macOS）
  - `xxx_linux.go`（Rocky Linux 9.x）
- **路径拼接**：本地磁盘路径一律使用 `filepath.Join`（自动适配 `\` 与 `/`）；URL 与协议路径才使用 `path.Join`。

---

## 3. 命名铁律（文件外小写，文件内纯驼峰）

| 类别 | 规则 | 正确示例 (`Good`) | 错误示例 (`Bad`) |
| :--- | :--- | :--- | :--- |
| **跨包公开标识符** | 大驼峰 `PascalCase`（**严禁下划线**，含常量） | `RunTurn`、`MaxSteps`、`EventStream` | `run_turn`、`MAX_STEPS` |
| **包内私有标识符** | 小驼峰 `camelCase`（**严禁下划线**） | `checkToken`、`apiKey`、`maxSteps` | `check_token`、`api_key` |
| **专有缩写词** | `ID`、`URL`、`HTTP`、`JSON`、`SSE`、`MCP`、`API`、`ACL` **整体同大或同小** | `UserID`、`userID`、`baseURL`、`readSSE`、`httpClient` | `UserId`、`BaseUrl`、`ReadSse` |
| **消除重复（No Stutter）** | 包名已表达的词，内部类型和函数**绝不重复** | `openai.Client`、`openai.New()`、`session.Store` | `openai.OpenAIClient`、`openai.NewOpenAI()` |
| **读取器（Getter）** | Go **不加 `Get` 前缀**；修改器才加 `Set` | `s.Owner()`、`s.SetOwner(u)` | `s.GetOwner()` |
| **构造与值类型包级函数** | 构造函数统一 **`New<Type>`**；纯值类型的校验/解析/转换函数统一 **`<Type><Action>`**（便与 IDE 按主体前缀 Tab 联想，且所有 `*Validate` 统一返回 `error`） | `NewDataWitty`、`DataWittyValidate`、`SessionIDParse`、`SessionIDValidate`、`WittyKindToDomain` | 裸 `Validate()`、返回 `bool` 与 `error` 混杂的 `Valid*` |
| **方法接收者（Receiver）** | 1~2 个小写字母（取类型首字母），**禁用 `this` / `self`** | `func (c *Client) Stream(...)` | `func (self *Client) Stream(...)` |

> [!IMPORTANT]
> 同一个结构体的所有方法，接收者名称和指针形态必须保持一致（例如 `Client` 只要有一个方法用了 `(c *Client)`，其余方法统一用 `(c *Client)`，不要混用值与指针或一会儿叫 `c` 一会儿叫 `cli`）。

---

## 4. 语法克制与排版红线

1. **一行只干一件事**：
   - 禁止在一行内堆叠多个变量赋值（如 `a, b = 1, "ok"`，多返回值接收除外）。
   - 禁止多层括号嵌套调用（如 `run(parse(clean(fetch(id))))`），拆成有明确意义的中间变量分步书写。
2. **快乐路径靠左对齐（Happy Path Left-Aligned）**：
   - 遇到错误或前置拦截条件**立刻 `return`**（卫语句 Guard Clauses），把正常主流程留在最外层左边缘，函数内缩进原则上不超过 2 层。

````carousel
```go
// ✅ Good：卫语句提前返回，主逻辑贴左边缘，一眼到底
func (c *Client) Send(ctx context.Context, msg string) error {
	if msg == "" {
		return ErrEmptyMessage
	}
	if err := c.checkToken(ctx); err != nil {
		return err
	}

	return c.post(ctx, msg)
}
```
<!-- slide -->
```go
// ❌ Bad：层层 else 嵌套成箭头形代码
func (c *Client) Send(ctx context.Context, msg string) error {
	if msg != "" {
		err := c.checkToken(ctx)
		if err == nil {
			return c.post(ctx, msg)
		} else {
			return err
		}
	} else {
		return ErrEmptyMessage
	}
}
```
````

3. **格式化零争论**：提交前强制运行 `gofmt`（或 `goimports`）与 `go vet`。长函数签名超过 100 列时按参数换行对齐。
4. **结构体初始化必须带字段名**：
   - ✅ `cfg := Config{Timeout: 30, MaxSteps: 10}`
   - ❌ `cfg := Config{30, 10}`（一旦结构体以后增删字段极易错位或编译报错）

---

## 5. 类型、结构体与接口设计

1. **严禁动态混合“万能字典”穿透核心层**：
   - 禁止用 `map[string]any`（或 `interface{}`）充当内部业务数据结构传来传去。外部 JSON 在进入系统的第一道边界立即反序列化为强类型 `struct`。
   - 禁止同一字段承载歧义类型（不允许“有时装数字、有时装列表”）。
2. **消费方定义小接口，实现方返回具体结构体（Accept interfaces, return structs）**：
   - 接口尽量保持在 **1 ~ 3 个方法**以内（如 `Model`、`Tool`、`Store`）。
   - 构造函数 `openai.New(...)` 直接返回具体的 `*openai.Client`，由调用方（如 `Harness`）按自己声明的小接口接收，避免为了写代码而提前设计庞大的抽象接口层。
3. **显式依赖注入，禁用隐式全局状态**：
   - **禁止**使用包级可变全局变量（全局只读常量或固定函数映射表除外）。
   - **禁止**使用 `init()` 函数做文件读写、网络连接或隐式状态注册；所有配置、存储、客户端句柄一律通过 `New(...)` 参数光明正大地传入。

---

## 6. 错误处理军规

1. **业务错误绝不 `panic`**：
   - `panic` 只允许出现在程序刚启动、代码硬配置写错等“绝对不可能继续运行”的初始化断言中。
   - 运行期的所有网络断开、大模型残缺 JSON、子进程退出码、权限不足，一律作为函数**最后一个返回值 `error`** 正常返回。
2. **错误包装上下文（小写开头、无标点、不写 `"failed to"`）**：
   - 往上层返回错误时用 `fmt.Errorf("动作场景: %w", err)` 补充上下文。
   - ✅ `return fmt.Errorf("openai stream: %w", err)` → 最终拼出来是干净的 `run turn: openai stream: connection reset`
   - ❌ `return fmt.Errorf("Failed to OpenAI Stream: %w.", err)` → 拼出来满屏 `Failed to X: Failed to Y: Failed to Z.`
3. **错误只处理一次（Handle Errors Once）**：
   - 一个错误**要么**在当前层记入日志并消化恢复，**要么**包装后 `return` 给上层；**严禁既打印 `log.Error(err)` 又继续 `return err`**（导致同一个错误在日志里重复刷屏五六次）。

---

## 7. 并发、协程（Goroutine）与资源安全

1. **`context.Context` 永远是第一个参数，且绝不存进 `struct`**：
   - ✅ `func (h *Harness) RunTurn(ctx context.Context, prompt string) error`
   - ❌ `type Harness struct { ctx context.Context }`（生命周期属于单次请求调用，不属于长寿对象）
2. **严禁“孤儿协程”（No Fire-and-Forget Goroutines）**：
   - 每写一个 `go func()`，必须同时明确三件事：**它什么时候停？怎么通过 `ctx` 或 `channel` 通知它停？谁在退出时等它停完？**（多任务并发优先使用 `golang.org/x/sync/errgroup` 统一管控生命周期与错误回收）。
3. **系统资源紧跟 `defer` 释放**：
   - 打开文件、HTTP `resp.Body`、SQLite 连接、Windows `JobObject` / `Token` 句柄后，在 `if err != nil` 检查通过的**下一行立刻写 `defer xxx.Close()`**，杜绝句柄泄漏。

---

## 8. 单元测试规范

- **一包一测文件**：每个包在同目录内集中维护**唯一一个 `<packageName>_test.go`**（如 `temp/temp_test.go`、`api/api_test.go`、`main_test.go`），内部通过 `// region ...` / `//endregion` 分区归类白盒单测与边界用例，避免在业务目录里一对一生成大量零散 `*_test.go` 文件；跨包端到端或大规模回归测试（如 `evals`）可按需归档到顶层 `tests/` 目录（仅放 `*_test.go`）。
- 统一采用 **表驱动测试（Table-Driven Tests）**：把正常输入、边界空值、异常断流整理成清晰的结构体切片表格循环断言，避免复制粘贴十几段雷同的测试函数。
- 单元测试默认不连外网、不调真实付费模型 API，通过注入满足小接口的内存替身（Fake）验证状态机。
