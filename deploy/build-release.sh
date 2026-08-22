#!/usr/bin/env bash
# Build one self-consistent Panel/Agent release.  The browser bundle is
# embedded in the Panel binary; the copied web/ and css/ trees are retained for
# development and for upgrade scripts that serve legacy assets.
set -euo pipefail

VERSION=${VERSION:-v7.1.0}
COMMIT=${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || printf 'unknown')}
BUILD_TIME=${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
OUT=${OUT:-build/release-$VERSION}

case "$VERSION" in (*[!A-Za-z0-9._-]*|'') echo "invalid version" >&2; exit 1;; esac
mkdir -p "$OUT"
go run ./cmd/contractgen
SERVER_PANEL_VERSION="$VERSION" SERVER_PANEL_COMMIT="$COMMIT" SERVER_PANEL_BUILD_TIME="$BUILD_TIME" go run ./cmd/manifestgen

LDFLAGS="-X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildVersion=$VERSION -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildCommit=$COMMIT -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildTime=$BUILD_TIME"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server-panel-v4" ./cmd/panel
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server-panel-v4-agent" ./cmd/agent
cp -R web "$OUT/web"
cp -R css "$OUT/css"
sha256sum "$OUT/server-panel-v4" "$OUT/server-panel-v4-agent" > "$OUT/SHA256SUMS"
printf '%s\n' "$VERSION" > "$OUT/VERSION"
printf '{"version":"%s","commit":"%s","buildTime":"%s","contractHash":"%s"}\n' "$VERSION" "$COMMIT" "$BUILD_TIME" "$(go run ./cmd/contractgen >/dev/null; sed -n 's/.*hash:\"\([^\"]*\)\".*/\1/p' web/static/generated/api-contract.js)" > "$OUT/release-manifest.json"
echo "release built at $OUT"
