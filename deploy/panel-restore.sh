#!/usr/bin/env bash
# panel-restore.sh - rebuild this panel from a panel-backup bundle.
#
#   panel-restore.sh [--verify-only] [--yes] BUNDLE
#
# BUNDLE is panel-backup-*.tar.gz from the server, or the encrypted file
# downloaded from the settings page (asks for its passphrase, or reads
# PANEL_BACKUP_PASSPHRASE). --verify-only checks the files and restores the
# database into a throwaway database; nothing on this panel changes.
#
# A full restore keeps this server's own addresses and ports (the local
# PostgreSQL, guacd, Prometheus and the panel's ports) and takes everything else from the bundle: the database contents, the
# credential encryption key and other settings, the Relay settings and the
# TLS certificates Agents trust. The current state is backed up first.
set -euo pipefail
umask 077

BASE=${BASE:-/opt/server-panel}
ENV_FILE=/etc/server-panel.env
VERIFY_ONLY=""
ASSUME_YES=""
while [ $# -gt 0 ]; do
  case "$1" in
    --verify-only) VERIFY_ONLY=1 ;;
    --yes) ASSUME_YES=1 ;;
    -*) echo "unknown option $1" >&2; exit 2 ;;
    *) break ;;
  esac
  shift
done
BUNDLE=${1:-}
[ -n "$BUNDLE" ] && [ -f "$BUNDLE" ] || { echo "usage: $0 [--verify-only] [--yes] BUNDLE" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
say() { printf '== %s\n' "$*"; }
die() { printf 'restore stopped: %s\n' "$*" >&2; exit 1; }

WORK=$(mktemp -d /var/tmp/server-panel-restore.XXXXXX)
trap 'rm -rf "$WORK"' EXIT
PLAIN="$BUNDLE"
if [ "$(head -c 5 "$BUNDLE" | tr -d '\0')" = SPBK1 ]; then
  say "encrypted bundle"
  if [ -z "${PANEL_BACKUP_PASSPHRASE:-}" ]; then
    [ -t 0 ] || die "set PANEL_BACKUP_PASSPHRASE or run in a terminal"
    read -r -s -p "备份口令 / passphrase: " PANEL_BACKUP_PASSPHRASE; echo
  fi
  PANEL_BACKUP_PASSPHRASE="$PANEL_BACKUP_PASSPHRASE" "$BASE/current/server-panelctl" backup decrypt --in "$BUNDLE" --out "$WORK/plain.tar.gz" >/dev/null || die "无法解密：口令错误或文件已损坏"
  PLAIN="$WORK/plain.tar.gz"
fi

mkdir "$WORK/b"
if tar -tzf "$PLAIN" | grep -Eq '^/|(^|/)\.\.(/|$)'; then
  die "备份归档包含不安全路径（绝对路径或 ..）"
fi
tar -C "$WORK/b" --no-same-owner --no-same-permissions -xzf "$PLAIN" || die "备份文件无法解压"
B="$WORK/b"

# Recordings and stored backups (panel-files-*): files the panel reads as they
# are, put back beside what is here. Nothing that exists is overwritten.
if [ -f "$B/panel-files.json" ]; then
  [ -f "$B/SHA256SUMS" ] && grep -q ' \./panel-files\.json$' "$B/SHA256SUMS" || die "备份里没有校验和"
  (cd "$B" && sha256sum --quiet -c SHA256SUMS) || die "备份内文件校验失败"
  say "bundle: $(cat "$B/panel-files.json")"
  if [ -n "$VERIFY_ONLY" ]; then
    say "verify-only: the recordings and stored backups are complete; nothing was changed"
    exit 0
  fi
  for dir in recordings data/backups; do
    [ -d "$B/$dir" ] || continue
    [ -z "$(find "$B/$dir" ! -type f ! -type d -print -quit)" ] || die "备份归档包含链接或特殊文件"
    say "restoring $dir: $(find "$B/$dir" -type f | wc -l) files"
    [ -d "/var/lib/server-panel/data" ] || install -d -o server-panel -g server-panel -m 750 /var/lib/server-panel/data
    [ -d "/var/lib/server-panel/$dir" ] || install -d -o server-panel -g server-panel -m 700 "/var/lib/server-panel/$dir"
    chown -R server-panel:server-panel "$B/$dir"
    # -n says nothing about a skipped file but some versions fail for it.
    cp -an "$B/$dir/." "/var/lib/server-panel/$dir/" || true
    missing=$(cd "$B/$dir" && find . -type f | while read -r file; do [ -e "/var/lib/server-panel/$dir/$file" ] || echo x; done | wc -l)
    [ "$missing" -eq 0 ] || die "有 $missing 个文件没有恢复（磁盘空间？）"
  done
  say "restore complete: recordings and stored backups are back"
  exit 0
fi

[ -f "$B/SHA256SUMS" ] && [ -f "$B/database.dump" ] && [ -f "$B/etc/server-panel.env" ] || die "不是面板数据备份（缺少 database.dump / server-panel.env）"
(cd "$B" && sha256sum --quiet -c SHA256SUMS) || die "备份内文件校验失败"
say "bundle: $(cat "$B/manifest.json" 2>/dev/null)"
grep -q '^PANEL_CREDENTIAL_ENCRYPTION_KEY=.' "$B/etc/server-panel.env" || die "备份里没有凭据加密密钥，恢复后已保存的密码将无法解密"

DATABASE_URL=$(sed -n 's/^PANEL_DATABASE_URL=//p' "$ENV_FILE" | tail -n 1 | sed -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/")
case "$DATABASE_URL" in postgres://*|postgresql://*) ;; *) die "$ENV_FILE 中没有 PANEL_DATABASE_URL；请先在本机完成面板安装" ;; esac
PG_BIN=""
for candidate in $(ls -d /opt/server-panel/deps/postgresql/*/bin /usr/pgsql-*/bin /usr/lib/postgresql/*/bin 2>/dev/null | sort -V -r); do
  if [ -x "$candidate/pg_restore" ] && [ -x "$candidate/psql" ]; then PG_BIN=$candidate; break; fi
done
PG_RESTORE=${PG_BIN:+$PG_BIN/pg_restore}; PG_RESTORE=${PG_RESTORE:-$(command -v pg_restore || true)}
PSQL=${PG_BIN:+$PG_BIN/psql}; PSQL=${PSQL:-$(command -v psql || true)}
[ -n "$PG_RESTORE" ] && [ -n "$PSQL" ] || die "找不到 pg_restore/psql"

say "trial restore into a throwaway database"
PANEL_DATABASE_URL="$DATABASE_URL" "$BASE/current/server-panelctl" backup verify-db --dump "$B/database.dump" --pg-restore "$PG_RESTORE" --psql "$PSQL" || die "数据库备份无法恢复"
if [ -n "$VERIFY_ONLY" ]; then
  say "verify-only: the bundle is complete and restorable; nothing was changed"
  exit 0
fi

if [ -z "$ASSUME_YES" ]; then
  [ -t 0 ] || die "add --yes to restore without a terminal"
  read -r -p "这会用备份覆盖本面板的数据库、密钥和证书（当前状态会先备份）。输入 RESTORE 继续: " answer
  [ "$answer" = "RESTORE" ] || die "已取消"
fi

say "backing up the current state first"
"$BASE/current/deploy/panel-backup.sh" --reason pre-restore || die "无法先备份当前状态，未做任何改动"

say "stopping the panel"
systemctl stop server-panel.service
RELAY_ACTIVE=""
systemctl is-active --quiet server-panel-relay.service && RELAY_ACTIVE=1 && systemctl stop server-panel-relay.service

say "restoring the database"
if ! PANEL_DATABASE_URL="$DATABASE_URL" "$BASE/current/server-panel-migrate" --timeout=20m --restore-input "$B/database.dump" --pg-restore "$PG_RESTORE" --psql "$PSQL"; then
  systemctl start server-panel.service || true
  die "数据库恢复失败；数据库未改动（恢复在单个事务中进行），面板已重新启动"
fi

say "restoring settings, keys and certificates"
cp -p "$ENV_FILE" "$WORK/current.env"
{
  # Addresses and ports belong to this machine, not to the one backed up.
  grep -Ev "^(PANEL_DATABASE_URL|PANEL_V4_BIND|PANEL_HTTPS_PORT|PANEL_GUACD_ADDR|PANEL_PROMETHEUS_URL)=" "$B/etc/server-panel.env"
  grep -E "^(PANEL_V4_BIND|PANEL_HTTPS_PORT|PANEL_GUACD_ADDR|PANEL_PROMETHEUS_URL)=" "$WORK/current.env" || true
  printf 'PANEL_DATABASE_URL=%s\n' "$DATABASE_URL"
} > "$WORK/new.env"
install -o root -g root -m 600 "$WORK/new.env" "$ENV_FILE"
[ -f "$B/etc/server-panel-relay.env" ] && install -o root -g root -m 600 "$B/etc/server-panel-relay.env" /etc/server-panel-relay.env
if [ -d "$B/etc/server-panel" ]; then
  install -d -o root -g server-panel -m 750 /etc/server-panel
  # Where this machine installed the panel and on which port: the next
  # upgrade and the uninstaller read it.
  rm -f "$B/etc/server-panel/install.conf" "$B/etc/server-panel/install-incomplete"
  cp -a "$B/etc/server-panel/." /etc/server-panel/
fi
for dir in tls local-agent; do
  if [ -d "$B/data/$dir" ]; then
    rm -rf "/var/lib/server-panel/$dir"
    cp -a "$B/data/$dir" "/var/lib/server-panel/$dir"
    chown -R server-panel:server-panel "/var/lib/server-panel/$dir"
  fi
done

# On another machine the Agent of this server belongs to the fresh panel and
# the restored one would refuse it: the panel gives it a new identity when it
# starts (internal/panelhost). An Agent that reports to a panel elsewhere stays.
AGENT_CONFIG=/etc/server-panel-agent-v8/config.json
RESTORED_HOST=$(cat "$B/data/local-agent/host-id" 2>/dev/null || true)
NEW_AGENT=""
if [ -n "$RESTORED_HOST" ] && ! grep -qF "\"$RESTORED_HOST\"" "$AGENT_CONFIG" 2>/dev/null; then
  if [ ! -f "$AGENT_CONFIG" ] || grep -Eq '"panelUrl": *"http://127\.0\.0\.1:' "$AGENT_CONFIG"; then
    NEW_AGENT=1
    systemctl stop server-panel-agent-v8.service 2>/dev/null || true
    [ ! -f "$AGENT_CONFIG" ] || mv -f "$AGENT_CONFIG" "$AGENT_CONFIG.before-restore"
    rm -f /var/lib/server-panel/local-agent/enroll.env
    install -o server-panel -g server-panel -m 600 /dev/null /var/lib/server-panel/local-agent/reissue
  fi
fi

say "starting the panel"
# The panel's local port (PANEL_V4_BIND in the environment file, 3000 unless
# the installer found it taken).
PANEL_LOCAL_PORT=$(sed -n 's/^PANEL_V4_BIND=.*:\([0-9][0-9]*\)$/\1/p' "$ENV_FILE" 2>/dev/null | tail -n 1)
PANEL_LOCAL_PORT=${PANEL_LOCAL_PORT:-3000}
[ -n "$RELAY_ACTIVE" ] && systemctl start server-panel-relay.service
systemctl start server-panel.service
ok=""
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:$PANEL_LOCAL_PORT/health" >/dev/null 2>&1 && curl -fsS "http://127.0.0.1:$PANEL_LOCAL_PORT/ready" >/dev/null 2>&1; then ok=1; break; fi
  sleep 1
done
[ -n "$ok" ] || die "面板恢复后未通过健康检查；查看 journalctl -u server-panel。恢复前的备份在 /var/lib/server-panel/panel-backups"
[ -n "$NEW_AGENT" ] || systemctl restart server-panel-agent-v8.service 2>/dev/null || true
say "restore complete. Point the panel's domain or IP at this server; Agents reconnect on their own."
