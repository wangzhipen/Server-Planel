# V8 全面板二级体验、动态软件市场与 AI 自动化验收

日期：2026-09-09
分支：`feature/v8-final-hardening`
基线：`bcb77a0c395840a2b4032404419a388b2a956d76`

本轮按 V8 现有实现执行代码审查、契约生成、跨层测试和真实浏览器抽样验收。没有把历史文档或旧版本验收记录当作本轮证据；本报告只记录本轮实际变更和验证结果。

## 本轮完成的修复

1. 新增 `GET /api/v8/hosts/{hostId}/workspace` 聚合上下文。Handler 先执行用户/主机授权，再组合主机、Agent、系统、软件、服务、连接状态、平台和权限信息；大型历史、文件、容器列表仍由原模块接口负责，避免工作区入口被大响应拖慢。
2. 将聚合接口接入生成式 V8 Client、TypeScript 类型、Manifest 和 Gateway 权限表。软件兼容性新增 `GET /api/v8/software/compatibility`，同样经过 `host-access` 策略和服务层授权。
3. 新增软件平台归一化及版本解析域服务。识别 Linux 发行版、发行版版本、架构和包管理器；未知系统/架构不会默认按 Linux/amd64 放行；Windows 和未识别平台返回不可用，而不是假成功。`OSVersions`、`SupportedOS`、`SupportedArch` 会参与筛选。
4. AI 软件工具 `software.plan/install/upgrade/uninstall/versions` 统一调用目录版本解析。`latest/recommended` 只能解析到目录已发布版本；目录没有 stable/LTS 通道元数据时明确拒绝 stable/LTS，避免把策略名称当作真实能力。
5. 前端主机工作区使用带缓存、去重、AbortSignal 和旧响应保护的 `useV8Query`；路由壳先渲染，远程能力结果随后补齐。软件页面使用同一工作区上下文和兼容性接口，并确保默认版本一定来自当前主机发布的版本列表。
6. 新增 `useV8Mutation` 作为取消和旧结果保护的共享入口，保留现有生成式客户端和任务轮询能力，没有引入 V4/V7 请求。

## 全模块覆盖表

| 模块 | 代码链路核对 | 本轮验证 |
| --- | --- | --- |
| 仪表盘 | React → V8 Client → Gateway → dashboard service/repository | Go 全量、前端 typecheck/test；本轮未在浏览器执行业务写操作 |
| 主机与凭据 | hosts 页面 → typed V8 hosts → host service/access → SQLite/SSH/Agent | Host handler workspace 单测、Go 全量；浏览器主机列表和工作区壳层 |
| 工作区概览/监控 | workspace 聚合 → agent capability/monitoring | 聚合接口单测、集成门禁；浏览器切换主机、不可用状态反馈 |
| 终端/文件/传输 | V8 WebSocket/文件 URL → gateway → direct/agent access | V8-only/契约门禁、Go 全量；本轮未在离线本机执行破坏性文件操作 |
| 服务/进程/端口/网络/定时任务 | 页面 → V8 operation/service → SSH/Agent | Go 全量和契约路由检查；本轮未重复远端写操作 |
| 软件市场 | catalog + workspace + compatibility → software service → preflight/task executor | 平台/版本单测、MCP 单测、浏览器软件页和失败反馈 |
| Docker/Compose | V8 Docker handler/service → Agent/SSH | Go 全量、Gateway/契约检查；本轮未启动真实容器 |
| 网站/Nginx | V8 website/deployment handlers → deployment service/task | Go 全量；本轮未部署真实站点 |
| 数据库及用户 | V8 database/user handlers → service/repository | Go 全量；本轮未删除或恢复真实数据库 |
| 备份恢复 | V8 backup routes → backupcenter/taskcenter → storage | Go 全量和契约检查；恢复/回滚未在本轮执行 |
| 应用中心 | V8 app routes → appcenter/deployment/taskcenter | Go 全量；本轮未安装真实应用 |
| AI | 全局浮窗 → V8 AI Client/stream → AI service/provider/MCP | 浏览器保持 `/app/software` 原路由，显示页面上下文，可缩小/恢复；AI 写操作未调用真实 Provider |
| 任务/审计/通知 | V8 task/audit/notification handlers → SQLite/WS | Go 全量、race、前端测试；未逐页面执行所有通知操作 |
| 插件/MCP | V8 MCP contract/tools → permission/confirmation → service | MCP 单测、Go 全量、contract gate；未安装外部插件 |
| 用户、权限、设置 | V8 user/settings handlers → auth/access/repository | Go 全量；浏览器使用临时管理员登录过测试面板 |

## 浏览器证据

测试面板：`http://127.0.0.1:18084`，使用隔离数据库和临时测试管理员。

