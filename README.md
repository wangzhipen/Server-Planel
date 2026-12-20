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

## 快速开始

两种装法，任选其一：

| 装法 | 适合 | 包含 |
| :--- | :--- | :--- |
| **Linux 服务器一键安装**（`install.sh`） | 长期使用、对外提供服务 | 全部功能：Agent 安装包、监控（Prometheus）、远程桌面、HTTPS、自动备份 |
| **Docker Compose** | 在自己电脑上先体验（如 Windows 的 WSL2 + Docker Desktop） | 面板本体 + PostgreSQL + nginx，可直连 SSH 管理主机；不含 Agent 安装包、监控和远程桌面 |

服务器安装见 [安装说明](docs/install.md)。下面是 Docker Compose 的完整步骤。

### Docker Compose（以 WSL2 + Docker Desktop 为例）

需要：Docker Desktop 已开启 WSL2 集成（Compose 2.24 或更新），机器至少 4 GB 空闲内存（第一次构建镜像要用）。以下命令都在 WSL 的 Ubuntu 终端里执行。

**1. 取代码并生成配置（只做一次）**

代码放在 WSL 自己的目录（如 `~/`）下，不要放在 `/mnt/c/...`，否则构建很慢。

```bash
git clone https://github.com/wangzhipen/Server-Planel.git server-panel
cd server-panel
cat > .env <<EOF
COMPOSE_FILE=docker-compose.production.yml
PANEL_PG_PASSWORD=$(openssl rand -hex 24)
PANEL_CREDENTIAL_ENCRYPTION_KEY=$(openssl rand -base64 32)
EOF
chmod 600 .env
```

`.env` 里是数据库密码和加密主机凭据的密钥。**生成后不要改、不要删**：改了数据库就连不上，丢了密钥已保存的主机密码就解不开。80 端口被占用时，在 `.env` 里加一行 `PANEL_HTTP_PORT=8080`。

**2. 启动**

```bash
docker compose up -d --build
```

第一次要下载并构建镜像，大约 5–15 分钟；以后启动只要几秒。`docker compose ps` 里 `panel` 显示 `healthy` 就好了。

**3. 初始化**

浏览器打开 <http://localhost>（改过端口就是 `http://localhost:8080`）。还没有账号时会进入「初始化面板」：选「个人使用」或「团队使用」，设置管理员用户名和密码，完成后直接进入面板。

- 在本机或局域网打开：直接设置，不用任何码。
- 从其他地址打开（比如面板放到了公网上）：页面会要求输入**初始化码**。它在面板的启动日志里，每次启动重新生成，用过即失效：

  ```bash
  docker compose logs panel | grep "setup code"
  ```

- 想不管从哪里打开都要初始化码：在 `.env` 里加一行 `PANEL_SETUP_REQUIRE_CODE=1`，再执行 `docker compose up -d`。

「个人使用」和「团队使用」只影响默认显示哪些功能（团队使用会打开扫码登录、单点登录和审计保全），之后都能在「设置」里改。

**4. 日常操作**

| 要做什么 | 命令 |
| :--- | :--- |
| 停止（保留数据） | `docker compose stop` |
| 再次启动 | `docker compose start` |
| 看日志 | `docker compose logs -f panel` |
| 看状态 | `docker compose ps` |
| 升级到最新版 | `git pull && docker compose up -d --build`（数据库结构自动升级） |
| 忘记管理员密码 | `docker compose exec panel /opt/server-panel/panelctl --allow-remote-db admin reset-password --username 你的用户名`，会打印一个临时密码，登录后要求改密码 |
| 删除容器（保留数据） | `docker compose down` |
| **删除全部数据**，从头再来 | `docker compose down -v`（账号、主机、设置全部清空，不能恢复） |

