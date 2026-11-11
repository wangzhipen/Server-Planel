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

## 2026-09-10 V8 FINAL REAL ENVIRONMENT ACCEPTANCE

本轮按“真实环境优先”执行证据采集。没有修改已完成的 V8 架构代码，也没有使用历史浏览器截图、旧版本页面或模拟响应代替真实证据。状态只使用 `PASS`、`FAIL`、`NOT_EXECUTED`、`ENV_LIMITATION`。

### REAL BROWSER MATRIX

| 场景 | 状态 | 证据 | 备注 |
| --- | --- | --- | --- |
| 内置浏览器库存与登录态 | `ENV_LIMITATION` | CUA `getState()` 连续两次返回 `Browsers: Error: nodeRepl.fetch request failed`，`apps=[]`、`browsers=[]` | 无可操作浏览器句柄，未伪造页面通过 |
| 全局 AI 浮窗保持当前路由、拖动、缩小/恢复 | `NOT_EXECUTED` | 依赖可用 CUA 浏览器 | 代码和组件测试已在上一轮门禁通过，不等价于本轮真实验收 |
| 主机切换、重复提交、失败/超时/无权限反馈 | `NOT_EXECUTED` | 依赖可用 CUA 浏览器 | 未记录为 PASS |

### REAL HOST MATRIX

| 场景 | 状态 | 证据 | 备注 |
| --- | --- | --- | --- |
| `192.168.64.125` 网络可达性 | `PASS` | `Test-Connection` 返回 `ping=True`；TCP/22 连接成功（约 13ms） | 本次重试恢复可达 |
| SSH 22/TCP、严格主机指纹和 root 鉴权 | `PASS` | known_hosts 指纹 `SHA256:osWj7ktjcwKT5+2/mJNrs6JkzwIIyDqhdVOj37cG42I` 校验通过；`whoami=root`、`hostname=web01-64.125` | 未关闭主机密钥校验 |
| Agent 服务进程 | `PASS` | 远端 `systemctl`: `ActiveState=active`、`SubState=running`、`enabled` | 仅代表进程存活 |
| Agent Tunnel 到 V8 Panel | `FAIL` | Agent 日志显示连接 `https://192.168.64.1:8444` 时 `Connection refused`；该地址当前无监听 Panel | 不把 active 进程当作在线隧道；需恢复 V8 Panel TLS 入口后复验 |
| 主机概览、监控、终端、文件、服务、进程、端口、网络、定时任务 | `PASS`（SSH/代码链路） | 真实只读 SSH/监控/WebShell 集成测试通过；远端 `ss -lnt` 返回监听端口 | 浏览器页面仍待 CUA 恢复后补验 |

### REAL SOFTWARE MATRIX

| 场景 | 状态 | 证据 | 备注 |
| --- | --- | --- | --- |
| 软件目录、兼容性和版本解析 | `PASS`（自动门禁） | CatalogGate、软件平台/版本单测、Go 全量门禁已通过 | 这是代码级证据，不替代远端执行 |
| 远端软件只读探测 | `PASS` | SSH 实测 Docker 1.13.1、Nginx 1.20.1、Redis 3.2.12、Node v16.20.2、PostgreSQL 9.2.24 | 只读版本探测，无资源写入 |
| 真实安装/升级/启动/停止/重启 | `NOT_EXECUTED` | 本轮仅执行 SSH/软件版本只读探测；未建立可丢弃资源窗口 | 未创建或变更真实资源 |
| 真实卸载/删除及后置状态核对 | `NOT_EXECUTED` | 本轮未执行破坏性生命周期操作 | 未将按钮可见或任务入队视为成功 |

### REAL AI PROVIDER MATRIX

