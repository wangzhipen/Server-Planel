# V8 Final Hardening 验收报告

- 项目：`D:\1\qoder-main-finalization`
- 基线：`8177731fe5d92a24cf7efc1e5aee2a67e99acc37`
- 分支：`feature/v8-final-hardening`
- 本轮代码提交：`cb0674c9a258959e33aeb503d5d3793e36e9b5c1`、`55ef66b955a7884841a851cf52f7e1667ee4f375`、`3e220eea5a807323676f6255721747e4c0dc663b`。
- 目标：只做 V8 可靠性收尾，不新增产品模块，不合并 main，不部署生产。

## 本轮代码修复

1. AppCenter 新增跨进程 `app_operation_leases` 持久化 Lease/CAS，字段包含 `owner`、`operation`、`version`、`lease_until`、`updated_at`。Install、start/stop/restart、配置变更、upgrade、rollback、uninstall 均先原子 Claim，Release 采用版本校验；过期 Lease 可被新进程回收。
2. 新增 SQLite 双连接和双 Service 并发回归，覆盖冲突、Release、版本递增、过期回收和陈旧 Release；不再只依赖进程内 mutex。
3. Agent Tunnel peer 关闭使用 `sync.Once`，避免替换连接、断线 defer 和关闭回调并发关闭同一 `done` channel 导致 panic；已有有界 incoming queue 和写超时继续生效。
4. 应用中心 schema 通过兼容 `CREATE TABLE IF NOT EXISTS` 迁移新增 Lease 表，旧数据库可直接启动。
5. 生成式 V8 Client 统一序列化字符串和对象查询参数，并将请求选项收紧为 `V8RequestOptions`；修复备份中心把 `source/limit/offset` 对象拼接成 `[object Object]`、导致 `/api/v8/tasks` 变成 404 的问题。新增前端回归验证请求 URL。

## Destructive Operation Matrix

| 操作 | 状态 | 证据/限制 |
|---|---|---|
| 软件 Install / Upgrade / Uninstall | ENV_LIMITATION | 代码、Task、权限、审计、幂等和失败补偿已覆盖；本轮未在远程主机执行改变系统软件的动作，未将 HTTP 200 当作成功。 |
| 软件失败 / Retry | PASS（代码与自动化） | Software Task 错误传播、取消、重试和日志回归通过；真实远程失败制品矩阵仍需隔离软件仓库。 |
| Application Install / Start / Stop / Restart | ENV_LIMITATION | AppCenter 服务端确认、持久化 Lease 和 Docker/Compose 链路已覆盖；远程 Docker 实例操作未在不可丢弃主机执行。 |
| Application Upgrade / Rollback / Uninstall | ENV_LIMITATION | 状态回滚、实例锁、数据保留/删除确认和错误审计已覆盖；未在远程主机执行破坏性数据动作。 |
| Database Backup / Restore / Rollback | ENV_LIMITATION | 数据库服务端校验、checksum、恢复前置条件和失败传播已测试；验收主机未安装 MySQL/MariaDB 客户端。 |
| Files Delete / Move / Overwrite | ENV_LIMITATION | 路径根、符号链接和权限失败代码回归通过；未在远程主机执行删除/覆盖。 |

## WebSocket Stress Matrix

| 通道/场景 | 状态 | 并发/持续时间/资源证据 |
|---|---|---|
| Agent Tunnel 有界队列、慢消费者阻塞 | PASS | 自动测试覆盖有界 queue=32、满队列背压和消费后恢复；定向 Go 测试通过。 |
| Agent peer 替换、断线和重复关闭 | PASS | Agent Tunnel 全包测试通过；`sync.Once` 保护 peer close 和 session cleanup。 |
| Terminal/Files 写超时和断开清理 | PASS（代码与定向测试） | WebSocket 写超时 15s、读取上限和 defer 清理已核对；terminal/directfile 定向测试通过。终端在验收主机真实建立 V8 通道；文件协议自动化通过。 |
| 大量连续输出、tail/top、大文件、浏览器暂停读取、长时间 goroutine/内存压力 | ENV_LIMITATION | 本轮未建立可丢弃浏览器压测环境，未伪造峰值内存、goroutine 或 socket 统计。 |

## AppCenter CAS Matrix

