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
| 监控 | `/monitoring` | MonitoringService |
| 文件 | `/files` | FileService and SFTP/Agent Tunnel |
| 上传 | `/transfers` | TransferService and bounded relay |
| 软件 | `/software` | pending Go SoftwareService migration |
| 主机操作 | `/operations` | pending Go OperationService migration |
| 审计日志 | `/audit` | pending Go AuditService migration |
| 设置 | `/settings` | pending Go SettingsService migration |
| 远程桌面 | `/hosts/{id}/remote-desktop` | RemoteDesktopService, noVNC, RDP/VNC Tunnel |

## Migration Status

- The production shell is the only formal V4 frontend. Legacy CSS is exposed
  only for visual assets; legacy business JavaScript and Node stores are not
  used as Go business state.
- `/servers` now renders the complete production Connect contract, including
  Direct/Agent tabs, source form IDs, agent status/metrics, enrollment token
  controls, credential fields, host list, and remote desktop links.
- `/transfers` now renders the production Upload panel and retains the existing
  Go TransferService transfer-center form for host-to-host jobs.
- Thin browser runtimes are limited to shell icons, theme/navigation behavior,
  upload file selection/progress presentation, terminal/noVNC rendering, and
  WebSocket interaction. Business authorization and task state remain in Go.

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

Software, Host Operations, Alerts, Audit, AI, Settings, and complete source
form CRUD still require Go services and route coverage. Existing Phase 3 Agent,
Monitoring, Terminal, Files, Transfer, and Remote Desktop backends are kept
unchanged and are integrated through the production shell.
