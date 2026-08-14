'use strict';

/** V3.0.8 authentication identity and Host access isolation contracts. */
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const os = require('os');
const path = require('path');
const express = require('express');
const http = require('http');
const { initDatabase, closeDatabase } = require('../db/database');
const { signToken, verifyToken, authMiddleware } = require('../middleware/auth');
const { createAssetRepository } = require('../repositories/asset-repository');
const { createCredentialRepository } = require('../repositories/credential-repository');
const { createHostRepository } = require('../repositories/host-repository');
const { createUserRepository } = require('../repositories/user-repository');
const { createUserAccessService } = require('../services/user-access-service');
const { createHostAccessResolver } = require('../services/host-access-resolver');
const createAssetRouter = require('../routes/assets');
const createAuthRouter = require('../routes/auth');
const { createHostAccessMiddleware, requestHostId } = require('../services/host-access-resolver');

const key = Buffer.alloc(32, 17).toString('base64');

async function fixture(run) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v308-access-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), application: false });
  try {
    const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
    const hosts = createHostRepository(database);
    const users = createUserRepository(database);
    const access = createUserAccessService({ users });
    const resolver = createHostAccessResolver({ hosts, access });
    const credential = await credentials.create({ name: 'test', type: 'ssh-password', username: 'root', password: 'secret' });
    const hostA = await hosts.create({ name: 'direct-a', address: '192.0.2.10', credentialId: credential.id });
    const hostB = await hosts.create({ name: 'agent-b', address: '192.0.2.11', connectionMode: 'agent', credentialId: credential.id });
    await run({ database, users, access, resolver, hostA, hostB });
  } finally { await closeDatabase(database); }
}

test('admin sees every Host while member sees only explicitly assigned Hosts', async () => {
  await fixture(async ({ users, resolver, hostA, hostB }) => {
    const member = await users.create({ username: 'member-one', role: 'member', password: 'Member-Test-123!' });
    await users.assignHosts(member.id, [hostB.id]);
    assert.deepEqual((await resolver.listAccessible({ id: 'admin', username: 'admin', role: 'admin' })).map(host => host.id).sort(), [hostA.id, hostB.id].sort());
    assert.deepEqual((await resolver.listAccessible(member)).map(host => host.id), [hostB.id]);
    assert.equal(await resolver.canAccess(member, hostA.id), false);
    assert.equal(await resolver.canAccess(member, hostB.id), true);
  });
});

test('member without mappings gets an empty accessible Host list', async () => {
  await fixture(async ({ users, resolver }) => {
    const member = await users.create({ username: 'member-empty', role: 'member', password: 'Member-Test-456!' });
    assert.deepEqual(await resolver.listAccessible(member), []);
  });
});

test('member JWT can authenticate but Host HTTP access remains assignment-scoped', async () => {
  await fixture(async ({ database, users, resolver, hostA, hostB }) => {
    const member = await users.create({ username: 'member-http', role: 'member', password: 'Member-Http-123!' });
    await users.assignHosts(member.id, [hostB.id]);
    const token = signToken(member.username, member.role, member.id);
    assert.equal(verifyToken(token).role, 'member');
    const app = express(); app.use(express.json()); app.use(authMiddleware);
    app.use(createAssetRouter({
      hosts: createHostRepository(database),
      credentials: createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key }),
      store: createAssetRepository(database), mappings: { get: async () => null }, settings: { list: async () => [], setMany: async () => {} },
      hostAccessResolver: resolver, writeAuditEntry: () => {}, testConnection: async () => ({ success: true }),
      issueConnectionTicket: () => ({ ticket: 'test', expiresAt: Date.now() + 1000 }), resolveHostConnection: async () => ({}),
    }));
    const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    const request = async (pathname, init = {}) => {
      const response = await fetch(`http://127.0.0.1:${server.address().port}${pathname}`, { ...init, headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json', ...(init.headers || {}) } });
      return { status: response.status, body: await response.json() };
    };
    try {
      const list = await request('/hosts'); assert.equal(list.status, 200); assert.deepEqual(list.body.hosts.map(host => host.id), [hostB.id]);
      const denied = await request(`/hosts/${hostA.id}`); assert.equal(denied.status, 403); assert.equal(denied.body.code, 'HOST_ACCESS_DENIED');
      const create = await request('/hosts', { method: 'POST', body: JSON.stringify({}) }); assert.equal(create.status, 403);
    } finally { await new Promise(resolve => server.close(resolve)); }
  });
});

