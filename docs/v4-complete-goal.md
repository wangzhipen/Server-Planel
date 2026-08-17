# Server Panel V4 Complete Go Goal

Baseline: `a5b232d` on `main`.

The production UI source of truth is `index.html` and its `css/` assets,
matching `https://111.230.247.203/#/connect`. The Go panel owns all business
state, authorization, Host selection, Agent identity, credentials, tasks,
and sessions. Browser JavaScript is limited to UI interaction, theme,
rendering, xterm/noVNC, file selection, progress, and streaming.

## Status

| Area | Status | Automated evidence | Real-machine evidence | Remaining |
| --- | --- | --- | --- | --- |
| Auth, session, admin/member HostAccess | completed | `internal/auth`, `internal/hosts`, Web tests | Phase 3 admin/member checks | Add parity coverage for every new route |
| Production UI shell and Hash-compatible navigation | completed | `internal/web/shell_test.go` | Browser smoke at local HTTP instance | Keep source-control parity coverage |
| Server Connect / Direct / Agent | completed (Go/UI wiring) | Host/Agent/Web connect tests | Windows/Linux Agent records available | Repeat live Direct SSH smoke with configured host-key policy |
| Dashboard aggregate | completed | `internal/dashboard`, Web API/page tests | not executed on live Windows/Linux estate | Browser refresh/streaming polish and real acceptance |
| Monitoring current/history | completed | monitoring and Web tests | Linux/Windows Agent acceptance previously run | Wire all source chart/range controls |
| Terminal / PowerShell | completed | terminal/agent tunnel tests | Linux shell and Windows PowerShell previously run | Source terminal controls parity |
| Files | completed | fileaccess/agent tests and Web tests | Linux/Windows file acceptance previously run | Source File Manager control parity |
| Upload / Transfer | in progress | transfer service, Agent protocol, and Web runtime tests | Cross-host 50 MiB+ previously run | Direct upload, resumable browser upload, and target-mode parity |
| Remote Desktop | completed | remote service/Web tests | Windows Home VNC previously run | Re-run source-shell VNC acceptance |
| Software | completed in Go; real deployment pending | `internal/software`, `/api/v4/software/*`, Web/Agent tests | not executed on live Windows/Linux this milestone | Add live package-manager/winget acceptance |
| Host Operations | in progress | `internal/operations`, Agent fixed-command tests, Web auth tests | not executed through Go UI | Direct/Agent real operation acceptance and audit integration |
| Alerts | completed in Go; live notifications pending | `internal/alerts`, `/api/v4/alerts/*`, Web/API tests | not executed on live estate this milestone | Add live threshold/offline and notification delivery acceptance |
| Audit | in progress | `internal/audit`, `/api/v4/audit`, production Web/API isolation tests, terminal/Agent/transfer audit boundary tests | not executed on live Windows/Linux estate | Real-browser and live-host audit acceptance |
| AI | in progress (Go core) | `internal/ai`, `/api/v4/ai/*`, Web/API tests | provider/browser/LLM not executed in this milestone | alerts/logs/command context and live provider acceptance |
| Agent management | completed (Go/UI wiring) | enrollment/heartbeat/tunnel/status tests | Linux/Windows Agent previously online | Repeat live recovery smoke |
| Settings | completed (panel scope) | `internal/settings`, `/api/v4/settings/panel`, Web/API tests | not executed through Go UI | Credentials, AI, and security tabs remain separate migrations |
| Restart/recovery | in progress | Agent/session tests | Panel/Agent restart previously run | Re-run after final Go modules |
| Legacy runtime removal | in progress | static boundary and legacy-route redirect tests | Go-only panel startup smoke | Remove formal dependency on Node business server |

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
| Upload | target mode, directory, picker, clear | TransferService/FileService | pending Direct SFTP wiring | Agent file tunnel | Agent file tunnel | partial | partial | in progress |
| Upload | progress/cancel/resume/checksum | TransferService | yes | yes | yes | yes | yes | complete |
| Terminal | connect/stop/clear/copy/resize/fullscreen | TerminalService, `/ws/v4/terminal`, Agent tunnel | yes | yes | yes | yes | yes | complete |
| Monitoring | current/ranges/refresh | MonitoringService | yes | yes | yes | yes | yes | in progress |
| Files | list/stat/mkdir/rename/move/delete/upload/download | FileService/Agent tunnel | yes | yes | yes | yes | yes | complete |
| Software | catalog/install/uninstall/deploy/task/log/cancel | `SoftwareService`, `/api/v4/software/catalog`, `/api/v4/software/bundles`, `/api/v4/software/tasks` | controlled SSH package manager | purpose-bound Agent software tunnel | purpose-bound Agent software tunnel | yes | not executed | complete (code) |
| Operations | overview/services/processes/ports/actions | `OperationService`, `/api/v4/hosts/{id}/{area}` | planned | planned | planned | protocol | partial | in progress |
| Alerts | rules/threshold/pending/firing/resolved/history | `AlertService`, SQLite alert repository, `/api/v4/alerts/*` | server-side monitor evaluation | server-side Agent availability evaluation | server-side Agent availability evaluation | yes | not executed | complete (code) |
| Audit | filters/export/pagination and activity events | `AuditService`, `/api/v4/audit`, terminal/Agent tunnel and transfer boundaries, `audit-runtime.js` | all | all | all | yes | partial | in progress |
| AI | launcher/context/conversation/stream/usage | `AIService`, SQLite conversations/usage, `/api/v4/ai/*` | n/a | n/a | n/a | yes | not executed | in progress (core) |
| Remote Desktop | capability/connect/disconnect/reconnect | RemoteDesktopService/noVNC | no | VNC | VNC/RDP | yes | yes | complete |
| Settings | panel/monitor/alert/software settings save | `SettingsService`, SQLite allowlist, `/api/v4/settings/panel` | n/a | n/a | n/a | yes | not executed | complete (panel scope) |

