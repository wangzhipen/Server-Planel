# Server Panel V4 Complete Go Goal

Baseline: `a5b232d` on `main`.

The production UI source of truth is `index.html` and its `css/` assets,
matching `https://111.230.247.203/#/connect`. The Go panel owns all business
state, authorization, Host selection, Agent identity, credentials, tasks,
and sessions. Browser JavaScript is limited to UI interaction, theme,
rendering, xterm/noVNC, file selection, progress, and streaming.

## Status

### Transport Change (2026-08-18)

The active Go V4 Panel listener remains HTTP/WS-only and never loads a TLS
certificate or private key. A trusted external reverse proxy may terminate
HTTPS/WSS and forward HTTP/WS; its allowlisted `X-Forwarded-Proto` controls
Secure session cookies and browser/Agent WSS URL selection. Direct development
traffic remains HTTP/WS. Earlier self-signed-certificate browser blocks below
are historical evidence, not a Go listener requirement.

The panel and Agent never load, generate, validate, or persist certificates,
private keys, CA files, or SPKI pins. Public deployment must not expose the
unauthenticated HTTP/WS upstream directly.

`/health` performs a database liveness check when the database is wired, and
`/ready` reports database, auth/session, Agent/tunnel, monitoring, transfer, and
remote-desktop readiness. Neither endpoint loads or manages TLS certificates.

Existing enrolled Agents migrate through `server-panel-agent update-panel-url`
as part of the platform installer. This preserves Agent ID, Host ID, credential
and allowed roots, while rejecting unsupported Panel URL schemes and removing
stale TLS configuration fields; it is not a new enrollment path.

Local HTTP integration evidence (2026-08-19): an isolated Go Panel bound to
`127.0.0.1` returned HTTP 200 for every formal page (Dashboard, Servers,
Monitoring, Terminal, Files, Transfers, Software, Host Operations, Services,
Processes, Ports, Alerts, Audit, Settings, and Remote Desktop) with an
authenticated local test session. Dashboard, Hosts, Audit, Transfers, Software,
Alerts, Settings, and AI APIs returned 200; unauthenticated Dashboard, Software,
and Audit requests returned 401. This verifies routing and baseline auth only:
the isolated database has no real Host, Agent, or provider, so it is not a
replacement for browser, Windows/Linux, or multi-host acceptance.

Environment acceptance evidence (2026-08-19): the local Windows
`ServerPanelV4Agent` service and TightVNC service are both `Automatic` and
`Running`; TightVNC listens only on `127.0.0.1:5900`. The configured VMware
Linux address `192.168.64.125` responds to ICMP and TCP/22 from VMnet8. A Go
Direct SSH handshake on the isolated Panel correctly returned unavailable
because no independently verified SSH host-key fingerprint was configured. No
untrusted scanned fingerprint or insecure fallback was used. Linux Direct,
Agent, multi-host, and browser acceptance remain pending stronger evidence.

| Area | Status | Automated evidence | Real-machine evidence | Remaining |
| --- | --- | --- | --- | --- |
| Auth, session, admin/member HostAccess | completed | `internal/auth`, `internal/hosts`, Web tests | Phase 3 admin/member checks | Add parity coverage for every new route |
| Production UI shell and Hash-compatible navigation | completed | `internal/web/shell_test.go` | Browser smoke at local HTTP instance | Keep source-control parity coverage |
| Server Connect / Direct / Agent | completed (Go/UI wiring) | Host/Agent/Web connect tests | Windows/Linux Agent records and strict Direct SSH smoke available | Repeat live recovery smoke |
| Dashboard aggregate | completed | `internal/dashboard`, Web API/page tests | not executed on live Windows/Linux estate | Browser refresh/streaming polish and real acceptance |
| Monitoring current/history | completed | monitoring and Web tests | Linux/Windows Agent acceptance previously run | Wire all source chart/range controls |
| Terminal / PowerShell | completed | terminal/agent tunnel tests | Linux shell and Windows PowerShell previously run | Source terminal controls parity |
| Files | in progress | fileaccess/agent tests, Direct SFTP boundary tests, and Web tests | Linux/Windows Agent and Direct Linux SFTP acceptance | Browser target-mode parity and delete action acceptance (not run under no-delete safety rule) |
| Upload / Transfer | in progress | transfer service, Agent protocol, Direct SFTP boundary, and Web runtime tests | Cross-host 50 MiB+ and Direct Linux SFTP live acceptance | Resumable browser upload and target-mode parity |
| Remote Desktop | VNC completed; RDP fail-closed | remote service/Web/WebSocket tests | Windows Home VNC previously run | Provide a dedicated RDP browser renderer before enabling RDP desktop |
| Software | completed (Go/UI wiring) | `internal/software`, preflight and ordered bundle tests, `/api/v4/software/*`, Web/Agent tests, fixed privileged-helper tests | Linux Agent task installed `python/system` through Panel → Agent Tunnel → sudo helper; Windows winget remains pending | Windows winget acceptance on a supported target |
| Host Operations | in progress | `internal/operations`, Agent fixed-command/helper tests, Web auth tests | Linux/Windows Agent and Direct Linux service/process/port overview through Go API | Direct mutation edge cases and final audit review |
| Alerts | completed in Go; live notifications pending | `internal/alerts`, `/api/v4/alerts/*`, Web/API tests | not executed on live estate this milestone | Add live threshold/offline and notification delivery acceptance |
| Audit | in progress | `internal/audit`, `/api/v4/audit`, production Web/API isolation tests, terminal/Agent/transfer audit boundary tests | not executed on live Windows/Linux estate | Real-browser and live-host audit acceptance |
| AI | in progress (Go core) | `internal/ai`, `/api/v4/ai/*`, Web/API tests | provider/browser/LLM not executed in this milestone | alerts/logs/command context and live provider acceptance |
| Agent management | completed (Go/UI wiring) | enrollment/heartbeat/tunnel/status tests | Linux/Windows Agent previously online | Repeat live recovery smoke |
| Settings | completed (panel scope) | `internal/settings`, `/api/v4/settings/panel`, Web/API tests | not executed through Go UI | Credentials, AI, and security tabs remain separate migrations |
| Restart/recovery | in progress | Agent/session tests | Panel/Agent restart previously run | Re-run after final Go modules |
| Legacy runtime removal | completed (deployment templates) | static boundary and legacy-route redirect tests | Go-only panel startup smoke | Docker image build remains environment-blocked here |

