const test = require('node:test');
const assert = require('node:assert/strict');

const {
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
} = require('../software/installer');

test('installer validates catalog selections and safe absolute target directories', () => {
  assert.deepEqual(validateInstallRequest({ softwareId: 'redis', version: '7.4', targetDir: '/opt/server-panel' }), {
    softwareId: 'redis', version: '7.4', targetDir: '/opt/server-panel',
  });

  assert.throws(() => validateInstallRequest({ softwareId: 'redis; reboot', version: '7.4', targetDir: '/opt/apps' }), /不支持的软件/);
  assert.throws(() => validateInstallRequest({ softwareId: 'redis', version: '0.1', targetDir: '/opt/apps' }), /不支持的版本/);
  assert.throws(() => validateInstallRequest({ softwareId: 'redis', version: '7.4', targetDir: '../apps' }), /绝对路径/);
  assert.throws(() => validateInstallRequest({ softwareId: 'redis', version: '7.4', targetDir: '/opt/apps; reboot' }), /非法字符/);
});

test('platform probe recognises Linux distribution, architecture and package manager', () => {
  const platform = parsePlatformProbe([
    'ID=ubuntu',
    'VERSION_ID="24.04"',
    'ID_LIKE=debian',
    '__ARCH__=x86_64',
    '__PKG__=apt',
    '__INIT__=systemd',
  ].join('\n'));

  assert.deepEqual(platform, {
    os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd',
  });
});

test('install plan uses distro binary packages and preserves the selected workspace', () => {
  const request = validateInstallRequest({ softwareId: 'redis', version: '7.4', targetDir: '/opt/server-panel' });
  const plan = buildInstallPlan(request, {
    os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd',
  });

  assert.equal(plan.packageManager, 'apt');
  assert.equal(plan.packageName, 'redis-server');
  assert.equal(plan.workspace, '/opt/server-panel/redis/7.4');
  assert.match(plan.script, /apt-get install/);
  assert.match(plan.script, /Dir::Cache::archives/);
  assert.match(plan.script, /\/opt\/server-panel\/redis\/7\.4\/packages/);
  assert.match(plan.script, /redis-server/);
  assert.doesNotMatch(plan.script, /rm\s+-rf|curl[^\n]*\|\s*(sh|bash)/);
});

