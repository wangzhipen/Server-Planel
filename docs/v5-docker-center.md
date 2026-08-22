# V5 Phase 1：Linux Docker Center

分支：`feature/v5-linux-product`。本阶段只面向开发验收主机，不部署或修改生产环境。

## 架构

```text
浏览器 Docker 页面
      │ HostAccessResolver + Session
      ▼
Panel /api/v4/hosts/{hostId}/docker
      │ purpose-bound docker session / authenticated Agent credential
      ▼
Linux Agent（固定 Docker action → exec.CommandContext，无 shell 输入）
      │ DockerResponse
      ├── docker_hosts / docker_containers / docker_images（事务替换快照）
      ├── Task Center（mutating action：queued → running → success/failed）
      ├── Audit（view/start/stop/restart/remove/logs/compose）
      └── AI Context（只读状态、容器状态和日志摘要）
```

Docker 管理不是 Kubernetes。Agent 只执行协议中列出的 `status`、`containers`、`inspect`、`images`、`logs`、`start`、`stop`、`restart`、`remove`、`compose_ps`、`compose_up` 和 `compose_down`；浏览器不能提交任意 Docker 命令或 shell 文本。

Compose `ps/up/down` 仅接受受控根目录下的绝对路径。Panel 可通过 `PANEL_V4_DOCKER_COMPOSE_ROOTS` 配置分号分隔的根目录；未配置时使用 `/opt/server-panel/compose` 和 `/etc/server-panel/compose`。Agent 可通过 `PANEL_AGENT_DOCKER_COMPOSE_ROOTS` 使用同一 allowlist，形成 Panel/Agent 双重校验。

## 能力和数据模型

在线 Linux Agent 仅在注册身份声明 `docker_management` capability 时显示 Docker 管理控件。Agent 真实执行 `docker --version`、`docker version` 和 `docker compose version`，daemon 不可用时返回 stopped，不伪造版本或容器数据。

新增持久化表：

- `docker_hosts`：每个 Host 一条 Docker/Compose 版本、installed/running、状态和更新时间。
- `docker_containers`：Agent 的容器 ID、名称、镜像、状态、端口和创建时间。
- `docker_images`：Agent 的镜像 ID、仓库、标签、大小和创建时间。

快照在事务内删除并写入同一 Host 的容器和镜像，避免页面看到半套数据；日志通过 `tail` 限制，Agent 最多返回 5000 行和 512 KiB。

## 权限和审计

所有 Docker API 和 Agent session 均先通过 `HostAccessResolver`。admin 可访问全部启用 Host；member 只能访问已授权 Host，越权、伪造 Host ID 或容器 ID 返回 `403`/拒绝。Agent capability 也在 Panel 侧按注册记录校验，旧 Agent 或 Windows Agent 不能执行 Docker 请求。

浏览、启动、停止、重启、删除、日志和 Compose 操作写入 Audit；任务和 Agent 日志只记录 action、状态、行数等非敏感摘要。密码、token、credential、secret 和 authorization 不进入日志、任务源数据或 AI Context。AI 仅读取 Docker 快照和日志摘要，不能执行 Docker action。

## Task Center 接入

容器启动、停止、重启、删除和 Compose up/down 创建 `source=docker` 任务并持久化生命周期。失败任务可按原始结构化请求重试；重试会重新解析任务所有者角色，不把 member 提升为 admin。同步 Agent 请求完成后进入 success/failed，取消仅对仍可取消的底层任务生效。

## 验收

已执行静态/自动验证：

- Docker 请求白名单、参数注入拒绝、容器/镜像解析和日志上限测试。
- Controller/API 的 Host 权限测试：member 未授权 Host 和伪造 Host ID 均为 `403`；授权但无 Agent 为 `503`。
- Docker 页面 capability gate 测试：无在线 Linux Agent capability 时不渲染管理控件。
- `go test` 定向覆盖 `internal/docker`、`internal/agentclient`、`internal/web`、`internal/migration`、`cmd/panel`。

真实开发主机 `8.130.42.52`：TCP/22 可达；本次密码 SSH 认证未通过，因此未在远端安装 Docker、未注册 Agent，也未执行容器启停或浏览器端到端验收。上述项目需在该主机指向本分支 Panel 后执行；报告为环境限制，不标记为虚假 PASS。生产环境未连接、未部署、未修改。

## 安全限制

- 不接受任意命令、可执行路径、shell 元字符或 `..` 路径。
- Compose 仅允许受控文件路径和 `ps/up/down`。
- Agent 会解析 Compose 文件真实路径并再次校验 allowlist，阻断根目录内指向外部的 symlink。
- `inspect` 只返回 ID、名称、镜像、状态、健康、创建时间和端口摘要；不会返回 Env、Labels 或其他可能包含 secret 的字段。
- 容器日志有行数和字节上限。
- Docker 表通过 Host 外键级联清理，任务源只保存结构化请求，不保存凭据。
