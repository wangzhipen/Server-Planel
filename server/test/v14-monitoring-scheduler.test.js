'use strict';

/** V1.4 server-side monitoring scheduler behavior. */
const assert = require('node:assert/strict');
const test = require('node:test');
const { MonitoringScheduler } = require('../services/monitoring-scheduler');

const delay = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));
const sample = { collectedAt: '2026-08-12T00:00:00.000Z', collectorType: 'ssh', cpuPercent: 1, memoryUsedBytes: 1, memoryTotalBytes: 2, memoryPercent: 50, processCount: 1, uptimeSeconds: 1, disks: [] };

test('scheduler is idempotent, ignores disabled and none Hosts, and can restart', async () => {
  const inserted = []; let timerCount = 0;
  const scheduler = new MonitoringScheduler({
    hosts: { list: async () => [{ id: 'enabled', enabled: true, monitorType: 'ssh' }, { id: 'disabled', enabled: false, monitorType: 'ssh' }, { id: 'none', enabled: true, monitorType: 'none' }] },
    resolveHostConnection: async id => ({ hostId: id }), collector: { collect: async () => sample }, monitoring: { insertSample: async (id, value) => inserted.push([id, value]), removeOlderThan: async () => ({}) },
    settings: { get: async () => null },
    setInterval: () => { timerCount += 1; return timerCount; }, clearInterval: () => {}, now: () => Date.parse('2026-08-12T00:00:00.000Z'),
  });
  await scheduler.start(); await scheduler.start();
  assert.equal(timerCount, 1);
  await scheduler.runOnce();
  assert.deepEqual(inserted.map(item => item[0]), ['enabled']);
  scheduler.stop(); assert.equal(scheduler.isRunning(), false);
  await scheduler.start(); assert.equal(timerCount, 2);
  scheduler.stop();
});

test('scheduler caps collection concurrency and only records failure/recovery transitions', async () => {
  let active = 0; let peak = 0; let shouldFail = true; const events = [];
  const scheduler = new MonitoringScheduler({
    hosts: { list: async () => Array.from({ length: 5 }, (_, index) => ({ id: `host-${index}`, enabled: true, monitorType: 'ssh' })) },
    resolveHostConnection: async id => ({ hostId: id }),
    collector: { collect: async () => { active += 1; peak = Math.max(peak, active); await delay(8); active -= 1; if (shouldFail) throw new Error('connection refused'); return sample; } },
    monitoring: { insertSample: async () => {}, recordEvent: async (hostId, event) => events.push([hostId, event]), removeOlderThan: async () => ({}) },
    settings: { get: async key => ({ value: key === 'monitor.maxConcurrency' ? '2' : key === 'monitor.retentionDays' ? '7' : '60' }) }, now: () => Date.parse('2026-08-12T00:00:00.000Z'),
  });
  await scheduler.runOnce();
  assert.equal(peak, 2);
  assert.equal(events.filter(([, event]) => event.eventType === 'collection_failed').length, 5);
  await scheduler.runOnce();
  assert.equal(events.filter(([, event]) => event.eventType === 'collection_failed').length, 5);
  shouldFail = false;
  await scheduler.runOnce();
  assert.equal(events.filter(([, event]) => event.eventType === 'collection_recovered').length, 5);
});

test('scheduler skips overlapping cycles and waits for the active collection before shutdown', async () => {
  let release; let calls = 0;
  const blocked = new Promise(resolve => { release = resolve; });
  const scheduler = new MonitoringScheduler({
    hosts: { list: async () => [{ id: 'host-a', enabled: true, monitorType: 'ssh' }] },
    resolveHostConnection: async id => ({ hostId: id }),
    collector: { collect: async () => { calls += 1; await blocked; return sample; } },
    monitoring: { insertSample: async () => {}, removeOlderThan: async () => ({}) },
    settings: { get: async () => null }, now: () => Date.parse('2026-08-12T00:00:00.000Z'),
  });
  const first = scheduler.runOnce();
  await delay(1);
  assert.equal(await scheduler.runOnce(), false);
  let idle = false;
  const waiting = scheduler.waitForIdle().then(() => { idle = true; });
  assert.equal(idle, false);
  release();
  await Promise.all([first, waiting]);
  assert.equal(calls, 1);
  assert.equal(idle, true);
});

test('daily maintenance keeps active alerts and uses separate alert and delivery retention', async () => {
  const calls = [];
  const now = Date.parse('2026-08-12T00:00:00.000Z');
  const scheduler = new MonitoringScheduler({
    hosts: { list: async () => [] }, resolveHostConnection: async () => ({}), collector: { collect: async () => sample },
    monitoring: { removeOlderThan: async cutoff => calls.push(['monitor', cutoff]) },
    alerting: { removeOlderThan: async values => calls.push(['alerts', values]) },
    settings: { get: async key => ({ value: key === 'alert.historyRetentionDays' ? '90' : key === 'alert.notificationRetentionDays' ? '30' : key === 'monitor.retentionDays' ? '7' : '60' }) },
    now: () => now,
  });
  await scheduler.runOnce();
  assert.equal(calls[0][0], 'monitor');
  assert.equal(calls[1][0], 'alerts');
  assert.equal(calls[1][1].alertsBefore, new Date(now - 90 * 24 * 60 * 60 * 1000).toISOString());
  assert.equal(calls[1][1].deliveriesBefore, new Date(now - 30 * 24 * 60 * 60 * 1000).toISOString());
});
