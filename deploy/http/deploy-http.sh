#!/usr/bin/env bash
# deploy-http.sh - deploy Server Panel V4 in HTTP-only mode on the production host.
#
# Usage (on the server, as root):
#   RELEASE=v4.0.0 ./deploy-http.sh
#
# Prerequisites on the server:
#   /root/v42-release.tar.gz   (server-panel-v4, server-panel-v4-agent, web/, css/)
#   /root/server-panel-http.service
#   /root/server-panel.env.template
#
# Guarantees:
#   * HTTP only (0.0.0.0:8080). No 443/TLS/certificate/CA/SPKI.
#   * Backup of current release pointer, /etc/server-panel.env and the SQLite DB
#     before any change; automatic rollback on failed health check.
#   * Existing database is never overwritten.
set -euo pipefail

RELEASE=${RELEASE:-v4.0.0}
BASE=/opt/server-panel
REL_DIR="$BASE/releases/$RELEASE"
BACKUP_DIR="$BASE/backup/deploy-$RELEASE-$(date +%Y%m%d-%H%M%S)"
ENV_FILE=/etc/server-panel.env
DB_PATH=/var/lib/server-panel/data/v4-panel.db

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }

echo "== backup =="
install -d -m 750 "$BACKUP_DIR"
[ -L "$BASE/current" ] && readlink -f "$BASE/current" > "$BACKUP_DIR/previous-release"
[ -f "$ENV_FILE" ] && cp -p "$ENV_FILE" "$BACKUP_DIR/server-panel.env.bak"
if [ -f "$DB_PATH" ]; then cp -p "$DB_PATH" "$BACKUP_DIR/v4-panel.db.bak"; echo "db backed up"; fi
echo "backup at $BACKUP_DIR"

echo "== stage release =="
install -d -m 755 "$REL_DIR"
tar -xzf /root/v42-release.tar.gz -C "$REL_DIR"
chmod +x "$REL_DIR/server-panel-v4" "$REL_DIR/server-panel-v4-agent"
id -u server-panel >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin server-panel
install -d -o server-panel -g server-panel -m 750 /var/lib/server-panel/data /var/log/server-panel
chown -R server-panel:server-panel "$REL_DIR"

echo "== env file (600, key generated on server) =="
if [ ! -f "$ENV_FILE" ] || ! grep -q "PANEL_V4_BIND" "$ENV_FILE"; then
  [ -f "$ENV_FILE" ] && cp -p "$ENV_FILE" "$BACKUP_DIR/server-panel.env.orig"
  cp /root/server-panel.env.template "$ENV_FILE"
  KEY=$(head -c 32 /dev/urandom | base64)
  sed -i "s|^PANEL_CREDENTIAL_ENCRYPTION_KEY=.*|PANEL_CREDENTIAL_ENCRYPTION_KEY=$KEY|" "$ENV_FILE"
fi
chmod 600 "$ENV_FILE"

echo "== systemd =="
install -m 644 /root/server-panel-http.service /etc/systemd/system/server-panel.service
systemctl daemon-reload
systemctl enable server-panel >/dev/null 2>&1 || true

echo "== atomic switch + start =="
PREV=$(readlink -f "$BASE/current" 2>/dev/null || true)
ln -sfn "$REL_DIR" "$BASE/current"
systemctl restart server-panel

echo "== health check =="
ok=""
for _ in $(seq 1 20); do
  if curl -fsS http://127.0.0.1:8080/health >/dev/null 2>&1; then ok=1; break; fi
  sleep 1
done
if [ -z "$ok" ]; then
  echo "health check failed - rolling back" >&2
  [ -n "$PREV" ] && ln -sfn "$PREV" "$BASE/current"
  [ -f "$BACKUP_DIR/server-panel.env.bak" ] && cp -p "$BACKUP_DIR/server-panel.env.bak" "$ENV_FILE"
  systemctl restart server-panel || true
  echo "rolled back to $PREV" >&2
  exit 1
fi

echo "== firewall: open TCP 8080 only =="
if systemctl is-active firewalld >/dev/null 2>&1; then
  firewall-cmd --permanent --add-port=8080/tcp >/dev/null && firewall-cmd --reload >/dev/null
else
  if ! iptables -C INPUT -p tcp --dport 8080 -j ACCEPT 2>/dev/null; then
    iptables -I INPUT -p tcp --dport 8080 -j ACCEPT
  fi
fi

echo "== deploy complete =="
curl -fsS http://127.0.0.1:8080/health
echo
systemctl is-active server-panel
