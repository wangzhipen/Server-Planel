#!/usr/bin/env sh
# Installs the opt-in structured KVM/libvirt executor. It never installs
# virtualization packages, stops guest workloads, changes firewall rules, or
# restarts the shared host. It fails closed when the host is not ready.
set -eu

EXECUTOR_BIN=${1:-./server-panel-vm-executor}
EXECUTOR_PATH=${VM_EXECUTOR_INSTALL_PATH:-/usr/local/sbin/server-panel-vm-executor}
UNIT_PATH=${VM_EXECUTOR_UNIT_PATH:-/etc/systemd/system/server-panel-vm-executor.service}
EXECUTOR_SERVICE=${VM_EXECUTOR_SERVICE:-server-panel-vm-executor.service}
DATA_ROOT=${VM_DATA_DIR:-/var/lib/server-panel/vm-data}
DATA_PARENT=$(dirname "$DATA_ROOT")
QEMU_CONF=${LIBVIRT_QEMU_CONF:-/etc/libvirt/qemu.conf}
PANEL_USER=server-panel
PANEL_GROUP=server-panel

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
[ -x "$EXECUTOR_BIN" ] || { echo "VM executor binary is missing or not executable." >&2; exit 1; }
[ -c /dev/kvm ] || { echo "KVM device is unavailable; refusing to install VM operations." >&2; exit 1; }
command -v virsh >/dev/null 2>&1 || { echo "libvirt CLI is unavailable; refusing to install." >&2; exit 1; }
command -v qemu-img >/dev/null 2>&1 || { echo "qemu-img is unavailable; refusing to install." >&2; exit 1; }
command -v genisoimage >/dev/null 2>&1 || { echo "genisoimage is required to build the fixed NoCloud seed ISO; refusing to install." >&2; exit 1; }
command -v setfacl >/dev/null 2>&1 || { echo "setfacl is required for restricted QEMU storage traversal." >&2; exit 1; }
command -v getfacl >/dev/null 2>&1 || { echo "getfacl is required to verify restricted QEMU storage traversal." >&2; exit 1; }
command -v runuser >/dev/null 2>&1 || { echo "runuser is required to verify effective QEMU storage traversal." >&2; exit 1; }
getent passwd "$PANEL_USER" >/dev/null 2>&1 || { echo "Panel service account is unavailable." >&2; exit 1; }
getent group "$PANEL_GROUP" >/dev/null 2>&1 || { echo "Panel service group is unavailable." >&2; exit 1; }
virsh -c qemu:///system list --all >/dev/null 2>&1 || { echo "libvirt system connection is unavailable; refusing to install." >&2; exit 1; }
sh "$(dirname "$0")/../vm/configure-nat-forwarding.sh"

[ -d "$DATA_PARENT" ] && [ ! -L "$DATA_PARENT" ] || { echo "VM data parent must be an existing real directory." >&2; exit 1; }
if [ -L "$DATA_ROOT" ]; then
  echo "VM data root must not be a symlink." >&2
  exit 1
fi

# Match libvirt's configured QEMU identity; use the distro account only when
# qemu.conf leaves the identity at its package default. Never grant the Panel
# account or a broad group access to the parent directory.
QEMU_USER=$(awk -F= '/^[[:space:]]*user[[:space:]]*=/ { value=$2; sub(/[[:space:]]*#.*/, "", value); gsub(/[[:space:]\"]/, "", value); print value; exit }' "$QEMU_CONF" 2>/dev/null || true)
if [ -z "$QEMU_USER" ]; then
  if getent passwd qemu >/dev/null 2>&1; then
    QEMU_USER=qemu
  elif getent passwd libvirt-qemu >/dev/null 2>&1; then
    QEMU_USER=libvirt-qemu
  else
    echo "libvirt QEMU service account is unavailable." >&2
    exit 1
  fi
fi
QEMU_PASSWD=$(getent passwd "$QEMU_USER" 2>/dev/null || true)
[ -n "$QEMU_PASSWD" ] || { echo "configured libvirt QEMU account is unavailable." >&2; exit 1; }
QEMU_UID=$(printf '%s\n' "$QEMU_PASSWD" | cut -d: -f3)
case "$QEMU_UID" in (''|*[!0-9]*) echo "configured libvirt QEMU account has an invalid UID." >&2; exit 1;; esac

# Only set ownership and modes on these exact dedicated VM directories. No
# recursive chown, data removal, package installation or service restart occurs.
install -d -o root -g "$PANEL_GROUP" -m 0711 "$DATA_ROOT"
install -d -o root -g root -m 0755 "$DATA_ROOT/images"
install -d -o root -g "$PANEL_GROUP" -m 2770 "$DATA_ROOT/downloads"
install -d -o root -g root -m 0711 "$DATA_ROOT/instances"
install -d -o root -g root -m 0700 "$DATA_ROOT/backups" "$DATA_ROOT/tmp"
if [ "$QEMU_UID" -ne 0 ]; then
  setfacl -m "u:${QEMU_UID}:--x" "$DATA_PARENT"
  getfacl -ncp "$DATA_PARENT" | grep -Fx "user:${QEMU_UID}:--x" >/dev/null || {
    echo "restricted QEMU traversal ACL could not be verified." >&2
    exit 1
  }
  runuser -u "$QEMU_USER" -- test -x "$DATA_PARENT" || {
    echo "configured QEMU account cannot traverse the VM data parent." >&2
    exit 1
  }
fi
install -o root -g root -m 0755 "$EXECUTOR_BIN" "$EXECUTOR_PATH"
install -o root -g root -m 0644 "$(dirname "$0")/../systemd/server-panel-vm-executor.service" "$UNIT_PATH"
systemctl daemon-reload
systemctl enable --now "$EXECUTOR_SERVICE"
systemctl is-active --quiet "$EXECUTOR_SERVICE"
echo "Restricted VM executor installed. Panel can submit typed VM operations through its private Unix socket."
