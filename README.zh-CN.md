# WittyWorkGo

[English](README.md) | 简体中文

[![Go CI](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/Go-1.27%20%C2%B7%20CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)

**WittyWorkGo** 是 **WittyCode** 的纯 Go 重构版，旨在将 `WittyCode`（编程代理与多模型 Fusion 协同）与 `WittyChat`（日常多模型对话）收口为单一跨平台纯 Go 内核与原生 Wails v3 桌面应用（支持 `Windows`、`macOS`、`Linux`）。

> **当前状态**：Alpha 活跃开发阶段（主开发分支 `dev`）。Phase 1–2（`core/provider`、`core/locale`、`core`、`core/capsule`、`core/session`）已完成落地，并通过 6 平台交叉编译与竞态检测 CI 门禁。

---

## 核心架构特性

- **纯 Go 静态编译（`CGO_ENABLED=0`）**：零 C 工具链依赖，原生交叉编译 `windows/{amd64,arm64}`、`darwin/{amd64,arm64}`、`linux/{amd64,arm64}`；全仓仅引入唯一批准的纯 Go 第三方依赖 `modernc.org/sqlite`（提供原生 SQLite FTS5 `trigram` 倒排索引）。
- **统一多模型与协议引擎（`core/provider`）**：
  - 5 条纯标准库流式协议线：**OpenAI Responses**、**Generic Chat Completions**、**Anthropic Messages**、**AWS Bedrock Converse（SigV4 + EventStream）**、**Google Gemini 原生 REST/SSE**。
  - 统一后端体系：BYOK API（`api`）、ChatGPT Plan OAuth PKCE（`gpt`）、xAI Grok 设备码 OAuth（`grok`）以及无状态标准 ACP CLI 宿主（`acp`，支持 Antigravity / Devin / Factory）。
  - 跨平台纯 Go 密盒 `SecretBox`（`AES-256-GCM` + `HKDF-SHA256` + 本机/用户绑定主密钥与 AAD 用途绑定）。
- **多端可路由本地化体系（`core/locale`）**：
  - 单源 Markdown 词表（`core/locale/<surface>/<lang>.md`），通过 `//go:embed` 编译进单文件二进制。
  - 按 `Surface` 索引枚举路由（`SurfaceCLI = 0`、`SurfaceDesktop = 1`，可扩展后续端），以 `en-US` 作为基准校验语言与默认启动语言，CI 强校验所有语言词条与占位符 100% 对齐。
- **上下文胶囊与会话运行时（`core`、`core/capsule`、`core/session`）**：
  - 0-based `context.XXXX.jsonl` 上下文分片（**8 MiB** 目标 / **90%** 写后滚卷 / **15.9 MiB** 硬上限 / **16 MiB** 读取闸门），单条工具输出 **4 MiB** UTF-8 安全硬顶，历史正文裁剪永留最小回执 `ToolReceipt`。
  - 单会话 `session_self.db`（字节偏移指针 + FTS5 `trigram`）与全局侧栏 `session/index.db` 严格采用 **PostgreSQL + pgvector（PGV）1:1 兼容 SQL**，Phase 8 迁移云端零改表结构。
  - Tier 1 最新 3 轮秒开缓存（`current_window.jsonl`）与 3 轮懒加载翻页、标准化单流 `DataWitty` SSE、同会话懒切换 `A → B`（装得下直发；超限时用目标模型 B 正常质量压缩，绝不强行 `EffortOff`、绝不调用已失效模型 A）。

---

## 8 阶段迁移路线图

| Phase | 领域与包 | 核心范围 | 状态 |
| :---: | :--- | :--- | :---: |
| **Phase 1** | `core/provider` + `core/locale` | 5 协议编码、BYOK/GPT/Grok/ACP、`SecretBox`、多端本地化路由（默认 `en-US`）与已冻结的 `temp/` 临时桥接 | **DONE** |
| **Phase 2** | `core` + `core/capsule` + `core/session` | 内核（`DataLocal`、`DataWitty`、Base36/62 ID、`Settings`）、8 MiB 分片、PGV 兼容 SQLite FTS5、3 轮窗口、懒切换 `A→B` 与 `SyncDriver` 钩子 | **DONE** |
| **Phase 3** | `desktop/`（Wails v3 原生底座） | 原生 Wails v3 桌面壳、全量 `core/locale`、完整界面设置（语言/明暗/字体/字号/缩放）、Providers/ACP 管理、侧栏与流式对话 | **NEXT** |
| **Phase 4** | `core/harness` + `core/tool` | 单模型 Agent 引擎、基础读写/终端工具（4 MiB 上限）、`PermissionRouter`、Plan/Goal + 原生工具与审批 UI | Planned |
| **Phase 5** | `core/sandbox` + `browser/` `screen/` | OS 级沙箱隔离、内存安全守卫、离屏浏览器与计算机操作 + 原生 UI | Planned |
| **Phase 6** | `core/memory` | 跨 Provider 100% 自包含本地共享记忆（L0 索引 + L1 每日 Markdown 与 `asset/`）+ 原生 UI | Planned |
| **Phase 7** | `core/fusion` | 多模型席位编排、跨模型交接、本地 Fusion Drive + 原生 UI（纯本地完全体达成，**彻底删除 `package temp`**） | Planned |
| **Phase 8** | `core/cloud` + UX-Reborn | 可插拔 `SyncDriver` 同步后端（自带 Git / WebDAV / 网盘与可选云同步客户端）、项目级 `MetaId` 跨机映射与 UX-Reborn 终局发布打包 | Planned |

---

## 本地构建与测试

**环境要求**：Go **1.27+**（无需 C 编译器，全程 `CGO_ENABLED=0`）。

```powershell
git clone https://github.com/WittyRyuji/WittyWorkGo.git
cd WittyWorkGo
git switch dev

# 格式化检查、静态检查与全量离线单测
$env:CGO_ENABLED = "0"
$env:WITTYCODE_OFFLINE = "1"
gofmt -l .
go vet ./...
go test -cover -count=1 ./...

# 编译单文件二进制
go build -trimpath -o wittycode.exe .
```

macOS / Linux：

```bash
CGO_ENABLED=0 WITTYCODE_OFFLINE=1 go test -cover -count=1 ./...
CGO_ENABLED=0 go build -trimpath -o wittycode .
```

> **Git SHA-256 提示**：本仓库使用 Git SHA-256 对象格式（`extensions.objectformat=sha256`），请使用现代版 Git 客户端，CI 工作流中必须使用 `actions/checkout@v7`（或 `>= v6`）。

---

## 目录结构与设计文档

```text
WittyWorkGo/
├── main.go                 # 单一可执行入口（CLI / stdio 宿主 / 模式分发）
├── core/                   # Layer 0 纯标准库内核：core.go, data_local.go, data_witty.go, id_codec.go, settings.go
│   ├── locale/             # Layer 0 多端本地化路由（cli/*.md, desktop/*.md）
│   ├── provider/           # Layer 0 厂商中立 Switcher、ModelData、SecretBox 与 wire/api/gpt/grok/acp
│   ├── capsule/            # Layer 1 上下文工程（分片、FTS5、3 轮窗口、压缩、回溯）
│   └── session/            # Layer 2 会话运行时、侧栏目录、单流 SSE、懒切换 A->B
├── temp/                   # 已冻结的旧版 Electron/Python 桥接（Phase 7 收口删除）
└── docs/                   # 锁定工程规范与分阶段架构设计文档
```

核心参考文档：
- [docs/layout_spec.md](docs/layout_spec.md) — 锁定本地 `DataRoot` 目录树、`package core` 契约与 Layer 0→4 依赖 DAG
- [docs/guideline.md](docs/guideline.md) — 工程规范、纯 Go 依赖红线、双语注释、安全边界与推前自检
- [docs/go_style_guide.md](docs/go_style_guide.md) — Go 风格指南、命名约定、错误处理与单测规范
- [docs/provider_design.md](docs/provider_design.md) — Phase 1 `core/provider` 架构设计
- [docs/session_design.md](docs/session_design.md) — Phase 2 `core`、`core/capsule`、`core/session` 与 PGV 兼容 SQL 设计
- [docs/HANDOFF.md](docs/HANDOFF.md) — 当前里程碑进度与跨机交接状态

---

## 贡献、安全与开源协议

- 参与贡献：提交 PR 前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 与 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)。
- 安全漏洞：请按 [SECURITY.md](SECURITY.md) 通过私密通道上报，勿直接发公开 Issue。
- 变更记录：见 [CHANGELOG.md](CHANGELOG.md)。
- 开源协议：[Apache License 2.0](LICENSE)，© 2026 NiuXiao@WittyLoong Studio（详见 [NOTICE](NOTICE)）。
