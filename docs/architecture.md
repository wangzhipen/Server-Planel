# 架构概览

## 组成

```text
浏览器 / Windows 客户端
   │  HTTPS 8443（会话 + CSRF；WebSocket：终端、文件、事件）
   ▼
server-panel（Go，单进程）
   ├─ /api/v8 网关：请求 ID → 认证 → 主机权限 → 限流 → 审计 → 契约校验 → 业务 Handler
   ├─ 业务服务：主机、监控、告警、备份、网站、数据库、Docker、K8s、AI……
   ├─ 任务中心：所有耗时操作都是可查询、可取消的任务
   ├─ PostgreSQL（唯一的业务数据库）
   ├─ Prometheus（监控历史，按指标目录查询）
   └─ guacd（RDP / VNC 的浏览器渲染）
   ▲
   │  Agent 主动连回：WebSocket /agent/v8（HTTPS，证书指纹固定；不通时经 Relay 的 443）
   │
被管理的主机：server-panel-agent-v8
   ├─ software-broker：以 root 安装、卸载软件的受限代理
   └─ docker-broker：只开放允许的 Docker 操作的受限代理
```

另有两种接入方式：**SSH 直连**（面板用保存的 SSH 凭据连接，无需 Agent）和 **Windows Agent**（同一协议，Windows 服务）。

## 请求怎样走

1. React 页面通过生成的 V8 客户端调用 `/api/v8/*`。
2. 网关按契约（`contracts/*.yaml` → `cmd/contractgen` 生成）检查路径、参数和权限级别；契约外的少数路由在 `internal/web/route_policy.go` 里逐条登记权限。
3. Handler 调用服务层；涉及主机的操作经主机连接层发给 Agent（或 SSH），结果以结构化数据返回。
4. 每个改动都写审计。审计记录用 HMAC-SHA256 串成哈希链，每天自动校验一次。

## 数据放在哪

| 数据 | 位置 |
|---|---|
| 账号、主机、凭据（加密）、告警、任务、审计、设置 | PostgreSQL |
| 凭据加密密钥 | `/etc/server-panel.env`（权限 600），面板备份里有一份 |
| 监控历史 | Prometheus（保留 15 天，至多占磁盘十分之一） |
| 面板备份、证书、升级状态 | `/var/lib/server-panel/` |
| 业务备份归档 | 本地存储 + 可选的对象存储 / SFTP 异地副本 |

## 以 root 运行的部分

面板进程本身以 `server-panel` 用户运行，不能直接改系统。需要 root 的事由独立的 systemd 单元完成，面板只写请求文件：

| 单元 | 作用 |
|---|---|
| `server-panel-backup` | 面板自身备份（每日 + 按需） |
| `server-panel-upgrade` | 安装面板下载并验证过的新版本（再次验签） |
| `server-panel-rollback` | 切回上一个版本 |
| `server-panel-upgrade-recover` | 升级中途断电后开机恢复 |
| `server-panel-local-agent` | 面板本机的 Agent |

## 安全边界

- 浏览器到面板：HTTPS（自签或受信任证书），HSTS、内容安全策略（每次响应一个随机数）、CSRF 令牌；可选地址白名单、安全入口、两步验证。
- 面板到 Agent：Agent 主动连出，固定面板证书指纹；每台主机有独立凭据，可随时吊销。详见《Agent 安全说明》（agent-security.md）。
- 权限：管理员、运维、普通用户、只读四种角色；运维和普通用户按主机或主机组授予查看 / 操作 / 管理级别。
- AI：调用的都是服务端强制鉴权的工具；高危操作必须人工确认（L2/L3），绕不过去；发给模型的内容默认隐藏密码、密钥和令牌。
- 升级包：发布方 Ed25519 签名，面板和 root 单元各验一次。

## AI 助手

AI 服务（`internal/ai`）接入 OpenAI 兼容或 Anthropic 接口，通过 MCP 工具（`internal/mcp`、`internal/aitools`）读取和操作主机。工具按风险分级，写操作走与人工操作相同的权限和审计。外部 AI 客户端也可以经 MCP 接口使用同一组工具。

## Windows 客户端

`desktop/` 是一个 Go 程序，界面用 WebView2 加载面板，并内置本地网关（远程桌面、端口转发、本地文件）和虚拟机实验室（QEMU）。更新由面板 `/desktop/` 提供，Ed25519 签名校验后替换。

## 代码目录

| 目录 | 内容 |
|---|---|
| `cmd/panel` | 面板主程序 |
| `cmd/agent` | Agent |
| `cmd/relay` | 443 中继 |
| `cmd/panelctl`、`cmd/panel-admin` | 本机管理命令（备份解密、发布包验签、重置密码等） |
| `cmd/contractgen` | 由契约生成 Go 与前端代码 |
| `internal/` | 各业务模块 |
| `frontend/` | React 界面（构建结果在 `web/static/react`，不进 git；本地用 `bash scripts/build-bundle.sh` 构建） |
| `deploy/` | 安装、升级、回滚、备份脚本和 systemd 单元 |
| `desktop/` | Windows 客户端 |
| `contracts/` | 接口契约 |
