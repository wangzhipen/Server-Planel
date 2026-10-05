#!/usr/bin/env bash
# Creates an isolated least-privilege V1.1 PostgreSQL database and preserves
# the existing production configuration before adding its connection URL.
set -euo pipefail
umask 077

readonly DATABASE_NAME=server_panel_v11_prod
readonly DATABASE_ROLE=panel_v11_prod
readonly PANEL_ENV=/etc/server-panel.env
readonly V8_ENV=/etc/server-panel-v8.env
readonly SNAPSHOT=/opt/server-panel/backup/v1.1-precutover-live-20261005T032547Z/v8-panel.db
readonly EXPECTED_SNAPSHOT_SHA256=ba372cbea7c054e1122d3dcd0504ea204c0f59d6977c013650e701b286704b0e
readonly STAMP=$(date -u +%Y%m%dT%H%M%SZ)
readonly PRESERVE_DIR="/opt/server-panel/backup/v1.1-production-config-$STAMP"

[[ -r "$PANEL_ENV" && -r "$V8_ENV" && -r "$SNAPSHOT" ]] || {
  echo "production environment or verified snapshot is unavailable" >&2
  exit 1
}
systemctl is-active --quiet server-panel-v8.service || {
  echo "current production panel must remain active during database preparation" >&2
  exit 1
}
actual_snapshot_sha256=$(sha256sum "$SNAPSHOT" | awk '{print $1}')
[[ "$actual_snapshot_sha256" == "$EXPECTED_SNAPSHOT_SHA256" ]] || {
  echo "verified snapshot hash mismatch" >&2
  exit 1
}
if grep -q '^PANEL_DATABASE_URL=' "$PANEL_ENV"; then
  echo "production environment already contains PANEL_DATABASE_URL; refusing to replace it" >&2
  exit 1
fi

read_encryption_key() {
  awk '
    /^PANEL_CREDENTIAL_ENCRYPTION_KEY=/ {
      sub(/^[^=]*=/, "")
      value = $0
      count++
    }
    END { if (count != 1 || value == "") exit 1; print value }
  ' "$1"
}
panel_key=$(read_encryption_key "$PANEL_ENV") || { echo "existing panel encryption key is not uniquely configured" >&2; exit 1; }
v8_key=$(read_encryption_key "$V8_ENV") || { echo "active V8 encryption key is not uniquely configured" >&2; exit 1; }
[[ "$panel_key" == "$v8_key" ]] || {
  echo "candidate and active V8 encryption keys do not match; refusing database setup" >&2
  exit 1
}
unset panel_key v8_key

role_count=$(runuser -u postgres -- psql -X -Atc "select count(*) from pg_roles where rolname='$DATABASE_ROLE'")
database_count=$(runuser -u postgres -- psql -X -Atc "select count(*) from pg_database where datname='$DATABASE_NAME'")
[[ "$role_count" == 0 && "$database_count" == 0 ]] || {
  echo "production role or database already exists; refusing to overwrite" >&2
  exit 1
}

install -d -m 0700 "$PRESERVE_DIR"
cp -p "$PANEL_ENV" "$PRESERVE_DIR/server-panel.env.before-v11"
cp -p "$V8_ENV" "$PRESERVE_DIR/server-panel-v8.env.before-v11"
cp -p /etc/systemd/system/server-panel.service "$PRESERVE_DIR/server-panel.service.before-v11"
cp -p /etc/systemd/system/server-panel-v8.service "$PRESERVE_DIR/server-panel-v8.service.before-v11"
if [[ -f /etc/server-panel-release.env ]]; then
  cp -p /etc/server-panel-release.env "$PRESERVE_DIR/server-panel-release.env.before-v11"
fi
readlink -f /opt/server-panel/current > "$PRESERVE_DIR/previous-current-release"

database_password=$(openssl rand -hex 32)
[[ ${#database_password} -eq 64 ]] || { echo "could not generate a database credential" >&2; exit 1; }
{
  printf 'CREATE ROLE %s LOGIN PASSWORD '\''%s'\'';\n' "$DATABASE_ROLE" "$database_password"
  printf 'CREATE DATABASE %s OWNER %s;\n' "$DATABASE_NAME" "$DATABASE_ROLE"
} | runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 >/dev/null 2>&1 || {
  echo "could not create the least-privilege production database role" >&2
  exit 1
}
database_url="postgresql://$DATABASE_ROLE:$database_password@127.0.0.1:5432/$DATABASE_NAME?sslmode=disable"
printf '\nPANEL_DATABASE_URL=%s\n' "$database_url" >> "$PANEL_ENV"
chmod 0600 "$PANEL_ENV"
unset database_url

empty_target=$(PGHOST=127.0.0.1 PGPORT=5432 PGDATABASE="$DATABASE_NAME" PGUSER="$DATABASE_ROLE" PGPASSWORD="$database_password" PGSSLMODE=disable psql -X --no-psqlrc --set=ON_ERROR_STOP=1 -Atc "select current_database()||':'||current_user||':'||(select count(*) from information_schema.tables where table_schema='public')")
[[ "$empty_target" == "$DATABASE_NAME:$DATABASE_ROLE:0" ]] || {
  echo "new production database did not pass the empty-target check" >&2
  exit 1
}
unset database_password
printf 'production config backup=%s\n' "$PRESERVE_DIR"
printf 'production PostgreSQL target=%s (loopback only, least-privilege role)\n' "$DATABASE_NAME"
printf 'active V8 service and encryption key preserved\n'
