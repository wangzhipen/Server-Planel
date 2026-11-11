#!/usr/bin/env bash
# PostgreSQL smoke test: run the real panel against a real, disposable
# PostgreSQL database and call every GET endpoint of the API contract that
# needs no path parameter. Any 5xx, a failed sign-in, or a panic in the panel
# log fails the run. Tests elsewhere use SQLite, so this is what catches SQL
# that only PostgreSQL rejects.
#
#   PANEL_DATABASE_URL=postgres://panel:...@127.0.0.1:5432/panel bash scripts/pg-smoke.sh
#
# The database must be empty or hold only this schema; the script applies
# internal/migration/postgres_schema.sql with psql when the tables are missing.
# Its role must not be a superuser (the panel refuses one). Nothing secret is
# printed: the admin password and encryption key are random and stay in
# variables.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
: "${PANEL_DATABASE_URL:?set PANEL_DATABASE_URL to a disposable PostgreSQL database}"
PORT="${SMOKE_PORT:-18084}"
WORK="$(mktemp -d)"
PANEL_PID=""
cleanup() {
  if [ -n "$PANEL_PID" ]; then kill "$PANEL_PID" 2>/dev/null || true; wait "$PANEL_PID" 2>/dev/null || true; fi
  rm -rf "$WORK"
}
trap cleanup EXIT
cd "$ROOT"

if [ "${SMOKE_SCHEMA_APPLIED:-}" = 1 ]; then
  echo "== schema applied beforehand"
elif ! psql "$PANEL_DATABASE_URL" -tAc "SELECT 1 FROM information_schema.tables WHERE table_name = 'users'" | grep -q 1; then
  echo "== applying the schema"
  psql "$PANEL_DATABASE_URL" -v ON_ERROR_STOP=1 -q -f internal/migration/postgres_schema.sql >/dev/null
fi

echo "== PostgreSQL integration tests"
go test -count=1 -run Postgres ./internal/ai/

echo "== building"
go build -o "$WORK/panel" ./cmd/panel
go build -o "$WORK/panel-admin" ./cmd/panel-admin

PASSWORD="$(head -c 24 /dev/urandom | base64 | tr -d '/+=')A1!"
KEY="$(head -c 32 /dev/urandom | base64)"
export PANEL_DATABASE_ALLOW_REMOTE=true
USERNAME="smoke$(date +%s)"
PANEL_ADMIN_USER="$USERNAME" PANEL_ADMIN_PASSWORD="$PASSWORD" "$WORK/panel-admin" >/dev/null

echo "== starting the panel"
mkdir -p "$WORK/data"
PANEL_DATA_DIR="$WORK/data" PANEL_V4_BIND="127.0.0.1:$PORT" PANEL_CREDENTIAL_ENCRYPTION_KEY="$KEY" \
  "$WORK/panel" >"$WORK/panel.log" 2>&1 &
PANEL_PID=$!
BASE="http://127.0.0.1:$PORT"
for _ in $(seq 1 60); do
  if curl -fsS --noproxy '*' "$BASE/health" >/dev/null 2>&1; then break; fi
  if ! kill -0 "$PANEL_PID" 2>/dev/null; then echo "the panel exited during startup:" >&2; tail -40 "$WORK/panel.log" >&2; exit 1; fi
  sleep 1
done
curl -fsS --noproxy '*' "$BASE/health" >/dev/null || { echo "the panel never became ready" >&2; tail -40 "$WORK/panel.log" >&2; exit 1; }

echo "== signing in"
JAR="$WORK/cookies"
status=$(curl -sS --noproxy '*' -o /dev/null -w '%{http_code}' -c "$JAR" -b "$JAR" \
  --data-urlencode "username=$USERNAME" --data-urlencode "password=$PASSWORD" "$BASE/login")
case "$status" in 2*|3*) ;; *) echo "sign-in failed with HTTP $status" >&2; exit 1 ;; esac
grep -q . "$JAR" || { echo "sign-in set no session cookie" >&2; exit 1; }

