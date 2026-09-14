# SERVER PANEL V8 V1.0 CONTROLLED PRODUCTION RELEASE

日期：2026-09-14
分支：feature/v8-secure-remote-connectivity
生产：111.230.247.203
候选来源：冻结 RC17 5e9f64a
发布目标：v1.0.0

## Final Decision

**PRODUCTION_RELEASED**

Panel 与 Relay 已按锁步方式切换到不可变 release。旧 v8.9.9-vnc-r18、数据库、TLS、Relay 配置与 Agent 配置均保留，可直接回滚。没有执行数据库迁移、用户数据修改或 Agent 批量升级。

## Release Identity

| 字段 | 结果 |
|---|---|
| Product version | v1.0.0 |
| Production source commit | 5e9f64a |
| Candidate source | RC17 frozen snapshot |
| Release path | /opt/server-panel/releases/v1.0.0-r1 |
| Release manifest | /opt/server-panel/releases/v1.0.0-r1/release-manifest.json |
| Schema | 14 |
| Agent protocol | v8 |
| Build time | 2026-09-14T23:26:00Z |
| Releasegate | PASS |

最终 release manifest 声明的哈希：

- Panel binary SHA-256: 1f5db401f316c669a91da2a1a6d9cec08d011438ec186c0b899618841d80b0c8
- Relay binary SHA-256: 421775c410de881826f3e3f8871ec7c791a2a79a520ca2f1092486f17baa7ace
- Frontend SHA-256: 68020cd54481f29a258a524905842957ed6b3948e592cb5e2f952dc6e4d34a7c
- Contract SHA-256: 6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a
- Feature manifest SHA-256: 2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008

远端对两个 binary 的 sha256sum 与 manifest 一致；前端 manifest 返回相同 frontend、buildCommit、contract 与 V8 contract 标识。

## Before Production Snapshot

