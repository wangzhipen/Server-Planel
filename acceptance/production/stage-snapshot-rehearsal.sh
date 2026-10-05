#!/usr/bin/env bash
# Rehearses the current live SQLite snapshot against an isolated PostgreSQL database.
# This must never target the active production service database.
set -euo pipefail
umask 077

readonly SNAPSHOT=/opt/server-panel/backup/v1.1-precutover-live-20261005T030627Z/v8-panel.db
readonly EXPECTED_SNAPSHOT_SHA256=355fb8fe6985be3794914f607f5965b4e76916a15bc1c935f791dc481ba850db
readonly CANDIDATE=/opt/server-panel/acceptance/v1.1.0-login-workbench-cfdfc32-rc1/payload
readonly MIGRATOR="$CANDIDATE/server-panel-migrate"
readonly SCHEMA="$CANDIDATE/internal/migration/postgres_schema.sql"
readonly ENV_FILE=/var/lib/pgsql/v11-stage-dsn.env
readonly TARGET_DATABASE=server_panel_v11_stage
readonly RUN_DIR=/opt/server-panel/acceptance/v1.1.0-login-workbench-cfdfc32-rc1/snapshot-rehearsal-20261005-d
readonly REPORT="$RUN_DIR/migration-report.json"
readonly DUMP="$RUN_DIR/stage-roundtrip.dump"

[[ -r "$SNAPSHOT" && -x "$MIGRATOR" && -r "$SCHEMA" && -r "$ENV_FILE" ]] || {
  echo "required snapshot rehearsal input is unavailable" >&2
  exit 1
}
actual_snapshot_sha256=$(sha256sum "$SNAPSHOT" | awk '{print $1}')
[[ "$actual_snapshot_sha256" == "$EXPECTED_SNAPSHOT_SHA256" ]] || {
  echo "snapshot hash mismatch; refusing migration" >&2
  exit 1
}
if [[ -e "$RUN_DIR" ]]; then
  [[ -d "$RUN_DIR" ]] && [[ -z "$(find "$RUN_DIR" -mindepth 1 -print -quit)" ]] || {
    echo "snapshot rehearsal output is not empty; refusing to overwrite" >&2
    exit 1
  }
else
  install -d -m 0700 "$RUN_DIR"
fi

set -a
. "$ENV_FILE"
set +a
: "${PANEL_DATABASE_URL:?stage database DSN is missing}"

source_database=$(python3 -c 'import os, urllib.parse; u=urllib.parse.urlsplit(os.environ["PANEL_DATABASE_URL"]); print(u.path.lstrip("/") or urllib.parse.parse_qs(u.query).get("dbname", [""])[0])')
[[ "$source_database" == "$TARGET_DATABASE" ]] || {
  echo "stage DSN database is '$source_database', not the expected isolated target; refusing migration" >&2
  exit 1
}
export TARGET_DATABASE
export PANEL_DATABASE_URL="$(python3 - <<'PY'
import os
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit

source = urlsplit(os.environ["PANEL_DATABASE_URL"])
if source.scheme not in ("postgres", "postgresql"):
    raise SystemExit("invalid isolated stage DSN")
query = parse_qsl(source.query, keep_blank_values=True)
if source.path and source.path != "/":
    path = "/" + os.environ["TARGET_DATABASE"]
else:
    path = source.path or ""
    query = [(key, value) for key, value in query if key != "dbname"]
    query.append(("dbname", os.environ["TARGET_DATABASE"]))
print(urlunsplit((source.scheme, source.netloc, path, urlencode(query), source.fragment)))
PY
)"

database_name=$(psql "$PANEL_DATABASE_URL" --no-psqlrc --set=ON_ERROR_STOP=1 -Atc 'select current_database()')
[[ "$database_name" == "$TARGET_DATABASE" ]] || {
  echo "target database identity mismatch; refusing migration" >&2
  exit 1
}
active_sessions=$(psql "$PANEL_DATABASE_URL" --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select count(*) from pg_stat_activity where datname=current_database() and pid<>pg_backend_pid()")
[[ "$active_sessions" == 0 ]] || {
  echo "isolated target has active sessions; refusing migration" >&2
  exit 1
}
psql "$PANEL_DATABASE_URL" --no-psqlrc --set=ON_ERROR_STOP=1 --quiet <<'SQL'
DO $panel_empty_target$
DECLARE item record; row_count bigint; has_rows boolean := false; marker_count bigint; marker_version bigint;
BEGIN
  FOR item IN
    SELECT schemaname, tablename
      FROM pg_tables
     WHERE schemaname NOT IN ('pg_catalog', 'information_schema')
  LOOP
    EXECUTE format('SELECT count(*) FROM %I.%I', item.schemaname, item.tablename) INTO row_count;
    IF item.schemaname = 'public' AND item.tablename = 'schema_version' THEN
      EXECUTE format('SELECT count(*), COALESCE(max(version), 0) FROM %I.%I', item.schemaname, item.tablename) INTO marker_count, marker_version;
      IF marker_count = 1 AND marker_version IN (26, 27) THEN
        CONTINUE;
      END IF;
    END IF;
    IF row_count > 0 THEN
      has_rows := true;
      RAISE NOTICE 'isolated target existing rows: %.% = %', item.schemaname, item.tablename, row_count;
    END IF;
  END LOOP;
  IF has_rows THEN
    RAISE EXCEPTION 'isolated target database requires an empty destination';
  END IF;
END
$panel_empty_target$;
SQL

PANEL_DATABASE_URL="$PANEL_DATABASE_URL" "$MIGRATOR" \
  --schema "$SCHEMA" \
  --source-sqlite "$SNAPSHOT" \
  --report "$REPORT" \
  --timeout=10m

counts_before=$(psql "$PANEL_DATABASE_URL" --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select (select count(*) from users)||','||(select count(*) from hosts)||','||(select count(*) from tasks)||','||(select count(*) from ai_providers)||','||(select count(*) from audit_events)")
echo "migrated aggregate counts (users,hosts,tasks,ai_providers,audit_events): $counts_before"

PANEL_DATABASE_URL="$PANEL_DATABASE_URL" "$MIGRATOR" \
  --backup-output "$DUMP" \
  --pg-dump "$(command -v pg_dump)" \
  --timeout=10m
pg_restore --list "$DUMP" >/dev/null

PANEL_DATABASE_URL="$PANEL_DATABASE_URL" "$MIGRATOR" \
  --restore-input "$DUMP" \
  --pg-restore "$(command -v pg_restore)" \
  --psql "$(command -v psql)" \
  --timeout=10m

counts_after=$(psql "$PANEL_DATABASE_URL" --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select (select count(*) from users)||','||(select count(*) from hosts)||','||(select count(*) from tasks)||','||(select count(*) from ai_providers)||','||(select count(*) from audit_events)")
[[ "$counts_after" == "$counts_before" ]] || {
  echo "round-trip restore changed aggregate counts" >&2
  exit 1
}
schema_version=$(psql "$PANEL_DATABASE_URL" --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select max(version) from schema_version")
[[ "$schema_version" == 27 ]] || {
  echo "schema version mismatch after round-trip restore" >&2
  exit 1
}
sha256sum "$DUMP" "$REPORT"
echo "isolated snapshot migration and PostgreSQL backup/restore round-trip passed"