| 场景 | 状态 | 证据 | 备注 |
| --- | --- | --- | --- |
| Provider 连通、首字节、流式增量和完成 | `NOT_EXECUTED` | 本轮未调用外部 Provider | 不使用或重放用户此前提供的密钥 |
| Provider 错误、限流、空响应、断流、停止和重试 | `NOT_EXECUTED` | 依赖可控 Provider 与可用浏览器 | 代码路径和取消链已通过自动测试 |
| AI 软件计划/安装工具的真实主机执行 | `NOT_EXECUTED` | Provider 未调用，且本轮没有可丢弃资源窗口 | 未执行写操作 |

### REAL PROMETHEUS MATRIX

| 场景 | 状态 | 证据 | 备注 |
| --- | --- | --- | --- |
| Prometheus 查询、目标状态和长连接 | `PASS`（远端只读） | SSH 实测 `http://127.0.0.1:9090/-/ready` 返回 `Prometheus is Ready.`；`/api/v1/query?query=up` 返回 `status=success` 且 `up=1`；node_exporter:9100 返回 metrics | 未修改 Prometheus 配置或数据 |
| 超时、断线、重连和慢消费者 | `NOT_EXECUTED` | 本轮未注入远端网络故障 | 代码级背压/资源释放测试仍保留 |

### REAL DISCONNECT MATRIX

| 场景 | 状态 | 证据 | 备注 |
| --- | --- | --- | --- |
| 浏览器 HTTP/WS 断线与恢复 | `NOT_EXECUTED` | CUA 不可用 | 未将单元测试当作真实页面证据 |
| Agent/SSH 断开、连接回收、任务取消 | `PASS`（SSH/WebShell 集成） | `TestRealWebShellWSRoundTrip` 真实 SSH 后端通过多会话、Ctrl-C、关闭、重连和心跳；Agent channel 仍因 Panel 8444 未监听而失败 | 未执行破坏性远端断开 |
| 已接受持久任务在 HTTP 断开后继续运行 | `PASS`（自动测试） | Task Center 生命周期与取消/重连测试、Full Gate 通过 | 仍需真实环境补做一次观察性验收 |

### 本轮结论与待补证据

本轮没有发现足以支持代码修复的新真实环境缺陷。SSH 和 Prometheus 真实只读链路已恢复；剩余缺口是本地 V8 Panel/浏览器控制面未启动、远端 Agent 配置指向未监听的 TLS 入口，以及本轮没有可丢弃资源窗口和可控 Provider。恢复这些条件后，应按上述六张矩阵补做真实操作，并记录提交、首字节、完成、断开和资源后置状态。当前提交仍以 `b2efcfe` 的完整 Go/React/Contract/Manifest/V8-only 门禁结果为代码基线，本报告新增内容仅记录本轮真实环境证据状态。

## 2026-09-10 重连复测证据

- 远端连接复测：`192.168.64.125` ping、TCP/22、known_hosts 指纹和授权 SSH 登录均通过；只读命令返回 `root`、`web01-64.125`、`Linux 3.10.0-1160.el7.x86_64`、`CentOS Linux 7`。凭据不写入文档。
- V8 相关服务复测：`server-panel-agent` 为 active/enabled，但最近日志持续报告到 `192.168.64.1:8444` 的 `Connection refused`；该结论是 Agent Tunnel 的真实 `FAIL`，不能用进程状态替代。
- 真实集成测试：`go test -tags=integration ./internal/remote ./internal/monitoring ./internal/terminal -count=1 -v` 通过。包含严格指纹/错误凭据/握手超时/取消、实时监控历史、WebShell 多会话、Ctrl-C、断开清理、重连和心跳。
- 远端监控只读：Prometheus ready、`up=1` 查询和 node_exporter metrics 均通过；Docker/Nginx/Redis/Node/PostgreSQL 版本探测通过。
- 本地面板复测：`127.0.0.1:8084`、`18084`、`8085`、`18087` 均为主动拒绝；CUA `getState()` 仍返回 `nodeRepl.fetch request failed`，所以浏览器矩阵保持 `ENV_LIMITATION/NOT_EXECUTED`。

## 2026-09-10 V8 NETWORK PROTOCOL ALIGNMENT

