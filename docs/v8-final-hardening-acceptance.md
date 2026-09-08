# V8 Final Blocker Closure Acceptance

- 项目：`D:\\1\\qoder-main-finalization`
- 分支：`feature/v8-final-hardening`
- 基线：`5a93ab0`
- 本轮状态：继续修复，未宣称 Release Ready

## 本轮已闭环

1. **V8-only 旧入口**
   - `V8Only=true` 时不再向 mux 注册 V4/V6/V7/Legacy API、旧 Agent、旧 CSS/Legacy 根。
   - 旧 API、旧静态资源由生产入口统一返回 404；React 页面别名仍只做页面跳转。
   - 回归：`TestV8OnlyRedirectsLegacyPagesAndReturnsNotFoundForLegacyTransport`。

2. **Agent WebSocket 慢消费者断线清理（P1）**
   - 根因：session 队列满时 `dispatch` 阻塞在发送分支，客户端断开无法触发 Peer 清理。
   - 修复：`dispatch` 同时监听 Peer/Session 关闭，并设置有界背压超时；超时主动关闭 Peer，复用正常清理路径。
   - 真实 TCP 压测：8 peers、32 sessions、5120 frames、4 KiB payload，峰值累计分配 48,529,960 B，goroutines 2→3，错误 0，残留 peers/channels 0，PASS。

3. **软件升级任务迁移（P1）**
   - 根因：Service 接受 `upgrade`，旧 `software_tasks` CHECK 仅允许 install/uninstall，导致已受理升级无法落库。
   - 修复：新建表直接允许 upgrade；旧数据库启动时事务重建 software_tasks、events、logs，显式复制全部持久字段。
   - 回归：旧约束重建、历史任务保留、upgrade 新写入通过；本地 SQLite 文件系统 fixture 已执行 install→upgrade→失败→重试→uninstall，最终文件状态和 5 条任务记录均正确。

4. **Direct SFTP**
   - V8 host 授权、上传/分片下载/中文重命名/删除/rmdir/越界拒绝和重启后主机上下文竞态均已覆盖。
   - `go test ./internal/directfile -count=1` PASS。

5. **前端构建产物与运行时契约**
   - 本轮构建后重新运行 `manifestgen`，再执行 `contractgate`，修复了构建产物更新后首次加载出现的契约提示。
   - 浏览器最终显示“契约正常”；后端 API hash 为 `8b96b6355dbee005953613f422b92a896ff0a60eedcfa265cafdf481171f7163`。

## 全模块覆盖

| 模块 | 代码链路 | 自动化 | 真实/夹具验收 |
|---|---|---|---|
| Dashboard、Hosts、Credentials | PASS | Go + V8 gateway | 浏览器 PASS |
| Workspace 概览/监控/终端/文件/服务/进程/端口/计划任务/网络 | PASS | service/web/race | Host 192.168.64.125 概览、Direct SFTP PASS；长压测 PASS |
| Software | PASS | lifecycle + migration + race | SQLite filesystem fixture PASS；真实远端包升级未执行 |
| Docker/Compose/Website/Database | PASS | docker/deployment/database | 权限/输入/失败分支覆盖；Docker/远端恢复夹具仍需扩展 |
| Application Center | PASS | appcenter/deployment | 模板/权限/回滚状态覆盖 |
| Backup/Restore | PASS | backup/backupcenter/recovery | SQLite/文件夹校验夹具 PASS |
| Tasks/Audit/Notifications | PASS | taskcenter/audit | durable state/ownership/recovery PASS |
| Global AI | PASS（只读） | ai/stream/MCP | 真实 Provider：上下文 529 ms、首个 provider 阶段 905 ms、完成 18.8 s；停止路径 PASS；自动安装闭环未通过 |
| Plugins/MCP | PASS | plugin/mcp/sensitive | 权限/敏感输出 PASS；`MAXWELL_UNAVAILABLE` |
| Users/Settings/Runtime | PASS | auth/web/runtime | V8 runtime 对齐，旧入口 404 PASS |

## 统一问题清单

| 编号 | 严重度 | 状态 | 证据 |
|---|---:|---|---|
| V8-001 | P1 | FIXED | Agent WebSocket 慢消费者断线会话泄漏；真实 TCP 矩阵 PASS |
| V8-002 | P1 | FIXED | software_tasks upgrade CHECK 冲突；迁移和 SQLite fixture PASS |
| V8-003 | P1 | FIXED | Direct SFTP 重启后 host context 竞态；真实 SFTP round-trip PASS |
| V8-004 | P0 | OPEN | AI 自动安装 nginx 1.30.1 尚无可执行的 V8 写工具、兼容性解析和已校验制品；当前 Registry 强制只读，未绕过安全边界 |
| V8-005 | P1 | OPEN | 未在远端 web01 执行不可逆包/应用/数据库破坏性动作；本地可丢弃 filesystem/SQLite/SFTP 夹具已覆盖安全矩阵 |
| V8-006 | P1 | OPEN | 旧静态文件和历史源文件仍保留于仓库；V8-only 生产 mux 已不注册且 `/legacy/*` 已 404，物理删除需逐项依赖证明后执行 |
| V8-007 | P1 | OPEN | Maxwell 接口不可调用，按要求记录 `MAXWELL_UNAVAILABLE`，未伪造结果 |

