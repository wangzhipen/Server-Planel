'use strict';

/** Software REST probes must consume a Host-bound purpose ticket before SSH work. */
const express = require('express');
const http = require('http');
const test = require('node:test');
const assert = require('node:assert/strict');
const createSoftwareRouter = require('../routes/software');

test('software compatibility rejects missing and mismatched connection tickets', async () => {
  const calls = [];
  const app = express();
  app.use(express.json());
  app.use((req, _res, next) => { req.user = { username: 'admin' }; next(); });
  app.use('/api', createSoftwareRouter({ getVerifiedConnection: (_user, ticket, requested, capability) => {
    calls.push({ ticket, requested, capability });
    throw new Error('Ticket purpose mismatch');
  } }));
  const server = http.createServer(app);
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const url = `http://127.0.0.1:${server.address().port}/api/software/compatibility`;
  try {
    const missing = await fetch(url, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ hostId: 'host-1', softwareId: 'redis', targetDir: '/opt/apps' }) });
    assert.equal(missing.status, 403);
    assert.equal(calls.length, 0);
    const mismatch = await fetch(url, { method: 'POST', headers: { 'content-type': 'application/json', 'x-connection-ticket': 'wrong' }, body: JSON.stringify({ hostId: 'host-1', softwareId: 'redis', targetDir: '/opt/apps' }) });
    assert.equal(mismatch.status, 403);
    assert.deepEqual(calls[0], { ticket: 'wrong', requested: { hostId: 'host-1', purpose: 'software' }, capability: 'ssh' });
  } finally { await new Promise(resolve => server.close(resolve)); }
});
