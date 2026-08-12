'use strict';

/** V1.4B SQLite schema, secret storage, and retention behavior. */
const assert = require('node:assert/strict');
const fs = require('fs');
const os = require('os');
const path = require('path');
const test = require('node:test');
const { initDatabase, closeDatabase } = require('../db/database');
const { createHostRepository } = require('../repositories/host-repository');
const { createCredentialRepository } = require('../repositories/credential-repository');
const { createAlertingRepository } = require('../repositories/alerting-repository');
const { encryptApplicationSecret } = require('../services/credential-crypto');

const encryptionKey = Buffer.alloc(32, 23).toString('base64');
function pathsFor(name) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), `panel-v14b-${name}-`));
  return { dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json') };
}

async function setup(name) {
  const database = await initDatabase({ ...pathsFor(name), application: false });
  const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: encryptionKey });
  const hosts = createHostRepository(database);
  const credential = await credentials.create({ id: 'credential-a', name: 'ops', type: 'ssh-password', username: 'root', password: 'Credential-Test-123' });
  const host = await hosts.create({ id: 'host-a', name: 'web-01', address: '192.0.2.10', credentialId: credential.id });
  return { database, host, alerts: createAlertingRepository(database) };
}

test('V1.4B migration preserves existing assets and stores webhook secrets encrypted', async () => {
  const { database, alerts, host } = await setup('schema');
  try {
    assert.deepEqual(await database.get('SELECT version, name FROM schema_migrations WHERE version = ?', [3]), { version: 3, name: 'v1.4b-alerting-schema' });
    const tables = await database.all("SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('notification_channels', 'alert_rules', 'alert_instances', 'alert_events', 'notification_deliveries') ORDER BY name");
    assert.equal(tables.length, 5);
    const secret = 'WebhookSecret-Test-123';
    const channel = await alerts.createChannel({ name: 'Ops webhook', url: 'https://hooks.example.test/panel', encryptedSecret: encryptApplicationSecret(secret, { PANEL_CREDENTIAL_ENCRYPTION_KEY: encryptionKey }) });
    const listed = await alerts.listChannels();
    assert.equal(listed[0].hasSecret, true);
    assert.equal(JSON.stringify(listed).includes(secret), false);
    const raw = await database.get('SELECT encrypted_secret FROM notification_channels WHERE id = ?', [channel.id]);
    assert.equal(raw.encrypted_secret.includes(secret), false);
    const rule = await alerts.createRule({ name: 'CPU high', hostId: host.id, metric: 'cpu_percent', operator: '>', threshold: 90, severity: 'critical' });
    assert.equal(rule.hostId, host.id);
  } finally { await closeDatabase(database); }
});

test('alert retention never removes pending or firing instances', async () => {
  const { database, alerts } = await setup('retention');
  try {
    const snapshot = ['rule-a', 'host-a', '', 'web-01', '192.0.2.10', 'CPU high', 'cpu_percent', '>', 90, 'critical'];
    await database.run("INSERT INTO alert_instances (id, rule_id, host_id, mount_point, state, host_name_snapshot, host_address_snapshot, rule_name_snapshot, metric, operator, threshold, severity, first_observed_at, last_observed_at, resolved_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", ['resolved-a', snapshot[0], snapshot[1], snapshot[2], 'resolved', ...snapshot.slice(3), '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', '2026-01-02T00:00:00.000Z', '2026-01-01T00:00:00.000Z', '2026-01-02T00:00:00.000Z']);
    await database.run("INSERT INTO alert_instances (id, rule_id, host_id, mount_point, state, host_name_snapshot, host_address_snapshot, rule_name_snapshot, metric, operator, threshold, severity, first_observed_at, last_observed_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", ['firing-a', snapshot[0], snapshot[1], snapshot[2], 'firing', ...snapshot.slice(3), '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z']);
    await alerts.removeOlderThan({ alertsBefore: '2026-02-01T00:00:00.000Z', deliveriesBefore: '2026-02-01T00:00:00.000Z' });
    assert.equal((await database.get('SELECT COUNT(*) AS count FROM alert_instances WHERE id = ?', ['resolved-a'])).count, 0);
    assert.equal((await database.get('SELECT COUNT(*) AS count FROM alert_instances WHERE id = ?', ['firing-a'])).count, 1);
  } finally { await closeDatabase(database); }
});
