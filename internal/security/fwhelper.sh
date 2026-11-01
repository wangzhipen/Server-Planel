#!/bin/sh
# Server Panel firewall helper, managed by the Security Center. Do not edit:
# the panel replaces this file when its checksum differs.
#   fw.sh status                 read-only: backend, rules, listening sockets
#   fw.sh apply TOKEN            operations in $D/TOKEN.ops, one per line: allow|close PORT PROTO SOURCE (SOURCE - = any)
#   fw.sh confirm TOKEN          keep the change (stops the 2-minute rollback)
#   fw.sh abort TOKEN            restore the backup at once, before confirming
#   fw.sh rollback               undo the operations of the last confirmed change (confirm the new token it prints)
D=/var/lib/server-panel/security
detect() {
  FW=none
  if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then FW=firewalld
  elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then FW=ufw
  elif command -v iptables >/dev/null 2>&1 && iptables -S INPUT 2>/dev/null | grep -qE '^-P INPUT DROP|-j (DROP|REJECT)'; then FW=iptables
  elif command -v nft >/dev/null 2>&1 && nft list ruleset 2>/dev/null | awk '/^table /{t=$2" "$3} /hook input/{print t}' | grep -qvE '^(ip|ip6|arp|bridge) (filter|mangle|nat|raw|security)$'; then FW=nftables
  fi
}
persist() { (service iptables save || netfilter-persistent save) >/dev/null 2>&1; }
status() {
  detect
  printf 'B\t%s\n' "$FW"
  printf 'SSHPORT\t%s\n' "$(sshd -T 2>/dev/null | awk '$1=="port"{print $2; exit}')"
  case $FW in
  firewalld)
    Z=$(firewall-cmd --get-default-zone)
    printf 'Z\t%s\t%s\n' "$Z" "$(firewall-cmd --permanent --zone="$Z" --get-target 2>/dev/null)"
    for p in $(firewall-cmd --zone="$Z" --list-ports); do printf 'P\t%s\t\n' "$p"; done
    for s in $(firewall-cmd --zone="$Z" --list-services); do
      for p in $(firewall-cmd --permanent --service="$s" --get-ports 2>/dev/null); do printf 'P\t%s\t%s\n' "$p" "$s"; done
    done
    firewall-cmd --zone="$Z" --list-rich-rules | sed 's/^/RR\t/' ;;
  ufw) ufw status verbose | grep '^Default:' | sed 's/^/UD\t/'; ufw show added | grep '^ufw ' | sed 's/^/U\t/' ;;
  iptables) iptables -S INPUT | sed 's/^/I\t/' ;;
  esac
  ss -tlnup 2>/dev/null | awk 'NR>1{p=$7; sub(/^users:\(\("/,"",p); sub(/".*/,"",p); print "L\t"$1"\t"$5"\t"p}'
  # Ports the host guard closes (its own iptables chain, active with or without a firewall).
  iptables -C INPUT -j SP_GUARD 2>/dev/null && [ -f "$D/guard.list" ] && awk -F'\t' '$1=="C" {print "GC\t"$2"\t"$3}' "$D/guard.list"
}
# op ACTION PORT PROTO SOURCE: change one rule, runtime and persistent.
op() {
  a=$1; p=$2; pr=$3; s=$4; pc=$(echo "$p" | tr - :); fam=ipv4; ipt=iptables
  case $s in *:*) fam=ipv6; ipt=ip6tables;; esac
  case $FW in
  firewalld)
    if [ "$s" = - ]; then
      if [ "$a" = allow ]; then firewall-cmd -q --add-port="$p/$pr" && firewall-cmd -q --permanent --add-port="$p/$pr"
      else
        firewall-cmd -q --remove-port="$p/$pr"; firewall-cmd -q --permanent --remove-port="$p/$pr"
        for v in $(firewall-cmd --list-services); do
          [ "$(firewall-cmd --permanent --service="$v" --get-ports)" = "$p/$pr" ] && { firewall-cmd -q --remove-service="$v"; firewall-cmd -q --permanent --remove-service="$v"; }
        done; true
      fi
    else
      r="rule family=\"$fam\" source address=\"$s\" port port=\"$p\" protocol=\"$pr\" accept"
      if [ "$a" = allow ]; then firewall-cmd -q --add-rich-rule="$r" && firewall-cmd -q --permanent --add-rich-rule="$r"
      else firewall-cmd -q --remove-rich-rule="$r"; firewall-cmd -q --permanent --remove-rich-rule="$r"; true; fi
    fi ;;
  ufw)
    if [ "$s" = - ]; then set -- "$pc/$pr"; else set -- from "$s" to any port "$pc" proto "$pr"; fi
    if [ "$a" = allow ]; then ufw allow "$@" >/dev/null; else ufw delete allow "$@" >/dev/null 2>&1; true; fi ;;
  iptables)
    if [ "$s" = - ]; then set -- -p "$pr" --dport "$pc" -j ACCEPT; else set -- -s "$s" -p "$pr" --dport "$pc" -j ACCEPT; fi
    if [ "$a" = allow ]; then $ipt -C INPUT "$@" 2>/dev/null || $ipt -I INPUT "$@"
    else while $ipt -D INPUT "$@" 2>/dev/null; do :; done; fi ;;
  esac
}
# has PORT PROTO SOURCE: is the allow rule in effect?
has() {
  p=$1; pr=$2; s=$3; pc=$(echo "$p" | tr - :); fam=ipv4; ipt=iptables
  case $s in *:*) fam=ipv6; ipt=ip6tables;; esac
  case $FW in
  firewalld)
    if [ "$s" = - ]; then
      firewall-cmd -q --query-port="$p/$pr" && return 0
      for v in $(firewall-cmd --list-services); do [ "$(firewall-cmd --permanent --service="$v" --get-ports)" = "$p/$pr" ] && return 0; done; return 1
    fi
    firewall-cmd -q --query-rich-rule="rule family=\"$fam\" source address=\"$s\" port port=\"$p\" protocol=\"$pr\" accept" ;;
  ufw)
    if [ "$s" = - ]; then ufw show added | grep -qxF "ufw allow $pc/$pr"; else ufw show added | grep -qxF "ufw allow from $s to any port $pc proto $pr"; fi ;;
  iptables)
    if [ "$s" = - ]; then $ipt -C INPUT -p "$pr" --dport "$pc" -j ACCEPT 2>/dev/null; else $ipt -C INPUT -s "$s" -p "$pr" --dport "$pc" -j ACCEPT 2>/dev/null; fi ;;
  esac
}
restore() {
  B=$D/$1
  case $(cat "$B.fw" 2>/dev/null) in
  firewalld) tar xzf "$B.tgz" -C / && firewall-cmd -q --reload ;;
  ufw) tar xzf "$B.tgz" -C / && ufw reload >/dev/null ;;
  iptables) iptables-restore < "$B.rules" && { [ -f "$B.rules6" ] && ip6tables-restore < "$B.rules6"; persist; true; } ;;
  *) return 1 ;;
  esac
}
fail() { echo "__FAILED__ $*"; exit 1; }
apply() {
  T=$1; B=$D/$T
  echo "$T" | grep -qE '^fw-[a-z0-9]{8,40}$' || fail "bad token"
  [ -s "$B.ops" ] || fail "no operations"
  detect
  case $FW in firewalld|ufw|iptables) ;; *) fail "no managed firewall is active ($FW)";; esac
  mkdir -p "$D"
  for f in "$D"/fw-*.fw; do
    [ -f "$f" ] || continue; t=${f%.fw}
    [ -f "$t.ok" ] || [ -f "$t.rb" ] || [ $(( $(date +%s) - $(stat -c %Y "$f") )) -gt 180 ] || fail "another firewall change is waiting for confirmation"
  done
  case $FW in
  firewalld) tar czf "$B.tgz" -C / etc/firewalld ;;
  ufw) tar czf "$B.tgz" -C / etc/ufw ;;
  iptables) iptables-save > "$B.rules" && { command -v ip6tables-save >/dev/null 2>&1 && ip6tables-save > "$B.rules6"; true; } ;;
  esac || fail "backup"
  echo "$FW" > "$B.fw"
  nohup setsid sh -c "sleep 120; [ -f '$B.ok' ] || { sh '$D/fw.sh' restore '$T'; touch '$B.rb'; }" >/dev/null 2>&1 &
  bad=""
  OLDIFS=$IFS; IFS="
