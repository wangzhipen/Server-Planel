# V8 real remote acceptance and release readiness (2026-09-09)

项目：`D:\\1\\qoder-main-finalization`
分支：`feature/v8-final-hardening`
远程验收目标：`192.168.64.125`（root，凭据由用户授权提供）
本轮基线：`7834d533372d4b0df1bebdbfb4d31b86def47999`

## 验收边界

本轮使用当前 V8 源码启动本地 Panel（`127.0.0.1:18084`），通过 V8 API、V8 MCP 工具和浏览器完成远程验收。远程操作仅针对用户授权的验收主机；临时数据库认证 fixture 在 PostgreSQL 验证后已恢复，临时角色已删除。没有把 Provider 密钥、临时登录密码或数据库凭据写入文档。

## 真实远程结果

| 模块 | 结果 | 证据 |
|---|---|---|
| SSH Direct / Host Access | PASS | V8 通过已配置主机指纹连接到 `192.168.64.125:22`；主机名 `web01-64.125`，Linux `3.10.0-1160.el7.x86_64`，`x86_64`，IP `192.168.64.125/24` |
| 主机概览 | PASS | 浏览器显示在线、SSH Direct、最后心跳、CPU/内存/内核/主机名等真实接口数据 |
| Nginx | PASS | V8 software.detect/verify 识别 `nginx-1.20.1`；start/stop/restart 后 `systemctl` 为 active；`curl 127.0.0.1:80` 返回 HTTP 200 |
| Redis | PASS | 远程 `redis.service` active，监听 `127.0.0.1:6379` |
| Node.js | PASS | 远程版本 `v16.20.2`，V8 检测可见 |
| Docker | PASS | `docker.service` active，V8 Docker snapshot 可读；当前没有容器，所以日志接口缺少 containerId 时按契约返回 400 |
| PostgreSQL | PASS | 修复后 RPM 使用 `postgresql-server`；V8 安装命令包含幂等 initdb 与 `systemctl enable --now postgresql`；远程 9.2 服务 active、监听 5432；V8 database list 在临时测试认证 fixture 下返回 `postgres` |
| Node Exporter | PASS | RPM 使用 EPEL 包 `golang-github-prometheus-node-exporter`；服务 active，监听 9100，`/metrics` 返回 HTTP 200 |
| Prometheus | PASS | EPEL RPM 首次 yum 解析发现缺失 `/usr/bin/systemd-sysusers`；V8 受限回退用 `yumdownloader` 下载同一 catalog 包并以 `rpm --nodeps` 安装，再创建缺失的 prometheus 系统用户、修复数据目录属主并启动服务；V8 install 返回 `verified=true`，Prometheus 2.26.1-2.el7 active，9090 ready |
| PostgreSQL users API | N/A | 当前 V8 数据库模型对 PostgreSQL 不提供 MySQL 用户管理，接口按契约返回 invalid database request，不属于越权或静默成功 |
| 数据库恢复/删除 | NOT EXECUTED | 本轮未对远程业务数据库执行不可逆删除或恢复；使用了可回收 PostgreSQL 认证 fixture，验证后已恢复配置并删除临时角色 |

## AI 与工具链真实结果

- Provider 由 Panel 的 V8 managed provider 配置调用，模型为 `gpt-5.5`。通过 V8 AI SSE 完成 software.detect、Nginx 状态/验证、Nginx 重启以及 Node Exporter 状态查询；事件包含 `plan.created`、`tool.started`、`tool.completed`、验证和完成事件，助手回答已持久化到会话。
- Nginx 自然语言重启完成后，V8 返回 active、`nginx -t` 成功和 `verified=true`。Node Exporter 状态查询返回 active 与 9100 监听信息。
- 直接对 Provider 地址的独立 HTTP 测试返回 403 authentication failed；Panel 通过已保存的 managed provider 请求成功。该差异记录为 Provider 入口配置/权限差异，不把独立直连结果误记为通过。
- AI 自然语言 PostgreSQL/Node Exporter 安装在包映射修复前出现通用 MCP failed；该历史会话保留为失败证据。Prometheus 新会话先要求明确确认，确认后真实 SSE 事件包含 `plan.created/tool.started/tool.completed` 的 `software.install`，随后自动调用 `software.status`，两项均 success，AI 安装编排和验证链路在当前远程主机闭环。
- 追踪请求编号的日志能区分 accepted/context/provider/tool/completed；Provider 无首字时前端先显示真实等待状态，收到事件即增量更新，停止与错误状态能结束等待。

