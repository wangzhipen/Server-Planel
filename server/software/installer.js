'use strict';

const path = require('path').posix;
const { getSoftware } = require('./catalog');
const { getOfficialBinaryFallback, officialBinaryMarkerCommand } = require('./official-binary');
const { normalizeTargetDir } = require('./validation');

const PACKAGE_NAMES = {
  apt: {
    apache: 'apache2',
    php: request => request.version === 'system' ? 'php-fpm' : `php${request.version}-fpm`,
    java: request => request.version === 'system' ? 'default-jdk' : `openjdk-${request.version}-jdk`,
    python: request => request.version === 'system' ? 'python3' : `python${request.version}`,
    nodejs: 'nodejs', nginx: 'nginx', tomcat: request => request.version === 'system' ? 'tomcat10' : `tomcat${request.version.split('.')[0]}`,
    mysql: 'mysql-server', postgresql: request => request.version === 'system' ? 'postgresql' : `postgresql-${request.version.split('.')[0]}`,
    mongodb: 'mongodb-org', redis: 'redis-server', memcached: 'memcached',
    rabbitmq: 'rabbitmq-server', kafka: 'kafka', zookeeper: 'zookeeperd',
    elasticsearch: 'elasticsearch', docker: 'docker.io',
  },
  dnf: {
    apache: 'httpd',
    php: 'php', java: request => request.version === 'system' ? 'java-latest-openjdk-devel' : request.version === '8' ? 'java-1.8.0-openjdk-devel' : `java-${request.version}-openjdk-devel`,
    python: request => request.version === 'system' ? 'python3' : `python${request.version}`, nodejs: 'nodejs', nginx: 'nginx', tomcat: 'tomcat',
    mysql: 'mysql-server', postgresql: 'postgresql-server', mongodb: 'mongodb-org', redis: 'redis',
    memcached: 'memcached', rabbitmq: 'rabbitmq-server', kafka: 'kafka', zookeeper: 'zookeeper',
    elasticsearch: 'elasticsearch', docker: 'docker',
  },
  yum: {},
  zypper: {
    apache: 'apache2',
    php: 'php8', java: request => request.version === 'system' ? 'java-openjdk' : `java-${request.version}-openjdk-devel`, python: 'python3', nodejs: 'nodejs',
    nginx: 'nginx', tomcat: 'tomcat', mysql: 'mysql', postgresql: 'postgresql-server', mongodb: 'mongodb',
    redis: 'redis', memcached: 'memcached', rabbitmq: 'rabbitmq-server', kafka: 'kafka', zookeeper: 'zookeeper',
    elasticsearch: 'elasticsearch', docker: 'docker',
  },
  apk: {
    apache: 'apache2',
    php: 'php83-fpm', java: request => request.version === 'system' ? 'openjdk21' : `openjdk${request.version}`, python: 'python3', nodejs: 'nodejs', nginx: 'nginx',
    tomcat: 'tomcat10', mysql: 'mysql', postgresql: 'postgresql', mongodb: 'mongodb', redis: 'redis',
    memcached: 'memcached', rabbitmq: 'rabbitmq-server', kafka: 'kafka', zookeeper: 'zookeeper',
    elasticsearch: 'elasticsearch', docker: 'docker',
  },
  pacman: {
    apache: 'apache',
    php: 'php', java: request => request.version === 'system' ? 'jdk-openjdk' : `jdk${request.version}-openjdk`, python: 'python', nodejs: 'nodejs', nginx: 'nginx',
    tomcat: 'tomcat10', mysql: 'mysql', postgresql: 'postgresql', mongodb: 'mongodb', redis: 'redis',
    memcached: 'memcached', rabbitmq: 'rabbitmq', kafka: 'kafka', zookeeper: 'zookeeper',
    elasticsearch: 'elasticsearch', docker: 'docker',
  },
};
PACKAGE_NAMES.yum = PACKAGE_NAMES.dnf;