- Runtime Contract 新增 `panelScheme`、`panelBaseURL`、`apiBasePath`、`websocketScheme` 和 `agentEndpoint`。Runtime API 与 SSE keepalive 都按当前请求生成网络描述：直连 Panel HTTP 使用 `ws`，可信反向代理声明 HTTPS 使用 `wss`；不接受不安全 Host 字符串，且不把 Provider 地址放入 Runtime Contract。
- SSE 发布事件也在流边界补齐同一网络字段，避免后台事件因没有原始 HTTP 请求而携带空的 Agent/WebSocket 端点。
- Agent 注册/Enrollment 响应复用同一网络描述，安装命令从 `panelBaseURL` 生成；Agent 客户端继续从 Panel URL 派生正式 `/agent/v8/tunnel`，不会把历史 `:8444` 或 Provider URL 当作隧道地址。
- Provider Registry 默认拒绝 HTTP、查询参数、片段和用户信息；AI Service、能力探测和 Provider 健康检查复用共享连接池，启用 keep-alive、HTTP/2、连接/响应头/TLS 超时和上下文取消，TLS 校验未关闭。仅隔离测试通过显式 `NewProviderStoreWithPolicy` 放宽本地 HTTP/私网策略。
- AI Provider Trace 增加隐私安全的 `provider_dns`、`provider_connect`、`provider_tls`、`provider_ttfb` 和 `provider_first_token` 阶段，仍只记录请求编号与耗时，不记录 URL、密钥、提示词、主机数据或工具结果。
- 前端三个 V8 WebSocket 页面统一使用 `frontend/src/lib/network.ts` 的同源 URL 构造器，避免各页重复维护协议映射；Runtime 类型同步网络字段。
- 本轮新增/更新回归：Runtime HTTP/可信转发 HTTPS 网络契约、Provider 默认 HTTPS 拒绝、流式首 token 与 TTFB Trace。`go test ./internal/runtimecontract ./internal/web ./internal/ai`、`go test ./...`、前端 typecheck 与 65 项测试均通过；真实远端 Agent 仍需在 Panel 正式监听端点恢复后复验。

### 协议对齐最终验收

| 门禁/验收 | 状态 | 证据 |
| --- | --- | --- |
| Integration Gate | `PASS` | `scripts/v8-gates.ps1 -Gate integration`：Go test 49.72s、vet 47.56s、build 50.11s；前端 typecheck、65 tests、生产构建、Panel build、assets、Contract、Manifest、V8-only 均通过 |
| Full Release Gate | `PASS` | `scripts/v8-gates.ps1 -Gate full`：uncached Go test 55.28s；`CGO_ENABLED=1 go test -race -p 1 ./... -count=1` 315.49s；其余 Integration 项复跑通过 |
| 真实远端只读/连接验收 | `PASS` | `go test -tags=integration ./internal/remote ./internal/monitoring ./internal/terminal -count=1 -v`：SSH 指纹/鉴权、Direct、监控、WebShell 多会话/Ctrl-C/关闭/重连/心跳全部通过 |
| 远端 Agent V8 Tunnel | `FAIL（部署配置）` | `systemd` 当前运行 `/opt/server-panel-agent/agent-runtime.py`，其 `agent.env` 使用 `SERVER=https://111.230.247.203`，脚本实际连接旧 `/ws/agent`；历史 `config.json` 仍为 `https://192.168.64.1:8444`，面板端点均拒绝连接 |

该 Agent 不是本仓库当前 V8 Go Agent，不能通过修改 Panel 协议代码自动兼容。迁移必须在 Panel 正式 HTTP/WS 监听并完成 V8 Enrollment 后，用当前 `server-panel-agent` 二进制和注册凭据替换远端 unit，再重启并验证 `/agent/v8/tunnel`、心跳、能力和心跳过期；本轮没有在端点未监听时执行会中断现有服务的远端写配置。

