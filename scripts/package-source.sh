#!/usr/bin/env bash
# package-source.sh [OUT.tar.gz] - the source package users install from:
# the committed source, plus the built web interface (so the server needs no
# Node.js and no 1 GB of npm packages), minus the acceptance evidence.
#
#   tar -xzf server-panel-<version>-source.tar.gz
#   cd server-panel-<version> && sudo bash install.sh
#
# The interface comes from the release build's cache for this exact frontend
# tree; build a release first.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
COMMIT=${COMMIT:-$(git rev-parse HEAD)}
VERSION=$(git show "$COMMIT:VERSION" | tr -d ' \r\n')
NUMBER=$(git show "$COMMIT:internal/changelog/changelog.json" | sed -n 's/^ *"release": *\([0-9][0-9]*\).*/\1/p' | head -n 1)
NAME="server-panel-$VERSION-r$NUMBER"
OUT=${1:-build/$NAME-source.tar.gz}
mkdir -p "$(dirname "$OUT")"
REACT="build/cache/react/$(git rev-parse "$COMMIT:frontend")-$(git rev-parse "$COMMIT:docs/manual" | cut -c1-12)"
[ -f "$REACT/index.html" ] || { echo "no built interface for $COMMIT in build/cache/react; run the release build first" >&2; exit 1; }
WORK=$(mktemp -d "$PWD/build/source-package.XXXXXX")
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/$NAME"
# Only LF line ends, whatever core.autocrlf says on this machine.
git -c core.autocrlf=false archive --format=tar "$COMMIT" -- . ':(exclude)acceptance' ':(exclude)acceptance-results' | tar -xf - -C "$WORK/$NAME"
mkdir -p "$WORK/$NAME/web/static/react"
cp -r "$REACT/." "$WORK/$NAME/web/static/react/"
find "$WORK/$NAME/web/static/react" -name frontend-manifest.json -delete
grep -q "^commit=$COMMIT" "$WORK/$NAME/deploy/SOURCE" || { echo "deploy/SOURCE does not name the commit" >&2; exit 1; }
SIGNING_KEY=${RELEASE_SIGNING_KEY:-$HOME/.server-panel/desktop-update.key}
SIGN=()
if [ -f "$SIGNING_KEY" ]; then SIGN=(-key "$SIGNING_KEY"); fi
go run ./cmd/releasesign ${SIGN[@]+"${SIGN[@]}"} -tree "$WORK/$NAME"
# tar on Windows marks nothing executable; install.sh is run through bash.
tar -C "$WORK" --owner=0 --group=0 --numeric-owner --mode='u+rwX,go+rX,go-w' -czf "$OUT" "$NAME"
go run ./cmd/releasesign ${SIGN[@]+"${SIGN[@]}"} -file "$OUT"
ls -l "$OUT"
