#!/bin/sh
# Server Panel host guard, managed by the Security Center. Do not edit: the
# panel replaces this file when its checksum differs.
#   guard.sh status                      read-only summary
#   guard.sh block IP PORTS EXPIRES NOTE PORTS = all | web | 22,80,443 ; EXPIRES = unix time or 0
#   guard.sh unblock IP
#   guard.sh close PORT PROTO NOTE       drop the port for everyone but this host
#   guard.sh protected                   addresses that must never be blocked
#   guard.sh open PORT PROTO
#   guard.sh ensure                      rebuild the rules, drop expired blocks (timer, every 2 minutes)
#   guard.sh watch-on | watch-off        real-time watch of key files (systemd path unit)
#   guard.sh changed                     record which watched files changed (run by the path unit)
#   guard.sh logins SINCE                successful SSH logins since a unix time
#   guard.sh events OFFSET               event log from a byte offset
#   guard.sh uninstall
D=${GUARD_DIR:-/var/lib/server-panel/security}
LIST=$D/guard.list
LOG=$D/guard.log
STATE=$D/guard.watch
CHAIN=SP_GUARD
U=${GUARD_UNITS:-/etc/systemd/system}
umask 077
mkdir -p "$D"
# The timer and the panel both rewrite the list.
case $1 in block|unblock|close|open|ensure|uninstall) if command -v flock >/dev/null 2>&1; then exec 8>"$D/guard.lock"; flock -w 30 8; fi;; esac
fail() { echo "__FAILED__ $*"; exit 1; }
now() { date +%s; }
log() { printf 'E\t%s\t%s\n' "$(now)" "$*" >> "$LOG"; }
has_ipt() { command -v iptables >/dev/null 2>&1; }
sshport() { sshd -T 2>/dev/null | awk '$1=="port"{print $2; exit}'; }

# Addresses that must never be blocked: this host, the SSH session the panel
# uses, and the peers of the panel Agent's connections.
protected() {
  echo 127.0.0.1; echo ::1
  [ -n "$SSH_CLIENT" ] && echo "${SSH_CLIENT%% *}"
  # The peers are remembered: the Agent may be reconnecting right now.
  peers=$(ss -tnp state established 2>/dev/null | awk 'NR>1 && /server-panel|panel-agent/ {print $4}' | sed -E 's/^\[?([^]]*)\]?:[0-9]+$/\1/' | sed 's/^::ffff://' | grep -vE '^(127\.|::1$)' | sort -u)
  [ -n "$peers" ] && printf '%s\n' "$peers" > "$D/guard.panel"
  cat "$D/guard.panel" 2>/dev/null
}

# listener PORT PROTO: the process listening on a port.
listener() {
  flag=-tlnp; [ "$2" = udp ] && flag=-ulnp
  ss $flag 2>/dev/null | awk -v p=":$1" 'NR>1 && $4 ~ p"$" {print $NF; exit}'
}

valid_ip() { printf '%s' "$1" | grep -qE '^([0-9]{1,3}\.){3}[0-9]{1,3}(/[0-9]{1,2})?$|^[0-9a-fA-F:]+(/[0-9]{1,3})?$'; }
valid_ports() { printf '%s' "$1" | grep -qE '^(all|web|[0-9]{1,5}(,[0-9]{1,5}){0,14})$'; }

rules() {
  # $1 = iptables | ip6tables ; prints the rule arguments for every entry
  fam=$1
  awk -F'\t' -v fam="$fam" -v t="$(now)" '
    $1=="B" && ($4==0 || $4>t) {
      v6 = index($2, ":") > 0
      if ((fam=="ip6tables") != v6) next
      if ($3=="all") print "-s " $2 " -j DROP"
      else { p=$3; if (p=="web") p="80,443"; print "-s " $2 " -p tcp -m multiport --dports " p " -j DROP" }
    }
    $1=="C" { print "! -i lo -p " $3 " --dport " $2 " -j DROP" }' "$LIST" 2>/dev/null
}

