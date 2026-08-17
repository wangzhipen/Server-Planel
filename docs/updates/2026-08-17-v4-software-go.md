# V4 Software Go milestone

## Completed

- Added allowlisted software and bundle catalogs with normalized absolute
  deployment targets and deterministic plans.
- Added SQLite-backed software tasks, logs, events, cancellation, timeout,
  interrupted-task recovery, and startup recovery wiring.
- Added `/api/v4/software/catalog`, `/bundles`, `/bundles/plan`, and task
  lifecycle endpoints with session authentication, HostAccess, and secret-free
  audit events.
- Replaced the `/software` pending page with a thin browser runtime over the Go
  API.
- Added controlled Direct package-manager execution and an Agent `software`
  purpose tunnel. Windows Agent requests use fixed `winget` identifiers; no
  arbitrary command or installer URL crosses the API.

## Verification

- Executed: `go test ./internal/software ./internal/web ./internal/agentclient`
- Executed: Software API authorization, catalog, task lifecycle, timeout, and
  Agent command allowlist tests.
- Not yet executed: live Linux package installation and live Windows `winget`
  installation against production test hosts.