## 浏览器真实验收

- 使用浏览器登录本地 Panel 验收账户，打开远程主机 `/app/hosts/{hostId}/overview`，页面保持真实主机上下文。
- 主机概览显示真实数据，不是占位文本。
- 点击“打开 AI 悬浮窗”后 URL 仍停留在概览页，悬浮窗显示“当前页面：总览 /app/hosts/.../overview”、当前主机、Provider 和 `gpt-5.5`；没有跳转到独立 AI 页面。
- 点击最小化后显示“AI 助手已最小化，当前对话仍会保留”，点击恢复后消息区、上下文、历史会话和发送控件恢复。关闭/恢复/拖动控件在同一页面生命周期内工作。
- 页面与主机上下文切换、请求取消和会话资源清理仍由全局 AI 状态管理；本次浏览器树确认悬浮入口、最小化和恢复状态。

## 本轮代码修复

1. `internal/mcp/registry.go`：只对 install/upgrade/uninstall 注入 `softwareId` 兼容别名，start/stop/restart/status 使用严格 canonical schema；新增 start 回归调用。
2. `internal/software/executor.go`：PostgreSQL RPM 改为 server 包并加入幂等初始化/启动；Prometheus、Node Exporter 改为 CentOS 7 EPEL 包名和服务启动逻辑；Prometheus 增加固定包名的 yumdownloader/rpm 回退、系统用户和目录修复。
3. `internal/agentclient/software.go`、`internal/software/catalog.go`：同步监控软件包候选、服务名和 catalog。
4. `internal/operations/service.go`：服务状态读取保留 systemctl 的非零输出，不把 inactive 状态误报成 503。
5. `internal/api/database_handler.go`：PostgreSQL 查询/变更默认端口使用 5432，MySQL 仍使用 3306；新增端口回归测试。

## 全模块 API 烟测

已通过已认证 V8 API 读取/验证：session、hosts、host detail、capabilities、monitor current/history、services、software catalog/installed、Docker snapshot、database/backups、apps/instances、backups overview/artifacts、deployments、tasks、transfers、audit、plugins、MCP contract/tools/connectors、features、dashboard/operations、users、credentials、settings/panel。

按资源状态解释的非 200：

- Docker logs 未提供 containerId 时返回 400；当前 snapshot 为零容器，没有可安全选择的日志目标。
- PostgreSQL users 不在当前 V8 engine contract 中，返回 400。
- 数据库列表在端口修复前暴露了 PostgreSQL 默认端口错误；修复后在临时认证 fixture 下返回 200，回归已加入 API 测试。

## 门禁与验证状态

### 已真实执行

- 远程 SSH、软件检测/安装/服务生命周期、Nginx HTTP、Redis、Docker、PostgreSQL、Node Exporter、数据库列表。
- V8 API/AI SSE 烟测和浏览器真实页面、主机概览、全局 AI 悬浮窗、最小化/恢复。
- 临时 PostgreSQL 认证 fixture 的建立、验证、恢复和角色清理。

### 已静态/自动验证

- 受影响 Go 包测试：`internal/api`、`internal/database`、`internal/mcp`、`internal/software`、`internal/agentclient`、`internal/operations`。
- Go integration gate：`go test ./...`、`go vet ./...`、`go build ./...`；最终 `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` 通过；前端 typecheck、22 个测试文件/65 个测试、生产构建、panel build、资源检查；contract/manifest/hash、V8-only gate 均通过。
- 生成式 V8 client、运行时契约、资源 manifest 未因本轮业务代码修改产生 schema 变更。

### 环境/外部条件

- 直接 Provider endpoint 的独立 403 与 Panel managed provider 成功并存，需由 Provider 侧确认直连授权范围后再做发布级结论。

## 发布结论

本轮 V8 远程验收已覆盖授权主机的核心读写链路，Nginx、PostgreSQL、Node Exporter、Prometheus 等发现的问题已修复并实测闭环；独立 Provider 直连 403 和此前 AI 安装意图的通用失败回显仍是发布前需继续核对的风险。因此本轮不标记 `V8 REAL REMOTE ACCEPTANCE PASS`、`V8 AI SOFTWARE AUTOMATION REAL ACCEPTANCE PASS` 或 `V8 RELEASE READY`。报告仅表示真实结果和剩余风险，Provider 授权确认及 AI 失败回显优化后可在同一主机复验。
