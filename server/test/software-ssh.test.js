const test = require('node:test');
const assert = require('node:assert/strict');

const { normalizeSshConfig } = require('../software/ssh');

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
