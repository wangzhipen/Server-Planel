#!/usr/bin/env bash
# upgrade-recover.sh - put back the release an interrupted upgrade replaced.
#
# deploy/upgrade.sh writes /var/lib/server-panel/upgrade-in-progress before
# it touches the database or the `current` pointer and removes it once the
# new release is healthy. If the machine rebooted or the script was killed in
# between, this runs (at boot before the panel, or from the next upgrade),
# restores the pre-upgrade database dump when a migration had started, points
# `current` back at the previous release and restores the helper binaries.
# Installed as /usr/local/sbin/server-panel-upgrade-recover.
set -uo pipefail

MARKER=/var/lib/server-panel/upgrade-in-progress
ENV_FILE=/etc/server-panel.env
BASE=/opt/server-panel
[ -f "$MARKER" ] || exit 0
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
log() { echo "server-panel upgrade recovery: $*"; logger -t server-panel-upgrade-recover -- "$*" 2>/dev/null || true; }
value() { sed -n "s/^$1=//p" "$MARKER" | tail -n 1; }

BACKUP_DIR=$(value BACKUP_DIR)
PREV_LINK=$(value PREV_LINK)
DB_MIGRATION_ATTEMPTED=$(value DB_MIGRATION_ATTEMPTED)
AGENT_SERVICE=$(value AGENT_SERVICE)
AGENT_HELPER=$(value AGENT_HELPER)
BROKER_BIN_PATH=$(value BROKER_BIN_PATH)
log "interrupted upgrade found (started $(value STARTED)); restoring ${PREV_LINK:-nothing}"
[ -n "$PREV_LINK" ] && [ -x "$PREV_LINK/server-panel" ] || { log "previous release $PREV_LINK is missing; leaving the marker for manual recovery"; exit 1; }

systemctl stop server-panel.service 2>/dev/null || true
if [ "$DB_MIGRATION_ATTEMPTED" = 1 ]; then
  DUMP="$BACKUP_DIR/server-panel.postgres.dump"
  [ -s "$DUMP" ] || { log "pre-upgrade database dump $DUMP is missing"; exit 1; }
  DATABASE_URL=$(sed -n 's/^PANEL_DATABASE_URL=//p' "$ENV_FILE" | tail -n 1)
  PG_BIN=""
  for candidate in $(ls -d /opt/server-panel/deps/postgresql/*/bin /usr/pgsql-*/bin /usr/lib/postgresql/*/bin 2>/dev/null | sort -V -r); do
    if [ -x "$candidate/pg_restore" ] && [ -x "$candidate/psql" ]; then PG_BIN=$candidate; break; fi
  done
  PG_RESTORE=${PG_BIN:+$PG_BIN/pg_restore}; PG_RESTORE=${PG_RESTORE:-$(command -v pg_restore || true)}
  PSQL=${PG_BIN:+$PG_BIN/psql}; PSQL=${PSQL:-$(command -v psql || true)}
  # At boot PostgreSQL (a container) may still be starting.
  restored=""
  for attempt in $(seq 1 30); do
    if PANEL_DATABASE_URL="$DATABASE_URL" "$PREV_LINK/server-panel-migrate" --timeout=10m --restore-input "$DUMP" --pg-restore "$PG_RESTORE" --psql "$PSQL"; then
      restored=1
      break
    fi
    log "database restore attempt $attempt failed; retrying in 10s"
    sleep 10
  done
  [ -n "$restored" ] || { log "could not restore the pre-upgrade database; the panel stays stopped"; exit 1; }
  log "database restored from $DUMP"
fi
ln -sfn "$PREV_LINK" "$BASE/current"
if [ -n "$AGENT_HELPER" ] && [ -f "$BACKUP_DIR/server-panel-agent" ]; then
  install -o root -g root -m 755 "$BACKUP_DIR/server-panel-agent" "$AGENT_HELPER"
fi
if [ -n "$BROKER_BIN_PATH" ] && [ -f "$BACKUP_DIR/server-panel-docker-broker" ]; then
  install -o root -g root -m 755 "$BACKUP_DIR/server-panel-docker-broker" "$BROKER_BIN_PATH"
fi
if [ -f "$BACKUP_DIR/server-panel.service" ]; then
  install -o root -g root -m 644 "$BACKUP_DIR/server-panel.service" /etc/systemd/system/server-panel.service
fi
systemctl daemon-reload
# Read by the panel at start: it raises an alert about the rolled-back upgrade.
printf 'RELEASE=%s\nPREVIOUS=%s\nAT=%s\n' "$(basename "$(value REL_DIR)")" "$(basename "$PREV_LINK")" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > /var/lib/server-panel/upgrade-rolled-back || true
rm -f "$MARKER"
# --no-block: this unit is ordered before the panel, so waiting for the
# panel to start from inside it would deadlock.
systemctl start --no-block server-panel.service || true
[ -n "$AGENT_SERVICE" ] && systemctl try-restart --no-block "$AGENT_SERVICE" 2>/dev/null || true
log "restored $PREV_LINK"
