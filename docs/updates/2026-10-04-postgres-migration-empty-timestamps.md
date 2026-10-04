# PostgreSQL migration: blank nullable timestamps

During isolated staging of the production SQLite snapshot, import stopped in
the `users` table before the transaction committed. The source contains blank
strings in nullable `deleted_at`, `last_login_at`, and
`password_reset_expires_at` fields. `users.updated_at` also contains Unix-second
text, while `monitoring_samples.captured_at` is an integer Unix-second key that
must remain a BIGINT. PostgreSQL correctly rejects blank strings and raw
numeric values for `timestamptz` columns. The source snapshot was opened
read-only and was not modified; the active production SQLite database and
service were unchanged.

`internal/postgres.normalizeValue` now maps whitespace-only timestamp values
to SQL `NULL`, parses historical Unix-second values in timestamp columns into
UTC timestamps, and retains RFC3339 parsing. The `monitoring_samples.captured_at`
key remains an integer because its PostgreSQL contract is `BIGINT`. Unrelated
text fields remain unchanged. Regression tests cover these cases.

Validation completed: targeted PostgreSQL migrator tests, vet, and build passed.
The full-snapshot import exposed a type distinction: `captured_at` is a BIGINT,
not a PostgreSQL timestamp. The conversion now preserves that exact schema
contract. The next read-only integrity check found nine enrollment rows whose
creator accounts no longer exist; all nine are expired or consumed. Migration
now omits only those unusable orphan tokens, counts them as `omittedRows` with
an explicit reason in the JSON migration report, and continues to reject any
active orphan token. The same snapshot has 108,467 audit records whose actor
account was deleted; audit actor IDs are historical snapshots without a user
foreign key, so those events remain preserved. It also has 889 health-check
snapshots for deleted users; these cannot be authorized to a live user and are
omitted with explicit reason `health_check_with_deleted_user_or_host`. The
original SQLite snapshot remains available in the protected pre-cutover
backup. Final snapshot migration retest, the full release gate, candidate
browser acceptance, and production cutover remain pending.

The full import then reached `system_logs` and found that schema 26 omitted a
table used by the V1.1 log center. Schema is advanced to 27, the fresh schema
and `postgres_26_to_27.sql` both create the table and indexes, and the release
builder now includes the upgrade script. The full-snapshot import must be
repeated against the new schema before the candidate can proceed.