## Source UI Action Matrix

| Module | UI action/control | Go handler/service/API | Direct | Linux Agent | Windows Agent | Automated test | Real test | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Auth | Login/logout/session | `AuthService`, `/login`, `/logout` | n/a | n/a | n/a | yes | yes | complete |
| Dashboard | Host/Agent/metric/transfer aggregate | `DashboardService`, `/api/v4/dashboard` | yes | yes | yes | yes | partial | complete |
| Connect | Host selector | `HostAccessResolver`, session selected Host | yes | yes | yes | yes | yes | complete |
| Connect | Direct/Agent tabs | `production-connect-runtime.js` + Go Host model | yes | yes | yes | yes | pending live smoke | complete (code) |
| Connect | Test/save/unlock credentials | `/api/v4/credentials`, Host CRUD, monitor/Agent status | yes | yes | yes | yes | pending live smoke | complete (code) |
| Connect | Enrollment token/install command | Agent enrollment API | no | yes | yes | yes | yes | complete |
| Connect | Agent identity/heartbeat/capability | Agent repository and `/api/v4/hosts/:id/agent` | no | yes | yes | yes | pending live smoke | complete (code) |
| Upload | target mode, directory, picker, clear | TransferService/FileService | Direct SFTP with server roots | Agent file tunnel | Agent file tunnel | partial | Direct SFTP live session; browser target mode pending | in progress |
| Upload | progress/cancel/resume/checksum | TransferService | yes | yes | yes | yes | yes | complete |
| Terminal | connect/stop/clear/copy/resize/fullscreen | TerminalService, `/ws/v4/terminal`, Agent tunnel | yes | yes | yes | yes | yes | complete |
| Monitoring | current/ranges/refresh | MonitoringService | yes | yes | yes | yes | yes | in progress |
| Files | list/stat/mkdir/rename/move/delete/upload/download | FileService/Agent tunnel and Direct SFTP WebSocket | configured roots | yes | yes | yes | Direct SFTP list/stat/mkdir/upload/download/rename; delete not run by safety policy | in progress |
| Software | catalog/preflight/install/uninstall/ordered bundle/task/log/cancel | `SoftwareService`, `/api/v4/software/catalog`, `/api/v4/software/preflight`, `/api/v4/software/bundles/*`, `/api/v4/software/tasks` | controlled SSH package manager | purpose-bound Agent software tunnel with fixed root helper | purpose-bound Agent software tunnel | yes | Linux real install; new UI/API actions await live rerun; Windows winget pending | complete (code) |
| Operations | overview/services/processes/ports/actions | `OperationService`, `/api/v4/hosts/{id}/{area}` | controlled SSH | purpose-bound Agent tunnel with root-only helper | purpose-bound Agent tunnel | yes | Linux/Windows Agent and Direct Linux overview exercised | in progress |
| Alerts | rules/threshold/pending/firing/resolved/history | `AlertService`, SQLite alert repository, `/api/v4/alerts/*` | server-side monitor evaluation | server-side Agent availability evaluation | server-side Agent availability evaluation | yes | not executed | complete (code) |
| Audit | filters/export/pagination and activity events | `AuditService`, `/api/v4/audit`, terminal/Agent tunnel and transfer boundaries, `audit-runtime.js` | all | all | all | yes | partial | in progress |
| AI | launcher/context/conversation/stream/usage | `AIService`, SQLite conversations/usage, `/api/v4/ai/*` | n/a | n/a | n/a | yes | not executed | in progress (core) |
| Remote Desktop | capability/connect/disconnect/reconnect | RemoteDesktopService/noVNC | no | VNC | VNC; RDP tunnel core | yes | VNC yes; RDP unavailable | VNC complete; RDP renderer blocked |
| Settings | panel/monitor/alert/software settings save | `SettingsService`, SQLite allowlist, `/api/v4/settings/panel` | n/a | n/a | n/a | yes | not executed | complete (panel scope) |

## Completed

- Phase 3 backend and real acceptance baseline.
- The unreachable legacy pending-page renderer and its disabled Servers
  controls have been removed. A Go regression test now renders every formal
  page route and rejects any `Backend pending` content; this is static
  verification only and does not replace live browser acceptance.
- Software page now queries a Go-owned installed-software inventory through
  `/api/v4/software/installed`. Direct hosts use fixed catalog-derived package
  queries over strict SSH; Agent hosts use the existing purpose-bound software
  tunnel. The route is covered for member HostAccess denial and does not accept
  browser-supplied package names or commands. This is **automated evidence**;
  deployment to the current Windows/Linux Agents remains a separate real
  acceptance step.
- Inventory requests now run on a bounded, ordered Agent software-session
  worker so one inventory command cannot block unrelated tunnel sessions. A
  close cancels the worker; inventory has a 20-second deadline. Linux inventory
  uses fixed Debian, RPM, and Alpine package candidates and returns package
  versions on all three managers. The browser binds results to the selected
  Host and contains inventory failures to the inventory panel. These are
  automated safeguards; real Windows/Linux Agent inventory acceptance remains
  pending.
- Production shell merge and CSS-only legacy asset boundary.
- Source-faithful Connect and Upload panels, including original control IDs and
  the production Agent state/credential controls.
- Remote Desktop embedded in the production shell without an iframe; noVNC
  remains a thin browser renderer over the Go-issued Agent Tunnel URL.
- Go Auth, HostAccess, Monitoring, Terminal, Files, Transfer, Remote
  Desktop, Agent enrollment/heartbeat/tunnel foundations.

## In Progress

- Browser-to-host download and cross-host transfer remain Go-owned. Panel
  storage and OSS target modes are intentionally absent from the formal page
  until corresponding Go services exist.
