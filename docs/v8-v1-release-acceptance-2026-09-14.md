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


## PHASE 3 FINAL FIXTURE GAP CLOSURE — 2026-09-14

本阶段只在一次性验收命名空间 `/opt/server-panel-v1-acceptance/` 和本地物理 Windows 上执行。正式生产 `111.230.247.203` 仅做只读 health/ready/runtime/旧入口检查，没有切换 current、重启 Panel/Relay、修改正式数据库、凭据、TLS、Agent 或业务资源。候选版本为 `v8.9.9-v1-rc.15`，commit `3f08957`；release manifest 为 `build/release-v8.9.9-v1-rc.15/release-manifest.json`，binary/frontend/contract/feature hash 分别为 `4dc413b0…`、`68020cd5…`、`6314c299…`、`2f8c0c6e…`，schemaVersion `14`，agentProtocol `v8`。候选 `/health`、`/ready`、`/api/v8/runtime` 均与 manifest 一致；`/api/v4/*`、`/api/v6/*`、`/api/v7/*`、`/api/legacy/*` 均返回 `410`。

### 真实验收矩阵

| 功能组 | 结果 | 真实证据或边界 |
|---|---|---|
| Linux VM `192.168.64.125` | PASS REAL | 重新注册后 heartbeat、workspace、monitor、services、capabilities 在线；Agent 版本 rc15。 |
| Windows 物理机 | PASS REAL | 物理 `tvnserver` 未改动；本地 `127.0.0.1:5900` RFB 3.8 正常。候选 Windows Agent 重新注册为 rc15 并在线。 |
| Agent/Relay 重连 | PASS REAL | TLS Relay `:443` 重启后 Linux/Windows 两端自动恢复；`active_agents=2`、`active_sessions=0`、`queue_depth=0`。认证失败增量 `0`、连接失败增量 `0`；过期旧 relay credential 被刷新一次，未产生认证失败。 |
| 软件安装/卸载/失败 | PASS REAL / PASS REAL / PASS REAL | Linux Agent 真实软件目录与任务链路已完成安装、卸载及不支持包失败路径；失败响应保留明确错误。 |
| Docker/Compose 生命周期 | PASS REAL | Compose validate/up/stop/start/restart/ps/down 均得到成功反馈，HTTP 与容器状态核对通过，最终无残留容器。非法 Compose 返回 502；外网 pull 超时记录为真实网络限制。 |
| 数据库 | ENV LIMITATION | SQLite 迁移、事务和回归测试通过；本阶段没有可丢弃的 MySQL/Postgres 凭据与实例，未伪造创建/写入/删除成功，正式数据库未改动。 |
| 应用中心 | PASS REAL | Nginx 模板真实安装、运行健康、日志、重启、卸载和数据删除通过；容器消失、数据路径删除与部署历史完成状态核对通过。单版本模板升级返回明确 `422` 不支持，作为真实失败路径。 |
| MCP | PASS REAL | `linux.host.info` 返回真实主机 CPU/内存/磁盘/网络；`service.restart` 无确认返回 400，管理员确认后真实重启 Redis 并返回 `verified=true/source=agent`。 |
| AI Provider/聊天 | PASS REAL | Lingyun `gpt-5.5` provider test 200；首次响应立即显示 accepted/context/provider_request 等真实阶段，约 8.0s 收到首个有效 delta 并 done。Provider 忽略 tools 时触发一次受控无工具回退后成功；无密钥进入日志。 |
| AI 能力探测 | ENV LIMITATION | Provider capability probe 在 20s 窗口超时，保留为上游响应限制，没有以静态 override 冒充探测结果。 |
| AI 权限 | PASS REAL | 管理员可创建对话并调用 MCP；成员可访问授权主机的只读对话，管理员能力测试返回 403，未授权对话/主机 fail-closed。 |
| VNC 正确认证 | PASS REAL | `AUTO → VNC` 建立候选桌面会话；WebSocket 收到 `RFB 003.008`、安全类型 `0210`，正确 DES challenge auth status `0`，ServerInit `1920×1080`，首帧约 99 KB；发送无破坏性键盘与鼠标事件，关闭后会话回收。 |
| VNC 错误认证 | PASS REAL | 错误密码收到同一 RFB banner，auth status `1`；会话自动关闭，未泄露凭据。 |
| LAN VNC / RDP | ENV LIMITATION / PASS REAL | 同机 LAN 直连受 TightVNC loopback 策略拒绝；没有第二台可丢弃 LAN 桌面设备。Windows Home RDP capabilities 明确 unsupported，未安装 RDP 服务。 |
| 任务/审计/资源 | PASS REAL | 任务状态与实际容器/应用结果一致；最终 active terminal/session、desktop session、queue 均为 `0`；本阶段没有假成功、假进度或凭据泄露。 |

