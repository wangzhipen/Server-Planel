#!/usr/bin/env bash
# release-version.sh - print the release identity of the checked-out commit
# as "version=..." and "product=..." lines (for $GITHUB_OUTPUT). The CI
# package job and the Deploy workflow both use it, so the package CI builds
# carries the name the deploy looks for.
#
# version is v<x.y.z>-<commit>-r<N>, the form the panel and its Agents expect
# (docs/versioning.md): x.y.z is the product version in the VERSION file
# without its prerelease part; N is the newest release number in
# internal/changelog/changelog.json.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
product=$(tr -d ' \r\n' < VERSION)
core=${product%%+*}
core=${core%%-*}
echo "$core" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "::error::VERSION holds '$product', not a semantic version" >&2; exit 1; }
number=$(python3 -c 'import json; print(max(int(e["release"]) for e in json.load(open("internal/changelog/changelog.json"))))')
version="v${core}-$(git rev-parse --short=8 HEAD)-r${number}"
echo "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+-[0-9a-f]{7,40}-r[0-9]+$' || { echo "::error::bad release version $version" >&2; exit 1; }
echo "version=$version"
echo "product=$product"
