#!/usr/bin/env sh
# Installs the Linux-only Server Panel Agent without persisting its one-time registration token.
set -eu

BIN_SOURCE=${1:-./server-panel-agent}
PANEL_URL=${PANEL_URL:?Set PANEL_URL to the HTTPS panel URL}
HOST_ID=${HOST_ID:?Set HOST_ID to the Panel Agent Host ID}
AGENT_ID=${AGENT_ID:?Set AGENT_ID to the Panel-issued Agent ID}
INSTALL_DIR=/etc/server-panel-agent
BIN_PATH=/usr/local/bin/server-panel-agent
SERVICE_PATH=/etc/systemd/system/server-panel-agent.service

if [ "$(id -u)" -ne 0 ]; then
  echo "Run as root." >&2
  exit 1
fi
if [ ! -x "$BIN_SOURCE" ]; then
  echo "Agent binary is missing or not executable: $BIN_SOURCE" >&2
  exit 1
fi
case "$PANEL_URL" in https://*) ;; *) echo "PANEL_URL must use HTTPS." >&2; exit 1;; esac

install -d -m 700 "$INSTALL_DIR"
install -m 755 "$BIN_SOURCE" "$BIN_PATH"
printf 'Registration token (not echoed): ' >&2
stty -echo
IFS= read -r REGISTRATION_TOKEN
stty echo
printf '\n' >&2
trap 'unset REGISTRATION_TOKEN' EXIT HUP INT TERM
printf '%s\n' "$REGISTRATION_TOKEN" | "$BIN_PATH" register --panel-url "$PANEL_URL" --host-id "$HOST_ID" --agent-id "$AGENT_ID" --config "$INSTALL_DIR/config.json" --token-stdin
unset REGISTRATION_TOKEN
chmod 600 "$INSTALL_DIR/config.json"

cat > "$SERVICE_PATH" <<'UNIT'
[Unit]
Description=Server Panel Linux Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/server-panel-agent run --config /etc/server-panel-agent/config.json
Restart=always
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=/etc/server-panel-agent

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now server-panel-agent
echo "Installed. Status: systemctl status server-panel-agent"
echo "Logs: journalctl -u server-panel-agent -f"
echo "Restart: systemctl restart server-panel-agent"
echo "Version: server-panel-agent version"
# Uninstall is intentionally manual: stop/disable the service, then remove files after confirming the target paths.
