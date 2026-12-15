#!/usr/bin/env bash
# install.sh - one-click installation of Server Panel.
# 一键安装面板：解压源码包（或发布包）后，在该目录执行  sudo bash install.sh
#
#   bash install.sh                     interactive / 交互安装
#   bash install.sh -y                  accept the defaults / 全部默认值
#
#   --dir DIR                  install directory / 安装目录      (default /opt/server-panel)
#   --port N                   HTTPS port / 面板端口              (default 8443)
#   --admin-user NAME          first administrator / 管理员账号   (default admin)
#   --admin-password-file F    its password, first line of F ("-": standard input)
#                              without it: a random one-time password is shown
#   --lite                     no remote desktop gateway, no monitoring history
#                              轻量安装：不装 guacd 和 Prometheus
#   --mirror auto|cn|global    download sources / 下载源          (default auto)
#   --tune | --no-tune         raise kernel limits that are too low / 调整内核参数
#   --no-firewall              leave the firewall alone / 不改防火墙
#   --keep-build               keep the toolchain for the next build / 保留编译工具
#   --check                    only check the package and this server / 只检测环境
#   --no-verify                do not check the package's files (after changing them
#                              yourself) / 不校验安装包（自己改过文件时用）
#   --restore FILE             a new server only: install, then restore the panel
#                              from a panel-backup file (cold standby, see
#                              deploy/panel-restore.sh) / 新服务器上从面板备份恢复
#   --uninstall [--purge]      remove the panel (--purge: and all data) / 卸载
#   --lang zh|en
#
# Running it again upgrades an installed panel, or continues an installation
# that did not finish.
set -euo pipefail
umask 022

SELF=$(readlink -f "${BASH_SOURCE[0]}")
ROOT=$(dirname "$SELF")
LANGUAGE=zh
DIR=/opt/server-panel; DIR_SET=0
PORT=8443; PORT_SET=0
ADMIN=admin; ADMIN_SET=0
PASSWORD_FILE=""
PASSWORD=""
LITE=0; LITE_SET=0
MIRROR=auto
TUNE=""
FIREWALL=1
YES=0
ACTION=install
RESTORE=""
RESTORE_PASSPHRASE=${PANEL_BACKUP_PASSPHRASE:-}
PURGE=0
KEEP_BUILD=0
VERIFY=1
# The key releases are signed with (Ed25519); the same one is in docs/install.md.
RELEASE_KEY=MCowBQYDK2VwAyEABHsY0lS1XZoa9sOkVHeBRVEfk28AkVkkXAj/0Tw95t8=

BASE=/opt/server-panel
ENV_FILE=/etc/server-panel.env
STATE_DIR=/etc/server-panel
CONF=$STATE_DIR/install.conf
INCOMPLETE=$STATE_DIR/install-incomplete
LOG=/var/log/server-panel-install.log
UNITS=/etc/systemd/system

m() { if [ "$LANGUAGE" = en ]; then printf '%s' "$2"; else printf '%s' "$1"; fi; }
if [ -t 1 ]; then B=$'\e[1m'; G=$'\e[32m'; Y=$'\e[33m'; R=$'\e[31m'; N=$'\e[0m'; else B=""; G=""; Y=""; R=""; N=""; fi
ok() { printf '  %s✓%s %s\n' "$G" "$N" "$*"; }
WARNINGS=0
warn() { WARNINGS=$((WARNINGS + 1)); printf '  %s!%s %s\n' "$Y" "$N" "$*"; }
hint() { printf '    → %s\n' "$*"; }
bad() { printf '  %s✗%s %s\n' "$R" "$N" "$*" >&2; }
die() { bad "$*"; exit 1; }
title() { printf '\n%s%s%s\n' "$B" "$*" "$N"; }

need() { [ "$#" -ge 2 ] || { echo "$1: a value is missing" >&2; exit 2; }; }
while [ $# -gt 0 ]; do
  case "$1" in
    -y|--yes) YES=1 ;;
    --dir) need "$@"; DIR=$2; DIR_SET=1; shift ;;
    --port) need "$@"; PORT=$2; PORT_SET=1; shift ;;
    --admin-user) need "$@"; ADMIN=$2; ADMIN_SET=1; shift ;;
    --admin-password-file) need "$@"; PASSWORD_FILE=$2; shift ;;
    --lite) LITE=1; LITE_SET=1 ;;
    --mirror) need "$@"; MIRROR=$2; shift ;;
    --tune) TUNE=1 ;;
    --no-tune) TUNE=0 ;;
    --no-firewall) FIREWALL=0 ;;
    --keep-build) KEEP_BUILD=1 ;;
    --check) ACTION=check ;;
    --no-verify) VERIFY=0 ;;
    --uninstall) ACTION=uninstall ;;
    --restore) need "$@"; RESTORE=$(readlink -f "$2"); shift ;;
    --purge) PURGE=1 ;;
    --lang) need "$@"; LANGUAGE=$2; shift ;;
    -h|--help) sed -n '2,26p' "$SELF" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option: $1 (see --help)" >&2; exit 2 ;;
  esac
  shift
done
case "$MIRROR" in auto|cn|global) ;; *) die "--mirror: auto, cn, global" ;; esac
case "$LANGUAGE" in zh|en) ;; *) LANGUAGE=zh ;; esac

[ "$(uname -s)" = Linux ] || die "$(m '只能在 Linux 服务器上安装' 'only Linux servers are supported')"
if [ "$(id -u)" -ne 0 ]; then
  # Arguments were consumed above; they are handed over through sudo as they were.
  die "$(m '请用 root 运行：sudo bash install.sh' 'run it as root: sudo bash install.sh')"
fi

# --- what is in this directory ------------------------------------------------
KIND=""
if [ -f "$ROOT/release-manifest.json" ] && [ -f "$ROOT/server-panel" ]; then KIND=release
elif [ -f "$ROOT/go.mod" ] && [ -f "$ROOT/deploy/build-on-server.sh" ]; then KIND=source
else die "$(m '安装文件不完整：请把整个压缩包解压后，在解压出的目录里运行' 'files are missing: extract the whole package and run this inside it')"
fi

has() { command -v "$1" >/dev/null 2>&1; }
port_busy() { # any listener on the TCP port
  local hex
  hex=$(printf '%04X' "$1")
  cat /proc/net/tcp /proc/net/tcp6 2>/dev/null | awk -v p=":$hex" '$4 == "0A" && substr($2, length($2) - 4) == p {found = 1} END {exit !found}'
}
free_port() { # FIRST: the first free port from it on
  local p=$1
  while port_busy "$p" || [ "$p" = "${PORT:-}" ]; do p=$((p + 1)); done
  echo "$p"
}
existing_parent() { local p=$1; while [ ! -d "$p" ]; do p=$(dirname "$p"); done; echo "$p"; }
free_mb() { df -Pk "$(existing_parent "$1")" 2>/dev/null | awk 'NR == 2 {print int($4 / 1024)}'; }
conf() { sed -n "s/^$1=//p" "$CONF" 2>/dev/null | tail -n 1 || true; }
env_value() { sed -n "s/^$1=//p" "$ENV_FILE" 2>/dev/null | tail -n 1 || true; }
set_env() { # NAME VALUE in the panel's environment file
  if grep -q "^$1=" "$ENV_FILE" 2>/dev/null; then sed -i "s|^$1=.*|$1=$2|" "$ENV_FILE"
  else (umask 077; printf '%s=%s\n' "$1" "$2" >> "$ENV_FILE"); fi
}

# --- uninstall ----------------------------------------------------------------
if [ "$ACTION" = uninstall ]; then
  title "$(m '卸载面板' 'Uninstall the panel')"
  if [ "$PURGE" = 1 ]; then
    warn "$(m '将删除面板程序、数据库、备份、虚拟机磁盘、应用数据和全部设置，无法恢复' 'this deletes the panel, its database, backups, VM disks, app data and all settings; it cannot be undone')"
    if [ "$YES" != 1 ]; then
      [ -r /dev/tty ] || die "$(m '请在终端中运行，或加 -y' 'run it in a terminal, or add -y')"
      read -r -p "  $(m '输入 DELETE 确认：' 'type DELETE to confirm: ')" answer < /dev/tty
      [ "$answer" = DELETE ] || die "$(m '已取消' 'cancelled')"
    fi
    PURGE=all bash "$ROOT/deploy/uninstall.sh"
  else
    PURGE=0 bash "$ROOT/deploy/uninstall.sh"
    echo "  $(m '数据已保留；再次运行 bash install.sh 会接着使用。彻底删除：bash install.sh --uninstall --purge' 'data is kept and used by the next installation. To delete it: bash install.sh --uninstall --purge')"
    # The release pointer goes, so the next run installs again; data stays.
    rm -f "$BASE/current"
  fi
  exit 0
