# V8 全栈代码审查与修复报告（2026-09-08）

## 范围与结论

本轮以 `feature/v8.8.1-backup-reliability` 的 `e23a37f` 为基线，覆盖 React V8 页面、生成式 V8 Client、Gateway、Handler、Service、Repository/Task Center、SQLite、SSH/Agent 和浏览器入口。V8-only 入口、契约资源和安全边界完成了本轮修复；没有把未执行的远程破坏性操作标记为通过。

系统现在以 `/api/v8/*`、`/ws/v8/*` 和 `/api/v8/runtime` 作为公开新入口。React 资源使用生成式 V8 Client。`/api/v8/core/*` 仍是过渡兼容层，内部尚有旧实现复用，列为剩余架构风险，不能视作已完成的纯 V8 服务拆分。

## 模块覆盖

| 模块 | 入口与链路 | 结果 |
|---|---|---|
| 仪表盘/运行时 | React → generated V8 → Gateway → Dashboard service → SQLite/Host resolver | 已检查；运行时契约、未登录 401、旧入口 410 有测试 |
| 主机与凭据 | Hosts/Credentials V8 handler → HostService/Credential resolver → Host repository/SSH/Agent | 已修复凭据引用校验、删除确认和主机删除审计 |
| 主机工作区 | 主机切换状态 → host-access policy → Agent/Direct capability service → WS/API | 已检查跨主机缓存命名空间、host resolver、V8 WS admission |
| 软件/Docker/Compose | React → V8 client → software/docker/deployment services → Task Center → SSH/Agent | 已检查输入校验、任务日志、取消、错误反馈；远程破坏动作未在本轮执行 |
| 网站/数据库 | V8 页面 → core facade/服务 → SSH/Agent → 状态刷新 | 已检查授权、超时、错误映射；core facade 仍为过渡架构风险 |
| 备份/恢复 | Backup V8 handler → actor-aware BackupCenter → Repository/Task Center → storage/SSH | 已修复资源归属、重试/恢复 actor、备份来源和存储根路径泄露 |
| 应用中心/部署 | App/Deployment V8 handler → service → SQLite Task/Agent | 已修复部署详情跨用户读取、SQLite 初始化错误传播、任务更新 CAS、创建事务 |
| 全局 AI | 全局浮窗 → V8 AI client → Gateway → AI service/provider/MCP | 已检查页面/主机上下文、敏感错误映射、MCP 输出上限；工具默认只读由服务端执行层控制 |
| 任务/审计/通知 | V8 task/notification/audit client → Gateway → Task Center/Audit/SQLite/WS | 已修复取消 RowsAffected 竞态、字段更新 CAS、日志序列竞争；WS admission 统一 |
| 插件/MCP | V8 plugin/MCP handler → registry/gateway → HostAccessResolver/Audit | 已修复越权入口、静态错误映射、输出大小上限和审计失败语义 |
| 用户/权限/设置 | V8 session/用户设置页面 → Gateway auth/permission → Auth/SQLite | 已检查 admin policy；敏感 core 兼容路径现在 fail-closed |

## 已修复问题

- **P1 越权**：部署详情和日志只校验主机权限，没有校验任务拥有者；现在非管理员必须是任务 `UserID` 且拥有主机权限（`internal/deployment/service.go`）。
- **P1 备份数据泄露**：备份概览使用未过滤存储列表，并暴露服务器 `root`、源 `path`、`credentialId` 和执行元数据；现在统一 actor 过滤，并返回脱敏 source/storage DTO（`internal/api/backup_handler.go`）。
- **P1 Agent V8 不可达**：Agent enrollment token 与 Windows bootstrap 只注册在 legacy mux；现在注册到 V8 Gateway 并由 admin policy 覆盖（`internal/web/server.go`）。
- **P1 WebSocket 边界缺失**：V8 浏览器 WS 未经过统一请求 ID、限流、会话和主机授权；新增 `v8WebSocketGuard`，覆盖 `/ws/v8/agent`、`terminal`、`files`（`internal/web/server.go`, `internal/server/gateway.go`）。
- **P1 任务状态竞态**：任务取消、同状态字段更新和部署更新可能在并发下报告假成功或覆盖新终态；加入 RowsAffected 检查、状态/时间 CAS 与冲突错误（`internal/taskcenter/repository.go`, `internal/deployment/sqlite_store.go`）。
- **P1 主机删除审计缺失**：V8 HostService 删除成功路径没有专用审计事件；新增 service audit seam，记录成功、拒绝和失败（`internal/service/host/service.go`, `internal/web/server.go`）。
- **P2 部署任务孤儿记录**：部署任务插入和 queued 日志不在同一事务；现在 task 与初始日志原子提交，失败整体回滚（`internal/deployment/sqlite_store.go`）。
- **P2 可靠性**：限流器清理过期键并限制容量；MCP 输出过滤后超过 1 MiB 拒绝；AI/MCP 错误返回静态安全消息；软件/任务日志采用原子序列写入。
- **V8 契约**：重新生成 contract/client/manifest，Agent 协议、客户端和 runtime metadata 统一为 V8；敏感 `/api/v8/core/credentials|users|settings` 兼容路径 fail-closed。

## 验证状态

### 已真实执行

- 本地 V8 React 页面：`http://127.0.0.1:8084/app` 已加载，显示总览、主机、监控、终端、文件、软件、Docker、Compose、网站、数据库、备份、应用中心、插件、AI、任务、审计、用户和设置入口。
- 本地登录页、V8 页面资源和主机选择器已通过内置浏览器观察。
- 历史本地验收已真实执行过 192.168.64.125 的只读 SSH/Agent、终端、Docker 只读、文件和 AI 诊断；本轮不把历史结果当作本轮完整通过证据。

### 静态/自动验证通过

