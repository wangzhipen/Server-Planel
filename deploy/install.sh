#!/usr/bin/env bash
# install.sh - first-time installation of Server Panel v4.0.0.
#
# Layout created:
#   /opt/server-panel/current  -> releases/<release>
#   /opt/server-panel/releases/<release>/   (server-panel-v4, server-panel-v4-agent, web/)
#   /opt/server-panel/backup/
#   /opt/server-panel/config/
#   /var/lib/server-panel/data/             (SQLite database)
#   /var/log/server-panel/
#   /etc/server-panel.env                   (secrets, mode 600)
#
# Secrets are NEVER written into this script or the code base; they live only in
# /etc/server-panel.env which is generated once with safe defaults.
set -euo pipefail

RELEASE=${RELEASE:-v4.0.0}
BASE=/opt/server-panel
DATA=/var/lib/server-panel
LOG=/var/log/server-panel
ENV_FILE=/etc/server-panel.env
PANEL_BIN=${PANEL_BIN:-./server-panel-v4}
AGENT_BIN=${AGENT_BIN:-./server-panel-v4-agent}
WEB_DIR=${WEB_DIR:-./web}

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }

echo "== Server Panel ${RELEASE} install =="

# --- system users ---------------------------------------------------------
id -u server-panel      >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin server-panel
id -u server-panel-v4-agent >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin server-panel-v4-agent

# --- directory skeleton ----------------------------------------------------
install -d -m 755 "$BASE" "$BASE/releases" "$BASE/backup" "$BASE/config"
install -d -o server-panel -g server-panel -m 750 "$DATA" "$DATA/data" "$LOG"

REL_DIR="$BASE/releases/$RELEASE"
install -d -m 755 "$REL_DIR"
install -m 755 "$PANEL_BIN" "$REL_DIR/server-panel-v4"
install -m 755 "$AGENT_BIN" "$REL_DIR/server-panel-v4-agent"
cp -r "$WEB_DIR" "$REL_DIR/web"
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

echo "== install complete =="
echo "panel:  systemctl status server-panel"
echo "logs:   journalctl -u server-panel -f  (or $LOG)"
