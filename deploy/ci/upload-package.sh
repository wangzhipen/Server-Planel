#!/usr/bin/env bash
# upload-package.sh <file> <remote directory under the deploy user's home>
#
# Copies the release package to the panel server (ssh host "panel") in
# several pieces over parallel connections: one connection from GitHub to the
# server tops out around 1 MB/s and now and then stalls for many minutes.
# Each piece has its own time limit and is sent again when it runs over;
# the server joins the pieces and checks the whole file's SHA-256.
set -euo pipefail
file=${1:?file}
dest=${2:?remote directory}
parts=${UPLOAD_PARTS:-4}
tries=${UPLOAD_TRIES:-3}
limit=${UPLOAD_PART_TIMEOUT:-150}
case "$dest" in (*[!A-Za-z0-9._/-]*|''|/*|*..*) echo "invalid remote directory: $dest" >&2; exit 2;; esac
name=$(basename "$file")
case "$name" in (*[!A-Za-z0-9._-]*|''|.*) echo "invalid file name: $name" >&2; exit 2;; esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
split -n "$parts" -d -a 2 "$file" "$work/$name.part"
sum=$(sha256sum "$file" | cut -d' ' -f1)
# shellcheck disable=SC2029  # the names were checked above
ssh panel "install -d -m 700 '$dest' && rm -f '$dest/$name' '$dest/$name'.part*"

send() {
  local part=$1 try
  for try in $(seq 1 "$tries"); do
    if timeout "$limit" scp -q "$part" "panel:$dest/"; then return 0; fi
    echo "::warning::$(basename "$part"): try $try of $tries did not finish within ${limit}s"
  done
  return 1
}
start=$(date +%s)
pids=()
for part in "$work/$name".part*; do send "$part" & pids+=("$!"); done
failed=0
for pid in "${pids[@]}"; do wait "$pid" || failed=1; done
[ "$failed" = 0 ] || { echo "::error::the release package did not reach the server" >&2; exit 1; }
# shellcheck disable=SC2029
ssh panel "cd '$dest' && cat '$name'.part* > '$name.tmp' && echo '$sum  $name.tmp' | sha256sum -c --quiet && mv '$name.tmp' '$name' && rm -f '$name'.part*"
seconds=$(( $(date +%s) - start ))
size=$(stat -c %s "$file")
echo "uploaded $name ($((size / 1048576)) MB) in ${seconds}s over $parts connections"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  echo "Package upload: $((size / 1048576)) MB in ${seconds}s over $parts connections." >> "$GITHUB_STEP_SUMMARY"
fi
