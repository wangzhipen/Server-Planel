# PostgreSQL migration: blank nullable timestamps

During isolated staging of the production SQLite snapshot, import stopped in
the `users` table before the transaction committed. The source contains blank
strings in nullable `deleted_at`, `last_login_at`, and
`password_reset_expires_at` fields. PostgreSQL correctly rejects those strings
for `timestamptz` columns. The source snapshot was opened read-only and was not
modified; the active production SQLite database and service were unchanged.

`internal/postgres.normalizeValue` now maps whitespace-only timestamp values to
SQL `NULL`, while retaining parsing for valid timestamps and leaving unrelated
text fields unchanged. A regression test covers blank, whitespace-only, valid,
and non-timestamp values.

Validation completed: `go test ./internal/postgres ./cmd/panel-migrate`,
`go vet ./internal/postgres ./cmd/panel-migrate`, and
`go build ./cmd/panel-migrate` passed. Production-snapshot migration retest,
the full release gate, candidate browser acceptance, and production cutover
remain pending.