fi

# Nothing may end without saying why.
trap 'bad "install.sh: line $LINENO: $BASH_COMMAND"' ERR

# --- the package itself ---------------------------------------------------------
# What went wrong with the files a list names, or nothing.
damaged() { # DIR LIST
  (cd "$1" && LC_ALL=C sha256sum -c "$2" 2>/dev/null | sed -n -e 's/: FAILED open or read$/ (missing)/p' -e 's/: FAILED$//p' || true)
}
verify_package() {
  local list=$ROOT/PACKAGE.sha256 marker=$ROOT/.build/verified bad_files work result
  title "$(m '校验安装包' 'Checking the package')"
  if [ "$VERIFY" = 0 ]; then warn "$(m '已按 --no-verify 跳过' 'skipped (--no-verify)')"; return 0; fi
  if [ ! -f "$list" ]; then
    if [ "$KIND" = source ]; then ok "$(m '没有校验清单（直接下载的源码），跳过' 'no checksum list (a plain source download); skipped')"
    else
      # Older releases list only their programs.
      bad_files=$(damaged "$ROOT" SHA256SUMS)
      [ -z "$bad_files" ] || damaged_package "$bad_files"
      warn "$(m '安装包没有完整的校验清单，只核对了程序文件' 'the package has no full checksum list; only its programs were checked')"
    fi
  else
    result=unchecked
    if [ ! -f "$list.sig" ]; then result=unsigned
    elif has openssl && openssl pkeyutl -help 2>&1 | grep -q -- -rawin; then
      work=$(mktemp -d)
      printf -- '-----BEGIN PUBLIC KEY-----\n%s\n-----END PUBLIC KEY-----\n' "$RELEASE_KEY" > "$work/key"
      if openssl pkeyutl -verify -pubin -inkey "$work/key" -rawin -in "$list" -sigfile "$list.sig" >/dev/null 2>&1; then result=good; else result=wrong; fi
      rm -rf "$work"
    fi
    if [ "$result" = wrong ]; then
      bad "$(m '签名不正确：这不是官方发布的安装包，或者校验清单被改动过' 'the signature is wrong: not an official package, or its checksum list was changed')"
      hint "$(m '请从原来的地方重新下载；不要继续安装' 'download it again from where it came from; do not go on')"
      exit 1
    fi
    # Building changes some of a source package's files; it is checked once.
    if [ "$KIND" = source ] && [ "$(cat "$marker" 2>/dev/null)" = "$(sha256sum "$list" | cut -c1-64)" ]; then :
    else
      bad_files=$(damaged "$ROOT" PACKAGE.sha256)
      [ -z "$bad_files" ] || damaged_package "$bad_files"
      if [ "$KIND" = source ]; then install -d -m 755 "$ROOT/.build"; sha256sum "$list" | cut -c1-64 > "$marker"; fi
    fi
    case "$result" in
      good) ok "$(m "文件完整（$(grep -c '^[0-9a-f]' "$list") 个），官方签名正确" "all $(grep -c '^[0-9a-f]' "$list") files are intact and the official signature is right")" ;;
      unsigned) warn "$(m '文件完整，但这个安装包没有签名' 'all files are intact, but the package is not signed')" ;;
      *) warn "$(m '文件完整；这个系统的 openssl 太旧，没有核对签名' 'all files are intact; the openssl here is too old to check the signature')" ;;
    esac
  fi
}
damaged_package() {
  bad "$(m "安装包不完整，或有文件被改动过（$(printf '%s\n' "$1" | wc -l) 个）：" "the package is incomplete or was changed ($(printf '%s\n' "$1" | wc -l) files):")"
  printf '%s\n' "$1" | head -n 8 | sed 's/^/      /' >&2
  hint "$(m '请重新下载并完整解压；如果是你自己改的，加 --no-verify' 'download and extract it again; if you changed the files yourself, add --no-verify')"
  exit 1
}

# --- examine this server -------------------------------------------------------
# shellcheck disable=SC1091
OS_ID=$(. /etc/os-release 2>/dev/null; echo "${ID:-unknown}")
# shellcheck disable=SC1091
OS_NAME=$(. /etc/os-release 2>/dev/null; echo "${PRETTY_NAME:-unknown}")
# shellcheck disable=SC1091
OS_MAJOR=$(. /etc/os-release 2>/dev/null; echo "${VERSION_ID:-0}" | sed 's/[^0-9].*//')
KERNEL=$(uname -r)
MEMORY=$(awk '/^MemTotal:/ {print int($2 / 1024)}' /proc/meminfo)
SWAP=$(awk '/^SwapTotal:/ {print int($2 / 1024)}' /proc/meminfo)
CORES=$(nproc 2>/dev/null || echo 1)
SYSTEMD=$(systemctl --version 2>/dev/null | awk 'NR == 1 {print $2}' | tr -cd '0-9' || true)
PKG=""
for manager in apt-get dnf yum zypper; do if has "$manager"; then PKG=$manager; break; fi; done
FATAL=0
FATALS=0
fatal() { bad "$*"; FATAL=1; FATALS=$((FATALS + 1)); }

# Kernel parameters: name, the least value the panel, Docker and the log
# watchers work well with.
SYSCTLS="fs.inotify.max_user_watches=65536 fs.inotify.max_user_instances=512 fs.file-max=200000 net.core.somaxconn=1024"
LOW_SYSCTLS=""
sysctl_value() { cat "/proc/sys/$(printf '%s' "$1" | tr . /)" 2>/dev/null || true; }

