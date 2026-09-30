#!/usr/bin/env sh
# Installs the opt-in restricted Docker broker inside one disposable VM.
# The SSH account receives access only to the broker socket group; it is never
# added to the Docker group and the Panel service is never run as root.
set -eu

BROKER_BIN=${1:-/tmp/server-panel-docker-broker}
BROKER_UNIT=${2:-/tmp/server-panel-docker-broker.service}
BROKER_USER=${PANEL_DOCKER_BROKER_USER:-ubuntu}
BROKER_GROUP=panel-docker-broker
BROKER_SERVICE=server-panel-docker-broker.service
BROKER_BIN_PATH=/usr/local/sbin/server-panel-docker-broker
BROKER_UNIT_PATH=/etc/systemd/system/$BROKER_SERVICE
BROKER_ENV_PATH=/etc/server-panel-docker-broker.env
COMPOSE_ROOT=/opt/server-panel/compose
COMPOSE_PROJECT_DIR=$COMPOSE_ROOT/server-panel-acceptance-compose-smoke

[ "$(id -u)" -eq 0 ] || { echo "Run this installer as root." >&2; exit 1; }
case "$BROKER_USER" in (''|root|*[!A-Za-z0-9_.-]*) echo "Broker account is invalid." >&2; exit 1;; esac
id -u "$BROKER_USER" >/dev/null 2>&1 || { echo "Broker account does not exist." >&2; exit 1; }
[ -x "$BROKER_BIN" ] || { echo "Broker executable is unavailable." >&2; exit 1; }
[ -f "$BROKER_UNIT" ] || { echo "Broker unit file is unavailable." >&2; exit 1; }
systemctl is-active --quiet docker.service || { echo "Docker must already be active; the installer will not start or restart it." >&2; exit 1; }
[ -S /run/docker.sock ] || { echo "Docker socket is unavailable." >&2; exit 1; }
docker_group=$(stat -c %G /run/docker.sock)
[ "$docker_group" = docker ] || { echo "Docker socket group is not the expected docker group." >&2; exit 1; }
case " $(id -nG "$BROKER_USER") " in (*" docker "*) echo "Refusing to use a Docker-group account." >&2; exit 1;; esac
getent group docker >/dev/null 2>&1 || { echo "Docker group is unavailable." >&2; exit 1; }

for existing in "$BROKER_BIN_PATH" "$BROKER_UNIT_PATH" "$BROKER_ENV_PATH"; do
  [ ! -e "$existing" ] || { echo "A broker installation already exists; inspect it before changing it." >&2; exit 1; }
done

if ! getent group "$BROKER_GROUP" >/dev/null 2>&1; then
  groupadd --system "$BROKER_GROUP"
fi
usermod -aG "$BROKER_GROUP" "$BROKER_USER"
install -o root -g root -m 0755 "$BROKER_BIN" "$BROKER_BIN_PATH"
install -o root -g root -m 0644 "$BROKER_UNIT" "$BROKER_UNIT_PATH"
printf 'PANEL_AGENT_USER=%s\nPANEL_DOCKER_BINARY=%s\n' "$BROKER_USER" "$(command -v docker)" > "$BROKER_ENV_PATH"
chown root:root "$BROKER_ENV_PATH"
chmod 0644 "$BROKER_ENV_PATH"
install -d -o root -g root -m 0700 /etc/server-panel-docker-broker

if [ ! -e "$COMPOSE_ROOT" ]; then
  install -d -o root -g root -m 0755 "$COMPOSE_ROOT"
fi
[ -d "$COMPOSE_ROOT" ] && [ ! -L "$COMPOSE_ROOT" ] || { echo "Compose root is not a safe directory." >&2; exit 1; }
if [ ! -e "$COMPOSE_PROJECT_DIR" ]; then
  # The broker runs as root with an empty capability set. Give its dedicated
  # primary group traversal/read access without granting Docker socket access
  # or adding the Agent account to the Docker group. Setgid keeps uploaded
  # Compose files in the broker-readable group.
  install -d -o "$BROKER_USER" -g "$BROKER_GROUP" -m 2750 "$COMPOSE_PROJECT_DIR"
fi
[ -d "$COMPOSE_PROJECT_DIR" ] && [ ! -L "$COMPOSE_PROJECT_DIR" ] || { echo "Acceptance project path is not a safe directory." >&2; exit 1; }
[ "$(stat -c %U "$COMPOSE_PROJECT_DIR")" = "$BROKER_USER" ] || { echo "Acceptance project directory has a different owner." >&2; exit 1; }
[ "$(stat -c %G "$COMPOSE_PROJECT_DIR")" = "$BROKER_GROUP" ] || { echo "Acceptance project directory has an unexpected broker group." >&2; exit 1; }
[ "$(stat -c %a "$COMPOSE_PROJECT_DIR")" = 2750 ] || { echo "Acceptance project directory has unexpected permissions." >&2; exit 1; }

systemctl daemon-reload
systemctl enable "$BROKER_SERVICE" >/dev/null
systemctl restart "$BROKER_SERVICE"
socket_ready=0
attempt=0
while [ "$attempt" -lt 10 ]; do
  if systemctl is-active --quiet "$BROKER_SERVICE" &&
    [ -S /run/server-panel-docker-broker/broker.sock ] &&
    [ "$(stat -c %U /run/server-panel-docker-broker/broker.sock)" = root ] &&
    [ "$(stat -c %G /run/server-panel-docker-broker/broker.sock)" = "$BROKER_GROUP" ] &&
    [ "$(stat -c %a /run/server-panel-docker-broker/broker.sock)" = 660 ]; then
    socket_ready=1
    break
  fi
  attempt=$((attempt + 1))
  sleep 1
done
if [ "$socket_ready" -ne 1 ]; then
  systemctl --no-pager --full status "$BROKER_SERVICE" >&2 || true
  echo "Restricted Docker broker socket did not become ready with the expected owner, group and mode." >&2
  exit 1
fi
systemctl is-active --quiet docker.service || { echo "Docker changed state during broker installation." >&2; exit 1; }
case " $(id -nG "$BROKER_USER") " in (*" $BROKER_GROUP "*) ;; (*) echo "Broker account did not receive the restricted socket group." >&2; exit 1;; esac
echo "Restricted Docker broker installed; the SSH user has no Docker-group membership."
