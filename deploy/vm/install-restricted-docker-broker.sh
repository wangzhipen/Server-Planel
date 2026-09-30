#!/usr/bin/env sh
# Fixed product Software adapter. Never changes the SSH user's Docker group.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
BIN=${1:?broker release binary required}
UNIT=${2:?broker unit required}
USER_NAME=${3:?SSH account required}
BIN_HASH=${4:?broker checksum required}
UNIT_HASH=${5:?unit checksum required}
ACTION=${6:-install}
SERVICE=server-panel-docker-broker.service
GROUP=panel-docker-broker
DEST=/usr/local/sbin/server-panel-docker-broker
UNIT_DEST=/etc/systemd/system/server-panel-docker-broker.service
ENV_DEST=/etc/server-panel-docker-broker.env
ROOT=/opt/server-panel/compose
PROJECT=$ROOT/server-panel-acceptance-compose-smoke
STATE=/etc/server-panel-docker-broker/install-transaction
fail() { echo "$1" >&2; exit 1; }
[ "$(id -u)" = 0 ] || fail 'Administrator installation permission is required.'
case "$USER_NAME" in (''|root|*[!a-z0-9_-]*) fail 'A non-root SSH account is required.';; esac
case "$BIN_HASH:$UNIT_HASH" in (*[!a-f0-9:]*) fail 'Invalid release checksums.';; esac
[ "${#BIN_HASH}" = 64 ] && [ "${#UNIT_HASH}" = 64 ] || fail 'Invalid release checksums.'
case "$ACTION" in (install|repair|upgrade|uninstall) ;; (*) fail 'Unsupported broker operation.';; esac
id -u "$USER_NAME" >/dev/null 2>&1 || fail 'SSH account is unavailable.'
case " $(id -nG "$USER_NAME") " in (*" docker "*) fail 'Refusing a Docker-group account.';; esac
safe_path() {
  current=$1
  while [ "$current" != / ]; do
    [ ! -L "$current" ] || fail 'Installation path contains a symbolic link.'
    if [ -e "$current" ]; then
      [ "$(stat -c %u "$current")" = 0 ] || fail 'Installation path is not administrator-owned.'
      [ -z "$(find "$current" -maxdepth 0 -perm /022 -print)" ] || fail 'Installation path is writable by another account.'
    fi
    current=$(dirname "$current")
  done
}
for item in "$DEST" "$UNIT_DEST" "$ENV_DEST" "$ROOT" /etc/server-panel-docker-broker /run/server-panel-docker-broker-install.lock "$STATE"; do safe_path "$item"; done
command -v flock >/dev/null || fail 'Installation locking support is unavailable.'
exec 9>/run/server-panel-docker-broker-install.lock
flock -n 9 || fail 'Another broker installation is active.'
ensure_stopped() {
  actual_state=$(systemctl show "$SERVICE" --property=ActiveState --value) || fail 'Broker stop state cannot be verified; recovery snapshot retained.'
  case "$actual_state" in (inactive|failed) ;; (*) fail 'Broker has not stopped; recovery snapshot retained.';; esac
}
clear_transaction() {
  rm -f -- "$STATE/previous.bin" "$STATE/previous.unit" "$STATE/previous.env" "$STATE/kind" "$STATE/active" "$STATE/added" "$STATE/account" "$STATE/ready" "$STATE/enabled" "$STATE/member" || fail 'Protected transaction cleanup failed.'
  rm -f -- "$STATE/committed" || fail 'Protected commit marker cleanup failed.'
  rmdir -- "$STATE" || fail 'Protected transaction directory cleanup failed.'
}
restore_transaction() {
  [ -f "$STATE/ready" ] || fail 'An incomplete protected installation snapshot needs administrator inspection.'
  for snapshot in "$STATE/ready" "$STATE/kind" "$STATE/active" "$STATE/account" "$STATE/added" "$STATE/enabled" "$STATE/member"; do safe_path "$snapshot"; done
  grep -qx 'server-panel-broker-install-v1' "$STATE/ready" || fail 'Unrecognized installation snapshot.'
  account=$(cat "$STATE/account")
  [ "$account" = "$USER_NAME" ] || fail 'Installation snapshot belongs to another account.'
  was_active=$(cat "$STATE/active")
  was_managed=$(cat "$STATE/kind")
  case "$was_active:$was_managed:$(cat "$STATE/added")" in (0:0:0|0:0:1|0:1:0|0:1:1|1:0:0|1:0:1|1:1:0|1:1:1) ;; (*) fail 'Invalid installation snapshot metadata.';; esac
  systemctl stop "$SERVICE" >/dev/null 2>&1 || true
  ensure_stopped
  if [ "$was_managed" = 1 ]; then
    for snapshot in "$STATE/previous.bin" "$STATE/previous.unit" "$STATE/previous.env"; do safe_path "$snapshot"; done
    cp -p -- "$STATE/previous.bin" "$DEST" || fail 'Previous broker binary restore failed; snapshot retained.'
    cp -p -- "$STATE/previous.unit" "$UNIT_DEST" || fail 'Previous broker unit restore failed; snapshot retained.'
    cp -p -- "$STATE/previous.env" "$ENV_DEST" || fail 'Previous broker metadata restore failed; snapshot retained.'
  else
    systemctl disable "$SERVICE" >/dev/null 2>&1 || { [ ! -e "$UNIT_DEST" ] || fail 'Previous broker disable failed; snapshot retained.'; }
    rm -f -- "$DEST" "$UNIT_DEST" "$ENV_DEST" || fail 'New broker cleanup failed; snapshot retained.'
  fi
  systemctl daemon-reload || fail 'Broker reload during recovery failed; snapshot retained.'
  case "$(cat "$STATE/member")" in
    1) usermod -aG "$GROUP" "$USER_NAME" || fail 'Original broker membership restore failed; snapshot retained.';;
    0) case " $(id -nG "$USER_NAME") " in (*" $GROUP "*) gpasswd -d "$USER_NAME" "$GROUP" >/dev/null || fail 'Original broker membership restore failed; snapshot retained.';; esac;;
    *) fail 'Invalid original broker membership.';;
  esac
  case "$(cat "$STATE/enabled")" in
    1) systemctl enable "$SERVICE" >/dev/null || fail 'Original broker autostart restore failed; snapshot retained.';;
    0) if [ "$was_managed" = 1 ]; then systemctl disable "$SERVICE" >/dev/null || fail 'Original broker autostart restore failed; snapshot retained.'; fi;;
    *) fail 'Invalid original broker autostart state.';;
  esac
  if [ "$was_active" = 1 ]; then
    systemctl restart "$SERVICE" || fail 'Previous broker restart failed; snapshot retained.'
    systemctl is-active --quiet "$SERVICE" || fail 'Previous broker could not be restored.'
  fi
  clear_transaction
}
# Recover an interrupted installation before checking current hashes. The
# snapshot is fixed-path, administrator-only data, not sourceable shell text.
if [ -e "$STATE" ]; then
  if [ -f "$STATE/committed" ]; then
    safe_path "$STATE/committed"
    grep -qx 'server-panel-broker-install-committed-v1' "$STATE/committed" || fail 'Invalid committed installation marker.'
    clear_transaction
  else restore_transaction; fi