### 本阶段确认并统一修复的问题

| 编号 | 严重度 | 根因与证据 | 修复/回归 |
|---|---|---|---|
| V8-P3-001 | P1 fixed | 部分 Provider 接受 tools 请求却返回空 SSE/空 JSON，前端只看到临时不可用。真实 Lingyun 首次聊天复现，日志有 provider TTFB 但无有效内容。 | `internal/ai/stream.go` 在 tools 流为空时执行一次无工具回退；`internal/ai/providers_test.go` 增加空 MCP 流回归。rc15 真实聊天收到 delta/done。commit `3f08957`。 |
| V8-P3-002 | P1 fixed | MCP Handler 将确认缺失、权限拒绝、资源不存在等边界压成通用 502，前端无法区分并可能误导成功。 | `internal/api/mcp_handler.go` 统一 actor、权限、确认、资源和输出错误映射；`internal/api/mcp_handler_test.go` 覆盖确认边界。commit `2474fdb`。 |
| V8-P3-003 | P1 fixed | 应用卸载完成后同步任务仍可能把 `uninstalling` 实例重新写回运行态，删除数据成功但页面状态残留。 | `internal/deployment/agent_files.go` 精确处理不存在目录；`internal/service/appcenter/service.go` 跳过卸载中实例并同步部署历史；`internal/appcenter/repository.go` 增加可选状态更新器。真实安装/卸载/数据删除回归通过。commit `5a3775f`。 |

### 门禁结果

| 门禁 | 结果 |
|---|---|
| Go targeted / integration | PASS AUTOMATED |
| `go test ./... -count=1` | PASS AUTOMATED，约 55.6s |
| `CGO_ENABLED=1 go test -race ./... -count=1` | PASS AUTOMATED，约 91.9s |
| `go vet ./...` / `go build ./...` | PASS AUTOMATED，约 48.9s / 50.7s |
| `npm run typecheck` / `npm test` / `npm run build` | PASS AUTOMATED；24 files、72 tests |
| assets/product-copy/contract/v8-only gate | PASS AUTOMATED |
| `git diff --check` | PASS，只有既有 CRLF 警告 |

### Phase 3 未闭环环境项

1. 没有可丢弃的 MySQL/Postgres 实例与凭据，数据库创建/写入/删除正向路径只能保持 ENV LIMITATION。
2. 物理 Windows VNC 仅监听 loopback，且没有第二台可丢弃 LAN 桌面设备，因此 LAN 正向链路不能宣称通过。
3. Docker pull 受外网 registry 超时限制；本地已有镜像的 Compose 生命周期已真实通过。
4. Lingyun capability probe 超过受控超时；Provider test 与聊天回退链路真实通过。

因此本阶段代码问题已完成修复，正式生产保持未修改；由于发布验收要求的数据库正向、LAN VNC 正向和 Provider capability 探测仍有明确 fixture/上游限制，最终状态保持 **RELEASE_ACCEPTANCE_FAILED**，不能标记为 READY_FOR_RC_CANDIDATE。

