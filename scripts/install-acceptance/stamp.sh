#!/usr/bin/env bash
# Prints what the install acceptance covers as one hash.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
git ls-files -co --exclude-standard install.sh deploy scripts/install-acceptance | LC_ALL=C sort -u | while IFS= read -r f; do
  if [ -f "$f" ]; then printf '%s %s
' "$f" "$(git hash-object "$f")"; fi
done | git hash-object --stdin
