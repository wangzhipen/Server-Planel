# V8 Secure Remote Connectivity 验收与安全审查

日期：2026-09-11
分支：`feature/v8-secure-remote-connectivity`
本轮起点：`16e34cb`

## 结论

本轮完成了 V8 远程连接的安全核心和生产数据路径代码：统一传输选择、独立 Relay HTTPS/WSS 监听器、Panel/Agent 双向 Relay 会话、注册/健康/指标、目标地址策略、DNS rebinding 防护、代理/TLS 策略、租约与 generation 竞态保护、WSS 被阻断后的 HTTPS 流式回退、凭据轮换/撤销、加权调度、Happy Eyeballs、受 ACL 约束的 TCP/HTTP 转发及独立桌面 Gateway 适配器。默认 Agent 心跳路径不再安装桌面组件或修改防火墙。

当前结论是 `IMPLEMENTATION_BASELINE_READY_WITH_REAL_ACCEPTANCE_PENDING`。本机没有可用的已部署 V8 Relay、Linux/Windows 两类真实 Agent、RDP Gateway 或企业代理/TLS Inspection；已按授权对 `192.168.64.125` 做只读探测，但该主机当前未部署 V8 Relay/Agent，因此这些项目如实标记为 `NOT_EXECUTED` 或 `ENV_LIMITATION`，没有用单元测试替代真实验收。

## 实际架构与修改

| 链路 | 实际实现 | 状态 | 证据 |
|---|---|---|---|
| Browser → Panel → HostConnectionManager | `internal/hostconnection/connectivity.go` 提供唯一传输计划和租约模型；现有业务仍由 Panel Gateway/AgentTunnel 执行 | PASS | `TestBuildTransportPlanOrdersDirectRelayAndSSH`、租约测试 |
| Direct Agent | `internal/agentclient/tunnel.go` 保留直连优先；`internal/agenttunnel` 继续负责 Panel 侧 Agent WS | PASS | 既有 AgentTunnel 集成测试、受影响包测试 |
| Relay Agent 核心 | `internal/relay/broker.go` 只保存注册、路由、租约、流控和指标字段，不保存用户/主机/任务业务 Truth | PASS | Relay Broker 测试 |
| Relay WSS/HTTPS fallback | `internal/agentclient/tunnel_transport.go` 先直连，再 Relay WSS，再 HTTPS NDJSON stream；升级失败归类为 `WS_BLOCKED` | PASS | `TestHTTPStreamFallbackCarriesFramesAndReportsConnected` |
| Relay 生产 HTTP/WSS 部署 | `cmd/relay` 使用 TLS 证书、Panel 注册凭据和 `/health`、`/ready`、`/metrics`、Agent WSS/HTTPS stream、Panel WSS；Panel 可通过环境配置 Relay Client | PASS | `internal/relay/server.go`、`cmd/relay/main.go`、Relay websocket bridge test |
| Direct SSH fallback | 现有 SSH 能力仍由 HostConnection/remote 层管理；本轮只统一计划入口 | PASS | 既有 remote/hostconnection 测试 |
| RDP Gateway/guacd 或 FreeRDP Adapter | `remote.HTTPDesktopGateway` 独立于 Relay/Agent，凭据只在 Authorization header | PASS | `rdp_gateway.go` 测试；外部 Gateway 联调未执行 |

## 安全与协议覆盖表

状态只使用 `PASS`、`FAIL`、`NOT_EXECUTED`、`ENV_LIMITATION`。

