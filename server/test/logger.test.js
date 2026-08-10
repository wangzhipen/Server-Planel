const test = require('node:test');
const assert = require('node:assert/strict');
const { normalizeClientIp } = require('../middleware/logger');

test('audit log normalizes mapped IPv4 addresses for display', () => {
  assert.equal(normalizeClientIp('::ffff:192.168.64.1'), '192.168.64.1');
  assert.equal(normalizeClientIp('::1'), '127.0.0.1');
  assert.equal(normalizeClientIp('2001:db8::1'), '2001:db8::1');
});