"; set -- $(cat "$B.ops"); IFS=$OLDIFS
  for o in "$@"; do
    set -- $o; [ $# -eq 4 ] || continue
    op "$1" "$2" "$3" "$4" >/dev/null 2>&1
    if [ "$1" = allow ]; then has "$2" "$3" "$4" || bad="$bad $o"; else ! has "$2" "$3" "$4" || bad="$bad $o"; fi
  done
  [ "$FW" = iptables ] && persist
  if [ -n "$bad" ]; then restore "$T"; touch "$B.ok"; fail "not effective:$bad"; fi
  echo __PENDING__
}
case $1 in
status) status ;;
apply) apply "$2" ;;
confirm)
  B=$D/$2; echo "$2" | grep -qE '^fw-[a-z0-9]{8,40}$' || fail "bad token"
  [ -f "$B.rb" ] && { echo __ROLLEDBACK__; exit 1; }
  touch "$B.ok" && echo "$2" > "$D/fw-last" && echo __CONFIRMED__
  ls -t "$D"/fw-*.fw 2>/dev/null | tail -n +11 | while read -r f; do rm -f "${f%.fw}".*; done ;;
restore) restore "$2" ;;
abort)
  B=$D/$2; echo "$2" | grep -qE '^fw-[a-z0-9]{8,40}$' || fail "bad token"
  restore "$2"; touch "$B.ok"; echo __ABORTED__ ;;
rollback)
  # Only this change is reversed: rules Docker or K8s added since then stay.
  T=$(cat "$D/fw-last" 2>/dev/null); [ -n "$T" ] && [ -s "$D/$T.ops" ] || fail "no recorded change to undo"
  detect; [ "$FW" = "$(cat "$D/$T.fw" 2>/dev/null)" ] || fail "the firewall backend changed since that change"
  N=fw-r$(date +%s)
  awk 'NF==4 {print ($1=="allow" ? "close" : "allow"), $2, $3, $4}' "$D/$T.ops" > "$D/$N.ops"
  apply "$N" && echo "__TOKEN__ $N" ;;
*) fail "usage" ;;
esac
