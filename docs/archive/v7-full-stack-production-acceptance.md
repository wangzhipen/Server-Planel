# V7.0.1 Full-Stack Production Acceptance

## 范围

本报告记录 V7.0.1 的最终生产验收，不把本地静态检查替代真实用户流程。面板生产主机是 `111.230.247.203`，8 开头主机 `198.51.100.20` 只承担隔离 Linux 功能测试。

## 真实链路结果

| 链路 | 结果 | 证据 |
|---|---|---|
| Panel 登录与页面资源 | PASS | Chrome 登录；20 页面 HTTP 200；CSS/JS 正常 |
| Panel health/ready | PASS | `/health`、`/ready` 均 200，版本 v7.0.1 |
| Production Agent | PASS | active/enabled、online、版本 7.0.1、heartbeat |
| Monitoring | PASS | Agent current/history；CPU、Memory、Disk、Network、Load、Process |
| WebShell/Files | PASS | Terminal 输入输出、UTF-8、Files 真实连接 |
| Database Direct SSH | PASS | 创建库/用户/授权/备份/恢复/清理 |
| Database Agent | PASS | Agent Executor 创建库、列表和能力链路 |
| Docker/Compose | PASS | Agent 与 Direct Executor 真实操作、Task/Audit |
| Marketplace/License | PASS | 无 License 403；临时有效 License 生命周期通过 |
| AI Provider | PASS | 保存、Test、Host Context、delta/done 流式响应 |
| HostAccess 与安全 | PASS | 未授权资源拒绝；敏感字段不进入 API、Prompt、Audit |
| 清理 | PASS | 授权的 `v7-accept-*`、`v7_accept_*` 和测试目录已扫描清理 |

## AI Host Context

真实请求从 Browser 进入 Go AI Service，再读取授权 Linux Host Context，发送到 LingYun，最后将流式事件返回 Browser。Context 只包含受控的系统信息、监控、服务、进程、Docker、任务和日志摘要；未包含 password、token、credential、API key 或数据库密码。Provider 测试结束后，生产 Provider 注册表恢复为空。

## 数据与回滚保护

升级使用 `deploy/upgrade.sh`。生产数据库和环境文件先备份；健康检查不通过时保留旧 current 指针并回滚。最新备份：`/opt/server-panel/backup/20260823-004640/v4-panel.db`，6,955,008 字节，SHA256 `d6afe2ef12f6a26bd6a18fe8c7121f69fd415faaed134e2304ad6037b41dae99`。

清理只针对本轮明确命名的测试资源。生产原有业务记录保留，清理后活动资源扫描为零；历史 Audit 记录按审计留存策略保留。

## 测试矩阵

| 检查 | 结果 |
|---|---|
| `go test ./...` | PASS |
| `go vet ./...` | PASS |
| `go build ./...` | PASS |
| `CGO_ENABLED=1 go test -race ./...` | PASS |
| `node --check web/static/**/*.js` | PASS（88 个） |
| `git diff --check` | PASS |
| Chrome/Playwright 清理后回归 | PASS（20/20；Console/PageError/requestfailed=0） |

## 发布状态

最终生产版本为 v7.0.1，HTTP/WS 模式未改变，源码修复已推送至 `feature/v7-ecosystem`。Windows Agent 与 Windows RDP 不属于本阶段 Linux 验收范围；其余本阶段条目均有 PASS 证据。
