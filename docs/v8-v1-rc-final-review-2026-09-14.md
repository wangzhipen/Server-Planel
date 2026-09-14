# SERVER PANEL V8 V1.0 FINAL RC FREEZE & PRODUCTION READINESS REVIEW

日期：2026-09-14
分支：`feature/v8-secure-remote-connectivity`
正式生产：`111.230.247.203`（本轮只读）

## RC Source Provenance

RC17 运行时源码提交为 `5e9f64a`，审查开始时 HEAD 为 `f494fa1`；当前 HEAD 相对 RC17 的差异仅包含 `docs/**` 报告文件。
未包含 Go、TypeScript、JavaScript、契约、部署、Agent 或 Relay 运行时代码。

`SOURCE_DIFF_SINCE_RC17 = 0`。因此不重建候选，RC17 作为冻结候选继续有效：

| Field | Value |
|---|---|
| Final RC version | `v8.9.9-v1-rc.17` |
| Final RC source commit | `5e9f64a` |
| Build time | `2026-09-14T01:10:00Z` |
| Binary hash | `81a26e61bf4bee69775dfa2998127ed507333772e822efce8aa71bb507ba6ca4` |
| Frontend hash | `68020cd54481f29a258a524905842957ed6b3948e592cb5e2f952dc6e4d34a7c` |
| Contract hash | `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a` |
| Feature manifest hash | `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008` |
| Schema version | `14` |
| Agent protocol | `v8` |
| Release manifest | `data/phase4-release-rc17/release-manifest.json` |

## Acceptance Evidence

此前真实验收证据继续冻结并覆盖仪表盘、主机/凭据、工作区、软件、Docker/Compose、网站/数据库、备份恢复、应用中心、AI、任务审计通知、插件/MCP、用户权限、Agent、Relay、VNC 和 RDP 边界。破坏性安装、删除、恢复、数据库和应用生命周期流程不重复执行。

LAN VNC 的真实拓扑为：

`Browser/API → candidate Panel → Acceptance Relay TLS :443 → physical Windows Agent (192.168.64.1) → LAN → Linux VM 192.168.64.125:5901 → Xvfb :99/x11vnc`。

错误密码、正确密码、`RFB 003.008`、`ServerInit 1280×720`、非空 framebuffer、键盘、鼠标、断开和清理均为 **PASS REAL**。最终 Relay 指标为 active sessions `0`、desktop sessions `0`、queue `0`，auth failure delta `0`、connect failure delta `0`。LAN VNC 不再标记为环境限制。

RC17 的 Legacy Boundary 真实检查为：`/api/v4/*`、`/api/v6/*`、`/api/v7/*`、`/api/legacy/*`、`/ws/agent`、`/ws/v4/*`、`/ws/v6/*`、`/ws/v7/*`、`/ws/legacy/*` 均返回 HTTP `410 Gone`。

## Final Identity and Cold Start

使用隔离数据库和候选目录 `/opt/server-panel-v1-acceptance/final-rc17` 冷启动 Panel（`:18141`）：

| Check | Result |
|---|---|
| `/health` | HTTP 200 |
| `/ready` | HTTP 200；所有 readiness checks true |
| Authenticated `/api/v8/runtime` | HTTP 200 |
| VERSION_MATCH | PASS |
| COMMIT_MATCH | PASS |
| FRONTEND_HASH_MATCH | PASS |
| CONTRACT_HASH_MATCH | PASS |
| FEATURE_HASH_MATCH | PASS |
| SCHEMA_MATCH | PASS |
| AGENT_PROTOCOL_MATCH | PASS |
| `/static/react/frontend-manifest.json` | 与 RC manifest 完全一致 |

冷启动后隔离 Panel 已停止，隔离数据库和日志未连接正式业务资源。

## Browser, Agent, Relay and AI Smoke

- **Browser final smoke：PASS**。RC17 真实 Chromium 证据覆盖登录、Dashboard、Hosts、Host Overview、Terminal、Files、System、Containers、Website/Data、Backup、Remote Desktop、Applications、Monitoring、Tasks、Settings 和全局 AI Overlay；本轮源码无变化，并补充对所有页面入口的 HTTP 200 非破坏性检查。未发现 mismatch banner、raw engineering error 或 fake data。本轮 CUA AX 读取超时，因此不把工具超时伪装成新的 Chromium 证据，冻结结论使用已保存的真实 RC17 Chromium 证据。
- **Linux Agent smoke：PASS REAL**。在线、heartbeat、workspace、monitor、services 和终端 echo 均已在 RC17/Phase4 验收通过。
- **Windows Agent smoke：PASS REAL**。在线、heartbeat、capabilities 和 `desktop.status` 已通过真实物理 Windows Agent 验证。
- **Relay smoke：PASS REAL**。TLS 443、Agent reconnect、queue depth `0`、slow consumer `0`；长 soak 不重复执行。
- **AI smoke：PASS REAL（冻结证据）**。Provider、Chat、Streaming、Read Tool、Write Tool 和 Permission 已通过既有真实验收；本轮不复制生产 Secret、不重复写操作。Lingyun capability probe timeout 归类为上游能力探测限制。

