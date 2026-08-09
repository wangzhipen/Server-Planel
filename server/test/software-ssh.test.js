const test = require('node:test');
const assert = require('node:assert/strict');

const { normalizeSshConfig, normalizeExitStatus } = require('../software/ssh');

test('software SSH boundary accepts normal connection data without persisting it', () => {
  assert.deepEqual(normalizeSshConfig({ host: '192.168.1.10', port: '22', username: 'root', password: 'secret' }), {
    host: '192.168.1.10', port: 22, username: 'root', password: 'secret', readyTimeout: 30000,
  });
});

test('software SSH boundary rejects malformed hosts, ports and missing credentials', () => {
  assert.throws(() => normalizeSshConfig({ host: 'host; reboot', port: 22, username: 'root', password: 'x' }), /主机地址/);
  assert.throws(() => normalizeSshConfig({ host: 'server.local', port: 70000, username: 'root', password: 'x' }), /端口/);
  assert.throws(() => normalizeSshConfig({ host: 'server.local', port: 22, username: 'root' }), /认证信息/);
});

test('SSH command exit status never treats missing or signalled exits as success', () => {
  assert.equal(normalizeExitStatus(0, null), 0);
  assert.equal(normalizeExitStatus(23, null), 23);
  assert.equal(normalizeExitStatus(undefined, 'SIGTERM'), 143);
  assert.equal(normalizeExitStatus(undefined, null), 1);
});