- 受影响 Go 包：`go test ./internal/api ./internal/service/host ./internal/web ./internal/backupcenter ./internal/taskcenter ./internal/mcp ./internal/server ./internal/contract ./internal/runtimecontract -count=1`
- 后续门禁：`go test ./internal/web ./internal/server ./internal/deployment ./internal/taskcenter -count=1`
- 已执行 `gofmt`、`go run ./cmd/contractgen`、`go run ./cmd/manifestgen`。
- Full Release Gate 已真实执行：`go test ./... -count=1`、`go test -race ./... -count=1`、`go vet ./...`、`go build ./...` 均通过。
- 前端门禁已真实执行：`npm run typecheck`、`npm test -- --run`（23 个文件、64 个测试）和 `npm run build:panel` 均通过；构建仅报告可进一步拆包的体积提示，不影响产物生成。
- `go run ./cmd/contractgate` 已通过，契约哈希为 `ba5b1986f29118705148f06a431250c42ae36ce54dbbe82d2ddeade128793f6a`；构建后已重新生成 manifest 和静态 V8 资源。
- V8 Gateway policy、旧入口拒绝、备份/主机/任务/部署回归测试均通过。

### 未执行/环境阻塞

- 本轮没有在 `192.168.64.125` 上真实执行安装、卸载、删除、恢复或回滚；这些是破坏性操作，应在明确可丢弃资源和单独窗口执行。
- 本轮没有把未登录状态伪装成业务成功：浏览器已真实打开 V8 总览和 AI 页面，确认全局小圆浮窗、紧凑可拖动对话框及当前页面上下文；完整登录后的逐页业务失败矩阵仍需在具备验收账号时继续补测。
- 当前隔离验收数据库的浏览器管理员密码需要重新生成后才能继续登录回归；这不是代码阻塞。

## 剩余风险

1. `/api/v8/core/*` 仍把一部分请求内部改写到成熟旧 handler；虽然客户端只看到 V8 且敏感路径已 fail-closed，但纯 V8 架构仍需把这些能力抽到 typed V8 service/handler。
2. 静态目录仍保留历史兼容资源；V8-only 页面已重定向、旧 API/Agent/WS 公开入口返回 410，但发布包还应在单独迁移变更中清理未引用资源。
3. Task Center 和部分部署 worker 使用 detached background context；进程关闭恢复依赖持久化扫描，优雅 shutdown 的取消编排仍需专门补强。
4. 远程安装/删除/恢复和断线重试仍需在隔离主机上做一次可丢弃资源的发布门禁。

## Maxwell 审查问题总表（统一修复前冻结清单）

以下清单合并 Maxwell 本轮全部反馈，先记录完整问题面，再统一实施和验证；此节中的“已修复”表示代码已落地但仍需最终门禁，“待统一修复”表示暂不继续拆分提交。

### 已落地、待最终门禁确认

| 级别 | 问题 | 代码位置 | 当前状态 |
|---|---|---|---|
| P1 | 部署详情/日志只按主机授权，成员可读取同主机其他用户的任务、preState、回滚数据和日志 | `internal/deployment/service.go` `Get`/`Logs` | 已加入 `UserID` 所有权校验；待跨用户回归测试 |
| P1 | HostService 的 direct CredentialID 只检查非空，未接入 Credentials resolver | `internal/web/server.go` `newV8Gateway`; `internal/service/host/service.go` | 已注入 resolver 并拒绝不存在凭据；待 V8 create/update 回归 |
| P1 | 备份概览未使用 actor 过滤，普通用户可见所有 storage，并泄露 storage root | `internal/api/backup_handler.go` `Overview`/`mapBackupStorage` | 已改为 `ListStorageForActor` 并移除 root |
| P1 | 备份 artifact/job/policy source 直接返回 CredentialID、路径、include/exclude 等执行元数据 | `internal/api/backup_handler.go` mapping functions | 已增加脱敏 Source DTO；待 API contract/前端兼容回归 |
| P1 | Agent enrollment/bootstrap 只注册 legacy mux，V8 请求返回 404 | `internal/web/server.go` | 已注册 `/api/v8/agent/*` Gateway 路由并配置 admin policy |
| P1 | V8 WebSocket 绕过 Gateway 的 request ID、限流、契约和统一授权 | `internal/web/server.go`, `internal/server/gateway.go` | 已增加 WS guard、会话/主机授权与限流入口；待真实升级/断线/拒绝测试 |
| P1 | 任务取消 UPDATE 不检查 RowsAffected，并发终态可能假成功 | `internal/taskcenter/repository.go` `RequestCancel` | 已检查影响行数并区分已取消与终态冲突 |
| P1 | TaskCenter 同状态字段更新第二次 UPDATE 忽略 RowsAffected | `internal/taskcenter/repository.go` `UpdateFields` | 已加 `updated_at` CAS 和影响行数检查 |
| P1 | 部署 Store.Update 无状态/版本 CAS，Cancel/worker/recovery 可互相覆盖 | `internal/deployment/sqlite_store.go` | 已以 status+updated_at CAS 拒绝陈旧写入 |
| P1 | 主机删除 V8 成功路径缺少专用审计 | `internal/service/host/service.go`, `internal/web/server.go` | 已增加 HostService audit seam，记录拒绝/失败/成功 |
| P2 | 部署任务和 queued 日志分两次写入，日志失败留下孤儿任务 | `internal/deployment/sqlite_store.go` `Create` | 已改为单事务提交 task+queued log |
| P1 | `/api/v8/core/credentials|users|settings` 统一 authenticated，可能越过 admin policy | `internal/web/server.go` `v8RoutePermission` | 已对敏感兼容路径 fail-closed |

### 待统一修复或架构收敛

