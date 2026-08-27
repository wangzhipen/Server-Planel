#!/usr/bin/env bash
# Build one self-consistent Panel/Agent release.  The browser bundle is
# embedded in the Panel binary; the copied web/ and css/ trees are retained for
# development and for upgrade scripts that serve legacy assets. The React
# release bundle is embedded under web/static/react while legacy routes remain.
set -euo pipefail

VERSION=${VERSION:-v7.2.1}
COMMIT=${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || printf 'unknown')}
BUILD_TIME=${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
OUT=${OUT:-build/release-$VERSION}

case "$VERSION" in (*[!A-Za-z0-9._-]*|'') echo "invalid version" >&2; exit 1;; esac
mkdir -p "$OUT"
go run ./cmd/contractgen
(cd frontend && VITE_APP_BASE_PATH=/app/ VITE_ASSET_BASE=/static/react/ npm run build)
test -f frontend/dist/index.html
mkdir -p web/static/react
cp -R frontend/dist/. web/static/react/
SERVER_PANEL_VERSION="$VERSION" SERVER_PANEL_COMMIT="$COMMIT" SERVER_PANEL_BUILD_TIME="$BUILD_TIME" go run ./cmd/manifestgen
FRONTEND_HASH=$(sed -n 's/.*"assetHash": *"\([^"]*\)".*/\1/p' web/static/frontend-manifest.json)
CONTRACT_HASH=$(sed -n 's/.*"apiContractHash": *"\([^"]*\)".*/\1/p' web/static/frontend-manifest.json)
FEATURE_HASH=$(sed -n 's/.*"featureManifestHash": *"\([^"]*\)".*/\1/p' web/static/frontend-manifest.json)
[ -n "$FRONTEND_HASH" ] && [ -n "$CONTRACT_HASH" ] && [ -n "$FEATURE_HASH" ] || { echo "frontend manifest is incomplete" >&2; exit 1; }
SCHEMA_VERSION=${SCHEMA_VERSION:-10}

LDFLAGS="-X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildVersion=$VERSION -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildCommit=$COMMIT -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildTime=$BUILD_TIME"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server-panel-v4" ./cmd/panel
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server-panel-v4-agent" ./cmd/agent
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$OUT/server-panelctl" ./cmd/panelctl
cp -R web "$OUT/web"
cp -R css "$OUT/css"
sha256sum "$OUT/server-panel-v4" "$OUT/server-panel-v4-agent" "$OUT/server-panelctl" > "$OUT/SHA256SUMS"
printf '%s\n' "$VERSION" > "$OUT/VERSION"
printf '{"version":"%s","commit":"%s","buildTime":"%s","binaryHash":"%s","frontendHash":"%s","contractHash":"%s","featureManifestHash":"%s","schemaVersion":%s,"agentProtocol":"v4"}\n' "$VERSION" "$COMMIT" "$BUILD_TIME" "$(sha256sum "$OUT/server-panel-v4" | awk '{print $1}')" "$FRONTEND_HASH" "$CONTRACT_HASH" "$FEATURE_HASH" "$SCHEMA_VERSION" > "$OUT/release-manifest.json"
echo "release built at $OUT"
