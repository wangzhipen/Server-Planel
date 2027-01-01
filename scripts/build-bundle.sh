#!/usr/bin/env bash
# Builds the React bundle into web/static/react, the way the release build
# (deploy/build-release.sh) does, and refreshes the frontend manifests so the
# panel and the Go tests that embed web/static see a consistent bundle.
#
# web/static/react is build output and is not in git. Run this before
# `go test` when you want the tests that need the real bundle to run (they
# skip without it), or before `go run ./cmd/panel` to serve the UI from a
# development binary:
#
#   bash scripts/build-bundle.sh
#
# The manifest step rewrites web/static/frontend-manifest.json with the hash
# of the bundle you built; do not commit that change.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT/frontend"
if [ ! -d node_modules ] || [ "${CI:-}" = "true" ]; then
  npm ci --no-audit --no-fund
fi
out_dir="$ROOT/web/static/react"
# Git Bash can turn URL paths into Windows paths when it starts Node.
# Convert only the filesystem destination, as in deploy/build-release.sh.
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) out_dir=$(cygpath -am "$out_dir") ;;
esac
MSYS_NO_PATHCONV=1 MSYS2_ENV_CONV_EXCL='VITE_APP_BASE_PATH;VITE_ASSET_BASE' VITE_APP_BASE_PATH=/app/ VITE_ASSET_BASE=/static/react/ npx vite build --outDir "$out_dir" --emptyOutDir --logLevel warn
test -f "$ROOT/web/static/react/index.html"
grep -q 'src="/static/react/' "$ROOT/web/static/react/index.html" || { echo "unexpected React asset base" >&2; exit 1; }
cd "$ROOT"
go run ./cmd/manifestgen
echo "React bundle built at web/static/react"
