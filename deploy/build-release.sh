#!/usr/bin/env bash
# Build a self-consistent V8 release from an immutable committed source tree.
# Staging directories are intentionally never overwritten or removed.
set -euo pipefail

REPO_ROOT=$(git rev-parse --show-toplevel)
cd "$REPO_ROOT"

VERSION=${VERSION:-development}
# The public product version (VERSION file, e.g. 1.1.0); VERSION above
# is the internal build identity v<x.y.z>-<commit>-r<N>.
PRODUCT_VERSION=${PRODUCT_VERSION:-$(tr -d ' \r\n' < "$(dirname "$0")/../VERSION" 2>/dev/null || true)}
COMMIT=${COMMIT:-$(git rev-parse HEAD)}
BUILD_TIME=${BUILD_TIME:-$(git show -s --format=%cI "$COMMIT")}
OUT=${OUT:-build/release-$VERSION}
SOURCE_DIR=${SOURCE_DIR:-build/release-source-$VERSION}
PACKAGE=${PACKAGE:-${OUT}.tar.gz}

case "$VERSION" in (*[!A-Za-z0-9._-]*|'') echo "invalid version" >&2; exit 1;; esac
case "$VERSION" in (development|dev) echo "release VERSION must be explicit (development is not publishable)" >&2; exit 1;; esac
# The VERSION file is the one source of the product version: a release
# identity v<x.y.z>-<commit>-r<N> must carry its x.y.z (docs/versioning.md).
case "$VERSION" in
  v[0-9]*.[0-9]*.[0-9]*-*-r[0-9]*)
    identity_core=${VERSION#v}
    identity_core=${identity_core%%-*}
    product_core=${PRODUCT_VERSION%%+*}
    product_core=${product_core%%-*}
    [ "$identity_core" = "$product_core" ] || { echo "release identity $VERSION does not match the product version $PRODUCT_VERSION in VERSION" >&2; exit 1; }
    ;;
esac
case "$COMMIT" in (''|dev|unknown) echo "release COMMIT must identify the candidate" >&2; exit 1;; esac
git cat-file -e "$COMMIT^{commit}" 2>/dev/null || { echo "release COMMIT is not a commit: $COMMIT" >&2; exit 1; }
[ -n "$BUILD_TIME" ] || { echo "release BUILD_TIME could not be resolved from the commit" >&2; exit 1; }
[ ! -e "$OUT" ] || { echo "release output already exists: $OUT" >&2; exit 1; }
[ ! -e "$SOURCE_DIR" ] || { echo "release source staging already exists: $SOURCE_DIR" >&2; exit 1; }
[ ! -e "$PACKAGE" ] || { echo "release package already exists: $PACKAGE" >&2; exit 1; }
[ "$OUT" != "$SOURCE_DIR" ] || { echo "release output and source staging must be different paths" >&2; exit 1; }

mkdir -p "$(dirname "$OUT")" "$(dirname "$SOURCE_DIR")" "$(dirname "$PACKAGE")"
OUT_POSIX="$(cd "$(dirname "$OUT")" && pwd)/$(basename "$OUT")"
SOURCE_POSIX="$(cd "$(dirname "$SOURCE_DIR")" && pwd)/$(basename "$SOURCE_DIR")"
PACKAGE_POSIX="$(cd "$(dirname "$PACKAGE")" && pwd)/$(basename "$PACKAGE")"
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*)
    command -v cygpath >/dev/null 2>&1 || { echo "cygpath is required under Windows-compatible Bash" >&2; exit 1; }
    OUT_NATIVE=$(cygpath -am "$OUT_POSIX")
    SOURCE_NATIVE=$(cygpath -am "$SOURCE_POSIX")
    PACKAGE_NATIVE=$(cygpath -am "$PACKAGE_POSIX")
    ;;
  *)
    OUT_NATIVE=$OUT_POSIX
    SOURCE_NATIVE=$SOURCE_POSIX
    PACKAGE_NATIVE=$PACKAGE_POSIX
    ;;
