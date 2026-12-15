#!/usr/bin/env bash
# One-time setup of Server Panel's third-party dependencies in containers.
#
#   bash deploy/deps/setup.sh [--write-env] [--pg-port N] [--guacd-port N] [--prometheus-port N]
#        [--panel-port N] [--data-dir DIR] [--mirror cn|global] [--skip postgres,guacd,prometheus]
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
GUACD_PORT=""
PROMETHEUS_PORT=""
PANEL_PORT=""
DATA_DIR=""
MIRROR=${MIRROR:-global}

while [ $# -gt 0 ]; do
  case "$1" in
    --write-env) WRITE_ENV=1 ;;
    --pg-port) PG_PORT=$2; shift ;;
    --guacd-port) GUACD_PORT=$2; shift ;;
    --prometheus-port) PROMETHEUS_PORT=$2; shift ;;
    --panel-port) PANEL_PORT=$2; shift ;;
    --data-dir) DATA_DIR=$2; shift ;;
    --mirror) MIRROR=$2; shift ;;
    --skip) SKIP=$2; shift ;;
    -h|--help) sed -n '2,21p' "$0"; exit 0 ;;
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

# Fresh cloud servers run their first automatic updates for minutes.
apt() { DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=a apt-get -o DPkg::Lock::Timeout=600 -o Acquire::Retries=3 -o Acquire::Languages=none "$@"; }

# docker_host prints the first of Docker's own package site and its mirror
# that answers.
docker_host() {
  local host hosts="https://download.docker.com https://mirrors.aliyun.com/docker-ce"
  if [ "$MIRROR" = cn ]; then hosts="https://mirrors.aliyun.com/docker-ce https://download.docker.com"; fi
  for host in $hosts; do
    if curl -fsSL -m 15 -o /dev/null "$host/linux/centos/gpg"; then echo "$host"; return 0; fi
  done
  echo "neither download.docker.com nor its mirror can be reached" >&2
  return 1
}

# Docker's own packages, for distributions without Docker or compose.
docker_ce_apt() {
  local host os codename
  host=$(docker_host) || return 1
  # shellcheck disable=SC1091
  os=$(. /etc/os-release; case "$ID ${ID_LIKE:-}" in (*ubuntu*) echo ubuntu ;; (*) echo debian ;; esac)
  # shellcheck disable=SC1091
  codename=$(. /etc/os-release; echo "${UBUNTU_CODENAME:-${VERSION_CODENAME:-}}")
  [ -n "$codename" ] || return 1
  apt install -y -qq ca-certificates curl || return 1
  install -d -m 755 /etc/apt/keyrings
  curl -fsSL "$host/linux/$os/gpg" -o /etc/apt/keyrings/docker.asc || return 1
  chmod 644 /etc/apt/keyrings/docker.asc
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] $host/linux/$os $codename stable" > /etc/apt/sources.list.d/docker.list
  if apt update -qq && apt install -y -qq docker-ce docker-ce-cli containerd.io docker-compose-plugin; then return 0; fi
  # A repository that does not know this release must not break apt.
  rm -f /etc/apt/sources.list.d/docker.list
  return 1
}

docker_ce_rpm() {
  local manager=$1 host el
  host=$(docker_host) || return 1
  el=$(rpm -E '%{?rhel}')
  # Distributions without a RHEL number (openEuler, Anolis) take the packages
  # built for a C library no newer than theirs.
  case "$el" in
    7|8|9|10) ;;
    *) if [ "$(ldd --version 2>/dev/null | awk 'NR==1 {split($NF, v, "."); print v[2] + 0}')" -ge 34 ]; then el=9; else el=8; fi ;;
  esac
  printf '[docker-ce-stable]\nname=Docker CE\nbaseurl=%s/linux/centos/%s/$basearch/stable\nenabled=1\ngpgcheck=1\ngpgkey=%s/linux/centos/gpg\n' "$host" "$el" "$host" > /etc/yum.repos.d/docker-ce.repo
  if "$manager" install -y -q docker-ce docker-ce-cli containerd.io docker-compose-plugin; then return 0; fi
  rm -f /etc/yum.repos.d/docker-ce.repo
  return 1
}

