#!/usr/bin/env bash
# uninstall.sh - remove Server Panel from this machine.
#
#   (default)   services, timers and this panel's own Agent; every file and
#               the database are kept, so installing again continues with them
#   PURGE=1     also the releases, logs and /etc/server-panel.env; keeps
#               /var/lib/server-panel (VM disks, backups) and the database
#   PURGE=all   also the database, /var/lib/server-panel and all settings
#
# Docker itself is never removed: other programs may use it.
set -euo pipefail

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }
PURGE=${PURGE:-0}
case "$PURGE" in 0|1|all) ;; *) echo "PURGE must be 0, 1 or all" >&2; exit 2 ;; esac
SECRETS=/etc/server-panel-deps.env
INSTALL_DIR=$(sed -n 's/^INSTALL_DIR=//p' /etc/server-panel/install.conf 2>/dev/null | tail -n 1)
UNITS=/etc/systemd/system

echo "== uninstall Server Panel =="
for unit in server-panel.service linux-agent.service server-panel-vm-executor.service \
  server-panel-local-agent.path server-panel-local-agent.service server-panel-backup.timer server-panel-backup.path server-panel-backup.service \
  server-panel-rollback.path server-panel-rollback.service server-panel-upgrade.path server-panel-upgrade.service server-panel-upgrade-recover.service; do
  systemctl disable --now "$unit" 2>/dev/null || true
  rm -f "$UNITS/$unit"
done
# This machine's Agent goes too, unless it belongs to another panel.
if grep -q 'http://127\.0\.0\.1:' /etc/server-panel-agent-v8/config.json 2>/dev/null; then
  for unit in server-panel-agent-v8.service server-panel-software-broker.service server-panel-docker-broker.service; do
    systemctl disable --now "$unit" 2>/dev/null || true
  done
  if [ "$PURGE" = all ]; then
    rm -f "$UNITS/server-panel-agent-v8.service" "$UNITS/server-panel-software-broker.service" "$UNITS/server-panel-docker-broker.service"
    rm -f /usr/local/sbin/server-panel-docker-broker
    rm -rf /etc/server-panel-agent-v8 /usr/local/libexec/server-panel-v8 /var/lib/server-panel-agent-v8
    # The Agent's account is only reused together with its ownership file.
    if id -u server-panel-v8-agent >/dev/null 2>&1; then userdel server-panel-v8-agent 2>/dev/null || true; fi
  fi
fi
rm -f /usr/local/sbin/server-panel-vm-executor /usr/local/sbin/server-panel-upgrade-recover /usr/local/sbin/server-panel-admin
systemctl daemon-reload

if command -v docker >/dev/null 2>&1; then
  for name in postgres guacd prometheus; do
    docker stop "server-panel-$name" >/dev/null 2>&1 || true
    if [ "$PURGE" != 0 ]; then docker rm "server-panel-$name" >/dev/null 2>&1 || true; fi
  done
  if [ "$PURGE" = all ]; then docker volume rm server-panel-deps_pgdata server-panel-deps_promdata >/dev/null 2>&1 || true; fi
fi

# empty DIR removes what is inside DIR; DIR may be a mount point.
empty() { if [ -d "$1" ] && [ ! -L "$1" ]; then find "$1" -mindepth 1 -xdev -delete; fi; }
unmount_install_dir() {
  local path unit
  for path in /opt/server-panel /var/lib/server-panel /var/log/server-panel; do
    unit=$(systemd-escape -p --suffix=mount "$path")
    [ -f "$UNITS/$unit" ] || continue
    systemctl disable --now "$unit" 2>/dev/null || true
    # Anything still mounted must stop the removal, never be emptied through.
    if mountpoint -q "$path"; then echo "$path is still mounted; stopping here" >&2; exit 1; fi
    rm -f "$UNITS/$unit"
  done
  rm -f "$UNITS/docker.service.d/05-server-panel.conf"
  systemctl daemon-reload
}

case "$PURGE" in
  0)
    echo "kept: the database, /opt/server-panel, /var/lib/server-panel and /etc/server-panel.env"
    ;;
  1)
    # Through the mounts: with a custom directory these are its subdirectories.
    empty /opt/server-panel
    empty /var/log/server-panel
    rm -f -- /etc/server-panel.env /etc/server-panel-release.env
    echo "purged release, logs, and environment file; retained /var/lib/server-panel including VM images, disks, backups, and the database"
    ;;
  all)
    if [ -n "$INSTALL_DIR" ] && [ "$INSTALL_DIR" != /opt/server-panel ]; then
      unmount_install_dir
      # Only the directories the installer made, never the directory's other contents.
      for part in app data log postgres prometheus; do
        if [ -d "$INSTALL_DIR/$part" ] && [ ! -L "$INSTALL_DIR/$part" ]; then rm -rf --one-file-system -- "${INSTALL_DIR:?}/$part"; fi
      done
      rmdir -- "$INSTALL_DIR" 2>/dev/null || true
    fi
    rm -rf --one-file-system -- /opt/server-panel /var/lib/server-panel /var/log/server-panel /etc/server-panel "$UNITS/server-panel.service.d"
    rm -f -- /etc/server-panel.env /etc/server-panel-release.env "$SECRETS" /etc/sysctl.d/60-server-panel.conf
    for account in server-panel server-panel-agent; do userdel "$account" 2>/dev/null || true; done
    echo "removed everything, including the database"
    ;;
esac
systemctl daemon-reload
echo "== uninstall complete =="
