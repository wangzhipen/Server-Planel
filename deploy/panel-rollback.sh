#!/usr/bin/env bash
# panel-rollback.sh - run as root by server-panel-rollback.service when the
# panel asks (Settings → System) to go back to the release before the
# current one. The panel only writes the request file; this script decides
# which release that is (the newest upgrade backup, as rollback.sh does) and
# reports the outcome in a status file the panel reads.
set -uo pipefail

BASE=/opt/server-panel
DIR=/var/lib/server-panel/upgrade
REQUEST=$DIR/rollback.request
STATUS=$DIR/rollback-status.json
LOG=$DIR/rollback.log

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
[ -f "$REQUEST" ] || exit 0
restore=false
grep -Eq '"restoreDb"[[:space:]]*:[[:space:]]*true' "$REQUEST" && restore=true
rm -f -- "$REQUEST"

from=$(basename "$(readlink -f "$BASE/current")")
to=""
status() {
  local message
  message=$(printf '%s' "$2" | tr '\n\r\t"\' '     ' | cut -c1-400)
  printf '{"state":"%s","message":"%s","restoreDb":%s,"from":"%s","to":"%s","at":"%s"}\n' \
    "$1" "$message" "$restore" "$from" "$to" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$STATUS.tmp"
  chown server-panel:server-panel "$STATUS.tmp" 2>/dev/null || true
  chmod 640 "$STATUS.tmp"
  mv -f -- "$STATUS.tmp" "$STATUS"
}

backup=$(ls -1 "$BASE/backup" 2>/dev/null | grep -E '^[0-9]{8}-[0-9]{6}$' | sort | tail -1)
previous=$( [ -n "$backup" ] && cat "$BASE/backup/$backup/previous-release" 2>/dev/null || true)
to=$(basename "${previous:-}")
if [ -z "$backup" ] || [ -z "$previous" ] || [ ! -x "$previous/server-panel" ]; then
  status failed "no earlier release is kept on this server"
  exit 0
fi
if [ "$restore" = true ] && [ ! -s "$BASE/backup/$backup/server-panel.postgres.dump" ]; then
  status failed "the database backup taken before the last upgrade is missing"
  exit 0
fi

status running ""
if BACKUP="$backup" RESTORE_DB=$([ "$restore" = true ] && echo 1 || echo 0) bash "$BASE/libexec/rollback.sh" > "$LOG" 2>&1; then
  # This backup is used up: a further rollback goes one release further back
  # instead of switching to the same release again.
  mv -- "$BASE/backup/$backup" "$BASE/backup/rolled-back-$backup" 2>/dev/null || true
  status succeeded ""
else
  status failed "$(tail -n 3 "$LOG")"
fi
chown server-panel:server-panel "$LOG" 2>/dev/null || true
exit 0