fi
managed=0
added=0
if [ -e "$ENV_DEST" ]; then
  [ -f "$ENV_DEST" ] && grep -qx 'PANEL_INSTALL_OWNER=server-panel-software-v1' "$ENV_DEST" || fail 'Existing broker configuration is not owned by this adapter.'
  grep -qx "PANEL_AGENT_USER=$USER_NAME" "$ENV_DEST" || fail 'Existing broker belongs to another account.'
  old_bin=$(sed -n 's/^PANEL_BINARY_SHA256=//p' "$ENV_DEST")
  old_unit=$(sed -n 's/^PANEL_UNIT_SHA256=//p' "$ENV_DEST")
  [ "$(sha256sum "$DEST" | cut -d ' ' -f1)" = "$old_bin" ] || fail 'Installed broker binary changed outside the adapter.'
  [ "$(sha256sum "$UNIT_DEST" | cut -d ' ' -f1)" = "$old_unit" ] || fail 'Installed broker unit changed outside the adapter.'
  added=$(sed -n 's/^PANEL_GROUP_ADDED=//p' "$ENV_DEST")
  case "$added" in (0|1) ;; (*) fail 'Invalid managed group metadata.';; esac
  managed=1
else
  [ ! -e "$DEST" ] && [ ! -e "$UNIT_DEST" ] || fail 'An unmanaged broker installation already exists.'
