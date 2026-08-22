# V7 Production Acceptance

## 结论

生产 HTTP 实例已部署当前 `feature/v7-ecosystem` 构建，最终发布目录为
`/opt/server-panel/releases/v7.0.0-667a86a2`。服务、健康检查、静态资源、Agent 心跳和临时 member Host 权限闭环通过；完整浏览器 Smoke、Direct SSH、Docker、AI Provider 仍受环境条件限制，严格既有 taskId 的 403 断言未执行，未虚报为 PASS。

访问地址：`http://111.230.247.203:8080`

部署时间：2026-08-22 17:37:27 至 17:41:12（Asia/Shanghai）

代码提交：`55e7bb3 fix(v7): production acceptance fixes`；验收文档更新提交见 Git 历史
前序生态切片：`667a86a feat(v7): add ecosystem foundation`

## 发布修复

生产检查发现原部署脚本默认探测 `127.0.0.1:3000`，但生产 HTTP 服务实际监听 `0.0.0.0:8080`；同时 health/footer/Agent 版本仍停留在 V4。修复内容：

- `/health`、`/ready` 和 footer 统一报告 `v7.0.0`。
- Agent 版本统一为 `7.0.0`。
- `install.sh`、`upgrade.sh`、`rollback.sh` 默认使用生产 HTTP 端口 `8080`。
- `upgrade.sh` 在已运行 Agent 时重启同一服务，保留原 Agent 配置和身份。

## 备份证据

备份目录：`/opt/server-panel/backup/pre-v7.0.0-20260822T093610Z`
SHA256 清单校验：PASS（`sha256sum -c` 全部通过）

已备份：

- `v4-panel.db`（包含 users、hosts、agents、permissions、audit、license、plugin、app 数据）
- `panel.db`
- `/etc/server-panel.env`
- `/etc/server-panel-v4-agent/config.json`
- `/etc/server-panel/auth.json`
- 原发布版本指针

备份文件均为 root-only `0600`，未提交仓库。

备份清单（UTC 目录时间 `2026-08-22T09:36:10Z`）：

| 文件 | 字节数 | SHA256 |
|---|---:|---|
| `v4-panel.db` | 5120000 | `af4c888d76cabbce99980e25f55f93744ee5d53c6feeb1e4317ab0a960b83e3b` |
| `panel.db` | 1585152 | `3ddaf009ab848c438e1fbb13e0de79cdc4293cc9e717fb7066eaad787cbedb71` |
| `server-panel.env` | 1129 | `6aeb22909bf5e5c48dbbaa97d80778624a35d5a01689864d433ce8c984809c3e` |
| `agent-config.json` | 288 | `56b9516e4c9a2a9a481fcbea81eb7d08ff6d58221df580cc93ee9d45db68d7a1` |
| `auth.json` | 206 | `624de51fb318af08f7afd5b1dddb0e8ac716b6994b34b98d9d2a3ad6dad428c3` |
| `previous-version` | 21 | `63fd1dd5cf163d51b58c898baff1f0b705478cac7e7e909711bf3c6f73d26aaa` |

以上 SHA256 已在生产机执行 `sha256sum -c` 全部通过。

## 生产服务

| 检查 | 结果 | 证据 |
|---|---|---|
| `server-panel.service` | PASS | `active`、`enabled` |
| `server-panel-v4-agent.service` | PASS | `active`、`enabled` |
| `/health` | PASS | HTTP 200，`status=ok`，`version=v7.0.0`，database=true |
| `/ready` | PASS | HTTP 200，`status=ready`，全部依赖检查为 true |
| HTTP 模式 | PASS | `0.0.0.0:8080`，未启用 TLS |
| 服务重启次数 | PASS | panel=0，Agent=0 |
| 日志 panic/异常重启 | PASS | 验收窗口未发现 panic/fatal/oom |

## 页面与静态资源 HTTP Smoke

使用 admin 会话逐页访问 Dashboard、Servers、Monitoring、Terminal、Files、Transfer、Remote Desktop、Software、Docker、Apps、Websites、Database、Plugins、Automation、Tasks、System Logs、Health Checks、Backups、License、Settings，20/20 返回 HTTP 200，页面 footer 均为 `v7.0.0`。

从全部页面提取的 31 个 `/static` 或 `/legacy` 资源引用均返回 HTTP 200；CSS/JS 无 404。

