'use strict';

/** V1.6 Transfer API validation, task lifecycle, and audit contracts. */
const assert = require('node:assert/strict');
const express = require('express');
const test = require('node:test');
const createTransferRouter = require('../routes/transfers');

async function withApi(run) {
  const audits = []; const created = [];
  const app = express(); app.use(express.json()); app.use((_req, _res, next) => { _req.user = { id: 'admin', username: 'admin', role: 'admin' }; next(); });
  const tasks = { create: async input => { created.push(input); return { id: 'transfer-1', status: 'pending', ...input }; }, list: async () => ({ tasks: [], total: 0, limit: 50, offset: 0 }), get: async id => id === 'transfer-1' ? { id, type: 'local_upload', status: 'interrupted', resumeSupported: true } : null, events: async () => [], chunks: async () => [], requestCancel: async () => ({ task: { id: 'transfer-1', status: 'cancelled' }, running: false }), start: async id => ({ id, status: 'running' }), requeue: async id => ({ id, type: 'sftp_upload', status: 'pending', resumeSupported: true }), updateProgress: async () => ({}) };
  app.use('/api', createTransferRouter({ transfers: tasks, hosts: { get: async id => id === 'host-1' ? { id, enabled: true, os: 'linux' } : null }, writeAuditEntry: (...args) => audits.push(args) }));
  const server = await new Promise(resolve => { const item = app.listen(0, '127.0.0.1', () => resolve(item)); });
  const request = (url, options = {}) => fetch(`http://127.0.0.1:${server.address().port}/api${url}`, { headers: { 'content-type': 'application/json', ...(options.headers || {}) }, ...options }).then(async response => ({ status: response.status, body: await response.json() }));
  try { await run({ request, audits, created }); } finally { await new Promise(resolve => server.close(resolve)); }
}

test('transfer API creates only safe task metadata and records audit identifiers', async () => {
  await withApi(async ({ request, audits, created }) => {
    const rejected = await request('/transfers', { method: 'POST', body: JSON.stringify({ type: 'sftp_upload', hostId: 'host-1', fileName: 'x', sourceName: 'x', totalBytes: 1, password: 'secret' }) });
    assert.equal(rejected.status, 400);
    const response = await request('/transfers', { method: 'POST', body: JSON.stringify({ type: 'local_upload', fileName: 'x', sourceName: 'x', destinationPath: 'docs', totalBytes: 1 }) });
    assert.equal(response.status, 201); assert.equal(JSON.stringify(created[0]).match(/password|ticket|credential|token|localPath/i), null); assert.equal(audits.at(-1)[4].action, 'transfer_create');
  });
});

test('transfer API exposes detail, cancellation, and true resume states', async () => {
  await withApi(async ({ request, audits }) => {
    assert.equal((await request('/transfers/transfer-1')).status, 200);
    assert.equal((await request('/transfers/transfer-1/cancel', { method: 'POST' })).body.task.status, 'cancelled');
    assert.equal((await request('/transfers/transfer-1/resume', { method: 'POST' })).body.task.status, 'pending');
    assert.equal(audits.at(-1)[4].action, 'transfer_resume');
  });
});

test('SFTP resume queues the task before requesting coordinator execution', async () => {
  const calls = [];
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { id: 'admin', username: 'admin', role: 'admin' }; next(); });
  const tasks = { get: async () => ({ id: 'sftp-1', type: 'sftp_upload', status: 'interrupted', resumeSupported: true }), requeue: async () => { calls.push('requeue'); return { id: 'sftp-1', type: 'sftp_upload', status: 'pending' }; } };
  app.use('/api', createTransferRouter({ transfers: tasks, hosts: {}, writeAuditEntry: () => {}, getCoordinator: () => ({ runSftp: id => calls.push(`run:${id}`) }) }));
  const server = await new Promise(resolve => { const item = app.listen(0, '127.0.0.1', () => resolve(item)); });
  try {
    const response = await fetch(`http://127.0.0.1:${server.address().port}/api/transfers/sftp-1/resume`, { method: 'POST', headers: { 'content-type': 'application/json' } });
    assert.equal(response.status, 200); assert.deepEqual(calls, ['requeue', 'run:sftp-1']);
  } finally { await new Promise(resolve => server.close(resolve)); }
});

test('browser progress and completion cannot control SFTP transfer tasks', async () => {
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { id: 'admin', username: 'admin', role: 'admin' }; next(); });
  const tasks = { get: async () => ({ id: 'sftp-1', type: 'sftp_upload', status: 'running', resumeSupported: true }) };
  app.use('/api', createTransferRouter({ transfers: tasks, hosts: {}, writeAuditEntry: () => {} }));
  const server = await new Promise(resolve => { const item = app.listen(0, '127.0.0.1', () => resolve(item)); });
  try {
    const progress = await fetch(`http://127.0.0.1:${server.address().port}/api/transfers/sftp-1/progress`, { method: 'PATCH', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ transferredBytes: 10 }) });
    const complete = await fetch(`http://127.0.0.1:${server.address().port}/api/transfers/sftp-1/complete`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ status: 'success' }) });
    assert.equal(progress.status, 409); assert.equal(complete.status, 409);
  } finally { await new Promise(resolve => server.close(resolve)); }
});

test('public transfer creation rejects SFTP tasks without the ticket-bound upload route', async () => {
  await withApi(async ({ request }) => {
    const response = await request('/transfers', { method: 'POST', body: JSON.stringify({ type: 'sftp_upload', hostId: 'host-1', fileName: 'x', sourceName: 'x', destinationPath: '/srv', totalBytes: 1 }) });
    assert.equal(response.status, 400); assert.equal(response.body.code, 'TRANSFER_SFTP_TICKET_REQUIRED');
  });
});
