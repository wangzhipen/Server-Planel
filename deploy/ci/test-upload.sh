#!/usr/bin/env bash
# test-upload.sh: runs upload-package.sh against an ssh server on this
# machine, as the deploy does against the panel server: a first package
# (nothing on the server yet), a second one with files changed, added and
# removed (only what changed), and the second again as a whole package. Each
# time the server's copy must match the package exactly.
#
# Needs sshd and rsync here; CI installs them. Uses ~/.ssh/config host "panel".
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'kill "$(cat "$work/sshd.pid" 2>/dev/null)" 2>/dev/null || true; rm -rf "$work"' EXIT
sshd=$(command -v sshd || echo /usr/sbin/sshd)

# An ssh server for this user only, on a free port.
port=22$((RANDOM % 90 + 10))
ssh-keygen -q -t ed25519 -N '' -f "$work/host_key"
ssh-keygen -q -t ed25519 -N '' -f "$work/client_key"
cp "$work/client_key.pub" "$work/authorized_keys"
cat > "$work/sshd_config" <<CONF
Port $port
ListenAddress 127.0.0.1
HostKey $work/host_key
PidFile $work/sshd.pid
AuthorizedKeysFile $work/authorized_keys
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
StrictModes no
# scp speaks sftp since OpenSSH 9; the deploy server has it, so this one must too.
Subsystem sftp internal-sftp
CONF
"$sshd" -f "$work/sshd_config" -E "$work/sshd.log"
mkdir -p ~/.ssh
chmod 700 ~/.ssh
cat >> ~/.ssh/config <<CONF

Host panel
  HostName 127.0.0.1
  Port $port
  User $(id -un)
  IdentityFile $work/client_key
  IdentitiesOnly yes
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  LogLevel ERROR
CONF
for try in $(seq 1 30); do ssh panel true 2>/dev/null && break; sleep 0.3; done
ssh panel true

dest=sp-upload-test
rm -rf ~/"$dest"
fail=0
check() {
  local name=$1 tree=$2 got=$3
  local want
  want=$( (cd "$tree" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum) )
  if [ "$got" = "$want" ]; then echo "ok    $name"; else echo "FAIL  $name"; diff <(echo "$want") <(echo "$got") | head -20; fail=1; fi
}
package() {  # package <tree> <file>
  tar -czf "$2" -C "$1" .
}

# 1. The first package: big and small files, nested directories.
v1=$work/v1
mkdir -p "$v1/web/static/assets" "$v1/bin"
head -c 6000000 /dev/urandom > "$v1/server-panel"
head -c 3000000 /dev/urandom > "$v1/server-panel-agent"
head -c 2000000 /dev/urandom > "$v1/bin/tool"
for n in $(seq 1 40); do head -c $((n * 1000)) /dev/urandom > "$v1/web/static/assets/a$n.js"; done
echo "v1" > "$v1/VERSION"
echo "gone in v2" > "$v1/web/static/old.css"
package "$v1" "$work/v1.tar.gz"
out=$(cd "$work" && GITHUB_OUTPUT="$work/out1" bash "$here/upload-package.sh" "$work/v1.tar.gz" "$dest")
echo "$out" | sed 's/^/    /'
grep -qx "remote=stage" "$work/out1" && echo "ok    first package goes as changes to the stage" || { echo "FAIL  first package answer: $(cat "$work/out1")"; fail=1; }
check "first package on the server" "$v1" "$(cd ~/"$dest/stage" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum)"

# 2. The next package: one big file changed in a few places, a new file, a
# removed file, the rest as it was.
v2=$work/v2
cp -a "$v1" "$v2"
printf 'patched-one' | dd of="$v2/server-panel" bs=1 seek=100000 conv=notrunc status=none
printf 'patched-two' | dd of="$v2/server-panel" bs=1 seek=4000000 conv=notrunc status=none
touch "$v2/server-panel"
echo "v2" > "$v2/VERSION"
rm "$v2/web/static/old.css"
head -c 50000 /dev/urandom > "$v2/web/static/assets/new.js"
package "$v2" "$work/v2.tar.gz"
out=$(cd "$work" && GITHUB_OUTPUT="$work/out2" bash "$here/upload-package.sh" "$work/v2.tar.gz" "$dest")
echo "$out" | sed 's/^/    /'
grep -qx "remote=stage" "$work/out2" && echo "ok    next package goes as changes" || { echo "FAIL  next package answer: $(cat "$work/out2")"; fail=1; }
check "next package on the server, the removed file gone" "$v2" "$(cd ~/"$dest/stage" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum)"
sent=$(echo "$out" | sed -n 's/.*then \([0-9,]*\) bytes to finish.*/\1/p' | tr -d ,)
changed=$(echo "$out" | sed -n 's/^\([0-9]*\) changed files over.*/\1/p')
[ "${changed:-99}" -le 4 ] && echo "ok    only the changed files were sent ($changed)" || { echo "FAIL  changed files: ${changed:-?}"; fail=1; }
[ -n "$sent" ] && [ "$sent" -lt 1000000 ] && echo "ok    the finishing pass had little left ($sent bytes)" || { echo "FAIL  finishing pass sent ${sent:-?} bytes"; fail=1; }

# 3. The same package as a whole, in parallel pieces (no rsync wanted).
out=$(cd "$work" && UPLOAD_DELTA=0 GITHUB_OUTPUT="$work/out3" bash "$here/upload-package.sh" "$work/v2.tar.gz" "$dest")
echo "$out" | sed 's/^/    /'
grep -qx "remote=v2.tar.gz" "$work/out3" && echo "ok    whole package answer" || { echo "FAIL  whole package answer: $(cat "$work/out3")"; fail=1; }
[ "$(sha256sum < ~/"$dest/v2.tar.gz")" = "$(sha256sum < "$work/v2.tar.gz")" ] && echo "ok    whole package on the server" || { echo "FAIL  whole package differs"; fail=1; }

# 4. A bad spell on the line: every piece stalls past its time limit for the
# first seconds. The pieces must wait, go on and get there within the budget
# instead of giving up after their first tries (r528 failed that way).
shim=$work/shim
mkdir "$shim"
echo $(( $(date +%s) + 8 )) > "$work/slow-until"
cat > "$shim/rsync" <<SHIM
#!/usr/bin/env bash
case " \$* " in (*" --append-verify "*) [ "\$(date +%s)" -ge "\$(cat '$work/slow-until')" ] || exec sleep 30 >/dev/null 2>&1 </dev/null;; esac
exec $(command -v rsync) "\$@"
SHIM
chmod +x "$shim/rsync"
ssh panel "rm -f '$dest/v2.tar.gz'"
out=$(cd "$work" && PATH="$shim:$PATH" UPLOAD_DELTA=0 UPLOAD_TRIES=1 UPLOAD_PART_TIMEOUT=3 UPLOAD_BUDGET=90 GITHUB_OUTPUT="$work/out4" bash "$here/upload-package.sh" "$work/v2.tar.gz" "$dest" 2>&1) || true
echo "$out" | sed 's/^/    /'
echo "$out" | grep -q "did not finish within 3s; the server has" && echo "ok    a stalled piece says how much the server has" || { echo "FAIL  no stall seen"; fail=1; }
grep -qx "remote=v2.tar.gz" "$work/out4" 2>/dev/null && [ "$(sha256sum < ~/"$dest/v2.tar.gz")" = "$(sha256sum < "$work/v2.tar.gz")" ] \
  && echo "ok    the pieces got there after the bad spell" || { echo "FAIL  upload gave up during the bad spell"; fail=1; }

rm -rf ~/"$dest"
exit "$fail"