echo "== calling GET endpoints"
paths=$(awk '/method: GET/{get=1; next} get && /path:/{print $2; get=0} /method:/{get=0}' contracts/*.yaml | grep -v '[{]' | sort -u)
total=0; failed=0
for path in $paths; do
  total=$((total + 1))
  code=$(curl -sS --noproxy '*' -o "$WORK/body" -w '%{http_code}' -b "$JAR" --max-time 30 "$BASE$path" || echo 000)
  case "$code" in
    # 503 is a feature switched off or not set up on a bare panel (log
    # analysis, the VM lab); it is listed, not failed.
    503) echo "off  $code $path: $(head -c 120 "$WORK/body" | tr '\n' ' ')" ;;
    5*|000) failed=$((failed + 1)); echo "FAIL $code $path: $(head -c 300 "$WORK/body" | tr '\n' ' ')" ;;
  esac
done
echo "$total endpoints, $failed failed"

if grep -q "panic:" "$WORK/panel.log"; then
  echo "the panel log has a panic:" >&2
  grep -A 20 "panic:" "$WORK/panel.log" | head -40 >&2
  exit 1
fi
if grep -qiE 'SQLSTATE|syntax error at or near' "$WORK/panel.log"; then
  echo "PostgreSQL errors in the panel log:" >&2
  grep -iE 'SQLSTATE|syntax error at or near' "$WORK/panel.log" | sort | uniq -c | sort -rn | head -20 >&2
  failed=$((failed + 1))
fi
[ "$failed" -eq 0 ] || exit 1

# Startup must survive bad data (delivery plan 1.8): break every stored
# setting and add a host with odd values, restart, and the panel must still
# come up and show the sign-in page. A missing setting falls back to its
# default; nothing in the data may stop the process.
echo "== restarting on broken data"
kill "$PANEL_PID" 2>/dev/null || true
wait "$PANEL_PID" 2>/dev/null || true
PANEL_PID=""
go run ./scripts/pgexec \
  "UPDATE settings SET value = '{broken json' || key" \
  "INSERT INTO settings (key, value, updated_at) VALUES ('security.policy', 'null', now()), ('login.page', '[]', now()), ('notification.channels', '{\"x\":', now()) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value"
cp "$WORK/panel.log" "$WORK/panel-first.log"
PANEL_DATA_DIR="$WORK/data" PANEL_V4_BIND="127.0.0.1:$PORT" PANEL_CREDENTIAL_ENCRYPTION_KEY="$KEY" \
  "$WORK/panel" >"$WORK/panel.log" 2>&1 &
PANEL_PID=$!
up=""
for _ in $(seq 1 60); do
  if curl -fsS --noproxy '*' "$BASE/health" >/dev/null 2>&1; then up=1; break; fi
  if ! kill -0 "$PANEL_PID" 2>/dev/null; then break; fi
  sleep 1
done
[ -n "$up" ] || { echo "the panel did not start on broken settings:" >&2; tail -40 "$WORK/panel.log" >&2; exit 1; }
code=$(curl -sS --noproxy '*' -o /dev/null -w '%{http_code}' "$BASE/login")
[ "$code" = 200 ] || { echo "the sign-in page answered $code on broken settings" >&2; exit 1; }
if grep -q "panic:" "$WORK/panel.log"; then
  echo "the panel panicked on broken settings:" >&2
  grep -A 20 "panic:" "$WORK/panel.log" | head -40 >&2
  exit 1
fi
echo "started on broken settings; sign-in page 200"

# A configuration mistake must stop the panel with a clear message instead.
echo "== missing configuration"
kill "$PANEL_PID" 2>/dev/null || true
wait "$PANEL_PID" 2>/dev/null || true
PANEL_PID=""
if PANEL_DATA_DIR="$WORK/data" PANEL_V4_BIND="127.0.0.1:$PORT" PANEL_CREDENTIAL_ENCRYPTION_KEY="not-a-key" \
  "$WORK/panel" >"$WORK/panel-bad-key.log" 2>&1; then
  echo "the panel started with an invalid encryption key" >&2
  exit 1
fi
grep -q "PANEL_CREDENTIAL_ENCRYPTION_KEY must be" "$WORK/panel-bad-key.log" || { echo "an invalid key gave no clear message:" >&2; tail -5 "$WORK/panel-bad-key.log" >&2; exit 1; }
echo "an invalid encryption key stops the panel with a clear message"
echo "PostgreSQL smoke passed"
