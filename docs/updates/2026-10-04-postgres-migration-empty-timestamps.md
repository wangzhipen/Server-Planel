# PostgreSQL migration: blank nullable timestamps

During isolated staging of the production SQLite snapshot, import stopped in
the `users` table before the transaction committed. The source contains blank
strings in nullable `deleted_at`, `last_login_at`, and
`password_reset_expires_at` fields, and Unix-second values in some timestamps
(including `users.updated_at` and `monitoring_samples.captured_at`). PostgreSQL
correctly rejects blank strings and raw numeric values for `timestamptz`
columns. The source snapshot was opened read-only and was not modified; the
active production SQLite database and service were unchanged.

`internal/postgres.normalizeValue` now maps whitespace-only timestamp values
to SQL `NULL`, parses historical Unix-second integers/floats/text into UTC
timestamps, and retains RFC3339 parsing. Unrelated text fields remain unchanged.
A regression test covers blank, whitespace-only, valid RFC3339, fractional
Unix-second and integer Unix-second values.

Validation completed: `go test ./internal/postgres ./cmd/panel-migrate`,
`go vet ./internal/postgres ./cmd/panel-migrate`, and
`go build ./cmd/panel-migrate` passed after both conversions were added.
Production-snapshot migration retest, the full release gate, candidate browser
acceptance, and production cutover remain pending.