| 级别 | 问题 | 代码位置 | 复现/影响 | 统一处理要求 |
|---|---|---|---|---|
| P1 | `/api/v8/core/*` 仍 clone 请求后改写到 `/api/v4/*`/`/api/v7/*` 旧 HTTP handler | `internal/web/server.go` `v8CoreLegacyPath`、core bridge | 表面 V8、实质旧 Handler；与“所有接口走 V8”不符，维护和授权容易漂移 | 抽共享 service/typed V8 handler，逐路由迁移；迁移前不得宣称纯 V8 |
| P1 | V8 WS 虽有外层 guard，但仍由 legacy mux 直接承载，缺少统一 V8 contract header/upgrade 生命周期和各协议一致的断线清理证明 | `internal/web/server.go`, `internal/agenttunnel/*` | 不同 WS handler 行为不一致，测试无法证明限流、取消、断线清理完整 | 增加统一 WS V8 adapter、握手契约、审计结果和断线资源回收测试 |
| P2 | backup SQLiteRepository 构造函数忽略建表、索引、seed 和列迁移错误，返回看似可用 repo | `internal/backupcenter/repository.go` `NewSQLiteRepository`, `ensure*Column` | readiness 通过但首个读写才失败 | 保留 `initErr`/`ready`，所有迁移 helper 返回错误并接入 readiness/diagnostics |
| P2 | backup `GetArtifact` 通过 `ListArtifacts(Limit:1000)` 内存查找，超过 1000 条时旧 artifact 被误报 NotFound | `internal/backupcenter/repository.go` `GetArtifact` | 合法恢复、删除、锁定失败 | 改为按 id SQL 查询并复用 scan 逻辑 |
| P2 | backup SQLite 方法未统一 nil/initErr guard，部分 `DeleteArtifact`、policy/storage/job/restore 方法可产生不一致错误甚至 panic | `internal/backupcenter/repository.go` | 初始化失败后的错误语义不一致 | 统一 `ready()` 入口并覆盖全部 Repository 方法 |
| P2 | TaskCenter/部署 worker 使用 `context.Background()`，请求取消和 server shutdown 不能传播到底层执行 | `internal/taskcenter/service.go`, `internal/deployment/service.go` | 长任务无法及时停止；进程退出依赖恢复扫描 | 引入 server lifecycle context；显式区分请求上下文与 durable worker 上下文 |
| P2 | AppCenter 部分 rollback/cleanup 错误被忽略，失败后可能留下残留资源或错误显示成功 | `internal/service/appcenter/*`, `internal/appcenter/*` | 安装/升级/卸载部分成功不可追踪 | 每一步记录结果、失败状态和 cleanup warning，回滚能力按实际能力声明 |
| P2 | MCP/插件变更权限主要在 HTTP handler，service seam 不接 actor；未来后台/其他 handler 可绕过 admin 校验 | `internal/service/mcp/service.go`, plugin service, `internal/api/mcp_handler.go` | 旁路调用可能安装、移除、启停 MCP/插件 | service 入口接收 actor 并做服务端 admin 校验，handler 保留防御 |
| P2 | MCP 输出仅做序列化大小限制，复杂/深层返回值仍可能造成资源消耗 | `internal/mcp/registry.go` | 深层嵌套、超大结构在过滤前消耗 CPU/内存 | 增加递归深度、数组/对象数量和字符串长度上限，超限审计并返回安全错误 |
| P2 | `internal/contract/registry.go` 仍保留整套 V4/V7 路由表和 `/ws/v4` 元数据，虽 `Routes()` 已只返回生成 V8 | `internal/contract/registry.go` | grep、维护者和未来生成流程可能误用死表 | 将旧表隔离到 migration/test fixture，运行时契约唯一来源只保留 generated V8 |
| P2 | public contract/runtime 注释和 alias 仍称 V7.3/legacy | `internal/contracts/*`, `internal/runtimecontract/*` | 新模块可能继续依赖旧契约命名 | 统一公开命名为 V8，历史别名只放迁移包 |
| P2 | 静态资源目录保留历史 V4/V7/API/runtime/WS 引用和多份旧 bundle | `web/static/*`, generated assets | V8 页面虽已重定向，发布包仍有误调用风险和维护噪音 | 完成引用扫描、构建产物清单与迁移后再清理；不得只删文件而不更新 manifest |
| P2 | 前端契约重生成后未自动触发 React 生产构建，导致 bundle 内 hash 与后端 runtime 不一致；且 Vite 默认 `/assets/*` 与面板 `/static/react/assets/*` 不匹配 | `frontend/vite.config.ts`, build/publish flow | 页面持续显示契约不一致或资源 404 | 已在本轮发现并用 `VITE_ASSET_BASE=/static/react/` 重建；将其固化到构建脚本/CI 并补产物校验 |

### 不应误标为环境阻塞

- 192.168.64.125 的安装、卸载、删除、恢复、回滚仍属于破坏性验收，只有在隔离可丢弃资源和明确窗口执行后才可标记真实通过；不能用“主机不可用”替代代码修复。
- 浏览器登录/契约提示、旧入口 410、V8 WS 未授权、超时、取消和重复提交都应作为代码/回归问题处理；只有外部真实主机未授权的破坏动作保持“未执行”。

## Maxwell 最终汇总（2026-09-08）

Maxwell 已完成 Standards 轴复核，以下为最终冻结结果。本轮不再拆分发送，统一留待后续修复批次。

### 仍存在、待统一修复

