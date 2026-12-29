# P4.3 实施计划 · Library 与 Agent Router

基线 `82c0c06`。与[正式设计](harness_p43_router.md)一起使用。Library、Router 和现有 Steer 修复共同验收。

> [!IMPORTANT]
> **工程规范是实施前置条件和验收阻断条件。** 开始前阅读 [guideline](guideline.md)、[Go 规范](go_style_guide.md)、[布局](layout_spec.md)、[交接记录](HANDOFF.md)、[总图](harness_design_v2.md)、[P4.2](harness_p42_context.md)、[会话](session_design.md)与[桌面](desktop_design.md)契约。
> 新增和修改的类型、方法、函数、包级声明、测试函数及每个公共事件使用英文在上、中文紧随的有效注释。解释互斥、版本、执行代次、回收和原子交接的不变量。审查时核实顺序和测试文件。禁止放松检查或添加占位注释。

使用单数小写包、包契约头、按职责命名的文件及聚合表驱动测试。使用具名字段、显式注入、强类型、小接口和可判别错误。Context 放在首参，协程必须可停且可等待。用户文案走两种词表。遵守单向 DAG、平台隔离和纯 Go 依赖限制。

## 实施次序和反例

| 次序 | 落点 | 退出条件 |
|---|---|---|
| 1 | `core/session`、`desktop/service`、D1 | 固定空闲交接、出队未启动、排空、取消和重复提交时序。真实词表和无词表结果一致。失败能回收测试服务 |
| 2 | `core/core.go`、桌面桥、依赖审计 | 独立编号、分类、时间戳、序号、边界及 Go/TS 对齐，旧事件保持兼容 |
| 3 | `core/tool` | 可信只读、复合命令、别名、重定向、环境变化和未知范围均走正确路径 |
| 4 | `core/library` | 跨会话、同文件别名、并行读取、FIFO、防饥饿、取消、多个资源全有或全无、循环检测、旧代次失效 |
| 5 | 工作树、修改记录和恢复 | 净变化收缩，原有归属不丢失。写后还原、临时文件、删除、移动、外部编辑、子进程、写盘失败、重启和日志清理均有反例 |
| 6 | `core/harness` | 独立 Agent、交互隔离、乱序配对、迟到终态、重试、软停、暂停与恢复。固定种子一万条事件序列可重放 |
| 7 | `tests` | 受控执行器在隔离目录产生真实变更，重复调用 100 次逐一追溯。原生 API 的 A/B/A 分别为 1/2/1，取消不污染。ACP 独立验证 |
| 8 | 工程门禁及文档 | 同步总图、布局、会话、桌面、HANDOFF 和 README。唯一一次正式审查后记录证据和限制 |

## 验收

- `go test ./core ./core/tool ./core/library ./core/harness -count=1`
- `go test ./core/session ./desktop/service -run 'Steer|Handoff|Cancel|Retry|Compact' -count=1`
- `go test ./tests -run '^TestP41RemediationA1ThroughE3$/^D1_' -count=100 -timeout=5m`
- `go test ./tests -run P43 -count=1`
- `scripts/verify_gates.ps1` 全部门禁，Linux 下 `CGO_ENABLED=1 go test -race -count=1 ./...`，Windows 下 `scripts/build_desktop.ps1` 构建临时二进制。
- 原生 API、ACP、P4.1、P4.2 和 Fusion 逐项核对。未取得证据的门禁标注未验证。

不改变缓存、压缩、日志释放政策或 Fusion 逻辑。不开放真实 Loop、七工具、完整新权限策略和 Git 操作。受控变更证据不等于任意外部进程的系统级追踪。