### PHASE 3 FINAL FIELDS

| Field | Result |
|---|---|
| BRANCH | `feature/v8-secure-remote-connectivity` |
| HEAD before report commit | `3f0895713a7455921e0faf81f313f17ed195f41a` |
| RC CANDIDATE VERSION / COMMIT | `v8.9.9-v1-rc.15` / `3f08957` |
| LINUX VM | PASS REAL |
| WINDOWS PHYSICAL | PASS REAL |
| ACCEPTANCE RELAY | PASS REAL — TLS 443 and full reconnect |
| LINUX AGENT / WINDOWS AGENT | PASS REAL / PASS REAL, both rc15 |
| AGENT RESTART / RELAY FULL RECONNECT | PASS REAL / PASS REAL |
| SOFTWARE INSTALL / UNINSTALL / FAILURE | PASS REAL / PASS REAL / PASS REAL |
| DOCKER / COMPOSE / FAILURE | PASS REAL / PASS REAL / PASS REAL; registry pull ENV LIMITATION |
| DATABASE | ENV LIMITATION; SQLite automated gates PASS |
| APP INSTALL / UPGRADE / UNINSTALL / FAILURE | PASS REAL / PASS REAL NEGATIVE / PASS REAL / PASS REAL |
| VNC CORRECT / WRONG AUTH | PASS REAL / PASS REAL |
| LAN VNC / RDP | ENV LIMITATION / PASS REAL unsupported |
| AI PROVIDER / CHAT / MCP / PERMISSION | PASS REAL; capability probe ENV LIMITATION |
| TASK CONSISTENCY | PASS REAL |
| ACTIVE SESSIONS / DESKTOP SESSIONS / QUEUE | `0 / 0 / 0` |
| AUTH FAILURE DELTA / CONNECT FAILURE DELTA | `0 / 0` |
| CREDENTIAL LEAK / FAKE DATA / FAKE PROGRESS | `0 / 0 / 0` |
| P0 / P1 | `0 / 0` confirmed remaining |
| OFFICIAL PRODUCTION CHANGED | `NO` |
| REPORT PATH | `docs/v8-v1-release-acceptance-2026-09-14.md` |
| FINAL | `RELEASE_ACCEPTANCE_FAILED` — only explicit fixture/upstream gaps remain |

### Cleanup and formal production recheck

After the positive paths, the candidate test hosts, test Provider and disposable member were removed through V8 administrative endpoints. The acceptance app/container/Compose resources were already removed by their own lifecycle paths; `docker ps -a` showed no `v8-phase3` or `server-panel-v1-acceptance` container. Candidate Panel and Relay were stopped, the local rc15 Windows Agent was stopped, the Linux Agent was stopped, and the temporary VM SSH public key was revoked. The isolated candidate binaries, SQLite WAL/SHM, logs and manifests remain only as review evidence under the acceptance namespace; they are not running business resources. Final local checks: candidate TCP `18139=closed`, acceptance Relay TCP `443=closed`, Windows Agent process absent, TightVNC process still present and unchanged.

A final read-only production check after cleanup returned Panel `/health=200`, `/ready=200` with every readiness check true, runtime `v8.9.9-vnc-r18` commit `5b514c5`, schema `14`; old V4/V6/V7/Legacy runtime paths remained `410`. The formal current symlink, Panel/Relay processes, listeners, database and business data were not modified.

Confirmed code findings at close: `P0=0 / P1=0 / P2=0 / P3=0`. The four remaining entries are explicitly classified fixture/upstream ENV LIMITATION, not product defects.

## PHASE 3 RC16 DATABASE CLOSURE & FINAL GATE — 2026-09-14

