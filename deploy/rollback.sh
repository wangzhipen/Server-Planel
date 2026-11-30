#!/usr/bin/env bash
# rollback.sh - restore the previous Server Panel release (and optionally its DB).
#
#   BACKUP=<stamp>   backup directory under /opt/server-panel/backup (default: newest)
#   RESTORE_DB=1     also restore the pre-upgrade PostgreSQL dump taken by upgrade.sh
set -euo pipefail

BASE=/opt/server-panel
BACKUP_ROOT="$BASE/backup"
ENV_FILE=/etc/server-panel.env
# The panel's local port (PANEL_V4_BIND in the environment file, 3000 unless
# the installer found it taken).
PANEL_LOCAL_PORT=$(sed -n 's/^PANEL_V4_BIND=.*:\([0-9][0-9]*\)$/\1/p' "$ENV_FILE" 2>/dev/null | tail -n 1)
PANEL_LOCAL_PORT=${PANEL_LOCAL_PORT:-3000}
HEALTH_URL=${HEALTH_URL:-http://127.0.0.1:$PANEL_LOCAL_PORT/health}
READY_URL=${READY_URL:-http://127.0.0.1:$PANEL_LOCAL_PORT/ready}

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }

# choose the most recent backup unless BACKUP is supplied
BACKUP=${BACKUP:-$(ls -1 "$BACKUP_ROOT" 2>/dev/null | grep -E '^[0-9]{8}-[0-9]{6}$' | sort | tail -1)}
[ -n "$BACKUP" ] || { echo "no backups found in $BACKUP_ROOT" >&2; exit 1; }
case "$BACKUP" in (*/*|.*) echo "invalid backup name: $BACKUP" >&2; exit 1;; esac
BACKUP_DIR="$BACKUP_ROOT/$BACKUP"

PREV_RELEASE=$(cat "$BACKUP_DIR/previous-release" 2>/dev/null || true)
[ -n "$PREV_RELEASE" ] || { echo "backup $BACKUP has no previous-release pointer" >&2; exit 1; }
[ -x "$PREV_RELEASE/server-panel" ] || { echo "previous release is missing: $PREV_RELEASE" >&2; exit 1; }

echo "== rollback to $PREV_RELEASE (backup $BACKUP) =="
systemctl stop server-panel.service || true

if [ "${RESTORE_DB:-0}" = "1" ]; then
  DUMP="$BACKUP_DIR/server-panel.postgres.dump"
  [ -s "$DUMP" ] || { echo "backup $BACKUP has no PostgreSQL dump" >&2; exit 1; }
  MIGRATE="$PREV_RELEASE/server-panel-migrate"
  [ -x "$MIGRATE" ] || MIGRATE="$(readlink -f "$BASE/current")/server-panel-migrate"
  [ -x "$MIGRATE" ] || { echo "server-panel-migrate not found" >&2; exit 1; }
  DATABASE_URL=$(sed -n 's/^PANEL_DATABASE_URL=//p' "$ENV_FILE" | tail -n 1)
  case "$DATABASE_URL" in postgres://*|postgresql://*) ;; *) echo "PANEL_DATABASE_URL missing in $ENV_FILE" >&2; exit 1;; esac
  # Same client discovery order as upgrade.sh: newest versioned bundle, then PATH.
  PG_BIN_DIR=$(for d in /usr/pgsql-*/bin /usr/lib/postgresql/*/bin /opt/rh/rh-postgresql*/root/usr/bin /opt/server-panel/deps/postgresql/*/bin; do
    [ -x "$d/pg_restore" ] && [ -x "$d/psql" ] && echo "$d"; done | sort -V | tail -n 1)
  if [ -n "$PG_BIN_DIR" ]; then
    PG_RESTORE_BIN=${PG_RESTORE_BIN:-$PG_BIN_DIR/pg_restore}
    PSQL_BIN=${PSQL_BIN:-$PG_BIN_DIR/psql}
    case "$PG_BIN_DIR" in /opt/rh/*) export LD_LIBRARY_PATH="${PG_BIN_DIR%/bin}/lib64${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}";; esac
  fi
  PG_RESTORE_BIN=${PG_RESTORE_BIN:-$(command -v pg_restore || true)}
  PSQL_BIN=${PSQL_BIN:-$(command -v psql || true)}
  [ -x "$PG_RESTORE_BIN" ] && [ -x "$PSQL_BIN" ] || { echo "pg_restore and psql are required" >&2; exit 1; }
  PANEL_DATABASE_URL="$DATABASE_URL" "$MIGRATE" --timeout=10m --restore-input "$DUMP" --pg-restore "$PG_RESTORE_BIN" --psql "$PSQL_BIN"
  echo "database restored from $DUMP"
fi

ln -sfn "$PREV_RELEASE" "$BASE/current"
systemctl start server-panel.service
for _ in $(seq 1 15); do
  if curl -fsS "$HEALTH_URL" >/dev/null 2>&1 && curl -fsS "$READY_URL" >/dev/null 2>&1; then
    echo "health check passed"
    exit 0
  fi
  sleep 1
done
echo "rollback health check failed" >&2
exit 1