fi
bin_tmp=''
unit_tmp=''
env_tmp=''
snapshot_tmp=''
transaction=0
cleanup() {
  result=$?
  trap - EXIT HUP INT TERM
  if [ "$transaction" = 1 ]; then
    if (restore_transaction); then echo 'Previous broker installation restored after failure.' >&2
    else echo 'Broker rollback incomplete; protected recovery snapshot retained.' >&2; result=1; fi
  fi
  rm -f -- ${bin_tmp:+"$bin_tmp"} ${unit_tmp:+"$unit_tmp"} ${env_tmp:+"$env_tmp"}
  if [ -n "$snapshot_tmp" ] && [ -d "$snapshot_tmp" ]; then
    rm -f -- "$snapshot_tmp/previous.bin" "$snapshot_tmp/previous.unit" "$snapshot_tmp/previous.env" "$snapshot_tmp/kind" "$snapshot_tmp/active" "$snapshot_tmp/added" "$snapshot_tmp/account" "$snapshot_tmp/ready" "$snapshot_tmp/enabled" "$snapshot_tmp/member"
    rmdir -- "$snapshot_tmp" || { echo 'Unpromoted protected snapshot cleanup failed.' >&2; result=1; }
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
prepare_transaction() {
install -d -o root -g root -m 0700 /etc/server-panel-docker-broker
snapshot_tmp=$(mktemp -d /etc/server-panel-docker-broker/.install-transaction.XXXXXXXXXX)
printf '%s\n' "$managed" > "$snapshot_tmp/kind"
was_active=0
if systemctl is-active --quiet "$SERVICE"; then was_active=1; fi
printf '%s\n' "$was_active" > "$snapshot_tmp/active"
printf '%s\n' "$USER_NAME" > "$snapshot_tmp/account"
printf '%s\n' "$added" > "$snapshot_tmp/added"
original_member=0
case " $(id -nG "$USER_NAME") " in (*" $GROUP "*) original_member=1;; esac
printf '%s\n' "$original_member" > "$snapshot_tmp/member"
load_state=$(systemctl show "$SERVICE" --property=LoadState --value 2>/dev/null || true)
case "$load_state" in
  not-found) enabled=0;;
  loaded) original_enabled=$(systemctl is-enabled "$SERVICE" 2>/dev/null || true)
    case "$original_enabled" in (enabled) enabled=1;; (disabled|static|indirect) enabled=0;; (*) fail 'Broker autostart state cannot be verified.';; esac;;
  *) fail 'Broker unit load state cannot be verified.';;
esac
printf '%s\n' "$enabled" > "$snapshot_tmp/enabled"
if [ "$managed" = 1 ]; then
  cp -p -- "$DEST" "$snapshot_tmp/previous.bin"
  cp -p -- "$UNIT_DEST" "$snapshot_tmp/previous.unit"
  cp -p -- "$ENV_DEST" "$snapshot_tmp/previous.env"
fi
printf 'server-panel-broker-install-v1\n' > "$snapshot_tmp/ready"
mv -- "$snapshot_tmp" "$STATE"
transaction=1
}
if [ "$ACTION" = uninstall ]; then
  if [ "$managed" = 1 ]; then
    prepare_transaction
    systemctl disable --now "$SERVICE" >/dev/null
    ensure_stopped
    # Exact adapter-owned files only; Docker, Compose projects and data remain.
    if [ "$added" = 1 ]; then
      case " $(id -nG "$USER_NAME") " in (*" $GROUP "*) gpasswd -d "$USER_NAME" "$GROUP" >/dev/null;; esac
    fi
    rm -- "$DEST" "$UNIT_DEST" "$ENV_DEST"
    systemctl daemon-reload
    printf 'server-panel-broker-install-committed-v1\n' > "$STATE/committed"
    transaction=0
    clear_transaction
  fi
  echo 'Restricted broker removed; Docker and project data retained.'
  exit 0
