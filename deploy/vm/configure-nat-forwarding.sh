#!/usr/bin/env sh
# Opt-in prerequisite for the installed VM Lab NAT capability. No firewall,
# routes, libvirt networks, containers or guests are restarted or removed.
set -eu
[ "$(id -u)" -eq 0 ] || { echo 'VM NAT setup requires administrator access.' >&2; exit 1; }
config=/etc/sysctl.d/99-server-panel-vmlab-forwarding.conf
marker='# server-panel-vmlab managed IPv4 forwarding prerequisite'
[ -d /etc/sysctl.d ] && [ ! -L /etc/sysctl.d ] || { echo 'Unsafe sysctl directory.' >&2; exit 1; }
[ ! -L "$config" ] || { echo 'Refusing symlink sysctl configuration.' >&2; exit 1; }
if [ -e "$config" ]; then
  [ -f "$config" ] && grep -Fx "$marker" "$config" >/dev/null || { echo 'Unowned forwarding configuration exists.' >&2; exit 1; }
fi
command -v sysctl >/dev/null || { echo 'sysctl unavailable.' >&2; exit 1; }
# Persist the dedicated setting so host boot does not silently leave active
# managed NAT networks without forwarding. Apply only this one setting.
printf '%s\nnet.ipv4.ip_forward = 1\n' "$marker" > "$config"
chown root:root "$config"
chmod 0644 "$config"
sysctl -w net.ipv4.ip_forward=1 >/dev/null
[ "$(sysctl -n net.ipv4.ip_forward)" = 1 ] || { echo 'IPv4 forwarding verification failed.' >&2; exit 1; }
echo 'VM NAT IPv4 forwarding enabled and persisted; firewall and routes unchanged.'
