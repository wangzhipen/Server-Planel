# V8 V1 Full Real Release Acceptance — 2026-09-14

## Scope and isolation

- Repository: `D:\1\qoder-main-finalization`
- Branch at acceptance start: `feature/v8-secure-remote-connectivity`
- Candidate: `v8.9.9-v1-acceptance.2`
- Candidate commit: `aa47dd848e3b15869a96c34221531599bcfbc397`
- Candidate panel: `127.0.0.1:18119`
- Candidate storage: fresh SQLite under `data/v8-release-acceptance-20260914-r2`
- Production `111.230.247.203`: **not connected, changed, restarted, or deployed**
- Test identities/resources were created only in the fresh candidate database and were removed through the V8 API before shutdown.

The previous acceptance candidate `.1` was not reused. Candidate `.2` was rebuilt after the legacy WebSocket retirement fix and its runtime identity was checked against the release manifest.

## Candidate identity

| Field | Value | Result |
|---|---|---|
| Version | `v8.9.9-v1-acceptance.2` | PASS — runtime/manifest match |
| Commit | `aa47dd848e3b15869a96c34221531599bcfbc397` | PASS — runtime/manifest match |
| Binary hash (Linux release) | `5ca6a615bf4bcfebe90e2872e1462c5908ce2910f30b451a90cc4bcca5b7c0a7` | PASS |
| Frontend hash | `68020cd54481f29a258a524905842957ed6b3948e592cb5e2f952dc6e4d34a7c` | PASS |
| Contract hash | `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a` | PASS |
| Feature manifest hash | `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008` | PASS |
| Schema | `14` | PASS |
| Agent protocol | `v8` | PASS |

`/health` and `/ready` returned HTTP 200 with every ready check true before the candidate was stopped. The candidate had no configured relay endpoint and no external provider credential.

## Module coverage

Status vocabulary: **PASS REAL** means executed against the running candidate or browser; **PASS AUTOMATED** means a repository/gate test; **NOT EXECUTED / ENV LIMITATION** means the required fixture or external dependency was deliberately unavailable; no such item is represented as a pass.