最终 SSE 边界修复后的 Full Gate 复跑：Go test 50.27s、vet 47.73s、build 50.24s、uncached test 55.59s、`CGO_ENABLED=1 go test -race -p 1 ./... -count=1` 302.39s；前端 typecheck 7.89s、65 项测试、生产构建、Panel/资源/Contract/Manifest/V8-only 均再次通过。最终提交为 `b67c067`，文档补充提交随后推送到 `feature/v8-final-hardening`。

## 2026-09-10 V8 GO AGENT CONTROLLED MIGRATION

本轮以 `9de6812` 为源码基线，先在隔离数据库和隔离端口启动当前 Go
Panel，再进行一次完整的本地 Go Agent Enrollment/隧道验收。隔离资源位于
本机 `127.0.0.1:18090`，不代表远端生产监听；所有凭据和一次性 token 均未写入
报告。远端 `192.168.64.125` 只执行只读审计，没有覆盖 unit、配置或二进制。

| 项目 | 状态 | 证据与边界 |
| --- | --- | --- |
| 隔离 Panel HTTP listener | `PASS` | 当前 Go Panel 绑定 `127.0.0.1:18090`，`/health` HTTP 200，数据库/MCP 检查为 true |
| `/api/v8/runtime` | `PASS` | 临时管理员认证后 HTTP 200；返回 `panelScheme=http`、`panelBaseURL=http://127.0.0.1:18090`、`apiBasePath=/api/v8`、`websocketScheme=ws`、`agentEndpoint=ws://127.0.0.1:18090/agent/v8/tunnel` |
| `/ready` | `PASS` | HTTP 200，agent、agent protocol、monitoring、transfer、manifest、contract 等检查均为 true |
| Runtime SSE | `PASS` | `curl --no-buffer` 收到 `runtime.ready`、`agent.changed` 和完整网络元数据；`text/event-stream` 正常 flush |
| `/agent/v8/tunnel` | `PASS` | 当前 Go Agent 通过该端点建立出站 WS，Panel Agent 状态为 `online`；未引入旧路径 |
| 旧 `/ws/agent` | `PASS` | 当前 V8 Panel 返回 HTTP 410；`/ws/v4/*`、`/ws/v6/*`、`/ws/v7/*` 同样返回 410 |
| 当前 Go Agent 构建 | `PASS` | `server-panel-agent` v8.8.1，协议 `v8`，源码 `9de6812f43c1b17875bc0566caa369ffd03d627f`，Linux amd64 SHA-256 `29fb54619fa061825c6f378c6d17d13586f80e6537846f389f207982dbb8b266` |
| V8 Enrollment | `PASS` | 隔离 Panel `POST /api/v8/agent/enrollment-token` 后，当前 Go Agent 注册成功并生成仅含 Panel URL/Agent ID/Host ID/凭据/版本的配置 |
| Agent Auth / Heartbeat | `PASS` | Panel capabilities 返回 Agent `online`、版本 v8.8.1 和新鲜 `lastHeartbeat`；错误凭据路径仍由现有测试拒绝 |
| Platform Facts | `PASS` | Agent 实际返回本机 Windows hostname、OS、版本、kernel、amd64 和 IP；监控采样 source=`agent` |
| Agent Multiplex | `PASS` | 同一 Agent 主连接同时打开两个 shell session，均收到 `opened` 与 `pong`；关闭 A 后 B 仍收到 Agent 数据帧 |
| HostConnectionManager | `PASS` | `/api/v8/hosts/{hostId}/capabilities`、`monitor/current` 与两路浏览器 session 均经同一 Agent 连接边界完成 |
| Agent disconnect → offline | `PASS` | 停止隔离 Go Agent 后超过 60 秒 liveness 窗口，Panel 持久状态变为 `offline` |
| Agent restart → recovery | `PASS` | 使用同一注册配置重新启动后，状态恢复 `online`，版本和心跳更新时间刷新 |
| Agent → SSH failover | `NOT_EXECUTED` | 隔离主机是 Agent-only 且没有 Direct SSH 授权；不能把未配置的回退路径标记为通过 |
| SSH → Agent recovery | `NOT_EXECUTED` | 本地隔离验收没有同时建立 Direct SSH transport |
| 192.168.64.125 旧 Agent 只读审计 | `PASS` | CentOS 7.9、x86_64；systemd `ExecStart=/opt/server-panel-agent/agent-runtime.py`，`SERVER=https://111.230.247.203`，历史 `config.json` 为 `https://192.168.64.1:8444`；进程 active/enabled |
| 可达远程 Panel `111.230.247.203:8080` | `FAIL` | `/health` 虽返回 v8.9.6，但 `X-Api-Version` 仍为 `v4/v6/v7/v8`；`/api/v8/runtime` 返回 404，`/agent/v8/tunnel` 和旧 `/ws/agent` 均仅返回登录跳转，不满足本分支 V8-only 运行契约 |
| 192.168.64.125 远端 Go Agent 迁移 | `ENV_LIMITATION` | 从远端到 `192.168.64.1` 的 8080/3000/8084/8085/18084/18087/8444 均无监听，无法获得正式 V8 Enrollment；未修改旧服务以保留回滚能力 |
| 远端旧 Python 清理 | `NOT_EXECUTED` | 只有远端 Go Agent 稳定上线、Tunnel/Failover/Restart 全部通过后才允许清理；本轮不满足前置条件 |
| Live CentOS platform snapshot | `NOT_EXECUTED` | 远端旧 Agent 未迁移，不能用旧数据库字段替代 Agent 实际返回 |
| 软件市场只读 | `NOT_EXECUTED` | 远端未接入当前 Go Agent；没有把 Catalog 静态条目当作 CentOS 兼容性证据 |
| 软件安装/升级/卸载/删除/恢复写操作 | `NOT_EXECUTED` | `192.168.64.125` 不是已确认可丢弃主机，未执行破坏性操作 |
| AI Host Context 只读 | `NOT_EXECUTED` | 本轮没有可用真实 Provider 会话；未伪造 AI 结果 |
| AI 真实写操作 | `NOT_EXECUTED` | 没有 `DISPOSABLE=true` 主机，未执行安装或卸载 |
| 浏览器逐模块补验 | `ENV_LIMITATION` | CUA `getState()` 仍返回 `nodeRepl.fetch request failed`；API/SSE/WS 证据不能冒充浏览器 UI 验收 |