> Compose 版走 HTTP，只适合本机和局域网使用。要放到公网，请用服务器一键安装（自带 HTTPS），或在前面加一层 HTTPS 反向代理，并把代理的地址段写进 `.env` 的 `PANEL_V4_TRUSTED_PROXY_CIDRS`。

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
| **`v1.3.0 (r548)`** | 2026-12-20 | **Windows 主机工作台全链路完善**：统一顶栏/资源树/分组页 Windows 模块与文案并置顶远程桌面快捷入口；修复网络概览解析并增强 Windows Defender 防火墙规则启停与出站/IP 拦截；补齐 PowerShell 快捷命令栏/代码片段/OSC 7 拖拽上传与路径跳转、多盘符概览与磁盘存储页、Win32 进程树/详情及端口联动、Windows 服务四种启动类型与双事件日志、已安装程序+Winget 工作台、PowerShell 模板+原生 Task Scheduler 与统一 Windows 本地账号管理 |
| **`v1.3.0 (r547)`** | 2026-12-19 | **主程序剥离 SQLite、高频域原生 `pgxpool` 与签名信任根解耦**：`cmd/panel` / `panel-admin` / `panelctl` 彻底移除 `modernc.org/sqlite` 链接并加测试门禁；AI 评估沙箱改用临时 PostgreSQL Schema；认证会话、Agent 心跳/指标/离线巡检、主机读写与鉴权直连 `pgxpool`；`panelctl` 下线旧 SQLite 路径；`signupdate`/`releasesign` 全面支持多公钥轮换校验，`deploy.yml` 解耦 `RELEASE_SIGNING_KEY` 并将 SSH `known_hosts` 改为默认 fail-closed |
| **`v1.3.0 (r546)`** | 2026-12-19 | **远程桌面底层协议与画质跃迁**：Agent/Panel/Relay 隧道支持协商式 `binary-v1` WebSocket 二进制直传（消除 `+33%` Base64 膨胀并向后兼容旧 Agent）；Windows 内置屏幕共享新增 Tight 无损文字/超清编码、多显示器切换与 DXGI Desktop Duplication 抓屏（自动回退 GDI）；RDP 支持 `audio/L16` 远端声音按需开关，工具栏新增 VNC 实时切画质与画质/RTT/FPS 胶囊 |
| **`v1.3.0 (r545)`** | 2026-12-19 | **远程桌面被控端交互流畅度优化**：RDP 前端鼠标移动按 `requestAnimationFrame` 合并节流且点击零延迟直发；RDP 会话录屏改为独立有界异步写盘队列不阻塞实时出帧；Agent 桌面数据写入改为每会话独立有界异步写队列防慢回压阻塞隧道；Windows 内置屏幕共享新增高优先级输入通道（鼠标/键盘/剪贴板抢占抓帧轮询） |
| **`v1.3.0 (r544)`** | 2026-12-19 | **远程桌面 2K/4K 超清与稳定性升级 + 前端首屏减负**：修复 RDP 2K/4K HiDPI 双重糊屏并新增「超清无损」档位、RDP 改走 256 队列高优通道、修复 SSH VNC 90 秒断线与 Relay 1 GiB 封顶、Windows 内置屏幕共享 60Hz 封顶/15Hz 空闲退避与 Per-Monitor V2 DPI；Web 首屏压降至 `488/491 KB`、`ui-lint` 清零、桌面端多公钥轮换与 `compatdb` 热路径观测 |
| **`v1.3.0 (r543)`** | 2026-12-19 | **架构框架与首屏双端加固**：英文首屏减重 ~131 KB 并纳入双语 520 KB 预算、桌面端入口由 711 KB 降至 53 KB（纳入 120 KB 预算）与布局解耦、noVNC 懒加载；修复 `contractgen` 单次运行过期问题；更新模块支持多 Ed25519 公钥平滑轮换；补齐 CI 契约/V8/Docker 门禁与 `releasegate` 全量 `SHA256SUMS` 校验 |
| **`v1.3.0 (r542)`** | 2026-12-16 | **K8s 运维闭环加固**：本地备份改存面板数据目录 `/var/lib/server-panel/v8-backups`；集群历史日志支持按项目查询（collector 只读 Pod/Namespace + API 放行该只读端点）；还原演练在临时命名空间执行真实 dry-run；新增 K3s 端到端安装测试与 54 项 K8s 自动测试 |
| **`v1.3.0 (r541)`** | 2026-12-16 | **首次初始化引导 & Compose 开箱即用**：空账号首次打开直达「初始化面板」（个人/团队模式，远程地址需一次性初始化码）；登录页精简为居中卡片并默认关闭扫码登录；Docker Compose 镜像内置 schema 自动建库/升级并补齐 README 快速开始 |
| **`v1.3.0 (r540)`** | 2026-12-15 | **正式发布 v1.3.0**：汇总 v1.2.0 以来约 100 次更新并发布 GitHub Releases；新装默认 PostgreSQL 16.16；前端依赖升级至当前大版本最新；手册按钮名与界面完全对齐 |
| **`v1.2.x (r533–r539)`** | 2026-12-15 | **代码编辑器与日志审计跃迁**：2 万文件 Ctrl+P 快速打开、统一字体/主题、补全/合并冲突/暂存/拖拽上传下载/图片预览/LSP 一键安装、CRLF 修复；日志审计例行只读命令每小时汇总（体积降约 95%）、30 天自动压缩归档、「数据占用」与「错误热点」面板；授权卡片与使用手册补全 |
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

面板内的使用手册可从顶部栏的「帮助」按钮打开，直接定位到当前页面对应的章节。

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

## 开发与发布规范

- **界面一致性**：保持现有面板 UI 框架与视觉风格统一，新增界面复用共享组件与语义主题 Token。
- **全链路影响评估**：每项新功能或修复均须同步核验其对关联模块、权限边界、凭据加密、后台任务与备份机制的影响（详见 [2026-10-19 可靠性更新](docs/updates/2026-10-19-credential-backup-session-reliability.md)）。
- **生产真实回归**：每次变更在报告完成前必须完成生产部署与真实环境验收，且升级前务必保留可回滚版本与数据库备份；仅本地测试通过或代码推送成功不代表生产验收完成。
- **高危清理审批**：未经明确确认，禁止执行任何部署目录清理或历史备份删除命令。
