#!/usr/bin/env bash
# PostgreSQL smoke test: run the real panel against a real, disposable
# PostgreSQL database and call every endpoint of the API contract:
# - every GET (path parameters filled with an id that does not exist);
# - every PUT, PATCH, DELETE and POST that takes a path parameter, with an id
#   that does not exist and an empty JSON body, which must be refused (4xx).
#   Writes without a path parameter are left out: on a real panel some of
#   them act at once (restart, sign out, upgrade).
# Any 5xx (a 503 only when it is not a switched-off feature), a failed
# sign-in, or a panic in the panel log fails the run. Tests elsewhere use
# SQLite, so this is what catches SQL that only PostgreSQL rejects.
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
  # Keep the panel's log for a look after a failure (CI uploads it).
  mkdir -p "$ROOT/build" && cat "$WORK"/panel-first.log "$WORK"/panel.log > "$ROOT/build/pg-smoke-panel.log" 2>/dev/null || true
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
# The rate limit is raised for this run only: the endpoint sweep and the
# authorization matrix below send a few thousand calls in a minute.
PANEL_V8_API_RATE_LIMIT=10000 PANEL_DATA_DIR="$WORK/data" PANEL_V4_BIND="127.0.0.1:$PORT" PANEL_CREDENTIAL_ENCRYPTION_KEY="$KEY" \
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

# "METHOD path" for every operation in the contracts.
routes() {
  awk '/^[[:space:]]*method: [A-Z]+/{method=$2; next} method && /^[[:space:]]*path: /{print method, $2; method=""}' contracts/*.yaml | sort -u
}
MISSING_ID="${SMOKE_MISSING_ID:-smoke-missing-0}"
total=0; failed=0; off=0
call() { # method path [body]
  local method=$1 path=$2 url
  url="$BASE$(printf '%s' "$path" | sed -E "s/[{][^}]+[}]/$MISSING_ID/g")"
  if [ "$method" = GET ]; then
    curl -sS --noproxy '*' -o "$WORK/body" -w '%{http_code}' -b "$JAR" --max-time 30 "$url" || echo 000
  else
    curl -sS --noproxy '*' -o "$WORK/body" -w '%{http_code}' -b "$JAR" --max-time 30 -X "$method" \
      -H 'Content-Type: application/json' -H "Origin: $BASE" --data '{}' "$url" || echo 000
  fi
}
# The error codes a bare panel answers with when a feature is switched off or
# not set up: the VM lab without KVM, AI without a provider. Add a code here
# only for a feature that is off by design on a fresh panel.
OFF_CODES="${SMOKE_OFF_CODES:-vmlab_off AI_PROVIDER_UNAVAILABLE}"
switched_off() { # reads the last answer's "code"
  local code
  code=$(sed -nE 's/.*"code"[[:space:]]*:[[:space:]]*"([^"]*)".*/\1/p' "$WORK/body" | head -n 1)
  [ -n "$code" ] && case " $OFF_CODES " in *" $code "*) return 0 ;; esac
  return 1
}
echo "== calling every GET endpoint"
while read -r method path; do
  total=$((total + 1))
  code=$(call GET "$path")
  case "$code" in
    # A 503 passes only when the answer says a feature is switched off or not
    # set up on a bare panel (see switched_off); any other 503 is a failure.
    503) if switched_off; then off=$((off + 1)); echo "off  $code GET $path: $(head -c 120 "$WORK/body" | tr '\n' ' ')"; else failed=$((failed + 1)); echo "FAIL $code GET $path: a 503 that is not a switched-off feature: $(head -c 300 "$WORK/body" | tr '\n' ' ')"; fi ;;
    5*|000) failed=$((failed + 1)); echo "FAIL $code GET $path: $(head -c 300 "$WORK/body" | tr '\n' ' ')" ;;
  esac
done < <(routes | awk '$1 == "GET"')
echo "GET: $total endpoints, $failed failed, $off switched off"

echo "== writes to an id that does not exist"
# 2xx is fine where repeating the write changes nothing: a DELETE of what is
# already gone, rejecting an AI action that is not waiting, and checking the
# audit chain of a host (chains outlive deleted hosts).
idempotent() {
  case "$1 $2" in
    "DELETE "*|"POST /api/v8/ai/actions/{actionToken}/reject"|"POST /api/v8/hosts/{hostId}/log-audit/verify") return 0 ;;
  esac
  return 1
}
writes=0
while read -r method path; do
  total=$((total + 1)); writes=$((writes + 1))
  code=$(call "$method" "$path")
  case "$code" in
    4*) ;;
    2*) idempotent "$method" "$path" || { failed=$((failed + 1)); echo "FAIL $code $method $path: a write to a missing id succeeded: $(head -c 200 "$WORK/body" | tr '\n' ' ')"; } ;;
    503) if switched_off; then off=$((off + 1)); echo "off  $code $method $path: $(head -c 120 "$WORK/body" | tr '\n' ' ')"; else failed=$((failed + 1)); echo "FAIL $code $method $path: a 503 that is not a switched-off feature: $(head -c 300 "$WORK/body" | tr '\n' ' ')"; fi ;;
    *) failed=$((failed + 1)); echo "FAIL $code $method $path: $(head -c 300 "$WORK/body" | tr '\n' ' ')" ;;
  esac
done < <(routes | awk '$1 != "GET" && $2 ~ /[{]/')
echo "writes: $writes endpoints"
echo "$total of $(routes | wc -l) contract endpoints called, $failed failed, $off switched off"

# Authorization matrix: every contract route for each role (member without a
# grant, read-only, auditor, member with view / operate on a host), records
# of one member asked for by another, hidden hosts named in request bodies,
# and canary names that must not show up in other accounts' answers. See
# cmd/panel-authz-matrix; reviewed deviations are in its exceptions.txt.
echo "== authorization matrix"
mkdir -p build
if ! PANEL_AUTHZ_BASE_URL="$BASE" PANEL_AUTHZ_USER="$USERNAME" PANEL_AUTHZ_PASSWORD="$PASSWORD" \
  go run ./cmd/panel-authz-matrix -report build/authz-matrix.json; then
  failed=$((failed + 1))
fi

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

# Browser smoke (CI sets BROWSER_ACCEPTANCE=1 after building the web app into
# web/static/react): sign in through the real page and open the main pages at
# desktop and phone width; see acceptance/browser/ci-smoke.mjs.
if [ "${BROWSER_ACCEPTANCE:-}" = 1 ]; then
  echo "== browser smoke"
  PANEL_BASE_URL="$BASE" PANEL_USER="$USERNAME" PANEL_PASSWORD="$PASSWORD" \
    node acceptance/browser/ci-smoke.mjs --output build/browser-ci
fi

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
