#!/usr/bin/env bash
# Rebuilds the icon and Windows resources, then the client. The release build
# (deploy/build-release.sh) uses the committed resources and only does the last step.
set -euo pipefail
cd "$(dirname "$0")"
go run ./tools/genicon app.ico
windres app.rc -O coff -F pe-x86-64 -o rsrc_windows_amd64.syso
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H=windowsgui -X main.Version=$(tr -d "[:space:]" < VERSION)" -o ../build/desktop/ServerPanel.exe .
