#!/usr/bin/env bash
# panel-upgrade.sh - run as root by server-panel-upgrade.service when the
# panel asks (Settings -> System -> Panel updates) to install a newer release.
# The panel has already downloaded and checked the package; it is not trusted
# for that: this script copies the package and its signed feed out of the
# panel-writable directory, checks them again with the installed (root-owned)
# server-panelctl, which carries the release key and refuses older releases,
# then runs the package's upgrade.sh (database dump first, automatic rollback
# when the new release is unhealthy) and reports in a status file.
set -uo pipefail

BASE=${PANEL_UPGRADE_BASE:-/opt/server-panel}
DIR=${PANEL_UPGRADE_DIR:-/var/lib/server-panel/upgrade}
WORK=${PANEL_UPGRADE_WORK:-$BASE/upgrade-staging}
REQUEST=$DIR/upgrade.request
STATUS=$DIR/upgrade-status.json
LOG=$DIR/upgrade.log

[ "$(id -u)" -eq 0 ] || [ -n "${PANEL_UPGRADE_TEST:-}" ] || { echo "Run as root." >&2; exit 1; }
[ -f "$REQUEST" ] || exit 0
version=$(head -c 4096 "$REQUEST" | sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1)
rm -f -- "$REQUEST"

from=$(basename "$(readlink -f "$BASE/current")")
to=$version
status() {
  local message
  message=$(printf '%s' "$2" | tr '\n\r\t"\' '     ' | cut -c1-400)
  printf '{"state":"%s","message":"%s","from":"%s","to":"%s","at":"%s"}\n' \
    "$1" "$message" "$from" "$to" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$STATUS.tmp"
  chown server-panel:server-panel "$STATUS.tmp" 2>/dev/null || true
  chmod 640 "$STATUS.tmp"
  mv -f -- "$STATUS.tmp" "$STATUS"
}
cleanup() {
  rm -rf -- "$WORK"
  rm -f -- "$DIR/incoming/$version.tar.gz" "$DIR/incoming/$version.json"
}

if ! printf '%s' "$version" | grep -Eq '^v[0-9A-Za-z.+-]{1,80}$'; then
  to=""
  status failed "the upgrade request names no valid release"
  exit 0
fi
feed=$DIR/incoming/$version.json
package=$DIR/incoming/$version.tar.gz
if [ ! -f "$feed" ] || [ -L "$feed" ] || [ ! -f "$package" ] || [ -L "$package" ]; then
  status failed "the downloaded release is missing"
  exit 0
fi
verifier=$BASE/current/server-panelctl
if [ ! -x "$verifier" ]; then
  status failed "the running release has no server-panelctl to verify with"
  exit 0
fi

# Copies in a root-only directory: what is checked is what is installed.
rm -rf -- "$WORK"
install -d -o root -g root -m 700 "$WORK" "$WORK/release" 2>/dev/null || mkdir -p -m 700 "$WORK/release"
cat -- "$feed" > "$WORK/feed.json" && cat -- "$package" > "$WORK/package.tar.gz" || { status failed "cannot copy the downloaded release"; cleanup; exit 0; }
checked=$("$verifier" release-verify --current "$from" "$WORK/feed.json" "$WORK/package.tar.gz" 2>&1)
if [ $? -ne 0 ] || [ "$checked" != "$version" ]; then
  status failed "the release failed verification: $checked"
  cleanup
  exit 0
fi
if ! tar -xzf "$WORK/package.tar.gz" -C "$WORK/release" --no-same-owner 2>"$WORK/tar.err" || [ ! -f "$WORK/release/deploy/upgrade.sh" ]; then
  status failed "the release package cannot be unpacked: $(head -c 200 "$WORK/tar.err")"
  cleanup
  exit 0
fi

status running ""
if (cd "$WORK/release" && SERVER_PANEL_UPGRADE_DETACHED=1 RELEASE="$version" RUNTIME_VERSION="$version" bash deploy/upgrade.sh) > "$LOG" 2>&1 \
  && [ "$(basename "$(readlink -f "$BASE/current")")" = "$version" ]; then
  status succeeded ""
else
  status failed "$(tail -n 3 "$LOG")"
fi
chown server-panel:server-panel "$LOG" 2>/dev/null || true
cleanup
exit 0
