#!/usr/bin/env bash
# upgrade.sh - zero-data-loss upgrade of Server Panel.
#
# Guarantees:
#   * database, /etc/server-panel.env and Agent identities are never touched;
#   * a backup of the previous release pointer + database is taken first;
#   * the React frontend bundle is published with web/;
#   * the new release is health-checked; on failure it rolls back automatically.
set -euo pipefail

# coreutils install clones files on XFS; a clone can fail with ENOSPC when an
# allocation group's refcount reservation is exhausted even though the disk
# has plenty of space. Retry such a file through a plain (non-reflink) copy.
install() {
  if command install "$@" 2>/dev/null; then
    return 0
  fi
  local n=$# src tmp rc
  if [ "$n" -lt 2 ]; then
    command install "$@"
    return
  fi
  src=${*:n-1:1}
  if [ ! -f "$src" ]; then
    command install "$@"
    return
  fi
  tmp=$(mktemp "${TMPDIR:-/tmp}/server-panel-install.XXXXXX")
  cp --reflink=never "$src" "$tmp"
  rc=0
  command install "${@:1:n-2}" "$tmp" "${@:n:1}" || rc=$?
  rm -f "$tmp"
  return "$rc"
}

# An upgrade must finish (or roll back) even when the operator's SSH session
# drops half way. Re-run inside a transient systemd unit, which a closed
# session cannot stop, forwarding the caller's environment; output still
# streams back while the session lasts and always goes to the upgrade log.
if [ -z "${SERVER_PANEL_UPGRADE_DETACHED:-}" ] && [ "$(id -u)" -eq 0 ] && [ -d /run/systemd/system ] && command -v systemd-run >/dev/null 2>&1 \
  && [ "$(systemctl --version 2>/dev/null | awk 'NR==1 {print $2}' | tr -cd '0-9')" -ge 236 ] 2>/dev/null; then
  forward=()
  while IFS= read -r name; do
    case "$name" in _|SHLVL|PWD|OLDPWD|BASH_*|SSH_*|TERM|TERMCAP|LS_COLORS|MAIL|DISPLAY) continue ;; esac
    forward+=("--setenv=$name")
  done < <(compgen -e)
  # systemd before 250 cannot take a variable by name alone, and a value in
  # the arguments would be readable by everyone: hand them over in a file only
  # root can read, which the new process deletes.
  if [ "$(systemctl --version 2>/dev/null | awk 'NR==1 {print $2}' | tr -cd '0-9')" -lt 250 ]; then
    forward_file=$(umask 077; mktemp /run/server-panel-upgrade-env.XXXXXX)
    for name in "${forward[@]}"; do declare -p "${name#--setenv=}"; done > "$forward_file"
    forward=("--setenv=SERVER_PANEL_UPGRADE_ENV=$forward_file")
  fi
  exec systemd-run --quiet --wait --pipe --collect --unit="server-panel-upgrade-$(date +%s)" -p WorkingDirectory="$PWD" \
    --setenv=SERVER_PANEL_UPGRADE_DETACHED=1 "${forward[@]}" /bin/bash "$(readlink -f "$0")" "$@"
fi
if [ -n "${SERVER_PANEL_UPGRADE_ENV:-}" ] && [ -n "${SERVER_PANEL_UPGRADE_DETACHED:-}" ] && [ -f "$SERVER_PANEL_UPGRADE_ENV" ] && [ -O "$SERVER_PANEL_UPGRADE_ENV" ]; then
  # shellcheck disable=SC1090
  . "$SERVER_PANEL_UPGRADE_ENV"
  rm -f -- "$SERVER_PANEL_UPGRADE_ENV"
  unset SERVER_PANEL_UPGRADE_ENV
fi
# Losing the terminal must not kill the upgrade either way.
trap '' HUP PIPE
install -d -m 750 /var/log/server-panel
UPGRADE_LOG=/var/log/server-panel/upgrade-$(date +%Y%m%d-%H%M%S).log
# -p keeps the log complete after the caller's pipe closes (a dropped SSH
# session); older tee without it still logs until then.
if tee --help 2>/dev/null | grep -q -- '--output-error'; then
  exec > >(tee -p -a "$UPGRADE_LOG") 2>&1
else
  exec > >(tee -a "$UPGRADE_LOG") 2>&1
fi
ls -1t /var/log/server-panel/upgrade-*.log 2>/dev/null | tail -n +21 | xargs -r rm -f || true
exec 9>/run/server-panel-upgrade.lock
flock -n 9 || { echo "another panel upgrade is running; try again when it has finished" >&2; exit 1; }
# A previous upgrade that was killed half way is rolled back before anything else.
if [ -f /var/lib/server-panel/upgrade-in-progress ]; then
  echo "a previous upgrade did not finish; restoring the release it replaced first" >&2
  [ -x /usr/local/sbin/server-panel-upgrade-recover ] && /usr/local/sbin/server-panel-upgrade-recover || { echo "could not recover the interrupted upgrade; see /var/lib/server-panel/upgrade-in-progress" >&2; exit 1; }
fi

RELEASE=${RELEASE:-development}
RUNTIME_VERSION=${RUNTIME_VERSION:-$RELEASE}
BASE=/opt/server-panel
DATA=/var/lib/server-panel
ENV_FILE=/etc/server-panel.env
STATIC_RUNTIME_ENV=/etc/server-panel-release.env
PANEL_BIN=${PANEL_BIN:-./server-panel}
PANEL_SERVICE_UNIT=${PANEL_SERVICE_UNIT:-./deploy/systemd/server-panel.service}
PANEL_SERVICE_UNIT_PATH=${PANEL_SERVICE_UNIT_PATH:-/etc/systemd/system/server-panel.service}
AGENT_BIN=${AGENT_BIN:-./server-panel-agent}
DOCKER_BROKER_BIN=${DOCKER_BROKER_BIN:-./server-panel-docker-broker}
DOCKER_BROKER_UNIT=${DOCKER_BROKER_UNIT:-./deploy/systemd/server-panel-docker-broker.service}
DOCKER_BROKER_INSTALLER=${DOCKER_BROKER_INSTALLER:-./deploy/agent/install-docker-broker.sh}
VM_EXECUTOR_BIN=${VM_EXECUTOR_BIN:-./server-panel-vm-executor}
VM_EXECUTOR_UNIT=${VM_EXECUTOR_UNIT:-./deploy/systemd/server-panel-vm-executor.service}
VM_EXECUTOR_INSTALLER=${VM_EXECUTOR_INSTALLER:-./deploy/agent/install-vm-executor.sh}
PANELCTL_BIN=${PANELCTL_BIN:-./server-panelctl}
PANEL_MIGRATE_BIN=${PANEL_MIGRATE_BIN:-./server-panel-migrate}
PANEL_ADMIN_BIN=${PANEL_ADMIN_BIN:-./server-panel-admin}
V8_AGENT_INSTALLER=${V8_AGENT_INSTALLER:-./deploy/agent/install-v8-linux.sh}
V8_AGENT_BIN_PATH=${V8_AGENT_BIN_PATH:-/usr/local/libexec/server-panel-v8/server-panel-agent}
KEEP_RELEASES=${KEEP_RELEASES:-2}
KEEP_BACKUPS=${KEEP_BACKUPS:-3}
WEB_DIR=${WEB_DIR:-./web}
RELEASE_MANIFEST=${RELEASE_MANIFEST:-./release-manifest.json}
RELEASE_CHECKSUMS=${RELEASE_CHECKSUMS:-./SHA256SUMS}
POSTGRES_SCHEMA=${POSTGRES_SCHEMA:-./internal/migration/postgres_schema.sql}
VM_NAT_CONFIG=${VM_NAT_CONFIG:-./deploy/vm/configure-nat-forwarding.sh}
VM_PRIVATE_ENTRY_INSTALLER=${VM_PRIVATE_ENTRY_INSTALLER:-./deploy/vm/install-private-panel-entry.sh}
SCHEMA_VERSION=${SCHEMA_VERSION:-}
# The panel's local port (PANEL_V4_BIND in the environment file, 3000 unless
# the installer found it taken).
PANEL_LOCAL_PORT=$(sed -n 's/^PANEL_V4_BIND=.*:\([0-9][0-9]*\)$/\1/p' "$ENV_FILE" 2>/dev/null | tail -n 1)
PANEL_LOCAL_PORT=${PANEL_LOCAL_PORT:-3000}
HEALTH_URL=${HEALTH_URL:-http://127.0.0.1:$PANEL_LOCAL_PORT/health}
READY_URL=${READY_URL:-http://127.0.0.1:$PANEL_LOCAL_PORT/ready}
AGENT_SERVICE=${AGENT_SERVICE:-server-panel-agent.service}
AGENT_HELPER=${AGENT_HELPER:-/usr/local/bin/server-panel-agent}
BROKER_SERVICE=${BROKER_SERVICE:-server-panel-docker-broker.service}
BROKER_BIN_PATH=${BROKER_BIN_PATH:-/usr/local/sbin/server-panel-docker-broker}
VM_EXECUTOR_SERVICE=${VM_EXECUTOR_SERVICE:-server-panel-vm-executor.service}
VM_EXECUTOR_BIN_PATH=${VM_EXECUTOR_BIN_PATH:-/usr/local/sbin/server-panel-vm-executor}
VM_EXECUTOR_UNIT_PATH=${VM_EXECUTOR_UNIT_PATH:-/etc/systemd/system/server-panel-vm-executor.service}
PG_DUMP_BIN=${PG_DUMP_BIN:-}
PG_RESTORE_BIN=${PG_RESTORE_BIN:-}
PSQL_BIN=${PSQL_BIN:-}
DB_MIGRATION_ATTEMPTED=0

# Persist release storage outside the system partition when an external data
# volume is configured. The managed environment file is intentionally limited
# to non-secret deployment paths and is validated before it is read.
configured_releases_dir=""
configured_releases_mount=""
if [ -L "$STATIC_RUNTIME_ENV" ]; then
  echo "refusing symlink for managed runtime static environment: $STATIC_RUNTIME_ENV" >&2
  exit 1
fi
if [ -e "$STATIC_RUNTIME_ENV" ]; then
  grep -q '^# Managed by deploy/upgrade.sh; selected static assets follow BASE/current\.$' "$STATIC_RUNTIME_ENV" || { echo "refusing to read unmanaged runtime environment: $STATIC_RUNTIME_ENV" >&2; exit 1; }
  configured_releases_dir=$(sed -n 's/^PANEL_RELEASES_DIR=//p' "$STATIC_RUNTIME_ENV" | tail -n 1)
  configured_releases_mount=$(sed -n 's/^PANEL_RELEASES_MOUNT=//p' "$STATIC_RUNTIME_ENV" | tail -n 1)
fi
RELEASES_DIR=${PANEL_RELEASES_DIR:-${configured_releases_dir:-$BASE/releases}}
RELEASES_MOUNT=${PANEL_RELEASES_MOUNT:-$configured_releases_mount}
[ "${RELEASES_DIR#/}" != "$RELEASES_DIR" ] || { echo "release storage directory must be an absolute path" >&2; exit 1; }
if [ -n "$RELEASES_MOUNT" ]; then
  [ "${RELEASES_MOUNT#/}" != "$RELEASES_MOUNT" ] || { echo "release storage mount must be an absolute path" >&2; exit 1; }
  [ ! -L "$RELEASES_MOUNT" ] || { echo "release storage mount must not be a symlink: $RELEASES_MOUNT" >&2; exit 1; }
  mountpoint -q "$RELEASES_MOUNT" || { echo "release storage mount is not mounted: $RELEASES_MOUNT" >&2; exit 1; }
  releases_real=$(realpath -m "$RELEASES_DIR")
  mount_real=$(realpath -e "$RELEASES_MOUNT")
  case "$releases_real/" in "$mount_real/"*) ;; *) echo "release storage is outside its required mount: $RELEASES_DIR" >&2; exit 1;; esac