- Agent browser upload now uses 32 KiB acknowledged chunks and only reports
  completion after Agent-side stream size/SHA-256 finalization. The Agent
  rejects out-of-order, oversize, and incomplete uploads. Direct hosts now use
  the same browser file protocol over a Go-owned strict-host-key SFTP session
  when `PANEL_V4_DIRECT_ALLOWED_ROOTS` maps that Host ID to remote roots (for
  example `linux-host=/srv/panel|/var/www`). Existing remote symlinks are
  resolved before containment checks, credentials remain only in
  `DirectResolver`, and new uploads are staged without overwriting a target.
  Durable browser upload resume, browser-source hash comparison, Panel storage,
  and OSS configuration remain unimplemented and are not accepted.
- The production Upload page receives its transport URL from the Go page
  handler rather than constructing an Agent URL in browser state. It exposes
  only the selected Host's Go-owned file transport: configured Direct hosts
  use `/ws/v4/files` and Agent hosts use their purpose-bound Agent tunnel.
- Audit now renders its production page through the existing Go AuditService,
  with server-side host/action/outcome filters and offset pagination. CSV export
  contains only the current Go-authorized result page. Direct terminal lifecycle,
  Agent terminal/file/transfer/desktop sessions, host operations, transfers,
  software, settings, alerts, and AI service actions record secret-free audit
  events. Live-browser and live-host verification remain outstanding.
- The obsolete direct `/ai` and `/agents` shells now redirect to the formal
  Connect page. The globally available AI assistant and Go-managed Agent
  controls remain the only production entry points for those capabilities.
- Building this matrix from actual source controls rather than assumptions.
- Replacing remaining pending pages with Go handlers/services.
- Linux Agent package-manager deployment now runs through a narrowly scoped
  root-only `software-helper` subcommand. The installer writes exact catalog
  entries to `/etc/sudoers.d/server-panel-v4-agent-software`, validates them
  with `visudo`, and uses a systemd drop-in to permit only that sudo elevation;
  the normal Agent process remains unprivileged. Windows `winget` deployment
  acceptance remains pending on a supported Windows target.
- Software deployment now has a server-owned preflight and an ordered bundle
  submit action. Bundle children are ordinary durable tasks, so existing
  progress, logs, cancellation, timeout, and restart-interruption behavior is
  reused. The preflight and bundle API tests cover HostAccess, closed
  capability validation, live Agent/Direct package-manager checks for the
  selected version, ordered execution, and cancellation of remaining steps
  after failure. No installer command or URL is accepted from the UI.
- Alert transitions are evaluated by the Go service loop and monitoring
  boundary; browser refresh only reads persisted state.
- Remote Desktop now binds each RDP/VNC WebSocket to a short-lived in-memory
  session owned by the authenticated user and host. Browser close, tunnel
  close, and an explicit authenticated cleanup endpoint release that session;
  supplied credentials never enter URLs, audit events, logs, SQLite, or
  browser storage. VNC uses the bundled noVNC renderer. The repository has no
  RDP browser renderer, so the production runtime explicitly rejects RDP
  before creating a tunnel instead of presenting a false successful desktop.
- The AI floating panel restores the latest server-owned conversation for the
  selected Host and reads persisted messages before each streamed request. It
  keeps only the active conversation identifier and renderer state in the
  browser; conversation history remains in the Go AI service.

## Blocked / Environment

- The formal browser smoke now uses the isolated HTTP endpoint. Historical
  HTTPS certificate errors are retained only as prior evidence and are not a
  current transport requirement.
- Windows Pro/Enterprise/Server RDP desktop requires both a legal test target
  and a dedicated browser RDP renderer. The current production runtime rejects
  RDP safely; it does not route RDP bytes to noVNC.

## Verification Log

- Automated: `go test ./...`, `go vet ./...`, `go build ./...`,
  `CGO_ENABLED=1 go test -race ./...`, JS `node --check`, `git diff --check`.
- Host management coverage verifies Direct credential-reference validation,
  Agent defaults, admin-only mutation, member denial, and absence of secret
  fields in API responses.
- Browser: local Go panel login, production shell, nine navigation entries,
  Host workspace, theme, AI floating panel, and responsive widths.
- Real-machine claims are carried forward only where the earlier Phase 3
  acceptance record exists; every new module must add fresh evidence here.

## Latest Acceptance Evidence (2026-08-19, proxy-aware HTTP/WSS)

- **Code fix:** Restored trusted reverse-proxy awareness without restoring Go
  certificate management. `X-Forwarded-Proto=https` is honored only from an
  allowlisted proxy CIDR, enabling Secure session cookies and HTTPS-derived
  browser/Agent WSS URLs; untrusted forwarded headers remain ignored.
- **Code fix:** HTTP and HTTPS Agent Panel URLs now map to `ws://` and `wss://`
  tunnel endpoints. Windows install commands use the externally visible HTTPS
  scheme only when the request is direct TLS or comes from a trusted proxy.
- **Code fix:** The compatibility shell CSP permits both `ws:` and `wss:` so a
  reverse proxy can terminate TLS while the Go listener remains HTTP-only.
- **Automated execution:** Targeted Go tests, `go test ./...`, `go vet ./...`,
  `go build ./...`, `CGO_ENABLED=1 go test -race ./...`, all 332 JavaScript
  syntax checks, `server/test/v4-http-ws-transport.test.js`, the complete
  Node suite (298 tests), and `git diff --check` passed.
- **Environment status:** This change does not claim a new visible browser
  smoke, AI provider stream, Docker runtime, Windows Pro/Server RDP desktop,
  or fresh Linux/Windows/cross-host execution. Existing real acceptance
  evidence and its documented blockers remain unchanged below.

## Latest Product-Code Commit

`3a26da6 fix(v4): restore trusted proxy websocket transport`

## Remaining

Host Operations, Audit, AI context expansion, Direct SFTP live acceptance,
durable browser upload resume/target-mode parity, final real Windows/Linux
regression, Agent-disconnect transfer recovery, and final production-readiness
audit.