| Module | Entry and chain checked | Result | Evidence / boundary |
|---|---|---|---|
| Dashboard | React `/app` → generated V8 calls → dashboard service | PASS REAL | Browser rendered live aggregate data for the fresh database. |
| Hosts and credentials | Hosts UI/API, V8 host service/repository, permission checks | PASS REAL | Created two synthetic documentation-network hosts; admin create/list worked; member saw only the granted host. No real credential was stored. |
| Workspace overview | Host workspace route and host access resolver | PASS REAL | Offline host produced `当前主机不可访问，已清除主机上下文`, disabled unsafe controls, and no fake metrics. |
| Monitoring | Monitoring page and `/monitor/current`/history path | PASS REAL | Browser showed clear offline state and empty metrics. Remote sampling was not run. |
| Terminal, files and transfers | V8 routes, UI state and offline error handling | PASS REAL | Pages opened and surfaced unavailable/connection state. No remote shell or file mutation was run without a disposable agent. |
| Services, processes, ports, cron and network | Workspace system routes and capability gating | PASS REAL | Pages loaded with connection gating. Start/stop/kill/schedule mutations were not executed. |
| Software | Catalog and software task routes | PASS REAL | Catalog/task list API returned valid V8 envelopes; install/upgrade/uninstall were not executed because no disposable agent/OS package fixture existed. |
| Docker and Compose | Container/Compose routes and capability gating | PASS REAL | UI showed waiting-for-connection state. Docker/Compose execution was not executed; Docker was unavailable. |
| Websites and Nginx | Website/data workspace route | PASS REAL | UI loaded with offline gating. No real website or Nginx fixture was available. |
| Database and users | Database route registration and host authorization | PASS AUTOMATED | V8 route/contract tests passed; database mutation was not executed without a disposable database service. |
| Backup and restore | Backup preflight → plan → Task Center → artifact → SHA-256 verify → delete | PASS REAL (backup); NOT EXECUTED (restore) | Disposable local file source completed with `PASS`, task `success`, verification `verified`, and API deletion. Restore was not run because no separate disposable restore target was provisioned. Unsafe path preflight returned `BLOCKED`. |
| Application center | Catalog/list UI and app routes | PASS REAL | Catalog/list route and empty-state/error feedback loaded. Install/upgrade/uninstall were not executed without Docker/agent. |
| Global AI | Global floating button, overlay, context, minimize and route behavior | PASS REAL | Opened on `/app/hosts` and `/app/tasks` without navigation; context showed current path; minimize retained conversation shell. Provider chat/stream was not executed because fresh candidate had no provider configured. |
| Tasks and audit | Task list, task access, audit list | PASS REAL | Authenticated V8 list endpoints returned valid envelopes; backup task lifecycle was observed. Cancel/retry of an unrelated task was not created. |
| Notifications and monitoring subscriptions | V8 notification/monitoring UI and API registration | PASS REAL | UI loaded and showed explicit empty/error states; no long-lived subscription fixture was available. |
| Plugins and MCP | Plugin list, MCP contract/tools/connectors | PASS REAL | Authenticated V8 endpoints returned valid envelopes; no untrusted connector was installed or invoked. |
| Users, permissions and settings | Admin/member sessions, user/host grant API, settings routes | PASS REAL | Admin-only `/users` returned 403 for member; granted host returned 200; ungranted host returned 403; member host creation returned 403. |
| Remote desktop / VNC / RDP | Desktop capability/status/session route and UI | NOT EXECUTED / ENV LIMITATION | No disposable Windows VNC/RDP fixture was available; no session or system change was attempted. |
| Agent enrollment/heartbeat | V8 enrollment endpoint and agent tunnel | NOT EXECUTED / ENV LIMITATION | Docker and WSL were unavailable; no disposable Linux or Windows machine existed. Existing hosts/services were not repointed. |
| Relay | Relay startup, reconnect and queue metrics | NOT EXECUTED / ENV LIMITATION | Candidate intentionally had no relay endpoint; no production relay was contacted. |

## Browser and negative-path acceptance

The in-app browser logged in to the fresh candidate and visited the dashboard, hosts, host overview, monitoring, terminal, files, system, containers, websites/data, backups, remote desktop, applications, monitoring, tasks, settings, and AI routes. The host workspace consistently preserved the host context and displayed the offline state. The global AI button opened an in-place floating window without changing the URL and updated its page context. Rapid route cycling deliberately triggered the configured rate limit; the UI displayed an actionable “请求过于频繁” state instead of a false success.

Admin/member API checks were run with fresh sessions. Unauthorized users, ungranted hosts, and member host creation were rejected by the server-side gateway. Old transports returned HTTP 410 on the candidate:

`/api/v4/*`, `/api/v6/*`, `/api/v7/*`, `/api/legacy/*`, `/ws/agent`, `/ws/v4/*`, `/ws/v6/*`, `/ws/v7/*`, and `/ws/legacy/*`.

## Findings and fixes

| ID | Severity | Root cause | Fix | Verification |
|---|---|---|---|---|
| V8-ACCEPT-001 | P1 | The V8-only retirement prefix list covered `/ws/agent` and versioned WebSockets but missed `/ws/legacy`; an unauthenticated request could fall through to the login shell with HTTP 200. | Added `/ws/legacy` to `DeprecatedTransportPrefixes` in `internal/runtimecontract/v8_only.go:61` and added a regression case in `internal/web/v8_api_test.go:42`. | `go test ./internal/runtimecontract ./internal/web`; rebuilt candidate `.2`; live `/ws/legacy/terminal` returned 410. |

No P0, P2, or P3 findings remained after the fix. No production data was touched.

## Gates executed

All items below were executed on the current source/candidate unless marked as a real-environment limitation:

- `go test ./...` — PASS
- `CGO_ENABLED=1 go test -race ./... -count=1` — PASS
- `go vet ./...` — PASS
- `go build ./...` — PASS
- `npm run typecheck` — PASS
- `npm test -- --run` — PASS (24 files / 72 tests)
- `npm run build` — PASS
- `npm run assets:check` — PASS (no missing/unreferenced current assets)
- `npm run product:copy:check` — PASS
- `go run ./cmd/releasegate -root build/release-v8.9.9-v1-acceptance.2` — PASS
- `go run ./cmd/contractgate` — PASS
- `go run ./cmd/v8onlygate` — PASS
- `scripts/sensitive-scan.ps1` — PASS
- `scripts/tunnel-security-gate.ps1` — PASS
- `git diff --check` — PASS

## Residual resources and limitations

- Candidate panel process was stopped after smoke testing.
- Synthetic hosts, member user, host grants, and backup artifact were removed through the candidate V8 API; the final candidate host/artifact lists were empty.
- Local candidate SQLite/log/release evidence remains under `data/v8-release-acceptance-20260914-r2` for auditability; it is not production state.
- Docker and WSL were unavailable, and no disposable Linux, VNC/RDP, relay, database, package-manager, or external AI-provider fixture was provisioned. Those paths are explicitly **NOT EXECUTED / ENV LIMITATION**, not passed.
- No production smoke, remote Agent, relay, VNC/RDP, or external Provider test was attempted. `PRODUCTION_CHANGED=NO`.

## Final status

The V8 candidate is internally consistent and passes all available automated gates, browser checks, authorization checks, V8-only checks, and the disposable backup lifecycle. The release acceptance cannot be declared complete for the unavailable external/remote fixtures listed above; the honest result is **RELEASE_ACCEPTANCE_FAILED** until those fixtures are supplied. The production server remains untouched and r17 was not replaced.

## PHASE 2 DISPOSABLE FIXTURE ACCEPTANCE

Phase 2 was run from the required branch at source commit `d801f7762b932fdbe80de7d301a62e5f69c36fc0`. A new candidate was built instead of reusing acceptance.2:

| Field | Value | Result |
|---|---|---|
| Candidate | `v8.9.9-v1-acceptance.3` | PASS — independently built |
| Candidate source commit | `d801f7762b932fdbe80de7d301a62e5f69c36fc0` | PASS |
| Candidate panel | `http://127.0.0.1:18129` | PASS — isolated high port |
| Release manifest | `build/release-v8.9.9-v1-acceptance.3/release-manifest.json` | PASS — `releasegate` |
| Binary hash (manifest) | `b61e892404c402aa563c7e121e3f6c82c3c7bbbbadad711f74a4d92b04a94767` | PASS |
| Frontend hash | `68020cd54481f29a258a524905842957ed6b3948e592cb5e2f952dc6e4d34a7c` | PASS |
| Contract hash | `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a` | PASS |
| Feature manifest hash | `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008` | PASS |
| Schema / agent protocol | `14` / `v8` | PASS |

### Fixture lab result

The host was probed for Hyper-V, VirtualBox, QEMU, Multipass, libvirt, Docker, and WSL. Hyper-V was not present (`HypervisorPresent=False`); Docker was unavailable; WSL had no usable distribution and reported that its optional component was not installed. No disposable Linux VM, Windows VM, Relay, VNC, RDP, or external database/package fixture could therefore be created. The existing Windows agent process was left untouched and was not repointed to the candidate. These paths are **ENV LIMITATION**, never a simulated pass. Production `111.230.247.203` was not contacted.

### Real candidate paths completed