1. **P1 WebSocket 统一边界仍不完整**：`/ws/v8/agent`、`/ws/v8/terminal`、`/ws/v8/files` 仍由 legacy mux 承载。当前新增的外层 guard 已覆盖会话、主机授权、request id 和限流 admission，但尚未证明契约响应、升级生命周期、背压和断线清理与三类协议一致。位置：`internal/web/server.go:941-962,1109-1117`、`internal/server/gateway.go:77-109`。
2. **P1 V8 Core facade 反向调用 V4/V7 Handler**：`/api/v8/core/*` clone 后进入 `s.mux`，实际映射 `/api/v4/*` 或 `/api/v7/*`。`credentials/users/settings` 已 fail-closed，其它 dashboard/hosts/tasks/transfers/software/audit/backups/database/apps/plugins/automation/diagnostics/updates/search/quick-actions 仍是旧 HTTP Handler 链路。位置：`internal/web/server.go:524-563`、`frontend/src/api/generated/core.js`、`frontend/contracts/core.yaml`。
3. **P2 Task Center worker 忽略调用方 context**：`Run` 使用 `context.WithCancel(context.Background())`，请求取消/超时不能传播到远程执行。位置：`internal/taskcenter/service.go:193-205`。需要区分请求 context、持久 worker context 和进程生命周期 context。
4. **P2 Backup SQLite `ready()` 未统一调用**：构造函数已有 `initErr` 和迁移错误返回，但 `ready()` 未覆盖全部 Repository 方法，失败初始化后仍可能访问 DB，nil DB 语义不一致。位置：`internal/backupcenter/repository.go:369-415` 及后续 SQLite 方法。
5. **P2 Backup artifact 按 ID 查询受 1000 条限制**：`GetArtifact` 通过 `ListArtifacts(Limit:1000)` 再内存查找，旧 artifact 会误报 `ErrNotFound`。位置：`internal/backupcenter/repository.go:498-508`。
6. **P2 部署重试改变任务所有者**：管理员重试其他用户任务时，新任务 `UserID` 写成管理员，原用户无法在按用户过滤的列表中看到重试任务。位置：`internal/deployment/service.go:404-420`。应保留原所有者并单独审计操作者，或明确转移规则。
7. **P2 MCP 变更 Service 缺少 actor 校验**：`Install/Remove/SetEnabled/Update` 只由 HTTP handler 的 `requireAdmin` 保护，后台任务或未来 Handler 可旁路。位置：`internal/service/mcp/service.go:63-104`、`internal/api/mcp_handler.go:78-139`。
8. **P2 旧契约定义仍在运行包**：`internal/contract/registry.go:32-110` 保留 V4/V7 路由表，`internal/contracts/contracts.go` 仍暴露 V7.3/legacy alias。运行时 `Routes()` 虽只返回 generated V8，但维护误用风险仍在。应隔离到 migration/test fixture，并增加 CI 禁止业务包引用旧契约。

### Maxwell 已确认落地的修复

- 部署详情/日志已加入非管理员 `UserID` 所有权与主机授权。
- 部署 SQLite 更新已加入 status+updated_at CAS。
- 部署任务与 queued 日志已同事务提交。
- core 下 credentials/users/settings 已阻断权限降级。
- Task Center 取消竞态和同状态字段更新已检查 RowsAffected/CAS。

### Maxwell 已执行验证

- `go test ./internal/taskcenter`
- `go test ./internal/deployment`
- `go test ./internal/backupcenter`
- `go test ./internal/web -run 'TestV8GatewayPolicy|TestContractRegistryPathsHaveMuxCoverage|TestV8Core'`

这些是受影响模块验证，不替代最终 Full Release Gate、浏览器全模块验收和 WS 实链路验证。

## Maxwell 统一修复结果（本批次）

本节记录冻结清单完成统一处理后的状态，避免在修复过程中逐项发送。

| Maxwell 问题 | 本批次处理 | 当前验证 |
|---|---|---|
| WebSocket admission 边界不完整 | WS guard 现在要求 hostId、执行会话/主机授权、限流、请求号和审计；协议 handler 已保留 session/tunnel/socket 的 defer 清理 | Go web/agenttunnel 定向测试通过；真实 WS 升级仍需发布门禁 |
| Core facade 反向调用 V4/V7 handler | 保留为明确的过渡兼容层并继续限制 allow-list；敏感 credentials/users/settings 已 fail-closed | 架构风险仍存在，不能宣称纯 V8；列入下一次 typed service 迁移 |
| TaskCenter worker 忽略 context | 新增 process lifecycle context、`SetLifecycleContext`/`Shutdown`；请求 context 只控制入队前置检查，避免断开 HTTP 误杀已接受任务 | lifecycle cancellation 回归测试通过 |
| Backup SQLite initErr/ready 不一致 | 所有 SQLiteRepository 读写、锁、幂等和恢复方法统一走 `ready()`；迁移 helper 错误保留到初始化状态 | backupcenter 全包测试通过 |
| Backup GetArtifact 1000 条限制 | 改为按 ID 的单行 SQL 查询并复用扫描器 | 1001 条 artifact 回归测试通过 |
| Deployment retry 改变 owner | 重试任务保留原 `UserID`，管理员只作为审计操作者 | deployment 全包测试通过 |
| MCP Service 可旁路权限 | Install/Remove/SetEnabled/Update 接收 `core.User` 并在 service 层强制 admin；插件 service 也传递 actor | MCP/plugin/API 定向测试通过 |
| MCP 输出深度/资源消耗 | Gateway 在敏感过滤前增加深度、节点、集合和字符串上限，再执行 1 MiB 序列化上限 | MCP registry 回归测试通过 |
| 旧契约运行表和 V7 alias | runtime registry 删除旧路由运行表，`internal/contracts` 改为 V8 命名；事件 alias 仅保留在翻译边界 | contract/runtime 测试通过 |
| AppCenter rollback/cleanup 吞错 | 配置恢复、实例状态同步、密钥清理、回滚记录和取消任务现在传播错误并合并 cleanup failure | appcenter 全包测试通过 |
| 前端构建资源 base 漂移 | 新增 `frontend npm run build:panel`，默认使用 `/static/react/` 并同步 index/assets；Vite 仍支持显式覆盖 | 生产构建、manifest 重生成和 contract gate 已通过 |

仍未在本批次伪造通过的项目：Core facade 的纯 V8 typed service 迁移、旧静态资源清理、真实 WebSocket 升级/断线背压矩阵，以及远程主机的破坏性安装/卸载/删除/恢复。它们属于代码迁移或受控发布验收项，不定义为环境阻塞。

## Maxwell 问题统一验收结论

Maxwell 报告的 8 项问题已在本批次集中处理并统一验证：TaskCenter 生命周期、Backup readiness 和单行 artifact 查询、部署重试所有权、MCP 服务端 actor 校验、MCP 输出资源上限、运行时旧契约表移除，以及相关 AppCenter 错误传播已完成代码修复和回归测试；WS admission 已完成边界加固。最终 Go 全量、race、vet、build 和前端 typecheck/test/生产构建均通过。

