#!/usr/bin/env sh
# Installs the opt-in structured KVM/libvirt executor. It never installs
# virtualization packages, stops guest workloads, changes firewall rules, or
# restarts the shared host. It fails closed when the host is not ready.
set -eu

EXECUTOR_BIN=${1:-./server-panel-vm-executor}
EXECUTOR_PATH=/usr/local/sbin/server-panel-vm-executor
UNIT_PATH=/etc/systemd/system/server-panel-vm-executor.service
DATA_ROOT=/var/lib/server-panel/vm-data
PANEL_USER=server-panel
PANEL_GROUP=server-panel

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
[ -x "$EXECUTOR_BIN" ] || { echo "VM executor binary is missing or not executable." >&2; exit 1; }
[ -c /dev/kvm ] || { echo "KVM device is unavailable; refusing to install VM operations." >&2; exit 1; }
command -v virsh >/dev/null 2>&1 || { echo "libvirt CLI is unavailable; refusing to install." >&2; exit 1; }
command -v qemu-img >/dev/null 2>&1 || { echo "qemu-img is unavailable; refusing to install." >&2; exit 1; }
command -v cloud-localds >/dev/null 2>&1 || { echo "cloud-localds is unavailable; refusing to install." >&2; exit 1; }
command -v genisoimage >/dev/null 2>&1 || { echo "genisoimage is required by cloud-localds; refusing to install." >&2; exit 1; }
getent passwd "$PANEL_USER" >/dev/null 2>&1 || { echo "Panel service account is unavailable." >&2; exit 1; }
getent group "$PANEL_GROUP" >/dev/null 2>&1 || { echo "Panel service group is unavailable." >&2; exit 1; }
virsh -c qemu:///system list --all >/dev/null 2>&1 || { echo "libvirt system connection is unavailable; refusing to install." >&2; exit 1; }

if [ -L "$DATA_ROOT" ]; then
  echo "VM data root must not be a symlink." >&2
  exit 1
fi

# Only set ownership and modes on these exact dedicated VM directories. No
# recursive chown, data removal, package installation or service restart occurs.
install -d -o root -g "$PANEL_GROUP" -m 0751 "$DATA_ROOT"
install -d -o root -g root -m 0755 "$DATA_ROOT/images"
install -d -o root -g "$PANEL_GROUP" -m 2770 "$DATA_ROOT/downloads"
install -d -o root -g root -m 0711 "$DATA_ROOT/instances"
install -d -o root -g root -m 0700 "$DATA_ROOT/backups" "$DATA_ROOT/tmp"
install -o root -g root -m 0755 "$EXECUTOR_BIN" "$EXECUTOR_PATH"
install -o root -g root -m 0644 "$(dirname "$0")/../systemd/server-panel-vm-executor.service" "$UNIT_PATH"
systemctl daemon-reload
systemctl enable --now server-panel-vm-executor.service
systemctl is-active --quiet server-panel-vm-executor.service
echo "Restricted VM executor installed. Panel can submit typed VM operations through its private Unix socket."
