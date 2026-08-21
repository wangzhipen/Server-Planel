#!/usr/bin/env bash
# rollback.sh - restore the previous Server Panel release (and optionally its DB).
set -euo pipefail

BASE=/opt/server-panel
DATA=/var/lib/server-panel
BACKUP_ROOT="$BASE/backup"
HEALTH_URL=${HEALTH_URL:-http://127.0.0.1:3000/health}
READY_URL=${READY_URL:-http://127.0.0.1:3000/ready}

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }

# choose the most recent backup unless BACKUP is supplied
BACKUP=${BACKUP:-$(ls -1 "$BACKUP_ROOT" 2>/dev/null | sort | tail -1)}
[ -n "$BACKUP" ] || { echo "no backups found in $BACKUP_ROOT" >&2; exit 1; }
BACKUP_DIR="$BACKUP_ROOT/$BACKUP"

PREV_RELEASE=$(cat "$BACKUP_DIR/previous-release" 2>/dev/null || true)
[ -n "$PREV_RELEASE" ] || { echo "backup $BACKUP has no previous-release pointer" >&2; exit 1; }

echo "== rollback to $PREV_RELEASE (backup $BACKUP) =="
systemctl stop server-panel.service || true
ln -sfn "$PREV_RELEASE" "$BASE/current"

if [ "${RESTORE_DB:-0}" = "1" ] && [ -f "$BACKUP_DIR/v4-panel.db" ]; then
  cp -p "$BACKUP_DIR/v4-panel.db" "$DATA/data/v4-panel.db"
  chown -R server-panel:server-panel "$DATA"
  echo "database restored from backup"
fi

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