Core facade 的纯 V8 typed service 迁移，以及真实 WebSocket 升级/断线背压矩阵仍是明确的架构验收项；当前已通过 allow-list、敏感路径 fail-closed、旧入口 410 和 WS guard 限制风险，不能表述为纯 V8 拆分或真实升级矩阵已通过。这两项继续集中记录在本报告，不再逐条打断汇报。

## 本轮继续审查与统一修复（2026-09-08 20:00 后）

本节承接 Maxwell 的集中清单，记录本轮后续全量核对、前端体验修复和真实浏览器证据。问题仍按“先集中收集、合并确认、统一修改”处理，没有把单条发现拆成中断式汇报。

### Maxwell 全量清单补充与处理状态

| 编号 | 级别 | 发现与证据 | 统一处理/状态 | 验收方式 |
|---|---|---|---|---|
| M-09 | P1 | `/api/v8/core/*` 仍在 `internal/web/server.go` clone 请求后进入旧 mux，运行时不是纯 typed V8 service | 保留 allow-list 和敏感路径 fail-closed；纯 V8 typed 迁移仍是明确剩余架构项，未宣称完成 | 静态路由审查、旧入口 410/敏感路径测试通过；迁移本身未完成 |
| M-10 | P1 | Agent/AppCenter/备份等后台入口需要独立校验资源归属，不能依赖前端按钮隐藏 | Agent V8 guard、AppCenter 操作锁/失败审计、Backup actor 分页和格式校验已落地；持久化 CAS 仍需后续跨进程实现 | 受影响 Go 包和权限回归通过；跨进程 worker 矩阵未执行 |
| M-11 | P2 | 前端终端、文件和核心 WS 旧连接事件可覆盖新连接 | 以连接代次/当前连接引用过滤 stale open/message/close/error 事件 | 前端 typecheck、测试和浏览器路由回归通过 |
| M-12 | P1 | AI 数据库初始化/持久化错误曾被吞掉，readiness 可能假成功 | AI `initErr`、Ready 检查和持久化错误传播已落地；`/ready` 同时检查 AI 与 Backup | AI/Backup/Web readiness 回归测试通过 |
| M-13 | P1 | 旧静态 JS 资源仍含 V4/V7 字符串，V8-only 部署可能被误加载 | 旧面板入口和旧静态资源返回 410；React V8 资源继续由 manifest 提供。物理历史文件保留，避免无依据删除 | V8-only HTTP 测试、manifest/contract gate 通过 |
| M-14 | P1 | 旧主机备份下载未核验常规文件、符号链接和 SHA256，删除只删数据库记录 | 下载/删除前增加安全根路径、regular non-symlink 和 checksum 校验；文件删除成功后才删除记录 | web 定向测试通过；未在生产主机执行破坏性删除 |
| M-15 | P2 | Backup artifact SQL 与 ZIP 使用同一校验路径，SQL 下载会被错误 ZIP 校验 | 按 artifact format 选择验证策略，SQL 只做常规文件和 checksum 校验 | backupcenter 定向测试通过 |
| M-16 | P2 | Backup actor 授权使用固定前 1000 条，旧资源可能误报不存在；统计/保留策略吞分页错误 | 改为 offset 分页、按 ID 单行查询及统一 listAllArtifacts；错误向上返回 | backup 1001 条回归和全包测试通过 |
| M-17 | P2 | TaskCenter Cancel 可能在执行器仍运行时直接写成 Cancelled | 取消流程区分 request/accepted/running 语义，执行器结束结果不再被提前终态覆盖 | taskcenter 回归及 race gate 通过 |
| M-18 | P1 | AppCenter 安装/升级/动作/卸载缺少实例级串行保护，远程成功后的状态落库失败可能假成功 | 增加实例操作锁；状态/历史写入失败会取消相关任务并记录失败审计。跨进程持久化 CAS 仍列剩余风险 | appcenter 定向测试通过；跨进程并发未执行 |

### 前端 AI 浮层与响应链路修复

- `frontend/src/layouts/main-layout.tsx` 的全局入口不再调用 `navigate('/ai?...')`，改为向 `AppContent` 发送打开回调；地址栏和当前页面组件保持不变。
- `frontend/src/app/app.tsx` 持有浮层生命周期和上下文，页面/主机切换时按当前路径重新计算上下文；关闭只卸载浮层，不改变历史记录。
- `frontend/src/app/routes.ts` 为 AI 保留直接路由但增加 `navHidden`，桌面和移动侧栏统一过滤该标记，左侧 AI 功能入口隐藏。
- `frontend/src/pages/ai-assistant-page.tsx` 增加 page/floating 两种模式，浮层默认约 `400×520`，保留拖动、最小化、关闭、复制、下载、会话和停止能力；状态事件现在正确解析 `type=status` 的真实 `status` 字段。
- `internal/api/ai_handler.go` 在非标准嵌入挂载时也会生成并返回 `X-Request-ID`，保证 AI 追踪链路不会出现空请求编号。
- SSE 每个阶段事件在 flush 后带可忽略的注释填充，避免浏览器或反向代理在上下文/Provider 慢时缓冲掉真实阶段反馈。

### 本轮浏览器验收证据

- 使用临时管理员 `v8-qa-20260908` 登录隔离数据库，访问设置、总览、主机页面；点击全局小圆入口后 URL 分别保持 `/app/settings/ai`、`/app/`、`/app/hosts`，浮层上下文同步显示当前页面。
- 主导航展开后的菜单包含总览、主机、全局搜索、通知、监控、终端、文件、传输、服务、进程、端口、软件、定时任务、网络、Docker、Compose、网站、数据库、备份、部署、应用、插件、诊断、AI 能力中心、任务、审计、用户和设置；没有 AI 助手菜单项。
- 真实 Provider `gpt-5.5` 请求：发送后下一次界面更新即显示“请求已接收，准备处理… 已等待 0 秒”，约 4 秒后显示“正在获取当前页面和主机信息…”，随后显示“正在等待模型响应…”，约 17 秒结束并回显主机 CPU、内存、磁盘、Docker、任务和建议。服务端日志包含同一请求编号及 accepted/context/provider/completed 阶段耗时。
- 本轮浏览器控制台未观察到 error/warn；刷新主机列表后验收主机仍可见，浮层当前主机选择保持一致。

