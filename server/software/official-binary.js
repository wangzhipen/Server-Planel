'use strict';

const path = require('path').posix;

const SYSTEM_VERSIONS = {
  nodejs: '24',
  java: '21',
  tomcat: '10.1',
  docker: '28',
};

function shellQuote(value) {
  return "'" + String(value).replace(/'/g, "'\"'\"'") + "'";
}

function requestedVersion(request) {
  return request.version === 'system' ? SYSTEM_VERSIONS[request.softwareId] : request.version;
}

function linuxArch(platform) {
  return platform.arch === 'amd64' ? 'x64' : platform.arch === 'arm64' ? 'arm64' : null;
}

function fetchHelpers() {
  return [
    'fetch_url() {',
    '  if command -v curl >/dev/null 2>&1; then curl --fail --silent --show-error --location --retry 2 --connect-timeout 8 --max-time 180 "$1" -o "$2";',
    '  elif command -v wget >/dev/null 2>&1; then wget --quiet --timeout=20 --tries=3 -O "$2" "$1";',
    '  else printf "%s\\n" "缺少 curl 或 wget，无法下载官方二进制包" >&2; return 44; fi',
    '}',
    'fetch_text() { fetch_url "$1" "$2"; }',
    'probe_url() {',
    '  if command -v curl >/dev/null 2>&1; then curl --fail --silent --show-error --location --head --retry 2 --connect-timeout 8 --max-time 20 "$1" >/dev/null;',
    '  elif command -v wget >/dev/null 2>&1; then wget --quiet --spider --timeout=20 --tries=3 "$1";',
    '  else printf "%s\\n" "缺少 curl 或 wget，无法探测官方二进制包" >&2; return 44; fi',
    '}',
  ].join('\n');
}

function nonAlpine(platform) {
  const os = String(platform?.os || '').toLowerCase();
  const family = String(platform?.family || '').toLowerCase();
  return os && family && os !== 'unknown' && family !== 'unknown' && os !== 'alpine' && family !== 'alpine' && ['amd64', 'arm64'].includes(platform?.arch);
}

function nodeDescriptor(request, platform) {
  if (!nonAlpine(platform)) return null;
  const version = requestedVersion(request);
  if (!/^\d+$/.test(String(version))) return null;
  const arch = linuxArch(platform);
  const base = 'https://nodejs.org/dist/latest-v' + version + '.x';
  const workspace = path.join(request.targetDir, request.softwareId, request.version);
  const packages = path.join(workspace, 'packages');
  const sums = path.join(packages, 'SHASUMS256.txt');
  const archive = path.join(packages, 'node-v' + version + '.tar.xz');
  const probe = [
    'set -eu',
    fetchHelpers(),
    'install -d -m 0755 ' + shellQuote(packages),
    'fetch_text ' + shellQuote(base + '/SHASUMS256.txt') + ' ' + shellQuote(sums),
    'grep -Eq ' + shellQuote('linux-' + arch + '\\.tar\\.xz[[:space:]]*$') + ' ' + shellQuote(sums),
    'command -v sha256sum >/dev/null 2>&1',
    'printf "%s\\n" OFFICIAL_READY',
  ].join('\n');
  const install = [
    fetchHelpers(),
    'install -d -m 0755 ' + shellQuote(packages) + ' ' + shellQuote(path.join(workspace, 'unpack')) + ' ' + shellQuote(path.join(workspace, 'runtime')),
    'NODE_BASE=' + shellQuote(base),
    'NODE_SUMS=' + shellQuote(sums),
    'NODE_ARCH=' + shellQuote(arch),
    "NODE_FILE=$(grep -E \"linux-${NODE_ARCH}\\\\.tar\\\\.xz[[:space:]]*$\" \"$NODE_SUMS\" | awk '{print $2; exit}')",
    'if [ -z "$NODE_FILE" ]; then printf "%s\\n" "nodejs.org 没有当前架构的二进制包" >&2; exit 45; fi',
    'NODE_ARCHIVE=' + shellQuote(archive),
    'fetch_url "$NODE_BASE/$NODE_FILE" "$NODE_ARCHIVE"',
    "NODE_HASH=$(awk -v file=\"$NODE_FILE\" '$2 == file {print $1; exit}' \"$NODE_SUMS\")",
    'test -n "$NODE_HASH"',
    'printf "%s  %s\\n" "$NODE_HASH" "$NODE_ARCHIVE" | sha256sum -c -',
    'tar -xJf "$NODE_ARCHIVE" -C ' + shellQuote(path.join(workspace, 'unpack')),
    'NODE_ROOT=$(find ' + shellQuote(path.join(workspace, 'unpack')) + ' -mindepth 1 -maxdepth 1 -type d | head -1)',
    'test -n "$NODE_ROOT"',
    'cp -a "$NODE_ROOT"/. ' + shellQuote(path.join(workspace, 'runtime')) + '/',
    shellQuote(path.join(workspace, 'runtime', 'bin', 'node')) + ' --version',
  ].join('\n');
  return {
    packageName: 'nodejs.org Node.js ' + version + ' 官方二进制',
    sourceLabel: 'nodejs.org 官方二进制',
    probe,
    install,
    verify: shellQuote(path.join(workspace, 'runtime', 'bin', 'node')) + ' --version',
    runtimePath: path.join(workspace, 'runtime'),
  };
}

