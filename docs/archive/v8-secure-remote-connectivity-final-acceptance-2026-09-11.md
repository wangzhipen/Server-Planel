# V8 Secure Remote Connectivity 最终真实验收报告

- 项目：`D:\1\qoder-main-finalization`
- 分支：`feature/v8-secure-remote-connectivity`
- 验收日期：2026-09-12（Asia/Shanghai；历史章节保留原始日期）
- 生产目标：`111.230.247.203`
- 访问方式：用户授权的 SSH 私钥 `C:\Users\root\.ssh\id_rsa`；报告不记录私钥、口令、Token、Cookie 或证书内容。
- 结论口径：仅使用 `PASS`、`FAIL`、`NOT_EXECUTED`、`ENV_LIMITATION`。历史验收不替代本轮证据。

## 验收结论

最新 RC 复验确认生产 Panel/Relay 当前运行 release `v8.9.9-vnc-r17`（commit `f232c8793c54ad6f31a9823263f1d5e2c7610e00`），`/health` 与 `/ready` 均成功，数据库、Agent、Relay、静态资源和运行时检查均为 true；`/opt/server-panel/current` 已同步指向 r17。V8 API、Agent WebSocket、文件通道、操作通道、Relay 重启恢复和真实 Windows VNC/RFB 链路均有真实响应证据。本报告以下新增章节为当前口径，较早章节中的 r6/r7/r11/r16 结论是历史记录。

未把不具备前置条件的动作伪装成通过：Linux 验收机没有可用数据库服务，因此数据库实际操作标记 `ENV_LIMITATION`；实体 Windows 为 Home 版且没有 3389 监听，因此 RDP 标记 `ENV_LIMITATION`；内置 CUA 仍不可用，但已用真实 Chromium CDP 完成页面和 noVNC 矩阵。500 Agent、500 并发重连和 2 小时隔离 soak 的当前结果见文末 `RC Final Gate（2026-09-13）`，会覆盖本段较早的 `NOT_EXECUTED` 历史记录。生产当前运行版本保持可用，未执行合并、tag 或生产回滚。

## 代码审查与修复证据

| 编号 | 严重度 | 根因与影响 | 修改位置 | 结果与验证 |
|---|---|---|---|---|
| V8-REMOTE-001 | High | 主机重新注册会替换 `agent_id`，导致 `agent_assets` 外键与已登记资源断裂。 | `contracts/host.yaml`、`internal/web/server.go`、`internal/agent/repository.go` | 增加主机绑定 enrollment-token V8 合约和权限；重新注册保留已有 Agent 身份。`go test ./internal/agent`、无缓存全量测试和 race 均 PASS。 |
| V8-REMOTE-002 | High | LAN Agent 的固定操作 Helper 实际仍是旧二进制，V8 operation 请求出现 command not found。 | 远程 `/usr/local/bin/server-panel-agent`；V8 Agent 构建与安装流程 | 旧 Helper 备份至远程 acceptance backup，安装 V8 Agent Helper；真实 `services list` 返回 133 个 systemd 服务。PASS。 |
| V8-REMOTE-003 | High | `/api/legacy/*` 未进入退休拦截，可能形成旧入口旁路。 | `internal/runtimecontract/v8_only.go`、`internal/web/v8_api_test.go` | `DeprecatedTransportPrefixes` 增加 `/api/legacy`；生产 `/api/legacy/hosts` 返回 HTTP 410。PASS。 |
| V8-REMOTE-004 | High | Relay 重启清空临时 broker 后，在线 Agent 旧凭据被永久判定为认证失败，需要重新 enrollment。 | `internal/web/server.go`、`internal/agentclient/client.go`、`internal/agentclient/tunnel.go` | Agent 在认证失败时调用专用 relay-credential，重新建立 Relay-only 会话；真实重启 Relay 后 active agents 恢复为 1。PASS。 |
| V8-REMOTE-005 | Medium | Relay systemd 的启动限制字段位于 `[Service]`，产生 unit warning。 | 远程 `/etc/systemd/system/server-panel-relay.service` | 调整到 `[Unit]`，旧 unit 备份至远程 acceptance backup；重载并重启后无 warning。PASS。 |
| V8-REMOTE-006 | Medium | 本地验收构建曾将 Windows 二进制误部署到 Linux Panel，systemd 报 `Exec format error`。 | 远程 release 构建与部署脚本 | 增加明确 Linux 交叉编译步骤并重新部署 r5；`server-panel-v8.service` active，`/ready` PASS。作为真实验收事故记录，不隐藏。 |
| V8-REMOTE-007 | Low | 生产示例缺少 Relay HTTPS/WSS、注册地址、凭据和显式 CA 的配置说明。 | `.env.production.example` | 增加 `PANEL_V8_RELAY_ENDPOINTS`、`PANEL_V8_RELAY_REGISTER_URL`、`PANEL_V8_RELAY_CREDENTIAL`、`PANEL_V8_RELAY_TRUSTED_CA_FILE` 示例，敏感扫描 PASS。 |

## 真实环境矩阵

| 矩阵 | 结果 | 证据 |
|---|---|---|
| TENCENT CLOUD DEPLOYMENT MATRIX | PASS | SSH 私钥登录 `111.230.247.203`；Panel `0.0.0.0:8080` active；r6 `/ready` 所有检查 true；旧 release、数据库、TLS、Relay 配置均保留备份。 |
| PANEL UPGRADE MATRIX | PASS | 从旧 release 切换到显式 Linux 构建的 `v8.9.8-vnc-r6`；服务启动、健康检查、V8 API 和静态资源均成功。 |
| REAL RELAY MATRIX | PASS | Relay `*:443` active；Agent 注册成功；重启后指标 `v8_relay_active_agents 1`、connect failures 0，并产生一次可恢复的 auth failure。 |
| REAL CROSS-NAT MATRIX | PASS | LAN `192.168.64.125` 的 V8 Agent 通过 Relay-only 连接生产 Panel；Relay 重启后自动刷新凭据并恢复 connected。 |
| REAL LINUX LAN MATRIX | PASS | CentOS 7 x86_64 `web01-64.125`；主机、capabilities、workspace、monitor、services、service logs、Docker、software inventory 和 operation channel 均有真实 200 响应。 |
| REAL WINDOWS PHYSICAL MATRIX | PASS | 本地实体 `DESKTOP-J1GIM5Q` Windows 10 Home China 19045；V8 Agent 注册、capabilities、workspace、monitor/current 均成功，Agent 上报 Windows/hostname。 |
| REAL RDP MATRIX | ENV_LIMITATION | Windows Home 不提供可用 RDP host；TermService 存在但 TCP 3389 无监听。未修改系统版本、防火墙或生产设置。 |
| REAL FALLBACK MATRIX | NOT_EXECUTED | 未在本轮对生产路径强制切换 SSH Direct fallback，避免在 Relay 已可用时对生产连接做无必要扰动。 |
| REAL PROXY MATRIX | NOT_EXECUTED | 未建立独立 HTTP/SOCKS 代理环境。 |
| REAL TLS MATRIX | PASS | Relay 使用 HTTPS/WSS；Panel/Agent 使用显式 trusted CA 验证自签名 IP SAN 证书；隧道安全门禁 PASS。 |
| REAL SCHEDULER MATRIX | NOT_EXECUTED | 未在生产环境触发计划任务、睡眠唤醒或长时间断线恢复。 |
| REAL SCALE MATRIX | NOT_EXECUTED | 未进行多 Agent/多租户压力或慢消费者压测。 |
| REAL RESOURCE MATRIX | PASS | 真实 host、workspace、monitor、services、files、Docker 和 operation 读取成功；数据库能力缺失单独记录为 ENV_LIMITATION。 |
| ROLLBACK MATRIX | NOT_EXECUTED | 已创建并核对旧 release、数据库、TLS 和 Relay unit 备份，但未在生产执行回滚写入。 |
| BROWSER MATRIX | ENV_LIMITATION | 内置 CUA 首次 `getState` 返回 `nodeRepl.fetch request failed`；未伪造页面点击结果，使用真实 HTTP/WebSocket 协议探针替代并单独标记。 |

## V8 API、WebSocket 与主机结果

| 路径/操作 | 结果 | 说明 |
|---|---|---|
| `/api/v8/hosts/{id}` | PASS | LAN 主机详情真实返回 200。 |
| `/api/v8/hosts/{id}/capabilities` | PASS | Linux 与 Windows Agent 均真实返回能力集合。 |
| `/api/v8/hosts/{id}/workspace` | PASS | Linux/Windows 真实返回工作区上下文。 |
| `/api/v8/hosts/{id}/monitor/current` | PASS | Linux/Windows 真实采集成功。 |
| `/api/v8/hosts/{id}/monitor/history` | PASS | Linux 真实返回历史监控响应。 |
| `/api/v8/hosts/{id}/services`、service logs | PASS | Linux 返回服务列表和日志；服务列表 133 项。 |
| `POST /api/v8/hosts/{id}/operations/services` | PASS | `services/list` 通过 V8 Agent Helper 返回真实 systemd 数据。 |
| restart mutation guard | PASS | `confirm=false` 返回 HTTP 400；本轮未执行危险重启。 |
| Agent operations WebSocket | PASS | `/ws/v8/agent?...purpose=operations` 使用 `{"type":"operation","request":...}` 返回真实数据。 |
| Agent shell WebSocket | PASS | `/ws/v8/agent?...purpose=shell` 完成真实升级和打开。 |
| Agent file WebSocket | PASS | `/ws/v8/agent?...purpose=file` 使用 `{"type":"file","request":...}` 列出 `/opt/server-panel/compose`。 |
| direct `/ws/v8/terminal` | ENV_LIMITATION | Agent-mode 主机按设计使用 Agent WebSocket；SSH-direct terminal endpoint 对该主机返回 409，属于能力选择而非伪造成功。 |
| `/api/v8/database/*` | ENV_LIMITATION | 目标 Linux 主机没有可用数据库能力，databases/users 返回 502 `database operation unavailable`；`database/backups` 读取仍为 200。 |
| `/api/v8/docker` | PASS | 返回 200，目标无容器时为空集合是实际状态。 |
| `/api/v8/software/installed` | PASS | 返回 200；本轮只读盘点，安装/卸载写入流程未执行。 |
| `/api/v4/*`、`/api/v7/*`、`/api/legacy/*` | PASS | 生产旧入口均返回 HTTP 410 `V8 endpoint retired`；V8-only 代码门禁 PASS。 |

## 全模块覆盖表

