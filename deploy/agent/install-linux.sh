#!/usr/bin/env sh
# Installs the Linux-only Server Panel Agent without persisting its one-time registration token.
set -eu

BIN_SOURCE=${1:-./server-panel-v4-agent}
PANEL_URL=${PANEL_URL:?Set PANEL_URL to the HTTPS panel URL}
# HOST_ID and AGENT_ID are optional for zero-config enrollment. When omitted the
# Panel creates/reuses the Host from the Agent machine identity during registration.
HOST_ID=${HOST_ID:-}
AGENT_ID=${AGENT_ID:-}
PANEL_CA_FILE=${PANEL_CA_FILE:-}
INSTALL_DIR=/etc/server-panel-v4-agent
BIN_PATH=/usr/local/bin/server-panel-v4-agent
SERVICE_NAME=server-panel-v4-agent.service
SERVICE_PATH=/etc/systemd/system/$SERVICE_NAME
SERVICE_USER=server-panel-v4-agent

if [ "$(id -u)" -ne 0 ]; then
  echo "Run as root." >&2
  exit 1
fi
if [ ! -x "$BIN_SOURCE" ]; then
  echo "Agent binary is missing or not executable: $BIN_SOURCE" >&2
  exit 1
fi
case "$PANEL_URL" in https://*) ;; *) echo "PANEL_URL must use HTTPS." >&2; exit 1;; esac
if [ -n "$PANEL_CA_FILE" ] && [ ! -r "$PANEL_CA_FILE" ]; then
  echo "PANEL_CA_FILE is not readable: $PANEL_CA_FILE" >&2
  exit 1
fi

if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin "$SERVICE_USER"
fi
install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 750 "$INSTALL_DIR"
install -m 755 "$BIN_SOURCE" "$BIN_PATH"
if [ -n "$PANEL_CA_FILE" ]; then
  install -o "$SERVICE_USER" -g "$SERVICE_USER" -m 644 "$PANEL_CA_FILE" "$INSTALL_DIR/ca-cert.pem"
  PANEL_CA_FILE="$INSTALL_DIR/ca-cert.pem"
fi
cleanup() { stty echo 2>/dev/null || true; unset REGISTRATION_TOKEN; }
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
printf 'Registration token (not echoed): ' >&2
stty -echo
IFS= read -r REGISTRATION_TOKEN
stty echo
printf '\n' >&2
set -- register --panel-url "$PANEL_URL" --config "$INSTALL_DIR/config.json" --token-stdin
if [ -n "$HOST_ID" ]; then set -- "$@" --host-id "$HOST_ID"; fi
if [ -n "$AGENT_ID" ]; then set -- "$@" --agent-id "$AGENT_ID"; fi
if [ -n "$PANEL_CA_FILE" ]; then set -- "$@" --ca-file "$PANEL_CA_FILE"; fi
printf '%s\n' "$REGISTRATION_TOKEN" | "$BIN_PATH" "$@"
unset REGISTRATION_TOKEN
chown "$SERVICE_USER:$SERVICE_USER" "$INSTALL_DIR/config.json"
chmod 600 "$INSTALL_DIR/config.json"

cat > "$SERVICE_PATH" <<'UNIT'
[Unit]
Description=Server Panel V4 Linux Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=server-panel-v4-agent
Group=server-panel-v4-agent
ExecStart=/usr/local/bin/server-panel-v4-agent run --config /etc/server-panel-v4-agent/config.json
Restart=always
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=full

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"
# Configure the narrowly scoped root-only software helper. The base unit keeps
# NoNewPrivileges=true; the helper adds a service drop-in with only the setting
# required for sudo to elevate the fixed package-manager subcommand.
"$BIN_PATH" setup-privileged-software
echo "Installed. Status: systemctl status $SERVICE_NAME"
echo "Logs: journalctl -u $SERVICE_NAME -f"
echo "Restart: systemctl restart $SERVICE_NAME"
echo "Version: server-panel-v4-agent version"
# Uninstall is intentionally manual: stop/disable the service, then remove files after confirming the target paths.
