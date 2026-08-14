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
const { createMigrationMappingRepository } = require('../repositories/migration-mapping-repository');
const { createSettingsRepository } = require('../repositories/settings-repository');
const { initDatabase, closeDatabase } = require('../db/database');
const createAssetRouter = require('../routes/assets');

const key = Buffer.alloc(32, 7).toString('base64');
async function withAssetApi(run, options = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v12-api-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json'), application: false });
  const store = createAssetRepository(database);
  const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
  const hosts = createHostRepository(database);
  const mappings = createMigrationMappingRepository(database);
  const settings = createSettingsRepository(database);
  const app = express();
  const auditEntries = [];
  app.use(express.json());
  app.use((req, _res, next) => { req.user = { id: 'admin', username: 'admin', role: 'admin' }; next(); });
  app.use('/api', createAssetRouter({
    hosts, credentials, store, mappings, settings,
    writeAuditEntry: (...args) => auditEntries.push(args),
    testConnection: async () => ({ success: true, message: 'connected' }),
    issueConnectionTicket: (_user, _connection, _capability, metadata) => ({ ticket: `ticket-${metadata.purpose}`, expiresAt: Date.now() + 60000 }),
    resolveHostConnection: id => ({ hostId: id, host: '192.0.2.10', port: 22, username: 'root', password: 'secret' }),
    isHostActive: options.isHostActive || (() => false),
    hasActiveSoftwareTask: options.hasActiveSoftwareTask || (async () => false),
  }));
  const server = http.createServer(app);
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const base = `http://127.0.0.1:${server.address().port}/api`;
  const request = async (url, init = {}) => {
    const response = await fetch(`${base}${url}`, { ...init, headers: { 'content-type': 'application/json', ...(init.headers || {}) } });
    return { status: response.status, body: await response.json() };
  };
  try { return await run({ request, store, hosts, credentials, settings, auditEntries, database }); }
  finally { await new Promise(resolve => server.close(resolve)); await closeDatabase(database); }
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
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json'), application: false });
  try {
    const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
    const hosts = createHostRepository(database);
    const credential = await credentials.create({ name: 'ops', type: 'ssh-password', username: 'root', password: 'p@ss' });
    assert.equal(credential.hasPassword, true); assert.equal(Object.hasOwn(credential, 'encryptedPassword'), false);
    const host = await hosts.create({ name: 'web-01', address: '192.0.2.10', credentialId: credential.id });
    await assert.rejects(() => credentials.remove(credential.id), error => error.code === 'CREDENTIAL_IN_USE' && error.usageCount === 1);
    assert.equal((await hosts.get(host.id)).credentialId, credential.id);
    const persisted = await database.get('SELECT encrypted_password AS encryptedPassword FROM credentials WHERE id = ?', [credential.id]);
    assert.equal(JSON.parse(persisted.encryptedPassword).algorithm, 'aes-256-gcm');
    assert.equal(JSON.stringify(await credentials.list()).includes('ciphertext'), false);
  } finally { await closeDatabase(database); }
});

test('atomic asset creation serializes concurrent writes without losing records', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v12-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json'), application: false });
  try {
    const store = createAssetRepository(database); const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key }); const hosts = createHostRepository(database);
    await Promise.all(['a', 'b'].map(name => store.transaction(async tx => { const credential = await credentials.create({ name, type: 'ssh-password', username: 'root', password: name }, tx); return hosts.create({ name, address: `${name}.example`, credentialId: credential.id }, tx); })));
    assert.equal((await hosts.list()).length, 2);
    assert.equal((await credentials.list()).length, 2);
  } finally { await closeDatabase(database); }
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

