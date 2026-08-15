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

## Phase 2 Direct SSH

Direct SSH and WebShell require an explicit host-key allowlist. Do not configure an insecure callback.

```powershell
$env:PANEL_V4_KNOWN_HOSTS = 'D:\secure\known_hosts'
# Or use verified SHA-256 fingerprints, separated by commas, semicolons, or newlines.
$env:PANEL_V4_SSH_HOST_KEY_FINGERPRINTS = 'server.example.com:22=SHA256:verified-fingerprint'
```

When neither variable is configured, Direct WebShell and Direct Monitoring remain unavailable instead of accepting an unverified SSH host key.

## Scope

The Go server owns authentication, session state, host selection, Host authorization, Direct SSH and current Linux monitoring. WebShell uses WSS to server-owned SSH PTY sessions. Agent, transfers, monitoring history and AI remain deferred until their respective phases. See [feature parity](docs/v4-feature-parity.md) and [UI parity](docs/v4-ui-parity.md) before considering any cutover.