const SERVICE_NAMES = {
  apache: { apt: 'apache2', dnf: 'httpd', yum: 'httpd', zypper: 'apache2', apk: 'apache2', pacman: 'httpd' },
  php: (request, packageManager) => packageManager === 'apt' ? request.version === 'system' ? 'php-fpm' : `php${request.version}-fpm` : packageManager === 'apk' ? 'php-fpm83' : 'php-fpm',
  nginx: 'nginx',
  tomcat: (request, packageManager) => ['apt', 'apk', 'pacman'].includes(packageManager) ? `tomcat${request.version === 'system' ? '10' : request.version.split('.')[0]}` : 'tomcat',
  mysql: { apt: 'mysql', dnf: 'mysqld', yum: 'mysqld', zypper: 'mysql', apk: 'mariadb', pacman: 'mysqld' },
  postgresql: 'postgresql', mongodb: 'mongod', redis: { apt: 'redis-server', dnf: 'redis', yum: 'redis', zypper: 'redis', apk: 'redis', pacman: 'redis' },
  memcached: 'memcached', rabbitmq: 'rabbitmq-server', kafka: 'kafka', zookeeper: 'zookeeper', elasticsearch: 'elasticsearch', docker: 'docker',
};

function validateInstallRequest(input = {}) {
  const software = getSoftware(String(input.softwareId || ''));
  if (!software) throw new Error('不支持的软件');
  const version = String(input.version || '');
  if (!software.versions.includes(version)) throw new Error('不支持的版本');
  const rawTargetDir = String(input.targetDir || '').trim();
  if (!rawTargetDir.startsWith('/')) throw new Error('安装目录必须是 Linux 绝对路径');
  const targetDir = normalizeTargetDir(rawTargetDir);
  return { softwareId: software.id, version, targetDir };
}

