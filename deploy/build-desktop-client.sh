#!/usr/bin/env bash
# build-desktop-client.sh - build, sign and add the Windows client to a release
# directory. deploy/build-release.sh runs it for every release; the Deploy
# workflow also runs it (through deploy/ci/add-desktop-client.sh) to add the
# client to a server package that CI already built.
#
# Environment: REPO_ROOT (the checkout, for build/cache), SOURCE_POSIX and
# SOURCE_NATIVE (an exported source tree of COMMIT), OUT_POSIX and OUT_NATIVE
# (the release directory), VERSION (build identity v<x.y.z>-<commit>-r<N>),
# PRODUCT_VERSION, COMMIT, and DESKTOP_UPDATE_KEY_FILE and the optional
# signing settings described below.
set -euo pipefail
: "${REPO_ROOT:?}" "${SOURCE_POSIX:?}" "${SOURCE_NATIVE:?}" "${OUT_POSIX:?}" "${OUT_NATIVE:?}" "${VERSION:?}" "${PRODUCT_VERSION:?}" "${COMMIT:?}"
cd "$REPO_ROOT"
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
  # offline package (client + pack + optional offline WebView2 runtime installer).
  # It is made once and kept in build/cache; the client accepts only the pack
  # whose checksum it was built with.
  QEMU_PACK="$REPO_ROOT/build/cache/qemu/qemu-win64.zip"
  QEMU_WANT=$(sed -n 's/^[[:space:]]*qemuPackSHA256[[:space:]]*=[[:space:]]*"\([0-9a-f]*\)".*/\1/p' "$SOURCE_POSIX/desktop/vmlab_qemupack.go")
  WV2_INSTALLER="${WEBVIEW2_OFFLINE_INSTALLER:-$REPO_ROOT/build/cache/webview2/MicrosoftEdgeWebView2RuntimeInstallerX64.exe}"
  BUNDLE_ARGS=("$OUT_NATIVE/desktop/ServerPanel-offline.zip" "$OUT_NATIVE/desktop/ServerPanel.exe")
  if [ -f "$QEMU_PACK" ] && [ "$(sha256sum < "$QEMU_PACK" | cut -d' ' -f1)" = "$QEMU_WANT" ]; then
    cp "$QEMU_PACK" "$OUT_POSIX/desktop/qemu-win64.zip"
    BUNDLE_ARGS+=("$OUT_NATIVE/desktop/qemu-win64.zip")
  else
    echo "QEMU pack missing or not the one the client expects ($QEMU_PACK): the lab falls back to the official installer" >&2
  fi
  if [ -f "$WV2_INSTALLER" ]; then
    cp "$WV2_INSTALLER" "$OUT_POSIX/desktop/MicrosoftEdgeWebView2RuntimeInstallerX64.exe"
    BUNDLE_ARGS+=("$OUT_NATIVE/desktop/MicrosoftEdgeWebView2RuntimeInstallerX64.exe")
    echo "bundled offline WebView2 runtime installer into ServerPanel-offline.zip"
  fi
  if [ "${#BUNDLE_ARGS[@]}" -gt 2 ]; then
    (cd "$SOURCE_POSIX/desktop" && go run ./tools/qemupack bundle "${BUNDLE_ARGS[@]}")
  fi
else
  echo "desktop client skipped: no signing key on this machine" >&2
fi