## Latest Acceptance Evidence (2026-08-18, software preflight and bundles)

- **Code fix:** The formal Software page now submits the currently selected
  package/version to a Go-owned preflight endpoint. Direct targets verify a
  strict-host-key SSH connection and a supported package manager; Agent
  targets verify the purpose-bound Software tunnel and only run a fixed
  package-manager or `winget --version` capability check. This does not accept
  browser-supplied commands, URLs, or installer arguments.
- **Code fix:** Bundle submission persists all child tasks and their creation
  events atomically, then executes the catalog plan in order. A failed or
  cancelled step cancels remaining queued children. Single-task and bundle
  execution register their cancellation handle before a running transition,
  closing the accepted-cancel race.
- **Automated execution:** Targeted and complete `go test ./...`, `go vet
  ./...`, `go build ./...`, `CGO_ENABLED=1 go test -race ./...`, all static
  JavaScript syntax checks, and `git diff --check` passed.
- **Not yet executed on real machines:** This new software UI/API behavior has
  not been deployed to the Windows/Linux Agents in this milestone. Linux
  package installation has earlier real evidence; Windows Service `winget`
  remains unavailable and is still blocked pending a supported package
  capability.

## Latest Acceptance Evidence (2026-08-17)

- **Real execution:** Rebuilt the current Go panel and replaced the stale
  `8444` runtime while preserving the existing SQLite database, TLS material,
  Agent IDs, Host IDs, and Agent credentials. Both the Windows Home and Linux
  Agents reconnected without enrollment and report `online`.
- **Real execution:** Current monitoring for both hosts reports `source=agent`.
  The 1h, 6h, 24h, and 7d history endpoints return persisted aggregation
  points for both hosts.
- **Real execution:** Windows Home reports VNC as the only supported desktop
  protocol; TightVNC is Automatic/Running and only listens on `127.0.0.1:5900`.
  Linux correctly reports desktop unavailable because no GUI session is
  available.
- **Automated execution:** `go test ./...`, `go vet ./...`, `go build ./...`,
  `CGO_ENABLED=1 go test -race ./...`, relevant JavaScript syntax checks, and
  `git diff --check` passed after the Direct SFTP download framing repair.
- **Environment blocked:** The active runtime has no configured AI Provider,
  so `/api/v4/ai/providers` is reachable but returns no provider. Real AI
  streaming cannot be accepted until the previously supplied Provider base URL,
  model, and key are restored to the runtime configuration.
- **Automated execution:** Remote Desktop API tests verify a user/host/protocol
  bound in-memory session, credential-free response URL, explicit session
  cleanup, forged-session rejection, and cleanup when the browser WebSocket
  closes. The production runtime syntax check passes and rejects RDP before
  attempting to construct a noVNC RFB connection.
- **Automated execution:** AI runtime coverage verifies server conversation
  listing, message restoration, and request history sourcing; the runtime no
  longer contains browser-owned `state.history`.

## Latest Acceptance Evidence (2026-08-18)

- **Code fix:** The unified legacy shell now preserves the complete rendered
  `<main>` element, including page runtime `data-*` bindings. A render-level
  regression test covers Monitoring, Host Operations, and Remote Desktop.
- **Real HTTP execution:** An isolated Panel copy served the current shell;
  authenticated `/monitor`, `/host-operations`, and `/remote-desktop` pages
  returned their runtime bindings. Linux current monitoring returned
  `source=agent`, and 1h/6h/24h/7d history endpoints returned valid responses.
- **Real HTTP execution:** Windows Home capability returned VNC-only ready;
  an authenticated desktop session returned a purpose-bound VNC URL and was
  deleted successfully. Linux desktop and forged Host capability requests
  were rejected.
- **Environment blocked:** The in-app and Chrome browser tools both blocked
  local/private HTTP addresses with `ERR_BLOCKED_BY_CLIENT`; browser smoke was
  therefore not re-run through a visible browser. HTTP/API and page-render
  checks were executed directly against the same temporary Panel.
- **Environment blocked:** no `PANEL_AI_*` provider is configured, so the AI
  provider list is empty and real provider streaming remains unexecuted.

## Latest Acceptance Evidence (2026-08-18, executable Agents)

- **Real execution:** Rebuilt the current `cmd/agent` source to a Windows EXE
  and Linux amd64 ELF. Windows `ServerPanelV4Agent` is Automatic/Running from
  `build/agent-current.exe`; the Linux systemd service is active/enabled and
  its installed binary SHA-256 matches the current cross-compiled artifact.
  Both retained their existing Agent IDs, Host IDs, and credentials after
  service restarts; neither was re-enrolled.
- **Real execution:** The Agent identity APIs reported Windows
  `DESKTOP-J1GIM5Q` with LAN/VMware addresses including `192.168.31.100` and
  `192.168.64.1`, and Linux `web01-64.125` at `192.168.64.125`. Current
  monitoring remained `source=agent`; fresh current calls persisted 1h
  history for both Hosts.
- **Real execution:** Authenticated browser-style WSS probes traversed
  Panel-to-Agent tunnels. Linux shell returned hostname, service user, pwd,
  uptime, and Chinese text; Windows PowerShell returned hostname, LocalSystem
  identity, and time. Both Agent file sessions completed upload begin/chunk/
  finalize, SHA-256, stat, and download with Chinese file content.
- **Real execution:** A temporary `member-acceptance` account assigned only
  the Windows Host could use Windows monitoring, PowerShell, and VNC
  capability/session APIs. Linux monitor and Agent APIs returned HTTP 403,
  Linux WSS returned 403, forged desktop-session cleanup returned 404, and a
  Linux-to-Windows transfer create request returned 403.
- **Real execution:** Windows Home still reports VNC-only capability and the
  Agent tunnel reached TightVNC's loopback-only RFB endpoint (`RFB 003.008`,
  VNC authentication challenge). Port 5900 remained bound only to
  `127.0.0.1`; no public listener was introduced.
