# WittyWorkGo

[English](README.md) | 简体中文

[![Go CI](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/WittyRyuji/WittyWorkGo/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/Go-1.27%20%C2%B7%20CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-Apache--2.0--NC-blue.svg)](LICENSE)

**WittyWorkGo** 是 **WittyCode** 的纯 Go 重构版，旨在将 `WittyCode`（编程代理与多模型 Fusion 协同）与 `WittyChat`（日常多模型对话）收口为单一跨平台纯 Go 内核与原生 Wails v3 桌面应用（支持 `Windows`、`macOS`、`Linux`）。

> **当前进度**　`dev` 处于 Alpha 开发阶段。Phase 1–3.5 已完成，[P4.1 提示词装配](docs/harness_p41_prompt.md) 和 [P4.2 上下文管理](docs/harness_p42_context.md) 已通过离线验收。下一阶段为 [P4.3 Router 状态机](docs/harness_design_v2.md#p43-router)。

---

## 核心架构特性

- **纯 Go 静态编译（`CGO_ENABLED=0`）**：零 C 工具链依赖，原生交叉编译 `windows/{amd64,arm64}`、`darwin/{amd64,arm64}`、`linux/{amd64,arm64}`；严格控制纯 Go 依赖边界（`modernc.org/sqlite` 提供原生 SQLite FTS5 `trigram`，`golang.org/x/text` 提供无损多编码检测与回写，`github.com/wailsapp/wails/v3 v3.1.0` 仅隔离于单文件 `desktop/launch_windows.go`）。
- **原生 Wails v3 桌面壳、5 大业务服务与稳定性加固（`desktop/`、`core/tool`、`core/safety`）**：
  - 5 个强类型纯 Go 服务（`Window`、`Settings`、`Provider`、`Session`、`Workspace`）+ 独立外置 **AAF（Agent Avatar Framework）** 伴侣桥接（`desktop/aaf`）+ `<DataRoot>/log/` 2 MiB 脱敏滚动诊断日志，并内置强制随机 Bearer Token 鉴权的环回 `--desktop-api` 调试服务（`desktop/devapi`）用于 Vite HMR 实时联调。
  - 自包含 React 19 + TypeScript + Tailwind + CodeMirror 6 前端（完整收纳于 `desktop/ui/`，`React.lazy` 拆包）：支持标准/Pro 双工作区、无损编码回写、基础代码补全、9 套社区高亮主题与多后缀自定义语言、模块化 13 页设置中心、后台连通性探测与离线拦截/Fusion 自动回退、BYOK 点选拉取与原位编辑、16 套 AI-tan 头像、ACP 真实子代理侧车模型与精确分账遥测、内嵌 Windows PE 图标与 `ITaskbarList3` 任务栏红点数字角标、以及多屏安全的窗口位置/尺寸/最大化与左右栏宽持久化。
- **统一多模型与协议引擎（`core/provider`）**：
  - 3 条纯标准库流式协议线：**OpenAI Responses**、**Generic Chat Completions**、**Google Gemini 原生 REST/SSE**。
  - 统一接入 BYOK API（`api`）、ChatGPT Plan OAuth PKCE（`gpt`）、xAI Grok 设备码 OAuth（`grok`）和支持本地续接的 ACP CLI 宿主（`acp`，支持 Antigravity、Devin、Factory）。
  - 跨平台纯 Go 密盒 `SecretBox`（`AES-256-GCM` + `HKDF-SHA256` + 本机/用户绑定主密钥与 AAD 用途绑定）。
- **多端可路由本地化体系（`core/locale`）**：
  - CLI 使用 `core/locale/cli/`，桌面 Go 与 Vite 共用 `desktop/ui/locale/` 中的词表。
  - 按 `Surface` 索引枚举路由（`SurfaceCLI = 0`、`SurfaceDesktop = 1`，可扩展后续端），以 `en-US` 作为基准校验语言与默认启动语言，CI 强校验所有语言词条与占位符 100% 对齐。
- **上下文胶囊与会话运行时（`core`、`core/capsule`、`core/session`）**：
  - 历史分片以 8 MiB 为目标，达到 90% 后滚卷，单记录上限 15.9 MiB，读取上限 16 MiB。旧版持久工具输出的 4 MiB 限制与本机运行日志分开处理。
  - `session/<sid>/session.json` 保存会话元数据。`session_self.db` 维护可重建的分片位置、工具调用索引和全文检索，`session/index.db` 用于侧栏目录。
  - 最近 3 轮可立即打开，更早记录按需翻页。失败或中断的回合保存在本机 `hot_cache.json`，可原地重试。重建索引保留模型与思考档位，用量按实际执行模型统计。
- **提示词装配与失败恢复（`core/harness`，P4.1）**
  - 后端统一装配仓库规则、用户偏好、附件和引用。发送、引导和重试都在启动摘要前预估输入预算。
  - 新消息在执行前被拒绝时可单独恢复，保留原失败回合和新草稿。[重试调用方](docs/desktop_design.md#retry-client-migration) 必须提供 `pendingTurnId`，超限强制发送还须附上对应的一次性 `retryVersion`。
- **长会话与上下文预算（P4.2）**
  - 在**设置 → 会话**勾选**按模型长上下文阈值管理窗口**后，占用显示和压缩预算使用该模型的有效窗口。以 272,000 token 的有效窗口为例，默认 85% 设置下，超过 231,200 token 时触发自动压缩。
  - 每段摘要完成后在本机保存进度。点击停止会中断当前操作，后续请求满足条件时可从断点继续。关闭自动压缩后切到小窗口模型，若仅历史放不下，可单独授权本次压缩。
  - 会话层提供带索引的工具回执和 `recall` 四种读回模式。离线验收使用模拟工具步骤，真实执行循环和工具注册分别在 P4.4、P4.5 接入。

---

## 8 阶段迁移路线图

| Phase | 领域与包 | 核心范围 | 状态 |
| :---: | :--- | :--- | :---: |
| **Phase 1** | `core/provider` + `core/locale` | 3 协议编码、BYOK/GPT/Grok/ACP、`SecretBox`、多端本地化路由（默认 `en-US`）与已冻结的 `temp/` 临时桥接 | **DONE** |
| **Phase 2** | `core` + `core/capsule` + `core/session` | 内核（`DataLocal`、`DataWitty`、Base36/62 ID、`Settings`）、8 MiB 分片、PGV 兼容 SQLite FTS5、3 轮窗口、懒切换 `A→B` 与 `SyncDriver` 钩子 | **DONE** |
| **Phase 3 / 3.5** | `desktop/` + `core/tool` + `core/safety` 基线 | 原生 `CGO_ENABLED=0` Wails v3.1.0 桌面壳（`desktop/`、`desktop/service`、`desktop/aaf`、`desktop/devapi`、`desktop/ui`）、全量 `core/locale`、模块化 13 页设置中心、Pro CodeMirror 6 + 无损编码、`HotCache` 恢复、`Steer`、ACP 子代理侧车遥测与六维审计封板 | **DONE** |
| **Phase 4** | `core/harness` + `core/session` + `core/capsule` + `core/tool` | **P4.1、P4.2 已完成**。下一步为 P4.3 路由状态机，随后接入执行循环、工具、权限和评测 | **进行中** |
| **Phase 5** | `core/safety` + `core/sandbox` + `browser/` `screen/` | 完整 Layer 1 `core/safety`（出站门禁、可选 Argon2id 主口令、Shell AST 授权、SHA-256 钉扎）、OS 级沙箱隔离、离屏浏览器与计算机操作 + 原生 UI | Planned |
| **Phase 6** | `core/memory` | 跨 Provider 100% 自包含本地共享记忆（L0 索引 + L1 每日 Markdown 与 `asset/`）+ 原生 UI | Planned |
| **Phase 7** | `core/fusion` | 多模型席位编排、跨模型交接、本地 Fusion Drive + 原生 UI（纯本地完全体达成，**彻底删除 `package temp`**） | Planned |
| **Phase 8** | `core/cloud` + UX-Reborn | 可插拔 `SyncDriver` 同步后端（自带 Git / WebDAV / 网盘与可选云同步客户端）、项目级 `MetaId` 跨机映射与 UX-Reborn 终局发布打包 | Planned |

---

## 本地构建与测试

**开发环境**　Go 1.27 和 Node.js 24 与 CI 配置一致。桌面及无头交叉编译使用 `CGO_ENABLED=0`。

```powershell
git clone https://github.com/WittyRyuji/WittyWorkGo.git
cd WittyWorkGo
git switch dev
npm ci --prefix desktop/ui

# 运行全套 7 项严格校验门禁（gofmt、go vet、AST 双语/DAG/隔离审计、temp/ 冻结检查、tsc、全量单测、6 平台交叉编译）
powershell -ExecutionPolicy Bypass -File scripts/verify_gates.ps1

# 编译 Windows 原生 Wails v3 桌面可执行文件（自动打包并清理临时 desktop/ui/dist/ 与 .syso）
powershell -ExecutionPolicy Bypass -File scripts/build_desktop.ps1 -Out "$env:TEMP\wittyworkgo.exe"
& "$env:TEMP\wittyworkgo.exe"

# 可选：仅编译无头 CLI 二进制
$env:CGO_ENABLED = "0"
go build -trimpath -o wittycode.exe .

# 可选：使用仅环回可访问的 --desktop-api 搭配 Vite HMR 实时联调（强制 Bearer Token 鉴权）
# 终端 1：启动 Go 后端调试桥（启动时在标准输出打印本次随机 Bearer Token，拒绝非环回监听地址）
$env:CGO_ENABLED = "0"
go run . --desktop-api 127.0.0.1:17420
# 终端 2：启动 Vite 前端，在浏览器打开 http://localhost:5173/?api=http://127.0.0.1:17420&token=<TOKEN>
# （直接调用 /api/* 需带请求头 Authorization: Bearer <TOKEN>，订阅 /api/events SSE 可传 ?token=<TOKEN>）
Set-Location desktop/ui
npm run dev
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
├── main.go                 # 单一可执行入口（桌面主壳 / --desktop-api / CLI / stdio 分发）
├── core/                   # Layer 0 纯标准库内核：core.go, data_local.go, data_witty.go, id_codec.go, settings.go
│   ├── locale/             # Layer 0 多端本地化路由与 CLI 词表
│   ├── provider/           # Layer 0 厂商中立 Switcher、ModelData、SecretBox、proxy_*.go 与 wire/api/gpt/grok/acp
│   ├── capsule/            # Layer 1 历史分片、调用索引、上下文投影、步骤切分和快照
│   ├── safety/             # Layer 1 Shell 分词与 Ask/Auto/Full 权限基线（P5 扩展完整安全层）
│   ├── tool/               # Layer 1 无损多编码编解码、图片/GIF/ffmpeg 媒体处理与终端隐藏（P4–5 扩展工具集）
│   ├── harness/            # Layer 2 提示词装配、规则预算与附件处理
│   └── session/            # Layer 2 回合准入、运行日志、按需读回、断点压缩与模型选择
├── desktop/                # Layer 4 原生 Wails v3 桌面壳（launch_windows.go 单文件隔离、assets.go）
│   ├── service/            # 5 大强类型纯 Go 服务：Window、Settings、Provider、Session、Workspace
│   ├── aaf/                # 独立外置 Agent Avatar Framework（AAF）伴侣桥接
│   ├── devapi/             # 开发期环回专用 --desktop-api RPC/SSE 调试服务
│   └── ui/                 # 自包含 React 19 + TS + CodeMirror 6 前端与分类媒体资源 asset/
├── scripts/                # 7 项门禁校验（verify_gates.ps1、audit_repo.go）、桌面打包与 PE 图标生成
├── tests/                  # 原生 HTTP/SSE 与 ACP 跨包回归测试
├── temp/                   # 已冻结的 Electron/Python 临时桥接，Phase 7 结束时删除
└── docs/                   # 锁定工程规范与分阶段架构设计文档
```

核心参考文档：
- [docs/layout_spec.md](docs/layout_spec.md) — 锁定本地 `DataRoot` 目录树、`package core` 契约与 Layer 0→4 依赖 DAG
- [docs/guideline.md](docs/guideline.md) — 工程规范、纯 Go 依赖红线、双语注释、安全边界与推前自检
- [docs/go_style_guide.md](docs/go_style_guide.md) — Go 风格指南、命名约定、错误处理与单测规范
- [Provider 设计](docs/provider_design.md) — 线路适配、前缀缓存与 ACP 续接
- [会话设计](docs/session_design.md) — 模型选择、失败恢复、超限确认与存储
- [桌面接口](docs/desktop_design.md) — Wails、开发桥接、重试迁移与草稿恢复
- [Phase 4 总图](docs/harness_design_v2.md) · [P4.1 正式规范](docs/harness_p41_prompt.md) · [P4.1 验收报告](docs/p41_final_fix_report.md)
- [P4.2 上下文管理规范](docs/harness_p42_context.md) · [P4.2 完整实施与验收报告](docs/p42_acceptance_report.md)
- [docs/fusion_discussion.md](docs/fusion_discussion.md) — Phase 7 `core/fusion` 待讨论架构草案（L1→L2/L3 编排与 Plan 完成逆亲和对抗终审）
- [docs/HANDOFF.md](docs/HANDOFF.md) — 当前里程碑进度与跨机交接状态

---

## 贡献、安全与开源协议

- 参与贡献：提交 PR 前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 与 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)。
- 安全漏洞：请按 [SECURITY.md](SECURITY.md) 通过私密通道上报，勿直接发公开 Issue。
- 变更记录：见 [CHANGELOG.md](CHANGELOG.md)。
- 许可证：[Apache 2.0-NC License](LICENSE)（支持 [No Claude](https://no-claude.com/) 社区倡议），© 2026 NiuXiao@WittyLoong Studio（详见 [NOTICE](NOTICE)）。