注意：in-app Browser 初始化因当前环境缺少 browser runtime asset 而失败，因此未能执行真实浏览器 Console 0-error、点击、键鼠和截图验收；HTTP 页面检查不能替代浏览器 PASS。

## Agent 与监控

- 已有 Linux Agent 未重新注册，Agent ID/Host ID 保持不变。
- 重启后 Agent 版本上报 `7.0.0`，状态 `online`，heartbeat 持续更新。
- `/api/v4/hosts/{host}/monitor/current`：PASS，`source=agent`，CPU、Memory、Disk、Network、Process 均有数据。
- `/api/v4/hosts/{host}/monitor/history?range=1h`：PASS，返回 4 个历史点。
- `/api/v4/hosts/{host}/inventory`：PASS，真实 Agent inventory 返回。

## 模块结果

| 模块 | 结果 | 说明 |
|---|---|---|
| 登录、Dashboard、Servers、Settings | PASS（HTTP） | admin 登录成功，页面加载正常 |
| Monitoring、Inventory | PASS | Agent 数据和历史数据真实返回 |
| Files、Terminal、Transfer、Remote Desktop | PARTIAL | 页面和资源加载 PASS；真实浏览器交互未执行 |
| Software、Services、Process | PARTIAL | 页面加载 PASS；未执行真实变更操作 |
| Docker | ENVIRONMENT UNAVAILABLE | 目标 Linux Host inventory=`docker status unavailable`，Docker API 返回 503；未安装或伪造 Docker |
| Direct SSH | ENVIRONMENT UNAVAILABLE | 生产数据中无可验收的 Direct SSH Linux Host/credential |
| Application Marketplace | PARTIAL | 模板 API 返回正常；未部署真实应用，避免改变生产数据 |
| Website / Database | PARTIAL | 页面加载正常；未创建站点或数据库，未改变生产数据 |
| Backup | PARTIAL | 发布前 SQLite 备份及 SHA256 PASS；未在生产执行恢复覆盖测试 |
| AI Assistant | ENVIRONMENT UNAVAILABLE | Provider 列表为空（`managed=[]`, `providers=[]`），无可执行模型调用 |
| Plugin Marketplace | PARTIAL | 列表 API PASS；生产 licenses 表为空，写入功能被服务端 License gate 拒绝，未绕过限制 |
| Automation | PARTIAL | 列表 API PASS；未执行生产健康检查/备份动作 |

## 安全与权限

- 未认证访问 `/api/v7/plugins`、`/api/v7/automation`、`/api/v4/hosts`、`/api/v4/tasks` 均返回 401。
- 所有生产 API 检查窗口未观察到 500。
- 已执行临时 member 闭环：随机强密码仅在验收脚本内存中使用，未写入文档、日志或仓库。
- 授权 Host：Monitoring HTTP 200、Inventory HTTP 200；伪造 hostId HTTP 403；member 写入 Plugin HTTP 403。
- 撤销授权后，同一 member 会话访问原 Host 的 Monitoring 和 Inventory 均 HTTP 403，说明 HostAccessResolver 立即生效。
- 删除后，原 member 会话访问 `/api/v4/hosts` HTTP 401；管理员查询该用户的 hostIds 为空。用户按现有软删除语义保留审计记录，不保留活动账号或权限数据。
- Audit API 已看到 `user.create`、`user.host.grant`、`user.host.remove`、`user.delete` 成功记录，未包含密码或 credential。
- 伪造 taskId 返回 HTTP 404（不存在资源不泄露，当前生产无第二用户任务可用于断言既有资源的 403）；因此该项不标记为严格 403 PASS。
- 备份、配置和日志中未向报告写入 password、token、secret 或 credential。

## 自动化测试

已真实执行并通过：

- `go test ./...`
- `go vet ./...`
- `go build ./...`
- `CGO_ENABLED=1 go test -race ./...`
- 88 个前端 JS 文件 `node --check`
- `git diff --check`

## 已知限制与后续条件

本次生产部署完成的是当前 V7 生态基础切片，不应宣称所有 V7 规划阶段已经完成。要把报告中的 PARTIAL/ENVIRONMENT UNAVAILABLE 项升级为 PASS，需要提供：可验收的 Direct SSH Host、安装 Docker 的测试 Host、AI Provider、应用/数据库测试目标和可登录的浏览器控制面。严格的既有任务 403 越权断言还需要一个可安全清理的跨用户测试任务；本次没有为此在生产留下任务记录。
