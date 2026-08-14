'use strict';

/** V3.0.8 Host-scoped list and detail authorization across durable task APIs. */
const test = require('node:test');
const assert = require('node:assert/strict');
const express = require('express');
const http = require('http');
const createSoftwareTaskRouter = require('../routes/software-tasks');
const createTransferRouter = require('../routes/transfers');
const { createAlertRouter } = require('../routes/alerts');
const createAiContextRouter = require('../routes/ai-context');
const { assertTransferTaskOwner } = require('../services/transfer-access');

const hosts = [{ id: 'host-a', enabled: true, os: 'linux' }, { id: 'host-b', enabled: true, os: 'linux' }];
const access = {
  listAccessible: async identity => identity.role === 'admin' ? hosts : [hosts[1]],
  assertAccess: async (identity, hostId) => {
    const allowed = identity.role === 'admin' || hostId === 'host-b';
    if (!allowed) throw Object.assign(new Error('当前账号无权访问该服务器'), { code: 'HOST_ACCESS_DENIED', status: 403 });
    return hosts.find(host => host.id === hostId) || null;
  },
};

async function withApi(identity, mount, run) {
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = identity; next(); }); app.use(mount);
  const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const request = async pathname => { const response = await fetch(`http://127.0.0.1:${server.address().port}${pathname}`); return { status: response.status, body: await response.json() }; };
  try { await run(request); } finally { await new Promise(resolve => server.close(resolve)); }
}

test('member software tasks are filtered to assigned Hosts and foreign details return 403', async () => {
  const listInputs = [];
  const tasks = {
    list: async input => { listInputs.push(input); return { tasks: [{ id: 'task-b', hostId: 'host-b' }], total: 1 }; },
    get: async id => ({ id, hostId: id === 'task-a' ? 'host-a' : 'host-b' }), events: async () => [],
  };
  const router = createSoftwareTaskRouter({ tasks, hosts: { get: async id => hosts.find(host => host.id === id) }, settings: { get: async () => null }, worker: null, writeAuditEntry() {}, hostAccessResolver: access });
  await withApi({ id: 'member-1', username: 'member', role: 'member' }, router, async request => {
    const list = await request('/software/tasks'); assert.equal(list.status, 200); assert.deepEqual(listInputs[0].hostIds, ['host-b']);
    assert.equal((await request('/software/tasks/task-a')).status, 403);
    assert.equal((await request('/software/tasks/task-b')).status, 200);
  });
});

test('member transfers are filtered and both Host and owner isolation apply to details', async () => {
  const listInputs = [];
  const tasks = {
    'transfer-a': { id: 'transfer-a', hostId: 'host-a', resumeSupported: false },
    'transfer-b': { id: 'transfer-b', hostId: 'host-b', resumeSupported: false },
    'transfer-local': { id: 'transfer-local', hostId: '', createdByUserId: 'member-2', resumeSupported: false },
  };
  const transfers = { list: async input => { listInputs.push(input); return { tasks: [tasks['transfer-b']], total: 1 }; }, get: async id => tasks[id] || null, events: async () => [], chunks: async () => [] };
  const router = createTransferRouter({ transfers, hosts: { get: async id => hosts.find(host => host.id === id) }, writeAuditEntry() {}, hostAccessResolver: access });
  await withApi({ id: 'member-1', username: 'member', role: 'member' }, router, async request => {
    const list = await request('/transfers'); assert.equal(list.status, 200); assert.deepEqual(listInputs[0].hostIds, ['host-b']); assert.equal(listInputs[0].createdByUserId, 'member-1');
    assert.equal((await request('/transfers/transfer-a')).status, 403);
    assert.equal((await request('/transfers/transfer-b')).status, 200);
    assert.equal((await request('/transfers/transfer-local')).status, 403);
  });
});

test('member alert rules and instances cannot cross assigned Host boundaries', async () => {
  const calls = [];
  const alerts = {
    listRules: async (_hostId, hostIds) => { calls.push(['rules', hostIds]); return [{ id: 'rule-b', hostId: 'host-b' }]; },
    getRule: async id => ({ id, hostId: id === 'rule-a' ? 'host-a' : 'host-b' }),
    listInstances: async input => { calls.push(['alerts', input.hostIds]); return { alerts: [{ id: 'alert-b', hostId: 'host-b' }], total: 1 }; },
    getInstance: async id => ({ id, hostId: id === 'alert-a' ? 'host-a' : 'host-b' }), listDeliveries: async () => [],
  };
  const router = createAlertRouter({ alerts, hosts: { get: async id => hosts.find(host => host.id === id) }, hostAccessResolver: access, writeAuditEntry() {} });
  await withApi({ id: 'member-1', username: 'member', role: 'member' }, router, async request => {
    assert.equal((await request('/alerts/rules')).status, 200); assert.deepEqual(calls[0], ['rules', ['host-b']]);
    assert.equal((await request('/alerts/rules/rule-a')).status, 403);
    assert.equal((await request('/alerts/rules/rule-b')).status, 200);
    assert.equal((await request('/alerts')).status, 200); assert.deepEqual(calls[1], ['alerts', ['host-b']]);
    assert.equal((await request('/alerts/alert-a')).status, 403);
    assert.equal((await request('/notifications/channels')).status, 403);
  });
});

test('AI context preview rejects an unassigned nested Host before loading context', async () => {
  let contextCalls = 0;
  const router = createAiContextRouter({
    contextService: { buildAssistantContext: async input => { contextCalls += 1; return { data: { hostId: input.hostId }, estimatedChars: 1 }; } },
    hostAccessResolver: access,
  });
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { id: 'member-1', username: 'member', role: 'member' }; next(); }); app.use(router);
  const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const denied = await fetch(`http://127.0.0.1:${server.address().port}/ai/context/preview`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ hostId: 'host-a' }) });
    assert.equal(denied.status, 403); assert.equal(contextCalls, 0);
    const allowed = await fetch(`http://127.0.0.1:${server.address().port}/ai/context/preview?hostId=host-b`);
    assert.equal(allowed.status, 200); assert.equal(contextCalls, 1);
  } finally { await new Promise(resolve => server.close(resolve)); }
});

test('local upload transfer ownership cannot cross users', () => {
  const task = { id: 'transfer-local', createdByUserId: 'member-2' };
  assert.throws(() => assertTransferTaskOwner({ id: 'member-1', username: 'member' }, task), error => error.code === 'HOST_ACCESS_DENIED');
  assert.equal(assertTransferTaskOwner({ id: 'member-2', username: 'member-two' }, task), task);
});

test('logs and admin overview retain an explicit administrator guard', () => {
  const source = require('fs').readFileSync(require('path').join(__dirname, '..', 'server.js'), 'utf8');
  assert.match(source, /app\.get\('\/api\/logs', requireAdminRoute,/);
  assert.match(source, /app\.get\('\/api\/admin\/overview', requireAdminRoute,/);
});