esac
case "$SOURCE_POSIX/" in "$OUT_POSIX/"*) echo "release source staging cannot be inside the output directory" >&2; exit 1;; esac
case "$OUT_POSIX/" in "$SOURCE_POSIX/"*) echo "release output cannot be inside the source staging directory" >&2; exit 1;; esac
case "$PACKAGE_POSIX" in "$OUT_POSIX/"*|"$SOURCE_POSIX/"*) echo "release package must be outside release output and source staging" >&2; exit 1;; esac
# mkdir (without -p) reserves each leaf atomically; parallel candidate builds
# cannot share a staging directory or empty one another's Vite output.
mkdir "$OUT_POSIX"
mkdir "$SOURCE_POSIX"
# A failed build removes only what this run reserved, so the same version can
# be rebuilt immediately instead of tripping the "already exists" guards.
RELEASE_DONE=0
cleanup_failed_release() {
  status=$?
  if [ "$status" -ne 0 ] && [ "$RELEASE_DONE" != 1 ]; then
    rm -rf "$OUT_POSIX" "$SOURCE_POSIX" "$PACKAGE_POSIX"
    echo "release build failed (exit $status); removed partial output" >&2
  fi
}
trap cleanup_failed_release EXIT

# Archive only committed source, avoiding untracked developer files. Omit the
# previous React output: the candidate bundle is generated fresh below.
git archive --format=tar "$COMMIT" \
  | tar --exclude='web/static/react' --exclude='web/static/react/*' -xf - -C "$SOURCE_POSIX"

# Build React into the isolated source staging tree. This is deliberately done
# before manifest generation because the manifest hashes the complete bundle.
# The bundle depends on frontend/ and the manual it shows as in-page help
# (docs/manual), so a release whose frontend and manual trees are
# unchanged reuses the bundle built (and typechecked) for that tree.
FRONTEND_CACHE="$REPO_ROOT/build/cache/react/$(git rev-parse "$COMMIT:frontend")-$(git rev-parse "$COMMIT:docs/manual" 2>/dev/null | cut -c1-12)"
if [ -f "$FRONTEND_CACHE/index.html" ]; then
  mkdir -p "$SOURCE_POSIX/web/static/react"
  cp -a "$FRONTEND_CACHE/." "$SOURCE_POSIX/web/static/react/"
