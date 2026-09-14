# SERVER PANEL V8 V1.0 PRODUCTION APPROVAL

日期：2026-09-14
分支：`feature/v8-secure-remote-connectivity`
批准范围：`v8.9.9-v1-rc.17` 只读生产批准计划
生产地址：`111.230.247.203`

> 本文件完成生产批准评审，不执行生产部署。未上传候选包、未创建生产 release 目录、未切换 `current`、未重启 Panel/Relay、未写入生产数据库、未修改 Agent/业务数据，未 merge、未 tag。

## Approval Scope

本轮以冻结的 RC17 作为唯一候选，目标产品版本为 `v1.0.0`。V8 API Contract、Agent Protocol 和 Schema Version 仍分别保持 `v8`、`v8`、`14`；产品版本与协议/Schema 版本不混用。

审查依据：

- [V8 V1.0 RC 最终评审](v8-v1-rc-final-review-2026-09-14.md)
- [V8 V1.0 发布验收](v8-v1-release-acceptance-2026-09-14.md)

两份报告的最终章节及 Phase 4 证据优先于历史章节中的中间结论。RC17 的 LAN VNC 跨设备路径已由真实链路验收取代此前的环境限制记录。

## Frozen RC Identity

| Field | Value | Verification |
|---|---|---|
| Final RC version | `v8.9.9-v1-rc.17` | PASS |
| Final RC source commit | `5e9f64a` | PASS |
| Build time | `2026-09-14T01:10:00Z` | PASS |
| Binary SHA-256 | `81a26e61bf4bee69775dfa2998127ed507333772e822efce8aa71bb507ba6ca4` | PASS |
| Frontend SHA-256 | `68020cd54481f29a258a524905842957ed6b3948e592cb5e2f952dc6e4d34a7c` | PASS |
| Contract SHA-256 | `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a` | PASS |
| Feature manifest SHA-256 | `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008` | PASS |
| Schema version | `14` | PASS |
| Agent protocol | `v8` | PASS |
| Release manifest | `data/phase4-release-rc17/release-manifest.json` | `releasegate PASS` |
| Source diff since RC17 | `0` runtime files | PASS |

Since RC17, only review/acceptance documentation is present; no Go, TypeScript, JavaScript, contract, deployment, Agent or Relay runtime source changed. The candidate therefore remains frozen and does not require a rebuild for this approval record.

## Existing Gate and Acceptance Evidence

The isolated RC snapshot completed the release gates. The first parallel run exposed a terminal-drain timeout; the affected test passed in a targeted rerun and the complete normal and race suites passed sequentially. No assertion was weakened and no product code was changed to clear the transient result.

| Gate | Result |
|---|---|
| `go test ./... -count=1` | PASS |
| `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` | PASS |
| `go vet ./...` | PASS |
| `go build ./...` | PASS |
| `npm run typecheck` | PASS |
| `npm test -- --run` | PASS, 24 files / 72 tests |
| `npm run build` / `build:panel` | PASS |
| `npm run assets:check` | PASS, missing 0 / unreferenced 0 |
| `npm run product:copy:check` | PASS |
| Contract generation/gate | PASS, contract `6314c299…` |
| V8-only gate | PASS |
| Tunnel security gate | PASS |
| Sensitive scan | PASS |
| RC17 `releasegate` | PASS |
| Commit whitespace checks | PASS |

Frozen real acceptance covers Dashboard, Hosts/Credentials, workspace modules, Software, Docker/Compose, Website/Database, Backup/Restore, Applications, AI, Tasks/Audit/Notifications, Plugins/MCP, Users/Permissions, Linux and Windows Agents, Relay and VNC/RDP boundaries. Linux Agent, Windows Agent, Relay and cross-device LAN VNC all passed real smoke. Active terminal sessions, desktop sessions, queues and test tasks were zero after cleanup; credential leak, fake data and fake progress counts were zero; P0/P1/P2/P3 were zero.

## Production Baseline (Read-only)

| Check | Result |
|---|---|
| `/health` | HTTP 200; `v8.9.9-vnc-r18`, commit `5b514c5` |
| `/ready` | HTTP 200; every readiness check true |
| Unauthenticated `/api/v8/runtime` | HTTP 401; authentication boundary PASS |
| Legacy endpoints | `/api/v4/*`, `/api/v6/*`, `/api/v7/*`, `/api/legacy/*` return 410 |
| Current release path | `/opt/server-panel/releases/v8.9.9-vnc-r18-fixed` |
| Panel service | `server-panel-v8.service active` |
| Relay service | `server-panel-relay.service active` |
| Listeners | `:80`, `:443`, `:8080`, `:18080` |
| Database | Formal SQLite readable |
| Disk | 40G root volume; approximately 21G available |
| Memory | Approximately 1394M available |
| Production changed | `NO` |