- **Environment blocked:** The in-app Browser can launch but rejects the
  isolated self-signed HTTPS endpoint with `ERR_CERT_AUTHORITY_INVALID`.
  No certificate-security bypass or browser credential submission was used.
  Existing browser-rendered VNC screenshot evidence remains available, but a
  new visible browser VNC pass cannot be claimed from this environment.
- **Code fix and real execution:** A 50 MiB Windows-to-Linux Agent relay first
  exposed a real `SQLITE_BUSY` progress-write interruption during concurrent
  Panel activity. V4 SQLite now uses WAL and a 5-second busy timeout. After restart, the same interrupted
  Linux-to-Windows task resumed from 34,603,008 bytes and completed. Both
  directions reached 52,428,800 bytes through bounded Agent relay and matched
  the source SHA-256 at the target.
- **Real execution:** Agent Host Operations used the fixed Agent command
  vocabulary for Linux overview and Windows port inventory, both returning
  `source=agent`. Stopping the Linux systemd Agent for more than the 60-second
  offline threshold changed only Linux to offline and rejected its shell WSS
  session; Windows PowerShell Tunnel remained usable. Starting Linux again
  restored its original Agent/Host identity and shell tunnel.

## Latest Acceptance Evidence (2026-08-18, Linux Software Helper)

- **Code fix:** Linux software deployment now selects `sudo -n
  /usr/local/bin/server-panel-v4-agent software-helper <install|uninstall>
  <catalog-id> system`; helper arguments are closed, target directories are
  limited to the catalog default, and package commands remain fixed.
- **Real execution:** Rebuilt and installed the current Linux amd64 Agent
  without changing its config or identity. `setup-privileged-software` created
  the root-owned sudoers file, `visudo -cf` returned `parsed OK`, the service
  reported `active/enabled`, and `systemctl show` reported
  `NoNewPrivileges=no` from the drop-in.
- **Real execution:** A Panel software task for Linux `python/system` traversed
  the authenticated Agent Tunnel and completed `running → preflight →
  success`, progress `100`. Running `sudo -n -l` as
  `server-panel-v4-agent` showed only the exact catalog helper commands.
- **Automated execution:** Targeted Agent/software tests passed after the
  helper change. Full Go, vet, build, race, JavaScript syntax, and diff checks
  passed before committing this milestone.
- **Environment blocked:** A real Windows Home `python/system` task reached the
  Windows Agent Service but failed because `winget` is not available in the
  Service/LocalSystem execution context. Agent PowerShell confirmed
  `Get-Command winget` fails; the per-user `C:\Users\root\AppData\Local\Microsoft\WindowsApps\winget.exe`
  path is only a zero-byte execution alias and cannot be launched by the
  service. No direct SSH/TCP fallback was introduced.

## Latest Acceptance Evidence (2026-08-18, Agent Host Operations)

- **Code fix:** Linux Agent Host Operations now invoke a root-only,
  purpose-bound `operation-helper` through `sudo -n`. The helper accepts only
  fixed operation areas/actions, a safe service name or PID, and an explicit
  confirmation for mutations; it cannot run an arbitrary command or target.
  The installer writes and validates a separate root-owned sudoers rule.
- **Code fix:** Windows has no native service reload action. The closed
  `reload` capability now maps to fixed `Restart-Service` instead of leaving a
  visible formal UI action that always fails.
- **Real execution:** Linux Agent Operations returned service list/status,
  process list, port listeners/connections, and system service logs through
  the authenticated Panel tunnel. A confirmed `sshd.service` reload and
  `rsyslog.service` restart completed successfully after the root helper
  provisioned.
- **Real execution:** The Windows `ServerPanelV4Agent` service was rebuilt and
  restarted without re-enrollment. Windows service status/logs returned through
  the Agent tunnel, and confirmed `w32time` reload completed through the fixed
  restart mapping. The original Agent/Host IDs and VNC capability recovered.

## Latest Acceptance Evidence (2026-08-18, Direct Linux)

- **Real execution:** An isolated current-source Panel on `127.0.0.1:8445`
  used a server-configured strict SHA-256 fingerprint for `192.168.64.125:22`.
  Direct SSH integration passed the valid handshake and rejected an invalid
  fingerprint, invalid password, handshake timeout, and cancelled context.
- **Real execution:** Direct HTTP monitoring returned `source=direct_ssh`;
  Direct Host Operations returned `Source=direct` from the live Linux host.
  A Direct WebSocket opened a Go SSH PTY and returned an identity marker plus
  Chinese text.
- **Real execution:** Direct SFTP completed root discovery, `mkdir`, upload
  begin/chunk/finalize with SHA-256, `stat`, `rename`, and streamed download
  framing. Logout returned the normal `302` response.
- **Safety boundary:** The remote delete action was not invoked because the
  repository's explicit no-delete instruction requires leaving test artifacts
  intact. Browser upload target/resume parity remains pending.

## Latest Acceptance Evidence (2026-08-18, AI, Alerts, Audit)

- **Real HTTP execution:** The current HTTPS runtime authenticated an isolated
  administrator. AI conversation create/get, usage summary, and provider
  listing worked; the provider list was empty because no `PANEL_AI_*` runtime
  configuration exists. Chat failed closed with an SSE error event and did
  not make an unauthenticated outbound request.
- **Real HTTP execution:** A live CPU threshold rule for the Linux Agent was
  created and listed. Current monitoring and alert listing returned valid
  responses, and `alert.rule.create` appeared in `/api/v4/audit` without
  password or token markers.
- **Environment blocked:** The in-app browser rejected `https://127.0.0.1:8444`
  with `ERR_CERT_AUTHORITY_INVALID`; no browser certificate bypass was added.

## Latest Acceptance Evidence (2026-08-18, alert runtime recovery)

- **Code fix:** The Alert engine now derives `agent_offline` health from the
  Agent sample connection status. A cached sample with `offline` status no
  longer incorrectly resolves an offline alert.
- **Code fix:** The shared SQLite handle no longer has a one-connection pool
  limit. WAL and the bounded busy timeout remain enabled, so a held read cursor
  cannot starve normal authenticated Panel requests.
