#!/usr/bin/env sh
# Installs the opt-in root-owned structured Docker broker for a non-root Agent.
set -eu

BROKER_BIN=${1:-./server-panel-docker-broker}
AGENT_SERVICE=${AGENT_SERVICE:-server-panel-agent-v8.service}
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
case " $(id -nG "$AGENT_USER") " in *' docker '*|*' sudo '*|*' wheel '*) echo "Agent account already has broad privileges; use the dedicated V8 installer." >&2; exit 1;; esac
[ "$AGENT_USER" = server-panel-v8-agent ] || { echo "Use the dedicated V8 service account." >&2; exit 1; }
for path in "$BROKER_BIN_PATH" "$BROKER_UNIT_PATH" /etc/server-panel-docker-broker.env "$AGENT_DROPIN_DIR" "$AGENT_DROPIN"; do
  [ ! -L "$path" ] || { echo "Managed broker path is a symbolic link." >&2; exit 1; }
done
if [ -f /etc/server-panel-docker-broker.env ]; then
  previous_user=$(sed -n 's/^PANEL_AGENT_USER=//p' /etc/server-panel-docker-broker.env)
  if [ "$previous_user" != "$AGENT_USER" ]; then
    [ -n "${BROKER_PREVIOUS_AGENT_USER:-}" ] && [ "$previous_user" = "$BROKER_PREVIOUS_AGENT_USER" ] || { echo "Existing broker belongs to another account; explicit verified migration is required." >&2; exit 1; }
    [ -n "${BROKER_PREVIOUS_CONFIG_SHA256:-}" ] && [ "$(sha256sum /etc/server-panel-docker-broker.env | awk '{print $1}')" = "$BROKER_PREVIOUS_CONFIG_SHA256" ] || { echo "Previous broker configuration must match the verified migration snapshot." >&2; exit 1; }
    if ps -u "$previous_user" -o args= | grep -E 'server-panel.*agent|agent-runtime[.]py' >/dev/null; then
      echo "Previous broker account still runs an Agent; preserve its broker." >&2; exit 1
    fi
    command -v ss >/dev/null 2>&1 || { echo "Socket client inspection is unavailable." >&2; exit 1; }
    if ss -xnp | grep -F /run/server-panel-docker-broker/broker.sock | grep -F ESTAB >/dev/null; then
      echo "Broker has active clients; defer migration." >&2; exit 1
    fi
  fi
fi
DOCKER_BINARY=$(command -v docker 2>/dev/null || true)
[ -n "$DOCKER_BINARY" ] && [ -x "$DOCKER_BINARY" ] || { echo "Docker CLI is unavailable; refusing to install the broker." >&2; exit 1; }
case "$DOCKER_BINARY" in (/*) ;; (*) echo "Docker CLI path is invalid." >&2; exit 1;; esac
getent group docker >/dev/null 2>&1 || { echo "The Docker socket group is unavailable; refusing to grant broad fallback access." >&2; exit 1; }

if ! getent group "$BROKER_GROUP" >/dev/null 2>&1; then
  groupadd --system "$BROKER_GROUP"
fi
backup=/var/lib/server-panel-agent-installer/docker-$(date -u +%Y%m%dT%H%M%SZ)-$$
install -d -o root -g root -m 0700 "$backup"
# The broker unit grants write access to /etc/docker (registry mirrors only).
install -d -m 0755 /etc/docker
for path in "$BROKER_BIN_PATH" "$BROKER_UNIT_PATH" /etc/server-panel-docker-broker.env "$AGENT_DROPIN"; do
  if [ -f "$path" ]; then cp -p "$path" "$backup/$(basename "$path")"; fi
done
install -o root -g root -m 0755 "$BROKER_BIN" "$BROKER_BIN_PATH"
install -o root -g root -m 0644 "$(dirname "$0")/../systemd/server-panel-docker-broker.service" "$BROKER_UNIT_PATH"
printf 'PANEL_INSTALL_OWNER=server-panel-agent-v8\nPANEL_AGENT_USER=%s\nPANEL_DOCKER_BINARY=%s\n' "$AGENT_USER" "$DOCKER_BINARY" > /etc/server-panel-docker-broker.env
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
