'use strict';

/** V1.4 persistent monitoring history repository contract. */
const assert = require('node:assert/strict');
const fs = require('fs');
const os = require('os');
const path = require('path');
const test = require('node:test');

const { initDatabase, closeDatabase } = require('../db/database');
const { createCredentialRepository } = require('../repositories/credential-repository');
const { createHostRepository } = require('../repositories/host-repository');
const { createMonitoringRepository } = require('../repositories/monitoring-repository');

const credentialKey = Buffer.alloc(32, 23).toString('base64');

async function withMonitoringDatabase(run) {
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v14-monitoring-'));
  const database = await initDatabase({ dataDir, dbPath: path.join(dataDir, 'panel.db'), legacyAssetPath: path.join(dataDir, 'host-assets.json'), application: false });
  const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: credentialKey });
  const hosts = createHostRepository(database);
  const credential = await credentials.create({ name: 'monitoring', type: 'ssh-password', username: 'root', password: 'test-secret' });
  const first = await hosts.create({ id: 'host-a', name: 'host-a', address: '192.0.2.21', credentialId: credential.id });
  const second = await hosts.create({ id: 'host-b', name: 'host-b', address: '192.0.2.22', credentialId: credential.id });
  try { return await run({ database, monitoring: createMonitoringRepository(database), hosts: { first, second } }); }
  finally { await closeDatabase(database); }
}

function sample(collectedAt, overrides = {}) {
  return {
    collectedAt,
    collectorType: 'ssh',
    cpuPercent: 20,
    memoryUsedBytes: 4_000,
    memoryTotalBytes: 8_000,
    memoryPercent: 50,
    load1: 0.5,
    load5: 0.4,
    load15: 0.3,
    networkRxBytesPerSec: 100,
    networkTxBytesPerSec: 50,
    processCount: 12,
    uptimeSeconds: 3_600,
    disks: [{ mountPoint: '/', filesystem: '/dev/sda1', totalBytes: 100_000, usedBytes: 40_000, freeBytes: 60_000, usagePercent: 40 }],
    ...overrides,
  };
}

test('monitoring samples persist with multiple disk rows and remain isolated by Host', async () => {
  await withMonitoringDatabase(async ({ monitoring, hosts }) => {
    await monitoring.insertSample(hosts.first.id, sample('2026-08-12T00:00:00.000Z', { disks: [
      { mountPoint: '/', filesystem: '/dev/sda1', totalBytes: 100_000, usedBytes: 40_000, freeBytes: 60_000, usagePercent: 40 },
      { mountPoint: '/data', filesystem: '/dev/sdb1', totalBytes: 200_000, usedBytes: 150_000, freeBytes: 50_000, usagePercent: 75 },
    ] }));
    await monitoring.insertSample(hosts.second.id, sample('2026-08-12T00:00:00.000Z', { cpuPercent: 90 }));

    const firstLatest = await monitoring.latest(hosts.first.id);
    assert.equal(firstLatest.cpuPercent, 20);
    assert.equal((await monitoring.latest(hosts.second.id)).cpuPercent, 90);
    assert.deepEqual((await monitoring.latestDisks(hosts.first.id)).map(row => row.mountPoint), ['/data', '/']);
    assert.equal((await monitoring.latestDisks(hosts.second.id)).length, 1);
  });
});

test('monitoring history aggregates min, average, and maximum in SQLite buckets', async () => {
  await withMonitoringDatabase(async ({ monitoring, hosts }) => {
    await monitoring.insertSample(hosts.first.id, sample('2026-08-12T00:00:10.000Z', { cpuPercent: 10, memoryPercent: 20 }));
    await monitoring.insertSample(hosts.first.id, sample('2026-08-12T00:00:40.000Z', { cpuPercent: 30, memoryPercent: 40 }));
    await monitoring.insertSample(hosts.first.id, sample('2026-08-12T00:01:10.000Z', { cpuPercent: 70, memoryPercent: 80 }));
    const points = await monitoring.history(hosts.first.id, { from: '2026-08-12T00:00:00.000Z', to: '2026-08-12T00:02:00.000Z', bucketSeconds: 60 });
    assert.equal(points.length, 2);
    assert.deepEqual(points[0].cpu, { min: 10, avg: 20, max: 30 });
    assert.deepEqual(points[0].memory, { min: 20, avg: 30, max: 40 });
    assert.deepEqual(points[1].cpu, { min: 70, avg: 70, max: 70 });
    const summary = await monitoring.summary(hosts.first.id, { from: '2026-08-12T00:00:00.000Z', to: '2026-08-12T00:02:00.000Z' });
    assert.deepEqual(summary.cpu, { min: 10, avg: 36.67, max: 70, current: 70 });
  });
});

test('invalid monitor metrics never reach the database', async () => {
  await withMonitoringDatabase(async ({ monitoring, hosts }) => {
    for (const invalid of [
      { cpuPercent: -1 }, { cpuPercent: 101 }, { cpuPercent: NaN }, { memoryUsedBytes: -1 }, { memoryTotalBytes: Infinity }, { networkRxBytesPerSec: -1 },
    ]) await assert.rejects(() => monitoring.insertSample(hosts.first.id, sample('2026-08-12T00:00:00.000Z', invalid)), /Monitoring sample is invalid/);
    assert.equal((await monitoring.history(hosts.first.id, { from: '2026-08-11T00:00:00.000Z', to: '2026-08-13T00:00:00.000Z', bucketSeconds: 60 })).length, 0);
  });
});

test('retention cleanup only removes expired monitoring records', async () => {
  await withMonitoringDatabase(async ({ monitoring, hosts }) => {
    await monitoring.insertSample(hosts.first.id, sample('2026-08-01T00:00:00.000Z'));
    await monitoring.insertSample(hosts.first.id, sample('2026-08-12T00:00:00.000Z'));
    const result = await monitoring.removeOlderThan('2026-08-05T00:00:00.000Z');
    assert.equal(result.samples, 1);
    assert.equal(result.disks, 1);
    assert.equal((await monitoring.latest(hosts.first.id)).collectedAt, '2026-08-12T00:00:00.000Z');
  });
});

test('seven-day history stays Host-scoped and uses the monitoring index with 10k samples', async () => {
  await withMonitoringDatabase(async ({ database, monitoring, hosts }) => {
    const base = Date.parse('2026-08-05T00:00:00.000Z');
    await database.transaction(async tx => {
      for (let index = 0; index < 10_080; index += 1) {
        const collectedAt = new Date(base + index * 60_000).toISOString();
        await tx.run(`INSERT INTO monitor_samples (host_id, collected_at, cpu_percent, memory_percent, collector_type, created_at)
          VALUES (?, ?, ?, ?, ?, ?)`, [hosts.first.id, collectedAt, index % 100, 50, 'ssh', collectedAt]);
      }
    });
    const plan = await database.all("EXPLAIN QUERY PLAN SELECT * FROM monitor_samples WHERE host_id = ? AND collected_at >= ? AND collected_at <= ?", [hosts.first.id, '2026-08-05T00:00:00.000Z', '2026-08-12T00:00:00.000Z']);
    assert.match(plan.map(row => row.detail).join(' '), /idx_monitor_samples_host_collected/);
    const points = await monitoring.history(hosts.first.id, { from: '2026-08-05T00:00:00.000Z', to: '2026-08-12T00:00:00.000Z', bucketSeconds: 3600 });
    assert.equal(points.length, 168);
  });
});