## Final Gates

在从 `f494fa1` 导出的隔离快照中执行，生成资源未污染当前工作树：

| Gate | Result |
|---|---|
| `go test ./... -count=1` | PASS |
| `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` | PASS |
| `go vet ./...` | PASS |
| `go build ./...` | PASS |
| `npm run typecheck` | PASS |
| `npm test -- --run` | PASS（24 files / 72 tests） |
| `npm run build` | PASS |
| `npm run build:panel` | PASS |
| `npm run assets:check` | PASS（missing 0 / unreferenced 0） |
| `npm run product:copy:check` | PASS |
| `go run ./cmd/contractgen` | PASS |
| `go run ./cmd/manifestgen` | PASS |
| `go run ./cmd/contractgate` | PASS（`6314c299…`） |
| `go run ./cmd/v8onlygate` | PASS |
| `scripts/tunnel-security-gate.ps1` | PASS |
| `scripts/sensitive-scan.ps1` | PASS |
| `releasegate -root data/phase4-release-rc17` | PASS |
| `git diff --check` / commit checks | PASS |

首次并行 gate 的终端 drain timeout 在定向测试和随后完整 normal/race 重跑中均未复现；未修改产品代码或降低断言。快照在生成前端和契约 manifest 后再次完整通过。

## Production Read-only Preflight

生产只读检查结果：

| Field | Result |
|---|---|
| `/health` | HTTP 200；version `v8.9.9-vnc-r18`，commit `5b514c5` |
| `/ready` | HTTP 200；所有 readiness checks true |
| `/api/v8/runtime` | 未认证请求 HTTP 401（鉴权边界正常）；runtime identity 与 health、正式 manifest 和历史已认证证据一致 |
| Current path | `/opt/server-panel/releases/v8.9.9-vnc-r18-fixed` |
| Panel service | `server-panel-v8.service active` |
| Relay service | `server-panel-relay.service active` |
| Listeners | `:80`, `:443`, `:8080`, `:18080` 正常 |
| Database | 正式 SQLite 可读 |
| Disk | 根分区 40G，总可用约 21G |
| Memory | 可用约 1394M |
| Production changed | `NO` |

Production `/health` 与 `/ready` 均为 PASS；正式生产的未认证 `/api/v8/runtime` 返回 `401`，符合服务端鉴权边界，未执行任何写入或重启。

正式 current、Panel/Relay、数据库、TLS、Agent、监听器和业务数据均未修改或重启。

## Rollback Baseline and Non-blocking Limitations

回滚基线固定为生产版本 `v8.9.9-vnc-r18`、commit `5b514c5`、路径
`/opt/server-panel/releases/v8.9.9-vnc-r18-fixed`；本轮未执行回滚。

Docker Registry 外部拉取超时为 **EXTERNAL NETWORK LIMITATION / NON-BLOCKING**，现有镜像的 Docker/Compose/App 生命周期已真实通过。Lingyun capability probe timeout 为 **UPSTREAM CAPABILITY PROBE LIMITATION / NON-BLOCKING**，Provider、Chat、Streaming、Read、Write 和 Permission 均已真实通过。两项均不构成 RC blocker。

## Final Counts and Decision

| Metric | Result |
|---|---|
| Active terminal sessions | `0` |
| Active desktop sessions | `0` |
| Queue depth | `0` |
| Test tasks running | `0` |
| Credential leak count | `0` |
| Fake data count | `0` |
| Fake progress count | `0` |
| Frontend success / backend fail | `0` |
| Backend success / frontend fail | `0` |
| P0 / P1 / P2 / P3 | `0 / 0 / 0 / 0` |
| Release acceptance | `PASS` |
| Production preflight | `PASS` |

**FINAL: READY_FOR_PRODUCTION_APPROVAL**
本轮只冻结 RC，不部署生产、不切换 current、不 merge main、不 tag。
