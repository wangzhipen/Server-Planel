# V7 Full-Stack Production Acceptance

验收时间：2026-08-22（Asia/Shanghai）
环境：腾讯云 Linux，`http://111.230.247.203:8080`（HTTP/WS，无 TLS）
源码分支：`feature/v7-ecosystem`
源码提交：`6cb9f2a`（已推送 `origin/feature/v7-ecosystem`）
生产发布：`/opt/server-panel/releases/v7.0.0-v7fix11`
版本：`v7.0.0`

## 部署与恢复证据

部署使用 `deploy/upgrade.sh`。旧 release 指针、SQLite、环境文件和 Agent 配置均在切换前留有备份；健康检查失败时脚本自动恢复旧指针。本轮曾捕获一次错误的 Windows PE 二进制上传，健康检查未通过并自动回滚到 `v7.0.0-v7fix6`，随后上传正确的 Linux ELF 构建并成功切换到 `v7.0.0-v7fix11`。

最终检查：

- `/health`：HTTP 200，`status=ok`，`version=v7.0.0`，database=true。
- `/ready`：HTTP 200，`status=ready`，agent/auth_session/database/monitoring/remote_desktop/transfer 全部 true。
- `server-panel.service`：active、enabled。
- `server-panel-v4-agent.service`：active、enabled，heartbeat online，未重新 enrollment。
- Panel 与 Agent 均运行 Linux ELF amd64 构建；HTTP/WS 模式保持不变。

部署前 SQLite 备份：6,041,600 bytes，SHA256 `a6044f731f0a86139363259fa8b9ea16b9306fb69cc9fdb3cc2bc968db0f9217`。本轮数据库备份/恢复样本：5,070,848 bytes，SHA256 `144f7138ff637c748599cb2ef78897b9093e69bfac460814306cc1a35158aec1`；创建返回 201，恢复返回 200，恢复后 Backup Center 仍能列出 1 条历史记录。

## 浏览器真实 Smoke

使用 Chrome + Playwright 对登录后真实 DOM 操作；14 个页面均 HTTP 200，CSS 引用 3 个，脚本引用 4--6 个，Console/PageError/requestfailed/异常 4xx/5xx 均为 0：

`Dashboard`、`Servers`、`Monitoring`、`Terminal`、`Files`、`Transfer`、`Docker`、`Apps`、`Website`、`Database`、`Backup`、`Plugins`、`AI/Settings`、`Settings`。

Monitoring DOM 有 6 张指标卡并显示历史区域；Direct SSH Terminal 实际输入 `printf v7_terminal_ok` 返回预期输出；Files 页面显示已连接。AI launcher 的打开/关闭路径在此前同一生产会话中通过；本轮未伪造 Provider 流式结果。

## Linux Agent / Direct SSH

| 模块 | Agent | Direct SSH | 证据 |
|---|---|---|---|
| Enrollment/heartbeat/identity | PASS | PASS（SSH key + known host/fingerprint） | Agent online；Direct host `v7-accept-direct` 连接成功 |
| Inventory/monitor/history | PASS | PASS | 真实 hostname、OS、kernel、CPU、memory、disk、network、load、process；history 返回数据点 |
| Terminal UTF-8 | PASS | PASS | `hostname`、`whoami`、`pwd`、中文/UTF-8 输出、断开重连 |
| Files | PASS（list） | PASS | list、上传、下载及中文路径/AllowedRoots 测试 |
| Software | PASS | PASS | `nginx` preflight/install；Direct 另完成 uninstall/reinstall；任务日志可查 |
| Services/Processes/Ports | PASS | PASS | `sshd` status、服务列表、进程列表、监听端口均真实返回 |
| Docker 基础操作 | PASS | PASS | status、containers、images、inspect、start/stop/restart/logs |
| Docker Compose | PASS | PASS | Agent/Direct `compose_up/ps` 均 200；Direct `compose_down` 已 PASS；Agent 隧道入口现按配置根校验 |

