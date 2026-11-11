#!/usr/bin/env bash
# One-time setup of Server Panel's third-party dependencies in containers.
#
#   bash deploy/deps/setup.sh [--write-env] [--pg-port N] [--skip postgres,guacd,prometheus]
#
# What it does, on any Linux distribution:
#   1. makes sure Docker and the compose plugin exist (installs them with the
#      distribution's package manager when missing - the only host package);
#   2. starts PostgreSQL 16, guacd 1.5.5 and Prometheus 2.53 from pinned
#      official images, all on 127.0.0.1;
#   3. installs pg_dump/pg_restore/psql wrappers that run inside the
#      PostgreSQL container, so upgrade.sh can back up and roll back without
#      client packages;
#   4. with --write-env, adds PANEL_DATABASE_URL, PANEL_GUACD_ADDR and
#      PANEL_PROMETHEUS_URL to /etc/server-panel.env when they are not set.
#
# Safe to run again: secrets and data volumes are kept, running containers are
# only recreated when their definition changed.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
TARGET=${PANEL_DEPS_DIR:-/opt/server-panel/deps}
SECRETS=/etc/server-panel-deps.env
ENV_FILE=${ENV_FILE:-/etc/server-panel.env}
WRITE_ENV=0
SKIP=""
PG_PORT=""

while [ $# -gt 0 ]; do
  case "$1" in
    --write-env) WRITE_ENV=1 ;;
    --pg-port) PG_PORT=$2; shift ;;
    --skip) SKIP=$2; shift ;;
    -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

[ "$(id -u)" -eq 0 ] || { echo "run as root" >&2; exit 1; }
skipped() { case ",$SKIP," in *",$1,"*) return 0 ;; esac; return 1; }
log() { printf '==> %s\n' "$*"; }

port_busy() {
  if command -v ss >/dev/null 2>&1; then
    ss -ltnH "sport = :$1" 2>/dev/null | grep -q .
  else
    (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
  fi
}

install_docker() {
  log "Docker not found; installing it with the system package manager"
  if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq
    apt-get install -y -qq docker.io docker-compose-v2 || apt-get install -y -qq docker.io docker-compose-plugin
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q docker docker-compose-plugin 2>/dev/null \
      || dnf install -y -q moby-engine docker-compose 2>/dev/null \
      || { dnf install -y -q dnf-plugins-core && dnf config-manager --add-repo https://download.docker.com/linux/centos/docker-ce.repo && dnf install -y -q docker-ce docker-ce-cli containerd.io docker-compose-plugin; }
  elif command -v yum >/dev/null 2>&1; then
    yum install -y -q yum-utils
    yum-config-manager --add-repo https://download.docker.com/linux/centos/docker-ce.repo
    yum install -y -q docker-ce docker-ce-cli containerd.io docker-compose-plugin
  elif command -v zypper >/dev/null 2>&1; then
    zypper --non-interactive install docker docker-compose
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache docker docker-cli-compose
    rc-update add docker default || true
  else
    echo "no supported package manager; install Docker (with the compose plugin) and run this again" >&2
    exit 1
  fi
  systemctl enable --now docker 2>/dev/null || service docker start
}

command -v docker >/dev/null 2>&1 || install_docker
if docker compose version >/dev/null 2>&1; then
  COMPOSE=(docker compose)
elif command -v docker-compose >/dev/null 2>&1; then
  COMPOSE=(docker-compose)
else
  echo "the Docker compose plugin is missing; install docker-compose-plugin and run this again" >&2
  exit 1
fi
docker info >/dev/null 2>&1 || { systemctl start docker 2>/dev/null || true; docker info >/dev/null; }

# prometheus_cap DIR prints a tenth of DIR's filesystem, between 1GB and
# 20GB, as a Prometheus size ("4GB").
prometheus_cap() {
  dir=$1
  while [ ! -d "$dir" ] && [ "$dir" != / ]; do dir=$(dirname "$dir"); done
  total_kb=$(df -Pk "$dir" 2>/dev/null | awk 'NR==2 {print $2}')
  case "$total_kb" in ''|*[!0-9]*) echo 2GB; return ;; esac
  gb=$((total_kb / 1024 / 1024 / 10))
  [ "$gb" -lt 1 ] && gb=1
  [ "$gb" -gt 20 ] && gb=20
  echo "${gb}GB"
}

# Secrets survive re-runs; a new password is generated only once.
if [ ! -f "$SECRETS" ]; then
  umask 077
  {
    echo "PANEL_PG_USER=server_panel"
    echo "PANEL_PG_DATABASE=server_panel"
    echo "PANEL_PG_PASSWORD=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)"
    echo "PANEL_PG_PORT=${PG_PORT:-5432}"
    echo "PANEL_GUACD_PORT=4822"
    echo "PANEL_PROMETHEUS_PORT=9090"
  } > "$SECRETS"
fi
if [ -n "$PG_PORT" ]; then sed -i "s/^PANEL_PG_PORT=.*/PANEL_PG_PORT=$PG_PORT/" "$SECRETS"; fi
# Prometheus keeps at most a tenth of the disk its data lives on (1 to 20
# GB), worked out once; edit PANEL_PROMETHEUS_RETENTION_SIZE to change it.
if ! grep -q '^PANEL_PROMETHEUS_RETENTION_SIZE=' "$SECRETS"; then
  echo "PANEL_PROMETHEUS_RETENTION_SIZE=$(prometheus_cap "$(docker info -f '{{.DockerRootDir}}' 2>/dev/null || echo /var/lib/docker)")" >> "$SECRETS"
fi
# shellcheck disable=SC1090
. "$SECRETS"

install -d -m 755 "$TARGET"
install -m 644 "$HERE/docker-compose.yml" "$TARGET/docker-compose.yml"
install -m 644 "$HERE/prometheus.yml" "$TARGET/prometheus.yml"
ln -sf "$SECRETS" "$TARGET/.env"

services=""
has_service() { case " $services " in *" $1 "*) return 0 ;; esac; return 1; }
for name in postgres guacd prometheus; do
  if skipped "$name"; then continue; fi
  container="server-panel-$name"
  port_var="PANEL_PG_PORT"
  if [ "$name" = guacd ]; then port_var=PANEL_GUACD_PORT; fi
  if [ "$name" = prometheus ]; then port_var=PANEL_PROMETHEUS_PORT; fi
  port=${!port_var}
  if port_busy "$port" && ! docker ps --format '{{.Names}}' | grep -qx "$container"; then
    echo "port $port is already used by another $name (or another program); skipping it." >&2
    echo "  keep using the existing one, or rerun with --skip $name / a different port." >&2
    continue
  fi
  services="$services $name"
