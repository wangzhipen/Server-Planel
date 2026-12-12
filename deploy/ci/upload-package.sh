#!/usr/bin/env bash
# upload-package.sh <file> <remote directory under the deploy user's home>
#
# Gets the release package to the panel server (ssh host "panel").
#
# First choice, only what changed: the server keeps the unpacked previous
# package in <remote directory>/stage, and rsync sends just the parts of the
# files that differ (most of a release is the same binaries with a new
# version string, and unchanged web assets). The server then checks every
# file against the package's SHA-256 list. The answer, for the next step, is
# "remote=stage" in $GITHUB_OUTPUT.
#
# Otherwise (no rsync on either side, or it fails or stalls), the whole
# package goes in several pieces over parallel connections: one connection
# from GitHub to the server tops out around 1 MB/s and now and then stalls
# for many minutes. Each piece has its own time limit and is sent again when
# it runs over; the server joins the pieces and checks the whole file's
# SHA-256. The answer is "remote=<file name>".
set -euo pipefail
file=${1:?file}
dest=${2:?remote directory}
parts=${UPLOAD_PARTS:-4}
tries=${UPLOAD_TRIES:-3}
# Two stalled tries of the changes say the connection is in a bad spell; the
# whole package in parallel pieces gets through one more often than a third
# try does. The pieces then keep going (each try goes on from what the server
# already has) until the whole upload has used UPLOAD_BUDGET seconds: a bad
# spell on this line can last ten minutes or more (r509, r517, r528 each
# failed after three short tries of every piece and went through on a later
# run). Between tries a piece waits a little, longer each time, and the log
# says how much of it the server has, so a slow line and a dead one can be
# told apart.
delta_tries=${UPLOAD_DELTA_TRIES:-2}
limit=${UPLOAD_PART_TIMEOUT:-150}
budget=${UPLOAD_BUDGET:-2100}
deadline=$(( $(date +%s) + budget ))
case "$dest" in (*[!A-Za-z0-9._/-]*|''|/*|*..*) echo "invalid remote directory: $dest" >&2; exit 2;; esac
name=$(basename "$file")
case "$name" in (*[!A-Za-z0-9._-]*|''|.*) echo "invalid file name: $name" >&2; exit 2;; esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

answer() {
  [ -z "${GITHUB_OUTPUT:-}" ] || echo "remote=$1" >> "$GITHUB_OUTPUT"
}
summary() {
  echo "$1"
  [ -z "${GITHUB_STEP_SUMMARY:-}" ] || echo "$1" >> "$GITHUB_STEP_SUMMARY"
}

# streams sends the files listed in $1 (paths relative to the tree, one per
# line) over $parts rsync connections at once, the biggest files spread first
# so the connections finish together. A connection that runs over its time
# limit is tried again and goes on from what it already sent (--partial).
streams() {
  local list=$1 tree=$2 n=0 k try failed=0
  local pids=()
  for k in $(seq 0 $((parts - 1))); do : > "$work/stream$k"; echo 0 > "$work/load$k"; done
  # Largest first, each to the connection with the least so far.
  while IFS=$'\t' read -r size path; do
    local best=0 least
    least=$(cat "$work/load0")
    for k in $(seq 1 $((parts - 1))); do
      if [ "$(cat "$work/load$k")" -lt "$least" ]; then best=$k; least=$(cat "$work/load$k"); fi
    done
    printf '%s\n' "$path" >> "$work/stream$best"
    echo $((least + size)) > "$work/load$best"
    n=$((n + 1))
  done < <(while IFS= read -r path; do printf '%s\t%s\n' "$(stat -c %s "$tree/$path")" "$path"; done < "$list" | sort -t$'\t' -k1,1nr)
  stream() {
    local k=$1 try
    for try in $(seq 1 "$delta_tries"); do
      if timeout "$limit" rsync -a --partial -z --timeout=60 --files-from="$work/stream$k" -e ssh "$tree/" "panel:$dest/stage/"; then return 0; fi
      echo "::warning::changes, connection $((k + 1)): try $try of $delta_tries did not finish within ${limit}s"
    done
    return 1
  }
  for k in $(seq 0 $((parts - 1))); do
    [ -s "$work/stream$k" ] || continue
    stream "$k" & pids+=("$!")
  done
  for k in "${pids[@]}"; do wait "$k" || failed=1; done
  echo "$n changed files over ${#pids[@]} connections"
  return "$failed"
}

delta() {
  [ "${UPLOAD_DELTA:-1}" = 1 ] || return 1
  command -v rsync >/dev/null || { echo "no rsync here; sending the whole package"; return 1; }
  # shellcheck disable=SC2029
  ssh panel "command -v rsync >/dev/null && install -d -m 700 '$dest' '$dest/stage'" || { echo "no rsync on the server; sending the whole package"; return 1; }
  local tree=$work/tree start try sent
  mkdir "$tree"
  tar -xzf "$file" -C "$tree"
  (cd "$tree" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 -r sha256sum) > "$work/manifest.sha256"
  start=$(date +%s)
  # Which files differ from the server's copy (size or time; the package's
  # files all carry its build time, so a file built again is listed).
  if ! timeout 120 rsync -a --dry-run --out-format='%n' -e ssh "$tree/" "panel:$dest/stage/" > "$work/changed.all"; then
    echo "::warning::could not list what changed"
    return 1
  fi
  grep -v '/$' "$work/changed.all" > "$work/changed" || true
  # Each changed file goes over its own share of the connections: one
  # connection tops out around 1 MB/s and now and then stalls for minutes.
  if [ -s "$work/changed" ] && ! streams "$work/changed" "$tree"; then
    echo "::warning::sending the changes did not finish"
    return 1
  fi
  for try in $(seq 1 "$delta_tries"); do
    # What is left: files removed from the package, times, and anything the
    # connections above missed. Usually nothing to send.
    if sent=$(timeout "${UPLOAD_DELTA_TIMEOUT:-120}" rsync -a --delete --partial -z --timeout=60 --stats \
        -e ssh "$tree/" "panel:$dest/stage/" | sed -n 's/^Total bytes sent: //p'); then
      timeout 60 scp -q "$work/manifest.sha256" "panel:$dest/manifest.sha256" || continue
      # shellcheck disable=SC2029
      if ssh panel "cd '$dest/stage' && sha256sum -c --quiet ../manifest.sha256 && [ \"\$(find . -type f | wc -l)\" = \"\$(wc -l < ../manifest.sha256)\" ]"; then
        summary "Package upload: only what changed ($(wc -l < "$work/changed") files over up to $parts connections, then ${sent:-?} bytes to finish) in $(( $(date +%s) - start ))s ($(( $(stat -c %s "$file") / 1048576 )) MB package)."
        answer stage
        return 0
      fi
      echo "::warning::the server's copy does not match the package after try $try"
    else
      echo "::warning::finishing the changes: try $try of $delta_tries did not finish"
    fi
  done
  return 1
}
if delta; then exit 0; fi
echo "::notice::sending the whole package instead of only what changed"

split -n "$parts" -d -a 2 "$file" "$work/$name.part"
sum=$(sha256sum "$file" | cut -d' ' -f1)
# shellcheck disable=SC2029  # the names were checked above
ssh panel "install -d -m 700 '$dest' && rm -f '$dest/$name' '$dest/$name'.part*"

# With rsync on both sides a piece that ran over its time limit goes on from
# where it stopped on the next try (--partial --append-verify, which checks
# the whole piece at the end); scp starts every try from the first byte, so
# on a slow line the same first part of a piece is sent again and again.
resume=0
if command -v rsync >/dev/null && ssh panel "command -v rsync >/dev/null"; then resume=1; fi
# have prints how many bytes of a piece the server holds (rsync keeps a
# piece cut off by the time limit under its own name with --partial).
have() {
  # shellcheck disable=SC2029
  timeout 30 ssh panel "stat -c %s '$dest/$(basename "$1")' 2>/dev/null || echo 0" 2>/dev/null || echo "?"
}
send() {
  local part=$1 try=0 pause=10 size
  size=$(stat -c %s "$part")
  while :; do
    try=$((try + 1))
    if [ "$resume" = 1 ]; then
      if timeout "$limit" rsync -q --partial --append-verify --timeout=60 -e ssh "$part" "panel:$dest/"; then return 0; fi
    elif timeout "$limit" scp -q "$part" "panel:$dest/"; then
      return 0
    fi
    echo "::warning::$(basename "$part"): try $try did not finish within ${limit}s; the server has $(have "$part") of $size bytes"
    # The first $tries tries back to back; after that, only while the budget
    # lasts, with a growing pause so a stalled line has time to recover.
    if [ "$try" -ge "$tries" ]; then
      [ $(( $(date +%s) + pause + limit )) -le "$deadline" ] || return 1
      sleep "$pause"
      [ "$pause" -ge 60 ] || pause=$((pause * 2))
    fi
  done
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
summary "Package upload: whole package, $((size / 1048576)) MB in ${seconds}s over $parts connections."
answer "$name"
