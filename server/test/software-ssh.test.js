const test = require('node:test');
const assert = require('node:assert/strict');

const { normalizeSshConfig, normalizeExitStatus, appendBoundedText } = require('../software/ssh');

test('software SSH boundary accepts normal connection data without persisting it', () => {
  const config = normalizeSshConfig({ host: '192.168.1.10', port: '22', username: 'root', password: 'secret' });
  assert.equal(config.host, '192.168.1.10');
  assert.equal(config.port, 22);
  assert.equal(config.username, 'root');
  assert.equal(config.password, 'secret');
  assert.equal(config.readyTimeout, 30000);
  assert.equal(typeof config.hostVerifier, 'function');
});

test('SSH boundary accepts bracketed IPv6 and passes the address without URL brackets', () => {
  const config = normalizeSshConfig({ host: '[2001:db8::10]', port: 22, username: 'root', password: 'secret' });
  assert.equal(config.host, '2001:db8::10');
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

test('SSH output bounds use UTF-8 bytes without splitting multibyte characters', () => {
  assert.equal(appendBoundedText('', '你好世界', 7), '你好');
  assert.equal(Buffer.byteLength(appendBoundedText('你', '好世界', 7)), 6);
});
