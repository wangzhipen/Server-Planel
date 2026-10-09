#!/usr/bin/env sh
# Canonical Linux entry point: dedicated V8 identity and structured helpers.
set -eu
restore_echo() { if [ -t 0 ]; then stty echo 2>/dev/null || true; fi; }
trap restore_echo EXIT
trap 'exit 1' HUP INT TERM
if [ -t 0 ]; then
  printf 'Supply the one-time enrollment token on stdin when initial enrollment is needed.\n' >&2
  stty -echo
fi
"$(dirname "$0")/install-v8-linux.sh" "${1:-./server-panel-agent}"