- `/app/hosts`：页面壳和主机列表可加载。
- `/app/hosts/{hostId}/overview`：切换后 URL 和二级导航立即出现；远程 Agent/SSH 不可用时显示“当前主机不可访问”并清除主机上下文，没有伪造在线数据。
- `/app/software`：软件目录、主机选择、任务表和不可用提示可见；直连 SSH 不可用时安装按钮保持禁用并给出原因。
- 全局 AI 浮窗：点击后 URL 保持 `/app/software`，上下文栏显示当前页面，消息区、输入区和 Provider/模型信息可见；缩小后入口保留，恢复后会话内容保留。

## 门禁结果

| 门禁 | 结果 |
| --- | --- |
| 受影响 Go 包：`internal/software`、`internal/mcp`、`internal/api` | 已执行通过 |
| `npm run typecheck` | 已执行通过 |
| `npm test -- --run` | 已执行通过，22 个文件 / 65 个测试 |
| `npm run build` | 已执行通过；仍有单个约 1.2 MB chunk 警告 |
| `npm run build:panel`、`npm run assets:check` | 已执行通过 |
| `scripts/v8-gates.ps1 -Gate integration` | 已执行通过：Go test/vet/build、前端检查、契约和资源门禁全部通过 |
| `go test ./... -count=1` | 已执行通过 |
| `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` | 已执行通过 |
| `go run ./cmd/contractgate` | 已执行通过，契约哈希 `481452f4b47a1309b7a29a44a2a628f135fee647bdbf7345634589687b90b0ee` |
| `go run ./cmd/v8onlygate` | 已执行通过 |
| `git diff --check` | 已执行通过 |
| Provider key pattern scan (`sk-` 长键) | 已执行通过，未发现匹配 |

## 未执行与剩余风险

- 本轮启动的本地隔离面板无法建立远程 Agent/SSH 通道，因此没有把安装、升级、卸载、删除、备份恢复和回滚写操作标记为通过。此前远程主机验收证据保留在 [`docs/v8-real-remote-acceptance-2026-09-09.md`](./v8-real-remote-acceptance-2026-09-09.md)，不替代本轮新接口的远端证据。
- 平台解析目前使用已授权主机保存的 OS 字段；Agent 实时 `/etc/os-release`、包管理器和 CPU 探测仍是后续增强项。未知平台现在会保守返回不可用，不会假成功。
- （上一轮记录）所有正式 React 页面和共享组件已统一通过 `useV8Query` 请求入口（底层仍复用 `useAsync` 的实现）；传输复用已覆盖 Terminal 与 Direct Files。Agent 多路复用、所有模块的 SSE 背压和全局 HostConnectionManager 当时仍属于后续增强范围，已在本报告末尾闭环。
- 没有执行 10/100/500 主机规模基准，也没有人为控制 Provider 首字延迟进行 AI 流式基准；本轮验证的是等待态、上下文和浮窗生命周期，不承诺不可控的上游固定耗时。
- 工作区仍保留历史构建目录和未跟踪验收产物。按照仓库规则没有执行物理删除或清理命令；这些文件未纳入本次提交。

本报告对应的代码变更在完成最终门禁后提交到 `feature/v8-final-hardening`，不合并、不打标签、不部署生产。

## 2026-09-09 二级体验完成轮补充

- 正式 React 页面和共享组件的请求入口已统一改用 `useV8Query` 名称；旧 `useAsync` 只保留在底层实现和请求单测中，业务页面不再直接引用。
- Query Layer 现在统一传递可取消信号，兼容 `{ signal }` 形式的生成客户端；V8 查询默认拥有 30 秒超时和一次有界重试，超时会中止底层请求并退出等待态。
- 新增 `remote.ConnectionPool`，按 Host、地址、端口、用户名和认证材料摘要复用 Direct SSH Transport，支持空闲回收、最长寿命、并发 Session 上限和关闭清理。Terminal 与 Direct Files 共用该池，各自仍创建独立 PTY/SFTP Session。
- 平台解析新增 live Agent/SSH facts 入口、进程内 `PlatformSnapshotCache` 和 SQLite `host_platform_snapshots` 持久化，工作区优先使用 Agent 系统身份字段，支持手工 `?refresh=1` 强制刷新；未知平台继续保守判定为不可兼容。
- 本补充轮快速门禁已真实执行：正式页面 `useAsync` 引用计数为 0，前端 typecheck 和 65 项测试通过，受影响 Go 包测试通过。Integration Gate 已通过；Full Gate 的首次 race 运行暴露 Windows ConPTY 关闭死锁，修复后完整 `go test -race -p 1 ./... -count=1` 已重新通过。

## 2026-09-10 最终门禁补充