Agent 软件失败的根因是生产 Agent 服务运行在 release 路径，而受限 sudo helper 固定引用 `/usr/local/bin/server-panel-v4-agent`。本轮修复了 `install.sh/upgrade.sh`：每次发布同步安装 root-owned helper，并在生产重新生成 sudoers；随后 Agent `nginx` 安装任务真实返回 success。Agent Compose 的 502 根因是隧道入口仍使用默认 Compose 根目录校验，未使用配置根；修复后 `compose_up/ps` 在生产真实返回 200，并补充了配置根回归测试。

## Docker、Website、Backup

- Docker daemon：28.0.1；Compose：2.32.1；Agent/Direct 快照均标记正确 access mode。Docker Hub 拉取曾超时，因此使用本机隔离的 `v7-accept:*` scratch 镜像；未把网络失败伪装成公共镜像成功。
- Direct Compose 隔离文件位于 `/opt/server-panel/acceptance/v7/compose/docker-compose.yml`，`up/ps/down` 均 PASS。
- Website：OpenCloudOS 使用 `/etc/nginx/conf.d/server-panel-*.conf`；创建、`nginx -t`、reload、本机 Host header HTTP 200 均 PASS。修复了原先 Debian-only `sites-available` 路径和非 root service 操作缺少 `sudo -n` 的问题。
- Backup：数据库创建、SHA256、在线 SQLite restore、恢复后健康检查 PASS。修复了 restore 使用快照后历史记录消失的问题，并增加回归测试。损坏文件/错误 checksum 的拒绝与 rollback 有自动化测试覆盖；未破坏生产备份原件。

## 权限与安全

临时 member 使用随机强密码（未写入报告、日志或仓库）。授权前 Agent/Direct Monitoring、Inventory、Docker 均为 200；撤销后同一会话立即返回 403。伪造 host/agent/task/plugin/backup 的结果为 403 或 404：

```text
agentMonitor=403, directMonitor=403, agentInventory=403,
directDocker=403, fakeTask=404, fakePlugin=404, fakeBackup=403
```

本轮发现并修复了伪造插件 ID 返回插件列表的边界问题：`GET /api/v7/plugins/not-a-plugin` 现在为 404，并有回归测试。Audit/Task 日志未写入 password、token、credential、API key 或数据库密码。

## 未闭环项（真实 FAIL，不是环境跳过）

1. **Database Center 生命周期**：当前生产页面/API只有主机服务状态探测；MySQL/Redis 创建、用户/权限、备份恢复接口并不存在，不能用“安装依赖”伪造为 PASS。
2. **Application Center / Plugin Marketplace**：模板和插件列表可加载，但生产 license 未配置，服务端正确拒绝 marketplace 写入；未绕过 license，也未用外部镜像拉取失败伪造部署成功。
3. **AI Provider/Host Context**：`/api/v4/ai/providers` 返回空列表；无 Provider 时 chat/ops-analysis 正确返回 provider unavailable。当前上下文没有可安全使用的 Provider key，因此未写入或猜测密钥，也未虚报流式 Host Context PASS。
4. **清理确认**：临时 Host、member、SSH user/key、Docker/image/compose、Nginx site、acceptance 目录仍需在用户确认后删除。根据工作区安全规则，本报告生成前未执行不可逆删除。

Windows Agent、Windows RDP/VNC/GUI 按本阶段明确暂停，记为 N/A；以上 Linux 项均以 FAIL 或 PASS 记录，未使用环境跳过掩盖产品缺口。

## 自动化检查

以下命令均在本地源码工作树真实执行通过：

- `go test ./...`
- `go vet ./...`
- `go build ./...`
- `CGO_ENABLED=1 go test -race ./...`
- 全部 293 个 JavaScript 文件 `node --check`
- `git diff --check`

## 结论

当前生产 V7.0.0 已完成真实部署、浏览器 Smoke、Agent/Direct Linux 主链路和两项生产缺陷修复，但仍存在 Agent Compose、Database 生命周期、License-gated Marketplace、Provider-backed AI 及清理确认阻塞。因此本轮不能诚实输出 `V7 PRODUCTION FULL-STACK ACCEPTANCE COMPLETE`；完成上述阻塞并获准删除临时资源后再进行最终 closure。