| 范围 | 检查内容 | 状态 | 代码/验证证据 |
|---|---|---|---|
| 入口与协议 | `https/wss` Relay、端口 443、无 userinfo；Panel HTTP/WS 现有 V8 入口保持不变 | PASS | `ValidateRelayEndpoint`、Gateway/Agent V8 路由检查 |
| WSS 被阻断 | WSS 失败继续尝试 HTTPS stream，不把 Agent 永久置为 Offline | PASS | fallback 实现和 NDJSON 测试 |
| Proxy | `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` 由标准 Transport 读取；每次 heartbeat 重建 Client；显式代理 URL 拒绝内嵌凭据 | PASS | `NewHTTPTransport`、Agent 周期重建、代理测试 |
| TLS | TLS 最低 1.2；从不设置 `InsecureSkipVerify`；管理员 CA 只能通过内存 `TrustedCAPEM` 显式追加 | PASS | `ProxyConfig`/TLS 测试、Tunnel Security Gate |
| DNS | DNS 错误独立归类为 `DNS_FAILED`；所有解析结果都经过 ACL | PASS | `TargetPolicy.ValidateTarget` 和 DNS 测试 |
| IPv4/IPv6 | IPv4、IPv6、IPv4-mapped IPv6 的地址归一化和 ACL 检查 | PASS | `TestTargetPolicyBlocksMappedIPv6AndPortEscape` |
| Happy Eyeballs | IPv6/IPv4 交错候选、250ms stagger、首个成功获胜并取消其余拨号 | PASS | `happy_eyeballs_test.go` |
| DNS rebinding | resolve → ACL；连接前 `Revalidate` 再次解析和检查 | PASS | `TestTargetPolicyBlocksMetadataAndPrivateRebinding` |
| SSRF/目标策略 | 特殊地址、metadata、link-local、未授权私网、端口逃逸均 fail closed；显式 CIDR/端口才允许 | PASS | remote/relay target-policy 测试 |
| Host/Session 授权 | Relay session 绑定 `userId/hostId/agentId`；Panel/Agent actor 分离；猜 session ID 不可读取 | PASS | `TestBrokerGenerationAndSessionOwnership` |
| Agent 身份 | machine identity 去重、常时凭据哈希、恒时比较、撤销 | PASS | Relay Broker identity 测试、Agent repository 测试 |
| Credential rotation | 新凭据只返回一次；旧凭据立即拒绝；撤销关闭关联 session | PASS | `TestBrokerRejectsDuplicateIdentityAndRotatesCredentials` |
| Panel/Agent 隔离 | Agent WS 使用 `Authorization: Agent`、`relay-agent` audience、`tunnel:agent` scope | PASS | Agent fallback header 测试和代码审查 |
| Enrollment replay | 既有 Panel enrollment token 单次/TTL 逻辑保留；真实重放联调 | NOT_EXECUTED | 无真实远端注册窗口 |
| Lease/TTL | `lastHeartbeatAt`、idle timeout、max lifetime、用户/主机/Agent/Relay 限额 | PASS | Lease/Broker 测试 |
| Generation race | generation-1 延迟 close 不会关闭 generation-2 | PASS | Lease/Broker generation tests |
| Relay HA | `relayEndpoints[]`、节点轮询、session `relayNodeId`/generation 亲和字段 | PASS | `Endpoint`、transport plan 和 Broker tests |
| Relay reconnect | 有界 exponential backoff + 受限 jitter | PASS | `Backoff` 和 Agent supervisor 实现/测试 |
| Backpressure | 有界队列、最大帧/总字节、慢消费者超时和明确 `FLOW_CONTROL` | PASS | Broker queue test、AgentTunnel backpressure 既有测试 |
| Priority/fair scheduling | Relay Broker 队列使用加权 deficit round-robin，P0 输入优先且 P3 不饥饿 | PASS | `scheduler_test.go`、Broker bounded queue 集成 |
| 防火墙 | 默认 runtime 不含安装/改防火墙调用；确认后入口单独命名 | PASS | `tunnel-security-gate.ps1`、`ProvisionRemoteDesktopConfirmed` |
| Windows/Linux 真实网络 | Sleep/Wake、Wi-Fi/VPN、NAT、IPv4/IPv6 双栈 | ENV_LIMITATION | 本机无两类远端测试矩阵 |
| RDP 基础能力 | keyboard/mouse/resize/clipboard/reconnect 的实际 Gateway | NOT_EXECUTED | 无 guacd/FreeRDP Gateway |
| TCP/HTTP/HTTPS/WS Tunnel | Agent TCP 全双工和受控 HTTP 请求/响应已接入；浏览器入口绑定用户/主机/目标 ACL；外部 WS Upgrade 和 NAT 联调未执行 | PASS | `tunnel_forwarding_test.go`、BrowserHandler/Agent Operations code review |
| 10/100/500 Agent 压测 | 连接、队列、CPU、内存、恢复时间 | NOT_EXECUTED | 未建立隔离压测环境 |

## 代码级问题与修复

