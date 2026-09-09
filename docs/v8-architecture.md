# V8 Server Panel Architecture

V8 is the only active runtime for the personal and small-team Server Panel. The
React bundle is served from `web/static/react`; obsolete Node, legacy frontend,
old static and version-specific runtime tests were removed.

## Request path

```text
React page
  -> generated V8 client
  -> /api/v8 Gateway
  -> typed transport Handler
  -> V8 Service
  -> Repository / Task Center
  -> SQLite or Direct SSH / Agent
  -> page state and feedback
```

The Gateway applies request IDs, authentication, permission, host authorization,
rate limits, audit records and contract hashes to every V8 API request. V8
WebSocket and Agent guards apply equivalent admission, host checks, rate limits,
contract negotiation and cleanup before protocol handlers run. Retired transports
return HTTP 410 Gone and are not forwarded.

## Active modules

- Hosts, credentials, dashboard and monitoring use typed V8 handlers and shared
  HostAccessResolver.
- Terminal, files and transfers use bounded V8 WebSocket/Agent channels.
- Software, Docker, Compose, websites, databases and backups use V8 services and
  Task Center with durable state and postcondition checks.
- Application Center uses the official V8 template registry and deployment leases.
- AI uses the V8 provider/conversation service and server-enforced MCP tool policy.
- Plugins, audit, notifications, users and settings remain behind V8 auth and
  permission checks.

## Contracts and generated assets

Contract sources live in `contracts/`. Run `go run ./cmd/contractgen` to generate
the typed V8 clients and Go bindings, then `go run ./cmd/manifestgen` and
`go run ./cmd/contractgate`. The generated browser registry is retained under
`web/static/generated/` because the release and contract gates consume it; old
core compatibility clients and legacy static clients are gone.

## Data and migration

SQLite schema upgrades remain in `internal/migration` and are the only migration
boundary. The Go module path and existing database filename are preserved to avoid
breaking data upgrades; this does not keep an old runtime implementation.
