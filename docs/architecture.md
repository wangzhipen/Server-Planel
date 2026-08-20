# Architecture (v4.0.0)

Server Panel v4 is a single Go binary that owns all business state and renders
the production UI. Browsers only run UI glue (theme, rendering, xterm, noVNC,
file selection, progress, streaming); they never hold Host truth, credentials,
or sessions beyond an HttpOnly cookie.

## Components

- `cmd/panel` — HTTP/WS control plane. Renders pages from server-owned auth
  and Host state; exposes `/api/v4/*`; bridges browser WebSockets to the Agent
  tunnel or Direct SSH.
- `cmd/agent` — outbound agent. Registers with a one-time token, heartbeats,
  and opens purpose-bound tunnels back to the panel. Runs on Linux (systemd)
  and Windows (service).
- `internal/web` — page templates (production shell + per-page content) and
  HTTP/WS handlers. The shell mirrors the original production UI.
- `internal/agenttunnel`, `internal/agentsession` — Panel-side tunnel and
  session management; Agent identity and credentials stay server-owned.
- `internal/agentclient` — Agent-side client, tunnel supervisor, and the fixed
  command vocabulary for operations/software/file/desktop sessions.
- Domain packages: `hosts`, `monitoring`, `terminal`, `fileaccess`,
  `directfile`, `transfer`, `software`, `operations`, `alerts`, `audit`,
  `ai`, `auth`, `credentials`, `remote`, `dashboard`, `settings`.

## Transport

- The Go listener is HTTP/WS only and never loads TLS material. A trusted
  reverse proxy terminates HTTPS/WSS and forwards HTTP/WS; allowlisted
  `X-Forwarded-Proto` controls Secure cookies and WSS URL selection.
- Browser ↔ Panel: WebSocket endpoints `/ws/v4/terminal`, `/ws/v4/files`,
  `/ws/v4/agent` (purpose-bound).
- Agent ↔ Panel: outbound HTTP/WS from the agent; no inbound port required on
  the agent host.

## State

- SQLite at `PANEL_V4_DB_PATH` (users, sessions, hosts, credentials, agents,
  monitoring history, transfers, software tasks, alerts, audit, AI).
- Credentials are encrypted at rest with `PANEL_CREDENTIAL_ENCRYPTION_KEY`.
- The Agent stores only `panelUrl/agentId/hostId/credential/agentVersion/
  allowedRoots` in its config; the one-time registration token is not persisted.

## UI rendering

Pages are composed by `renderUnifiedPage`: the production shell (topbar, 9-item
navigation, footer, AI assistant) wraps per-page `<main>` content extracted from
Go templates. Styles come from the original production CSS only; third-party
CSS (xterm) is self-scoped.