- **Health and identity — PASS REAL.** `/health` and `/ready` returned HTTP 200. Every ready check was true, including backend version, contract/frontend/feature hashes, schema compatibility, agent protocol, backup, transfer, remote desktop, and monitoring checks. `/api/v8/runtime` matched the candidate manifest (`v8.9.9-v1-acceptance.3`, commit `d801f776`, schema `14`, protocol `v8`).
- **Legacy boundary — PASS REAL.** `/api/v4/health`, `/api/v6/health`, `/api/v7/health`, `/api/legacy/health`, and `/ws/legacy/test` each returned HTTP 410.
- **Browser and permissions — PASS REAL.** The in-app browser logged in as a temporary member, reached the granted host workspace without a route redirect, and displayed the expected offline/connection-gated state. The member session could not use admin-only surfaces. The synthetic host, member grant, and member account were then removed through V8 API calls; the deleted account remains only as the normal database tombstone.
- **Panel restart — PASS REAL.** The candidate was stopped and restarted from the same fresh SQLite database. The synthetic host, member grant visibility, and runtime identity were present after restart; the final API host list and active grant list were empty after cleanup.
- **Backup/restore — PASS REAL.** A disposable file source completed preflight, plan, backup task, artifact creation, verification (`verified`), restore plan, restore execution, and SHA-256/content comparison. A pre-existing target returned `canExecute=false` with one conflict. A target below a file parent produced a failed/manual-intervention task and left the source unchanged. The artifact was deleted through the V8 API.
- **Database integrity — PASS REAL.** After cleanup, `PRAGMA integrity_check` returned `ok`, `PRAGMA foreign_key_check` returned no rows, active hosts were `0`, host grants were `0`, active agents were `0`, and running tasks were `0`. Candidate login session rows were cleared from the disposable database; no production database was touched.

### Phase 2 coverage matrix

| Path | Result | Evidence / reason |
|---|---|---|
| Linux agent enrollment, heartbeat, restart, workspace and remote operations | ENV LIMITATION | No disposable Linux fixture or Docker/WSL runtime. |
| Windows agent enrollment, heartbeat, restart and capabilities | ENV LIMITATION | No disposable Windows VM; existing agent was not modified. |
| Candidate Relay startup/restart, reconnect, queue/backpressure | ENV LIMITATION | No isolated Relay fixture was available. |
| Terminal, files, transfer, cancel, services, processes, ports, cron | NOT EXECUTED | Requires a disposable connected agent; UI/API gating was covered previously. |
| Software install/uninstall/failure | NOT EXECUTED | Requires disposable OS/package manager. |
| Docker/Compose and website/Nginx | ENV LIMITATION | Docker and Linux fixture unavailable. |
| Database service operations | ENV LIMITATION | No disposable MySQL/MariaDB fixture. |
| Application install/upgrade/uninstall/failure | ENV LIMITATION | Requires Docker/agent fixture. |
| Monitoring online/offline and task cancellation/retry | NOT EXECUTED | No connected agent or long-lived task fixture in this phase. |
| Local/LAN VNC, VNC auth, negative VNC and RDP boundary | ENV LIMITATION | No disposable Windows VNC/RDP fixture. |
| AI provider streaming, read/write tools and member policy | ENV LIMITATION | Candidate had no external provider credential and no connected host. |

### Phase 2 gates

- `go run ./cmd/releasegate -root build/release-v8.9.9-v1-acceptance.3` — **PASS AUTOMATED** (`release gate: PASS`).
- Candidate `/health`, `/ready`, `/api/v8/runtime`, legacy 410 checks, browser member login, restart persistence, backup/restore/conflict/failure, and SQLite integrity — **PASS REAL** as listed above.
- Full Go/frontend/contract/security gates remain as recorded in the acceptance.2 section; no source code was changed in Phase 2.
- Maxwell/remote fixture paths could not be run because the required isolated VMs and Relay were unavailable; no result was fabricated.

### Final Phase 2 status

| Item | Status |
|---|---|
| Production changed | **NO** |
| Temporary active API resources | `0` hosts, `0` grants, `0` backup artifacts, `0` active agents |
| Residual disposable evidence | Fresh candidate DB/log/release evidence retained under `data/v8-release-acceptance-20260914-r3`; no production state |
| P0 / P1 findings | `0 / 0` |
| Acceptance result | **RELEASE_ACCEPTANCE_FAILED** — mandatory Linux/Windows agent, Relay, VNC/RDP, Docker/database/package, and external AI paths remain unavailable in this environment |

