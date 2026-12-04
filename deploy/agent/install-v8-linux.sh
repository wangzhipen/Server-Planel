#!/usr/bin/env sh
# Dedicated V8 installation; legacy/Python units and identities are preserved.
set -eu
fail() { printf '%s\n' "$1" >&2; exit 1; }
BIN_SOURCE=${1:?Provide the matching V8 Agent binary}
ACCOUNT=server-panel-v8-agent
SERVICE=server-panel-agent-v8.service
CONFIG_DIR=/etc/server-panel-agent-v8
BIN_DIR=/usr/local/libexec/server-panel-v8
CONFIG=$CONFIG_DIR/config.json
IMPORT_CONFIG=${IMPORT_CONFIG:-}
REPLACE_SERVICE=${REPLACE_SERVICE:-}
BACKUP=/var/lib/server-panel-agent-installer/$(date -u +%Y%m%dT%H%M%SZ)-$$
[ "$(id -u)" -eq 0 ] || fail 'Run as root.'
[ -x "$BIN_SOURCE" ] && [ ! -L "$BIN_SOURCE" ] || fail 'Agent binary must be an executable regular file.'
for path in "$CONFIG_DIR" "$BIN_DIR" /var/lib/server-panel-agent-installer /etc/systemd/system/$SERVICE /etc/systemd/system/server-panel-software-broker.service; do
  [ ! -L "$path" ] || fail 'An installation path is a symbolic link.'
done
case "$REPLACE_SERVICE" in ''|server-panel-agent-v8-*.service) ;; *) fail 'Only a dedicated V8 sidecar unit can be replaced.';; esac
if id -u "$ACCOUNT" >/dev/null 2>&1; then
  [ "$(id -u "$ACCOUNT")" -ne 0 ] || fail 'V8 account must not be root.'
  case " $(id -nG "$ACCOUNT") " in *' docker '*|*' sudo '*|*' wheel '*) fail 'V8 account has broad privileges; refusing to reuse it.';; esac
  [ -f "$CONFIG_DIR/installation-owner" ] && [ ! -L "$CONFIG_DIR/installation-owner" ] && grep -qx 'server-panel-v8-linux-v1' "$CONFIG_DIR/installation-owner" || fail 'Existing V8 account is not owned by this installer; refusing a shared identity.'
else
  useradd --system --no-create-home --shell /sbin/nologin "$ACCOUNT"
  install -d -o root -g "$ACCOUNT" -m 0750 "$CONFIG_DIR"
  printf 'server-panel-v8-linux-v1\n' > "$CONFIG_DIR/installation-owner"
  chown root:root "$CONFIG_DIR/installation-owner"
  chmod 0600 "$CONFIG_DIR/installation-owner"