The current production rollback baseline is therefore version `v8.9.9-vnc-r18`, commit `5b514c5`, at the path above. No production credential was reset and no authenticated write path was invoked during this preflight.

## Deployment Topology and Required Components

The future release must be installed as an immutable release directory and switched atomically through the existing `current` symlink. Panel and Relay are one compatibility unit for this candidate.

| Component | Required for the future release | Reason |
|---|---|---|
| Panel | YES | Frozen RC17 application and frontend artifact |
| Relay | **YES, lockstep** | RC17 includes Relay open-payload `Mode` propagation and Broker LAN desktop target policy; Panel-only deployment would leave the LAN VNC path inconsistent |
| Linux Agent | NO forced redeploy | No Agent source change after the current protocol-v8 baseline; existing Agent is backward compatible |
| Windows Agent | NO forced redeploy | Existing physical Agent remains compatible; no Agent source change in RC17 |
| Database schema migration | **NO_SCHEMA_MIGRATION_REQUIRED** | Production schema `14` equals RC schema `14` |

The existing Agents should remain online. If an Agent is independently restarted during the deployment window, its normal V8 reconnect/heartbeat path is the smoke check; a batch Agent upgrade is not part of this approval.

## Backup Plan (Future Execution, Not Run)

Before any production write, the operator must create and verify a timestamped backup set containing:

1. Formal SQLite database, including a consistent checkpoint/backup and integrity result.
2. Release manifest, binary/frontend/contract/feature hashes, and the current symlink target.
3. Panel and Relay configuration, service units, TLS/certificate references and relay policy.
4. File ownership, permissions, available disk and the untouched `v8.9.9-vnc-r18` release directory.

Secrets must be copied through the protected deployment mechanism and must not be printed or placed in this report. The backup is accepted only after hashes, readability, permissions and restore location are verified. `BACKUP_PLAN_READY: YES`; backup execution is intentionally absent from this read-only turn.

## Future Deployment Order (Plan Only)

1. Confirm the exact frozen RC17 artifact and its manifest; if an artifact is unavailable, rebuild only from `5e9f64a` and require `releasegate` before proceeding.
2. Verify binary, frontend, contract and feature hashes, schema `14` and Agent protocol `v8`.
3. Execute the backup plan and preserve r18.
4. Copy the verified Panel and Relay artifacts into an immutable formal release directory; do not modify the existing r18 directory.
5. Prepare service configuration and perform an atomic `current` switch.
6. Restart/reload Panel and Relay in lockstep using the established service units.
7. Verify health, ready, runtime identity and legacy 410 boundaries.
8. Run the smoke plan below, observe for 10–15 minutes, and keep r18 immediately available for rollback.

No command in this section was executed in this turn.

## Production Smoke Plan

The following is the low-risk positive path for the future deployment. It intentionally avoids destructive software, database, application, restore or credential operations in production:

- Login and logout; Dashboard counters and failure/alert surfaces.
- Hosts list, host context switching, Linux Agent online/heartbeat/workspace/monitor/services, Windows Agent online/heartbeat/capabilities.
- Monitoring read, terminal read-only echo, Files read-only listing/download boundary, Tasks and Audit list.
- Global AI overlay from a non-AI page: context remains the current page/host, one request receives waiting feedback and either a streamed answer or a clear provider error, and stop/close releases the request.
- Remote Desktop status and session boundary; create a session only when the existing disposable/safe VNC target is available, then close it and verify zero residual sessions.
- Relay TLS connection, reconnect, queue depth and slow-consumer counters.

Acceptance requires HTTP 200 health/ready, identity/hash match, online Agents, successful read paths, explicit error feedback on a controlled failure, and zero residual sessions/queue after smoke.

## Observation Plan

For 10–15 minutes after the future switch, record at fixed intervals:

- Panel/Relay service state, `/health`, `/ready` and V8 runtime identity.
- Agent online count, heartbeat age and reconnect failures.
- Relay active sessions, queue depth, slow consumers, auth-failure delta and connect-failure delta.
- CPU, memory, disk, HTTP 5xx/timeout rate, task failures and frontend/backend hash mismatch signals.