fi
[ -f "$BIN" ] && [ ! -L "$BIN" ] && [ -f "$UNIT" ] && [ ! -L "$UNIT" ] || fail 'Release staging files are invalid.'
[ "$(sha256sum "$BIN" | cut -d ' ' -f1)" = "$BIN_HASH" ] && [ "$(sha256sum "$UNIT" | cut -d ' ' -f1)" = "$UNIT_HASH" ] || fail 'Transferred release checksum mismatch.'
systemctl is-active --quiet docker.service && [ -S /run/docker.sock ] || fail 'Docker must already be active.'
[ "$(stat -c %G /run/docker.sock)" = docker ] || fail 'Unexpected Docker socket group.'
getent group docker >/dev/null || fail 'Docker group is unavailable.'
if ! getent group "$GROUP" >/dev/null; then groupadd --system "$GROUP"; fi
if [ "$managed" = 0 ]; then
  case " $(id -nG "$USER_NAME") " in (*" $GROUP "*) added=0;; (*) added=1;; esac
fi
# Build protected root-owned copies before promotion. Re-check their hashes so
# a staging mutation cannot become a privileged executable.
bin_tmp=$(mktemp /usr/local/sbin/.server-panel-docker-broker.XXXXXXXXXX)
unit_tmp=$(mktemp /etc/systemd/system/.server-panel-docker-broker.XXXXXXXXXX)
env_tmp=$(mktemp /etc/.server-panel-docker-broker.XXXXXXXXXX)
install -o root -g root -m 0755 "$BIN" "$bin_tmp"
install -o root -g root -m 0644 "$UNIT" "$unit_tmp"
[ "$(sha256sum "$bin_tmp" | cut -d ' ' -f1)" = "$BIN_HASH" ] && [ "$(sha256sum "$unit_tmp" | cut -d ' ' -f1)" = "$UNIT_HASH" ] || fail 'Protected release checksum mismatch.'
printf 'PANEL_INSTALL_OWNER=server-panel-software-v1\nPANEL_AGENT_USER=%s\nPANEL_DOCKER_BINARY=/usr/bin/docker\nPANEL_BINARY_SHA256=%s\nPANEL_UNIT_SHA256=%s\nPANEL_GROUP_ADDED=%s\n' "$USER_NAME" "$BIN_HASH" "$UNIT_HASH" "$added" > "$env_tmp"
chmod 0644 "$env_tmp"
install -d -o root -g root -m 0700 /etc/server-panel-docker-broker
if [ ! -e "$ROOT" ]; then install -d -o root -g root -m 0755 "$ROOT"; fi
[ -d "$ROOT" ] || fail 'Compose root is not a directory.'
# The existing broker policy supports this bounded profile only. Publishing
# the installer does not silently expand images, ports, mounts or commands.
if [ ! -e "$PROJECT" ]; then install -d -o "$USER_NAME" -g "$GROUP" -m 2750 "$PROJECT"; fi
[ -d "$PROJECT" ] && [ ! -L "$PROJECT" ] && [ "$(stat -c %U:%G:%a "$PROJECT")" = "$USER_NAME:$GROUP:2750" ] || fail 'Managed Compose project ownership is invalid.'
# Persist the complete snapshot before the first promotion. A killed installer
# can be recovered on the next product repair without trusting partial files.
prepare_transaction
mv -f -- "$bin_tmp" "$DEST"
mv -f -- "$unit_tmp" "$UNIT_DEST"
mv -f -- "$env_tmp" "$ENV_DEST"
usermod -aG "$GROUP" "$USER_NAME"
systemctl daemon-reload
systemctl enable "$SERVICE" >/dev/null
systemctl restart "$SERVICE"
attempt=0
while [ "$attempt" -lt 10 ]; do
  if systemctl is-active --quiet "$SERVICE" && [ -S /run/server-panel-docker-broker/broker.sock ] && [ "$(stat -c %U:%G:%a /run/server-panel-docker-broker/broker.sock)" = "root:$GROUP:660" ]; then
    printf 'server-panel-broker-install-committed-v1\n' > "$STATE/committed"
    transaction=0
    clear_transaction
    echo 'Restricted broker installed; a fresh authenticated status check must verify readiness.'
    exit 0
  fi
  attempt=$((attempt + 1))
  sleep 1
done
fail 'Restricted broker did not become ready; installation remains tracked for repair.'
