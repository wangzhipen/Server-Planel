'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { buildAdminOverview } = require('../admin-overview');

test('admin overview exposes only safe account, runtime and audit summary fields', () => {
  const overview = buildAdminOverview({
    username: 'admin',
    version: '2.10.24',
    uptimeSeconds: 125.9,
    passwordChangeEnabled: true,
    audit: { total: 21, successCount: 18, failedCount: 3 },
    now: '2026-08-11T08:00:00.000Z',
  });

  assert.deepEqual(overview, {
    account: { username: 'admin', passwordChangeEnabled: true },
    panel: { version: '2.10.24', serverTime: '2026-08-11T08:00:00.000Z', uptimeSeconds: 125 },
    audit: { total: 21, successCount: 18, failedCount: 3 },
  });
});

test('admin overview normalizes invalid numeric input without exposing environment data', () => {
  const overview = buildAdminOverview({ username: 'operator', uptimeSeconds: -2, audit: { total: 'bad', failedCount: -1 } });
  assert.equal(overview.panel.uptimeSeconds, 0);
  assert.deepEqual(overview.audit, { total: 0, successCount: 0, failedCount: 0 });
  assert.deepEqual(Object.keys(overview).sort(), ['account', 'audit', 'panel']);
});

test('admin overview includes only normalized production readiness fields', () => {
  const overview = buildAdminOverview({
    username: 'admin',
    readiness: { status: 'ready', blockers: 0, warnings: 1, secret: 'hidden', checks: [{ id: 'tls', label: 'HTTPS', status: 'pass', message: '已启用', rawValue: 'hidden' }] },
  });
  assert.deepEqual(overview.readiness, {
    status: 'ready', blockers: 0, warnings: 1,
    checks: [{ id: 'tls', label: 'HTTPS', status: 'pass', message: '已启用' }],
  });
  assert.equal(JSON.stringify(overview).includes('hidden'), false);
});
