#!/bin/sh
# Server Panel web tamper protection, managed by the Security Center. Do not
# edit: the panel replaces this file when its checksum differs.
#   tamper.sh enable SLUG ROOT MODE [EXCLUDES]   MODE = watch | restore | lock; EXCLUDES = base64 of ERE lines
#   tamper.sh accept SLUG                take the current files as the new baseline
#   tamper.sh disable SLUG
#   tamper.sh unlock SLUG MINUTES        lock mode: allow changes for a while
#   tamper.sh check-all                  run by the timer every minute
#   tamper.sh status | events OFFSET
T=/var/lib/server-panel/tamper
LOG=$T/events.log
TAB=$(printf '\t')
MAXFILES=50000
RESERVEKB=204800
QUARANTINEKB=1048576
fail() { echo "__FAILED__ $*"; exit 1; }
valid() { echo "$1" | grep -qE '^[a-z0-9][a-z0-9-]{0,120}$' || fail "bad site"; }
listing() { # site dir -> stat lines "path<TAB>size<TAB>mtime", excludes applied
  R=$(cat "$1/root")
  ( cd "$R" 2>/dev/null && find . -xdev -type f -printf '%P\t%s\t%T@\n' 2>/dev/null ) | if [ -s "$1/exclude.re" ]; then grep -vE -f "$1/exclude.re"; else cat; fi | sort
}
hashes() { # site dir, file list on stdin -> "sha  path"
  R=$(cat "$1/root"); ( cd "$R" && tr '\n' '\0' | xargs -0 -r sha256sum 2>/dev/null )
}
baseline() {
  S=$T/sites/$1
  listing "$S" > "$S/stat.new" || return 1
  n=$(wc -l < "$S/stat.new"); [ "$n" -le $MAXFILES ] || { rm -f "$S/stat.new"; fail "too many files ($n > $MAXFILES); exclude upload or cache directories"; }
  if [ "$(cat "$S/mode")" = restore ]; then
    kb=$(awk -F'\t' '{s+=$2} END {printf "%d", s/1024}' "$S/stat.new"); free=$(df -Pk "$T" | awk 'NR==2 {print $4}')
    [ -z "$free" ] || [ "$((kb + RESERVEKB))" -le "$free" ] || { rm -f "$S/stat.new"; fail "the snapshot needs $((kb / 1024)) MB but only $((free / 1024)) MB is free (200 MB is kept in reserve); exclude large directories or use another mode"; }
  fi
  cut -f1 "$S/stat.new" | hashes "$S" > "$S/manifest.new"
  mv "$S/stat.new" "$S/stat"; mv "$S/manifest.new" "$S/manifest"
  if [ "$(cat "$S/mode")" = restore ]; then
    rm -rf "$S/snap.new"; mkdir -p "$S/snap.new"
    R=$(cat "$S/root"); cut -f1 "$S/stat" | ( cd "$R" && tar -cf - -T - 2>/dev/null ) | ( cd "$S/snap.new" && tar -xf - ) || fail "snapshot"
    rm -rf "$S/snap"; mv "$S/snap.new" "$S/snap"
  else
    rm -rf "$S/snap"
  fi
}
lock() { # site, +i or -i
  S=$T/sites/$1; R=$(cat "$S/root")
  command -v chattr >/dev/null 2>&1 || fail "chattr not available"
  ( cd "$R" && find . -xdev \( -type f -o -type d \) -printf '%P\n' | grep -v '^$' | if [ -s "$S/exclude.re" ]; then grep -vE -f "$S/exclude.re"; else cat; fi | tr '\n' '\0' | xargs -0 -r chattr "$2" 2>/dev/null )
  chattr "$2" "$R" 2>/dev/null
  # excluded directories stay writable even inside a locked tree
  if [ "$2" = +i ] && [ -s "$S/exclude.re" ]; then ( cd "$R" && find . -xdev -type d -printf '%P\n' | grep -E -f "$S/exclude.re" | tr '\n' '\0' | xargs -0 -r chattr -i 2>/dev/null ); fi
  true
}
trim_quarantine() { # site dir: seven days and 1 GB at most, oldest out first
  q=$1/quarantine; [ -d "$q" ] || return 0
  find "$q" -mindepth 1 -maxdepth 1 -type d -mtime +7 -exec rm -rf {} + 2>/dev/null
  while [ "$(du -sk "$q" 2>/dev/null | cut -f1)" -gt $QUARANTINEKB ]; do
    o=$(ls -1 "$q" | sort | head -n 1); [ -n "$o" ] || break; rm -rf "${q:?}/$o"
  done
}
event() { printf '%s\t%s\t%s\t%s\t%s\n' "$(date +%s)" "$1" "$2" "$3" "$4" >> "$LOG"; }
check() {
  S=$T/sites/$1; R=$(cat "$S/root"); M=$(cat "$S/mode")
  [ -d "$R" ] || { event "$1" error "$R" "root missing"; return; }
  if [ "$M" = lock ] && [ -f "$S/unlock-until" ]; then
    if [ "$(date +%s)" -ge "$(cat "$S/unlock-until")" ]; then baseline "$1"; lock "$1" +i; rm -f "$S/unlock-until"; event "$1" relocked "$R" "baseline updated"; fi
    date +%s > "$S/last"; return
  fi
  listing "$S" > "$S/stat.now"
  awk -F'\t' 'NR==FNR{old[$1]=$2"\t"$3; next} {seen[$1]=1; if(!($1 in old)) print "A\t"$1; else if(old[$1]!=$2"\t"$3) print "M\t"$1} END{for(p in old) if(!(p in seen)) print "D\t"p}' "$S/stat" "$S/stat.now" > "$S/diff"
  changed=0
  while IFS="$TAB" read -r kind path; do
    [ -n "$path" ] || continue
    if [ "$kind" = M ]; then
      want=$(awk -v p="$path" 'substr($0,67)==p {print substr($0,1,64); exit}' "$S/manifest")
      have=$( cd "$R" && sha256sum "./$path" 2>/dev/null | cut -c1-64 )
      [ -n "$want" ] && [ "$want" = "$have" ] && continue
    fi
    changed=1; action=detected
    if [ "$M" = restore ]; then
      case $kind in
      M|D) if [ -f "$S/snap/$path" ]; then mkdir -p "$R/$(dirname "$path")" && cp -p "$S/snap/$path" "$R/$path" && action=restored; fi ;;
      A) q=$S/quarantine/$(date +%Y%m%d%H%M%S); mkdir -p "$q/$(dirname "$path")" && mv "$R/$path" "$q/$path" && action=quarantined ;;
      esac
    fi
    event "$1" "$kind" "$path" "$action"
  done < "$S/diff"
  # Keep the known-good stat after a restore; otherwise adopt the new one so a
  # detected change is reported once.
  if [ "$M" = restore ] && [ "$changed" = 1 ]; then listing "$S" > "$S/stat"; elif [ "$M" != restore ]; then mv "$S/stat.now" "$S/stat"; fi
  rm -f "$S/stat.now"
  [ "$changed" = 1 ] && trim_quarantine "$S"
  date +%s > "$S/last"
}
install_timer() {
  if command -v systemctl >/dev/null 2>&1 && [ -d /etc/systemd/system ]; then
    printf '[Unit]\nDescription=Server Panel web tamper protection check\n[Service]\nType=oneshot\nNice=10\nIOSchedulingClass=idle\nExecStart=/bin/sh /var/lib/server-panel/security/tamper.sh check-all\n' > /etc/systemd/system/server-panel-tamper.service
    printf '[Unit]\nDescription=Server Panel web tamper protection, every minute\n[Timer]\nOnBootSec=1min\nOnUnitActiveSec=1min\nAccuracySec=5s\n[Install]\nWantedBy=timers.target\n' > /etc/systemd/system/server-panel-tamper.timer
    systemctl daemon-reload && systemctl enable --now server-panel-tamper.timer >/dev/null 2>&1 && return 0
  fi
  printf '* * * * * root /bin/sh /var/lib/server-panel/security/tamper.sh check-all\n' > /etc/cron.d/server-panel-tamper
}
remove_timer_if_idle() {
  ls "$T"/sites/*/root >/dev/null 2>&1 && return 0
  systemctl disable --now server-panel-tamper.timer >/dev/null 2>&1
  rm -f /etc/systemd/system/server-panel-tamper.service /etc/systemd/system/server-panel-tamper.timer /etc/cron.d/server-panel-tamper
  systemctl daemon-reload >/dev/null 2>&1; true
}
case $1 in
enable)
  valid "$2"; [ -d "$3" ] || fail "directory not found: $3"
  case $4 in watch|restore|lock) ;; *) fail "bad mode" ;; esac
  case $3 in /|/etc*|/usr*|/bin*|/sbin*|/lib*|/boot*|/proc*|/sys*|/dev*|/root|/var/lib/server-panel*) fail "refusing to protect $3" ;; esac
  S=$T/sites/$2; mkdir -p "$S"; chmod 700 "$T"
  [ -f "$S/mode" ] && [ "$(cat "$S/mode")" = lock ] && lock "$2" -i
  case $3 in /opt/server-panel/apps/*) ;; /opt/server-panel|/opt/server-panel/*) fail "this directory belongs to the panel";; esac
  printf '%s' "$3" > "$S/root"; printf '%s' "$4" > "$S/mode"; rm -f "$S/unlock-until"
  if [ -n "$5" ]; then printf '%s' "$5" | base64 -d > "$S/exclude.re" || fail "bad excludes"; else : > "$S/exclude.re"; fi
  baseline "$2"
  if [ "$4" = lock ]; then
    lock "$2" +i
    # Filesystems such as NFS accept the call and do nothing.
    command -v lsattr >/dev/null 2>&1 && { lsattr -d "$3" 2>/dev/null | awk '{print $1}' | grep -q i || { lock "$2" -i 2>/dev/null; rm -rf "$S"; fail "this filesystem does not support locking files (chattr +i); use restore mode"; }; }
  fi
  install_timer
  event "$2" enabled "$3" "$4"
  echo "__OK__ $(wc -l < "$S/stat") $(wc -c < "$LOG")" ;;
accept)
  valid "$2"; S=$T/sites/$2; [ -f "$S/root" ] || fail "not protected"
  [ "$(cat "$S/mode")" = lock ] && lock "$2" -i
  # A refused baseline must not leave a locked site unlocked.
  ( baseline "$2" ) || { [ "$(cat "$S/mode")" = lock ] && lock "$2" +i; exit 1; }
  [ "$(cat "$S/mode")" = lock ] && lock "$2" +i
  event "$2" accepted "$(cat "$S/root")" "baseline"
  echo "__OK__ $(wc -l < "$S/stat")" ;;
unlock)
  valid "$2"; S=$T/sites/$2; [ "$(cat "$S/mode" 2>/dev/null)" = lock ] || fail "not in lock mode"
  m=$(echo "$3" | tr -cd '0-9'); [ -n "$m" ] && [ "$m" -ge 1 ] && [ "$m" -le 1440 ] || fail "minutes 1-1440"
  lock "$2" -i; echo $(( $(date +%s) + m * 60 )) > "$S/unlock-until"; event "$2" unlocked "$(cat "$S/root")" "${m}m"
  echo __OK__ ;;
disable)
  valid "$2"; S=$T/sites/$2; [ -f "$S/root" ] || { echo __OK__; exit 0; }
  [ "$(cat "$S/mode")" = lock ] && lock "$2" -i
  event "$2" disabled "$(cat "$S/root")" ""
  rm -rf "$S"; remove_timer_if_idle; echo __OK__ ;;
check-all)
  exec 9>"$T/.lock"; flock -n 9 2>/dev/null || [ ! -x "$(command -v flock)" ] || exit 0
  for S in "$T"/sites/*; do
    [ -f "$S/root" ] || continue
    # One site's failure must not stop the others or leave it unlocked.
    ( check "${S##*/}" ) || { event "${S##*/}" failed "$(cat "$S/root")" "check failed"; [ "$(cat "$S/mode")" = lock ] && ( lock "${S##*/}" +i ); }
  done
  if [ -f "$LOG" ] && [ "$(wc -c < "$LOG")" -gt 5000000 ]; then tail -c 1000000 "$LOG" > "$LOG.new" && mv "$LOG.new" "$LOG"; fi ;;
status)
  for S in "$T"/sites/*; do [ -f "$S/root" ] || continue
    printf 'SITE\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "${S##*/}" "$(cat "$S/root")" "$(cat "$S/mode")" "$(wc -l < "$S/stat")" "$(cat "$S/last" 2>/dev/null)" "$(cat "$S/unlock-until" 2>/dev/null)" "$(du -sk "$S/snap" 2>/dev/null | cut -f1)"
  done
  printf 'TIMER\t%s\n' "$(systemctl is-active server-panel-tamper.timer 2>/dev/null || ([ -f /etc/cron.d/server-panel-tamper ] && echo cron))"
  printf 'LOGSIZE\t%s\n' "$(wc -c < "$LOG" 2>/dev/null || echo 0)" ;;
events)
  o=$(echo "$2" | tr -cd '0-9'); [ -n "$o" ] || o=0
  size=$(wc -c < "$LOG" 2>/dev/null || echo 0)
  [ "$o" -gt "$size" ] && o=0
  printf 'SIZE\t%s\n' "$size"
  [ -f "$LOG" ] && tail -c +$((o + 1)) "$LOG" | head -n 2000 | sed 's/^/E\t/' ;;
*) fail usage ;;
esac
