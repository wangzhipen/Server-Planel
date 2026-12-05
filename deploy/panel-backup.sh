#!/usr/bin/env bash
# panel-backup.sh - back up everything needed to rebuild this panel elsewhere:
# the PostgreSQL database, /etc/server-panel.env (holds the key that decrypts
# stored credentials), the Relay settings and the TLS certificates Agents
# trust. Run as root by server-panel-backup.service, daily from its timer and
# on demand when the panel creates $OUT/.request.
#
# Output: $OUT/panel-backup-<UTC stamp>.tar.gz (root:server-panel 0640) with a
# .json sidecar, the newest $KEEP kept, and $OUT/last.json for the panel.
set -euo pipefail
umask 077

BASE=${BASE:-/opt/server-panel}
OUT=${PANEL_BACKUP_DIR:-/var/lib/server-panel/panel-backups}
KEEP=${PANEL_BACKUP_KEEP:-7}
ENV_FILE=${ENV_FILE:-/etc/server-panel.env}
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
NAME="panel-backup-$STAMP.tar.gz"
REASON=scheduled
[ -f "$OUT/.request" ] && REASON=manual
[ "${1:-}" = "--reason" ] && [ -n "${2:-}" ] && REASON=$2

install -d -o server-panel -g server-panel -m 750 "$OUT"
WORK=$(mktemp -d /var/tmp/server-panel-backup.XXXXXX)
trap 'rm -rf "$WORK"; rm -f "$OUT/.request"' EXIT

json() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr -d '\r\n'; }
status() {
  printf '{"ok":%s,"time":"%s","reason":"%s","file":"%s","message":"%s"}\n' \
    "$1" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$REASON" "$(json "${3:-}")" "$(json "$2")" > "$OUT/last.json.tmp"
  chown root:server-panel "$OUT/last.json.tmp"
  chmod 640 "$OUT/last.json.tmp"
  mv -f "$OUT/last.json.tmp" "$OUT/last.json"
}
fail() { status false "$1"; echo "panel backup failed: $1" >&2; exit 1; }

[ "$(id -u)" = 0 ] || fail "需要 root 运行"
[ -r "$ENV_FILE" ] || fail "找不到 $ENV_FILE"
avail=$(df -Pk "$OUT" | awk 'NR==2 {print $4}')
[ "${avail:-0}" -gt 524288 ] || fail "备份目录所在磁盘剩余空间不足 512 MB"