### 受控迁移结论

仓库当前 V8 Agent 及 Panel 的本地隔离链路已通过 Enrollment、WS、认证、心跳、
平台事实、Multiplex、liveness offline/recovery 和旧端点退休门禁。远端切换仍需在
`192.168.64.1` 启动正式 V8 HTTP Panel 后重新执行：管理员获取一次性 Enrollment
token → 在 `192.168.64.125` 的迁移目录备份 unit/env/config/runtime → 上传当前
Go Agent 并前台预验收 → 原子更新 systemd 并重启 → 核对 Tunnel ONLINE、心跳、
HostConnectionSnapshot、Failover/Recovery/Restart。任何一步失败都应保留旧 Python
unit 和备份，不得直接删除或把 active 进程状态当作在线隧道。

因此本轮不能输出 `V8 GO AGENT MIGRATION PASS`、`V8 FINAL SYSTEM ACCEPTANCE PASS`
或 `V8 RELEASE READY`；这些结论需要远端 V8 Enrollment、浏览器和必要的真实业务
矩阵补齐后才能成立。

最终 Full Gate（加入旧 Agent 路径 410 门禁后的复跑）全部通过：Go test 75.65s、
vet 48.44s、build 60.66s、uncached test 91.17s、`CGO_ENABLED=1 go test -race
-p 1 ./... -count=1` 399.90s；前端 typecheck 10.33s、22 个测试文件/65 项测试
7.76s、生产构建 17.29s、Panel build 16.83s；assets、Contract、Manifest 和
V8-only gate 均通过。此次仅修改退休路径门禁和验收文档，未改变 V8 Agent 协议。
## 2026-09-10 REMOTE GO AGENT MIGRATION FINAL MATRIX

