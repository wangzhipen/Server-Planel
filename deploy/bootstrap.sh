#!/usr/bin/env bash
# Minimal, auditable bootstrap.  All lifecycle policy lives in panel-installer;
# this script only verifies and starts that binary.
set -euo pipefail

INSTALLER_BIN=${PANEL_INSTALLER_BIN:-}
INSTALLER_URL=${PANEL_INSTALLER_URL:-}
INSTALLER_SHA256=${PANEL_INSTALLER_SHA256:-}
TMP_DIR=${PANEL_INSTALLER_TMP:-/tmp/server-panel-installer}

[ "$(id -u)" -eq 0 ] || { echo "需要 root/sudo 才能安装 Server Panel" >&2; exit 1; }

if [ -z "$INSTALLER_BIN" ]; then
  [ -n "$INSTALLER_URL" ] || { echo "请提供 PANEL_INSTALLER_BIN 或已校验的 PANEL_INSTALLER_URL" >&2; exit 1; }
  case "$INSTALLER_URL" in https://*) ;; *) echo "安装器下载地址必须使用 HTTPS" >&2; exit 1;; esac
  [ -n "$INSTALLER_SHA256" ] || { echo "远程安装器必须同时提供 PANEL_INSTALLER_SHA256" >&2; exit 1; }
  case "$INSTALLER_SHA256" in (''|*[!a-fA-F0-9]*) echo "安装器 sha256 无效" >&2; exit 1;; esac
  [ "${#INSTALLER_SHA256}" -eq 64 ] || { echo "安装器 sha256 长度无效" >&2; exit 1; }
  install -d -m 700 "$TMP_DIR"
  INSTALLER_BIN="$TMP_DIR/panel-installer"
  curl --fail --silent --show-error --proto '=https' --tlsv1.2 --max-redirs 0 --output "$INSTALLER_BIN.part" "$INSTALLER_URL"
  printf '%s  %s\n' "$INSTALLER_SHA256" "$INSTALLER_BIN.part" | sha256sum --check --status
  mv "$INSTALLER_BIN.part" "$INSTALLER_BIN"
  chmod 700 "$INSTALLER_BIN"
fi

exec "$INSTALLER_BIN" "$@"
