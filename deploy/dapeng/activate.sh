#!/usr/bin/env bash
# activate.sh - 在服务器上（root，大鹏 CI/CD 平台用 sudo 执行）让面板运行
# 本目录里的版本。由 .dapeng.yml 调用，平台把产物解压到
# <部署目录>/releases/<平台版本>/，本脚本在 dapeng-pkg/ 下：
#
#   activate.sh check   （install）只校验发布包，失败时平台不切换版本
#   activate.sh         （restart）安装或切回这个版本，并确认面板在运行它
#
# 安装用发布包自带的 deploy/upgrade.sh：先备份数据库，升级后健康检查，失败
# 自动回滚。平台回滚（自动或手动）时会对旧版本再执行一次本脚本：
#   * 面板已经在运行这个版本：只检查健康；
#   * 这个版本是面板上一次升级前的版本：用面板自己的 deploy/rollback.sh 切回
#     （不恢复数据库）；
#   * 其他情况：用这个版本的发布包再跑一次 upgrade.sh。
#
# 环境变量：PANEL_HEALTH_URL（默认 http://127.0.0.1:3000/health，只能是本机地址）
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BASE=${PANEL_BASE:-/opt/server-panel}
WORK_ROOT=${DAPENG_PANEL_WORK:-/var/lib/dapeng-panel-deploy}
HEALTH_URL=${PANEL_HEALTH_URL:-http://127.0.0.1:3000/health}
HEALTH_ATTEMPTS=${PANEL_HEALTH_ATTEMPTS:-30}
HEALTH_INTERVAL=${PANEL_HEALTH_INTERVAL:-2}
MODE=${1:-activate}

die() { echo "activate.sh: $*" >&2; exit 1; }

case "$MODE" in check|activate) ;; *) die "用法：activate.sh [check]" ;; esac
[[ $HEALTH_URL =~ ^http://(127\.0\.0\.1|localhost|\[::1\]):[0-9]+/health$ ]] || die "PANEL_HEALTH_URL 只能是本机地址 http://127.0.0.1:<端口>/health（只有本机请求能看到版本号）"
READY_URL="${HEALTH_URL%/health}/ready"
export HEALTH_URL READY_URL

VERSION=$(tr -d ' \r\n' < "$HERE/VERSION")
[[ $VERSION =~ ^v[0-9]+\.[0-9]+\.[0-9]+-[0-9a-f]{8}-r[0-9]+$ ]] || die "版本号不对：$VERSION"
PACKAGE="$HERE/package.tar.gz"
SHA256=$(tr -d ' \r\n' < "$HERE/package.sha256")
[[ $SHA256 =~ ^[0-9a-f]{64}$ ]] || die "package.sha256 内容不对"

verify_package() { # file
  local actual
  actual=$(sha256sum "$1" | awk '{print $1}')
  [ "$actual" = "$SHA256" ] || die "发布包校验失败：$actual，应为 $SHA256"
  # 发布包是平铺的：不允许软链接、硬链接、设备文件、绝对路径和 ..
  if tar -tzvf "$1" | awk '{print substr($1,1,1)}' | grep -q '[lhcbp]'; then
    die "发布包里有链接或特殊文件"
  fi
  if tar -tzf "$1" | grep -Eq '(^/|(^|/)\.\.(/|$))'; then
    die "发布包里有绝对路径或 .."
  fi
}

if [ "$MODE" = check ]; then
  if [ ! -f "$PACKAGE" ] || [ -L "$PACKAGE" ]; then die "找不到发布包 $PACKAGE"; fi
  verify_package "$PACKAGE"
  echo "发布包 $VERSION 校验通过"
  exit 0
fi

[ "$(id -u)" -eq 0 ] || die "需要 root：在平台的环境设置里勾选「用 sudo 执行部署脚本」，部署账号要有免密 sudo"
[ -d "$BASE" ] || die "$BASE 不存在：这台服务器还没有安装面板，先按面板的安装文档装好"

current_version() { basename "$(readlink -f "$BASE/current" 2>/dev/null || echo none)"; }
health_field() { sed -n "s/.*\"$1\":\"\\([^\"]*\\)\".*/\\1/p" | head -n 1; }
verify_running() {
  local body version="" commit i
  for i in $(seq 1 "$HEALTH_ATTEMPTS"); do
    body=$(curl -fsS --noproxy '*' --max-time 5 "$HEALTH_URL" 2>/dev/null || true)
    version=$(printf '%s' "$body" | health_field version)
    if [ "$version" = "$VERSION" ]; then
      commit=$(printf '%s' "$body" | health_field commit)
      echo "健康检查通过：$HEALTH_URL 报告 $version（提交 ${commit:0:12}）"
      return 0
    fi
    [ "$i" -lt "$HEALTH_ATTEMPTS" ] && sleep "$HEALTH_INTERVAL"
  done
  echo "健康检查失败：$HEALTH_URL 报告版本 '${version:-无响应}'，应为 $VERSION" >&2
  return 1
}

install -d -m 700 "$WORK_ROOT"
exec 8>"$WORK_ROOT/.lock"
flock -n 8 || die "这台服务器上有另一个面板部署在进行"

FROM=$(current_version)
echo "== 面板当前版本 $FROM，目标版本 $VERSION"

if [ "$FROM" = "$VERSION" ]; then
  echo "面板已经是 $VERSION，只检查健康"
  verify_running
  exit 0
fi

# 平台回滚到面板上一次升级前的版本：用面板自己的 rollback.sh（不恢复数据库）。
latest_backup=""
for dir in "$BASE"/backup/*; do # 名字是 YYYYMMDD-HHMMSS，按字母序就是时间顺序
  name=$(basename "$dir")
  [[ $name =~ ^[0-9]{8}-[0-9]{6}$ ]] && [ -d "$dir" ] && latest_backup=$name
done
previous=""
if [ -n "$latest_backup" ] && [ -f "$BASE/backup/$latest_backup/previous-release" ]; then
  previous=$(basename "$(cat "$BASE/backup/$latest_backup/previous-release")")
fi
if [ "$previous" = "$VERSION" ] && [ -f "$BASE/current/deploy/rollback.sh" ]; then
  echo "== $VERSION 是面板上一个版本，用 deploy/rollback.sh 切回（不恢复数据库，备份 $latest_backup）"
  RESTORE_DB=0 BACKUP="$latest_backup" bash "$BASE/current/deploy/rollback.sh"
  [ "$(current_version)" = "$VERSION" ] || die "rollback.sh 结束后面板是 $(current_version)，不是 $VERSION"
  verify_running
  exit 0
fi

WORK=$(mktemp -d "$WORK_ROOT/$VERSION.XXXXXX")
trap 'rm -rf -- "$WORK"' EXIT
chmod 700 "$WORK"
mkdir "$WORK/release"
# 复制到只有 root 能写的目录后再校验，校验过的就是要安装的。
cat -- "$PACKAGE" > "$WORK/package.tar.gz"
verify_package "$WORK/package.tar.gz"
tar -xzf "$WORK/package.tar.gz" -C "$WORK/release" --no-same-owner
[ -f "$WORK/release/deploy/upgrade.sh" ] || die "发布包里没有 deploy/upgrade.sh"
manifest_version=$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' "$WORK/release/release-manifest.json" 2>/dev/null | head -n 1)
[ "$manifest_version" = "$VERSION" ] || die "发布清单里的版本是 '$manifest_version'，应为 $VERSION"

# 构建机没有签名密钥时发布包里没有 Windows 客户端，沿用当前版本的客户端。
if [ ! -f "$WORK/release/desktop/ServerPanel.exe" ] && [ -f "$BASE/current/desktop/ServerPanel.exe" ] && [ -f "$BASE/current/desktop/update.json" ]; then
  echo "发布包里没有 Windows 客户端，沿用 $FROM 的客户端"
  cp -a "$BASE/current/desktop" "$WORK/release/desktop"
fi

echo "== 运行发布包里的 deploy/upgrade.sh"
set +e
(cd "$WORK/release" && RELEASE="$VERSION" RUNTIME_VERSION="$VERSION" bash deploy/upgrade.sh)
status=$?
set -e
NOW=$(current_version)
[ "$status" -eq 0 ] || die "upgrade.sh 失败（退出码 $status），面板现在是 $NOW（upgrade.sh 健康检查失败时会自己回滚）"
[ "$NOW" = "$VERSION" ] || die "upgrade.sh 结束后面板是 $NOW，不是 $VERSION"
verify_running
echo "== 面板已升级到 $VERSION（之前 $FROM）"