The candidate panel was stopped after the final checks. No production release, restart, merge, tag, or deployment was performed.

## PRODUCTION-LINUX / PHYSICAL-WINDOWS ACCEPTANCE — 2026-09-14

### Scope and protection

This phase used a fresh candidate panel and temporary agents in the isolated namespace `/opt/server-panel-acceptance/` on production Linux `111.230.247.203`. The candidate listened only on `18129`, used a fresh SQLite database and separate logs/static/backups, and was removed after the run. A temporary Windows physical fixture agent was connected only to the candidate and was stopped before cleanup. The formal release `v8.9.9-vnc-r18`, its `current` symlink, formal database/users/hosts/credentials, nginx, TLS, relay on `:443`, system services, firewall and pre-existing Docker resources were not changed or restarted.

All result labels below are explicit: **PASS REAL** means the live candidate, Linux fixture, Windows fixture or protected-production read-only endpoint was exercised; **PASS AUTOMATED** means a repository/gate command; **NOT EXECUTED / ENV LIMITATION** means the requested mutation could not be safely run with the available fixture or would change protected business state. No unavailable path is presented as a pass.

### Candidate identity and gate

| Field | Value | Result |
|---|---|---|
| Candidate | `v8.9.9-v1-acceptance.4` | PASS REAL |
| Candidate commit | `f04bc1275f1f1a98fc6b24cd071f8c82e9046c5f` | PASS REAL |
| Candidate endpoint | `http://127.0.0.1:18129` | PASS REAL — isolated high port |
| Release manifest | `build/release-v8.9.9-v1-acceptance.4/release-manifest.json` | PASS AUTOMATED |
| Binary / frontend / contract / feature hashes | `924db4f8…` / `68020cd5…` / `6314c299…` / `2f8c0c6e…` | PASS AUTOMATED — releasegate |
| Schema / Agent protocol | `14` / `v8` | PASS REAL — `/ready` |
| Health / ready | HTTP `200` / HTTP `200` | PASS REAL — every ready check true |
| Old APIs | `/api/v4/*`, `/api/v6/*`, `/api/v7/*`, `/api/legacy/*` | PASS REAL — all `410 Gone` |

### Full module coverage