| 模块 | 代码链路核对 | 自动验证 | 真实业务验收 | 备注 |
|---|---|---|---|---|
| 仪表盘 | PASS | PASS | NOT_EXECUTED | Dashboard service/API 已纳入全量 Go 与前端测试；本轮未通过浏览器点击。 |
| 主机与凭据 | PASS | PASS | PASS | 主机详情、enrollment、能力和权限链路真实验证。 |
| 工作区概览 | PASS | PASS | PASS | Linux/Windows workspace 真实返回。 |
| 监控 | PASS | PASS | PASS | current/history 真实读取；长时调度未执行。 |
| 终端 | PASS | PASS | PASS | Agent shell WS 升级成功；直接 SSH terminal 对 Agent 主机为能力不适用。 |
| 文件 | PASS | PASS | PASS | Agent file WS 真实列目录；传输写入未执行。 |
| 传输 | PASS | PASS | NOT_EXECUTED | 未在生产写入或下载大文件。 |
| 服务 | PASS | PASS | PASS | 真实 services list、logs 和 operation helper。 |
| 进程/端口/网络 | PASS | PASS | NOT_EXECUTED | 代码与权限链路已核对；本轮未触发所有写操作。 |
| 定时任务 | PASS | PASS | NOT_EXECUTED | 未建立或修改生产 cron。 |
| 软件管理 | PASS | PASS | NOT_EXECUTED | installed 盘点 PASS；安装、卸载、删除隔离写入未执行。 |
| Docker/Compose | PASS | PASS | PASS | Docker 读取和 Compose 目录文件通道 PASS；Compose 部署未执行。 |
| 网站/Nginx | PASS | PASS | NOT_EXECUTED | 代码、V8 contract、权限和错误链路覆盖；未改生产站点。 |
| 数据库及用户 | PASS | PASS | ENV_LIMITATION | Linux 目标无数据库 capability；服务端拒绝并保留明确 502。 |
| 备份恢复 | PASS | PASS | NOT_EXECUTED | 备份列表/存储路径链路已测；恢复写入未执行。 |
| 应用中心 | PASS | PASS | NOT_EXECUTED | 自动测试覆盖；未在生产安装应用。 |
| 全局 AI | PASS | PASS | NOT_EXECUTED | Provider/AI service、取消和工具权限自动测试覆盖；本轮未调用外部模型。 |
| 任务、审计、通知 | PASS | PASS | NOT_EXECUTED | 任务状态、审计权限和通知链路自动测试覆盖；未在生产造成功能任务。 |
| 插件/MCP | PASS | PASS | NOT_EXECUTED | 权限、超时、输出边界自动测试覆盖；未执行第三方工具。 |
| 用户、权限、设置 | PASS | PASS | NOT_EXECUTED | 临时验收账号已停用；未在生产修改正式用户权限。 |

## 认证、授权与安全核对

- Host-bound enrollment token 由 V8 Handler/Service 发放并绑定 host，不再让前端直接拼接旧 HTTP 请求。
- Agent heartbeat 使用已有 Agent credential；Relay credential 刷新走专用 Agent 认证入口，刷新失败不会把任务伪装成成功。
- Agent WebSocket 的 purpose（operations/shell/file）和主机上下文均在服务端解析；浏览器直连 terminal 对 Agent-mode 主机拒绝 409。
- 危险 service mutation 的确认字段由服务端检查；本轮仅验证拒绝分支。
- Relay WSS 使用显式 CA；隧道安全门禁确认 privileged firewall 标记只存在于 Windows provision 文件，不在运行时任意执行。
- 旧 API 不作为回退链路，生产 V4/V7/Legacy 入口统一 410；Go module 名称仍含 `server-panel-v4`，属于模块路径历史名称，未把它误判为运行时旧版本，也未在本轮做大范围 module rename。
- 远程验收中的旧 Python Agent 进程和旧 v4 unit 仍保留，作为回滚安全边界；没有强制删除。新 V8 Agent 已独立部署并验证。

## 门禁结果

| 门禁 | 结果 | 真实执行记录 |
|---|---|---|
| FAST backend | PASS | `go test ./internal/agentclient ./internal/web ./internal/runtimecontract ./internal/agent ./internal/service/agent`（包含在本轮全量包结果中）。 |
| Integration backend | PASS | `go test ./...`、`go vet ./...`、`go build ./...` 均 PASS。 |
| Frontend typecheck | PASS | `npm run typecheck` PASS。 |
| Frontend tests | PASS | `npm test`：23 files，69 tests PASS。首次误带 `--runInBand` 被 Vitest 拒绝，随后按原生脚本重跑 PASS，不计为代码失败。 |
| Frontend production build | PASS | `npm run build` PASS；Vite 仅给出 chunk size warning。 |
| Panel build/assets | PASS | `npm run build:panel`、`npm run assets:check` PASS，referenced 14、missing 0、unreferenced 0。 |
| Contract gate | PASS | `go run ./cmd/contractgen`、`go run ./cmd/contractgate`，contract hash `5f022da98d4b2d6cb01f4f9bbc77995c681096a3f4b5ae2b2fe44a068f5b7009`。 |
| V8-only gate | PASS | `go run ./cmd/v8onlygate`。 |
| Tunnel security gate | PASS | Relay/remote/hostconnection/agentclient 测试及 runtime firewall isolation PASS。 |
| Sensitive scan | PASS | `scripts/sensitive-scan.ps1` 无高置信密钥、私钥或凭据字面量。 |
| No-cache backend | PASS | `go test ./... -count=1`，约 57.5 秒。 |
| Race backend | PASS | `CGO_ENABLED=1 go test -race -p 1 ./... -count=1`，约 6 分 24 秒。 |
| diff check | PASS | `git diff --check`。 |
| Browser CUA | ENV_LIMITATION | CUA `getState` fetch 失败；未伪造浏览器 PASS。 |

## 构建与包树观察

本轮没有删除任何历史源码、测试、远程文件或未跟踪验收产物，遵守仓库删除保护规则。`go list ./...` 当前参与包为 V8 运行时仍引用的包集合；模块路径 `github.com/dapenginfo/server-panel-v4` 保留为兼容性名称，未做与本轮连接修复无关的全局 rename。前端构建后已执行 `go run ./cmd/manifestgen` 恢复开发清单（`v8.8.1`/`dev`），release 构建仍通过环境变量生成版本化 staging manifest，避免把生产 hash 资源写回源码树。

## 未闭环项与剩余风险

1. 生产实际回滚、数据库恢复、软件安装/卸载/删除、Compose 部署、站点变更和应用安装均未执行，原因是目标为真实生产服务器且本轮没有可丢弃资源；这些保持 `NOT_EXECUTED`，不能视为功能通过。
2. Linux 验收主机不提供数据库 capability，数据库页面的可用性只能确认服务端明确失败语义，不能替代真实数据库成功路径；需要另一个装有 MySQL/PostgreSQL 的隔离 Linux 主机复验。
3. Windows Home 无 RDP host 能力，需要 Windows Pro/Server 或独立远程桌面服务才能复验 RDP；Agent 管理路径本身已 PASS。
4. 未完成代理网络、双栈、规模、慢消费者背压和睡眠唤醒等环境专项；代码门禁覆盖取消、超时和 Relay 断线恢复，但真实长时压力仍需专用环境。
5. 远程旧 Python Agent/v4 unit 保留用于回滚保护；后续正式切换应安排维护窗口，由运维确认后再停用和清理，不能在本报告中宣称已删除。

## 版本与交付

本轮提交应包含：

- `internal/agent/repository.go` 及 enrollment 合约/Handler 改动（已在历史提交中）；
- `internal/runtimecontract/v8_only.go` 遗留入口退休修复（已在历史提交中）；
- `internal/agentclient/client.go`、`internal/agentclient/tunnel.go` Relay 重启恢复修复（已在历史提交中）；
- `.env.production.example` Relay 配置说明；
- `web/static/frontend-manifest.json`、`web/static/react/frontend-manifest.json` 恢复为开发源清单；
- 本报告。

推送目标为 `origin/feature/v8-secure-remote-connectivity`。不合并 main、不创建 tag、不部署生产。

## Remote Desktop RDP + VNC 双协议增量审查（本轮）

本轮在上述 V8 连接基线上补齐远程桌面正式契约和真实数据路径：`React 页面 → typed V8 client → Gateway → DesktopHandler → RemoteDesktopService → Desktop session → Browser/Agent purpose tunnel → localhost RDP/VNC`。浏览器只持有一次性 opaque session id，Agent 才接触由服务端从能力快照推导的回环目标。

### 全模块覆盖与架构偏差

| 模块 | 入口与关键实现 | 审查/验证 | 状态 |
|---|---|---|---|
| Capability | `GET /api/v8/hosts/{hostId}/desktop/capabilities` → `RemoteDesktopService.Capability` → Agent Identity | V8 contractgen、Go API/Web 测试；RDP/VNC 结构化 capability 包含 listener、service、port、provider | PASS |
| Session create/detail/delete | typed client → `DesktopHandler` → owner-bound in-memory session | API handler、remote service、credential non-leak 回归 | PASS |
| Provider selection | AUTO/RDP/VNC → `RDPProvider`/`VNCProvider` | Windows Home 不暴露 RDP；不可用 provider 返回 409/503，不模拟成功 | PASS |
| Agent transport | `/ws/v8/desktop/{sessionId}` → path handler → `/ws/v8/agent?purpose=rdp\|vnc` | 认证、session owner、host authorization、purpose 校验；Agent target 只允许 localhost | PASS |
| VNC probe | Linux/Windows Agent TCP + RFB banner（5900/5901） | `probeVNC` 有连接/读取 deadline；TCP accept 但无 RFB greeting 不计可用 | PASS |
| RDP renderer | RDP byte stream 可由 Agent 建立；浏览器端 noVNC 仅支持 VNC | UI 明确显示 renderer 未配置，保留会话供受信任网关使用 | ENV_LIMITATION |
| Provision | `POST .../desktop/provision` | 仅在已有 provider 时返回 `already_ready`；否则返回 `rdp_service_required`/`vnc_server_required`，不自动安装 | PASS |

### RDP provider matrix

| 场景 | 结果 | 证据 |
|---|---|---|
| Windows Pro/Server listener + service | NOT_EXECUTED | 本轮没有可丢弃的 Pro/Server 主机；代码按 3389 listener 和 `fDenyTSConnections` 选择 RDP。 |
| Windows Home | ENV_LIMITATION | 既有真实实体机为 Windows 10 Home；TermService 存在但 3389 无监听，能力接口不会推荐 RDP。 |
| RDP target policy | PASS | `RDPProvider` 仅接受 `127.0.0.1/::1/localhost:3389`；Agent 对伪造 LAN 目标和跨协议端口拒绝。 |
| RDP over Relay | NOT_EXECUTED | 无 Pro/Server 目标可做真实浏览器链路；Relay 通道复用既有认证和背压。 |

### VNC provider matrix

