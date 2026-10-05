#!/usr/bin/env bash
# Migrates a verified online V8 SQLite snapshot into the inactive V1.1
# production PostgreSQL database, then exercises custom-format dump/restore.
set -euo pipefail
umask 077

readonly SNAPSHOT=/opt/server-panel/backup/v1.1-precutover-live-20261005T033127Z/v8-panel.db
readonly EXPECTED_SNAPSHOT_SHA256=dc1012cccfeae8e94873c745cd0e24e705c22b4d88ee6cd19ea025cb1fca41b9
readonly MIGRATOR=/opt/server-panel/acceptance/v1.1.0-login-workbench-cfdfc32-rc1/payload/server-panel-migrate
readonly SCHEMA=/opt/server-panel/acceptance/v1.1.0-login-workbench-cfdfc32-rc1/payload/internal/migration/postgres_schema.sql
readonly PANEL_ENV=/etc/server-panel.env
readonly DATABASE_NAME=server_panel_v11_prod
readonly DATABASE_ROLE=panel_v11_prod
readonly RUN_DIR=/opt/server-panel/acceptance/v1.1.0-login-workbench-cfdfc32-rc1/production-snapshot-rehearsal-20261005
readonly REPORT="$RUN_DIR/migration-report.json"
readonly DUMP="$RUN_DIR/postgres-roundtrip.dump"

[[ -r "$SNAPSHOT" && -x "$MIGRATOR" && -r "$SCHEMA" && -r "$PANEL_ENV" ]] || {
  echo "required production migration input is unavailable" >&2
  exit 1
}
systemctl is-active --quiet server-panel-v8.service || {
  echo "current V8 service must remain active during candidate database migration" >&2
  exit 1
}
actual_snapshot_sha256=$(sha256sum "$SNAPSHOT" | awk '{print $1}')
[[ "$actual_snapshot_sha256" == "$EXPECTED_SNAPSHOT_SHA256" ]] || {
  echo "production snapshot hash mismatch; refusing migration" >&2
  exit 1
}
[[ ! -e "$RUN_DIR" ]] || {
  echo "production migration evidence directory already exists; refusing overwrite" >&2
  exit 1
}
install -d -m 0700 "$RUN_DIR"

PANEL_DATABASE_URL=$(sed -n 's/^PANEL_DATABASE_URL=//p' "$PANEL_ENV" | tail -n 1)
[[ -n "$PANEL_DATABASE_URL" ]] || { echo "V1.1 PostgreSQL URL is missing" >&2; exit 1; }
export PANEL_DATABASE_URL
database_name=$(python3 -c 'import os, urllib.parse; u=urllib.parse.urlsplit(os.environ["PANEL_DATABASE_URL"]); print(u.path.lstrip("/") or urllib.parse.parse_qs(u.query).get("dbname", [""])[0])')
database_role=$(python3 -c 'import os, urllib.parse; u=urllib.parse.urlsplit(os.environ["PANEL_DATABASE_URL"]); print(u.username or urllib.parse.parse_qs(u.query).get("user", [""])[0])')
[[ "$database_name" == "$DATABASE_NAME" && "$database_role" == "$DATABASE_ROLE" ]] || {
  echo "production PostgreSQL target identity mismatch; refusing migration" >&2
  exit 1
}

eval "$(python3 - <<'PY'
import os
import shlex
from urllib.parse import parse_qs, urlsplit

url = urlsplit(os.environ["PANEL_DATABASE_URL"])
query = parse_qs(url.query)
values = {
    "PGHOST": url.hostname or query.get("host", [""])[0] or "127.0.0.1",
    "PGPORT": str(url.port or query.get("port", ["5432"])[0]),
    "PGDATABASE": url.path.lstrip("/") or query.get("dbname", [""])[0],
    "PGUSER": url.username or query.get("user", [""])[0],
    "PGPASSWORD": url.password or query.get("password", [""])[0],
    "PGSSLMODE": query.get("sslmode", ["disable"])[0],
}
for key, value in values.items():
    print("export " + key + "=" + shlex.quote(value))
