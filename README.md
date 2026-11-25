# Server Panel V8

V8 is the only active Server Panel runtime. The control plane and Agent are Go
binaries, the UI is the React bundle under `web/static/react` (build output, not
in git: `bash scripts/build-bundle.sh` builds it), and all browser business requests use the generated V8 client and `/api/v8/*` Gateway. WebSocket
and Agent transports use `/ws/v8/*` and `/agent/v8/*`.

The Go module path remains `github.com/dapenginfo/server-panel-v4` for import
compatibility. It does not identify a V4 runtime and is intentionally unchanged
in this cleanup. See [docs/versioning.md](docs/versioning.md) for every
version-like name; the product version is the `VERSION` file.

## Documentation

Installation, upgrades, backups, migration, troubleshooting and the user manual
(in Chinese) start at [docs/README.md](docs/README.md). The panel opens the
manual section for the current page from the help button in its header.

## Development standards

Preserve the existing panel UI framework and visual style. Every feature or fix
must also verify its effects on related modules, permissions, credentials,
tasks, and backups. See the [2026-10-19 reliability update](docs/updates/2026-10-19-credential-backup-session-reliability.md)
for these requirements, the first three audit fixes, and regression commands.

Deploy each fix or feature to production and perform real acceptance tests
before reporting it complete. Preserve a rollback release and backup first;
local tests and a successful push alone do not establish production acceptance.
Do not run deployment cleanup or deletion commands without the user's approval.

The database page supports host-scoped MySQL table browsing and confirmed row
changes. See [database data management](docs/updates/2026-10-19-database-data-browser.md)
for exact filtering, primary-key safeguards, Agent requirements and acceptance status.

## Run locally

PostgreSQL is the only business-data store; the panel refuses to start without it.

```powershell
$env:PANEL_DATABASE_URL = 'postgresql://panel:<password>@127.0.0.1:5432/panel?sslmode=disable'
$env:PANEL_V4_STATIC_DIR = "$PWD\web\static"
$env:PANEL_V4_ASSETS_MODE = 'filesystem'
$env:PANEL_CREDENTIAL_ENCRYPTION_KEY = '<base64-encoded 32-byte key>'
go run ./cmd/panel
```

Schema migrations run through `server-panel-migrate` (and on startup); existing
data is preserved through `internal/migration`.

Frequently used settings (`/etc/server-panel.env` on a server):

| Variable | Purpose |
| --- | --- |
| `PANEL_V4_BIND` | listen address, e.g. `0.0.0.0:3000` |
| `PANEL_PROMETHEUS_URL` / `PANEL_PROMETHEUS_MODE` | monitoring history backend; `upgrade.sh` registers the panel as a scrape target in managed mode |
| `PANEL_V4_DIRECT_ALLOWED_ROOTS` | `host-id=/a\|/b;*=/srv` directories the file manager and directory backups may use on Direct SSH hosts |
| `PANEL_V8_MANAGED_SERVICES` / `PANEL_V8_PROTECTED_SERVICES` | extra services (comma separated, `name*` prefixes) that may / may never be started, stopped or restarted |
| `PANEL_V8_METRICS_TOKEN` | bearer token for scraping `/metrics` from a non-local Prometheus (local scrapes need none) |

## Deploy and roll back

Minimum for the panel server: **2 CPU cores, 4 GB of memory, 40 GB of disk**
(the panel, PostgreSQL and Prometheus share it). `deploy/install.sh` warns
below that, and the panel's self-check warns while running. Prometheus keeps
15 days of history and at most a tenth of its disk (1–20 GB, set once by
`deploy/deps/setup.sh` as `PANEL_PROMETHEUS_RETENTION_SIZE`).

`deploy/build-release.sh` builds a verified release package; on the server run
`RELEASE=<version> RUNTIME_VERSION=<version> bash deploy/upgrade.sh` from the
extracted package. The upgrade takes a PostgreSQL dump first, rolls back on any
failed health check, keeps the newest `KEEP_RELEASES` (2) releases and
`KEEP_BACKUPS` (3) backups, and refreshes the dedicated V8 Agent.
`deploy/rollback.sh` (`RESTORE_DB=1` to restore the dump) returns to the
previous release.

## Build and gates

```powershell
go run ./cmd/contractgen
go run ./cmd/manifestgen
go run ./cmd/contractgate
go run ./cmd/v8onlygate
cd frontend
npm run typecheck
npm test
npm run build:panel
npm run assets:check
```

Use `scripts/v8-gates.ps1 -Gate fast|integration|full` for the appropriate
development or release gate. The full gate is the only profile that runs the
uncached race suite.

## Architecture

```text
React page
  -> generated V8 client
  -> /api/v8 Gateway (request ID, auth, host permission, rate limit, audit, contract)
  -> typed V8 Handler
  -> V8 Service
  -> Repository / Task Center
  -> PostgreSQL or Direct SSH / Agent
  -> structured state and feedback
```

The global AI assistant stays as a compact floating window on every React page.
It uses the current page and authorized host context, streams real SSE events,
supports stop/retry/copy, and invokes only server-enforced V8 MCP tools. Software
automation is catalog-driven: all 29 published software entries have AI
capability metadata and lifecycle postcondition verification.

Deployment scripts stage only the React asset tree and generated V8 contract.
See [V8 source audit](docs/archive/v8-only-source-audit-2026-09-09.md) and
[AI software acceptance](docs/archive/v8-ai-software-automation-acceptance-2026-09-09.md).