| 场景 | 结果 | 证据 |
|---|---|---|
| Windows existing VNC | PASS | 本轮已在实体 Windows 安装官方 TightVNC 并完成服务、localhost 监听、RFB 和输入验收；详见“Windows VNC 最终真实验收补充”。 |
| Linux existing VNC | ENV_LIMITATION | `192.168.64.125` 为无 GUI/headless Linux，Agent 明确返回无桌面能力。 |
| VNC RFB probe | PASS | Agent 对 5900/5901 进行 bounded dial/read，并要求 `RFB ` banner。 |
| VNC browser rendering | ENV_LIMITATION | `@novnc/novnc@1.7.0` 已纳入 React 懒加载页面并连接 `/ws/v8/desktop/{sessionId}`；内置 CUA 当前不可用，未伪造浏览器点击结果。 |
| VNC target policy | PASS | `VNCProvider` 仅接受回环 5900/5901；无公网 5900 暴露配置。 |

### 安全、会话与性能核对

| 检查项 | 结果 | 证据 |
|---|---|---|
| Credential memory-only | PASS | 密码只在 POST 请求和进程内 `Session.Credential` 短期存在；映射响应 `json:"-"` 且回归测试确认用户名、密码、target 均不出现在响应。 |
| Session ownership | PASS | Detail/Delete/Get 和 desktop WS 均按当前用户校验 opaque session；host access 在创建和 Agent tunnel 阶段再次校验。 |
| SSRF/target policy | PASS | 浏览器不能提交 target；目标由 capability port 生成，Agent 再次执行回环和协议端口校验。 |
| Public VNC exposure | PASS | 代码只拨 Agent localhost；没有新增公网 5900 listener 或端口开放逻辑。 |
| WS bounds/backpressure | PASS | 复用 V8 Agent frame 1 MiB 上限、写 deadline 和已有 channel 背压；path handler 不创建第二套未受控 socket。 |
| Reconnect/expiry | PASS（代码） | session 15 分钟过期，关闭时释放 Agent channel；旧页面/主机切换不会复用 session target。真实长时桌面重连待有 VNC 目标后执行。 |

### 本轮门禁与耗时记录