| Module and chain | Result | Evidence and limitation |
|---|---|---|
| Dashboard, host list, host workspace | PASS REAL | Candidate React pages and V8 APIs rendered; Linux and Windows fixture hosts remained correctly scoped after Panel restart. |
| Credentials, users and permissions | PASS REAL | Admin saw both fixture hosts; member saw only Linux; member `/users` and Windows workspace returned `403`; member could not read an admin-owned AI conversation (`404`, fail-closed). |
| Linux Agent enrollment, heartbeat, restart, workspace | PASS REAL | Independent `.4` Agent connected; stop for more than the 60-second offline threshold produced `offline`; restart returned `online`; Panel restart preserved host records. |
| Windows physical Agent enrollment, heartbeat, restart, capabilities | PASS REAL | Independent `.3` Agent was stopped/restarted without touching the formal Windows Agent; capability and online state recovered. |
| Terminal | PASS REAL | Browser terminal executed `pwd`, `whoami`, `uname -a` and an acceptance marker through the V8 Agent tunnel. |
| Files | PASS REAL | V8 file WS listed, created, wrote, read, renamed, moved, deleted and removed an acceptance fixture; checksum and mode were checked. |
| Transfer and cancellation | PASS REAL | 100 MiB upload completed with SHA-256/stat verification; a second upload cancelled after one chunk and left no target file. Control frames were bounded to 32 KiB under the 64 KiB gateway limit. |
| Services, processes, ports, network | PASS REAL | `list/status`, process list, port list and network status returned live Linux data through V8 operations. |
| Cron | PASS REAL | Cron list and logs returned live data; no schedule mutation was made. |
| Software inventory/catalog/preflight | PASS REAL | Catalog, installed inventory and unsupported-platform failure (`git`) returned explicit V8 results. |
| Software install/uninstall | NOT EXECUTED / ENV LIMITATION | Installing or removing a package on the protected production OS would be a business change; no safe disposable package root was available. |
| Docker | PASS REAL | Live Docker snapshot read; acceptance network create/inspect/remove succeeded and was deleted. Existing `v7-accept*` containers were read-only and unchanged. |
| Compose | PASS REAL (read/validate); NOT EXECUTED / ENV LIMITATION (up/down) | Acceptance compose file validated and `ps` was read; `up/down` was withheld because the project name would collide with the formal pre-existing `compose` project. |
| Websites/Nginx | PASS REAL (read/status); NOT EXECUTED / ENV LIMITATION (mutation) | Website list/status returned live data; formal nginx configuration was not edited. |
| Database services | PASS REAL (status); NOT EXECUTED / ENV LIMITATION (create/delete/backup) | Database status path returned live unavailable-service state; no formal MySQL/MariaDB/Postgres service was created or modified. |
| Backup | PASS REAL | Isolated file source completed preflight, plan, async Task Center job, artifact creation, SHA-256 verification, download and API deletion. |
| Restore, conflict and failure | PASS REAL | Restore into an isolated target completed and content was verified; existing-target conflict returned `409`; nonexistent artifact returned `404`; no formal path was touched. |
| Application center | PASS REAL (catalog/preflight/failure); NOT EXECUTED / ENV LIMITATION (install/upgrade/uninstall) | Three templates and detail loaded; Linux preflight was `BLOCKED` by runtime capability; invalid install returned `404`; Docker project mutation was withheld. |
| Monitoring and offline | PASS REAL | Live Linux monitor sample returned agent source/CPU/memory/disk/network; Agent stop produced offline state and restart recovered it. |
| Tasks and audit | PASS REAL | Backup/verify/restore tasks reached `success`; final task list had no running task; transfer/software/deployment queues were empty. |
| Notifications/subscriptions | NOT EXECUTED / ENV LIMITATION | No long-lived notification subscription was created in the protected production fixture. |
| Plugins/MCP | PASS AUTOMATED / NOT EXECUTED (mutating connector) | V8 contract and registry tests passed; no untrusted plugin or mutating MCP connector was installed. |
| AI providers/conversations/chat | PASS REAL (boundary); NOT EXECUTED / ENV LIMITATION (provider positive path) | Providers list was empty; conversation create/detail/delete worked; member conversation access failed closed; diagnostic against ungranted Windows host returned `403`; no-provider diagnostic returned `503`; chat returned HTTP `200` SSE with an explicit error event, not fake success. External Provider credentials were not placed in the candidate. |
| Local VNC | PASS REAL (transport); NOT EXECUTED / ENV LIMITATION (authentication) | Windows capability/status reported VNC ready; a VNC session returned `RFB 003.008` over `/ws/v8/desktop/{sessionId}`. A complete RFB authentication exchange could not be completed without the fixture VNC password; no password was guessed or changed. Session close left zero active desktop sessions. |
| RDP boundary | PASS REAL | Windows Home capability correctly reported RDP unsupported (`409` when requested); no RDP service was installed. |
| LAN VNC same-host | NOT EXECUTED / ENV LIMITATION | No second disposable LAN desktop target was available; the formal Windows target was not changed. |
| LAN VNC cross-device | NOT EXECUTED / ENV LIMITATION | No second LAN device was available, as required by the acceptance rule. |
| Relay | PASS REAL (isolated health/restart); NOT EXECUTED / ENV LIMITATION (Panel/Agent reconnect) | Temporary TLS Relay on `127.0.0.1:18443` returned `/health` and `/ready` `200`, metrics showed auth/connect failure deltas and queues at `0`, and restart recovered. Full candidate Agent reconnect was not forced because the production validator requires Relay port `443`, which is owned by the formal relay; formal relay was not touched. |