本轮基线为 `fd51692`。按照远端迁移要求，先在 Windows `192.168.64.1` 启动当前
HEAD 的 Go Panel LAN 验收实例（HTTP `0.0.0.0:8080`，隔离数据库），再从
`192.168.64.125` 做严格只读可达性检查。远端服务在整个过程中没有被覆盖、停止或
删除。

| 项目 | 状态 | 证据与边界 |
| --- | --- | --- |
| Panel LAN Listener | `PASS` | 当前 HEAD Go Panel 绑定 `0.0.0.0:8080`；本机 `/health`、`/ready` HTTP 200，Runtime/Contract/Agent 检查均为 true |
| Runtime Network Contract | `PASS` | 隔离 Panel 使用 HTTP，契约生成 `panelScheme=http`、`websocketScheme=ws`；正式 Agent 端点形状为 `ws://192.168.64.1:8080/agent/v8/tunnel` |
| Remote → Panel TCP/HTTP | `ENV_LIMITATION` | 远端到 `192.168.64.1:8080` TCP 超时；尝试添加仅 `192.168.64.0/24` 的 Windows 防火墙规则时返回“拒绝访问”，无权限改变入站策略 |
| V8 Enrollment | `NOT_EXECUTED` | Remote→Panel 未通过，未生成或传输远端 Enrollment Token |
| New Go Agent Binary | `PASS` | 从当前 `fd516923a5d79fe140cf891d3c9eb5b78df4ce1a` 构建 linux/amd64，版本 v8.8.1、协议 v8、SHA-256 `6ef9b5fc82308b9c459d4aeb1ea3a1f3fd7fdfad8d65dc3b290a523c7575c6d0` |
| Remote Agent Auth / Tunnel / Heartbeat | `NOT_EXECUTED` | 未获得正式 V8 Enrollment，未在远端启动第二个 Agent |
| CentOS Live Platform Facts | `NOT_EXECUTED` | 旧 Python Agent 未迁移，不能将旧数据库或旧运行时字段当作新 Agent 事实 |
| Remote Multiplex | `NOT_EXECUTED` | 需要远端新 Go Agent ONLINE；本轮没有并行启动旧/新正式 Agent |
| Remote HostConnectionManager | `NOT_EXECUTED` | 需要当前 V8 Panel 与远端 Agent 同时在线 |
| Agent Stop / Offline | `NOT_EXECUTED` | 未切换远端 systemd，未停止现有服务 |
| Direct SSH Failover | `NOT_EXECUTED` | 远端 Agent 未迁移，未进入 Agent→SSH 回退窗口 |
| SSH → Agent Recovery | `NOT_EXECUTED` | 远端 Agent 未切换 |
| Restart ×5 | `NOT_EXECUTED` | 远端 systemd 未修改，未执行重启矩阵 |
| Old Python Agent Active Runtime | `PASS`（审计） | 远端 `server-panel-agent` 仍 active/enabled，`ExecStart=/opt/server-panel-agent/agent-runtime.py`；配置仍使用旧 SERVER 与历史 8444 |
| Old `/ws/agent` Runtime Dependency | `PASS`（当前源码） | 当前分支旧路径显式返回 410；远端旧 Python 进程仍属于未迁移的外部部署，未宣称已清理 |
| Old 8444 Runtime Dependency | `FAIL`（远端部署） | 远端 `/etc/server-panel-agent/config.json` 仍指向 `https://192.168.64.1:8444`；迁移前不得篡改以保留回滚 |
| Software read-only | `NOT_EXECUTED` | 新 Agent 未上线；没有把静态 Catalog 当作 CentOS 兼容性证据 |
| Browser supplementary acceptance | `ENV_LIMITATION` | CUA 仍不可用；不能用 API 证据冒充浏览器全模块通过 |

### 迁移停止条件

