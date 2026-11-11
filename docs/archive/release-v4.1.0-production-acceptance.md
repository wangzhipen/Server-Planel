# V4.1.0 生产部署验收报告

## 结论

生产 HTTP 实例已从 v4.0.1 升级到 v4.1.0，服务和就绪检查通过，现有生产数据及 Agent 身份保持不变。浏览器登录后的完整 Smoke 受当前 in-app Browser 控件超时阻塞，以下明确区分了真实执行、静态/API 检查和环境限制；未将阻塞项虚报为 PASS。

部署时间：2026-08-21 17:42:29（Asia/Shanghai）  
验收时间：2026-08-21 18:00（Asia/Shanghai）  
访问地址：<http://111.230.247.203:8080>  
代码：`main`，`v4.1.0`，`04616f3`  
运行模式：HTTP；WebSocket 按 HTTP 页面派生 `ws://`，未启用 HTTPS/TLS。

## 1. 部署与回滚准备

使用 `deploy/upgrade.sh` 部署。升级脚本保留旧版本指针、复制数据库，并在健康检查失败时恢复旧指针和数据库；本次升级前另行停止服务完成 SQLite 一致性备份。

备份目录：`/opt/server-panel/backup/pre-v4.1.0-20260821-174042`  
升级脚本备份：`/opt/server-panel/backup/20260821-174229`

备份文件的 SHA256 校验已在生产机执行，`v4-panel.db`、`server-panel.env`、Agent 配置和认证配置均返回 `OK`。报告不记录配置内容、密码、Token 或凭据。

生产当前版本指针：`/opt/server-panel/releases/v4.1.0`  
旧版本回滚指针仍记录在升级备份目录中。生产二进制 SHA256 与构建产物一致：

- `server-panel-v4`: `01202b5bba7eb685d7cb33cc027299560734e110f227370d68b993080a9a2c4d`
- `server-panel-v4-agent`: `8749ad6546a44f79c7ae78d99afe30c322a163d5ca58176d1e8ce801f02b0814`

## 2. 生产服务检查（真实执行）

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| `/health` | PASS | HTTP 200，`status=ok`，`version=v4.1.0`，数据库检查为 true |
| `/ready` | PASS | HTTP 200，`status=ready`，agent/auth_session/database/monitoring/remote_desktop/transfer 全部为 true |
| `server-panel.service` | PASS | `active`、`enabled` |
| `server-panel-v4-agent.service` | PASS | `active`、`enabled` |
| HTTP 监听 | PASS | `0.0.0.0:8080` |
| TLS | 按要求未启用 | 未修改 HTTP 部署模式 |
| systemd 日志 | PASS（有既有非致命提示） | 当前运行日志无启动失败或运行时错误；仅存在既有 `StartLimitIntervalSec` 配置提示，服务仍 active |

## 3. 数据保留与 Agent 回归（真实执行）

升级前备份与升级后数据库对比结果：

| 数据 | 升级前 | 升级后 | 结果 |
| --- | ---: | ---: | --- |
| users | 3 | 3 | PASS |
| hosts | 2 | 2 | PASS |
| agents | 2 | 2 | PASS |
| permissions（两张授权表合计） | 0 | 0 | PASS |
| audit_events | 100 | 100 | PASS |
| ai_providers | 0 | 0 | PASS（生产未配置 Provider） |

当前 Agent 两条既有身份均为 `online`，没有重新注册；最新监控样本存在 2 条，`monitoring_samples` 为 16 条。生产中的两个 Agent 身份显示为 OpenCloudOS，未发现 Windows Agent，因此 Windows Agent/Service 回归属于环境不可用，不是代码 PASS。

Host 当前为 2 条，其中 1 条启用；未在验收期间启用、删除或重绑任何生产 Host。

## 4. 核心功能与新增模块

