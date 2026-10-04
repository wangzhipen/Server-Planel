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

## Current production SQLite snapshot preflight

The active production V1.0 service uses `/var/lib/server-panel/data/v8-panel.db`
(SQLite schema 14), not the older `v4-panel.db` copy retained in the earlier
pre-cutover backup. A fresh online SQLite backup was created at
`/opt/server-panel/backup/v1.1-precutover-live-20261004T105836Z/v8-panel.db`;
the snapshot is 356,560,896 bytes, its SHA-256 was recorded during the backup,
and `PRAGMA integrity_check` returned `ok`. The snapshot contains 247 users,
8 hosts, 25 tasks, 161,043 audit events and 166 agent enrollment rows. The
source database and running V1.0 service were not changed.

Candidate `0ecff11` applied schema 27 in a new isolated PostgreSQL database,
then its full snapshot import stopped at the `plugins` table because one legacy
`permissions` value is comma-delimited text rather than JSON. A schema-driven
read-only scan found this was the only invalid value among all PostgreSQL JSONB
columns in the snapshot. The plugin reader already interprets these legacy
permission strings as comma-separated arrays; the migrator is being aligned to
serialize those entries as a JSON array while preserving valid JSON and
letting malformed object payloads fail closed. The fix and full import result
are recorded below; production has not been switched.

## Full-snapshot migration verification

Candidate `v1.1.0-login-workbench-cfdfc32-rc1` contains the normalization fix.
The package SHA-256 is
`0cf4722f726af800101e8bcee7526811a67c140f0f2ebcf97e775025c5304f93` and its
manifest identifies commit `cfdfc327a3d016a122447b97ce6bf3caafda9211`, schema
27, and Agent protocol V8. The package was deployed only to web01 and staged
under the production acceptance directory; production `current` and its active
V1.0 service were not changed.

The migrator imported the protected SQLite snapshot into the separate
`server_panel_v11_stage_0ecff11` PostgreSQL database in one committed migration.
The report records `sourceMutated=false`, 89 table entries with no unverified
entry, 642,185 source rows and 639,634 target rows. The 2,551-row difference is
explicitly accounted for: nine expired/consumed enrollment tokens whose creator
was deleted, and 2,542 health-check records whose user or host was deleted. The
four legacy plugin rows imported and verified; the comma-delimited permissions
are represented as JSON arrays. Spot counts in staging are 247 users, 8 hosts,
161,043 audit events, 4 plugins, and 477,190 system logs. Production SQLite
remains unchanged; this verifies snapshot conversion, not production cutover.
