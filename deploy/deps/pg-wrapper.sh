#!/bin/sh
# Runs a PostgreSQL client tool (pg_dump, pg_restore, psql) inside the
# server-panel-postgres container, so upgrades and rollbacks need no client
# packages on the host. setup.sh installs this file once per tool name.
#
# Connection values arrive the way the Panel's migrator passes them, as libpq
# environment variables; they are forwarded by name and never put in argv.
# pg_restore's input file is a host path, so it is streamed through stdin.
set -eu
tool=$(basename "$0")
container=${PANEL_PG_CONTAINER:-server-panel-postgres}
envs=""
for name in PGHOST PGPORT PGUSER PGPASSWORD PGDATABASE PGSSLMODE PGCONNECT_TIMEOUT PGAPPNAME PGOPTIONS; do
  eval "value=\${$name:-}"
  if [ -n "$value" ]; then envs="$envs -e $name"; fi
done
# Containers share the host network, so 127.0.0.1 is the same server.
if [ "$tool" = "pg_restore" ] && [ "$#" -gt 0 ]; then
  last=$(eval "printf '%s' \"\${$#}\"")
  if [ -f "$last" ]; then
    count=$#
    index=0
    for argument in "$@"; do
      index=$((index + 1))
      if [ "$index" -eq 1 ]; then set --; fi
      if [ "$index" -lt "$count" ]; then set -- "$@" "$argument"; fi
    done
    # shellcheck disable=SC2086
    exec docker exec -i $envs "$container" "$tool" "$@" < "$last"
  fi
fi
# shellcheck disable=SC2086
exec docker exec -i $envs "$container" "$tool" "$@"