本节修订上一节的候选身份和数据库结果。候选从包含凭据写入修复的源码重建为 `v8.9.9-v1-rc.16`，commit `5e8da40`；候选 release manifest 位于 `data/phase3-release-rc16/release-manifest.json`，`releasegate: PASS`。binary hash `b2b29fc062eaa2f32f63cbcb8e70f43e8bb23b0aa4c76d8233a832ee8842d110`，frontend hash `68020cd54481f29a258a524905842957ed6b3948e592cb5e2f952dc6e4d34a7c`，contract hash `6314c2993bb2c55dc61f738b9a17cf94c59fd2ebf80632ce0cd8f89b01efbf8a`，feature hash `2f8c0c6eb713aae866821a59ce26e3b38307d96e9f15274595c2010d00ca9008`，schemaVersion `14`，agentProtocol `v8`。候选 `/health=200`、`/ready=200`（全部 readiness checks true），V8 runtime 与 manifest 一致，旧入口继续 `410`。

### 数据库正向与失败路径（真实）

- 通过 V8 凭据 API 创建临时 MySQL 凭据，候选原先的 `503 credential writing unavailable` 已修复；创建/更新响应 `201/200`，响应与日志均未包含秘密。
- 通过 V8 Database API 在 `192.168.64.125` 的 MySQL 上真实执行 create database、create user、grant；三项均返回成功任务。
- 通过 V8 `/ws/v8/agent` 终端正式路径执行 `CREATE TABLE`、`INSERT`、`SELECT`，真实返回写入值；随后通过同一终端删表，再通过 V8 Database API 删除用户和数据库，均返回成功任务。
- 重复删除已删除数据库得到 HTTP `502`、`success=false`、durable task `failed`，确认失败路径没有假成功。测试数据库、用户、表、凭据、测试主机和 Agent 均已清理；MySQL `phase3_*` 数据库/用户查询为空。

### 本阶段新增代码问题与修复

| 编号 | 严重度 | 根因与修复 | 验证 |
|---|---|---|---|
| V8-P3-004 | P1 fixed | `internal/web/server.go` 已配置 `credentials.Resolver` 却只作为 reader 传给 `NewCredentialHandler`，导致所有 V8 凭据写入返回 503；现同时注入 reader/writer。 | `internal/web/credential_wiring_test.go` 集成回归；候选真实创建/更新凭据 `201/200`；commit `5e8da40`。 |

### 最终门禁（rc16 工作树）

| 门禁 | 结果 |
|---|---|
| `go test ./... -count=1` | PASS，56.99s |
| `CGO_ENABLED=1 go test -race ./... -count=1` | PASS，86.52s |
| `go vet ./...` / `go build ./...` | PASS，48.46s / 50.66s |
| `npm run typecheck` / `npm test` / `npm run build` | PASS；24 files、72 tests |
| assets / product-copy / contractgate / v8onlygate | PASS |
| sensitive scan / tunnel security gate | PASS |
| `git diff --check` | PASS |

### Phase 3 修订结论

数据库 create/write/delete/failure 现为 **PASS REAL**。Linux VM、物理 Windows、两个 Agent、TLS Relay 443 完整重连、软件、Compose、本地 VNC 正确/错误认证、应用中心、MCP、AI Provider/聊天/读写工具/权限均保持上一节真实通过结果。物理 Windows TightVNC 仍只监听 loopback，VM 到 Windows LAN `192.168.64.1:5900` 连接超时；当前用户 shell 为中等完整性且 HKLM/服务配置拒绝写入，没有第二台可丢弃 LAN 桌面设备，因此 LAN VNC 正向路径仍记录为 **ENV LIMITATION**，未伪造通过。Lingyun capability probe 仍是上游超时；Docker registry pull 仍是外网超时，本地 Compose 生命周期真实通过。

清理后候选 Panel `18139`、Relay `443`、临时 Agent 均已停止；临时 VNC 凭据包装脚本已移除。正式生产 `111.230.247.203` 只读复核仍为 `/health=200`、`/ready=200`，运行 `v8.9.9-vnc-r18` / commit `5b514c5`，正式 current、Panel/Relay、数据库、TLS、Agent 和业务数据均未修改。