examine() {
  title "$(m '检测服务器环境' 'Examining this server')"
  local supported=0 entry name want have virt tested=0
  case "$OS_ID" in
    ubuntu) [ "${OS_MAJOR:-0}" -ge 20 ] && tested=1 ;;
    debian) [ "${OS_MAJOR:-0}" -ge 11 ] && tested=1 ;;
    rocky|almalinux|rhel|centos|ol|opencloudos|anolis|tencentos|alinux|fedora|openEuler|openeuler) tested=1 ;;
  esac
  [ -n "$PKG" ] && supported=1
  if [ "$supported" = 1 ] && [ "$tested" = 1 ]; then ok "$(m '系统：' 'System: ')$OS_NAME ($PKG)"
  elif [ "$supported" = 1 ]; then warn "$(m '系统：' 'System: ')$OS_NAME$(m '，未经专门测试，将尝试安装' ', not tested; trying anyway')"
  else fatal "$(m "系统：$OS_NAME，没有支持的包管理器（apt / dnf / yum / zypper）" "System: $OS_NAME has no supported package manager (apt, dnf, yum, zypper)")"; fi
  case "$(uname -m)" in
    x86_64) ok "$(m '架构：' 'Architecture: ')x86_64" ;;
    *) fatal "$(m "架构：$(uname -m)，面板服务端目前只支持 x86_64（被管理的主机可以是 ARM64）" "Architecture: $(uname -m); the panel itself runs on x86_64 only (managed hosts may be ARM64)")" ;;
  esac
  if [ "$(printf '3.10\n%s\n' "${KERNEL%%-*}" | sort -V | head -n 1)" = 3.10 ]; then ok "$(m '内核：' 'Kernel: ')$KERNEL"
  else fatal "$(m "内核：$KERNEL，需要 3.10 或更新" "Kernel: $KERNEL; 3.10 or newer is needed")"; fi
  virt=$(systemd-detect-virt 2>/dev/null || true)
  case "$virt" in
    openvz|lxc|lxc-libvirt|docker|podman|wsl) warn "$(m "虚拟化：$virt，容器环境可能无法运行 Docker" "Virtualization: $virt; Docker may not work inside it")" ;;
    none|"") ok "$(m '虚拟化：物理机' 'Virtualization: none')" ;;
    *) ok "$(m '虚拟化：' 'Virtualization: ')$virt" ;;
  esac
  if [ -d /run/systemd/system ] && [ -n "$SYSTEMD" ]; then ok "systemd $SYSTEMD"
  else fatal "$(m '没有运行 systemd，面板无法作为服务运行' 'systemd is not running; the panel needs it')"; fi
  if [ -f /sys/fs/cgroup/cgroup.controllers ]; then ok "cgroup v2"
  elif [ -d /sys/fs/cgroup/memory ]; then ok "cgroup v1"
  else warn "$(m '没有找到 cgroup，Docker 可能无法启动' 'no cgroups found; Docker may not start')"; fi
  if grep -qw overlay /proc/filesystems || modprobe -n overlay 2>/dev/null; then ok "overlayfs"
  else warn "$(m '内核没有 overlay 文件系统，Docker 会比较慢' 'the kernel has no overlay filesystem; Docker will be slow')"; fi
  if has getenforce && [ "$(getenforce 2>/dev/null)" = Enforcing ]; then ok "SELinux: Enforcing"
  elif [ -d /sys/module/apparmor ]; then ok "AppArmor"; fi
  if [ "$CORES" -ge 2 ] && [ "$MEMORY" -ge 3500 ]; then ok "$(m "配置：$CORES 核，内存 $MEMORY MB，交换 $SWAP MB" "Hardware: $CORES cores, $MEMORY MB memory, $SWAP MB swap")"
  elif [ "$MEMORY" -lt 900 ]; then fatal "$(m "内存只有 $MEMORY MB，至少需要 1 GB（建议 4 GB）" "only $MEMORY MB of memory; at least 1 GB is needed (4 GB recommended)")"
  else warn "$(m "配置：$CORES 核，内存 $MEMORY MB，交换 $SWAP MB；低于建议的 2 核 4 GB，建议轻量安装" "Hardware: $CORES cores, $MEMORY MB memory, $SWAP MB swap; below the recommended 2 cores and 4 GB, consider --lite")"; fi
  LOW_SYSCTLS=""
  for entry in $SYSCTLS; do
    name=${entry%%=*}; want=${entry#*=}; have=$(sysctl_value "$name")
    case "$have" in ''|*[!0-9]*) continue ;; esac
    # file-max can exceed what the shell can compare; that is never too low.
    if [ "${#have}" -lt 16 ] && [ "$have" -lt "$want" ]; then LOW_SYSCTLS="$LOW_SYSCTLS $entry"; warn "$(m "内核参数 $name = $have，偏低（建议 $want）" "Kernel parameter $name = $have is low (recommended $want)")"; fi
  done
  [ -n "$LOW_SYSCTLS" ] || ok "$(m '内核参数：满足要求' 'Kernel parameters: fine')"
  examine_docker
  examine_packages
  if has firewall-cmd && systemctl is-active -q firewalld 2>/dev/null; then ok "$(m '防火墙：firewalld，将放行面板端口' 'Firewall: firewalld, the port will be opened')"
  elif has ufw && ufw status 2>/dev/null | grep -q '^Status: active'; then ok "$(m '防火墙：ufw，将放行面板端口' 'Firewall: ufw, the port will be opened')"; fi
  if [ "$KIND" = source ]; then ok "$(m '安装方式：源码包，在本机编译' 'Package: source, built on this server')"
  else ok "$(m '安装方式：发布包，无需编译' 'Package: release, nothing to build')"; fi
  examine_space
  examine_conflicts
  examine_network
  examine_clock
}
has_compose() { docker compose version >/dev/null 2>&1 || has docker-compose; }

NEED_DOCKER=0
examine_docker() {
  local version path
  if ! has docker; then
    NEED_DOCKER=1
    ok "$(m 'Docker：未安装，将自动安装' 'Docker: not installed, will be')"
  else
    path=$(readlink -f "$(command -v docker)")
    if docker --version 2>/dev/null | grep -qi podman; then
      fatal "$(m 'docker 命令其实是 Podman，面板不能用它' 'the docker command is really Podman, which the panel cannot use')"
      hint "$([ "$PKG" = apt-get ] && echo 'apt-get remove podman-docker' || echo "$PKG remove podman-docker")"
      return 0
    fi
    case "$path" in *snap*)
      fatal "$(m 'Docker 是用 snap 安装的，它读不到安装目录里的文件' 'Docker was installed with snap and cannot read files in the install directory')"
      hint "$(m 'snap remove docker（先备份其中的容器数据），安装程序会装系统自带的 Docker' 'snap remove docker (save its container data first); the installer then installs the system package')"
      return 0 ;;
    esac
    if docker info >/dev/null 2>&1; then
      version=$(docker version -f '{{.Server.Version}}' 2>/dev/null || true)
      if [ -n "$version" ] && [ "$(printf '20.10\n%s\n' "$version" | sort -V | head -n 1)" != 20.10 ]; then
        warn "$(m "Docker $version 太旧，建议升级到 20.10 以上" "Docker $version is old; 20.10 or newer is recommended")"
      else ok "Docker $version$(m '（已安装，直接使用）' ' (installed, used as it is)')"; fi
    else
      warn "$(m 'Docker 已安装但没有运行，安装时会启动它' 'Docker is installed but not running; it will be started')"
      hint "systemctl status docker"
    fi
    if ! has_compose; then NEED_DOCKER=1; ok "$(m 'Docker compose 插件：未安装，将自动安装' 'Docker compose plugin: not installed, will be')"; fi
  fi
}

examine_packages() { # a package manager that cannot install anything
  local lock
  case "$PKG" in
    apt-get)
      if has dpkg && [ -n "$(dpkg --audit 2>/dev/null | head -n 1)" ]; then
        fatal "$(m '有软件包只装了一半，现在装不了任何软件' 'a package is half installed; nothing can be installed now')"
        hint "dpkg --configure -a && apt-get -f install"
      fi
      lock=$(stat -c %i /var/lib/dpkg/lock-frontend 2>/dev/null || true)
      if [ -n "$lock" ] && grep -q ":$lock " /proc/locks 2>/dev/null; then
        warn "$(m '系统正在安装其他软件（通常是自动更新），安装程序会等它结束，最多 10 分钟' 'other software is being installed (usually automatic updates); the installer waits for it, 10 minutes at most')"
      fi ;;
    dnf|yum)
      if has rpm && ! rpm -q rpm >/dev/null 2>&1; then
        fatal "$(m '软件包数据库损坏' 'the package database is damaged')"
        hint "rpm --rebuilddb"
      fi ;;
  esac
}

# Too little space stops --check; an installation asks for its directory first
# and looks again then.
space() { # LABEL PATH NEED_MB
  local have
  have=$(free_mb "$2")
  [ -n "$have" ] || return 0
  if [ "$have" -ge "$3" ]; then ok "$(m "磁盘：$1 剩余 $have MB（需要 $3 MB）" "Disk: $have MB free for $1 ($3 MB needed)")"; return 0; fi
  if [ "$ACTION" = check ]; then fatal "$(m "磁盘：$1（$2）只剩 $have MB，需要 $3 MB" "Disk: only $have MB free for $1 ($2), $3 MB needed")"
  else warn "$(m "磁盘：$1（$2）只剩 $have MB，需要 $3 MB" "Disk: only $have MB free for $1 ($2), $3 MB needed")"; fi
}
docker_root() {
  local root
  root=$(docker info -f '{{.DockerRootDir}}' 2>/dev/null | head -n 1 || true)
  case "$root" in /*) echo "$root" ;; *) echo /var/lib/docker ;; esac
}
examine_space() {
  local path dir=${DIR} left
  [ -z "$(conf INSTALL_DIR)" ] || [ "$DIR_SET" = 1 ] || dir=$(conf INSTALL_DIR)
  if [ "$KIND" = source ] && [ ! -f "$ROOT/.build/release/release-manifest.json" ]; then space "$(m '编译' 'building')" "$ROOT" 5000; fi
  space "$(m '安装目录' 'the install directory')" "$dir" 3000
  space Docker "$(docker_root)" 1500
  for path in "$dir" "$(docker_root)" /var; do
    left=$(df -Pi "$(existing_parent "$path")" 2>/dev/null | awk 'NR == 2 && $2 > 0 {print int($4)}')
    if [ -n "$left" ] && [ "$left" -lt 20000 ]; then
      warn "$(m "磁盘：$path 所在分区只剩 $left 个 inode（文件数上限），可能写不进新文件" "Disk: only $left inodes are left where $path is; new files may be refused")"
      hint "df -i"
      break
    fi
  done
  for path in /etc /opt /usr /var/lib; do
    [ -w "$path" ] || fatal "$(m "$path 是只读的，无法安装" "$path is read-only")"
  done
}

examine_conflicts() {
  local found="" p
  [ -d /www/server/panel ] && found="$found $(m 宝塔 BaoTa)"
  { [ -d /opt/1panel ] || has 1pctl; } && found="$found 1Panel"
  [ -d /usr/local/cwpsrv ] && found="$found CWP"
  [ -d /usr/local/cpanel ] && found="$found cPanel"
  [ -d /usr/local/psa ] && found="$found Plesk"
  if [ -n "$found" ]; then
    warn "$(m "已装有其他面板：${found# }。可以共存，但两边都会改网站、数据库和防火墙，不建议同时管理本机" "another panel is here:$found. They can coexist, but both change sites, databases and the firewall; managing this server with both is not advised")"
  fi
  [ "$ACTION" = check ] && ! [ -e "$BASE/current" ] || return 0
  if port_busy "$PORT"; then
    warn "$(m "面板端口 $PORT 已被占用，安装时会选其他端口" "the panel port $PORT is in use; the installer picks another")"
    if has ss; then hint "$(ss -ltnpH "sport = :$PORT" 2>/dev/null | sed -n 's/.*users:((\("[^"]*",pid=[0-9]*\).*/\1/p' | head -n 1)"; fi
  fi
  for p in 3000 5432 4822 9090; do
    if port_busy "$p"; then ok "$(m "内部端口 $p 已被占用，会自动换一个" "internal port $p is in use; another is taken")"; fi
  done
}