else
  (cd "$SOURCE_POSIX/frontend" && npm ci && npm run typecheck && MSYS_NO_PATHCONV=1 VITE_APP_BASE_PATH=/app/ VITE_ASSET_BASE=/static/react/ npx vite build --outDir "$SOURCE_NATIVE/web/static/react" --emptyOutDir)
  mkdir -p "$FRONTEND_CACHE.tmp" && cp -a "$SOURCE_POSIX/web/static/react/." "$FRONTEND_CACHE.tmp/" && mv "$FRONTEND_CACHE.tmp" "$FRONTEND_CACHE"
  # Keep the three most recent bundles.
  ls -dt "$REPO_ROOT"/build/cache/react/*/ 2>/dev/null | tail -n +4 | xargs -r rm -rf
fi
test -f "$SOURCE_POSIX/web/static/react/index.html"

(
  cd "$SOURCE_POSIX"
  SERVER_PANEL_VERSION="$VERSION" \
  SERVER_PANEL_COMMIT="$COMMIT" \
  SERVER_PANEL_BUILD_TIME="$BUILD_TIME" \
  go run ./cmd/manifestgen
  go run ./cmd/contractgate
  go test ./internal/postgres -run '^(TestCheckedInSchemaMatchesRuntimeVersionAndAIPlanTable|TestSchemaMigrationMappingContract)$'
)

mkdir -p "$OUT_POSIX/web" "$OUT_POSIX/internal/migration"
cp -a "$SOURCE_POSIX/web/." "$OUT_POSIX/web/"
cp "$SOURCE_POSIX/internal/migration/postgres_schema.sql" "$OUT_POSIX/internal/migration/postgres_schema.sql"
cp "$SOURCE_POSIX/internal/migration/postgres_26_to_27.sql" "$OUT_POSIX/internal/migration/postgres_26_to_27.sql"
cp "$SOURCE_POSIX/internal/migration/postgres_27_to_28.sql" "$OUT_POSIX/internal/migration/postgres_27_to_28.sql"

FRONTEND_HASH=$(sed -n 's/.*"assetHash": *"\([^"]*\)".*/\1/p' "$OUT_POSIX/web/static/frontend-manifest.json")
CONTRACT_HASH=$(sed -n 's/.*"apiContractHash": *"\([^"]*\)".*/\1/p' "$OUT_POSIX/web/static/frontend-manifest.json")
FEATURE_HASH=$(sed -n 's/.*"featureManifestHash": *"\([^"]*\)".*/\1/p' "$OUT_POSIX/web/static/frontend-manifest.json")
SCHEMA_HASH=$(sha256sum "$OUT_POSIX/internal/migration/postgres_schema.sql" | awk '{print $1}')
[ -n "$FRONTEND_HASH" ] && [ -n "$CONTRACT_HASH" ] && [ -n "$FEATURE_HASH" ] && [ -n "$SCHEMA_HASH" ] || { echo "release artifacts or manifest are incomplete" >&2; exit 1; }
SCHEMA_VERSION=$(cd "$SOURCE_POSIX" && go run ./cmd/releasegate -print-schema-version)
AGENT_FINGERPRINT=$(cd "$SOURCE_POSIX" && go run ./cmd/agentfp)
[ -n "$AGENT_FINGERPRINT" ] || { echo "agent fingerprint failed" >&2; exit 1; }

# -s -w drops the symbol table and DWARF data (about 60% smaller compressed);
# panics and pprof keep function names and lines, which come from pclntab.
LDFLAGS="-s -w -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildVersion=$VERSION -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildCommit=$COMMIT -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.BuildTime=$BUILD_TIME -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.ProductVersion=$PRODUCT_VERSION -X github.com/dapenginfo/server-panel-v4/internal/componentidentity.Commit=$COMMIT -X github.com/dapenginfo/server-panel-v4/internal/runtimecontract.AgentFingerprint=$AGENT_FINGERPRINT"
(
  cd "$SOURCE_POSIX"
  # The binaries link in parallel; every build is waited for before failing.
  pids=""
  build() { CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath "$@" & pids="$pids $!"; }
  build -ldflags "$LDFLAGS" -o "$OUT_NATIVE/server-panel" ./cmd/panel
  build -ldflags "$LDFLAGS" -o "$OUT_NATIVE/server-panel-agent" ./cmd/agent
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT_NATIVE/server-panel-agent.exe" ./cmd/agent & pids="$pids $!"
  build -ldflags "$LDFLAGS" -o "$OUT_NATIVE/server-panel-docker-broker" ./cmd/docker-broker
  # ARM64 Linux hosts (Raspberry Pi, Graviton, Ampere): the installer picks
  # these by uname -m.
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT_NATIVE/server-panel-agent-arm64" ./cmd/agent & pids="$pids $!"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT_NATIVE/server-panel-docker-broker-arm64" ./cmd/docker-broker & pids="$pids $!"
  build -ldflags "-s -w" -o "$OUT_NATIVE/server-panel-vm-executor" ./cmd/vm-executor
  build -ldflags "-s -w" -o "$OUT_NATIVE/server-panel-migrate" ./cmd/panel-migrate
  build -ldflags "-s -w" -o "$OUT_NATIVE/server-panel-admin" ./cmd/panel-admin
  build -ldflags "-s -w" -o "$OUT_NATIVE/server-panelctl" ./cmd/panelctl
  failed=0
  for pid in $pids; do wait "$pid" || failed=1; done
  exit "$failed"
)