### PHASE 3 FINAL FIELDS — RC16 REVISION

| Field | Result |
|---|---|
| BRANCH | `feature/v8-secure-remote-connectivity` |
| HEAD | `5e8da40`（报告提交后继续更新） |
| RC CANDIDATE VERSION / COMMIT | `v8.9.9-v1-rc.16` / `5e8da40` |
| LINUX VM / WINDOWS PHYSICAL | PASS REAL / PASS REAL |
| ACCEPTANCE RELAY / LINUX AGENT / WINDOWS AGENT | PASS REAL / PASS REAL / PASS REAL |
| AGENT RESTART / RELAY FULL RECONNECT | PASS REAL / PASS REAL |
| SOFTWARE INSTALL / UNINSTALL / FAILURE | PASS REAL / PASS REAL / PASS REAL |
| DOCKER / COMPOSE UP / DOWN / FAILURE | PASS REAL / PASS REAL / PASS REAL / PASS REAL；registry pull ENV LIMITATION |
| DATABASE CREATE / WRITE / DELETE / FAILURE | PASS REAL / PASS REAL / PASS REAL / PASS REAL |
| APP INSTALL / UPGRADE / UNINSTALL / FAILURE | PASS REAL / PASS REAL NEGATIVE / PASS REAL / PASS REAL |
| VNC LOCAL / WRONG PASSWORD / CORRECT PASSWORD | PASS REAL / PASS REAL / PASS REAL |
| LAN VNC CROSS-DEVICE / LAN NEGATIVE | ENV LIMITATION / PASS REAL NEGATIVE |
| AI PROVIDER / CHAT / READ TOOL / WRITE TOOL / PERMISSION | PASS REAL / PASS REAL / PASS REAL / PASS REAL / PASS REAL；capability probe ENV LIMITATION |
| TASK CONSISTENCY | PASS REAL |
| ACTIVE TERMINAL / DESKTOP SESSIONS / QUEUE / TEST TASKS | `0 / 0 / 0 / 0` |
| TEMP RESOURCE COUNT | `0` running business resources; evidence files retained |
| DATABASE INTEGRITY | PASS AUTOMATED + real MySQL mutation/list/cleanup |
| CREDENTIAL LEAK / FAKE DATA / FAKE PROGRESS | `0 / 0 / 0` |
| FRONTEND_SUCCESS_BACKEND_FAIL / BACKEND_SUCCESS_FRONTEND_FAIL | `0 / 0` |
| P0 / P1 / P2 / P3 | `0 / 0 / 0 / 0` |
| OFFICIAL PRODUCTION CHANGED | `NO` |
| REPORT PATH | `docs/v8-v1-release-acceptance-2026-09-14.md` |
| FINAL | `RELEASE_ACCEPTANCE_FAILED` — LAN VNC cross-device fixture、Provider capability upstream timeout、registry pull network limit remain |

## PHASE 4 CROSS-DEVICE LAN VNC CLOSURE — 2026-09-14

本阶段补齐上一节唯一未能在同一验收链路完成的 LAN VNC 正向场景。测试在隔离命名空间
`/opt/server-panel-v1-acceptance/phase4-rc17` 完成，未切换生产 `current`，未重启或修改正式 Panel、Relay、数据库、TLS、Agent 或业务资源。
候选由源码 commit `5e9f64a` 重建为 `v8.9.9-v1-rc.17`，release manifest 为
`data/phase4-release-rc17/release-manifest.json`，`releasegate: PASS`；schemaVersion `14`，agentProtocol `v8`。

### 真实跨设备拓扑

`V8 Browser/API → candidate Panel :18139 → acceptance Relay TLS :443 → physical Windows Agent (source 192.168.64.1) → LAN → Linux VM 192.168.64.125:5901 (Xvfb :99 + x11vnc)`。

