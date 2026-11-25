#!/usr/bin/env bash
# 大鹏 CI/CD（Dapeng-CiCD）的构建步骤，由 .dapeng.yml 调用。
#
# 算出发布版本号 v<x.y.z>-<提交号前 8 位>-r<N>，用 deploy/build-release.sh
# 构建发布包，再把部署要用的文件放进 dapeng-pkg/（平台把这个目录作为产物
# 上传到服务器）：
#
#   dapeng-pkg/package.tar.gz         build-release.sh 生成的发布包
#   dapeng-pkg/package.sha256         发布包的 SHA-256
#   dapeng-pkg/VERSION                版本号
#   dapeng-pkg/release-manifest.json  发布清单
#   dapeng-pkg/activate.sh            在服务器上安装这个版本的脚本
#
#   x.y.z  VERSION 文件去掉预发布部分（1.0.0-rc.1 -> 1.0.0）
#   N      环境变量 BUILD_NUMBER；没有时取 internal/changelog/changelog.json
#          里最大的 release 编号（rN 的更新说明在构建 rN 之前写好）
set -euo pipefail

die() { echo "build.sh: $*" >&2; exit 1; }

cd "$(git rev-parse --show-toplevel)"

product=$(tr -d ' \r\n' < VERSION)
core=${product%%-*}
core=${core%%+*}
[[ $core =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "VERSION '$product' 不是 x.y.z[-pre] 格式"

commit=${DAPENG_COMMIT:-$(git rev-parse HEAD)}
[[ $commit =~ ^[0-9a-f]{40}$ ]] || die "提交号 '$commit' 不是 40 位"
[ "$(git rev-parse HEAD)" = "$commit" ] || die "工作区不在提交 $commit 上"

build=${BUILD_NUMBER:-}
build=${build#r}
if [ -z "$build" ]; then
  build=$(python3 -I - internal/changelog/changelog.json <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as handle:
    entries = json.load(handle)
numbers = [e.get("release") for e in entries if isinstance(e, dict) and isinstance(e.get("release"), int)]
print(max(numbers) if numbers else "")
PY
)
fi
[[ $build =~ ^[1-9][0-9]{0,6}$ ]] || die "构建编号 '$build' 不是正整数"

version="v${core}-${commit:0:8}-r${build}"
echo "== 版本 $version（提交 $commit）"

rm -rf dapeng-pkg "build/release-$version" "build/release-source-$version"
mkdir -p dapeng-pkg
VERSION="$version" COMMIT="$commit" OUT="build/release-$version" SOURCE_DIR="build/release-source-$version" \
  PACKAGE="dapeng-pkg/package.tar.gz" bash deploy/build-release.sh

printf '%s\n' "$version" > dapeng-pkg/VERSION
sha256sum dapeng-pkg/package.tar.gz | awk '{print $1}' > dapeng-pkg/package.sha256
cp "build/release-$version/release-manifest.json" dapeng-pkg/release-manifest.json
install -m 755 deploy/dapeng/activate.sh dapeng-pkg/activate.sh
if [ ! -f "build/release-$version/desktop/ServerPanel.exe" ]; then
  echo "发布包里没有 Windows 客户端（构建机没有签名密钥）；部署时沿用服务器上现有的客户端"
fi
echo "== 发布包 $(du -h dapeng-pkg/package.tar.gz | awk '{print $1}')，sha256 $(cat dapeng-pkg/package.sha256)"