fi

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
case "$RELEASE" in (*[!A-Za-z0-9._-]*|'') echo "invalid release name" >&2; exit 1;; esac

# Releases contain privileged helpers consumed by the Panel (for example the
# guest Docker broker installer). Keep the immutable code tree outside the
# service account's write boundary. Persistent state belongs under DATA, not
# under BASE. Refuse symlinked roots so this hardening cannot be redirected.
[ "${PANEL_SERVICE_UNIT_PATH#/}" != "$PANEL_SERVICE_UNIT_PATH" ] || { echo "Panel service unit path must be absolute" >&2; exit 1; }
[ ! -L "$PANEL_SERVICE_UNIT_PATH" ] || { echo "Panel service unit path must not be a symlink" >&2; exit 1; }
if [ -e "$PANEL_SERVICE_UNIT_PATH" ]; then
  [ -f "$PANEL_SERVICE_UNIT_PATH" ] || { echo "Panel service unit path must be a regular file" >&2; exit 1; }
fi
for release_root in "$BASE" "$BASE/releases" "$RELEASES_DIR"; do
  [ ! -L "$release_root" ] || { echo "release root must not be a symlink: $release_root" >&2; exit 1; }
done
install -d -o root -g root -m 755 "$BASE" "$BASE/releases" "$RELEASES_DIR"
chown root:root "$BASE" "$BASE/releases" "$RELEASES_DIR"
chmod 755 "$BASE" "$BASE/releases" "$RELEASES_DIR"
[ -d "$WEB_DIR" ] || { echo "web directory not found: $WEB_DIR" >&2; exit 1; }
[ -f "$WEB_DIR/static/react/index.html" ] || { echo "React frontend missing: $WEB_DIR/static/react/index.html" >&2; exit 1; }
[ -f "$WEB_DIR/static/generated/api-contract.js" ] || { echo "generated API contract missing" >&2; exit 1; }
[ -f "$RELEASE_MANIFEST" ] || { echo "candidate release manifest missing: $RELEASE_MANIFEST" >&2; exit 1; }
[ -f "$RELEASE_CHECKSUMS" ] || { echo "candidate release checksums missing: $RELEASE_CHECKSUMS" >&2; exit 1; }
[ -f "$POSTGRES_SCHEMA" ] || { echo "candidate PostgreSQL schema missing: $POSTGRES_SCHEMA" >&2; exit 1; }
[ -x "$VM_EXECUTOR_BIN" ] || { echo "candidate VM executor binary missing" >&2; exit 1; }
[ -x "$PANEL_MIGRATE_BIN" ] || { echo "candidate PostgreSQL migrator binary missing" >&2; exit 1; }
[ -f "$PANEL_SERVICE_UNIT" ] || { echo "candidate Panel service unit missing: $PANEL_SERVICE_UNIT" >&2; exit 1; }
[ -f "$VM_EXECUTOR_UNIT" ] || { echo "candidate VM executor unit missing" >&2; exit 1; }
[ -f "$VM_EXECUTOR_INSTALLER" ] || { echo "candidate VM executor installer missing" >&2; exit 1; }
[ -f "$VM_NAT_CONFIG" ] || { echo "candidate VM NAT helper missing" >&2; exit 1; }
[ -f "$VM_PRIVATE_ENTRY_INSTALLER" ] || { echo "candidate private entry installer missing" >&2; exit 1; }
sha256sum -c "$RELEASE_CHECKSUMS"

manifest_string() {
  sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p" "$RELEASE_MANIFEST" | head -n 1
}
manifest_number() {
  sed -n "s/.*\"$1\":\([0-9][0-9]*\).*/\1/p" "$RELEASE_MANIFEST" | head -n 1
}

# The candidate manifest is generated from the schema used to build this
# release. Do not keep a stale hard-coded schema default here: that makes a
# correctly built release fail unless deployment supplies an undocumented
# override. An explicit operator value is still checked against the manifest.
if [ -z "$SCHEMA_VERSION" ]; then
  SCHEMA_VERSION=$(manifest_number schemaVersion)
fi

CANDIDATE_COMMIT=$(manifest_string commit)
[ -n "$CANDIDATE_COMMIT" ] || { echo "candidate manifest commit is missing" >&2; exit 1; }
[ "$(manifest_string version)" = "$RUNTIME_VERSION" ] || { echo "candidate manifest version does not match requested release" >&2; exit 1; }
[ -n "$SCHEMA_VERSION" ] || { echo "candidate schema version is missing" >&2; exit 1; }
[ "$(manifest_number schemaVersion)" = "$SCHEMA_VERSION" ] || { echo "candidate schema version does not match requested schema version" >&2; exit 1; }
[ "$(manifest_string agentProtocol)" = "v8" ] || { echo "candidate agent protocol is not V8" >&2; exit 1; }

# Frontend manifests are versioned artifacts too. Matching only asset hashes
# allowed an RC to start with a previous candidate's static directory when
# the assets happened to be byte-identical. Validate both manifests against
# the selected release before touching the database or switching `current`.
frontend_manifest="$WEB_DIR/static/frontend-manifest.json"
react_manifest="$WEB_DIR/static/react/frontend-manifest.json"
[ -f "$frontend_manifest" ] || { echo "candidate frontend manifest missing" >&2; exit 1; }
[ -f "$react_manifest" ] || { echo "candidate React manifest missing" >&2; exit 1; }
frontend_version=$(sed -n 's/.*"frontendVersion":[[:space:]]*"\([^"]*\)".*/\1/p' "$frontend_manifest" | head -n 1)
frontend_commit=$(sed -n 's/.*"buildCommit":[[:space:]]*"\([^"]*\)".*/\1/p' "$frontend_manifest" | head -n 1)
react_frontend_version=$(sed -n 's/.*"frontendVersion":[[:space:]]*"\([^"]*\)".*/\1/p' "$react_manifest" | head -n 1)
react_build_commit=$(sed -n 's/.*"buildCommit":[[:space:]]*"\([^"]*\)".*/\1/p' "$react_manifest" | head -n 1)
[ "$frontend_version" = "$RUNTIME_VERSION" ] || { echo "candidate frontend version does not match selected Release" >&2; exit 1; }
[ "$frontend_commit" = "$CANDIDATE_COMMIT" ] || { echo "candidate frontend commit does not match selected Release" >&2; exit 1; }
[ "$react_frontend_version" = "$RUNTIME_VERSION" ] || { echo "candidate React asset version does not match selected Release" >&2; exit 1; }
[ "$react_build_commit" = "$CANDIDATE_COMMIT" ] || { echo "candidate React asset commit does not match selected Release" >&2; exit 1; }

