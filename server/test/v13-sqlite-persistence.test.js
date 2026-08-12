'use strict';

/** V1.3 SQLite persistence behavior for core configuration assets. */
const assert = require('node:assert/strict');
const fs = require('fs');
const os = require('os');
const path = require('path');
const test = require('node:test');

const { initDatabase, closeDatabase, migrateLegacyAssets } = require('../db/database');
const { createHostRepository } = require('../repositories/host-repository');
const { createCredentialRepository } = require('../repositories/credential-repository');
const { createSettingsRepository } = require('../repositories/settings-repository');
const { createMigrationMappingRepository } = require('../repositories/migration-mapping-repository');

const key = Buffer.alloc(32, 19).toString('base64');
function testPaths(name) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), `panel-v13-${name}-`));
  return { dir, dbPath: path.join(dir, 'panel.db'), legacyPath: path.join(dir, 'host-assets.json') };
}

async function openDatabase(paths) {
  return initDatabase({ dbPath: paths.dbPath, dataDir: paths.dir, legacyAssetPath: paths.legacyPath });
}

test('fresh SQLite database enables durable core schema and required indexes', async () => {
  const paths = testPaths('schema');
  const database = await openDatabase(paths);
  try {
    assert.equal((await database.get('PRAGMA foreign_keys')).foreign_keys, 1);
    assert.equal((await database.get('PRAGMA journal_mode')).journal_mode, 'wal');
    assert.deepEqual((await database.all("SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('schema_migrations', 'data_migrations', 'credentials', 'hosts', 'settings', 'migration_mappings') ORDER BY name")).map(row => row.name), ['credentials', 'data_migrations', 'hosts', 'migration_mappings', 'schema_migrations', 'settings']);
    assert.deepEqual(await database.get('SELECT version, name FROM schema_migrations WHERE version = ?', [1]), { version: 1, name: 'v1.3-core-schema' });
    const indexes = await database.all("SELECT name FROM sqlite_master WHERE type = 'index' AND name IN ('idx_hosts_name', 'idx_hosts_address', 'idx_hosts_credential_id', 'idx_credentials_name', 'idx_migration_mappings_source') ORDER BY name");
    assert.equal(indexes.length, 5);
  } finally { await closeDatabase(database); }
});

test('V1.3 core database upgrades to the V1.4 monitoring schema without changing existing assets', async () => {
  const paths = testPaths('v14-upgrade');
  const database = await openDatabase(paths);
  try {
    const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
    const hosts = createHostRepository(database);
    const settings = createSettingsRepository(database);
    const mappings = createMigrationMappingRepository(database);
    const credential = await credentials.create({ id: 'v13-credential', name: 'ops', type: 'ssh-password', username: 'root', password: 'test-secret' });
    await hosts.create({ id: 'v13-host', name: 'app-01', address: '192.0.2.61', credentialId: credential.id });
    await settings.set('ui.defaultDir', '/srv/apps');
    await mappings.create({ sourceType: 'legacy_browser_host', sourceId: 'v13-source', targetType: 'host', targetId: 'v13-host' });
    await database.run('DELETE FROM schema_migrations WHERE version = ?', [2]);
    await database.exec('DROP TABLE monitor_events; DROP TABLE monitor_disk_samples; DROP TABLE monitor_samples;');
  } finally { await closeDatabase(database); }
  const upgraded = await openDatabase(paths);
  try {
    assert.deepEqual(await upgraded.get('SELECT version, name FROM schema_migrations WHERE version = ?', [2]), { version: 2, name: 'v1.4-monitoring-schema' });
    assert.equal((await upgraded.get('SELECT name FROM hosts WHERE id = ?', ['v13-host'])).name, 'app-01');
    assert.equal((await upgraded.get('SELECT username FROM credentials WHERE id = ?', ['v13-credential'])).username, 'root');
    assert.equal((await upgraded.get('SELECT value FROM settings WHERE key = ?', ['ui.defaultDir'])).value, '/srv/apps');
    assert.equal((await upgraded.get('SELECT target_id AS targetId FROM migration_mappings WHERE source_id = ?', ['v13-source'])).targetId, 'v13-host');
    assert.equal((await upgraded.get("SELECT COUNT(*) AS count FROM sqlite_master WHERE type = 'table' AND name IN ('monitor_samples', 'monitor_disk_samples', 'monitor_events')")).count, 3);
  } finally { await closeDatabase(upgraded); }
});

