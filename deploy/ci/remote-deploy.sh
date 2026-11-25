#!/usr/bin/env bash
# shellcheck disable=SC2016  # the single-quoted bash -c scripts take their values as arguments
# remote-deploy.sh - run on the panel server by .github/workflows/deploy.yml.
#
#   bash remote-deploy.sh <release-version> <path-to-release.tar.gz | unpacked package directory>
#
# Unpacks the release package built by deploy/build-release.sh (or copies the
# already unpacked one that deploy/ci/upload-package.sh kept up to date) into a
# root-only directory and runs its deploy/upgrade.sh (database dump first,
# automatic rollback when the new release is unhealthy), then checks that the
# new release is the one running and answers health and ready.
#
# The SSH user is root, or a user that may run sudo without a password:
# upgrade.sh must run as root.
set -euo pipefail

version=${1:-}
package=${2:-}
BASE=${PANEL_BASE:-/opt/server-panel}
INCOMING=${PANEL_INCOMING:-/root/incoming}
HEALTH_URL=${HEALTH_URL:-http://127.0.0.1:3000/health}
READY_URL=${READY_URL:-http://127.0.0.1:3000/ready}
KEEP_INCOMING=${KEEP_INCOMING:-2}

# Same rule as upgrade.sh; it also keeps the version safe in paths below.
case "$version" in (*[!A-Za-z0-9._-]*|''|.*) echo "invalid release version: '$version'" >&2; exit 2;; esac
[ -f "$package" ] || [ -d "$package" ] || { echo "release package not found: $package" >&2; exit 2; }
# The unpacked copy stays for the next upload, which sends only what changed.
drop_package() {
  [ -d "$package" ] || rm -f -- "$package"
}

if [ "$(id -u)" -eq 0 ]; then
  as_root() { "$@"; }
else
  sudo -n true 2>/dev/null || { echo "user $(id -un) cannot run sudo without a password; upgrade.sh must run as root" >&2; exit 1; }
  as_root() { sudo -n "$@"; }
fi

running_release() {
  basename "$(readlink -f "$BASE/current" 2>/dev/null || echo none)"
}

[ -e "$BASE/current" ] || { echo "no panel is installed under $BASE; install it once with deploy/install.sh first" >&2; exit 1; }

if [ "$(running_release)" = "$version" ]; then
  echo "$version is already the running release; nothing to do"
  drop_package
  exit 0
fi

work=$INCOMING/$version
as_root bash -c '[ -d "$1" ] || install -d -o root -g root -m 700 "$1"' _ "$INCOMING"
as_root rm -rf -- "$work"
as_root install -d -o root -g root -m 700 "$work"
if [ -d "$package" ]; then
  # As root, so the copies belong to root like an unpacked tarball's.
  as_root cp -R --preserve=mode,timestamps -- "$package/." "$work/"
else
  as_root tar -xzf "$package" -C "$work" --no-same-owner
fi
drop_package
as_root test -f "$work/deploy/upgrade.sh" || { echo "the package has no deploy/upgrade.sh" >&2; exit 1; }

echo "== running upgrade.sh for $version (previous: $(running_release)) =="
rc=0
as_root bash -c 'cd "$1" && RELEASE="$2" RUNTIME_VERSION="$2" bash deploy/upgrade.sh' _ "$work" "$version" || rc=$?

now=$(running_release)
if [ "$rc" -ne 0 ]; then
  echo "upgrade.sh failed (exit $rc); the running release is $now. Full log: /var/log/server-panel/upgrade-*.log on the server" >&2
  exit "$rc"
fi
if [ "$now" != "$version" ]; then
  echo "upgrade.sh finished but the running release is $now, not $version (it was rolled back)" >&2
  exit 1
fi

ok=0
for _ in $(seq 1 12); do
  if curl -fsS -m 10 "$HEALTH_URL" >/dev/null 2>&1 && curl -fsS -m 10 "$READY_URL" >/dev/null 2>&1; then ok=1; break; fi
  sleep 5
done
[ "$ok" = 1 ] || { echo "$version is installed but does not answer $HEALTH_URL and $READY_URL" >&2; exit 1; }

# Keep only the newest unpacked packages.
as_root bash -c 'ls -1dt "$1"/*/ 2>/dev/null | tail -n +"$(($2 + 1))" | xargs -r rm -rf --' _ "$INCOMING" "$KEEP_INCOMING" || true

echo "== $version is running and healthy =="
# The port the panel serves HTTPS on, for the workflow's check from outside.
https_port=$(as_root sed -n 's/^PANEL_HTTPS_PORT=//p' /etc/server-panel.env 2>/dev/null | tail -n 1 || true)
case "$https_port" in (''|*[!0-9]*) https_port=8443;; esac
echo "PANEL_HTTPS_PORT=$https_port"