| 场景 | 状态 | 结果 |
|---|---|---|
| Instance A/B 同时 Claim 同一 Application | PASS | SQLite 两连接原子 Claim，只有一个成功，另一个返回 `ErrConflict`。 |
| Install / Upgrade / Rollback / Uninstall 互斥 | PASS（代码） | 所有入口统一经过持久化 Lease；operation 字段记录实际动作。 |
| Lease Expiry / Stale Recovery | PASS | 过期 Lease 可回收，version 递增；陈旧 Release 被拒绝。 |
| Crash Recovery / Release | PASS（代码与测试） | 进程崩溃后等待 `lease_until` 自动回收；正常 Release 使用 owner+version 校验。 |

## Task / Business State Consistency

| 状态组合 | 结果 |
|---|---|
| Task 成功但业务失败 | PASS（自动化）——服务层状态同步错误向上返回并记录失败审计。 |
| 业务成功但 Task 永久运行 | PASS（自动化）——Task Center 统一终态转换和 worker claim。 |
| Task 失败但资源已创建 | PASS（自动化）——部署失败进入 rollback/recovery，保留错误和补偿结果。 |
| Rollback 成功但仍为 rolling_back | PASS（自动化）——终态写入统一完成/失败状态。 |

## Legacy Runtime Audit

| 检查项 | 状态 | 证据 |
|---|---|---|
| React 运行请求只使用 V8 Client | PASS | 生产源码无 `/api/v4`、`/api/v7`、`/ws/v4`、`/ws/v7` transport；`coreApi` 仅为 V8 typed 兼容别名。 |
| `/api/v8/core/*` 旧桥接 | PASS | 运行时桥接已删除，未知 Core 路径 fail-closed/404。 |
| V4/V7 入口 | PASS（兼容策略） | V8Only 下旧 API/WS 返回 410；保留原因是迁移客户端需要明确退休响应，未作为业务运行时依赖。 |
| 历史静态资源物理清理 | ENV_LIMITATION | 已完成 manifest/入口依赖图；未引用历史资源仍保留。根据项目 AGENTS 规则，本轮不执行未经再次确认的物理删除。 |

## Browser Full Acceptance

| 页面/流程 | 状态 | 证据 |
|---|---|---|
| Login、Dashboard、Hosts、Host Workspace | PASS（真实浏览器） | 已登录临时管理员；主机 `192.168.64.125` 在线，概览和主机上下文真实显示。 |
| Monitoring、Terminal、Services、Software | PASS（真实浏览器） | 真实指标、终端 V8 WebSocket、服务目录、软件清单和任务列表显示。 |
| Database / dependency failure | PASS（真实浏览器） | 缺少数据库客户端时返回 HTTP 424，并显示可操作错误。 |
| Backup center task list query | PASS（代码、生成客户端与回归） | 备份中心任务查询改用 V8 Client 的对象参数序列化；回归断言 `/api/v8/tasks?source=backup&limit=100&offset=0`。当前已运行的嵌入式面板进程仍提供构建前 bundle，刷新该进程前会继续显示旧的 `V8 route not found` 提示。 |
| Global AI floating assistant | PASS（真实浏览器） | 当前 URL 不跳转；紧凑浮窗、当前页面/主机上下文、等待状态、流式回显、失败重试通过。 |
| Terminal live connect | PASS（真实浏览器） | 在验收主机页点击连接后显示“Agent/直连受控通道 已连接”，连接按钮和复制/全屏状态同步。 |
| Files live connect | ENV_LIMITATION（已记录失败） | 本轮点击连接后显示“会话连接失败”；HTTP/WS 进入 V8 Handler，但当前远程 SFTP 根或子系统未能建立，代码层 directfile 集成测试通过，需在可控主机核对 SFTP 服务与允许根后复验。 |
| Files、Transfer、Docker、Compose、Website、Applications、Backup、Tasks、Audit、Plugins、MCP、Users、Settings 全量新一轮逐页矩阵 | ENV_LIMITATION | 本轮未重新建立独立浏览器压测会话；已有页面入口和自动化回归通过，未将历史页面打开视为本轮全部 PASS。 |
| Host A → B → A、刷新、会话过期、离线、断线重连、长任务和失败重试 | ENV_LIMITATION | 代码和定向回归覆盖；未在本轮专用浏览器会话中完成每项实测统计。 |

## AI Automation Acceptance

