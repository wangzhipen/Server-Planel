'use strict';

/** V1.6 durable transfer task persistence, recovery, chunk, and integrity contracts. */
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { initDatabase, closeDatabase } = require('../db/database');
const { createTransferRepository } = require('../repositories/transfer-repository');

async function setup() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'server-panel-v16-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json'), application: false });
  return { database, transfers: createTransferRepository(database) };
}
function transfer(input = {}) {
  return { type: 'local_upload', sourceType: 'browser', sourceName: 'report.txt', destinationType: 'panel_storage', destinationPath: 'docs', fileName: 'report.txt', totalBytes: 20, createdByUserId: 'admin', createdByUsername: 'admin', ...input };
}

test('V1.6 migration preserves existing schema and excludes credentials from transfer tables', async () => {
  const { database } = await setup();
  try {
    assert.equal((await database.get('SELECT name FROM schema_migrations WHERE version = 5')).name, 'v1.6-transfer-center-schema');
    const columns = await database.all('PRAGMA table_info(transfer_tasks)');
    assert.deepEqual(columns.map(row => row.name).filter(name => /password|private|ticket|token|secret|credential/i.test(name)), []);
    assert.ok(await database.get("SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_transfer_chunks_task_index'"));
  } finally { await closeDatabase(database); }
});

test('transfer tasks persist lifecycle, filters, events, and paginated history', async () => {
  const { database, transfers } = await setup();
  try {
    const first = await transfers.create(transfer());
    await transfers.create(transfer({ type: 'oss_upload', sourceName: 'photo.png', fileName: 'photo.png', destinationType: 'oss', destinationPath: 'uploads' }));
    const running = await transfers.start(first.id);
    const progress = await transfers.updateProgress(first.id, { transferredBytes: 10, speedBytesPerSec: 5 });
    const done = await transfers.finish(first.id, { status: 'success', checksumActual: 'abc' });
    assert.equal(running.status, 'running'); assert.equal(progress.progressPercent, 50); assert.equal(progress.etaSeconds, 2); assert.equal(done.status, 'success');
    const list = await transfers.list({ type: 'local_upload', limit: 1 });
    assert.equal(list.total, 1); assert.equal(list.tasks[0].id, first.id);
    assert.deepEqual((await transfers.events(first.id)).map(item => item.type), ['created', 'started', 'completed']);
  } finally { await closeDatabase(database); }
});

test('chunk metadata is idempotent for matching content and rejects conflicting retries', async () => {
  const { database, transfers } = await setup();
  try {
    const task = await transfers.create(transfer({ totalBytes: 10, resumeSupported: true }));
    const input = { index: 0, offsetBytes: 0, sizeBytes: 5, checksum: 'hash-a' };
    await transfers.upsertChunk(task.id, input); await transfers.upsertChunk(task.id, input);
    await assert.rejects(() => transfers.upsertChunk(task.id, { ...input, checksum: 'hash-b' }), { code: 'TRANSFER_CHUNK_CONFLICT' });
    assert.deepEqual((await transfers.chunks(task.id)).map(item => item.index), [0]);
  } finally { await closeDatabase(database); }
});

test('restart recovery marks only running transfers interrupted and checksum mismatch fails safely', async () => {
  const { database, transfers } = await setup();
  try {
    const running = await transfers.create(transfer()); await transfers.start(running.id);
    const complete = await transfers.create(transfer({ sourceName: 'done.txt', fileName: 'done.txt' })); await transfers.start(complete.id); await transfers.finish(complete.id, { status: 'success' });
    assert.equal(await transfers.recoverInterrupted(), 1);
    assert.equal((await transfers.get(running.id)).status, 'interrupted'); assert.equal((await transfers.get(complete.id)).status, 'success');
    const checked = await transfers.create(transfer({ sourceName: 'checked.txt', fileName: 'checked.txt', checksumExpected: 'wanted' })); await transfers.start(checked.id);
    const failed = await transfers.finish(checked.id, { status: 'success', checksumActual: 'other' });
    assert.equal(failed.status, 'failed'); assert.equal(failed.errorCode, 'TRANSFER_CHECKSUM_MISMATCH');
  } finally { await closeDatabase(database); }
});
