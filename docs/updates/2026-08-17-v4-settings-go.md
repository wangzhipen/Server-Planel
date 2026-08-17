# V4 Settings Go Migration

Date: 2026-08-17

## Delivered

- Added `internal/settings.Service` with defaults and validation for the
  non-sensitive panel, monitoring, alert, and software-task parameters.
- Added SQLite persistence behind the `settings` table. Panel saves are written
  atomically in one transaction, so a failed write cannot leave mixed values.
- Added admin-only `GET` and full-replacement `PUT`
  `/api/v4/settings/panel`; members and unsupported methods are rejected.
- Added the `/settings` production-shell page and a thin browser runtime for
  loading and saving the allowlisted values.
- Kept credentials, enrollment tokens, API keys, passwords, and other secrets
  outside the settings response and storage path.

## Verification

- Real execution: `go test ./internal/settings ./internal/web ./internal/migration ./cmd/panel`
- Static/automated checks passed: `go test ./...`, `go vet ./...`,
  `go build ./...`, `CGO_ENABLED=1 go test -race ./...`, JavaScript syntax,
  and `git diff --check`.
- Real browser and host acceptance for this page was not executed in this
  environment.

## Scope Boundary

The source UI's credential, AI, and security settings tabs remain separate
Go migrations. This change does not restore the legacy Node business backend
or persist sensitive values in browser storage.
