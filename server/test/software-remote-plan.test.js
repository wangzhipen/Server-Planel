const test = require('node:test');
const assert = require('node:assert/strict');

const { resolveRemoteInstallPlan } = require('../software/remote-plan');

test('remote install plan probes the official binary before enabling fallback', async () => {
  const calls = [];
  const plan = await resolveRemoteInstallPlan(
    { host: 'server.example', username: 'root', password: 'secret' },
    { softwareId: 'nodejs', version: '24', targetDir: '/opt/apps' },
    { os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd' },
    {
      runCommand: async (_input, command) => {
        calls.push(command);
        if (calls.length === 1) return { code: 0, stdout: 'No matching Packages to list\n', stderr: '' };
        return { code: 0, stdout: 'OFFICIAL_READY\n', stderr: '' };
      },
    },
  );

  assert.equal(calls.length, 2);
  assert.match(calls[1], /nodejs\.org\/dist\/latest-v24\.x/);
  assert.equal(plan.strategy, 'official-binary');
  assert.match(plan.packageName, /Node\.js 24/);
});

test('remote install plan refuses an unverified official fallback', async () => {
  await assert.rejects(() => resolveRemoteInstallPlan(
    { host: 'server.example', username: 'root', password: 'secret' },
    { softwareId: 'nodejs', version: '24', targetDir: '/opt/apps' },
    { os: 'ubuntu', version: '24.04', family: 'debian', arch: 'amd64', packageManager: 'apt', initSystem: 'systemd' },
    { runCommand: async (_input, command) => command.includes('nodejs.org')
      ? { code: 1, stdout: '', stderr: 'official endpoint unavailable' }
      : { code: 0, stdout: 'No matching Packages to list\n', stderr: '' } },
  ), /没有匹配的二进制版本|仓库不可用/);
});
