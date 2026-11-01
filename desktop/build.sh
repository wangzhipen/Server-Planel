#!/usr/bin/env bash
# Builds the client on this machine: the interface, then the program with it
# inside. Pass --resources to rebuild the icon and Windows resources first, and
# --publish to also copy the result to release/ for the repository. The release
# build (deploy/build-release.sh) does the same steps with its own version.
set -euo pipefail
cd "$(dirname "$0")"
if [[ " $* " == *" --resources "* ]]; then
  go run ./tools/genicon app.ico
  windres app.rc -O coff -F pe-x86-64 -o rsrc_windows_amd64.syso
fi
(cd ../frontend && npm run build:desktop)
go run ./tools/packui ../frontend/dist-desktop ui/app.zip
VERSION=$(tr -d "[:space:]" < VERSION).${CLIENT_BUILD:-0}
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H=windowsgui -X main.Version=$VERSION" -o ../build/desktop/ServerPanel.exe .
if [[ " $* " == *" --publish "* ]]; then
  mkdir -p release
  cp ../build/desktop/ServerPanel.exe release/ServerPanel.exe
fi
