const test = require('node:test');
const assert = require('node:assert/strict');
const { normalizeClientIp, paginateLogs } = require('../middleware/logger');

test('audit log normalizes mapped IPv4 addresses for display', () => {
  assert.equal(normalizeClientIp('::ffff:192.168.64.1'), '192.168.64.1');
  assert.equal(normalizeClientIp('::1'), '127.0.0.1');
  assert.equal(normalizeClientIp('2001:db8::1'), '2001:db8::1');
});

test('audit logs paginate after filtering while retaining summary counts', () => {
  const rows = Array.from({ length: 45 }, (_, index) => ({ id: index, result: index % 3 === 0 ? 'failed' : 'success' }));
  const page = paginateLogs(rows, 2, 20);
  assert.equal(page.total, 45);
  assert.equal(page.totalPages, 3);
  assert.equal(page.page, 2);
  assert.equal(page.logs.length, 20);
  assert.equal(page.successCount, 30);
  assert.equal(page.failedCount, 15);
  assert.equal(paginateLogs(rows, 99, 20).page, 3);
});
