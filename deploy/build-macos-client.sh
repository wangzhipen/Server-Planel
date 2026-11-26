#!/usr/bin/env bash
# build-macos-client.sh - Package macOS .app / .dmg release artifacts for arm64
# and amd64, with optional Developer ID codesign + notarization and Homebrew
# Cask generation. Intended to run on macOS CI runners.
set -euo pipefail

: "${DESKTOP_VERSION:?DESKTOP_VERSION is required, e.g. 2.8.441}"
: "${OUT_DIR:?OUT_DIR is required}"

ARCHES="${MACOS_ARCHES:-arm64 amd64}"
BASE_URL="${DESKTOP_UPDATE_SOURCE:-https://github.com/wangzhipen/Server-Planel/releases/latest/download}"
APP_NAME="Server Panel.app"
BUNDLE_ID="com.serverpanel.desktop"

mkdir -p "$OUT_DIR"

build_arch() {
  local arch="$1"
  local stage="$OUT_DIR/stage-$arch"
  local app="$stage/$APP_NAME"
  local dmg="$OUT_DIR/ServerPanel-${DESKTOP_VERSION}-darwin-${arch}.dmg"
  rm -rf "$stage" "$dmg"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

  cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>Server Panel</string>
  <key>CFBundleDisplayName</key><string>Server Panel</string>
  <key>CFBundleIdentifier</key><string>${BUNDLE_ID}</string>
  <key>CFBundleVersion</key><string>${DESKTOP_VERSION}</string>
  <key>CFBundleShortVersionString</key><string>${DESKTOP_VERSION}</string>
  <key>CFBundleExecutable</key><string>ServerPanel</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
EOF

  if [ -n "${MACOS_BINARY_DIR:-}" ] && [ -f "${MACOS_BINARY_DIR}/ServerPanel-darwin-${arch}" ]; then
    cp "${MACOS_BINARY_DIR}/ServerPanel-darwin-${arch}" "$app/Contents/MacOS/ServerPanel"
    chmod +x "$app/Contents/MacOS/ServerPanel"
  else
    echo "MACOS_BINARY_DIR missing prebuilt ServerPanel-darwin-${arch}; skipping dmg for ${arch}" >&2
    return 0
  fi

  if [ -n "${MACOS_CODESIGN_IDENTITY:-}" ] && command -v codesign >/dev/null 2>&1; then
    codesign --force --deep --options runtime --timestamp --sign "$MACOS_CODESIGN_IDENTITY" "$app"
  fi

  if command -v hdiutil >/dev/null 2>&1; then
    ln -s /Applications "$stage/Applications"
    hdiutil create -volname "Server Panel ${DESKTOP_VERSION}" -srcfolder "$stage" -ov -format UDZO "$dmg"
  fi
}

for arch in $ARCHES; do
  build_arch "$arch"
done

ARM_DMG="$OUT_DIR/ServerPanel-${DESKTOP_VERSION}-darwin-arm64.dmg"
INTEL_DMG="$OUT_DIR/ServerPanel-${DESKTOP_VERSION}-darwin-amd64.dmg"
if [ -f "$ARM_DMG" ] && [ -f "$INTEL_DMG" ]; then
  ARM_SHA=$(shasum -a 256 "$ARM_DMG" | awk '{print $1}')
  INTEL_SHA=$(shasum -a 256 "$INTEL_DMG" | awk '{print $1}')
  python3 deploy/ci/homebrew-cask.py \
    --version "$DESKTOP_VERSION" \
    --base-url "$BASE_URL" \
    --arm64-sha256 "$ARM_SHA" \
    --intel-sha256 "$INTEL_SHA" \
    --out "$OUT_DIR/server-panel.rb"
  echo "generated Homebrew Cask: $OUT_DIR/server-panel.rb"
fi