# The Windows client. Updates are signed with a key that only the release
# machine holds; without it the release simply carries no client.
# CI passes the key in DESKTOP_UPDATE_KEY_FILE (from a repository secret).
DESKTOP_KEY="${DESKTOP_UPDATE_KEY_FILE:-$HOME/.server-panel/desktop-update.key}"
if [ -f "$DESKTOP_KEY" ] && [ -f "$SOURCE_POSIX/desktop/go.mod" ]; then
  # The interface is inside the program, so every release is a client version:
  # clients update themselves and stay in step with their panel.
  DESKTOP_BUILD=${VERSION##*-r}
  case "$DESKTOP_BUILD" in ''|*[!0-9]*) DESKTOP_BUILD=0 ;; esac
  DESKTOP_VERSION=$(tr -d '[:space:]' < "$SOURCE_POSIX/desktop/VERSION").$DESKTOP_BUILD
  mkdir -p "$OUT_POSIX/desktop"
  DESKTOP_UI_CACHE="$REPO_ROOT/build/cache/desktop-ui/$(git rev-parse "$COMMIT:frontend")-$(git rev-parse "$COMMIT:docs/manual" 2>/dev/null | cut -c1-12)"
  if [ ! -f "$DESKTOP_UI_CACHE/app.zip" ]; then
    (
      cd "$SOURCE_POSIX/frontend"
      [ -d node_modules ] || npm ci
      npx vite build --config vite.desktop.config.ts
    )
    (cd "$SOURCE_POSIX/desktop" && go run ./tools/packui ../frontend/dist-desktop ui/app.zip)
    mkdir -p "$DESKTOP_UI_CACHE.tmp" && cp "$SOURCE_POSIX/desktop/ui/app.zip" "$DESKTOP_UI_CACHE.tmp/" && mv "$DESKTOP_UI_CACHE.tmp" "$DESKTOP_UI_CACHE"
    ls -dt "$REPO_ROOT"/build/cache/desktop-ui/*/ 2>/dev/null | tail -n +4 | xargs -r rm -rf
  else
    cp "$DESKTOP_UI_CACHE/app.zip" "$SOURCE_POSIX/desktop/ui/app.zip"
  fi
  (
    cd "$SOURCE_POSIX/desktop"
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H=windowsgui -X main.Version=$DESKTOP_VERSION -X main.ProductVersion=$PRODUCT_VERSION -X main.DefaultUpdateSource=${SERVER_PANEL_UPDATE_SOURCE:-}" -o "$OUT_NATIVE/desktop/ServerPanel.exe" .
    # Authenticode first: the update signature covers the final file.
    # - A purchased certificate as a .pfx file (CI: repository secrets
    #   WINDOWS_CODESIGN_PFX and WINDOWS_CODESIGN_PASSWORD) is used with
    #   osslsigncode on Linux, or codesign.ps1 on Windows.
    # - Otherwise, on Windows, codesign.ps1 signs with this machine's
    #   self-signed certificate (or SERVER_PANEL_SIGN_THUMBPRINT).
    # - Otherwise (Linux without a certificate) the client is not
    #   Authenticode-signed; Windows shows "unknown publisher" either way
    #   until a purchased certificate is used.
    if [ "${DESKTOP_CODESIGN:-1}" != 0 ] && [ -n "${SERVER_PANEL_SIGN_PFX:-}" ] && ! command -v powershell.exe >/dev/null 2>&1; then
      [ -f "$SERVER_PANEL_SIGN_PFX" ] || { echo "SERVER_PANEL_SIGN_PFX: no such file" >&2; exit 1; }
      command -v osslsigncode >/dev/null 2>&1 || { echo "signing with a .pfx on Linux needs osslsigncode" >&2; exit 1; }
      exe="$OUT_NATIVE/desktop/ServerPanel.exe"
      timestamp=${SERVER_PANEL_SIGN_TIMESTAMP:-http://timestamp.digicert.com}
      sign_args=(sign -pkcs12 "$SERVER_PANEL_SIGN_PFX" -pass "${SERVER_PANEL_SIGN_PFX_PASSWORD:-}" -h sha256 -n "Server Panel" -in "$exe" -out "$exe.signed")
      if [ "$timestamp" != none ] && osslsigncode "${sign_args[@]}" -ts "$timestamp" >/dev/null; then
        :
      else
        [ "$timestamp" = none ] || echo "timestamp server $timestamp did not answer; signing without a timestamp" >&2
        rm -f "$exe.signed"
        osslsigncode "${sign_args[@]}" >/dev/null
      fi
      mv -f "$exe.signed" "$exe"
      osslsigncode verify -in "$exe" >/dev/null 2>&1 || osslsigncode extract-signature -in "$exe" -out /dev/null >/dev/null || { echo "the client's Authenticode signature is missing after signing" >&2; exit 1; }
      echo "desktop client Authenticode-signed with the purchased certificate"
    elif [ "${DESKTOP_CODESIGN:-1}" != 0 ] && command -v powershell.exe >/dev/null 2>&1; then
      mkdir -p "$REPO_ROOT/build/desktop"
      pfx_args=()
      if [ -n "${SERVER_PANEL_SIGN_PFX:-}" ]; then pfx_args=(-Pfx "$(cygpath -am "$SERVER_PANEL_SIGN_PFX")"); fi
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools/codesign.ps1 -File "$OUT_NATIVE/desktop/ServerPanel.exe" -CertOut "$(cygpath -am "$REPO_ROOT/build/desktop")/ServerPanel-codesign.cer" "${pfx_args[@]}"
    else
      echo "desktop client not Authenticode-signed (no certificate given)" >&2
    fi
    go run ./tools/signupdate sign "$DESKTOP_KEY" "$DESKTOP_VERSION" "$OUT_NATIVE/desktop/ServerPanel.exe" "$OUT_NATIVE/desktop/update.json"
  )
  # DESKTOP_CHANNEL=beta: this client goes to the beta channel only, and clients on
  # the stable channel stay on what DESKTOP_STABLE_FROM (a running panel) serves.
  if [ "${DESKTOP_CHANNEL:-stable}" = beta ]; then
    [ -n "${DESKTOP_STABLE_FROM:-}" ] || { echo "DESKTOP_CHANNEL=beta needs DESKTOP_STABLE_FROM" >&2; exit 1; }
    mv "$OUT_POSIX/desktop/ServerPanel.exe" "$OUT_POSIX/desktop/ServerPanel-beta.exe"
    mv "$OUT_POSIX/desktop/update.json" "$OUT_POSIX/desktop/update-beta.json"
    curl --noproxy '*' -fsS -o "$OUT_POSIX/desktop/update.json" "$DESKTOP_STABLE_FROM/desktop/update.json"
    curl --noproxy '*' -fsS -o "$OUT_POSIX/desktop/ServerPanel.exe" "$DESKTOP_STABLE_FROM/desktop/ServerPanel.exe"
  fi
  # The QEMU pack (desktop/tools/qemupack) goes beside the client, with the
  # offline package (client + pack). It is made once and kept in build/cache;
  # the client accepts only the pack whose checksum it was built with.
  QEMU_PACK="$REPO_ROOT/build/cache/qemu/qemu-win64.zip"
  QEMU_WANT=$(sed -n 's/^[[:space:]]*qemuPackSHA256[[:space:]]*=[[:space:]]*"\([0-9a-f]*\)".*/\1/p' "$SOURCE_POSIX/desktop/vmlab_qemupack.go")
  if [ -f "$QEMU_PACK" ] && [ "$(sha256sum < "$QEMU_PACK" | cut -d' ' -f1)" = "$QEMU_WANT" ]; then
    cp "$QEMU_PACK" "$OUT_POSIX/desktop/qemu-win64.zip"
    (cd "$SOURCE_POSIX/desktop" && go run ./tools/qemupack bundle "$OUT_NATIVE/desktop/ServerPanel-offline.zip" "$OUT_NATIVE/desktop/ServerPanel.exe" "$OUT_NATIVE/desktop/qemu-win64.zip")
  else
    echo "QEMU pack missing or not the one the client expects ($QEMU_PACK): the lab falls back to the official installer" >&2
  fi
