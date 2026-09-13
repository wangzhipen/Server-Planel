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