test('member login and auth identity bootstrap use the canonical user service', async () => {
  await fixture(async ({ users, access, hostB }) => {
    const member = await users.create({ username: 'member-login', role: 'member', password: 'Member-Login-123!' });
    await users.assignHosts(member.id, [hostB.id]);
    const app = express(); app.use(express.json()); app.use('/api/auth', createAuthRouter({ getUserAccessService: () => access }));
    const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    try {
      const loginResponse = await fetch(`http://127.0.0.1:${server.address().port}/api/auth/login`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ username: member.username, password: 'Member-Login-123!' }) });
      const login = await loginResponse.json(); assert.equal(loginResponse.status, 200); assert.equal(login.role, 'member'); assert.ok(login.token);
      const meResponse = await fetch(`http://127.0.0.1:${server.address().port}/api/auth/me`, { headers: { authorization: `Bearer ${login.token}` } });
      const me = await meResponse.json(); assert.equal(meResponse.status, 200); assert.deepEqual({ id: me.id, username: me.username, role: me.role }, { id: member.id, username: member.username, role: 'member' });
    } finally { await new Promise(resolve => server.close(resolve)); }
  });
});

test('member can change its SQLite password without affecting Host assignments', async () => {
  await fixture(async ({ users, access, hostB }) => {
    const member = await users.create({ username: 'member-password', role: 'member', password: 'Member-Old-123!' });
    await users.assignHosts(member.id, [hostB.id]);
    const app = express(); app.use(express.json()); app.use('/api/auth', createAuthRouter({ getUserAccessService: () => access }));
    const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    try {
      const login = await fetch(`http://127.0.0.1:${server.address().port}/api/auth/login`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ username: member.username, password: 'Member-Old-123!' }) });
      const token = (await login.json()).token; assert.equal(login.status, 200);
      const changed = await fetch(`http://127.0.0.1:${server.address().port}/api/auth/change-password`, { method: 'POST', headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' }, body: JSON.stringify({ currentPassword: 'Member-Old-123!', newPassword: 'Member-New-456!' }) });
      assert.equal(changed.status, 200);
      assert.equal(await users.authenticate(member.username, 'Member-Old-123!'), null);
      assert.equal((await users.authenticate(member.username, 'Member-New-456!')).id, member.id);
      assert.deepEqual(await users.hostIds(member.id), [hostB.id]);
    } finally { await new Promise(resolve => server.close(resolve)); }
  });
});

test('Host access middleware rejects a batch containing an unassigned Host', async () => {
  await fixture(async ({ users, resolver, hostA, hostB }) => {
    const member = await users.create({ username: 'member-batch', role: 'member', password: 'Member-Batch-123!' });
    await users.assignHosts(member.id, [hostB.id]);
    const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = member; next(); });
    app.use(createHostAccessMiddleware(() => resolver));
    app.post('/test-connections', (req, res) => res.json({ success: true }));
    const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    try {
      const response = await fetch(`http://127.0.0.1:${server.address().port}/test-connections`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ hostIds: [hostB.id, hostA.id] }) });
      const body = await response.json(); assert.equal(response.status, 403); assert.equal(body.code, 'HOST_ACCESS_DENIED');
    } finally { await new Promise(resolve => server.close(resolve)); }
  });
});

test('invalid encoded Host path never throws during authorization parsing', () => {
  assert.equal(requestHostId({ path: '/hosts/%E0%A4%A', body: {}, query: {}, get: () => '' }), '');
});
