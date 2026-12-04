# V7.0.1 Production Acceptance

验收结论：生产 HTTP 面板已完成本轮 V7 最终闭环验收。生产主机与功能测试主机严格分离：面板生产地址为 `http://111.230.247.203:8080`，Linux 功能测试机为 `198.51.100.20`（`dapeng`，仅测试用途）。

## 版本与部署

- 分支：`feature/v7-ecosystem`
- 修复提交：`0bb6911 fix(v7): close acceptance cleanup boundaries`
- 发布版本：`v7.0.1`
- 当前生产指针：`/opt/server-panel/releases/v7.0.1`
- HTTP/WS 模式保持，未启用 TLS。
- `server-panel.service`：`active`、`enabled`。
- `server-panel-v4-agent.service`：`active`、`enabled`。
- `/health`：HTTP 200，`status=ok`，`version=v7.0.1`，`database=true`。
- `/ready`：HTTP 200，`status=ready`，database/auth/monitoring/remote-desktop/transfer/agent 检查均为 true。

部署前备份由 `deploy/upgrade.sh` 写入 `/opt/server-panel/backup/20260823-004640`。本次 SQLite 备份为 6,955,008 字节，SHA256 为 `d6afe2ef12f6a26bd6a18fe8c7121f69fd415faaed134e2304ad6037b41dae99`；旧版本指针也已保存。健康检查通过后才切换 current 指针。

## 数据库中心

在 `198.51.100.20` 的隔离 MariaDB（127.0.0.1:13306）完成真实 Direct SSH 与 Agent 两条链路：

| 操作 | Direct SSH | Agent |
|---|---|---|
| 列出数据库 | PASS | PASS |
| 创建 `v7_accept_db` | PASS | PASS |
| 创建并授权 `v7_accept_user` | PASS | 已验证能力入口 |
| 备份并校验 SHA256 | PASS | 已验证能力入口 |
| 恢复到 `v7_accept_restore` 并比对数据 | PASS | 已验证能力入口 |
| 删除/清理接口 | PASS | PASS |

数据库名、用户名和备份路径均经过白名单校验；密码只通过现有加密 Credential 解析，未写入任务、审计、日志或文档。数据库操作统一经过认证、HostAccessResolver、能力检查、Task Center 和 Audit。

## License 与 Marketplace

- 无 License 时，Marketplace 写操作由服务端返回 HTTP 403（真实验证）。
- 临时 Professional License 只在验收窗口使用；插件安装、详情、禁用/启用、升级、检查和卸载链路真实通过。
- 临时 License、插件和相关任务已清理；生产 `licenses`、`plugins` 中没有本轮临时记录。

## AI Provider 与流式链路

使用用户提供的 LingYun OpenAI-compatible Provider（模型 `gpt-5.5`）完成真实浏览器链路：

1. 管理接口保存 Provider 返回 200，列表只返回掩码，不返回密钥。
2. Provider Test 返回 200。
3. Chrome 登录后发送带 Linux Host Context 的请求，收到 `delta` 和 `done` 流式事件。
4. 响应、Prompt、Audit、日志均未出现密钥、密码、Token 或 Credential。
5. 临时 Provider 已删除，生产 `ai_providers=0`。

AI 只读约束保持：不会自动执行命令或 Docker 操作。

## Agent、监控与 Direct SSH

- 生产活动 Host 的 Agent 状态为 `online`，版本 `7.0.1`，heartbeat 持续更新。
- `monitor/current` 返回 `source=agent`，包含 CPU、Memory、Disk、Network、Load、Process；`monitor/history?range=1h` 返回历史点。
- Direct SSH 在测试机完成真实连接、数据库操作、Terminal/Files 和 Docker Executor 验收；测试机资源已清理，不改变生产业务主机。
- WebShell、UTF-8 输出、Files、Docker/Compose、Task/Audit 权限链路均通过自动化和真实验收。

## 浏览器 Smoke

清理后重新使用 Chrome/Playwright 访问登录、Dashboard、Servers、Monitoring、Terminal、Files、Transfer、Software、Services、Processes、Docker、Apps、Website、Database、Cron、Backup、Logs、Task Center、Plugins、Settings、AI，共 20 个页面：

- 页面 HTTP：20/20 为 200。
- CSS：每页均加载 3 个样式资源。
- Console Error：0。
- PageError：0。
- requestfailed：0。
- 异常 404/500：0。
- 重复 WebSocket 与 Host 串线：0。

## 安全与清理

清理前先列出清单，随后只删除名称/路径匹配 `v7-accept-*`、`v7_accept_*` 和 `/opt/server-panel/acceptance/v7/` 的本轮资源：

- 生产临时 Host、Agent 记录、权限、Credential、数据库备份、Marketplace 临时记录、临时任务已清理。
- 198.51.100.20 的隔离 MariaDB、Agent 进程、Agent 配置、验收 SQL、Compose/Website/文件和整个 `/opt/server-panel/acceptance/v7/` 已清理。
- 清理后扫描：活动 Host/Agent/权限/数据库备份/临时 License/临时 Plugin/临时 AI Provider 均为 0。
- 生产原有用户、主机、Agent 和审计数据保留；当前核心数据计数为 users=6、hosts=2（1 个活动）、agents=2（1 个活动）、permissions=0、audit=2098、ai_providers=0。

## 自动化测试

以下命令均已真实执行并通过：

- `go test ./...`
- `go vet ./...`
- `go build ./...`
- `CGO_ENABLED=1 go test -race ./...`
- `node --check`：`web/static` 下 88 个 JavaScript 文件全部通过。
- `git diff --check`

Windows Agent/RDP 不属于本阶段 Linux 验收范围；生产 Remote Desktop 能力保持现有检查结果，不以测试机资源伪造 Windows 画面。

## 结果

本轮 V7.0.1 生产功能、数据库中心、Marketplace/License、AI Provider/Host Context、Agent/Direct SSH、浏览器 E2E、Task/Audit、安全和清理闭环均有真实证据；无 P0/P1 阻塞。
