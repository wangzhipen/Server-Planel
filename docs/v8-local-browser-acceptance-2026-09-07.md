# V8 本地浏览器真实验收记录（2026-09-07）

## 验收范围

- 入口：V8 React Core `/app`，未使用已舍弃的旧版 `/servers`。
- 面板：`http://127.0.0.1:8084`，本地验收数据库 `data/v8-acceptance.db`。
- 测试主机：`验收主机-192.168.64.125`，直连 SSH，root 凭据已保存为服务端加密记录；本文不记录密码。
- 远端实测：Linux `3.10.0-1160.el7.x86_64`，Docker `1.13.1`，docker-compose `1.18.0`。

## 真实执行结果

| 模块 | 结果 | 证据 |
| --- | --- | --- |
| 面板健康检查与运行时契约 | 已真实执行 PASS | `/health` 返回 `status=ok`；V8 前后端契约 hash 一致，浏览器显示“契约正常”。 |
| 主机接入与概览 | 已真实执行 PASS | 192.168.64.125 SSH 连接成功；概览显示在线、Linux、CPU/内存/磁盘/负载/运行时间等采样。 |
| 监控 | 已真实执行 PASS | 读取真实 CPU、内存、磁盘、负载、运行时间、TCP 22 和心跳数据。 |
| 终端 | 已真实执行 PASS | 通过 UI 建立会话并执行 `echo v8-acceptance`，收到远端输出。 |
| 文件 | 已真实执行 PASS | 通过 UI 连接受控 `/tmp` 根目录并读取文件列表。 |
| 传输 | 已真实执行 PASS | 页面和接口正常，当前无传输任务时显示空状态。 |
| 服务/进程/端口 | 已真实执行 PASS | 读取真实进程（含 mysqld、dockerd-current、redis-server）及监听端口/连接。 |
| 软件发现 | 已真实执行 PASS | 发现 Apache、PHP、OpenJDK、Python、Node.js、Nginx、Redis、Memcached、Docker 等版本。 |
| 软件安装 | 已真实执行 PASS | V8 UI 选择 Tomcat，确认后任务进入运行中并成功；清单出现 `7.0.76-16.el7_9`。 |
| 软件卸载 | 已真实执行 PASS | V8 UI 确认卸载后任务成功；再次发现显示 Tomcat `installed=false/serviceStatus=absent`。 |
| Docker 概览/网络 | 已真实执行 PASS | 真实读取 Docker 运行中、0 容器、0 镜像和 3 个系统网络。 |
| Docker 删除 | 已真实执行 PASS | V8 UI 创建专用网络 `v8-acceptance-net`，刷新可见；通过 UI 确认删除后远端仅剩 `bridge/host/none`。 |
| Compose | 已真实执行 PASS | 读取远端 compose 版本 `1.18.0`，运行时可用。 |
| 定时任务/网络/网站/数据库 | 已真实执行 PASS | UI 真实进入并调用查询/检查接口；定时任务、网络、网站配置检查、数据库状态返回成功或明确空状态。 |
| 备份/传输/部署/应用中心 | 已真实执行 PASS（空数据） | 页面、列表接口和空状态可用；当前验收库没有可恢复备份、部署或应用实例。 |
| 插件、MCP、审计、任务、用户、设置、搜索、通知 | 已真实执行 PASS | V8 路由和页面正常打开，列表/空状态/权限界面可用。 |
| AI 诊断/AI 助手 | 配置前置条件未提供 | 页面可用；本地验收未配置 AI Provider，因此没有伪造模型调用结果。 |

## 本轮修复

1. Windows PowerShell 终端改为可持续交互 PTY，修复命令输出不流式返回。
2. 重新生成 V8 合约客户端、React 静态包和 manifest；`/app` 深链接刷新保持在 React Core。
3. 直连主机无 Agent 记录时，能力接口改用真实监控采样并保留主机概览信息。
4. 直连主机系统类型为 `unknown` 时，Docker/Compose 由远端探测决定可用性；明确 Windows 仍拒绝。
5. 直连主机补充真实软件清单发现，修复软件状态字段和安装清单版本显示。
6. 软件任务契约新增 start/cancel；V8 软件 UI 创建任务后立即启动，安装/卸载不再停留在 pending。
7. 软件目录、任务、计划结构补齐 JSON 契约字段，修复前端读到 `ID/Status` 大写导致的占位符问题。
8. yum 操作启用 `skip_if_unavailable`，第三方镜像短暂不可用时继续使用健康仓库。
9. Docker 网络创建/删除成功后自动刷新网络列表。

## 静态与构建验证

以下命令均已真实执行并通过：

- `go test ./... -count=1`
- `go vet ./...`
- `go build ./...`
- `frontend/npm run typecheck`
- `frontend/npm test -- --run`（23 个文件，64 个测试）
- `frontend/npm run build`
- `go run ./cmd/contractgen`
- `go run ./cmd/manifestgen`

## 验收分类说明

- **已真实执行**：通过内置浏览器或带登录态接口对本地 V8 面板和 192.168.64.125 发起了真实请求，并核对返回状态/远端结果。
- **静态检查通过**：仅表示代码、类型、测试、构建或生成物验证通过，不替代远端操作证据。
- **配置前置条件未提供**：功能入口可用，但验收环境没有必要的外部配置（本轮仅 AI Provider）。
- 本轮曾在自动化突发批量访问时触发面板 429 限流；降低频率并重启验收进程后复测通过，这不是最终功能失败。
