# V8 Final Real Acceptance & Cleanup 报告

- 项目：`D:\\1\\qoder-main-finalization`
- 分支：`feature/v8-final-hardening`
- 基线：`dc23f48`
- 本轮目标：重启新 Bundle、修复 Direct SFTP、完成可安全执行的真实验收并如实收敛剩余外部限制。
- 验收数据库/主机：本地隔离数据库 `data/v8-acceptance.db`；主机 `192.168.64.125:22`，SSH Direct，允许根为 `/tmp`。

## 本轮新增修复

1. **Direct SFTP 主机上下文竞态（P1）**
   `internal/directfile/handler.go` 不再只依赖重启后可能滞后的 `authSession.SelectedHostID`。网关已完成主机授权后，Handler 使用明确的 V8 `hostId` 查询参数；若会话和查询同时存在则必须一致，最终仍经过 `Direct.Resolve` 的服务端授权。缺失、冲突、解析、SSH、SFTP、根目录阶段均返回明确的安全错误并写入低基数审计/日志，日志不包含凭据、远端错误文本或路径。

2. **文件协议动作兼容（P1）**
   Direct SFTP Handler 同时接受 `delete` 与 Agent 文件协议使用的 `rmdir`，目录删除仍要求目标不为受保护根并通过 SFTP 删除。新增真实 SFTP round-trip 覆盖上传、下载、中文重命名、文件删除、空目录 `rmdir` 和路径越界拒绝。

3. **生产资源/契约同步（P1）**
   `npm run build:panel` 后重新执行 `contractgen`、`manifestgen`、`contractgate`，同步 `web/static/react` Bundle 与两个 manifest。重启后浏览器运行时横幅恢复“运行时契约已对齐”，前端 hash 为 `734590c3a95b...`，V8 contract hash 为 `8b96b6355dbe...`。

## 全模块覆盖

| 模块 | 代码链路审查 | 自动化验证 | 真实浏览器/远端状态 |
|---|---|---|---|
| 仪表盘、主机、凭据 | PASS | Go 全量、V8 Handler/权限测试 | Dashboard、Host 列表和主机上下文 PASS |
| 工作区概览/监控 | PASS | monitoring/web 全量 | 主机在线、CPU/内存/网络/内核真实显示；监控 PASS |
| 终端/Agent | PASS | terminal、agenttunnel、agentclient、race | V8 Terminal 已真实连接；未执行长压测 |
| 文件/传输 | PASS | directfile 全量 + SFTP round-trip | Direct SFTP 重启后连接、`/tmp` list、drives、mkdir、read、write、rename、reconnect PASS；删除动作在隔离 SFTP 自动化 PASS |
| 服务/进程/端口/计划任务/网络/网站 | PASS | operations/web 全量 | 服务、软件及部分主机操作页真实通过；全量失败矩阵仍未完成 |
| 软件市场 | PASS | software 全量、失败/重试回归 | 清单和任务页真实显示；远程安装/升级/卸载保留环境限制 |
| Docker/Compose/应用中心 | PASS | docker/appcenter/deployment 全量、CAS Lease | 代码链路及权限通过；远程 Docker 生命周期破坏性矩阵未执行 |
| 数据库/用户 | PASS | database/auth/权限测试 | 缺少客户端时 HTTP 424 错误反馈真实通过；恢复/回滚未执行 |
| 备份恢复 | PASS | backupcenter 全量、契约回归 | 重启新 Bundle 后备份中心、刷新、Task 查询真实通过，无旧路由错误或 `[object Object]` |
| 任务/审计/通知 | PASS | taskcenter/audit/web 全量、race | Task 列表真实显示成功/中断/异常终态；完整失败矩阵未完成 |
| 全局 AI | PASS（只读） | ai/service/stream/MCP 安全测试 | 浮窗保持当前页面、主机切换更新上下文、等待/流式/失败提示通过；自动安装 nginx 仍受只读 Registry 限制 |
| 插件/MCP | PASS | plugin/mcp 全量、敏感输出回归 | 页面入口和服务端权限链路通过；Maxwell 本轮不可调用 |
| 设置/权限/运行时 | PASS | web/runtime/auth 全量 | 运行时状态真实显示“已对齐”；V8-only 旧入口检查通过 |

## Direct SFTP 真实证据