else
  echo "desktop client skipped: no signing key on this machine" >&2
fi

mkdir -p "$OUT_POSIX/deploy/agent" "$OUT_POSIX/deploy/systemd"
mkdir -p "$OUT_POSIX/deploy/vm" "$OUT_POSIX/deploy/deps"
# Containerized third-party dependencies (PostgreSQL, guacd, Prometheus).
for file in docker-compose.yml prometheus.yml setup.sh pg-wrapper.sh README.md; do
  cp "$SOURCE_POSIX/deploy/deps/$file" "$OUT_POSIX/deploy/deps/"
  sed -i 's/\r$//' "$OUT_POSIX/deploy/deps/$file"
done
cp "$SOURCE_POSIX/deploy/vm/configure-nat-forwarding.sh" "$OUT_POSIX/deploy/vm/"
sed -i 's/\r$//' "$OUT_POSIX/deploy/vm/configure-nat-forwarding.sh"
cp "$SOURCE_POSIX/deploy/vm/install-private-panel-entry.sh" "$OUT_POSIX/deploy/vm/"
sed -i 's/\r$//' "$OUT_POSIX/deploy/vm/install-private-panel-entry.sh"
cp "$SOURCE_POSIX/deploy/install.sh" "$OUT_POSIX/deploy/"
cp "$SOURCE_POSIX/deploy/upgrade.sh" "$OUT_POSIX/deploy/"
cp "$SOURCE_POSIX/deploy/agent/install-docker-broker.sh" "$OUT_POSIX/deploy/agent/"
cp "$SOURCE_POSIX/deploy/agent/install-v8-linux.sh" "$OUT_POSIX/deploy/agent/"
cp "$SOURCE_POSIX/deploy/agent/install-linux.sh" "$OUT_POSIX/deploy/agent/"
cp "$SOURCE_POSIX/deploy/agent/install-windows.ps1" "$OUT_POSIX/deploy/agent/"
cp "$SOURCE_POSIX/deploy/agent/enroll-local-agent.sh" "$OUT_POSIX/deploy/agent/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-local-agent.path" "$SOURCE_POSIX/deploy/systemd/server-panel-local-agent.service" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-software-broker.service" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-docker-broker.service" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel.service" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/systemd/linux-agent.service" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/agent/install-vm-executor.sh" "$OUT_POSIX/deploy/agent/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-vm-executor.service" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/panel-backup.sh" "$SOURCE_POSIX/deploy/panel-restore.sh" "$SOURCE_POSIX/deploy/upgrade-recover.sh" "$SOURCE_POSIX/deploy/rollback.sh" "$SOURCE_POSIX/deploy/panel-rollback.sh" "$SOURCE_POSIX/deploy/panel-upgrade.sh" "$OUT_POSIX/deploy/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-rollback.service" "$SOURCE_POSIX/deploy/systemd/server-panel-rollback.path" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-upgrade.service" "$SOURCE_POSIX/deploy/systemd/server-panel-upgrade.path" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-upgrade-recover.service" "$OUT_POSIX/deploy/systemd/"
cp "$SOURCE_POSIX/deploy/systemd/server-panel-backup.service" "$SOURCE_POSIX/deploy/systemd/server-panel-backup.timer" "$SOURCE_POSIX/deploy/systemd/server-panel-backup.path" "$OUT_POSIX/deploy/systemd/"
# Git archive honors autocrlf on Windows-compatible builders. Keep executable
# deployment scripts portable when the release is extracted on Linux.
sed -i 's/\r$//' "$OUT_POSIX/deploy/agent/install-docker-broker.sh"
sed -i 's/\r$//' "$OUT_POSIX/deploy/agent/enroll-local-agent.sh"
sed -i 's/\r$//' "$OUT_POSIX/deploy/agent/install-v8-linux.sh"
sed -i 's/\r$//' "$OUT_POSIX/deploy/agent/install-linux.sh"
sed -i 's/\r$//' "$OUT_POSIX/deploy/agent/install-vm-executor.sh"
sed -i 's/\r$//' "$OUT_POSIX/deploy/install.sh" "$OUT_POSIX/deploy/upgrade.sh"
sed -i 's/\r$//' "$OUT_POSIX/deploy/panel-backup.sh" "$OUT_POSIX/deploy/panel-restore.sh" "$OUT_POSIX"/deploy/systemd/server-panel-backup.* "$OUT_POSIX/deploy/upgrade-recover.sh" "$OUT_POSIX/deploy/systemd/server-panel-upgrade-recover.service"
sed -i 's/\r$//' "$OUT_POSIX/deploy/rollback.sh" "$OUT_POSIX/deploy/panel-rollback.sh" "$OUT_POSIX"/deploy/systemd/server-panel-rollback.* "$OUT_POSIX/deploy/panel-upgrade.sh" "$OUT_POSIX"/deploy/systemd/server-panel-upgrade.*