- 修复 `internal/agentclient/terminal_windows.go` 的 ConPTY 关闭竞态：关闭动作先终止进程并取消管道 I/O，清理使用 `sync.Once` 和 5 秒有界等待，避免 `ClosePseudoConsole` 与 `Wait` 互锁；PowerShell 测试及 `internal/agentclient` race 回归通过。
- Full Gate 已真实执行：Go test/vet/build、前端 typecheck/test/build、panel build、资源检查、契约生成/校验、Manifest 和 V8-only 全部通过；无缓存 Go 测试通过，最终 race 全包通过。
- 本轮仍未宣称 Agent 多路复用、所有页面的实时 SSE 单总线以及 10/100/500 主机性能目标；远程写操作与受控 Provider 延迟测试仍需在已授权远程环境中单独验收。

## 2026-09-10 实时与规模化完成轮

- Agent 隧道帧补齐 `requestId`、`channelType`，Session 在单条 Agent WebSocket 上维持独立的 session 队列、取消和背压边界；现有 reconnect/断线清理回归继续通过。
- 统一 Runtime SSE 扩展为资源、主机、任务、会话和请求编号事件。Task Center 在持久化成功后发布 `task.created/progress/completed/failed/cancelled`，非管理员订阅按 `UserID` 隔离，主机事件再经过 Host 授权过滤，避免事件流泄露未授权资源。
- React 根级只创建一个 EventSource；事件直接失效对应 Query Cache，Task 状态仅在 SSE 断线期间保留有界轮询兜底。新增 2 秒 SWR 缓存和按请求键分层超时（本地快速 2 秒、远程读 5 秒、其他 8 秒）。
- Gateway 增加 `Server-Timing` 首字节指标和可扩展阶段记录，覆盖 gateway/handler 观测入口。AI/工具流仍沿用既有阶段事件和取消链路。
- （上一轮记录）首屏拆分 AI、Docker、Compose、Terminal、Files、Database 路由懒加载；新增 `npm run performance:gate`，对 10/100/500 主机轻量列表计划验证请求数、切换、重复传输和 N+1，三档 fixture 均通过（6 个计划请求，0 stale、0 duplicate、无 N+1）。

（上一轮记录）受影响 Go 包测试、前端 typecheck、65 项前端测试、性能 fixture 均通过；实时层完整门禁和统一连接管理器在当时尚未闭环，详见本报告末尾最终结果。

## 2026-09-10 全面板实时与规模化最终闭环

- 新增 `internal/hostconnection` 统一连接管理器。Terminal 和 Direct Files 现在通过同一 V8 transport seam 使用 SSH 池；Agent 隧道上线、替换、断开状态由 `agenttunnel.Manager` 回调汇总到同一份无密钥 Host Snapshot，并继续链式触发传输任务中断。Agent session 仍以 `sessionId/requestId/channelType` 绑定，队列、背压和关闭语义保持在单条 WebSocket 内。
- Runtime SSE 继续使用单一、按用户和 Host 授权过滤的事件总线；Task Center 持久化后发布生命周期事件，React Query Cache 由事件失效，任务轮询只在 SSE 断线时兜底。Gateway `Server-Timing` 记录 gateway/handler 阶段。
- 首屏和主机工作区重型页面均改为路由懒加载（AI、Docker、Compose、Terminal、Files、Database、Software、Backup、Operations），构建后产生独立 chunk；Panel 构建清理 staging 目录并只复制当前引用资源。资源检查器按导入文件相对路径解析动态依赖，避免嵌套 chunk 误报。
- 历史 `build/` 和本地 `data/` 目录未物理删除（遵循工作区禁止删除规则），改为嵌套 Go module 隔离出根运行时包树。`go list ./...` 包数量从 104 降为 67；本轮首次集成门禁的 Go test 87.18s、vet 50.02s、build 55.38s，隔离后的最终门禁 uncached test 73.86s、race 349.16s（缓存 build 50.15s）。这些数字来自不同缓存状态，仅作为包树和门禁基线记录，不承诺固定机器耗时。

最终门禁结果：`go test ./...`、`go vet ./...`、`go build ./...`、前端 typecheck/65 项测试/生产构建、`build:panel`、`assets:check`、Contract、Manifest、V8-only、`go test ./... -count=1` 和 `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` 均已真实通过。曾因前端懒加载后 Manifest 未重生成导致一次嵌入资源 hash 失败，已重新生成 Manifest 后重跑并通过；没有降低断言或跳过测试。

本轮未执行项目：当前 CUA 浏览器库存返回 `nodeRepl.fetch request failed`，因此没有把浏览器实时交互、远程 `192.168.64.125` Agent/SSH 读写、受控 Provider 慢首字、Prometheus 长连接和安装/卸载/恢复/回滚写操作标记为通过。相关代码检查和自动测试已完成，真实业务证据仍需在可用浏览器和隔离远程资源上单独补齐。