PY
)"
[[ "$PGHOST" == 127.0.0.1 && "$PGDATABASE" == "$DATABASE_NAME" && "$PGUSER" == "$DATABASE_ROLE" && -n "$PGPASSWORD" ]] || {
  echo "database connection must remain loopback-only and least-privilege" >&2
  exit 1
}

active_sessions=$(psql --no-password -X --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select count(*) from pg_stat_activity where datname=current_database() and pid<>pg_backend_pid()")
[[ "$active_sessions" == 0 ]] || { echo "candidate database has active sessions; refusing migration" >&2; exit 1; }
psql --no-password -X --no-psqlrc --set=ON_ERROR_STOP=1 --quiet <<'SQL'
DO $panel_empty_target$
DECLARE item record; row_count bigint;
BEGIN
  FOR item IN
    SELECT schemaname, tablename
      FROM pg_tables
     WHERE schemaname NOT IN ('pg_catalog', 'information_schema')
  LOOP
    EXECUTE format('SELECT count(*) FROM %I.%I', item.schemaname, item.tablename) INTO row_count;
    IF row_count > 0 THEN
      RAISE EXCEPTION 'candidate production database is not empty';
    END IF;
  END LOOP;
END
$panel_empty_target$;
SQL

PANEL_DATABASE_URL="$PANEL_DATABASE_URL" "$MIGRATOR" \
  --schema "$SCHEMA" \
  --source-sqlite "$SNAPSHOT" \
  --report "$REPORT" \
  --timeout=10m > "$RUN_DIR/migration-output.json"

counts_before=$(psql --no-password -X --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select (select count(*) from users)||','||(select count(*) from hosts)||','||(select count(*) from tasks)||','||(select count(*) from ai_providers)||','||(select count(*) from audit_events)")
[[ "$counts_before" == 247,8,25,1,161043 ]] || {
  echo "candidate migration aggregate counts do not match the verified source snapshot" >&2
  exit 1
}

PANEL_DATABASE_URL="$PANEL_DATABASE_URL" "$MIGRATOR" \
  --backup-output "$DUMP" \
  --pg-dump "$(command -v pg_dump)" \
  --timeout=10m > "$RUN_DIR/backup-output.txt"
pg_restore --list "$DUMP" > "$RUN_DIR/dump-list.txt"
[[ -s "$RUN_DIR/dump-list.txt" ]] || { echo "PostgreSQL backup archive is empty" >&2; exit 1; }

PANEL_DATABASE_URL="$PANEL_DATABASE_URL" "$MIGRATOR" \
  --restore-input "$DUMP" \
  --pg-restore "$(command -v pg_restore)" \
  --psql "$(command -v psql)" \
  --timeout=10m > "$RUN_DIR/restore-output.txt"

counts_after=$(psql --no-password -X --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select (select count(*) from users)||','||(select count(*) from hosts)||','||(select count(*) from tasks)||','||(select count(*) from ai_providers)||','||(select count(*) from audit_events)")
schema_version=$(psql --no-password -X --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select max(version) from schema_version")
[[ "$counts_after" == "$counts_before" && "$schema_version" == 27 ]] || {
  echo "PostgreSQL round-trip verification did not preserve data/schema" >&2
  exit 1
}
unset PGPASSWORD PANEL_DATABASE_URL
printf 'snapshot=%s\n' "$SNAPSHOT"
printf 'snapshot_sha256=%s\n' "$actual_snapshot_sha256"
printf 'database=%s schema=%s counts(users,hosts,tasks,ai_providers,audit_events)=%s\n' "$DATABASE_NAME" "$schema_version" "$counts_after"
printf 'custom_dump_sha256=%s\n' "$(sha256sum "$DUMP" | awk '{print $1}')"
printf 'migration and PostgreSQL backup/restore round-trip passed; evidence=%s\n' "$RUN_DIR"
