'use strict';

/** V1.5 durable software task repository contracts. */
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { initDatabase, closeDatabase } = require('../db/database');
const { createSoftwareTaskRepository, MAX_LOG_MESSAGE_LENGTH } = require('../repositories/software-task-repository');

async function setup() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'server-panel-v15-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json'), application: false });
  return { database, tasks: createSoftwareTaskRepository(database) };
}

function input(hostId = 'host-a') {
  return { hostId, hostName: `Host ${hostId}`, hostAddress: '10.0.0.10', operation: 'install', software: 'redis', version: '7.4', timeoutSeconds: 1800, createdByUserId: 'admin', createdByUsername: 'admin', options: { targetDir: '/opt/apps' } };
}

test('V1.5 migration creates durable task schema without credential or ticket columns', async () => {
  const { database } = await setup();
  try {
    const migration = await database.get('SELECT name FROM schema_migrations WHERE version = 4');
    const columns = await database.all('PRAGMA table_info(software_tasks)');
    assert.equal(migration.name, 'v1.5-software-task-schema');
    assert.deepEqual(columns.map(row => row.name).filter(name => /password|private|ticket|token|key/i.test(name)), []);
  } finally { await closeDatabase(database); }
});

test('software task repository creates, lists, and atomically claims one pending task', async () => {
  const { database, tasks } = await setup();
  try {
    const created = await tasks.create(input());
    const [first, second] = await Promise.all([tasks.claimNext(), tasks.claimNext()]);
    assert.equal(created.status, 'pending');
    assert.equal((await tasks.list()).total, 1);
    assert.equal([first, second].filter(Boolean).length, 1);
    assert.equal((first || second).status, 'running');
  } finally { await closeDatabase(database); }
});

test('software task claims preserve one active task per Host while allowing another Host', async () => {
  const { database, tasks } = await setup();
  try {
    await tasks.create(input('host-a'));
    const second = await tasks.create(input('host-a'));
    await tasks.create(input('host-b'));
    const claims = [await tasks.claimNext(), await tasks.claimNext()];
    assert.deepEqual(claims.map(item => item.hostId).sort(), ['host-a', 'host-b']);
    assert.equal(await tasks.claimNext(), null);
    await tasks.finish(claims.find(item => item.hostId === 'host-a').id, { status: 'success' });
    const next = await tasks.claimNext();
    assert.equal(next.id, second.id);
  } finally { await closeDatabase(database); }
});

test('software task cancellation and restart recovery are durable and explicit', async () => {
  const { database, tasks } = await setup();
  try {
    const pending = await tasks.create(input('host-pending'));
    const cancelled = await tasks.requestCancel(pending.id);
    assert.equal(cancelled.task.status, 'cancelled');
    const running = await tasks.create(input('host-running'));
    await tasks.claimNext();
    const requested = await tasks.requestCancel(running.id);
    assert.equal(requested.task.cancelRequested, true);
    assert.equal(await tasks.recoverInterrupted(), 1);
    const recovered = await tasks.get(running.id);
    assert.equal(recovered.status, 'failed');
    assert.equal(recovered.errorCode, 'TASK_INTERRUPTED');
  } finally { await closeDatabase(database); }
});

test('software task logs are sequenced, paginated, and bounded', async () => {
  const { database, tasks } = await setup();
  try {
    const created = await tasks.create(input());
    await tasks.appendLog(created.id, { stream: 'stdout', message: 'one' });
    await tasks.appendLog(created.id, { stream: 'stderr', message: 'two' });
    await tasks.appendLog(created.id, { stream: 'system', message: 'x'.repeat(MAX_LOG_MESSAGE_LENGTH + 8) });
    const first = await tasks.logs(created.id, { limit: 2 });
    const second = await tasks.logs(created.id, { afterSequence: first.nextSequence, limit: 2 });
    assert.deepEqual(first.logs.map(item => item.sequence), [1, 2]);
    assert.equal(second.logs[0].sequence, 3);
    assert.match(second.logs[0].message, /LINE_TRUNCATED/);
  } finally { await closeDatabase(database); }
});
