# V4 Legacy UI Merge

This document is the source inventory and execution state for the Go
frontend merge. The legacy Server Panel assets remain the visual source of
truth; the Go server owns authentication, Host selection, permissions, and
runtime data. The old Node server is not started or required by the Go panel.

## Unified Shell

| Surface | Legacy source | Go output | Status | Visual parity | Functional entry |
| --- | --- | --- | --- | --- | --- |
| Login | `index.html`, `css/styles.css`, `css/v3.css` auth card | `/login` | merged | legacy card, typography, button tokens | Go Auth/session |
| Header/sidebar/navigation | `index.html`, `css/styles.css`, `css/v3.css` | `internal/web/legacy_layout.go` | merged | shared topbar, tabs, host selector, user/logout | Go session Host context |
| Shared CSS/components | `css/styles.css`, `css/v3.css` | `/legacy/css/*` plus `/static/css/*` | merged | legacy tokens and cards/tables/tabs/badges | CSS only |

All authenticated Go pages are rendered through the same `legacyLayout`.
Existing V4 content templates are rendered to an inner `main` fragment before
being placed in that layout, so they do not bring a second Header or Sidebar.
The old `index.html` and `js/` tree are retained as migration reference only;
the Go server exposes the legacy `css/` directory and does not serve the old
JavaScript, image, icon, build, or project-root files.

## Page Inventory

| Page | Old UI source | CSS / JS | Current Go page | Merge status | Visual parity | Functional entry |
| --- | --- | --- | --- | --- | --- | --- |
| Dashboard | `index.html` connect/overview panels | `css/styles.css`, `css/v3.css`, `js/app.js` | `/dashboard` | UI merged | shared legacy shell/card | Go Host list; aggregate data pending |
| Servers | `index.html` connection/host panels, `js/hosts.js` | shared legacy CSS | `/servers` | UI merged | table/card/actions shell | Go authorized Host list; add/edit/delete pending |
| Host detail | host context panels in `index.html`, `js/core/host-context.js` | shared legacy CSS | `/hosts/{hostId}/{section}` | UI merged | shared workspace navigation | Go session + HostAccess |
| Monitoring | `index.html#panel-monitor`, `js/monitor.js` | shared CSS, chart styles | `/monitor`, `/hosts/{id}/monitoring` | UI merged | shared shell and monitor content | Go current/history Agent/direct APIs |
| Terminal / PowerShell | `index.html#panel-terminal`, `js/terminal.js`, `js/terminal-tabs.js` | xterm assets | `/terminal`, `/hosts/{id}/terminal` | UI merged | shared shell and xterm area | Go WSS / Agent tunnel |
| Files | `index.html#panel-files`, `js/file-manager.js`, `js/preview.js` | shared CSS | `/files`, `/hosts/{id}/files` | UI merged | shared shell and file table | Go Agent file session |
| Transfers | `index.html` transfer center, `js/transfers.js`, `js/uploader.js` | shared CSS | `/transfers`, `/hosts/{id}/transfers` | UI merged | shared shell and task states | Go TransferService |
| Remote desktop | `index.html` remote desktop controls, `js/hosts.js` | `web/static/remote-desktop.html`, noVNC | `/remote-desktop`, `/hosts/{id}/remote-desktop` | UI merged | shared shell; bundled renderer retained | Go RemoteDesktopService/noVNC |
| Software | `index.html#panel-software`, `js/software.js` | shared CSS | `/software`, `/hosts/{id}/software` | UI merged / backend pending | tabs, cards, task entry retained | Go software API pending |
| Services | `index.html#panel-operations`, `js/host-operations.js` | shared CSS | `/services` | UI merged / backend pending | operations tabs retained | Go operations API pending |
| Processes | `index.html#panel-operations`, `js/host-operations.js` | shared CSS | `/processes` | UI merged / backend pending | operations tabs retained | Go operations API pending |
| Ports | `index.html#panel-operations`, `js/host-operations.js` | shared CSS | `/ports` | UI merged / backend pending | operations tabs retained | Go operations API pending |
| Alerts | `index.html#panel-monitor` alerts view, `js/alerts.js` | shared CSS | `/alerts` | UI merged / backend pending | tabs and state card retained | Go alert API pending |
| Audit | `index.html#panel-logs`, `js/logger.js` | shared CSS | `/audit` | UI merged / backend pending | table/filter entry retained | Go audit API pending |
| AI assistant | `index.html` AI workbench, `js/ai-assistant-v2.js` | shared CSS | `/ai` | UI merged / backend pending | assistant/provider tabs retained | Go AI API pending |
| Agents | `index.html` Agent connection panel, `js/hosts.js` | shared CSS | `/agents` | UI merged / backend pending | identity/provision entry retained | V4 enrollment/heartbeat exists; management page pending |
| Settings | `index.html#panel-settings`, `js/app.js` | shared CSS | `/settings` | UI merged / backend pending | General/Credentials/AI/Security tabs retained | Go settings API pending |

## Host Context and Routes

The selected Host is read from the request and persisted in the Go session.
The browser does not own permission truth through `localStorage.currentHost`,
`window.currentHost`, or a Host store. Requests to
`/hosts/{hostId}/...` are adapters to the same server-rendered pages and are
checked by the existing Go `AccessibleHosts` resolver.

## JavaScript Classification

- UI-only legacy assets remain available for visual/reference parity.
- The Go pages load only the thin V4 runtime files required by their content:
  terminal, files, monitor, transfer, and remote desktop runtimes.
- Legacy business stores (`AuthStore`, `HostStore`, `TransferStore`, and
  similar) are not used by the Go renderer and are not reintroduced as the
  permission or session authority.
- Old Node API adapters are not started as a fallback. Modules marked
  `backend pending` show an explicit disabled action instead of fake data.

## Verification

- `TestLegacyLayoutIsTheSingleShellForV4AndPendingPages` verifies one shared
  Shell across current and pending routes, including a Host workspace URL.
- Existing Go Web tests continue to verify authentication, HostAccess,
  monitoring, terminal, files, transfer, and remote desktop contracts.
- Browser smoke must inspect the shared Shell at 1920, 1440, and 1366 widths;
  pending pages must show `UI merged` and `Backend pending` without 404s or
  old-backend requests.
