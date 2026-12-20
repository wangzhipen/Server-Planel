package market

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"sort"
	"strings"
)

// prelude is shared by install and uninstall scripts. Identifiers arrive
// validated (see ValidateVersion / ValidJob) and are single-quoted.
const prelude = `set -u
umask 022
export LC_ALL=C PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
BASE=` + AppsRoot + `; DATAROOT=` + DataRoot + `; STATE=` + StateRoot + `
PREFIX="$BASE/$APP/$V"; DATA="$DATAROOT/$APP/$LINE"; WORK="$STATE/work/$JOB"
CACHE="$STATE/cache"; CACHE_MB=${CACHE_MB:-1024}; RELAY_DIR=/opt/server-panel/apps/.server-panel-software-artifacts/market-relay
JAVA_HOME="${JAVA_HOME:-}"; PORT=""; SERVICES=""; VERIFIED=no; CHECKSUM=""; USED_URL=""
stage(){ printf '@@STAGE %s\n' "$1"; }
step(){ printf '\n==> %s\n' "$*"; }
info(){ printf '    %s\n' "$*"; }
warn(){ printf 'WARN: %s\n' "$*"; }
fail(){ printf '@@ERROR %s\n' "$*"; exit 1; }
result(){ printf '@@RESULT %s=%s\n' "$1" "$2"; }
ver_ge(){ [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -n1)" = "$2" ]; }
gen_password(){ head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' | cut -c1-24; }
case "$(uname -m)" in x86_64|amd64) A=amd64 M=x86_64 NX=x64 JX=x64;; aarch64|arm64) A=arm64 M=aarch64 NX=arm64 JX=aarch64;; *) A=$(uname -m) M=$A NX=$A JX=$A;; esac
GLIBC=$(ldd --version 2>&1 | head -n1 | grep -oE '[0-9]+\.[0-9]+$' || true)
KVER=$(uname -r | cut -d- -f1)
ID=""; ID_LIKE=""; VERSION_ID=""; [ -r /etc/os-release ] && . /etc/os-release
OSID=${ID:-unknown}; OSVER=${VERSION_ID:-0}; ELV=${OSVER%%.*}
# EL is the Enterprise Linux release a RHEL-family system is compatible with
# (for EPEL, Remi and vendor repositories): Alibaba Cloud Linux 3 reports "3"
# but takes EL8 packages. Empty where EPEL does not apply.
EL=$ELV
case "$OSID" in
  alinux) case "$ELV" in 2) EL=7;; 3) EL=8;; *) EL=9;; esac ;;
  anolis|opencloudos|tencentos) [ "$ELV" -ge 23 ] 2>/dev/null && EL=9 ;;
  kylin) EL=8 ;;
  fedora|openEuler|openeuler) EL="" ;;
esac
case "$EL" in ''|*[!0-9]*) [ "$OSID" = fedora ] || [ "$OSID" = openEuler ] || [ "$OSID" = openeuler ] || EL=8 ;; esac
case " $OSID ${ID_LIKE:-} " in *" rhel "*|*" centos "*|*" fedora "*|*" rocky "*|*" almalinux "*|*" ol "*|*" anolis "*|*" openEuler "*|*" opencloudos "*|*" kylin "*) FAMILY=rhel;; *" debian "*|*" ubuntu "*) FAMILY=debian;; *" alpine "*) FAMILY=alpine;; *) FAMILY=unknown;; esac
PM=none; for p in dnf yum apt-get apk; do command -v $p >/dev/null 2>&1 && { PM=$p; break; }; done
NPROC=$(nproc 2>/dev/null || echo 2)
HAS_SYSTEMD=0; [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1 && HAS_SYSTEMD=1
APT_UPDATED=0; REPO_FIXED=0
pkg_run(){ : >"$WORK/packages.log"; ( case $PM in
  apt-get) [ $APT_UPDATED = 1 ] || { DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1; APT_UPDATED=1; }; DEBIAN_FRONTEND=noninteractive apt-get install -y -q $* ;;
  dnf) dnf install -y -q --setopt=skip_if_unavailable=True $* ;;
  yum) yum install -y -q --setopt=skip_if_unavailable=true $* ;;
  apk) apk add --no-cache $* ;;
  *) exit 127 ;;
  esac ) >>"$WORK/packages.log" 2>&1 & pp=$!; ps=0; pl=""
  while kill -0 $pp 2>/dev/null; do sleep 2; ps=$((ps + 2))
    cur=$(tail -n1 "$WORK/packages.log" 2>/dev/null | tr '\r' '\n' | tail -n1 | cut -c1-140)
    if [ -n "$cur" ] && [ "$cur" != "$pl" ]; then info "... ${ps}s: $cur"; pl=$cur
    elif [ $((ps % 20)) = 0 ]; then info "... ${ps}s: installing packages"; fi
  done
  wait $pp; prc=$?; [ $prc = 127 ] && fail "未找到受支持的包管理器 / no supported package manager"; return $prc; }
# A failed install is retried once after repo_fix points a system whose
# repositories are gone (end-of-life releases) or unreachable at a mirror.
pkg_install(){ [ -n "$*" ] || return 0; info "installing packages: $*"
  pkg_run "$@" && return 0
  if epel_fix || repo_fix; then APT_UPDATED=0; info "retrying: $*"; pkg_run "$@" && return 0; fi
  tail -n 30 "$WORK/packages.log"; fail "软件包安装失败 / package installation failed: $*"; }
REPO_BACKUP=/etc/server-panel-repo-backup
repo_backup(){ d="$REPO_BACKUP/$(date +%Y%m%d%H%M%S)"; mkdir -p "$d"; cp -a "$@" "$d"/ 2>/dev/null; info "原软件源配置已备份到 $d / original repository files backed up to $d"; }
repo_reachable(){ curl -fsS -o /dev/null --connect-timeout 8 -m 20 "$1" 2>/dev/null || wget -q -T 20 -O /dev/null "$1" 2>/dev/null; }
repo_fix(){ [ "$REPO_FIXED" = 0 ] || return 1; REPO_FIXED=1
  AL=https://mirrors.aliyun.com
  case "$FAMILY:$OSID" in
  rhel:centos)
    case "$ELV" in
    7) case "$A" in amd64) VB=$AL/centos-vault/7.9.2009;; *) VB=$AL/centos-vault/altarch/7.9.2009;; esac
       repo_reachable "$VB/os/$M/repodata/repomd.xml" || return 1
       warn "CentOS 7 已停止维护，官方软件源已下线：改用阿里云归档源 / CentOS 7 is end-of-life: switching to the vault mirror"
       repo_backup /etc/yum.repos.d/CentOS-*.repo; rm -f /etc/yum.repos.d/CentOS-*.repo
       { for r in os updates extras; do printf '[sp-%s]\nname=CentOS 7 %s (vault mirror)\nbaseurl=%s/%s/$basearch/\ngpgcheck=1\ngpgkey=%s/centos-vault/RPM-GPG-KEY-CentOS-7\nenabled=1\n\n' "$r" "$r" "$VB" "$r" "$AL"; done; } > /etc/yum.repos.d/sp-centos-vault.repo
       [ -f /etc/yum.repos.d/epel.repo ] && grep -q 'mirrors.aliyun.com/epel/7' /etc/yum.repos.d/epel.repo && sed -i 's#mirrors.aliyun.com/epel/7#mirrors.aliyun.com/epel-archive/7#' /etc/yum.repos.d/epel.repo ;;
    8) VB=$AL/centos-vault/8.5.2111
       repo_reachable "$VB/BaseOS/$M/os/repodata/repomd.xml" || return 1
       warn "CentOS 8 已停止维护，官方软件源已下线：改用阿里云归档源 / CentOS 8 is end-of-life: switching to the vault mirror"
       repo_backup /etc/yum.repos.d/CentOS-*.repo; rm -f /etc/yum.repos.d/CentOS-*.repo
       { for r in BaseOS AppStream extras PowerTools; do printf '[sp-%s]\nname=CentOS 8 %s (vault mirror)\nbaseurl=%s/%s/$basearch/os/\ngpgcheck=1\ngpgkey=%s/centos/RPM-GPG-KEY-CentOS-Official\nenabled=1\n\n' "$r" "$r" "$VB" "$r" "$AL"; done; } > /etc/yum.repos.d/sp-centos-vault.repo ;;
    *) return 1 ;;
    esac
    yum clean all >/dev/null 2>&1; dnf clean all >/dev/null 2>&1; return 0 ;;
  debian:debian)
    CODE=${VERSION_CODENAME:-}; [ -n "$CODE" ] || return 1
    if repo_reachable "$AL/debian/dists/$CODE/Release"; then
      warn "官方 Debian 软件源不可用：改用阿里云镜像 / the Debian repositories failed: switching to the Aliyun mirror"
      repo_backup /etc/apt/sources.list /etc/apt/sources.list.d
      printf 'deb %s/debian %s main contrib non-free\ndeb %s/debian %s-updates main contrib non-free\ndeb %s/debian-security %s-security main contrib non-free\n' "$AL" "$CODE" "$AL" "$CODE" "$AL" "$CODE" > /etc/apt/sources.list
    elif repo_reachable "$AL/debian-archive/debian/dists/$CODE/Release"; then
      warn "Debian $CODE 已停止维护：改用归档源 / Debian $CODE is end-of-life: switching to the archive mirror"
      repo_backup /etc/apt/sources.list /etc/apt/sources.list.d
      printf 'deb %s/debian-archive/debian %s main contrib non-free\n' "$AL" "$CODE" > /etc/apt/sources.list
      printf 'Acquire::Check-Valid-Until "false";\n' > /etc/apt/apt.conf.d/99sp-archive
    else return 1; fi
    rm -f /etc/apt/sources.list.d/debian.sources 2>/dev/null; return 0 ;;
  debian:ubuntu)
    CODE=${VERSION_CODENAME:-${UBUNTU_CODENAME:-}}; [ -n "$CODE" ] || return 1
    case "$A" in amd64) U=$AL/ubuntu;; *) U=$AL/ubuntu-ports;; esac
    repo_reachable "$U/dists/$CODE/Release" || return 1
    warn "官方 Ubuntu 软件源不可用：改用阿里云镜像 / the Ubuntu repositories failed: switching to the Aliyun mirror"
    repo_backup /etc/apt/sources.list /etc/apt/sources.list.d
    printf 'deb %s %s main restricted universe multiverse\ndeb %s %s-updates main restricted universe multiverse\ndeb %s %s-security main restricted universe multiverse\n' "$U" "$CODE" "$U" "$CODE" "$U" "$CODE" > /etc/apt/sources.list
    rm -f /etc/apt/sources.list.d/ubuntu.sources 2>/dev/null; return 0 ;;
  esac
  return 1; }
pkg_try(){ pkg_install "$@" 2>/dev/null || true; }
pkg_remove(){ [ -n "$*" ] || return 0; info "removing packages: $*"
  case $PM in apt-get) DEBIAN_FRONTEND=noninteractive apt-get remove -y -q $* ;; dnf) dnf remove -y -q $* ;; yum) yum remove -y -q $* ;; apk) apk del $* ;; esac >>"$WORK/packages.log" 2>&1 || { tail -n 30 "$WORK/packages.log"; fail "软件包卸载失败 / package removal failed: $*"; }; }
pkg_version(){ case $PM in yum|dnf) rpm -q --qf '%{VERSION}-%{RELEASE}\n' "$1" 2>/dev/null | head -n1 ;; apt-get) dpkg-query -W -f='${Version}\n' "$1" 2>/dev/null ;; apk) apk info -e -v "$1" 2>/dev/null ;; esac; }
need_tool(){ command -v "$1" >/dev/null 2>&1 || pkg_install "$2"; }
# EPEL: an existing configuration is kept while it answers; a missing or
# unreachable one (official metalinks are often blocked, and a wrong release
# such as epel/3 on Alibaba Cloud Linux 3 does not exist) is replaced by the
# Aliyun mirror for the compatible EL release. Original files are backed up.
EPEL_FIXED=0
epel_write(){ EPEL_FIXED=1
  if [ "$EL" = 7 ]; then EB="https://mirrors.aliyun.com/epel-archive/7/\$basearch"; else EB="https://mirrors.aliyun.com/epel/$EL/Everything/\$basearch"; fi
  ls /etc/yum.repos.d/epel*.repo >/dev/null 2>&1 && { repo_backup /etc/yum.repos.d/epel*.repo; rm -f /etc/yum.repos.d/epel*.repo; }
  printf '[epel]\nname=EPEL %s (Aliyun mirror)\nbaseurl=%s\ngpgcheck=1\ngpgkey=https://mirrors.aliyun.com/epel/RPM-GPG-KEY-EPEL-%s\nenabled=1\nskip_if_unavailable=1\n' "$EL" "$EB" "$EL" > /etc/yum.repos.d/epel.repo
  yum clean metadata >/dev/null 2>&1; dnf clean metadata >/dev/null 2>&1; return 0; }
epel_answers(){ T=""; command -v timeout >/dev/null 2>&1 && T="timeout 120"
  $T $PM -q --disablerepo='*' --enablerepo='epel' makecache >/dev/null 2>&1; }
enable_epel(){ [ "$FAMILY" = rhel ] && [ -n "$EL" ] || return 0
  if rpm -q epel-release >/dev/null 2>&1 || [ -f /etc/yum.repos.d/epel.repo ]; then
    epel_answers && return 0
    warn "现有 EPEL 源无法访问，改用阿里云镜像 / the configured EPEL repository does not answer: switching to the Aliyun mirror"
  else info "enabling EPEL $EL (Aliyun mirror)"; fi
  epel_write
  # Some EPEL packages need the CodeReady Builder / PowerTools repository.
  if [ "$EL" -ge 8 ] 2>/dev/null; then { dnf config-manager --set-enabled crb || dnf config-manager --set-enabled powertools; } >/dev/null 2>&1 || true; fi; }
# epel_fix runs when an install failed because of EPEL metadata or packages.
epel_fix(){ [ "$FAMILY" = rhel ] && [ -n "$EL" ] && [ "$EPEL_FIXED" = 0 ] || return 1
  grep -qiE "epel|RPM-GPG-KEY-EPEL" "$WORK/packages.log" 2>/dev/null || return 1
  warn "EPEL 源出错，改用阿里云镜像后重试 / EPEL failed: switching to the Aliyun mirror and retrying"
  epel_write; }
# fetch downloads into a .part file next to the cache and resumes it after a
# dropped connection (and across task retries); a server without range
# support (curl 33) restarts from zero.
fetch(){ out=$1; shift; mkdir -p "$CACHE"; part="$CACHE/$(basename "$out").part"
  for u in "$@"; do info "GET $u"; t0=$(date +%s); ok=1
    if command -v curl >/dev/null 2>&1; then n=0
      while [ $n -lt 4 ]; do n=$((n+1))
        curl -fL --connect-timeout 20 --speed-limit 1024 --speed-time 60 -sS -C - -o "$part" "$u"; rc=$?
        [ $rc = 0 ] && { ok=0; break; }
        [ $rc = 33 ] && rm -f "$part"
        [ $rc = 22 ] && break
        [ -s "$part" ] && info "连接中断 (curl $rc)，从 $(du -h "$part" | cut -f1) 处继续 / interrupted, resuming"
        sleep 3
      done
    else wget -q -c -O "$part" "$u"; ok=$?; fi
    if [ $ok = 0 ] && [ -s "$part" ]; then mv -f "$part" "$out"; USED_URL=$u; info "downloaded $(du -h "$out" | cut -f1) in $(( $(date +%s) - t0 ))s"; return 0; fi
    rm -f "$part"; warn "download failed: $u"; done
  relay "$out" "$@"; }
# relay asks the panel to download what the host cannot reach and to send it
# over the panel's own connection to the host (RELAY_DIR, restricted to root
# and the agent/operator group with no world access). The panel writes the
# file, then NAME.ok holding its SHA-256 (or NAME.fail with the reason); the
# publisher checksum is checked afterwards as for any download.
relay(){ out=$1; shift; [ -n "${SP_NO_RELAY:-}" ] && return 1
  mkdir -p "$RELAY_DIR" || return 1
  RELAY_GRP=""
  for u in "${SP_RELAY_USER:-}" "${SUDO_USER:-}" server-panel-v8-agent; do
    [ -n "$u" ] && id "$u" >/dev/null 2>&1 && { RELAY_GRP=$(id -gn "$u" 2>/dev/null); break; }
  done
  if [ -n "$RELAY_GRP" ] && chgrp "$RELAY_GRP" "$RELAY_DIR" 2>/dev/null; then
    chmod 1730 "$RELAY_DIR" || return 1
  else
    chmod 0700 "$RELAY_DIR" || return 1
  fi
  id="$JOB-$(gen_password | cut -c1-12)-$(basename "$out")"; f="$RELAY_DIR/$id"; rm -f "$f" "$f.ok" "$f.fail"
  info "主机无法直接下载，改由面板下载后传给主机 / the host cannot download it; the panel fetches it and sends it over"
  printf '@@FETCH %s %s\n' "$id" "$*"
  i=0; while [ $i -lt "${RELAY_WAIT:-3600}" ]; do
    [ -f "$f.ok" ] && [ ! -L "$f.ok" ] && break
    [ -f "$f.fail" ] && [ ! -L "$f.fail" ] && { warn "面板也无法下载 / the panel could not download it either: $(head -c 300 "$f.fail")"; rm -f "$f" "$f.fail"; return 1; }
    sleep 2; i=$((i+2)); done
  [ -f "$f.ok" ] && [ ! -L "$f.ok" ] || { warn "等待面板传输超时 / timed out waiting for the panel"; rm -f "$f"; return 1; }
  want=$(tr -d ' \n\r' < "$f.ok"); rm -f "$f.ok"
  [ -f "$f" ] && [ ! -L "$f" ] && [ "$(sha256sum "$f" | awk '{print $1}')" = "$want" ] || { rm -f "$f"; warn "面板传来的文件校验失败 / the file from the panel failed its transfer check"; return 1; }
  mv -f "$f" "$out" && USED_URL="panel-relay:${1:-}" && info "已通过面板取得 $(du -h "$out" | cut -f1) / received through the panel"; }
# cache_store keeps a verified download for reinstalls, bounded to
# CACHE_MB in total, skipped when the filesystem has under 2 GB free.
cache_store(){ src=$1; name=$2; mkdir -p "$CACHE" || return 0
  free=$(df -Pm "$CACHE" 2>/dev/null | awk 'NR==2{print $4}'); [ "${free:-0}" -gt 2048 ] || { info "磁盘空间不足 2GB，不保留下载缓存 / low disk, not caching"; return 0; }
  size=$(du -m "$src" | cut -f1); [ "$size" -lt "$CACHE_MB" ] || return 0
  cp -f "$src" "$CACHE/$name.tmp" && mv -f "$CACHE/$name.tmp" "$CACHE/$name" && sha256sum "$CACHE/$name" | awk '{print $1}' > "$CACHE/$name.sha256" || { rm -f "$CACHE/$name" "$CACHE/$name.tmp" "$CACHE/$name.sha256"; return 0; }
  cache_prune; }
cache_prune(){ [ -d "$CACHE" ] || return 0
  find "$CACHE" -maxdepth 1 -type f -mtime +30 -delete 2>/dev/null
  while [ "$(du -sm "$CACHE" | cut -f1)" -gt "$CACHE_MB" ]; do
    oldest=$(ls -1tr "$CACHE" | grep -v '\.sha256$' | head -n1); [ -n "$oldest" ] || break
    rm -f "$CACHE/$oldest" "$CACHE/$oldest.sha256"; done; }
fetch_text(){ if command -v curl >/dev/null 2>&1; then curl -fsSL --connect-timeout 15 -m 180 "$1" 2>/dev/null; else wget -q -O - "$1" 2>/dev/null; fi && return 0
  # Checksums too come through the panel when the host cannot reach them.
  t="$WORK/text-$(printf '%s' "$1" | cksum | cut -d' ' -f1)"; relay "$t" "$1" >&2 && cat "$t"; }
parse_sum(){ t=$(printf '%s\n' "$1" | head -n 20); f=$(printf '%s\n' "$t" | awk 'NR==1{print tolower($1)}')
  case ${#f} in 40|64|128) case "$f" in *[!0-9a-f]*) ;; *) echo "$f"; return;; esac;; esac
  printf '%s' "$t" | sed 's/^[^:]*://' | tr -d ' \n\r\t' | tr 'A-F' 'a-f' | grep -oE '^[0-9a-f]+'; }
digest(){ case ${#2} in 40) sha1sum "$1";; 128) sha512sum "$1";; *) sha256sum "$1";; esac | awk '{print $1}'; }
port_used(){ if command -v ss >/dev/null 2>&1; then ss -ltn 2>/dev/null | awk 'NR>1{print $4}' | grep -Eq "[:.]$1\$"; else netstat -ltn 2>/dev/null | awk 'NR>2{print $4}' | grep -Eq "[:.]$1\$"; fi; }
port_taken(){ port_used "$1" && return 0; for f in "$STATE"/installed/*; do [ -f "$f" ] || continue; [ "$f" = "$STATE/installed/$APP@$V" ] && continue; grep -qx "port=$1" "$f" && return 0; done; return 1; }
free_port(){ p=$1; while port_taken "$p"; do p=$((p+1)); done; echo "$p"; }
wait_port(){ i=0; while [ $i -lt "$2" ]; do port_used "$1" && return 0; sleep 1; i=$((i+1)); done; return 1; }
ensure_user(){ id "$1" >/dev/null 2>&1 && return 0; useradd --system --home-dir "${2:-/nonexistent}" --no-create-home --shell /sbin/nologin "$1" 2>/dev/null || useradd -r -s /sbin/nologin "$1" 2>/dev/null || adduser -S -D -H "$1" 2>/dev/null || fail "无法创建系统用户 $1 / cannot create user $1"; }
java_major(){ "$1" -version 2>&1 | head -n1 | sed -E 's/.*version "([0-9]+)(\.([0-9]+))?.*/\1 \3/' | awk '{ if ($1 == 1) print $2; else print $1 }'; }
find_java(){ for d in $(ls -d "$BASE"/jdk/*/ 2>/dev/null | grep -v /current/ | sort -rV); do d=${d%/}; [ -x "$d/bin/java" ] || continue; [ "$(java_major "$d/bin/java")" -ge "$1" ] 2>/dev/null && { JAVA_HOME=$d; return 0; }; done
  j=$(command -v java 2>/dev/null) || return 1; j=$(readlink -f "$j"); [ "$(java_major "$j")" -ge "$1" ] 2>/dev/null || return 1
  JAVA_HOME=$(dirname "$(dirname "$j")"); case "$JAVA_HOME" in */jre) JAVA_HOME=${JAVA_HOME%/jre};; esac; return 0; }
use_gcc(){ cur=$(gcc -dumpversion 2>/dev/null | cut -d. -f1); [ -n "$cur" ] && [ "$cur" -ge "$1" ] && return 0
  for e in $(ls -d /opt/rh/devtoolset-*/enable /opt/rh/gcc-toolset-*/enable 2>/dev/null | sort -t- -k2 -rn); do n=$(echo "$e" | grep -oE 'toolset-[0-9]+' | cut -d- -f2)
    if [ "$n" -ge "$1" ]; then set +u; . "$e"; set -u; info "using $(gcc --version | head -n1) from $(dirname "$e")"; return 0; fi; done
  fail "需要 gcc >= $1（当前 ${cur:-未安装}），请先安装 devtoolset/gcc-toolset / gcc >= $1 required (found ${cur:-none})"; }
quiet(){ info "\$ $*"; ( "$@" ) >>"$WORK/build.log" 2>&1 & qp=$!; qs=0; ql=""
  while kill -0 $qp 2>/dev/null; do sleep 2; qs=$((qs + 2))
    cur=$(tail -n1 "$WORK/build.log" 2>/dev/null | tr '\r' '\n' | tail -n1 | cut -c1-140)
    if [ -n "$cur" ] && [ "$cur" != "$ql" ]; then info "... ${qs}s: $cur"; ql=$cur
    elif [ $((qs % 20)) = 0 ]; then info "... ${qs}s: running ($1)"; fi
  done
  wait $qp || { echo "---- build.log (last 60 lines) ----"; tail -n 60 "$WORK/build.log"; fail "命令失败 / command failed: $1"; }; }
mkdir -p "$WORK" "$STATE/installed"; chmod 755 "$STATE" "$STATE/installed" 2>/dev/null
`

