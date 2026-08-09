const test = require('node:test');
const assert = require('node:assert/strict');

const {
  validateInstallRequest,
  parsePlatformProbe,
  buildInstallPlan,
  buildRepositoryVersionCommand,
  resolveRepositoryVersion,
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
