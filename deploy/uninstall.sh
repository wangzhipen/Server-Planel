#!/usr/bin/env bash
# uninstall.sh - remove Server Panel services. Data is retained unless PURGE=1.
set -euo pipefail

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }

echo "== uninstall Server Panel =="
systemctl disable --now server-panel.service 2>/dev/null || true
systemctl disable --now linux-agent.service 2>/dev/null || true
rm -f /etc/systemd/system/server-panel.service /etc/systemd/system/linux-agent.service
systemctl daemon-reload

if [ "${PURGE:-0}" = "1" ]; then
  rm -rf /opt/server-panel /var/lib/server-panel /var/log/server-panel /etc/server-panel.env
  echo "purged /opt/server-panel, /var/lib/server-panel, /var/log/server-panel, /etc/server-panel.env"
else
  echo "data retained: /var/lib/server-panel, /etc/server-panel.env (set PURGE=1 to remove)"
fi
echo "== uninstall complete =="