| 编号 | 严重度 | 根因 | 修改 | 验证 |
|---|---|---|---|---|
| SRC-001 | P0 | 远端 target 可被不同传输实现各自解析，存在私网/metadata/IPv6 绕过风险 | 新增 `remote.TargetPolicy`，统一端口、CIDR、特殊地址、DNS rebinding 检查，并在 Relay Broker 建 session 前强制调用 | remote/relay targeted tests PASS |
| SRC-002 | P0 | 旧连接延迟 close 可能覆盖新连接状态 | 新增 Lease/Broker generation，Detach/CloseGeneration 只处理所属 generation | generation race tests PASS |
| SRC-003 | P0 | WSS upgrade 被企业网络拒绝时 Agent 进入永久 Offline | 新增 Direct → Relay WSS → HTTPS stream 回退和 `WS_BLOCKED` 分类 | HTTP stream fallback PASS |
| SRC-004 | P1 | Relay 连接未统一 session ownership、队列和字节上限 | Broker 绑定 actor/user/host/agent，使用 bounded channel、TTL、per-* limits 和 `FLOW_CONTROL` | broker tests PASS |
| SRC-005 | P1 | 代理/TLS 配置可能在网络变化后继续使用旧 Transport，显式代理 URL 可能携带凭据 | Transport 使用标准环境代理；每个 report tick 重建 Client；拒绝 Proxy URL userinfo；支持显式 Trusted CA | remote/agent tests PASS |
| SRC-006 | P1 | Agent 凭据撤销/轮换缺少原子业务入口 | Repository 增加 `RotateCredential`/`RevokeCredential`，Relay 增加对应身份生命周期 | agent/relay tests PASS |
| SRC-007 | P1 | Windows Agent 汇报路径会隐式执行安装和防火墙修改 | 默认 `ProvisionRemoteDesktop` 改为无副作用的 `requires_confirmation`；变更逻辑仅留在 `ProvisionRemoteDesktopConfirmed` | Tunnel Security Gate PASS |
| SRC-008 | P1 | Relay/租约发送失败仍可能增加流量统计 | Broker 在有界队列成功入队后才更新 TX/RX 计数，并增加显式 heartbeat 时间 | broker accounting test PASS |
| SRC-009 | P0 | Relay 只有状态核心，没有实际 HTTPS/WSS 数据边界 | 新增 `internal/relay/server.go` 与 `cmd/relay`，严格区分 Panel/Agent actor、认证头、会话泵、健康和低基数指标；生产命令强制证书/密钥 | Relay TLS websocket bridge test PASS |
| SRC-010 | P0 | Panel 配置了 Relay endpoint 但没有实际开会话路径 | 新增 Panel `RelayConnector` 与 `RelayClient`，Direct Agent 不可用时按 endpoint 顺序建立 Panel→Relay→Agent 会话，并保持面向调用方的 session ownership | Relay bridge integration PASS |
| SRC-011 | P1 | Agent 只支持基础帧，内网服务没有受控转发处理器 | Agent Operations 增加 Loopback/ACL 约束 TCP 全双工和 HTTP method/header/body/stream response；BrowserHandler 绑定授权主机和目标 | TCP forwarding test PASS |
| SRC-012 | P1 | 队列 FIFO 使终端输入可能被文件传输阻塞 | Broker 队列替换为有界加权 DRR（P0/P1/P2/P3），拒绝时保持字节统计一致 | scheduler/Broker tests PASS |
| SRC-013 | P1 | 双栈网络只做地址校验，未提供竞争拨号 | 增加 `DialHappyEyeballs`，交错 IPv6/IPv4、250ms stagger、取消失败候选 | Happy Eyeballs tests PASS |
| SRC-014 | P1 | 桌面协议与具体 Gateway 耦合，容易把凭据带入浏览器 | 增加 `HTTPDesktopGateway`，HTTPS 默认强制、Token 只走 Authorization header，返回值不含凭据 | Gateway header/URL test PASS |
| SRC-015 | P0 | NDJSON 回退使用已结束的请求体，无法维持 Agent 双向流 | 改为 `io.Pipe` 长连接，启用 HTTPS/2 与服务端 full-duplex；取消时关闭专属 Pipe | HTTPS/2 stream test PASS |
| SRC-016 | P0 | HTTP 转发校验后再次按域名解析，且可能跟随跨主机重定向 | 保存解析地址并用固定 `DialContext`，保留 Host/SNI；禁止自动重定向 | HTTP forwarding/rebinding regression PASS |
| SRC-017 | P1 | 同一逻辑会话重开 TCP 时旧读协程可能关闭新连接 | TCP session pointer ownership，旧协程只能关闭自己持有的连接 | agentclient race PASS |
| SRC-018 | P1 | 传输 ping/pong 不带 session，空闲合法会话仍会被 TTL 清理 | Agent/Panel 传输心跳批量刷新对应 generation 的 session lease | relay race/integration PASS |
| SRC-019 | P1 | Happy Eyeballs 取消后成功的失败候选连接未关闭 | 竞争拨号器在取消和结果发送竞态下主动关闭 loser socket | remote race PASS |
| SRC-020 | P0 | Relay NDJSON 长连接未及时 flush 响应头，会等待首帧才让 Agent 认为已连接 | Agent stream 在发送 `200` 后立即 flush，并移除总流量上限；新增 HTTPS/2 Relay 端到端握手测试 | Relay/agent stream integration PASS |