function javaDescriptor(request, platform) {
  if (!nonAlpine(platform)) return null;
  const version = requestedVersion(request);
  if (!/^\d+$/.test(String(version))) return null;
  const arch = platform.arch === 'amd64' ? 'x64' : 'aarch64';
  const url = 'https://api.adoptium.net/v3/binary/latest/' + version + '/ga/linux/' + arch + '/jdk/hotspot/normal/eclipse';
  const workspace = path.join(request.targetDir, request.softwareId, request.version);
  const packages = path.join(workspace, 'packages');
  const archive = path.join(packages, 'temurin-' + version + '.tar.gz');
  const probe = [
    'set -eu',
    fetchHelpers(),
    'install -d -m 0755 ' + shellQuote(packages),
    'probe_url ' + shellQuote(url),
    'printf "%s\\n" OFFICIAL_READY',
  ].join('\n');
  const install = [
    fetchHelpers(),
    'install -d -m 0755 ' + shellQuote(packages) + ' ' + shellQuote(path.join(workspace, 'unpack')) + ' ' + shellQuote(path.join(workspace, 'runtime')),
    'fetch_url ' + shellQuote(url) + ' ' + shellQuote(archive),
    'tar -xzf ' + shellQuote(archive) + ' -C ' + shellQuote(path.join(workspace, 'unpack')),
    'JAVA_ROOT=$(find ' + shellQuote(path.join(workspace, 'unpack')) + ' -mindepth 1 -maxdepth 1 -type d | head -1)',
    'test -n "$JAVA_ROOT"',
    'cp -a "$JAVA_ROOT"/. ' + shellQuote(path.join(workspace, 'runtime')) + '/',
    shellQuote(path.join(workspace, 'runtime', 'bin', 'java')) + ' -version',
  ].join('\n');
  return {
    packageName: 'Eclipse Adoptium Temurin ' + version + ' 官方二进制',
    sourceLabel: 'Eclipse Adoptium 官方二进制',
    probe,
    install,
    verify: shellQuote(path.join(workspace, 'runtime', 'bin', 'java')) + ' -version',
    runtimePath: path.join(workspace, 'runtime'),
  };
}

function tomcatDescriptor(request, platform) {
  if (!nonAlpine(platform)) return null;
  const version = requestedVersion(request);
  if (!/^\d+\.\d+$/.test(String(version))) return null;
  const pattern = 'v' + version.replace('.', '\\.') + '\\.[0-9]+/';
  const major = version.split('.')[0];
  const base = 'https://dlcdn.apache.org/tomcat/tomcat-' + major;
  const workspace = path.join(request.targetDir, request.softwareId, request.version);
  const packages = path.join(workspace, 'packages');
  const index = path.join(packages, 'tomcat-index.html');
  const archive = path.join(packages, 'apache-tomcat-' + version + '.tar.gz');
  const shared = [
    'set -eu',
    fetchHelpers(),
    'install -d -m 0755 ' + shellQuote(packages),
    'fetch_text ' + shellQuote(base + '/') + ' ' + shellQuote(index),
    'TOMCAT_VERSION=$(grep -oE ' + shellQuote(pattern) + ' ' + shellQuote(index) + ' | tr -d "/" | sort -V | tail -1)',
    'if [ -z "$TOMCAT_VERSION" ]; then printf "%s\\n" "Apache Tomcat 官方仓库没有匹配版本" >&2; exit 45; fi',
    'TOMCAT_FILE="apache-tomcat-\${TOMCAT_VERSION#v}.tar.gz"',
  ];
  const probe = shared.concat(['printf "%s\\n" OFFICIAL_READY']).join('\n');
  const install = shared.concat([
    'install -d -m 0755 ' + shellQuote(path.join(workspace, 'unpack')) + ' ' + shellQuote(path.join(workspace, 'runtime')),
    'fetch_url "' + base + '/bin/$TOMCAT_FILE" ' + shellQuote(archive),
    'tar -xzf ' + shellQuote(archive) + ' -C ' + shellQuote(path.join(workspace, 'unpack')),
    'TOMCAT_ROOT=$(find ' + shellQuote(path.join(workspace, 'unpack')) + ' -mindepth 1 -maxdepth 1 -type d | head -1)',
    'test -n "$TOMCAT_ROOT"',
    'cp -a "$TOMCAT_ROOT"/. ' + shellQuote(path.join(workspace, 'runtime')) + '/',
    'test -x ' + shellQuote(path.join(workspace, 'runtime', 'bin', 'version.sh')),
  ]).join('\n');
  return {
    packageName: 'Apache Tomcat ' + version + ' 官方二进制',
    sourceLabel: 'Apache 官方二进制',
    probe,
    install,
    verify: 'test -x ' + shellQuote(path.join(workspace, 'runtime', 'bin', 'version.sh')),
    runtimePath: path.join(workspace, 'runtime'),
  };
}