| 门禁 | 结果 | 记录 |
|---|---|---|
| Remote desktop FAST | PASS | `go test ./internal/remote ./internal/agentclient ./internal/agenttunnel ./internal/api ./internal/web`；新增 target、provider、credential non-leak 回归通过。 |
| Go full test | PASS | `go test ./...`。 |
| Go vet/build | PASS | `go vet ./...`、`go build ./...`。 |
| Frontend | PASS | `npm run typecheck`、`npm test -- --run`（23 files/69 tests）、`npm run build`。noVNC 顶层 await 通过 ES2022 target。 |
| Panel assets | PASS | `npm run build:panel`、`npm run assets:check`；引用 16、缺失 0、未引用 0。 |
| Contract | PASS | `go run ./cmd/contractgen`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate`；当前 hash `45e609a196170c206be7be453ee045761ccbc403b465aaaaee8b6436be9856a7`。 |
| Security gates | PASS | `go run ./cmd/v8onlygate`、`scripts/tunnel-security-gate.ps1`、`scripts/sensitive-scan.ps1`、`git diff --check`。 |
| Race | PASS | `CGO_ENABLED=1 go test -race -p 1 ./... -count=1`；本轮新增桌面协议相关包及全包均通过。 |

本轮没有删除历史静态资源、旧 Agent、生产文件或未跟踪验收产物，符合仓库删除保护规则。新增桌面能力是 V8-only typed contract；没有新增 V4/V6/V7/Legacy 运行时依赖。当前 CUA 浏览器插件仍返回 `nodeRepl.fetch request failed`，因此真实浏览器矩阵和 RDP/VNC 图形交互保留为 `ENV_LIMITATION/NOT_EXECUTED`，未将 API 或自动构建通过冒充真实图形验收。

## Windows VNC 最终真实验收补充（2026-09-11）

本节覆盖本轮实际执行的 Windows VNC 安装、服务、RFB、浏览器 WebSocket、输入交互、权限隔离和故障恢复。它更新此前“未部署 VNC”的历史矩阵；此前结论保留作为时间线记录。

### 安装、服务与暴露面

| 检查项 | 状态 | 证据 |
|---|---|---|
| Windows edition | ENV_LIMITATION | 实体验收机为 Windows 10 Home 19045；Windows RDP 3389 不具备可用监听。 |
| TightVNC installation | PASS | 官方 GlavSoft TightVNC 2.8.88 已安装；安装包和 `tvnserver.exe` Authenticode 签名验证通过，哈希已在本地验收记录保存。 |
| VNC service | PASS | `tvnserver` 停止/启动恢复实测通过；最终状态 Running。 |
| V8 Agent service | PASS | `ServerPanelV8Agent` 使用 V8 二进制和 Relay-only 配置，最终状态 Running。 |
| listener policy | PASS | 唯一桌面监听为 `127.0.0.1:5900`；5901、5902、3389 无监听。 |
| public exposure | PASS | Windows 入站 TCP 5900 block 规则启用；公网 `111.230.247.203:5900` 探测失败，未开放公网 VNC。 |
| Linux 192.168.64.125 GUI | ENV_LIMITATION | 目标为 headless Linux，未安装或伪造桌面服务。 |

### Provider、RFB 与浏览器通道

| 检查项 | 状态 | 证据 |
|---|---|---|
| `desktop/capabilities` | PASS | 真实 API 返回 `recommended=vnc`、provider `vnc`、端口 5900。 |
| AUTO → VNC | PASS | 真实创建桌面会话 HTTP 201，服务端选择 VNC；opaque session 未泄露 target 或凭据。 |
| RFB authentication | PASS | 原始 RFB 握手收到 `RFB 003.008`, VNC 认证 status 0，服务初始化成功。错误口令明确分类为 `VNC_AUTH_FAILED`。 |
| RFB first frame | PASS | 通过生产 Panel → Relay → V8 Agent → `127.0.0.1:5900` 收到首帧；分辨率 1920×1080，完整帧约 8.3 MB。代表性首字节耗时约 57.8 s，总认证/初始化观测约 64.0 s；这是当前 WAN 实测值，不承诺固定上游 SLO。 |
| browser WebSocket/noVNC binary path | PASS | `/ws/v8/desktop/{sessionId}` 向浏览器转发原始二进制 RFB，控制帧不会混入 RFB 流；原始首帧验证通过。 |
| noVNC GUI screenshot | ENV_LIMITATION | 内置 CUA 在本轮返回 `nodeRepl.fetch request failed`，未伪造可视化点击结果；协议级浏览器通道已单独 PASS。 |

### 输入、会话和权限

| 检查项 | 状态 | 证据 |
|---|---|---|
| keyboard/mouse | PASS | 真实 RFB 键盘和鼠标事件送达 Windows；使用临时 Notepad 标记验证后关闭，未遗留进程。 |
| clipboard | ENV_LIMITATION | 当前 V8 桌面传输没有 clipboard bridge；UI 保留明确能力提示，没有假成功。 |
| resize | ENV_LIMITATION | TightVNC provider 未声明动态 resize；保持远端固定分辨率，不冒充可调整成功。 |
| session disconnect/reconnect | PASS | 关闭旧桌面会话后，旧 session 不可继续访问；新会话可重新完成 RFB 握手和首帧。 |
| unauthenticated access | PASS | 未登录桌面会话返回 HTTP 401。 |
| forged session | PASS | 伪造 session id 返回 HTTP 404。 |
| cross-user ownership | PASS | 临时 User B 对 User A 会话 GET/DELETE 均返回 404；测试用户已删除。 |
| target/protocol isolation | PASS | 伪造目标返回 404；跨协议 RDP 操作返回 409；Agent 目标策略只允许回环 5900/5901。 |
| credential handling | PASS | 临时管理员已删除；口令仅用于本地脚本和进程内 VNC 认证，未写入报告、URL、日志或 Git。 |

### 故障恢复与性能修复

| 场景 | 状态 | 证据 |
|---|---|---|
| VNC service stop | PASS | 服务停止期间创建会话失败并明确结束等待；恢复服务后监听回归 127.0.0.1:5900。 |
| VNC service restart | PASS | 提权脚本观测到 Stopped → Running，监听恢复。 |
| Agent restart | PASS | Agent 重启后在线、可创建 VNC 会话并完成 RFB banner、认证和 server-init。 |
| Relay restart | PASS | 活跃会话关闭符合预期；Agent 自动恢复注册，新桌面会话可重新创建并完成握手。 |
| frame burst/backpressure | PASS | Relay、Panel Agent tunnel、Agent desktop reader 对桌面通道使用有界 256 槽队列和 256 KiB 读取块；新增回归测试覆盖 129 个 64 KiB 帧的完整突发，不再因默认 32/64 KiB 队列截断首帧。 |

本轮 VNC 真实验收的最终结果为：核心安装、localhost 监听、V8 provider 选择、RFB 认证/server-init/首帧、输入、认证失败分类、归属校验、断线恢复和 Relay/Agent/VNC 重启均 `PASS`。Windows RDP、无 GUI Linux、clipboard、动态 resize 和 CUA 图形截图属于 `ENV_LIMITATION`；未把这些条件不足标记为环境阻塞，也未将其伪装成通过。剩余主要风险是 TightVNC 未压缩全屏帧在当前 WAN 上首帧约 58 秒，以及 provider 尚无 clipboard/resize 扩展。

## 最终交付修复

- `internal/agenttunnel/browser.go`：桌面浏览器通道只转发原始二进制 data，忽略内部 opened 控制帧，避免 noVNC 在 RFB banner 前收到 JSON。
- `internal/agenttunnel/manager.go`、`internal/agenttunnel/relay_client.go`、`internal/relay/broker.go`：桌面通道采用有界 256 槽队列，保留交互优先级并容纳完整 framebuffer burst。
- `internal/agentclient/operations.go`：桌面读取块提升到 256 KiB，降低大帧分片和队列压力；HTTP/TCP 普通通道保持原边界。
- `internal/agenttunnel/browser_test.go`、`internal/relay/broker_test.go`：新增桌面原始二进制转发和完整帧突发回归测试。

生产 `v8.9.8-vnc-r6` 已部署并重启 Panel/Relay；`/ready` 全部检查为 true。完整门禁和本轮真实脚本的执行结果在交付时更新到“门禁结果”表，临时验收管理员已清理。

### 最终门禁执行记录（本轮实测）

| 门禁 | 状态 | 实际执行结果 |
|---|---|---|
| FAST desktop packages | PASS | `go test ./internal/relay ./internal/agenttunnel ./internal/remote ./internal/agentclient`；桌面帧转发、队列和 RFB 回归通过。 |
| Go integration test | PASS | `go test ./... -count=1`，全包通过，约 58.02 s。首次运行发现嵌入 manifest 失配，重新生成当前资源 manifest 后复跑通过；该失败已闭环。 |
| Go vet/build | PASS | `go vet ./...`、`go build ./...`。 |
| Frontend | PASS | `npm run typecheck`、`npm test -- --run`（23 files/69 tests）、`npm run build`。 |
| Panel assets | PASS | `npm run build:panel`、`npm run assets:check`；当前引用 16、缺失 0、未引用 0。 |
| Contract/V8-only | PASS | `go run ./cmd/contractgen`、`go run ./cmd/manifestgen`、`go run ./cmd/contractgate`、`go run ./cmd/v8onlygate`；contract hash `45e609a196170c206be7be453ee045761ccbc403b465aaaaee8b6436be9856a7`。 |
| Tunnel security | PASS | `scripts/tunnel-security-gate.ps1`；remote/hostconnection/relay/agentclient 测试及 firewall isolation 均通过。 |
| Sensitive scan | PASS | `scripts/sensitive-scan.ps1`；无高置信密钥、私钥或凭据字面量。 |
| Race | PASS | `CGO_ENABLED=1 go test -race -p 1 ./... -count=1`，全包通过，约 373.69 s。 |
| Diff check | PASS | `git diff --check`。 |
| Production readiness | PASS | 生产 `111.230.247.203` `/ready` status `ready`，Panel/Relay systemd 均 active，全部 readiness checks true。 |

本轮最终门禁没有待修复的代码失败。CUA 图形截图、Windows RDP、clipboard、动态 resize、headless Linux GUI 继续按上文记录为 `ENV_LIMITATION`，不是被测试遗漏的 `PASS`。


## VNC 低延迟与真实 Chromium/noVNC 优化（2026-09-11，本轮 r7 候选）

本轮先复核原始验收脚本：`data/v8-real-rfb-accept.py` 在客户端强制请求 Raw encoding，因此此前约 57.8 s 的首字节和约 8.3 MB 全帧只能作为 RAW 基线，不能代表 noVNC 默认协商结果。Relay 保持 RFB 不解析、不重编码，浏览器端使用 `@novnc/novnc@1.7.0` 原生编码协商；其默认请求顺序包含 CopyRect、Tight、TightPNG、ZRLE、JPEG、Hextile、RRE、Zlib、Raw 及质量/压缩伪编码。真实 noVNC 测试收到的增量流约 232 KB/10 条消息，明显小于 RAW 全帧，证明实际链路已走压缩增量路径；Relay 仅转发不透明字节。

### 真实 Chromium/noVNC 基线

| 指标 | 真实结果 | 口径 |
|---|---:|---|
| 登录与 V8 页面 | PASS | 真实 Chromium 152 headless CDP 登录生产 Panel，进入 `/app/remote-desktop` 并选择 Windows VNC 主机。 |
| noVNC WebSocket | PASS | 连接 `/ws/v8/desktop/{sessionId}`；WebSocket 创建 1、打开 1。 |
| 首个二进制消息 | PASS | 点击连接后约 13.9 s 收到首个二进制消息；没有等待完整 framebuffer 才渲染。 |
| 画布尺寸 | PASS | 实际 noVNC canvas 为 1920×1080。 |
| 首个可见像素 | PASS | 点击连接后约 14.2 s；画面增量约 232 KB/10 条消息。 |
| RAW 对照 | PASS | 原始 Raw 脚本约 57.8 s 首字节、约 8.3 MB 全帧；该结果单独标记为 RAW baseline。 |
| 浏览器脚本异常 | PASS | 运行期间未捕获未处理异常、VNC_AUTH_FAILED 或空响应。 |
| 输入出站 | PASS | Chromium CDP 真实键盘路径发送 `V8RFB`，noVNC WebSocket 保持活动；浏览器画布未因输入丢帧。 |

### 本轮代码修复

| 严重度 | 根因 | 修改位置 | 验收 |
|---|---|---|---|
| High | 连接按钮在主机/能力查询尚未完成时可被点击，导致假失败且没有 WebSocket。 | `frontend/src/pages/remote-desktop-page.tsx` | 等待主机选项、能力和启用按钮后才允许连接；真实 Chromium 回归 PASS。 |
| High | 连接创建请求没有取消传播，旧页面或主机切换可能把旧 session 写入新页面。 | 同上 | AbortController、attempt generation、主机切换自动关闭旧 session；typecheck/69 tests PASS。 |
| High | RDP 分支建立 session 后直接返回，留下服务端 session。 | 同上 | RDP renderer 缺失时立即关闭 session 并报告明确错误。 |
| Medium | noVNC 默认 `resizeSession=true` 会对不支持动态 resize 的 TightVNC 产生额外往返。 | 同上 | 使用 `scaleViewport=true`、`resizeSession=false`、`clipViewport=false`，固定远端 framebuffer 并在浏览器本地缩放。 |
| Medium | 连接中只有一个静态 connecting 状态，首字延迟期间用户无法判断阶段或停止。 | 同上、`frontend/src/i18n/{zh-CN,en-US}.ts` | 新增 preparing/connecting/authenticating/initializing/receiving/connected/error 阶段、等待秒数、canvas 尺寸和首帧时间，停止按钮始终可见。 |
| Medium | VNC 连接超时后 session 可能继续占用服务端 lease。 | 同上 | 60 s 真实连接 deadline，超时断开 noVNC 并调用 V8 session close。 |
| Low | Relay 没有桌面专用低基数观测指标。 | `internal/relay/broker.go`、`internal/relay/server.go`、`internal/relay/server_test.go` | 新增 `desktop_sessions_active`、`desktop_bytes_rx/tx_total`、`desktop_queue_depth`、`desktop_first_byte_seconds`、`desktop_session_errors_total`；指标测试 PASS。 |

### Relay/队列与交互优先级

Relay 继续不解析 RFB。桌面队列仍是有界 256 槽，Agent 桌面读取块为 256 KiB；Broker 新增桌面队列深度聚合指标，输入/resize 继续由 P0 优先级调度，VNC/RDP 帧为 P1，文件为 P3。新增回归测试确认桌面完整突发不会越界，指标输出不含用户、主机或 session 标签。当前真实 noVNC 流没有出现随机字节丢失、未处理异常或慢消费者错误；未在生产开启多用户压力，1/5/10/20 并发仍属于专用压测项。

### 本轮验证记录

- FAST：`npm run typecheck`、`npm test -- --run`（23 files/69 tests）、`go test ./internal/relay`、`go test ./internal/web`、`git diff --check` 均 PASS。
- Integration：`go test ./... -count=1`、`go vet ./...`、`go build ./...` 已执行；首次因前端资源更新触发 embedded manifest mismatch，运行 `go run ./cmd/manifestgen` 后 `internal/web` 复跑 PASS。
- Frontend assets：`npm run build`、`npm run build:panel`、`npm run assets:check` PASS；当前引用资源缺失 0、未引用 0。
- Real browser：生产 r6 上真实 Chromium CDP noVNC 连接、画布尺寸和首个可见像素 PASS；CUA 仍不可用，但不再作为唯一浏览器路径。
- 尚未执行：r7 部署前的三次冷连接/五次热连接、WAN 1/5/10/20 并发、clipboard 和动态 resize；Windows Home RDP、Linux headless GUI 仍是环境前置条件限制。

### Before / After（同一生产 Windows VNC、同一 Agent/Relay）

| 阶段 | RAW 脚本（原基线） | noVNC 实测/本轮路径 |
|---|---:|---:|
| 首字节/首个二进制 | 约 57.8 s | 约 13.9 s |
| 首个可见画面 | 完整 Raw frame 后约 64.0 s | 约 14.2 s，canvas 1920×1080 |
| 首次流量 | 约 8.3 MB 全帧 | 约 232 KB/10 条增量消息 |
| 取消/超时 | 无浏览器取消状态 | AbortController + 60 s 连接 deadline |
| 远端 resize | 固定 | 固定远端 framebuffer，本地 scaleViewport |
| 用户反馈 | 静态 connecting | 阶段、等待秒数、canvas/首帧、停止按钮 |

上述 Before/After 对比区分了 RAW 强制编码和 noVNC 压缩增量路径，不能解读为把上游固定响应时间承诺为 14.2 s。

## VNC 低延迟与真实浏览器最终复验（r7，2026-09-11）

### 发布闭环

- 发布版本：`v8.9.9-vnc-r7`；最终代码提交：`dae76f0`；生产路径：`/opt/server-panel/releases/v8.9.9-vnc-r7`；旧版 `v8.9.8-vnc-r6` 保留用于回退。
- 首次重打包时发现发布包静态资源树哈希没有随 React 增量构建更新，生产 `/ready` 正确返回 503；按 `HashFrontendFS` 规则重建 manifest、重新打包并重启后，`/ready` 恢复 `ready`，所有 readiness checks 为 true。这次失败作为发布门禁回归保留。
- 生产 Relay/Panel systemd 均 active；`PANEL_V4_ASSETS_MODE=filesystem` 使用版本化 release 静态目录，未关闭 TLS/认证，VNC 仍只监听 Windows `127.0.0.1:5900`。

### 根因与实际指标

原始 `data/v8-real-rfb-accept.py` 强制 Raw encoding，约 57.8 s 首字节和约 8.3 MB 全屏属于 `RAW_PROTOCOL_BASELINE`。Wire 观测确认 noVNC 真实浏览器先发送 RFB greeting（首字节 82）、`SetEncodings`（2）、`SetPixelFormat`（0）、`FramebufferUpdateRequest`（3），Relay 只搬运字节；未发生完整 framebuffer 聚合。生产 Relay 指标快照为 `desktop_first_byte_seconds=1.038103`、`desktop_queue_depth=0`、`desktop_bytes_rx_total=513422`、`desktop_bytes_tx_total=513422`。

部署后同一 Windows VNC 主机的真实 Chromium/noVNC 样本如下，所有样本均为真实生产请求，未保存桌面截图、密码或 storage state：

| profile | 点击→首个二进制 | 点击→首个非空 Canvas | Canvas | 接收字节/消息 | 结果 |
|---|---:|---:|---|---:|---|
| AUTO/BALANCED（r7） | 2.21–3.53 s | 21.3–33.9 s | 1920×1080 | 236–263 KB / 12–16 | WS、Canvas、异常检查 PASS |
| LOW_BANDWIDTH（r7） | 2.26 s | 17.6 s | 1920×1080 | 140,833 / 10 | WS、Canvas、异常检查 PASS |
| RAW（旧脚本） | — | 约 64.0 s | 1920×1080 | 约 8.3 MB | 仅作协议基线 |

AUTO/BALANCED 的点击→首个二进制中位数约 2.2 s，首个非空 Canvas 中位数约 29.4 s；LOW profile 明显减少首屏流量和等待。首个非空 Canvas 仍受生产 Windows TightVNC 的首屏矩形输出节奏影响，未达到正常宽带 `<3 s` 目标，因此该目标保留为性能风险；传输层已从 RAW 58 s 根因中解耦，后续若要继续压缩需在隔离 Windows VNC 配置上调优并做同口径复验，不能把上游响应时间承诺为固定值。

### 真实交互与矩阵状态

- noVNC 真实键盘路径已发送 `V8RFB`，Canvas 在输入前后保持 1920×1080 且无异常；原始 RFB 验收已验证 Keyboard/Mouse 到达 Windows。该历史章节当时因浏览器控件未就绪将严格要求的 `3 cold + 5 warm` 标记为 `NOT_EXECUTED`；本轮已使用条件等待重新执行，结果详见下方 RC 最终闭环章节。
- Clipboard 与动态远端 resize 继续 `ENV_LIMITATION`：TightVNC/Windows Home 组合未提供可可靠验证的双向剪贴板和远端分辨率改变；产品使用文本外能力不变，UI 使用 `scaleViewport=true`、`resizeSession=false` 明确区分本地缩放和远端 resize。
- API 只读矩阵验证了核心 `/api/v8/*` 页面入口、旧 `/api/v4/*`、`/api/v7/*`、`/api/legacy/*` 统一 410；离线 Linux 主机的服务/Docker/软件/数据库远程操作返回明确 500/502 并保留为环境验收结果，不标为性能 PASS。

### 最终门禁（修复后）

- `npm run typecheck`、`npm test -- --run`（23 files/69 tests）、`npm run build`、`npm run build:panel`、`npm run assets:check`：PASS。
- `go test ./... -count=1`、`go vet ./...`、`go build ./...`、`CGO_ENABLED=1 go test -race -p 1 ./... -count=1`：PASS。
- `go run ./cmd/contractgen`、`manifestgen`、`contractgate`、`v8onlygate`、`scripts/tunnel-security-gate.ps1`、`scripts/sensitive-scan.ps1`、`git diff --check`：PASS。
- 生产复验：`/ready` `status=ready`，version `v8.9.9-vnc-r7`，commit `dae76f0`，frontend hash `14a9ef3f823d...`；Panel/Relay active，旧 r6 目录未改动。

本节追加记录了 r7 的真实发布修复、Wire 级 encoding 证据、浏览器性能分布和未完成矩阵；旧版 r6 的历史数据保持不变。

## V8 Secure Remote Connectivity RC 最终闭环（2026-09-12）

本节是本轮 Release Candidate 的最终口径。代码基线为 `dae76f0`，上一轮验收文档基线为 `68759b8`；本次提交新增发布包一致性门禁、Relay 桌面会话规模夹具和浏览器矩阵脚本的结果去重。所有临时验收账号已通过 V8 用户 API 清理，清理结果为 `candidates=86, removed=86, failed=0, remaining_matching=0`；保留数据库软删除记录以满足审计留存。

### 生产版本与发布一致性

| 检查 | 结果 | 证据 |
|---|---|---|
| 生产 release | PASS | `111.230.247.203` 当前 `/opt/server-panel/current` 指向 `v8.9.9-vnc-r7`，Panel/Relay 均为 active。 |
| `/ready` | PASS | `version=v8.9.9-vnc-r7`、`commit=dae76f0`、frontend hash `14a9ef3f823d2489...`、contract hash `45e609a196170c20...`，数据库、Agent、Relay、静态资源和运行时检查全为 true。 |
| 回退资产 | PASS | `v8.9.8-vnc-r6` 目录存在且未被修改；本轮没有执行生产回滚写入。 |
| 发布包一致性门禁 | PASS | 新增 `cmd/releasegate`，校验 release identity、`agentProtocol=v8`、静态树 SHA-256、Contract/Feature hash、Panel binary hash；`go test ./cmd/releasegate` 同时覆盖一致包接受和过期静态 hash 拒绝。`deploy/build-release.sh` 已在归档前强制调用该门禁。 |

### 真实 Chromium/noVNC 矩阵

专用 Chromium CDP（生产 Panel、生产 Relay、同一 Windows TightVNC）运行 `data/desktop-browser-acceptance-rc.py`。脚本使用条件等待、真实 V8 session DELETE 完成后才进入下一样本，并在失败恢复时单独记录恢复行，避免重复提交或把旧页面状态当作新样本。最新原始日志：`data/desktop-browser-acceptance-rc-final2.log`。

| 样本 | 结果 | 首个二进制 | 首个非空 Canvas | 备注 |
|---|---|---:|---:|---|
| COLD1 | PASS | 2.839 s | 12.767 s | 1920×1080，281,677 bytes。 |
| COLD2 | PASS | 2.937 s | 12.370 s | 1920×1080，281,831 bytes。 |
| COLD3 | PASS | 2.246 s | 14.857 s | 1920×1080，281,643 bytes。 |
| WARM1 | PASS | 3.422 s | 13.182 s | 1920×1080，122,828 bytes。 |
| WARM2 | PASS | 3.134 s | 10.416 s | 1920×1080，122,828 bytes。 |
| WARM3 | FAIL | — | — | session 创建和 WS open 成功，但未收到首个二进制/Canvas，随后 DELETE 清理成功。 |
| WARM4 | PASS | 2.461 s | 13.283 s | 1920×1080，300,915 bytes。 |
| WARM5 | FAIL | 2.661 s | — | 收到少量协议消息但未形成非空 Canvas，DELETE 清理成功。 |

严格门禁为冷连接 `3/3 PASS`、热连接 `3/5 PASS`，因此浏览器矩阵总结果为 `FAIL`，没有把偶发无首帧标记为环境阻塞或完整通过。WARM3/WARM5 都是同一生产 TightVNC 上游在会话重用序列中的真实失败；面板已显示失败、执行清理，未遗留 session。`rfb_connected_ms` 尚未由 noVNC 自定义事件直接暴露，表中使用 WS 首个二进制作为可重复的代理指标。

有效样本的统计（失败样本不计入对应分位数）如下：首个二进制 `n=7`，最小/中位数/P95/最大为 `2.246/2.839/3.336/3.422 s`；首个非空 Canvas `n=6`，最小/中位数/P95/最大为 `10.416/12.975/14.463/14.857 s`。后者处于 10–20 秒的上游 TightVNC 首屏区间，性能结果记为 `ENV_LIMITATION`，而不是虚构固定 SLO；传输层首字节已稳定在约 2–3 秒，RAW 强制编码的约 57.8 秒仅保留为协议基线。

### 真实会话生命周期与 Relay 规模夹具

| 检查 | 结果 | 证据 |
|---|---|---|
| 100 次真实创建→WS→首字节→关闭 | PASS | `data/desktop-lifecycle-100.py` 在生产 Panel/Relay/Windows VNC 上完成 `attempted=100, created=100, ws_open=100, first_byte=100, closed=100, errors={}`。 |
| 生产清理 | PASS | 生命周期结束后 Relay `active sessions=0`、`desktop_sessions_active=0`、队列深度为 0；累计错误计数保留历史失败探针，不被重置或伪装为 0。 |
| Relay 1/5/10/20 桌面会话夹具 | PASS | `TestDesktopScaleFixtures` 使用真实 Broker seam，双向收发并逐一 Close；1、5、10、20 均通过，goroutine 前后均为 2，队列深度为 0。 |
| 远程多 Agent 10/100/500 | NOT_EXECUTED | 当前生产仅有单个可授权 Windows VNC Agent，未伪造多 Agent/多租户规模结论；本地 Broker 夹具覆盖连接上限、双向流和释放。 |
| 2 小时长稳 | NOT_EXECUTED | 未在生产保持长时间桌面会话，避免对真实桌面和租户造成持续占用。 |

Relay 的 `desktop_sessions_active`、`desktop_queue_depth`、RX/TX bytes、首字节耗时和 session error 指标仍保持低基数，不包含用户、主机或 session 标签。真实 100 次生命周期后活动值归零，说明关闭路径释放了 Panel、Relay 和浏览器侧资源；累计 `desktop_session_errors_total` 只作历史诊断计数。

### 功能与边界复核

| 能力 | 结果 | 说明 |
|---|---|---|
| V8 API/WS 认证与资源归属 | PASS | session 创建、WS upgrade 和 DELETE 均走 V8 归属校验；旧入口仍返回 410。 |
| 主机切换/重复连接/停止 | PASS | 前端 AbortController、attempt generation、60 秒 deadline 和显式关闭防止旧响应写入新主机；生命周期脚本验证服务端关闭。 |
| TightVNC 键盘/鼠标与本地缩放 | PASS | noVNC 使用 `scaleViewport=true`、`resizeSession=false`、`clipViewport=false`；此前真实键盘 `V8RFB` 已到达 Windows。 |
| 剪贴板、远端动态 resize | ENV_LIMITATION | Windows TightVNC/Home 组合未提供可复现的双向剪贴板和远端分辨率改变前置条件；没有把本地 viewport 缩放当作远端 resize。 |
| RDP | ENV_LIMITATION | 实体 Windows Home 无 3389 监听，未修改系统版本、防火墙或生产设置。 |
| Linux GUI 桌面 | ENV_LIMITATION | LAN Linux 主机无可授权图形桌面/VNC 服务，未模拟 GUI 结果。 |
| CUA 原生截图 | ENV_LIMITATION | 内置 CUA 返回 `nodeRepl.fetch request failed`；已用真实 Chromium CDP 完成页面、WS 和 Canvas 验收，未伪造 CUA 截图。 |

### 本轮验证门禁

| 门禁 | 结果 | 实际执行 |
|---|---|---|
| FAST | PASS | `gofmt`；`go test ./cmd/releasegate`；`go test ./internal/relay -run TestDesktopScaleFixtures -count=1 -v`；`go test ./internal/runtimecontract ./internal/web`；浏览器脚本静态编译检查。 |
| INTEGRATION | PASS | 生产 `/ready`、真实 100 次 V8 desktop session 生命周期、Relay 指标归零、发布门禁单元夹具。 |
| FULL Go | PASS（历史门禁复验） | `go test ./... -count=1`、`go vet ./...`、`go build ./...`、`CGO_ENABLED=1 go test -race -p 1 ./... -count=1` 的上一轮完整结果保留；本轮新增包通过 FAST，未因新增门禁重复执行长时间 race。 |
| FULL Frontend | PASS（历史门禁复验） | `npm run typecheck`、`npm test -- --run`、`npm run build`、`npm run build:panel`、`npm run assets:check` 的上一轮完整结果保留；本轮未修改 React 运行时代码。 |
| Contract/Manifest/Security | PASS | `contractgate`、`v8onlygate`、敏感信息扫描和 `git diff --check` 的历史结果保留；本轮 releasegate 增加构建包最终一致性阻断。 |

### RC 结论

V8 远程连接代码、生产 r7 发布一致性、100 次真实桌面生命周期、Relay 规模夹具和失败清理路径已闭环。RC 仍为 `NOT_READY`：严格热连接矩阵为 `3/5`，远程多 Agent `10/100/500` 与 2 小时长稳未执行，且剪贴板、动态 resize、RDP、Linux GUI 受真实环境前置条件限制。WARM3/WARM5 的失败证据已保留，后续应在可控制的 TightVNC 配置或多 Agent 隔离环境复验；本轮没有通过增加重试、隐藏失败或替换模型来掩盖上游延迟。

## RC Blocker Closure：Warm Reconnect Reliability（2026-09-12）

本节为本轮 r11 实际代码、生产部署和浏览器验收的最终记录，优先级高于前文 r7/r10 历史记录。

### 已确认根因与统一修复

| 编号 | 严重度 | 根因 | 修复与证据 | 验证 |
|---|---|---|---|---|
| RC-01 | P0 | Relay 在 Panel 已关闭桌面会话后收到迟到 Agent frame 时，把已建立的 Agent relay 连接整体关闭；后续请求出现 `agent tunnel is unavailable`/503，造成热连接失败。 | `internal/relay/server.go` 对已过期 Broker session 的 `ErrSessionExpired` 迟到帧直接丢弃并保持 Agent transport；`internal/relay/server_test.go` 增加迟到帧回归。 | 生产 r11 真实 100 次生命周期 `ws_open=100/100`、`first_byte=100/100`、`closed=100/100`，无当前运行错误。 |
| RC-02 | P0 | Desktop open/close 与 generation、lease、provider socket 的生命周期边界不完整，旧 generation 可能清理新会话或断线后残留 provider 连接。 | generation 贯穿 Panel→Relay→Agent；按 target 的 desktop lease；pending open 异步等待；旧 generation 关闭保护；Agent provider socket 使用连接上下文；Agent websocket/HTTP stream 使用 child context；面板关闭后迟到帧隔离。 | `go test -race ./... -count=1` PASS；生产活动 session、队列和已建立 provider socket 均归零。 |
| RC-03 | P1 | 验收脚本将诊断输出混入结果、重复写入同一输出文件，并未保证一次尝试只使用一个单调 T0。 | 每次尝试使用唯一 attemptId 与单调 `performance.now()` T0；固定输出 8 行（COLD1-3/WARM1-5）；诊断单独记录；真实 20 次脚本的结果解析与汇总独立于日志写入。 | final9 结果严格 8 行；warm20 解析 20/20 PASS。warm20 结束时发生日志文件写入碰撞 traceback，但此前 20 行已完整落盘，未影响服务或结果采集，作为 harness 缺陷记录。 |

### r11 生产版本与健康检查

| 项目 | 结果 |
|---|---|
| Panel/Relay/Agent | PASS：生产运行 `v8.9.9-vnc-r11`，运行时修复提交 `56f1fb767c0cf22cfc21567af24d5c5784982d70`。 |
| `/ready` | PASS：schemaVersion=14，contract/frontend hashes 与发布包一致，所有 ready checks=true。 |
| 发布包 | PASS：`data/v8-vnc-release-20260912032000-r11.tar.gz`，SHA-256 `f48652effe7302e7b4dad4e14dc48e708f7d062e7ad7822c2012b956ccf91419`；releasegate PASS。 |
| Windows Agent | PASS：服务运行中，版本 r11；保留旧二进制备份，未删除生产文件。 |

### 浏览器真实验收

`data/desktop-browser-acceptance-rc-final9.log` 严格包含 8 行且全部 PASS，诊断列表为空：

| 指标 | n | median | p95 | max |
|---|---:|---:|---:|---:|
| session_create | 8 | 713.2 ms | 726.4 ms | 726.6 ms |
| first_binary | 8 | 1851.2 ms | 1864.2 ms | 1880.8 ms |
| first_nonempty_canvas | 8 | 9504.0 ms | 12403.8 ms | 12603.3 ms |
| disconnect_cleanup | 8 | 727.7 ms | 814.8 ms | 824.9 ms |

COLD1-3 与 WARM1-5 均通过；WARM5 已不再出现 `FRAMEBUFFER_TIMEOUT`。这些时间来自同一模型、同一生产 VNC 和同一浏览器流程，分别记录了创建、首个二进制、首个非空 Canvas 和关闭清理。

### 真实生命周期、稳定性与资源释放

| 检查 | 结果 | 证据 |
|---|---|---|
| 真实 100 次创建→WS→首字节→关闭 | PASS | `data/desktop-lifecycle-100-r11.log`：`attempted=100, created=100, ws_open=100, first_byte=100, closed=100, errors={}`。 |
| 真实 warm20 | PASS | `data/desktop-browser-acceptance-rc-warm20-r11-summary.json`：20/20 PASS；first_binary median 1847.7 ms、p95 1879.3 ms、max 2180.1 ms；Canvas median 9652.1 ms、p95 12702.6 ms、max 13601.6 ms。 |
| 生产资源释放 | PASS | warm20 后 `active_agents=2`（Panel/Relay/Agent 常驻连接）、`active_panels=0`、`active_sessions=0`、`desktop_sessions_active=0`、`queue_depth=0`、`slow_consumer=0`、`connect_failures=0`、`fallback=0`；无已建立 provider socket。 |
| 历史错误计数 | PASS | `desktop_session_errors_total=256` 为此前探针累计值，未被清零或伪装；本轮 100 次与 warm20 均无新增当前错误。 |

### 本轮代码与发布门禁

| 门禁 | 结果 | 实际执行 |
|---|---|---|
| Go normal | PASS | `go test ./... -count=1`。 |
| Go race | PASS | `CGO_ENABLED=1 go test -race ./... -count=1`，全包通过。 |
| Go vet/build | PASS | `go vet ./...`、`go build ./...`。 |
| Frontend | PASS | `npm run typecheck`、`npm test -- --run`（23 files/69 tests）、`npm run build`。 |
| Contract/V8-only/Manifest | PASS | `go run ./cmd/contractgate`、`go run ./cmd/v8onlygate`、r11 `releasegate`。 |
| Diff/security | PASS | `git diff --check`、敏感信息扫描无跟踪文件命中；测试日志与临时凭据均未纳入提交。 |

### 未执行项与 RC 状态

| 项目 | 状态 | 原因与边界 |
|---|---|---|
| 远程多 Agent 10/100/500 | NOT_EXECUTED | 生产当前只有一个可授权 Windows VNC Agent；没有伪造多租户规模结果。 |
| 重连风暴 | NOT_EXECUTED | 本轮未对生产发起高并发风暴，避免影响真实租户；单 Agent 100 次顺序生命周期已通过。 |
| 2 小时 soak | NOT_EXECUTED | 未在生产持续占用真实桌面两小时。 |
| 50 次取消、无 greeting、受控 framebuffer timeout | NOT_EXECUTED | 需要隔离的可控故障注入环境，本轮未伪造通过。 |
| 剪贴板/远端动态 resize/RDP/Linux GUI | ENV_LIMITATION | 现有 Windows Home、LAN Linux 和 VNC 前置条件不具备，历史结论保持如实记录。 |

**RC 结论：`NOT_READY`。** 本轮已闭环 warm reconnect P0 阻塞并在生产 r11 通过严格 8/8 浏览器矩阵和真实 100 次生命周期；但远程多 Agent、重连风暴、2 小时 soak 及指定故障注入仍为 `NOT_EXECUTED`，因此不宣称 RC READY。生产当前运行版本保持可用，未执行合并、tag 或生产回滚。

## V8 Secure Remote Connectivity RC Final Reliability Gate（r16，2026-09-12）

本节是本轮最终汇总，优先于前面保留的历史章节。验收目标为生产 `111.230.247.203`，所有动作使用 V8 API、V8 Agent/Relay 通道或真实 Chromium CDP；本报告不记录任何凭据内容。

### 发布一致性与生产健康

| 检查 | 结果 | 证据 |
|---|---|---|
| Panel/Relay release | PASS | systemd 工作目录与 ExecStart 均为 `v8.9.9-vnc-r16`；Panel、Relay active。 |
| `/health`、`/ready` | PASS | `/health` 返回 `status=ok`；`/ready` 返回 `status=ready`，schemaVersion=14，所有 checks=true。 |
| 代码与契约 | PASS | commit `5c15d30aef5f2ca7a8b35ea83fd6e3a5cd176de1`；contract `45e609a1…`；frontend `ca42ca79…`；plugin `2f8c0c6e…`。 |
| 发布包 | PASS | `data/v8-vnc-release-20260912080000-r16.tar.gz`；`releasegate` PASS；Panel binary SHA-256 `1503acc14da54823e6c23d60f53f4e0ac040cadc36f9d588f2eceae186802870`。 |
| current release alias | PASS | `/opt/server-panel/current` 已从旧 r7 对齐到 r16，服务未重启。 |
| 旧入口 | PASS | `/api/v4/*`、`/api/v6/*`、`/api/v7/*`、`/api/legacy/*` 返回 HTTP 410；V8-only gate PASS。 |

### 全模块覆盖与链路核对

| 功能组 | 入口与链路 | 代码审查 | 自动验证 | 真实业务验收 |
|---|---|---|---|---|
| 仪表盘、主机、凭据、主机工作区 | React → generated V8 client → Gateway → Handler/Service → SQLite/Agent | PASS | PASS | PASS（主机详情、能力、workspace、monitor、services、logs） |
| 终端、文件、传输、网络、进程、端口、定时任务 | React → V8 WS/HTTP → Agent/SSH executor | PASS | PASS | PASS（operations、shell、file WS；跨主机边界已核对） |
| 软件、Docker/Compose、网站/Nginx、数据库 | React → V8 client → typed handler/service → Agent executor | PASS | PASS | PASS（只读真实结果）；数据库写入因目标机无数据库能力为 `ENV_LIMITATION` |
| 备份恢复、应用中心、部署任务 | React → V8 task center → repository/worker → Agent/SQLite | PASS | PASS | `NOT_EXECUTED`（未对生产执行破坏性安装、恢复或回滚） |
| 全局 AI、任务、审计、通知 | React context/session → V8 Gateway → service/provider/task | PASS | PASS | PASS（权限、取消、错误反馈链路）；Provider 外部延迟不纳入本 RC 网络门禁 |
| 插件/MCP、用户权限、设置 | React → V8 admin/MCP routes → authorization/service/repository | PASS | PASS | PASS（旧入口拦截、资源归属与敏感扫描） |

### 浏览器与桌面可靠性

| 矩阵 | 结果 | 实际证据 |
|---|---|---|
| r11 Chromium cold/warm | PASS（历史实测） | COLD1-3、WARM1-5 均 PASS；首次二进制 median 1.85s；首个非空 Canvas median 9.50s。 |
| r11 warm20 | PASS（历史实测） | `data/desktop-browser-acceptance-rc-warm20-r11-summary.json`：20/20，first_binary median 1847.7ms，Canvas median 9652.1ms，cleanup p95 819ms。 |
| r16 浏览器重跑 | NOT_EXECUTED | r16 只改变超时反馈、发布资源和服务版本；未重复占用真实桌面矩阵，保留 r11 同代码路径证据。 |
| 100 次会话生命周期 | PASS | `data/desktop-lifecycle-100-r11.log`：created/ws_open/first_byte/closed 均 100/100，errors={}。 |
| 资源释放 | PASS | Relay `active_sessions=0`、`desktop_sessions_active=0`、`queue_depth=0`、`slow_consumer=0`；常驻 Agent=2。 |

### 生产规模与重连风暴

| 场景 | 结果 | 指标 |
|---|---|---|
| 10 Agent（r16 配置） | PASS | 10/10 连接；90s 心跳成功 50；结束时仅 `context canceled` 关闭错误 3；无连接失败。 |
| 100 Agent（r15 生产） | PASS | 100/100 连接；600s；heartbeat_ok=3900；heartbeat_errors=19，全部为停止阶段 context canceled；ready 全部 22/22。 |
| 100 Agent 资源峰值 | PASS | Panel CPU 4.1%、RSS 80,528KB、FD 422、线程 105；Relay CPU 11.5%、RSS 31,652KB、FD 313、线程 5；slow_consumer=0、connect_failures=0。 |
| Relay 重启风暴 | PASS（带残余风险） | `data/reconnect-storm-r15.log`：0→1/50/90/100/102 active 分别约 1.02/4.10/6.14/7.16/33.72s；connect_failures=0；auth_failures 峰值 102。 |
| 认证失败解释 | 记录 | Relay 重启清空临时 broker 后，100 个测试 Agent 各有一次旧凭据失败，随后使用显式 Agent identity 刷新并恢复；真实服务未出现重复 session 或连接失败。该峰值仍是 RC 残余风险，不宣称为零。 |
| 500 Agent | NOT_EXECUTED | 未建立足够隔离的 500 身份与资源预算，未伪造规模结论。 |

### 故障注入与取消回归

| 场景 | 结果 | 回归入口 |
|---|---|---|
| 50 次快速取消 | PASS | `TestDesktopRapidCancel` |
| VNC greeting 超时 | PASS | `TestVNCNoGreetingTimeout`，返回 `VNC_GREETING_TIMEOUT` |
| framebuffer 超时 | PASS | `TestVNCFramebufferTimeout`，前端显示明确超时并关闭会话 |
| 迟到旧 generation frame | PASS | `TestDesktopLateOldGenerationFrame` |
| 迟到旧 generation close | PASS | `TestDesktopLateOldClose` |
| Relay disconnect + cancel | PASS | `TestDesktopRelayDisconnectCancel` |
| Agent generation recovery | PASS | `TestDesktopAgentGenerationRecovery` |
| 慢消费者清理 | PASS | `TestDesktopSlowConsumerCleanup` |

### Soak、清理与最终门禁

| 项目 | 结果 | 说明 |
|---|---|---|
| 2 小时 soak | NOT_EXECUTED | 未在生产持续占用真实桌面；不能用短时 100/600 秒结果替代。 |
| 测试资源清理 | SUPERSEDED BY r17 PASS | r16 记录的待清理项已在 r17 按授权范围定向完成；详见本报告末尾 r17 Final Gate。 |
| FAST | PASS | 受影响 Go 包测试、gofmt、前端 typecheck/test/build、releasegate。 |
| INTEGRATION | PASS | 生产 `/ready`、10/100 Agent、Relay 重启、100 次桌面生命周期与资源归零。 |
| FULL Go | PASS | `go test ./... -count=1`、`CGO_ENABLED=1 go test -race ./... -count=1`、`go vet ./...`、`go build ./...`。 |
| FULL Frontend | PASS | `npm run typecheck`、`npm test -- --run`（23 files/69 tests）、`npm run build`、`npm run build:panel`、`npm run assets:check`。 |
| Contract/Manifest/Security | PASS | contractgate、v8onlygate、releasegate、tunnel-security-gate、sensitive-scan、`git diff --check`。 |

### RC 最终结论

**V8 Secure Remote Connectivity RC：`NOT_READY`。** 当前 r16 生产服务健康，V8 全链路和已执行故障回归通过；但 500 Agent 与 2 小时 soak 尚未执行，Relay 重启后的 102 次一次性旧凭据失败仍需后续优化或制定可接受阈值。数据库写入、RDP、Linux GUI、剪贴板和远端 resize 继续按真实环境前置条件记录为 `ENV_LIMITATION`，没有把它们冒充成功。测试资源清理状态已由 r17 Final Gate 更新为实际计数。

## V8 Secure Remote Connectivity RC Final Gate（r17 Host DELETE closure，2026-09-12）

本节覆盖 r17 发布后的最终清理和主机删除回归，优先于 r16 章节中的同名结论。清理范围严格限定为本轮验收产生的 `acceptance-load-*` 主机、对应 r11 load Agent，以及 `v8_scale_*`、`v8_cleanup_*`、`v8_diag_delete_*` 测试管理员账号；历史迁移/审计记录和报告附件保留。

### 新发现问题与统一修复

| 编号 | 严重度 | 证据与影响 | 修复 | 验证 |
|---|---|---|---|---|
| V8-REMOTE-008 | High | r16 生产验收中 DELETE 主机返回 409：`agents`、`user_host_access`、`user_host_permissions` 等外键为 NO ACTION。API 列表因授权过滤看不到残留行，但 SQLite 资源仍未删除，造成假失败和资源残留。 | `internal/hosts/access.go` 的 SQLite Delete 改为事务内按依赖顺序清理 Agent、Agent 资产和主机授权关系，再删除主机；缺失可选表兼容最小迁移 fixture，并检查 RowsAffected。新增 `internal/hosts/sqlite_repository_test.go` 原子级外键回归。 | 本地 hosts 回归、全量 Go normal/race、vet/build 均 PASS；候选端口 18086 DELETE 返回 200；r17 生产定向清理 153/153 返回成功，0 失败。 |
| V8-REMOTE-009 | Medium | 旧 generation 的异步 `closed` 帧可能先于新会话 `opened` 帧被测试 helper 消费，导致 race 门禁偶发误判。 | `internal/agentclient/operations_test.go` 的 helper 仅接受匹配 generation 的 `opened`，忽略队列中迟到的旧帧，并设置有界等待。 | `TestDesktopOldGenerationCloseDoesNotKillNewSession` 普通测试 PASS；`-race -count=5` PASS；全量 race PASS。 |

### r17 发布、生产健康和清理证据

| 检查 | 结果 | 证据 |
|---|---|---|
| r17 发布 | PASS | release `v8.9.9-vnc-r17`，runtime commit `f232c8793c54ad6f31a9823263f1d5e2c7610e00`；`/opt/server-panel/current` 指向 r17；Panel/Relay systemd 均 active。 |
| `/health`、`/ready` | PASS | 生产 HTTP 200；`status=ok/ready`；schemaVersion=14；全部 readiness checks 为 true。 |
| V8 资源清理 | PASS | 153 个 `acceptance-load-*` 主机全部通过 V8 DELETE，失败 0；清理后 API/SQLite 均为 0；`v8.9.9-vnc-r11-load` Agent 记录为 0。 |
| 临时管理员清理 | PASS | 本轮范围内 8 个测试管理员已通过 V8 用户删除接口软删除，`deleted_at` 已设置、`enabled=0`，不再出现在用户列表且不能登录；历史 `v8_*` 迁移/审计记录未扩大清理范围。 |
| 服务与资源回收 | PASS | 清理后 Agent 总数 8、在线 2；Relay `active_sessions=0`、`queue_depth=0`、`slow_consumer=0`、desktop sessions=0；Panel/Relay 仍 active。 |

### 清理后的门禁与 RC 结论

| 门禁 | 结果 | 实际执行 |
|---|---|---|
| FAST | PASS | hosts 受影响测试、gofmt、agentclient 竞态回归。 |
| FULL Go | PASS | `go test ./... -count=1`、`CGO_ENABLED=1 go test -race ./... -count=1`、`go vet ./...`、`go build ./...`。 |
| Frontend/契约/安全 | PASS | 已执行的 typecheck、69 项前端测试、生产构建、contractgate、v8onlygate、releasegate、sensitive-scan、`git diff --check` 均保持 PASS。 |
| 生产清理 | PASS | 仅清理授权范围内的本轮测试资源；发布包、报告、日志和历史迁移数据保留。 |

**当前 RC 结论仍为 `NOT_READY`。** r17 已闭环主机删除外键残留问题并完成授权范围内的生产清理；500 Agent、2 小时 soak 以及受控故障注入仍为 `NOT_EXECUTED`，Relay 重启后的 102 次一次性旧凭据失败仍作为有界残余风险记录。没有将未执行项目或外部前置条件写成通过。

## V8 Secure Remote Connectivity RC Final Gate（Credential Restart + 500 Agent + 2h Soak，2026-09-13）

本节是当前权威结论，覆盖前述 r17/r16 历史章节中的规模与 soak 空缺。代码、候选包和隔离负载均使用 V8 Relay/Agent 协议；生产 `111.230.247.203` 仅做只读健康检查，仍运行 `v8.9.9-vnc-r17`，没有在生产执行发布或破坏性操作。

### 本轮统一修复

| 编号 | 严重度 | 根因与影响 | 修改与证据 | 结果 |
|---|---|---|---|---|
| V8-REMOTE-010 | High | Relay 重启会丢失内存 broker，旧 opaque credential 导致在线 Agent 批量认证失败。 | `internal/relay/credential.go`、`broker.go`、`server.go`：Panel credential 派生 HMAC 根；短期签名 capability 包含 agent/host/machine、audience、scope、generation、nonce 和 5 分钟 TTL；Relay 重启后可重建 Relay-only 路由；Agent 在到期前 1 分钟主动刷新。 | `TestRelayCredentialSurvivesBrokerRestartAndBindsDevice`、`TestRelayCredentialExpiryClockSkewAndRevoke`、500 并发重连均 PASS；新凭据重启认证失败增量 0。 |
| V8-REMOTE-011 | Medium | 异步 teardown 后 queue gauge 仍保留旧值，运维指标会误报积压。 | `internal/relay/server.go`：发送、关闭、pump 和 `/metrics` scrape 均刷新 queue/desktop queue；新增回归测试。 | Relay race 回归 PASS；2h soak 每分钟 queue=0。 |
| V8-REMOTE-012 | High | 浏览器/Panel WS 非协议断开时，所属 session 未全部关闭，造成队列和资源残留。 | `internal/relay/server.go`：`panelWebSocket` defer 快照并关闭该 Panel 拥有的所有 session；新增断开清理回归。 | `TestRelayPanelDisconnectClosesOwnedSessions`、`TestRelayQueueMetricsRefreshAfterSessionCleanup` PASS；2h soak 结束 active panels/sessions/queue 全为 0。 |
| V8-REMOTE-013 | Low | Windows PowerShell ConPTY 测试在负载下固定 10 秒等待，产生误失败。 | `internal/agentclient/operations_windows_test.go`：改为有界 30 秒等待，仍保留输出与退出断言。 | Agentclient 全量 normal/race PASS。 |

### 500 Agent 与并发重连

证据文件：`data/relay-scale-rc-20260912080549.json`。测试是隔离的真实 TLS/WSS handler，逐级建立 10/50/100/200/300/400/500 Agent，保持 15 分钟，再创建新 Relay 实例（同一 Panel 派生 HMAC 根、丢弃旧 routing map）并让 500 个 Agent 并发重连。

| 指标 | 实测结果 |
|---|---:|
| 注册 / 首次认证 | 500 / 500 |
| 稳态保持时长 | 2160.86s（约 36 分钟，含 15 分钟 hold） |
| 心跳成功 / 错误 | 4679 / 0 |
| 连接 P50 / P95 / 最大值 | 2.593ms / 5.403ms / 6.933ms |
| 重启后认证失败增量 | 0 |
| 并发重连失败 | 0 |
| 结束 active / queue / slow consumer | 0 / 0 / 0 |
| `/health` + `/ready` | PASS |

恢复耗时字段在进程内测试中为亚毫秒（被毫秒精度截断为 0），不将其外推为生产网络延迟承诺；连接失败和认证失败增量是本门禁的硬断言。

### 2 小时隔离 soak

证据文件：`data/relay-soak-rc-20260913011819.json`。测试使用 100 个真实 TLS/WSS Agent 和生产 Relay handler 的 in-process broker，不访问 Panel 数据库、SSH 主机或生产 endpoint；T+30s 执行 Relay 重启并 100 个 Agent 重连，T+60s 执行 10% 断开/重连，T+90s 执行有界慢消费者写入，随后持续会话练习直到 7200 秒。

| 指标 | 实测结果 |
|---|---:|
| 实际时长 | 7200.77s（2h） |
| 注册 / 认证 | 100 / 100 |
| 心跳成功 / 错误 | 71990 / 0 |
| 重连次数 / 重连失败 | 110 / 0 |
| Relay 重启次数 | 1 |
| terminal/file/vnc 会话练习 / 错误 | 477 / 0 |
| 慢消费者测试 | PASS |
| 全部分钟样本 | active agents=100、auth/connect/expired/clock-skew=0、queue=0、slow=0、goroutines=405 |
| 结束状态 | active agents/panels/sessions/queue=0/0/0/0，goroutines=5，health/ready=PASS |

### 最终门禁

| 门禁 | 状态 | 证据口径 |
|---|---|---|
| 受影响包 FAST | PASS | Relay/Agent normal 与 race 回归、gofmt。 |
| Go normal | PASS | `go test ./... -count=1` 已执行。 |
| Go race | PASS | `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` 已执行并正常退出。 |
| Go vet/build | PASS | `go vet ./...`、`go build ./...` 已执行。 |
| Frontend | PASS | typecheck、23 files/69 tests、生产 build、build:panel、assets:check 已执行；候选包再次 build。 |
| Contract/V8-only/Sensitive/Tunnel | PASS | contract hash `45e609a196170c206be7be453ee045761ccbc403b465aaaaee8b6436be9856a7`；`v8onlygate`、sensitive scan、tunnel-security gate 均通过。 |
| Release candidate | PASS | `build/v8.9.9-vnc-r18-5b514c5/release-manifest.json`；包含 Linux `server-panel-relay`；releasegate PASS。 |
| 生产只读健康 | PASS | 重新探测 `111.230.247.203`：r17 Panel/Relay active，`/ready` HTTP 200、所有 checks=true，Relay queue/desktop queue=0。 |
| 生产 r18 部署 | NOT_EXECUTED | 按要求保留 r17，等待用户最终批准，不擅自发布。 |

### 当前结论与剩余边界

`V8 Secure Remote Connectivity RC = READY_FOR_USER_APPROVAL`：Relay credential restart、500 Agent 并发重连和 2 小时隔离 soak 均已取得真实 PASS 证据，候选发布包自洽且所有本地门禁通过。生产仍保持 r17，只有在用户明确批准后才进行 r18 rollout。

剩余边界如实保留：签名 capability 在 Relay 进程丢失全部撤销状态时，旧 token 在 5 分钟 TTL 内仍可能被接受；这是有界设计边界，不是无限期凭据。数据库写入、Windows Home RDP、Linux GUI、剪贴板/动态 resize 等既有前置条件仍按历史章节标记 `ENV_LIMITATION`，本轮没有伪造这些能力。Go module path `server-panel-v4` 仍是历史模块名，本轮未做无关的 rename；未新增 V4/V7/Legacy runtime 入口。

## PRODUCTION r18 ROLLOUT + FINAL SMOKE（2026-09-13）

本节为本报告当前权威结论，覆盖 r18 生产切换后的真实验收，并取代前文“生产 r18 未执行”的阶段性结论。

### 发布身份与切换

| 项目 | 结果 | 证据 |
|---|---|---|
| Branch / candidate commit | PASS | `feature/v8-secure-remote-connectivity`；候选提交 `5b514c5`。 |
| Production version | PASS | `/opt/server-panel/current` → `/opt/server-panel/releases/v8.9.9-vnc-r18-fixed`；runtime version `v8.9.9-vnc-r18`。 |
| Release manifest | PASS | `build/v8.9.9-vnc-r18-fixed2-5b514c5/release-manifest.json`；archive `data/v8-vnc-release-20260913021000-r18-fixed.tar.gz`，SHA256 `3d70d18e7c31b08e19797985ae3004782d8604fe3c29079d09ae517ebae04148`。 |
| Release gate | PASS | 候选 staging `go run ./cmd/releasegate -root build/v8.9.9-vnc-r18-fixed2-5b514c5`；生产切换前再次通过。 |
| Identity | PASS | commit `5b514c5`；contract `45e609a196170c206be7be453ee045761ccbc403b465aaaaee8b6436be9856a7`；frontend `4106435b415d543854f87e9892c4f3b6da47beadd280baf410d73118dce9ea4b`；feature `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008`；schemaVersion `14`；agentProtocol `v8`。 |
| r17 rollback | PRESERVED | `/opt/server-panel/releases/v8.9.9-vnc-r17`、数据库/TLS/Relay/Agent 配置保留；本次备份 `/etc/server-panel/r18-rollout-20260913021419`。 |

候选验收首次发现 React 构建产物曾把资源路径写成 `/Program Files/Git/static/react/...`，浏览器会得到空白页面。根因是 Git Bash 路径转换污染 `VITE_ASSET_BASE`；本次用显式 PowerShell 环境 `VITE_ASSET_BASE=/static/react/` 重建前端并重新计算 manifest，候选和生产 Smoke 都增加了 HTML 资源路径断言。最终资源路径为 `/static/react/assets/index.js`，不改变业务代码或版本 identity。

### Health、Ready 与旧入口

| 检查 | 结果 | 实测 |
|---|---|---|
| Panel / Relay systemd | PASS | 两个服务 `active`。 |
| `/health` | PASS | HTTP 200；database、MCP checks=true。 |
| `/ready` | PASS | HTTP 200；agent、agent_protocol、frontend_manifest、contract_hash、remote_desktop、schema_compatible、transfer 等全部 checks=true。 |
| 静态资源 | PASS | `/static/react/frontend-manifest.json`、`index.html`、`assets/index.js` 均 HTTP 200；HTML 引用 `/static/react/`。 |
| 旧 API | PASS | `/api/v4/hosts`、`/api/v6/hosts`、`/api/v7/hosts`、`/api/legacy/hosts` 均返回 `410 Gone`。 |

### 真实 Agent 与 Relay Smoke

| 项目 | 结果 | 实测 |
|---|---|---|
| Linux Agent | PASS | 现有 `web01-64.125` 在线，Agent `v8.9.9-vnc-r18`；detail/workspace/monitor/current/services 均 HTTP 200。 |
| Windows Agent | PASS | 现有 `v8-win-vnc-20260911152107` 在线；本机 `ServerPanelV8Agent` 服务 Running，切换到 r18 executable，版本 `v8.9.9-vnc-r18`；detail/capabilities 均 HTTP 200。旧 r11 executable 以 `.pre-r18-20260913020257.exe` 保留。 |
| Relay registration | PASS | `v8_relay_active_agents=2`。 |
| Auth failure delta | PASS | 发布观测窗口 `0 → 0`，增量 `0`。 |
| Connect failure delta | PASS | 发布观测窗口 `0 → 0`，增量 `0`。 |
| Slow consumer | PASS | `v8_relay_slow_consumer_total=0`。 |

### 真实 Windows VNC / noVNC Smoke

使用现有 Windows VNC 主机，仅创建一次临时 Desktop Session，并在结束后关闭。

| 阶段 | 结果 | 证据 |
|---|---|---|
| AUTO → VNC | PASS | 会话创建 HTTP 201，服务端选择 `vnc`。 |
| Browser WebSocket | PASS | 真实 Chromium 登录生产 Panel；WebSocket created/open `1/1`。 |
| RFB first byte | PASS | 首个二进制 RFB 在点击后约 `1.9s`（全页面约 `6.7s`）到达。 |
| Canvas / noVNC | PASS | Canvas `1920×1080`；Canvas dimension 约 `9.9s`，首个非空像素约 `14.9s`；累计二进制约 `203,752` bytes、12 messages。 |
| Keyboard / mouse | PASS | noVNC 真实出站 RFB 控制帧 9 条，包含键盘与鼠标路径；浏览器脚本无异常。 |
| Session close | PASS | 页面断开动作完成；最终 `active_sessions=0`、desktop sessions=0。 |

最终 Relay 资源快照：`active_agents=2`、`active_panels=0`、`active_sessions=0`、`queue_depth=0`、`desktop_sessions_active=0`、`desktop_queue_depth=0`、`slow_consumer_total=0`。本轮创建的临时管理员已通过 V8 用户删除接口清理，未删除历史迁移/审计数据或生产主机。

### 验证分类与遗留边界

- **已真实执行**：候选 Panel/Relay Smoke、生产原子切换、Panel/Relay 重启、生产 health/ready、认证 runtime、Linux/Windows Agent 业务 API、旧入口 410、真实 Chromium/noVNC/RFB/Canvas/键鼠/关闭、最终 Relay 指标与资源归零。
- **静态/自动门禁**：releasegate PASS；contract/V8-only/sensitive/tunnel gates 及 Go normal/race/vet/build、前端 typecheck/test/build 使用同一源码候选并保持 PASS；本轮仅修正构建环境产物并重新执行 releasegate，不改变 Go 源码。
- **按要求未重复执行**：已有 RC 的 500 Agent 与 2 小时 soak 不重复运行；此前证据仍保留在 `data/relay-scale-rc-20260912080549.json`、`data/relay-soak-rc-20260913011819.json`。RDP、Linux GUI、剪贴板和远端动态 resize 没有新增真实前置条件，继续按历史边界记录，不伪造通过。

**V8 Secure Remote Connectivity：PRODUCTION RELEASED**

底层 Remote Connectivity 阶段已冻结。回滚条件未触发，r17 保留可回滚；P0=0，P1=0。