### Fixed issue found during real acceptance

| ID | Severity | Evidence and root cause | Fix and verification |
|---|---|---|---|
| V8-PROD-ACCEPT-001 | P1, fixed | Linux operation/software calls initially returned `500`: the Agent hard-coded `/usr/local/bin/server-panel-agent`, so an isolated Agent copy could not dispatch its privileged helper. | Added the constrained `SERVER_PANEL_AGENT_HELPER_BINARY` resolver in `internal/agentclient/software.go:23-35`, used it by Linux operations in `internal/agentclient/operation.go:152`, and added path/fallback regression coverage in `internal/agentclient/operations_test.go:465`. Rebuilt candidate `.4`; all services/processes/ports/network/cron and software inventory paths then returned `200` live, and focused Go tests passed. Production default remains `/usr/local/bin/server-panel-agent`. |

No P0 or remaining P1 was present after the fix. No fake success, fake progress or credential leak was observed. The first transfer attempt exceeded the gateway's documented JSON frame limit; the test was rerun with bounded 32 KiB chunks and passed, so it is recorded as a protocol limit rather than a functional failure.

### Formal production before/after evidence

Read-only snapshots were captured before candidate startup and after namespace cleanup. The formal `current` symlink remained `/opt/server-panel/releases/v8.9.9-vnc-r18-fixed`; formal Panel PID/executable, Relay PID/executable, listeners on `:80`, `:443`, `:8080`, `:18080`, nginx state and all four pre-existing Docker resources were unchanged. Formal `/health` remained `200`. The candidate processes and temporary Relay were outside this comparison and were removed. Snapshot files: `data/production-linux-acceptance-before-20260914.txt`, `data/production-linux-acceptance-before-runtime-20260914.txt`, `data/production-linux-acceptance-after-cleanup-20260914.txt`.

### Required final fields