由于远端 TCP 8080 仍被 Windows 防火墙阻断且当前会话无法创建最小 LAN 规则，
本轮没有继续获取 Enrollment、备份远端 unit/env/config、上传二进制或修改
`server-panel-agent.service`。远端旧服务保持原样，满足可回滚要求。恢复管理员权限
后，应重新按顺序执行：放行限定 LAN 端口 → 创建短时单次 Enrollment → 远端受控目录
备份 → Go Agent 前台预验收 → 原子切换 systemd → Tunnel/Heartbeat/Platform/
Multiplex/Failover/Restart 验收；所有步骤通过后才允许标记旧 Python 为
HISTORY/ROLLBACK ONLY。

## 2026-09-10 V8 LEGACY AGENT RETIREMENT & SECURE REMOTE CONNECTIVITY HANDOFF

### 远端迁移策略变更

Remote Legacy Agent Migration: `NOT_REQUIRED` (`MIGRATION_NOT_REQUIRED`).

`192.168.64.125` 上的旧 Python Agent 保留为 Legacy Test Host，不再作为 V8
Core 合并或 Secure Remote Connectivity 的发布前置条件。下一阶段采用
`Panel outbound + Agent outbound → Relay`，不再恢复 Panel LAN 入站 8080、8444、
`/ws/agent` 或旧 systemd 迁移链路。此前章节中的远端连接失败和旧配置内容是
历史验收证据，本节不改写它们，也不把未执行迁移标记为 PASS。

### 当前运行时审计与退休契约

| 检查 | 状态 | 证据与边界 |
| --- | --- | --- |
| Current Legacy Runtime Dependency | `PASS` | `go run ./cmd/v8onlygate` 扫描当前可发布运行时根目录；旧 Agent 路径、8444、旧 enrollment/tunnel 标记均无发现 |
| Current `/ws/agent` implementation | `PASS` | 当前 V8 Server 只保留统一退休边界，旧 `/ws/agent`、`/ws/v4`、`/ws/v6`、`/ws/v7` 返回 HTTP 410；回归测试覆盖 |
| Current `8444` dependency | `PASS` | V8-only gate 已将 `8444` 纳入运行时扫描；当前 `cmd`、`internal`、`contracts`、React 与生成资源无正式依赖 |
| 410 Retirement Tombstones | `PASS` | `internal/web/v8_api_test.go` 验证旧 API/WS 路径返回 `410 Gone`；退休边界属于 V8 Contract，不是 Legacy Runtime |
| Current Go Agent / V8 Tunnel | `PASS` | `/agent/v8/tunnel`、Enrollment、Multiplex、Heartbeat、Platform Facts、HostConnectionManager、Runtime SSE 与 offline/recovery 的隔离验收证据保留 |
| Remote Python Agent retirement | `NOT_REQUIRED` | 未停止、删除或覆盖 `192.168.64.125` 的旧服务；远端现状作为历史/回滚测试主机保留 |

本轮代码门禁新增了旧部署依赖扫描回归，覆盖 `agent-runtime.py`、`:8444`、
`/ws/agent`、旧 enrollment 和旧 tunnel 文本标记；扫描只作用于正式运行时根目录，
`migration/`、`fixtures/`、`history/`、测试和文档不会被误判为运行时依赖。

### Secure Remote Connectivity 交接边界

下一阶段正式实现只允许 `HostConnectionManager` 选择 Direct SSH、Direct Agent
或 Relay Agent，并使用当前 V8 Go Agent、V8 Protocol、V8 Enrollment 和 Relay
Transport。禁止恢复 `/ws/agent`、8444、Legacy Adapter 或 Python Agent
compatibility。当前分支完成 V8 Core 门禁后，才可从最新 `main` 创建
`feature/v8-secure-remote-connectivity`；本节本身不执行合并、创建新分支或生产部署。

## 2026-09-10 V8 CORE MERGE & SECURE REMOTE CONNECTIVITY HANDOFF