var quote = shellquote.Quote

func scriptHeader(e Entry, version, line, job, op string) string {
	return "#!/bin/sh\nAPP=" + quote(e.ID) + "; V=" + quote(version) + "; LINE=" + quote(line) + "; JOB=" + quote(job) + "; OP=" + quote(op) + "; KIND=" + quote(string(e.Kind)) + "\n" + prelude
}

func familyCase(values map[string]string, variable string) string {
	if len(values) == 0 {
		return variable + "=\"\"\n"
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(variable + "=\"\"; case \"$FAMILY\" in ")
	for _, k := range keys {
		b.WriteString(k + ") " + variable + "=\"" + values[k] + "\";; ")
	}
	b.WriteString("esac\n")
	return b.String()
}

func unitName(e Entry, u Unit) string {
	switch {
	case u.Name != "":
		return u.Name
	case len(u.ByFamily) > 0:
		return ""
	case u.Suffix != "":
		return "sp-$APP-$LINE-" + u.Suffix
	default:
		return "sp-$APP-$LINE"
	}
}

func unitScript(e Entry, u Unit) string {
	var b strings.Builder
	if len(u.ByFamily) > 0 {
		b.WriteString(familyCase(u.ByFamily, "U"))
	} else {
		b.WriteString("U=\"" + unitName(e, u) + "\"\n")
	}
	b.WriteString(`[ -n "$U" ] && SERVICES="${SERVICES:+$SERVICES,}$U"` + "\n")
	if u.Exec == "" {
		// Distribution unit: enable it and (unless it needs site config) start it.
		b.WriteString(`if [ -n "$U" ] && [ $HAS_SYSTEMD = 1 ]; then systemctl daemon-reload; systemctl enable "$U" >/dev/null 2>&1 || warn "cannot enable $U"`)
		if !u.NoStart {
			b.WriteString(`; systemctl restart "$U" || { journalctl -u "$U" -n 30 --no-pager 2>/dev/null; fail "服务 $U 启动失败 / $U failed to start"; }; info "started $U"`)
		} else {
			b.WriteString(`; info "$U is enabled; edit its configuration, then start it"`)
		}
		b.WriteString("; fi\n")
		return b.String()
	}
	userLine, typ, wd := "", u.Type, u.WorkDir
	if u.User != "" && u.User != "root" {
		userLine = "User=" + u.User + "\n"
	}
	if typ == "" {
		typ = "simple"
	}
	if wd == "" {
		wd = "$PREFIX"
	}
	var env strings.Builder
	for _, item := range u.Env {
		env.WriteString("Environment=\"" + item + "\"\n")
	}
	extra := strings.Join(u.Extra, "\n")
	if extra != "" {
		extra += "\n"
	}
	b.WriteString(`if [ $HAS_SYSTEMD = 1 ]; then
cat > "/etc/systemd/system/$U.service" <<SPUNIT
[Unit]
Description=Server Panel market: $APP $V
After=network-online.target
Wants=network-online.target

[Service]
Type=` + typ + `
` + userLine + `WorkingDirectory=` + wd + `
` + env.String() + `ExecStart=` + u.Exec + `
Restart=on-failure
RestartSec=5
LimitNOFILE=65535
SuccessExitStatus=143 SIGTERM
` + extra + `
[Install]
WantedBy=multi-user.target
SPUNIT
systemctl daemon-reload; systemctl enable "$U" >/dev/null 2>&1
systemctl restart "$U" || { journalctl -u "$U" -n 40 --no-pager 2>/dev/null; fail "服务 $U 启动失败 / $U failed to start"; }
info "service $U started"
else warn "未检测到 systemd，已安装但未注册服务 / no systemd: installed without a service"; fi
`)
	return b.String()
}

func formatSelect(format string) string { return format }

const downloadAndVerify = `[ -n "${FILE:-}" ] || FILE=$(basename "${URLS%% *}" | sed 's/[?].*//')
STRIP=${STRIP:-1}; SUMKIND=${SUMKIND:-none}; SUMS=${SUMS:-}
case "${FORMAT:-tgz}" in txz|xz) need_tool xz xz;; tbz) need_tool bzip2 bzip2;; zip) need_tool unzip unzip;; esac
need_tool tar tar; command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 || pkg_install curl
stage downloading
OUT="$WORK/$FILE"; rm -f "$OUT"; FROM_CACHE=no
# A verified copy from an earlier install of the same file is reused; its
# recorded SHA-256 is re-checked so a damaged cache entry is never used.
if [ -s "$CACHE/$FILE" ] && [ -s "$CACHE/$FILE.sha256" ]; then
  if [ "$(sha256sum "$CACHE/$FILE" | awk '{print $1}')" = "$(cat "$CACHE/$FILE.sha256")" ]; then
    cp -f "$CACHE/$FILE" "$OUT" && FROM_CACHE=yes && USED_URL="cache" && touch "$CACHE/$FILE" && info "使用本机下载缓存 / using cached download $FILE ($(du -h "$OUT" | cut -f1))"
  else warn "下载缓存已损坏，重新下载 / cached copy is damaged, downloading again"; rm -f "$CACHE/$FILE" "$CACHE/$FILE.sha256"; fi
fi
[ "$FROM_CACHE" = yes ] || fetch "$OUT" $URLS || fail "下载失败（所有镜像均不可用） / download failed from every mirror"
stage verifying_artifact
EXPECT=""
case "$SUMKIND" in
file) for s in $SUMS; do t=$(fetch_text "$s") || continue; EXPECT=$(parse_sum "$t"); case ${#EXPECT} in 40|64|128) break;; *) EXPECT="";; esac; done ;;
sums) for s in $SUMS; do t=$(fetch_text "$s") || continue; EXPECT=$(printf '%s\n' "$t" | grep -F "$FILE" | grep -v -F "$FILE." | head -n1 | awk '{print tolower($1)}'); [ -n "$EXPECT" ] && break; done ;;
go) EXPECT=$(fetch_text 'https://golang.google.cn/dl/?mode=json&include=all' | tr -d ' \n\r\t' | grep -oE "\"filename\":\"$FILE\"[^}]*" | grep -oE '"sha256":"[0-9a-f]{64}"' | head -n1 | grep -oE '[0-9a-f]{64}') ;;
adoptium) t=$(fetch_text "https://api.adoptium.net/v3/assets/latest/$LINE/hotspot?architecture=$JX&image_type=jdk&os=linux&vendor=eclipse")
  case "$t" in *"$FILE"*) EXPECT=$(printf '%s' "$t" | tr -d ' \n\r\t' | grep -oE '"checksum":"[0-9a-f]{64}"' | head -n1 | grep -oE '[0-9a-f]{64}');; esac ;;
esac
if [ -n "$EXPECT" ]; then ACTUAL=$(digest "$OUT" "$EXPECT")
  if [ "$ACTUAL" != "$EXPECT" ] && [ "$FROM_CACHE" = yes ]; then
    warn "缓存文件与发布方校验和不一致，重新下载 / cached file differs from the publisher checksum, downloading again"
    rm -f "$CACHE/$FILE" "$CACHE/$FILE.sha256" "$OUT"; FROM_CACHE=no
    fetch "$OUT" $URLS || fail "下载失败（所有镜像均不可用） / download failed from every mirror"
    ACTUAL=$(digest "$OUT" "$EXPECT")
  fi
  [ "$ACTUAL" = "$EXPECT" ] || fail "校验和不匹配 / checksum mismatch: expected $EXPECT, got $ACTUAL"
  VERIFIED=yes; CHECKSUM=$EXPECT; info "checksum verified (${#EXPECT} hex digits)"
else CHECKSUM=$(sha256sum "$OUT" | awk '{print $1}'); warn "源站未提供可用的校验和，已通过 HTTPS 下载并记录 SHA-256 / no publisher checksum available; recorded SHA-256 $CHECKSUM"; fi
[ "$FROM_CACHE" = yes ] || cache_store "$OUT" "$FILE"
extract(){ dest=$1; mkdir -p "$dest"
  case "${FORMAT:-tgz}" in
  tgz) tar -xzf "$OUT" -C "$dest" --strip-components="$STRIP" --no-same-owner ;;
  txz) tar -xJf "$OUT" -C "$dest" --strip-components="$STRIP" --no-same-owner ;;
  tbz) tar -xjf "$OUT" -C "$dest" --strip-components="$STRIP" --no-same-owner ;;
  zip) rm -rf "$WORK/unz"; unzip -q "$OUT" -d "$WORK/unz" || return 1; src="$WORK/unz"
       [ "$STRIP" = 1 ] && src=$(find "$WORK/unz" -mindepth 1 -maxdepth 1 -type d | head -n1); cp -a "$src"/. "$dest"/ ;;
  raw) mkdir -p "$dest/bin"; cp "$OUT" "$dest/bin/$RAWNAME" && chmod 755 "$dest/bin/$RAWNAME" ;;
  xz) mkdir -p "$dest/bin"; xz -dc "$OUT" > "$dest/bin/$RAWNAME" && chmod 755 "$dest/bin/$RAWNAME" ;;
  war) mkdir -p "$dest/lib"; cp "$OUT" "$dest/lib/$FILE" ;;
  esac; }
`

// InstallScript is the complete root script for one install job.
func InstallScript(appID, version, job string) (string, error) {
	e, line, err := ValidateVersion(appID, version)
	if err != nil {
		return "", err
	}
	if !ValidJob(job) {
		return "", ErrInvalidJob
	}
	switch e.Kind {
	case KindCompose:
		return composeInstallScript(e, line, version, job), nil
	case KindStack:
		return stackInstallScript(e, line, version, job)
	}
	req := e.Effective(line)
	r := e.recipe
	var b strings.Builder
	b.WriteString(scriptHeader(e, version, line.ID, job, "install"))
	fmt.Fprintf(&b, "MIN_GLIBC=%s; MIN_KERNEL=%s; MIN_MEM=%d; MIN_DISK=%d; JAVA_NEED=%d; GCC_NEED=%d; GLIBC217=%t\n",
		quote(req.MinGlibc), quote(req.MinKernel), req.MinMemoryMB, req.MinDiskMB, req.Java, req.Gcc, req.Glibc217)
	b.WriteString(`stage preflight
step "预检 / preflight: $APP $V ($KIND) — $(uname -sr), glibc ${GLIBC:-?}, ${PRETTY_NAME:-$OSID $OSVER}"
[ "$(id -u)" = 0 ] || fail "需要 root 权限 / root is required"
`)
	if len(req.Arch) > 0 {
		b.WriteString(`case "$A" in ` + strings.Join(req.Arch, "|") + `) ;; *) fail "不支持的 CPU 架构 $(uname -m) / unsupported architecture";; esac` + "\n")
	}
	b.WriteString(`if [ -n "$MIN_GLIBC" ] && [ "$GLIBC217" != true ] && [ "$KIND" != package ]; then ver_ge "${GLIBC:-0}" "$MIN_GLIBC" || fail "需要 glibc >= $MIN_GLIBC（当前 ${GLIBC:-未知}） / glibc >= $MIN_GLIBC required"; fi
if [ -n "$MIN_KERNEL" ]; then ver_ge "$KVER" "$MIN_KERNEL" || fail "需要 Linux 内核 >= $MIN_KERNEL（当前 $KVER） / kernel >= $MIN_KERNEL required"; fi
MEM=$(awk '/MemTotal/{print int($2/1024)}' /proc/meminfo); [ $((MEM * 10)) -ge $((MIN_MEM * 9)) ] || fail "内存不足：需要 ${MIN_MEM} MB，当前 ${MEM} MB / not enough memory"
mkdir -p "$BASE"; FREE=$(df -Pm "$BASE" | awk 'NR==2{print $4}'); [ "$FREE" -ge "$MIN_DISK" ] || fail "磁盘空间不足：需要 ${MIN_DISK} MB，$BASE 剩余 ${FREE} MB / not enough disk space"
info "memory ${MEM} MB, free disk ${FREE} MB on $BASE, ${NPROC} CPU"
`)
	// Reinstalling: stop this line's services first so ports and files free up.
	for _, u := range r.Units {
		if u.Exec != "" {
			b.WriteString(`[ $HAS_SYSTEMD = 1 ] && systemctl stop "` + unitName(e, u) + `" >/dev/null 2>&1` + "\n")
		}
	}
	b.WriteString("stage resolving_dependencies\n")
	if r.Select != "" && e.Kind == KindPackage {
		b.WriteString(r.Select + "\n")
	}
	if r.Epel {
		b.WriteString("enable_epel\n")
	}
	if r.Repo != "" {
		b.WriteString(r.Repo + "\n")
	}
	b.WriteString(familyCase(r.Deps, "DEPS"))
	b.WriteString("pkg_install $DEPS\n")
	if e.Kind == KindSource {
		b.WriteString(`if [ "$GCC_NEED" -gt 0 ]; then use_gcc "$GCC_NEED"; else command -v gcc >/dev/null 2>&1 || fail "缺少 gcc / gcc is missing"; fi` + "\n")
	}
	if req.Java > 0 {
		b.WriteString(`find_java "$JAVA_NEED" || fail "需要 Java $JAVA_NEED+：请先在软件市场安装 OpenJDK $JAVA_NEED 或更高版本 / Java $JAVA_NEED+ is required: install OpenJDK first"
info "JAVA_HOME=$JAVA_HOME (Java $(java_major "$JAVA_HOME/bin/java"))"
`)
	}
	switch e.Kind {
	case KindBinary, KindSource:
		b.WriteString(r.Select + "\n" + downloadAndVerify + "stage installing\n")
		if e.Kind == KindSource {
			b.WriteString(`SRC="$WORK/src"; rm -rf "$SRC"; extract "$SRC" || fail "解压失败 / extract failed"
rm -rf "$PREFIX"; mkdir -p "$PREFIX"; cd "$SRC" || fail "missing source"
` + r.Build + `
cd /
`)
		} else {
			b.WriteString(`rm -rf "$PREFIX.new"; extract "$PREFIX.new" || fail "解压失败 / extract failed"
rm -rf "$PREFIX"; mv "$PREFIX.new" "$PREFIX"
`)
		}
		// Archives may ship 0750 trees; services run as their own users, so
		// the install tree must be world-readable (secrets live under DATA).
		b.WriteString(`chmod -R u+rwX,go+rX "$PREFIX"` + "\n")
		b.WriteString(`info "installed into $PREFIX"` + "\n")
	case KindInstaller:
		b.WriteString(`rm -rf "$PREFIX"; mkdir -p "$PREFIX"` + "\n" + r.Install + "\n")
	case KindPackage:
		b.WriteString("stage installing\n" + familyCase(r.Packages, "PKGS"))
		b.WriteString(`[ -n "$PKGS" ] || fail "此系统（$FAMILY）没有可用的软件包定义 / no package for this distribution"
pkg_install $PKGS
`)
	}
	b.WriteString("stage configuring\n")
	if e.Kind != KindPackage {
		b.WriteString(`cd "$PREFIX"` + "\n")
	}
	if r.Post != "" {
		b.WriteString(r.Post + "\n")
	}
	if e.Kind != KindPackage {
		b.WriteString(`ln -sfn "$PREFIX" "$BASE/$APP/current"` + "\n")
		for _, bin := range r.Bins {
			b.WriteString(`[ -e "$PREFIX/` + bin + `" ] && ln -sfn "$BASE/$APP/current/` + bin + `" "/usr/local/bin/` + lastPath(bin) + `"` + "\n")
		}
	}
	if len(r.Profile) > 0 {
		b.WriteString("cat > \"/etc/profile.d/sp-$APP.sh\" <<'SPPROFILE'\n" + strings.Join(r.Profile, "\n") + "\nSPPROFILE\n")
	}
	b.WriteString("cd /\nstage starting\n")
	for _, u := range r.Units {
		b.WriteString(unitScript(e, u))
	}
	b.WriteString("stage health_check\n")
	wait := r.Wait
	if wait == 0 {
		wait = 60
	}
	started := false
	for _, u := range r.Units {
		if !u.NoStart {
			started = true
		}
	}
	if r.Port && started {
		fmt.Fprintf(&b, `if [ -n "$PORT" ] && [ $HAS_SYSTEMD = 1 ]; then info "waiting for port $PORT (up to %ds)"; wait_port "$PORT" %d || { for u in $(echo "$SERVICES" | tr , ' '); do journalctl -u "$u" -n 40 --no-pager 2>/dev/null; done; fail "服务未在 %d 秒内监听端口 $PORT / the service did not listen on $PORT"; }; info "port $PORT is listening"; fi`+"\n", wait, wait, wait)
	}
	if started {
		b.WriteString(`if [ $HAS_SYSTEMD = 1 ]; then sleep 2; for u in $(echo "$SERVICES" | tr , ' '); do st=$(systemctl is-active "$u" 2>/dev/null); [ "$st" = active ] || { journalctl -u "$u" -n 40 --no-pager 2>/dev/null; fail "服务 $u 状态为 $st / $u is $st"; }; done; fi` + "\n")
	}
	if r.AfterStart != "" {
		b.WriteString(r.AfterStart + "\n")
	}
	b.WriteString("stage verifying_runtime\n")
	if r.Version != "" {
		// JSON log lines (Caddy warns on stderr before printing its version)
		// carry timestamps that would be read as the version.
		b.WriteString(`VER_OUT=$( { ` + r.Version + `; } 2>&1 | grep -v '^[[:space:]]*{' | head -n 2 | tr '\n' ' ' | sed 's/ *$//')` + "\n")
	} else {
		b.WriteString(`VER_OUT=""` + "\n")
	}
	if e.Kind == KindPackage {
		b.WriteString(familyCase(r.Query, "QPKG"))
		b.WriteString(`PV=$(pkg_version "$QPKG"); [ -n "$PV" ] || fail "安装后未检测到软件包 $QPKG / package $QPKG is not installed"; VER_OUT="${VER_OUT:-$PV}"; result package "$QPKG $PV"; result packages "$PKGS"` + "\n")
		if r.Bin != "" {
			b.WriteString(`BIN=$(command -v ` + r.Bin + ` 2>/dev/null); [ -n "$BIN" ] && result bin "$BIN"` + "\n")
		}
	}
	b.WriteString(`[ -n "$VER_OUT" ] || fail "无法读取安装后的版本 / cannot read the installed version"
info "version: $VER_OUT"
VER_NUM=$(printf '%s' "$VER_OUT" | grep -oE '[0-9]+(\.[0-9]+)+([._+-][0-9A-Za-z.]+)?' | head -n1)
result version "${VER_NUM:-$VER_OUT}"
`)
	if e.Kind != KindPackage {
		b.WriteString(`result dir "$PREFIX"` + "\n")
		b.WriteString(`[ -d "$DATA" ] && result data "$DATA"` + "\n")
		if e.Kind != KindInstaller {
			b.WriteString(`result checksum "$CHECKSUM"; result verified "$VERIFIED"; result source "$USED_URL"` + "\n")
		}
	}
	b.WriteString(`[ -n "$SERVICES" ] && result service "$SERVICES"
[ -n "$PORT" ] && result port "$PORT"
`)
	for _, line := range r.Results {
		b.WriteString(line + "\n")
	}
	if len(r.Profile) > 0 {
		b.WriteString(`result env "/etc/profile.d/sp-$APP.sh"` + "\n")
	}
	b.WriteString(`if [ -n "$SERVICES" ] && [ $HAS_SYSTEMD = 1 ]; then ST=""; for u in $(echo "$SERVICES" | tr , ' '); do ST="${ST:+$ST, }$u: $(systemctl is-active "$u" 2>/dev/null)"; done; result status "$ST"; fi
{ printf 'app=%s\nversion=%s\nline=%s\nkind=%s\ndir=%s\nservice=%s\nport=%s\ninstalled=%s\nreported=%s\n' "$APP" "$V" "$LINE" "$KIND" "$PREFIX" "$SERVICES" "$PORT" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$VER_OUT"; [ "$KIND" = package ] && printf 'packages=%s\n' "$PKGS"; } > "$STATE/installed/$APP@$V"
chmod 644 "$STATE/installed/$APP@$V"
rm -rf "$WORK/src" "$WORK/unz" 2>/dev/null; [ -n "${FILE:-}" ] && rm -f "$WORK/$FILE"
step "完成 / done"
`)
	return b.String(), nil
}

func lastPath(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// UninstallScript removes one installed version; data survives unless purge.
func UninstallScript(appID, version, job string, purge bool) (string, error) {
	e, line, err := ValidateVersion(appID, version)
	if err != nil {
		return "", err
	}
	if !ValidJob(job) {
		return "", ErrInvalidJob
	}
	switch e.Kind {
	case KindCompose:
		return composeUninstallScript(e, line, version, job, purge), nil
	case KindStack:
		return stackUninstallScript(e, line, version, job, purge), nil
	}
	r := e.recipe
	var b strings.Builder
	b.WriteString(scriptHeader(e, version, line.ID, job, "uninstall"))
	fmt.Fprintf(&b, "PURGE=%t\n", purge)
	b.WriteString(`stage preflight
[ "$(id -u)" = 0 ] || fail "需要 root 权限 / root is required"
REC="$STATE/installed/$APP@$V"
[ -f "$REC" ] || [ -d "$PREFIX" ] || fail "$APP $V 未通过软件市场安装 / $APP $V is not installed by the market"
SERVICES=$(sed -n 's/^service=//p' "$REC" 2>/dev/null)
step "卸载 / uninstall: $APP $V"
stage installing
for u in $(echo "$SERVICES" | tr , ' '); do [ $HAS_SYSTEMD = 1 ] || break; systemctl disable --now "$u" >/dev/null 2>&1; info "stopped $u"
  case "$u" in sp-*) rm -f "/etc/systemd/system/$u.service";; esac; done
# What the website module added so sites can run on the market Nginx.
case "$(readlink /usr/sbin/nginx 2>/dev/null)" in "$BASE/$APP"/*) rm -f /usr/sbin/nginx;; esac
case "$(readlink /etc/systemd/system/nginx.service 2>/dev/null)" in */sp-$APP-*) rm -f /etc/systemd/system/nginx.service;; esac
[ $HAS_SYSTEMD = 1 ] && systemctl daemon-reload
`)
	if r.Uninstall != "" {
		b.WriteString(r.Uninstall + "\n")
	}
	if e.Kind == KindPackage {
		if r.Select != "" {
			b.WriteString(r.Select + "\n")
		}
		b.WriteString(`PKGS=$(sed -n 's/^packages=//p' "$REC" 2>/dev/null)` + "\n")
		b.WriteString(`[ -n "$PKGS" ] || { ` + strings.TrimSuffix(familyCase(r.Packages, "PKGS"), "\n") + `; }` + "\n")
		b.WriteString("pkg_remove $PKGS\n")
	} else {
		b.WriteString(`for l in /usr/local/bin/*; do [ -L "$l" ] || continue; case "$(readlink "$l")" in "$PREFIX"/*) rm -f "$l";; esac; done
rm -rf "$PREFIX"; info "removed $PREFIX"
CUR=$(readlink "$BASE/$APP/current" 2>/dev/null || true)
if [ "$CUR" = "$PREFIX" ] || [ ! -e "$BASE/$APP/current" ]; then
  NEXT=$(ls -d "$BASE/$APP"/*/ 2>/dev/null | grep -v '/current/$' | sed 's#/$##' | sort -V | tail -n1)
  if [ -n "$NEXT" ]; then ln -sfn "$NEXT" "$BASE/$APP/current"; info "current version is now $(basename "$NEXT")"
  else rm -f "$BASE/$APP/current"; for l in /usr/local/bin/*; do [ -L "$l" ] || continue; case "$(readlink "$l")" in "$BASE/$APP"/*) rm -f "$l";; esac; done
    rm -f "/etc/profile.d/sp-$APP.sh"; rmdir "$BASE/$APP" 2>/dev/null; fi
fi
if [ "$PURGE" = true ]; then rm -rf "$DATA"; rmdir "$(dirname "$DATA")" 2>/dev/null; info "removed data $DATA"; elif [ -d "$DATA" ]; then info "kept data $DATA"; result data "$DATA"; fi
`)
	}
	b.WriteString(`rm -f "$REC"
stage verifying_runtime
result removed "$APP $V"
step "完成 / done"
`)
	return b.String(), nil
}

// ProbeScript reports host facts for compatibility checks. It runs without
// root and only reads.
func ProbeScript() string {
	hosts := strings.Join(AllSources(), " ")
	return `LC_ALL=C; export LC_ALL
ID=""; ID_LIKE=""; VERSION_ID=""; PRETTY_NAME=""; [ -r /etc/os-release ] && . /etc/os-release
echo "os.id=$ID"; echo "os.like=$ID_LIKE"; echo "os.version=$VERSION_ID"; echo "os.pretty=$PRETTY_NAME"
echo "kernel=$(uname -r)"; echo "arch=$(uname -m)"
L=$(ldd --version 2>&1 | head -n1); case "$L" in *musl*) echo "libc=musl";; *) echo "libc=glibc"; echo "glibc=$(echo "$L" | grep -oE '[0-9]+\.[0-9]+$')";; esac
echo "cpus=$(nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo)"
awk '/^MemTotal/{printf "mem.total=%d\n", $2/1024} /^MemAvailable/{printf "mem.avail=%d\n", $2/1024}' /proc/meminfo
D=/opt; [ -d ` + AppsRoot + ` ] && D=` + AppsRoot + `; echo "disk.free=$(df -Pm "$D" 2>/dev/null | awk 'NR==2{print $4}')"
echo "load1=$(cut -d' ' -f1 /proc/loadavg)"
if [ -d /run/systemd/system ]; then echo systemd=1; else echo systemd=0; fi
for p in dnf yum apt-get apk zypper; do command -v $p >/dev/null 2>&1 && { echo "pm=$p"; break; }; done
echo "gcc=$(gcc -dumpversion 2>/dev/null)"
echo "gcc.toolsets=$(ls -d /opt/rh/devtoolset-*/enable /opt/rh/gcc-toolset-*/enable 2>/dev/null | grep -oE 'toolset-[0-9]+' | cut -d- -f2 | sort -n | tr '\n' ' ')"
echo "openssl=$(openssl version 2>/dev/null | awk '{print $2}')"
command -v java >/dev/null 2>&1 && echo "java.raw=$(java -version 2>&1 | head -n1)"
for d in ` + AppsRoot + `/jdk/*/; do [ -x "$d/bin/java" ] && echo "java.market=$(basename "$d")"; done 2>/dev/null
echo "uid=$(id -u)"; if sudo -n true >/dev/null 2>&1; then echo sudo=1; else echo sudo=0; fi
echo "ports=$( { ss -ltn 2>/dev/null || netstat -ltn 2>/dev/null; } | awk '{print $4}' | grep -oE '[0-9]+$' | sort -un | tr '\n' ' ')"
echo "tools=$(for t in curl wget tar xz bzip2 unzip make perl git systemctl; do command -v $t >/dev/null 2>&1 && printf '%s ' $t; done)"
command -v rpm >/dev/null 2>&1 && { v=$(rpm -q docker 2>/dev/null) && echo "docker.distro=$v"; }
echo "probe=` + itoa(ProbeVersion) + `"
echo "cgroup=$(stat -fc %T /sys/fs/cgroup 2>/dev/null)"
grep -qw avx /proc/cpuinfo 2>/dev/null && echo "cpu.avx=1" || echo "cpu.avx=0"
if command -v docker >/dev/null 2>&1; then echo "docker.version=$(docker --version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -n1)"
  # The Agent's sandbox hides its home directory; a Docker config directory
  # that cannot be read makes the CLI lose every plugin, so point it elsewhere.
  if DOCKER_CONFIG=/tmp/.sp-docker docker compose version >/dev/null 2>&1; then echo "compose.version=$(DOCKER_CONFIG=/tmp/.sp-docker docker compose version --short 2>/dev/null || DOCKER_CONFIG=/tmp/.sp-docker docker compose version | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -n1)"
  elif command -v docker-compose >/dev/null 2>&1; then echo "compose.version=$(docker-compose version --short 2>/dev/null)"; fi
  if systemctl is-active docker >/dev/null 2>&1 || [ -S /var/run/docker.sock ]; then echo docker.running=1; else echo docker.running=0; fi
fi
[ -x /usr/local/bin/k3s ] && echo "k3s=$(/usr/local/bin/k3s --version 2>/dev/null | head -n1 | awk '{print $3}')"
command -v getenforce >/dev/null 2>&1 && echo "selinux=$(getenforce 2>/dev/null)"
for f in ` + StateRoot + `/installed/*; do [ -f "$f" ] && echo "installed=$(basename "$f")"; done 2>/dev/null
sv() { v=$("$@" 2>&1 | grep -oE '[0-9]+\.[0-9]+(\.[0-9]+)?' | head -n1); [ -n "$v" ] && echo "$v"; }
for e in nodejs:node:-v python:python3:-V go:go:version php:php:-v ruby:ruby:-v rust:rustc:-V dotnet:dotnet:--version nginx:nginx:-v openresty:openresty:-v haproxy:haproxy:-v caddy:caddy:version mysql:mysqld:--version mariadb:mariadbd:--version postgresql:postgres:--version mongodb:mongod:--version redis:redis-server:-v memcached:memcached:-V jdk:java:-version; do
  a=${e%%:*}; r=${e#*:}; c=${r%%:*}; f=${r#*:}; P=$(command -v "$c" 2>/dev/null) || continue
  case "$(readlink -f "$P" 2>/dev/null)" in ` + AppsRoot + `/*) continue;; esac; v=$(sv "$P" "$f") && echo "system=$a@$v"
done
# Any HTTP answer counts (a mirror's front page may be 403 or 404); only
# no answer within 5 seconds does not (a blocked source never answers, and
# the whole check waited for it). wget stands in where curl is missing.
for h in ` + hosts + `; do ( if command -v curl >/dev/null 2>&1; then c=$(curl -s -o /dev/null --connect-timeout 4 -m 5 -w '%{http_code}' "https://$h/" 2>/dev/null)
  else c=000; wget -q -T 5 -t 1 --spider "https://$h/" >/dev/null 2>&1; case $? in 0|8) c=200;; esac; fi; echo "net.$h=${c:-000}" ) & done; wait
`
}

// ListScript prints every install record with its live service state.
func ListScript() string {
	return `for f in ` + StateRoot + `/installed/*; do [ -f "$f" ] || continue; echo "## $(basename "$f")"; cat "$f"
s=$(sed -n 's/^service=//p' "$f"); for u in $(echo "$s" | tr , ' '); do echo "status.$u=$(systemctl is-active "$u" 2>/dev/null)"; done
p=$(sed -n 's/^compose=//p' "$f"); [ -n "$p" ] && command -v docker >/dev/null 2>&1 && docker ps -a --filter "label=com.docker.compose.project=$p" --format '{{.Names}} {{.State}}' 2>/dev/null | while read -r n st; do [ "$st" = running ] && st=active; echo "status.$n=$st"; done
done 2>/dev/null; true
`
}

func jobDir(job string) string { return StateRoot + "/jobs/" + job }

// StatusScript returns the log from offset, the next offset and, once the
// job finished and the log is drained, its exit code.
func StatusScript(job string, offset int64) (string, error) {
	if !ValidJob(job) || offset < 0 {
		return "", ErrInvalidJob
	}
	j := jobDir(job)
	return fmt.Sprintf(`J=%s; O=%d
[ -f "$J/log" ] || { echo "@@NOJOB"; exit 0; }
DONE=""; [ -f "$J/exit" ] && DONE=$(cat "$J/exit")
T=$(mktemp 2>/dev/null || echo /tmp/sp-market-$$); tail -c +$((O + 1)) "$J/log" 2>/dev/null | head -c 65536 > "$T"; N=$(wc -c < "$T" | tr -d ' ')
echo "@@NEXT $((O + N))"
if [ -n "$DONE" ] && [ "$N" -lt 65536 ]; then echo "@@EXIT $DONE"; fi
echo "@@LOG"; cat "$T"; rm -f "$T"
`, quote(j), offset), nil
}

// CancelScript stops a running job (root).
func CancelScript(job string) (string, error) {
	if !ValidJob(job) {
		return "", ErrInvalidJob
	}
	return fmt.Sprintf(`J=%s
systemctl stop "sp-market-%s" >/dev/null 2>&1
pkill -f "$J/run.sh" >/dev/null 2>&1
[ -f "$J/exit" ] || { echo "@@ERROR 已取消 / cancelled" >> "$J/log"; echo 130 > "$J/exit"; }
echo cancelled
`, quote(jobDir(job)), job), nil
}

// LaunchCommand starts a job script detached from the caller (a systemd
// transient unit when available) so it survives the SSH session or the Agent
// broker. It must run as root.
func LaunchCommand(script, job string) (string, error) {
	if !ValidJob(job) {
		return "", ErrInvalidJob
	}
	j := jobDir(job)
	// Stack scripts are hundreds of KiB; gzip keeps the whole launch command
	// well under the 128 KiB a single exec argument may hold, also for Agents
	// that still pass it as "sh -c <command>".
	var packed bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if _, err := zw.Write([]byte(hostlimit.Wrap(script))); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	payload := base64.StdEncoding.EncodeToString(packed.Bytes())
	return fmt.Sprintf(`umask 022; J=%s
command -v gzip >/dev/null 2>&1 || { echo "gzip is required to start software market jobs; install the gzip package"; exit 1; }
mkdir -p "$J" || { echo "cannot create the job directory $J"; exit 1; }; chmod 755 %s %s/jobs "$J"
find %s/jobs -mindepth 1 -maxdepth 1 -type d -mtime +30 -exec rm -rf {} + 2>/dev/null
printf '%%s' '%s' | base64 -d | gzip -dc > "$J/run.sh" || { echo "cannot write job script $J/run.sh"; exit 1; }
: > "$J/log"; chmod 644 "$J/log"; rm -f "$J/exit"
RUN="cd /; sh $J/run.sh >> $J/log 2>&1; echo \$? > $J/exit.tmp; mv $J/exit.tmp $J/exit"
if [ -d /run/systemd/system ] && command -v systemd-run >/dev/null 2>&1 && systemd-run --unit="sp-market-%s" --description="Server Panel market job" /bin/sh -c "$RUN" >/dev/null 2>&1; then echo "@@STARTED systemd"; exit 0; fi
nohup setsid /bin/sh -c "$RUN" >/dev/null 2>&1 &
echo "@@STARTED background"
`, quote(j), StateRoot, StateRoot, StateRoot, payload, job), nil
}
