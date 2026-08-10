const test = require('node:test');
const assert = require('node:assert/strict');

const { inspectSoftwareCompatibility } = require('../software/compatibility');

test('compatibility scan disables versions absent from the target repository', async () => {
  const commands = [];
  const runCommand = async (_input, command) => {
    commands.push(command);
    if (commands.length === 1) {
      return {
        code: 0,
        stderr: '',
        stdout: 'ID=ubuntu\nVERSION_ID="24.04"\nID_LIKE=debian\n__ARCH__=x86_64\n__PKG__=apt\n__INIT__=systemd\n',
      };
    }
    return {
      code: 0,
      stderr: '',
      stdout: '__PANEL_QUERY_0_BEGIN__\n redis-server | 5:7.4.2-1ubuntu1 | repo\n redis-server | 5:7.2.9-1ubuntu1 | repo\n__PANEL_QUERY_0_END__\n',
    };
  };

  const result = await inspectSoftwareCompatibility({
    host: 'server.example', username: 'root', password: 'secret',
    softwareId: 'redis', targetDir: '/opt/apps',
  }, runCommand);

  assert.equal(commands.length, 2);
  assert.match(commands[1], /apt-cache madison/);
  assert.equal(result.platform.packageManager, 'apt');
  assert.equal(result.versions.find(item => item.version === 'system').available, true);
  assert.equal(result.versions.find(item => item.version === '7.4').available, true);
  assert.equal(result.versions.find(item => item.version === '8.8').available, false);
});

test('compatibility refuses installation when repository metadata is unavailable', async () => {
  const commands = [];
  const result = await inspectSoftwareCompatibility({
    host: 'server.example', username: 'root', password: 'secret', softwareId: 'redis', targetDir: '/opt/apps',
  }, async (_input, command) => {
    commands.push(command);
    if (commands.length === 1) return { code: 0, stderr: '', stdout: 'ID=centos\nVERSION_ID="7"\nID_LIKE="rhel fedora"\n__ARCH__=x86_64\n__PKG__=yum\n__INIT__=systemd\n' };
    return { code: 1, stderr: 'metadata unavailable', stdout: '' };
  });
  assert.equal(result.fallback, false);
  assert.equal(typeof result.fallbackReason, 'string');
  assert.ok(result.versions.every(item => item.available === false));
  assert.equal(commands.length, 2);
});

test('compatibility uses the official signed Nginx binary fallback when dnf has no package', async () => {
  const result = await inspectSoftwareCompatibility({
    host: 'server.example', username: 'root', password: 'secret', softwareId: 'nginx', targetDir: '/opt/apps',
  }, async (_input, command) => {
    if (command.includes('cat /etc/os-release')) return { code: 0, stderr: '', stdout: 'ID=alinux\nVERSION_ID="4"\nID_LIKE="rhel fedora"\n__ARCH__=x86_64\n__PKG__=dnf\n__INIT__=systemd\n' };
    if (command.includes('repodata/repomd.xml')) return { code: 0, stderr: '', stdout: 'OFFICIAL_READY\n' };
    return { code: 0, stderr: '', stdout: '__PANEL_QUERY_0_BEGIN__\nNo matching Packages to list\n__PANEL_QUERY_0_END__\n' };
  });
  const system = result.versions.find(item => item.version === 'system');
  assert.equal(result.fallback, true);
  assert.equal(system.available, true);
  assert.equal(system.packageName, 'nginx');
  assert.equal(system.source, 'nginx-official');
});

test('compatibility probes official Node.js binaries by version and architecture', async () => {
  const commands = [];
  const result = await inspectSoftwareCompatibility({
    host: 'server.example', username: 'root', password: 'secret', softwareId: 'nodejs', targetDir: '/opt/apps',
  }, async (_input, command) => {
    commands.push(command);
    if (commands.length === 1) return { code: 0, stderr: '', stdout: 'ID=ubuntu\nVERSION_ID="24.04"\nID_LIKE=debian\n__ARCH__=x86_64\n__PKG__=apt\n__INIT__=systemd\n' };
    if (command.includes('__PANEL_OFFICIAL_')) {
      const markers = [...command.matchAll(/__PANEL_OFFICIAL_(\d+)_BEGIN__/g)].map(match => match[1]);
      return { code: 0, stderr: '', stdout: markers.map(index => `__PANEL_OFFICIAL_${index}_BEGIN__\nOFFICIAL_READY\n__PANEL_OFFICIAL_${index}_END__`).join('\n') };
    }
    return { code: 0, stderr: '', stdout: '__PANEL_QUERY_0_BEGIN__\nNo matching Packages to list\n__PANEL_QUERY_0_END__\n' };
  });

  assert.equal(commands.length, 3);
  assert.match(commands[2], /nodejs\.org\/dist\/latest-v24\.x/);
  const system = result.versions.find(item => item.version === 'system');
  const node24 = result.versions.find(item => item.version === '24');
  assert.equal(result.fallback, true);
  assert.equal(system.source, 'official-binary');
  assert.equal(node24.sourceLabel, 'nodejs.org 官方二进制');
  assert.equal(node24.available, true);
  assert.match(commands[2], /mktemp -d/);
  assert.match(commands[2], /PANEL_PROBE_PID_0=\$!/);
});

test('compatibility groups yum metadata queries so version scans do not time out', async () => {
  const commands = [];
  const result = await inspectSoftwareCompatibility({
    host: 'server.example', username: 'root', password: 'secret', softwareId: 'python', targetDir: '/opt/apps',
  }, async (_input, command) => {
    commands.push(command);
    if (commands.length === 1) return { code: 0, stderr: '', stdout: 'ID=centos\nVERSION_ID="7"\nID_LIKE="rhel fedora"\n__ARCH__=x86_64\n__PKG__=yum\n__INIT__=systemd\n' };
    return {
      code: 0,
      stderr: '',
      stdout: '__PANEL_QUERY_0_BEGIN__\npython3.x86_64 3.6.8-21.el7_9\n__PANEL_QUERY_0_END__\n',
    };
  });

  assert.equal(commands.length, 2);
  assert.match(commands[1], /python3\.14/);
  assert.match(commands[1], /python3\.10/);
  assert.equal(result.versions.find(item => item.version === 'system').available, true);
  assert.equal(result.versions.find(item => item.version === '3.14').available, false);
});