(
  cd "$OUT_POSIX"
  sha256sum server-panel server-panel-agent server-panel-docker-broker server-panel-agent-arm64 server-panel-docker-broker-arm64 server-panel-vm-executor server-panel-migrate server-panel-admin server-panelctl > SHA256SUMS
  sha256sum -c SHA256SUMS
)
printf '%s\n' "$VERSION" > "$OUT_POSIX/VERSION"
printf '{"version":"%s","commit":"%s","buildTime":"%s","binaryHash":"%s","agentBinaryHash":"%s","dockerBrokerHash":"%s","vmExecutorHash":"%s","frontendHash":"%s","contractHash":"%s","featureManifestHash":"%s","schemaVersion":%s,"postgresSchemaHash":"%s","agentProtocol":"v8"}\n' \
  "$VERSION" "$COMMIT" "$BUILD_TIME" "$(sha256sum "$OUT_POSIX/server-panel" | awk '{print $1}')" \
  "$(sha256sum "$OUT_POSIX/server-panel-agent" | awk '{print $1}')" "$(sha256sum "$OUT_POSIX/server-panel-docker-broker" | awk '{print $1}')" \
  "$(sha256sum "$OUT_POSIX/server-panel-vm-executor" | awk '{print $1}')" \
  "$FRONTEND_HASH" "$CONTRACT_HASH" "$FEATURE_HASH" "$SCHEMA_VERSION" "$SCHEMA_HASH" \
  > "$OUT_POSIX/release-manifest.json"