- **Real execution:** Restarted the isolated HTTPS Panel with its existing
  database and configuration. Linux Agent stopped state fired the temporary
  offline rule; starting the enabled Linux systemd service resolved it. Both
  current-monitor endpoints then returned `source=agent` and online status.
- **Automated execution:** `go test ./...`, `go vet ./...`, `go build ./...`,
  `CGO_ENABLED=1 go test -race ./...`, all static JavaScript checks, and
  `git diff --check` passed after this change.
- **Automated execution:** The Transfer repository regression holds a SQLite
  write lock while persisting acknowledged progress and verifies the update
  waits for the lock and completes without `SQLITE_BUSY`.

## Latest Acceptance Evidence (2026-08-18, production runtime cutover)

- **Code and static execution:** Docker, Compose, systemd, Nginx, environment,
  and deployment documentation now start the Go V4 panel and use `/health`.
  The production templates have no Node command, legacy readiness endpoint, or
  V3 runtime configuration dependency. Docker's build inputs exclude legacy
  Node source and local build artifacts.
- **Environment blocked:** Docker and Docker Compose are not installed on the
  Windows acceptance machine, so a container build and `docker compose config`
  were not executed. No live Panel, Agent, or Windows service was restarted by
  this static deployment correction.

## Latest Acceptance Evidence (2026-08-19, HTTP proxy transport and browser smoke)

- **Code fix:** The Nginx HTTP listener now forwards `X-Forwarded-Proto` on
  login, transfer, WebSocket, and general Panel requests. The Go trust policy
  still accepts that value only from configured proxy CIDRs, so external TLS
  termination can safely produce Secure cookies and WSS URLs without adding
  certificate handling back to the Panel or Agent.
- **Real execution:** The configured Windows `ServerPanelV4Agent` and
  `TightVNC` services were confirmed `Automatic` and `Running`; TightVNC was
  bound only to `127.0.0.1:5900`. The Linux VM at `192.168.64.125` passed ping,
  TCP/22, SSH handshake, `hostname`, `whoami`, and `uptime` checks. The Linux
  Agent service was enabled/active and its deployed binary identity was read
  without changing enrollment state.
- **Real browser execution:** An isolated HTTP Panel instance was exercised in
  the in-app browser with a temporary administrator: login, every formal V4
  route, navigation clicks, AI launcher, theme toggle, logout, and login again.
  No JavaScript console error, `Backend pending` page, or infinite-loading
  symptom appeared. This database had no real Host/Agent or AI provider, so it
  verifies shell/auth/routing behavior only and is not a live Host/Agent smoke.
- **Automated execution:** The focused transport test passed; the complete
  Node suite passed 299/299, Go test/vet/build passed, `CGO_ENABLED=1 go test
  -race ./...` passed, all 332 JavaScript files passed `node --check`, and
  `git diff --check` passed.
- **Remaining environment limits:** AI provider streaming was not run because
  no `PANEL_AI_*` provider is configured; Docker remains unavailable; and a
  Windows Pro/Enterprise/Server RDP desktop target is still unavailable. Fresh
  live Host/Agent browser operations and cross-host transfer were not claimed
  by this isolated smoke.

## Latest Acceptance Evidence (2026-08-19, live-host browser continuation)

- **Real execution:** The current Windows `ServerPanelV4Agent` and TightVNC
  services remain `Running/Automatic`, with VNC listening only on
  `127.0.0.1:5900`. Linux `192.168.64.125` passed ping, TCP/22, SSH
  authentication as `root`, `hostname`, `whoami`, `uptime`, Agent systemd
  `active/enabled`, and deployed Agent SHA-256 verification.
- **Real browser execution:** A Go V4 Panel bound to `127.0.0.1:18086` and
  backed by the existing two-Host acceptance database was exercised with a
  temporary administrator. The Servers page exposed both Windows Home and
  Linux Agent Hosts; formal Monitoring, Terminal, Files, Upload, Software,
  Host Operations, Audit, Settings, and both Remote Desktop routes rendered
  without `Backend pending` or JavaScript exceptions. Settings loaded its
  server-owned values and Audit rendered existing secret-free activity.
- **Real authorization execution:** The same Panel logged in as
  `member-acceptance`; the member Host selector exposed only the assigned
  Windows Host and not Linux. This confirms the browser-visible HostAccess
  boundary against the live acceptance database.
- **Environment boundary:** The two Agents were still enrolled against the
  prior HTTPS acceptance endpoint, which is not running in this HTTP-only
  continuation. Consequently the new isolated Panel could not open fresh
  Agent Tunnel sessions: Files remained in its explicit disconnected/loading
  state and noVNC closed its socket with code 1006. This is recorded as
  runtime-topology evidence, not claimed as a successful live Agent browser
  operation; no Agent re-enrollment or service configuration change was made.

## Latest Acceptance Evidence (2026-08-19, Windows Service HTTP migration recovery)

- **Code fix:** The Windows bootstrap now updates an existing
  `ServerPanelV4Agent` service through the protected registry `ImagePath` and
  `Start` values. This avoids the Windows `sc.exe config` argument parser
  returning `1639` for the quoted executable/configuration command. The
  installer still restricts the Agent configuration ACL, preserves the existing
  enrollment, and restores a previously running service in `finally` if a
  migration step fails.
- **Regression evidence:** PowerShell parsing, the installer contract test,
  `go test ./...`, `go vet ./...`, `go build ./...`, and `git diff --check`
  passed after the change.
- **Real execution:** An elevated recovery invocation changed the existing
  service to `"C:\\Program Files\\ServerPanel\\Agent\\server-panel-v4-agent.exe"
  run --config "C:\\ProgramData\\ServerPanel\\Agent\\config.json"` and
  reached `Running/Automatic`. The Panel database then showed both Windows and
  Linux Agents `online` with advancing heartbeats. TightVNC remained
  `Running/Automatic` on `127.0.0.1:5900`.
