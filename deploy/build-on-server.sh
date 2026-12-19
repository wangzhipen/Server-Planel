#!/usr/bin/env bash
# build-on-server.sh - build the panel from this source tree on the server it
# will run on, into .build/release (the layout deploy/install.sh and
# deploy/upgrade.sh take). Called by install.sh; needs no Go or Node on the
# host: pinned toolchains are downloaded into .build and checked by SHA-256.
#
#   MIRROR=cn|global   where to download from (default global)
#   KEEP_BUILD=1       keep the toolchains and caches for the next build
#
# Progress lines ("## ...") go to file descriptor 3 when it is open.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
MIRROR=${MIRROR:-global}
WORK="$ROOT/.build"
OUT="$WORK/release"
GO_SHA256=625e6b3f7170876645a980a9c5813c1bba8b3182ba2d06f002b8dcbb599b9f1f
NODE_VERSION=v24.16.0
NODE_SHA256=2faf6a387e9b62b888e21c54f01249fb27537ffecf1842f29f4c919d0a59a0ff

if { : >&3; } 2>/dev/null; then :; else exec 3>&1; fi
note() { printf '## %s\n' "$*"; printf '%s\n' "$*" >&3; }
die() { printf 'build failed: %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)-$(uname -m)" = Linux-x86_64 ] || die "only Linux x86_64 is supported"
GO_VERSION=$(sed -n 's/^go \([0-9.]*\)\r\{0,1\}$/\1/p' go.mod)
[ "$GO_VERSION" = 1.26.12 ] || die "go.mod asks for Go $GO_VERSION but the pinned checksum is for 1.26.12"

# --- what is being built ----------------------------------------------------
PRODUCT_VERSION=$(tr -d ' \r\n' < VERSION)
COMMIT=$(sed -n 's/^commit=\([0-9a-f]\{40\}\).*/\1/p' deploy/SOURCE)
if [ -z "$COMMIT" ] && command -v git >/dev/null 2>&1; then COMMIT=$(git rev-parse HEAD 2>/dev/null || true); fi
# A tree with no commit recorded is identified by its contents.
if [ -z "$COMMIT" ]; then
  COMMIT=$(find cmd internal contracts frontend/src web/static/generated go.mod go.sum -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -c1-40)
fi
NUMBER=$(sed -n 's/^ *"release": *\([0-9][0-9]*\).*/\1/p' internal/changelog/changelog.json | head -n 1)
VERSION="v${PRODUCT_VERSION%%[-+]*}-$(printf '%.8s' "$COMMIT")-r${NUMBER:-0}"
BUILD_TIME=$(date -u +%Y-%m-%dT%H:%M:%SZ)
case "$VERSION" in (*[!A-Za-z0-9._-]*) die "unusable version $VERSION" ;; esac

if [ -f "$OUT/release-manifest.json" ] && [ "$(cat "$OUT/VERSION" 2>/dev/null)" = "$VERSION" ] && (cd "$OUT" && sha256sum --quiet -c SHA256SUMS >/dev/null 2>&1); then
  note "already built: $VERSION"
  exit 0
fi
install -d -m 755 "$WORK" "$WORK/download"
# The source's go tool must not pick up .build as packages (a leading dot
# keeps it out of ./...) and everything it caches stays inside .build.
export GOROOT="$WORK/go" GOPATH="$WORK/gopath" GOCACHE="$WORK/gocache" GOTMPDIR="$WORK/tmp" GOTOOLCHAIN=local GOENV=off CGO_ENABLED=0
unset GOOS GOARCH GOROOT_FINAL
export npm_config_cache="$WORK/npm-cache" TMPDIR="$WORK/tmp"
install -d -m 755 "$WORK/tmp"

# fetch FILE SHA256 URL... downloads the first address that gives the file.
fetch() {
  local file=$1 sum=$2 url
  shift 2
  if [ -f "$file" ] && printf '%s  %s\n' "$sum" "$file" | sha256sum -c --status; then return 0; fi
  for url in "$@"; do
    echo "download: $url"
    rm -f "$file"
    if curl -fL --connect-timeout 15 --speed-limit 10240 --speed-time 30 --retry 2 -sS -o "$file" "$url" && printf '%s  %s\n' "$sum" "$file" | sha256sum -c --status; then return 0; fi
    echo "not usable: $url"
  done
  rm -f "$file"
  return 1
}

go_urls="https://dl.google.com/go/go$GO_VERSION.linux-amd64.tar.gz https://mirrors.aliyun.com/golang/go$GO_VERSION.linux-amd64.tar.gz https://golang.google.cn/dl/go$GO_VERSION.linux-amd64.tar.gz"
node_urls="https://nodejs.org/dist/$NODE_VERSION/node-$NODE_VERSION-linux-x64.tar.gz https://npmmirror.com/mirrors/node/$NODE_VERSION/node-$NODE_VERSION-linux-x64.tar.gz"
export GOPROXY="https://proxy.golang.org|https://goproxy.cn|direct"
npm_registry=https://registry.npmjs.org
if [ "$MIRROR" = cn ]; then
  go_urls="https://mirrors.aliyun.com/golang/go$GO_VERSION.linux-amd64.tar.gz https://golang.google.cn/dl/go$GO_VERSION.linux-amd64.tar.gz https://dl.google.com/go/go$GO_VERSION.linux-amd64.tar.gz"
  node_urls="https://npmmirror.com/mirrors/node/$NODE_VERSION/node-$NODE_VERSION-linux-x64.tar.gz https://nodejs.org/dist/$NODE_VERSION/node-$NODE_VERSION-linux-x64.tar.gz"
  export GOPROXY="https://goproxy.cn|https://mirrors.aliyun.com/goproxy/|direct"
  npm_registry=https://registry.npmmirror.com
fi

# One compile job per 900 MB of memory and swap, at most one per core.
memory=$(awk '/^(MemAvailable|SwapFree):/ {sum += $2} END {print int(sum / 1024)}' /proc/meminfo)
jobs=$((memory / 900)); cores=$(nproc 2>/dev/null || echo 1)
[ "$jobs" -gt "$cores" ] && jobs=$cores
[ "$jobs" -lt 1 ] && jobs=1
export GOFLAGS="-mod=readonly -p=$jobs"
[ "$memory" -lt 3000 ] && export GOGC=50
echo "building $VERSION with $jobs job(s); $memory MB of memory and swap available"

if [ ! -x "$WORK/go/bin/go" ] || [ "$("$WORK/go/bin/go" env GOVERSION 2>/dev/null)" != "go$GO_VERSION" ]; then
  note "Go $GO_VERSION"
  # shellcheck disable=SC2086
  fetch "$WORK/download/go.tar.gz" "$GO_SHA256" $go_urls || die "cannot download Go $GO_VERSION"
  rm -rf "$WORK/go"
  tar -C "$WORK" -xzf "$WORK/download/go.tar.gz"
  rm -f "$WORK/download/go.tar.gz"
fi
export PATH="$WORK/go/bin:$PATH"

# --- frontend ---------------------------------------------------------------
# A source package (scripts/package-source.sh) carries the built interface;
# a plain checkout does not, and it is built here with Node.
if [ ! -f web/static/react/index.html ]; then
  note "Node.js ${NODE_VERSION#v}"
  if [ ! -x "$WORK/node/bin/node" ]; then
    # shellcheck disable=SC2086
    fetch "$WORK/download/node.tar.gz" "$NODE_SHA256" $node_urls || die "cannot download Node.js $NODE_VERSION"
    rm -rf "$WORK/node" "$WORK/node-$NODE_VERSION-linux-x64"
    tar -C "$WORK" -xzf "$WORK/download/node.tar.gz"
    mv "$WORK/node-$NODE_VERSION-linux-x64" "$WORK/node"
    rm -f "$WORK/download/node.tar.gz"
  fi
  (
    export PATH="$WORK/node/bin:$PATH" NODE_OPTIONS=--max-old-space-size=2048
    note "npm packages"
    cd frontend
    npm ci --no-audit --no-fund --registry="$npm_registry"
    note "web interface"
    rm -rf "$WORK/react"
    VITE_APP_BASE_PATH=/app/ VITE_ASSET_BASE=/static/react/ npx vite build --outDir "$WORK/react" --emptyOutDir --logLevel warn
  )
  test -f "$WORK/react/index.html" || die "the web interface was not built"
  # Moved in one go, so an interrupted build never looks finished.
  rm -rf web/static/react
  mv "$WORK/react" web/static/react
fi

# --- binaries ---------------------------------------------------------------
note "Go modules"
go mod download || die "cannot download the Go modules"
SERVER_PANEL_VERSION="$VERSION" SERVER_PANEL_COMMIT="$COMMIT" SERVER_PANEL_BUILD_TIME="$BUILD_TIME" go run ./cmd/manifestgen
SCHEMA_VERSION=$(go run ./cmd/releasegate -print-schema-version)
FINGERPRINT=$(go run ./cmd/agentfp)
[ -n "$SCHEMA_VERSION" ] && [ -n "$FINGERPRINT" ] || die "the source tree is incomplete"

rm -rf "$OUT"
install -d -m 755 "$OUT" "$OUT/web" "$OUT/internal/migration"
P=github.com/dapenginfo/server-panel-v4/internal
LDFLAGS="-s -w -X $P/runtimecontract.BuildVersion=$VERSION -X $P/runtimecontract.BuildCommit=$COMMIT -X $P/runtimecontract.BuildTime=$BUILD_TIME -X $P/runtimecontract.ProductVersion=$PRODUCT_VERSION -X $P/componentidentity.Commit=$COMMIT -X $P/runtimecontract.AgentFingerprint=$FINGERPRINT"
build() { # OS ARCH FILE PACKAGE [FLAGS]
  note "$3"
  GOOS=$1 GOARCH=$2 go build -trimpath -buildvcs=false -ldflags "${5:-$LDFLAGS}" -o "$OUT/$3" "./cmd/$4"
}
build linux amd64 server-panel panel
build linux amd64 server-panel-agent agent
build linux amd64 server-panel-docker-broker docker-broker
build linux amd64 server-panel-vm-executor vm-executor "-s -w"
build linux amd64 server-panel-migrate panel-migrate "-s -w"
build linux amd64 server-panel-admin panel-admin "-s -w"
build linux amd64 server-panelctl panelctl "-s -w"
# The Agents of other hosts: Windows, and ARM64 Linux.
build windows amd64 server-panel-agent.exe agent
build linux arm64 server-panel-agent-arm64 agent
build linux arm64 server-panel-docker-broker-arm64 docker-broker

# --- the rest of a release --------------------------------------------------
cp -a web/. "$OUT/web/"
cp internal/migration/postgres_*.sql "$OUT/internal/migration/"
install -d -m 755 "$OUT/deploy"
for dir in agent systemd vm deps; do cp -a "deploy/$dir" "$OUT/deploy/$dir"; done
install -m 755 install.sh "$OUT/install.sh"
for script in install upgrade upgrade-recover rollback uninstall panel-backup panel-restore panel-rollback panel-upgrade; do
  install -m 755 "deploy/$script.sh" "$OUT/deploy/$script.sh"
done
# Archives made on Windows can carry CRLF line ends.
find "$OUT/deploy" -type f ! -name '*.ps1' -exec sed -i 's/\r$//' {} +
field() { sed -n "s/.*\"$1\": *\"\([^\"]*\)\".*/\1/p" "$OUT/web/static/frontend-manifest.json" | head -n 1; }
sum() { sha256sum "$OUT/$1" | awk '{print $1}'; }
printf '%s\n' "$VERSION" > "$OUT/VERSION"
(cd "$OUT" && sha256sum server-panel server-panel-agent server-panel-agent.exe server-panel-docker-broker server-panel-agent-arm64 server-panel-docker-broker-arm64 server-panel-vm-executor server-panel-migrate server-panel-admin server-panelctl > SHA256SUMS)
printf '{"version":"%s","commit":"%s","buildTime":"%s","binaryHash":"%s","agentBinaryHash":"%s","dockerBrokerHash":"%s","vmExecutorHash":"%s","frontendHash":"%s","contractHash":"%s","featureManifestHash":"%s","schemaVersion":%s,"postgresSchemaHash":"%s","agentProtocol":"v8"}\n' \
  "$VERSION" "$COMMIT" "$BUILD_TIME" "$(sum server-panel)" "$(sum server-panel-agent)" "$(sum server-panel-docker-broker)" "$(sum server-panel-vm-executor)" \
  "$(field assetHash)" "$(field apiContractHash)" "$(field featureManifestHash)" "$SCHEMA_VERSION" "$(sum internal/migration/postgres_schema.sql)" > "$OUT/release-manifest.json.new"
mv "$OUT/release-manifest.json.new" "$OUT/release-manifest.json"

if [ "${KEEP_BUILD:-0}" != 1 ]; then
  # Go's module cache is written read-only.
  chmod -R u+w "$WORK/gopath" 2>/dev/null || true
  rm -rf "$WORK/go" "$WORK/gopath" "$WORK/gocache" "$WORK/node" "$WORK/npm-cache" "$WORK/tmp" "$WORK/download" "$ROOT/frontend/node_modules"
fi
note "built $VERSION"
