#!/bin/sh
# Server Panel host isolation, managed by the Security Center. Do not edit:
# the panel replaces this file when its checksum differs.
#   iso.sh status            ON <addresses> <since> | OFF
#   iso.sh on TOKEN EXTRA    isolate (EXTRA: comma-separated IPv4 to keep, or -); undone in 2 minutes unless confirmed
#   iso.sh confirm TOKEN     keep the isolation
#   iso.sh off               lift the isolation
# Only the panel's addresses (and EXTRA) stay reachable in and out, plus DNS
# lookups; every other connection, existing ones included, is cut, IPv6 and
# container traffic too. A reboot lifts it: nothing is persisted.
D=/var/lib/server-panel/security
fail() { echo "__FAILED__ $*"; exit 1; }
active() { iptables -C INPUT -j SP_ISOLATE 2>/dev/null; }
off() {
  for t in iptables ip6tables; do
    command -v $t >/dev/null 2>&1 || continue
    while $t -D INPUT -j SP_ISOLATE 2>/dev/null; do :; done
    while $t -D OUTPUT -j SP_ISOLATE_OUT 2>/dev/null; do :; done
    while $t -D FORWARD -j SP_ISOLATE_FWD 2>/dev/null; do :; done
    for c in SP_ISOLATE SP_ISOLATE_OUT SP_ISOLATE_FWD; do $t -F $c 2>/dev/null; $t -X $c 2>/dev/null; done
  done
  rm -f "$D/iso.on"
}
# panel: the IPv4 addresses the panel reaches this host from.
panel() {
  [ -n "$SSH_CLIENT" ] && echo "${SSH_CLIENT%% *}"
  # The agent's panel address, from its config (V8 and older layouts) ...
  for f in /etc/server-panel-agent-v8/config.json /etc/server-panel-agent/config.json; do
    u=$(grep -o '"panelUrl"[^,}]*' "$f" 2>/dev/null | sed 's/.*"panelUrl"[^"]*"//; s/".*//')
    h=$(echo "$u" | sed 's|^[a-zA-Z]*://||; s|[/?#].*||; s|:[0-9]*$||; s|^\[||; s|\]$||')
    [ -n "$h" ] || continue
    if echo "$h" | grep -qE '^[0-9]+(\.[0-9]+){3}$'; then echo "$h"; else getent ahostsv4 "$h" 2>/dev/null | awk '{print $1}'; fi
  done
  # ... and where its live connections go (a proxy or NAT in between).
  command -v ss >/dev/null 2>&1 && ss -tnpH state established 2>/dev/null | grep 'server-panel-ag' | awk '{print $4}' | sed 's/:[0-9]*$//; s/^\[::ffff://; s/\]$//'
}
on() {
  T=$1; X=$2
  echo "$T" | grep -qE '^iso-[a-z0-9]{8,40}$' || fail "bad token"
  command -v iptables >/dev/null 2>&1 || fail "iptables is not installed"
  active && fail "already isolated"
  [ "$X" = - ] && X=""
  echo "$X" | grep -qE '^[0-9.,]*$' || fail "bad addresses"
  IPS=$( { panel; echo "$X" | tr , '\n'; } | grep -E '^[0-9]+(\.[0-9]+){3}$' | grep -vE '^127\.' | sort -u | tr '\n' ' ')
  [ -n "$IPS" ] || fail "could not tell which address the panel uses"
  mkdir -p "$D"; off
  iptables -N SP_ISOLATE && iptables -N SP_ISOLATE_OUT && iptables -N SP_ISOLATE_FWD || { off; fail "could not create the chains"; }
  iptables -A SP_ISOLATE -i lo -j ACCEPT
  iptables -A SP_ISOLATE_OUT -o lo -j ACCEPT
  for ip in $IPS; do
    iptables -A SP_ISOLATE -s "$ip" -j ACCEPT
    iptables -A SP_ISOLATE_OUT -d "$ip" -j ACCEPT
  done
  for p in udp tcp; do
    iptables -A SP_ISOLATE_OUT -p $p --dport 53 -j ACCEPT
    iptables -A SP_ISOLATE -p $p --sport 53 -m conntrack --ctstate ESTABLISHED -j ACCEPT
  done
  iptables -A SP_ISOLATE -j DROP
  iptables -A SP_ISOLATE_OUT -j REJECT
  iptables -A SP_ISOLATE_FWD -j DROP
  V6=""
  if command -v ip6tables >/dev/null 2>&1 && ip6tables -N SP_ISOLATE 2>/dev/null; then
    V6=1
    ip6tables -N SP_ISOLATE_OUT; ip6tables -N SP_ISOLATE_FWD
    ip6tables -A SP_ISOLATE -i lo -j ACCEPT; ip6tables -A SP_ISOLATE -j DROP
    ip6tables -A SP_ISOLATE_OUT -o lo -j ACCEPT; ip6tables -A SP_ISOLATE_OUT -j REJECT
    ip6tables -A SP_ISOLATE_FWD -j DROP
  fi
  # The undo timer starts before the first drop rule (IPv4 or IPv6) takes effect.
  nohup setsid sh -c "sleep 120; [ -f '$D/$T.ok' ] || sh '$D/iso.sh' off" >/dev/null 2>&1 &
  if [ -n "$V6" ]; then
    ip6tables -I OUTPUT 1 -j SP_ISOLATE_OUT; ip6tables -I INPUT 1 -j SP_ISOLATE; ip6tables -I FORWARD 1 -j SP_ISOLATE_FWD
  fi
  iptables -I OUTPUT 1 -j SP_ISOLATE_OUT && iptables -I INPUT 1 -j SP_ISOLATE && iptables -I FORWARD 1 -j SP_ISOLATE_FWD || { off; fail "could not insert the rules"; }
  echo "$(echo $IPS | tr ' ' ,) $(date +%s)" > "$D/iso.on"
  echo "__PENDING__ $(echo $IPS | tr ' ' ,)"
}
case $1 in
status) if active; then echo "ON $(cat "$D/iso.on" 2>/dev/null)"; else echo OFF; fi ;;
on) on "$2" "$3" ;;
confirm)
  echo "$2" | grep -qE '^iso-[a-z0-9]{8,40}$' || fail "bad token"
  active || { echo __ROLLEDBACK__; exit 1; }
  touch "$D/$2.ok" && echo __CONFIRMED__
  ls -t "$D"/iso-*.ok 2>/dev/null | tail -n +6 | xargs rm -f 2>/dev/null; true ;;
off) off; echo __OFF__ ;;
*) fail "usage" ;;
esac
