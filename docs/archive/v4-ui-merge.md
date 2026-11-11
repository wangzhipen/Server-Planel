# V4 Production UI Merge

Baseline: `a5b232d` on `main`

## Source of Truth

The formal frontend is the production Server Panel at
`https://111.230.247.203/#/connect`. Its repository source is the root
`index.html`, the `css/` assets, and the production shell/static icon runtime
under `web/static/`. The Go server serves the same header, horizontal
navigation, current-host selector, cards, forms, tabs, controls, theme button,
and AI launcher without an iframe or a second V4 dashboard.

## Route Mapping

| Production page | Go route | V4 backend |
| --- | --- | --- |
| 登录 | `/login` | AuthService and Session |
| 服务器 | `/servers` | HostAccessResolver, HostService, AgentService |
| 终端 | `/terminal` | TerminalService and Agent Tunnel |
| 仪表盘 / 主机概览 | `/dashboard`, `/hosts/{id}/overview` | Go-selected Host workspace |
| 监控 | `/monitor`, `/hosts/{id}/monitoring` | MonitoringService |
| 文件 | `/files` | FileService and SFTP/Agent Tunnel |
| 上传 | `/transfers` | TransferService and bounded relay |
| 软件 | `/software` | Go SoftwareService, allowlisted catalog, deployment task API and purpose-bound Agent/Direct executors |
| 主机操作 | `/host-operations`, `/services`, `/processes`, `/ports` | Go OperationService and purpose-bound Agent/Direct execution |
| 审计日志 | `/audit` | Go AuditService and role-scoped `/api/v4/audit` |
| 设置 | `/settings` | Go SettingsService panel scope; sensitive credentials, AI, and security remain separate services |
| 告警 | `/alerts` | Go AlertService rules, lifecycle history, HostAccess and server-side evaluation |
| Agent | `/agents` | Agent enrollment/status APIs, integrated under 服务器 |
| AI | `/ai` and floating launcher | Go AIService provider/conversation/stream/usage APIs; context expansion pending |
| 远程桌面 | `/hosts/{id}/remote-desktop` | RemoteDesktopService, noVNC, RDP/VNC Tunnel |

## Migration Status

- The production shell is the only formal V4 frontend. Legacy CSS is exposed
  only for visual assets; legacy business JavaScript and Node stores are not
  used as Go business state.
- `/servers` now renders the complete production Connect contract, including
  Direct/Agent tabs, source form IDs, agent status/metrics, enrollment token
  controls, credential fields, host list, and remote desktop links. The
  Go-owned `GET/POST /api/v4/hosts` and `GET/PATCH/DELETE /api/v4/hosts/{id}`
  APIs are admin-only for mutations, require a credential reference for Direct
  hosts, and never accept or return credential secrets.
- `/transfers` now renders the production Upload panel and retains the existing
  Go TransferService transfer-center form for host-to-host jobs. The current
  SSH host mode streams file chunks through the purpose-bound Agent file tunnel;
  panel-server and OSS targets remain visibly unavailable until their Go
  services exist.
- `/software` now renders a production-style Go deployment workspace. Catalog,
  bundle plans, task creation, start/cancel, status, logs, events, timeout and
  restart recovery are served by `/api/v4/software/*`; no browser command or
  installer URL is accepted. Direct Linux uses the controlled package-manager
  executor, while Agent hosts use the `software` purpose tunnel and fixed
  package/`winget` identifiers.
- `/alerts` now renders a Go-owned rules and history workspace. Rule changes,
  pending/firing/resolved transitions, cooldown, and persisted events use
  `/api/v4/alerts/*`; the server evaluation loop consumes normalized monitoring
  samples and authenticated Agent availability rather than a browser timer.
- `/settings` now renders an admin-only panel configuration workspace. The Go
  API persists an allowlisted set of UI, monitoring, alert, and software task
  parameters in SQLite through one transaction; credentials, tokens, API keys,
  and other secrets are neither accepted nor returned by this endpoint.
- The floating AI workbench now uses `/api/v4/ai/*`. Provider metadata never
  includes the server-side API key; conversation and usage rows are user-scoped,
  and host monitoring context is built by Go after HostAccess authorization.
- Thin browser runtimes are limited to shell icons, theme/navigation behavior,
  upload file selection/progress and Agent file streaming, terminal/noVNC rendering, and
  WebSocket interaction. Business authorization and task state remain in Go.
  The remote-desktop runtime holds a VNC password only for its active session
  and clears it on disconnect or page unload.

## Verification

- `go test ./...`
- `go vet ./...`
- `go build ./...`
- `CGO_ENABLED=1 go test -race ./...`
- `node --check` for every JavaScript asset
- `git diff --check`
- Local HTTP browser smoke covers login, header/navigation, host selector,
  Connect Direct/Agent tabs, Upload panel, theme, AI launcher, and responsive
  layout. The online HTTPS visual comparison is environment-blocked by the
  browser's certificate authority policy; read-only `curl -k` confirms the
  source HTML structure.

## Remaining Backend Work

AI alert/log/command context, sensitive Settings tabs, and complete source form CRUD still require Go services
and route coverage. Existing Phase 3 Agent, Monitoring, Terminal,
Files, Transfer, and Remote Desktop backends are kept unchanged and are
integrated through the production shell.