PREV_LINK=$(readlink -f "$BASE/current" 2>/dev/null || true)
PANEL_WAS_ACTIVE=0
if systemctl is-active --quiet server-panel.service; then
  PANEL_WAS_ACTIVE=1
fi
PANEL_SERVICE_UNIT_WAS_PRESENT=0
if [ -f "$PANEL_SERVICE_UNIT_PATH" ]; then
  PANEL_SERVICE_UNIT_WAS_PRESENT=1
fi
AGENT_WAS_ACTIVE=0
if systemctl is-active --quiet "$AGENT_SERVICE"; then
  AGENT_WAS_ACTIVE=1
fi
BROKER_WAS_ACTIVE=0
if systemctl is-active --quiet "$BROKER_SERVICE"; then
  BROKER_WAS_ACTIVE=1
fi
BROKER_BIN_WAS_PRESENT=0
if [ -e "$BROKER_BIN_PATH" ] || [ -L "$BROKER_BIN_PATH" ]; then
  [ -f "$BROKER_BIN_PATH" ] && [ ! -L "$BROKER_BIN_PATH" ] || { echo "Docker broker path must be a regular file: $BROKER_BIN_PATH" >&2; exit 1; }
  BROKER_BIN_WAS_PRESENT=1
fi
VM_EXECUTOR_WAS_ACTIVE=0
if systemctl is-active --quiet "$VM_EXECUTOR_SERVICE"; then
  VM_EXECUTOR_WAS_ACTIVE=1
fi
VM_EXECUTOR_BIN_WAS_PRESENT=0
if [ -e "$VM_EXECUTOR_BIN_PATH" ] || [ -L "$VM_EXECUTOR_BIN_PATH" ]; then
  [ -f "$VM_EXECUTOR_BIN_PATH" ] && [ ! -L "$VM_EXECUTOR_BIN_PATH" ] || { echo "VM executor path must be a regular file: $VM_EXECUTOR_BIN_PATH" >&2; exit 1; }
  VM_EXECUTOR_BIN_WAS_PRESENT=1
fi
VM_EXECUTOR_UNIT_WAS_PRESENT=0
if [ -e "$VM_EXECUTOR_UNIT_PATH" ] || [ -L "$VM_EXECUTOR_UNIT_PATH" ]; then
  [ -f "$VM_EXECUTOR_UNIT_PATH" ] && [ ! -L "$VM_EXECUTOR_UNIT_PATH" ] || { echo "VM executor unit path must be a regular file: $VM_EXECUTOR_UNIT_PATH" >&2; exit 1; }
  VM_EXECUTOR_UNIT_WAS_PRESENT=1
fi
if [ "$VM_EXECUTOR_WAS_ACTIVE" = 1 ] && [ "$VM_EXECUTOR_UNIT_WAS_PRESENT" = 0 ]; then
  echo "active VM executor has no managed unit file to preserve; refusing upgrade" >&2
  exit 1
fi
STAMP=$(date +%Y%m%d-%H%M%S)
REL_DIR="$RELEASES_DIR/$RELEASE"
BACKUP_DIR="$BASE/backup/$STAMP"
STAGE_DIR="$RELEASES_DIR/.${RELEASE}.staging-${STAMP}"

[ ! -e "$REL_DIR" ] || { echo "release already exists: $REL_DIR" >&2; exit 1; }

echo "== upgrade to ${RELEASE} (prev: ${PREV_LINK:-none}) =="

# A full disaster-recovery bundle (database plus keys and certificates) of
# the state being replaced; the dump below is what an automatic rollback uses.
if [ -x "$BASE/current/deploy/panel-backup.sh" ]; then
  "$BASE/current/deploy/panel-backup.sh" --reason pre-upgrade || echo "warning: pre-upgrade panel backup failed; continuing with the upgrade's own database dump" >&2
fi

# --- 1. backup previous release pointer + database -------------------------
install -d -m 750 "$BACKUP_DIR"
[ -n "$PREV_LINK" ] && echo "$PREV_LINK" > "$BACKUP_DIR/previous-release"
if [ "$PANEL_SERVICE_UNIT_WAS_PRESENT" = 1 ]; then
  cp -p "$PANEL_SERVICE_UNIT_PATH" "$BACKUP_DIR/server-panel.service"
fi
if [ -f "$DATA/data/v4-panel.db" ]; then
  cp -p "$DATA/data/v4-panel.db" "$BACKUP_DIR/v4-panel.db"
fi
# V1.1 uses PostgreSQL as the only business-data store. Take a custom-format
# dump before publishing the release or allowing startup migrations. Pass the
# DSN to libpq through the child environment rather than exposing it in argv.
DATABASE_URL=${PANEL_DATABASE_URL:-}
if [ -f "$ENV_FILE" ]; then
  STORED_DATABASE_URL=$(sed -n 's/^PANEL_DATABASE_URL=//p' "$ENV_FILE" | tail -n 1)
  if [ -n "$DATABASE_URL" ] && [ "$DATABASE_URL" != "$STORED_DATABASE_URL" ]; then
    echo "PANEL_DATABASE_URL conflicts with the existing environment file" >&2
    exit 1
  fi
  DATABASE_URL=$STORED_DATABASE_URL
fi
case "$DATABASE_URL" in
  postgres://*|postgresql://*) ;;
  *) echo "PANEL_DATABASE_URL must be configured before upgrading" >&2; exit 1 ;;
esac
# Prefer a complete, versioned PostgreSQL client bundle over PATH. Some older
# hosts keep a 9.x client in /usr/bin alongside the active 12+ server packages;
# selecting only a hard-coded 15.x path then falling back to PATH makes the
# required pre-upgrade database backup fail before the upgrade can proceed.
PG_VERSIONED_BIN_DIR=""
for candidate in $(
  # /opt/server-panel/deps/... holds container wrappers from deploy/deps/setup.sh.
  for candidate in /usr/pgsql-*/bin /usr/lib/postgresql/*/bin /opt/rh/rh-postgresql*/root/usr/bin /opt/server-panel/deps/postgresql/*/bin; do
    [ -x "$candidate/pg_dump" ] && [ -x "$candidate/pg_restore" ] && [ -x "$candidate/psql" ] || continue
    version=$(printf '%s\n' "$candidate" | sed -E \
      -e 's#^/usr/pgsql-([0-9.]+)/bin$#\1#' \
      -e 's#^/usr/lib/postgresql/([0-9.]+)/bin$#\1#' \
      -e 's#^/opt/rh/rh-postgresql([0-9.]+)/root/usr/bin$#\1#' \
      -e 's#^/opt/server-panel/deps/postgresql/([0-9.]+)/bin$#\1#')
    printf '%s\n' "$version" | grep -Eq '^[0-9]+([.][0-9]+)*$' || continue
    printf '%s\t%s\n' "$version" "$candidate"
  done | sort -Vr | cut -f2-
); do
  PG_VERSIONED_BIN_DIR=$candidate
  break
done
if [ -n "$PG_VERSIONED_BIN_DIR" ]; then
  PG_DUMP_BIN=${PG_DUMP_BIN:-$PG_VERSIONED_BIN_DIR/pg_dump}
  PG_RESTORE_BIN=${PG_RESTORE_BIN:-$PG_VERSIONED_BIN_DIR/pg_restore}
  PSQL_BIN=${PSQL_BIN:-$PG_VERSIONED_BIN_DIR/psql}
  case "$PG_VERSIONED_BIN_DIR" in
    /opt/rh/rh-postgresql*/root/usr/bin)
      # RHEL Software Collections binaries need their private libpq directory
      # on the runtime loader path as well as the versioned client executable.
      PG_VERSIONED_LIB_DIR=${PG_VERSIONED_BIN_DIR%/bin}/lib64
      if [ -d "$PG_VERSIONED_LIB_DIR" ]; then
        LD_LIBRARY_PATH="$PG_VERSIONED_LIB_DIR${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
        export LD_LIBRARY_PATH
      fi
      ;;
  esac