fi
if [ ! -f "$CONFIG" ]; then
  if [ -n "$IMPORT_CONFIG" ]; then
    case "$IMPORT_CONFIG" in /*) ;; *) fail 'Imported configuration must have an absolute path.';; esac
    [ -f "$IMPORT_CONFIG" ] && [ ! -L "$IMPORT_CONFIG" ] || fail 'Existing enrolled configuration is unavailable.'
    [ -n "$REPLACE_SERVICE" ] || fail 'Configuration import requires its dedicated V8 source unit.'
    systemctl show -p ExecStart "$REPLACE_SERVICE" | grep -F -- "$IMPORT_CONFIG" >/dev/null || fail 'Source unit does not reference the imported configuration.'
    "$BIN_SOURCE" check-config --config "$IMPORT_CONFIG"
  else
    [ -z "$REPLACE_SERVICE" ] || fail 'Source unit replacement requires an enrolled configuration.'
    case "${PANEL_URL:-}" in http://*|https://*) ;; *) fail 'Set PANEL_URL for initial enrollment.';; esac
  fi
else
  [ ! -L "$CONFIG" ] || fail 'Installed configuration is a symbolic link.'
  "$BIN_SOURCE" check-config --config "$CONFIG"
fi
for group in panel-software-broker panel-docker-broker; do
  getent group "$group" >/dev/null 2>&1 || groupadd --system "$group"
done
install -d -o root -g root -m 0700 "$BACKUP"
for path in "$BIN_DIR/server-panel-agent" "$CONFIG" /etc/systemd/system/$SERVICE /etc/systemd/system/server-panel-software-broker.service; do
  if [ -f "$path" ]; then cp -p "$path" "$BACKUP/$(basename "$path")"; fi
done
if [ -n "$REPLACE_SERVICE" ] && [ -n "$IMPORT_CONFIG" ]; then
  systemctl cat "$REPLACE_SERVICE" > "$BACKUP/source-unit.txt"
  cp -p "$IMPORT_CONFIG" "$BACKUP/source-config.json"
  chmod 0600 "$BACKUP/source-config.json"
fi
install -d -o root -g root -m 0755 "$BIN_DIR"
install -d -o root -g root -m 0755 /etc/systemd/system
install -d -o root -g "$ACCOUNT" -m 0750 "$CONFIG_DIR"
if [ ! -f "$CONFIG" ] && [ -n "$IMPORT_CONFIG" ]; then install -o "$ACCOUNT" -g "$ACCOUNT" -m 0600 "$IMPORT_CONFIG" "$CONFIG"; fi
# The stable executable is root-owned and never writable by the Agent.
if [ ! "$BIN_SOURCE" -ef "$BIN_DIR/server-panel-agent" ]; then
  install -o root -g root -m 0755 "$BIN_SOURCE" "$BIN_DIR/server-panel-agent"
fi
if [ ! -f "$CONFIG" ]; then
  # The caller pipes a one-time token; it never appears in arguments or logs.
  set -- register --panel-url "$PANEL_URL" --config "$CONFIG" --token-stdin
  if [ -n "${HOST_ID:-}" ]; then set -- "$@" --host-id "$HOST_ID"; fi
  if [ -n "${AGENT_ID:-}" ]; then set -- "$@" --agent-id "$AGENT_ID"; fi
  if [ -n "${ALLOWED_ROOTS:-}" ]; then set -- "$@" --allowed-roots "$ALLOWED_ROOTS"; fi
  # A self-signed HTTPS panel: trust the certificate the install command carried.
  if [ -n "${PANEL_CA_FILE:-}" ] && [ -s "$PANEL_CA_FILE" ]; then set -- "$@" --ca-file "$PANEL_CA_FILE"; fi
  "$BIN_DIR/server-panel-agent" "$@"
  chown "$ACCOUNT:$ACCOUNT" "$CONFIG"
  chmod 0600 "$CONFIG"
fi
ARTIFACTS=/opt/server-panel/apps/.server-panel-software-artifacts
if [ ! -e "$ARTIFACTS" ]; then
  install -d -o "$ACCOUNT" -g "$ACCOUNT" -m 0750 "$ARTIFACTS"
else
  [ -d "$ARTIFACTS" ] && [ ! -L "$ARTIFACTS" ] || fail 'Artifact directory is invalid.'
  [ "$(stat -c %U "$ARTIFACTS")" = "$ACCOUNT" ] || fail 'Artifact directory belongs to another identity; preserve it and resolve its ownership explicitly.'
fi
# The Agent's own state (log audit cursors and its offline buffer). The
# configuration directory stays root-owned, so this lives apart from it.
STATE_DIR=/var/lib/server-panel-agent-v8
if [ ! -e "$STATE_DIR" ]; then
  install -d -o "$ACCOUNT" -g "$ACCOUNT" -m 0700 "$STATE_DIR"
else
  [ -d "$STATE_DIR" ] && [ ! -L "$STATE_DIR" ] || fail 'Agent state directory is invalid.'
  chown "$ACCOUNT:$ACCOUNT" "$STATE_DIR"
  chmod 0700 "$STATE_DIR"
fi
# Restore only files saved from an earlier owned V8 installation. Configuration
# and enrolled credentials are preserved; legacy services are never rewritten.
restore_owned_installation() {
  if [ -f "$BACKUP/server-panel-agent" ]; then install -o root -g root -m 0755 "$BACKUP/server-panel-agent" "$BIN_DIR/server-panel-agent"; fi
  for unit in "$SERVICE" server-panel-software-broker.service; do
    if [ -f "$BACKUP/$unit" ]; then install -o root -g root -m 0644 "$BACKUP/$unit" /etc/systemd/system/$unit; fi
  done
  systemctl daemon-reload
  if [ -f "$BACKUP/$SERVICE" ]; then systemctl restart server-panel-software-broker.service "$SERVICE" || true; fi
}
cat > /etc/systemd/system/$SERVICE <<'UNIT'
[Unit]
Description=Server Panel dedicated V8 Agent
After=network-online.target server-panel-software-broker.service
Wants=network-online.target server-panel-software-broker.service
[Service]
Type=simple
User=server-panel-v8-agent
Group=server-panel-v8-agent
SupplementaryGroups=panel-software-broker panel-docker-broker
ExecStart=/usr/local/libexec/server-panel-v8/server-panel-agent run --config /etc/server-panel-agent-v8/config.json
Environment=SERVER_PANEL_AGENT_STATE_DIR=/var/lib/server-panel-agent-v8
Restart=always
RestartSec=5
# The Agent beats while its report loop turns; a stuck loop is restarted.
NotifyAccess=main
WatchdogSec=300
NoNewPrivileges=true
# File roots may intentionally reside under /tmp; retain the configured host
# namespace. File access remains constrained by the Agent's allowedRoots.
PrivateTmp=false
ProtectHome=true
ProtectSystem=full
# Alias supported by systemd 219 as well as current distributions.
ReadWriteDirectories=/etc/server-panel-agent-v8 /opt/server-panel/apps/.server-panel-software-artifacts
[Install]
WantedBy=multi-user.target
UNIT
# Reading the system journal (error logs for alerts) needs the journal group;
# a drop-in so hosts without that group still start the unit.
if getent group systemd-journal >/dev/null 2>&1; then
  mkdir -p "/etc/systemd/system/$SERVICE.d"
  printf '[Service]\nSupplementaryGroups=systemd-journal\n' > "/etc/systemd/system/$SERVICE.d/50-journal.conf"
fi
install -o root -g root -m 0644 "$(dirname "$0")/../systemd/server-panel-software-broker.service" /etc/systemd/system/server-panel-software-broker.service
systemctl daemon-reload
was_active=no
if [ -n "$REPLACE_SERVICE" ] && [ -n "$IMPORT_CONFIG" ]; then
  previous_user=$(systemctl show -p User "$REPLACE_SERVICE" | sed -n 's/^User=//p')
  "$BIN_DIR/server-panel-agent" migrate-file-roots --config "$IMPORT_CONFIG" --from-user "$previous_user" --to-user "$ACCOUNT"
fi
if [ -n "$REPLACE_SERVICE" ] && systemctl is-active --quiet "$REPLACE_SERVICE"; then
  was_active=yes
  systemctl stop "$REPLACE_SERVICE"
fi
if ! systemctl enable server-panel-software-broker.service "$SERVICE" || ! systemctl restart server-panel-software-broker.service "$SERVICE"; then
  systemctl stop "$SERVICE" || true
  restore_owned_installation
  if [ "$was_active" = yes ]; then systemctl start "$REPLACE_SERVICE"; fi
  fail 'V8 startup failed; the prior dedicated service was restored. Installation backup retained.'
fi
systemctl is-active --quiet "$SERVICE"
systemctl is-active --quiet server-panel-software-broker.service
if [ "$was_active" = yes ]; then systemctl disable "$REPLACE_SERVICE"; fi
printf 'Installed dedicated V8 Agent with restricted software helper. Backup: %s\n' "$BACKUP"
