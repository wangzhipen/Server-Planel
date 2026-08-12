'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const os = require('os');
const path = require('path');
const fs = require('fs');
const express = require('express');
const http = require('http');
const { encryptCredentialSecret, decryptCredentialSecret } = require('../services/credential-crypto');
const { credentialKey } = require('../services/credential-crypto');
const { createAssetRepository } = require('../repositories/asset-repository');
const { createCredentialRepository } = require('../repositories/credential-repository');
const { createHostRepository } = require('../repositories/host-repository');
const createAssetRouter = require('../routes/assets');

const key = Buffer.alloc(32, 7).toString('base64');
async function withAssetApi(run, options = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v12-api-'));
  const store = createAssetRepository({ dataDir: dir });
  const credentials = createCredentialRepository(store, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
  const hosts = createHostRepository(store);
  const app = express();
  const auditEntries = [];
  app.use(express.json());
  app.use((req, _res, next) => { req.user = { username: 'admin' }; next(); });
  app.use('/api', createAssetRouter({
    hosts, credentials, store,
    writeAuditEntry: (...args) => auditEntries.push(args),
    testConnection: async () => ({ success: true, message: 'connected' }),
    issueConnectionTicket: (_user, _connection, _capability, metadata) => ({ ticket: `ticket-${metadata.purpose}`, expiresAt: Date.now() + 60000 }),
    resolveHostConnection: id => ({ hostId: id, host: '192.0.2.10', port: 22, username: 'root', password: 'secret' }),
    isHostActive: options.isHostActive || (() => false),
  }));
  const server = http.createServer(app);
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const base = `http://127.0.0.1:${server.address().port}/api`;
  const request = async (url, init = {}) => {
    const response = await fetch(`${base}${url}`, { ...init, headers: { 'content-type': 'application/json', ...(init.headers || {}) } });
    return { status: response.status, body: await response.json() };
  };
  try { return await run({ request, store, hosts, credentials, auditEntries }); }
  finally { await new Promise(resolve => server.close(resolve)); }
}
test('credential encryption authenticates and uses a fresh IV', () => {
  const env = { PANEL_CREDENTIAL_ENCRYPTION_KEY: key };
  const first = encryptCredentialSecret('secret', env); const second = encryptCredentialSecret('secret', env);
  assert.notDeepEqual(first, second); assert.equal(decryptCredentialSecret(first, env), 'secret');
  assert.throws(() => decryptCredentialSecret(first, { PANEL_CREDENTIAL_ENCRYPTION_KEY: Buffer.alloc(32, 8).toString('base64') }));
  const tampered = { ...first, tag: Buffer.alloc(16).toString('base64') }; assert.throws(() => decryptCredentialSecret(tampered, env));
});

test('credential encryption rejects empty and invalid key material', () => {
  assert.throws(() => credentialKey({}), /required/);
  assert.throws(() => credentialKey({ PANEL_CREDENTIAL_ENCRYPTION_KEY: Buffer.alloc(16).toString('base64') }), /32-byte/);
  assert.equal(encryptCredentialSecret('', { PANEL_CREDENTIAL_ENCRYPTION_KEY: key }), null);
});

test('asset repositories expose metadata and protect credential references', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v12-'));
  const store = createAssetRepository({ dataDir: dir });
  const credentials = createCredentialRepository(store, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
  const hosts = createHostRepository(store);
  const credential = await credentials.create({ name: 'ops', type: 'ssh-password', username: 'root', password: 'p@ss' });
  assert.equal(credential.hasPassword, true); assert.equal(Object.hasOwn(credential, 'encryptedPassword'), false);
  const host = await hosts.create({ name: 'web-01', address: '192.0.2.10', credentialId: credential.id });
  await assert.rejects(() => credentials.remove(credential.id), error => error.code === 'CREDENTIAL_IN_USE' && error.usageCount === 1);
  assert.equal(hosts.get(host.id).credentialId, credential.id);
  const persisted = JSON.parse(fs.readFileSync(store.file, 'utf8'));
  assert.equal(persisted.credentials[0].encryptedPassword.algorithm, 'aes-256-gcm');
  assert.equal(JSON.stringify(credentials.list()).includes('ciphertext'), false);
});

test('atomic asset creation serializes concurrent writes without losing records', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v12-'));
  const store = createAssetRepository({ dataDir: dir });
  const credentials = createCredentialRepository(store, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
  const hosts = createHostRepository(store);
  await Promise.all(['a', 'b'].map(name => store.mutate(data => {
    const credential = credentials.createInData(data, { name, type: 'ssh-password', username: 'root', password: name });
    return hosts.createInData(data, { name, address: `${name}.example`, credentialId: credential.id });
  })));
  assert.equal(hosts.list().length, 2);
  assert.equal(credentials.list().length, 2);
});

test('asset API migration is idempotent and public responses never expose credential blobs', async () => {
  await withAssetApi(async ({ request }) => {
    const payload = { legacyHostId: 'legacy-1', host: { name: 'web-01', address: '192.0.2.10' }, credential: { name: 'ops', type: 'ssh-password', username: 'root', password: 'secret' } };
    const first = await request('/migrations/browser-hosts', { method: 'POST', body: JSON.stringify(payload) });
    const second = await request('/migrations/browser-hosts', { method: 'POST', body: JSON.stringify(payload) });
    assert.equal(first.status, 201);
    assert.equal(second.status, 200);
    assert.equal(second.body.hostId, first.body.hostId);
    assert.equal(second.body.credentialId, first.body.credentialId);
    const hosts = await request('/hosts');
    const credentials = await request('/credentials');
    const response = { hosts: hosts.body, credentials: credentials.body };
    const forbiddenKeys = new Set(['encryptedPassword', 'encryptedPrivateKey', 'ciphertext', 'iv', 'tag']);
    const inspect = value => {
      if (!value || typeof value !== 'object') return;
      for (const [name, nested] of Object.entries(value)) {
        assert.equal(forbiddenKeys.has(name), false, name);
        if (typeof nested === 'string') assert.notEqual(nested, 'secret');
        else inspect(nested);
      }
    };
    inspect(response);
  });
});

test('host deletion rejects an active terminal session', async () => {
  let activeHostId = '';
  await withAssetApi(async ({ request, auditEntries }) => {
    const created = await request('/hosts', { method: 'POST', body: JSON.stringify({ name: 'web-01', address: '192.0.2.10', credential: { name: 'ops', type: 'ssh-password', username: 'root', password: 'secret' } }) });
    activeHostId = created.body.host.id;
    const removed = await request(`/hosts/${activeHostId}`, { method: 'DELETE' });
    assert.equal(removed.status, 409);
    assert.equal(removed.body.code, 'HOST_SESSION_ACTIVE');
    assert.equal(auditEntries.at(-1)[3], 'failed');
    assert.equal(auditEntries.at(-1)[4].action, 'host.delete');
    assert.equal(auditEntries.at(-1)[4].hostId, activeHostId);
  }, { isHostActive: id => id === activeHostId });
});

test('software, upload and remote desktop tickets are issued as one-time capabilities', async () => {
  const issued = [];
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v12-ticket-'));
  const store = createAssetRepository({ dataDir: dir });
  const credentials = createCredentialRepository(store, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
  const hosts = createHostRepository(store);
  const credential = await credentials.create({ name: 'ops', type: 'ssh-password', username: 'root', password: 'secret' });
  const host = await hosts.create({ name: 'web-01', address: '192.0.2.10', credentialId: credential.id });
  const router = createAssetRouter({ hosts, credentials, store, writeAuditEntry: () => {}, testConnection: async () => ({ success: true }), resolveHostConnection: () => ({ host: '192.0.2.10', username: 'root', password: 'secret' }), issueConnectionTicket: (_user, _connection, _capability, metadata) => { issued.push(metadata); return { ticket: 'ticket', expiresAt: Date.now() + 60000 }; } });
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { username: 'admin' }; next(); }); app.use('/api', router);
  const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    for (const purpose of ['software', 'upload', 'remote-desktop']) await fetch(`http://127.0.0.1:${server.address().port}/api/hosts/${host.id}/tickets`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ purpose }) });
  } finally { await new Promise(resolve => server.close(resolve)); }
  assert.deepEqual(issued.map(item => [item.purpose, item.oneTime]), [['software', true], ['upload', true], ['remote-desktop', true]]);
});