DATABASE_URL=$(sed -n 's/^PANEL_DATABASE_URL=//p' "$ENV_FILE" | tail -n 1 | sed -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/")
case "$DATABASE_URL" in postgres://*|postgresql://*) ;; *) fail "$ENV_FILE 中没有 PANEL_DATABASE_URL" ;; esac

# The newest client wins, by its version and not by its path: sorting whole
# paths put an older distribution client (/usr/lib/postgresql/14) ahead of
# the container wrapper for the panel's PostgreSQL 16 (/opt/server-panel/deps),
# and pg_dump then refused the newer server, so every backup failed.
PG_BIN=""
for candidate in $(
  for dir in /opt/server-panel/deps/postgresql/*/bin /usr/pgsql-*/bin /usr/lib/postgresql/*/bin; do
    [ -x "$dir/pg_dump" ] || continue
    version=$(printf '%s\n' "$dir" | sed -E -e 's#^/opt/server-panel/deps/postgresql/([0-9.]+)/bin$#\1#' -e 's#^/usr/pgsql-([0-9.]+)/bin$#\1#' -e 's#^/usr/lib/postgresql/([0-9.]+)/bin$#\1#')
    printf '%s\n' "$version" | grep -Eq '^[0-9]+([.][0-9]+)*$' || continue
    printf '%s\t%s\n' "$version" "$dir"
  done | sort -Vr | cut -f2-
); do
  PG_BIN=$candidate
  break
done
PG_DUMP=${PG_BIN:+$PG_BIN/pg_dump}
PG_DUMP=${PG_DUMP:-$(command -v pg_dump || true)}
[ -n "$PG_DUMP" ] || fail "找不到 pg_dump"

BUNDLE="$WORK/bundle"
install -d -m 700 "$BUNDLE" "$BUNDLE/etc" "$BUNDLE/data"
if ! PANEL_DATABASE_URL="$DATABASE_URL" "$BASE/current/server-panel-migrate" --timeout=20m --backup-output "$BUNDLE/database.dump" --pg-dump "$PG_DUMP" >"$WORK/dump.log" 2>&1; then
  fail "数据库导出失败：$(tail -n 3 "$WORK/dump.log" | tr '\n' ' ')"
fi
[ -s "$BUNDLE/database.dump" ] || fail "数据库导出结果为空"

cp -p "$ENV_FILE" "$BUNDLE/etc/server-panel.env"
for file in /etc/server-panel-relay.env /etc/server-panel-release.env; do
  [ -f "$file" ] && cp -p "$file" "$BUNDLE/etc/"
done
[ -d /etc/server-panel ] && cp -a /etc/server-panel "$BUNDLE/etc/server-panel"
for dir in tls local-agent; do
  [ -d "/var/lib/server-panel/$dir" ] && cp -a "/var/lib/server-panel/$dir" "$BUNDLE/data/$dir"
done

VERSION=$(cat "$BASE/current/VERSION" 2>/dev/null || echo unknown)
cat > "$BUNDLE/manifest.json" <<EOF
{"format":1,"version":"$(json "$VERSION")","host":"$(json "$(hostname)")","createdAt":"$(date -u +%Y-%m-%dT%H:%M:%SZ)","reason":"$REASON"}
EOF
cat > "$BUNDLE/RESTORE.txt" <<'EOF'
Server Panel 数据备份 / panel data backup

内容：database.dump（PostgreSQL 数据库）、etc/server-panel.env（含解密已保存凭据的
PANEL_CREDENTIAL_ENCRYPTION_KEY）、etc/server-panel-relay.env、etc/server-panel/（证书）、
data/tls、data/local-agent。此文件等同于面板的全部钥匙，请妥善保管。

在新服务器恢复：
  1. 按正常方式安装同版本或更新版本的面板（install.sh / deps/setup.sh）。
  2. 把备份文件复制到新服务器，以 root 运行：
       /opt/server-panel/current/deploy/panel-restore.sh /path/to/panel-backup-*.tar.gz[.enc]
     加密备份会提示输入下载时设置的口令。
     会话录像和保存在服务器上的备份在单独的 panel-files-*.tar.gz[.enc] 里，
     恢复完成后用同一个命令再恢复它。
  3. 让面板地址（域名或 IP）指向新服务器；地址不变时 Agent 会自动重新连上。

只校验备份能否恢复、不改动当前面板：
       /opt/server-panel/current/deploy/panel-restore.sh --verify-only <备份文件>
EOF
(cd "$BUNDLE" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)

tar -C "$BUNDLE" -czf "$WORK/$NAME" .
install -o root -g server-panel -m 640 "$WORK/$NAME" "$OUT/$NAME.partial"
mv -f "$OUT/$NAME.partial" "$OUT/$NAME"
SHA=$(sha256sum "$OUT/$NAME" | awk '{print $1}')
printf '{"version":"%s","reason":"%s","sha256":"%s","createdAt":"%s"}\n' "$(json "$VERSION")" "$REASON" "$SHA" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$OUT/$NAME.json"
chown root:server-panel "$OUT/$NAME.json"
chmod 640 "$OUT/$NAME.json"

# Keep the newest $KEEP daily bundles and the newest 3 others (manual,
# pre-upgrade, pre-restore), so frequent upgrades never push out the dailies.
daily=0
other=0
ls -1 "$OUT"/panel-backup-*.tar.gz 2>/dev/null | sort -r | while read -r old; do
  if grep -q '"reason":"scheduled"' "$old.json" 2>/dev/null; then
    daily=$((daily + 1)); [ "$daily" -le "$KEEP" ] && continue
  else
    other=$((other + 1)); [ "$other" -le 3 ] && continue
  fi
  rm -f "$old" "$old.json"
done

# Session recordings and the backups stored on this server are large and
# change slowly, so they go into a bundle of their own once a week. Only the
# newest is kept. files.json says how the last one went.
FILES_MAX_MB=${PANEL_FILES_MAX_MB:-1024}
FILES_NAME="panel-files-$STAMP.tar.gz"
files_status() {
  printf '{"ok":%s,"time":"%s","reason":"%s","file":"%s","message":"%s"}\n' \
    "$1" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$REASON" "$(json "${3:-}")" "$(json "$2")" > "$OUT/files.json.tmp"
  chown root:server-panel "$OUT/files.json.tmp"
  chmod 640 "$OUT/files.json.tmp"
  mv -f "$OUT/files.json.tmp" "$OUT/files.json"
}
files_bundle() {
  local dir present="" size=0 free files="$WORK/files"
  for dir in recordings data/backups; do
    [ -d "/var/lib/server-panel/$dir" ] && [ -n "$(ls -A "/var/lib/server-panel/$dir" 2>/dev/null)" ] && present="$present $dir"
  done
  [ -n "$present" ] || return 0
  size=$(cd /var/lib/server-panel && du -smc $present | awk 'END {print $1}')
  if [ "$size" -gt "$FILES_MAX_MB" ]; then
    files_status false "会话录像和本机备份共 ${size} MB，超过 ${FILES_MAX_MB} MB 上限，没有打包"
    return 0
  fi
  free=$(df -Pm /var/tmp "$OUT" | awk 'NR>1 && (min=="" || $4<min) {min=$4} END {print min}')
  if [ "${free:-0}" -lt $((size * 3 + 1024)) ]; then
    files_status false "磁盘剩余空间不足，会话录像和本机备份没有打包"
    return 0
  fi
  # Copied first: a recording under way must not change between its checksum
  # and the archive.
  install -d -m 700 "$files/data"
  for dir in $present; do cp -a "/var/lib/server-panel/$dir" "$files/$dir" || return 1; done
  printf '{"format":1,"kind":"files","version":"%s","host":"%s","createdAt":"%s"}\n' "$(json "$VERSION")" "$(json "$(hostname)")" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$files/panel-files.json"
  (cd "$files" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > "$WORK/files.sums") || return 1
  mv "$WORK/files.sums" "$files/SHA256SUMS"
  tar -C "$files" -czf "$WORK/$FILES_NAME" . || return 1
  rm -rf "$files"
  install -o root -g server-panel -m 640 "$WORK/$FILES_NAME" "$OUT/$FILES_NAME.partial" || return 1
  rm -f "$WORK/$FILES_NAME"
  printf '{"version":"%s","reason":"%s","sha256":"%s","createdAt":"%s"}\n' "$(json "$VERSION")" "$REASON" "$(sha256sum "$OUT/$FILES_NAME.partial" | awk '{print $1}')" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$OUT/$FILES_NAME.json"
  chown root:server-panel "$OUT/$FILES_NAME.json"
  chmod 640 "$OUT/$FILES_NAME.json"
  mv -f "$OUT/$FILES_NAME.partial" "$OUT/$FILES_NAME" || return 1
  for dir in "$OUT"/panel-files-*.tar.gz; do
    [ "$dir" = "$OUT/$FILES_NAME" ] || rm -f "$dir" "$dir.json"
  done
  files_status true "会话录像和本机备份已打包（$(du -h "$OUT/$FILES_NAME" | cut -f1)）" "$FILES_NAME"
  echo "panel files written: $OUT/$FILES_NAME"
}
if [ "$REASON" = scheduled ] || [ "$REASON" = manual ]; then
  if [ -z "$(find "$OUT" -maxdepth 1 -name 'panel-files-*.tar.gz' -mmin -$((6 * 24 * 60 + 720)) 2>/dev/null)" ]; then
    # The daily backup above is done either way.
    files_bundle || files_status false "会话录像和本机备份打包失败"
    rm -f "$OUT"/panel-files-*.partial
  fi
fi

status true "备份完成（$(du -h "$OUT/$NAME" | cut -f1)）" "$NAME"
echo "panel backup written: $OUT/$NAME"

# Restore drill: once a week a scheduled bundle is restored into a throwaway
# database (panel-restore.sh --verify-only), so a backup that cannot be
# restored is found before it is needed. drill.json is what the panel shows
# and alerts on; nothing on the panel changes.
if [ "$REASON" = scheduled ] && [ -z "$(find "$OUT/drill.json" -mmin -$((6 * 24 * 60)) 2>/dev/null)" ]; then
  RESTORE="$BASE/current/deploy/panel-restore.sh"
  if [ -x "$RESTORE" ]; then
    if output=$("$RESTORE" --verify-only "$OUT/$NAME" 2>&1); then
      drill_ok=true; drill_message="恢复演练通过"
    else
      drill_ok=false; drill_message=$(printf '%s' "$output" | tail -n 3)
    fi
    printf '{"ok":%s,"time":"%s","file":"%s","message":"%s"}\n' "$drill_ok" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$(json "$NAME")" "$(json "$drill_message")" > "$OUT/drill.json.tmp"
    chown root:server-panel "$OUT/drill.json.tmp"
    chmod 640 "$OUT/drill.json.tmp"
    mv -f "$OUT/drill.json.tmp" "$OUT/drill.json"
    echo "restore drill: $drill_ok"
  fi
fi