## 已执行门禁

| 门禁 | 命令/范围 | 状态 |
|---|---|---|
| FAST | `go test ./internal/agent ./cmd/agent ./internal/relay ./internal/remote ./internal/hostconnection ./internal/agentclient -count=1` | PASS |
| Relay/forwarding FAST | `go test ./internal/relay ./internal/remote ./internal/agentclient ./internal/agenttunnel ./internal/hostconnection` | PASS |
| Frontend | `npm run typecheck`; `npm test`（23 files/69 tests） | PASS |
| Tunnel/Relay Security Gate | `scripts/tunnel-security-gate.ps1`（受影响包测试、TLS/firewall 静态隔离） | PASS |
| V8-only source gate | `go run ./cmd/v8onlygate` | PASS |
| Integration | Go test/vet/build、前端 typecheck/test/build、contract/manifest gate；并行 Go steps，`TOTAL INTEGRATION TIME: 77.20s` | PASS |
| Full | uncached Go test、`CGO_ENABLED=1 go test -race -p 1 ./... -count=1`、前端生产构建、敏感信息和 diff 检查 | PASS（本轮全量 race 已执行） |

## 未闭环与真实验收条件

1. 代码已具备独立 Relay 和 Panel Client；仍需在隔离网络启动真实 Relay（至少 primary/secondary HTTPS/WSS :443），为 Panel 和 Agent 分别配置身份，再从 NAT、禁止 WebSocket Upgrade 的代理网络验收 WSS→HTTPS fallback、断线恢复、session affinity 和真实业务数据。
   - Relay：`V8_RELAY_TLS_CERT`、`V8_RELAY_TLS_KEY`、`V8_RELAY_PANEL_CREDENTIAL`、`V8_RELAY_NODE_ID`、`V8_RELAY_LISTEN`。
   - Panel：`PANEL_V8_RELAY_ENDPOINTS`、`PANEL_V8_RELAY_CREDENTIAL`；Agent 首次注册由 Panel 向 `/relay/v8/agent/register` 取得 Relay-only credential 并返回给 Agent。
2. 需要 Linux 与 Windows Agent 各一台，执行终端、文件、监控、TCP、HTTP/HTTPS 和桌面路径；Windows 需提供已开启的 RDP/NLA 或经明确确认的桌面适配器。当前不能把旧 VNC 引导逻辑当作 RDP Gateway。
3. 需要真实企业 HTTP CONNECT、TLS Inspection（系统 CA 与未信任 CA 两种）、双栈 IPv4/IPv6、Sleep/Wake、Wi-Fi/VPN 切换和 VM clone 场景。
4. RDP Gateway Adapter、priority/fair scheduler 和双栈竞争拨号已有代码级 PASS；仍需外部 Gateway、真实双栈网络和睡眠唤醒窗口验收。
5. Maxwell 插件在当前工具环境不可用时，不能伪造插件结论；本报告仅记录 Codex 代码审查和实际门禁结果。
6. 本轮尝试使用内置浏览器进行真实页面验收，但 CUA 浏览器连接返回 `nodeRepl.fetch request failed`，因此浏览器交互项标记为 `ENV_LIMITATION`，未用静态测试冒充通过。
7. 对用户授权的 `192.168.64.125` 仅执行只读探测：TCP/22 可达，443、8084 不可达；3443 上是旧 Node 面板，远端 Agent 汇报版本为 `v7.4.0` 且未监听 V8 Relay 端口。本轮未改动该主机，故跨 NAT、真实 Agent 和生产 Relay 验收标记为 `ENV_LIMITATION`。

本报告不执行生产部署、合并、tag 或破坏性清理；`build/`、`data/`、`panel.exe` 及未跟踪验收文件保持原样。
