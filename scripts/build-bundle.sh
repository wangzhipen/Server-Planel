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
VITE_APP_BASE_PATH=/app/ VITE_ASSET_BASE=/static/react/ npx vite build --outDir "$ROOT/web/static/react" --emptyOutDir --logLevel warn
test -f "$ROOT/web/static/react/index.html"
cd "$ROOT"
go run ./cmd/manifestgen
echo "React bundle built at web/static/react"