(
  cd "$SOURCE_POSIX"
  go run ./cmd/releasegate -root "$OUT_NATIVE"
)
PACKAGE_TOOL="$REPO_ROOT/deploy/package-release.py"
PACKAGE_PYTHON=${PACKAGE_PYTHON:-}
if [ -n "$PACKAGE_PYTHON" ]; then
  "$PACKAGE_PYTHON" --version >/dev/null 2>&1 || { echo "PACKAGE_PYTHON is not a working Python interpreter" >&2; exit 1; }
elif command -v python3 >/dev/null 2>&1 && python3 --version >/dev/null 2>&1; then
  PACKAGE_PYTHON=$(command -v python3)
elif command -v python >/dev/null 2>&1 && python --version >/dev/null 2>&1; then
  # Windows App Execution Aliases can expose a python3 command that exists but
  # is only a Store-install prompt. Probe the interpreter before selecting it.
  PACKAGE_PYTHON=$(command -v python)
else
  echo "a working python3 (or python) interpreter is required to create the release archive" >&2
  exit 1
fi
"$PACKAGE_PYTHON" "$PACKAGE_TOOL" "$OUT_NATIVE" "$PACKAGE_NATIVE"
echo "release built at $OUT_POSIX"
echo "release package at $PACKAGE_POSIX"
RELEASE_DONE=1