function parseKeyValues(output) {
  const values = {};
  for (const line of String(output || '').split(/\r?\n/)) {
    const match = line.match(/^([A-Z_]+)=(.*)$/);
    if (match) values[match[1]] = match[2].replace(/^['"]|['"]$/g, '');
  }
  return values;
}

function parsePlatformProbe(output) {
  const values = parseKeyValues(output);
  const arch = ({ x86_64: 'amd64', amd64: 'amd64', aarch64: 'arm64', arm64: 'arm64' })[values.__ARCH__] || values.__ARCH__ || 'unknown';
  return {
    os: (values.ID || 'unknown').toLowerCase(),
    version: values.VERSION_ID || 'unknown',
    family: (values.ID_LIKE || values.ID || 'unknown').toLowerCase(),
    arch,
    packageManager: values.__PKG__ || 'unknown',
    initSystem: values.__INIT__ || 'unknown',
  };
}

function shellQuote(value) {
  return `'${String(value).replace(/'/g, `'"'"'`)}'`;
}

function resolveValue(mapping, request, packageManager) {
  const value = mapping[request.softwareId];
  if (!value) return null;
  if (typeof value === 'function') return value(request, packageManager);
  if (typeof value === 'object') return value[packageManager] || null;
  return value;
}

function usesEnterpriseLinux7MariaDb(request, platform = {}) {
  if (request.softwareId !== 'mysql' || request.version !== 'system') return false;
  if (!['dnf', 'yum'].includes(platform.packageManager)) return false;
  const major = Number.parseInt(String(platform.version || '').split('.')[0], 10);
  const family = `${platform.os || ''} ${platform.family || ''}`.toLowerCase();
  return Number.isFinite(major) && major <= 7 && /(?:centos|rhel|redhat|fedora|oracle|amzn)/.test(family);
}

function resolvePlatformPackageName(request, platform) {
  if (usesEnterpriseLinux7MariaDb(request, platform)) return 'mariadb-server';
  return resolveValue(PACKAGE_NAMES[platform.packageManager], request, platform.packageManager);
}

function resolvePlatformServiceName(request, platform) {
  if (usesEnterpriseLinux7MariaDb(request, platform)) return 'mariadb';
  return resolveValue(SERVICE_NAMES, request, platform.packageManager);
}

function packageInstallCommand(packageManager, packageName, repositoryVersion, workspace) {
  const versionedPackage = repositoryVersion && packageManager !== 'pacman'
    ? `${packageName}${['apt', 'zypper', 'apk'].includes(packageManager) ? '=' : '-'}${repositoryVersion}`
    : packageName;
  const quotedPackage = shellQuote(versionedPackage);
  const cacheDir = path.join(workspace, 'packages');
  const quotedCacheDir = shellQuote(cacheDir);
  const createCacheDir = `install -d -m 0755 ${quotedCacheDir}`;
  switch (packageManager) {
    case 'apt': return `${createCacheDir} ${shellQuote(path.join(cacheDir, 'partial'))}\napt-get update\nDEBIAN_FRONTEND=noninteractive apt-get install -y -o Dir::Cache::archives=${quotedCacheDir} ${quotedPackage}`;
    case 'dnf': return `${createCacheDir}\ndnf --setopt=cachedir=${quotedCacheDir} --setopt=keepcache=True install -y ${quotedPackage}`;
    case 'yum': return `${createCacheDir}\nyum --setopt=cachedir=${quotedCacheDir} --setopt=keepcache=1 install -y ${quotedPackage}`;
    case 'zypper': return `${createCacheDir}\n: > ${shellQuote(path.join(cacheDir, '.keep_packages'))}\n: > ${shellQuote(path.join(cacheDir, '.no_auto_prune'))}\nzypper --pkg-cache-dir ${quotedCacheDir} --non-interactive refresh\nzypper --pkg-cache-dir ${quotedCacheDir} --non-interactive install ${quotedPackage}`;
    case 'apk': return `${createCacheDir}\nif apk add --help 2>&1 | grep -q -- '--cache-predownload'; then\n  apk add --cache-dir ${quotedCacheDir} --cache-predownload ${quotedPackage}\nelse\n  apk fetch --recursive --output ${quotedCacheDir} ${quotedPackage}\n  apk add --cache-dir ${quotedCacheDir} ${quotedPackage}\nfi`;
    case 'pacman': return `${createCacheDir}\npacman -Syu --noconfirm --cachedir ${quotedCacheDir} ${quotedPackage}`;
    default: throw new Error(`不支持的包管理器: ${packageManager}`);
  }
}

function canUseOfficialBinaryFallback(request, platform) {
  const supportedPackageManager = ['apt', 'dnf', 'yum', 'zypper', 'apk', 'pacman'].includes(platform?.packageManager);
  return (request?.softwareId === 'nginx'
    && request?.version === 'system'
    && ['dnf', 'yum'].includes(platform?.packageManager)
    && ['amd64', 'arm64'].includes(platform?.arch)) || (supportedPackageManager && Boolean(getOfficialBinaryFallback(request, platform)));
}

function nginxOfficialInstallCommand(packageManager, workspace, platform) {
  const cacheDir = path.join(workspace, 'packages');
  const repoFile = path.join(cacheDir, 'nginx-official.repo');
  const keyFile = path.join(cacheDir, 'nginx_signing.key');
  const arch = platform.arch === 'arm64' ? 'aarch64' : 'x86_64';
  const quotedCacheDir = shellQuote(cacheDir);
  const quotedRepoFile = shellQuote(repoFile);
  const quotedKeyFile = shellQuote(keyFile);
  const packageManagerCommand = packageManager === 'yum' ? 'yum' : 'dnf';
  return `install -d -m 0755 ${quotedCacheDir}
NGINX_REPO_URL=''
for NGINX_EL in 10 9 8 7; do
  NGINX_CANDIDATE="https://nginx.org/packages/rhel/$NGINX_EL/${arch}/"
  if command -v curl >/dev/null 2>&1 && curl --fail --silent --show-error --location --max-time 12 "$NGINX_CANDIDATE/repodata/repomd.xml" -o /dev/null; then NGINX_REPO_URL="$NGINX_CANDIDATE"; break; fi
  if command -v wget >/dev/null 2>&1 && wget -q --timeout=12 -O /dev/null "$NGINX_CANDIDATE/repodata/repomd.xml"; then NGINX_REPO_URL="$NGINX_CANDIDATE"; break; fi
done
if [ -z "$NGINX_REPO_URL" ]; then printf '%s\\n' 'nginx.org 官方二进制仓库不可访问' >&2; exit 43; fi
if command -v curl >/dev/null 2>&1; then curl --fail --silent --show-error --location --max-time 20 https://nginx.org/keys/nginx_signing.key -o ${quotedKeyFile}; elif command -v wget >/dev/null 2>&1; then wget -q --timeout=20 -O ${quotedKeyFile} https://nginx.org/keys/nginx_signing.key; else printf '%s\\n' '缺少 curl 或 wget，无法下载 nginx 官方签名密钥' >&2; exit 44; fi
rpm --import ${quotedKeyFile}
cat > ${quotedRepoFile} <<'PANEL_NGINX_REPO'
[nginx-official]
name=nginx official stable binary packages
baseurl=$NGINX_REPO_URL
enabled=1
gpgcheck=1
gpgkey=file://${keyFile}
module_hotfixes=true
PANEL_NGINX_REPO
${packageManagerCommand} --setopt=reposdir=${quotedCacheDir} --setopt=cachedir=${quotedCacheDir} --setopt=keepcache=True --disablerepo='*' --enablerepo=nginx-official install -y nginx`;
}

function nginxOfficialProbeCommand(platform) {
  const arch = platform?.arch === 'arm64' ? 'aarch64' : platform?.arch === 'amd64' ? 'x86_64' : null;
  if (!arch) return null;
  return [
    'set -eu',
    'for NGINX_EL in 10 9 8 7; do',
    `  NGINX_CANDIDATE="https://nginx.org/packages/rhel/$NGINX_EL/${arch}/repodata/repomd.xml"`,
    '  if command -v curl >/dev/null 2>&1 && curl --fail --silent --show-error --location --max-time 12 "$NGINX_CANDIDATE" -o /dev/null; then printf \'%s\\n\' OFFICIAL_READY; exit 0; fi',
    '  if command -v wget >/dev/null 2>&1 && wget -q --timeout=12 -O /dev/null "$NGINX_CANDIDATE"; then printf \'%s\\n\' OFFICIAL_READY; exit 0; fi',
    'done',
    "printf '%s\\n' 'nginx.org 官方签名仓库不可访问' >&2",
    'exit 43',
  ].join('\n');
}

function packageVerifyCommand(packageManager, packageName) {
  const quotedPackage = shellQuote(packageName);
  if (packageManager === 'apt') return `dpkg-query -W -f='Package: \${Package}\\nVersion: \${Version}\\n' ${quotedPackage}`;
  if (packageManager === 'apk') return `apk info -v ${quotedPackage}`;
  if (packageManager === 'pacman') return `pacman -Q ${quotedPackage}`;
  return `rpm -q ${quotedPackage}`;
}

function packageInstalledCommand(packageManager, packageName) {
  const quotedPackage = shellQuote(packageName);
  if (packageManager === 'apt') return `dpkg-query -W -f='\${Status}' ${quotedPackage} 2>/dev/null | grep -q 'install ok installed'`;
  if (packageManager === 'apk') return `apk info -e ${quotedPackage} >/dev/null 2>&1`;
  if (packageManager === 'pacman') return `pacman -Q ${quotedPackage} >/dev/null 2>&1`;
  return `rpm -q ${quotedPackage} >/dev/null 2>&1`;
}

function packageVersionCommand(packageManager, packageName) {
  const quotedPackage = shellQuote(packageName);
  if (packageManager === 'apt') return `dpkg-query -W -f='\${Version}' ${quotedPackage}`;
  if (packageManager === 'apk') return `apk info -v ${quotedPackage}`;
  if (packageManager === 'pacman') return `pacman -Q ${quotedPackage}`;
  return `rpm -q --qf '%{VERSION}-%{RELEASE}' ${quotedPackage}`;
}

function packageProbeCommand(packageManager, packageName) {
  const installedCheck = packageInstalledCommand(packageManager, packageName);
  const versionCommand = packageVersionCommand(packageManager, packageName);
  return `if ! ${installedCheck}; then printf '%s\\n' 'PACKAGE_NOT_INSTALLED' >&2; exit 30; fi\n${versionCommand}`;
}

function installedVersionMatches(requestedVersion, installedVersion) {
  if (requestedVersion === 'system') return true;
  const normalized = String(installedVersion || '').replace(/^\d+:/, '').replace(/^[^0-9]*/, '');
  if (requestedVersion === '8') return /^(?:8(?:[.\-]|$)|1\.8(?:[.\-]|$))/.test(normalized);
  return normalized.startsWith(requestedVersion);
}

function normalizeInstalledVersion(packageManager, packageName, output) {
  const raw = String(output || '').trim();
  if (packageManager === 'pacman') return raw.split(/\s+/).pop() || raw;
  if (packageManager === 'apk') return raw.replace(new RegExp(`^${String(packageName).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}-`), '');
  return raw;
}

function serviceStopCommand(serviceName, initSystem) {
  if (!serviceName || initSystem === 'unknown') return ':';
  const quotedService = shellQuote(serviceName);
  if (initSystem === 'systemd') {
    return `if systemctl cat ${quotedService} >/dev/null 2>&1; then\n  systemctl disable --now ${quotedService}\n  if systemctl is-active --quiet ${quotedService}; then printf '%s\\n' 'service is still active' >&2; exit 32; fi\nelse\n  printf '%s\\n' 'service unit not found; continuing'\nfi`;
  }
  if (initSystem === 'openrc') {
    return `if rc-service ${quotedService} status >/dev/null 2>&1; then rc-service ${quotedService} stop; fi\nrc-update del ${quotedService} default >/dev/null 2>&1 || true\nif rc-service ${quotedService} status >/dev/null 2>&1; then printf '%s\\n' 'service is still active' >&2; exit 32; fi`;
  }
  return ':';
}

function packageRemoveCommand(packageManager, packageName) {
  const quotedPackage = shellQuote(packageName);
  switch (packageManager) {
    case 'apt': return `DEBIAN_FRONTEND=noninteractive apt-get remove -y ${quotedPackage}`;
    case 'dnf': return `dnf remove -y ${quotedPackage}`;
    case 'yum': return `yum remove -y ${quotedPackage}`;
    case 'zypper': return `zypper --non-interactive remove -y ${quotedPackage}`;
    case 'apk': return `apk del ${quotedPackage}`;
    case 'pacman': return `pacman -R --noconfirm ${quotedPackage}`;
    default: throw new Error(`涓嶆敮鎸佺殑鍖呯鐞嗗櫒: ${packageManager}`);
  }
}

function buildInstallPlan(requestInput, platform, repositoryVersion = null, options = {}) {
  const request = validateInstallRequest(requestInput);
  if (!PACKAGE_NAMES[platform.packageManager]) throw new Error(`当前 Linux 包管理器暂不支持: ${platform.packageManager}`);
  if (!['amd64', 'arm64'].includes(platform.arch)) throw new Error(`当前 CPU 架构暂不支持: ${platform.arch}`);
  const source = options.source || 'native-package';
  const official = source === 'official-binary' ? getOfficialBinaryFallback(request, platform) : null;
  if (source === 'official-binary' && !official) throw new Error(`${request.softwareId} 当前系统没有可用的官方二进制回退源`);
  const packageName = official?.packageName || resolvePlatformPackageName(request, platform);
  if (!packageName) throw new Error(`${request.softwareId} 暂不支持 ${platform.packageManager} 二进制安装`);
  const workspace = path.join(request.targetDir, request.softwareId, request.version);
  const serviceName = official ? null : resolvePlatformServiceName(request, platform);
  const installCommand = source === 'nginx-official'
    ? nginxOfficialInstallCommand(platform.packageManager, workspace, platform)
    : source === 'official-binary'
      ? official.install
    : packageInstallCommand(platform.packageManager, packageName, repositoryVersion, workspace);
  const beforeServiceCommand = request.softwareId === 'postgresql' && ['dnf', 'yum'].includes(platform.packageManager)
    ? `\nif [ ! -s /var/lib/pgsql/data/PG_VERSION ]; then postgresql-setup initdb; fi`
    : request.softwareId === 'mysql' && platform.packageManager === 'apk' && platform.initSystem === 'openrc'
      ? `\nif [ ! -d /var/lib/mysql/mysql ]; then rc-service ${shellQuote('mariadb')} setup; fi`
      : '';
  const systemdServiceCommand = serviceName && platform.initSystem === 'systemd'
    ? `${beforeServiceCommand}\nprintf '%s\\n' '[4/5] 启用并启动服务 ${serviceName}'\nsystemctl enable --now ${shellQuote(serviceName)}\nsystemctl --no-pager --full status ${shellQuote(serviceName)} | head -30`
    : '';
  const serviceCommand = serviceName && platform.initSystem === 'openrc'
    ? `${beforeServiceCommand}\nprintf '%s\\n' '[4/5] 启用并启动服务 ${serviceName}'\nrc-update add ${shellQuote(serviceName)} default\nrc-service ${shellQuote(serviceName)} start\nrc-service ${shellQuote(serviceName)} status`
    : systemdServiceCommand;
  const verifyPackageCommand = official ? official.verify : packageVerifyCommand(platform.packageManager, packageName);
  const script = `#!/bin/sh
set -eu
export LC_ALL=C
WORKSPACE=${shellQuote(workspace)}
printf '%s\\n' '[1/5] 校验安装权限与目录'
if [ "$(id -u)" -ne 0 ]; then printf '%s\\n' '安装二进制包需要 root 权限' >&2; exit 21; fi
install -d -m 0755 "$WORKSPACE" "$WORKSPACE/logs"
printf '%s\\n' '${official ? '[2/5] 校验官网二进制源与架构' : `[2/5] 使用 ${platform.packageManager} 解析依赖`}'
printf '%s\\n' '${official ? `[3/5] 下载并安装 ${official.sourceLabel} ${request.softwareId} ${request.version}` : `[3/5] 安装 ${request.softwareId} ${request.version} 的发行版二进制包`}'
${installCommand}${serviceCommand}
printf '%s\\n' '[5/5] 验证安装结果'
${verifyPackageCommand}
{
  printf 'software=%s\\n' ${shellQuote(request.softwareId)}
  printf 'requested_version=%s\\n' ${shellQuote(request.version)}
  printf 'package=%s\\n' ${shellQuote(packageName)}
  printf 'source=%s\\n' ${shellQuote(official ? 'official-binary' : source)}
  printf 'platform=%s\\n' ${shellQuote(`${platform.os} ${platform.version} ${platform.arch}`)}
  printf 'installed_at=%s\\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
} > "$WORKSPACE/install-info.txt"
printf '%s\\n' 'INSTALL_SUCCESS'
`;
  return {
    softwareId: request.softwareId,
    version: request.version,
    targetDir: request.targetDir,
    workspace,
    packageManager: platform.packageManager,
    packageName,
    repositoryVersion,
    serviceName,
    initSystem: platform.initSystem,
    runtimePath: official?.runtimePath || null,
    source,
    sourceLabel: source === 'nginx-official' ? 'nginx.org 官方签名仓库' : official?.sourceLabel || '发行版仓库',
    strategy: source === 'nginx-official' || source === 'official-binary' ? 'official-binary' : 'native-package',
    fallbackReason: source === 'nginx-official' ? '目标发行版仓库没有 Nginx，安装时使用 nginx.org 官方签名二进制仓库' : official?.sourceLabel,
    script,
  };
}

function buildOfficialUninstallPlan(requestInput, platform) {
  const request = validateInstallRequest(requestInput);
  const official = getOfficialBinaryFallback(request, platform);
  if (!official) return null;
  const workspace = path.join(request.targetDir, request.softwareId, request.version);
  const runtime = shellQuote(official.runtimePath);
  const packages = shellQuote(path.join(workspace, 'packages'));
  const unpack = shellQuote(path.join(workspace, 'unpack'));
  const removeTree = tree => `if [ -d ${tree} ]; then find ${tree} -xdev -type f -delete; find ${tree} -xdev -type l -delete; find ${tree} -xdev -depth -type d -empty -delete; fi`;
  const script = [
    '#!/bin/sh', 'set -eu', 'export LC_ALL=C', `WORKSPACE=${shellQuote(workspace)}`,
    `printf '%s\\n' '[1/4] 检查官方二进制卸载权限'`,
    `if [ "$(id -u)" -ne 0 ]; then printf '%s\\n' '卸载官方二进制需要 root 权限' >&2; exit 21; fi`,
    `if ! ${officialBinaryMarkerCommand(workspace)}; then printf '%s\\n' '未找到官方二进制安装记录，未执行卸载' >&2; exit 30; fi`,
    `printf '%s\\n' '[2/4] 清理 ${request.softwareId} 官方运行目录'`, removeTree(runtime),
    `printf '%s\\n' '[3/4] 清理官方二进制缓存'`, removeTree(packages), removeTree(unpack),
    `printf '%s\\n' '[4/4] 验证卸载结果'`,
    `if [ -e ${runtime} ]; then printf '%s\\n' '官方二进制运行目录仍存在' >&2; exit 31; fi`,
    '{', `  printf 'software=%s\\n' ${shellQuote(request.softwareId)}`, `  printf 'requested_version=%s\\n' ${shellQuote(request.version)}`, `  printf 'source=official-binary\\n'`, "  printf 'operation=uninstall\\n'", `  printf 'removed_at=%s\\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"`, `} > "$WORKSPACE/uninstall-info.txt"`,
    `printf '%s\\n' 'UNINSTALL_SUCCESS'`,
  ].join('\n');
  return { operation: 'uninstall', softwareId: request.softwareId, version: request.version, targetDir: request.targetDir, workspace, packageManager: platform.packageManager, packageName: official.packageName, serviceName: null, strategy: 'official-binary-remove', script };
}

function buildUninstallPlan(requestInput, platform) {
  const request = validateInstallRequest(requestInput);
  if (!PACKAGE_NAMES[platform.packageManager]) throw new Error(`褰撳墠 Linux 鍖呯鐞嗗櫒鏆備笉鏀寔: ${platform.packageManager}`);
  if (!['amd64', 'arm64'].includes(platform.arch)) throw new Error(`褰撳墠 CPU 鏋舵瀯鏆備笉鏀寔: ${platform.arch}`);
  const packageName = resolvePlatformPackageName(request, platform);
  if (!packageName) throw new Error(`${request.softwareId} 鏆備笉鏀寔 ${platform.packageManager} 鍗歌浇`);
  const workspace = path.join(request.targetDir, request.softwareId, request.version);
  const serviceName = resolvePlatformServiceName(request, platform);
  const installedCheck = packageInstalledCommand(platform.packageManager, packageName);
  const removeCommand = packageRemoveCommand(platform.packageManager, packageName);
  const stopService = serviceStopCommand(serviceName, platform.initSystem);
  const script = `#!/bin/sh
set -eu
export LC_ALL=C
WORKSPACE=${shellQuote(workspace)}
printf '%s\\n' '[1/4] 鏍￠獙鍗歌浇鏉冮檺'
if [ "$(id -u)" -ne 0 ]; then printf '%s\\n' '鍗歌浇浜岃繘鍒跺寘闇€瑕?root 鏉冮檺' >&2; exit 21; fi
install -d -m 0755 "$WORKSPACE" "$WORKSPACE/logs"
printf '%s\\n' '[2/4] 鍋滄骞朵笅绾挎湇鍔?${serviceName || '无'}'
${stopService}
printf '%s\\n' '[3/4] 鍗歌浇浜岃繘鍒跺寘 ${packageName}'
if ${installedCheck}; then
  ${removeCommand}
else
  printf '%s\\n' '鍖呭凡涓嶅瓨鍦ㄦ垨宸插嵏杞?'
fi
printf '%s\\n' '[4/4] 楠岃瘉鍗歌浇缁撴灉'
if ${installedCheck}; then printf '%s\\n' '鍗歌浇鍚庡寘浠嶅瓨鍦? >&2; exit 31; fi
{
  printf 'software=%s\\n' ${shellQuote(request.softwareId)}
  printf 'requested_version=%s\\n' ${shellQuote(request.version)}
  printf 'package=%s\\n' ${shellQuote(packageName)}
  printf 'operation=uninstall\\n'
  printf 'removed_at=%s\\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
} > "$WORKSPACE/uninstall-info.txt"
printf '%s\\n' 'UNINSTALL_SUCCESS'
`;
  const safeUninstallScript = [
    '#!/bin/sh', 'set -eu', 'export LC_ALL=C', `WORKSPACE=${shellQuote(workspace)}`,
    "printf '%s\\n' '[1/4] checking uninstall permission'",
    "if [ \"$(id -u)\" -ne 0 ]; then printf '%s\\n' 'root permission is required' >&2; exit 21; fi",
    'install -d -m 0755 "$WORKSPACE" "$WORKSPACE/logs"',
    `printf '%s\\n' '[2/4] stopping service ${serviceName || 'none'}'`, stopService,
    `printf '%s\\n' '[3/4] removing binary package ${packageName}'`,
    `if ! ${installedCheck}; then printf '%s\\n' 'package is not installed' >&2; exit 30; fi`,
    removeCommand,
    "printf '%s\\n' '[4/4] verifying uninstall'", `if ${installedCheck}; then printf '%s\\n' 'package is still installed' >&2; exit 31; fi`,
    '{', `  printf 'software=%s\\n' ${shellQuote(request.softwareId)}`, `  printf 'requested_version=%s\\n' ${shellQuote(request.version)}`, `  printf 'package=%s\\n' ${shellQuote(packageName)}`, "  printf 'operation=uninstall\\n'", '  printf \'removed_at=%s\\n\' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"', '} > "$WORKSPACE/uninstall-info.txt"',
    "printf '%s\\n' 'UNINSTALL_SUCCESS'",
  ].join('\n');
  return { operation: 'uninstall', softwareId: request.softwareId, version: request.version, targetDir: request.targetDir, workspace, packageManager: platform.packageManager, packageName, serviceName, strategy: 'native-package-remove', script: safeUninstallScript };
}

function buildRepositoryVersionCommand(plan, packageNames = null) {
  const names = Array.isArray(packageNames) && packageNames.length ? packageNames : [plan.packageName];
  const packageArgs = names.map(shellQuote).join(' ');
  switch (plan.packageManager) {
    case 'apt': return `apt-cache madison ${packageArgs} 2>/dev/null || true`;
    case 'dnf': return `dnf --showduplicates list ${packageArgs} 2>/dev/null || true`;
    case 'yum': return `yum --showduplicates list ${packageArgs} 2>/dev/null || true`;
    case 'zypper': return `zypper --non-interactive search -s ${packageArgs} 2>/dev/null || true`;
    case 'apk': return `apk policy ${packageArgs} 2>/dev/null || true`;
    case 'pacman': return `pacman -Si ${packageArgs} 2>/dev/null || true`;
    default: throw new Error(`不支持的包管理器: ${plan.packageManager}`);
  }
}

function repositoryVersions(plan, output) {
  const lines = String(output || '').split(/\r?\n/);
  if (plan.packageManager === 'apt') {
    return lines.map(line => {
      const fields = line.split('|').map(value => value.trim());
      return fields[0] === plan.packageName ? fields[1] : null;
    }).filter(Boolean);
  }
  if (plan.packageManager === 'dnf' || plan.packageManager === 'yum') {
    return lines.map(line => {
      const fields = line.trim().split(/\s+/);
      return fields[0]?.startsWith(`${plan.packageName}.`) || fields[0] === plan.packageName ? fields[1] : null;
    }).filter(Boolean);
  }
  if (plan.packageManager === 'zypper') {
    return lines.map(line => {
      const fields = line.split('|').map(value => value.trim());
      return fields.find(value => /^\d+(?::|\.)/.test(value));
    }).filter(Boolean);
  }
  return lines.flatMap(line => line.match(/\d+(?::\d+)?(?:\.\d+)+(?:[-+:.~_a-zA-Z0-9]*)?/g) || []);
}

function resolveRepositoryVersion(plan, output) {
  const versions = repositoryVersions(plan, output);
  if (!versions.length) throw new Error(`${plan.packageName} 在目标服务器仓库中没有可用的二进制包`);
  if (plan.version === 'system') return null;
  if (plan.packageManager === 'pacman') {
    throw new Error('pacman 同步仓库不能可靠锁定明确版本，请选择发行版推荐版');
  }
  const candidate = versions.find(version => {
    const normalized = version.replace(/^\d+:/, '');
    return normalized === plan.version || normalized.startsWith(`${plan.version}.`) || normalized.startsWith(`${plan.version}-`);
  });
  if (!candidate) throw new Error(`${plan.packageName} ${plan.version} 在目标服务器仓库中不可用，请选择发行版推荐版或其他版本`);
  return candidate;
}

const PLATFORM_PROBE_COMMAND = `
if [ -r /etc/os-release ]; then cat /etc/os-release; else printf 'ID=unknown\\nVERSION_ID=unknown\\n'; fi
printf '__ARCH__=%s\\n' "$(uname -m)"
if command -v apt-get >/dev/null 2>&1; then pkg=apt
elif command -v dnf >/dev/null 2>&1; then pkg=dnf
elif command -v yum >/dev/null 2>&1; then pkg=yum
elif command -v zypper >/dev/null 2>&1; then pkg=zypper
elif command -v apk >/dev/null 2>&1; then pkg=apk
elif command -v pacman >/dev/null 2>&1; then pkg=pacman
else pkg=unknown; fi
printf '__PKG__=%s\\n' "$pkg"
if command -v systemctl >/dev/null 2>&1; then init=systemd; elif command -v rc-service >/dev/null 2>&1; then init=openrc; else init=unknown; fi
printf '__INIT__=%s\\n' "$init"
`;

module.exports = {
  PLATFORM_PROBE_COMMAND,
  validateInstallRequest,
  parsePlatformProbe,
  buildInstallPlan,
  buildOfficialUninstallPlan,
  buildUninstallPlan,
  packageProbeCommand,
  installedVersionMatches,
  normalizeInstalledVersion,
  buildRepositoryVersionCommand,
  resolveRepositoryVersion,
  canUseOfficialBinaryFallback,
  nginxOfficialProbeCommand,
};
