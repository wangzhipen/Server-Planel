#!/usr/bin/env bash
# CI: Go vet and tests, the frontend type check (tsc -b, which also checks
# src/), the UI rules and the frontend unit tests. GitHub Actions runs the same
# script (.github/workflows/ci.yml), plus govulncheck, npm audit and the
# PostgreSQL smoke (scripts/pg-smoke.sh). Run from anywhere:
#
#   bash scripts/ci.sh            # everything that changed (see below)
#   FULL=1 bash scripts/ci.sh     # everything, no test cache
#   bash scripts/ci.sh go         # Go only
#   bash scripts/ci.sh frontend   # frontend only
#
# A local `all` run puts Go, the desktop client and the frontend side by side
# (their output is printed one part after another). It runs only the parts
# that changed since the last commit CI passed on (build/ci-pass), and the Go
# tests use Go's test cache, so unchanged packages are not run again. FULL=1,
# GitHub Actions (CI=true) and a pass base that is not an ancestor of HEAD run
# everything with -count=1.
#
# A passing `all` run writes build/ci-pass with the commit it tested, and the
# release script refuses to build a commit without one (main is "red" until
# CI passes on it).
#
# The embedded React bundle (web/static/react) is build output and not in git.
# The Go tests that need the real bundle skip without it; GitHub Actions builds
# it first with scripts/build-bundle.sh, and so can you to run them locally.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PART="${1:-all}"

FULL_RUN=""
if [ "${FULL:-}" = 1 ] || [ "${CI:-}" = "true" ]; then FULL_RUN=1; fi
# -count=1 turns the test cache off: always in a full run.
COUNT=(); [ -n "$FULL_RUN" ] && COUNT=(-count=1)

run_go() {
  echo "== go vet"
  (cd "$ROOT" && go vet ./...)
  echo "== go test"
  (cd "$ROOT" && go test "${COUNT[@]}" ./...)
}

# The Windows client is its own module, and only builds on Windows.
run_desktop() {
  [ "${OS:-}" = "Windows_NT" ] || return 0
  echo "== go test (desktop)"
  # Win32 and COM hand out pointers as integers, which unsafeptr always reports.
  (cd "$ROOT/desktop" && go vet -unsafeptr=false . && go test "${COUNT[@]}" .)
  # The reliability smoke test opens the real client against a fake panel
  # (desktop/tools/smoke); it shows windows, so it runs only when asked.
  if [ "${DESKTOP_SMOKE:-}" = 1 ]; then
    echo "== desktop smoke"
    (cd "$ROOT/desktop" && DESKTOP_CODESIGN=0 bash build.sh && node tools/smoke/smoke.mjs ../build/desktop/ServerPanel.exe --report ../build/smoke-report.json)
  fi
}

# Tests that run a command as uid 0 skip themselves under a normal user; run
# them again as root (GitHub's runners have passwordless sudo). The root run
# gets its own build cache so the user's cache stays writable.
ROOT_PACKAGES=(./internal/softwarebroker/ ./internal/rootterm/)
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

# changed PATHSPEC...: whether anything under the pathspecs changed since the
# last passing commit (committed or not). Always true in a full run.
BASE=""
if [ -z "$FULL_RUN" ] && [ -f "$ROOT/build/ci-pass" ]; then
  BASE=$(cat "$ROOT/build/ci-pass")
  (cd "$ROOT" && git merge-base --is-ancestor "$BASE" HEAD 2>/dev/null) || BASE=""
fi
changed() {
  [ -n "$BASE" ] || return 0
  (cd "$ROOT" && { git diff --name-only "$BASE" -- "$@"; git status --porcelain --untracked-files=all -- "$@"; }) | grep -q .
}

# run_parts NAME...: the parts side by side, each into its own log, printed in
# order once they end. Fails if any part failed.
run_parts() {
  local dir="$ROOT/build/tmp/ci" name pids=() rc=0 i=0
  rm -rf "$dir"; mkdir -p "$dir"
  for name in "$@"; do
    ( set -e; t=$SECONDS; "run_$name"; echo "== $name: $((SECONDS - t))s" ) > "$dir/$name.log" 2>&1 &
    pids+=($!)
  done
  for name in "$@"; do
    local st=0
    wait "${pids[$i]}" || st=$?
    i=$((i + 1))
    cat "$dir/$name.log"
    if [ "$st" -ne 0 ]; then echo "!! $name failed (exit $st)"; rc=1; fi
  done
  return $rc
}

T0=$SECONDS
case "$PART" in
  go) run_go ;;
  desktop) run_desktop ;;
  go-root) run_go_root ;;
  frontend) run_frontend ;;
  all)
    parts=()
    # Go code reads contracts, docs/manual and the embedded assets as well,
    # so only a change limited to the desktop client or the frontend skips it.
    if changed . ':!desktop' ':!frontend'; then parts+=(go); else echo "== go: unchanged since ${BASE:0:8}, skipped"; fi
    if changed desktop; then parts+=(desktop); else echo "== desktop: unchanged since ${BASE:0:8}, skipped"; fi
    if changed frontend contracts docs/manual; then parts+=(frontend); else echo "== frontend: unchanged since ${BASE:0:8}, skipped"; fi
    [ ${#parts[@]} -eq 0 ] || run_parts "${parts[@]}"
    ;;
  *) echo "usage: $0 [all|go|desktop|go-root|frontend]" >&2; exit 2 ;;
esac
if [ "$PART" = all ] && [ -z "$(cd "$ROOT" && git status --porcelain -- . ':!web/static' ':!build')" ]; then
  mkdir -p "$ROOT/build"
  (cd "$ROOT" && git rev-parse HEAD) > "$ROOT/build/ci-pass"
fi
echo "CI passed ($PART${FULL_RUN:+, full}) in $((SECONDS - T0))s"