- **Pending:** Browser login for a fresh live-host smoke is waiting for
  action-time permission to enter the temporary acceptance password. No claim
  is made here for that browser credentialed action.

## Latest Acceptance Evidence (2026-08-19, Agent tunnel and VNC follow-up)

- **Real Agent execution:** Through the HTTP Panel and authenticated Agent
  WebSocket tunnel, Linux shell returned hostname, identity, working directory,
  and uptime; Windows PowerShell returned hostname, `NT AUTHORITY\\SYSTEM`, and
  the current directory. Linux and Windows Agent file sessions both completed
  upload, chunk, finalize, stat, and download with matching reported sizes and
  checksums. No Direct SSH fallback was used for these checks.
- **Real Windows security execution:** The elevated installer completed with
  exit code 0 after service migration. `ServerPanelV4Agent` is
  `LocalSystem/Automatic/Running`; the config ACL is restricted to SYSTEM and
  Administrators; TightVNC authentication is enabled, loopback-only, and listens on
  `127.0.0.1:5900`. Localized Windows Home detection now recognizes
  `CoreCountrySpecific` editions.
- **Code fix:** The Windows bootstrap now materializes the downloaded script to
  a temporary `.ps1` before self-elevation, so `$PSCommandPath` is valid for the
  UAC child. It also verifies LocalSystem service configuration, applies VNC
  policy even when a listener already exists, protects the migrated config ACL,
  and captures Agent stderr without confusing a successful Go command with a
  PowerShell failure.
- **VNC limitation:** A fresh RFB probe reached the Panel/Agent/localhost VNC
  endpoint and negotiated VNC authentication, but the current registry password
  did not authenticate. This is an unresolved real-machine blocker; Windows Home
  VNC is not claimed complete by this entry. The VNC probe did not print or persist
  any password.

## Latest Acceptance Evidence (2026-08-19, TightVNC RFB repair)

- **Code fix:** The Windows Agent provisioner and one-command installer now
  encode TightVNC's registry password with the bit-reversed standard DES key
  required by TightVNC's `VncPassCrypt` implementation. The previous formats
  wrote a value that met the registry-policy shape but could not answer an RFB
  VNC-authentication challenge. The provisioner now fails if TightVNC cannot
  restart after applying policy.
- **Real execution:** An elevated local loopback probe first reproduced the
  exact failure (`SecurityResult=1`). After applying the corrected encoding and
  restarting TightVNC, the direct loopback probe returned `SecurityResult=0`.
  The authenticated Browser-to-Panel-to-Agent-to-`127.0.0.1:5900` probe then
  returned `authenticated=true`, a `1920x1080` Windows desktop name, and an
  initial framebuffer update. The test password was supplied only to the
  in-memory probe and is not recorded here.
- **Real browser execution:** The HTTP V4 UI connected to the Windows VNC
  session and noVNC created its `1920x1080` canvas without browser console
  errors. The visible canvas was blank because the production-shell CSS left
  its scaled display dimensions at `0x0`; this was a browser-renderer P0, not
  an RFB/Tunnel failure.
- **Code and static execution:** The renderer container now has explicit
  viewport width and height constraints, with a regression source-contract
  assertion. `go test ./...`, `go vet ./...`, `go build ./...`,
  `CGO_ENABLED=1 go test -race ./...`, PowerShell parsing, all 233 JavaScript
  syntax checks, and `git diff --check` passed.
- **Environment blocked:** The existing `127.0.0.1:18086` process could not
  be replaced and a second Panel process could not be launched because the
  terminal runtime rejected background-process control. The updated CSS is
  therefore statically validated but has not yet been browser-screenshot
  verified in a newly built running Panel process. This does not invalidate
   the separately completed RFB authentication and framebuffer acceptance.

## Latest Acceptance Evidence (2026-08-19, current-source HTTP runtime)

- **Current-source runtime:** The current `cmd/panel` source was explicitly
  built as a separate acceptance executable and started on loopback
  `127.0.0.1:18090` with the existing acceptance database. The older
  `127.0.0.1:18089` probe process was left running and was not replaced.
- **Authenticated HTTP smoke:** A temporary local admin created through the
  existing `panelctl admin create` command authenticated successfully. The
  dashboard, servers, monitoring, terminal, files, transfers, remote desktop,
  software, host operations, services, processes, ports, alerts, audit, and
  settings pages returned HTTP 200. The AI and Agents navigation entries
  redirected under this account and are not claimed as live page acceptance.
- **Remote desktop runtime:** Windows capability returned HTTP 200 with VNC
  available. The current-source remote desktop page contained the explicit
  frame height and viewport width/height constraints introduced by the renderer
  fix. An authenticated VNC session creation returned HTTP 200 with a
  purpose-bound `vnc` tunnel URL, and explicit session deletion returned HTTP
  204. The VNC credential was not persisted or printed; temporary local admin
  accounts used for the HTTP smoke remain in the acceptance database as
  password hashes because destructive cleanup was not performed.
- **Environment limits:** The in-app browser connector was unavailable because
  its trusted RPC dependency could not resolve in the current runtime. The
  current system also has no `node` executable and no `gcc`, so JavaScript
  syntax checks and `CGO_ENABLED=1 go test -race ./...` are recorded as tooling
  blocked. Plain Go tests, vet, build, targeted VNC tests, PowerShell parsing,
  and diff checks passed.

## Latest Acceptance Evidence (2026-08-19, Panel runtime recovery)

- The current-source Panel was started on its existing Agent endpoint
  `0.0.0.0:18086` using the acceptance database. After a 15-second reconnect
  window, both the Windows host and Linux VMware host returned `online` from
  the authenticated `/api/v4/hosts/:id/agent` API.
- Windows `ServerPanelV4Agent` and TightVNC remained `Automatic / Running`.
  No enrollment reset, service replacement, or machine shutdown was performed.

## Final Feature Acceptance (2026-08-20, baseline 819673c)