# What has to be downloaded, and whether its sites answer. Tried at the same
# time: an unreachable one takes six seconds.
NET_DATE=""
examine_network() {
  local work images=0 image group sites url host best name any=0 failed=""
  if [ -e "$BASE/current" ] && [ ! -f "$INCOMPLETE" ] && [ "$KIND" = release ]; then return 0; fi
  if ! has curl; then warn "$(m '没有 curl，跳过网络检测（安装时会先装上）' 'there is no curl, so the network was not tested (it is installed first)')"; return 0; fi
  for image in postgres:16.16-alpine $([ "$LITE" = 1 ] || echo guacamole/guacd:1.5.5 prom/prometheus:v2.53.2); do
    has docker && docker image inspect "$image" >/dev/null 2>&1 || images=1
  done
  group=()
  if [ "$PKG" = apt-get ]; then
    url=$(apt-get --print-uris update 2>/dev/null | sed -n "s/^'\(http[^']*\)'.*/\1/p" | head -n 1 || true)
    if [ -n "$url" ] && [ "$NEED_DOCKER" = 1 ]; then group+=("$(m 系统软件源 'system packages')|$url"); fi
  elif [ "$OS_ID" = rocky ] && [ "$NEED_DOCKER" = 1 ]; then
    group+=("$(m 系统软件源 'system packages')|https://mirrors.rockylinux.org/ https://dl.rockylinux.org/ https://mirrors.aliyun.com/rockylinux/")
  fi
  if [ "$NEED_DOCKER" = 1 ] && [ "$PKG" != apt-get ] && [ "$PKG" != zypper ]; then group+=("Docker|https://download.docker.com/linux/centos/gpg https://mirrors.aliyun.com/docker-ce/linux/centos/gpg"); fi
  if [ "$images" = 1 ]; then group+=("$(m 容器镜像 'container images')|https://registry-1.docker.io/v2/ https://docker.m.daocloud.io/v2/ https://docker.1ms.run/v2/"); fi
  if [ "$KIND" = source ] && [ ! -f "$ROOT/.build/release/release-manifest.json" ]; then
    group+=("Go|https://dl.google.com/go/ https://mirrors.aliyun.com/golang/ https://golang.google.cn/dl/")
    group+=("$(m 'Go 模块' 'Go modules')|https://proxy.golang.org/golang.org/x/text/@v/list https://goproxy.cn/golang.org/x/text/@v/list https://mirrors.aliyun.com/goproxy/golang.org/x/text/@v/list")
    if [ ! -f "$ROOT/web/static/react/index.html" ]; then group+=("Node.js|https://nodejs.org/dist/ https://npmmirror.com/mirrors/node/" "npm|https://registry.npmjs.org/ https://registry.npmmirror.com/"); fi
  fi
  [ "${#group[@]}" -gt 0 ] || { ok "$(m '网络：没有需要下载的内容' 'Network: nothing needs downloading')"; return 0; }
  work=$(mktemp -d)
  local pids="" i=0 entry
  for entry in "${group[@]}"; do
    i=$((i + 1))
    for url in ${entry#*|}; do
      # Any answer counts: a registry says 401 to strangers.
      curl -sS -L --max-redirs 2 -m 6 -o /dev/null -D "$work/head.$i.$(printf '%s' "$url" | cksum | cut -d' ' -f1)" -w "%{time_total} %{http_code} $url\n" "$url" > "$work/out.$i.$(printf '%s' "$url" | cksum | cut -d' ' -f1)" 2>/dev/null &
      pids="$pids $!"
    done
  done
  # shellcheck disable=SC2086
  wait $pids 2>/dev/null || true
  i=0
  for entry in "${group[@]}"; do
    i=$((i + 1)); name=${entry%%|*}
    best=$(cat "$work/out.$i".* 2>/dev/null | awk '$2 ~ /^[234]/ && $2 != 407' | sort -n | head -n 1 || true)
    if [ -n "$best" ]; then
      any=1
      host=$(printf '%s' "${best##* }" | sed 's#^[a-z]*://##; s#/.*##')
      ok "$(m "网络：$name 可以下载（$host，$(printf '%s' "$best" | awk '{print int($1 * 1000)}') 毫秒）" "Network: $name can be downloaded ($host, $(printf '%s' "$best" | awk '{print int($1 * 1000)}') ms)")"
    else
      sites=$(for url in ${entry#*|}; do printf '%s ' "$url" | sed 's#^[a-z]*://##; s#/.*##'; printf ' '; done)
      failed="$failed $name"
      if [ "$ACTION" = check ]; then fatal "$(m "网络：$name 下载不了，连不上：$sites" "Network: $name cannot be downloaded; no answer from: $sites")"
      else warn "$(m "网络：$name 可能下载不了，连不上：$sites" "Network: $name probably cannot be downloaded; no answer from: $sites")"; fi
    fi
  done
  NET_DATE=$(cat "$work"/head.* 2>/dev/null | tr -d '\r' | sed -n 's/^[Dd]ate: //p' | tail -n 1 || true)
  if [ -n "$failed" ]; then
    if [ "$any" = 0 ] && ! timeout 8 getent hosts registry-1.docker.io >/dev/null 2>&1 && ! timeout 8 getent hosts mirrors.aliyun.com >/dev/null 2>&1; then
      hint "$(m '域名解析不了：检查 /etc/resolv.conf 里的 DNS 服务器' 'names do not resolve: check the DNS servers in /etc/resolv.conf')"
    fi
    hint "$(m '要通过代理上网时先 export https_proxy=…' 'behind a proxy, export https_proxy=... first')"
  fi
  rm -rf "$work"
}

examine_clock() {
  local now real drift
  now=$(date +%s)
  if [ -n "$NET_DATE" ] && real=$(date -d "$NET_DATE" +%s 2>/dev/null); then
    drift=$((now - real)); drift=${drift#-}
    if [ "$drift" -gt 120 ]; then
      warn "$(m "系统时间差了 $drift 秒：证书会验证失败，两步验证码也会不对" "the clock is $drift seconds off: certificates fail and two-step codes do not match")"
      hint "timedatectl set-ntp true"
    else ok "$(m '系统时间：准确' 'Clock: right')"; fi
  elif real=$(stat -c %Y "$ROOT/VERSION" 2>/dev/null) && [ "$now" -lt $((real - 172800)) ]; then
    warn "$(m "系统时间 $(date '+%F %R') 早于这个安装包的发布时间，请先校准" "the clock says $(date '+%F %R'), before this package was made; set it first")"
    hint "$(m 'date -s "年-月-日 时:分"' 'date -s "YYYY-MM-DD HH:MM"')"
  fi
}

examine_summary() {
  echo
  if [ "$FATALS" -gt 0 ]; then bad "$(m "检测结果：$FATALS 项不满足，$WARNINGS 项提醒。解决上面打 ✗ 的项后再安装" "Result: $FATALS problems and $WARNINGS warnings. Solve the items marked ✗ first")"
  elif [ "$WARNINGS" -gt 0 ]; then ok "$(m "检测结果：可以安装，有 $WARNINGS 项提醒" "Result: it can be installed; $WARNINGS warnings")"
  else ok "$(m '检测结果：可以安装' 'Result: it can be installed')"; fi
}

# --- answers -------------------------------------------------------------------
check_dir() { # prints what is wrong with the directory
  local dir=$1 parent type options
  case "$dir" in /*) ;; *) m '必须是绝对路径' 'must be an absolute path'; return ;; esac
  case "$dir" in *[!A-Za-z0-9/._-]*|*/../*|*/..|*/./*|*//*|*/) m '只能用字母、数字和 . _ - /，不能有空格' 'use letters, digits and . _ - / only'; return ;; esac
  [ "$dir" = "$BASE" ] && return 0
  case "$dir" in
    /bin|/bin/*|/boot|/boot/*|/dev|/dev/*|/etc|/etc/*|/lib|/lib/*|/lib64|/lib64/*|/proc|/proc/*|/run|/run/*|/sbin|/sbin/*|/sys|/sys/*|/tmp|/tmp/*|/usr|/usr/bin*|/usr/lib*|/usr/sbin*|/usr/share*|/var|/var/lib|/var/log|/var/log/*|/var/run*|/var/tmp*|/var/lib/server-panel*|/var/lib/docker*|/opt|/home|/root|/srv|/mnt|/media|/opt/server-panel/*)
      m '这是系统目录或它的上级，请选一个专用目录，例如 /data/server-panel' 'a system directory; choose one of its own, such as /data/server-panel'; return ;;
  esac
  case "$ROOT/" in "$dir"/*) m '不能和解压出的安装文件在同一目录，请换一个' 'the package was extracted there; choose another'; return ;; esac
  if [ -L "$dir" ]; then m '不能是符号链接' 'must not be a symbolic link'; return; fi
  if [ -e "$dir" ] && [ ! -d "$dir" ]; then m '已存在同名文件' 'a file of that name exists'; return; fi
  if [ -d "$dir" ] && [ "$(conf INSTALL_DIR)" != "$dir" ] && [ -n "$(ls -A "$dir" 2>/dev/null)" ]; then m '目录不是空的' 'the directory is not empty'; return; fi
  if [ "$(readlink -m "$dir")" != "$dir" ]; then m '路径中有符号链接，请写真实路径' 'the path goes through a symbolic link; give the real one'; return; fi
  if [ -e "$BASE/current" ] || [ -n "$(ls -A "$BASE" 2>/dev/null)" ] && ! mountpoint -q "$BASE"; then
    if [ "$(conf INSTALL_DIR)" != "$dir" ]; then m '/opt/server-panel 里已有内容，不能再换目录' '/opt/server-panel already has contents, so the directory cannot change'; return; fi
  fi
  parent=$(existing_parent "$dir")
  type=$(stat -f -c %T "$parent" 2>/dev/null || true)
  case "$type" in msdos|vfat|exfat|ntfs*|fuseblk|nfs*|cifs|smb*|tmpfs|ramfs|9p) m "文件系统 $type 不能用来安装" "the filesystem $type cannot be used"; return ;; esac
  options=$(findmnt -n -o OPTIONS -T "$parent" 2>/dev/null || true)
  case ",$options," in *,noexec,*|*,ro,*) m '所在分区是只读的或不允许执行程序' 'its partition is read-only or noexec'; return ;; esac
}
check_port() {
  case "$1" in ''|*[!0-9]*|??????*) m '请输入 1 到 65535 的数字' 'a number from 1 to 65535'; return ;; esac
  local p=$((10#$1))
  if [ "$p" -lt 1 ] || [ "$p" -gt 65535 ]; then m '请输入 1 到 65535 的数字' 'a number from 1 to 65535'; return; fi
  if [ "$p" -lt 1024 ] && [ "${SYSTEMD:-0}" -lt 229 ]; then m '这个系统的 systemd 较旧，请用 1024 以上的端口' 'with this systemd, use a port above 1023'; return; fi
  case "$p" in 22|3000|4822|5432|9090) m '这个端口另有用途，请换一个' 'that port has another use; choose another'; return ;; esac
  if port_busy "$p"; then m '端口已被占用，请换一个' 'the port is in use; choose another'; fi
}
check_admin() {
  if ! [[ "$1" =~ ^[A-Za-z][A-Za-z0-9_.-]{2,31}$ ]]; then m '3–32 个字符，字母开头，只能用字母、数字和 . _ -' '3-32 characters: a letter, then letters, digits and . _ -'; return; fi
  case "$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" in root|system) m '这个名字不能用' 'that name is reserved' ;; esac
}
check_password() {
  if [ "${#1}" -lt 10 ] || [ "${#1}" -gt 128 ]; then m '长度要在 10–128 个字符之间' '10 to 128 characters'; return; fi
  case "$1" in *[A-Za-z]*) ;; *) m '要同时包含字母和数字' 'letters and digits are both needed'; return ;; esac
  case "$1" in *[0-9]*) ;; *) m '要同时包含字母和数字' 'letters and digits are both needed'; return ;; esac
  case "$1" in *[[:cntrl:]]*) m '不能有控制字符' 'no control characters'; return ;; esac
  case "$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" in
    *"$(printf '%s' "$ADMIN" | tr '[:upper:]' '[:lower:]')"*) m '不能包含账号名' 'it must not contain the user name' ;;
  esac
}
ask() { # VARIABLE QUESTION CHECK
  local answer problem
  while :; do
    read -r -p "  $2 [${!1}]: " answer < /dev/tty || exit 1
    answer=${answer:-${!1}}
    problem=$("$3" "$answer")
    if [ -z "$problem" ]; then printf -v "$1" '%s' "$answer"; return; fi
    bad "$problem"
  done
}
yes_no() { # QUESTION DEFAULT(y|n)
  local answer
  read -r -p "  $1 [$([ "$2" = y ] && echo Y/n || echo y/N)]: " answer < /dev/tty || exit 1
  case "${answer:-$2}" in [Yy]*) return 0 ;; esac
  return 1
}
ask_password() {
  local again problem
  while :; do
    read -r -s -p "  $(m '管理员密码（不显示；直接回车则随机生成）：' 'administrator password (hidden; empty: a random one): ')" PASSWORD < /dev/tty || exit 1
    echo
    [ -n "$PASSWORD" ] || return 0
    problem=$(check_password "$PASSWORD")
    if [ -n "$problem" ]; then bad "$problem"; continue; fi
    read -r -s -p "  $(m '再输入一次：' 'once more: ')" again < /dev/tty || exit 1
    echo
    [ "$PASSWORD" = "$again" ] && return 0
    bad "$(m '两次输入不一致' 'they differ')"
  done
}

# --- running the steps -----------------------------------------------------------
STEP=0
STEPS=0
JOB=""
TEMP_SWAP=""
cleanup() {
  if [ -n "$TEMP_SWAP" ] && [ -f "$TEMP_SWAP" ]; then swapoff "$TEMP_SWAP" 2>/dev/null || true; rm -f "$TEMP_SWAP"; fi
}
interrupted() {
  trap '' INT TERM
  if [ -n "$JOB" ]; then kill -TERM -- "-$JOB" 2>/dev/null || true; fi
  echo
  bad "$(m '已中断。重新运行 bash install.sh 会接着安装' 'interrupted; run bash install.sh again to continue')"
  exit 130
}
trap cleanup EXIT
trap interrupted INT TERM
# step LABEL FUNCTION runs FUNCTION with its output in the log; what it writes
# to descriptor 3 is shown. Each runs in a subshell with errexit in force.
step() {
  local label=$1 rc=0 started=$SECONDS
  shift
  STEP=$((STEP + 1))
  printf '\n%s[%d/%d]%s %s\n' "$B" "$STEP" "$STEPS" "$N" "$label"
  printf '\n=== %s %s\n' "$(date '+%F %T')" "$label" >> "$LOG"
  # Its own process group, so an interruption stops everything it started.
  set -m
  # Descriptor 3 first: its reader must still write to the screen.
  ( trap - EXIT INT TERM ERR; set -e; "$@" ) 3> >(while IFS= read -r line; do printf '      · %s\n' "$line"; done) < /dev/null >> "$LOG" 2>&1 &
  JOB=$!
  set +m
  wait "$JOB" || rc=$?
  JOB=""
  sleep 0.1
  if [ "$rc" -ne 0 ]; then
    bad "$(m "失败（$label）。日志最后几行：" "failed ($label). The last lines of the log:")"
    tail -n 25 "$LOG" | sed 's/^/      /' >&2
    printf '\n' >&2
    bad "$(m "完整日志：$LOG。解决后重新运行 bash install.sh 会接着安装" "Full log: $LOG. Once solved, run bash install.sh again to continue")"
    exit 1
  fi
  ok "$(m "完成，用时 $((SECONDS - started)) 秒" "done in $((SECONDS - started)) s")"
}

install_packages() { # only what is missing: command, then its package by family
  local missing="" spec cmd deb rpm
  for spec in curl:curl:curl tar:tar:tar gzip:gzip:gzip openssl:openssl:openssl ss:iproute2:iproute flock:util-linux:util-linux \
    findmnt:mount:util-linux find:findutils:findutils awk:gawk:gawk sed:sed:sed useradd:passwd:shadow-utils sysctl:procps:procps-ng; do
    IFS=: read -r cmd deb rpm <<< "$spec"
    has "$cmd" && continue
    if [ "$PKG" = apt-get ]; then missing="$missing $deb"; else missing="$missing $rpm"; fi
  done
  if [ ! -e /etc/ssl/certs/ca-certificates.crt ] && [ ! -e /etc/pki/tls/certs/ca-bundle.crt ] && [ ! -e /etc/ssl/ca-bundle.pem ]; then missing="$missing ca-certificates"; fi
  if [ "$DIR" != "$BASE" ] && has selinuxenabled && selinuxenabled && ! has semanage && [ "$PKG" != apt-get ]; then
    if [ "$OS_MAJOR" = 7 ]; then missing="$missing policycoreutils-python"; else missing="$missing policycoreutils-python-utils"; fi
  fi
  if [ -z "$missing" ]; then echo "nothing missing"; return 0; fi
  echo "${missing# }" >&3
  # shellcheck disable=SC2086
  case "$PKG" in
    apt-get)
      export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=a
      apt-get -o DPkg::Lock::Timeout=600 -o Acquire::Retries=3 -o Acquire::Languages=none update -qq || true
      apt-get -o DPkg::Lock::Timeout=600 -o Acquire::Retries=3 -o Acquire::Languages=none install -y -qq --no-install-recommends $missing ;;
    zypper) zypper --non-interactive install $missing ;;
    *) "$PKG" install -y -q $missing ;;
  esac
}

tune_kernel() {
  local entry
  { echo "# Server Panel: limits that were too low when it was installed."
    for entry in $LOW_SYSCTLS; do echo "${entry%%=*} = ${entry#*=}"; done; } > /etc/sysctl.d/60-server-panel.conf
  for entry in $LOW_SYSCTLS; do echo "${entry%%=*} = ${entry#*=}" >&3; done
  # A container host may refuse single values; that stops nothing.
  sysctl -p /etc/sysctl.d/60-server-panel.conf || true
}

# The panel keeps its fixed paths; with a directory of its own they are bind
# mounts of that directory's subdirectories.
mount_dir() {
  local part path unit mode
  install -d -m 755 "$DIR"
  for part in app data log; do
    case "$part" in app) path=/opt/server-panel; mode=755 ;; data) path=/var/lib/server-panel; mode=750 ;; log) path=/var/log/server-panel; mode=750 ;; esac
    install -d -m "$mode" "$DIR/$part" "$path"
    mountpoint -q "$path" && continue
    if has selinuxenabled && selinuxenabled; then
      if has semanage; then semanage fcontext -a -e "$path" "$DIR/$part" 2>/dev/null || true; fi
      chcon --reference="$path" "$DIR/$part" || true
    fi
    unit=$(systemd-escape -p --suffix=mount "$path")
    cat > "$UNITS/$unit" <<EOF
# Managed by Server Panel install.sh: $path is kept in $DIR.
[Unit]
Description=Server Panel files ($path)
RequiresMountsFor=$DIR

[Mount]
What=$DIR/$part
Where=$path
Type=none
Options=bind

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    systemctl enable --now "$unit"
    mountpoint -q "$path"
  done
  # The panel never starts without them; Docker waits, but is not held back.
  install -d -m 755 "$UNITS/server-panel.service.d" "$UNITS/docker.service.d"
  printf '# Managed by Server Panel install.sh.\n[Unit]\nRequiresMountsFor=/opt/server-panel /var/lib/server-panel /var/log/server-panel\n' > "$UNITS/server-panel.service.d/05-install-dir.conf"
  printf '# Managed by Server Panel install.sh.\n[Unit]\nAfter=%s\n' "$(systemd-escape -p --suffix=mount /opt/server-panel)" > "$UNITS/docker.service.d/05-server-panel.conf"
  systemctl daemon-reload
}

build_panel() { MIRROR="$MIRROR" KEEP_BUILD="$KEEP_BUILD" bash "$ROOT/deploy/build-on-server.sh"; }

setup_deps() {
  local args=(--write-env --mirror "$MIRROR" --panel-port "$LOCAL_PORT")
  # A first installation takes free ports; later ones keep what they have.
  if [ ! -f /etc/server-panel-deps.env ]; then
    args+=(--pg-port "$(free_port 5432)" --guacd-port "$(free_port 4822)" --prometheus-port "$(free_port 9090)")
  fi
  if [ "$DIR" != "$BASE" ]; then args+=(--data-dir "$DIR"); fi
  if [ "$LITE" = 1 ]; then args+=(--skip guacd,prometheus); fi
  echo "PostgreSQL$([ "$LITE" = 1 ] || printf ', guacd, Prometheus')" >&3
  bash "$RELEASE_DIR/deploy/deps/setup.sh" "${args[@]}"
  grep -q '^PANEL_DATABASE_URL=.' "$ENV_FILE"
}

install_panel() {
  # What an attempt that failed half-way left active.
  if [ -f "$INCOMPLETE" ]; then systemctl stop server-panel.service 2>/dev/null || true; rm -f "$BASE/current"; fi
  set_env PANEL_HTTPS_PORT "$PORT"
  set_env PANEL_V4_BIND "127.0.0.1:$LOCAL_PORT"
  if [ "$PORT" -lt 1024 ]; then
    install -d -m 755 "$UNITS/server-panel.service.d"
    printf '# Managed by Server Panel install.sh: the port is below 1024.\n[Service]\nAmbientCapabilities=CAP_NET_BIND_SERVICE\n' > "$UNITS/server-panel.service.d/06-low-port.conf"
  fi
  cd "$RELEASE_DIR"
  RELEASE="$RELEASE" PANEL_SKIP_ADMIN=1 bash deploy/install.sh
  for _ in $(seq 1 30); do
    if curl -ksS -o /dev/null -m 5 "https://127.0.0.1:$PORT/health"; then return 0; fi
    sleep 1
  done
  echo "the panel does not answer on HTTPS port $PORT"
  journalctl -u server-panel -n 20 --no-pager || true
  return 1
}

open_firewall() {
  if has firewall-cmd && systemctl is-active -q firewalld; then
    firewall-cmd --permanent --add-port="$PORT/tcp" && firewall-cmd --reload && echo "firewalld: $PORT/tcp" >&3
  elif has ufw && ufw status | grep -q '^Status: active'; then
    ufw allow "$PORT/tcp" && echo "ufw: $PORT/tcp" >&3
  else
    echo "$(m '没有启用防火墙' 'no active firewall')" >&3
  fi
}

# The password goes through the environment, never through arguments or the
# log; the result goes to a file only root can read.
create_admin() {
  local out
  PANEL_DATABASE_URL=$(env_value PANEL_DATABASE_URL)
  export PANEL_DATABASE_URL
  if [ -n "$PASSWORD" ]; then
    out=$(PANEL_ADMIN_USER="$ADMIN" PANEL_ADMIN_PASSWORD="$PASSWORD" "$BASE/current/server-panel-admin")
    echo "$out"
    case "$out" in *"already exists"*) echo exists > "$RESULT" ;; *) echo chosen > "$RESULT" ;; esac
  else
    out=$("$BASE/current/server-panel-admin" create-first-admin "$ADMIN")
    if [ -n "$out" ]; then printf 'once %s\n' "$out" > "$RESULT"; else echo exists > "$RESULT"; fi
  fi
}

upgrade_panel() {
  cd "$RELEASE_DIR"
  RELEASE="$RELEASE" bash deploy/upgrade.sh
}

make_swap() { # building needs about 3 GB of memory and swap together
  local need=$((3000 - MEMORY - SWAP)) file="$ROOT/.build/swap"
  if [ "$need" -le 0 ]; then return 0; fi
  install -d -m 755 "$ROOT/.build"
  # A file left by an attempt that was killed.
  swapoff "$file" 2>/dev/null || true
  rm -f "$file"
  if (umask 077; dd if=/dev/zero of="$file" bs=1M count="$((need + 256))" status=none) && mkswap "$file" >/dev/null 2>&1 && swapon "$file" 2>/dev/null; then
    TEMP_SWAP=$file
    ok "$(m "内存较小，编译期间临时使用 $((need + 256)) MB 交换空间，结束后自动删除" "little memory: $((need + 256)) MB of temporary swap while building, removed afterwards")"
  else
    rm -f "$file"
    warn "$(m '无法建立临时交换空间，编译可能因内存不足失败' 'no temporary swap could be made; the build may run out of memory')"
  fi
}

choose_mirror() {
  if [ "$MIRROR" != auto ]; then return 0; fi
  MIRROR=global
  if has curl && ! curl -fsS -m 6 -o /dev/null https://proxy.golang.org/golang.org/x/text/@v/list 2>/dev/null; then MIRROR=cn; fi
}

# restore_backup puts the panel of the backup on this new server: the
# database, the credential key and settings, and the certificates Agents
# trust. This server keeps its own addresses and ports.
restore_backup() {
  PANEL_BACKUP_PASSPHRASE="$RESTORE_PASSPHRASE" bash "$BASE/current/deploy/panel-restore.sh" --yes "$RESTORE"
  echo "$(m '已从备份恢复' 'restored from the backup')" >&3
}

show_result() {
  local state secret address public fingerprint
  read -r state secret < "$RESULT" || true
  address=$(hostname -I 2>/dev/null | awk '{print $1}')
  public=$(curl -fsS -m 2 http://100.100.100.200/latest/meta-data/eipv4 2>/dev/null || curl -fsS -m 2 http://169.254.169.254/latest/meta-data/public-ipv4 2>/dev/null || true)
  [[ "$public" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || public=""
  fingerprint=$(openssl s_client -connect "127.0.0.1:$PORT" < /dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256 2>/dev/null | sed 's/^[^=]*=//' || true)
  title "$(m '面板安装完成' 'The panel is installed')"
  printf '  %s %shttps://%s:%s%s\n' "$(m '地址：    ' 'Address: ')" "$B" "${public:-$address}" "$PORT" "$N"
  if [ -n "$public" ] && [ "$public" != "$address" ]; then printf '  %s https://%s:%s\n' "$(m '内网地址：' 'Private: ')" "$address" "$PORT"; fi
  case "$state" in
    chosen) printf '  %s %s\n  %s\n' "$(m '账号：    ' 'User:    ')" "$ADMIN" "$(m '密码：     你刚才设置的密码' 'Password: the one you chose')" ;;
    once) printf '  %s %s\n  %s %s%s%s\n' "$(m '账号：    ' 'User:    ')" "$ADMIN" "$(m '一次性密码：' 'One-time password:')" "$B" "$secret" "$N"
      printf '  %s\n' "$(m '（只显示这一次，24 小时内有效，登录后会要求修改）' '(shown only now, valid for 24 hours, changed at the first sign-in)')" ;;
    restored) printf '  %s\n' "$(m '账号：     备份里的账号和密码（不是安装时设置的）' 'User:     the accounts and passwords from the backup (not the one set during installation)')"
      printf '  %s\n' "$(m 'Agent 连接的是旧面板的地址：把旧地址（IP 或域名）指向这台服务器，各主机的 Agent 会自己连回来' 'Agents connect to the old panel address: point that address (IP or domain) at this server and they reconnect by themselves')" ;;
    *) printf '  %s\n' "$(m '账号：     沿用数据库里已有的管理员（忘记密码：server-panel-admin reset-password 账号）' 'User:     the administrator already in the database (forgotten: server-panel-admin reset-password NAME)')" ;;
  esac
  if [ -n "$fingerprint" ]; then
    printf '  %s\n    %s\n' "$(m '证书指纹（浏览器首次打开会提示不安全，请核对后继续）：' 'Certificate fingerprint (check it on the browser warning at the first visit):')" "$fingerprint"
  fi
  printf '  %s %s\n' "$(m '安装目录：' 'Directory:')" "$DIR"
  printf '  %s\n' "$(m "云服务器还要在安全组里放行 TCP $PORT" "On a cloud server, also allow TCP $PORT in the security group")"
  printf '  %s\n\n' "$(m '状态：systemctl status server-panel    日志：journalctl -u server-panel -f    升级：在新版本目录里再次运行 install.sh' 'Status: systemctl status server-panel    Log: journalctl -u server-panel -f    Upgrade: run install.sh of a newer package')"
}

# --- main ------------------------------------------------------------------------
printf '%sServer Panel %s%s\n' "$B" "$(tr -d ' \r\n' < "$ROOT/VERSION" 2>/dev/null || true)" "$N"
verify_package
examine
examine_summary
if [ "$ACTION" = check ]; then
  echo
  exit "$FATAL"
fi
[ "$FATAL" = 0 ] || die "$(m '这台服务器不满足安装条件' 'this server cannot run the panel')"

exec 8> /run/server-panel-install.lock
if has flock; then flock -n 8 || die "$(m '另一个安装正在进行' 'another installation is running')"; fi

INSTALLED=0
if [ -e "$BASE/current" ] && [ ! -f "$INCOMPLETE" ]; then INSTALLED=1; fi
if [ -n "$(conf INSTALL_DIR)" ]; then
  if [ "$DIR_SET" = 1 ] && [ "$DIR" != "$(conf INSTALL_DIR)" ]; then die "$(m "已有安装在 $(conf INSTALL_DIR)，不能换目录" "there is an installation in $(conf INSTALL_DIR); the directory cannot change")"; fi
  DIR=$(conf INSTALL_DIR)
fi
interactive() { [ "$YES" = 0 ]; }
if interactive && ! { : < /dev/tty; } 2>/dev/null; then die "$(m '没有终端可以提问：加 -y 使用默认值（其余参数见 --help）' 'no terminal to ask in: add -y to take the defaults (see --help)')"; fi

if [ -n "$RESTORE" ]; then
  [ -f "$RESTORE" ] && [ -r "$RESTORE" ] || die "$(m "读不到备份文件 $RESTORE" "cannot read the backup file $RESTORE")"
  if [ "$INSTALLED" = 1 ]; then die "$(m "这台服务器已经装了面板：恢复到已有面板请用 $BASE/current/deploy/panel-restore.sh" "a panel is already installed here: to restore over it use $BASE/current/deploy/panel-restore.sh")"; fi
  if [ "$(head -c 5 "$RESTORE" | tr -d '\0')" = SPBK1 ] && [ -z "$RESTORE_PASSPHRASE" ]; then
    interactive || { : < /dev/tty; } 2>/dev/null || die "$(m '备份已加密：设置 PANEL_BACKUP_PASSPHRASE 或在终端里运行' 'the backup is encrypted: set PANEL_BACKUP_PASSPHRASE or run in a terminal')"
    read -r -s -p "$(m '备份口令：' 'Backup passphrase: ')" RESTORE_PASSPHRASE < /dev/tty; echo
    [ -n "$RESTORE_PASSPHRASE" ] || die "$(m '没有输入口令' 'no passphrase given')"
  fi
fi

if [ "$INSTALLED" = 0 ]; then
  # A kept or half-finished installation offers its own values.
  if [ -f "$CONF" ]; then
    if [ "$PORT_SET" = 0 ] && [ -n "$(conf PORT)" ]; then PORT=$(conf PORT); fi
    if [ "$ADMIN_SET" = 0 ] && [ -n "$(conf ADMIN)" ]; then ADMIN=$(conf ADMIN); fi
    if [ "$LITE_SET" = 0 ] && [ -n "$(conf LITE)" ]; then LITE=$(conf LITE); fi
    # The panel of the unfinished attempt may hold the port.
    if [ -f "$INCOMPLETE" ]; then systemctl stop server-panel.service 2>/dev/null || true; fi
  fi
  if [ -n "$PASSWORD_FILE" ]; then
    if [ "$PASSWORD_FILE" = - ]; then IFS= read -r PASSWORD || true
    else [ -r "$PASSWORD_FILE" ] || die "$(m "读不到 $PASSWORD_FILE" "cannot read $PASSWORD_FILE")"; IFS= read -r PASSWORD < "$PASSWORD_FILE" || true; fi
    PASSWORD=${PASSWORD%$'\r'}
  fi
  # A suggestion must be usable as it stands.
  if [ "$PORT_SET" = 0 ] && [ -n "$(check_port "$PORT")" ]; then PORT=$(free_port 8443); fi
  if interactive; then
    title "$(m '安装选项（直接回车使用方括号里的值）' 'Options (Enter takes the value in brackets)')"
    if [ -z "$(conf INSTALL_DIR)" ]; then ask DIR "$(m '安装目录' 'Install directory')" check_dir; fi
    ask PORT "$(m '面板端口（HTTPS）' 'Panel port (HTTPS)')" check_port
    ask ADMIN "$(m '管理员账号' 'Administrator')" check_admin
    if [ -z "$PASSWORD" ]; then ask_password; fi
    if [ "$LITE_SET" = 0 ]; then
      if yes_no "$(m '轻量安装？（不装远程桌面网关和监控历史，省约 300 MB 内存，以后可以补装）' 'Lite installation? (no remote desktop gateway and no monitoring history; saves about 300 MB of memory)')" "$([ "$MEMORY" -lt 1900 ] && echo y || echo n)"; then LITE=1; fi
    fi
    if [ -z "$TUNE" ] && [ -n "$LOW_SYSCTLS" ]; then
      if yes_no "$(m '调高上面偏低的内核参数？' 'Raise the low kernel parameters listed above?')" y; then TUNE=1; else TUNE=0; fi
    fi
  fi
  for pair in DIR:check_dir PORT:check_port ADMIN:check_admin; do
    value=${pair%%:*}
    problem=$("${pair#*:}" "${!value}")
    [ -z "$problem" ] || die "$value ${!value}: $problem"
  done
  PORT=$((10#$PORT))
  if [ -n "$PASSWORD" ]; then problem=$(check_password "$PASSWORD"); [ -z "$problem" ] || die "$(m '管理员密码：' 'administrator password: ')$problem"; fi
fi
[ -n "$TUNE" ] || TUNE=1
if [ -z "$LOW_SYSCTLS" ]; then TUNE=0; fi
LOCAL_PORT=$(env_value PANEL_V4_BIND | sed -n 's/.*:\([0-9][0-9]*\)$/\1/p')
if [ "$INSTALLED" = 0 ] && { [ -z "$LOCAL_PORT" ] || port_busy "$LOCAL_PORT"; }; then LOCAL_PORT=$(free_port 3000); fi

# Space: the toolchain, modules and compile cache, then the release and images.
if [ "$KIND" = source ] && [ ! -f "$ROOT/.build/release/release-manifest.json" ] && [ "$(free_mb "$ROOT")" -lt 5000 ]; then die "$(m "$ROOT 所在分区剩余空间不足 5 GB，无法编译" "less than 5 GB free where $ROOT is; building needs that")"; fi
if [ "$(free_mb "$DIR")" -lt 3000 ]; then die "$(m "$DIR 所在分区剩余空间不足 3 GB" "less than 3 GB free where $DIR is")"; fi
DOCKER_ROOT=$(docker_root)
if [ "$INSTALLED" = 0 ] && [ "$(free_mb "$DOCKER_ROOT")" -lt 1500 ]; then die "$(m "$DOCKER_ROOT 所在分区剩余空间不足 1.5 GB" "less than 1.5 GB free where $DOCKER_ROOT is")"; fi

title "$(m '即将执行' 'About to')"
if [ "$INSTALLED" = 1 ]; then
  echo "  $(m "升级已安装的面板（当前版本 $(cat "$BASE/current/VERSION" 2>/dev/null)）。数据和设置保留，升级失败会自动恢复" "upgrade the installed panel (now $(cat "$BASE/current/VERSION" 2>/dev/null)). Data and settings stay; a failed upgrade is undone")"
else
  echo "  $(m '安装目录：' 'Directory: ')$DIR"
  echo "  $(m '面板端口：' 'Port: ')$PORT"
  echo "  $(m '管理员：' 'Administrator: ')$ADMIN（$([ -n "$PASSWORD" ] && m '使用你设置的密码' 'with your password' || m '随机一次性密码' 'random one-time password')）"
  echo "  $(m '组件：' 'Components: ')PostgreSQL$([ "$LITE" = 1 ] || printf ' + guacd + Prometheus')"
  if [ -n "$RESTORE" ]; then echo "  $(m '安装后从备份恢复：' 'Then restore from: ')$RESTORE$(m '（账号、主机、设置和数据都来自备份）' ' (accounts, hosts, settings and data come from the backup)')"; fi
fi
if interactive; then yes_no "$(m '开始？' 'Start?')" y || exit 0; fi

install -d -m 755 "$(dirname "$LOG")"
(umask 077; : >> "$LOG"); chmod 600 "$LOG"
RESULT=$(mktemp)
trap 'rm -f "$RESULT"; cleanup' EXIT

build_steps() {
  if [ "$KIND" = source ]; then
    make_swap
    step "$(m '编译面板（第一次约 5–15 分钟）' 'Build the panel (5-15 minutes the first time)')" build_panel
    cleanup
    RELEASE_DIR="$ROOT/.build/release"
  else
    RELEASE_DIR=$ROOT
  fi
  RELEASE=$(tr -d ' \r\n' < "$RELEASE_DIR/VERSION")
}

if [ "$INSTALLED" = 1 ]; then
  STEPS=$([ "$KIND" = source ] && echo 3 || echo 2)
  step "$(m '检查所需软件' 'Check required packages')" install_packages
  choose_mirror
  build_steps
  if [ "$(cat "$BASE/current/VERSION" 2>/dev/null)" = "$RELEASE" ]; then
    title "$(m "已经是这个版本：$RELEASE" "already at this version: $RELEASE")"
    exit 0
  fi
  step "$(m "升级到 $RELEASE" "Upgrade to $RELEASE")" upgrade_panel
  title "$(m '升级完成' 'Upgrade complete')"
  exit 0
fi

STEPS=4
[ "$KIND" = source ] && STEPS=$((STEPS + 1))
[ "$TUNE" = 1 ] && STEPS=$((STEPS + 1))
[ "$DIR" != "$BASE" ] && STEPS=$((STEPS + 1))
[ "$FIREWALL" = 1 ] && STEPS=$((STEPS + 1))
[ -n "$RESTORE" ] && STEPS=$((STEPS + 1))
install -d -m 750 "$STATE_DIR"
step "$(m '安装所需软件' 'Install required packages')" install_packages
choose_mirror
echo "  $(m '下载源：' 'Downloads: ')$([ "$MIRROR" = cn ] && m '国内镜像' 'mirrors in China' || m '官方' 'official sites')"
if [ "$TUNE" = 1 ]; then step "$(m '调整内核参数' 'Raise kernel parameters')" tune_kernel; fi
build_steps
# From here on the system is changed; a later run continues with these values.
: > "$INCOMPLETE"
printf 'INSTALL_DIR=%s\nPORT=%s\nADMIN=%s\nLITE=%s\n' "$DIR" "$PORT" "$ADMIN" "$LITE" > "$CONF"
if [ "$DIR" != "$BASE" ]; then step "$(m "准备安装目录 $DIR" "Prepare $DIR")" mount_dir; fi
step "$(m '安装 Docker，启动数据库等组件' 'Install Docker, start the database and other components')" setup_deps
step "$(m '安装并启动面板' 'Install and start the panel')" install_panel
step "$(m '创建管理员' 'Create the administrator')" create_admin
if [ "$FIREWALL" = 1 ]; then step "$(m '放行防火墙端口' 'Open the firewall port')" open_firewall; fi
rm -f "$INCOMPLETE"
PASSWORD=""
if [ -n "$RESTORE" ]; then
  step "$(m '从备份恢复面板' 'Restore the panel from the backup')" restore_backup
  echo restored > "$RESULT"
fi
RESTORE_PASSPHRASE=""
show_result