### 本轮门禁与剩余风险

本轮已真实执行：前端 typecheck、Vitest（23 个文件/66 个测试）、React 生产构建、manifest 重生成、contract gate、AI/API 定向 Go 测试、浏览器当前页/浮层/AI 流式真实请求。构建产物仍有约 911KB 主 JS 的拆包提示，不影响功能。

本轮继续保留为明确的架构/发布项：`/api/v8/core/*` 的纯 typed V8 迁移、三类 WebSocket 的真实升级/慢消费者背压矩阵、跨进程 AppCenter CAS、物理历史静态资源清理，以及远程主机上真实安装/卸载/删除/恢复/回滚。后者没有在验收主机上执行，以避免破坏测试外资源；这不是环境阻塞，也没有标记为通过。

## 本轮最终门禁与 V8 typed 主机操作补充（2026-09-08 22:00 后）

### 新确认问题与统一修复

| 编号 | 级别 | 根因证据 | 修复位置与结果 | 验证 |
|---|---|---|---|---|
| F-01 | P1 | 登录后用户会话命名空间切换取消了共享主机请求；`useAsync` 对 abort 保持 loading，导致主机列表永久显示加载中 | `frontend/src/hooks/use-async.ts` 在缓存命名空间重置后递增 reload token；`frontend/src/components/header.tsx` 避免回退到匿名命名空间，已恢复请求 | 新标签页真实登录后主机列表显示 1 台验收主机；前端测试和 typecheck 通过 |
| F-02 | P1 | 主机服务/进程等操作仍通过 core facade，无法证明入口是 V8 typed Handler | 新增 `/api/v8/hosts/{hostId}/operations/{area}` 契约、`HostOperationHandler` 与服务层直连；生成 V8 client，服务/进程/数据库/搜索等页面迁移到 `v8Api.runHostOperation` | contract gate、API/Web 全包测试通过；浏览器服务页取得远程 130 项服务清单 |
| F-03 | P2 | 监控历史图表网络指标和数据源说明存在硬编码英文，和当前语言状态不一致 | `frontend/src/i18n/{zh-CN,en-US}.ts` 增加网络指标与历史数据源文案，图表统一使用 i18n | 前端 typecheck、Vitest、React 生产构建通过 |

### 最终实际执行门禁