test('host deletion rejects an active software deployment task', async () => {
  let activeHostId = '';
  await withAssetApi(async ({ request }) => {
    const created = await request('/hosts', { method: 'POST', body: JSON.stringify({ name: 'deploy-01', address: '192.0.2.11', credential: { name: 'deploy', type: 'ssh-password', username: 'root', password: 'secret' } }) });
    activeHostId = created.body.host.id;
    const removed = await request(`/hosts/${activeHostId}`, { method: 'DELETE' });
    assert.equal(removed.status, 409);
    assert.equal(removed.body.code, 'HOST_IN_USE');
  }, { hasActiveSoftwareTask: async (id, tx) => id === activeHostId && Boolean(tx) });
});

test('panel settings use SQLite persistence and reject sensitive fields', async () => {
  await withAssetApi(async ({ request, settings }) => {
    const defaults = await request('/settings/panel');
    assert.equal(defaults.status, 200);
    assert.deepEqual(defaults.body.settings, {
      defaultDir: '', terminalFontSize: 14, toastDuration: 3500, monitorInterval: 10000, monitorSampleIntervalSeconds: 60, monitorRetentionDays: 7, monitorMaxConcurrency: 5, alertHistoryRetentionDays: 90, notificationHistoryRetentionDays: 30, softwareTaskMaxConcurrency: 2, softwareTaskTimeoutSeconds: 1800, softwareTaskRetentionDays: 90, softwareTaskLogRetentionDays: 30,
    });

    const saved = await request('/settings/panel', {
      method: 'PUT',
      body: JSON.stringify({
        defaultDir: '/srv/apps', terminalFontSize: 40, toastDuration: 500, monitorInterval: 999999, monitorSampleIntervalSeconds: 2, monitorRetentionDays: 999, monitorMaxConcurrency: 99,
      }),
    });
    assert.equal(saved.status, 200);
    assert.deepEqual(saved.body.settings, {
      defaultDir: '/srv/apps', terminalFontSize: 20, toastDuration: 1000, monitorInterval: 300000, monitorSampleIntervalSeconds: 30, monitorRetentionDays: 90, monitorMaxConcurrency: 20, alertHistoryRetentionDays: 90, notificationHistoryRetentionDays: 30, softwareTaskMaxConcurrency: 2, softwareTaskTimeoutSeconds: 1800, softwareTaskRetentionDays: 90, softwareTaskLogRetentionDays: 30,
    });
    assert.equal((await settings.get('ui.defaultDir')).value, '/srv/apps');

    const rejected = await request('/settings/panel', {
      method: 'PUT', body: JSON.stringify({ apiKey: 'not-allowed' }),
    });
    assert.equal(rejected.status, 400);
    assert.equal(rejected.body.success, false);
  });
});

test('software, upload and remote desktop tickets are issued as one-time capabilities', async () => {
  const issued = [];
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v12-ticket-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json'), application: false });
  const store = createAssetRepository(database); const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key }); const hosts = createHostRepository(database); const mappings = createMigrationMappingRepository(database);
  const credential = await credentials.create({ name: 'ops', type: 'ssh-password', username: 'root', password: 'secret' });
  const host = await hosts.create({ name: 'web-01', address: '192.0.2.10', credentialId: credential.id });
  const router = createAssetRouter({ hosts, credentials, store, mappings, writeAuditEntry: () => {}, testConnection: async () => ({ success: true }), resolveHostConnection: async () => ({ host: '192.0.2.10', username: 'root', password: 'secret' }), issueConnectionTicket: (_user, _connection, _capability, metadata) => { issued.push(metadata); return { ticket: 'ticket', expiresAt: Date.now() + 60000 }; } });
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { id: 'admin', username: 'admin', role: 'admin' }; next(); }); app.use('/api', router);
  const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    for (const purpose of ['software', 'upload', 'remote-desktop']) await fetch(`http://127.0.0.1:${server.address().port}/api/hosts/${host.id}/tickets`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ purpose }) });
  } finally { await new Promise(resolve => server.close(resolve)); await closeDatabase(database); }
  assert.deepEqual(issued.map(item => [item.purpose, item.oneTime]), [['software', true], ['upload', true], ['remote-desktop', true]]);
});
