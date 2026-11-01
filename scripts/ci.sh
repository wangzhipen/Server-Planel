#!/usr/bin/env bash
# Minimal CI: Go vet and tests, the frontend type check (tsc -b, which also
# checks src/) and the frontend unit tests. Run from anywhere:
#
#   bash scripts/ci.sh            # everything
#   bash scripts/ci.sh go         # Go only
#   bash scripts/ci.sh frontend   # frontend only
#
# The embedded React bundle (web/static/react) is rebuilt and its manifest
# checked by deploy/build-release.sh, so the test comparing the checked-in
# bundle with the manifest is skipped here.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PART="${1:-all}"
SKIP='^TestEmbeddedStaticAssetsAreServedByPanel$'

run_go() {
  echo "== go vet"
  (cd "$ROOT" && go vet ./...)
  echo "== go test"
  (cd "$ROOT" && go test -count=1 -skip "$SKIP" ./...)
  # The Windows client is its own module, and only builds on Windows.
  if [ "${OS:-}" = "Windows_NT" ]; then
    echo "== go test (desktop)"
    (cd "$ROOT/desktop" && go test -count=1 .)
  fi
}

run_frontend() {
  cd "$ROOT/frontend"
  if [ ! -d node_modules ] || [ "${CI:-}" = "true" ]; then
    echo "== npm ci"
    npm ci --no-audit --no-fund
  fi
  echo "== tsc -b"
  npx tsc -b --pretty false
  echo "== vitest"
  npx vitest run
}

case "$PART" in
  go) run_go ;;
  frontend) run_frontend ;;
  all) run_go; run_frontend ;;
  *) echo "usage: $0 [all|go|frontend]" >&2; exit 2 ;;
esac
echo "CI passed ($PART)"