apply_family() {
  ipt=$1
  command -v "$ipt" >/dev/null 2>&1 || return 0
  if [ -z "$(rules "$ipt")" ]; then
    while $ipt -D INPUT -j $CHAIN 2>/dev/null; do :; done
    $ipt -L DOCKER-USER -n >/dev/null 2>&1 && while $ipt -D DOCKER-USER -j ${CHAIN}_FWD 2>/dev/null; do :; done
    $ipt -F $CHAIN 2>/dev/null; $ipt -X $CHAIN 2>/dev/null
    $ipt -F ${CHAIN}_FWD 2>/dev/null; $ipt -X ${CHAIN}_FWD 2>/dev/null
    return 0
  fi
  $ipt -N $CHAIN 2>/dev/null; $ipt -F $CHAIN
  rules "$ipt" | while read -r r; do $ipt -A $CHAIN $r || echo "__WARN__ $ipt $r"; done
  $ipt -C INPUT -j $CHAIN 2>/dev/null || $ipt -I INPUT 1 -j $CHAIN
  # Containers' published ports are routed, not delivered to INPUT: blocked
  # sources are also dropped before Docker's own rules.
  if $ipt -L DOCKER-USER -n >/dev/null 2>&1; then
    $ipt -N ${CHAIN}_FWD 2>/dev/null; $ipt -F ${CHAIN}_FWD
    rules "$ipt" | awk '$1=="-s" {print $1" "$2" -j DROP"}' | while read -r r; do $ipt -A ${CHAIN}_FWD $r; done
    # A closed port that a container publishes is dropped here as well.
    awk -F'\t' '$1=="C" {print "-p " $3 " -m conntrack --ctorigdstport " $2 " -j DROP"}' "$LIST" 2>/dev/null | while read -r r; do $ipt -A ${CHAIN}_FWD $r || echo "__WARN__ $ipt $r"; done
    $ipt -C DOCKER-USER -j ${CHAIN}_FWD 2>/dev/null || $ipt -I DOCKER-USER 1 -j ${CHAIN}_FWD
  fi
}

ensure() {
  [ -f "$LIST" ] || : > "$LIST"
  t=$(now)
  # Expired blocks leave the list (and the log says so).
  awk -F'\t' -v t="$t" '$1=="B" && $4!=0 && $4<=t {print $2}' "$LIST" | while read -r ip; do log "unblocked	$ip	expired"; done
  awk -F'\t' -v t="$t" '!($1=="B" && $4!=0 && $4<=t)' "$LIST" > "$LIST.new" && mv -f "$LIST.new" "$LIST"
  if [ "$(wc -c < "$LOG" 2>/dev/null || echo 0)" -gt 2000000 ]; then tail -c 500000 "$LOG" > "$LOG.new" && mv -f "$LOG.new" "$LOG"; fi
  has_ipt || return 0
  apply_family iptables
  apply_family ip6tables
}

install_units() {
  if command -v systemctl >/dev/null 2>&1 && [ -d $U ]; then
    printf '[Unit]\nDescription=Server Panel host guard\nAfter=network-online.target firewalld.service docker.service\n[Service]\nType=oneshot\nExecStart=/bin/sh %s/guard.sh ensure\n' "$D" > $U/server-panel-guard.service
    printf '[Unit]\nDescription=Server Panel host guard, every 2 minutes\n[Timer]\nOnBootSec=20s\nOnUnitActiveSec=2min\nAccuracySec=10s\n[Install]\nWantedBy=timers.target\n' > $U/server-panel-guard.timer
    systemctl daemon-reload && systemctl enable --now server-panel-guard.timer >/dev/null 2>&1 && return 0
  fi
  printf '*/2 * * * * root /bin/sh %s/guard.sh ensure\n@reboot root sleep 20; /bin/sh %s/guard.sh ensure\n' "$D" "$D" > /etc/cron.d/server-panel-guard
}

