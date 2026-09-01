#!/usr/bin/env bash
# install.sh - first-time installation of Server Panel V8.9.
#
# Layout created:
#   /opt/server-panel/current  -> releases/<release>
#   /opt/server-panel/releases/<release>/   (server-panel-v4, server-panel-v4-agent, web/, css/)
#   /opt/server-panel/backup/
#   /opt/server-panel/config/
#   /var/lib/server-panel/data/             (SQLite database)
#   /var/log/server-panel/
#   /etc/server-panel.env                   (secrets, mode 600)
#
# Secrets are NEVER written into this script or the code base; they live only in
# /etc/server-panel.env which is generated once with safe defaults.
set -euo pipefail

RELEASE=${RELEASE:-v8.9.0}
BASE=/opt/server-panel
DATA=/var/lib/server-panel
LOG=/var/log/server-panel
ENV_FILE=/etc/server-panel.env
PANEL_BIN=${PANEL_BIN:-./server-panel-v4}
AGENT_BIN=${AGENT_BIN:-./server-panel-v4-agent}
PANELCTL_BIN=${PANELCTL_BIN:-./server-panelctl}
WEB_DIR=${WEB_DIR:-./web}
LEGACY_CSS_DIR=${LEGACY_CSS_DIR:-./css}
HEALTH_URL=${HEALTH_URL:-http://127.0.0.1:8080/health}
READY_URL=${READY_URL:-http://127.0.0.1:8080/ready}

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
[ -d "$WEB_DIR" ] || { echo "web directory not found: $WEB_DIR" >&2; exit 1; }
[ -f "$LEGACY_CSS_DIR/styles.css" ] || { echo "legacy CSS missing: $LEGACY_CSS_DIR/styles.css" >&2; exit 1; }
[ -f "$LEGACY_CSS_DIR/v3.css" ] || { echo "legacy CSS missing: $LEGACY_CSS_DIR/v3.css" >&2; exit 1; }
[ -f "$WEB_DIR/static/generated/api-contract.js" ] || { echo "generated API contract missing" >&2; exit 1; }
[ -f "$WEB_DIR/static/js/api-client.js" ] || { echo "API client missing" >&2; exit 1; }

echo "== Server Panel ${RELEASE} install =="

case "$RELEASE" in (*[!A-Za-z0-9._-]*|'') echo "invalid release name" >&2; exit 1;; esac

# --- system users ---------------------------------------------------------
id -u server-panel      >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin server-panel
id -u server-panel-v4-agent >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin server-panel-v4-agent

# --- directory skeleton ----------------------------------------------------
install -d -m 755 "$BASE" "$BASE/releases" "$BASE/backup" "$BASE/config"
install -d -o server-panel -g server-panel -m 750 "$DATA" "$DATA/data" "$LOG"

# Preserve an existing data file when an installation is being re-run.
STAMP=$(date +%Y%m%d-%H%M%S)
INSTALL_BACKUP="$BASE/backup/install-$STAMP"
install -d -m 750 "$INSTALL_BACKUP"
if [ -f "$DATA/data/v4-panel.db" ]; then
  cp -p "$DATA/data/v4-panel.db" "$INSTALL_BACKUP/v4-panel.db"
fi

REL_DIR="$BASE/releases/$RELEASE"
install -d -m 755 "$REL_DIR"
install -m 755 "$PANEL_BIN" "$REL_DIR/server-panel-v4"
install -m 755 "$AGENT_BIN" "$REL_DIR/server-panel-v4-agent"
install -m 755 "$PANELCTL_BIN" "$REL_DIR/server-panelctl"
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

# --- atomic current symlink -------------------------------------------------
ln -sfn "$REL_DIR" "$BASE/current"

# --- secrets env (generated once, never overwritten on upgrade) -------------
if [ ! -f "$ENV_FILE" ]; then
  KEY=$(head -c 32 /dev/urandom | base64)
  umask 077
  cat > "$ENV_FILE" <<EOF
# Server Panel secrets - mode 600, root only. Never commit this file.
PANEL_CREDENTIAL_ENCRYPTION_KEY=${KEY}
PANEL_AI_API_KEY=
EOF
  chmod 600 "$ENV_FILE"
  echo "generated $ENV_FILE"
fi

# --- systemd ----------------------------------------------------------------
install -m 644 deploy/systemd/server-panel.service /etc/systemd/system/server-panel.service
install -m 644 deploy/systemd/linux-agent.service   /etc/systemd/system/linux-agent.service
systemctl daemon-reload
systemctl enable --now server-panel.service

ok=""
for _ in $(seq 1 15); do
  if curl -fsS "$HEALTH_URL" >/dev/null 2>&1 && curl -fsS "$READY_URL" >/dev/null 2>&1; then ok=1; break; fi
  sleep 1
done
[ -n "$ok" ] || { echo "install health/readiness check failed" >&2; exit 1; }

echo "== install complete =="
echo "panel:  systemctl status server-panel"
echo "logs:   journalctl -u server-panel -f  (or $LOG)"
