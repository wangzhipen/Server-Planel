const test = require('node:test');
const assert = require('node:assert/strict');
const { installSoftwareBundle, preflightSoftwareBundle, buildK3sSingleNodeScript, buildBundleHealthScript } = require('../software/bundle-install');

test('one-click LNMP deployment runs preflight, install and verification in order', async () => {
  const calls = [];
  const result = await installSoftwareBundle({ bundleId: 'lnmp', version: 'stable', targetDir: '/opt/apps', host: 'server', username: 'root', password: 'secret' }, {
    preflight: async request => { calls.push(`preflight:${request.softwareId}:${request.version}`); return { plan: { script: `install ${request.softwareId}`, workspace: `/opt/apps/${request.softwareId}` } }; },
    runCommand: async (_request, script) => { calls.push(script); return { code: 0 }; },
  });
  assert.deepEqual(result.completed.map(item => item.softwareId), ['nginx', 'php', 'mysql']);
  assert.deepEqual(result.completed.map(item => item.version), ['system', 'system', 'system']);
  assert.deepEqual(calls.slice(0, 6), ['preflight:nginx:system', 'install nginx', 'preflight:php:system', 'install php', 'preflight:mysql:system', 'install mysql']);
  assert.match(calls[6], /nginx -t/);
  assert.match(calls[6], /mysqladmin ping/);
});

test('bundle preflight checks every selected module version without installing it', async () => {
  const seen = [];
  const result = await preflightSoftwareBundle({ bundleId: 'lnmp', version: 'custom', componentVersions: { nginx: '1.26', php: '8.3', mysql: '8.4' }, targetDir: '/opt/apps' }, {
    preflight: async input => {
      seen.push(`${input.softwareId}:${input.version}`);
      return { platform: { os: 'ubuntu', version: '24.04', arch: 'amd64' }, plan: { packageName: input.softwareId, sourceLabel: '发行版仓库' } };
    },
  });
  assert.deepEqual(seen, ['nginx:1.26', 'php:8.3', 'mysql:8.4']);
  assert.equal(result.steps.length, 3);
});

test('bundle deployment fails when the declared post-install health checks fail', async () => {
  await assert.rejects(() => installSoftwareBundle({ bundleId: 'lamp', targetDir: '/opt/apps' }, {
    preflight: async request => ({ plan: { script: request.softwareId, workspace: `/opt/apps/${request.softwareId}` } }),
    runCommand: async (_request, script) => ({ code: script.startsWith('set -eu') ? 7 : 0 }),
  }), error => error.stage === 'bundle-health' && error.exitCode === 7);
});

test('bundle health checks use distro service metadata instead of brittle Tomcat paths', () => {
  const script = buildBundleHealthScript([
    { softwareId: 'apache', plan: { serviceName: 'apache2', initSystem: 'systemd' } },
    { softwareId: 'tomcat', plan: { serviceName: 'tomcat10', initSystem: 'systemd' } },
    { softwareId: 'postgresql', plan: { serviceName: 'postgresql', initSystem: 'systemd' } },
  ]);
  assert.match(script, /systemctl is-active --quiet 'apache2'/);
  assert.match(script, /apache2ctl/);
  assert.match(script, /systemctl is-active --quiet 'tomcat10'/);
  assert.match(script, /pg_isready/);
  assert.doesNotMatch(script, /catalina\.sh/);
});

test('bundle deployment stops after the first failed component and reports partial completion', async () => {
  await assert.rejects(() => installSoftwareBundle({ bundleId: 'lnmp', targetDir: '/opt/apps' }, {
    preflight: async request => ({ plan: { script: request.softwareId, workspace: `/opt/apps/${request.softwareId}` } }),
    runCommand: async (_request, script) => ({ code: script === 'php' ? 9 : 0 }),
  }), error => error.exitCode === 9 && error.completed.length === 1);
});

test('K3s single-node deployer pins the official version and verifies node readiness', async () => {
  const script = buildK3sSingleNodeScript({ bundleId: 'k3s-single', version: 'v1.36.1+k3s1', targetDir: '/opt/apps' });
  assert.match(script, /INSTALL_K3S_VERSION="\$VERSION"/);
  assert.match(script, /raw\.githubusercontent\.com\/k3s-io\/k3s\/v1\.36\.1%2Bk3s1\/install\.sh/);
  assert.match(script, /kubectl get nodes/);
  assert.match(script, /\/proc\/swaps/);
  assert.match(script, /46177d4c99440b4c0311b67233823a8e8a2fc09693f6c89af1a7161e152fbfad/);
  assert.match(script, /K3s 官方安装器完整性校验失败/);
  assert.doesNotMatch(script, /curl[^\n]*\|\s*sh/);
  const result = await installSoftwareBundle({ bundleId: 'k3s-single', version: 'v1.36.1+k3s1', targetDir: '/opt/apps' }, { runCommand: async () => ({ code: 0 }) });
  assert.equal(result.completed[0].softwareId, 'k3s');
});