fi
if [ -z "$PG_DUMP_BIN" ]; then
  PG_DUMP_BIN=$(command -v pg_dump || true)
fi
[ -n "$PG_DUMP_BIN" ] && [ -x "$PG_DUMP_BIN" ] || { echo "pg_dump is required to protect the PostgreSQL database" >&2; exit 1; }
if [ -z "$PG_RESTORE_BIN" ]; then
  PG_RESTORE_BIN=$(command -v pg_restore || true)
fi
[ -n "$PG_RESTORE_BIN" ] && [ -x "$PG_RESTORE_BIN" ] || { echo "pg_restore is required for a verified database rollback" >&2; exit 1; }
if [ -z "$PSQL_BIN" ]; then
  PSQL_BIN=$(command -v psql || true)
fi
[ -n "$PSQL_BIN" ] && [ -x "$PSQL_BIN" ] || { echo "psql is required for an atomic database rollback" >&2; exit 1; }
# The migration helper parses the DSN and forwards libpq connection values in
# the child environment. Database credentials never appear in pg_dump argv.
PANEL_DATABASE_URL="$DATABASE_URL" "$PANEL_MIGRATE_BIN" --timeout=10m --backup-output "$BACKUP_DIR/server-panel.postgres.dump" --pg-dump "$PG_DUMP_BIN"
[ -s "$BACKUP_DIR/server-panel.postgres.dump" ] || { echo "PostgreSQL backup is empty; refusing to continue" >&2; exit 1; }
if [ -f "$AGENT_HELPER" ]; then
  cp -p "$AGENT_HELPER" "$BACKUP_DIR/server-panel-agent"
fi
if [ "$BROKER_BIN_WAS_PRESENT" = 1 ]; then
  cp -p "$BROKER_BIN_PATH" "$BACKUP_DIR/server-panel-docker-broker"
fi
if [ "$VM_EXECUTOR_BIN_WAS_PRESENT" = 1 ]; then
  cp -p "$VM_EXECUTOR_BIN_PATH" "$BACKUP_DIR/server-panel-vm-executor"
fi
if [ "$VM_EXECUTOR_UNIT_WAS_PRESENT" = 1 ]; then
  cp -p "$VM_EXECUTOR_UNIT_PATH" "$BACKUP_DIR/server-panel-vm-executor.service"
fi
echo "backup written to $BACKUP_DIR"

# From here on an interrupted upgrade must not leave a half-switched panel.
# The marker tells deploy/upgrade-recover.sh (run at boot before the panel,
# and by the next upgrade) how to put the previous release back; an
# unexpected exit of this script rolls back right away.
UPGRADE_MARKER="$DATA/upgrade-in-progress"
write_marker() {
  printf 'BACKUP_DIR=%s\nPREV_LINK=%s\nREL_DIR=%s\nDB_MIGRATION_ATTEMPTED=%s\nAGENT_SERVICE=%s\nAGENT_HELPER=%s\nBROKER_BIN_PATH=%s\nSTARTED=%s\n' \
    "$BACKUP_DIR" "$PREV_LINK" "$REL_DIR" "$DB_MIGRATION_ATTEMPTED" "$AGENT_SERVICE" "$AGENT_HELPER" "$BROKER_BIN_PATH" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$UPGRADE_MARKER.tmp"
  chmod 600 "$UPGRADE_MARKER.tmp"
  mv -f "$UPGRADE_MARKER.tmp" "$UPGRADE_MARKER"
}
ROLLBACK_TRIED=0
upgrade_exit() {
  local rc=$?
  if [ "$rc" -ne 0 ] && [ -f "$UPGRADE_MARKER" ] && [ "$ROLLBACK_TRIED" = 0 ]; then
    echo "upgrade stopped unexpectedly (exit $rc) - rolling back" >&2
    rollback_release || echo "rollback incomplete; inspect $BACKUP_DIR (the panel retries at boot)" >&2
  fi
}
trap upgrade_exit EXIT
trap 'exit 143' TERM INT
if [ -f ./deploy/upgrade-recover.sh ] && [ -f ./deploy/systemd/server-panel-upgrade-recover.service ]; then
  install -o root -g root -m 755 ./deploy/upgrade-recover.sh /usr/local/sbin/server-panel-upgrade-recover
  install -m 644 ./deploy/systemd/server-panel-upgrade-recover.service /etc/systemd/system/server-panel-upgrade-recover.service
  systemctl daemon-reload
  systemctl enable server-panel-upgrade-recover.service >/dev/null 2>&1 || echo "warning: could not enable upgrade recovery at boot" >&2
fi
write_marker

rollback_release() {
  ROLLBACK_TRIED=1
  systemctl stop server-panel.service || true
  if [ "$DB_MIGRATION_ATTEMPTED" = 1 ]; then
    echo "restoring the verified pre-upgrade PostgreSQL snapshot" >&2
    if ! PANEL_DATABASE_URL="$DATABASE_URL" "$REL_DIR/server-panel-migrate" --timeout=10m --restore-input "$BACKUP_DIR/server-panel.postgres.dump" --pg-restore "$PG_RESTORE_BIN" --psql "$PSQL_BIN"; then
      echo "PostgreSQL restore failed; leaving the Panel stopped for recovery" >&2
      return 1
    fi
    DB_MIGRATION_ATTEMPTED=0
  fi
  if [ -n "$PREV_LINK" ]; then
    ln -sfn "$PREV_LINK" "$BASE/current"
  else
    rm -f -- "$BASE/current"
  fi
  if [ -f "$BACKUP_DIR/v4-panel.db" ]; then
    cp -p "$BACKUP_DIR/v4-panel.db" "$DATA/data/v4-panel.db"
  fi
  if [ -f "$BACKUP_DIR/server-panel-agent" ]; then
    install -o root -g root -m 755 "$BACKUP_DIR/server-panel-agent" "$AGENT_HELPER"
  fi
  if [ -f "$BACKUP_DIR/server-panel-docker-broker" ]; then
    install -o root -g root -m 755 "$BACKUP_DIR/server-panel-docker-broker" "$BROKER_BIN_PATH"
  elif [ "$BROKER_BIN_WAS_PRESENT" = 0 ]; then
    rm -f -- "$BROKER_BIN_PATH"
  fi
  if [ -f "$BACKUP_DIR/server-panel-vm-executor" ]; then
    install -o root -g root -m 755 "$BACKUP_DIR/server-panel-vm-executor" "$VM_EXECUTOR_BIN_PATH"
  fi
  if [ -f "$BACKUP_DIR/server-panel-vm-executor.service" ]; then
    install -o root -g root -m 644 "$BACKUP_DIR/server-panel-vm-executor.service" "$VM_EXECUTOR_UNIT_PATH"
  fi
  if [ "$PANEL_SERVICE_UNIT_WAS_PRESENT" = 1 ]; then
    install -o root -g root -m 644 "$BACKUP_DIR/server-panel.service" "$PANEL_SERVICE_UNIT_PATH"
  fi
  # The panel reads this note when it starts and raises an alert, so a
  # rolled-back upgrade is not mistaken for a successful one.
  printf 'RELEASE=%s\nPREVIOUS=%s\nAT=%s\n' "$RELEASE" "$(basename "${PREV_LINK:-none}")" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$DATA/upgrade-rolled-back" || true
  # A hardening drop-in introduced by this upgrade must not outlive it.
  if [ "${LEGACY_HARDENING_CREATED:-0}" = 1 ] && [ -n "${LEGACY_HARDENING_DROPIN:-}" ]; then
    rm -f -- "$LEGACY_HARDENING_DROPIN"
  fi
  systemctl daemon-reload || true
  if [ "$PANEL_WAS_ACTIVE" = 1 ]; then
    systemctl start server-panel.service || true
  fi
  if [ "$VM_EXECUTOR_WAS_ACTIVE" = 1 ]; then
    systemctl restart "$VM_EXECUTOR_SERVICE" || true
  fi
  if [ "$BROKER_WAS_ACTIVE" = 1 ]; then
    systemctl restart "$BROKER_SERVICE" || true
  fi
  if [ "$AGENT_WAS_ACTIVE" = 1 ]; then
    systemctl restart "$AGENT_SERVICE" || true
  fi
  rm -f -- "${UPGRADE_MARKER:-/nonexistent}"
}

