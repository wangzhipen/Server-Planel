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

test('compatibility resolves the native recommendation across mainstream package managers', async () => {
  const cases = [
    { os: 'ubuntu', version: '24.04', family: 'debian', packageManager: 'apt', arch: 'amd64', output: 'redis-server | 7.2.4-1ubuntu2 | repo' },
    { os: 'rocky', version: '9', family: 'rhel fedora', packageManager: 'dnf', arch: 'amd64', output: 'redis.x86_64 7.2.4-1.el9 appstream' },
    { os: 'centos', version: '7', family: 'rhel fedora', packageManager: 'yum', arch: 'amd64', output: 'redis.x86_64 7.2.4-1.el7 epel' },
    { os: 'opensuse-tumbleweed', version: '2026', family: 'suse', packageManager: 'zypper', arch: 'amd64', output: '| redis | 7.2.4 | repo | x86_64 |' },
    { os: 'alpine', version: '3.22', family: 'alpine', packageManager: 'apk', arch: 'arm64', output: 'redis-7.2.4-r0' },
    { os: 'arch', version: 'rolling', family: 'arch', packageManager: 'pacman', arch: 'amd64', output: 'Name            : redis\nVersion         : 7.2.4-1' },
  ];

  for (const profile of cases) {
    const result = await inspectSoftwareCompatibility({
      host: 'server.example', username: 'root', password: 'secret', softwareId: 'redis', targetDir: '/opt/apps',
    }, async (_input, command) => {
      if (command.includes('cat /etc/os-release')) {
        return { code: 0, stderr: '', stdout: `ID=${profile.os}\nVERSION_ID="${profile.version}"\nID_LIKE="${profile.family}"\n__ARCH__=${profile.arch === 'arm64' ? 'aarch64' : 'x86_64'}\n__PKG__=${profile.packageManager}\n__INIT__=systemd\n` };
      }
      return { code: 0, stderr: '', stdout: `__PANEL_QUERY_0_BEGIN__\n${profile.output}\n__PANEL_QUERY_0_END__\n` };
    });
    assert.equal(result.platform.packageManager, profile.packageManager);
    assert.equal(result.versions.find(item => item.version === 'system').available, true, profile.os);
  }
});

test('compatibility enables Apache and Elastic official archives only after index probes', async () => {
  for (const [softwareId, marker] of [['kafka', 'downloads.apache.org/kafka'], ['zookeeper', 'dlcdn.apache.org/zookeeper'], ['elasticsearch', 'artifacts.elastic.co/downloads/elasticsearch']]) {
    const commands = [];
    const result = await inspectSoftwareCompatibility({
      host: 'server.example', username: 'root', password: 'secret', softwareId, targetDir: '/opt/apps',
    }, async (_input, command) => {
      commands.push(command);
      if (commands.length === 1) return { code: 0, stderr: '', stdout: 'ID=centos\nVERSION_ID="9"\nID_LIKE="rhel fedora"\n__ARCH__=x86_64\n__PKG__=yum\n__INIT__=systemd\n' };
      if (command.includes('__PANEL_OFFICIAL_')) {
        const markers = [...command.matchAll(/__PANEL_OFFICIAL_(\d+)_BEGIN__/g)].map(match => match[1]);
        assert.match(command, new RegExp(marker.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
        return { code: 0, stderr: '', stdout: markers.map(index => `__PANEL_OFFICIAL_${index}_BEGIN__\nOFFICIAL_READY\n__PANEL_OFFICIAL_${index}_END__`).join('\n') };
      }
      return { code: 0, stderr: '', stdout: '__PANEL_QUERY_0_BEGIN__\nNo matching Packages to list\n__PANEL_QUERY_0_END__\n' };
    });
    assert.equal(result.fallback, true, softwareId);
    assert.ok(result.versions.some(item => item.available && item.source === 'official-binary'), softwareId);
  }
});
