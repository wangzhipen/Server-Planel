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
PRODUCT=$(tr -d "[:space:]" < ../VERSION)
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H=windowsgui -X main.Version=$VERSION -X main.ProductVersion=$PRODUCT -X main.DefaultUpdateSource=${SERVER_PANEL_UPDATE_SOURCE:-}" -o ../build/desktop/ServerPanel.exe .
# Authenticode signature (tools/codesign.ps1): a self-signed certificate of
# this machine until a purchased one is set with SERVER_PANEL_SIGN_THUMBPRINT.
# DESKTOP_CODESIGN=0 skips it.
if [ "${DESKTOP_CODESIGN:-1}" != 0 ] && command -v powershell.exe >/dev/null 2>&1; then
  powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools/codesign.ps1 -File ../build/desktop/ServerPanel.exe
fi
if [[ " $* " == *" --publish "* ]]; then
  mkdir -p release
  cp ../build/desktop/ServerPanel.exe release/ServerPanel.exe
fi
