#!/usr/bin/env bash
# add-desktop-client.sh <version> <package.tar.gz>
#
# Adds the Windows client to a release package that CI built without it (CI
# never holds the update signing key). Unpacks the package, builds and signs
# the client from the checked-out commit with deploy/build-desktop-client.sh,
# checks the release again and writes the package back in place.
set -euo pipefail
version=${1:?version}
package=${2:?package}
REPO_ROOT=$(git rev-parse --show-toplevel)
cd "$REPO_ROOT"
case "$version" in (*[!A-Za-z0-9._-]*|''|.*) echo "invalid release version: '$version'" >&2; exit 2;; esac
[ -f "$package" ] || { echo "no package at $package" >&2; exit 1; }
[ -n "${DESKTOP_UPDATE_KEY_FILE:-}" ] && [ -f "$DESKTOP_UPDATE_KEY_FILE" ] || { echo "DESKTOP_UPDATE_KEY_FILE is not set" >&2; exit 1; }

OUT_POSIX="$REPO_ROOT/build/release-$version"
SOURCE_POSIX="$REPO_ROOT/build/release-source-$version"
[ ! -e "$OUT_POSIX" ] && [ ! -e "$SOURCE_POSIX" ] || { echo "build/release-$version already exists" >&2; exit 1; }
mkdir -p "$OUT_POSIX" "$SOURCE_POSIX"
tar -xzf "$package" -C "$OUT_POSIX" --no-same-owner
[ "$(cat "$OUT_POSIX/VERSION")" = "$version" ] || { echo "the package is not $version" >&2; exit 1; }
[ ! -e "$OUT_POSIX/desktop/ServerPanel.exe" ] || { echo "the package already has a Windows client" >&2; exit 1; }
COMMIT=$(git rev-parse HEAD)
git archive --format=tar "$COMMIT" | tar --exclude='web/static/react' --exclude='web/static/react/*' -xf - -C "$SOURCE_POSIX"

REPO_ROOT="$REPO_ROOT" SOURCE_POSIX="$SOURCE_POSIX" SOURCE_NATIVE="$SOURCE_POSIX" OUT_POSIX="$OUT_POSIX" OUT_NATIVE="$OUT_POSIX" \
  VERSION="$version" PRODUCT_VERSION="$(tr -d ' \r\n' < VERSION)" COMMIT="$COMMIT" bash deploy/build-desktop-client.sh
[ -f "$OUT_POSIX/desktop/ServerPanel.exe" ] && [ -f "$OUT_POSIX/desktop/update.json" ] || { echo "the Windows client was not built" >&2; exit 1; }

# CI's release gate already passed on the server part; the client changes
# none of the files it checks. The binaries must still be the ones listed.
(cd "$OUT_POSIX" && sha256sum -c --quiet SHA256SUMS)
# The list of every file that install.sh checks was written before the client
# was added, and CI holds no key to sign it. Write it again with the client in
# it and sign it, and the archive's own list, with the release key (the update
# key: install.sh carries its public half).
go run ./cmd/releasesign -key "$DESKTOP_UPDATE_KEY_FILE" -tree "$OUT_POSIX"
rm -f -- "$package" "$package.sha256" "$package.sha256.sig"
python3 deploy/package-release.py "$OUT_POSIX" "$package"
go run ./cmd/releasesign -key "$DESKTOP_UPDATE_KEY_FILE" -file "$package"