# --- 2. stage and verify a complete release before switching ---------------
install -d -m 755 "$STAGE_DIR"
install -m 755 "$PANEL_BIN" "$STAGE_DIR/server-panel"
install -m 755 "$AGENT_BIN" "$STAGE_DIR/server-panel-agent"
install -m 755 "$DOCKER_BROKER_BIN" "$STAGE_DIR/server-panel-docker-broker"
install -m 755 "$VM_EXECUTOR_BIN" "$STAGE_DIR/server-panel-vm-executor"
install -d -m 755 "$STAGE_DIR/deploy/agent" "$STAGE_DIR/deploy/systemd" "$STAGE_DIR/deploy/vm"
install -m 755 "$DOCKER_BROKER_INSTALLER" "$STAGE_DIR/deploy/agent/install-docker-broker.sh"
install -m 644 "$DOCKER_BROKER_UNIT" "$STAGE_DIR/deploy/systemd/server-panel-docker-broker.service"
install -m 755 "$VM_EXECUTOR_INSTALLER" "$STAGE_DIR/deploy/agent/install-vm-executor.sh"
install -m 644 "$VM_EXECUTOR_UNIT" "$STAGE_DIR/deploy/systemd/server-panel-vm-executor.service"
install -m 755 "$VM_NAT_CONFIG" "$STAGE_DIR/deploy/vm/configure-nat-forwarding.sh"
install -m 755 "$VM_PRIVATE_ENTRY_INSTALLER" "$STAGE_DIR/deploy/vm/install-private-panel-entry.sh"
install -m 755 "$PANELCTL_BIN" "$STAGE_DIR/server-panelctl"
install -m 755 "$PANEL_MIGRATE_BIN" "$STAGE_DIR/server-panel-migrate"
# Operator tools ship with the release so admin bootstrap/recovery and the
# dedicated V8 Agent refresh never need files from a build machine.
if [ -x "$PANEL_ADMIN_BIN" ]; then install -m 755 "$PANEL_ADMIN_BIN" "$STAGE_DIR/server-panel-admin"; fi
if [ -f ./deploy/agent/enroll-local-agent.sh ]; then install -m 755 ./deploy/agent/enroll-local-agent.sh "$STAGE_DIR/deploy/agent/enroll-local-agent.sh"; fi
for script in panel-backup.sh panel-restore.sh rollback.sh panel-rollback.sh panel-upgrade.sh; do
  if [ -f "./deploy/$script" ]; then install -m 755 "./deploy/$script" "$STAGE_DIR/deploy/$script"; fi
done
# The Windows Agent and its installer are served to Windows hosts by the panel.
if [ -f ./server-panel-agent.exe ]; then install -m 644 ./server-panel-agent.exe "$STAGE_DIR/server-panel-agent.exe"; fi
# ARM64 Linux Agent and Docker broker, served to arm64 hosts by the panel.
for arm in server-panel-agent-arm64 server-panel-docker-broker-arm64; do
  if [ -f "./$arm" ]; then install -m 755 "./$arm" "$STAGE_DIR/$arm"; fi
done
# The Windows client, served at /desktop/. A release built without it has none.
if [ -f ./desktop/ServerPanel.exe ] && [ -f ./desktop/update.json ]; then
  install -d -m 755 "$STAGE_DIR/desktop"
  install -m 644 ./desktop/ServerPanel.exe "$STAGE_DIR/desktop/ServerPanel.exe"
  install -m 644 ./desktop/update.json "$STAGE_DIR/desktop/update.json"
  if [ -f ./desktop/update-beta.json ]; then install -m 644 ./desktop/ServerPanel-beta.exe ./desktop/update-beta.json "$STAGE_DIR/desktop/"; fi
  for extra in qemu-win64.zip ServerPanel-offline.zip; do if [ -f "./desktop/$extra" ]; then install -m 644 "./desktop/$extra" "$STAGE_DIR/desktop/$extra"; fi; done
fi
if [ -f ./deploy/agent/install-windows.ps1 ]; then install -m 644 ./deploy/agent/install-windows.ps1 "$STAGE_DIR/deploy/agent/install-windows.ps1"; fi
if [ -f "$V8_AGENT_INSTALLER" ]; then
  install -m 755 "$V8_AGENT_INSTALLER" "$STAGE_DIR/deploy/agent/install-v8-linux.sh"
  for unit in server-panel-software-broker.service linux-agent.service; do
    if [ -f "./deploy/systemd/$unit" ]; then install -m 644 "./deploy/systemd/$unit" "$STAGE_DIR/deploy/systemd/$unit"; fi
  done