| 模块 | 状态 | 说明 |
| --- | --- | --- |
| 登录、Dashboard、Servers、Monitoring | API/静态检查通过 | `/health`、`/ready` 和认证边界正常；需登录后的浏览器操作见第 6 节 |
| Terminal / Files / Transfer | API/静态检查通过 | HTTP 页面派生 `ws://` 的运行时契约由自动测试覆盖；未在生产发起数据变更任务 |
| Remote Desktop | 环境限制 | readiness 为 true，但生产没有 Windows GUI/VNC/RDP 目标，未伪造目标或绕过权限 |
| AI Assistant | 环境限制 | `ai_providers=0`，无 Provider API Key，未发送消息或修改配置 |
| Task Center | 环境限制 | `tasks=0`，为保护生产数据未创建/取消/重试真实任务；页面/API 路由存在且未认证请求返回 401 |
| System Log Center | 部分通过 | `system_logs=79`，来源记录存在；敏感词扫描结果为 0；导出和交互需登录后的浏览器确认 |
| Health Check | 部分通过 | Agent 样本和监控样本存在；`health_checks=0`，未在生产停止服务制造异常，也未写入巡检记录 |
| Backup Center | 部分通过 | 部署前数据库/配置/Agent 配置备份及 SHA256 已通过；未在生产执行恢复覆盖测试 |
| License | 环境限制 | `licenses=0`，未配置 License，未伪造有效/过期 License |
| 权限回归 | 未执行生产写入操作 | 未创建测试 member、授权或撤权；未对生产数据做越权试验。未认证 Host/Task/Log/Backup API 均返回 401 |

System Log 与 Audit 元数据中 `password`、`token`、`credential`、`secret` 的敏感词计数均为 0。日志内容、认证配置和 Agent 凭据未导出到本报告。

## 5. HTTP/API/静态资源检查（真实执行）

- `/`、`/login` 及 Dashboard、Servers、Monitoring、Terminal、Files、Transfer、Remote Desktop、AI、Task Center、Logs、Health Check、Backup、License、Settings、Users、Audit 页面入口均返回 HTTP 200 登录壳页面。
- 未认证访问 `/api/v4/hosts`、`/api/v4/tasks`、`/api/v4/system-logs`、`/api/v4/health-checks`、`/api/v4/backups`、`/api/v4/ai/providers` 返回 401，符合鉴权边界；未观察到 500。
- 生产静态 JS/CSS（包括 Terminal、Task Center、System Log、Health Check、noVNC 页面资源）返回 HTTP 200；静态响应 `Cache-Control: no-cache`，并带有最新 `Last-Modified` 时间。
- 自动测试覆盖 HTTP 页面下 Terminal、Files、Desktop WebSocket 地址使用 `ws://`，HTTPS 页面才使用 `wss://`。

## 6. 真实浏览器 Smoke

已使用生产地址打开 in-app Browser，读取到真实登录页（标题“服务器管理面板”、用户名/密码表单和登录按钮）。在登录表单输入控件定位、截图和后续点击阶段，浏览器控件连续超时并重置，未能取得登录后的页面、Console 或 Network 证据。

因此下列项目标记为 **ENVIRONMENT BLOCKED**，不是 PASS 或代码 FAIL：

- admin 登录后的 Dashboard、导航点击和返回流程；
- Terminal 中文输入输出、Files 上传下载、Transfer 任务操作；
- Remote Desktop 画面与键鼠；
- AI 面板点击/拖动/消息；
- 登录态下的 Console 0 error、Network 0×500；
- member 授权、撤权和伪造 ID 的真实浏览器流程。

复验条件：在可正常执行输入/截图的浏览器会话中，用现有生产账号登录后重新执行上述只读和受控 Smoke；不要在生产创建临时任务、Provider、License 或恢复备份。

## 7. 自动化测试（本地 clean release worktree，真实执行）

| 命令 | 结果 |
| --- | --- |
| `go test ./...` | PASS |
| `go vet ./...` | PASS |
| `go build ./...` | PASS |
| `CGO_ENABLED=1 go test -race ./...` | PASS |
| `node --check`（全部 `web/**/*.js`） | PASS |

## 8. 生产状态与限制

生产已运行 v4.1.0，服务 active/enabled，健康和就绪检查通过，数据库和 Agent 身份未丢失，HTTP/WS 模式保持不变。当前不能宣称“全部用户流程 PASS”，原因仅为：

1. in-app Browser 交互控件在登录页超时，阻塞了登录后真实 Smoke；
2. 生产没有 Windows Agent/GUI 目标；
3. 生产没有 AI Provider、License 和待执行 Task 数据；
4. 为遵守“不修改生产数据”，没有创建任务、member、License、Provider，也没有停止服务制造 Health Check 异常或执行恢复覆盖测试。

回滚入口：使用 `/opt/server-panel/backup/20260821-174229` 中的旧版本指针和数据库备份，按 `deploy/upgrade.sh` 的失败回滚路径执行；本次未触发回滚。
