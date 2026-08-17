# V4 Production UI Merge

This document is the source inventory and execution state for the Go
frontend merge. The production Server Panel at
`https://111.230.247.203/#/connect` is the visual source of truth. Its live
HTML was fetched during the merge and matched the repository `index.html`
structure (the live response only injects an asset version). The Go server
owns authentication, Host selection, permissions, and runtime data. The old
Node server is not started or required by the Go panel.

## Unified Shell

| Surface | Legacy source | Go output | Status | Visual parity | Functional entry |
| --- | --- | --- | --- | --- | --- |
| Login | `index.html`, `css/styles.css`, `css/v3.css` auth card | `/login` | merged | legacy card, typography, button tokens | Go Auth/session |
| Header/navigation | `index.html`, `css/styles.css`, `css/v3.css` | `internal/web/production_shell.go` | merged | production topbar, horizontal tabs, host selector, theme, user/logout | Go session Host context |
| Shared CSS/components | `css/styles.css`, `css/v3.css` | `/legacy/css/*` plus `/static/css/*` | merged | legacy tokens and cards/tables/tabs/badges | CSS only |

All authenticated Go pages are rendered through the same `productionLayout`.
Existing V4 content templates are rendered to an inner `main` fragment before
being placed in that layout, so they do not bring a second Header or Sidebar.
The production server page keeps the original connection form, Direct/Agent
tabs, host list, theme button, AI floating launcher, and visual tokens. The
Go server exposes only the legacy `css/` directory. The old business JS,
image, icon, build, and project-root files are not served; `production-icons.js`
and `production-shell-runtime.js` are thin UI-only copies maintained under
`web/static/js/`.

## Page Inventory

| Page | Old UI source | CSS / JS | Current Go page | Merge status | Visual parity | Functional entry |
| --- | --- | --- | --- | --- | --- | --- |
| Servers / Connect | `index.html#panel-connect`, `css/styles.css`, `css/v3.css` | production shell + `productionServersContent` | `/servers#/connect` | UI merged | original connection card, Direct/Agent tabs, forms, table, badges | Go authorized Host list; host mutation UI pending |
| Dashboard | `index.html` connect/overview panels | production shell | `/dashboard` | UI merged / backend pending | production shell/card | Go Host list; aggregate data pending |
| Host detail | host context panels in `index.html`, `js/core/host-context.js` | shared legacy CSS | `/hosts/{hostId}/{section}` | UI merged | shared workspace navigation | Go session + HostAccess |
| Monitoring | `index.html#panel-monitor`, `js/monitor.js` | shared CSS, chart styles | `/monitor`, `/hosts/{id}/monitoring` | UI merged | shared shell and monitor content | Go current/history Agent/direct APIs |
| Terminal / PowerShell | `index.html#panel-terminal`, `js/terminal.js`, `js/terminal-tabs.js` | xterm assets | `/terminal`, `/hosts/{id}/terminal` | UI merged | shared shell and xterm area | Go WSS / Agent tunnel |
| Files | `index.html#panel-files`, `js/file-manager.js`, `js/preview.js` | shared CSS | `/files`, `/hosts/{id}/files` | UI merged | shared shell and file table | Go Agent file session |
| Upload / Transfers | `index.html#panel-upload`, `js/transfers.js`, `js/uploader.js` | shared CSS | `/transfers`, `/hosts/{id}/transfers` | UI merged | production Upload navigation and task states | Go TransferService |
| Remote desktop | `index.html` remote desktop controls, `js/hosts.js` | `web/static/remote-desktop.html`, noVNC | `/remote-desktop`, `/hosts/{id}/remote-desktop` | UI merged | shared shell; bundled renderer retained | Go RemoteDesktopService/noVNC |
| Software | `index.html#panel-software`, `js/software.js` | shared CSS | `/software`, `/hosts/{id}/software` | UI merged / backend pending | tabs, cards, task entry retained | Go software API pending |
| Services | `index.html#panel-operations`, `js/host-operations.js` | shared CSS | `/services` | UI merged / backend pending | operations tabs retained | Go operations API pending |
| Processes | `index.html#panel-operations`, `js/host-operations.js` | shared CSS | `/processes` | UI merged / backend pending | operations tabs retained | Go operations API pending |
| Ports | `index.html#panel-operations`, `js/host-operations.js` | shared CSS | `/ports` | UI merged / backend pending | operations tabs retained | Go operations API pending |
| Alerts | `index.html#panel-monitor` alerts view, `js/alerts.js` | shared CSS | `/alerts` | UI merged / backend pending | tabs and state card retained | Go alert API pending |
| Audit | `index.html#panel-logs`, `js/logger.js` | shared CSS | `/audit` | UI merged / backend pending | table/filter entry retained | Go audit API pending |
| AI assistant | `index.html` `#aiLauncher` / `#aiAssistant` | `productionLayout` + thin runtime | `/ai` | UI merged / backend pending | original lower-right launcher and floating workbench | Go AI API pending |
| Agents | `index.html` Agent connection panel, `js/hosts.js` | shared CSS | `/agents` | UI merged / backend pending | identity/provision entry retained | V4 enrollment/heartbeat exists; management page pending |
| Settings | `index.html#panel-settings`, `js/app.js` | shared CSS | `/settings` | UI merged / backend pending | General/Credentials/AI/Security tabs retained | Go settings API pending |

## Host Context and Routes

The selected Host is read from the request and persisted in the Go session.
The browser does not own permission truth through `localStorage.currentHost`,
`window.currentHost`, or a Host store. Requests to
`/hosts/{hostId}/...` are adapters to the same server-rendered pages and are
checked by the existing Go `AccessibleHosts` resolver.

## JavaScript Classification

- UI-only production assets remain available through `/legacy/css/*` and
  `web/static/js/production-{icons,shell-runtime}.js`.
- The Go pages load only the thin V4 runtime files required by their content:
  terminal, files, monitor, transfer, and remote desktop runtimes.
- Legacy business stores (`AuthStore`, `HostStore`, `TransferStore`, and
  similar) are not used by the Go renderer and are not reintroduced as the
  permission or session authority.
- Old Node API adapters are not started as a fallback. Modules marked
  `backend pending` show an explicit disabled action instead of fake data.

## Verification

- `TestLegacyLayoutIsTheSingleShellForV4AndPendingPages` verifies one shared
  production Shell, the nine production navigation entries, theme/AI hooks,
  and pending routes, including a Host workspace URL.
- Existing Go Web tests continue to verify authentication, HostAccess,
  monitoring, terminal, files, transfer, and remote desktop contracts.
- Browser smoke must inspect the shared Shell at 1920, 1440, and 1366 widths;
  pending pages must show `UI merged` and `Backend pending` without 404s or
  old-backend requests.