fi
# Keep the root-owned helper target stable across atomic release switches. Do
# not overwrite it until the new Panel has passed health/ready; otherwise a
# failed release could leave the old Panel pointing at a new helper.
install -d -m 755 "$STAGE_DIR/web"
cp -r "$WEB_DIR/." "$STAGE_DIR/web/"
install -d -m 755 "$STAGE_DIR/internal/migration"
install -m 644 "$POSTGRES_SCHEMA" "$STAGE_DIR/internal/migration/postgres_schema.sql"
printf '%s\n' "$RUNTIME_VERSION" > "$STAGE_DIR/VERSION"
binary_hash=$(sha256sum "$STAGE_DIR/server-panel" | awk '{print $1}')
agent_hash=$(sha256sum "$STAGE_DIR/server-panel-agent" | awk '{print $1}')
docker_broker_hash=$(sha256sum "$STAGE_DIR/server-panel-docker-broker" | awk '{print $1}')
vm_executor_hash=$(sha256sum "$STAGE_DIR/server-panel-vm-executor" | awk '{print $1}')
schema_hash=$(sha256sum "$STAGE_DIR/internal/migration/postgres_schema.sql" | awk '{print $1}')
frontend_hash=$(sed -n 's/.*"assetHash": *"\([^"]*\)".*/\1/p' "$STAGE_DIR/web/static/frontend-manifest.json")
contract_hash=$(sed -n 's/.*"apiContractHash": *"\([^"]*\)".*/\1/p' "$STAGE_DIR/web/static/frontend-manifest.json")
feature_hash=$(sed -n 's/.*"featureManifestHash": *"\([^"]*\)".*/\1/p' "$STAGE_DIR/web/static/frontend-manifest.json")
[ "$binary_hash" = "$(manifest_string binaryHash)" ] || { echo "candidate binary hash does not match release manifest" >&2; exit 1; }
[ "$agent_hash" = "$(manifest_string agentBinaryHash)" ] || { echo "candidate Agent hash does not match release manifest" >&2; exit 1; }
[ "$docker_broker_hash" = "$(manifest_string dockerBrokerHash)" ] || { echo "candidate Docker broker hash does not match release manifest" >&2; exit 1; }
[ "$vm_executor_hash" = "$(manifest_string vmExecutorHash)" ] || { echo "candidate VM executor hash does not match release manifest" >&2; exit 1; }
[ "$schema_hash" = "$(manifest_string postgresSchemaHash)" ] || { echo "candidate PostgreSQL schema hash does not match release manifest" >&2; exit 1; }
[ "$frontend_hash" = "$(manifest_string frontendHash)" ] || { echo "candidate frontend hash does not match release manifest" >&2; exit 1; }
[ "$contract_hash" = "$(manifest_string contractHash)" ] || { echo "candidate contract hash does not match release manifest" >&2; exit 1; }
[ "$feature_hash" = "$(manifest_string featureManifestHash)" ] || { echo "candidate feature manifest hash does not match release manifest" >&2; exit 1; }
[ -n "$frontend_hash" ] && [ -n "$contract_hash" ] && [ -n "$feature_hash" ] || { echo "frontend manifest is incomplete" >&2; exit 1; }
[ "$(sed -n 's/.*"assetHash":[[:space:]]*"\([^"]*\)".*/\1/p' "$frontend_manifest" | head -n 1)" = "$frontend_hash" ] || { echo "candidate frontend manifest asset hash is inconsistent" >&2; exit 1; }
[ "$(sed -n 's/.*"frontendHash":[[:space:]]*"\([^"]*\)".*/\1/p' "$react_manifest" | head -n 1)" = "$frontend_hash" ] || { echo "candidate React asset manifest hash is inconsistent" >&2; exit 1; }
[ "$(sed -n 's/.*"apiContractHash":[[:space:]]*"\([^"]*\)".*/\1/p' "$react_manifest" | head -n 1)" = "$contract_hash" ] || { echo "candidate React contract hash is inconsistent" >&2; exit 1; }
[ -n "$(manifest_string binaryHash)" ] && [ -n "$(manifest_string agentBinaryHash)" ] && [ -n "$(manifest_string dockerBrokerHash)" ] && [ -n "$(manifest_string vmExecutorHash)" ] || { echo "candidate binary hashes are missing from release manifest" >&2; exit 1; }
contract_version=$(sed -n 's/.*version:\"\([^\"]*\)\".*/\1/p' "$STAGE_DIR/web/static/generated/api-contract.js")
[ -n "$contract_version" ] || { echo "contract version unavailable" >&2; exit 1; }
cp "$RELEASE_MANIFEST" "$STAGE_DIR/release-manifest.json"
install -m 644 "$RELEASE_CHECKSUMS" "$STAGE_DIR/SHA256SUMS"
chmod 644 "$STAGE_DIR/VERSION" "$STAGE_DIR/release-manifest.json"
chown -R root:root "$STAGE_DIR"
chmod -R go-w "$STAGE_DIR"
mv "$STAGE_DIR" "$REL_DIR"

# Keep the Panel's static root attached to the atomic `current` pointer. A
# lingering isolated-candidate EnvironmentFile can otherwise override the
# unit's static path and make a new binary serve an older RC's manifest. The
# managed file contains no secrets and is loaded after older drop-ins.
STATIC_RUNTIME_DROPIN_DIR=/etc/systemd/system/server-panel.service.d
STATIC_RUNTIME_DROPIN="$STATIC_RUNTIME_DROPIN_DIR/zzzzzzzz-server-panel-selected-release.conf"
if [ -L "$STATIC_RUNTIME_ENV" ]; then
  echo "refusing symlink for managed runtime static environment: $STATIC_RUNTIME_ENV" >&2
  exit 1
fi
if [ -L "$STATIC_RUNTIME_DROPIN_DIR" ]; then
  echo "refusing symlink for managed systemd drop-in directory: $STATIC_RUNTIME_DROPIN_DIR" >&2
  exit 1
fi
if [ -L "$STATIC_RUNTIME_DROPIN" ]; then
  echo "refusing symlink for managed systemd drop-in: $STATIC_RUNTIME_DROPIN" >&2
  exit 1
fi
if [ -e "$STATIC_RUNTIME_ENV" ]; then
  grep -q '^# Managed by deploy/upgrade.sh; selected static assets follow BASE/current\.$' "$STATIC_RUNTIME_ENV" || { echo "refusing to overwrite unmanaged runtime static environment: $STATIC_RUNTIME_ENV" >&2; exit 1; }
fi
if [ -e "$STATIC_RUNTIME_DROPIN" ]; then
  grep -q '^# Managed by deploy/upgrade.sh; keep after candidate-specific environment files\.$' "$STATIC_RUNTIME_DROPIN" || { echo "refusing to overwrite unmanaged systemd drop-in: $STATIC_RUNTIME_DROPIN" >&2; exit 1; }
fi
for existing_dropin in "$STATIC_RUNTIME_DROPIN_DIR"/*.conf; do
  [ -e "$existing_dropin" ] || continue
  [ "$existing_dropin" = "$STATIC_RUNTIME_DROPIN" ] && continue
  existing_name=${existing_dropin##*/}
  target_name=${STATIC_RUNTIME_DROPIN##*/}
  if [[ "$existing_name" > "$target_name" ]]; then
    echo "a later server-panel systemd drop-in would override selected Release runtime config: $existing_name" >&2
    exit 1
  fi
done
install -d -o root -g root -m 755 "$STATIC_RUNTIME_DROPIN_DIR"
cat > "$STATIC_RUNTIME_ENV" <<EOF
# Managed by deploy/upgrade.sh; selected static assets follow BASE/current.
PANEL_V4_STATIC_DIR=$BASE/current/web/static
PANEL_RELEASES_DIR=$RELEASES_DIR
PANEL_RELEASES_MOUNT=$RELEASES_MOUNT
EOF
cat > "$STATIC_RUNTIME_DROPIN" <<EOF
# Managed by deploy/upgrade.sh; keep after candidate-specific environment files.
[Service]
EnvironmentFile=$STATIC_RUNTIME_ENV
EOF
chown root:root "$STATIC_RUNTIME_ENV" "$STATIC_RUNTIME_DROPIN"
chmod 644 "$STATIC_RUNTIME_ENV" "$STATIC_RUNTIME_DROPIN"
systemctl daemon-reload

# --- 3. switch + restart ----------------------------------------------------
systemctl stop server-panel.service || true
if systemctl is-active --quiet server-panel.service; then
  echo "Server Panel did not stop; refusing to migrate its live database" >&2
  rollback_release || true
  exit 1
fi
install -o root -g root -m 644 "$PANEL_SERVICE_UNIT" "$PANEL_SERVICE_UNIT_PATH"
# systemd < 232 (CentOS 7) silently ignores ProtectSystem=strict and
# ReadWritePaths=, leaving the Panel unsandboxed. Apply the strongest
# equivalent those versions understand.
systemd_version=$(systemctl --version 2>/dev/null | awk 'NR==1 {print $2}')
case "$systemd_version" in (''|*[!0-9]*) systemd_version=999 ;; esac
LEGACY_HARDENING_DROPIN="$STATIC_RUNTIME_DROPIN_DIR/10-legacy-systemd-hardening.conf"
LEGACY_HARDENING_CREATED=0
if [ "$systemd_version" -lt 232 ]; then
  # systemd 219 has no "-" (ignore-missing) prefix for ReadWriteDirectories=,
  # so list only directories that exist now.
  legacy_rw_dirs=""
  for legacy_dir in /var/lib/server-panel /var/log/server-panel /etc/server-panel; do
    if [ -d "$legacy_dir" ] && [ ! -L "$legacy_dir" ]; then legacy_rw_dirs="$legacy_rw_dirs $legacy_dir"; fi
  done
  [ -e "$LEGACY_HARDENING_DROPIN" ] || LEGACY_HARDENING_CREATED=1
  {
    echo "# Managed by deploy/upgrade.sh for systemd $systemd_version."
    echo "[Service]"
    echo "ProtectSystem=full"
    if [ -n "$legacy_rw_dirs" ]; then echo "ReadWriteDirectories=${legacy_rw_dirs# }"; fi
  } > "$LEGACY_HARDENING_DROPIN"
  chmod 644 "$LEGACY_HARDENING_DROPIN"
fi
systemctl daemon-reload
DB_MIGRATION_ATTEMPTED=1
write_marker
if ! PANEL_DATABASE_URL="$DATABASE_URL" "$REL_DIR/server-panel-migrate" --timeout=10m --schema "$REL_DIR/internal/migration/postgres_schema.sql"; then
  echo "PostgreSQL schema migration failed - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi
if ! ln -sfn "$REL_DIR" "$BASE/current"; then
  echo "could not switch the current Release - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi

# Prepare the active VM executor before starting Panel. The installer applies
# the managed vm-data ownership/mode and verifies QEMU traversal access; Panel
# initializes VMLab storage once at startup, so running this afterward leaves
# the VMLab API unavailable until an additional manual Panel restart.
if [ "$VM_EXECUTOR_WAS_ACTIVE" = 1 ]; then
  candidate_vm_executor_hash=$(sha256sum "$REL_DIR/server-panel-vm-executor" | awk '{print $1}')
  installed_vm_executor_hash=$(sha256sum "$VM_EXECUTOR_BIN_PATH" 2>/dev/null | awk '{print $1}' || true)
  vm_executor_pid=$(systemctl show -p MainPID "$VM_EXECUTOR_SERVICE" 2>/dev/null | sed -n 's/^MainPID=//p' | head -n 1)
  case "$vm_executor_pid" in (''|*[!0-9]*|0) vm_executor_pid='' ;; esac
  running_vm_executor_hash=""
  if [ -n "$vm_executor_pid" ]; then
    running_vm_executor_hash=$(sha256sum "/proc/$vm_executor_pid/exe" 2>/dev/null | awk '{print $1}' || true)
  fi
  candidate_vm_executor_unit_hash=$(sha256sum "$REL_DIR/deploy/systemd/server-panel-vm-executor.service" | awk '{print $1}')
  installed_vm_executor_unit_hash=$(sha256sum "$VM_EXECUTOR_UNIT_PATH" 2>/dev/null | awk '{print $1}' || true)
  if [ "$candidate_vm_executor_hash" != "$installed_vm_executor_hash" ] || [ "$candidate_vm_executor_hash" != "$running_vm_executor_hash" ] || [ "$candidate_vm_executor_unit_hash" != "$installed_vm_executor_unit_hash" ]; then
    if ! VM_EXECUTOR_INSTALL_PATH="$VM_EXECUTOR_BIN_PATH" VM_EXECUTOR_UNIT_PATH="$VM_EXECUTOR_UNIT_PATH" VM_EXECUTOR_SERVICE="$VM_EXECUTOR_SERVICE" "$REL_DIR/deploy/agent/install-vm-executor.sh" "$REL_DIR/server-panel-vm-executor"; then
      echo "failed to install VM executor and verify its managed storage access - rolling back" >&2
      if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
      exit 1
    fi
    if ! systemctl restart "$VM_EXECUTOR_SERVICE"; then
      echo "VM executor restart failed - rolling back" >&2
      if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
      exit 1
    fi
  fi
fi

# Panel HTTPS: reuse the installation certificate the Relay already serves so
# Agents that trust it keep working, and open the HTTPS port when firewalld runs.
PANEL_TLS_DIR="$DATA/tls"
# A panel certificate brought along from another machine (a migration keeps
# the data directory) names that machine's address: Agents check the name and
# can never move to HTTPS with it. It is replaced when it names none of this
# host's addresses; an administrator's certificate (custom.crt) is untouched.
panel_cert_stale() {
  [ -f "$PANEL_TLS_DIR/panel.crt" ] || return 1
  cmp -s "$PANEL_TLS_DIR/panel.crt" /etc/server-panel/tls-cert.pem && return 1
  command -v openssl >/dev/null 2>&1 || return 1
  names=$(openssl x509 -in "$PANEL_TLS_DIR/panel.crt" -noout -ext subjectAltName 2>/dev/null | tr ',' '\n' | sed -n 's/.*IP Address://p')
  [ -n "$names" ] || return 1
  for address in $(hostname -I 2>/dev/null); do
    printf '%s\n' "$names" | grep -qxF "$address" && return 1
  done
  return 0
}
if [ -f /etc/server-panel/tls-cert.pem ] && [ -f /etc/server-panel/tls-key.pem ] && panel_cert_stale; then
  stale="$PANEL_TLS_DIR/stale-$(date -u +%Y%m%dT%H%M%SZ)"
  install -d -o server-panel -g server-panel -m 700 "$stale"
  mv -f "$PANEL_TLS_DIR/panel.crt" "$PANEL_TLS_DIR/panel.key" "$stale/" 2>/dev/null || true
  echo "panel HTTPS certificate named another machine; kept in $stale and replaced with the installation certificate"
fi
if [ -f /etc/server-panel/tls-cert.pem ] && [ -f /etc/server-panel/tls-key.pem ] && [ ! -f "$PANEL_TLS_DIR/panel.crt" ]; then
  install -d -o server-panel -g server-panel -m 700 "$PANEL_TLS_DIR"
  install -o server-panel -g server-panel -m 644 /etc/server-panel/tls-cert.pem "$PANEL_TLS_DIR/panel.crt"
  install -o server-panel -g server-panel -m 600 /etc/server-panel/tls-key.pem "$PANEL_TLS_DIR/panel.key"
fi
PANEL_HTTPS_PORT_VALUE=$(sed -n 's/^PANEL_HTTPS_PORT=//p' "$ENV_FILE" 2>/dev/null | tail -n 1)
PANEL_HTTPS_PORT_VALUE=${PANEL_HTTPS_PORT_VALUE:-8443}
if systemctl is-active firewalld >/dev/null 2>&1; then
  firewall-cmd --permanent --add-port="${PANEL_HTTPS_PORT_VALUE}/tcp" >/dev/null 2>&1 && firewall-cmd --reload >/dev/null 2>&1 || echo "warning: open TCP ${PANEL_HTTPS_PORT_VALUE} in the firewall for panel HTTPS" >&2
fi

if ! systemctl start server-panel.service; then
  echo "candidate Panel failed to start - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi

# --- 4. health check --------------------------------------------------------
ok=""
for _ in $(seq 1 15); do
  if curl -fsS "$HEALTH_URL" >/dev/null 2>&1 && curl -fsS "$READY_URL" >/dev/null 2>&1; then ok=1; break; fi
  sleep 1
done

if [ -z "$ok" ]; then
  echo "health check failed - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  echo "rolled back to ${PREV_LINK:-previous release}" >&2
  exit 1
fi

# Confirm that both the executable and static assets used by the live process
# resolve to this exact candidate. Health alone cannot detect a mixed RC.
PANEL_PID=$(systemctl show -p MainPID server-panel.service 2>/dev/null | sed -n 's/^MainPID=//p' | head -n 1)
case "$PANEL_PID" in (''|*[!0-9]*|0) PANEL_PID='' ;; esac
if [ -z "$PANEL_PID" ]; then
  echo "candidate Panel has no live process after health check - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi
running_panel_hash=$(sha256sum "/proc/$PANEL_PID/exe" 2>/dev/null | awk '{print $1}' || true)
if [ "$running_panel_hash" != "$binary_hash" ]; then
  echo "running Panel binary does not match selected Release - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi
running_static_dir=$(tr '\0' '\n' < "/proc/$PANEL_PID/environ" | sed -n 's/^PANEL_V4_STATIC_DIR=//p' | tail -n 1)
if [ "$running_static_dir" != "$BASE/current/web/static" ] || [ "$(readlink -f "$running_static_dir" 2>/dev/null || true)" != "$REL_DIR/web/static" ]; then
  echo "running Panel static directory does not resolve to the selected Release - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi

# --- 4b. post-upgrade gate --------------------------------------------------
# Health only proves the process is up. The new panel now checks the real
# hosts: every Agent that was online before the restart must reconnect and
# answer read-only operations (Linux and Windows). A systematic failure rolls
# the upgrade back. PANEL_UPGRADE_SMOKE=off skips it (not recommended).
SMOKE_TOKEN_FILE="$DATA/smoke.token"
if [ "${PANEL_UPGRADE_SMOKE:-on}" != off ]; then
  smoke_token=""
  for _ in $(seq 1 10); do
    if [ -s "$SMOKE_TOKEN_FILE" ] && [ "$SMOKE_TOKEN_FILE" -nt "$BACKUP_DIR" ]; then smoke_token=$(tr -d '\r\n' < "$SMOKE_TOKEN_FILE"); break; fi
    sleep 1
  done
  if [ -z "$smoke_token" ]; then
    echo "warning: the new panel did not provide the post-upgrade check; skipping it" >&2
  else
    echo "== post-upgrade check: waiting for Agents to reconnect and answer =="
    smoke_report=$(curl -sS -m 360 -X POST -H "X-Smoke-Token: $smoke_token" "http://127.0.0.1:$PANEL_LOCAL_PORT/internal/smoke" 2>&1 || true)
    printf '%s\n' "$smoke_report" | sed -n 's/.*"summary":"\([^"]*\)".*/post-upgrade check: \1/p'
    printf '%s\n' "$smoke_report" | grep -o '"name":"[^"]*","os":"[^"]*","ok":[a-z]*' | sed 's/"name":"\([^"]*\)","os":"\([^"]*\)","ok":\(.*\)/  host \1 (\2): \3/' || true
    case "$smoke_report" in
      *'"ok":true,"version"'*) ;;
      *)
        echo "post-upgrade check failed - rolling back. Report: $DATA/smoke-last.json" >&2
        if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
        exit 1
        ;;
    esac
  fi
fi

# Publish the fixed sudo helper only after Panel health is good. Restarting the
# Agent is part of the commit point; a failed restart restores both pointer and
# helper so the previous release remains executable.
if ! install -o root -g root -m 755 "$REL_DIR/server-panel-agent" "$AGENT_HELPER"; then
  echo "failed to publish Agent helper - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi

# The broker is a fixed root-owned executable outside the release directory.
# Keep its installed bytes aligned with the candidate manifest and restart the
# restricted broker before the Agent reconnects. Preserve the previous binary
# above so every failure path can restore the existing capability boundary.
candidate_broker_hash=$(sha256sum "$REL_DIR/server-panel-docker-broker" | awk '{print $1}')
installed_broker_hash=$(sha256sum "$BROKER_BIN_PATH" 2>/dev/null | awk '{print $1}' || true)
running_broker_hash=""
if [ "$BROKER_WAS_ACTIVE" = 1 ]; then
  broker_pid=$(systemctl show -p MainPID "$BROKER_SERVICE" 2>/dev/null | sed -n 's/^MainPID=//p' | head -n 1)
  case "$broker_pid" in (''|*[!0-9]*|0) broker_pid='' ;; esac
  if [ -n "$broker_pid" ]; then
    running_broker_hash=$(sha256sum "/proc/$broker_pid/exe" 2>/dev/null | awk '{print $1}' || true)
  fi
fi
# Keep an installed broker unit aligned with the release (for example the
# /etc/docker write grant used by registry mirror changes).
broker_unit_installed=/etc/systemd/system/$BROKER_SERVICE
broker_unit_candidate=$REL_DIR/deploy/systemd/server-panel-docker-broker.service
if [ -f "$broker_unit_installed" ] && [ -f "$broker_unit_candidate" ] && ! cmp -s "$broker_unit_candidate" "$broker_unit_installed"; then
  cp -p "$broker_unit_installed" "$BACKUP_DIR/server-panel-docker-broker.service"
  install -d -m 0755 /etc/docker
  install -o root -g root -m 644 "$broker_unit_candidate" "$broker_unit_installed"
  systemctl daemon-reload
  running_broker_hash=unit-changed
fi
if [ "$candidate_broker_hash" != "$installed_broker_hash" ] || [ "$candidate_broker_hash" != "$running_broker_hash" ]; then
  if ! install -o root -g root -m 755 "$REL_DIR/server-panel-docker-broker" "$BROKER_BIN_PATH"; then
    echo "failed to publish Docker broker - rolling back" >&2
    if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
    exit 1
  fi
  if [ "$BROKER_WAS_ACTIVE" = 1 ] && ! systemctl restart "$BROKER_SERVICE"; then
    echo "Docker broker restart failed - rolling back" >&2
    if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
    exit 1
  fi
fi

if [ "$AGENT_WAS_ACTIVE" = 1 ] && ! systemctl restart "$AGENT_SERVICE"; then
  echo "Agent restart failed - rolling back" >&2
  if ! rollback_release; then echo "rollback incomplete; inspect $BACKUP_DIR" >&2; exit 1; fi
  exit 1
fi

DB_MIGRATION_ATTEMPTED=0
# Commit point: the new release is healthy. Later steps are best effort and
# never roll it back.
rm -f -- "$UPGRADE_MARKER"

# The dedicated V8 Agent lives outside the release tree. Refresh it when its
# bytes differ; the installer preserves enrollment and keeps its own backup.
# Best effort: the Agent may be enrolled to another panel and must not fail a
# healthy control-plane upgrade.
# An unenrolled Agent (no config) has nothing to refresh.
if [ -f "$V8_AGENT_BIN_PATH" ] && [ -f /etc/server-panel-agent-v8/config.json ] && [ -f "$REL_DIR/deploy/agent/install-v8-linux.sh" ]; then
  if [ "$(sha256sum "$V8_AGENT_BIN_PATH" | awk '{print $1}')" != "$agent_hash" ]; then
    sh "$REL_DIR/deploy/agent/install-v8-linux.sh" "$REL_DIR/server-panel-agent" || echo "warning: dedicated V8 Agent refresh failed; it keeps running the previous build" >&2
  fi
fi

# Keep release storage bounded: the running release plus its rollback target,
# and the newest upgrade backups. Only directories this script created
# (a VERSION file / a timestamp name) are ever considered.
prune_count=0
for old_release in $(ls -1dt "$RELEASES_DIR"/*/ 2>/dev/null); do
  old_release=${old_release%/}
  [ -f "$old_release/VERSION" ] || continue
  [ "$old_release" = "$REL_DIR" ] && { prune_count=$((prune_count + 1)); continue; }
  [ "$old_release" = "$PREV_LINK" ] && { prune_count=$((prune_count + 1)); continue; }
  prune_count=$((prune_count + 1))
  if [ "$prune_count" -gt "$KEEP_RELEASES" ]; then rm -rf -- "$old_release"; fi
done
for old_backup in $(ls -1d "$BASE/backup"/[0-9]*-[0-9]* 2>/dev/null | sort -r | tail -n +$((KEEP_BACKUPS + 1))); do
  [ "$old_backup" = "$BACKUP_DIR" ] || rm -rf -- "$old_backup"
done

# Managed Prometheus is the only monitoring history backend, but a distribution
# package ships a config that scrapes only itself, leaving every trend chart
# empty. Register the control plane's /metrics once (idempotent, best effort:
# a monitoring hiccup must never fail an otherwise healthy upgrade).
PROMETHEUS_CONFIG=${PROMETHEUS_CONFIG:-/etc/prometheus/prometheus.yml}
prometheus_mode=$(sed -n 's/^PANEL_PROMETHEUS_MODE=//p' "$ENV_FILE" 2>/dev/null | tail -n 1)
panel_metrics_port=$(sed -n 's/^PANEL_V4_BIND=.*:\([0-9][0-9]*\)$/\1/p' "$ENV_FILE" 2>/dev/null | tail -n 1)
if [ "${prometheus_mode:-MANAGED}" = "MANAGED" ] && [ -f "$PROMETHEUS_CONFIG" ] && [ ! -L "$PROMETHEUS_CONFIG" ] && ! grep -Eq "job_name:[[:space:]]*['\"]?server-panel['\"]?[[:space:]]*$" "$PROMETHEUS_CONFIG"; then
  cp -p "$PROMETHEUS_CONFIG" "$BACKUP_DIR/prometheus.yml"
  cat >> "$PROMETHEUS_CONFIG" <<EOF

  # Managed by Server Panel: host metrics exported by the control plane.
  - job_name: 'server-panel'
    scrape_interval: 15s
    static_configs:
    - targets: ['127.0.0.1:${panel_metrics_port:-3000}']
EOF
  if command -v promtool >/dev/null 2>&1 && ! promtool check config "$PROMETHEUS_CONFIG" >/dev/null 2>&1; then
    echo "warning: Prometheus rejected the scrape job; restoring its previous config" >&2
    cp -p "$BACKUP_DIR/prometheus.yml" "$PROMETHEUS_CONFIG"
  else
    systemctl reload prometheus.service 2>/dev/null || systemctl restart prometheus.service 2>/dev/null || echo "warning: reload Prometheus manually to start collecting history" >&2
  fi
fi

# The panel registers its own server as a host; this path unit installs that
# host's Agent when the panel asks (see internal/panelhost).
if [ -f ./deploy/systemd/server-panel-local-agent.path ] && [ -f ./deploy/systemd/server-panel-local-agent.service ]; then
  install -m 644 ./deploy/systemd/server-panel-local-agent.path /etc/systemd/system/server-panel-local-agent.path
  install -m 644 ./deploy/systemd/server-panel-local-agent.service /etc/systemd/system/server-panel-local-agent.service
  systemctl daemon-reload
  systemctl enable --now server-panel-local-agent.path >/dev/null 2>&1 || echo "warning: could not enable server-panel-local-agent.path" >&2
fi

# Daily panel data backup (database, keys, certificates) plus an on-demand
# trigger the settings page uses; see deploy/panel-backup.sh.
if [ -x "$BASE/current/deploy/panel-backup.sh" ] && [ -f ./deploy/systemd/server-panel-backup.timer ]; then
  install -d -o server-panel -g server-panel -m 750 "$DATA/panel-backups"
  for unit in server-panel-backup.service server-panel-backup.timer server-panel-backup.path; do
    install -m 644 "./deploy/systemd/$unit" "/etc/systemd/system/$unit"
  done
  systemctl daemon-reload
  systemctl enable --now server-panel-backup.timer server-panel-backup.path >/dev/null 2>&1 || echo "warning: could not enable the panel backup timer" >&2
  # The first install takes a backup right away instead of waiting a day.
  if ! ls "$DATA/panel-backups"/panel-backup-*.tar.gz >/dev/null 2>&1; then
    systemctl start --no-block server-panel-backup.service || true
  fi
fi

# One-click rollback from Settings → System: the panel writes a request file,
# a root unit runs the helper. The helper and rollback.sh live outside the
# release directories so a rollback to an older release keeps working.
if [ -f ./deploy/panel-rollback.sh ] && [ -f ./deploy/rollback.sh ] && [ -f ./deploy/systemd/server-panel-rollback.path ]; then
  install -d -o root -g root -m 755 "$BASE/libexec"
  install -o root -g root -m 755 ./deploy/rollback.sh "$BASE/libexec/rollback.sh"
  install -o root -g root -m 755 ./deploy/panel-rollback.sh "$BASE/libexec/panel-rollback.sh"
  install -d -o server-panel -g server-panel -m 750 "$DATA/upgrade"
  for unit in server-panel-rollback.service server-panel-rollback.path; do
    install -m 644 "./deploy/systemd/$unit" "/etc/systemd/system/$unit"
  done
  systemctl daemon-reload
  systemctl enable --now server-panel-rollback.path >/dev/null 2>&1 || echo "warning: could not enable the rollback trigger" >&2
fi

# The console recovery command (reset-password, reset-mfa, allow-all-addresses).
if [ -x "$BASE/current/server-panel-admin" ]; then ln -sfn "$BASE/current/server-panel-admin" /usr/local/sbin/server-panel-admin; fi

# One-click upgrade from Settings → System: the panel downloads and checks a
# signed release and writes a request file; the root unit checks it again
# with the installed server-panelctl and runs that release's upgrade.sh.
if [ -f ./deploy/panel-upgrade.sh ] && [ -f ./deploy/systemd/server-panel-upgrade.path ]; then
  install -d -o root -g root -m 755 "$BASE/libexec"
  install -o root -g root -m 755 ./deploy/panel-upgrade.sh "$BASE/libexec/panel-upgrade.sh"
  install -d -o server-panel -g server-panel -m 750 "$DATA/upgrade"
  for unit in server-panel-upgrade.service server-panel-upgrade.path; do
    install -m 644 "./deploy/systemd/$unit" "/etc/systemd/system/$unit"
  done
  systemctl daemon-reload
  systemctl enable server-panel-upgrade.path >/dev/null 2>&1 || echo "warning: could not enable the upgrade trigger" >&2
  # Started, not restarted: when this upgrade itself runs from that unit, a
  # running path unit is left alone.
  systemctl start server-panel-upgrade.path >/dev/null 2>&1 || true
fi

rm -f -- "$UPGRADE_MARKER"
echo "== upgrade complete: $RUNTIME_VERSION / $CANDIDATE_COMMIT / contract $contract_version =="