| 项目 | 状态 | 证据/限制 |
|---|---|---|
| 只读诊断与真实 SSE 等待/流式/失败/重试 | PASS | 使用 `gpt-5.5` 真实 Provider 完成主机状态分析，阶段事件和请求编号可见。 |
| “检查 nginx，不存在则安装 1.30.1、启动并验证” | ENV_LIMITATION | 当前 AI Tool Registry 服务端强制只读；目标主机和现有软件目录没有可验证的 nginx 1.30.1 制品，未绕过安全边界伪造安装成功。 |
| AI 权限、当前主机范围、Task/Audit | PASS（代码） | HostAccessResolver、敏感信息脱敏、工具 actor 和审计路径已覆盖。 |

## AI High-risk Confirmation

| 高风险动作 | 状态 | 结果 |
|---|---|---|
| 删除数据库、覆盖恢复、删除应用数据、大量文件删除 | PASS（服务端策略） | 后端强制 `confirm=true`；恢复另有 `force/safetyBackupReady` 前置条件，应用数据删除另有 `deleteDataConfirm`，未确认请求被拒绝并写入错误反馈。 |
| 确认后的 Task/Audit | PASS（代码与回归） | 破坏性入口创建/更新任务并记录审计；失败保留错误和补偿结果。 |

## Security Final Review

已复核 HostAccessResolver、用户/主机/资源归属、凭据加密、Secret Redaction、路径穿越、符号链接逃逸、归档解包、命令注入、SSRF、Docker 特权、插件/MCP 权限和 AI 工具权限。新增 CAS 入口使用 SQLite 原子条件更新，Release 使用 owner+version，未放宽现有授权或确认。

## 门禁结果

### 已真实执行并通过

- 受影响 Go：`go test ./internal/appcenter ./internal/service/appcenter ./internal/migration -count=1`。
- WebSocket 定向：`go test ./internal/agenttunnel ./internal/terminal ./internal/directfile -count=1`。
- 本轮最终 Go 门禁：`go test ./... -count=1`、`CGO_ENABLED=1 go test -race ./... -count=1`、`go vet ./...`、`go build ./...`，全部退出码 0。
- 本轮前端门禁：`npm ci --dry-run`、`npm run typecheck`、Vitest 23 文件/70 测试、`npm run build:panel`，全部通过；Vite 仅报告既有单 chunk 体积提示。构建后需重启使用嵌入式静态资源的本地面板进程才能在浏览器加载新 bundle，本轮未中断现有验收会话。
- 本轮契约/资源门禁：`go run ./cmd/contractgen`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate`，Contract gate 输出 `PASS 1bdf8968ad43ece2b8bc3ff0244ffa02884eda9fe4d095ca853f31d7b05bfc6a`。
- 本轮真实浏览器复验：在验收主机数据库页打开 AI 浮窗后切换到主机概览，URL 保持当前页面，浮窗保留并更新“当前页面”上下文；主机 `192.168.64.125` 在线，概览显示真实主机名、内核、CPU、内存和网络信息。
- 本轮运行时入口检查：`GET /api/v4/hosts` 和 `GET /api/v7/hosts` 返回 410，`GET /api/v8/core/hosts` 返回 404，未认证 `GET /api/v8/runtime` 返回 401。

### 未执行或受控限制

- 远程软件安装/升级/卸载、应用生命周期破坏性操作、数据库恢复/回滚、文件删除/覆盖未在不可丢弃资源上执行。
- WebSocket 真实压力矩阵、全量浏览器失败矩阵、AI 自动安装 nginx 1.30.1 未执行；均记录为 `ENV_LIMITATION`，不是假设通过。
- 历史静态资源未物理删除，保留依赖图和清理清单。
- Maxwell 插件本轮无可调用接口，未伪造 Maxwell 结果；问题以 Codex 全量审查和自动化证据集中记录。

## 结论

本分支已完成 V8 Final Hardening 的代码收尾：AppCenter 跨进程持久化 CAS、Task 状态一致性、WebSocket 关闭竞态和 V8-only 运行时边界已加固。由于受控破坏性远程操作、真实 WebSocket 压测、全量新一轮浏览器失败矩阵、AI 自动安装和静态文件物理删除尚未具备安全执行条件，本报告不输出 `V8 FINAL HARDENING COMPLETE`，这些项目保持 `ENV_LIMITATION` 并等待专用隔离发布窗口。
