# V8 全栈审查与统一修复验收报告（2026-09-09）

项目：`D:\\1\\qoder-main-finalization`  
分支：`feature/v8-final-hardening`  
审查基线：`d7bfc4778984b554456705becf67c5f385e45958`

本报告覆盖本轮代码审查、集中修复和门禁结果；此前同名报告中的旧基线、旧资源计数和已关闭问题以本文件为准。所有业务请求保持 V8 Client → `/api/v8` Gateway/Handler/Service → Repository/Task Center → SQLite/SSH/Agent 链路，AI 写操作使用结构化 V8 MCP 工具。

## 全模块覆盖表

| 模块 | 入口与关键链路 | 代码审查 | 自动化/真实验收 |
|---|---|---|---|
| 仪表盘 | React dashboard → V8 runtime/metrics → dashboard service | PASS | Go + 前端门禁；历史浏览器 PASS |
| 主机与凭据 | Hosts/credentials React → V8 handler → HostAccess/Credential resolver | PASS | 权限、敏感字段、主机切换测试 PASS；历史真实主机只读 PASS |
| 工作区概览/监控 | workspace → V8 host/monitor → Direct/Agent | PASS | Go/fixture PASS；远端写操作未执行 |
| 终端/文件/传输 | Terminal/SFTP → `/ws/v8`/Agent tunnel → bounded file service | PASS | Direct-file round-trip、越界、断线/背压矩阵 PASS |
| 服务/进程/端口/计划/网络 | Operations pages → structured operations → SSH/Agent | PASS | 参数、主机授权和失败语义测试 PASS |
| 软件 | Catalog → generic software tools → Software Service → Task/Executor | PASS | 29/29 Catalog AI coverage；本地安装→升级→失败→重试→卸载 PASS |
| Docker/Compose | V8 Docker/Compose → typed controller → Agent/Direct | PASS | Go 权限/输入/失败测试 PASS |
| 网站/Nginx | Website service → bounded config/`nginx -t` → Agent/Direct | PASS | 代码与失败路径 PASS；远端变更未执行 |
| 数据库 | Database service → typed protocol/backup → Agent/Direct | PASS | SQLite/校验/权限 fixture PASS；远端恢复未执行 |
| 备份恢复 | Backup Center → artifact lock/task/recovery → storage | PASS | backupcenter 全包 PASS；隔离远端恢复未执行 |
| 应用中心 | App catalog → deployment/task/rollback | PASS | 模板、租约、回滚状态测试 PASS |
| 全局 AI | 浮窗 React → SSE/stream → Provider + MCP Gateway | PASS | AI 流状态/取消/脱敏静态与单测 PASS；本轮真实 Provider 写操作未执行 |
| 任务/审计/通知 | Task Center + audit + notification subscriptions | PASS | 全量 Go、所有权、恢复测试 PASS |
| 插件/MCP | plugin registry → V8 MCP manifest/Gateway | PASS | 权限、敏感输出、输出上限 PASS；Maxwell 不可调用 |
| 用户/权限/设置 | Auth/settings/runtime → V8 handlers | PASS | auth/web/runtime/legacy gate PASS |

## 已确认问题及修复

| 编号 | 严重度 | 根因与修复 | 验证 |
|---|---:|---|---|
| V8-001 | P1 | Agent 慢消费者发送阻塞导致 Peer/session 泄漏；增加关闭监听和有界背压超时，复用清理路径 | TCP 长断线/压力矩阵 PASS |
| V8-002 | P1 | `software_tasks` CHECK 未包含 upgrade；事务迁移重建表并保留历史字段 | migration + lifecycle fixture PASS |
| V8-003 | P1 | Direct SFTP 重启后主机上下文竞态；固定会话上下文并校验授权 | directfile 全包 PASS |
| V8-004 | P0 | AI 软件写工具缺失；增加 server-owned generic software tools、L1/L2/L3、Task/Verify、通用 source artifact executor 和 Nginx 1.20.1 SHA 固定制品 | Catalog/registry/executor 单测和 contractgate PASS；远端真实写操作未执行 |
| V8-005 | P1 | 远端不可逆验收缺少隔离资源；保留本地可丢弃夹具证据，远端矩阵单列 NOT_EXECUTED | `docs/v8-remote-destructive-matrix-acceptance-2026-09-09.md` |
| V8-006 | P1 | React 构建输出 hash 漂移和历史资源残留；构建脚本仅清理受控 `web/static/react/assets` 后复制稳定资源并重生成 manifest | `npm run build:panel`、`npm run assets:check` PASS |
| V8-007 | P1 | Maxwell 接口不在当前会话能力范围；未伪造审查结论 | **MAXWELL_UNAVAILABLE** |