test('V1.2 JSON assets migrate once with stable IDs, backup, and no credential plaintext', async () => {
  const paths = testPaths('legacy');
  const encryptedPassword = { version: 1, algorithm: 'aes-256-gcm', iv: 'aXY=', ciphertext: 'ciphertext-payload', tag: 'dGFn' };
  const legacy = {
    credentials: [{ id: 'cred-v12', name: 'ops', type: 'ssh-password', username: 'root', encryptedPassword, encryptedPrivateKey: null, encryptionVersion: 1, createdAt: '2026-08-01T00:00:00.000Z', updatedAt: '2026-08-02T00:00:00.000Z' }],
    hosts: [{ id: 'host-v12', name: 'web-01', address: '192.0.2.44', sshPort: 22, rdpPort: 3389, os: 'linux', environment: 'physical', monitorType: 'ssh', credentialId: 'cred-v12', enabled: true, createdAt: '2026-08-01T00:00:00.000Z', updatedAt: '2026-08-02T00:00:00.000Z', migrationSourceId: 'browser-host-v12' }],
  };
  fs.writeFileSync(paths.legacyPath, JSON.stringify(legacy), 'utf8');
  const database = await openDatabase(paths);
  try {
    assert.equal((await database.get('SELECT id, credential_id AS credentialId FROM hosts WHERE id = ?', ['host-v12'])).credentialId, 'cred-v12');
    assert.deepEqual(JSON.parse((await database.get('SELECT encrypted_password AS encryptedPassword FROM credentials WHERE id = ?', ['cred-v12'])).encryptedPassword), encryptedPassword);
    assert.equal((await database.get('SELECT target_id AS targetId FROM migration_mappings WHERE source_type = ? AND source_id = ?', ['legacy_browser_host', 'browser-host-v12'])).targetId, 'host-v12');
    assert.equal(fs.existsSync(`${paths.legacyPath}.bak-v1.3`), true);
    assert.equal(fs.readFileSync(paths.legacyPath, 'utf8'), JSON.stringify(legacy));
    assert.equal((await database.get('SELECT COUNT(*) AS count FROM data_migrations WHERE name = ?', ['v1.2-json-to-sqlite'])).count, 1);
    assert.equal((await database.get('SELECT encrypted_password AS value FROM credentials WHERE id = ?', ['cred-v12'])).value.includes('SuperSecret-Test-123'), false);
  } finally { await closeDatabase(database); }
  const reopened = await openDatabase(paths);
  try { assert.equal((await reopened.get('SELECT COUNT(*) AS count FROM hosts')).count, 1); }
  finally { await closeDatabase(reopened); }
});

test('SQLite repositories keep public metadata separate from encrypted credential records after reopen', async () => {
  const paths = testPaths('repositories');
  let database = await openDatabase(paths);
  const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
  const hosts = createHostRepository(database);
  const settings = createSettingsRepository(database);
  const mappings = createMigrationMappingRepository(database);
  let hostId;
  try {
    const credential = await credentials.create({ id: 'cred-1', name: 'deploy', type: 'ssh-password', username: 'root', password: 'SuperSecret-Test-123' });
    const host = await hosts.create({ id: 'host-1', name: 'api-01', address: '192.0.2.55', credentialId: credential.id });
    hostId = host.id;
    await settings.set('ui.defaultDir', '/opt/panel');
    await mappings.create({ sourceType: 'legacy_browser_host', sourceId: 'legacy-api-01', targetType: 'host', targetId: host.id });
    assert.equal(credential.hasPassword, true);
    assert.equal(JSON.stringify(await credentials.list()).includes('SuperSecret-Test-123'), false);
    assert.equal(JSON.stringify(await credentials.list()).includes('ciphertext'), false);
    assert.equal((await hosts.get(host.id)).enabled, true);
    assert.equal((await settings.get('ui.defaultDir')).value, '/opt/panel');
    assert.equal((await mappings.get('legacy_browser_host', 'legacy-api-01')).targetId, host.id);
    const raw = await database.get('SELECT encrypted_password AS encryptedPassword FROM credentials WHERE id = ?', [credential.id]);
    assert.equal(raw.encryptedPassword.includes('SuperSecret-Test-123'), false);
    assert.equal(JSON.parse(raw.encryptedPassword).ciphertext.length > 0, true);
  } finally { await closeDatabase(database); }
  database = await openDatabase(paths);
  try {
    const reopenedHosts = createHostRepository(database);
    const reopenedSettings = createSettingsRepository(database);
    assert.equal((await reopenedHosts.get(hostId)).name, 'api-01');
    assert.equal((await reopenedSettings.get('ui.defaultDir')).value, '/opt/panel');
  } finally { await closeDatabase(database); }
});

test('settings repository persists only approved non-sensitive configuration keys', async () => {
  const paths = testPaths('settings');
  const database = await openDatabase(paths);
  try {
    const settings = createSettingsRepository(database);
    await settings.set('ui.toastDuration', '4200');
    assert.equal((await settings.get('ui.toastDuration')).value, '4200');
    await assert.rejects(() => settings.set('ai.apiKey', 'not-allowed'), /Setting is invalid/);
    await assert.rejects(() => settings.set('credential.password', 'not-allowed'), /Setting is invalid/);
  } finally { await closeDatabase(database); }
});