This is an operator checklist, not an automation claim. Any missing metric or unexplained increase pauses the rollout and evaluates rollback.

## Rollback Plan (Future Execution, Not Run)

Rollback is ready and preserves r18. The command sequence below is a plan only and was not run:

```text
# stop/disable the newly selected release according to the existing unit policy
ln -sfn /opt/server-panel/releases/v8.9.9-vnc-r18-fixed /opt/server-panel/current
systemctl restart server-panel-v8.service
systemctl restart server-panel-relay.service
# verify /health, /ready, runtime identity, Agent reconnect and smoke paths
```

After rollback, confirm the r18 version/commit, health/ready, Panel/Relay active state, Agent recovery, queue/session cleanup and legacy 410 responses. Preserve the failed release and logs for diagnosis; do not delete evidence during the incident.

`ROLLBACK_PLAN_READY: YES`; `ROLLBACK NEEDED: NO` for this approval turn because production was not changed.

## Rollback Triggers and Risk Matrix

Rollback immediately if any of these occurs: health or ready failure; runtime or manifest/hash mismatch; unexpected schema migration or migration failure; Panel/Relay crash; mass Agent reconnect failure; login, Hosts, terminal, Files, Tasks or Remote Desktop smoke failure; queue/session leakage; a P0 security finding; or an unexplained auth/connect failure increase.

| Risk | Impact | Mitigation / decision |
|---|---|---|
| Panel/Relay version skew | LAN VNC and relay channels fail | Deploy Panel and Relay lockstep; verify Mode policy and relay smoke |
| Database migration | Data loss or startup failure | Schema 14 equals 14; no migration planned; abort on any unexpected migration |
| Binary/static/contract mismatch | Runtime or UI incompatibility | Verify all frozen hashes and manifest before switch |
| Agent compatibility | Hosts appear offline | Keep existing protocol-v8 Agents; verify heartbeat/reconnect; no forced batch upgrade |
| Backup failure | Recovery unavailable | Stop before switch until database/config/hash/permission backup verifies |
| Disk/memory pressure | Crash or incomplete copy | Current read-only capacity passes; recheck before artifact copy |
| Login/frontend regression | Operators locked out | Run login, asset and global AI overlay smoke; rollback on failure |
| Remote Desktop regression | Desktop access unavailable | Run safe VNC status/session/close smoke; rollback on failure |
| External Registry or Lingyun capability timeout | Optional feature degradation | Existing evidence classifies these as external non-blocking limits; do not hide a new core failure |

## GO / NO-GO Checklist

| Gate | Decision |
|---|---|
| Frozen RC identity and source provenance | PASS |
| Runtime source diff since RC17 | PASS, `0` |
| Release acceptance | PASS |
| Full test/build/security gates | PASS |
| Production health/ready read-only preflight | PASS |
| Legacy boundary | PASS, 410 |
| Schema migration requirement | PASS, `NO_SCHEMA_MIGRATION_REQUIRED` |
| Relay lockstep requirement recorded | PASS |
| Agent upgrade requirement recorded | PASS, no forced deployment |
| Backup plan and rollback plan | PASS, execution deferred to deployment |
| P0/P1 findings | `0 / 0` |
| Unknown blocker | `0` |
| Production modification in this turn | `NO` |

## Final Decision

**PRODUCTION APPROVAL: COMPLETE**
**APPROVED_FOR_PRODUCTION_RELEASE**

This approval authorizes a future controlled rollout of the frozen RC17 artifact as product version `v1.0.0`, subject to the deployment order, backup verification, Panel/Relay lockstep, smoke checks, observation window and rollback triggers above. It does not authorize execution in this turn.

| Final field | Result |
|---|---|
| Recommended product version | `v1.0.0` |
| Final RC | `v8.9.9-v1-rc.17` |
| Final RC source commit | `5e9f64a` |
| Current production | `v8.9.9-vnc-r18` / `5b514c5` |
| Schema migration | `NO_SCHEMA_MIGRATION_REQUIRED` |
| Relay deploy | `REQUIRED: YES` |
| Linux Agent deploy | `REQUIRED: NO` |
| Windows Agent deploy | `REQUIRED: NO` |
| Backup plan | `READY: YES` |
| Rollback plan | `READY: YES` |
| P0 / P1 | `0 / 0` |
| Production changed | `NO` |
