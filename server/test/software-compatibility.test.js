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

test('compatibility falls back to the distribution mirror when repository metadata is unavailable', async () => {
  const commands = [];
  const result = await inspectSoftwareCompatibility({
    host: 'server.example', username: 'root', password: 'secret', softwareId: 'nginx', targetDir: '/opt/apps',
  }, async (_input, command) => {
    commands.push(command);
    if (commands.length === 1) return { code: 0, stderr: '', stdout: 'ID=centos\nVERSION_ID="7"\nID_LIKE="rhel fedora"\n__ARCH__=x86_64\n__PKG__=yum\n__INIT__=systemd\n' };
    return { code: 1, stderr: 'metadata unavailable', stdout: '' };
  });
  assert.equal(result.fallback, true);
  assert.equal(typeof result.fallbackReason, 'string');
  assert.ok(result.versions.some(item => item.available && item.fallback));
  assert.equal(commands.length, 2);
});