- 浏览器重启后连接 `192.168.64.125:22` 成功，显示 `/tmp 已连接` 并列出真实远端条目。
- 隔离夹具真实执行并核对最终文件系统：`upload.begin/chunk/finalize`、下载分片序号/长度、中文文件名 rename、delete、rmdir、越界拒绝。
- `audit_events` 记录了重启后的 `file.direct.session.open`、`drives`、`list` 及此前 `mkdir/read/write/rename/close` 成功事件。
- 根因是浏览器主机上下文与服务端持久 Session 在重启后短暂不同步，修复后仍保留网关主机授权和 Direct Resolver 二次授权。

## 备份/Task 浏览器验收

- 面板已重启并加载当前生产资源。
- 备份页刷新后进入 Task 中心，真实页面显示运行时契约已对齐、任务列表可读。
- 生成客户端回归断言请求为：`/api/v8/tasks?source=backup&limit=100&offset=0`。
- 页面未出现 `[object Object]`、旧 `V8 route not found` 或契约不一致提示。

## 仍未闭环的真实项目

以下项目没有安全的可丢弃外部环境，保持 `ENV_LIMITATION`，不改写为 PASS：

| 项目 | 状态 | 具体原因 |
|---|---|---|
| AI 自动安装 nginx 1.30.1 | ENV_LIMITATION | 当前服务端 Tool Registry 强制只读；没有可验证的 nginx 1.30.1 测试制品，未绕过 V8 工具边界 |
| 远程破坏性矩阵 | ENV_LIMITATION | 未在 `192.168.64.125` 执行软件/应用/数据库恢复、文件删除覆盖等不可逆动作 |
| WebSocket 压力矩阵 | ENV_LIMITATION | 未建立专用可丢弃浏览器压测环境，未伪造并发、内存、goroutine 或慢消费者统计 |
| 全量浏览器失败矩阵 | ENV_LIMITATION | 未在专用会话逐项制造会话过期、离线、断线、权限失败和重试场景 |
| 历史静态资源物理删除 | ENV_LIMITATION | 依赖图已核对；项目规则要求物理删除前暂停确认，本轮未执行删除 |
| Maxwell | MAXWELL_UNAVAILABLE | 本轮没有可调用的 Maxwell 接口，未伪造插件审查结果 |

## V8-only 运行时审计

- 未认证 `GET /api/v8/runtime` 返回 401。
- V8-only 运行时中 `GET /api/v4/hosts`、`GET /api/v7/hosts` 返回 410；`GET /api/v8/core/hosts` fail-closed 返回 404。
- React 生产源码和生成客户端请求使用 V8 通道；遗留注册仍作为退休兼容入口保留，不作为当前业务依赖。静态旧资源清理列为上述环境限制。

## 最终门禁

### 已真实执行并通过

- `go test ./... -count=1`
- `CGO_ENABLED=1 go test -race ./... -count=1`
- `go vet ./...`
- `go build ./...`
- `frontend/npm ci`
- `npm run typecheck`
- `npm test -- --run`：23 个文件、70 个测试
- `npm run build`、`npm run build:panel`
- `go run ./cmd/contractgen`
- `go run ./cmd/manifestgen`
- `go run ./cmd/contractgate`：PASS，hash `1bdf8968ad43ece2b8bc3ff0244ffa02884eda9fe4d095ca853f31d7b05bfc6a`
- 生产依赖 `npm audit --omit=dev`：0 个漏洞
- 敏感信息扫描：未发现真实 Provider key 或私钥；命中项仅为 UI placeholder 和安全回归测试夹具
- `git diff --check`
- 真实浏览器：重启、备份刷新/Task 查询、契约对齐、主机在线、Direct SFTP 连接/重连和文件列表

### 未执行/受控限制

AI 自动安装、远程破坏性操作、WebSocket 压测、全量浏览器失败矩阵、旧静态资源物理删除和 Maxwell 接口审查，均按上表记录，不能替代为历史验收或单元测试 PASS。

## 结论

本轮已完成可在隔离环境安全执行的代码修复、生产资源同步、Direct SFTP 真实验收和备份/Task 浏览器复验。由于 AI 自动安装、远程破坏性矩阵、WebSocket 真实压力、全量失败路径、静态文件物理删除和 Maxwell 均存在明确未执行条件，**本报告不输出 `V8 FINAL HARDENING COMPLETE` 或 `V8 FINAL SYSTEM ACCEPTANCE PASS`**。