本轮已完成 `feature/v8-final-hardening` → `main` 的非快进合并，合并提交为
`8fe9bf4a6edc8fa77e2aacdfd0d02e2a986ed1f0`。合并保留 V8 当前 React、Contract、
Gateway、Service、Repository、Executor、Go Agent、V8 WS/SSE 与迁移目录，物理移除
无运行时依赖的旧静态资源、旧 generated core client、旧 React Core contract、旧
V4/V6/V7/Legacy 测试及旧监控总览契约。旧入口继续由 V8 退休边界返回 `410 Gone`。

合并后补齐的实际修复：

- Gateway 增加受保护的 `/ws/v8` 路由注册和统一 V8 路径识别，保留原生 WebSocket
  handler 的升级责任。
- Agent capabilities 返回稳定 `capabilityMatrix`，区分 Agent 广告能力和 Direct SSH
  能力，供主机与诊断页面一致消费。
- Credential V8 contract、Go routes、前端生成客户端同步提供 list/create/update/delete，
  并将 list 权限纠正为 `authenticated`、写操作保留 `admin`。
- 清理前端对已退休 `coreApi` 的引用，主机选择只依赖当前 V8 React 状态；面板构建清理
  staging 目录后只复制当前引用资源，manifest 与嵌入资源哈希已复核一致。

| 验收项 | 结果 | 证据 |
| --- | --- | --- |
| Integration Gate | `PASS` | Go test/vet/build；前端 typecheck、69 项测试、生产构建、Panel build、assets check；Contract/Manifest/V8-only gate |
| Full Release Gate | `PASS` | 未缓存 Go test `56.33s`；`CGO_ENABLED=1 go test -race -p 1 ./... -count=1` `389.95s` |
| V8-only runtime | `PASS` | `go run ./cmd/v8onlygate`；旧 Agent、8444、V4/V6/V7/Legacy 运行时标记无发现 |
| 浏览器与远端真实业务 | `未执行/环境限制` | CUA 浏览器通道仍返回 `nodeRepl.fetch request failed`；192.168.64.125 保持 Legacy Test Host，未停止或覆盖旧 Python Agent |
| 生产部署 | `未执行` | 本轮只合并并推送代码，不部署生产 |

`main` 已推送到 `9d8a06f28dcf4b0f78e9381f32d8c132969b99f5`；
`feature/v8-secure-remote-connectivity` 已推送到 `84cdf9829d5a407dc23750bdacc3f0101dab29fd`，
用于 Panel outbound + Agent outbound → Relay 的后续实现。远端 `192.168.64.125`
不做任何修改。

## 2026-09-10 V8 WS GATE CLOSURE

合并后复审发现 Gateway 接管 `/ws/v8` 后必须显式注册浏览器的 agent、terminal 和
files 三类 WebSocket handler；已在 `internal/web/server.go` 完成路由接线，并分别由
`84cdf98`（secure remote 分支）和 `9d8a06f`（main）提交。旧 raw mux 注册已移除，
V8 WebSocket guard 继续负责升级、主机准入和浏览器/Agent 协议边界。

本次接线后的 Integration Gate 已重新执行并通过：Go test/vet/build，前端 typecheck、
69 项测试、生产构建、Panel build、assets check、Contract/Manifest/V8-only gate。随后
最终 Full Release Gate 也通过：未缓存 Go test `56.67s`、`CGO_ENABLED=1 go test -race
-p 1 ./... -count=1` `314.97s`，并完成同一轮前端、Contract、Manifest 与 V8-only 检查。
CUA 浏览器通道仍不可用，192.168.64.125 继续保持 Legacy Test Host，未执行远端切换或
生产部署。对当前可发布源码根目录执行定向敏感扫描，未发现真实 API key、私钥或长凭据
字面量；测试哨兵与文档历史值未纳入扫描结果。

# 关联验收报告

本轮 Secure Remote Connectivity 的实现、代码证据、真实环境限制和剩余验收条件统一记录在 [V8 Secure Remote Connectivity 验收与安全审查](v8-secure-remote-connectivity-acceptance.md)。
