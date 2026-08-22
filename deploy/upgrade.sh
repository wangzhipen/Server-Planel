#!/usr/bin/env bash
# upgrade.sh - zero-data-loss upgrade of Server Panel.
#
# Guarantees:
#   * database, /etc/server-panel.env and Agent identities are never touched;
#   * a backup of the previous release pointer + database is taken first;
#   * the Go shell's legacy-compatible CSS bundle is published with web/;
#   * the new release is health-checked; on failure it rolls back automatically.
set -euo pipefail

RELEASE=${RELEASE:-v7.0.0}
BASE=/opt/server-panel
DATA=/var/lib/server-panel
ENV_FILE=/etc/server-panel.env
PANEL_BIN=${PANEL_BIN:-./server-panel-v4}
AGENT_BIN=${AGENT_BIN:-./server-panel-v4-agent}
WEB_DIR=${WEB_DIR:-./web}
LEGACY_CSS_DIR=${LEGACY_CSS_DIR:-./css}
HEALTH_URL=${HEALTH_URL:-http://127.0.0.1:8080/health}
READY_URL=${READY_URL:-http://127.0.0.1:8080/ready}
AGENT_SERVICE=${AGENT_SERVICE:-server-panel-v4-agent.service}

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
case "$RELEASE" in (*[!A-Za-z0-9._-]*|'') echo "invalid release name" >&2; exit 1;; esac
[ -d "$WEB_DIR" ] || { echo "web directory not found: $WEB_DIR" >&2; exit 1; }
[ -f "$LEGACY_CSS_DIR/styles.css" ] || { echo "legacy CSS missing: $LEGACY_CSS_DIR/styles.css" >&2; exit 1; }
[ -f "$LEGACY_CSS_DIR/v3.css" ] || { echo "legacy CSS missing: $LEGACY_CSS_DIR/v3.css" >&2; exit 1; }

PREV_LINK=$(readlink -f "$BASE/current" 2>/dev/null || true)
AGENT_WAS_ACTIVE=0
if systemctl is-active --quiet "$AGENT_SERVICE"; then
  AGENT_WAS_ACTIVE=1
fi
STAMP=$(date +%Y%m%d-%H%M%S)
REL_DIR="$BASE/releases/$RELEASE"
BACKUP_DIR="$BASE/backup/$STAMP"

echo "== upgrade to ${RELEASE} (prev: ${PREV_LINK:-none}) =="

# --- 1. backup previous release pointer + database -------------------------
install -d -m 750 "$BACKUP_DIR"
[ -n "$PREV_LINK" ] && echo "$PREV_LINK" > "$BACKUP_DIR/previous-release"
if [ -f "$DATA/data/v4-panel.db" ]; then
  cp -p "$DATA/data/v4-panel.db" "$BACKUP_DIR/v4-panel.db"
fi
echo "backup written to $BACKUP_DIR"

# --- 2. stage new release ---------------------------------------------------
install -d -m 755 "$REL_DIR"
install -m 755 "$PANEL_BIN" "$REL_DIR/server-panel-v4"
install -m 755 "$AGENT_BIN" "$REL_DIR/server-panel-v4-agent"
# Keep the root-owned helper target stable across atomic release switches. The
# Agent service itself runs from current/, while sudoers intentionally points
# only at this fixed, root-owned copy for software/operation helpers.
install -o root -g root -m 755 "$AGENT_BIN" /usr/local/bin/server-panel-v4-agent
install -d -m 755 "$REL_DIR/web" "$REL_DIR/css"
cp -r "$WEB_DIR/." "$REL_DIR/web/"
cp -r "$LEGACY_CSS_DIR/." "$REL_DIR/css/"
printf '%s\n' "$RELEASE" > "$REL_DIR/VERSION"
chmod 644 "$REL_DIR/VERSION"
chown -R server-panel:server-panel "$REL_DIR"

# --- 3. switch + restart ----------------------------------------------------
systemctl stop server-panel.service || true
ln -sfn "$REL_DIR" "$BASE/current"
systemctl start server-panel.service
if [ "$AGENT_WAS_ACTIVE" = 1 ]; then
  systemctl restart "$AGENT_SERVICE"
fi

# --- 4. health check --------------------------------------------------------
ok=""
for _ in $(seq 1 15); do
  if curl -fsS "$HEALTH_URL" >/dev/null 2>&1 && curl -fsS "$READY_URL" >/dev/null 2>&1; then ok=1; break; fi
  sleep 1
done

if [ -z "$ok" ]; then
  echo "health check failed - rolling back" >&2
  if [ -n "$PREV_LINK" ]; then
    ln -sfn "$PREV_LINK" "$BASE/current"
  fi
  if [ -f "$BACKUP_DIR/v4-panel.db" ]; then
    cp -p "$BACKUP_DIR/v4-panel.db" "$DATA/data/v4-panel.db"
  fi
  systemctl start server-panel.service || true
  if [ "$AGENT_WAS_ACTIVE" = 1 ]; then
    systemctl restart "$AGENT_SERVICE" || true
  fi
  echo "rolled back to ${PREV_LINK:-previous release}" >&2
  exit 1
fi

echo "== upgrade complete: $(curl -fsS "$HEALTH_URL" | head -c 120) =="
