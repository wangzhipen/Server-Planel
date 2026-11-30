#!/usr/bin/env bash
# run-vm.sh [IMAGE...] - the install acceptance before a release: boots a clean
# VM from each cloud image, runs guest.sh in it with this working tree's
# install.sh and deploy/, and deletes the VM. Downloads nothing: without
# arguments it takes every cloud image in IMAGE_DIR.
#
# Needs QEMU with hardware acceleration and one built release in build/pkg
# (its files are the skeleton; the binaries are replaced by fakes).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
HERE="$ROOT/scripts/install-acceptance"
IMAGE_DIR=${IMAGE_DIR:-/d/ServerPanel-VMLab/images}
if [ "${OS:-}" = Windows_NT ]; then
  QEMU="/c/Program Files/qemu/qemu-system-x86_64.exe"; QIMG="/c/Program Files/qemu/qemu-img.exe"; ACCEL=whpx,kernel-irqchip=off
  PYTHON=python; native() { cygpath -m "$1"; }
else
  QEMU=$(command -v qemu-system-x86_64); QIMG=$(command -v qemu-img); ACCEL=kvm
  PYTHON=python3; native() { printf '%s' "$1"; }
fi
ALL=0; STAMP=$(bash "$HERE/stamp.sh")
[ $# -gt 0 ] || { ALL=1; set -- "$IMAGE_DIR"/*cloudimg*.img "$IMAGE_DIR"/*GenericCloud*.qcow2; }
PKG=$(ls -t "$ROOT"/build/pkg/*.tar.gz 2>/dev/null | head -n 1)
[ -n "$PKG" ] || { echo "no release in build/pkg" >&2; exit 2; }

WORK="$ROOT/build/tmp/install-vm-$$"
mkdir -p "$WORK"
PIDS=()
cleanup() {
  for pid in "${PIDS[@]}"; do kill "$pid" 2>/dev/null || true; done
  sleep 2
  rm -rf "$WORK"
}
trap cleanup EXIT
free_port() { "$PYTHON" -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'; }

ssh-keygen -q -t ed25519 -N '' -f "$WORK/key"
(cd "$ROOT" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$WORK/fakepanel" ./scripts/install-acceptance/fakepanel)
# LF line ends whatever git wrote into this working tree.
mkdir -p "$WORK/put/deploy-new"
cp -r "$ROOT/deploy/." "$WORK/put/deploy-new/"
cp "$ROOT/install.sh" "$HERE/guest.sh" "$HERE/drive.py" "$WORK/fakepanel" "$WORK/put/"
find "$WORK/put" -type f \( -name '*.sh' -o -name '*.py' -o -name '*.service' -o -name '*.path' -o -name '*.timer' -o -name '*.yml' \) -exec sed -i 's/\r$//' {} +
tar -C "$WORK/put" --owner=0 --group=0 --mode='u+rwX,go+rX,go-w' -czf "$WORK/put.tar.gz" .
HTTP=$(free_port)
(cd "$WORK" && exec "$PYTHON" -m http.server "$HTTP" --bind 127.0.0.1 >/dev/null 2>&1) & PIDS+=($!)

FAILED=0
for image in "$@"; do
  [ -f "$image" ] || { echo "no such image: $image" >&2; FAILED=1; continue; }
  name=$(basename "$image" | cut -c1-12 | tr -dc 'a-zA-Z0-9-')
  echo "== $(basename "$image")"
  port=$(free_port)
  mkdir -p "$WORK/seed-$name"
  printf 'instance-id: %s-%s\nlocal-hostname: sp-%s\n' "$name" "$$" "$name" > "$WORK/seed-$name/meta-data"
  printf '#cloud-config\ndisable_root: false\nusers:\n  - name: root\n    ssh_authorized_keys:\n      - %s\n' "$(cat "$WORK/key.pub")" > "$WORK/seed-$name/user-data"
  : > "$WORK/seed-$name/vendor-data"
  "$QIMG" create -q -f qcow2 -b "$(native "$image")" -F qcow2 "$(native "$WORK/$name.qcow2")" 20G
  "$QEMU" -name "sp-accept-$name" -machine q35 -accel "$ACCEL" -cpu host -smp 2 -m 3072 \
    -drive "file=$(native "$WORK/$name.qcow2"),if=virtio,cache=unsafe" -smbios "type=1,serial=ds=nocloud;s=http://10.0.2.2:$HTTP/seed-$name/" \
    -netdev "user,id=n0,hostfwd=tcp:127.0.0.1:$port-:22" -device virtio-net-pci,netdev=n0 -device virtio-rng-pci \
    -display none -serial "file:$(native "$WORK/$name.log")" > "$WORK/$name.qemu" 2>&1 & vm=$!; PIDS+=("$vm")
  guest() { ssh -i "$WORK/key" -o StrictHostKeyChecking=no -o UserKnownHostsFile="$WORK/known-$name" -o LogLevel=ERROR -o ConnectTimeout=8 -o ServerAliveInterval=15 -p "$port" root@127.0.0.1 "$@"; }
  up=0
  for _ in $(seq 60); do
    if guest true 2>/dev/null; then up=1; break; fi
    kill -0 "$vm" 2>/dev/null || break
    sleep 4
  done
  if [ $up = 0 ]; then echo "!! the VM did not come up"; cat "$WORK/$name.qemu"; tail -n 15 "$WORK/$name.log" 2>/dev/null || true; FAILED=1; kill "$vm" 2>/dev/null || true; continue; fi
  guest 'cloud-init status --wait >/dev/null 2>&1; mkdir -p release; cat > put.tar.gz; tar -xzf put.tar.gz' < "$WORK/put.tar.gz"
  guest 'tar -xzf - -C release' < "$PKG"
  # A release may hold its files in one directory.
  guest '[ -f release/VERSION ] || { d=$(ls -d release/*/ | head -n 1); mv "$d"* release/; }'
  log="$ROOT/build/install-acceptance-$name.log"
  guest 'bash guest.sh' > "$log" 2>&1 || true
  grep -a '^FAIL' "$log" || true
  result=$(grep -a '^passed [0-9]* failed [0-9]*$' "$log" | tail -n 1)
  echo "${result:-did not finish, see $log}"
  case "$result" in "passed "*" failed 0") ;; *) FAILED=1 ;; esac
  guest poweroff 2>/dev/null || true
  for _ in $(seq 15); do kill -0 "$vm" 2>/dev/null || break; sleep 1; done
  kill "$vm" 2>/dev/null || true
done
# The release script asks for this when the installer changed.
if [ $FAILED = 0 ]; then
  echo "install acceptance passed"
  [ $ALL = 0 ] || printf '%s
' "$STAMP" > "$ROOT/build/install-acceptance-pass"
fi
exit $FAILED
