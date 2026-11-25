#!/usr/bin/env bash
# CI: Go vet and tests, the frontend type check (tsc -b, which also checks
# src/), the UI rules and the frontend unit tests. GitHub Actions runs the same
# script (.github/workflows/ci.yml), plus govulncheck, npm audit and the
# PostgreSQL smoke (scripts/pg-smoke.sh). Run from anywhere:
#
#   bash scripts/ci.sh            # everything
#   bash scripts/ci.sh go         # Go only
#   bash scripts/ci.sh frontend   # frontend only
#
# A full local pass writes build/ci-pass with the commit it tested, and the
# release script refuses to build a commit without one (main is "red" until
# CI passes on it).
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
    # The reliability smoke test opens the real client against a fake panel
    # (desktop/tools/smoke); it shows windows, so it runs only when asked.
    if [ "${DESKTOP_SMOKE:-}" = 1 ]; then
      echo "== desktop smoke"
      (cd "$ROOT/desktop" && DESKTOP_CODESIGN=0 bash build.sh && node tools/smoke/smoke.mjs ../build/desktop/ServerPanel.exe --report ../build/smoke-report.json)
    fi
  fi
}

# Tests that run a command as uid 0 skip themselves under a normal user; run
# them again as root (GitHub's runners have passwordless sudo). The root run
# gets its own build cache so the user's cache stays writable.
ROOT_PACKAGES=(./internal/softwarebroker/)
run_go_root() {
  echo "== go test (as root)"
  if [ "$(id -u)" = 0 ]; then
    (cd "$ROOT" && go test -count=1 "${ROOT_PACKAGES[@]}")
  else
    local gobin
    gobin="$(command -v go)"
    (cd "$ROOT" && sudo env "PATH=$PATH" "GOCACHE=${TMPDIR:-/tmp}/go-root-cache" "GOMODCACHE=$(go env GOMODCACHE)" "GOFLAGS=-mod=readonly" "$gobin" test -count=1 "${ROOT_PACKAGES[@]}")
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
  echo "== UI rules"
  node scripts/ui-lint.mjs
  echo "== copy catalog"
  node scripts/i18n-catalog.mjs --check
  echo "== vitest"
  npx vitest run
  echo "== first-load budget"
  rm -rf "$ROOT/build/tmp/budget"
  npx vite build --config vite.config.ts --outDir "$ROOT/build/tmp/budget" --emptyOutDir --logLevel warn
  node scripts/bundle-budget.mjs "$ROOT/build/tmp/budget"
}

case "$PART" in
  go) run_go ;;
  go-root) run_go_root ;;
  frontend) run_frontend ;;
  all) run_go; run_frontend ;;
  *) echo "usage: $0 [all|go|go-root|frontend]" >&2; exit 2 ;;
esac
if [ "$PART" = all ] && [ -z "$(cd "$ROOT" && git status --porcelain -- . ':!web/static' ':!build')" ]; then
  mkdir -p "$ROOT/build"
  (cd "$ROOT" && git rev-parse HEAD) > "$ROOT/build/ci-pass"
fi
echo "CI passed ($PART)"
