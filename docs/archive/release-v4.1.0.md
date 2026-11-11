# V4.1.0 Release

## Scope

`v4.1.0` is the V4.1 productization release merged from
`feature/v4.1-product` into `main` by merge commit
`merge(v4.1): release productization`.

## Features

- Unified persistent Task Center for transfer, software, Host Operations and
  batch lifecycles, including logs, retry, cancel and permission filtering.
- System Log Center with source/level/time/Host filters, pagination, CSV export
  and secret-marker protection.
- Host Health Check scorecards for CPU, memory, disk, load, network, process and
  service signals, with dynamic scheduler refresh and controlled stop.
- Read-only AI Ops analysis with Host authorization and structured, secret-free
  context.
- Backup Center with SHA256 records, SQLite-consistent snapshots, online restore
  and failed-restore rollback protection.
- License limits enforced by the server for version, expiry, users and Agents.
- Health Check, Backup and License management pages using the existing UI
  components and runtime.
- Deployment scripts retain health/readiness checks and automatic rollback.

## Version contract

- `/health` reports `version: v4.1.0`.
- `/ready` reports `version: v4.1.0`.
- The production footer obtains its version from the same health/version meta
  contract and displays `v4.1.0`.

## Verification

The clean release worktree passed:

- `go test ./...`
- `go vet ./...`
- `go build ./...`
- `CGO_ENABLED=1 go test -race ./...`
- `node --check` for all 284 JavaScript files in the clean release tree

The scheduler stop race found during release verification was fixed in
`b49ad79` and re-tested. Existing V4.0.1 routes and local HTTP browser smoke
remain covered by the acceptance report.

## Known limitations

- Production deployment was not changed by this merge.
- Real Linux/Windows Agent registration, live monitoring, Terminal, Files,
  Remote Desktop and AI provider responses require their target environment;
  they were not claimed as locally available without those dependencies.
- Windows GUI/noVNC and provider-backed AI require explicit production
  configuration and final browser acceptance after deployment.