# Watched key files. Directories are watched for added and removed entries;
# the 2-minute timer also compares contents, so edits inside a watched
# directory are seen within two minutes even when no event fired.
watched() {
  for p in /etc/passwd /etc/shadow /etc/group /etc/gshadow /etc/sudoers /etc/sudoers.d /etc/ssh/sshd_config /etc/ssh/sshd_config.d \
    /etc/crontab /etc/cron.d /var/spool/cron /var/spool/cron/crontabs /etc/ld.so.preload /etc/rc.local /etc/rc.d/rc.local \
    /etc/systemd/system /etc/profile.d /root/.ssh /root/.ssh/authorized_keys /root/.bashrc /home/*/.ssh /home/*/.ssh/authorized_keys; do
    [ -e "$p" ] && echo "$p"
  done
}
snapshot() {
  watched | while read -r p; do
    if [ -d "$p" ]; then find "$p" -maxdepth 1 -type f 2>/dev/null; else echo "$p"; fi
  done | grep -v '/server-panel-' | sort -u | while read -r f; do
    printf '%s\t%s\n' "$(sha256sum "$f" 2>/dev/null | cut -c1-64)" "$f"
  done
}
changed() {
  # The path unit and the timer both get here, also at the same moment.
  if command -v flock >/dev/null 2>&1; then exec 9>"$D/guard.watch.lock"; flock -w 60 9 || return 0; fi
  [ -f "$STATE" ] || { snapshot > "$STATE"; exit 0; }
  fresh=$STATE.new.$$
  snapshot > "$fresh"
  awk -F'\t' 'NR==FNR {old[$2]=$1; next} {seen[$2]=1; if (!($2 in old)) print "added\t"$2; else if (old[$2]!=$1) print "changed\t"$2}
    END {for (f in old) if (!(f in seen)) print "removed\t"f}' "$STATE" "$fresh" | while IFS="$(printf '\t')" read -r kind f; do
    # Only a file that is gone was removed: an incomplete snapshot is not proof.
    [ "$kind" = removed ] && [ -e "$f" ] && continue
    log "file	$kind	$f"
  done
  mv -f "$fresh" "$STATE"
}
watch_on() {
  command -v systemctl >/dev/null 2>&1 && [ -d $U ] || fail "systemd is required for real-time watching"
  snapshot > "$STATE"
  {
    printf '[Unit]\nDescription=Server Panel key file watch\n[Path]\n'
    watched | sed 's/^/PathChanged=/'
    printf 'Unit=server-panel-guard-watch.service\n[Install]\nWantedBy=paths.target\n'
  } > $U/server-panel-guard-watch.path
  printf '[Unit]\nDescription=Server Panel key file watch\n[Service]\nType=oneshot\nExecStart=/bin/sh %s/guard.sh changed\n' "$D" > $U/server-panel-guard-watch.service
  systemctl daemon-reload && systemctl enable --now server-panel-guard-watch.path >/dev/null 2>&1 || fail "could not start the path unit"
  touch "$D/guard.watching"
  log "watch	on"
}
watch_off() {
  systemctl disable --now server-panel-guard-watch.path >/dev/null 2>&1
  rm -f $U/server-panel-guard-watch.path $U/server-panel-guard-watch.service "$D/guard.watching" "$STATE"
  systemctl daemon-reload >/dev/null 2>&1
  log "watch	off"
}

logins() {
  since=$1
  if command -v journalctl >/dev/null 2>&1 && journalctl -u sshd -u ssh --since "@$since" -o short-unix --no-pager -q 2>/dev/null | grep -q .; then
    journalctl -u sshd -u ssh --since "@$since" -o short-unix --no-pager -q 2>/dev/null | grep -E 'Accepted [a-z-]+ for ' | tail -n 200 |
      sed -E 's/^([0-9]+)[.0-9]* .*Accepted ([a-z-]+) for ([^ ]+) from ([^ ]+).*/L\t\1\t\2\t\3\t\4/' | grep '^L'
    return 0
  fi
  for f in /var/log/secure /var/log/auth.log; do
    [ -f "$f" ] || continue
    tail -n 5000 "$f" | grep -E 'sshd.*Accepted [a-z-]+ for ' | tail -n 200 | while read -r m d t rest; do
      e=$(date -d "$m $d $t" +%s 2>/dev/null) || continue
      [ "$e" -ge "$since" ] || continue
      printf '%s\n' "$rest" | sed -E "s/.*Accepted ([a-z-]+) for ([^ ]+) from ([^ ]+).*/L\t$e\t\1\t\2\t\3/" | grep '^L'
    done
    return 0
  done
}

case $1 in
status)
  printf 'IPT\t%s\n' "$(has_ipt && echo yes || echo no)"
  printf 'SSHPORT\t%s\n' "$(sshport)"
  # Exit codes, not the printed state: older systemd prints "unknown" for a missing unit.
  if systemctl is-active --quiet server-panel-guard.timer 2>/dev/null; then t=active; elif [ -f /etc/cron.d/server-panel-guard ]; then t=cron; else t=none; fi
  printf 'TIMER\t%s\n' "$t"
  if [ -f "$D/guard.watching" ] && systemctl is-active --quiet server-panel-guard-watch.path 2>/dev/null; then w=active; elif [ -f "$D/guard.watching" ]; then w=stopped; else w=off; fi
  printf 'WATCH\t%s\n' "$w"
  printf 'ACTIVE\t%s\n' "$(iptables -C INPUT -j $CHAIN 2>/dev/null && echo yes || echo no)"
  [ -f "$LIST" ] && sed 's/^/R\t/' "$LIST"
  printf 'LOGSIZE\t%s\n' "$(wc -c < "$LOG" 2>/dev/null || echo 0)" ;;