done

if [ -n "$services" ]; then
  log "starting:$services"
  # shellcheck disable=SC2086
  (cd "$TARGET" && "${COMPOSE[@]}" --env-file "$SECRETS" up -d $services)
fi

# PostgreSQL client wrappers for upgrade.sh (looked up under this path).
if has_service postgres; then
  log "waiting for PostgreSQL"
  for _ in $(seq 1 60); do
    docker exec server-panel-postgres pg_isready -h 127.0.0.1 -p "$PANEL_PG_PORT" >/dev/null 2>&1 && break
    sleep 1
  done
  major=$(docker exec server-panel-postgres postgres --version | grep -o '[0-9][0-9]*' | head -n 1)
  bin="$TARGET/postgresql/$major/bin"
  install -d -m 755 "$bin"
  for tool in pg_dump pg_restore psql; do
    install -m 755 "$HERE/pg-wrapper.sh" "$bin/$tool"
  done
  log "PostgreSQL client tools: $bin"
fi

DATABASE_URL="postgres://$PANEL_PG_USER:$PANEL_PG_PASSWORD@127.0.0.1:$PANEL_PG_PORT/$PANEL_PG_DATABASE?sslmode=disable"
set_env() {
  local key=$1 value=$2
  if [ -f "$ENV_FILE" ] && grep -q "^$key=" "$ENV_FILE"; then
    echo "   $key already set in $ENV_FILE; left unchanged"
  else
    printf '%s=%s\n' "$key" "$value" >> "$ENV_FILE"
    echo "   $key written to $ENV_FILE"
  fi
}
if [ "$WRITE_ENV" = 1 ]; then
  log "updating $ENV_FILE"
  touch "$ENV_FILE"; chmod 600 "$ENV_FILE"
  if has_service postgres; then set_env PANEL_DATABASE_URL "$DATABASE_URL"; fi
  if has_service guacd; then set_env PANEL_GUACD_ADDR "127.0.0.1:$PANEL_GUACD_PORT"; fi
  if has_service prometheus; then set_env PANEL_PROMETHEUS_URL "http://127.0.0.1:$PANEL_PROMETHEUS_PORT"; fi
else
  log "add these to $ENV_FILE (or rerun with --write-env):"
  echo "   PANEL_DATABASE_URL=postgres://$PANEL_PG_USER:<password in $SECRETS>@127.0.0.1:$PANEL_PG_PORT/$PANEL_PG_DATABASE?sslmode=disable"
  echo "   PANEL_GUACD_ADDR=127.0.0.1:$PANEL_GUACD_PORT"
  echo "   PANEL_PROMETHEUS_URL=http://127.0.0.1:$PANEL_PROMETHEUS_PORT"
fi
(cd "$TARGET" && "${COMPOSE[@]}" --env-file "$SECRETS" ps)
log "done"