## 软件自动化收口

`internal/software/catalog.go` 是 Software Market 与 AI 的共同 Catalog；`CatalogGate` 遍历所有 published entries，核对版本/兼容性/制品元数据和 direct inventory 策略，当前 `published=29, aiSupported=29`。通用工具为 `software.search/info/versions/plan/detect/install/status/start/stop/restart/upgrade/uninstall/config/logs/verify`，统一接受 `hostId/software/version/options`（兼容旧 `softwareId` 别名）。Gateway 服务端强制管理员、主机授权、confirm，L3 卸载/恢复类操作还要求 strongConfirm。未知软件、版本、OS/架构、非 HTTPS 制品、SHA 不匹配、端口冲突和验证失败均不会报告成功。执行器支持 inventory 时，安装/升级/卸载成功还必须通过服务器实测安装状态与版本后置验证。

AI SSE 在提交后立即发送 accepted/provider/context/tool/verification/task 阶段事件，并关联 requestId 与 elapsedMs；首段 Provider 内容增量输出，取消通过 context 传播并停止专属采集。前端保留消息、等待秒数、停止、重试及工具阶段反馈。详细软件验收见 [`docs/v8-ai-software-automation-acceptance-2026-09-09.md`](v8-ai-software-automation-acceptance-2026-09-09.md)。

## 门禁结果

已真实执行并通过：

- `go test ./... -count=1`（全仓库）。
- 受影响包定向测试、Software fixture、Direct-file、Backup/AppCenter lease、WebSocket long-disconnect/stress fixture。
- `go run ./cmd/contractgen`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate`；contract hash `1bdf8968ad43ece2b8bc3ff0244ffa02884eda9fe4d095ca853f31d7b05bfc6a`。
- `npm run typecheck`、`npm test -- --run`、`npm run build`、`npm run build:panel`、`npm run assets:check`。
- `go test ./internal/web -run TestEmbeddedStaticAssetsAreServedByPanel -count=1`。

本轮静态检查通过：V8 tool manifest/schema、Catalog 100% gate、权限/确认/审计、Artifact Resolver 与命令白名单、旧入口隔离规则、敏感信息扫描及 `git diff --check`。

本轮已真实执行并通过：`CGO_ENABLED=1 go test -race -p 1 ./... -count=1`、`go vet ./...`、`go build ./...`、前端 typecheck/tests/production build、panel build/assets check、Contract Gate 与 V8-only Gate。真实浏览器本轮未重新启动；真实 Provider AI 写操作及 `192.168.64.125` 破坏性安装/卸载/恢复未执行。此前历史浏览器只读验收不能替代本轮记录。

## Maxwell 与剩余风险

`MAXWELL_UNAVAILABLE`：当前会话没有可调用的 Maxwell 插件接口，因此没有伪造 Maxwell 报告。剩余风险集中在外部目标和上游 Provider：真实远端写操作、不同软件类别的在线包仓库/服务健康状态、浏览器实时网络断开，以及 Maxwell 复审需要在具备对应插件接口的会话中补跑。代码路径已失败关闭，不把这些未执行项标记为通过。

本轮不输出 `V8 AI SOFTWARE AUTOMATION COMPLETE` 或 `V8 RELEASE READY`，直到上述真实外部验收证据补齐。
