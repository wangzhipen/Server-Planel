<div align="center">

# Server Panel V8

**面向多主机与生产环境的下一代智能服务器运维面板**

Go 控制面 & Agent · React 现代工作台 · PostgreSQL 持久化 · AI 智能运维 · Windows 原生桌面客户端

[![Runtime](https://img.shields.io/badge/Runtime-V8-2563eb?style=flat-square)](#系统架构)
[![Backend](https://img.shields.io/badge/Backend-Go-00ADD8?style=flat-square&logo=go&logoColor=white)](#本地运行)
[![Frontend](https://img.shields.io/badge/Frontend-React%20%2B%20TypeScript-61DAFB?style=flat-square&logo=react&logoColor=black)](#构建与质量门禁)
[![Database](https://img.shields.io/badge/Database-PostgreSQL-336791?style=flat-square&logo=postgresql&logoColor=white)](#本地运行)
[![Docs](https://img.shields.io/badge/文档-中文使用手册-16a34a?style=flat-square)](docs/README.md)

</div>

---

## 项目简介

**Server Panel V8** 是当前唯一活跃的 Server Panel 运行时版本。控制面与受控端 Agent 均以 Go 二进制交付，前端采用 React 构建为静态产物（位于 `web/static/react`，不直接入库，由 `bash scripts/build-bundle.sh` 构建），所有浏览器业务请求均通过自动生成的 V8 契约客户端经 `/api/v8/*` 网关统一调度；WebSocket 与 Agent 隧道分别使用 `/ws/v8/*` 与 `/agent/v8/*`。

> **关于 Go 模块路径说明**  
> Go 模块路径仍保留为 `github.com/dapenginfo/server-panel-v4` 以维持依赖导入兼容，不代表 V4 运行时。各项版本命名规范详见 [版本说明](docs/versioning.md)，产品版本号以根目录 `VERSION` 文件为准。

---

## 界面预览

### Web 运维工作台 · 容量预测、零 Token 运维简报与 AI 排障助手

<p align="center">
  <img src="docs/assets/readme/panel-workbench.png" alt="Server Panel V8 Web 运维工作台" width="100%" />
</p>

### Windows 原生桌面客户端 · 本机 ↔ 远端目录差异同步与端口转发延迟监控

<p align="center">
  <img src="docs/assets/readme/desktop-client.png" alt="Server Panel V8 Windows 原生桌面客户端" width="100%" />
</p>

---

## 核心能力

| 模块 | 能力亮点 |
| :--- | :--- |
| **多主机统一纳管** | 支持直连 SSH 与专用 V8 Agent 接入，提供 WebShell 终端、文件管理、系统服务、进程管理、计划任务与批量运维 |
| **AI 智能运维（AIOps）** | 全页悬浮 AI 助手（流式 SSE、上下文感知、受控 MCP 工具）、告警根因分析、日志聚类一键排查、**团队私有 SOP / 架构文档知识库导入** |
| **可观测性与容量预测** | 基于 Prometheus 的多机监控与趋势看板、**全局 7 天容量写满预测与低负载闲置识别**、**零 Token 定期运维简报**（主机到期 / SSL 证书 / 告警 / 演练） |
| **应用中心与容器编排** | 目录驱动的软件自动化安装与生命周期校验、海量开箱即用 Docker Compose 模板、**Docker 容器无损升级与失败自动回滚**、Git 自动化部署（支持发布前备份钩子） |
| **数据库与备份容灾** | 主机级 MySQL / PostgreSQL / Redis 管理、支持主键保护的表格数据浏览与确认变更、备份中心与自动恢复演练（PITR） |
| **安全中心与合规审计** | 外网攻击面扫描、基线巡检、全局 IP 封禁、RBAC 细粒度权限与主机隔离、防篡改审计日志封存与证据包导出 |
| **Windows 桌面客户端** | 内置原生「下一步」图形安装向导（支持离线 WebView2）、**本地 ↔ 远端目录差异扫描与批量同步**、端口转发与实时延迟监控、本机编辑自动回传 |

---

## 近期版本更新

| 版本 | 日期 | 核心更新内容 |
| :--- | :--- | :--- |
| **`v1.2.0 (r445)`** | 2026-11-27 | **Phase 3 体验收官**：服务管理页 2K/4K 全视口撑满 + Linux 服务一键终端 `journalctl -fu` 实时追踪；文件在线编辑器升级至宽屏 IDE 级视口尺寸 |
| **`v1.2.0 (r444)`** | 2026-11-27 | **高频模块高效实战升级（Phase 2）**：WebShell 顶部一键快捷运维命令条；Docker 容器置顶 + 2K/4K 宽屏双栏同屏工作台；存储页一键大目录扫描、Docker 缓存清理与 7 天日志裁剪 |
| **`v1.2.0 (r443)`** | 2026-11-27 | **正式发布 v1.2.0 · 2K/4K 大屏全视口满铺 UI 重构**：解除总览宽度锁死与文件管理固定高度截断，宽屏自动双区满铺、纵向零空白；新增 9 路径全链路 E2E 冒烟、Playwright 验收脚本与 `cmd/loadsim` 并发压测工具 |
| **`v1.1.0 (r442)`** | 2026-11-27 | **全链路 API 响应加速（零外部组件）**：`/api/v8` 网关与 Nginx 全局 HTTP Gzip 压缩、Prometheus 并发采样与 `singleflight` 防击穿、Docker 并行拉取与去重、鉴权 3 条 SQL 合并为单条 JOIN、PG 连接池扩容至 `24/16` 与总览 N+1 并发化 |
| **`v1.1.0 (r441)`** | 2026-11-26 | **多云主机资产与 DNS 只读同步**（阿里云 ECS / 腾讯云 CVM / Cloudflare DNS，自动回填主机到期时间）；**Windows 离线 WebView2 随包打包**与 **macOS `.dmg` / Homebrew Cask 分发流水线** |
| **`v1.1.0 (r440)`** | 2026-11-26 | **团队私有运维知识库导入**（支持 Markdown/TXT 按 `##` 标题自动拆分并过滤敏感密钥）；**应用中心新增 6 款高频 Compose 模板**（One API / Umami / Metabase / AList / Dozzle / Caddy）；**桌面客户端本地 ↔ 远端目录差异对比与批量同步** |
| **`v1.1.0 (r439)`** | 2026-11-26 | **零 Token 定期运维简报**（按天/按周自动汇总到期主机、SSL 证书、演练与告警）；**全局 7 天容量趋势预测与低负载闲置分析**；**Docker 容器无损升级执行与失败自动回滚**；Git 发布前备份钩子 UI；桌面端端口转发实时延迟（ms） |
| **`v1.1.0 (r438)`** | 2026-11-26 | 前端首屏减负至 `501 KB`（entry `171 KB`）且零构建告警；安全中心 SSRF 与证据包防篡改深度加固；Windows 安装向导支持自定义数据目录与离线 WebView2 自动检测；日志聚类一键 AI 排查 |
| **`v1.1.0 (r437)`** | 2026-11-25 | 全栈安全与权限边界加固、PostgreSQL 高频表补齐 17 个二级索引、原生 Windows「下一步」图形安装向导与顶部「安装客户端」引导 |

完整历史记录详见 [`internal/changelog/changelog.json`](internal/changelog/changelog.json) 及 [`docs/updates/`](docs/updates/)。

---

## 文档导航

完整的安装部署、版本升级、备份迁移、故障排查与用户手册均从 **[中文文档首页](docs/README.md)** 开始。面板顶部栏的「帮助」按钮可直接打开当前页面对应的手册章节。

- [中文使用手册与运维文档](docs/README.md)
- [版本号与命名说明](docs/versioning.md)
- [可靠性更新与回归检查规范（2026-10-19）](docs/updates/2026-10-19-credential-backup-session-reliability.md)
- [数据库表格浏览与安全变更说明](docs/updates/2026-10-19-database-data-browser.md)
- [V8 纯净源码审计记录](docs/archive/v8-only-source-audit-2026-09-09.md)
- [AI 软件自动化验收报告](docs/archive/v8-ai-software-automation-acceptance-2026-09-09.md)

---

## 系统架构

```text
React 前端页面
  └─▶ 自动生成的 V8 客户端
        └─▶ /api/v8 网关（请求 ID · 身份认证 · 主机权限 · 限流 · 审计 · 契约校验）
              └─▶ 强类型 V8 Handler
                    └─▶ V8 Service 业务层
                          └─▶ Repository / 任务中心
                                ├─▶ PostgreSQL 业务数据库
                                └─▶ Direct SSH / V8 Agent
                                      └─▶ 结构化状态与实时反馈
```

- **全局 AI 助手**：以紧凑悬浮窗常驻于每个 React 页面，自动感知当前页面与已授权主机上下文，流式输出真实 SSE 事件，支持停止 / 重试 / 复制，并仅调用服务端强制鉴权的 V8 MCP 工具。
- **软件自动化**：完全由目录元数据驱动，所有已发布软件条目均具备 AI 能力声明与生命周期后置状态校验。
- **数据层安全**：数据库管理页支持按主机隔离的 MySQL 表浏览与二次确认行变更，具备精确过滤与主键防误改保护。

---

## 本地运行

> **前置要求**：PostgreSQL 是唯一的业务数据存储，未配置数据库时面板将拒绝启动。数据库表结构迁移通过 `server-panel-migrate`（及启动时自动迁移）执行，历史数据由 `internal/migration` 保障平滑保留。

```powershell
$env:PANEL_DATABASE_URL = 'postgresql://panel:<password>@127.0.0.1:5432/panel?sslmode=disable'
$env:PANEL_V4_STATIC_DIR = "$PWD\web\static"
$env:PANEL_V4_ASSETS_MODE = 'filesystem'
$env:PANEL_CREDENTIAL_ENCRYPTION_KEY = '<base64-encoded 32-byte key>'
go run ./cmd/panel
```

### 常用环境变量（服务器位于 `/etc/server-panel.env`）

| 变量名 | 说明 |
| :--- | :--- |
| `PANEL_V4_BIND` | 服务监听地址，例如 `0.0.0.0:3000` |
| `PANEL_PROMETHEUS_URL` / `PANEL_PROMETHEUS_MODE` | 监控历史存储后端；托管模式下 `upgrade.sh` 会自动将面板注册为采集目标 |
| `PANEL_V4_DIRECT_ALLOWED_ROOTS` | 直连 SSH 主机允许文件管理与目录备份访问的根目录，格式如 `host-id=/a\|/b;*=/srv` |
| `PANEL_V8_MANAGED_SERVICES` / `PANEL_V8_PROTECTED_SERVICES` | 额外允许操作 / 严禁启停重启的系统服务列表（逗号分隔，支持 `name*` 前缀匹配） |
| `PANEL_V8_METRICS_TOKEN` | 非本机 Prometheus 采集 `/metrics` 时使用的 Bearer Token（本机采集无需配置） |

---

## 生产部署与回滚

### 一键安装

下载源码包（或发布包）并解压，在解压出的目录里执行：

```bash
sudo bash install.sh
```

安装程序检测系统、内核参数和软硬件环境，询问安装目录、面板端口、管理员账号和密码，然后自动安装依赖、编译、部署并启动面板；再次运行即为升级，`--uninstall` 卸载。详见 [docs/install.md](docs/install.md)。

### 最低服务器配置

面板主节点建议不低于 **2 核 CPU、4 GB 内存、40 GB 磁盘**（面板、PostgreSQL 与 Prometheus 共用该节点）。低于此配置时，`deploy/install.sh` 与面板运行期自检均会发出告警。Prometheus 默认保留 15 天历史数据，并限制占用不超过磁盘的 1/10（1–20 GB，由 `deploy/deps/setup.sh` 写入 `PANEL_PROMETHEUS_RETENTION_SIZE`）。

### 构建、升级与回滚

1. **构建发布包**：运行 `deploy/build-release.sh` 生成经过校验的发布归档；`scripts/package-source.sh` 生成供用户一键安装的源码包。
2. **线上升级**：在目标服务器解压发布包后执行：
   ```bash
   RELEASE=<version> RUNTIME_VERSION=<version> bash deploy/upgrade.sh
   ```
   升级脚本会自动先备份 PostgreSQL 数据库、刷新专用 V8 Agent，并在健康检查失败时自动回滚；默认保留最近 `KEEP_RELEASES`（2）个版本与 `KEEP_BACKUPS`（3）份备份。
3. **手动回滚**：执行 `deploy/rollback.sh` 即可切回上一版本（如需同时恢复数据库备份，附加 `RESTORE_DB=1`）。

---

## 构建与质量门禁

```powershell
# 1. 生成契约与前端资源清单，并执行契约与纯净 V8 门禁
go run ./cmd/contractgen
go run ./cmd/manifestgen
go run ./cmd/contractgate
go run ./cmd/v8onlygate

# 2. 前端类型检查、单元测试、面板打包与静态资源校验
cd frontend
npm run typecheck
npm test
npm run build:panel
npm run assets:check
```

开发与发布阶段可使用统一门禁脚本 `scripts/v8-gates.ps1 -Gate fast|integration|full`（其中 `full` 档位会运行无缓存的竞态检测测试套件）或运行 `bash scripts/ci.sh`。部署脚本仅打包 React 静态资源树与生成的 V8 契约文件。

---

## 开发与发布规范

- **界面一致性**：保持现有面板 UI 框架与视觉风格统一，新增界面复用共享组件与语义主题 Token。
- **全链路影响评估**：每项新功能或修复均须同步核验其对关联模块、权限边界、凭据加密、后台任务与备份机制的影响（详见 [2026-10-19 可靠性更新](docs/updates/2026-10-19-credential-backup-session-reliability.md)）。
- **生产真实回归**：每次变更在报告完成前必须完成生产部署与真实环境验收，且升级前务必保留可回滚版本与数据库备份；仅本地测试通过或代码推送成功不代表生产验收完成。
- **高危清理审批**：未经明确确认，禁止执行任何部署目录清理或历史备份删除命令。
