'use strict';

/** V1.8 SSH session history behavior: metadata only, idempotent close, pagination, retention. */
const assert = require('node:assert/strict');
const fs = require('fs');
const os = require('os');
const path = require('path');
const test = require('node:test');
const { initDatabase, closeDatabase } = require('../db/database');
const { createSshSessionRepository } = require('../repositories/ssh-session-repository');

async function open() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v18-session-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'none.json') });
  return { dir, database, sessions: createSshSessionRepository(database, { retentionDays: 1 }) };
}

test('session history stores safe Host snapshot and finishes idempotently', async () => {
  const { database, sessions } = await open();
  try {
    await sessions.create({ id: 'session-1', userId: 'u1', panelUsername: 'panel-admin', username: 'root', hostId: 'host-1', hostSnapshot: { name: 'web-01', address: '192.0.2.10', os: 'linux', environment: 'prod', monitorType: 'ssh', sshPort: 22 }, connectedAt: '2026-08-01T00:00:00.000Z' });
    assert.equal(await sessions.finish('session-1', { result: 'disconnected', disconnectedAt: '2026-08-01T00:01:00.000Z', durationSeconds: 60, disconnectReason: 'manual close' }), true);
    assert.equal(await sessions.finish('session-1', { result: 'failed', disconnectedAt: '2026-08-01T00:02:00.000Z', durationSeconds: 120, disconnectReason: 'late event' }), false);
    const result = await sessions.list({ page: 1, pageSize: 10, panelUsername: 'panel-admin' });
    assert.equal(result.total, 1);
    assert.deepEqual(result.rows[0], { id: 'session-1', userId: 'u1', panelUsername: 'panel-admin', username: 'root', hostId: 'host-1', hostName: 'web-01', hostAddress: '192.0.2.10', hostOs: 'linux', hostEnvironment: 'prod', hostMonitorType: 'ssh', sshPort: 22, connectedAt: '2026-08-01T00:00:00.000Z', disconnectedAt: '2026-08-01T00:01:00.000Z', durationSeconds: 60, result: 'success', disconnectReason: 'manual close' });
    const raw = JSON.stringify(await database.all('SELECT * FROM ssh_sessions'));
    assert.doesNotMatch(raw, /password|privateKey|ciphertext|ticket|command|output/i);
  } finally { await closeDatabase(database); }
});

test('session history supports pagination and removes only old closed rows', async () => {
  const { database, sessions } = await open();
  try {
    await sessions.create({ id: 'old', username: 'admin', hostId: 'host-1', connectedAt: '2020-01-01T00:00:00.000Z' });
    await sessions.finish('old', { disconnectedAt: '2020-01-01T00:01:00.000Z' });
    await sessions.create({ id: 'active', username: 'admin', hostId: 'host-1' });
    await sessions.create({ id: 'new', username: 'admin', hostId: 'host-1' });
    assert.equal((await sessions.list({ page: 1, pageSize: 1 })).rows.length, 1);
    assert.equal(await sessions.prune(Date.parse('2026-08-12T00:00:00.000Z')), 1);
    assert.equal((await sessions.list()).total, 2);
  } finally { await closeDatabase(database); }
});

test('a close queued during session creation is persisted after the insert', async () => {
  const { database, sessions } = await open();
  try {
    const create = sessions.create({ id: 'raced', panelUsername: 'panel-admin', username: 'root', hostId: 'host-1' });
    const finish = create.then(() => sessions.finish('raced', { result: 'failed', disconnectReason: 'SSH connection failed' }));
    assert.equal(await finish, true);
    const result = await sessions.list({ panelUsername: 'panel-admin' });
    assert.equal(result.rows[0].result, 'failed');
    assert.equal(result.rows[0].disconnectReason, 'SSH connection failed');
    assert.ok(result.rows[0].disconnectedAt);
  } finally { await closeDatabase(database); }
});