install_docker() {
  log "Docker or its compose plugin is missing; installing with the system package manager"
  if command -v apt-get >/dev/null 2>&1; then
    apt update -qq || true
    apt install -y -qq docker.io docker-compose-v2 2>/dev/null || docker_ce_apt
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q docker docker-compose-plugin 2>/dev/null || dnf install -y -q moby-engine docker-compose 2>/dev/null || docker_ce_rpm dnf
  elif command -v yum >/dev/null 2>&1; then
    docker_ce_rpm yum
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

# An installed Docker is never replaced; only its compose plugin is added.
install_compose() {
  log "the Docker compose plugin is missing; installing it"
  if command -v apt-get >/dev/null 2>&1; then
    apt update -qq || true
    apt install -y -qq docker-compose-v2 2>/dev/null || apt install -y -qq docker-compose-plugin 2>/dev/null || apt install -y -qq docker-compose
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q docker-compose-plugin 2>/dev/null || dnf install -y -q docker-compose
  elif command -v yum >/dev/null 2>&1; then
    yum install -y -q docker-compose-plugin
  elif command -v zypper >/dev/null 2>&1; then
    zypper --non-interactive install docker-compose
  fi
}

command -v docker >/dev/null 2>&1 || install_docker
if ! docker compose version >/dev/null 2>&1 && ! command -v docker-compose >/dev/null 2>&1; then install_compose || true; fi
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
    echo "PANEL_GUACD_PORT=${GUACD_PORT:-4822}"
    echo "PANEL_PROMETHEUS_PORT=${PROMETHEUS_PORT:-9090}"
  } > "$SECRETS"
fi
if [ -n "$PG_PORT" ]; then sed -i "s/^PANEL_PG_PORT=.*/PANEL_PG_PORT=$PG_PORT/" "$SECRETS"; fi
if [ -n "$GUACD_PORT" ]; then sed -i "s/^PANEL_GUACD_PORT=.*/PANEL_GUACD_PORT=$GUACD_PORT/" "$SECRETS"; fi
if [ -n "$PROMETHEUS_PORT" ]; then sed -i "s/^PANEL_PROMETHEUS_PORT=.*/PANEL_PROMETHEUS_PORT=$PROMETHEUS_PORT/" "$SECRETS"; fi
# Where the data lives is decided once: moving it later would look like an
# empty database.
if [ -n "$DATA_DIR" ] && ! grep -q '^PANEL_PG_DATA=' "$SECRETS" && ! docker volume inspect server-panel-deps_pgdata >/dev/null 2>&1; then
  case "$DATA_DIR" in /*) ;; *) echo "--data-dir must be an absolute path" >&2; exit 2 ;; esac
  install -d -m 700 "$DATA_DIR/postgres"
  # The Prometheus image runs as nobody (65534).
  install -d -o 65534 -g 65534 -m 755 "$DATA_DIR/prometheus"
  if command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled; then
    chcon -t container_file_t "$DATA_DIR/postgres" "$DATA_DIR/prometheus" || true
  fi
  { echo "PANEL_PG_DATA=$DATA_DIR/postgres"; echo "PANEL_PROM_DATA=$DATA_DIR/prometheus"; } >> "$SECRETS"
fi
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
if [ -n "$PANEL_PORT" ]; then sed -i "s/127\.0\.0\.1:3000/127.0.0.1:$PANEL_PORT/" "$TARGET/prometheus.yml"; fi
ln -sf "$SECRETS" "$TARGET/.env"

# The images, each by the digest of the tested version: a mirror can only
# hand out exactly that content.
image_for() {
  case "$1" in
    postgres) echo "library/postgres 16.16-alpine postgres:16.16-alpine sha256:38fc304aa5b136f221507ef048367b45c83eb46f171b72bb944de128966a79d6" ;;
    guacd) echo "guacamole/guacd 1.5.5 guacamole/guacd:1.5.5 sha256:38232cae271361ef53db46faf5c49fe64049a1320a05b82c597425b69d6ce77e" ;;
    prometheus) echo "prom/prometheus v2.53.2 prom/prometheus:v2.53.2 sha256:cafe963e591c872d38f3ea41ff8eb22cee97917b7c97b5c0ccd43a419f11f613" ;;
  esac
}
pull_image() {
  local repository tag name digest registry registries
  read -r repository tag name digest <<< "$(image_for "$1")"
  if docker image inspect "$name" >/dev/null 2>&1; then return 0; fi
  registries="docker.io docker.m.daocloud.io docker.1ms.run"
  if [ "$MIRROR" = cn ]; then registries="docker.m.daocloud.io docker.1ms.run docker.io"; fi
  for registry in $registries; do
    log "image $name from $registry"
    if timeout 900 docker pull -q "$registry/$repository@$digest" && docker tag "$registry/$repository@$digest" "$name"; then return 0; fi
  done
  echo "could not download the image $name ($tag) from any of: $registries" >&2
  return 1
}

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
  for name in $services; do pull_image "$name"; done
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
  docker exec server-panel-postgres pg_isready -h 127.0.0.1 -p "$PANEL_PG_PORT" >/dev/null 2>&1 || { docker logs --tail 20 server-panel-postgres >&2 || true; echo "PostgreSQL did not start" >&2; exit 1; }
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
