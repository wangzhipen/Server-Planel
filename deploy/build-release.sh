#!/usr/bin/env bash
# Build one self-consistent V8 Panel/Agent release. The React bundle is
# embedded under web/static/react and copied alongside the binaries.
set -euo pipefail

VERSION=${VERSION:-development}
COMMIT=${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || printf 'unknown')}
BUILD_TIME=${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
OUT=${OUT:-build/release-$VERSION}

case "$VERSION" in (*[!A-Za-z0-9._-]*|'') echo "invalid version" >&2; exit 1;; esac
case "$VERSION" in (development|dev) echo "release VERSION must be explicit (development is not publishable)" >&2; exit 1;; esac
case "$COMMIT" in (''|dev|unknown) echo "release COMMIT must identify the candidate" >&2; exit 1;; esac
[ ! -e "$OUT" ] || { echo "release output already exists: $OUT" >&2; exit 1; }
mkdir -p "$OUT"
OUT_ABS=$(cd "$OUT" && pwd)
go run ./cmd/contractgen
mkdir -p "$OUT/web"
tar -C web --exclude='./static/react' --exclude='./static/react/*' -cf - . | tar -C "$OUT/web" -xf -
mkdir -p "$OUT/web/static"
(cd frontend && npm run typecheck && MSYS_NO_PATHCONV=1 VITE_APP_BASE_PATH=/app/ VITE_ASSET_BASE=/static/react/ npx vite build --outDir "$OUT_ABS/web/static/react" --emptyOutDir)
test -f "$OUT/web/static/react/index.html"
# The Go runtime applies the checked-in PostgreSQL schema at first startup.
# Keep the schema beside the release so a deployed binary never falls back to
# a developer checkout or silently starts without the migration contract.
mkdir -p "$OUT/internal/migration"
cp internal/migration/postgres_schema.sql "$OUT/internal/migration/postgres_schema.sql"
SERVER_PANEL_STATIC_ROOT="$OUT_ABS/web/static" SERVER_PANEL_VERSION="$VERSION" SERVER_PANEL_COMMIT="$COMMIT" SERVER_PANEL_BUILD_TIME="$BUILD_TIME" go run ./cmd/manifestgen
go run ./cmd/contractgate
FRONTEND_HASH=$(sed -n 's/.*"assetHash": *"\([^"]*\)".*/\1/p' "$OUT/web/static/frontend-manifest.json")
CONTRACT_HASH=$(sed -n 's/.*"apiContractHash": *"\([^"]*\)".*/\1/p' "$OUT/web/static/frontend-manifest.json")
FEATURE_HASH=$(sed -n 's/.*"featureManifestHash": *"\([^"]*\)".*/\1/p' "$OUT/web/static/frontend-manifest.json")
[ -n "$FRONTEND_HASH" ] && [ -n "$CONTRACT_HASH" ] && [ -n "$FEATURE_HASH" ] || { echo "frontend manifest is incomplete" >&2; exit 1; }
SCHEMA_VERSION=${SCHEMA_VERSION:-18}

LDFLAGS="-X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildVersion=$VERSION -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildCommit=$COMMIT -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildTime=$BUILD_TIME"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server-panel" ./cmd/panel
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server-panel-agent" ./cmd/agent
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$OUT/server-panel-migrate" ./cmd/panel-migrate
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$OUT/server-panel-admin" ./cmd/panel-admin
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$OUT/server-panelctl" ./cmd/panelctl
sha256sum "$OUT/server-panel" "$OUT/server-panel-agent" "$OUT/server-panel-migrate" "$OUT/server-panel-admin" "$OUT/server-panelctl" > "$OUT/SHA256SUMS"
printf '%s\n' "$VERSION" > "$OUT/VERSION"
printf '{"version":"%s","commit":"%s","buildTime":"%s","binaryHash":"%s","frontendHash":"%s","contractHash":"%s","featureManifestHash":"%s","schemaVersion":%s,"agentProtocol":"v8"}\n' "$VERSION" "$COMMIT" "$BUILD_TIME" "$(sha256sum "$OUT/server-panel" | awk '{print $1}')" "$FRONTEND_HASH" "$CONTRACT_HASH" "$FEATURE_HASH" "$SCHEMA_VERSION" > "$OUT/release-manifest.json"
go run ./cmd/releasegate -root "$OUT"
echo "release built at $OUT"