## V8-only 证据

- 未认证 `GET /api/v8/runtime`：401。
- `/api/v4/*`、`/api/v6/*`、`/api/v7/*`、`/api/transfers`、`/api/runtime`、`/ws/v4`、`/agent/v4`、`/legacy/*`：V8-only 下 404。
- `routes()` 在 V8-only 生产配置下不注册遗留 mux；V8 Agent、V8 WebSocket 和 React 静态入口保留。
- React 生成客户端只访问 `/api/v8/*`；Manifest 与契约 hash 已同步。

### 生成资源与遗留资源核对

- `HashFrontendDirectory` 会对 `web/static` 下除两个 manifest 外的全部文件计算哈希，不能只更新 manifest 而遗漏资源。
- 本轮 `build:panel` 后工作区有 102 个 React asset 文件，其中 `index.html` 实际引用 2 个，另有 100 个历史 hash 文件未被引用。当前提交不携带由临时构建产生的 manifest/asset hash 变更，基线中已提交资源与基线 manifest 保持一致。
- 物理删除历史文件属于不可逆仓库清理。已列出候选并尝试执行有界删除，但 Windows 安全策略拒绝了 `Remove-Item` 命令；没有绕过策略，也没有把逻辑隔离误报为物理删除完成。V8-only 运行时仍通过 mux 隔离并对 `/legacy/*` 返回 404，V8-006 保持 OPEN，待取得可审计的删除审批后再逐项核对引用、删除和重建。

## 门禁

### 已执行并通过

- `go test ./internal/web -run 'TestV8OnlyRedirectsLegacyPagesAndReturnsNotFoundForLegacyTransport|TestIsDeprecatedPanelRoute|TestV8WebSocketGuardRequiresUpgradeAndPublishesContractHeaders' -count=1`
- `go test ./internal/agenttunnel -count=1`
- `go test -tags=integration ./internal/agenttunnel -run TestWebSocketStressMatrix -count=1 -v`
- `go test ./internal/software -tags=integration -run TestSoftwareFixtureLifecycle -count=1 -v`
- `go test ./internal/migration -run TestSoftwareTaskOperationMigration -count=1 -v`
- `go test ./internal/directfile -count=1`
- `go test ./... -count=1`
- `CGO_ENABLED=1 go test -race ./... -count=1`
- `go vet ./...`、`go build ./...`
- `npm run typecheck`、`npm test -- --run`（23 files / 70 tests）、`npm run build`、`npm run build:panel`
- `go run ./cmd/contractgen`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate`（PASS，hash `1bdf8968ad43ece2b8bc3ff0244ffa02884eda9fe4d095ca853f31d7b05bfc6a`）
- Legacy Runtime 定向门禁、MCP 敏感字段门禁、`git diff --check`：PASS。
- 浏览器真实验收：仪表盘、主机列表/工作区、监控、终端连接态、文件 SFTP、系统、软件、Docker、Compose、网站与数据、备份、应用中心、任务、审计、AI、插件、MCP、用户、设置及全局浮窗；控制台日志为空。
- AI 等待与停止证据：发送后下一次界面更新即显示用户消息、`上下文已就绪，正在等待模型`、等待秒数和停止按钮；真实 Provider 首个上下文阶段 529 ms、provider 请求阶段 905 ms、总耗时约 18.8 s，首段完成后页面持续展示结果；点击停止后页面显示“已停止本次生成”，服务端请求以取消错误结束且未继续写入新会话。

### 待最终修复后重跑

- AI nginx 1.30.1 自动安装真实闭环及失败路径。
- 远程 Host/Fixture 全量破坏性操作矩阵的剩余应用、数据库恢复和回滚场景。
- 浏览器全模块失败矩阵、WS 断网重连长时压测（已完成主要页面与停止/失败路径；尚未形成独立网络断开长时报告）。
- 旧静态资源逐项物理删除与删除后的全量构建。

### 当前无法完成的外部条件

- **P0 AI nginx 1.30.1**：现有 V8 AI/MCP 工具服务端强制只读，软件目录没有 1.30.1，DirectExecutor 也拒绝未经校验的安装源；没有安全、可审计的安装制品和写工具时不能伪造成功或绕过只读边界。
- **P1 远端破坏性矩阵**：192.168.64.125 已用于真实只读主机验收；不可逆安装/删除/恢复矩阵尚未在明确可丢弃的远端资源上执行，本地 filesystem/SQLite/SFTP fixture 已真实执行对应生命周期。
- **P1 物理旧资源清理**：候选计数与运行时隔离已完成，物理删除命令被 Windows 安全策略拒绝，保留 OPEN。
- **P1 Maxwell**：当前会话没有可调用接口，记录为 `MAXWELL_UNAVAILABLE`。

## Maxwell

`MAXWELL_UNAVAILABLE`：当前会话没有可调用的 Maxwell 插件接口，未伪造审查结论。

## 结论

本轮已修复两个真实 P1 根因并通过真实 SFTP/TCP/SQLite fixture 回归；AI 自动安装、远程不可逆矩阵和物理旧资源清理仍是 OPEN，因此不输出 `V8 FINAL HARDENING COMPLETE`、`V8 FINAL SYSTEM ACCEPTANCE PASS` 或 `V8 RELEASE READY`。