test('invalid legacy JSON fails migration without marking it complete or replacing the source', async () => {
  const paths = testPaths('invalid');
  const invalid = '{invalid-json';
  fs.writeFileSync(paths.legacyPath, invalid, 'utf8');
  await assert.rejects(() => openDatabase(paths), /Legacy Host asset data is unreadable/);
  assert.equal(fs.readFileSync(paths.legacyPath, 'utf8'), invalid);
  assert.equal(fs.existsSync(`${paths.legacyPath}.bak-v1.3`), true);
});

test('invalid legacy Host rolls back the entire SQLite import while preserving the source and backup', async () => {
  const paths = testPaths('rollback');
  const legacy = { credentials: [{ id: 'cred-valid', name: 'ops', type: 'ssh-password', username: 'root', encryptedPassword: { version: 1, algorithm: 'aes-256-gcm', iv: 'aXY=', ciphertext: 'cipher', tag: 'dGFn' }, encryptionVersion: 1, createdAt: '2026-08-01T00:00:00.000Z', updatedAt: '2026-08-01T00:00:00.000Z' }], hosts: [{ id: 'host-invalid', name: '', address: '192.0.2.80', credentialId: 'cred-valid' }] };
  fs.writeFileSync(paths.legacyPath, JSON.stringify(legacy), 'utf8');
  await assert.rejects(() => openDatabase(paths), /Legacy Host data is invalid/);
  const native = await initDatabase({ dbPath: paths.dbPath, dataDir: paths.dir, legacyAssetPath: path.join(paths.dir, 'no-legacy-assets.json'), application: false });
  try {
    assert.equal((await native.get('SELECT COUNT(*) AS count FROM credentials')).count, 0);
    assert.equal((await native.get('SELECT COUNT(*) AS count FROM hosts')).count, 0);
  } finally { await closeDatabase(native); }
  assert.equal(fs.readFileSync(paths.legacyPath, 'utf8'), JSON.stringify(legacy));
  assert.equal(fs.existsSync(`${paths.legacyPath}.bak-v1.3`), true);
});

test('database path cannot escape the configured data directory', async () => {
  const paths = testPaths('path');
  await assert.rejects(() => initDatabase({ dataDir: paths.dir, dbPath: path.join(path.dirname(paths.dir), 'outside.db'), application: false }), /must remain inside PANEL_DATA_DIR/);
});

test('queued reads cannot observe or join an active SQLite transaction', async () => {
  const paths = testPaths('transaction-isolation');
  const database = await openDatabase(paths);
  let releaseTransaction;
  const release = new Promise(resolve => { releaseTransaction = resolve; });
  let transactionStarted;
  const started = new Promise(resolve => { transactionStarted = resolve; });
  try {
    const transaction = database.transaction(async tx => {
      await tx.run('INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)', ['ui.transactionTest', 'pending', new Date().toISOString()]);
      transactionStarted();
      await release;
    });
    await started;
    let readFinished = false;
    const queuedRead = database.get('SELECT value FROM settings WHERE key = ?', ['ui.transactionTest']).then(row => { readFinished = true; return row; });
    await Promise.resolve();
    assert.equal(readFinished, false);
    releaseTransaction();
    await transaction;
    assert.equal((await queuedRead).value, 'pending');
  } finally { await closeDatabase(database); }
});

test('legacy ID conflicts roll back the import and do not mark migration complete', async () => {
  const paths = testPaths('conflict');
  const database = await openDatabase(paths);
  const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key });
  const legacy = {
    credentials: [{ id: 'credential-conflict', name: 'legacy', type: 'ssh-password', username: 'root', encryptedPassword: { version: 1, algorithm: 'aes-256-gcm', iv: 'aXY=', ciphertext: 'legacy-ciphertext', tag: 'dGFn' }, encryptionVersion: 1 }],
    hosts: [{ id: 'legacy-host', name: 'legacy-host', address: '192.0.2.77', credentialId: 'credential-conflict' }],
  };
  try {
    await credentials.create({ id: 'credential-conflict', name: 'existing', type: 'ssh-password', username: 'root', password: 'existing-secret' });
    await database.run('UPDATE data_migrations SET name = ? WHERE name = ?', ['test-no-legacy-migration', 'v1.2-json-to-sqlite']);
    fs.writeFileSync(paths.legacyPath, JSON.stringify(legacy), 'utf8');
    await assert.rejects(() => migrateLegacyAssets(database, paths.legacyPath), error => error.code === 'DATABASE_UNAVAILABLE');
    assert.equal((await database.get('SELECT COUNT(*) AS count FROM credentials')).count, 1);
    assert.equal((await database.get('SELECT COUNT(*) AS count FROM hosts')).count, 0);
    assert.equal((await database.get('SELECT COUNT(*) AS count FROM data_migrations WHERE name = ?', ['v1.2-json-to-sqlite'])).count, 0);
    assert.equal(fs.readFileSync(paths.legacyPath, 'utf8'), JSON.stringify(legacy));
    assert.equal(fs.existsSync(`${paths.legacyPath}.bak-v1.3`), true);
  } finally { await closeDatabase(database); }
});
