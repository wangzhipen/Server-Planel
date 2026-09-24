#!/usr/bin/env sh
# Installs the opt-in root-owned structured Docker broker for a non-root Agent.
set -eu

BROKER_BIN=${1:-./server-panel-docker-broker}
AGENT_SERVICE=${AGENT_SERVICE:-server-panel-agent.service}
BROKER_SERVICE=server-panel-docker-broker.service
BROKER_GROUP=panel-docker-broker
BROKER_BIN_PATH=/usr/local/sbin/server-panel-docker-broker
BROKER_UNIT_PATH=/etc/systemd/system/$BROKER_SERVICE
AGENT_DROPIN_DIR=/etc/systemd/system/$AGENT_SERVICE.d
AGENT_DROPIN=$AGENT_DROPIN_DIR/docker-broker.conf

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
[ -x "$BROKER_BIN" ] || { echo "Broker binary is missing or not executable: $BROKER_BIN" >&2; exit 1; }
systemctl is-active --quiet docker.service || { echo "Docker daemon must already be active; refusing to change it." >&2; exit 1; }
AGENT_USER=$(systemctl show -p User "$AGENT_SERVICE" 2>/dev/null | sed -n 's/^User=//p' | head -n 1 || true)
[ -n "$AGENT_USER" ] && [ "$AGENT_USER" != root ] || { echo "Agent must already run under an explicit non-root service user." >&2; exit 1; }
case "$AGENT_USER" in (*[!A-Za-z0-9_.-]*) echo "Agent service account name is invalid." >&2; exit 1;; esac
id -u "$AGENT_USER" >/dev/null 2>&1 || { echo "Agent service account does not exist." >&2; exit 1; }
DOCKER_BINARY=$(command -v docker 2>/dev/null || true)
[ -n "$DOCKER_BINARY" ] && [ -x "$DOCKER_BINARY" ] || { echo "Docker CLI is unavailable; refusing to install the broker." >&2; exit 1; }
case "$DOCKER_BINARY" in (/*) ;; (*) echo "Docker CLI path is invalid." >&2; exit 1;; esac
getent group docker >/dev/null 2>&1 || { echo "The Docker socket group is unavailable; refusing to grant broad fallback access." >&2; exit 1; }

if ! getent group "$BROKER_GROUP" >/dev/null 2>&1; then
  groupadd --system "$BROKER_GROUP"
fi
install -o root -g root -m 0755 "$BROKER_BIN" "$BROKER_BIN_PATH"
install -o root -g root -m 0644 "$(dirname "$0")/../systemd/server-panel-docker-broker.service" "$BROKER_UNIT_PATH"
printf 'PANEL_AGENT_USER=%s\nPANEL_DOCKER_BINARY=%s\n' "$AGENT_USER" "$DOCKER_BINARY" > /etc/server-panel-docker-broker.env
chown root:root /etc/server-panel-docker-broker.env
chmod 0644 /etc/server-panel-docker-broker.env
install -d -o root -g root -m 0755 "$AGENT_DROPIN_DIR"
cat > "$AGENT_DROPIN" <<EOF
[Service]
SupplementaryGroups=$BROKER_GROUP
EOF
chown root:root "$AGENT_DROPIN"
chmod 0644 "$AGENT_DROPIN"
systemctl daemon-reload
systemctl enable "$BROKER_SERVICE"
systemctl restart "$BROKER_SERVICE"
systemctl restart "$AGENT_SERVICE"
systemctl is-active --quiet "$BROKER_SERVICE"
systemctl is-active --quiet "$AGENT_SERVICE"
echo "Restricted Docker broker installed for Agent user $AGENT_USER; Agent was not granted Docker socket or docker-group access."