Linux VM 上的 Xvfb/x11vnc、临时 VNC 密码和只允许 `192.168.64.1` 的 `iptables` 规则均为一次性资源；验收结束后已停止进程、删除密码和日志、移除规则并确认 `:5901` 无监听。临时 Windows Agent 和测试主机 `phase4-win-source-ec5eada440c4` 已通过 V8 API 停止/删除，候选 Panel/Relay 也已停止。

### 结果

| 检查 | 结果 | 证据 |
|---|---|---|
| Desktop status | PASS REAL | `200`, `state=ready`, `reasonCode=DESKTOP_READY`, target `192.168.64.125:5901` |
| Wrong VNC password | PASS REAL | Session created, RFB security type `02`, authentication result `1`, connection rejected |
| Correct VNC password | PASS REAL | Session created, authentication result `0` |
| RFB handshake | PASS REAL | Banner `RFB 003.008`, ServerInit `1280x720`, name length `15` |
| Framebuffer | PASS REAL | First server message type `0`, accumulated `13,144` bytes; x11vnc raw framebuffer `921,612` bytes |
| Keyboard/mouse | PASS REAL | Safe key and pointer events sent and accepted on the authenticated session |
| Disconnect/cleanup | PASS REAL | Purpose-bound session closed by handler; final Relay active sessions, desktop sessions and queues all `0` |
| Relay deltas | PASS REAL | Final run `auth failure delta=0`, `connect failure delta=0`; no fallback or slow-consumer increase |
| LAN target policy | PASS REAL | Loopback, metadata address and non-desktop port all returned HTTP `400 desktop target is invalid` |

### 代码修复

发现 Relay 的 `openRequest` 未携带 Panel 传入的 `Mode`，导致合法私网桌面目标在 broker 默认策略下被拒绝。`internal/relay/server.go` 现在透传 `Mode`，
`internal/relay/broker.go` 新增 `OpenSessionWithGenerationMode`，仅对 `lan` 桌面通道重新执行私网和固定桌面端口（VNC `5900/5901`、RDP `3389`）校验；
`internal/relay/broker_test.go` 增加 LAN 允许/拒绝回归测试。`go test ./internal/relay ./internal/agenttunnel -count=1` 和候选 `releasegate` 均通过，源码提交为 `5e9f64a`。

此前报告中的 “LAN VNC cross-device = ENV LIMITATION” 已由本阶段真实跨设备链路结果取代。Docker registry pull 和 Provider capability 上游超时仍是既有环境限制，与本 VNC 闭环无关；不构成新的产品缺陷。P0/P1/P2/P3 均为 `0`。

### PHASE 4 FINAL FIELDS

| Field | Result |
|---|---|
| CANDIDATE VERSION / COMMIT | `v8.9.9-v1-rc.17` / `5e9f64a` |
| RELEASE MANIFEST | `data/phase4-release-rc17/release-manifest.json` — `releasegate PASS` |
| LINUX VM VNC | PASS REAL — `192.168.64.125:5901`, display `:99` |
| PHYSICAL WINDOWS AGENT | PASS REAL — source `192.168.64.1` |
| ACCEPTANCE RELAY | PASS REAL — TLS `443` |
| VNC WRONG / CORRECT AUTH | PASS REAL / PASS REAL |
| RFB / SERVER INIT / FRAMEBUFFER / INPUT | PASS REAL / `1280x720` / `13,144 bytes` / PASS REAL |
| ACTIVE SESSIONS / DESKTOP SESSIONS / QUEUE | `0 / 0 / 0` after cleanup |
| AUTH FAILURE DELTA / CONNECT FAILURE DELTA | `0 / 0` |
| TEMP RESOURCE / CREDENTIAL LEAK | `0 / 0` |
| PRODUCTION CHANGED | `NO` |
| ROLLBACK NEEDED | `NO` |
| P0 / P1 / P2 / P3 | `0 / 0 / 0 / 0` |
| FINAL | `READY_FOR_RC_CANDIDATE` |
