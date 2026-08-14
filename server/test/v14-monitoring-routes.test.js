'use strict';

/** V1.4 monitoring API validation and Host scoping contract. */
const assert = require('node:assert/strict');
const express = require('express');
const http = require('http');
const test = require('node:test');
const { createMonitoringRouter } = require('../routes/monitoring');

async function withApi(run) {
  const app = express(); const calls = [];
  app.use((req, _res, next) => { req.user = { username: 'admin' }; next(); });
  app.use('/api', createMonitoringRouter({
    hosts: { get: async id => id === 'host-a' ? { id, enabled: true, monitorType: 'ssh', connectionMode: 'direct' } : id === 'host-agent' ? { id, enabled: true, monitorType: 'auto', connectionMode: 'agent' } : id === 'host-none' ? { id, enabled: true, monitorType: 'none' } : null },
    agents: { publicForHost: async id => id === 'host-agent' ? { lastHeartbeat: '2026-08-12T00:00:00.000Z', metrics: { processTop: [{ pid: 9, name: 'worker', user: 'app', cpuPercent: 3, memoryBytes: 4096 }, { pid: 8, name: 'cache', user: 'redis', cpuPercent: 1, memoryBytes: 8192 }] } } : null },
    monitoring: { history: async (id, range) => { calls.push(['history', id, range]); return []; }, summary: async () => ({}), latestDisks: async () => [], recentEvents: async () => [] },
    collector: { processes: async () => [{ pid: 7, name: 'node' }] }, resolveHostConnection: async id => ({ hostId: id }), writeAuditEntry: () => {}, now: () => Date.parse('2026-08-12T00:00:00.000Z'),
  }));
  const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try { await run({ base: `http://127.0.0.1:${server.address().port}/api`, calls }); }
  finally { await new Promise(resolve => server.close(resolve)); }
}

test('history API validates ranges and scopes database reads to the requested Host', async () => {
  await withApi(async ({ base, calls }) => {
    const good = await fetch(`${base}/hosts/host-a/monitor/history?range=6h`); assert.equal(good.status, 200); assert.equal((await good.json()).hostId, 'host-a');
    assert.equal(calls[0][1], 'host-a'); assert.equal(calls[0][2].bucketSeconds, 300);
    const invalid = await fetch(`${base}/hosts/host-a/monitor/history?range=30d`, { headers: { 'X-Request-Id': 'monitor-invalid-range' } }); assert.equal(invalid.status, 400); const invalidBody = await invalid.json(); assert.equal(invalidBody.code, 'MONITOR_HISTORY_INVALID_RANGE'); assert.equal(invalidBody.requestId, 'monitor-invalid-range');
    assert.equal((await fetch(`${base}/hosts/missing/monitor/history`)).status, 404);
    assert.equal((await fetch(`${base}/hosts/host-none/monitor/history`)).status, 409);
  });
});

test('process API allows only fixed sort modes and capped limits', async () => {
  await withApi(async ({ base }) => {
    const good = await fetch(`${base}/hosts/host-a/monitor/processes?sort=memory&limit=10`); assert.equal(good.status, 200); assert.equal((await good.json()).processes[0].name, 'node');
    assert.equal((await fetch(`${base}/hosts/host-a/monitor/processes?sort=cpu;rm&limit=1`)).status, 400);
    assert.equal((await fetch(`${base}/hosts/host-a/monitor/processes?sort=cpu&limit=1000`)).status, 400);
  });
});

test('Agent process API uses the latest authenticated heartbeat snapshot instead of SSH', async () => {
  await withApi(async ({ base }) => {
    const response = await fetch(`${base}/hosts/host-agent/monitor/processes?sort=memory&limit=1`); const body = await response.json();
    assert.equal(response.status, 200); assert.equal(body.source, 'agent'); assert.equal(body.available, true); assert.equal(body.processes[0].name, 'cache');
  });
});
