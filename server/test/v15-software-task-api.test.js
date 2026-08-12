'use strict';

/** V1.5 task API authorization, validation, and audit contract. */
const assert = require('node:assert/strict');
const express = require('express');
const test = require('node:test');
const createSoftwareTaskRouter = require('../routes/software-tasks');

async function withApi(run) {
  const audits = []; const created = [];
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { username: 'admin' }; next(); });
  app.use('/api', createSoftwareTaskRouter({ tasks: { create: async input => { created.push(input); return { id: 'task-1', status: 'pending', ...input }; }, list: async () => ({ tasks: [], total: 0, limit: 50, offset: 0 }), get: async id => id === 'task-1' ? { id, status: 'pending' } : null, events: async () => [], logs: async () => ({ logs: [], nextSequence: 0 }), requestCancel: async () => ({ task: { id: 'task-1', status: 'cancelled' }, running: false }) }, hosts: { get: async id => id === 'host-1' ? { id, name: 'Host 1', address: '10.0.0.1', enabled: true, os: 'linux' } : null }, settings: { get: async () => null }, worker: { runOnce: async () => {}, cancel: () => false }, writeAuditEntry: (...args) => audits.push(args) }));
  const server = await new Promise(resolve => { const item = app.listen(0, '127.0.0.1', () => resolve(item)); });
  const request = (url, options = {}) => fetch(`http://127.0.0.1:${server.address().port}/api${url}`, { headers: { 'content-type': 'application/json', ...(options.headers || {}) }, ...options }).then(async response => ({ status: response.status, body: await response.json() }));
  try { await run({ request, audits, created }); } finally { await new Promise(resolve => server.close(resolve)); }
}

test('software task API creates only validated catalog tasks without tickets or commands', async () => {
  await withApi(async ({ request, audits, created }) => {
    const rejected = await request('/software/tasks', { method: 'POST', body: JSON.stringify({ hostId: 'host-1', operation: 'install', software: 'redis', version: '7.4', options: { targetDir: '/opt/apps' }, command: 'reboot' }) });
    assert.equal(rejected.status, 400);
    const createdResponse = await request('/software/tasks', { method: 'POST', body: JSON.stringify({ hostId: 'host-1', operation: 'install', software: 'redis', version: '7.4', options: { targetDir: '/opt/apps' } }) });
    assert.equal(createdResponse.status, 201); assert.equal(created.length, 1); assert.equal(JSON.stringify(created[0]).match(/ticket|password|privateKey|command/i), null);
    assert.equal(audits.at(-1)[4].action, 'task_create');
  });
});