function dockerDescriptor(request, platform) {
  if (!nonAlpine(platform)) return null;
  const version = requestedVersion(request);
  if (!/^\d+$/.test(String(version))) return null;
  const arch = platform.arch === 'amd64' ? 'x86_64' : 'aarch64';
  const base = 'https://download.docker.com/linux/static/stable/' + arch;
  const workspace = path.join(request.targetDir, request.softwareId, request.version);
  const packages = path.join(workspace, 'packages');
  const index = path.join(packages, 'docker-index.html');
  const archive = path.join(packages, 'docker-' + version + '.tgz');
  const shared = [
    'set -eu',
    fetchHelpers(),
    'install -d -m 0755 ' + shellQuote(packages),
    'fetch_text ' + shellQuote(base + '/') + ' ' + shellQuote(index),
    'DOCKER_FILE=$(grep -oE ' + shellQuote('docker-' + version + '\\.[0-9]+\\.[0-9]+\\.tgz') + ' ' + shellQuote(index) + ' | sort -V | tail -1)',
    'if [ -z "$DOCKER_FILE" ]; then printf "%s\\n" "Docker 官方仓库没有匹配版本" >&2; exit 45; fi',
  ];
  const probe = shared.concat(['printf "%s\\n" OFFICIAL_READY']).join('\n');
  const install = shared.concat([
    'install -d -m 0755 ' + shellQuote(path.join(workspace, 'unpack')) + ' ' + shellQuote(path.join(workspace, 'runtime')),
    'fetch_url "' + base + '/$DOCKER_FILE" ' + shellQuote(archive),
    'tar -xzf ' + shellQuote(archive) + ' -C ' + shellQuote(path.join(workspace, 'unpack')),
    'DOCKER_ROOT=$(find ' + shellQuote(path.join(workspace, 'unpack')) + ' -mindepth 1 -maxdepth 1 -type d | head -1)',
    'test -n "$DOCKER_ROOT"',
    'cp -a "$DOCKER_ROOT"/. ' + shellQuote(path.join(workspace, 'runtime')) + '/',
    'test -x ' + shellQuote(path.join(workspace, 'runtime', 'docker')),
    'test -x ' + shellQuote(path.join(workspace, 'runtime', 'dockerd')),
    'chmod 0755 ' + shellQuote(path.join(workspace, 'runtime', 'docker')) + ' ' + shellQuote(path.join(workspace, 'runtime', 'dockerd')),
    shellQuote(path.join(workspace, 'runtime', 'docker')) + ' --version',
    shellQuote(path.join(workspace, 'runtime', 'dockerd')) + ' --version',
  ]).join('\n');
  return {
    packageName: 'Docker ' + version + ' 官方静态二进制',
    sourceLabel: 'Docker 官方静态二进制',
    probe,
    install,
    verify: shellQuote(path.join(workspace, 'runtime', 'docker')) + ' --version && ' + shellQuote(path.join(workspace, 'runtime', 'dockerd')) + ' --version',
    runtimePath: path.join(workspace, 'runtime'),
  };
}

const BUILDERS = { nodejs: nodeDescriptor, java: javaDescriptor, tomcat: tomcatDescriptor, docker: dockerDescriptor };

function getOfficialBinaryFallback(request, platform) {
  const builder = BUILDERS[request?.softwareId];
  return builder ? builder(request, platform) : null;
}

function officialBinaryMarkerCommand(workspace) {
  return 'test -f ' + shellQuote(path.join(workspace, 'install-info.txt')) + ' && grep -q "^source=official-binary$" ' + shellQuote(path.join(workspace, 'install-info.txt'));
}

function officialBinaryProbeCommand(request, platform) {
  const descriptor = getOfficialBinaryFallback(request, platform);
  return descriptor ? descriptor.probe : null;
}

module.exports = { getOfficialBinaryFallback, officialBinaryMarkerCommand, officialBinaryProbeCommand, requestedVersion };
