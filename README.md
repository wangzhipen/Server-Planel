# Server Panel V8

V8 is the only active Server Panel runtime. The control plane and Agent are Go
binaries, the UI is the React bundle under `web/static/react`, and all browser
business requests use the generated V8 client and `/api/v8/*` Gateway. WebSocket
and Agent transports use `/ws/v8/*` and `/agent/v8/*`.

The Go module path remains `github.com/dapenginfo/server-panel-v4` for import
compatibility. It does not identify a V4 runtime and is intentionally unchanged
in this cleanup.

## Run locally

```powershell
$env:PANEL_V4_DB_PATH = "$PWD\data\v4-panel.db"
$env:PANEL_V4_STATIC_DIR = "$PWD\web\static"
$env:PANEL_CREDENTIAL_ENCRYPTION_KEY = '<base64-encoded 32-byte key>'
go run ./cmd/panel
```

The panel performs SQLite migrations before serving requests. Existing data is
preserved through `internal/migration`; old HTTP/WS runtimes and old frontend
assets are not loaded.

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
  -> SQLite or Direct SSH / Agent
  -> structured state and feedback
```

The global AI assistant stays as a compact floating window on every React page.
It uses the current page and authorized host context, streams real SSE events,
supports stop/retry/copy, and invokes only server-enforced V8 MCP tools. Software
automation is catalog-driven: all 29 published software entries have AI
capability metadata and lifecycle postcondition verification.

Deployment scripts stage only the React asset tree and generated V8 contract.
See [V8 source audit](docs/v8-only-source-audit-2026-09-09.md) and
[AI software acceptance](docs/v8-ai-software-automation-acceptance-2026-09-09.md).
