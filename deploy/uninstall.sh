#!/usr/bin/env bash
# uninstall.sh - remove Server Panel services. Data is retained unless PURGE=1.
set -euo pipefail

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }

echo "== uninstall Server Panel =="
systemctl disable --now server-panel.service 2>/dev/null || true
systemctl disable --now linux-agent.service 2>/dev/null || true
systemctl disable --now server-panel-vm-executor.service 2>/dev/null || true
rm -f /etc/systemd/system/server-panel.service /etc/systemd/system/linux-agent.service /etc/systemd/system/server-panel-vm-executor.service
rm -f /usr/local/sbin/server-panel-vm-executor
systemctl daemon-reload

if [ "${PURGE:-0}" = "1" ]; then
  rm -rf -- /opt/server-panel /var/log/server-panel
  rm -f -- /etc/server-panel.env
  echo "purged release, logs, and environment file; retained /var/lib/server-panel including VM images, disks, backups, and database data"
else
  echo "data retained: /var/lib/server-panel, /etc/server-panel.env (set PURGE=1 to remove)"
fi
echo "== uninstall complete =="