## Completed

- Phase 3 backend and real acceptance baseline.
- Production shell merge and CSS-only legacy asset boundary.
- Source-faithful Connect and Upload panels, including original control IDs and
  the production Agent state/credential controls.
- Remote Desktop embedded in the production shell without an iframe; noVNC
  remains a thin browser renderer over the Go-issued Agent Tunnel URL.
- Go Auth, HostAccess, Monitoring, Terminal, Files, Transfer, Remote
  Desktop, Agent enrollment/heartbeat/tunnel foundations.

## In Progress

- Upload target-mode action still needs the final browser-to-host download and
  panel-target behavior; cross-host transfer remains Go-owned.
- Agent browser upload now uses 32 KiB acknowledged chunks and only reports
  completion after Agent-side stream size/SHA-256 finalization. The Agent
  rejects out-of-order, oversize, and incomplete uploads. Direct SFTP upload,
  durable browser upload resume, browser-source hash comparison, Panel storage,
  and OSS configuration remain unimplemented and are not accepted.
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
- Real Linux package-manager and Windows `winget` deployment acceptance remains
  to be run against the authorized hosts; the browser and Agent paths are now
  Go-owned and fail closed when the capability/executor is unavailable.
- Alert transitions are evaluated by the Go service loop and monitoring
  boundary; browser refresh only reads persisted state.

## Blocked / Environment

- Browser cannot open the production HTTPS URL because its certificate is not
  trusted in the test browser. The live HTML remains readable through a
  read-only certificate-skipping fetch; no production bypass is added.
- Windows Pro/Enterprise/Server RDP desktop remains unavailable unless a legal
  test target is provided.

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

## Latest Product-Code Commit

`eeb149a feat(v4): audit terminal transfer and desktop activity`

## Remaining

Host Operations, Audit, AI context expansion, Upload target-mode parity, final
real Windows/Linux regression, cross-host recovery, and final production-readiness audit.