| Field | Result |
|---|---|
| BRANCH | `feature/v8-secure-remote-connectivity` — PASS REAL |
| HEAD | `f04bc1275f1f1a98fc6b24cd071f8c82e9046c5f` — PASS REAL |
| CANDIDATE VERSION / COMMIT | `.4` / `f04bc1275f1f1a98fc6b24cd071f8c82e9046c5f` — PASS REAL |
| PRODUCTION LINUX FIXTURE | `111.230.247.203` — PASS REAL (read-only formal checks + isolated namespace) |
| WINDOWS PHYSICAL FIXTURE | Temporary candidate Agent/desktop probe — PASS REAL |
| ACCEPTANCE RELAY | TLS health/restart PASS REAL; full reconnect NOT EXECUTED / ENV LIMITATION |
| LINUX AGENT / WINDOWS AGENT | PASS REAL / PASS REAL |
| AGENT RESTART / PANEL RESTART | PASS REAL / PASS REAL |
| RELAY RESTART | PASS REAL (isolated high port) |
| ADMIN / MEMBER / HOST ACCESS | PASS REAL / PASS REAL / PASS REAL |
| TERMINAL / FILES / TRANSFER / TRANSFER CANCEL | PASS REAL / PASS REAL / PASS REAL / PASS REAL |
| SERVICE / PROCESS / PORT / CRON | PASS REAL / PASS REAL / PASS REAL / PASS REAL |
| SOFTWARE INSTALL / UNINSTALL | NOT EXECUTED / ENV LIMITATION / NOT EXECUTED / ENV LIMITATION |
| SOFTWARE FAILURE | PASS REAL — unsupported package returned explicit failure |
| DOCKER / DOCKER FAILURE | PASS REAL / NOT EXECUTED / ENV LIMITATION | Network create/inspect/remove passed; no destructive container failure was injected because formal containers were protected. |
| COMPOSE | PASS REAL (validate/ps); up/down NOT EXECUTED / ENV LIMITATION |
| WEBSITE / DATABASE | PASS REAL (read/status); mutation NOT EXECUTED / ENV LIMITATION / PASS REAL (status) |
| BACKUP / RESTORE / RESTORE CONFLICT / RESTORE FAILURE | PASS REAL / PASS REAL / PASS REAL / PASS REAL |
| APP INSTALL / UPGRADE / UNINSTALL / FAILURE | NOT EXECUTED / ENV LIMITATION / NOT EXECUTED / ENV LIMITATION / NOT EXECUTED / ENV LIMITATION / PASS REAL (invalid install) |
| TASK CONSISTENCY | PASS REAL — terminal task state success; running count `0` |
| MONITORING / MONITORING OFFLINE | PASS REAL / PASS REAL |
| LOCAL VNC | PASS REAL — session + RFB greeting |
| VNC AUTH | NOT EXECUTED / ENV LIMITATION — fixture password unavailable |
| LAN VNC SAME-HOST / CROSS-DEVICE | NOT EXECUTED / ENV LIMITATION / NOT EXECUTED / ENV LIMITATION |
| LAN NEGATIVE | NOT EXECUTED / ENV LIMITATION |
| RDP BOUNDARY | PASS REAL — Windows Home unsupported |
| AI / AI READ TOOL / AI WRITE TOOL | NOT EXECUTED / ENV LIMITATION — no external provider; NOT EXECUTED / ENV LIMITATION; NOT EXECUTED / ENV LIMITATION |
| AI PERMISSION | PASS REAL — host/conversation ownership denied |
| SESSION OWNERSHIP | PASS REAL — member isolation and desktop session user binding |
| OFFICIAL PANEL / RELAY / CURRENT SYMLINK / BUSINESS DATA UNCHANGED | PASS REAL / PASS REAL / PASS REAL / PASS REAL |
| ACTIVE TERMINAL SESSIONS / DESKTOP SESSIONS | `0` / `0` — PASS REAL after cleanup |
| QUEUE DEPTH / TEST TASKS RUNNING | `0` / `0` — PASS REAL |
| TEMP RESOURCE COUNT | `0` under `/opt/server-panel-acceptance` — PASS REAL |
| DATABASE INTEGRITY | PASS AUTOMATED (SQLite/backupcenter tests); formal DB unchanged PASS REAL; direct candidate PRAGMA check NOT EXECUTED after cleanup |
| CREDENTIAL LEAK COUNT / FAKE DATA COUNT / FAKE PROGRESS COUNT | `0` / `0` / `0` — PASS REAL/AUTOMATED |
| FRONTEND_SUCCESS_BACKEND_FAIL / BACKEND_SUCCESS_FRONTEND_FAIL | `0` / `0` — PASS REAL for exercised flows |
| P0 / P1 / P2 / P3 | `0` / `0` / `0` / `0` after V8-PROD-ACCEPT-001 closure |
| PRODUCTION_ACCEPTANCE_RESOURCES_CREATED | `YES`, then fully cleaned — PASS REAL |
| PRODUCTION_BUSINESS_CHANGED | `NO` — PASS REAL |
| REPORT PATH | `docs/v8-v1-release-acceptance-2026-09-14.md` |

### Final decision

`PRODUCTION_ACCEPTANCE_RESOURCES_CREATED: YES` and `PRODUCTION_BUSINESS_CHANGED: NO`. The protected formal release remains active and unchanged. Core candidate, Linux Agent, Windows Agent, permissions, terminal/files/transfer, operations, backup/restore, Docker read/mutation boundary, application failure boundary, monitoring, VNC transport, Relay health and cleanup passed. Provider-positive AI, VNC authentication, LAN VNC, package install/uninstall, Compose up/down, database mutation and application lifecycle mutations remain explicitly **NOT EXECUTED / ENV LIMITATION** because running them would require an additional disposable service/device or would change protected production business state. Therefore the honest release decision is **RELEASE_ACCEPTANCE_FAILED** for the phase-2 “all positive paths” bar, while the candidate is technically ready for a further isolated RC run once those fixtures are supplied.

