# Server Panel V4

V4 is an isolated Go rewrite of the V3 server management panel. It is not deployed to production and does not modify V3 data. The existing V3 implementation and its operational documentation remain in this branch under `server/`, `js/`, and `docs/`; V4 is not a replacement until the parity records are complete.

## Phase 1 Foundation

```powershell
$env:PANEL_V4_ENV = 'development'
$env:PANEL_V4_INSECURE_COOKIES = '1' # development only; production always requires Secure cookies
$env:PANEL_V4_DB_PATH = "$PWD\data\v4-panel.db"
$env:PANEL_V4_STATIC_DIR = "$PWD\web\static"
$env:PANEL_V3_DB_PATH = 'D:\path\to\v3\panel.db' # optional one-time import
$env:PANEL_CREDENTIAL_ENCRYPTION_KEY = '<base64-encoded 32-byte key used by V3>'
go run ./cmd/panel
```

V4 creates a consistent SQLite snapshot under its own `data/migration-snapshots/` directory before import, then opens that snapshot read-only. The V3 source database and its directory are not modified. This phase imports only users, credentials, Hosts and Host access.

## Scope

The Go server owns authentication, session state, host selection and host authorization. The current routes are server-rendered shell routes; Direct SSH, Agent, transfers, monitoring and AI remain deferred until their respective phases. See [feature parity](docs/v4-feature-parity.md) and [UI parity](docs/v4-ui-parity.md) before considering any cutover.