| 检查 | 结果 |
|---|---|
| Version / commit | v8.9.9-vnc-r18 / 5b514c5 |
| Current target | /opt/server-panel/releases/v8.9.9-vnc-r18-fixed |
| Panel / Relay | active / active |
| Health / Ready | HTTP 200 / HTTP 200 |
| Database | /var/lib/server-panel/data/v8-panel.db, schema 14 |
| Disk / memory | 40G root, 20G available; 1407M available |
| Agents | 1 online, 7 offline |
| Relay counters | auth 0, connect 0, slow consumer 0, sessions 0, queue 0 |
| Legacy boundary | /api/v4|v6|v7|legacy/* on 8080 returned 410 |

实际运行进程打开的数据库通过 /proc/<pid>/fd 核实为 v8-panel.db；因此备份使用该数据库，而不是历史未使用的 v4-panel.db。

## Backup and Preservation

发布前使用 SQLite online backup 完成一致性备份：

/opt/server-panel/backup/v1.0.0-pre-20260914-230224/panel.db

结果：文件大小 313827328 字节、权限 0600、SQLite integrity check ok、foreign-key check PASS。同时保护了当前 release manifest、current target、Panel/Relay 环境文件和 systemd unit。旧 release 目录仍存在并核实未被覆盖。备份未包含在 Git，报告不记录任何密钥或凭据。

## Deployment and Switch

1. 从 5e9f64a 建立隔离构建快照，合并冻结 RC17 前端资源，并使用隔离 Go cache 强制重编译 Panel/Relay。
2. releasegate PASS 后上传 staging，逐文件核对 binary、frontend 与 manifest identity。
3. 创建不可变目录 /opt/server-panel/releases/v1.0.0-r1，保留 r18。
4. 更新当前 release 对应的静态资源路径和 Panel/Relay unit 的 ExecStart/WorkingDirectory，原子切换 /opt/server-panel/current。
5. 依次重启 Panel 与 Relay，未执行 schema migration，未触发 Agent upgrade。

发布准备阶段曾出现两次路径/校验脚本问题，均在对外切换后立即恢复到 r18；恢复后的 health/ready 均通过。修正静态资源路径和 manifest 字段校验后，最终切换一次成功，问题属于发布脚本验证，不是运行时产品缺陷；失败 release 与日志均保留。

最终核验：

- current = /opt/server-panel/releases/v1.0.0-r1
- Panel unit 与 Relay unit 均指向 r1
- 两个 service active，NRestarts=0
- 发布后 journal（自 23:26 起）无 error/alert

## Health, Ready and Boundary

最终（UTC 2026-09-14T15:45:46Z）：

- /health: HTTP 200，status=ok，version/commit/hash/schema/protocol 全部匹配。
- /ready: HTTP 200，status=ready，17/17 checks 为 true，包括 agent、agent_protocol、AI、monitoring、transfer、remote_desktop、backup、database、frontend manifest 与 contract。
- HTTPS /health 与 /ready: 均 HTTP 200。
- 未认证 /api/v8/runtime、/api/v8/hosts 与 V8 WebSocket upgrade 均 HTTP 401，认证边界有效。
- 8080 上 /api/v4/*、/api/v6/*、/api/v7/*、/api/legacy/* 均 HTTP 410。
- /static/react/frontend-manifest.json 返回 frontendVersion=v1.0.0、buildCommit=5e9f64a、frontend/contract/V8 contract hash 一致。

## Functional Smoke Matrix

| 模块 | 本轮证据 | 结论 |
|---|---|---|
| Login | /login HTTP 200；未认证 /app 302 /login；未使用无效/过期临时账号继续尝试，未修改用户数据 | Auth boundary PASS；credentialed positive login未重跑 |
| Dashboard | /app 路由与 React static manifest 可达；ready backend/frontend checks true | Route/static PASS；authenticated counters未重跑 |
| Hosts / host context | 未认证 /api/v8/hosts 401；数据库 host/agent 关系可读 | Authorization PASS；authenticated list未重跑 |
| Linux Agent | DB 中 1 个 Agent online，heartbeat 在 2026-09-14T15:43:41Z 附近持续更新；ready agent/agent_protocol true | PASS |
| Windows Agent | 当前生产 DB 中 Windows Agent 全部 offline | 未执行 current positive smoke；不触发强制升级。历史 RC17 真实 Windows acceptance 保留 |
| Monitoring | 468 条 monitoring_samples；ready monitoring true | PASS（只读持久化/就绪证据） |
| Terminal / Files | 未执行需要登录的远程读写路径；未产生终端会话或文件写入 | 未执行 |
| Tasks / Audit | tasks 共 25（success 18、failed 7）；audit_events 141290；无新增任务 | 持久化可读，authenticated task UI未重跑 |
| AI | ai_conversations 6；ready ai/provider checks true | Provider未发起新请求，避免在无有效会话时制造费用或写入 |
| Remote Desktop | ready remote_desktop true；Relay desktop sessions/queue 均 0；未创建生产桌面会话 | 边界 PASS；本轮无 authenticated VNC session |
| Relay | service active；auth/connect/slow-consumer、active sessions、queue、desktop sessions/queue 全为 0；active_agents=0符合当前 Agent 直连形态 | PASS |
| Plugins / MCP / settings | ready mcp true；未认证请求被 401 | Readiness/auth boundary PASS |

本轮未能使用内置浏览器 CUA（工具返回 nodeRepl.fetch request failed），因此浏览器点击和带会话的正向页面操作记为未执行，没有把路由可达性冒充为完整浏览器验收。历史 RC17 真实浏览器与跨设备 VNC 证据仍在 RC/acceptance 报告中，但不替代本轮缺失项。

## Relay and Observation

观察起点为 UTC 2026-09-14T15:34:15Z，中间采样 UTC 15:36:14Z，结束采样 UTC 15:45:46Z，总计约 11 分 31 秒，满足 10–15 分钟观察窗口。

起点、中间和结束快照均显示：

- Panel/Relay active，health/ready identity 不变，ready 17/17；
- v8_relay_auth_failures_total=0；
- v8_relay_connect_failures_total=0；
- v8_relay_slow_consumer_total=0；
- active sessions、queue depth、desktop sessions、desktop queue 均为 0；
- Agent 状态保持 1 online / 7 offline；
- 无 service restart、journal error 或资源泄漏。

## Rollback Status and Risk

- ROLLBACK NEEDED: NO（最终 r1 健康稳定）。
- ROLLBACK EXECUTED: YES（仅发布准备阶段的两次失败切换，均已恢复 r18；最终切换无需回滚）。
- r18 仍在 /opt/server-panel/releases/v8.9.9-vnc-r18-fixed，数据库与配置备份可用。
- 未发现 P0/P1 新问题；继承 RC17 的 P0/P1 均为 0/0。
- 当前已知限制：生产 Windows Agent 全部 offline，本轮不能宣称 fresh Windows positive smoke；内置浏览器 CUA 不可用，登录后页面/终端/文件/AI/VNC 正向点击路径未执行。两项均未引起 health/ready 或 Relay 错误增加，也未触发回滚条件。

## Gates

- Frozen RC17 provenance and source diff: PASS (5e9f64a, runtime diff 0)
- Build / contract / manifest / sensitive gates: PASS (frozen RC17 evidence; rebuilt r1 releasegate PASS)
- Production backup and preservation: PASS
- Panel/Relay lockstep deployment: PASS
- Health / Ready / runtime/frontend identity: PASS
- Legacy 410 and unauthenticated V8/WS boundaries: PASS
- Relay zero-error/zero-queue observation: PASS
- Browser and credentialed business smoke: NOT EXECUTED (explicit limitations above)
- Database schema migration: NOT RUN; schema remained 14
- Production data modification: NONE

## Final Fields

| Field | Result |
|---|---|
| Production version | v1.0.0 |
| Production commit | 5e9f64a |
| Before version / commit | v8.9.9-vnc-r18 / 5b514c5 |
| Current path | /opt/server-panel/releases/v1.0.0-r1 |
| Backup | VERIFIED at /opt/server-panel/backup/v1.0.0-pre-20260914-230224/panel.db |
| P0 / P1 | 0 / 0 |
| Release state | PRODUCTION_RELEASED |

底层 V8 Secure Remote Connectivity 已按本次锁步发布冻结；后续仅接受有明确变更范围的维护或修复，不再进行未经批准的底层协议重写。