- Go：`go test ./... -count=1`、`go test -race ./... -count=1`、`go vet ./...`、`go build ./...` 均通过。
- 前端：`npm run typecheck`、`npm test -- --run`（23 个文件、69 项测试）、`npm run build:panel` 均通过；Vite 仅提示主 bundle 约 1.2 MB，未改变功能。
- 契约与资源：`go run ./cmd/contractgen`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate` 通过，最终契约门禁哈希为 `342bb5206c7da095f113dc7e5a3cbe2ea200d12e9a46f82b533ed7aeb6ec1fa9`。
- 浏览器真实验收：新标签页重新登录后主机列表稳定显示；主机概览取回 `web01-64.125`、Linux、内核、x86_64、CPU、内存、磁盘和心跳；监控实时/15 分钟历史返回远程指标与 SQLite 样本；终端建立真实 V8 WebSocket SSH 连接；服务模块通过 typed V8 operation route 返回远程服务目录；AI 浮层在监控页保持当前 URL，不跳转，真实 Provider 流式回答完成并保留上下文。
- AI 失败路径：首个真实请求收到 Provider 暂时不可用后，界面结束等待并显示“请求失败，可重新发送”；点击重试后第二次真实请求在约 16 秒完成，回显 CPU、内存、磁盘、Docker、任务和建议，验证了停止/失败/重试反馈链路没有假成功。

### 仍未执行或未闭环的项目

破坏性远程安装、卸载、删除、恢复和回滚仍未在验收主机执行；真实 WebSocket 慢消费者背压/断线升级矩阵、跨进程 AppCenter CAS、`/api/v8/core/*` 纯 typed service 全迁移及历史静态文件物理清理仍是明确架构发布项。它们均如实列为未执行或剩余风险，不定义为环境阻塞，不宣称已通过。

## V8 Product Function Completion Round 2 — 2026-09-09

本节是本轮实际代码、资源和浏览器验证的最终覆盖结论，优先级高于早期章节中对 Core facade 的历史描述。当前工作树从提交 `4c7114fde80a36c05f0fa9ead45e2948c22ae201` 复核，保留已有未提交修改。

### 本轮统一修复

| 编号 | 严重度 | 根因与证据 | 修复位置 | 验证 |
|---|---|---|---|---|
| R2-01 | P1 | 任务、传输、审计、用户和设置页面仍依赖旧 core 调用，无法证明 V8 Handler 链路 | `contracts/workflows.yaml`、`internal/api/workflow_handler.go`、`internal/web/server.go`、相关 React 页面 | typed 路由注册、Go API/Web 测试、前端 typecheck/Vitest |
| R2-02 | P1 | 软件与数据库页面缺少独立的 typed V8 资源契约；数据库操作容易绕过统一服务边界 | `contracts/software.yaml`、`contracts/database.yaml`、`internal/api/software_handler.go`、`internal/api/database_handler.go` | contract gate、Go 全包、浏览器真实请求 |
| R2-03 | P1 | `/api/v8/core/*` 旧桥接会把请求转入 legacy mux；与 V8-only 目标冲突 | `internal/web/server.go` 删除 core bridge，`v8_core_bridge_test.go` 改为 fail-closed；`frontend/src/api/core.ts` 仅为 V8 client 别名 | 未授权/未知 core 路径不再被放行；V4/V7 API 返回 410；静态运行调用仅使用 V8 |
| R2-04 | P1 | 数据库路由策略使用宽前缀，未知子路径或错误方法可能获得 host-access policy | `internal/web/server.go` `v8DatabaseRoutePermission` | 正常数据库路由覆盖，未知路径/错误方法 fail-closed 测试 |
| R2-05 | P2 | 目标主机缺少数据库客户端时后端返回通用 502，前端误报“服务器不可用” | `internal/database/model.go`、`internal/database/executor.go`、`internal/api/database_handler.go`、数据库页面和 i18n | 真实主机返回 HTTP 424；浏览器显示“目标主机未安装所选数据库引擎，请先安装并启动 MySQL/MariaDB” |
| R2-06 | P2 | V8 客户端丢弃安全的服务端错误详情和请求编号，导致慢请求/依赖缺失没有可操作反馈 | `cmd/contractgen/main.go`、生成 V8 客户端、`frontend/src/errors/index.ts` | 生成资源、typecheck、Vitest；错误详情保持脱敏 |
| R2-07 | P2 | 旧 React core 兼容客户端仍作为第二套运行时 transport | `frontend/src/api/core.ts` 改为 V8 typed client 的只读兼容别名；`frontend/contracts/core.yaml` 路径移除 `/api/v8/core` | React 源码无旧 core transport import；生产 bundle 与运行时契约对齐 |

### 全模块覆盖表

| 模块 | 页面入口 | V8 链路核对 | 本轮状态 |
|---|---|---|---|
| 仪表盘/运行时 | `/app`、runtime banner | React → generated V8 → Gateway → Dashboard/Runtime | 已通过：契约对齐、主机指标和异常摘要真实显示 |
| 主机/凭据 | `/app/hosts`、主机详情 | V8 Host Handler → HostService/Credential Resolver → SQLite | 已通过：临时管理员登录、主机授权和凭据引用 |
| 工作区概览/监控 | `/app/hosts/:id/overview`、`monitoring` | V8 capabilities/monitor current/history → Direct SSH/SQLite history | 已通过：CPU、内存、磁盘、负载、TCP、uptime 和历史数据真实返回 |
| 终端/文件/传输 | 工作区终端、文件、传输 | V8 WS guard → Terminal/File/Agent session；typed transfer routes | 代码与自动测试通过；终端真实 WS SSH 已通过 |
| 服务/进程/端口/定时任务/网络 | 工作区系统页 | typed `hosts.operations` → Operations Service → SSH/Agent | 已通过：服务目录真实返回；权限与确认在服务端执行 |
| 软件管理 | 软件页/工作区软件 | V8 Software Handler → Software Service/Task Center → SSH/Agent | 代码和接口门禁通过；破坏性安装/卸载仅在隔离资源执行 |
| Docker/Compose | 容器与 Compose 页 | V8 Docker/Deployment Handler → Service → Agent/SSH/Task | 代码和页面入口通过；真实环境只读能力已核对 |
| 网站/数据库 | 网站与数据页 | typed host operation 与独立 Database Handler → database Service → SSH/Agent | 数据库无客户端时已明确 424/可操作提示；无假成功 |
| 备份/恢复 | 备份页/数据库备份 | V8 Backup/Database Handler → BackupCenter/SQLite/SSH | checksum、根路径、归属和失败清理代码门禁通过；破坏性恢复未执行 |
| 应用中心/部署 | `/app/apps`、部署页 | V8 App/Deployment Handler → Service → Task/Agent | 代码与回归测试通过，保留实例锁与 CAS |
| 全局 AI | 全局小圆浮窗/AI 页 | V8 AI Handler → AI Service/Provider/MCP → SSE | 浏览器真实流式请求、等待状态、失败重试和当前页面上下文已通过 |
| 任务/审计/通知 | 任务、审计、通知页 | V8 Workflow Handler → TaskCenter/Audit/SQLite | 代码和权限回归通过，任务取消/CAS 已覆盖 |
| 插件/MCP | AI 与扩展 | V8 Plugin/MCP Handler → Registry/Gateway → host/admin policy | actor、输出上限、审计和工具权限代码回归通过 |
| 用户/权限/设置 | 用户、设置、AI 设置 | V8 Handler → Auth/Settings/SQLite | 管理员策略、主机授权和敏感信息脱敏通过 |

### 真实浏览器证据

- 使用临时管理员登录隔离 V8 数据库，主机列表显示验收主机，运行时横幅显示“运行时契约已对齐”。
- 主机 `192.168.64.125` 以 SSH Direct 在线；概览和监控返回真实内核、架构、CPU、内存、磁盘、负载、TCP、uptime 和心跳。
- 数据库页选择服务端凭据后，真实接口返回 `424 selected database engine is not installed on the target host`；页面明确提示缺少数据库引擎，不显示通用“服务器暂时不可用”。
- 旧 `/api/v4/*` 和 `/api/v7/*` 入口真实返回 410；未知 `/api/v8/core/*` 与未知数据库子路由真实返回 404。
- 全局 AI 入口在工作区页面保持当前 URL，浮窗继续显示当前页面与主机上下文；既有流式等待、停止、失败重试和复制能力保留。

### 门禁结果

**已真实执行并通过**

- `CGO_ENABLED=1 go test -race ./... -count=1`
- `go vet ./...`
- `go build ./...`
- `go test ./... -count=1`（本轮一次并发运行出现 Windows PowerShell 流式测试超时；随后单包重复 10 次通过，最终 race 全量通过；没有修改断言绕过）
- `frontend/npm run typecheck`
- `frontend/npm test -- --run`：23 个文件、69 个测试通过
- `frontend/npm run build:panel`
- `go run ./cmd/contractgen`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate`：PASS，V8 YAML 合同哈希 `1bdf8968ad43ece2b8bc3ff0244ffa02884eda9fe4d095ca853f31d7b05bfc6a`
- 旧入口、数据库路由策略、数据库依赖缺失的 Go/浏览器回归

**未执行或仍需受控发布窗口**

- 未在验收主机执行真实数据库安装、软件卸载、资源删除、备份恢复或回滚；这些动作会改变远程资源，必须在明确可丢弃资源上执行。代码链路、权限、确认、checksum 和失败反馈已完成核对，未将其标记为通过。
- 未完成真实三类 WebSocket 的慢消费者背压与断线压力矩阵、跨进程 AppCenter CAS 和物理历史静态文件清理；这些是剩余发布风险，不是环境阻塞。
- Maxwell 插件本轮未提供可调用接口，报告沿用 Codex 自查并在本文件集中记录，未伪造 Maxwell 结果。

### 兼容性与剩余风险

- 公开新入口保持 `/api/v8/*`、`/ws/v8/*`、`/api/v8/runtime`；旧 V4/V7 API 继续返回 410。生成客户端、契约、Manifest 和 React 静态资源已同步。
- 历史文档、测试夹具和静态目录仍可能包含旧版本字符串；它们不参与 React 运行时调用，按 AGENTS 规则没有物理删除。
- 数据库能力由目标主机实际安装状态决定；当前验收主机没有 MySQL/MariaDB 客户端，页面现在准确报告依赖缺失并保留安装入口提示。

### Round 2 修订记录（最终）

普通 `go test ./... -count=1` 在第二次完整运行通过；Windows PowerShell 流式测试不再出现超时。数据库页最终浏览器截图状态为“未检测到数据库服务”，列表错误为目标主机缺少数据库引擎的可操作提示，运行时契约为“已对齐”。最终前端资源 hash 为 `6d190f8e52084b1dc1c340a7857f4d33e94885a522a0ef4008521bf3a8f6fdc4`，后端 V8 合同 hash 为 `8b96b6355dbee005953613f422b92a896ff0a60eedcfa265cafdf481171f7163`，重启 V8 服务后浏览器横幅与 manifest 核对一致。

本轮确认的未闭环项只有受控发布/外部条件项：验收主机未安装 MySQL/MariaDB，因此未执行数据库 CRUD/备份恢复；未在远程主机执行软件安装、卸载、删除、恢复或回滚；真实 WebSocket 慢消费者压力矩阵、跨进程 AppCenter CAS 和历史静态资源物理清理未执行。代码不把这些状态伪装成成功，也不把它们定义为环境阻塞。

## 最终审查补充（2026-09-09 02:40 后）

### 复核后追加修复

- `internal/api/database_handler.go` 现在在任务进入运行态或终态写入失败时返回失败和任务状态，避免数据库操作被误报为成功；备份恢复读取使用请求取消上下文。
- `internal/software/service.go` 新增带归属校验的日志/事件读取边界，`internal/api/software_handler.go` 不再直接访问软件 Repository。
- `internal/database/service.go` 统一承载数据库备份列表、归属、路径策略、记录和删除；SQLite backup store 对空数据库连接返回明确不可用错误。
- `frontend/src/errors/index.ts` 修复 Error 实例丢失服务端安全错误详情的问题，HTTP 424 等依赖缺失现在可操作地显示给用户。
- `frontend/src/pages/ai-assistant-page.tsx` 将浮窗内容层从双重滚动改为仅消息区滚动，标题栏、上下文和输入区在小视口保持固定可见；typecheck、69 个前端测试和生产构建通过。
- `internal/web/server.go` 新增统一 `v8RequestHostID`，同时解析资源路径、GET 查询参数和 JSON 请求体，并恢复请求体供 typed Handler 再次解码；软件已安装列表和任务创建/前置检查不再因 Gateway 漏读 `hostId` 被误拒绝。新进程实测验收主机软件列表与任务列表均返回 HTTP 200。
- `internal/taskcenter/service.go` 要求 worker 先通过持久化 `queued → running` CAS 才能执行；竞争进程观察到其他 worker 已抢占时直接退出，不再把健康任务记为失败或重复执行。新增双 Service 并发回归测试通过。
- internal/agentclient/terminal_windows.go 在 ConPTY resize 成功后等待有界事件传播，避免 PowerShell 紧随 resize 读取到旧窗口尺寸；TestTerminalUTF8 focused race 与全量 race 均通过。
- 重新构建 React 产物并执行 manifest/contract gate；前端 hash 已更新为 `6d190f8e52084b1dc1c340a7857f4d33e94885a522a0ef4008521bf3a8f6fdc4`，与资源和 manifest 一致。

### Standards / Spec 双轴复核

- Standards：最终提交未发现 AGENTS 标准硬违背；`V8Only: true`、任务生命周期绑定和数据库任务 Transition 错误处理均已保留/修复。仅保留兼容别名 `coreApi`、Workflow Handler 读取流程重复和构造参数 data clump 等判断性 Fowler smell。
- Spec：真实代码仍明确保留少量发布级风险：旧 mux/历史资源为返回 410 而继续编译挂载；软件非 system 版本的真实制品/SHA 安装验证尚未在远程隔离资源执行；AI Tool Registry/SSE 正式计划与验证事件、三类 WebSocket 压力矩阵、跨进程 AppCenter CAS 和破坏性远程验收尚未完成；Task Center queued→running 已由持久化 CAS 保护。本报告不把它们写成通过，也不归类为环境阻塞。

### 最终门禁（本补充后）

- 已真实执行：`go test ./... -count=1`、`go vet ./...`、`go build ./...`、前端 `npm run typecheck`、`npm test -- --run`（23 文件/69 测试）、`npm run build:panel`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate`；均通过。
- CGO_ENABLED=1 go test -race ./... -count=1 在 ConPTY resize 修复后全量通过。
- 真实浏览器/主机证据沿用本报告前文：V8 登录、主机概览/监控/服务、终端 WebSocket、数据库依赖缺失 424、软件列表/任务接口主机授权 200、全局 AI 浮层当前页上下文与流式等待/失败重试。
- 远程主机未执行软件安装、卸载、删除、恢复或回滚；目标主机没有数据库客户端，CRUD/备份恢复未宣称通过。






