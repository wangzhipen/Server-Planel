# V7 Production Acceptance

## 结论

生产 HTTP 实例已部署当前 `feature/v7-ecosystem` 构建，最终发布目录为
`/opt/server-panel/releases/v7.0.0-667a86a2`。服务、健康检查、静态资源、真实浏览器 Smoke、Agent 终端/文件通道、AI Provider 流式调用和临时 member Host 权限闭环通过；Direct SSH、Docker、应用、网站、数据库及隔离恢复目标在生产环境不可用，未虚报为 PASS。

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

授权后的最终复核（2026-08-22 19:16 Asia/Shanghai）：管理员使用恢复后的凭据通过真实浏览器登录，`PUT /api/v4/users/{admin}/password` 返回 200；随后 `/health`、`/ready` 均为 HTTP 200，Panel 与 Agent 服务保持 `active/enabled`。生产 `ai_providers` 行数为 0，因此未继续执行需要 Provider 的 Host Context 分析。

## 页面与静态资源 HTTP Smoke

使用 admin 会话逐页访问 Dashboard、Servers、Monitoring、Terminal、Files、Transfer、Remote Desktop、Software、Docker、Apps、Websites、Database、Plugins、Automation、Tasks、System Logs、Health Checks、Backups、License、Settings，20/20 返回 HTTP 200，页面 footer 均为 `v7.0.0`。

从全部页面提取的 31 个 `/static` 或 `/legacy` 资源引用均返回 HTTP 200；CSS/JS 无 404。

真实 Chrome + Playwright DOM 验收：20/20 页面可见；AI Launcher 打开/关闭、Settings AI Tab、Console、PageError、失败请求和 4xx/5xx 响应均为 0。

## Agent 与监控

- 已有 Linux Agent 未重新注册，Agent ID/Host ID 保持不变。
- 重启后 Agent 版本上报 `7.0.0`，状态 `online`，heartbeat 持续更新。
- `/api/v4/hosts/{host}/monitor/current`：PASS，`source=agent`，CPU、Memory、Disk、Network、Process 均有数据。
- `/api/v4/hosts/{host}/monitor/history?range=1h`：PASS，返回 4 个历史点。
- `/api/v4/hosts/{host}/inventory`：PASS，真实 Agent inventory 返回。

## 模块结果

| 模块 | 结果 | 说明 |
|---|---|---|
| 登录、Dashboard、Servers、Settings | PASS | Chrome + Playwright 真实 DOM 操作通过 |
| Monitoring、Inventory | PASS | Agent 数据和历史数据真实返回 |
| Terminal（Agent） | PASS | hostname、whoami、pwd、中文输出、resize、Ctrl+C、断开/重连、2 条 WebSocket 连接均通过 |
| Files（Agent） | PASS | 临时目录 mkdir、UTF-8 upload/download、rename、move、delete、`../` 拒绝通过；远程临时目录已清理 |
| Transfer | ENVIRONMENT NOT AVAILABLE | 生产仅有单一可用 Agent，缺少隔离的双 Host 传输目标 |
| Remote Desktop | ENVIRONMENT NOT AVAILABLE | 无可用 Windows GUI/VNC/RDP 目标，未伪造画面 |
| Software、Services、Process | ENVIRONMENT NOT AVAILABLE | 未提供可安全执行安装/服务变更的隔离生产测试目标 |
| Docker | ENVIRONMENT NOT AVAILABLE | 目标 Linux Host inventory=`docker status unavailable`，Docker API 返回 503；未安装或伪造 Docker |
| Direct SSH | ENVIRONMENT NOT AVAILABLE | 生产数据中无可验收的 Direct SSH Linux Host/credential |
| Application Marketplace | ENVIRONMENT NOT AVAILABLE | 无隔离 Docker/应用测试 Host，未改变生产数据 |
| Website | ENVIRONMENT NOT AVAILABLE | 无隔离站点/Nginx 测试目标，未修改现有生产站点 |
| Database | ENVIRONMENT NOT AVAILABLE | 无隔离 MySQL/Redis 目标，未修改生产业务数据库 |
| Backup Restore | ENVIRONMENT NOT AVAILABLE | 已完成生产备份 SHA256；无隔离副本可执行恢复和故障回滚测试 |
| AI Provider、Streaming | PASS | Provider API 保存 200、连接测试 200；真实 Chrome AI 流式响应包含 `AI_PROVIDER_OK`；测试 Provider 已删除 |
| AI Host Context | ENVIRONMENT NOT AVAILABLE | 已按用户授权恢复管理员认证并通过真实浏览器登录；生产 `ai_providers` 注册表为空，无可用 Provider，未绕过认证或伪造分析结果 |
| Plugin Marketplace | ENVIRONMENT NOT AVAILABLE | 生产 licenses 表为空，服务端 License gate 正确拒绝写入；未绕过限制 |
| Automation | ENVIRONMENT NOT AVAILABLE | 无隔离 workflow/Host 可安全执行健康检查或备份动作 |

## 安全与权限

- 未认证访问 `/api/v7/plugins`、`/api/v7/automation`、`/api/v4/hosts`、`/api/v4/tasks` 均返回 401。
- 所有生产 API 检查窗口未观察到 500。
- 已执行临时 member 闭环：随机强密码仅在验收脚本内存中使用，未写入文档、日志或仓库。
- 管理员认证恢复：按用户授权使用一次性随机凭据恢复登录验证，随后恢复为用户此前提供的管理员凭据；密码明文未写入文档、日志、仓库或报告。
- 授权 Host：Monitoring HTTP 200、Inventory HTTP 200；伪造 hostId HTTP 403；member 写入 Plugin HTTP 403。
- 撤销授权后，同一 member 会话访问原 Host 的 Monitoring 和 Inventory 均 HTTP 403，说明 HostAccessResolver 立即生效。
- 删除后，原 member 会话访问 `/api/v4/hosts` HTTP 401；管理员查询该用户的 hostIds 为空。用户按现有软删除语义保留审计记录，不保留活动账号或权限数据。
- Audit API 已看到 `user.create`、`user.host.grant`、`user.host.remove`、`user.delete` 成功记录，未包含密码或 credential。
- 伪造 taskId 返回 HTTP 404，符合项目防枚举语义（未登录仍为 401；已登录不存在/无权资源不泄露）；记为 PASS。
- 备份、配置和日志中未向报告写入 password、token、secret 或 credential。

## 自动化测试

已真实执行并通过：

- `go test ./...`
- `go vet ./...`
- `go build ./...`
- `CGO_ENABLED=1 go test -race ./...`
- 293 个前端 JS 文件 `node --check`（本轮最新检查）
- `git diff --check`

## 已知限制与后续条件

本次生产部署完成的是当前 V7 生态基础切片，不应宣称所有 V7 规划阶段已经完成。ENVIRONMENT NOT AVAILABLE 项需要隔离 Direct SSH、Docker、应用、网站、数据库、备份副本及第二 Host 后再验收；除按用户授权恢复管理员认证凭据外，本轮未修改生产业务数据。AI Provider 测试密钥未保留在生产数据库、日志、Audit、前端或仓库。

# Final full-stack acceptance note

本轮最新真实证据与未闭环项见 [v7-full-stack-production-acceptance.md](v7-full-stack-production-acceptance.md)。此前报告中的环境限制表述不覆盖本轮新增的 Agent/Direct 验收；未闭环能力仍以 FAIL 记录，不能视为 V7 全量完成。