block)
  ip=$2; ports=$3; exp=$4; note=$(printf '%s' "$5" | tr -d '\t\n' | cut -c1-120)
  valid_ip "$ip" || fail "invalid address"
  valid_ports "$ports" || fail "invalid ports"
  printf '%s' "$exp" | grep -qE '^[0-9]{1,12}$' || fail "invalid expiry"
  has_ipt || fail "iptables is not available on this host"
  protected | grep -qxF "${ip%/*}" && fail "protected address: this host or the panel's own connection"
  grep -v "^B	$ip	" "$LIST" 2>/dev/null > "$LIST.new"; mv -f "$LIST.new" "$LIST"
  printf 'B\t%s\t%s\t%s\t%s\n' "$ip" "$ports" "$exp" "$note" >> "$LIST"
  install_units; ensure; log "blocked	$ip	$ports	$exp	$note"; echo __OK__ ;;
unblock)
  ip=$2; valid_ip "$ip" || fail "invalid address"
  grep -v "^B	$ip	" "$LIST" 2>/dev/null > "$LIST.new"; mv -f "$LIST.new" "$LIST"
  ensure; log "unblocked	$ip	manual"; echo __OK__ ;;
close)
  port=$2; proto=$3; note=$(printf '%s' "$4" | tr -d '\t\n' | cut -c1-120)
  printf '%s' "$port" | grep -qE '^[0-9]{1,5}$' || fail "invalid port"
  case $proto in tcp|udp) ;; *) fail "invalid protocol";; esac
  if [ "$proto" = tcp ]; then
    p22=$(sshport)
    [ -z "$p22" ] && command -v sshd >/dev/null 2>&1 && fail "the SSH port could not be determined (sshd -T failed), so no port is closed"
    [ "$port" = "${p22:-22}" ] && fail "refusing to close the SSH port"
    printf '%s\n' "$p22" | grep -qx "$port" && fail "refusing to close the SSH port"
  fi
  case $(listener "$port" "$proto") in
    *server-panel*|*panel-agent*) fail "port $port belongs to the panel or its Agent; closing it would cut the panel off";;
    *k3s*|*kubelet*|*etcd*|*kube-apiserver*|*containerd*) fail "port $port belongs to Kubernetes; closing it would break the cluster. Restrict it in the cloud security group instead";;
  esac
  has_ipt || fail "iptables is not available on this host"
  grep -v "^C	$port	$proto	" "$LIST" 2>/dev/null > "$LIST.new"; mv -f "$LIST.new" "$LIST"
  printf 'C\t%s\t%s\t%s\n' "$port" "$proto" "$note" >> "$LIST"
  install_units; ensure; log "closed	$port	$proto	$note"; echo __OK__ ;;
open)
  port=$2; proto=$3
  printf '%s' "$port" | grep -qE '^[0-9]{1,5}$' || fail "invalid port"
  grep -v "^C	$port	$proto	" "$LIST" 2>/dev/null > "$LIST.new"; mv -f "$LIST.new" "$LIST"
  ensure; log "opened	$port	$proto"; echo __OK__ ;;
ensure) ensure; [ -f "$D/guard.watching" ] && changed; echo __OK__ ;;
protected) protected ;;
watch-on) install_units; watch_on; echo __OK__ ;;
watch-off) watch_off; echo __OK__ ;;
changed) changed ;;
logins) printf '%s' "$2" | grep -qE '^[0-9]{1,12}$' || fail "invalid time"; logins "$2"; echo __END__ ;;
events)
  offset=$2; printf '%s' "$offset" | grep -qE '^[0-9]+$' || offset=0
  size=$(wc -c < "$LOG" 2>/dev/null || echo 0)
  printf 'SIZE\t%s\n' "$size"
  [ "$offset" -gt "$size" ] && offset=0
  [ "$offset" -lt "$size" ] && tail -c +$((offset + 1)) "$LOG" | head -c 200000 ;;
uninstall)
  watch_off >/dev/null
  : > "$LIST"; ensure
  systemctl disable --now server-panel-guard.timer >/dev/null 2>&1
  rm -f $U/server-panel-guard.service $U/server-panel-guard.timer /etc/cron.d/server-panel-guard
  systemctl daemon-reload >/dev/null 2>&1; echo __OK__ ;;
*) fail "usage" ;;
esac