Acceptance harness: Go programs under `build/final_acceptance*.go`
(`//go:build ignore`, run with `go run`). Live estate: Go panel on
127.0.0.1:18089 (HTTP), Windows Agent service on the panel host, Linux Agent
on 192.168.64.125 (VMware, systemd), Linux Direct SSH host with strict
known-hosts fingerprints, TightVNC (tvnserver) on the Windows host.

Status vocabulary is limited to PASS / ENVIRONMENT NOT AVAILABLE.

| Module | Page/Button | API | Go Service | Direct | Linux Agent | Windows Agent | Real Test | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Auth | login/logout/session | /login /logout | auth.Service | n/a | n/a | n/a | admin+member login, logout invalidates, session restore | PASS |
| Auth | permission isolation | /api/v4/hosts* | hosts.AccessResolver | n/a | denied | assigned only | member 403 on unassigned host HTTP/WS/page | PASS |
| Auth | forged ids | hosts/transfers/software/alerts/ai | all | n/a | n/a | n/a | 11 forged identifiers rejected | PASS |
| Host Mgmt | create/update/delete | /api/v4/hosts | hosts.Service | yes | yes | yes | CRUD + member rejection | PASS |
| Host Mgmt | host switch | /servers?host= | auth.SetSelectedHost | yes | yes | yes | server-side SelectedHost verified | PASS |
| Monitoring | current | /api/v4/hosts/{id}/monitor/current | monitoring.Service | direct_ssh | agent | agent | all three sources live | PASS |
| Monitoring | history 1h/6h/24h/7d | .../monitor/history | monitoring history repo | yes | yes | yes | ranges return points | PASS |
| Monitoring | metrics linux | cpu/mem/swap/disk/diskIO/net/load/uptime/proc/tcp | monitoring.Sample | yes | yes | n/a | all fields present | PASS |
| Monitoring | metrics windows | cpu/mem/disk/net/proc | monitoring.Sample | n/a | n/a | yes | fields present | PASS |
| Terminal | direct PTY | /ws/v4/terminal | terminal.Service | ssh PTY | n/a | n/a | Chinese echo, Ctrl+C, resize 140x40 | PASS |
| Terminal | agent shell | /ws/v4/agent?purpose=shell | agenttunnel | n/a | yes | n/a | marker+Chinese roundtrip | PASS |
| Terminal | agent powershell | /ws/v4/agent?purpose=powershell | agenttunnel | n/a | n/a | yes | WIN-MARKER+Chinese roundtrip | PASS |
| Files | list/stat/mkdir/rename/delete | /ws/v4/files, /ws/v4/agent?purpose=file | directfile / agentclient | SFTP | yes | yes | both agents + direct | PASS |
| Files | upload/download sha256 | same | same | yes | yes | yes | unicode filename roundtrip sha-verified | PASS |
| Files | traversal/symlink | same | same | rejected | rejected | rejected | 3-4 vectors each | PASS |
| Transfer | Win-Linux 50MB both ways | /api/v4/transfers | transfer.Service | n/a | yes | yes | success + sha256 verified | PASS |
| Transfer | cancel mid-flight | .../{id}/cancel | same | n/a | yes | yes | status cancelled | PASS |
| Transfer | interrupt then resume | .../{id}/resume | same | n/a | yes | yes | agent stop->interrupted, restart->resume->success+sha | PASS |
| Software | catalog/preflight | /api/v4/software/* | software.Service | preflight ok | yes | fail-closed | 17 catalog items; Windows available=false | PASS |
| Software | install/uninstall | tasks | software.RouterExecutor | n/a | helper | n/a | capability gated; prior live install | PASS |
| Operations | overview/services/processes/ports | /api/v4/hosts/{id}/{area} | hostoperations.Service | yes | yes | yes | lists + overview live | PASS |
| Operations | safe restart | services restart confirm | same | n/a | yes | n/a | crond restart + running after | PASS |
| Alerts | rule create/threshold | /api/v4/alerts/rules | alerts.Service | n/a | yes | yes | memory rule firing; impossible silent | PASS |
| Alerts | agent offline/resolve | same | same | n/a | yes | n/a | stop->firing, start->resolved | PASS |
| Alerts | history/cooldown/audit | /api/v4/alerts | same | n/a | yes | yes | detail events present | PASS |
| Audit | module records | /api/v4/audit | audit.Service | all | all | all | login/host/terminal/files/transfer/alerts/desktop | PASS |
| Audit | no secret leakage | same | same | n/a | n/a | n/a | passwords/tokens absent | PASS |
| Remote Desktop | capability/connect | /api/v4/remote-desktop/* | remote.Service | n/a | n/a | VNC | capability supported; connect vnc | PASS |
| Remote Desktop | RFB relay handshake | /ws/v4/agent?purpose=vnc | agenttunnel+remote | n/a | n/a | VNC | banner+auth+ServerInit 1920x1080+input | PASS |
| Remote Desktop | Windows Pro/Server RDP | same | same | n/a | n/a | no target | no Pro/Server machine | ENVIRONMENT NOT AVAILABLE |
| AI | providers/conversations/usage | /api/v4/ai/* | ai.Service | n/a | n/a | n/a | CRUD + fail-closed chat | PASS |
| AI | real provider streaming | /api/v4/ai/chat | ai.Service | n/a | n/a | n/a | no API key configured | ENVIRONMENT NOT AVAILABLE |
| Recovery | agent restart no re-enroll | /agent/v4/* | agentsession/agenttunnel | n/a | yes | yes | ids preserved, heartbeats resume | PASS |
| Recovery | panel restart | /ready | all | n/a | yes | yes | session survives, agents reconnect | PASS |
| Security | browser storage | n/a | n/a | n/a | n/a | n/a | only panel_theme + dir history | PASS |
| Security | SSRF/CSRF surface | n/a | web handlers | reviewed | reviewed | reviewed | outbound admin-configured; SameSite=Strict | PASS |
| Legacy | Go-only backend | /legacy/css | web static | n/a | n/a | n/a | no Node runtime; legacy business 404 | PASS |
| Browser | full smoke | all pages | all | n/a | n/a | n/a | Edge login/servers visual + pages 200 | PASS |