test('explicit versions are resolved from the target distribution repository', () => {
  const request = validateInstallRequest({ softwareId: 'redis', version: '7.4', targetDir: '/opt/server-panel' });
  const platform = { os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd' };
  const preliminary = buildInstallPlan(request, platform);
  assert.match(buildRepositoryVersionCommand(preliminary), /apt-cache madison/);

  const candidate = resolveRepositoryVersion(preliminary, ' redis-server | 5:7.4.2-1ubuntu1 | http://archive.example stable/main amd64 Packages\n');
  assert.equal(candidate, '5:7.4.2-1ubuntu1');
  assert.match(buildInstallPlan(request, platform, candidate).script, /redis-server=5:7\.4\.2-1ubuntu1/);
  assert.throws(() => resolveRepositoryVersion(preliminary, 'redis-server | 5:7.2.9-1 | repo'), /仓库中不可用/);
});

test('system version still requires an available binary package', () => {
  const request = validateInstallRequest({ softwareId: 'redis', version: 'system', targetDir: '/opt/server-panel' });
  const platform = { os: 'centos', version: '7', family: 'rhel fedora', arch: 'amd64', packageManager: 'yum', initSystem: 'systemd' };
  const plan = buildInstallPlan(request, platform);

  assert.equal(resolveRepositoryVersion(plan, 'redis.x86_64 3.2.12-2.el7 epel'), null);
  assert.throws(() => resolveRepositoryVersion(plan, ''), /没有可用的二进制包/);
});

test('Nginx can fall back to the official signed binary repository on dnf/yum', () => {
  const request = validateInstallRequest({ softwareId: 'nginx', version: 'system', targetDir: '/opt/apps' });
  const platform = { os: 'alinux', version: '4', family: 'rhel fedora', arch: 'amd64', packageManager: 'dnf', initSystem: 'systemd' };
  assert.equal(canUseOfficialBinaryFallback(request, platform), true);
  const plan = buildInstallPlan(request, platform, null, { source: 'nginx-official' });
  assert.equal(plan.strategy, 'official-binary');
  assert.equal(plan.packageName, 'nginx');
  assert.match(plan.script, /nginx\.org\/packages\/rhel/);
  assert.match(plan.script, /dnf --setopt=reposdir=/);
  assert.match(plan.script, /rpm --import/);
});

test('supported runtimes use an architecture-checked official binary fallback', () => {
  const request = validateInstallRequest({ softwareId: 'nodejs', version: '24', targetDir: '/opt/apps' });
  const platform = { os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd' };
  assert.equal(canUseOfficialBinaryFallback(request, platform), true);
  assert.equal(canUseOfficialBinaryFallback(request, { ...platform, os: 'alpine', family: 'alpine', packageManager: 'apk' }), false);
  assert.equal(canUseOfficialBinaryFallback(request, { ...platform, os: 'unknown', family: 'unknown' }), false);
  const plan = buildInstallPlan(request, platform, null, { source: 'official-binary' });
  assert.equal(plan.strategy, 'official-binary');
  assert.equal(plan.serviceName, null);
  assert.match(plan.packageName, /nodejs\.org Node\.js 24/);
  assert.match(plan.script, /nodejs\.org\/dist\/latest-v24\.x/);
  assert.match(plan.script, /sha256sum -c/);
  assert.match(plan.script, /source=%s/);
  assert.match(plan.script, /'official-binary'/);
  assert.doesNotMatch(plan.script, /rm\s+-rf/);

  const dockerPlan = buildInstallPlan(
    validateInstallRequest({ softwareId: 'docker', version: '28', targetDir: '/opt/apps' }),
    platform,
    null,
    { source: 'official-binary' },
  );
  assert.match(dockerPlan.script, /runtime\/dockerd/);
  assert.match(dockerPlan.script, /docker-28\\\./);

  for (const [softwareId, version, marker] of [
    ['kafka', '4.3', /downloads\.apache\.org\/kafka/],
    ['zookeeper', '3.9', /dlcdn\.apache\.org\/zookeeper/],
    ['elasticsearch', '9.5', /artifacts\.elastic\.co\/downloads\/elasticsearch/],
    ['mysql', '8.4', /cdn\.mysql\.com\/Downloads\/MySQL-8\.4/],
  ]) {
    const fallbackPlan = buildInstallPlan(validateInstallRequest({ softwareId, version, targetDir: '/opt/apps' }), platform, null, { source: 'official-binary' });
    assert.equal(fallbackPlan.strategy, 'official-binary');
    assert.match(fallbackPlan.script, marker);
    assert.match(fallbackPlan.script, /runtime/);
    assert.doesNotMatch(fallbackPlan.script, /rm\s+-rf/);
  }
});

test('official binary uninstall only removes the selected runtime and cache', () => {
  const plan = buildOfficialUninstallPlan(
    { softwareId: 'nodejs', version: '24', targetDir: '/opt/apps' },
    { os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd' },
  );
  assert.equal(plan.strategy, 'official-binary-remove');
  assert.match(plan.script, /source=official-binary/);
  assert.match(plan.script, /find '\/opt\/apps\/nodejs\/24\/runtime' -xdev/);
  assert.match(plan.script, /UNINSTALL_SUCCESS/);
  assert.doesNotMatch(plan.script, /rm\s+-rf/);
});

test('service packages and names follow the selected distro version', () => {
  const php = buildInstallPlan(
    validateInstallRequest({ softwareId: 'php', version: '8.3', targetDir: '/opt/apps' }),
    { os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd' },
    '8.3.12-1',
  );
  const tomcat = buildInstallPlan(
    validateInstallRequest({ softwareId: 'tomcat', version: '10.1', targetDir: '/opt/apps' }),
    { os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd' },
    '10.1.30-1',
  );

  assert.equal(php.packageName, 'php8.3-fpm');
  assert.equal(php.serviceName, 'php8.3-fpm');
  assert.equal(tomcat.serviceName, 'tomcat10');
});

test('CentOS 7 system MySQL resolves to the supported MariaDB binary package', () => {
  const platform = {
    os: 'centos', version: '7', family: 'rhel fedora', arch: 'amd64', packageManager: 'yum', initSystem: 'systemd',
  };
  const request = validateInstallRequest({ softwareId: 'mysql', version: 'system', targetDir: '/opt/apps' });
  const install = buildInstallPlan(request, platform);
  const uninstall = buildUninstallPlan(request, platform);

  assert.equal(install.packageName, 'mariadb-server');
  assert.equal(install.serviceName, 'mariadb');
  assert.match(install.script, /yum .*install -y 'mariadb-server'/);
  assert.equal(uninstall.packageName, 'mariadb-server');
  assert.equal(uninstall.serviceName, 'mariadb');
});

test('OpenRC services are registered and started after package installation', () => {
  const redis = buildInstallPlan(
    validateInstallRequest({ softwareId: 'redis', version: 'system', targetDir: '/opt/apps' }),
    { os: 'alpine', version: '3.22', family: 'alpine', arch: 'arm64', packageManager: 'apk', initSystem: 'openrc' },
  );

  assert.match(redis.script, /rc-update add 'redis' default/);
  assert.match(redis.script, /rc-service 'redis' start/);
  assert.match(redis.script, /--cache-dir/);
  assert.match(redis.script, /--cache-predownload/);
  assert.match(redis.script, /apk fetch --recursive/);

  const php = buildInstallPlan(
    validateInstallRequest({ softwareId: 'php', version: 'system', targetDir: '/opt/apps' }),
    { os: 'alpine', version: '3.22', family: 'alpine', arch: 'arm64', packageManager: 'apk', initSystem: 'openrc' },
  );
  assert.equal(php.packageName, 'php83-fpm');
  assert.equal(php.serviceName, 'php-fpm83');
  assert.match(php.script, /apk info -v 'php83-fpm'/);

  const mysql = buildInstallPlan(
    validateInstallRequest({ softwareId: 'mysql', version: 'system', targetDir: '/opt/apps' }),
    { os: 'alpine', version: '3.22', family: 'alpine', arch: 'arm64', packageManager: 'apk', initSystem: 'openrc' },
  );
  assert.equal(mysql.serviceName, 'mariadb');
  assert.match(mysql.script, /rc-service 'mariadb' setup/);
  assert.match(mysql.script, /rc-service 'mariadb' start/);
});

test('pacman rejects explicit versions that its sync repository cannot lock', () => {
  const request = validateInstallRequest({ softwareId: 'redis', version: '7.4', targetDir: '/opt/apps' });
  const plan = buildInstallPlan(request, {
    os: 'arch', version: 'rolling', family: 'arch', arch: 'amd64', packageManager: 'pacman', initSystem: 'systemd',
  });
  assert.throws(() => resolveRepositoryVersion(plan, 'Version : 7.4.2-1'), /pacman.*明确版本/);
});

test('every supported package manager writes downloads into the selected workspace', () => {
  const expectedCacheOption = {
    apt: 'Dir::Cache::archives',
    dnf: '--setopt=cachedir=',
    yum: '--setopt=cachedir=',
    zypper: '--pkg-cache-dir',
    apk: '--cache-dir',
    pacman: '--cachedir',
  };

  for (const [packageManager, cacheOption] of Object.entries(expectedCacheOption)) {
    const plan = buildInstallPlan(
      validateInstallRequest({ softwareId: 'redis', version: 'system', targetDir: '/srv/downloads' }),
      { os: 'test', version: '1', family: 'test', arch: 'amd64', packageManager, initSystem: 'unknown' },
    );
    assert.match(plan.script, /\/srv\/downloads\/redis\/system\/packages/);
    assert.ok(plan.script.includes(cacheOption), `${packageManager} should set ${cacheOption}`);
  }

  const zypper = buildInstallPlan(
    validateInstallRequest({ softwareId: 'redis', version: 'system', targetDir: '/srv/downloads' }),
    { os: 'opensuse', version: '16', family: 'suse', arch: 'amd64', packageManager: 'zypper', initSystem: 'systemd' },
  );
  assert.match(zypper.script, /\.keep_packages/);

  const pacman = buildInstallPlan(
    validateInstallRequest({ softwareId: 'redis', version: 'system', targetDir: '/srv/downloads' }),
    { os: 'arch', version: 'rolling', family: 'arch', arch: 'amd64', packageManager: 'pacman', initSystem: 'systemd' },
  );
  assert.match(pacman.script, /pacman -Syu --noconfirm/);
  assert.doesNotMatch(pacman.script, /pacman -Sy --noconfirm/);
});

test('uninstall plan stops the service and removes only the selected binary package', () => {
  const plan = buildUninstallPlan(
    { softwareId: 'redis', version: '7.4', targetDir: '/opt/apps' },
    { os: 'centos', version: '7', family: 'rhel fedora', arch: 'amd64', packageManager: 'yum', initSystem: 'systemd' },
  );
  assert.equal(plan.operation, 'uninstall');
  assert.equal(plan.packageName, 'redis');
  assert.match(plan.script, /systemctl disable --now 'redis'/);
  assert.match(plan.script, /yum remove -y 'redis'/);
  assert.match(plan.script, /UNINSTALL_SUCCESS/);
  assert.match(plan.script, /service is still active/);
  assert.match(plan.script, /package is not installed/);
  assert.doesNotMatch(plan.script, /disable --now 'redis'.*\|\| true/);
  assert.doesNotMatch(plan.script, /rm\s+-rf/);
});

test('uninstall preflight probes the installed package and rejects version drift', () => {
  assert.match(packageProbeCommand('apt', 'redis-server'), /dpkg-query/);
  assert.match(packageProbeCommand('yum', 'redis'), /rpm -q/);
  assert.equal(installedVersionMatches('7.4', '7.4.2-1.el9'), true);
  assert.equal(installedVersionMatches('7.4', '7.2.9-1.el9'), false);
  assert.equal(installedVersionMatches('8', '1.8.0.442'), true);
  assert.equal(installedVersionMatches('system', 'anything'), true);
  assert.equal(normalizeInstalledVersion('pacman', 'redis', 'redis 7.2.4-1'), '7.2.4-1');
  assert.equal(normalizeInstalledVersion('apk', 'redis', 'redis-7.2.5-r0'), '7.2.5-r0');
});
